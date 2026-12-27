package provider

import (
	"net/http"
	"regexp"
	"testing"

	acc "github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

const runNameDataSourceConfig = `
data "kupe_run_name" "test" {
  name = "shop"
}
`

func TestAccRunNameDataSource(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	mock.runNames["shop"] = &client.RunName{
		Name: "shop", Cluster: "europe", Hostname: "shop.kupe.run", Phase: "InUse", CreatedAt: mockRunNameCreated,
		UsedBy: []client.RunNameUse{{Kind: "HTTPRoute", Namespace: "web", Name: "shop"}},
	}
	const addr = "data.kupe_run_name.test"
	acc.UnitTest(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acc.TestStep{
			{
				Config: testAccProviderConfig(mock.url()) + runNameDataSourceConfig,
				Check: acc.ComposeAggregateTestCheckFunc(
					acc.TestCheckResourceAttr(addr, "name", "shop"),
					acc.TestCheckResourceAttr(addr, "cluster", "europe"),
					acc.TestCheckResourceAttr(addr, "hostname", "shop.kupe.run"),
					acc.TestCheckResourceAttr(addr, "phase", "InUse"),
					acc.TestCheckResourceAttr(addr, "created_at", mockRunNameCreated),
					acc.TestCheckResourceAttr(addr, "used_by.#", "1"),
					acc.TestCheckResourceAttr(addr, "used_by.0.kind", "HTTPRoute"),
					acc.TestCheckResourceAttr(addr, "used_by.0.namespace", "web"),
					acc.TestCheckResourceAttr(addr, "used_by.0.name", "shop"),
					checkRunNameWrites(mock),
				),
			},
		},
	})
	mock.mu.Lock()
	defer mock.mu.Unlock()
	if len(mock.runNameRequests) == 0 || mock.runNameRequests[0].method != http.MethodGet {
		t.Fatal("expected a GET for the named claim")
	}
}

func TestAccRunNameDataSourceMissing(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	acc.UnitTest(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acc.TestStep{{
			Config:      testAccProviderConfig(mock.url()) + runNameDataSourceConfig,
			ExpectError: regexp.MustCompile("(?s)failed to read run name.*404"),
		}},
	})
}
