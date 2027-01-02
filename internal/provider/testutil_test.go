package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

// mockKupeAPI is a stateful mock API server for acceptance tests.
// It stores resources in memory and supports CRUD operations.
type mockKupeAPI struct {
	server      *httptest.Server
	mu          sync.Mutex
	clusters    map[string]map[string]any
	secrets     map[string]map[string]any
	members     []map[string]any
	apiKeys     map[string]map[string]any
	tenant      map[string]any
	plans       map[string]map[string]any
	rvCounter   int
	tagRequests []mockRequest
	// Alertmanager state. Receivers keyed by name; routes is the ordered
	// child route list; global is a single map. The mock does not run the
	// kupe-api validator — tests that need validation should run against
	// the real API. The ETag is a simple counter shared by every section.
	amReceivers map[string]map[string]any
	amRoutes    []map[string]any
	amGlobal    map[string]any
	amETag      string
	// clusterStatuses, clusterStatusesOnPatch, clusterBeforePatch and
	// clusterDeleteConflicts do for clusters what the database fields of
	// the same names do for databases; clusterGets counts cluster GETs.
	clusterStatuses        []map[string]any
	clusterStatusesOnPatch []map[string]any
	clusterBeforePatch     []func(c map[string]any)
	clusterDeleteConflicts int
	clusterGets            int
	// Managed databases keyed by name; bindings keyed by "{database}/{name}".
	databases                       map[string]map[string]any
	databaseBindings                map[string]map[string]any
	databaseBindingRotationStatuses []map[string]any
	databaseBindingRotateRefusal    *mockRefusal
	// databasesDisabled makes the database routes answer like a platform
	// with managed databases turned off: reads, deletes, a database PATCH
	// that only changes deletionProtection and a binding PATCH that only
	// removes namespaces work, everything else is refused.
	databasesDisabled bool
	// creationPaused refuses cluster and database creation like kupe-api
	// does while creation is paused.
	creationPaused bool
	// backupsUnavailable answers like a platform that does not offer
	// backups: a database create or PATCH that sets backup is refused, and a
	// database created meanwhile has no backup settings.
	backupsUnavailable bool
	// majorUpgrades answers like a platform that offers major upgrades: a
	// database version raise one major up is accepted and plays the upgrade
	// out in databaseStatuses (mockUpgradeStatuses). Off, a raise is refused
	// with major_upgrade_unavailable. A cancel (back to the running major)
	// is accepted either way.
	majorUpgrades bool
	// upgradeOutcome is how an accepted upgrade ends: "" succeeds,
	// mockUpgradeRolledBack and mockUpgradeFailed end held on the old major,
	// mockUpgradeWaiting never starts and mockUpgradeBackup never finishes
	// its pre-upgrade backup.
	upgradeOutcome string
	// upgradeCommit, keyed by database, is the running version a database
	// takes once its scripted statuses have played out.
	upgradeCommit map[string]string
	// upgradeScript is the statuses an accepted upgrade plays out, held
	// until its PATCH is stored.
	upgradeScript []map[string]any
	// databaseRestoreNotReady makes a restore from a database answer with
	// the operator's refusal: no usable backup (latest) or no restore window
	// (point in time).
	databaseRestoreNotReady bool
	// databaseRequests records each database POST and PATCH body the routes
	// decoded.
	databaseRequests []mockRequest
	// databaseConnections names, per database, the App environments the
	// deletion_protected refusal lists, worded as kupe-api words it.
	databaseConnections map[string][]string
	// databaseDeleteConflicts is how many upcoming database DELETEs are
	// refused with a plain 409, like a concurrent change does.
	databaseDeleteConflicts int
	// databaseStatuses, when set, are the statuses the next database GETs
	// report in turn, the last one repeating; each is laid over a converged
	// status (Running, observedGeneration caught up, Ready True).
	// databaseGets counts database GETs.
	databaseStatuses []map[string]any
	databaseGets     int
	// databaseRefusals, keyed by method (POST, PATCH), refuse the next
	// database request of that method like kupe-api does, then clear.
	databaseRefusals map[string]mockRefusal
	// databaseStatusesOnPatch, when set, become databaseStatuses once a
	// PATCH succeeds, so the statuses play out after the update.
	databaseStatusesOnPatch []map[string]any
	// poolerUnavailable makes create and PATCH refuse turning the pooler on
	// (or changing it while on) with DATABASE_POOLER_UNAVAILABLE.
	poolerUnavailable bool
	// poolerNotReady leaves the PoolerReady condition False while the
	// pooler is on, until a test clears it.
	poolerNotReady bool
	// databaseBeforePatch is applied, one per PATCH, to the database just
	// before the next PATCHes check If-Match: a write landing between the
	// provider's read and its update.
	databaseBeforePatch []func(db map[string]any)
	// databaseBindingStatus, when set, is the status every binding GET
	// reports instead of the one built from its namespaces, like the
	// platform does for a binding that waits. databaseBindingGets counts
	// binding GETs.
	databaseBindingStatus map[string]any
	databaseBindingGets   int
	// databaseBindingNamespaceStatus, keyed by namespace, is laid over that
	// namespace's Ready status entry, e.g. a Failed phase with a conflict
	// message; the binding's phase, message and Conflict condition follow
	// from its entries the way the platform summarises them.
	databaseBindingNamespaceStatus map[string]map[string]any
	// databaseBindingLagOnPatch is how many binding GETs after a PATCH still
	// report the status of the namespaces delivered before it, like the
	// platform does until it reconciles the new list.
	databaseBindingLagOnPatch int
	// databaseBindingBeforePatch is applied, one per PATCH, to the binding
	// just before the PATCH checks If-Match: a write landing between the
	// provider's read and its update.
	databaseBindingBeforePatch []func(b map[string]any)
	// databaseBindingRequests records each binding POST and PATCH body.
	databaseBindingRequests []mockRequest
	// The registry, its cluster connections and access tokens
	// (testutil_registry_test.go).
	mockRegistryState
	// Cluster access tokens (testutil_cluster_access_token_test.go).
	mockClusterAccessTokenState
	mockSecretState
	mockAppState
	mockJobState
	mockRunNameState
	// Manual backups and restores (testutil_backup_test.go).
	mockBackupState
}

// mockRequest is a request the mock received: its method, If-Match and body.
type mockRequest struct {
	method, ifMatch string
	body            map[string]any
}

func newMockKupeAPI(decorators ...func(http.Handler) http.Handler) *mockKupeAPI {
	m := &mockKupeAPI{
		clusters:    make(map[string]map[string]any),
		secrets:     make(map[string]map[string]any),
		members:     []map[string]any{},
		apiKeys:     make(map[string]map[string]any),
		plans:       make(map[string]map[string]any),
		amReceivers: make(map[string]map[string]any),
		amRoutes:    []map[string]any{},
		amGlobal:    map[string]any{},
		amETag:      `"1"`,
		rvCounter:   1,

		mockRegistryState:           newMockRegistryState(),
		mockClusterAccessTokenState: newMockClusterAccessTokenState(),
		mockAppState:                newMockAppState(),
		mockJobState:                mockJobState{jobs: make(map[string]map[string]any)},
		mockRunNameState:            mockRunNameState{runNames: make(map[string]*client.RunName)},
		mockBackupState:             newMockBackupState(),
		databases:                   make(map[string]map[string]any),
		databaseBindings:            make(map[string]map[string]any),
		tenant: map[string]any{
			"name": "acme", "displayName": "Acme Corp",
			"contactEmail": "admin@acme.com", "plan": "starter",
			// kupe-api's tenant response: overage with its spend cap (an
			// amount the provider must not surface), and the deprecated
			// enforce flags it still sends for one release (CREDIT-15).
			"overage": map[string]any{
				"spendCap": "50.00", "clusters": false, "databases": false,
				"registry": false, "logs": false, "metrics": false, "choiceMadeAt": "2026-11-19T09:30:00Z",
			},
			"enforceMetricsLimit": true, "enforceLogLimit": true,
			"resourceVersion": "1", "createdAt": "2024-01-01T00:00:00Z",
		},
	}

	m.plans["starter"] = map[string]any{
		"name": "starter", "displayName": "Starter",
		"platformFee": "29.00", "maxClusters": float64(3),
	}

	var handler http.Handler = http.HandlerFunc(m.handler)
	for _, decorate := range decorators {
		handler = decorate(handler)
	}
	m.server = httptest.NewServer(handler)
	return m
}

func (m *mockKupeAPI) close()      { m.server.Close() }
func (m *mockKupeAPI) url() string { return m.server.URL }

// mutateReceiver edits a stored receiver under the mock's lock, simulating
// an out-of-band change (Console UI, another API client). Bumps the shared
// alertmanager ETag like any real write would.
func (m *mockKupeAPI) mutateReceiver(name string, f func(map[string]any)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.amReceivers[name]; ok {
		f(r)
		m.amETag = `"` + m.nextRV() + `"`
	}
}

// seedReceiver / seedRoutes / seedGlobal pre-populate alertmanager state to
// simulate config authored out-of-band (Console UI, another workspace)
// before a terraform Create runs. Used by the MEDIUM-3 "Create must not
// clobber a pre-existing config" tests. Each bumps the shared ETag like a
// real write would.
func (m *mockKupeAPI) seedReceiver(name string, body map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	body["name"] = name
	m.amReceivers[name] = body
	m.amETag = `"` + m.nextRV() + `"`
}

func (m *mockKupeAPI) seedRoutes(routes []map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.amRoutes = routes
	m.amETag = `"` + m.nextRV() + `"`
}

func (m *mockKupeAPI) seedGlobal(g map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.amGlobal = g
	m.amETag = `"` + m.nextRV() + `"`
}

func (m *mockKupeAPI) nextRV() string {
	m.rvCounter++
	return fmt.Sprintf("%d", m.rvCounter)
}

func mustEncodeJSON(w http.ResponseWriter, v any) {
	if err := json.NewEncoder(w).Encode(v); err != nil {
		panic(err)
	}
}

func mustDecodeJSON(r *http.Request, v any) {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		panic(err)
	}
}

func (m *mockKupeAPI) handler(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")

	// Tags require a conditional whole-map write on every taggable route.
	if r.Method == http.MethodPatch {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			panic(err)
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		var body map[string]any
		if json.Unmarshal(data, &body) == nil {
			if _, tagged := body["tags"]; tagged {
				if r.Header.Get("If-Match") == "" {
					mockError(w, http.StatusPreconditionRequired, "", "If-Match is required for tags")
					return
				}
				m.tagRequests = append(m.tagRequests, mockRequest{method: r.Method, ifMatch: r.Header.Get("If-Match"), body: body})
			}
		}
	}
	// Old fixture objects have no explicit tags.
	for _, store := range []map[string]map[string]any{m.clusters, m.databases, m.databaseBindings, m.secrets, m.registries, m.registryBindings, m.apps} {
		for _, obj := range store {
			if obj["tags"] == nil {
				obj["tags"] = map[string]any{}
			}
		}
	}
	for _, env := range m.appEnvironments {
		if env.Tags == nil {
			env.Tags = map[string]string{}
		}
	}
	// Route matching
	switch {
	case r.URL.Path == mockJobsPath || strings.HasPrefix(r.URL.Path, mockJobsPath+"/"):
		m.serveJobs(w, r)
	case r.URL.Path == mockRunNamesPath || strings.HasPrefix(r.URL.Path, mockRunNamesPath+"/"):
		m.serveRunNames(w, r)
	case r.URL.Path == mockAppImagePath:
		m.serveAppImage(w, r)
	case strings.HasPrefix(r.URL.Path, mockAppsPath):
		m.serveApps(w, r)
	case isMockClusterAccessTokenPath(r.URL.Path):
		m.serveClusterAccessTokens(w, r)

	// Plans
	case r.Method == "GET" && r.URL.Path == "/api/v1/plans":
		items := make([]any, 0)
		for _, p := range m.plans {
			items = append(items, p)
		}
		mustEncodeJSON(w, map[string]any{"items": items})

	case r.Method == "GET" && matchPath(r.URL.Path, "/api/v1/plans/"):
		name := lastSegment(r.URL.Path)
		if p, ok := m.plans[name]; ok {
			mustEncodeJSON(w, p)
		} else {
			w.WriteHeader(404)
			mustEncodeJSON(w, map[string]string{"error": "not found"})
		}

	// Tenant
	case r.Method == "GET" && r.URL.Path == "/api/v1/tenants/acme":
		w.Header().Set("ETag", `"`+m.tenant["resourceVersion"].(string)+`"`)
		mustEncodeJSON(w, m.tenant)

	// Clusters
	case r.Method == "GET" && r.URL.Path == "/api/v1/tenants/acme/clusters":
		items := make([]any, 0)
		for _, c := range m.clusters {
			items = append(items, c)
		}
		mustEncodeJSON(w, map[string]any{"items": items})

	case r.Method == "POST" && r.URL.Path == "/api/v1/tenants/acme/clusters" && m.creationPaused:
		mockError(w, http.StatusBadRequest, client.CodeCreationPaused,
			"Cluster creation is temporarily paused while we expand platform capacity. Please try again later.")

	case r.Method == "POST" && r.URL.Path == "/api/v1/tenants/acme/clusters":
		var body map[string]any
		mustDecodeJSON(r, &body)
		name := body["name"].(string)
		rv := m.nextRV()
		// Mirror kupe-api ≥ v1.5.2: displayName in the request is ignored and
		// the response echoes the cluster NAME. A provider that maps this back
		// into state would produce "inconsistent result after apply".
		cluster := map[string]any{"tags": mockTags(body),
			"name": name, "displayName": name,
			"type": body["type"], "version": strOrEmpty(body["version"]),
			"resources":        body["resources"],
			"highAvailability": body["highAvailability"] == true,
			"generation":       1,
			"status":           map[string]any{"phase": "Pending", "observedGeneration": 0},
			"resourceVersion":  rv, "createdAt": "2024-01-01T00:00:00Z",
		}
		m.clusters[name] = cluster
		w.Header().Set("ETag", `"`+rv+`"`)
		w.WriteHeader(201)
		mustEncodeJSON(w, cluster)

	case r.Method == "GET" && matchPath(r.URL.Path, "/api/v1/tenants/acme/clusters/"):
		name := lastSegment(r.URL.Path)
		if c, ok := m.clusters[name]; ok {
			// Simulate the operator bringing the cluster to Running with
			// its latest spec applied on first observation, so the
			// provider's Create/Update polling loop converges quickly in
			// tests. Real reconciliation is multi-stage (Pending →
			// Provisioning → Running); clusterStatuses scripts the stages
			// a test needs.
			m.clusterGets++
			status := map[string]any{"phase": "Running", "observedGeneration": c["generation"]}
			if len(m.clusterStatuses) > 0 {
				for k, v := range m.clusterStatuses[0] {
					status[k] = v
				}
				if len(m.clusterStatuses) > 1 {
					m.clusterStatuses = m.clusterStatuses[1:]
				}
			}
			c["status"] = status
			w.Header().Set("ETag", `"`+c["resourceVersion"].(string)+`"`)
			mustEncodeJSON(w, c)
		} else {
			w.WriteHeader(404)
			mustEncodeJSON(w, map[string]string{"error": "not found"})
		}

	case r.Method == "PATCH" && matchPath(r.URL.Path, "/api/v1/tenants/acme/clusters/"):
		name := lastSegment(r.URL.Path)
		c, ok := m.clusters[name]
		if !ok {
			w.WriteHeader(404)
			mustEncodeJSON(w, map[string]string{"error": "not found"})
			return
		}
		if len(m.clusterBeforePatch) > 0 {
			m.clusterBeforePatch[0](c)
			m.clusterBeforePatch = m.clusterBeforePatch[1:]
			c["resourceVersion"] = m.nextRV()
		}
		if ifMatch := r.Header.Get("If-Match"); ifMatch != "" && strings.Trim(ifMatch, `"`) != c["resourceVersion"] {
			mockError(w, http.StatusPreconditionFailed, "", "resource has been modified (ETag mismatch)")
			return
		}
		var body map[string]any
		mustDecodeJSON(r, &body)
		if v, ok := body["tags"]; ok {
			c["tags"] = v
		}
		if v, ok := body["version"]; ok {
			c["version"] = v
		}
		if v, ok := body["resources"]; ok {
			c["resources"] = v
		}
		if _, tagged := body["tags"]; !tagged || len(body) > 1 {
			c["generation"] = c["generation"].(int) + 1
		}
		rv := m.nextRV()
		c["resourceVersion"] = rv
		if m.clusterStatusesOnPatch != nil {
			m.clusterStatuses = m.clusterStatusesOnPatch
		}
		w.Header().Set("ETag", `"`+rv+`"`)
		mustEncodeJSON(w, c)

	case r.Method == "DELETE" && matchPath(r.URL.Path, "/api/v1/tenants/acme/clusters/"):
		name := lastSegment(r.URL.Path)
		if _, ok := m.clusters[name]; ok {
			if m.clusterDeleteConflicts > 0 {
				m.clusterDeleteConflicts--
				mockError(w, http.StatusConflict, "", "the cluster changed while it was being deleted, retry")
				return
			}
			delete(m.clusters, name)
			w.WriteHeader(204)
		} else {
			w.WriteHeader(404)
			mustEncodeJSON(w, map[string]string{"error": "not found"})
		}

	// Members
	case r.Method == "GET" && r.URL.Path == "/api/v1/tenants/acme/members":
		mustEncodeJSON(w, map[string]any{"items": m.members})

	case r.Method == "POST" && r.URL.Path == "/api/v1/tenants/acme/members":
		var body map[string]any
		mustDecodeJSON(r, &body)
		m.members = append(m.members, body)
		w.WriteHeader(201)
		mustEncodeJSON(w, body)

	case r.Method == "PATCH" && matchPath(r.URL.Path, "/api/v1/tenants/acme/members/"):
		email := lastSegment(r.URL.Path)
		var body map[string]any
		mustDecodeJSON(r, &body)
		for i, member := range m.members {
			if member["email"] == email {
				m.members[i]["role"] = body["role"]
				mustEncodeJSON(w, m.members[i])
				return
			}
		}
		w.WriteHeader(404)
		mustEncodeJSON(w, map[string]string{"error": "not found"})

	case r.Method == "DELETE" && matchPath(r.URL.Path, "/api/v1/tenants/acme/members/"):
		email := lastSegment(r.URL.Path)
		for i, member := range m.members {
			if member["email"] == email {
				m.members = append(m.members[:i], m.members[i+1:]...)
				w.WriteHeader(204)
				return
			}
		}
		w.WriteHeader(404)
		mustEncodeJSON(w, map[string]string{"error": "not found"})

	// API Keys
	case r.Method == "GET" && r.URL.Path == "/api/v1/tenants/acme/apikeys":
		items := make([]any, 0)
		for _, k := range m.apiKeys {
			items = append(items, k)
		}
		mustEncodeJSON(w, map[string]any{"items": items})

	case r.Method == "POST" && r.URL.Path == "/api/v1/tenants/acme/apikeys":
		var body map[string]any
		mustDecodeJSON(r, &body)
		id := fmt.Sprintf("ak-%d", m.rvCounter)
		key := map[string]any{
			"id": id, "displayName": body["displayName"],
			"role": body["role"], "createdBy": "test@acme.com",
			"key": "kupe_test_" + id, "createdAt": "2024-01-01T00:00:00Z",
		}
		if v, ok := body["expiresAt"]; ok {
			key["expiresAt"] = v
		}
		m.apiKeys[id] = key
		m.rvCounter++
		w.WriteHeader(201)
		mustEncodeJSON(w, key)

	case r.Method == "DELETE" && matchPath(r.URL.Path, "/api/v1/tenants/acme/apikeys/"):
		id := lastSegment(r.URL.Path)
		if _, ok := m.apiKeys[id]; ok {
			delete(m.apiKeys, id)
			w.WriteHeader(204)
		} else {
			w.WriteHeader(404)
			mustEncodeJSON(w, map[string]string{"error": "not found"})
		}

	// Secret routes and scripted delivery observations live together.
	case matchPath(r.URL.Path, "/api/v1/tenants/acme/vault/"):
		m.handleVault(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/refresh") && matchPath(r.URL.Path, "/api/v1/tenants/acme/secrets/"):
		m.handleSecretRefresh(w, r)
	case r.URL.Path == "/api/v1/tenants/acme/secrets" || matchPath(r.URL.Path, "/api/v1/tenants/acme/secrets/"):
		m.handleSecret(w, r)

	// Alertmanager — receivers. Both PUT echoes and GETs mask
	// credential-bearing values with "<secret>", mirroring kupe-api's
	// KA-1 masking (internal/alertmanager/mask.go); stored state stays
	// unmasked, exactly like the real server.
	case r.Method == "PUT" && matchPath(r.URL.Path, "/api/v1/tenants/acme/alertmanager/receivers/"):
		name := lastSegment(r.URL.Path)
		var body map[string]any
		mustDecodeJSON(r, &body)
		body["name"] = name
		m.amReceivers[name] = body
		m.amETag = `"` + m.nextRV() + `"`
		w.Header().Set("ETag", m.amETag)
		mustEncodeJSON(w, mockMaskSecrets(body))

	case r.Method == "GET" && matchPath(r.URL.Path, "/api/v1/tenants/acme/alertmanager/receivers/"):
		name := lastSegment(r.URL.Path)
		recv, ok := m.amReceivers[name]
		if !ok {
			w.WriteHeader(404)
			mustEncodeJSON(w, map[string]string{"error": "not found"})
			return
		}
		w.Header().Set("ETag", m.amETag)
		mustEncodeJSON(w, mockMaskSecrets(recv))

	case r.Method == "DELETE" && matchPath(r.URL.Path, "/api/v1/tenants/acme/alertmanager/receivers/"):
		name := lastSegment(r.URL.Path)
		if _, ok := m.amReceivers[name]; !ok {
			w.WriteHeader(404)
			mustEncodeJSON(w, map[string]string{"error": "not found"})
			return
		}
		delete(m.amReceivers, name)
		m.amETag = `"` + m.nextRV() + `"`
		w.WriteHeader(204)

	// Alertmanager — routes (whole list)
	case r.Method == "GET" && r.URL.Path == "/api/v1/tenants/acme/alertmanager/routes":
		w.Header().Set("ETag", m.amETag)
		mustEncodeJSON(w, map[string]any{"items": m.amRoutes})

	case r.Method == "PUT" && r.URL.Path == "/api/v1/tenants/acme/alertmanager/routes":
		var body struct {
			Items []map[string]any `json:"items"`
		}
		mustDecodeJSON(r, &body)
		// kupe-api decodes routes into typed omitempty structs and
		// re-marshals, so explicit zero-values (continue:false, empty
		// match/group_by) are dropped from what it stores and echoes. Mirror
		// that here so the MEDIUM-4 regression test exercises the real
		// contract.
		m.amRoutes = mockStripRouteZeros(body.Items)
		m.amETag = `"` + m.nextRV() + `"`
		w.Header().Set("ETag", m.amETag)
		mustEncodeJSON(w, map[string]any{"items": m.amRoutes})

	// Alertmanager — global. Masked in responses like receivers above.
	case r.Method == "GET" && r.URL.Path == "/api/v1/tenants/acme/alertmanager/global":
		w.Header().Set("ETag", m.amETag)
		mustEncodeJSON(w, mockMaskSecrets(m.amGlobal))

	case r.Method == "PUT" && r.URL.Path == "/api/v1/tenants/acme/alertmanager/global":
		var body map[string]any
		mustDecodeJSON(r, &body)
		m.amGlobal = body
		m.amETag = `"` + m.nextRV() + `"`
		w.Header().Set("ETag", m.amETag)
		mustEncodeJSON(w, mockMaskSecrets(m.amGlobal))

	case strings.HasPrefix(r.URL.Path, mockDatabasesPath):
		m.serveDatabases(w, r)

	case strings.HasPrefix(r.URL.Path, mockBackupsPath+"/"):
		m.serveBackups(w, r)

	case r.URL.Path == mockRegistriesPath || strings.HasPrefix(r.URL.Path, mockRegistriesPath+"/"):
		m.serveRegistries(w, r)

	default:
		w.WriteHeader(404)
		mustEncodeJSON(w, map[string]string{"error": "not found"})
	}
}

// --- Path helpers ---

func matchPath(path, prefix string) bool {
	return len(path) > len(prefix) && path[:len(prefix)] == prefix
}

func lastSegment(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			return path[i+1:]
		}
	}
	return path
}

func strOrEmpty(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// sliceOrEmpty mirrors kupe-api's sliceField helper: a missing or null
// slice field is always rendered as an empty (non-nil) array in responses.
func sliceOrEmpty(v any) any {
	if v == nil {
		return []any{}
	}
	return v
}

// mockSecretKeyFragments mirrors kupe-api's alertmanager mask key matching
// closely enough for tests: url / *_url keys plus well-known credential
// fragments (internal/alertmanager/mask.go isSecretKey).
var mockSecretKeyFragments = []string{
	"password", "secret", "token", "credential",
	"api_key", "apikey", "routing_key", "service_key", "auth_key", "_key",
}

func mockIsSecretKey(key string) bool {
	lower := strings.ToLower(key)
	if lower == "url" || strings.HasSuffix(lower, "_url") {
		return true
	}
	for _, frag := range mockSecretKeyFragments {
		if strings.Contains(lower, frag) {
			return true
		}
	}
	return false
}

// mockMaskSecrets returns a deep-masked copy of an alertmanager body,
// replacing every credential-bearing value with the "<secret>" sentinel,
// mirroring kupe-api's KA-1 read/write-echo masking. The input is never
// mutated — the mock's stored state stays unmasked like the real server's.
func mockMaskSecrets(body map[string]any) map[string]any {
	if body == nil {
		return nil
	}
	masked, _ := mockMaskValue(body).(map[string]any)
	return masked
}

func mockMaskValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, child := range t {
			if k != "name" && mockIsSecretKey(k) && child != nil {
				out[k] = "<secret>"
				continue
			}
			out[k] = mockMaskValue(child)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, child := range t {
			out[i] = mockMaskValue(child)
		}
		return out
	default:
		return v
	}
}

// mockStripRouteZeros mirrors kupe-api's omitempty routes echo: each stored
// route has its JSON zero-values (false, "", null, [], {}) dropped. Elements
// are kept positionally so ordering is preserved.
func mockStripRouteZeros(items []map[string]any) []map[string]any {
	out := make([]map[string]any, len(items))
	for i, it := range items {
		m, _ := mockStripZeroValue(it).(map[string]any)
		if m == nil {
			m = map[string]any{}
		}
		out[i] = m
	}
	return out
}

func mockStripZeroValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, child := range t {
			cs := mockStripZeroValue(child)
			if mockIsZeroValue(cs) {
				continue
			}
			out[k] = cs
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, child := range t {
			out[i] = mockStripZeroValue(child)
		}
		return out
	default:
		return v
	}
}

func mockIsZeroValue(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case bool:
		return !t
	case string:
		return t == ""
	case []any:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	default:
		return false
	}
}

// testAccProtoV6ProviderFactories returns provider factories for acceptance tests.
func testAccProtoV6ProviderFactories() map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"kupe": providerserver.NewProtocol6WithError(New("test")()),
	}
}

// --- Managed databases ---

const mockDatabasesPath = "/api/v1/tenants/acme/databases"

// mockDatabasePatchFields are the only fields kupe-api's PATCH accepts.
var mockDatabasePatchFields = map[string]bool{"tags": true,
	"version": true, "resources": true, "highAvailability": true, "deletionProtection": true, "backup": true, "postgres": true,
}

func mockError(w http.ResponseWriter, status int, code, msg string) {
	mockFieldError(w, status, code, "", msg)
}

// mockFieldError is mockError naming the spec field the error applies to;
// kupe-api sends a field only with a code.
func mockFieldError(w http.ResponseWriter, status int, code, field, msg string) {
	w.WriteHeader(status)
	body := map[string]string{"error": msg}
	if code != "" {
		body["code"], body["severity"], body["message"] = code, "error", msg
		if field != "" {
			body["field"] = field
		}
	}
	mustEncodeJSON(w, body)
}

// Backup settings the mock platform offers, as the operator chart publishes
// them.
const (
	mockBackupRetentionMin     = 7
	mockBackupRetentionMax     = 35
	mockBackupRetentionDefault = 7
)

// mockBackup checks a backup object a database create or PATCH sent the way
// kupe-api does, and returns stored with the sent keys laid over it and the
// CRD's schedule default filled in. It answers a refusal itself and returns
// false. A retention is checked only when it changes, like kupe-api.
func (m *mockKupeAPI) mockBackup(w http.ResponseWriter, sent any, stored map[string]any, create bool) (map[string]any, bool) {
	if m.backupsUnavailable {
		mockFieldError(w, http.StatusBadRequest, client.CodeBackupsUnavailable, "spec.backup",
			"backups are not available on this platform")
		return nil, false
	}
	backup, ok := sent.(map[string]any)
	if !ok {
		mockError(w, http.StatusBadRequest, "", "invalid request body: backup must be an object")
		return nil, false
	}
	for key := range backup {
		if key != "retention" && key != "schedule" {
			mockError(w, http.StatusBadRequest, "", fmt.Sprintf("invalid request body: json: unknown field %q", key))
			return nil, false
		}
	}
	if !create && len(backup) == 0 {
		mockError(w, http.StatusBadRequest, "", "backup must set at least one of retention, schedule")
		return nil, false
	}
	if schedule, set := backup["schedule"]; set && schedule != "Daily" && schedule != "DailyThenWeekly" {
		mockError(w, http.StatusBadRequest, "", "backup.schedule must be one of Daily, DailyThenWeekly")
		return nil, false
	}
	if retention, set := backup["retention"]; set && retention != stored["retention"] {
		if days, _ := retention.(float64); days < mockBackupRetentionMin || days > mockBackupRetentionMax {
			mockFieldError(w, http.StatusBadRequest, "DATABASE_BACKUP_RETENTION_OUT_OF_RANGE", "spec.backup.retention",
				fmt.Sprintf("backup.retention must be between %d and %d days", mockBackupRetentionMin, mockBackupRetentionMax))
			return nil, false
		}
	}
	merged := map[string]any{}
	for k, v := range stored {
		merged[k] = v
	}
	for k, v := range backup {
		merged[k] = v
	}
	if _, set := merged["schedule"]; !set {
		merged["schedule"] = "Daily"
	}
	return merged, true
}

// serveDatabases routes /databases[/{name}[/bindings[/{binding}]]] and
// POST /databases/{name}/backups (testutil_backup_test.go). Like the
// other mock routes it advances status on GET: a database goes Pending ->
// Running and catches observedGeneration up with generation; a binding goes
// Pending -> Ready. Called with m.mu held.
func (m *mockKupeAPI) serveDatabases(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, mockDatabasesPath), "/")
	var segs []string
	if rest != "" {
		segs = strings.Split(rest, "/")
	}
	if m.databasesDisabled && !m.allowedWhileDisabled(r, segs) {
		mockError(w, http.StatusNotFound, client.CodeDatabasesUnavailable, "managed databases are not enabled")
		return
	}
	if refusal, ok := m.databaseRefusals[r.Method]; ok && len(segs) <= 1 {
		delete(m.databaseRefusals, r.Method)
		mockError(w, refusal.status, refusal.code, refusal.message)
		return
	}
	switch {
	case len(segs) == 0 && r.Method == http.MethodPost:
		m.createDatabase(w, r)
	case len(segs) == 1 && r.Method == http.MethodGet:
		m.getDatabase(w, segs[0])
	case len(segs) == 1 && r.Method == http.MethodPatch:
		m.patchDatabase(w, r, segs[0])
	case len(segs) == 1 && r.Method == http.MethodDelete:
		m.deleteDatabase(w, segs[0])
	case len(segs) == 2 && segs[1] == "backups" && r.Method == http.MethodPost:
		m.createBackup(w, r, segs[0])
	case len(segs) == 2 && segs[1] == "bindings" && r.Method == http.MethodPost:
		m.createDatabaseBinding(w, r, segs[0])
	case len(segs) == 4 && segs[1] == "bindings" && segs[3] == "rotate-credentials" && r.Method == http.MethodPost:
		m.rotateDatabaseBinding(w, r, segs[0], segs[2])
	case len(segs) == 3 && segs[1] == "bindings" && r.Method == http.MethodGet:
		m.getDatabaseBinding(w, segs[0], segs[2])
	case len(segs) == 3 && segs[1] == "bindings" && r.Method == http.MethodPatch:
		m.patchDatabaseBinding(w, r, segs[0], segs[2])
	case len(segs) == 3 && segs[1] == "bindings" && r.Method == http.MethodDelete:
		m.deleteDatabaseBinding(w, segs[0], segs[2])
	default:
		mockError(w, http.StatusNotFound, "", "not found")
	}
}

// allowedWhileDisabled reports whether kupe-api still serves r with
// databases disabled: reads, deletes, a database PATCH of
// deletionProtection alone, and a binding PATCH that lists no namespace the
// stored binding does not, so existing databases and bindings can be
// removed. It restores the body it reads. Called with m.mu held.
func (m *mockKupeAPI) allowedWhileDisabled(r *http.Request, segs []string) bool {
	switch r.Method {
	case http.MethodGet, http.MethodDelete:
		return true
	case http.MethodPatch:
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return false
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var body map[string]any
		if json.Unmarshal(raw, &body) != nil {
			return false
		}
		if len(segs) == 3 && segs[1] == "bindings" {
			return m.onlyRemovesNamespaces(segs[0]+"/"+segs[2], body)
		}
		_, ok := body["deletionProtection"]
		return ok && len(body) == 1
	default:
		return false
	}
}

// onlyRemovesNamespaces reports whether a binding PATCH body lists only
// namespaces the stored binding key already lists.
func (m *mockKupeAPI) onlyRemovesNamespaces(key string, body map[string]any) bool {
	binding, ok := m.databaseBindings[key]
	if !ok {
		return true // answered 404 not found by the route
	}
	if requested, ok := body["credentials"].(map[string]any); ok && requested["dedicated"] == true {
		stored, _ := binding["credentials"].(map[string]any)
		if stored["dedicated"] != true {
			return false
		}
	}
	requested, ok := mockNamespaces(body["namespaces"])
	if !ok {
		return true // answered 400 by the route
	}
	stored, _ := binding["namespaces"].([]string)
	for _, namespace := range requested {
		if !slices.Contains(stored, namespace) {
			return false
		}
	}
	return true
}

func (m *mockKupeAPI) createDatabase(w http.ResponseWriter, r *http.Request) {
	if m.creationPaused {
		mockError(w, http.StatusBadRequest, client.CodeCreationPaused,
			"Database creation is temporarily paused while we expand platform capacity. Please try again later.")
		return
	}
	var body map[string]any
	mustDecodeJSON(r, &body)
	m.databaseRequests = append(m.databaseRequests, mockRequest{method: r.Method, body: body})
	name := strOrEmpty(body["name"])
	if _, exists := m.databases[name]; exists {
		mockError(w, http.StatusConflict, "", "database already exists")
		return
	}
	engine := strOrEmpty(body["engine"])
	if engine == "" {
		engine = "postgres"
	}
	if engine != "postgres" {
		mockError(w, http.StatusBadRequest, "", fmt.Sprintf("unsupported engine %q", engine))
		return
	}
	version := strOrEmpty(body["version"])
	// A restore runs its source's major version (MDB2-1v, D-13).
	var source map[string]any
	if _, ok := body["source"]; ok {
		var restored bool
		if version, source, restored = m.mockRestore(w, body); !restored {
			return
		}
	}
	if version == "" {
		version = "18"
	}
	protected, set := body["deletionProtection"].(bool)
	// The operator's defaulter gives a new database the default retention
	// while backups are offered (CREATE only); the CRD defaults the schedule.
	var backup map[string]any
	if sent, ok := body["backup"]; ok {
		if backup, ok = m.mockBackup(w, sent, nil, true); !ok {
			return
		}
	} else if !m.backupsUnavailable {
		backup = map[string]any{"schedule": "Daily"}
	}
	if _, ok := backup["retention"]; backup != nil && !ok {
		backup["retention"] = float64(mockBackupRetentionDefault)
	}
	rv := m.nextRV()
	db := map[string]any{"tags": mockTags(body),
		"name": name, "engine": engine, "version": version,
		"resources":          body["resources"],
		"highAvailability":   body["highAvailability"] == true,
		"deletionProtection": protected || !set,
		"backup":             backup,
		"generation":         1,
		"status":             map[string]any{"phase": "Pending", "observedGeneration": 0, "currentVersion": ""},
		"resourceVersion":    rv, "createdAt": "2026-10-09T10:00:00Z",
	}
	if source != nil {
		db["source"] = source
	}
	if v, ok := body["postgres"]; ok {
		if pg, _ := v.(map[string]any); pg != nil && m.poolerUnavailable && mockPoolerOn(pg["pooler"]) {
			mockError(w, http.StatusBadRequest, client.CodeDatabasePoolerUnavailable, "connection pooling is not available on this platform")
			return
		}
		// A copy: the recorded request body must not gain the defaults
		// mockEffectivePostgres fills in.
		raw, err := json.Marshal(v)
		if err != nil {
			panic(err)
		}
		var stored any
		if err := json.Unmarshal(raw, &stored); err != nil {
			panic(err)
		}
		db["postgres"] = stored
	}
	mockEffectivePostgres(db)
	m.databases[name] = db
	w.Header().Set("ETag", `"`+rv+`"`)
	w.WriteHeader(http.StatusCreated)
	mustEncodeJSON(w, db)
}

func (m *mockKupeAPI) getDatabase(w http.ResponseWriter, name string) {
	db, ok := m.databases[name]
	if !ok {
		mockError(w, http.StatusNotFound, "", "not found")
		return
	}
	mockEffectivePostgres(db)
	m.databaseGets++
	status := map[string]any{
		"phase":              "Running",
		"observedGeneration": db["generation"],
		"currentVersion":     mockRunningVersion(db),
		"conditions":         []any{map[string]any{"type": "Ready", "status": "True", "reason": "Healthy"}},
		"lastBackupAt":       "",
		"recoveryWindow":     nil,
		"backupSizeBytes":    0,
		// The operator records the end of support of the major it runs.
		"versionEndOfSupport": mockEndOfSupport[mockMajor(mockRunningVersion(db))],
	}
	if pg, _ := db["postgres"].(map[string]any); pg != nil {
		if pooler, _ := pg["pooler"].(map[string]any); pooler != nil && pooler["enabled"] == true {
			ready := "True"
			if m.poolerNotReady {
				ready = "False"
			}
			status["conditions"] = append(status["conditions"].([]any), map[string]any{"type": "PoolerReady", "status": ready, "reason": "PoolerRunning"})
		}
	}
	// A database with backup settings reports the backups taken.
	if backup, _ := db["backup"].(map[string]any); backup != nil {
		status["lastBackupAt"] = "2026-10-21T03:17:00Z"
		status["recoveryWindow"] = map[string]any{"earliest": mockRecoveryWindowEarliest, "latest": mockRecoveryWindowLatest}
		status["backupSizeBytes"] = int64(5368709120)
	}
	if len(m.databaseStatuses) > 0 {
		for k, v := range m.databaseStatuses[0] {
			status[k] = v
		}
		if len(m.databaseStatuses) > 1 {
			m.databaseStatuses = m.databaseStatuses[1:]
		}
		if len(m.databaseStatuses) == 1 && m.upgradeCommit[name] != "" {
			db["runningVersion"] = m.upgradeCommit[name]
			delete(m.upgradeCommit, name)
		}
	}
	// The operator writes each condition for the generation it judged: the
	// status's, unless a scripted condition says otherwise.
	if conditions, ok := status["conditions"].([]any); ok {
		stamped := make([]any, 0, len(conditions))
		for _, c := range conditions {
			cond, isMap := c.(map[string]any)
			if !isMap {
				stamped = append(stamped, c)
				continue
			}
			copied := map[string]any{}
			for k, v := range cond {
				copied[k] = v
			}
			if _, set := copied["observedGeneration"]; !set {
				copied["observedGeneration"] = status["observedGeneration"]
			}
			stamped = append(stamped, copied)
		}
		status["conditions"] = stamped
	}
	db["status"] = status
	w.Header().Set("ETag", `"`+db["resourceVersion"].(string)+`"`)
	mustEncodeJSON(w, db)
}

func (m *mockKupeAPI) patchDatabase(w http.ResponseWriter, r *http.Request, name string) {
	db, ok := m.databases[name]
	if !ok {
		mockError(w, http.StatusNotFound, "", "not found")
		return
	}
	if len(m.databaseBeforePatch) > 0 {
		m.databaseBeforePatch[0](db)
		m.databaseBeforePatch = m.databaseBeforePatch[1:]
		db["resourceVersion"] = m.nextRV()
	}
	if ifMatch := r.Header.Get("If-Match"); ifMatch != "" && strings.Trim(ifMatch, `"`) != db["resourceVersion"] {
		mockError(w, http.StatusPreconditionFailed, "", "resource has been modified (ETag mismatch)")
		return
	}
	var body map[string]any
	mustDecodeJSON(r, &body)
	m.databaseRequests = append(m.databaseRequests, mockRequest{method: r.Method, ifMatch: r.Header.Get("If-Match"), body: body})
	if len(body) == 0 {
		mockError(w, http.StatusBadRequest, "", "at least one field required")
		return
	}
	for key := range body {
		if !mockDatabasePatchFields[key] {
			mockError(w, http.StatusBadRequest, "", fmt.Sprintf("unknown field %q", key))
			return
		}
	}
	if v, ok := body["version"].(string); ok && v != db["version"] {
		if !m.mockVersionChange(w, name, db, v, body) {
			return
		}
	}
	var backup map[string]any
	if sent, ok := body["backup"]; ok {
		stored, _ := db["backup"].(map[string]any)
		if backup, ok = m.mockBackup(w, sent, stored, false); !ok {
			return
		}
	}
	if res, ok := body["resources"].(map[string]any); ok {
		current, _ := db["resources"].(map[string]any)
		if storage, ok := res["storage"].(string); ok {
			requested, okRequested := parseSizeQuantity(storage)
			stored, okStored := parseSizeQuantity(strOrEmpty(current["storage"]))
			if okRequested && okStored && requested.Cmp(stored) < 0 {
				mockError(w, http.StatusBadRequest, client.CodeStorageShrinkUnsupported,
					fmt.Sprintf("storage can only grow: %s is smaller than the current %s", storage, current["storage"]))
				return
			}
		}
		for k, v := range res {
			current[k] = v
		}
	}
	for _, key := range []string{"highAvailability", "deletionProtection"} {
		if v, ok := body[key]; ok {
			db[key] = v
		}
	}
	if backup != nil {
		db["backup"] = backup
	}
	if incoming, ok := body["postgres"].(map[string]any); ok {
		stored, _ := db["postgres"].(map[string]any)
		if stored == nil {
			stored = map[string]any{}
		}
		if requested, exists := incoming["databases"]; exists {
			if err := mockLogicalPatch(db, requested); err != nil {
				mockError(w, http.StatusBadRequest, "", err.Error())
				return
			}
		}
		if sent, ok := incoming["pooler"].(map[string]any); ok {
			// The API merges the pooler fields sent.
			// A copy: a refused PATCH must leave the stored pooler as it was.
			current, _ := stored["pooler"].(map[string]any)
			merged := maps.Clone(current)
			if merged == nil {
				merged = map[string]any{}
			}
			for k, v := range sent {
				merged[k] = v
			}
			if m.poolerUnavailable && mockPoolerOn(merged) {
				mockError(w, http.StatusBadRequest, client.CodeDatabasePoolerUnavailable, "connection pooling is not available on this platform")
				return
			}
			incoming = maps.Clone(incoming)
			incoming["pooler"] = merged
		}
		for k, v := range incoming {
			stored[k] = v
		}
		db["postgres"] = stored
	}
	if v, ok := body["tags"]; ok {
		db["tags"] = v
	}
	if _, tagged := body["tags"]; !tagged || len(body) > 1 {
		db["generation"] = db["generation"].(int) + 1
	}
	rv := m.nextRV()
	db["resourceVersion"] = rv
	if m.databaseStatusesOnPatch != nil {
		m.databaseStatuses = m.databaseStatusesOnPatch
	}
	if m.upgradeScript != nil {
		m.databaseStatuses, m.upgradeScript = m.upgradeScript, nil
	}
	w.Header().Set("ETag", `"`+rv+`"`)
	mustEncodeJSON(w, db)
}

func (m *mockKupeAPI) deleteDatabase(w http.ResponseWriter, name string) {
	db, ok := m.databases[name]
	if !ok {
		mockError(w, http.StatusNotFound, "", "not found")
		return
	}
	if m.databaseDeleteConflicts > 0 {
		m.databaseDeleteConflicts--
		mockError(w, http.StatusConflict, "", "the database changed while it was being deleted, retry")
		return
	}
	if db["deletionProtection"] == true {
		message := fmt.Sprintf("database %q has deletionProtection enabled: set it to false before deleting", name)
		if connected := m.databaseConnections[name]; len(connected) > 0 {
			message = fmt.Sprintf("%s. It is connected to these App environments: %s. Deleting it leaves them without "+
				"this database until you remove or replace the connection.", message, strings.Join(connected, ", "))
		}
		mockError(w, http.StatusConflict, client.CodeDeletionProtected, message)
		return
	}
	// Its bindings go with it; its manual backups stay (D-9).
	delete(m.databases, name)
	for key := range m.databaseBindings {
		if strings.HasPrefix(key, name+"/") {
			delete(m.databaseBindings, key)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// mockBindingCreateFields are the fields kupe-api accepts when a binding is
// created; it refuses any other field, the old `namespace` included.
var mockBindingCreateFields = map[string]bool{"tags": true, "name": true, "cluster": true, "namespaces": true, "role": true, "secretName": true, "logicalDatabase": true, "roleName": true, "credentials": true}

func (m *mockKupeAPI) createDatabaseBinding(w http.ResponseWriter, r *http.Request, database string) {
	if _, ok := m.databases[database]; !ok {
		mockError(w, http.StatusNotFound, "", "database not found")
		return
	}
	var body map[string]any
	mustDecodeJSON(r, &body)
	m.databaseBindingRequests = append(m.databaseBindingRequests, mockRequest{method: r.Method, body: body})
	for key := range body {
		if !mockBindingCreateFields[key] {
			mockError(w, http.StatusBadRequest, "", fmt.Sprintf("invalid request body: json: unknown field %q", key))
			return
		}
	}
	name := strOrEmpty(body["name"])
	if name == "" {
		mockError(w, http.StatusBadRequest, "", `invalid name ""`)
		return
	}
	namespaces, ok := mockNamespaces(body["namespaces"])
	if !ok {
		mockError(w, http.StatusBadRequest, "", "namespaces is required: list at least one namespace")
		return
	}
	key := database + "/" + name
	for _, existing := range m.databaseBindings {
		if existing["name"] == name {
			mockError(w, http.StatusConflict, "", "binding already exists")
			return
		}
	}
	if _, exists := m.databaseBindings[key]; exists {
		mockError(w, http.StatusConflict, "", "binding already exists; set name to another name")
		return
	}
	logical := mockRequestedLogical(m.databases[database], body)
	secret := mockLogicalSecret(database, logical, mockFirstLogical(m.databases[database]), strOrEmpty(body["role"]), strOrEmpty(body["roleName"]))
	if configured := strOrEmpty(body["secretName"]); configured != "" {
		secret = configured
	}
	for _, existing := range m.databaseBindings {
		if existing["cluster"] != body["cluster"] {
			continue
		}
		existingSecret := strOrEmpty(existing["secretName"])
		if existingSecret == "" {
			existingSecret = mockLogicalSecret(strOrEmpty(existing["database"]), strOrEmpty(existing["logicalDatabase"]), mockFirstLogical(m.databases[strOrEmpty(existing["database"])]), strOrEmpty(existing["role"]), strOrEmpty(existing["roleName"]))
		}
		if secret != existingSecret {
			continue
		}
		oldNamespaces, _ := existing["namespaces"].([]string)
		for _, ns := range namespaces {
			if slices.Contains(oldNamespaces, ns) {
				mockError(w, http.StatusBadRequest, "", fmt.Sprintf("secret name %q is already used in namespace %q; set spec.secretName to another name", secret, ns))
				return
			}
		}
	}
	rv := m.nextRV()
	binding := map[string]any{"tags": mockTags(body),
		"name": name, "database": database, "logicalDatabase": mockRequestedLogical(m.databases[database], body),
		"cluster": body["cluster"], "namespaces": namespaces, "role": body["role"],
		"roleName": body["roleName"], "credentials": body["credentials"], "generation": 1,
		"secretName": strOrEmpty(body["secretName"]),
		"status": map[string]any{
			"phase": "Pending", "secretName": "", "message": "", "namespaces": []any{}, "conditions": []any{},
		},
		// delivered (and lag, set by a PATCH) are the mock's own record
		// of the namespaces the platform has delivered into; the API
		// returns neither.
		"delivered":       namespaces,
		"resourceVersion": rv, "createdAt": "2026-10-09T10:05:00Z",
	}
	m.databaseBindings[key] = binding
	w.Header().Set("ETag", `"`+rv+`"`)
	w.WriteHeader(http.StatusCreated)
	mustEncodeJSON(w, mockBindingView(binding))
}

// mockNamespaces is a binding's namespace list from a request body, false
// when it is missing or empty.
func mockNamespaces(v any) ([]string, bool) {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return nil, false
	}
	namespaces := make([]string, 0, len(list))
	for _, ns := range list {
		namespaces = append(namespaces, strOrEmpty(ns))
	}
	return namespaces, true
}

// mockBindingView is the binding as kupe-api returns it.
func mockBindingView(binding map[string]any) map[string]any {
	view := make(map[string]any, len(binding))
	for k, v := range binding {
		if k != "delivered" && k != "lag" && k != "rotationToken" {
			view[k] = v
		}
	}
	return view
}

func (m *mockKupeAPI) getDatabaseBinding(w http.ResponseWriter, database, name string) {
	binding, ok := m.databaseBindings[database+"/"+name]
	if !ok {
		mockError(w, http.StatusNotFound, "", "binding not found for this database")
		return
	}
	m.databaseBindingGets++
	secretName := binding["secretName"].(string)
	if secretName == "" {
		role := binding["role"].(string)
		if role == "custom" {
			role = strings.ReplaceAll(strOrEmpty(binding["roleName"]), "_", "-")
		}
		secretName = mockLogicalSecret(database, strOrEmpty(binding["logicalDatabase"]), mockFirstLogical(m.databases[database]), role, "")
	}
	reported := binding["namespaces"].([]string)
	if lag, _ := binding["lag"].(int); lag > 0 {
		binding["lag"] = lag - 1
		reported = binding["delivered"].([]string)
	} else {
		binding["delivered"] = reported
	}
	status := m.mockBindingStatus(database, reported)
	status["secretName"] = secretName
	status["observedGeneration"] = binding["generation"]
	if lag, _ := binding["lag"].(int); lag > 0 {
		status["observedGeneration"] = 0
	}
	if token, ok := binding["rotationToken"].(string); ok {
		status["rotation"] = map[string]any{"requestedAt": token, "appliedAt": token, "pending": false}
		status["observedRotation"] = token
		for _, e := range status["namespaces"].([]any) {
			e.(map[string]any)["deliveredRotation"] = token
		}
	}
	if _, rotating := binding["rotationToken"]; rotating && len(m.databaseBindingRotationStatuses) > 0 {
		next := m.databaseBindingRotationStatuses[0]
		if len(m.databaseBindingRotationStatuses) > 1 {
			m.databaseBindingRotationStatuses = m.databaseBindingRotationStatuses[1:]
		}
		for k, v := range next {
			status[k] = v
		}
		if rotation, ok := status["rotation"].(map[string]any); ok {
			if token, ok := rotation["requestedAt"].(string); ok {
				binding["rotationToken"] = token
			}
		}
	}
	if m.databaseBindingStatus != nil {
		status = map[string]any{"secretName": secretName, "namespaces": []any{}, "observedGeneration": binding["generation"]}
		for k, v := range m.databaseBindingStatus {
			status[k] = v
		}
	}
	binding["status"] = status
	w.Header().Set("ETag", `"`+binding["resourceVersion"].(string)+`"`)
	mustEncodeJSON(w, mockBindingView(binding))
}

// mockBindingStatus is the status of a binding that delivered into
// namespaces: an entry per namespace, Ready unless
// databaseBindingNamespaceStatus says otherwise, and the binding Failed
// while any is Failed, Ready when all are Ready, else Pending.
func (m *mockKupeAPI) mockBindingStatus(database string, namespaces []string) map[string]any {
	entries := make([]any, 0, len(namespaces))
	phase := "Ready"
	var conflicts []string
	for _, ns := range namespaces {
		entry := map[string]any{
			"name": ns, "host": fmt.Sprintf("%s.%s.svc.cluster.local", database, ns),
			"phase": "Ready", "deliveredRotation": "", "message": "",
		}
		for k, v := range m.databaseBindingNamespaceStatus[ns] {
			entry[k] = v
		}
		switch entry["phase"] {
		case "Failed":
			phase = "Failed"
			conflicts = append(conflicts, strOrEmpty(entry["message"]))
		case "Ready":
		default:
			if phase != "Failed" {
				phase = "Pending"
			}
		}
		entries = append(entries, entry)
	}
	conflict := map[string]any{"type": "Conflict", "status": "False", "reason": "NoConflict"}
	message := ""
	if len(conflicts) > 0 {
		message = strings.Join(conflicts, "; ")
		conflict = map[string]any{"type": "Conflict", "status": "True", "reason": "SyncConflict", "message": message}
	}
	return map[string]any{"phase": phase, "message": message, "namespaces": entries, "conditions": []any{conflict}}
}

// patchDatabaseBinding answers like kupe-api: the body is only the new
// namespace list, checked against If-Match. The status keeps describing the
// namespaces delivered before for databaseBindingLagOnPatch GETs.
func (m *mockKupeAPI) patchDatabaseBinding(w http.ResponseWriter, r *http.Request, database, name string) {
	binding, ok := m.databaseBindings[database+"/"+name]
	if !ok {
		mockError(w, http.StatusNotFound, "", "binding not found for this database")
		return
	}
	var body map[string]any
	mustDecodeJSON(r, &body)
	m.databaseBindingRequests = append(m.databaseBindingRequests,
		mockRequest{method: r.Method, ifMatch: r.Header.Get("If-Match"), body: body})
	if len(m.databaseBindingBeforePatch) > 0 {
		m.databaseBindingBeforePatch[0](binding)
		m.databaseBindingBeforePatch = m.databaseBindingBeforePatch[1:]
		binding["resourceVersion"] = m.nextRV()
	}
	if ifMatch := r.Header.Get("If-Match"); ifMatch != "" && strings.Trim(ifMatch, `"`) != binding["resourceVersion"] {
		mockError(w, http.StatusPreconditionFailed, "", "resource has been modified (ETag mismatch)")
		return
	}
	for key := range body {
		if key != "namespaces" && key != "credentials" && key != "tags" {
			mockError(w, http.StatusBadRequest, "", fmt.Sprintf("invalid request body: json: unknown field %q", key))
			return
		}
	}
	if value, present := body["namespaces"]; present {
		namespaces, ok := mockNamespaces(value)
		if !ok {
			mockError(w, http.StatusBadRequest, "", "namespaces is required: list at least one namespace")
			return
		}
		binding["namespaces"] = namespaces
	}
	if value, present := body["credentials"]; present {
		binding["credentials"] = value
	}
	if v, ok := body["tags"]; ok {
		binding["tags"] = v
	}
	generation, _ := binding["generation"].(int)
	if _, tagged := body["tags"]; !tagged || len(body) > 1 {
		binding["generation"] = generation + 1
	}
	binding["lag"] = m.databaseBindingLagOnPatch
	rv := m.nextRV()
	binding["resourceVersion"] = rv
	w.Header().Set("ETag", `"`+rv+`"`)
	mustEncodeJSON(w, mockBindingView(binding))
}

// mockBindingPatches are the bodies of the binding PATCHes the mock
// received, in order.
func (m *mockKupeAPI) mockBindingPatches() []mockRequest {
	var patches []mockRequest
	for _, req := range m.databaseBindingRequests {
		if req.method == http.MethodPatch {
			patches = append(patches, req)
		}
	}
	return patches
}

func (m *mockKupeAPI) deleteDatabaseBinding(w http.ResponseWriter, database, name string) {
	key := database + "/" + name
	if _, ok := m.databaseBindings[key]; !ok {
		mockError(w, http.StatusNotFound, "", "binding not found for this database")
		return
	}
	delete(m.databaseBindings, key)
	w.WriteHeader(http.StatusNoContent)
}

// mockRefusal is an error envelope the mock answers with.
type mockRefusal struct {
	status        int
	code, message string
}

// Outcomes of an accepted upgrade (mockKupeAPI.upgradeOutcome).
const (
	mockUpgradeRolledBack = "rolledBack"
	mockUpgradeFailed     = "failed"
	mockUpgradeWaiting    = "waiting"
	mockUpgradeBackup     = "backup"
	// mockUpgradeSwitchedOff is the hold of an operator with the
	// UpgradeSwitchedOff reason: Ready False, phase Running.
	mockUpgradeSwitchedOff = "switchedOff"
	// The same hold as an operator without that reason reports it: Ready
	// True and VersionUnsupported True, with the UpgradeInProgress condition
	// it left behind (none, NoUpgrade, a stale UpgradeWaiting, a stale
	// UpgradeSucceeded).
	mockUpgradeHeldOld          = "heldOld"
	mockUpgradeHeldOldNoUpgrade = "heldOldNoUpgrade"
	mockUpgradeHeldOldWaiting   = "heldOldWaiting"
	mockUpgradeHeldOldSucceeded = "heldOldSucceeded"
	// mockUpgradeLag is the window after a successful upgrade: Running,
	// UpgradeInProgress False UpgradeSucceeded, and currentVersion still on
	// the old major until the instances are healthy.
	mockUpgradeLag = "lag"
)

// mockRunningVersion is the full version the database runs: the one it was
// created or last upgraded to.
func mockRunningVersion(db map[string]any) string {
	if v, ok := db["runningVersion"].(string); ok && v != "" {
		return v
	}
	return db["version"].(string) + ".0"
}

// mockEndOfSupport is the end-of-support date per major the mock reports,
// as the operator's published config has them; a major missing from it
// reads "" (not recorded).
var mockEndOfSupport = map[int]string{17: "2029-11-08", 18: "2030-11-14"}

// mockMajor is the major of a version, -1 when it has none.
func mockMajor(v string) int {
	major, ok := majorOf(v)
	if !ok {
		return -1
	}
	return major
}

// mockVersionChange applies the platform's version rules to a PATCH that
// changes version to v, as kupe-api and the operator's webhook judge them
// (MDB2-6b, MDB2-6c): a lowering is admitted only back to the running major
// (a cancel); a raise needs the switch on, a database that is not already
// upgrading, and one major at a time. It reports whether the PATCH goes on.
func (m *mockKupeAPI) mockVersionChange(w http.ResponseWriter, name string, db map[string]any, v string, body map[string]any) bool {
	running := mockRunningVersion(db)
	want, current := mockMajor(v), mockMajor(running)
	switch {
	case want < 0:
		mockError(w, http.StatusBadRequest, "", "version is not supported")
		return false
	case want < current:
		mockError(w, http.StatusBadRequest, "", "postgres version downgrades are not supported")
		return false
	case want == current:
		// A cancel: back to the running major, the switch on or off. The
		// webhook reads it as one only when resources and highAvailability
		// are not changed with it, and (kupe-control-operator#551) only
		// while there is an upgrade to cancel.
		if _, resized := body["resources"]; resized {
			mockError(w, http.StatusBadRequest, "", "postgres version downgrades are not supported")
			return false
		}
		if _, resized := body["highAvailability"]; resized {
			mockError(w, http.StatusBadRequest, "", "postgres version downgrades are not supported")
			return false
		}
		var status map[string]any
		if len(m.databaseStatuses) > 0 {
			status = m.databaseStatuses[0]
		}
		if status != nil && status["phase"] == "Upgrading" {
			mockError(w, http.StatusConflict, client.CodeDatabaseUpgradeInProgress, "the database is upgrading")
			return false
		}
		if !mockCancellable(status, db["generation"].(int)) {
			mockError(w, http.StatusBadRequest, "", "postgres version downgrades are not supported")
			return false
		}
		db["version"] = v
		m.databaseStatuses = nil
		delete(m.upgradeCommit, name)
		return true
	case !m.majorUpgrades:
		mockError(w, http.StatusBadRequest, client.CodeMajorUpgradeUnavailable, "major version upgrades are not available yet")
		return false
	case want != current+1:
		mockFieldError(w, http.StatusConflict, client.CodeDatabaseUpgradeNotReady, "spec.version",
			fmt.Sprintf("the database runs %s: upgrades go one major at a time", running))
		return false
	}
	db["runningVersion"] = running
	db["version"] = v
	m.upgradeScript = m.mockUpgradeStatuses(name, running, v)
	return true
}

// mockCondition is the status and reason of the status's condition of type t.
func mockCondition(status map[string]any, t string) (state, reason string) {
	conditions, _ := status["conditions"].([]any)
	for _, c := range conditions {
		cond, _ := c.(map[string]any)
		if cond["type"] == t {
			state, _ = cond["status"].(string)
			reason, _ = cond["reason"].(string)
		}
	}
	return state, reason
}

// mockCancellable reports whether the webhook admits a cancel against a
// status (kupe-control-operator#551, upgradeCancellable): not while the phase
// is Upgrading; always when UpgradeInProgress is missing or was written for an
// older generation (a condition's own observedGeneration defaults to the
// status's); otherwise only True UpgradeWaiting or PreUpgradeBackup, or False
// UpgradeRolledBack, UpgradeFailed or UpgradeSwitchedOff. One more case: an
// operator before #551 admits the hold it reports as VersionUnsupported True.
// A nil status is a database with nothing scripted: no condition.
func mockCancellable(status map[string]any, generation int) bool {
	if status == nil {
		return true
	}
	if status["phase"] == "Upgrading" {
		return false
	}
	if unsupported, _ := mockCondition(status, "VersionUnsupported"); unsupported == "True" {
		return true
	}
	conditions, _ := status["conditions"].([]any)
	for _, c := range conditions {
		cond, _ := c.(map[string]any)
		if cond["type"] != "UpgradeInProgress" {
			continue
		}
		observed := generation
		if v, ok := status["observedGeneration"].(int); ok {
			observed = v
		}
		if v, ok := cond["observedGeneration"].(int); ok {
			observed = v
		}
		if observed < generation {
			return true
		}
		state, reason := cond["status"], cond["reason"]
		switch state {
		case "True":
			return reason == "UpgradeWaiting" || reason == "PreUpgradeBackup"
		case "False":
			return reason == "UpgradeRolledBack" || reason == "UpgradeFailed" || reason == "UpgradeSwitchedOff"
		}
		return false
	}
	return true
}

// mockUpgradeStatuses is what an accepted upgrade from running to version
// reports, one status per GET: the pre-upgrade backup, then Upgrading, then
// the outcome, which repeats.
func (m *mockKupeAPI) mockUpgradeStatuses(name, running, version string) []map[string]any {
	backup := mockUpgradeStatus("Running", "PreUpgradeBackup", "PreUpgradeBackup", "taking the pre-upgrade backup", running, true)
	upgrading := mockUpgradeStatus("Upgrading", "Upgrading", "Upgrading", "the database is offline while it upgrades", running, true)
	switch m.upgradeOutcome {
	case mockUpgradeWaiting:
		return []map[string]any{mockUpgradeStatus("Running", "UpgradeWaiting", "UpgradeWaiting",
			"waiting for a backup from the last 26 hours", running, true)}
	case mockUpgradeBackup:
		return []map[string]any{backup}
	case mockUpgradeSwitchedOff:
		return []map[string]any{backup, mockUpgradeStatus("Running", "UpgradeSwitchedOff", "UpgradeSwitchedOff",
			"major upgrades are switched off on this platform", running, false)}
	case mockUpgradeHeldOld, mockUpgradeHeldOldNoUpgrade, mockUpgradeHeldOldWaiting, mockUpgradeHeldOldSucceeded:
		conditions := []any{
			map[string]any{"type": "Ready", "status": "True", "reason": "Healthy"},
			map[string]any{"type": "VersionUnsupported", "status": "True", "reason": "MajorChangeUnsupported",
				"message": "major version upgrades are not offered by this platform"},
		}
		switch m.upgradeOutcome {
		case mockUpgradeHeldOldNoUpgrade:
			conditions = append(conditions, map[string]any{"type": "UpgradeInProgress", "status": "False", "reason": "NoUpgrade"})
		case mockUpgradeHeldOldWaiting:
			conditions = append(conditions, map[string]any{"type": "UpgradeInProgress", "status": "True", "reason": "UpgradeWaiting"})
		case mockUpgradeHeldOldSucceeded:
			conditions = append(conditions, map[string]any{"type": "UpgradeInProgress", "status": "False", "reason": "UpgradeSucceeded"})
		}
		return []map[string]any{{"phase": "Running", "currentVersion": running, "conditions": conditions}}
	case mockUpgradeLag:
		return []map[string]any{backup, upgrading, {
			"phase": "Running", "currentVersion": running,
			"conditions": []any{
				map[string]any{"type": "Ready", "status": "False", "reason": "InstancesStarting", "message": "the instances are starting"},
				map[string]any{"type": "UpgradeInProgress", "status": "False", "reason": "UpgradeSucceeded"},
			},
		}}
	case mockUpgradeRolledBack:
		return []map[string]any{backup, upgrading, mockUpgradeStatus("Running", "UpgradeRolledBack", "UpgradeRolledBack",
			"the upgrade stopped before it changed any data and the database runs its old major", running, false)}
	case mockUpgradeFailed:
		return []map[string]any{backup, upgrading, mockUpgradeStatus("Degraded", "UpgradeFailed", "UpgradeFailed",
			"the upgrade failed: the database runs its old major", running, false)}
	}
	if m.upgradeCommit == nil {
		m.upgradeCommit = map[string]string{}
	}
	done := version + ".1"
	m.upgradeCommit[name] = done
	finished := map[string]any{
		"phase": "Running", "currentVersion": done,
		"conditions": []any{
			map[string]any{"type": "Ready", "status": "True", "reason": "Healthy"},
			map[string]any{"type": "UpgradeInProgress", "status": "False", "reason": "UpgradeSucceeded"},
		},
	}
	return []map[string]any{backup, upgrading, finished}
}

// mockUpgradeStatus is a status while an upgrade is asked for: the phase, a
// Ready condition that is False with readyReason, and an UpgradeInProgress
// condition that is True while inProgress.
func mockUpgradeStatus(phase, readyReason, upgradeReason, message, running string, inProgress bool) map[string]any {
	upgradeStatus := "False"
	if inProgress {
		upgradeStatus = "True"
	}
	return map[string]any{
		"phase":          phase,
		"currentVersion": running,
		"conditions": []any{
			map[string]any{"type": "Ready", "status": "False", "reason": readyReason, "message": message},
			map[string]any{"type": "UpgradeInProgress", "status": upgradeStatus, "reason": upgradeReason, "message": message},
		},
	}
}

// mockDatabaseStatus is a database status for databaseStatuses: phase, and
// the Ready condition with message.
func mockDatabaseStatus(phase string, ready bool, message string) map[string]any {
	status := "False"
	if ready {
		status = "True"
	}
	return map[string]any{
		"phase":      phase,
		"conditions": []any{map[string]any{"type": "Ready", "status": status, "reason": "NotHealthy", "message": message}},
	}
}

// setState changes the mock's state under its lock, for tests that
// simulate the platform changing between steps.
func (m *mockKupeAPI) setState(f func(m *mockKupeAPI)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f(m)
}

func (m *mockKupeAPI) rotateDatabaseBinding(w http.ResponseWriter, r *http.Request, database, name string) {
	b, ok := m.databaseBindings[database+"/"+name]
	if !ok {
		mockError(w, http.StatusNotFound, "", "not found")
		return
	}
	m.databaseBindingRequests = append(m.databaseBindingRequests, mockRequest{method: r.Method, body: map[string]any{"rotate": true}})
	if refusal := m.databaseBindingRotateRefusal; refusal != nil {
		m.databaseBindingRotateRefusal = nil
		mockError(w, refusal.status, refusal.code, refusal.message)
		return
	}
	credentials, _ := b["credentials"].(map[string]any)
	if credentials["dedicated"] != true {
		mockError(w, http.StatusConflict, client.CodeCredentialsNotDedicated, "credentials are shared")
		return
	}
	token := "opaque-rotation-" + m.nextRV()
	b["rotationToken"] = token
	w.WriteHeader(http.StatusAccepted)
	mustEncodeJSON(w, map[string]any{"database": database, "binding": name, "requestedAt": token})
}

// mockPoolerOn reports whether a request's pooler turns the pooler on.
func mockPoolerOn(pooler any) bool {
	p, _ := pooler.(map[string]any)
	return p != nil && p["enabled"] == true
}
