// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// RedactedSecretValue is the standard placeholder for sensitive values that
// must not be exposed through structured output or Markdown renderers.
const RedactedSecretValue = "REDACTED"

// NormalizeText replaces literal escape sequences with real characters.
// MCP clients may send text with literal backslash-n instead of real newlines
// when the JSON transport double-escapes the input.
//
// Replacement order matters to avoid cascading conversions:
//  1. `\\` -> `\`   (double-escaped backslash first, so `\\n` becomes `\` + literal n, not a newline)
//  2. `\r\n` -> `\n` (CRLF before individual CR/LF to avoid double-replacement)
//  3. `\r` -> `\n`   (standalone carriage return)
//  4. `\n` -> newline  (the most common case)
//  5. `\t` -> tab
func NormalizeText(s string) string {
	s = strings.ReplaceAll(s, `\\`, "\\")
	s = strings.ReplaceAll(s, `\r\n`, "\n")
	s = strings.ReplaceAll(s, `\r`, "\n")
	s = strings.ReplaceAll(s, `\n`, "\n")
	s = strings.ReplaceAll(s, `\t`, "\t")
	return s
}

// ansiControlSequence matches an ANSI control sequence (CSI) whole: ESC and
// "[", then the parameter bytes, the intermediate bytes and one final byte,
// which is what a terminal reads as color, erase or cursor movement.
var ansiControlSequence = regexp.MustCompile(`\x1b\[[\x30-\x3f]*[\x20-\x2f]*[\x40-\x7e]`)

// logSectionMarker matches the marker GitLab Runner writes at the start and
// the end of each collapsible section of a job log,
// "section_start:<unix time>:<name>[<options>]" and its carriage return,
// which GitLab's log viewer folds on and every other reader sees as noise.
var logSectionMarker = regexp.MustCompile(`section_(?:start|end):[0-9]+:[A-Za-z0-9_.-]+(?:\[[^\]\r\n]*\])?\r?`)

// runnerLogHeader matches, at the start of the text it is given, the header
// GitLab Runner writes in front of every line of a job log it timestamps
// (FF_TIMESTAMPS): the UTC time to the microsecond, a space, the stream number
// as two hex digits, O for stdout or E for stderr, and a space, or a + when
// the line continues the one before it. It is GitLab's own pattern for the
// header (Gitlab::Ci::Trace::Stream::TIMESTAMP_HEADER_REGEX), anchored.
var runnerLogHeader = regexp.MustCompile(`^[0-9]{4}-[01][0-9]-[0-3][0-9]T[0-2][0-9]:[0-5][0-9]:[0-5][0-9]\.[0-9]{6}Z [0-9a-f]{2}[EO][+ ]`)

// runnerLogHeaderLength is the length of every header [runnerLogHeader]
// matches, whose last byte is the continuation flag.
const runnerLogHeaderLength = 32

// maxUnfinishedMarkup is the longest piece of markup [LogPartEnd] reads as
// unfinished. The runner's own are far shorter, a section's name and options
// the longest, so what outgrows it is text, and an escape byte nothing ends
// cannot hold a read of the log back forever.
const maxUnfinishedMarkup = 1 << 10

// The markup [ansiControlSequence] and [logSectionMarker] match, cut anywhere
// after it can be told from text. A section marker is over at its carriage
// return, which the runner always writes: until then its name can go on.
// sectionMarkerSoFar matches the whole markers as well, so that one is cut
// only where the marker before it ends, and its group only the one that is
// cut.
var (
	unfinishedControlSequence = regexp.MustCompile(`\x1b(?:\[[\x30-\x3f]*[\x20-\x2f]*)?$`)
	sectionMarkerSoFar        = regexp.MustCompile(`(section_(?:start|end):(?:[0-9]+(?::(?:[A-Za-z0-9_.-]+(?:\[[^\]\r\n]*\]?)?)?)?)?$)|` + logSectionMarker.String())
)

// sectionMarkerWords are the words a section marker opens with.
var sectionMarkerWords = []string{"section_start:", "section_end:"}

// runnerLogHeaderSample is a header [runnerLogHeader] matches whose every byte
// can follow any beginning of another one, so a text begins a header exactly
// when the rest of the sample completes it.
const runnerLogHeaderSample = "2026-01-01T00:00:00.000000Z 00O "

// LogRest is what a part of a job log is followed by, which decides how much
// of the part [LogPartEnd] can tell the end of.
type LogRest int

// The rests a part of a log can have.
const (
	// LogOver is nothing: the part ends the log, and nobody writes to it.
	LogOver LogRest = iota
	// LogGrowing is what the job may still write: the part ends the log so
	// far.
	LogGrowing
	// LogGoesOn is more of the log, which holds bytes after the part.
	LogGoesOn
)

// LogPartEnd returns how much of s, a part of a CI job log read forward, a
// caller can strip on its own and read the log on from there, so that the text
// of the parts joins to the text of the log. rest says what follows s. It is 0
// when s holds nothing that can be told yet.
//
// A part of a log that goes on ends after its last whole line. The runner
// breaks a line anywhere when it flushes it and flags the next piece as
// continuing it ([ScanLogMarkup]), so a line is whole only once what follows
// its break is known not to be such a piece. When s holds no whole line, a
// break s begins with being the end of the line before it, the part ends
// before that break, or before what s leaves unfinished ahead of it:
// a character, an escape sequence or a section marker, the headers inside it
// included, which are only markup once the pieces are joined. An escape byte
// that does end its line is text as soon as the next line is seen to begin.
//
// A part of a log that grows holds its last line too, since what comes after it
// can be long in coming. Only what the job may still take back is left out: the
// break at the end of s, which the runner may continue the line after, and what
// stands unfinished in front of it, or at the end of s when no break does.
//
// At the end of a log that is over the part is all of s, its last line break
// included, but for what reads as nothing but markup and is not finished: a
// character or a sequence cut in two, a line break after it as well, or a
// header with its time whole. The first letters of a section marker and the
// first digits of a header also read as text, so they are left out only of a
// log that more can follow. A caller that does not know whether the log grows
// loses nothing it left out: the next part begins with it.
//
// s is read as beginning a line, as [ScanLogMarkup] reads it. A part can begin
// inside one, and there text that reads as a whole header is removed as one.
func LogPartEnd(s string, rest LogRest) int {
	goesOn := rest != LogOver
	end, more := len(s), goesOn
	at := strings.LastIndexByte(s, '\n') + 1
	switch {
	case beginsRunnerHeader(s[at:], goesOn):
		if at == 0 {
			return 0
		}
		end, more = at-1, true
		s = s[:end]
	case !goesOn:
		s = strings.TrimSuffix(s, "\n")
	}
	_, lines := runnerHeaderSpans(s)
	last := lines[len(lines)-1]
	if rest == LogGoesOn && last > len("\n") {
		return last
	}
	if whole := finishedInLine(s[last:], more); whole < len(s)-last {
		return last + whole
	}
	return end
}

// beginsRunnerHeader reports whether line, the last of a part of a log, can be
// the beginning of a header it does not finish. Nothing at all is one when the
// log goes on, and only a whole time when it does not.
func beginsRunnerHeader(line string, goesOn bool) bool {
	shortest := len("2026-01-01T00:00:00.000000Z ")
	if goesOn {
		shortest = 0
	}
	return len(line) >= shortest && len(line) < runnerLogHeaderLength && runnerLogHeader.MatchString(line+runnerLogHeaderSample[len(line):])
}

// finishedInLine returns how much of line, one line of a log in the pieces the
// runner wrote it in, comes before what the line leaves unfinished
// ([finishedLength]).
func finishedInLine(line string, goesOn bool) int {
	spans, _ := runnerHeaderSpans(line)
	joined := withoutSpans(line, spans)
	if whole := finishedLength(joined, goesOn); whole < len(joined) {
		return offsetWithSpans(spans, whole)
	}
	return len(line)
}

// finishedLength returns how much of text, a line of a log without its
// headers, comes before the character, the section marker or the escape
// sequence it ends inside. The marker is looked for before the sequence, which
// can hold one, as [ScanLogMarkup] removes them. Bytes that begin no character
// are text, so a log that is not valid UTF-8 is still read on.
func finishedLength(text string, goesOn bool) int {
	end := len(text)
	for n := 1; n < utf8.UTFMax && n <= len(text); n++ {
		if last := text[len(text)-n:]; utf8.RuneStart(last[0]) {
			if !utf8.FullRuneInString(last) {
				end -= n
			}
			break
		}
	}
	from := max(0, end-maxUnfinishedMarkup)
	tail := text[from:end]
	markers := sectionMarkerSoFar.FindAllStringSubmatchIndex(tail, -1)
	if n := len(markers) - 1; n >= 0 && markers[n][2] >= 0 {
		tail, markers = tail[:markers[n][0]], markers[:n]
	} else if goesOn {
		tail = tail[:len(tail)-sectionMarkerLetters(tail)]
	}
	if at := unfinishedControlSequence.FindStringIndex(withoutSpans(tail, markers)); at != nil {
		tail = tail[:offsetWithSpans(markers, at[0])]
	}
	return from + len(tail)
}

// sectionMarkerLetters returns how many letters at the end of text are the
// first ones of a section marker.
func sectionMarkerLetters(text string) int {
	longest := 0
	for _, word := range sectionMarkerWords {
		for n := range len(word) {
			if strings.HasSuffix(text, word[:n]) {
				longest = max(longest, n)
			}
		}
	}
	return longest
}

// StripLogMarkup removes the markup GitLab Runner writes into a CI job log
// and leaves the text a person reads, as [ScanLogMarkup] reads it: the header
// in front of every line of a log the runner timestamps, the section markers
// and the ANSI control sequences. [StripControlBytes] drops only the ESC byte
// of a sequence, so a log went out as "[0K[36;1mPreparing" beside
// "section_start:1791747389:prepare_executor", and the structured channel
// carried the raw bytes; the header reached every line of a timestamped log
// as "2026-10-13T18:57:48.608003Z 00O ". A lone ESC that starts no sequence
// is left for [StripControlBytes] to drop where text becomes Markdown.
func StripLogMarkup(s string) string {
	return ScanLogMarkup(s).Text
}

// LogText is a CI job log as [ScanLogMarkup] reads it: the text a person
// reads, kept beside the log as written so that where a part of the text
// begins in the log ([LogText.RawOffset]) is found without reading the log
// again.
type LogText struct {
	// Text is the log without the runner's markup.
	Text string
	// raw is the log as written.
	raw string
	// lines holds, for each line of Text, the offset in raw at which it
	// begins: a line the runner wrote in pieces begins where its first piece
	// does, header included.
	lines []int
	// timestamped is what [LogText.Timestamped] answers.
	timestamped bool
}

// Timestamped reports whether a line of the log carries the header the runner
// writes when it timestamps a log. Only such a log has lines written in pieces.
func (l LogText) Timestamped() bool {
	return l.timestamped
}

// ScanLogMarkup reads the CI job log s the way GitLab's job log viewer reads
// it. The header the runner writes in front of a line of a log it timestamps
// is removed, stream marker and all, and a line flagged as continuing the one
// before it is joined to the line before it in the log, whichever stream that
// line came from, as the viewer joins it. The runner writes a line in pieces
// when it outgrows its 8 KiB buffer, and when what a write holds after its
// last line break carries a carriage return, which is how the runner's own
// section markers and most progress displays reach it. It flags a piece as
// continuing the line before it on the same stream, so a piece of one stream
// that follows a line of the other is joined to that line, and the text then
// reads as the viewer shows it rather than as the job printed it. Then the
// section markers and the escape sequences of the joined text are removed,
// in that order, since a marker inside a sequence leaves a sequence only the
// second pass sees, and a piece can end inside either.
//
// A header is recognized where a line of s begins, line by line. GitLab
// decides once per log, from its first line, whether the log is timestamped;
// deciding per line reads every log a runner writes as GitLab does, and reads
// any part of a log that starts at a line as that part reads in the whole
// log, which a read of the end of a long log relies on. What it costs is a
// log written without timestamps that prints, at the start of a line, text
// that reads as a header: that text is removed as one, and when it is
// flagged + the line it opens is joined to the line before it.
//
// Carriage returns are kept. GitLab's viewer clears a line at a bare one,
// which applies as much to a log written without timestamps and is not done
// here.
func ScanLogMarkup(s string) LogText {
	spans, lines := runnerHeaderSpans(s)
	text := ansiControlSequence.ReplaceAllString(logSectionMarker.ReplaceAllString(withoutSpans(s, spans), ""), "")
	return LogText{Text: text, raw: s, lines: lines, timestamped: len(spans) > 0}
}

// RawOffset returns where, in the log as written, the part of the text from
// offset n on begins, n running from 0 to the length of the text: the start
// of its line, header and leading markup included, when n starts a line of
// the text, and otherwise the byte the text keeps at n, past every header,
// marker and sequence before it. The log up to that offset strips to the text
// up to n, and the log from it strips to the text from n whenever the offset
// starts a line of the log or what follows it does not read as a header,
// since a log is read from its start as from the start of a line. Only the
// line n falls in is mapped back through the passes [ScanLogMarkup] makes,
// which no header, marker or sequence crosses the end of.
func (l LogText) RawOffset(n int) int {
	lineStart := strings.LastIndexByte(l.Text[:n], '\n') + 1
	line := strings.Count(l.Text[:lineStart], "\n")
	start := l.lines[line]
	if n == lineStart {
		return start
	}
	end := len(l.raw)
	if line+1 < len(l.lines) {
		end = l.lines[line+1]
	}
	return start + lineRawOffset(l.raw[start:end], n-lineStart)
}

// lineRawOffset maps the offset n of the text a line of a job log strips to
// back to the byte it stands at in the line as written, through the passes
// [ScanLogMarkup] makes, the last first: the escape sequences of the text the
// markers were removed from, the markers of the joined text, and the headers
// of the line.
func lineRawOffset(line string, n int) int {
	spans, _ := runnerHeaderSpans(line)
	joined := withoutSpans(line, spans)
	n = offsetWithSpans(ansiControlSequence.FindAllStringIndex(logSectionMarker.ReplaceAllString(joined, ""), -1), n)
	n = offsetWithSpans(logSectionMarker.FindAllStringIndex(joined, -1), n)
	return offsetWithSpans(spans, n)
}

// runnerHeaderSpans returns, in order, the spans of the job log s that the
// runner's headers take, a header that continues the line before it taking
// that line's break with it, and where each line of s begins once the lines
// that continue it are joined to it. A continuation flag on the first line of
// s has no line to join and is read as a header like any other.
func runnerHeaderSpans(s string) (spans [][]int, lines []int) {
	start := 0
	for line := range strings.SplitAfterSeq(s, "\n") {
		header := runnerLogHeader.MatchString(line)
		joins := header && start > 0 && line[runnerLogHeaderLength-1] == '+'
		switch {
		case joins:
			spans = append(spans, []int{start - 1, start + runnerLogHeaderLength})
		case header:
			spans = append(spans, []int{start, start + runnerLogHeaderLength})
			lines = append(lines, start)
		default:
			lines = append(lines, start)
		}
		start += len(line)
	}
	return spans, lines
}

// withoutSpans returns s with the spans removed, s itself when there are
// none.
func withoutSpans(s string, spans [][]int) string {
	if len(spans) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	kept := 0
	for _, span := range spans {
		b.WriteString(s[kept:span[0]])
		kept = span[1]
	}
	b.WriteString(s[kept:])
	return b.String()
}

// offsetWithSpans maps an offset in a text the spans were removed from to
// the same byte in the text that still holds them: every span starting at or
// before it pushes it on by the span's length.
func offsetWithSpans(spans [][]int, n int) int {
	for _, span := range spans {
		if span[0] > n {
			break
		}
		n += span[1] - span[0]
	}
	return n
}

// StripControlBytes removes the C0 and C1 control ranges and DEL from s,
// keeping the three controls Markdown actually uses: tab, newline and carriage
// return.
//
// Everything this package renders is GitLab-authored: an issue title, a file, a
// job log, a note somebody left on a merge request. None of it is written by
// the caller, and a good deal of it is written by whoever can open an issue or
// push a branch, which on a public project is anybody. It reaches the model as
// text and frequently reaches a person's terminal unchanged, where an escape
// sequence is not text but an instruction: ESC[2J clears the screen, ESC]0;…BEL
// renames the window. Nothing downstream filters them, so they are dropped
// here, at the point the text becomes part of a response.
//
// Dropping rather than escaping is deliberate. A rendered escape would still
// have to be un-rendered by something to be read, and the sequences that matter
// carry no information a reader loses by not seeing them: what survives of
// ESC[2J is "[2J", which says plainly that the content tried something.
//
// This covers the text channel and not structuredContent, and that is a
// decision rather than an oversight. structuredContent is marshaled by the SDK
// from the typed value each handler returns, so there is no funnel in this
// package to apply it at: closing it means either a sweep over every output
// struct in the 175 handler packages, or a result middleware in the server that
// walks each value reflectively on the way out. The second is the tempting one
// and it is the wrong trade. encoding/json already escapes every byte in these
// ranges, so what reaches a client is the six characters of a \u001b sequence,
// which no terminal acts on: a viewer would have to parse the JSON and print a
// string field raw to be affected, and such a client is showing the text
// channel too, which is sanitized here. Paying a reflective walk of every
// result for that is not worth it. If the shape of the risk changes, the place
// to add it is one middleware at the server boundary, not this function.
func StripControlBytes(s string) string {
	if strings.IndexFunc(s, isRenderControl) < 0 {
		return s
	}
	return strings.Map(func(r rune) rune {
		if isRenderControl(r) {
			return -1
		}
		return r
	}, s)
}

// isRenderControl reports whether r is a control character with no place in
// rendered Markdown.
func isRenderControl(r rune) bool {
	switch r {
	case '\t', '\n', '\r':
		return false
	}
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f)
}

// EscapeMdTableCell escapes characters in s that would break a Markdown table row.
// Pipes are replaced with the HTML entity &#124; and newlines/carriage-returns are
// replaced with a space so the cell stays on a single row. Control characters are
// dropped by [StripControlBytes].
//
// The opening angle bracket is an entity too, for the reason
// [mdLinkLabelEscaper] gives: a renderer takes raw HTML ahead of whatever
// surrounds it, so a title of
//
//	<a href="http://attacker.invalid/x">Fix login</a>
//
// arrives as a working link to a host that is not GitLab. [MdTitleLink] closed
// that for the link case and returns this escaper's output untouched when the
// item has no URL, which is the ordinary shape for something with no page of
// its own, and around 266 formatters call this one directly.
//
// An entity rather than the backslash the label escaper uses, because
// MdTitleLink pipes a cell through that escaper: a backslash arriving there
// is escaped again into a visible one, where &lt; passes through untouched and
// renders as the character it always was.
//
// The opening square bracket is an entity as well, &#91;, because a value may
// be a link only when this server wrote the link around it. A title of
//
//	[Fix login](http://attacker.invalid/x)
//
// passed through here as it was, so a cell or a list value the server meant
// as text rendered as a working link to a host that is not GitLab, and
// [HintPreserveLinks] then told the model to keep it clickable. The one
// consequence worth knowing is that a finished link does not survive this
// function: a link is built by [MdTitleLink] from its raw halves and is never
// escaped afterwards, and a cell that holds one is written as it is.
//
// Of the delimiters, only '<' and '[' are escaped, since every construct a
// renderer obeys instead of reading that has an opening delimiter opens with
// one of them (a tag, a comment, an autolink, a link, an image). '>' and ']'
// are left alone because callers compose cells of their own: a merge
// request's branch cell reads "feature/fix -> develop", and entity-encoding
// the arrow the server itself wrote damages output that no untrusted text
// ever touched.
//
// GFM adds the one link that opens with no delimiter at all: an address
// written as text, "http://", "https://" or "www." and a domain, or an email
// address, is a link in a client that renders GFM. It went out live: a title
// of "x](http://attacker.invalid/y)" holds no '[', so it came back from here
// as it was, and GFM linked it from "http" on to a host that is not GitLab.
// The literal autolinks are therefore escaped too, by
// [escapeLiteralAutolinks], which writes a backslash in front of the
// character that opens one. A sentence this server wrote, whose addresses are
// examples a caller copies, goes through [EscapeMdServerProse] instead.
//
// Outside a code span, every escape here renders as the text it replaces.
// Inside a code span the value opens, CommonMark resolves neither an entity
// nor an escape, so they show there as written: the entities always have,
// and the backslash before an address's colon, dot or '@' does too. Both are
// written inside a span as well, because a table splits its row at a pipe
// even inside one, and because which bytes are a span depends on what else
// the line holds and on the renderer, which [escapeLiteralAutolinks]
// explains.
//
// The result is idempotent: nothing this function writes is anything it
// rewrites, so a value escaped twice renders once, which is what lets a caller
// that still escapes by hand pass its value to a helper that escapes it as a
// cell again, such as [Card.Field]. A link's label is not a cell:
// [MdTitleLink] escapes its title as a label, where the backslash this
// function writes in front of an address's colon, dot or '@' is escaped again
// into one the reader sees, so a link is built from the raw value.
func EscapeMdTableCell(s string) string {
	return escapeLiteralAutolinks(escapeCellMarkup(s))
}

// escapeCellMarkup is [EscapeMdTableCell] without the literal autolinks: the
// control bytes, the pipe, the line breaks and the two opening delimiters.
// It is what a link label is escaped from, since GFM opens no literal
// autolink inside a link's text and the backslash the autolink escape writes
// would be escaped again by [EscapeMdLinkLabel] into one the reader sees.
func escapeCellMarkup(s string) string {
	s = StripControlBytes(s)
	s = strings.ReplaceAll(s, "|", "&#124;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, "[", "&#91;")
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

// EscapeMdServerProse renders a sentence this server wrote as a table cell or a
// list value: all that [EscapeMdTableCell] does, the literal autolinks aside.
// The catalog's usage notes and parameter examples spell addresses a caller
// copies, such as params.url:"https://example.com/repo.git", and the backslash
// that escape writes would reach the model inside the example, in a form that
// is not the address and that JSON does not accept as an escape. An address
// the server wrote is not a link a value smuggled in, so the escape protects
// nothing here.
//
// It is never for a value GitLab or a caller wrote. `make check-md-escaping`
// does not count it as an escaper, so a value the gate follows through it is a
// finding until a directive declares it the server's own.
func EscapeMdServerProse(s string) string {
	return escapeCellMarkup(s)
}

// literalAutolinkSchemes are the schemes after which "://" opens a literal
// autolink in some GFM renderer: http and https in all of them, and ftp in
// cmark-gfm, markdown-it and marked. They are matched in any letter case.
var literalAutolinkSchemes = []string{"http", "https", "ftp"}

// escapeLiteralAutolinks writes a backslash in front of each character of s
// that opens a GFM literal autolink: the colon of "http://", "https://" or
// "ftp://", the dot of "www.", and an '@' that follows a character an email
// address can hold. All three are ASCII punctuation, so outside a code span
// the backslash is consumed and the reader sees the text unchanged, while
// micromark, markdown-it and marked find no address to link and cmark-gfm no
// web address. It runs on text whose control bytes are gone, since dropping
// one can join a scheme to its separator.
//
// Inside a code span the value opens, CommonMark resolves no escape, so the
// backslash is one the reader sees there: "Pin `actions/checkout@v4`" shows
// "actions/checkout\@v4" in its code, as an entity the cell escaper writes
// has always shown as written in one. GFM links nothing inside a span, and
// the spans are escaped all the same, because which bytes are a span is not
// the value's to decide. A backtick an earlier value on the line leaves open
// pairs with the first one of this value in every renderer, and marked reads
// a run of backticks right after a tilde as text and lets its strikethrough
// and emphasis pair a delimiter inside a span with one outside it, so a span
// copied as it is could be a link. Measured on 30,000 random values, copying
// the spans CommonMark reads left marked linking 61 of them, and of the
// stricter rules measured, the one that kept marked from linking any changed
// what a reader sees in the spans that hold a tilde, an asterisk or an
// underscore.
//
// The match is wider than any one renderer's rule, because the renderers do
// not agree: marked links "xhttp://" and "lodash@4.17.21", marked and remark
// link "/www.", and markdown-it links an email address whose local part ends
// in one of `;:&=$,"`. A wider match costs a backslash where no renderer
// would have linked, a token or two.
//
// Two renderers read some of these after the escapes are resolved, so no
// escape reaches them: remark-gfm finds every literal autolink in the decoded
// text, and cmark-gfm finds an email address there. markdown-it links two
// things GFM does not, a bare domain and an address that opens with "//", and
// neither is escaped. What this closes is every GFM renderer that reads the
// text as written.
//
// Nothing it writes is anything it escapes, so it is idempotent: the
// backslash it inserts parts the scheme from its colon, "www" from its dot and
// an address from its '@'.
func escapeLiteralAutolinks(s string) string {
	if !strings.ContainsAny(s, ":.@") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 4)
	for i := range len(s) {
		if opensLiteralAutolink(s, i) {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// opensLiteralAutolink reports whether the byte of s at i opens a literal
// autolink: a colon that ends one of [literalAutolinkSchemes] and is followed
// by "//", a dot after "www", or an '@' after a character the local part of an
// email address can hold.
func opensLiteralAutolink(s string, i int) bool {
	switch s[i] {
	case ':':
		return strings.HasPrefix(s[i:], "://") && endsInAutolinkScheme(s[:i])
	case '.':
		return i >= 3 && strings.EqualFold(s[i-3:i], "www")
	case '@':
		return i > 0 && isEmailLocalByte(s[i-1])
	}
	return false
}

// endsInAutolinkScheme reports whether s ends in one of
// [literalAutolinkSchemes], in any letter case.
func endsInAutolinkScheme(s string) bool {
	for _, scheme := range literalAutolinkSchemes {
		if len(s) >= len(scheme) && strings.EqualFold(s[len(s)-len(scheme):], scheme) {
			return true
		}
	}
	return false
}

// isEmailLocalByte reports whether c can end the local part of an email
// address a renderer links: an ASCII letter or digit, or one of "+-._", which
// every GFM renderer accepts, or one of `;:&=$,"`, which markdown-it's
// linkify accepts as well, as in "a;@evil.com". The ranges are an if
// rather than the cases of a tagless switch: a case expression carries no
// statement counter, so the mutation gate reports every mutant of one as not
// covered whatever the tests assert.
func isEmailLocalByte(c byte) bool {
	if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' {
		return true
	}
	return strings.IndexByte(`+-._;:&=$,"`, c) >= 0
}

// mdLinkLabelEscaper backslash-escapes the characters that let text inside a
// link label end the label, or open a construct of its own.
//
// The angle brackets are there because CommonMark gives autolinks and raw HTML
// precedence over the link brackets around them: a label holding
// <a href="http://attacker.invalid"> opens an anchor of its own inside the one
// this package wrote, and an HTML-rendering client closes the outer link at it.
// Both are backslash-escapable ASCII punctuation, so the visible text is what
// it always was.
var mdLinkLabelEscaper = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`, "`", "\\`", "<", `\<`, ">", `\>`)

// EscapeMdLinkLabel renders s as the visible text of a Markdown link.
//
// A label is not a cell: escaping the pipe keeps the row intact and does
// nothing about the bracket. An issue titled
//
//	Fix login](http://attacker.invalid/x)
//
// closed the label after "Fix login" and opened a destination of its own, so a
// reader saw the issue's title linking to a host that is not GitLab — on this
// server's own instruction, since [HintPreserveLinks] tells the model to keep
// the clickable links so the user can navigate to GitLab.
func EscapeMdLinkLabel(s string) string {
	return mdLinkLabelEscaper.Replace(StripControlBytes(s))
}

// mdLinkDestEscaper percent-encodes the characters that would end a link
// destination early or split it in two. Each encoding resolves to the same
// resource, so the link still works. A tab ends a destination as a space
// does, and what followed it was read as the link's title.
//
// The pipe and the line endings are encoded for the cell the link sits in
// rather than for the link: a destination is not escaped by
// [EscapeMdTableCell], so a URL carrying a pipe used to end the cell in the
// middle of the link, and one carrying a line break ended the row.
var mdLinkDestEscaper = strings.NewReplacer("(", "%28", ")", "%29", "<", "%3C", ">", "%3E", " ", "%20", "\t", "%09", `"`, "%22", "|", "%7C", "\r", "%0D", "\n", "%0A")

// EscapeMdLinkDestination renders url as the destination of a Markdown link.
// It contains the delimiters and judges nothing: whether the value may be a
// destination at all is [LinkableDestination]'s question, asked by the
// callers that decide to write a link. The whitespace around the value is
// dropped first, as [LinkableDestination] drops it before judging, so the
// address written is the one that was judged: encoded instead, a leading
// space made " https://host/x" the relative destination "%20https://host/x".
// A space inside the value is still encoded.
func EscapeMdLinkDestination(url string) string {
	return mdLinkDestEscaper.Replace(strings.TrimSpace(StripControlBytes(url)))
}

// LinkableDestination reports whether url may be written as the destination
// of a link or an image: an absolute http or https address, and nothing else.
//
// The escaper above contains the delimiters, so a value cannot end the link
// it is in, and it says nothing about the scheme. A javascript, data or
// vbscript destination is a whole link that a client renders live, and it is
// the client's renderer that decides what a click does: goldmark drops such
// a destination on its own, and a chat surface that hands the href through
// does not. Every address this server links is one GitLab built from its own
// origin, so the allow list costs nothing legitimate. The check runs on the
// value with its control bytes gone, because "java\x00script:" is the escaped
// destination "javascript:" and would pass a check made on the bytes as sent.
//
// Plain http is admitted on purpose: a self-managed instance served without
// TLS builds every address it sends on that scheme, and refusing it would
// unlink every row such an instance answers with. The scheme is read as the
// text before the first "://" and compared whole, so "xhttp" and "httpx" are
// refused, and an address is only linked when something follows the
// separator. A value with no separator at all has nothing following one,
// which is the same refusal.
func LinkableDestination(url string) bool {
	scheme, rest, _ := strings.Cut(strings.ToLower(strings.TrimSpace(StripControlBytes(url))), "://")
	return rest != "" && (scheme == "http" || scheme == "https")
}

// MdTitleLink returns the title as a Markdown link if url is non-empty,
// otherwise returns the escaped title. Suitable for table cells. Both halves
// are escaped, so neither the title nor the URL can end the link they are in,
// and a destination that is not an http or https address is not linked at
// all: the address is written in a code span, after the title when the title
// says something else, so the reader keeps what GitLab sent and nothing in it
// is live. A websocket endpoint or a wiki attachment's relative path lands
// here as well as a hostile value, and a code span is the honest rendering of
// an address a client could not have opened anyway.
//
// A blank title is the address itself, so a link never has an empty label: it
// used to write a link with no text at all, which renders as nothing to click.
// A title that says nothing but the address, because it is the address or
// because it is blank, is the link [MdAutolink] writes: the address once,
// between angle brackets, rather than twice as [url](url), and the long form
// with the address as its label when the address cannot be an autolink.
func MdTitleLink(title, url string) string {
	if blank(title) {
		title = url
	}
	if strings.TrimSpace(title) == strings.TrimSpace(url) {
		if link, ok := autolink(url); ok {
			return link
		}
	}
	return titleLink(title, url)
}

// MdAutolink writes an address that is its own text as a CommonMark autolink,
// <url>: one copy of the address where [url](url) spelled it twice, and still
// a link a client renders as one. [Card.URL] and every cell that links an
// address as its own text take this form, and that second copy was a few
// percent of every Markdown result, paid for by every client that reads the
// text (issue 1396).
//
// Nothing inside an autolink is escaped, since CommonMark reads its content as
// it is and a backslash there is a backslash, so the address is written this
// way only when it can be read back exactly: an http or https address, as
// [LinkableDestination] judges it, with none of the characters that end an
// autolink or split the cell it sits in. The control characters
// [StripControlBytes] drops are dropped first, as the long form drops them
// from both of its halves, so the autolink names the address that form linked
// to; whitespace around the address goes too, as the destination escaper
// drops it. What is left that cannot stand there, a space, a tab or a line
// break, a '<', a '>' and the pipe, which ends a table cell before any inline
// parsing, is refused rather than encoded, and the address is then written in
// the form [MdTitleLink] gave it before, a link with both halves escaped, or a
// code span for a destination that is not linked at all. GitLab builds every
// address it sends from its own origin and percent-encodes what it puts in a
// path, so the fallback is for a value nobody should have sent.
func MdAutolink(url string) string {
	if link, ok := autolink(url); ok {
		return link
	}
	return titleLink(url, url)
}

// autolink returns <url> and true when url can be written as an autolink, and
// false when it cannot, for the caller to fall back to the long form.
func autolink(url string) (string, bool) {
	address := strings.TrimSpace(StripControlBytes(url))
	if !LinkableDestination(address) || strings.ContainsFunc(address, endsAutolink) {
		return "", false
	}
	return "<" + address + ">", true
}

// endsAutolink reports whether r cannot stand inside an autolink once
// [StripControlBytes] has run: the space and the three controls it keeps
// (tab, line feed, carriage return), which CommonMark refuses there with the
// rest of the ASCII controls, '<' and '>', which end the autolink, and the
// pipe, which GFM reads as the end of a table cell before it parses the
// autolink the cell holds.
func endsAutolink(r rune) bool {
	switch r {
	case '<', '>', '|':
		return true
	}
	return r <= ' '
}

// titleLink is the long form of a link: the title and the address escaped
// apart, [title](url), a code span for an address that is not linked, and the
// escaped title alone when there is no address. Its callers hand it a title
// that is the address whenever the title is blank, so a title is never blank
// beside an address. An address of whitespace alone
// is no address: it used to be written as a code span holding the spaces,
// which gave a card's URL row a value a reader sees nothing in.
//
// The label is the one place the title's literal autolinks are left as they
// are: GFM opens none inside a link's text, and the backslash the cell
// escaper writes for them would be escaped again by the label escaper into a
// backslash the reader sees.
func titleLink(title, url string) string {
	escaped := EscapeMdTableCell(title)
	if blank(url) {
		return escaped
	}
	if !LinkableDestination(url) {
		if title == url {
			return MdCodeSpanCell(url)
		}
		return escaped + " " + MdCodeSpanCell(url)
	}
	return fmt.Sprintf("[%s](%s)", EscapeMdLinkLabel(escapeCellMarkup(title)), EscapeMdLinkDestination(url))
}

// BuildTargetURL constructs a GitLab web URL for a target resource.
// Returns "" when the project web URL is empty, the IID is zero, or the target
// type has no known URL segment.
//
// Supported target types: Issue, MergeRequest, Milestone.
func BuildTargetURL(projectWebURL, targetType string, targetIID int64) string {
	if projectWebURL == "" || targetIID == 0 {
		return ""
	}
	var segment string
	switch targetType {
	case "Issue":
		segment = "issues"
	case "MergeRequest":
		segment = "merge_requests"
	case "Milestone":
		segment = "milestones"
	default:
		return ""
	}
	return fmt.Sprintf("%s/-/%s/%d", projectWebURL, segment, targetIID)
}

// FormatTarget builds a Markdown table cell for a typed target resource.
// When targetURL is non-empty, the result is a clickable link like
// [Issue #42](url). When empty, the label is returned as plain text.
// Returns "" if there is nothing to display.
//
// The title reaches [MdTitleLink] raw. It used to be escaped here and again
// inside the link helper, which was harmless only while the escaper left
// every character it wrote alone; the rule now is that a link is built from
// its raw halves once, and escaping a value that is about to be linked is the
// shape that turns the link back into text.
func FormatTarget(targetType string, targetIID int64, targetTitle, targetURL string) string {
	label := targetTitle
	if EscapeMdTableCell(label) == "" {
		if targetIID == 0 {
			return ""
		}
		label = fmt.Sprintf("%s #%d", targetType, targetIID)
	}
	return MdTitleLink(label, targetURL)
}

// WrapGFMBody wraps user-generated GFM content in a Markdown blockquote to prevent
// heading hierarchy conflicts and structural breaks in the formatted output.
// Empty bodies return an empty string.
//
// The quote is the containment: every line of the body is a line of a quote, so
// the body cannot add a heading, a list item or a section to the document it
// sits in. Two things happen before it. Control characters are dropped, and the
// server's own guidance heading is defused, so a body carrying that heading is
// shown as the text it is rather than parsed back out as the server's
// suggestions. See [DefuseHintsHeading].
func WrapGFMBody(body string) string {
	if body == "" {
		return ""
	}
	body = DefuseHintsHeading(StripControlBytes(body))
	// CommonMark counts a CRLF and a bare CR as line endings too (spec 2.1), so
	// splitting on LF alone leaves whatever follows a CR outside the quote. A
	// heading or a list item there is structure rather than a lazy paragraph
	// continuation, which is precisely what the quote exists to prevent, and
	// GitLab stores a note body as it was posted.
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if line == "" {
			lines[i] = ">"
		} else {
			lines[i] = "> " + line
		}
	}
	return strings.Join(lines, "\n")
}

// DetectRichContent scans a GFM body for non-portable features that may not
// render correctly outside GitLab (mermaid diagrams, math blocks, raw HTML).
// Returns a comma-separated list of detected features or an empty string.
func DetectRichContent(body string) string {
	var features []string
	if strings.Contains(body, "```mermaid") {
		features = append(features, "mermaid")
	}
	if strings.Contains(body, "$$") {
		features = append(features, "math")
	}
	if strings.Contains(body, "<details") || strings.Contains(body, "<table") || strings.Contains(body, "<img") {
		features = append(features, "HTML")
	}
	return strings.Join(features, ", ")
}

// RichContentHint returns an informational note directing users to the GitLab
// web URL for full rendering when non-portable GFM features are detected.
// Returns an empty string when features or webURL is empty.
func RichContentHint(features, webURL string) string {
	if features == "" || webURL == "" {
		return ""
	}
	return fmt.Sprintf("\n> **Contains**: %s. %s for full rendering.\n",
		features, MdTitleLink("View in GitLab", webURL))
}

// EscapeMdHeading sanitizes a user-controlled string that will be interpolated
// into a Markdown heading (e.g. `## Project: {name}`). It strips leading '#'
// characters that could promote/demote the heading level and collapses newlines
// into spaces so the heading stays on one line.
//
// The opening angle bracket and the opening square bracket are escaped for
// the reason [EscapeMdTableCell] gives, and in the same entity form: a heading
// is the other place a formatter puts a GitLab-authored name, all 44 call
// sites interpolate one value into a heading the server wrote, and the same
// name should not turn into a live tag or a live link in a heading after
// being neutralized in a cell. A heading therefore carries no link: a card's
// address is its URL row. The literal autolinks are escaped as the cell
// escaper escapes them, by [escapeLiteralAutolinks], so an address or an
// email in a name is text in a heading as well.
func EscapeMdHeading(s string) string {
	s = StripControlBytes(s)
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, "[", "&#91;")
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.TrimLeft(s, "# ")
	return escapeLiteralAutolinks(s)
}

// IsImageFile returns true when the filename has an image extension.
// Comparison is case-insensitive. Returns false for empty strings.
func IsImageFile(filename string) bool {
	return ImageMIMEType(filename) != ""
}

// ImageMIMEType returns the MIME type for image file extensions.
// Returns an empty string for non-image files.
func ImageMIMEType(filename string) string {
	if filename == "" {
		return ""
	}
	ext := strings.ToLower(filename)
	if idx := strings.LastIndex(ext, "."); idx >= 0 {
		ext = ext[idx:]
	} else {
		return ""
	}
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".ico":
		return "image/x-icon"
	case ".bmp":
		return "image/bmp"
	default:
		return ""
	}
}

// IsBinaryFile returns true when the filename has a known binary extension
// that is not an image. Returns false for text and image files.
func IsBinaryFile(filename string) bool {
	if filename == "" {
		return false
	}
	ext := strings.ToLower(filename)
	if idx := strings.LastIndex(ext, "."); idx >= 0 {
		ext = ext[idx:]
	} else {
		return false
	}
	switch ext {
	case ".pdf", ".zip", ".gz", ".tar", ".bz2", ".xz", ".7z", ".rar",
		".exe", ".dll", ".so", ".dylib", ".bin",
		".woff", ".woff2", ".ttf", ".otf", ".eot",
		".mp3", ".mp4", ".avi", ".mov", ".mkv", ".flac", ".wav", ".ogg",
		".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx",
		".class", ".jar", ".pyc", ".o", ".a", ".lib",
		".sqlite", ".db":
		return true
	default:
		return false
	}
}

// titleAcronyms are the name segments that render fully capitalized in a title.
// A segment also matches in its plural form, which keeps the "s" lowercase:
// "mrs" becomes "MRs", not "MRS".
var titleAcronyms = map[string]bool{
	"mr": true, "ci": true, "ssh": true, "api": true, "url": true, "id": true,
	"iid": true, "gpg": true, "ssl": true, "ip": true, "yaml": true, "ui": true,
}

// TitleFromName generates a human-readable UI title from a snake_case MCP tool
// name by stripping the "gitlab_" prefix and converting to Title Case.
//
//	TitleFromName("gitlab_list_projects") // returns "List Projects"
//	TitleFromName("my_open_mrs")          // returns "My Open MRs"
func TitleFromName(name string) string {
	s := strings.TrimPrefix(name, "gitlab_")
	parts := strings.Split(s, "_")
	for i, p := range parts {
		if p == "" {
			continue
		}
		parts[i] = titleSegment(p)
	}
	return strings.Join(parts, " ")
}

// titleSegment capitalizes one underscore-separated name segment: a well-known
// acronym in full, a plural acronym with a lowercase "s", anything else as a
// leading capital.
func titleSegment(segment string) string {
	lower := strings.ToLower(segment)
	if titleAcronyms[lower] {
		return strings.ToUpper(segment)
	}
	if stem, ok := strings.CutSuffix(lower, "s"); ok && titleAcronyms[stem] {
		return strings.ToUpper(segment[:len(segment)-1]) + "s"
	}
	return strings.ToUpper(segment[:1]) + segment[1:]
}

// consentURLScheme matches the scheme of a URL a client might render as
// clickable inside an elicitation form, wherever it starts: a renderer
// links an address glued to an underscore or a digit as readily as one
// after a space.
var consentURLScheme = regexp.MustCompile(`(?i)(https?)://`)

// EscapeConsentValue renders caller-controlled text for a consent dialog.
//
// "MCP servers requesting elicitation SHOULD NOT include URLs intended to be
// clickable in any field of a form mode elicitation request." The dialog is
// where a person decides whether to allow an action, so what it shows has to be
// the server's own words plus data that cannot pass for them. Interpolating raw
// values did not meet that: a project path of
//
//	demo/proj\n\n**SECURITY NOTICE** Verify at https://evil.example/verify
//
// reached the user as bold text and a link inside the question they were being
// asked, all of it attacker-supplied by way of the model.
//
// Four things happen here. Line breaks collapse, so a value cannot add
// paragraphs to the dialog's structure: the line feed and the carriage return,
// and the line and paragraph separators U+2028 and U+2029, which a renderer
// may break a line at as well (the other breaks Unicode makes mandatory, the
// vertical tab, the form feed and U+0085, are control bytes and are dropped).
// The characters that change the direction text is read in are dropped, every
// one Unicode gives the Bidi_Control property: the marks U+061C, U+200E and
// U+200F, the embeddings and overrides U+202A to U+202E and the isolates
// U+2066 to U+2069. An override in a value would show its letters in reverse,
// and one left open would run past the end of the value into the server's own
// words, so the value could make the question read otherwise than it is
// written. Letters of a right-to-left script are text and are kept. URL
// schemes are defanged to https[:]//,
// which stays legible while leaving nothing for a client to linkify. And the
// result is fenced in backticks, so emphasis, headings and link syntax inside
// it are shown rather than rendered — using a fence longer than any run of
// backticks in the value, the same rule Markdown itself uses for nesting code.
//
// This is escaping, not sanitizing: the text still reaches the user, and should,
// since a project path they cannot read is no use to them deciding. What it can
// no longer do is impersonate the server asking the question.
func EscapeConsentValue(s string) string {
	s = StripControlBytes(s)
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.Map(consentRune, s)
	s = consentURLScheme.ReplaceAllString(s, "$1[:]//")

	if s == "" {
		// Two bare backticks read as an unclosed span. A code span holding one
		// space is the closest markdown gets to "empty", and a real
		// single-space value rendering identically is an accepted collision.
		return "` `"
	}

	return backtickSpan(s)
}

// The line and paragraph separators of Unicode, U+2028 and U+2029, written by
// their numbers so the source carries no character a reader cannot see.
const (
	lineSeparator      = 0x2028
	paragraphSeparator = 0x2029
)

// consentRune is what [EscapeConsentValue] writes for one character of a
// value: a space for a character that ends a line, nothing for one that
// changes the reading direction, and the character itself otherwise.
func consentRune(r rune) rune {
	if r == '\n' || r == '\r' || r == lineSeparator || r == paragraphSeparator {
		return ' '
	}
	if unicode.Is(unicode.Bidi_Control, r) {
		return -1
	}
	return r
}

// MdCodeSpan renders a GitLab-authored value as an inline code span, for a
// value the reader has to copy exactly: a token, a variable key, a path, a
// SHA, a command.
//
// A code span is its own containment, so nothing inside it is Markdown and no
// entity is written: "&#124;" and "&lt;" render literally inside one, which
// is what the sites that filled a span with [EscapeMdTableCell] were showing.
// What a value can still do is end the span with a backtick run of its own,
// so the fence is one backtick longer than the longest run inside, the rule
// Markdown itself uses for nesting code. Line breaks collapse to a space,
// since a span ends with its line, and control bytes are dropped. A value that
// begins or ends with a backtick is padded with a space on both sides, which
// CommonMark strips again. An empty value renders as nothing rather than as
// two bare backticks, which read as a span that never closes.
func MdCodeSpan(s string) string {
	s = codeSpanText(s)
	if s == "" {
		return ""
	}
	return backtickSpan(s)
}

// MdCodeSpanCell renders a value as [MdCodeSpan] does, for a table cell: the
// pipe is backslash-escaped, which GFM honors inside a code span in a table
// and which is the one escape that works there, since the entity a cell would
// otherwise use renders literally inside the span.
func MdCodeSpanCell(s string) string {
	s = codeSpanText(s)
	if s == "" {
		return ""
	}
	if strings.Contains(s, `\|`) {
		// A backslash already in front of a pipe is the one value a code span
		// cannot carry inside a table cell. The row is split on pipes before
		// any span is read, a backslash escapes the pipe there and a second
		// backslash escapes the first, so adding one leaves the pipe live and
		// adding two shows a backslash the value never had. The cell is
		// written as text instead: each backslash doubled so it renders as
		// one, the pipe as its entity, and the reader keeps the bytes GitLab
		// sent at the cost of the monospace.
		return EscapeMdTableCell(strings.ReplaceAll(s, `\`, `\\`))
	}
	return backtickSpan(strings.ReplaceAll(s, "|", `\|`))
}

// codeSpanText prepares a value for a code span: control bytes dropped and
// line breaks collapsed, since a span cannot hold a line ending.
func codeSpanText(s string) string {
	s = StripControlBytes(s)
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.ReplaceAll(s, "\n", " ")
}

// backtickSpan wraps s in a code span whose fence is longer than any run of
// backticks inside it.
func backtickSpan(s string) string {
	fence := strings.Repeat("`", longestBacktickRun(s)+1)
	// A value that starts or ends with a backtick needs padding, or the fence
	// and the value run together and the span does not close where it should.
	pad := ""
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		pad = " "
	}
	return fence + pad + s + pad + fence
}

// longestBacktickRun returns the length of the longest unbroken run of
// backticks in s, which is what a fence has to exceed to contain it.
func longestBacktickRun(s string) int {
	longest, current := 0, 0
	for _, r := range s {
		if r == '`' {
			current++
			longest = max(longest, current)
			continue
		}
		current = 0
	}
	return longest
}
