// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// issuenotes_test.go covers the notes of an issue through the server:
// create, list, read, update and delete, once per surface on one shared
// issue, since a note belongs to the surface that wrote it.

package common

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issuenotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrnotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/snippetnotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/wikis"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// issueFixture is a project with one issue in it.
type issueFixture struct {
	project fixture.Project
	issue   fixture.Issue
}

// newIssueFixture creates the project and the issue.
func newIssueFixture(e *harness.Env, prefix string) issueFixture {
	project := fixture.NewProject(e, fixture.WithNamePrefix(prefix))
	issue := fixture.NewIssue(e, project, prefix+" fixture")
	return issueFixture{project: project, issue: issue}
}

// params spells the two parameters every issue-scoped action takes.
func (f issueFixture) params() map[string]any {
	return map[string]any{"project_id": f.project.IDParam(), "issue_iid": f.issue.IID}
}

// restNote is the note type of each note package these helpers read: each is
// a type of its own over the one shared note shape, so one helper converts
// any of them to that shape and reads the three listings.
type restNote interface {
	issuenotes.Output | mrnotes.Output | snippetnotes.Output | wikis.NoteOutput
}

// noteIDs lists the IDs of a note listing.
func noteIDs[T restNote](notes []T) []int64 {
	ids := make([]int64, 0, len(notes))
	for _, note := range notes {
		ids = append(ids, toolutil.NoteOutput(note).ID)
	}
	return ids
}

// noteBodies lists the bodies of a note listing.
func noteBodies[T restNote](notes []T) []string {
	bodies := make([]string, 0, len(notes))
	for _, note := range notes {
		bodies = append(bodies, toolutil.NoteOutput(note).Body)
	}
	return bodies
}

// TestIssueNotes_Lifecycle_CreateListGetUpdateDelete writes a note on the
// fixture issue on every surface, finds it in the listing, reads it back,
// changes its body, deletes it and checks the listing no longer holds it.
//
// Replaces: TestIndividual_IssueNotes, TestMeta_IssueNotes
func TestIssueNotes_Lifecycle_CreateListGetUpdateDelete(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) issueFixture {
		return newIssueFixture(e, "issuenotes")
	}, func(e *harness.Env, surface harness.Surface, f issueFixture) {
		s := e.On(surface)
		params := f.params()
		body := "note from the " + string(surface) + " surface"

		created := harness.Do[issuenotes.Output](s, actionIssueNoteCreate, withParams(params, map[string]any{"body": body}))
		if created.ID == 0 || created.Body != body {
			e.T.Fatalf("note_create answered %+v, want the note %q with an ID", created, body)
		}
		noteParams := withParams(params, map[string]any{"note_id": created.ID})

		listed := harness.Do[issuenotes.ListOutput](s, actionIssueNoteList, params)
		if !containsID(noteIDs(listed.Notes), created.ID) {
			e.T.Errorf("the issue's notes do not hold %d: %v", created.ID, noteIDs(listed.Notes))
		}
		comments := harness.Do[issuenotes.ListOutput](s, actionIssueNoteList, withParams(params, map[string]any{"activity_filter": "only_comments"}))
		if !containsID(noteIDs(comments.Notes), created.ID) {
			e.T.Errorf("the issue's comments do not hold %d: %v", created.ID, noteIDs(comments.Notes))
		}
		activity := harness.Do[issuenotes.ListOutput](s, actionIssueNoteList, withParams(params, map[string]any{"activity_filter": "only_activity"}))
		if containsID(noteIDs(activity.Notes), created.ID) {
			e.T.Errorf("the issue's activity holds the comment %d: %v", created.ID, noteIDs(activity.Notes))
		}

		got := harness.Do[issuenotes.Output](s, actionIssueNoteGet, noteParams)
		if got.ID != created.ID || got.Body != body {
			e.T.Errorf("note_get answered %+v, want note %d with body %q", got, created.ID, body)
		}

		updated := harness.Do[issuenotes.Output](s, actionIssueNoteUpdate, withParams(noteParams, map[string]any{"body": body + " (edited)"}))
		if updated.ID != created.ID || updated.Body != body+" (edited)" {
			e.T.Errorf("note_update answered %+v, want note %d with the edited body", updated, created.ID)
		}

		harness.DoVoid(s, actionIssueNoteDelete, noteParams)
		remaining := harness.Do[issuenotes.ListOutput](s, actionIssueNoteList, params)
		if containsID(noteIDs(remaining.Notes), created.ID) {
			e.T.Errorf("note %d is still listed after its delete", created.ID)
		}
	})
}

// TestIssueNotes_TextWithACommand_PublishesTheNoteAndWhatTheCommandDid writes,
// on every surface, a note holding both a sentence and a /label quick action.
// GitLab keeps the note and, from 19.7, answers with what the command did
// beside it; before 19.7 it said nothing, and the output must carry no
// summary there.
func TestIssueNotes_TextWithACommand_PublishesTheNoteAndWhatTheCommandDid(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) issueFixture {
		return newIssueFixture(e, "issuenotesummary")
	}, func(e *harness.Env, surface harness.Surface, f issueFixture) {
		s := e.On(surface)
		label := fixture.NewLabel(e, f.project, "summary-"+string(surface))
		text := "labeled from the " + string(surface) + " surface"

		created := harness.Do[issuenotes.CreateOutput](s, actionIssueNoteCreate,
			withParams(f.params(), map[string]any{"body": text + "\n\n/label ~\"" + label.Name + `"`}))
		if created.ID == 0 || created.Body != text {
			e.T.Errorf("note_create answered %+v, want the note %q without its command", created, text)
		}
		if said := strings.Contains(strings.Join(created.Summary, "\n"), label.Name); said != e.GitLabAtLeast(19, 7) {
			e.T.Errorf("note_create answered the summary %q, want the added label named from GitLab 19.7 on and nothing before", created.Summary)
		}
	})
}

// TestIssueNotes_CommandsOnlyBody_PublishesTheCommandsAndNoNote writes, on
// every surface, a note whose body is a /label quick action and nothing
// else. GitLab runs it, keeps no note and answers 202 with what the command
// did (issue 1999): the server used to read that as a created note with ID
// 0. The answer must carry the commands-only status with GitLab's summary
// and publish no note ID at all, the label must be on the issue, and no note
// may hold the command's text.
//
// It then edits a note it wrote to a body of another /label alone. GitLab
// answers that edit with the same 202, having deleted the note it was given
// (Notes::UpdateService), so the answer must name that note as deleted and
// the issue's notes must no longer list it.
func TestIssueNotes_CommandsOnlyBody_PublishesTheCommandsAndNoNote(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) issueFixture {
		return newIssueFixture(e, "issuenotecommands")
	}, func(e *harness.Env, surface harness.Surface, f issueFixture) {
		s := e.On(surface)
		label := fixture.NewLabel(e, f.project, "commands-"+string(surface))
		body := `/label ~"` + label.Name + `"`

		answer := commandsOnlyAnswer[issuenotes.Output](e, s, actionIssueNoteCreate, withParams(f.params(), map[string]any{"body": body}))
		if answer.DeletedNoteID != 0 {
			e.T.Errorf("note_create of a body of quick actions alone answered %+v, want no deleted note", answer)
		}

		issue, _, err := e.Client().GL().Issues.GetIssue(f.project.ID, f.issue.IID, gl.WithContext(e.Ctx))
		if err != nil {
			e.T.Fatalf("reading issue %d back: %v", f.issue.IID, err)
		}
		if !slices.Contains(issue.Labels, label.Name) {
			e.T.Errorf("issue %d carries labels %v, want %q the quick action added", f.issue.IID, issue.Labels, label.Name)
		}
		listed := harness.Do[issuenotes.ListOutput](s, actionIssueNoteList, f.params())
		if slices.Contains(noteBodies(listed.Notes), body) {
			e.T.Errorf("the issue's notes hold the command's text %q, want no note kept for it", body)
		}

		edited := harness.Do[issuenotes.Output](s, actionIssueNoteCreate, withParams(f.params(), map[string]any{"body": "note to edit on the " + string(surface) + " surface"}))
		if edited.ID == 0 {
			e.T.Fatalf("note_create answered %+v, want a note with an ID to edit", edited)
		}
		editLabel := fixture.NewLabel(e, f.project, "edit-commands-"+string(surface))
		editAnswer := commandsOnlyAnswer[issuenotes.Output](e, s, actionIssueNoteUpdate,
			withParams(f.params(), map[string]any{"note_id": edited.ID, "body": `/label ~"` + editLabel.Name + `"`}))
		if editAnswer.DeletedNoteID != edited.ID {
			e.T.Errorf("note_update to a body of quick actions alone answered %+v, want note %d named as deleted", editAnswer, edited.ID)
		}
		remaining := harness.Do[issuenotes.ListOutput](s, actionIssueNoteList, f.params())
		if containsID(noteIDs(remaining.Notes), edited.ID) {
			e.T.Errorf("note %d is still listed after an edit to quick actions alone, want GitLab to have deleted it", edited.ID)
		}
	})
}

// commandsOnlyAnswer runs a note or thread write whose body is quick actions
// alone and decodes its answer into T, failing the test unless the answer
// carries the commands-only status with GitLab's summary and the published
// result holds nothing else but the commands' changes, the note an edit
// deleted, the next steps and the flags its shape always publishes, each
// false, and a thread's empty `notes`. Anything else (an `id`, an author, a
// `body` or `note` text, a note time, a flag set) describes a note GitLab
// never kept: a note ID published as 0 reads as a note a model can go on to
// read, edit or delete, which is the issue 1999 symptom.
func commandsOnlyAnswer[T any](e *harness.Env, s *harness.Session, id harness.ActionID, params map[string]any) T {
	e.T.Helper()

	published := harness.Do[map[string]any](s, id, params)
	for key, value := range published {
		switch key {
		case "commands_changes", "quick_actions_status", "deleted_note_id", "next_steps":
		case "system", "internal", "confidential", "imported", "resolved", "resolvable", "individual_note":
			if value != false {
				e.T.Errorf("%s published %s = %v, want it false: GitLab kept no note", id, key, value)
			}
		case "notes":
			if notes, _ := value.([]any); len(notes) != 0 {
				e.T.Errorf("%s published notes %v, want none: GitLab opened no thread", id, value)
			}
		default:
			e.T.Errorf("%s published %s = %v, want no such member: GitLab kept no note", id, key, value)
		}
	}
	status, _ := published["quick_actions_status"].(map[string]any)
	messages, _ := status["messages"].([]any)
	if commandsOnly, _ := status["commands_only"].(bool); !commandsOnly || len(messages) == 0 {
		e.T.Fatalf("%s of a body of quick actions alone answered %v, want the commands-only status with GitLab's summary", id, published)
	}
	encoded, err := json.Marshal(published)
	if err != nil {
		e.T.Fatalf("re-encoding the %s answer: %v", id, err)
	}
	var answer T
	if err = json.Unmarshal(encoded, &answer); err != nil {
		e.T.Fatalf("decoding the %s answer %s: %v", id, encoded, err)
	}
	return answer
}
