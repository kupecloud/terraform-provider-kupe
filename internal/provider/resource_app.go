package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

var (
	_ resource.Resource                = &AppResource{}
	_ resource.ResourceWithConfigure   = &AppResource{}
	_ resource.ResourceWithImportState = &AppResource{}
)

// AppResource manages the identity and protection independently of deployments.
type AppResource struct {
	managedResource[AppResourceModel, client.App]
}

type AppResourceModel struct {
	Tags               types.Map      `tfsdk:"tags"`
	Name               types.String   `tfsdk:"name"`
	DeletionProtection types.Bool     `tfsdk:"deletion_protection"`
	Phase              types.String   `tfsdk:"phase"`
	ETag               types.String   `tfsdk:"etag"`
	CreatedAt          types.String   `tfsdk:"created_at"`
	Timeouts           timeouts.Value `tfsdk:"timeouts"`
}

func NewAppResource() resource.Resource {
	return &AppResource{managedResource[AppResourceModel, client.App]{kind: &appKind}}
}

var appKind = serviceKind[AppResourceModel, client.App]{
	noun: "app",
	name: func(m *AppResourceModel) string { return m.Name.ValueString() },
	get: func(ctx context.Context, c *client.Client, m *AppResourceModel) (*client.App, string, error) {
		return c.GetApp(ctx, m.Name.ValueString())
	},
	del: func(ctx context.Context, c *client.Client, m *AppResourceModel) error {
		err := c.DeleteApp(ctx, m.Name.ValueString(), m.ETag.ValueString())
		if !appEnvironmentsChanged(err) {
			return err
		}
		// Name what is left, so the diagnostic says what to wait for or
		// delete. An app that cannot be read leaves the list unknown.
		remaining := &appEnvironmentsRemainError{err: err}
		if app, _, getErr := c.GetApp(ctx, m.Name.ValueString()); getErr == nil && app.Status != nil {
			remaining.environments = app.Status.Environments
		}
		return remaining
	},
	mapToState: mapAppToState,
	timeoutsOf: func(m *AppResourceModel) timeouts.Value { return m.Timeouts },
	defaults:   operationTimeouts{create: 30 * time.Minute, update: 20 * time.Minute, delete: 20 * time.Minute},
	ready: readiness[AppResourceModel, client.App]{
		target: "the app's observed generation",
		phase:  appPhase,
		converged: func(app *client.App) bool {
			return app != nil && app.Status != nil && app.Status.Phase != phaseTerminating &&
				app.Status.ObservedGeneration >= app.Generation
		},
		failed: func(app *client.App) (time.Duration, bool) { return 0, appPhase(app) == phaseTerminating },
	},
	settingsChanged: func(prior *AppResourceModel, current *client.App) []string {
		var changed []string
		if tagsChanged(prior.Tags, current.Tags) {
			changed = append(changed, "tags")
		}
		if prior.DeletionProtection.ValueBool() != current.DeletionProtection {
			changed = append(changed, "deletion_protection")
		}
		return changed
	},
	deleteRefused: func(m *AppResourceModel, err error) (string, string, bool) {
		var remaining *appEnvironmentsRemainError
		if errors.As(err, &remaining) {
			return "app still has an environment", remaining.detail(m.Name.ValueString()), true
		}
		if !client.IsDeletionProtected(err) {
			return "", "", false
		}
		return "app has deletion protection enabled", fmt.Sprintf("App %q was not deleted because deletion protection is on. Set `deletion_protection = false` on the app and its environments, run `terraform apply`, then destroy them. Terraform destroys the environments before the app, and the platform keeps an app while any environment remains.", m.Name.ValueString()), true
	},
	stillDeleting: func(m *AppResourceModel) string {
		return fmt.Sprintf("The platform accepted the delete, but app %q is still being removed. Terraform has removed it from state. Cleanup continues in the background and the name stays reserved until it finishes. Check the app in the Kupe console before you create it again.", m.Name.ValueString())
	},
}

// appEnvironmentsChanged reports kupe-api refusing an app delete because the
// app still has an environment: Terraform reviews an empty environment list,
// and the API answers 412 when the app's environments differ from it
// (kupe-api handler_app.go, appEnvironmentDeletionReview). A stale ETag is
// also a 412 with the same code, so the message tells them apart.
func appEnvironmentsChanged(err error) bool {
	var apiErr *client.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusPreconditionFailed &&
		strings.Contains(apiErr.Message, "environments changed")
}

// appEnvironmentsRemainError is kupe-api's refusal to delete an app that
// still has environments, with the environments the app reported, if it
// could be read. kupe-api refuses for any environment: one still being
// deleted, or one created outside this configuration.
type appEnvironmentsRemainError struct {
	err          error
	environments []client.AppEnvironmentSummary
}

func (e *appEnvironmentsRemainError) Error() string { return e.err.Error() }
func (e *appEnvironmentsRemainError) Unwrap() error { return e.err }

func (e *appEnvironmentsRemainError) detail(app string) string {
	if len(e.environments) == 0 {
		return fmt.Sprintf("App %q was not deleted: it still has an environment, either one still being deleted or one created outside this configuration. Delete it, then run apply again.", app)
	}
	names := make([]string, 0, len(e.environments))
	for _, env := range e.environments {
		name := strconv.Quote(env.Name)
		if env.Phase != "" {
			name += " (" + env.Phase + ")"
		}
		names = append(names, name)
	}
	if len(names) == 1 {
		return fmt.Sprintf("App %q was not deleted: it still has environment %s. Wait for it to go, or delete it if it was created outside this configuration, then run apply again.", app, names[0])
	}
	list := strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	return fmt.Sprintf("App %q was not deleted: it still has environments %s. Wait for them to go, or delete any created outside this configuration, then run apply again.", app, list)
}

func (r *AppResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_app"
}

func (r *AppResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a Kupe app: its name and deletion protection. Updates that only change `tags` return once accepted, without waiting for readiness. Each place the app runs is a `kupe_app_environment`. Create and update wait until the platform has applied the app's settings, without waiting for its environments. To destroy the app, turn deletion protection off and apply, then destroy its environments before the app. No cluster is deleted.",
		Attributes: map[string]schema.Attribute{
			"tags":                tagsAttribute(),
			"name":                schema.StringAttribute{Required: true, Description: "App name: an RFC 1123 label of at most 32 characters without `--`.", Validators: appNameValidators(32), PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"deletion_protection": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), Description: "Protects the app from deletion. Defaults to `true`. Set it to `false` and apply before you destroy the app.", PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}},
			"phase":               schema.StringAttribute{Computed: true, Description: "Current app phase."},
			"etag":                etagAttribute(),
			"created_at":          createdAtAttribute("the app"),
			"timeouts":            timeouts.Attributes(ctx, timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

func (r *AppResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state AppResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app, etag, err := r.client.GetApp(ctx, state.Name.ValueString())
	if client.ErrorCode(err) == client.CodeAppsUnavailable {
		resp.Diagnostics.AddWarning("apps unavailable", apiErrorDetail(err))
		return
	}
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("failed to read app", apiErrorDetail(err))
		return
	}
	mapAppToState(app, etag, &state)
	if resp.Private != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, "app_uid", []byte(strconv.Quote(app.UID)))...)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *AppResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan AppResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	protected := plan.DeletionProtection.ValueBool()
	app, etag, err := r.client.CreateApp(ctx, client.CreateAppRequest{Tags: tagsToAPI(plan.Tags), Name: plan.Name.ValueString(), DeletionProtection: &protected})
	if err != nil {
		resp.Diagnostics.AddError("failed to create app", apiErrorDetail(err))
		return
	}
	if resp.Private != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, "app_uid", []byte(strconv.Quote(app.UID)))...)
	}
	mapAppToState(app, etag, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	timeout, diags := plan.Timeouts.Create(ctx, appKind.defaults.create)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.waitAppObserved(ctx, timeout, "create", app, &plan, &resp.State, &resp.Diagnostics)
}

func (r *AppResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state AppResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	uidData, uidDiags := req.Private.GetKey(ctx, "app_uid")
	resp.Diagnostics.Append(uidDiags...)
	var uid string
	if err := json.Unmarshal(uidData, &uid); err != nil || uid == "" {
		resp.Diagnostics.AddError("failed to update app", "Refresh the app before applying again.")
		return
	}
	if resp.Diagnostics.HasError() {
		return
	}
	// A request-scoped descriptor keeps UID checks local to this operation;
	// other managed resources retain their existing lifecycle policy.
	guarded := r.managedResource
	kind := *r.kind
	guarded.kind = &kind
	kind.get = func(ctx context.Context, c *client.Client, m *AppResourceModel) (*client.App, string, error) {
		app, etag, err := c.GetApp(ctx, m.Name.ValueString())
		if err == nil && app.UID != uid {
			return nil, "", errAppIdentityChanged
		}
		return app, etag, err
	}
	var accepted *client.App
	patch := client.PatchAppRequest{Tags: tagsPatch(plan.Tags, state.Tags)}
	if !plan.DeletionProtection.Equal(state.DeletionProtection) {
		protected := plan.DeletionProtection.ValueBool()
		patch.DeletionProtection = &protected
	}
	var send patchFunc[client.App]
	if patch.DeletionProtection != nil || patch.Tags != nil {
		send = func(ctx context.Context, etag string) (*client.App, string, error) {
			if _, _, err := kind.get(ctx, r.client, &state); err != nil {
				return nil, "", err
			}
			app, nextETag, err := r.client.PatchApp(ctx, plan.Name.ValueString(), etag, patch)
			if err == nil {
				accepted = app
			}
			return app, nextETag, err
		}
	}
	guarded.update(ctx, &plan, &state, state.ETag.ValueString(), send, false, &resp.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || accepted == nil || patch.DeletionProtection == nil {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, appKind.defaults.update)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.waitAppObserved(ctx, timeout, "update", accepted, &plan, &resp.State, &resp.Diagnostics)
}

func appPhase(app *client.App) string {
	if app == nil || app.Status == nil {
		return ""
	}
	return app.Status.Phase
}

func mapAppToState(app *client.App, etag string, state *AppResourceModel) {
	state.Tags = tagsFromAPI(app.Tags)
	state.Name = types.StringValue(app.Name)
	state.DeletionProtection = types.BoolValue(app.DeletionProtection)
	state.Phase = types.StringValue(appPhase(app))
	state.ETag = types.StringValue(etag)
	state.CreatedAt = types.StringValue(app.CreatedAt)
}

// App identity is independent of its opaque ETag. A same-name recreation
// cannot verify an accepted write or receive its stale retry.
const appIdentityChangedMessage = "The app was deleted and created again with the same name after the plan. Run plan again before applying."

type appIdentityChangedError struct{}

func (appIdentityChangedError) Error() string { return appIdentityChangedMessage }

var errAppIdentityChanged error = appIdentityChangedError{}

func (r *AppResource) waitAppObserved(ctx context.Context, timeout time.Duration, op string, accepted *client.App, m *AppResourceModel, state *tfsdk.State, diags *diag.Diagnostics) {
	last := accepted
	err := pollUntil(ctx, timeout, func(ctx context.Context) (bool, error) {
		app, etag, err := r.client.GetApp(ctx, accepted.Name)
		if err != nil {
			return false, err
		}
		if app.UID != accepted.UID {
			return true, errAppIdentityChanged
		}
		last = app
		mapAppToState(app, etag, m)
		diags.Append(state.Set(ctx, m)...)
		if diags.HasError() {
			return true, errReadyFailed
		}
		if appPhase(app) == phaseTerminating {
			return true, errReadyFailed
		}
		return app.Status != nil && app.Status.ObservedGeneration >= accepted.Generation, nil
	})
	if err == nil {
		return
	}
	summary := "failed to update app"
	if op == "create" {
		summary = "failed to create app"
	}
	switch {
	case errors.Is(err, errAppIdentityChanged):
		diags.AddError(summary, appIdentityChangedMessage)
	case errors.Is(err, errReadyFailed):
		diags.AddError(summary, r.failedDetail(op, m, last))
	case isTerminalAPIError(err):
		diags.AddError(summary, apiErrorDetail(err))
	default:
		diags.AddError(summary, r.timedOutDetail(op, timeout, m, last))
	}
}
