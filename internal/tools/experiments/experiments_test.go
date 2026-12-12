// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// experiments_test.go covers the five experiments actions: the route, query
// and body each sends, the context encoded as GitLab reads it, what they
// publish, the table and card, the refusals before any request, the hints of
// GitLab's refusals and the context each request carries.
package experiments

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

// assignmentBodyJSON is one API::Entities::Experiments::Assignment.
const assignmentBodyJSON = `{"experiment":"trial_redesign","variant":"candidate","context_key":"abc123","cached":true}`

// request is what one request carried.
type request struct {
	method, path, query, body string
}

// recordingClient answers every request with status and body and stores what
// the request carried.
func recordingClient(t *testing.T, status int, body string, got *atomic.Value) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		got.Store(request{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: strings.TrimSpace(string(payload))})
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// TestList_PublishesTheExperiments holds the list to its route and to the
// experiments, their state and context keys, it publishes.
func TestList_PublishesTheExperiments(t *testing.T) {
	var got atomic.Value
	answer := `[{"key":"trial_redesign","context":["user"],"definition":{"name":"trial_redesign","group":"group::acquisition","milestone":"19.1","type":"experiment","default_enabled":false},` +
		`"current_status":{"state":"conditional","gates":[{"key":"boolean","value":false},{"key":"percentage_of_actors","value":25}]}}]`
	out, err := List(t.Context(), recordingClient(t, http.StatusOK, answer, &got), ListInput{})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(request); req.method != http.MethodGet || req.path != "/api/v4/experiments" {
		t.Errorf("request = %+v", req)
	}
	if len(out.Experiments) != 1 || out.Experiments[0].CurrentStatus == nil || len(out.Experiments[0].CurrentStatus.Gates) != 2 {
		t.Fatalf("output = %+v", out)
	}
	md := FormatListMarkdown(out)
	if !strings.Contains(md, "| trial_redesign | user | conditional | group::acquisition | 19.1 |") || !strings.Contains(md, actionAssignmentGet) {
		t.Errorf("markdown = %s", md)
	}
	if empty := FormatListMarkdown(ListOutput{}); empty != toolutil.EmptyMessage("experiments") {
		t.Errorf("empty = %q", empty)
	}
}

// TestAssignmentActions_SendTheirRequest holds the read, the forced
// assignment, the clear and the cache drop to their method, route, query and
// body, the context encoded as context[key].
func TestAssignmentActions_SendTheirRequest(t *testing.T) {
	ctxOf := &Context{User: "alice", Project: "g/p"}
	tests := []struct {
		name   string
		status int
		call   func(context.Context, *gitlabclient.Client) error
		want   request
	}{
		{name: "get", status: http.StatusOK, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := AssignmentGet(ctx, c, AssignmentInput{ExperimentName: "trial_redesign", Context: ctxOf})
			if err == nil && (out.Variant != "candidate" || !out.Cached) {
				return errors.New("assignment not published")
			}
			return err
		}, want: request{method: http.MethodGet, path: "/api/v4/experiments/trial_redesign/assignments", query: "context%5Bproject%5D=g%2Fp&context%5Buser%5D=alice"}},
		{name: "create", status: http.StatusOK, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := AssignmentCreate(ctx, c, AssignmentCreateInput{ExperimentName: "trial_redesign", Variant: "candidate", Context: &Context{User: "alice"}})
			return err
		}, want: request{method: http.MethodPost, path: "/api/v4/experiments/trial_redesign/assignments", body: `{"variant":"candidate","context":{"user":"alice"}}`}},
		{name: "delete for the caller", status: http.StatusNoContent, call: func(ctx context.Context, c *gitlabclient.Client) error {
			return AssignmentDelete(ctx, c, AssignmentInput{ExperimentName: "trial_redesign"})
		}, want: request{method: http.MethodDelete, path: "/api/v4/experiments/trial_redesign/assignments"}},
		{name: "delete for a context", status: http.StatusNoContent, call: func(ctx context.Context, c *gitlabclient.Client) error {
			return AssignmentDelete(ctx, c, AssignmentInput{ExperimentName: "trial_redesign", Context: &Context{User: "alice", Namespace: "g", Project: "g/p"}})
		}, want: request{
			method: http.MethodDelete, path: "/api/v4/experiments/trial_redesign/assignments",
			query: "context%5Bnamespace%5D=g&context%5Bproject%5D=g%2Fp&context%5Buser%5D=alice",
		}},
		{name: "cache delete", status: http.StatusNoContent, call: func(ctx context.Context, c *gitlabclient.Client) error {
			return CacheDelete(ctx, c, CacheDeleteInput{Name: "old experiment"})
		}, want: request{method: http.MethodDelete, path: "/api/v4/experiments/old%20experiment/cache"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			if err := tt.call(t.Context(), recordingClient(t, tt.status, assignmentBodyJSON, &got)); err != nil {
				t.Fatalf("error: %v", err)
			}
			if req := got.Load().(request); req != tt.want {
				t.Errorf("request = %+v, want %+v", req, tt.want)
			}
		})
	}
	md := FormatAssignmentMarkdown(AssignmentOutput{Experiment: "trial_redesign", Variant: "candidate", ContextKey: "abc123", Cached: true})
	if !strings.Contains(md, "`abc123`") || !strings.Contains(md, actionAssignmentDelete) {
		t.Errorf("card = %s", md)
	}
}

// TestRefusals_CarryTheirHints holds GitLab's 403, 401 and 400 to the way
// out each names, and a status no hint is about to GitLab's message alone.
func TestRefusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{status: http.StatusForbidden, want: "team members"},
		{status: http.StatusUnauthorized, want: "team members"},
		{status: http.StatusBadRequest, want: "admin.experiment_list"},
		{status: http.StatusConflict, want: "refused"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			var got atomic.Value
			if _, err := List(t.Context(), recordingClient(t, tt.status, `{"message":"refused"}`, &got), ListInput{}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestRefusals_SendNothing holds every missing or unsafe parameter, and an
// ended context, to a refusal before any request.
func TestRefusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	tests := []struct {
		name, want string
		call       func(context.Context) error
	}{
		{name: "get without experiment", want: paramExperimentName, call: func(ctx context.Context) error {
			_, err := AssignmentGet(ctx, client, AssignmentInput{})
			return err
		}},
		{name: "create without variant", want: "variant", call: func(ctx context.Context) error {
			_, err := AssignmentCreate(ctx, client, AssignmentCreateInput{ExperimentName: "e"})
			return err
		}},
		{name: "delete with a traversal", want: paramExperimentName, call: func(ctx context.Context) error {
			return AssignmentDelete(ctx, client, AssignmentInput{ExperimentName: ".."})
		}},
		{name: "cache delete without name", want: paramName, call: func(ctx context.Context) error {
			return CacheDelete(ctx, client, CacheDeleteInput{Name: " "})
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
	if _, err := List(ended, client, ListInput{}); !errors.Is(err, context.Canceled) {
		t.Errorf("error on an ended context = %v, want context.Canceled", err)
	}
}

// TestRequests_CarryTheCallersContext proves each action hands its context
// to the request it sends.
func TestRequests_CarryTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := List(ctx, c, ListInput{})
			return err
		}},
		{name: "get", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := AssignmentGet(ctx, c, AssignmentInput{ExperimentName: "e"})
			return err
		}},
		{name: "create", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := AssignmentCreate(ctx, c, AssignmentCreateInput{ExperimentName: "e", Variant: "v"})
			return err
		}},
		{name: "delete", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return AssignmentDelete(ctx, c, AssignmentInput{ExperimentName: "e"})
		}},
		{name: "cache delete", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return CacheDelete(ctx, c, CacheDeleteInput{Name: "e"})
		}},
	}
	for _, tt := range tests {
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
