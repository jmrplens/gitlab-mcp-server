// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemnotes

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemrest"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The object a note read names when GitLab answers 404, and the parameter
// that names the note.
const (
	resourceNote = "Work Item Note"
	paramNoteID  = "note_id"
)

// The spec names these actions register under in the issue catalog group.
const (
	specNoteList            = "work_item_note_list"
	specNoteGet             = "work_item_note_get"
	specNoteCreate          = "work_item_note_create"
	specNoteUpdate          = "work_item_note_update"
	specNoteDelete          = "work_item_note_delete"
	specNamespaceNoteList   = "namespace_work_item_note_list"
	specNamespaceNoteGet    = "namespace_work_item_note_get"
	specNamespaceNoteCreate = "namespace_work_item_note_create"
	specNamespaceNoteUpdate = "namespace_work_item_note_update"
	specNamespaceNoteDelete = "namespace_work_item_note_delete"
)

// The canonical IDs of the actions above, each its spec name in the issue
// catalog group, and the actions they cross-link.
const (
	actionNoteList            = "issue.work_item_note_list"
	actionNoteGet             = "issue.work_item_note_get"
	actionNoteCreate          = "issue.work_item_note_create"
	actionNoteUpdate          = "issue.work_item_note_update"
	actionNoteDelete          = "issue.work_item_note_delete"
	actionNamespaceNoteList   = "issue.namespace_work_item_note_list"
	actionNamespaceNoteGet    = "issue.namespace_work_item_note_get"
	actionNamespaceNoteCreate = "issue.namespace_work_item_note_create"
	actionNamespaceNoteUpdate = "issue.namespace_work_item_note_update"
	actionNamespaceNoteDelete = "issue.namespace_work_item_note_delete"
	actionWorkItemGet         = "issue.work_item_get"
	actionIssueNoteList       = "issue.note_list"
	actionWorkItemDiscussions = "issue.work_item_discussion_list"
)

// The individual tools, named domain first as every new action is.
const (
	toolNoteList            = "gitlab_issue_work_item_note_list"
	toolNoteGet             = "gitlab_issue_work_item_note_get"
	toolNoteCreate          = "gitlab_issue_work_item_note_create"
	toolNoteUpdate          = "gitlab_issue_work_item_note_update"
	toolNoteDelete          = "gitlab_issue_work_item_note_delete"
	toolNamespaceNoteList   = "gitlab_issue_namespace_work_item_note_list"
	toolNamespaceNoteGet    = "gitlab_issue_namespace_work_item_note_get"
	toolNamespaceNoteCreate = "gitlab_issue_namespace_work_item_note_create"
	toolNamespaceNoteUpdate = "gitlab_issue_namespace_work_item_note_update"
	toolNamespaceNoteDelete = "gitlab_issue_namespace_work_item_note_delete"
)

// The sentences every usage line shares: the flag the API is behind, and
// what tells the namespace actions from the project ones.
const (
	flagGuidance      = "GitLab serves this API only while the work_item_rest_api feature flag is on for the caller (off by default) and answers 404 otherwise."
	namespaceGuidance = "namespace_id takes a namespace ID or the full path of a group, a project or a user namespace, so a project's work item is reachable here by the project's path."
	listGuidance      = "activity_filter takes all_notes, only_comments or only_activity, order_by created_at or updated_at, and sort asc or desc. GitLab pages it by cursor: pass the next_page_token of the previous page as page_token."
)

// ActionSpecs returns the canonical specs of the ten work item note actions,
// which buildIssueActionSpecs merges into the gitlab_issue group.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		toolutil.NewReadActionSpec(specNoteList, toolutil.RouteAction(client, ListProject), noteOptions(toolNoteList)),
		toolutil.NewReadActionSpec(specNoteGet, workitemrest.WrapNotFound(toolutil.RouteAction(client, GetProject), resourceNote,
			workitemrest.ParamProjectID, workitemrest.ParamWorkItemIID, paramNoteID), noteOptions(toolNoteGet)),
		toolutil.NewCreateActionSpec(specNoteCreate, toolutil.RouteAction(client, CreateProject), noteOptions(toolNoteCreate)),
		toolutil.NewUpdateActionSpec(specNoteUpdate, toolutil.RouteAction(client, UpdateProject), noteOptions(toolNoteUpdate)),
		toolutil.NewDeleteActionSpec(specNoteDelete, toolutil.DestructiveVoidAction(client, DeleteProject), noteOptions(toolNoteDelete)),
		toolutil.NewReadActionSpec(specNamespaceNoteList, toolutil.RouteAction(client, ListNamespace), noteOptions(toolNamespaceNoteList)),
		toolutil.NewReadActionSpec(specNamespaceNoteGet, workitemrest.WrapNotFound(toolutil.RouteAction(client, GetNamespace), resourceNote,
			workitemrest.ParamNamespaceID, workitemrest.ParamWorkItemIID, paramNoteID), noteOptions(toolNamespaceNoteGet)),
		toolutil.NewCreateActionSpec(specNamespaceNoteCreate, toolutil.RouteAction(client, CreateNamespace), noteOptions(toolNamespaceNoteCreate)),
		toolutil.NewUpdateActionSpec(specNamespaceNoteUpdate, toolutil.RouteAction(client, UpdateNamespace), noteOptions(toolNamespaceNoteUpdate)),
		toolutil.NewDeleteActionSpec(specNamespaceNoteDelete, toolutil.DestructiveVoidAction(client, DeleteNamespace), noteOptions(toolNamespaceNoteDelete)),
	}
}

// noteOptions builds the options of one action from its entry in noteMeta.
func noteOptions(individualTool string) toolutil.ActionSpecOptions {
	meta := noteMeta[individualTool]
	options := toolutil.ActionSpecOptions{
		Aliases:        append([]string{individualTool}, meta.aliases...),
		Usage:          meta.usage,
		Tags:           []string{"issue", "work_item", "note"},
		OpenWorld:      true,
		OwnerPackage:   "workitemnotes",
		RelatedActions: meta.related,
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool), Description: meta.description},
	}
	if meta.list {
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("activity_filter", "all_notes", "only_comments", "only_activity"),
			toolutil.SchemaEnumOverride("order_by", "created_at", "updated_at"),
			toolutil.SchemaEnumOverride("sort", "asc", "desc"),
		}
	}
	if meta.dateTime {
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaFormatOverride("created_at", "date-time")}
	}
	return options
}

// noteMetaEntry is the discovery metadata of one action.
type noteMetaEntry struct {
	usage, description string
	aliases, related   []string
	list, dateTime     bool
}

// noteMeta maps each individual tool to its discovery metadata.
var noteMeta = map[string]noteMetaEntry{
	toolNoteList: {
		usage:       "List the notes (comments and system notes) of one work item of a project, of any type, through the work item REST API, a page at a time. " + listGuidance + " " + flagGuidance + " issue.note_list lists an issue's notes through the issues API.",
		aliases:     []string{"list work item notes", "work item comments in project", "show notes on work item"},
		related:     []string{actionNoteGet, actionNoteCreate, actionWorkItemGet, actionIssueNoteList},
		description: "List the notes of a project's work item through the work item REST API. Returns: notes with ID, author, body, system and internal flags and timestamps, and the next_page_token. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_note_get, gitlab_issue_work_item_note_create.",
		list:        true,
	},
	toolNoteGet: {
		usage:       "Read one note of a project's work item by project_id, work_item_iid and note_id, through the work item REST API. " + flagGuidance,
		aliases:     []string{"get work item note", "show one work item comment"},
		related:     []string{actionNoteList, actionNoteUpdate, actionNoteDelete},
		description: "Get one note of a project's work item. Returns: the note with author, body, flags and timestamps. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_note_list, gitlab_issue_work_item_note_update.",
	},
	toolNoteCreate: {
		usage:       "Comment on a project's work item of any type through the work item REST API. internal=true writes a note only members who can read internal notes see, and created_at backdates it for an administrator or an owner. A quick action in the body asks for confirmation. " + flagGuidance,
		aliases:     []string{"comment on work item", "add work item note", "post note on work item"},
		related:     []string{actionNoteList, actionNoteUpdate, actionWorkItemDiscussions},
		description: "Add a note to a project's work item. Returns: the created note with ID, author, body and flags. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_note_list, gitlab_issue_work_item_discussion_create.",
		dateTime:    true,
	},
	toolNoteUpdate: {
		usage:       "Replace the body of a note of a project's work item through the work item REST API (GitLab 19.6 and later). Only its author can edit it, and a system note cannot be edited. " + flagGuidance,
		aliases:     []string{"edit work item comment", "update work item note"},
		related:     []string{actionNoteGet, actionNoteDelete},
		description: "Update the body of a note of a project's work item. Returns: the updated note. A new body of quick actions alone makes GitLab run them and delete the note, and the answer is then the commands with deleted_note_id. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_note_get, gitlab_issue_work_item_note_delete.",
	},
	toolNoteDelete: {
		usage:       "Permanently delete a note of a project's work item through the work item REST API (GitLab 19.6 and later). Destructive and irreversible: only its author or a Maintainer may, and a system note cannot be deleted. " + flagGuidance,
		aliases:     []string{"delete work item comment", "remove work item note"},
		related:     []string{actionNoteList, actionNoteGet},
		description: "Delete a note of a project's work item. Requires confirmation. Returns: a deletion confirmation. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_note_list, gitlab_issue_work_item_note_get.",
	},
	toolNamespaceNoteList: {
		usage:       "List the notes of a work item of a namespace named by namespace_id, a page at a time, through the work item REST API. " + namespaceGuidance + " " + listGuidance + " " + flagGuidance,
		aliases:     []string{"list namespace work item notes", "notes of work item by namespace path"},
		related:     []string{actionNamespaceNoteGet, actionNamespaceNoteCreate, actionNoteList},
		description: "List the notes of a namespace's work item through the work item REST API. Returns: notes with ID, author, body, system and internal flags and timestamps, and the next_page_token. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_note_get, gitlab_issue_work_item_note_list.",
		list:        true,
	},
	toolNamespaceNoteGet: {
		usage:       "Read one note of a namespace's work item by namespace_id, work_item_iid and note_id. " + namespaceGuidance + " " + flagGuidance,
		aliases:     []string{"get namespace work item note", "show note of work item by namespace path"},
		related:     []string{actionNamespaceNoteList, actionNamespaceNoteUpdate, actionNamespaceNoteDelete},
		description: "Get one note of a namespace's work item. Returns: the note with author, body, flags and timestamps. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_note_list, gitlab_issue_namespace_work_item_note_update.",
	},
	toolNamespaceNoteCreate: {
		usage:       "Comment on a work item of a namespace named by namespace_id. internal=true writes an internal note, and created_at backdates it for an administrator or an owner. A quick action in the body asks for confirmation. " + namespaceGuidance + " " + flagGuidance,
		aliases:     []string{"comment on namespace work item", "add note to work item by namespace path"},
		related:     []string{actionNamespaceNoteList, actionNamespaceNoteUpdate, actionNoteCreate},
		description: "Add a note to a namespace's work item. Returns: the created note with ID, author, body and flags. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_note_list, gitlab_issue_work_item_note_create.",
		dateTime:    true,
	},
	toolNamespaceNoteUpdate: {
		usage:       "Replace the body of a note of a namespace's work item (GitLab 19.6 and later). Only its author can edit it, and a system note cannot be edited. " + namespaceGuidance + " " + flagGuidance,
		aliases:     []string{"edit namespace work item comment", "update note of work item by namespace path"},
		related:     []string{actionNamespaceNoteGet, actionNamespaceNoteDelete},
		description: "Update the body of a note of a namespace's work item. Returns: the updated note. A new body of quick actions alone makes GitLab run them and delete the note, and the answer is then the commands with deleted_note_id. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_note_get, gitlab_issue_namespace_work_item_note_delete.",
	},
	toolNamespaceNoteDelete: {
		usage:       "Permanently delete a note of a namespace's work item (GitLab 19.6 and later). Destructive and irreversible: only its author or a Maintainer may, and a system note cannot be deleted. " + namespaceGuidance + " " + flagGuidance,
		aliases:     []string{"delete namespace work item comment", "remove note of work item by namespace path"},
		related:     []string{actionNamespaceNoteList, actionNamespaceNoteGet},
		description: "Delete a note of a namespace's work item. Requires confirmation. Returns: a deletion confirmation. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_note_list, gitlab_issue_namespace_work_item_note_get.",
	},
}
