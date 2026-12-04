package provider

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	framework "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	acc "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

func withTags(config, kind, expression string) string {
	if expression == "" {
		return config
	}
	marker := `resource "kupe_` + kind + `" "test" {`
	return strings.Replace(config, marker, marker+"\n tags = "+expression+"\n", 1)
}

func tagTestConfig(mock *mockKupeAPI, kind, tags string) string {
	var config string
	switch kind {
	case "cluster":
		config = testAccClusterConfigNoDisplayName(mock.url(), "tagged")
	case "secret":
		config = secretConfig(mock.url(), secretTargetConfig(""), "")
	case "database":
		config = testAccDatabaseConfig(mock.url(), testDatabase{protection: boolPtr(false)})
	case "registry":
		config = testAccRegistryConfig(mock.url(), testRegistry{protection: boolPtr(false)})
	case "database_binding":
		config = testAccDatabaseBindingConfig(mock.url(), "prod", ns("api"), "readwrite", "")
	case "registry_binding":
		config = testAccRegistryBindingConfig(mock.url(), "prod", ns("api"), "")
	case "app":
		config = testAccAppConfig(mock.url(), false)
	case "app_environment":
		config = testAccAppEnvironmentConfig(mock.url(), "a", "")
	default:
		panic("unknown tag test kind")
	}
	return withTags(config, kind, tags)
}

func expectTagPlan(addr string, tags map[string]string) acc.ConfigPlanChecks {
	values := make(map[string]knownvalue.Check, len(tags))
	for key, value := range tags {
		values[key] = knownvalue.StringExact(value)
	}
	return acc.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
		plancheck.ExpectKnownValue(addr, tfjsonpath.New("tags"), knownvalue.MapExact(values)),
	}}
}

func checkTagPatch(mock *mockKupeAPI, count int, tags map[string]any) acc.TestCheckFunc {
	return func(*terraform.State) error {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		if len(mock.tagRequests) != count {
			return fmt.Errorf("tag patches = %d, want %d", len(mock.tagRequests), count)
		}
		request := mock.tagRequests[count-1]
		if request.ifMatch == "" || !reflect.DeepEqual(request.body, map[string]any{"tags": tags}) {
			return fmt.Errorf("tags-only PATCH = %#v, If-Match = %q", request.body, request.ifMatch)
		}
		return nil
	}
}

func TestAccTagsRoundTrip(t *testing.T) {
	for _, kind := range []string{"cluster", "secret", "database", "registry", "database_binding", "registry_binding", "app", "app_environment"} {
		t.Run(kind, func(t *testing.T) {
			mock := newMockKupeAPI()
			defer mock.close()
			// A cluster connection needs an existing registry.
			if kind == "registry_binding" {
				mock.registries["registry"] = map[string]any{"name": "registry", "resourceVersion": "1", "generation": 1}
			}
			addr := "kupe_" + kind + ".test"
			acc.UnitTest(t, acc.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []acc.TestStep{
				{Config: tagTestConfig(mock, kind, `{Team="one",empty=""}`), Check: acc.ComposeAggregateTestCheckFunc(acc.TestCheckResourceAttr(addr, "tags.Team", "one"), acc.TestCheckResourceAttr(addr, "tags.empty", ""))},
				{Config: tagTestConfig(mock, kind, `{Team="two",empty=""}`), ConfigPlanChecks: expectTagPlan(addr, map[string]string{"Team": "two", "empty": ""}), Check: acc.ComposeAggregateTestCheckFunc(acc.TestCheckResourceAttr(addr, "tags.Team", "two"), checkTagPatch(mock, 1, map[string]any{"Team": "two", "empty": ""}))},
				{Config: tagTestConfig(mock, kind, ""), ConfigPlanChecks: expectTagPlan(addr, map[string]string{}), Check: acc.ComposeAggregateTestCheckFunc(acc.TestCheckResourceAttr(addr, "tags.%", "0"), checkTagPatch(mock, 2, map[string]any{}))},
			}})
		})
	}
}

func TestAccTagsDriftImportAndDefaults(t *testing.T) {
	for _, kind := range []string{"cluster", "secret"} {
		t.Run(kind, func(t *testing.T) {
			var writes atomic.Int64
			mock := newMockKupeAPI(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet {
						writes.Add(1)
					}
					next.ServeHTTP(w, r)
				})
			})
			defer mock.close()
			addr := "kupe_" + kind + ".test"
			id := "tagged"
			if kind == "secret" {
				id = "db-password"
			}
			var beforeImport int64
			// Persisted import does not re-initialise the working directory.
			// Keep the factory's provider address explicit even after forgetting
			// the last resource, when state can no longer supply that address.
			providerHost := os.Getenv(acc.EnvTfAccProviderHost)
			if providerHost == "" {
				providerHost = "registry.terraform.io"
			}
			providerNamespace := os.Getenv(acc.EnvTfAccProviderNamespace)
			if providerNamespace == "" {
				providerNamespace = "hashicorp"
			}
			requiredProvider := fmt.Sprintf(`
terraform {
  required_providers {
    kupe = {
      source = %q
    }
  }
}
`, providerHost+"/"+providerNamespace+"/kupe")
			config := requiredProvider + tagTestConfig(mock, kind, `{Team="one"}`)
			acc.UnitTest(t, acc.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []acc.TestStep{
				{Config: requiredProvider + tagTestConfig(mock, kind, ""), Check: acc.TestCheckResourceAttr(addr, "tags.%", "0")},
				{Config: config, Check: acc.TestCheckResourceAttr(addr, "tags.Team", "one")},
				// A persisted CLI import uses this workspace's state. Forget the
				// address without deleting the remote object before importing it.
				{PreConfig: func() { beforeImport = writes.Load() }, Config: requiredProvider + testAccProviderConfig(mock.url()) + fmt.Sprintf(`
removed {
  from = %s
  lifecycle {
    destroy = false
  }
}
`, addr)},
				{Config: config, ResourceName: addr, ImportState: true, ImportStateId: id, ImportStatePersist: true,
					ImportStateCheck: func(states []*terraform.InstanceState) error {
						if len(states) != 1 {
							return fmt.Errorf("imported %d resources, want one", len(states))
						}
						attrs := states[0].Attributes
						if attrs["name"] != id || attrs["tags.%"] != "1" || attrs["tags.Team"] != "one" {
							return fmt.Errorf("import did not preserve the resource name and exact tag map")
						}
						return nil
					}},
				{PreConfig: func() {
					if got := writes.Load(); got != beforeImport {
						t.Fatalf("import wrote: %d -> %d", beforeImport, got)
					}
				}, Config: config, PlanOnly: true},
				{PreConfig: func() {
					mock.setState(func(m *mockKupeAPI) {
						store := m.clusters
						if kind == "secret" {
							store = m.secrets
						}
						store[id]["tags"] = map[string]any{"Team": "one", "remote": "added"}
						store[id]["resourceVersion"] = m.nextRV()
					})
				}, Config: config, ConfigPlanChecks: expectTagPlan(addr, map[string]string{"Team": "one"}), Check: acc.ComposeAggregateTestCheckFunc(acc.TestCheckResourceAttr(addr, "tags.%", "1"), checkTagPatch(mock, 2, map[string]any{"Team": "one"}))},
			}})
		})
	}
}

func TestAccTagsConcurrentChange(t *testing.T) {
	for _, kind := range []string{"cluster", "secret"} {
		t.Run(kind, func(t *testing.T) {
			mock := newMockKupeAPI()
			defer mock.close()
			hook := func(obj map[string]any) { obj["tags"] = map[string]any{"remote": "changed"} }
			acc.UnitTest(t, acc.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []acc.TestStep{
				{Config: tagTestConfig(mock, kind, `{Team="one"}`)},
				{PreConfig: func() {
					mock.setState(func(m *mockKupeAPI) {
						if kind == "cluster" {
							m.clusterBeforePatch = []func(map[string]any){hook}
						} else {
							m.secretBeforePatch = []func(map[string]any){hook}
						}
					})
				}, Config: tagTestConfig(mock, kind, `{Team="two"}`), ExpectError: regexp.MustCompile(`(?s)changed outside this apply.*` + wrappedText("tags now differs"))},
			}})
		})
	}
}

func TestAccTagsValidation(t *testing.T) {
	for _, kind := range []string{"cluster", "secret"} {
		for _, tt := range []struct{ name, expression, want string }{
			{"too many", `{for i in range(51): "key${i}" => "v"}`, "at most 50"},
			{"long key", fmt.Sprintf(`{%q="v"}`, strings.Repeat("a", 129)), "between 1 and 128"},
			{"UTF-8 byte key", fmt.Sprintf(`{%q="v"}`, strings.Repeat("é", 64)+"a"), "between 1 and 128"},
			{"long value", fmt.Sprintf(`{key=%q}`, strings.Repeat("é", 129)), "at most 256"},
			{"null value", `{key=null}`, "Null Map Value"},
		} {
			t.Run(kind+"/"+tt.name, func(t *testing.T) {
				mock := newMockKupeAPI()
				defer mock.close()
				acc.UnitTest(t, acc.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []acc.TestStep{{Config: tagTestConfig(mock, kind, tt.expression), ExpectError: regexp.MustCompile(wrappedText(tt.want))}}})
			})
		}
	}
}

// Direct calls count only Update's reads, without the CLI's refresh GETs.
func TestTagsOnlyUpdateDoesNotPoll(t *testing.T) {
	for _, kind := range []string{"cluster", "secret", "app_environment"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			mock := newMockKupeAPI()
			defer mock.close()
			c := client.New(mock.url(), "acme", "kupe_test_key")
			var r framework.Resource
			attrs := map[string]tftypes.Value{}
			wantGets := 0
			switch kind {
			case "cluster":
				if _, _, err := c.CreateCluster(ctx, client.CreateClusterRequest{Name: "tagged", Type: "shared"}); err != nil {
					t.Fatal(err)
				}
				r = NewClusterResource()
				attrs["name"] = tftypes.NewValue(tftypes.String, "tagged")
			case "secret":
				if _, _, err := c.CreateSecret(ctx, client.CreateSecretRequest{Name: "tagged", SecretPath: "app/config", Sync: []client.SyncTarget{{Cluster: "prod", Namespace: "api"}}}); err != nil {
					t.Fatal(err)
				}
				r = NewSecretResource()
				attrs["name"] = tftypes.NewValue(tftypes.String, "tagged")
			case "app_environment":
				if _, _, err := c.CreateApp(ctx, client.CreateAppRequest{Name: "shop"}); err != nil {
					t.Fatal(err)
				}
				if _, _, err := c.CreateAppEnvironment(ctx, "shop", client.CreateAppEnvironmentRequest{Environment: "production", Cluster: "prod", Runtime: &client.AppRuntime{Image: "example.com/app@sha256:" + strings.Repeat("a", 64), Port: 8080, Replicas: 1}, Secrets: []client.AppSecret{}, Domains: []string{}}); err != nil {
					t.Fatal(err)
				}
				r = NewAppEnvironmentResource()
				attrs["name"] = tftypes.NewValue(tftypes.String, "production")
				attrs["app"] = tftypes.NewValue(tftypes.String, "shop")
				wantGets = 2 // Baseline and UID check; no readiness observation.
			}
			var configured framework.ConfigureResponse
			r.(framework.ResourceWithConfigure).Configure(ctx, framework.ConfigureRequest{ProviderData: c}, &configured)
			if configured.Diagnostics.HasError() {
				t.Fatal(configured.Diagnostics)
			}
			s := testResourceSchema(t, r)
			prior := tfsdk.State{Schema: s.Schema, Raw: testPlanValue(t, s, attrs)}
			read := framework.ReadResponse{State: prior}
			r.Read(ctx, framework.ReadRequest{State: prior}, &read)
			if read.Diagnostics.HasError() {
				t.Fatal(read.Diagnostics)
			}
			plan := tfsdk.Plan{Schema: s.Schema, Raw: read.State.Raw.Copy()}
			if d := plan.SetAttribute(ctx, path.Root("tags"), tagsFromAPI(map[string]string{"Team": "two"})); d.HasError() {
				t.Fatal(d)
			}
			mock.setState(func(m *mockKupeAPI) { m.clusterGets = 0; m.secretGets = 0; m.appEnvironmentRequests = nil })
			updated := framework.UpdateResponse{State: read.State}
			r.Update(ctx, framework.UpdateRequest{Plan: plan, State: read.State}, &updated)
			if updated.Diagnostics.HasError() {
				t.Fatal(updated.Diagnostics)
			}
			mock.mu.Lock()
			defer mock.mu.Unlock()
			gets := mock.clusterGets + mock.secretGets
			for _, req := range mock.appEnvironmentRequests {
				if req.method == http.MethodGet {
					gets++
				}
			}
			if gets != wantGets {
				t.Fatalf("Update GETs = %d, want %d (no readiness polling)", gets, wantGets)
			}
			var got types.Map
			if d := updated.State.GetAttribute(ctx, path.Root("tags"), &got); d.HasError() {
				t.Fatal(d)
			}
			if !got.Equal(tagsFromAPI(map[string]string{"Team": "two"})) {
				t.Fatalf("accepted tags missing: %v", got)
			}
		})
	}
}

func TestAccTagsDataSources(t *testing.T) {
	for _, kind := range []string{"cluster", "database", "registry"} {
		t.Run(kind, func(t *testing.T) {
			mock := newMockKupeAPI()
			defer mock.close()
			data := fmt.Sprintf("\ndata \"kupe_%s\" \"tags\" { name = kupe_%s.test.name }\n", kind, kind)
			addr := "data.kupe_" + kind + ".tags"
			acc.UnitTest(t, acc.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []acc.TestStep{
				{Config: tagTestConfig(mock, kind, `{Team="one",empty=""}`) + data, Check: acc.ComposeAggregateTestCheckFunc(acc.TestCheckResourceAttr(addr, "tags.Team", "one"), acc.TestCheckResourceAttr(addr, "tags.empty", ""))},
				{Config: tagTestConfig(mock, kind, "") + data, Check: acc.TestCheckResourceAttr(addr, "tags.%", "0")},
			}})
		})
	}
}
