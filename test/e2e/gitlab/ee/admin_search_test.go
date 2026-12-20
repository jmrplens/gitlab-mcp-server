// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// admin_search_test.go covers the search and indexing actions issue 1947
// reached, once per surface: ActiveContext, Zoekt, the advanced search
// migrations, the Elasticsearch namespace rollout and the Knowledge Graph's
// enabled namespaces.
//
// A Docker instance runs none of the search backends, so some of these are
// held to the answer GitLab gives each route without one, which names the
// route's own precondition and so proves the request reached it: ActiveContext
// answers 404 naming the connection and the advanced search migrations 400
// naming Elasticsearch indexing. The ActiveContext list, the clearing of its
// dead queue, the rollout and rollback and the three Knowledge Graph actions
// do their operation, and so do the six Zoekt actions once the scenarios turn
// the zoekt_indexing_enabled setting on: the node list, the indexing of a
// project, and a namespace enabled with no node (node_id 0), given a replica
// override and removed from every node. The read of a node's namespaces needs
// a real node, so it runs on the offline node the Docker setup seeds: a
// namespace is assigned to that node, read back from it and removed from it.
//
// The scenarios touch an instance that runs a backend only through the reads:
// every write is either held to a refusal on a record that does not exist,
// made on a namespace the scenario created, or skipped when the read shows
// the backend is in use.

package ee

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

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
// that names a connection to GitLab's 404 and clears the dead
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

		// GitLab's 404 names the connection ("404 Connection Not Found"), but
		// client-go answers every 404 with its shared ErrNotFound and drops the
		// body, so the refusal is held to its class. The listing above answered
		// from the same family of routes, so the 404 is the record's, not that
		// of a route GitLab did not mount.
		missing := map[string]any{"connection_id": missingRecordID}
		for _, call := range []struct {
			action harness.ActionID
			params map[string]any
		}{
			{action: actionAdminACConnectionActivate, params: missing},
			{action: actionAdminACConnectionDeactivate, params: missing},
			{action: actionAdminACCollectionUpdate, params: withParams(missing, map[string]any{"collection_id": "1", "queue_shard_limit": 100})},
			{action: actionAdminACNamespaceUpdate, params: withParams(missing, map[string]any{"namespace_id": "1", "state": "ready"})},
			{action: actionAdminACDeadQueueReplay, params: map[string]any{"source_queue": "dead_queue", "target_queue": "retry_queue"}},
		} {
			// GitLab 19.7 replaced the replay's one queue param with the two
			// sent here, and an older release refuses the call for them first.
			if call.action == actionAdminACDeadQueueReplay && !e.GitLabAtLeast(19, 7) {
				continue
			}
			e.Run(string(call.action), func(e *harness.Env) {
				refusal := harness.Refused(s.In(e), call.action, call.params, harness.FailureNotFound)
				e.T.Logf("%s naming no connection is refused: %s", call.action, firstLine(refusal))
			})
		}

		cleared := harness.Do[activecontext.DeadQueueClearOutput](s, actionAdminACDeadQueueClear, nil)
		e.T.Logf("%s cleared %d item(s) from a dead queue no active connection fills", actionAdminACDeadQueueClear, cleared.Cleared)
	})
}

// settingZoektIndexing is the application setting GitLab serves the Zoekt
// writes behind, answering 400 naming it while it is off.
const settingZoektIndexing = "zoekt_indexing_enabled"

// settingsCacheSettle is how long after an application setting changes every
// GitLab process answers by its new value: each keeps the application
// settings in process memory for a minute (application_settings_cache_seconds,
// app/models/concerns/cacheable_attributes.rb), which is why the probe of the
// Zoekt routes met the 400 once right after zoekt_indexing_enabled was turned
// on. The second on top is margin, as for a feature flag.
const settingsCacheSettle = time.Minute + time.Second

// TestAdminZoekt_EnableIndexAndRemoveANamespace turns zoekt_indexing_enabled
// on and, on an instance whose only Zoekt node is the offline one the Docker
// setup seeds (or that has no node at all), does what every Zoekt write does
// there, on every surface: queues the indexing of a project, enables a
// top-level group for exact code search with no node (node_id 0), overrides
// its replica count, removes it from every node (node_id 0 again) and finds
// the override gone with it. The setting is instance-wide, so the scenario
// holds the instance lock, runs alone and puts the setting back.
//
// The group is shared: it is the namespace the scenario enables for exact code
// search, and GitLab enables a namespace's root and removes an enabled
// namespace by its root only, so a subgroup or a personal namespace shared
// with other tests would not do. The project each surface indexes is its own,
// because GitLab deduplicates the indexing job of a project until it has run
// (Search::Zoekt::IndexingTaskWorker, deduplicate :until_executed) and answers
// a deduplicated request with no job ID.
func TestAdminZoekt_EnableIndexAndRemoveANamespace(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin),
		harness.Locks(harness.LockInstanceGlobal), harness.Serial())
	// The nodes are read before the setting is touched: on an instance that
	// runs Zoekt with indexing paused, turning the setting on would restart
	// indexing on its real nodes before any surface could stand down.
	before := harness.Do[zoekt.NodeListOutput](e.On(harness.SurfaceDynamic), actionAdminZoektNodeList, nil)
	if others := zoektNodesBesides(before.Nodes, e.Setting(fixture.SettingZoektNodeID)); others > 0 {
		e.T.Logf("%s answered %d node(s) besides the seeded one, so this instance runs Zoekt and its writes are not sent", actionAdminZoektNodeList, others)
		return
	}
	enableZoektIndexing(e)
	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("adm-zoekt"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		nodes := harness.Do[zoekt.NodeListOutput](s, actionAdminZoektNodeList, nil)
		if others := zoektNodesBesides(nodes.Nodes, e.Setting(fixture.SettingZoektNodeID)); others > 0 {
			e.T.Logf("%s answered %d node(s) besides the seeded one, so this instance runs Zoekt and its writes are not sent", actionAdminZoektNodeList, others)
			return
		}

		project := fixture.NewProject(e, fixture.InGroup(group), fixture.WithNamePrefix("adm-zoekt"))
		indexed := harness.Do[zoekt.ProjectIndexOutput](s, actionAdminZoektProjectIndex, map[string]any{"project_id": project.ID})
		if indexed.JobID == "" {
			e.T.Errorf("%s answered %+v, want the ID of the job it queued", actionAdminZoektProjectIndex, indexed)
		}

		named := map[string]any{"node_id": 0, "namespace_id": group.ID}
		e.Defer("zoekt enabled namespace "+group.Path, func(ctx context.Context) error {
			if _, err := harness.Undo[toolutil.DeleteOutput](ctx, s, actionAdminZoektNamespaceRemove, named); err != nil {
				e.T.Logf("best-effort removal of %s from exact code search answered: %v", group.Path, err)
			}
			return nil
		})
		enabled := harness.Do[zoekt.IndexedNamespace](s, actionAdminZoektNamespaceAssign, named)
		if enabled.NamespaceID != group.ID || enabled.ZoektNodeID != nil {
			e.T.Fatalf("%s answered %+v, want the group %d enabled with no node", actionAdminZoektNamespaceAssign, enabled, group.ID)
		}

		override := map[string]any{"namespace_id": group.IDParam(), "number_of_replicas_override": 2}
		updated := harness.Do[zoekt.IndexedNamespace](s, actionAdminZoektNamespaceUpdate, override)
		if updated.NamespaceID != group.ID || updated.NumberOfReplicasOverride == nil || *updated.NumberOfReplicasOverride != 2 {
			e.T.Errorf("%s answered %+v, want the group %d with an override of 2", actionAdminZoektNamespaceUpdate, updated, group.ID)
		}

		// GitLab's 404 names the enabled namespace ("404 Zoekt::EnabledNamespace
		// Not Found"), but client-go answers every 404 with its shared
		// ErrNotFound and drops the body. The same update answered a moment
		// ago, so the 404 is the enabled namespace's.
		harness.DoVoid(s, actionAdminZoektNamespaceRemove, named)
		refused := harness.Refused(s, actionAdminZoektNamespaceUpdate, override, harness.FailureNotFound)
		e.T.Logf("%s after the removal is refused: %s", actionAdminZoektNamespaceUpdate, firstLine(refused))
	})
}

// zoektNodesBesides counts the nodes other than the one the orchestrator
// seeded, whose ID is seeded (empty on a run that seeded none).
func zoektNodesBesides(nodes []zoekt.Node, seeded string) int {
	others := 0
	for _, node := range nodes {
		if strconv.FormatInt(node.ID, 10) != seeded {
			others++
		}
	}
	return others
}

// TestAdminZoekt_SeededNodeListsTheNamespaceAssignedToIt assigns a top-level
// group to the offline Zoekt node the Docker setup seeds, finds the group
// among that node's namespaces, removes it from the node and finds it gone,
// on every surface. The node is offline, so Zoekt never sends it work, and the
// group is the scenario's own. The assignment needs zoekt_indexing_enabled,
// which is instance-wide, so the scenario holds the instance lock, runs alone
// and puts the setting back.
func TestAdminZoekt_SeededNodeListsTheNamespaceAssignedToIt(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin),
		harness.Locks(harness.LockInstanceGlobal), harness.Serial())
	nodeID := fixture.ZoektNodeID(e)
	enableZoektIndexing(e)
	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("adm-zoekt-node"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		nodes := harness.Do[zoekt.NodeListOutput](s, actionAdminZoektNodeList, nil)
		if !slices.ContainsFunc(nodes.Nodes, func(n zoekt.Node) bool { return n.ID == nodeID }) {
			e.T.Fatalf("%s answered %+v, want the seeded node %d", actionAdminZoektNodeList, nodes.Nodes, nodeID)
		}

		named := map[string]any{"node_id": nodeID, "namespace_id": group.ID}
		e.Defer("zoekt namespace "+group.Path+" on the seeded node", func(ctx context.Context) error {
			if _, err := harness.Undo[toolutil.DeleteOutput](ctx, s, actionAdminZoektNamespaceRemove, named); err != nil {
				e.T.Logf("best-effort removal of %s from the seeded Zoekt node answered: %v", group.Path, err)
			}
			return nil
		})
		assigned := harness.Do[zoekt.IndexedNamespace](s, actionAdminZoektNamespaceAssign, named)
		if assigned.NamespaceID != group.ID || assigned.ZoektNodeID == nil || *assigned.ZoektNodeID != nodeID {
			e.T.Fatalf("%s answered %+v, want the group %d on the node %d", actionAdminZoektNamespaceAssign, assigned, group.ID, nodeID)
		}

		onNode := map[string]any{"node_id": nodeID}
		onTheNode := func(n zoekt.IndexedNamespace) bool {
			return n.NamespaceID == group.ID && n.ZoektNodeID != nil && *n.ZoektNodeID == nodeID
		}
		listed := harness.Do[zoekt.IndexedNamespaceListOutput](s, actionAdminZoektNamespaceList, onNode)
		if !slices.ContainsFunc(listed.Namespaces, onTheNode) {
			e.T.Errorf("%s answered %+v, want the group %d just assigned to the node %d", actionAdminZoektNamespaceList, listed.Namespaces, group.ID, nodeID)
		}

		harness.DoVoid(s, actionAdminZoektNamespaceRemove, named)
		after := harness.Do[zoekt.IndexedNamespaceListOutput](s, actionAdminZoektNamespaceList, onNode)
		if slices.ContainsFunc(after.Namespaces, onTheNode) {
			e.T.Errorf("%s still answered the group %d after its removal from the node %d", actionAdminZoektNamespaceList, group.ID, nodeID)
		}
	})
}

// enableZoektIndexing turns zoekt_indexing_enabled on for the rest of the test
// and returns once every GitLab process serves it, and turns it off again when
// the test ends, waiting the same minute before the test gives the instance
// back. An instance that already has it on is left as it is. client-go's
// settings types are not relied on for the setting, so both requests are
// built here.
//
// The restore is a cleanup of the test rather than of its ledger, as
// enforceAdminMode's in the common package is: the wait alone outlasts the
// budget the ledger's undo work shares.
func enableZoektIndexing(e *harness.Env) {
	e.T.Helper()
	client := e.Client()
	read, err := client.GL().NewRequest(http.MethodGet, "application/settings", nil, []gl.RequestOptionFunc{gl.WithContext(e.Ctx)})
	if err != nil {
		e.T.Fatalf("building the settings read: %v", err)
	}
	var current map[string]any
	if _, err = client.GL().Do(read, &current); err != nil {
		e.T.Fatalf("reading the application settings: %v", err)
	}
	if on, _ := current[settingZoektIndexing].(bool); on {
		return
	}
	put := func(ctx context.Context, value bool) error {
		req, buildErr := client.GL().NewRequest(http.MethodPut, "application/settings", map[string]any{settingZoektIndexing: value}, []gl.RequestOptionFunc{gl.WithContext(ctx)})
		if buildErr != nil {
			return buildErr
		}
		_, doErr := client.GL().Do(req, nil)
		return doErr
	}
	e.T.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*settingsCacheSettle)
		defer cancel()
		if offErr := put(ctx, false); offErr != nil {
			e.T.Errorf("turning %s off again: %v", settingZoektIndexing, offErr)
			return
		}
		if waitErr := awaitSettingsCache(ctx); waitErr != nil {
			e.T.Errorf("waiting for %s to be off everywhere: %v", settingZoektIndexing, waitErr)
		}
	})
	if err = put(e.Ctx, true); err != nil {
		e.T.Fatalf("turning %s on: %v", settingZoektIndexing, err)
	}
	if err = awaitSettingsCache(e.Ctx); err != nil {
		e.T.Fatalf("waiting for %s to be on everywhere: %v", settingZoektIndexing, err)
	}
}

// awaitSettingsCache holds for settingsCacheSettle, or until ctx ends.
func awaitSettingsCache(ctx context.Context) error {
	timer := time.NewTimer(settingsCacheSettle)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// TestAdminSearchMigrations_RefusedWithoutIndexing holds the list and the
// read of the advanced search migrations to the 400 GitLab answers while
// Elasticsearch indexing is off, on every surface. Only the Docker stack is
// known to run without Elasticsearch, so a self-hosted run skips it.
func TestAdminSearchMigrations_RefusedWithoutIndexing(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin))
	if !e.DockerMode() {
		e.Skipf("the refusal holds only while Elasticsearch indexing is off, which only the Docker stack guarantees")
	}
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		harness.ExpectToolError(s, actionAdminSearchMigrationList, nil, "indexing is not enabled")
		harness.ExpectToolError(s, actionAdminSearchMigrationGet, map[string]any{"migration_id": "20230427555555"}, "indexing is not enabled")
	})
}

// TestAdminElasticsearchRollout_ChangesNothing asks for a rollout to 0% and a
// rollback to 100% of the Ultimate plan's namespaces, on every surface. From
// GitLab 19.7 both routes check their parameters and queue no job. An older
// one only ever raises the indexed share on a rollout and lowers it on a
// rollback, so neither request changes which namespaces are indexed there
// either. Its rollout worker is instance-wide, so the scenario holds the
// instance lock and runs alone.
func TestAdminElasticsearchRollout_ChangesNothing(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin),
		harness.Locks(harness.LockInstanceGlobal), harness.Serial())
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		rollout := harness.Do[searchadmin.RolloutOutput](s, actionAdminESRollout, map[string]any{"percentage": 0, "plan": "ultimate"})
		rollback := harness.Do[searchadmin.RolloutOutput](s, actionAdminESRollback, map[string]any{"percentage": 100, "plan": "ultimate"})
		if rollout.JobID != "" || rollback.JobID != "" {
			e.T.Errorf("the rollout answered %+v and the rollback %+v, want no job from GitLab 19.7", rollout, rollback)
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
