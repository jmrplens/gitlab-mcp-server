// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// rerequest_review_test.go holds the tests of the action that asks a reviewer
// of a merge request for a new review through client-go's
// MergeRequests.ReRequestMergeRequestReview, which sends GitLab's
// mergeRequestReviewerRereview mutation for the project's full path.
package mergerequests

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// rereviewGitLab stands in for GitLab: it answers the project lookup with
// lookupStatus and lookupBody, the mutation with mutationStatus and
// mutationBody, and records every request and the variables of each
// mutation, for the test to read after the call returns.
type rereviewGitLab struct {
	lookupStatus   int
	lookupBody     string
	mutationStatus int
	mutationBody   string

	mu        sync.Mutex
	requests  []string
	variables []map[string]any
}

// ServeHTTP answers one request and records it.
func (g *rereviewGitLab) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.requests = append(g.requests, r.Method+" "+r.URL.EscapedPath())
	g.mu.Unlock()
	if r.Method == http.MethodPost && r.URL.Path == "/api/graphql" {
		if vars, err := testutil.ParseGraphQLVariables(r); err == nil {
			g.mu.Lock()
			g.variables = append(g.variables, vars)
			g.mu.Unlock()
		}
		testutil.RespondJSON(w, g.mutationStatus, g.mutationBody)
		return
	}
	testutil.RespondJSON(w, g.lookupStatus, g.lookupBody)
}

// sent returns the requests recorded so far.
func (g *rereviewGitLab) sent() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.requests)
}

// mutations returns the variables of every mutation recorded so far.
func (g *rereviewGitLab) mutations() []map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.variables)
}

// rereviewedBody is GitLab's answer to a mergeRequestReviewerRereview it ran.
const rereviewedBody = `{"data":{"mergeRequestReviewerRereview":{"errors":[]}}}`

// TestReRequestReviewOutput_EachWayOfNamingTheProject_SendsTheMutationForItsPath
// verifies a path, URL-encoded or not, goes straight to the mutation, a
// numeric project_id is read into its path first, and every way sends the
// merge request's IID as a string and the reviewer as a User global ID, and
// answers the success message naming the reviewer and the merge request.
func TestReRequestReviewOutput_EachWayOfNamingTheProject_SendsTheMutationForItsPath(t *testing.T) {
	for _, tc := range []struct {
		name      string
		projectID toolutil.StringOrInt
		requests  []string
	}{
		{name: "numeric ID", projectID: "42", requests: []string{"GET /api/v4/projects/42", "POST /api/graphql"}},
		{name: "path", projectID: "top/app", requests: []string{"POST /api/graphql"}},
		{name: "URL-encoded path", projectID: "top%2Fapp", requests: []string{"POST /api/graphql"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gitlab := &rereviewGitLab{
				lookupStatus: http.StatusOK, lookupBody: `{"id":42,"path_with_namespace":"top/app"}`,
				mutationStatus: http.StatusOK, mutationBody: rereviewedBody,
			}
			client := testutil.NewTestClient(t, gitlab)

			out, err := ReRequestReviewOutput(t.Context(), client, ReRequestReviewInput{ProjectID: tc.projectID, MRIID: 7, UserID: 9})
			if err != nil {
				t.Fatalf("ReRequestReviewOutput() error = %v", err)
			}
			want := "Review re-requested from user 9 on merge request !7 in project " + string(tc.projectID)
			if out.Status != "success" || out.Message != want {
				t.Errorf("ReRequestReviewOutput() = %+v, want status success and message %q", out, want)
			}
			if got := gitlab.sent(); !slices.Equal(got, tc.requests) {
				t.Errorf("requests = %q, want %q", got, tc.requests)
			}
			sent := gitlab.mutations()
			if len(sent) != 1 {
				t.Fatalf("mutations sent = %d, want 1", len(sent))
			}
			for key, want := range map[string]any{"projectPath": "top/app", "iid": "7", "userId": "gid://gitlab/User/9"} {
				if sent[0][key] != want {
					t.Errorf("the mutation's %s = %v, want %v", key, sent[0][key], want)
				}
			}
		})
	}
}

// TestReRequestReview_AnInputNamingNoReview_IsRefusedWithoutARequest verifies
// a missing project, merge request or reviewer, and a project ID no project
// can have, name the field and send nothing.
func TestReRequestReview_AnInputNamingNoReview_IsRefusedWithoutARequest(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input ReRequestReviewInput
		want  string
	}{
		{name: "no project", input: ReRequestReviewInput{MRIID: 7, UserID: 9}, want: "project_id is required"},
		{name: "project ID zero", input: ReRequestReviewInput{ProjectID: "0", MRIID: 7, UserID: 9}, want: "project_id is required"},
		{name: "negative project ID", input: ReRequestReviewInput{ProjectID: "-1", MRIID: 7, UserID: 9}, want: "project_id is required"},
		{name: "no merge request", input: ReRequestReviewInput{ProjectID: "42", UserID: 9}, want: "merge_request_iid is required"},
		{name: "no reviewer", input: ReRequestReviewInput{ProjectID: "42", MRIID: 7}, want: "user_id is required"},
		{name: "a path that does not decode", input: ReRequestReviewInput{ProjectID: "top%zzapp", MRIID: 7, UserID: 9}, want: "neither an ID nor a path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			err := ReRequestReview(t.Context(), client, tc.input)
			if err == nil || !strings.HasPrefix(err.Error(), opReRequestReview+":") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("ReRequestReview(%+v) error = %v, want %q under the operation's label", tc.input, err, tc.want)
			}
		})
	}
}

// TestReRequestReview_EachRefusal_SaysWhatItMeans verifies each answer GitLab
// refuses a re-request with is reported under the operation's label with the
// hint that names its cause: a user who is not a reviewer, a user_id that
// names nobody, a caller who may not update the merge request (among the
// top-level errors or in the payload), and a project ID no visible project
// has. A refused request to the GraphQL endpoint is worded as a refusal of the
// token, and an error of the payload nothing explains is reported as GitLab
// put it; neither carries a hint.
func TestReRequestReview_EachRefusal_SaysWhatItMeans(t *testing.T) {
	const notAvailable = `{"data":{"mergeRequestReviewerRereview":null},"errors":[{"message":"The resource that you are attempting to access does not exist or you don't have permission to perform this action"}]}`
	for _, tc := range []struct {
		name      string
		projectID toolutil.StringOrInt
		gitlab    *rereviewGitLab
		want      string
		hint      string
	}{
		{
			name: "not a reviewer", projectID: "top/app",
			gitlab: &rereviewGitLab{mutationStatus: http.StatusOK, mutationBody: `{"data":{"mergeRequestReviewerRereview":{"errors":["Reviewer not found"]}}}`},
			want:   "Reviewer not found", hint: "is not a reviewer",
		},
		{
			name: "a user_id that names nobody", projectID: "top/app",
			gitlab: &rereviewGitLab{mutationStatus: http.StatusOK, mutationBody: "{\"data\":{\"mergeRequestReviewerRereview\":null},\"errors\":[{\"message\":\"No object found for `userId: \\\"gid://gitlab/User/9\\\"`\"}]}"},
			want:   "No object found", hint: "no user has this user_id",
		},
		{
			name: "refused among the top-level errors", projectID: "top/app",
			gitlab: &rereviewGitLab{mutationStatus: http.StatusOK, mutationBody: notAvailable},
			want:   "don't have permission", hint: "Developer role",
		},
		{
			name: "refused in the payload", projectID: "top/app",
			gitlab: &rereviewGitLab{mutationStatus: http.StatusOK, mutationBody: `{"data":{"mergeRequestReviewerRereview":{"errors":["Invalid permissions"]}}}`},
			want:   "Invalid permissions", hint: "Developer role",
		},
		{
			// GitLab answers a mutation it refuses with 200 and the reason
			// among its errors; a 403 for the GraphQL endpoint itself refuses
			// the token, which the classification words and a role hint would
			// misdirect.
			name: "refused request", projectID: "top/app",
			gitlab: &rereviewGitLab{mutationStatus: http.StatusForbidden, mutationBody: `{"message":"403 Forbidden"}`},
			want:   "your token lacks the required permissions",
		},
		{
			name: "an error of the payload", projectID: "top/app",
			gitlab: &rereviewGitLab{mutationStatus: http.StatusOK, mutationBody: `{"data":{"mergeRequestReviewerRereview":{"errors":["Failed to update reviewer"]}}}`},
			want:   "Failed to update reviewer",
		},
		{
			// A gateway can fail after GitLab ran the mutation, so the
			// caller is sent to read the reviewer's state, not to repeat it.
			name: "a gateway failure", projectID: "top/app",
			gitlab: &rereviewGitLab{mutationStatus: http.StatusBadGateway, mutationBody: `{"message":"502 Bad Gateway"}`},
			want:   "502", hint: "may have made it",
		},
		{
			name: "a gateway with no server behind it", projectID: "top/app",
			gitlab: &rereviewGitLab{mutationStatus: http.StatusServiceUnavailable, mutationBody: `{"message":"503 Service Unavailable"}`},
			want:   "503", hint: "may have made it",
		},
		{
			name: "a gateway that stopped waiting", projectID: "top/app",
			gitlab: &rereviewGitLab{mutationStatus: http.StatusGatewayTimeout, mutationBody: `{"message":"504 Gateway Timeout"}`},
			want:   "504", hint: "may have made it",
		},
		{
			name: "a project ID no project has", projectID: "404",
			gitlab: &rereviewGitLab{lookupStatus: http.StatusNotFound, lookupBody: `{"message":"404 Project Not Found"}`},
			want:   "404", hint: "no project with this ID",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tc.gitlab)
			err := ReRequestReview(t.Context(), client, ReRequestReviewInput{ProjectID: tc.projectID, MRIID: 7, UserID: 9})
			if err == nil || !strings.HasPrefix(err.Error(), opReRequestReview+":") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ReRequestReview() error = %v, want %q under the operation's label", err, tc.want)
			}
			for _, hint := range []string{"is not a reviewer", "no user has this user_id", "Developer role", "no project with this ID", "may have made it"} {
				if got, want := strings.Contains(err.Error(), hint), hint == tc.hint; got != want {
					t.Errorf("the error carries %q = %t, want %t: %v", hint, got, want, err)
				}
			}
		})
	}
}

// TestReRequestReview_FirstRequest_CarriesTheCallersContext verifies the
// first request of each way of naming the project, the lookup for an ID and
// the mutation for a path, is sent with the caller's context.
func TestReRequestReview_FirstRequest_CarriesTheCallersContext(t *testing.T) {
	for _, projectID := range []toolutil.StringOrInt{"42", "top/app"} {
		t.Run(string(projectID), func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"id":42,"path_with_namespace":"top/app"}`)
			})
			if err := ReRequestReview(ctx, client, ReRequestReviewInput{ProjectID: projectID, MRIID: 7, UserID: 9}); !errors.Is(err, context.Canceled) {
				t.Errorf("ReRequestReview() error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestReRequestReviewOutput_CancelledContext_SendsNothing verifies a context
// that already ended stops the call before any request.
func TestReRequestReviewOutput_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReRequestReviewOutput(ctx, client, ReRequestReviewInput{ProjectID: "42", MRIID: 7, UserID: 9}); !errors.Is(err, context.Canceled) {
		t.Errorf("ReRequestReviewOutput() error = %v, want context.Canceled", err)
	}
}
