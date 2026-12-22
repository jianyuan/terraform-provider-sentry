import { camelize } from "inflection";
import { DATASOURCES, RESOURCES } from "./settings";
import type { DataSource, Attribute, Resource } from "./schema";
import { match, P } from "ts-pattern";
import { parseArgs } from "util";
import dedent from "dedent";
import {
  modelType,
  tfAttributeType,
  tfAttributeValueType,
  tfEnumWrapperFunction,
  tfPlanModifierType,
  tfSchemaAttributeType,
  tfValidatorType,
} from "./go-types";
import { tfAttributeDescription } from "./tf-utils";

function generateTerraformAttribute({
  parent,
  attribute,
}: {
  parent: string;
  attribute: Attribute;
}) {
  const parts: string[] = [];

  if (attribute.enum) {
    parts.push(`${tfEnumWrapperFunction(attribute)}(`);
  }

  parts.push(`${tfSchemaAttributeType({ type: attribute.type })}{`);

  parts.push(
    `MarkdownDescription: ${JSON.stringify(tfAttributeDescription(attribute))},`,
  );

  if (attribute.deprecationMessage) {
    parts.push(
      `DeprecationMessage: ${JSON.stringify(attribute.deprecationMessage)},`,
    );
  }

  parts.push(
    ...match(attribute.computedOptionalRequired)
      .with("required", () => ["Required: true,"])
      .with("computed", () => ["Computed: true,"])
      .with("computed_optional", () => ["Optional: true,", "Computed: true,"])
      .with("optional", () => ["Optional: true,"])
      .exhaustive(),
  );

  if (attribute.sensitive) {
    parts.push("Sensitive: true,");
  }

  if (attribute.default) {
    parts.push(`Default: ${attribute.default},`);
  }

  parts.push(`CustomType: ${tfAttributeType(attribute, parent)},`);

  if (attribute.validators) {
    parts.push(`Validators: []${tfValidatorType({ type: attribute.type })}{`);
    parts.push(...attribute.validators.map((validator) => `${validator},`));
    parts.push("},");
  }

  if (attribute.planModifiers) {
    parts.push(
      `PlanModifiers: []${tfPlanModifierType({ type: attribute.type })}{`,
    );
    parts.push(...attribute.planModifiers.map((modifier) => `${modifier},`));
    parts.push("},");
  }

  if (attribute.type === "list_nested" || attribute.type === "set_nested") {
    parts.push("NestedObject: schema.NestedAttributeObject{");
  }

  if (
    attribute.type === "list_nested" ||
    attribute.type === "set_nested" ||
    attribute.type === "single_nested"
  ) {
    parts.push("Attributes: map[string]schema.Attribute{");
    for (const nestedAttribute of attribute.attributes) {
      parts.push(
        `"${nestedAttribute.name}": ${generateTerraformAttribute({
          parent: modelType(attribute, parent),
          attribute: nestedAttribute,
        })},`,
      );
    }
    parts.push("},");
  }

  if (attribute.type === "list_nested" || attribute.type === "set_nested") {
    parts.push("},");
  }

  if (attribute.enum) {
    parts.push("},");
    parts.push(`${attribute.enum},`);
    parts.push(")");
  } else {
    parts.push("}");
  }

  return parts.join("\n");
}

function generateTerraformToPrimitive({
  attribute,
  srcVar,
}: {
  attribute: Attribute;
  srcVar: string;
}) {
  const srcVarName = `${srcVar}.${camelize(attribute.name)}`;
  return match(attribute)
    .with({ type: "string" }, () => `${srcVarName}.ValueString()`)
    .with({ type: "int64" }, () => `${srcVarName}.ValueInt64()`)
    .with({ type: "float64" }, () => `${srcVarName}.ValueFloat64()`)
    .with({ type: "bool" }, () => `${srcVarName}.ValueBool()`)
    .exhaustive();
}

function generatePrimitiveToTerraform({
  name,
  attribute,
  srcVar,
  destVar,
}: {
  name: string;
  attribute: Attribute;
  srcVar: string;
  destVar: string;
}) {
  const srcVarName = [
    srcVar,
    ...(Array.isArray(attribute.sourceAttribute)
      ? attribute.sourceAttribute
      : [camelize(attribute.name)]),
  ].join(".");
  const destVarName = [
    destVar,
    ...(Array.isArray(attribute.destinationAttribute)
      ? attribute.destinationAttribute
      : [camelize(attribute.name)]),
  ].join(".");
  return match(attribute)
    .with(
      { type: "string", nullable: true },
      () => dedent`
      if v, err := ${srcVarName}.Get(); err == nil {
        ${destVarName} = supertypes.NewStringValueOrNull(v)
      } else {
        ${destVarName} = supertypes.NewStringNull()
      }
      `,
    )
    .with(
      { type: "string", sourceType: "time" },
      () =>
        `${destVarName} = supertypes.NewStringValue(${srcVarName}.String())`,
    )
    .with(
      { type: "string" },
      () => `${destVarName} = supertypes.NewStringValue(${srcVarName})`,
    )
    .with(
      { type: "int64" },
      () => `${destVarName} = supertypes.NewInt64Value(${srcVarName})`,
    )
    .with(
      { type: "float64" },
      () => `${destVarName} = types.Float64Value(${srcVarName})`,
    )
    .with(
      { type: "bool" },
      () => `${destVarName} = supertypes.NewBoolValue(${srcVarName})`,
    )
    .with(
      { type: "list" },
      () =>
        `${destVarName} = supertypes.NewListValueOfSlice(ctx, ${srcVarName})`,
    )
    .with(
      { type: "list_nested" },
      (attribute) =>
        `${destVarName} = supertypes.NewListNestedObjectValueOfValueSlice(ctx, lo.Map(${srcVarName}, func(item apiclient.${attribute.model}, _ int) ${modelType(attribute, name)} {
          var model ${modelType(attribute, name)}
          diags.Append(model.Fill(ctx, item)...)
          return model
        }))`,
    )
    .with(
      { type: "set" },
      () =>
        `${destVarName} = supertypes.NewSetValueOfSlice(ctx, ${srcVarName})`,
    )
    .with(
      { type: "set_nested" },
      (attribute) =>
        `${destVarName} = supertypes.NewSetNestedObjectValueOfValueSlice(ctx, lo.Map(${srcVarName}, func(item apiclient.${attribute.model}, _ int) ${modelType(attribute, name)} {
          var model ${modelType(attribute, name)}
          diags.Append(model.Fill(ctx, item)...)
          return model
        }))`,
    )
    .otherwise(({ type }) => `// TODO: generate ${type}`);
}

function generateModel({
  name,
  attributes,
  srcModel,
  generateFillers,
}: {
  name: string;
  attributes: Array<Attribute>;
  srcModel: string;
  generateFillers: boolean;
}) {
  const structLines: string[] = [];
  const fillerLines: string[] = [];
  const extras: string[] = [];

  for (const attribute of attributes) {
    structLines.push(
      `${camelize(attribute.name)} ${tfAttributeValueType(attribute, name)} \`tfsdk:"${attribute.name}"\``,
    );

    if (attribute.customFill) {
      fillerLines.push(
        `${attribute.customFill}${attribute.deprecationMessage ? " // Deprecated" : ""}`,
      );
    } else if (!attribute.skipFill) {
      fillerLines.push(
        `${generatePrimitiveToTerraform({
          name,
          attribute,
          srcVar: `data`,
          destVar: `m`,
        })}${attribute.deprecationMessage ? " // Deprecated" : ""}`,
      );
    }

    extras.push(
      ...match(attribute)
        .with(
          { type: "list_nested" },
          { type: "set_nested" },
          { type: "single_nested" },
          (attribute) => [
            generateModel({
              name: modelType(attribute, name),
              attributes: attribute.attributes,
              srcModel: `apiclient.${attribute.model}`,
              generateFillers: generateFillers && !attribute.skipFill,
            }),
          ],
        )
        .otherwise(() => []),
    );
  }

  return `
type ${name} struct {
  ${structLines.join("\n")}
}

${
  generateFillers
    ? dedent`
      func (m *${name}) Fill(ctx context.Context, data ${srcModel}) (diags diag.Diagnostics) {
        ${fillerLines.join("\n")}

        if m, ok := any(m).(customFiller[${srcModel}]); ok {
          diags.Append(m.fill(ctx, data)...)
        }
        return
      }
    `
    : ""
}

${extras.join("\n\n")}
`;
}

function generateDataSourceModel({ dataSource }: { dataSource: DataSource }) {
  const modelName = `${camelize(dataSource.name)}DataSourceModel`;
  const srcModel = match(dataSource.api)
    .with({ readStrategy: "paginate" }, (api) => `[]apiclient.${api.model}`)
    .with(
      { readStrategy: "simple" },
      { readStrategy: "custom" },
      (api) => `apiclient.${api.model}`,
    )
    .exhaustive();
  return generateModel({
    name: modelName,
    attributes: dataSource.attributes,
    srcModel,
    generateFillers: dataSource.generate?.modelFillers ?? false,
  });
}

function generateDataSourceSchemaAttributes({
  dataSource,
}: {
  dataSource: DataSource;
}) {
  const lines: string[] = [];

  for (const attribute of dataSource.attributes) {
    lines.push(
      `"${attribute.name}": ${generateTerraformAttribute({
        parent: `${camelize(dataSource.name)}DataSourceModel`,
        attribute,
      })},`,
    );
  }

  return lines.join("\n");
}

function generateDataSource({ dataSource }: { dataSource: DataSource }) {
  console.log(`Generating data source - ${dataSource.name}`);

  const dataSourceName = `${camelize(dataSource.name)}DataSource`;
  const modelName = `${camelize(dataSource.name)}DataSourceModel`;

  const readRequestParams = ["ctx"];
  readRequestParams.push(
    ...match(dataSource.api)
      .with({ readStrategy: "paginate" }, (api) => {
        const parts: string[] = [];
        if (api.readRequestAttributes) {
          parts.push(
            ...api.readRequestAttributes.map((param) => {
              const attribute = dataSource.attributes.find(
                (attribute) => attribute.name === param,
              );
              if (!attribute) {
                throw new Error(
                  `Attribute ${param} not found in data source ${dataSource.name}`,
                );
              }
              return generateTerraformToPrimitive({
                attribute,
                srcVar: "data",
              });
            }),
          );
        }
        parts.push("params");
        return parts;
      })
      .with({ readStrategy: "simple" }, (api) => {
        const parts: string[] = [];
        if (api.readRequestAttributes) {
          parts.push(
            ...api.readRequestAttributes.map((param) => {
              const attribute = dataSource.attributes.find(
                (attribute) => attribute.name === param,
              );
              if (!attribute) {
                throw new Error(
                  `Attribute ${param} not found in data source ${dataSource.name}`,
                );
              }
              return generateTerraformToPrimitive({
                attribute,
                srcVar: "data",
              });
            }),
          );
        }
        return parts;
      })
      .with({ readStrategy: "custom" }, () => [])
      .exhaustive(),
  );

  const read = match(dataSource.api)
    .with(
      { readStrategy: "paginate" },
      (api) => `
    var modelInstances []apiclient.${api.readModel ?? api.model}
    params := &apiclient.${api.readMethod}Params{}

    ${api.readInitLoop ?? ""}

    for {
      ${api.readPreIterate ?? ""}

      httpResp, err := d.apiClient.${api.readMethod}WithResponse(${readRequestParams.join(",")})
      if err != nil {
        resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read, got error: %s", err))
        return
      } else if httpResp.StatusCode() != http.StatusOK {
        resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read, got status code %d: %s", httpResp.StatusCode(), string(httpResp.Body)))
        return
      } else if httpResp.JSON200 == nil {
        resp.Diagnostics.AddError("Client Error", "Unable to read, got empty response body")
        return
      }

      modelInstances = append(modelInstances, *httpResp.JSON200...)

      params.Cursor = sentryclient.ParseNextPaginationCursor(httpResp.HTTPResponse)
      if params.Cursor == nil {
        break
      }

      ${api.readPostIterate ?? ""}
    }

    resp.Diagnostics.Append(data.Fill(ctx, modelInstances)...)
    if resp.Diagnostics.HasError() {
      return
    }
    `,
    )
    .with(
      { readStrategy: "simple" },
      (api) => `
    httpResp, err := d.apiClient.${api.readMethod}WithResponse(${readRequestParams.join(",")})
    if err != nil {
      resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read, got error: %s", err))
      return
    } else if httpResp.StatusCode() != http.StatusOK {
      resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read, got status code %d: %s", httpResp.StatusCode(), string(httpResp.Body)))
      return
    } else if httpResp.JSON200 == nil {
      resp.Diagnostics.AddError("Client Error", "Unable to read, got empty response body")
      return
    }

    resp.Diagnostics.Append(data.Fill(ctx, *httpResp.JSON200)...)
    if resp.Diagnostics.HasError() {
      return
    }
    `,
    )
    .with(
      { readStrategy: "custom" },
      () => `
    resp.Diagnostics.Append(d.read(ctx, &data)...)
    if resp.Diagnostics.HasError() {
      return
    }
    `,
    )
    .exhaustive();

  return `
// Code generated by providergen. DO NOT EDIT.
package provider

import (
  "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
  supertypes "github.com/orange-cloudavenue/terraform-plugin-framework-supertypes"
  fint64validator "github.com/orange-cloudavenue/terraform-plugin-framework-validators/int64validator"
  fstringvalidator "github.com/orange-cloudavenue/terraform-plugin-framework-validators/stringvalidator"
)

var _ datasource.DataSource = &${dataSourceName}{}

func New${dataSourceName}() datasource.DataSource {
  return &${dataSourceName}{}
}

type ${dataSourceName} struct {
  baseDataSource
}

func (d *${dataSourceName}) Metadata(ctx context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
  resp.TypeName = req.ProviderTypeName + "_${dataSource.name}"
}

func (d *${dataSourceName}) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
  resp.Schema = schema.Schema{
    MarkdownDescription: ${JSON.stringify(dataSource.description)},
    Attributes: map[string]schema.Attribute{
      ${generateDataSourceSchemaAttributes({ dataSource })}
    },
  }
}

func (d *${dataSourceName}) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
  var data ${modelName}

  resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
  if resp.Diagnostics.HasError() {
    return
  }

  ${read}

  resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

${generateDataSourceModel({ dataSource })}
`;
}

function generateResourceModel({ resource }: { resource: Resource }) {
  const modelName = `${camelize(resource.name)}ResourceModel`;
  return generateModel({
    name: modelName,
    attributes: resource.attributes,
    srcModel: `apiclient.${resource.api.model}`,
    generateFillers: resource.generate?.modelFillers ?? false,
  });
}

function generateResourceSchemaAttributes({
  resource,
}: {
  resource: Resource;
}) {
  const lines: string[] = [];

  for (const attribute of resource.attributes) {
    lines.push(
      `"${attribute.name}": ${generateTerraformAttribute({
        parent: `${camelize(resource.name)}ResourceModel`,
        attribute,
      })},`,
    );
  }

  return lines.join("\n");
}

function generateResource({ resource }: { resource: Resource }) {
  console.log(`Generating resource - ${resource.name}`);

  const resourceName = `${camelize(resource.name)}Resource`;
  const modelName = `${camelize(resource.name)}ResourceModel`;

  const createRequestParams = ["ctx"];
  if (resource.api.createRequestAttributes) {
    createRequestParams.push(
      ...resource.api.createRequestAttributes.map((param) => {
        const attribute = resource.attributes.find(
          (attribute) => attribute.name === param,
        );
        if (!attribute) {
          throw new Error(
            `Attribute ${param} not found in resource ${resource.name}`,
          );
        }
        return generateTerraformToPrimitive({
          attribute,
          srcVar: "data",
        });
      }),
    );
  }
  createRequestParams.push("*body");

  const readRequestParams = ["ctx"];
  if (resource.api.readStrategy !== "custom") {
    if (!resource.api.readMethod) {
      throw new Error(
        `readMethod is required for resource ${resource.name} unless readStrategy is "custom"`,
      );
    }
    if (resource.api.readRequestAttributes) {
      readRequestParams.push(
        ...resource.api.readRequestAttributes.map((param) => {
          const attribute = resource.attributes.find(
            (attribute) => attribute.name === param,
          );
          if (!attribute) {
            throw new Error(
              `Attribute ${param} not found in resource ${resource.name}`,
            );
          }
          return generateTerraformToPrimitive({
            attribute,
            srcVar: "data",
          });
        }),
      );
    }
    if (resource.api.readStrategy === "paginate") {
      readRequestParams.push("params");
    }
  }

  const updateRequestParams = ["ctx"];
  if (resource.api.updateRequestAttributes) {
    updateRequestParams.push(
      ...resource.api.updateRequestAttributes.map((param) => {
        const attribute = resource.attributes.find(
          (attribute) => attribute.name === param,
        );
        if (!attribute) {
          throw new Error(
            `Attribute ${param} not found in resource ${resource.name}`,
          );
        }
        return generateTerraformToPrimitive({
          attribute,
          srcVar: "data",
        });
      }),
    );
  }
  updateRequestParams.push("*body");

  if (resource.api.createThenUpdate && !resource.api.updateMethod) {
    throw new Error(
      `updateMethod is required for resource ${resource.name} when createThenUpdate is true`,
    );
  }

  const createThenUpdateParams = updateRequestParams.map((param) =>
    param === "*body" ? "*updateBody" : param,
  );

  const deleteRequestParams = ["ctx"];
  if (resource.api.deleteRequestAttributes) {
    deleteRequestParams.push(
      ...resource.api.deleteRequestAttributes.map((param) => {
        const attribute = resource.attributes.find(
          (attribute) => attribute.name === param,
        );
        if (!attribute) {
          throw new Error(
            `Attribute ${param} not found in resource ${resource.name}`,
          );
        }
        return generateTerraformToPrimitive({
          attribute,
          srcVar: "data",
        });
      }),
    );
  }

  return `
// Code generated by providergen. DO NOT EDIT.
package provider

import (
  "github.com/hashicorp/terraform-plugin-framework/resource/schema"
  supertypes "github.com/orange-cloudavenue/terraform-plugin-framework-supertypes"
  fint64validator "github.com/orange-cloudavenue/terraform-plugin-framework-validators/int64validator"
  fstringvalidator "github.com/orange-cloudavenue/terraform-plugin-framework-validators/stringvalidator"
  intresource "github.com/jianyuan/terraform-provider-sentry/internal/resource"
)

var _ resource.Resource = &${resourceName}{}
${
  resource.import
    ? `var _ resource.ResourceWithImportState = &${resourceName}{}`
    : ""
}

func New${resourceName}() resource.Resource {
  return &${resourceName}{}
}

type ${resourceName} struct {
  baseResource
}

func (r *${resourceName}) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
  resp.TypeName = req.ProviderTypeName + "_${resource.name}"
}

func (r *${resourceName}) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
  resp.Schema = schema.Schema{
    MarkdownDescription: ${JSON.stringify(resource.description)},
    Attributes: map[string]schema.Attribute{
      ${generateResourceSchemaAttributes({ resource })}
    },
  }
}

func (r *${resourceName}) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
  var data ${modelName}

  resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
  if resp.Diagnostics.HasError() {
    return
  }
${
  resource.generate?.postCreateHook
    ? `
  planned := data
`
    : ""
}
  body, diags := r.getCreateJSONRequestBody(ctx, data)
  resp.Diagnostics.Append(diags...)
  if resp.Diagnostics.HasError() {
    return
  } else if body == nil {
    resp.Diagnostics.AddError("Provider Error", "getCreateJSONRequestBody returned a nil body")
    return
  }

  httpResp, err := r.apiClient.${
    resource.api.createMethod
  }WithResponse(${createRequestParams.join(",")})
  if err != nil {
    resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create, got error: %s", err))
    return
  } else if httpResp.StatusCode() != http.StatusCreated {
    resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create, got status code %d: %s", httpResp.StatusCode(), string(httpResp.Body)))
    return
  } else if httpResp.JSON201 == nil {
    resp.Diagnostics.AddError("Client Error", "Unable to create, got empty response body")
    return
  }

  ${
    resource.api.createThenUpdate
      ? dedent`
          var created ${modelName}
          resp.Diagnostics.Append(created.Fill(ctx, *httpResp.JSON201)...)
          if resp.Diagnostics.HasError() {
            return
          }
          data.Id = created.Id
          resp.Diagnostics.Append(resp.State.Set(ctx, &created)...)
          if resp.Diagnostics.HasError() {
            return
          }

          updateBody, updateDiags := r.getUpdateJSONRequestBody(ctx, data)
          resp.Diagnostics.Append(updateDiags...)
          if resp.Diagnostics.HasError() {
            return
          } else if updateBody == nil {
            resp.Diagnostics.AddError("Provider Error", "getUpdateJSONRequestBody returned a nil body")
            return
          }

          updateResp, err := r.apiClient.${resource.api.updateMethod}WithResponse(${createThenUpdateParams.join(",")})
          if err != nil {
            resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update, got error: %s", err))
            return
          } else if updateResp.StatusCode() != http.StatusOK {
            resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update, got status code %d: %s", updateResp.StatusCode(), string(updateResp.Body)))
            return
          } else if updateResp.JSON200 == nil {
            resp.Diagnostics.AddError("Client Error", "Unable to update, got empty response body")
            return
          }

          resp.Diagnostics.Append(data.Fill(ctx, *updateResp.JSON200)...)
          if resp.Diagnostics.HasError() {
            return
          }
        `
      : dedent`
          resp.Diagnostics.Append(data.Fill(ctx, *httpResp.JSON201)...)
          if resp.Diagnostics.HasError() {
            return
          }
        `
  }

  resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
${
  resource.generate?.postCreateHook
    ? `
  // Runs after the state is saved, so an error here keeps the resource in state.
  resp.Diagnostics.Append(r.postCreate(ctx, planned, data)...)
`
    : ""
}}

func (r *${resourceName}) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
  var data ${modelName}

  resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
  if resp.Diagnostics.HasError() {
    return
  }

  ${match(resource.api)
    .with(
      { readStrategy: "custom" },
      () => dedent`
        resp.Diagnostics.Append(r.read(ctx, &data)...)
        if resp.Diagnostics.HasError() {
          return
        }

        resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
        return
      `,
    )
    .with(
      { readStrategy: "paginate" },
      (api) => dedent`
        var responseData *apiclient.${api.readModel ?? api.model}

        err := retry.Do(
          func() error {
            params := &apiclient.${api.readMethod}Params{
              Limit: ptr.Ptr(int64(100)),
            }

            for {
              httpResp, err := r.apiClient.${
                api.readMethod
              }WithResponse(${readRequestParams.join(",")})
              if err != nil {
                return fmt.Errorf("Unable to read, got error: %s", err)
              } else if httpResp.StatusCode() != http.StatusOK {
                return fmt.Errorf("Unable to read, got status code %d: %s", httpResp.StatusCode(), string(httpResp.Body))
              } else if httpResp.JSON200 == nil {
                return fmt.Errorf("Unable to read, got empty response body")
              }

              for _, responseDataItem := range httpResp.JSON200.Data {
                if r.resourceMatch(data, responseDataItem) {
                  responseData = &responseDataItem
                  break
                }
              }

              if v := getBool(httpResp.JSON200.HasMore); !v {
                break
              }

              if v := getString(httpResp.JSON200.${
                api.readCursorParam ?? "LastId"
              }); v != "" {
                params.After = &v
              }
            }

            if responseData == nil {
              return fmt.Errorf("Unable to read, could not find resource in the list")
            }

            return nil
          },
          retry.Delay(5*time.Second),
        )

        if err != nil {
          resp.Diagnostics.AddError("Client Error", err.Error())
          return
        }
      `,
    )
    .otherwise(
      (api) => dedent`
        httpResp, err := r.apiClient.${
          api.readMethod
        }WithResponse(${readRequestParams.join(",")})
        if err != nil {
          resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read, got error: %s", err))
          return
        } else if httpResp.StatusCode() == http.StatusNotFound {
          resp.State.RemoveResource(ctx)
          return
        } else if httpResp.StatusCode() != http.StatusOK {
          resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read, got status code %d: %s", httpResp.StatusCode(), string(httpResp.Body)))
          return
        } else if httpResp.JSON200 == nil {
          resp.Diagnostics.AddError("Client Error", "Unable to read, got empty response body")
          return
        }

        responseData := httpResp.JSON200
      `,
    )}

  ${match(resource.api)
    .with({ readStrategy: "custom" }, () => ``)
    .otherwise(
      () => dedent`
        if responseData == nil {
          resp.Diagnostics.AddError("Client Error", "Unable to read, could not find resource in the list")
          return
        }

        resp.Diagnostics.Append(data.Fill(ctx, *responseData)...)
        if resp.Diagnostics.HasError() {
          return
        }
        ${
          resource.generate?.postReadHook
            ? `
        resp.Diagnostics.Append(r.postRead(ctx, &data, *responseData)...)
        if resp.Diagnostics.HasError() {
          return
        }
        `
            : ""
        }
        resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
      `,
    )}
}

func (r *${resourceName}) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
  ${
    resource.api.updateMethod
      ? dedent`
      var data ${modelName}

      resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
      if resp.Diagnostics.HasError() {
        return
      }

      body, diags := r.getUpdateJSONRequestBody(ctx, data)
      resp.Diagnostics.Append(diags...)
      if resp.Diagnostics.HasError() {
        return
      }

      httpResp, err := r.apiClient.${
        resource.api.updateMethod
      }WithResponse(${updateRequestParams.join(",")})
      if err != nil {
        resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update, got error: %s", err))
        return
      } else if httpResp.StatusCode() != http.StatusOK {
        resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update, got status code %d: %s", httpResp.StatusCode(), string(httpResp.Body)))
        return
      } else if httpResp.JSON200 == nil {
        resp.Diagnostics.AddError("Client Error", "Unable to update, got empty response body")
        return
      }

      resp.Diagnostics.Append(data.Fill(ctx, *httpResp.JSON200)...)
      if resp.Diagnostics.HasError() {
        return
      }

      resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
      `.trim()
      : dedent`
      resp.Diagnostics.AddError("Not Supported", "Update is not supported for this resource")
      `
  }
}

func (r *${resourceName}) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
  ${
    resource.api.deleteMethod
      ? dedent`
      var data ${modelName}

      resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
      if resp.Diagnostics.HasError() {
        return
      }

      httpResp, err := r.apiClient.${
        resource.api.deleteMethod
      }WithResponse(${deleteRequestParams.join(",")})
      if err != nil {
        resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete, got error: %s", err))
        return
      } else if httpResp.StatusCode() == http.StatusNotFound {
        return
      } else if httpResp.StatusCode() != http.${resource.api.deleteStatus ?? "StatusNoContent"} {
        resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete, got status code %d: %s", httpResp.StatusCode(), string(httpResp.Body)))
        return
      }
      `
      : dedent`
      resp.Diagnostics.AddWarning("Not Supported", "Delete is not supported for this resource. Please manually delete the resource.")
      `
  }
}

${match(resource.import)
  .with(
    { url: P.nonNullable, targetAttributes: [P.any] },
    ({ url, targetAttributes }) => {
      return `
        func (r *${resourceName}) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
          intresource.ImportState1Part(
            "${url}",
            "${targetAttributes[0]}", "${targetAttributes[0]}",
          )(ctx, req, resp)
        }
      `;
    },
  )
  .with(
    { url: P.optional(P.nullish), targetAttributes: [P.any] },
    ({ targetAttributes }) => {
      return `
        func (r *${resourceName}) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
          intresource.ImportState1PartPassthrough("${targetAttributes[0]}")(ctx, req, resp)
        }
      `;
    },
  )
  .with(
    { url: P.nonNullable, targetAttributes: [P.any, P.any] },
    ({ url, targetAttributes }) => {
      return `
        func (r *${resourceName}) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
          intresource.ImportState2Part(
            "${url}",
            "${targetAttributes[0]}", "${targetAttributes[0]}",
            "${targetAttributes[1]}", "${targetAttributes[1]}",
          )(ctx, req, resp)
        }
      `;
    },
  )
  .with(
    { url: P.optional(P.nullish), targetAttributes: [P.any, P.any] },
    ({ targetAttributes }) => {
      return `
        func (r *${resourceName}) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
          intresource.ImportState2PartPath("${targetAttributes[0]}", "${targetAttributes[1]}")(ctx, req, resp)
        }
      `;
    },
  )
  .with(
    { url: P.nonNullable, targetAttributes: [P.any, P.any, P.any] },
    ({ url, targetAttributes }) => {
      return `
        func (r *${resourceName}) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
          intresource.ImportState3Part(
            "${url}",
            "${targetAttributes[0]}", "${targetAttributes[0]}",
            "${targetAttributes[1]}", "${targetAttributes[1]}",
            "${targetAttributes[2]}", "${targetAttributes[2]}",
          )(ctx, req, resp)
        }
      `;
    },
  )
  .with(
    { url: P.optional(P.nullish), targetAttributes: [P.any, P.any, P.any] },
    ({ targetAttributes }) => {
      return `
        func (r *${resourceName}) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
          intresource.ImportState3PartPath("${targetAttributes[0]}", "${targetAttributes[1]}", "${targetAttributes[2]}")(ctx, req, resp)
        }
      `;
    },
  )
  .otherwise(() => "")}

${generateResourceModel({ resource })}
`;
}

function generateProvider({
  resources,
  dataSources,
}: {
  resources: Array<Resource>;
  dataSources: Array<DataSource>;
}) {
  console.log("Generating provider...");
  return `
// Code generated by providergen. DO NOT EDIT.
package provider

var (
	AutoGeneratedResources = []func() resource.Resource{
		${resources
      .sort((a, b) => a.name.localeCompare(b.name))
      .map((resource) => `New${camelize(resource.name)}Resource,`)
      .join("\n")}
	}
	AutoGeneratedDataSources = []func() datasource.DataSource{
		${dataSources
      .sort((a, b) => a.name.localeCompare(b.name))
      .map((dataSource) => `New${camelize(dataSource.name)}DataSource,`)
      .join("\n")}
	}
)
`;
}

async function writeAndFormatGoFile(destination: URL, code: string) {
  await Bun.write(destination, code);
  await Bun.$`go fmt ${destination.pathname}`;
  await Bun.$`go tool goimports -w ${destination.pathname}`;
}

async function main() {
  const { values } = parseArgs({
    args: Bun.argv,
    options: {
      filter: {
        type: "string",
      },
    },
    strict: true,
    allowPositionals: true,
  });

  await Promise.all([
    ...DATASOURCES.map((dataSource) => {
      if (values.filter && values.filter !== dataSource.name) {
        return;
      }

      const code = generateDataSource({ dataSource });
      return writeAndFormatGoFile(
        new URL(
          `../provider/data_source_${dataSource.name}_gen.go`,
          import.meta.url,
        ),
        code,
      );
    }),
    ...RESOURCES.map((resource) => {
      if (values.filter && values.filter !== resource.name) {
        return;
      }

      const code = generateResource({ resource });
      return writeAndFormatGoFile(
        new URL(
          `../provider/resource_${resource.name}_gen.go`,
          import.meta.url,
        ),
        code,
      );
    }),
    (() => {
      const code = generateProvider({
        resources: RESOURCES,
        dataSources: DATASOURCES,
      });
      return writeAndFormatGoFile(
        new URL(`../provider/provider_gen.go`, import.meta.url),
        code,
      );
    })(),
  ]);
}

await main()
  .then(() => {
    console.log("✨ Done");
    process.exit(0);
  })
  .catch((err) => {
    console.error(err);
    process.exit(1);
  });
