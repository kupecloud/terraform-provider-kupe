package provider

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

var (
	_ resource.Resource                = &RunNameResource{}
	_ resource.ResourceWithImportState = &RunNameResource{}
)

var runNameRetryTimeout = 2 * time.Minute

type RunNameResource struct {
	client *client.Client
}

type runNameModel struct {
	Name      types.String `tfsdk:"name"`
	Cluster   types.String `tfsdk:"cluster"`
	Hostname  types.String `tfsdk:"hostname"`
	Phase     types.String `tfsdk:"phase"`
	UsedBy    types.List   `tfsdk:"used_by"`
	CreatedAt types.String `tfsdk:"created_at"`
}

var runNameUseType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"kind":      types.StringType,
	"namespace": types.StringType,
	"name":      types.StringType,
}}

// The hostname and timestamp belong to a particular claim. Keep them for
// in-place updates, and let a replacement compute the new claim's values.
type runNameUseStateForUnknown struct {
	planmodifier.String
}

func (m runNameUseStateForUnknown) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var current, planned types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &current)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("name"), &planned)...)
	if !resp.Diagnostics.HasError() && current.Equal(planned) {
		m.String.PlanModifyString(ctx, req, resp)
	}
}

func NewRunNameResource() resource.Resource {
	return &RunNameResource{}
}

func (r *RunNameResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_run_name"
}

func (r *RunNameResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Claims a kupe.run hostname for your tenant on a cluster.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Required:    true,
				Description: "Name to claim, without the .kupe.run suffix. Changing it replaces the claim.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"cluster": schema.StringAttribute{
				Required:    true,
				Description: "Cluster the name is assigned to. Changes apply in place once the name is free of uses.",
			},
			"hostname": schema.StringAttribute{
				Computed:    true,
				Description: "Full kupe.run hostname.",
				PlanModifiers: []planmodifier.String{
					runNameUseStateForUnknown{stringplanmodifier.UseStateForUnknown()},
				},
			},
			"created_at": schema.StringAttribute{
				Computed:    true,
				Description: "Timestamp when the name was claimed.",
				PlanModifiers: []planmodifier.String{
					runNameUseStateForUnknown{stringplanmodifier.UseStateForUnknown()},
				},
			},
			"phase": schema.StringAttribute{
				Computed:    true,
				Description: "Current phase of the claim: Pending, Bound, InUse, NoCluster (its cluster was deleted) or Released.",
			},
			"used_by": schema.ListNestedAttribute{
				Computed:    true,
				Description: "Objects using the hostname.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"kind":      schema.StringAttribute{Computed: true, Description: "Kind of the object."},
						"namespace": schema.StringAttribute{Computed: true, Description: "Namespace of the object."},
						"name":      schema.StringAttribute{Computed: true, Description: "Name of the object."},
					},
				},
			},
		},
	}
}

func (r *RunNameResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req.ProviderData, &resp.Diagnostics)
}

func (r *RunNameResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan runNameModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// This POST is safe to repeat on an explicit throttle or busy response.
	// An existing claim for this name and cluster succeeds with the claim.
	var claimed *client.RunName
	err := retryRunNameOperation(ctx, func(c context.Context) error {
		var err error
		claimed, err = r.client.ClaimRunName(c, plan.Name.ValueString(), plan.Cluster.ValueString())
		return err
	}, retryRunNameClaim)
	if err != nil {
		resp.Diagnostics.AddError("failed to claim run name", apiErrorDetail(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, runNameState(claimed))...)
}

func (r *RunNameResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state runNameModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	claim, err := r.client.GetRunName(ctx, state.Name.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("failed to read run name", apiErrorDetail(err))
		return
	}
	if claim.Phase == "Released" {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, runNameState(claim))...)
}

func (r *RunNameResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan runNameModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var updated *client.RunName
	err := retryRunNameOperation(ctx, func(c context.Context) error {
		var err error
		updated, err = r.client.UpdateRunName(c, plan.Name.ValueString(), plan.Cluster.ValueString())
		return err
	}, runNameInUse)
	if apiErr := runNameInUse(err); apiErr != nil {
		resp.Diagnostics.AddError("failed to change run name cluster", runNameInUseDetail(apiErr, plan.Hostname.ValueString(), "change cluster"))
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("failed to change run name cluster", apiErrorDetail(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, runNameState(updated))...)
}

func (r *RunNameResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state runNameModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := retryRunNameOperation(ctx, func(c context.Context) error {
		return r.client.ReleaseRunName(c, state.Name.ValueString())
	}, runNameInUse)
	if apiErr := runNameInUse(err); apiErr != nil {
		resp.Diagnostics.AddError("run name release refused while in use", runNameInUseDetail(apiErr, state.Hostname.ValueString(), "destroy the run name"))
		return
	}
	if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("failed to release run name", apiErrorDetail(err))
	}
}

func (r *RunNameResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

func runNameState(claim *client.RunName) runNameModel {
	users := make([]attr.Value, 0, len(claim.UsedBy))
	for _, use := range claim.UsedBy {
		users = append(users, types.ObjectValueMust(runNameUseType.AttrTypes, map[string]attr.Value{
			"kind":      types.StringValue(use.Kind),
			"namespace": types.StringValue(use.Namespace),
			"name":      types.StringValue(use.Name),
		}))
	}
	return runNameModel{
		Name:      types.StringValue(claim.Name),
		Cluster:   types.StringValue(claim.Cluster),
		Hostname:  types.StringValue(claim.Hostname),
		Phase:     types.StringValue(claim.Phase),
		UsedBy:    types.ListValueMust(runNameUseType, users),
		CreatedAt: types.StringValue(claim.CreatedAt),
	}
}

func retryRunNameClaim(err error) *client.APIError {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusTooManyRequests || apiErr.Code == client.CodeRunNameBusy) {
		return apiErr
	}
	return nil
}

func runNameInUse(err error) *client.APIError {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict && apiErr.Code == client.CodeRunNameInUse {
		return apiErr
	}
	return nil
}

// Retry only the selected refusals. Keep the last API response if the deadline
// expires so Terraform can report the reason the operation was refused.
func retryRunNameOperation(ctx context.Context, operation func(context.Context) error, retryable func(error) *client.APIError) error {
	var lastRefusal *client.APIError
	var retryAt time.Time
	err := pollUntil(ctx, runNameRetryTimeout, func(c context.Context) (bool, error) {
		if c.Err() != nil {
			return true, c.Err()
		}
		if time.Now().Before(retryAt) {
			return false, nil
		}
		err := operation(c)
		refusal := retryable(err)
		if refusal == nil {
			return true, err
		}
		lastRefusal = refusal
		retryAt = time.Time{}
		if seconds, parseErr := strconv.ParseUint(refusal.RetryAfter, 10, 32); parseErr == nil {
			retryAt = time.Now().Add(time.Duration(seconds) * time.Second)
		} else if date, parseErr := http.ParseTime(refusal.RetryAfter); parseErr == nil {
			retryAt = date
		}
		return false, nil
	})
	if lastRefusal != nil && errors.Is(err, context.DeadlineExceeded) {
		return lastRefusal
	}
	return err
}
