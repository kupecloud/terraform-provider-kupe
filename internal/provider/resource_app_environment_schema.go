package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

// Environment schema and request planning are independent of release waiting.
type AppEnvironmentResource struct {
	managedResource[AppEnvironmentResourceModel, client.AppEnvironment]
}

type AppEnvironmentResourceModel struct {
	Tags                  types.Map      `tfsdk:"tags"`
	App                   types.String   `tfsdk:"app"`
	Name                  types.String   `tfsdk:"name"`
	Cluster               types.String   `tfsdk:"cluster"`
	DeletionProtection    types.Bool     `tfsdk:"deletion_protection"`
	DeploymentRevision    types.Int64    `tfsdk:"deployment_revision"`
	Runtime               types.Object   `tfsdk:"runtime"`
	Secrets               types.List     `tfsdk:"secrets"`
	Databases             types.List     `tfsdk:"databases"`
	DatabaseStatus        types.List     `tfsdk:"database_status"`
	Domains               types.Set      `tfsdk:"domains"`
	Namespace             types.String   `tfsdk:"namespace"`
	Address               types.String   `tfsdk:"address"`
	Phase                 types.String   `tfsdk:"phase"`
	DeploymentPhase       types.String   `tfsdk:"deployment_phase"`
	DeploymentReason      types.String   `tfsdk:"deployment_reason"`
	RequestedRelease      types.String   `tfsdk:"requested_release"`
	ActiveRelease         types.String   `tfsdk:"active_release"`
	LastSuccessfulRelease types.String   `tfsdk:"last_successful_release"`
	RecoveryPhase         types.String   `tfsdk:"recovery_phase"`
	RecoveryRelease       types.String   `tfsdk:"recovery_release"`
	ETag                  types.String   `tfsdk:"etag"`
	Timeouts              timeouts.Value `tfsdk:"timeouts"`
}

var appQuantityTypes = map[string]attr.Type{"cpu": types.StringType, "memory": types.StringType}
var appResourcesTypes = map[string]attr.Type{"requests": types.ObjectType{AttrTypes: appQuantityTypes}, "limits": types.ObjectType{AttrTypes: appQuantityTypes}}
var appKeyRefTypes = map[string]attr.Type{"secret": types.StringType, "key": types.StringType}
var appEnvTypes = map[string]attr.Type{"name": types.StringType, "value": types.StringType, "secret_key_ref": types.ObjectType{AttrTypes: appKeyRefTypes}}
var appSecretTypes = map[string]attr.Type{"name": types.StringType, "path": types.StringType}
var appDatabaseTypes = map[string]attr.Type{"name": types.StringType, "database": types.StringType, "logical_database": types.StringType, "env": types.StringType}
var appDatabaseStatusTypes = map[string]attr.Type{"name": types.StringType, "phase": types.StringType, "message": types.StringType}
var appHTTPTypes = map[string]attr.Type{"path": types.StringType}
var appProbeTypes = map[string]attr.Type{"tcp": types.ObjectType{AttrTypes: map[string]attr.Type{}}, "http": types.ObjectType{AttrTypes: appHTTPTypes}}
var appHealthTypes = map[string]attr.Type{"readiness": types.ObjectType{AttrTypes: appProbeTypes}, "liveness": types.ObjectType{AttrTypes: appProbeTypes}}
var appAutoscalingTypes = map[string]attr.Type{"min_pods": types.Int64Type, "max_pods": types.Int64Type, "cpu_percent": types.Int64Type}
var appRuntimeTypes = map[string]attr.Type{
	"image": types.StringType, "port": types.Int64Type, "replicas": types.Int64Type,
	"resources": types.ObjectType{AttrTypes: appResourcesTypes},
	"command":   types.ListType{ElemType: types.StringType}, "args": types.ListType{ElemType: types.StringType},
	"env":           types.ListType{ElemType: types.ObjectType{AttrTypes: appEnvTypes}},
	"health_checks": types.ObjectType{AttrTypes: appHealthTypes},
	"autoscaling":   types.ObjectType{AttrTypes: appAutoscalingTypes},
}

// appDefaultCPUPercent is the autoscaling CPU target when cpu_percent is not
// set; the API and the CRD default to the same value.
const appDefaultCPUPercent = 70

func appDefaultQuantities(cpu, memory string) types.Object {
	return types.ObjectValueMust(appQuantityTypes, map[string]attr.Value{"cpu": types.StringValue(cpu), "memory": types.StringValue(memory)})
}

func appDefaultProbe() types.Object {
	return types.ObjectValueMust(appProbeTypes, map[string]attr.Value{"tcp": types.ObjectValueMust(map[string]attr.Type{}, map[string]attr.Value{}), "http": types.ObjectNull(appHTTPTypes)})
}

func (r *AppEnvironmentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_app_environment"
}

func (r *AppEnvironmentResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"tags":                tagsAttribute(),
		"app":                 schema.StringAttribute{Required: true, Description: "App identity. Reference `kupe_app.this.name` to order creation and deletion.", Validators: appNameValidators(32), PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
		"name":                schema.StringAttribute{Required: true, Description: "Environment name: an RFC 1123 label of at most 20 characters without `--`.", Validators: appNameValidators(20), PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
		"cluster":             schema.StringAttribute{Required: true, Description: "Cluster that runs the environment. Changing it replaces the environment.", Validators: clusterRefValidators(), PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
		"deletion_protection": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), Description: "Set to false and apply before destroying the environment."},
		"deployment_revision": schema.Int64Attribute{Optional: true, Computed: true, Description: "Increase by one to retry the current deployment. An unchanged apply never retries.", Validators: []validator.Int64{int64validator.Between(1, 2147483647)}, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}},
		"runtime":             appRuntimeAttribute(),
		"secrets": schema.ListNestedAttribute{Optional: true, Computed: true, Default: listdefault.StaticValue(types.ListValueMust(types.ObjectType{AttrTypes: appSecretTypes}, []attr.Value{})), Description: "Vault paths referenced by the app. Write their values in the console Vault page.", Validators: []validator.List{listvalidator.SizeAtMost(20)}, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.LengthAtMost(63), stringvalidator.RegexMatches(namespacePattern, "must be an RFC 1123 label")}, Description: "Name used by secret_key_ref."},
			"path": schema.StringAttribute{Required: true, Description: "Tenant Vault path.", Validators: []validator.String{stringvalidator.LengthBetween(1, 512)}},
		}}},
		"databases": appDatabasesAttribute(),
		"database_status": schema.ListNestedAttribute{Computed: true, Description: "Status of each database connection.", PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()}, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"name":    schema.StringAttribute{Computed: true, Description: "Connection name."},
			"phase":   schema.StringAttribute{Computed: true, Description: "Connection phase: `Pending`, `Ready`, `Failed` or `Removing`."},
			"message": schema.StringAttribute{Computed: true, Description: "Detail about setting up or removing the connection, when the platform reports any."},
		}}},
		"domains":  schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{})), Description: "Complete set of exact lowercase custom hostnames. Domain changes do not deploy.", Validators: []validator.Set{setvalidator.SizeAtMost(5)}},
		"etag":     etagAttribute(),
		"timeouts": timeouts.Attributes(ctx, timeouts.Opts{Create: true, Update: true, Delete: true}),
	}
	for key, description := range map[string]string{
		"namespace": "Namespace inside the cluster. Destroying the environment deletes this namespace and everything in it.",
		"address":   "Generated HTTPS address.", "phase": "Current environment phase.",
		"deployment_phase": "Outcome of the requested release, independently of recovery.", "deployment_reason": "Reason for the requested release's outcome.",
		"requested_release": "Requested release name.", "active_release": "Release currently serving.", "last_successful_release": "Most recent successful release.",
		"recovery_phase": "Recovery outcome after a failed request.", "recovery_release": "Release used for recovery.",
	} {
		attrs[key] = schema.StringAttribute{Computed: true, Description: description, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
	}
	resp.Schema = schema.Schema{Description: "Manages one Kupe app environment. Updates that only change `tags` return once accepted, without waiting for readiness. Applying deploying settings requests a release. A failed first deployment remains in state without taint; a failed update records the accepted settings and reports an error. Increase deployment_revision by one to retry. Destroying the environment deletes its namespace and everything in it; the cluster is kept. Turn deletion protection off and apply before destroying. Connect databases in the `databases` list. A `kupe_secret` or `kupe_database_binding` you add to the namespace yourself blocks destroying the environment until you remove it.", Attributes: attrs}
}

// appDatabasesAttribute is the environment's complete list of database
// connections. A list, like secrets, keeps element paths stable in
// diagnostics; the API keys entries by name so order does not matter to it.
func appDatabasesAttribute() schema.ListNestedAttribute {
	return schema.ListNestedAttribute{Optional: true, Computed: true, Default: listdefault.StaticValue(types.ListValueMust(types.ObjectType{AttrTypes: appDatabaseTypes}, []attr.Value{})), Description: "Databases the app connects to, at most 5. Each connection puts the database's URL in an environment variable. Removing a connection keeps the database and its backups.", Validators: []validator.List{listvalidator.SizeAtMost(5)}, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
		"name":             schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.LengthAtMost(55), stringvalidator.RegexMatches(namespacePattern, "must be an RFC 1123 label")}, Description: "Connection name: an RFC 1123 label of at most 55 characters."},
		"database":         schema.StringAttribute{Required: true, Validators: databaseRefValidators(), Description: "Name of the database to connect, such as `kupe_database.orders.name`. It cannot change after the connection is created."},
		"logical_database": schema.StringAttribute{Optional: true, Validators: logicalNameValidators(53), Description: "Entry in the database's `postgres.databases` to connect to. Without it, the connection uses the first entry. It cannot change after the connection is created."},
		"env":              schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(defaultAppDatabaseEnv), Validators: []validator.String{stringvalidator.LengthBetween(1, 253), stringvalidator.RegexMatches(appEnvNamePattern, "must be a valid environment variable name")}, Description: "Environment variable that holds the connection URL. Defaults to `DATABASE_URL`."},
	}}}
}

// The default requests, the same as kupe-api's and kupe-cli's: small enough
// that a default app fits beside others on a small cluster.
const (
	defaultAppRequestCPU    = "50m"
	defaultAppRequestMemory = "64Mi"
)

func appRuntimeAttribute() schema.SingleNestedAttribute {
	stringsList := func(description string) schema.ListAttribute {
		return schema.ListAttribute{Optional: true, Computed: true, ElementType: types.StringType, Description: description, Default: listdefault.StaticValue(types.ListValueMust(types.StringType, []attr.Value{})), Validators: []validator.List{listvalidator.SizeAtMost(32)}}
	}
	quantity := func(cpu, memory, description string) schema.SingleNestedAttribute {
		return schema.SingleNestedAttribute{Optional: true, Computed: true, Default: objectdefault.StaticValue(appDefaultQuantities(cpu, memory)), Description: description, Attributes: map[string]schema.Attribute{
			"cpu":    schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(cpu), Validators: cpuQuantityValidators(), Description: "CPU quantity."},
			"memory": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(memory), Validators: sizeQuantityValidators(), Description: "Memory quantity."},
		}}
	}
	resources := types.ObjectValueMust(appResourcesTypes, map[string]attr.Value{"requests": appDefaultQuantities(defaultAppRequestCPU, defaultAppRequestMemory), "limits": appDefaultQuantities("1", "512Mi")})
	health := types.ObjectValueMust(appHealthTypes, map[string]attr.Value{"readiness": appDefaultProbe(), "liveness": types.ObjectNull(appProbeTypes)})
	return schema.SingleNestedAttribute{Required: true, Description: "Complete runtime configuration. Images must be pinned by digest.", Attributes: map[string]schema.Attribute{
		"image":    schema.StringAttribute{Required: true, Validators: []validator.String{appImageDigest{}}, Description: "Image including a registry host and sha256 digest."},
		"port":     schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 65535)}, Description: "Container port."},
		"replicas": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(1), Validators: []validator.Int64{int64validator.Between(1, 10)}, Description: "Number of pods, 1 to 10. Not used while autoscaling is set."},
		"resources": schema.SingleNestedAttribute{Optional: true, Computed: true, Default: objectdefault.StaticValue(resources), Description: "Requests and limits.", Attributes: map[string]schema.Attribute{
			"requests": quantity(defaultAppRequestCPU, defaultAppRequestMemory, "CPU and memory each pod asks for, counted against the cluster's size. Defaults to 50m CPU and 64Mi memory."),
			"limits":   quantity("1", "512Mi", "Most CPU and memory each pod can use. Defaults to 1 CPU and 512Mi memory."),
		}},
		"command": stringsList("Entrypoint, at most 32 strings of 1024 bytes each."),
		"args":    stringsList("Arguments, at most 32 strings of 1024 bytes each."),
		"env": schema.ListNestedAttribute{Optional: true, Computed: true, Default: listdefault.StaticValue(types.ListValueMust(types.ObjectType{AttrTypes: appEnvTypes}, []attr.Value{})), Description: "Ordered environment variables. Choose value or secret_key_ref per entry.", Validators: []validator.List{listvalidator.SizeAtMost(100)}, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"name":  schema.StringAttribute{Required: true, Description: "Environment variable name."},
			"value": schema.StringAttribute{Optional: true, Description: "Literal value. Use secret_key_ref for credentials."},
			"secret_key_ref": schema.SingleNestedAttribute{Optional: true, Description: "Reference to a declared secret, never a secret value.", Attributes: map[string]schema.Attribute{
				"secret": schema.StringAttribute{Required: true, Description: "Declared secret name."},
				"key":    schema.StringAttribute{Required: true, Validators: []validator.String{configMapKey{}}, Description: "Key in the Vault entry."},
			}},
		}}},
		"health_checks": schema.SingleNestedAttribute{Optional: true, Computed: true, Default: objectdefault.StaticValue(health), Description: "Readiness and optional liveness probes.", Attributes: map[string]schema.Attribute{
			"readiness": appProbeAttribute(true), "liveness": appProbeAttribute(false),
		}},
		"autoscaling": schema.SingleNestedAttribute{Optional: true, Description: "Scales the pod count between `min_pods` and `max_pods` on average CPU use. Changing these settings deploys; scaling within the range does not. Remove the block to go back to `replicas`.", Attributes: map[string]schema.Attribute{
			"min_pods":    schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 10)}, Description: "Lowest pod count, 1 to 10."},
			"max_pods":    schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 10)}, Description: "Highest pod count, 1 to 10, and at least `min_pods`."},
			"cpu_percent": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(appDefaultCPUPercent), Validators: []validator.Int64{int64validator.Between(10, 100)}, Description: "Target average CPU use as a percentage of each pod's CPU request, 10 to 100. Defaults to 70."},
		}},
	}}
}

func appProbeAttribute(readiness bool) schema.SingleNestedAttribute {
	attribute := schema.SingleNestedAttribute{Optional: true, Description: "Choose exactly one of tcp or http.", Attributes: map[string]schema.Attribute{
		"tcp":  schema.SingleNestedAttribute{Optional: true, Description: "TCP probe on the app's port.", Attributes: map[string]schema.Attribute{}},
		"http": schema.SingleNestedAttribute{Optional: true, Description: "HTTP probe on the app's port.", Attributes: map[string]schema.Attribute{"path": schema.StringAttribute{Required: true, Description: "HTTP path beginning with /."}}},
	}}
	if readiness {
		attribute.Computed = true
		attribute.Default = objectdefault.StaticValue(appDefaultProbe())
	}
	return attribute
}

// appEnvironmentReplaceAttributes are the attributes whose change replaces
// the environment. The framework hands resource ModifyPlan an empty
// RequiresReplace, so the attribute plan modifiers' paths cannot be read
// there; a test fails when this list and the schema disagree.
var appEnvironmentReplaceAttributes = []string{"app", "name", "cluster"}

func (r *AppEnvironmentResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var planned, prior types.Int64
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("deployment_revision"), &planned)...)
	if req.State.Raw.IsNull() {
		if !planned.IsNull() && !planned.IsUnknown() && planned.ValueInt64() != 1 {
			resp.Diagnostics.AddAttributeError(path.Root("deployment_revision"), "Invalid deployment revision", "A new environment starts at deployment_revision = 1.")
		}
		return
	}
	// A replacement creates new connections, so only an in-place update keeps
	// each connection's database.
	replaced := false
	for _, name := range appEnvironmentReplaceAttributes {
		var plannedValue, priorValue types.String
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(name), &plannedValue)...)
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(name), &priorValue)...)
		replaced = replaced || !plannedValue.Equal(priorValue)
	}
	if !replaced {
		var plannedDatabases, priorDatabases types.List
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("databases"), &plannedDatabases)...)
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("databases"), &priorDatabases)...)
		appDatabasesImmutable(plannedDatabases, priorDatabases, &resp.Diagnostics)
	}
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("deployment_revision"), &prior)...)
	if resp.Diagnostics.HasError() || planned.IsUnknown() || planned.IsNull() || prior.IsUnknown() || prior.IsNull() {
		return
	}
	var planModel, priorModel AppEnvironmentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &planModel)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &priorModel)...)
	if !resp.Diagnostics.HasError() && appEnvironmentDeployingChange(&planModel, &priorModel) {
		for _, name := range []string{"phase", "deployment_phase", "deployment_reason", "requested_release", "active_release", "last_successful_release", "recovery_phase", "recovery_release"} {
			resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(name), types.StringUnknown())...)
		}
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("database_status"), types.ListUnknown(types.ObjectType{AttrTypes: appDatabaseStatusTypes}))...)
	}
	if planned.ValueInt64() != prior.ValueInt64() && planned.ValueInt64() != prior.ValueInt64()+1 {
		resp.Diagnostics.AddAttributeError(path.Root("deployment_revision"), "Invalid deployment revision", "deployment_revision can only be increased by one per apply")
	}
}

// appDatabasesImmutable refuses a planned connection whose name is in state
// with another database or logical database. Replacing the environment
// instead would delete its namespace, so this is a plan error, never a
// replacement. Unknown values are left to the API.
func appDatabasesImmutable(planned, prior types.List, diags *diag.Diagnostics) {
	if planned.IsNull() || planned.IsUnknown() || prior.IsNull() || prior.IsUnknown() {
		return
	}
	type target struct{ database, logical string }
	existing := map[string]target{}
	for _, item := range prior.Elements() {
		object, ok := item.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		attrs := object.Attributes()
		existing[attrs["name"].(types.String).ValueString()] = target{attrs["database"].(types.String).ValueString(), attrs["logical_database"].(types.String).ValueString()}
	}
	for i, item := range planned.Elements() {
		object, ok := item.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		attrs := object.Attributes()
		name, database, logical := attrs["name"].(types.String), attrs["database"].(types.String), attrs["logical_database"].(types.String)
		if name.IsUnknown() || database.IsUnknown() || logical.IsUnknown() {
			continue
		}
		old, found := existing[name.ValueString()]
		if !found || (old.database == database.ValueString() && old.logical == logical.ValueString()) {
			continue
		}
		used := old.database
		if old.logical != "" {
			used += "/" + old.logical
		}
		diags.AddAttributeError(path.Root("databases").AtListIndex(i), "Connection database cannot change", fmt.Sprintf("Connection %q already uses database %q. Remove the connection and apply, then add it again with the new database.", name.ValueString(), used))
	}
}
