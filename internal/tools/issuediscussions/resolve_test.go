// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// resolve_test.go covers the resolve and the reopen of an issue discussion:
// the route and body they send, the thread they answer, the refusals before
// any request and the hints GitLab's refusals carry, and the context the
// request carries.
package issuediscussions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// discussionRoute is the route Resolve sends for discussion d1 of issue 10 in
// project 42.
const discussionRoute = "/api/v4/projects/42/issues/10/discussions/d1"

// resolvedThreadJSON is a thread whose one note GitLab answers resolved.
const resolvedThreadJSON = `{"id":"d1","individual_note":false,"notes":[{"id":7,"body":"first","author":{"id":1,"username":"alice"},"resolvable":true,"resolved":true,"resolved_by":{"id":1,"username":"alice"}}]}`

// TestResolve_SendsResolvedAndAnswersTheThread holds both values of resolved
// to a PUT on the discussion's route whose body carries that value, true and
// false alike, and to the thread GitLab answers.
func TestResolve_SendsResolvedAndAnswersTheThread(t *testing.T) {
	for _, resolved := range []bool{true, false} {
		t.Run(map[bool]string{true: "resolve", false: "reopen"}[resolved], func(t *testing.T) {
			var body atomic.Value
			mux := http.NewServeMux()
			mux.HandleFunc("PUT "+discussionRoute, func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				body.Store(string(raw))
				testutil.RespondJSON(w, http.StatusOK, resolvedThreadJSON)
			})
			client := testutil.NewTestClient(t, mux)

			out, err := Resolve(t.Context(), client, ResolveInput{ProjectID: "42", IssueIID: 10, DiscussionID: "d1", Resolved: resolved})
			if err != nil {
				t.Fatalf("Resolve() error: %v", err)
			}
			if out.ID != "d1" || len(out.Notes) != 1 || out.Notes[0].ID != 7 {
				t.Errorf("Resolve() = %+v, want thread d1 with note 7", out)
			}
			var sent map[string]any
			if err = json.Unmarshal([]byte(body.Load().(string)), &sent); err != nil {
				t.Fatalf("decoding the body sent: %v", err)
			}
			if got, ok := sent["resolved"].(bool); !ok || got != resolved {
				t.Errorf("body = %v, want resolved %t", sent, resolved)
			}
		})
	}
}

// TestResolve_EscapesEachPathSegment holds a project named by its path and a
// discussion ID to the one segment each takes.
func TestResolve_EscapesEachPathSegment(t *testing.T) {
	var gotPath atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath.Store(r.URL.EscapedPath())
		testutil.RespondJSON(w, http.StatusOK, resolvedThreadJSON)
	}))
	if _, err := Resolve(t.Context(), client, ResolveInput{ProjectID: "group/project", IssueIID: 10, DiscussionID: "a/b", Resolved: true}); err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	if want := "/api/v4/projects/group%2Fproject/issues/10/discussions/a%2Fb"; gotPath.Load() != want {
		t.Errorf("path = %v, want %q", gotPath.Load(), want)
	}
}

// TestResolve_Errors covers the refusals of the resolve: each missing
// identifier before any request, a permission refusal with the hint naming
// the role, a 404 with the hint naming the listing, another refusal under the
// operation's name, and an answer the captured body cannot hold.
func TestResolve_Errors(t *testing.T) {
	valid := ResolveInput{ProjectID: "42", IssueIID: 10, DiscussionID: "d1", Resolved: true}
	tests := []struct {
		name     string
		input    ResolveInput
		status   int
		body     string
		wantText string
	}{
		{name: "missing project_id", input: ResolveInput{IssueIID: 10, DiscussionID: "d1"}, wantText: "project_id"},
		{name: "missing issue_iid", input: ResolveInput{ProjectID: "42", DiscussionID: "d1"}, wantText: "issue_iid"},
		{name: "missing discussion_id", input: ResolveInput{ProjectID: "42", IssueIID: 10}, wantText: "discussion_id"},
		{name: "forbidden", input: valid, status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, wantText: "Reporter"},
		{name: "not found", input: valid, status: http.StatusNotFound, body: `{"message":"404 Discussion Not Found"}`, wantText: "issue.discussion_list"},
		{name: "server error", input: valid, status: http.StatusInternalServerError, body: `{"message":"boom"}`, wantText: "issue_discussion_resolve"},
		{name: "a note the capture cannot hold", input: valid, status: http.StatusOK, body: `{"id":"d1","notes":[{"id":7,"imported":"yes"}]}`, wantText: "decode the captured response"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := Resolve(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("Resolve() error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("Resolve() sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestResolve_RequestThatCannotBeBuilt_ReturnsTheError holds the resolve to
// the failure that refuses its request before it is sent.
func TestResolve_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := Resolve(t.Context(), client, ResolveInput{ProjectID: "42", IssueIID: 10, DiscussionID: "d1", Resolved: true})
	refused.AssertOnly(t, err, http.MethodPut, discussionRoute)
}

// TestResolve_CarriesTheCallersContext holds the request to the handler's
// context: a context that ends when the request arrives ends the call.
func TestResolve_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, resolvedThreadJSON)
	})
	_, err := Resolve(ctx, client, ResolveInput{ProjectID: "42", IssueIID: 10, DiscussionID: "d1", Resolved: true})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Resolve() error = %v, want context.Canceled", err)
	}
}
