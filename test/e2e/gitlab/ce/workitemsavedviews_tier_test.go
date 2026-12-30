// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// workitemsavedviews_tier_test.go covers a param the tier prunes below the
// root of a served action's schema: a saved view whose filters hold a weight,
// which GitLab serves on Premium and whose GraphQL input the Community
// Edition does not declare, so it refused the whole mutation over it.

package ce

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemsavedviews"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The saved view actions the scenario drives.
const (
	actionSavedViewCreate harness.ActionID = "issue.work_item_saved_view_create"
	actionSavedViewList   harness.ActionID = "issue.work_item_saved_view_list"
)

// TestWorkItemSavedViewCreate_PaidFilterOnTheFreeTier_IsRefusedWithItsTier
// asks on every surface for a view filtered by a weight and by one it leaves
// out, and holds the answer to naming both by their path and the tier they
// need, said before anything is sent, and the namespace to holding no view.
func TestWorkItemSavedViewCreate_PaidFilterOnTheFreeTier_IsRefusedWithItsTier(t *testing.T) {
	e := harness.New(t)
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		namespace := fixture.NewGroup(e, fixture.WithGroupNamePrefix("savedviews-tier")).Path

		refusal := harness.ExpectToolError(s, actionSavedViewCreate, map[string]any{
			"namespace_path": namespace, "name": e.Name("view"),
			"filters": map[string]any{"state": "opened", "weight": "3", "not": map[string]any{"weight": "5"}},
		}, "needs GitLab Premium or Ultimate")
		for _, want := range []string{`"filters.weight"`, `"filters.not.weight"`, "nothing was sent", wayOutOfTheTier(e)} {
			e.T.Run(want, func(t *testing.T) {
				if !strings.Contains(refusal, want) {
					t.Errorf("the refusal does not say %q: %s", want, refusal)
				}
			})
		}
		listed := harness.Do[workitemsavedviews.ListOutput](s, actionSavedViewList, map[string]any{"namespace_path": namespace})
		if len(listed.SavedViews) != 0 {
			e.T.Errorf("the namespace lists %+v after the refused create, want no view", listed.SavedViews)
		}
	})
}
