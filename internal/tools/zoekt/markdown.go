// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package zoekt

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The action IDs the cards and tables below point to.
const (
	actionNodeList          = "admin.zoekt_node_list"
	actionNodeNamespaceList = "admin.zoekt_node_namespace_list"
	actionNamespaceUpdate   = "admin.zoekt_namespace_update"
)

// FormatNodeListMarkdown renders the Zoekt nodes as a table. The two base
// URLs are the node's own addresses, shown as text rather than links: they
// are reachable from GitLab's network, which is seldom the reader's.
func FormatNodeListMarkdown(out NodeListOutput) string {
	if len(out.Nodes) == 0 {
		return toolutil.EmptyMessage("Zoekt nodes")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Zoekt Nodes", len(out.Nodes), toolutil.PaginationOutput{})
	sb.WriteString(toolutil.MarkdownTableHeader("ID", "Index Base URL", "Search Base URL"))
	for _, n := range out.Nodes {
		sb.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(n.ID, 10),
			toolutil.EscapeMdTableCell(n.IndexBaseURL),
			toolutil.EscapeMdTableCell(n.SearchBaseURL),
		))
	}
	toolutil.WriteListFooter(&sb, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionNodeNamespaceList, "see the namespaces one node indexes"))
	return sb.String()
}

// FormatIndexedNamespaceListMarkdown renders the namespaces a node indexes as
// a table.
func FormatIndexedNamespaceListMarkdown(out IndexedNamespaceListOutput) string {
	if len(out.Namespaces) == 0 {
		return toolutil.EmptyMessage("indexed namespaces")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Zoekt Indexed Namespaces", len(out.Namespaces), toolutil.PaginationOutput{})
	sb.WriteString(toolutil.MarkdownTableHeader("ID", "Namespace ID", "Node ID", "Replicas Override"))
	for _, n := range out.Namespaces {
		sb.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(n.ID, 10),
			strconv.FormatInt(n.NamespaceID, 10),
			optionalInt(n.ZoektNodeID),
			optionalInt(n.NumberOfReplicasOverride),
		))
	}
	toolutil.WriteListFooter(&sb, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionNamespaceUpdate, "override one namespace's replica count"))
	return sb.String()
}

// FormatIndexedNamespaceMarkdown renders one namespace enabled for exact code
// search as the card of one object.
func FormatIndexedNamespaceMarkdown(n IndexedNamespace) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Zoekt Enabled Namespace "+strconv.FormatInt(n.NamespaceID, 10))
	c.Int("ID", n.ID)
	c.Int("Namespace ID", n.NamespaceID)
	c.Field("Node ID", optionalInt(n.ZoektNodeID))
	c.FieldOr("Replicas Override", optionalInt(n.NumberOfReplicasOverride), "none")
	c.End(toolutil.HintAction(actionNodeList, "see the Zoekt nodes"))
	return b.String()
}

// FormatProjectIndexMarkdown renders the job GitLab queued to index a
// project as the card of one object.
func FormatProjectIndexMarkdown(out ProjectIndexOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Zoekt Project Indexing Queued")
	c.Code("Job ID", out.JobID)
	c.End()
	return b.String()
}

// optionalInt renders a number GitLab may send as null, and nothing for null.
func optionalInt(v *int64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatInt(*v, 10)
}

func init() {
	toolutil.RegisterMarkdown(FormatNodeListMarkdown)
	toolutil.RegisterMarkdown(FormatIndexedNamespaceListMarkdown)
	toolutil.RegisterMarkdown(FormatIndexedNamespaceMarkdown)
	toolutil.RegisterMarkdown(FormatProjectIndexMarkdown)
}
