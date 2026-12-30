// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// batched_test.go covers the batched background migration and operation
// actions: the route, method, query and body each sends, the entity they
// publish, the refusals before any request, the hints of GitLab's 404 and
// 422, and the context each request carries.
package dbmigrations

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// The entities the routes answer with: a migration and an operation.
const (
	migrationBody = `{"id":12,"job_class_name":"CopyColumnUsingBackgroundMigrationJob","table_name":"events","column_name":"id","status":"active","progress":50.5,"created_at":"2026-12-04T10:00:08.911Z","estimated_time_remaining":"1 day"}`
	operationBody = `{"id":"cell_local:1:1","partition":1,"job_class_name":"UsersDeleteUnconfirmedSecondaryEmails","table_name":"emails","column_name":"id","status":"finished","created_at":"2026-12-04T10:00:08.911Z","started_at":null,"finished_at":"2026-12-04T10:00:12.567Z","on_hold_until":null}`
)

// TestBatchedMigration_Actions_SendTheirRequest holds each migration action
// to its method, route and parameters, and to the migration it publishes.
func TestBatchedMigration_Actions_SendTheirRequest(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) (BatchedMigration, error)
		want sent
	}{
		{name: "get", call: func(ctx context.Context, c *gitlabclient.Client) (BatchedMigration, error) {
			return GetBatchedMigration(ctx, c, BatchedMigrationInput{ID: 12, Database: "ci"})
		}, want: sent{method: http.MethodGet, path: "/api/v4/admin/batched_background_migrations/12", query: "database=ci"}},
		{name: "pause", call: func(ctx context.Context, c *gitlabclient.Client) (BatchedMigration, error) {
			return PauseBatchedMigration(ctx, c, BatchedMigrationInput{ID: 12})
		}, want: sent{method: http.MethodPut, path: "/api/v4/admin/batched_background_migrations/12/pause", body: "{}"}},
		{name: "pause on a database", call: func(ctx context.Context, c *gitlabclient.Client) (BatchedMigration, error) {
			return PauseBatchedMigration(ctx, c, BatchedMigrationInput{ID: 12, Database: "ci"})
		}, want: sent{method: http.MethodPut, path: "/api/v4/admin/batched_background_migrations/12/pause", body: `{"id":12,"database":"ci"}`}},
		{name: "resume", call: func(ctx context.Context, c *gitlabclient.Client) (BatchedMigration, error) {
			return ResumeBatchedMigration(ctx, c, BatchedMigrationInput{ID: 12, Database: "main"})
		}, want: sent{method: http.MethodPut, path: "/api/v4/admin/batched_background_migrations/12/resume", body: `{"id":12,"database":"main"}`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			out, err := tt.call(t.Context(), recordingClient(t, http.StatusOK, migrationBody, &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			req := got.Load().(sent)
			if req.method != tt.want.method || req.path != tt.want.path || req.query != tt.want.query {
				t.Errorf("request = %+v, want %+v", req, tt.want)
			}
			if tt.want.body == "{}" && strings.Contains(req.body, "database") {
				t.Errorf("body = %s, want no database when none is given", req.body)
			}
			if tt.want.body != "{}" && tt.want.body != "" && req.body != tt.want.body {
				t.Errorf("body = %s, want %s", req.body, tt.want.body)
			}
			if out.ID != 12 || out.Status != "active" || out.Progress == nil || *out.Progress != 50.5 || out.EstimatedTimeRemaining != "1 day" {
				t.Errorf("output = %+v", out)
			}
		})
	}
}

// TestBatchedOperation_Actions_SendTheirRequest holds each operation action
// to its method and route, the numeric ID in the path and GitLab's external
// ID in the output.
func TestBatchedOperation_Actions_SendTheirRequest(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) (BatchedOperation, error)
		want sent
	}{
		{name: "get", call: func(ctx context.Context, c *gitlabclient.Client) (BatchedOperation, error) {
			return GetBatchedOperation(ctx, c, BatchedOperationInput{ID: 1})
		}, want: sent{method: http.MethodGet, path: "/api/v4/admin/batched_background_operations/1"}},
		{name: "stop", call: func(ctx context.Context, c *gitlabclient.Client) (BatchedOperation, error) {
			return StopBatchedOperation(ctx, c, BatchedOperationInput{ID: 1})
		}, want: sent{method: http.MethodPut, path: "/api/v4/admin/batched_background_operations/1/stop"}},
		{name: "restart", call: func(ctx context.Context, c *gitlabclient.Client) (BatchedOperation, error) {
			return RestartBatchedOperation(ctx, c, BatchedOperationInput{ID: 1})
		}, want: sent{method: http.MethodPut, path: "/api/v4/admin/batched_background_operations/1/restart"}},
		{name: "get on a database", call: func(ctx context.Context, c *gitlabclient.Client) (BatchedOperation, error) {
			return GetBatchedOperation(ctx, c, BatchedOperationInput{ID: 1, Database: "ci"})
		}, want: sent{method: http.MethodGet, path: "/api/v4/admin/batched_background_operations/1", query: "database=ci"}},
		{name: "stop on a database", call: func(ctx context.Context, c *gitlabclient.Client) (BatchedOperation, error) {
			return StopBatchedOperation(ctx, c, BatchedOperationInput{ID: 1, Database: "ci"})
		}, want: sent{method: http.MethodPut, path: "/api/v4/admin/batched_background_operations/1/stop", body: `{"id":1,"database":"ci"}`}},
		{name: "restart on a database", call: func(ctx context.Context, c *gitlabclient.Client) (BatchedOperation, error) {
			return RestartBatchedOperation(ctx, c, BatchedOperationInput{ID: 1, Database: "ci"})
		}, want: sent{method: http.MethodPut, path: "/api/v4/admin/batched_background_operations/1/restart", body: `{"id":1,"database":"ci"}`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			out, err := tt.call(t.Context(), recordingClient(t, http.StatusOK, operationBody, &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			req := got.Load().(sent)
			if req.method != tt.want.method || req.path != tt.want.path || req.query != tt.want.query {
				t.Errorf("request = %+v, want %+v", req, tt.want)
			}
			if tt.want.body != "" && req.body != tt.want.body {
				t.Errorf("body = %s, want %s", req.body, tt.want.body)
			}
			if out.ID != "cell_local:1:1" || out.Partition != 1 || out.Status != "finished" || out.StartedAt != "" || out.FinishedAt == "" {
				t.Errorf("output = %+v", out)
			}
		})
	}
}

// TestBatched_Lists_SendTheFilters holds both lists to the filters they send
// and to the list they publish, empty rather than null.
func TestBatched_Lists_SendTheFilters(t *testing.T) {
	filters := BatchedListInput{Database: "main", JobClassName: "Copy"}
	t.Run("migrations", func(t *testing.T) {
		var got atomic.Value
		out, err := ListBatchedMigrations(t.Context(), recordingClient(t, http.StatusOK, "["+migrationBody+"]", &got), filters)
		if err != nil || len(out.Migrations) != 1 {
			t.Fatalf("output = %+v, error = %v", out, err)
		}
		if req := got.Load().(sent); req.path != "/api/v4/admin/batched_background_migrations" || req.query != "database=main&job_class_name=Copy" {
			t.Errorf("request = %+v", req)
		}
	})
	t.Run("operations", func(t *testing.T) {
		var got atomic.Value
		out, err := ListBatchedOperations(t.Context(), recordingClient(t, http.StatusOK, "[]", &got), filters)
		if err != nil || out.Operations == nil || len(out.Operations) != 0 {
			t.Fatalf("output = %+v, error = %v, want an empty list", out, err)
		}
		if req := got.Load().(sent); req.path != "/api/v4/admin/batched_background_operations" || req.query != "database=main&job_class_name=Copy" {
			t.Errorf("request = %+v", req)
		}
	})
	t.Run("migrations empty", func(t *testing.T) {
		var got atomic.Value
		out, err := ListBatchedMigrations(t.Context(), recordingClient(t, http.StatusOK, "[]", &got), BatchedListInput{})
		if err != nil || out.Migrations == nil {
			t.Fatalf("output = %+v, error = %v, want an empty list", out, err)
		}
	})
	t.Run("migrations null", func(t *testing.T) {
		var got atomic.Value
		out, err := ListBatchedMigrations(t.Context(), recordingClient(t, http.StatusOK, "null", &got), BatchedListInput{})
		if err != nil || out.Migrations == nil || len(out.Migrations) != 0 {
			t.Fatalf("output = %#v, error = %v, want an empty list", out, err)
		}
	})
	t.Run("operations null", func(t *testing.T) {
		var got atomic.Value
		out, err := ListBatchedOperations(t.Context(), recordingClient(t, http.StatusOK, "null", &got), BatchedListInput{})
		if err != nil || out.Operations == nil || len(out.Operations) != 0 {
			t.Fatalf("output = %#v, error = %v, want an empty list", out, err)
		}
	})
}

// TestBatched_Refusals_CarryTheirHints holds the 400 GitLab answers an
// unknown database with, and the 404 and the 422 of each family, to the way
// out they name.
func TestBatched_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name   string
		status int
		call   func(context.Context, *gitlabclient.Client) error
		want   string
	}{
		{name: "migration list on an unknown database", status: http.StatusBadRequest, want: "main, or ci", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListBatchedMigrations(ctx, c, BatchedListInput{Database: "nope"})
			return err
		}},
		{name: "operation list on an unknown database", status: http.StatusBadRequest, want: "main, or ci", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListBatchedOperations(ctx, c, BatchedListInput{Database: "nope"})
			return err
		}},
		{name: "migration on an unknown database", status: http.StatusBadRequest, want: "main, or ci", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ResumeBatchedMigration(ctx, c, BatchedMigrationInput{ID: 9, Database: "nope"})
			return err
		}},
		{name: "migration not found", status: http.StatusNotFound, want: "admin.batched_background_migration_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetBatchedMigration(ctx, c, BatchedMigrationInput{ID: 9})
			return err
		}},
		{name: "migration not active", status: http.StatusUnprocessableEntity, want: "pauses only an active migration", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := PauseBatchedMigration(ctx, c, BatchedMigrationInput{ID: 9})
			return err
		}},
		{name: "operation not found", status: http.StatusNotFound, want: "trailing number", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetBatchedOperation(ctx, c, BatchedOperationInput{ID: 9})
			return err
		}},
		{name: "operation finished", status: http.StatusUnprocessableEntity, want: "stops only a queued", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := StopBatchedOperation(ctx, c, BatchedOperationInput{ID: 1})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			if err := tt.call(t.Context(), recordingClient(t, tt.status, `{"message":"refused"}`, &got)); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestBatched_Refusals_SendNothing holds a missing ID to a refusal before any
// request.
func TestBatched_Refusals_SendNothing(t *testing.T) {
	client := refusingClient(t)
	if _, err := ResumeBatchedMigration(t.Context(), client, BatchedMigrationInput{}); err == nil || !strings.Contains(err.Error(), "id") {
		t.Errorf("migration without id: %v", err)
	}
	if _, err := RestartBatchedOperation(t.Context(), client, BatchedOperationInput{}); err == nil || !strings.Contains(err.Error(), "id") {
		t.Errorf("operation without id: %v", err)
	}
}

// TestBatched_Requests_BuiltSentAndEnded holds the eight batched actions to
// what a request that cannot be built and an ended context do to them, and to
// handing their context to the request they send.
func TestBatched_Requests_BuiltSentAndEnded(t *testing.T) {
	const (
		migrations = "/api/v4/admin/batched_background_migrations"
		operations = "/api/v4/admin/batched_background_operations"
	)
	migration, operation := BatchedMigrationInput{ID: 1}, BatchedOperationInput{ID: 1}
	checkRequests(t, []maintenanceAction{
		{name: "migration list", op: opMigrationList, method: http.MethodGet, path: migrations, call: bind(ListBatchedMigrations, BatchedListInput{})},
		{name: "migration get", op: opMigrationGet, method: http.MethodGet, path: migrations + "/1", call: bind(GetBatchedMigration, migration)},
		{name: "migration pause", op: opMigrationPause, method: http.MethodPut, path: migrations + "/1/pause", call: bind(PauseBatchedMigration, migration)},
		{name: "migration resume", op: opMigrationResume, method: http.MethodPut, path: migrations + "/1/resume", call: bind(ResumeBatchedMigration, migration)},
		{name: "operation list", op: opOperationList, method: http.MethodGet, path: operations, call: bind(ListBatchedOperations, BatchedListInput{})},
		{name: "operation get", op: opOperationGet, method: http.MethodGet, path: operations + "/1", call: bind(GetBatchedOperation, operation)},
		{name: "operation stop", op: opOperationStop, method: http.MethodPut, path: operations + "/1/stop", call: bind(StopBatchedOperation, operation)},
		{name: "operation restart", op: opOperationRestart, method: http.MethodPut, path: operations + "/1/restart", call: bind(RestartBatchedOperation, operation)},
	})
}
