// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// user_agent_detail_test.go covers the two user agent detail reads: the
// personal snippet's GET /snippets/:id/user_agent_detail and the project
// snippet's GET /projects/:id/snippets/:snippet_id/user_agent_detail, the
// fields they publish, the refusals before any request and the hints a GitLab
// refusal carries, the context each request carries, and the card they
// render.
package snippets

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// userAgentDetailJSON is the entity both routes answer.
const userAgentDetailJSON = `{"user_agent":"Mozilla/5.0 (X11)","ip_address":"192.0.2.10","akismet_submitted":true}`

// TestUserAgentDetail_Success_PublishesTheEntity holds the personal read to
// its route and to every field of the entity GitLab answers.
func TestUserAgentDetail_Success_PublishesTheEntity(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/snippets/42/user_agent_detail", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, userAgentDetailJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := UserAgentDetail(t.Context(), client, UserAgentDetailInput{SnippetID: 42})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	want := UserAgentDetailOutput{SnippetID: 42, UserAgent: "Mozilla/5.0 (X11)", IPAddress: "192.0.2.10", AkismetSubmitted: true}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("UserAgentDetail() = %+v, want %+v", out, want)
	}
}

// TestProjectUserAgentDetail_Success_PublishesTheEntity holds the project
// read to its route, with a project path escaped into its one segment.
func TestProjectUserAgentDetail_Success_PublishesTheEntity(t *testing.T) {
	var gotPath string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		testutil.RespondJSON(w, http.StatusOK, `{"user_agent":"curl/8","ip_address":"198.51.100.7","akismet_submitted":false}`)
	}))

	out, err := ProjectUserAgentDetail(t.Context(), client, ProjectUserAgentDetailInput{ProjectID: "group/project", SnippetID: 7})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if want := "/api/v4/projects/group%2Fproject/snippets/7/user_agent_detail"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	want := UserAgentDetailOutput{SnippetID: 7, UserAgent: "curl/8", IPAddress: "198.51.100.7"}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("ProjectUserAgentDetail() = %+v, want %+v", out, want)
	}
}

// TestUserAgentDetail_Errors covers the refusals of both reads: each missing
// identifier before any request, a permission refusal answered with the
// administrator hint, a 404 answered with the hint that names both of its
// causes, and any other refusal under the read's own name.
func TestUserAgentDetail_Errors(t *testing.T) {
	personal := func(ctx context.Context, client *gitlabclient.Client, id int64) error {
		_, err := UserAgentDetail(ctx, client, UserAgentDetailInput{SnippetID: id})
		return err
	}
	project := func(projectID string) func(context.Context, *gitlabclient.Client, int64) error {
		return func(ctx context.Context, client *gitlabclient.Client, id int64) error {
			_, err := ProjectUserAgentDetail(ctx, client, ProjectUserAgentDetailInput{ProjectID: toolutil.StringOrInt(projectID), SnippetID: id})
			return err
		}
	}
	tests := []struct {
		name      string
		call      func(context.Context, *gitlabclient.Client, int64) error
		snippetID int64
		status    int
		wantText  string
	}{
		{name: "personal missing snippet_id", call: personal, wantText: "snippet_id"},
		{name: "personal forbidden", call: personal, snippetID: 1, status: http.StatusForbidden, wantText: "administrator"},
		{name: "personal not found", call: personal, snippetID: 1, status: http.StatusNotFound, wantText: "recorded no user agent detail"},
		{name: "personal bad request", call: personal, snippetID: 1, status: http.StatusBadRequest, wantText: "snippet_user_agent_detail"},
		{name: "project missing project_id", call: project(""), snippetID: 1, wantText: "project_id"},
		{name: "project missing snippet_id", call: project("10"), wantText: "snippet_id"},
		{name: "project forbidden", call: project("10"), snippetID: 1, status: http.StatusForbidden, wantText: "administrator"},
		{name: "project not found", call: project("10"), snippetID: 1, status: http.StatusNotFound, wantText: "recorded no user agent detail"},
		{name: "project bad request", call: project("10"), snippetID: 1, status: http.StatusBadRequest, wantText: "project_snippet_user_agent_detail"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			err := tt.call(t.Context(), client, tt.snippetID)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("sent %d requests for an input the read refuses", requests.Load())
			}
		})
	}
}

// TestUserAgentDetail_RequestNotBuilt_EndsTheRead verifies a request the
// client refuses to build ends each read with that error under its own
// operation, the read's one request being the refused one.
func TestUserAgentDetail_RequestNotBuilt_EndsTheRead(t *testing.T) {
	tests := []struct {
		op, path string
		call     func(context.Context, *gitlabclient.Client) error
	}{
		{op: "snippet_user_agent_detail", path: "/api/v4/snippets/1/user_agent_detail", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := UserAgentDetail(ctx, client, UserAgentDetailInput{SnippetID: 1})
			return err
		}},
		{op: "project_snippet_user_agent_detail", path: "/api/v4/projects/10/snippets/1/user_agent_detail", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ProjectUserAgentDetail(ctx, client, ProjectUserAgentDetailInput{ProjectID: "10", SnippetID: 1})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, http.MethodGet, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want it under %q", err, tt.op)
			}
		})
	}
}

// TestUserAgentDetail_CarriesTheCallersContext holds each read's request to
// the handler's context: a context that ends when the request arrives ends
// the call.
func TestUserAgentDetail_CarriesTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "personal", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := UserAgentDetail(ctx, client, UserAgentDetailInput{SnippetID: 1})
			return err
		}},
		{name: "project", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ProjectUserAgentDetail(ctx, client, ProjectUserAgentDetailInput{ProjectID: "10", SnippetID: 1})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, userAgentDetailJSON)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
			}
		})
	}
}

// TestFormatUserAgentDetailMarkdown verifies the whole card: the user agent
// and the address as code spans, so a value GitLab recorded from a request
// header renders as nothing but text, and the Akismet flag.
func TestFormatUserAgentDetailMarkdown(t *testing.T) {
	got := FormatUserAgentDetailMarkdown(UserAgentDetailOutput{SnippetID: 42, UserAgent: "evil | *agent*", IPAddress: "192.0.2.10", AkismetSubmitted: true})
	for _, want := range []string{
		"## Snippet #42 User Agent Detail",
		"`evil | *agent*`",
		"`192.0.2.10`",
		"Submitted to Akismet",
		"snippet.get",
		"snippet.project_get",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
}
