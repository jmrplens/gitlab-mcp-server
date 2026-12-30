// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// clone_test.go covers the clone of an issue into another project: the route
// and body it sends, the copy it answers, the refusals before any request and
// the hints GitLab's refusals carry, and the context the request carries.
package issues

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

// cloneRoute is the route Clone sends for issue 10 of project 42.
const cloneRoute = "/api/v4/projects/42/issues/10/clone"

// TestClone_Success_SendsTheTargetAndAnswersTheCopy holds the clone to the
// route GitLab mounts, to a body carrying to_project_id and with_notes, and to
// the copy GitLab answers.
func TestClone_Success_SendsTheTargetAndAnswersTheCopy(t *testing.T) {
	var body atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+cloneRoute, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body.Store(string(raw))
		testutil.RespondJSON(w, http.StatusCreated, `{"id":900,"iid":3,"project_id":99,"title":"copied","state":"opened","web_url":"https://gitlab.example.com/t/p/-/issues/3"}`)
	})
	client := testutil.NewTestClient(t, mux)

	withNotes := true
	out, err := Clone(t.Context(), client, CloneInput{ProjectID: "42", IssueIID: 10, ToProjectID: 99, WithNotes: &withNotes})
	if err != nil {
		t.Fatalf("Clone() error: %v", err)
	}
	if out.IID != 3 || out.ProjectID != 99 || out.Title != "copied" {
		t.Errorf("Clone() = %+v, want issue #3 of project 99 titled copied", out)
	}
	var sent map[string]any
	if err = json.Unmarshal([]byte(body.Load().(string)), &sent); err != nil {
		t.Fatalf("decoding the body sent: %v", err)
	}
	if sent["to_project_id"] != float64(99) || sent["with_notes"] != true {
		t.Errorf("body = %v, want to_project_id 99 and with_notes true", sent)
	}
}

// TestClone_WithNotesOmitted_LeavesGitLabsDefault holds an omitted with_notes
// to a body without the key, so GitLab's default (false) applies.
func TestClone_WithNotesOmitted_LeavesGitLabsDefault(t *testing.T) {
	var body atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body.Store(string(raw))
		testutil.RespondJSON(w, http.StatusCreated, `{"id":900,"iid":3,"project_id":99}`)
	}))
	if _, err := Clone(t.Context(), client, CloneInput{ProjectID: "42", IssueIID: 10, ToProjectID: 99}); err != nil {
		t.Fatalf("Clone() error: %v", err)
	}
	if got := body.Load().(string); strings.Contains(got, "with_notes") {
		t.Errorf("body = %s, want no with_notes when the caller left it out", got)
	}
}

// TestClone_EscapesTheProjectPath holds a project named by its path to the
// one segment it takes.
func TestClone_EscapesTheProjectPath(t *testing.T) {
	var gotPath atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath.Store(r.URL.EscapedPath())
		testutil.RespondJSON(w, http.StatusCreated, `{"id":900,"iid":3,"project_id":99}`)
	}))
	if _, err := Clone(t.Context(), client, CloneInput{ProjectID: "group/project", IssueIID: 10, ToProjectID: 99}); err != nil {
		t.Fatalf("Clone() error: %v", err)
	}
	if want := "/api/v4/projects/group%2Fproject/issues/10/clone"; gotPath.Load() != want {
		t.Errorf("path = %v, want %q", gotPath.Load(), want)
	}
}

// TestClone_Errors covers the refusals of the clone: each missing identifier
// before any request, the 400 and 404 GitLab answers with the hint naming the
// target, another refusal with GitLab's message, and an answer the captured
// body cannot hold.
func TestClone_Errors(t *testing.T) {
	valid := CloneInput{ProjectID: "42", IssueIID: 10, ToProjectID: 99}
	tests := []struct {
		name     string
		input    CloneInput
		status   int
		body     string
		wantText string
	}{
		{name: "missing project_id", input: CloneInput{IssueIID: 10, ToProjectID: 99}, wantText: "project_id"},
		{name: "missing issue_iid", input: CloneInput{ProjectID: "42", ToProjectID: 99}, wantText: "issue_iid"},
		{name: "missing to_project_id", input: CloneInput{ProjectID: "42", IssueIID: 10}, wantText: "to_project_id"},
		{name: "bad request", input: valid, status: http.StatusBadRequest, body: `{"message":"Cannot clone issue due to insufficient permissions!"}`, wantText: "project.get"},
		{name: "not found", input: valid, status: http.StatusNotFound, body: `{"message":"404 Project Not Found"}`, wantText: "issue.get"},
		{name: "server error", input: valid, status: http.StatusInternalServerError, body: `{"message":"boom"}`, wantText: "issue_clone"},
		{name: "undecodable capture", input: valid, status: http.StatusCreated, body: `{"id":900,"iid":3,"author":{"username":["x"]}}`, wantText: "issue_clone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := Clone(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("Clone() error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("Clone() sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestClone_RequestNotBuilt_EndsTheClone verifies a request the client refuses
// to build ends the clone with that error under its operation, the clone's one
// request being the refused one.
func TestClone_RequestNotBuilt_EndsTheClone(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := Clone(t.Context(), client, CloneInput{ProjectID: "42", IssueIID: 10, ToProjectID: 99})
	refused.AssertOnly(t, err, http.MethodPost, cloneRoute)
	if err == nil || !strings.HasPrefix(err.Error(), "issue_clone:") {
		t.Errorf("Clone() error = %v, want it under issue_clone", err)
	}
}

// TestClone_CarriesTheCallersContext holds the request to the handler's
// context: a context that ends when the request arrives ends the call.
func TestClone_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":900,"iid":3}`)
	})
	_, err := Clone(ctx, client, CloneInput{ProjectID: "42", IssueIID: 10, ToProjectID: 99})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Clone() error = %v, want context.Canceled", err)
	}
}
