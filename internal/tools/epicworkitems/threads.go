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
// v19.7.0-ee. N is the note as the document decoded into it selects it, and
// null for one GitLab could not resolve.
type NoteConnection[N any] struct {
	PageInfo toolutil.GraphQLRawForwardPageInfo `json:"pageInfo"`
	Nodes    []*N                               `json:"nodes"`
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

// ThreadsPage is a page of threads GitLab answered when asked for it again:
// its threads, how many more it answered null, and what it said beside them of
// what it could not resolve.
type ThreadsPage[N any] struct {
	Threads []ThreadNotes[N]
	Nulled  int
	Errors  []toolutil.GraphQLError
}

// missing is the error, under op, of a page that does not hold the thread id
// it was asked for the rest of. A null names no thread, so it may be this one,
// and only a page answered whole says that the thread is gone.
func (p ThreadsPage[N]) missing(op, id string) error {
	if said := toolutil.GraphQLTopLevelError(op, p.Errors); said != nil {
		return fmt.Errorf("%w; the rest of thread %s could not be read", said, id)
	}
	if p.Nulled > 0 {
		return fmt.Errorf("%s: GitLab answered %d of the epic's threads null with no error when asked for the rest of thread %s, so it could not be read: ask again", op, p.Nulled, id)
	}
	return fmt.Errorf("%s: thread %s is no longer on the epic: it was there when its first notes were read, so ask again", op, id)
}

// NotRead is the error, under op, of a get whose walk of the epic's threads
// ended without what it looks for, where missing words that it is not on the
// epic. GitLab's own errors come first, said across the pages read. With none,
// a null names nothing, so any of the nulled ones among entries may be what
// was looked for, and only a walk with no null says that it is not there.
func NotRead(op string, said []toolutil.GraphQLError, missing error, entries string, nulled int) error {
	if refusal := toolutil.GraphQLTopLevelError(op, said); refusal != nil {
		return refusal
	}
	if nulled > 0 {
		return fmt.Errorf("%w, but GitLab answered %d of %s null with no error, so it may be one of those: ask again", missing, nulled, entries)
	}
	return missing
}

// ReadInPartHint is the next step the card of object, "this note" or "this
// thread", adds when GitLab put errors beside the answers it was read from,
// and empty for none. An error says nothing of which thread it is about, so
// unlike [toolutil.PartialObjectHint] it does not say that object is the one
// answered in part.
func ReadInPartHint(object, account string) string {
	if account == "" {
		return ""
	}
	return "GitLab could not resolve part of what was read to find " + object + " (" + toolutil.EscapeMdTableCell(account) +
		"), so a field missing from it may be unknown rather than empty"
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
// shorter thread. A page whose notes GitLab answered null leaves one null among
// the thread's notes, which the caller counts as it does any other.
func CompleteThreads[N any](op string, threads []ThreadNotes[N], reread func(notesAfter string) (ThreadsPage[N], error)) error {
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
		pages := make(map[string]*NoteConnection[N], len(answered.Threads))
		for _, thread := range answered.Threads {
			pages[thread.ID] = thread.Notes
		}
		for _, thread := range threads {
			if !thread.hasMore() || thread.Notes.PageInfo.EndCursor != after {
				continue
			}
			page := pages[thread.ID]
			if page == nil {
				return answered.missing(op, thread.ID)
			}
			thread.Notes.Nodes = append(toolutil.PageNodes(thread.Notes.Nodes), toolutil.PageNodes(page.Nodes)...)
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
