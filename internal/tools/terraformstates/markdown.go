// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package terraformstates

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The lock sentences the cards close with. A lock is taken under an ID the
// caller chooses, and released by that ID or, without one, whatever its ID
// is, which is how a stale lock is cleared.
//
// Each is one literal rather than two joined with a plus: a package-level
// declaration carries no coverage counter, so a mutation run files the
// arithmetic mutant on that plus as not covered, and no test can kill it,
// since subtracting one string from another does not compile.
const (
	hintLockState       = "Use `admin.terraform_state_lock` with a lock_id of your choosing to lock it"
	hintUnlockStaleLock = "Use `admin.terraform_state_unlock` to release its lock, with the lock_id it was taken under, or with none to clear a stale lock"
	hintUnlockThisLock  = "Use `admin.terraform_state_unlock` with this lock_id to release the lock"
	hintCheckUnlocked   = "Use `admin.terraform_state_get` to check that the state is no longer locked"
)

// FormatListMarkdown formats a page of Terraform states as markdown.
//
// The heading counts the states GitLab says the project holds, which is the
// connection's count, and says more are available when GitLab sent a next
// page without one; the cursor that asks for that page closes the table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.States) == 0 {
		return toolutil.EmptyMessage("Terraform states")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Terraform States", len(out.States), toolutil.PaginationOutput{
		TotalItems: int64(out.Count),
		HasMore:    out.Pagination.HasNextPage,
	})
	sb.WriteString(toolutil.MarkdownTableHeader("Name", "Latest Serial", "Updated", "Locked Since", "Deleted"))
	for _, s := range out.States {
		sb.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(s.Name),
			serialCell(s.LatestSerial),
			toolutil.FormatTime(s.UpdatedAt),
			lockedCell(s.LockedAt),
			deletedCell(s.DeletedAt),
		))
	}
	toolutil.WriteGraphQLPagination(&sb, toolutil.GraphQLPaginationOutput{
		HasNextPage: out.Pagination.HasNextPage,
		EndCursor:   out.Pagination.EndCursor,
	}, len(out.States))
	// The table carries no link, so the footer carries no instruction to keep
	// the links of a table that has none. The cursor line above is the page's
	// whole pagination, so the footer is handed none of its own.
	toolutil.WriteListFooter(&sb, toolutil.PaginationOutput{}, false,
		toolutil.PartialPageHint(out.partial),
		"Use `admin.terraform_state_get` to view details of a specific state")
	return sb.String()
}

// serialCell renders a state's latest serial, and says "no versions" for a
// zero: GitLab omits the serial for a state nothing has written yet, and a
// bare 0 reads as a version numbered zero.
func serialCell(serial uint64) string {
	if serial == 0 {
		return "no versions"
	}
	return strconv.FormatUint(serial, 10)
}

// lockedCell renders when a state was locked, and says "unlocked" for a state
// GitLab sent no lock time for, since a blank cell in a column about locks
// reads as a value nobody knows.
func lockedCell(lockedAt string) string {
	if lockedAt == "" {
		return "unlocked"
	}
	return toolutil.FormatTime(lockedAt)
}

// deletedCell renders when a state was deleted, and says "no" for a state
// GitLab sent no deletion time for. GitLab deletes a state in the background
// and keeps it readable until the worker removes it, for a grace period when
// delayed deletion is on, so a list can hold a deleted state, and without this
// column it would read as live.
func deletedCell(deletedAt string) string {
	if deletedAt == "" {
		return "no"
	}
	return toolutil.FormatTime(deletedAt)
}

// FormatStateMarkdown formats a single Terraform state as the card of one
// object. A state nothing has written to yet carries no latest version, so
// neither a serial, a download path nor the version's times, and says so once
// instead of showing labels with nothing after them; the version's times are
// what GitLab always sends for a version it has, so a version without a serial
// or a path is still not announced as missing. A lock and a pending deletion
// are written only while they hold.
func FormatStateMarkdown(s StateItem) string {
	var b strings.Builder
	// The state's name is chosen by whoever ran terraform against it, and the
	// download path is built around that name.
	c := toolutil.NewCard(&b, stateHeading(s.Name))
	// The serial is a uint64, so it is written through its own formatter
	// rather than through Card.Count, which takes an int64 and would need a
	// conversion that can misrepresent a large value. Zero is skipped for the
	// reason Count skips it: GitLab omits the serial for a state nothing has
	// written yet.
	if s.LatestSerial != 0 {
		c.Field("Latest Serial", strconv.FormatUint(s.LatestSerial, 10))
	}
	c.Code("Download Path", s.DownloadPath)
	c.Time("Latest Version Created", s.LatestVersionCreatedAt)
	c.Time("Latest Version Updated", s.LatestVersionUpdatedAt)
	userRow(c, "Latest Version Author", s.LatestVersionCreatedBy)
	c.Field("Latest Version Job", jobText(s.LatestVersionJob))
	c.Time("Created", s.CreatedAt)
	c.Time("Updated", s.UpdatedAt)
	c.Time("Locked", s.LockedAt)
	userRow(c, "Locked By", s.LockedBy)
	c.Time("Deleted", s.DeletedAt)
	c.Time("Permanent Deletion", s.PermanentDeletionAt)
	c.BoolPtr("Protection Rule", s.ProtectionRuleExists)
	writeVersions(c, s)
	unwritten := s.LatestSerial == 0 && strings.TrimSpace(s.DownloadPath) == "" && s.LatestVersionCreatedAt == ""
	if unwritten && s.versionsNulled == 0 && s.partial == "" {
		c.Note("GitLab has recorded no versions of this state.")
	}
	// GitLab deletes a state in the background: the delete marks it, and a
	// worker removes it later, so a read in between still answers.
	if s.DeletedAt != "" {
		c.Note("GitLab has deleted this state and removes it in the background; until then it can still be read.")
	}
	c.End(
		incompleteStateHint(s),
		hintLockState,
		hintUnlockStaleLock,
		"Use `admin.terraform_state_delete` to remove it",
	)
	return b.String()
}

// incompleteStateHint is what the card says of a state GitLab answered in
// part, by its own reason when it gave one and otherwise by the versions it
// answered null, and empty for a state answered whole.
func incompleteStateHint(s StateItem) string {
	if s.partial != "" {
		return toolutil.PartialObjectHint("this state", s.partial)
	}
	return toolutil.NullEntriesHint(toolutil.GraphQLNullEntries(getOperation, "the state's versions", s.versionsNulled))
}

// userRow writes a user a state names, linked, or nothing for none.
func userRow(c *toolutil.Card, label string, user *UserRef) {
	if user != nil {
		c.Link(label, "@"+user.Username, user.WebURL)
	}
}

// jobText is a job by its name and ID, or nothing for none.
func jobText(job *JobRef) string {
	if job == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprintf("%s #%d", job.Name, job.ID))
}

// writeVersions writes the page of versions a get answers with, and the cursor
// of the next one.
func writeVersions(c *toolutil.Card, s StateItem) {
	if len(s.Versions) == 0 {
		return
	}
	table := c.Table("Versions", "Serial", "Created", "Author", "Job")
	for _, version := range s.Versions {
		author := ""
		if version.CreatedBy != nil {
			author = toolutil.MdTitleLink("@"+version.CreatedBy.Username, version.CreatedBy.WebURL)
		}
		table.Row(
			strconv.FormatUint(version.Serial, 10),
			toolutil.FormatTime(version.CreatedAt),
			author,
			toolutil.EscapeMdTableCell(jobText(version.Job)),
		)
	}
	if page := s.VersionsPagination; page != nil && page.HasNextPage {
		c.Note("More versions follow: pass " + toolutil.MdCodeSpan(page.EndCursor) + " as versions_after.")
	}
}

// stateHeading names the card after the state when GitLab sent a name, and
// after the resource alone when it did not, so the heading never ends in a
// colon with nothing behind it.
func stateHeading(name string) string {
	if strings.TrimSpace(name) == "" {
		return "Terraform State"
	}
	return "Terraform State: " + name
}

// FormatLockMarkdown formats the lock GitLab took as the card of one object:
// the ID it is held under, its holder and when it was taken, which are what
// GitLab recorded, and the four other keys of the lock info as GitLab
// answered them back, each only when set.
func FormatLockMarkdown(out LockOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Terraform State Lock")
	c.Bool("Success", out.Success)
	c.Field("Message", out.Message)
	c.Code("Lock ID", out.LockID)
	c.Field("Holder", out.Who)
	c.Time("Created", out.Created)
	c.Field("Operation", out.Operation)
	c.Field("Info", out.Info)
	c.Field("Terraform Version", out.Version)
	c.Code("Path", out.Path)
	c.End(hintUnlockThisLock)
	return b.String()
}

// FormatUnlockMarkdown formats the release of a lock as the card of one
// object.
func FormatUnlockMarkdown(out UnlockOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Terraform State Unlock")
	c.Bool("Success", out.Success)
	c.Field("Message", out.Message)
	c.End(hintCheckUnlocked)
	return b.String()
}

// FormatStateFileMarkdown renders a downloaded state document as the card of
// one object. A Terraform state holds the values of every resource it
// manages, secrets among them, so the document travels in the structured
// output alone and the card says only what was downloaded.
func FormatStateFileMarkdown(out StateFileOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, stateHeading(out.Name))
	c.Field("Project", out.ProjectID)
	c.Field("Name", out.Name)
	if out.Serial != 0 {
		c.Field("Serial", strconv.FormatUint(out.Serial, 10))
	} else {
		c.Field("Version", "latest")
	}
	c.Field("Size", fmt.Sprintf("%d bytes", out.SizeBytes))
	switch {
	case out.SizeBytes == 0:
		c.Note("_The state holds no version yet, so GitLab answered no document._")
	case out.ContentBase64 != "":
		c.Note("_The document is not UTF-8 text; it is base64-encoded in the structured output's content_base64._")
	default:
		c.Note("_The state document is in the structured output's content. It can hold the secrets of the resources it manages._")
	}
	c.End(toolutil.HintAction(actionTerraformStateGet, "read the state's lock and latest serial"))
	return b.String()
}

// FormatWriteMarkdown renders the outcome of a state write as the card of one
// object.
func FormatWriteMarkdown(out WriteOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Terraform State Write")
	c.Bool("Success", out.Success)
	c.Field("Message", out.Message)
	c.End(toolutil.HintAction(actionTerraformStateDownload, "download the version just written"))
	return b.String()
}

// FormatProtectionRuleMarkdown renders one protection rule as the card of one
// object.
func FormatProtectionRuleMarkdown(out ProtectionRuleOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Terraform State Protection Rule #%d", out.ID))
	c.Int("ID", out.ID)
	c.Int("Project ID", out.ProjectID)
	c.Field("State Name", out.StateName)
	c.Field("Minimum Access Level For Write", out.MinimumAccessLevelForWrite)
	c.Field("Allowed From", out.AllowedFrom)
	c.End(toolutil.HintAction(actionProtectionRuleList, "see the project's other protection rules"))
	return b.String()
}

// FormatProtectionRuleListMarkdown renders a project's protection rules as a
// table.
func FormatProtectionRuleListMarkdown(out ProtectionRuleListOutput) string {
	if len(out.Rules) == 0 {
		return toolutil.EmptyMessage("Terraform state protection rules")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Terraform State Protection Rules", len(out.Rules), toolutil.PaginationOutput{})
	sb.WriteString(toolutil.MarkdownTableHeader("ID", "State Name", "Minimum Access Level For Write", "Allowed From"))
	for _, r := range out.Rules {
		sb.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(r.ID, 10),
			toolutil.EscapeMdTableCell(r.StateName),
			toolutil.EscapeMdTableCell(r.MinimumAccessLevelForWrite),
			toolutil.EscapeMdTableCell(r.AllowedFrom),
		))
	}
	toolutil.WriteListFooter(&sb, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionProtectionRuleUpdate, "change a rule by its ID"))
	return sb.String()
}

// FormatProtectionRuleDeleteMarkdown renders the outcome of a rule delete as
// the card of one object.
func FormatProtectionRuleDeleteMarkdown(out ProtectionRuleDeleteOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Terraform State Protection Rule Delete")
	c.Bool("Success", out.Success)
	c.Field("Message", out.Message)
	c.End(toolutil.HintAction(actionProtectionRuleList, "check the rules the project still holds"))
	return b.String()
}

// The action IDs the cards and tables of the state file and protection rule
// actions point to.
const (
	actionTerraformStateGet      = "admin.terraform_state_get"
	actionTerraformStateDownload = "admin.terraform_state_download"
	actionProtectionRuleList     = "admin.terraform_state_protection_rule_list"
	actionProtectionRuleUpdate   = "admin.terraform_state_protection_rule_update"
)

func init() {
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatStateMarkdown)
	toolutil.RegisterMarkdown(FormatLockMarkdown)
	toolutil.RegisterMarkdown(FormatUnlockMarkdown)
	toolutil.RegisterMarkdown(FormatStateFileMarkdown)
	toolutil.RegisterMarkdown(FormatWriteMarkdown)
	toolutil.RegisterMarkdown(FormatProtectionRuleMarkdown)
	toolutil.RegisterMarkdown(FormatProtectionRuleListMarkdown)
	toolutil.RegisterMarkdown(FormatProtectionRuleDeleteMarkdown)
}
