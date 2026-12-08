// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemdiscussions

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemrest"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The objects a thread read names when GitLab answers 404, and the
// parameters that name the thread and its note.
const (
	resourceThread     = "Work Item Discussion"
	resourceThreadNote = "Work Item Discussion Note"
	paramThreadID      = "discussion_id"
	paramThreadNoteID  = "note_id"
)

// The spec names these actions register under in the issue catalog group.
const (
	specDiscussionList                = "work_item_discussion_list"
	specDiscussionGet                 = "work_item_discussion_get"
	specDiscussionCreate              = "work_item_discussion_create"
	specDiscussionResolve             = "work_item_discussion_resolve"
	specDiscussionNoteList            = "work_item_discussion_note_list"
	specDiscussionNoteGet             = "work_item_discussion_note_get"
	specDiscussionNoteCreate          = "work_item_discussion_note_create"
	specDiscussionNoteUpdate          = "work_item_discussion_note_update"
	specDiscussionNoteDelete          = "work_item_discussion_note_delete"
	specNamespaceDiscussionList       = "namespace_work_item_discussion_list"
	specNamespaceDiscussionGet        = "namespace_work_item_discussion_get"
	specNamespaceDiscussionCreate     = "namespace_work_item_discussion_create"
	specNamespaceDiscussionResolve    = "namespace_work_item_discussion_resolve"
	specNamespaceDiscussionNoteList   = "namespace_work_item_discussion_note_list"
	specNamespaceDiscussionNoteGet    = "namespace_work_item_discussion_note_get"
	specNamespaceDiscussionNoteCreate = "namespace_work_item_discussion_note_create"
	specNamespaceDiscussionNoteUpdate = "namespace_work_item_discussion_note_update"
	specNamespaceDiscussionNoteDelete = "namespace_work_item_discussion_note_delete"
	specGroupDiscussionResolve        = "group_work_item_discussion_resolve"
)

// The canonical IDs of the actions above, each its spec name in the issue
// catalog group, and the actions they cross-link.
const (
	actionDiscussionList                = "issue.work_item_discussion_list"
	actionDiscussionGet                 = "issue.work_item_discussion_get"
	actionDiscussionCreate              = "issue.work_item_discussion_create"
	actionDiscussionResolve             = "issue.work_item_discussion_resolve"
	actionDiscussionNoteList            = "issue.work_item_discussion_note_list"
	actionDiscussionNoteGet             = "issue.work_item_discussion_note_get"
	actionDiscussionNoteCreate          = "issue.work_item_discussion_note_create"
	actionDiscussionNoteUpdate          = "issue.work_item_discussion_note_update"
	actionDiscussionNoteDelete          = "issue.work_item_discussion_note_delete"
	actionNamespaceDiscussionList       = "issue.namespace_work_item_discussion_list"
	actionNamespaceDiscussionGet        = "issue.namespace_work_item_discussion_get"
	actionNamespaceDiscussionCreate     = "issue.namespace_work_item_discussion_create"
	actionNamespaceDiscussionResolve    = "issue.namespace_work_item_discussion_resolve"
	actionNamespaceDiscussionNoteList   = "issue.namespace_work_item_discussion_note_list"
	actionNamespaceDiscussionNoteGet    = "issue.namespace_work_item_discussion_note_get"
	actionNamespaceDiscussionNoteCreate = "issue.namespace_work_item_discussion_note_create"
	actionNamespaceDiscussionNoteUpdate = "issue.namespace_work_item_discussion_note_update"
	actionNamespaceDiscussionNoteDelete = "issue.namespace_work_item_discussion_note_delete"
	actionGroupDiscussionResolve        = "issue.group_work_item_discussion_resolve"
	actionWorkItemGet                   = "issue.work_item_get"
	actionWorkItemNoteCreate            = "issue.work_item_note_create"
	actionIssueDiscussionList           = "issue.discussion_list"
	actionEpicDiscussionGet             = "group.epic_discussion_get"
	actionEpicDiscussionList            = "group.epic_discussion_list"
)

// The individual tools, named domain first as every new action is.
const (
	toolDiscussionList                = "gitlab_issue_work_item_discussion_list"
	toolDiscussionGet                 = "gitlab_issue_work_item_discussion_get"
	toolDiscussionCreate              = "gitlab_issue_work_item_discussion_create"
	toolDiscussionResolve             = "gitlab_issue_work_item_discussion_resolve"
	toolDiscussionNoteList            = "gitlab_issue_work_item_discussion_note_list"
	toolDiscussionNoteGet             = "gitlab_issue_work_item_discussion_note_get"
	toolDiscussionNoteCreate          = "gitlab_issue_work_item_discussion_note_create"
	toolDiscussionNoteUpdate          = "gitlab_issue_work_item_discussion_note_update"
	toolDiscussionNoteDelete          = "gitlab_issue_work_item_discussion_note_delete"
	toolNamespaceDiscussionList       = "gitlab_issue_namespace_work_item_discussion_list"
	toolNamespaceDiscussionGet        = "gitlab_issue_namespace_work_item_discussion_get"
	toolNamespaceDiscussionCreate     = "gitlab_issue_namespace_work_item_discussion_create"
	toolNamespaceDiscussionResolve    = "gitlab_issue_namespace_work_item_discussion_resolve"
	toolNamespaceDiscussionNoteList   = "gitlab_issue_namespace_work_item_discussion_note_list"
	toolNamespaceDiscussionNoteGet    = "gitlab_issue_namespace_work_item_discussion_note_get"
	toolNamespaceDiscussionNoteCreate = "gitlab_issue_namespace_work_item_discussion_note_create"
	toolNamespaceDiscussionNoteUpdate = "gitlab_issue_namespace_work_item_discussion_note_update"
	toolNamespaceDiscussionNoteDelete = "gitlab_issue_namespace_work_item_discussion_note_delete"
	toolGroupDiscussionResolve        = "gitlab_issue_group_work_item_discussion_resolve"
)

// The sentences every usage line shares.
const (
	flagGuidance      = "GitLab serves this API only while the work_item_rest_api feature flag is on for the caller (off by default) and answers 404 otherwise."
	namespaceGuidance = "namespace_id takes a namespace ID or the full path of a group, a project or a user namespace, so a project's work item is reachable here by the project's path."
	pageGuidance      = "GitLab pages it by cursor: pass the next_page_token of the previous page as page_token."
	threadListFilters = "activity_filter takes all_notes, only_comments or only_activity, and sort asc or desc (creation order)."
	noteUpdateRule    = "Pass body to replace the note's text or resolved to resolve or reopen it, exactly one of them, as GitLab requires."
)

// ActionSpecs returns the canonical specs of the nineteen work item
// discussion actions, which buildIssueActionSpecs merges into the
// gitlab_issue group.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		toolutil.NewReadActionSpec(specDiscussionList, toolutil.RouteAction(client, ListProject), threadOptions(toolDiscussionList)),
		toolutil.NewReadActionSpec(specDiscussionGet, workitemrest.WrapNotFound(toolutil.RouteAction(client, GetProject), resourceThread,
			workitemrest.ParamProjectID, workitemrest.ParamWorkItemIID, paramThreadID), threadOptions(toolDiscussionGet)),
		toolutil.NewCreateActionSpec(specDiscussionCreate, toolutil.RouteAction(client, CreateProject), threadOptions(toolDiscussionCreate)),
		toolutil.NewUpdateActionSpec(specDiscussionResolve, toolutil.RouteAction(client, ResolveProject), threadOptions(toolDiscussionResolve)),
		toolutil.NewReadActionSpec(specDiscussionNoteList, toolutil.RouteAction(client, NoteListProject), threadOptions(toolDiscussionNoteList)),
		toolutil.NewReadActionSpec(specDiscussionNoteGet, workitemrest.WrapNotFound(toolutil.RouteAction(client, NoteGetProject), resourceThreadNote,
			workitemrest.ParamProjectID, workitemrest.ParamWorkItemIID, paramThreadID, paramThreadNoteID), threadOptions(toolDiscussionNoteGet)),
		toolutil.NewCreateActionSpec(specDiscussionNoteCreate, toolutil.RouteAction(client, NoteCreateProject), threadOptions(toolDiscussionNoteCreate)),
		toolutil.NewUpdateActionSpec(specDiscussionNoteUpdate, toolutil.RouteAction(client, NoteUpdateProject), threadOptions(toolDiscussionNoteUpdate)),
		toolutil.NewDeleteActionSpec(specDiscussionNoteDelete, toolutil.DestructiveVoidAction(client, NoteDeleteProject), threadOptions(toolDiscussionNoteDelete)),
		toolutil.NewReadActionSpec(specNamespaceDiscussionList, toolutil.RouteAction(client, ListNamespace), threadOptions(toolNamespaceDiscussionList)),
		toolutil.NewReadActionSpec(specNamespaceDiscussionGet, workitemrest.WrapNotFound(toolutil.RouteAction(client, GetNamespace), resourceThread,
			workitemrest.ParamNamespaceID, workitemrest.ParamWorkItemIID, paramThreadID), threadOptions(toolNamespaceDiscussionGet)),
		toolutil.NewCreateActionSpec(specNamespaceDiscussionCreate, toolutil.RouteAction(client, CreateNamespace), threadOptions(toolNamespaceDiscussionCreate)),
		toolutil.NewUpdateActionSpec(specNamespaceDiscussionResolve, toolutil.RouteAction(client, ResolveNamespace), threadOptions(toolNamespaceDiscussionResolve)),
		toolutil.NewReadActionSpec(specNamespaceDiscussionNoteList, toolutil.RouteAction(client, NoteListNamespace), threadOptions(toolNamespaceDiscussionNoteList)),
		toolutil.NewReadActionSpec(specNamespaceDiscussionNoteGet, workitemrest.WrapNotFound(toolutil.RouteAction(client, NoteGetNamespace), resourceThreadNote,
			workitemrest.ParamNamespaceID, workitemrest.ParamWorkItemIID, paramThreadID, paramThreadNoteID), threadOptions(toolNamespaceDiscussionNoteGet)),
		toolutil.NewCreateActionSpec(specNamespaceDiscussionNoteCreate, toolutil.RouteAction(client, NoteCreateNamespace), threadOptions(toolNamespaceDiscussionNoteCreate)),
		toolutil.NewUpdateActionSpec(specNamespaceDiscussionNoteUpdate, toolutil.RouteAction(client, NoteUpdateNamespace), threadOptions(toolNamespaceDiscussionNoteUpdate)),
		toolutil.NewDeleteActionSpec(specNamespaceDiscussionNoteDelete, toolutil.DestructiveVoidAction(client, NoteDeleteNamespace), threadOptions(toolNamespaceDiscussionNoteDelete)),
		toolutil.NewUpdateActionSpec(specGroupDiscussionResolve, toolutil.RouteAction(client, ResolveGroup), threadOptions(toolGroupDiscussionResolve)),
	}
}

// threadOptions builds the options of one action from its entry in
// threadMeta.
func threadOptions(individualTool string) toolutil.ActionSpecOptions {
	meta := threadMeta[individualTool]
	options := toolutil.ActionSpecOptions{
		Aliases:        append([]string{individualTool}, meta.aliases...),
		Usage:          meta.usage,
		Tags:           []string{"issue", "work_item", "discussion"},
		OpenWorld:      true,
		Edition:        meta.edition,
		OwnerPackage:   "workitemdiscussions",
		RelatedActions: meta.related,
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool), Description: meta.description},
	}
	switch meta.overrides {
	case overrideThreadList:
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("activity_filter", "all_notes", "only_comments", "only_activity"),
			toolutil.SchemaEnumOverride("sort", "asc", "desc"),
		}
	case overrideCreatedAt:
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaFormatOverride("created_at", "date-time")}
	case overrideNoteUpdate:
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaOneOfRequired("body", "resolved")}
	}
	return options
}

// The input schema overrides an action takes; an entry that names none
// takes none.
const (
	overrideThreadList = iota + 1
	overrideCreatedAt
	overrideNoteUpdate
)

// threadMetaEntry is the discovery metadata of one action.
type threadMetaEntry struct {
	usage, description, edition string
	aliases, related            []string
	overrides                   int
}

// threadMeta maps each individual tool to its discovery metadata.
var threadMeta = map[string]threadMetaEntry{
	toolDiscussionList: {
		usage:       "List the discussion threads of one work item of a project, of any type, with their notes, a page at a time, through the work item REST API. " + threadListFilters + " " + pageGuidance + " " + flagGuidance + " issue.discussion_list lists an issue's threads through the issues API.",
		aliases:     []string{"list work item discussions", "work item threads in project", "show comment threads of work item"},
		related:     []string{actionDiscussionGet, actionDiscussionCreate, actionWorkItemGet, actionIssueDiscussionList},
		description: "List the discussion threads of a project's work item through the work item REST API. Returns: threads with ID, resolvable and resolved state and their notes, and the next_page_token. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_discussion_get, gitlab_issue_work_item_discussion_create.",
		overrides:   overrideThreadList,
	},
	toolDiscussionGet: {
		usage:       "Read one discussion thread of a project's work item with every note, by discussion_id. " + flagGuidance,
		aliases:     []string{"get work item discussion", "show work item thread"},
		related:     []string{actionDiscussionList, actionDiscussionNoteCreate, actionDiscussionResolve},
		description: "Get one discussion thread of a project's work item. Returns: the thread with its resolution state and every note. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_discussion_list, gitlab_issue_work_item_discussion_note_create.",
	},
	toolDiscussionCreate: {
		usage:       "Start a discussion thread on a project's work item with its first note, a thread that can be resolved, unlike a single comment (issue.work_item_note_create). internal=true makes it internal, and created_at backdates it for an administrator or an owner. A quick action in the body asks for confirmation. " + flagGuidance,
		aliases:     []string{"start work item thread", "open discussion on work item", "create work item discussion"},
		related:     []string{actionDiscussionNoteCreate, actionDiscussionList, actionWorkItemNoteCreate},
		description: "Start a discussion thread on a project's work item. Returns: the created thread with its first note. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_discussion_note_create, gitlab_issue_work_item_note_create.",
		overrides:   overrideCreatedAt,
	},
	toolDiscussionResolve: {
		usage:       "Resolve (resolved=true) or reopen (resolved=false) a discussion thread of a project's work item. Needs a role that can resolve it and a resolvable thread. " + flagGuidance,
		aliases:     []string{"resolve work item thread", "reopen work item discussion", "mark work item discussion resolved"},
		related:     []string{actionDiscussionGet, actionDiscussionNoteUpdate},
		description: "Resolve or reopen a discussion thread of a project's work item. Returns: the thread as GitLab left it. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_discussion_get, gitlab_issue_work_item_discussion_note_update.",
	},
	toolDiscussionNoteList: {
		usage:       "List the notes of one discussion thread of a project's work item, a page at a time, to read a long thread's replies without the thread's own fields. " + pageGuidance + " " + flagGuidance,
		aliases:     []string{"list replies in work item thread", "work item discussion notes"},
		related:     []string{actionDiscussionNoteGet, actionDiscussionGet, actionDiscussionNoteCreate},
		description: "List the notes of a discussion thread of a project's work item. Returns: notes with author, body, flags and resolution state, and the next_page_token. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_discussion_note_get, gitlab_issue_work_item_discussion_get.",
	},
	toolDiscussionNoteGet: {
		usage:       "Read one note of a discussion thread of a project's work item by discussion_id and note_id. " + flagGuidance,
		aliases:     []string{"get work item discussion note", "show one reply in work item thread"},
		related:     []string{actionDiscussionNoteList, actionDiscussionNoteUpdate, actionDiscussionNoteDelete},
		description: "Get one note of a discussion thread of a project's work item. Returns: the note with author, body, flags and resolution state. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_discussion_note_list, gitlab_issue_work_item_discussion_note_update.",
	},
	toolDiscussionNoteCreate: {
		usage:       "Reply to a discussion thread of a project's work item. The reply shares the thread's confidentiality, so it takes no internal flag. created_at backdates it for an administrator or an owner. GitLab refuses a reply to a system note. A quick action in the body asks for confirmation. " + flagGuidance,
		aliases:     []string{"reply to work item thread", "add note to work item discussion"},
		related:     []string{actionDiscussionGet, actionDiscussionNoteUpdate, actionDiscussionCreate},
		description: "Reply to a discussion thread of a project's work item. Returns: the created note. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_discussion_get, gitlab_issue_work_item_discussion_note_update.",
		overrides:   overrideCreatedAt,
	},
	toolDiscussionNoteUpdate: {
		usage:       "Edit or resolve one note of a discussion thread of a project's work item. " + noteUpdateRule + " Only the note's author can edit its text, and a system note cannot be edited. " + flagGuidance,
		aliases:     []string{"edit work item thread reply", "resolve work item discussion note"},
		related:     []string{actionDiscussionNoteGet, actionDiscussionNoteDelete, actionDiscussionResolve},
		description: "Edit the text of a note of a project work item's thread, or resolve or reopen it. Returns: the updated note. A new text of quick actions alone makes GitLab run them and delete the note, and the answer is then the commands with deleted_note_id. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_discussion_note_get, gitlab_issue_work_item_discussion_resolve.",
		overrides:   overrideNoteUpdate,
	},
	toolDiscussionNoteDelete: {
		usage:       "Permanently delete one note of a discussion thread of a project's work item. Destructive and irreversible: only its author or a Maintainer may, and a system note cannot be deleted. " + flagGuidance,
		aliases:     []string{"delete work item thread reply", "remove note from work item discussion"},
		related:     []string{actionDiscussionNoteList, actionDiscussionGet},
		description: "Delete a note of a discussion thread of a project's work item. Requires confirmation. Returns: a deletion confirmation. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_work_item_discussion_note_list, gitlab_issue_work_item_discussion_get.",
	},
	toolNamespaceDiscussionList: {
		usage:       "List the discussion threads of a work item of a namespace named by namespace_id, with their notes, a page at a time. " + namespaceGuidance + " " + threadListFilters + " " + pageGuidance + " " + flagGuidance,
		aliases:     []string{"list namespace work item discussions", "threads of work item by namespace path"},
		related:     []string{actionNamespaceDiscussionGet, actionNamespaceDiscussionCreate, actionDiscussionList},
		description: "List the discussion threads of a namespace's work item through the work item REST API. Returns: threads with ID, resolvable and resolved state and their notes, and the next_page_token. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_discussion_get, gitlab_issue_work_item_discussion_list.",
		overrides:   overrideThreadList,
	},
	toolNamespaceDiscussionGet: {
		usage:       "Read one discussion thread of a namespace's work item with every note, by discussion_id. " + namespaceGuidance + " " + flagGuidance,
		aliases:     []string{"get namespace work item discussion", "show thread of work item by namespace path"},
		related:     []string{actionNamespaceDiscussionList, actionNamespaceDiscussionNoteCreate, actionNamespaceDiscussionResolve},
		description: "Get one discussion thread of a namespace's work item. Returns: the thread with its resolution state and every note. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_discussion_list, gitlab_issue_namespace_work_item_discussion_note_create.",
	},
	toolNamespaceDiscussionCreate: {
		usage:       "Start a discussion thread on a work item of a namespace named by namespace_id, with its first note. internal=true makes it internal, and created_at backdates it for an administrator or an owner. A quick action in the body asks for confirmation. " + namespaceGuidance + " " + flagGuidance,
		aliases:     []string{"start namespace work item thread", "open discussion on work item by namespace path"},
		related:     []string{actionNamespaceDiscussionNoteCreate, actionNamespaceDiscussionList, actionDiscussionCreate},
		description: "Start a discussion thread on a namespace's work item. Returns: the created thread with its first note. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_discussion_note_create, gitlab_issue_work_item_discussion_create.",
		overrides:   overrideCreatedAt,
	},
	toolNamespaceDiscussionResolve: {
		usage:       "Resolve (resolved=true) or reopen (resolved=false) a discussion thread of a namespace's work item. Needs a role that can resolve it and a resolvable thread. " + namespaceGuidance + " " + flagGuidance,
		aliases:     []string{"resolve namespace work item thread", "reopen discussion of work item by namespace path"},
		related:     []string{actionNamespaceDiscussionGet, actionNamespaceDiscussionNoteUpdate, actionGroupDiscussionResolve},
		description: "Resolve or reopen a discussion thread of a namespace's work item. Returns: the thread as GitLab left it. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_discussion_get, gitlab_issue_namespace_work_item_discussion_note_update.",
	},
	toolNamespaceDiscussionNoteList: {
		usage:       "List the notes of one discussion thread of a namespace's work item, a page at a time. " + namespaceGuidance + " " + pageGuidance + " " + flagGuidance,
		aliases:     []string{"list replies in namespace work item thread", "notes of work item discussion by namespace path"},
		related:     []string{actionNamespaceDiscussionNoteGet, actionNamespaceDiscussionGet, actionNamespaceDiscussionNoteCreate},
		description: "List the notes of a discussion thread of a namespace's work item. Returns: notes with author, body, flags and resolution state, and the next_page_token. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_discussion_note_get, gitlab_issue_namespace_work_item_discussion_get.",
	},
	toolNamespaceDiscussionNoteGet: {
		usage:       "Read one note of a discussion thread of a namespace's work item by discussion_id and note_id. " + namespaceGuidance + " " + flagGuidance,
		aliases:     []string{"get namespace work item discussion note", "show reply of work item thread by namespace path"},
		related:     []string{actionNamespaceDiscussionNoteList, actionNamespaceDiscussionNoteUpdate, actionNamespaceDiscussionNoteDelete},
		description: "Get one note of a discussion thread of a namespace's work item. Returns: the note with author, body, flags and resolution state. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_discussion_note_list, gitlab_issue_namespace_work_item_discussion_note_update.",
	},
	toolNamespaceDiscussionNoteCreate: {
		usage:       "Reply to a discussion thread of a namespace's work item. The reply shares the thread's confidentiality. created_at backdates it for an administrator or an owner. GitLab refuses a reply to a system note. A quick action in the body asks for confirmation. " + namespaceGuidance + " " + flagGuidance,
		aliases:     []string{"reply to namespace work item thread", "add note to work item discussion by namespace path"},
		related:     []string{actionNamespaceDiscussionGet, actionNamespaceDiscussionNoteUpdate, actionNamespaceDiscussionCreate},
		description: "Reply to a discussion thread of a namespace's work item. Returns: the created note. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_discussion_get, gitlab_issue_namespace_work_item_discussion_note_update.",
		overrides:   overrideCreatedAt,
	},
	toolNamespaceDiscussionNoteUpdate: {
		usage:       "Edit or resolve one note of a discussion thread of a namespace's work item. " + noteUpdateRule + " Only the note's author can edit its text. " + namespaceGuidance + " " + flagGuidance,
		aliases:     []string{"edit namespace work item thread reply", "resolve note of work item discussion by namespace path"},
		related:     []string{actionNamespaceDiscussionNoteGet, actionNamespaceDiscussionNoteDelete, actionNamespaceDiscussionResolve},
		description: "Edit the text of a note of a namespace work item's thread, or resolve or reopen it. Returns: the updated note. A new text of quick actions alone makes GitLab run them and delete the note, and the answer is then the commands with deleted_note_id. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_discussion_note_get, gitlab_issue_namespace_work_item_discussion_resolve.",
		overrides:   overrideNoteUpdate,
	},
	toolNamespaceDiscussionNoteDelete: {
		usage:       "Permanently delete one note of a discussion thread of a namespace's work item. Destructive and irreversible: only its author or a Maintainer may, and a system note cannot be deleted. " + namespaceGuidance + " " + flagGuidance,
		aliases:     []string{"delete namespace work item thread reply", "remove note of work item discussion by namespace path"},
		related:     []string{actionNamespaceDiscussionNoteList, actionNamespaceDiscussionGet},
		description: "Delete a note of a discussion thread of a namespace's work item. Requires confirmation. Returns: a deletion confirmation. Experimental, behind the work_item_rest_api flag. See also: gitlab_issue_namespace_work_item_discussion_note_list, gitlab_issue_namespace_work_item_discussion_get.",
	},
	toolGroupDiscussionResolve: {
		usage:       "Resolve (resolved=true) or reopen (resolved=false) a discussion thread of a group's work item, an epic, given group_id, the epic's iid as work_item_iid and the thread's discussion_id from group.epic_discussion_list. group.epic_discussion_get and group.epic_discussion_add_note read the thread and reply to it over GraphQL, and this action resolves it through the work item REST route, which takes the epic's iid rather than its ID. group.epic_discussion_resolve resolves it through the Epics REST route, which takes the epic's ID. " + flagGuidance,
		aliases:     []string{"resolve epic thread", "reopen group work item discussion", "resolve group work item discussion"},
		related:     []string{actionEpicDiscussionGet, actionEpicDiscussionList, "group.epic_discussion_resolve", actionNamespaceDiscussionResolve},
		description: "Resolve or reopen a discussion thread of a group's work item (an epic). Returns: the thread as GitLab left it. Experimental, behind the work_item_rest_api flag. See also: gitlab_get_epic_discussion, gitlab_issue_namespace_work_item_discussion_resolve.",
		edition:     "premium",
	},
}
