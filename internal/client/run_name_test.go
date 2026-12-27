package client

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type runNameTestTransport func(*http.Request) (*http.Response, error)

func (f runNameTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestRunNameRequests(t *testing.T) {
	const (
		basePath = "/api/v1/tenants/my%20tenant/run-names"
		name     = "shop %"
		itemPath = basePath + "/shop%20%25"
		claim    = `{"name":"shop %","hostname":"shop.kupe.run","cluster":"west","phase":"InUse","usedBy":[{"kind":"HTTPRoute","namespace":"web","name":"shop"}],"createdAt":"2026-12-22T12:00:00Z"}`
		refusal  = `{"error":"conflict","code":"run_name_in_use","message":"Detach the hostname before retrying.","usedBy":[{"kind":"HTTPRoute","namespace":"web","name":"shop"}]}`
	)
	tests := []struct {
		method, path, body string
		status             int
		response           string
	}{
		{http.MethodPost, basePath, `{"name":"shop %","cluster":"west"}`, http.StatusCreated, claim},
		{http.MethodPost, basePath, `{"name":"shop %","cluster":"west"}`, http.StatusOK, claim},
		{http.MethodGet, itemPath, "", http.StatusOK, claim},
		{http.MethodPatch, itemPath, `{"cluster":"west"}`, http.StatusOK, claim},
		{http.MethodDelete, itemPath, "", http.StatusAccepted, ""},
		{http.MethodDelete, itemPath, "", http.StatusConflict, refusal},
		{http.MethodDelete, itemPath, "", http.StatusNotFound, `{"error":"name missing"}`},
	}
	for _, tc := range tests {
		t.Run(tc.method+"_"+http.StatusText(tc.status), func(t *testing.T) {
			calls := 0
			c := New("https://example.test", "my tenant", "test-token")
			c.httpClient.Transport = runNameTestTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != tc.method || req.URL.EscapedPath() != tc.path || req.Header.Get("If-Match") != "" {
					t.Errorf("unexpected request %s %s, If-Match %q", req.Method, req.URL.EscapedPath(), req.Header.Get("If-Match"))
				}
				var body []byte
				if req.Body != nil {
					var err error
					body, err = io.ReadAll(req.Body)
					_ = req.Body.Close()
					if err != nil {
						t.Fatal(err)
					}
				}
				if string(body) != tc.body {
					t.Errorf("body = %q, want %q", body, tc.body)
				}
				header := make(http.Header)
				header.Set("ETag", `"revision"`)
				return &http.Response{
					StatusCode: tc.status,
					Header:     header,
					Body:       io.NopCloser(strings.NewReader(tc.response)),
				}, nil
			})

			var result *RunName
			var err error
			switch tc.method {
			case http.MethodPost:
				result, err = c.ClaimRunName(t.Context(), name, "west")
			case http.MethodGet:
				result, err = c.GetRunName(t.Context(), name)
			case http.MethodPatch:
				result, err = c.UpdateRunName(t.Context(), name, "west")
			case http.MethodDelete:
				err = c.ReleaseRunName(t.Context(), name)
			}
			if calls != 1 {
				t.Fatalf("got %d HTTP requests, want 1", calls)
			}
			wantUse := RunNameUse{Kind: "HTTPRoute", Namespace: "web", Name: "shop"}
			switch tc.status {
			case http.StatusNotFound:
				if !IsNotFound(err) {
					t.Fatalf("expected not found, got %v", err)
				}
			case http.StatusConflict:
				var apiErr *APIError
				if !errors.As(err, &apiErr) || apiErr.Code != CodeRunNameInUse || apiErr.Message != "Detach the hostname before retrying." ||
					len(apiErr.UsedBy) != 1 || apiErr.UsedBy[0] != wantUse {
					t.Fatalf("unexpected refusal: %#v (%v)", apiErr, err)
				}
			case http.StatusAccepted:
				if err != nil {
					t.Fatal(err)
				}
			default:
				if err != nil || result == nil || result.Name != name || result.Hostname != "shop.kupe.run" ||
					result.Cluster != "west" || result.Phase != "InUse" || result.CreatedAt != "2026-12-22T12:00:00Z" ||
					len(result.UsedBy) != 1 || result.UsedBy[0] != wantUse {
					t.Fatalf("unexpected claim: %#v (%v)", result, err)
				}
			}
		})
	}
}

func TestRunNameClaimLeavesRetriesToCaller(t *testing.T) {
	c := New("http://example.test", "acme", "test-token")
	var noRetry bool
	c.httpClient.Transport = runNameTestTransport(func(req *http.Request) (*http.Response, error) {
		noRetry, _ = req.Context().Value(noRetryContextKey{}).(bool)
		if req.Body != nil {
			_ = req.Body.Close()
		}
		header := make(http.Header)
		header.Set("Retry-After", "10")
		return &http.Response{
			StatusCode: http.StatusServiceUnavailable,
			Header:     header,
			Body:       io.NopCloser(strings.NewReader(`{"code":"run_name_busy","message":"Retry the claim."}`)),
		}, nil
	})
	_, err := c.ClaimRunName(t.Context(), "shop", "west")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != CodeRunNameBusy || apiErr.RetryAfter != "10" {
		t.Fatalf("expected busy with Retry-After, got %#v (%v)", apiErr, err)
	}
	if !noRetry {
		t.Fatal("claim was not marked to skip transport retries")
	}
}
