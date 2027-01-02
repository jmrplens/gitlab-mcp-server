// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package jobs

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// maxFailureWindows bounds the windows one failure search of [Trace]
// returns. When the matches fall in more windows than that, the first half
// and the last half of them are kept, since a job's first failure is where
// it went wrong and its last is usually the summary or the runner's verdict,
// and the rest are counted as left out.
const maxFailureWindows = 10

// failureWindowContextLines is how many lines a failure window shows on each
// side of a matching line. Matches whose windows touch or overlap share one
// window, up to [maxFailureWindowMatchSpan].
const failureWindowContextLines = 20

// maxFailureWindowMatchSpan bounds how far apart, in lines, the first and
// the last match of one window may be: a run of matches longer than that,
// the many failures of a large test suite, is several consecutive windows
// rather than one, so the bound on windows answers the windows at the
// start of the run and at its end and counts those between as left out. A
// window of such a run ends where the next begins, so consecutive windows
// share no line. It is derived from [failureWindowContextLines], so a
// window shows at most this span plus one lines and
// 2*[failureWindowContextLines] more, 82 in all.
const maxFailureWindowMatchSpan = 2*failureWindowContextLines + 1

// maxFailurePatternChars bounds the length, in characters, of the
// failure_pattern a caller may give [Trace]. The pattern compiles with Go's
// regexp package, which matches in time linear in the text, so the bound
// keeps what one line costs to match, and the pattern echoed in the output,
// small.
const maxFailurePatternChars = 256

// failureScanContextEvery is how many lines the failure search matches
// between two checks of its context, so an abandoned call stops scanning.
const failureScanContextEvery = 4096

// defaultFailurePattern is what a failure search matches each line against
// when the caller gives no pattern: a Go test failure and a Go panic, npm's
// error prefix before and since npm 10, a Python traceback, the FAILED a
// pytest summary and many other runners print, and GitLab Runner's own
// verdict on a failed job. It is case-sensitive, so a log's ordinary
// "error" and "failed" in prose do not match.
const defaultFailurePattern = `--- FAIL|panic:|npm ERR!|npm error|Traceback|FAILED|ERROR: Job failed`

// defaultFailureRegexp is [defaultFailurePattern], compiled once.
var defaultFailureRegexp = regexp.MustCompile(defaultFailurePattern)

// TraceFailureSearch is what a read of a job's log with around_failures
// found: the pattern each line was matched against, how many lines were
// searched and how many matched, and the lines around the matches.
// MatchesOmitted counts the matching lines no window shows, those of the
// windows left out and those a window cut to fit left out, so the matches
// the windows show and MatchesOmitted add up to Matches.
type TraceFailureSearch struct {
	Pattern        string               `json:"pattern"`
	LinesSearched  int                  `json:"lines_searched"`
	Matches        int                  `json:"matches"`
	Windows        []TraceFailureWindow `json:"windows"`
	WindowsOmitted int                  `json:"windows_omitted,omitempty"`
	MatchesOmitted int                  `json:"matches_omitted,omitempty"`
}

// TraceFailureWindow is one run of lines around a match. Lines are numbered
// from 1 at the first line searched, which is the log's own first line
// unless the output's omitted_bytes says the search began later. MatchLine
// is the first matching line the window shows, and Cut is set when lines at
// its edges, or the ends of a long matching line, were left out to keep the
// output within its budget. A cut window keeps the lines from its first
// match to its last when they fit its budget together, and otherwise the
// lines around one match: its last in the last window, so the answer always
// shows the last matching line searched, which in a failed job's log is the
// runner's verdict when the pattern matches it, and its first in any other.
// A window that the next one continues, in a run of matches longer than one
// window spans ([maxFailureWindowMatchSpan]), ends on the line before the
// next one starts.
type TraceFailureWindow struct {
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	MatchLine int    `json:"match_line"`
	Text      string `json:"text"`
	Cut       bool   `json:"cut,omitempty"`
}

// failurePattern returns the pattern a read that asks for a failure search
// matches lines against: the caller's failure_pattern, or
// [defaultFailurePattern]. It refuses a failure_pattern given without
// around_failures, around_failures beside tail_lines, which picks a
// different part of the log, and a pattern that is too long or does not
// compile.
func failurePattern(input TraceInput) (*regexp.Regexp, error) {
	if !input.AroundFailures {
		return nil, fmt.Errorf("%s: failure_pattern is read only with around_failures: true", toolJobTrace)
	}
	if input.TailLines > 0 {
		return nil, fmt.Errorf("%s: around_failures and tail_lines cannot be combined: around_failures answers the lines around each failure, tail_lines the last lines of the log", toolJobTrace)
	}
	if input.FailurePattern == "" {
		return defaultFailureRegexp, nil
	}
	if n := utf8.RuneCountInString(input.FailurePattern); n > maxFailurePatternChars {
		return nil, fmt.Errorf("%s: failure_pattern is %d characters long, at most %d are accepted", toolJobTrace, n, maxFailurePatternChars)
	}
	re, err := regexp.Compile(input.FailurePattern)
	if err != nil {
		return nil, fmt.Errorf("%s: failure_pattern is not a valid Go regular expression (RE2 syntax): %w", toolJobTrace, err)
	}
	return re, nil
}

// traceFailures answers a read with around_failures: the lines around each
// line matching re in the text [traceTail] cuts the end of the log from, the
// last window bytes of the log stripped of the runner's markup. OmittedBytes
// counts the bytes of the log, as GitLab stores it, before the part
// searched, and Truncated is set when the search did not reach the log's
// beginning or a window was left out or cut.
func traceFailures(ctx context.Context, r *bytes.Reader, jobID int64, re *regexp.Regexp, window int) (TraceOutput, error) {
	part, start, from := tracePart(r, window)
	omitted := start + part.RawOffset(from) // 0 when the part is the whole log
	search, err := searchFailures(ctx, part.Text[from:], re)
	if err != nil {
		return TraceOutput{}, err
	}
	cut := slices.ContainsFunc(search.Windows, func(w TraceFailureWindow) bool { return w.Cut })
	return TraceOutput{
		JobID:         jobID,
		Truncated:     omitted > 0 || search.WindowsOmitted > 0 || cut,
		OmittedBytes:  omitted,
		FailureSearch: &search,
	}, nil
}

// failureWindow is a window of the search while it runs: the lines its
// matches cover and the lines it shows, numbered from 0, where its first
// match begins and its last one begins and ends in the text, and how many
// lines matched.
type failureWindow struct {
	first, last        int // the first and last matching lines
	lo, hi             int // the first and last lines shown; hi may pass the text's last line
	firstStart         int // where the first match's line begins
	lastStart, lastEnd int // where the last match's line begins and ends
	matches            int
}

// searchFailures matches each line of text against re and returns the
// windows of [failureWindowContextLines] lines around the matches. It keeps
// no record of the lines themselves, only the first half of the windows of
// [maxFailureWindows] and a ring of the last half, so what it holds is
// bounded whatever the text and the pattern, and the text of each window
// kept is cut to its share of [maxTraceBytes] ([failureWindowText]).
func searchFailures(ctx context.Context, text string, re *regexp.Regexp) (TraceFailureSearch, error) {
	search := TraceFailureSearch{Pattern: re.String(), Windows: []TraceFailureWindow{}}
	var scan failureScan
	lines := 0
	for start := 0; start < len(text); lines++ {
		if lines%failureScanContextEvery == 0 {
			if err := ctx.Err(); err != nil {
				return TraceFailureSearch{}, err
			}
		}
		end := lineEnd(text, start)
		if re.MatchString(text[start:end]) {
			search.Matches++
			scan.match(lines, start, end)
		}
		start = end + 1
	}
	scan.finish()
	search.LinesSearched = lines
	search.WindowsOmitted, search.MatchesOmitted = scan.windowsOmitted, scan.matchesOmitted
	kept := slices.Concat(scan.head, scan.tail)
	spans := make([][2]int, len(kept))
	sizes := make([]int, len(kept))
	for i, w := range kept {
		spans[i] = windowSpan(text, w, lines)
		sizes[i] = spans[i][1] - spans[i][0]
	}
	for i, budget := range shareBudget(sizes, maxTraceBytes) {
		w, cut := failureWindowText(text, kept[i], lines, spans[i], budget, i == len(kept)-1, re)
		search.Windows = append(search.Windows, w)
		search.MatchesOmitted += cut
	}
	return search, nil
}

// failureScan gathers the windows of a search as its matches arrive: the
// first half of [maxFailureWindows] closed windows, a ring of the last half,
// the window still open, and what the ring let go of in between.
type failureScan struct {
	head, tail     []failureWindow
	open           *failureWindow
	windowsOmitted int
	matchesOmitted int
}

// match adds the matching line numbered line, which begins at start and
// ends at end in the text, to the open window when their windows touch or
// overlap and the window's matches stay within [maxFailureWindowMatchSpan],
// and otherwise closes that window and opens one at the line. A window
// closed because its run of matches went on past that span ends on the line
// before the next begins: the line before the new match's leading context,
// or its own last match when the two are nearer than that.
func (s *failureScan) match(line, start, end int) {
	lo := max(line-failureWindowContextLines, 0)
	if s.open != nil && line <= s.open.last+2*failureWindowContextLines+1 {
		if line-s.open.first <= maxFailureWindowMatchSpan {
			s.open.last, s.open.lastStart, s.open.lastEnd = line, start, end
			s.open.hi = line + failureWindowContextLines
			s.open.matches++
			return
		}
		lo = max(s.open.last+1, lo)
		s.open.hi = lo - 1
	}
	s.finish()
	s.open = &failureWindow{
		first: line, last: line, lo: lo, hi: line + failureWindowContextLines,
		firstStart: start, lastStart: start, lastEnd: end, matches: 1,
	}
}

// finish closes the open window, if any: it joins the first half while that
// has room, then the ring of the last half, which, once full, lets go of its
// oldest window, counted with its matches as left out.
func (s *failureScan) finish() {
	if s.open == nil {
		return
	}
	w := *s.open
	s.open = nil
	switch {
	case len(s.head) < maxFailureWindows-maxFailureWindows/2:
		s.head = append(s.head, w)
	case len(s.tail) < maxFailureWindows/2:
		s.tail = append(s.tail, w)
	default:
		s.windowsOmitted++
		s.matchesOmitted += s.tail[0].matches
		s.tail = append(s.tail[1:], w)
	}
}

// windowSpan returns where in text the lines w shows begin and end, its
// matches with up to [failureWindowContextLines] lines on each side, as far
// as the text has lines: the end is that of the last line, its line break
// left out.
func windowSpan(text string, w failureWindow, lines int) [2]int {
	from := w.firstStart
	for range w.first - w.lo {
		from = strings.LastIndexByte(text[:from-1], '\n') + 1
	}
	to := w.lastEnd
	for range min(w.hi, lines-1) - w.last {
		to = lineEnd(text, to+1)
	}
	return [2]int{from, to}
}

// shareBudget divides budget bytes among windows of the given sizes: none
// gets more than its size, and what a small window does not need is shared
// by the larger ones, so the shares add up to budget at most and every
// window fits whole whenever they all fit together.
func shareBudget(sizes []int, budget int) []int {
	order := make([]int, len(sizes))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return sizes[a] - sizes[b] })
	shares := make([]int, len(sizes))
	for k, i := range order {
		shares[i] = min(sizes[i], budget/(len(order)-k))
		budget -= shares[i]
	}
	return shares
}

// failureWindowText returns window w, whose lines span in text, as the
// output carries it, and how many of its matching lines it leaves out;
// last is set for the last window the search answers. A window within
// budget is its lines whole. A larger one keeps the lines from its first
// match to its last when they fit the budget together, and otherwise the
// lines around one match: its last when last is set, so the last matching
// line searched, a failed job's verdict under the default patterns, is
// always shown, and its first otherwise. From there it takes the next line
// below or above, whichever side has fewer so far and below on a tie, until
// the next line on either side would pass the budget; a matching line
// longer than the budget is cut to the budget around the match
// ([cutAroundMatch]). A window that keeps one match of several counts its
// matches again over the part kept, which is within budget and so bounded,
// to say how many the cut left out and which is the first it shows.
func failureWindowText(text string, w failureWindow, lines int, span [2]int, budget int, last bool, re *regexp.Regexp) (out TraceFailureWindow, cutMatches int) {
	startLine, endLine := w.lo, min(w.hi, lines-1)
	out = TraceFailureWindow{StartLine: startLine + 1, EndLine: endLine + 1, MatchLine: w.first + 1}
	if span[1]-span[0] <= budget {
		out.Text = text[span[0]:span[1]]
		return out, 0
	}
	out.Cut = true
	top, bottom := w.first, w.last
	g := windowGrowth{text: text, lo: w.firstStart, hi: w.lastEnd, budget: budget}
	if g.hi-g.lo > budget {
		if last {
			top, g.lo = w.last, w.lastStart
		} else {
			bottom, g.hi = w.first, lineEnd(text, w.firstStart)
		}
	}
	if g.hi-g.lo > budget {
		out.StartLine, out.EndLine, out.MatchLine = top+1, top+1, top+1
		out.Text = cutAroundMatch(text[g.lo:g.hi], budget, re)
		return out, w.matches - 1
	}
	above, below := 0, 0
	upOpen, downOpen := startLine < top, endLine > bottom
	for upOpen || downOpen {
		if downOpen && (below <= above || !upOpen) {
			if downOpen = g.down(); downOpen {
				below++
				downOpen = bottom+below < endLine
			}
			continue
		}
		if upOpen = g.up(); upOpen {
			above++
			upOpen = top-above > startLine
		}
	}
	out.StartLine, out.EndLine = top-above+1, bottom+below+1
	out.Text = text[g.lo:g.hi]
	if top == w.first && bottom == w.last {
		return out, 0
	}
	fromLine := max(top-above, w.first)
	shown, firstShown := matchingLines(text, max(g.lo, w.firstStart), min(g.hi, w.lastEnd), re)
	out.MatchLine = fromLine + firstShown + 1
	return out, w.matches - shown
}

// matchingLines counts the lines of text from the one that begins at start
// to the one that ends at end that re matches, and returns where the first
// of them is, counted in lines from the one at start.
func matchingLines(text string, start, end int, re *regexp.Regexp) (n, first int) {
	for line := 0; start <= end; line++ {
		e := lineEnd(text, start)
		if re.MatchString(text[start:e]) {
			if n == 0 {
				first = line
			}
			n++
		}
		start = e + 1
	}
	return n, first
}

// lineEnd returns where the line of text that begins at start ends: at its
// line break, or at the end of the text for a last line without one.
func lineEnd(text string, start int) int {
	if i := strings.IndexByte(text[start:], '\n'); i >= 0 {
		return start + i
	}
	return len(text)
}

// windowGrowth is the part of a window [failureWindowText] keeps while it
// grows a line at a time from the match or matches it starts from:
// text[lo:hi], whole lines, never more than budget bytes.
type windowGrowth struct {
	text           string
	lo, hi, budget int
}

// down takes the line below the part when the part stays within budget
// with it, and reports whether it did. The caller knows the line exists.
func (g *windowGrowth) down() bool {
	end := lineEnd(g.text, g.hi+1)
	if end-g.lo > g.budget {
		return false
	}
	g.hi = end
	return true
}

// up takes the line above the part when the part stays within budget with
// it, and reports whether it did. The caller knows the line exists.
func (g *windowGrowth) up() bool {
	start := strings.LastIndexByte(g.text[:g.lo-1], '\n') + 1
	if g.hi-start > g.budget {
		return false
	}
	g.lo = start
	return true
}

// cutAroundMatch returns budget bytes at most of line, which re matches,
// taken around the match: a quarter of the budget before it where the line
// has that much, and the rest from there on, both ends moved inward to the
// start of a character so what is kept of valid UTF-8 stays valid.
func cutAroundMatch(line string, budget int, re *regexp.Regexp) string {
	at := 0
	if loc := re.FindStringIndex(line); loc != nil {
		at = loc[0]
	}
	from := max(0, min(at-budget/4, len(line)-budget))
	to := from + budget
	for from < to && !utf8.RuneStart(line[from]) {
		from++
	}
	for to < len(line) && to > from && !utf8.RuneStart(line[to]) {
		to--
	}
	return line[from:to]
}
