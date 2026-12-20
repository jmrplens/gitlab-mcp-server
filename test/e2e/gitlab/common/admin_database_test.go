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
// migration the Docker orchestrator seeds finished is read and its pause and
// resume held to the 422 GitLab answers a finished one in turn. Each 422 names
// the state its route needs, which no other refusal does, so it proves the
// request reached that route; neither changes anything, so every surface
// shares the one seeded row. The concurrency override is instance-wide, so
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
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The database, tables and worker class the scenarios read: every instance
// has the main database with its projects and namespaces tables, the second of
// which GitLab classifies as large, as it did the first until 19.7 moved it to
// over_limit, and AuthorizedProjectsWorker is the class GitLab's own API
// documentation uses for the concurrency limit.
const (
	mainDatabase        = "main"
	dictionaryTable     = "projects"
	largeTable          = "namespaces"
	concurrencyWorker   = "AuthorizedProjectsWorker"
	batchedOperationEnd = "finished"
)

// The words of the 422 GitLab answers each state-changing route of a batched
// background migration or operation in a state that refuses it
// (lib/api/admin/batched_background_migrations.rb and
// batched_background_operations.rb at v19.6.1-ee). No other refusal of these
// routes carries them, a 400 for a malformed parameter included.
const (
	refusalPauseOnlyActive    = "You can pause only `active`"
	refusalResumeOnlyPaused   = "You can resume only `paused`"
	refusalStopOnlyRunning    = "You can stop only"
	refusalRestartOnlyStopped = "You can restart only"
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
		if !slices.ContainsFunc(tables.Tables, func(table dbmigrations.DictionaryTable) bool { return table.TableName == largeTable }) {
			e.T.Errorf("%s answered %d large table(s) without %s", actionAdminDictionaryTableList, len(tables.Tables), largeTable)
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
// The two reads are held to the same ID only: an operation still running can
// finish or pause between them, so the state that decides is the one the
// detail read answered last.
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
		if got.ID != first.ID || got.Status == "" {
			e.T.Errorf("%s answered %+v, want operation %s with its state", actionAdminBBOGet, got, first.ID)
		}
		if got.Status != batchedOperationEnd {
			e.T.Logf("operation %s is %s, so its stop and restart are not sent", first.ID, got.Status)
			return
		}
		holdRefusal(e, s, actionAdminBBOStop, named, refusalStopOnlyRunning)
		holdRefusal(e, s, actionAdminBBORestart, named, refusalRestartOnlyStopped)
	})
}

// TestAdminDatabase_BatchedMigrationByID reads the finished batched
// background migration the Docker orchestrator seeded, by its ID, and holds
// its pause and resume to the 422 GitLab answers a finished one, on every
// surface.
func TestAdminDatabase_BatchedMigrationByID(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	id := fixture.BatchedMigrationID(e)
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		named := map[string]any{"id": id, "database": mainDatabase}
		got := harness.Do[dbmigrations.BatchedMigration](s, actionAdminBBMGet, named)
		if got.ID != id || got.Status != batchedOperationEnd || got.TableName != dictionaryTable {
			e.T.Errorf("%s answered %+v, want the seeded migration %d, finished, on %s", actionAdminBBMGet, got, id, dictionaryTable)
		}
		holdRefusal(e, s, actionAdminBBMPause, named, refusalPauseOnlyActive)
		holdRefusal(e, s, actionAdminBBMResume, named, refusalResumeOnlyPaused)
	})
}

// holdRefusal sends action, which GitLab must refuse as a tool error, and
// fails the test unless the refusal carries want, the words of the route's
// own 422.
func holdRefusal(e *harness.Env, s *harness.Session, action harness.ActionID, params map[string]any, want string) {
	e.T.Helper()
	refusal := harness.Refused(s, action, params, harness.FailureToolError)
	if !strings.Contains(refusal, want) {
		e.T.Errorf("%s was refused with %q, want GitLab's 422 naming %q", action, firstLine(refusal), want)
	}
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

		// GitLab mounts the worker concurrency limit routes from 19.6 on; the
		// queue delete above runs on every release the harness admits.
		if !e.GitLabAtLeast(19, 6) {
			e.T.Logf("this GitLab predates 19.6, which mounts the Sidekiq concurrency limit routes, so the override is not exercised")
			return
		}
		worker := map[string]any{"worker_class": concurrencyWorker}
		before := harness.Do[sidekiq.ConcurrencyLimitOutput](s, actionAdminConcurrencyGet, worker)
		if before.WorkerClass != concurrencyWorker {
			e.T.Fatalf("%s answered %+v, want %s", actionAdminConcurrencyGet, before, concurrencyWorker)
		}
		// An override someone else set is left alone: the set below would
		// replace it and the clear delete it, and neither its limit nor its
		// remaining lifetime could be put back.
		if before.OverrideLimit != nil {
			e.T.Logf("%s already carries an override of %d, so the override is not set or cleared here", concurrencyWorker, *before.OverrideLimit)
			return
		}
		e.Defer("concurrency override cleared", func(ctx context.Context) error {
			_, err := harness.Undo[sidekiq.ConcurrencyLimitOutput](ctx, s, actionAdminConcurrencyDelete, worker)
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
