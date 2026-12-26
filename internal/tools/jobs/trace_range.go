// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package jobs

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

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

// traceRange answers a read of the bytes of the log r holds, the range input
// asked GitLab for, stripped of the runner's markup. The text runs forward
// from the start of the range, so NextByteOffset is where the next call reads
// on: a range cut by byte_limit ends at its last whole line, and text longer
// than [maxTraceBytes] at the last line that fits. A range that holds no line
// end is cut at a character instead, and never to nothing, so a caller that
// reads on always moves forward.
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
	if whole := withoutCutRune(raw); len(whole) > 0 {
		raw = whole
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
