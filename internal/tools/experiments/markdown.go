// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package experiments

import (
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The action IDs the table and the card point to.
const (
	actionAssignmentGet    = "admin.experiment_assignment_get"
	actionAssignmentDelete = "admin.experiment_assignment_delete"
)

// FormatListMarkdown renders the instance's experiments as a table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Experiments) == 0 {
		return toolutil.EmptyMessage("experiments")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Experiments", len(out.Experiments), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("Key", "Context", "State", "Group", "Milestone"))
	for _, e := range out.Experiments {
		var state, group, milestone string
		if e.CurrentStatus != nil {
			state = e.CurrentStatus.State
		}
		if e.Definition != nil {
			group, milestone = e.Definition.Group, e.Definition.Milestone
		}
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(e.Key),
			toolutil.EscapeMdTableCell(strings.Join(e.Context, ", ")),
			toolutil.EscapeMdTableCell(state),
			toolutil.EscapeMdTableCell(group),
			toolutil.EscapeMdTableCell(milestone),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionAssignmentGet, "read the variant one context is assigned"))
	return b.String()
}

// FormatAssignmentMarkdown renders an experiment's assignment as the card of
// one object.
func FormatAssignmentMarkdown(out AssignmentOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Experiment Assignment")
	c.Code("Experiment", out.Experiment)
	c.Field("Variant", out.Variant)
	c.Code("Context Key", out.ContextKey)
	c.Bool("Cached", out.Cached)
	c.End(toolutil.HintAction(actionAssignmentDelete, "return the context to the experiment's rollout"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatAssignmentMarkdown)
}
