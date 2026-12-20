// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// search_admin_test.go covers the seven advanced search and Knowledge Graph
// actions: the method, route and body each sends, what each publishes, the
// refusals before any request, the hints of GitLab's refusals and the
// context each request carries.
package searchadmin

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

// The entities GitLab answers.
const (
	migrationBody = `{"version":20230427555555,"name":"BackfillHiddenOnMergeRequests","started_at":"2026-05-14T12:30:50.355Z",` +
		`"completed_at":"2026-05-16T12:30:50.355Z","completed":true,"obsolete":false,"migration_state":{"task_id":"abc"}}`
	kgNamespaceBody = `{"id":1,"root_namespace_id":8,"created_at":"2026-12-04T10:07:52.502Z"}`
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
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// int64Ptr returns a pointer to v.
func int64Ptr(v int64) *int64 { return new(v) }

// TestLists_PublishWhatGitLabAnswered holds both lists to their route and
// to the records GitLab answered, and a null answer to an empty list.
func TestLists_PublishWhatGitLabAnswered(t *testing.T) {
	var got atomic.Value
	migrations, err := ListMigrations(t.Context(), recordingClient(t, http.StatusOK, "["+migrationBody+"]", &got), MigrationListInput{})
	if err != nil {
		t.Fatalf("migrations error: %v", err)
	}
	if req := got.Load().(request); req.method != http.MethodGet || req.path != "/api/v4/admin/search/migrations" {
		t.Errorf("migrations request = %+v", req)
	}
	if len(migrations.Migrations) != 1 || migrations.Migrations[0].Version != 20230427555555 || !migrations.Migrations[0].Completed ||
		migrations.Migrations[0].MigrationState["task_id"] != "abc" {
		t.Errorf("migrations = %+v", migrations)
	}

	namespaces, err := ListKGNamespaces(t.Context(), recordingClient(t, http.StatusOK, "["+kgNamespaceBody+"]", &got), KGNamespaceListInput{})
	if err != nil {
		t.Fatalf("namespaces error: %v", err)
	}
	if req := got.Load().(request); req.method != http.MethodGet || req.path != "/api/v4/admin/knowledge_graph/namespaces" {
		t.Errorf("namespaces request = %+v", req)
	}
	if len(namespaces.Namespaces) != 1 || namespaces.Namespaces[0].RootNamespaceID != 8 {
		t.Errorf("namespaces = %+v", namespaces)
	}

	emptyMigrations, err := ListMigrations(t.Context(), recordingClient(t, http.StatusOK, "null", &got), MigrationListInput{})
	if err != nil || emptyMigrations.Migrations == nil {
		t.Errorf("empty migrations = %+v, %v, want an empty list", emptyMigrations, err)
	}
	emptyNamespaces, err := ListKGNamespaces(t.Context(), recordingClient(t, http.StatusOK, "null", &got), KGNamespaceListInput{})
	if err != nil || emptyNamespaces.Namespaces == nil {
		t.Errorf("empty namespaces = %+v, %v, want an empty list", emptyNamespaces, err)
	}
}

// TestCalls_SendTheirRequest holds every other action to its method, route
// and body, and to what it publishes.
func TestCalls_SendTheirRequest(t *testing.T) {
	tests := []struct {
		name   string
		status int
		answer string
		call   func(context.Context, *gitlabclient.Client) error
		want   request
	}{
		{name: "migration by version", status: http.StatusOK, answer: migrationBody, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := GetMigration(ctx, c, MigrationGetInput{MigrationID: "20230427555555"})
			if err == nil && out.Name != "BackfillHiddenOnMergeRequests" {
				return errors.New("migration not published")
			}
			return err
		}, want: request{method: http.MethodGet, path: "/api/v4/admin/search/migrations/20230427555555"}},
		{name: "migration by name", status: http.StatusOK, answer: migrationBody, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetMigration(ctx, c, MigrationGetInput{MigrationID: "BackfillHiddenOnMergeRequests"})
			return err
		}, want: request{method: http.MethodGet, path: "/api/v4/admin/search/migrations/BackfillHiddenOnMergeRequests"}},
		{name: "rollout at zero", status: http.StatusOK, answer: `"50fca5851345500f61648550"`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := RolloutNamespaces(ctx, c, RolloutInput{Percentage: int64Ptr(0), Plan: "ultimate"})
			if err == nil && out.JobID != "50fca5851345500f61648550" {
				return errors.New("job ID not published")
			}
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/elasticsearch_indexed_namespaces/rollout", body: `{"percentage":0,"plan":"ultimate"}`}},
		{name: "rollback", status: http.StatusOK, answer: `"f5d6c0ca7f08612f0f961d40"`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := RollbackNamespaces(ctx, c, RolloutInput{Percentage: int64Ptr(100), Plan: "premium"})
			if err == nil && out.JobID != "f5d6c0ca7f08612f0f961d40" {
				return errors.New("job ID not published")
			}
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/elasticsearch_indexed_namespaces/rollback", body: `{"percentage":100,"plan":"premium"}`}},
		{name: "rollout GitLab 19.7 does nothing for", status: http.StatusOK, answer: `{}`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := RolloutNamespaces(ctx, c, RolloutInput{Percentage: int64Ptr(40), Plan: "gold"})
			if err == nil && out.JobID != "" {
				return errors.New("a job ID published for an answer that names none")
			}
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/elasticsearch_indexed_namespaces/rollout", body: `{"percentage":40,"plan":"gold"}`}},
		{name: "rollback GitLab 19.7 does nothing for", status: http.StatusOK, answer: `{}`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := RollbackNamespaces(ctx, c, RolloutInput{Percentage: int64Ptr(60), Plan: "silver"})
			if err == nil && out.JobID != "" {
				return errors.New("a job ID published for an answer that names none")
			}
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/elasticsearch_indexed_namespaces/rollback", body: `{"percentage":60,"plan":"silver"}`}},
		{name: "knowledge graph enable by path", status: http.StatusOK, answer: kgNamespaceBody, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := EnableKGNamespace(ctx, c, KGNamespaceInput{NamespaceID: "my-group"})
			if err == nil && out.RootNamespaceID != 8 {
				return errors.New("namespace not published")
			}
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/knowledge_graph/namespaces/my-group"}},
		{name: "knowledge graph disable", status: http.StatusNoContent, call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DisableKGNamespace(ctx, c, KGNamespaceInput{NamespaceID: "8"})
		}, want: request{method: http.MethodDelete, path: "/api/v4/admin/knowledge_graph/namespaces/8"}},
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
		{status: http.StatusBadRequest, body: `{"message":"400 Bad request - indexing is not enabled"}`, want: "Elasticsearch indexing is on"},
		{status: http.StatusNotFound, body: `{"message":"404 migration not found Not Found"}`, want: actionMigrationList},
		{status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, want: "Premium"},
		{status: http.StatusServiceUnavailable, body: `{"message":"503 Service Unavailable"}`, want: opMigrationGet},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			var got atomic.Value
			_, err := GetMigration(t.Context(), recordingClient(t, tt.status, tt.body, &got), MigrationGetInput{MigrationID: "1"})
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
		{name: "migration without its ID", want: paramMigrationID, call: func(ctx context.Context) error {
			_, err := GetMigration(ctx, client, MigrationGetInput{MigrationID: " "})
			return err
		}},
		{name: "migration with a dot segment", want: paramMigrationID, call: func(ctx context.Context) error {
			_, err := GetMigration(ctx, client, MigrationGetInput{MigrationID: ".."})
			return err
		}},
		{name: "rollout without a percentage", want: "percentage is required (0 to 100)", call: func(ctx context.Context) error {
			_, err := RolloutNamespaces(ctx, client, RolloutInput{Plan: "ultimate"})
			return err
		}},
		{name: "rollout above 100", want: paramPercentage, call: func(ctx context.Context) error {
			_, err := RolloutNamespaces(ctx, client, RolloutInput{Percentage: int64Ptr(101), Plan: "ultimate"})
			return err
		}},
		{name: "rollback below 0", want: paramPercentage, call: func(ctx context.Context) error {
			_, err := RollbackNamespaces(ctx, client, RolloutInput{Percentage: int64Ptr(-1), Plan: "ultimate"})
			return err
		}},
		{name: "rollback without a plan", want: paramPlan, call: func(ctx context.Context) error {
			_, err := RollbackNamespaces(ctx, client, RolloutInput{Percentage: int64Ptr(5)})
			return err
		}},
		{name: "enable without a namespace", want: paramNamespaceID, call: func(ctx context.Context) error {
			_, err := EnableKGNamespace(ctx, client, KGNamespaceInput{})
			return err
		}},
		{name: "disable with a dot segment", want: paramNamespaceID, call: func(ctx context.Context) error {
			return DisableKGNamespace(ctx, client, KGNamespaceInput{NamespaceID: "a/.."})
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
	if err := send(t.Context(), client, opMigrationList, "BAD METHOD", migrationsPath, nil, nil); err == nil || !strings.Contains(err.Error(), opMigrationList) {
		t.Errorf("error = %v, want the build refusal under %s", err, opMigrationList)
	}
	if got.Load() != nil {
		t.Errorf("a request was sent: %+v", got.Load())
	}
	refusing := recordingClient(t, http.StatusForbidden, `{"message":"403 Forbidden"}`, &got)
	if _, err := ListMigrations(t.Context(), refusing, MigrationListInput{}); err == nil {
		t.Error("migration list error = nil, want GitLab's refusal")
	}
	if _, err := ListKGNamespaces(t.Context(), refusing, KGNamespaceListInput{}); err == nil {
		t.Error("knowledge graph list error = nil, want GitLab's refusal")
	}
}

// everyAction calls each action with a valid input.
func everyAction() map[string]func(context.Context, *gitlabclient.Client) error {
	return map[string]func(context.Context, *gitlabclient.Client) error{
		"migrations": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListMigrations(ctx, c, MigrationListInput{})
			return err
		},
		"migration": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetMigration(ctx, c, MigrationGetInput{MigrationID: "1"})
			return err
		},
		"rollout": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := RolloutNamespaces(ctx, c, RolloutInput{Percentage: int64Ptr(0), Plan: "ultimate"})
			return err
		},
		"rollback": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := RollbackNamespaces(ctx, c, RolloutInput{Percentage: int64Ptr(100), Plan: "ultimate"})
			return err
		},
		"knowledge graph list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListKGNamespaces(ctx, c, KGNamespaceListInput{})
			return err
		},
		"knowledge graph enable": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := EnableKGNamespace(ctx, c, KGNamespaceInput{NamespaceID: "8"})
			return err
		},
		"knowledge graph disable": func(ctx context.Context, c *gitlabclient.Client) error {
			return DisableKGNamespace(ctx, c, KGNamespaceInput{NamespaceID: "8"})
		},
	}
}
