// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epicdiscussions

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/epicworkitems"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// GraphQL queries and mutations for work item discussions.

// noteFields are the fields every document here selects on a note, spelled
// once so the list query and the three mutations cannot select different
// notes. A person on a note is selected by username, which is the shape this
// package publishes its author in. They are a field list rather than a
// selection set in braces, because a constant that opens with a brace is a
// GraphQL document in its own right (the query shorthand), and the document
// inventory would read it as one no request carries. What the schema offers
// on a note and this leaves out is answered in
// cmd/audit_graphql_shapes/sent_declarations.go.
//
// The list query sends this selection for up to a hundred threads, and GitLab
// charges the work item discussions connection six times its contents at that
// page size (complexity_multiplier 0.05), so every field here and on the
// thread costs six in the query that get and list send. GitLab refuses a
// query above 250 from any caller but an administrator, before running it.
// Measured on GitLab.com on 2026-12-23, the list query costs 238 at
// first=100, the page every get sends, 18 of it to learn whether a thread's
// notes go on; the selection issue 968 first widened cost exactly 250, with
// nothing to spare. The package's tests hold the figure, so a field added here
// is measured against that limit before it ships.
const noteFields = `
      id
      body
      author { username }
      system
      internal
      imported
      externalAuthor
      createdAt
      updatedAt
      lastEditedAt
      lastEditedBy { username }
      noteableId
      noteableType
      resolvable
      resolved
      resolvedAt
      resolvedBy { username }
      url`

// queryListDiscussions reads a page of the epic's threads, each with a page of
// its notes: the first one, or the one that follows notesAfter when
// [completeThreads] asks for the rest of the long threads.
const queryListDiscussions = `
query($fullPath: ID!, $iid: String!, $filter: NotesFilterType, $sort: WorkItemDiscussionsSort, $first: Int, $after: String, $notesAfter: String) {
  namespace(fullPath: $fullPath) {
    workItem(iid: $iid) {
      id
      widgets {
        ... on WorkItemWidgetNotes {
          discussions(filter: $filter, sort: $sort, first: $first, after: $after) {
            pageInfo {
              hasNextPage
              endCursor
            }
            nodes {
              id
              resolvable
              resolved
              resolvedAt
              resolvedBy { username }
              notes(after: $notesAfter) {
                pageInfo {
                  hasNextPage
                  endCursor
                }
                nodes {` + noteFields + `
                }
              }
            }
          }
        }
      }
    }
  }
}
`

// mutationCreateNote opens a thread, so it alone also selects the discussion
// GitLab opened for the note.
const mutationCreateNote = `
mutation($noteableId: NoteableID!, $body: String!, $internal: Boolean) {
  createNote(input: { noteableId: $noteableId, body: $body, internal: $internal }) {
    note {` + noteFields + `
      discussion {
        id
      }
    }
    errors
    ` + toolutil.GraphQLQuickActionsStatusSelection + `
  }
}
`

// mutationCreateNoteReply declares no internal, although CreateNoteInput takes
// one: GitLab gives a reply the internal flag of its thread whatever the
// request says (Notes::BuildService#new_note, app/services/notes/build_service.rb),
// so an internal argument here would be accepted and change nothing.
const mutationCreateNoteReply = `
mutation($noteableId: NoteableID!, $body: String!, $discussionId: DiscussionID!) {
  createNote(input: { noteableId: $noteableId, body: $body, discussionId: $discussionId }) {
    note {` + noteFields + `
    }
    errors
    ` + toolutil.GraphQLQuickActionsStatusSelection + `
  }
}
`

const mutationUpdateNote = `
mutation($id: NoteID!, $body: String!) {
  updateNote(input: { id: $id, body: $body }) {
    note {` + noteFields + `
    }
    errors
    ` + toolutil.GraphQLQuickActionsStatusSelection + `
  }
}
`

// mutationDestroyNote selects the errors alone: GitLab's destroyNote answers
// with nothing else, so a note or a status selected here is null on every
// response.
const mutationDestroyNote = `
mutation($id: NoteID!) {
  destroyNote(input: { id: $id }) {
    errors
  }
}
`

// gqlNoteNode represents a note from the GitLab GraphQL API, as every
// document here selects it.
type gqlNoteNode struct {
	ID             string         `json:"id"`
	Body           string         `json:"body"`
	Author         gqlNoteAuthor  `json:"author"`
	System         bool           `json:"system"`
	Internal       bool           `json:"internal"`
	Imported       bool           `json:"imported"`
	ExternalAuthor string         `json:"externalAuthor"`
	CreatedAt      *string        `json:"createdAt"`
	UpdatedAt      *string        `json:"updatedAt"`
	LastEditedAt   string         `json:"lastEditedAt"`
	LastEditedBy   *gqlNoteAuthor `json:"lastEditedBy"`
	NoteableID     int64          `json:"noteableId"`
	NoteableType   string         `json:"noteableType"`
	Resolvable     bool           `json:"resolvable"`
	Resolved       bool           `json:"resolved"`
	ResolvedAt     string         `json:"resolvedAt"`
	ResolvedBy     *gqlNoteAuthor `json:"resolvedBy"`
	URL            string         `json:"url"`
}

// gqlCreatedNoteNode is the note createNote answers with: the note, plus the
// discussion GitLab opened for it, which only that document selects because
// only that caller has no discussion to hand.
type gqlCreatedNoteNode struct {
	gqlNoteNode
	Discussion *gqlDiscussionRef `json:"discussion"`
}

// gqlNoteAuthor represents the author of a note.
type gqlNoteAuthor struct {
	Username string `json:"username"`
}

// gqlDiscussionRef holds a reference to a discussion by its GID.
type gqlDiscussionRef struct {
	ID string `json:"id"`
}

// gqlNoteConnection is a page of a thread's notes.
type gqlNoteConnection = epicworkitems.NoteConnection[gqlNoteNode]

// gqlDiscussionNode represents a single discussion with its notes.
type gqlDiscussionNode struct {
	ID         string            `json:"id"`
	Resolvable bool              `json:"resolvable"`
	Resolved   bool              `json:"resolved"`
	ResolvedAt string            `json:"resolvedAt"`
	ResolvedBy *gqlNoteAuthor    `json:"resolvedBy"`
	Notes      gqlNoteConnection `json:"notes"`
}

// gqlDiscussionsConnection holds a paginated list of discussion nodes, null
// for one GitLab could not resolve.
type gqlDiscussionsConnection struct {
	PageInfo toolutil.GraphQLRawForwardPageInfo `json:"pageInfo"`
	Nodes    []*gqlDiscussionNode               `json:"nodes"`
}

// gqlDiscussionsWidget is a work item widget containing discussions.
type gqlDiscussionsWidget struct {
	Discussions *gqlDiscussionsConnection `json:"discussions"`
}

// gqlDiscWorkItem represents a work item with discussion widgets.
type gqlDiscWorkItem struct {
	ID      string                 `json:"id"`
	Widgets []gqlDiscussionsWidget `json:"widgets"`
}

// discussions is the page of threads the notes widget answered with, and an
// empty last page when the work item has no such widget. A page whose list is
// null is one GitLab did not read, not an empty one.
func (w *gqlDiscWorkItem) discussions() gqlDiscussionsConnection {
	for _, widget := range w.Widgets {
		if widget.Discussions != nil {
			return *widget.Discussions
		}
	}
	return gqlDiscussionsConnection{Nodes: []*gqlDiscussionNode{}}
}

// gqlNamespaceDiscWorkItem wraps a work item inside a namespace for discussion queries.
type gqlNamespaceDiscWorkItem struct {
	WorkItem *gqlDiscWorkItem `json:"workItem"`
}

// gqlDiscussionsResponse is the response struct for work item discussion queries.
type gqlDiscussionsResponse struct {
	Data struct {
		Namespace *gqlNamespaceDiscWorkItem `json:"namespace"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// discussionsRead is how a read of the epic's notes widget reports a failure:
// under op, a request that failed with hint naming what to verify, and an
// answer carrying no work item with the epic the caller named by fullPath and
// iid. said gathers the errors GitLab put beside the answers that did carry
// it, each about a thread, a note or a field it could not resolve.
type discussionsRead struct {
	op, hint string
	fullPath string
	iid      int64
	said     []toolutil.GraphQLError
}

// queryDiscussions sends query, a document reading the epic's notes widget,
// with vars and answers with the epic's work item, reporting a failure as
// read says and an answer carrying no work item as
// [epicworkitems.EpicNotAnswered] words it. The list and the read both run
// the discussions document through it.
func queryDiscussions(ctx context.Context, client *gitlabclient.Client, query string, vars map[string]any, read *discussionsRead) (*gqlDiscWorkItem, error) {
	var resp gqlDiscussionsResponse
	if _, err := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: query, Variables: vars}, &resp, gl.WithContext(ctx)); err != nil {
		return nil, toolutil.WrapErrWithHint(read.op, err, read.hint)
	}
	if resp.Data.Namespace == nil || resp.Data.Namespace.WorkItem == nil {
		return nil, epicworkitems.EpicNotAnswered(read.op, resp.Errors, read.fullPath, read.iid)
	}
	read.said = append(read.said, resp.Errors...)
	return resp.Data.Namespace.WorkItem, nil
}

// completeThreads reads the notes of threads GitLab did not answer whole, by
// asking for the page of threads query and vars answered again, from where
// their notes stopped.
func completeThreads(ctx context.Context, client *gitlabclient.Client, query string, vars map[string]any, read *discussionsRead, threads []*gqlDiscussionNode) error {
	return epicworkitems.CompleteThreads(read.op, threadNotes(threads), func(notesAfter string) (epicworkitems.ThreadsPage[gqlNoteNode], error) {
		next := maps.Clone(vars)
		next["notesAfter"] = notesAfter
		saidBefore := len(read.said)
		workItem, err := queryDiscussions(ctx, client, query, next, read)
		if err != nil {
			return epicworkitems.ThreadsPage[gqlNoteNode]{}, err
		}
		nodes := workItem.discussions().Nodes
		return epicworkitems.ThreadsPage[gqlNoteNode]{Threads: threadNotes(nodes), Nulled: toolutil.HiddenNodes(nodes), Errors: read.said[saidBefore:]}, nil
	})
}

// threadNotes names each thread and points at its notes, which is how
// [epicworkitems.CompleteThreads] reads and extends them. A thread GitLab
// answered null has none to read.
func threadNotes(threads []*gqlDiscussionNode) []epicworkitems.ThreadNotes[gqlNoteNode] {
	notes := make([]epicworkitems.ThreadNotes[gqlNoteNode], 0, len(threads))
	for _, thread := range threads {
		if thread != nil {
			notes = append(notes, epicworkitems.ThreadNotes[gqlNoteNode]{ID: thread.ID, Notes: &thread.Notes})
		}
	}
	return notes
}

// nulledNotes counts the thread's notes GitLab answered null, which its output
// leaves out, and one for a list of them that is null itself.
func (n gqlDiscussionNode) nulledNotes() int {
	return toolutil.HiddenNodes(n.Notes.Nodes)
}

// extractDiscussionHex extracts the hex ID from a Discussion GID.
func extractDiscussionHex(gid string) string {
	if _, hex, found := strings.CutLast(gid, "/"); found {
		return hex
	}
	return gid
}

// formatDiscussionGID constructs a Discussion GID from a hex ID or returns
// the input unchanged if it is already a full GID.
func formatDiscussionGID(id string) string {
	if strings.HasPrefix(id, "gid://") {
		return id
	}
	return "gid://gitlab/Discussion/" + id
}

// username returns the username of a user GitLab may leave null on a note or
// a thread, or "" when nobody holds the role.
func (a *gqlNoteAuthor) username() string {
	if a == nil {
		return ""
	}
	return a.Username
}

// nodeToNoteOutput converts a GraphQL note node to the MCP output format.
func nodeToNoteOutput(n gqlNoteNode) NoteOutput {
	out := NoteOutput{
		Body:           n.Body,
		Author:         n.Author.Username,
		System:         n.System,
		Internal:       n.Internal,
		Imported:       n.Imported,
		ExternalAuthor: n.ExternalAuthor,
		LastEditedAt:   n.LastEditedAt,
		LastEditedBy:   n.LastEditedBy.username(),
		NoteableID:     n.NoteableID,
		NoteableType:   n.NoteableType,
		Resolvable:     n.Resolvable,
		Resolved:       n.Resolved,
		ResolvedAt:     n.ResolvedAt,
		ResolvedBy:     n.ResolvedBy.username(),
		URL:            n.URL,
		GID:            n.ID,
	}
	out.ID, out.ResourceEvent = toolutil.NoteIDFromGID(n.ID)
	if n.CreatedAt != nil {
		out.CreatedAt = *n.CreatedAt
	}
	if n.UpdatedAt != nil {
		out.UpdatedAt = *n.UpdatedAt
	}
	return out
}

// mutationToNoteOutput converts what a reply or an edit answered with into
// the note output: the note with the quick actions status beside it, or the
// status alone when the body held only quick actions and GitLab kept no note.
func mutationToNoteOutput(result toolutil.GraphQLNoteMutationResult[gqlNoteNode]) NoteOutput {
	var out NoteOutput
	if result.Note != nil {
		out = nodeToNoteOutput(*result.Note)
	}
	out.QuickActionsStatus = result.QuickActions
	return out
}

func nodeToDiscussionOutput(disc gqlDiscussionNode) Output {
	notes, _ := toolutil.NodesAnswered(disc.Notes.Nodes, nodeToNoteOutput)
	return Output{
		ID:         extractDiscussionHex(disc.ID),
		Resolvable: disc.Resolvable,
		Resolved:   disc.Resolved,
		ResolvedAt: disc.ResolvedAt,
		ResolvedBy: disc.ResolvedBy.username(),
		Notes:      notes,
	}
}

// output answers with the thread the read found, naming what GitLab said it
// could not resolve in the answers read to find it, which may be about another
// thread, and counting the notes of this one it answered null.
func (r *discussionsRead) output(thread *gqlDiscussionNode) Output {
	out := nodeToDiscussionOutput(*thread)
	out.nulledNotes = thread.nulledNotes()
	if said := toolutil.GraphQLTopLevelError(r.op, r.said); said != nil {
		out.partial = said.Error()
	}
	return out
}

// resolveWorkItemGID resolves the GraphQL GID for a work item by namespace path and IID.
func resolveWorkItemGID(ctx context.Context, client *gitlabclient.Client, fullPath string, iid int64) (string, error) {
	return epicworkitems.ResolveEpicGID(ctx, client, fullPath, iid)
}

// Input types.

// ListInput defines parameters for listing epic discussions.
type ListInput struct {
	FullPath string `json:"full_path" jsonschema:"Full path of the group (e.g. my-group or my-group/sub-group),required"`
	IID      int64  `json:"epic_iid"       jsonschema:"Epic IID within the group,required"`
	Filter   string `json:"filter,omitempty" jsonschema:"Which threads to list: ALL_NOTES (GitLab's default), ONLY_COMMENTS for what people wrote, or ONLY_ACTIVITY for the system notes that record changes"`
	Sort     string `json:"sort,omitempty" jsonschema:"Order by creation date: CREATED_ASC, oldest first (GitLab's default), or CREATED_DESC, newest first"`
	toolutil.GraphQLPaginationInput
}

// GetInput defines parameters for getting a single epic discussion.
type GetInput struct {
	FullPath     string `json:"full_path"     jsonschema:"Full path of the group (e.g. my-group),required"`
	IID          int64  `json:"epic_iid"           jsonschema:"Epic IID within the group,required"`
	DiscussionID string `json:"discussion_id" jsonschema:"Discussion ID,required"`
}

// CreateInput defines parameters for creating an epic discussion.
type CreateInput struct {
	FullPath string `json:"full_path" jsonschema:"Full path of the group (e.g. my-group),required"`
	IID      int64  `json:"epic_iid"       jsonschema:"Epic IID within the group,required"`
	Body     string `json:"body"      jsonschema:"Discussion body (Markdown supported),required"`
	Internal *bool  `json:"internal,omitempty" jsonschema:"Open the thread internal, visible only to members whose role lets them read internal notes (Planner, or Reporter and above). Defaults to false. Every reply takes the thread's flag. GitLab opens an ordinary thread, with no error, for a caller without such a role, so check internal on the note in the answer. The flag cannot be changed later"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// AddNoteInput defines parameters for adding a note to an epic discussion.
type AddNoteInput struct {
	FullPath     string `json:"full_path"     jsonschema:"Full path of the group (e.g. my-group),required"`
	IID          int64  `json:"epic_iid"           jsonschema:"Epic IID within the group,required"`
	DiscussionID string `json:"discussion_id" jsonschema:"Discussion ID to reply to,required"`
	Body         string `json:"body"          jsonschema:"Note body (Markdown supported),required"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// UpdateNoteInput defines parameters for updating an epic discussion note.
type UpdateNoteInput struct {
	FullPath string `json:"full_path" jsonschema:"Full path of the group (e.g. my-group),required"`
	IID      int64  `json:"epic_iid"       jsonschema:"Epic IID within the group,required"`
	NoteID   int64  `json:"note_id"   jsonschema:"Note ID to update,required"`
	Body     string `json:"body"      jsonschema:"Updated note body,required"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteNoteInput defines parameters for deleting an epic discussion note.
type DeleteNoteInput struct {
	FullPath string `json:"full_path" jsonschema:"Full path of the group (e.g. my-group),required"`
	IID      int64  `json:"epic_iid"       jsonschema:"Epic IID within the group,required"`
	NoteID   int64  `json:"note_id"   jsonschema:"Note ID to delete,required"`
}

// Output types.

// NoteOutput represents a single note within a discussion.
//
// The keys the REST note entity shares with GraphQL's Note carry the REST
// spelling (internal, imported, noteable_id, noteable_type and the resolution
// keys); a person is published by username, the shape this package's author
// has always taken. quick_actions_status is set by a reply or an edit alone,
// and only when the body carried a quick action: it is GitLab's account of
// what the commands did. A reply whose body held nothing but quick actions
// answers with the status and no note, id 0, since GitLab ran the commands
// and kept none.
//
// gid is the note's GraphQL global ID as GitLab answered it, on every note.
// It is the only identifier of a note GitLab synthesizes from a resource
// event (a label, state, milestone, iteration or weight change), whose global
// ID ends in a hexadecimal discussion ID rather than a number: such a note
// carries id 0 and resource_event true, and no note action can address it.
type NoteOutput struct {
	toolutil.HintableOutput
	ID                 int64                              `json:"id"`
	GID                string                             `json:"gid,omitempty"`
	ResourceEvent      bool                               `json:"resource_event,omitempty"`
	Body               string                             `json:"body"`
	Author             string                             `json:"author"`
	CreatedAt          string                             `json:"created_at"`
	UpdatedAt          string                             `json:"updated_at,omitempty"`
	System             bool                               `json:"system"`
	Internal           bool                               `json:"internal"`
	Imported           bool                               `json:"imported"`
	ExternalAuthor     string                             `json:"external_author,omitempty"`
	LastEditedAt       string                             `json:"last_edited_at,omitempty"`
	LastEditedBy       string                             `json:"last_edited_by,omitempty"`
	NoteableID         int64                              `json:"noteable_id,omitempty"`
	NoteableType       string                             `json:"noteable_type,omitempty"`
	Resolvable         bool                               `json:"resolvable,omitempty"`
	Resolved           bool                               `json:"resolved,omitempty"`
	ResolvedAt         string                             `json:"resolved_at,omitempty"`
	ResolvedBy         string                             `json:"resolved_by,omitempty"`
	URL                string                             `json:"url,omitempty"`
	QuickActionsStatus *toolutil.QuickActionsStatusOutput `json:"quick_actions_status,omitempty"`
}

// Output represents a discussion thread.
//
// The resolution keys are the thread's own, which GitLab derives from its
// notes. The thread's creation time is its first note's, published on
// notes[0], and the id a reply names is the thread's id on an epic, so
// neither is repeated here (cmd/audit_graphql_shapes/sent_declarations.go
// says why for each).
// quick_actions_status is set by create alone, when the opening note carried
// a quick action; a body of quick actions alone opens no thread, so the
// output then carries the status, an empty id and no notes.
// individual_note is set by resolve alone, from the REST discussion it
// answers with: the work item GraphQL API the other actions read exposes no
// such key on a discussion.
type Output struct {
	toolutil.HintableOutput
	ID                 string                             `json:"id"`
	IndividualNote     bool                               `json:"individual_note,omitempty"`
	Resolvable         bool                               `json:"resolvable,omitempty"`
	Resolved           bool                               `json:"resolved,omitempty"`
	ResolvedAt         string                             `json:"resolved_at,omitempty"`
	ResolvedBy         string                             `json:"resolved_by,omitempty"`
	Notes              []NoteOutput                       `json:"notes"`
	QuickActionsStatus *toolutil.QuickActionsStatusOutput `json:"quick_actions_status,omitempty"`

	// partial is GitLab's account of what it could not resolve in the answers
	// the thread was read from, and nulledNotes how many of the thread's notes
	// it answered null, which Notes leaves out. The thread's card names
	// either, and only a get sets them.
	partial     string
	nulledNotes int
}

// ListOutput holds a list of epic discussions.
//
// Pagination is forward-only because the work item notes widget is: its
// discussions field accepts first and after alone. Being keyset-paginated it
// does report a previous page and a start cursor from its second page on, and
// that half is dropped here rather than passed on, since no argument on this
// tool could spend the cursor.
type ListOutput struct {
	toolutil.HintableOutput
	Discussions []Output                                `json:"discussions"`
	Pagination  toolutil.GraphQLForwardPaginationOutput `json:"pagination"`

	// partial is GitLab's account of a page it answered in part, which the
	// card names, and empty for a page answered whole.
	partial string
}

// Handlers.

// List retrieves discussion threads on an epic via the Work Items GraphQL API.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.FullPath == "" {
		return ListOutput{}, errors.New("epicDiscussionList: full_path is required. Use group.list to find the group path first")
	}
	if input.IID <= 0 {
		return ListOutput{}, toolutil.ErrRequiredInt64("epicDiscussionList", "epic_iid")
	}
	return listWith(ctx, client, queryListDiscussions, input)
}

// listWith runs one discussions document against the variables the input
// resolves to.
//
// The document is a parameter rather than read from the package constant so
// that a test can hand it one declaring too little and prove the pagination
// guard refuses it. The alternative, a package-level variable a test reassigns,
// would put a document under a parallel neighbor's feet, and the race detector
// would report it as a data race rather than as this guard.
func listWith(ctx context.Context, client *gitlabclient.Client, query string, input ListInput) (ListOutput, error) {
	vars, err := input.Variables(query)
	if err != nil {
		return ListOutput{}, fmt.Errorf("epicDiscussionList: %w", err)
	}
	vars["fullPath"] = input.FullPath
	vars["iid"] = strconv.FormatInt(input.IID, 10)
	if input.Filter != "" {
		vars["filter"] = input.Filter
	}
	if input.Sort != "" {
		vars["sort"] = input.Sort
	}
	read := &discussionsRead{
		op:       "epicDiscussionList",
		hint:     "verify full_path (group path) and iid (project-scoped epic IID) with group.epic_list; epics are migrated to Work Items. Premium/Ultimate license required",
		fullPath: input.FullPath,
		iid:      input.IID,
	}
	workItem, err := queryDiscussions(ctx, client, query, vars, read)
	if err != nil {
		return ListOutput{}, err
	}
	page := workItem.discussions()
	if page.Nodes == nil {
		return ListOutput{}, toolutil.GraphQLNullList(read.op, "the epic's threads", read.said)
	}
	if restErr := completeThreads(ctx, client, query, vars, read, page.Nodes); restErr != nil {
		return ListOutput{}, restErr
	}

	discussions, nulled := toolutil.NodesAnswered(page.Nodes, nodeToDiscussionOutput)
	partial, err := toolutil.GraphQLPartialPage(read.op, read.said, len(discussions), nulled)
	if err != nil {
		return ListOutput{}, err
	}

	return ListOutput{
		Discussions: discussions,
		Pagination:  toolutil.ForwardPageInfoToOutput(page.PageInfo),
		partial:     toolutil.GraphQLNestedNulls(read.op, read.said, partial, "the threads' notes", toolutil.SumNodes(page.Nodes, gqlDiscussionNode.nulledNotes)),
	}, nil
}

// Get retrieves a single discussion thread, whole, by reading the notes widget
// a page of threads at a time until one holds the discussion ID: no field of
// the GraphQL API reads one thread by its ID. GitLab answers the oldest
// threads first, and every label, state or date change of the epic is one of
// them, so the thread a caller wants is often not on the first page.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := epicworkitems.RequireEpic(ctx, "epicDiscussionGet", input.FullPath, input.IID); err != nil {
		return Output{}, err
	}
	if input.DiscussionID == "" {
		return Output{}, errors.New("epicDiscussionGet: discussion_id is required")
	}

	targetGID := formatDiscussionGID(input.DiscussionID)
	read := &discussionsRead{
		op:       "epicDiscussionGet",
		hint:     "verify full_path + iid with group.epic_list; discussion_id may be hex (e.g. abc123) or full GID; use group.epic_discussion_list to enumerate existing discussions",
		fullPath: input.FullPath,
		iid:      input.IID,
	}
	vars := map[string]any{
		"fullPath": input.FullPath,
		"iid":      strconv.FormatInt(input.IID, 10),
		"first":    toolutil.GraphQLMaxFirst,
	}
	after, nulled := "", 0
	workItem, err := queryDiscussions(ctx, client, queryListDiscussions, vars, read)
	for ; err == nil; workItem, err = queryDiscussions(ctx, client, queryListDiscussions, vars, read) {
		page := workItem.discussions()
		if idx := slices.IndexFunc(page.Nodes, func(disc *gqlDiscussionNode) bool { return disc != nil && disc.ID == targetGID }); idx >= 0 {
			thread := page.Nodes[idx : idx+1]
			if restErr := completeThreads(ctx, client, queryListDiscussions, vars, read, thread); restErr != nil {
				return Output{}, restErr
			}
			return read.output(thread[0]), nil
		}
		nulled += toolutil.HiddenNodes(page.Nodes)
		if !page.PageInfo.HasNextPage {
			missing := fmt.Errorf("epicDiscussionGet: discussion %q not found on epic &%d in group %q", input.DiscussionID, input.IID, input.FullPath)
			return Output{}, epicworkitems.NotRead(read.op, read.said, missing, "the epic's threads", nulled)
		}
		if after, err = epicworkitems.NextCursor(read.op, page.PageInfo, after); err != nil {
			return Output{}, err
		}
		vars["after"] = after
	}
	return Output{}, err
}

// Create starts a new discussion thread on an epic via the createNote
// GraphQL mutation.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	// Asked before the epic is resolved: the text alone decides, and a call
	// nobody approved reads nothing.
	if err := toolutil.ConfirmQuickActions(ctx, "epicDiscussionCreate", input.Body); err != nil {
		return Output{}, err
	}
	workItemGID, err := epicworkitems.ResolveEpicForNote(ctx, client, "epicDiscussionCreate", input.FullPath, input.IID, input.Body,
		"failed to resolve epic GID; verify full_path + iid with group.epic_list; requires Reporter role on the group")
	if err != nil {
		return Output{}, err
	}

	vars := map[string]any{
		"noteableId": workItemGID,
		"body":       toolutil.NormalizeText(input.Body),
	}
	if input.Internal != nil {
		vars["internal"] = *input.Internal
	}
	created, err := toolutil.ExecGraphQLNoteMutation[gqlCreatedNoteNode](ctx, client.GL().GraphQL, toolutil.GraphQLNoteMutation{
		Op:         "epicDiscussionCreate",
		Hint:       "body is rendered as GitLab Flavored Markdown; max 1MB; check Premium/Ultimate license; createNote mutation may fail if the work item is locked or confidential without permission",
		PayloadKey: "createNote",
		Query:      mutationCreateNote,
		Variables:  vars,
		Authority:  client.Authority(),
	})
	if err != nil {
		return Output{}, err
	}

	return createdToDiscussionOutput(created), nil
}

// createdToDiscussionOutput converts what the thread-opening createNote
// answered with into the thread output: the thread GitLab opened with its
// first note, and the quick actions status when the body carried a quick
// action. A body of quick actions alone opens no thread, so the output is the
// status with no id and no notes.
func createdToDiscussionOutput(created toolutil.GraphQLNoteMutationResult[gqlCreatedNoteNode]) Output {
	out := Output{Notes: []NoteOutput{}, QuickActionsStatus: created.QuickActions}
	if created.Note == nil {
		return out
	}
	out.Notes = []NoteOutput{nodeToNoteOutput(created.Note.gqlNoteNode)}
	if created.Note.Discussion != nil {
		out.ID = extractDiscussionHex(created.Note.Discussion.ID)
	}
	return out
}

// AddNote adds a reply note to an existing discussion thread via the
// createNote GraphQL mutation with a discussionId.
func AddNote(ctx context.Context, client *gitlabclient.Client, input AddNoteInput) (NoteOutput, error) {
	if err := epicworkitems.RequireEpic(ctx, "epicDiscussionAddNote", input.FullPath, input.IID); err != nil {
		return NoteOutput{}, err
	}
	if input.DiscussionID == "" {
		return NoteOutput{}, errors.New("epicDiscussionAddNote: discussion_id is required")
	}
	if input.Body == "" {
		return NoteOutput{}, errors.New("epicDiscussionAddNote: body is required")
	}
	if err := toolutil.ConfirmQuickActions(ctx, "epicDiscussionAddNote", input.Body); err != nil {
		return NoteOutput{}, err
	}

	workItemGID, err := resolveWorkItemGID(ctx, client, input.FullPath, input.IID)
	if err != nil {
		return NoteOutput{}, toolutil.WrapErrWithHint("epicDiscussionAddNote", err,
			"failed to resolve epic GID; verify full_path + iid with group.epic_list; requires Reporter role")
	}

	result, err := toolutil.ExecGraphQLNoteMutation[gqlNoteNode](ctx, client.GL().GraphQL, toolutil.GraphQLNoteMutation{
		Op:         "epicDiscussionAddNote",
		Hint:       "verify discussion_id with group.epic_discussion_list; cannot reply to a system-generated discussion; body is GFM with 1MB max",
		PayloadKey: "createNote",
		Query:      mutationCreateNoteReply,
		Variables: map[string]any{
			"noteableId":   workItemGID,
			"body":         toolutil.NormalizeText(input.Body),
			"discussionId": formatDiscussionGID(input.DiscussionID),
		},
		Authority: client.Authority(),
	})
	if err != nil {
		return NoteOutput{}, err
	}

	return mutationToNoteOutput(result), nil
}

// UpdateNote updates an existing epic discussion note via the updateNote
// GraphQL mutation.
func UpdateNote(ctx context.Context, client *gitlabclient.Client, input UpdateNoteInput) (NoteOutput, error) {
	if err := epicworkitems.RequireEpic(ctx, "epicDiscussionUpdateNote", input.FullPath, input.IID); err != nil {
		return NoteOutput{}, err
	}
	if input.NoteID <= 0 {
		return NoteOutput{}, toolutil.ErrRequiredInt64("epicDiscussionUpdateNote", "note_id")
	}
	if input.Body == "" {
		return NoteOutput{}, errors.New("epicDiscussionUpdateNote: body is required")
	}
	if err := toolutil.ConfirmQuickActions(ctx, "epicDiscussionUpdateNote", input.Body); err != nil {
		return NoteOutput{}, err
	}
	if _, err := epicworkitems.CheckNoteOnEpic(ctx, client, "epicDiscussionUpdateNote", input.FullPath, input.IID, input.NoteID); err != nil {
		return NoteOutput{}, err
	}

	result, err := toolutil.ExecGraphQLNoteMutation[gqlNoteNode](ctx, client.GL().GraphQL, toolutil.GraphQLNoteMutation{
		Op:         "epicDiscussionUpdateNote",
		Hint:       "only the note author or a Maintainer/Owner can edit; verify note_id with group.epic_discussion_list; body is GFM with 1MB max",
		PayloadKey: "updateNote",
		Query:      mutationUpdateNote,
		Variables: map[string]any{
			"id":   toolutil.FormatGID("Note", input.NoteID),
			"body": toolutil.NormalizeText(input.Body),
		},
		Authority: client.Authority(),
	})
	if err != nil {
		return NoteOutput{}, err
	}

	return mutationToNoteOutput(result), nil
}

// DeleteNote deletes an epic discussion note via the destroyNote GraphQL
// mutation, once the note is known to be one of the epic's.
func DeleteNote(ctx context.Context, client *gitlabclient.Client, input DeleteNoteInput) error {
	_, err := deleteNoteChecked(ctx, client, input)
	return err
}

// deleteNoteChecked is [DeleteNote], answering with the address GitLab served
// the note at, which the note was held to and the confirmation names.
func deleteNoteChecked(ctx context.Context, client *gitlabclient.Client, input DeleteNoteInput) (string, error) {
	address, err := epicworkitems.RequireNoteOnEpic(ctx, client, "epicDiscussionDeleteNote", input.FullPath, input.IID, input.NoteID)
	if err != nil {
		return "", err
	}

	return address, toolutil.ExecGraphQLDestroyNote(ctx, client.GL().GraphQL, "epicDiscussionDeleteNote",
		"only the note author or a Maintainer/Owner can delete; verify note_id with group.epic_discussion_list; deletion is irreversible. System-generated notes cannot be removed",
		mutationDestroyNote, toolutil.FormatGID("Note", input.NoteID))
}
