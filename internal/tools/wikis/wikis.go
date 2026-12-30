// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wikis

import (
	"context"
	"errors"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ListInput defines parameters for listing wiki pages in a GitLab project.
type ListInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	WithContent bool                 `json:"with_content,omitempty"  jsonschema:"Include page content in the response"`
}

// GetInput defines parameters for retrieving a single wiki page.
type GetInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"             jsonschema:"Project ID or URL-encoded path,required"`
	Slug       string               `json:"slug"                   jsonschema:"Slug of the wiki page as wiki.list returns it, a subpage with its slash (e.g. 'my-page' or 'dir/page'),required"`
	RenderHTML bool                 `json:"render_html,omitempty"  jsonschema:"Return HTML-rendered content instead of raw format"`
	Version    string               `json:"version,omitempty"      jsonschema:"Wiki page version SHA to retrieve a specific revision"`
}

// CreateInput defines parameters for creating a new wiki page.
type CreateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Title     string               `json:"title"             jsonschema:"Title of the wiki page,required"`
	Content   string               `json:"content"           jsonschema:"Content of the wiki page (Markdown, RDoc, AsciiDoc, or Org),required"`
	Format    string               `json:"format,omitempty"  jsonschema:"Content format: markdown (default), rdoc, asciidoc, or org"`

	FrontMatter map[string]any `json:"front_matter,omitempty" jsonschema:"YAML front matter to write at the top of the page, as an object, such as {'title':'Release notes','tags':['ops']}. GitLab shows its title as the page's title in place of the one the slug gives" secret:"names"`
}

// UpdateInput defines parameters for updating an existing wiki page.
type UpdateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Slug      string               `json:"slug"              jsonschema:"Slug of the wiki page to update as wiki.list returns it (e.g. 'dir/page'),required"`
	Title     string               `json:"title,omitempty"   jsonschema:"New title for the wiki page"`
	Content   *string              `json:"content,omitempty" jsonschema:"New content for the wiki page. Pass an empty string to empty the page. Sent with front_matter, an empty string keeps the body the page has. Omit the field to leave it untouched"`
	Format    string               `json:"format,omitempty"  jsonschema:"Content format: markdown, rdoc, asciidoc, or org. GitLab takes markdown when it is left out, so an update of an rdoc, asciidoc or org page that does not send its format converts the page to Markdown"`

	FrontMatter map[string]any `json:"front_matter,omitempty" jsonschema:"YAML front matter to write at the top of the page, as an object, such as {'title':'Release notes','tags':['ops']}. It replaces the whole front matter the page has, so name every key to keep, and {} removes it. Send the page's own format with it when it is not markdown, or the page is converted. Omit the field and content to leave it untouched" secret:"names"`
}

// DeleteInput defines parameters for deleting a wiki page.
type DeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Slug      string               `json:"slug"       jsonschema:"Slug of the wiki page to delete as wiki.list returns it (e.g. 'dir/page'),required"`
}

// Output represents a single wiki page.
type Output struct {
	toolutil.HintableOutput
	Title    string `json:"title"`
	Slug     string `json:"slug"`
	Format   string `json:"format"`
	Content  string `json:"content,omitempty"`
	Encoding string `json:"encoding,omitempty"`
	// WikiPageMetaID identifies the page's metadata record, and FrontMatter is
	// the YAML front matter parsed out of the page.
	WikiPageMetaID int64          `json:"wiki_page_meta_id,omitempty"`
	FrontMatter    map[string]any `json:"front_matter,omitempty"`
}

// ListOutput holds a list of wiki pages.
type ListOutput struct {
	toolutil.HintableOutput
	WikiPages []Output `json:"wiki_pages"`
}

// toOutput converts a GitLab API [gl.Wiki] to MCP output format, filling
// from the decoded page and from what the capture read beside it.
func toOutput(w *gl.Wiki, extra toolutil.WikiExtra) Output {
	return Output{
		Title:          w.Title,
		Slug:           w.Slug,
		Format:         string(w.Format),
		Content:        w.Content,
		Encoding:       w.Encoding,
		WikiPageMetaID: extra.WikiPageMetaID,
		FrontMatter:    extra.FrontMatter,
	}
}

// List retrieves all wiki pages for a GitLab project.
// Optionally includes page content when with_content is true.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, errors.New("wikiList: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}

	opts := &gl.ListWikisOptions{}
	if input.WithContent {
		opts.WithContent = new(true)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	wikiPages, _, err := client.GL().Wikis.ListWikis(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("wikiList", err, http.StatusNotFound,
			"verify project_id with project.get; the project's wiki feature may be disabled")
	}
	extras, err := toolutil.CapturedWikis(captured, len(wikiPages))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("wikiList", err)
	}

	out := make([]Output, len(wikiPages))
	for i, p := range wikiPages {
		out[i] = toOutput(p, extras[i])
	}
	return ListOutput{WikiPages: out}, nil
}

// Get retrieves a single wiki page by slug from a GitLab project.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("wikiGet: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	input.Slug = toolutil.PlainPath(input.Slug)
	if input.Slug == "" {
		return Output{}, errors.New("wikiGet: slug is required. Use wiki.list to find available pages first")
	}

	opts := &gl.GetWikiPageOptions{}
	if input.RenderHTML {
		opts.RenderHTML = new(true)
	}
	if input.Version != "" {
		opts.Version = new(input.Version)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	w, _, err := client.GL().Wikis.GetWikiPage(string(input.ProjectID), input.Slug, opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("wikiGet", err, http.StatusNotFound,
			"verify slug with wiki.list; slugs are case-sensitive and use hyphens for spaces")
	}
	extra, err := toolutil.CapturedWiki(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("wikiGet", err)
	}
	return toOutput(w, extra), nil
}

// Create creates a new wiki page in the specified GitLab project.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("wikiCreate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.Title == "" {
		return Output{}, errors.New("wikiCreate: title is required")
	}
	if input.Content == "" {
		return Output{}, errors.New("wikiCreate: content is required")
	}

	opts := &gl.CreateWikiPageOptions{
		Title:   new(input.Title),
		Content: new(toolutil.NormalizeText(input.Content)),
	}
	if input.Format != "" {
		opts.Format = new(gl.WikiFormatValue(input.Format))
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	w, _, err := client.GL().Wikis.CreateWikiPage(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"front_matter": input.FrontMatter}))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint("wikiCreate", err, "a wiki page with this slug may already exist, or the content format is invalid")
		}
		return Output{}, toolutil.WrapErrWithMessage("wikiCreate", err)
	}
	extra, err := toolutil.CapturedWiki(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("wikiCreate", err)
	}
	return toOutput(w, extra), nil
}

// Update updates an existing wiki page identified by slug.
// At least one of title, content, or format must be provided.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("wikiUpdate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	input.Slug = toolutil.PlainPath(input.Slug)
	if input.Slug == "" {
		return Output{}, errors.New("wikiUpdate: slug is required. Use wiki.list to find available pages first")
	}

	opts := &gl.EditWikiPageOptions{}
	if input.Title != "" {
		opts.Title = new(input.Title)
	}
	// An empty content is the caller emptying the page, which GitLab stores
	// (measured on 19.5.0-ee, issue 1306).
	if input.Content != nil {
		opts.Content = new(toolutil.NormalizeText(*input.Content))
	}
	if input.Format != "" {
		opts.Format = new(gl.WikiFormatValue(input.Format))
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	w, _, err := client.GL().Wikis.EditWikiPage(string(input.ProjectID), input.Slug, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"front_matter": input.FrontMatter}))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("wikiUpdate", err, http.StatusNotFound,
			"verify slug with wiki.list; slugs are case-sensitive")
	}
	extra, err := toolutil.CapturedWiki(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("wikiUpdate", err)
	}
	return toOutput(w, extra), nil
}

// Delete deletes a wiki page identified by slug from a GitLab project.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("wikiDelete: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	input.Slug = toolutil.PlainPath(input.Slug)
	if input.Slug == "" {
		return errors.New("wikiDelete: slug is required. Use wiki.list to find available pages first")
	}

	_, err := client.GL().Wikis.DeleteWikiPage(string(input.ProjectID), input.Slug, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return toolutil.WrapErrWithHint("wikiDelete", err,
				"deleting wiki pages requires the Planner role, or the Developer role or higher")
		}
		return toolutil.WrapErrWithMessage("wikiDelete", err)
	}
	return nil
}

// Markdown formatting.

// Upload Attachment.

// UploadAttachmentInput defines parameters for uploading an attachment to a wiki.
type UploadAttachmentInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Filename      string               `json:"filename" jsonschema:"Name of the file to upload (e.g. diagram.png),required"`
	ContentBase64 string               `json:"content_base64,omitempty" jsonschema:"Base64-encoded file content. Provide either content_base64 or file_path"`
	FilePath      string               `json:"file_path,omitempty" jsonschema:"Absolute path to a local file. Provide either file_path or content_base64"`
	Branch        string               `json:"branch,omitempty" jsonschema:"Branch to upload the attachment to"`
}

// AttachmentOutput represents the result of a wiki attachment upload.
type AttachmentOutput struct {
	toolutil.HintableOutput
	FileName string `json:"file_name"`
	FilePath string `json:"file_path"`
	Branch   string `json:"branch"`
	URL      string `json:"url"`
	Markdown string `json:"markdown"`
}

// UploadAttachment uploads a file attachment to a project wiki.
func UploadAttachment(ctx context.Context, client *gitlabclient.Client, input UploadAttachmentInput) (AttachmentOutput, error) {
	if input.ProjectID == "" {
		return AttachmentOutput{}, errors.New("upload_wiki_attachment: project_id is required")
	}
	if input.Filename == "" {
		return AttachmentOutput{}, errors.New("upload_wiki_attachment: filename is required")
	}

	reader, err := toolutil.ReadFileOrBase64("upload_wiki_attachment", input.FilePath, input.ContentBase64)
	if err != nil {
		return AttachmentOutput{}, err
	}

	opts := &gl.UploadWikiAttachmentOptions{}
	if input.Branch != "" {
		opts.Branch = new(input.Branch)
	}

	attachment, _, err := client.GL().Wikis.UploadWikiAttachment(
		string(input.ProjectID), reader, input.Filename, opts, gl.WithContext(ctx),
	)
	if err != nil {
		return AttachmentOutput{}, toolutil.WrapErrWithStatusHint("upload_wiki_attachment", err, http.StatusBadRequest,
			"filename must be non-empty and content must be valid binary; uploading wiki attachments requires the Planner role, or the Developer role or higher")
	}

	return AttachmentOutput{
		FileName: attachment.FileName,
		FilePath: attachment.FilePath,
		Branch:   attachment.Branch,
		URL:      attachment.Link.URL,
		Markdown: attachment.Link.Markdown,
	}, nil
}
