// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// pipelines_test.go contains unit tests for GitLab pipeline listing operations.
// Tests use httptest to mock the GitLab Pipelines API.
package pipelines

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// pathProjectPipelines identifies the path project pipelines constant used by this package.
	pathProjectPipelines = "/api/v4/projects/42/pipelines"
	// statusSuccess identifies the status success constant used by this package.
	statusSuccess = "success"
	// fmtOutStatusWant identifies the fmt out status want constant used by this package.
	fmtOutStatusWant = "out.Status = %q, want %q"
	// msgErrEmptyProjectID identifies the msg err empty project ID constant used by this package.
	msgErrEmptyProjectID = "expected error for empty project_id, got nil"
	// fmtIDWant10 identifies the fmt ID want 10 constant used by this package.
	fmtIDWant10 = "ID = %d, want 10"
)

// TestPipelineGet_ReadsEachIdentifierFromItsOwnKey pins the three identifiers
// a pipeline carries against an answer in which no two of them agree. Every
// other detail fixture here sends id and iid as the same number, so a
// converter reading iid off id would publish the right answer by coincidence
// and no assertion in this file could tell.
func TestPipelineGet_ReadsEachIdentifierFromItsOwnKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":7001,"iid":12,"project_id":42,
			"status":"success","source":"push","ref":"main","sha":"abc123"}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 7001})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	identifiers := map[string][2]int64{
		"id":         {out.ID, 7001},
		"iid":        {out.IID, 12},
		"project_id": {out.ProjectID, 42},
	}
	for key, pair := range identifiers {
		t.Run(key, func(t *testing.T) {
			if pair[0] != pair[1] {
				t.Errorf("%s = %d, want %d", key, pair[0], pair[1])
			}
		})
	}
}

// TestPipelineGet_ReadsArchived verifies a pipeline carries the archived flag
// lib/api/entities/ci/pipeline.rb sends on every pipeline rendered whole,
// which gl.Pipeline models since client-go v3.36.0.
func TestPipelineGet_ReadsArchived(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"iid":10,"project_id":42,"status":"success","ref":"main","sha":"abc","archived":true}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if !out.Archived {
		t.Errorf("Get() = %+v, want the archived GitLab sent", out)
	}
}

// publishedKeys marshals v and returns its top-level object, for a test about
// which keys a pipeline is published with and what each carries.
func publishedKeys(t *testing.T, v any) map[string]any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var keys map[string]any
	if err = json.Unmarshal(data, &keys); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return keys
}

// TestPipelineGet_Durations_AreWhatGitLabMeasured verifies a pipeline that
// never ran (skipped, or still created) is published with no duration and no
// queued duration, where it used to read as one that ran for zero seconds,
// and that a pipeline GitLab measured at zero keeps its zero. client-go
// decodes both durations as int64, which reads null as 0, so each is read
// from the captured answer instead.
func TestPipelineGet_Durations_AreWhatGitLabMeasured(t *testing.T) {
	tests := []struct {
		name      string
		durations string
		want      any
		card      string
	}{
		{name: "never ran", durations: `"duration":null,"queued_duration":null`, want: nil, card: ""},
		{name: "measured at zero", durations: `"duration":0,"queued_duration":0`, want: float64(0), card: "0s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"id":10,"iid":10,"project_id":42,"status":"skipped","ref":"main","sha":"abc",`+tt.durations+`}`)
			}))
			out, err := Get(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
			if err != nil {
				t.Fatalf("Get() unexpected error: %v", err)
			}
			keys := publishedKeys(t, out)
			for _, key := range []string{"duration", "queued_duration"} {
				got, present := keys[key]
				if tt.want == nil && present {
					t.Errorf("%s = %v, want it left out for a pipeline that never ran", key, got)
				}
				if tt.want != nil && got != tt.want {
					t.Errorf("%s = %v (present %v), want %v", key, got, present, tt.want)
				}
			}
			md := FormatDetailMarkdown(out)
			if tt.card == "" && strings.Contains(md, "Duration") {
				t.Errorf("the card of a pipeline that never ran states a duration:\n%s", md)
			}
			if tt.card != "" && !strings.Contains(md, tt.card) {
				t.Errorf("the card lacks the measured %q:\n%s", tt.card, md)
			}
		})
	}
}

// TestCapturedOutput_Durations_AreWhatGitLabMeasured verifies the same of the
// pipeline a merge request route creates, whose durations are read off the
// captured answer beside client-go's PipelineInfo, which models neither.
func TestCapturedOutput_Durations_AreWhatGitLabMeasured(t *testing.T) {
	never := gitlabclient.CapturedBody([]byte(`{"duration":null,"queued_duration":null}`))
	out, err := CapturedOutput("op", &gl.PipelineInfo{ID: 1}, never)
	if err != nil {
		t.Fatalf("CapturedOutput() unexpected error: %v", err)
	}
	if keys := publishedKeys(t, out); keys["duration"] != nil || keys["queued_duration"] != nil {
		t.Errorf("a pipeline that never ran publishes durations: %v", keys)
	}
	zero := gitlabclient.CapturedBody([]byte(`{"duration":0,"queued_duration":0}`))
	out, err = CapturedOutput("op", &gl.PipelineInfo{ID: 1}, zero)
	if err != nil {
		t.Fatalf("CapturedOutput() unexpected error: %v", err)
	}
	keys := publishedKeys(t, out)
	for _, key := range []string{"duration", "queued_duration"} {
		t.Run(key, func(t *testing.T) {
			if got, present := keys[key]; !present || got != float64(0) {
				t.Errorf("%s = %v (present %v), want the measured 0", key, got, present)
			}
		})
	}
}

// TestHandlers_AnAnswerTheCaptureCannotRead_IsReported verifies the one
// failure the captured response adds to every handler that presents a
// pipeline whole: GitLab's answer decodes for the SDK and not for the
// durations read beside it, and the handler reports it rather than
// publishing a pipeline without them, the latest-pipeline fallback and the
// wait's poll included.
//
// client-go's Pipeline models every key the capture reads since v3.36.0, so no
// value of a well-formed answer fails the capture alone. An answer carrying a
// second JSON value after the pipeline still does: the SDK's decoder reads the
// first value and stops, and the capture reads the body whole.
func TestHandlers_AnAnswerTheCaptureCannotRead_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/pipelines/latest"):
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
		case r.Method == http.MethodGet && r.URL.Path == pathProjectPipelines:
			testutil.RespondJSON(w, http.StatusOK, `[{"id":10,"status":"success","ref":"main"}]`)
		case r.URL.Path == "/api/v4/projects/42/repository/commits/main":
			testutil.RespondJSON(w, http.StatusOK, `{"id":"head123"}`)
		default:
			testutil.RespondJSON(w, http.StatusOK, `{"id":10,"status":"success","archived":true} {"id":11}`)
		}
	}))
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "get", Call: func() error {
			_, err := Get(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
			return err
		}},
		{Name: "cancel", Call: func() error {
			_, err := Cancel(context.Background(), client, ActionInput{ProjectID: "42", PipelineID: 10})
			return err
		}},
		{Name: "retry", Call: func() error {
			_, err := Retry(context.Background(), client, ActionInput{ProjectID: "42", PipelineID: 10})
			return err
		}},
		{Name: "get latest through the fallback", Call: func() error {
			_, err := GetLatest(context.Background(), client, GetLatestInput{ProjectID: "42", Ref: "main"})
			return err
		}},
		{Name: "create", Call: func() error {
			_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Ref: "main"})
			return err
		}},
		{Name: "update metadata", Call: func() error {
			_, err := UpdateMetadata(context.Background(), client, UpdateMetadataInput{ProjectID: "42", PipelineID: 10, Name: "Build"})
			return err
		}},
		{Name: "wait", Call: func() error {
			_, err := Wait(context.Background(), nil, client, WaitInput{ProjectID: "42", PipelineID: 10, IntervalSeconds: 1, TimeoutSeconds: 5})
			return err
		}},
	})
}

// TestPipelineList_Success verifies PipelineList when success.
func TestPipelineList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectPipelines {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{
					"id":1,
					"iid":1,
					"project_id":42,
					"status":"success",
					"source":"push",
					"ref":"main",
					"sha":"abc123",
					"name":"Build",
					"web_url":"https://gitlab.example.com/mygroup/api/-/pipelines/1",
					"created_at":"2026-03-01T10:00:00Z",
					"updated_at":"2026-03-01T10:05:00Z"
				},
				{
					"id":2,
					"iid":2,
					"project_id":42,
					"status":"failed",
					"source":"web",
					"ref":"develop",
					"sha":"def456",
					"name":"Test",
					"web_url":"https://gitlab.example.com/mygroup/api/-/pipelines/2",
					"created_at":"2026-03-02T10:00:00Z",
					"updated_at":"2026-03-02T10:05:00Z"
				}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Pipelines) != 2 {
		t.Fatalf("len(Pipelines) = %d, want 2", len(out.Pipelines))
	}
	if out.Pipelines[0].Status != statusSuccess {
		t.Errorf("Pipelines[0].Status = %q, want %q", out.Pipelines[0].Status, statusSuccess)
	}
	if out.Pipelines[1].Status != "failed" {
		t.Errorf("Pipelines[1].Status = %q, want %q", out.Pipelines[1].Status, "failed")
	}
	if out.Pipelines[0].WebURL == "" {
		t.Error("Pipelines[0].WebURL is empty")
	}
}

// TestPipelineList_WithFilters verifies PipelineList when with filters.
func TestPipelineList_WithFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectPipelines {
			q := r.URL.Query()
			if q.Get("status") != statusSuccess {
				t.Errorf("expected status=success, got %q", q.Get("status"))
			}
			if q.Get("ref") != "main" {
				t.Errorf("expected ref=main, got %q", q.Get("ref"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"status":"success","ref":"main","sha":"abc","web_url":"https://gitlab.example.com/-/pipelines/1"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
		Status:    statusSuccess,
		Ref:       "main",
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Pipelines) != 1 {
		t.Fatalf("len(Pipelines) = %d, want 1", len(out.Pipelines))
	}
}

// TestPipelineList_IDs_ReachTheQueryOnlyWhenGiven verifies the two ID lists
// are sent as Rack reads a list, and that a call without them sends neither.
func TestPipelineList_IDs_ReachTheQueryOnlyWhenGiven(t *testing.T) {
	cases := []struct {
		name  string
		input ListInput
		want  url.Values
	}{
		{"both", ListInput{ProjectID: "42", IDs: []int64{101, 102}, IIDs: []int64{7}}, url.Values{"ids[]": {"101", "102"}, "iids[]": {"7"}}},
		{"neither", ListInput{ProjectID: "42"}, url.Values{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != pathProjectPipelines || !reflect.DeepEqual(r.URL.Query(), tc.want) {
					t.Errorf("request = %s?%v, want %s?%v", r.URL.Path, r.URL.Query(), pathProjectPipelines, tc.want)
				}
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			if _, err := List(t.Context(), client, tc.input); err != nil {
				t.Fatalf("List() unexpected error: %v", err)
			}
		})
	}
}

// TestPipelineList_EmptyProjectID verifies PipelineList when empty project ID.
func TestPipelineList_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("List() expected error for empty project_id, got nil")
	}
}

// TestPipelineListServer_Error verifies PipelineListServer when error.
func TestPipelineListServer_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Internal Server Error"}`)
	}))

	_, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
	})
	if err == nil {
		t.Fatal("List() expected error, got nil")
	}
}

// TestPipelineList_CancelledContext verifies PipelineList when cancelled context.
func TestPipelineList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := List(ctx, client, ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("List() expected error for canceled context, got nil")
	}
}

const (
	// pathPipelineGet identifies the path pipeline get constant used by this package.
	pathPipelineGet = "/api/v4/projects/42/pipelines/10"
	// pathPipelineCancel identifies the path pipeline cancel constant used by this package.
	pathPipelineCancel = "/api/v4/projects/42/pipelines/10/cancel"
	// pathPipelineRetry identifies the path pipeline retry constant used by this package.
	pathPipelineRetry = "/api/v4/projects/42/pipelines/10/retry"
)

// pipelineDetailJSON identifies the pipeline detail JSON constant used by this package.
const pipelineDetailJSON = `{
	"id":10,"iid":10,"project_id":42,"status":"success","source":"push",
	"ref":"main","sha":"abc123","before_sha":"def456prev","name":"Build","tag":false,
	"duration":120,"queued_duration":5,"coverage":"85.5",
	"web_url":"https://gitlab.example.com/-/pipelines/10",
	"created_at":"2026-03-01T10:00:00Z","updated_at":"2026-03-01T10:02:00Z",
	"started_at":"2026-03-01T10:00:05Z","finished_at":"2026-03-01T10:02:00Z",
	"user":{"username":"testuser"}
}`

// TestPipelineGet_Success verifies PipelineGet when success.
func TestPipelineGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathPipelineGet {
			testutil.RespondJSON(w, http.StatusOK, pipelineDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{
		ProjectID:  "42",
		PipelineID: 10,
	})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.ID != 10 {
		t.Errorf("out.ID = %d, want 10", out.ID)
	}
	if out.Status != statusSuccess {
		t.Errorf(fmtOutStatusWant, out.Status, statusSuccess)
	}
	if out.Duration == nil || *out.Duration != 120 {
		t.Errorf("out.Duration = %v, want 120", out.Duration)
	}
	if out.Coverage != "85.5" {
		t.Errorf("out.Coverage = %q, want %q", out.Coverage, "85.5")
	}
	if out.User == nil || out.User.Username != "testuser" {
		t.Errorf("out.User.Username = %v, want %q", out.User, "testuser")
	}
	if out.BeforeSHA != "def456prev" {
		t.Errorf("out.BeforeSHA = %q, want %q", out.BeforeSHA, "def456prev")
	}
}

// TestPipelineGet_EmptyProjectID verifies PipelineGet when empty project ID.
func TestPipelineGet_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, pipelineDetailJSON)
	}))

	_, err := Get(context.Background(), client, GetInput{PipelineID: 10})
	if err == nil {
		t.Fatal(msgErrEmptyProjectID)
	}
}

// TestPipelineCancel_Success verifies PipelineCancel when success.
func TestPipelineCancel_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathPipelineCancel {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":10,"iid":10,"project_id":42,"status":"canceled","source":"push",
				"ref":"main","sha":"abc123","name":"Build",
				"duration":60,"queued_duration":5,
				"web_url":"https://gitlab.example.com/-/pipelines/10",
				"created_at":"2026-03-01T10:00:00Z","updated_at":"2026-03-01T10:01:00Z"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Cancel(context.Background(), client, ActionInput{
		ProjectID:  "42",
		PipelineID: 10,
	})
	if err != nil {
		t.Fatalf("Cancel() unexpected error: %v", err)
	}
	if out.Status != "canceled" {
		t.Errorf(fmtOutStatusWant, out.Status, "canceled")
	}
}

// TestPipelineCancel_EmptyProjectID verifies PipelineCancel when empty project ID.
func TestPipelineCancel_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, pipelineDetailJSON)
	}))

	_, err := Cancel(context.Background(), client, ActionInput{PipelineID: 10})
	if err == nil {
		t.Fatal(msgErrEmptyProjectID)
	}
}

// TestPipelineRetry_Success verifies PipelineRetry when success.
func TestPipelineRetry_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathPipelineRetry {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":10,"iid":10,"project_id":42,"status":"running","source":"push",
				"ref":"main","sha":"abc123","name":"Build",
				"duration":0,"queued_duration":0,
				"web_url":"https://gitlab.example.com/-/pipelines/10",
				"created_at":"2026-03-01T10:00:00Z","updated_at":"2026-03-01T10:03:00Z"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Retry(context.Background(), client, ActionInput{
		ProjectID:  "42",
		PipelineID: 10,
	})
	if err != nil {
		t.Fatalf("Retry() unexpected error: %v", err)
	}
	if out.Status != "running" {
		t.Errorf(fmtOutStatusWant, out.Status, "running")
	}
}

// TestPipelineRetry_EmptyProjectID verifies PipelineRetry when empty project ID.
func TestPipelineRetry_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, pipelineDetailJSON)
	}))

	_, err := Retry(context.Background(), client, ActionInput{PipelineID: 10})
	if err == nil {
		t.Fatal(msgErrEmptyProjectID)
	}
}

// TestPipelineDelete_Success verifies PipelineDelete when success.
func TestPipelineDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathPipelineGet {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		ProjectID:  "42",
		PipelineID: 10,
	})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// TestPipelineDelete_EmptyProjectID verifies PipelineDelete when empty project ID.
func TestPipelineDelete_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	err := Delete(context.Background(), client, DeleteInput{PipelineID: 10})
	if err == nil {
		t.Fatal(msgErrEmptyProjectID)
	}
}

// TASK-023: GetVariables, GetTestReport, GetTestReportSummary, GetLatest, Create, UpdateMetadata tests.

const (
	// pathPipeline10 identifies the path pipeline 10 constant used by this package.
	pathPipeline10 = "/api/v4/projects/42/pipelines/10"

	// variablesResponse identifies the variables response constant used by this package.
	variablesResponse = `[{"key":"CI_VAR","value":"hello","variable_type":"env_var","raw":false},{"key":"SECRET_FILE","value":"/tmp/secret","variable_type":"file","raw":true},` +
		`{"key":"OLD_VAR","value":"legacy","variable_type":"env_var"}]`

	// testReportResponse identifies the test report response constant used by this package.
	testReportResponse = `{
		"total_time":120.5,
		"total_count":10,
		"success_count":8,
		"failed_count":1,
		"skipped_count":1,
		"error_count":0,
		"test_suites":[{
			"name":"Unit Tests","total_time":60.0,
			"total_count":5,"success_count":4,
			"failed_count":1,"skipped_count":0,"error_count":0,
			"test_cases":[]
		}]
	}`

	// testReportSummaryResponse identifies the test report summary response constant used by this package.
	testReportSummaryResponse = `{
		"total":{"time":120.5,"count":10,"success":8,"failed":1,"skipped":1,"error":0},
		"test_suites":[{
			"name":"Unit Tests","total_time":60.0,
			"total_count":5,"success_count":4,
			"failed_count":1,"skipped_count":0,"error_count":0,
			"build_ids":[101,102]
		}]
	}`
)

// TestGetVariables_Success verifies GetVariables when success.
func TestGetVariables_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathPipeline10+"/variables" {
			testutil.RespondJSON(w, http.StatusOK, variablesResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetVariables(context.Background(), client, VariablesInput{ProjectID: "42", PipelineID: 10})
	if err != nil {
		t.Fatalf("GetVariables() unexpected error: %v", err)
	}
	// raw differs across the rows; the third carries none, as an instance older
	// than the column answers, and reads as false.
	want := []VariableOutput{
		{Key: "CI_VAR", Value: "hello", VariableType: "env_var", Raw: false},
		{Key: "SECRET_FILE", Value: "/tmp/secret", VariableType: "file", Raw: true},
		{Key: "OLD_VAR", Value: "legacy", VariableType: "env_var", Raw: false},
	}
	if !reflect.DeepEqual(out.Variables, want) {
		t.Errorf("Variables = %+v, want %+v", out.Variables, want)
	}
}

// TestGetVariables_UndecodableRaw_IsAnError asserts that an answer whose raw
// flag is not a boolean is reported rather than published as false.
func TestGetVariables_UndecodableRaw_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"key":"CI_VAR","value":"hello","variable_type":"env_var","raw":"yes"}]`)
	}))
	_, err := GetVariables(context.Background(), client, VariablesInput{ProjectID: "42", PipelineID: 10})
	if err == nil || !strings.Contains(err.Error(), "pipelineGetVariables") {
		t.Fatalf("GetVariables() error = %v, want one naming pipelineGetVariables", err)
	}
}

// TestGetVariables_Pagination_IsAskedForOnlyWhenGiven verifies the two
// pagination parameters GitLab 19.7 adds to the route reach it as given, and
// that a call with neither sends neither: the route has no default for them,
// so one this server sent of its own accord would cut the list to a page.
func TestGetVariables_Pagination_IsAskedForOnlyWhenGiven(t *testing.T) {
	for _, tc := range []struct {
		name      string
		input     VariablesInput
		wantQuery string
		answer    testutil.PaginationHeaders
		want      toolutil.PaginationOutput
	}{
		{name: "neither", input: VariablesInput{ProjectID: "42", PipelineID: 10}},
		{
			name: "a page", input: VariablesInput{ProjectID: "42", PipelineID: 10, Page: 2, PerPage: 1}, wantQuery: "page=2&per_page=1",
			answer: testutil.PaginationHeaders{Page: "2", PerPage: "1", Total: "3", TotalPages: "3", NextPage: "3", PrevPage: "1"},
			want:   toolutil.PaginationOutput{Page: 2, PerPage: 1, TotalItems: 3, TotalPages: 3, NextPage: 3, PrevPage: 1, HasMore: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != pathPipeline10+"/variables" || r.URL.Query().Encode() != tc.wantQuery {
					t.Errorf("request = %s?%s, want the pipeline's variables with query %q", r.URL.Path, r.URL.RawQuery, tc.wantQuery)
				}
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"key":"CI_VAR","value":"hello","variable_type":"env_var","raw":false}]`, tc.answer)
			}))
			out, err := GetVariables(context.Background(), client, tc.input)
			if err != nil {
				t.Fatalf("GetVariables() unexpected error: %v", err)
			}
			if len(out.Variables) != 1 || out.Pagination != tc.want {
				t.Errorf("output = %+v, want one variable and pagination %+v", out, tc.want)
			}
		})
	}
}

// TestGetVariables_MissingProject verifies GetVariables when missing project.
func TestGetVariables_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetVariables(context.Background(), client, VariablesInput{PipelineID: 10})
	if err == nil {
		t.Fatal(msgErrEmptyProjectID)
	}
}

// TestGetTestReport_Success verifies GetTestReport when success.
func TestGetTestReport_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathPipeline10+"/test_report" {
			testutil.RespondJSON(w, http.StatusOK, testReportResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetTestReport(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err != nil {
		t.Fatalf("GetTestReport() unexpected error: %v", err)
	}
	if out.TotalCount != 10 {
		t.Errorf("TotalCount = %d, want 10", out.TotalCount)
	}
	if out.SuccessCount != 8 {
		t.Errorf("SuccessCount = %d, want 8", out.SuccessCount)
	}
	if len(out.TestSuites) != 1 {
		t.Fatalf("len(TestSuites) = %d, want 1", len(out.TestSuites))
	}
	if out.TestSuites[0].Name != "Unit Tests" {
		t.Errorf("TestSuites[0].Name = %q, want %q", out.TestSuites[0].Name, "Unit Tests")
	}
}

// TestGetTestReport_MissingProject verifies GetTestReport when missing project.
func TestGetTestReport_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetTestReport(context.Background(), client, GetInput{PipelineID: 10})
	if err == nil {
		t.Fatal(msgErrEmptyProjectID)
	}
}

// TestGetTestReportSummary_Success verifies GetTestReportSummary when success.
func TestGetTestReportSummary_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathPipeline10+"/test_report_summary" {
			testutil.RespondJSON(w, http.StatusOK, testReportSummaryResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetTestReportSummary(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err != nil {
		t.Fatalf("GetTestReportSummary() unexpected error: %v", err)
	}
	if out.Total.Count != 10 {
		t.Errorf("Total.Count = %d, want 10", out.Total.Count)
	}
	if len(out.TestSuites) != 1 {
		t.Fatalf("len(TestSuites) = %d, want 1", len(out.TestSuites))
	}
	if len(out.TestSuites[0].BuildIDs) != 2 {
		t.Errorf("BuildIDs count = %d, want 2", len(out.TestSuites[0].BuildIDs))
	}
}

// TestGetTestReportSummary_MissingProject verifies GetTestReportSummary when missing project.
func TestGetTestReportSummary_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetTestReportSummary(context.Background(), client, GetInput{PipelineID: 10})
	if err == nil {
		t.Fatal(msgErrEmptyProjectID)
	}
}

// TestCreate_PipelineSuccess verifies Create when pipeline success.
func TestCreate_PipelineSuccess(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/pipeline" {
			testutil.RespondJSON(w, http.StatusCreated, pipelineDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Ref: "main"})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.ID != 10 {
		t.Errorf(fmtIDWant10, out.ID)
	}
}

// TestCreate_PipelineMissingRef verifies Create when pipeline missing ref.
func TestCreate_PipelineMissingRef(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error for missing ref")
	}
}

// TestLists_TimestampFilterThatDoesNotParse_IsRefusedBeforeAnyRequest verifies
// the pipeline list and the latest-pipeline read refuse a created or updated
// bound they cannot read, naming the field and quoting the value, before any
// request (issue 1308).
func TestLists_TimestampFilterThatDoesNotParse_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	reads := map[string]func() error{
		"list": func() error {
			_, err := List(ctx, client, ListInput{ProjectID: "42", UpdatedBefore: "not-a-date"})
			return err
		},
		"latest": func() error {
			_, err := GetLatest(ctx, client, GetLatestInput{ProjectID: "42", UpdatedBefore: "not-a-date"})
			return err
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			err := read()
			if err == nil || !strings.Contains(err.Error(), "updated_before must be") || !strings.Contains(err.Error(), `"not-a-date"`) {
				t.Errorf("%s error = %v, want the updated_before refusal quoting the value", name, err)
			}
		})
	}
}

// TestUpdateMetadata_Success verifies UpdateMetadata when success.
func TestUpdateMetadata_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathPipeline10+"/metadata" {
			testutil.RespondJSON(w, http.StatusOK, pipelineDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := UpdateMetadata(context.Background(), client, UpdateMetadataInput{ProjectID: "42", PipelineID: 10, Name: "New Name"})
	if err != nil {
		t.Fatalf("UpdateMetadata() unexpected error: %v", err)
	}
	if out.ID != 10 {
		t.Errorf(fmtIDWant10, out.ID)
	}
}

// TestUpdateMetadata_MissingName verifies UpdateMetadata when missing name.
func TestUpdateMetadata_MissingName(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := UpdateMetadata(context.Background(), client, UpdateMetadataInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal("expected error for missing name")
	}
}

// ---------------------------------------------------------------------------
// assertContains verifies that err is non-nil and its message contains substr.
// ---------------------------------------------------------------------------.
func assertContains(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", substr)
	}
	if !strings.Contains(err.Error(), substr) {
		t.Errorf("error %q does not contain %q", err.Error(), substr)
	}
}

// TestPipelineIDRequired_Validation ensures all handlers that require pipeline_id
// reject zero and negative values.
func TestPipelineIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	const pid = "my/project"

	tests := []struct {
		name string
		fn   func() error
	}{
		{"Get_zero", func() error { _, e := Get(ctx, client, GetInput{ProjectID: pid, PipelineID: 0}); return e }},
		{"Get_negative", func() error { _, e := Get(ctx, client, GetInput{ProjectID: pid, PipelineID: -1}); return e }},
		{"Cancel_zero", func() error { _, e := Cancel(ctx, client, ActionInput{ProjectID: pid, PipelineID: 0}); return e }},
		{"Cancel_negative", func() error { _, e := Cancel(ctx, client, ActionInput{ProjectID: pid, PipelineID: -5}); return e }},
		{"Retry_zero", func() error { _, e := Retry(ctx, client, ActionInput{ProjectID: pid, PipelineID: 0}); return e }},
		{"Retry_negative", func() error { _, e := Retry(ctx, client, ActionInput{ProjectID: pid, PipelineID: -3}); return e }},
		{"Delete_zero", func() error { return Delete(ctx, client, DeleteInput{ProjectID: pid, PipelineID: 0}) }},
		{"Delete_negative", func() error { return Delete(ctx, client, DeleteInput{ProjectID: pid, PipelineID: -2}) }},
		{"GetVariables_zero", func() error {
			_, e := GetVariables(ctx, client, VariablesInput{ProjectID: pid, PipelineID: 0})
			return e
		}},
		{"GetVariables_negative", func() error {
			_, e := GetVariables(ctx, client, VariablesInput{ProjectID: pid, PipelineID: -1})
			return e
		}},
		{"GetTestReport_zero", func() error { _, e := GetTestReport(ctx, client, GetInput{ProjectID: pid, PipelineID: 0}); return e }},
		{"GetTestReport_negative", func() error { _, e := GetTestReport(ctx, client, GetInput{ProjectID: pid, PipelineID: -1}); return e }},
		{"GetTestReportSummary_zero", func() error {
			_, e := GetTestReportSummary(ctx, client, GetInput{ProjectID: pid, PipelineID: 0})
			return e
		}},
		{"GetTestReportSummary_negative", func() error {
			_, e := GetTestReportSummary(ctx, client, GetInput{ProjectID: pid, PipelineID: -1})
			return e
		}},
		{"UpdateMetadata_zero", func() error {
			_, e := UpdateMetadata(ctx, client, UpdateMetadataInput{ProjectID: pid, PipelineID: 0, Name: "test"})
			return e
		}},
		{"UpdateMetadata_negative", func() error {
			_, e := UpdateMetadata(ctx, client, UpdateMetadataInput{ProjectID: pid, PipelineID: -1, Name: "test"})
			return e
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertContains(t, tt.fn(), "pipeline_id")
		})
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpCancelledNil identifies the err exp cancelled nil constant used by this package.
const errExpCancelledNil = "expected error for canceled context, got nil"

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// ---------------------------------------------------------------------------
// buildListOpts — cover all filter fields
// ---------------------------------------------------------------------------.

// TestBuildListOpts_AllFilters verifies BuildListOpts when all filters.
func TestBuildListOpts_AllFilters(t *testing.T) {
	input := ListInput{
		ProjectID:     "1",
		Scope:         "running",
		Status:        "success",
		Source:        "push",
		Ref:           "main",
		SHA:           "abc123",
		Name:          "Build",
		Username:      "testuser",
		YamlErrors:    new(true),
		OrderBy:       "updated_at",
		Sort:          "desc",
		CreatedAfter:  "2026-01-01T00:00:00Z",
		CreatedBefore: "2026-12-31T23:59:59Z",
		UpdatedAfter:  "2026-06-01T00:00:00Z",
		UpdatedBefore: "2026-12-31T00:00:00Z",

		Page:    2,
		PerPage: 50,
	}

	opts, err := buildListOpts(input)
	if err != nil {
		t.Fatalf("buildListOpts() error = %v", err)
	}
	assertPipelineListStringFilters(t, opts)
	assertPipelineListTimeAndPaginationFilters(t, opts)
	if opts.Pagination != "" || opts.PageToken != "" {
		t.Errorf("keyset = %q/%q, want neither set on an offset list", opts.Pagination, opts.PageToken)
	}
}

func assertPipelineListStringFilters(t *testing.T, opts *gl.ListProjectPipelinesOptions) {
	t.Helper()
	if opts.Scope == nil || *opts.Scope != "running" {
		t.Errorf("Scope = %v, want running", opts.Scope)
	}
	if opts.Status == nil {
		t.Fatal("Status should not be nil")
	}
	if opts.Source == nil || *opts.Source != "push" {
		t.Errorf("Source = %v, want push", opts.Source)
	}
	if opts.Ref == nil || *opts.Ref != "main" {
		t.Errorf("Ref = %v, want main", opts.Ref)
	}
	if opts.SHA == nil || *opts.SHA != "abc123" {
		t.Errorf("SHA = %v, want abc123", opts.SHA)
	}
	if opts.Username == nil || *opts.Username != "testuser" {
		t.Errorf("Username = %v, want testuser", opts.Username)
	}
	if opts.Name == nil || *opts.Name != "Build" {
		t.Errorf("Name = %v, want Build", opts.Name)
	}
	if opts.YamlErrors == nil || !*opts.YamlErrors {
		t.Error("YamlErrors should be true")
	}
	if opts.OrderBy == nil || *opts.OrderBy != "updated_at" {
		t.Errorf("OrderBy = %v, want updated_at", opts.OrderBy)
	}
	if opts.Sort == nil || *opts.Sort != "desc" {
		t.Errorf("Sort = %v, want desc", opts.Sort)
	}
}

func assertPipelineListTimeAndPaginationFilters(t *testing.T, opts *gl.ListProjectPipelinesOptions) {
	t.Helper()
	if opts.CreatedAfter == nil {
		t.Error("CreatedAfter should not be nil")
	}
	if opts.CreatedBefore == nil {
		t.Error("CreatedBefore should not be nil")
	}
	if opts.UpdatedAfter == nil {
		t.Error("UpdatedAfter should not be nil")
	}
	if opts.UpdatedBefore == nil {
		t.Error("UpdatedBefore should not be nil")
	}
	if opts.Page != 2 {
		t.Errorf("Page = %d, want 2", opts.Page)
	}
	if opts.PerPage != 50 {
		t.Errorf("PerPage = %d, want 50", opts.PerPage)
	}
}

// TestBuildListOpts_Defaults verifies BuildListOpts when defaults.
func TestBuildListOpts_Defaults(t *testing.T) {
	opts, err := buildListOpts(ListInput{ProjectID: "1"})
	if err != nil {
		t.Fatalf("buildListOpts() error = %v", err)
	}

	if opts.Scope != nil {
		t.Errorf("Scope should be nil, got %v", opts.Scope)
	}
	if opts.Status != nil {
		t.Errorf("Status should be nil, got %v", opts.Status)
	}
	if opts.Source != nil {
		t.Errorf("Source should be nil, got %v", opts.Source)
	}
	if opts.YamlErrors != nil {
		t.Errorf("YamlErrors should be nil, got %v", opts.YamlErrors)
	}
	if opts.Page != 0 {
		t.Errorf("Page = %d, want 0", opts.Page)
	}
}

// ---------------------------------------------------------------------------
// ToOutput — with and without timestamps
// ---------------------------------------------------------------------------.

// TestToOutput_NilTimestamps verifies ToOutput when nil timestamps.
func TestToOutput_NilTimestamps(t *testing.T) {
	p := &gl.PipelineInfo{
		ID: 5, IID: 5, ProjectID: 42,
		Status: "success", Source: "push",
		Ref: "main", SHA: "abc", Name: "Test",
		WebURL: "https://gitlab.example.com/-/pipelines/5",
	}
	out := ToOutput(p)
	if out.CreatedAt != "" {
		t.Errorf("CreatedAt = %q, want empty", out.CreatedAt)
	}
	if out.UpdatedAt != "" {
		t.Errorf("UpdatedAt = %q, want empty", out.UpdatedAt)
	}
	if out.ID != 5 {
		t.Errorf("ID = %d, want 5", out.ID)
	}
	if out.Status != "success" {
		t.Errorf("Status = %q, want success", out.Status)
	}
	if out.WebURL != "https://gitlab.example.com/-/pipelines/5" {
		t.Errorf("WebURL = %q, want non-empty", out.WebURL)
	}
}

// TestPipelineOutputs_NameTheRouteDidNotSend_IsOmitted verifies that both
// pipeline types leave name out of their JSON when it is empty and write it
// when it is set. Half the routes that fill each type present an entity
// without name (PipelineBasic and Pipeline), and a key written empty on
// those would state a name GitLab never sent.
func TestPipelineOutputs_NameTheRouteDidNotSend_IsOmitted(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  bool
	}{
		{name: "list row without name", value: Output{ID: 1}, want: false},
		{name: "list row with name", value: Output{ID: 1, Name: "Build"}, want: true},
		{name: "detail without name", value: DetailOutput{ID: 1}, want: false},
		{name: "detail with name", value: DetailOutput{ID: 1, Name: "Build"}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := json.Marshal(tc.value)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			var keys map[string]json.RawMessage
			if err = json.Unmarshal(encoded, &keys); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}
			if _, got := keys["name"]; got != tc.want {
				t.Errorf("name present = %v in %s, want %v", got, encoded, tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// DetailToOutput — all optional fields
// ---------------------------------------------------------------------------.

// TestDetailToOutput_AllOptionalFields verifies DetailToOutput when all optional fields.
func TestDetailToOutput_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{
			"id":99,"iid":99,"project_id":42,
			"status":"success","source":"push",
			"ref":"main","sha":"abc123","before_sha":"000",
			"name":"Full Pipeline","tag":true,
			"yaml_errors":"some error","duration":300,"queued_duration":15,
			"coverage":"92.5",
			"detailed_status":{
				"icon":"status_success","text":"passed","label":"passed",
				"group":"success","tooltip":"passed","has_details":true,
				"details_path":"/project/-/pipelines/99","favicon":"icon.png"
			},
			"web_url":"https://gitlab.example.com/-/pipelines/99",
			"created_at":"2026-03-01T10:00:00Z",
			"updated_at":"2026-03-01T10:05:00Z",
			"started_at":"2026-03-01T10:00:05Z",
			"finished_at":"2026-03-01T10:05:00Z",
			"committed_at":"2026-02-28T09:00:00Z",
			"user":{"username":"testuser"}
		}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 99})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.BeforeSHA != "000" {
		t.Errorf("BeforeSHA = %q, want %q", out.BeforeSHA, "000")
	}
	if !out.Tag {
		t.Error("Tag should be true")
	}
	if out.YamlErrors != "some error" {
		t.Errorf("YamlErrors = %q, want %q", out.YamlErrors, "some error")
	}
	if out.Coverage != "92.5" {
		t.Errorf("Coverage = %q, want %q", out.Coverage, "92.5")
	}
	if out.QueuedDuration == nil || *out.QueuedDuration != 15 {
		t.Errorf("QueuedDuration = %v, want 15", out.QueuedDuration)
	}
	if out.DetailedStatus == nil {
		t.Fatal("DetailedStatus should not be nil")
	}
	if out.DetailedStatus.Icon != "status_success" {
		t.Errorf("DetailedStatus.Icon = %q, want %q", out.DetailedStatus.Icon, "status_success")
	}
	if out.DetailedStatus.HasDetails != true {
		t.Error("DetailedStatus.HasDetails should be true")
	}
	if out.DetailedStatus.DetailsPath != "/project/-/pipelines/99" {
		t.Errorf("DetailedStatus.DetailsPath = %q, want %q", out.DetailedStatus.DetailsPath, "/project/-/pipelines/99")
	}
	if out.DetailedStatus.Favicon != "icon.png" {
		t.Errorf("DetailedStatus.Favicon = %q, want %q", out.DetailedStatus.Favicon, "icon.png")
	}
	if out.StartedAt == "" {
		t.Error("StartedAt should be set")
	}
	if out.FinishedAt == "" {
		t.Error("FinishedAt should be set")
	}
	if out.CommittedAt == "" {
		t.Error("CommittedAt should be set")
	}
	if out.User == nil || out.User.Username != "testuser" {
		t.Errorf("User.Username = %v, want %q", out.User, "testuser")
	}
}

// TestDetailToOutput_MinimalFields verifies DetailToOutput when minimal fields.
func TestDetailToOutput_MinimalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{
			"id":1,"iid":1,"project_id":42,
			"status":"pending","source":"web",
			"ref":"dev","sha":"xyz","name":"",
			"duration":0,"queued_duration":0,
			"web_url":"https://gitlab.example.com/-/pipelines/1",
			"created_at":"2026-03-01T10:00:00Z","updated_at":"2026-03-01T10:00:00Z"
		}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 1})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.DetailedStatus != nil {
		t.Error("DetailedStatus should be nil for minimal response")
	}
	if out.Coverage != "" {
		t.Errorf("Coverage = %q, want empty", out.Coverage)
	}
	if out.YamlErrors != "" {
		t.Errorf("YamlErrors = %q, want empty", out.YamlErrors)
	}
	if out.User != nil {
		t.Errorf("User = %v, want nil", out.User)
	}
	if out.StartedAt != "" {
		t.Errorf("StartedAt = %q, want empty", out.StartedAt)
	}
	if out.FinishedAt != "" {
		t.Errorf("FinishedAt = %q, want empty", out.FinishedAt)
	}
	if out.CommittedAt != "" {
		t.Errorf("CommittedAt = %q, want empty", out.CommittedAt)
	}
}

// ---------------------------------------------------------------------------
// Canceled context tests — handlers not already covered
// ---------------------------------------------------------------------------.

// TestGet_CancelledContext verifies Get when cancelled context.
func TestGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := Get(ctx, client, GetInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestCancel_CancelledContext verifies Cancel when cancelled context.
func TestCancel_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := Cancel(ctx, client, ActionInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestRetry_CancelledContext verifies Retry when cancelled context.
func TestRetry_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := Retry(ctx, client, ActionInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestDelete_CancelledContext verifies Delete when cancelled context.
func TestDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	err := Delete(ctx, client, DeleteInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestGetVariables_CancelledContext verifies GetVariables when cancelled context.
func TestGetVariables_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := GetVariables(ctx, client, VariablesInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestGetTestReport_CancelledContext verifies GetTestReport when cancelled context.
func TestGetTestReport_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := GetTestReport(ctx, client, GetInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestGetTestReportSummary_CancelledContext verifies GetTestReportSummary when cancelled context.
func TestGetTestReportSummary_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := GetTestReportSummary(ctx, client, GetInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestCreate_CancelledContext verifies Create when cancelled context.
func TestCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := Create(ctx, client, CreateInput{ProjectID: "42", Ref: "main"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestUpdateMetadata_CancelledContext verifies UpdateMetadata when cancelled context.
func TestUpdateMetadata_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := UpdateMetadata(ctx, client, UpdateMetadataInput{ProjectID: "42", PipelineID: 10, Name: "x"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// ---------------------------------------------------------------------------
// API error tests — handlers not already covered
// ---------------------------------------------------------------------------.

// TestGet_APIError verifies Get when API error.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Get(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCancel_APIError verifies Cancel when API error.
func TestCancel_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Cancel(context.Background(), client, ActionInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestRetry_APIError verifies Retry when API error.
func TestRetry_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Retry(context.Background(), client, ActionInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestDelete_APIError verifies Delete when API error.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestDelete_NonForbiddenAPIError verifies Delete uses the generic mutating
// error wrapper for non-403 API failures.
func TestDelete_NonForbiddenAPIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"cannot delete pipeline"}`)
	}))

	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), "cannot delete pipeline") {
		t.Fatalf("error = %q, want GitLab message", err.Error())
	}
}

// TestGetVariables_APIError verifies GetVariables when API error.
func TestGetVariables_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := GetVariables(context.Background(), client, VariablesInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetVariables_RoleTexts_NameWhoTriggeredThePipeline holds the usage and
// the hint of a refused read to both ways GitLab lets a caller read a
// pipeline's variables: the Maintainer role, or having triggered the pipeline
// and being able to update it, which the Developer role is enough for. GitLab
// refuses the role with 403 and answers 404 for a pipeline it does not find, so
// the role is named in the first and the identifier in the second.
func TestGetVariables_RoleTexts_NameWhoTriggeredThePipeline(t *testing.T) {
	const (
		role     = "requires the Maintainer role or higher, or the Developer role for whoever triggered the pipeline"
		pipeline = "verify pipeline_id with pipeline.list"
	)
	tests := []struct {
		name          string
		status        int
		want, notWant string
	}{
		{"a refused role", http.StatusForbidden, role, pipeline},
		{"a missing pipeline", http.StatusNotFound, pipeline, role},
		{"a server error", http.StatusInternalServerError, "pipelineGetVariables", "Suggestion: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := GetVariables(t.Context(), client, VariablesInput{ProjectID: "42", PipelineID: 10})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("GetVariables() error = %v, want one saying %q", err, tt.want)
			}
			if strings.Contains(err.Error(), tt.notWant) {
				t.Errorf("GetVariables() error = %v, want it not to say %q", err, tt.notWant)
			}
		})
	}
	t.Run("usage", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.NotFoundHandler())
		if usage := pipelineSpecsByTool(t, ActionSpecs(client))["gitlab_pipeline_variables"].Usage; !strings.Contains(usage, role) {
			t.Errorf("Usage = %q, want it to say %q", usage, role)
		}
	})
}

// TestGetTestReport_APIError verifies GetTestReport when API error.
func TestGetTestReport_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := GetTestReport(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetTestReportSummary_APIError verifies GetTestReportSummary when API error.
func TestGetTestReportSummary_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := GetTestReportSummary(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreate_APIError verifies Create when API error.
func TestCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Ref: "main"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdateMetadata_APIError verifies UpdateMetadata when API error.
func TestUpdateMetadata_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := UpdateMetadata(context.Background(), client, UpdateMetadataInput{ProjectID: "42", PipelineID: 10, Name: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdateMetadata_NotFoundAPIError verifies UpdateMetadata uses the
// pipeline_id lookup hint for non-403 API failures such as 404.
func TestUpdateMetadata_NotFoundAPIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Pipeline Not Found"}`)
	}))

	_, err := UpdateMetadata(context.Background(), client, UpdateMetadataInput{ProjectID: "42", PipelineID: 10, Name: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), "pipeline.list") {
		t.Fatalf("error = %q, want pipeline list hint", err.Error())
	}
}

// ---------------------------------------------------------------------------
// Empty required field tests — handlers not already covered
// ---------------------------------------------------------------------------.

// TestCreate_MissingProject verifies Create when missing project.
func TestCreate_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Create(context.Background(), client, CreateInput{Ref: "main"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestUpdateMetadata_MissingProject verifies UpdateMetadata when missing project.
func TestUpdateMetadata_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := UpdateMetadata(context.Background(), client, UpdateMetadataInput{PipelineID: 10, Name: "x"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// ---------------------------------------------------------------------------
// Create with variables
// ---------------------------------------------------------------------------.

// TestCreate_WithVariables verifies that each variable the caller passed
// reaches GitLab: its key, its value, and the type where one was named. The
// variables are the whole point of the call and the response echoes none of
// them, so an assertion on the decoded pipeline would pass just as well with
// the variables dropped on the floor.
func TestCreate_WithVariables(t *testing.T) {
	var body string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/pipeline" {
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("reading create body: %v", err)
				http.Error(w, "unreadable body", http.StatusInternalServerError)
				return
			}
			body = string(raw)
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":20,"iid":20,"project_id":42,
				"status":"created","source":"api","ref":"main","sha":"aaa",
				"name":"Pipeline with vars","duration":0,"queued_duration":0,
				"web_url":"https://gitlab.example.com/-/pipelines/20",
				"created_at":"2026-03-01T10:00:00Z","updated_at":"2026-03-01T10:00:00Z"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42",
		Ref:       "main",
		Variables: []VariableOptionInput{
			{Key: "CI_VAR", Value: "hello", VariableType: "env_var"},
			{Key: "SECRET_FILE", Value: "/tmp/secret", VariableType: "file"},
			{Key: "DEFAULT_TYPE", Value: "val"},
		},
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.ID != 20 {
		t.Errorf("ID = %d, want 20", out.ID)
	}
	if out.Status != "created" {
		t.Errorf("Status = %q, want %q", out.Status, "created")
	}
	sent := map[string]string{
		"the first key":                  `"key":"CI_VAR"`,
		"the first value":                `"value":"hello"`,
		"an env_var type":                `"variable_type":"env_var"`,
		"the file key":                   `"key":"SECRET_FILE"`,
		"a file type":                    `"variable_type":"file"`,
		"the key whose type was omitted": `"key":"DEFAULT_TYPE"`,
	}
	for name, want := range sent {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(body, want) {
				t.Errorf("create body missing %s (%s):\n%s", name, want, body)
			}
		})
	}
	// A variable that named no type must carry none: GitLab defaults it to
	// env_var, and sending variable_type="" instead is a value the caller
	// never asked for.
	t.Run("no empty variable_type for the variable that named none", func(t *testing.T) {
		if strings.Contains(body, `"variable_type":""`) {
			t.Errorf("create body sent an empty variable_type:\n%s", body)
		}
	})
}

// TestCreate_NoVariables_SendsNoVariablesKey is the other side of the guard
// around them: a create naming no variable must leave the key out rather than
// send an empty array for GitLab to interpret.
func TestCreate_NoVariables_SendsNoVariablesKey(t *testing.T) {
	var body string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/pipeline" {
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("reading create body: %v", err)
				http.Error(w, "unreadable body", http.StatusInternalServerError)
				return
			}
			body = string(raw)
			testutil.RespondJSON(w, http.StatusCreated, pipelineDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	if _, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Ref: "main"}); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if strings.Contains(body, "variables") {
		t.Errorf("create body carried a variables key with none given:\n%s", body)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown
// ---------------------------------------------------------------------------.

// listHints is the guidance section every pipeline list closes with.
const listHints = "\n---\n💡 **Next steps:**\n" +
	"- When presenting these results, always include the clickable links from the table so the user can navigate to GitLab\n" +
	"- Use action 'pipeline.get' to see one pipeline in full\n" +
	"- Use action 'job.list' to see the jobs of a pipeline\n"

// TestFormatListMarkdown_WithPipelines checks the whole list rendering: the
// heading counting the total GitLab reported, one linked row per pipeline with
// its status glyph and abbreviated SHA, the pagination footer, and the
// guidance section.
func TestFormatListMarkdown_WithPipelines(t *testing.T) {
	out := ListOutput{
		Pipelines: []Output{
			{ID: 1, Status: "success", Source: "push", Ref: "main", SHA: "abc123def456", WebURL: "https://gitlab.example.com/-/pipelines/1"},
			{ID: 2, Status: "failed", Source: "web", Ref: "develop", SHA: "short", WebURL: "https://gitlab.example.com/-/pipelines/2"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}
	want := "## Pipelines (2)\n\n" +
		"| ID | Status | Source | Ref | SHA |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| [#1](https://gitlab.example.com/-/pipelines/1) | ✅ success | push | main | abc123de |\n" +
		"| [#2](https://gitlab.example.com/-/pipelines/2) | ❌ failed | web | develop | short |\n" +
		"\nPage 1 of 1 | 2 items total | 20 per page\n" +
		listHints
	if got := FormatListMarkdown(out); got != want {
		t.Errorf("FormatListMarkdown()\n got %q\nwant %q", got, want)
	}
}

// TestFormatListMarkdown_RowWithNoStatus_LeavesTheCellEmpty checks the status
// cell of a row GitLab sent no status on. The glyph is chosen from the status
// word, so rendering one for the empty string puts a verdict in the cell that
// GitLab never gave; the cell stays empty instead.
func TestFormatListMarkdown_RowWithNoStatus_LeavesTheCellEmpty(t *testing.T) {
	out := ListOutput{
		Pipelines: []Output{
			{ID: 1, Status: "   ", Source: "push", Ref: "main", SHA: "abc123", WebURL: "https://gitlab.example.com/-/pipelines/1"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 1, Page: 1, PerPage: 20, TotalPages: 1},
	}
	const wantRow = "| [#1](https://gitlab.example.com/-/pipelines/1) |  | push | main | abc123 |\n"
	if got := FormatListMarkdown(out); !strings.Contains(got, wantRow) {
		t.Errorf("FormatListMarkdown()\n got %q\nwant a row %q", got, wantRow)
	}
}

// TestFormatListMarkdown_Empty checks that an empty page is the one sentence
// and nothing else: no heading counting zero above it, and no table header.
func TestFormatListMarkdown_Empty(t *testing.T) {
	out := ListOutput{
		Pipelines:  []Output{},
		Pagination: toolutil.PaginationOutput{},
	}
	const want = "No pipelines found.\n"
	if got := FormatListMarkdown(out); got != want {
		t.Errorf("FormatListMarkdown(empty)\n got %q\nwant %q", got, want)
	}
}

// TestFormatListMarkdown_KeysetPageCountsTheRowsShown checks the heading of a
// keyset page, which carries no total: it counts the rows shown and says more
// follow, rather than the "(0)" a missing total used to print above a table of
// rows.
func TestFormatListMarkdown_KeysetPageCountsTheRowsShown(t *testing.T) {
	out := ListOutput{
		Pipelines: []Output{
			{ID: 42, Status: "running", Source: "push", Ref: "main", SHA: "abc12345", WebURL: "https://gitlab.example.com/-/pipelines/42"},
		},
		Pagination: toolutil.PaginationOutput{HasMore: true},
	}
	want := "## Pipelines (1 shown, more available)\n\n" +
		"| ID | Status | Source | Ref | SHA |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| [#42](https://gitlab.example.com/-/pipelines/42) | 🔵 running | push | main | abc12345 |\n" +
		listHints
	if got := FormatListMarkdown(out); got != want {
		t.Errorf("FormatListMarkdown(keyset)\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatDetailMarkdown
// ---------------------------------------------------------------------------.

// TestFormatDetailMarkdown_Full verifies FormatDetailMarkdown when full.
func TestFormatDetailMarkdown_Full(t *testing.T) {
	out := DetailOutput{
		ID:             99,
		IID:            99,
		ProjectID:      42,
		Status:         "success",
		Source:         "push",
		Ref:            "main",
		SHA:            "abc123",
		BeforeSHA:      "000",
		Name:           "Full Pipeline",
		Tag:            true,
		YamlErrors:     "some error",
		Duration:       new(int64(300)),
		QueuedDuration: new(int64(15)),
		Coverage:       "92.5",
		DetailedStatus: &StatusOutput{
			Icon: "status_success", Text: "passed", Label: "passed",
			Group: "success", Tooltip: "passed", HasDetails: true,
		},
		WebURL:      "https://gitlab.example.com/-/pipelines/99",
		CreatedAt:   "2026-03-01T10:00:00Z",
		UpdatedAt:   "2026-03-01T10:05:00Z",
		StartedAt:   "2026-03-01T10:00:05Z",
		FinishedAt:  "2026-03-01T10:05:00Z",
		CommittedAt: "2026-02-28T09:00:00Z",
		User:        &toolutil.BasicUserOutput{Username: "testuser"},
	}
	want := "## ✅ Pipeline #99: success\n\n" +
		"- **IID**: 99\n" +
		"- **Source**: push\n" +
		"- **Ref**: main\n" +
		"- **Tag**: ✅\n" +
		"- **SHA**: `abc123`\n" +
		"- **Before SHA**: `000`\n" +
		"- **Name**: Full Pipeline\n" +
		"- **Detailed Status**: passed\n" +
		"- **Duration**: 300s\n" +
		"- **Queued**: 15s\n" +
		"- **Coverage**: 92.5%\n" +
		"- **YAML Errors**: some error\n" +
		"- **User**: @testuser\n" +
		"- **Created**: 1 Mar 2026 10:00 UTC\n" +
		"- **Started**: 1 Mar 2026 10:00 UTC\n" +
		"- **Finished**: 1 Mar 2026 10:05 UTC\n" +
		"- **URL**: <https://gitlab.example.com/-/pipelines/99>\n" +
		detailHints
	if got := FormatDetailMarkdown(out); got != want {
		t.Errorf("FormatDetailMarkdown(full)\n got %q\nwant %q", got, want)
	}
}

// detailHints is the guidance section the pipeline card closes with.
const detailHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'job.list' to see the jobs of this pipeline\n" +
	"- Use action 'pipeline.variables' to see the variables it ran with\n" +
	"- Use action 'pipeline.test_report' to see its test results\n"

// TestFormatDetailMarkdown_Minimal checks that a pipeline GitLab sent little
// about renders only the rows it answered: no label stands without a value.
func TestFormatDetailMarkdown_Minimal(t *testing.T) {
	out := DetailOutput{
		ID:     1,
		Status: "pending",
		Source: "web",
		Ref:    "dev",
		SHA:    "xyz",
		WebURL: "https://gitlab.example.com/-/pipelines/1",
	}
	want := "## 🟡 Pipeline #1: pending\n\n" +
		"- **IID**: 0\n" +
		"- **Source**: web\n" +
		"- **Ref**: dev\n" +
		"- **Tag**: ❌\n" +
		"- **SHA**: `xyz`\n" +
		"- **URL**: <https://gitlab.example.com/-/pipelines/1>\n" +
		detailHints
	if got := FormatDetailMarkdown(out); got != want {
		t.Errorf("FormatDetailMarkdown(minimal)\n got %q\nwant %q", got, want)
	}
}

// TestFormatDetailMarkdown_ArchivedIsMarked checks that an archived pipeline
// says so twice over — in the heading and as a row — since an archived
// pipeline can be neither retried nor cancelled and nothing else in the card
// would tell a reader that.
func TestFormatDetailMarkdown_ArchivedIsMarked(t *testing.T) {
	out := DetailOutput{
		ID:       7,
		Status:   "success",
		Ref:      "main",
		SHA:      "abc",
		Archived: true,
		WebURL:   "https://gitlab.example.com/-/pipelines/7",
	}
	want := "## ✅ Pipeline #7: success 📦\n\n" +
		"- **IID**: 0\n" +
		"- **Ref**: main\n" +
		"- **Tag**: ❌\n" +
		"- **SHA**: `abc`\n" +
		"- 📦 **Archived**\n" +
		"- **URL**: <https://gitlab.example.com/-/pipelines/7>\n" +
		detailHints
	if got := FormatDetailMarkdown(out); got != want {
		t.Errorf("FormatDetailMarkdown(archived)\n got %q\nwant %q", got, want)
	}
}

// TestFormatDetailMarkdown_HostileValuesStayInTheirRow checks what a value
// GitLab could carry does to the card: a ref that ends a table cell, a name
// that opens a heading and a SHA that spells an HTML anchor all stay inside
// the row that shows them.
//
// The SHA is a code span, and a code span's content is literal: the anchor is
// shown as the text it is, and MdCodeSpan sizes the fence so the value cannot
// close the span it sits in. The runtime scan reports the anchor's bytes as a
// raw tag because it reads the line rather than the span; the assertion below
// is what the reader actually sees.
func TestFormatDetailMarkdown_HostileValuesStayInTheirRow(t *testing.T) {
	out := DetailOutput{
		ID:     4,
		Status: "success",
		Ref:    "a|b",
		SHA:    `<a href="http://attacker.invalid">click</a>`,
		Name:   "x\r\n## injected heading",
		WebURL: "https://gitlab.example.com/-/pipelines/4",
	}
	want := "## ✅ Pipeline #4: success\n\n" +
		"- **IID**: 0\n" +
		"- **Ref**: a&#124;b\n" +
		"- **Tag**: ❌\n" +
		"- **SHA**: `<a href=\"http://attacker.invalid\">click</a>`\n" +
		"- **Name**: x ## injected heading\n" +
		"- **URL**: <https://gitlab.example.com/-/pipelines/4>\n" +
		detailHints
	if got := FormatDetailMarkdown(out); got != want {
		t.Errorf("FormatDetailMarkdown(hostile)\n got %q\nwant %q", got, want)
	}
}

// TestFormatDetailMarkdown_DetailedStatusOnlyWhenItSaysMore checks that the
// detailed status is written only when it differs from the status word already
// on the card: GitLab sends "success" as "passed" for every successful
// pipeline, and a row repeating that says nothing.
func TestFormatDetailMarkdown_DetailedStatusOnlyWhenItSaysMore(t *testing.T) {
	base := DetailOutput{ID: 3, Status: "failed", Ref: "main", SHA: "abc", WebURL: "https://gitlab.example.com/-/pipelines/3"}
	cases := []struct {
		name  string
		label string
		want  string
	}{
		{name: "same word", label: "Failed", want: ""},
		{name: "says more", label: "failed (allowed to fail)", want: "- **Detailed Status**: failed (allowed to fail)\n"},
		{name: "absent", label: "", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := base
			out.DetailedStatus = &StatusOutput{Label: tc.label}
			md := FormatDetailMarkdown(out)
			row := "- **Detailed Status**: " + tc.label + "\n"
			if tc.want == "" && strings.Contains(md, "**Detailed Status**") {
				t.Errorf("detailed status row written for label %q:\n%s", tc.label, md)
			}
			if tc.want != "" && !strings.Contains(md, row) {
				t.Errorf("missing %q:\n%s", row, md)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// FormatVariablesMarkdown
// ---------------------------------------------------------------------------.

// TestFormatVariablesMarkdown_WithData verifies FormatVariablesMarkdown when with data.
func TestFormatVariablesMarkdown_WithData(t *testing.T) {
	out := VariablesOutput{
		Variables: []VariableOutput{
			{Key: "CI_VAR", Value: "hello", VariableType: "env_var", Raw: false},
			{Key: "SECRET_FILE", Value: "/tmp/secret", VariableType: "file", Raw: true},
		},
	}
	want := "## Pipeline Variables (2)\n\n" +
		"| Key | Value | Type | Raw |\n" +
		"| --- | --- | --- | --- |\n" +
		"| CI_VAR | hello | env_var | " + toolutil.BoolEmoji(false) + " |\n" +
		"| SECRET_FILE | /tmp/secret | file | " + toolutil.BoolEmoji(true) + " |\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'pipeline.get' to see the pipeline these variables ran\n"
	if got := FormatVariablesMarkdown(out); got != want {
		t.Errorf("FormatVariablesMarkdown()\n got %q\nwant %q", got, want)
	}
}

// TestFormatVariablesMarkdown_Empty checks that a pipeline with no variables
// renders the one sentence: the heading counting zero above it said the same
// thing twice.
func TestFormatVariablesMarkdown_Empty(t *testing.T) {
	const want = "No pipeline variables found.\n"
	if got := FormatVariablesMarkdown(VariablesOutput{Variables: nil}); got != want {
		t.Errorf("FormatVariablesMarkdown(empty)\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatTestReportMarkdown
// ---------------------------------------------------------------------------.

// TestFormatTestReportMarkdown_WithSuites verifies FormatTestReportMarkdown when with suites.
func TestFormatTestReportMarkdown_WithSuites(t *testing.T) {
	out := TestReportOutput{
		TotalTime:    120.5,
		TotalCount:   10,
		SuccessCount: 8,
		FailedCount:  1,
		SkippedCount: 1,
		ErrorCount:   0,
		TestSuites: []TestSuiteOutput{
			{
				Name: "Unit Tests", TotalTime: 60.0, TotalCount: 5, SuccessCount: 4, FailedCount: 1, SkippedCount: 0, ErrorCount: 0,
				TestCases: []TestCaseOutput{
					{Status: "failed", Name: "adds", Classname: "calc", File: "calc_test.go", ExecutionTime: 0.25, SystemOutput: "want 3, got 4"},
					{Status: statusSuccess, Name: "subtracts", Classname: "calc", ExecutionTime: 0.1},
				},
			},
			{Name: "Integration", TotalTime: 60.5, TotalCount: 5, SuccessCount: 4, FailedCount: 0, SkippedCount: 1, ErrorCount: 0},
		},
	}
	want := "## Pipeline Test Report\n\n" +
		"- **Total**: 10\n" +
		"- **Time**: 120.50s\n" +
		"- **Passed**: 8\n" +
		"- **Failed**: 1\n" +
		"- **Skipped**: 1\n" +
		"- **Errors**: 0\n" +
		"\n### Test Suites\n\n" +
		"| Suite | Total | Passed | Failed | Skipped | Errors | Time |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		"| Unit Tests | 5 | 4 | 1 | 0 | 0 | 60.00s |\n" +
		"| Integration | 5 | 4 | 0 | 1 | 0 | 60.50s |\n" +
		"\n### Failing Test Cases\n\n" +
		"| Suite | Status | Name | Classname | File | Time |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| Unit Tests | failed | adds | calc | calc_test.go | 0.25s |\n" +
		"\n### Unit Tests › adds\n\n```text\nwant 3, got 4\n```\n" +
		reportHints
	if got := FormatTestReportMarkdown(out); got != want {
		t.Errorf("FormatTestReportMarkdown()\n got %q\nwant %q", got, want)
	}
}

// reportHints is the guidance section the full test report closes with.
const reportHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'job.list' to see the jobs these suites ran in\n" +
	"- Use action 'job.trace' to read a failing job's log, up to its last 100 KB\n"

// TestFormatTestReportMarkdown_Empty checks that a report of zeros keeps every
// count row — a zero is an answer GitLab gave — and opens no suites section.
func TestFormatTestReportMarkdown_Empty(t *testing.T) {
	want := "## Pipeline Test Report\n\n" +
		"- **Total**: 0\n" +
		"- **Time**: 0.00s\n" +
		"- **Passed**: 0\n" +
		"- **Failed**: 0\n" +
		"- **Skipped**: 0\n" +
		"- **Errors**: 0\n" +
		reportHints
	if got := FormatTestReportMarkdown(TestReportOutput{}); got != want {
		t.Errorf("FormatTestReportMarkdown(empty)\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatTestReportSummaryMarkdown
// ---------------------------------------------------------------------------.

// TestFormatTestReportSummaryMarkdown_WithSuites verifies FormatTestReportSummaryMarkdown when with suites.
func TestFormatTestReportSummaryMarkdown_WithSuites(t *testing.T) {
	out := TestReportSummaryOutput{
		Total: TestReportTotalOutput{Time: 200.0, Count: 20, Success: 18, Failed: 1, Skipped: 1, Error: 0},
		TestSuites: []TestSuiteSummaryOutput{
			{Name: "Unit", TotalTime: 100.0, TotalCount: 10, SuccessCount: 9, FailedCount: 1, SkippedCount: 0, ErrorCount: 0, BuildIDs: []int64{101, 102}},
		},
	}
	want := "## Pipeline Test Report Summary\n\n" +
		"- **Total**: 20\n" +
		"- **Time**: 200.00s\n" +
		"- **Passed**: 18\n" +
		"- **Failed**: 1\n" +
		"- **Skipped**: 1\n" +
		"- **Errors**: 0\n" +
		"\n### Test Suites\n\n" +
		"| Suite | Total | Passed | Failed | Skipped | Errors | Time |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		"| Unit | 10 | 9 | 1 | 0 | 0 | 100.00s |\n" +
		summaryHints
	if got := FormatTestReportSummaryMarkdown(out); got != want {
		t.Errorf("FormatTestReportSummaryMarkdown()\n got %q\nwant %q", got, want)
	}
}

// summaryHints is the guidance section the summary closes with. It offers the
// full report's test cases, which the summary does not carry.
const summaryHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'pipeline.test_report' to see each suite's test cases and the output of the failing ones\n" +
	"- Use action 'job.list' to investigate failures job by job\n"

// TestFormatTestReportSummaryMarkdown_Empty checks the summary of a pipeline
// that ran no tests: every count row stays and no suites section opens.
func TestFormatTestReportSummaryMarkdown_Empty(t *testing.T) {
	want := "## Pipeline Test Report Summary\n\n" +
		"- **Total**: 0\n" +
		"- **Time**: 0.00s\n" +
		"- **Passed**: 0\n" +
		"- **Failed**: 0\n" +
		"- **Skipped**: 0\n" +
		"- **Errors**: 0\n" +
		summaryHints
	if got := FormatTestReportSummaryMarkdown(TestReportSummaryOutput{}); got != want {
		t.Errorf("FormatTestReportSummaryMarkdown(empty)\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// ActionSpecs route coverage
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata verifies canonical metadata for pipeline actions.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	specs := ActionSpecs(client)
	byTool := pipelineSpecsByTool(t, specs)

	if len(specs) != 14 {
		t.Fatalf("len(ActionSpecs) = %d, want 14", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "pipelines" {
			t.Fatalf("OwnerPackage for %s = %q, want pipelines", spec.Name, spec.OwnerPackage)
		}
	}
}

// ---------------------------------------------------------------------------
// ActionSpecsCallAllRoutes — route coverage for all 12 tools
// ---------------------------------------------------------------------------.

// TestActionSpecs_CallAllRoutes validates pipeline routes across multiple scenarios.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := newPipelinesRouteSpecs(t)

	tools := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"list", "gitlab_pipeline_list", map[string]any{"project_id": "1"}},
		{"list_mine", "gitlab_pipeline_list_mine", map[string]any{}},
		{"list_with_user", "gitlab_pipeline_list_with_user", map[string]any{"project_path": "g/p"}},
		{"get", "gitlab_pipeline_get", map[string]any{"project_id": "1", "pipeline_id": 1}},
		{"cancel", "gitlab_pipeline_cancel", map[string]any{"project_id": "1", "pipeline_id": 1}},
		{"retry", "gitlab_pipeline_retry", map[string]any{"project_id": "1", "pipeline_id": 1}},
		{"delete", "gitlab_pipeline_delete", map[string]any{"project_id": "1", "pipeline_id": 1}},
		{"variables", "gitlab_pipeline_variables", map[string]any{"project_id": "1", "pipeline_id": 1}},
		{"test_report", "gitlab_pipeline_test_report", map[string]any{"project_id": "1", "pipeline_id": 1}},
		{"test_report_summary", "gitlab_pipeline_test_report_summary", map[string]any{"project_id": "1", "pipeline_id": 1}},
		{"latest", "gitlab_pipeline_latest", map[string]any{"project_id": "1"}},
		{"create", "gitlab_pipeline_create", map[string]any{"project_id": "1", "ref": "main"}},
		{"update_metadata", "gitlab_pipeline_update_metadata", map[string]any{"project_id": "1", "pipeline_id": 1, "name": "new"}},
		{"wait", "gitlab_pipeline_wait", map[string]any{"project_id": "1", "pipeline_id": 1, "timeout_seconds": 1}},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			result, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.tool, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.tool)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------.

// newPipelinesRouteSpecs constructs pipelines route specs test fixtures.
func newPipelinesRouteSpecs(t *testing.T) map[string]toolutil.ActionSpec {
	t.Helper()

	pipelineJSON := `{"id":1,"iid":1,"project_id":1,"status":"success","source":"push","ref":"main","sha":"abc123","name":"Pipeline","duration":120,"queued_duration":5,"web_url":"https://gitlab.example.com/-/pipelines/1","created_at":"2026-03-01T10:00:00Z","updated_at":"2026-03-01T10:05:00Z"}`

	handler := http.NewServeMux()

	// List pipelines
	handler.HandleFunc("GET /api/v4/projects/1/pipelines", func(w http.ResponseWriter, r *http.Request) {
		// Distinguish "latest" subpath
		if strings.HasSuffix(r.URL.Path, "/pipelines/latest") {
			testutil.RespondJSON(w, http.StatusOK, pipelineJSON)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[`+pipelineJSON+`]`)
	})

	// The caller's pipelines across projects
	handler.HandleFunc("GET /api/v4/pipelines", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+pipelineJSON+`]`)
	})

	// A project's pipelines with the user of each, over GraphQL
	handler.HandleFunc("POST /api/graphql", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, `{"project":{"pipelines":{"nodes":[],"pageInfo":{"hasNextPage":false,"hasPreviousPage":false}}}}`)
	})

	// Latest pipeline (specific path registered before generic /pipelines/{id})
	handler.HandleFunc("GET /api/v4/projects/1/pipelines/latest", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, pipelineJSON)
	})

	// Get pipeline
	handler.HandleFunc("GET /api/v4/projects/1/pipelines/1", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, pipelineJSON)
	})

	// Cancel pipeline
	handler.HandleFunc("POST /api/v4/projects/1/pipelines/1/cancel", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, pipelineJSON)
	})

	// Retry pipeline
	handler.HandleFunc("POST /api/v4/projects/1/pipelines/1/retry", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, pipelineJSON)
	})

	// Delete pipeline
	handler.HandleFunc("DELETE /api/v4/projects/1/pipelines/1", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// Pipeline variables
	handler.HandleFunc("GET /api/v4/projects/1/pipelines/1/variables", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"key":"CI_VAR","value":"hello","variable_type":"env_var"}]`)
	})

	// Pipeline test report
	handler.HandleFunc("GET /api/v4/projects/1/pipelines/1/test_report", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"total_time":10.0,"total_count":5,"success_count":5,"failed_count":0,"skipped_count":0,"error_count":0,"test_suites":[]}`)
	})

	// Pipeline test report summary
	handler.HandleFunc("GET /api/v4/projects/1/pipelines/1/test_report_summary", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"total":{"time":10.0,"count":5,"success":5,"failed":0,"skipped":0,"error":0},"test_suites":[]}`)
	})

	// Create pipeline
	handler.HandleFunc("POST /api/v4/projects/1/pipeline", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, pipelineJSON)
	})

	// Update pipeline metadata
	handler.HandleFunc("PUT /api/v4/projects/1/pipelines/1/metadata", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, pipelineJSON)
	})

	client := testutil.NewTestClient(t, handler)
	return pipelineSpecsByTool(t, ActionSpecs(client))
}

// TestPipelineCancel_403Hint verifies that Cancel returns a WrapErrWithHint
// error when the API returns 403 Forbidden.
func TestPipelineCancel_403Hint(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	_, err := Cancel(context.Background(), client, ActionInput{ProjectID: "1", PipelineID: 1})
	if err == nil {
		t.Fatal("expected error for 403")
	}
	if !strings.Contains(err.Error(), "pipeline may have already completed") {
		t.Errorf("error should contain hint, got: %v", err)
	}
}

// TestPipelineCancel_Non403Error verifies that Cancel returns a
// WrapErrWithMessage for non-403 API errors.
func TestPipelineCancel_Non403Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnprocessableEntity, `{"message":"server error"}`)
	}))
	_, err := Cancel(context.Background(), client, ActionInput{ProjectID: "1", PipelineID: 1})
	if err == nil {
		t.Fatal("expected error for 500")
	}
	if strings.Contains(err.Error(), "pipeline may have already completed") {
		t.Error("non-403 error should not contain 403-specific hint")
	}
}

// TestPipelineRetry_403Hint verifies that Retry returns a WrapErrWithHint
// error when the API returns 403 Forbidden.
func TestPipelineRetry_403Hint(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	_, err := Retry(context.Background(), client, ActionInput{ProjectID: "1", PipelineID: 1})
	if err == nil {
		t.Fatal("expected error for 403")
	}
	if !strings.Contains(err.Error(), "pipeline may still be running") {
		t.Errorf("error should contain hint, got: %v", err)
	}
}

// TestPipelineRetry_Non403Error verifies that Retry returns a
// WrapErrWithMessage for non-403 API errors.
func TestPipelineRetry_Non403Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnprocessableEntity, `{"message":"server error"}`)
	}))
	_, err := Retry(context.Background(), client, ActionInput{ProjectID: "1", PipelineID: 1})
	if err == nil {
		t.Fatal("expected error for 500")
	}
	if strings.Contains(err.Error(), "pipeline may still be running") {
		t.Error("non-403 error should not contain 403-specific hint")
	}
}

// TestPipelineCreate_400Hint verifies that Create returns a WrapErrWithHint
// error when the API returns 400 Bad Request.
func TestPipelineCreate_400Hint(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"400 Bad Request"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: "1", Ref: "main"})
	if err == nil {
		t.Fatal("expected error for 400")
	}
	if !strings.Contains(err.Error(), "gitlab-ci.yml") {
		t.Errorf("error should contain hint, got: %v", err)
	}
}

// TestActionSpecs_Get404NotFound verifies the get route returns a not-found output when the API returns 404.
func TestActionSpecs_Get404NotFound(t *testing.T) {
	handler := http.NewServeMux()
	handler.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := pipelineSpecsByTool(t, ActionSpecs(client))

	// JSON numbers of eight digits, which reach the route as float64s: %v
	// named them 3.1234567e+07 and 1.2345678e+07.
	result, err := byTool["gitlab_pipeline_get"].Route.Handler(t.Context(),
		map[string]any{"project_id": float64(12345678), "pipeline_id": float64(31234567)})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	if notFound, ok := result.(pipelineNotFoundOutput); !ok || notFound.Identifier != "ID 31234567 in project 12345678" {
		t.Fatalf("result = %#v, want pipelineNotFoundOutput naming ID 31234567 in project 12345678", result)
	}
}

// TestActionSpecs_GetErrorOtherThan404_IsReported verifies the get route turns
// only a 404 into the not-found card. A 403 says the caller may not look and a
// 500 says GitLab broke; answering either with "pipeline not found" sends a
// model off to correct an identifier that was right all along.
func TestActionSpecs_GetErrorOtherThan404_IsReported(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}))
			byTool := pipelineSpecsByTool(t, ActionSpecs(client))

			result, err := byTool["gitlab_pipeline_get"].Route.Handler(t.Context(), map[string]any{"project_id": "1", "pipeline_id": 1})
			if err == nil {
				t.Fatalf("Route.Handler() = %#v with no error, want the %d reported", result, status)
			}
			if _, ok := result.(pipelineNotFoundOutput); ok {
				t.Errorf("Route.Handler() answered the not-found card for %d", status)
			}
		})
	}
}

// TestCatalogSurface_DeleteConfirmDeclined verifies the delete handler returns
// early when the user declines the confirmation prompt.
func TestCatalogSurface_DeleteConfirmDeclined(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	byTool := pipelineSpecsByTool(t, ActionSpecs(client))
	toolutil.RegisterSurfaceToolFromSpec(server, byTool["gitlab_pipeline_delete"], toolutil.SurfaceToolRegisterOptions{
		Description: "Test pipeline destructive confirmation.",
		Icons:       toolutil.IconPipeline,
	})

	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	serverSession, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "decline"}, nil
		},
	})
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		session.Close()
		_ = serverSession.Wait()
	})

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "gitlab_pipeline_delete",
		Arguments: map[string]any{"project_id": "1", "pipeline_id": 1},
	})
	if err != nil {
		t.Fatalf("CallTool error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result for declined delete")
	}
}

// TestActionSpecs_DeleteAPIError verifies the delete route returns
// an error when the delete API call fails.
func TestActionSpecs_DeleteAPIError(t *testing.T) {
	handler := http.NewServeMux()
	handler.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := pipelineSpecsByTool(t, ActionSpecs(client))

	if _, err := byTool["gitlab_pipeline_delete"].Route.Handler(t.Context(), map[string]any{"project_id": "1", "pipeline_id": 1}); err == nil {
		t.Fatal("expected route error from delete API failure")
	}
}

// TestActionSpecs_PipelineGetRoute verifies the canonical pipeline get route output.
func TestActionSpecs_PipelineGetRoute(t *testing.T) {
	const respJSON = `{"id":100,"project_id":42,"status":"success","ref":"main","sha":"abc","web_url":"https://gitlab.example.com/g/p/-/pipelines/100"}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v4/projects/42/pipelines/100") {
			testutil.RespondJSON(w, http.StatusOK, respJSON)
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := pipelineSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_pipeline_get"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "pipeline_id": 100})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(DetailOutput)
	if !ok {
		t.Fatalf("result type = %T, want DetailOutput", result)
	}
	if out.ID != 100 || out.ProjectID != 42 {
		t.Fatalf("pipeline output = %#v, want ID 100 project 42", out)
	}
}

// pipelineSpecsByTool supports pipeline specs by tool assertions in pipelines tests.
func pipelineSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}

// ---------------------------------------------------------------------------
// 1:1 audit additions: keyset pagination, pipeline inputs, sub-object mirrors
// ---------------------------------------------------------------------------.

// TestCreate_WithInputs verifies Create serializes typed pipeline inputs and
// sends them in the request body.
func TestCreate_WithInputs(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/pipeline" {
			body, _ := io.ReadAll(r.Body)
			for _, want := range []string{`"environment":"production"`, `"replicas":3`, `"debug":false`, `"regions":["us","eu"]`} {
				t.Run(want, func(t *testing.T) {
					if !strings.Contains(string(body), want) {
						t.Errorf("request body missing %q:\n%s", want, body)
					}
				})
			}
			testutil.RespondJSON(w, http.StatusCreated, pipelineDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42",
		Ref:       "main",
		Inputs: map[string]any{
			"environment": "production",
			"replicas":    float64(3),
			"debug":       false,
			"regions":     []any{"us", "eu"},
		},
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.ID != 10 {
		t.Errorf(fmtIDWant10, out.ID)
	}
}

// TestCreate_WithInvalidInputs verifies Create rejects unsupported input value
// types before issuing the API call.
func TestCreate_WithInvalidInputs(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42",
		Ref:       "main",
		Inputs:    map[string]any{"bad": map[string]any{"nested": true}},
	})
	if err == nil {
		t.Fatal("expected error for unsupported input value type")
	}
}

// TestCreate_NoInputs_SendsNoInputsKey holds what a caller who gave no inputs
// sends: no inputs key at all. The inputs are converted whatever the caller
// gave, and an empty conversion is left out only because the option carries
// omitempty, so this is the test that notices if either stops being true.
func TestCreate_NoInputs_SendsNoInputsKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v4/projects/42/pipeline" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Ref    string          `json:"ref"`
			Inputs json.RawMessage `json:"inputs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("request body does not decode: %v", err)
		}
		if body.Ref != "main" {
			t.Errorf("ref = %q, want main", body.Ref)
		}
		if body.Inputs != nil {
			t.Errorf("inputs = %s, want none sent when the caller gave none", body.Inputs)
		}
		testutil.RespondJSON(w, http.StatusCreated, pipelineDetailJSON)
	}))

	out, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Ref: "main"})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.ID != 10 {
		t.Errorf(fmtIDWant10, out.ID)
	}
}

// TestDetailedStatusOutput_Illustration verifies that a pipeline get mirrors
// the illustration inside detailed_status and the whole user GitLab sent,
// creation time included, rather than dropping the nested objects the
// formatter does not render.
func TestDetailedStatusOutput_Illustration(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{
			"id":5,"iid":5,"project_id":42,"status":"failed","source":"push",
			"ref":"main","sha":"abc","web_url":"https://gitlab.example.com/p/-/pipelines/5",
			"created_at":"2026-03-01T10:00:00Z","updated_at":"2026-03-01T10:00:00Z",
			"detailed_status":{"icon":"status_failed","illustration":{"image":"err.svg"}},
			"user":{"id":7,"username":"u","name":"User","state":"active","web_url":"https://gitlab.example.com/u","created_at":"2025-01-02T03:04:05Z"}
		}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 5})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.DetailedStatus == nil || out.DetailedStatus.Illustration == nil || out.DetailedStatus.Illustration.Image != "err.svg" {
		t.Errorf("illustration not mirrored: %+v", out.DetailedStatus)
	}
	if out.User == nil || out.User.ID != 7 {
		t.Errorf("user not fully mirrored: %+v", out.User)
	}
}

// TestGet_EmbeddedUser_IsPublishedWhole pins that the user who ran a pipeline,
// which GitLab renders with UserBasic, carries the public_email and locked
// client-go's BasicUser does not model.
func TestGet_EmbeddedUser_IsPublishedWhole(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/pipelines/1" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"iid":1,"status":"success","user":`+testutil.EmbeddedUserJSON+`}`)
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "get", Users: 1, Call: func() (any, error) { return Get(t.Context(), client, GetInput{ProjectID: "42", PipelineID: 1}) }},
	})
}

// yamlErrorsCases are the three things a caller can say with yaml_errors.
// GitLab keeps the pipelines with YAML errors for true, those without for
// false, and both when it is left out, so a false the handler dropped listed
// the ones the caller asked to leave out.
var yamlErrorsCases = []testutil.PresenceCase{
	{Name: "left out", Want: map[string]string{"yaml_errors": ""}},
	{Name: "without errors", Params: map[string]any{"yaml_errors": false}, Want: map[string]string{"yaml_errors": "false"}},
	{Name: "with errors", Params: map[string]any{"yaml_errors": true}, Want: map[string]string{"yaml_errors": "true"}},
}

// TestPipelineList_YamlErrors_TellsFalseFromLeftOut holds the filter of the
// pipeline list to [yamlErrorsCases].
func TestPipelineList_YamlErrors_TellsFalseFromLeftOut(t *testing.T) {
	testutil.AssertPresence(t, map[string]any{"project_id": "42"}, yamlErrorsCases, func(t *testing.T, params map[string]any) testutil.Carried {
		t.Helper()
		input, err := toolutil.UnmarshalParams[ListInput](params)
		if err != nil {
			t.Fatalf("UnmarshalParams() error: %v", err)
		}
		client, recorder := testutil.RecordQueries(t, `[]`)
		if _, err = List(t.Context(), client, input); err != nil {
			t.Fatalf("List() error: %v", err)
		}
		return recorder.Param
	})
}

// TestPipelineList_EveryOfferedFilter_ReachesTheQuery sends every filter and
// the page pipeline.list offers in one call (the ordering keys are held by the
// tests of the list's order) and asserts that each reaches the query of
// GET /projects/:id/pipelines under the key GitLab declares, so the request
// record carries every param the input offers.
func TestPipelineList_EveryOfferedFilter_ReachesTheQuery(t *testing.T) {
	want := map[string]string{
		"scope": "finished", "status": statusSuccess, "source": "push", "ref": "main",
		"sha": "abc123", "name": "Build", "username": "testuser", "yaml_errors": "true",
		"created_after": "2026-01-01T00:00:00Z", "created_before": "2026-12-31T23:59:59Z",
		"updated_after": "2026-06-01T00:00:00Z", "updated_before": "2026-12-31T00:00:00Z",
		"page": "2", "per_page": "50",
	}
	client, recorder := testutil.RecordQueries(t, `[]`)

	_, err := List(context.Background(), client, ListInput{
		ProjectID: "42", Scope: "finished", Status: statusSuccess, Source: "push", Ref: "main",
		SHA: "abc123", Name: "Build", Username: "testuser", YamlErrors: new(true),
		CreatedAfter: "2026-01-01T00:00:00Z", CreatedBefore: "2026-12-31T23:59:59Z",
		UpdatedAfter: "2026-06-01T00:00:00Z", UpdatedBefore: "2026-12-31T00:00:00Z",
		Page: 2, PerPage: 50,
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if got := recorder.Path(); got != pathProjectPipelines {
		t.Fatalf("path = %q, want %q", got, pathProjectPipelines)
	}
	for key, value := range want {
		t.Run(key, func(t *testing.T) {
			if got, sent := recorder.Param(key); !sent || got != value {
				t.Errorf("query %s = %q (sent %t), want %q", key, got, sent, value)
			}
		})
	}
}
