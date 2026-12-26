// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// workitemrelations_test.go covers the Premium lists of the work item REST
// API through the server: the nine relation lists of a group's work item, an
// epic, and the feature flag lists of a project's and a namespace's work
// item, once per surface.
//
// What the lists read around an epic is mostly what attaches to issues
// rather than epics (merge requests, branches, Zoom links), and GitLab links
// a feature flag to an issue only through its web controller, so most pages
// are empty here. An empty page still sends the route with the work item
// named, and a refusal would fail the call; the award the fixture puts on
// the epic is held to being listed. The email participant list is the one
// GitLab refuses: the epic type has no email participants widget, so the
// route answers 404, and the scenario holds that refusal and the hint the
// server gives with it.

package ee

import (
	"slices"
	"strconv"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemrelations"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// epicRelationsFixture is an epic with an award, and an issue of a project
// in the same group for the feature flag lists.
type epicRelationsFixture struct {
	group   fixture.Group
	epic    fixture.Epic
	project fixture.Project
	issue   fixture.Issue
}

// TestWorkItemRelations_GroupEpicAndFeatureFlags_ListOnEveryScope pins the
// work item REST API on and, on every surface, reads the nine lists of an
// epic and the feature flag lists of a project's issue at the project and the
// namespace scope.
func TestWorkItemRelations_GroupEpicAndFeatureFlags_ListOnEveryScope(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	if !fixture.FeatureDefined(e, flagWorkItemRESTAPI) {
		e.T.Logf("this GitLab does not define %s, so the work item REST API is not in this release", flagWorkItemRESTAPI)
		return
	}
	fixture.PinFeature(e, flagWorkItemRESTAPI, true)

	harness.SurfacesWith(e, newEpicRelationsFixture, func(e *harness.Env, surface harness.Surface, f epicRelationsFixture) {
		s := e.On(surface)
		epic := map[string]any{"group_id": f.group.IDParam(), "work_item_iid": f.epic.IID}

		awards := harness.Do[workitemrelations.AwardEmojiListOutput](s, actionGroupWorkItemAwardEmojiList, epic)
		if !slices.ContainsFunc(awards.AwardEmoji, func(a workitemrelations.AwardEmojiOutput) bool { return a.Name == epicAwardName }) {
			e.T.Errorf("%s answered %+v, want the %s award", actionGroupWorkItemAwardEmojiList, awards.AwardEmoji, epicAwardName)
		}
		linked := harness.Do[workitemrelations.LinkedItemListOutput](s, actionGroupWorkItemLinkedItemList, epic)
		e.T.Logf("%s answered %d linked items", actionGroupWorkItemLinkedItemList, len(linked.LinkedItems))
		todos := harness.Do[workitemrelations.TodoListOutput](s, actionGroupWorkItemTodoList, epic)
		e.T.Logf("%s answered %d to-do items", actionGroupWorkItemTodoList, len(todos.Todos))

		// Five of the rest attach to issues rather than epics: an empty first
		// page is what an epic answers, and what the call is held to is
		// reaching the route without a refusal.
		assertEmptyOnEpic[workitemrelations.ClosingMergeRequestListOutput](e, s, actionGroupWorkItemClosingMRList, epic,
			func(o workitemrelations.ClosingMergeRequestListOutput) int { return len(o.ClosingMergeRequests) })
		assertEmptyOnEpic[workitemrelations.FeatureFlagListOutput](e, s, actionGroupWorkItemFeatureFlagList, epic,
			func(o workitemrelations.FeatureFlagListOutput) int { return len(o.FeatureFlags) })
		assertEmptyOnEpic[workitemrelations.LinkedResourceListOutput](e, s, actionGroupWorkItemLinkedResourceList, epic,
			func(o workitemrelations.LinkedResourceListOutput) int { return len(o.LinkedResources) })
		assertEmptyOnEpic[workitemrelations.RelatedBranchListOutput](e, s, actionGroupWorkItemRelatedBranchList, epic,
			func(o workitemrelations.RelatedBranchListOutput) int { return len(o.Branches) })
		assertEmptyOnEpic[workitemrelations.RelatedMergeRequestListOutput](e, s, actionGroupWorkItemRelatedMRList, epic,
			func(o workitemrelations.RelatedMergeRequestListOutput) int { return len(o.MergeRequests) })

		// The email participant list is refused rather than empty: GitLab
		// reads the work item's email participants widget, which only issues,
		// incidents, tasks and tickets have, and answers an epic with 404
		// (lib/api/work_items/email_participants.rb). client-go answers every
		// 404 with its shared ErrNotFound and drops GitLab's message, so the
		// refusal is held to its class and the hint that names the types.
		refused := harness.Refused(s, actionGroupWorkItemEmailParticipantList, epic, harness.FailureNotFound)
		assertMentions(e, string(actionGroupWorkItemEmailParticipantList)+" on an epic", refused, epicEmailParticipantsHint)

		// No REST or GraphQL call links a feature flag to an issue, so both
		// scopes answer the empty page of a work item that has none.
		for _, call := range []struct {
			id     harness.ActionID
			params map[string]any
		}{
			{id: actionWorkItemFeatureFlagList, params: map[string]any{"project_id": f.project.IDParam(), "work_item_iid": f.issue.IID}},
			{id: actionNamespaceWorkItemFeatureFlagList, params: map[string]any{"namespace_id": f.project.Path, "work_item_iid": f.issue.IID}},
		} {
			e.Run(string(call.id), func(e *harness.Env) {
				flags := harness.Do[workitemrelations.FeatureFlagListOutput](s.In(e), call.id, call.params)
				if len(flags.FeatureFlags) != 0 {
					e.T.Errorf("%s answered %+v, want no flag on an issue nothing linked one to", call.id, flags.FeatureFlags)
				}
			})
		}
	})
}

// newEpicRelationsFixture builds a group with an epic that carries an award,
// and a project in the group with an issue.
func newEpicRelationsFixture(e *harness.Env) epicRelationsFixture {
	e.T.Helper()
	group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("wirelations"))
	epic := fixture.NewEpic(e, group, e.Name("epic"))
	project := fixture.NewProject(e, fixture.InGroup(group), fixture.WithNamePrefix("wirelations"))
	f := epicRelationsFixture{group: group, epic: epic, project: project, issue: fixture.NewIssue(e, project, e.Name("flags"))}

	// The award goes on the epic's work item through GraphQL, which is how
	// GitLab stores an epic's reactions since epics became work items.
	var envelope struct {
		Data struct {
			AwardEmojiAdd struct {
				Errors []string `json:"errors"`
			} `json:"awardEmojiAdd"`
		} `json:"data"`
	}
	_, err := e.Client().GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     `mutation($id: AwardableID!, $name: String!) { awardEmojiAdd(input: {awardableId: $id, name: $name}) { errors } }`,
		Variables: map[string]any{"id": "gid://gitlab/WorkItem/" + strconv.FormatInt(epic.ID, 10), "name": epicAwardName},
	}, &envelope, gl.WithContext(e.Ctx))
	if err != nil || len(envelope.Data.AwardEmojiAdd.Errors) != 0 {
		e.T.Fatalf("awarding %s on epic &%d: %v %v", epicAwardName, epic.IID, err, envelope.Data.AwardEmojiAdd.Errors)
	}
	return f
}

// epicAwardName is the emoji the fixture awards on the epic.
const epicAwardName = "thumbsup"

// epicEmailParticipantsHint is what the server's hint says when GitLab
// refuses the email participants of a work item whose type has no such
// widget, an epic's.
const epicEmailParticipantsHint = "only issues, incidents, tasks and tickets have email participants"

// assertEmptyOnEpic reads one list of the epic and holds it to the empty
// first page an epic answers for what attaches to issues.
func assertEmptyOnEpic[O any](e *harness.Env, s *harness.Session, id harness.ActionID, params map[string]any, rows func(O) int) {
	e.T.Helper()
	out := harness.Do[O](s, id, params)
	if n := rows(out); n != 0 {
		e.T.Errorf("%s answered %d rows for an epic, want the empty page", id, n)
	}
}
