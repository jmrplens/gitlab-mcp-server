// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// epics_rest_test.go covers the epic routes of the Epics REST API that
// R-ROUTE's final stack reached (issue 1955): the award emoji of an epic and
// of its notes, related epics and the group's related epic links, the to-do,
// the state events, the resolution of a thread and an epic board's lists.
// The award, related epic and to-do routes take the epic's iid, the state
// event and discussion routes its ID, which group.epic_list answers on its
// REST path. Every scenario runs on the three surfaces against epics the
// fixture library built.

package ee

import (
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/awardemoji"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/epicdiscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/epics"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupepicboards"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/resourceevents"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// epicRESTFixture is a group with two epics and a note on the first.
type epicRESTFixture struct {
	group  fixture.Group
	source fixture.Epic
	target fixture.Epic
	note   fixture.EpicNote
}

// buildEpicRESTFixture creates the group, the two epics and the note.
func buildEpicRESTFixture(prefix string) func(*harness.Env) epicRESTFixture {
	return func(e *harness.Env) epicRESTFixture {
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix(prefix))
		source := fixture.NewEpic(e, group, e.Name("source"))
		return epicRESTFixture{
			group:  group,
			source: source,
			target: fixture.NewEpic(e, group, e.Name("target")),
			note:   fixture.NewEpicNote(e, source),
		}
	}
}

// awardIDs lists the ids of an award listing.
func awardIDs(listed awardemoji.ListOutput) []int64 {
	ids := make([]int64, 0, len(listed.AwardEmoji))
	for _, award := range listed.AwardEmoji {
		ids = append(ids, award.ID)
	}
	return ids
}

// legacyEpicID reads the epic's ID, the one the state event and discussion
// routes take, off group.epic_list, which answers it on its REST path.
func legacyEpicID(e *harness.Env, s *harness.Session, epic fixture.Epic) int64 {
	e.T.Helper()
	listed := harness.Do[epics.ListOutput](s, actionEpicList, map[string]any{"full_path": epic.GroupPath})
	for _, listedEpic := range listed.Epics {
		if listedEpic.IID == epic.IID {
			return listedEpic.ID
		}
	}
	e.T.Fatalf("epic_list does not hold epic &%d of %s", epic.IID, epic.GroupPath)
	return 0
}

// TestEpicAwardEmoji_EpicAndNote_AwardListGetRemove awards an emoji to the
// fixture epic and to its note on every surface, finds each in its listing,
// reads it back and removes it.
func TestEpicAwardEmoji_EpicAndNote_AwardListGetRemove(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildEpicRESTFixture("epicemoji"), func(e *harness.Env, surface harness.Surface, f epicRESTFixture) {
		s := e.On(surface)
		epic := epicParams(f.source)

		awarded := harness.Do[awardemoji.Output](s, actionEpicEmojiCreate, withParams(epic, map[string]any{"name": "thumbsup"}))
		if awarded.ID == 0 || awarded.Name != "thumbsup" {
			e.T.Fatalf("emoji_epic_create answered %+v, want a thumbsup award", awarded)
		}
		award := withParams(epic, map[string]any{"award_id": awarded.ID})
		if listed := harness.Do[awardemoji.ListOutput](s, actionEpicEmojiList, epic); !containsID(awardIDs(listed), awarded.ID) {
			e.T.Errorf("the epic's awards do not hold award %d: %v", awarded.ID, awardIDs(listed))
		}
		if got := harness.Do[awardemoji.Output](s, actionEpicEmojiGet, award); got.ID != awarded.ID {
			e.T.Errorf("emoji_epic_get answered award %d, want %d", got.ID, awarded.ID)
		}
		harness.DoVoid(s, actionEpicEmojiDelete, award)
		if listed := harness.Do[awardemoji.ListOutput](s, actionEpicEmojiList, epic); containsID(awardIDs(listed), awarded.ID) {
			e.T.Errorf("the epic's awards still hold award %d after its delete", awarded.ID)
		}

		note := withParams(epic, map[string]any{"note_id": f.note.ID})
		noteAward := harness.Do[awardemoji.Output](s, actionEpicNoteEmojiCreate, withParams(note, map[string]any{"name": "rocket"}))
		if noteAward.ID == 0 || noteAward.Name != "rocket" {
			e.T.Fatalf("emoji_epic_note_create answered %+v, want a rocket award", noteAward)
		}
		onNote := withParams(note, map[string]any{"award_id": noteAward.ID})
		if listed := harness.Do[awardemoji.ListOutput](s, actionEpicNoteEmojiList, note); !containsID(awardIDs(listed), noteAward.ID) {
			e.T.Errorf("the note's awards do not hold award %d: %v", noteAward.ID, awardIDs(listed))
		}
		if got := harness.Do[awardemoji.Output](s, actionEpicNoteEmojiGet, onNote); got.ID != noteAward.ID {
			e.T.Errorf("emoji_epic_note_get answered award %d, want %d", got.ID, noteAward.ID)
		}
		harness.DoVoid(s, actionEpicNoteEmojiDelete, onNote)
	})
}

// TestEpicRelated_Link_ListedOnTheEpicAndTheGroupThenRemoved relates the two
// fixture epics on every surface, finds the link from the source epic and in
// the group's related epic links, and removes it.
func TestEpicRelated_Link_ListedOnTheEpicAndTheGroupThenRemoved(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildEpicRESTFixture("epicrelated"), func(e *harness.Env, surface harness.Surface, f epicRESTFixture) {
		s := e.On(surface)
		source := epicParams(f.source)

		link := harness.Do[epics.RelatedEpicLinkOutput](s, actionEpicRelatedCreate, withParams(source, map[string]any{
			"target_group_id": f.group.Path, "target_epic_iid": f.target.IID, "link_type": "blocks",
		}))
		if link.ID == 0 || link.TargetEpic == nil || link.TargetEpic.IID != f.target.IID {
			e.T.Fatalf("epic_related_create answered %+v, want a link to &%d", link, f.target.IID)
		}

		related := harness.Do[epics.RelatedListOutput](s, actionEpicRelatedList, source)
		found := false
		for _, epic := range related.Epics {
			found = found || (epic.IID == f.target.IID && epic.RelatedEpicLinkID == link.ID)
		}
		if !found {
			e.T.Errorf("the related epics of &%d do not hold &%d through link %d: %+v", f.source.IID, f.target.IID, link.ID, related.Epics)
		}

		links := harness.Do[epics.RelatedLinkListOutput](s, actionEpicRelatedLinkList, map[string]any{"full_path": f.group.Path})
		linkIDs := make([]int64, 0, len(links.Links))
		for _, l := range links.Links {
			linkIDs = append(linkIDs, l.ID)
		}
		if !containsID(linkIDs, link.ID) {
			e.T.Errorf("the group's related epic links do not hold link %d: %v", link.ID, linkIDs)
		}

		removed := harness.Do[epics.RelatedEpicLinkOutput](s, actionEpicRelatedDelete, withParams(source, map[string]any{"related_epic_link_id": link.ID}))
		if removed.ID != link.ID {
			e.T.Errorf("epic_related_delete answered link %d, want %d", removed.ID, link.ID)
		}
	})
}

// TestEpicTodo_SecondCall_AnswersAlreadyPending raises a to-do on an epic of
// the surface's own and raises it again, which GitLab answers 304 and the
// action as already pending. The epic is the surface's own because a to-do
// one surface raised would answer the next surface's first call.
func TestEpicTodo_SecondCall_AnswersAlreadyPending(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildEpicFixture("epictodo"), func(e *harness.Env, surface harness.Surface, f epicFixture) {
		s := e.On(surface)
		epic := fixture.NewEpic(e, f.group, e.Name("todo"))
		first := harness.Do[epics.TodoOutput](s, actionEpicTodoCreate, epicParams(epic))
		if first.AlreadyPending || first.ID == 0 {
			e.T.Fatalf("epic_todo_create answered %+v, want a new to-do", first)
		}
		second := harness.Do[epics.TodoOutput](s, actionEpicTodoCreate, epicParams(epic))
		if !second.AlreadyPending {
			e.T.Errorf("the second epic_todo_create answered %+v, want already_pending", second)
		}
	})
}

// TestEpicStateEvents_Closed_ListsAndReadsTheEvent closes an epic of the
// surface's own and reads its state events by the epic's ID, which is what
// the route takes.
func TestEpicStateEvents_Closed_ListsAndReadsTheEvent(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("epicstate"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		epic := fixture.NewEpic(e, group, e.Name("state"))
		closed := harness.Do[epics.Output](s, actionEpicUpdate, withParams(epicParams(epic), map[string]any{"state_event": "CLOSE"}))
		if normalized := strings.ToUpper(closed.State); normalized != "CLOSED" {
			e.T.Fatalf("epic_update answered the state %q, want the epic closed", closed.State)
		}
		params := map[string]any{"group_id": group.Path, "epic_id": legacyEpicID(e, s, epic)}

		listed := harness.Do[resourceevents.ListStateEventsOutput](s, actionEpicStateEventList, params)
		if len(listed.Events) == 0 || listed.Events[len(listed.Events)-1].State != "closed" {
			e.T.Fatalf("event_epic_state_list answered %+v, want the close", listed.Events)
		}
		event := listed.Events[len(listed.Events)-1]
		got := harness.Do[resourceevents.StateEventOutput](s, actionEpicStateEventGet, withParams(params, map[string]any{"state_event_id": event.ID}))
		if got.ID != event.ID || got.State != "closed" {
			e.T.Errorf("event_epic_state_get answered %+v, want event %d", got, event.ID)
		}
	})
}

// TestEpicDiscussionResolve_Thread_ResolvesAndReopens opens a thread on the
// fixture epic over REST, which makes a resolvable one, then resolves and
// reopens it on every surface through the epic's ID.
func TestEpicDiscussionResolve_Thread_ResolvesAndReopens(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildEpicFixture("epicresolve"), func(e *harness.Env, surface harness.Surface, f epicFixture) {
		s := e.On(surface)
		epicID := legacyEpicID(e, s, f.epic)
		thread, _, err := e.Client().GL().Discussions.CreateEpicDiscussion(f.group.Path, epicID,
			&gl.CreateEpicDiscussionOptions{Body: new("thread to resolve on the " + string(surface) + " surface")}, gl.WithContext(e.Ctx))
		if err != nil {
			e.T.Fatalf("opening a thread on epic %d: %v", epicID, err)
		}
		params := map[string]any{"full_path": f.group.Path, "epic_id": epicID, "discussion_id": thread.ID}

		resolved := harness.Do[epicdiscussions.Output](s, actionEpicDiscussionResolve, withParams(params, map[string]any{"resolved": true}))
		if resolved.ID != thread.ID || !resolved.Resolved {
			e.T.Errorf("epic_discussion_resolve answered %+v, want thread %s resolved", resolved, thread.ID)
		}
		reopened := harness.Do[epicdiscussions.Output](s, actionEpicDiscussionResolve, withParams(params, map[string]any{"resolved": false}))
		if reopened.Resolved {
			e.T.Errorf("epic_discussion_resolve with resolved false answered %+v, want the thread reopened", reopened)
		}
	})
}

// TestEpicBoardLists_LabelList_ListedAndRead makes an epic board with one
// label list on every surface and reads its lists, then the one list.
func TestEpicBoardLists_LabelList_ListedAndRead(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.EpicBoardList {
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("epicboardlists"))
		return fixture.NewEpicBoardLabelList(e, group, fixture.NewGroupLabel(e, group, "epic-column"))
	}, func(e *harness.Env, surface harness.Surface, board fixture.EpicBoardList) {
		s := e.On(surface)
		params := map[string]any{"group_id": board.GroupPath, "board_id": board.BoardID}

		listed := harness.Do[groupepicboards.ListsOutput](s, actionEpicBoardListList, params)
		listIDs := make([]int64, 0, len(listed.Lists))
		for _, l := range listed.Lists {
			listIDs = append(listIDs, l.ID)
		}
		if !containsID(listIDs, board.ListID) {
			e.T.Fatalf("epic_board_list_list answered %v, want the label list %d", listIDs, board.ListID)
		}
		got := harness.Do[groupepicboards.ListOutputItem](s, actionEpicBoardListGet, withParams(params, map[string]any{"list_id": board.ListID}))
		if got.ID != board.ListID || got.Label == nil || got.Label.ID != board.LabelID {
			e.T.Errorf("epic_board_list_get answered %+v, want list %d scoped to label %d", got, board.ListID, board.LabelID)
		}
	})
}
