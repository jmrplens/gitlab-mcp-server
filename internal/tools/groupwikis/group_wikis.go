// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupwikis

import (
	"context"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Output represents a single GitLab group wiki page returned by Get, Create, or Edit.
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

// needHint says what a group wiki needs, for every refusal that may mean the
// group has none.
const needHint = "group wikis need " + toolutil.RegistrationFeaturesNeed

// The hints a missing permission carries. GitLab answers 403 both to a caller
// without the role and to every caller of a group that has no wiki at all, an
// administrator included, so each names the two causes.
const (
	readDeniedHint  = "reading a group wiki requires access to the group, with its wiki enabled; " + needHint
	writeDeniedHint = "writing a group wiki requires the Planner role, or the Developer role or higher, with the wiki enabled; " + needHint
)

// refusal wraps a refused group wiki call with the hint its status can be right
// about: denied for a missing permission, hint for status, and none for any
// other.
func refusal(op string, err error, denied string, status int, hint string) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, denied)
	}
	return toolutil.WrapErrWithStatusHint(op, err, status, hint)
}

// ListOutput is the result of the List action containing all wiki pages for a group.
type ListOutput struct {
	toolutil.HintableOutput
	WikiPages []Output `json:"wiki_pages"`
}

// toOutput converts a GitLab API [gl.GroupWiki] to MCP output format, filling
// from the decoded page and from what the capture read beside it.
func toOutput(w *gl.GroupWiki, extra toolutil.WikiExtra) Output {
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

// ListInput defines parameters for the List action which retrieves all group wiki pages.
type ListInput struct {
	GroupID     toolutil.StringOrInt `json:"group_id"              jsonschema:"Group ID or URL-encoded path,required"`
	WithContent bool                 `json:"with_content,omitempty" jsonschema:"Include page content in the response"`
}

// GetInput defines parameters for the Get action which retrieves a single group wiki page by slug.
type GetInput struct {
	GroupID    toolutil.StringOrInt `json:"group_id"             jsonschema:"Group ID or URL-encoded path,required"`
	Slug       string               `json:"slug"                  jsonschema:"Slug of the wiki page as group.wiki_list returns it, a subpage with its slash (e.g. 'dir/page'),required"`
	RenderHTML bool                 `json:"render_html,omitempty" jsonschema:"Return HTML-rendered content"`
	Version    string               `json:"version,omitempty"     jsonschema:"Wiki page version SHA"`
}

// CreateInput defines parameters for the Create action which creates a new group wiki page.
type CreateInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Title   string               `json:"title"            jsonschema:"Title of the wiki page,required"`
	Content string               `json:"content"          jsonschema:"Content of the wiki page,required"`
	Format  string               `json:"format,omitempty" jsonschema:"Content format: markdown (default), rdoc, asciidoc, or org"`

	FrontMatter map[string]any `json:"front_matter,omitempty" jsonschema:"YAML front matter to write at the top of the page, as an object, such as {'title':'Release notes','tags':['ops']}. GitLab shows its title as the page's title in place of the one the slug gives" secret:"names"`
}

// EditInput defines parameters for the Edit action which updates an existing group wiki page.
type EditInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Slug    string               `json:"slug"              jsonschema:"Slug of the wiki page to edit as group.wiki_list returns it (e.g. 'dir/page'),required"`
	Title   string               `json:"title,omitempty"   jsonschema:"New title"`
	Content *string              `json:"content,omitempty" jsonschema:"New content. Pass an empty string to empty the page. Sent with front_matter, an empty string keeps the body the page has. Omit the field to leave it untouched"`
	Format  string               `json:"format,omitempty"  jsonschema:"Content format: markdown, rdoc, asciidoc, or org. GitLab takes markdown when it is left out, so an update of an rdoc, asciidoc or org page that does not send its format converts the page to Markdown"`

	FrontMatter map[string]any `json:"front_matter,omitempty" jsonschema:"YAML front matter to write at the top of the page, as an object, such as {'title':'Release notes','tags':['ops']}. It replaces the whole front matter the page has, so name every key to keep, and {} removes it. Send the page's own format with it when it is not markdown, or the page is converted. Omit the field and content to leave it untouched" secret:"names"`
}

// DeleteInput defines parameters for the Delete action which removes a group wiki page by slug.
type DeleteInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Slug    string               `json:"slug"     jsonschema:"Slug of the wiki page to delete as group.wiki_list returns it (e.g. 'dir/page'),required"`
}

// List retrieves all wiki pages for a GitLab group.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.GroupID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("group_id")
	}
	opts := &gl.ListGroupWikisOptions{}
	if input.WithContent {
		opts.WithContent = new(true)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	pages, _, err := client.GL().GroupWikis.ListGroupWikis(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, refusal("listGroupWikis", err, readDeniedHint, http.StatusNotFound,
			"verify group_id with group.get")
	}
	extras, err := toolutil.CapturedWikis(captured, len(pages))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("listGroupWikis", err)
	}
	out := make([]Output, len(pages))
	for i, w := range pages {
		out[i] = toOutput(w, extras[i])
	}
	return ListOutput{WikiPages: out}, nil
}

// Get retrieves a single wiki page from a GitLab group.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.GroupID == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	input.Slug = toolutil.PlainPath(input.Slug)
	if input.Slug == "" {
		return Output{}, toolutil.ErrFieldRequired("slug")
	}
	opts := &gl.GetGroupWikiPageOptions{}
	if input.RenderHTML {
		opts.RenderHTML = new(true)
	}
	if input.Version != "" {
		opts.Version = new(input.Version)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	w, _, err := client.GL().GroupWikis.GetGroupWikiPage(string(input.GroupID), input.Slug, opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, refusal("getGroupWikiPage", err, readDeniedHint, http.StatusNotFound,
			"verify slug with group.wiki_list; slugs are case-sensitive and use hyphens for spaces")
	}
	extra, err := toolutil.CapturedWiki(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("getGroupWikiPage", err)
	}
	return toOutput(w, extra), nil
}

// Create creates a new wiki page in a GitLab group.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.GroupID == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	if input.Title == "" {
		return Output{}, toolutil.ErrFieldRequired("title")
	}
	if input.Content == "" {
		return Output{}, toolutil.ErrFieldRequired("content")
	}
	opts := &gl.CreateGroupWikiPageOptions{
		Title:   new(input.Title),
		Content: new(input.Content),
	}
	if input.Format != "" {
		f := gl.WikiFormatValue(input.Format)
		opts.Format = &f
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	w, _, err := client.GL().GroupWikis.CreateGroupWikiPage(string(input.GroupID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"front_matter": input.FrontMatter}))
	if err != nil {
		return Output{}, refusal("createGroupWikiPage", err, writeDeniedHint, http.StatusBadRequest,
			"title and content are required; format must be 'markdown', 'rdoc', 'asciidoc', or 'org'")
	}
	extra, err := toolutil.CapturedWiki(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("createGroupWikiPage", err)
	}
	return toOutput(w, extra), nil
}

// Edit updates an existing wiki page in a GitLab group.
func Edit(ctx context.Context, client *gitlabclient.Client, input EditInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.GroupID == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	input.Slug = toolutil.PlainPath(input.Slug)
	if input.Slug == "" {
		return Output{}, toolutil.ErrFieldRequired("slug")
	}
	// An empty content is the caller emptying the page, which GitLab stores
	// (measured on 19.5.0-ee, issue 1306).
	opts := &gl.EditGroupWikiPageOptions{Content: input.Content}
	if input.Title != "" {
		opts.Title = new(input.Title)
	}
	if input.Format != "" {
		f := gl.WikiFormatValue(input.Format)
		opts.Format = &f
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	w, _, err := client.GL().GroupWikis.EditGroupWikiPage(string(input.GroupID), input.Slug, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"front_matter": input.FrontMatter}))
	if err != nil {
		return Output{}, refusal("editGroupWikiPage", err, writeDeniedHint, http.StatusNotFound,
			"verify slug with group.wiki_list; slugs are case-sensitive")
	}
	extra, err := toolutil.CapturedWiki(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("editGroupWikiPage", err)
	}
	return toOutput(w, extra), nil
}

// Delete removes a wiki page from a GitLab group.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.GroupID == "" {
		return toolutil.ErrFieldRequired("group_id")
	}
	input.Slug = toolutil.PlainPath(input.Slug)
	if input.Slug == "" {
		return toolutil.ErrFieldRequired("slug")
	}
	_, err := client.GL().GroupWikis.DeleteGroupWikiPage(string(input.GroupID), input.Slug, gl.WithContext(ctx))
	if err != nil {
		return refusal("deleteGroupWikiPage", err, writeDeniedHint, http.StatusNotFound,
			"verify slug with group.wiki_list; slugs are case-sensitive")
	}
	return nil
}
