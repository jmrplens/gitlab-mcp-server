// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epicnotes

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

const (
	testFullPath = "my-group"

	// GraphQL response for a notes widget with two notes across one discussion.
	gqlNotesData = `{
		"namespace": {
			"workItem": {
				"id": "gid://gitlab/WorkItem/1",
				"widgets": [{
					"discussions": {
						"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": null, "startCursor": null},
						"nodes": [{
							"notes": {
								"nodes": [
									{"id": "gid://gitlab/Note/100", "body": "This looks good", "author": {"id": "gid://gitlab/User/5", "name": "Alice Example", "username": "alice", "webUrl": "https://gitlab.example.com/alice", "avatarUrl": "https://gitlab.example.com/avatar/alice.png"}, "system": false, "createdAt": "2026-01-15T10:00:00Z", "updatedAt": "2026-01-15T10:00:00Z",
										"internal": true, "imported": true, "externalAuthor": "reporter@example.com",
										"lastEditedAt": "2026-01-15T10:30:00Z", "lastEditedBy": {"id": "gid://gitlab/User/7", "username": "carol"},
										"noteableId": 41, "noteableType": "Issue", "resolvable": true, "resolved": true, "resolvedAt": "2026-01-15T11:00:00Z",
										"resolvedBy": {"id": "gid://gitlab/User/8", "username": "dave"},
										"url": "https://gitlab.example.com/groups/my-group/-/epics/1#note_100"},
									{"id": "gid://gitlab/Note/101", "body": "changed the description", "author": {"id": "gid://gitlab/User/1", "name": "Administrator", "username": "admin"}, "system": true, "createdAt": "2026-01-15T12:00:00Z", "updatedAt": "2026-01-15T12:00:00Z",
										"internal": false, "imported": false, "externalAuthor": null,
										"lastEditedAt": null, "lastEditedBy": null, "noteableId": 41, "noteableType": "Issue", "resolvable": false, "resolved": false, "resolvedAt": null, "resolvedBy": null, "url": null}
								]
							}
						}]
					}
				}]
			}
		}
	}`

	// GraphQL response with no notes.
	gqlNotesEmptyData = `{
		"namespace": {
			"workItem": {
				"id": "gid://gitlab/WorkItem/1",
				"widgets": [{
					"discussions": {
						"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": null, "startCursor": null},
						"nodes": []
					}
				}]
			}
		}
	}`

	// GraphQL response whose work item has a widget without discussions.
	gqlNotesNoDiscussionWidget = `{
		"namespace": {
			"workItem": {
				"id": "gid://gitlab/WorkItem/1",
				"widgets": [{}]
			}
		}
	}`

	// GraphQL response for namespace not found.
	gqlNamespaceNull = `{"namespace": null}`

	// GraphQL response for a group that exists and holds no epic with that IID,
	// which is the other half of the not-found check: GitLab answers the
	// namespace and leaves the work item null.
	gqlWorkItemNull = `{"namespace": {"workItem": null}}`

	// GraphQL response carrying the values the converters have a fallback for:
	// a note whose id is not a global ID and which carries no timestamps, whose
	// author's id does not parse either, beside a note whose author GitLab sent
	// with no id at all.
	gqlNotesSparseData = `{
		"namespace": {
			"workItem": {
				"id": "gid://gitlab/WorkItem/1",
				"widgets": [{
					"discussions": {
						"pageInfo": {"hasNextPage": false, "endCursor": null},
						"nodes": [{
							"notes": {
								"nodes": [
									{"id": "not-a-global-id", "body": "unparseable identifiers", "author": {"id": "also-not-a-global-id", "name": "Nobody", "username": "nobody"}, "system": false, "createdAt": null, "updatedAt": null},
									{"id": "gid://gitlab/Note/103", "body": "author without an id", "author": {"id": "", "name": "Ghost", "username": "ghost"}, "system": false, "createdAt": "2026-01-18T09:00:00Z", "updatedAt": "2026-01-18T09:30:00Z"}
								]
							}
						}]
					}
				}]
			}
		}
	}`

	// GraphQL response for createNote mutation. The body named no command, and
	// GitLab answers it with an empty quick actions status all the same, since
	// it builds one for every note on a work item; the output carries none.
	gqlCreateNoteData = `{
		"createNote": {
			"note": {"id": "gid://gitlab/Note/200", "body": "New comment", "author": {"id": "gid://gitlab/User/5", "name": "Alice Example", "username": "alice"}, "system": false, "createdAt": "2026-01-16T10:00:00Z", "updatedAt": "2026-01-16T10:00:00Z"},
			"errors": [],
			"quickActionsStatus": {"commandNames": [], "commandsOnly": false, "messages": null, "errorMessages": null}
		}
	}`

	// GraphQL response for updateNote mutation, with the empty status of a
	// new body that named no command.
	gqlUpdateNoteData = `{
		"updateNote": {
			"note": {"id": "gid://gitlab/Note/100", "body": "Updated comment", "author": {"id": "gid://gitlab/User/5", "name": "Alice Example", "username": "alice"}, "system": false, "createdAt": "2026-01-15T10:00:00Z", "updatedAt": "2026-01-16T11:00:00Z"},
			"errors": [],
			"quickActionsStatus": {"commandNames": [], "commandsOnly": false, "messages": null, "errorMessages": null}
		}
	}`

	// GraphQL response for a createNote whose body carried text and a quick
	// action: GitLab keeps the note and reports what the command did.
	gqlCreateNoteWithQuickActionData = `{
		"createNote": {
			"note": {"id": "gid://gitlab/Note/201", "body": "Triaged", "author": {"id": "gid://gitlab/User/5", "name": "Alice Example", "username": "alice"}, "system": false, "createdAt": "2026-01-16T10:00:00Z", "updatedAt": "2026-01-16T10:00:00Z"},
			"errors": [],
			"quickActionsStatus": {"commandNames": ["label"], "commandsOnly": false, "messages": ["Added ~bug label."], "errorMessages": null}
		}
	}`

	// GraphQL response for a createNote whose body held only a quick action:
	// GitLab runs it and keeps no note.
	gqlCreateNoteCommandsOnlyData = `{
		"createNote": {
			"note": null,
			"errors": [],
			"quickActionsStatus": {"commandNames": ["label"], "commandsOnly": true, "messages": ["Added ~bug label."], "errorMessages": null}
		}
	}`

	// GraphQL response for an updateNote whose new body held only a quick
	// action: GitLab runs it, deletes the note, and says nothing more.
	gqlUpdateNoteDeletedData = `{
		"updateNote": {
			"note": null,
			"errors": [],
			"quickActionsStatus": null
		}
	}`

	// GraphQL response for destroyNote mutation.
	gqlDestroyNoteData = `{
		"destroyNote": {
			"errors": []
		}
	}`

	// GraphQL response for resolveWorkItemGID.
	gqlWorkItemGIDData = `{
		"namespace": {
			"workItem": {
				"id": "gid://gitlab/WorkItem/1"
			}
		}
	}`
)

// graphqlMux creates a handler that routes GraphQL requests by query content.
//
// The update and delete guards read the note before they write it, so a test
// routing a note mutation and not the note read is answered as a caller
// naming the note's own epic is: the note is one on epic &1 of my-group, at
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

// gqlOwnedNoteAddress is where GitLab serves note 100 of epic &1 of my-group.
const gqlOwnedNoteAddress = "https://gitlab.example.com/groups/my-group/-/work_items/1#note_100"

// gqlOwnedNoteData is the guard's read of a note on the epic's work item.
const gqlOwnedNoteData = `{"note": {"noteableId": 1, "noteableType": "Issue", "url": "` + gqlOwnedNoteAddress + `"}}`

// assertGraphQLVariables holds the variables of the request the mock received to
// the whole map the handler should have sent, label naming the call that sent
// it.
//
// It is the one place this package reads a request rather than a response, and
// every handler here needs it for the same reason: each builds its variables
// from two inputs of one type, so a pair written into each other's key is a
// request GitLab would act on for another object while the mock, which answers
// from a fixture, replies exactly as it did before. The pinned schema the test
// transport validates against cannot see it either, since it judges the
// document and the names of its variables and never the values under them.
//
// The whole map is compared rather than one key at a time, so a variable
// dropped or invented fails here as well as one carrying the wrong value.
//
// It runs on the httptest server's goroutine, so it reports with t.Errorf and
// leaves the caller to answer the request; a t.Fatal here would abort that
// goroutine rather than the test.
func assertGraphQLVariables(t *testing.T, r *http.Request, label string, want map[string]any) {
	t.Helper()
	var body struct {
		Variables map[string]any `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Errorf("%s: decode body: %v", label, err)
		return
	}
	if !reflect.DeepEqual(body.Variables, want) {
		t.Errorf("%s variables = %v, want %v", label, body.Variables, want)
	}
}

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

// TestCreate_EpicNotResolved_ReturnsTheReason verifies that a note whose epic
// cannot be resolved is refused under the create operation, with the
// resolution hint when GitLab answers with no epic and without it when it
// rejects the lookup. Epics are work items, so the lookup is a GraphQL POST
// rather than a REST GET, and nothing is created when it fails.
func TestCreate_EpicNotResolved_ReturnsTheReason(t *testing.T) {
	tests := []struct {
		name    string
		handler http.Handler
		wantErr string
		hinted  bool
	}{
		{
			name: "graphql error",
			handler: graphqlMux(map[string]http.HandlerFunc{"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "bad request", http.StatusBadRequest)
			}}),
			wantErr: "epicNoteCreate",
		},
		{
			name: "missing epic",
			handler: graphqlMux(map[string]http.HandlerFunc{"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
			}}),
			wantErr: `epic not found in group "my-group" with IID 1`,
			hinted:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			_, err := Create(t.Context(), client, CreateInput{FullPath: testFullPath, IID: 1, Body: "note"})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Create() error = %v, want one containing %q", err, tt.wantErr)
			}
			if hinted := strings.Contains(err.Error(), "failed to resolve epic GID; verify full_path + iid with group.epic_list"); hinted != tt.hinted {
				t.Errorf("Create() error = %q, hinted = %t, want %t", err.Error(), hinted, tt.hinted)
			}
		})
	}
}

// TestHandlers_Refused_CarryTheWholeHint holds every hint a call of this
// package gives to its whole text, where GitLab answers with no epic or
// refuses without naming a cause. A note names no role to comment on an epic,
// since anybody who can read one may, unless it is locked.
func TestHandlers_Refused_CarryTheWholeHint(t *testing.T) {
	const refused = `{"data":null,"errors":[{"message":"` + toolutil.GraphQLResourceUnavailable + `"}]}`
	const noEpic = `{"data":` + gqlNamespaceNull + `}`
	const epic = `{"data":` + gqlWorkItemGIDData + `}`
	tests := []struct {
		name    string
		answers map[string]string
		call    func(context.Context, *gitlabclient.Client) error
		want    string
	}{
		{
			name: "list, no epic", answers: map[string]string{"workItem(iid": noEpic},
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := List(ctx, c, ListInput{FullPath: testFullPath, IID: 1})
				return err
			},
			want: "verify full_path (group path) and iid (epic IID) with group.epic_list; epics are migrated to Work Items. Premium/Ultimate license required",
		},
		{
			name: "get, no epic", answers: map[string]string{"workItem(iid": noEpic},
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := Get(ctx, c, GetInput{FullPath: testFullPath, IID: 1, NoteID: 100})
				return err
			},
			want: "verify full_path + iid with group.epic_list; verify note_id (numeric) with group.epic_note_list; system-generated notes may have restricted access",
		},
		{
			name: "create, no epic", answers: map[string]string{"workItem(iid": noEpic},
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := Create(ctx, c, CreateInput{FullPath: testFullPath, IID: 1, Body: "note"})
				return err
			},
			want: "failed to resolve epic GID; verify full_path + iid with group.epic_list",
		},
		{
			name: "create, refused", answers: map[string]string{"workItem(iid": epic, "createNote": refused},
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := Create(ctx, c, CreateInput{FullPath: testFullPath, IID: 1, Body: "note"})
				return err
			},
			want: "the epic may be locked, or the token's user may lack the role to comment on it; epics require GitLab Premium or Ultimate",
		},
		{
			name: "update, refused", answers: map[string]string{"updateNote": refused},
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := Update(ctx, c, UpdateInput{FullPath: testFullPath, IID: 1, NoteID: 100, Body: "note"})
				return err
			},
			want: "only the note author or a Maintainer/Owner can edit; verify note_id with group.epic_note_list; system notes cannot be edited",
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
// The discussions connection this query pages is forward-only upstream, so the
// document dropped here is the forward cursor rather than the backward pair.
//
// The shortened document is passed in rather than assigned over the package
// constant, so nothing a parallel neighbor reads changes underneath it.
func TestListWith_UndeclaredPaginationVariable(t *testing.T) {
	document := strings.Replace(queryListWorkItemNotes, ", $after: String", "", 1)

	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
		t.Error("listWith() ran an operation that cannot receive its own cursor")
		testutil.RespondGraphQL(w, http.StatusOK, gqlNotesData)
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

// TestList_SendsTheVariablesTheCallerNamed verifies that the group path, the
// epic IID and the cursor pair reach GitLab as the document declares them: the
// IID as a String, and the page size and cursor the pagination input resolved
// to.
//
// Nothing else in the layered defenses can see this. A variable map has no
// branch, so neither the mutation nor the condition gate notices a path written
// into iid or a cursor left behind, and the validating transport judges the
// document and the names of its variables rather than the values carried under
// them.
func TestList_SendsTheVariablesTheCallerNamed(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, r *http.Request) {
		assertGraphQLVariables(t, r, "List()", map[string]any{
			"fullPath": testFullPath,
			"iid":      "5",
			"filter":   "ONLY_COMMENTS",
			"sort":     "CREATED_DESC",
			"first":    float64(7),
			"after":    "cursor-1",
		})
		testutil.RespondGraphQL(w, http.StatusOK, gqlNotesData)
	}})

	_, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{
		FullPath: testFullPath,
		IID:      5,
		Filter:   "ONLY_COMMENTS",
		Sort:     "CREATED_DESC",
		First:    new(7),
		After:    "cursor-1",
	})
	if err != nil {
		t.Fatalf("List() error = %v, want nil", err)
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
		GetInput{FullPath: testFullPath, IID: 5, NoteID: 7})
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
			gqlNotesData,
			`"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": null, "startCursor": null}`,
			`"pageInfo": {"hasNextPage": true, "hasPreviousPage": true, "endCursor": "next", "startCursor": "prev"}`,
			1,
		))
	}})

	out, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{FullPath: testFullPath, IID: 5})
	if err != nil {
		t.Fatalf("List() error = %v, want nil", err)
	}
	if !out.Pagination.HasNextPage || out.Pagination.EndCursor != "next" {
		t.Errorf("Pagination = %+v, want the forward half preserved", out.Pagination)
	}
	md := FormatListMarkdown(out)
	if strings.Contains(md, "prev page cursor") || strings.Contains(md, "prev") {
		t.Errorf("markdown = %q, want no previous page on a forward-only connection", md)
	}
}

// TestList verifies the List handler.
// Every note this package reads comes over GraphQL, so the call under test is
// a POST of the notes widget document.
// It asserts the returned output matches the expected fields.
//
// Every case the handler must refuse before reaching GitLab is served by
// [testutil.ForbiddenHandler] and names the message it wants: with a mock that
// answers anything, a guard loosened from "must be > 0" to "must not be
// negative" still produced an error, because the zero IID reached GitLab and
// GitLab said no.
func TestList(t *testing.T) {
	tests := []struct {
		name            string
		input           ListInput
		handler         http.Handler
		cancelFn        bool
		wantErr         bool
		wantErrContains string
		validate        func(t *testing.T, out ListOutput)
	}{
		{
			name:  "returns notes with correct fields",
			input: ListInput{FullPath: testFullPath, IID: 1},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlNotesData)
				},
			}),
			validate: func(t *testing.T, out ListOutput) {
				t.Helper()
				assertEpicNotesList(t, out)
			},
		},
		{
			name:  "returns empty list when no notes exist",
			input: ListInput{FullPath: testFullPath, IID: 1},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlNotesEmptyData)
				},
			}),
			validate: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Notes) != 0 {
					t.Errorf("len(Notes) = %d, want 0", len(out.Notes))
				}
			},
		},
		{
			name:  "skips widgets without discussions",
			input: ListInput{FullPath: testFullPath, IID: 1},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlNotesNoDiscussionWidget)
				},
			}),
			validate: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Notes) != 0 {
					t.Errorf("len(Notes) = %d, want 0", len(out.Notes))
				}
			},
		},
		{
			name:  "surfaces a note whose ids and timestamps GitLab left unset",
			input: ListInput{FullPath: testFullPath, IID: 1},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlNotesSparseData)
				},
			}),
			validate: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Notes) != 2 {
					t.Fatalf("len(Notes) = %d, want 2", len(out.Notes))
				}
				assertEpicNote(t, "Notes[0]", out.Notes[0], Output{
					GID:    "not-a-global-id",
					Body:   "unparseable identifiers",
					Author: &NoteUserOutput{Username: "nobody", Name: "Nobody"},
				})
				assertEpicNote(t, "Notes[1]", out.Notes[1], Output{
					ID:        103,
					GID:       "gid://gitlab/Note/103",
					Body:      "author without an id",
					Author:    &NoteUserOutput{Username: "ghost", Name: "Ghost"},
					CreatedAt: "2026-01-18T09:00:00Z",
					UpdatedAt: "2026-01-18T09:30:00Z",
				})
			},
		},
		{
			name:  "returns error when the namespace does not exist",
			input: ListInput{FullPath: testFullPath, IID: 999},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
				},
			}),
			wantErr:         true,
			wantErrContains: `epic not found in group "my-group" with IID 999`,
		},
		{
			name:  "returns error when the group holds no epic with that iid",
			input: ListInput{FullPath: testFullPath, IID: 999},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemNull)
				},
			}),
			wantErr:         true,
			wantErrContains: `epic not found in group "my-group" with IID 999`,
		},
		{
			name:            "returns error when full_path is empty",
			input:           ListInput{IID: 1},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "full_path is required",
		},
		{
			name:            "returns error when iid is zero",
			input:           ListInput{FullPath: testFullPath},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "epic_iid is required",
		},
		{
			name:            "returns error when iid is negative",
			input:           ListInput{FullPath: testFullPath, IID: -1},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "epic_iid is required",
		},
		{
			name:  "returns error on API server error",
			input: ListInput{FullPath: testFullPath, IID: 1},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, "internal error", http.StatusForbidden)
				},
			}),
			wantErr: true,
		},
		{
			name:            "returns error on cancelled context",
			input:           ListInput{FullPath: testFullPath, IID: 1},
			handler:         testutil.ForbiddenHandler(t),
			cancelFn:        true,
			wantErr:         true,
			wantErrContains: "context canceled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			ctx := context.Background()
			if tt.cancelFn {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			out, err := List(ctx, client, tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("List() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && tt.wantErrContains != "" && !strings.Contains(err.Error(), tt.wantErrContains) {
				t.Errorf("List() error = %v, want it to contain %q", err, tt.wantErrContains)
			}
			if tt.validate != nil {
				tt.validate(t, out)
			}
		})
	}
}

// assertEpicNotesList pins every value the two-note fixture carries, and pins
// it whole.
//
// A converter that reads a neighboring key has no branch for either gate to
// flip, so the only thing that can catch it is an expectation naming every
// field: rotating the author's name, web URL and avatar URL through each other
// left the whole suite green while the assertions here were a username and an
// ID. The author's four values differ from each other for that reason. The two
// timestamps in this fixture do not, since GitLab writes both at once on a note
// nobody has edited; the pair that a swapped assignment shows up in is the
// update mutation's, whose created and updated moments are a day apart.
// gqlNotesResourceEventData is an epic's notes widget holding a comment and
// the two notes GitLab synthesizes when a weight is set and a label added:
// their global IDs end in the hexadecimal discussion ID, not a number, which
// is how GitLab's NoteType answers every resource event note.
const gqlNotesResourceEventData = `{
	"namespace": {
		"workItem": {
			"id": "gid://gitlab/WorkItem/1",
			"widgets": [{
				"discussions": {
					"pageInfo": {"hasNextPage": false, "endCursor": null},
					"nodes": [
						{"notes": {"nodes": [{"id": "gid://gitlab/WeightNote/0f3c9a1e5b7d2468ace0f3c9a1e5b7d2468ace01", "body": "set weight to 3", "author": {"id": "gid://gitlab/User/1", "name": "Administrator", "username": "admin"}, "system": true, "createdAt": "2026-01-15T12:00:00Z", "updatedAt": "2026-01-15T12:00:00Z"}]}},
						{"notes": {"nodes": [{"id": "gid://gitlab/LabelNote/9a8b7c6d5e4f30211a2b3c4d5e6f708192a3b4c5", "body": "added ~bug label", "author": {"id": "gid://gitlab/User/1", "name": "Administrator", "username": "admin"}, "system": true, "createdAt": "2026-01-15T12:05:00Z", "updatedAt": "2026-01-15T12:05:00Z"}]}},
						{"notes": {"nodes": [{"id": "gid://gitlab/Note/104", "body": "a comment", "author": {"id": "gid://gitlab/User/5", "name": "Alice Example", "username": "alice"}, "system": false, "createdAt": "2026-01-15T12:10:00Z", "updatedAt": "2026-01-15T12:10:00Z"}]}}
					]
				}
			}]
		}
	}
}`

// TestList_ResourceEventNotes_CarryTheirGlobalIDAndNoNoteID verifies that a
// note GitLab synthesizes from a resource event is published with the global
// ID GitLab gave it and marked as a resource event, while a comment beside it
// keeps its number (issue 1304).
//
// The converter kept a note's ID only when the global ID parsed as a number,
// so every weight, label, state, milestone and iteration event on an epic was
// published as note 0: an ID GitLab never assigned, shared by all of them,
// and one a model then handed to the note actions, which address nothing by
// it.
func TestList_ResourceEventNotes_CarryTheirGlobalIDAndNoNoteID(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, gqlNotesResourceEventData)
		},
	})

	out, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{FullPath: testFullPath, IID: 1})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(out.Notes) != 3 {
		t.Fatalf("len(Notes) = %d, want 3", len(out.Notes))
	}
	admin := &NoteUserOutput{ID: 1, Username: "admin", Name: "Administrator"}
	assertEpicNote(t, "Notes[0]", out.Notes[0], Output{
		GID:           "gid://gitlab/WeightNote/0f3c9a1e5b7d2468ace0f3c9a1e5b7d2468ace01",
		ResourceEvent: true,
		Body:          "set weight to 3",
		Author:        admin,
		CreatedAt:     "2026-01-15T12:00:00Z",
		UpdatedAt:     "2026-01-15T12:00:00Z",
		System:        true,
	})
	assertEpicNote(t, "Notes[1]", out.Notes[1], Output{
		GID:           "gid://gitlab/LabelNote/9a8b7c6d5e4f30211a2b3c4d5e6f708192a3b4c5",
		ResourceEvent: true,
		Body:          "added ~bug label",
		Author:        admin,
		CreatedAt:     "2026-01-15T12:05:00Z",
		UpdatedAt:     "2026-01-15T12:05:00Z",
		System:        true,
	})
	assertEpicNote(t, "Notes[2]", out.Notes[2], Output{
		ID:        104,
		GID:       "gid://gitlab/Note/104",
		Body:      "a comment",
		Author:    &NoteUserOutput{ID: 5, Username: "alice", Name: "Alice Example"},
		CreatedAt: "2026-01-15T12:10:00Z",
		UpdatedAt: "2026-01-15T12:10:00Z",
	})
}

func assertEpicNotesList(t *testing.T, out ListOutput) {
	t.Helper()
	if len(out.Notes) != 2 {
		t.Fatalf("len(Notes) = %d, want 2", len(out.Notes))
	}
	assertEpicNote(t, "Notes[0]", out.Notes[0], wantFixtureNote100())
	assertEpicNote(t, "Notes[1]", out.Notes[1], Output{
		ID:           101,
		GID:          "gid://gitlab/Note/101",
		Body:         "changed the description",
		Author:       &NoteUserOutput{ID: 1, Username: "admin", Name: "Administrator"},
		CreatedAt:    "2026-01-15T12:00:00Z",
		UpdatedAt:    "2026-01-15T12:00:00Z",
		System:       true,
		NoteableID:   41,
		NoteableType: "Issue",
	})
}

// wantFixtureNote100 is the output note 100 of gqlNotesData converts to. Its
// fixture sets every field the note selection reads to a value no other field
// holds, so a key read into the wrong field, or two assignments swapped, shows
// up in the comparison.
func wantFixtureNote100() Output {
	return Output{
		ID:   100,
		GID:  "gid://gitlab/Note/100",
		Body: "This looks good",
		Author: &NoteUserOutput{
			ID:        5,
			Username:  "alice",
			Name:      "Alice Example",
			WebURL:    "https://gitlab.example.com/alice",
			AvatarURL: "https://gitlab.example.com/avatar/alice.png",
		},
		CreatedAt:      "2026-01-15T10:00:00Z",
		UpdatedAt:      "2026-01-15T10:00:00Z",
		System:         false,
		Internal:       true,
		Imported:       true,
		ExternalAuthor: "reporter@example.com",
		LastEditedAt:   "2026-01-15T10:30:00Z",
		LastEditedBy:   &NoteUserOutput{ID: 7, Username: "carol"},
		NoteableID:     41,
		NoteableType:   "Issue",
		Resolvable:     true,
		Resolved:       true,
		ResolvedAt:     "2026-01-15T11:00:00Z",
		ResolvedBy:     &NoteUserOutput{ID: 8, Username: "dave"},
		URL:            "https://gitlab.example.com/groups/my-group/-/epics/1#note_100",
	}
}

// authorObj builds a canonical author object carrying just a username, for use
// in Markdown formatter test fixtures.
func authorObj(username string) *NoteUserOutput {
	return &NoteUserOutput{Username: username}
}

// assertEpicNote compares one converted note with the whole value it should
// hold, label naming which note failed. The comparison is of the whole value,
// the three user objects and the quick actions status included, so a field
// read from the wrong GraphQL key, or two assignments swapped, fails here
// rather than passing on the fields a test happened to name.
func assertEpicNote(t *testing.T, label string, got, want Output) {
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

// TestGet_SendsTheVariablesTheCallerNamed verifies that the group path and the
// epic IID reach GitLab under the names the document declares, beside the page
// size Get pins for itself because it reads the whole widget and matches the
// note locally.
//
// Get sends both identifiers as strings, so the two written into each other's
// key is a document the schema still accepts and a request GitLab would answer
// for a group named after a number. Nothing else here can see it: the matching
// loop reads the fixture the mock replies with whatever was asked, so the note
// is found and every assertion downstream of it holds.
func TestGet_SendsTheVariablesTheCallerNamed(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, r *http.Request) {
		assertGraphQLVariables(t, r, "Get()", map[string]any{
			"fullPath": testFullPath,
			"iid":      "5",
			"first":    float64(toolutil.GraphQLMaxFirst),
		})
		testutil.RespondGraphQL(w, http.StatusOK, gqlNotesData)
	}})

	_, err := Get(context.Background(), testutil.NewTestClient(t, handler),
		GetInput{FullPath: testFullPath, IID: 5, NoteID: 100})
	if err != nil {
		t.Fatalf("Get() error = %v, want nil", err)
	}
}

// TestGet verifies the Get handler.
// Get runs the list document and matches by note ID, so the call under test is
// the same GraphQL POST TestList drives.
// It asserts the returned output matches the expected fields.
func TestGet(t *testing.T) {
	tests := []struct {
		name            string
		input           GetInput
		handler         http.Handler
		cancelFn        bool
		wantErr         bool
		wantErrContains string
		validate        func(t *testing.T, out Output)
	}{
		{
			name:  "returns note with all fields populated",
			input: GetInput{FullPath: testFullPath, IID: 1, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlNotesData)
				},
			}),
			validate: func(t *testing.T, out Output) {
				t.Helper()
				assertEpicNote(t, "Get()", out, wantFixtureNote100())
			},
		},
		{
			name:  "returns error when note not found",
			input: GetInput{FullPath: testFullPath, IID: 1, NoteID: 999},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlNotesData)
				},
			}),
			wantErr:         true,
			wantErrContains: `note 999 not found on epic &1 in group "my-group"`,
		},
		{
			name:            "returns error when full_path is empty",
			input:           GetInput{IID: 1, NoteID: 100},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "full_path is required",
		},
		{
			name:            "returns error when iid is zero",
			input:           GetInput{FullPath: testFullPath, NoteID: 100},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "epic_iid is required",
		},
		{
			name:            "returns error when note_id is zero",
			input:           GetInput{FullPath: testFullPath, IID: 1},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "note_id is required",
		},
		{
			name:  "returns error when the namespace does not exist",
			input: GetInput{FullPath: testFullPath, IID: 999, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
				},
			}),
			wantErr:         true,
			wantErrContains: `epic not found in group "my-group" with IID 999`,
		},
		{
			name:  "returns error when the group holds no epic with that iid",
			input: GetInput{FullPath: testFullPath, IID: 999, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemNull)
				},
			}),
			wantErr:         true,
			wantErrContains: `epic not found in group "my-group" with IID 999`,
		},
		{
			name:  "returns error when widgets have no discussions",
			input: GetInput{FullPath: testFullPath, IID: 1, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlNotesNoDiscussionWidget)
				},
			}),
			wantErr: true,
		},
		{
			name:  "returns error on API server error",
			input: GetInput{FullPath: testFullPath, IID: 1, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, "forbidden", http.StatusForbidden)
				},
			}),
			wantErr: true,
		},
		{
			name:            "returns error on cancelled context",
			input:           GetInput{FullPath: testFullPath, IID: 1, NoteID: 100},
			handler:         testutil.ForbiddenHandler(t),
			cancelFn:        true,
			wantErr:         true,
			wantErrContains: "context canceled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			ctx := context.Background()
			if tt.cancelFn {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			out, err := Get(ctx, client, tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Get() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && tt.wantErrContains != "" && !strings.Contains(err.Error(), tt.wantErrContains) {
				t.Errorf("Get() error = %v, want it to contain %q", err, tt.wantErrContains)
			}
			if tt.validate != nil {
				tt.validate(t, out)
			}
		})
	}
}

// TestCreate_SendsTheResolvedEpicAndTheBody verifies that the createNote
// mutation carries the work item GID the lookup resolved under noteableId and
// the caller's text under body.
//
// NoteableID is a custom scalar, so both values are strings the schema accepts
// in either position: swapped, the mutation would attach a note whose text is
// an epic's GID to a noteable named after the caller's comment, and the mock
// would answer with the same created note either way.
func TestCreate_SendsTheResolvedEpicAndTheBody(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
		},
		"createNote": func(w http.ResponseWriter, r *http.Request) {
			assertGraphQLVariables(t, r, "Create()", map[string]any{
				"noteableId": "gid://gitlab/WorkItem/1",
				"body":       "New comment",
			})
			testutil.RespondGraphQL(w, http.StatusOK, gqlCreateNoteData)
		},
	})

	_, err := Create(context.Background(), testutil.NewTestClient(t, handler),
		CreateInput{FullPath: testFullPath, IID: 5, Body: "New comment"})
	if err != nil {
		t.Fatalf("Create() error = %v, want nil", err)
	}
}

// TestCreate_Internal_IsSentAsTheCallerSetIt verifies that the createNote
// mutation carries internal with the value the caller gave, false included,
// and that the note's own flag reaches the output: GitLab posts an ordinary
// note, with no error, for a caller who may not mark one internal, so the
// answer is where the caller learns it.
func TestCreate_Internal_IsSentAsTheCallerSetIt(t *testing.T) {
	for name, internal := range map[string]bool{"internal": true, "ordinary": false} {
		t.Run(name, func(t *testing.T) {
			created := strings.Replace(gqlCreateNoteData, `"system": false`, `"system": false, "internal": `+strconv.FormatBool(internal), 1)
			handler := graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, r *http.Request) {
					assertGraphQLVariables(t, r, "Create()", map[string]any{
						"noteableId": "gid://gitlab/WorkItem/1",
						"body":       "New comment",
						"internal":   internal,
					})
					testutil.RespondGraphQL(w, http.StatusOK, created)
				},
			})

			out, err := Create(t.Context(), testutil.NewTestClient(t, handler),
				CreateInput{FullPath: testFullPath, IID: 5, Body: "New comment", Internal: &internal})
			if err != nil {
				t.Fatalf("Create() error = %v, want nil", err)
			}
			if out.Internal != internal {
				t.Errorf("Create() Internal = %v, want %v", out.Internal, internal)
			}
		})
	}
}

// TestCreate verifies the Create handler.
// The call under test is two GraphQL POSTs: the work item lookup that resolves
// the epic's GID, then the createNote mutation.
// It asserts the returned output matches the expected fields.
func TestCreate(t *testing.T) {
	tests := []struct {
		name            string
		input           CreateInput
		handler         http.Handler
		cancelFn        bool
		wantErr         bool
		wantErrContains string
		validate        func(t *testing.T, out Output)
	}{
		{
			name:  "creates note and returns output",
			input: CreateInput{FullPath: testFullPath, IID: 1, Body: "New comment"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlCreateNoteData)
				},
			}),
			validate: func(t *testing.T, out Output) {
				t.Helper()
				assertEpicNote(t, "Create()", out, Output{
					ID:        200,
					GID:       "gid://gitlab/Note/200",
					Body:      "New comment",
					Author:    &NoteUserOutput{ID: 5, Username: "alice", Name: "Alice Example"},
					CreatedAt: "2026-01-16T10:00:00Z",
					UpdatedAt: "2026-01-16T10:00:00Z",
				})
			},
		},
		{
			name:  "reports the quick action a note carried beside the note",
			input: CreateInput{FullPath: testFullPath, IID: 1, Body: "Triaged\n/label ~bug"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, r *http.Request) {
					assertSelectsQuickActionsStatus(t, r)
					testutil.RespondGraphQL(w, http.StatusOK, gqlCreateNoteWithQuickActionData)
				},
			}),
			validate: func(t *testing.T, out Output) {
				t.Helper()
				assertEpicNote(t, "Create()", out, Output{
					ID:        201,
					GID:       "gid://gitlab/Note/201",
					Body:      "Triaged",
					Author:    &NoteUserOutput{ID: 5, Username: "alice", Name: "Alice Example"},
					CreatedAt: "2026-01-16T10:00:00Z",
					UpdatedAt: "2026-01-16T10:00:00Z",
					QuickActionsStatus: &toolutil.QuickActionsStatusOutput{
						CommandNames: []string{"label"},
						Messages:     []string{"Added ~bug label."},
					},
				})
			},
		},
		{
			name:  "answers a body of quick actions alone with the status and no note",
			input: CreateInput{FullPath: testFullPath, IID: 1, Body: "/label ~bug"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlCreateNoteCommandsOnlyData)
				},
			}),
			validate: func(t *testing.T, out Output) {
				t.Helper()
				assertEpicNote(t, "Create()", out, Output{
					QuickActionsStatus: &toolutil.QuickActionsStatusOutput{
						CommandNames: []string{"label"},
						CommandsOnly: true,
						Messages:     []string{"Added ~bug label."},
					},
				})
			},
		},
		{
			name:            "returns error when full_path is empty",
			input:           CreateInput{IID: 1, Body: "note"},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "full_path is required",
		},
		{
			name:            "returns error when iid is zero",
			input:           CreateInput{FullPath: testFullPath, Body: "note"},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "epic_iid is required",
		},
		{
			name:            "returns error when body is empty",
			input:           CreateInput{FullPath: testFullPath, IID: 1},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "body is required",
		},
		{
			name:  "returns error on GraphQL mutation errors",
			input: CreateInput{FullPath: testFullPath, IID: 1, Body: "note"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, `{"createNote": {"note": null, "errors": ["Body is too short"]}}`)
				},
			}),
			wantErr: true,
		},
		{
			name:  "returns error when resolving epic fails",
			input: CreateInput{FullPath: testFullPath, IID: 1, Body: "note"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
				},
			}),
			wantErr: true,
		},
		{
			name:  "returns error on createNote API error",
			input: CreateInput{FullPath: testFullPath, IID: 1, Body: "note"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, "forbidden", http.StatusForbidden)
				},
			}),
			wantErr: true,
		},
		{
			name:  "returns error when createNote returns no note",
			input: CreateInput{FullPath: testFullPath, IID: 1, Body: "note"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"createNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, `{"createNote":{"note":null,"errors":[]}}`)
				},
			}),
			wantErr: true,
		},
		{
			name:            "returns error on cancelled context",
			input:           CreateInput{FullPath: testFullPath, IID: 1, Body: "note"},
			handler:         testutil.ForbiddenHandler(t),
			cancelFn:        true,
			wantErr:         true,
			wantErrContains: "context canceled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			ctx := context.Background()
			if tt.cancelFn {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			out, err := Create(ctx, client, tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Create() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && tt.wantErrContains != "" && !strings.Contains(err.Error(), tt.wantErrContains) {
				t.Errorf("Create() error = %v, want it to contain %q", err, tt.wantErrContains)
			}
			if tt.validate != nil {
				tt.validate(t, out)
			}
		})
	}
}

// TestUpdate_SendsTheNoteTheCallerNamed verifies that the updateNote mutation
// edits the note note_id names and carries the caller's text under body.
//
// The input holds two identifiers of one type and only one of them belongs in
// the GID, so a mutation built from the epic IID beside it would edit whatever
// note happens to carry that number. The IID and the note ID differ here for
// that reason, and the mock answers with its fixture whichever GID it was sent.
func TestUpdate_SendsTheNoteTheCallerNamed(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{"updateNote": func(w http.ResponseWriter, r *http.Request) {
		assertGraphQLVariables(t, r, "Update()", map[string]any{
			"id":   "gid://gitlab/Note/100",
			"body": "Updated",
		})
		testutil.RespondGraphQL(w, http.StatusOK, gqlUpdateNoteData)
	}})

	_, err := Update(context.Background(), testutil.NewTestClient(t, handler),
		UpdateInput{FullPath: testFullPath, IID: 1, NoteID: 100, Body: "Updated"})
	if err != nil {
		t.Fatalf("Update() error = %v, want nil", err)
	}
}

// TestCreate_NoteAnsweredNull_FineGrainedSessionIsToldTheNoteProbablyExists
// verifies the creation hands its client's authority to the note mutation: a
// note answered with neither note nor status is, for a fine-grained token
// granted Work Item: Create and not what the note is read with, a note GitLab
// made and then hid, so that session is told it probably committed, while a
// classic one keeps the missing note it always read there.
func TestCreate_NoteAnsweredNull_FineGrainedSessionIsToldTheNoteProbablyExists(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
		},
		"createNote": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"createNote":{"note":null,"errors":[],"quickActionsStatus":null}}`)
		},
	})
	input := CreateInput{FullPath: testFullPath, IID: 5, Body: "New comment"}

	fineClient := testutil.NewTestClient(t, handler)
	fineClient.SetAuthority(finegrained.Unevaluated(&finegrained.Table{Version: "19.6.1-ee"}, finegrained.FallbackNone, ""))
	if _, err := Create(context.Background(), fineClient, input); !errors.Is(err, finegrained.ErrUnconfirmedWrite) {
		t.Errorf("fine-grained Create() error = %v, want an unconfirmed write", err)
	}

	_, err := Create(context.Background(), testutil.NewTestClient(t, handler), input)
	if errors.Is(err, finegrained.ErrUnconfirmedWrite) || err == nil || !strings.Contains(err.Error(), "no note returned") {
		t.Errorf("classic Create() error = %v, want the missing note it always read", err)
	}
}

// TestUpdate_NoteAnsweredNull_FineGrainedSessionIsToldTheEditProbablyCommitted
// verifies the handler hands its client's authority to the note mutation: an
// edit answered with neither note nor status is, for a fine-grained token
// granted Work Item: Update and not Work Item: Read, an edit GitLab made and
// then hid, so that session is told it probably committed, while a classic one
// keeps the deletion it always read there (issue 1103).
func TestUpdate_NoteAnsweredNull_FineGrainedSessionIsToldTheEditProbablyCommitted(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{"updateNote": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, gqlUpdateNoteDeletedData)
	}})
	input := UpdateInput{FullPath: testFullPath, IID: 1, NoteID: 100, Body: "Updated"}

	fineClient := testutil.NewTestClient(t, handler)
	fineClient.SetAuthority(finegrained.Unevaluated(&finegrained.Table{Version: "19.4.1-ee"}, finegrained.FallbackNone, ""))
	if _, err := Update(context.Background(), fineClient, input); !errors.Is(err, finegrained.ErrUnconfirmedWrite) {
		t.Errorf("fine-grained Update() error = %v, want an unconfirmed write", err)
	}

	_, err := Update(context.Background(), testutil.NewTestClient(t, handler), input)
	if errors.Is(err, finegrained.ErrUnconfirmedWrite) || err == nil || !strings.Contains(err.Error(), "GitLab deleted the note instead of editing it") {
		t.Errorf("classic Update() error = %v, want the deletion it always read", err)
	}
}

// TestUpdate verifies the Update handler.
// The call under test is the updateNote GraphQL mutation, which takes the note
// GID directly and so needs no work item lookup.
// It asserts the returned output matches the expected fields.
func TestUpdate(t *testing.T) {
	tests := []struct {
		name            string
		input           UpdateInput
		handler         http.Handler
		cancelFn        bool
		wantErr         bool
		wantErrContains string
		validate        func(t *testing.T, out Output)
	}{
		{
			// The fixture's two timestamps differ, so an edited note keeps the
			// moment it was written and reports the moment it was changed.
			name:  "updates note and returns output",
			input: UpdateInput{FullPath: testFullPath, IID: 1, NoteID: 100, Body: "Updated"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"updateNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlUpdateNoteData)
				},
			}),
			validate: func(t *testing.T, out Output) {
				t.Helper()
				assertEpicNote(t, "Update()", out, Output{
					ID:        100,
					GID:       "gid://gitlab/Note/100",
					Body:      "Updated comment",
					Author:    &NoteUserOutput{ID: 5, Username: "alice", Name: "Alice Example"},
					CreatedAt: "2026-01-15T10:00:00Z",
					UpdatedAt: "2026-01-16T11:00:00Z",
				})
			},
		},
		{
			name:  "reports the quick action the new body carried beside the note",
			input: UpdateInput{FullPath: testFullPath, IID: 1, NoteID: 100, Body: "Updated comment\n/close"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"updateNote": func(w http.ResponseWriter, r *http.Request) {
					assertSelectsQuickActionsStatus(t, r)
					testutil.RespondGraphQL(w, http.StatusOK, `{"updateNote": {
						"note": {"id": "gid://gitlab/Note/100", "body": "Updated comment", "author": {"id": "gid://gitlab/User/5", "name": "Alice Example", "username": "alice"}, "system": false, "createdAt": "2026-01-15T10:00:00Z", "updatedAt": "2026-01-16T11:00:00Z"},
						"errors": [],
						"quickActionsStatus": {"commandNames": ["close"], "commandsOnly": false, "messages": null, "errorMessages": ["Could not apply close command."]}
					}}`)
				},
			}),
			validate: func(t *testing.T, out Output) {
				t.Helper()
				assertEpicNote(t, "Update()", out, Output{
					ID:        100,
					GID:       "gid://gitlab/Note/100",
					Body:      "Updated comment",
					Author:    &NoteUserOutput{ID: 5, Username: "alice", Name: "Alice Example"},
					CreatedAt: "2026-01-15T10:00:00Z",
					UpdatedAt: "2026-01-16T11:00:00Z",
					QuickActionsStatus: &toolutil.QuickActionsStatusOutput{
						CommandNames:  []string{"close"},
						ErrorMessages: []string{"Could not apply close command."},
					},
				})
			},
		},
		{
			name:  "says GitLab deleted the note when the new body held only quick actions",
			input: UpdateInput{FullPath: testFullPath, IID: 1, NoteID: 100, Body: "/close"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"updateNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlUpdateNoteDeletedData)
				},
			}),
			wantErr:         true,
			wantErrContains: "epicNoteUpdate: GitLab deleted the note instead of editing it",
		},
		{
			name:            "returns error when full_path is empty",
			input:           UpdateInput{IID: 1, NoteID: 100, Body: "x"},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "full_path is required",
		},
		{
			name:            "returns error when iid is zero",
			input:           UpdateInput{FullPath: testFullPath, NoteID: 100, Body: "x"},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "epic_iid is required",
		},
		{
			name:            "returns error when note_id is zero",
			input:           UpdateInput{FullPath: testFullPath, IID: 1, Body: "x"},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "note_id is required",
		},
		{
			name:            "returns error when body is empty",
			input:           UpdateInput{FullPath: testFullPath, IID: 1, NoteID: 100},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "body is required",
		},
		{
			name:  "returns error on GraphQL mutation errors",
			input: UpdateInput{FullPath: testFullPath, IID: 1, NoteID: 100, Body: "x"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"updateNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, `{"updateNote": {"note": null, "errors": ["Permission denied"]}}`)
				},
			}),
			wantErr: true,
		},
		{
			name:  "returns error on updateNote API error",
			input: UpdateInput{FullPath: testFullPath, IID: 1, NoteID: 100, Body: "x"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"updateNote": func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, "forbidden", http.StatusForbidden)
				},
			}),
			wantErr: true,
		},
		{
			name:  "reports a refusal GitLab answers at the top level as that refusal",
			input: UpdateInput{FullPath: testFullPath, IID: 1, NoteID: 100, Body: "x"},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"updateNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, http.StatusOK, `{"data":{"updateNote":null},"errors":[{"message":"The resource that you are attempting to access does not exist or you don't have permission to perform this action"}]}`)
				},
			}),
			wantErr:         true,
			wantErrContains: "epicNoteUpdate GraphQL errors: The resource that you are attempting to access does not exist",
		},
		{
			name:            "returns error on cancelled context",
			input:           UpdateInput{FullPath: testFullPath, IID: 1, NoteID: 100, Body: "x"},
			handler:         testutil.ForbiddenHandler(t),
			cancelFn:        true,
			wantErr:         true,
			wantErrContains: "context canceled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			ctx := context.Background()
			if tt.cancelFn {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			out, err := Update(ctx, client, tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Update() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && tt.wantErrContains != "" && !strings.Contains(err.Error(), tt.wantErrContains) {
				t.Errorf("Update() error = %v, want it to contain %q", err, tt.wantErrContains)
			}
			if tt.validate != nil {
				tt.validate(t, out)
			}
		})
	}
}

// TestDelete_SendsTheNoteTheCallerNamed verifies that the destroyNote mutation
// removes the note note_id names.
//
// It is the Update case with less around it: this handler decodes the
// mutation's errors and no note at all, so a GID built from the epic IID beside
// note_id destroys another note and the caller is still told the deletion
// succeeded. The IID and the note ID differ here so the request says which of
// them was read.
func TestDelete_SendsTheNoteTheCallerNamed(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{"destroyNote": func(w http.ResponseWriter, r *http.Request) {
		assertGraphQLVariables(t, r, "Delete()", map[string]any{"id": "gid://gitlab/Note/100"})
		testutil.RespondGraphQL(w, http.StatusOK, gqlDestroyNoteData)
	}})

	if err := Delete(context.Background(), testutil.NewTestClient(t, handler),
		DeleteInput{FullPath: testFullPath, IID: 1, NoteID: 100}); err != nil {
		t.Fatalf("Delete() error = %v, want nil", err)
	}
}

// TestDelete verifies the Delete handler.
// The call under test is the destroyNote GraphQL mutation.
// It asserts that a refused deletion is reported and an accepted one is not.
func TestDelete(t *testing.T) {
	tests := []struct {
		name            string
		input           DeleteInput
		handler         http.Handler
		cancelFn        bool
		wantErr         bool
		wantErrContains string
	}{
		{
			name:  "deletes note successfully",
			input: DeleteInput{FullPath: testFullPath, IID: 1, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"destroyNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlDestroyNoteData)
				},
			}),
		},
		{
			name:            "returns error when full_path is empty",
			input:           DeleteInput{IID: 1, NoteID: 100},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "full_path is required",
		},
		{
			name:            "returns error when iid is zero",
			input:           DeleteInput{FullPath: testFullPath, NoteID: 100},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "epic_iid is required",
		},
		{
			name:            "returns error when note_id is zero",
			input:           DeleteInput{FullPath: testFullPath, IID: 1},
			handler:         testutil.ForbiddenHandler(t),
			wantErr:         true,
			wantErrContains: "note_id is required",
		},
		{
			name:  "returns error on GraphQL mutation errors",
			input: DeleteInput{FullPath: testFullPath, IID: 1, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"destroyNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, `{"destroyNote": {"errors": ["Permission denied"]}}`)
				},
			}),
			wantErr: true,
		},
		{
			name:  "returns error on destroyNote API error",
			input: DeleteInput{FullPath: testFullPath, IID: 1, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"destroyNote": func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, "forbidden", http.StatusForbidden)
				},
			}),
			wantErr: true,
		},
		{
			// GitLab refuses a delete of a note that is gone, or that the token
			// may not delete, with HTTP 200 and a null payload, which used to
			// read as a successful delete.
			name:  "reports a refusal GitLab answers at the top level rather than a delete",
			input: DeleteInput{FullPath: testFullPath, IID: 1, NoteID: 100},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"destroyNote": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, http.StatusOK, `{"data":{"destroyNote":null},"errors":[{"message":"The resource that you are attempting to access does not exist or you don't have permission to perform this action"}]}`)
				},
			}),
			wantErr:         true,
			wantErrContains: "epicNoteDelete GraphQL errors: The resource that you are attempting to access does not exist",
		},
		{
			name:            "returns error on cancelled context",
			input:           DeleteInput{FullPath: testFullPath, IID: 1, NoteID: 100},
			handler:         testutil.ForbiddenHandler(t),
			cancelFn:        true,
			wantErr:         true,
			wantErrContains: "context canceled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			ctx := context.Background()
			if tt.cancelFn {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			err := Delete(ctx, client, tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Delete() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && tt.wantErrContains != "" && !strings.Contains(err.Error(), tt.wantErrContains) {
				t.Errorf("Delete() error = %v, want it to contain %q", err, tt.wantErrContains)
			}
		})
	}
}

// The two guidance sections an epic note result ends with, so each expectation
// below can pin the whole rendered document.
const (
	noteHintsBlock = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.epic_note_update' to edit this note, given its note_id\n" +
		"- Use action 'group.epic_note_delete' to remove this note, given its note_id\n"
	listHintsBlock = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.epic_note_get' to read a specific note, given its note_id\n" +
		"- Use action 'group.epic_note_create' to add a new note to this epic\n"
)

// TestFormatOutputMarkdown uses table-driven subtests to pin the whole note
// card: the author as a handle, the system marker where it holds, and no author
// row at all for a note GitLab answered with none, where the card used to write
// a label with nothing after it.
func TestFormatOutputMarkdown(t *testing.T) {
	tests := []struct {
		name  string
		input Output
		want  string
	}{
		{
			name: "renders regular note with author and body",
			input: Output{
				ID:        100,
				Body:      "This looks good",
				Author:    authorObj("alice"),
				CreatedAt: "2026-01-15T10:00:00Z",
				System:    false,
			},
			want: "## Epic Note #100\n\n" +
				"- **Author**: @alice\n" +
				"- **Created**: 15 Jan 2026 10:00 UTC\n" +
				"- **Body**: This looks good\n" +
				noteHintsBlock,
		},
		{
			name: "renders system note with system flag",
			input: Output{
				ID:        101,
				Body:      "changed the description",
				Author:    authorObj("admin"),
				CreatedAt: "2026-01-15T12:00:00Z",
				System:    true,
			},
			want: "## Epic Note #101\n\n" +
				"- **Author**: @admin\n" +
				"- **Created**: 15 Jan 2026 12:00 UTC\n" +
				"- **System note**\n" +
				"- **Body**: changed the description\n" +
				noteHintsBlock,
		},
		{
			name: "renders note with nil author object",
			input: Output{
				ID:        102,
				Body:      "anonymous system entry",
				Author:    nil,
				CreatedAt: "2026-01-15T13:00:00Z",
				System:    true,
			},
			want: "## Epic Note #102\n\n" +
				"- **Created**: 15 Jan 2026 13:00 UTC\n" +
				"- **System note**\n" +
				"- **Body**: anonymous system entry\n" +
				noteHintsBlock,
		},
		{
			name: "renders the internal flag and who resolved the note",
			input: Output{
				ID:         103,
				Body:       "resolved",
				Author:     authorObj("alice"),
				CreatedAt:  "2026-01-15T14:00:00Z",
				Internal:   true,
				Resolvable: true,
				Resolved:   true,
				ResolvedBy: authorObj("dave"),
			},
			want: "## Epic Note #103\n\n" +
				"- **Author**: @alice\n" +
				"- **Created**: 15 Jan 2026 14:00 UTC\n" +
				"- **Internal note**\n" +
				"- **Resolvable**: resolved\n" +
				"- **Resolved By**: @dave\n" +
				"- **Body**: resolved\n" +
				noteHintsBlock,
		},
		{
			name: "renders an unresolved note with nobody named as its resolver",
			input: Output{
				ID:         104,
				Body:       "open question",
				Author:     authorObj("alice"),
				CreatedAt:  "2026-01-15T14:00:00Z",
				Resolvable: true,
			},
			want: "## Epic Note #104\n\n" +
				"- **Author**: @alice\n" +
				"- **Created**: 15 Jan 2026 14:00 UTC\n" +
				"- **Resolvable**: unresolved\n" +
				"- **Body**: open question\n" +
				noteHintsBlock,
		},
		{
			name: "renders what the quick actions in the body did after the body",
			input: Output{
				ID:        105,
				Body:      "Triaged",
				Author:    authorObj("alice"),
				CreatedAt: "2026-01-16T10:00:00Z",
				QuickActionsStatus: &toolutil.QuickActionsStatusOutput{
					CommandNames: []string{"label"},
					Messages:     []string{"Added ~bug label."},
				},
			},
			want: "## Epic Note #105\n\n" +
				"- **Author**: @alice\n" +
				"- **Created**: 16 Jan 2026 10:00 UTC\n" +
				"- **Body**: Triaged\n" +
				"\n### Quick Actions\n\n" +
				"- **Commands**: /label\n" +
				"- **Applied**: Added ~bug label.\n" +
				noteHintsBlock,
		},
		{
			// A note whose global ID did not parse converts with id 0; without
			// a quick actions status it is still a note, and renders as one,
			// headed by its title alone rather than as a note #0.
			name:  "renders a note with no id and no quick actions as a note",
			input: Output{Body: "unparseable identifiers", Author: authorObj("nobody")},
			want: "## Epic Note\n\n" +
				"- **Author**: @nobody\n" +
				"- **Body**: unparseable identifiers\n" +
				noteHintsBlock,
		},
		{
			name: "renders a resource event by its global ID with no note action to follow",
			input: Output{
				GID:           "gid://gitlab/WeightNote/0f3c9a1e",
				ResourceEvent: true,
				Body:          "set weight to 3",
				Author:        authorObj("admin"),
				CreatedAt:     "2026-01-15T12:00:00Z",
				System:        true,
			},
			want: "## Epic Note gid://gitlab/WeightNote/0f3c9a1e\n\n" +
				"- **Author**: @admin\n" +
				"- **Created**: 15 Jan 2026 12:00 UTC\n" +
				"- **System note**\n" +
				"- **Body**: set weight to 3\n\n" +
				"GitLab records this resource event as a note with no note ID, so no note action can read, edit or delete it.\n" +
				"\n---\n💡 **Next steps:**\n" +
				"- Use action 'group.epic_get' to read the epic the event changed\n",
		},
		{
			name: "renders a body of quick actions alone as the commands and no note",
			input: Output{
				QuickActionsStatus: &toolutil.QuickActionsStatusOutput{
					CommandNames: []string{"label"},
					CommandsOnly: true,
					Messages:     []string{"Added ~bug label."},
				},
			},
			want: "## Epic Note: quick actions only\n\n" +
				"The body held only quick actions, so GitLab ran them and kept no note.\n\n" +
				"- **Commands**: /label\n" +
				"- **Applied**: Added ~bug label.\n" +
				"\n---\n💡 **Next steps:**\n" +
				"- Use action 'group.epic_get' to see what the quick actions changed on the epic\n" +
				"- Use action 'group.epic_note_list' to read the epic's notes\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatOutputMarkdown(tt.input); got != tt.want {
				t.Errorf("note card mismatch:\ngot:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// TestFormatListMarkdown uses table-driven subtests to pin the whole list
// document: the table with the system flag as a glyph rather than the word
// "false", the cursor line the keyset connection ends with, and one sentence for
// an epic with no notes.
func TestFormatListMarkdown(t *testing.T) {
	tests := []struct {
		name  string
		input ListOutput
		want  string
	}{
		{
			name: "renders table with notes",
			input: ListOutput{
				Notes: []Output{
					{ID: 100, Author: authorObj("alice"), CreatedAt: "2026-01-15T10:00:00Z", System: false, Internal: true},
					{ID: 101, Author: authorObj("admin"), CreatedAt: "2026-01-15T12:00:00Z", System: true},
				},
				Pagination: toolutil.GraphQLForwardPaginationOutput{HasNextPage: false},
			},
			want: "## Epic Notes (2)\n\n" +
				"| ID | Author | Created | System | Internal |\n" +
				"| --- | --- | --- | --- | --- |\n" +
				"| 100 | alice | 15 Jan 2026 10:00 UTC | ❌ | ✅ |\n" +
				"| 101 | admin | 15 Jan 2026 12:00 UTC | ✅ | ❌ |\n\n" +
				"Showing 2 items | no more pages\n" +
				listHintsBlock,
		},
		{
			name: "renders the next-page cursor when one follows",
			input: ListOutput{
				Notes:      []Output{{ID: 100, Author: authorObj("alice"), CreatedAt: "2026-01-15T10:00:00Z"}},
				Pagination: toolutil.GraphQLForwardPaginationOutput{HasNextPage: true, EndCursor: "eyJpZCI6IjEwMCJ9"},
			},
			want: "## Epic Notes (1)\n\n" +
				"| ID | Author | Created | System | Internal |\n" +
				"| --- | --- | --- | --- | --- |\n" +
				"| 100 | alice | 15 Jan 2026 10:00 UTC | ❌ | ❌ |\n\n" +
				"Showing 1 items | next page cursor: `eyJpZCI6IjEwMCJ9`\n" +
				listHintsBlock,
		},
		{
			name: "identifies a resource event by its global ID and says no note action takes it",
			input: ListOutput{
				Notes: []Output{
					{GID: "gid://gitlab/WeightNote/0f3c9a1e", ResourceEvent: true, Author: authorObj("admin"), CreatedAt: "2026-01-15T12:00:00Z", System: true},
					{ID: 104, GID: "gid://gitlab/Note/104", Author: authorObj("alice"), CreatedAt: "2026-01-15T12:10:00Z"},
				},
			},
			want: "## Epic Notes (2)\n\n" +
				"| ID | Author | Created | System | Internal |\n" +
				"| --- | --- | --- | --- | --- |\n" +
				"| gid://gitlab/WeightNote/0f3c9a1e | admin | 15 Jan 2026 12:00 UTC | ✅ | ❌ |\n" +
				"| 104 | alice | 15 Jan 2026 12:10 UTC | ❌ | ❌ |\n\n" +
				"Showing 2 items | no more pages\n\n" +
				"A row identified by a global ID is a resource event GitLab records as a note with no note ID: no note action can read, edit or delete it.\n" +
				listHintsBlock,
		},
		{
			name: "renders empty state when no notes",
			input: ListOutput{
				Notes:      []Output{},
				Pagination: toolutil.GraphQLForwardPaginationOutput{},
			},
			want: "No epic notes found.\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatListMarkdown(tt.input); got != tt.want {
				t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// measuredListComplexity is the complexity GitLab.com reported for
// queryListWorkItemNotes at first=100 on 2026-12-23, read from a
// queryComplexity { score } selection whose own cost of 2 is taken off. It is
// the figure the page every get sends costs, and the most a list may ask for.
const measuredListComplexity = 244

// TestQueryListWorkItemNotes_Complexity_IsTheMeasuredFigureUnderGitLabsLimit
// verifies the list document still costs what GitLab measured it at, and that
// the figure is under the limit GitLab refuses a query above. The document is
// the one both get and list send, and GitLab charges every field under the
// discussions connection six times at a page of a hundred, so a single field
// added to the note costs six: the selection issue 968 first widened cost 274
// and was refused on every get. No other test can see it, since the mock
// judges a document by the schema, which says nothing about cost. When this
// fails because the selection changed, send the document to GitLab with
// first=100, read the figure from the refusal or from a
// queryComplexity { score } selection (whose own cost is 2), and record it.
func TestQueryListWorkItemNotes_Complexity_IsTheMeasuredFigureUnderGitLabsLimit(t *testing.T) {
	got, err := testutil.GitLabQueryComplexity(queryListWorkItemNotes, map[string]any{
		"fullPath": testFullPath, "iid": "1", "first": toolutil.GraphQLMaxFirst,
	})
	if err != nil {
		t.Fatalf("GitLabQueryComplexity() error = %v", err)
	}
	if got != measuredListComplexity {
		t.Errorf("queryListWorkItemNotes costs %d at first=%d by the estimate, and GitLab measured %d: measure it again and record the figure",
			got, toolutil.GraphQLMaxFirst, measuredListComplexity)
	}
	if got > testutil.GitLabAuthenticatedMaxComplexity {
		t.Errorf("queryListWorkItemNotes costs %d at first=%d, over the %d GitLab refuses a query above",
			got, toolutil.GraphQLMaxFirst, testutil.GitLabAuthenticatedMaxComplexity)
	}
}

// noteOwnerCase is one answer GitLab can give to what a note is on and where
// it serves the note, and whether epic &1 of my-group, the epic the writes
// name, owns the note by it.
type noteOwnerCase struct {
	name    string
	note    string
	owned   bool
	wantErr string
}

// noteOwnerCases are the shapes GitLab 19.4 answers an epic note with, and
// the ones that belong to something else. A note this server creates on the
// epic's work item reads as an Issue, one created through the legacy epic
// route as an Epic, both at the epic's address; a note on a project issue
// reads as an Issue at the project's address, and a note on another epic as
// that epic at its own.
var noteOwnerCases = []noteOwnerCase{
	{
		name:  "a note on the epic's work item",
		note:  `{"note": {"noteableId": 1, "noteableType": "Issue", "url": "https://gitlab.example.com/groups/my-group/-/work_items/1#note_100"}}`,
		owned: true,
	},
	{
		name:  "a note made through the legacy epic route",
		note:  `{"note": {"noteableId": 7, "noteableType": "Epic", "url": "https://gitlab.example.com/groups/my-group/-/work_items/1#note_100"}}`,
		owned: true,
	},
	{
		name:    "a note on a project issue",
		note:    `{"note": {"noteableId": 45, "noteableType": "Issue", "url": "https://gitlab.example.com/e2e-tester/probe1/-/work_items/1#note_100"}}`,
		wantErr: "e2e-tester/probe1/-/work_items/1#note_100",
	},
	{
		name:    "a note on another epic",
		note:    `{"note": {"noteableId": 8, "noteableType": "Epic", "url": "https://gitlab.example.com/groups/other/-/work_items/3#note_100"}}`,
		wantErr: "groups/other/-/work_items/3#note_100",
	},
	{
		name:    "a note on a merge request",
		note:    `{"note": {"noteableId": 1, "noteableType": "MergeRequest", "url": "https://gitlab.example.com/g/p/-/merge_requests/1#note_100"}}`,
		wantErr: "MergeRequest 1",
	},
	{
		name:    "no note GitLab will show",
		note:    `{"note": null}`,
		wantErr: "note 100 not found",
	},
}

// noteOwnerMux answers the note read with note and mutation with answer,
// counting every mutation it is sent in writes.
func noteOwnerMux(note, mutation, answer string, writes *atomic.Int32) http.Handler {
	return graphqlMux(map[string]http.HandlerFunc{
		"note(id": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, note)
		},
		mutation: func(w http.ResponseWriter, _ *http.Request) {
			writes.Add(1)
			testutil.RespondGraphQL(w, http.StatusOK, answer)
		},
	})
}

// TestUpdateAndDelete_NoteOfAnotherObject_IsRefusedBeforeAnyWrite verifies
// that the two note writes act only on a note of the epic the caller named
// (issue 1301).
//
// Both handlers checked that full_path and epic_iid were set and then sent
// the note's global ID alone, so a note on a project issue, a merge request
// or another epic was edited or irreversibly deleted through an epic action,
// and the delete reported it removed from the epic named. Each now reads the
// note's noteable first and refuses unless it is the epic, naming where the
// note belongs, and the mutation is never sent; a note that belongs is
// written as before.
func TestUpdateAndDelete_NoteOfAnotherObject_IsRefusedBeforeAnyWrite(t *testing.T) {
	for _, tt := range noteOwnerCases {
		t.Run("update/"+tt.name, func(t *testing.T) {
			var writes atomic.Int32
			client := testutil.NewTestClient(t, noteOwnerMux(tt.note, "updateNote", gqlUpdateNoteData, &writes))
			_, err := Update(context.Background(), client, UpdateInput{FullPath: testFullPath, IID: 1, NoteID: 100, Body: "Updated"})
			assertNoteOwnerOutcome(t, "Update()", tt, err, writes.Load())
		})
		t.Run("delete/"+tt.name, func(t *testing.T) {
			var writes atomic.Int32
			client := testutil.NewTestClient(t, noteOwnerMux(tt.note, "destroyNote", gqlDestroyNoteData, &writes))
			err := Delete(context.Background(), client, DeleteInput{FullPath: testFullPath, IID: 1, NoteID: 100})
			assertNoteOwnerOutcome(t, "Delete()", tt, err, writes.Load())
		})
	}
}

// assertNoteOwnerOutcome holds one write to its case: a note the epic owns
// is written once, and any other is refused with the case's text and never
// written.
func assertNoteOwnerOutcome(t *testing.T, label string, tt noteOwnerCase, err error, writes int32) {
	t.Helper()
	if tt.owned {
		if err != nil || writes != 1 {
			t.Errorf("%s error = %v after %d write(s), want the note written once", label, err, writes)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
		t.Errorf("%s error = %v, want a refusal naming %q", label, err, tt.wantErr)
	}
	if writes != 0 {
		t.Errorf("%s sent the mutation %d time(s) for a note the epic does not own", label, writes)
	}
}

// TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest verifies
// that the two writes of an epic note refuse a body that carries a quick
// action the guard asks about, before any request, the read that resolves
// the epic included, naming what the line does and how to proceed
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
		"update": func() error {
			_, err := Update(t.Context(), client, UpdateInput{FullPath: "my-group", IID: 7, NoteID: 9, Body: text})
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

// epicThreads serves the notes of epic &1 of my-group the way GitLab pages
// them: a page of threads in creation order, each with a page of its notes,
// and a cursor that counts the items before the next one. Each thread is the
// IDs of its notes. The page sizes are two rather than GitLab's 100 threads
// and 200 notes, so that a case crosses a page with a handful of notes.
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

// TestGet_FindsTheNoteWhereverItStands verifies that a note is found past the
// first page of threads, which holds the epic's oldest, and past the notes
// GitLab answers of a long thread at once, and that a note on the first page
// still costs the one request it always did.
func TestGet_FindsTheNoteWhereverItStands(t *testing.T) {
	threads := [][]int64{{1}, {2, 3, 4}, {5}, {6, 7, 8, 9, 10}, {11}}
	for _, tt := range []struct {
		note    int64
		cursors []string
	}{
		{note: 1, cursors: []string{"/"}},
		{note: 3, cursors: []string{"/"}},
		{note: 4, cursors: []string{"/", "/2"}},
		{note: 6, cursors: []string{"/", "/2", "2/"}},
		{note: 10, cursors: []string{"/", "/2", "2/", "2/2", "2/4"}},
		{note: 11, cursors: []string{"/", "/2", "2/", "2/2", "2/4", "4/"}},
	} {
		t.Run(strconv.FormatInt(tt.note, 10), func(t *testing.T) {
			epic := &epicThreads{threads: threads}
			client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": epic.serve(t)}))
			out, err := Get(t.Context(), client, GetInput{FullPath: testFullPath, IID: 1, NoteID: tt.note})
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			if out.ID != tt.note {
				t.Errorf("Get() answered note %d, want %d", out.ID, tt.note)
			}
			if got := epic.cursors(); !slices.Equal(got, tt.cursors) {
				t.Errorf("requests carried the cursors %q, want %q", got, tt.cursors)
			}
		})
	}
}

// TestGet_NoteOnNoPage_IsNotFoundAfterTheLast verifies that a note is said not
// to exist only once every page has been read.
func TestGet_NoteOnNoPage_IsNotFoundAfterTheLast(t *testing.T) {
	epic := &epicThreads{threads: [][]int64{{1}, {2}, {3}}}
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": epic.serve(t)}))
	_, err := Get(t.Context(), client, GetInput{FullPath: testFullPath, IID: 1, NoteID: 9})
	if want := `epicNoteGet: note 9 not found on epic &1 in group "my-group"`; err == nil || err.Error() != want {
		t.Errorf("Get() error = %v, want %q", err, want)
	}
	if got, want := epic.cursors(), []string{"/", "2/"}; !slices.Equal(got, want) {
		t.Errorf("requests carried the cursors %q, want %q", got, want)
	}
}

// TestList_AnswersEveryNoteOfItsThreads verifies that a list answers every
// note of the threads on its page, long threads waiting on one cursor sharing
// the request that completes them, each note beside the rest of its thread,
// and that the pagination it publishes is still that of the threads.
func TestList_AnswersEveryNoteOfItsThreads(t *testing.T) {
	epic := &epicThreads{threads: [][]int64{{1}, {2}, {3, 4, 5}, {6, 7, 8, 9}, {10}}}
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": epic.serve(t)}))
	out, err := List(t.Context(), client, ListInput{FullPath: testFullPath, IID: 1, After: "2"})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	ids := make([]int64, len(out.Notes))
	for i, note := range out.Notes {
		ids[i] = note.ID
	}
	if want := []int64{3, 4, 5, 6, 7, 8, 9}; !slices.Equal(ids, want) {
		t.Errorf("List() answered the notes %v, want %v", ids, want)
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
	if _, err := List(t.Context(), client, ListInput{FullPath: testFullPath, IID: 1, Filter: "ONLY_COMMENTS", Sort: "CREATED_DESC"}); err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if got, want := epic.filters(), []string{"ONLY_COMMENTS/CREATED_DESC", "ONLY_COMMENTS/CREATED_DESC"}; !slices.Equal(got, want) {
		t.Errorf("requests carried the filter and the order %q, want %q", got, want)
	}
}

// TestLongThread_TheRestCannotBeRead_IsAnError verifies that neither read
// passes over the rest of a thread when the request for it fails, and that a
// walk whose next page repeats its cursor ends rather than asking again.
func TestLongThread_TheRestCannotBeRead_IsAnError(t *testing.T) {
	forbidden := func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "forbidden", http.StatusForbidden) }
	stuck := func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, `{"namespace": {"workItem": {"id": "gid://gitlab/WorkItem/1", "widgets": [{"discussions": {"pageInfo": {"hasNextPage": true, "endCursor": "2"}, "nodes": []}}]}}}`)
	}
	get := func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := Get(ctx, client, GetInput{FullPath: testFullPath, IID: 1, NoteID: 6})
		return err
	}
	list := func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := List(ctx, client, ListInput{FullPath: testFullPath, IID: 1})
		return err
	}
	long, short := [][]int64{{1, 2, 3}, {5}, {6}}, [][]int64{{1}, {5}, {6}}
	for _, tt := range []struct {
		name    string
		threads [][]int64
		failure http.HandlerFunc
		read    func(ctx context.Context, client *gitlabclient.Client) error
		want    string
	}{
		{"get, the rest of the thread refused", long, forbidden, get, "epicNoteGet"},
		{"get, the next threads refused", short, forbidden, get, "epicNoteGet"},
		{"get, the next page repeats its cursor", short, stuck, get, "epicNoteGet: GitLab says more follows on this epic"},
		{"list, the rest of the thread refused", long, forbidden, list, "epicNoteList"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			epic := &epicThreads{threads: tt.threads, answered: 1, failure: tt.failure}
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
// the errors member of [notesAnswer], and nullConnection one whose notes widget
// answers the whole connection null. nullNotes is a thread whose list of notes
// is null.
const (
	nullThreads    = "a null list"
	nullConnection = "a null connection"
	nullNotes      = `{"id":"gid://gitlab/Discussion/e5","notes":{"pageInfo":{"hasNextPage":false},"nodes":null}}`
)

// TestList_NullList_IsUnknownRatherThanEmpty verifies that a list of threads
// GitLab answered null, or the connection that holds it, is not listed as an
// epic with no notes, nor a list of notes as a thread with none, and that an
// epic with no notes widget still answers a page with nothing on it.
func TestList_NullList_IsUnknownRatherThanEmpty(t *testing.T) {
	list := func(t *testing.T, answers ...notesAnswer) (ListOutput, error) {
		t.Helper()
		return List(t.Context(), notesInTurn(t, answers...), ListInput{FullPath: testFullPath, IID: 1})
	}
	for errs, want := range map[string]string{"": "unknown rather than none", nullReason: "Internal server error"} {
		for _, nodes := range []string{nullThreads, nullConnection} {
			t.Run(nodes+", saying "+want, func(t *testing.T) {
				out, err := list(t, notesAnswer{nodes: nodes, errs: errs})
				if err == nil || !strings.HasPrefix(err.Error(), "epicNoteList") || !strings.Contains(err.Error(), want) {
					t.Errorf("List() = %+v, %v, want an error saying %q", out, err, want)
				}
			})
		}
	}
	t.Run("the notes of a thread", func(t *testing.T) {
		out, err := list(t, notesAnswer{nodes: wholeThread + "," + nullNotes})
		if err != nil || len(out.Notes) != 1 {
			t.Fatalf("List() = %+v, %v, want the note of the other thread", out, err)
		}
		if card := FormatListMarkdown(out); !strings.Contains(card, "answered 1 of the page's items null") {
			t.Errorf("the card does not count the null list:\n%s", card)
		}
	})
	t.Run("no notes widget", func(t *testing.T) {
		client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetNotes": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"namespace":{"workItem":{"id":"gid://gitlab/WorkItem/1","widgets":[{}]}}}`)
		}}))
		if out, err := List(t.Context(), client, ListInput{FullPath: testFullPath, IID: 1}); err != nil || len(out.Notes) != 0 {
			t.Errorf("List() = %+v, %v, want an empty page", out, err)
		}
	})
}

// TestGet_NullList_IsUnknownRatherThanAMissingNote verifies that a note is not
// reported as one the epic lacks when GitLab answered the threads, the
// connection that holds them or the notes of one null, on the first read and
// on the one that asks for the rest.
func TestGet_NullList_IsUnknownRatherThanAMissingNote(t *testing.T) {
	for name, nodes := range map[string]string{"the threads": nullThreads, "their connection": nullConnection, "the notes of a thread": nullNotes} {
		t.Run(name, func(t *testing.T) {
			_, err := Get(t.Context(), notesAnswering(t, nodes, ""), GetInput{FullPath: testFullPath, IID: 1, NoteID: 9})
			if want := "but GitLab answered 1 of the epic's threads and notes null with no error"; err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Get() error = %v, want one saying %q", err, want)
			}
		})
	}
	for _, nodes := range []string{nullThreads, nullConnection} {
		t.Run(nodes+" when read again", func(t *testing.T) {
			_, err := Get(t.Context(), notesInTurn(t, notesAnswer{nodes: longThread}, notesAnswer{nodes: nodes}), GetInput{FullPath: testFullPath, IID: 1, NoteID: 9})
			if want := "answered 1 of the epic's threads null with no error when asked for the rest"; err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Get() error = %v, want one saying %q", err, want)
			}
		})
	}
}

// notesAnswering is a client whose epic answers its notes widget with the
// threads in nodes, and errs, an errors member, beside them.
func notesAnswering(t *testing.T, nodes, errs string) *gitlabclient.Client {
	t.Helper()
	return notesInTurn(t, notesAnswer{nodes: nodes, errs: errs})
}

// notesAnswer is one answer of an epic's notes widget: the threads in nodes,
// next, the cursor to the page after them when one follows, and errs, an
// errors member, beside them.
type notesAnswer struct{ nodes, next, errs string }

// notesInTurn is a client whose epic answers each read of its notes widget
// with the next of answers. A read past the last one fails the test.
func notesInTurn(t *testing.T, answers ...notesAnswer) *gitlabclient.Client {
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

// The threads the epic of [notesAnswering] answers with, one of them holding a
// note GitLab answered null, one with more notes than an answer holds and the
// rest of it, and the reason GitLab gives beside a null.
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
			_, err := List(ctx, client, ListInput{FullPath: testFullPath, IID: 1})
			return err
		},
		"get": func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Get(ctx, client, GetInput{FullPath: testFullPath, IID: 1, NoteID: 4})
			return err
		},
	}
	for name, read := range reads {
		for _, tt := range []struct {
			name        string
			first, rest notesAnswer
			want        string
		}{
			{"null, with GitLab's reason", notesAnswer{nodes: longThread}, notesAnswer{nodes: "null", errs: nullReason}, " GraphQL errors: Internal server error; the rest of thread gid://gitlab/Discussion/c3"},
			{"null, with none", notesAnswer{nodes: longThread}, notesAnswer{nodes: "null"}, ": GitLab answered 1 of the epic's threads null"},
			{"gone, after an error of the first answer", notesAnswer{nodes: longThread, errs: nullReason}, notesAnswer{nodes: wholeThread}, ": thread gid://gitlab/Discussion/c3 is no longer on the epic"},
		} {
			t.Run(name+" "+tt.name, func(t *testing.T) {
				err := read(t.Context(), notesInTurn(t, tt.first, tt.rest))
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("error = %v, want one saying %q", err, tt.want)
				}
			})
		}
	}
}

// TestReads_ErrorOfAnEarlierAnswer_IsKept verifies that what GitLab said it
// could not resolve in the first answer of a read is still reported when the
// answers after it are whole: a list names it, and a get gives it as the
// reason a note was not found.
func TestReads_ErrorOfAnEarlierAnswer_IsKept(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		out, err := List(t.Context(), notesInTurn(t, notesAnswer{nodes: longThread, errs: nullReason}, notesAnswer{nodes: restOfThread}), ListInput{FullPath: testFullPath, IID: 1})
		if err != nil || len(out.Notes) != 2 {
			t.Fatalf("List() = %+v, %v, want the two notes of the thread", out, err)
		}
		if card := FormatListMarkdown(out); !strings.Contains(card, "GitLab answered this page in part") || !strings.Contains(card, "Internal server error") {
			t.Errorf("the card does not name what GitLab could not resolve:\n%s", card)
		}
	})
	t.Run("get", func(t *testing.T) {
		_, err := Get(t.Context(), notesInTurn(t, notesAnswer{nodes: wholeThread, next: "2", errs: nullReason}, notesAnswer{nodes: holedThread}), GetInput{FullPath: testFullPath, IID: 1, NoteID: 9})
		if err == nil || !strings.Contains(err.Error(), "Internal server error") {
			t.Errorf("Get() error = %v, want GitLab's reason", err)
		}
	})
}

// TestList_NullThreadsAndNotes_AreLeftOutAndNamed verifies that a thread or a
// note GitLab answered null is left out rather than published as a note of
// empty values, that the card says how many are missing or why, and that a
// page of nothing but nulls is an error rather than an epic with no notes.
func TestList_NullThreadsAndNotes_AreLeftOutAndNamed(t *testing.T) {
	for _, tt := range []struct {
		name, nodes, errs string
		ids               []int64
		want              string
	}{
		{"a thread", "null," + wholeThread, "", []int64{1}, "answered 1 of the page's items null"},
		{"a thread and a note", "null," + wholeThread + "," + holedThread, "", []int64{1, 2}, "answered 2 of the page's items null"},
		{"with GitLab's reason", holedThread, nullReason, []int64{2}, "Internal server error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := List(t.Context(), notesAnswering(t, tt.nodes, tt.errs), ListInput{FullPath: testFullPath, IID: 1})
			if err != nil {
				t.Fatalf("List() error = %v", err)
			}
			ids := make([]int64, len(out.Notes))
			for i, note := range out.Notes {
				ids[i] = note.ID
			}
			if !slices.Equal(ids, tt.ids) {
				t.Errorf("List() answered the notes %v, want %v", ids, tt.ids)
			}
			if card := FormatListMarkdown(out); !strings.Contains(card, "GitLab answered this page in part") || !strings.Contains(card, tt.want) {
				t.Errorf("the card does not carry %q:\n%s", tt.want, card)
			}
		})
	}
	t.Run("nothing else", func(t *testing.T) {
		if out, err := List(t.Context(), notesAnswering(t, "null", ""), ListInput{FullPath: testFullPath, IID: 1}); err == nil || !strings.Contains(err.Error(), "answered 1 of the page's items null") {
			t.Errorf("List() = %+v, %v, want an error saying the notes are unknown", out, err)
		}
	})
}

// TestGet_AnswerWithNulls_FindsTheNoteOrSaysWhy verifies that a note is found
// past the threads and notes GitLab answered null, that its card names what
// GitLab said it could not resolve without saying it of the note, and that a
// note missing from such answers is reported by GitLab's reason, or as one
// that may be among the nulls of every page read, rather than as one that does
// not exist.
func TestGet_AnswerWithNulls_FindsTheNoteOrSaysWhy(t *testing.T) {
	get := func(t *testing.T, errs string, noteID int64) (Output, error) {
		t.Helper()
		return Get(t.Context(), notesAnswering(t, "null,"+holedThread, errs), GetInput{FullPath: testFullPath, IID: 1, NoteID: noteID})
	}
	t.Run("found", func(t *testing.T) {
		out, err := get(t, "", 2)
		if err != nil || out.ID != 2 {
			t.Fatalf("Get() = %+v, %v, want note 2", out, err)
		}
		if card := FormatOutputMarkdown(out); strings.Contains(card, "in part") {
			t.Errorf("the card says a note answered whole is not:\n%s", card)
		}
	})
	t.Run("found beside an error", func(t *testing.T) {
		out, err := get(t, nullReason, 2)
		if err != nil || out.ID != 2 {
			t.Fatalf("Get() = %+v, %v, want note 2", out, err)
		}
		card := FormatOutputMarkdown(out)
		if want := "GitLab could not resolve part of what was read to find this note (epicNoteGet GraphQL errors: Internal server error)"; !strings.Contains(card, want) || strings.Contains(card, "this note in part") {
			t.Errorf("the card does not say %q, or says it of the note, which came whole:\n%s", want, card)
		}
	})
	t.Run("missing beside an error", func(t *testing.T) {
		if _, err := get(t, nullReason, 9); err == nil || !strings.Contains(err.Error(), "Internal server error") {
			t.Errorf("Get() error = %v, want GitLab's reason", err)
		}
	})
	t.Run("missing beside nulls", func(t *testing.T) {
		client := notesInTurn(t, notesAnswer{nodes: "null," + holedThread, next: "2"}, notesAnswer{nodes: "null," + wholeThread})
		_, err := Get(t.Context(), client, GetInput{FullPath: testFullPath, IID: 1, NoteID: 9})
		if want := "but GitLab answered 3 of the epic's threads and notes null with no error, so it may be one of those"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Get() error = %v, want one saying %q", err, want)
		}
	})
	t.Run("missing from a whole answer", func(t *testing.T) {
		_, err := Get(t.Context(), notesAnswering(t, wholeThread, ""), GetInput{FullPath: testFullPath, IID: 1, NoteID: 9})
		if err == nil || !strings.Contains(err.Error(), "note 9 not found on epic") || strings.Contains(err.Error(), "null") {
			t.Errorf("Get() error = %v, want one saying only that the note is not on the epic", err)
		}
	})
}
