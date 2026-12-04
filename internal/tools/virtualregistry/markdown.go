// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The hints every kind of registry's card or listing ends with, and the
// labels more than one card and table write.
const (
	hintMoveUpstream        = "move an upstream to another place by its registry upstream ID"
	hintRenameRegistry      = "rename the registry or change its description"
	hintReadRegistry        = "read one registry with its upstreams in priority order"
	labelGroupID            = "Group ID"
	labelRegistryUpstreamID = "Registry upstream ID"
	labelRegistryID         = "Registry ID"
)

// The words a formatter fills in for one kind of registry: its title, and
// the hints a registry's card and a listing end with, each written with the
// canonical ID it names.
type registryKind struct {
	title     string
	resource  string
	cardHints []string
	listHints []string
}

// The three kinds of registry as the formatters name them. npm has no
// listing of a registry's upstreams, so its card offers none.
var (
	containerKind = registryKind{
		title: "Container Virtual Registry", resource: "container virtual registries",
		cardHints: []string{
			toolutil.HintAction(actionContainerRegistryUpstreamList, "read the registry's upstreams in priority order"),
			toolutil.HintAction(actionContainerRegistryUpstreamMove, hintMoveUpstream),
			toolutil.HintAction(actionContainerRegistryUpdate, hintRenameRegistry),
		},
		listHints: []string{
			toolutil.HintAction(actionContainerRegistryGet, hintReadRegistry),
			toolutil.HintAction(actionContainerRegistryCreate, "create another container virtual registry"),
		},
	}
	mavenKind = registryKind{
		title: "Maven Virtual Registry", resource: "Maven virtual registries",
		cardHints: []string{
			toolutil.HintAction(actionMavenRegistryUpstreamList, "read the registry's upstreams in priority order"),
			toolutil.HintAction(actionMavenRegistryUpstreamMove, hintMoveUpstream),
			toolutil.HintAction(actionMavenRegistryUpdate, hintRenameRegistry),
		},
		listHints: []string{
			toolutil.HintAction(actionMavenRegistryGet, hintReadRegistry),
			toolutil.HintAction(actionMavenRegistryCreate, "create another Maven virtual registry"),
		},
	}
	npmKind = registryKind{
		title: "npm Virtual Registry", resource: "npm virtual registries",
		cardHints: []string{
			toolutil.HintAction(actionNpmRegistryUpstreamMove, hintMoveUpstream),
			toolutil.HintAction(actionNpmRegistryUpdate, hintRenameRegistry),
		},
		listHints: []string{
			toolutil.HintAction(actionNpmRegistryGet, hintReadRegistry),
			toolutil.HintAction(actionNpmRegistryCreate, "create another npm virtual registry"),
		},
	}
)

// FormatContainerRegistryMarkdown renders one container virtual registry.
func FormatContainerRegistryMarkdown(out ContainerRegistryOutput) string {
	return formatRegistry(containerKind, out.RegistryFields, linkRows(out.RegistryUpstreams))
}

// FormatMavenRegistryMarkdown renders one Maven virtual registry.
func FormatMavenRegistryMarkdown(out MavenRegistryOutput) string {
	return formatRegistry(mavenKind, out.RegistryFields, mavenLinkRows(out.RegistryUpstreams))
}

// FormatNpmRegistryMarkdown renders one npm virtual registry.
func FormatNpmRegistryMarkdown(out NpmRegistryOutput) string {
	return formatRegistry(npmKind, out.RegistryFields, linkRows(out.RegistryUpstreams))
}

// FormatContainerRegistryListMarkdown renders a group's container virtual
// registries.
func FormatContainerRegistryListMarkdown(out ContainerRegistryListOutput) string {
	rows := make([]RegistryFields, 0, len(out.Registries))
	for _, r := range out.Registries {
		rows = append(rows, r.RegistryFields)
	}
	return formatRegistryList(containerKind, rows)
}

// FormatMavenRegistryListMarkdown renders a group's Maven virtual registries.
func FormatMavenRegistryListMarkdown(out MavenRegistryListOutput) string {
	rows := make([]RegistryFields, 0, len(out.Registries))
	for _, r := range out.Registries {
		rows = append(rows, r.RegistryFields)
	}
	return formatRegistryList(mavenKind, rows)
}

// FormatNpmRegistryListMarkdown renders a group's npm virtual registries.
func FormatNpmRegistryListMarkdown(out NpmRegistryListOutput) string {
	rows := make([]RegistryFields, 0, len(out.Registries))
	for _, r := range out.Registries {
		rows = append(rows, r.RegistryFields)
	}
	return formatRegistryList(npmKind, rows)
}

// formatRegistry renders a registry as a card, its upstreams' places as a
// table in priority order.
func formatRegistry(kind registryKind, r RegistryFields, links [][]string) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, kind.title+": "+r.Name)
	c.Int("ID", r.ID)
	c.Int(labelGroupID, r.GroupID)
	c.Text("Description", r.Description)
	c.Time("Created", r.CreatedAt)
	c.Time("Updated", r.UpdatedAt)
	if len(links) > 0 {
		table := c.Table("Upstreams", "Position", labelRegistryUpstreamID, "Upstream")
		for _, row := range links {
			table.Row(row...)
		}
	}
	c.End(kind.cardHints...)
	return b.String()
}

// linkRows writes the places of container or npm upstreams as table rows.
func linkRows(links []UpstreamLink) [][]string {
	rows := make([][]string, 0, len(links))
	for _, l := range links {
		rows = append(rows, []string{strconv.FormatInt(l.Position, 10), strconv.FormatInt(l.ID, 10), "upstream " + strconv.FormatInt(l.UpstreamID, 10)})
	}
	return rows
}

// mavenLinkRows writes the places of Maven upstreams as table rows, a local
// upstream named as one.
func mavenLinkRows(links []MavenUpstreamLink) [][]string {
	rows := make([][]string, 0, len(links))
	for _, l := range links {
		rows = append(rows, []string{strconv.FormatInt(l.Position, 10), strconv.FormatInt(l.ID, 10), mavenLinkTarget(l)})
	}
	return rows
}

// mavenLinkTarget names the upstream a Maven place holds: a local one by its
// local upstream ID, a remote one by its upstream ID.
func mavenLinkTarget(l MavenUpstreamLink) string {
	if l.LocalUpstreamID != nil {
		return "local upstream " + strconv.FormatInt(*l.LocalUpstreamID, 10)
	}
	return "upstream " + strconv.FormatInt(l.UpstreamID, 10)
}

// formatRegistryList renders a group's registries of one kind as a table.
// GitLab answers the whole list, so there is no page to say.
func formatRegistryList(kind registryKind, rows []RegistryFields) string {
	if len(rows) == 0 {
		return toolutil.EmptyMessage(kind.resource)
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, kind.title+" List", len(rows), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Description", "Created"))
	for _, r := range rows {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(r.ID, 10),
			toolutil.EscapeMdTableCell(r.Name),
			toolutil.EscapeMdTableCell(r.Description),
			toolutil.FormatTime(r.CreatedAt),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false, kind.listHints...)
	return b.String()
}

// FormatContainerUpstreamMarkdown renders one container upstream.
func FormatContainerUpstreamMarkdown(out ContainerUpstreamOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Container Upstream: "+out.Name)
	c.Int("ID", out.ID)
	c.Int(labelGroupID, out.GroupID)
	c.Code("URL", out.URL)
	c.Field("Username", out.Username)
	c.Int("Cache validity (hours)", out.CacheValidityHours)
	c.Text("Description", out.Description)
	c.Time("Created", out.CreatedAt)
	c.Time("Updated", out.UpdatedAt)
	writePlaces(c, upstreamPlaces(out.RegistryUpstream, out.RegistryUpstreams))
	c.End(
		toolutil.HintAction(actionContainerUpstreamTest, "test the upstream's connection"),
		toolutil.HintAction(actionContainerCacheEntryList, "list what the upstream's cache holds"),
		toolutil.HintAction(actionContainerUpstreamUpdate, "change its URL, credentials or cache validity"),
	)
	return b.String()
}

// FormatMavenUpstreamMarkdown renders one Maven upstream, remote or local.
func FormatMavenUpstreamMarkdown(out MavenUpstreamOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Maven Upstream: "+out.Name)
	c.Int("ID", out.ID)
	c.Int(labelGroupID, out.GroupID)
	c.Field("Type", out.UpstreamType)
	c.Code("URL", out.URL)
	c.Field("Username", out.Username)
	if out.LocalGroupID != nil {
		c.Int("Local group ID", *out.LocalGroupID)
	}
	if out.LocalProjectID != nil {
		c.Int("Local project ID", *out.LocalProjectID)
	}
	c.Int("Cache validity (hours)", out.CacheValidityHours)
	c.Int("Metadata cache validity (hours)", out.MetadataCacheValidityHours)
	c.Text("Description", out.Description)
	c.Time("Created", out.CreatedAt)
	c.Time("Updated", out.UpdatedAt)
	writePlaces(c, mavenPlaces(out.RegistryUpstream, out.RegistryUpstreams))
	if out.LocalGroupID != nil || out.LocalProjectID != nil {
		c.End(
			toolutil.HintAction(actionMavenLocalUpstreamUpdate, "rename it or change its cache validities"),
			toolutil.HintAction(actionMavenRegistryUpstreamAdd, "place it in another Maven registry by local_upstream_id"),
		)
		return b.String()
	}
	c.End(
		toolutil.HintAction(actionMavenUpstreamTestStored, "test the upstream's connection"),
		toolutil.HintAction(actionMavenCacheEntryList, "list what the upstream's cache holds"),
		toolutil.HintAction(actionMavenUpstreamUpdate, "change its URL, credentials or cache validities"),
	)
	return b.String()
}

// place is one registry an upstream is placed in, as a card table row.
type place struct {
	id, registryID, position int64
}

// upstreamPlaces gathers the place a container upstream was read through and
// the places it holds.
func upstreamPlaces(one *UpstreamLink, many []UpstreamLink) []place {
	var out []place
	if one != nil {
		out = append(out, place{id: one.ID, registryID: one.RegistryID, position: one.Position})
	}
	for _, l := range many {
		out = append(out, place{id: l.ID, registryID: l.RegistryID, position: l.Position})
	}
	return out
}

// mavenPlaces gathers the places of a Maven upstream.
func mavenPlaces(one *MavenUpstreamLink, many []MavenUpstreamLink) []place {
	var out []place
	if one != nil {
		out = append(out, place{id: one.ID, registryID: one.RegistryID, position: one.Position})
	}
	for _, l := range many {
		out = append(out, place{id: l.ID, registryID: l.RegistryID, position: l.Position})
	}
	return out
}

// writePlaces writes the registries an upstream is placed in.
func writePlaces(c *toolutil.Card, places []place) {
	if len(places) == 0 {
		return
	}
	table := c.Table("Registries", labelRegistryUpstreamID, labelRegistryID, "Position")
	for _, p := range places {
		registry := "-"
		if p.registryID > 0 {
			registry = strconv.FormatInt(p.registryID, 10)
		}
		table.Row(strconv.FormatInt(p.id, 10), registry, strconv.FormatInt(p.position, 10))
	}
}

// FormatContainerUpstreamListMarkdown renders a page of a group's container
// upstreams.
func FormatContainerUpstreamListMarkdown(out ContainerUpstreamListOutput) string {
	return formatContainerUpstreams(out.Upstreams, out.Pagination, "Container Upstreams")
}

// FormatContainerRegistryUpstreamListMarkdown renders a container registry's
// upstreams in priority order.
func FormatContainerRegistryUpstreamListMarkdown(out ContainerRegistryUpstreamListOutput) string {
	return formatContainerUpstreams(out.Upstreams, toolutil.PaginationOutput{}, "Container Registry Upstreams")
}

// formatContainerUpstreams renders container upstreams as a table, with the
// position each holds when they were read through a registry.
func formatContainerUpstreams(upstreams []ContainerUpstreamOutput, p toolutil.PaginationOutput, title string) string {
	if len(upstreams) == 0 {
		return toolutil.EmptyMessage("container upstreams")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, title, len(upstreams), p)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "URL", "Cache hours", "Position"))
	for _, u := range upstreams {
		position := "-"
		if u.RegistryUpstream != nil {
			position = strconv.FormatInt(u.RegistryUpstream.Position, 10)
		}
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(u.ID, 10),
			toolutil.EscapeMdTableCell(u.Name),
			toolutil.MdCodeSpanCell(u.URL),
			strconv.FormatInt(u.CacheValidityHours, 10),
			position,
		))
	}
	toolutil.WriteListFooter(&b, p, false,
		toolutil.HintAction(actionContainerUpstreamGet, "read one upstream with every place it holds"),
		toolutil.HintAction(actionContainerRegistryUpstreamAdd, "place an upstream in another registry"),
	)
	return b.String()
}

// FormatMavenUpstreamListMarkdown renders a page of a group's Maven
// upstreams.
func FormatMavenUpstreamListMarkdown(out MavenUpstreamListOutput) string {
	return formatMavenUpstreams(out.Upstreams, out.Pagination, "Maven Upstreams")
}

// FormatMavenRegistryUpstreamListMarkdown renders a Maven registry's
// upstreams in priority order.
func FormatMavenRegistryUpstreamListMarkdown(out MavenRegistryUpstreamListOutput) string {
	return formatMavenUpstreams(out.Upstreams, toolutil.PaginationOutput{}, "Maven Registry Upstreams")
}

// formatMavenUpstreams renders Maven upstreams as a table: a remote one by
// its URL, a local one by the group or project it serves.
func formatMavenUpstreams(upstreams []MavenUpstreamOutput, p toolutil.PaginationOutput, title string) string {
	if len(upstreams) == 0 {
		return toolutil.EmptyMessage("Maven upstreams")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, title, len(upstreams), p)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Type", "Source", "Cache hours", "Position"))
	for _, u := range upstreams {
		position := "-"
		if u.RegistryUpstream != nil {
			position = strconv.FormatInt(u.RegistryUpstream.Position, 10)
		}
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(u.ID, 10),
			toolutil.EscapeMdTableCell(u.Name),
			toolutil.EscapeMdTableCell(u.UpstreamType),
			mavenSource(u),
			strconv.FormatInt(u.CacheValidityHours, 10),
			position,
		))
	}
	toolutil.WriteListFooter(&b, p, false,
		toolutil.HintAction(actionMavenUpstreamGet, "read one remote upstream with every place it holds"),
		toolutil.HintAction(actionMavenLocalUpstreamGet, "read one local upstream with every place it holds"),
	)
	return b.String()
}

// mavenSource names where a Maven upstream takes its packages from in a table
// cell.
func mavenSource(u MavenUpstreamOutput) string {
	switch {
	case u.LocalProjectID != nil:
		return "project " + strconv.FormatInt(*u.LocalProjectID, 10)
	case u.LocalGroupID != nil:
		return "group " + strconv.FormatInt(*u.LocalGroupID, 10)
	default:
		return toolutil.MdCodeSpanCell(u.URL)
	}
}

// FormatContainerRegistryUpstreamMarkdown renders the place a container
// upstream took in a registry.
func FormatContainerRegistryUpstreamMarkdown(out ContainerRegistryUpstreamOutput) string {
	return formatLink(out.UpstreamLink, nil,
		toolutil.HintAction(actionContainerRegistryUpstreamMove, hintMovePurpose),
		toolutil.HintAction(actionContainerRegistryGet, hintRegistryPurpose),
	)
}

// FormatMavenRegistryUpstreamMarkdown renders the place a Maven upstream
// took in a registry.
func FormatMavenRegistryUpstreamMarkdown(out MavenRegistryUpstreamOutput) string {
	l := out.MavenUpstreamLink
	return formatLink(UpstreamLink{ID: l.ID, Position: l.Position, RegistryID: l.RegistryID, UpstreamID: l.UpstreamID}, l.LocalUpstreamID,
		toolutil.HintAction(actionMavenRegistryUpstreamMove, hintMovePurpose),
		toolutil.HintAction(actionMavenRegistryGet, hintRegistryPurpose),
	)
}

// FormatNpmRegistryUpstreamMarkdown renders the place an npm upstream took in
// a registry.
func FormatNpmRegistryUpstreamMarkdown(out NpmRegistryUpstreamOutput) string {
	return formatLink(out.UpstreamLink, nil,
		toolutil.HintAction(actionNpmRegistryUpstreamMove, hintMovePurpose),
		toolutil.HintAction(actionNpmRegistryGet, hintRegistryPurpose),
	)
}

// What the hints of a link's card offer.
const (
	hintMovePurpose     = "move the upstream to another place in the registry"
	hintRegistryPurpose = "read the registry with every upstream's place"
	hintDeletePurpose   = "delete one cached file by its ID"
	hintPurgePurpose    = "empty the whole cache"
)

// formatLink renders the link that places an upstream in a registry.
func formatLink(l UpstreamLink, localUpstreamID *int64, hints ...string) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Registry Upstream "+strconv.FormatInt(l.ID, 10))
	c.Int(labelRegistryUpstreamID, l.ID)
	c.Count(labelRegistryID, l.RegistryID)
	c.Count("Upstream ID", l.UpstreamID)
	if localUpstreamID != nil {
		c.Int("Local upstream ID", *localUpstreamID)
	}
	c.Int("Position", l.Position)
	c.End(hints...)
	return b.String()
}

// FormatContainerCacheEntryListMarkdown renders a page of a container
// upstream's cache entries.
func FormatContainerCacheEntryListMarkdown(out ContainerCacheEntryListOutput) string {
	rows := make([]PackageCacheEntryOutput, 0, len(out.CacheEntries))
	for _, e := range out.CacheEntries {
		rows = append(rows, PackageCacheEntryOutput{
			ID: e.ID, RelativePath: e.RelativePath, Size: e.Size, ContentType: e.ContentType,
			DownloadsCount: e.DownloadsCount, DownloadedAt: e.DownloadedAt,
		})
	}
	return formatCacheEntries(rows, out.Pagination, "Container Cache Entries",
		toolutil.HintAction(actionContainerCacheEntryDelete, hintDeletePurpose),
		toolutil.HintAction(actionContainerUpstreamPurgeCache, hintPurgePurpose),
	)
}

// FormatMavenCacheEntryListMarkdown renders a page of a Maven upstream's
// cache entries.
func FormatMavenCacheEntryListMarkdown(out MavenCacheEntryListOutput) string {
	return formatCacheEntries(out.CacheEntries, out.Pagination, "Maven Cache Entries",
		toolutil.HintAction(actionMavenCacheEntryDelete, hintDeletePurpose),
		toolutil.HintAction(actionMavenUpstreamPurgeCache, hintPurgePurpose),
	)
}

// FormatNpmCacheEntryListMarkdown renders a page of an npm upstream's cache
// entries.
func FormatNpmCacheEntryListMarkdown(out NpmCacheEntryListOutput) string {
	return formatCacheEntries(out.CacheEntries, out.Pagination, "npm Cache Entries",
		toolutil.HintAction(actionNpmCacheEntryDelete, hintDeletePurpose),
		toolutil.HintAction(actionNpmRegistryPurgeCache, hintPurgePurpose),
	)
}

// formatCacheEntries renders cache entries as a table, the ID as the code
// span the delete action takes.
func formatCacheEntries(entries []PackageCacheEntryOutput, p toolutil.PaginationOutput, title string, hints ...string) string {
	if len(entries) == 0 {
		return toolutil.EmptyMessage("cache entries")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, title, len(entries), p)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Relative path", "Size (bytes)", "Content type", "Downloads", "Last downloaded"))
	for _, e := range entries {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdCodeSpanCell(e.ID),
			toolutil.MdCodeSpanCell(e.RelativePath),
			strconv.FormatInt(e.Size, 10),
			toolutil.EscapeMdTableCell(e.ContentType),
			strconv.FormatInt(e.DownloadsCount, 10),
			toolutil.FormatTime(e.DownloadedAt),
		))
	}
	toolutil.WriteListFooter(&b, p, false, hints...)
	return b.String()
}

// FormatUpstreamTestMarkdown renders GitLab's verdict on an upstream's
// connection.
func FormatUpstreamTestMarkdown(out UpstreamTestOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Upstream Connection Test")
	c.Bool("Success", out.Success)
	c.Text("Result", out.Result)
	c.End()
	return b.String()
}

// FormatCleanupPolicyMarkdown renders a group's virtual registry cleanup
// policy.
func FormatCleanupPolicyMarkdown(out CleanupPolicyOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Virtual Registry Cleanup Policy")
	c.Int(labelGroupID, out.GroupID)
	c.Bool("Enabled", out.Enabled)
	c.Field("Status", out.Status)
	c.Int("Cadence (days)", out.Cadence)
	c.Int("Keep after last download (days)", out.KeepNDaysAfterDownload)
	c.Bool("Notify on success", out.NotifyOnSuccess)
	c.Bool("Notify on failure", out.NotifyOnFailure)
	c.Time("Next run", out.NextRunAt)
	c.Time("Last run", out.LastRunAt)
	c.Int("Last run deleted (bytes)", out.LastRunDeletedSize)
	c.Int("Last run deleted entries", out.LastRunDeletedEntriesCount)
	c.Text("Failure message", out.FailureMessage)
	c.Time("Created", out.CreatedAt)
	c.Time("Updated", out.UpdatedAt)
	c.End(
		toolutil.HintAction(actionCleanupPolicyUpdate, "change the cadence, retention or notifications, or disable it"),
	)
	return b.String()
}

// FormatMavenDownloadMarkdown renders what a Maven virtual registry answered
// a download with. The content is in the structured output alone.
func FormatMavenDownloadMarkdown(out MavenDownloadOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Maven Virtual Registry Download")
	c.Int(labelRegistryID, out.RegistryID)
	c.Code("Path", out.Path)
	c.Field("Content type", out.ContentType)
	c.Int("Size (bytes)", int64(out.SizeBytes))
	c.Note("The file is in the structured output's content_base64, base64-encoded.")
	c.End(
		toolutil.HintAction(actionMavenCacheEntryList, "list what the registry's upstreams have cached"),
	)
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatContainerRegistryMarkdown)             // ContainerRegistryOutput
	toolutil.RegisterMarkdown(FormatMavenRegistryMarkdown)                 // MavenRegistryOutput
	toolutil.RegisterMarkdown(FormatNpmRegistryMarkdown)                   // NpmRegistryOutput
	toolutil.RegisterMarkdown(FormatContainerRegistryListMarkdown)         // ContainerRegistryListOutput
	toolutil.RegisterMarkdown(FormatMavenRegistryListMarkdown)             // MavenRegistryListOutput
	toolutil.RegisterMarkdown(FormatNpmRegistryListMarkdown)               // NpmRegistryListOutput
	toolutil.RegisterMarkdown(FormatContainerUpstreamMarkdown)             // ContainerUpstreamOutput
	toolutil.RegisterMarkdown(FormatMavenUpstreamMarkdown)                 // MavenUpstreamOutput
	toolutil.RegisterMarkdown(FormatContainerUpstreamListMarkdown)         // ContainerUpstreamListOutput
	toolutil.RegisterMarkdown(FormatContainerRegistryUpstreamListMarkdown) // ContainerRegistryUpstreamListOutput
	toolutil.RegisterMarkdown(FormatMavenUpstreamListMarkdown)             // MavenUpstreamListOutput
	toolutil.RegisterMarkdown(FormatMavenRegistryUpstreamListMarkdown)     // MavenRegistryUpstreamListOutput
	toolutil.RegisterMarkdown(FormatContainerRegistryUpstreamMarkdown)     // ContainerRegistryUpstreamOutput
	toolutil.RegisterMarkdown(FormatMavenRegistryUpstreamMarkdown)         // MavenRegistryUpstreamOutput
	toolutil.RegisterMarkdown(FormatNpmRegistryUpstreamMarkdown)           // NpmRegistryUpstreamOutput
	toolutil.RegisterMarkdown(FormatContainerCacheEntryListMarkdown)       // ContainerCacheEntryListOutput
	toolutil.RegisterMarkdown(FormatMavenCacheEntryListMarkdown)           // MavenCacheEntryListOutput
	toolutil.RegisterMarkdown(FormatNpmCacheEntryListMarkdown)             // NpmCacheEntryListOutput
	toolutil.RegisterMarkdown(FormatUpstreamTestMarkdown)                  // UpstreamTestOutput
	toolutil.RegisterMarkdown(FormatCleanupPolicyMarkdown)                 // CleanupPolicyOutput
	toolutil.RegisterMarkdown(FormatMavenDownloadMarkdown)                 // MavenDownloadOutput
}
