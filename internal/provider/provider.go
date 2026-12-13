// Package provider implements the PirateTM Terraform provider.
package provider

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

// Environment variables the provider reads when its configuration leaves a
// setting out.
const (
	EnvEndpoint  = "PIRATETM_ENDPOINT"
	EnvToken     = "PIRATETM_TOKEN"
	EnvProjectID = "PIRATETM_PROJECT_ID"
)

var _ provider.Provider = (*piratetmProvider)(nil)

type piratetmProvider struct {
	version string
}

// New returns the provider factory (version is set at build time).
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &piratetmProvider{version: version} }
}

type providerModel struct {
	Endpoint   types.String `tfsdk:"endpoint"`
	Token      types.String `tfsdk:"token"`
	ProjectID  types.String `tfsdk:"project_id"`
	MaxRetries types.Int64  `tfsdk:"max_retries"`
}

func (p *piratetmProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "piratetm"
	resp.Version = p.version
}

func (p *piratetmProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage PirateTM cloud infrastructure — servers, networks, firewalls, DNS, " +
			"object storage, load balancers and managed clusters — as code.\n\n" +
			"Authenticate with a personal API token issued in the customer area (Profile → API tokens). " +
			"A **write** token is needed to create and change resources; a read token is enough for data sources.",
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Address of the site your account lives on, e.g. `https://piratetm.com`. " +
					"Defaults to the `" + EnvEndpoint + "` environment variable, then to `" + client.DefaultEndpoint + "`.",
			},
			"token": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: "Personal API token (`tvp_…`). Defaults to the `" + EnvToken + "` environment variable. " +
					"Prefer the environment variable: a token in a configuration file ends up in version control.",
			},
			"project_id": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Cloud project resources are created in when they do not name one. " +
					"Defaults to the `" + EnvProjectID + "` environment variable, then to the account's default project.",
			},
			"max_retries": schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: "How many times a rate-limited or temporarily failed request is repeated (default 5, 0–20). " +
					"A request that creates a resource is only repeated when it was refused before it was processed.",
			},
		},
	}
}

func (p *piratetmProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for _, unknown := range []struct {
		value types.String
		name  string
	}{{cfg.Endpoint, "endpoint"}, {cfg.Token, "token"}, {cfg.ProjectID, "project_id"}} {
		if unknown.value.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(unknown.name), "Unknown provider setting",
				"The provider cannot be configured with a value that is only known after apply. "+
					"Set "+unknown.name+" statically or through its environment variable.")
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	endpoint := firstNonEmpty(cfg.Endpoint.ValueString(), os.Getenv(EnvEndpoint), client.DefaultEndpoint)
	token := firstNonEmpty(cfg.Token.ValueString(), os.Getenv(EnvToken))
	project := firstNonEmpty(cfg.ProjectID.ValueString(), os.Getenv(EnvProjectID))
	if token == "" {
		resp.Diagnostics.AddAttributeError(path.Root("token"), "Missing API token",
			"Set the "+EnvToken+" environment variable (or the token setting) to a personal API token. "+
				"Issue one in the customer area: Profile → API tokens.")
		return
	}
	retries := int64(client.DefaultMaxRetries)
	if !cfg.MaxRetries.IsNull() && !cfg.MaxRetries.IsUnknown() {
		retries = cfg.MaxRetries.ValueInt64()
		if retries < 0 || retries > 20 {
			resp.Diagnostics.AddAttributeError(path.Root("max_retries"), "Invalid max_retries", "Use a number from 0 to 20.")
			return
		}
		if retries == 0 {
			retries = -1 // no retries
		}
	}
	c, err := client.New(client.Config{
		Endpoint:   endpoint,
		Token:      token,
		ProjectID:  project,
		MaxRetries: int(retries),
		UserAgent: fmt.Sprintf("terraform-provider-piratetm/%s (+https://github.com/piratetm/piratetm-tf-provider) terraform/%s",
			p.version, req.TerraformVersion),
	})
	if err != nil {
		resp.Diagnostics.AddError("Invalid provider configuration", err.Error())
		return
	}
	data := &providerData{client: c}
	resp.ResourceData = data
	resp.DataSourceData = data
}

func (p *piratetmProvider) Resources(_ context.Context) []func() resource.Resource {
	return resources
}

func (p *piratetmProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return dataSources
}

// providerData is what resources and data sources get from Configure.
type providerData struct {
	client *client.Client
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
