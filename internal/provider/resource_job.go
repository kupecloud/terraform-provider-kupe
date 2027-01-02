package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

var (
	_ resource.ResourceWithConfigure      = &JobResource{}
	_ resource.ResourceWithImportState    = &JobResource{}
	_ resource.ResourceWithValidateConfig = &JobResource{}
)

type JobResource struct {
	managedResource[JobResourceModel, client.Job]
}

func NewJobResource() resource.Resource {
	return &JobResource{managedResource[JobResourceModel, client.Job]{kind: &jobKind}}
}

func (r *JobResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_job"
}

var jobFailureGrace = 30 * time.Second

var jobKind = serviceKind[JobResourceModel, client.Job]{
	noun: "job",
	name: func(m *JobResourceModel) string { return m.Name.ValueString() },
	get: func(ctx context.Context, c *client.Client, m *JobResourceModel) (*client.Job, string, error) {
		return c.GetJob(ctx, m.Name.ValueString())
	},
	del: func(ctx context.Context, c *client.Client, m *JobResourceModel) error {
		return c.DeleteJob(ctx, m.Name.ValueString())
	},
	mapToState: func(j *client.Job, etag string, m *JobResourceModel) {
		m.jobModel = jobModelFromAPI(j)
		m.ETag = types.StringValue(etag)
	},
	timeoutsOf: func(m *JobResourceModel) timeouts.Value { return m.Timeouts },
	defaults:   operationTimeouts{create: 10 * time.Minute, update: 10 * time.Minute, delete: 10 * time.Minute},
	ready: readiness[JobResourceModel, client.Job]{
		target: "Ready", phase: jobPhase, converged: jobConverged,
		failed: func(j *client.Job) (time.Duration, bool) {
			switch jobPhase(j) {
			case phaseTerminating:
				return 0, true
			case "Failed":
				// A failed apply only advances the Ready condition's generation.
				for _, condition := range j.Status.Conditions {
					if condition.Type == client.ConditionReady {
						return jobFailureGrace, condition.ObservedGeneration >= j.Generation
					}
				}
			}
			return 0, false
		},
		message: func(j *client.Job) string {
			if j == nil || j.Status == nil {
				return ""
			}
			return client.ConditionMessage(j.Status.Conditions, client.ConditionReady)
		},
	},
	settingsChanged: func(prior *JobResourceModel, current *client.Job) []string {
		now := jobModelFromAPI(current)
		return now.changes(&prior.jobModel)
	},
	stillDeleting: func(m *JobResourceModel) string {
		return fmt.Sprintf("The platform accepted the delete, but job %q was still being deleted when the timeout ran out. Terraform has removed it from state and the platform finishes in the background. To wait longer, set `timeouts.delete = \"20m\"`.", m.Name.ValueString())
	},
}

func jobPhase(j *client.Job) string {
	if j == nil || j.Status == nil {
		return ""
	}
	return j.Status.Phase
}

func jobConverged(j *client.Job) bool {
	return jobPhase(j) == "Ready" && j.Status.ObservedGeneration >= j.Generation
}

var errJobIdentityChanged = errors.New("the job was replaced with another job of the same name. Run terraform plan again before applying")

// A fresh ETag belongs to the object that returned it. Pin the UID for this
// operation so neither a retry nor a readiness poll can follow a replacement.
func (r *JobResource) guarded(uid string) managedResource[JobResourceModel, client.Job] {
	guarded := r.managedResource
	kind := *r.kind
	guarded.kind = &kind
	kind.get = func(ctx context.Context, c *client.Client, m *JobResourceModel) (*client.Job, string, error) {
		job, etag, err := r.kind.get(ctx, c, m)
		if err == nil && job.UID != uid {
			return nil, "", errJobIdentityChanged
		}
		return job, etag, err
	}
	return guarded
}

// Import uses the shared name importer and then reads the job. Keep its
// identity private, alongside the opaque ETag in the public state.
func (r *JobResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	reader := r.managedResource
	kind := *r.kind
	reader.kind = &kind
	kind.mapToState = func(job *client.Job, etag string, m *JobResourceModel) {
		r.kind.mapToState(job, etag, m)
		if resp.Private != nil {
			resp.Diagnostics.Append(resp.Private.SetKey(ctx, "job_uid", []byte(strconv.Quote(job.UID)))...)
		}
	}
	reader.Read(ctx, req, resp)
}

func (r *JobResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan JobResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body, diags := plan.request(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	job, etag, err := r.client.CreateJob(ctx, body)
	if err != nil {
		resp.Diagnostics.AddError("failed to create job", apiErrorDetail(err))
		return
	}
	if resp.Private != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, "job_uid", []byte(strconv.Quote(job.UID)))...)
	}
	guarded := r.guarded(job.UID)
	guarded.created(ctx, job, etag, &plan, &resp.State, &resp.Diagnostics)
}

func (r *JobResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior JobResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	uidData, diags := req.Private.GetKey(ctx, "job_uid")
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	var uid string
	if err := json.Unmarshal(uidData, &uid); err != nil || uid == "" {
		resp.Diagnostics.AddError("failed to update job", "Refresh the job with terraform plan before applying again.")
		return
	}
	guarded := r.guarded(uid)
	changes := plan.changes(&prior.jobModel)
	var send patchFunc[client.Job]
	if len(changes) > 0 {
		patch, diags := plan.patch(ctx, &prior.jobModel, changes)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		send = func(ctx context.Context, etag string) (*client.Job, string, error) {
			return r.client.UpdateJob(ctx, plan.Name.ValueString(), etag, patch)
		}
	}
	wait := len(changes) > 1 || (len(changes) == 1 && changes[0] != "tags")
	guarded.update(ctx, &plan, &prior, prior.ETag.ValueString(), send, wait, &resp.State, &resp.Diagnostics)
}
