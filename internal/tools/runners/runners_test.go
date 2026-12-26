// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// runners_test.go contains unit tests for the runner MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package runners

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/jobs"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// errExpMissingProjectID identifies the err exp missing project ID constant used by this package.
	errExpMissingProjectID = "expected error for missing project_id"
	// errExpectedNil identifies the err expected nil constant used by this package.
	errExpectedNil = "expected error, got nil"
	// errExpMissingRunnerID identifies the err exp missing runner ID constant used by this package.
	errExpMissingRunnerID = "expected error for missing runner_id"
	// errExpMissingToken identifies the err exp missing token constant used by this package.
	errExpMissingToken = "expected error for missing token"
	// pathRunners identifies the path runners constant used by this package.
	pathRunners = "/api/v4/runners"
	// pathRunner10 identifies the path runner 10 constant used by this package.
	pathRunner10 = "/api/v4/runners/10"
)

// TestGet_ReadsWhatTheSDKDoesNotModel verifies a runner carries, beside what
// client-go decoded, the three fields lib/api/entities/ci/runner.rb sends and
// gl.RunnerDetails does not: when it was created, who created it and the job
// execution status.
func TestGet_ReadsWhatTheSDKDoesNotModel(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"description":"my-runner","runner_type":"project_type","status":"online",`+
			`"created_at":"2025-05-03T00:00:00.000Z","created_by":{"id":2,"username":"owner","name":"Owner","locked":false},"job_execution_status":"idle",`+
			`"uuid":"0199d6a2-3c41-7e8b-9f2a-6b5c4d3e2f06"}`)
	}))

	out, err := Get(context.Background(), client, GetInput{RunnerID: 10})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.CreatedAt != "2025-05-03T00:00:00Z" || out.CreatedBy == nil || out.CreatedBy.Username != "owner" || out.JobExecutionStatus != "idle" ||
		out.UUID != "0199d6a2-3c41-7e8b-9f2a-6b5c4d3e2f06" {
		t.Errorf("Get() = %+v, want the captured fields", out)
	}
}

// TestGet_TokenExpiresAt_IsReadOffTheCaptureWhenSent verifies the token
// expiry lib/api/entities/ci/runner_details.rb sends from GitLab 19.5, which
// gl.RunnerDetails does not model, reaches the output and its card, and that a
// runner GitLab sent no expiry for (a caller not allowed the runner's
// sensitive data, or an older instance) carries none.
func TestGet_TokenExpiresAt_IsReadOffTheCaptureWhenSent(t *testing.T) {
	for _, tt := range []struct {
		name string
		body string
		want string
	}{
		{name: "sent", body: `{"id":10,"token_expires_at":"2026-12-31T23:59:59.000Z"}`, want: "2026-12-31T23:59:59Z"},
		{name: "not sent", body: `{"id":10}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.body)
			}))
			out, err := Get(context.Background(), client, GetInput{RunnerID: 10})
			if err != nil {
				t.Fatalf("Get() unexpected error: %v", err)
			}
			if out.TokenExpiresAt != tt.want {
				t.Errorf("TokenExpiresAt = %q, want %q", out.TokenExpiresAt, tt.want)
			}
			if card := FormatDetailsMarkdown(out); strings.Contains(card, "Token Expires") != (tt.want != "") {
				t.Errorf("card names a token expiry %t, want %t:\n%s", strings.Contains(card, "Token Expires"), tt.want != "", card)
			}
		})
	}
}

// TestList_ReadsWhatTheSDKDoesNotModel verifies a runner list pairs each row
// with the captured fields by position, and leaves created_by nil on a row
// GitLab sent without it.
func TestList_ReadsWhatTheSDKDoesNotModel(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"job_execution_status":"running","created_by":{"id":2,"username":"owner"},"uuid":"u-1"},{"id":2,"job_execution_status":"idle"}]`)
	}))

	out, err := List(context.Background(), client, ListInput{})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Runners) != 2 || out.Runners[0].JobExecutionStatus != "running" || out.Runners[0].CreatedBy == nil ||
		out.Runners[0].UUID != "u-1" || out.Runners[1].UUID != "" ||
		out.Runners[1].JobExecutionStatus != "idle" || out.Runners[1].CreatedBy != nil {
		t.Errorf("List() runners = %+v, want each paired with its captured fields", out.Runners)
	}
}

// TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported verifies the one
// failure the captured response adds to every handler that presents a
// runner: GitLab's answer decodes for the SDK and not for the fields read
// beside it, and the handler reports it rather than swallowing it, on a
// runner alone and on each list of them.
func TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := `{"id":10,"description":"my-runner","created_at":"not-a-time"}`
		if r.Method == http.MethodGet && !strings.HasSuffix(r.URL.Path, "/runners/10") {
			body = "[" + body + "]"
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error { _, err := List(context.Background(), client, ListInput{}); return err }},
		{Name: "list all", Call: func() error { _, err := ListAll(context.Background(), client, ListAllInput{}); return err }},
		{Name: "list project", Call: func() error {
			_, err := ListProject(context.Background(), client, ListProjectInput{ProjectID: "1"})
			return err
		}},
		{Name: "list group", Call: func() error {
			_, err := ListGroup(context.Background(), client, ListGroupInput{GroupID: "1"})
			return err
		}},
		{Name: "get", Call: func() error { _, err := Get(context.Background(), client, GetInput{RunnerID: 10}); return err }},
		{Name: "update", Call: func() error {
			_, err := Update(context.Background(), client, UpdateInput{RunnerID: 10, Description: new("x")})
			return err
		}},
		{Name: "enable project", Call: func() error {
			_, err := EnableProject(context.Background(), client, EnableProjectInput{ProjectID: "1", RunnerID: 10})
			return err
		}},
		{Name: "register", Call: func() error {
			_, err := Register(context.Background(), client, RegisterInput{Token: "glrt-tok"})
			return err
		}},
	})
}

// ---------------------------------------------------------------------------
// List
// ---------------------------------------------------------------------------.

// TestList_Success verifies List when success.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathRunners && r.Method == http.MethodGet {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":1,"description":"runner-1","name":"r1","paused":false,"is_shared":true,"runner_type":"instance_type","online":true,"status":"online"},
				{"id":2,"description":"runner-2","name":"r2","paused":true,"is_shared":false,"runner_type":"project_type","online":false,"status":"offline"}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := List(context.Background(), client, ListInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Runners) != 2 {
		t.Fatalf("expected 2 runners, got %d", len(out.Runners))
	}
	if out.Runners[0].ID != 1 {
		t.Errorf("Runners[0].ID = %d, want 1", out.Runners[0].ID)
	}
	if out.Runners[0].Status != "online" {
		t.Errorf("Runners[0].Status = %q, want %q", out.Runners[0].Status, "online")
	}
	if out.Runners[0].Description != "runner-1" {
		t.Errorf("Runners[0].Description = %q, want %q", out.Runners[0].Description, "runner-1")
	}
	if !out.Runners[0].IsShared {
		t.Error("Runners[0].IsShared should be true")
	}
	if out.Runners[0].RunnerType != "instance_type" {
		t.Errorf("Runners[0].RunnerType = %q, want %q", out.Runners[0].RunnerType, "instance_type")
	}
	if !out.Runners[1].Paused {
		t.Error("second runner should be paused")
	}
	if out.Runners[1].RunnerType != "project_type" {
		t.Errorf("Runners[1].RunnerType = %q, want %q", out.Runners[1].RunnerType, "project_type")
	}
}

// TestList_WithFilters verifies List when with filters.
func TestList_WithFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathRunners {
			if r.URL.Query().Get("type") != "project_type" {
				t.Errorf("expected type=project_type, got %s", r.URL.Query().Get("type"))
			}
			if r.URL.Query().Get("status") != "online" {
				t.Errorf("expected status=online, got %s", r.URL.Query().Get("status"))
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := List(context.Background(), client, ListInput{Type: "project_type", Status: "online"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Runners) != 0 {
		t.Errorf("expected 0 runners, got %d", len(out.Runners))
	}
}

// TestList_APIError verifies List when API error.
func TestList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// ---------------------------------------------------------------------------
// Get
// ---------------------------------------------------------------------------.

// TestGet_Success verifies Get when success.
func TestGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathRunner10 && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":10,"description":"my-runner","name":"mr-10","paused":false,"is_shared":false,
				"runner_type":"project_type","online":true,"status":"online",
				"tag_list":["docker","linux"],"run_untagged":true,"locked":false,
				"access_level":"not_protected","maximum_timeout":3600,
				"projects":[{"id":1,"name":"p1","name_with_namespace":"ns / p1","path":"p1","path_with_namespace":"ns/p1"},{"id":2}],
				"groups":[{"id":5,"name":"g5","web_url":"https://gl/groups/g5"}],
				"contacted_at":"2026-01-15T10:00:00Z",
				"maintenance_note":"test note",
				"token":"glrt-tok","active":true,"architecture":"amd64",
				"platform":"linux","revision":"abc123","version":"16.0.0",
				"ip_address":"10.0.0.1"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := Get(context.Background(), client, GetInput{RunnerID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 10 {
		t.Errorf("ID = %d, want 10", out.ID)
	}
	if out.Name != "mr-10" {
		t.Errorf("Name = %q, want %q", out.Name, "mr-10")
	}
	if out.Description != "my-runner" {
		t.Errorf("Description = %q, want %q", out.Description, "my-runner")
	}
	if out.RunnerType != "project_type" {
		t.Errorf("RunnerType = %q, want %q", out.RunnerType, "project_type")
	}
	if len(out.TagList) != 2 || out.TagList[0] != "docker" {
		t.Errorf("tags mismatch: %v", out.TagList)
	}
	if len(out.Projects) != 2 || len(out.Groups) != 1 {
		t.Errorf("project/group count mismatch: proj=%d group=%d", len(out.Projects), len(out.Groups))
	}
	if out.MaintenanceNote != "test note" {
		t.Errorf("maintenance_note mismatch: %s", out.MaintenanceNote)
	}
	if !out.RunUntagged {
		t.Error("RunUntagged should be true")
	}
	if out.Locked {
		t.Error("Locked should be false")
	}
	if out.AccessLevel != "not_protected" {
		t.Errorf("AccessLevel = %q, want %q", out.AccessLevel, "not_protected")
	}
	if out.MaximumTimeout != 3600 {
		t.Errorf("MaximumTimeout = %d, want 3600", out.MaximumTimeout)
	}
}

// TestGet_DeprecatedAndSubObjects verifies Get surfaces the deprecated
// active/architecture/platform/revision/version/ip_address fields and the full
// groups/projects sub-object arrays from gl.RunnerDetails, and that a token in
// the response body is not republished: GET /runners/:id answers with no token,
// so a value that reaches the decoder must not reach a model.
func TestGet_DeprecatedAndSubObjects(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathRunner10 && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":10,"name":"mr-10","runner_type":"project_type","status":"online",
				"projects":[{"id":1,"name":"p1","name_with_namespace":"ns / p1","path":"p1","path_with_namespace":"ns/p1"},{"id":2}],
				"groups":[{"id":5,"name":"g5","web_url":"https://gl/groups/g5"}],
				"token":"glrt-tok","active":true,"architecture":"amd64",
				"platform":"linux","revision":"abc123","version":"16.0.0","ip_address":"10.0.0.1"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := Get(context.Background(), client, GetInput{RunnerID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if !out.Active || out.Architecture != "amd64" ||
		out.Platform != "linux" || out.Revision != "abc123" || out.Version != "16.0.0" ||
		out.IPAddress != "10.0.0.1" {
		t.Errorf("deprecated/details fields mismatch: %+v", out)
	}
	encoded, marshalErr := json.Marshal(out)
	if marshalErr != nil {
		t.Fatalf(fmtUnexpErr, marshalErr)
	}
	if strings.Contains(string(encoded), "glrt-tok") {
		t.Errorf("details output republished the runner token: %s", encoded)
	}
	if len(out.Projects) != 2 || out.Projects[0].Name != "p1" ||
		out.Projects[0].NameWithNamespace != "ns / p1" || out.Projects[0].Path != "p1" ||
		out.Projects[0].PathWithNamespace != "ns/p1" {
		t.Errorf("projects sub-object mismatch: %+v", out.Projects)
	}
	if len(out.Groups) != 1 || out.Groups[0].Name != "g5" ||
		out.Groups[0].WebURL != "https://gl/groups/g5" {
		t.Errorf("groups sub-object mismatch: %+v", out.Groups)
	}
}

// TestGet_MissingID verifies Get when missing ID.
func TestGet_MissingID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := Get(context.Background(), client, GetInput{})
	if err == nil {
		t.Fatal(errExpMissingRunnerID)
	}
}

// TestGet_APIError verifies Get when API error.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	_, err := Get(context.Background(), client, GetInput{RunnerID: 999})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// ---------------------------------------------------------------------------
// Update
// ---------------------------------------------------------------------------.

// TestUpdate_Success verifies Update when success.
func TestUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathRunner10 && r.Method == http.MethodPut {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":10,"description":"updated","name":"r-10","paused":true,"is_shared":false,
				"runner_type":"project_type","online":true,"status":"online",
				"tag_list":["docker"],"run_untagged":false,"locked":true,
				"access_level":"ref_protected","maximum_timeout":7200
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	paused := true
	out, err := Update(context.Background(), client, UpdateInput{
		RunnerID:    10,
		Description: new("updated"),
		Paused:      &paused,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Description != "updated" {
		t.Errorf("Description = %q, want %q", out.Description, "updated")
	}
	if !out.Paused {
		t.Error("Paused should be true")
	}
	if out.RunnerType != "project_type" {
		t.Errorf("RunnerType = %q, want %q", out.RunnerType, "project_type")
	}
	if out.AccessLevel != "ref_protected" {
		t.Errorf("AccessLevel = %q, want %q", out.AccessLevel, "ref_protected")
	}
}

// TestUpdate_MissingID verifies Update when missing ID.
func TestUpdate_MissingID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := Update(context.Background(), client, UpdateInput{})
	if err == nil {
		t.Fatal(errExpMissingRunnerID)
	}
}

// ---------------------------------------------------------------------------
// Remove
// ---------------------------------------------------------------------------.

// TestRemove_Success verifies Remove when success.
func TestRemove_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathRunner10 && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	err := Remove(context.Background(), client, RemoveInput{RunnerID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestRemove_MissingID verifies Remove when missing ID.
func TestRemove_MissingID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	err := Remove(context.Background(), client, RemoveInput{})
	if err == nil {
		t.Fatal(errExpMissingRunnerID)
	}
}

// ---------------------------------------------------------------------------
// ListJobs
// ---------------------------------------------------------------------------.

// TestListJobs_Measures_AreWhatGitLabMeasured verifies a runner's job that
// never started is published with no duration, queued duration or coverage,
// as the job package's own handlers publish it: this list converts its jobs
// with the same converter and used to hand it client-go's zeros.
func TestListJobs_Measures_AreWhatGitLabMeasured(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":100,"name":"deploy","status":"manual","duration":null,"queued_duration":null,"coverage":null}]`)
	}))
	out, err := ListJobs(context.Background(), client, ListJobsInput{RunnerID: 10})
	if err != nil || len(out.Jobs) != 1 {
		t.Fatalf("ListJobs() = %+v, %v", out, err)
	}
	data, err := json.Marshal(out.Jobs[0])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var keys map[string]any
	if err = json.Unmarshal(data, &keys); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{"duration", "queued_duration", "coverage"} {
		t.Run(key, func(t *testing.T) {
			if got, present := keys[key]; present {
				t.Errorf("%s = %v, want it left out for a job that never ran", key, got)
			}
		})
	}
}

// TestListJobs_UserCounts_AreReadPerJob verifies a runner's jobs publish
// their users whole, as the job package's handlers do: the keys client-go's
// User models and, per job in order, the three counts the capture reads,
// a zero kept as zero and a count GitLab did not send left out.
func TestListJobs_UserCounts_AreReadPerJob(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+
			`{"id":100,"user":{"id":7,"bot":true,"locked":true,"pronouns":"they","followers":0,"following":2,"is_followed":true}},`+
			`{"id":101,"user":{"id":8}}]`)
	}))
	out, err := ListJobs(context.Background(), client, ListJobsInput{RunnerID: 10})
	if err != nil || len(out.Jobs) != 2 {
		t.Fatalf("ListJobs() = %+v, %v", out, err)
	}
	first := out.Jobs[0].User
	if first == nil || !first.Bot || !first.Locked || first.Pronouns != "they" ||
		first.Followers == nil || *first.Followers != 0 || first.Following == nil || *first.Following != 2 ||
		first.IsFollowed == nil || !*first.IsFollowed {
		t.Errorf("first job user = %+v, want the whole user with followers 0, following 2, is_followed true", first)
	}
	second := out.Jobs[1].User
	if second == nil || second.ID != 8 || second.Followers != nil || second.Following != nil || second.IsFollowed != nil {
		t.Errorf("second job user = %+v, want user 8 with no counts", second)
	}
}

// TestListJobs_Pipeline_IsPublishedWholePerJob verifies a runner's jobs
// publish their pipelines whole, as the job package's handlers do: the five
// keys client-go's JobPipeline models and, per job in order, the five the
// capture reads. No two values of the two pipelines agree.
func TestListJobs_Pipeline_IsPublishedWholePerJob(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+
			`{"id":100,"pipeline":{"id":50,"iid":5,"project_id":41,"sha":"aa11","ref":"main","status":"success","source":"push",`+
			`"created_at":"2026-02-01T00:00:00Z","updated_at":"2026-02-02T00:00:00Z","web_url":"https://gitlab.example.com/p/50"}},`+
			`{"id":101,"pipeline":{"id":60,"iid":6,"project_id":42,"sha":"bb22","ref":"dev","status":"failed","source":"web",`+
			`"created_at":"2026-02-03T00:00:00Z","updated_at":"2026-02-04T00:00:00Z","web_url":"https://gitlab.example.com/p/60"}}]`)
	}))
	want := []jobs.PipelineObject{
		{
			ID: 50, IID: 5, ProjectID: 41, SHA: "aa11", Ref: "main", Status: "success", Source: "push",
			CreatedAt: "2026-02-01T00:00:00Z", UpdatedAt: "2026-02-02T00:00:00Z", WebURL: "https://gitlab.example.com/p/50",
		},
		{
			ID: 60, IID: 6, ProjectID: 42, SHA: "bb22", Ref: "dev", Status: "failed", Source: "web",
			CreatedAt: "2026-02-03T00:00:00Z", UpdatedAt: "2026-02-04T00:00:00Z", WebURL: "https://gitlab.example.com/p/60",
		},
	}
	out, err := ListJobs(context.Background(), client, ListJobsInput{RunnerID: 10})
	if err != nil || len(out.Jobs) != len(want) {
		t.Fatalf("ListJobs() = %+v, %v", out, err)
	}
	for i := range want {
		t.Run(want[i].Ref, func(t *testing.T) {
			if got := out.Jobs[i].Pipeline; got == nil || *got != want[i] {
				t.Errorf("job %d pipeline = %+v, want %+v", i, got, want[i])
			}
		})
	}
}

// TestToJobListOutput_AnAnswerTheReaderCannotHold_IsReported verifies the
// converter reports a captured answer it cannot pair with the jobs client-go
// decoded rather than listing them without their measures. It is not
// reachable through the transport, since the SDK decodes the same bytes into
// fields of the same kinds, so the converter is driven directly.
func TestToJobListOutput_AnAnswerTheReaderCannotHold_IsReported(t *testing.T) {
	_, untouched := gitlabclient.WithResponseCapture(t.Context())
	if _, err := toJobListOutput([]*gl.Job{{ID: 1}}, nil, untouched); err == nil || !strings.Contains(err.Error(), "list runner jobs") {
		t.Errorf("toJobListOutput() with no captured response = %v, want an error naming the operation", err)
	}
}

// TestListJobs_Success verifies ListJobs when success.
func TestListJobs_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathRunner10+"/jobs" && r.Method == http.MethodGet {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":100,"name":"build","status":"success","ref":"main","stage":"build","pipeline":{"id":50},"web_url":"https://example.com/jobs/100"},
				{"id":101,"name":"test","status":"running","ref":"main","stage":"test","pipeline":{"id":50},"web_url":"https://example.com/jobs/101"}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := ListJobs(context.Background(), client, ListJobsInput{RunnerID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Jobs) != 2 {
		t.Fatalf("expected 2 jobs, got %d", len(out.Jobs))
	}
	if out.Jobs[0].ID != 100 {
		t.Errorf("Jobs[0].ID = %d, want 100", out.Jobs[0].ID)
	}
	if out.Jobs[0].Status != "success" {
		t.Errorf("Jobs[0].Status = %q, want %q", out.Jobs[0].Status, "success")
	}
	if out.Jobs[0].Name != "build" {
		t.Errorf("Jobs[0].Name = %q, want %q", out.Jobs[0].Name, "build")
	}
	if out.Jobs[0].Stage != "build" {
		t.Errorf("Jobs[0].Stage = %q, want %q", out.Jobs[0].Stage, "build")
	}
	if out.Jobs[0].Ref != "main" {
		t.Errorf("Jobs[0].Ref = %q, want %q", out.Jobs[0].Ref, "main")
	}
	if out.Jobs[1].Status != "running" {
		t.Errorf("Jobs[1].Status = %q, want %q", out.Jobs[1].Status, "running")
	}
}

// TestListJobs_MissingID verifies ListJobs when missing ID.
func TestListJobs_MissingID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := ListJobs(context.Background(), client, ListJobsInput{})
	if err == nil {
		t.Fatal(errExpMissingRunnerID)
	}
}

// ---------------------------------------------------------------------------
// ListProject
// ---------------------------------------------------------------------------.

// TestListProject_Success verifies ListProject when success.
func TestListProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/runners" && r.Method == http.MethodGet {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":5,"description":"proj-runner","name":"pr-5","paused":false,"is_shared":false,"runner_type":"project_type","online":true,"status":"online"}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := ListProject(context.Background(), client, ListProjectInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Runners) != 1 {
		t.Fatalf("expected 1 runner, got %d", len(out.Runners))
	}
	if out.Runners[0].ID != 5 {
		t.Errorf("Runners[0].ID = %d, want 5", out.Runners[0].ID)
	}
	if out.Runners[0].Description != "proj-runner" {
		t.Errorf("Runners[0].Description = %q, want %q", out.Runners[0].Description, "proj-runner")
	}
	if out.Runners[0].Status != "online" {
		t.Errorf("Runners[0].Status = %q, want %q", out.Runners[0].Status, "online")
	}
	if out.Runners[0].RunnerType != "project_type" {
		t.Errorf("Runners[0].RunnerType = %q, want %q", out.Runners[0].RunnerType, "project_type")
	}
}

// TestListProject_MissingID verifies ListProject when missing ID.
func TestListProject_MissingID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := ListProject(context.Background(), client, ListProjectInput{})
	if err == nil {
		t.Fatal(errExpMissingProjectID)
	}
}

// ---------------------------------------------------------------------------
// EnableProject
// ---------------------------------------------------------------------------.

// TestEnableProject_Success verifies EnableProject when success.
func TestEnableProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/runners" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":5,"description":"enabled","name":"pr-5","paused":false,"is_shared":false,"runner_type":"project_type","online":true,"status":"online"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := EnableProject(context.Background(), client, EnableProjectInput{ProjectID: "42", RunnerID: 5})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 5 {
		t.Errorf("ID = %d, want 5", out.ID)
	}
	if out.Description != "enabled" {
		t.Errorf("Description = %q, want %q", out.Description, "enabled")
	}
	if out.Status != "online" {
		t.Errorf("Status = %q, want %q", out.Status, "online")
	}
	if out.RunnerType != "project_type" {
		t.Errorf("RunnerType = %q, want %q", out.RunnerType, "project_type")
	}
}

// TestEnableProject_MissingFields verifies EnableProject when missing fields.
func TestEnableProject_MissingFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := EnableProject(context.Background(), client, EnableProjectInput{})
	if err == nil {
		t.Fatal(errExpMissingProjectID)
	}

	_, err = EnableProject(context.Background(), client, EnableProjectInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpMissingRunnerID)
	}
}

// ---------------------------------------------------------------------------
// DisableProject
// ---------------------------------------------------------------------------.

// TestDisableProject_Success verifies DisableProject when success.
func TestDisableProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/runners/5" && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	err := DisableProject(context.Background(), client, DisableProjectInput{ProjectID: "42", RunnerID: 5})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestDisableProject_MissingFields verifies DisableProject when missing fields.
func TestDisableProject_MissingFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	err := DisableProject(context.Background(), client, DisableProjectInput{})
	if err == nil {
		t.Fatal(errExpMissingProjectID)
	}

	err = DisableProject(context.Background(), client, DisableProjectInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpMissingRunnerID)
	}
}

// ---------------------------------------------------------------------------
// ListGroup
// ---------------------------------------------------------------------------.

// TestListGroup_Success verifies ListGroup when success.
func TestListGroup_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/7/runners" && r.Method == http.MethodGet {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":3,"description":"group-runner","name":"gr-3","paused":false,"is_shared":true,"runner_type":"group_type","online":true,"status":"online"}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := ListGroup(context.Background(), client, ListGroupInput{GroupID: "7"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Runners) != 1 {
		t.Fatalf("expected 1 runner, got %d", len(out.Runners))
	}
	if out.Runners[0].ID != 3 {
		t.Errorf("Runners[0].ID = %d, want 3", out.Runners[0].ID)
	}
	if out.Runners[0].Description != "group-runner" {
		t.Errorf("Runners[0].Description = %q, want %q", out.Runners[0].Description, "group-runner")
	}
	if out.Runners[0].RunnerType != "group_type" {
		t.Errorf("Runners[0].RunnerType = %q, want %q", out.Runners[0].RunnerType, "group_type")
	}
	if out.Runners[0].Status != "online" {
		t.Errorf("Runners[0].Status = %q, want %q", out.Runners[0].Status, "online")
	}
}

// TestListGroup_MissingID verifies ListGroup when missing ID.
func TestListGroup_MissingID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := ListGroup(context.Background(), client, ListGroupInput{})
	if err == nil {
		t.Fatal("expected error for missing group_id")
	}
}

// ---------------------------------------------------------------------------
// Register
// ---------------------------------------------------------------------------.

// TestRegister_Success verifies Register when success.
func TestRegister_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathRunners && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":99,"description":"new-runner","name":"nr-99","paused":false,"is_shared":false,"runner_type":"project_type","online":false,"status":"never_contacted"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := Register(context.Background(), client, RegisterInput{Token: "reg-token-123"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 99 {
		t.Errorf("ID = %d, want 99", out.ID)
	}
	if out.Status != "never_contacted" {
		t.Errorf("Status = %q, want %q", out.Status, "never_contacted")
	}
	if out.Description != "new-runner" {
		t.Errorf("Description = %q, want %q", out.Description, "new-runner")
	}
	if out.RunnerType != "project_type" {
		t.Errorf("RunnerType = %q, want %q", out.RunnerType, "project_type")
	}
}

// TestRegister_MissingToken verifies Register when missing token.
func TestRegister_MissingToken(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := Register(context.Background(), client, RegisterInput{})
	if err == nil {
		t.Fatal(errExpMissingToken)
	}
}

// ---------------------------------------------------------------------------
// DeleteByID
// ---------------------------------------------------------------------------.

// TestDeleteByID_Success verifies DeleteByID when success.
func TestDeleteByID_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/runners/99" && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	err := DeleteByID(context.Background(), client, DeleteByIDInput{RunnerID: 99})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestDeleteByID_MissingID verifies DeleteByID when missing ID.
func TestDeleteByID_MissingID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	err := DeleteByID(context.Background(), client, DeleteByIDInput{})
	if err == nil {
		t.Fatal(errExpMissingRunnerID)
	}
}

// ---------------------------------------------------------------------------
// Verify
// ---------------------------------------------------------------------------.

// TestVerify_Success verifies Verify when success.
func TestVerify_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/runners/verify" && r.Method == http.MethodPost {
			w.WriteHeader(http.StatusOK)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	err := Verify(context.Background(), client, VerifyInput{Token: "valid-token"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestVerify_MissingToken verifies Verify when missing token.
func TestVerify_MissingToken(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	err := Verify(context.Background(), client, VerifyInput{})
	if err == nil {
		t.Fatal(errExpMissingToken)
	}
}

// TestVerify_InvalidToken verifies Verify when invalid token.
func TestVerify_InvalidToken(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	err := Verify(context.Background(), client, VerifyInput{Token: "bad-token"})
	if err == nil {
		t.Fatal("expected error for invalid token")
	}
}

// ---------------------------------------------------------------------------
// ResetAuthToken
// ---------------------------------------------------------------------------.

// TestResetAuthToken_Success verifies ResetAuthToken when success.
func TestResetAuthToken_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathRunner10+"/reset_authentication_token" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"token":"new-token-abc","token_expires_at":"2026-01-01T00:00:00Z"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := ResetAuthToken(context.Background(), client, ResetAuthTokenInput{RunnerID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "new-token-abc" {
		t.Errorf("expected token new-token-abc, got %s", out.Token)
	}
	if out.ExpiresAt == "" {
		t.Error("expected non-empty expires_at")
	}
}

// TestResetAuthToken_MissingID verifies ResetAuthToken when missing ID.
func TestResetAuthToken_MissingID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := ResetAuthToken(context.Background(), client, ResetAuthTokenInput{})
	if err == nil {
		t.Fatal(errExpMissingRunnerID)
	}
}

// ---------------------------------------------------------------------------
// ResetAuthTokenByToken
// ---------------------------------------------------------------------------.

// TestResetAuthTokenByToken_SendsTheCurrentToken_AndReturnsTheNewOne verifies
// the current token travels as the token GitLab authenticates the runner by,
// in the body of a POST to /runners/reset_authentication_token, and that the
// new token and its expiry come back.
func TestResetAuthTokenByToken_SendsTheCurrentToken_AndReturnsTheNewOne(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathRunners+"/reset_authentication_token" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decoding the body: %v", err)
		}
		if !reflect.DeepEqual(body, map[string]any{"token": "glrt-current"}) {
			t.Errorf("body = %v, want only the current token", body)
		}
		testutil.RespondJSON(w, http.StatusCreated, `{"token":"glrt-rotated","token_expires_at":"2026-12-31T23:59:59Z"}`)
	}))

	out, err := ResetAuthTokenByToken(t.Context(), client, ResetAuthTokenByTokenInput{Token: "glrt-current"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if want := (AuthTokenOutput{Token: "glrt-rotated", ExpiresAt: "2026-12-31T23:59:59Z"}); !reflect.DeepEqual(out, want) {
		t.Errorf("ResetAuthTokenByToken() = %+v, want %+v", out, want)
	}
}

// TestResetAuthTokenByToken_NoExpiry verifies a token GitLab set no expiry
// on, which ResetTokenResult leaves out unless the token is expirable, comes
// back with no expiry rather than a zero time.
func TestResetAuthTokenByToken_NoExpiry(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"token":"glrt-rotated"}`)
	}))
	out, err := ResetAuthTokenByToken(t.Context(), client, ResetAuthTokenByTokenInput{Token: "glrt-current"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if want := (AuthTokenOutput{Token: "glrt-rotated"}); !reflect.DeepEqual(out, want) {
		t.Errorf("ResetAuthTokenByToken() = %+v, want %+v", out, want)
	}
}

// TestResetAuthTokenByToken_MissingToken verifies an empty token is refused
// before any request is sent.
func TestResetAuthTokenByToken_MissingToken(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	if _, err := ResetAuthTokenByToken(t.Context(), client, ResetAuthTokenByTokenInput{}); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("ResetAuthTokenByToken() error = %v, want the missing token named", err)
	}
}

// TestResetAuthTokenByToken_Refusals verifies a 403, which GitLab answers to a
// token it does not know and to a runner past its rotation deadline, carries
// the hint naming both and the reset by ID, and never the token itself; any
// other refusal carries GitLab's message without that hint.
func TestResetAuthTokenByToken_Refusals(t *testing.T) {
	const hint = "token rotation deadline has passed"
	tests := []struct {
		name     string
		status   int
		body     string
		want     string
		wantHint bool
	}{
		{name: "an unknown token", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, want: "403", wantHint: true},
		{name: "a record GitLab refused to save", status: http.StatusUnprocessableEntity, body: `{"message":"Validation failed"}`, want: "Validation failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := ResetAuthTokenByToken(t.Context(), client, ResetAuthTokenByTokenInput{Token: "glrt-secret-value"})
			if err == nil {
				t.Fatal(errExpectedNil)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to carry %q", err, tt.want)
			}
			if got := strings.Contains(err.Error(), hint); got != tt.wantHint {
				t.Errorf("error = %q, carries the deadline hint = %v, want %v", err, got, tt.wantHint)
			}
			if strings.Contains(err.Error(), "glrt-secret-value") {
				t.Errorf("error = %q, which repeats the token", err)
			}
		})
	}
}

// TestResetAuthTokenByToken_CarriesTheContext verifies the request carries the
// caller's context.
func TestResetAuthTokenByToken_CarriesTheContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"token":"glrt-rotated"}`)
	})
	if _, err := ResetAuthTokenByToken(ctx, client, ResetAuthTokenByTokenInput{Token: "glrt-current"}); !errors.Is(err, context.Canceled) {
		t.Errorf("ResetAuthTokenByToken() error = %v, want context.Canceled", err)
	}
}

// ---------------------------------------------------------------------------
// RouterDiscovery
// ---------------------------------------------------------------------------.

// TestRouterDiscovery_SendsTheTokenAsTheRunnerTokenHeader verifies the
// runner's token travels in the Runner-Token header GitLab's router routes
// authenticate by, and never in the URL, and that the Job Router's URL comes
// back.
func TestRouterDiscovery_SendsTheTokenAsTheRunnerTokenHeader(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathRunners+"/router/discovery" || r.Method != http.MethodGet {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Runner-Token"); got != "glrt-current" {
			t.Errorf("Runner-Token = %q, want the runner's token", got)
		}
		if r.URL.RawQuery != "" {
			t.Errorf("query = %q, want none", r.URL.RawQuery)
		}
		testutil.RespondJSON(w, http.StatusOK, `{"server_url":"wss://kas.example.com"}`)
	}))
	out, err := RouterDiscovery(t.Context(), client, RouterDiscoveryInput{Token: "glrt-current"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if want := (RouterDiscoveryOutput{ServerURL: "wss://kas.example.com"}); !reflect.DeepEqual(out, want) {
		t.Errorf("RouterDiscovery() = %+v, want %+v", out, want)
	}
}

// TestRouterDiscovery_MissingToken verifies an empty token is refused before
// any request is sent.
func TestRouterDiscovery_MissingToken(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	if _, err := RouterDiscovery(t.Context(), client, RouterDiscoveryInput{}); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("RouterDiscovery() error = %v, want the missing token named", err)
	}
}

// TestRouterDiscovery_Refusals verifies each refusal names what GitLab meant
// by it: a 501 is the Job Router switched off, which its feature flags are by
// default; a 403 is a token GitLab does not know; a 404 is an instance older
// than 18.7, which has no such route; and any other failure carries none of
// those hints.
func TestRouterDiscovery_Refusals(t *testing.T) {
	const (
		flagsHint   = "job_router and job_router_instance_runners"
		tokenHint   = "runner authentication token is invalid"
		releaseHint = "GitLab added this route in 18.7"
	)
	tests := []struct {
		name   string
		status int
		hint   string
	}{
		{name: "the Job Router is off", status: http.StatusNotImplemented, hint: flagsHint},
		{name: "an unknown token", status: http.StatusForbidden, hint: tokenHint},
		{name: "an older instance", status: http.StatusNotFound, hint: releaseHint},
		{name: "an instance failure", status: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := RouterDiscovery(t.Context(), client, RouterDiscoveryInput{Token: "glrt-secret-value"})
			if err == nil {
				t.Fatal(errExpectedNil)
			}
			if got, want := strings.Contains(err.Error(), flagsHint), tt.hint == flagsHint; got != want {
				t.Errorf("error = %q, carries the feature flag hint = %v, want %v", err, got, want)
			}
			if got, want := strings.Contains(err.Error(), tokenHint), tt.hint == tokenHint; got != want {
				t.Errorf("error = %q, carries the token hint = %v, want %v", err, got, want)
			}
			if got, want := strings.Contains(err.Error(), releaseHint), tt.hint == releaseHint; got != want {
				t.Errorf("error = %q, carries the release hint = %v, want %v", err, got, want)
			}
			if strings.Contains(err.Error(), "glrt-secret-value") {
				t.Errorf("error = %q, which repeats the token", err)
			}
		})
	}
}

// TestRouterDiscovery_CarriesTheContext verifies the request carries the
// caller's context.
func TestRouterDiscovery_CarriesTheContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"server_url":"wss://kas.example.com"}`)
	})
	if _, err := RouterDiscovery(ctx, client, RouterDiscoveryInput{Token: "glrt-current"}); !errors.Is(err, context.Canceled) {
		t.Errorf("RouterDiscovery() error = %v, want context.Canceled", err)
	}
}

// TestFormatRouterDiscoveryMarkdown verifies the card names the Job Router's
// URL in a code span, since it is a value a runner's configuration copies
// exactly, and points at the token check.
func TestFormatRouterDiscoveryMarkdown(t *testing.T) {
	got := FormatRouterDiscoveryMarkdown(RouterDiscoveryOutput{ServerURL: "wss://kas.example.com"})
	want := "## Job Router Discovery\n\n" +
		"- **Server URL**: `wss://kas.example.com`\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'runner.verify' to check the runner token still authenticates\n"
	if got != want {
		t.Errorf("FormatRouterDiscoveryMarkdown()\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// ListAll
// ---------------------------------------------------------------------------.

// TestListAll_Success verifies ListAll when success.
func TestListAll_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/runners/all" && r.Method == http.MethodGet {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":10,"description":"shared-1","name":"s1","paused":false,"is_shared":true,"runner_type":"instance_type","online":true,"status":"online"},
				{"id":20,"description":"project-1","name":"p1","paused":true,"is_shared":false,"runner_type":"project_type","online":false,"status":"offline"}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := ListAll(context.Background(), client, ListAllInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Runners) != 2 {
		t.Fatalf("expected 2 runners, got %d", len(out.Runners))
	}
	if out.Runners[0].ID != 10 {
		t.Errorf("expected runner ID 10, got %d", out.Runners[0].ID)
	}
}

// TestListAll_APIError verifies ListAll when API error.
func TestListAll_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := ListAll(context.Background(), client, ListAllInput{})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// ---------------------------------------------------------------------------
// DeleteByToken
// ---------------------------------------------------------------------------.

// TestDeleteByToken_Success verifies DeleteByToken when success.
func TestDeleteByToken_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathRunners && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	err := DeleteByToken(context.Background(), client, DeleteByTokenInput{Token: "valid-token-123"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestDeleteByToken_MissingToken verifies DeleteByToken when missing token.
func TestDeleteByToken_MissingToken(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	err := DeleteByToken(context.Background(), client, DeleteByTokenInput{})
	if err == nil {
		t.Fatal(errExpMissingToken)
	}
}

// TestDeleteByToken_APIError verifies DeleteByToken when API error.
func TestDeleteByToken_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	err := DeleteByToken(context.Background(), client, DeleteByTokenInput{Token: "bad-token"})
	if err == nil {
		t.Fatal("expected error for invalid token")
	}
}

// ---------------------------------------------------------------------------
// ResetInstanceRegToken
// ---------------------------------------------------------------------------.

// TestResetInstanceRegToken_Success verifies ResetInstanceRegToken when success.
func TestResetInstanceRegToken_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/runners/reset_registration_token" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, `{"token":"reg-token-inst","token_expires_at":"2026-06-01T00:00:00Z"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := ResetInstanceRegToken(context.Background(), client, ResetInstanceRegTokenInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "reg-token-inst" {
		t.Errorf("expected token reg-token-inst, got %s", out.Token)
	}
	if out.ExpiresAt == "" {
		t.Error("expected non-empty expires_at")
	}
}

// TestResetInstanceRegToken_APIError verifies ResetInstanceRegToken when API error.
func TestResetInstanceRegToken_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := ResetInstanceRegToken(context.Background(), client, ResetInstanceRegTokenInput{})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// ---------------------------------------------------------------------------
// ResetGroupRegToken
// ---------------------------------------------------------------------------.

// TestResetGroupRegToken_Success verifies ResetGroupRegToken when success.
func TestResetGroupRegToken_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/42/runners/reset_registration_token" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, `{"token":"reg-token-grp","token_expires_at":"2026-06-01T00:00:00Z"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := ResetGroupRegToken(context.Background(), client, ResetGroupRegTokenInput{GroupID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "reg-token-grp" {
		t.Errorf("expected token reg-token-grp, got %s", out.Token)
	}
}

// TestResetGroupRegToken_MissingGroupID verifies ResetGroupRegToken when missing group ID.
func TestResetGroupRegToken_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := ResetGroupRegToken(context.Background(), client, ResetGroupRegTokenInput{})
	if err == nil {
		t.Fatal("expected error for missing group_id")
	}
}

// TestResetGroupRegToken_APIError verifies ResetGroupRegToken when API error.
func TestResetGroupRegToken_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := ResetGroupRegToken(context.Background(), client, ResetGroupRegTokenInput{GroupID: "42"})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// ---------------------------------------------------------------------------
// ResetProjectRegToken
// ---------------------------------------------------------------------------.

// TestResetProjectRegToken_Success verifies ResetProjectRegToken when success.
func TestResetProjectRegToken_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/99/runners/reset_registration_token" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, `{"token":"reg-token-proj","token_expires_at":"2026-06-01T00:00:00Z"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := ResetProjectRegToken(context.Background(), client, ResetProjectRegTokenInput{ProjectID: "99"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "reg-token-proj" {
		t.Errorf("expected token reg-token-proj, got %s", out.Token)
	}
}

// TestResetProjectRegToken_MissingProjectID verifies ResetProjectRegToken when missing project ID.
func TestResetProjectRegToken_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := ResetProjectRegToken(context.Background(), client, ResetProjectRegTokenInput{})
	if err == nil {
		t.Fatal(errExpMissingProjectID)
	}
}

// TestResetProjectRegToken_APIError verifies ResetProjectRegToken when API error.
func TestResetProjectRegToken_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := ResetProjectRegToken(context.Background(), client, ResetProjectRegTokenInput{ProjectID: "99"})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestResetRegToken_ResponseWithoutAToken_LeavesTheOutputEmpty pins what the
// registration-token converter does with a response carrying neither field. Its
// two nil checks had never once been taken on the false side, so the read they
// guard was covered by nothing and a dereference there would have shipped.
func TestResetRegToken_ResponseWithoutAToken_LeavesTheOutputEmpty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{}`)
	}))

	out, err := ResetInstanceRegToken(context.Background(), client, ResetInstanceRegTokenInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "" || out.ExpiresAt != "" {
		t.Errorf("output = %+v, want both fields empty", out)
	}
}

// TestRunnerStatusSpecificAPIErrors covers status-specific hints not exercised by generic API-error tests.
func TestRunnerStatusSpecificAPIErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		call   func(context.Context, *gitlabclient.Client) error
		want   string
	}{
		{name: "UpdateForbidden", status: http.StatusForbidden, want: "admin token", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Update(ctx, client, UpdateInput{RunnerID: 1})
			return err
		}},
		{name: "EnableProjectForbidden", status: http.StatusForbidden, want: "locked", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := EnableProject(ctx, client, EnableProjectInput{ProjectID: "42", RunnerID: 1})
			return err
		}},
		{name: "RegisterForbidden", status: http.StatusForbidden, want: "registration token", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Register(ctx, client, RegisterInput{Token: "reg-token"})
			return err
		}},
		{name: "ResetGroupNotFound", status: http.StatusNotFound, want: "group.get", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ResetGroupRegToken(ctx, client, ResetGroupRegTokenInput{GroupID: "42"})
			return err
		}},
		{name: "ResetProjectNotFound", status: http.StatusNotFound, want: "project.get", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ResetProjectRegToken(ctx, client, ResetProjectRegTokenInput{ProjectID: "99"})
			return err
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"runner error"}`)
			}))
			err := tt.call(t.Context(), client)
			if err == nil {
				t.Fatal("expected API error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %q, want hint containing %q", err.Error(), tt.want)
			}
		})
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpCancelledCtx identifies the err exp cancelled ctx constant used by this package.
const errExpCancelledCtx = "expected error for canceled context"

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// ---------------------------------------------------------------------------
// List — canceled context, with optional filter branches (paused, tag_list, pagination)
// ---------------------------------------------------------------------------.

// TestList_CancelledContext verifies List when cancelled context.
func TestList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := List(ctx, client, ListInput{})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// assertRunnerQuery fails the test for any expected query parameter whose actual
// value differs from want. It centralizes filter verification so the per-test
// handlers stay simple.
func assertRunnerQuery(t *testing.T, q url.Values, want map[string]string) {
	t.Helper()
	for key, exp := range want {
		if got := q.Get(key); got != exp {
			t.Errorf("query %s = %q, want %q", key, got, exp)
		}
	}
}

// assertRunnerQueryAbsent fails the test for any named query parameter the
// request carries at all. A filter the caller left unset must not travel as an
// empty value: an inverted guard sends exactly that, and Get cannot tell an
// empty value from a parameter that is not there.
func assertRunnerQueryAbsent(t *testing.T, q url.Values, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if q.Has(key) {
			t.Errorf("query carries %s = %q, want the parameter absent", key, q.Get(key))
		}
	}
}

// TestList_WithAllFilters verifies List when with all filters.
func TestList_WithAllFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/runners" && r.Method == http.MethodGet {
			assertRunnerQuery(t, r.URL.Query(), map[string]string{
				"paused": "true", "tag_list": "docker,linux", "page": "2", "per_page": "5",
				"scope": "shared", "type": "project_type", "status": "online",
			})
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
				testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "0", TotalPages: "0"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	paused := true
	_, err := List(context.Background(), client, ListInput{
		Type:    "project_type",
		Status:  "online",
		Paused:  &paused,
		TagList: []string{"docker", "linux"},
		Scope:   "shared",
		Page:    2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// ---------------------------------------------------------------------------
// Get — canceled context
// ---------------------------------------------------------------------------.

// TestGet_CancelledContext verifies Get when cancelled context.
func TestGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Get(ctx, client, GetInput{RunnerID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Update — canceled context, API error, all optional fields
// ---------------------------------------------------------------------------.

// TestUpdate_CancelledContext verifies Update when cancelled context.
func TestUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Update(ctx, client, UpdateInput{RunnerID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestUpdate_APIError verifies Update when API error.
func TestUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{RunnerID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdate_AllOptionalFields verifies Update when all optional fields.
func TestUpdate_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/runners/10" && r.Method == http.MethodPut {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode body: %v", err)
				http.Error(w, "decode body", http.StatusInternalServerError)
				return
			}
			if body["active"] != true {
				t.Errorf("expected active=true in body, got %v", body["active"])
			}
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":10,"description":"desc","name":"r-10","paused":true,"is_shared":false,
				"runner_type":"project_type","online":true,"status":"online",
				"tag_list":["docker","linux"],"run_untagged":false,"locked":true,
				"access_level":"ref_protected","maximum_timeout":7200,
				"maintenance_note":"under repair"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	paused := true
	runUntagged := false
	locked := true
	active := true
	maxTimeout := int64(7200)
	out, err := Update(context.Background(), client, UpdateInput{
		RunnerID:        10,
		Description:     new("desc"),
		Paused:          &paused,
		TagList:         []string{"docker", "linux"},
		RunUntagged:     &runUntagged,
		Locked:          &locked,
		AccessLevel:     "ref_protected",
		MaximumTimeout:  &maxTimeout,
		MaintenanceNote: new("under repair"),
		Active:          &active,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.MaintenanceNote != "under repair" {
		t.Errorf("MaintenanceNote = %q, want %q", out.MaintenanceNote, "under repair")
	}
	if len(out.TagList) != 2 {
		t.Errorf("TagList len = %d, want 2", len(out.TagList))
	}
}

// runnerRequestBody decodes the JSON body a handler sent GitLab. It returns the
// whole object rather than one key, because a field the handler dropped and a
// field it invented are both a wrong request and only the whole map shows the
// second.
func runnerRequestBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	body := map[string]any{}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Errorf("decode body: %v", err)
		return nil
	}
	return body
}

// TestUpdate_OneFieldAtATime_SendsThatFieldAndNothingElse drives one update per
// optional field and compares the whole request body. One field at a time is
// what distinguishes them: a block of flags set together is indistinguishable
// under a swap, and until this existed every guard in the options block could be
// inverted with nothing failing, which sends GitLab the unset value and drops
// the one the caller asked for. The empty case is the other half: a runner whose
// tags were never mentioned must not have them cleared.
func TestUpdate_OneFieldAtATime_SendsThatFieldAndNothingElse(t *testing.T) {
	paused, locked, runUntagged, active := false, false, true, true
	maxTimeout := int64(7200)

	tests := []struct {
		name  string
		input UpdateInput
		want  map[string]any
	}{
		{"nothing", UpdateInput{RunnerID: 10}, map[string]any{}},
		{"description", UpdateInput{RunnerID: 10, Description: new("desc-1")}, map[string]any{"description": "desc-1"}},
		// An empty description or note is the caller removing it, which
		// Ci::Runner allows (length validations only), so each reaches
		// GitLab as "" rather than being read as left out (issue 1306).
		{"description emptied", UpdateInput{RunnerID: 10, Description: new("")}, map[string]any{"description": ""}},
		{"maintenance_note emptied", UpdateInput{RunnerID: 10, MaintenanceNote: new("")}, map[string]any{"maintenance_note": ""}},
		{"paused", UpdateInput{RunnerID: 10, Paused: &paused}, map[string]any{"paused": false}},
		{"tag_list", UpdateInput{RunnerID: 10, TagList: []string{"docker", "linux"}}, map[string]any{"tag_list": []any{"docker", "linux"}}},
		{"run_untagged", UpdateInput{RunnerID: 10, RunUntagged: &runUntagged}, map[string]any{"run_untagged": true}},
		{"locked", UpdateInput{RunnerID: 10, Locked: &locked}, map[string]any{"locked": false}},
		{"access_level", UpdateInput{RunnerID: 10, AccessLevel: "ref_protected"}, map[string]any{"access_level": "ref_protected"}},
		{"maximum_timeout", UpdateInput{RunnerID: 10, MaximumTimeout: &maxTimeout}, map[string]any{"maximum_timeout": float64(7200)}},
		{"maintenance_note", UpdateInput{RunnerID: 10, MaintenanceNote: new("under repair")}, map[string]any{"maintenance_note": "under repair"}},
		{"active", UpdateInput{RunnerID: 10, Active: &active}, map[string]any{"active": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != pathRunner10 || r.Method != http.MethodPut {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404"}`)
					return
				}
				got = runnerRequestBody(t, r)
				testutil.RespondJSON(w, http.StatusOK, `{"id":10,"name":"r-10"}`)
			}))

			if _, err := Update(context.Background(), client, tt.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("request body = %v, want %v", got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Remove — canceled context, API error
// ---------------------------------------------------------------------------.

// TestRemove_CancelledContext verifies Remove when cancelled context.
func TestRemove_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := Remove(ctx, client, RemoveInput{RunnerID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestRemove_APIError verifies Remove when API error.
func TestRemove_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	err := Remove(context.Background(), client, RemoveInput{RunnerID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// ListJobs — canceled context, API error, all optional filters
// ---------------------------------------------------------------------------.

// TestListJobs_CancelledContext verifies ListJobs when cancelled context.
func TestListJobs_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListJobs(ctx, client, ListJobsInput{RunnerID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestListJobs_APIError verifies ListJobs when API error.
func TestListJobs_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := ListJobs(context.Background(), client, ListJobsInput{RunnerID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestListJobs_WithAllFilters verifies ListJobs when with all filters.
func TestListJobs_WithAllFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/runners/10/jobs" && r.Method == http.MethodGet {
			assertRunnerQuery(t, r.URL.Query(), map[string]string{
				"status": "running", "order_by": "id", "sort": "desc",
				"pagination": "keyset", "page_token": "j-tok",
			})
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
				testutil.PaginationHeaders{Page: "3", PerPage: "10", Total: "0", TotalPages: "0"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	_, err := ListJobs(context.Background(), client, ListJobsInput{
		RunnerID: 10,
		Status:   "running",
		OrderBy:  "id",
		Sort:     "desc",
		Page:     3, PerPage: 10,
		Pagination: "keyset", PageToken: "j-tok",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// ---------------------------------------------------------------------------
// ListProject — canceled context, API error, all optional filters
// ---------------------------------------------------------------------------.

// TestListProject_CancelledContext verifies ListProject when cancelled context.
func TestListProject_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListProject(ctx, client, ListProjectInput{ProjectID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestListProject_APIError verifies ListProject when API error.
func TestListProject_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := ListProject(context.Background(), client, ListProjectInput{ProjectID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestListProject_AllFilters verifies every filter the caller set reaches
// GitLab. type, status and tag_list were unasserted here, and their three
// guards could each be inverted, dropping the caller's filter and sending the
// unset one, with the whole suite still green.
func TestListProject_AllFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/runners" && r.Method == http.MethodGet {
			assertRunnerQuery(t, r.URL.Query(), map[string]string{
				"scope": "active", "paused": "false", "type": "group_type", "status": "online", "tag_list": "docker,linux",
			})
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "5", Total: "0", TotalPages: "0"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	paused := false
	_, err := ListProject(context.Background(), client, ListProjectInput{
		ProjectID: "42",
		Type:      "group_type",
		Status:    "online",
		Paused:    &paused,
		TagList:   []string{"docker", "linux"},
		Scope:     "active",
		Page:      1, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestRunnerCalls_ParamsClientGoLacks_AreSent verifies each param the handlers
// add to a client-go call, sent when the caller gives it and absent when it is
// left out, in the query of a read and in the body of the verification.
func TestRunnerCalls_ParamsClientGoLacks_AreSent(t *testing.T) {
	type call func(context.Context, *gitlabclient.Client) error
	list := func(in ListInput) call {
		return func(ctx context.Context, c *gitlabclient.Client) error { _, err := List(ctx, c, in); return err }
	}
	group := func(in ListGroupInput) call {
		return func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListGroup(ctx, c, in)
			return err
		}
	}
	get := func(in GetInput) call {
		return func(ctx context.Context, c *gitlabclient.Client) error { _, err := Get(ctx, c, in); return err }
	}
	verify := func(in VerifyInput) call {
		return func(ctx context.Context, c *gitlabclient.Client) error { return Verify(ctx, c, in) }
	}
	cases := []struct {
		name   string
		call   call
		answer string
		want   string
	}{
		{"owned runners of a version", list(ListInput{VersionPrefix: "18.7."}), `[]`, "/runners?version_prefix=18.7. "},
		{"owned runners of any version", list(ListInput{}), `[]`, "/runners? "},
		{"instance runners of a version", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListAll(ctx, c, ListAllInput{VersionPrefix: "17."})
			return err
		}, `[]`, "/runners/all?version_prefix=17. "},
		{"project runners of a version", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListProject(ctx, c, ListProjectInput{ProjectID: "42", VersionPrefix: "18."})
			return err
		}, `[]`, "/projects/42/runners?version_prefix=18. "},
		{"group runners taking jobs", group(ListGroupInput{GroupID: "7", Paused: new(false), VersionPrefix: "18."}), `[]`, "/groups/7/runners?paused=false&version_prefix=18. "},
		{"group runners in any state", group(ListGroupInput{GroupID: "7"}), `[]`, "/groups/7/runners? "},
		{"a runner without its projects", get(GetInput{RunnerID: 10, IncludeProjects: new(false)}), `{"id":10}`, "/runners/10?include_projects=false "},
		{"a runner as GitLab answers it", get(GetInput{RunnerID: 10}), `{"id":10}`, "/runners/10? "},
		{"jobs of one manager", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListJobs(ctx, c, ListJobsInput{RunnerID: 10, SystemID: "s_89e5e9956577"})
			return err
		}, `[]`, "/runners/10/jobs?system_id=s_89e5e9956577 "},
		{"a token under its manager", verify(VerifyInput{Token: "glrt-x", SystemID: "s_89e5e9956577"}), `{"id":10}`, `/runners/verify? {"system_id":"s_89e5e9956577","token":"glrt-x"}`},
		{"a token alone", verify(VerifyInput{Token: "old"}), `{"id":10}`, `/runners/verify? {"token":"old"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read body: %v", err)
				}
				got.Store(strings.TrimPrefix(r.URL.Path, "/api/v4") + "?" + r.URL.RawQuery + " " + string(body))
				testutil.RespondJSON(w, http.StatusOK, tc.answer)
			}))
			if err := tc.call(t.Context(), client); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if got.Load() != tc.want {
				t.Errorf("request = %v, want %s", got.Load(), tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// EnableProject — canceled context, API error
// ---------------------------------------------------------------------------.

// TestEnableProject_CancelledContext verifies EnableProject when cancelled context.
func TestEnableProject_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := EnableProject(ctx, client, EnableProjectInput{ProjectID: "1", RunnerID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestEnableProject_APIError verifies EnableProject when API error.
func TestEnableProject_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := EnableProject(context.Background(), client, EnableProjectInput{ProjectID: "1", RunnerID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// DisableProject — canceled context, API error
// ---------------------------------------------------------------------------.

// TestDisableProject_CancelledContext verifies DisableProject when cancelled context.
func TestDisableProject_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := DisableProject(ctx, client, DisableProjectInput{ProjectID: "1", RunnerID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestDisableProject_APIError verifies DisableProject when API error.
func TestDisableProject_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	err := DisableProject(context.Background(), client, DisableProjectInput{ProjectID: "1", RunnerID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// ListGroup — canceled context, API error, all optional filters
// ---------------------------------------------------------------------------.

// TestListGroup_CancelledContext verifies ListGroup when cancelled context.
func TestListGroup_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListGroup(ctx, client, ListGroupInput{GroupID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestListGroup_APIError verifies ListGroup when API error.
func TestListGroup_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := ListGroup(context.Background(), client, ListGroupInput{GroupID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestListGroup_AllFilters verifies every filter the caller set reaches GitLab.
// This test used to assert nothing about the request at all, so the group
// endpoint's three filter guards could be inverted without a single failure and
// a group runner search would have been answered from the unfiltered list.
func TestListGroup_AllFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/7/runners" && r.Method == http.MethodGet {
			assertRunnerQuery(t, r.URL.Query(), map[string]string{
				"type": "instance_type", "status": "offline", "tag_list": "ci,nightly",
				"page": "1", "per_page": "5",
			})
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "5", Total: "0", TotalPages: "0"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	_, err := ListGroup(context.Background(), client, ListGroupInput{
		GroupID: "7",
		Type:    "instance_type",
		Status:  "offline",
		TagList: []string{"ci", "nightly"},
		Page:    1, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestListScoped_NoFilters_SendsNoEmptyFilterParameter pins the other half of
// each filter guard: a filter the caller left unset is not sent as an empty
// value. GitLab reads `type=` as a type it does not have, so an inverted guard
// turns "list this project's runners" into "list the ones with no type".
func TestListScoped_NoFilters_SendsNoEmptyFilterParameter(t *testing.T) {
	filters := []string{"type", "status", "tag_list"}

	tests := []struct {
		name string
		path string
		call func(*gitlabclient.Client) error
	}{
		{"project", "/api/v4/projects/42/runners", func(c *gitlabclient.Client) error {
			_, err := ListProject(context.Background(), c, ListProjectInput{ProjectID: "42"})
			return err
		}},
		{"group", "/api/v4/groups/7/runners", func(c *gitlabclient.Client) error {
			_, err := ListGroup(context.Background(), c, ListGroupInput{GroupID: "7"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tt.path {
					t.Errorf("unexpected path %s, want %s", r.URL.Path, tt.path)
					testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404"}`)
					return
				}
				assertRunnerQueryAbsent(t, r.URL.Query(), filters...)
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))

			if err := tt.call(client); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Register — canceled context, API error, all optional fields
// ---------------------------------------------------------------------------.

// TestRegister_CancelledContext verifies Register when cancelled context.
func TestRegister_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Register(ctx, client, RegisterInput{Token: "tok"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestRegister_APIError verifies Register when API error.
func TestRegister_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := Register(context.Background(), client, RegisterInput{Token: "tok"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestRegister_AllOptionalFields verifies Register when all optional fields,
// including the deprecated active flag and the nested info hashmap, are sent and
// that the runner output mirrors the deprecated token/active/ip_address fields.
func TestRegister_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/runners" && r.Method == http.MethodPost {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode body: %v", err)
				http.Error(w, "decode body", http.StatusInternalServerError)
				return
			}
			if body["active"] != true {
				t.Errorf("expected active=true in body, got %v", body["active"])
			}
			info, ok := body["info"].(map[string]any)
			if !ok || info["name"] != "rn-1" || info["version"] != "16.0" ||
				info["revision"] != "rev" || info["platform"] != "linux" ||
				info["architecture"] != "amd64" {
				t.Errorf("info hashmap not sent: %v", body["info"])
			}
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":99,"description":"test","name":"nr-99","paused":true,
				"is_shared":false,"runner_type":"project_type","online":false,"status":"never_contacted",
				"token":"glrt-new","active":true,"ip_address":"10.1.2.3",
				"token_expires_at":"2026-12-31T00:00:00Z"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	paused := true
	locked := false
	runUntagged := true
	active := true
	maxTimeout := int64(3600)
	out, err := Register(context.Background(), client, RegisterInput{
		Token:       "reg-token",
		Description: "test runner",
		Info: &RegisterInfoInput{
			Name: "rn-1", Version: "16.0", Revision: "rev", Platform: "linux", Architecture: "amd64",
		},
		Paused:          &paused,
		Locked:          &locked,
		RunUntagged:     &runUntagged,
		TagList:         []string{"docker", "linux"},
		AccessLevel:     "ref_protected",
		MaximumTimeout:  &maxTimeout,
		MaintenanceNote: "new runner",
		Active:          &active,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 99 {
		t.Errorf("ID = %d, want 99", out.ID)
	}
	if out.Token != "glrt-new" || !out.Active || out.IPAddress != "10.1.2.3" ||
		out.TokenExpiresAt != "2026-12-31T00:00:00Z" {
		t.Errorf("runner output deprecated fields mismatch: %+v", out)
	}
}

// TestRegister_OneFieldAtATime_SendsThatFieldBesideTheToken drives one
// registration per optional field and compares the whole request body against
// the token plus that field. The token is the only thing GitLab requires, so a
// field the handler silently dropped still registered a runner (configured as
// nothing the caller asked for), and the suite reported success.
func TestRegister_OneFieldAtATime_SendsThatFieldBesideTheToken(t *testing.T) {
	paused, locked, runUntagged, active := true, false, true, true
	maxTimeout := int64(3600)
	base := func() RegisterInput { return RegisterInput{Token: "reg-token"} }
	with := func(mutate func(*RegisterInput)) RegisterInput {
		in := base()
		mutate(&in)
		return in
	}

	tests := []struct {
		name  string
		input RegisterInput
		want  map[string]any
	}{
		{"token only", base(), map[string]any{}},
		{"description", with(func(in *RegisterInput) { in.Description = "desc-1" }), map[string]any{"description": "desc-1"}},
		{
			"info", with(func(in *RegisterInput) {
				in.Info = &RegisterInfoInput{Name: "rn-1", Version: "16.1", Revision: "rev-9f", Platform: "linux", Architecture: "amd64"}
			}),
			map[string]any{"info": map[string]any{"name": "rn-1", "version": "16.1", "revision": "rev-9f", "platform": "linux", "architecture": "amd64"}},
		},
		{"paused", with(func(in *RegisterInput) { in.Paused = &paused }), map[string]any{"paused": true}},
		{"locked", with(func(in *RegisterInput) { in.Locked = &locked }), map[string]any{"locked": false}},
		{"run_untagged", with(func(in *RegisterInput) { in.RunUntagged = &runUntagged }), map[string]any{"run_untagged": true}},
		{"tag_list", with(func(in *RegisterInput) { in.TagList = []string{"docker", "linux"} }), map[string]any{"tag_list": []any{"docker", "linux"}}},
		{"access_level", with(func(in *RegisterInput) { in.AccessLevel = "ref_protected" }), map[string]any{"access_level": "ref_protected"}},
		{"maximum_timeout", with(func(in *RegisterInput) { in.MaximumTimeout = &maxTimeout }), map[string]any{"maximum_timeout": float64(3600)}},
		{"maintenance_note", with(func(in *RegisterInput) { in.MaintenanceNote = "new runner" }), map[string]any{"maintenance_note": "new runner"}},
		{"active", with(func(in *RegisterInput) { in.Active = &active }), map[string]any{"active": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != pathRunners || r.Method != http.MethodPost {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404"}`)
					return
				}
				got = runnerRequestBody(t, r)
				testutil.RespondJSON(w, http.StatusCreated, `{"id":99,"name":"nr-99","token":"glrt-new"}`)
			}))

			if _, err := Register(context.Background(), client, tt.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			want := map[string]any{"token": "reg-token"}
			maps.Copy(want, tt.want)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("request body = %v, want %v", got, want)
			}
		})
	}
}

// TestBuildRegisterInfo_EmptyReturnsNil verifies buildRegisterInfo returns nil
// for nil and all-empty inputs and a populated struct when any field is set.
func TestBuildRegisterInfo_EmptyReturnsNil(t *testing.T) {
	if buildRegisterInfo(nil) != nil {
		t.Error("nil input must yield nil info")
	}
	if buildRegisterInfo(&RegisterInfoInput{}) != nil {
		t.Error("all-empty input must yield nil info")
	}
	if info := buildRegisterInfo(&RegisterInfoInput{Revision: "r"}); info == nil || info.Revision == nil || *info.Revision != "r" {
		t.Errorf("partial input must yield populated info: %+v", info)
	}
}

// ---------------------------------------------------------------------------
// DeleteByID — canceled context, API error
// ---------------------------------------------------------------------------.

// TestDeleteByID_CancelledContext verifies DeleteByID when cancelled context.
func TestDeleteByID_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := DeleteByID(ctx, client, DeleteByIDInput{RunnerID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestDeleteByID_APIError verifies DeleteByID when API error.
func TestDeleteByID_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	err := DeleteByID(context.Background(), client, DeleteByIDInput{RunnerID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// Verify — canceled context
// ---------------------------------------------------------------------------.

// TestVerify_CancelledContext verifies Verify when cancelled context.
func TestVerify_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := Verify(ctx, client, VerifyInput{Token: "tok"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// ResetAuthToken — canceled context, API error, nil token/expires
// ---------------------------------------------------------------------------.

// TestResetAuthToken_CancelledContext verifies ResetAuthToken when cancelled context.
func TestResetAuthToken_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ResetAuthToken(ctx, client, ResetAuthTokenInput{RunnerID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestResetAuthToken_APIError verifies ResetAuthToken when API error.
func TestResetAuthToken_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := ResetAuthToken(context.Background(), client, ResetAuthTokenInput{RunnerID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestResetAuthToken_NilFields verifies ResetAuthToken when nil fields.
func TestResetAuthToken_NilFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/runners/10/reset_authentication_token" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := ResetAuthToken(context.Background(), client, ResetAuthTokenInput{RunnerID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "" {
		t.Errorf("Token = %q, want empty", out.Token)
	}
	if out.ExpiresAt != "" {
		t.Errorf("ExpiresAt = %q, want empty", out.ExpiresAt)
	}
}

// ---------------------------------------------------------------------------
// ListAll — canceled context, all optional filters
// ---------------------------------------------------------------------------.

// TestListAll_CancelledContext verifies ListAll when cancelled context.
func TestListAll_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListAll(ctx, client, ListAllInput{})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestListAll_AllFilters verifies ListAll sends every filter it offers, the
// deprecated scope among them, under the query key GitLab reads.
func TestListAll_AllFilters(t *testing.T) {
	client, recorder := testutil.RecordQueries(t, `[]`)

	paused := false
	_, err := ListAll(context.Background(), client, ListAllInput{
		Type:    "instance_type",
		Status:  "online",
		Paused:  &paused,
		TagList: []string{"docker", "ci"},
		Scope:   "shared",
		Page:    1, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if got := recorder.Path(); got != "/api/v4/runners/all" {
		t.Fatalf("path = %q, want /api/v4/runners/all", got)
	}
	for key, want := range map[string]string{"type": "instance_type", "status": "online", "paused": "false", "scope": "shared"} {
		t.Run(key, func(t *testing.T) {
			if got, sent := recorder.Param(key); !sent || got != want {
				t.Errorf("query %s = %q (sent %t), want %q", key, got, sent, want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// DeleteByToken — canceled context
// ---------------------------------------------------------------------------.

// TestDeleteByToken_CancelledContext verifies DeleteByToken when cancelled context.
func TestDeleteByToken_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := DeleteByToken(ctx, client, DeleteByTokenInput{Token: "tok"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// ResetInstanceRegToken — canceled context
// ---------------------------------------------------------------------------.

// TestResetInstanceRegToken_CancelledContext verifies ResetInstanceRegToken when cancelled context.
func TestResetInstanceRegToken_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ResetInstanceRegToken(ctx, client, ResetInstanceRegTokenInput{})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// ResetGroupRegToken — canceled context
// ---------------------------------------------------------------------------.

// TestResetGroupRegToken_CancelledContext verifies ResetGroupRegToken when cancelled context.
func TestResetGroupRegToken_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ResetGroupRegToken(ctx, client, ResetGroupRegTokenInput{GroupID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// ResetProjectRegToken — canceled context
// ---------------------------------------------------------------------------.

// TestResetProjectRegToken_CancelledContext verifies ResetProjectRegToken when cancelled context.
func TestResetProjectRegToken_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ResetProjectRegToken(ctx, client, ResetProjectRegTokenInput{ProjectID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown
// ---------------------------------------------------------------------------.

// The guidance sections the runner renderings close with.
const (
	summaryHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'runner.get' to see this runner's full configuration\n" +
		"- Use action 'runner.jobs' to list the jobs it has run\n"
	secretSummaryHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Store the token securely. It cannot be retrieved later\n" +
		"- Use action 'runner.get' to see this runner's full configuration\n" +
		"- Use action 'runner.jobs' to list the jobs it has run\n"
	detailHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'runner.update' to change this runner's settings, paused state included\n" +
		"- Use action 'runner.jobs' to list the jobs it has run\n" +
		"- Use action 'runner.list_managers' to see the machines running it\n"
	listHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'runner.get' to see one runner's full configuration\n" +
		"- Use action 'runner.list' to page through the rest of the runners\n" +
		"- Use action 'runner.remove' to unregister a runner\n"
	jobListHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'job.get' to see one job in full, with its log\n" +
		"- Use action 'runner.jobs' to page through the rest of this runner's jobs\n"
	authTokenHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Store the token securely. It cannot be retrieved later\n" +
		"- Use action 'runner.verify' to check the new token authenticates\n" +
		"- Use action 'runner.get' to read the runner back\n"
	regTokenHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Store the token securely. It cannot be retrieved later\n" +
		"- Use action 'runner.register' to register a new runner with this token\n"
	managerHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'runner.get' to see the runner these managers belong to\n"
)

// TestFormatOutputMarkdown pins the whole card of a runner: the flags as
// glyphs, the paused condition marked rather than ticked, and no token row for
// a runner GitLab answered without one.
func TestFormatOutputMarkdown(t *testing.T) {
	got := FormatOutputMarkdown(Output{
		ID:          5,
		Name:        "my-runner",
		Description: "test runner",
		RunnerType:  "project_type",
		Status:      "online",
		Paused:      false,
		IsShared:    true,
		Online:      true,
	})

	want := "## Runner #5\n\n" +
		"- **ID**: 5\n" +
		"- **Name**: my-runner\n" +
		"- **Description**: test runner\n" +
		"- **Type**: project_type\n" +
		"- **Status**: online\n" +
		"- **Shared**: ✅\n" +
		"- **Online**: ✅\n" +
		summaryHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatOutputMarkdown_RegisteredRunner pins what the table this card
// replaced dropped: the authentication token GitLab mints once when a runner
// is created or registered, with the sentence saying it cannot be read back,
// and the fields the captured response adds beside it.
func TestFormatOutputMarkdown_RegisteredRunner(t *testing.T) {
	got := FormatOutputMarkdown(Output{
		ID:                 7,
		Name:               "new-runner",
		RunnerType:         "instance_type",
		Status:             "never_contacted",
		JobExecutionStatus: "idle",
		Paused:             true,
		IPAddress:          "10.0.0.1",
		CreatedAt:          "2026-01-15T10:00:00Z",
		CreatedBy:          &toolutil.UserBasicOutput{Username: "dana", WebURL: "https://gitlab.example.com/dana"},
		Token:              "glrt-a_b_c",
		TokenExpiresAt:     "2026-12-31T23:59:59Z",
	})

	want := "## Runner #7\n\n" +
		"- **ID**: 7\n" +
		"- **Name**: new-runner\n" +
		"- **Type**: instance_type\n" +
		"- **Status**: never_contacted\n" +
		"- **Job Execution Status**: idle\n" +
		"- **Shared**: ❌\n" +
		"- **Online**: ❌\n" +
		"- ⚠️ **Paused**\n" +
		"- **IP Address**: `10.0.0.1`\n" +
		"- **Created**: 15 Jan 2026 10:00 UTC\n" +
		"- **Created By**: [@dana](https://gitlab.example.com/dana)\n" +
		"- **Token**: `glrt-a_b_c`\n" +
		"- **Token Expires**: 31 Dec 2026 23:59 UTC\n" +
		secretSummaryHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatDetailsMarkdown — all optional fields present and absent
// ---------------------------------------------------------------------------.

// TestFormatDetailsMarkdown_Full pins the whole detail card, the projects and
// groups a runner serves included: the card used to say only how many there
// were, which answered none of the questions its details are opened for.
func TestFormatDetailsMarkdown_Full(t *testing.T) {
	got := FormatDetailsMarkdown(DetailsOutput{
		ID:              10,
		Name:            "detail-runner",
		Description:     "detailed",
		RunnerType:      "group_type",
		Status:          "offline",
		Paused:          true,
		IsShared:        false,
		Online:          false,
		Locked:          true,
		AccessLevel:     "ref_protected",
		RunUntagged:     false,
		TagList:         []string{"docker", "linux"},
		MaximumTimeout:  7200,
		MaintenanceNote: "under repair",
		ContactedAt:     "2026-01-15T10:00:00Z",
		Version:         "16.0.0",
		Platform:        "linux",
		Architecture:    "amd64",
		Revision:        "abc123",
		IPAddress:       "10.0.0.1",
		Projects: []RunnerDetailsProjectOutput{
			{ID: 1, Name: "web", PathWithNamespace: "acme/web"},
			{ID: 2, Name: "api", PathWithNamespace: "acme/api"},
		},
		Groups: []RunnerDetailsGroupOutput{{ID: 5, Name: "acme", WebURL: "https://gitlab.example.com/acme"}},
	})

	want := "## Runner #10: Details\n\n" +
		"- **ID**: 10\n" +
		"- **Name**: detail-runner\n" +
		"- **Description**: detailed\n" +
		"- **Type**: group_type\n" +
		"- **Status**: offline\n" +
		"- **Shared**: ❌\n" +
		"- **Online**: ❌\n" +
		"- ⚠️ **Paused**\n" +
		"- **Locked**: ✅\n" +
		"- **Access Level**: ref_protected\n" +
		"- **Run Untagged**: ❌\n" +
		"- **Tags**: docker, linux\n" +
		"- **Max Timeout**: 7200s\n" +
		"- **Maintenance Note**: under repair\n" +
		"- **Version**: 16.0.0\n" +
		"- **Platform**: linux\n" +
		"- **Architecture**: amd64\n" +
		"- **Revision**: `abc123`\n" +
		"- **IP Address**: `10.0.0.1`\n" +
		"- **Last Contact**: 15 Jan 2026 10:00 UTC\n" +
		"\n### Projects (2)\n\n" +
		"| ID | Name | Path |\n| --- | --- | --- |\n" +
		"| 1 | web | acme/web |\n" +
		"| 2 | api | acme/api |\n" +
		"\n### Groups (1)\n\n" +
		"| ID | Name |\n| --- | --- |\n" +
		"| 5 | [acme](https://gitlab.example.com/acme) |\n" +
		detailHints +
		"- Use action 'project.get' to read one of the projects this runner serves in full, passing its ID as project_id (for example 1)\n"

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatDetailsMarkdown_Minimal pins the whole card of a runner GitLab
// answered with nothing optional: no label with an empty value under it, and
// no heading for a collection it sent none of.
func TestFormatDetailsMarkdown_Minimal(t *testing.T) {
	got := FormatDetailsMarkdown(DetailsOutput{ID: 1, Name: "min"})

	want := "## Runner #1: Details\n\n" +
		"- **ID**: 1\n" +
		"- **Name**: min\n" +
		"- **Shared**: ❌\n" +
		"- **Online**: ❌\n" +
		"- **Locked**: ❌\n" +
		"- **Run Untagged**: ❌\n" +
		detailHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatDetailsMarkdown_CreatedBy_RendersTheUserLink pins the one row the
// detail card adds when GitLab names who created the runner. The field is read
// from the captured response (ADR-0021) because client-go does not model it, so
// the card is the only place a reader ever sees it.
func TestFormatDetailsMarkdown_CreatedBy_RendersTheUserLink(t *testing.T) {
	got := FormatDetailsMarkdown(DetailsOutput{
		ID:        10,
		Name:      "detail-runner",
		CreatedBy: &toolutil.UserBasicOutput{Username: "ada", WebURL: "https://gitlab.example.com/ada"},
	})

	want := "## Runner #10: Details\n\n" +
		"- **ID**: 10\n" +
		"- **Name**: detail-runner\n" +
		"- **Shared**: ❌\n" +
		"- **Online**: ❌\n" +
		"- **Locked**: ❌\n" +
		"- **Run Untagged**: ❌\n" +
		"- **Created By**: [@ada](https://gitlab.example.com/ada)\n" +
		detailHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown — with data and empty
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_WithData pins the whole listing: the heading counting
// what GitLab reported, the flags as glyphs rather than as "true", the
// pagination line and one guidance section.
func TestFormatListMarkdown_WithData(t *testing.T) {
	got := FormatListMarkdown(ListOutput{
		Runners: []Output{
			{ID: 1, Name: "r1", RunnerType: "instance_type", Status: "online", Paused: false, IsShared: true},
			{ID: 2, Name: "r2", RunnerType: "project_type", Status: "offline", Paused: true, IsShared: false},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	})

	want := "## Runners (2)\n\n" +
		"| ID | Name | Type | Status | Paused | Shared |\n| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | r1 | instance_type | online | ❌ | ✅ |\n" +
		"| 2 | r2 | project_type | offline | ✅ | ❌ |\n" +
		"\nPage 1 of 1 | 2 items total | 20 per page\n" +
		listHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_KeysetPage pins the heading of a page GitLab sent no
// total for: it counts the rows shown rather than claiming a total of zero
// above them.
func TestFormatListMarkdown_KeysetPage(t *testing.T) {
	got := FormatListMarkdown(ListOutput{
		Runners:    []Output{{ID: 1, Name: "r1", RunnerType: "instance_type", Status: "online"}},
		Pagination: toolutil.PaginationOutput{HasMore: true},
	})

	want := "## Runners (1 shown, more available)\n\n" +
		"| ID | Name | Type | Status | Paused | Shared |\n| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | r1 | instance_type | online | ❌ | ❌ |\n" +
		listHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_Empty pins that a listing with no runners renders the
// one sentence and nothing else.
func TestFormatListMarkdown_Empty(t *testing.T) {
	got := FormatListMarkdown(ListOutput{})

	if want := "No runners found.\n"; got != want {
		t.Errorf("empty list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatJobListMarkdown — with data and empty
// ---------------------------------------------------------------------------.

// TestFormatJobListMarkdown_WithData pins the whole listing of a runner's
// jobs: each ID linked to the job's page, the status with its glyph, and one
// guidance section.
func TestFormatJobListMarkdown_WithData(t *testing.T) {
	got := FormatJobListMarkdown(JobListOutput{
		Jobs: []jobs.Output{
			{ID: 100, Name: "build", Status: "success", Stage: "build", Ref: "main", Duration: new(12.5), WebURL: "https://gitlab.example.com/acme/web/-/jobs/100"},
			{ID: 101, Name: "test", Status: "running", Stage: "test", Ref: "develop", Duration: new(0.0)},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	})

	want := "## Runner Jobs (2)\n\n" +
		"| ID | Name | Status | Stage | Ref | Duration |\n| --- | --- | --- | --- | --- | --- |\n" +
		"| [100](https://gitlab.example.com/acme/web/-/jobs/100) | build | ✅ success | build | main | 12.5s |\n" +
		"| 101 | test | \U0001F535 running | test | develop | 0.0s |\n" +
		"\nPage 1 of 1 | 2 items total | 20 per page\n" +
		jobListHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatJobListMarkdown_JobWithNoStatus_LeavesTheStatusCellEmpty pins the
// cell for a job GitLab sent no status for. A glyph with nothing beside it
// still reads as a state, so the empty cell is what says the state is unknown;
// nothing had ever driven the formatter with a blank status.
func TestFormatJobListMarkdown_JobWithNoStatus_LeavesTheStatusCellEmpty(t *testing.T) {
	got := FormatJobListMarkdown(JobListOutput{
		Jobs: []jobs.Output{{ID: 100, Name: "build", Stage: "build", Ref: "main", Duration: new(1.0)}},
	})

	want := "## Runner Jobs (1)\n\n" +
		"| ID | Name | Status | Stage | Ref | Duration |\n| --- | --- | --- | --- | --- | --- |\n" +
		"| 100 | build |  | build | main | 1.0s |\n" +
		jobListHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatJobListMarkdown_Empty pins that a runner that has run nothing
// renders the one sentence and nothing else.
func TestFormatJobListMarkdown_Empty(t *testing.T) {
	got := FormatJobListMarkdown(JobListOutput{})

	if want := "No jobs found.\n"; got != want {
		t.Errorf("empty list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatAuthTokenMarkdown — with and without ExpiresAt
// ---------------------------------------------------------------------------.

// TestFormatAuthTokenMarkdown_Full pins the whole card of an authentication
// token reset: the secret in a code span, when it expires, and the sentence
// saying it cannot be read back.
func TestFormatAuthTokenMarkdown_Full(t *testing.T) {
	got := FormatAuthTokenMarkdown(AuthTokenOutput{
		Token:     "glrt-abc123",
		ExpiresAt: "2026-12-31T23:59:59Z",
	})

	want := "## Runner Authentication Token\n\n" +
		"- **Token**: `glrt-abc123`\n" +
		"- **Expires At**: 31 Dec 2026 23:59 UTC\n" +
		authTokenHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatAuthTokenMarkdown_NoExpiry pins the card of a token GitLab set no
// expiry on: no label with nothing after it.
func TestFormatAuthTokenMarkdown_NoExpiry(t *testing.T) {
	got := FormatAuthTokenMarkdown(AuthTokenOutput{Token: "tok"})

	want := "## Runner Authentication Token\n\n" +
		"- **Token**: `tok`\n" +
		authTokenHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatAuthTokenMarkdown_TokenShapes_AreCodeSpannedAndGuarded pins that a
// runner authentication token is written inside a code span and that an empty
// one writes no token line, and no store-it hint, at all.
//
// It matters for two reasons. A token written as bare Markdown is read as
// Markdown, so an underscore pair in it is eaten as emphasis and what the
// reader copies back is not what GitLab minted. And a card that announces a
// **Token** with nothing after it tells a reader a credential was issued when
// none was.
func TestFormatAuthTokenMarkdown_TokenShapes_AreCodeSpannedAndGuarded(t *testing.T) {
	t.Run("token is inside a code span", func(t *testing.T) {
		want := "## Runner Authentication Token\n\n" +
			"- **Token**: `glrt-a_b_c`\n" +
			authTokenHints
		if got := FormatAuthTokenMarkdown(AuthTokenOutput{Token: "glrt-a_b_c"}); got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})
	t.Run("empty token writes no line", func(t *testing.T) {
		want := "## Runner Authentication Token\n\n" +
			"- **Expires At**: 31 Dec 2026 23:59 UTC\n" +
			"\n---\n\U0001F4A1 **Next steps:**\n" +
			"- Use action 'runner.verify' to check the new token authenticates\n" +
			"- Use action 'runner.get' to read the runner back\n"
		if got := FormatAuthTokenMarkdown(AuthTokenOutput{ExpiresAt: "2026-12-31T23:59:59Z"}); got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})
}

// TestFormatRegTokenMarkdown_TokenShapes_AreCodeSpannedAndGuarded pins the same
// two properties for the registration token card, which is a renderer of its
// own since the split: while the two shared an output type the registry served
// one formatter for both, and every registration reset rendered under the
// authentication token's heading.
func TestFormatRegTokenMarkdown_TokenShapes_AreCodeSpannedAndGuarded(t *testing.T) {
	t.Run("token is inside a code span", func(t *testing.T) {
		want := "## Runner Registration Token\n\n" +
			"- **Token**: `reg-a_b_c`\n" +
			regTokenNote +
			regTokenHints
		if got := FormatRegTokenMarkdown(RegTokenOutput{Token: "reg-a_b_c"}); got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})
	t.Run("empty token writes no line", func(t *testing.T) {
		want := "## Runner Registration Token\n\n" +
			"- **Expires At**: 1 Jun 2026 00:00 UTC\n" +
			regTokenNote +
			"\n---\n\U0001F4A1 **Next steps:**\n" +
			"- Use action 'runner.register' to register a new runner with this token\n"
		if got := FormatRegTokenMarkdown(RegTokenOutput{ExpiresAt: "2026-06-01T00:00:00Z"}); got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})
}

// regTokenNote is the sentence the registration card closes its rows with.
const regTokenNote = "\nEvery runner registered with the previous token keeps working; the old token registers no new ones.\n"

// ---------------------------------------------------------------------------
// FormatRegTokenMarkdown — with and without ExpiresAt
// ---------------------------------------------------------------------------.

// TestFormatRegTokenMarkdown_Full pins the whole card of a registration token
// reset: its own heading, the secret, when it expires, and what the reset did
// to the runners already registered.
func TestFormatRegTokenMarkdown_Full(t *testing.T) {
	got := FormatRegTokenMarkdown(RegTokenOutput{
		Token:     "reg-tok-123",
		ExpiresAt: "2026-06-01T00:00:00Z",
	})

	want := "## Runner Registration Token\n\n" +
		"- **Token**: `reg-tok-123`\n" +
		"- **Expires At**: 1 Jun 2026 00:00 UTC\n" +
		regTokenNote +
		regTokenHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatRegTokenMarkdown_NoExpiry pins the card of a registration token
// GitLab set no expiry on.
func TestFormatRegTokenMarkdown_NoExpiry(t *testing.T) {
	got := FormatRegTokenMarkdown(RegTokenOutput{Token: "tok"})

	want := "## Runner Registration Token\n\n" +
		"- **Token**: `tok`\n" +
		regTokenNote +
		regTokenHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------------------------------------------------------------------------
// RegisterMeta — no panic
// ---------------------------------------------------------------------------.

// TestRegisterMeta_NoPanic verifies RegisterMeta when no panic.
func TestRegisterMeta_NoPanic(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	registerRunnerMetaForTest(t, server, client)
}

// TestRegisterMeta_UsesActionSpecs verifies that gitlab_runner meta routes are
// projected from the canonical ActionSpec definitions.
func TestRegisterMeta_UsesActionSpecs(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	got := runnerActionSpecRoutes(t, client)
	want, err := toolutil.ActionSpecsToMapWithError(ActionSpecs(client))
	if err != nil {
		t.Fatalf("ActionSpecsToMapWithError() error = %v", err)
	}

	if len(got) != len(want) {
		t.Fatalf("registered runner route count = %d, want %d", len(got), len(want))
	}
	for actionName, wantRoute := range want {
		t.Run(actionName, func(t *testing.T) {
			gotRoute, ok := got[actionName]
			if !ok {
				t.Fatalf("registered meta routes missing %q", actionName)
			}
			if gotRoute.Destructive != wantRoute.Destructive {
				t.Fatalf("destructive = %t, want %t", gotRoute.Destructive, wantRoute.Destructive)
			}
			if !reflect.DeepEqual(gotRoute.ParameterGuidance, wantRoute.ParameterGuidance) {
				t.Fatalf("parameter guidance = %+v, want %+v", gotRoute.ParameterGuidance, wantRoute.ParameterGuidance)
			}
			if !reflect.DeepEqual(gotRoute.InputSchema, wantRoute.InputSchema) {
				t.Fatal("input schema differs from ActionSpec projection")
			}
			if !reflect.DeepEqual(gotRoute.OutputSchema, wantRoute.OutputSchema) {
				t.Fatal("output schema differs from ActionSpec projection")
			}
		})
	}
}

// TestActionSpecs_RunnerProjectGuidance verifies runner/project identifier
// guidance on actions where those IDs are commonly confused.
func TestActionSpecs_RunnerProjectGuidance(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	routes, err := toolutil.ActionSpecsToMapWithError(ActionSpecs(client))
	if err != nil {
		t.Fatalf("ActionSpecsToMapWithError() error = %v", err)
	}

	enableProject := routes["enable_project"].ParameterGuidance
	if enableProject["runner_id"].SemanticRole != "runner_identifier" {
		t.Fatalf("enable_project runner_id guidance = %+v", enableProject["runner_id"])
	}
	if enableProject["project_id"].SemanticRole != "scope_owner_project" {
		t.Fatalf("enable_project project_id guidance = %+v", enableProject["project_id"])
	}
	if routes["remove"].ParameterGuidance["runner_id"].SemanticRole != "runner_identifier" {
		t.Fatalf("remove runner_id guidance = %+v", routes["remove"].ParameterGuidance["runner_id"])
	}
}

// runnerActionSpecRoutes supports runner action spec routes assertions in runners tests.
func runnerActionSpecRoutes(t *testing.T, client *gitlabclient.Client) toolutil.ActionMap {
	t.Helper()
	routes, err := toolutil.ActionSpecsToMapWithError(ActionSpecs(client))
	if err != nil {
		t.Fatalf("ActionSpecsToMapWithError() error = %v", err)
	}
	return routes
}

// registerRunnerMetaForTest supports register runner meta for test assertions in runners tests.
func registerRunnerMetaForTest(t *testing.T, server *mcp.Server, client *gitlabclient.Client) {
	t.Helper()
	toolutil.AddMetaTool(server, "gitlab_runner", "Manage GitLab CI/CD runners.", runnerActionSpecRoutes(t, client), toolutil.IconRunner, nil)
}

// TestListManagers_Success verifies that ListManagers returns runner
// managers when the API responds successfully.
func TestListManagers_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/runners/1/managers" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		testutil.RespondJSON(w, http.StatusOK, `[
			{"id":10,"system_id":"sys-01","version":"16.0","platform":"linux","architecture":"amd64","ip_address":"10.0.0.1","status":"online","job_execution_status":"running"},
			{"id":11,"system_id":"sys-02","version":"16.0","platform":"darwin","architecture":"arm64","ip_address":"10.0.0.2","status":"offline","job_execution_status":"idle"}
		]`)
	}))
	out, err := ListManagers(context.Background(), client, ListManagersInput{RunnerID: 1})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Managers) != 2 {
		t.Fatalf("got %d managers, want 2", len(out.Managers))
	}
	if out.Managers[0].SystemID != "sys-01" {
		t.Errorf("SystemID = %q, want %q", out.Managers[0].SystemID, "sys-01")
	}
	if out.Managers[0].JobExecutionStatus != "running" || out.Managers[1].JobExecutionStatus != "idle" {
		t.Errorf("JobExecutionStatus = %q and %q, want running and idle",
			out.Managers[0].JobExecutionStatus, out.Managers[1].JobExecutionStatus)
	}
}

// TestListManagers_EveryField_ComesFromItsOwnKey drives the handler against a
// manager in which no two values agree and compares the whole converted object.
// The converter is a block of straight-line assignments, which neither the
// mutation nor the condition gate scores: version and revision could be read
// from each other's key, and platform from architecture's, with every other
// assertion in this file still passing.
func TestListManagers_EveryField_ComesFromItsOwnKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/runners/1/managers" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{
			"id":10,"system_id":"sys-01","version":"16.1","revision":"rev-9f",
			"platform":"linux","architecture":"amd64","ip_address":"10.0.0.1",
			"status":"online","job_execution_status":"idle",
			"created_at":"2026-01-15T10:00:00Z","contacted_at":"2026-01-15T11:30:00Z"
		}]`)
	}))

	out, err := ListManagers(context.Background(), client, ListManagersInput{RunnerID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	want := []ManagerOutput{{
		ID: 10, SystemID: "sys-01", Version: "16.1", Revision: "rev-9f",
		Platform: "linux", Architecture: "amd64", IPAddress: "10.0.0.1",
		Status: "online", JobExecutionStatus: "idle",
		CreatedAt: "2026-01-15T10:00:00Z", ContactedAt: "2026-01-15T11:30:00Z",
	}}
	if !reflect.DeepEqual(out.Managers, want) {
		t.Errorf("managers = %+v, want %+v", out.Managers, want)
	}
}

// TestListManagers_ZeroRunnerID verifies validation of zero runner ID.
func TestListManagers_ZeroRunnerID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListManagers(context.Background(), client, ListManagersInput{RunnerID: 0})
	if err == nil {
		t.Fatal("expected error for zero runner_id")
	}
}

// TestListManagers_CancelledContext verifies cancellation before the API request.
func TestListManagers_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListManagers(testutil.CancelledCtx(t), client, ListManagersInput{RunnerID: 1})
	if err == nil {
		t.Fatal("expected error for canceled context")
	}
}

// TestListManagers_APIError verifies that ListManagers wraps API errors.
func TestListManagers_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Runner Not Found"}`)
	}))
	_, err := ListManagers(context.Background(), client, ListManagersInput{RunnerID: 999})
	if err == nil {
		t.Fatal("expected error for 404")
	}
}

// TestFormatManagerListMarkdown_WithManagers pins the whole listing of a
// runner's managers, the last-contact column included: a manager list is read
// to find out which machine has gone quiet.
func TestFormatManagerListMarkdown_WithManagers(t *testing.T) {
	got := FormatManagerListMarkdown(ManagerListOutput{
		Managers: []ManagerOutput{{
			ID: 10, SystemID: "sys-01", Version: "16.0", Platform: "linux", Architecture: "amd64",
			Status: "online", JobExecutionStatus: "idle", IPAddress: "10.0.0.1",
			ContactedAt: "2026-01-15T10:00:00Z",
		}},
	})

	want := "## Runner Managers (1)\n\n" +
		"| ID | System ID | Version | Platform | Arch | Status | Job Status | IP | Last Contact |\n" +
		"| --- | --- | --- | --- | --- | --- | --- | --- | --- |\n" +
		"| 10 | sys-01 | 16.0 | linux | amd64 | online | idle | 10.0.0.1 | 15 Jan 2026 10:00 UTC |\n" +
		managerHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatManagerListMarkdown_Empty pins that a runner with no manager
// renders the one sentence and nothing else.
func TestFormatManagerListMarkdown_Empty(t *testing.T) {
	got := FormatManagerListMarkdown(ManagerListOutput{})

	if want := "No runner managers found.\n"; got != want {
		t.Errorf("empty list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestListManagers_UnreadableCapturedJobExecutionStatus verifies that the
// runner manager list handler returns an error rather than a half-filled
// manager when GitLab sends job_execution_status as something that is not a
// string. The SDK ignores the key its own RunnerManager does not model, so the
// read of the captured response is the only thing that can notice.
func TestListManagers_UnreadableCapturedJobExecutionStatus(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"system_id":"s_1","job_execution_status":42}]`)
	}))

	if _, err := ListManagers(context.Background(), client, ListManagersInput{RunnerID: 1}); err == nil {
		t.Fatal("error = nil, want the captured decode to fail")
	}
}

// TestToManagerOutput_Timestamps verifies timestamp fields are formatted when present.
func TestToManagerOutput_Timestamps(t *testing.T) {
	createdAt := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
	contactedAt := time.Date(2026, 1, 15, 11, 30, 0, 0, time.UTC)
	out := toManagerOutput(&gl.RunnerManager{
		ID:          10,
		CreatedAt:   &createdAt,
		ContactedAt: &contactedAt,
	}, toolutil.RunnerManagerExtra{})
	if out.CreatedAt != "2026-01-15T10:00:00Z" {
		t.Fatalf("CreatedAt = %q, want RFC3339 timestamp", out.CreatedAt)
	}
	if out.ContactedAt != "2026-01-15T11:30:00Z" {
		t.Fatalf("ContactedAt = %q, want RFC3339 timestamp", out.ContactedAt)
	}
}

// TestListJobs_KeysetPage_FollowsTheNextPageToken verifies that a runner's
// job list, which GitLab pages by cursor under keyset pagination, can be
// followed past the first page through the next_page_token it publishes
// (issue 1165).
func TestListJobs_KeysetPage_FollowsTheNextPageToken(t *testing.T) {
	listing := &testutil.KeysetListing{
		Path: "/api/v4/runners/9/jobs", Param: "cursor", Value: "eyJpZCI6IjIifQ",
		First:  `[{"id":1,"name":"a"},{"id":2,"name":"b"}]`,
		Second: `[{"id":3,"name":"c"}]`,
	}
	client := testutil.NewTestClient(t, listing)
	testutil.FollowKeyset(t, listing, func(token string) (testutil.KeysetPage, error) {
		out, err := ListJobs(t.Context(), client, ListJobsInput{
			RunnerID:   9,
			Pagination: "keyset",
			PageToken:  token,
		})
		return testutil.KeysetPage{Token: out.Pagination.NextPageToken, HasMore: out.Pagination.HasMore, Rows: len(out.Jobs)}, err
	})
}

// TestListJobs_KeysetPageWithAnotherSystem_SendsTheLinkAlone verifies that a
// page read through a next_page_token is asked for exactly as GitLab's link
// writes it: a system_id the caller changed on the way is not sent, since the
// cursor belongs to the jobs of the one the listing began with.
func TestListJobs_KeysetPageWithAnotherSystem_SendsTheLinkAlone(t *testing.T) {
	client, sent := testutil.RecordQueries(t, `[]`)
	_, err := ListJobs(t.Context(), client, ListJobsInput{
		RunnerID:   9,
		SystemID:   "s_other",
		Pagination: "keyset",
		PageToken:  "https://gitlab.example.com/api/v4/runners/9/jobs?cursor=eyJpZCI6IjIifQ&pagination=keyset&system_id=s_first",
	})
	if err != nil {
		t.Fatalf("ListJobs() unexpected error: %v", err)
	}
	if got, _ := sent.Param("system_id"); got != "s_first" {
		t.Errorf("system_id = %q, want the s_first of the link", got)
	}
	if got, _ := sent.Param("cursor"); got != "eyJpZCI6IjIifQ" {
		t.Errorf("cursor = %q, want the one of the link", got)
	}
}
