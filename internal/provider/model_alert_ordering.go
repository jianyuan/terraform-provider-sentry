package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

// reorderAlertActionFilters puts the action filter blocks read from the API back in the
// order of the prior (planned or stored) blocks. The API does not keep the submitted
// order of the blocks, which caused "Provider produced inconsistent result after apply"
// and a diff that never went away.
//
// A block is paired with the first unused incoming block that matches it in full. If
// none does, it is paired on logic_type and conditions alone, because Sentry can change
// action values (for example a Slack channel name) that the plan does not know yet.
// Incoming blocks that pair with nothing keep their API order at the end.
func reorderAlertActionFilters(ctx context.Context, prior []*AlertResourceModelActionFiltersItem, incoming []AlertResourceModelActionFiltersItem) []AlertResourceModelActionFiltersItem {
	if len(prior) == 0 || len(incoming) < 2 {
		return incoming
	}

	sameConditions := func(p *AlertResourceModelActionFiltersItem, in AlertResourceModelActionFiltersItem, unknownMatches bool) bool {
		return planValueMatches(ctx, p.LogicType, in.LogicType, unknownMatches) &&
			planValueMatches(ctx, p.Conditions, in.Conditions, unknownMatches)
	}
	sameBlock := func(p *AlertResourceModelActionFiltersItem, in AlertResourceModelActionFiltersItem, unknownMatches bool) bool {
		return sameConditions(p, in, unknownMatches) && planValueMatches(ctx, p.Actions, in.Actions, unknownMatches)
	}

	// Pair exact matches first, so that a block with unknown values in the plan cannot take
	// the match of a block that is fully known.
	passes := []func(*AlertResourceModelActionFiltersItem, AlertResourceModelActionFiltersItem) bool{
		func(p *AlertResourceModelActionFiltersItem, in AlertResourceModelActionFiltersItem) bool {
			return sameBlock(p, in, false)
		},
		func(p *AlertResourceModelActionFiltersItem, in AlertResourceModelActionFiltersItem) bool {
			return sameBlock(p, in, true)
		},
		func(p *AlertResourceModelActionFiltersItem, in AlertResourceModelActionFiltersItem) bool {
			return sameConditions(p, in, false)
		},
		func(p *AlertResourceModelActionFiltersItem, in AlertResourceModelActionFiltersItem) bool {
			return sameConditions(p, in, true)
		},
	}

	used := make([]bool, len(incoming))
	pairing := make([]int, len(prior))
	for i := range pairing {
		pairing[i] = -1
	}
	for _, match := range passes {
		for i, p := range prior {
			if p == nil || pairing[i] >= 0 {
				continue
			}
			for j, in := range incoming {
				if !used[j] && match(p, in) {
					pairing[i] = j
					used[j] = true
					break
				}
			}
		}
	}

	result := make([]AlertResourceModelActionFiltersItem, 0, len(incoming))
	for _, j := range pairing {
		if j >= 0 {
			result = append(result, incoming[j])
		}
	}
	for j, in := range incoming {
		if !used[j] {
			result = append(result, in)
		}
	}
	return result
}

// planValueMatches reports whether a value read from the API matches a prior value. An
// unknown prior value matches anything, string types with semantic equality are compared
// with it, and objects, lists, sets and maps are compared element by element.
func planValueMatches(ctx context.Context, prior, incoming attr.Value, unknownMatches bool) bool {
	if prior == nil || incoming == nil {
		return prior == nil && incoming == nil
	}
	if prior.IsUnknown() {
		return unknownMatches
	}
	if prior.IsNull() || incoming.IsNull() || incoming.IsUnknown() {
		return prior.IsNull() && incoming.IsNull()
	}

	if p, ok := prior.(basetypes.StringValuableWithSemanticEquals); ok {
		if in, ok := incoming.(basetypes.StringValuable); ok {
			if equal, diags := p.StringSemanticEquals(ctx, in); !diags.HasError() && equal {
				return true
			}
		}
	}

	switch p := prior.(type) {
	case basetypes.ObjectValuable:
		in, ok := incoming.(basetypes.ObjectValuable)
		if !ok {
			return false
		}
		pObj, diags := p.ToObjectValue(ctx)
		if diags.HasError() {
			return false
		}
		inObj, diags := in.ToObjectValue(ctx)
		if diags.HasError() {
			return false
		}
		pAttrs, inAttrs := pObj.Attributes(), inObj.Attributes()
		if len(pAttrs) != len(inAttrs) {
			return false
		}
		for name, pAttr := range pAttrs {
			if !planValueMatches(ctx, pAttr, inAttrs[name], unknownMatches) {
				return false
			}
		}
		return true
	case basetypes.ListValuable:
		in, ok := incoming.(basetypes.ListValuable)
		if !ok {
			return false
		}
		pList, diags := p.ToListValue(ctx)
		if diags.HasError() {
			return false
		}
		inList, diags := in.ToListValue(ctx)
		if diags.HasError() {
			return false
		}
		return elementsMatch(ctx, pList.Elements(), inList.Elements(), unknownMatches)
	case basetypes.SetValuable:
		in, ok := incoming.(basetypes.SetValuable)
		if !ok {
			return false
		}
		pSet, diags := p.ToSetValue(ctx)
		if diags.HasError() {
			return false
		}
		inSet, diags := in.ToSetValue(ctx)
		if diags.HasError() {
			return false
		}
		return setElementsMatch(ctx, pSet.Elements(), inSet.Elements(), unknownMatches)
	case basetypes.MapValuable:
		in, ok := incoming.(basetypes.MapValuable)
		if !ok {
			return false
		}
		pMap, diags := p.ToMapValue(ctx)
		if diags.HasError() {
			return false
		}
		inMap, diags := in.ToMapValue(ctx)
		if diags.HasError() {
			return false
		}
		pElems, inElems := pMap.Elements(), inMap.Elements()
		if len(pElems) != len(inElems) {
			return false
		}
		for k, pElem := range pElems {
			inElem, ok := inElems[k]
			if !ok || !planValueMatches(ctx, pElem, inElem, unknownMatches) {
				return false
			}
		}
		return true
	default:
		return prior.Equal(incoming)
	}
}

func elementsMatch(ctx context.Context, prior, incoming []attr.Value, unknownMatches bool) bool {
	if len(prior) != len(incoming) {
		return false
	}
	for i := range prior {
		if !planValueMatches(ctx, prior[i], incoming[i], unknownMatches) {
			return false
		}
	}
	return true
}

func setElementsMatch(ctx context.Context, prior, incoming []attr.Value, unknownMatches bool) bool {
	if len(prior) != len(incoming) {
		return false
	}
	used := make([]bool, len(incoming))
	for _, p := range prior {
		found := false
		for j, in := range incoming {
			if !used[j] && planValueMatches(ctx, p, in, unknownMatches) {
				used[j] = true
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
