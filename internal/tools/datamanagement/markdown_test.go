// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the table and cards of the data management
// actions: what each shows, a record Geo does not verify, the empty page, and
// the escaping of the values GitLab authored.
package datamanagement

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestFormatListMarkdown_RowsAndEmptyPage holds the table to a row per
// record, with the checksum state of a verified one, and to the empty message.
func TestFormatListMarkdown_RowsAndEmptyPage(t *testing.T) {
	size := int64(2048)
	md := FormatListMarkdown(ListOutput{Records: []Record{
		{RecordIdentifier: "1", ModelClass: "Project", ChecksumInformation: &ChecksumInformation{ChecksumState: "succeeded"}},
		{RecordIdentifier: "MSAy", ModelClass: "Upload|x", FileSize: &size},
	}})
	if !strings.Contains(md, "| 1 | Project |  |  | succeeded |") || !strings.Contains(md, "| MSAy | Upload&#124;x |  | 2048 bytes |  |") || !strings.Contains(md, actionGet) {
		t.Errorf("markdown = %s", md)
	}
	if empty := FormatListMarkdown(ListOutput{}); empty != toolutil.EmptyMessage("records") {
		t.Errorf("empty = %q", empty)
	}
}

// TestFormatRecordMarkdown_ChecksumSection holds the record card to a
// checksum section only for a record Geo verifies.
func TestFormatRecordMarkdown_ChecksumSection(t *testing.T) {
	verified := FormatRecordMarkdown(Record{RecordIdentifier: "1", ModelClass: "Project", ChecksumInformation: &ChecksumInformation{Checksum: "abc", ChecksumState: "failed", ChecksumFailure: "mismatch"}})
	for _, want := range []string{"`1`", "Project", "**Checksum**", "`abc`", "failed", "mismatch", actionList} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(verified, want) {
				t.Errorf("verified card lacks %q:\n%s", want, verified)
			}
		})
	}
	if plain := FormatRecordMarkdown(Record{RecordIdentifier: "2", ModelClass: "Project"}); strings.Contains(plain, "State") {
		t.Errorf("unverified card shows a checksum section:\n%s", plain)
	}
}

// TestFormatRecordMarkdown_Links_AreClickable holds the links of a record to
// a table of their own, each page linked under the text GitLab gives it, and a
// record without links to no table.
func TestFormatRecordMarkdown_Links_AreClickable(t *testing.T) {
	md := FormatRecordMarkdown(Record{RecordIdentifier: "1", ModelClass: "Project", Links: []RecordLink{{Type: "view_model", Text: "View project", Link: "https://gitlab.example.com/g/p"}}})
	if !strings.Contains(md, "| view_model | [View project](https://gitlab.example.com/g/p) |") {
		t.Errorf("card lacks the link's row:\n%s", md)
	}
	if plain := FormatRecordMarkdown(Record{RecordIdentifier: "2", ModelClass: "Project"}); strings.Contains(plain, "Links") {
		t.Errorf("a card without links shows their table:\n%s", plain)
	}
}

// TestFormatChecksumMarkdown_ShowsGitLabsAnswer holds the recalculation card
// to the status and message GitLab answered.
func TestFormatChecksumMarkdown_ShowsGitLabsAnswer(t *testing.T) {
	md := FormatChecksumMarkdown(ChecksumOutput{Status: "success", Message: "No records matched the given identifiers."})
	if !strings.Contains(md, "success") || !strings.Contains(md, "No records matched") || !strings.Contains(md, actionList) {
		t.Errorf("markdown = %s", md)
	}
}
