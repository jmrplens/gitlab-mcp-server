// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// boards_tier_test.go covers the scope of a board on an unlicensed instance
// (issue 1239), which GitLab serves on Premium and to an Enterprise Edition
// whose administrator turned registration features on, and drops in silence
// anywhere else: Community Edition is not offered the params of it, and an
// Enterprise Edition, which does not say whether they are on, is.

package ce

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/boards"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The board actions the scenario drives.
const (
	actionProjectBoardCreate harness.ActionID = "project.board_create"
	actionProjectBoardUpdate harness.ActionID = "project.board_update"
	actionProjectBoardGet    harness.ActionID = "project.board_get"
)

// TestProjectBoardUpdate_AssigneeScopeWithoutALicense_FollowsTheBuild creates a
// board on every surface and asks to scope it to an assignee. Community Edition
// says what the param needs before anything is sent. An Enterprise Edition
// image is sent the call, which this instance, whose registration features are
// off, runs without the scope: the answer shows the board with none. Either way
// the board is left unscoped.
func TestProjectBoardUpdate_AssigneeScopeWithoutALicense_FollowsTheBuild(t *testing.T) {
	e := harness.New(t)
	build := func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("boards-tier"))
	}
	harness.SurfacesWith(e, build, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		created := harness.Do[boards.BoardOutput](s, actionProjectBoardCreate, map[string]any{"project_id": project.IDParam(), "name": e.Name("board")})
		board := map[string]any{"project_id": project.IDParam(), "board_id": created.ID}

		scoped := map[string]any{"project_id": project.IDParam(), "board_id": created.ID, "assignee_id": 1}
		if e.Runtime().Build == edition.BuildCommunity {
			refusal := harness.ExpectToolError(s, actionProjectBoardUpdate, scoped, "needs GitLab Premium or Ultimate")
			for _, want := range []string{`"assignee_id"`, "nothing was sent", thisIsCommunity, "turns on registration features"} {
				e.T.Run(want, func(t *testing.T) {
					if !strings.Contains(refusal, want) {
						t.Errorf("the refusal does not say %q: %s", want, refusal)
					}
				})
			}
		} else if updated := harness.Do[boards.BoardOutput](s, actionProjectBoardUpdate, scoped); updated.Assignee != nil {
			e.T.Errorf("the update answered board %d scoped to assignee %d, want the scope GitLab left out not reported", created.ID, updated.Assignee.ID)
		}
		if got := harness.Do[boards.BoardOutput](s, actionProjectBoardGet, board); got.Assignee != nil {
			e.T.Errorf("board %d is scoped to assignee %d after the update, want it unscoped", created.ID, got.Assignee.ID)
		}
	})
}
