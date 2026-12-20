// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// workitemrelations_test.go covers what the work item REST API lists around
// a project's work item, and its children, through the server: the emoji
// reactions, the caller's to-do items, the linked items and resources, the
// branches named after it, the merge requests that close or mention it, its
// email participants, and the list and the reorder of its two task children,
// once per surface for the project scope and for the namespace scope, which
// names the same work item by the project's full path.
//
// GitLab serves the API behind the work_item_rest_api feature flag, off by
// default and read per caller, so the scenario pins it on for its length and
// puts it back. The pin waits out the flag cache once, which is why the
// whole family runs as one scenario rather than one per action.

package common

import (
	"fmt"
	"slices"
	"strconv"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemchildren"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemrelations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The values the fixture writes and the lists are expected to read back.
const (
	relationsZoomURL = "https://zoom.us/j/123456789"
	relationsEmail   = "e2e-participant@example.com"
)

// workItemRelationsFixture is a project issue with something in every list
// this family reads: an award, a to-do item, a linked issue, a Zoom link and
// an email participant, a branch named after it, a merge request that closes
// it, and two task children.
type workItemRelationsFixture struct {
	project  fixture.Project
	issue    fixture.Issue
	linked   fixture.Issue
	award    fixture.Award
	branch   string
	mrIID    int64
	children [2]int64
	// serviceDesk is whether GitLab reports the project's Service Desk as
	// enabled, which takes incoming email configured on the instance.
	serviceDesk bool
}

// relationScopes are the two ways the scenario names the issue: by the
// project, and by the project's full path as a namespace.
type relationScopes struct {
	project, namespace map[string]any
}

// scopes returns the parameters of the two scopes.
func (f workItemRelationsFixture) scopes() relationScopes {
	return relationScopes{
		project:   map[string]any{"project_id": f.project.IDParam(), "work_item_iid": f.issue.IID},
		namespace: map[string]any{"namespace_id": f.project.Path, "work_item_iid": f.issue.IID},
	}
}

// TestWorkItemRelations_ProjectAndNamespace_ListWhatSurroundsTheIssue pins
// the work item REST API on and, on every surface, reads every Free relation
// list and the children of one issue at the project and the namespace scope,
// and moves one child after the other at each, holding the order that
// results.
func TestWorkItemRelations_ProjectAndNamespace_ListWhatSurroundsTheIssue(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	if !fixture.FeatureDefined(e, flagWorkItemRESTAPI) {
		e.T.Logf("this GitLab does not define %s, so the work item REST API is not in this release", flagWorkItemRESTAPI)
		return
	}
	fixture.PinFeature(e, flagWorkItemRESTAPI, true)

	harness.SurfacesWith(e, newWorkItemRelationsFixture, func(e *harness.Env, surface harness.Surface, f workItemRelationsFixture) {
		s := e.On(surface)
		scopes := f.scopes()
		// Each half moves one child after the other and holds the order that
		// results, whichever order the other half left, so neither depends on
		// the other having run.
		for _, scope := range []struct {
			name               string
			params             map[string]any
			ids                relationActions
			childList, reorder harness.ActionID
			move, afterSibling int64
		}{
			{
				name: "project", params: scopes.project, ids: projectRelationActions,
				childList: actionWorkItemChildList, reorder: actionWorkItemChildReorder,
				move: f.children[1], afterSibling: f.children[0],
			},
			{
				name: "namespace", params: scopes.namespace, ids: namespaceRelationActions,
				childList: actionNamespaceWorkItemChildList, reorder: actionNamespaceWorkItemChildReorder,
				move: f.children[0], afterSibling: f.children[1],
			},
		} {
			e.Run(scope.name, func(e *harness.Env) {
				session := s.In(e)
				assertRelationLists(e, session, scope.ids, scope.params, f)
				assertChildren(e, session, scope.childList, scope.reorder, scope.params, f, scope.move, scope.afterSibling)
			})
		}
	})
}

// relationActions are the eight Free lists of one scope.
type relationActions struct {
	award, closing, todo, email, linkedItem, linkedResource, branch, related harness.ActionID
}

// projectRelationActions and namespaceRelationActions are the two scopes'.
var (
	projectRelationActions = relationActions{
		award: actionWorkItemAwardEmojiList, closing: actionWorkItemClosingMRList, todo: actionWorkItemTodoList,
		email: actionWorkItemEmailParticipantList, linkedItem: actionWorkItemLinkedItemList,
		linkedResource: actionWorkItemLinkedResourceList, branch: actionWorkItemRelatedBranchList, related: actionWorkItemRelatedMRList,
	}
	namespaceRelationActions = relationActions{
		award: actionNamespaceWorkItemAwardEmojiList, closing: actionNamespaceWorkItemClosingMRList, todo: actionNamespaceWorkItemTodoList,
		email: actionNamespaceWorkItemEmailParticipantList, linkedItem: actionNamespaceWorkItemLinkedItemList,
		linkedResource: actionNamespaceWorkItemLinkedResourceList, branch: actionNamespaceWorkItemRelatedBranchList, related: actionNamespaceWorkItemRelatedMRList,
	}
)

// newWorkItemRelationsFixture builds the issue and everything around it.
// The links GitLab records in a background job, the closing merge request
// and the mention among them, are waited for by the lists that read them.
func newWorkItemRelationsFixture(e *harness.Env) workItemRelationsFixture {
	e.T.Helper()
	project := fixture.NewProject(e, fixture.WithNamePrefix("wirelations"))
	issue := fixture.NewIssue(e, project, e.Name("relations"))
	linked := fixture.NewIssue(e, project, e.Name("linked"))
	f := workItemRelationsFixture{project: project, issue: issue, linked: linked}
	gitlab := e.Client().GL()

	if _, _, err := gitlab.IssueLinks.CreateIssueLink(project.ID, issue.IID, &gl.CreateIssueLinkOptions{
		TargetProjectID: new(project.IDParam()), TargetIssueIID: new(strconv.FormatInt(linked.IID, 10)), LinkType: new("relates_to"),
	}, gl.WithContext(e.Ctx)); err != nil {
		e.T.Fatalf("linking issue #%d to #%d: %v", issue.IID, linked.IID, err)
	}
	f.award = fixture.NewIssueAward(e, project, issue.IID)
	settings, _, settingsErr := gitlab.Projects.GetProject(project.ID, nil, gl.WithContext(e.Ctx))
	if settingsErr != nil {
		e.T.Fatalf("reading whether project %d has Service Desk enabled: %v", project.ID, settingsErr)
	}
	f.serviceDesk = settings.ServiceDeskEnabled
	if _, _, err := gitlab.Issues.CreateTodo(project.ID, issue.IID, gl.WithContext(e.Ctx)); err != nil {
		e.T.Fatalf("adding issue #%d to the to-do list: %v", issue.IID, err)
	}
	quickActions := "/zoom " + relationsZoomURL + "\n/add_email " + relationsEmail
	if _, _, err := gitlab.Notes.CreateIssueNote(project.ID, issue.IID, &gl.CreateIssueNoteOptions{Body: new(quickActions)}, gl.WithContext(e.Ctx)); err != nil {
		e.T.Fatalf("writing the quick actions on issue #%d: %v", issue.IID, err)
	}

	f.branch = fixture.NewBranch(e, project, fmt.Sprintf("%d-related", issue.IID)).Name
	source := fixture.NewBranch(e, project, "closes-"+strconv.FormatInt(issue.IID, 10)).Name
	fixture.CommitFile(e, project, source, "docs/closes.md", "# closes\n", "docs: add the file the merge request carries")
	mr, _, err := gitlab.MergeRequests.CreateMergeRequest(project.ID, &gl.CreateMergeRequestOptions{
		SourceBranch: new(source), TargetBranch: new(project.DefaultBranch),
		Title: new(e.Name("closes")), Description: new(fmt.Sprintf("Closes #%d", issue.IID)),
	}, gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("opening the merge request that closes issue #%d: %v", issue.IID, err)
	}
	f.mrIID = mr.IID

	// The tasks are created through a mutation of the fixture's own rather
	// than client-go's CreateWorkItem, whose document selects Premium
	// features (color, healthStatus, iteration, status, weight) that a CE
	// schema does not define, so CE refuses it whole.
	for i := range f.children {
		var envelope struct {
			Data struct {
				WorkItemCreate struct {
					WorkItem *struct {
						ID string `json:"id"`
					} `json:"workItem"`
					Errors []string `json:"errors"`
				} `json:"workItemCreate"`
			} `json:"data"`
		}
		_, createErr := gitlab.GraphQL.Do(gl.GraphQLQuery{
			Query: `mutation($path: ID!, $title: String!, $type: WorkItemsTypeID!, $parent: WorkItemID!) {
  workItemCreate(input: {namespacePath: $path, title: $title, workItemTypeId: $type, hierarchyWidget: {parentId: $parent}}) { workItem { id } errors }
}`,
			Variables: map[string]any{
				"path": project.Path, "title": e.Name(fmt.Sprintf("task%d", i)), "type": string(gl.WorkItemTypeTask),
				"parent": toolutil.FormatGID("WorkItem", issue.ID),
			},
		}, &envelope, gl.WithContext(e.Ctx))
		created := envelope.Data.WorkItemCreate
		if createErr != nil || len(created.Errors) != 0 || created.WorkItem == nil {
			e.T.Fatalf("creating task %d under issue #%d: %v %v", i, issue.IID, createErr, created.Errors)
		}
		_, id, parseErr := toolutil.ParseGID(created.WorkItem.ID)
		if parseErr != nil {
			e.T.Fatalf("reading the ID of task %d: %v", i, parseErr)
		}
		f.children[i] = id
	}
	return f
}

// assertRelationLists reads the eight Free lists of one scope and holds each
// to what the fixture put there.
func assertRelationLists(e *harness.Env, s *harness.Session, a relationActions, params map[string]any, f workItemRelationsFixture) {
	e.T.Helper()

	awards := harness.Do[workitemrelations.AwardEmojiListOutput](s, a.award, params)
	if !slices.ContainsFunc(awards.AwardEmoji, func(award workitemrelations.AwardEmojiOutput) bool { return award.ID == f.award.ID }) {
		e.T.Errorf("%s answered %+v, want the award %d", a.award, awards.AwardEmoji, f.award.ID)
	}

	todos := harness.Do[workitemrelations.TodoListOutput](s, a.todo, withParams(params, map[string]any{"state": "pending"}))
	if len(todos.Todos) == 0 {
		e.T.Errorf("%s answered no pending to-do item, want the one the fixture added", a.todo)
	}

	linked := harness.Do[workitemrelations.LinkedItemListOutput](s, a.linkedItem, withParams(params, map[string]any{"fields": []string{"state", "web_url"}}))
	if !slices.ContainsFunc(linked.LinkedItems, func(item workitemrelations.LinkedItemOutput) bool {
		return item.IID == f.linked.IID && item.LinkType == "relates_to" && item.State == "opened"
	}) {
		e.T.Errorf("%s answered %+v, want issue #%d related and open", a.linkedItem, linked.LinkedItems, f.linked.IID)
	}

	resources := harness.Do[workitemrelations.LinkedResourceListOutput](s, a.linkedResource, params)
	if !slices.ContainsFunc(resources.LinkedResources, func(r workitemrelations.LinkedResourceOutput) bool { return r.URL == relationsZoomURL }) {
		e.T.Errorf("%s answered %+v, want the Zoom link %s", a.linkedResource, resources.LinkedResources, relationsZoomURL)
	}

	// From 19.7 GitLab adds no email participant to an issue of a project
	// whose Service Desk is off, and the quick action says so only in its own
	// answer. The Docker instance has Service Desk configured; another one may
	// not, and lists nobody then.
	emails := harness.Do[workitemrelations.EmailParticipantListOutput](s, a.email, params)
	if !f.serviceDesk && !e.DockerMode() && e.GitLabAtLeast(19, 7) {
		if len(emails.EmailParticipants) != 0 {
			e.T.Errorf("%s answered %+v with Service Desk off, want nobody", a.email, emails.EmailParticipants)
		}
	} else if !slices.ContainsFunc(emails.EmailParticipants, func(p workitemrelations.EmailParticipantOutput) bool { return p.Email == relationsEmail }) {
		e.T.Errorf("%s answered %+v, want %s", a.email, emails.EmailParticipants, relationsEmail)
	}

	branches := harness.Do[workitemrelations.RelatedBranchListOutput](s, a.branch, params)
	if !slices.ContainsFunc(branches.Branches, func(b workitemrelations.RelatedBranchOutput) bool { return b.Name == f.branch }) {
		e.T.Errorf("%s answered %+v, want the branch %s", a.branch, branches.Branches, f.branch)
	}

	closing := harness.Eventually(s, a.closing, params, stateEventInterval, stateEventWait,
		func(out workitemrelations.ClosingMergeRequestListOutput) bool {
			return slices.ContainsFunc(out.ClosingMergeRequests, func(c workitemrelations.ClosingMergeRequestOutput) bool {
				return c.MergeRequest != nil && c.MergeRequest.IID == f.mrIID
			})
		})
	e.T.Logf("%s holds !%d among %d closing merge requests", a.closing, f.mrIID, len(closing.ClosingMergeRequests))

	related := harness.Eventually(s, a.related, params, stateEventInterval, stateEventWait,
		func(out workitemrelations.RelatedMergeRequestListOutput) bool {
			return slices.ContainsFunc(out.MergeRequests, func(mr workitemrelations.MergeRequestOutput) bool { return mr.IID == f.mrIID })
		})
	e.T.Logf("%s holds !%d among %d related merge requests", a.related, f.mrIID, len(related.MergeRequests))
}

// assertChildren lists the issue's children at one scope, finds both tasks,
// moves one of them after the other and lists them again to hold the order.
// GitLab reads move_before_id as the sibling positioned before the child
// (lib/api/helpers/work_items/hierarchy_actions.rb sends it as AFTER), so
// naming sibling there puts move right after it, and the list answers in the
// order set on the parent.
func assertChildren(e *harness.Env, s *harness.Session, list, reorder harness.ActionID, params map[string]any, f workItemRelationsFixture, move, sibling int64) {
	e.T.Helper()

	listParams := withParams(params, map[string]any{"fields": []string{"state", "work_item_type"}})
	listed := harness.Do[workitemchildren.ListOutput](s, list, listParams)
	for _, id := range f.children {
		if !slices.ContainsFunc(listed.Children, func(child workitemchildren.Output) bool { return child.ID == id }) {
			e.T.Errorf("%s answered %+v, want the task %d among the children", list, listed.Children, id)
		}
	}

	moved := harness.Do[workitemchildren.Output](s, reorder, withParams(params, map[string]any{"child_id": move, "move_before_id": sibling}))
	if moved.ID != move {
		e.T.Errorf("%s answered %+v, want the task %d it moved", reorder, moved, move)
	}

	reordered := harness.Do[workitemchildren.ListOutput](s, list, listParams)
	at := func(id int64) int {
		return slices.IndexFunc(reordered.Children, func(child workitemchildren.Output) bool { return child.ID == id })
	}
	if movedAt, siblingAt := at(move), at(sibling); movedAt < 0 || siblingAt < 0 || movedAt != siblingAt+1 {
		e.T.Errorf("%s answered %+v after %s, want the task %d right after the task %d it was moved after", list, reordered.Children, reorder, move, sibling)
	}
}
