// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package instancesshcerts

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The action IDs the cards and tables below point to.
const (
	actionList   = "admin.ssh_cert_list"
	actionCreate = "admin.ssh_cert_create"
	actionDelete = "admin.ssh_cert_delete"
)

// keyHead is how many characters of a public key a card shows: enough to
// tell two keys apart, while the whole key stays in the structured result.
const keyHead = 57

// FormatOutputMarkdown renders one instance SSH certificate as the card of
// one object.
func FormatOutputMarkdown(o Output) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Instance SSH Certificate #%d", o.ID))
	c.Int("ID", o.ID)
	c.Field("Title", o.Title)
	c.Code("Key", truncateKey(o.Key))
	c.Code("Fingerprint", o.Fingerprint)
	c.Time("Created", o.CreatedAt)
	c.End(
		toolutil.HintAction(actionDelete, "stop trusting this certificate authority"),
		toolutil.HintAction(actionList, "see the instance's other certificate authorities"),
	)
	return b.String()
}

// FormatListMarkdown renders one page of the instance's certificates as a
// table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Certificates) == 0 {
		return toolutil.EmptyMessage("instance SSH certificates")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Instance SSH Certificates", len(out.Certificates), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Title", "Fingerprint", "Created"))
	for _, c := range out.Certificates {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(c.ID, 10),
			toolutil.EscapeMdTableCell(c.Title),
			toolutil.EscapeMdTableCell(c.Fingerprint),
			toolutil.FormatTime(c.CreatedAt),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionCreate, "trust another certificate authority"),
	)
	return b.String()
}

// truncateKey shortens a public key to the head a reader recognizes it by.
func truncateKey(key string) string {
	if len(key) > keyHead+3 {
		return key[:keyHead] + "..."
	}
	return key
}

func init() {
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
}
