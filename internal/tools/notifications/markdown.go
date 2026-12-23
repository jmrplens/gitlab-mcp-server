// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package notifications

import (
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatMarkdown formats notification settings as a Markdown CallToolResult.
func FormatMarkdown(out Output) *mcp.CallToolResult {
	return toolutil.ToolResultWithMarkdown(FormatMarkdownString(out))
}

// FormatMarkdownString renders notification settings as the card of one
// object: the level and the email, then the per-event flags as a section when
// the level is custom and GitLab sends them.
//
// The event flags used to be written as "- ✅ Close Issue", which reads as a
// list of enabled events rather than as fields of the settings object. Each is
// a field, so each is a row whose value is the flag.
func FormatMarkdownString(out Output) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Notification Settings")
	c.Field("Level", out.Level)
	c.Field("Email", out.NotificationEmail)
	if out.Events != nil {
		writeEventRows(c.Section("Custom Events"), *out.Events)
	}
	c.End(
		toolutil.HintAction(canonicalID(actionGlobalUpdate), "change the account-wide preferences"),
		toolutil.HintAction(canonicalID(actionProjectUpdate), "override them for one project"),
		toolutil.HintAction(canonicalID(actionGroupUpdate), "override them for one group"),
	)
	return b.String()
}

// writeEventRows writes one row per event flag. Every flag is written whatever
// its value: false is the answer "this event does not notify you", not an
// absence. The ones of [unmodeledEvents] tell the two apart, so one GitLab
// left unset writes no row.
func writeEventRows(c *toolutil.Card, events EventOutput) {
	c.Bool("Close Issue", events.CloseIssue)
	c.Bool("Close MR", events.CloseMergeRequest)
	c.Bool("Failed Pipeline", events.FailedPipeline)
	c.Bool("Fixed Pipeline", events.FixedPipeline)
	c.Bool("Issue Due", events.IssueDue)
	c.Bool("Merge MR", events.MergeMergeRequest)
	c.Bool("Merge When Pipeline Succeeds", events.MergeWhenPipelineSucceeds)
	c.Bool("Moved Project", events.MovedProject)
	c.Bool("New Issue", events.NewIssue)
	c.Bool("New MR", events.NewMergeRequest)
	c.Bool("New Epic", events.NewEpic)
	c.Bool("New Note", events.NewNote)
	c.Bool("Push to MR", events.PushToMergeRequest)
	c.Bool("Reassign Issue", events.ReassignIssue)
	c.Bool("Reassign MR", events.ReassignMergeRequest)
	c.Bool("Reopen Issue", events.ReopenIssue)
	c.Bool("Reopen MR", events.ReopenMergeRequest)
	c.Bool("Success Pipeline", events.SuccessPipeline)
	c.BoolPtr("Approver", events.Approver)
	c.BoolPtr("Change MR Reviewer", events.ChangeReviewerMergeRequest)
	c.BoolPtr("New Release", events.NewRelease)
	c.BoolPtr("Service Account Failed Pipeline", events.ServiceAccountFailedPipeline)
	c.BoolPtr("Service Account Fixed Pipeline", events.ServiceAccountFixedPipeline)
	c.BoolPtr("Service Account Success Pipeline", events.ServiceAccountSuccessPipeline)
}

func init() {
	toolutil.RegisterMarkdown(FormatMarkdownString)
}
