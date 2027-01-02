package provider

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func (r *JobResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "Manages a standalone job on a Kupe Cloud cluster. Terraform applies the job definition. Use `kupe job run` to start a run. Destroy ends unfinished runs and removes the job from the cluster.",
		Attributes: map[string]schema.Attribute{
			"name":                 schema.StringAttribute{Required: true, Validators: serviceNameValidators(40), PlanModifiers: replace, Description: "Job name, up to 40 characters. Changing it replaces the job."},
			"cluster":              schema.StringAttribute{Required: true, Validators: clusterRefValidators(), PlanModifiers: replace, Description: "Cluster the job runs on. Reference `kupe_cluster.this.name` so Terraform destroys the job first. A cluster that still has jobs cannot be deleted. Changing the cluster replaces the job."},
			"namespace":            schema.StringAttribute{Required: true, Validators: bindingNamespaceValidators(), PlanModifiers: replace, Description: "Existing namespace in the cluster. Changing it replaces the job."},
			"image":                schema.StringAttribute{Required: true, Validators: []validator.String{appImageDigest{}}, Description: "Image pinned by digest. Use `kupe_app_image` to resolve a tag. The image must run as a numbered non-root user."},
			"command":              jobStringsAttribute("Entrypoint, up to 32 strings of 1024 bytes each. Defaults to the image's entrypoint."),
			"args":                 jobStringsAttribute("Arguments, up to 32 strings of 1024 bytes each. Defaults to an empty list."),
			"env":                  jobEnvAttribute(),
			"service_account_name": schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.LengthAtLeast(1)}, Description: "ServiceAccount in the job's namespace that the job runs as, for access to the cluster. Create it and its permissions yourself. Leave it out for no cluster access. Anyone who can start the job, run-jobs API keys included, starts it with this access."},
			"resources":            jobResourcesAttribute(),
			"timeout_seconds":      schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(3600), Validators: []validator.Int64{int64validator.Between(60, 86400)}, Description: "Time limit for a run in seconds, including time waiting for room on the cluster. From 60 to 86400. Defaults to 3600."},
			"retries":              schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(0), Validators: []validator.Int64{int64validator.Between(0, 3)}, Description: "How many times to retry a failed run, from 0 to 3. Defaults to 0."},
			"allow_run_input":      schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), Description: "Allow input on a run started on demand. The job receives it in `KUPE_RUN_INPUT`. Anyone who can read runs can see the input. Defaults to false."},
			"schedule":             jobScheduleAttribute(),
			"tags":                 tagsAttribute(),
			"etag":                 etagAttribute(),
			"phase":                schema.StringAttribute{Computed: true, Description: "Phase of the job definition. `Ready` means the cluster has applied it."},
			"cron_job":             schema.StringAttribute{Computed: true, Description: "Name of the Kubernetes CronJob in the job's namespace."},
			"created_at":           createdAtAttribute("the job"),
			"timeouts":             timeouts.Attributes(ctx, timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

func jobStringsAttribute(description string) schema.ListAttribute {
	return schema.ListAttribute{
		Optional: true, Computed: true, ElementType: types.StringType, Description: description,
		Default:    listdefault.StaticValue(types.ListValueMust(types.StringType, []attr.Value{})),
		Validators: []validator.List{listvalidator.SizeAtMost(32)},
	}
}

func jobEnvAttribute() schema.ListNestedAttribute {
	return schema.ListNestedAttribute{
		Optional: true, Computed: true,
		Default:     listdefault.StaticValue(types.ListValueMust(types.ObjectType{AttrTypes: jobEnvTypes}, []attr.Value{})),
		Validators:  []validator.List{listvalidator.SizeAtMost(100)},
		Description: "Up to 100 environment variables with unique names. Set exactly one of `value` and `secret_key_ref` per entry. Kupe reserves `KUPE_RUN_INPUT`.",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"name":  schema.StringAttribute{Required: true, Description: "Environment variable name."},
			"value": schema.StringAttribute{Optional: true, Description: "Literal value stored in Terraform state. Use `secret_key_ref` for credentials."},
			"secret_key_ref": schema.SingleNestedAttribute{Optional: true, Description: "Key of a Kubernetes Secret in the job's namespace.", Attributes: map[string]schema.Attribute{
				"name": schema.StringAttribute{Required: true, Description: "Secret name."},
				"key":  schema.StringAttribute{Required: true, Validators: []validator.String{configMapKey{}}, Description: "Key in the Secret."},
			}},
		}},
	}
}

func jobResourcesAttribute() schema.SingleNestedAttribute {
	quantities := func(cpu, memory, description string) schema.SingleNestedAttribute {
		return schema.SingleNestedAttribute{
			Optional: true, Computed: true, Description: description, Default: objectdefault.StaticValue(appDefaultQuantities(cpu, memory)),
			Attributes: map[string]schema.Attribute{
				"cpu":    schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(cpu), Validators: cpuQuantityValidators(), Description: "CPU quantity."},
				"memory": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(memory), Validators: sizeQuantityValidators(), Description: "Memory quantity."},
			},
		}
	}
	defaults := types.ObjectValueMust(appResourcesTypes, map[string]attr.Value{
		"requests": appDefaultQuantities("50m", "64Mi"), "limits": appDefaultQuantities("1", "512Mi"),
	})
	return schema.SingleNestedAttribute{
		Optional: true, Computed: true, Default: objectdefault.StaticValue(defaults), Description: "Requests and limits for the job. Each limit must be at least its request.",
		Attributes: map[string]schema.Attribute{
			"requests": quantities("50m", "64Mi", "Resources the job requests. Defaults to 50m CPU and 64Mi memory."),
			"limits":   quantities("1", "512Mi", "Most the job can use. Defaults to 1 CPU and 512Mi memory."),
		},
	}
}

func jobScheduleAttribute() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Optional: true, Description: "Missed runs are not caught up. When a schedule is added or `paused` is set to false, a run that was due in the last 5 minutes may start.",
		Attributes: map[string]schema.Attribute{
			"cron":      schema.StringAttribute{Required: true, Description: "Five-field cron expression. Runs must be at least 5 minutes apart."},
			"time_zone": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("UTC"), Description: "Time zone for the schedule. Defaults to UTC."},
			"paused":    schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), Description: "Pause scheduled runs. Defaults to false."},
		},
	}
}

func (r *JobResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config JobResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for name, list := range map[string]types.List{"command": config.Command, "args": config.Args} {
		for i, item := range list.Elements() {
			if item.IsNull() || (!item.IsUnknown() && len(item.(types.String).ValueString()) > 1024) {
				resp.Diagnostics.AddAttributeError(path.Root(name).AtListIndex(i), "Invalid argument", "Command and argument entries must be strings of at most 1024 bytes.")
			}
		}
	}
	validateJobEnv(config.Env, &resp.Diagnostics)
	validateJobResources(config.Resources, &resp.Diagnostics)
}

func validateJobEnv(env types.List, diags *diag.Diagnostics) {
	rejectNullAppListEntries(env, path.Root("env"), diags)
	names := map[string]bool{}
	for i, item := range env.Elements() {
		if item.IsNull() || item.IsUnknown() {
			continue
		}
		attrs := item.(types.Object).Attributes()
		name, value, ref := attrs["name"].(types.String), attrs["value"].(types.String), attrs["secret_key_ref"].(types.Object)
		base := path.Root("env").AtListIndex(i)
		if !name.IsUnknown() {
			text := name.ValueString()
			if text == "KUPE_RUN_INPUT" {
				diags.AddAttributeError(base.AtName("name"), "Reserved variable", "Kupe sets KUPE_RUN_INPUT for run input.")
			} else if len(text) > 253 || !appEnvNamePattern.MatchString(text) || strings.HasPrefix(text, "..") || text == "." || names[text] {
				diags.AddAttributeError(base.AtName("name"), "Invalid environment variable", "Environment variable names must be valid, unique and at most 253 characters.")
			}
			names[text] = true
		}
		if !value.IsUnknown() && !ref.IsUnknown() && value.IsNull() == ref.IsNull() {
			diags.AddAttributeError(base, "Choose one value source", "Exactly one of value or secret_key_ref must be set.")
		}
		if !value.IsUnknown() && utf8.RuneCountInString(value.ValueString()) > 4096 {
			diags.AddAttributeError(base.AtName("value"), "Value too long", "Environment variable values must be at most 4096 characters.")
		}
	}
}

func validateJobResources(resources types.Object, diags *diag.Diagnostics) {
	if resources.IsNull() || resources.IsUnknown() {
		return
	}
	requests, limits := resources.Attributes()["requests"].(types.Object), resources.Attributes()["limits"].(types.Object)
	for _, key := range []string{"cpu", "memory"} {
		request, limit := jobQuantity(requests, key, "50m", "64Mi"), jobQuantity(limits, key, "1", "512Mi")
		if request.IsUnknown() || limit.IsUnknown() {
			continue
		}
		parse := parseSizeQuantity
		if key == "cpu" {
			parse = parseAppCPUQuantity
		}
		a, aOK := parse(request.ValueString())
		b, bOK := parse(limit.ValueString())
		if aOK && bOK && b.Cmp(a) < 0 {
			diags.AddAttributeError(path.Root("resources").AtName("limits").AtName(key), "Limit below request", "Resource limits must be at least requests.")
		}
	}
}

// Validation runs before Terraform applies nested defaults.
func jobQuantity(quantities types.Object, key, cpu, memory string) types.String {
	if quantities.IsUnknown() {
		return types.StringUnknown()
	}
	if !quantities.IsNull() {
		value := quantities.Attributes()[key].(types.String)
		if !value.IsNull() {
			return value
		}
	}
	if key == "cpu" {
		return types.StringValue(cpu)
	}
	return types.StringValue(memory)
}
