// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// issues_test.go covers the licensed reads of the issue group: an issue's
// weight events, listed and read one at a time, the iterations of a project
// and of its group, and an issue's iteration events; the licensed writes
// beside them, a work item update removing the iteration and the health
// status; the issue counts of two assignees; and the metric images of an
// incident, uploaded, listed, updated and deleted.
//
// Every one of them stands on state GitLab records asynchronously, so the
// first read of each waits; and the iteration reads stand on a fixture
// GitLab offers no REST API to build, which the fixture library makes over
// GraphQL. These are the reads the old suite kept behind an enterprise
// guard in its Community issue file, where they never ran.

package ee

import (
	"strconv"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupiterations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issues"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issuestatistics"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/iterationdata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projectiterations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/resourceevents"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitems"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The resource event waits: GitLab records an event a moment after the
// change, and a loaded Docker instance takes longer.
const (
	resourceEventInterval = 2 * time.Second
	resourceEventWait     = 60 * time.Second
)

// The two weights the fixture issue is given, so at least two events are
// recorded whether or not GitLab records one for the first assignment.
const (
	firstWeight = int64(3)
	finalWeight = int64(5)
)

// weightFixture is a project with an issue whose weight was changed twice.
type weightFixture struct {
	project fixture.Project
	issue   fixture.Issue
}

// buildWeightFixture creates the project and the issue and changes the
// weight twice through client-go.
func buildWeightFixture(e *harness.Env) weightFixture {
	project := fixture.NewProject(e, fixture.WithNamePrefix("weight"))
	issue := fixture.NewIssue(e, project, "weight events fixture")
	for _, weight := range []int64{firstWeight, finalWeight} {
		if _, _, err := e.Client().GL().Issues.UpdateIssue(project.ID, issue.IID, &gl.UpdateIssueOptions{Weight: new(weight)}, gl.WithContext(e.Ctx)); err != nil {
			e.T.Fatalf("setting the weight of issue #%d to %d: %v", issue.IID, weight, err)
		}
	}
	return weightFixture{project: project, issue: issue}
}

// TestIssueWeightEvents_TwoChanges_ListTheFinalWeight lists the weight
// events of the fixture issue on every surface, waiting for GitLab to
// record them, and checks that the final weight is among them.
//
// Replaces: TestMeta_IssueWeightEvents
func TestIssueWeightEvents_TwoChanges_ListTheFinalWeight(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildWeightFixture, func(e *harness.Env, surface harness.Surface, f weightFixture) {
		s := e.On(surface)

		// The events are written asynchronously and one at a time, so the
		// wait is for the final weight to appear, not for the first event:
		// a listing that holds only the first change is still on its way.
		events := harness.Eventually(s, actionIssueWeightEventList,
			map[string]any{"project_id": f.project.IDParam(), "issue_iid": f.issue.IID}, resourceEventInterval, resourceEventWait,
			func(out resourceevents.ListWeightEventsOutput) bool {
				for _, event := range out.Events {
					if event.Weight != nil && *event.Weight == finalWeight {
						return true
					}
				}
				return false
			})
		var final resourceevents.WeightEventOutput
		for _, event := range events.Events {
			if event.ID == 0 {
				e.T.Errorf("a weight event has no ID: %+v", event)
			}
			if event.Weight != nil && *event.Weight == finalWeight {
				final = event
			}
		}

		// The event the listing named is read back alone, with the weight
		// it set and the issue it belongs to.
		read := harness.Do[resourceevents.WeightEventOutput](s, actionIssueWeightEventGet, map[string]any{
			"project_id": f.project.IDParam(), "issue_iid": f.issue.IID, "weight_event_id": final.ID,
		})
		if read.ID != final.ID || read.Weight == nil || *read.Weight != finalWeight || read.IssueID != f.issue.ID {
			e.T.Errorf("weight event get answered %+v, want event %d setting weight %d on issue %d", read, final.ID, finalWeight, f.issue.ID)
		}
	})
}

// assigneeFixture is a group with one project that holds two issues: one
// assigned to both users, one to the second user alone.
type assigneeFixture struct {
	group   fixture.Group
	project fixture.Project
	first   fixture.User
	second  fixture.User
}

// buildAssigneeFixture creates the two users as members of the project and
// the two issues, and checks that GitLab kept every assignee it was given. It
// waits until both users read the project before it names them: a membership
// grants that through a background job, and until the job has run GitLab drops
// an assignee as one who cannot read the issue.
func buildAssigneeFixture(e *harness.Env) assigneeFixture {
	group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("statassignee"))
	f := assigneeFixture{
		group:   group,
		project: fixture.NewProject(e, fixture.WithNamePrefix("statassignee"), fixture.InGroup(group)),
		first:   fixture.NewUser(e, "statfirst"),
		second:  fixture.NewUser(e, "statsecond"),
	}
	fixture.AddProjectMember(e, f.project, f.first, gl.DeveloperPermissions)
	fixture.AddProjectMember(e, f.project, f.second, gl.DeveloperPermissions)
	fixture.AwaitProjectAccess(e, f.first, f.project)
	fixture.AwaitProjectAccess(e, f.second, f.project)
	for _, assignees := range [][]int64{{f.first.ID, f.second.ID}, {f.second.ID}} {
		created, _, err := e.Client().GL().Issues.CreateIssue(f.project.ID, &gl.CreateIssueOptions{
			Title: new(e.Name("statassignee")), AssigneeIDs: &assignees,
		}, gl.WithContext(e.Ctx))
		if err != nil {
			e.T.Fatalf("creating an issue assigned to %v: %v", assignees, err)
		}
		if len(created.Assignees) != len(assignees) {
			e.T.Fatalf("issue #%d kept %d assignees, want %d", created.IID, len(created.Assignees), len(assignees))
		}
	}
	return f
}

// TestIssueStatistics_SeveralAssignees_CountTheIssuesOfAllOfThem counts, at
// the three scopes on every surface, the issues of each user and the issues
// of both. The second user is assigned two issues and the pair one, so a
// request GitLab reads only the last name of counts two for the pair.
func TestIssueStatistics_SeveralAssignees_CountTheIssuesOfAllOfThem(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, buildAssigneeFixture, func(e *harness.Env, surface harness.Surface, f assigneeFixture) {
		s := e.On(surface)
		for _, read := range []struct {
			action harness.ActionID
			scope  map[string]any
		}{
			{action: actionIssueStatisticsGetProject, scope: map[string]any{"project_id": f.project.IDParam()}},
			{action: actionIssueStatisticsGetGroup, scope: map[string]any{"group_id": f.group.IDParam()}},
			{action: actionIssueStatisticsGet, scope: map[string]any{"scope": "created_by_me"}},
		} {
			for _, count := range []struct {
				name      string
				usernames []string
				want      int64
			}{
				{name: "first user", usernames: []string{f.first.Username}, want: 1},
				{name: "second user", usernames: []string{f.second.Username}, want: 2},
				{name: "both users", usernames: []string{f.first.Username, f.second.Username}, want: 1},
			} {
				e.Run(string(read.action)+" "+count.name, func(e *harness.Env) {
					got := harness.Do[issuestatistics.StatisticsOutput](s.In(e), read.action,
						withParams(read.scope, map[string]any{"assignee_username": count.usernames}))
					if got.Statistics.Counts.All != count.want {
						e.T.Errorf("%s for %v counted %+v, want %d issues", read.action, count.usernames, got.Statistics.Counts, count.want)
					}
				})
			}
		}
	})
}

// newIncident creates an issue of type incident in the project, the only
// issue type GitLab lets carry metric images.
func newIncident(e *harness.Env, project fixture.Project, title string) fixture.Issue {
	e.T.Helper()
	created, _, err := e.Client().GL().Issues.CreateIssue(project.ID, &gl.CreateIssueOptions{
		Title: new(title), IssueType: new("incident"),
	}, gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("creating an incident in project %d: %v", project.ID, err)
	}
	return fixture.Issue{IID: created.IID, ID: created.ID, Title: created.Title}
}

// TestIncidentMetricImages_Lifecycle_UploadListUpdateDelete creates an
// incident of its own on every surface and walks its metric images: uploads
// one with a link and a caption, finds it in the listing, changes the
// caption, deletes it and reads the listing empty again.
func TestIncidentMetricImages_Lifecycle_UploadListUpdateDelete(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("metricimg"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		incident := newIncident(e, project, e.Name("metricimg"))
		base := map[string]any{"project_id": project.IDParam(), "issue_iid": incident.IID}

		uploaded := harness.Do[issues.MetricImageOutput](s, actionIssueMetricImageUpload, withParams(base, map[string]any{
			"content_base64": fixture.PNGBase64(e), "filename": "e2e-metric.png",
			"url": "https://e2e-test.example.com/dashboard", "url_text": "e2e dashboard",
		}))
		if uploaded.ID == 0 || uploaded.Filename != "e2e-metric.png" || uploaded.URLText != "e2e dashboard" {
			e.T.Fatalf("metric_image_upload answered %+v, want an image named e2e-metric.png with its caption", uploaded)
		}
		image := withParams(base, map[string]any{"metric_image_id": uploaded.ID})

		listed := harness.Do[issues.MetricImageListOutput](s, actionIssueMetricImageList, base)
		if len(listed.Images) != 1 || listed.Images[0].ID != uploaded.ID {
			e.T.Errorf("metric_image_list answered %+v, want the uploaded image %d alone", listed.Images, uploaded.ID)
		}

		updated := harness.Do[issues.MetricImageOutput](s, actionIssueMetricImageUpdate, withParams(image, map[string]any{"url_text": "e2e dashboard updated"}))
		if updated.ID != uploaded.ID || updated.URLText != "e2e dashboard updated" || updated.URL != "https://e2e-test.example.com/dashboard" {
			e.T.Errorf("metric_image_update answered %+v, want image %d with the new caption and its link kept", updated, uploaded.ID)
		}

		harness.DoVoid(s, actionIssueMetricImageDelete, image)
		after := harness.Do[issues.MetricImageListOutput](s, actionIssueMetricImageList, base)
		if len(after.Images) != 0 {
			e.T.Errorf("metric_image_list after the delete answered %+v, want no image", after.Images)
		}
	})
}

// TestIssue_Update_WeightZeroIsAWeight gives an issue of its own on every
// surface a weight of 3 through the update action, then sends a weight of 0
// as the only change and reads 0 back. The weight was a plain integer behind
// a "> 0" guard, so 0 sent an empty body, which GitLab refuses with "at least
// one parameter must be provided", and beside other fields it was dropped in
// silence (issue 1297).
func TestIssue_Update_WeightZeroIsAWeight(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("weightzero"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		issue := fixture.NewIssue(e, project, e.Name("weightzero"))
		params := map[string]any{"project_id": project.IDParam(), "issue_iid": issue.IID}

		set := harness.Do[issues.Output](s, actionIssueUpdate, withParams(params, map[string]any{"weight": 3}))
		if !weightIs(set.Weight, 3) {
			e.T.Fatalf("issue update answered weight %s, want 3 before the zero", weightText(set.Weight))
		}
		// The answer publishes 0 as a weight: the output used to read GitLab's
		// 0 as no weight at all and leave the key out (issue 1390).
		zeroed := harness.Do[issues.Output](s, actionIssueUpdate, withParams(params, map[string]any{"weight": 0}))
		read := harness.Do[issues.Output](s, actionIssueGet, params)
		if !weightIs(zeroed.Weight, 0) || !weightIs(read.Weight, 0) {
			e.T.Errorf("after a weight of 0 the update answered %s and the read %s, want 0",
				weightText(zeroed.Weight), weightText(read.Weight))
		}
	})
}

// TestIssue_Update_WeightNullRemovesTheWeight gives an issue of its own on
// every surface a weight of 3, then sends the weight as null, as the schema
// has always offered, and reads back an issue with no weight, on the answer
// and on a fresh read. The handler read null as a weight left out, so the
// update went out without it and the weight stayed (issue 1390); GitLab
// removes a weight only for {"weight": null} (measured on 19.5.0-ee).
func TestIssue_Update_WeightNullRemovesTheWeight(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("weightnull"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		issue := fixture.NewIssue(e, project, e.Name("weightnull"))
		params := map[string]any{"project_id": project.IDParam(), "issue_iid": issue.IID}

		set := harness.Do[issues.Output](s, actionIssueUpdate, withParams(params, map[string]any{"weight": 3}))
		if !weightIs(set.Weight, 3) {
			e.T.Fatalf("issue update answered weight %s, want 3 before the removal", weightText(set.Weight))
		}
		removed := harness.Do[issues.Output](s, actionIssueUpdate, withParams(params, map[string]any{"weight": nil}))
		read := harness.Do[issues.Output](s, actionIssueGet, params)
		if removed.Weight != nil || read.Weight != nil {
			e.T.Errorf("after a null weight the update answered %s and the read %s, want no weight",
				weightText(removed.Weight), weightText(read.Weight))
		}
	})
}

// TestWorkItems_Update_WeightNullRemovesTheWeight gives an issue of its own
// on every surface a weight of 4 through the work item update, sends 0 and
// reads a weight of 0, then sends null and reads no weight. client-go's
// weight widget drops a nil weight, and GitLab refuses a widget without the
// key, so null reaches GitLab only through the request option that writes
// weightWidget {weight: null} (issue 1390).
func TestWorkItems_Update_WeightNullRemovesTheWeight(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("wiweight"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		issue := fixture.NewIssue(e, project, e.Name("wiweight"))
		item := map[string]any{"full_path": project.Path, "work_item_iid": issue.IID}

		set := harness.Do[workitems.GetOutput](s, actionWorkItemUpdate, withParams(item, map[string]any{"weight": 4}))
		if !weightIs(set.WorkItem.Weight, 4) {
			e.T.Fatalf("work_item_update answered weight %s, want 4", weightText(set.WorkItem.Weight))
		}
		zeroed := harness.Do[workitems.GetOutput](s, actionWorkItemUpdate, withParams(item, map[string]any{"weight": 0}))
		if !weightIs(zeroed.WorkItem.Weight, 0) {
			e.T.Errorf("work_item_update answered weight %s for 0, want the weight 0", weightText(zeroed.WorkItem.Weight))
		}
		removed := harness.Do[workitems.GetOutput](s, actionWorkItemUpdate, withParams(item, map[string]any{"weight": nil}))
		if removed.WorkItem.Weight != nil {
			e.T.Errorf("work_item_update answered weight %s for null, want no weight", weightText(removed.WorkItem.Weight))
		}
	})
}

// The names two of the statuses every namespace starts with have, the second
// written as GitLab does not, since it matches a name whatever its case.
const (
	statusInProgress      = "In progress"
	statusInProgressLower = "in progress"
)

// TestWorkItems_StatusName_SetsTheStatusByItsName creates a work item with a
// status given by name and moves another to it on every surface, which
// client-go can only do by the status ID, and holds an unknown name to
// GitLab's refusal and a name beside a status to this server's. The project
// is in a group, since GitLab offers no status in a personal namespace.
func TestWorkItems_StatusName_SetsTheStatusByItsName(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("wistatus"), fixture.InGroup(fixture.NewGroup(e)))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		params := map[string]any{"full_path": project.Path}
		created := harness.Do[workitems.GetOutput](s, actionWorkItemCreate, withParams(params, map[string]any{
			"work_item_type_id": string(gl.WorkItemTypeIssue), "title": e.Name("wistatus"), "status_name": statusInProgressLower,
		}))
		if created.WorkItem.Status != statusInProgress {
			e.T.Errorf("work_item_create answered the status %q, want %q", created.WorkItem.Status, statusInProgress)
		}

		issue := fixture.NewIssue(e, project, e.Name("wistatus"))
		item := withParams(params, map[string]any{"work_item_iid": issue.IID})
		moved := harness.Do[workitems.GetOutput](s, actionWorkItemUpdate, withParams(item, map[string]any{"status_name": statusInProgress}))
		if moved.WorkItem.Status != statusInProgress {
			e.T.Errorf("work_item_update answered the status %q, want %q", moved.WorkItem.Status, statusInProgress)
		}
		both := harness.ExpectToolError(s, actionWorkItemUpdate,
			withParams(item, map[string]any{"status": "DONE", "status_name": statusInProgress}), "status_name")
		e.T.Logf("the status beside its name was refused: %s", firstLine(both))
		unknown := harness.ExpectToolError(s, actionWorkItemUpdate, withParams(item, map[string]any{"status_name": "no such status"}), "")
		e.T.Logf("the unknown status name was refused: %s", firstLine(unknown))
	})
}

// TestWorkItems_Update_StaleLockVersion_IsRefused retitles an issue of its
// own on every surface with the lock_version the read answered, then sends
// the same version again: GitLab 19.7 refuses the second title, and the read
// after it still shows the first.
func TestWorkItems_Update_StaleLockVersion_IsRefused(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.GitLabAtLeast(19, 7)))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("wilock"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		issue := fixture.NewIssue(e, project, e.Name("wilock"))
		item := map[string]any{"full_path": project.Path, "work_item_iid": issue.IID}

		read := harness.Do[workitems.GetOutput](s, actionWorkItemGet, item).WorkItem
		if read.LockVersion == nil {
			e.T.Fatalf("work_item_get answered %+v, want its lock_version", read)
		}
		first := harness.Do[workitems.GetOutput](s, actionWorkItemUpdate,
			withParams(item, map[string]any{"title": "first retitle", "lock_version": *read.LockVersion})).WorkItem
		if first.Title != "first retitle" || first.LockVersion == nil || *first.LockVersion == *read.LockVersion {
			e.T.Errorf("work_item_update answered %+v, want the new title and a later lock_version than %d", first, *read.LockVersion)
		}
		stale := harness.ExpectToolError(s, actionWorkItemUpdate,
			withParams(item, map[string]any{"title": "second retitle", "lock_version": *read.LockVersion}), "retry with the lock_version it returns")
		e.T.Logf("the stale lock_version was refused: %s", firstLine(stale))
		if kept := harness.Do[workitems.GetOutput](s, actionWorkItemGet, item).WorkItem; kept.Title != "first retitle" {
			e.T.Errorf("work_item_get answered the title %q after the refused retitle, want the first", kept.Title)
		}
	})
}

// weightIs reports whether a published weight is present and equal to want.
func weightIs(weight *int64, want int64) bool {
	return weight != nil && *weight == want
}

// weightText renders a published weight for a failure message, telling no
// weight from a weight of 0.
func weightText(weight *int64) string {
	if weight == nil {
		return "none"
	}
	return strconv.FormatInt(*weight, 10)
}

// iterationFixture is a group with one iteration, a project in the group,
// and an issue of that project put into the iteration.
type iterationFixture struct {
	group     fixture.Group
	iteration fixture.Iteration
	project   fixture.Project
	issue     fixture.Issue
}

// buildIterationFixture creates all four.
func buildIterationFixture(e *harness.Env) iterationFixture {
	group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("iter"))
	iteration := fixture.NewIteration(e, group)
	project := fixture.NewProject(e, fixture.WithNamePrefix("iter"), fixture.InGroup(group))
	issue := fixture.NewIssue(e, project, "iteration fixture")
	fixture.AssignIssueIteration(e, project, issue, iteration)
	return iterationFixture{group: group, iteration: iteration, project: project, issue: issue}
}

// TestIterations_GroupAndProject_ListAndRecordTheIssueEvent lists the
// iterations of the fixture's project and of its group on every surface,
// finding the one the fixture created, then lists the issue's iteration
// events and reads the first back.
//
// Replaces: TestMeta_IssuesDeep, TestMeta_ProjectIterations
func TestIterations_GroupAndProject_ListAndRecordTheIssueEvent(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildIterationFixture, func(e *harness.Env, surface harness.Surface, f iterationFixture) {
		s := e.On(surface)

		ofProject := harness.Do[projectiterations.ListOutput](s, actionIterationListProject, map[string]any{"project_id": f.project.IDParam(), "state": "all"})
		if !iterationListed(ofProject.Iterations, f.iteration.IID) {
			e.T.Errorf("the project's iterations do not hold %s: %+v", f.iteration, ofProject.Iterations)
		}
		ofGroup := harness.Do[groupiterations.ListOutput](s, actionIterationListGroup, map[string]any{"group_id": f.group.IDParam(), "state": "all"})
		if !iterationListed(ofGroup.Iterations, f.iteration.IID) {
			e.T.Errorf("the group's iterations do not hold %s: %+v", f.iteration, ofGroup.Iterations)
		}

		params := map[string]any{"project_id": f.project.IDParam(), "issue_iid": f.issue.IID}
		events := harness.Eventually(s, actionIssueIterationEventList, params, resourceEventInterval, resourceEventWait,
			func(out resourceevents.ListIterationEventsOutput) bool { return len(out.Events) > 0 })
		got := harness.Do[resourceevents.IterationEventOutput](s, actionIssueIterationEventGet,
			withParams(params, map[string]any{"iteration_event_id": events.Events[0].ID}))
		if got.ID != events.Events[0].ID {
			e.T.Errorf("event_issue_iteration_get answered event %d, want the listed %d", got.ID, events.Events[0].ID)
		}
	})
}

// TestWorkItems_Update_RemovesIterationAndHealthStatus puts the fixture's
// issue in the fixture's iteration and gives it a health status on every
// surface, then removes both in one work item update, 0 for the iteration and
// clear_health_status for the health status, and holds the answer to neither
// (issue 1303). The health status "" that used to remove it is refused, by
// the served enum where a surface validates one and by the handler, which
// names the flag, where none does, since the enum may list no empty string
// (issue 1508).
// The issue is put back in the iteration at the start of each surface,
// because the surface before it removed it and the fixture is built once.
//
// Before the fix 0 reached GitLab as gid://gitlab/Iteration/0, refused as
// "No object found", and "" sent nothing, so the health status stayed.
func TestWorkItems_Update_RemovesIterationAndHealthStatus(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildIterationFixture, func(e *harness.Env, surface harness.Surface, f iterationFixture) {
		s := e.On(surface)
		fixture.AssignIssueIteration(e, f.project, f.issue, f.iteration)
		item := map[string]any{"full_path": f.project.Path, "work_item_iid": f.issue.IID}

		rated := harness.Do[workitems.GetOutput](s, actionWorkItemUpdate, withParams(item, map[string]any{"health_status": "atRisk"}))
		if rated.WorkItem.HealthStatus != "atRisk" || rated.WorkItem.IterationID == 0 {
			e.T.Fatalf("work_item_update answered health %q and iteration %d, want atRisk in the fixture's %s",
				rated.WorkItem.HealthStatus, rated.WorkItem.IterationID, f.iteration)
		}

		empty := harness.ExpectToolError(s, actionWorkItemUpdate,
			withParams(item, map[string]any{"health_status": ""}), "health_status")
		e.T.Logf("the empty health status was refused: %s", firstLine(empty))

		cleared := harness.Do[workitems.GetOutput](s, actionWorkItemUpdate,
			withParams(item, map[string]any{"iteration_id": 0, "clear_health_status": true}))
		if cleared.WorkItem.IterationID != 0 {
			e.T.Errorf("work_item_update answered the issue still in iteration %d, want none", cleared.WorkItem.IterationID)
		}
		if cleared.WorkItem.HealthStatus != "" {
			e.T.Errorf("work_item_update answered the health status %q, want none", cleared.WorkItem.HealthStatus)
		}
	})
}

// iterationListed reports whether an iteration listing holds one by iid.
// Both listings alias the one iteration shape, so both are read through it.
func iterationListed(iterations []iterationdata.Output, iid int64) bool {
	for _, iteration := range iterations {
		if iteration.IID == iid {
			return true
		}
	}
	return false
}
