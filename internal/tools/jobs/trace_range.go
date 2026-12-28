// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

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
// than [maxTraceBytes] at the last line that fits. A range that holds no whole
// line stops before what it cannot tell the end of, a character, a piece of
// markup or a line break the runner may continue the line after
// ([toolutil.LogPartEnd]), which the next read then begins with.
//
// When that leaves nothing of a range cut by byte_limit, the call is refused,
// since the same call would answer nothing again. Of a range that reached the
// end of the log it is the end so far: the job is still writing what comes
// next, and NextByteOffset stays where it was.
//
// A range that reached the end of the log is answered with the log's last line
// break only when the runner cannot continue the line after it, and with a
// character or a piece of markup the log breaks off inside only when nobody
// will finish it: the read of a log that is over ends at its last byte.
// mayGrow answers whether the job may still write, and is asked only when the
// answer changes what the range returns ([endsUndecided]), since it costs a
// request.
//
// Bytes the range begins with that begin no character are kept. They are the
// rest of a character only when the caller chose an offset inside one; in a
// log that is not UTF-8 they are its text, and a line can begin with one.
func traceRange(r *bytes.Reader, input TraceInput, mayGrow func() bool) (TraceOutput, error) {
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
	rest := toolutil.LogOver
	if cutByLimit {
		rest = toolutil.LogGoesOn
	}
	whole := raw
	raw = raw[:toolutil.LogPartEnd(string(raw), rest)]
	if cutByLimit && len(raw) == 0 {
		return TraceOutput{}, fmt.Errorf("%s: a byte_limit of %d is too short to hold the character, the line break and what follows it, or the runner's color code, section marker or timestamp, at byte %d of the log: send a larger byte_limit", toolJobTrace, limit, offset)
	}
	part := toolutil.ScanLogMarkup(string(raw))
	if !cutByLimit && len(part.Text) <= maxTraceBytes {
		unfinished, undecided := len(raw) < size, endsUndecided(raw, part, offset)
		switch grows := (unfinished || undecided) && mayGrow(); {
		case grows && undecided:
			raw = raw[:toolutil.LogPartEnd(string(raw), toolutil.LogGrowing)]
			part = toolutil.ScanLogMarkup(string(raw))
		case !grows && unfinished:
			raw = whole
			part = toolutil.ScanLogMarkup(string(raw))
		}
	}
	text, read := part.Text, len(raw)
	if len(text) > maxTraceBytes {
		cut := strings.LastIndexByte(text[:maxTraceBytes], '\n') + 1
		if cut == 0 {
			cut = len(withoutCutRune([]byte(text[:maxTraceBytes])))
		}
		text, read = text[:cut], part.RawOffset(cut)
	}
	return TraceOutput{
		JobID:          input.JobID,
		Trace:          text,
		Truncated:      offset > 0 || read < size || cutByLimit,
		OmittedBytes:   int(offset),
		NextByteOffset: new(offset + int64(read)),
	}, nil
}

// endsUndecided reports whether the end of raw, a range from offset that
// reached the end of the log and that part is the text of, reads otherwise
// when the job goes on writing: at a line break the runner may continue the
// line after, or in the first letters of its markup. Only a log the runner
// timestamps has lines written in pieces, and its headers show it. A range
// that begins inside its only line may have left the header of that line
// before it, so it is undecided too.
func endsUndecided(raw []byte, part toolutil.LogText, offset int64) bool {
	if toolutil.LogPartEnd(string(raw), toolutil.LogGrowing) == len(raw) {
		return false
	}
	return part.Timestamped() || (offset > 0 && !bytes.Contains(raw[:len(raw)-1], []byte("\n")))
}

// jobMayStillWrite reads the job of a log that was read at readAt, the Date
// header of GitLab's answer, and reports whether the job can have written more
// since. GitLab takes a part of a log from the runner only while the job runs
// or is being canceled, and gives the job its finished_at when it leaves those
// states, so the log is over when the job had finished before it was read. A
// job that finished in between may have written its last lines after the read,
// so it still counts as writing.
//
// A job that cannot be read, or an answer with no Date, leaves the question
// open, which is answered as yes: the line break left out is where
// next_byte_offset points, so nothing is lost, while one answered too early
// stays in the middle of a line. The read asks for no permission the log did
// not ask for: GitLab guards both routes with read_job.
func jobMayStillWrite(ctx context.Context, client *gitlabclient.Client, input TraceInput, readAt string) bool {
	//gitlab:request optional: the job is read only when a byte range reached the end of a log at a line break the runner may continue the line after, or inside a character or a piece of markup
	job, _, err := client.GL().Jobs.GetJob(string(input.ProjectID), input.JobID, gl.WithContext(ctx))
	if err != nil || job.FinishedAt == nil {
		return true
	}
	read, err := http.ParseTime(readAt)
	return err != nil || !job.FinishedAt.Before(read)
}
