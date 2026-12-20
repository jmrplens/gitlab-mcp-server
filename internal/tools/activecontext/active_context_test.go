// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// active_context_test.go covers the seven ActiveContext actions: the method,
// route and body each sends, what each publishes, the refusals before any
// request, the hints of GitLab's refusals and the context each request
// carries.
package activecontext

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

// The entities GitLab answers, as API::Entities::Ai::ActiveContext renders
// them.
const (
	connectionBody = `{"id":3,"name":"elastic","adapter_class":"ActiveContext::Databases::Elasticsearch::Adapter","prefix":"gitlab","active":true,` +
		`"created_at":"2026-12-04T10:00:00.000Z","updated_at":"2026-12-04T11:00:00.000Z"}`
	collectionAnswer = `{"id":1,"name":"gitlab_active_context_code","connection_id":3,"options":{"queue_shard_count":24,"queue_shard_limit":1000},` +
		`"created_at":"2026-12-04T10:00:00.000Z","updated_at":"2026-12-04T11:00:00.000Z"}`
	namespaceBody = `{"id":5,"namespace_id":9970,"connection_id":3,"state":"pending","created_at":"2026-12-04T10:00:00.000Z","updated_at":"2026-12-04T11:00:00.000Z"}`
)

// request is what one request carried.
type request struct {
	method, path, body string
}

// recordingClient answers every request with status and body, and stores
// what the request carried.
func recordingClient(t *testing.T, status int, body string, got *atomic.Value) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		got.Store(request{method: r.Method, path: r.URL.EscapedPath(), body: strings.TrimSpace(string(payload))})
		testutil.RespondJSON(w, status, body)
	}))
}

// int64Ptr returns a pointer to v.
func int64Ptr(v int64) *int64 { return new(v) }

// TestListConnections_PublishesEveryConnection holds the list to its route
// and to the connections GitLab answered, and a null answer to an empty
// list rather than a missing one.
func TestListConnections_PublishesEveryConnection(t *testing.T) {
	var got atomic.Value
	out, err := ListConnections(t.Context(), recordingClient(t, http.StatusOK, "["+connectionBody+"]", &got), ConnectionListInput{})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(request); req.method != http.MethodGet || req.path != "/api/v4/admin/active_context/connections" {
		t.Errorf("request = %+v", req)
	}
	if len(out.Connections) != 1 || out.Connections[0].ID != 3 || !out.Connections[0].Active || out.Connections[0].Prefix != "gitlab" {
		t.Errorf("output = %+v", out)
	}

	empty, err := ListConnections(t.Context(), recordingClient(t, http.StatusOK, "null", &got), ConnectionListInput{})
	if err != nil || empty.Connections == nil || len(empty.Connections) != 0 {
		t.Errorf("empty answer = %+v, %v, want an empty list", empty, err)
	}
}

// TestWrites_SendTheirRequest holds every write to its method, route and
// body, and to what it publishes.
func TestWrites_SendTheirRequest(t *testing.T) {
	tests := []struct {
		name   string
		answer string
		call   func(context.Context, *gitlabclient.Client) error
		want   request
	}{
		{name: "activate", answer: connectionBody, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := ActivateConnection(ctx, c, ConnectionActivateInput{ConnectionID: 3})
			if err == nil && (out.ID != 3 || !out.Active) {
				return errors.New("connection not published")
			}
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/active_context/connections/activate", body: `{"connection_id":3}`}},
		{name: "deactivate the active one", answer: connectionBody, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeactivateConnection(ctx, c, ConnectionDeactivateInput{})
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/active_context/connections/deactivate", body: `{}`}},
		{name: "deactivate one", answer: connectionBody, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeactivateConnection(ctx, c, ConnectionDeactivateInput{ConnectionID: 3})
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/active_context/connections/deactivate", body: `{"connection_id":3}`}},
		{name: "collection by name", answer: collectionAnswer, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := UpdateCollection(ctx, c, CollectionUpdateInput{CollectionID: "gitlab_active_context_code", QueueShardCount: int64Ptr(24)})
			if err == nil && (out.ConnectionID != 3 || out.Options["queue_shard_limit"] == nil) {
				return errors.New("collection not published")
			}
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/active_context/collections/gitlab_active_context_code", body: `{"queue_shard_count":24}`}},
		{name: "collection by ID on a connection", answer: collectionAnswer, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateCollection(ctx, c, CollectionUpdateInput{CollectionID: "1", QueueShardLimit: int64Ptr(500), ConnectionID: 3})
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/active_context/collections/1", body: `{"queue_shard_limit":500,"connection_id":3}`}},
		{name: "retry queue of a collection", answer: collectionAnswer, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateCollection(ctx, c, CollectionUpdateInput{CollectionID: "1", RetryQueueShardCount: int64Ptr(2)})
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/active_context/collections/1", body: `{"retry_queue_shard_count":2}`}},
		{name: "enabled namespace", answer: namespaceBody, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := UpdateNamespace(ctx, c, NamespaceUpdateInput{NamespaceID: "my-group", State: "pending"})
			if err == nil && (out.NamespaceID != 9970 || out.State != "pending") {
				return errors.New("enabled namespace not published")
			}
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/active_context/code/enabled_namespaces", body: `{"namespace_id":"my-group","state":"pending"}`}},
		{name: "namespace update on a connection", answer: namespaceBody, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNamespace(ctx, c, NamespaceUpdateInput{NamespaceID: "my-group", State: "ready", ConnectionID: 3})
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/active_context/code/enabled_namespaces", body: `{"namespace_id":"my-group","state":"ready","connection_id":3}`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			if err := tt.call(t.Context(), recordingClient(t, http.StatusOK, tt.answer, &got)); err != nil {
				t.Fatalf("error: %v", err)
			}
			if req := got.Load().(request); req != tt.want {
				t.Errorf("request = %+v, want %+v", req, tt.want)
			}
		})
	}
}

// TestDeadQueue_SendsItsRequests holds the clear and the replay of the dead
// queue to their method, route and body, and to what each publishes.
func TestDeadQueue_SendsItsRequests(t *testing.T) {
	var got atomic.Value
	cleared, err := ClearDeadQueue(t.Context(), recordingClient(t, http.StatusOK, `{"cleared":7}`, &got), DeadQueueClearInput{})
	if err != nil || cleared.Cleared != 7 {
		t.Fatalf("clear = %+v, %v, want 7 items cleared", cleared, err)
	}
	if req := got.Load().(request); req != (request{method: http.MethodDelete, path: "/api/v4/admin/active_context/dead_queue"}) {
		t.Errorf("clear request = %+v", req)
	}

	replayed, err := ReplayDeadQueue(t.Context(), recordingClient(t, http.StatusCreated, `{"enqueued":true,"target_queue":"retry_queue","task_id":12}`, &got),
		DeadQueueReplayInput{SourceQueue: "dead_queue", TargetQueue: "retry_queue"})
	if err != nil || !replayed.Enqueued || replayed.TaskID != 12 || replayed.TargetQueue != "retry_queue" {
		t.Fatalf("replay = %+v, %v, want task 12 enqueued on retry_queue", replayed, err)
	}
	want := request{method: http.MethodPost, path: "/api/v4/admin/active_context/dead_queue/replay", body: `{"source_queue":"dead_queue","target_queue":"retry_queue"}`}
	if req := got.Load().(request); req != want {
		t.Errorf("replay request = %+v, want %+v", req, want)
	}
}

// TestRefusals_CarryTheirHints holds GitLab's 404, 400, 403 and any other
// refusal to the way out each names.
func TestRefusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		status int
		body   string
		want   string
	}{
		{status: http.StatusNotFound, body: `{"message":"404 Connection Not Found"}`, want: actionConnectionList},
		{status: http.StatusBadRequest, body: `{"message":"Unknown queue 'x'"}`, want: "retry_queue"},
		{status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, want: "administrator"},
		{status: http.StatusUnprocessableEntity, body: `{"message":"422 Unprocessable entity - shard count unchanged"}`, want: "shard count unchanged"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			var got atomic.Value
			_, err := ReplayDeadQueue(t.Context(), recordingClient(t, tt.status, tt.body, &got), DeadQueueReplayInput{SourceQueue: "dead_queue", TargetQueue: "x"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestRefusals_BadRequestOutsideAReplay_CarriesNoQueueHint holds a 400 of
// any operation but the replay to GitLab's own words: the queue hint is about
// the replay's queue, and on another operation it would send a model after a
// parameter the call does not have.
func TestRefusals_BadRequestOutsideAReplay_CarriesNoQueueHint(t *testing.T) {
	var got atomic.Value
	client := recordingClient(t, http.StatusBadRequest, `{"error":"connection_id is invalid"}`, &got)
	_, err := UpdateCollection(t.Context(), client, CollectionUpdateInput{CollectionID: "1", QueueShardLimit: int64Ptr(1)})
	if err == nil || !strings.Contains(err.Error(), "connection_id is invalid") {
		t.Fatalf("error = %v, want GitLab's refusal", err)
	}
	if strings.Contains(err.Error(), "retry_queue") {
		t.Errorf("error = %v, want no hint about the replay's queues", err)
	}
}

// optionalConnectionRefusal is what a negative connection_id is refused with:
// the parameter is optional, so the refusal says how to leave it out rather
// than that it is required.
const optionalConnectionRefusal = "connection_id must be a positive ID or left out"

// TestRefusals_SendNothing holds every missing or invalid parameter, and an
// ended context, to a refusal before any request.
func TestRefusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	tests := []struct {
		name, want string
		call       func(context.Context) error
	}{
		{name: "activate without connection", want: paramConnectionID, call: func(ctx context.Context) error {
			_, err := ActivateConnection(ctx, client, ConnectionActivateInput{})
			return err
		}},
		{name: "deactivate a negative connection", want: optionalConnectionRefusal, call: func(ctx context.Context) error {
			_, err := DeactivateConnection(ctx, client, ConnectionDeactivateInput{ConnectionID: -1})
			return err
		}},
		{name: "collection without its name", want: paramCollectionID, call: func(ctx context.Context) error {
			_, err := UpdateCollection(ctx, client, CollectionUpdateInput{CollectionID: " ", QueueShardCount: int64Ptr(1)})
			return err
		}},
		{name: "collection with a dot segment", want: paramCollectionID, call: func(ctx context.Context) error {
			_, err := UpdateCollection(ctx, client, CollectionUpdateInput{CollectionID: "..", QueueShardCount: int64Ptr(1)})
			return err
		}},
		{name: "collection changing nothing", want: "queue_shard_count", call: func(ctx context.Context) error {
			_, err := UpdateCollection(ctx, client, CollectionUpdateInput{CollectionID: "1"})
			return err
		}},
		{name: "collection on a negative connection", want: optionalConnectionRefusal, call: func(ctx context.Context) error {
			_, err := UpdateCollection(ctx, client, CollectionUpdateInput{CollectionID: "1", QueueShardLimit: int64Ptr(1), ConnectionID: -2})
			return err
		}},
		{name: "namespace without its ID", want: paramNamespaceID, call: func(ctx context.Context) error {
			_, err := UpdateNamespace(ctx, client, NamespaceUpdateInput{State: "ready"})
			return err
		}},
		{name: "namespace without a state", want: paramState, call: func(ctx context.Context) error {
			_, err := UpdateNamespace(ctx, client, NamespaceUpdateInput{NamespaceID: "1"})
			return err
		}},
		{name: "namespace in a state GitLab does not take", want: "must be one of: pending, ready", call: func(ctx context.Context) error {
			_, err := UpdateNamespace(ctx, client, NamespaceUpdateInput{NamespaceID: "1", State: "indexing"})
			return err
		}},
		{name: "namespace on a negative connection", want: optionalConnectionRefusal, call: func(ctx context.Context) error {
			_, err := UpdateNamespace(ctx, client, NamespaceUpdateInput{NamespaceID: "1", State: "ready", ConnectionID: -1})
			return err
		}},
		{name: "collection changing both shard counts", want: "not both", call: func(ctx context.Context) error {
			_, err := UpdateCollection(ctx, client, CollectionUpdateInput{CollectionID: "1", QueueShardCount: int64Ptr(1), RetryQueueShardCount: int64Ptr(1)})
			return err
		}},
		{name: "replay without a source", want: paramSourceQueue, call: func(ctx context.Context) error {
			_, err := ReplayDeadQueue(ctx, client, DeadQueueReplayInput{SourceQueue: " ", TargetQueue: "code"})
			return err
		}},
		{name: "replay from a queue GitLab does not read", want: "must be one of: dead_queue, retry_queue, code_retry", call: func(ctx context.Context) error {
			_, err := ReplayDeadQueue(ctx, client, DeadQueueReplayInput{SourceQueue: "code", TargetQueue: "code"})
			return err
		}},
		{name: "replay without a target", want: paramTargetQueue, call: func(ctx context.Context) error {
			_, err := ReplayDeadQueue(ctx, client, DeadQueueReplayInput{SourceQueue: "dead_queue", TargetQueue: " "})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(t.Context()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %s", err, tt.want)
			}
		})
	}
}

// TestEndedContext_SendsNothing holds every action to returning the ended
// context's error before it builds a request.
func TestEndedContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for name, call := range everyAction() {
		t.Run(name, func(t *testing.T) {
			if err := call(ended, client); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestRequests_CarryTheCallersContext proves each action hands its context
// to the request it sends.
func TestRequests_CarryTheCallersContext(t *testing.T) {
	for name, call := range everyAction() {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestSend_RefusesARequestItCannotBuild holds send to the error client-go's
// NewRequest returns, here for a method net/http refuses, and the list to
// GitLab's refusal, each before anything is decoded.
func TestSend_RefusesARequestItCannotBuild(t *testing.T) {
	var got atomic.Value
	client := recordingClient(t, http.StatusOK, `{}`, &got)
	if err := send(t.Context(), client, opConnectionList, "BAD METHOD", connectionsPath, nil, nil); err == nil || !strings.Contains(err.Error(), opConnectionList) {
		t.Errorf("error = %v, want the build refusal under %s", err, opConnectionList)
	}
	if got.Load() != nil {
		t.Errorf("a request was sent: %+v", got.Load())
	}
	if _, err := ListConnections(t.Context(), recordingClient(t, http.StatusForbidden, `{"message":"403 Forbidden"}`, &got), ConnectionListInput{}); err == nil {
		t.Error("list error = nil, want GitLab's refusal")
	}
}

// everyAction calls each action with a valid input.
func everyAction() map[string]func(context.Context, *gitlabclient.Client) error {
	return map[string]func(context.Context, *gitlabclient.Client) error{
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListConnections(ctx, c, ConnectionListInput{})
			return err
		},
		"activate": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ActivateConnection(ctx, c, ConnectionActivateInput{ConnectionID: 1})
			return err
		},
		"deactivate": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeactivateConnection(ctx, c, ConnectionDeactivateInput{})
			return err
		},
		"collection": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateCollection(ctx, c, CollectionUpdateInput{CollectionID: "1", QueueShardCount: int64Ptr(2)})
			return err
		},
		"namespace": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNamespace(ctx, c, NamespaceUpdateInput{NamespaceID: "1", State: "ready"})
			return err
		},
		"dead queue clear": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ClearDeadQueue(ctx, c, DeadQueueClearInput{})
			return err
		},
		"dead queue replay": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ReplayDeadQueue(ctx, c, DeadQueueReplayInput{SourceQueue: "retry_queue", TargetQueue: "code"})
			return err
		},
	}
}
