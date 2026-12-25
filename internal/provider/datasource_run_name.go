package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

var _ datasource.DataSource = &RunNameDataSource{}

type RunNameDataSource struct {
	client *client.Client
}

func NewRunNameDataSource() datasource.DataSource {
	return &RunNameDataSource{}
}

func (d *RunNameDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_run_name"
}

func (d *RunNameDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	var source resource.SchemaResponse
	(&RunNameResource{}).Schema(ctx, resource.SchemaRequest{}, &source)
	attrs := map[string]schema.Attribute{
		"name":    schema.StringAttribute{Required: true, Description: "Run name to look up."},
		"cluster": schema.StringAttribute{Computed: true, Description: "Cluster the name is assigned to."},
	}
	for _, key := range []string{"hostname", "created_at", "phase", "used_by"} {
		computed, err := computedDataSourceAttribute(source.Schema.Attributes[key])
		if err != nil {
			resp.Diagnostics.AddError("run name data source schema", fmt.Sprintf("Attribute %q: %s. This is a bug in the provider.", key, err))
			return
		}
		attrs[key] = computed
	}
	resp.Schema = schema.Schema{
		Description: "Reads one Kupe run name by name.",
		Attributes:  attrs,
	}
}

func (d *RunNameDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = configureClient(req.ProviderData, &resp.Diagnostics)
}

func (d *RunNameDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config runNameModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	claim, err := d.client.GetRunName(ctx, config.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("failed to read run name", apiErrorDetail(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, runNameState(claim))...)
}
