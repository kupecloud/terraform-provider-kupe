package client

import (
	"context"
	"net/http"
)

// RunName is a tenant's claim on a kupe.run hostname.
type RunName struct {
	Name       string       `json:"name"`
	Hostname   string       `json:"hostname"`
	Cluster    string       `json:"cluster"`
	Phase      string       `json:"phase"`
	UsedBy     []RunNameUse `json:"usedBy"`
	ReleasedAt string       `json:"releasedAt,omitempty"`
	CreatedAt  string       `json:"createdAt"`
}

// RunNameUse identifies an object using a hostname.
type RunNameUse struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// ClaimRunName claims or reclaims a name on a cluster.
func (c *Client) ClaimRunName(ctx context.Context, name, cluster string) (*RunName, error) {
	var result RunName
	_, err := c.request(ctx, http.MethodPost, c.tenantPath("run-names"), struct {
		Name    string `json:"name"`
		Cluster string `json:"cluster"`
	}{Name: name, Cluster: cluster}, &result)
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// GetRunName reads a single claim by name.
func (c *Client) GetRunName(ctx context.Context, name string) (*RunName, error) {
	var result RunName
	_, err := c.request(ctx, http.MethodGet, c.tenantPath("run-names", name), nil, &result)
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateRunName sets the cluster directly, with no conditional write.
func (c *Client) UpdateRunName(ctx context.Context, name, cluster string) (*RunName, error) {
	var result RunName
	_, err := c.request(ctx, http.MethodPatch, c.tenantPath("run-names", name), struct {
		Cluster string `json:"cluster"`
	}{Cluster: cluster}, &result)
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// ReleaseRunName releases the claim. The API accepts repeated releases.
func (c *Client) ReleaseRunName(ctx context.Context, name string) error {
	_, err := c.request(ctx, http.MethodDelete, c.tenantPath("run-names", name), nil, nil)
	return err
}
