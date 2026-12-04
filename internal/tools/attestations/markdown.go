// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package attestations

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatOutputMarkdown renders a single attestation as the card of one
// object: the identity and status rows, the predicate it carries, the subject
// it is about, and the two timestamps in the display form.
func FormatOutputMarkdown(o Output) string {
	if o.ID == 0 {
		return ""
	}
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Attestation #%d (IID %d)", o.ID, o.IID))
	c.Int("Project ID", o.ProjectID)
	c.Int("Build ID", o.BuildID)
	c.Field("Status", o.Status)
	c.Field("Predicate Kind", o.PredicateKind)
	// The predicate type is a URI the attestation's producer chose, such as
	// https://slsa.dev/provenance/v1, not a set GitLab constrains.
	c.Field("Predicate Type", o.PredicateType)
	c.Code("Subject Digest", o.SubjectDigest)
	c.Link("Download URL", o.DownloadURL, o.DownloadURL)
	c.Time("Created", o.CreatedAt)
	c.Time("Expires", o.ExpireAt)
	c.End(
		"Use `attestation.download` to download this attestation's content",
		"Use `attestation.list` to view all attestations for the project",
	)
	return b.String()
}

// FormatListMarkdown renders one page of attestations as a Markdown table,
// with the total in the heading and the page before the next steps when the
// page is not the whole list.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Attestations) == 0 {
		return toolutil.EmptyMessage("attestations")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Attestations", len(out.Attestations), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "IID", "Build", "Status", "Predicate Kind", "Created"))
	for _, a := range out.Attestations {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(a.ID, 10),
			strconv.FormatInt(a.IID, 10),
			strconv.FormatInt(a.BuildID, 10),
			toolutil.EscapeMdTableCell(a.Status),
			toolutil.EscapeMdTableCell(a.PredicateKind),
			toolutil.FormatTime(a.CreatedAt),
		))
	}
	// The table carries no link, so the footer carries no instruction to keep
	// the links of a table that has none.
	toolutil.WriteListFooter(&b, out.Pagination, false,
		"Use `attestation.download` with an IID from the table to fetch one attestation's bundle")
	return b.String()
}

// FormatDownloadMarkdown renders a download result as the card of one object:
// how large the content is and where the bytes themselves are.
func FormatDownloadMarkdown(o DownloadOutput) string {
	if o.AttestationIID == 0 {
		return ""
	}
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Attestation Download (IID %d)", o.AttestationIID))
	c.Field("Size", fmt.Sprintf("%d bytes", o.Size))
	c.Markdown("Content", "Base64-encoded in the `content_base64` field")
	c.End("Use `attestation.list` to view all attestations for the project")
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatDownloadMarkdown)
	toolutil.RegisterMarkdown(FormatSigningCertificateListMarkdown)
}
