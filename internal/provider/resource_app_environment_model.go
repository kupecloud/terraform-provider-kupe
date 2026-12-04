package provider

import (
	"context"
	"maps"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

type appRuntimeModel struct {
	Image        types.String `tfsdk:"image"`
	Port         types.Int64  `tfsdk:"port"`
	Replicas     types.Int64  `tfsdk:"replicas"`
	Autoscaling  types.Object `tfsdk:"autoscaling"`
	Resources    types.Object `tfsdk:"resources"`
	Command      types.List   `tfsdk:"command"`
	Args         types.List   `tfsdk:"args"`
	Env          types.List   `tfsdk:"env"`
	HealthChecks types.Object `tfsdk:"health_checks"`
}

type appEnvModel struct {
	Name         types.String `tfsdk:"name"`
	Value        types.String `tfsdk:"value"`
	SecretKeyRef types.Object `tfsdk:"secret_key_ref"`
}

type appSecretModel struct {
	Name types.String `tfsdk:"name"`
	Path types.String `tfsdk:"path"`
}

type appDatabaseModel struct {
	Name            types.String `tfsdk:"name"`
	Database        types.String `tfsdk:"database"`
	LogicalDatabase types.String `tfsdk:"logical_database"`
	Env             types.String `tfsdk:"env"`
}

// defaultAppDatabaseEnv is the variable a connection's URL is delivered in
// when the connection names none; the API and the CRD default to the same.
const defaultAppDatabaseEnv = "DATABASE_URL"

// appEnvironmentSettings converts a fully known apply plan. Unknown values
// remain framework diagnostics, never zero-valued API writes.
func appEnvironmentSettings(ctx context.Context, m *AppEnvironmentResourceModel) (*client.AppRuntime, []client.AppSecret, []client.AppDatabase, []string, diag.Diagnostics) {
	var diags diag.Diagnostics
	rejectNullAppListEntries(m.Secrets, path.Root("secrets"), &diags)
	rejectNullAppListEntries(m.Databases, path.Root("databases"), &diags)
	var runtime appRuntimeModel
	diags.Append(m.Runtime.As(ctx, &runtime, basetypes.ObjectAsOptions{})...)
	if diags.HasError() {
		return nil, nil, nil, nil, diags
	}
	rejectNullAppListEntries(runtime.Env, path.Root("runtime").AtName("env"), &diags)
	if diags.HasError() {
		return nil, nil, nil, nil, diags
	}
	// #nosec G115 -- The schema validates port in 1..65535 and replicas in 1..10 before apply.
	out := &client.AppRuntime{Image: runtime.Image.ValueString(), Port: int32(runtime.Port.ValueInt64()), Replicas: int32(runtime.Replicas.ValueInt64()), Command: []string{}, Args: []string{}, Env: []client.AppEnvVar{}}
	diags.Append(runtime.Command.ElementsAs(ctx, &out.Command, false)...)
	diags.Append(runtime.Args.ElementsAs(ctx, &out.Args, false)...)
	if diags.HasError() {
		return nil, nil, nil, nil, diags
	}
	resources := runtime.Resources.Attributes()
	out.Resources.Requests = appQuantitiesFromObject(resources["requests"].(types.Object))
	out.Resources.Limits = appQuantitiesFromObject(resources["limits"].(types.Object))
	out.Autoscaling = appAutoscalingFromObject(runtime.Autoscaling)
	var env []appEnvModel
	diags.Append(runtime.Env.ElementsAs(ctx, &env, false)...)
	if diags.HasError() {
		return nil, nil, nil, nil, diags
	}
	for _, entry := range env {
		value := client.AppEnvVar{Name: entry.Name.ValueString()}
		if !entry.Value.IsNull() {
			literal := entry.Value.ValueString()
			value.Value = &literal
		}
		if !entry.SecretKeyRef.IsNull() {
			ref := entry.SecretKeyRef.Attributes()
			value.ValueFrom = &client.AppValueFrom{SecretKeyRef: client.AppSecretKeyRef{Secret: ref["secret"].(types.String).ValueString(), Key: ref["key"].(types.String).ValueString()}}
		}
		out.Env = append(out.Env, value)
	}
	health := runtime.HealthChecks.Attributes()
	out.HealthChecks = client.AppHealthChecks{Readiness: appProbeFromObject(health["readiness"].(types.Object)), Liveness: appProbeFromObject(health["liveness"].(types.Object))}
	var secrets []appSecretModel
	diags.Append(m.Secrets.ElementsAs(ctx, &secrets, false)...)
	if diags.HasError() {
		return nil, nil, nil, nil, diags
	}
	secretRefs := make([]client.AppSecret, 0, len(secrets))
	for _, secret := range secrets {
		secretRefs = append(secretRefs, client.AppSecret{Name: secret.Name.ValueString(), Path: secret.Path.ValueString()})
	}
	var databases []appDatabaseModel
	diags.Append(m.Databases.ElementsAs(ctx, &databases, false)...)
	if diags.HasError() {
		return nil, nil, nil, nil, diags
	}
	connections := make([]client.AppDatabase, 0, len(databases))
	for _, conn := range databases {
		env := conn.Env.ValueString()
		if env == "" {
			env = defaultAppDatabaseEnv
		}
		connections = append(connections, client.AppDatabase{Name: conn.Name.ValueString(), Database: conn.Database.ValueString(), LogicalDatabase: conn.LogicalDatabase.ValueString(), Env: env})
	}
	domains := []string{}
	diags.Append(m.Domains.ElementsAs(ctx, &domains, false)...)
	sort.Strings(domains)
	return out, secretRefs, connections, domains, diags
}

// appDatabasesToList mirrors the response's connections. An absent list (an
// API that predates connections) is the empty list the schema defaults to.
func appDatabasesToList(databases []client.AppDatabase) types.List {
	out := make([]attr.Value, 0, len(databases))
	for _, conn := range databases {
		env := conn.Env
		if env == "" {
			env = defaultAppDatabaseEnv
		}
		out = append(out, types.ObjectValueMust(appDatabaseTypes, map[string]attr.Value{"name": types.StringValue(conn.Name), "database": types.StringValue(conn.Database), "logical_database": stringOrNull(conn.LogicalDatabase), "env": types.StringValue(env)}))
	}
	return types.ListValueMust(types.ObjectType{AttrTypes: appDatabaseTypes}, out)
}

// appDatabaseStatusToList keeps only name, phase and message: Secret names
// and credentials are never attributes (BIND-25).
func appDatabaseStatusToList(status *client.AppEnvironmentStatus) types.List {
	out := []attr.Value{}
	if status != nil {
		for _, conn := range status.Databases {
			out = append(out, types.ObjectValueMust(appDatabaseStatusTypes, map[string]attr.Value{"name": types.StringValue(conn.Name), "phase": types.StringValue(conn.Phase), "message": types.StringValue(conn.Message)}))
		}
	}
	return types.ListValueMust(types.ObjectType{AttrTypes: appDatabaseStatusTypes}, out)
}

func appQuantitiesFromObject(object types.Object) client.AppQuantities {
	values := object.Attributes()
	return client.AppQuantities{CPU: values["cpu"].(types.String).ValueString(), Memory: values["memory"].(types.String).ValueString()}
}

func appProbeFromObject(object types.Object) *client.AppProbe {
	if object.IsNull() {
		return nil
	}
	values := object.Attributes()
	probe := &client.AppProbe{}
	if !values["tcp"].IsNull() {
		probe.TCP = &client.AppTCPProbe{}
	}
	if http := values["http"].(types.Object); !http.IsNull() {
		probe.HTTP = &client.AppHTTPProbe{Path: http.Attributes()["path"].(types.String).ValueString()}
	}
	return probe
}

func appProbeToObject(probe *client.AppProbe) types.Object {
	if probe == nil {
		return types.ObjectNull(appProbeTypes)
	}
	tcp, http := types.ObjectNull(map[string]attr.Type{}), types.ObjectNull(appHTTPTypes)
	if probe.TCP != nil {
		tcp = types.ObjectValueMust(map[string]attr.Type{}, map[string]attr.Value{})
	}
	if probe.HTTP != nil {
		http = types.ObjectValueMust(appHTTPTypes, map[string]attr.Value{"path": types.StringValue(probe.HTTP.Path)})
	}
	return types.ObjectValueMust(appProbeTypes, map[string]attr.Value{"tcp": tcp, "http": http})
}

// appAutoscalingFromObject is nil for a null block, so removing the block
// sends "autoscaling": null and the API stops autoscaling.
func appAutoscalingFromObject(object types.Object) *client.AppAutoscaling {
	if object.IsNull() || object.IsUnknown() {
		return nil
	}
	attrs := object.Attributes()
	// #nosec G115 -- The schema validates min_pods and max_pods in 1..10 and cpu_percent in 10..100 before apply.
	return &client.AppAutoscaling{MinPods: int32(attrs["min_pods"].(types.Int64).ValueInt64()), MaxPods: int32(attrs["max_pods"].(types.Int64).ValueInt64()), CPUPercent: int32(attrs["cpu_percent"].(types.Int64).ValueInt64())}
}

// appAutoscalingToObject is null when the response has no block. A response
// without cpuPercent (stored before the CRD default) reads as the default.
func appAutoscalingToObject(autoscaling *client.AppAutoscaling) types.Object {
	if autoscaling == nil {
		return types.ObjectNull(appAutoscalingTypes)
	}
	cpu := autoscaling.CPUPercent
	if cpu == 0 {
		cpu = appDefaultCPUPercent
	}
	return types.ObjectValueMust(appAutoscalingTypes, map[string]attr.Value{"min_pods": types.Int64Value(int64(autoscaling.MinPods)), "max_pods": types.Int64Value(int64(autoscaling.MaxPods)), "cpu_percent": types.Int64Value(int64(cpu))})
}

func appRuntimeToObject(runtime *client.AppRuntime) types.Object {
	if runtime == nil {
		return types.ObjectNull(appRuntimeTypes)
	}
	stringsList := func(values []string) types.List {
		out := make([]attr.Value, 0, len(values))
		for _, value := range values {
			out = append(out, types.StringValue(value))
		}
		return types.ListValueMust(types.StringType, out)
	}
	env := make([]attr.Value, 0, len(runtime.Env))
	for _, value := range runtime.Env {
		literal, ref := types.StringNull(), types.ObjectNull(appKeyRefTypes)
		if value.Value != nil {
			literal = types.StringValue(*value.Value)
		}
		if value.ValueFrom != nil {
			ref = types.ObjectValueMust(appKeyRefTypes, map[string]attr.Value{"secret": types.StringValue(value.ValueFrom.SecretKeyRef.Secret), "key": types.StringValue(value.ValueFrom.SecretKeyRef.Key)})
		}
		env = append(env, types.ObjectValueMust(appEnvTypes, map[string]attr.Value{"name": types.StringValue(value.Name), "value": literal, "secret_key_ref": ref}))
	}
	return types.ObjectValueMust(appRuntimeTypes, map[string]attr.Value{
		"image": types.StringValue(runtime.Image), "port": types.Int64Value(int64(runtime.Port)), "replicas": types.Int64Value(int64(runtime.Replicas)),
		"autoscaling": appAutoscalingToObject(runtime.Autoscaling),
		"resources":   types.ObjectValueMust(appResourcesTypes, map[string]attr.Value{"requests": appDefaultQuantities(runtime.Resources.Requests.CPU, runtime.Resources.Requests.Memory), "limits": appDefaultQuantities(runtime.Resources.Limits.CPU, runtime.Resources.Limits.Memory)}),
		"command":     stringsList(runtime.Command), "args": stringsList(runtime.Args), "env": types.ListValueMust(types.ObjectType{AttrTypes: appEnvTypes}, env),
		"health_checks": types.ObjectValueMust(appHealthTypes, map[string]attr.Value{"readiness": appProbeToObject(runtime.HealthChecks.Readiness), "liveness": appProbeToObject(runtime.HealthChecks.Liveness)}),
	})
}

func mapAppEnvironmentToState(env *client.AppEnvironment, etag string, m *AppEnvironmentResourceModel) {
	m.Tags = tagsFromAPI(env.Tags)
	m.App, m.Name, m.Cluster = types.StringValue(env.App), types.StringValue(env.Environment), types.StringValue(env.Cluster)
	m.DeletionProtection, m.DeploymentRevision = types.BoolValue(env.DeletionProtection), types.Int64Value(env.DeploymentRevision)
	m.Runtime = appRuntimeToObject(env.Runtime)
	secrets := make([]attr.Value, 0, len(env.Secrets))
	for _, secret := range env.Secrets {
		secrets = append(secrets, types.ObjectValueMust(appSecretTypes, map[string]attr.Value{"name": types.StringValue(secret.Name), "path": types.StringValue(secret.Path)}))
	}
	m.Secrets = types.ListValueMust(types.ObjectType{AttrTypes: appSecretTypes}, secrets)
	m.Databases = appDatabasesToList(env.Databases)
	m.DatabaseStatus = appDatabaseStatusToList(env.Status)
	domains := make([]attr.Value, 0, len(env.Domains))
	for _, domain := range env.Domains {
		domains = append(domains, types.StringValue(domain))
	}
	m.Domains = types.SetValueMust(types.StringType, domains)
	m.ETag = types.StringValue(etag)
	m.Namespace, m.Address, m.Phase = types.StringNull(), types.StringNull(), types.StringNull()
	m.DeploymentPhase, m.DeploymentReason = types.StringNull(), types.StringNull()
	m.RequestedRelease, m.ActiveRelease, m.LastSuccessfulRelease = types.StringNull(), types.StringNull(), types.StringNull()
	m.RecoveryPhase, m.RecoveryRelease = types.StringNull(), types.StringNull()
	if env.Status == nil {
		return
	}
	s := env.Status
	m.Namespace, m.Address, m.Phase = stringOrNull(s.Namespace), stringOrNull(s.Address), stringOrNull(s.Phase)
	m.RequestedRelease, m.ActiveRelease, m.LastSuccessfulRelease = appReleaseName(s.RequestedRelease), appReleaseName(s.ActiveRelease), appReleaseName(s.LastSuccessfulRelease)
	if s.Deployment != nil {
		m.DeploymentPhase, m.DeploymentReason = stringOrNull(s.Deployment.Phase), stringOrNull(s.Deployment.Reason)
	}
	if s.Recovery != nil {
		m.RecoveryPhase, m.RecoveryRelease = stringOrNull(s.Recovery.Phase), appReleaseName(s.Recovery.Release)
	}
}

func appReleaseName(ref *client.AppReleaseRef) types.String {
	if ref == nil {
		return types.StringNull()
	}
	return stringOrNull(ref.Name)
}

// appEnvironmentPatch replaces complete lists for settings changes. Tags and
// protection alone omit deployment settings; only the retry route changes
// deploymentRevision.
func appEnvironmentPatch(ctx context.Context, plan, prior *AppEnvironmentResourceModel) (client.PatchAppEnvironmentRequest, bool, diag.Diagnostics) {
	tags := tagsPatch(plan.Tags, prior.Tags)
	changed := !plan.Runtime.Equal(prior.Runtime) || !plan.Secrets.Equal(prior.Secrets) || !plan.Databases.Equal(prior.Databases) || !plan.Domains.Equal(prior.Domains) || !plan.DeletionProtection.Equal(prior.DeletionProtection)
	if !changed {
		return client.PatchAppEnvironmentRequest{Tags: tags}, tags != nil, nil
	}
	runtime, secrets, databases, domains, diags := appEnvironmentSettings(ctx, plan)
	if diags.HasError() {
		return client.PatchAppEnvironmentRequest{}, false, diags
	}
	protected := plan.DeletionProtection.ValueBool()
	if plan.Runtime.Equal(prior.Runtime) && plan.Secrets.Equal(prior.Secrets) && plan.Databases.Equal(prior.Databases) && plan.Domains.Equal(prior.Domains) {
		// The API serves protection-only cleanup while Apps are off.
		return client.PatchAppEnvironmentRequest{Tags: tags, DeletionProtection: &protected}, true, diags
	}
	return client.PatchAppEnvironmentRequest{Tags: tags, Runtime: runtime, Secrets: &secrets, Databases: &databases, Domains: &domains, DeletionProtection: &protected}, true, diags
}

// Only secret entries referenced by runtime.env contribute to a release. Changing
// an unused Vault path is a settings update, just like a domain change. Any
// database connection change, env included, deploys.
func appEnvironmentDeployingChange(plan, prior *AppEnvironmentResourceModel) bool {
	if !appRuntimeReleaseIdentity(plan.Runtime).Equal(appRuntimeReleaseIdentity(prior.Runtime)) || !plan.DeploymentRevision.Equal(prior.DeploymentRevision) || !plan.Databases.Equal(prior.Databases) {
		return true
	}
	if plan.Secrets.Equal(prior.Secrets) {
		return false
	}
	if plan.Runtime.IsNull() || plan.Runtime.IsUnknown() || plan.Secrets.IsUnknown() || prior.Secrets.IsUnknown() {
		return true
	}
	env := plan.Runtime.Attributes()["env"].(types.List)
	if env.IsUnknown() {
		return true
	}
	referenced := map[string]bool{}
	for _, item := range env.Elements() {
		if item.IsNull() || item.IsUnknown() {
			return true
		}
		ref := item.(types.Object).Attributes()["secret_key_ref"].(types.Object)
		if ref.IsUnknown() {
			return true
		}
		if !ref.IsNull() {
			name := ref.Attributes()["secret"].(types.String)
			if name.IsUnknown() {
				return true
			}
			referenced[name.ValueString()] = true
		}
	}
	paths := func(list types.List) map[string]string {
		out := map[string]string{}
		for _, item := range list.Elements() {
			if item.IsNull() || item.IsUnknown() {
				return nil
			}
			attrs := item.(types.Object).Attributes()
			name, path := attrs["name"].(types.String), attrs["path"].(types.String)
			if name.IsUnknown() || path.IsUnknown() {
				return nil
			}
			out[name.ValueString()] = path.ValueString()
		}
		return out
	}
	a, b := paths(plan.Secrets), paths(prior.Secrets)
	if a == nil || b == nil {
		return true
	}
	for name := range referenced {
		if a[name] != b[name] {
			return true
		}
	}
	return false
}

// appRuntimeReleaseIdentity is runtime as a release records it. Under autoscaling a
// release records min_pods as its replicas (kupe-control-operator
// CanonicalRuntime), so changing replicas alone starts no release and is a
// settings update. An unknown min_pods keeps runtime as it is, which counts as a
// deploying change.
func appRuntimeReleaseIdentity(runtime types.Object) types.Object {
	if runtime.IsNull() || runtime.IsUnknown() {
		return runtime
	}
	attrs := runtime.Attributes()
	autoscaling, ok := attrs["autoscaling"].(types.Object)
	if !ok || autoscaling.IsNull() || autoscaling.IsUnknown() {
		return runtime
	}
	minPods := autoscaling.Attributes()["min_pods"]
	if minPods == nil || minPods.IsUnknown() {
		return runtime
	}
	identity := maps.Clone(attrs)
	identity["replicas"] = minPods
	return types.ObjectValueMust(appRuntimeTypes, identity)
}
