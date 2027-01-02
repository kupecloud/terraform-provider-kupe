package client

import (
	"context"
	"net/http"
	"testing"
)

func TestJobRequests(t *testing.T) {
	mock := newMockAPI()
	defer mock.close()
	const path = "/api/v1/tenants/acme/jobs"
	const item = path + "/nightly-report"
	response := map[string]any{
		"name": "nightly-report", "generation": 2, "serviceAccountName": "", "schedule": nil,
		"status": map[string]any{"phase": "Failed", "observedGeneration": 1, "cronJob": "job-nightly-report",
			"conditions": []map[string]any{{"type": "Ready", "message": "missing namespace", "observedGeneration": 2}}},
	}
	mock.onJSON("POST", path, http.StatusCreated, response)
	mock.onJSON("GET", item, http.StatusOK, response)
	mock.onJSON("PATCH", item, http.StatusOK, response)
	mock.on("DELETE", item, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	c := mock.client("acme")
	ctx := context.Background()
	job, etag, err := c.CreateJob(ctx, CreateJobRequest{Name: "nightly-report"})
	if err != nil || job.Name != "nightly-report" || etag != `"12345"` {
		t.Fatalf("create: %+v %q %v", job, etag, err)
	}
	job, etag, err = c.GetJob(ctx, "nightly-report")
	if err != nil || etag != `"12345"` || job.Status.ObservedGeneration != 1 || job.Status.Conditions[0].ObservedGeneration != 2 {
		t.Fatalf("read: %+v %q %v", job, etag, err)
	}
	_, _, err = c.UpdateJob(ctx, "nightly-report", etag, PatchJobRequest{Retries: new(int64(0))})
	if err != nil {
		t.Fatal(err)
	}
	if req := mock.lastRequest(); req.Header.Get("If-Match") != etag || req.Body != `{"retries":0}` {
		t.Fatalf("patch: %+v", req)
	}
	if _, _, err := c.UpdateJob(ctx, "nightly-report", "", PatchJobRequest{}); err == nil || len(mock.requests) != 3 {
		t.Fatal("PATCH without an ETag must fail before sending")
	}
	if err := c.DeleteJob(ctx, "nightly-report"); err != nil {
		t.Fatal(err)
	}
}

func TestJobNotFound(t *testing.T) {
	mock := newMockAPI()
	defer mock.close()
	c := mock.client("acme")
	_, _, err := c.GetJob(context.Background(), "missing")
	if !IsNotFound(err) {
		t.Fatalf("plain 404: %v", err)
	}
	mock.onJSON("GET", "/api/v1/tenants/acme/jobs/disabled", http.StatusNotFound, map[string]string{"code": CodeJobsUnavailable, "message": "jobs unavailable"})
	_, _, err = c.GetJob(context.Background(), "disabled")
	if err == nil || IsNotFound(err) {
		t.Fatalf("disabled jobs: %v", err)
	}
}
