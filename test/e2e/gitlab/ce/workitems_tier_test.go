// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// workitems_tier_test.go covers the values the tier takes out of a served
// action's schema: the work item fields, features and orders a license pays for,
// which Community Edition refuses the whole read over and an Enterprise Edition
// image without a license answers empty.

package ce

import (
	"slices"
	"strconv"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitems"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The work item reads whose lists hold paid names.
const (
	actionWorkItemGet  harness.ActionID = "issue.work_item_get"
	actionWorkItemList harness.ActionID = "issue.work_item_list"
)

// TestWorkItemReads_PaidNamesOnTheFreeTier_AreRefusedAndTheRestAnswered asks on
// every surface for a paid field of a listing and for a paid feature of one
// item, each beside a name every instance has. The call is refused before it is
// sent, with the list and the tier the name needs, and the same call without
// the paid name is answered.
func TestWorkItemReads_PaidNamesOnTheFreeTier_AreRefusedAndTheRestAnswered(t *testing.T) {
	const needsPremium = "needs GitLab Premium or Ultimate"
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("workitems-tier"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		issue := fixture.NewIssue(e, project, e.Name("item"))
		list := func(fields ...string) map[string]any {
			return map[string]any{
				"full_path": project.Path, "iids": []string{strconv.FormatInt(issue.IID, 10)}, "returned_fields": fields,
			}
		}
		get := func(features ...string) map[string]any {
			return map[string]any{"full_path": project.Path, "work_item_iid": issue.IID, "include": features}
		}

		harness.ExpectToolError(s, actionWorkItemList, list("iid", "title", "weight"), needsPremium)
		listed := harness.Do[workitems.ListOutput](s, actionWorkItemList, list("iid", "title"))
		if !slices.ContainsFunc(listed.WorkItems, func(item workitems.WorkItemItem) bool {
			return item.IID == issue.IID && item.Title == issue.Title
		}) {
			e.T.Errorf("the listing without the paid field answered %+v, want issue %d with its title", listed.WorkItems, issue.IID)
		}

		// The order a license pays for is one value of a param rather than a
		// name in a list, and the same call with another order is answered.
		sorted := func(order string) map[string]any {
			call := list("iid", "title")
			call["sort"] = order
			return call
		}
		harness.ExpectToolError(s, actionWorkItemList, sorted("WEIGHT_ASC"), needsPremium)
		if ordered := harness.Do[workitems.ListOutput](s, actionWorkItemList, sorted("TITLE_ASC")); len(ordered.WorkItems) != 1 {
			e.T.Errorf("the listing by title answered %+v, want issue %d alone", ordered.WorkItems, issue.IID)
		}

		harness.ExpectToolError(s, actionWorkItemGet, get("development", "custom_fields"), needsPremium)
		got := harness.Do[workitems.ReadOutput](s, actionWorkItemGet, get("development"))
		if got.WorkItem.IID != issue.IID || got.Features == nil || got.Features.Development == nil {
			e.T.Errorf("the read without the paid feature answered %+v, want issue %d with its development", got, issue.IID)
		}
	})
}
