package provider

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

type JobResourceModel struct {
	jobModel
	ETag     types.String   `tfsdk:"etag"`
	Timeouts timeouts.Value `tfsdk:"timeouts"`
}

type jobModel struct {
	Name               types.String `tfsdk:"name"`
	Cluster            types.String `tfsdk:"cluster"`
	Namespace          types.String `tfsdk:"namespace"`
	Image              types.String `tfsdk:"image"`
	Command            types.List   `tfsdk:"command"`
	Args               types.List   `tfsdk:"args"`
	Env                types.List   `tfsdk:"env"`
	ServiceAccountName types.String `tfsdk:"service_account_name"`
	Resources          types.Object `tfsdk:"resources"`
	TimeoutSeconds     types.Int64  `tfsdk:"timeout_seconds"`
	Retries            types.Int64  `tfsdk:"retries"`
	AllowRunInput      types.Bool   `tfsdk:"allow_run_input"`
	Schedule           types.Object `tfsdk:"schedule"`
	Tags               types.Map    `tfsdk:"tags"`
	Phase              types.String `tfsdk:"phase"`
	CronJob            types.String `tfsdk:"cron_job"`
	CreatedAt          types.String `tfsdk:"created_at"`
}

var jobKeyRefTypes = map[string]attr.Type{"name": types.StringType, "key": types.StringType}
var jobEnvTypes = map[string]attr.Type{"name": types.StringType, "value": types.StringType, "secret_key_ref": types.ObjectType{AttrTypes: jobKeyRefTypes}}
var jobScheduleTypes = map[string]attr.Type{"cron": types.StringType, "time_zone": types.StringType, "paused": types.BoolType}

func (m *jobModel) request(ctx context.Context) (client.CreateJobRequest, diag.Diagnostics) {
	var diags diag.Diagnostics
	body := client.CreateJobRequest{
		Name: m.Name.ValueString(), Cluster: m.Cluster.ValueString(), Namespace: m.Namespace.ValueString(),
		Image: m.Image.ValueString(), ServiceAccountName: m.ServiceAccountName.ValueString(),
		TimeoutSeconds: m.TimeoutSeconds.ValueInt64(), Retries: m.Retries.ValueInt64(), AllowRunInput: m.AllowRunInput.ValueBool(),
		Tags:    tagsToAPI(m.Tags),
		Command: []string{}, Args: []string{}, Env: []client.JobEnvVar{},
	}
	diags.Append(m.Command.ElementsAs(ctx, &body.Command, false)...)
	diags.Append(m.Args.ElementsAs(ctx, &body.Args, false)...)
	var env []appEnvModel
	diags.Append(m.Env.ElementsAs(ctx, &env, false)...)
	if diags.HasError() {
		return body, diags
	}
	for _, item := range env {
		entry := client.JobEnvVar{Name: item.Name.ValueString(), Value: item.Value.ValueStringPointer()}
		if !item.SecretKeyRef.IsNull() {
			ref := item.SecretKeyRef.Attributes()
			entry.ValueFrom = &client.JobValueFrom{SecretKeyRef: client.JobSecretKeyRef{
				Name: ref["name"].(types.String).ValueString(), Key: ref["key"].(types.String).ValueString(),
			}}
		}
		body.Env = append(body.Env, entry)
	}
	resources := m.Resources.Attributes()
	body.Resources.Requests = appQuantitiesFromObject(resources["requests"].(types.Object))
	body.Resources.Limits = appQuantitiesFromObject(resources["limits"].(types.Object))
	if !m.Schedule.IsNull() {
		schedule := m.Schedule.Attributes()
		body.Schedule = &client.JobSchedule{
			Cron:     schedule["cron"].(types.String).ValueString(),
			TimeZone: schedule["time_zone"].(types.String).ValueString(),
			Paused:   schedule["paused"].(types.Bool).ValueBool(),
		}
	}
	return body, diags
}

func jobModelFromAPI(j *client.Job) jobModel {
	m := jobModel{
		Name: types.StringValue(j.Name), Cluster: types.StringValue(j.Cluster), Namespace: types.StringValue(j.Namespace),
		Image: types.StringValue(j.Image), ServiceAccountName: stringOrNull(j.ServiceAccountName),
		TimeoutSeconds: types.Int64Value(j.TimeoutSeconds), Retries: types.Int64Value(j.Retries), AllowRunInput: types.BoolValue(j.AllowRunInput),
		Command: jobStringList(j.Command), Args: jobStringList(j.Args), Env: jobEnvList(j.Env), Tags: tagsFromAPI(j.Tags),
		Resources: types.ObjectValueMust(appResourcesTypes, map[string]attr.Value{
			"requests": appDefaultQuantities(j.Resources.Requests.CPU, j.Resources.Requests.Memory),
			"limits":   appDefaultQuantities(j.Resources.Limits.CPU, j.Resources.Limits.Memory),
		}),
		Schedule: types.ObjectNull(jobScheduleTypes), CreatedAt: types.StringValue(j.CreatedAt),
		Phase: types.StringValue(jobPhase(j)),
	}
	if j.Status != nil {
		m.CronJob = types.StringValue(j.Status.CronJob)
	}
	if j.Schedule != nil {
		m.Schedule = types.ObjectValueMust(jobScheduleTypes, map[string]attr.Value{
			"cron": types.StringValue(j.Schedule.Cron), "time_zone": types.StringValue(j.Schedule.TimeZone), "paused": types.BoolValue(j.Schedule.Paused),
		})
	}
	return m
}

func jobStringList(values []string) types.List {
	items := make([]attr.Value, 0, len(values))
	for _, value := range values {
		items = append(items, types.StringValue(value))
	}
	return types.ListValueMust(types.StringType, items)
}

func jobEnvList(env []client.JobEnvVar) types.List {
	items := make([]attr.Value, 0, len(env))
	for _, item := range env {
		ref := types.ObjectNull(jobKeyRefTypes)
		if item.ValueFrom != nil {
			key := item.ValueFrom.SecretKeyRef
			ref = types.ObjectValueMust(jobKeyRefTypes, map[string]attr.Value{"name": types.StringValue(key.Name), "key": types.StringValue(key.Key)})
		}
		items = append(items, types.ObjectValueMust(jobEnvTypes, map[string]attr.Value{
			"name": types.StringValue(item.Name), "value": types.StringPointerValue(item.Value), "secret_key_ref": ref,
		}))
	}
	return types.ListValueMust(types.ObjectType{AttrTypes: jobEnvTypes}, items)
}

// Compare the same settings for PATCH and for a stale ETag. Status, timeouts
// and the ETag itself never warrant a write.
func (m *jobModel) changes(prior *jobModel) []string {
	var changed []string
	for _, setting := range []struct {
		name        string
		now, before attr.Value
	}{
		{"image", m.Image, prior.Image},
		{"command", m.Command, prior.Command},
		{"args", m.Args, prior.Args},
		{"env", m.Env, prior.Env},
		{"service_account_name", m.ServiceAccountName, prior.ServiceAccountName},
		{"resources", m.Resources, prior.Resources},
		{"timeout_seconds", m.TimeoutSeconds, prior.TimeoutSeconds},
		{"retries", m.Retries, prior.Retries},
		{"allow_run_input", m.AllowRunInput, prior.AllowRunInput},
		{"schedule", m.Schedule, prior.Schedule},
		{"tags", m.Tags, prior.Tags},
	} {
		if !setting.now.Equal(setting.before) {
			changed = append(changed, setting.name)
		}
	}
	return changed
}

func (m *jobModel) patch(ctx context.Context, prior *jobModel, changes []string) (client.PatchJobRequest, diag.Diagnostics) {
	body, diags := m.request(ctx)
	var patch client.PatchJobRequest
	if diags.HasError() {
		return patch, diags
	}
	for _, key := range changes {
		switch key {
		case "image":
			patch.Image = &body.Image
		case "command":
			patch.Command = &body.Command
		case "args":
			patch.Args = &body.Args
		case "env":
			patch.Env = &body.Env
		case "service_account_name":
			patch.ServiceAccountName = jobJSON(m.ServiceAccountName.ValueStringPointer(), &diags)
		case "resources":
			patch.Resources = &body.Resources
		case "timeout_seconds":
			patch.TimeoutSeconds = &body.TimeoutSeconds
		case "retries":
			patch.Retries = &body.Retries
		case "allow_run_input":
			patch.AllowRunInput = &body.AllowRunInput
		case "schedule":
			patch.Schedule = m.schedulePatch(prior, body.Schedule, &diags)
		case "tags":
			patch.Tags = tagsPatch(m.Tags, prior.Tags)
		}
	}
	return patch, diags
}

func jobJSON(value any, diags *diag.Diagnostics) json.RawMessage {
	raw, err := json.Marshal(value)
	if err != nil {
		diags.AddError("failed to encode job update", err.Error())
	}
	return raw
}

// While jobs are switched off, the API accepts a pause only on its own.
func (m *jobModel) schedulePatch(prior *jobModel, schedule *client.JobSchedule, diags *diag.Diagnostics) json.RawMessage {
	if schedule != nil && schedule.Paused && !prior.Schedule.IsNull() {
		before := prior.Schedule.Attributes()
		if schedule.Cron == before["cron"].(types.String).ValueString() && schedule.TimeZone == before["time_zone"].(types.String).ValueString() {
			return json.RawMessage(`{"paused":true}`)
		}
	}
	return jobJSON(schedule, diags)
}
