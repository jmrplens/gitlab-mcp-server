// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// user_agent_detail_test.go covers the administrator's read of the user agent
// an issue was created with: the route it sends, the fields it publishes, the
// refusals before any request and the hints GitLab's refusals carry, the
// context the request carries, and the card it renders.
package issues

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestUserAgentDetail_Success_PublishesTheEntity holds the read to the route
// GitLab mounts and to the three fields its entity exposes.
func TestUserAgentDetail_Success_PublishesTheEntity(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/42/issues/10/user_agent_detail", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"user_agent":"AppleWebKit/537.36","ip_address":"127.0.0.1","akismet_submitted":true}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := UserAgentDetail(t.Context(), client, UserAgentDetailInput{ProjectID: "42", IssueIID: 10})
	if err != nil {
		t.Fatalf("UserAgentDetail() error: %v", err)
	}
	if out.IssueIID != 10 || out.UserAgent != "AppleWebKit/537.36" || out.IPAddress != "127.0.0.1" || !out.AkismetSubmitted {
		t.Errorf("UserAgentDetail() = %+v, want the user agent, the address and the Akismet flag of issue 10", out)
	}
}

// TestUserAgentDetail_EscapesTheProjectPath holds a project named by its path
// to the one segment it takes.
func TestUserAgentDetail_EscapesTheProjectPath(t *testing.T) {
	var gotPath atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath.Store(r.URL.EscapedPath())
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	if _, err := UserAgentDetail(t.Context(), client, UserAgentDetailInput{ProjectID: "group/project", IssueIID: 10}); err != nil {
		t.Fatalf("UserAgentDetail() error: %v", err)
	}
	if want := "/api/v4/projects/group%2Fproject/issues/10/user_agent_detail"; gotPath.Load() != want {
		t.Errorf("path = %v, want %q", gotPath.Load(), want)
	}
}

// TestUserAgentDetail_Errors covers the refusals of the read: each missing
// identifier before any request, the administrator hint on a permission
// refusal, the hint naming an unrecorded detail on a 404, and another
// refusal under the operation's name.
func TestUserAgentDetail_Errors(t *testing.T) {
	valid := UserAgentDetailInput{ProjectID: "42", IssueIID: 10}
	tests := []struct {
		name     string
		input    UserAgentDetailInput
		status   int
		wantText string
	}{
		{name: "missing project_id", input: UserAgentDetailInput{IssueIID: 10}, wantText: "project_id"},
		{name: "missing issue_iid", input: UserAgentDetailInput{ProjectID: "42"}, wantText: "issue_iid"},
		{name: "forbidden", input: valid, status: http.StatusForbidden, wantText: "administrator"},
		{name: "not found", input: valid, status: http.StatusNotFound, wantText: "recorded no user agent detail"},
		{name: "server error", input: valid, status: http.StatusInternalServerError, wantText: "issue_user_agent_detail"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := UserAgentDetail(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("UserAgentDetail() error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("UserAgentDetail() sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestUserAgentDetail_RequestNotBuilt_EndsTheRead verifies a request the
// client refuses to build ends the read with that error under its operation,
// the read's one request being the refused one.
func TestUserAgentDetail_RequestNotBuilt_EndsTheRead(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := UserAgentDetail(t.Context(), client, UserAgentDetailInput{ProjectID: "42", IssueIID: 10})
	refused.AssertOnly(t, err, http.MethodGet, "/api/v4/projects/42/issues/10/user_agent_detail")
	if err == nil || !strings.HasPrefix(err.Error(), "issue_user_agent_detail:") {
		t.Errorf("UserAgentDetail() error = %v, want it under issue_user_agent_detail", err)
	}
}

// TestUserAgentDetail_CarriesTheCallersContext holds the request to the
// handler's context.
func TestUserAgentDetail_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	_, err := UserAgentDetail(ctx, client, UserAgentDetailInput{ProjectID: "42", IssueIID: 10})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("UserAgentDetail() error = %v, want context.Canceled", err)
	}
}

// TestFormatUserAgentDetailMarkdown covers the card: the issue, the user
// agent and the address as code, the Akismet flag, and the next step naming
// the canonical issue read.
func TestFormatUserAgentDetailMarkdown(t *testing.T) {
	got := FormatUserAgentDetailMarkdown(UserAgentDetailOutput{IssueIID: 10, UserAgent: "curl/8", IPAddress: "10.0.0.1", AkismetSubmitted: true})
	for _, want := range []string{"Issue #10 User Agent Detail", "curl/8", "10.0.0.1", "Submitted to Akismet", "issue.get"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
}
