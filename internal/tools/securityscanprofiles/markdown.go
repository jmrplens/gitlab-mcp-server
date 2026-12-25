// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityscanprofiles

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatMutationMarkdown renders an attach or detach confirmation as the card
// of one result: what GitLab did, the profile it did it with, and the targets
// the request named.
func FormatMutationMarkdown(out MutationOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Security Scan Profile")
	// The status and the message are this server's own words, and they are
	// written through the card's row escaper like any other value: a row is
	// where they land, and the row decides the containment, not the author.
	c.Field("Result", out.Message)
	c.Field("Status", out.Status)
	// Echoed from the caller's own argument.
	c.Code("Profile", out.SecurityScanProfileID)
	c.Field("Projects", joinInts(out.ProjectIDs))
	c.Field("Groups", joinInts(out.GroupIDs))
	c.End(
		toolutil.HintAction(actionListProjectStatuses, "see which scan profiles a project carries now"),
		toolutil.HintAction(actionVulnList, "read the vulnerabilities a scan found"),
	)
	return b.String()
}

// FormatListProjectStatusesMarkdown renders per-project scan profile statuses
// as a Markdown table: a collection of objects that share columns. The profile
// ID is a column because it is what the detach action takes, and the list used
// to be the only place a reader could have found it.
func FormatListProjectStatusesMarkdown(out ListProjectStatusesOutput) string {
	if len(out.Statuses) == 0 {
		return toolutil.EmptyMessage("scan profile statuses")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Scan Profile Statuses: "+out.ProjectFullPath, len(out.Statuses), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Scan Type", "Profile", "Status", "Last Scan", "Job", "Failed in a Row", "Triggers"))
	for _, s := range out.Statuses {
		job := ""
		if s.BuildID != 0 {
			job = strconv.FormatInt(s.BuildID, 10)
		}
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdCodeSpanCell(s.ScanProfile.ID),
			toolutil.EscapeMdTableCell(s.ScanProfile.ScanType),
			toolutil.EscapeMdTableCell(s.ScanProfile.Name),
			toolutil.EscapeMdTableCell(s.Status),
			toolutil.FormatTime(s.LastScanAt),
			job,
			strconv.Itoa(s.ConsecutiveFailureCount),
			toolutil.EscapeMdTableCell(strings.Join(s.ScanProfile.Triggers, ", ")),
		))
	}
	writeTriggerSettings(&b, out.Statuses)
	// The table carries no link, so the footer carries no instruction to keep
	// the links of a table that has none.
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionAttach, "attach a scan profile to more projects or groups"),
		toolutil.HintAction(actionDetach, "detach one, naming the profile ID above"),
	)
	return b.String()
}

// writeTriggerSettings renders what each trigger of the listed profiles is
// configured to do as a second table, a row for each trigger a profile sets
// something on, and nothing when none does, as on every GitLab before 19.7.
func writeTriggerSettings(b *strings.Builder, statuses []ScanProfileStatus) {
	var rows strings.Builder
	for _, s := range statuses {
		for _, trigger := range s.ScanProfile.TriggerSettings {
			if len(trigger.Configuration) == 0 {
				continue
			}
			rows.WriteString(toolutil.MarkdownTableRow(
				toolutil.MdCodeSpanCell(s.ScanProfile.ID),
				toolutil.EscapeMdTableCell(s.ScanProfile.Name),
				toolutil.EscapeMdTableCell(trigger.TriggerType),
				settingsCell(trigger.Configuration),
			))
		}
	}
	if rows.Len() == 0 {
		return
	}
	b.WriteString("\n### Trigger Settings\n\n")
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Profile", "Trigger", "Settings"))
	b.WriteString(rows.String())
}

// settingsCell renders a trigger's settings under GitLab's own names, in name
// order so the text is the same on every call.
func settingsCell(configuration map[string]any) string {
	entries := make([]string, 0, len(configuration))
	for _, name := range slices.Sorted(maps.Keys(configuration)) {
		entries = append(entries, toolutil.EscapeMdTableCell(name+": "+settingText(configuration[name])))
	}
	return strings.Join(entries, " / ")
}

// settingText is one setting's value as text: a string as it is, a list as its
// entries, and a number in full, where printing the decoded float would put a
// large one in exponent form.
func settingText(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case []any:
		entries := make([]string, len(v))
		for i, entry := range v {
			entries[i] = settingText(entry)
		}
		return strings.Join(entries, ", ")
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

// joinInts renders a slice of int64 IDs as a comma-separated string.
func joinInts(ids []int64) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	return strings.Join(parts, ", ")
}

func init() {
	toolutil.RegisterMarkdown(FormatMutationMarkdown)
	toolutil.RegisterMarkdown(FormatListProjectStatusesMarkdown)
}
