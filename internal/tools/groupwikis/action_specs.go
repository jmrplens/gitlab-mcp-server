// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupwikis

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs. Group wiki actions are routes on the gitlab_group
// catalog group, so their IDs carry the group domain.
const (
	actionGroupWikiList   = "group.wiki_list"
	actionGroupWikiGet    = "group.wiki_get"
	actionGroupWikiCreate = "group.wiki_create"
	actionGroupWikiEdit   = "group.wiki_edit"
	actionGroupWikiDelete = "group.wiki_delete"

	actionGroupWikiNoteList   = "group.wiki_note_list"
	actionGroupWikiNoteGet    = "group.wiki_note_get"
	actionGroupWikiNoteCreate = "group.wiki_note_create"
	actionGroupWikiNoteUpdate = "group.wiki_note_update"
	actionGroupWikiNoteDelete = "group.wiki_note_delete"
)

// ActionSpecs returns canonical specs for group wiki actions. A group wiki is a
// feature of Premium that registration features open as well (group_wikis in
// PREMIUM_FEATURES_WITH_USAGE_PING in
// ee/app/models/gitlab_subscriptions/features.rb at v19.7.0-ee), which each of
// them says.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		groupWikiReadSpec("wiki_list", toolutil.RouteAction(client, List), "gitlab_group_wiki_list"),
		groupWikiReadSpec("wiki_get", toolutil.RouteAction(client, Get), "gitlab_group_wiki_get"),
		groupWikiCreateSpec("wiki_create", toolutil.RouteAction(client, Create), "gitlab_group_wiki_create"),
		groupWikiUpdateSpec("wiki_edit", toolutil.RouteAction(client, Edit), "gitlab_group_wiki_edit"),
		groupWikiDeleteSpec("wiki_delete", toolutil.DestructiveVoidAction(client, Delete), "gitlab_group_wiki_delete"),
		groupWikiReadSpec("wiki_note_list", toolutil.RouteAction(client, ListNotes), "gitlab_group_wiki_note_list"),
		groupWikiReadSpec("wiki_note_get", toolutil.RouteAction(client, GetNote).WrapNamedNotFound("Group Wiki Note", []string{pageNotFoundHint}, "group_id", "wiki_page_meta_id", "note_id"), "gitlab_group_wiki_note_get"),
		groupWikiCreateSpec("wiki_note_create", toolutil.RouteAction(client, CreateNote), "gitlab_group_wiki_note_create"),
		groupWikiUpdateSpec("wiki_note_update", toolutil.RouteAction(client, UpdateNote), "gitlab_group_wiki_note_update"),
		groupWikiDeleteSpec("wiki_note_delete", toolutil.DestructiveVoidAction(client, DeleteNote), "gitlab_group_wiki_note_delete"),
		groupWikiCreateSpec("wiki_upload_attachment", toolutil.RouteAction(client, UploadAttachment), "gitlab_group_wiki_upload_attachment"),
	}
}

func groupWikiReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupWikiOptions(individualTool)
	decorateGroupWikiMeta(&options, individualTool)
	return toolutil.NewReadActionSpec(name, route, options).AsRegistrationFeature("")
}

func groupWikiCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupWikiOptions(individualTool)
	decorateGroupWikiMeta(&options, individualTool)
	return toolutil.NewCreateActionSpec(name, route, options).AsRegistrationFeature("")
}

func groupWikiUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupWikiOptions(individualTool)
	decorateGroupWikiMeta(&options, individualTool)
	return toolutil.NewUpdateActionSpec(name, route, options).AsRegistrationFeature("")
}

func groupWikiDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupWikiOptions(individualTool)
	decorateGroupWikiMeta(&options, individualTool)
	return toolutil.NewDeleteActionSpec(name, route, options).AsRegistrationFeature("")
}

func groupWikiOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute groupwikis domain action.", Tags: []string{"group", "wiki"},
		RelatedActions: []string{"group.get"},
		OpenWorld:      true,
		OwnerPackage:   "groupwikis",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}

// decorateGroupWikiMeta fills non-generic Usage, natural-language Aliases,
// RelatedActions, and the "Returns: … See also: …" individual-tool description
// for each group wiki action, replacing the generic placeholder metadata produced
// by groupWikiOptions (1:1 audit R-META). Aliases are group-wiki-specific to avoid
// collision with the project wikis package. It is a no-op for tools with no
// metadata entry.
func decorateGroupWikiMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	meta, ok := groupWikiActionMeta[individualTool]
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
	switch individualTool {
	case "gitlab_group_wiki_create", "gitlab_group_wiki_edit":
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("format", "markdown", "rdoc", "asciidoc", "org"),
		}
	case "gitlab_group_wiki_note_list":
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("activity_filter", noteActivityFilters...),
			toolutil.SchemaEnumOverride("order_by", "created_at", "updated_at"),
			toolutil.SchemaEnumOverride("sort", "asc", "desc"),
		}
	}
}

// groupWikiActionMetaEntry is the discovery metadata for one group wiki action.
type groupWikiActionMetaEntry struct {
	usage       string
	aliases     []string
	related     []string
	description string
}

// groupWikiActionMeta maps each individual group wiki tool to its discovery
// metadata. Aliases are phrased for group wikis (a GitLab Premium feature)
// so they remain distinct from the project-level gitlab_wiki_* tools.
var groupWikiActionMeta = map[string]groupWikiActionMetaEntry{
	"gitlab_group_wiki_list": {
		usage:       "List the wiki pages of a group. Set with_content only when the page bodies are needed, since it returns the full content of every page.",
		aliases:     []string{"list group wiki pages", "show group wiki", "find group wiki pages"},
		related:     []string{actionGroupWikiGet, actionGroupWikiCreate, "group.get"},
		description: "List a group's wiki pages. Returns: each page's title, slug, and format (plus content when with_content is set), with hints to read or create pages. See also: gitlab_group_wiki_get, gitlab_group_wiki_create.",
	},
	"gitlab_group_wiki_get": {
		usage:       "Fetch one group wiki page by its slug. Use after group.wiki_list to read a page's content, optionally rendering HTML or retrieving a specific version SHA.",
		aliases:     []string{"get group wiki page", "read group wiki page", "show group wiki page content"},
		related:     []string{actionGroupWikiList, actionGroupWikiEdit, actionGroupWikiDelete},
		description: "Get a single group wiki page by slug. Returns: the page title, slug, format, content, and encoding. See also: gitlab_group_wiki_list, gitlab_group_wiki_edit, gitlab_group_wiki_delete.",
	},
	"gitlab_group_wiki_create": {
		usage:       "Create a new wiki page in a group. Provide a title and content. Set format to markdown, rdoc, asciidoc, or org when the default markdown is not wanted, and front_matter for a displayed title or other YAML front matter.",
		aliases:     []string{"create group wiki page", "add group wiki page", "new group wiki page"},
		related:     []string{actionGroupWikiList, actionGroupWikiGet, actionGroupWikiEdit},
		description: "Create a new group wiki page. Returns: the created page with title, slug, format, content, and encoding. See also: gitlab_group_wiki_get, gitlab_group_wiki_edit, gitlab_group_wiki_list.",
	},
	"gitlab_group_wiki_edit": {
		usage:       "Update an existing group wiki page identified by slug. Provide at least one of title, content, format, or front_matter to change. For an rdoc, asciidoc or org page, send the page's own format with any change, as group.wiki_get returns it: GitLab converts the page to Markdown when format is left out.",
		aliases:     []string{"edit group wiki page", "update group wiki page", "rename group wiki page"},
		related:     []string{actionGroupWikiGet, actionGroupWikiList, actionGroupWikiDelete},
		description: "Update an existing group wiki page by slug. Returns: the updated page with title, slug, format, content, and encoding. See also: gitlab_group_wiki_get, gitlab_group_wiki_delete, gitlab_group_wiki_list.",
	},
	"gitlab_group_wiki_delete": {
		usage:       "Permanently delete a group wiki page by slug. Destructive. Requires the Planner role, or the Developer role or higher, and confirmation of the group and slug.",
		aliases:     []string{"delete group wiki page", "remove group wiki page", "destroy group wiki page", "drop group wiki page"},
		related:     []string{actionGroupWikiGet, actionGroupWikiList, actionGroupWikiEdit},
		description: "Delete a group wiki page permanently. Returns: a success confirmation for the removed page. See also: gitlab_group_wiki_get, gitlab_group_wiki_list.",
	},
	"gitlab_group_wiki_note_list": {
		usage:       "List the comments (notes) on a group wiki page, system notes included. Pass the page's wiki_page_meta_id, which group.wiki_get answers, never its slug. Filter with activity_filter, order with order_by and sort, and page with page and per_page.",
		aliases:     []string{"list group wiki page comments", "show group wiki page notes", "read group wiki page discussion"},
		related:     []string{actionGroupWikiNoteGet, actionGroupWikiNoteCreate, actionGroupWikiGet},
		description: "List the notes (comments) on a group wiki page. Returns: notes with author, body, system flag, and pagination metadata. See also: gitlab_group_wiki_note_get, gitlab_group_wiki_note_create, gitlab_group_wiki_get.",
	},
	"gitlab_group_wiki_note_get": {
		usage:       "Get one comment on a group wiki page by params.note_id, with the page's wiki_page_meta_id.",
		aliases:     []string{"get group wiki page comment", "show group wiki page note", "fetch group wiki page note"},
		related:     []string{actionGroupWikiNoteList, actionGroupWikiNoteUpdate, actionGroupWikiNoteDelete},
		description: "Get a single note on a group wiki page by its ID. Returns: the note with author, body, and timestamps. See also: gitlab_group_wiki_note_list, gitlab_group_wiki_note_update, gitlab_group_wiki_note_delete.",
	},
	"gitlab_group_wiki_note_create": {
		usage:       "Add a comment (note) to a group wiki page. Pass the page's wiki_page_meta_id, which group.wiki_get and group.wiki_create answer, never its slug. Set internal to show the comment only to group members with at least the Planner role.",
		aliases:     []string{"comment on group wiki page", "add group wiki page comment", "post group wiki page note"},
		related:     []string{actionGroupWikiGet, actionGroupWikiNoteList, actionGroupWikiNoteGet},
		description: "Add a comment (note) to a group wiki page. Returns: the created note with id, author, body, and timestamps. See also: gitlab_group_wiki_note_list, gitlab_group_wiki_note_get, gitlab_group_wiki_get.",
	},
	"gitlab_group_wiki_note_update": {
		usage:       "Replace the body of a comment on a group wiki page. Only the note's author or a Maintainer or Owner can edit it, and system notes cannot be edited.",
		aliases:     []string{"edit group wiki page comment", "update group wiki page note", "amend group wiki page comment"},
		related:     []string{actionGroupWikiNoteGet, actionGroupWikiNoteList, actionGroupWikiNoteDelete},
		description: "Update a group wiki page note's body. Returns: the updated note with its new body and updated_at timestamp. See also: gitlab_group_wiki_note_get, gitlab_group_wiki_note_list, gitlab_group_wiki_note_delete.",
	},
	"gitlab_group_wiki_note_delete": {
		usage:       "Permanently delete a comment on a group wiki page. Destructive and irreversible. Only the note's author or a Maintainer or Owner can delete it, and system notes cannot be deleted. Requires explicit confirmation.",
		aliases:     []string{"delete group wiki page comment", "remove group wiki page note", "delete group wiki page note"},
		related:     []string{actionGroupWikiNoteGet, actionGroupWikiNoteList, actionGroupWikiGet},
		description: "Delete a group wiki page note permanently. Returns: a success confirmation. See also: gitlab_group_wiki_note_get, gitlab_group_wiki_note_list.",
	},
	"gitlab_group_wiki_upload_attachment": {
		usage:       "Upload a file to a group wiki's uploads folder so it can be referenced from group wiki pages. Provide either content_base64 or file_path, plus a filename and optional branch.",
		aliases:     []string{"upload group wiki attachment", "attach file to group wiki", "add group wiki attachment"},
		related:     []string{actionGroupWikiEdit, actionGroupWikiGet, actionGroupWikiList},
		description: "Upload an attachment to a group wiki repository. Returns: the attachment file name, file path, branch, URL, and ready-to-paste Markdown link. See also: gitlab_group_wiki_edit, gitlab_group_wiki_get.",
	},
}
