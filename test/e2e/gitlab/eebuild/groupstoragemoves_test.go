// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// groupstoragemoves_test.go covers the group half of the storage move
// actions, which GitLab mounts from its Enterprise Edition code and holds
// behind no license, though its documentation marks the page Premium. A
// single-storage instance has nothing to move a group to, so the listings
// answer empty, a move nobody scheduled is a not-found, and a schedule naming
// a storage the instance does not have is refused. The project and snippet
// halves are on every instance and live in the common package.

package eebuild

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupstoragemoves"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// missingStorage is a Gitaly storage name no instance has.
const missingStorage = "e2e-missing-storage"

// missingMoveID is the ID of a storage move nobody scheduled.
const missingMoveID = int64(999999999)

// missingGroupPath is a group path nothing on an instance answers to.
const missingGroupPath = "e2e-no-such-namespace/no-such-group"

// TestGroupStorageMoves_SingleStorage_ListsRefusesAndCannotSchedule lists
// the group storage moves at both scopes on every surface, by the group's ID
// and by its path, reads a move that does not exist both ways, asks for the
// moves of a path nothing answers to, and asks for a move to a storage the
// instance lacks, alone, naming the group by its path, and for every group.
//
// client-go's methods take an integer where GitLab takes the path as well, so
// each action reads a path into its ID first, and an ID sends no such read.
//
// Replaces: TestMeta_StorageMoves, TestMeta_GroupStorageMoves_Graceful404
func TestGroupStorageMoves_SingleStorage_ListsRefusesAndCannotSchedule(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("gsm"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)

		all := harness.Do[groupstoragemoves.ListOutput](s, actionStorageMoveRetrieveAllGroup, nil)
		e.T.Logf("%d group storage move(s) on the instance", len(all.Moves))
		mine := harness.Do[groupstoragemoves.ListOutput](s, actionStorageMoveRetrieveGroup, map[string]any{"group_id": group.ID})
		if len(mine.Moves) != 0 {
			e.T.Errorf("a fresh group lists %d storage moves: %+v", len(mine.Moves), mine.Moves)
		}
		minePath := harness.Do[groupstoragemoves.ListOutput](s, actionStorageMoveRetrieveGroup, map[string]any{"group_id": group.Path})
		if len(minePath.Moves) != 0 {
			e.T.Errorf("a fresh group by its path lists %d storage moves: %+v", len(minePath.Moves), minePath.Moves)
		}

		refused := harness.Refused(s, actionStorageMoveGetGroup, map[string]any{"id": missingMoveID}, harness.FailureNotFound)
		assertMentions(e, "the read of a missing group move", refused, "storage move")
		refused = harness.Refused(s, actionStorageMoveGetGroupForGroup, map[string]any{"group_id": group.ID, "id": missingMoveID}, harness.FailureNotFound)
		assertMentions(e, "the read of a missing move of the group", refused, "storage move")
		refused = harness.Refused(s, actionStorageMoveGetGroupForGroup, map[string]any{"group_id": group.Path, "id": missingMoveID}, harness.FailureNotFound)
		assertMentions(e, "the read of a missing move of the group by its path", refused, "storage move")
		refused = harness.Refused(s, actionStorageMoveRetrieveGroup, map[string]any{"group_id": missingGroupPath}, harness.FailureNotFound)
		assertMentions(e, "a path nothing answers to", refused, missingGroupPath)

		refused = harness.ExpectToolError(s, actionStorageMoveScheduleGroup, map[string]any{
			"group_id": group.Path, "destination_storage_name": missingStorage,
		}, "storage")
		e.T.Logf("a move to a storage the instance lacks is refused: %s", firstLine(refused))
		refused = harness.ExpectToolError(s, actionStorageMoveScheduleAllGroup, map[string]any{
			"source_storage_name": missingStorage + "-source", "destination_storage_name": missingStorage,
		}, "storage")
		e.T.Logf("a move of every group between storages the instance lacks is refused: %s", firstLine(refused))
	})
}
