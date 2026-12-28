// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// increment_test.go covers the two Service Ping increments: the route and
// body each sends, the acceptance it publishes and its card, the refusals
// before any request, the hints of GitLab's refusals and the context each
// request carries.
package usagedata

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

// incrementCall is one of the two increments.
type incrementCall func(context.Context, *gitlabclient.Client, IncrementInput) (IncrementOutput, error)

// TestIncrements_SendTheEventAndPublishTheAcceptance holds each increment to
// its route and body and to the acceptance it publishes.
func TestIncrements_SendTheEventAndPublishTheAcceptance(t *testing.T) {
	tests := []struct {
		name, path string
		call       incrementCall
	}{
		{name: "counter", path: "/api/v4/usage_data/increment_counter", call: IncrementCounter},
		{name: "unique users", path: "/api/v4/usage_data/increment_unique_users", call: IncrementUniqueUsers},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var method, path, body atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				payload, _ := io.ReadAll(r.Body)
				method.Store(r.Method)
				path.Store(r.URL.Path)
				body.Store(strings.TrimSpace(string(payload)))
				w.WriteHeader(http.StatusOK)
			}))
			out, err := tt.call(t.Context(), client, IncrementInput{Event: "i_quickactions_page"})
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if method.Load() != http.MethodPost || path.Load() != tt.path || body.Load() != `{"event":"i_quickactions_page"}` {
				t.Errorf("request = %v %v %v", method.Load(), path.Load(), body.Load())
			}
			if out.Event != "i_quickactions_page" || out.Status != statusAccepted {
				t.Errorf("output = %+v", out)
			}
			if md := FormatIncrementMarkdown(out); !strings.Contains(md, "`i_quickactions_page`") || !strings.Contains(md, actionServicePing) {
				t.Errorf("markdown = %s", md)
			}
		})
	}
}

// TestIncrements_Refusals_CarryTheirHints holds GitLab's 404 and 429 to the
// way out each names.
func TestIncrements_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{status: http.StatusNotFound, want: "admin.usage_data_metric_definitions"},
		{status: http.StatusTooManyRequests, want: "Wait before"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			if _, err := IncrementCounter(t.Context(), client, IncrementInput{Event: "e"}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestIncrements_RequestNotBuilt_EndsTheIncrement holds each increment to a
// request that could not be built: it ends in that failure under its own
// operation, having asked for that one request.
func TestIncrements_RequestNotBuilt_EndsTheIncrement(t *testing.T) {
	tests := []struct {
		name, op, path string
		call           incrementCall
	}{
		{name: "counter", op: opIncrementCounter, path: "/api/v4/usage_data/increment_counter", call: IncrementCounter},
		{name: "unique users", op: opIncrementUniqueUsers, path: "/api/v4/usage_data/increment_unique_users", call: IncrementUniqueUsers},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			_, err := tt.call(t.Context(), client, IncrementInput{Event: "e"})
			refused.AssertOnly(t, err, http.MethodPost, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want one under %s", err, tt.op)
			}
		})
	}
}

// TestIncrements_Refusals_SendNothing holds a missing event to a refusal, and
// an ended context to its own error with no operation around it, before any
// request.
func TestIncrements_Refusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := IncrementUniqueUsers(t.Context(), client, IncrementInput{Event: " "}); err == nil || !strings.Contains(err.Error(), "event") {
		t.Errorf("without event = %v", err)
	}
	if _, err := IncrementCounter(testutil.CancelledCtx(t), client, IncrementInput{Event: "e"}); err == nil || err.Error() != context.Canceled.Error() {
		t.Errorf("error on an ended context = %v, want %v and nothing around it", err, context.Canceled)
	}
}

// TestIncrements_CarryTheCallersContext proves each increment hands its
// context to the request it sends.
func TestIncrements_CarryTheCallersContext(t *testing.T) {
	for name, call := range map[string]incrementCall{"counter": IncrementCounter, "unique users": IncrementUniqueUsers} {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			})
			if _, err := call(ctx, client, IncrementInput{Event: "e"}); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}
