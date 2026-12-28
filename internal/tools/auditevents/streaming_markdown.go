// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package auditevents

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// scopeHint is the hint for the scope a destination is of, which its global ID
// tells. Both are written whole at the call, so that the audit of the action
// IDs reads each one.
func scopeHint(gid, group, instance string) string {
	if strings.Contains(gid, streamInstanceDestinationType) {
		return instance
	}
	return group
}

// target is where a destination sends the events, in the one value that tells
// two of a category apart.
func (d StreamDestination) target() string {
	switch d.Category {
	case streamCategoryAWS:
		return d.BucketName
	case streamCategoryGCP:
		return d.GoogleProjectID
	default:
		return d.URL
	}
}

// namespaceFilterCount says how many namespaces a destination is limited to,
// or that GitLab did not answer it.
func (d StreamDestination) namespaceFilterCount() string {
	if d.NamespaceFiltersUnknown {
		return "not answered"
	}
	return strconv.Itoa(len(d.NamespaceFilters))
}

// writeStreamDestination writes what every card of a destination shows. The
// addresses are code spans rather than links: a receiver is not a page to
// open, and part of its address may be hidden.
func writeStreamDestination(c *toolutil.Card, d StreamDestination) {
	c.Int("ID", d.ID)
	c.Code("Global ID", d.GID)
	if d.Group != nil {
		c.Code("Group", d.Group.FullPath)
	}
	c.Field("Category", d.Category)
	c.Bool("Active", d.Active)
	c.Code("URL", d.URL)
	c.Code("Access Key ID", d.AccessKeyID)
	c.Code("Bucket", d.BucketName)
	c.Code("Region", d.AWSRegion)
	c.Code("Google Cloud Project", d.GoogleProjectID)
	c.Code("Client Email", d.ClientEmail)
	c.Code("Log ID", d.LogID)
	c.Field("Only These Event Types", strings.Join(d.EventTypeFilters, ", "))
	c.Warn("GitLab did not answer the namespace filters", d.NamespaceFiltersUnknown)
	if len(d.Headers) > 0 {
		table := c.Table("Custom Headers", "Name", "Active", "Value Set")
		for _, header := range d.Headers {
			table.Row(toolutil.EscapeMdTableCell(header.Name), toolutil.BoolEmoji(header.Active), toolutil.BoolEmoji(header.ValueSet))
		}
	}
	if len(d.NamespaceFilters) > 0 {
		table := c.Table("Only These Namespaces", "Filter ID", "Namespace")
		for _, filter := range d.NamespaceFilters {
			table.Row(strconv.FormatInt(filter.ID, 10), toolutil.EscapeMdTableCell(filter.Namespace.FullPath))
		}
	}
}

// FormatStreamListMarkdown renders a page of destinations as a table. What
// tells a destination's settings apart is on it, and the rest is in the
// structured answer. An empty page says what it leaves open, when GitLab
// gives the same one to a caller who may not see the destinations.
func FormatStreamListMarkdown(out StreamListOutput) string {
	var b strings.Builder
	if len(out.Destinations) == 0 {
		b.WriteString(toolutil.EmptyMessage("audit event streaming destinations"))
		toolutil.WriteHints(&b, out.unseen)
		return b.String()
	}
	toolutil.WriteListHeading(&b, "Audit Event Streaming Destinations", len(out.Destinations), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Category", "Active", "Target", "Allowed Event Types", "Namespace Filters", "Custom Headers"))
	for _, d := range out.Destinations {
		// Not "all": a destination may have a denylist, which GitLab answers
		// nowhere.
		events := "no allowlist"
		if len(d.EventTypeFilters) > 0 {
			events = strconv.Itoa(len(d.EventTypeFilters))
		}
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(d.ID, 10),
			toolutil.EscapeMdTableCell(d.Name),
			toolutil.EscapeMdTableCell(d.Category),
			toolutil.BoolEmoji(d.Active),
			toolutil.EscapeMdTableCell(d.target()),
			events,
			d.namespaceFilterCount(),
			strconv.Itoa(len(d.Headers)),
		))
	}
	const change, add = "change one, or turn it off with active=false", "add another"
	gid := out.Destinations[0].GID
	toolutil.WriteGraphQLPagination(&b, out.Pagination, len(out.Destinations))
	toolutil.WriteHints(&b,
		toolutil.PartialPageHint(out.partial),
		scopeHint(gid, toolutil.HintAction(actionStreamUpdateGroup, change), toolutil.HintAction(actionStreamUpdateInstance, change)),
		scopeHint(gid, toolutil.HintAction(actionStreamCreateGroup, add), toolutil.HintAction(actionStreamCreateInstance, add)),
	)
	return b.String()
}

// FormatStreamDestinationMarkdown renders the destination an update left.
func FormatStreamDestinationMarkdown(out StreamDestinationOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Audit Event Streaming Destination: "+out.Destination.Name)
	writeStreamDestination(c, out.Destination)
	const purpose = "read every destination of this scope"
	c.End(scopeHint(out.Destination.GID, toolutil.HintAction(actionStreamListGroup, purpose), toolutil.HintAction(actionStreamListInstance, purpose)))
	return b.String()
}

// FormatStreamCreateMarkdown renders a new destination, with the token GitLab
// generated for it when it generated one.
func FormatStreamCreateMarkdown(out StreamCreateOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Audit Event Streaming Destination: "+out.Destination.Name)
	c.Secret("Secret Token", out.SecretToken)
	writeStreamDestination(c, out.Destination)
	const purpose = "change it, or turn it off with active=false"
	c.End(scopeHint(out.Destination.GID, toolutil.HintAction(actionStreamUpdateGroup, purpose), toolutil.HintAction(actionStreamUpdateInstance, purpose)))
	return b.String()
}

// FormatStreamEventFiltersMarkdown renders one list of event types of a
// destination as the call that added to it left it.
func FormatStreamEventFiltersMarkdown(out StreamEventFiltersOutput) string {
	title, meaning := "Allowed Event Types", "Only the events of these types are sent"
	if out.List == streamListDeny {
		title, meaning = "Denied Event Types", "The events of these types are never sent"
	}
	var b strings.Builder
	c := toolutil.NewCard(&b, title+" of Audit Event Streaming Destination "+strconv.FormatInt(out.DestinationID, 10))
	c.Code("Global ID", out.DestinationGID)
	c.Field(meaning, strings.Join(out.EventTypeFilters, ", "))
	const purpose = "read the destination with its other filters"
	c.End(scopeHint(out.DestinationGID, toolutil.HintAction(actionStreamListGroup, purpose), toolutil.HintAction(actionStreamListInstance, purpose)))
	return b.String()
}

// FormatStreamNamespaceFilterMarkdown renders a new namespace filter.
func FormatStreamNamespaceFilterMarkdown(out StreamNamespaceFilterOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Namespace Filter of Audit Event Streaming Destination "+strconv.FormatInt(out.DestinationID, 10))
	c.Int("Filter ID", out.Filter.ID)
	c.Code("Filter Global ID", out.Filter.GID)
	c.Code("Namespace", out.Filter.Namespace.FullPath)
	c.Code("Destination Global ID", out.DestinationGID)
	const purpose = "read the destination with every filter it has"
	c.End(scopeHint(out.DestinationGID, toolutil.HintAction(actionStreamListGroup, purpose), toolutil.HintAction(actionStreamListInstance, purpose)))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatStreamEventFiltersMarkdown)
	toolutil.RegisterMarkdown(FormatStreamNamespaceFilterMarkdown)
	toolutil.RegisterMarkdown(FormatStreamListMarkdown)
	toolutil.RegisterMarkdown(FormatStreamDestinationMarkdown)
	toolutil.RegisterMarkdown(FormatStreamCreateMarkdown)
}
