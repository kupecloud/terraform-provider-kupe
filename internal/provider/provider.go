// Package provider implements the Terraform provider for kupe.
package provider

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

var _ provider.Provider = &KupeProvider{}

// KupeProvider defines the kupe Terraform provider.
type KupeProvider struct {
	version string
}

// KupeProviderModel maps the provider schema to Go types.
type KupeProviderModel struct {
	Host   types.String `tfsdk:"host"`
	Tenant types.String `tfsdk:"tenant"`
	APIKey types.String `tfsdk:"api_key"`
	Token  types.String `tfsdk:"token"`
}

// New creates a new provider instance.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &KupeProvider{version: version}
	}
}

func (p *KupeProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "kupe"
	resp.Version = p.version
}

func (p *KupeProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a Kupe Cloud tenant: apps and their environments, clusters, jobs, databases, the container registry, secrets, members, API keys and alert notifications.",
		Attributes: map[string]schema.Attribute{
			"host": schema.StringAttribute{
				Description: "Kupe API URL, for example `https://api.kupe.cloud`. Plain HTTP is accepted only for `localhost` and loopback addresses. Can also be set with `KUPE_HOST`.",
				Optional:    true,
			},
			"tenant": schema.StringAttribute{
				Description: "Tenant name. Can also be set with `KUPE_TENANT`.",
				Optional:    true,
			},
			"api_key": schema.StringAttribute{
				Description: "API key to authenticate with. Cannot be combined with `token`. Can also be set with `KUPE_API_KEY`.",
				Optional:    true,
				Sensitive:   true,
			},
			"token": schema.StringAttribute{
				Description: "OIDC bearer token, for an API that has OIDC authentication turned on. Kupe Cloud does not accept it; use `api_key`. Cannot be combined with `api_key`. Can also be set with `KUPE_TOKEN`.",
				Optional:    true,
				Sensitive:   true,
			},
		},
	}
}

func (p *KupeProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config KupeProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// A provider attribute wired to another resource's not-yet-known
	// output is Unknown at configure time. stringValueOrEnv would silently
	// treat that as "unset" and fall back to the environment — potentially
	// configuring the client against the wrong tenant/credentials, or
	// surfacing a misleading "missing host". Detect it explicitly and tell
	// the user the value must be resolvable during planning.
	addUnknownConfigErrors(config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	host := stringValueOrEnv(config.Host, "KUPE_HOST")
	tenant := stringValueOrEnv(config.Tenant, "KUPE_TENANT")
	apiKey := stringValueOrEnv(config.APIKey, "KUPE_API_KEY")
	token := stringValueOrEnv(config.Token, "KUPE_TOKEN")

	if host == "" {
		resp.Diagnostics.AddError("missing host", "Set host in the provider block or the KUPE_HOST environment variable.")
		return
	}
	if tenant == "" {
		resp.Diagnostics.AddError("missing tenant", "Set tenant in the provider block or the KUPE_TENANT environment variable.")
		return
	}

	normalizedHost, err := normalizeHost(host)
	if err != nil {
		resp.Diagnostics.AddError("invalid host", err.Error())
		return
	}

	authToken, err := selectAuthToken(apiKey, token)
	if err != nil {
		resp.Diagnostics.AddError("invalid authentication", err.Error())
		return
	}

	c := client.New(normalizedHost, tenant, authToken)
	resp.DataSourceData = c
	resp.ResourceData = c
}

// configureClient is the Configure of every resource and data source: the
// client the provider's Configure built, or nil before the provider is
// configured (the framework calls Configure early with no data).
func configureClient(providerData any, diags *diag.Diagnostics) *client.Client {
	if providerData == nil {
		return nil
	}
	c, ok := providerData.(*client.Client)
	if !ok {
		diags.AddError("unexpected provider data type", fmt.Sprintf("expected *client.Client, got %T", providerData))
		return nil
	}
	return c
}

func (p *KupeProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewClusterResource,
		NewAppResource,
		NewAppEnvironmentResource,
		NewJobResource,
		NewRunNameResource,
		NewSecretResource,
		NewTenantMemberResource,
		NewAPIKeyResource,
		NewAlertmanagerReceiverResource,
		NewAlertmanagerRoutesResource,
		NewAlertmanagerGlobalResource,
		NewDatabaseResource,
		NewDatabaseBindingResource,
		NewDatabaseBackupResource,
		NewRegistryResource,
		NewRegistryBindingResource,
		NewRegistryTokenResource,
		NewClusterAccessTokenResource,
	}
}

func (p *KupeProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewTenantDataSource,
		NewClusterDataSource,
		NewPlanDataSource,
		NewDatabaseDataSource,
		NewDatabaseBackupDataSource,
		NewRegistryDataSource,
		NewAppImageDataSource,
		NewAppDataSource,
		NewAppEnvironmentDataSource,
		NewJobDataSource,
		NewRunNameDataSource,
	}
}

// addUnknownConfigErrors appends an attribute error for every provider
// config value that is Unknown at Configure time (typically wired to
// another resource's not-yet-known output). Such a value cannot be
// resolved during planning, and silently falling back to the environment
// (see stringValueOrEnv) risks pointing the client at the wrong
// tenant/credentials, so we fail with an actionable message instead.
func addUnknownConfigErrors(config KupeProviderModel, diags *diag.Diagnostics) {
	for _, a := range []struct {
		name string
		p    path.Path
		v    types.String
	}{
		{"host", path.Root("host"), config.Host},
		{"tenant", path.Root("tenant"), config.Tenant},
		{"api_key", path.Root("api_key"), config.APIKey},
		{"token", path.Root("token"), config.Token},
	} {
		if a.v.IsUnknown() {
			diags.AddAttributeError(
				a.p,
				"provider configuration value not yet known",
				fmt.Sprintf("%q depends on a value that is only known after apply, so the provider "+
					"cannot be configured during planning. Set it to a fixed value, or leave it unset to "+
					"read its KUPE_* environment variable.", a.name),
			)
		}
	}
}

// stringValueOrEnv returns the Terraform config value if set, otherwise the env var.
func stringValueOrEnv(v types.String, envKey string) string {
	if !v.IsNull() && !v.IsUnknown() {
		return v.ValueString()
	}
	return os.Getenv(envKey)
}

func selectAuthToken(apiKey, token string) (string, error) {
	switch {
	case apiKey != "" && token != "":
		return "", fmt.Errorf("set either api_key or token, not both")
	case apiKey != "":
		return apiKey, nil
	case token != "":
		return token, nil
	default:
		return "", fmt.Errorf("set api_key or token in the provider block, or the KUPE_API_KEY or KUPE_TOKEN environment variable")
	}
}

func normalizeHost(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("host must not be empty")
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("host must be a valid URL: %w", err)
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("host must be an absolute URL including scheme and host, for example https://api.kupe.cloud")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("host must not include user information")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("host must not include query parameters or fragments")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", fmt.Errorf("host must not include a path")
	}

	hostname := parsed.Hostname()
	if hostname == "" {
		return "", fmt.Errorf("host must include a valid hostname")
	}

	switch parsed.Scheme {
	case "https":
	case "http":
		if !isLocalDevelopmentHost(hostname) {
			return "", fmt.Errorf("host must use https; plain http is accepted only for localhost and loopback addresses")
		}
	default:
		return "", fmt.Errorf("host must use https, or http for localhost and loopback addresses")
	}

	return parsed.Scheme + "://" + parsed.Host, nil
}

func isLocalDevelopmentHost(host string) bool {
	if host == "localhost" {
		return true
	}

	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
