// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// custom_headers_test.go covers the custom headers of a system hook: the
// route and body of the set and the delete, the escaping of the header's
// name, the refusals before any request, the hints of GitLab's refusals, the
// guard that confirms replacing a header, and the context each request
// carries.
package systemhooks

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestSetCustomHeader_SendsTheValueToTheEscapedName holds the set to its
// method, to the header's name escaped as one path segment and to the value
// in the body.
func TestSetCustomHeader_SendsTheValueToTheEscapedName(t *testing.T) {
	// The request under test is the write, so the server runs with
	// confirmation switched off: the guard is held by its own test below.
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	var method, path, body atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		method.Store(r.Method)
		path.Store(r.URL.EscapedPath())
		body.Store(strings.TrimSpace(string(payload)))
		w.WriteHeader(http.StatusNoContent)
	}))
	if err := SetCustomHeader(t.Context(), client, SetCustomHeaderInput{ID: 7, Key: "X Api", Value: "s3cret"}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if method.Load() != http.MethodPut || path.Load() != "/api/v4/hooks/7/custom_headers/X%20Api" || body.Load() != `{"value":"s3cret"}` {
		t.Errorf("request = %v %v %v", method.Load(), path.Load(), body.Load())
	}
}

// TestDeleteCustomHeader_SendsTheName holds the delete to its route.
func TestDeleteCustomHeader_SendsTheName(t *testing.T) {
	var method, path atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method.Store(r.Method)
		path.Store(r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	}))
	if err := DeleteCustomHeader(t.Context(), client, DeleteCustomHeaderInput{ID: 7, Key: "Authorization"}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if method.Load() != http.MethodDelete || path.Load() != "/api/v4/hooks/7/custom_headers/Authorization" {
		t.Errorf("request = %v %v", method.Load(), path.Load())
	}
}

// TestCustomHeader_Refusals_CarryTheirHints holds GitLab's 404 and 422 to
// the way out each names.
func TestCustomHeader_Refusals_CarryTheirHints(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	tests := []struct {
		status int
		want   string
	}{
		{status: http.StatusNotFound, want: "admin.system_hook_get"},
		{status: http.StatusUnprocessableEntity, want: "255 characters"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			if err := SetCustomHeader(t.Context(), client, SetCustomHeaderInput{ID: 7, Key: "X-Api", Value: "v"}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("set error = %v, want one naming %q", err, tt.want)
			}
			if err := DeleteCustomHeader(t.Context(), client, DeleteCustomHeaderInput{ID: 7, Key: "X-Api"}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("delete error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestCustomHeader_RequestThatCannotBeBuilt_IsTheHandlersError holds both
// calls to returning the error of a request client-go refuses to build, and to
// asking for no other one.
func TestCustomHeader_RequestThatCannotBeBuilt_IsTheHandlersError(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	const path = "/api/v4/hooks/7/custom_headers/X-Api"

	client, refused := testutil.NewRefusingClient(t)
	refused.AssertOnly(t, SetCustomHeader(t.Context(), client, SetCustomHeaderInput{ID: 7, Key: "X-Api", Value: "v"}), http.MethodPut, path)

	client, refused = testutil.NewRefusingClient(t)
	refused.AssertOnly(t, DeleteCustomHeader(t.Context(), client, DeleteCustomHeaderInput{ID: 7, Key: "X-Api"}), http.MethodDelete, path)
}

// TestCustomHeader_Refusals_SendNothing holds every missing or unsafe
// parameter, and an ended context, to a refusal before any request.
func TestCustomHeader_Refusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	tests := []struct {
		name, want string
		call       func(context.Context) error
	}{
		{name: "set without id", want: "id", call: func(ctx context.Context) error {
			return SetCustomHeader(ctx, client, SetCustomHeaderInput{Key: "k", Value: "v"})
		}},
		{name: "set without key", want: "key", call: func(ctx context.Context) error {
			return SetCustomHeader(ctx, client, SetCustomHeaderInput{ID: 1, Value: "v"})
		}},
		{name: "set without value", want: "value", call: func(ctx context.Context) error {
			return SetCustomHeader(ctx, client, SetCustomHeaderInput{ID: 1, Key: "k"})
		}},
		{name: "set with a traversal", want: "key", call: func(ctx context.Context) error {
			return SetCustomHeader(ctx, client, SetCustomHeaderInput{ID: 1, Key: "..", Value: "v"})
		}},
		{name: "delete without key", want: "key", call: func(ctx context.Context) error {
			return DeleteCustomHeader(ctx, client, DeleteCustomHeaderInput{ID: 1})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(t.Context()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %s", err, tt.want)
			}
		})
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if err := DeleteCustomHeader(ended, client, DeleteCustomHeaderInput{ID: 1, Key: "k"}); !errors.Is(err, context.Canceled) {
		t.Errorf("error on an ended context = %v, want context.Canceled", err)
	}
}

// TestSetCustomHeader_ReplacingAHeader_IsAskedAbout holds the guard to
// reading the hook and refusing, without a confirmation, a header the hook
// already sends, and to writing a new one unasked.
func TestSetCustomHeader_ReplacingAHeader_IsAskedAbout(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "false")
	var writes atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{"id":7,"url":"https://hook.example","custom_headers":[{"key":"Authorization"}]}`)
			return
		}
		writes.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	if err := SetCustomHeader(t.Context(), client, SetCustomHeaderInput{ID: 7, Key: "Authorization", Value: "v"}); err == nil {
		t.Error("replacing a header the hook sends was written without a confirmation")
	}
	if writes.Load() != 0 {
		t.Fatalf("%d write(s) sent before the replacement was confirmed", writes.Load())
	}
	if err := SetCustomHeader(t.Context(), client, SetCustomHeaderInput{ID: 7, Key: "X-Fresh", Value: "v"}); err != nil {
		t.Errorf("a new header was refused: %v", err)
	}
	if writes.Load() != 1 {
		t.Errorf("writes = %d, want the new header's one", writes.Load())
	}
}

// TestCustomHeader_Requests_CarryTheCallersContext proves both actions hand
// their context to the request they send.
func TestCustomHeader_Requests_CarryTheCallersContext(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "set", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return SetCustomHeader(ctx, c, SetCustomHeaderInput{ID: 1, Key: "k", Value: "v"})
		}},
		{name: "delete", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteCustomHeader(ctx, c, DeleteCustomHeaderInput{ID: 1, Key: "k"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}
