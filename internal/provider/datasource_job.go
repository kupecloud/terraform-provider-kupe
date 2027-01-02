package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

type JobDataSource struct {
	client *client.Client
}

func NewJobDataSource() datasource.DataSource { return &JobDataSource{} }

func (d *JobDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_job"
}

func (d *JobDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	var source resource.SchemaResponse
	(&JobResource{}).Schema(ctx, resource.SchemaRequest{}, &source)
	attrs := map[string]schema.Attribute{
		"name": schema.StringAttribute{Required: true, Validators: serviceNameValidators(40), Description: "Job name to look up."},
		"tags": tagsDataSourceAttribute(),
	}
	for name, attribute := range source.Schema.Attributes {
		switch name {
		case "name", "tags", "etag", "timeouts":
			continue
		}
		computed, err := computedDataSourceAttribute(attribute)
		if err != nil {
			resp.Diagnostics.AddError("job data source schema", fmt.Sprintf("Attribute %q: %s. This is a bug in the provider.", name, err))
			return
		}
		attrs[name] = computed
	}
	attrs["cluster"] = schema.StringAttribute{Computed: true, Description: "Cluster the job runs on."}
	attrs["namespace"] = schema.StringAttribute{Computed: true, Description: "Namespace the job runs in."}
	resp.Schema = schema.Schema{Description: "Reads a standalone job by name, including its settings and the phase of its definition.", Attributes: attrs}
}

func (d *JobDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = configureClient(req.ProviderData, &resp.Diagnostics)
}

func (d *JobDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config jobModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	job, _, err := d.client.GetJob(ctx, config.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("failed to read job", apiErrorDetail(err))
		return
	}
	state := jobModelFromAPI(job)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
