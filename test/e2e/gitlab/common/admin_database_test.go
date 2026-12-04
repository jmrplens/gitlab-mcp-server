// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// admin_database_test.go covers the database and background maintenance
// actions issue 1948 reached that any instance serves, once per surface: the
// pending migrations, the batched background migrations and operations, the
// database dictionary, the deletion of a Sidekiq queue's jobs and the
// concurrency limit override of a worker.
//
// A fresh instance holds one finished batched background operation and no
// batched background migration, so the operation is read and its stop and
// restart are held to the 422 GitLab answers a finished one, and the
// migrations are only listed; the read, pause and resume of one are exempted
// in cmd/audit_e2e_coverage. The concurrency override is instance-wide, so
// that scenario holds the instance lock, runs alone and clears the override
// it set.

package common

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dbmigrations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/sidekiq"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The database, table and worker class the scenarios read: every instance
// has the main database and its projects table, and AuthorizedProjectsWorker
// is the class GitLab's own API documentation uses for the concurrency limit.
const (
	mainDatabase        = "main"
	dictionaryTable     = "projects"
	concurrencyWorker   = "AuthorizedProjectsWorker"
	batchedOperationEnd = "finished"
)

// TestAdminDatabase_MigrationsAndDictionary reads the pending migrations, the
// batched background migrations and the database dictionary on every
// surface.
func TestAdminDatabase_MigrationsAndDictionary(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		pending := harness.Do[dbmigrations.PendingOutput](s, actionAdminPendingMigrations, map[string]any{"database": mainDatabase})
		if pending.Database != mainDatabase || pending.TotalPending != len(pending.PendingMigrations) {
			e.T.Errorf("%s answered %+v, want the main database with a count that matches its list", actionAdminPendingMigrations, pending)
		}

		migrations := harness.Do[dbmigrations.BatchedMigrationListOutput](s, actionAdminBBMList, map[string]any{"database": mainDatabase})
		e.T.Logf("%s answered %d batched background migration(s)", actionAdminBBMList, len(migrations.Migrations))

		tables := harness.Do[dbmigrations.DictionaryListOutput](s, actionAdminDictionaryTableList, map[string]any{"database_name": mainDatabase, "table_size": "large"})
		if !slices.ContainsFunc(tables.Tables, func(table dbmigrations.DictionaryTable) bool { return table.TableName == dictionaryTable }) {
			e.T.Errorf("%s answered %d large table(s) without %s", actionAdminDictionaryTableList, len(tables.Tables), dictionaryTable)
		}
		table := harness.Do[dbmigrations.DictionaryTable](s, actionAdminDictionaryTableGet, map[string]any{"database_name": mainDatabase, "table_name": dictionaryTable})
		if table.TableName != dictionaryTable || len(table.FeatureCategories) == 0 {
			e.T.Errorf("%s answered %+v, want the projects table with its feature categories", actionAdminDictionaryTableGet, table)
		}
	})
}

// TestAdminDatabase_BatchedOperations reads the batched background operations
// and, on every surface, the first by the trailing number of its ID, and
// holds the stop and restart of a finished one to GitLab's 422. An operation
// in any other state is only read, so the scenario never stops real work.
func TestAdminDatabase_BatchedOperations(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		listed := harness.Do[dbmigrations.BatchedOperationListOutput](s, actionAdminBBOList, map[string]any{"database": mainDatabase})
		if len(listed.Operations) == 0 {
			e.T.Logf("%s answered no operation; this instance has run none", actionAdminBBOList)
			return
		}
		first := listed.Operations[0]
		id, err := strconv.ParseInt(first.ID[strings.LastIndex(first.ID, ":")+1:], 10, 64)
		if err != nil {
			e.T.Fatalf("%s answered the ID %q, which does not end in a number", actionAdminBBOList, first.ID)
		}
		named := map[string]any{"id": id, "database": mainDatabase}
		got := harness.Do[dbmigrations.BatchedOperation](s, actionAdminBBOGet, named)
		if got.ID != first.ID || got.Status != first.Status {
			e.T.Errorf("%s answered %+v, want operation %s", actionAdminBBOGet, got, first.ID)
		}
		if first.Status != batchedOperationEnd {
			e.T.Logf("operation %s is %s, so its stop and restart are not sent", first.ID, first.Status)
			return
		}
		e.T.Logf("%s on a finished operation: %s", actionAdminBBOStop, firstLine(harness.Refused(s, actionAdminBBOStop, named, harness.FailureToolError)))
		e.T.Logf("%s on a finished operation: %s", actionAdminBBORestart, firstLine(harness.Refused(s, actionAdminBBORestart, named, harness.FailureToolError)))
	})
}

// TestAdminSidekiq_QueueDeleteAndConcurrencyOverride deletes the jobs of the
// default queue that a user who does not exist scheduled, which are none, and
// sets, reads and clears a short override of a worker's concurrency limit, on
// every surface.
func TestAdminSidekiq_QueueDeleteAndConcurrencyOverride(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal), harness.Serial())
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		deleted := harness.Do[sidekiq.QueueDeleteOutput](s, actionAdminSidekiqQueueDelete, map[string]any{"queue_name": "default", "user": e.Name("nobody")})
		if deleted.DeletedJobs != 0 || !deleted.Completed {
			e.T.Errorf("%s answered %+v, want no job deleted and the queue gone through", actionAdminSidekiqQueueDelete, deleted)
		}

		worker := map[string]any{"worker_class": concurrencyWorker}
		before := harness.Do[sidekiq.ConcurrencyLimitOutput](s, actionAdminConcurrencyGet, worker)
		if before.WorkerClass != concurrencyWorker {
			e.T.Fatalf("%s answered %+v, want %s", actionAdminConcurrencyGet, before, concurrencyWorker)
		}
		e.Defer("concurrency override cleared", func(context.Context) error {
			_, err := harness.Try[sidekiq.ConcurrencyLimitOutput](s, actionAdminConcurrencyDelete, worker)
			return err
		})
		set := harness.Do[sidekiq.ConcurrencyLimitOutput](s, actionAdminConcurrencySet, withParams(worker, map[string]any{"limit": 7, "ttl": 120}))
		if set.OverrideLimit == nil || *set.OverrideLimit != 7 {
			e.T.Errorf("%s answered %+v, want an override of 7", actionAdminConcurrencySet, set)
		}
		cleared := harness.Do[sidekiq.ConcurrencyLimitOutput](s, actionAdminConcurrencyDelete, worker)
		if cleared.OverrideLimit != nil {
			e.T.Errorf("%s answered %+v, want no override left", actionAdminConcurrencyDelete, cleared)
		}
	})
}
