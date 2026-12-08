// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package commitdiscussions

import (
	"context"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Commit discussion spec names. These are the names the specs below are
// registered under, and they are not what a caller names: the catalog
// qualifies each with the domain of the group these specs join, so a
// published cross-link goes through [canonicalID].
//
// There is no commit_discussion.* namespace. These specs are appended to the
// gitlab_repository group in internal/tools/action_specs.go, which is the same
// domain the commit itself lives in, so every ID here is a repository.* one.
const (
	specList       = "commit_discussion_list"
	specGet        = "commit_discussion_get"
	specCreate     = "commit_discussion_create"
	specAddNote    = "commit_discussion_add_note"
	specUpdateNote = "commit_discussion_update_note"
	specDeleteNote = "commit_discussion_delete_note"
	specNoteList   = "commit_discussion_note_list"
	specNoteGet    = "commit_discussion_note_get"
)

// The individual tools of the two note reads, named domain first as every
// new action is.
const (
	noteListTool = "gitlab_commit_discussion_note_list"
	noteGetTool  = "gitlab_commit_discussion_note_get"
)

// catalogDomain is the domain the commit discussion specs are published
// under, the gitlab_repository group's own.
const catalogDomain = "repository"

// canonicalID qualifies a spec name with [catalogDomain], which is the ID a
// model calls. Deriving the cross-links from the same constants the specs are
// registered under is what keeps the two from drifting apart, which is how
// every cross-link in this package came to name a domain that does not exist.
func canonicalID(name string) string {
	return catalogDomain + "." + name
}

// Canonical ids of the commit actions this domain cross-links to. They are
// already repository.* because the commit lives in the same group.
const (
	actionCommitGet  = "repository.commit_get"
	actionCommitDiff = "repository.commit_diff"
)

// ActionSpecs returns canonical specs for commit discussion actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		commitDiscussionReadSpec(specList, toolutil.RouteAction(client, List), "gitlab_list_commit_discussions"),
		commitDiscussionReadSpec(specGet, toolutil.RouteAction(client, Get), "gitlab_get_commit_discussion"),
		commitDiscussionCreateSpec(specCreate, toolutil.RouteAction(client, Create), "gitlab_create_commit_discussion"),
		commitDiscussionCreateSpec(specAddNote, toolutil.RouteAction(client, AddNote), "gitlab_add_commit_discussion_note"),
		commitDiscussionUpdateSpec(specUpdateNote, toolutil.RouteAction(client, UpdateNote), "gitlab_update_commit_discussion_note"),
		commitDiscussionDeleteSpec(specDeleteNote, toolutil.DestructiveAction(client, DeleteNoteOutput), "gitlab_delete_commit_discussion_note"),
		commitDiscussionReadSpec(specNoteList, toolutil.RouteAction(client, ListNotes), noteListTool),
		commitDiscussionReadSpec(specNoteGet, toolutil.RouteAction(client, GetNote), noteGetTool),
	}
}

func commitDiscussionReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, commitDiscussionOptions(individualTool))
}

func commitDiscussionCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, commitDiscussionOptions(individualTool))
}

func commitDiscussionUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, commitDiscussionOptions(individualTool))
}

func commitDiscussionDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, commitDiscussionOptions(individualTool))
}

// commitDiscussionOptions builds the shared [toolutil.ActionSpecOptions] for a
// commit discussion action and decorates it with action-specific usage,
// natural-language aliases, related actions, parameter guidance, and an
// individual-tool description (R-META; 1:1 audit).
func commitDiscussionOptions(individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases:        []string{individualTool},
		Tags:           []string{"repository", "commit", "discussion"},
		OpenWorld:      true,
		OwnerPackage:   "commitdiscussions",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	decorateCommitDiscussionMeta(&options, individualTool)
	return options
}

// commitScopeGuidance returns the parameter guidance shared by every commit
// discussion action for the project_id and commit_sha scoping parameters.
func commitScopeGuidance() map[string]toolutil.ParameterGuidance {
	return map[string]toolutil.ParameterGuidance{
		"project_id": {
			SemanticRole:   "scope_project",
			ValueSource:    "Project ID or full namespace path that owns the commit.",
			ExampleBinding: `params.project_id:"group/project"`,
		},
		"commit_sha": {
			SemanticRole:   "commit_sha",
			ValueSource:    "Commit SHA where the discussion lives, from a prior repository.commit_get or branch/tag response.",
			ExampleBinding: `params.commit_sha:"abc123def"`,
		},
	}
}

// discussionIDGuidance returns the parameter guidance for the discussion_id
// parameter used by discussion-scoped actions.
func discussionIDGuidance() toolutil.ParameterGuidance {
	return toolutil.DiscussionIDParamGuidance("Discussion thread id from a prior repository.commit_discussion_list response.")
}

// noteIDGuidance returns the parameter guidance for the note_id parameter used
// by note update/delete actions.
func noteIDGuidance() toolutil.ParameterGuidance {
	return toolutil.DiscussionNoteIDParamGuidance("Numeric note id within the discussion thread, from a prior discussion response.")
}

// decorateCommitDiscussionMeta fills in action-specific discovery metadata for
// each commit discussion individual tool, mirroring the style of the MR and
// issue discussion domains (R-META; 1:1 audit). Each individual-tool
// description follows the Returns:/See also: form. One self-contained switch
// arm per individual tool keeps the discovery metadata co-located and
// readable.
func decorateCommitDiscussionMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	switch individualTool {
	case "gitlab_list_commit_discussions":
		options.Usage = "List all discussion threads tied to a commit SHA, including inline diff comments, system notes, and threaded replies. Use this when the prompt asks for a commit's review conversation, or before replying to a thread. Supports order_by, sort, and offset pagination."
		options.Aliases = []string{"gitlab_list_commit_discussions", "list commit discussions", "show commit review threads", "get commit conversation"}
		options.RelatedActions = []string{canonicalID(specGet), canonicalID(specCreate), actionCommitGet, actionCommitDiff}
		options.ParameterGuidance = commitScopeGuidance()
		options.ParameterGuidance["order_by"] = toolutil.ParameterGuidance{
			SemanticRole:     "discussion_list_sort_field",
			ValueSource:      "Column requested for ordering threads, such as created_at or updated_at.",
			ExampleBinding:   `params.order_by:"created_at"`,
			CommonConfusions: []string{"Combine order_by with sort. Do not pass natural-language phrases as the field value."},
		}
		options.IndividualTool.Description = "List discussion threads on a commit with ordering and offset pagination. Returns: discussion threads with their notes (author, body, system flag, resolvable state, diff position) and pagination metadata. See also: gitlab_get_commit_discussion, gitlab_create_commit_discussion, gitlab_commit_get."
	case "gitlab_get_commit_discussion":
		options.Usage = "Fetch one discussion thread on a commit by its discussion_id, returning every note in the thread. Use this after repository.commit_discussion_list when the target thread is already known."
		options.Aliases = []string{"gitlab_get_commit_discussion", "get commit discussion", "show commit discussion thread", "fetch commit discussion"}
		options.RelatedActions = []string{canonicalID(specList), canonicalID(specAddNote), actionCommitGet}
		options.ParameterGuidance = commitScopeGuidance()
		options.ParameterGuidance["discussion_id"] = discussionIDGuidance()
		options.IndividualTool.Description = "Get a single commit discussion thread by its discussion id. Returns: the thread with every note (author, body, system flag, resolvable/resolved state, diff position). See also: gitlab_list_commit_discussions, gitlab_add_commit_discussion_note, gitlab_commit_get."
	case "gitlab_create_commit_discussion":
		options.Usage = "Open a new discussion thread on a commit. Provide a position to attach an inline comment to a line of the commit's diff or a whole file, or omit it for a general commit discussion. Supports backdating via created_at for admins/owners."
		options.Aliases = []string{"gitlab_create_commit_discussion", "create commit discussion", "comment on commit diff", "start commit review thread"}
		options.RelatedActions = []string{canonicalID(specAddNote), canonicalID(specList), actionCommitDiff, actionCommitGet}
		options.ParameterGuidance = commitScopeGuidance()
		options.ParameterGuidance["body"] = toolutil.ParameterGuidance{
			SemanticRole:   "comment_body",
			ValueSource:    "Markdown text for the first note of the new thread.",
			ExampleBinding: `params.body:"This change needs a test for the edge case"`,
		}
		options.ParameterGuidance["position"] = toolutil.ParameterGuidance{
			SemanticRole:     "diff_position",
			ValueSource:      "Diff anchor. base_sha and start_sha are both the commit's first parent and head_sha is the commit itself, from parent_ids and id in repository.commit_get, and the file's old_path and new_path and the line come from repository.commit_diff. A file position may name a file outside the diff, whose path repository.tree lists at head_sha. Omit for a general discussion.",
			ExampleBinding:   `params.position:{"base_sha":"abc","head_sha":"def","start_sha":"abc","position_type":"text","old_path":"main.go","new_path":"main.go","new_line":12}`,
			CommonConfusions: []string{"Every position needs start_sha and head_sha and the file's path. Send old_path and new_path, both from the file's entry in repository.commit_diff, which repeats the path for a file that was not renamed. A file outside the diff has no entry there, so the path repository.tree lists at head_sha goes in both. GitLab takes one for a text position on a file that was not renamed, but finds a renamed file's lines only by both. GitLab refuses SHAs other than the commit's first parent and the commit itself, and a commit with no parent takes the all-zero SHA for base_sha and start_sha. By position_type: text also needs a line of the commit diff (new_line for an added line, old_line for a removed one, both for an unchanged one), and file needs both old_path and new_path and no line. An image position cannot be sent by this action, which carries no image coordinates. Omit position entirely for a thread that is not tied to the diff."},
		}
		options.IndividualTool.Description = "Create a new discussion thread on a commit, optionally as an inline diff comment. Returns: the created thread with its first note (author, body, resolvable state, diff position). See also: gitlab_add_commit_discussion_note, gitlab_list_commit_discussions, gitlab_commit_diff."
		// Position vocabularies from https://docs.gitlab.com/api/discussions/
		// (create new commit thread): position_type is one of text, image or
		// file, and a line_range endpoint type is new for an added line and
		// old otherwise.
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("position.position_type", "text", "image", "file"),
			toolutil.SchemaEnumOverride("position.line_range.start.type", "new", "old"),
			toolutil.SchemaEnumOverride("position.line_range.end.type", "new", "old"),
		}
	case "gitlab_add_commit_discussion_note":
		options.Usage = "Reply to an existing commit discussion thread by adding a note. Use this after repository.commit_discussion_list or repository.commit_discussion_create to continue a thread. Supports backdating via created_at for admins/owners."
		options.Aliases = []string{"gitlab_add_commit_discussion_note", "reply to commit discussion", "add note to commit discussion", "comment on commit thread"}
		options.RelatedActions = []string{canonicalID(specCreate), canonicalID(specGet), canonicalID(specUpdateNote), canonicalID(specList)}
		options.ParameterGuidance = commitScopeGuidance()
		options.ParameterGuidance["discussion_id"] = discussionIDGuidance()
		options.ParameterGuidance["body"] = toolutil.ParameterGuidance{
			SemanticRole:   "comment_body",
			ValueSource:    "Markdown text of the reply to append to the thread.",
			ExampleBinding: `params.body:"Good catch, pushing a fix now"`,
		}
		options.IndividualTool.Description = "Add a reply note to an existing commit discussion thread. Returns: the created note (author, body, timestamps, resolvable state). See also: gitlab_create_commit_discussion, gitlab_get_commit_discussion, gitlab_update_commit_discussion_note."
	case "gitlab_update_commit_discussion_note":
		options.Usage = "Edit the body of a note in a commit discussion thread. Only the note author can edit the body. Identify the note with discussion_id plus note_id. Supports overriding created_at for admins/owners."
		options.Aliases = []string{"gitlab_update_commit_discussion_note", "edit commit discussion note", "update commit discussion reply", "modify commit thread comment"}
		options.RelatedActions = []string{canonicalID(specAddNote), canonicalID(specDeleteNote), canonicalID(specGet)}
		options.ParameterGuidance = commitScopeGuidance()
		options.ParameterGuidance["discussion_id"] = discussionIDGuidance()
		options.ParameterGuidance["note_id"] = noteIDGuidance()
		options.ParameterGuidance["body"] = toolutil.ParameterGuidance{
			SemanticRole:   "comment_body",
			ValueSource:    "New Markdown body that replaces the current note text.",
			ExampleBinding: `params.body:"Updated: resolved in the latest push"`,
		}
		options.IndividualTool.Description = "Update the body of a note in a commit discussion thread. Returns: the updated note (author, body, timestamps). A new body of quick actions alone makes GitLab run them and delete the note, and the answer is then the commands with deleted_note_id. See also: gitlab_add_commit_discussion_note, gitlab_delete_commit_discussion_note, gitlab_get_commit_discussion."
	case "gitlab_delete_commit_discussion_note":
		options.Usage = "Permanently delete a note from a commit discussion thread (destructive, requires confirmation). Only the note author or a Maintainer can delete a note. Identify the note with discussion_id plus note_id."
		options.Aliases = []string{"gitlab_delete_commit_discussion_note", "delete commit discussion note", "remove commit discussion reply", "delete commit thread comment"}
		options.RelatedActions = []string{canonicalID(specUpdateNote), canonicalID(specGet), canonicalID(specList)}
		options.ParameterGuidance = commitScopeGuidance()
		options.ParameterGuidance["discussion_id"] = discussionIDGuidance()
		options.ParameterGuidance["note_id"] = noteIDGuidance()
		options.IndividualTool.Description = "Delete a note from a commit discussion thread (destructive). Returns: a deletion confirmation message. See also: gitlab_update_commit_discussion_note, gitlab_get_commit_discussion, gitlab_list_commit_discussions."
	case noteListTool:
		options.Usage = "List the notes of one discussion thread on a commit, identified by commit_sha and discussion_id. GitLab answers every note of the thread the caller can read in one list. Use this to read the replies of a known thread without the thread's own fields. repository.commit_discussion_get answers the thread with its notes."
		options.Aliases = []string{noteListTool, "list commit discussion notes", "show replies in commit thread", "list comments in commit discussion"}
		options.RelatedActions = []string{canonicalID(specNoteGet), canonicalID(specGet), canonicalID(specAddNote), canonicalID(specList)}
		options.ParameterGuidance = commitScopeGuidance()
		options.ParameterGuidance["discussion_id"] = discussionIDGuidance()
		options.IndividualTool.Description = "List the notes of a commit discussion thread. Returns: every note of the thread (author, body, system flag, resolvable and resolved state, diff position). See also: gitlab_commit_discussion_note_get, gitlab_get_commit_discussion, gitlab_add_commit_discussion_note."
	case noteGetTool:
		options.Usage = "Read one note of a commit discussion thread by commit_sha, discussion_id and note_id. Use this after repository.commit_discussion_note_list or repository.commit_discussion_get when the note is already known, for instance before editing it with repository.commit_discussion_update_note."
		options.Aliases = []string{noteGetTool, "get commit discussion note", "show one reply in commit thread", "read commit discussion comment"}
		options.RelatedActions = []string{canonicalID(specNoteList), canonicalID(specUpdateNote), canonicalID(specDeleteNote), canonicalID(specGet)}
		options.ParameterGuidance = commitScopeGuidance()
		options.ParameterGuidance["discussion_id"] = discussionIDGuidance()
		options.ParameterGuidance["note_id"] = noteIDGuidance()
		options.IndividualTool.Description = "Get one note of a commit discussion thread. Returns: the note (author, body, timestamps, system flag, resolvable and resolved state, diff position). See also: gitlab_commit_discussion_note_list, gitlab_update_commit_discussion_note, gitlab_delete_commit_discussion_note."
	default:
		options.Usage = "Manage commit discussions and discussion notes (list/get/create/add/update/delete). Use this for threaded review context tied to a commit SHA."
		options.RelatedActions = []string{actionCommitGet, actionCommitDiff}
		options.ParameterGuidance = commitScopeGuidance()
	}
}

// DeleteNoteOutput deletes a commit discussion note and returns the canonical success message shape.
func DeleteNoteOutput(ctx context.Context, client *gitlabclient.Client, input DeleteNoteInput) (toolutil.DeleteOutput, error) {
	if err := DeleteNote(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: "success", Message: "Successfully deleted commit discussion note."}, nil
}
