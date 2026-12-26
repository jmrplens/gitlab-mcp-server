// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// mrreview_suggestions_test.go covers the code suggestions a merge request
// diff note carries: a suggestion applied alone, then two applied in one
// commit, each read back as applied from the note that carries it.

package common

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrdiscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// suggestionFile is the file the suggestion scenario's request adds, three
// lines a suggestion each can replace.
const (
	suggestionFile    = "suggest.txt"
	suggestionContent = "line one\nline two\nline three\n"
)

// suggestionFixture is a request whose one commit adds suggestionFile.
type suggestionFixture struct {
	project fixture.Project
	mr      fixture.MergeRequest
}

// params spells the two parameters every request-scoped action takes.
func (f suggestionFixture) params() map[string]any {
	return map[string]any{"project_id": f.project.IDParam(), "merge_request_iid": f.mr.IID}
}

// newSuggestionFixture opens a request from a branch that adds the
// three-line suggestionFile.
func newSuggestionFixture(e *harness.Env) suggestionFixture {
	e.T.Helper()
	project := fixture.NewProject(e, fixture.WithNamePrefix("mrsugg"))
	branch := fixture.NewBranch(e, project, e.Name("mrsugg"))
	fixture.CommitFile(e, project, branch.Name, suggestionFile, suggestionContent, "add the suggestion fixture")
	mr := fixture.NewMergeRequest(e, project, branch.Name, project.DefaultBranch, e.Name("mrsugg"))
	return suggestionFixture{project: project, mr: mr}
}

// diffRefsOtherThan waits until the request's diff refs are complete and
// name a head other than previous, which is how a test sees GitLab finish
// the diff of a commit pushed to the source branch, and returns them.
func diffRefsOtherThan(s *harness.Session, params map[string]any, previous string) mergerequests.DiffRefsOutput {
	got := harness.Eventually(s, actionMergeRequestGet, params, mergeRequestReadInterval, mergeRequestReadWait,
		func(out mergerequests.Output) bool {
			return out.DiffRefs != nil && out.DiffRefs.BaseSHA != "" && out.DiffRefs.StartSHA != "" &&
				out.DiffRefs.HeadSHA != "" && out.DiffRefs.HeadSHA != previous
		})
	return *got.DiffRefs
}

// suggestOnLine opens a thread on line of suggestionFile whose note suggests
// replacement for it, and returns the thread and the note as GitLab reads it
// back, which carries the suggestion.
func suggestOnLine(e *harness.Env, s *harness.Session, params map[string]any, refs mergerequests.DiffRefsOutput, line int, replacement string) (thread mrdiscussions.Output, note mrdiscussions.NoteOutput) {
	e.T.Helper()
	body := "```suggestion:-0+0\n" + replacement + "\n```"
	thread = harness.Do[mrdiscussions.Output](s, actionMRReviewDiscussionCreate, withParams(params, map[string]any{
		"body": body,
		"position": map[string]any{
			"base_sha": refs.BaseSHA, "start_sha": refs.StartSHA, "head_sha": refs.HeadSHA,
			"old_path": suggestionFile, "new_path": suggestionFile, "new_line": line,
		},
	}))
	if thread.ID == "" || len(thread.Notes) == 0 || thread.Notes[0] == nil {
		e.T.Fatalf("discussion_create answered %+v, want a diff thread with its note", thread)
	}
	note = harness.Do[mrdiscussions.NoteOutput](s, actionMRReviewDiscussionNoteGet, withParams(params, map[string]any{
		"discussion_id": thread.ID, "note_id": thread.Notes[0].ID,
	}))
	if len(note.Suggestions) != 1 || note.Suggestions[0].ID == 0 || !note.Suggestions[0].Appliable {
		e.T.Fatalf("the note on line %d carries %+v, want one appliable suggestion", line, note.Suggestions)
	}
	return thread, note
}

// suggestionApplied reads a thread's opening note back and reports whether
// its suggestion is applied.
func suggestionApplied(s *harness.Session, params map[string]any, thread mrdiscussions.Output) bool {
	note := harness.Do[mrdiscussions.NoteOutput](s, actionMRReviewDiscussionNoteGet, withParams(params, map[string]any{
		"discussion_id": thread.ID, "note_id": thread.Notes[0].ID,
	}))
	return len(note.Suggestions) == 1 && note.Suggestions[0].Applied
}

// TestMRReviewSuggestions_ApplyOneThenBatch_CommitsEachToTheSourceBranch
// opens a request on every surface whose commit adds a three-line file,
// suggests a replacement of its first line on a diff note and applies it
// with a commit message, reads the note back with the suggestion applied,
// then waits for the diff of the commit the apply made, suggests
// replacements of the other two lines on two notes, applies both in one
// commit and reads each back applied.
//
// The surfaces share one request and run one after another, so each
// replacement names its surface: GitLab refuses to apply a suggestion whose
// text the line already holds, which a replacement an earlier surface
// committed would be. Each surface also waits for the diff of its batch
// commit and hands those refs to the next, since a note opened on a diff
// GitLab then replaces is outdated and its suggestion no longer appliable.
func TestMRReviewSuggestions_ApplyOneThenBatch_CommitsEachToTheSourceBranch(t *testing.T) {
	e := harness.New(t)

	var settled *mergerequests.DiffRefsOutput
	harness.SurfacesWith(e, newSuggestionFixture, func(e *harness.Env, surface harness.Surface, f suggestionFixture) {
		s := e.On(surface)
		params := f.params()

		var refs mergerequests.DiffRefsOutput
		if settled != nil {
			refs = *settled
		} else {
			refs = diffRefsOtherThan(s, params, "")
		}
		lineOne := "line one, suggested on " + string(surface)
		first, firstNote := suggestOnLine(e, s, params, refs, 1, lineOne)
		suggestionID := firstNote.Suggestions[0].ID

		applied := harness.Do[mrdiscussions.SuggestionOutput](s, actionMRReviewSuggestionApply, map[string]any{
			"suggestion_id": suggestionID, "commit_message": "Apply the " + string(surface) + " suggestion",
		})
		if applied.ID != suggestionID || !strings.Contains(applied.ToContent, lineOne) {
			e.T.Errorf("suggestion_apply answered %+v, want suggestion %d replacing line one with %q", applied, suggestionID, lineOne)
		}
		if !suggestionApplied(s, params, first) {
			e.T.Errorf("the suggestion of thread %s does not read as applied after its apply", first.ID)
		}

		refs = diffRefsOtherThan(s, params, refs.HeadSHA)
		second, secondNote := suggestOnLine(e, s, params, refs, 2, "line two, suggested on "+string(surface))
		third, thirdNote := suggestOnLine(e, s, params, refs, 3, "line three, suggested on "+string(surface))
		ids := []int64{secondNote.Suggestions[0].ID, thirdNote.Suggestions[0].ID}

		batch := harness.Do[mrdiscussions.SuggestionListOutput](s, actionMRReviewSuggestionBatchApply, map[string]any{
			"suggestion_ids": ids,
		})
		answered := make([]int64, 0, len(batch.Suggestions))
		for _, suggestion := range batch.Suggestions {
			answered = append(answered, suggestion.ID)
		}
		if len(answered) != 2 || !containsID(answered, ids[0]) || !containsID(answered, ids[1]) {
			e.T.Errorf("suggestion_batch_apply answered %v, want suggestions %v", answered, ids)
		}
		for name, thread := range map[string]mrdiscussions.Output{"second thread": second, "third thread": third} {
			e.Run(name, func(e *harness.Env) {
				if !suggestionApplied(s.In(e), params, thread) {
					e.T.Errorf("the suggestion of thread %s does not read as applied after the batch", thread.ID)
				}
			})
		}

		next := diffRefsOtherThan(s, params, refs.HeadSHA)
		settled = &next
	})
}
