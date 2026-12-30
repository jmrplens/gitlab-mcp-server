// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// trace_failures_test.go covers the failure search of a job log read with
// around_failures: the windows it answers over recorded logs of a failing
// Go, Node and Python job, the bounds on windows, lines, bytes and pattern
// length, and the refusals of a pattern RE2 does not accept.
package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// jobFailedVerdict is the line GitLab Runner ends the log of a failed job
// with, which the default patterns match.
const jobFailedVerdict = "ERROR: Job failed: exit code 1"

// afterFailurePadding is the output a job prints after its failure, at least
// size bytes of it, none of which a default pattern matches: an artifact
// upload, the kind of after_script output that pushed the failure out of the
// 100 KB tail in issue 1714.
func afterFailurePadding(size int) string {
	var b strings.Builder
	for i := 1; b.Len() < size; i++ {
		fmt.Fprintf(&b, "uploading coverage artifact chunk %d of the report .......\n", i)
	}
	return b.String()
}

// traceLines splits a job log into its lines, the line break that ends the
// last one dropped.
func traceLines(log string) []string {
	return strings.Split(strings.TrimSuffix(log, "\n"), "\n")
}

// recordedFailingLogs are the outputs of a failing Go, Node and Python job,
// each in a file of testdata holding what the command printed, standard
// output and error together and byte for byte, when it was run on
// 2026-12-12: go test under Go 1.27.0, npm ci without a lockfile under npm
// 11.21.3 (whose errors begin "npm error", where npm 9 and before began them
// "npm ERR!"), a Python 3.14.7 script ending in a traceback, and pytest
// 7.2.1. The runner's echo of the command is the line the test writes before
// it, and failure is the line in each that says what failed.
var recordedFailingLogs = []struct {
	name, command, file, failure string
}{
	{"go test", "go test ./...", "failing_go_test.txt", "checkout_test.go:7: expected 200, got 500"},
	{"npm ci", "npm ci", "failing_npm_ci.txt", "npm error The `npm ci` command can only install with an existing package-lock.json or"},
	{"python", "python3 manage.py migrate", "failing_python_traceback.txt", "ValueError: invalid literal for int() with base 10: 'abc'"},
	{"pytest", "pytest tests", "failing_pytest.txt", "E       AssertionError: assert False"},
}

// TestJobTrace_AroundFailures_FindsAFailureFarFromTheEnd verifies the option
// over recorded logs of a failing Go, Node and Python job whose failure is
// followed by more than 100 KB of output: the end of the log, which a read
// without the option answers, leaves the failure out, and the read with it
// answers the windows around the failure and the one around the runner's
// verdict, numbered as the lines of the whole log, with trace left empty.
func TestJobTrace_AroundFailures_FindsAFailureFarFromTheEnd(t *testing.T) {
	for _, tc := range recordedFailingLogs {
		t.Run(tc.name, func(t *testing.T) {
			recorded, err := os.ReadFile(filepath.Join("testdata", tc.file))
			if err != nil {
				t.Fatalf("reading the recorded log: %v", err)
			}
			before := "Running with gitlab-runner 19.5.0\n" + "Preparing the docker executor\n" + "$ " + tc.command + "\n"
			log := before + string(recorded) + afterFailurePadding(150<<10) + jobFailedVerdict + "\n"
			client := serveTrace(t, log)

			tail, err := Trace(t.Context(), client, TraceInput{ProjectID: "42", JobID: 100})
			if err != nil {
				t.Fatalf("Trace() error: %v", err)
			}
			if strings.Contains(tail.Trace, tc.failure) {
				t.Fatalf("the end of the log carries the failure, want a log whose failure is past the 100 KB tail")
			}

			out, err := Trace(t.Context(), client, TraceInput{ProjectID: "42", JobID: 100, AroundFailures: true})
			if err != nil {
				t.Fatalf("Trace(around_failures) error: %v", err)
			}
			s := out.FailureSearch
			if s == nil || out.Trace != "" || out.Truncated || out.OmittedBytes != 0 {
				t.Fatalf("answered search %v, trace %d bytes, truncated %v, omitted %d; want a search, no trace, nothing left out", s, len(out.Trace), out.Truncated, out.OmittedBytes)
			}
			assertFailureAndVerdictWindows(t, log, *s, tc.failure)
		})
	}
}

// assertFailureAndVerdictWindows holds a default search of log to the
// windows a failing job's log has: each is the lines of the log it spans,
// the first is around a line the default patterns match, the failure among
// them, and the last ends the log at the runner's verdict. A failure that
// prints many matching lines, as npm does, may take several windows before
// the verdict's.
func assertFailureAndVerdictWindows(t *testing.T, log string, s TraceFailureSearch, failure string) {
	t.Helper()
	lines := traceLines(log)
	if s.Pattern != defaultFailurePattern || s.LinesSearched != len(lines) {
		t.Errorf("pattern %q over %d lines, want the default over the %d lines of the log", s.Pattern, s.LinesSearched, len(lines))
	}
	if len(s.Windows) < 2 || s.WindowsOmitted != 0 || s.MatchesOmitted != 0 {
		t.Fatalf("answered %d windows, %d left out with %d matches; want the failure's and the verdict's, nothing left out: %+v", len(s.Windows), s.WindowsOmitted, s.MatchesOmitted, s.Windows)
	}
	for i, w := range s.Windows {
		if w.Text != strings.Join(lines[w.StartLine-1:w.EndLine], "\n") {
			t.Errorf("window %d is not the lines %d to %d of the log: %q", i, w.StartLine, w.EndLine, w.Text)
		}
	}
	first, last := s.Windows[0], s.Windows[len(s.Windows)-1]
	if !strings.Contains(first.Text, failure) {
		t.Errorf("first window, lines %d to %d, is %q; want the failure among them", first.StartLine, first.EndLine, first.Text)
	}
	if !defaultFailureRegexp.MatchString(lines[first.MatchLine-1]) {
		t.Errorf("first window's match line %d is %q, want a line the default patterns match", first.MatchLine, lines[first.MatchLine-1])
	}
	if last.EndLine != len(lines) || !strings.HasSuffix(last.Text, jobFailedVerdict) || last.MatchLine != len(lines) {
		t.Errorf("last window, lines %d to %d with its match at %d, ends %q; want it to end the log at its verdict on line %d", last.StartLine, last.EndLine, last.MatchLine, last.Text[max(0, len(last.Text)-40):], len(lines))
	}
}

// numberedLog is a log of n lines, "line 00001 ok" and so on, with the lines
// numbered in failed, counted from 1, reading "line 00042 FAILED" instead.
func numberedLog(n int, failed ...int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		verdict := "ok"
		for _, f := range failed {
			if f == i {
				verdict = "FAILED"
			}
		}
		fmt.Fprintf(&b, "line %05d %s\n", i, verdict)
	}
	return b.String()
}

// searchOf reads log with around_failures and returns the search, failing
// the test on an error or a read with no search.
func searchOf(t *testing.T, log string, input TraceInput) (TraceOutput, TraceFailureSearch) {
	t.Helper()
	input.ProjectID, input.JobID, input.AroundFailures = "42", 100, true
	out, err := Trace(t.Context(), serveTrace(t, log), input)
	if err != nil {
		t.Fatalf("Trace(around_failures) error: %v", err)
	}
	if out.FailureSearch == nil {
		t.Fatal("Trace(around_failures) answered no failure search")
	}
	return out, *out.FailureSearch
}

// TestJobTrace_AroundFailures_WindowsAreTheLinesAroundEachMatch verifies the
// lines a window spans: twenty on each side of its match, fewer at the edges
// of the log, and one window for matches whose windows touch or overlap,
// until its matches would span more than 41 lines, where it ends on the line
// before the next window begins.
func TestJobTrace_AroundFailures_WindowsAreTheLinesAroundEachMatch(t *testing.T) {
	type span struct{ start, end, match int }
	for _, tc := range []struct {
		name    string
		failed  []int
		windows []span
	}{
		{"one match in the middle", []int{100}, []span{{80, 120, 100}}},
		{"windows that touch are one", []int{100, 141}, []span{{80, 161, 100}}},
		{"windows a line apart are two", []int{100, 142}, []span{{80, 120, 100}, {122, 162, 142}}},
		{"a run past the span ends where the next begins", []int{100, 141, 142}, []span{{80, 141, 100}, {142, 162, 142}}},
		{"a split run keeps the next one's context", []int{100, 130, 160}, []span{{80, 139, 100}, {140, 180, 160}}},
		{"the first and the last line", []int{1, 300}, []span{{1, 21, 1}, {280, 300, 300}}},
		{"no match", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := numberedLog(300, tc.failed...)
			lines := traceLines(log)
			out, s := searchOf(t, log, TraceInput{})
			if s.Matches != len(tc.failed) || len(s.Windows) != len(tc.windows) || out.Truncated {
				t.Fatalf("answered %d matches in %+v, truncated %v; want %d matches in windows %v", s.Matches, s.Windows, out.Truncated, len(tc.failed), tc.windows)
			}
			for i, want := range tc.windows {
				w := s.Windows[i]
				if (span{w.StartLine, w.EndLine, w.MatchLine}) != want || w.Cut {
					t.Errorf("window %d spans %d to %d with its match at %d, cut %v; want %v, whole", i, w.StartLine, w.EndLine, w.MatchLine, w.Cut, want)
				}
				if text := strings.Join(lines[want.start-1:want.end], "\n"); w.Text != text {
					t.Errorf("window %d is %q, want %q", i, w.Text, text)
				}
			}
		})
	}
}

// TestJobTrace_AroundFailures_KeepsTheFirstAndLastWindows verifies the bound
// on windows: matches in more than ten windows answer the first five and the
// last five, and the windows between them are counted as left out with the
// matches they hold.
func TestJobTrace_AroundFailures_KeepsTheFirstAndLastWindows(t *testing.T) {
	failed := make([]int, 0, 12)
	for i := range 12 {
		failed = append(failed, 50+100*i)
	}
	failed = append(failed, 552) // shares the window of line 550, which is left out
	out, s := searchOf(t, numberedLog(1300, failed...), TraceInput{})
	var matchLines []int
	for _, w := range s.Windows {
		matchLines = append(matchLines, w.MatchLine)
	}
	want := []int{50, 150, 250, 350, 450, 750, 850, 950, 1050, 1150}
	if !reflect.DeepEqual(matchLines, want) || len(s.Windows) != maxFailureWindows {
		t.Errorf("windows match at lines %v, want the first five and the last five %v", matchLines, want)
	}
	if s.Matches != 13 || s.WindowsOmitted != 2 || s.MatchesOmitted != 3 || !out.Truncated {
		t.Errorf("matches %d, windows omitted %d, matches omitted %d, truncated %v; want 13, 2, 3 and truncated", s.Matches, s.WindowsOmitted, s.MatchesOmitted, out.Truncated)
	}
}

// TestJobTrace_AroundFailures_DenseRun_KeepsTheLastFailure verifies a run of
// matches longer than one window spans, the many failures of a large test
// suite, a FAILED every few lines over thousands of lines before the
// runner's verdict, each log searched whole: it is several consecutive
// windows that share no line, so the first five and the last five are
// kept, the last ending the log at its verdict, and every match is either
// in a window shown or counted as left out, those of the windows between
// and those a cut to fit left out alike. With lines of 85 bytes the windows
// fit whole. With lines of 200 bytes they are cut and the lines from a
// window's first match to its last still fit, and with lines of 300 those
// lines do not, so the last window keeps the lines around its last match,
// the verdict, and the others those around their first. The 5037-line and
// the 300-byte shapes are the ones where the last window used to be grown
// from its first match and left the verdict out.
func TestJobTrace_AroundFailures_DenseRun_KeepsTheLastFailure(t *testing.T) {
	for _, tc := range []struct {
		name         string
		lines, width int
		every        int
		cut          bool
	}{
		{"lines of 85 bytes, a match every 30", 6000, 85, 30, false},
		{"lines of 200 bytes, a match every 20", 5000, 200, 20, true},
		{"5037 lines of 200 bytes, a match every 20", 5037, 200, 20, true},
		{"lines of 300 bytes, a match every 7", 5000, 300, 7, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := denseFailingLog(tc.lines, tc.width, tc.every)
			lines := traceLines(log)
			s, err := searchFailures(t.Context(), log, defaultFailureRegexp)
			if err != nil {
				t.Fatalf("searchFailures error: %v", err)
			}
			if s.LinesSearched != len(lines) || len(s.Windows) != maxFailureWindows || s.WindowsOmitted == 0 {
				t.Fatalf("answered %d windows over %d lines, %d left out; want %d windows over the %d lines, some left out", len(s.Windows), s.LinesSearched, s.WindowsOmitted, maxFailureWindows, len(lines))
			}
			shown, cut := windowsOfTheLog(t, lines, s.Windows)
			if want := tc.lines/tc.every + 1; s.Matches != want || shown+s.MatchesOmitted != s.Matches {
				t.Errorf("matches %d, shown %d, left out %d; want %d matches, each shown or left out", s.Matches, shown, s.MatchesOmitted, want)
			}
			if cut != tc.cut {
				t.Errorf("a window cut %v, want %v", cut, tc.cut)
			}
			assertEndsAtTheVerdict(t, lines, s.Windows)
		})
	}
}

// assertEndsAtTheVerdict holds the last of windows to ending the log, whose
// lines are lines, at the runner's verdict, and every window's match line to
// one it shows that the default patterns match.
func assertEndsAtTheVerdict(t *testing.T, lines []string, windows []TraceFailureWindow) {
	t.Helper()
	for i, w := range windows {
		if w.MatchLine < w.StartLine || w.MatchLine > w.EndLine || !defaultFailureRegexp.MatchString(lines[w.MatchLine-1]) {
			t.Errorf("window %d, lines %d to %d, has its match at line %d; want a line it shows that the default patterns match", i, w.StartLine, w.EndLine, w.MatchLine)
		}
	}
	if last := windows[len(windows)-1]; last.EndLine != len(lines) || !strings.HasSuffix(last.Text, jobFailedVerdict) {
		t.Errorf("the last window spans %d to %d of %d lines, cut %v; want it to end the log at its verdict", last.StartLine, last.EndLine, len(lines), last.Cut)
	}
}

// TestJobTrace_AroundFailures_RandomDenseRuns_ShowTheVerdict verifies, over
// many failing logs of random length, line width and density of matches,
// each ending at the runner's verdict and searched whole, that the last
// window always ends the log at the verdict, whether the windows fit, are
// cut with all their matches or are cut around one; that each window is the
// lines of the log it spans and starts after the one before it ends; that
// every match is shown or counted as left out; and that the windows stay
// within the 100 KB budget. The generator is seeded, so a failure names a
// shape that reproduces, and the logs are drawn before the cases run in
// parallel.
func TestJobTrace_AroundFailures_RandomDenseRuns_ShowTheVerdict(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1714, 20261212)) //nolint:gosec // seeded test shapes, not a security decision
	for range randomDenseRuns {
		n, width, jitter, oneIn := 1+rng.IntN(3000), 10+rng.IntN(800), rng.IntN(800), 1+rng.IntN(40)
		// At most about 128 KB of log, past the 100 KB the windows share, so
		// the cases stay quick under the race detector and still cut.
		n = min(n, (128<<10)/(width+jitter/2+1))
		log := randomFailingLog(rng, n, width, jitter, oneIn)
		t.Run(fmt.Sprintf("%d lines of %d to %d bytes, one in %d failing", n, width, width+jitter, oneIn), func(t *testing.T) {
			t.Parallel()
			lines := traceLines(log)
			s, err := searchFailures(t.Context(), log, defaultFailureRegexp)
			if err != nil {
				t.Fatalf("searchFailures error: %v", err)
			}
			if len(s.Windows) == 0 || len(s.Windows) > maxFailureWindows || s.LinesSearched != len(lines) {
				t.Fatalf("answered %d windows over %d lines; want 1 to %d over the %d lines", len(s.Windows), s.LinesSearched, maxFailureWindows, len(lines))
			}
			shown, _ := windowsOfTheLog(t, lines, s.Windows)
			if shown+s.MatchesOmitted != s.Matches {
				t.Errorf("matches %d, shown %d, left out %d; want each shown or left out", s.Matches, shown, s.MatchesOmitted)
			}
			total := 0
			for _, w := range s.Windows {
				total += len(w.Text)
			}
			if total > maxTraceBytes {
				t.Errorf("the windows carry %d bytes, want at most %d", total, maxTraceBytes)
			}
			assertEndsAtTheVerdict(t, lines, s.Windows)
		})
	}
}

// randomDenseRuns is how many random logs
// TestJobTrace_AroundFailures_RandomDenseRuns_ShowTheVerdict searches.
const randomDenseRuns = 120

// randomFailingLog is a log of n lines drawn from rng, each width bytes and
// up to jitter more, its line break counted, about one in oneIn of them
// reading FAILED, followed by the runner's verdict.
func randomFailingLog(rng *rand.Rand, n, width, jitter, oneIn int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		verdict := "ok"
		if rng.IntN(oneIn) == 0 {
			verdict = "FAILED"
		}
		prefix := fmt.Sprintf("test_case_%05d %s ", i, verdict)
		fmt.Fprintf(&b, "%s%s\n", prefix, strings.Repeat(".", max(0, width+rng.IntN(jitter+1)-len(prefix)-1)))
	}
	return b.String() + jobFailedVerdict + "\n"
}

// denseFailingLog is a log of n lines of width bytes each, its line break
// counted, every one numbered from 1 by a multiple of every reading FAILED,
// followed by the runner's verdict.
func denseFailingLog(n, width, every int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		verdict := "ok"
		if i%every == 0 {
			verdict = "FAILED"
		}
		prefix := fmt.Sprintf("test_case_%05d %s ", i, verdict)
		fmt.Fprintf(&b, "%s%s\n", prefix, strings.Repeat(".", width-len(prefix)-1))
	}
	return b.String() + jobFailedVerdict + "\n"
}

// windowsOfTheLog holds each window to the lines of the log it spans and to
// starting after the one before it ends, and returns how many of the lines
// the windows show the default patterns match and whether any was cut.
func windowsOfTheLog(t *testing.T, lines []string, windows []TraceFailureWindow) (shown int, cut bool) {
	t.Helper()
	for i, w := range windows {
		if w.Text != strings.Join(lines[w.StartLine-1:w.EndLine], "\n") {
			t.Errorf("window %d is not the lines %d to %d of the log", i, w.StartLine, w.EndLine)
		}
		if i > 0 && w.StartLine <= windows[i-1].EndLine {
			t.Errorf("window %d starts at line %d, within window %d, which ends at %d", i, w.StartLine, i-1, windows[i-1].EndLine)
		}
		for line := range strings.SplitSeq(w.Text, "\n") {
			if defaultFailureRegexp.MatchString(line) {
				shown++
			}
		}
		cut = cut || w.Cut
	}
	return shown, cut
}

// TestJobTrace_AroundFailures_ShareTheTraceBudget verifies the bound on
// bytes: ten windows of 1000-byte lines are each cut to their share of the
// 100 KB a trace read answers, 10 KB, which holds ten of their lines: the
// match and the lines nearest it, taken below first on a tie, so five below
// and four above. Their text together stays within the 100 KB.
func TestJobTrace_AroundFailures_ShareTheTraceBudget(t *testing.T) {
	var b strings.Builder
	filler := strings.Repeat("x", 1000)
	for i := 1; i <= 1000; i++ {
		verdict := "ok"
		if i%100 == 50 {
			verdict = "FAILED"
		}
		fmt.Fprintf(&b, "%05d %s %s\n", i, verdict, filler[:1000-len(verdict)-7])
	}
	log := b.String()
	lines := traceLines(log)
	out, s := searchOf(t, log, TraceInput{})
	if len(s.Windows) != maxFailureWindows || !out.Truncated {
		t.Fatalf("answered %d windows, truncated %v; want %d, truncated", len(s.Windows), out.Truncated, maxFailureWindows)
	}
	total := 0
	for i, w := range s.Windows {
		total += len(w.Text)
		if !w.Cut || w.StartLine != w.MatchLine-4 || w.EndLine != w.MatchLine+5 {
			t.Errorf("window %d spans %d to %d around %d, cut %v; want four lines above its match and five below, cut", i, w.StartLine, w.EndLine, w.MatchLine, w.Cut)
		}
		if w.Text != strings.Join(lines[w.StartLine-1:w.EndLine], "\n") {
			t.Errorf("window %d is not the lines %d to %d of the log", i, w.StartLine, w.EndLine)
		}
	}
	if total > maxTraceBytes {
		t.Errorf("the windows carry %d bytes, want at most %d", total, maxTraceBytes)
	}
}

// TestJobTrace_AroundFailures_CutsALongLineAroundItsMatch verifies a matching
// line longer than the whole budget: it is answered alone, cut to the budget
// around the match on character boundaries.
func TestJobTrace_AroundFailures_CutsALongLineAroundItsMatch(t *testing.T) {
	line := strings.Repeat("é", 100<<10) + "FAILED here" + strings.Repeat("é", 50<<10)
	log := "before\n" + line + "\nafter\n"
	_, s := searchOf(t, log, TraceInput{})
	if len(s.Windows) != 1 {
		t.Fatalf("answered %d windows, want one", len(s.Windows))
	}
	w := s.Windows[0]
	if !w.Cut || w.StartLine != 2 || w.EndLine != 2 || w.MatchLine != 2 {
		t.Errorf("window spans %d to %d around %d, cut %v; want line 2 alone, cut", w.StartLine, w.EndLine, w.MatchLine, w.Cut)
	}
	if len(w.Text) > maxTraceBytes || !utf8.ValidString(w.Text) || !strings.Contains(w.Text, "FAILED here") {
		t.Errorf("window carries %d bytes, valid UTF-8 %v, holding the match %v; want at most %d valid bytes around the match", len(w.Text), utf8.ValidString(w.Text), strings.Contains(w.Text, "FAILED here"), maxTraceBytes)
	}
}

// TestJobTrace_AroundFailures_SearchesTheEndTheTailIsCutFrom verifies the
// bound on what is searched: the last 1000 KB of the log, so a failure 900
// KB before the end is found, one further back is not, and the bytes before
// the part searched are counted as left out.
func TestJobTrace_AroundFailures_SearchesTheEndTheTailIsCutFrom(t *testing.T) {
	for _, tc := range []struct {
		name    string
		padding int
		found   bool
	}{
		{"900 KB before the end", 900 << 10, true},
		{"1100 KB before the end", 1100 << 10, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := "--- FAIL: TestCheckout (0.00s)\n" + afterFailurePadding(tc.padding) + jobFailedVerdict + "\n"
			out, s := searchOf(t, log, TraceInput{})
			found := len(s.Windows) == 2 && strings.HasPrefix(s.Windows[0].Text, "--- FAIL: TestCheckout")
			if found != tc.found || (out.OmittedBytes > 0) == tc.found || out.Truncated == tc.found {
				t.Errorf("found the failure %v with %d bytes omitted, truncated %v; want found %v", found, out.OmittedBytes, out.Truncated, tc.found)
			}
			if !tc.found && !strings.HasPrefix(log[out.OmittedBytes:], "uploading coverage artifact chunk") {
				t.Errorf("the part searched starts %q, want the start of a line", log[out.OmittedBytes:out.OmittedBytes+40])
			}
		})
	}
}

// TestJobTrace_AroundFailures_TimestampedLog_ReadsAsTheJobPrintedIt verifies
// that the search reads the text the tail does: a log the runner timestamped
// answers the same windows as the same log written without timestamps.
func TestJobTrace_AroundFailures_TimestampedLog_ReadsAsTheJobPrintedIt(t *testing.T) {
	plain := markupLog(300 << 10)
	input := TraceInput{FailurePattern: "FATAL|Step 1[0-9]{2}$"}
	_, want := searchOf(t, plain, input)
	_, got := searchOf(t, timestamped(plain), input)
	if len(want.Windows) == 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("the timestamped log answered %+v, want the %+v the untimestamped one answers", got, want)
	}
}

// TestJobTrace_AroundFailures_RefusesWhatItCannotSearch verifies the inputs
// refused before any request: a pattern without around_failures,
// around_failures with tail_lines, a pattern over 256 characters, and a
// pattern RE2 does not accept, the backreferences and lookarounds a
// backtracking engine would take exponential time on among them.
func TestJobTrace_AroundFailures_RefusesWhatItCannotSearch(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input TraceInput
		names string
	}{
		{"a pattern alone", TraceInput{FailurePattern: "FAIL"}, "around_failures"},
		{"tail_lines beside it", TraceInput{AroundFailures: true, TailLines: 10}, "tail_lines"},
		{"257 characters", TraceInput{AroundFailures: true, FailurePattern: strings.Repeat("é", maxFailurePatternChars+1)}, "257 characters"},
		{"a backreference", TraceInput{AroundFailures: true, FailurePattern: `(a+)\1`}, "RE2"},
		{"a lookahead", TraceInput{AroundFailures: true, FailurePattern: `FAIL(?=ED)`}, "RE2"},
		{"an unclosed group", TraceInput{AroundFailures: true, FailurePattern: `(FAIL`}, "RE2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.input.ProjectID, tc.input.JobID = "42", 100
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := Trace(t.Context(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.names) {
				t.Errorf("Trace(%+v) error = %v, want a refusal naming %q", tc.input, err, tc.names)
			}
		})
	}
}

// TestJobTrace_AroundFailures_PatternBound_CountsCharacters verifies that a
// pattern of exactly 256 characters is searched with, though it is longer
// than 256 bytes: the bound counts characters, as the schema's maxLength does.
func TestJobTrace_AroundFailures_PatternBound_CountsCharacters(t *testing.T) {
	pattern := strings.Repeat("é", maxFailurePatternChars)
	_, s := searchOf(t, "ok\n"+pattern+"\n", TraceInput{FailurePattern: pattern})
	if s.Pattern != pattern || s.Matches != 1 {
		t.Errorf("searched %q with %d matches, want the 256-character pattern matching once", s.Pattern, s.Matches)
	}
}

// TestJobTrace_AroundFailures_NestedQuantifier_IsLinear verifies the reason
// a caller's pattern is safe to run: RE2 matches it in time linear in the
// line, so the nested quantifier that takes a backtracking engine
// exponential time on a long line of a's that does not match ends at once
// with no match, and with one where the line does.
func TestJobTrace_AroundFailures_NestedQuantifier_IsLinear(t *testing.T) {
	line := strings.Repeat("a", 200<<10)
	_, s := searchOf(t, line+"b\n"+line+"\n", TraceInput{FailurePattern: `^(a+)+$`})
	if s.Matches != 1 || len(s.Windows) != 1 || s.Windows[0].MatchLine != 2 {
		t.Errorf("answered %d matches in %d windows, want the second line alone", s.Matches, len(s.Windows))
	}
}

// TestTraceFailures_CancelledContext_StopsTheScan verifies that a call
// abandoned once the log has been read stops scanning and returns the
// context's error rather than a search.
func TestTraceFailures_CancelledContext_StopsTheScan(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out, err := traceFailures(ctx, bytes.NewReader([]byte(numberedLog(10, 5))), 100, defaultFailureRegexp, traceWindowBytes)
	if !errors.Is(err, context.Canceled) || out.FailureSearch != nil {
		t.Errorf("traceFailures(cancelled) = %+v, %v; want no search and context.Canceled", out, err)
	}
}

// countedContext is a context that counts how often it is asked whether it has
// ended, and answers that it has from the canceledAt-th time on.
type countedContext struct {
	context.Context
	asked, canceledAt int
}

// Err counts the question and answers it.
func (c *countedContext) Err() error {
	c.asked++
	if c.asked >= c.canceledAt {
		return context.Canceled
	}
	return nil
}

// TestSearchFailures_Context_IsAskedEverySoManyLines verifies how often the
// scan of a long log looks at its context: before the first line and then once
// every [failureScanContextEvery] lines, so a call abandoned in the middle of
// the scan stops there and a scan let run does not pay for the question at
// every line.
func TestSearchFailures_Context_IsAskedEverySoManyLines(t *testing.T) {
	log := strings.Repeat("ok\n", 2*failureScanContextEvery+1)
	for _, tc := range []struct {
		name       string
		canceledAt int
		wantAsked  int
		wantErr    error
	}{
		{"let run", 10, 3, nil},
		{"abandoned in the middle", 2, 2, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := &countedContext{Context: t.Context(), canceledAt: tc.canceledAt}
			if _, err := searchFailures(ctx, log, defaultFailureRegexp); !errors.Is(err, tc.wantErr) {
				t.Errorf("searchFailures() error = %v, want %v", err, tc.wantErr)
			}
			if ctx.asked != tc.wantAsked {
				t.Errorf("the context was asked %d times over %d lines, want %d", ctx.asked, 2*failureScanContextEvery+1, tc.wantAsked)
			}
		})
	}
}

// TestJobTrace_AroundFailures_ASmallWindowLeavesItsShareToALargeOne verifies
// that what a window needs is measured by the text it spans and not by where in
// the log it stands: beside a window of a few hundred bytes far into the log,
// one larger than the whole budget is given all that the small one leaves.
func TestJobTrace_AroundFailures_ASmallWindowLeavesItsShareToALargeOne(t *testing.T) {
	log := strings.Repeat("x", 60<<10) + "\nFAILED one\n" + strings.Repeat("y", 60<<10) + "\n" + strings.Repeat("ok\n", 200) + "FAILED two\n"
	_, s := searchOf(t, log, TraceInput{})
	if len(s.Windows) != 2 {
		t.Fatalf("answered %d windows, want two", len(s.Windows))
	}
	small, large := s.Windows[1], s.Windows[0]
	if small.Cut || small.Text != strings.Repeat("ok\n", failureWindowContextLines)+"FAILED two" {
		t.Errorf("the small window is %q, cut %v; want it whole", small.Text, small.Cut)
	}
	if want := "FAILED one\n" + strings.Repeat("y", 60<<10) + "\n" + strings.Repeat("ok\n", failureWindowContextLines-1); !large.Cut || large.Text != strings.TrimSuffix(want, "\n") {
		t.Errorf("the large window carries %d bytes, cut %v; want the %d from its match on, cut", len(large.Text), large.Cut, len(want)-1)
	}
}

// onlyWindow is the window a search of text for re opens, which is to be one,
// and the lines text has.
func onlyWindow(t *testing.T, text string, re *regexp.Regexp) (w failureWindow, lines int) {
	t.Helper()
	var scan failureScan
	for start := 0; start < len(text); lines++ {
		end := lineEnd(text, start)
		if re.MatchString(text[start:end]) {
			scan.match(lines, start, end)
		}
		start = end + 1
	}
	if scan.open == nil || len(scan.head) != 0 {
		t.Fatalf("a search of %q opened %d windows before %+v, want one alone", text, len(scan.head), scan.open)
	}
	return *scan.open, lines
}

// TestFailureWindowText_TightBudgets_KeepTheLinesThatFit verifies, to the
// byte, what a window larger than its budget keeps: every match when the lines
// from the first to the last fill the budget exactly, one match when they pass
// it, that match cut when it passes the budget alone, and the neighbors on
// whichever side has any, one that fills the budget exactly included.
func TestFailureWindowText_TightBudgets_KeepTheLinesThatFit(t *testing.T) {
	const twoMatches = "aa1\nKO2\nbb3\nKO4\ncc5\n"
	for _, tc := range []struct {
		name        string
		text        string
		budget      int
		last        bool
		want        TraceFailureWindow
		wantLeftOut int
	}{
		{"both matches fill the budget", twoMatches, 11, false, TraceFailureWindow{StartLine: 2, EndLine: 4, MatchLine: 2, Text: "KO2\nbb3\nKO4"}, 0},
		{"a byte less keeps the first match", twoMatches, 10, false, TraceFailureWindow{StartLine: 2, EndLine: 3, MatchLine: 2, Text: "KO2\nbb3"}, 1},
		{"a byte less keeps the last match of the last window", twoMatches, 10, true, TraceFailureWindow{StartLine: 4, EndLine: 5, MatchLine: 4, Text: "KO4\ncc5"}, 1},
		{"a match past the budget is cut", twoMatches, 2, false, TraceFailureWindow{StartLine: 2, EndLine: 2, MatchLine: 2, Text: "KO"}, 1},
		{"and so is the last one of the last window", twoMatches, 2, true, TraceFailureWindow{StartLine: 4, EndLine: 4, MatchLine: 4, Text: "KO"}, 1},
		{"lines below alone", "KO1\nbb2\ncc3\ndd4\n", 11, false, TraceFailureWindow{StartLine: 1, EndLine: 3, MatchLine: 1, Text: "KO1\nbb2\ncc3"}, 0},
		{"lines above alone", "aa1\nbb2\ncc3\nKO4\n", 11, false, TraceFailureWindow{StartLine: 2, EndLine: 4, MatchLine: 4, Text: "bb2\ncc3\nKO4"}, 0},
		{"a line below that fills the budget", "aa1\nKO2\nbb3\n", 7, false, TraceFailureWindow{StartLine: 2, EndLine: 3, MatchLine: 2, Text: "KO2\nbb3"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			re := regexp.MustCompile("KO")
			w, lines := onlyWindow(t, tc.text, re)
			got, leftOut := failureWindowText(tc.text, w, lines, windowSpan(tc.text, w, lines), tc.budget, tc.last, re)
			tc.want.Cut = true
			if got != tc.want || leftOut != tc.wantLeftOut {
				t.Errorf("failureWindowText() = %+v leaving %d matches out, want %+v leaving %d", got, leftOut, tc.want, tc.wantLeftOut)
			}
		})
	}
}

// TestMatchingLines_CountsEveryLineAndPlacesTheFirst verifies the count over
// part of a window: where the first match is, whatever follows it, and a last
// line with nothing in it, which a pattern may match.
func TestMatchingLines_CountsEveryLineAndPlacesTheFirst(t *testing.T) {
	for _, tc := range []struct {
		name, pattern, text string
		wantN, wantFirst    int
	}{
		{"two after a line that does not match", "KO", "ok\nKO\nKO", 2, 1},
		{"an empty last line", "^$", "ok\nok\n", 1, 2},
		{"none", "KO", "ok\nok", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if n, first := matchingLines(tc.text, 0, len(tc.text), regexp.MustCompile(tc.pattern)); n != tc.wantN || first != tc.wantFirst {
				t.Errorf("matchingLines(%q) = %d with the first at %d, want %d at %d", tc.text, n, first, tc.wantN, tc.wantFirst)
			}
		})
	}
}

// TestJobTrace_AroundFailures_LastLineWithoutABreak verifies a log whose last
// line has no line break: the line is searched and its window ends with it.
func TestJobTrace_AroundFailures_LastLineWithoutABreak(t *testing.T) {
	_, s := searchOf(t, "ok\nstill ok\nFAILED at the end", TraceInput{})
	if s.LinesSearched != 3 || len(s.Windows) != 1 || s.Windows[0].Text != "ok\nstill ok\nFAILED at the end" || s.Windows[0].EndLine != 3 {
		t.Errorf("searched %d lines into %+v, want the three lines in one window ending at line 3", s.LinesSearched, s.Windows)
	}
}

// TestCutAroundMatch_CutsOnCharacters verifies that a cut whose start falls
// inside a character moves to the next one, and its end to the start of the
// last whole one, so the text kept is valid UTF-8 around the match.
func TestCutAroundMatch_CutsOnCharacters(t *testing.T) {
	line := strings.Repeat("é", 1000) + "FAILED" + strings.Repeat("é", 1000)
	got := cutAroundMatch(line, 406, regexp.MustCompile("FAILED"))
	if !utf8.ValidString(got) || len(got) > 406 || !strings.Contains(got, "FAILED") || !strings.HasPrefix(got, "é") {
		t.Errorf("cutAroundMatch kept %d bytes, valid UTF-8 %v: %q; want at most 406 valid bytes around FAILED", len(got), utf8.ValidString(got), got)
	}
}

// TestCutAroundMatch_WhereTheBudgetFalls_KeepsWhatFits holds the ends of the
// cut: a match near the end of the line leaves its share of the budget to what
// comes before it, a line the pattern does not match is cut from its start,
// and one with no character in it leaves nothing.
func TestCutAroundMatch_WhereTheBudgetFalls_KeepsWhatFits(t *testing.T) {
	for _, tc := range []struct{ name, line, want string }{
		{"a match at the end", "0123456789KO", "89KO"},
		{"a match further from it than the budget", "0123KO6789", "3KO6"},
		{"no match", "0123456789", "0123"},
		{"no character", strings.Repeat("\xa9", 10), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cutAroundMatch(tc.line, 4, regexp.MustCompile("KO")); got != tc.want {
				t.Errorf("cutAroundMatch(%q) = %q, want %q", tc.line, got, tc.want)
			}
		})
	}
}

// TestShareBudget_SmallWindowsLeaveTheRestToTheLarge verifies how the budget
// is shared: a window under its share keeps its size and the others split
// what it does not need, the shares never adding up to more than the budget.
func TestShareBudget_SmallWindowsLeaveTheRestToTheLarge(t *testing.T) {
	for _, tc := range []struct {
		sizes []int
		want  []int
	}{
		{[]int{100, 5, 100}, []int{27, 5, 28}},
		{[]int{10, 20}, []int{10, 20}},
		{nil, []int{}},
	} {
		t.Run(fmt.Sprint(tc.sizes), func(t *testing.T) {
			if got := shareBudget(tc.sizes, 60); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("shareBudget(%v, 60) = %v, want %v", tc.sizes, got, tc.want)
			}
		})
	}
}

// TestJobTrace_AroundFailures_LongLog_ReadsOnlyItsEnd holds the search to
// the cost bound of the tail: on top of client-go's read of the body, a
// bounded number of the windows it reads from the end, whatever the log's
// size and however many windows its matches fall in. One line in a thousand
// matches, so the end searched holds more than ten windows, and the last one
// kept reaches the failure on the log's last line.
func TestJobTrace_AroundFailures_LongLog_ReadsOnlyItsEnd(t *testing.T) {
	log := markupLog(16 << 20)
	client := serveTrace(t, log)
	read := allocatedBy(func() {
		if _, _, err := client.GL().Jobs.GetTraceFile("42", 100, gl.WithContext(t.Context())); err != nil {
			t.Fatalf("GetTraceFile() error: %v", err)
		}
	})
	var out TraceOutput
	traced := allocatedBy(func() {
		var err error
		if out, err = Trace(t.Context(), client, TraceInput{ProjectID: "42", JobID: 100, AroundFailures: true, FailurePattern: "number [0-9]*000 |FATAL"}); err != nil {
			t.Fatalf("Trace() error: %v", err)
		}
	})
	t.Logf("Trace(around_failures) allocated %d bytes, client-go's read alone %d, for a log of %d bytes", traced, read, len(log))
	if !raceEnabled && traced > read+20*traceWindowBytes {
		t.Errorf("Trace(around_failures) allocated %d bytes and client-go's read alone %d, want at most twenty windows of %d between them", traced, read, traceWindowBytes)
	}
	s := out.FailureSearch
	if s == nil || len(s.Windows) != maxFailureWindows || s.WindowsOmitted == 0 || !out.Truncated || out.OmittedBytes == 0 {
		t.Fatalf("answered %d windows with %d left out, truncated %v, %d bytes omitted; want %d windows, some left out, and the part before the end not searched", len(s.Windows), s.WindowsOmitted, out.Truncated, out.OmittedBytes, maxFailureWindows)
	}
	if last := s.Windows[len(s.Windows)-1]; !strings.Contains(last.Text, "FATAL unit test") || last.EndLine != s.LinesSearched {
		t.Errorf("the last window ends at line %d of %d and reads %q, want it to end the log at its failure", last.EndLine, s.LinesSearched, last.Text[max(0, len(last.Text)-80):])
	}
}

// TestFormatTraceMarkdown_FailureSearch checks the rendering of a read with
// around_failures: the pattern and counts, each window in a fence under the
// lines it spans, the notes for the part not searched and the windows left
// out, and a next step back to the end of the log.
func TestFormatTraceMarkdown_FailureSearch(t *testing.T) {
	md := FormatTraceMarkdown(TraceOutput{
		JobID:        100,
		Truncated:    true,
		OmittedBytes: 4096,
		FailureSearch: &TraceFailureSearch{
			Pattern:        "FAILED",
			LinesSearched:  900,
			Matches:        14,
			WindowsOmitted: 2,
			MatchesOmitted: 3,
			Windows: []TraceFailureWindow{
				{StartLine: 30, EndLine: 70, MatchLine: 50, Text: "line 50 FAILED"},
				{StartLine: 880, EndLine: 900, MatchLine: 890, Text: "line 890 FAILED ```", Cut: true},
			},
		},
	})
	for _, want := range []string{
		"## Job #100 Trace: Lines Around Failures\n",
		"`FAILED`",
		"900", "14",
		"### Lines 30 to 70, first match at line 50\n",
		"### Lines 880 to 900, first match at line 890, cut to fit\n",
		"````\nline 890 FAILED ```\n````",
		"its first 4096 bytes were not searched",
		"2 windows between the first 5 windows and the last 5 are left out.",
		"3 matching lines are in no window shown, left out with a window or cut from one to fit.",
		"- Use action 'job.trace' to read the end of the log, without around_failures\n",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("FormatTraceMarkdown(failure search) lacks %q:\n%s", want, md)
			}
		})
	}
	if strings.Contains(md, "No line searched matched") {
		t.Errorf("FormatTraceMarkdown(failure search) says no line matched:\n%s", md)
	}
}

// TestFormatTraceMarkdown_FailureSearch_NoMatch checks that a search that
// matched nothing says so rather than rendering an empty card.
func TestFormatTraceMarkdown_FailureSearch_NoMatch(t *testing.T) {
	md := FormatTraceMarkdown(TraceOutput{JobID: 100, FailureSearch: &TraceFailureSearch{Pattern: defaultFailurePattern, LinesSearched: 12, Windows: []TraceFailureWindow{}}})
	if !strings.Contains(md, "No line searched matched the pattern.") || strings.Contains(md, "```\n") || strings.Contains(md, "not searched") {
		t.Errorf("FormatTraceMarkdown(no match) = %q, want the no-match note, no fence and no note on the part searched", md)
	}
	if strings.Contains(md, "are left out") || strings.Contains(md, "in no window shown") {
		t.Errorf("FormatTraceMarkdown(no match) = %q, want no note on windows or lines left out", md)
	}
}

// TestFailurePattern_Default_MatchesTheDecidedFailures pins what the default
// patterns match and what they leave alone, prose that only mentions an
// error among it.
func TestFailurePattern_Default_MatchesTheDecidedFailures(t *testing.T) {
	re := regexp.MustCompile(defaultFailurePattern)
	for _, line := range []string{
		"--- FAIL: TestCheckout (0.00s)",
		"panic: runtime error: index out of range [3] with length 3",
		"npm ERR! code ELIFECYCLE",
		"npm error code 1",
		"Traceback (most recent call last):",
		"FAILED tests/test_api.py::test_login - AssertionError",
		jobFailedVerdict,
	} {
		t.Run(line, func(t *testing.T) {
			if !re.MatchString(line) {
				t.Errorf("the default patterns do not match %q", line)
			}
		})
	}
	for _, line := range []string{
		"ok  \texample.com/app/api\t0.012s",
		"Checking for errors in the build output",
		"retrying a failed download",
	} {
		t.Run("not "+line, func(t *testing.T) {
			if re.MatchString(line) {
				t.Errorf("the default patterns match %q", line)
			}
		})
	}
}
