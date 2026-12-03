// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wikis

import (
	"context"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a project wiki page's comments. GitLab files a comment on a
// wiki page under the page's metadata record (WikiPage::Meta), so the
// noteable segment is the page's wiki_page_meta_id, which wiki.get and
// wiki.list answer, and never its slug: GitLab answers a slug there with 404.
const (
	pageNotesPathFormat = "projects/%s/wiki_pages/%d/notes"
	pageNotePathFormat  = "projects/%s/wiki_pages/%d/notes/%d"
)

// noteActivityFilters are the values GitLab accepts for activity_filter on
// the list route (Notes::RenderService's filter in lib/api/notes.rb):
// every note, the comments people wrote, or the system notes alone.
var noteActivityFilters = []string{"all_notes", "only_comments", "only_activity"}

// NoteOutput is a comment on a wiki page: a type of its own over
// [toolutil.NoteOutput], the canonical REST note shape the issue, merge
// request and snippet note packages share, every field GitLab's Note entity
// sends. It is a defined type rather than an alias because the Markdown
// registry is keyed by type, and an alias would render a wiki comment with
// another package's card (issue 1291).
type NoteOutput toolutil.NoteOutput

// NoteListOutput holds a page of the comments on a wiki page.
type NoteListOutput struct {
	toolutil.HintableOutput
	Notes      []NoteOutput              `json:"notes"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// NoteListInput names the wiki page whose comments are listed, and how.
type NoteListInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"                jsonschema:"Project ID or URL-encoded path,required"`
	WikiPageMetaID int64                `json:"wiki_page_meta_id"         jsonschema:"ID of the wiki page's metadata record, the wiki_page_meta_id wiki.get answers. Not the page slug,required"`
	ActivityFilter string               `json:"activity_filter,omitempty" jsonschema:"Which notes to list: all_notes (default), only_comments or only_activity"`
	OrderBy        string               `json:"order_by,omitempty"        jsonschema:"Order by field (created_at, updated_at)"`
	Sort           string               `json:"sort,omitempty"            jsonschema:"Sort direction (asc, desc)"`
	toolutil.PaginationInput
}

// NoteGetInput names one comment on a wiki page.
type NoteGetInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	WikiPageMetaID int64                `json:"wiki_page_meta_id" jsonschema:"ID of the wiki page's metadata record, the wiki_page_meta_id wiki.get answers. Not the page slug,required"`
	NoteID         int64                `json:"note_id"           jsonschema:"ID of the note to retrieve,required"`
}

// NoteCreateInput is a comment to add to a wiki page.
type NoteCreateInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"           jsonschema:"Project ID or URL-encoded path,required"`
	WikiPageMetaID int64                `json:"wiki_page_meta_id"    jsonschema:"ID of the wiki page's metadata record, the wiki_page_meta_id wiki.get answers. Not the page slug,required"`
	Body           string               `json:"body"                 jsonschema:"Note body (Markdown supported),required"`
	Internal       *bool                `json:"internal,omitempty"   jsonschema:"Mark the note as internal, visible only to project members with at least the Reporter role"`
	CreatedAt      string               `json:"created_at,omitempty" jsonschema:"Backdate the note to this RFC 3339 timestamp (e.g. 2026-01-15T10:00:00Z). Requires administrator or project/group owner permissions. Ignored otherwise."`
}

// NoteUpdateInput is the new body of a comment on a wiki page.
type NoteUpdateInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	WikiPageMetaID int64                `json:"wiki_page_meta_id" jsonschema:"ID of the wiki page's metadata record, the wiki_page_meta_id wiki.get answers. Not the page slug,required"`
	NoteID         int64                `json:"note_id"           jsonschema:"ID of the note to update,required"`
	Body           string               `json:"body"              jsonschema:"Updated note body (Markdown supported),required"`
}

// NoteDeleteInput names the comment on a wiki page to delete.
type NoteDeleteInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	WikiPageMetaID int64                `json:"wiki_page_meta_id" jsonschema:"ID of the wiki page's metadata record, the wiki_page_meta_id wiki.get answers. Not the page slug,required"`
	NoteID         int64                `json:"note_id"           jsonschema:"ID of the note to delete,required"`
}

// noteListQuery is the query of the list route, which NewRequest encodes for
// a GET. order_by and sort travel in the embedded [gl.ListOptions], whose
// fields carry the same keys.
type noteListQuery struct {
	gl.ListOptions
	ActivityFilter string `url:"activity_filter,omitempty" json:"activity_filter,omitempty"`
}

// noteCreateBody is the body of the create route, which NewRequest encodes
// as JSON for a POST.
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
// to it, through the shared conversion in [toolutil.NoteOutputFromGitLab].
func toNoteOutput(n *gl.Note, extra toolutil.NoteExtra) NoteOutput {
	return NoteOutput(toolutil.NoteOutputFromGitLab(n, extra))
}

// requirePage holds the two identifiers every route of a page's comments
// carries in its path.
func requirePage(op string, projectID toolutil.StringOrInt, metaID int64) error {
	if projectID == "" {
		return toolutil.WrapErrWithMessage(op, toolutil.ErrFieldRequired("project_id"))
	}
	if metaID <= 0 {
		return toolutil.ErrRequiredInt64(op, "wiki_page_meta_id")
	}
	return nil
}

// pageNotFoundHint is what a 404 from a route of a page's comments names:
// the identifier GitLab wants in the path and where to read it.
const pageNotFoundHint = "verify project_id, and pass the page's wiki_page_meta_id as wiki.get answers it, not its slug; a note_id must be one wiki.note_list lists"

// ListNotes lists the comments on a project wiki page. client-go has no
// method for the route, so the request is built here.
func ListNotes(ctx context.Context, client *gitlabclient.Client, input NoteListInput) (NoteListOutput, error) {
	const op = "wikiNoteList"
	if err := ctx.Err(); err != nil {
		return NoteListOutput{}, err
	}
	if err := requirePage(op, input.ProjectID, input.WikiPageMetaID); err != nil {
		return NoteListOutput{}, err
	}
	query := noteListQuery{ActivityFilter: input.ActivityFilter, OrderBy: input.OrderBy, Sort: input.Sort}
	toolutil.ApplyListOptions(&query.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(pageNotesPathFormat, gl.PathEscape(string(input.ProjectID)), input.WikiPageMetaID)
	req, err := client.GL().NewRequest(http.MethodGet, path, &query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return NoteListOutput{}, toolutil.WrapErr(op, err)
	}
	var notes []*gl.Note
	resp, err := client.GL().Do(req, &notes)
	if err != nil {
		return NoteListOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, pageNotFoundHint)
	}
	extras, err := toolutil.CapturedNotes(captured, len(notes))
	if err != nil {
		return NoteListOutput{}, toolutil.WrapErr(op, err)
	}
	out := make([]NoteOutput, len(notes))
	for i, n := range notes {
		out[i] = toNoteOutput(n, extras[i])
	}
	return NoteListOutput{Notes: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// GetNote reads one comment on a project wiki page. client-go has no method
// for the route, so the request is built here.
func GetNote(ctx context.Context, client *gitlabclient.Client, input NoteGetInput) (NoteOutput, error) {
	const op = "wikiNoteGet"
	if err := ctx.Err(); err != nil {
		return NoteOutput{}, err
	}
	if err := requirePage(op, input.ProjectID, input.WikiPageMetaID); err != nil {
		return NoteOutput{}, err
	}
	if input.NoteID <= 0 {
		return NoteOutput{}, toolutil.ErrRequiredInt64(op, "note_id")
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(pageNotePathFormat, gl.PathEscape(string(input.ProjectID)), input.WikiPageMetaID, input.NoteID)
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return NoteOutput{}, toolutil.WrapErr(op, err)
	}
	var note gl.Note
	if _, err = client.GL().Do(req, &note); err != nil {
		return NoteOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, pageNotFoundHint)
	}
	extra, err := toolutil.CapturedNote(captured)
	if err != nil {
		return NoteOutput{}, toolutil.WrapErr(op, err)
	}
	return toNoteOutput(&note, extra), nil
}

// CreateNote adds a comment to a project wiki page. client-go has no method
// for the route, so the request is built here.
func CreateNote(ctx context.Context, client *gitlabclient.Client, input NoteCreateInput) (NoteOutput, error) {
	const op = "wikiNoteCreate"
	if err := ctx.Err(); err != nil {
		return NoteOutput{}, err
	}
	if err := requirePage(op, input.ProjectID, input.WikiPageMetaID); err != nil {
		return NoteOutput{}, err
	}
	if input.Body == "" {
		return NoteOutput{}, toolutil.WrapErrWithMessage(op, toolutil.ErrFieldRequired("body"))
	}
	createdAt, err := toolutil.ParseTimeField("created_at", input.CreatedAt)
	if err != nil {
		return NoteOutput{}, fmt.Errorf("%s: %w", op, err)
	}
	body := noteCreateBody{Body: toolutil.NormalizeText(input.Body), Internal: input.Internal, CreatedAt: createdAt}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(pageNotesPathFormat, gl.PathEscape(string(input.ProjectID)), input.WikiPageMetaID)
	req, err := client.GL().NewRequest(http.MethodPost, path, &body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return NoteOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	var note gl.Note
	if _, err = client.GL().Do(req, &note); err != nil {
		switch {
		case toolutil.IsPermissionRefusal(err):
			return NoteOutput{}, toolutil.WrapErrWithHint(op, err,
				"commenting on a wiki page requires read access to the project's wiki and permission to comment in the project")
		case toolutil.IsHTTPStatus(err, http.StatusNotFound):
			return NoteOutput{}, toolutil.WrapErrWithHint(op, err, pageNotFoundHint)
		}
		return NoteOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusBadRequest,
			"body is required and rendered as GitLab Flavored Markdown (at most 1,000,000 characters)")
	}
	extra, err := toolutil.CapturedNote(captured)
	if err != nil {
		return NoteOutput{}, toolutil.WrapErr(op, err)
	}
	return toNoteOutput(&note, extra), nil
}

// UpdateNote replaces the body of a comment on a project wiki page. client-go
// has no method for the route, so the request is built here.
func UpdateNote(ctx context.Context, client *gitlabclient.Client, input NoteUpdateInput) (NoteOutput, error) {
	const op = "wikiNoteUpdate"
	if err := ctx.Err(); err != nil {
		return NoteOutput{}, err
	}
	if err := requirePage(op, input.ProjectID, input.WikiPageMetaID); err != nil {
		return NoteOutput{}, err
	}
	if input.NoteID <= 0 {
		return NoteOutput{}, toolutil.ErrRequiredInt64(op, "note_id")
	}
	if input.Body == "" {
		return NoteOutput{}, toolutil.WrapErrWithMessage(op, toolutil.ErrFieldRequired("body"))
	}
	body := noteUpdateBody{Body: toolutil.NormalizeText(input.Body)}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(pageNotePathFormat, gl.PathEscape(string(input.ProjectID)), input.WikiPageMetaID, input.NoteID)
	req, err := client.GL().NewRequest(http.MethodPut, path, &body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return NoteOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	var note gl.Note
	if _, err = client.GL().Do(req, &note); err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return NoteOutput{}, toolutil.WrapErrWithHint(op, err,
				"only the note's author or a Maintainer or Owner can edit it, and a system note cannot be edited")
		}
		return NoteOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, pageNotFoundHint)
	}
	extra, err := toolutil.CapturedNote(captured)
	if err != nil {
		return NoteOutput{}, toolutil.WrapErr(op, err)
	}
	return toNoteOutput(&note, extra), nil
}

// DeleteNote removes a comment from a project wiki page. client-go has no
// method for the route, so the request is built here.
func DeleteNote(ctx context.Context, client *gitlabclient.Client, input NoteDeleteInput) error {
	const op = "wikiNoteDelete"
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := requirePage(op, input.ProjectID, input.WikiPageMetaID); err != nil {
		return err
	}
	if input.NoteID <= 0 {
		return toolutil.ErrRequiredInt64(op, "note_id")
	}

	path := fmt.Sprintf(pageNotePathFormat, gl.PathEscape(string(input.ProjectID)), input.WikiPageMetaID, input.NoteID)
	req, err := client.GL().NewRequest(http.MethodDelete, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErrWithMessage(op, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return toolutil.WrapErrWithHint(op, err,
				"only the note's author or a Maintainer or Owner can delete it, and a system note cannot be deleted")
		}
		return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, pageNotFoundHint)
	}
	return nil
}
