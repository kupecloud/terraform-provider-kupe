package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

// Job is a standalone job and the status of its definition.
type Job struct {
	CreateJobRequest
	UID             string     `json:"uid"`
	Generation      int64      `json:"generation"`
	ResourceVersion string     `json:"resourceVersion"`
	CreatedAt       string     `json:"createdAt"`
	Status          *JobStatus `json:"status"`
}

type JobStatus struct {
	Phase              string      `json:"phase"`
	ObservedGeneration int64       `json:"observedGeneration"`
	CronJob            string      `json:"cronJob"`
	Conditions         []Condition `json:"conditions"`
}

type JobEnvVar struct {
	Name      string        `json:"name"`
	Value     *string       `json:"value,omitempty"`
	ValueFrom *JobValueFrom `json:"valueFrom,omitempty"`
}

type JobValueFrom struct {
	SecretKeyRef JobSecretKeyRef `json:"secretKeyRef"`
}

type JobSecretKeyRef struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

type JobSchedule struct {
	Cron     string `json:"cron"`
	TimeZone string `json:"timeZone"`
	Paused   bool   `json:"paused"`
}

// CreateJobRequest includes defaults, empty lists and the whole tags map.
type CreateJobRequest struct {
	Name               string            `json:"name"`
	Cluster            string            `json:"cluster"`
	Namespace          string            `json:"namespace"`
	Image              string            `json:"image"`
	Command            []string          `json:"command"`
	Args               []string          `json:"args"`
	Env                []JobEnvVar       `json:"env"`
	ServiceAccountName string            `json:"serviceAccountName,omitempty"`
	Resources          AppResources      `json:"resources"`
	TimeoutSeconds     int64             `json:"timeoutSeconds"`
	Retries            int64             `json:"retries"`
	AllowRunInput      bool              `json:"allowRunInput"`
	Schedule           *JobSchedule      `json:"schedule,omitempty"`
	Tags               map[string]string `json:"tags"`
}

// PatchJobRequest distinguishes omission from clearing a list or removing
// the schedule or service account with JSON null.
type PatchJobRequest struct {
	Image              *string            `json:"image,omitempty"`
	Command            *[]string          `json:"command,omitempty"`
	Args               *[]string          `json:"args,omitempty"`
	Env                *[]JobEnvVar       `json:"env,omitempty"`
	ServiceAccountName json.RawMessage    `json:"serviceAccountName,omitempty"`
	Resources          *AppResources      `json:"resources,omitempty"`
	TimeoutSeconds     *int64             `json:"timeoutSeconds,omitempty"`
	Retries            *int64             `json:"retries,omitempty"`
	AllowRunInput      *bool              `json:"allowRunInput,omitempty"`
	Schedule           json.RawMessage    `json:"schedule,omitempty"`
	Tags               *map[string]string `json:"tags,omitempty"`
}

func (c *Client) GetJob(ctx context.Context, name string) (*Job, string, error) {
	var job Job
	etag, err := c.request(ctx, http.MethodGet, c.tenantPath("jobs", name), nil, &job)
	if err != nil {
		return nil, "", err
	}
	return &job, etag, nil
}

func (c *Client) CreateJob(ctx context.Context, req CreateJobRequest) (*Job, string, error) {
	var job Job
	etag, err := c.request(ctx, http.MethodPost, c.tenantPath("jobs"), req, &job)
	if err != nil {
		return nil, "", err
	}
	return &job, etag, nil
}

func (c *Client) UpdateJob(ctx context.Context, name, etag string, req PatchJobRequest) (*Job, string, error) {
	if etag == "" {
		return nil, "", errors.New("a job ETag is required; refresh before applying")
	}
	var job Job
	newETag, err := c.requestWithETag(ctx, http.MethodPatch, c.tenantPath("jobs", name), etag, req, &job)
	if err != nil {
		return nil, "", err
	}
	return &job, newETag, nil
}

func (c *Client) DeleteJob(ctx context.Context, name string) error {
	_, err := c.request(ctx, http.MethodDelete, c.tenantPath("jobs", name), nil, nil)
	return err
}
