// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epicworkitems

import (
	"fmt"
	"slices"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// NoteConnection is the page of notes GitLab answers a thread with: at most
// 200 of them (Discussion.notes, app/graphql/types/notes/discussion_type.rb),
// where a thread may hold 500 (Discussion::MAX_NOTES_LIMIT), both at
// v19.7.0-ee. N is the note as the document decoded into it selects it.
type NoteConnection[N any] struct {
	PageInfo toolutil.GraphQLRawForwardPageInfo `json:"pageInfo"`
	Nodes    []N                                `json:"nodes"`
}

// ThreadNotes names a thread and points at the notes read of it so far.
type ThreadNotes[N any] struct {
	ID    string
	Notes *NoteConnection[N]
}

// hasMore reports whether GitLab says notes follow the ones read.
func (t ThreadNotes[N]) hasMore() bool {
	return t.Notes.PageInfo.HasNextPage
}

// CompleteThreads reads the rest of every thread whose notes go past one
// page, and appends it in place, so that a caller answers whole threads.
//
// reread asks for the page of threads again with notesAfter as the cursor its
// threads' notes start after, since no field of the GraphQL API reads one
// thread by its ID. GitLab pages a thread's notes by position, so long threads
// wait on the same cursor and one request moves them all; a thread that has
// ended is answered empty there and is left as it was. What that can add is
// bounded by the object rather than here: GitLab lets an epic hold 5,000 notes
// (Noteable::MAX_NOTES_LIMIT).
//
// A thread that cannot be read to its end is an error under op, never a
// shorter thread.
func CompleteThreads[N any](op string, threads []ThreadNotes[N], reread func(notesAfter string) ([]ThreadNotes[N], error)) error {
	after := ""
	for {
		waiting := slices.IndexFunc(threads, ThreadNotes[N].hasMore)
		if waiting < 0 {
			return nil
		}
		var err error
		if after, err = NextCursor(op, threads[waiting].Notes.PageInfo, after); err != nil {
			return err
		}
		answered, err := reread(after)
		if err != nil {
			return err
		}
		pages := make(map[string]*NoteConnection[N], len(answered))
		for _, thread := range answered {
			pages[thread.ID] = thread.Notes
		}
		for _, thread := range threads {
			if !thread.hasMore() || thread.Notes.PageInfo.EndCursor != after {
				continue
			}
			page := pages[thread.ID]
			if page == nil {
				return fmt.Errorf("%s: thread %s is no longer on the epic: it was there when its first notes were read, so ask again", op, thread.ID)
			}
			thread.Notes.Nodes = append(thread.Notes.Nodes, page.Nodes...)
			thread.Notes.PageInfo = page.PageInfo
		}
	}
}

// NextCursor is the cursor a walk goes on from after page, which GitLab said
// others follow, when page was asked for with after. A page that names no
// cursor, or the one it was asked for with, is an error under op: following
// it would read the same page for as long as the call lasts.
func NextCursor(op string, page toolutil.GraphQLRawForwardPageInfo, after string) (string, error) {
	if page.EndCursor == "" || page.EndCursor == after {
		return "", fmt.Errorf("%s: GitLab says more follows on this epic and gives no new cursor to it, so the rest cannot be read", op)
	}
	return page.EndCursor, nil
}
