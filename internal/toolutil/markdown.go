// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// DateFormatISO is the date-only layout GitLab uses for a due date or a start
// date. The literal-Z timestamp layout that sat beside it is gone: it stamped
// whatever wall clock a value carried with a zone it may not have been in,
// and [RFC3339] and [RFC3339Ptr] convert to UTC before they write.
const DateFormatISO = "2006-01-02"

// TblFieldValue is the "| Field | Value |" detail table header and separator.
//
// It is the table form of a one-object card, which [Card] supersedes: a card
// row is a list item, and a table is for a collection of objects that share
// columns. The constant stays until every formatter that opens a card as a
// table has moved; a new formatter starts a card with [NewCard].
const TblFieldValue = "| Field | Value |\n| --- | --- |\n"

// Table row format constants for common detail-table fields. Each pairs with
// TblFieldValue and is superseded by the [Card] rows of the same name:
// [Card.Int] for the ID, [Card.Field] for the status, [Card.Time] for the two
// timestamps, and [Card.Warn] for a failure flag, which marks the condition
// with the warning sign rather than rendering the boolean as "true".
const (
	TblRowID          = "| ID | %d |\n"
	TblRowStatus      = "| Status | %s |\n"
	TblRowCreatedAt   = "| Created At | %s |\n"
	TblRowUpdatedAt   = "| Updated At | %s |\n"
	TblRowHasFailures = "| Has Failures | %v |\n"
)

// Markdown format constants for repeated table separators and row patterns.
//
// The card rows and the heading formats that used to sit here are gone: [Card]
// writes both, through one writer that escapes the value at the write and
// keeps the heading level of the block it is nested in. A format string cannot
// do either, which is why a caller holding one wrote the escaping itself or
// forgot to.
const (
	TblSep1Col  = "| --- |\n"
	TblSep2Col  = "| --- | --- |\n"
	TblSep3Col  = "| --- | --- | --- |\n"
	TblSep4Col  = "| --- | --- | --- | --- |\n"
	TblSep5Col  = "| --- | --- | --- | --- | --- |\n"
	TblSep6Col  = "| --- | --- | --- | --- | --- | --- |\n"
	TblSep7Col  = "| --- | --- | --- | --- | --- | --- | --- |\n"
	TblSep8Col  = "| --- | --- | --- | --- | --- | --- | --- | --- |\n"
	TblSep9Col  = "| --- | --- | --- | --- | --- | --- | --- | --- | --- |\n"
	TblSep10Col = "| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n"
	FmtRow1Str  = "| %s |\n"
	FmtRow2Str  = "| %s | %s |\n"
	FmtRow3Str  = "| %s | %s | %s |\n"
	FmtRow4Str  = "| %s | %s | %s | %s |\n"
	FmtRow5Str  = "| %s | %s | %s | %s | %s |\n"
	FmtRow6Str  = "| %s | %s | %s | %s | %s | %s |\n"
	FmtRow7Str  = "| %s | %s | %s | %s | %s | %s | %s |\n"
	FmtRow8Str  = "| %s | %s | %s | %s | %s | %s | %s | %s |\n"
	FmtRow9Str  = "| %s | %s | %s | %s | %s | %s | %s | %s | %s |\n"
	FmtRow10Str = "| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n"
)

// Contextual emoji constants for consistent visual indicators across formatters.
//
// EmojiWarning is the negative-polarity flag [Card.Warn] writes: a condition
// such as revoked, locked, expired or has failures is marked with it and never
// with the tick [BoolEmoji] gives a true, which on such a label reads as
// success.
const (
	EmojiDraft        = "\U0001F4DD" // 📝
	EmojiWarning      = "⚠️"         // ⚠️
	EmojiConfidential = "\U0001F512" // 🔒
	EmojiArchived     = "\U0001F4E6" // 📦
	EmojiStar         = "⭐"          // ⭐
	EmojiSuccess      = "✅"          // ✅
	EmojiCross        = "❌"          // ❌
	EmojiRefresh      = "\U0001F504" // 🔄
	EmojiFile         = "\U0001F4C4" // 📄
	EmojiFolder       = "\U0001F4C1" // 📁
	EmojiCalendar     = "\U0001F4C5" // 📅
	EmojiUpArrow      = "⬆️"         // ⬆️
	EmojiDownArrow    = "⬇️"         // ⬇️
	EmojiInfo         = "ℹ️"         // ℹ️
	EmojiQuestion     = "❓"          // ❓
	EmojiLink         = "\U0001F517" // 🔗
	EmojiUser         = "\U0001F464" // 👤
	EmojiGroup        = "\U0001F465" // 👥
	EmojiPipeline     = "\U0001F6A7" // 🚧
	EmojiMergeRequest = "\U0001F5C3" // 🗃️
	EmojiIssue        = "\U0001F4A1" // 💡
	EmojiRed          = "\U0001F534" // 🔴
	EmojiOrange       = "\U0001F7E0" // 🟠
	EmojiYellow       = "\U0001F7E1" // 🟡
	EmojiGreen        = "\U0001F7E2" // 🟢
	EmojiProhibited   = "\U0001F6AB" // 🚫
	EmojiWhiteCircle  = "⚪"          // ⚪
	EmojiParty        = "\U0001F389" // 🎉
	EmojiPurple       = "\U0001F7E3" // 🟣
	EmojiBlue         = "\U0001F535" // 🔵
	EmojiStop         = "⛔"          // ⛔
	EmojiSkip         = "⏭️"         // ⏭️
	EmojiNew          = "\U0001F195" // 🆕
	EmojiHand         = "✋"          // ✋
)

// WritePagination appends the pagination footer after a blank line, whatever
// the builder ends with, so the footer opens a paragraph of its own rather
// than continuing the last table row or list item as a lazy line. A
// pagination that says nothing (no page, no total, no page size) writes
// nothing, since "Page 0 of 0 | 0 items total" is an answer GitLab never
// gave.
func WritePagination(b *strings.Builder, p PaginationOutput) {
	line := formatPagination(p)
	if line == "" {
		return
	}
	endBlock(b)
	b.WriteString(line)
	b.WriteString("\n")
}

// formatPagination renders pagination metadata as a compact line of what is
// known: the page and the page count when GitLab sent a total, the page alone
// where no total exists, and whether more pages follow. A page GitLab served
// by keyset ends the line with its next_page_token as a code span, since it
// carries no page number and the token is the only way on. Nothing known
// renders as nothing.
func formatPagination(p PaginationOutput) string {
	var parts []string
	if p.Page > 0 {
		page := fmt.Sprintf("Page %d", p.Page)
		if p.TotalPages > 0 {
			page = fmt.Sprintf("Page %d of %d", p.Page, p.TotalPages)
		}
		parts = append(parts, page)
	}
	if p.TotalItems > 0 {
		parts = append(parts, fmt.Sprintf("%d items total", p.TotalItems))
	}
	if p.PerPage > 0 {
		parts = append(parts, fmt.Sprintf("%d per page", p.PerPage))
	}
	// An if chain rather than a tagless switch: a case expression carries no
	// statement counter, so the mutation gate reports every mutant of one as
	// not covered whatever the tests assert.
	if p.NextPageToken != "" {
		parts = append(parts, "more pages available", "page_token for the next page: "+MdCodeSpan(p.NextPageToken))
	} else if p.TotalPages == 0 && p.Page > 0 {
		if p.HasMore || p.NextPage > 0 {
			parts = append(parts, "more pages available")
		} else {
			parts = append(parts, "no more pages")
		}
	}
	return strings.Join(parts, " | ")
}

// WriteListSummary appends a brief "Showing N of M results (page X of Y)"
// line between the heading and the table body. It is a no-op when there is
// only a single page, because the heading count already conveys everything,
// and it names no total when GitLab sent none rather than saying "of 0".
func WriteListSummary(b *strings.Builder, shown int, p PaginationOutput) {
	if p.TotalPages <= 1 {
		return
	}
	if p.TotalItems > 0 {
		fmt.Fprintf(b, "Showing %d of %d results (page %d of %d)\n\n", shown, p.TotalItems, p.Page, p.TotalPages)
		return
	}
	fmt.Fprintf(b, "Showing %d results (page %d of %d)\n\n", shown, p.Page, p.TotalPages)
}

// WriteListHeading writes the H2 a list result opens with, "## Title (N)",
// and the summary line [WriteListSummary] adds for a multi-page result.
//
// N is what the response can vouch for: the total GitLab sent when it sent
// one, the count shown with "more available" when the page has a successor
// but no total (keyset pagination and search send none), the count shown
// with its page number on a later page that has no successor and no total,
// and the count shown otherwise. A heading that printed the page length under
// a larger total, a zero total above a table of rows, or the rows of a last
// page as if they were the whole list, was the commonest way a list misled
// its reader.
func WriteListHeading(b *strings.Builder, title string, shown int, p PaginationOutput) {
	count := strconv.Itoa(shown)
	// Ifs rather than a tagless switch: the mutation tool cannot see a case
	// expression, so its conditions read as never covered there.
	if shown > 0 && (p.HasMore || p.NextPage > 0) {
		count = fmt.Sprintf("%d shown, more available", shown)
	} else if shown > 0 && p.Page > 1 {
		count = fmt.Sprintf("%d on page %d", shown, p.Page)
	}
	// A total GitLab sent outranks the count shown, so it is written last.
	if p.TotalItems > 0 {
		count = strconv.FormatInt(p.TotalItems, 10)
	}
	fmt.Fprintf(b, "## %s (%s)\n\n", EscapeMdHeading(title), count)
	WriteListSummary(b, shown, p)
}

// WriteListFooter closes a list result: the pagination footer through
// [WritePagination], then the guidance section. When linked is true the
// table carried a link column and [HintPreserveLinks] leads the hints, as
// [ListHints] arranges; when it is false the hint is dropped even if the
// caller passed it, since an instruction to keep the links of a table that
// has none is noise the model has to read past.
func WriteListFooter(b *strings.Builder, p PaginationOutput, linked bool, hints ...string) {
	WritePagination(b, p)
	if linked {
		WriteHints(b, ListHints(hints...)...)
		return
	}
	WriteHints(b, withoutPreserveLinks(hints)...)
}

// withoutPreserveLinks drops [HintPreserveLinks] and empty hints from hints.
func withoutPreserveLinks(hints []string) []string {
	out := make([]string, 0, len(hints))
	for _, hint := range hints {
		if hint == "" || hint == HintPreserveLinks {
			continue
		}
		out = append(out, hint)
	}
	return out
}

// WriteGraphQLPagination writes the cursor summary of a GraphQL list after a
// blank line, the one way a cursor-paginated list ends: the line used to be
// written four ways across ten packages, one of them with no blank line in
// front of it, which glued it to the last row of the table.
func WriteGraphQLPagination(b *strings.Builder, p GraphQLPaginationOutput, shown int) {
	endBlock(b)
	b.WriteString(FormatGraphQLPagination(p, shown))
	b.WriteString("\n")
}

// EmptyMessage is the one sentence an empty list renders, "No <resource>
// found." with its newline, the whole response of a list with nothing in it.
// The resource is a plural noun the formatter names ("merge requests",
// "protected branches"). It replaces the heading rather than sitting under
// it: a heading counting zero above a sentence saying so said it twice.
func EmptyMessage(resource string) string {
	return "No " + resource + " found.\n"
}

// emptyResult renders the empty-list message a shared renderer was configured
// with as the whole response, ending in exactly one newline whichever way the
// caller spelled it.
func emptyResult(message string) string {
	return strings.TrimRight(message, "\r\n") + "\n"
}

// MdUserHandle renders a username as the "@handle" GitLab shows, escaped for
// a card row or a cell, or nothing for an empty name, so a card never shows a
// bare "@".
func MdUserHandle(username string) string {
	if blank(username) {
		return ""
	}
	return "@" + EscapeMdTableCell(username)
}

// MdUserLink renders a username as its handle linked to the user's profile,
// through [MdTitleLink], the escaped handle alone when the profile URL is
// empty, and nothing for an empty name.
func MdUserLink(username, webURL string) string {
	if blank(username) {
		return ""
	}
	return MdTitleLink("@"+username, webURL)
}

// HintAction composes a next-step hint that names an action by its canonical
// catalog ID, "Use action 'issue.update' to change this issue". The dynamic
// surface executes that ID as it is written. The meta and individual surfaces
// do not accept it: a meta tool's action argument takes the action's name
// within that tool, and an individual tool is named by its own declared name,
// which no rule derives from the ID (issue 1325). Those two surfaces register
// their dispatchers' formatters through [WithResolvedNextSteps], which
// rewrites the hint into the call they accept before the result leaves the
// server, so a hint is written once, here, in the one form every surface can
// be resolved from.
func HintAction(actionID, purpose string) string {
	return "Use action '" + actionID + "' to " + purpose
}

// nextStepIDPattern matches the ways a next step names an action by its
// canonical ID: the call [HintAction] writes, "Use action '<id>'", with the
// case of its first letter as the first submatch and the ID as the second, a
// sentence's own "use action '<id>'" included; an ID in single quotes, as the
// third; an ID in backticks, as the fourth; and an ID spelled as a plain word,
// as the fifth. The quotes are part of the match so that a quoted ID is
// rewritten whole rather than inside them. A dotted word that is no ID (a file
// name, a version, a host) matches the last form too, and is left as it was
// because no resolver answers for it. A bare action name carries no dot and is
// not matched: it names an action within a meta tool, and no resolver could
// say which tool.
var nextStepIDPattern = regexp.MustCompile(strings.Join([]string{
	`([Uu])se action '([a-z0-9_]+\.[a-z0-9_]+)'`,
	`'([a-z0-9_]+\.[a-z0-9_]+)'`,
	"`([a-z0-9_]+\\.[a-z0-9_]+)`",
	`([a-z0-9_]+\.[a-z0-9_]+)`,
}, "|"))

// ActionCallResolver answers how the serving surface calls the action a
// canonical ID names, as the words that follow "Use" in a next step, and
// whether that surface serves the action at all.
type ActionCallResolver func(actionID string) (call string, ok bool)

// WithResolvedNextSteps returns format with every canonical ID the next steps
// of its result name rewritten by resolve: "Use action 'issue.update' to
// change this issue" becomes "Use gitlab_issue with action 'update' to ..."
// on the meta surface and "Use gitlab_issue_update to ..." on the individual
// one (issue 1325), and an ID a step quotes in backticks becomes the same
// call. Because [FinishToolResult] reads the next_steps of the structured
// output from that text, both carry the rewritten call. A step naming an
// action the surface does not serve is left as it was written, and a nil
// resolve returns format unchanged, which is what the dynamic surface, whose
// tool takes the canonical ID, registers.
func WithResolvedNextSteps(format FormatResultFunc, resolve ActionCallResolver) FormatResultFunc {
	if resolve == nil {
		return format
	}
	return func(result any) *mcp.CallToolResult {
		callResult := format(result)
		if callResult == nil {
			return nil
		}
		for _, content := range callResult.Content {
			if text, ok := content.(*mcp.TextContent); ok {
				text.Text = ResolveNextSteps(text.Text, resolve)
			}
		}
		return callResult
	}
}

// ResolveNextSteps rewrites by resolve every canonical ID the guidance section
// of text names, leaving an ID resolve does not answer as it was.
//
// Only the section the server wrote is rewritten, the one [ExtractHints]
// reads. A result carries GitLab's bytes as well, a repository file, an issue
// body, a job log, and a call spelled in one of them is that content:
// rewriting it would hand the caller text that is not what GitLab holds.
func ResolveNextSteps(text string, resolve ActionCallResolver) string {
	start, end, ok := serverHintsBullets(text)
	if !ok {
		return text
	}
	bullets := nextStepIDPattern.ReplaceAllStringFunc(text[start:end], func(mention string) string {
		match := nextStepIDPattern.FindStringSubmatch(mention)
		prefix, id := "", match[3]+match[4]+match[5]
		if match[2] != "" {
			prefix, id = match[1]+"se ", match[2]
		}
		if call, served := resolve(id); served {
			return prefix + call
		}
		return mention
	})
	return text[:start] + bullets + text[end:]
}

// WriteHookSecretKeys writes the tables of a webhook's URL variables and
// custom headers, keys only, with every value redacted: both are secrets
// GitLab itself never sends back, and the key is what a reader needs to
// know which ones are set. Either list may be empty, in which case its table
// is not written.
func WriteHookSecretKeys(b *strings.Builder, urlVariableKeys, customHeaderKeys []string) {
	writeRedactedKeyTable(b, "URL Variables", urlVariableKeys)
	writeRedactedKeyTable(b, "Custom Headers", customHeaderKeys)
}

// writeRedactedKeyTable writes one Key/Value table under an H3, every value
// [RedactedSecretValue].
func writeRedactedKeyTable(b *strings.Builder, title string, keys []string) {
	if len(keys) == 0 {
		return
	}
	endBlock(b)
	fmt.Fprintf(b, "### %s\n\n", title)
	b.WriteString(MarkdownTableHeader("Key", "Value"))
	for _, key := range keys {
		b.WriteString(MarkdownTableRow(EscapeMdTableCell(key), RedactedSecretValue))
	}
}

// SeverityBadge renders a vulnerability or finding severity as its color
// glyph and the level in capitals, the one badge the security domains share.
// A level the table does not know is rendered escaped, since it is a value
// GitLab sent.
func SeverityBadge(severity string) string {
	switch strings.ToUpper(strings.TrimSpace(severity)) {
	case "CRITICAL":
		return EmojiRed + " CRITICAL"
	case "HIGH":
		return EmojiOrange + " HIGH"
	case "MEDIUM":
		return EmojiYellow + " MEDIUM"
	case "LOW":
		return EmojiBlue + " LOW"
	case "INFO":
		return EmojiInfo + " INFO"
	case "UNKNOWN":
		return EmojiQuestion + " UNKNOWN"
	default:
		return EscapeMdTableCell(severity)
	}
}

// mapSlice applies f to every element of in, the one mapping the shared
// renderers used to spell six times over.
func mapSlice[T, U any](in []T, f func(T) U) []U {
	out := make([]U, 0, len(in))
	for _, v := range in {
		out = append(out, f(v))
	}
	return out
}

// endBlock leaves the builder empty or ending in a blank line, whatever it
// ends with now, so what is written next opens a block of its own rather than
// continuing the last line as a lazy paragraph or a table row.
func endBlock(b *strings.Builder) {
	written := b.String()
	if written == "" || strings.HasSuffix(written, "\n\n") {
		return
	}
	if strings.HasSuffix(written, "\n") {
		b.WriteString("\n")
		return
	}
	b.WriteString("\n\n")
}

// MarkdownTableHeader returns a Markdown table header followed by a standard
// separator row for the supplied column labels.
func MarkdownTableHeader(columns ...string) string {
	if len(columns) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(markdownTableLine(columns))
	b.WriteString(markdownTableSeparator(len(columns)))
	return b.String()
}

// markdownTableSeparator returns a standard left-aligned Markdown separator
// row for the requested number of columns.
func markdownTableSeparator(columns int) string {
	if columns <= 0 {
		return ""
	}

	parts := make([]string, columns)
	for i := range parts {
		parts[i] = "---"
	}
	return markdownTableLine(parts)
}

// MarkdownTableRow returns a Markdown table row for the supplied cell values.
func MarkdownTableRow(cells ...string) string {
	if len(cells) == 0 {
		return ""
	}
	return markdownTableLine(cells)
}

// StorageMoveEntityMarkdown carries the optional GitLab resource associated
// with a repository storage move.
type StorageMoveEntityMarkdown struct {
	Label string
	Name  string
	URL   string
	ID    int64
}

// StorageMoveMarkdown carries the common fields rendered by repository storage
// move tools at group, snippet, and other resource scopes.
type StorageMoveMarkdown struct {
	ID                     int64
	State                  string
	SourceStorageName      string
	DestinationStorageName string
	CreatedAt              time.Time
	Entity                 *StorageMoveEntityMarkdown
}

// NewStorageMoveEntityMarkdown builds the optional entity view model for a
// repository storage move.
func NewStorageMoveEntityMarkdown(label, name, url string, id int64) *StorageMoveEntityMarkdown {
	return &StorageMoveEntityMarkdown{
		Label: label,
		Name:  name,
		URL:   url,
		ID:    id,
	}
}

// NewStorageMoveMarkdown builds a shared repository storage move Markdown view
// model without forcing tool packages to duplicate composite literals.
func NewStorageMoveMarkdown(id int64, state, sourceStorageName, destinationStorageName string, createdAt time.Time, entity *StorageMoveEntityMarkdown) StorageMoveMarkdown {
	return StorageMoveMarkdown{
		ID:                     id,
		State:                  state,
		SourceStorageName:      sourceStorageName,
		DestinationStorageName: destinationStorageName,
		CreatedAt:              createdAt,
		Entity:                 entity,
	}
}

// storageMoveListMarkdownOptions configures the shared storage move list
// renderer.
type storageMoveListMarkdownOptions struct {
	Title        string
	EmptyMessage string
	EntityColumn string
	Pagination   PaginationOutput
}

// FormatStorageMoveDetailMarkdown renders one repository storage move as a
// card: the identity and state rows, the two storages, the creation time in
// the display form, and the moved entity as a link with its ID.
func FormatStorageMoveDetailMarkdown(move StorageMoveMarkdown, title string, hints ...string) string {
	var b strings.Builder
	c := NewCard(&b, fmt.Sprintf("%s #%d", title, move.ID))
	c.Int("ID", move.ID)
	c.Field("State", move.State)
	c.Field("Source", move.SourceStorageName)
	c.Field("Destination", move.DestinationStorageName)
	c.Time("Created", RFC3339(move.CreatedAt))
	if move.Entity != nil {
		c.Markdown(move.Entity.Label, storageMoveEntityCell(*move.Entity, true))
	}
	c.End(hints...)
	return b.String()
}

// formatStorageMoveListMarkdown renders repository storage moves as a Markdown
// table with the domain-specific entity column supplied by the caller.
func formatStorageMoveListMarkdown(moves []StorageMoveMarkdown, opts storageMoveListMarkdownOptions) string {
	if len(moves) == 0 {
		return emptyResult(opts.EmptyMessage)
	}
	var b strings.Builder
	WriteListHeading(&b, opts.Title, len(moves), opts.Pagination)
	b.WriteString(MarkdownTableHeader("ID", "State", "Source", "Destination", opts.EntityColumn, "Created"))
	linked := false
	for _, move := range moves {
		entity := ""
		if move.Entity != nil {
			entity = storageMoveEntityCell(*move.Entity, false)
			linked = linked || move.Entity.URL != ""
		}
		b.WriteString(MarkdownTableRow(
			strconv.FormatInt(move.ID, 10),
			EscapeMdTableCell(move.State),
			EscapeMdTableCell(move.SourceStorageName),
			EscapeMdTableCell(move.DestinationStorageName),
			entity,
			FormatTimeValue(move.CreatedAt),
		))
	}
	WriteListFooter(&b, opts.Pagination, linked)
	return b.String()
}

// FormatStorageMoveCollectionMarkdown maps package-specific storage moves and
// renders them as a shared Markdown list.
func FormatStorageMoveCollectionMarkdown[T any](moves []T, pagination PaginationOutput, convert func(T) StorageMoveMarkdown, title, emptyMessage, entityColumn string) string {
	return formatStorageMoveListMarkdown(mapSlice(moves, convert), storageMoveListMarkdownOptions{
		Title:        title,
		EmptyMessage: emptyMessage,
		EntityColumn: entityColumn,
		Pagination:   pagination,
	})
}

func storageMoveEntityCell(entity StorageMoveEntityMarkdown, includeID bool) string {
	// The name is a group name or a snippet title, and the cell escaper leaves
	// the brackets alone, so a title of "Fix login](http://attacker.invalid/x)"
	// closed the label of the link written around it here. MdTitleLink escapes
	// both halves and returns the bare escaped name when there is no URL,
	// which is the shape this used to build by hand.
	name := MdTitleLink(entity.Name, entity.URL)
	if includeID {
		return fmt.Sprintf("%s (ID: %d)", name, entity.ID)
	}
	return name
}

// CICDVariableMarkdown carries the common fields rendered by GitLab CI/CD
// variable tools at project, group, and instance scopes.
type CICDVariableMarkdown struct {
	Key              string
	Value            string
	VariableType     string
	Protected        bool
	Masked           bool
	Hidden           bool
	Raw              bool
	EnvironmentScope string
	Description      string
}

// CICDVariableFlags groups boolean CI/CD variable attributes for Markdown
// view-model construction.
type CICDVariableFlags struct {
	Protected bool
	Masked    bool
	Hidden    bool
	Raw       bool
}

// NewCICDVariableMarkdown builds a shared Markdown view model for CI/CD
// variables without forcing tool packages to duplicate composite literals.
func NewCICDVariableMarkdown(key, value, variableType string, flags CICDVariableFlags, environmentScope, description string) CICDVariableMarkdown {
	return CICDVariableMarkdown{
		Key:              key,
		Value:            value,
		VariableType:     variableType,
		Protected:        flags.Protected,
		Masked:           flags.Masked,
		Hidden:           flags.Hidden,
		Raw:              flags.Raw,
		EnvironmentScope: environmentScope,
		Description:      description,
	}
}

// cicdVariableMarkdownOptions configures the shared CI/CD variable detail
// renderer.
type cicdVariableMarkdownOptions struct {
	Title                   string
	IncludeEnvironmentScope bool
	Hints                   []string
}

// maskedVariableValue stands in for the value of a masked or hidden variable,
// which GitLab shows nowhere and this server shows nowhere either.
const maskedVariableValue = "[masked]"

// formatCICDVariableMarkdown renders a single CI/CD variable as a card. A
// variable with no key renders nothing: there is no such variable.
func formatCICDVariableMarkdown(v CICDVariableMarkdown, opts cicdVariableMarkdownOptions) string {
	if v.Key == "" {
		return ""
	}
	var b strings.Builder
	c := NewCard(&b, opts.Title+": "+v.Key)
	c.Field("Type", v.VariableType)
	c.Bool("Protected", v.Protected)
	c.Bool("Masked", v.Masked)
	if v.Hidden {
		c.Bool("Hidden", true)
	}
	c.Bool("Raw", v.Raw)
	if opts.IncludeEnvironmentScope {
		c.Field("Environment Scope", v.EnvironmentScope)
	}
	c.Text("Description", v.Description)
	// Masked and hidden are separate GitLab flags and either withholds the
	// value: a hidden variable is never shown again in GitLab's own UI whether
	// or not it is also masked.
	if v.Masked || v.Hidden {
		c.Markdown("Value", maskedVariableValue)
	} else {
		c.Field("Value", v.Value)
	}
	c.End(opts.Hints...)
	return b.String()
}

// FormatCICDVariableDetailMarkdown renders a CI/CD variable as the card the
// project, group and instance variables share, closed with the next steps the
// caller names. The hints are the caller's because the actions that update
// and delete a variable differ by scope (ci_variable.update,
// ci_variable.group_update, ci_variable.instance_update), and a card shared
// by all three cannot name one of them for the other two.
func FormatCICDVariableDetailMarkdown(v CICDVariableMarkdown, title string, includeEnvironmentScope bool, hints ...string) string {
	return formatCICDVariableMarkdown(v, cicdVariableMarkdownOptions{
		Title:                   title,
		IncludeEnvironmentScope: includeEnvironmentScope,
		Hints:                   hints,
	})
}

// cicdVariableListMarkdownOptions configures the shared CI/CD variable list
// renderer.
type cicdVariableListMarkdownOptions struct {
	Title                   string
	EmptyMessage            string
	IncludeEnvironmentScope bool
	Hints                   []string
}

// formatCICDVariableListMarkdown renders CI/CD variables as a Markdown table.
// The table carries no link, so the footer carries no instruction to keep
// them.
func formatCICDVariableListMarkdown(variables []CICDVariableMarkdown, pagination PaginationOutput, opts cicdVariableListMarkdownOptions) string {
	if len(variables) == 0 {
		return emptyResult(opts.EmptyMessage)
	}
	var b strings.Builder
	WriteListHeading(&b, opts.Title, len(variables), pagination)
	if opts.IncludeEnvironmentScope {
		b.WriteString(MarkdownTableHeader("Key", "Type", "Protected", "Masked", "Scope"))
	} else {
		b.WriteString(MarkdownTableHeader("Key", "Type", "Protected", "Masked"))
	}
	for _, v := range variables {
		cells := []string{
			EscapeMdTableCell(v.Key),
			EscapeMdTableCell(v.VariableType),
			BoolEmoji(v.Protected),
			BoolEmoji(v.Masked),
		}
		if opts.IncludeEnvironmentScope {
			cells = append(cells, EscapeMdTableCell(v.EnvironmentScope))
		}
		b.WriteString(MarkdownTableRow(cells...))
	}
	WriteListFooter(&b, pagination, false, opts.Hints...)
	return b.String()
}

// FormatCICDVariableCollectionMarkdown maps package-specific CI/CD variable
// outputs and renders them as a shared Markdown list.
func FormatCICDVariableCollectionMarkdown[T any](variables []T, pagination PaginationOutput, convert func(T) CICDVariableMarkdown, title, emptyMessage string, includeEnvironmentScope bool, hints ...string) string {
	return formatCICDVariableListMarkdown(mapSlice(variables, convert), pagination, cicdVariableListMarkdownOptions{
		Title:                   title,
		EmptyMessage:            emptyMessage,
		IncludeEnvironmentScope: includeEnvironmentScope,
		Hints:                   hints,
	})
}

// DiscussionNoteMarkdown is the note of a discussion thread, which is a
// GitLab note like any other and is rendered by the same view model: the two
// used to be separate types with renderers that disagreed on the heading, the
// author's spelling and the body's label, and the discussion one carried no
// resolution state, which kept the merge request and commit discussion
// packages from adopting it at all.
type DiscussionNoteMarkdown = NoteMarkdown

// NewDiscussionNoteMarkdown builds the note view model from the four fields a
// discussion note always carries.
func NewDiscussionNoteMarkdown(id int64, body, author, createdAt string) NoteMarkdown {
	return NoteMarkdown{ID: id, Body: body, Author: author, CreatedAt: createdAt}
}

// DiscussionMarkdown carries common discussion fields for Markdown responses.
type DiscussionMarkdown struct {
	ID    string
	Notes []NoteMarkdown
	// QuickActions is what the mutation that opened the thread reported about
	// the quick actions its first note carried, nil otherwise.
	QuickActions *QuickActionsStatusOutput
}

// DiscussionRenderer stores stable labels and hints for a discussion family so
// package formatters can avoid repeating identical rendering glue.
type DiscussionRenderer struct {
	ListTitle       string
	EmptyMessage    string
	ListHints       []string
	DiscussionHints []string
	NoteHints       []string
}

// NewDiscussionRenderer builds a renderer for discussion tool families that use
// one hint for each list, discussion, and note view.
func NewDiscussionRenderer(listTitle, emptyMessage, listHint, discussionHint, noteHint string) DiscussionRenderer {
	return DiscussionRenderer{
		ListTitle:       listTitle,
		EmptyMessage:    emptyMessage,
		ListHints:       []string{listHint},
		DiscussionHints: []string{discussionHint},
		NoteHints:       []string{noteHint},
	}
}

// FormatRESTList renders REST discussion threads with offset pagination.
func (r DiscussionRenderer) FormatRESTList(discussions []DiscussionMarkdown, pagination PaginationOutput) string {
	return formatDiscussionListMarkdown(discussions, discussionListMarkdownOptions{
		Title:        r.ListTitle,
		EmptyMessage: r.EmptyMessage,
		Pagination:   pagination,
		Hints:        r.ListHints,
	})
}

// formatGraphQLList renders GraphQL discussion threads with cursor pagination.
func (r DiscussionRenderer) formatGraphQLList(discussions []DiscussionMarkdown, pagination GraphQLPaginationOutput) string {
	return formatDiscussionListMarkdown(discussions, discussionListMarkdownOptions{
		Title:             r.ListTitle,
		EmptyMessage:      r.EmptyMessage,
		GraphQLPagination: &pagination,
		Hints:             r.ListHints,
	})
}

// FormatGraphQLForwardList renders GraphQL discussion threads from a
// connection that only pages forward, so the summary line names no previous
// page.
func (r DiscussionRenderer) FormatGraphQLForwardList(discussions []DiscussionMarkdown, pagination GraphQLForwardPaginationOutput) string {
	return r.formatGraphQLList(discussions, GraphQLPaginationOutput{
		HasNextPage: pagination.HasNextPage,
		EndCursor:   pagination.EndCursor,
	})
}

// FormatDiscussion renders a single discussion using the renderer hints.
func (r DiscussionRenderer) FormatDiscussion(discussion DiscussionMarkdown) string {
	return FormatDiscussionMarkdown(discussion, r.DiscussionHints...)
}

// FormatNote renders a single discussion note using the renderer hints, as
// the note card every note tool renders.
func (r DiscussionRenderer) FormatNote(note NoteMarkdown) string {
	return FormatNoteMarkdown(note, NoteMarkdownOptions{
		Title:             discussionNoteTitle,
		IncludeResolvable: true,
		Hints:             r.NoteHints,
	})
}

// discussionNoteTitle is the heading a discussion note card opens with, the
// same across the REST and GraphQL discussion families.
const discussionNoteTitle = "Discussion Note"

// NewDiscussionMarkdown builds a shared Markdown view model for discussion
// threads.
func NewDiscussionMarkdown(id string, notes []NoteMarkdown) DiscussionMarkdown {
	return DiscussionMarkdown{ID: id, Notes: notes}
}

// DiscussionMarkdowns maps package-specific discussion outputs to the shared
// discussion Markdown view model.
func DiscussionMarkdowns[T any](discussions []T, convert func(T) DiscussionMarkdown) []DiscussionMarkdown {
	return mapSlice(discussions, convert)
}

// discussionListMarkdownOptions configures shared discussion list rendering.
type discussionListMarkdownOptions struct {
	Title             string
	EmptyMessage      string
	Pagination        PaginationOutput
	GraphQLPagination *GraphQLPaginationOutput
	Hints             []string
}

// formatDiscussionListMarkdown renders discussion threads as Markdown: the
// list heading, one H3 per thread with its notes quoted under their authors,
// the pagination the call used, and the hints. The threads carry no link, so
// the footer carries no instruction to keep them.
//
// The thread id goes through the heading escaper rather than being declared
// safe for its shape. It is a digest in every response GitLab sends today, and
// the declaration said so, which made the containment of the four discussion
// domains a fact about GitLab's ids rather than about this renderer: a thread
// id that was ever anything else wrote its own heading, its own list item or
// the server's guidance section into the list, and reached the page as raw
// HTML. The escaper costs nothing on a digest and renders it unchanged.
func formatDiscussionListMarkdown(discussions []DiscussionMarkdown, opts discussionListMarkdownOptions) string {
	if len(discussions) == 0 {
		return emptyResult(opts.EmptyMessage)
	}
	var b strings.Builder
	if opts.GraphQLPagination == nil {
		WriteListHeading(&b, opts.Title, len(discussions), opts.Pagination)
	} else {
		// A keyset connection counts nothing it has not walked, so the heading
		// carries the count shown and the cursor line at the bottom says
		// whether more follow.
		WriteListHeading(&b, opts.Title, len(discussions), PaginationOutput{})
	}
	for _, discussion := range discussions {
		fmt.Fprintf(&b, "### Discussion %s\n", EscapeMdHeading(discussion.ID))
		writeDiscussionNotes(&b, discussion.Notes)
		b.WriteString("\n")
	}
	if opts.GraphQLPagination != nil {
		WriteGraphQLPagination(&b, *opts.GraphQLPagination, len(discussions))
	} else {
		WritePagination(&b, opts.Pagination)
	}
	WriteHints(&b, withoutPreserveLinks(opts.Hints)...)
	return b.String()
}

// FormatRESTDiscussionListMarkdown maps REST discussion outputs and renders
// them with offset pagination metadata.
func FormatRESTDiscussionListMarkdown[T any](discussions []T, pagination PaginationOutput, convert func(T) DiscussionMarkdown, title, emptyMessage string, hints ...string) string {
	return formatDiscussionListMarkdown(mapSlice(discussions, convert), discussionListMarkdownOptions{
		Title:        title,
		EmptyMessage: emptyMessage,
		Pagination:   pagination,
		Hints:        hints,
	})
}

// FormatDiscussionMarkdown renders a single discussion thread as the card of
// one thread: the heading the card writer escapes, the thread's notes quoted
// under their authors, and the hints last. The notes are a collection the
// reader reads rather than a table of columns, so they keep the shape
// [writeDiscussionNotes] gives them.
//
// The thread id reaches this renderer as a field of the result rather than as
// a literal the server wrote, and a heading is the one line where a value that
// is not a digest would open a tag, so the card's heading escaper is what
// contains it.
func FormatDiscussionMarkdown(discussion DiscussionMarkdown, hints ...string) string {
	var b strings.Builder
	c := NewCard(&b, "Discussion "+discussion.ID)
	writeDiscussionNotes(&b, discussion.Notes)
	writeQuickActionsSection(c, discussion.QuickActions)
	c.End(hints...)
	return b.String()
}

// writeDiscussionNotes renders each note in a thread as a list item naming
// the author, the time and the note's ID, with the body quoted underneath it.
// The ID is there because it is what every note action takes.
//
// The body used to be interpolated into the item itself, which is the one
// discussion path that did not quote. A note body is written by anybody who
// can comment on the issue or merge request, and printed raw at column 0 it
// could add list items of its own, impersonate a system note, open a heading,
// or forge the server's guidance section.
//
// A body that is one line is escaped before it is quoted, which is the split
// [Card.Text] makes: the quote contains a body's structure and contains
// nothing at all about a raw tag, which a client renders as a live anchor
// wherever it sits, so a one-line body is a value and gets the inline
// escaper. A body that spans lines keeps its own markup inside the quote, as
// every description in the tree does.
//
// A note GitLab synthesizes from a resource event has no ID, so it is named
// by its global ID and as the event it is, rather than as note 0.
func writeDiscussionNotes(b *strings.Builder, notes []NoteMarkdown) {
	for _, note := range notes {
		ref := "note " + strconv.FormatInt(note.ID, 10)
		if note.EventGID != "" {
			ref = "resource event " + EscapeMdTableCell(note.EventGID)
		}
		fmt.Fprintf(b, "- **@%s** (%s, %s):\n", EscapeMdTableCell(note.Author), FormatTime(note.CreatedAt), ref)
		body := note.Body
		if !strings.ContainsAny(body, "\r\n") {
			body = cardInline(body)
		}
		quoted := WrapGFMBody(body)
		if quoted == "" {
			continue
		}
		// Indented so the quote belongs to the list item rather than ending
		// the list.
		for line := range strings.SplitSeq(quoted, "\n") {
			b.WriteString("  ")
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
}

// TemplateMarkdown carries common fields rendered by template list tools.
type TemplateMarkdown struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// TemplateRenderer stores the stable labels and hints for a GitLab template
// family so package formatters can avoid repeating identical rendering glue.
type TemplateRenderer struct {
	ListTitle    string
	EmptyMessage string
	ListHint     string
	DetailTitle  string
	Language     string
	DetailHint   string
}

// NewTemplateRenderer builds a renderer for a GitLab template family.
func NewTemplateRenderer(listTitle, emptyMessage, listHint, detailTitle, language, detailHint string) TemplateRenderer {
	return TemplateRenderer{
		ListTitle:    listTitle,
		EmptyMessage: emptyMessage,
		ListHint:     listHint,
		DetailTitle:  detailTitle,
		Language:     language,
		DetailHint:   detailHint,
	}
}

// FormatList renders a GitLab template list with the renderer configuration,
// as the two-column form of [FormatTemplateAttributeListMarkdown]: one table
// renderer serves the families with an attribute column and the ones
// without, so they cannot disagree on the heading, the empty form or the
// footer.
func (r TemplateRenderer) FormatList(templates []TemplateMarkdown, pagination PaginationOutput) string {
	items := mapSlice(templates, func(t TemplateMarkdown) TemplateAttributeListMarkdownItem {
		return TemplateAttributeListMarkdownItem{Key: t.Key, Name: t.Name}
	})
	return FormatTemplateAttributeListMarkdown(items, TemplateAttributeListMarkdownOptions{
		Title:        r.ListTitle,
		EmptyMessage: r.EmptyMessage,
		Pagination:   pagination,
		Hints:        []string{r.ListHint},
	})
}

// FormatContent renders a single GitLab template body with the renderer
// configuration.
func (r TemplateRenderer) FormatContent(name, content string) string {
	return FormatTemplateContentMarkdown(r.DetailTitle, name, r.Language, content, r.DetailHint)
}

// FormatTemplateContentMarkdown renders a GitLab template body as a card
// whose only content is the body inside a fenced code block, through
// [Card.Fence], which sizes the fence past the longest backtick run in the
// body. On an instance with custom file templates the set is served out of a
// designated project, so the name is a repository file name somebody chose,
// and the heading is escaped as every card heading is.
func FormatTemplateContentMarkdown(title, name, language, content string, hints ...string) string {
	var b strings.Builder
	c := NewCard(&b, title+": "+name)
	c.Fence("", language, content)
	c.End(hints...)
	return b.String()
}

// MarkdownCodeFence returns a backtick fence long enough to contain content:
// three backticks, or one more than the longest run inside it.
//
// A fixed three-backtick fence is closed by any content that contains one, and
// the content here is a repository file, a job log, a snippet or a diff,
// written by whoever can push a branch or run a pipeline. Everything after the
// run they wrote renders as live Markdown at the top level of the response:
// headings, links, and the server's own guidance section. Sizing the fence to
// the body is the rule Markdown itself uses for nesting code, and it is why
// this helper exists rather than a literal.
func MarkdownCodeFence(content string) string {
	longestRun := 0
	currentRun := 0
	for _, char := range content {
		if char == '`' {
			currentRun++
			longestRun = max(longestRun, currentRun)
			continue
		}
		currentRun = 0
	}
	fenceLength := max(3, longestRun+1)
	return strings.Repeat("`", fenceLength)
}

// MarkdownFencedBlock renders content as a complete fenced code block: a fence
// sized by [MarkdownCodeFence], the info string, the body, and the matching
// closing fence on its own line. Pass an empty language for a bare fence.
//
// Prefer it over writing a fence by hand wherever the body is GitLab-authored.
func MarkdownFencedBlock(language, content string) string {
	fence := MarkdownCodeFence(content)
	var b strings.Builder
	b.WriteString(fence)
	b.WriteString(sanitizeFenceInfo(language))
	b.WriteString("\n")
	b.WriteString(content)
	if content != "" && !strings.HasSuffix(content, "\n") {
		b.WriteString("\n")
	}
	b.WriteString(fence)
	b.WriteString("\n")
	return b.String()
}

// fenceInfoSanitizer strips the characters that would let an info string end
// its own fence or start a line of its own.
var fenceInfoSanitizer = strings.NewReplacer("`", "", "\r", "", "\n", "")

// sanitizeFenceInfo renders a language name as a code fence's info string.
func sanitizeFenceInfo(language string) string {
	return fenceInfoSanitizer.Replace(StripControlBytes(language))
}

// NoteMarkdown carries the fields every GitLab note renders with, whether it
// stands alone or sits in a discussion thread: issue, merge request, snippet,
// epic and commit notes alike.
type NoteMarkdown struct {
	ID         int64
	Body       string
	Author     string
	CreatedAt  string
	System     bool
	Internal   bool
	Resolvable bool
	Resolved   bool
	ResolvedBy string
	// QuickActions is what a note mutation reported about the quick actions
	// the body carried, nil for a note read back or a body that carried none.
	QuickActions *QuickActionsStatusOutput
	// EventGID is the global ID of a note GitLab synthesizes from a resource
	// event (a label, state, milestone, iteration or weight change), which
	// has no numeric ID: such a note is named by it, and "" names the note by
	// ID as every other note is.
	EventGID string
}

// NoteMarkdownFlags groups boolean note attributes for Markdown view-model
// construction.
type NoteMarkdownFlags struct {
	System     bool
	Internal   bool
	Resolvable bool
	Resolved   bool
}

// NewNoteMarkdown builds a shared Markdown view model for GitLab notes.
func NewNoteMarkdown(id int64, body, author, createdAt string, flags NoteMarkdownFlags, resolvedBy string) NoteMarkdown {
	return NoteMarkdown{
		ID:         id,
		Body:       body,
		Author:     author,
		CreatedAt:  createdAt,
		System:     flags.System,
		Internal:   flags.Internal,
		Resolvable: flags.Resolvable,
		Resolved:   flags.Resolved,
		ResolvedBy: resolvedBy,
	}
}

// NoteMarkdowns maps package-specific note outputs to the shared note Markdown
// view model.
func NoteMarkdowns[T any](notes []T, convert func(T) NoteMarkdown) []NoteMarkdown {
	return mapSlice(notes, convert)
}

// NoteMarkdownOptions configures shared note detail rendering.
type NoteMarkdownOptions struct {
	Title             string
	IncludeInternal   bool
	IncludeResolvable bool
	// QuickActionMessages are GitLab's messages about the quick actions in the
	// body of a note it kept, the refusals among them and not told apart.
	QuickActionMessages []string
	Hints               []string
}

// FormatNoteMarkdown renders a single GitLab note as a card: the author as a
// handle, the time, the flags that hold, the resolution state when the domain
// has one, the body as the card's long text, quoted under its label when it
// spans more than one line, and what the quick actions in the body did when
// a mutation reported it.
//
// A note GitLab synthesizes from a resource event has no ID, so its card is
// headed by its global ID and says why no note action takes it. A note with
// neither, which no answer GitLab sends for a kept note carries, is headed
// by its title alone rather than as a note #0.
func FormatNoteMarkdown(note NoteMarkdown, opts NoteMarkdownOptions) string {
	var b strings.Builder
	heading := opts.Title
	switch {
	case note.EventGID != "":
		heading = opts.Title + " " + note.EventGID
	case note.ID != 0:
		heading = fmt.Sprintf("%s #%d", opts.Title, note.ID)
	}
	c := NewCard(&b, heading)
	c.Markdown("Author", MdUserHandle(note.Author))
	c.Time("Created", note.CreatedAt)
	c.Flag("", "System note", note.System)
	c.Flag("", "Internal note", opts.IncludeInternal && note.Internal)
	if opts.IncludeResolvable && note.Resolvable {
		resolved := "unresolved"
		if note.Resolved {
			resolved = "resolved"
		}
		c.Field("Resolvable", resolved)
		c.Markdown("Resolved By", MdUserHandle(note.ResolvedBy))
	}
	c.Text("Body", note.Body)
	c.Text("Quick Actions", strings.Join(opts.QuickActionMessages, "\n"))
	writeQuickActionsSection(c, note.QuickActions)
	if note.EventGID != "" {
		c.Note(resourceEventNote)
	}
	c.End(opts.Hints...)
	return b.String()
}

// resourceEventNote is the sentence a resource event's card carries: the ID
// every note action takes is the one thing such a note does not have.
const resourceEventNote = "GitLab records this resource event as a note with no note ID, so no note action can read, edit or delete it."

// quickActionsOnlyNote is the sentence a card opens with when a body held
// nothing but quick actions and GitLab therefore kept no note.
const quickActionsOnlyNote = "The body held only quick actions, so GitLab ran them and kept no note."

// FormatQuickActionsOnlyMarkdown renders the answer to a note mutation whose
// body held nothing but quick actions: GitLab ran them and kept no note, so
// there is no note to show, only what the commands did. title names the kind
// of note the caller asked for ("Epic Note").
func FormatQuickActionsOnlyMarkdown(title string, status QuickActionsStatusOutput, hints ...string) string {
	var b strings.Builder
	c := NewCard(&b, title+": quick actions only")
	c.Note(quickActionsOnlyNote)
	writeQuickActionsRows(c, status)
	c.End(hints...)
	return b.String()
}

// quickActionsEditNote is the sentence a card opens with when an edit's new
// body held nothing but quick actions: GitLab ran them and deleted the note
// being edited, so the ID the caller holds names nothing any more.
const quickActionsEditNote = "The new body held only quick actions, so GitLab ran them and deleted note %d, the note this edit was given. It no longer exists, so no note action can read, edit or delete it."

// FormatNoteCommandsOnlyMarkdown renders the answer to a REST note write
// whose body held only quick actions. For a create or a reply, deletedNoteID
// is 0 and the card is [FormatQuickActionsOnlyMarkdown]'s. For an edit it is
// the note the edit was given, which GitLab deleted (see [CapturedNoteEdit]),
// and the card says so and names it, since "kept no note" would read as the
// note being left as it was.
func FormatNoteCommandsOnlyMarkdown(title string, deletedNoteID int64, status QuickActionsStatusOutput, hints ...string) string {
	if deletedNoteID == 0 {
		return FormatQuickActionsOnlyMarkdown(title, status, hints...)
	}
	var b strings.Builder
	c := NewCard(&b, fmt.Sprintf("%s #%d deleted: quick actions only", title, deletedNoteID))
	c.Note(fmt.Sprintf(quickActionsEditNote, deletedNoteID))
	writeQuickActionsRows(c, status)
	c.End(hints...)
	return b.String()
}

// QuickActionsOnly reports whether status is the answer to a REST note write
// whose body held only quick actions, which GitLab answers with 202 and keeps
// as no note (see [CapturedNoteWrite]), so a formatter renders it with
// [FormatQuickActionsOnlyMarkdown] rather than as a note with ID 0.
func QuickActionsOnly(status *QuickActionsStatusOutput) bool {
	return status != nil && status.CommandsOnly
}

// writeQuickActionsSection writes the quick actions a mutation reported as a
// section of the card, after the object's own rows, or nothing when it
// reported none.
func writeQuickActionsSection(c *Card, status *QuickActionsStatusOutput) {
	if status == nil {
		return
	}
	writeQuickActionsRows(c.Section("Quick Actions"), *status)
}

// writeQuickActionsRows writes the rows of a quick actions status: the
// commands GitLab recognized, what they did, and what they failed to do, each
// under a label of its own so a failure cannot read as applied.
func writeQuickActionsRows(c *Card, status QuickActionsStatusOutput) {
	commands := make([]string, 0, len(status.CommandNames))
	for _, name := range status.CommandNames {
		commands = append(commands, "/"+name)
	}
	c.Field("Commands", strings.Join(commands, ", "))
	c.Text("Applied", strings.Join(status.Messages, "\n"))
	c.Text("Failed", strings.Join(status.ErrorMessages, "\n"))
}

// NoteListMarkdownOptions configures shared note list rendering.
type NoteListMarkdownOptions struct {
	Title           string
	EmptyMessage    string
	IncludeInternal bool
	Hints           []string
}

// FormatNoteListMarkdown renders a list of GitLab notes as a Markdown table.
// The table carries no link, so the footer carries no instruction to keep
// them.
func FormatNoteListMarkdown(notes []NoteMarkdown, pagination PaginationOutput, opts NoteListMarkdownOptions) string {
	if len(notes) == 0 {
		return emptyResult(opts.EmptyMessage)
	}
	var b strings.Builder
	WriteListHeading(&b, opts.Title, len(notes), pagination)
	if opts.IncludeInternal {
		b.WriteString(MarkdownTableHeader("ID", "Author", "Created", "System", "Internal"))
	} else {
		b.WriteString(MarkdownTableHeader("ID", "Author", "Created", "System"))
	}
	for _, note := range notes {
		cells := []string{
			strconv.FormatInt(note.ID, 10),
			EscapeMdTableCell(note.Author),
			FormatTime(note.CreatedAt),
			BoolEmoji(note.System),
		}
		if opts.IncludeInternal {
			cells = append(cells, BoolEmoji(note.Internal))
		}
		b.WriteString(MarkdownTableRow(cells...))
	}
	WriteListFooter(&b, pagination, false, opts.Hints...)
	return b.String()
}

// markdownTableLine writes one pipe-table row, cells separated by " | ".
//
// strings.Join sizes the result from the cells themselves. The hand-rolled
// builder this replaced grew by a guess (eight bytes a cell plus four), which
// no output could tell apart from any other guess: a builder that guesses low
// simply grows again.
func markdownTableLine(cells []string) string {
	return "| " + strings.Join(cells, " | ") + " |\n"
}

// ToolResultWithMarkdown wraps a Markdown string into a CallToolResult
// with a single TextContent entry annotated for assistant-only audience.
// This prevents MCP clients (e.g. VS Code) from displaying raw Markdown
// inline: the LLM processes it and presents formatted output to the user.
// The text passes through [NormalizeResultMarkdown], as every rendered
// response does.
func ToolResultWithMarkdown(md string) *mcp.CallToolResult {
	return ToolResultAnnotated(md, ContentAssistant)
}

// ToolResultAnnotated wraps a Markdown string into a CallToolResult with
// content annotations that guide MCP clients on audience and priority.
// Pass nil annotations to get the same behavior as ToolResultWithMarkdown.
func ToolResultAnnotated(md string, ann *mcp.Annotations) *mcp.CallToolResult {
	if md == "" {
		return nil
	}
	if ann == nil {
		ann = ContentAssistant
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: NormalizeResultMarkdown(md), Annotations: ann},
		},
	}
}

// ToolResultWithImage creates a CallToolResult containing both a text
// description (metadata) and an ImageContent block with the raw image bytes.
// Multimodal LLMs can "see" the image; text-only LLMs get the metadata. The
// text block carries ann, or the assistant default, and the image block
// carries [ContentUser]: the image is for a person's display, the text for
// the model's reasoning.
func ToolResultWithImage(md string, ann *mcp.Annotations, imageData []byte, mimeType string) *mcp.CallToolResult {
	if ann == nil {
		ann = ContentAssistant
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: NormalizeResultMarkdown(md), Annotations: ann},
			&mcp.ImageContent{Data: imageData, MIMEType: mimeType, Annotations: ContentUser},
		},
	}
}

// MRStateEmoji returns the Markdown emoji for a merge request state.
func MRStateEmoji(state string) string {
	switch state {
	case "opened":
		return EmojiGreen
	case "merged":
		return EmojiPurple
	case "closed":
		return EmojiRed
	default:
		return EmojiQuestion
	}
}

// IssueStateEmoji returns the Markdown emoji for an issue state.
func IssueStateEmoji(state string) string {
	switch state {
	case "opened":
		return EmojiGreen
	case "closed":
		return EmojiRed
	default:
		return EmojiQuestion
	}
}

// pipelineStatusEmojis maps pipeline status strings to their Markdown emoji:
// the states GitLab documents for a pipeline and for a job, including the
// three the repository already advertised without mapping (scheduled,
// preparing, waiting_for_resource) and the two newer ones (canceling,
// waiting_for_callback).
var pipelineStatusEmojis = map[string]string{
	"success":              EmojiSuccess,
	"failed":               EmojiCross,
	"running":              EmojiBlue,
	"pending":              EmojiYellow,
	"canceled":             EmojiStop,
	"cancelled":            EmojiStop,
	"canceling":            EmojiStop,
	"skipped":              EmojiSkip,
	"created":              EmojiNew,
	"manual":               EmojiHand,
	"scheduled":            EmojiCalendar,
	"preparing":            EmojiRefresh,
	"waiting_for_resource": EmojiRefresh,
	"waiting_for_callback": EmojiRefresh,
}

// PipelineStatusEmoji returns the Markdown emoji for a pipeline status.
func PipelineStatusEmoji(status string) string {
	if e, ok := pipelineStatusEmojis[status]; ok {
		return e
	}
	return EmojiQuestion
}

// BoolEmoji returns ✅ for true and ❌ for false.
func BoolEmoji(v bool) string {
	if v {
		return EmojiSuccess
	}
	return EmojiCross
}
