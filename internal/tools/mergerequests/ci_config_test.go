// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// ci_config_test.go covers the merge request that adds a CI/CD configuration
// to a project (POST /projects/:id/create_ci_config): the route it posts to
// with no body, the merge request it answers with, the refusals the route
// documents and their hints, and the context the request carries.
package mergerequests

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// ciConfigMRJSON is the merge request the route answers with, as GitLab's
// service opens it.
const ciConfigMRJSON = `{"id":900,"iid":4,"project_id":42,"title":"Add ci config file","state":"opened",` +
	`"source_branch":"add-ci-config-0a1b2c3d4e5f6a7b","target_branch":"main","web_url":"https://gitlab.example.com/g/p/-/merge_requests/4",` +
	`"detailed_merge_status":"mergeable"}`

// TestCreateCIConfig_Success_PostsWithNoBodyAndAnswersTheMergeRequest holds
// the action to a POST of the escaped project path with no body, and its
// output to the merge request GitLab opened.
func TestCreateCIConfig_Success_PostsWithNoBodyAndAnswersTheMergeRequest(t *testing.T) {
	var body []byte
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/projects/g%2Fp/create_ci_config", func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		testutil.RespondJSON(w, http.StatusCreated, ciConfigMRJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := CreateCIConfig(t.Context(), client, CreateCIConfigInput{ProjectID: "g/p"})
	if err != nil {
		t.Fatalf("CreateCIConfig() error: %v", err)
	}
	if out.IID != 4 || out.Title != "Add ci config file" || out.SourceBranch != "add-ci-config-0a1b2c3d4e5f6a7b" ||
		out.TargetBranch != "main" || out.State != "opened" || out.WebURL != "https://gitlab.example.com/g/p/-/merge_requests/4" {
		t.Errorf("output = %+v, want merge request !4 from add-ci-config into main", out)
	}
	if len(strings.TrimSpace(string(body))) > 0 && strings.TrimSpace(string(body)) != "{}" && strings.TrimSpace(string(body)) != "null" {
		t.Errorf("request body = %q, want none: the route declares no parameter", body)
	}
}

// TestCreateCIConfig_MissingProject_SendsNothing verifies the action refuses
// an empty project_id before any request.
func TestCreateCIConfig_MissingProject_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	_, err := CreateCIConfig(t.Context(), client, CreateCIConfigInput{})
	if err == nil || !strings.Contains(err.Error(), "project_id") {
		t.Errorf("error = %v, want one naming project_id", err)
	}
}

// TestCreateCIConfig_Refusals_CarryTheirHints drives the action against each
// refusal the route documents and holds the error to the hint's words.
func TestCreateCIConfig_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{name: "forbidden", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, want: "Developer role"},
		{name: "already configured", status: http.StatusUnprocessableEntity, body: `{"message":"Ci config already present"}`, want: "already holds a CI configuration"},
		{name: "branch not created", status: http.StatusBadRequest, body: `{"message":"Branch already exists"}`, want: "add-ci-config branch"},
		{name: "not found", status: http.StatusNotFound, body: `{"message":"404 Project Not Found"}`, want: "Enterprise Edition"},
		{name: "server error", status: http.StatusInternalServerError, body: `{"message":"boom"}`, want: opCreateCIConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := CreateCIConfig(t.Context(), client, CreateCIConfigInput{ProjectID: "42"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to say %q", err, tt.want)
			}
		})
	}
}

// TestCreateCIConfig_Request_CarriesTheHandlersContext proves the POST is
// sent with the caller's context, and that a context already cancelled sends
// nothing.
func TestCreateCIConfig_Request_CarriesTheHandlersContext(t *testing.T) {
	t.Run("cancelled in flight", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusCreated, ciConfigMRJSON)
		})
		if _, err := CreateCIConfig(ctx, client, CreateCIConfigInput{ProjectID: "42"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
		}
	})
	t.Run("cancelled before", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		if _, err := CreateCIConfig(testutil.CancelledCtx(t), client, CreateCIConfigInput{ProjectID: "42"}); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	})
}

// TestCreateCIConfig_UndecodableAnswer_IsAnError verifies an answer that is
// not a merge request is the operation's error rather than an empty output.
func TestCreateCIConfig_UndecodableAnswer_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `["not","a","merge request"]`)
	}))
	if _, err := CreateCIConfig(t.Context(), client, CreateCIConfigInput{ProjectID: "42"}); err == nil {
		t.Error("CreateCIConfig() error = nil for an answer that is not a merge request")
	}
}
