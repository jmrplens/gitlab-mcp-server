// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mrdiscussions

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical related-action ids. MR discussion specs are merged into the
// gitlab_mr_review catalog group, so their canonical ids are
// mr_review.<spec_name>; cross-domain references to the merge request itself
// use the merge_request.* namespace.
const (
	actionDiscussionCreate     = "mr_review.discussion_create"
	actionDiscussionList       = "mr_review.discussion_list"
	actionDiscussionGet        = "mr_review.discussion_get"
	actionDiscussionReply      = "mr_review.discussion_reply"
	actionDiscussionResolve    = "mr_review.discussion_resolve"
	actionDiscussionNoteUpdate = "mr_review.discussion_note_update"
	actionDiscussionNoteDelete = "mr_review.discussion_note_delete"
	actionDiscussionNoteList   = "mr_review.discussion_note_list"
	actionDiscussionNoteGet    = "mr_review.discussion_note_get"
	actionSuggestionApply      = "mr_review.suggestion_apply"
	actionSuggestionBatchApply = "mr_review.suggestion_batch_apply"
	actionMRNoteCreate         = "mr_review.note_create"
	actionMRNoteList           = "mr_review.note_list"
	actionMRChangesGet         = "mr_review.changes_get"
	actionMRGet                = "merge_request.get"
)

// ActionSpecs returns canonical specs for merge request discussion actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		mrDiscussionCreateSpec("discussion_create", toolutil.RouteAction(client, Create), "gitlab_mr_discussion_create"),
		mrDiscussionReadSpec("discussion_list", toolutil.RouteAction(client, List), "gitlab_mr_discussion_list"),
		mrDiscussionReadSpec("discussion_get", toolutil.RouteAction(client, Get), "gitlab_mr_discussion_get"),
		mrDiscussionCreateSpec("discussion_reply", toolutil.RouteAction(client, Reply), "gitlab_mr_discussion_reply"),
		mrDiscussionUpdateSpec("discussion_resolve", toolutil.RouteAction(client, Resolve), "gitlab_mr_discussion_resolve"),
		mrDiscussionUpdateSpec("discussion_note_update", toolutil.RouteAction(client, UpdateNote), "gitlab_mr_discussion_note_update"),
		mrDiscussionDeleteSpec("discussion_note_delete", toolutil.DestructiveVoidAction(client, DeleteNote), "gitlab_mr_discussion_note_delete"),
		mrDiscussionReadSpec("discussion_note_list", toolutil.RouteAction(client, ListNotes), noteListTool),
		mrDiscussionReadSpec("discussion_note_get", toolutil.RouteAction(client, GetNote), noteGetTool),
		mrDiscussionCreateSpec("suggestion_apply", toolutil.RouteAction(client, ApplySuggestion), suggestionApplyTool),
		mrDiscussionCreateSpec("suggestion_batch_apply", toolutil.RouteAction(client, BatchApplySuggestions), suggestionBatchApplyTool),
	}
}

// The individual tools of the two note reads and the two suggestion applies,
// named domain first as every new action is.
const (
	noteListTool             = "gitlab_mr_discussion_note_list"
	noteGetTool              = "gitlab_mr_discussion_note_get"
	suggestionApplyTool      = "gitlab_mr_suggestion_apply"
	suggestionBatchApplyTool = "gitlab_mr_suggestion_batch_apply"
)

// suggestionIDGuidance returns the parameter guidance for a suggestion ID,
// which a caller confuses with the ID of the note that carries it.
func suggestionIDGuidance(binding string) toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "suggestion_id",
		ValueSource:      "The id of an entry in the suggestions field of a merge request diff note, from mr_review.discussion_get or mr_review.discussion_note_get.",
		ExampleBinding:   binding,
		CommonConfusions: []string{"A suggestion ID is not the note_id of the note that carries it. Only a note on a line of the diff whose body holds a suggestion block carries suggestions."},
	}
}

// commitMessageGuidance returns the parameter guidance for the optional
// commit message of a suggestion apply.
func commitMessageGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:   "commit_message",
		ValueSource:    "Optional commit message. Omitted, GitLab uses the project's suggestion commit message template or its default.",
		ExampleBinding: `params.commit_message:"Apply review suggestion"`,
	}
}

func mrDiscussionReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, mrDiscussionOptions(individualTool))
}

func mrDiscussionCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, mrDiscussionOptions(individualTool))
}

func mrDiscussionUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, mrDiscussionOptions(individualTool))
}

func mrDiscussionDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, mrDiscussionOptions(individualTool))
}

// mrDiscussionOptions builds the shared [toolutil.ActionSpecOptions] for an MR
// discussion action and decorates it with action-specific usage,
// natural-language aliases, related actions, parameter guidance, and an
// individual-tool description (R-META; 1:1 audit).
func mrDiscussionOptions(individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Tags: []string{"merge_request", "review", "discussion"},
		OpenWorld:      true,
		OwnerPackage:   "mrdiscussions",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	decorateMRDiscussionMeta(&options, individualTool)
	return options
}

// mrScopeGuidance returns the parameter guidance shared by every MR discussion
// action for the project_id and merge_request_iid scoping parameters.
func mrScopeGuidance() map[string]toolutil.ParameterGuidance {
	return map[string]toolutil.ParameterGuidance{
		"project_id": {
			SemanticRole:     "scope_project",
			ValueSource:      "Project ID or full namespace path that owns the merge request.",
			ExampleBinding:   `params.project_id:"group/project"`,
			CommonConfusions: []string{"Use the MR's parent project here, not a group path or global MR ID."},
		},
		"merge_request_iid": {
			SemanticRole:     "merge_request_iid",
			ValueSource:      "Merge request number visible in the project, usually from the URL or prior MR list output.",
			ExampleBinding:   "params.merge_request_iid:42",
			CommonConfusions: []string{"Use merge_request_iid for the project-scoped MR number, not the global merge_request_id."},
		},
	}
}

// discussionIDGuidance returns the parameter guidance for the discussion_id
// parameter used by discussion-scoped actions.
func discussionIDGuidance() toolutil.ParameterGuidance {
	return toolutil.DiscussionIDParamGuidance("Discussion thread id from a prior mr_review.discussion_list response.")
}

// noteIDGuidance returns the parameter guidance for the note_id parameter used
// by note update/delete actions.
func noteIDGuidance() toolutil.ParameterGuidance {
	return toolutil.DiscussionNoteIDParamGuidance("Numeric note id within the discussion thread, from a prior discussion response.")
}

// decorateMRDiscussionMeta fills in action-specific discovery metadata for each
// MR discussion individual tool, mirroring the style of the issue discussions
// domain (R-META; 1:1 audit). One self-contained switch arm per individual
// tool keeps the discovery metadata co-located and readable.
func decorateMRDiscussionMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	switch individualTool {
	case "gitlab_mr_discussion_create":
		options.Usage = "Open a new discussion thread on a merge request. Provide a position to attach an inline comment to a line of the diff, a point of an image or a whole file, or omit it for a general MR discussion. Supports anchoring to a commit_id and backdating via created_at for admins/owners."
		options.Aliases = []string{"gitlab_mr_discussion_create", "create merge request discussion", "comment on merge request diff", "start MR review thread"}
		options.RelatedActions = []string{actionDiscussionReply, actionDiscussionList, actionMRChangesGet, actionMRNoteCreate}
		options.ParameterGuidance = mrScopeGuidance()
		options.ParameterGuidance["body"] = toolutil.ParameterGuidance{
			SemanticRole:   "comment_body",
			ValueSource:    "Markdown text for the first note of the new thread.",
			ExampleBinding: `params.body:"This branch needs a test for the edge case"`,
		}
		options.ParameterGuidance["position"] = toolutil.ParameterGuidance{
			SemanticRole:     "diff_position",
			ValueSource:      "Diff anchor. base_sha, start_sha and head_sha are the diff_refs of merge_request.get, and the file's old_path and new_path and the line come from mr_review.changes_get. An image or file position may name a file outside the diff, whose path repository.tree lists at head_sha. Omit for a general discussion.",
			ExampleBinding:   `params.position:{"base_sha":"abc","head_sha":"def","start_sha":"abc","old_path":"main.go","new_path":"main.go","new_line":12}`,
			CommonConfusions: []string{"Every position needs start_sha and head_sha from the MR diff refs and the file's path. Send old_path and new_path, both from the file's entry in mr_review.changes_get, which repeats the path for a file that was not renamed. A file outside the diff has no entry there, so the path repository.tree lists at head_sha goes in both. A file position needs both, and so does a text position on a file the diff renames, since GitLab finds a renamed file's lines only by both. A text or image position on a file that was not renamed is taken with one, although GitLab documents both for a text position. By position_type: text (the default) also needs a line of the MR diff (new_line for an added line, old_line for a removed one, both for an unchanged one), image needs width, height, x and y in whole pixels and no line, and file needs both old_path and new_path and no line. Omit position entirely for a thread that is not tied to the diff."},
		}
		options.IndividualTool.Description = "Create a new discussion thread on a merge request, optionally as an inline diff comment. Returns: the created thread with its first note (author, body, resolvable state, diff position). See also: gitlab_mr_discussion_reply, gitlab_mr_discussion_list, gitlab_mr_changes_get."
		// Position vocabularies from https://docs.gitlab.com/api/discussions/
		// (create new merge request thread): position_type is one of text,
		// image or file, and a line_range endpoint type is new for an added
		// line and old otherwise.
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("position.position_type", "text", "image", "file"),
			toolutil.SchemaEnumOverride("position.line_range.start.type", "new", "old"),
			toolutil.SchemaEnumOverride("position.line_range.end.type", "new", "old"),
		}
	case "gitlab_mr_discussion_list":
		options.Usage = "List all discussion threads on one merge request, including inline diff comments, system notes, and threaded replies. Use this when the prompt asks for an MR's review conversation, or before replying to or resolving a thread. Supports order_by, sort, and offset pagination."
		options.Aliases = []string{"gitlab_mr_discussion_list", "list merge request discussions", "show MR review threads", "get merge request conversation"}
		options.RelatedActions = []string{actionDiscussionGet, actionDiscussionCreate, actionMRGet, actionMRNoteList}
		options.ParameterGuidance = mrScopeGuidance()
		options.ParameterGuidance["order_by"] = toolutil.ParameterGuidance{
			SemanticRole:     "discussion_list_sort_field",
			ValueSource:      "Column requested for ordering threads, such as created_at or updated_at.",
			ExampleBinding:   `params.order_by:"created_at"`,
			CommonConfusions: []string{"Combine order_by with sort. Do not pass natural-language phrases as the field value."},
		}
		options.IndividualTool.Description = "List discussion threads on a merge request with ordering and offset pagination. Returns: discussion threads with their notes (author, body, system flag, resolvable state, diff position) and pagination metadata. See also: gitlab_mr_discussion_get, gitlab_mr_discussion_create, gitlab_mr_get, gitlab_mr_notes_list."
	case "gitlab_mr_discussion_get":
		options.Usage = "Fetch one discussion thread on a merge request by its discussion_id, returning every note in the thread. Use this after mr_review.discussion_list when the target thread is already known."
		options.Aliases = []string{"gitlab_mr_discussion_get", "get merge request discussion", "show MR discussion thread", "fetch merge request discussion"}
		options.RelatedActions = []string{actionDiscussionList, actionDiscussionReply, actionDiscussionResolve}
		options.ParameterGuidance = mrScopeGuidance()
		options.ParameterGuidance["discussion_id"] = discussionIDGuidance()
		options.IndividualTool.Description = "Get a single merge request discussion thread by its discussion id. Returns: the thread with every note (author, body, system flag, resolvable/resolved state, diff position). See also: gitlab_mr_discussion_list, gitlab_mr_discussion_reply, gitlab_mr_discussion_resolve."
	case "gitlab_mr_discussion_reply":
		options.Usage = "Reply to an existing merge request discussion thread by adding a note. Use this after mr_review.discussion_list or mr_review.discussion_create to continue a thread. Supports backdating via created_at for admins/owners."
		options.Aliases = []string{"gitlab_mr_discussion_reply", "reply to merge request discussion", "add note to MR discussion", "comment on merge request thread"}
		options.RelatedActions = []string{actionDiscussionCreate, actionDiscussionGet, actionDiscussionNoteUpdate, actionDiscussionResolve}
		options.ParameterGuidance = mrScopeGuidance()
		options.ParameterGuidance["discussion_id"] = discussionIDGuidance()
		options.ParameterGuidance["body"] = toolutil.ParameterGuidance{
			SemanticRole:   "comment_body",
			ValueSource:    "Markdown text of the reply to append to the thread.",
			ExampleBinding: `params.body:"Good catch, pushing a fix now"`,
		}
		options.IndividualTool.Description = "Add a reply note to an existing merge request discussion thread. Returns: the created note (author, body, timestamps, resolvable state). See also: gitlab_mr_discussion_create, gitlab_mr_discussion_get, gitlab_mr_discussion_note_update."
	case "gitlab_mr_discussion_resolve":
		options.Usage = "Resolve or unresolve a merge request discussion thread. Set resolved=true to mark the thread resolved or resolved=false to reopen it. Only resolvable (thread) discussions can be toggled."
		options.Aliases = []string{"gitlab_mr_discussion_resolve", "resolve merge request discussion", "mark MR thread resolved", "reopen merge request thread"}
		options.RelatedActions = []string{actionDiscussionGet, actionDiscussionList, actionDiscussionReply}
		options.ParameterGuidance = mrScopeGuidance()
		options.ParameterGuidance["discussion_id"] = discussionIDGuidance()
		options.ParameterGuidance["resolved"] = toolutil.ParameterGuidance{
			SemanticRole:     "resolve_flag",
			ValueSource:      "Boolean: true resolves the thread, false reopens it.",
			ExampleBinding:   "params.resolved:true",
			CommonConfusions: []string{"resolved is a boolean toggle, not a note body. Only resolvable thread discussions can be resolved."},
		}
		options.IndividualTool.Description = "Resolve or unresolve a merge request discussion thread. Returns: the thread with its updated resolved state and notes. See also: gitlab_mr_discussion_get, gitlab_mr_discussion_list, gitlab_mr_discussion_reply."
	case "gitlab_mr_discussion_note_update":
		options.Usage = "Edit the body of a note in a merge request discussion thread, or resolve/unresolve a single resolvable note. Only the note author can edit the body. Only Maintainers can change the resolved flag. Identify the note with discussion_id plus note_id."
		options.Aliases = []string{"gitlab_mr_discussion_note_update", "edit merge request discussion note", "update MR discussion reply", "modify merge request thread comment"}
		options.RelatedActions = []string{actionDiscussionReply, actionDiscussionNoteDelete, actionDiscussionGet}
		options.ParameterGuidance = mrScopeGuidance()
		options.ParameterGuidance["discussion_id"] = discussionIDGuidance()
		options.ParameterGuidance["note_id"] = noteIDGuidance()
		options.IndividualTool.Description = "Update the body or resolved state of a note in a merge request discussion thread. Returns: the updated note. A new body of quick actions alone makes GitLab run them and delete the note, and the answer is then the commands with deleted_note_id. See also: gitlab_mr_discussion_reply, gitlab_mr_discussion_note_delete, gitlab_mr_discussion_get."
	case "gitlab_mr_discussion_note_delete":
		options.Usage = "Permanently delete a note from a merge request discussion thread (destructive, requires confirmation). Only the note author or a Maintainer can delete a note. Identify the note with discussion_id plus note_id."
		options.Aliases = []string{"gitlab_mr_discussion_note_delete", "delete merge request discussion note", "remove MR discussion reply", "delete merge request thread comment"}
		options.RelatedActions = []string{actionDiscussionNoteUpdate, actionDiscussionGet, actionDiscussionList}
		options.ParameterGuidance = mrScopeGuidance()
		options.ParameterGuidance["discussion_id"] = discussionIDGuidance()
		options.ParameterGuidance["note_id"] = noteIDGuidance()
		options.IndividualTool.Description = "Delete a note from a merge request discussion thread (destructive). Returns: a deletion confirmation message. See also: gitlab_mr_discussion_note_update, gitlab_mr_discussion_get, gitlab_mr_discussion_list."
	case noteListTool:
		options.Usage = "List the notes of one discussion thread on a merge request, identified by merge_request_iid and discussion_id. GitLab answers every note of the thread the caller can read in one list. Use this to read the replies of a known thread without the thread's own fields. mr_review.discussion_get answers the thread with its notes."
		options.Aliases = []string{noteListTool, "list merge request discussion notes", "show replies in MR thread", "list comments in merge request discussion"}
		options.RelatedActions = []string{actionDiscussionNoteGet, actionDiscussionGet, actionDiscussionReply, actionDiscussionList}
		options.ParameterGuidance = mrScopeGuidance()
		options.ParameterGuidance["discussion_id"] = discussionIDGuidance()
		options.IndividualTool.Description = "List the notes of a merge request discussion thread. Returns: every note of the thread (author, body, system flag, resolvable and resolved state, diff position, suggestions). See also: gitlab_mr_discussion_note_get, gitlab_mr_discussion_get, gitlab_mr_discussion_reply."
	case noteGetTool:
		options.Usage = "Read one note of a merge request discussion thread by merge_request_iid, discussion_id and note_id. Use this after mr_review.discussion_note_list or mr_review.discussion_get when the note is already known, for instance to read the suggestions of a diff note before mr_review.suggestion_apply, or before editing it with mr_review.discussion_note_update."
		options.Aliases = []string{noteGetTool, "get merge request discussion note", "show one reply in MR thread", "read merge request discussion comment"}
		options.RelatedActions = []string{actionDiscussionNoteList, actionDiscussionNoteUpdate, actionSuggestionApply, actionDiscussionGet}
		options.ParameterGuidance = mrScopeGuidance()
		options.ParameterGuidance["discussion_id"] = discussionIDGuidance()
		options.ParameterGuidance["note_id"] = noteIDGuidance()
		options.IndividualTool.Description = "Get one note of a merge request discussion thread. Returns: the note (author, body, timestamps, system flag, resolvable and resolved state, diff position, suggestions with their appliable and applied flags). See also: gitlab_mr_discussion_note_list, gitlab_mr_suggestion_apply, gitlab_mr_discussion_note_update."
	case suggestionApplyTool:
		options.Usage = "Apply one code suggestion of a merge request diff note, which commits the suggested lines to the merge request's source branch. The suggestion is named by its own ID, from the suggestions field of the note (mr_review.discussion_note_get or mr_review.discussion_get), and the caller needs permission to push to the source branch. GitLab refuses a suggestion already applied, outdated by a later push, or on a merge request that is not open. Use mr_review.suggestion_batch_apply to commit several in one commit."
		options.Aliases = []string{suggestionApplyTool, "apply merge request suggestion", "accept code suggestion", "commit review suggestion"}
		options.RelatedActions = []string{actionSuggestionBatchApply, actionDiscussionNoteGet, actionDiscussionGet, actionMRChangesGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"suggestion_id":  suggestionIDGuidance("params.suggestion_id:123"),
			"commit_message": commitMessageGuidance(),
		}
		options.IndividualTool.Description = "Apply a code suggestion of a merge request diff note, committing it to the source branch. Returns: the suggestion (lines, content before and after, appliable and applied flags). See also: gitlab_mr_suggestion_batch_apply, gitlab_mr_discussion_note_get, gitlab_mr_changes_get."
	case suggestionBatchApplyTool:
		options.Usage = "Apply several code suggestions of one merge request in a single commit to its source branch. Each suggestion is named by its own ID, from the suggestions field of the diff notes (mr_review.discussion_get or mr_review.discussion_note_get), once each, and two suggestions on overlapping lines of a file cannot go in one commit. GitLab refuses the whole batch when any suggestion is not appliable or not found."
		options.Aliases = []string{suggestionBatchApplyTool, "batch apply merge request suggestions", "apply several code suggestions", "commit review suggestions together"}
		options.RelatedActions = []string{actionSuggestionApply, actionDiscussionGet, actionDiscussionList, actionMRChangesGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"suggestion_ids": suggestionIDGuidance("params.suggestion_ids:[123,124]"),
			"commit_message": commitMessageGuidance(),
		}
		options.IndividualTool.Description = "Apply several code suggestions of one merge request in a single commit. Returns: the applied suggestions (lines, appliable and applied flags). See also: gitlab_mr_suggestion_apply, gitlab_mr_discussion_get, gitlab_mr_changes_get."
	default:
		options.Usage = "Use to execute mrdiscussions domain action."
		options.RelatedActions = []string{actionMRGet, actionMRNoteList, actionMRChangesGet}
	}
}
