// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// admin_search_test.go covers the search and indexing actions issue 1947
// reached, once per surface: ActiveContext, Zoekt, the advanced search
// migrations, the Elasticsearch namespace rollout and the Knowledge Graph's
// enabled namespaces.
//
// A Docker instance runs none of the search backends, so most of these are
// held to the answer GitLab gives each route without one, which names the
// route's own precondition and so proves the request reached it: ActiveContext
// answers 404 naming the connection, Zoekt 400 naming its indexing setting and
// the advanced search migrations 400 naming Elasticsearch indexing. The
// ActiveContext list, the clearing of its dead queue, the Zoekt node list, the
// rollout and rollback and the three Knowledge Graph actions do their
// operation. The read and the removal of a Zoekt node's namespaces need a node
// no Docker instance has, and are exempted in cmd/audit_e2e_coverage.
//
// The scenarios touch an instance that runs a backend only through the reads:
// every write is either held to a refusal on a record that does not exist or
// skipped when the read shows the backend is in use.

package ee

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/activecontext"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/searchadmin"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/zoekt"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// missingRecordID is an ID no instance the suite runs against has issued for
// an ActiveContext connection, so a write naming it is refused before it
// changes anything.
const missingRecordID int64 = 999999999

// TestAdminActiveContext_ConnectionsAndDeadQueue lists the ActiveContext
// connections and, on an instance where none is active, holds every write
// that names a connection to GitLab's 404 naming it and clears the dead
// queue, which is empty there, on every surface. The dead queue is
// instance-wide, so the scenario holds the instance lock and runs alone.
func TestAdminActiveContext_ConnectionsAndDeadQueue(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin),
		harness.Locks(harness.LockInstanceGlobal), harness.Serial())
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		listed := harness.Do[activecontext.ConnectionListOutput](s, actionAdminACConnectionList, nil)
		if slices.ContainsFunc(listed.Connections, func(c activecontext.Connection) bool { return c.Active }) {
			e.T.Logf("%s answered an active connection, so this instance runs ActiveContext and its writes are not sent", actionAdminACConnectionList)
			return
		}

		missing := map[string]any{"connection_id": missingRecordID}
		for _, call := range []struct {
			action harness.ActionID
			params map[string]any
		}{
			{action: actionAdminACConnectionActivate, params: missing},
			{action: actionAdminACConnectionDeactivate, params: missing},
			{action: actionAdminACCollectionUpdate, params: withParams(missing, map[string]any{"collection_id": "1", "queue_shard_limit": 100})},
			{action: actionAdminACNamespaceUpdate, params: withParams(missing, map[string]any{"namespace_id": "1", "state": "ready"})},
			{action: actionAdminACDeadQueueReplay, params: map[string]any{"queue": "retry_queue"}},
		} {
			refusal := harness.Refused(s, call.action, call.params, harness.FailureNotFound)
			if !strings.Contains(refusal, "Connection Not Found") {
				e.T.Errorf("%s was refused with %q, want GitLab's 404 naming the connection", call.action, firstLine(refusal))
			}
		}

		cleared := harness.Do[activecontext.DeadQueueClearOutput](s, actionAdminACDeadQueueClear, nil)
		e.T.Logf("%s cleared %d item(s) from a dead queue no active connection fills", actionAdminACDeadQueueClear, cleared.Cleared)
	})
}

// TestAdminZoekt_NodesAndIndexingSetting lists the Zoekt nodes and, on an
// instance with none, holds the assignment of a namespace to a node, the
// replica override of a namespace and the indexing of a project to the 400
// GitLab answers while zoekt_indexing_enabled is off, on every surface.
func TestAdminZoekt_NodesAndIndexingSetting(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin))
	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("adm-zoekt"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		nodes := harness.Do[zoekt.NodeListOutput](s, actionAdminZoektNodeList, nil)
		if len(nodes.Nodes) > 0 {
			e.T.Logf("%s answered %d node(s), so this instance runs Zoekt and its writes are not sent", actionAdminZoektNodeList, len(nodes.Nodes))
			return
		}

		for _, call := range []struct {
			action harness.ActionID
			params map[string]any
		}{
			{action: actionAdminZoektNamespaceAssign, params: map[string]any{"node_id": missingRecordID, "namespace_id": project.NamespaceID}},
			{action: actionAdminZoektNamespaceUpdate, params: map[string]any{"namespace_id": strconv.FormatInt(project.NamespaceID, 10), "number_of_replicas_override": 2}},
			{action: actionAdminZoektProjectIndex, params: map[string]any{"project_id": project.ID}},
		} {
			harness.ExpectToolError(s, call.action, call.params, "zoekt_indexing_enabled is not enabled")
		}
	})
}

// TestAdminSearchMigrations_RefusedWithoutIndexing holds the list and the
// read of the advanced search migrations to the 400 GitLab answers while
// Elasticsearch indexing is off, on every surface.
func TestAdminSearchMigrations_RefusedWithoutIndexing(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin))
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		harness.ExpectToolError(s, actionAdminSearchMigrationList, nil, "indexing is not enabled")
		harness.ExpectToolError(s, actionAdminSearchMigrationGet, map[string]any{"migration_id": "20230427555555"}, "indexing is not enabled")
	})
}

// TestAdminElasticsearchRollout_ChangesNothing queues a rollout to 0% and a
// rollback to 100% of the Ultimate plan's namespaces, on every surface. GitLab
// only ever raises the indexed share on a rollout and lowers it on a rollback,
// so neither changes which namespaces are indexed, and each answers the job it
// queued. The rollout worker is instance-wide, so the scenario holds the
// instance lock and runs alone.
func TestAdminElasticsearchRollout_ChangesNothing(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin),
		harness.Locks(harness.LockInstanceGlobal), harness.Serial())
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		rollout := harness.Do[searchadmin.RolloutOutput](s, actionAdminESRollout, map[string]any{"percentage": 0, "plan": "ultimate"})
		if rollout.JobID == "" {
			e.T.Errorf("%s answered %+v, want the ID of the job it queued", actionAdminESRollout, rollout)
		}
		rollback := harness.Do[searchadmin.RolloutOutput](s, actionAdminESRollback, map[string]any{"percentage": 100, "plan": "ultimate"})
		if rollback.JobID == "" {
			e.T.Errorf("%s answered %+v, want the ID of the job it queued", actionAdminESRollback, rollback)
		}
	})
}

// TestAdminKnowledgeGraph_EnableListDisable enables the Knowledge Graph for a
// top-level group the fixture creates, finds it among the enabled namespaces,
// and disables it again, on every surface.
func TestAdminKnowledgeGraph_EnableListDisable(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin))
	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e)
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		named := map[string]any{"namespace_id": group.IDParam()}
		e.Defer("knowledge graph disabled for "+group.Path, func(ctx context.Context) error {
			if _, err := harness.Undo[toolutil.DeleteOutput](ctx, s, actionAdminKGNamespaceDisable, named); err != nil {
				e.T.Logf("best-effort disable of the Knowledge Graph for %s answered: %v", group.Path, err)
			}
			return nil
		})

		enabled := harness.Do[searchadmin.KGNamespace](s, actionAdminKGNamespaceEnable, named)
		if enabled.RootNamespaceID != group.ID {
			e.T.Fatalf("%s answered %+v, want the group %d", actionAdminKGNamespaceEnable, enabled, group.ID)
		}
		listed := harness.Do[searchadmin.KGNamespaceListOutput](s, actionAdminKGNamespaceList, nil)
		if !slices.ContainsFunc(listed.Namespaces, func(n searchadmin.KGNamespace) bool { return n.RootNamespaceID == group.ID }) {
			e.T.Errorf("%s answered %+v, want the group %d just enabled", actionAdminKGNamespaceList, listed.Namespaces, group.ID)
		}
		harness.DoVoid(s, actionAdminKGNamespaceDisable, named)
	})
}
