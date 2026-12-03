// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package repository

import (
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs, the one form every surface resolves. Both the card
// hints below and the RelatedActions of action_specs.go read this block and
// nothing else: while each file kept its own, the specs pointed a reader at
// "commit.list" for a commit listing the catalog calls repository.commit_list,
// and no gate in this repository compares either spelling with the catalog.
const (
	actionTree              = "repository.tree"
	actionCompare           = "repository.compare"
	actionBlob              = "repository.blob"
	actionRawBlob           = "repository.raw_blob"
	actionMergeBase         = "repository.merge_base"
	actionChangelogAdd      = "repository.changelog_add"
	actionChangelogGenerate = "repository.changelog_generate"
	actionFileGet           = "repository.file_get"
	actionCommitGet         = "repository.commit_get"
	actionCommitList        = "repository.commit_list"
	actionBranchList        = "branch.list"
	actionTagList           = "tag.list"
	actionTagCreate         = "tag.create"
	actionReleaseCreate     = "release.create"
	actionReleaseList       = "release.list"

	actionArchive          = "repository.archive"
	actionArchiveDownload  = "repository.archive_download"
	actionSnapshotDownload = "repository.snapshot_download"
	actionChangedPaths     = "repository.changed_paths"
	actionDiffStats        = "repository.diff_stats"
	actionDivergingCommits = "repository.diverging_commits"
	actionHealth           = "repository.health"
	actionBlobBatch        = "repository.blob_batch"
	actionProjectGet       = "project.get"
)

// imageNote is the sentence a card writes where the bytes themselves are
// attached to the result rather than printed.
const imageNote = "\U0001F5BC️ Image content is attached below as ImageContent for multimodal viewing."

// labelContentType is the row both blob cards write for what kind of content
// the blob holds, whichever of the three kinds it is.
const labelContentType = "Content Type"

// treeNodeIcon marks what a tree entry is. A submodule is a commit object
// pinned inside the tree, not a file, and marking it as one told a reader it
// could be read with file_get.
func treeNodeIcon(nodeType string) string {
	switch nodeType {
	case "tree":
		return toolutil.EmojiFolder
	case "commit":
		return toolutil.EmojiLink
	default:
		return toolutil.EmojiFile
	}
}

// lastCommitCells renders the two cells an entry's last commit fills: its
// short id linked to the commit with the title beside it, and when it was
// committed. An entry GitLab sent no last commit for fills neither.
func lastCommitCells(c *TreeCommitOutput) []string {
	if c == nil {
		return []string{"", ""}
	}
	return []string{
		toolutil.MdTitleLink(c.ShortID, c.WebURL) + " " + toolutil.EscapeMdTableCell(c.Title),
		toolutil.FormatTime(c.CommittedDate),
	}
}

// FormatTreeMarkdown renders a page of a repository tree as a Markdown table.
func FormatTreeMarkdown(out TreeOutput) string {
	if len(out.Tree) == 0 {
		return toolutil.EmptyMessage("files or directories")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Repository Tree", len(out.Tree), out.Pagination)
	// The last commit of each entry arrives only when the caller asked for it,
	// and a page listed without it keeps the three columns it always had.
	withCommits := slices.ContainsFunc(out.Tree, func(n TreeNodeOutput) bool { return n.LastCommit != nil })
	columns := []string{"Type", "Name", "Path"}
	if withCommits {
		columns = append(columns, "Last Commit", "Committed")
	}
	b.WriteString(toolutil.MarkdownTableHeader(columns...))
	for _, n := range out.Tree {
		cells := []string{
			treeNodeIcon(n.Type),
			toolutil.EscapeMdTableCell(n.Name),
			toolutil.MdCodeSpanCell(n.Path),
		}
		if withCommits {
			cells = append(cells, lastCommitCells(n.LastCommit)...)
		}
		b.WriteString(toolutil.MarkdownTableRow(cells...))
	}
	toolutil.WriteListFooter(&b, out.Pagination, withCommits,
		toolutil.HintAction(actionFileGet, "read one file's content"),
		toolutil.HintAction(actionCompare, "see differences between branches or commits"),
	)
	return b.String()
}

// FormatCompareMarkdown renders a comparison of two refs as a card whose
// commits and changed files are the nested collections they are.
func FormatCompareMarkdown(out CompareOutput) string {
	var b strings.Builder
	if out.CompareSameRef {
		c := toolutil.NewCard(&b, "Repository Compare: same ref")
		c.Note("Both references point to the same commit.")
		c.End(toolutil.HintAction(actionCompare, "compare two different refs"))
		return b.String()
	}
	if out.CompareTimeout {
		c := toolutil.NewCard(&b, "Repository Compare: timeout")
		c.Note("The comparison timed out. Try again with a smaller range.")
		c.End(toolutil.HintAction(actionCompare, "compare a smaller range"))
		return b.String()
	}
	c := toolutil.NewCard(&b, "Repository Compare")
	c.Int("Commits", int64(len(out.Commits)))
	c.Int("Changed Files", int64(len(out.Diffs)))
	c.URL(out.WebURL)
	if len(out.Commits) > 0 {
		t := c.Table("Commits", "Short ID", "Title", "Author")
		for _, commit := range out.Commits {
			t.Row(
				toolutil.MdCodeSpanCell(commit.ShortID),
				toolutil.EscapeMdTableCell(commit.Title),
				toolutil.EscapeMdTableCell(commit.AuthorName),
			)
		}
	}
	if len(out.Diffs) > 0 {
		t := c.Table("Changed Files", "Status", "Path")
		for _, d := range out.Diffs {
			t.Row(d.Status(), toolutil.MdCodeSpanCell(d.NewPath))
		}
	}
	c.End(
		toolutil.HintAction(actionCommitGet, "view one of these commits"),
		toolutil.HintAction(actionFileGet, "read a changed file"),
	)
	return b.String()
}

// FormatContributorsMarkdown renders a page of repository contributors as a
// Markdown table.
func FormatContributorsMarkdown(out ContributorsOutput) string {
	if len(out.Contributors) == 0 {
		return toolutil.EmptyMessage("contributors")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Repository Contributors", len(out.Contributors), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Name", "Email", "Commits", "Additions", "Deletions"))
	for _, c := range out.Contributors {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(c.Name),
			toolutil.EscapeMdTableCell(c.Email),
			strconv.FormatInt(c.Commits, 10),
			strconv.FormatInt(c.Additions, 10),
			strconv.FormatInt(c.Deletions, 10),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionCommitList, "view commits by one contributor"),
	)
	return b.String()
}

// FormatBlobMarkdown renders a blob's metadata as a card. The bytes are not
// printed here: raw_blob is the action that decodes them.
func FormatBlobMarkdown(out BlobOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Repository Blob")
	// The blob SHA is not GitLab's echo of anything it validated: it is the
	// caller's own argument, filtered only by a remote endpoint answering 200.
	c.Code("SHA", out.SHA)
	c.Int("Size (bytes)", int64(out.Size))
	switch out.ContentCategory {
	case "image":
		c.Field(labelContentType, "image ("+out.ImageMIMEType+")")
		c.Note(imageNote)
	case "binary":
		c.Field(labelContentType, "binary (content omitted, not viewable as text)")
	default:
		c.Field(labelContentType, "text")
		c.Int("Characters", int64(len(out.Content)))
	}
	c.End(toolutil.HintAction(actionRawBlob, "read the decoded text content"))
	return b.String()
}

// FormatRawBlobContentMarkdown renders a blob's decoded content as a card
// whose body is fenced.
func FormatRawBlobContentMarkdown(out RawBlobContentOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Repository Raw Blob Content")
	// The blob SHA is not GitLab's echo of anything it validated: it is the
	// caller's own argument, filtered only by a remote endpoint answering 200.
	c.Code("SHA", out.SHA)
	c.Int("Size (bytes)", int64(out.Size))
	switch out.ContentCategory {
	case "image":
		c.Field(labelContentType, "image ("+out.ImageMIMEType+")")
		c.Note(imageNote)
	case "binary":
		c.Field(labelContentType, "binary (content omitted, not viewable as text)")
	default:
		// The blob is a file of the repository, so a fixed fence is closed by
		// the first run of three backticks whoever pushed it wrote.
		c.Fence("", "", out.Content)
	}
	c.End(toolutil.HintAction(actionFileGet, "view the file with its metadata"))
	return b.String()
}

func blobResult(out BlobOutput) *mcp.CallToolResult {
	if out.ContentCategory == "image" {
		return toolutil.ToolResultWithImage(FormatBlobMarkdown(out), toolutil.ContentAssistant, out.ImageData, out.ImageMIMEType)
	}
	return toolutil.ToolResultWithMarkdown(FormatBlobMarkdown(out))
}

func rawBlobResult(out RawBlobContentOutput) *mcp.CallToolResult {
	if out.ContentCategory == "image" {
		return toolutil.ToolResultWithImage(FormatRawBlobContentMarkdown(out), toolutil.ContentAssistant, out.ImageData, out.ImageMIMEType)
	}
	return toolutil.ToolResultWithMarkdown(FormatRawBlobContentMarkdown(out))
}

// FormatArchiveMarkdown renders the archive download address as a card.
func FormatArchiveMarkdown(out ArchiveOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Repository Archive")
	// Archive makes no API call at all, so all four are the caller's own
	// arguments echoed back, format included: nothing checks it against the
	// eight values its schema lists. The subdirectory is a row rather than
	// something to read out of the URL, because the card used to look the same
	// whether the path reached the address or was dropped.
	c.Field("Project", out.ProjectID)
	c.Field("Format", out.Format)
	c.Field("SHA/Ref", out.SHA)
	c.Field("Path", out.Path)
	c.URL(out.URL)
	c.End(toolutil.HintAction(actionTree, "browse the repository instead of downloading it"))
	return b.String()
}

// FormatAddChangelogMarkdown renders the outcome of committing changelog data.
func FormatAddChangelogMarkdown(out AddChangelogOutput) string {
	var b strings.Builder
	if !out.Success {
		c := toolutil.NewCard(&b, "Changelog Update Failed")
		c.Field("Version", out.Version)
		c.End(toolutil.HintAction(actionChangelogGenerate, "generate the notes without committing them"))
		return b.String()
	}
	c := toolutil.NewCard(&b, "Changelog Updated")
	// The version is the caller's own argument echoed back, so it is a row the
	// card escapes rather than bold text interpolated into a sentence.
	c.Field("Version", out.Version)
	c.Note("The changelog data was committed successfully.")
	c.End(toolutil.HintAction(actionChangelogGenerate, "generate the notes for another range"))
	return b.String()
}

// FormatChangelogDataMarkdown renders generated changelog notes.
//
// The notes are fenced rather than written raw: they are release prose built
// out of commit messages, so a commit title carrying a heading, a list item or
// a guidance section used to become part of this response.
func FormatChangelogDataMarkdown(out ChangelogDataOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Generated Changelog Data")
	if out.Notes == "" {
		c.Note("GitLab generated no changelog entries for this range.")
		c.End(toolutil.HintAction(actionChangelogGenerate, "widen the range with from and to"))
		return b.String()
	}
	c.Fence("", "markdown", out.Notes)
	c.End(
		toolutil.HintAction(actionChangelogAdd, "commit this changelog to the repository"),
		toolutil.HintAction(actionReleaseCreate, "create a release with these notes"),
	)
	return b.String()
}

// FormatArchiveDownloadMarkdown renders a downloaded archive as a card: what
// it was asked by, its media type and size, and where the bytes are, since
// the card never carries them.
func FormatArchiveDownloadMarkdown(out ArchiveDownloadOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Repository Archive: "+out.ProjectID)
	c.Code("Ref", out.SHA)
	c.Field("Format", out.Format)
	c.Code("Path", out.Path)
	for _, p := range out.ExcludePaths {
		c.Code("Excluded", p)
	}
	c.Field(labelContentType, out.ContentType)
	c.Field("Size", strconv.Itoa(out.SizeBytes)+" bytes")
	c.Field("Content", "base64-encoded in the structured JSON output (content_base64)")
	c.End(toolutil.HintAction(actionArchive, "build the archive's URL instead, for one too large to return"))
	return b.String()
}

// FormatSnapshotDownloadMarkdown renders a downloaded snapshot as a card.
func FormatSnapshotDownloadMarkdown(out SnapshotDownloadOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Repository Snapshot: "+out.ProjectID)
	c.Bool("Wiki Repository", out.Wiki)
	c.Field(labelContentType, out.ContentType)
	c.Field("Size", strconv.Itoa(out.SizeBytes)+" bytes")
	c.Field("Content", "an uncompressed tar of the Git repository, base64-encoded in the structured JSON output (content_base64)")
	c.End(toolutil.HintAction(actionArchiveDownload, "download the files of one ref instead"))
	return b.String()
}

// FormatChangedPathsMarkdown renders the files changed between two refs as a
// table, one row per file with the kind of change and both modes.
func FormatChangedPathsMarkdown(out ChangedPathsOutput) string {
	if len(out.ChangedPaths) == 0 {
		return toolutil.EmptyMessage("changed paths between the two refs")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Changed Paths: "+out.From+".."+out.To, len(out.ChangedPaths), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Status", "Path", "Old Path", "Old Mode", "New Mode"))
	for _, p := range out.ChangedPaths {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(p.Status),
			toolutil.EscapeMdTableCell(p.Path),
			toolutil.EscapeMdTableCell(p.OldPath),
			toolutil.EscapeMdTableCell(p.OldMode),
			toolutil.EscapeMdTableCell(p.NewMode),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionDiffStats, "count the lines added and deleted in each file"),
		toolutil.HintAction(actionCompare, "read the diffs themselves"),
	)
	return b.String()
}

// FormatDiffStatsMarkdown renders the diff statistics between two refs as a
// table, one row per file with its added and deleted lines.
func FormatDiffStatsMarkdown(out DiffStatsOutput) string {
	if len(out.DiffStats) == 0 {
		return toolutil.EmptyMessage("diff statistics between the two refs")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Diff Statistics: "+out.From+".."+out.To, len(out.DiffStats), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Path", "Old Path", "Additions", "Deletions"))
	for _, s := range out.DiffStats {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(s.Path),
			toolutil.EscapeMdTableCell(s.OldPath),
			strconv.FormatInt(s.Additions, 10),
			strconv.FormatInt(s.Deletions, 10),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionChangedPaths, "list the kind of each change and the file modes"),
		toolutil.HintAction(actionCompare, "read the diffs themselves"),
	)
	return b.String()
}

// FormatDivergingCommitsMarkdown renders how far two refs have diverged.
func FormatDivergingCommitsMarkdown(out DivergingCommitsOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Diverging Commits: "+out.From+".."+out.To)
	c.Int("Behind", out.Behind)
	c.Int("Ahead", out.Ahead)
	c.Count("Max Count", out.MaxCount)
	c.Field("Reading", "behind counts the commits of from that to lacks; ahead counts the commits of to that from lacks")
	c.End(
		toolutil.HintAction(actionMergeBase, "find the commit the two refs share"),
		toolutil.HintAction(actionCompare, "list the commits and diffs between them"),
	)
	return b.String()
}

// FormatHealthMarkdown renders a repository's health report as a card, one
// section per part of the repository Gitaly reports on.
func FormatHealthMarkdown(out HealthOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Repository Health: "+out.ProjectID)
	c.Int("Size", out.Size)
	c.Bool("Object Pool", out.IsObjectPool)
	c.Time("Updated", out.UpdatedAt)
	if r := out.References; r != nil {
		s := c.Section("References")
		s.Int("Loose Count", r.LooseCount)
		s.Int("Packed Size", r.PackedSize)
		s.Field("Backend", r.ReferenceBackend)
	}
	if o := out.Objects; o != nil {
		s := c.Section("Objects")
		s.Int("Size", o.Size)
		s.Int("Recent Size", o.RecentSize)
		s.Int("Stale Size", o.StaleSize)
		s.Int("Packfiles", o.PackfileCount)
		s.Int("Loose Objects", o.LooseObjectsCount)
		s.Int("Stale Loose Objects", o.StaleLooseObjectsCount)
		s.Int("Garbage Loose Objects", o.LooseObjectsGarbageCount)
		s.Int("Cruft Packs", o.CruftCount)
		s.Int("Keep Packs", o.KeepCount)
	}
	if g := out.CommitGraph; g != nil {
		s := c.Section("Commit Graph")
		s.Int("Chain Length", g.CommitGraphChainLength)
		s.Bool("Bloom Filters", g.HasBloomFilters)
		s.Bool("Generation Data", g.HasGenerationData)
	}
	if m := out.MultiPackIndex; m != nil {
		s := c.Section("Multi-Pack Index")
		s.Int("Packfiles", m.PackfileCount)
		s.Int("Version", m.Version)
	}
	if r := out.LastFullRepack; r != nil && r.Seconds > 0 {
		c.Section("Last Full Repack").Int("Unix Seconds", r.Seconds)
	}
	c.End(toolutil.HintAction(actionHealth, "generate a fresh report with generate=true (5 per hour per project)"))
	return b.String()
}

// FormatBlobBatchMarkdown renders a batch read as a table, one row per file
// found, and names the files the refs did not hold.
func FormatBlobBatchMarkdown(out BlobBatchOutput) string {
	var b strings.Builder
	if len(out.Blobs) == 0 {
		b.WriteString(toolutil.EmptyMessage("files at the requested refs"))
	} else {
		toolutil.WriteListHeading(&b, "Files", len(out.Blobs), toolutil.PaginationOutput{})
		b.WriteString(toolutil.MarkdownTableHeader("Path", "Ref", "Size", "Truncated"))
		for _, blob := range out.Blobs {
			b.WriteString(toolutil.MarkdownTableRow(
				toolutil.EscapeMdTableCell(blob.Path),
				toolutil.EscapeMdTableCell(blob.Ref),
				strconv.FormatInt(blob.Size, 10),
				toolutil.BoolEmoji(blob.Truncated),
			))
		}
		b.WriteString("\nThe contents are base64-encoded in the structured JSON output (blobs[].content), the first megabyte of each file at most.\n")
	}
	for _, path := range out.Missing {
		b.WriteString("- Not found: " + toolutil.EscapeMdTableCell(path) + "\n")
	}
	toolutil.WriteHints(&b, toolutil.HintAction(actionFileGet, "read one file whole, beyond the first megabyte"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatArchiveDownloadMarkdown)
	toolutil.RegisterMarkdown(FormatSnapshotDownloadMarkdown)
	toolutil.RegisterMarkdown(FormatChangedPathsMarkdown)
	toolutil.RegisterMarkdown(FormatDiffStatsMarkdown)
	toolutil.RegisterMarkdown(FormatDivergingCommitsMarkdown)
	toolutil.RegisterMarkdown(FormatHealthMarkdown)
	toolutil.RegisterMarkdown(FormatBlobBatchMarkdown)
	toolutil.RegisterMarkdown(FormatTreeMarkdown)
	toolutil.RegisterMarkdown(FormatCompareMarkdown)
	toolutil.RegisterMarkdown(FormatContributorsMarkdown)
	toolutil.RegisterMarkdownResult(blobResult)
	toolutil.RegisterMarkdownResult(rawBlobResult)
	toolutil.RegisterMarkdown(FormatArchiveMarkdown)
	toolutil.RegisterMarkdown(FormatAddChangelogMarkdown)
	toolutil.RegisterMarkdown(FormatChangelogDataMarkdown)
}
