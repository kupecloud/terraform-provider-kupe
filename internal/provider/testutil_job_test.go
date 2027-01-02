package provider

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strings"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

const mockJobsPath = "/api/v1/tenants/acme/jobs"

type mockJobState struct {
	jobs                map[string]map[string]any
	jobsDisabled        bool
	jobReadsUnavailable bool
	jobRequests         []mockRequest
	jobStatuses         []client.JobStatus
	jobBeforePatch      func(map[string]any)
	jobBeforeRead       func(map[string]any)
}

func (m *mockKupeAPI) serveJobs(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, mockJobsPath+"/")
	if r.URL.Path == mockJobsPath && r.Method == http.MethodPost {
		if m.jobsDisabled {
			mockJobsUnavailable(w)
			return
		}
		m.createJob(w, r)
		return
	}
	if name == "" || strings.Contains(name, "/") {
		http.NotFound(w, r)
		return
	}
	if m.jobReadsUnavailable && r.Method == http.MethodGet {
		mockJobsUnavailable(w)
		return
	}
	job := m.jobs[name]
	if job == nil {
		mockNotFound(w, "job", name)
		return
	}
	switch r.Method {
	case http.MethodGet:
		if m.jobBeforeRead != nil {
			m.jobBeforeRead(job)
			m.jobBeforeRead = nil
		}
		m.jobRequests = append(m.jobRequests, mockRequest{method: r.Method})
		if len(m.jobStatuses) > 0 {
			job["status"] = m.jobStatuses[0]
			if len(m.jobStatuses) > 1 {
				m.jobStatuses = m.jobStatuses[1:]
			}
		} else {
			job["status"] = mockJobStatus("Ready", job["generation"].(int64), job["generation"].(int64))
		}
	case http.MethodPatch:
		if !m.patchJob(w, r, job) {
			return
		}
	case http.MethodDelete:
		m.jobRequests = append(m.jobRequests, mockRequest{method: r.Method})
		delete(m.jobs, name)
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("ETag", mockTaggedETag(job["uid"].(string), job["generation"], job["tags"]))
	mustEncodeJSON(w, job)
}

func mockJobsUnavailable(w http.ResponseWriter) {
	mockError(w, http.StatusNotFound, client.CodeJobsUnavailable, "jobs are unavailable")
}

func mockJobStatus(phase string, observed, ready int64) client.JobStatus {
	return client.JobStatus{
		Phase: phase, ObservedGeneration: observed, CronJob: "job-nightly-report",
		Conditions: []client.Condition{{Type: "Ready", ObservedGeneration: ready}},
	}
}

// Decode into the wire types to reject unknown fields, including nested
// ones, and retain the actual JSON for the request assertions.
func mockJobBody(w http.ResponseWriter, r *http.Request, destination any) map[string]any {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		mockError(w, http.StatusBadRequest, "", err.Error())
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		mockError(w, http.StatusBadRequest, "", err.Error())
		return nil
	}
	var body map[string]any
	if err := json.Unmarshal(data, &body); err != nil {
		mockError(w, http.StatusBadRequest, "", err.Error())
		return nil
	}
	return body
}

func (m *mockKupeAPI) createJob(w http.ResponseWriter, r *http.Request) {
	var req client.CreateJobRequest
	body := mockJobBody(w, r, &req)
	if body == nil {
		return
	}
	m.jobRequests = append(m.jobRequests, mockRequest{method: r.Method, body: body})
	if m.jobs[req.Name] != nil {
		mockError(w, http.StatusConflict, "", "job already exists")
		return
	}
	job := maps.Clone(body)
	job["uid"] = "uid-" + m.nextRV()
	job["resourceVersion"] = m.nextRV()
	job["generation"] = int64(1)
	job["createdAt"] = "2026-12-30T00:00:00Z"
	job["status"] = client.JobStatus{Phase: "Pending", Conditions: []client.Condition{}}
	job["serviceAccountName"] = req.ServiceAccountName
	job["schedule"] = req.Schedule
	job["platformTags"] = map[string]string{}
	m.jobs[req.Name] = job
	w.Header().Set("ETag", mockTaggedETag(job["uid"].(string), job["generation"], job["tags"]))
	w.WriteHeader(http.StatusCreated)
	mustEncodeJSON(w, job)
}

func (m *mockKupeAPI) patchJob(w http.ResponseWriter, r *http.Request, job map[string]any) bool {
	var req struct {
		client.PatchJobRequest
		Schedule           *client.JobSchedule `json:"schedule"`
		ServiceAccountName *string             `json:"serviceAccountName"`
	}
	body := mockJobBody(w, r, &req)
	if body == nil {
		return false
	}
	if m.jobsDisabled && !mockJobCleanup(body) {
		mockJobsUnavailable(w)
		return false
	}
	match := r.Header.Get("If-Match")
	m.jobRequests = append(m.jobRequests, mockRequest{method: r.Method, ifMatch: match, body: body})
	if m.jobBeforePatch != nil {
		m.jobBeforePatch(job)
		m.jobBeforePatch = nil
	}
	if match != mockTaggedETag(job["uid"].(string), job["generation"], job["tags"]) {
		mockError(w, http.StatusPreconditionFailed, "precondition_failed", "the job changed")
		return false
	}
	if schedule, ok := body["schedule"].(map[string]any); ok && len(schedule) == 1 && schedule["paused"] == true {
		previous, ok := job["schedule"].(*client.JobSchedule)
		if !ok || previous == nil {
			mockError(w, http.StatusBadRequest, "", "schedule.cron is required")
			return false
		}
		req.Schedule.Cron = previous.Cron
		req.Schedule.TimeZone = previous.TimeZone
	}
	for key, value := range body {
		if key == "serviceAccountName" && value == nil {
			value = ""
		}
		if key == "schedule" {
			value = req.Schedule
		}
		job[key] = value
	}
	if _, tagged := body["tags"]; !tagged || len(body) > 1 {
		job["generation"] = job["generation"].(int64) + 1
		job["status"] = client.JobStatus{Phase: "Pending", Conditions: []client.Condition{}}
	}
	job["resourceVersion"] = m.nextRV()
	return true
}

func mockJobCleanup(body map[string]any) bool {
	for key, value := range body {
		if key == "tags" {
			continue
		}
		schedule, ok := value.(map[string]any)
		if key != "schedule" || !ok || len(schedule) != 1 || schedule["paused"] != true {
			return false
		}
	}
	return true
}
