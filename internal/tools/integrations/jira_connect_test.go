// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// jira_connect_test.go covers the GitLab for Jira Cloud subscription: the
// body it posts, the refusals before any request, the hint a refused JWT
// carries, its context and its Markdown.
package integrations

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestSubscribeJiraConnect_PostsTheJWTAndNamespace holds the subscription to
// its route and body, and to the success GitLab answered.
func TestSubscribeJiraConnect_PostsTheJWTAndNamespace(t *testing.T) {
	var method, path, body atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method.Store(r.Method)
		path.Store(r.URL.Path)
		body.Store(string(raw))
		testutil.RespondJSON(w, http.StatusCreated, `{"success":true}`)
	}))
	out, err := SubscribeJiraConnect(t.Context(), client, JiraConnectSubscribeInput{JWT: "a.b.c", NamespacePath: "my-group"})
	if err != nil {
		t.Fatalf("SubscribeJiraConnect() error: %v", err)
	}
	if method.Load() != http.MethodPost || path.Load() != "/api/v4/integrations/jira_connect/subscriptions" {
		t.Errorf("request = %v %v, want the subscriptions route", method.Load(), path.Load())
	}
	sent, _ := body.Load().(string)
	if !strings.Contains(sent, `"jwt":"a.b.c"`) || !strings.Contains(sent, `"namespace_path":"my-group"`) {
		t.Errorf("body = %s, want the JWT and the namespace", sent)
	}
	if !out.Success || out.NamespacePath != "my-group" {
		t.Errorf("output = %+v, want my-group subscribed", out)
	}
	md := FormatJiraConnectSubscribeMarkdown(out)
	if strings.Contains(md, "a.b.c") || !strings.Contains(md, "my-group") {
		t.Errorf("markdown = %s, want the namespace and never the JWT", md)
	}
}

// TestSubscribeJiraConnect_Refusals covers the hint a refused JWT carries,
// the session's own token refused (which must not blame the JWT or the
// role), an error that is not a refusal, and the inputs refused before any
// request.
func TestSubscribeJiraConnect_Refusals(t *testing.T) {
	statuses := map[string]struct {
		status   int
		body     string
		wantHint bool
	}{
		"unverified jwt":        {status: http.StatusUnauthorized, body: `{"message":"401 Unauthorized - JWT authentication failed"}`, wantHint: true},
		"namespace not found":   {status: http.StatusNotFound, body: `{"message":"404 Namespace Not Found"}`, wantHint: true},
		"session token revoked": {status: http.StatusUnauthorized, body: `{"error":"invalid_token","error_description":"Token was revoked. You have to re-authorize from the user."}`}, //#nosec G101 -- test fixture, not a credential
		"server error":          {status: http.StatusInternalServerError, body: `{"message":"refused"}`},
	}
	for name, tt := range statuses {
		t.Run(name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := SubscribeJiraConnect(t.Context(), client, JiraConnectSubscribeInput{JWT: "x", NamespacePath: "g"})
			if err == nil {
				t.Fatal("error = nil, want the refusal")
			}
			if got := strings.Contains(err.Error(), "shared secret"); got != tt.wantHint {
				t.Errorf("error = %v, hint present %v, want %v", err, got, tt.wantHint)
			}
		})
	}
	refused := map[string]JiraConnectSubscribeInput{
		"no jwt":       {NamespacePath: "g"},
		"no namespace": {JWT: "x"},
	}
	for name, input := range refused {
		t.Run(name, func(t *testing.T) {
			var hits atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			}))
			if _, err := SubscribeJiraConnect(t.Context(), client, input); err == nil {
				t.Fatal("error = nil, want a refusal")
			}
			if hits.Load() != 0 {
				t.Errorf("%d requests sent, want none", hits.Load())
			}
		})
	}
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		client := testutil.NewTestClient(t, http.NotFoundHandler())
		if _, err := SubscribeJiraConnect(ctx, client, JiraConnectSubscribeInput{JWT: "x", NamespacePath: "g"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	})
}

// TestSubscribeJiraConnect_RequestNotBuilt_EndsTheSubscription verifies a
// request the client refuses to build ends the subscription with that error
// under its operation, its one request being the refused one.
func TestSubscribeJiraConnect_RequestNotBuilt_EndsTheSubscription(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := SubscribeJiraConnect(t.Context(), client, JiraConnectSubscribeInput{JWT: "x", NamespacePath: "g"})
	refused.AssertOnly(t, err, http.MethodPost, "/api/v4/integrations/jira_connect/subscriptions")
	if err == nil || !strings.HasPrefix(err.Error(), opJiraConnectSubscribe+":") {
		t.Errorf("error = %v, want it under %q", err, opJiraConnectSubscribe)
	}
}

// TestSubscribeJiraConnect_CarriesTheCallersContext holds the request to the
// handler's context.
func TestSubscribeJiraConnect_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"success":true}`)
	})
	if _, err := SubscribeJiraConnect(ctx, client, JiraConnectSubscribeInput{JWT: "x", NamespacePath: "g"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
