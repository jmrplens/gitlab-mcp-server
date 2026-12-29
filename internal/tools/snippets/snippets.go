// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package snippets

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ---------------------------------------------------------------------------
// Shared output types
// ---------------------------------------------------------------------------.

// SnippetAuthorOutput is the author object embedded in snippet payloads,
// which GitLab renders with lib/api/entities/user_basic.rb. gl.SnippetAuthor's
// email and created_at are keys that entity never sends, so they are not
// published, and public_email, locked, avatar_url and web_url, which it does
// send and gl.SnippetAuthor does not model, are read off the captured
// response by [toolutil.FillEmbeddedUsers]. It is replicated here rather than
// imported from a sibling package to preserve the zero-import-cycle
// constraint (C-IMPORTS).
type SnippetAuthorOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	PublicEmail string `json:"public_email,omitempty"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Locked      bool   `json:"locked,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
}

// snippetAuthorOutput maps a gl.SnippetAuthor into its output shape.
func snippetAuthorOutput(a gl.SnippetAuthor) *SnippetAuthorOutput {
	return &SnippetAuthorOutput{
		ID:       a.ID,
		Username: a.Username,
		Name:     a.Name,
		State:    a.State,
	}
}

// FileOutput mirrors gl.SnippetFile, the file object embedded in snippet
// payloads (path and raw URL), surfaced on the canonical "files" key.
type FileOutput struct {
	Path   string `json:"path"`
	RawURL string `json:"raw_url"`
}

// Output represents a single snippet. It mirrors gl.Snippet, surfacing the full
// nested author object and repository_storage per the 1:1 audit policy.
type Output struct {
	toolutil.HintableOutput
	ID                int64                `json:"id"`
	Title             string               `json:"title"`
	FileName          string               `json:"file_name"`
	Description       string               `json:"description"`
	Visibility        string               `json:"visibility"`
	Author            *SnippetAuthorOutput `json:"author,omitempty"`
	ProjectID         int64                `json:"project_id,omitempty"`
	WebURL            string               `json:"web_url"`
	RawURL            string               `json:"raw_url"`
	RepositoryStorage string               `json:"repository_storage,omitempty" tier:"premium"`
	Files             []FileOutput         `json:"files,omitempty"`
	// SSHURLToRepo and HTTPURLToRepo clone the snippet's repository, and GitLab
	// sends them once that repository exists.
	SSHURLToRepo  string     `json:"ssh_url_to_repo,omitempty"`
	HTTPURLToRepo string     `json:"http_url_to_repo,omitempty"`
	Imported      bool       `json:"imported"`
	ImportedFrom  string     `json:"imported_from,omitempty"`
	CreatedAt     *time.Time `json:"created_at,omitempty"`
	UpdatedAt     *time.Time `json:"updated_at,omitempty"`
}

// ListOutput represents a list of snippets with pagination.
type ListOutput struct {
	toolutil.HintableOutput
	Snippets   []Output                  `json:"snippets"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ContentOutput represents raw snippet content.
type ContentOutput struct {
	toolutil.HintableOutput
	SnippetID int64  `json:"snippet_id"`
	Content   string `json:"content"`
}

// FileContentOutput represents raw snippet file content.
type FileContentOutput struct {
	toolutil.HintableOutput
	SnippetID int64  `json:"snippet_id"`
	Ref       string `json:"ref"`
	FileName  string `json:"file_name"`
	Content   string `json:"content"`
}

// snippetListOutput pairs a page of snippets with its pagination. It is the
// whole tail of every snippet listing, which differ only in the call they
// make.
func snippetListOutput(snippets []*gl.Snippet, resp *gl.Response) ListOutput {
	out := ListOutput{Pagination: toolutil.PaginationFromResponse(resp)}
	for _, s := range snippets {
		out.Snippets = append(out.Snippets, convertSnippet(s))
	}
	return out
}

// convertSnippet maps a GitLab snippet into the MCP output shape.
func convertSnippet(s *gl.Snippet) Output {
	out := Output{
		ID:                s.ID,
		Title:             s.Title,
		FileName:          s.FileName,
		Description:       s.Description,
		Visibility:        s.Visibility,
		ProjectID:         s.ProjectID,
		WebURL:            s.WebURL,
		RawURL:            s.RawURL,
		RepositoryStorage: s.RepositoryStorage,
		SSHURLToRepo:      s.SSHURLToRepo,
		HTTPURLToRepo:     s.HTTPURLToRepo,
		Imported:          s.Imported,
		ImportedFrom:      s.ImportedFrom,
		CreatedAt:         s.CreatedAt,
		UpdatedAt:         s.UpdatedAt,
	}
	out.Author = snippetAuthorOutput(s.Author)
	for _, f := range s.Files {
		out.Files = append(out.Files, FileOutput{Path: f.Path, RawURL: f.RawURL})
	}
	return out
}

// ---------------------------------------------------------------------------
// Shared input types for file operations
// ---------------------------------------------------------------------------.

// CreateFileInput represents a file to include when creating a snippet.
type CreateFileInput struct {
	FilePath string `json:"file_path" jsonschema:"File path for the snippet file,required"`
	Content  string `json:"content" jsonschema:"Content of the file,required"`
}

// UpdateFileInput represents a file operation when updating a snippet.
type UpdateFileInput struct {
	Action       string  `json:"action" jsonschema:"File action: create, update, delete, move,required"`
	FilePath     string  `json:"file_path" jsonschema:"Snippet file path to create/update/delete. For project_update use the file_path returned by project_get,required"`
	Content      *string `json:"content,omitempty" jsonschema:"File content. Required for create and update, which refuse an empty string. On a move, leave it out to keep the file's content. An empty string there empties the file, which GitLab refuses for the first entry of files"`
	PreviousPath string  `json:"previous_path,omitempty" jsonschema:"Previous file path (for move)"`
}

// snippetVisibility returns a GitLab visibility value, defaulting snippets to private.
func snippetVisibility(value string) *gl.VisibilityValue {
	if value == "" {
		value = "private"
	}
	visibility := gl.VisibilityValue(value)
	return &visibility
}

// createSnippetFiles creates snippet files for the snippets package.
func createSnippetFiles(files []CreateFileInput) *[]*gl.CreateSnippetFileOptions {
	if len(files) == 0 {
		return nil
	}
	options := make([]*gl.CreateSnippetFileOptions, len(files))
	for i, file := range files {
		options[i] = &gl.CreateSnippetFileOptions{
			FilePath: new(file.FilePath),
			Content:  new(file.Content),
		}
	}
	return &options
}

// validateCreateSnippetContent validates the two supported snippet creation
// modes: single-file snippets require fileName and content when files is empty,
// while multi-file snippets require FilePath and Content on every file entry.
// A call with no file at all is told both ways of giving one, and so is a call
// giving both, files beside a content; a single-file call missing one of its
// two fields returns [toolutil.ErrFieldRequired]; and invalid multi-file
// entries include the offending files[index] field in the error.
//
// GitLab holds both create routes to exactly_one_of :files, :content and
// answers files beside a content with a 400, while the project create, which
// sends the single file as files, would send the files alone and drop the
// content. A field counts here only with a value, which is when the handlers
// send it. The catalog's oneOf states the choice as data, and no tool's served
// input schema may carry it at its root, which the Anthropic Messages API
// refuses for a whole tool list, so this is what tells every surface.
func validateCreateSnippetContent(fileName, content string, files []CreateFileInput) error {
	if len(files) > 0 && content != "" {
		return errors.New("files and content are mutually exclusive: give the snippet a list of files, or the one file of a single-file snippet as file_name with content, not both")
	}
	if len(files) == 0 {
		if fileName == "" && content == "" {
			return errors.New("files, or file_name with content, is required: give the snippet a list of files, or the one file of a single-file snippet")
		}
		if fileName == "" {
			return toolutil.ErrFieldRequired("file_name")
		}
		if content == "" {
			return toolutil.ErrFieldRequired("content")
		}
		return nil
	}
	for index, file := range files {
		if file.FilePath == "" {
			return fmt.Errorf("files[%d].file_path is required", index)
		}
		if file.Content == "" {
			return fmt.Errorf("files[%d].content is required", index)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Markdown formatters
// ---------------------------------------------------------------------------.

// extractProjectPath extracts the project path from a GitLab snippet web URL.
// For project snippets the URL has the form https://host/group/project/-/snippets/ID.
// Returns an empty string for personal snippets or unparseable URLs.
func extractProjectPath(webURL string) string {
	const marker = "/-/snippets/"
	u, err := url.Parse(webURL)
	if err != nil || u.Scheme == "" {
		return ""
	}
	before, _, found := strings.Cut(u.Path, marker)
	if !found {
		return ""
	}
	return strings.TrimPrefix(before, "/")
}

// snippetsHaveProject reports whether any snippet output belongs to a project.
func snippetsHaveProject(snippets []Output) bool {
	for _, s := range snippets {
		if s.ProjectID != 0 {
			return true
		}
	}
	return false
}

// writeProjectSnippetTable writes the snippet rows a page of project snippets
// renders as, through the shared table writers rather than as hand-written
// pipes, and with the author's handle through [toolutil.MdUserHandle], which
// renders nothing for a snippet GitLab sent no author for instead of a bare
// "@".
func writeProjectSnippetTable(b *strings.Builder, snippets []Output) {
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Title", "Project", "Visibility", "Author", "Files"))
	for _, s := range snippets {
		proj := resolveProjectLabel(s)
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(s.ID, 10),
			toolutil.MdTitleLink(s.Title, s.WebURL),
			toolutil.EscapeMdTableCell(proj),
			toolutil.EscapeMdTableCell(s.Visibility),
			toolutil.MdUserHandle(authorUsername(s.Author)),
			strconv.Itoa(len(s.Files)),
		))
	}
}

// resolveProjectLabel resolves project label for the snippets package.
func resolveProjectLabel(s Output) string {
	if s.ProjectID == 0 {
		return ""
	}
	if pp := extractProjectPath(s.WebURL); pp != "" {
		return pp
	}
	return strconv.FormatInt(s.ProjectID, 10)
}

// writeSimpleSnippetTable writes the rows a page of personal snippets renders
// as, on the same terms as [writeProjectSnippetTable] without the project
// column.
func writeSimpleSnippetTable(b *strings.Builder, snippets []Output) {
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Title", "Visibility", "Author", "Files"))
	for _, s := range snippets {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(s.ID, 10),
			toolutil.MdTitleLink(s.Title, s.WebURL),
			toolutil.EscapeMdTableCell(s.Visibility),
			toolutil.MdUserHandle(authorUsername(s.Author)),
			strconv.Itoa(len(s.Files)),
		))
	}
}

// authorUsername returns the snippet author's username, or an empty string when
// the author object is nil (e.g. minimal payloads).
func authorUsername(a *SnippetAuthorOutput) string {
	if a == nil {
		return ""
	}
	return a.Username
}

// ---------------------------------------------------------------------------
// Personal Snippet Handlers (SnippetsService)
// ---------------------------------------------------------------------------.

// ListInput carries pagination for the authenticated user's snippets. The
// offset pagination maps onto the embedded gl.ListOptions; its keyset fields
// are not offered, since GitLab pages the snippet lists by offset alone, and
// neither are order_by and sort, which no snippet list route declares
// (issue 1670).
type ListInput struct {
	CreatedAfter  string `json:"created_after,omitempty"  jsonschema:"Only snippets created at or after this time, an ISO 8601 timestamp such as 2026-01-01T08:30:00Z. A date such as 2026-01-01 is read as midnight UTC"`
	CreatedBefore string `json:"created_before,omitempty" jsonschema:"Only snippets created at or before this time, an ISO 8601 timestamp such as 2026-02-01T18:00:00Z. A date such as 2026-02-01 is read as midnight UTC"`
	toolutil.PaginationInput
}

// createdRange returns the params that bound a snippet list by its creation
// time, which client-go models on the administrator's list alone, or the
// refusal of a bound that is no date.
func createdRange(after, before string) (toolutil.UnmodeledParams, error) {
	var createdAfter, createdBefore *time.Time
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: after, Dest: &createdAfter},
		toolutil.TimeInput{Field: "created_before", Value: before, Dest: &createdBefore},
	); err != nil {
		return nil, err
	}
	return toolutil.UnmodeledParams{"created_after": createdAfter, "created_before": createdBefore}, nil
}

// List lists all snippets for the current user.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	created, err := createdRange(input.CreatedAfter, input.CreatedBefore)
	if err != nil {
		return ListOutput{}, fmt.Errorf("snippet_list: %w", err)
	}
	opts := &gl.ListSnippetsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	snippets, resp, err := client.GL().Snippets.ListSnippets(opts, gl.WithContext(ctx), toolutil.SendUnmodeledParams(created))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("snippet_list", err, http.StatusUnauthorized,
			"this endpoint lists snippets owned by the authenticated user; ensure the access token has the 'api' scope")
	}
	out := snippetListOutput(snippets, resp)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ListAllInput carries the instance snippet listing filters and pagination.
// CreatedAfter/CreatedBefore/RepositoryStorage mirror
// gl.ListAllSnippetsOptions, while the offset pagination maps onto the
// embedded gl.ListOptions.
type ListAllInput struct {
	CreatedAfter      string `json:"created_after,omitempty"      jsonschema:"Filter snippets created after this time, an ISO 8601 timestamp such as 2026-01-01T08:30:00Z. A date such as 2026-01-01 is read as midnight UTC"`
	CreatedBefore     string `json:"created_before,omitempty"     jsonschema:"Filter snippets created before this time, an ISO 8601 timestamp such as 2026-02-01T18:00:00Z. A date such as 2026-02-01 is read as midnight UTC"`
	RepositoryStorage string `json:"repository_storage,omitempty" tier:"premium" jsonschema:"Filter by repository storage name (admin only)"`
	toolutil.PaginationInput
}

// ListAll lists every snippet on the instance the caller may read. The route
// asks only for a signed-in user, so a refusal gets no hint about a role.
func ListAll(ctx context.Context, client *gitlabclient.Client, input ListAllInput) (ListOutput, error) {
	opts := &gl.ListAllSnippetsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.RepositoryStorage != "" {
		opts.RepositoryStorage = new(input.RepositoryStorage)
	}
	// A bound that does not parse refuses the call. The guard this replaced
	// read only RFC 3339 and dropped anything else, a bare date included, so
	// the list answered every snippet the range was meant to leave out (issue
	// 1308). GitLab takes a timestamp for both bounds while client-go carries
	// them as dates, which would move a bound of 18:00 back to midnight UTC,
	// so the option struct's fields are left unset and
	// each bound is written as the instant given.
	var createdAfter, createdBefore *time.Time
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: input.CreatedAfter, Dest: &createdAfter},
		toolutil.TimeInput{Field: "created_before", Value: input.CreatedBefore, Dest: &createdBefore},
	); err != nil {
		return ListOutput{}, fmt.Errorf("snippet_list_all: %w", err)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	snippets, resp, err := client.GL().Snippets.ListAllSnippets(opts, gl.WithContext(ctx),
		toolutil.TimestampParam("created_after", createdAfter), toolutil.TimestampParam("created_before", createdBefore))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("snippet_list_all", err)
	}
	out := snippetListOutput(snippets, resp)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// GetInput identifies a personal snippet by global snippet ID.
type GetInput struct {
	SnippetID int64 `json:"snippet_id" jsonschema:"Snippet ID,required"`
}

// Get retrieves a single snippet by ID.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.SnippetID == 0 {
		return Output{}, toolutil.ErrFieldRequired("snippet_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	snippet, _, err := client.GL().Snippets.GetSnippet(input.SnippetID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("snippet_get", err, http.StatusNotFound,
			"verify snippet_id with snippet.list; private snippets are only accessible to the author")
	}
	out := convertSnippet(snippet)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ContentInput identifies the single-file snippet content to retrieve.
type ContentInput struct {
	SnippetID int64 `json:"snippet_id" jsonschema:"Snippet ID,required"`
}

// Content retrieves the raw content of a snippet.
func Content(ctx context.Context, client *gitlabclient.Client, input ContentInput) (ContentOutput, error) {
	if input.SnippetID == 0 {
		return ContentOutput{}, toolutil.ErrFieldRequired("snippet_id")
	}
	data, _, err := client.GL().Snippets.SnippetContent(input.SnippetID, gl.WithContext(ctx))
	if err != nil {
		return ContentOutput{}, toolutil.WrapErrWithStatusHint("snippet_content", err, http.StatusNotFound,
			"verify snippet_id with snippet.list; for multi-file snippets use snippet.file_content with a specific file_path")
	}
	return ContentOutput{SnippetID: input.SnippetID, Content: string(data)}, nil
}

// FileContentInput identifies a file inside a multi-file snippet at a Git ref.
type FileContentInput struct {
	SnippetID int64  `json:"snippet_id" jsonschema:"Snippet ID,required"`
	Ref       string `json:"ref" jsonschema:"Git ref (branch, tag, or commit SHA),required"`
	FileName  string `json:"file_name" jsonschema:"File name to retrieve,required"`
}

// FileContent retrieves the raw content of a specific file in a snippet.
func FileContent(ctx context.Context, client *gitlabclient.Client, input FileContentInput) (FileContentOutput, error) {
	if input.SnippetID == 0 {
		return FileContentOutput{}, toolutil.ErrFieldRequired("snippet_id")
	}
	if input.Ref == "" {
		return FileContentOutput{}, toolutil.ErrFieldRequired("ref")
	}
	if input.FileName == "" {
		return FileContentOutput{}, toolutil.ErrFieldRequired("file_name")
	}
	data, _, err := client.GL().Snippets.SnippetFileContent(input.SnippetID, input.Ref, input.FileName, gl.WithContext(ctx))
	if err != nil {
		return FileContentOutput{}, toolutil.WrapErrWithStatusHint("snippet_file_content", err, http.StatusNotFound,
			"verify snippet_id and file_path; ref defaults to 'main' but the snippet may use a different default branch")
	}
	return FileContentOutput{
		SnippetID: input.SnippetID,
		Ref:       input.Ref,
		FileName:  input.FileName,
		Content:   string(data),
	}, nil
}

// CreateInput describes a personal snippet and its initial file content.
type CreateInput struct {
	Title       string            `json:"title" jsonschema:"Snippet title,required"`
	FileName    string            `json:"file_name,omitempty" jsonschema:"File name (single-file snippet, deprecated in favor of files)"`
	Description string            `json:"description,omitempty" jsonschema:"Snippet description"`
	ContentBody string            `json:"content,omitempty" jsonschema:"Snippet content (single-file, deprecated in favor of files)"`
	Visibility  string            `json:"visibility,omitempty" jsonschema:"Visibility: private, internal, or public. Defaults to private when omitted"`
	Files       []CreateFileInput `json:"files,omitempty" jsonschema:"Files to include in the snippet"`
}

// Create creates a new personal snippet.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if input.Title == "" {
		return Output{}, toolutil.ErrFieldRequired("title")
	}
	if err := validateCreateSnippetContent(input.FileName, input.ContentBody, input.Files); err != nil {
		return Output{}, err
	}
	opts := &gl.CreateSnippetOptions{
		Title: new(input.Title),
	}
	if input.FileName != "" {
		opts.FileName = new(input.FileName)
	}
	if input.Description != "" {
		opts.Description = new(input.Description)
	}
	if input.ContentBody != "" {
		opts.Content = new(input.ContentBody)
	}
	opts.Visibility = snippetVisibility(input.Visibility)
	if files := createSnippetFiles(input.Files); files != nil {
		opts.Files = files
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	snippet, _, err := client.GL().Snippets.CreateSnippet(opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("snippet_create", err, http.StatusBadRequest,
			"title and content are required; visibility must be 'private', 'internal', or 'public'; instance may have disabled snippet creation")
	}
	out := convertSnippet(snippet)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// UpdateInput identifies a personal snippet and the metadata or file operations to apply.
type UpdateInput struct {
	SnippetID   int64             `json:"snippet_id" jsonschema:"Snippet ID,required"`
	Title       string            `json:"title,omitempty" jsonschema:"New title"`
	FileName    string            `json:"file_name,omitempty" jsonschema:"New file name (single-file, deprecated in favor of files)"`
	Description *string           `json:"description,omitempty" jsonschema:"New description. Pass an empty string to remove it. Omit the field to leave it untouched"`
	ContentBody string            `json:"content,omitempty" jsonschema:"New content (single-file, deprecated in favor of files)"`
	Visibility  string            `json:"visibility,omitempty" jsonschema:"New visibility: private, internal, or public"`
	Files       []UpdateFileInput `json:"files,omitempty" jsonschema:"File operations to apply"`
}

// Update updates an existing personal snippet.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if input.SnippetID == 0 {
		return Output{}, toolutil.ErrFieldRequired("snippet_id")
	}
	opts := buildUpdateOpts(input)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	snippet, _, err := client.GL().Snippets.UpdateSnippet(input.SnippetID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint("snippet_update", err,
				"updating a snippet requires being the author or having admin privileges; verify snippet_id with snippet.list")
		}
		return Output{}, toolutil.WrapErrWithMessage("snippet_update", err)
	}
	out := convertSnippet(snippet)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// buildUpdateOpts constructs the request parameters from the input.
func buildUpdateOpts(input UpdateInput) *gl.UpdateSnippetOptions {
	opts := &gl.UpdateSnippetOptions{}
	if input.Title != "" {
		opts.Title = new(input.Title)
	}
	if input.FileName != "" {
		opts.FileName = new(input.FileName)
	}
	// Presence decides, never emptiness: an empty description is the caller
	// removing it (issue 1306).
	opts.Description = input.Description
	if input.ContentBody != "" {
		opts.Content = new(input.ContentBody)
	}
	if input.Visibility != "" {
		v := gl.VisibilityValue(input.Visibility)
		opts.Visibility = &v
	}
	if len(input.Files) > 0 {
		opts.Files = buildUpdateFileOpts(input.Files)
	}
	return opts
}

// buildUpdateFileOpts constructs the request parameters from the input.
func buildUpdateFileOpts(files []UpdateFileInput) *[]*gl.UpdateSnippetFileOptions {
	out := make([]*gl.UpdateSnippetFileOptions, len(files))
	for i, f := range files {
		out[i] = &gl.UpdateSnippetFileOptions{
			Action:   new(f.Action),
			FilePath: new(f.FilePath),
			Content:  f.Content,
		}
		if f.PreviousPath != "" {
			out[i].PreviousPath = new(f.PreviousPath)
		}
	}
	return &out
}

// DeleteInput identifies the personal snippet to delete.
type DeleteInput struct {
	SnippetID int64 `json:"snippet_id" jsonschema:"Snippet ID,required"`
}

// Delete deletes a personal snippet.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.SnippetID == 0 {
		return toolutil.ErrFieldRequired("snippet_id")
	}
	_, err := client.GL().Snippets.DeleteSnippet(input.SnippetID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return toolutil.WrapErrWithHint("snippet_delete", err,
				"deleting a snippet requires being the author or having admin privileges")
		}
		return toolutil.WrapErrWithMessage("snippet_delete", err)
	}
	return nil
}

// ExploreInput carries the filters and pagination of public snippet
// discovery. The offset pagination maps onto the embedded gl.ListOptions.
type ExploreInput struct {
	CreatedAfter  string `json:"created_after,omitempty"  jsonschema:"Only snippets created at or after this time, an ISO 8601 timestamp such as 2026-01-01T08:30:00Z. A date such as 2026-01-01 is read as midnight UTC"`
	CreatedBefore string `json:"created_before,omitempty" jsonschema:"Only snippets created at or before this time, an ISO 8601 timestamp such as 2026-02-01T18:00:00Z. A date such as 2026-02-01 is read as midnight UTC"`
	toolutil.PaginationInput
}

// Explore lists all public snippets.
func Explore(ctx context.Context, client *gitlabclient.Client, input ExploreInput) (ListOutput, error) {
	created, err := createdRange(input.CreatedAfter, input.CreatedBefore)
	if err != nil {
		return ListOutput{}, fmt.Errorf("snippet_explore: %w", err)
	}
	opts := &gl.ExploreSnippetsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	snippets, resp, err := client.GL().Snippets.ExploreSnippets(opts, gl.WithContext(ctx), toolutil.SendUnmodeledParams(created))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("snippet_explore", err, http.StatusForbidden,
			"exploring all public snippets may be restricted by instance configuration")
	}
	out := snippetListOutput(snippets, resp)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}
