package sentry

import (
	"context"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/jianyuan/go-sentry/v2/sentry"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/providerdata"
	"github.com/jianyuan/terraform-provider-sentry/internal/sentryclient"
)

func init() {
	// Set descriptions to support markdown syntax, this will be used in document generation
	// and the language server.
	schema.DescriptionKind = schema.StringMarkdown
}

// NewProvider returns a *schema.Provider.
func NewProvider(version string) func() *schema.Provider {
	return func() *schema.Provider {
		p := &schema.Provider{
			Schema: map[string]*schema.Schema{
				"token": {
					Description: "The authentication token used to connect to Sentry. The value can be sourced from " +
						"the `SENTRY_AUTH_TOKEN` environment variable. If neither is set, the provider uses the " +
						"[Sentry CLI](https://cli.sentry.dev/) login when the `sentry` binary is on `PATH` and is " +
						"logged in to the same host as `base_url`.",
					Type:        schema.TypeString,
					Optional:    true,
					DefaultFunc: schema.MultiEnvDefaultFunc([]string{"SENTRY_AUTH_TOKEN", "SENTRY_TOKEN"}, nil),
					Sensitive:   true,
				},
				"base_url": {
					Description: "The target Sentry Base API URL in the format `https://[hostname]/api/`. " +
						"The default value is `https://sentry.io/api/`. The value must be provided when working with " +
						"Sentry On-Premise. The value can be sourced from the `SENTRY_BASE_URL` environment variable.",
					Type:        schema.TypeString,
					Optional:    true,
					DefaultFunc: schema.EnvDefaultFunc("SENTRY_BASE_URL", "https://sentry.io/api/"),
				},
			},

			ResourcesMap: map[string]*schema.Resource{
				"sentry_dashboard":                 resourceSentryDashboard(),
				"sentry_metric_alert":              resourceSentryMetricAlert(),
				"sentry_organization_code_mapping": resourceSentryOrganizationCodeMapping(),
				"sentry_organization_member":       resourceSentryOrganizationMember(),
				"sentry_organization":              resourceSentryOrganization(),
				"sentry_plugin":                    resourceSentryPlugin(),
				"sentry_team":                      resourceSentryTeam(),
			},

			DataSourcesMap: map[string]*schema.Resource{
				"sentry_dashboard":    dataSourceSentryDashboard(),
				"sentry_metric_alert": dataSourceSentryMetricAlert(),
			},
		}

		p.ConfigureContextFunc = configure(version, p)

		return p
	}
}

func configure(version string, p *schema.Provider) func(context.Context, *schema.ResourceData) (interface{}, diag.Diagnostics) {
	return func(ctx context.Context, d *schema.ResourceData) (interface{}, diag.Diagnostics) {
		baseUrl := d.Get("base_url").(string)
		token := d.Get("token").(string)
		if token == "" {
			token = sentryclient.TokenFromCLI(ctx, baseUrl)
		}

		config := sentryclient.Config{
			UserAgent: p.UserAgent("terraform-provider-sentry", version),
			Token:     token,
		}

		httpClient := config.HttpClient(ctx)

		// Old Sentry client
		var client *sentry.Client
		var err error
		if baseUrl == "" {
			client = sentry.NewClient(httpClient)
		} else {
			client, err = sentry.NewOnPremiseClient(baseUrl, httpClient)
			if err != nil {
				return nil, diag.FromErr(err)
			}
		}

		// New Sentry client
		apiClient, err := apiclient.NewClientWithResponses(
			client.BaseURL.String(),
			apiclient.WithHTTPClient(httpClient),
		)
		if err != nil {
			return nil, diag.FromErr(err)
		}

		providerData := &providerdata.ProviderData{
			Client:    client,
			ApiClient: apiClient,
		}

		if err != nil {
			return nil, diag.FromErr(err)
		}

		return providerData, nil
	}
}
