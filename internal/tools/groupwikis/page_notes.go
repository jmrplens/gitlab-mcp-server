// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupwikis

import (
	"context"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a group wiki page's comments. GitLab files a comment on a
// wiki page under the page's metadata record (WikiPage::Meta), so the
// noteable segment is the page's wiki_page_meta_id, which group.wiki_get and
// group.wiki_list answer, and never its slug. client-go has no method for
// them, so each request is built here. The package mirrors the project
// wiki's comments rather than importing them, under C-IMPORTS.
const (
	pageNotesPathFormat = "groups/%s/wiki_pages/%d/notes"
	pageNotePathFormat  = "groups/%s/wiki_pages/%d/notes/%d"
)

// The operations each error is wrapped with.
const (
	opNoteList   = "groupWikiNoteList"
	opNoteGet    = "groupWikiNoteGet"
	opNoteCreate = "groupWikiNoteCreate"
	opNoteUpdate = "groupWikiNoteUpdate"
	opNoteDelete = "groupWikiNoteDelete"
)

// noteActivityFilters are the values GitLab accepts for activity_filter on
// the list route: every note, the comments people wrote, or the system notes
// alone.
var noteActivityFilters = []string{"all_notes", "only_comments", "only_activity"}

// pageNotFoundHint is what a 404 from a route of a page's comments names:
// the identifier GitLab wants in the path, where to read it, and what a group
// wiki needs.
const pageNotFoundHint = "verify group_id, and pass the page's wiki_page_meta_id as group.wiki_get answers it, not its slug; a note_id must be one group.wiki_note_list lists; " + needHint

// NoteOutput is a comment on a group wiki page: a type of its own over
// [toolutil.NoteOutput], the canonical REST note shape, so the Markdown
// registry renders it with this package's card.
type NoteOutput toolutil.NoteOutput

// NoteListOutput holds a page of the comments on a group wiki page.
type NoteListOutput struct {
	toolutil.HintableOutput
	Notes      []NoteOutput              `json:"notes"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// NoteListInput names the group wiki page whose comments are listed, and
// how.
type NoteListInput struct {
	GroupID        toolutil.StringOrInt `json:"group_id"                  jsonschema:"Group ID or URL-encoded path,required"`
	WikiPageMetaID int64                `json:"wiki_page_meta_id"         jsonschema:"ID of the wiki page's metadata record, the wiki_page_meta_id group.wiki_get answers. Not the page slug,required"`
	ActivityFilter string               `json:"activity_filter,omitempty" jsonschema:"Which notes to list: all_notes (default), only_comments or only_activity"`
	OrderBy        string               `json:"order_by,omitempty"        jsonschema:"Order by field (created_at, updated_at)"`
	Sort           string               `json:"sort,omitempty"            jsonschema:"Sort direction (asc, desc)"`
	toolutil.PaginationInput
}

// NoteGetInput names one comment on a group wiki page.
type NoteGetInput struct {
	GroupID        toolutil.StringOrInt `json:"group_id"          jsonschema:"Group ID or URL-encoded path,required"`
	WikiPageMetaID int64                `json:"wiki_page_meta_id" jsonschema:"ID of the wiki page's metadata record, the wiki_page_meta_id group.wiki_get answers. Not the page slug,required"`
	NoteID         int64                `json:"note_id"           jsonschema:"ID of the note to retrieve,required"`
}

// NoteCreateInput is a comment to add to a group wiki page.
type NoteCreateInput struct {
	GroupID        toolutil.StringOrInt `json:"group_id"             jsonschema:"Group ID or URL-encoded path,required"`
	WikiPageMetaID int64                `json:"wiki_page_meta_id"    jsonschema:"ID of the wiki page's metadata record, the wiki_page_meta_id group.wiki_get answers. Not the page slug,required"`
	Body           string               `json:"body"                 jsonschema:"Note body (Markdown supported),required"`
	Internal       *bool                `json:"internal,omitempty"   jsonschema:"Mark the note as internal, visible only to group members with at least the Planner role"`
	CreatedAt      string               `json:"created_at,omitempty" jsonschema:"Backdate the note to this RFC 3339 timestamp (e.g. 2026-01-15T10:00:00Z). Requires administrator or group owner permissions. Ignored otherwise."`
}

// NoteUpdateInput is the new body of a comment on a group wiki page.
type NoteUpdateInput struct {
	GroupID        toolutil.StringOrInt `json:"group_id"          jsonschema:"Group ID or URL-encoded path,required"`
	WikiPageMetaID int64                `json:"wiki_page_meta_id" jsonschema:"ID of the wiki page's metadata record, the wiki_page_meta_id group.wiki_get answers. Not the page slug,required"`
	NoteID         int64                `json:"note_id"           jsonschema:"ID of the note to update,required"`
	Body           string               `json:"body"              jsonschema:"Updated note body (Markdown supported),required"`
}

// NoteDeleteInput names the comment on a group wiki page to delete.
type NoteDeleteInput struct {
	GroupID        toolutil.StringOrInt `json:"group_id"          jsonschema:"Group ID or URL-encoded path,required"`
	WikiPageMetaID int64                `json:"wiki_page_meta_id" jsonschema:"ID of the wiki page's metadata record, the wiki_page_meta_id group.wiki_get answers. Not the page slug,required"`
	NoteID         int64                `json:"note_id"           jsonschema:"ID of the note to delete,required"`
}

// noteListQuery is the query of the list route. order_by and sort travel in
// the embedded [gl.ListOptions], whose fields carry the same keys.
type noteListQuery struct {
	gl.ListOptions
	ActivityFilter string `url:"activity_filter,omitempty" json:"activity_filter,omitempty"`
}

// noteCreateBody is the body of the create route.
type noteCreateBody struct {
	Body      string     `json:"body"`
	Internal  *bool      `json:"internal,omitempty"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
}

// noteUpdateBody is the body of the update route.
type noteUpdateBody struct {
	Body string `json:"body"`
}

// toNoteOutput converts a decoded note, and what the captured response adds
// to it, through the shared conversion.
func toNoteOutput(n *gl.Note, extra toolutil.NoteExtra) NoteOutput {
	return NoteOutput(toolutil.NoteOutputFromGitLab(n, extra))
}

// requirePage holds the two identifiers every route of a page's comments
// carries in its path, and refuses a call that has ended.
func requirePage(ctx context.Context, op string, groupID toolutil.StringOrInt, metaID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if groupID == "" {
		return toolutil.WrapErrWithMessage(op, toolutil.ErrFieldRequired("group_id"))
	}
	if metaID <= 0 {
		return toolutil.ErrRequiredInt64(op, "wiki_page_meta_id")
	}
	return nil
}

// ListNotes lists the comments on a group wiki page, through GET
// /groups/:id/wiki_pages/:noteable_id/notes.
func ListNotes(ctx context.Context, client *gitlabclient.Client, input NoteListInput) (NoteListOutput, error) {
	if err := requirePage(ctx, opNoteList, input.GroupID, input.WikiPageMetaID); err != nil {
		return NoteListOutput{}, err
	}
	query := noteListQuery{ActivityFilter: input.ActivityFilter}
	query.OrderBy, query.Sort = input.OrderBy, input.Sort
	toolutil.ApplyListOptions(&query.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(pageNotesPathFormat, gl.PathEscape(string(input.GroupID)), input.WikiPageMetaID)
	req, err := client.GL().NewRequest(http.MethodGet, path, &query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return NoteListOutput{}, toolutil.WrapErr(opNoteList, err)
	}
	var notes []*gl.Note
	resp, err := client.GL().Do(req, &notes)
	if err != nil {
		return NoteListOutput{}, toolutil.WrapErrWithStatusHint(opNoteList, err, http.StatusNotFound, pageNotFoundHint)
	}
	extras, err := toolutil.CapturedNotes(captured, len(notes))
	if err != nil {
		return NoteListOutput{}, toolutil.WrapErr(opNoteList, err)
	}
	out := make([]NoteOutput, len(notes))
	for i, n := range notes {
		out[i] = toNoteOutput(n, extras[i])
	}
	return NoteListOutput{Notes: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// GetNote reads one comment on a group wiki page, through GET
// /groups/:id/wiki_pages/:noteable_id/notes/:note_id.
func GetNote(ctx context.Context, client *gitlabclient.Client, input NoteGetInput) (NoteOutput, error) {
	if err := requirePage(ctx, opNoteGet, input.GroupID, input.WikiPageMetaID); err != nil {
		return NoteOutput{}, err
	}
	if input.NoteID <= 0 {
		return NoteOutput{}, toolutil.ErrRequiredInt64(opNoteGet, "note_id")
	}
	path := fmt.Sprintf(pageNotePathFormat, gl.PathEscape(string(input.GroupID)), input.WikiPageMetaID, input.NoteID)
	return sendNote(ctx, client, opNoteGet, http.MethodGet, path, nil)
}

// CreateNote adds a comment to a group wiki page, through POST
// /groups/:id/wiki_pages/:noteable_id/notes.
func CreateNote(ctx context.Context, client *gitlabclient.Client, input NoteCreateInput) (NoteOutput, error) {
	if err := requirePage(ctx, opNoteCreate, input.GroupID, input.WikiPageMetaID); err != nil {
		return NoteOutput{}, err
	}
	if input.Body == "" {
		return NoteOutput{}, toolutil.WrapErrWithMessage(opNoteCreate, toolutil.ErrFieldRequired("body"))
	}
	createdAt, err := toolutil.ParseTimeField("created_at", input.CreatedAt)
	if err != nil {
		return NoteOutput{}, fmt.Errorf("%s: %w", opNoteCreate, err)
	}
	body := noteCreateBody{Body: toolutil.NormalizeText(input.Body), Internal: input.Internal, CreatedAt: createdAt}
	path := fmt.Sprintf(pageNotesPathFormat, gl.PathEscape(string(input.GroupID)), input.WikiPageMetaID)
	return sendNote(ctx, client, opNoteCreate, http.MethodPost, path, &body)
}

// UpdateNote replaces the body of a comment on a group wiki page, through
// PUT /groups/:id/wiki_pages/:noteable_id/notes/:note_id.
func UpdateNote(ctx context.Context, client *gitlabclient.Client, input NoteUpdateInput) (NoteOutput, error) {
	if err := requirePage(ctx, opNoteUpdate, input.GroupID, input.WikiPageMetaID); err != nil {
		return NoteOutput{}, err
	}
	if input.NoteID <= 0 {
		return NoteOutput{}, toolutil.ErrRequiredInt64(opNoteUpdate, "note_id")
	}
	if input.Body == "" {
		return NoteOutput{}, toolutil.WrapErrWithMessage(opNoteUpdate, toolutil.ErrFieldRequired("body"))
	}
	body := noteUpdateBody{Body: toolutil.NormalizeText(input.Body)}
	path := fmt.Sprintf(pageNotePathFormat, gl.PathEscape(string(input.GroupID)), input.WikiPageMetaID, input.NoteID)
	return sendNote(ctx, client, opNoteUpdate, http.MethodPut, path, &body)
}

// DeleteNote removes a comment from a group wiki page, through DELETE
// /groups/:id/wiki_pages/:noteable_id/notes/:note_id.
func DeleteNote(ctx context.Context, client *gitlabclient.Client, input NoteDeleteInput) error {
	if err := requirePage(ctx, opNoteDelete, input.GroupID, input.WikiPageMetaID); err != nil {
		return err
	}
	if input.NoteID <= 0 {
		return toolutil.ErrRequiredInt64(opNoteDelete, "note_id")
	}
	path := fmt.Sprintf(pageNotePathFormat, gl.PathEscape(string(input.GroupID)), input.WikiPageMetaID, input.NoteID)
	req, err := client.GL().NewRequest(http.MethodDelete, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErrWithMessage(opNoteDelete, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return noteRefusal(opNoteDelete, err)
	}
	return nil
}

// sendNote sends one request that answers a note: the read, the create and
// the update, the last two with the body given.
func sendNote(ctx context.Context, client *gitlabclient.Client, op, method, path string, body any) (NoteOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return NoteOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	var note gl.Note
	if _, err = client.GL().Do(req, &note); err != nil {
		return NoteOutput{}, noteRefusal(op, err)
	}
	extra, err := toolutil.CapturedNote(captured)
	if err != nil {
		return NoteOutput{}, toolutil.WrapErr(op, err)
	}
	return toNoteOutput(&note, extra), nil
}

// noteRefusal wraps what GitLab refused a comment request with: a missing
// permission names who may write the note, anything else the identifiers.
func noteRefusal(op string, err error) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err,
			"commenting on a group wiki page requires read access to the group's wiki; only the note's author or a Maintainer or Owner can edit or delete it, and a system note cannot be changed")
	}
	if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
		return toolutil.WrapErrWithHint(op, err, "body is required and rendered as GitLab Flavored Markdown (at most 1,000,000 characters)")
	}
	return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, pageNotFoundHint)
}
