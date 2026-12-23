package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	datasourceschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	resourceschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

var (
	_ datasource.DataSource = &AppDataSource{}
	_ datasource.DataSource = &AppEnvironmentDataSource{}
)

// AppDataSource is data.kupe_app: one app by name.
type AppDataSource struct {
	client *client.Client
}

type AppDataSourceModel struct {
	Tags               types.Map    `tfsdk:"tags"`
	Name               types.String `tfsdk:"name"`
	DeletionProtection types.Bool   `tfsdk:"deletion_protection"`
	Phase              types.String `tfsdk:"phase"`
	CreatedAt          types.String `tfsdk:"created_at"`
}

func NewAppDataSource() datasource.DataSource {
	return &AppDataSource{}
}

func (d *AppDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_app"
}

func (d *AppDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = datasourceschema.Schema{
		Description: "Reads a Kupe app by name. Read each place it runs with `kupe_app_environment`.",
		Attributes: map[string]datasourceschema.Attribute{
			"tags":                datasourceschema.MapAttribute{ElementType: types.StringType, Computed: true, Description: "Tags on the app."},
			"name":                datasourceschema.StringAttribute{Required: true, Validators: appNameValidators(32), Description: "App name to look up."},
			"deletion_protection": datasourceschema.BoolAttribute{Computed: true, Description: "Whether deletion protection is on, so the platform refuses to delete the app."},
			"phase":               datasourceschema.StringAttribute{Computed: true, Description: "Current app phase."},
			"created_at":          datasourceschema.StringAttribute{Computed: true, Description: "Timestamp when the app was created."},
		},
	}
}

func (d *AppDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = configureClient(req.ProviderData, &resp.Diagnostics)
}

func (d *AppDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config AppDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app, _, err := d.client.GetApp(ctx, config.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("failed to read app", apiErrorDetail(err))
		return
	}
	var mapped AppResourceModel
	mapAppToState(app, "", &mapped)
	state := AppDataSourceModel{Tags: mapped.Tags, Name: mapped.Name, DeletionProtection: mapped.DeletionProtection, Phase: mapped.Phase, CreatedAt: mapped.CreatedAt}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// AppEnvironmentDataSource is data.kupe_app_environment: one environment of
// an app, by the app's and the environment's names.
type AppEnvironmentDataSource struct {
	client *client.Client
}

// AppEnvironmentDataSourceModel is the resource's model without the
// resource-only `etag` and `timeouts`.
type AppEnvironmentDataSourceModel struct {
	Tags                  types.Map    `tfsdk:"tags"`
	App                   types.String `tfsdk:"app"`
	Name                  types.String `tfsdk:"name"`
	Cluster               types.String `tfsdk:"cluster"`
	DeletionProtection    types.Bool   `tfsdk:"deletion_protection"`
	DeploymentRevision    types.Int64  `tfsdk:"deployment_revision"`
	Runtime               types.Object `tfsdk:"runtime"`
	Secrets               types.List   `tfsdk:"secrets"`
	Databases             types.List   `tfsdk:"databases"`
	DatabaseStatus        types.List   `tfsdk:"database_status"`
	Domains               types.Set    `tfsdk:"domains"`
	Namespace             types.String `tfsdk:"namespace"`
	Address               types.String `tfsdk:"address"`
	Phase                 types.String `tfsdk:"phase"`
	DeploymentPhase       types.String `tfsdk:"deployment_phase"`
	DeploymentReason      types.String `tfsdk:"deployment_reason"`
	RequestedRelease      types.String `tfsdk:"requested_release"`
	ActiveRelease         types.String `tfsdk:"active_release"`
	LastSuccessfulRelease types.String `tfsdk:"last_successful_release"`
	RecoveryPhase         types.String `tfsdk:"recovery_phase"`
	RecoveryRelease       types.String `tfsdk:"recovery_release"`
}

func NewAppEnvironmentDataSource() datasource.DataSource {
	return &AppEnvironmentDataSource{}
}

func (d *AppEnvironmentDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_app_environment"
}

// Schema is the resource's schema read back as computed attributes, so the
// two never drift; only `app` and `name` are set, and the resource-only
// `etag` and `timeouts` are left out. No attribute holds a secret value:
// `secrets` are Vault paths and `secret_key_ref` names a key.
func (d *AppEnvironmentDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	var source resource.SchemaResponse
	(&AppEnvironmentResource{}).Schema(ctx, resource.SchemaRequest{}, &source)
	attrs := map[string]datasourceschema.Attribute{
		"tags": datasourceschema.MapAttribute{ElementType: types.StringType, Computed: true, Description: "Tags on the environment."},
		"app":  datasourceschema.StringAttribute{Required: true, Validators: appNameValidators(32), Description: "Name of the app the environment belongs to."},
		"name": datasourceschema.StringAttribute{Required: true, Validators: appNameValidators(20), Description: "Environment name to look up."},
	}
	for key, attribute := range source.Schema.Attributes {
		switch key {
		case "tags", "app", "name", "etag", "timeouts":
			continue
		}
		computed, err := computedDataSourceAttribute(attribute)
		if err != nil {
			resp.Diagnostics.AddError("app environment data source schema", fmt.Sprintf("Attribute %q: %s. This is a bug in the provider.", key, err))
			return
		}
		attrs[key] = computed
	}
	// The resource's words for these say what to set; a read says what is.
	for key, description := range map[string]string{
		"cluster":             "Cluster that runs the environment.",
		"deletion_protection": "Whether deletion protection is on, so the platform refuses to delete the environment.",
		"deployment_revision": "The environment's deployment revision. The `kupe_app_environment` resource increases it by one to retry a deployment.",
		"secrets":             "Vault paths the app references. Their values are never read.",
		"domains":             "Custom hostnames the environment serves.",
	} {
		described, err := withDescription(attrs[key], description)
		if err != nil {
			resp.Diagnostics.AddError("app environment data source schema", fmt.Sprintf("Attribute %q: %s. This is a bug in the provider.", key, err))
			return
		}
		attrs[key] = described
	}
	resp.Schema = datasourceschema.Schema{
		Description: "Reads one environment of a Kupe app by the app's and the environment's names: its settings, address and releases. Secret values are never read; `secrets` lists Vault paths only.",
		Attributes:  attrs,
	}
}

// computedDataSourceAttribute turns a resource attribute into the computed
// data source attribute of the same type, description and sensitivity, its
// nested attributes included.
func computedDataSourceAttribute(attribute resourceschema.Attribute) (datasourceschema.Attribute, error) {
	nested := func(attributes map[string]resourceschema.Attribute) (map[string]datasourceschema.Attribute, error) {
		out := make(map[string]datasourceschema.Attribute, len(attributes))
		for key, child := range attributes {
			computed, err := computedDataSourceAttribute(child)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			out[key] = computed
		}
		return out, nil
	}
	switch a := attribute.(type) {
	case resourceschema.StringAttribute:
		return datasourceschema.StringAttribute{Computed: true, Sensitive: a.Sensitive, Description: a.Description}, nil
	case resourceschema.Int64Attribute:
		return datasourceschema.Int64Attribute{Computed: true, Sensitive: a.Sensitive, Description: a.Description}, nil
	case resourceschema.BoolAttribute:
		return datasourceschema.BoolAttribute{Computed: true, Sensitive: a.Sensitive, Description: a.Description}, nil
	case resourceschema.ListAttribute:
		return datasourceschema.ListAttribute{Computed: true, Sensitive: a.Sensitive, ElementType: a.ElementType, Description: a.Description}, nil
	case resourceschema.SetAttribute:
		return datasourceschema.SetAttribute{Computed: true, Sensitive: a.Sensitive, ElementType: a.ElementType, Description: a.Description}, nil
	case resourceschema.MapAttribute:
		return datasourceschema.MapAttribute{Computed: true, Sensitive: a.Sensitive, ElementType: a.ElementType, Description: a.Description}, nil
	case resourceschema.SingleNestedAttribute:
		attributes, err := nested(a.Attributes)
		if err != nil {
			return nil, err
		}
		return datasourceschema.SingleNestedAttribute{Computed: true, Sensitive: a.Sensitive, Attributes: attributes, Description: a.Description}, nil
	case resourceschema.ListNestedAttribute:
		attributes, err := nested(a.NestedObject.Attributes)
		if err != nil {
			return nil, err
		}
		return datasourceschema.ListNestedAttribute{Computed: true, Sensitive: a.Sensitive, NestedObject: datasourceschema.NestedAttributeObject{Attributes: attributes}, Description: a.Description}, nil
	}
	return nil, fmt.Errorf("no computed form for %T", attribute)
}

// withDescription is attribute with its description replaced.
func withDescription(attribute datasourceschema.Attribute, description string) (datasourceschema.Attribute, error) {
	switch a := attribute.(type) {
	case datasourceschema.StringAttribute:
		a.Description = description
		return a, nil
	case datasourceschema.Int64Attribute:
		a.Description = description
		return a, nil
	case datasourceschema.BoolAttribute:
		a.Description = description
		return a, nil
	case datasourceschema.SetAttribute:
		a.Description = description
		return a, nil
	case datasourceschema.ListNestedAttribute:
		a.Description = description
		return a, nil
	}
	return nil, fmt.Errorf("cannot replace the description of %T", attribute)
}

func (d *AppEnvironmentDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = configureClient(req.ProviderData, &resp.Diagnostics)
}

func (d *AppEnvironmentDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config AppEnvironmentDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	env, _, err := d.client.GetAppEnvironment(ctx, config.App.ValueString(), config.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("failed to read app environment", apiErrorDetail(err))
		return
	}
	var m AppEnvironmentResourceModel
	mapAppEnvironmentToState(env, "", &m)
	state := AppEnvironmentDataSourceModel{
		Tags: m.Tags, App: m.App, Name: m.Name, Cluster: m.Cluster,
		DeletionProtection: m.DeletionProtection, DeploymentRevision: m.DeploymentRevision,
		Runtime: m.Runtime, Secrets: m.Secrets, Databases: m.Databases, DatabaseStatus: m.DatabaseStatus, Domains: m.Domains,
		Namespace: m.Namespace, Address: m.Address, Phase: m.Phase,
		DeploymentPhase: m.DeploymentPhase, DeploymentReason: m.DeploymentReason,
		RequestedRelease: m.RequestedRelease, ActiveRelease: m.ActiveRelease, LastSuccessfulRelease: m.LastSuccessfulRelease,
		RecoveryPhase: m.RecoveryPhase, RecoveryRelease: m.RecoveryRelease,
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
