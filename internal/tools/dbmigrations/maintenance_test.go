// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// maintenance_test.go covers the pending migration list and the database
// dictionary reads: the route and query each sends, what it publishes, the
// refusals before any request, the hints GitLab's refusals carry, and the
// context each request carries.
package dbmigrations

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

// sent is what one request carried.
type sent struct {
	method, path, query, body string
}

// recordingClient answers every request with status and body and stores what
// the request carried.
func recordingClient(t *testing.T, status int, body string, got *atomic.Value) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		got.Store(sent{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(payload)})
		testutil.RespondJSON(w, status, body)
	}))
}

// refusingClient fails any request it gets, for the refusals that must send
// nothing.
func refusingClient(t *testing.T) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
}

// TestListPending_SendsTheDatabaseAndPublishesTheList holds the pending list
// to its route and query, and to the migrations it publishes.
func TestListPending_SendsTheDatabaseAndPublishesTheList(t *testing.T) {
	var got atomic.Value
	client := recordingClient(t, http.StatusOK, `{"pending_migrations":[{"version":20261201000000,"name":"AddThing","filename":"20261201000000_add_thing.rb","status":"pending"}],"database":"ci","total_pending":1}`, &got)
	out, err := ListPending(t.Context(), client, PendingInput{Database: "ci"})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(sent); req.method != http.MethodGet || req.path != "/api/v4/admin/migrations/pending" || req.query != "database=ci" {
		t.Errorf("request = %+v", req)
	}
	if out.Database != "ci" || out.TotalPending != 1 || len(out.PendingMigrations) != 1 || out.PendingMigrations[0].Version != 20261201000000 {
		t.Errorf("output = %+v", out)
	}
}

// TestListPending_NoneIsAnEmptyList holds a current schema to an empty list
// rather than a null one.
func TestListPending_NoneIsAnEmptyList(t *testing.T) {
	var got atomic.Value
	out, err := ListPending(t.Context(), recordingClient(t, http.StatusOK, `{"pending_migrations":null,"database":"main","total_pending":0}`, &got), PendingInput{})
	if err != nil || out.PendingMigrations == nil || len(out.PendingMigrations) != 0 {
		t.Errorf("output = %+v, error = %v", out, err)
	}
	if req := got.Load().(sent); req.query != "" {
		t.Errorf("query = %q, want none when no database is given", req.query)
	}
}

// TestDictionary_Reads_SendTheirRoute holds the dictionary list and read to
// their routes and to what they publish.
func TestDictionary_Reads_SendTheirRoute(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		var got atomic.Value
		out, err := ListDictionaryTables(t.Context(), recordingClient(t, http.StatusOK, `[{"table_name":"projects","feature_categories":["groups_and_projects"],"table_size":"large"}]`, &got),
			DictionaryListInput{DatabaseName: "main", TableSize: "large"})
		if err != nil {
			t.Fatalf("error: %v", err)
		}
		if req := got.Load().(sent); req.path != "/api/v4/databases/main/dictionary/tables" || req.query != "table_size=large" {
			t.Errorf("request = %+v", req)
		}
		if len(out.Tables) != 1 || out.Tables[0].TableName != "projects" || out.Tables[0].TableSize != "large" {
			t.Errorf("output = %+v", out)
		}
	})
	t.Run("list of none", func(t *testing.T) {
		var got atomic.Value
		out, err := ListDictionaryTables(t.Context(), recordingClient(t, http.StatusOK, "null", &got), DictionaryListInput{DatabaseName: "main"})
		if err != nil || out.Tables == nil || len(out.Tables) != 0 {
			t.Errorf("output = %#v, error = %v, want an empty list", out, err)
		}
	})
	t.Run("get", func(t *testing.T) {
		var got atomic.Value
		out, err := GetDictionaryTable(t.Context(), recordingClient(t, http.StatusOK, `{"table_name":"projects","feature_categories":null,"table_size":"large"}`, &got),
			DictionaryGetInput{DatabaseName: "main", TableName: "projects"})
		if err != nil {
			t.Fatalf("error: %v", err)
		}
		if req := got.Load().(sent); req.path != "/api/v4/admin/databases/main/dictionary/tables/projects" {
			t.Errorf("request = %+v", req)
		}
		if out.TableName != "projects" || out.FeatureCategories == nil {
			t.Errorf("output = %+v, want the table with an empty category list", out)
		}
	})
	t.Run("get with its categories", func(t *testing.T) {
		var got atomic.Value
		out, err := GetDictionaryTable(t.Context(), recordingClient(t, http.StatusOK, `{"table_name":"projects","feature_categories":["groups_and_projects"]}`, &got),
			DictionaryGetInput{DatabaseName: "main", TableName: "projects"})
		if err != nil || len(out.FeatureCategories) != 1 || out.FeatureCategories[0] != "groups_and_projects" {
			t.Errorf("output = %+v, error = %v, want the category GitLab sent", out, err)
		}
	})
}

// TestMaintenance_Refusals_CarryTheirHints holds a refusal of the caller's
// permission, the 400 GitLab answers an unknown database with, the 404 of a
// table and any other status to the hint or message they carry, and holds
// the hints away from the refusals they do not explain: a blocked account's
// 403 and a list's 404, which no unknown database produces.
func TestMaintenance_Refusals_CarryTheirHints(t *testing.T) {
	pending := func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := ListPending(ctx, c, PendingInput{Database: "nope"})
		return err
	}
	tests := []struct {
		name    string
		status  int
		body    string
		call    func(context.Context, *gitlabclient.Client) error
		want    string
		notWant string
	}{
		{name: "not admin", status: http.StatusForbidden, want: "administrator", call: pending},
		{name: "not admin through a 401", status: http.StatusUnauthorized, want: "administrator", call: pending},
		{name: "blocked account", status: http.StatusForbidden, body: `{"message":"403 Forbidden - Your account has been blocked."}`, want: "blocked", notWant: "administrator", call: pending},
		{name: "unknown database", status: http.StatusBadRequest, body: `{"error":"database does not have a valid value"}`, want: "main, or ci", call: pending},
		{name: "unknown dictionary database", status: http.StatusBadRequest, body: `{"error":"database_name does not have a valid value"}`, want: "table_size", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListDictionaryTables(ctx, c, DictionaryListInput{DatabaseName: "nope"})
			return err
		}},
		{name: "list not found", status: http.StatusNotFound, want: "404", notWant: "main, or ci", call: pending},
		{name: "unknown table", status: http.StatusNotFound, want: "admin.db_dictionary_table_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetDictionaryTable(ctx, c, DictionaryGetInput{DatabaseName: "main", TableName: "nope"})
			return err
		}},
		{name: "server error", status: http.StatusInternalServerError, want: "refused by test", call: pending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := tt.body
			if body == "" {
				body = `{"message":"refused by test"}`
			}
			var got atomic.Value
			err := tt.call(t.Context(), recordingClient(t, tt.status, body, &got))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
			if tt.notWant != "" && err != nil && strings.Contains(err.Error(), tt.notWant) {
				t.Errorf("error = %v, want none naming %q", err, tt.notWant)
			}
		})
	}
}

// TestMaintenance_Refusals_SendNothing holds each missing name to a refusal
// before any request.
func TestMaintenance_Refusals_SendNothing(t *testing.T) {
	client := refusingClient(t)
	tests := []struct {
		name, want string
		call       func(context.Context) error
	}{
		{name: "list without database", want: "database_name", call: func(ctx context.Context) error {
			_, err := ListDictionaryTables(ctx, client, DictionaryListInput{})
			return err
		}},
		{name: "get without database", want: "database_name", call: func(ctx context.Context) error {
			_, err := GetDictionaryTable(ctx, client, DictionaryGetInput{TableName: "projects"})
			return err
		}},
		{name: "get without table", want: "table_name", call: func(ctx context.Context) error {
			_, err := GetDictionaryTable(ctx, client, DictionaryGetInput{DatabaseName: "main", TableName: " "})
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

// maintenanceAction is one action called with everything it requires, the
// operation its errors are under and the one request it sends.
type maintenanceAction struct {
	name, op, method, path string
	call                   func(context.Context, *gitlabclient.Client) error
}

// bind binds an action to its input and drops its output.
func bind[I, O any](action func(context.Context, *gitlabclient.Client, I) (O, error), input I) func(context.Context, *gitlabclient.Client) error {
	return func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := action(ctx, client, input)
		return err
	}
}

// checkRequests holds each action to three things: a request that could not
// be built ends it in that failure under its own operation, having asked for
// that one request; a context that has already ended stops it before it
// builds one, with the context's own error and no operation around it; and
// the request it sends carries the caller's context.
func checkRequests(t *testing.T, actions []maintenanceAction) {
	t.Helper()
	for _, tt := range actions {
		t.Run(tt.name+", request not built", func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want one under %s", err, tt.op)
			}
		})
		t.Run(tt.name+", context ended", func(t *testing.T) {
			if err := tt.call(testutil.CancelledCtx(t), refusingClient(t)); err == nil || err.Error() != context.Canceled.Error() {
				t.Errorf("error = %v, want %v and nothing around it", err, context.Canceled)
			}
		})
		t.Run(tt.name+", context carried", func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestMaintenance_Requests_BuiltSentAndEnded holds the three reads to what a
// request that cannot be built and an ended context do to them, and to
// handing their context to the request they send.
func TestMaintenance_Requests_BuiltSentAndEnded(t *testing.T) {
	checkRequests(t, []maintenanceAction{
		{name: "pending", op: opPendingMigrations, method: http.MethodGet, path: "/api/v4/admin/migrations/pending", call: bind(ListPending, PendingInput{})},
		{name: "dictionary list", op: opDictionaryTableList, method: http.MethodGet, path: "/api/v4/databases/main/dictionary/tables", call: bind(ListDictionaryTables, DictionaryListInput{DatabaseName: "main"})},
		{name: "dictionary get", op: opDictionaryTableGet, method: http.MethodGet, path: "/api/v4/admin/databases/main/dictionary/tables/projects", call: bind(GetDictionaryTable, DictionaryGetInput{DatabaseName: "main", TableName: "projects"})},
	})
}
