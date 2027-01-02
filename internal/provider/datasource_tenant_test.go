package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccTenantDataSource(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "kupe" {
  host    = %q
  tenant  = "acme"
  api_key = "kupe_test_key"
}

data "kupe_tenant" "current" {}
`, mock.url()),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.kupe_tenant.current", "name", "acme"),
					resource.TestCheckResourceAttr("data.kupe_tenant.current", "plan", "starter"),
					resource.TestCheckResourceAttr("data.kupe_tenant.current", "display_name", "Acme Corp"),
				),
			},
		},
	})
}

// TestAccTenantDataSource_OverageSwitches pins the overage switches
// (CREDIT-41, registry CREDIT-85): each attribute reads its own field of the
// API's overage, one switch on at a time so a crossed mapping goes red. The
// mock also sends the spend cap (an amount) and the deprecated enforce flags;
// neither reaches state.
func TestAccTenantDataSource_OverageSwitches(t *testing.T) {
	switches := []struct{ api, attr string }{
		{"clusters", "overage_clusters"},
		{"databases", "overage_databases"},
		{"registry", "overage_registry"},
		{"logs", "overage_logs"},
		{"metrics", "overage_metrics"},
	}
	cases := []string{"none"}
	for _, s := range switches {
		cases = append(cases, s.api)
	}
	for _, on := range cases {
		t.Run(on+" on", func(t *testing.T) {
			mock := newMockKupeAPI()
			defer mock.close()
			overage := mock.tenant["overage"].(map[string]any)
			checks := []resource.TestCheckFunc{noTenantAmountOrEnforce}
			for _, s := range switches {
				overage[s.api] = s.api == on
				want := "false"
				if s.api == on {
					want = "true"
				}
				checks = append(checks, resource.TestCheckResourceAttr("data.kupe_tenant.current", s.attr, want))
			}

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
				Steps: []resource.TestStep{
					{
						Config: fmt.Sprintf(`
provider "kupe" {
  host    = %q
  tenant  = "acme"
  api_key = "kupe_test_key"
}

data "kupe_tenant" "current" {}
`, mock.url()),
						Check: resource.ComposeAggregateTestCheckFunc(checks...),
					},
				},
			})
		})
	}
}

// TestAccTenantDataSource_OverageRegistryMissing pins that a tenant response
// without `registry` in its overage (a kupe-api older than CREDIT-83) reads
// overage_registry as false. Clusters overage is on, so reading the registry
// from the clusters switch goes red.
func TestAccTenantDataSource_OverageRegistryMissing(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	overage := mock.tenant["overage"].(map[string]any)
	delete(overage, "registry")
	overage["clusters"] = true

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "kupe" {
  host    = %q
  tenant  = "acme"
  api_key = "kupe_test_key"
}

data "kupe_tenant" "current" {}
`, mock.url()),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.kupe_tenant.current", "overage_clusters", "true"),
					resource.TestCheckResourceAttr("data.kupe_tenant.current", "overage_registry", "false"),
				),
			},
		},
	})
}

// noTenantAmountOrEnforce fails when the tenant's state carries the spend
// cap, any amount the mock serves, or the removed enforce attributes.
func noTenantAmountOrEnforce(s *terraform.State) error {
	rs, ok := s.RootModule().Resources["data.kupe_tenant.current"]
	if !ok {
		return fmt.Errorf("data.kupe_tenant.current not in state")
	}
	for k, v := range rs.Primary.Attributes {
		for _, banned := range []string{"enforce", "spend", "cap"} {
			if strings.Contains(k, banned) {
				return fmt.Errorf("state carries attribute %q", k)
			}
		}
		if strings.Contains(v, "50.00") {
			return fmt.Errorf("state carries the spend cap in %q = %q", k, v)
		}
	}
	return nil
}

func TestAccPlanDataSource(t *testing.T) {
	tests := []struct {
		name string
		// maxDatabases is the plan's maxDatabases in the API response;
		// nil leaves it out, as an older kupe-api does.
		maxDatabases any
		maxJobs      any
		// registry is the plan's registry allowance; nil leaves it out, as a
		// plan without a registry (or an older kupe-api) does.
		registry map[string]any
		check    resource.TestCheckFunc
	}{
		{
			name:         "limited plan",
			maxDatabases: float64(1),
			maxJobs:      float64(10),
			check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.kupe_plan.starter", "max_databases", "1"),
				resource.TestCheckResourceAttr("data.kupe_plan.starter", "max_jobs", "10"),
			),
		},
		{
			name:         "unlimited jobs report 0 like max_clusters",
			maxDatabases: float64(1),
			maxJobs:      float64(0),
			check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.kupe_plan.starter", "max_databases", "1"),
				resource.TestCheckResourceAttr("data.kupe_plan.starter", "max_jobs", "0"),
			),
		},
		{
			name:         "null job limit",
			maxDatabases: float64(1),
			check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.kupe_plan.starter", "max_databases", "1"),
				resource.TestCheckNoResourceAttr("data.kupe_plan.starter", "max_jobs"),
			),
		},
		{
			name:         "unlimited databases",
			maxDatabases: float64(0),
			maxJobs:      float64(10),
			check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.kupe_plan.starter", "max_databases", "0"),
				resource.TestCheckResourceAttr("data.kupe_plan.starter", "max_jobs", "10"),
			),
		},
		{
			name:    "database limit not reported stays null",
			maxJobs: float64(10),
			check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr("data.kupe_plan.starter", "max_databases"),
				resource.TestCheckResourceAttr("data.kupe_plan.starter", "max_jobs", "10"),
			),
		},
		{
			name:     "registry allowance",
			registry: map[string]any{"maxStorage": "5Gi", "includedStorage": "1Gi"},
			check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.kupe_plan.starter", "registry_max_storage", "5Gi"),
				resource.TestCheckResourceAttr("data.kupe_plan.starter", "registry_included_storage", "1Gi"),
			),
		},
		{
			name:     "unlimited registry reports 0",
			registry: map[string]any{"maxStorage": "0", "includedStorage": "0"},
			check:    resource.TestCheckResourceAttr("data.kupe_plan.starter", "registry_max_storage", "0"),
		},
		{
			name: "no registry stays null",
			check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr("data.kupe_plan.starter", "registry_max_storage"),
				resource.TestCheckNoResourceAttr("data.kupe_plan.starter", "registry_included_storage"),
			),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := newMockKupeAPI()
			defer mock.close()
			if tt.maxDatabases != nil {
				mock.plans["starter"]["maxDatabases"] = tt.maxDatabases
			}
			mock.plans["starter"]["maxJobs"] = tt.maxJobs
			if tt.registry != nil {
				mock.plans["starter"]["registry"] = tt.registry
			}

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
				Steps: []resource.TestStep{
					{
						Config: fmt.Sprintf(`
provider "kupe" {
  host    = %q
  tenant  = "acme"
  api_key = "kupe_test_key"
}

data "kupe_plan" "starter" {
  name = "starter"
}
`, mock.url()),
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr("data.kupe_plan.starter", "display_name", "Starter"),
							// The mock serves platformFee "29.00"; the
							// attribute stays null all the same (no platform
							// costs in Terraform, kupecloud/kupe-api#42).
							resource.TestCheckNoResourceAttr("data.kupe_plan.starter", "platform_fee"),
							resource.TestCheckResourceAttr("data.kupe_plan.starter", "max_clusters", "3"),
							tt.check,
						),
					},
				},
			})
		})
	}
}
