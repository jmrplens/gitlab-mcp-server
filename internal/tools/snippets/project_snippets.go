// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package snippets

import (
	"bytes"
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ---------------------------------------------------------------------------
// Project Snippet Handlers (ProjectSnippetsService)
// ---------------------------------------------------------------------------.

// ProjectListInput selects a project snippet page. OrderBy, Sort and the
// offset pagination map onto the embedded gl.ListOptions; its keyset fields
// are not offered, since GitLab pages this list by offset alone.
type ProjectListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"          jsonschema:"Project ID or path,required"`
	OrderBy   string               `json:"order_by,omitempty"  jsonschema:"Column to order results by (e.g. id, created_at, updated_at)"`
	Sort      string               `json:"sort,omitempty"      jsonschema:"Sort direction (asc, desc)"`
	toolutil.PaginationInput
}

// ProjectList lists snippets for a project.
func ProjectList(ctx context.Context, client *gitlabclient.Client, input ProjectListInput) (ListOutput, error) {
	if input.ProjectID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	opts := &gl.ListProjectSnippetsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	applyOrderSort(&opts.ListOptions, input.OrderBy, input.Sort)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	snippets, resp, err := client.GL().ProjectSnippets.ListSnippets(
		string(input.ProjectID), opts, gl.WithContext(ctx),
	)
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("project_snippet_list", err, http.StatusNotFound,
			"verify project_id with project.get; the project must have snippets enabled")
	}
	out := snippetListOutput(snippets, resp)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ProjectGetInput identifies a snippet within its owning project.
type ProjectGetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	SnippetID int64                `json:"snippet_id" jsonschema:"Snippet ID,required"`
}

// ProjectGet retrieves a single project snippet.
func ProjectGet(ctx context.Context, client *gitlabclient.Client, input ProjectGetInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.SnippetID == 0 {
		return Output{}, toolutil.ErrFieldRequired("snippet_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	snippet, _, err := client.GL().ProjectSnippets.GetSnippet(
		string(input.ProjectID), input.SnippetID, gl.WithContext(ctx),
	)
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("project_snippet_get", err, http.StatusNotFound,
			"verify snippet_id with snippet.project_list; project_id must match the project that owns the snippet")
	}
	out := convertSnippet(snippet)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ProjectContentInput identifies the raw content for a project snippet.
type ProjectContentInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	SnippetID int64                `json:"snippet_id" jsonschema:"Snippet ID,required"`
}

// ProjectContent retrieves the raw content of a project snippet.
func ProjectContent(ctx context.Context, client *gitlabclient.Client, input ProjectContentInput) (ContentOutput, error) {
	if input.ProjectID == "" {
		return ContentOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.SnippetID == 0 {
		return ContentOutput{}, toolutil.ErrFieldRequired("snippet_id")
	}
	data, _, err := client.GL().ProjectSnippets.SnippetContent(
		string(input.ProjectID), input.SnippetID, gl.WithContext(ctx),
	)
	if err != nil {
		return ContentOutput{}, toolutil.WrapErrWithStatusHint("project_snippet_content", err, http.StatusNotFound,
			"verify snippet_id with snippet.project_list")
	}
	return ContentOutput{SnippetID: input.SnippetID, Content: string(data)}, nil
}

// projectFileRawPathFormat is the route that reads one file of a project
// snippet's repository at a ref, with the project, the ref and the file path
// each escaped into its one segment. client-go models the personal
// snippet's twin of this route and not this one, so the request is built
// here.
const projectFileRawPathFormat = "projects/%s/snippets/%d/files/%s/%s/raw"

// ProjectFileContentInput identifies one file of a project snippet's
// repository at a Git ref.
type ProjectFileContentInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	SnippetID int64                `json:"snippet_id" jsonschema:"Snippet ID,required"`
	Ref       string               `json:"ref" jsonschema:"Git ref of the snippet's repository (branch, tag, or commit SHA), such as main,required"`
	FilePath  string               `json:"file_path" jsonschema:"Path of the file inside the snippet, as snippet.project_get lists it under files,required"`
}

// ProjectFileContentOutput is the raw content of one file of a project
// snippet at a ref.
type ProjectFileContentOutput struct {
	toolutil.HintableOutput
	SnippetID int64  `json:"snippet_id"`
	Ref       string `json:"ref"`
	FilePath  string `json:"file_path"`
	Content   string `json:"content"`
}

// ProjectFileContent reads one file of a project snippet's repository at a
// ref, through GET /projects/:id/snippets/:snippet_id/files/:ref/:file_path/raw.
func ProjectFileContent(ctx context.Context, client *gitlabclient.Client, input ProjectFileContentInput) (ProjectFileContentOutput, error) {
	const op = "project_snippet_file_content"
	if input.ProjectID == "" {
		return ProjectFileContentOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.SnippetID == 0 {
		return ProjectFileContentOutput{}, toolutil.ErrFieldRequired("snippet_id")
	}
	if input.Ref == "" {
		return ProjectFileContentOutput{}, toolutil.ErrFieldRequired("ref")
	}
	if input.FilePath == "" {
		return ProjectFileContentOutput{}, toolutil.ErrFieldRequired("file_path")
	}
	path := fmt.Sprintf(projectFileRawPathFormat, gl.PathEscape(string(input.ProjectID)), input.SnippetID,
		gl.PathEscape(input.Ref), gl.PathEscape(input.FilePath))
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ProjectFileContentOutput{}, toolutil.WrapErr(op, err)
	}
	var content bytes.Buffer
	if _, err = client.GL().Do(req, &content); err != nil {
		return ProjectFileContentOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify snippet_id with snippet.project_list and file_path with snippet.project_get; the ref must exist in the snippet's repository, whose default branch is usually main")
	}
	return ProjectFileContentOutput{
		SnippetID: input.SnippetID,
		Ref:       input.Ref,
		FilePath:  input.FilePath,
		Content:   content.String(),
	}, nil
}

// ProjectCreateInput describes a project snippet and its initial file content.
type ProjectCreateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	Title       string               `json:"title" jsonschema:"Snippet title,required"`
	Description string               `json:"description,omitempty" jsonschema:"Snippet description"`
	Visibility  string               `json:"visibility,omitempty" jsonschema:"Visibility: private, internal, or public. Defaults to private when omitted"`
	Files       []CreateFileInput    `json:"files,omitempty" jsonschema:"Files to include in the snippet"`
	FileName    string               `json:"file_name,omitempty" jsonschema:"File name (single-file, deprecated in favor of files)"`
	ContentBody string               `json:"content,omitempty" jsonschema:"Content (single-file, deprecated in favor of files)"`
}

// ProjectCreate creates a new project snippet.
func ProjectCreate(ctx context.Context, client *gitlabclient.Client, input ProjectCreateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.Title == "" {
		return Output{}, toolutil.ErrFieldRequired("title")
	}
	if err := validateCreateSnippetContent(input.FileName, input.ContentBody, input.Files); err != nil {
		return Output{}, err
	}
	opts := &gl.CreateProjectSnippetOptions{
		Title: new(input.Title),
	}
	if input.Description != "" {
		opts.Description = new(input.Description)
	}
	opts.Visibility = snippetVisibility(input.Visibility)
	if files := createSnippetFiles(input.Files); files != nil {
		opts.Files = files
	} else {
		// No files array means the deprecated single-file pair, which
		// validateCreateSnippetContent has already refused as incomplete. It
		// is sent under the names GitLab declares for it, as the personal
		// snippet create sends it.
		opts.FileName = new(input.FileName)   //nolint:staticcheck // SA1019: the input offers GitLab's deprecated single-file pair, which lib/api/helpers/snippets_helpers.rb still declares
		opts.Content = new(input.ContentBody) //nolint:staticcheck // SA1019: the input offers GitLab's deprecated single-file pair, which lib/api/helpers/snippets_helpers.rb still declares
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	snippet, _, err := client.GL().ProjectSnippets.CreateSnippet(
		string(input.ProjectID), opts, gl.WithContext(ctx),
	)
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("project_snippet_create", err, http.StatusBadRequest,
			"title, file_name, and content are required; visibility must be 'private', 'internal', or 'public'; creating project snippets requires Developer role or higher")
	}
	out := convertSnippet(snippet)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ProjectUpdateInput identifies a project snippet and the metadata or file operations to apply.
type ProjectUpdateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	SnippetID   int64                `json:"snippet_id" jsonschema:"Snippet ID,required"`
	Title       string               `json:"title,omitempty" jsonschema:"New title"`
	Description *string              `json:"description,omitempty" jsonschema:"New description. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Visibility  string               `json:"visibility,omitempty" jsonschema:"New visibility: private, internal, or public"`
	Files       []UpdateFileInput    `json:"files,omitempty" jsonschema:"File operations to apply"`
	FileName    string               `json:"file_name,omitempty" jsonschema:"New file name (single-file, deprecated in favor of files)"`
	ContentBody string               `json:"content,omitempty" jsonschema:"New content (single-file, deprecated in favor of files)"`
}

// ProjectUpdate updates an existing project snippet.
func ProjectUpdate(ctx context.Context, client *gitlabclient.Client, input ProjectUpdateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.SnippetID == 0 {
		return Output{}, toolutil.ErrFieldRequired("snippet_id")
	}
	opts := buildProjectUpdateOptions(input)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	snippet, _, err := client.GL().ProjectSnippets.UpdateSnippet(
		string(input.ProjectID), input.SnippetID, opts, gl.WithContext(ctx),
	)
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("project_snippet_update", err, http.StatusForbidden,
			"updating a project snippet requires being the author or Maintainer role; verify snippet_id with snippet.project_list")
	}
	out := convertSnippet(snippet)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ProjectDeleteInput identifies the project snippet to delete.
type ProjectDeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	SnippetID int64                `json:"snippet_id" jsonschema:"Snippet ID,required"`
}

// ProjectDelete deletes a project snippet.
func ProjectDelete(ctx context.Context, client *gitlabclient.Client, input ProjectDeleteInput) error {
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if input.SnippetID == 0 {
		return toolutil.ErrFieldRequired("snippet_id")
	}
	_, err := client.GL().ProjectSnippets.DeleteSnippet(
		string(input.ProjectID), input.SnippetID, gl.WithContext(ctx),
	)
	if err != nil {
		return toolutil.WrapErrWithStatusHint("project_snippet_delete", err, http.StatusForbidden,
			"deleting a project snippet requires being the author or Maintainer role")
	}
	return nil
}

// buildProjectUpdateOptions constructs the request parameters from the input.
func buildProjectUpdateOptions(input ProjectUpdateInput) *gl.UpdateProjectSnippetOptions {
	opts := &gl.UpdateProjectSnippetOptions{}
	if input.Title != "" {
		opts.Title = new(input.Title)
	}
	// Presence decides, never emptiness: an empty description is the caller
	// removing it (issue 1306).
	opts.Description = input.Description
	if input.Visibility != "" {
		v := gl.VisibilityValue(input.Visibility)
		opts.Visibility = &v
	}
	if len(input.Files) > 0 {
		files := updateSnippetFileOptions(input.Files)
		opts.Files = &files
		return opts
	}
	// The deprecated single-file pair goes under the names GitLab declares
	// for it. Snippets::UpdateService#build_actions_from_params
	// (app/services/snippets/update_service.rb:141-146) builds the one file
	// change from them itself, with the file's current path as the previous
	// one, so either half may come alone. The files[] update operation this
	// replaced could not carry them: SnippetInputAction refuses an update
	// with no content or no file_path, and an update whose file_path is a new
	// name changes a file the repository does not hold.
	if input.FileName != "" {
		opts.FileName = new(input.FileName) //nolint:staticcheck // SA1019: the input offers GitLab's deprecated single-file pair, which lib/api/project_snippets.rb still declares
	}
	if input.ContentBody != "" {
		opts.Content = new(input.ContentBody) //nolint:staticcheck // SA1019: the input offers GitLab's deprecated single-file pair, which lib/api/project_snippets.rb still declares
	}
	return opts
}

func updateSnippetFileOptions(inputFiles []UpdateFileInput) []*gl.UpdateSnippetFileOptions {
	files := make([]*gl.UpdateSnippetFileOptions, len(inputFiles))
	for i, f := range inputFiles {
		files[i] = &gl.UpdateSnippetFileOptions{
			Action:   new(f.Action),
			FilePath: new(f.FilePath),
		}
		if f.Content != "" {
			files[i].Content = new(f.Content)
		}
		if f.PreviousPath != "" {
			files[i].PreviousPath = new(f.PreviousPath)
		}
	}
	return files
}
