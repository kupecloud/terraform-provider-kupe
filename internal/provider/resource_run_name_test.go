package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"testing"
	"time"

	acc "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

const runNameAddr = "kupe_run_name.test"

func runNameConfig(name, cluster string) string {
	return fmt.Sprintf(`
resource "kupe_run_name" "test" {
  name    = %q
  cluster = %q
}
`, name, cluster)
}

func runNameTestConfig(host, cluster string) string {
	return testAccProviderConfig(host) + runNameConfig("shop", cluster)
}

func shortenRunNameRetries(t *testing.T) {
	t.Helper()
	shrinkPollInterval(t)
	previous := runNameRetryTimeout
	runNameRetryTimeout = 500 * time.Millisecond
	t.Cleanup(func() { runNameRetryTimeout = previous })
}

func checkRunNameWrites(mock *mockKupeAPI, want ...string) acc.TestCheckFunc {
	return func(_ *terraform.State) error {
		writes := mock.runNameWrites()
		methods := make([]string, 0, len(writes))
		for _, request := range writes {
			methods = append(methods, request.method)
		}
		if !slices.Equal(methods, want) {
			return fmt.Errorf("run-name write sequence = %v, want %v", methods, want)
		}
		return nil
	}
}

func TestAccRunNameLifecycle(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	acc.UnitTest(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acc.TestStep{
			{
				Config: runNameTestConfig(mock.url(), "europe"),
				Check: acc.ComposeAggregateTestCheckFunc(
					acc.TestCheckResourceAttr(runNameAddr, "name", "shop"),
					acc.TestCheckResourceAttr(runNameAddr, "cluster", "europe"),
					acc.TestCheckResourceAttr(runNameAddr, "hostname", "shop.kupe.run"),
					acc.TestCheckResourceAttr(runNameAddr, "phase", "Bound"),
					acc.TestCheckResourceAttr(runNameAddr, "created_at", mockRunNameCreated),
					acc.TestCheckResourceAttr(runNameAddr, "used_by.#", "0"),
					checkRunNameWrites(mock, http.MethodPost),
				),
			},
			{
				Config: runNameTestConfig(mock.url(), "west"),
				PreConfig: func() {
					mock.setState(func(m *mockKupeAPI) {
						m.runNamePatchResult = &client.RunName{
							Phase: "InUse", UsedBy: []client.RunNameUse{{Kind: "HTTPRoute", Namespace: "web", Name: "shop"}},
						}
					})
				},
				Check: acc.ComposeAggregateTestCheckFunc(
					acc.TestCheckResourceAttr(runNameAddr, "cluster", "west"),
					acc.TestCheckResourceAttr(runNameAddr, "phase", "InUse"),
					acc.TestCheckResourceAttr(runNameAddr, "used_by.#", "1"),
					acc.TestCheckResourceAttr(runNameAddr, "used_by.0.kind", "HTTPRoute"),
					acc.TestCheckResourceAttr(runNameAddr, "used_by.0.namespace", "web"),
					acc.TestCheckResourceAttr(runNameAddr, "used_by.0.name", "shop"),
					checkRunNameWrites(mock, http.MethodPost, http.MethodPatch),
				),
			},
			{
				ResourceName:                         runNameAddr,
				ImportState:                          true,
				ImportStateVerify:                    true,
				ImportStateId:                        "shop",
				ImportStateVerifyIdentifierAttribute: "name",
			},
			{
				Config: testAccProviderConfig(mock.url()) + runNameConfig("new-shop", "west"),
				Check: acc.ComposeAggregateTestCheckFunc(
					acc.TestCheckResourceAttr(runNameAddr, "hostname", "new-shop.kupe.run"),
					checkRunNameWrites(mock, http.MethodPost, http.MethodPatch, http.MethodDelete, http.MethodPost),
				),
			},
		},
	})
	writes := mock.runNameWrites()
	if len(writes) < 2 || writes[1].ifMatch != "" || !reflect.DeepEqual(writes[1].body, map[string]any{"cluster": "west"}) {
		t.Fatalf("expected a single-value PATCH without If-Match, got %#v", writes)
	}
}

func TestAccRunNameClaimTaken(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	mock.runNameClaimErrors = []mockRefusal{{http.StatusConflict, "run_name_taken", "Choose a different name."}}
	acc.UnitTest(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acc.TestStep{{
			Config:      runNameTestConfig(mock.url(), "europe"),
			ExpectError: regexp.MustCompile(`(?s)Choose a different name\..*run_name_taken`),
		}},
	})
	if err := checkRunNameWrites(mock, http.MethodPost)(nil); err != nil {
		t.Fatal(err)
	}
}

func TestAccRunNameClaimRetry(t *testing.T) {
	shortenRunNameRetries(t)
	mock := newMockKupeAPI()
	defer mock.close()
	mock.runNameClaimErrors = []mockRefusal{
		{http.StatusTooManyRequests, "", "Slow down."},
		{http.StatusServiceUnavailable, "run_name_busy", "Retry the claim."},
	}
	acc.UnitTest(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acc.TestStep{{
			Config: runNameTestConfig(mock.url(), "europe"),
			Check: acc.ComposeAggregateTestCheckFunc(
				acc.TestCheckResourceAttr(runNameAddr, "hostname", "shop.kupe.run"),
				checkRunNameWrites(mock, http.MethodPost, http.MethodPost, http.MethodPost),
			),
		}},
	})
}

func TestAccRunNameAdoptExisting(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	mock.runNames["shop"] = &client.RunName{
		Name: "shop", Cluster: "europe", Hostname: "shop.kupe.run", Phase: "Bound", CreatedAt: mockRunNameCreated,
	}
	acc.UnitTest(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acc.TestStep{{
			Config: runNameTestConfig(mock.url(), "europe"),
			Check:  acc.TestCheckResourceAttr(runNameAddr, "hostname", "shop.kupe.run"),
		}},
	})
	mock.mu.Lock()
	defer mock.mu.Unlock()
	if mock.runNames["shop"].Phase != "Released" {
		t.Fatal("destroy should release an adopted name")
	}
}

func TestAccRunNameUpdateInUse(t *testing.T) {
	shortenRunNameRetries(t)
	mock := newMockKupeAPI()
	defer mock.close()
	config := runNameTestConfig(mock.url(), "europe")
	moved := runNameTestConfig(mock.url(), "west")
	var refusedWrites int
	acc.UnitTest(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acc.TestStep{
			{Config: config},
			{
				Config: moved,
				PreConfig: func() {
					mock.setState(func(m *mockKupeAPI) {
						m.runNameUseOnWrites, m.runNameUseRemaining = http.MethodPatch, -1
					})
				},
				ExpectError: regexp.MustCompile("(?s)" + wrappedText(mockRunNameInUse) + ".*" +
					wrappedText("Remove shop.kupe.run from: HTTPRoute web/shop, apply, then change cluster.")),
			},
			{
				Config: config,
				PreConfig: func() {
					writes := mock.runNameWrites()
					if len(writes) < 3 {
						t.Errorf("expected repeated PATCH refusals, got %v", writes)
					}
					refusedWrites = len(writes)
					mock.setState(func(m *mockKupeAPI) { m.runNameUseRemaining = 1 })
				},
				Check: func(state *terraform.State) error {
					if len(mock.runNameWrites()) != refusedWrites {
						return fmt.Errorf("refused update should keep the original state without a write")
					}
					return acc.TestCheckResourceAttr(runNameAddr, "cluster", "europe")(state)
				},
			},
			{
				Config: moved,
				Check: func(state *terraform.State) error {
					writes := mock.runNameWrites()
					if len(writes) != refusedWrites+2 || writes[refusedWrites].method != http.MethodPatch || writes[refusedWrites+1].method != http.MethodPatch {
						return fmt.Errorf("expected a refused PATCH followed by one successful PATCH, got %v", writes)
					}
					return acc.TestCheckResourceAttr(runNameAddr, "cluster", "west")(state)
				},
			},
		},
	})
}

func TestAccRunNameDestroyRetries(t *testing.T) {
	shortenRunNameRetries(t)
	mock := newMockKupeAPI()
	defer mock.close()
	mock.runNameUseOnWrites, mock.runNameUseRemaining = http.MethodDelete, 1
	acc.UnitTest(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps:                    []acc.TestStep{{Config: runNameTestConfig(mock.url(), "europe")}},
		CheckDestroy:             checkRunNameWrites(mock, http.MethodPost, http.MethodDelete, http.MethodDelete),
	})
}

func TestAccRunNameDestroyAlreadyMissing(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	mock.runNameMissingOnDelete = true
	acc.UnitTest(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps:                    []acc.TestStep{{Config: runNameTestConfig(mock.url(), "europe")}},
		CheckDestroy:             checkRunNameWrites(mock, http.MethodPost, http.MethodDelete),
	})
}

func TestAccRunNameDestroyRefusedKeepsState(t *testing.T) {
	shortenRunNameRetries(t)
	mock := newMockKupeAPI()
	defer mock.close()
	config := runNameTestConfig(mock.url(), "europe")
	var refusedWrites int
	acc.UnitTest(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acc.TestStep{
			{Config: config},
			{
				Config: config, Destroy: true,
				PreConfig: func() {
					mock.setState(func(m *mockKupeAPI) {
						m.runNameUseOnWrites, m.runNameUseRemaining = http.MethodDelete, -1
					})
				},
				ExpectError: regexp.MustCompile("(?s)" + wrappedText(mockRunNameInUse) + ".*" +
					wrappedText("Remove shop.kupe.run from: HTTPRoute web/shop, apply, then destroy the run name.")),
			},
			{
				Config: config,
				PreConfig: func() {
					refusedWrites = len(mock.runNameWrites())
					if refusedWrites < 3 {
						t.Errorf("expected repeated release refusals, got %d writes", refusedWrites)
					}
					mock.setState(func(m *mockKupeAPI) { m.runNameUseRemaining = 0 })
				},
				Check: func(state *terraform.State) error {
					if len(mock.runNameWrites()) != refusedWrites {
						return fmt.Errorf("refused destroy should keep the claim without a new POST")
					}
					return acc.TestCheckResourceAttr(runNameAddr, "name", "shop")(state)
				},
			},
		},
	})
}

func TestAccRunNameRefreshDropsMissingAndReleasedClaims(t *testing.T) {
	for _, phase := range []string{"missing", "Released"} {
		t.Run(phase, func(t *testing.T) {
			mock := newMockKupeAPI()
			defer mock.close()
			config := runNameTestConfig(mock.url(), "europe")
			acc.UnitTest(t, acc.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
				Steps: []acc.TestStep{
					{Config: config},
					{
						Config: config,
						PreConfig: func() {
							mock.setState(func(m *mockKupeAPI) {
								if phase == "missing" {
									delete(m.runNames, "shop")
								} else {
									m.runNames["shop"].Phase = phase
								}
							})
						},
						Check: checkRunNameWrites(mock, http.MethodPost, http.MethodPost),
					},
				},
			})
		})
	}
}

func TestAccRunNameEnvironmentDestroyOrder(t *testing.T) {
	shortenRunNameRetries(t)
	mock := newMockKupeAPI()
	defer mock.close()
	config := testAccAppEnvironmentConfig(mock.url(), "a", "domains = [kupe_run_name.test.hostname]") +
		runNameConfig("shop", "europe")
	acc.UnitTest(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acc.TestStep{{
			Config: config,
			Check:  acc.TestCheckTypeSetElemAttr(appEnvironmentAddr, "domains.*", "shop.kupe.run"),
		}},
		CheckDestroy: func(state *terraform.State) error {
			if err := checkRunNameWrites(mock, http.MethodPost, http.MethodDelete)(state); err != nil {
				return err
			}
			if appEnvironmentRequestCount(mock, http.MethodDelete, "/environments/production") != 1 {
				return fmt.Errorf("expected one environment DELETE")
			}
			return nil
		},
	})
}

func TestRunNameClaimRetryAfter(t *testing.T) {
	shrinkPollInterval(t)
	previous := runNameRetryTimeout
	runNameRetryTimeout = 60 * time.Millisecond
	t.Cleanup(func() { runNameRetryTimeout = previous })
	busy := &client.APIError{StatusCode: http.StatusServiceUnavailable, Code: client.CodeRunNameBusy, RetryAfter: "10"}
	calls := 0
	err := retryRunNameOperation(t.Context(), func(context.Context) error {
		calls++
		return busy
	}, retryRunNameClaim)
	if calls != 1 || !errors.Is(err, busy) {
		t.Fatalf("claim made %d calls and returned %v, want one attempt and the API refusal", calls, err)
	}
}
