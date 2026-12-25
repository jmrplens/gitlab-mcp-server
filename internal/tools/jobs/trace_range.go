// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// maxTraceRangeBytes is the largest byte_limit GitLab takes, 500 KB
// (Gitlab::Ci::Trace::Stream::LIMIT_SIZE at v19.7.0-ee).
const maxTraceRangeBytes = 500 << 10

// readsRange reports whether the caller asked for a byte range of the log.
func (i TraceInput) readsRange() bool {
	return i.ByteOffset != nil || i.ByteLimit != 0
}

// checkRange refuses a range GitLab would refuse, and one beside a parameter
// that reads the end of the log, which a range does not hold.
func (i TraceInput) checkRange() error {
	switch {
	case !i.readsRange():
		return nil
	case i.ByteOffset != nil && *i.ByteOffset < 0:
		return fmt.Errorf("%s: byte_offset must be 0 or more", toolJobTrace)
	case i.ByteLimit < 0 || i.ByteLimit > maxTraceRangeBytes:
		return fmt.Errorf("%s: byte_limit must be between 1 and %d, or left out to read on to the end of the log", toolJobTrace, maxTraceRangeBytes)
	case i.TailLines != 0 || i.AroundFailures || i.FailurePattern != "":
		return fmt.Errorf("%s: byte_offset and byte_limit read the log forward from a byte, so they cannot be combined with tail_lines, around_failures or failure_pattern, which read its end: send one or the other", toolJobTrace)
	}
	return nil
}

// The release that reads byte_offset and byte_limit, 19.0
// (lib/api/ci/jobs.rb).
const (
	readsRangeSinceMajor = 19
	readsRangeSinceMinor = 0
)

// checkOffsetIsRead refuses a byte_offset past the start of the log on an
// instance not known to read it, before the log is asked for: an older one
// answers the whole log from its start, which nothing in the answer shows, so
// next_byte_offset would grow over the same text. A read from byte 0 is the
// same on every release and an answer longer than byte_limit shows an older
// one ([traceRange]), so neither reads the version.
func checkOffsetIsRead(ctx context.Context, client *gitlabclient.Client, input TraceInput) error {
	if input.ByteOffset == nil || *input.ByteOffset == 0 {
		return nil
	}
	reads, instance := client.RunsRelease(ctx, readsRangeSinceMajor, readsRangeSinceMinor)
	if reads {
		return nil
	}
	return fmt.Errorf("%s: the log was not read: GitLab reads byte_offset from %d.%d, an older one answers the whole log from its start, and %s. Leave byte_offset and byte_limit out and use tail_lines or around_failures",
		toolJobTrace, readsRangeSinceMajor, readsRangeSinceMinor, instance)
}

// traceRange answers a read of the bytes of the log r holds, the range input
// asked GitLab for, stripped of the runner's markup. The text runs forward
// from the start of the range, so NextByteOffset is where the next call reads
// on: a range cut by byte_limit ends at its last whole line, and text longer
// than [maxTraceBytes] at the last line that fits. A range that holds no line
// end stops before a character or a piece of markup it does not finish
// ([withoutCutEnd]), which the next read then begins with.
//
// When that leaves nothing of a range cut by byte_limit, the call is refused,
// since the same call would answer nothing again. Of a range that reached the
// end of the log it is the end so far: the job is still writing what comes
// next, and NextByteOffset stays where it was.
func traceRange(r *bytes.Reader, input TraceInput) (TraceOutput, error) {
	raw := make([]byte, r.Size())
	_, _ = r.Read(raw) // a bytes.Reader holding len(raw) bytes fills raw whole
	limit := int(input.ByteLimit)
	if limit > 0 && len(raw) > limit {
		return TraceOutput{}, errors.New(toolJobTrace + ": the instance answered with more than byte_limit, so it predates GitLab 19.0 and does not read byte_offset or byte_limit: leave both out and use tail_lines or around_failures")
	}
	var offset int64
	if input.ByteOffset != nil {
		offset = *input.ByteOffset
	}
	size := len(raw)
	cutByLimit := limit > 0 && size == limit
	if cutByLimit {
		if i := bytes.LastIndexByte(raw, '\n') + 1; i > 0 {
			raw = raw[:i]
		}
	}
	raw = withoutCutEnd(raw, cutByLimit)
	if cutByLimit && len(raw) == 0 {
		return TraceOutput{}, fmt.Errorf("%s: a byte_limit of %d is too short to hold the character, or the runner's color code, section marker or timestamp, at byte %d of the log: send a larger byte_limit", toolJobTrace, limit, offset)
	}
	lead := 0
	for lead < len(raw)-1 && !utf8.RuneStart(raw[lead]) {
		lead++
	}
	part := toolutil.ScanLogMarkup(string(raw[lead:]))
	text, read := part.Text, len(raw)
	if len(text) > maxTraceBytes {
		cut := strings.LastIndexByte(text[:maxTraceBytes], '\n') + 1
		if cut == 0 {
			cut = len(withoutCutRune([]byte(text[:maxTraceBytes])))
		}
		text, read = text[:cut], lead+part.RawOffset(cut)
	}
	return TraceOutput{
		JobID:          input.JobID,
		Trace:          text,
		Truncated:      offset > 0 || read < size || cutByLimit,
		OmittedBytes:   int(offset),
		NextByteOffset: new(offset + int64(read)),
	}, nil
}

// withoutCutEnd drops from the end of raw, the bytes of a range of the log,
// what the range does not finish: a character cut in two, then a piece of the
// runner's markup ([toolutil.UnfinishedLogMarkup]). goesOn says that the log
// holds more bytes after raw. Bytes that begin no character are kept, so a log
// that is not valid UTF-8 is still read on.
func withoutCutEnd(raw []byte, goesOn bool) []byte {
	for n := 1; n < utf8.UTFMax && n <= len(raw); n++ {
		if last := raw[len(raw)-n:]; utf8.RuneStart(last[0]) {
			if !utf8.FullRune(last) {
				raw = raw[:len(raw)-n]
			}
			break
		}
	}
	return raw[:len(raw)-toolutil.UnfinishedLogMarkup(string(raw), goesOn)]
}
