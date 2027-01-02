// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package jobs

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// serveTraceRange answers the trace route as GitLab 19.0 and later do: the
// bytes of log from byte_offset, clamped to its length, at most byte_limit of
// them. query is told the raw query of each request for the log.
func serveTraceRange(t *testing.T, log string, query *string) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, &testutil.VersionedGitLab{
		VersionStatus: http.StatusOK, VersionBody: `{"version":"19.0.0-ee"}`, Next: traceRangeRoute(log, query),
	})
}

// finishedJob is the job of a log nobody writes to any more.
const finishedJob = `{"id":100,"status":"success","finished_at":"2020-01-01T00:00:00.000Z"}`

// traceRangeRoute is the trace route of [serveTraceRange], beside the route of
// its job, which finished long before.
func traceRangeRoute(log string, query *string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathJobGet {
			testutil.RespondJSON(w, http.StatusOK, finishedJob)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != pathJobTrace {
			http.NotFound(w, r)
			return
		}
		*query = r.URL.RawQuery
		from, _ := strconv.Atoi(r.URL.Query().Get("byte_offset"))
		part := log[min(from, len(log)):]
		if limit, err := strconv.Atoi(r.URL.Query().Get("byte_limit")); err == nil {
			part = part[:min(limit, len(part))]
		}
		w.Header().Set(testHeaderContentType, "text/plain")
		_, _ = w.Write([]byte(part))
	})
}

// TestTrace_ByteRange_ReadsForward verifies what a byte range sends and what
// each part of a log it answers says about where the next one begins.
func TestTrace_ByteRange_ReadsForward(t *testing.T) {
	const log = "first line\nsecond line\nthird line\n"
	long := strings.Repeat("0123456789abcde\n", 10000) // 160000 bytes of whole lines
	unbroken := strings.Repeat("é", 60000)             // 120000 bytes and no line end
	exact := "one\n" + strings.Repeat("x", maxTraceBytes-4)
	cases := []struct {
		name          string
		log           string
		input         TraceInput
		wantQuery     string
		wantTrace     string
		wantNext      int64
		wantTruncated bool
	}{
		{"from the start with no limit", log, TraceInput{ByteOffset: new(int64(0))}, "byte_offset=0", log, 34, false},
		{"from an offset", log, TraceInput{ByteOffset: new(int64(11))}, "byte_offset=11", "second line\nthird line\n", 34, true},
		{"a limit alone ends at a whole line", log, TraceInput{ByteLimit: 15}, "byte_limit=15", "first line\n", 11, true},
		{"a range with both", log, TraceInput{ByteOffset: new(int64(11)), ByteLimit: 13}, "byte_limit=13&byte_offset=11", "second line\n", 23, true},
		{"a line break the limit ends on is left for the next read", log, TraceInput{ByteOffset: new(int64(11)), ByteLimit: 12}, "byte_limit=12&byte_offset=11", "second line", 22, true},
		{"the next read begins with that line break", log, TraceInput{ByteOffset: new(int64(22)), ByteLimit: 12}, "byte_limit=12&byte_offset=22", "\nthird line", 33, true},
		{"a limit shorter than a line keeps what it holds", log, TraceInput{ByteLimit: 5}, "byte_limit=5", "first", 5, true},
		{"a limit the log does not reach", log, TraceInput{ByteLimit: 100}, "byte_limit=100", log, 34, false},
		{"past the end answers nothing", log, TraceInput{ByteOffset: new(int64(90))}, "byte_offset=90", "", 90, true},
		{"markup is counted and not returned", "\x1b[31mred\x1b[0m\nplain\n", TraceInput{ByteLimit: 14}, "byte_limit=14", "red\n", 13, true},
		{"text over 100 KB is cut at a line", long, TraceInput{ByteOffset: new(int64(16))}, "byte_offset=16", long[:maxTraceBytes], 16 + maxTraceBytes, true},
		{"text of exactly 100 KB is answered whole", exact, TraceInput{ByteOffset: new(int64(0))}, "byte_offset=0", exact, maxTraceBytes, false},
		{"text over 100 KB with no line end is cut at a character", "x" + unbroken, TraceInput{ByteOffset: new(int64(0))}, "byte_offset=0", "x" + unbroken[:maxTraceBytes-2], maxTraceBytes - 1, true},
		{"a character cut by the limit is left for the next read", "aé", TraceInput{ByteLimit: 2}, "byte_limit=2", "a", 1, true},
		{"bytes at the start that begin no character are kept", "\x93quoted\x94\n", TraceInput{ByteLimit: 100}, "byte_limit=100", "\x93quoted\x94\n", 9, false},
		{"and so are the ones an offset in a line begins with", "a\n\xbf\xbf\xbf\xbf?\n", TraceInput{ByteOffset: new(int64(2))}, "byte_offset=2", "\xbf\xbf\xbf\xbf?\n", 8, true},
		{"a color code cut by the limit is left for the next read", "ab\x1b[31mred\n", TraceInput{ByteLimit: 4}, "byte_limit=4", "ab", 2, true},
		{"a section marker cut by the limit is left for the next read", "ab section_start:17:step\rtext\n", TraceInput{ByteLimit: 20}, "byte_limit=20", "ab ", 3, true},
		{"the first letters of a section marker are left for the next read", "ab section_start:17:step\rtext\n", TraceInput{ByteLimit: 7}, "byte_limit=7", "ab ", 3, true},
		{"a whole marker with no line end is counted and not returned", "section_end:1:a\rtext and more", TraceInput{ByteLimit: 20}, "byte_limit=20", "text", 20, true},
		{"a log that is over inside a color code is read to its end", "ab\x1b[3", TraceInput{ByteOffset: new(int64(0))}, "byte_offset=0", "ab\x1b[3", 5, false},
		{"what a log is over inside of is read when it is all there is", "ab\x1b[3", TraceInput{ByteOffset: new(int64(2))}, "byte_offset=2", "\x1b[3", 5, true},
		{"a log that is over inside a timestamp is read to its end", "ab\n2026-10-13T18:57:48.608003Z 0", TraceInput{ByteLimit: 100}, "byte_limit=100", "ab\n2026-10-13T18:57:48.608003Z 0", 32, false},
		{"a log that is over inside a section marker is read to its end", "ab\nsection_end:17:st", TraceInput{ByteLimit: 100}, "byte_limit=100", "ab\n", 20, false},
		{"a log that is over inside a character is read to its end", "caf\xc3", TraceInput{ByteLimit: 100}, "byte_limit=100", "caf\xc3", 4, false},
		{"the last line break of a log that is over is read after a cut color code", lineHeader + "ab\x1b[31\n", TraceInput{ByteLimit: 100}, "byte_limit=100", "ab\x1b[31\n", 39, false},
		{"the color code is read whole once the log goes on", lineHeader + "ab\x1b[31\n" + pieceHeader + ";1mrest\n", TraceInput{ByteOffset: new(int64(34))}, "byte_offset=34", "rest\n", 79, true},
		{"an escape byte the next line shows to end its line is text", lineHeader + "ab\x1b\n" + lineHeader + "next\n", TraceInput{ByteOffset: new(int64(34))}, "byte_offset=34", "\x1b\nnext\n", 73, true},
		{"bytes that are no character are passed", "\xff\xff\xff\xff", TraceInput{ByteLimit: 2}, "byte_limit=2", "\xff\xff", 2, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var query string
			tc.input.ProjectID, tc.input.JobID = "42", 100
			out, err := Trace(t.Context(), serveTraceRange(t, tc.log, &query), tc.input)
			if err != nil {
				t.Fatalf("Trace() error: %v", err)
			}
			if query != tc.wantQuery {
				t.Errorf("query = %q, want %q", query, tc.wantQuery)
			}
			if out.Trace != tc.wantTrace {
				t.Errorf("Trace = %d bytes %.60q, want %d bytes %.60q", len(out.Trace), out.Trace, len(tc.wantTrace), tc.wantTrace)
			}
			if out.NextByteOffset == nil || *out.NextByteOffset != tc.wantNext {
				t.Errorf("NextByteOffset = %v, want %d", out.NextByteOffset, tc.wantNext)
			}
			if out.Truncated != tc.wantTruncated {
				t.Errorf("Truncated = %v, want %v", out.Truncated, tc.wantTruncated)
			}
			wantOmitted := 0
			if tc.input.ByteOffset != nil {
				wantOmitted = int(*tc.input.ByteOffset)
			}
			if out.OmittedBytes != wantOmitted {
				t.Errorf("OmittedBytes = %d, want the %d bytes before the range", out.OmittedBytes, wantOmitted)
			}
		})
	}
}

// TestTrace_ByteRange_ReadingOnCoversTheLog verifies that following
// next_byte_offset from 0 answers the text of the log once, with nothing of
// the runner's markup in it, and stops at the log's end, whatever the limit
// cuts. The smallest limit is the one that holds the longest piece of the log
// that cannot be cut, its section marker.
func TestTrace_ByteRange_ReadingOnCoversTheLog(t *testing.T) {
	log := "section_start:17:step\r\x1b[0K" + strings.Repeat("línea \x1b[31mde\x1b[0;m prueba\n", 40) + "no line end €"
	for _, limit := range []int64{23, 29, 64, maxTraceRangeBytes} {
		t.Run(strconv.FormatInt(limit, 10), func(t *testing.T) {
			var query string
			read, err := readRanges(t, serveTraceRange(t, log, &query), len(log), limit)
			if err != nil {
				t.Fatalf("Trace() error: %v", err)
			}
			if want := toolutil.StripLogMarkup(log); read != want {
				t.Errorf("the parts join to %d bytes %.80q, want the log's %d %.80q", len(read), read, len(want), want)
			}
		})
	}
}

// readRanges follows next_byte_offset from the start of a log of size bytes to
// its end, asking for limit bytes at a time, none for a limit of 0, and answers
// the parts joined. A read that answers an offset it does not move past fails
// the test, and one that is refused ends the reading with its error.
func readRanges(t *testing.T, client *gitlabclient.Client, size int, limit int64) (string, error) {
	t.Helper()
	var read strings.Builder
	for next := int64(0); next < int64(size); {
		out, err := Trace(t.Context(), client, TraceInput{ProjectID: "42", JobID: 100, ByteOffset: &next, ByteLimit: limit})
		if err != nil {
			return read.String(), err
		}
		if *out.NextByteOffset <= next {
			t.Fatalf("next_byte_offset = %d after a read from %d, want it past that", *out.NextByteOffset, next)
		}
		read.WriteString(out.Trace)
		next = *out.NextByteOffset
	}
	return read.String(), nil
}

// The headers GitLab Runner writes in front of a line of a log it timestamps,
// and in front of a piece that continues the line before it.
const (
	lineHeader  = "2026-10-13T18:57:48.608003Z 00O "
	pieceHeader = "2026-10-13T18:57:48.608670Z 00O+"
)

// TestTrace_ByteRange_TimestampedLog_ReadsAsOneWhateverTheLimit verifies that
// a log the runner timestamps reads the same in ranges of any length as in one
// read. The runner breaks a line anywhere when it flushes it, so a color code,
// a section marker and a character stand on both sides of a line break and a
// header, and a range can end at that break, where nothing yet says whether
// the line goes on. Every limit of least or more reads the log to its end, and
// the one below it is refused. Whatever the limit, no range answers text the
// whole log does not hold there.
func TestTrace_ByteRange_TimestampedLog_ReadsAsOneWhateverTheLimit(t *testing.T) {
	cases := []struct {
		name  string
		log   string
		least int
	}{
		{"a line in two pieces", lineHeader + "one\n" + pieceHeader + " and two\n" + lineHeader + "three\n", 33},
		{"a color code in two pieces", lineHeader + "ab\x1b[31\n" + pieceHeader + ";1mrest\x1b[0;m\n" + lineHeader + "next\n", 40},
		{"a color code in three pieces", lineHeader + "ab\x1b\n" + pieceHeader + "[31\n" + pieceHeader + "mrest\n", 71},
		{"a section marker in two pieces", lineHeader + "section_start:17:st\n" + pieceHeader + "ep\r\x1b[0K\n" + pieceHeader + "text\n", 55},
		{"a character in two pieces", lineHeader + "caf\xc3\n" + pieceHeader + "\xa9\n" + lineHeader + "next\n", 35},
		{"an escape byte that ends its line", lineHeader + "ab\x1b[31\n" + lineHeader + "next \x1b\n" + lineHeader + "last\n", 37},
		{"no timestamps", "ab\x1b[31\nnext \x1b\n\n2026-10-13 is a date\n2026\n", 12},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var query string
			client := serveTraceRange(t, tc.log, &query)
			want := toolutil.StripLogMarkup(tc.log)
			for limit := range len(tc.log) + 2 {
				t.Run(strconv.Itoa(limit), func(t *testing.T) {
					got, err := readRanges(t, client, len(tc.log), int64(limit))
					if err != nil && (limit == 0 || limit >= tc.least) {
						t.Fatalf("the read was refused after %q: %v", got, err)
					}
					if err == nil && limit == tc.least-1 {
						t.Errorf("the read was not refused, want %d to be the least limit that reads the log", tc.least)
					}
					if (err == nil && got != want) || !strings.HasPrefix(want, got) {
						t.Errorf("the ranges join to %q, want %q", got, want)
					}
				})
			}
		})
	}
}

// liveLog answers the trace route of job 100 as [traceRangeRoute] does and its
// job as the test sets it, counting the reads of the job. Every log is answered
// as read at readAt.
type liveLog struct {
	log       string
	readAt    string
	jobStatus int
	jobBody   string
	jobReads  int
}

// ServeHTTP answers one request for the log or for the job.
func (l *liveLog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == pathJobGet {
		l.jobReads++
		testutil.RespondJSON(w, l.jobStatus, l.jobBody)
		return
	}
	w.Header().Set("Date", l.readAt)
	var query string
	traceRangeRoute(l.log, &query).ServeHTTP(w, r)
}

// client is a client of an instance of 19.0 that serves the log.
func (l *liveLog) client(t *testing.T) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, &testutil.VersionedGitLab{VersionStatus: http.StatusOK, VersionBody: `{"version":"19.0.0-ee"}`, Next: l})
}

// The answers for a job at the moment its log was read, and that moment.
const (
	logReadAt    = "Tue, 13 Oct 2026 19:00:00 GMT"
	runningJob   = `{"id":100,"status":"running","finished_at":null}`
	jobDoneEarly = `{"id":100,"status":"failed","finished_at":"2026-10-13T18:59:59.900Z"}`
	jobDoneSince = `{"id":100,"status":"success","finished_at":"2026-10-13T19:00:00.100Z"}`
)

// TestTrace_ByteRange_EndOfALogStillWritten_LeavesWhatTheRunnerMayContinue
// verifies when a range that reaches the end of the log leaves its last line
// break for the next read. The runner continues only a line of a log it
// timestamps, and only while the job runs, so the job is read for such a log
// alone, and only when the break is what the range ends at: any other range is
// answered from the log. The job is read as well for a log that breaks off
// inside a color code or a timestamp, which only a running job will finish. A
// job that finished after the log was read may have written more, and one that
// cannot be read is taken as running.
func TestTrace_ByteRange_EndOfALogStillWritten_LeavesWhatTheRunnerMayContinue(t *testing.T) {
	const log = lineHeader + "abc\n"
	size := int64(len(log))
	big := lineHeader + strings.Repeat("0123456789abcde\n"+lineHeader, 10000) + "end\n"
	cases := []struct {
		name      string
		log       string
		input     TraceInput
		jobStatus int
		jobBody   string
		readAt    string
		wantTrace string
		wantNext  int64
		wantReads int
	}{
		{"a running job", log, TraceInput{ByteOffset: new(int64(0))}, 200, runningJob, logReadAt, "abc", size - 1, 1},
		{"a running job and a limit the log does not reach", log, TraceInput{ByteLimit: 1000}, 200, runningJob, logReadAt, "abc", size - 1, 1},
		{"a job that finished before the read", log, TraceInput{ByteOffset: new(int64(0))}, 200, jobDoneEarly, logReadAt, "abc\n", size, 1},
		{"a job that finished after the read", log, TraceInput{ByteOffset: new(int64(0))}, 200, jobDoneSince, logReadAt, "abc", size - 1, 1},
		{"a job that cannot be read", log, TraceInput{ByteOffset: new(int64(0))}, 403, `{"message":"403 Forbidden"}`, logReadAt, "abc", size - 1, 1},
		{"an answer that does not say when", log, TraceInput{ByteOffset: new(int64(0))}, 200, jobDoneEarly, "soon", "abc", size - 1, 1},
		{"a range that begins inside the last line", log, TraceInput{ByteOffset: new(size - 3)}, 200, runningJob, logReadAt, "bc", size - 1, 1},
		{"the break left out, read again while the job runs", log, TraceInput{ByteOffset: new(size - 1)}, 200, runningJob, logReadAt, "", size - 1, 1},
		{"the break left out, read again once the job is over", log, TraceInput{ByteOffset: new(size - 1)}, 200, jobDoneEarly, logReadAt, "\n", size, 1},
		{"nothing past the end", log, TraceInput{ByteOffset: new(size)}, 200, runningJob, logReadAt, "", size, 0},
		{"a range the limit cuts", log, TraceInput{ByteLimit: size}, 200, runningJob, logReadAt, "abc", size - 1, 0},
		{"a line with no break yet", lineHeader + "abc", TraceInput{ByteOffset: new(int64(0))}, 200, runningJob, logReadAt, "abc", size - 1, 0},
		{"the first letters of a section marker", lineHeader + "sect", TraceInput{ByteOffset: new(int64(0))}, 200, runningJob, logReadAt, "", 32, 1},
		{"a color code still being written", "one\nab\x1b[3", TraceInput{ByteOffset: new(int64(0))}, 200, runningJob, logReadAt, "one\nab", 6, 1},
		{"the start of a code and nothing else", "ab\x1b[3", TraceInput{ByteOffset: new(int64(2))}, 200, runningJob, logReadAt, "", 2, 1},
		{"a color code after a whole line", "one\n\x1b[3", TraceInput{ByteOffset: new(int64(0))}, 200, runningJob, logReadAt, "one\n", 4, 1},
		{"a timestamp that may take the line break before it", "ab\n2026-10-13T18:57:48.608003Z 0", TraceInput{ByteLimit: 100}, 200, runningJob, logReadAt, "ab", 2, 1},
		{"a flushed piece of a color code", lineHeader + "ab\x1b[31\n", TraceInput{ByteLimit: 100}, 200, runningJob, logReadAt, "ab", 34, 1},
		{"a log with no timestamps", "one\ntwo\n", TraceInput{ByteOffset: new(int64(2))}, 200, runningJob, logReadAt, "e\ntwo\n", 8, 0},
		{"one line with no timestamp", "one\n", TraceInput{ByteOffset: new(int64(0))}, 200, runningJob, logReadAt, "one\n", 4, 0},
		{"text of exactly 100 KB", lineHeader + strings.Repeat("x", maxTraceBytes-1) + "\n", TraceInput{ByteOffset: new(int64(0))}, 200, runningJob, logReadAt, strings.Repeat("x", maxTraceBytes-1), int64(len(lineHeader) + maxTraceBytes - 1), 1},
		{"text over 100 KB, which ends before the log does", big, TraceInput{ByteOffset: new(int64(0))}, 200, runningJob, logReadAt, strings.Repeat("0123456789abcde\n", maxTraceBytes/16), maxTraceBytes / 16 * 48, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			live := &liveLog{log: tc.log, readAt: tc.readAt, jobStatus: tc.jobStatus, jobBody: tc.jobBody}
			tc.input.ProjectID, tc.input.JobID = "42", 100
			out, err := Trace(t.Context(), live.client(t), tc.input)
			if err != nil {
				t.Fatalf("Trace() error: %v", err)
			}
			if out.Trace != tc.wantTrace || *out.NextByteOffset != tc.wantNext {
				t.Errorf("Trace() = %.60q up to byte %d, want %.60q up to byte %d", out.Trace, *out.NextByteOffset, tc.wantTrace, tc.wantNext)
			}
			if live.jobReads != tc.wantReads {
				t.Errorf("the job was read %d time(s), want %d", live.jobReads, tc.wantReads)
			}
		})
	}
}

// TestTrace_ByteRange_FollowedWhileTheJobRuns_JoinsToTheLog verifies that a
// caller following a running job with next_byte_offset joins the text the
// finished log strips to, its last line break included. The log grows between
// reads the way the runner flushes it: a progress display step by step, and a
// color code across a flush.
func TestTrace_ByteRange_FollowedWhileTheJobRuns_JoinsToTheLog(t *testing.T) {
	flushes := []string{
		lineHeader + "10%\r\n",
		"",
		pieceHeader + "20%\r\n",
		pieceHeader + "done \x1b[31\n",
		pieceHeader + ";1mred\x1b[0;m\n",
		lineHeader + "Job succeeded\n",
	}
	live := &liveLog{readAt: logReadAt, jobStatus: http.StatusOK, jobBody: runningJob}
	client := live.client(t)
	var read strings.Builder
	next := int64(0)
	follow := func() {
		t.Helper()
		out, err := Trace(t.Context(), client, TraceInput{ProjectID: "42", JobID: 100, ByteOffset: &next})
		if err != nil {
			t.Fatalf("Trace() from byte %d error: %v", next, err)
		}
		read.WriteString(out.Trace)
		next = *out.NextByteOffset
	}
	// sequential: each read goes on from where the one before it ended.
	for _, flush := range flushes {
		live.log += flush
		follow()
	}
	live.jobBody = jobDoneEarly
	follow()
	if want := toolutil.StripLogMarkup(live.log); read.String() != want || next != int64(len(live.log)) {
		t.Errorf("the reads join to %q up to byte %d, want %q up to byte %d", read.String(), next, want, len(live.log))
	}
}

// TestTrace_TextCutInsideAPiecedLine_ReadsAsOne verifies that a range with no
// limit, whose text is cut at [maxTraceBytes], reads on without losing or
// breaking text when the cut falls in a line the runner wrote in pieces, with
// a color code across every break.
func TestTrace_TextCutInsideAPiecedLine_ReadsAsOne(t *testing.T) {
	log := lineHeader + strings.Repeat(strings.Repeat("é", 500)+"\x1b[31\n"+pieceHeader+";1m", 250) + "end\n" + lineHeader + "next\n"
	var query string
	got, err := readRanges(t, serveTraceRange(t, log, &query), len(log), 0)
	if err != nil {
		t.Fatalf("Trace() error: %v", err)
	}
	if want := toolutil.StripLogMarkup(log); got != want || len(want) < 2*maxTraceBytes {
		t.Errorf("the parts join to %d bytes, want the log's %d, more than two answers hold", len(got), len(want))
	}
}

// TestTrace_ByteLimitShorterThanOnePiece_IsRefused verifies that a limit that
// cannot hold the character or the piece of markup the range begins with is
// refused with what to send instead. Answering it means either broken text,
// with the rest of the piece shown by the next read, or the same offset again,
// which reads as the end of the log.
func TestTrace_ByteLimitShorterThanOnePiece_IsRefused(t *testing.T) {
	cases := []struct {
		name  string
		log   string
		input TraceInput
	}{
		{"a character", "€\n", TraceInput{ByteLimit: 2}},
		{"a color code", "ab\x1b[31mred\n", TraceInput{ByteOffset: new(int64(2)), ByteLimit: 4}},
		{"a section marker", "section_start:17:step\rtext\n", TraceInput{ByteLimit: 16}},
		{"a timestamp", "2026-10-13T18:57:48.608003Z 00O text\n", TraceInput{ByteLimit: 31}},
		{"a line break and the timestamp after it", lineHeader + "text\n" + pieceHeader + " more\n", TraceInput{ByteOffset: new(int64(36)), ByteLimit: 32}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var query string
			tc.input.ProjectID, tc.input.JobID = "42", 100
			out, err := Trace(t.Context(), serveTraceRange(t, tc.log, &query), tc.input)
			if err == nil {
				t.Fatalf("Trace() = %q up to byte %d, want a refusal", out.Trace, *out.NextByteOffset)
			}
			assertContains(t, err, "is too short to hold")
			assertContains(t, err, "send a larger byte_limit")
		})
	}
}

// TestTrace_ByteOffset_IsSentOnlyToAnInstanceKnownToReadIt holds a read from
// past the start of the log to an instance that reads byte_offset. An older
// one answers the whole log, which looks like the part asked for, so the log
// is not asked for unless the instance is known to run 19.0.
func TestTrace_ByteOffset_IsSentOnlyToAnInstanceKnownToReadIt(t *testing.T) {
	for _, tt := range testutil.ReleaseCases(19, 0) {
		t.Run(tt.Name, func(t *testing.T) {
			var query string
			gitlab := &testutil.VersionedGitLab{VersionStatus: tt.Status, VersionBody: tt.Body, Next: traceRangeRoute("a whole\nlog\n", &query)}
			_, err := Trace(t.Context(), testutil.NewTestClient(t, gitlab), TraceInput{ProjectID: "42", JobID: 100, ByteOffset: new(int64(2))})
			tt.AssertHeld(t, gitlab, err, "the log was not read", "byte_offset from 19.0", "tail_lines or around_failures")
		})
	}
}

// TestTrace_RangeEveryReleaseAnswers_ReadsNoVersion verifies that only a
// byte_offset past the start of the log costs a read of the version: a token
// that may not read it can still read a log from its start.
func TestTrace_RangeEveryReleaseAnswers_ReadsNoVersion(t *testing.T) {
	cases := []struct {
		name  string
		input TraceInput
	}{
		{"byte 0", TraceInput{ByteOffset: new(int64(0))}},
		{"a limit alone", TraceInput{ByteLimit: 100}},
		{"byte 0 with a limit", TraceInput{ByteOffset: new(int64(0)), ByteLimit: 100}},
		{"no range", TraceInput{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var query string
			gitlab := &testutil.VersionedGitLab{VersionStatus: http.StatusForbidden, VersionBody: `{"message":"403 Forbidden"}`, Next: traceRangeRoute("a log\n", &query)}
			tc.input.ProjectID, tc.input.JobID = "42", 100
			out, err := Trace(t.Context(), testutil.NewTestClient(t, gitlab), tc.input)
			if err != nil || out.Trace != "a log\n" {
				t.Errorf("Trace() = %q, %v, want the log", out.Trace, err)
			}
			if gitlab.Asked() != 0 || gitlab.Sent() != 1 {
				t.Errorf("%d version read(s) and %d other request(s), want none and one", gitlab.Asked(), gitlab.Sent())
			}
		})
	}
}

// TestTrace_ByteRange_RefusedBeforeAnyRequest verifies the ranges the handler
// refuses, each with the words that say what to send instead.
func TestTrace_ByteRange_RefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		http.NotFound(w, r)
	}))
	cases := []struct {
		name  string
		input TraceInput
		want  string
	}{
		{"negative offset", TraceInput{ByteOffset: new(int64(-1))}, "byte_offset must be 0 or more"},
		{"negative limit", TraceInput{ByteLimit: -1}, "byte_limit must be between 1 and 512000"},
		{"limit over GitLab's", TraceInput{ByteLimit: maxTraceRangeBytes + 1}, "byte_limit must be between 1 and 512000"},
		{"with tail_lines", TraceInput{ByteLimit: 10, TailLines: 5}, "cannot be combined with tail_lines"},
		{"with around_failures", TraceInput{ByteOffset: new(int64(0)), AroundFailures: true}, "around_failures"},
		{"with failure_pattern", TraceInput{ByteOffset: new(int64(0)), FailurePattern: "x"}, "failure_pattern"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.input.ProjectID, tc.input.JobID = "42", 100
			_, err := Trace(t.Context(), client, tc.input)
			assertContains(t, err, tc.want)
		})
	}
}

// TestTrace_ByteLimitOnAnOlderInstance_IsRefused verifies that an answer
// longer than the limit, which is what an instance older than 19.0 gives, is
// an error naming the release rather than a part of the log at a wrong place.
func TestTrace_ByteLimitOnAnOlderInstance_IsRefused(t *testing.T) {
	_, err := Trace(t.Context(), serveTrace(t, "a whole log\n"), TraceInput{ProjectID: "42", JobID: 100, ByteLimit: 4})
	assertContains(t, err, "predates GitLab 19.0")
	assertContains(t, err, "tail_lines")
}

// TestFormatTraceMarkdown_ByteRange_SaysWhereToReadOn verifies the note and
// the first next step of a byte range name the offset that follows it.
func TestFormatTraceMarkdown_ByteRange_SaysWhereToReadOn(t *testing.T) {
	md := FormatTraceMarkdown(TraceOutput{JobID: 100, Trace: "second line\n", Truncated: true, OmittedBytes: 11, NextByteOffset: new(int64(23))})
	for _, want := range []string{
		"Bytes 11 to 23 of the log. Send byte_offset 23 to read on",
		"- Use action 'job.trace' to read on with byte_offset 23\n",
		"second line\n",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown lacks %q:\n%s", want, md)
			}
		})
	}
	if strings.Contains(md, "end of the log, at most its last") {
		t.Errorf("markdown says the end of the log is shown:\n%s", md)
	}
}

// TestFormatTraceMarkdown_EmptyRange_IsTheEndOnlyWhenNothingWasRead verifies
// that an empty text is called the end of the log only when the range moved
// no further. A range that holds the runner's markup alone answers no text
// either, in the middle of a log whose next line is still to be read.
func TestFormatTraceMarkdown_EmptyRange_IsTheEndOnlyWhenNothingWasRead(t *testing.T) {
	const log = "section_start:1700000000:prepare_executor\r\x1b[0Kreal line\n"
	const end = "the end of the log so far"
	cases := []struct {
		name   string
		offset int64
		limit  int64
		want   string
		isEnd  bool
	}{
		{"markup alone", 0, 46, "Bytes 0 to 46 of the log. Send byte_offset 46 to read on.", false},
		{"nothing left", int64(len(log)), 46, "The log holds nothing past byte 56 yet, so this is " + end + ". Send byte_offset 56 again to follow a job that is still running.", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var query string
			out, err := Trace(t.Context(), serveTraceRange(t, log, &query), TraceInput{ProjectID: "42", JobID: 100, ByteOffset: &tc.offset, ByteLimit: tc.limit})
			if err != nil {
				t.Fatalf("Trace() error: %v", err)
			}
			if out.Trace != "" {
				t.Fatalf("Trace = %q, want a range with no text", out.Trace)
			}
			md := FormatTraceMarkdown(out)
			if !strings.Contains(md, tc.want) || strings.Contains(md, end) != tc.isEnd {
				t.Errorf("markdown does not say %q, or misplaces the end:\n%s", tc.want, md)
			}
		})
	}
}
