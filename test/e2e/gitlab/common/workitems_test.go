// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// workitems_test.go covers the Free half of the issue tool's work items:
// the type listing that says what a project may hold, and the lifecycle of
// one work item of the Issue type. It runs whole on every edition. client-go
// selects five widgets in its get, create and update documents that Community
// Edition's schema does not define, so this server takes them out of the
// document on an instance it knows to be Community Edition
// (toolutil.WorkItemDocumentForBuild), and the lifecycle there checks that no
// answer carries one of the five.

package common

import (
	"reflect"
	"slices"
	"strconv"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitems"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// issueTypeName is the name of the work item type every project holds.
const issueTypeName = "Issue"

// workItemTypeID finds the global ID of a type by name in a type listing.
func workItemTypeID(types []workitems.WorkItemTypeOutput, name string) (string, bool) {
	for _, workItemType := range types {
		if workItemType.Name == name {
			return workItemType.ID, true
		}
	}
	return "", false
}

// lookUpIssueType lists the work item types of a project through the server
// and returns the Issue type's global ID, failing the test when the
// listing does not hold it.
func lookUpIssueType(e *harness.Env, s *harness.Session, project fixture.Project) string {
	e.T.Helper()
	types := harness.Do[workitems.WorkItemTypeListOutput](s, actionWorkItemTypeList, map[string]any{"full_path": project.Path})
	typeID, found := workItemTypeID(types.Types, issueTypeName)
	if !found {
		e.T.Fatalf("the project's work item types do not hold %s: %+v", issueTypeName, types.Types)
	}
	return typeID
}

// TestWorkItemTypes_List_HoldsTheIssueType lists the work item types of a
// shared project on every surface and finds the Issue type among them,
// which is the one read of the family that answers on every edition.
//
// Replaces: TestMeta_IssueWorkItems
func TestWorkItemTypes_List_HoldsTheIssueType(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("witypes"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		e.T.Logf("the Issue type is %s", lookUpIssueType(e, e.On(surface), project))
	})
}

// TestWorkItems_Lifecycle_IssueTypeCreateListGetUpdateDelete looks the
// Issue type up in a shared project on every surface, creates a work item
// of it, finds it in the listing by its title, reads it back, retitles it,
// deletes it and checks the read is then refused.
//
// Replaces: TestMeta_IssueWorkItems
func TestWorkItems_Lifecycle_IssueTypeCreateListGetUpdateDelete(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("workitems"))
	}, workItemLifecycle)
}

// workItemLifecycle is the whole lifecycle on one surface.
func workItemLifecycle(e *harness.Env, surface harness.Surface, project fixture.Project) {
	s := e.On(surface)
	params := map[string]any{"full_path": project.Path}
	typeID := lookUpIssueType(e, s, project)

	title := e.Name("item")
	created := harness.Do[workitems.GetOutput](s, actionWorkItemCreate, withParams(params, map[string]any{"work_item_type_id": typeID, "title": title}))
	if created.WorkItem.IID == 0 || created.WorkItem.Title != title {
		e.T.Fatalf("work_item_create answered %+v, want the item %q with an iid", created.WorkItem, title)
	}
	item := withParams(params, map[string]any{"work_item_iid": created.WorkItem.IID})

	assertWorkItemListed(e, s, params, title, created.WorkItem.IID)
	got := harness.Do[workitems.GetOutput](s, actionWorkItemGet, item)
	if got.WorkItem.IID != created.WorkItem.IID || got.WorkItem.Title != title {
		e.T.Errorf("work_item_get answered #%d %q, want #%d %q", got.WorkItem.IID, got.WorkItem.Title, created.WorkItem.IID, title)
	}
	if item := got.WorkItem; !e.Runtime().Enterprise && (item.Color != "" || item.HealthStatus != "" || item.IterationID != 0 || item.Status != "" || item.Weight != nil) {
		e.T.Errorf("work_item_get answered %+v, want none of the five fields Community Edition does not have", item)
	}

	updated := harness.Do[workitems.GetOutput](s, actionWorkItemUpdate, withParams(item, map[string]any{"title": "Updated " + title}))
	if updated.WorkItem.Title != "Updated "+title {
		e.T.Errorf("work_item_update answered the title %q, want the one just written", updated.WorkItem.Title)
	}

	harness.DoVoid(s, actionWorkItemDelete, item)
	refused := harness.Refused(s, actionWorkItemGet, item, harness.FailureNotFound)
	e.T.Logf("the read of the deleted work item was refused: %s", firstLine(refused))
}

// workItemTaskTypeName is the type a child work item is created as, since an
// Issue may hold a Task and not another Issue.
const workItemTaskTypeName = "Task"

// TestWorkItems_Convert_IssueBecomesATask converts an issue of its own into
// a Task on every surface: the conversion removes what the new type has no
// widget for, so it is refused until it is confirmed, and the confirmed one
// answers the same iid with the new type, which the listing then shows. It
// runs whole on Community Edition, since this server writes the document
// itself and selects nothing licensed.
func TestWorkItems_Convert_IssueBecomesATask(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("wiconvert"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		params := map[string]any{"full_path": project.Path}
		types := harness.Do[workitems.WorkItemTypeListOutput](s, actionWorkItemTypeList, params)
		taskType, found := workItemTypeID(types.Types, workItemTaskTypeName)
		if !found {
			e.T.Fatalf("the project's work item types do not hold %s: %+v", workItemTaskTypeName, types.Types)
		}
		title := e.Name("convert")
		issue := fixture.NewIssue(e, project, title)
		conversion := withParams(params, map[string]any{"work_item_iid": issue.IID, "work_item_type_id": taskType})

		unconfirmed := harness.Refused(s, actionWorkItemConvert, conversion, harness.FailureNeedsConfirmation, harness.WithoutConfirmation())
		e.T.Logf("the unconfirmed conversion was refused: %s", firstLine(unconfirmed))
		converted := harness.Do[workitems.ConvertOutput](s, actionWorkItemConvert, conversion)
		if converted.IID != issue.IID || converted.Title != title || converted.Type != workItemTaskTypeName || converted.WorkItemTypeID != taskType {
			e.T.Errorf("work_item_convert answered %+v, want #%d %q as a %s", converted, issue.IID, title, workItemTaskTypeName)
		}

		listed := harness.Do[workitems.ListOutput](s, actionWorkItemList, withParams(params, map[string]any{"iids": []string{strconv.FormatInt(issue.IID, 10)}}))
		if len(listed.WorkItems) != 1 || listed.WorkItems[0].Type != workItemTaskTypeName {
			e.T.Errorf("work_item_list answered %+v, want the one item as a %s", listed.WorkItems, workItemTaskTypeName)
		}
	})
}

// TestWorkItems_Update_RemovesParentMilestoneAndDueDate creates a Task under
// an Issue with a milestone and a due date on every surface, then removes all
// three in one update, with 0 for the two references and "" for the date, and
// reads the work item back without them (issue 1303).
//
// Before the fix 0 reached GitLab as gid://gitlab/WorkItem/0 and
// gid://gitlab/Milestone/0, refused as "No object found", and "" sent nothing,
// so the update answered success with the date still set.
func TestWorkItems_Update_RemovesParentMilestoneAndDueDate(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("wiclear"))
	}, workItemRemovals)
}

// workItemRemovals builds the Task, its parent and its milestone, and holds
// the update that removes them to what it answers and to a read after it.
func workItemRemovals(e *harness.Env, surface harness.Surface, project fixture.Project) {
	s := e.On(surface)
	params := map[string]any{"full_path": project.Path}
	types := harness.Do[workitems.WorkItemTypeListOutput](s, actionWorkItemTypeList, params)
	issueType, issueFound := workItemTypeID(types.Types, issueTypeName)
	taskType, taskFound := workItemTypeID(types.Types, workItemTaskTypeName)
	if !issueFound || !taskFound {
		e.T.Fatalf("the project's work item types do not hold both %s and %s: %+v", issueTypeName, workItemTaskTypeName, types.Types)
	}
	milestone, _, err := e.Client().GL().Milestones.CreateMilestone(project.ID,
		&gl.CreateMilestoneOptions{Title: new(e.Name("milestone"))}, gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("creating a milestone in %s: %v", project.Path, err)
	}

	parent := harness.Do[workitems.GetOutput](s, actionWorkItemCreate,
		withParams(params, map[string]any{"work_item_type_id": issueType, "title": e.Name("parent")}))
	child := harness.Do[workitems.GetOutput](s, actionWorkItemCreate, withParams(params, map[string]any{
		"work_item_type_id": taskType, "title": e.Name("child"),
		"parent_id": parent.WorkItem.ID, "milestone_id": milestone.ID, "due_date": "2026-12-31",
	}))
	if child.WorkItem.Parent == nil || child.WorkItem.MilestoneID != milestone.ID || child.WorkItem.DueDate == "" {
		e.T.Fatalf("work_item_create answered %+v, want the Task under #%d with milestone %d and a due date",
			child.WorkItem, parent.WorkItem.IID, milestone.ID)
	}
	item := withParams(params, map[string]any{"work_item_iid": child.WorkItem.IID})

	// Taking a work item out of its parent is asked about, so the first call
	// is refused with the question and the second carries the confirmation a
	// caller sends once the user approves.
	removal := map[string]any{"parent_id": 0, "milestone_id": 0, "due_date": ""}
	unconfirmed := harness.ExpectToolError(s, actionWorkItemUpdate, withParams(item, removal), "confirm=true")
	assertMentions(e, "the unconfirmed removal of the Task's parent", unconfirmed, "out of its parent")
	cleared := harness.Do[workitems.GetOutput](s, actionWorkItemUpdate,
		withParams(item, map[string]any{"parent_id": 0, "milestone_id": 0, "due_date": "", "confirm": true}))
	assertWorkItemCleared(e, "work_item_update", cleared.WorkItem)
	assertWorkItemCleared(e, "work_item_get", harness.Do[workitems.GetOutput](s, actionWorkItemGet, item).WorkItem)
}

// assertWorkItemCleared holds a work item to having no parent, milestone or
// due date, naming the action whose answer it read.
func assertWorkItemCleared(e *harness.Env, action string, item workitems.WorkItemItem) {
	e.T.Helper()
	if item.Parent != nil {
		e.T.Errorf("%s answered the Task still under %+v, want no parent", action, *item.Parent)
	}
	if item.MilestoneID != 0 {
		e.T.Errorf("%s answered the Task still in milestone %d, want none", action, item.MilestoneID)
	}
	if item.DueDate != "" {
		e.T.Errorf("%s answered the Task still due %s, want no due date", action, item.DueDate)
	}
}

// TestWorkItems_Update_WidgetsClientGoHasNoFieldFor sends the inputs this
// server adds to the mutation client-go builds, on every surface: one update
// with confidentiality, the lock on comments, an estimate and time spent, and
// one with a reaction. The answer selects none but the first, so the rest are read back
// through the REST API, which shows the issue the work item is.
func TestWorkItems_Update_WidgetsClientGoHasNoFieldFor(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("wiwidgets"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		issue := fixture.NewIssue(e, project, e.Name("item"))
		params := map[string]any{
			"full_path": project.Path, "work_item_iid": issue.IID,
			"confidential": true, "discussion_locked": true, "subscribed": true,
			"time_estimate": "3h", "timelog": map[string]any{"time_spent": "1h 30m", "summary": "first pass"},
		}

		updated := harness.Do[workitems.GetOutput](s, actionWorkItemUpdate, params)
		if !updated.WorkItem.Confidential {
			e.T.Errorf("work_item_update answered %+v, want a confidential work item", updated.WorkItem)
		}
		// GitLab 19.7.0 answers 500 to a thumbs up sent with a change to the
		// item's own fields, so it goes alone, as the input says.
		reacted := harness.Do[workitems.GetOutput](s, actionWorkItemUpdate, map[string]any{
			"full_path": project.Path, "work_item_iid": issue.IID,
			"award_emoji": map[string]any{"action": "ADD", "name": "thumbsup"},
		})
		if reacted.WorkItem.IID != issue.IID || !reacted.WorkItem.Confidential {
			e.T.Errorf("the reaction answered %+v, want work item #%d still confidential", reacted.WorkItem, issue.IID)
		}
		read, _, err := e.Client().GL().Issues.GetIssue(project.ID, issue.IID, gl.WithContext(e.Ctx))
		if err != nil {
			e.T.Fatalf("reading issue #%d back: %v", issue.IID, err)
		}
		if !read.DiscussionLocked || !read.Subscribed || read.Upvotes != 1 {
			e.T.Errorf("the issue reads locked %t, subscribed %t, %d upvotes, want locked and subscribed with one", read.DiscussionLocked, read.Subscribed, read.Upvotes)
		}
		if read.TimeStats == nil || read.TimeStats.TimeEstimate != 3*60*60 || read.TimeStats.TotalTimeSpent != 90*60 {
			e.T.Errorf("the issue reads the time %+v, want 3h estimated and 1h 30m spent", read.TimeStats)
		}
	})
}

// TestWorkItems_Get_IncludesEachWidgetClientGoLeavesOut reads one issue on
// every surface naming each widget client-go's query leaves out, one at a
// time, so that a selection this GitLab refuses is told by the widget it is
// for. The time tracking of an issue every edition has, and a severity no
// issue has, are held to what they answer.
//
// The widgets of a tier the instance does not have are left out, since the
// server refuses them before it asks. TestWorkItemReads_PaidNamesOnTheFreeTier
// in the ce package holds that refusal.
func TestWorkItems_Get_IncludesEachWidgetClientGoLeavesOut(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("wiinclude"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		issue := fixture.NewIssue(e, project, e.Name("item"))
		params := map[string]any{"full_path": project.Path, "work_item_iid": issue.IID}

		for _, widget := range workItemWidgetsOf(e.Runtime().Tier) {
			e.Run(widget, func(e *harness.Env) {
				read := harness.Do[workitems.ReadOutput](s.In(e), actionWorkItemGet, withParams(params, map[string]any{"include": []string{widget}}))
				if read.WorkItem.IID != issue.IID || read.Features == nil {
					e.T.Fatalf("work_item_get answered #%d with features %+v, want #%d and its features", read.WorkItem.IID, read.Features, issue.IID)
				}
				if widget == "time_tracking" && read.Features.TimeTracking == nil {
					e.T.Error("the issue has no time tracking, want it")
				}
				if widget == "severity" && read.Features.Severity != nil {
					e.T.Errorf("the issue has the severity %+v, want none outside an incident", read.Features.Severity)
				}
			})
		}
	})
}

// workItemWidgetsOf are the widgets a read can include on an instance of the
// tier, by the tier each one's field of [toolutil.WorkItemFeatures] is tagged
// with, which is what the server offers them by.
func workItemWidgetsOf(tier edition.Tier) []string {
	names := toolutil.WorkItemFeatureNames()
	features := reflect.TypeFor[toolutil.WorkItemFeatures]()
	kept := names[:0]
	for i, name := range names {
		// A field with no tag reads as Free, which every instance has.
		if needs, _ := edition.ParseTier(features.Field(i).Tag.Get("tier")); tier.AtLeast(needs) {
			kept = append(kept, name)
		}
	}
	return kept
}

// labeledItems is a project with two issues, the first of them labeled.
type labeledItems struct {
	project          fixture.Project
	label            fixture.Label
	labeled, labless fixture.Issue
}

// TestWorkItems_List_FiltersClientGoHasNoFieldFor lists a project of two
// issues through the filters this server adds to the document client-go
// builds, on every surface: excluding a label, asking for any of several,
// asking for items with no parent and counting dates from today. The list
// selects nothing licensed, so it runs whole on Community Edition too.
func TestWorkItems_List_FiltersClientGoHasNoFieldFor(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) labeledItems {
		project := fixture.NewProject(e, fixture.WithNamePrefix("workitemfilters"))
		items := labeledItems{
			project: project, label: fixture.NewLabel(e, project, "filtered"),
			labeled: fixture.NewIssue(e, project, e.Name("labeled")), labless: fixture.NewIssue(e, project, e.Name("labless")),
		}
		labelIssue(e, project, items.labeled, []string{items.label.Name})
		return items
	}, func(e *harness.Env, surface harness.Surface, items labeledItems) {
		s := e.On(surface)
		both := []int64{items.labeled.IID, items.labless.IID}
		yesterday := map[string]any{"amount": int64(-1), "unit": "DAY"}
		// sequential: one session asks one list after another, and each answer is named in its own failure.
		for _, asked := range []struct {
			filter map[string]any
			want   []int64
		}{
			{map[string]any{"not_label_name": []string{items.label.Name}}, []int64{items.labless.IID}},
			{map[string]any{"or_label_names": []string{items.label.Name, "no such label"}}, []int64{items.labeled.IID}},
			{map[string]any{"parent_wildcard_id": "NONE"}, both},
			{map[string]any{"relative_date_filters": map[string]any{"created_after": yesterday}}, both},
			{map[string]any{"relative_date_filters": map[string]any{"created_before": yesterday}}, nil},
		} {
			listed := harness.Do[workitems.ListOutput](s, actionWorkItemList, withParams(map[string]any{"full_path": items.project.Path}, asked.filter))
			var got []int64
			for _, item := range listed.WorkItems {
				got = append(got, item.IID)
			}
			slices.Sort(got)
			if !slices.Equal(got, asked.want) {
				e.T.Errorf("work_item_list with %v answered %v, want %v", asked.filter, got, asked.want)
			}
		}
	})
}

// assertWorkItemListed lists the project's work items by title and fails the
// test when the one with the given iid is not among them.
func assertWorkItemListed(e *harness.Env, s *harness.Session, params map[string]any, title string, iid int64) {
	e.T.Helper()
	listed := harness.Do[workitems.ListOutput](s, actionWorkItemList, withParams(params, map[string]any{"search": title, "first": int64(5)}))
	for _, listedItem := range listed.WorkItems {
		if listedItem.IID == iid {
			return
		}
	}
	e.T.Errorf("the listing by %q does not hold item #%d: %+v", title, iid, listed.WorkItems)
}
