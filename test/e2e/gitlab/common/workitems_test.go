// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// workitems_test.go covers the Free half of the issue tool's work items:
// the type listing that says what a project may hold, and the lifecycle of
// one work item of the Issue type. The old suite kept the lifecycle in its
// Enterprise half, and on a Community image it still cannot run whole, for a
// reason that is client-go's rather than GitLab's: the SDK's get, create and
// update documents select five licensed widgets that Community Edition's
// schema does not define. The lifecycle used to skip there, which held nothing at all; it now runs what
// Community Edition does today and pins the refusal of the other three, so the
// day a client-go release carrying the fix is taken here, that assertion fails
// and says to run the whole lifecycle on Community Edition again.

package common

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitems"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// issueTypeName is the name of the work item type every project holds.
const issueTypeName = "Issue"

// communitySchemaRefusal is the stable part of what a Community Edition
// instance answers a work item document selecting a licensed widget with:
// graphql-ruby's wording for a field the schema does not define, on the type
// the widgets hang off. What surrounds it (the operation client-go names, the
// class this server gives the error, the elapsed time) is left out on purpose.
const communitySchemaRefusal = "doesn't exist on type 'WorkItemFeatures'"

// communityMissingWidgets are the five widgets client-go's get, create and
// update documents select that Community Edition's schema does not define,
// each named in the refusal as GitLab names it.
var communityMissingWidgets = []string{"color", "healthStatus", "iteration", "status", "weight"}

// gitLabMaxValidationErrors is how many validation errors GitLab reports for
// one document before it stops (`validate_max_errors 5` in
// app/graphql/gitlab_schema.rb, read at 19.4.1). The five widgets fill it
// exactly, so a sixth licensed field client-go started selecting would push
// one of them out of the refusal while client-go still selects it, and the
// assertion has to say so rather than report the widget gone.
const gitLabMaxValidationErrors = 5

// communityRefusedField reads each field a Community Edition refusal names,
// in graphql-ruby's wording.
var communityRefusedField = regexp.MustCompile(`Field '([^']+)' ` + regexp.QuoteMeta(communitySchemaRefusal))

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
// On a Community image it holds what that edition does today instead:
// [workItemLifecycleOnCommunity].
//
// Replaces: TestMeta_IssueWorkItems
func TestWorkItems_Lifecycle_IssueTypeCreateListGetUpdateDelete(t *testing.T) {
	e := harness.New(t)
	// The edition decides, not the tier: an Enterprise image carries the
	// widgets in its schema whether or not a license activates them, and a
	// Community image does not carry them at all.
	lifecycle := workItemLifecycle
	if !e.Runtime().Enterprise {
		lifecycle = workItemLifecycleOnCommunity
	}

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("workitems"))
	}, lifecycle)
}

// workItemLifecycle is the whole lifecycle, on an instance whose schema
// defines every widget client-go's documents select.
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

	updated := harness.Do[workitems.GetOutput](s, actionWorkItemUpdate, withParams(item, map[string]any{"title": "Updated " + title}))
	if updated.WorkItem.Title != "Updated "+title {
		e.T.Errorf("work_item_update answered the title %q, want the one just written", updated.WorkItem.Title)
	}

	harness.DoVoid(s, actionWorkItemDelete, item)
	refused := harness.Refused(s, actionWorkItemGet, item, harness.FailureNotFound)
	e.T.Logf("the read of the deleted work item was refused: %s", firstLine(refused))
}

// workItemLifecycleOnCommunity is the lifecycle as Community Edition runs it
// while client-go selects licensed widgets in its get, create and update
// documents.
//
// The create is refused, so the item the rest works on is an issue made
// through the REST API, which is a work item of the Issue type under the same
// iid. The listing and the delete select nothing licensed and are held to
// working; the read and the retitle are held to GitLab's refusal. The deletion
// is confirmed through the REST API, since the tool's own read is refused
// whether the item exists or not.
func workItemLifecycleOnCommunity(e *harness.Env, surface harness.Surface, project fixture.Project) {
	s := e.On(surface)
	params := map[string]any{"full_path": project.Path}
	typeID := lookUpIssueType(e, s, project)

	title := e.Name("item")
	assertCommunityWidgetRefusal(e, s, actionWorkItemCreate, withParams(params, map[string]any{"work_item_type_id": typeID, "title": title}))

	issue := fixture.NewIssue(e, project, title)
	item := withParams(params, map[string]any{"work_item_iid": issue.IID})
	assertWorkItemListed(e, s, params, title, issue.IID)
	assertCommunityWidgetRefusal(e, s, actionWorkItemGet, item)
	assertCommunityWidgetRefusal(e, s, actionWorkItemUpdate, withParams(item, map[string]any{"title": "Updated " + title}))

	harness.DoVoid(s, actionWorkItemDelete, item)
	_, _, err := e.Client().GL().Issues.GetIssue(project.ID, issue.IID, gl.WithContext(e.Ctx))
	if !errors.Is(err, gl.ErrNotFound) {
		e.T.Errorf("the issue behind work item #%d is still readable after work_item_delete answered: %v", issue.IID, err)
	}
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
//
// On a Community image the update document is refused whatever it carries,
// so it holds that refusal for the removal too:
// [workItemRemovalsOnCommunity].
func TestWorkItems_Update_RemovesParentMilestoneAndDueDate(t *testing.T) {
	e := harness.New(t)
	removals := workItemRemovals
	if !e.Runtime().Enterprise {
		removals = workItemRemovalsOnCommunity
	}

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("wiclear"))
	}, removals)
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

// workItemRemovalsOnCommunity holds the removal to the refusal Community
// Edition answers every work item update with while client-go's document
// selects licensed widgets, on an issue made through the REST API, which is a
// work item of the Issue type under the same iid.
func workItemRemovalsOnCommunity(e *harness.Env, surface harness.Surface, project fixture.Project) {
	issue := fixture.NewIssue(e, project, e.Name("item"))
	assertCommunityWidgetRefusal(e, e.On(surface), actionWorkItemUpdate, map[string]any{
		"full_path": project.Path, "work_item_iid": issue.IID, "milestone_id": 0, "due_date": "",
	})
}

// TestWorkItems_Update_WidgetsClientGoHasNoFieldFor sends one update with
// inputs this server adds to the mutation client-go builds, on every surface:
// confidentiality, the lock on comments, a reaction, an estimate and time
// spent. The answer selects none but the first, so the rest are read back
// through the REST API, which shows the issue the work item is.
//
// On a Community image the update document is refused whatever it carries, so
// it holds that refusal instead.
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
			"award_emoji":   map[string]any{"action": "ADD", "name": "thumbsup"},
			"time_estimate": "3h", "timelog": map[string]any{"time_spent": "1h 30m", "summary": "first pass"},
		}
		if !e.Runtime().Enterprise {
			assertCommunityWidgetRefusal(e, s, actionWorkItemUpdate, params)
			return
		}

		updated := harness.Do[workitems.GetOutput](s, actionWorkItemUpdate, params)
		if !updated.WorkItem.Confidential {
			e.T.Errorf("work_item_update answered %+v, want a confidential work item", updated.WorkItem)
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
// On a Community image the query is refused whatever it includes, so it holds
// that refusal instead.
func TestWorkItems_Get_IncludesEachWidgetClientGoLeavesOut(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("wiinclude"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		issue := fixture.NewIssue(e, project, e.Name("item"))
		params := map[string]any{"full_path": project.Path, "work_item_iid": issue.IID}
		if !e.Runtime().Enterprise {
			assertCommunityWidgetRefusal(e, s, actionWorkItemGet, withParams(params, map[string]any{"include": []string{"time_tracking"}}))
			return
		}

		for _, widget := range toolutil.WorkItemFeatureNames() {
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

// assertCommunityWidgetRefusal calls a work item action whose client-go
// document selects the licensed widgets, and holds the answer to GitLab's
// refusal of the fields its Community schema lacks.
//
// An answer is the news this is waiting for: the action now sends a document
// that selects only what Community Edition defines, so the whole lifecycle
// can run on Community Edition, and the failure says so. Taking the client-go
// release that carries the fix is not enough on its own, since it leaves the
// default selecting every field, and the maintainers decided that default
// stays Enterprise: the actions have to pass WorkItemDefaultListFields() on a
// Free instance.
func assertCommunityWidgetRefusal(e *harness.Env, s *harness.Session, id harness.ActionID, params map[string]any) {
	e.T.Helper()
	_, err := harness.Try[workitems.GetOutput](s, id, params)
	if err == nil {
		e.T.Fatalf("%s answered on Community Edition, where client-go's document selected five licensed widgets "+
			"its schema does not define. The action now sends a "+
			"selection Community Edition defines, WorkItemDefaultListFields() from a client-go release that "+
			"carries the fix, since the default stays Enterprise: run workItemLifecycle on Community Edition too, "+
			"and delete workItemLifecycleOnCommunity", id)
	}
	refusal := err.Error()
	if !strings.Contains(refusal, communitySchemaRefusal) {
		e.T.Fatalf("%s was refused, but not with GitLab's refusal of a field Community Edition's schema lacks (%q), "+
			"which is the refusal client-go's licensed widgets cause there: %s", id, communitySchemaRefusal, firstLine(refusal))
	}
	named := map[string]bool{}
	for _, match := range communityRefusedField.FindAllStringSubmatch(refusal, -1) {
		named[match[1]] = true
	}
	var unlisted []string
	for field := range named {
		if !slices.Contains(communityMissingWidgets, field) {
			unlisted = append(unlisted, field)
		}
	}
	slices.Sort(unlisted)
	if len(unlisted) > 0 {
		e.T.Errorf("%s was refused naming %s, which client-go's document now selects and "+
			"communityMissingWidgets does not list: add it there. GitLab "+
			"reports at most %d such errors, so a field past the five also pushes a listed one out of the refusal: %s",
			id, strings.Join(unlisted, ", "), gitLabMaxValidationErrors, firstLine(refusal))
	}
	for _, widget := range communityMissingWidgets {
		if named[widget] {
			continue
		}
		if len(named) >= gitLabMaxValidationErrors {
			e.T.Errorf("%s was refused without naming the %s widget, but the refusal already names %d fields, "+
				"which is all GitLab reports for one document, so client-go may still select it; the field that "+
				"took its place is the one to add to communityMissingWidgets: %s",
				id, widget, len(named), firstLine(refusal))
			continue
		}
		e.T.Errorf("%s was refused without naming the %s widget, one of the five communityMissingWidgets "+
			"lists, while GitLab had room to report it; if client-go "+
			"stopped selecting it, the list needs correcting: %s", id, widget, firstLine(refusal))
	}
}
