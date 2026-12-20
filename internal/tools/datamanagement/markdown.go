// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package datamanagement

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The action IDs the cards and tables below point to.
const (
	actionGet  = "admin.data_management_get"
	actionList = "admin.data_management_list"
)

// FormatListMarkdown renders one page of a model's records as a table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Records) == 0 {
		return toolutil.EmptyMessage("records")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Data Management Records", len(out.Records), out.Pagination)
	sb.WriteString(toolutil.MarkdownTableHeader("Identifier", "Model", "Created", "File Size", "Checksum State"))
	for _, r := range out.Records {
		sb.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(r.RecordIdentifier.String()),
			toolutil.EscapeMdTableCell(r.ModelClass),
			toolutil.FormatTime(r.CreatedAt),
			fileSizeCell(r.FileSize),
			toolutil.EscapeMdTableCell(checksumState(r.ChecksumInformation)),
		))
	}
	toolutil.WriteListFooter(&sb, out.Pagination, false,
		toolutil.HintAction(actionGet, "read one record with its checksum information"))
	return sb.String()
}

// FormatRecordMarkdown renders one record as the card of one object.
func FormatRecordMarkdown(r Record) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Data Management Record "+r.RecordIdentifier.String())
	c.Code("Identifier", r.RecordIdentifier.String())
	c.Field("Model", r.ModelClass)
	c.Time("Created At", r.CreatedAt)
	c.Field("File Size", fileSizeCell(r.FileSize))
	if info := r.ChecksumInformation; info != nil {
		checksum := c.Sub("Checksum")
		checksum.Code("Checksum", info.Checksum)
		checksum.Field("State", info.ChecksumState)
		checksum.Time("Last Checksum", info.LastChecksum)
		checksum.Count("Retry Count", info.ChecksumRetryCount)
		checksum.Time("Retry At", info.ChecksumRetryAt)
		checksum.Text("Failure", info.ChecksumFailure)
	}
	if len(r.Links) > 0 {
		links := c.Table("Links", "Type", "Page")
		for _, l := range r.Links {
			links.Row(toolutil.EscapeMdTableCell(l.Type), toolutil.MdTitleLink(l.Text, l.Link))
		}
	}
	c.End(toolutil.HintAction(actionList, "see the model's other records"))
	return b.String()
}

// FormatChecksumMarkdown renders GitLab's answer to a model-wide checksum
// recalculation as the card of one object.
func FormatChecksumMarkdown(out ChecksumOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Checksum Recalculation")
	c.Field("Status", out.Status)
	c.Text("Message", out.Message)
	c.End(toolutil.HintAction(actionList, "follow the records' checksum state"))
	return b.String()
}

// fileSizeCell renders a record's size, and nothing for a model GitLab
// stores no size for.
func fileSizeCell(size *int64) string {
	if size == nil {
		return ""
	}
	return strconv.FormatInt(*size, 10) + " bytes"
}

// checksumState is a record's checksum state, empty while Geo does not verify
// its model.
func checksumState(info *ChecksumInformation) string {
	if info == nil {
		return ""
	}
	return info.ChecksumState
}

func init() {
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatRecordMarkdown)
	toolutil.RegisterMarkdown(FormatChecksumMarkdown)
}
