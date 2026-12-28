// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wikis

import (
	"fmt"
	"maps"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	actionWikiList   = "wiki.list"
	actionWikiGet    = "wiki.get"
	actionWikiUpdate = "wiki.update"

	actionWikiNoteList   = "wiki.note_list"
	actionWikiNoteGet    = "wiki.note_get"
	actionWikiNoteCreate = "wiki.note_create"
	actionWikiNoteUpdate = "wiki.note_update"
	actionWikiNoteDelete = "wiki.note_delete"
)

// ActionSpecs returns canonical specs for project wiki actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_wiki_list — list wiki pages for a project with optional content.
		wikiReadSpec("list", toolutil.RouteAction(client, List), "gitlab_wiki_list"),
		// gitlab_wiki_get — fetch a single wiki page by slug (returns a structured not-found result on 404).
		wikiReadSpec("get", wikiGetRoute(client), "gitlab_wiki_get").
			WithEmbeddedResource("gitlab://project/{project_id}/wiki/{slug}"),
		// gitlab_wiki_create — create a new wiki page.
		wikiCreateSpec("create", toolutil.RouteAction(client, Create), "gitlab_wiki_create"),
		// gitlab_wiki_update — update an existing wiki page by slug.
		wikiUpdateSpec("update", toolutil.RouteAction(client, Update), "gitlab_wiki_update"),
		// gitlab_wiki_delete — delete a wiki page (destructive).
		wikiDeleteSpec("delete", toolutil.DestructiveVoidAction(client, Delete), "gitlab_wiki_delete"),
		// gitlab_wiki_upload_attachment — upload a file attachment to the project wiki.
		wikiCreateSpec("upload_attachment", toolutil.RouteAction(client, UploadAttachment), "gitlab_wiki_upload_attachment"),
		// gitlab_wiki_note_list: list the comments on a wiki page.
		wikiReadSpec("note_list", toolutil.RouteAction(client, ListNotes), "gitlab_wiki_note_list"),
		// gitlab_wiki_note_get: fetch one comment on a wiki page.
		wikiReadSpec("note_get", toolutil.RouteAction(client, GetNote), "gitlab_wiki_note_get"),
		// gitlab_wiki_note_create: comment on a wiki page.
		wikiCreateSpec("note_create", toolutil.RouteAction(client, CreateNote), "gitlab_wiki_note_create"),
		// gitlab_wiki_note_update: replace the body of a comment on a wiki page.
		wikiUpdateSpec("note_update", toolutil.RouteAction(client, UpdateNote), "gitlab_wiki_note_update"),
		// gitlab_wiki_note_delete: delete a comment on a wiki page (destructive).
		wikiDeleteSpec("note_delete", toolutil.DestructiveVoidAction(client, DeleteNote), "gitlab_wiki_note_delete"),
	}
}

// wikiGetRoute wraps the canonical Get route to return a structured not-found output
// when GitLab responds with HTTP 404, mirroring the branches package behavior.
func wikiGetRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	return toolutil.RouteAction(client, Get).WrapNotFound(func(params map[string]any) any {
		slug, _ := params["slug"].(string)
		return wikiNotFoundOutput{Identifier: fmt.Sprintf("slug %q in project %s", slug, toolutil.ParamText(params["project_id"]))}
	})
}

// wikiReadSpec builds the canonical read-only spec for a wiki tool.
func wikiReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := wikiOptions(individualTool)
	decorateWikiMeta(&options, individualTool)
	return toolutil.NewReadActionSpec(name, route, options)
}

// wikiCreateSpec builds the canonical create spec for a wiki tool.
func wikiCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := wikiOptions(individualTool)
	decorateWikiMeta(&options, individualTool)
	return toolutil.NewCreateActionSpec(name, route, options)
}

// wikiUpdateSpec builds the canonical update spec for a wiki tool.
func wikiUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := wikiOptions(individualTool)
	decorateWikiMeta(&options, individualTool)
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// wikiDeleteSpec builds the canonical destructive delete spec for a wiki tool.
func wikiDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := wikiOptions(individualTool)
	decorateWikiMeta(&options, individualTool)
	return toolutil.NewDeleteActionSpec(name, route, options)
}

func wikiOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute wikis domain action.", Tags: []string{"wiki"},
		RelatedActions: []string{actionWikiList, actionWikiGet, "project.get", "repository.file_get"},
		OpenWorld:      true,
		OwnerPackage:   "wikis",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}

// decorateWikiMeta fills non-generic Usage, natural-language Aliases,
// RelatedActions, and the "Returns: … See also: …" individual-tool description
// for each wiki action, replacing the generic placeholder metadata produced by
// wikiOptions (1:1 audit R-META). It is a no-op for tools with no metadata entry.
func decorateWikiMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	meta, ok := wikiActionMeta[individualTool]
	if !ok {
		return
	}
	if meta.usage != "" {
		options.Usage = meta.usage
	}
	if len(meta.aliases) > 0 {
		options.Aliases = append([]string(nil), meta.aliases...)
	}
	if len(meta.related) > 0 {
		options.RelatedActions = append([]string(nil), meta.related...)
	}
	if meta.description != "" {
		options.IndividualTool.Description = meta.description
	}
	// No other source sets the overrides, and appending none to nil is nil,
	// so the copy needs no guard: an entry without overrides leaves none.
	options.InputSchemaOverrides = append([]toolutil.InputSchemaOverride(nil), meta.overrides...)
	if meta.guidance != nil {
		options.ParameterGuidance = meta.guidance()
	}
}

// wikiActionMetaEntry is the discovery metadata for one wiki action.
// guidance builds the parameter guidance of an action whose input names an
// object by an ID a model has to read off another action first.
type wikiActionMetaEntry struct {
	usage       string
	aliases     []string
	related     []string
	description string
	overrides   []toolutil.InputSchemaOverride
	guidance    func() map[string]toolutil.ParameterGuidance
}

// wikiPageMetaIDGuidance is the guidance for wiki_page_meta_id, the
// identifier every route of a page's comments carries in its path.
func wikiPageMetaIDGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "wiki_page_meta_id",
		ValueSource:      "Numeric wiki_page_meta_id of the page, from a prior wiki.get, wiki.list or wiki.create result.",
		ExampleBinding:   "params.wiki_page_meta_id:12",
		CommonConfusions: []string{"wiki_page_meta_id is the page's metadata record ID, not its slug or title. GitLab answers a slug here with 404."},
	}
}

// wikiNoteIDGuidance is the guidance for note_id on the routes of one
// comment.
func wikiNoteIDGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "note_id",
		ValueSource:      "Numeric note ID from a prior wiki.note_list or wiki.note_create result.",
		ExampleBinding:   "params.note_id:100",
		CommonConfusions: []string{"note_id is the comment ID, not the wiki_page_meta_id. Obtain it from wiki.note_list."},
	}
}

// wikiNoteGuidance builds the guidance of a page comment action: the page's
// metadata ID always, the note ID when the action names one comment, and
// any further entries the action adds.
func wikiNoteGuidance(withNoteID bool, extra map[string]toolutil.ParameterGuidance) func() map[string]toolutil.ParameterGuidance {
	return func() map[string]toolutil.ParameterGuidance {
		guidance := map[string]toolutil.ParameterGuidance{"wiki_page_meta_id": wikiPageMetaIDGuidance()}
		if withNoteID {
			guidance["note_id"] = wikiNoteIDGuidance()
		}
		maps.Copy(guidance, extra)
		return guidance
	}
}

// wikiNoteBodyGuidance is the guidance for the body of a comment.
func wikiNoteBodyGuidance(confusion string) toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		ValueSource:      "The comment text. Markdown is supported.",
		ExampleBinding:   `params.body:"Looks good, thanks!"`,
		CommonConfusions: []string{confusion},
	}
}

// wikiNoteListOverrides constrains the list's three enumerated params to the
// values GitLab accepts.
func wikiNoteListOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaEnumOverride("activity_filter", noteActivityFilters...),
		toolutil.SchemaEnumOverride("order_by", "created_at", "updated_at"),
		toolutil.SchemaEnumOverride("sort", "asc", "desc"),
	}
}

// wikiFormatValues is every page format the Wikis API accepts, taken from the
// client-go constants so the list moves with the SDK. Create and update share
// it; an unknown format is otherwise forwarded and answered with a 400.
//
// GitLab API docs: https://docs.gitlab.com/api/wikis/#create-a-new-wiki-page
var wikiFormatValues = []string{
	string(gl.WikiFormatMarkdown),
	string(gl.WikiFormatRDoc),
	string(gl.WikiFormatASCIIDoc),
	string(gl.WikiFormatOrg),
}

// wikiFormatOverride constrains the format parameter to [wikiFormatValues].
func wikiFormatOverride() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("format", wikiFormatValues...)}
}

// wikiActionMeta maps each individual wiki tool to its discovery metadata.
var wikiActionMeta = map[string]wikiActionMetaEntry{
	"gitlab_wiki_list": {
		usage:       "List the wiki pages of a project. Set with_content only when the page bodies are needed, since it returns the full content of every page.",
		aliases:     []string{"list wiki pages", "show project wiki", "find wiki pages"},
		related:     []string{actionWikiGet, "wiki.create", "project.get"},
		description: "List a project's wiki pages. Returns: each page's title, slug, and format (plus content when with_content is set), with hints to read or create pages. See also: gitlab_wiki_get, gitlab_wiki_create.",
	},
	"gitlab_wiki_get": {
		usage:       "Fetch one wiki page by its slug. Use after wiki.list to read a page's content, optionally rendering HTML or retrieving a specific version SHA.",
		aliases:     []string{"get wiki page", "read wiki page", "show wiki page content"},
		related:     []string{actionWikiList, actionWikiUpdate, "wiki.delete"},
		description: "Get a single wiki page by slug. Returns: the page title, slug, format, content, and encoding. See also: gitlab_wiki_list, gitlab_wiki_update, gitlab_wiki_delete.",
	},
	"gitlab_wiki_create": {
		usage:       "Create a new wiki page in a project. Provide a title and content. Set format to markdown, rdoc, asciidoc, or org when the default markdown is not wanted, and front_matter for a displayed title or other YAML front matter.",
		aliases:     []string{"create wiki page", "add wiki page", "new wiki page"},
		related:     []string{actionWikiList, actionWikiGet, actionWikiUpdate},
		description: "Create a new wiki page. Returns: the created page with title, slug, format, content, and encoding. See also: gitlab_wiki_get, gitlab_wiki_update, gitlab_wiki_list.",
		overrides:   wikiFormatOverride(),
	},
	"gitlab_wiki_update": {
		usage:       "Update an existing wiki page identified by slug. Provide at least one of title, content, format, or front_matter to change. For an rdoc, asciidoc or org page, send the page's own format with any change, as wiki.get returns it: GitLab converts the page to Markdown when format is left out.",
		aliases:     []string{"update wiki page", "edit wiki page", "rename wiki page"},
		related:     []string{actionWikiGet, actionWikiList, "wiki.delete"},
		description: "Update an existing wiki page by slug. Returns: the updated page with title, slug, format, content, and encoding. See also: gitlab_wiki_get, gitlab_wiki_delete, gitlab_wiki_list.",
		overrides:   wikiFormatOverride(),
	},
	"gitlab_wiki_delete": {
		usage:       "Permanently delete a wiki page by slug. Destructive. Requires the Planner role, or the Developer role or higher, and confirmation of the project and slug.",
		aliases:     []string{"delete wiki page", "remove wiki page", "destroy wiki page", "drop wiki page"},
		related:     []string{actionWikiGet, actionWikiList, actionWikiUpdate},
		description: "Delete a wiki page permanently. Returns: a success confirmation for the removed page. See also: gitlab_wiki_get, gitlab_wiki_list.",
	},
	"gitlab_wiki_upload_attachment": {
		usage:       "Upload a file to the wiki's uploads folder so it can be referenced from wiki pages. Provide either content_base64 or file_path, plus a filename and optional branch.",
		aliases:     []string{"upload wiki attachment", "attach file to wiki", "add wiki attachment"},
		related:     []string{actionWikiGet, actionWikiList, actionWikiUpdate},
		description: "Upload an attachment to the project wiki repository. Returns: the attachment file name, file path, branch, URL, and ready-to-paste Markdown link. See also: gitlab_wiki_get, gitlab_wiki_update.",
	},
	"gitlab_wiki_note_list": {
		usage:       "List the comments (notes) on a project wiki page, system notes included. Pass the page's wiki_page_meta_id, which wiki.get answers, never its slug. Filter with activity_filter, order with order_by and sort, and page with page and per_page.",
		aliases:     []string{"list wiki page comments", "show wiki page notes", "read wiki page discussion"},
		related:     []string{actionWikiNoteGet, actionWikiNoteCreate, actionWikiGet},
		description: "List the notes (comments) on a project wiki page. Returns: notes with author, body, system flag, and pagination metadata. See also: gitlab_wiki_note_get, gitlab_wiki_note_create, gitlab_wiki_get.",
		overrides:   wikiNoteListOverrides(),
		guidance: wikiNoteGuidance(false, map[string]toolutil.ParameterGuidance{
			"activity_filter": {
				ValueSource:      "Which notes to list: all_notes, only_comments (what people wrote) or only_activity (system notes).",
				ExampleBinding:   `params.activity_filter:"only_comments"`,
				CommonConfusions: []string{"Leave it out to list every note."},
			},
		}),
	},
	"gitlab_wiki_note_get": {
		usage:       "Get one comment on a project wiki page by params.note_id, with the page's wiki_page_meta_id. Use when the task references a specific comment on a wiki page.",
		aliases:     []string{"get wiki page comment", "show wiki page note", "fetch wiki page note"},
		related:     []string{actionWikiNoteList, actionWikiNoteUpdate, actionWikiNoteDelete},
		description: "Get a single note on a project wiki page by its ID. Returns: the note with author, body, and timestamps. See also: gitlab_wiki_note_list, gitlab_wiki_note_update, gitlab_wiki_note_delete.",
		guidance:    wikiNoteGuidance(true, nil),
	},
	"gitlab_wiki_note_create": {
		usage:       "Add a comment (note) to a project wiki page. Pass the page's wiki_page_meta_id, which wiki.get and wiki.create answer, never its slug. Set internal to show the comment only to project members with at least the Planner role.",
		aliases:     []string{"comment on wiki page", "add wiki page comment", "post wiki page note"},
		related:     []string{actionWikiGet, actionWikiNoteList, actionWikiNoteGet},
		description: "Add a comment (note) to a project wiki page. Returns: the created note with id, author, body, and timestamps. See also: gitlab_wiki_note_list, gitlab_wiki_note_get, gitlab_wiki_get.",
		guidance: wikiNoteGuidance(false, map[string]toolutil.ParameterGuidance{
			"body": wikiNoteBodyGuidance("body is the comment, not the page content. Changing the page itself is wiki.update."),
			"created_at": {
				ValueSource:      "Optional RFC 3339 timestamp to backdate the note. Requires admin or owner permissions.",
				CommonConfusions: []string{"created_at is ignored unless you have administrator or project/group owner permissions."},
			},
		}),
	},
	"gitlab_wiki_note_update": {
		usage:       "Replace the body of a comment on a project wiki page. Only the note's author or a Maintainer or Owner can edit it, and system notes cannot be edited.",
		aliases:     []string{"edit wiki page comment", "update wiki page note", "amend wiki page comment"},
		related:     []string{actionWikiNoteGet, actionWikiNoteList, actionWikiNoteDelete},
		description: "Update a wiki page note's body. Returns: the updated note with its new body and updated_at timestamp. See also: gitlab_wiki_note_get, gitlab_wiki_note_list, gitlab_wiki_note_delete.",
		guidance: wikiNoteGuidance(true, map[string]toolutil.ParameterGuidance{
			"body": wikiNoteBodyGuidance("This replaces the whole note body. It does not append to it."),
		}),
	},
	"gitlab_wiki_note_delete": {
		usage:       "Permanently delete a comment on a project wiki page. Destructive and irreversible. Only the note's author or a Maintainer or Owner can delete it, and system notes cannot be deleted. Requires explicit confirmation.",
		aliases:     []string{"delete wiki page comment", "remove wiki page note", "delete wiki page note"},
		related:     []string{actionWikiNoteGet, actionWikiNoteList, actionWikiGet},
		description: "Delete a wiki page note permanently. Returns: a success confirmation. See also: gitlab_wiki_note_get, gitlab_wiki_note_list.",
		guidance:    wikiNoteGuidance(true, nil),
	},
}
