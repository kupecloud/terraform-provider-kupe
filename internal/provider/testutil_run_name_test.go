package provider

import (
	"net/http"
	"slices"
	"strings"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

const (
	mockRunNamesPath   = "/api/v1/tenants/acme/run-names"
	mockRunNameInUse   = "Detach the hostname before retrying."
	mockRunNameCreated = "2026-12-22T12:00:00Z"
)

type mockRunNameState struct {
	runNames               map[string]*client.RunName
	runNameRequests        []mockRequest
	runNameClaimErrors     []mockRefusal
	runNamePatchResult     *client.RunName
	runNameMissingOnDelete bool
	runNameUseOnWrites     string
	runNameUseRemaining    int
}

func (m *mockKupeAPI) serveRunNames(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.Method == http.MethodPost || r.Method == http.MethodPatch {
		mustDecodeJSON(r, &body)
	}
	m.runNameRequests = append(m.runNameRequests, mockRequest{r.Method, r.Header.Get("If-Match"), body})
	if r.Method == http.MethodPost && r.URL.Path == mockRunNamesPath {
		if len(m.runNameClaimErrors) > 0 {
			refusal := m.runNameClaimErrors[0]
			m.runNameClaimErrors = m.runNameClaimErrors[1:]
			mockError(w, refusal.status, refusal.code, refusal.message)
			return
		}
		name := body["name"].(string)
		cluster := body["cluster"].(string)
		if existing := m.runNames[name]; existing != nil && existing.Cluster == cluster {
			existing.Phase = "Bound"
			mustEncodeJSON(w, existing)
			return
		}
		claim := &client.RunName{
			Name: name, Cluster: cluster, Hostname: name + ".kupe.run",
			Phase: "Bound", CreatedAt: mockRunNameCreated,
		}
		m.runNames[name] = claim
		w.WriteHeader(http.StatusCreated)
		mustEncodeJSON(w, claim)
		return
	}

	name := strings.TrimPrefix(r.URL.Path, mockRunNamesPath+"/")
	claim := m.runNames[name]
	if claim == nil {
		mockNotFound(w, "run name", name)
		return
	}
	if r.Method == m.runNameUseOnWrites && m.runNameUseRemaining != 0 {
		if m.runNameUseRemaining > 0 {
			m.runNameUseRemaining--
		}
		mockRunNameUseRefusal(w, []client.RunNameUse{{Kind: "HTTPRoute", Namespace: "web", Name: "shop"}})
		return
	}
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("ETag", `"run-name"`)
		mustEncodeJSON(w, claim)
	case http.MethodPatch:
		if r.Header.Get("If-Match") != "" {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		claim.Cluster = body["cluster"].(string)
		if result := m.runNamePatchResult; result != nil {
			claim.Phase, claim.UsedBy = result.Phase, result.UsedBy
		}
		mustEncodeJSON(w, claim)
	case http.MethodDelete:
		if m.runNameMissingOnDelete {
			delete(m.runNames, name)
			mockNotFound(w, "run name", name)
			return
		}
		for _, env := range m.appEnvironments {
			if slices.Contains(env.Domains, claim.Hostname) {
				mockRunNameUseRefusal(w, []client.RunNameUse{{Kind: "HTTPRoute", Namespace: "web", Name: "shop"}})
				return
			}
		}
		claim.Phase = "Released"
		w.WriteHeader(http.StatusAccepted)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func mockRunNameUseRefusal(w http.ResponseWriter, usedBy []client.RunNameUse) {
	w.WriteHeader(http.StatusConflict)
	mustEncodeJSON(w, map[string]any{
		"error": mockRunNameInUse, "message": mockRunNameInUse, "code": "run_name_in_use", "usedBy": usedBy,
	})
}

func (m *mockKupeAPI) runNameWrites() []mockRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	var writes []mockRequest
	for _, request := range m.runNameRequests {
		if request.method != http.MethodGet {
			writes = append(writes, request)
		}
	}
	return writes
}
