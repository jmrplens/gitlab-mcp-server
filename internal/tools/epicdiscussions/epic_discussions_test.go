// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// epic_discussions_test.go contains unit tests for the epic discussion MCP tool handlers.
// Tests use httptest to mock GitLab GraphQL API responses and verify success, error,
// and edge-case paths.
package epicdiscussions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const testFullPath = "my-group"

// The refusals toolutil.ErrRequiredInt64 writes, asserted in full rather than
// by the field name alone.
//
// Every handler's API-failure hint also names the field it validates ("verify
// full_path + iid with group.epic_list", "verify note_id with
// group.epic_discussion_list"), so a case asserting only "iid" or "note_id"
// passes whether the guard refused the value or the request went out and came
// back an error. That is what let a guard reading `input.IID < 0` instead of
// `<= 0` sit under a green suite: zero reached GitLab and the failure that came
// back carried the word the assertion was looking for.
const (
	wantEpicIIDRequired = "epic_iid is required (must be > 0)"
	wantNoteIDRequired  = "note_id is required (must be > 0)"
)

// GraphQL response fixtures.
const gqlDiscussionsData = `{
  "namespace": {
    "workItem": {
      "id": "gid://gitlab/WorkItem/1",
      "widgets": [{
        "discussions": {
          "pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "abc", "startCursor": "xyz"},
          "nodes": [{
            "id": "gid://gitlab/Discussion/d1hex",
            "notes": {
              "nodes": [
                {"id": "gid://gitlab/Note/100", "body": "first note", "author": {"username": "alice"}, "system": false, "createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-01T00:00:00Z"},
                {"id": "gid://gitlab/Note/101", "body": "reply note", "author": {"username": "bob"}, "system": false, "createdAt": "2026-01-02T00:00:00Z", "updatedAt": null}
              ]
            }
          }]
        }
      }]
    }
  }
}`

const gqlDiscussionsEmpty = `{
  "namespace": {
    "workItem": {
      "id": "gid://gitlab/WorkItem/1",
      "widgets": [{
        "discussions": {
          "pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""},
          "nodes": []
        }
      }]
    }
  }
}`

const gqlNamespaceNull = `{"namespace": null}`

const gqlDiscussionsNoWidget = `{
	"namespace": {
		"workItem": {
			"id": "gid://gitlab/WorkItem/1",
			"widgets": [{}]
		}
	}
}`

const gqlCreateNoteData = `{
  "createNote": {
    "note": {
      "id": "gid://gitlab/Note/200",
      "body": "new thread",
      "author": {"username": "carol"},
      "system": false,
      "createdAt": "2026-01-03T00:00:00Z",
      "updatedAt": null,
      "discussion": {"id": "gid://gitlab/Discussion/d2hex"}
    },
    "errors": [],
    "quickActionsStatus": {"commandNames": [], "commandsOnly": false, "messages": null, "errorMessages": null}
  }
}`

// The three plain note mutations above and below carry the empty quick
// actions status GitLab answers a body that named no command with, since it
// builds one for every note on a work item; the outputs carry none.

const gqlCreateNoteReplyData = `{
  "createNote": {
    "note": {
      "id": "gid://gitlab/Note/201",
      "body": "reply body",
      "author": {"username": "dave"},
      "system": false,
      "createdAt": "2026-01-04T00:00:00Z",
      "updatedAt": null
    },
    "errors": [],
    "quickActionsStatus": {"commandNames": [], "commandsOnly": false, "messages": null, "errorMessages": null}
  }
}`

const gqlUpdateNoteData = `{
  "updateNote": {
    "note": {
      "id": "gid://gitlab/Note/100",
      "body": "updated body",
      "author": {"username": "alice"},
      "system": false,
      "createdAt": "2026-01-01T00:00:00Z",
      "updatedAt": "2026-01-05T00:00:00Z"
    },
    "errors": [],
    "quickActionsStatus": {"commandNames": [], "commandsOnly": false, "messages": null, "errorMessages": null}
  }
}`

const gqlDestroyNoteData = `{
  "destroyNote": {
    "errors": []
  }
}`

const gqlWorkItemGIDData = `{
  "namespace": {
    "workItem": {"id": "gid://gitlab/WorkItem/1"}
  }
}`

// assertSelectsQuickActionsStatus holds a note mutation's document to the
// shared quick actions selection. The mock answers with its fixture whatever
// the document selected, so a document that dropped the selection would pass
// every assertion on the decoded status while GitLab sent none.
func assertSelectsQuickActionsStatus(t *testing.T, r *http.Request) {
	t.Helper()
	var body struct {
		Query string `json:"query"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Errorf("decode body: %v", err)
		return
	}
	if !strings.Contains(body.Query, toolutil.GraphQLQuickActionsStatusSelection) {
		t.Errorf("the note mutation does not select %q:\n%s", toolutil.GraphQLQuickActionsStatusSelection, body.Query)
	}
}

// assertNoQuickActionsStatus holds an output to carrying no quick actions
// status, which is what a body naming no command must produce although GitLab
// answers it with an empty status rather than none; label names the call.
func assertNoQuickActionsStatus(t *testing.T, label string, status *toolutil.QuickActionsStatusOutput) {
	t.Helper()
	if status != nil {
		t.Errorf("%s QuickActionsStatus = %+v, want nil for a body without a quick action", label, *status)
	}
}

// assertNoteOutput compares one converted note with the whole value it should
// hold, label naming the call that produced it, so a key read into the wrong
// field or two assignments swapped fail here rather than passing on the
// fields a case happened to name.
func assertNoteOutput(t *testing.T, label string, got, want NoteOutput) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s =\n %s\nwant\n %s", label, jsonText(t, got), jsonText(t, want))
	}
}

// jsonText renders a value the way the tool publishes it, which is the form a
// whole-value mismatch reads best in: every pointer shows what it points at.
func jsonText(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Errorf("marshal %T: %v", value, err)
		return ""
	}
	return string(data)
}

// graphqlMux creates an http.Handler that routes GraphQL requests by query content.
//
// The note update and delete guards read the note before they write it, so a
// test routing a note mutation and not the note read is answered as a caller
// naming the note's own epic is: the note is one on epic &5 of my-group, at
// that epic's address. A test about something else passes the guard that
// way, and a test routing the read itself keeps its own.
func graphqlMux(handlers map[string]http.HandlerFunc) http.Handler {
	_, update := handlers["updateNote"]
	_, destroy := handlers["destroyNote"]
	if !update && !destroy {
		return testutil.GraphQLHandler(handlers)
	}
	withGuard := map[string]http.HandlerFunc{
		"note(id": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, gqlOwnedNoteData)
		},
	}
	maps.Copy(withGuard, handlers)
	return testutil.GraphQLHandler(withGuard)
}

// gqlOwnedNoteAddress is where GitLab serves note 100 of epic &5 of my-group.
const gqlOwnedNoteAddress = "https://gitlab.example.com/groups/my-group/-/work_items/5#note_100"

// gqlOwnedNoteData is the guard's read of a note on the epic's work item.
const gqlOwnedNoteData = `{"note": {"noteableId": 1, "noteableType": "Issue", "url": "` + gqlOwnedNoteAddress + `"}}`

// TestDiscussionIDHelpers verifies the DiscussionIDHelpers handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDiscussionIDHelpers(t *testing.T) {
	if got := extractDiscussionHex("plain-id"); got != "plain-id" {
		t.Fatalf("extractDiscussionHex() = %q, want plain-id", got)
	}
	fullGID := "gid://gitlab/Discussion/d1hex"
	if got := formatDiscussionGID(fullGID); got != fullGID {
		t.Fatalf("formatDiscussionGID(full) = %q, want %q", got, fullGID)
	}
}

// --------------------------------------------------------------------------
// List
// --------------------------------------------------------------------------

// TestHandlers_Refused_CarryTheWholeHint holds every hint a call of this
// package gives to its whole text, where GitLab answers with no epic or
// refuses without naming a cause. A thread names no role to comment on an
// epic, since anybody who can read one may, unless it is locked.
func TestHandlers_Refused_CarryTheWholeHint(t *testing.T) {
	const refused = `{"data":null,"errors":[{"message":"` + toolutil.GraphQLResourceUnavailable + `"}]}`
	const noEpic = `{"data":{"namespace":null}}`
	const epic = `{"data":{"namespace":{"workItem":{"id":"gid://gitlab/WorkItem/1"}}}}`
	const notResolved = "failed to resolve epic GID; verify full_path + iid with group.epic_list"
	create := func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := Create(ctx, c, CreateInput{FullPath: testFullPath, IID: 5, Body: "note"})
		return err
	}
	addNote := func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := AddNote(ctx, c, AddNoteInput{FullPath: testFullPath, IID: 5, DiscussionID: "abc123", Body: "note"})
		return err
	}
	tests := []struct {
		name    string
		answers map[string]string
		call    func(context.Context, *gitlabclient.Client) error
		want    string
	}{
		{
			name: "list, no epic", answers: map[string]string{"workItem(iid": noEpic},
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := List(ctx, c, ListInput{FullPath: testFullPath, IID: 5})
				return err
			},
			want: "verify full_path (group path) and iid (project-scoped epic IID) with group.epic_list; epics are migrated to Work Items. Premium/Ultimate license required",
		},
		{
			name: "get, no epic", answers: map[string]string{"workItem(iid": noEpic},
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := Get(ctx, c, GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "abc123"})
				return err
			},
			want: "verify full_path + iid with group.epic_list; discussion_id may be hex (e.g. abc123) or full GID; use group.epic_discussion_list to enumerate existing discussions",
		},
		{name: "create, no epic", answers: map[string]string{"workItem(iid": noEpic}, call: create, want: notResolved},
		{
			name: "create, refused", answers: map[string]string{"workItem(iid": epic, "createNote": refused}, call: create,
			want: "the epic may be locked, or the token's user may lack the role to comment on it; epics require GitLab Premium or Ultimate",
		},
		{name: "reply, no epic", answers: map[string]string{"workItem(iid": noEpic}, call: addNote, want: notResolved},
		{
			name: "reply, refused", answers: map[string]string{"workItem(iid": epic, "createNote": refused}, call: addNote,
			want: "verify discussion_id with group.epic_discussion_list; cannot reply to a system-generated discussion, nor to any on a locked epic without the role",
		},
		{
			name: "update, refused", answers: map[string]string{"updateNote": refused},
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := UpdateNote(ctx, c, UpdateNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100, Body: "note"})
				return err
			},
			want: "only the note author or a Maintainer/Owner can edit; verify note_id with group.epic_discussion_list",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handlers := map[string]http.HandlerFunc{}
			for key, body := range tt.answers {
				handlers[key] = func(w http.ResponseWriter, _ *http.Request) { testutil.RespondJSON(w, http.StatusOK, body) }
			}
			err := tt.call(t.Context(), testutil.NewTestClient(t, graphqlMux(handlers)))
			if err == nil || !strings.HasSuffix(err.Error(), ". Suggestion: "+tt.want) {
				t.Errorf("error = %v, want it to end with the suggestion %q", err, tt.want)
			}
		})
	}
}

// TestListWith_UndeclaredPaginationVariable verifies that the list handler
// refuses to run an operation that declares fewer variables than its input can
// send, instead of sending one GitLab would discard.
//
// This is the defect the shared helper's signature exists to prevent: a
// variable an operation does not declare is ignored rather than rejected, so
// the caller would be answered with a page it did not ask for and no error.
// The discussions connection is forward-only upstream, so the document dropped
// here is the forward cursor rather than the backward pair.
//
// The shortened document is passed in rather than assigned over the package
// constant, so nothing a parallel neighbor reads changes underneath it.
func TestListWith_UndeclaredPaginationVariable(t *testing.T) {
	document := strings.Replace(queryListDiscussions, ", $after: String", "", 1)

	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
		t.Error("listWith() ran an operation that cannot receive its own cursor")
		testutil.RespondGraphQL(w, http.StatusOK, gqlDiscussionsData)
	}})

	_, err := listWith(context.Background(), testutil.NewTestClient(t, handler), document,
		ListInput{FullPath: testFullPath, IID: 5})
	if err == nil {
		t.Fatal("listWith() error = nil, want a refusal naming the missing declaration")
	}
	if !strings.Contains(err.Error(), "$after") {
		t.Errorf("listWith() error = %v, want it to name $after", err)
	}
}

// TestList_SendsTheVariablesTheCallerNamed holds the variables the list sends
// to the input: the filter and the order when they are set, and neither when
// they are not, so GitLab applies its own defaults.
func TestList_SendsTheVariablesTheCallerNamed(t *testing.T) {
	cases := []struct {
		name  string
		input ListInput
		want  map[string]any
	}{
		{
			name:  "filter and order",
			input: ListInput{FullPath: testFullPath, IID: 5, Filter: "ONLY_COMMENTS", Sort: "CREATED_DESC", GraphQLPaginationInput: toolutil.GraphQLPaginationInput{First: new(7)}},
			want:  map[string]any{"fullPath": testFullPath, "iid": "5", "filter": "ONLY_COMMENTS", "sort": "CREATED_DESC", "first": float64(7)},
		},
		{
			name:  "neither",
			input: ListInput{FullPath: testFullPath, IID: 5, GraphQLPaginationInput: toolutil.GraphQLPaginationInput{First: new(7)}},
			want:  map[string]any{"fullPath": testFullPath, "iid": "5", "first": float64(7)},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, r *http.Request) {
				if vars, err := testutil.ParseGraphQLVariables(r); err != nil || !reflect.DeepEqual(vars, tc.want) {
					t.Errorf("variables = %v (error %v), want %v", vars, err, tc.want)
				}
				testutil.RespondGraphQL(w, http.StatusOK, gqlDiscussionsData)
			}})
			if _, err := List(context.Background(), testutil.NewTestClient(t, handler), tc.input); err != nil {
				t.Fatalf("List() error = %v, want nil", err)
			}
		})
	}
}

// TestList_GraphQLErrorsAreReported verifies that a document GitLab refused is
// answered with its errors rather than as a missing epic.
//
// GitLab returns HTTP 200 with a top-level errors array and a null namespace,
// which client-go leaves for the caller to notice, so the nil check would
// otherwise blame the group path and IID for a fault in the query.
func TestList_GraphQLErrorsAreReported(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQLError(w, http.StatusOK, "Field 'discussions' doesn't accept argument 'before'")
	}})

	out, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{FullPath: testFullPath, IID: 5})
	if err == nil {
		t.Fatalf("List() = %+v, want the GraphQL errors reported", out)
	}
	if !strings.Contains(err.Error(), "doesn't accept argument") {
		t.Errorf("List() error = %v, want it to carry the GitLab message", err)
	}
	if strings.Contains(err.Error(), "not found") {
		t.Errorf("List() error = %v, want it not to blame the epic", err)
	}
}

// TestGet_GraphQLErrorsAreReported verifies that Get reports a refused document
// the same way List does.
//
// Get runs the same document through the same envelope, so a query the
// instance refused arrives at the same nil check and used to be reported as a
// missing epic, sending a caller to verify a path that was never the problem.
func TestGet_GraphQLErrorsAreReported(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQLError(w, http.StatusOK, "Field 'discussions' doesn't accept argument 'before'")
	}})

	out, err := Get(context.Background(), testutil.NewTestClient(t, handler),
		GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "abc123"})
	if err == nil {
		t.Fatalf("Get() = %+v, want the GraphQL errors reported", out)
	}
	if !strings.Contains(err.Error(), "doesn't accept argument") {
		t.Errorf("Get() error = %v, want it to carry the GitLab message", err)
	}
	if strings.Contains(err.Error(), "not found") {
		t.Errorf("Get() error = %v, want it not to blame the epic", err)
	}
}

// TestList_ForwardOnlyPaginationDropsPreviousPage verifies that a previous page
// reported by GitLab reaches neither the output nor the Markdown summary.
//
// The work item notes widget refuses before and last while paginating by
// keyset, so from its second page on it reports hasPreviousPage and a real
// startCursor. This tool has no parameter that could spend that cursor, so
// naming it would offer a model a page it can never ask for.
func TestList_ForwardOnlyPaginationDropsPreviousPage(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, strings.Replace(
			gqlDiscussionsData,
			`"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "abc", "startCursor": "xyz"}`,
			`"pageInfo": {"hasNextPage": true, "hasPreviousPage": true, "endCursor": "abc", "startCursor": "xyz"}`,
			1,
		))
	}})

	out, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{FullPath: testFullPath, IID: 5})
	if err != nil {
		t.Fatalf("List() error = %v, want nil", err)
	}
	if !out.Pagination.HasNextPage || out.Pagination.EndCursor != "abc" {
		t.Errorf("Pagination = %+v, want the forward half preserved", out.Pagination)
	}
	if md := FormatListMarkdownString(out); strings.Contains(md, "xyz") {
		t.Errorf("markdown = %q, want no start cursor on a forward-only connection", md)
	}
}

// TestHandlers_IdentifierAtZero_RefusedWithoutReachingGitLab verifies that
// every handler taking a positive identifier refuses zero itself, and that
// nothing leaves for GitLab when it does.
//
// Zero is what an omitted JSON field deserializes to, so it is the value a
// model produces when it forgets epic_iid or note_id, and `<= 0` rather than
// `< 0` is the whole of what keeps it out. The suite could not tell the two
// spellings apart before: each case asserted the bare field name, which every
// handler's API-failure hint carries as well ("verify full_path + iid with
// gitlab_epic_list"), so a guard that admitted zero still produced an error
// with the word in it and the case passed for the wrong reason. Asserting that
// no request was made states what the guard is for, rather than the shape of
// whatever came back from letting the value through.
func TestHandlers_IdentifierAtZero_RefusedWithoutReachingGitLab(t *testing.T) {
	cases := []struct {
		name string
		want string
		call func(t *testing.T, handler http.Handler) error
	}{
		{
			name: "list rejects epic_iid",
			want: wantEpicIIDRequired,
			call: func(t *testing.T, handler http.Handler) error {
				t.Helper()
				_, err := List(t.Context(), testutil.NewTestClient(t, handler),
					ListInput{FullPath: testFullPath, IID: 0})
				return err
			},
		},
		{
			name: "get rejects epic_iid",
			want: wantEpicIIDRequired,
			call: func(t *testing.T, handler http.Handler) error {
				t.Helper()
				_, err := Get(t.Context(), testutil.NewTestClient(t, handler),
					GetInput{FullPath: testFullPath, IID: 0, DiscussionID: "d1hex"})
				return err
			},
		},
		{
			name: "create rejects epic_iid",
			want: wantEpicIIDRequired,
			call: func(t *testing.T, handler http.Handler) error {
				t.Helper()
				_, err := Create(t.Context(), testutil.NewTestClient(t, handler),
					CreateInput{FullPath: testFullPath, IID: 0, Body: "test"})
				return err
			},
		},
		{
			name: "add_note rejects epic_iid",
			want: wantEpicIIDRequired,
			call: func(t *testing.T, handler http.Handler) error {
				t.Helper()
				_, err := AddNote(t.Context(), testutil.NewTestClient(t, handler),
					AddNoteInput{FullPath: testFullPath, IID: 0, DiscussionID: "d1hex", Body: "test"})
				return err
			},
		},
		{
			name: "update_note rejects epic_iid",
			want: wantEpicIIDRequired,
			call: func(t *testing.T, handler http.Handler) error {
				t.Helper()
				_, err := UpdateNote(t.Context(), testutil.NewTestClient(t, handler),
					UpdateNoteInput{FullPath: testFullPath, IID: 0, NoteID: 100, Body: "test"})
				return err
			},
		},
		{
			name: "update_note rejects note_id",
			want: wantNoteIDRequired,
			call: func(t *testing.T, handler http.Handler) error {
				t.Helper()
				_, err := UpdateNote(t.Context(), testutil.NewTestClient(t, handler),
					UpdateNoteInput{FullPath: testFullPath, IID: 5, NoteID: 0, Body: "test"})
				return err
			},
		},
		{
			name: "delete_note rejects epic_iid",
			want: wantEpicIIDRequired,
			call: func(t *testing.T, handler http.Handler) error {
				t.Helper()
				return DeleteNote(t.Context(), testutil.NewTestClient(t, handler),
					DeleteNoteInput{FullPath: testFullPath, IID: 0, NoteID: 100})
			},
		},
		{
			name: "delete_note rejects note_id",
			want: wantNoteIDRequired,
			call: func(t *testing.T, handler http.Handler) error {
				t.Helper()
				return DeleteNote(t.Context(), testutil.NewTestClient(t, handler),
					DeleteNoteInput{FullPath: testFullPath, IID: 5, NoteID: 0})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var reached atomic.Bool
			handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached.Store(true)
				testutil.RespondGraphQL(w, http.StatusOK, gqlDiscussionsData)
			})

			err := tc.call(t, handler)
			if err == nil {
				t.Fatalf("error = nil, want one containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one containing %q", err, tc.want)
			}
			if reached.Load() {
				t.Error("a request reached GitLab; the identifier guard let zero through")
			}
		})
	}
}

// TestList_NoteTimestamps_ArePublishedAsGitLabSentThem verifies that a note's
// createdAt reaches created_at, that an updatedAt GitLab sent reaches
// updated_at, and that a null updatedAt publishes nothing.
//
// Both timestamps are optional in the schema and are dereferenced behind a nil
// check, so inverting either check publishes an empty string for every note
// that carries the field and dereferences a nil pointer for every note that
// does not. Nothing asserted created_at at all until this test: it appeared
// only in Markdown cases that set it on an output literal, which exercises the
// renderer and never the decode, so the timestamp a caller uses to order a
// thread could have gone missing with the suite still green.
func TestList_NoteTimestamps_ArePublishedAsGitLabSentThem(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, gqlDiscussionsData)
	}})

	out, err := List(context.Background(), testutil.NewTestClient(t, handler),
		ListInput{FullPath: testFullPath, IID: 5})
	if err != nil {
		t.Fatalf("List() error = %v, want nil", err)
	}
	if len(out.Discussions) != 1 || len(out.Discussions[0].Notes) != 2 {
		t.Fatalf("List() = %+v, want one discussion carrying two notes", out.Discussions)
	}

	notes := out.Discussions[0].Notes
	if notes[0].CreatedAt != "2026-01-01T00:00:00Z" {
		t.Errorf("notes[0].CreatedAt = %q, want the createdAt GitLab sent", notes[0].CreatedAt)
	}
	if notes[0].UpdatedAt != "2026-01-01T00:00:00Z" {
		t.Errorf("notes[0].UpdatedAt = %q, want the updatedAt GitLab sent", notes[0].UpdatedAt)
	}
	if notes[1].CreatedAt != "2026-01-02T00:00:00Z" {
		t.Errorf("notes[1].CreatedAt = %q, want its own createdAt rather than its sibling's", notes[1].CreatedAt)
	}
	if notes[1].UpdatedAt != "" {
		t.Errorf("notes[1].UpdatedAt = %q, want nothing for a note GitLab reports no updatedAt for", notes[1].UpdatedAt)
	}
}

// TestList_NoteWithoutACreatedAt_PublishesNothingRatherThanFailing verifies
// that a note GitLab sends with a null createdAt publishes an empty created_at
// and keeps the rest of the note.
//
// createdAt is nullable on the schema even though a real note always carries
// one, so the nil check is what stands between a null and a panic in a handler
// serving a whole thread. Every fixture here carried the field, which left the
// guard evaluated one way only: it could have been dropped entirely and no
// test would have noticed until an instance sent a note without it.
func TestList_NoteWithoutACreatedAt_PublishesNothingRatherThanFailing(t *testing.T) {
	body := strings.Replace(gqlDiscussionsData, `"createdAt": "2026-01-02T00:00:00Z"`, `"createdAt": null`, 1)
	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, body)
	}})

	out, err := List(context.Background(), testutil.NewTestClient(t, handler),
		ListInput{FullPath: testFullPath, IID: 5})
	if err != nil {
		t.Fatalf("List() error = %v, want nil", err)
	}
	if len(out.Discussions) != 1 || len(out.Discussions[0].Notes) != 2 {
		t.Fatalf("List() = %+v, want one discussion carrying two notes", out.Discussions)
	}

	note := out.Discussions[0].Notes[1]
	if note.CreatedAt != "" {
		t.Errorf("CreatedAt = %q, want nothing for a note GitLab sent no createdAt for", note.CreatedAt)
	}
	if note.Body != "reply note" || note.Author != "bob" {
		t.Errorf("note = %+v, want the rest of it published regardless", note)
	}
}

// TestList_NoteIDGitLabSpelledUnparseably_KeepsTheRestOfTheThread verifies that
// a note whose GID this server cannot parse publishes id 0 and keeps its body,
// author and the notes around it.
//
// The parse is read through `err == nil` before the id is assigned, and every
// fixture handed it a well-formed GID, so the failing side of that check was
// never taken. What it decides matters more than the id it drops: the
// alternative to publishing zero would be failing the whole call, which loses
// every other note in the thread over one identifier GitLab spelled in a way
// this server did not expect.
func TestList_NoteIDGitLabSpelledUnparseably_KeepsTheRestOfTheThread(t *testing.T) {
	body := strings.Replace(gqlDiscussionsData, "gid://gitlab/Note/100", "gid://gitlab/Note/not-a-number", 1)
	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, body)
	}})

	out, err := List(context.Background(), testutil.NewTestClient(t, handler),
		ListInput{FullPath: testFullPath, IID: 5})
	if err != nil {
		t.Fatalf("List() error = %v, want nil", err)
	}
	if len(out.Discussions) != 1 || len(out.Discussions[0].Notes) != 2 {
		t.Fatalf("List() = %+v, want one discussion carrying two notes", out.Discussions)
	}

	notes := out.Discussions[0].Notes
	if notes[0].ID != 0 {
		t.Errorf("notes[0].ID = %d, want 0 for a GID that carries no integer", notes[0].ID)
	}
	if notes[0].GID != "gid://gitlab/Note/not-a-number" || !notes[0].ResourceEvent {
		t.Errorf("notes[0] gid = %q, resource_event = %t, want the global ID GitLab sent and the note marked as no note action's to address",
			notes[0].GID, notes[0].ResourceEvent)
	}
	if notes[0].Body != "first note" {
		t.Errorf("notes[0].Body = %q, want the note published regardless of its id", notes[0].Body)
	}
	if notes[1].ID != 101 {
		t.Errorf("notes[1].ID = %d, want 101; one unparseable id must not cost its siblings", notes[1].ID)
	}
}

// TestList_DiscussionID_IsWhatFollowsTheLastSeparator verifies that the
// discussion id published is the part after the final slash of the GID,
// whatever the GID looks like on either side of it.
//
// The id published here is the one a caller hands straight back to
// gitlab_get_epic_discussion and gitlab_add_epic_discussion_note, so a
// separator left on the front of it would be prefixed again into
// gid://gitlab/Discussion//d1hex and match no thread. The check that decides
// this reads `idx >= 0`, and the separator-at-the-first-character case is the
// only one where reading it as `idx > 0` answers differently: everything else
// either has the separator further along or has none at all.
func TestList_DiscussionID_IsWhatFollowsTheLastSeparator(t *testing.T) {
	cases := []struct {
		name string
		gid  string
	}{
		{name: "a full GitLab GID", gid: "gid://gitlab/Discussion/d1hex"},
		{name: "a separator at the first character", gid: "/d1hex"},
		{name: "no separator at all", gid: "d1hex"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.Replace(gqlDiscussionsData, "gid://gitlab/Discussion/d1hex", tc.gid, 1)
			handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, body)
			}})

			out, err := List(context.Background(), testutil.NewTestClient(t, handler),
				ListInput{FullPath: testFullPath, IID: 5})
			if err != nil {
				t.Fatalf("List() error = %v, want nil", err)
			}
			if len(out.Discussions) != 1 {
				t.Fatalf("List() = %+v, want one discussion", out.Discussions)
			}
			if got := out.Discussions[0].ID; got != "d1hex" {
				t.Errorf("discussion ID = %q, want d1hex from GID %q", got, tc.gid)
			}
		})
	}
}

// TestList_NamespaceWithoutAWorkItem_ReportsTheEpicMissing verifies that a
// namespace GitLab resolved but whose work item is null is reported as an epic
// that is not there.
//
// GitLab answers a group that exists and an IID that does not with a namespace
// object carrying a null workItem, which is a different body from the null
// namespace a missing group produces. Only the second was ever driven here, so
// the work item half of the guard was never evaluated true and could have been
// dropped without a failing test, leaving a nil dereference on the ordinary
// case of a caller mistyping an epic number.
func TestList_NamespaceWithoutAWorkItem_ReportsTheEpicMissing(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, `{"namespace": {"workItem": null}}`)
	}})

	out, err := List(context.Background(), testutil.NewTestClient(t, handler),
		ListInput{FullPath: testFullPath, IID: 999})
	if err == nil {
		t.Fatalf("List() = %+v, want an error naming the epic", out)
	}
	if !strings.Contains(err.Error(), "epic not found") {
		t.Errorf("List() error = %v, want it to report the epic missing", err)
	}
}

// TestGet_NamespaceWithoutAWorkItem_ReportsTheEpicMissing verifies that Get
// answers a resolved namespace with a null work item the way List does.
//
// Get runs the same document through the same envelope and reaches the same
// pair of nil checks, so the work item half was unevaluated there for the same
// reason and would fail the same way: a caller who mistyped an epic number
// would take the process down rather than be told the epic is not there.
func TestGet_NamespaceWithoutAWorkItem_ReportsTheEpicMissing(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, `{"namespace": {"workItem": null}}`)
	}})

	out, err := Get(context.Background(), testutil.NewTestClient(t, handler),
		GetInput{FullPath: testFullPath, IID: 999, DiscussionID: "d1hex"})
	if err == nil {
		t.Fatalf("Get() = %+v, want an error naming the epic", out)
	}
	if !strings.Contains(err.Error(), "epic not found") {
		t.Errorf("Get() error = %v, want it to report the epic missing", err)
	}
}

// TestCreate_CreatedNoteWithoutItsDiscussion_PublishesTheNoteAndAnEmptyThreadID
// verifies that a createNote answer omitting the discussion it opened leaves
// the thread id empty and still publishes the note.
//
// The discussion is what makes this handler a thread opener rather than a note
// adder, and it is the one field only this document selects, so it is read
// through a nil check before the GID is split. Every fixture carried it, which
// left the check evaluated one way only: dereferencing a null discussion would
// panic inside a mutating handler, after GitLab has already written the note,
// which is the worst moment for this server to stop being able to answer.
func TestCreate_CreatedNoteWithoutItsDiscussion_PublishesTheNoteAndAnEmptyThreadID(t *testing.T) {
	body := strings.Replace(gqlCreateNoteData, `"discussion": {"id": "gid://gitlab/Discussion/d2hex"}`, `"discussion": null`, 1)
	handler := graphqlMux(map[string]http.HandlerFunc{
		"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
		},
		"createNote": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, body)
		},
	})

	out, err := Create(context.Background(), testutil.NewTestClient(t, handler),
		CreateInput{FullPath: testFullPath, IID: 5, Body: "new thread"})
	if err != nil {
		t.Fatalf("Create() error = %v, want nil", err)
	}
	if out.ID != "" {
		t.Errorf("Create() ID = %q, want nothing when GitLab named no discussion", out.ID)
	}
	if len(out.Notes) != 1 || out.Notes[0].ID != 200 {
		t.Errorf("Create() Notes = %+v, want the created note published regardless", out.Notes)
	}
}

// TestCreate_Internal_IsSentOnlyWhenTheCallerSetIt verifies that opening a
// thread sends internal with the caller's value, false included, and no
// internal variable at all when the caller left it out, and that the first
// note's own flag reaches the output: GitLab opens an ordinary thread, with
// no error, for a caller who may not mark a note internal, so the answer is
// where the caller learns it.
func TestCreate_Internal_IsSentOnlyWhenTheCallerSetIt(t *testing.T) {
	tests := map[string]struct {
		internal *bool
		want     map[string]any
	}{
		"internal": {new(true), map[string]any{"noteableId": "gid://gitlab/WorkItem/1", "body": "new thread", "internal": true}},
		"ordinary": {new(false), map[string]any{"noteableId": "gid://gitlab/WorkItem/1", "body": "new thread", "internal": false}},
		"unset":    {nil, map[string]any{"noteableId": "gid://gitlab/WorkItem/1", "body": "new thread"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			internal := tt.internal != nil && *tt.internal
			created := strings.Replace(gqlCreateNoteData, `"system": false`, `"system": false, "internal": `+strconv.FormatBool(internal), 1)
			handler := graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, r *http.Request) {
					vars, err := testutil.ParseGraphQLVariables(r)
					if err != nil {
						t.Errorf("ParseGraphQLVariables error: %v", err)
					}
					if !reflect.DeepEqual(vars, tt.want) {
						t.Errorf("Create() variables = %v, want %v", vars, tt.want)
					}
					testutil.RespondGraphQL(w, http.StatusOK, created)
				},
			})

			out, err := Create(t.Context(), testutil.NewTestClient(t, handler),
				CreateInput{FullPath: testFullPath, IID: 5, Body: "new thread", Internal: tt.internal})
			if err != nil {
				t.Fatalf("Create() error = %v, want nil", err)
			}
			if len(out.Notes) != 1 || out.Notes[0].Internal != internal {
				t.Errorf("Create() Notes = %+v, want one note with internal %v", out.Notes, internal)
			}
		})
	}
}

// TestList_EveryFieldGitLabSendsIsPublished verifies each field the documents
// now select reaches the output under its own key: the thread's resolution,
// and on each note the internal and imported flags, the external author, the
// last edit, the noteable, the resolution and the web URL.
//
// Every value is distinct from every other of its kind, so a key read into the
// wrong field, or two assignments swapped, fails the whole-value comparison.
// The second note carries the nulls GitLab sends for a note nobody edited or
// resolved, which is the other side of each nil check on a user.
func TestList_EveryFieldGitLabSendsIsPublished(t *testing.T) {
	const data = `{"namespace": {"workItem": {"id": "gid://gitlab/WorkItem/1", "widgets": [{"discussions": {
		"pageInfo": {"hasNextPage": false, "endCursor": null},
		"nodes": [{
			"id": "gid://gitlab/Discussion/d1hex",
			"resolvable": true, "resolved": true, "resolvedAt": "2026-01-03T00:00:00Z", "resolvedBy": {"username": "erin"},
			"notes": {"nodes": [
				{"id": "gid://gitlab/Note/100", "body": "first note", "author": {"username": "alice"}, "system": false,
				 "internal": true, "imported": true, "externalAuthor": "reporter@example.com",
				 "createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-02T00:00:00Z",
				 "lastEditedAt": "2026-01-02T12:00:00Z", "lastEditedBy": {"username": "carol"}, "noteableId": 41, "noteableType": "Issue",
				 "resolvable": true, "resolved": true, "resolvedAt": "2026-01-03T00:00:00Z", "resolvedBy": {"username": "dave"},
				 "url": "https://gitlab.example.com/groups/my-group/-/epics/1#note_100"},
				{"id": "gid://gitlab/Note/101", "body": "reply", "author": {"username": "bob"}, "system": false,
				 "internal": false, "imported": false, "externalAuthor": null,
				 "createdAt": "2026-01-02T00:00:00Z", "updatedAt": null, "lastEditedAt": null, "lastEditedBy": null,
				 "noteableId": 41, "noteableType": "Issue", "resolvable": true, "resolved": false, "resolvedAt": null, "resolvedBy": null, "url": null}
			]}
		}]
	}}]}}}`
	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, data)
	}})

	out, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{FullPath: testFullPath, IID: 5})
	if err != nil {
		t.Fatalf("List() error = %v, want nil", err)
	}
	if len(out.Discussions) != 1 {
		t.Fatalf("len(Discussions) = %d, want 1", len(out.Discussions))
	}
	want := Output{
		ID:         "d1hex",
		Resolvable: true, Resolved: true, ResolvedAt: "2026-01-03T00:00:00Z", ResolvedBy: "erin",
		Notes: []NoteOutput{
			{
				ID: 100, GID: "gid://gitlab/Note/100", Body: "first note", Author: "alice", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-02T00:00:00Z",
				Internal: true, Imported: true, ExternalAuthor: "reporter@example.com",
				LastEditedAt: "2026-01-02T12:00:00Z", LastEditedBy: "carol",
				NoteableID: 41, NoteableType: "Issue", Resolvable: true, Resolved: true, ResolvedAt: "2026-01-03T00:00:00Z",
				ResolvedBy: "dave", URL: "https://gitlab.example.com/groups/my-group/-/epics/1#note_100",
			},
			{
				ID: 101, GID: "gid://gitlab/Note/101", Body: "reply", Author: "bob", CreatedAt: "2026-01-02T00:00:00Z",
				NoteableID: 41, NoteableType: "Issue", Resolvable: true,
			},
		},
	}
	if !reflect.DeepEqual(out.Discussions[0], want) {
		t.Errorf("List() thread =\n %s\nwant\n %s", jsonText(t, out.Discussions[0]), jsonText(t, want))
	}
}

// TestList verifies the List handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList(t *testing.T) {
	tests := []listCase{
		{
			name:  "returns discussions with correct fields",
			input: ListInput{FullPath: testFullPath, IID: 5},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlDiscussionsData)
			}}),
			check: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Discussions) != 1 {
					t.Fatalf("got %d discussions, want 1", len(out.Discussions))
				}
				d := out.Discussions[0]
				if d.ID != "d1hex" {
					t.Errorf("got ID=%q, want d1hex", d.ID)
				}
				if len(d.Notes) != 2 {
					t.Fatalf("got %d notes, want 2", len(d.Notes))
				}
				if d.Notes[0].ID != 100 {
					t.Errorf("note[0] ID=%d, want 100", d.Notes[0].ID)
				}
				if d.Notes[0].Author != "alice" {
					t.Errorf("note[0] Author=%q, want alice", d.Notes[0].Author)
				}
			},
		},
		{
			name:  "returns empty list when no discussions exist",
			input: ListInput{FullPath: testFullPath, IID: 5},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlDiscussionsEmpty)
			}}),
			check: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Discussions) != 0 {
					t.Fatalf("got %d discussions, want 0", len(out.Discussions))
				}
			},
		},
		{
			name:  "skips widgets without discussions",
			input: ListInput{FullPath: testFullPath, IID: 5},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlDiscussionsNoWidget)
			}}),
			check: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Discussions) != 0 {
					t.Fatalf("got %d discussions, want 0", len(out.Discussions))
				}
			},
		},
		{
			name:  "returns error when epic not found",
			input: ListInput{FullPath: testFullPath, IID: 999},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
			}}),
			wantErr: "epic not found",
		},
		{
			name:    "returns error when full_path is empty",
			input:   ListInput{IID: 5},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "full_path is required",
		},
		{
			name:    "returns error when iid is zero",
			input:   ListInput{FullPath: testFullPath, IID: 0},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:    "returns error when iid is negative",
			input:   ListInput{FullPath: testFullPath, IID: -1},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:  "returns error on API server error",
			input: ListInput{FullPath: testFullPath, IID: 5},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "server error", http.StatusForbidden)
			}}),
			wantErr: "epicDiscussionList",
		},
		{
			name:    "returns error on cancelled context",
			input:   ListInput{FullPath: testFullPath, IID: 5},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "context canceled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { runListCase(t, tt) })
	}
}

type listCase struct {
	name    string
	input   ListInput
	handler http.Handler
	wantErr string
	check   func(t *testing.T, out ListOutput)
}

func runListCase(t *testing.T, tt listCase) {
	t.Helper()
	client := testutil.NewTestClient(t, tt.handler)
	ctx := t.Context()
	if tt.name == "returns error on cancelled context" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		cancel()
	}
	out, err := List(ctx, client, tt.input)
	assertListCaseResult(t, out, err, tt.wantErr, tt.check)
}

func assertListCaseResult(t *testing.T, out ListOutput, err error, wantErr string, check func(t *testing.T, out ListOutput)) {
	t.Helper()
	if wantErr != "" {
		if err == nil {
			t.Fatalf("expected error containing %q, got nil", wantErr)
		}
		if !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("error %q does not contain %q", err.Error(), wantErr)
		}
		return
	}
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if check != nil {
		check(t, out)
	}
}

// --------------------------------------------------------------------------
// Get
// --------------------------------------------------------------------------

// TestGet verifies the Get handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGet(t *testing.T) {
	tests := []struct {
		name    string
		input   GetInput
		handler http.Handler
		wantErr string
		check   func(t *testing.T, out Output)
	}{
		{
			name:  "returns discussion with all notes",
			input: GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex"},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlDiscussionsData)
			}}),
			check: func(t *testing.T, out Output) {
				t.Helper()
				if out.ID != "d1hex" {
					t.Errorf("got ID=%q, want d1hex", out.ID)
				}
				if len(out.Notes) != 2 {
					t.Fatalf("got %d notes, want 2", len(out.Notes))
				}
			},
		},
		{
			name:  "returns error when discussion not found",
			input: GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "nonexistent"},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlDiscussionsData)
			}}),
			wantErr: "discussion",
		},
		{
			name:    "returns error when full_path is empty",
			input:   GetInput{IID: 5, DiscussionID: "d1hex"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "full_path is required",
		},
		{
			name:    "returns error when iid is zero",
			input:   GetInput{FullPath: testFullPath, IID: 0, DiscussionID: "d1hex"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:    "returns error when discussion_id is empty",
			input:   GetInput{FullPath: testFullPath, IID: 5},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "discussion_id is required",
		},
		{
			name:  "returns error when epic not found",
			input: GetInput{FullPath: testFullPath, IID: 999, DiscussionID: "d1hex"},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
			}}),
			wantErr: "epic not found",
		},
		{
			name:  "returns error when widgets have no discussions",
			input: GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex"},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlDiscussionsNoWidget)
			}}),
			wantErr: "discussion",
		},
		{
			name:  "returns error on API server error",
			input: GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex"},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "forbidden", http.StatusForbidden)
			}}),
			wantErr: "epicDiscussionGet",
		},
		{
			name:    "returns error on cancelled context",
			input:   GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "context canceled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			ctx := t.Context()
			if tt.name == "returns error on cancelled context" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			out, err := Get(ctx, client, tt.input)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %q does not contain %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.check != nil {
				tt.check(t, out)
			}
		})
	}
}

// --------------------------------------------------------------------------
// Create
// --------------------------------------------------------------------------

// TestCreate verifies the Create handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate(t *testing.T) {
	tests := []createDiscussionCase{
		{
			name:  "creates discussion and returns output",
			input: CreateInput{FullPath: testFullPath, IID: 5, Body: "new thread"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlCreateNoteData)
				},
			}),
			check: func(t *testing.T, out Output) {
				t.Helper()
				if out.ID != "d2hex" {
					t.Errorf("got ID=%q, want d2hex", out.ID)
				}
				if len(out.Notes) != 1 {
					t.Fatalf("got %d notes, want 1", len(out.Notes))
				}
				if out.Notes[0].ID != 200 {
					t.Errorf("note ID=%d, want 200", out.Notes[0].ID)
				}
				assertNoQuickActionsStatus(t, "Create()", out.QuickActionsStatus)
			},
		},
		{
			name:  "reports the quick action the opening note carried beside the thread",
			input: CreateInput{FullPath: testFullPath, IID: 5, Body: "new thread\n/label ~bug"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, r *http.Request) {
					assertSelectsQuickActionsStatus(t, r)
					testutil.RespondGraphQL(w, http.StatusOK, `{"createNote":{
						"note":{"id":"gid://gitlab/Note/200","body":"new thread","author":{"username":"carol"},"system":false,"createdAt":"2026-01-03T00:00:00Z","updatedAt":null,"discussion":{"id":"gid://gitlab/Discussion/d2hex"}},
						"errors":[],
						"quickActionsStatus":{"commandNames":["label"],"commandsOnly":false,"messages":["Added ~bug label."],"errorMessages":null}}}`)
				},
			}),
			check: func(t *testing.T, out Output) {
				t.Helper()
				want := Output{
					ID:                 "d2hex",
					Notes:              []NoteOutput{{ID: 200, GID: "gid://gitlab/Note/200", Body: "new thread", Author: "carol", CreatedAt: "2026-01-03T00:00:00Z"}},
					QuickActionsStatus: &toolutil.QuickActionsStatusOutput{CommandNames: []string{"label"}, Messages: []string{"Added ~bug label."}},
				}
				if !reflect.DeepEqual(out, want) {
					t.Errorf("Create() = %+v, want %+v", out, want)
				}
			},
		},
		{
			name:  "answers a body of quick actions alone with the status, no thread and no notes",
			input: CreateInput{FullPath: testFullPath, IID: 5, Body: "/label ~bug"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, `{"createNote":{"note":null,"errors":[],
						"quickActionsStatus":{"commandNames":["label"],"commandsOnly":true,"messages":["Added ~bug label."],"errorMessages":null}}}`)
				},
			}),
			check: func(t *testing.T, out Output) {
				t.Helper()
				want := Output{
					Notes:              []NoteOutput{},
					QuickActionsStatus: &toolutil.QuickActionsStatusOutput{CommandNames: []string{"label"}, CommandsOnly: true, Messages: []string{"Added ~bug label."}},
				}
				if !reflect.DeepEqual(out, want) {
					t.Errorf("Create() = %+v, want %+v", out, want)
				}
			},
		},
		{
			name:    "returns error when full_path is empty",
			input:   CreateInput{IID: 5, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "full_path is required",
		},
		{
			name:    "returns error when iid is zero",
			input:   CreateInput{FullPath: testFullPath, IID: 0, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:    "returns error when body is empty",
			input:   CreateInput{FullPath: testFullPath, IID: 5},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "body is required",
		},
		{
			name:  "returns error on GraphQL mutation errors",
			input: CreateInput{FullPath: testFullPath, IID: 5, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, `{"createNote":{"note":null,"errors":["permission denied"]}}`)
				},
			}),
			wantErr: "permission denied",
		},
		{
			name:  "returns error when resolving epic fails",
			input: CreateInput{FullPath: testFullPath, IID: 5, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
			}}),
			wantErr: "epicDiscussionCreate",
		},
		{
			name:  "returns error on createNote API error",
			input: CreateInput{FullPath: testFullPath, IID: 5, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, "forbidden", http.StatusForbidden)
				},
			}),
			wantErr: "epicDiscussionCreate",
		},
		{
			name:  "returns error when createNote returns no note",
			input: CreateInput{FullPath: testFullPath, IID: 5, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, `{"createNote":{"note":null,"errors":[]}}`)
				},
			}),
			wantErr: "no note returned",
		},
		{
			name:    "returns error on cancelled context",
			input:   CreateInput{FullPath: testFullPath, IID: 5, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "context canceled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { runCreateCase(t, tt) })
	}
}

type createDiscussionCase struct {
	name    string
	input   CreateInput
	handler http.Handler
	wantErr string
	check   func(t *testing.T, out Output)
}

func runCreateCase(t *testing.T, tt createDiscussionCase) {
	t.Helper()
	client := testutil.NewTestClient(t, tt.handler)
	ctx := t.Context()
	if tt.name == "returns error on cancelled context" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		cancel()
	}
	out, err := Create(ctx, client, tt.input)
	assertCreateCaseResult(t, out, err, tt.wantErr, tt.check)
}

func assertCreateCaseResult(t *testing.T, out Output, err error, wantErr string, check func(t *testing.T, out Output)) {
	t.Helper()
	if wantErr != "" {
		if err == nil {
			t.Fatalf("expected error containing %q, got nil", wantErr)
		}
		if !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("error %q does not contain %q", err.Error(), wantErr)
		}
		return
	}
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if check != nil {
		check(t, out)
	}
}

// --------------------------------------------------------------------------
// AddNote
// --------------------------------------------------------------------------

// TestAddNote verifies the AddNote handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestAddNote(t *testing.T) {
	tests := []struct {
		name    string
		input   AddNoteInput
		handler http.Handler
		wantErr string
		check   func(t *testing.T, out NoteOutput)
	}{
		{
			name:  "adds note and returns output",
			input: AddNoteInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex", Body: "reply body"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlCreateNoteReplyData)
				},
			}),
			check: func(t *testing.T, out NoteOutput) {
				t.Helper()
				if out.ID != 201 {
					t.Errorf("got ID=%d, want 201", out.ID)
				}
				if out.Author != "dave" {
					t.Errorf("got Author=%q, want dave", out.Author)
				}
				assertNoQuickActionsStatus(t, "AddNote()", out.QuickActionsStatus)
			},
		},
		{
			name:  "reports the quick action a reply carried beside it",
			input: AddNoteInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex", Body: "reply body\n/label ~bug"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, r *http.Request) {
					assertSelectsQuickActionsStatus(t, r)
					testutil.RespondGraphQL(w, http.StatusOK, `{"createNote":{
						"note":{"id":"gid://gitlab/Note/201","body":"reply body","author":{"username":"dave"},"system":false,"createdAt":"2026-01-04T00:00:00Z","updatedAt":null},
						"errors":[],
						"quickActionsStatus":{"commandNames":["label"],"commandsOnly":false,"messages":null,"errorMessages":["Could not apply label command."]}}}`)
				},
			}),
			check: func(t *testing.T, out NoteOutput) {
				t.Helper()
				assertNoteOutput(t, "AddNote()", out, NoteOutput{
					ID: 201, GID: "gid://gitlab/Note/201", Body: "reply body", Author: "dave", CreatedAt: "2026-01-04T00:00:00Z",
					QuickActionsStatus: &toolutil.QuickActionsStatusOutput{CommandNames: []string{"label"}, ErrorMessages: []string{"Could not apply label command."}},
				})
			},
		},
		{
			name:  "answers a reply of quick actions alone with the status and no note",
			input: AddNoteInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex", Body: "/label ~bug"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, `{"createNote":{"note":null,"errors":[],
						"quickActionsStatus":{"commandNames":["label"],"commandsOnly":true,"messages":["Added ~bug label."],"errorMessages":null}}}`)
				},
			}),
			check: func(t *testing.T, out NoteOutput) {
				t.Helper()
				assertNoteOutput(t, "AddNote()", out, NoteOutput{
					QuickActionsStatus: &toolutil.QuickActionsStatusOutput{CommandNames: []string{"label"}, CommandsOnly: true, Messages: []string{"Added ~bug label."}},
				})
			},
		},
		{
			name:    "returns error when full_path is empty",
			input:   AddNoteInput{IID: 5, DiscussionID: "d1hex", Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "full_path is required",
		},
		{
			name:    "returns error when iid is zero",
			input:   AddNoteInput{FullPath: testFullPath, IID: 0, DiscussionID: "d1hex", Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:    "returns error when discussion_id is empty",
			input:   AddNoteInput{FullPath: testFullPath, IID: 5, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "discussion_id is required",
		},
		{
			name:    "returns error when body is empty",
			input:   AddNoteInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "body is required",
		},
		{
			name:  "returns error on GraphQL mutation errors",
			input: AddNoteInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex", Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, `{"createNote":{"note":null,"errors":["forbidden"]}}`)
				},
			}),
			wantErr: "forbidden",
		},
		{
			name:  "returns error when resolving epic fails",
			input: AddNoteInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex", Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
			}}),
			wantErr: "epicDiscussionAddNote",
		},
		{
			name:  "returns error on createNote API error",
			input: AddNoteInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex", Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, "forbidden", http.StatusForbidden)
				},
			}),
			wantErr: "epicDiscussionAddNote",
		},
		{
			name:  "returns error when createNote returns no note",
			input: AddNoteInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex", Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, `{"createNote":{"note":null,"errors":[]}}`)
				},
			}),
			wantErr: "no note returned",
		},
		{
			name:    "returns error on cancelled context",
			input:   AddNoteInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex", Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "context canceled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			ctx := t.Context()
			if tt.name == "returns error on cancelled context" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			out, err := AddNote(ctx, client, tt.input)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %q does not contain %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.check != nil {
				tt.check(t, out)
			}
		})
	}
}

// --------------------------------------------------------------------------
// UpdateNote
// --------------------------------------------------------------------------

// TestCreateAndAddNote_NoteAnsweredNull_FineGrainedSessionIsToldTheNoteProbablyExists
// verifies both creations hand their client's authority to the note mutation:
// a thread or a reply answered with neither note nor status is, for a
// fine-grained token granted Work Item: Create and not what the note is read
// with, a note GitLab made and then hid, so that session is told it probably
// committed, while a classic one keeps the missing note it always read there.
func TestCreateAndAddNote_NoteAnsweredNull_FineGrainedSessionIsToldTheNoteProbablyExists(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
		},
		"createNote": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"createNote":{"note":null,"errors":[],"quickActionsStatus":null}}`)
		},
	})
	for _, tc := range []struct {
		name string
		call func(*gitlabclient.Client) error
	}{
		{name: "create", call: func(c *gitlabclient.Client) error {
			_, err := Create(context.Background(), c, CreateInput{FullPath: testFullPath, IID: 5, Body: "new thread"})
			return err
		}},
		{name: "add_note", call: func(c *gitlabclient.Client) error {
			_, err := AddNote(context.Background(), c, AddNoteInput{FullPath: testFullPath, IID: 5, DiscussionID: "d1hex", Body: "a reply"})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fineClient := testutil.NewTestClient(t, handler)
			fineClient.SetAuthority(finegrained.Unevaluated(&finegrained.Table{Version: "19.6.1-ee"}, finegrained.FallbackNone, ""))
			if err := tc.call(fineClient); !errors.Is(err, finegrained.ErrUnconfirmedWrite) {
				t.Errorf("fine-grained %s error = %v, want an unconfirmed write", tc.name, err)
			}
			err := tc.call(testutil.NewTestClient(t, handler))
			if errors.Is(err, finegrained.ErrUnconfirmedWrite) || err == nil || !strings.Contains(err.Error(), "no note returned") {
				t.Errorf("classic %s error = %v, want the missing note it always read", tc.name, err)
			}
		})
	}
}

// TestUpdateNote_NoteAnsweredNull_FineGrainedSessionIsToldTheEditProbablyCommitted
// verifies the handler hands its client's authority to the note mutation: an
// edit answered with neither note nor status is, for a fine-grained token
// granted Work Item: Update and not Work Item: Read, an edit GitLab made and
// then hid, so that session is told it probably committed, while a classic one
// keeps the deletion it always read there (issue 1103).
func TestUpdateNote_NoteAnsweredNull_FineGrainedSessionIsToldTheEditProbablyCommitted(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{"updateNote": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, `{"updateNote":{"note":null,"errors":[],"quickActionsStatus":null}}`)
	}})
	input := UpdateNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100, Body: "updated body"}

	fineClient := testutil.NewTestClient(t, handler)
	fineClient.SetAuthority(finegrained.Unevaluated(&finegrained.Table{Version: "19.4.1-ee"}, finegrained.FallbackNone, ""))
	if _, err := UpdateNote(context.Background(), fineClient, input); !errors.Is(err, finegrained.ErrUnconfirmedWrite) {
		t.Errorf("fine-grained UpdateNote() error = %v, want an unconfirmed write", err)
	}

	_, err := UpdateNote(context.Background(), testutil.NewTestClient(t, handler), input)
	if errors.Is(err, finegrained.ErrUnconfirmedWrite) || err == nil || !strings.Contains(err.Error(), "GitLab deleted the note instead of editing it") {
		t.Errorf("classic UpdateNote() error = %v, want the deletion it always read", err)
	}
}

// TestUpdateNote verifies the UpdateNote handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdateNote(t *testing.T) {
	tests := []struct {
		name    string
		input   UpdateNoteInput
		handler http.Handler
		wantErr string
		check   func(t *testing.T, out NoteOutput)
	}{
		{
			name:  "updates note and returns output",
			input: UpdateNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100, Body: "updated body"},
			handler: graphqlMux(map[string]http.HandlerFunc{"updateNote": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlUpdateNoteData)
			}}),
			check: func(t *testing.T, out NoteOutput) {
				t.Helper()
				if out.Body != "updated body" {
					t.Errorf("got Body=%q, want 'updated body'", out.Body)
				}
				if out.UpdatedAt == "" {
					t.Error("expected UpdatedAt to be set")
				}
				assertNoQuickActionsStatus(t, "UpdateNote()", out.QuickActionsStatus)
			},
		},
		{
			name:    "returns error when full_path is empty",
			input:   UpdateNoteInput{IID: 5, NoteID: 100, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "full_path is required",
		},
		{
			name:    "returns error when iid is zero",
			input:   UpdateNoteInput{FullPath: testFullPath, IID: 0, NoteID: 100, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:    "returns error when note_id is zero",
			input:   UpdateNoteInput{FullPath: testFullPath, IID: 5, NoteID: 0, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantNoteIDRequired,
		},
		{
			name:    "returns error when body is empty",
			input:   UpdateNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "body is required",
		},
		{
			name:  "returns error on GraphQL mutation errors",
			input: UpdateNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{"updateNote": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, `{"updateNote":{"note":null,"errors":["not found"]}}`)
			}}),
			wantErr: "not found",
		},
		{
			name:  "returns error on updateNote API error",
			input: UpdateNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{"updateNote": func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "forbidden", http.StatusForbidden)
			}}),
			wantErr: "epicDiscussionUpdateNote",
		},
		{
			// updateNote answers with neither a note nor a status only when it
			// deleted a note whose new body held nothing but quick actions.
			name:  "says GitLab deleted the note when the new body held only quick actions",
			input: UpdateNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100, Body: "/close"},
			handler: graphqlMux(map[string]http.HandlerFunc{"updateNote": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, `{"updateNote":{"note":null,"errors":[],"quickActionsStatus":null}}`)
			}}),
			wantErr: "epicDiscussionUpdateNote: GitLab deleted the note instead of editing it",
		},
		{
			name:  "reports the quick action the new body carried beside the note",
			input: UpdateNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100, Body: "updated body\n/close"},
			handler: graphqlMux(map[string]http.HandlerFunc{"updateNote": func(w http.ResponseWriter, r *http.Request) {
				assertSelectsQuickActionsStatus(t, r)
				testutil.RespondGraphQL(w, http.StatusOK, `{"updateNote":{
					"note":{"id":"gid://gitlab/Note/100","body":"updated body","author":{"username":"alice"},"system":false,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-05T00:00:00Z"},
					"errors":[],
					"quickActionsStatus":{"commandNames":["close"],"commandsOnly":false,"messages":["Closed this epic."],"errorMessages":null}}}`)
			}}),
			check: func(t *testing.T, out NoteOutput) {
				t.Helper()
				assertNoteOutput(t, "UpdateNote()", out, NoteOutput{
					ID: 100, GID: "gid://gitlab/Note/100", Body: "updated body", Author: "alice", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-05T00:00:00Z",
					QuickActionsStatus: &toolutil.QuickActionsStatusOutput{CommandNames: []string{"close"}, Messages: []string{"Closed this epic."}},
				})
			},
		},
		{
			name:    "returns error on cancelled context",
			input:   UpdateNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100, Body: "test"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "context canceled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			ctx := t.Context()
			if tt.name == "returns error on cancelled context" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			out, err := UpdateNote(ctx, client, tt.input)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %q does not contain %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.check != nil {
				tt.check(t, out)
			}
		})
	}
}

// --------------------------------------------------------------------------
// DeleteNote
// --------------------------------------------------------------------------

// TestDeleteNote verifies the DeleteNote handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDeleteNote(t *testing.T) {
	tests := []struct {
		name    string
		input   DeleteNoteInput
		handler http.Handler
		wantErr string
	}{
		{
			name:  "deletes note successfully",
			input: DeleteNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{"destroyNote": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlDestroyNoteData)
			}}),
		},
		{
			name:    "returns error when full_path is empty",
			input:   DeleteNoteInput{IID: 5, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "full_path is required",
		},
		{
			name:    "returns error when iid is zero",
			input:   DeleteNoteInput{FullPath: testFullPath, IID: 0, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:    "returns error when note_id is zero",
			input:   DeleteNoteInput{FullPath: testFullPath, IID: 5, NoteID: 0},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantNoteIDRequired,
		},
		{
			name:  "returns error on GraphQL mutation errors",
			input: DeleteNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{"destroyNote": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, `{"destroyNote":{"errors":["forbidden"]}}`)
			}}),
			wantErr: "forbidden",
		},
		{
			name:  "returns error on destroyNote API error",
			input: DeleteNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{"destroyNote": func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "forbidden", http.StatusForbidden)
			}}),
			wantErr: "epicDiscussionDeleteNote",
		},
		{
			// GitLab refuses a delete of a note that is gone, or that the token
			// may not delete, with HTTP 200 and a null payload, which used to
			// read as a successful delete.
			name:  "reports a refusal GitLab answers at the top level rather than a delete",
			input: DeleteNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{"destroyNote": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"data":{"destroyNote":null},"errors":[{"message":"The resource that you are attempting to access does not exist or you don't have permission to perform this action"}]}`)
			}}),
			wantErr: "epicDiscussionDeleteNote GraphQL errors: The resource that you are attempting to access does not exist",
		},
		{
			name:    "returns error on cancelled context",
			input:   DeleteNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "context canceled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			ctx := t.Context()
			if tt.name == "returns error on cancelled context" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			err := DeleteNote(ctx, client, tt.input)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %q does not contain %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// --------------------------------------------------------------------------
// Formatters
// --------------------------------------------------------------------------

// The guidance sections the three shared renderers end with, so each
// expectation below can pin the whole rendered document.
const (
	listHintsBlock = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use `group.epic_discussion_get` to view full discussion details\n"
	threadHintsBlock = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use `group.epic_discussion_add_note` to reply to this discussion\n"
	noteHintsBlock = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use `group.epic_discussion_update_note` to edit this note\n"
)

// TestFormatListMarkdownString uses table-driven subtests to pin the whole
// document the shared discussion list renderer writes: a thread per section with
// its notes quoted under their authors and the cursor line below them, and one
// sentence for an epic with no discussions.
func TestFormatListMarkdownString(t *testing.T) {
	tests := []struct {
		name  string
		input ListOutput
		want  string
	}{
		{
			name: "renders the threads with the cursor line",
			input: ListOutput{
				Discussions: []Output{
					{
						ID: "d1hex",
						Notes: []NoteOutput{
							{ID: 100, Body: "Hello", Author: "alice", CreatedAt: "2026-01-01T00:00:00Z"},
						},
					},
				},
				Pagination: toolutil.GraphQLForwardPaginationOutput{},
			},
			want: "## Epic Discussions (1)\n\n" +
				"### Discussion d1hex\n" +
				"- **@alice** (1 Jan 2026 00:00 UTC, note 100):\n" +
				"  > Hello\n\n" +
				"Showing 1 items | no more pages\n" +
				listHintsBlock,
		},
		{
			name: "names a resource event by its global ID rather than as note 0",
			input: ListOutput{
				Discussions: []Output{
					{
						ID: "0f3c9a1e",
						Notes: []NoteOutput{
							{GID: "gid://gitlab/WeightNote/0f3c9a1e", ResourceEvent: true, Body: "set weight to 3", Author: "admin", CreatedAt: "2026-01-01T00:00:00Z", System: true},
						},
					},
				},
			},
			want: "## Epic Discussions (1)\n\n" +
				"### Discussion 0f3c9a1e\n" +
				"- **@admin** (1 Jan 2026 00:00 UTC, resource event gid://gitlab/WeightNote/0f3c9a1e):\n" +
				"  > set weight to 3\n\n" +
				"Showing 1 items | no more pages\n" +
				listHintsBlock,
		},
		{
			name:  "renders empty state when no discussions",
			input: ListOutput{},
			want:  "No epic discussions found.\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatListMarkdownString(tt.input); got != tt.want {
				t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// TestFormatMarkdownString uses table-driven subtests to pin the whole card of a
// thread with notes and of one GitLab answered with none.
func TestFormatMarkdownString(t *testing.T) {
	tests := []struct {
		name  string
		input Output
		want  string
	}{
		{
			name:  "renders discussion with notes",
			input: Output{ID: "d1hex", Notes: []NoteOutput{{ID: 1, Body: "note body", Author: "bob", CreatedAt: "2026-01-01T00:00:00Z"}}},
			want: "## Discussion d1hex\n\n" +
				"- **@bob** (1 Jan 2026 00:00 UTC, note 1):\n" +
				"  > note body\n" +
				threadHintsBlock,
		},
		{
			name:  "renders empty discussion",
			input: Output{ID: "d1hex"},
			want:  "## Discussion d1hex\n" + threadHintsBlock,
		},
		{
			name: "renders what the quick actions in the opening note did after the notes",
			input: Output{
				ID:                 "d2hex",
				Notes:              []NoteOutput{{ID: 200, Body: "new thread", Author: "carol", CreatedAt: "2026-01-03T00:00:00Z"}},
				QuickActionsStatus: &toolutil.QuickActionsStatusOutput{CommandNames: []string{"label"}, Messages: []string{"Added ~bug label."}},
			},
			want: "## Discussion d2hex\n\n" +
				"- **@carol** (3 Jan 2026 00:00 UTC, note 200):\n" +
				"  > new thread\n" +
				"\n### Quick Actions\n\n" +
				"- **Commands**: /label\n" +
				"- **Applied**: Added ~bug label.\n" +
				threadHintsBlock,
		},
		{
			// A thread GitLab named no discussion for keeps its card; only a
			// status with no note means no thread was opened.
			name:  "renders a thread with no id and no quick actions as a thread",
			input: Output{Notes: []NoteOutput{{ID: 200, Body: "new thread", Author: "carol", CreatedAt: "2026-01-03T00:00:00Z"}}},
			want: "## Discussion \n\n" +
				"- **@carol** (3 Jan 2026 00:00 UTC, note 200):\n" +
				"  > new thread\n" +
				threadHintsBlock,
		},
		{
			// The shape Create answers when GitLab kept the note and named no
			// discussion for it, and the body also carried a command: the note
			// exists, so the card shows it with the commands beside it rather
			// than saying GitLab kept none.
			name: "renders a kept note GitLab named no thread for beside what its quick actions did",
			input: Output{
				Notes:              []NoteOutput{{ID: 200, Body: "new thread", Author: "carol", CreatedAt: "2026-01-03T00:00:00Z"}},
				QuickActionsStatus: &toolutil.QuickActionsStatusOutput{CommandNames: []string{"label"}, Messages: []string{"Added ~bug label."}},
			},
			want: "## Discussion \n\n" +
				"- **@carol** (3 Jan 2026 00:00 UTC, note 200):\n" +
				"  > new thread\n" +
				"\n### Quick Actions\n\n" +
				"- **Commands**: /label\n" +
				"- **Applied**: Added ~bug label.\n" +
				threadHintsBlock,
		},
		{
			// GitLab synthesizes a thread of its own for each resource event,
			// whose notes no note action can address, so the card offers no
			// reply and points at the epic and its threads, as the event's
			// note card does (issue 1304).
			name: "offers no reply on a thread of resource events",
			input: Output{
				ID: "0f3c9a1e",
				Notes: []NoteOutput{
					{GID: "gid://gitlab/WeightNote/0f3c9a1e", ResourceEvent: true, Body: "set weight to 3", Author: "admin", CreatedAt: "2026-01-01T00:00:00Z", System: true},
				},
			},
			want: "## Discussion 0f3c9a1e\n\n" +
				"- **@admin** (1 Jan 2026 00:00 UTC, resource event gid://gitlab/WeightNote/0f3c9a1e):\n" +
				"  > set weight to 3\n" +
				"\n---\n\U0001F4A1 **Next steps:**\n" +
				"- Use action 'group.epic_get' to read the epic the event changed\n" +
				"- Use action 'group.epic_discussion_list' to read the epic's threads\n",
		},
		{
			name: "keeps the reply on a thread whose notes are not all resource events",
			input: Output{
				ID: "d3hex",
				Notes: []NoteOutput{
					{GID: "gid://gitlab/WeightNote/d3hex", ResourceEvent: true, Body: "set weight to 3", Author: "admin", CreatedAt: "2026-01-01T00:00:00Z", System: true},
					{ID: 7, GID: "gid://gitlab/Note/7", Body: "why 3?", Author: "bob", CreatedAt: "2026-01-02T00:00:00Z"},
				},
			},
			want: "## Discussion d3hex\n\n" +
				"- **@admin** (1 Jan 2026 00:00 UTC, resource event gid://gitlab/WeightNote/d3hex):\n" +
				"  > set weight to 3\n" +
				"- **@bob** (2 Jan 2026 00:00 UTC, note 7):\n" +
				"  > why 3?\n" +
				threadHintsBlock,
		},
		{
			name: "renders a body of quick actions alone as the commands and no thread",
			input: Output{
				Notes:              []NoteOutput{},
				QuickActionsStatus: &toolutil.QuickActionsStatusOutput{CommandNames: []string{"label"}, CommandsOnly: true, Messages: []string{"Added ~bug label."}},
			},
			want: "## Epic Discussion: quick actions only\n\n" +
				"The body held only quick actions, so GitLab ran them and kept no note.\n\n" +
				"- **Commands**: /label\n" +
				"- **Applied**: Added ~bug label.\n" +
				quickActionsOnlyHintsBlock,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatMarkdownString(tt.input); got != tt.want {
				t.Errorf("thread card mismatch:\ngot:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// TestFormatNoteMarkdownString pins the whole card of a note somebody wrote.
func TestFormatNoteMarkdownString(t *testing.T) {
	got := FormatNoteMarkdownString(NoteOutput{ID: 1, Body: "test note", Author: "carol", CreatedAt: "2026-01-01T00:00:00Z"})

	want := "## Discussion Note #1\n\n" +
		"- **Author**: @carol\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **Body**: test note\n" +
		noteHintsBlock
	if got != want {
		t.Errorf("note card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// quickActionsOnlyHintsBlock is the next-steps section of a card answering a
// body of quick actions alone: there is no thread or note to act on, only the
// epic the commands changed.
const quickActionsOnlyHintsBlock = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'group.epic_get' to see what the quick actions changed on the epic\n" +
	"- Use action 'group.epic_discussion_list' to read the epic's threads\n"

// TestFormatNoteMarkdownString_QuickActionsAndResolution pins the note card
// of a reply or an edit: the resolution state and who resolved the note, and
// the section saying what the quick actions in the body did; and the card of
// a reply of quick actions alone, which has no note to show. A note with no id
// and no status is still a note, which is the other side of the check that
// picks the second card.
func TestFormatNoteMarkdownString_QuickActionsAndResolution(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input NoteOutput
		want  string
	}{
		{
			name: "a resolved note with a quick action",
			input: NoteOutput{
				ID: 201, Body: "reply", Author: "dave", CreatedAt: "2026-01-04T00:00:00Z",
				Resolvable: true, Resolved: true, ResolvedBy: "erin",
				QuickActionsStatus: &toolutil.QuickActionsStatusOutput{CommandNames: []string{"label"}, ErrorMessages: []string{"Could not apply label command."}},
			},
			want: "## Discussion Note #201\n\n" +
				"- **Author**: @dave\n" +
				"- **Created**: 4 Jan 2026 00:00 UTC\n" +
				"- **Resolvable**: resolved\n" +
				"- **Resolved By**: @erin\n" +
				"- **Body**: reply\n" +
				"\n### Quick Actions\n\n" +
				"- **Commands**: /label\n" +
				"- **Failed**: Could not apply label command.\n" +
				noteHintsBlock,
		},
		{
			name:  "a note with no id and no quick actions",
			input: NoteOutput{Body: "unparseable identifiers", Author: "nobody"},
			want: "## Discussion Note\n\n" +
				"- **Author**: @nobody\n" +
				"- **Body**: unparseable identifiers\n" +
				noteHintsBlock,
		},
		{
			name: "a resource event, named by its global ID with no note action offered",
			input: NoteOutput{
				GID: "gid://gitlab/LabelNote/9a8b7c6d", ResourceEvent: true,
				Body: "added ~bug label", Author: "admin", CreatedAt: "2026-01-01T00:00:00Z", System: true,
			},
			want: "## Discussion Note gid://gitlab/LabelNote/9a8b7c6d\n\n" +
				"- **Author**: @admin\n" +
				"- **Created**: 1 Jan 2026 00:00 UTC\n" +
				"- **System note**\n" +
				"- **Body**: added ~bug label\n\n" +
				"GitLab records this resource event as a note with no note ID, so no note action can read, edit or delete it.\n" +
				"\n---\n💡 **Next steps:**\n" +
				"- Use action 'group.epic_discussion_list' to read the epic's threads\n",
		},
		{
			name: "a reply of quick actions alone",
			input: NoteOutput{
				QuickActionsStatus: &toolutil.QuickActionsStatusOutput{CommandNames: []string{"label"}, CommandsOnly: true, Messages: []string{"Added ~bug label."}},
			},
			want: "## Epic Discussion Note: quick actions only\n\n" +
				"The body held only quick actions, so GitLab ran them and kept no note.\n\n" +
				"- **Commands**: /label\n" +
				"- **Applied**: Added ~bug label.\n" +
				quickActionsOnlyHintsBlock,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatNoteMarkdownString(tt.input); got != tt.want {
				t.Errorf("note card mismatch:\ngot:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// TestFormatNoteMarkdownString_InternalNote pins the card of an internal note:
// the marker is written, where the flag used to reach the view model and stop
// there, so a note only the epic's members can read carried nothing saying so.
func TestFormatNoteMarkdownString_InternalNote(t *testing.T) {
	got := FormatNoteMarkdownString(NoteOutput{ID: 3, Body: "members only", Author: "carol", CreatedAt: "2026-01-01T00:00:00Z", Internal: true})

	want := "## Discussion Note #3\n\n" +
		"- **Author**: @carol\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **Internal note**\n" +
		"- **Body**: members only\n" +
		noteHintsBlock
	if got != want {
		t.Errorf("note card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatNoteMarkdownString_SystemNote pins the card of a system note: the
// marker is written, where the view model used to drop the flag and a record
// GitLab wrote itself read as a comment somebody typed.
func TestFormatNoteMarkdownString_SystemNote(t *testing.T) {
	got := FormatNoteMarkdownString(NoteOutput{ID: 2, Body: "changed title", Author: "carol", CreatedAt: "2026-01-01T00:00:00Z", System: true})

	want := "## Discussion Note #2\n\n" +
		"- **Author**: @carol\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **System note**\n" +
		"- **Body**: changed title\n" +
		noteHintsBlock
	if got != want {
		t.Errorf("note card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// --------------------------------------------------------------------------
// --------------------------------------------------------------------------

// TestActionSpecs_CallAllRoutes validates the CallAllRoutes route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := epicDiscussionSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, graphqlSessionMux())))
	tools := []struct {
		name string
		tool string
		args map[string]any
		want string
	}{
		{"list", "gitlab_list_epic_discussions", map[string]any{"full_path": testFullPath, "epic_iid": float64(5)}, ""},
		{"get", "gitlab_get_epic_discussion", map[string]any{"full_path": testFullPath, "epic_iid": float64(5), "discussion_id": "d1hex"}, ""},
		{"create", "gitlab_create_epic_discussion", map[string]any{"full_path": testFullPath, "epic_iid": float64(5), "body": "new thread"}, ""},
		{"add_note", "gitlab_add_epic_discussion_note", map[string]any{"full_path": testFullPath, "epic_iid": float64(5), "discussion_id": "d1hex", "body": "reply"}, ""},
		{"update_note", "gitlab_update_epic_discussion_note", map[string]any{"full_path": testFullPath, "epic_iid": float64(5), "note_id": float64(100), "body": "updated"}, ""},
		{"delete_note", "gitlab_delete_epic_discussion_note", map[string]any{"full_path": testFullPath, "epic_iid": float64(5), "note_id": float64(100)}, "Successfully deleted note 100 from epic &5 in group my-group (it was at " + gqlOwnedNoteAddress + ")."},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			result, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.tool, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.tool)
			}
			if tt.want != "" {
				out, ok := result.(toolutil.DeleteOutput)
				if !ok {
					t.Fatalf("Route.Handler(%s) returned %T, want toolutil.DeleteOutput", tt.tool, result)
				}
				if out.Message != tt.want {
					t.Fatalf("delete message = %q, want %q", out.Message, tt.want)
				}
			}
		})
	}
}

// --------------------------------------------------------------------------
// MCP round-trip — meta tool
// --------------------------------------------------------------------------

// graphqlSessionMux creates a GraphQL handler for canonical route tests.
func graphqlSessionMux() http.Handler {
	return graphqlMux(map[string]http.HandlerFunc{
		"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, gqlDiscussionsData)
		},
		"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
		},
		"createNote": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, gqlCreateNoteData)
		},
		"updateNote": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, gqlUpdateNoteData)
		},
		"destroyNote": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, gqlDestroyNoteData)
		},
	})
}

// measuredListComplexity is the complexity GitLab.com reported for
// queryListDiscussions at first=100 on 2026-12-23, read from a
// queryComplexity { score } selection whose own cost of 2 is taken off. It is
// the figure the page every get sends costs, and the most a list may ask for.
const measuredListComplexity = 238

// TestQueryListDiscussions_Complexity_IsTheMeasuredFigureUnderGitLabsLimit
// verifies the list document still costs what GitLab measured it at, and that
// the figure is under the limit GitLab refuses a query above. The document is
// the one both get and list send, and GitLab charges every field under the
// discussions connection six times at a page of a hundred, so a single field
// added to a thread or a note costs six: the selection issue 968 first
// widened cost exactly 250, with nothing to spare. No other test can see it,
// since the mock judges a document by the schema, which says nothing about
// cost. When this fails because the selection changed, send the document to
// GitLab with first=100, read the figure from the refusal or from a
// queryComplexity { score } selection (whose own cost is 2), and record it.
func TestQueryListDiscussions_Complexity_IsTheMeasuredFigureUnderGitLabsLimit(t *testing.T) {
	got, err := testutil.GitLabQueryComplexity(queryListDiscussions, map[string]any{
		"fullPath": testFullPath, "iid": "1", "first": toolutil.GraphQLMaxFirst,
	})
	if err != nil {
		t.Fatalf("GitLabQueryComplexity() error = %v", err)
	}
	if got != measuredListComplexity {
		t.Errorf("queryListDiscussions costs %d at first=%d by the estimate, and GitLab measured %d: measure it again and record the figure",
			got, toolutil.GraphQLMaxFirst, measuredListComplexity)
	}
	if got > testutil.GitLabAuthenticatedMaxComplexity {
		t.Errorf("queryListDiscussions costs %d at first=%d, over the %d GitLab refuses a query above",
			got, toolutil.GraphQLMaxFirst, testutil.GitLabAuthenticatedMaxComplexity)
	}
}

// discussionNoteOwners are answers GitLab gives to what a note is on and where
// it serves the note, against epic &5 of my-group, the epic the writes name:
// the two shapes a note of the epic takes on GitLab 19.4, and two notes of
// other objects.
var discussionNoteOwners = []struct {
	name    string
	note    string
	wantErr string
}{
	{name: "a note on the epic's work item", note: `{"note": {"noteableId": 1, "noteableType": "Issue", "url": "https://gitlab.example.com/groups/my-group/-/work_items/5#note_100"}}`},
	{name: "a note made through the legacy epic route", note: `{"note": {"noteableId": 7, "noteableType": "Epic", "url": "https://gitlab.example.com/groups/my-group/-/work_items/5#note_100"}}`},
	{name: "a note on a project issue", note: `{"note": {"noteableId": 45, "noteableType": "Issue", "url": "https://gitlab.example.com/e2e-tester/probe1/-/work_items/1#note_100"}}`, wantErr: "e2e-tester/probe1/-/work_items/1#note_100"},
	{name: "a note on another epic", note: `{"note": {"noteableId": 8, "noteableType": "Epic", "url": "https://gitlab.example.com/groups/other/-/work_items/3#note_100"}}`, wantErr: "groups/other/-/work_items/3#note_100"},
}

// TestUpdateAndDeleteNote_NoteOfAnotherObject_IsRefusedBeforeAnyWrite
// verifies that the two discussion note writes act only on a note of the epic
// the caller named (issue 1301): each sent the note's global ID alone, so a
// note on a project issue or another epic was edited or deleted through an
// epic action. Each now reads the note's noteable first, refuses unless it is
// the epic, and never sends the mutation for a note it refused.
func TestUpdateAndDeleteNote_NoteOfAnotherObject_IsRefusedBeforeAnyWrite(t *testing.T) {
	for _, tt := range discussionNoteOwners {
		for _, write := range []string{"updateNote", "destroyNote"} {
			t.Run(write+"/"+tt.name, func(t *testing.T) {
				var writes atomic.Int32
				answer := map[string]string{"updateNote": gqlUpdateNoteData, "destroyNote": gqlDestroyNoteData}[write]
				client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{
					"note(id": func(w http.ResponseWriter, _ *http.Request) {
						testutil.RespondGraphQL(w, http.StatusOK, tt.note)
					},
					write: func(w http.ResponseWriter, _ *http.Request) {
						writes.Add(1)
						testutil.RespondGraphQL(w, http.StatusOK, answer)
					},
				}))
				assertDiscussionNoteOwnerOutcome(t, write, tt.wantErr, writeDiscussionNote(client, write), writes.Load())
			})
		}
	}
}

// writeDiscussionNote sends the discussion note write the mutation name
// write stands for, on note 100 of epic &5.
func writeDiscussionNote(client *gitlabclient.Client, write string) error {
	if write == "updateNote" {
		_, err := UpdateNote(context.Background(), client, UpdateNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100, Body: "updated"})
		return err
	}
	return DeleteNote(context.Background(), client, DeleteNoteInput{FullPath: testFullPath, IID: 5, NoteID: 100})
}

// assertDiscussionNoteOwnerOutcome holds one write to its case: with no
// wantErr the note is the epic's and is written once, and otherwise the write
// is refused naming wantErr and the mutation is never sent.
func assertDiscussionNoteOwnerOutcome(t *testing.T, write, wantErr string, err error, writes int32) {
	t.Helper()
	if wantErr == "" {
		if err != nil || writes != 1 {
			t.Errorf("error = %v after %d write(s), want the note written once", err, writes)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Errorf("error = %v, want a refusal naming %q", err, wantErr)
	}
	if writes != 0 {
		t.Errorf("%s was sent %d time(s) for a note the epic does not own", write, writes)
	}
}

// TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest verifies
// that the three writes of an epic discussion refuse a body that carries a
// quick action the guard asks about, before any request, the read that
// resolves the epic included, naming what the line does and how to proceed
// ([toolutil.ConfirmQuickActions]). GitLab runs such a line when it saves the
// note, so the note would move the epic to another group unasked.
func TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	const text = "Done.\n/move other-group"
	writes := map[string]func() error{
		"create": func() error {
			_, err := Create(t.Context(), client, CreateInput{FullPath: "my-group", IID: 7, Body: text})
			return err
		},
		"add_note": func() error {
			_, err := AddNote(t.Context(), client, AddNoteInput{FullPath: "my-group", IID: 7, DiscussionID: "d1", Body: text})
			return err
		},
		"update_note": func() error {
			_, err := UpdateNote(t.Context(), client, UpdateNoteInput{FullPath: "my-group", IID: 7, NoteID: 9, Body: text})
			return err
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			err := write()
			if err == nil || !strings.Contains(err.Error(), "moves the item to another project or group (`/move other-group`)") || !strings.Contains(err.Error(), "confirm=true") {
				t.Errorf("%s error = %v, want the refusal that asks about the quick action", name, err)
			}
		})
	}
}

// epicThreads serves the threads of epic &5 of my-group the way GitLab pages
// them: a page of threads in creation order, each with a page of its notes,
// and a cursor that counts the items before the next one. Each thread is the
// IDs of its notes, and the thread at index n is the discussion dn. The page
// sizes are two rather than GitLab's 100 threads and 200 notes, so that a case
// crosses a page with a handful of notes.
type epicThreads struct {
	threads [][]int64
	// answered is how many requests are answered before failure takes over,
	// and zero answers every one.
	answered int
	failure  http.HandlerFunc

	mu    sync.Mutex
	asked []string
	kept  []string
}

// epicThreadsPage is how many threads, and how many notes of a thread, one
// answer of [epicThreads] holds.
const epicThreadsPage = 2

// cursors are the two cursors each request carried, "threads/notes", in the
// order the requests came.
func (e *epicThreads) cursors() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.asked)
}

// filters are the filter and the order each request carried, "filter/sort", in
// the order the requests came.
func (e *epicThreads) filters() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.kept)
}

// serve answers a request for a page of threads.
func (e *epicThreads) serve(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Variables struct {
				FullPath   string `json:"fullPath"`
				IID        string `json:"iid"`
				After      string `json:"after"`
				NotesAfter string `json:"notesAfter"`
				Filter     string `json:"filter"`
				Sort       string `json:"sort"`
			} `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		vars := body.Variables
		if vars.FullPath != testFullPath || vars.IID != "5" {
			t.Errorf("asked for epic %q of %q, want 5 of %s", vars.IID, vars.FullPath, testFullPath)
		}
		e.mu.Lock()
		e.asked = append(e.asked, vars.After+"/"+vars.NotesAfter)
		e.kept = append(e.kept, vars.Filter+"/"+vars.Sort)
		requests := len(e.asked)
		e.mu.Unlock()
		if e.answered > 0 && requests > e.answered {
			e.failure(w, r)
			return
		}
		threads, pageInfo := pageOf(t, e.threads, vars.After)
		first, _ := strconv.Atoi(vars.After)
		nodes := make([]string, len(threads))
		for index, notes := range threads {
			nodes[index] = threadJSON(t, first+index, notes, vars.NotesAfter)
		}
		testutil.RespondGraphQL(w, http.StatusOK, `{"namespace": {"workItem": {"id": "gid://gitlab/WorkItem/1", "widgets": [{}, {"discussions": {"pageInfo": `+
			pageInfo+`, "nodes": [`+strings.Join(nodes, ",")+`]}}]}}}`)
	}
}

// threadJSON is thread index with the page of its notes that follows after.
func threadJSON(t *testing.T, index int, notes []int64, after string) string {
	t.Helper()
	page, pageInfo := pageOf(t, notes, after)
	nodes := make([]string, len(page))
	for i, id := range page {
		nodes[i] = fmt.Sprintf(`{"id": "gid://gitlab/Note/%d", "body": "note %d", "author": {"username": "alice"}}`, id, id)
	}
	return fmt.Sprintf(`{"id": "gid://gitlab/Discussion/d%d", "notes": {"pageInfo": %s, "nodes": [%s]}}`, index, pageInfo, strings.Join(nodes, ","))
}

// pageOf is the page of items that follows after, with the pageInfo GitLab
// describes it by.
func pageOf[T any](t *testing.T, items []T, after string) (page []T, pageInfo string) {
	t.Helper()
	from := 0
	if after != "" {
		var err error
		if from, err = strconv.Atoi(after); err != nil {
			t.Errorf("cursor %q is none this mock gave out", after)
		}
	}
	from = min(from, len(items))
	to := min(from+epicThreadsPage, len(items))
	if to == len(items) {
		return items[from:to], `{"hasNextPage": false, "endCursor": null}`
	}
	return items[from:to], fmt.Sprintf(`{"hasNextPage": true, "endCursor": "%d"}`, to)
}

// noteIDs are the IDs of a thread's notes, in the order it holds them.
func noteIDs(thread Output) []int64 {
	ids := make([]int64, len(thread.Notes))
	for i, note := range thread.Notes {
		ids[i] = note.ID
	}
	return ids
}

// TestGet_ReadsTheThreadWherever verifies that a thread is answered whole
// wherever it stands on the epic: past the first page of threads, which holds
// the epic's oldest, and with every note when it has more than GitLab answers
// at once. Only the thread asked for is completed, and a thread on the first
// page that fits in one page of notes still costs the one request it always
// did.
func TestGet_ReadsTheThreadWherever(t *testing.T) {
	threads := [][]int64{{1}, {2, 3, 4}, {5}, {6, 7, 8, 9, 10}, {11}}
	for _, tt := range []struct {
		thread  int
		cursors []string
	}{
		{thread: 0, cursors: []string{"/"}},
		{thread: 1, cursors: []string{"/", "/2"}},
		{thread: 3, cursors: []string{"/", "2/", "2/2", "2/4"}},
		{thread: 4, cursors: []string{"/", "2/", "4/"}},
	} {
		t.Run(strconv.Itoa(tt.thread), func(t *testing.T) {
			epic := &epicThreads{threads: threads}
			client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": epic.serve(t)}))
			out, err := Get(t.Context(), client, GetInput{FullPath: testFullPath, IID: 5, DiscussionID: fmt.Sprintf("d%d", tt.thread)})
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			if got := noteIDs(out); !slices.Equal(got, threads[tt.thread]) {
				t.Errorf("Get() answered the notes %v, want %v", got, threads[tt.thread])
			}
			if got := epic.cursors(); !slices.Equal(got, tt.cursors) {
				t.Errorf("requests carried the cursors %q, want %q", got, tt.cursors)
			}
		})
	}
}

// TestGet_ThreadOnNoPage_IsNotFoundAfterTheLast verifies that a thread is
// said not to exist only once every page has been read.
func TestGet_ThreadOnNoPage_IsNotFoundAfterTheLast(t *testing.T) {
	epic := &epicThreads{threads: [][]int64{{1}, {2}, {3}}}
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": epic.serve(t)}))
	_, err := Get(t.Context(), client, GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "d9"})
	if want := `epicDiscussionGet: discussion "d9" not found on epic &5 in group "my-group"`; err == nil || err.Error() != want {
		t.Errorf("Get() error = %v, want %q", err, want)
	}
	if got, want := epic.cursors(), []string{"/", "2/"}; !slices.Equal(got, want) {
		t.Errorf("requests carried the cursors %q, want %q", got, want)
	}
}

// TestList_AnswersWholeThreads verifies that a list answers every note of the
// threads on its page, long threads waiting on one cursor sharing the request
// that completes them, and that the pagination it publishes is still that of
// the threads.
func TestList_AnswersWholeThreads(t *testing.T) {
	threads := [][]int64{{1}, {2}, {3, 4, 5}, {6, 7, 8, 9}, {10}}
	epic := &epicThreads{threads: threads}
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": epic.serve(t)}))
	out, err := List(t.Context(), client, ListInput{FullPath: testFullPath, IID: 5, After: "2"})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	answered := make([][]int64, len(out.Discussions))
	for i, thread := range out.Discussions {
		answered[i] = noteIDs(thread)
	}
	if want := threads[2:4]; !slices.EqualFunc(answered, want, slices.Equal) {
		t.Errorf("List() answered threads of the notes %v, want %v", answered, want)
	}
	if want := (toolutil.GraphQLForwardPaginationOutput{HasNextPage: true, EndCursor: "4"}); out.Pagination != want {
		t.Errorf("pagination = %+v, want %+v", out.Pagination, want)
	}
	if got, want := epic.cursors(), []string{"2/", "2/2"}; !slices.Equal(got, want) {
		t.Errorf("requests carried the cursors %q, want %q", got, want)
	}
}

// TestList_RestOfALongThread_IsAskedForAsThePageWas verifies that the request
// completing a long thread carries the filter and the order of the page it
// completes. Under another one GitLab numbers the threads and their notes
// differently, so the cursors would point into another list.
func TestList_RestOfALongThread_IsAskedForAsThePageWas(t *testing.T) {
	epic := &epicThreads{threads: [][]int64{{1, 2, 3}}}
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": epic.serve(t)}))
	if _, err := List(t.Context(), client, ListInput{FullPath: testFullPath, IID: 5, Filter: "ONLY_COMMENTS", Sort: "CREATED_DESC"}); err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if got, want := epic.filters(), []string{"ONLY_COMMENTS/CREATED_DESC", "ONLY_COMMENTS/CREATED_DESC"}; !slices.Equal(got, want) {
		t.Errorf("requests carried the filter and the order %q, want %q", got, want)
	}
}

// TestLongThread_TheRestCannotBeRead_IsAnError verifies that neither read
// answers a thread short when the request for the rest of it fails, and that
// a walk whose next page repeats its cursor ends rather than asking again.
func TestLongThread_TheRestCannotBeRead_IsAnError(t *testing.T) {
	forbidden := func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "forbidden", http.StatusForbidden) }
	stuck := func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, `{"namespace": {"workItem": {"id": "gid://gitlab/WorkItem/1", "widgets": [{"discussions": {"pageInfo": {"hasNextPage": true, "endCursor": "2"}, "nodes": []}}]}}}`)
	}
	get := func(ctx context.Context, client *gitlabclient.Client, thread string) error {
		_, err := Get(ctx, client, GetInput{FullPath: testFullPath, IID: 5, DiscussionID: thread})
		return err
	}
	for _, tt := range []struct {
		name    string
		failure http.HandlerFunc
		read    func(ctx context.Context, client *gitlabclient.Client) error
		want    string
	}{
		{"get, the rest of the thread refused", forbidden, func(ctx context.Context, client *gitlabclient.Client) error { return get(ctx, client, "d0") }, "epicDiscussionGet"},
		{"get, the next threads refused", forbidden, func(ctx context.Context, client *gitlabclient.Client) error { return get(ctx, client, "d2") }, "epicDiscussionGet"},
		{"get, the next page repeats its cursor", stuck, func(ctx context.Context, client *gitlabclient.Client) error { return get(ctx, client, "d2") }, "epicDiscussionGet: GitLab says more follows on this epic"},
		{"list, the rest of the thread refused", forbidden, func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := List(ctx, client, ListInput{FullPath: testFullPath, IID: 5})
			return err
		}, "epicDiscussionList"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			epic := &epicThreads{threads: [][]int64{{1, 2, 3}, {4}, {5}}, answered: 1, failure: tt.failure}
			err := tt.read(t.Context(), testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": epic.serve(t)})))
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("error = %v, want one opening %q", err, tt.want)
			}
			if got := len(epic.cursors()); got != 2 {
				t.Errorf("%d requests were sent, want 2", got)
			}
		})
	}
}

// nullThreads is an answer whose list of threads is null, with the page and
// the errors member of [threadsAnswer], and nullConnection one whose notes
// widget answers the whole connection null. nullNotes is a thread whose list
// of notes is null.
const (
	nullThreads    = "a null list"
	nullConnection = "a null connection"
	nullNotes      = `{"id":"gid://gitlab/Discussion/e5","notes":{"pageInfo":{"hasNextPage":false},"nodes":null}}`
)

// TestList_NullList_IsUnknownRatherThanEmpty verifies that a list of threads
// GitLab answered null, or the connection that holds it, is not listed as an
// epic with no threads, nor a list of notes as a thread with none, and that an
// epic with no notes widget still answers a page with nothing on it.
func TestList_NullList_IsUnknownRatherThanEmpty(t *testing.T) {
	list := func(t *testing.T, answers ...threadsAnswer) (ListOutput, error) {
		t.Helper()
		return List(t.Context(), threadsInTurn(t, answers...), ListInput{FullPath: testFullPath, IID: 5})
	}
	for errs, want := range map[string]string{"": "unknown rather than none", nullReason: "Internal server error"} {
		for _, nodes := range []string{nullThreads, nullConnection} {
			t.Run(nodes+", saying "+want, func(t *testing.T) {
				out, err := list(t, threadsAnswer{nodes: nodes, errs: errs})
				if err == nil || !strings.HasPrefix(err.Error(), "epicDiscussionList") || !strings.Contains(err.Error(), want) {
					t.Errorf("List() = %+v, %v, want an error saying %q", out, err, want)
				}
			})
		}
	}
	t.Run("the notes of a thread", func(t *testing.T) {
		out, err := list(t, threadsAnswer{nodes: wholeThread + "," + nullNotes})
		if err != nil || len(out.Discussions) != 2 {
			t.Fatalf("List() = %+v, %v, want both threads", out, err)
		}
		if card := FormatListMarkdownString(out); !strings.Contains(card, "answered 1 of the threads' notes null") {
			t.Errorf("the card does not count the null list:\n%s", card)
		}
	})
	t.Run("no notes widget", func(t *testing.T) {
		client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"namespace":{"workItem":{"id":"gid://gitlab/WorkItem/1","widgets":[{}]}}}`)
		}}))
		if out, err := List(t.Context(), client, ListInput{FullPath: testFullPath, IID: 5}); err != nil || len(out.Discussions) != 0 {
			t.Errorf("List() = %+v, %v, want an empty page", out, err)
		}
	})
}

// TestGet_NullList_IsUnknownRatherThanAMissingThread verifies that a thread is
// not reported as one the epic lacks when GitLab answered the threads, or the
// connection that holds them, null, on the first read and on the one that asks
// for the rest, and that a thread whose notes are null says so.
func TestGet_NullList_IsUnknownRatherThanAMissingThread(t *testing.T) {
	for _, nodes := range []string{nullThreads, nullConnection} {
		t.Run(nodes, func(t *testing.T) {
			_, err := Get(t.Context(), threadsAnswering(t, nodes, ""), GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "d9"})
			if want := "but GitLab answered 1 of the epic's threads null with no error"; err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Get() error = %v, want one saying %q", err, want)
			}
		})
		t.Run(nodes+" when read again", func(t *testing.T) {
			_, err := Get(t.Context(), threadsInTurn(t, threadsAnswer{nodes: longThread}, threadsAnswer{nodes: nodes}), GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "c3"})
			if want := "answered 1 of the epic's threads null with no error when asked for the rest"; err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Get() error = %v, want one saying %q", err, want)
			}
		})
	}
	t.Run("the notes of the thread", func(t *testing.T) {
		out, err := Get(t.Context(), threadsAnswering(t, nullNotes, ""), GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "e5"})
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if card := FormatMarkdownString(out); !strings.Contains(card, "answered 1 of the thread's notes null") {
			t.Errorf("the card does not count the null list:\n%s", card)
		}
	})
}

// threadsAnswering is a client whose epic answers its notes widget with the
// threads in nodes, and errs, an errors member, beside them.
func threadsAnswering(t *testing.T, nodes, errs string) *gitlabclient.Client {
	t.Helper()
	return threadsInTurn(t, threadsAnswer{nodes: nodes, errs: errs})
}

// threadsAnswer is one answer of an epic's notes widget: the threads in nodes,
// next, the cursor to the page after them when one follows, and errs, an
// errors member, beside them.
type threadsAnswer struct{ nodes, next, errs string }

// threadsInTurn is a client whose epic answers each read of its notes widget
// with the next of answers. A read past the last one fails the test.
func threadsInTurn(t *testing.T, answers ...threadsAnswer) *gitlabclient.Client {
	t.Helper()
	var reads atomic.Int64
	return testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
		read := int(reads.Add(1))
		if read > len(answers) {
			t.Errorf("the notes widget was read %d times, want at most %d", read, len(answers))
			read = len(answers)
		}
		answer := answers[read-1]
		nodes := "[" + answer.nodes + "]"
		if answer.nodes == nullThreads {
			nodes = "null"
		}
		connection := fmt.Sprintf(`{"pageInfo":{"hasNextPage":%t,"endCursor":%q},"nodes":%s}`, answer.next != "", answer.next, nodes)
		if answer.nodes == nullConnection {
			connection = "null"
		}
		testutil.RespondJSON(w, http.StatusOK, fmt.Sprintf(`{"data":{"namespace":{"workItem":{"id":"gid://gitlab/WorkItem/1","widgets":[{},{"discussions":%s}]}}}%s}`, connection, answer.errs))
	}}))
}

// The threads the epic of [threadsAnswering] answers with, one of them holding
// a note GitLab answered null, one with more notes than an answer holds and
// the rest of it, and the reason GitLab gives beside a null.
const (
	wholeThread  = `{"id":"gid://gitlab/Discussion/a1","notes":{"pageInfo":{"hasNextPage":false},"nodes":[{"id":"gid://gitlab/Note/1","body":"one"}]}}`
	holedThread  = `{"id":"gid://gitlab/Discussion/b2","notes":{"pageInfo":{"hasNextPage":false},"nodes":[null,{"id":"gid://gitlab/Note/2","body":"two"}]}}`
	longThread   = `{"id":"gid://gitlab/Discussion/c3","notes":{"pageInfo":{"hasNextPage":true,"endCursor":"c1"},"nodes":[{"id":"gid://gitlab/Note/3","body":"three"}]}}`
	restOfThread = `{"id":"gid://gitlab/Discussion/c3","notes":{"pageInfo":{"hasNextPage":false},"nodes":[{"id":"gid://gitlab/Note/4","body":"four"}]}}`
	nullReason   = `,"errors":[{"message":"Internal server error"}]`
)

// TestLongThread_MissingWhenReadAgain_SaysWhy verifies that a list and a get
// whose long thread GitLab answers null when they ask for the rest of it
// report what GitLab said, or that it left a thread unresolved, and say that
// the thread was removed from the epic only when that answer is whole,
// whatever an earlier one said.
func TestLongThread_MissingWhenReadAgain_SaysWhy(t *testing.T) {
	reads := map[string]func(context.Context, *gitlabclient.Client) error{
		"list": func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := List(ctx, client, ListInput{FullPath: testFullPath, IID: 5})
			return err
		},
		"get": func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Get(ctx, client, GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "c3"})
			return err
		},
	}
	for name, read := range reads {
		for _, tt := range []struct {
			name        string
			first, rest threadsAnswer
			want        string
		}{
			{"null, with GitLab's reason", threadsAnswer{nodes: longThread}, threadsAnswer{nodes: "null", errs: nullReason}, " GraphQL errors: Internal server error; the rest of thread gid://gitlab/Discussion/c3"},
			{"null, with none", threadsAnswer{nodes: longThread}, threadsAnswer{nodes: "null"}, ": GitLab answered 1 of the epic's threads null"},
			{"gone, after an error of the first answer", threadsAnswer{nodes: longThread, errs: nullReason}, threadsAnswer{nodes: wholeThread}, ": thread gid://gitlab/Discussion/c3 is no longer on the epic"},
		} {
			t.Run(name+" "+tt.name, func(t *testing.T) {
				err := read(t.Context(), threadsInTurn(t, tt.first, tt.rest))
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("error = %v, want one saying %q", err, tt.want)
				}
			})
		}
	}
}

// TestReads_ErrorOfAnEarlierAnswer_IsKept verifies that what GitLab said it
// could not resolve in the first answer of a read is still reported when the
// answers after it are whole: a list and the get of a long thread name it, and
// a get gives it as the reason a thread was not found.
func TestReads_ErrorOfAnEarlierAnswer_IsKept(t *testing.T) {
	longInTwo := []threadsAnswer{{nodes: longThread, errs: nullReason}, {nodes: restOfThread}}
	t.Run("list", func(t *testing.T) {
		out, err := List(t.Context(), threadsInTurn(t, longInTwo...), ListInput{FullPath: testFullPath, IID: 5})
		if err != nil || len(out.Discussions) != 1 || !slices.Equal(noteIDs(out.Discussions[0]), []int64{3, 4}) {
			t.Fatalf("List() = %+v, %v, want the whole thread", out, err)
		}
		if card := FormatListMarkdownString(out); !strings.Contains(card, "GitLab answered this page in part") || !strings.Contains(card, "Internal server error") {
			t.Errorf("the card does not name what GitLab could not resolve:\n%s", card)
		}
	})
	t.Run("get, found", func(t *testing.T) {
		out, err := Get(t.Context(), threadsInTurn(t, longInTwo...), GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "c3"})
		if err != nil || !slices.Equal(noteIDs(out), []int64{3, 4}) {
			t.Fatalf("Get() = %+v, %v, want the whole thread", out, err)
		}
		card := FormatMarkdownString(out)
		if want := "GitLab could not resolve part of what was read to find this thread (epicDiscussionGet GraphQL errors: Internal server error)"; !strings.Contains(card, want) || strings.Contains(card, "this thread in part") {
			t.Errorf("the card does not say %q, or says it of the thread, which came whole:\n%s", want, card)
		}
	})
	t.Run("get, missing", func(t *testing.T) {
		_, err := Get(t.Context(), threadsInTurn(t, threadsAnswer{nodes: wholeThread, next: "2", errs: nullReason}, threadsAnswer{nodes: holedThread}), GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "d9"})
		if err == nil || !strings.Contains(err.Error(), "Internal server error") {
			t.Errorf("Get() error = %v, want GitLab's reason", err)
		}
	})
}

// TestList_NullThreadsAndNotes_AreLeftOutAndNamed verifies that a thread or a
// note GitLab answered null is left out rather than published as one of empty
// values, that the card says how many are missing or why, and that a page of
// nothing but nulls is an error rather than an epic with no threads.
func TestList_NullThreadsAndNotes_AreLeftOutAndNamed(t *testing.T) {
	for _, tt := range []struct {
		name, nodes, errs string
		notes             [][]int64
		want              []string
	}{
		{"a thread", "null," + wholeThread, "", [][]int64{{1}}, []string{"answered 1 of the page's items null"}},
		{"a note", wholeThread + "," + holedThread, "", [][]int64{{1}, {2}}, []string{"answered 1 of the threads' notes null"}},
		{"both", "null," + holedThread, "", [][]int64{{2}}, []string{"1 of the page's items null", "1 of the threads' notes null"}},
		{"with GitLab's reason", holedThread, nullReason, [][]int64{{2}}, []string{"Internal server error"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := List(t.Context(), threadsAnswering(t, tt.nodes, tt.errs), ListInput{FullPath: testFullPath, IID: 5})
			if err != nil {
				t.Fatalf("List() error = %v", err)
			}
			answered := make([][]int64, len(out.Discussions))
			for i, thread := range out.Discussions {
				answered[i] = noteIDs(thread)
			}
			if !slices.EqualFunc(answered, tt.notes, slices.Equal) {
				t.Errorf("List() answered threads of the notes %v, want %v", answered, tt.notes)
			}
			card := FormatListMarkdownString(out)
			for _, want := range append(tt.want, "GitLab answered this page in part") {
				if !strings.Contains(card, want) {
					t.Errorf("the card does not carry %q:\n%s", want, card)
				}
			}
		})
	}
	t.Run("nothing else", func(t *testing.T) {
		if out, err := List(t.Context(), threadsAnswering(t, "null", ""), ListInput{FullPath: testFullPath, IID: 5}); err == nil || !strings.Contains(err.Error(), "answered 1 of the page's items null") {
			t.Errorf("List() = %+v, %v, want an error saying the threads are unknown", out, err)
		}
	})
}

// TestGet_AnswerWithNulls_FindsTheThreadOrSaysWhy verifies that a thread is
// found past the ones GitLab answered null, that its card names the notes it
// lacks or what GitLab said it could not resolve, and that a thread missing
// from such answers is reported by GitLab's reason, or as one that may be
// among the null threads of every page read, rather than as one that does not
// exist. A null note is of a thread that came, so it leaves no such doubt.
func TestGet_AnswerWithNulls_FindsTheThreadOrSaysWhy(t *testing.T) {
	for _, tt := range []struct{ name, errs, want string }{
		{"a null note", "", "answered 1 of the thread's notes null"},
		{"beside an error", nullReason, "GitLab answered this thread in part (epicDiscussionGet GraphQL errors: Internal server error)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := Get(t.Context(), threadsAnswering(t, "null,"+holedThread, tt.errs), GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "b2"})
			if err != nil || !slices.Equal(noteIDs(out), []int64{2}) {
				t.Fatalf("Get() = %+v, %v, want the thread of note 2", out, err)
			}
			if card := FormatMarkdownString(out); !strings.Contains(card, tt.want) {
				t.Errorf("the card does not carry %q:\n%s", tt.want, card)
			}
		})
	}
	t.Run("missing beside an error", func(t *testing.T) {
		_, err := Get(t.Context(), threadsAnswering(t, "null", nullReason), GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "d9"})
		if err == nil || !strings.Contains(err.Error(), "Internal server error") {
			t.Errorf("Get() error = %v, want GitLab's reason", err)
		}
	})
	t.Run("missing beside null threads", func(t *testing.T) {
		client := threadsInTurn(t, threadsAnswer{nodes: "null," + holedThread, next: "2"}, threadsAnswer{nodes: "null," + wholeThread})
		_, err := Get(t.Context(), client, GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "d9"})
		if want := "but GitLab answered 2 of the epic's threads null with no error, so it may be one of those"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Get() error = %v, want one saying %q", err, want)
		}
	})
	t.Run("missing beside a null note", func(t *testing.T) {
		_, err := Get(t.Context(), threadsAnswering(t, holedThread, ""), GetInput{FullPath: testFullPath, IID: 5, DiscussionID: "d9"})
		if err == nil || !strings.Contains(err.Error(), `discussion "d9" not found on epic`) || strings.Contains(err.Error(), "null") {
			t.Errorf("Get() error = %v, want one saying only that the thread is not on the epic", err)
		}
	})
}
