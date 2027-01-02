package client

import (
	"context"
	"net/http"
	"net/url"
)

// Tenant represents a tenant in the API response.
type Tenant struct {
	Name            string        `json:"name"`
	DisplayName     string        `json:"displayName"`
	ContactEmail    string        `json:"contactEmail"`
	Plan            string        `json:"plan"`
	Overage         TenantOverage `json:"overage"`
	ResourceVersion string        `json:"resourceVersion"`
	CreatedAt       string        `json:"createdAt"`
	Status          any           `json:"status,omitempty"`
	Members         any           `json:"members,omitempty"`
}

// TenantOverage is which services may run past the plan's credit, up to the
// tenant's spend cap. The spend cap is an amount and is not decoded: the
// provider carries no money (as kupe-cli). Do not add a spendCap field here.
// Overage is changed in the console.
type TenantOverage struct {
	Clusters  bool `json:"clusters"`
	Databases bool `json:"databases"`
	Registry  bool `json:"registry"`
	Logs      bool `json:"logs"`
	Metrics   bool `json:"metrics"`
}

// GetTenant returns the tenant's details.
func (c *Client) GetTenant(ctx context.Context) (*Tenant, string, error) {
	var tenant Tenant
	etag, err := c.request(ctx, http.MethodGet, c.tenantPath(), nil, &tenant)
	if err != nil {
		return nil, "", err
	}
	return &tenant, etag, nil
}

// Plan represents a platform plan. It carries no amount: kupe-api's
// platformFee is not decoded, so kupe_plan.platform_fee is always null (no
// platform costs in Terraform; kupecloud/kupe-api#42). Do not add a price,
// fee, cost or currency field here.
type Plan struct {
	Name              string `json:"name"`
	DisplayName       string `json:"displayName"`
	ResourcePool      any    `json:"resourcePool,omitempty"`
	ObservabilityPool any    `json:"observabilityPool,omitempty"`
	MaxClusters       int64  `json:"maxClusters"`
	// MaxDatabases is nil when the API does not report a database limit
	// (an older kupe-api, or a plan that does not set one).
	MaxDatabases *int64 `json:"maxDatabases,omitempty"`
	// MaxJobs is nil when the API reports no job limit, zero for unlimited.
	MaxJobs *int64 `json:"maxJobs,omitempty"`
	// Registry is the plan's registry storage allowance; nil when the plan
	// includes no registry (or the API is older than registries).
	Registry *PlanRegistry `json:"registry,omitempty"`
}

// PlanRegistry is a plan's registry storage allowance, in binary units.
type PlanRegistry struct {
	// MaxStorage is the most a tenant's registry may store; "0" means
	// unlimited.
	MaxStorage string `json:"maxStorage"`
	// IncludedStorage is the storage the plan includes.
	IncludedStorage string `json:"includedStorage"`
}

// GetPlan returns a platform plan.
func (c *Client) GetPlan(ctx context.Context, name string) (*Plan, error) {
	var plan Plan
	_, err := c.request(ctx, http.MethodGet, "/api/v1/plans/"+url.PathEscape(name), nil, &plan)
	if err != nil {
		return nil, err
	}
	return &plan, nil
}
