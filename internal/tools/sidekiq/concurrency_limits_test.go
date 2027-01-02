// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// concurrency_limits_test.go covers the three concurrency limit actions of a
// Sidekiq worker: the route, method and body each sends, the status they
// publish, the refusals before any request, the hints of GitLab's refusals
// and the context each request carries.
package sidekiq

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
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// limitBody is one API::Entities::SidekiqConcurrencyLimit with an override.
const limitBody = `{"worker_class":"Ci::BuildFinishedWorker","class_limit":10,"effective_limit":3,"adaptive_limit":null,"default_limit_requires_shard_context":false,"middleware_enabled":true,"disabled_for_worker":false,"override_limit":3,"override_ttl":600,"running_jobs":1,"deferred_jobs":0}`

// TestConcurrencyLimit_Actions_SendTheirRequest holds each action to its
// method, route and body, a namespaced class keeping its separator, and to the
// status it publishes.
func TestConcurrencyLimit_Actions_SendTheirRequest(t *testing.T) {
	tests := []struct {
		name               string
		call               func(context.Context, *gitlabclient.Client) (ConcurrencyLimitOutput, error)
		method, path, body string
	}{
		{name: "get", method: http.MethodGet, path: "/api/v4/admin/sidekiq/concurrency_limits/Ci::BuildFinishedWorker", call: func(ctx context.Context, c *gitlabclient.Client) (ConcurrencyLimitOutput, error) {
			return GetConcurrencyLimit(ctx, c, WorkerClassInput{WorkerClass: "Ci::BuildFinishedWorker"})
		}},
		{name: "set", method: http.MethodPut, path: "/api/v4/admin/sidekiq/concurrency_limits/Ci::BuildFinishedWorker", body: `{"limit":3,"ttl":600}`, call: func(ctx context.Context, c *gitlabclient.Client) (ConcurrencyLimitOutput, error) {
			return SetConcurrencyLimit(ctx, c, ConcurrencyLimitSetInput{WorkerClass: "Ci::BuildFinishedWorker", Limit: 3, TTL: 600})
		}},
		{name: "set without ttl", method: http.MethodPut, path: "/api/v4/admin/sidekiq/concurrency_limits/Ci::BuildFinishedWorker", body: `{"limit":3}`, call: func(ctx context.Context, c *gitlabclient.Client) (ConcurrencyLimitOutput, error) {
			return SetConcurrencyLimit(ctx, c, ConcurrencyLimitSetInput{WorkerClass: "Ci::BuildFinishedWorker", Limit: 3})
		}},
		{name: "delete", method: http.MethodDelete, path: "/api/v4/admin/sidekiq/concurrency_limits/Ci::BuildFinishedWorker", call: func(ctx context.Context, c *gitlabclient.Client) (ConcurrencyLimitOutput, error) {
			return DeleteConcurrencyLimit(ctx, c, WorkerClassInput{WorkerClass: "Ci::BuildFinishedWorker"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				got.Store([3]string{r.Method, r.URL.EscapedPath(), strings.TrimSpace(string(body))})
				testutil.RespondJSON(w, http.StatusOK, limitBody)
			}))
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if req := got.Load().([3]string); req != [3]string{tt.method, tt.path, tt.body} {
				t.Errorf("request = %q, want %q", req, [3]string{tt.method, tt.path, tt.body})
			}
			if out.WorkerClass != "Ci::BuildFinishedWorker" || out.OverrideLimit == nil || *out.OverrideLimit != 3 || out.AdaptiveLimit != nil || !out.MiddlewareEnabled {
				t.Errorf("output = %+v", out)
			}
		})
	}
}

// TestConcurrencyLimit_Refusals holds a missing worker class and limit to a
// refusal before any request, and GitLab's 404, 400 and 403 to their hints.
func TestConcurrencyLimit_Refusals(t *testing.T) {
	var sent atomic.Int32
	statuses := []int{http.StatusNotFound, http.StatusBadRequest, http.StatusForbidden}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := sent.Add(1)
		testutil.RespondJSON(w, statuses[(n-1)%3], `{"message":"refused"}`)
	}))
	if _, err := GetConcurrencyLimit(t.Context(), client, WorkerClassInput{WorkerClass: " "}); err == nil || !strings.Contains(err.Error(), "worker_class") {
		t.Errorf("without worker class: %v", err)
	}
	if _, err := SetConcurrencyLimit(t.Context(), client, ConcurrencyLimitSetInput{Limit: 1}); err == nil || !strings.HasPrefix(err.Error(), opConcurrencySet+": worker_class is required") {
		t.Errorf("set without worker class: %v", err)
	}
	if _, err := DeleteConcurrencyLimit(t.Context(), client, WorkerClassInput{}); err == nil || !strings.HasPrefix(err.Error(), opConcurrencyDelete+": worker_class is required") {
		t.Errorf("delete without worker class: %v", err)
	}
	if _, err := SetConcurrencyLimit(t.Context(), client, ConcurrencyLimitSetInput{WorkerClass: "W"}); err == nil || !strings.HasPrefix(err.Error(), opConcurrencySet+": limit is required") {
		t.Errorf("without limit: %v", err)
	}
	if sent.Load() != 0 {
		t.Fatal("a refused input reached GitLab")
	}
	for _, want := range []string{"registered class name", "paused worker", toolutil.HintAdministrator} {
		t.Run(want, func(t *testing.T) {
			_, err := SetConcurrencyLimit(t.Context(), client, ConcurrencyLimitSetInput{WorkerClass: "W", Limit: 1})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want one naming %q", err, want)
			}
		})
	}
}

// TestConcurrencyLimit_PermissionRefusals holds the administrator hint to the
// 403 of a caller who is none, away from the API guard's 403 for a blocked
// account and from a 401, which the route answers only for the token itself.
func TestConcurrencyLimit_PermissionRefusals(t *testing.T) {
	tests := []struct {
		name, body   string
		status       int
		wantAdminTip bool
	}{
		{name: "not an administrator", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, wantAdminTip: true},
		{name: "the token refused", status: http.StatusUnauthorized, body: `{"message":"401 Unauthorized"}`},
		{name: "blocked account", status: http.StatusForbidden, body: `{"message":"403 Forbidden - Your account has been blocked."}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := GetConcurrencyLimit(t.Context(), client, WorkerClassInput{WorkerClass: "W"})
			if err == nil {
				t.Fatal("error = nil, want the refusal")
			}
			if strings.Contains(err.Error(), toolutil.HintAdministrator) != tt.wantAdminTip {
				t.Errorf("error = %v, want the administrator hint %t", err, tt.wantAdminTip)
			}
		})
	}
}

// concurrencyAction is one concurrency limit action called with everything it
// requires, the operation its errors are under and the method it sends.
type concurrencyAction struct {
	name, op, method string
	call             func(context.Context, *gitlabclient.Client) error
}

// concurrencyActions are the three actions, each on the worker class W.
func concurrencyActions() []concurrencyAction {
	return []concurrencyAction{
		{name: "get", op: opConcurrencyGet, method: http.MethodGet, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetConcurrencyLimit(ctx, c, WorkerClassInput{WorkerClass: "W"})
			return err
		}},
		{name: "set", op: opConcurrencySet, method: http.MethodPut, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SetConcurrencyLimit(ctx, c, ConcurrencyLimitSetInput{WorkerClass: "W", Limit: 1})
			return err
		}},
		{name: "delete", op: opConcurrencyDelete, method: http.MethodDelete, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeleteConcurrencyLimit(ctx, c, WorkerClassInput{WorkerClass: "W"})
			return err
		}},
	}
}

// TestConcurrencyLimit_Requests_NotBuilt_EndTheAction holds each action to a
// request that could not be built: it ends in that failure under its own
// operation, having asked for that one request.
func TestConcurrencyLimit_Requests_NotBuilt_EndTheAction(t *testing.T) {
	for _, tt := range concurrencyActions() {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, "/api/v4/admin/sidekiq/concurrency_limits/W")
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want one under %s", err, tt.op)
			}
		})
	}
}

// TestConcurrencyLimit_OnAnEndedContext_AnswersItsErrorAlone holds each
// action to stopping before it builds a request when its context has already
// ended: the error is the context's own, with no operation around it.
func TestConcurrencyLimit_OnAnEndedContext_AnswersItsErrorAlone(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	for _, tt := range concurrencyActions() {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(testutil.CancelledCtx(t), client); err == nil || err.Error() != context.Canceled.Error() {
				t.Errorf("error = %v, want %v and nothing around it", err, context.Canceled)
			}
		})
	}
}

// TestConcurrencyLimit_Requests_CarryTheCallersContext proves each action
// hands its context to the request it sends.
func TestConcurrencyLimit_Requests_CarryTheCallersContext(t *testing.T) {
	for _, tt := range concurrencyActions() {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestFormatConcurrencyAndQueueMarkdown holds the two new cards to the
// values they show, a null limit to nothing, and an incomplete delete to the
// note that says to repeat it.
func TestFormatConcurrencyAndQueueMarkdown(t *testing.T) {
	three := int64(3)
	card := FormatConcurrencyLimitMarkdown(ConcurrencyLimitOutput{WorkerClass: "Ci::BuildFinishedWorker", EffectiveLimit: &three, MiddlewareEnabled: true})
	if !strings.Contains(card, "`Ci::BuildFinishedWorker`") || !strings.Contains(card, "**Effective Limit**: 3") || strings.Contains(card, "Adaptive Limit") {
		t.Errorf("limit card = %s", card)
	}
	partial := FormatQueueDeleteMarkdown(QueueDeleteOutput{DeletedJobs: 3, QueueSize: 7})
	if !strings.Contains(partial, "**Deleted Jobs**: 3") || !strings.Contains(partial, "same call again") {
		t.Errorf("partial delete card = %s", partial)
	}
	if done := FormatQueueDeleteMarkdown(QueueDeleteOutput{Completed: true}); strings.Contains(done, "same call again") {
		t.Errorf("complete delete card = %s", done)
	}
}
