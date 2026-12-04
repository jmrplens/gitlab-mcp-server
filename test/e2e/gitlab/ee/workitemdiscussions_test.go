// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// workitemdiscussions_test.go covers the one group route of the work item
// REST threads no GraphQL action covers: the resolve of a thread of a
// group's work item, an epic. It pins the work_item_rest_api flag on for its
// length and puts it back.

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemdiscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// flagWorkItemRESTAPI is the flag GitLab serves the work item REST API
// behind, off by default.
const flagWorkItemRESTAPI = "work_item_rest_api"

// TestWorkItemDiscussions_GroupResolve_ResolvesAndReopensAnEpicThread pins
// the flag on and, on every surface, starts a resolvable thread on an epic
// through the namespace route named by the group's path, resolves it through
// the group route and reopens it.
func TestWorkItemDiscussions_GroupResolve_ResolvesAndReopensAnEpicThread(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.Tier(edition.Premium)), harness.Locks(harness.LockInstanceGlobal))
	if !fixture.FeatureDefined(e, flagWorkItemRESTAPI) {
		e.T.Logf("this GitLab does not define %s, so the work item REST API is not in this release", flagWorkItemRESTAPI)
		return
	}
	fixture.PinFeature(e, flagWorkItemRESTAPI, true)

	harness.SurfacesWith(e, buildEpicFixture("wigroup"), func(e *harness.Env, surface harness.Surface, f epicFixture) {
		s := e.On(surface)
		created := harness.Do[workitemdiscussions.Output](s, actionNamespaceWorkItemDiscussionCreate, map[string]any{
			"namespace_id": f.epic.GroupPath, "work_item_iid": f.epic.IID, "body": "thread on the epic from " + string(surface),
		})
		if created.ID == "" || !created.Resolvable {
			e.T.Fatalf("%s answered %+v, want a resolvable thread on the epic", actionNamespaceWorkItemDiscussionCreate, created)
		}
		thread := map[string]any{"group_id": f.epic.GroupPath, "work_item_iid": f.epic.IID, "discussion_id": created.ID}

		resolved := harness.Do[workitemdiscussions.GroupOutput](s, actionGroupWorkItemDiscussionResolve, withParams(thread, map[string]any{"resolved": true}))
		if resolved.ID != created.ID || !resolved.Resolved {
			e.T.Errorf("%s with resolved=true answered %+v, want thread %s resolved", actionGroupWorkItemDiscussionResolve, resolved, created.ID)
		}
		reopened := harness.Do[workitemdiscussions.GroupOutput](s, actionGroupWorkItemDiscussionResolve, withParams(thread, map[string]any{"resolved": false}))
		if reopened.ID != created.ID || reopened.Resolved {
			e.T.Errorf("%s with resolved=false answered %+v, want thread %s open", actionGroupWorkItemDiscussionResolve, reopened, created.ID)
		}
	})
}
