// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package issuenotes

import "github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"

// FormatOutputMarkdown renders a single issue note as a Markdown summary, or,
// for a create or edit whose body held only quick actions, what the commands
// did, since GitLab kept no note to show, and for an edit the note it
// deleted.
func FormatOutputMarkdown(n Output) string {
	return formatNote(n, nil)
}

// FormatCreateMarkdown renders a new issue note the same way, with what
// GitLab said about the quick actions its body carried.
func FormatCreateMarkdown(n CreateOutput) string {
	return formatNote(n.Output, n.Summary)
}

// formatNote is the two above, messages nil for a note that is not a new one.
func formatNote(n Output, messages []string) string {
	if toolutil.QuickActionsOnly(n.QuickActionsStatus) {
		return toolutil.FormatNoteCommandsOnlyMarkdown("Issue Note", n.DeletedNoteID, *n.QuickActionsStatus,
			toolutil.HintAction(actionIssueGet, "see what the quick actions changed on the issue"),
			toolutil.HintAction(actionIssueNoteList, "read the issue's notes"),
		)
	}
	return toolutil.FormatNoteMarkdown(toNoteMarkdown(n), toolutil.NoteMarkdownOptions{
		Title:               "Issue Note",
		IncludeInternal:     true,
		IncludeResolvable:   true,
		QuickActionMessages: messages,
		Hints: []string{
			"Use the selected tool surface's issue-note update action with the same project_id, issue_iid, and this note_id to edit this note",
			"Use the selected tool surface's issue-note delete action with the same project_id, issue_iid, this note_id, and explicit confirm=true to remove this note",
		},
	})
}

// FormatListMarkdown renders a list of issue notes as a Markdown table.
func FormatListMarkdown(out ListOutput) string {
	return toolutil.FormatNoteListMarkdown(toolutil.NoteMarkdowns(out.Notes, toNoteMarkdown), out.Pagination, toolutil.NoteListMarkdownOptions{
		Title:           "Issue Notes",
		EmptyMessage:    "No issue notes found.\n",
		IncludeInternal: true,
		Hints: toolutil.ListHints(
			"Use the selected tool surface's issue-note get action with the same project_id, issue_iid, and note_id to read a specific note",
			"Use the selected tool surface's issue-note create action with the same project_id and issue_iid to add a new note to this issue",
		),
	})
}

func toNoteMarkdown(n Output) toolutil.NoteMarkdown {
	flags := toolutil.NoteMarkdownFlags{System: n.System, Internal: n.Internal, Resolvable: n.Resolvable, Resolved: n.Resolved}
	return toolutil.NewNoteMarkdown(n.ID, n.Body, toolutil.NoteOutput(n).AuthorUsername(), n.CreatedAt, flags, "")
}

func init() {
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
	toolutil.RegisterMarkdown(FormatCreateMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
}
