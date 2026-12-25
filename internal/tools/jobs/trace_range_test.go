// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package jobs

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// serveTraceRange answers the trace route as GitLab 19.0 and later do: the
// bytes of log from byte_offset, clamped to its length, at most byte_limit of
// them. query is told the raw query of each request.
func serveTraceRange(t *testing.T, log string, query *string) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	}))
}

// TestTrace_ByteRange_ReadsForward verifies what a byte range sends and what
// each part of a log it answers says about where the next one begins.
func TestTrace_ByteRange_ReadsForward(t *testing.T) {
	const log = "first line\nsecond line\nthird line\n"
	long := strings.Repeat("0123456789abcde\n", 10000) // 160000 bytes of whole lines
	unbroken := strings.Repeat("é", 60000)             // 120000 bytes and no line end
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
		{"a range with both", log, TraceInput{ByteOffset: new(int64(11)), ByteLimit: 12}, "byte_limit=12&byte_offset=11", "second line\n", 23, true},
		{"a limit shorter than a line keeps what it holds", log, TraceInput{ByteLimit: 5}, "byte_limit=5", "first", 5, true},
		{"a limit the log does not reach", log, TraceInput{ByteLimit: 100}, "byte_limit=100", log, 34, false},
		{"past the end answers nothing", log, TraceInput{ByteOffset: new(int64(90))}, "byte_offset=90", "", 90, true},
		{"markup is counted and not returned", "\x1b[31mred\x1b[0m\nplain\n", TraceInput{ByteLimit: 14}, "byte_limit=14", "red\n", 13, true},
		{"text over 100 KB is cut at a line", long, TraceInput{ByteOffset: new(int64(16))}, "byte_offset=16", long[:maxTraceBytes], 16 + maxTraceBytes, true},
		{"text over 100 KB with no line end is cut at a character", "x" + unbroken, TraceInput{ByteOffset: new(int64(0))}, "byte_offset=0", "x" + unbroken[:maxTraceBytes-2], maxTraceBytes - 1, true},
		{"a character cut by the limit is left for the next read", "aé", TraceInput{ByteLimit: 2}, "byte_limit=2", "a", 1, true},
		{"a character cut by the offset is passed over", "éa", TraceInput{ByteOffset: new(int64(1))}, "byte_offset=1", "a", 3, true},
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
// next_byte_offset from 0 answers every byte of the log once and stops at its
// end, whatever the limit cuts.
func TestTrace_ByteRange_ReadingOnCoversTheLog(t *testing.T) {
	log := strings.Repeat("línea de prueba\n", 40) + "no line end €"
	for _, limit := range []int64{1, 2, 7, 64, maxTraceRangeBytes} {
		t.Run(strconv.FormatInt(limit, 10), func(t *testing.T) {
			var query string
			client := serveTraceRange(t, log, &query)
			var read []byte
			next := int64(0)
			// sequential: each read begins where the last one ended
			for next < int64(len(log)) {
				out, err := Trace(t.Context(), client, TraceInput{ProjectID: "42", JobID: 100, ByteOffset: &next, ByteLimit: limit})
				if err != nil {
					t.Fatalf("Trace(%d) error: %v", next, err)
				}
				if *out.NextByteOffset <= next {
					t.Fatalf("next_byte_offset = %d after a read from %d, want it past that", *out.NextByteOffset, next)
				}
				read = append(read, out.Trace...)
				next = *out.NextByteOffset
			}
			if limit >= utf8.UTFMax && string(read) != log {
				t.Errorf("the parts join to %d bytes, want the log's %d", len(read), len(log))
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
