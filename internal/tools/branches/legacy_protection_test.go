// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// legacy_protection_test.go covers branch.legacy_protect and
// branch.legacy_unprotect, PUT /projects/:id/repository/branches/:branch/protect
// and /unprotect: the route and body each sends, a flag sent only when the
// caller gave it, the branch each answers, the refusals before any request
// and the hints a GitLab refusal carries, and the context each request
// carries.
package branches

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// legacyBranchJSON is the API::Entities::Branch both routes answer.
const legacyBranchJSON = `{"name":"feature/auth","protected":true,"developers_can_push":true,"developers_can_merge":false,"can_push":true,"web_url":"https://gitlab.example.com/g/p/-/tree/feature/auth","commit":{"id":"abc123","title":"init"}}`

// TestLegacyProtect_Body_SendsOnlyTheFlagsGiven holds the protect route to
// its method and escaped path and to a body carrying exactly the flags the
// caller gave, false included, since an omitted flag leaves an existing
// rule's access unchanged and a given one replaces it.
func TestLegacyProtect_Body_SendsOnlyTheFlagsGiven(t *testing.T) {
	yes, no := true, false
	tests := []struct {
		name  string
		input LegacyProtectInput
		want  map[string]any
	}{
		{name: "no flag", input: LegacyProtectInput{}, want: map[string]any{}},
		{name: "push only", input: LegacyProtectInput{DevelopersCanPush: &yes}, want: map[string]any{"developers_can_push": true}},
		{name: "both, merge false", input: LegacyProtectInput{DevelopersCanPush: &yes, DevelopersCanMerge: &no}, want: map[string]any{"developers_can_push": true, "developers_can_merge": false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := &recordedRequest{}
			client := testutil.NewTestClient(t, got.handler(t, legacyBranchJSON))

			input := tt.input
			input.ProjectID, input.BranchName = "group/project", testBranchAuth
			out, err := LegacyProtect(t.Context(), client, input)
			if err != nil {
				t.Fatalf("LegacyProtect() unexpected error: %v", err)
			}
			got.assertRoute(t, http.MethodPut, "/api/v4/projects/group%2Fproject/repository/branches/feature%2Fauth/protect")
			if !reflect.DeepEqual(got.body, tt.want) {
				t.Errorf("body = %v, want %v", got.body, tt.want)
			}
			if out.Name != testBranchAuth || !out.Protected || !out.DevelopersCanPush || out.DevelopersCanMerge || out.Commit == nil || out.Commit.ID != "abc123" {
				t.Errorf("LegacyProtect() = %+v, want the protected %s that developers may push to", out, testBranchAuth)
			}
		})
	}
}

// recordedRequest is what the mock saw of the one request a handler sent:
// its method, its escaped path, the length of its body and the body decoded
// as a JSON object, empty when there was none.
type recordedRequest struct {
	method, path string
	bodyLen      int
	body         map[string]any
}

// handler records the request into r and answers it with answer. A body that
// is not a JSON object is reported with t.Errorf, the one assertion the mock
// goroutine may make.
func (r *recordedRequest) handler(t *testing.T, answer string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.method, r.path = req.Method, req.URL.EscapedPath()
		raw, _ := io.ReadAll(req.Body)
		r.bodyLen = len(raw)
		r.body = map[string]any{}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &r.body); err != nil {
				t.Errorf("body %q is not a JSON object: %v", raw, err)
			}
		}
		testutil.RespondJSON(w, http.StatusOK, answer)
	})
}

// assertRoute holds the recorded request to a method and an escaped path.
func (r *recordedRequest) assertRoute(t *testing.T, method, path string) {
	t.Helper()
	if r.method != method {
		t.Errorf("method = %q, want %s", r.method, method)
	}
	if r.path != path {
		t.Errorf("path = %q, want %q", r.path, path)
	}
}

// TestLegacyUnprotect_Success_AnswersTheBranch holds the unprotect route to
// its method and escaped path, a request with no body, and the branch it
// answers.
func TestLegacyUnprotect_Success_AnswersTheBranch(t *testing.T) {
	got := &recordedRequest{}
	client := testutil.NewTestClient(t, got.handler(t, `{"name":"main","protected":false,"default":true,"commit":{"id":"def456"}}`))

	out, err := LegacyUnprotect(t.Context(), client, LegacyUnprotectInput{ProjectID: "42", BranchName: "main"})
	if err != nil {
		t.Fatalf("LegacyUnprotect() unexpected error: %v", err)
	}
	got.assertRoute(t, http.MethodPut, "/api/v4/projects/42/repository/branches/main/unprotect")
	if got.bodyLen != 0 {
		t.Errorf("the unprotect request carried a %d-byte body, want none", got.bodyLen)
	}
	if out.Name != "main" || out.Protected || !out.Default {
		t.Errorf("LegacyUnprotect() = %+v, want the unprotected default branch main", out)
	}
}

// legacyCall is one of the two handlers, reduced to its error.
type legacyCall func(ctx context.Context, client *gitlabclient.Client, projectID, branch string) error

// legacyProtectCall and legacyUnprotectCall adapt the two handlers to
// [legacyCall].
var (
	legacyProtectCall legacyCall = func(ctx context.Context, client *gitlabclient.Client, projectID, branch string) error {
		_, err := LegacyProtect(ctx, client, LegacyProtectInput{ProjectID: toolutil.StringOrInt(projectID), BranchName: branch})
		return err
	}
	legacyUnprotectCall legacyCall = func(ctx context.Context, client *gitlabclient.Client, projectID, branch string) error {
		_, err := LegacyUnprotect(ctx, client, LegacyUnprotectInput{ProjectID: toolutil.StringOrInt(projectID), BranchName: branch})
		return err
	}
)

// TestLegacyProtection_Errors covers the refusals of both routes: each
// missing parameter before any request, a permission refusal answered with
// the role hint, a 404 answered with the hint that names its two causes and
// points a wildcard at branch.protect, and a validation refusal carrying
// GitLab's message.
func TestLegacyProtection_Errors(t *testing.T) {
	tests := []struct {
		name      string
		call      legacyCall
		projectID string
		branch    string
		status    int
		wantText  string
	}{
		{name: "protect missing project_id", call: legacyProtectCall, branch: "main", wantText: "project_id"},
		{name: "protect missing branch_name", call: legacyProtectCall, projectID: "42", wantText: "branch_name"},
		{name: "protect forbidden", call: legacyProtectCall, projectID: "42", branch: "main", status: http.StatusForbidden, wantText: "Maintainer"},
		{name: "protect not found", call: legacyProtectCall, projectID: "42", branch: "release/*", status: http.StatusNotFound, wantText: "branch.protect"},
		{name: "protect unprocessable", call: legacyProtectCall, projectID: "42", branch: "main", status: http.StatusUnprocessableEntity, wantText: "refused"},
		{name: "unprotect missing project_id", call: legacyUnprotectCall, branch: "main", wantText: "project_id"},
		{name: "unprotect missing branch_name", call: legacyUnprotectCall, projectID: "42", wantText: "branch_name"},
		{name: "unprotect forbidden", call: legacyUnprotectCall, projectID: "42", branch: "main", status: http.StatusForbidden, wantText: "Maintainer"},
		{name: "unprotect not found", call: legacyUnprotectCall, projectID: "42", branch: "gone", status: http.StatusNotFound, wantText: "branch.exists"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			err := tt.call(t.Context(), client, tt.projectID, tt.branch)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("sent %d requests for an input the action refuses", requests.Load())
			}
		})
	}
}

// TestLegacyProtection_RequestNotBuilt_ReturnsTheErrorAndSendsNothing holds
// both handlers to the error client-go reports when it cannot build the
// request, rather than answering an empty branch.
func TestLegacyProtection_RequestNotBuilt_ReturnsTheErrorAndSendsNothing(t *testing.T) {
	for name, call := range map[string]legacyCall{"protect": legacyProtectCall, "unprotect": legacyUnprotectCall} {
		t.Run(name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			refused.AssertOnly(t, call(t.Context(), client, "42", "main"), http.MethodPut, "/api/v4/projects/42/repository/branches/main/"+name)
		})
	}
}

// TestLegacyProtection_CancelledContext_SendsNothing holds both handlers to
// a context that already ended: each returns the context's error before
// building a request.
func TestLegacyProtection_CancelledContext_SendsNothing(t *testing.T) {
	for name, call := range map[string]legacyCall{"protect": legacyProtectCall, "unprotect": legacyUnprotectCall} {
		t.Run(name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Error("a request was sent under a cancelled context")
				testutil.RespondJSON(w, http.StatusOK, legacyBranchJSON)
			}))
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := call(ctx, client, "42", "main"); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestLegacyProtection_CarriesTheCallersContext holds each request to the
// handler's context: a context that ends when the request arrives ends the
// call.
func TestLegacyProtection_CarriesTheCallersContext(t *testing.T) {
	for name, call := range map[string]legacyCall{"protect": legacyProtectCall, "unprotect": legacyUnprotectCall} {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, legacyBranchJSON)
			})
			if err := call(ctx, client, "42", "main"); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
			}
		})
	}
}
