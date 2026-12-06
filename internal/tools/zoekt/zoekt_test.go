// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// zoekt_test.go covers the six Zoekt actions: the method, route and body
// each sends, what each publishes, the refusals before any request, the
// hints of GitLab's refusals and the context each request carries.
package zoekt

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

// indexedNamespaceBody is one API::Entities::Search::Zoekt::IndexedNamespace
// of a namespace assigned to node 2.
const indexedNamespaceBody = `{"id":7,"zoekt_shard_id":2,"zoekt_node_id":2,"namespace_id":42,"number_of_replicas_override":null}`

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

// TestLists_PublishWhatGitLabAnswered holds both lists to their route and
// to the records GitLab answered, and a null answer to an empty list.
func TestLists_PublishWhatGitLabAnswered(t *testing.T) {
	var got atomic.Value
	nodes, err := ListNodes(t.Context(), recordingClient(t, http.StatusOK,
		`[{"id":2,"index_base_url":"http://zoekt:6060/","search_base_url":"http://zoekt:6070/"}]`, &got), NodeListInput{})
	if err != nil {
		t.Fatalf("nodes error: %v", err)
	}
	if req := got.Load().(request); req.method != http.MethodGet || req.path != "/api/v4/admin/zoekt/shards" {
		t.Errorf("nodes request = %+v", req)
	}
	if len(nodes.Nodes) != 1 || nodes.Nodes[0].ID != 2 || nodes.Nodes[0].SearchBaseURL != "http://zoekt:6070/" {
		t.Errorf("nodes = %+v", nodes)
	}

	namespaces, err := ListNodeNamespaces(t.Context(), recordingClient(t, http.StatusOK, "["+indexedNamespaceBody+"]", &got), NodeNamespaceListInput{NodeID: 2})
	if err != nil {
		t.Fatalf("namespaces error: %v", err)
	}
	if req := got.Load().(request); req.method != http.MethodGet || req.path != "/api/v4/admin/zoekt/shards/2/indexed_namespaces" {
		t.Errorf("namespaces request = %+v", req)
	}
	if len(namespaces.Namespaces) != 1 || namespaces.Namespaces[0].NamespaceID != 42 || *namespaces.Namespaces[0].ZoektNodeID != 2 ||
		namespaces.Namespaces[0].NumberOfReplicasOverride != nil {
		t.Errorf("namespaces = %+v", namespaces)
	}

	emptyNodes, err := ListNodes(t.Context(), recordingClient(t, http.StatusOK, "null", &got), NodeListInput{})
	if err != nil || emptyNodes.Nodes == nil {
		t.Errorf("empty nodes = %+v, %v, want an empty list", emptyNodes, err)
	}
	emptyNamespaces, err := ListNodeNamespaces(t.Context(), recordingClient(t, http.StatusOK, "null", &got), NodeNamespaceListInput{NodeID: 2})
	if err != nil || emptyNamespaces.Namespaces == nil {
		t.Errorf("empty namespaces = %+v, %v, want an empty list", emptyNamespaces, err)
	}
}

// TestWrites_SendTheirRequest holds every write to its method, route and
// body.
func TestWrites_SendTheirRequest(t *testing.T) {
	search := true
	tests := []struct {
		name   string
		status int
		answer string
		call   func(context.Context, *gitlabclient.Client) error
		want   request
	}{
		{name: "add with search", status: http.StatusOK, answer: indexedNamespaceBody, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := AssignNodeNamespace(ctx, c, NodeNamespaceAssignInput{NodeID: int64Ptr(2), NamespaceID: 42, Search: &search})
			if err == nil && (out.ID != 7 || *out.ZoektShardID != 2) {
				return errors.New("indexed namespace not published")
			}
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/zoekt/shards/2/indexed_namespaces/42", body: `{"search":true}`}},
		{name: "add without search", status: http.StatusOK, answer: indexedNamespaceBody, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := AssignNodeNamespace(ctx, c, NodeNamespaceAssignInput{NodeID: int64Ptr(2), NamespaceID: 42})
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/zoekt/shards/2/indexed_namespaces/42", body: `{}`}},
		{
			name: "add with no node", status: http.StatusOK, answer: `{"id":7,"zoekt_shard_id":null,"zoekt_node_id":null,"namespace_id":42,"number_of_replicas_override":null}`,
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				out, err := AssignNodeNamespace(ctx, c, NodeNamespaceAssignInput{NodeID: int64Ptr(0), NamespaceID: 42})
				if err == nil && (out.ID != 7 || out.ZoektNodeID != nil || out.NamespaceID != 42) {
					return errors.New("enabled namespace with no node not published")
				}
				return err
			}, want: request{method: http.MethodPut, path: "/api/v4/admin/zoekt/shards/0/indexed_namespaces/42", body: `{}`},
		},
		{name: "remove", status: http.StatusOK, answer: `""`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			return RemoveNodeNamespace(ctx, c, NodeNamespaceRemoveInput{NodeID: int64Ptr(2), NamespaceID: 42})
		}, want: request{method: http.MethodDelete, path: "/api/v4/admin/zoekt/shards/2/indexed_namespaces/42"}},
		{name: "remove from every node", status: http.StatusNoContent, answer: "", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return RemoveNodeNamespace(ctx, c, NodeNamespaceRemoveInput{NodeID: int64Ptr(0), NamespaceID: 42})
		}, want: request{method: http.MethodDelete, path: "/api/v4/admin/zoekt/shards/0/indexed_namespaces/42"}},
		{
			name: "override set", status: http.StatusOK, answer: `{"id":7,"zoekt_shard_id":null,"zoekt_node_id":null,"namespace_id":42,"number_of_replicas_override":3}`,
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				out, err := UpdateNamespace(ctx, c, NamespaceUpdateInput{NamespaceID: "my-group", NumberOfReplicasOverride: int64Ptr(3)})
				if err == nil && (out.NumberOfReplicasOverride == nil || *out.NumberOfReplicasOverride != 3 || out.ZoektNodeID != nil) {
					return errors.New("override not published")
				}
				return err
			}, want: request{method: http.MethodPatch, path: "/api/v4/admin/zoekt/namespaces/my-group", body: `{"number_of_replicas_override":3}`},
		},
		{name: "override removed by path", status: http.StatusOK, answer: indexedNamespaceBody, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNamespace(ctx, c, NamespaceUpdateInput{NamespaceID: "my-group/sub"})
			return err
		}, want: request{method: http.MethodPatch, path: "/api/v4/admin/zoekt/namespaces/my-group%2Fsub", body: `{"number_of_replicas_override":null}`}},
		{name: "project index", status: http.StatusOK, answer: `{"job_id":"7d682d892c4732cb0711eb00"}`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := IndexProject(ctx, c, ProjectIndexInput{ProjectID: 4})
			if err == nil && out.JobID != "7d682d892c4732cb0711eb00" {
				return errors.New("job ID not published")
			}
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/zoekt/projects/4/index"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			if err := tt.call(t.Context(), recordingClient(t, tt.status, tt.answer, &got)); err != nil {
				t.Fatalf("error: %v", err)
			}
			if req := got.Load().(request); req != tt.want {
				t.Errorf("request = %+v, want %+v", req, tt.want)
			}
		})
	}
}

// TestRefusals_CarryTheirHints holds GitLab's 400, 404, 403 and any other
// refusal to the way out each names.
func TestRefusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		status int
		body   string
		want   string
	}{
		{status: http.StatusBadRequest, body: `{"error":"application setting zoekt_indexing_enabled is not enabled"}`, want: "Exact code search"},
		{status: http.StatusNotFound, body: `{"message":"404 Zoekt::EnabledNamespace Not Found"}`, want: actionNodeList},
		{status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, want: "administrator"},
		{status: http.StatusInternalServerError, body: `{"message":"500 Internal Server Error"}`, want: opProjectIndex},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			var got atomic.Value
			_, err := IndexProject(t.Context(), recordingClient(t, tt.status, tt.body, &got), ProjectIndexInput{ProjectID: 4})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestRefusals_SendNothing holds every missing or invalid parameter to a
// refusal before any request.
func TestRefusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	tests := []struct {
		name, want string
		call       func(context.Context) error
	}{
		{name: "namespaces without a node", want: paramNodeID, call: func(ctx context.Context) error {
			_, err := ListNodeNamespaces(ctx, client, NodeNamespaceListInput{})
			return err
		}},
		{name: "add with a negative node", want: paramNodeID, call: func(ctx context.Context) error {
			_, err := AssignNodeNamespace(ctx, client, NodeNamespaceAssignInput{NodeID: int64Ptr(-1), NamespaceID: 42})
			return err
		}},
		{name: "remove with a negative node", want: paramNodeID, call: func(ctx context.Context) error {
			return RemoveNodeNamespace(ctx, client, NodeNamespaceRemoveInput{NodeID: int64Ptr(-2), NamespaceID: 42})
		}},
		{name: "add without a node", want: paramNodeID, call: func(ctx context.Context) error {
			_, err := AssignNodeNamespace(ctx, client, NodeNamespaceAssignInput{NamespaceID: 42})
			return err
		}},
		{name: "remove without a node", want: paramNodeID, call: func(ctx context.Context) error {
			return RemoveNodeNamespace(ctx, client, NodeNamespaceRemoveInput{NamespaceID: 42})
		}},
		{name: "add without a namespace", want: paramNamespaceID, call: func(ctx context.Context) error {
			_, err := AssignNodeNamespace(ctx, client, NodeNamespaceAssignInput{NodeID: int64Ptr(2)})
			return err
		}},
		{name: "remove without a namespace", want: paramNamespaceID, call: func(ctx context.Context) error {
			return RemoveNodeNamespace(ctx, client, NodeNamespaceRemoveInput{NodeID: int64Ptr(2), NamespaceID: -1})
		}},
		{name: "override without a namespace", want: paramNamespaceID, call: func(ctx context.Context) error {
			_, err := UpdateNamespace(ctx, client, NamespaceUpdateInput{NamespaceID: " "})
			return err
		}},
		{name: "override with a dot segment", want: paramNamespaceID, call: func(ctx context.Context) error {
			_, err := UpdateNamespace(ctx, client, NamespaceUpdateInput{NamespaceID: "a/../b"})
			return err
		}},
		{name: "override of zero", want: paramReplicas, call: func(ctx context.Context) error {
			_, err := UpdateNamespace(ctx, client, NamespaceUpdateInput{NamespaceID: "42", NumberOfReplicasOverride: int64Ptr(0)})
			return err
		}},
		{name: "index without a project", want: paramProjectID, call: func(ctx context.Context) error {
			_, err := IndexProject(ctx, client, ProjectIndexInput{})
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
// NewRequest returns, here for a method net/http refuses, and both lists to
// GitLab's refusal, each before anything is decoded.
func TestSend_RefusesARequestItCannotBuild(t *testing.T) {
	var got atomic.Value
	client := recordingClient(t, http.StatusOK, `{}`, &got)
	if err := send(t.Context(), client, opNodeList, "BAD METHOD", nodesPath, nil, nil); err == nil || !strings.Contains(err.Error(), opNodeList) {
		t.Errorf("error = %v, want the build refusal under %s", err, opNodeList)
	}
	if got.Load() != nil {
		t.Errorf("a request was sent: %+v", got.Load())
	}
	refusing := recordingClient(t, http.StatusForbidden, `{"message":"403 Forbidden"}`, &got)
	if _, err := ListNodes(t.Context(), refusing, NodeListInput{}); err == nil {
		t.Error("node list error = nil, want GitLab's refusal")
	}
	if _, err := ListNodeNamespaces(t.Context(), refusing, NodeNamespaceListInput{NodeID: 2}); err == nil {
		t.Error("namespace list error = nil, want GitLab's refusal")
	}
}

// everyAction calls each action with a valid input.
func everyAction() map[string]func(context.Context, *gitlabclient.Client) error {
	return map[string]func(context.Context, *gitlabclient.Client) error{
		"nodes": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListNodes(ctx, c, NodeListInput{})
			return err
		},
		"node namespaces": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListNodeNamespaces(ctx, c, NodeNamespaceListInput{NodeID: 2})
			return err
		},
		"add": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := AssignNodeNamespace(ctx, c, NodeNamespaceAssignInput{NodeID: int64Ptr(2), NamespaceID: 42})
			return err
		},
		"remove": func(ctx context.Context, c *gitlabclient.Client) error {
			return RemoveNodeNamespace(ctx, c, NodeNamespaceRemoveInput{NodeID: int64Ptr(2), NamespaceID: 42})
		},
		"override": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNamespace(ctx, c, NamespaceUpdateInput{NamespaceID: "42"})
			return err
		},
		"index": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := IndexProject(ctx, c, ProjectIndexInput{ProjectID: 4})
			return err
		},
	}
}
