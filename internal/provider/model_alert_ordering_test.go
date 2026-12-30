package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/sentrytypes"
	supertypes "github.com/orange-cloudavenue/terraform-plugin-framework-supertypes"
)

// alertWorkflowWithTaggedEventFilters returns an alert whose action filter blocks each
// hold one tagged_event condition on the url tag, in the given order.
func alertWorkflowWithTaggedEventFilters(t *testing.T, logicType string, values ...string) apiclient.OrganizationWorkflow {
	t.Helper()

	blocks := make([]string, len(values))
	for i, value := range values {
		blocks[i] = fmt.Sprintf(`{
			"logicType": %q,
			"conditions": [
				{"id": "%d", "type": "tagged_event", "comparison": {"key": "url", "match": "co", "value": %q}, "conditionResult": true}
			],
			"actions": []
		}`, logicType, i+1, value)
	}
	return alertWorkflowWithActionFilters(t, blocks...)
}

// alertWorkflowWithActionFilters returns an alert with the given action filter blocks,
// each one a JSON object as the API returns it.
func alertWorkflowWithActionFilters(t *testing.T, blocks ...string) apiclient.OrganizationWorkflow {
	t.Helper()

	var workflow apiclient.OrganizationWorkflow
	if err := json.Unmarshal([]byte(`{
		"id": "1",
		"name": "alert",
		"enabled": true,
		"config": {"frequency": 30},
		"detectorIds": [],
		"triggers": {"logicType": "any-short", "conditions": []},
		"actionFilters": [`+strings.Join(blocks, ",")+`]
	}`), &workflow); err != nil {
		t.Fatal(err)
	}
	return workflow
}

func alertActionFilterTaggedEventValues(t *testing.T, ctx context.Context, m AlertResourceModel) []string {
	t.Helper()

	var values []string
	for _, block := range m.ActionFilters.MustGet(ctx) {
		conditions := block.Conditions.MustGet(ctx)
		if len(conditions) != 1 {
			t.Fatalf("expected one condition per block, got %d", len(conditions))
		}
		values = append(values, conditions[0].TaggedEvent.MustGet(ctx).Value.ValueString())
	}
	return values
}

func TestAlertResourceModelFill_actionFilterOrder(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("no prior blocks keep the API order", func(t *testing.T) {
		t.Parallel()

		var m AlertResourceModel
		if diags := m.Fill(ctx, alertWorkflowWithTaggedEventFilters(t, "all", "automations", "tasks")); diags.HasError() {
			t.Fatal(diags)
		}
		if got, want := alertActionFilterTaggedEventValues(t, ctx, m), []string{"automations", "tasks"}; fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("reordered blocks keep the prior order", func(t *testing.T) {
		t.Parallel()

		var m AlertResourceModel
		if diags := m.Fill(ctx, alertWorkflowWithTaggedEventFilters(t, "all", "tasks", "automations", "billing")); diags.HasError() {
			t.Fatal(diags)
		}
		if diags := m.Fill(ctx, alertWorkflowWithTaggedEventFilters(t, "all", "billing", "automations", "tasks")); diags.HasError() {
			t.Fatal(diags)
		}
		if got, want := alertActionFilterTaggedEventValues(t, ctx, m), []string{"tasks", "automations", "billing"}; fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("blocks changed outside Terraform go after the matched ones", func(t *testing.T) {
		t.Parallel()

		var m AlertResourceModel
		if diags := m.Fill(ctx, alertWorkflowWithTaggedEventFilters(t, "all", "tasks", "automations")); diags.HasError() {
			t.Fatal(diags)
		}
		if diags := m.Fill(ctx, alertWorkflowWithTaggedEventFilters(t, "all", "new", "automations", "tasks")); diags.HasError() {
			t.Fatal(diags)
		}
		if got, want := alertActionFilterTaggedEventValues(t, ctx, m), []string{"tasks", "automations", "new"}; fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("a different logic type does not match", func(t *testing.T) {
		t.Parallel()

		var m AlertResourceModel
		if diags := m.Fill(ctx, alertWorkflowWithTaggedEventFilters(t, "all", "tasks", "automations")); diags.HasError() {
			t.Fatal(diags)
		}
		if diags := m.Fill(ctx, alertWorkflowWithTaggedEventFilters(t, "any-short", "automations", "tasks")); diags.HasError() {
			t.Fatal(diags)
		}
		if got, want := alertActionFilterTaggedEventValues(t, ctx, m), []string{"automations", "tasks"}; fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}

func TestReorderAlertActionFilters_unknownPriorValue(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	var m AlertResourceModel
	if diags := m.Fill(ctx, alertWorkflowWithTaggedEventFilters(t, "all", "tasks", "automations")); diags.HasError() {
		t.Fatal(diags)
	}
	prior := m.ActionFilters.MustGet(ctx)

	// Make the first prior block's value unknown, as in a plan where it comes from another resource.
	conditions := prior[0].Conditions.MustGet(ctx)
	taggedEvent := conditions[0].TaggedEvent.MustGet(ctx)
	taggedEvent.Value = supertypes.NewStringUnknown()
	conditions[0].TaggedEvent = supertypes.NewSingleNestedObjectValueOf(ctx, taggedEvent)
	prior[0].Conditions = supertypes.NewListNestedObjectValueOfSlice(ctx, conditions)

	var incoming AlertResourceModel
	if diags := incoming.Fill(ctx, alertWorkflowWithTaggedEventFilters(t, "all", "automations", "tasks")); diags.HasError() {
		t.Fatal(diags)
	}

	// The unknown block would match either block, so the known block must be paired first
	// for the second block to stay "automations" as planned.
	var got []string
	for _, block := range reorderAlertActionFilters(ctx, prior, valuesOf(incoming.ActionFilters.MustGet(ctx))) {
		got = append(got, block.Conditions.MustGet(ctx)[0].TaggedEvent.MustGet(ctx).Value.ValueString())
	}
	if want := []string{"tasks", "automations"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func valuesOf[T any](items []*T) []T {
	out := make([]T, len(items))
	for i, item := range items {
		out[i] = *item
	}
	return out
}

// slackActionFilter returns an action filter block with one Slack action and, when url
// is set, one tagged_event condition on the url tag.
func slackActionFilter(url, channelId, channelName, tags string) string {
	conditions := "[]"
	if url != "" {
		conditions = fmt.Sprintf(`[{"id": "1", "type": "tagged_event", "comparison": {"key": "url", "match": "co", "value": %q}, "conditionResult": true}]`, url)
	}
	return fmt.Sprintf(`{
		"logicType": "all",
		"conditions": %s,
		"actions": [
			{"type": "slack", "integrationId": "1", "config": {"targetType": "specific", "targetIdentifier": %q, "targetDisplay": %q}, "data": {"tags": %q}}
		]
	}`, conditions, channelId, channelName, tags)
}

func alertActionFilterSlackChannelIds(t *testing.T, ctx context.Context, blocks []AlertResourceModelActionFiltersItem) []string {
	t.Helper()

	var channelIds []string
	for _, block := range blocks {
		actions := block.Actions.MustGet(ctx)
		if len(actions) != 1 {
			t.Fatalf("expected one action per block, got %d", len(actions))
		}
		channelIds = append(channelIds, actions[0].Slack.MustGet(ctx).ChannelId.ValueString())
	}
	return channelIds
}

func TestReorderAlertActionFilters_slackActions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	// editPrior fills a model from the blocks in their planned order, then changes the
	// Slack action of each block the way a plan can differ from what the API returns.
	editPrior := func(t *testing.T, blocks []string, edit func(slack *AlertResourceModelActionFiltersItemActionsItemSlack)) []*AlertResourceModelActionFiltersItem {
		t.Helper()

		var m AlertResourceModel
		if diags := m.Fill(ctx, alertWorkflowWithActionFilters(t, blocks...)); diags.HasError() {
			t.Fatal(diags)
		}
		prior := m.ActionFilters.MustGet(ctx)
		for _, block := range prior {
			actions := block.Actions.MustGet(ctx)
			slack := actions[0].Slack.MustGet(ctx)
			edit(slack)
			actions[0].Slack = supertypes.NewSingleNestedObjectValueOf(ctx, slack)
			block.Actions = supertypes.NewListNestedObjectValueOfSlice(ctx, actions)
		}
		return prior
	}

	incoming := func(t *testing.T, blocks ...string) []AlertResourceModelActionFiltersItem {
		t.Helper()

		var m AlertResourceModel
		if diags := m.Fill(ctx, alertWorkflowWithActionFilters(t, blocks...)); diags.HasError() {
			t.Fatal(diags)
		}
		return valuesOf(m.ActionFilters.MustGet(ctx))
	}

	t.Run("channel names compare without the leading #", func(t *testing.T) {
		t.Parallel()

		prior := editPrior(t, []string{
			slackActionFilter("", "C1", "alerts", ""),
			slackActionFilter("", "C2", "oncall", ""),
		}, func(slack *AlertResourceModelActionFiltersItemActionsItemSlack) {
			slack.ChannelName = sentrytypes.NewSlackChannelValue("#" + slack.ChannelName.ValueString())
		})
		got := alertActionFilterSlackChannelIds(t, ctx, reorderAlertActionFilters(ctx, prior, incoming(t,
			slackActionFilter("", "C2", "oncall", ""),
			slackActionFilter("", "C1", "alerts", ""),
		)))
		if want := []string{"C1", "C2"}; fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("unknown channel IDs match on the channel name", func(t *testing.T) {
		t.Parallel()

		prior := editPrior(t, []string{
			slackActionFilter("", "C1", "alerts", ""),
			slackActionFilter("", "C2", "oncall", ""),
		}, func(slack *AlertResourceModelActionFiltersItemActionsItemSlack) {
			slack.ChannelId = supertypes.NewStringUnknown()
		})
		got := alertActionFilterSlackChannelIds(t, ctx, reorderAlertActionFilters(ctx, prior, incoming(t,
			slackActionFilter("", "C2", "oncall", ""),
			slackActionFilter("", "C1", "alerts", ""),
		)))
		if want := []string{"C1", "C2"}; fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("blocks with changed actions match on their conditions", func(t *testing.T) {
		t.Parallel()

		prior := editPrior(t, []string{
			slackActionFilter("tasks", "C1", "alerts", "planned"),
			slackActionFilter("automations", "C2", "oncall", "planned"),
		}, func(*AlertResourceModelActionFiltersItemActionsItemSlack) {})
		got := alertActionFilterSlackChannelIds(t, ctx, reorderAlertActionFilters(ctx, prior, incoming(t,
			slackActionFilter("automations", "C2", "oncall", "changed"),
			slackActionFilter("tasks", "C1", "alerts", "changed"),
		)))
		if want := []string{"C1", "C2"}; fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}
