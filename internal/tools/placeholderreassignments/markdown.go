// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package placeholderreassignments

import (
	"fmt"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatDownloadMarkdown renders the downloaded CSV file as a card with the
// file in a fence, which no backtick run in the CSV can close: its rows are
// usernames and names the import brought in.
func FormatDownloadMarkdown(out DownloadOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Placeholder Reassignments")
	c.Field("Group", out.GroupID)
	c.Field("Size", fmt.Sprintf("%d bytes", out.SizeBytes))
	c.Fence("CSV", "csv", out.CSV)
	c.End(toolutil.HintAction(actionUpload, "upload the file filled in to reassign the placeholders"))
	return b.String()
}

// FormatUploadMarkdown renders GitLab's acknowledgement of an upload.
func FormatUploadMarkdown(out UploadOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Placeholder Reassignments Uploaded")
	c.Field("Group", out.GroupID)
	c.Field("Message", out.Message)
	c.Note("GitLab processes the file asynchronously. It asks each target user to accept unless that confirmation is bypassed, and a reassignment cannot be undone.")
	c.End(toolutil.HintAction(actionDownload, "see which placeholders are still pending"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatDownloadMarkdown)
	toolutil.RegisterMarkdown(FormatUploadMarkdown)
}
