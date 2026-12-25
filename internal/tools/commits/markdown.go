// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package commits

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// userDisplay returns a human-readable name for a commit comment/status author,
// preferring the username and falling back to the display name. Returns a
// dash when the author is absent.
func userDisplay(u *BasicUserOutput) string {
	if u == nil {
		return "-"
	}
	if u.Username != "" {
		return u.Username
	}
	if u.Name != "" {
		return u.Name
	}
	return "-"
}

// userHandle renders a commit comment or status author as the "@handle"
// GitLab shows, and nothing at all when GitLab sent no author, so a card
// carries no row rather than a dash.
func userHandle(u *BasicUserOutput) string {
	if u == nil {
		return ""
	}
	if handle := toolutil.MdUserHandle(u.Username); handle != "" {
		return handle
	}
	return toolutil.EscapeMdTableCell(u.Name)
}

// pipelineSummary renders the pipeline of a commit as its status glyph, the
// status word and a link to the pipeline itself, and nothing when GitLab
// reported neither. A commit whose pipeline the card omits is one a reader
// cannot tell has failed.
func pipelineSummary(status string, p *LastPipelineOutput) string {
	state := status
	if p != nil && p.Status != "" {
		state = p.Status
	}
	summary := ""
	if state != "" {
		summary = toolutil.PipelineStatusEmoji(state) + " " + toolutil.EscapeMdTableCell(state)
	}
	if p == nil || p.ID == 0 {
		return summary
	}
	link := toolutil.MdTitleLink("#"+strconv.FormatInt(p.ID, 10), p.WebURL)
	if summary == "" {
		return link
	}
	return summary + " " + link
}

// trailersSummary renders a commit's Git trailers the way GitLab sends them in
// extended_trailers, each trailer with every value it holds
// ("Reviewed-by: Alice, Bob / Signed-off-by: Carol"), in key order so the text
// is the same on every call, and nothing when GitLab parsed none. Trailer
// keys and values are what whoever wrote the commit message typed.
func trailersSummary(extended map[string][]string) string {
	entries := make([]string, 0, len(extended))
	for _, key := range slices.Sorted(maps.Keys(extended)) {
		values := make([]string, len(extended[key]))
		for i, value := range extended[key] {
			values[i] = toolutil.EscapeMdTableCell(value)
		}
		entries = append(entries, toolutil.EscapeMdTableCell(key)+": "+strings.Join(values, ", "))
	}
	return strings.Join(entries, " / ")
}

// commitIdent renders the person a commit names: their name, and the address
// beside it in parentheses rather than in angle brackets, which GFM turns
// into a mailto autolink to an address nobody chose to publish.
//
// Early returns rather than a tagless switch, so the mutation tool, which
// cannot see a case expression, measures each condition.
func commitIdent(name, email string) string {
	if name == "" && email == "" {
		return ""
	}
	if email == "" {
		return toolutil.EscapeMdTableCell(name)
	}
	if name == "" {
		return toolutil.EscapeMdTableCell(email)
	}
	return toolutil.EscapeMdTableCell(name) + " (" + toolutil.EscapeMdTableCell(email) + ")"
}

// FormatOutputMarkdown renders one commit as a card.
//
// A cherry-pick or revert run with dry_run commits nothing and GitLab answers
// with no commit at all, which this used to render as a commit card whose
// heading and every field were empty: a reader could not tell it from a commit
// that had been made.
func FormatOutputMarkdown(c Output) string {
	if c.ID == "" && c.ShortID == "" {
		return formatNoCommitMarkdown(c.revert)
	}
	var b strings.Builder
	card := toolutil.NewCard(&b, "Commit "+c.ShortID)
	// A commit's title and ident are what whoever made the commit typed, and
	// this server's own commit.create passes an author name and email through.
	card.Field("Title", c.Title)
	card.Markdown("Author", commitIdent(c.AuthorName, c.AuthorEmail))
	card.Time("Date", c.CommittedDate)
	card.Markdown("Pipeline", pipelineSummary(c.Status, c.LastPipeline))
	card.Markdown("Trailers", trailersSummary(c.ExtendedTrailers))
	card.URL(c.WebURL)
	card.End(
		toolutil.HintAction(actionCommitGet, "see this commit's full details and stats"),
		toolutil.HintAction(actionCommitDiff, "see the file changes for this commit"),
		toolutil.HintAction(actionCommitRefs, "see the branches and tags containing it"),
	)
	return b.String()
}

// formatNoCommitMarkdown is the answer to a call GitLab returned no commit
// for: a dry run reports whether the change applies and commits nothing. Its
// first hint names the action that was rehearsed, the revert or the
// cherry-pick, so following it does not apply the commit a caller means to
// undo.
func formatNoCommitMarkdown(revert bool) string {
	forReal := toolutil.HintAction(actionCommitCherryPick, "apply the commit for real")
	if revert {
		forReal = toolutil.HintAction(actionCommitRevert, "revert the commit for real")
	}
	var b strings.Builder
	card := toolutil.NewCard(&b, "No Commit Created")
	card.Note("GitLab returned no commit. A dry run reports whether the change would apply cleanly and commits nothing; run the same action without dry_run to commit it.")
	card.End(
		forReal,
		toolutil.HintAction(actionCommitList, "check the branch for the commit"),
	)
	return b.String()
}

// FormatListMarkdown renders a page of commits as a Markdown table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Commits) == 0 {
		return toolutil.EmptyMessage("commits")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Commits", len(out.Commits), out.Pagination)
	// The Trailers column appears only on a page where GitLab parsed some,
	// which is a listing asked for with trailers; every other page would
	// carry a column of empty cells.
	withTrailers := slices.ContainsFunc(out.Commits, func(c Output) bool { return len(c.ExtendedTrailers) > 0 })
	columns := []string{"Short ID", "Title", "Author", "Date", "Pipeline"}
	if withTrailers {
		columns = append(columns, "Trailers")
	}
	b.WriteString(toolutil.MarkdownTableHeader(columns...))
	for _, c := range out.Commits {
		cells := []string{
			toolutil.MdTitleLink(c.ShortID, c.WebURL),
			toolutil.EscapeMdTableCell(c.Title),
			toolutil.EscapeMdTableCell(c.AuthorName),
			toolutil.FormatTime(c.CommittedDate),
			pipelineSummary(c.Status, c.LastPipeline),
		}
		if withTrailers {
			cells = append(cells, trailersSummary(c.ExtendedTrailers))
		}
		b.WriteString(toolutil.MarkdownTableRow(cells...))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionCommitGet, "see one commit in full"),
		toolutil.HintAction(actionCommitDiff, "see the file changes of one commit"),
	)
	return b.String()
}

// FormatDetailMarkdown renders one commit in full as a card: its fields, then
// its message as quoted prose when the message says more than the title.
func FormatDetailMarkdown(c DetailOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Commit "+c.ShortID)
	// A commit's title and ident are what whoever made the commit typed, and
	// this server's own commit.create passes an author name and email through.
	card.Field("Title", c.Title)
	card.Markdown("Author", commitIdent(c.AuthorName, c.AuthorEmail))
	card.Markdown("Committer", commitIdent(c.CommitterName, c.CommitterEmail))
	card.Time("Date", c.CommittedDate)
	card.Code("Parents", strings.Join(c.ParentIDs, ", "))
	if c.Stats != nil {
		card.Field("Stats", "+"+strconv.FormatInt(c.Stats.Additions, 10)+
			" -"+strconv.FormatInt(c.Stats.Deletions, 10)+
			" ("+strconv.FormatInt(c.Stats.Total, 10)+" total)")
	}
	card.Markdown("Pipeline", pipelineSummary(c.Status, c.LastPipeline))
	card.Markdown("Trailers", trailersSummary(c.ExtendedTrailers))
	card.URL(c.WebURL)
	if c.Message != "" && c.Message != c.Title {
		card.Text("Message", c.Message)
	}
	card.End(
		toolutil.HintAction(actionCommitDiff, "view the file changes"),
		toolutil.HintAction(actionCommitCherryPick, "apply this commit to another branch"),
	)
	return b.String()
}

// FormatDiffMarkdown renders the files one commit changed as a Markdown table.
func FormatDiffMarkdown(out DiffOutput) string {
	if len(out.Diffs) == 0 {
		return toolutil.EmptyMessage("changed files")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Commit Diffs", len(out.Diffs), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Status", "Old Path", "New Path"))
	for _, d := range out.Diffs {
		b.WriteString(toolutil.MarkdownTableRow(
			d.Status(),
			toolutil.MdCodeSpanCell(d.OldPath),
			toolutil.MdCodeSpanCell(d.NewPath),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionFileGet, "view one changed file"),
		toolutil.HintAction(actionCommitCommentCreate, "comment on the changes"),
	)
	return b.String()
}

// FormatRefsMarkdown renders the branches and tags a commit is on as a
// Markdown table.
func FormatRefsMarkdown(out RefsOutput) string {
	if len(out.Refs) == 0 {
		return toolutil.EmptyMessage("branch or tag refs")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Commit Refs", len(out.Refs), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Type", "Name"))
	for _, r := range out.Refs {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(r.Type),
			toolutil.EscapeMdTableCell(r.Name),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionBranchGet, "view one branch"),
		toolutil.HintAction(actionTagGet, "view one tag"),
	)
	return b.String()
}

// FormatCommentsMarkdown renders a page of commit comments as a Markdown
// table.
func FormatCommentsMarkdown(out CommentsOutput) string {
	if len(out.Comments) == 0 {
		return toolutil.EmptyMessage("commit comments")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Commit Comments", len(out.Comments), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Author", "Note", "Path", "Line"))
	for _, c := range out.Comments {
		path := c.Path
		if path == "" {
			path = "-"
		}
		line := "-"
		if c.Line > 0 {
			line = strconv.FormatInt(c.Line, 10)
		}
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(userDisplay(c.Author)),
			toolutil.EscapeMdTableCell(c.Note),
			toolutil.EscapeMdTableCell(path),
			line,
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionCommitCommentCreate, "add a comment"),
		toolutil.HintAction(actionCommitGet, "view the commit"),
	)
	return b.String()
}

// FormatCommentMarkdown renders one commit comment as a card, or, for a
// comment whose body held only quick actions, what the commands did, since
// GitLab kept no comment to show.
func FormatCommentMarkdown(c CommentOutput) string {
	if toolutil.QuickActionsOnly(c.QuickActionsStatus) {
		return toolutil.FormatQuickActionsOnlyMarkdown("Commit Comment", *c.QuickActionsStatus,
			toolutil.HintAction(actionCommitGet, "see the commit the quick actions ran against"),
			toolutil.HintAction(actionCommitComments, "list every comment on the commit"),
		)
	}
	var b strings.Builder
	card := toolutil.NewCard(&b, "Commit Comment")
	card.Markdown("Author", userHandle(c.Author))
	card.Time("Created", c.CreatedAt)
	card.Code("Path", c.Path)
	// A line of zero means the comment is on the commit rather than on a line,
	// which "line 0" read as a line number.
	card.Count("Line", c.Line)
	card.Field("Line Type", c.LineType)
	card.Text("Note", c.Note)
	card.End(
		toolutil.HintAction(actionCommitComments, "list every comment on the commit"),
		toolutil.HintAction(actionFileGet, "view the referenced file"),
	)
	return b.String()
}

// FormatStatusesMarkdown renders a page of commit statuses as a Markdown
// table.
func FormatStatusesMarkdown(out StatusesOutput) string {
	if len(out.Statuses) == 0 {
		return toolutil.EmptyMessage("commit statuses")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Commit Statuses", len(out.Statuses), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Status", "Name", "Ref", "Description"))
	for _, s := range out.Statuses {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(s.ID, 10),
			statusCell(s.Status),
			toolutil.EscapeMdTableCell(s.Name),
			toolutil.EscapeMdTableCell(s.Ref),
			toolutil.EscapeMdTableCell(s.Description),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionCommitStatusSet, "update a status"),
		toolutil.HintAction(actionCommitGet, "view the commit"),
	)
	return b.String()
}

// statusCell renders a build state with the glyph every pipeline status in
// this tree carries, and nothing when GitLab sent no state.
func statusCell(status string) string {
	if status == "" {
		return ""
	}
	return toolutil.PipelineStatusEmoji(status) + " " + toolutil.EscapeMdTableCell(status)
}

// FormatStatusMarkdown renders one commit status as a card.
func FormatStatusMarkdown(s StatusOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Commit Status #"+strconv.FormatInt(s.ID, 10))
	card.Markdown("Status", statusCell(s.Status))
	// The name and the ref of a commit status are both supplied by whatever CI
	// system posted it, and this server's own commit_status_set writes them.
	card.Field("Name", s.Name)
	card.Field("Ref", s.Ref)
	card.Code("SHA", s.SHA)
	card.Markdown("Author", userHandle(s.Author))
	card.Bool("Allow Failure", s.AllowFailure)
	card.Count("Pipeline ID", s.PipelineID)
	card.Time("Created", s.CreatedAt)
	card.Time("Started", s.StartedAt)
	card.Time("Finished", s.FinishedAt)
	card.Link("Target", s.TargetURL, s.TargetURL)
	card.Text("Description", s.Description)
	card.End(
		toolutil.HintAction(actionCommitStatusSet, "update this status"),
		toolutil.HintAction(actionCommitStatuses, "see all statuses on the commit"),
	)
	return b.String()
}

// FormatMRsByCommitMarkdown renders the merge requests a commit belongs to as
// a Markdown table.
func FormatMRsByCommitMarkdown(out MRsByCommitOutput) string {
	if len(out.MergeRequests) == 0 {
		return toolutil.EmptyMessage("merge requests")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Merge Requests for Commit", len(out.MergeRequests), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("IID", "Title", "State", "Source -> Target", "Author", "Merged"))
	for _, mr := range out.MergeRequests {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink("!"+strconv.FormatInt(mr.IID, 10), mr.WebURL),
			toolutil.EscapeMdTableCell(mr.Title),
			mrStateCell(mr.State),
			toolutil.EscapeMdTableCell(mr.SourceBranch)+" -> "+toolutil.EscapeMdTableCell(mr.TargetBranch),
			mrAuthorCell(mr.Author),
			toolutil.FormatTime(mr.MergedAt),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionMRGet, "view one merge request"),
		toolutil.HintAction(actionMRChangesGet, "see its diff"),
	)
	return b.String()
}

// mrAuthorCell renders the author of a merge request row as a handle, or
// nothing when GitLab sent no author, as it does for one raised by a user
// since deleted.
func mrAuthorCell(author *toolutil.MergeRequestAuthorOutput) string {
	if author == nil {
		return ""
	}
	return toolutil.MdUserHandle(author.Username)
}

// mrStateCell renders a merge request state with its emoji, the way every
// merge request row in the tree shows it.
func mrStateCell(state string) string {
	if state == "" {
		return ""
	}
	return toolutil.MRStateEmoji(state) + " " + toolutil.EscapeMdTableCell(state)
}

// FormatGPGSignatureMarkdown renders a commit's signature as a card: the
// verdict, then whichever signer object the signing scheme carries.
func FormatGPGSignatureMarkdown(sig GPGSignatureOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Commit Signature")
	c.Field("Type", sig.SignatureType)
	c.Field("Verification", sig.VerificationStatus)
	writeSigner(c, sig)
	c.Field("Commit Source", sig.CommitSource)
	c.End(toolutil.HintAction(actionCommitGet, "view the full commit details"))
	return b.String()
}

// writeSigner writes the signer object the signing scheme carries: an X.509
// certificate, an SSH key, or the GPG key's user ID. Early returns rather
// than a tagless switch, so the mutation tool, which cannot see a case
// expression, measures each condition.
func writeSigner(c *toolutil.Card, sig GPGSignatureOutput) {
	if sig.X509Certificate != nil {
		// Both are read out of the signer's own certificate, which GitLab
		// stores as parsed rather than validating.
		c.Field("X.509 Subject", sig.X509Certificate.Subject)
		c.Field("X.509 Email", sig.X509Certificate.Email)
		return
	}
	if sig.Key != nil {
		c.Field("SSH Key", sig.Key.Title)
		c.Field("Usage", sig.Key.UsageType)
		return
	}
	// Both come out of the GPG key's user ID packet, which is whatever the
	// key's owner typed when they generated it.
	c.Markdown("Key User", commitIdent(sig.KeyUserName, sig.KeyUserEmail))
	c.Int("Key ID", sig.KeyID)
	c.Code("Primary Key ID", sig.KeyPrimaryKeyID)
}

// FormatSequenceMarkdown renders a commit's sequence number as a card: the
// commit, the count of its history and whether merges were followed by their
// first parent alone.
func FormatSequenceMarkdown(out SequenceOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Commit Sequence: "+out.SHA)
	c.Field("Project", out.ProjectID)
	c.Int("Count", out.Count)
	c.Bool("First Parent Only", out.FirstParent)
	c.End(toolutil.HintAction(actionCommitGet, "read the commit itself"))
	return b.String()
}

// FormatWebCommitPublicKeyMarkdown renders the web commit signing key as a
// card, the key as a code span so it is copied whole.
func FormatWebCommitPublicKeyMarkdown(out WebCommitPublicKeyOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Web Commit Signing Key")
	c.Code("Public Key", out.PublicKey)
	c.End(toolutil.HintAction(actionCommitSignature, "check the signature of a commit made in the web interface"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatSequenceMarkdown)
	toolutil.RegisterMarkdown(FormatWebCommitPublicKeyMarkdown)
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatDetailMarkdown)
	toolutil.RegisterMarkdown(FormatDiffMarkdown)
	toolutil.RegisterMarkdown(FormatRefsMarkdown)
	toolutil.RegisterMarkdown(FormatCommentsMarkdown)
	toolutil.RegisterMarkdown(FormatCommentMarkdown)
	toolutil.RegisterMarkdown(FormatStatusesMarkdown)
	toolutil.RegisterMarkdown(FormatStatusMarkdown)
	toolutil.RegisterMarkdown(FormatMRsByCommitMarkdown)
	toolutil.RegisterMarkdown(FormatGPGSignatureMarkdown)
}
