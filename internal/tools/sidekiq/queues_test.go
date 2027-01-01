// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// queues_test.go covers the deletion of a Sidekiq queue's jobs: the route and
// the metadata it sends, what it publishes, the refusals before any request,
// the hints of GitLab's refusals and the context its request carries.
package sidekiq

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestDeleteQueueJobs_SendsTheMetadataAndPublishesTheResult holds the delete
// to its route, the metadata given as its query and the result it publishes.
func TestDeleteQueueJobs_SendsTheMetadataAndPublishesTheResult(t *testing.T) {
	var got atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Method + " " + r.URL.EscapedPath() + "?" + r.URL.RawQuery)
		testutil.RespondJSON(w, http.StatusOK, `{"completed":false,"deleted_jobs":3,"queue_size":7}`)
	}))
	out, err := DeleteQueueJobs(t.Context(), client, QueueDeleteInput{QueueName: "default", User: "root", WorkerClass: "PostReceive"})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(string); req != "DELETE /api/v4/admin/sidekiq/queues/default?user=root&worker_class=PostReceive" {
		t.Errorf("request = %s", req)
	}
	if out.DeletedJobs != 3 || out.QueueSize != 7 || out.Completed {
		t.Errorf("output = %+v", out)
	}
}

// TestDeleteQueueJobs_EveryMetadataKeyReachesTheQuery sets every key of
// [QueueMetadata], which mirrors Gitlab::SidekiqQueue::ALLOWED_KEYS, and holds
// the delete to sending each one in its query under the name its url tag
// gives, and nothing else: a key the encoder skipped would widen the delete to
// jobs the caller meant to keep, and no other test would notice.
func TestDeleteQueueJobs_EveryMetadataKeyReachesTheQuery(t *testing.T) {
	var metadata QueueMetadata
	fields := reflect.ValueOf(&metadata).Elem()
	want := make(map[string]string, fields.NumField())
	for index := range fields.NumField() {
		key, _, _ := strings.Cut(fields.Type().Field(index).Tag.Get("url"), ",")
		value := "value-of-" + key
		fields.Field(index).SetString(value)
		want[key] = value
	}
	var query atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query.Store(r.URL.Query())
		testutil.RespondJSON(w, http.StatusOK, `{"completed":true,"deleted_jobs":0,"queue_size":0}`)
	}))
	if _, err := DeleteQueueJobs(t.Context(), client, QueueDeleteInput{QueueName: "default", QueueMetadata: metadata}); err != nil {
		t.Fatalf("error: %v", err)
	}
	got := query.Load().(url.Values)
	for key, value := range want {
		t.Run(key, func(t *testing.T) {
			if got.Get(key) != value {
				t.Errorf("query[%q] = %q, want %q", key, got.Get(key), value)
			}
		})
	}
	if len(got) != len(want) {
		t.Errorf("query = %v, want exactly the %d metadata keys", got, len(want))
	}
}

// TestDeleteQueueJobs_Refusals holds a missing queue name and missing
// metadata to a refusal before any request, and GitLab's 400, 403 and 404 to
// their hints.
func TestDeleteQueueJobs_Refusals(t *testing.T) {
	var sent atomic.Int32
	statuses := []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := sent.Add(1)
		testutil.RespondJSON(w, statuses[(n-1)%3], `{"message":"refused"}`)
	}))
	if _, err := DeleteQueueJobs(t.Context(), client, QueueDeleteInput{User: "root"}); err == nil || !strings.Contains(err.Error(), "queue_name") {
		t.Errorf("without queue name: %v", err)
	}
	if _, err := DeleteQueueJobs(t.Context(), client, QueueDeleteInput{QueueName: "default", User: " "}); err == nil || !strings.Contains(err.Error(), "at least one metadata key") {
		t.Errorf("without metadata: %v", err)
	}
	if sent.Load() != 0 {
		t.Fatal("a refused input reached GitLab")
	}
	for _, want := range []string{"at least one metadata key", toolutil.HintAdministrator, "admin.sidekiq_queue_metrics"} {
		t.Run(want, func(t *testing.T) {
			_, err := DeleteQueueJobs(t.Context(), client, QueueDeleteInput{QueueName: "default", Project: "group/project"})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want one naming %q", err, want)
			}
		})
	}
}

// TestDeleteQueueJobs_PermissionRefusals holds the administrator hint to the
// 403 of a caller who is none, away from the API guard's 403 for a blocked
// account and from a 401, which the route answers only for the token itself.
func TestDeleteQueueJobs_PermissionRefusals(t *testing.T) {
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
			_, err := DeleteQueueJobs(t.Context(), client, QueueDeleteInput{QueueName: "default", User: "root"})
			if err == nil {
				t.Fatal("error = nil, want the refusal")
			}
			if strings.Contains(err.Error(), toolutil.HintAdministrator) != tt.wantAdminTip {
				t.Errorf("error = %v, want the administrator hint %t", err, tt.wantAdminTip)
			}
		})
	}
}

// TestDeleteQueueJobs_RequestNotBuilt_EndsTheDelete holds the delete to a
// request that could not be built: it ends in that failure under its own
// operation, having asked for that one request.
func TestDeleteQueueJobs_RequestNotBuilt_EndsTheDelete(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := DeleteQueueJobs(t.Context(), client, QueueDeleteInput{QueueName: "default", User: "root"})
	refused.AssertOnly(t, err, http.MethodDelete, "/api/v4/admin/sidekiq/queues/default")
	if err == nil || !strings.HasPrefix(err.Error(), opQueueDelete+":") {
		t.Errorf("error = %v, want one under %s", err, opQueueDelete)
	}
}

// TestDeleteQueueJobs_CarriesTheCallersContext proves the delete hands its
// context to the request it sends, and sends nothing on an ended one, whose
// error it answers with no operation around it.
func TestDeleteQueueJobs_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	input := QueueDeleteInput{QueueName: "default", User: "root"}
	if _, err := DeleteQueueJobs(ctx, client, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if _, err := DeleteQueueJobs(ctx, client, input); err == nil || err.Error() != context.Canceled.Error() {
		t.Fatalf("error on the ended context = %v, want %v and nothing around it", err, context.Canceled)
	}
}
