package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	acc "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/kupecloud/terraform-provider-kupe/internal/client"
)

const jobAddr = "kupe_job.test"
const jobUnavailableMessage = "Jobs are not enabled for this Kupe Cloud environment. Existing jobs can still be read, paused and deleted; other changes are refused. Terraform state is kept unchanged."
const jobImage = "registry.example/report@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

const jobFullSettings = `
    command = ["bin/report"]
    args = ["--verbose"]
    env = [
        {name="MODE",value="full"},
        {name="DATABASE_URL",secret_key_ref={name="reports-db",key="uri"}},
    ]
    service_account_name="report-reader"
    resources={requests={cpu="250m",memory="256Mi"},limits={cpu="2",memory="1Gi"}}
    timeout_seconds=600
    retries=2
    allow_run_input=true
    schedule={cron="0 2 * * *",time_zone="Europe/London",paused=true}
    tags={team="data"}
    timeouts={create="3m",update="4m",delete="5m"}
`

func jobConfig(mock *mockKupeAPI, settings string) string {
	return testAccProviderConfig(mock.url()) + fmt.Sprintf(`
resource "kupe_job" "test" {
    name="nightly-report"
    cluster="prod"
    namespace="reports"
    image=%q
    %s
}
`, jobImage, settings)
}

func jobFullCheck(addr string) acc.TestCheckFunc {
	checks := []acc.TestCheckFunc{}
	for key, want := range map[string]string{
		"name": "nightly-report", "cluster": "prod", "namespace": "reports", "image": jobImage,
		"command.0": "bin/report", "args.0": "--verbose",
		"env.0.name": "MODE", "env.0.value": "full", "env.1.name": "DATABASE_URL",
		"env.1.secret_key_ref.name": "reports-db", "env.1.secret_key_ref.key": "uri",
		"service_account_name": "report-reader", "resources.requests.cpu": "250m", "resources.requests.memory": "256Mi",
		"resources.limits.cpu": "2", "resources.limits.memory": "1Gi", "timeout_seconds": "600", "retries": "2",
		"allow_run_input": "true", "schedule.cron": "0 2 * * *", "schedule.time_zone": "Europe/London", "schedule.paused": "true",
		"tags.team": "data", "phase": "Ready", "cron_job": "job-nightly-report", "created_at": "2026-12-30T00:00:00Z",
	} {
		checks = append(checks, acc.TestCheckResourceAttr(addr, key, want))
	}
	return acc.ComposeAggregateTestCheckFunc(checks...)
}

func runJobSteps(t *testing.T, mock *mockKupeAPI, steps ...acc.TestStep) {
	t.Helper()
	shrinkPollInterval(t)
	acc.UnitTest(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps:                    steps,
		CheckDestroy: func(*terraform.State) error {
			mock.mu.Lock()
			defer mock.mu.Unlock()
			if len(mock.jobs) > 0 {
				return fmt.Errorf("%d jobs left after destroy", len(mock.jobs))
			}
			return nil
		},
	})
}

func jobWrites(t *testing.T, mock *mockKupeAPI, method string, want ...string) {
	t.Helper()
	mock.mu.Lock()
	defer mock.mu.Unlock()
	var writes []mockRequest
	for _, req := range mock.jobRequests {
		if req.method == method {
			writes = append(writes, req)
		}
	}
	if len(writes) != len(want) {
		t.Fatalf("%s: got %d writes, want %d: %+v", method, len(writes), len(want), writes)
	}
	for i, req := range writes {
		if method == http.MethodPatch && req.ifMatch == "" {
			t.Fatal("PATCH without If-Match")
		}
		var expected map[string]any
		if err := json.Unmarshal([]byte(want[i]), &expected); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(req.body, expected) {
			t.Errorf("%s %d: got %#v, want %#v", method, i, req.body, expected)
		}
	}
}

func TestAccJob_basic(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	runJobSteps(t, mock, acc.TestStep{Config: jobConfig(mock, ""), Check: acc.ComposeAggregateTestCheckFunc(
		acc.TestCheckResourceAttr(jobAddr, "phase", "Ready"),
		acc.TestCheckResourceAttr(jobAddr, "command.#", "0"), acc.TestCheckResourceAttr(jobAddr, "args.#", "0"),
		acc.TestCheckResourceAttr(jobAddr, "env.#", "0"), acc.TestCheckResourceAttr(jobAddr, "tags.%", "0"),
		acc.TestCheckResourceAttr(jobAddr, "timeout_seconds", "3600"), acc.TestCheckResourceAttr(jobAddr, "retries", "0"),
		acc.TestCheckResourceAttr(jobAddr, "allow_run_input", "false"),
		acc.TestCheckNoResourceAttr(jobAddr, "service_account_name"), acc.TestCheckNoResourceAttr(jobAddr, "schedule"),
	)})
	jobWrites(t, mock, http.MethodPost, `{"name":"nightly-report","cluster":"prod","namespace":"reports","image":"`+jobImage+`",
        "command":[],"args":[],"env":[],"resources":{"requests":{"cpu":"50m","memory":"64Mi"},"limits":{"cpu":"1","memory":"512Mi"}},
        "timeoutSeconds":3600,"retries":0,"allowRunInput":false,"tags":{}}`)
}

func TestAccJob_full(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	runJobSteps(t, mock, acc.TestStep{Config: jobConfig(mock, jobFullSettings), Check: acc.ComposeAggregateTestCheckFunc(
		jobFullCheck(jobAddr),
		acc.TestCheckResourceAttrSet(jobAddr, "etag"),
		acc.TestCheckResourceAttr(jobAddr, "timeouts.create", "3m"),
		acc.TestCheckResourceAttr(jobAddr, "timeouts.update", "4m"),
		acc.TestCheckResourceAttr(jobAddr, "timeouts.delete", "5m"),
	)})
	jobWrites(t, mock, http.MethodPost, `{"name":"nightly-report","cluster":"prod","namespace":"reports","image":"`+jobImage+`",
        "command":["bin/report"],"args":["--verbose"],"env":[{"name":"MODE","value":"full"},{"name":"DATABASE_URL","valueFrom":{"secretKeyRef":{"name":"reports-db","key":"uri"}}}],
        "serviceAccountName":"report-reader","resources":{"requests":{"cpu":"250m","memory":"256Mi"},"limits":{"cpu":"2","memory":"1Gi"}},
        "timeoutSeconds":600,"retries":2,"allowRunInput":true,"schedule":{"cron":"0 2 * * *","timeZone":"Europe/London","paused":true},"tags":{"team":"data"}}`)
}

func jobAction(action plancheck.ResourceActionType) acc.ConfigPlanChecks {
	return acc.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(jobAddr, action)}}
}

func TestAccJob_update(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	settings := ""
	steps := []acc.TestStep{{Config: jobConfig(mock, settings)}}
	var patches []string
	for _, change := range []struct{ setting, body string }{
		{`command=["bin/report"]`, `{"command":["bin/report"]}`},
		{`args=["--verbose"]`, `{"args":["--verbose"]}`},
		{`env=[{name="MODE",value=""}]`, `{"env":[{"name":"MODE","value":""}]}`},
		{`service_account_name="report-reader"`, `{"serviceAccountName":"report-reader"}`},
		{`resources={requests={cpu="250m"}}`, `{"resources":{"requests":{"cpu":"250m","memory":"64Mi"},"limits":{"cpu":"1","memory":"512Mi"}}}`},
		{`timeout_seconds=600`, `{"timeoutSeconds":600}`},
		{`retries=2`, `{"retries":2}`},
		{`allow_run_input=true`, `{"allowRunInput":true}`},
		{`schedule={cron="0 2 * * *"}`, `{"schedule":{"cron":"0 2 * * *","timeZone":"UTC","paused":false}}`},
		{`tags={team="data"}`, `{"tags":{"team":"data"}}`},
	} {
		settings += change.setting + "\n"
		steps = append(steps, acc.TestStep{Config: jobConfig(mock, settings), ConfigPlanChecks: jobAction(plancheck.ResourceActionUpdate)})
		patches = append(patches, change.body)
	}
	image := strings.Replace(jobImage, "report", "report-v2", 1)
	steps = append(steps, acc.TestStep{Config: strings.Replace(jobConfig(mock, settings), jobImage, image, 1), ConfigPlanChecks: jobAction(plancheck.ResourceActionUpdate)})
	patches = append(patches, `{"image":"`+image+`"}`)
	runJobSteps(t, mock, steps...)
	jobWrites(t, mock, http.MethodPatch, patches...)
}

func TestAccJob_replace(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	config := jobConfig(mock, "")
	steps := []acc.TestStep{{Config: config}}
	for _, field := range []string{"nightly-report", "prod", "reports"} {
		config = strings.Replace(config, field, field+"-new", 1)
		steps = append(steps, acc.TestStep{Config: config, ConfigPlanChecks: jobAction(plancheck.ResourceActionDestroyBeforeCreate)})
	}
	runJobSteps(t, mock, steps...)
	jobWrites(t, mock, http.MethodPatch)
	jobWrites(t, mock, http.MethodDelete, "null", "null", "null", "null")
}

func TestAccJob_clear(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	runJobSteps(t, mock,
		acc.TestStep{Config: jobConfig(mock, jobFullSettings)},
		acc.TestStep{Config: jobConfig(mock, strings.Replace(jobFullSettings, "full", "quick", 1))},
		acc.TestStep{Config: jobConfig(mock, "")},
	)
	jobWrites(t, mock, http.MethodPatch,
		`{"env":[{"name":"MODE","value":"quick"},{"name":"DATABASE_URL","valueFrom":{"secretKeyRef":{"name":"reports-db","key":"uri"}}}]}`,
		`{"command":[],"args":[],"env":[],"serviceAccountName":null,"schedule":null,"resources":{"requests":{"cpu":"50m","memory":"64Mi"},"limits":{"cpu":"1","memory":"512Mi"}},"timeoutSeconds":3600,"retries":0,"allowRunInput":false,"tags":{}}`)
}

func TestAccJob_import(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	config := jobConfig(mock, `schedule={cron="0 2 * * *"}`)
	runJobSteps(t, mock,
		acc.TestStep{Config: config, Check: acc.ComposeAggregateTestCheckFunc(
			acc.TestCheckResourceAttr(jobAddr, "schedule.time_zone", "UTC"),
			acc.TestCheckResourceAttr(jobAddr, "schedule.paused", "false"),
		)},
		acc.TestStep{ResourceName: jobAddr, ImportState: true, ImportStateId: "nightly-report", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "name"},
		acc.TestStep{Config: config, PlanOnly: true},
	)
	jobWrites(t, mock, http.MethodPatch)
}

func TestAccJob_disappears(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	config := jobConfig(mock, "")
	runJobSteps(t, mock,
		acc.TestStep{Config: config},
		acc.TestStep{Config: config, PreConfig: func() { mock.setState(func(m *mockKupeAPI) { delete(m.jobs, "nightly-report") }) },
			ConfigPlanChecks: jobAction(plancheck.ResourceActionCreate)},
	)
	jobWrites(t, mock, http.MethodDelete, "null")
}

func TestAccJob_tagsOnly(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	runJobSteps(t, mock,
		acc.TestStep{Config: jobConfig(mock, "")},
		acc.TestStep{Config: jobConfig(mock, `tags={team="data"}`), PreConfig: func() {
			mock.setState(func(m *mockKupeAPI) {
				m.jobStatuses = []client.JobStatus{mockJobStatus("Pending", 0, 0)}
			})
		}, Check: acc.TestCheckResourceAttr(jobAddr, "phase", "Pending")},
	)
	jobWrites(t, mock, http.MethodPatch, `{"tags":{"team":"data"}}`)
}

func TestAccJob_wait(t *testing.T) {
	t.Run("old failures and stale readiness wait", func(t *testing.T) {
		mock := newMockKupeAPI()
		defer mock.close()
		mock.setState(func(m *mockKupeAPI) {
			m.jobStatuses = []client.JobStatus{
				mockJobStatus("Failed", 0, 0), mockJobStatus("Ready", 0, 1), mockJobStatus("Ready", 1, 1),
			}
		})
		runJobSteps(t, mock, acc.TestStep{Config: jobConfig(mock, ""), Check: func(*terraform.State) error {
			mock.mu.Lock()
			defer mock.mu.Unlock()
			if len(mock.jobStatuses) != 1 {
				return fmt.Errorf("returned before current generation was ready")
			}
			return nil
		}})
	})
	t.Run("current failure taints the job", func(t *testing.T) {
		mock := newMockKupeAPI()
		defer mock.close()
		old := jobFailureGrace
		jobFailureGrace = 0
		t.Cleanup(func() { jobFailureGrace = old })
		failed := mockJobStatus("Failed", 0, 1)
		failed.Conditions[0].Message = `namespace "reports" does not exist in the cluster; create it and the job is applied`
		mock.setState(func(m *mockKupeAPI) { m.jobStatuses = []client.JobStatus{failed} })
		config := jobConfig(mock, `timeouts={create="2s"}`)
		runJobSteps(t, mock,
			acc.TestStep{Config: config, ExpectError: regexp.MustCompile(`(?s)job failed.*` +
				wrappedText(`Job "nightly-report" is Failed, so the create did not complete.`) + `.*` +
				wrappedText("Status message: "+failed.Conditions[0].Message) + `.*marked tainted`)},
			acc.TestStep{Config: config, PreConfig: func() { mock.setState(func(m *mockKupeAPI) { m.jobStatuses = nil }) },
				ConfigPlanChecks: jobAction(plancheck.ResourceActionDestroyBeforeCreate)},
		)
	})
	t.Run("timeout", func(t *testing.T) {
		mock := newMockKupeAPI()
		defer mock.close()
		mock.setState(func(m *mockKupeAPI) { m.jobStatuses = []client.JobStatus{mockJobStatus("Pending", 0, 0)} })
		runJobSteps(t, mock, acc.TestStep{Config: jobConfig(mock, `timeouts={create="1s"}`), ExpectError: regexp.MustCompile(`job create timed out while Pending`)})
		jobWrites(t, mock, http.MethodDelete, "null")
	})
}

func TestJobFailureGrace(t *testing.T) {
	job := &client.Job{Generation: 2, Status: &client.JobStatus{Phase: "Failed", ObservedGeneration: 1, Conditions: []client.Condition{{Type: "Ready", ObservedGeneration: 2}}}}
	if grace, failed := jobKind.ready.failed(job); !failed || grace != 30*time.Second {
		t.Fatalf("failure %t with grace %s", failed, grace)
	}
	job.Status.Conditions[0].ObservedGeneration = 1
	if _, failed := jobKind.ready.failed(job); failed {
		t.Fatal("old failure ended the wait")
	}
	job.Status.Phase = "Terminating"
	if grace, failed := jobKind.ready.failed(job); !failed || grace != 0 {
		t.Fatal("termination must fail immediately")
	}
}

func TestAccJob_unavailable(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	config := jobConfig(mock, `schedule={cron="0 2 * * *"}`)
	unavailable := regexp.MustCompile(wrappedText(jobUnavailableMessage))
	runJobSteps(t, mock,
		acc.TestStep{Config: config},
		acc.TestStep{Config: config, PreConfig: func() { mock.setState(func(m *mockKupeAPI) { m.jobsDisabled = true }) }, PlanOnly: true},
		acc.TestStep{Config: jobConfig(mock, `schedule={cron="0 2 * * *",paused=true}`)},
		acc.TestStep{Config: config, ExpectError: unavailable},
		acc.TestStep{Config: config, PreConfig: func() { mock.setState(func(m *mockKupeAPI) { m.jobReadsUnavailable = true }) }, ExpectError: unavailable},
		acc.TestStep{Config: jobConfig(mock, `schedule={cron="0 2 * * *",paused=true}`), PreConfig: func() { mock.setState(func(m *mockKupeAPI) { m.jobReadsUnavailable = false }) }, PlanOnly: true},
	)
	jobWrites(t, mock, http.MethodPatch, `{"schedule":{"paused":true}}`)
	jobWrites(t, mock, http.MethodDelete, "null")
	runJobSteps(t, mock, acc.TestStep{Config: config, ExpectError: unavailable})
}

func TestAccJob_staleETag(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(map[string]any)
		want    int
		failure *regexp.Regexp
	}{
		{"replacement with same settings", func(job map[string]any) { job["uid"] = "replacement" }, 1, regexp.MustCompile(wrappedText("Run terraform plan again"))},
		{"replacement on another cluster", func(job map[string]any) { job["uid"] = "replacement"; job["cluster"] = "other" }, 1, regexp.MustCompile(wrappedText("Run terraform plan again"))},
		{"same settings", func(job map[string]any) { job["generation"] = int64(2) }, 2, nil},
		{"different settings", func(job map[string]any) { job["generation"] = int64(2); job["allowRunInput"] = true }, 1, regexp.MustCompile(`job changed outside this apply`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newMockKupeAPI()
			defer mock.close()
			runJobSteps(t, mock,
				acc.TestStep{Config: jobConfig(mock, "")},
				acc.TestStep{Config: jobConfig(mock, "retries=2"), PreConfig: func() { mock.setState(func(m *mockKupeAPI) { m.jobBeforePatch = tc.change }) }, ExpectError: tc.failure},
			)
			patches := make([]string, tc.want)
			for i := range patches {
				patches[i] = `{"retries":2}`
			}
			jobWrites(t, mock, http.MethodPatch, patches...)
		})
	}
}

func TestAccJob_replacedWhileWaiting(t *testing.T) {
	replace := func(job map[string]any) { job["uid"] = "replacement" }
	diagnostic := regexp.MustCompile(wrappedText("Run terraform plan again"))
	t.Run("create", func(t *testing.T) {
		mock := newMockKupeAPI()
		defer mock.close()
		mock.setState(func(m *mockKupeAPI) { m.jobBeforeRead = replace })
		runJobSteps(t, mock, acc.TestStep{Config: jobConfig(mock, `timeouts={create="2s"}`), ExpectError: diagnostic})
	})
	t.Run("update", func(t *testing.T) {
		mock := newMockKupeAPI()
		defer mock.close()
		runJobSteps(t, mock,
			acc.TestStep{Config: jobConfig(mock, "")},
			acc.TestStep{
				Config: jobConfig(mock, "retries=2"),
				PreConfig: func() {
					mock.setState(func(m *mockKupeAPI) {
						m.jobBeforePatch = func(map[string]any) { m.jobBeforeRead = replace }
					})
				},
				ExpectError: diagnostic,
			},
		)
		jobWrites(t, mock, http.MethodPatch, `{"retries":2}`)
	})
}

func TestAccJob_pauseAfterAddingSchedule(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	runJobSteps(t, mock,
		acc.TestStep{Config: jobConfig(mock, "")},
		acc.TestStep{Config: jobConfig(mock, `schedule={cron="0 2 * * *",time_zone="Europe/London"}`)},
		acc.TestStep{Config: jobConfig(mock, `schedule={cron="0 2 * * *",time_zone="Europe/London",paused=true}`), Check: acc.ComposeAggregateTestCheckFunc(
			acc.TestCheckResourceAttr(jobAddr, "schedule.cron", "0 2 * * *"),
			acc.TestCheckResourceAttr(jobAddr, "schedule.time_zone", "Europe/London"),
			acc.TestCheckResourceAttr(jobAddr, "schedule.paused", "true"),
		)},
	)
	jobWrites(t, mock, http.MethodPatch, `{"schedule":{"cron":"0 2 * * *","timeZone":"Europe/London","paused":false}}`, `{"schedule":{"paused":true}}`)
}

func TestAccJob_validation(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	var steps []acc.TestStep
	for _, tc := range []struct{ settings, message string }{
		{`env=[{name="MODE"}]`, "Choose one value source"},
		{`env=[{name="MODE",value="",secret_key_ref={name="reports-db",key="uri"}}]`, "Choose one value source"},
		{`env=[{name="MODE",value="a"},{name="MODE",value="b"}]`, "Invalid environment variable"},
		{`env=[{name="KUPE_RUN_INPUT",value="a"}]`, "Reserved variable"},
		{`env=[null]`, "Invalid nested entry"},
		{`resources={requests={cpu="1"},limits={cpu="999m"}}`, "Limit below request"},
		{`resources={requests={memory="1Gi"}}`, "Limit below request"},
		{`service_account_name=""`, "service_account_name"},
		{`retries=4`, "retries"},
		{`timeout_seconds=59`, "timeout_seconds"},
		{`args=[null]`, "Invalid argument"},
	} {
		steps = append(steps, acc.TestStep{Config: jobConfig(mock, tc.settings), ExpectError: regexp.MustCompile(tc.message)})
	}
	steps = append(steps, acc.TestStep{Config: strings.Replace(jobConfig(mock, ""), jobImage, "registry.example/report:latest", 1), ExpectError: regexp.MustCompile(`image must include a registry host`)})
	runJobSteps(t, mock, steps...)
	jobWrites(t, mock, http.MethodPost)
}

func TestJobCreateFieldsMatchSchema(t *testing.T) {
	var source resource.SchemaResponse
	(&JobResource{}).Schema(context.Background(), resource.SchemaRequest{}, &source)
	attrs := source.Schema.Attributes
	for _, name := range []string{"phase", "cron_job", "created_at", "etag", "timeouts"} {
		delete(attrs, name)
	}
	fields := reflect.TypeFor[client.CreateJobRequest]()
	for i := range fields.NumField() {
		name := strings.Split(fields.Field(i).Tag.Get("json"), ",")[0]
		attr := strings.ToLower(regexp.MustCompile(`[A-Z]`).ReplaceAllString(name, "_$0"))
		if attrs[attr] == nil {
			t.Errorf("no attribute for %s", name)
		}
		delete(attrs, attr)
	}
	if len(attrs) > 0 {
		t.Errorf("schema attributes without a create field: %v", attrs)
	}
}

func TestMockJobPauseWithoutSchedule(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	job := map[string]any{"uid": "job-uid", "generation": int64(1), "schedule": (*client.JobSchedule)(nil)}
	mock.jobs["nightly-report"] = job
	request := httptest.NewRequest(http.MethodPatch, mockJobsPath+"/nightly-report", strings.NewReader(`{"schedule":{"paused":true}}`))
	request.Header.Set("If-Match", mockTaggedETag("job-uid", 1, nil))
	response := httptest.NewRecorder()
	mock.handler(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("got %d, want 400", response.Code)
	}
}

func TestMockJobUnknownFields(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	for _, body := range []string{`{"other":1}`, `{"env":[{"name":"MODE","other":1}]}`, `{"schedule":{"other":1}}`} {
		request := httptest.NewRequest(http.MethodPost, mockJobsPath, strings.NewReader(body))
		response := httptest.NewRecorder()
		mock.handler(response, request)
		if response.Code != http.StatusBadRequest {
			t.Errorf("accepted %s", body)
		}
	}
}
