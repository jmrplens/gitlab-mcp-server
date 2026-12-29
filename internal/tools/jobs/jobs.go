// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package jobs

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// hintVerifyJobID is the 404 hint shared by job tools.
const hintVerifyJobID = "verify job_id with job.list"

// hintReadJobsRole says who may list the jobs of a project. GitLab refuses the
// others with a 403, and answers a project they cannot see with a 404.
const hintReadJobsRole = "listing jobs requires the Reporter role or higher, unless the project's pipelines are public"

// hintProtectedRef ends the role of a refused job write: GitLab takes every
// one of them away on a protected ref from whoever may not run a pipeline
// there and has no access to the job's protected environment
// (app/policies/ci/build_policy.rb).
const hintProtectedRef = "on a protected branch or tag this also takes the right to run pipelines there, or access to the job's protected environment"

// maxTraceBytes limits the trace log returned by [Trace] so a single
// response cannot exceed roughly 100 KB: a longer log keeps its end.
const maxTraceBytes = 100 << 10

// traceWindowBytes is how much of the end of a log [Trace] reads and strips
// of the runner's markup, 1000 KB, ten times the [maxTraceBytes] it returns:
// markup, the 32-byte timestamp header of a timestamped line included, is a
// fraction of a colored line, so the last 1000 KB of a log whose lines carry
// more than a few bytes of text, timestamped or not, hold more than 100 KB of
// text. A log of shorter lines, such as empty lines or a progress display
// written a character at a time, is answered with the text the window holds
// ([traceTail]).
const traceWindowBytes = 1000 << 10

// maxTraceTailLines bounds the tail_lines a caller may ask [Trace] for. A
// line count is the caller's to choose, and nothing else bounds the walk
// back through the log that counting them is.
const maxTraceTailLines = 10000

// Operation and formatter constants shared by the jobs package.
const (
	toolJobTrace = "jobTrace"
)

// scopeStates maps the input scope status strings onto the Scope client-go's
// job list options carry ([]BuildStateValue under the url tag scope[]), and
// is nil when no statuses were requested, so no scope is sent.
func scopeStates(scope []string) *[]gl.BuildStateValue {
	if len(scope) == 0 {
		return nil
	}
	scopes := make([]gl.BuildStateValue, len(scope))
	for i, s := range scope {
		scopes[i] = gl.BuildStateValue(s)
	}
	return &scopes
}

// rawListJobs issues a raw REST GET against a jobs list path, decoding the full
// documented response (including the SDK-missing archived/source/runner_manager
// and runner extras) into a slice of [jobAPI]. The supplied opts, a
// [gl.ListJobsOptions] or a [listProjectJobsQuery], encode scope,
// include_retried, ref and pagination via their url struct tags, and the returned
// gl.Response preserves the pagination headers for [toolutil.PaginationFromResponse].
// The request options are the caller's, in the order they run: its
// gl.WithContext, then, on a list GitLab pages by keyset, its
// [toolutil.KeysetContinuation].
func rawListJobs(client *gitlabclient.Client, path string, opts any, options ...gl.RequestOptionFunc) ([]*jobAPI, *gl.Response, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, opts, options)
	if err != nil {
		return nil, nil, err
	}
	var jobs []*jobAPI
	resp, err := client.GL().Do(req, &jobs)
	return jobs, resp, err
}

// rawGetJob issues a raw REST GET against a single-job path, decoding the full
// documented response into a [jobAPI].
func rawGetJob(ctx context.Context, client *gitlabclient.Client, path string) (*jobAPI, *gl.Response, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, nil, err
	}
	var job jobAPI
	resp, err := client.GL().Do(req, &job)
	return &job, resp, err
}

// rawJobsOutput maps a slice of raw-fetch jobs and the response pagination into
// a [ListOutput].
func rawJobsOutput(jobs []*jobAPI, resp *gl.Response) ListOutput {
	out := make([]Output, len(jobs))
	for i, j := range jobs {
		out[i] = toOutputAPI(j)
	}
	return ListOutput{Jobs: out, Pagination: toolutil.PaginationFromResponse(resp)}
}

// ListInput defines parameters for listing jobs in a pipeline.
//
// It offers no order_by or sort. GET /projects/:id/pipelines/:pipeline_id/jobs
// declares neither, and Ci::JobsFinder orders the pipeline's jobs by id,
// newest first, whatever the request carries (app/finders/ci/jobs_finder.rb:20
// at v19.5.0-ee), so either was sent and did nothing (issue 1165).
type ListInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"               jsonschema:"Project ID or URL-encoded path,required"`
	PipelineID     int64                `json:"pipeline_id"              jsonschema:"Pipeline ID to list jobs for,required"`
	Scope          []string             `json:"scope,omitempty"          jsonschema:"Job statuses to list. Every status when omitted"`
	IncludeRetried bool                 `json:"include_retried,omitempty" jsonschema:"Include retried jobs in the response"`
	toolutil.PaginationInput
}

// Output represents a single CI/CD job.
type Output struct {
	toolutil.HintableOutput
	ID                int64                `json:"id"`
	Name              string               `json:"name"`
	Stage             string               `json:"stage"`
	Status            string               `json:"status"`
	Ref               string               `json:"ref"`
	Tag               bool                 `json:"tag"`
	AllowFailure      bool                 `json:"allow_failure"`
	Duration          *float64             `json:"duration,omitempty"`
	QueuedDuration    *float64             `json:"queued_duration,omitempty"`
	FailureReason     string               `json:"failure_reason,omitempty"`
	WebURL            string               `json:"web_url"`
	CreatedAt         string               `json:"created_at"`
	StartedAt         string               `json:"started_at,omitempty"`
	FinishedAt        string               `json:"finished_at,omitempty"`
	ArtifactsExpireAt string               `json:"artifacts_expire_at,omitempty"`
	Coverage          *float64             `json:"coverage,omitempty"`
	TagList           []string             `json:"tag_list,omitempty"`
	ErasedAt          string               `json:"erased_at,omitempty"`
	Archived          bool                 `json:"archived,omitempty"`
	Commit            *CommitObject        `json:"commit,omitempty"`
	Pipeline          *PipelineObject      `json:"pipeline,omitempty"`
	Project           *ProjectObject       `json:"project,omitempty"`
	Runner            *RunnerObject        `json:"runner,omitempty"`
	RunnerManager     *RunnerManagerObject `json:"runner_manager,omitempty"`
	User              *UserObject          `json:"user,omitempty"`
	Artifacts         []ArtifactObject     `json:"artifacts,omitempty"`
	ArtifactsFile     *ArtifactsFileObject `json:"artifacts_file,omitempty"`
}

// ListOutput holds a paginated list of jobs.
type ListOutput struct {
	toolutil.HintableOutput
	Jobs       []Output                  `json:"jobs"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// List retrieves a paginated list of CI/CD jobs for a specific pipeline
// via the GitLab Jobs API (GET /projects/:id/pipelines/:pipeline_id/jobs).
// Optional filters narrow by job status (scope) and whether to include
// retried jobs.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, errors.New("jobList: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.PipelineID <= 0 {
		return ListOutput{}, toolutil.ErrRequiredInt64("jobList", "pipeline_id")
	}

	opts := &gl.ListJobsOptions{Scope: scopeStates(input.Scope)}
	if input.IncludeRetried {
		opts.IncludeRetried = new(true)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	// Raw REST fetch so the documented archived/source/runner_manager and runner
	// extras (absent from gl.Job) are surfaced 1:1 with the Jobs API.
	path := fmt.Sprintf("projects/%s/pipelines/%d/jobs", gl.PathEscape(string(input.ProjectID)), input.PipelineID)
	jobs, resp, err := rawListJobs(client, path, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return ListOutput{}, toolutil.WrapErrWithHint("jobList", err, hintReadJobsRole)
		}
		return ListOutput{}, toolutil.WrapErrWithStatusHint("jobList", err, http.StatusNotFound,
			"verify pipeline_id with pipeline.list; "+hintReadJobsRole)
	}

	return rawJobsOutput(jobs, resp), nil
}

// GetInput defines parameters for retrieving a single job.
type GetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	JobID     int64                `json:"job_id"     jsonschema:"Job ID to retrieve,required"`
}

// Get retrieves a single CI/CD job by its global ID via the GitLab
// Jobs API (GET /projects/:id/jobs/:job_id).
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("jobGet: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}

	if input.JobID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("jobGet", "job_id")
	}

	// Raw REST fetch so the documented archived/source/runner_manager and runner
	// extras (absent from gl.Job) are surfaced 1:1 with the Jobs API. A single
	// unmarshal is naturally tolerant of older instances that omit these fields.
	path := fmt.Sprintf("projects/%s/jobs/%d", gl.PathEscape(string(input.ProjectID)), input.JobID)
	j, _, err := rawGetJob(ctx, client, path)
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("jobGet", err, http.StatusNotFound,
			"verify job_id with job.list. job_id is the global database ID, not the per-pipeline index")
	}
	return toOutputAPI(j), nil
}

// TraceInput defines parameters for retrieving a job's trace log.
type TraceInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	JobID          int64                `json:"job_id"     jsonschema:"Job ID to get trace log for,required"`
	TailLines      int                  `json:"tail_lines,omitempty" jsonschema:"Return only the last N lines of the log, 1 to 10000. Either way at most the last 100 KB of the log is returned"`
	AroundFailures bool                 `json:"around_failures,omitempty" jsonschema:"Return the lines around each line that matches a failure pattern instead of the end of the log, in failure_search, with trace left empty: at most 10 windows of 20 lines either side of a match, the first five and the last five when there are more, searched over the last 1000 KB of the log and at most 100 KB of text in all. Cannot be combined with tail_lines"`
	FailurePattern string               `json:"failure_pattern,omitempty" jsonschema:"With around_failures, a Go regular expression (RE2 syntax, at most 256 characters) matched against each line of the log in place of the default patterns: --- FAIL, panic:, npm ERR!, npm error, Traceback, FAILED and ERROR: Job failed"`
	ByteOffset     *int64               `json:"byte_offset,omitempty" jsonschema:"Read the log forward from this byte instead of its end, 0 being the start of the log: at most 100 KB of text, with next_byte_offset saying where the next call reads on, which also follows the log of a running job. GitLab reads it from 19.0, and a value above 0 is refused for an instance not known to run it, which would answer from the start of the log. Cannot be combined with tail_lines or around_failures"`
	ByteLimit      int64                `json:"byte_limit,omitempty" jsonschema:"Ask GitLab for at most this many bytes of the log from byte_offset, 1 to 512000, counted before the runner's color codes and timestamps are removed. The text ends at the last whole line of them. GitLab reads it from 19.0. Cannot be combined with tail_lines or around_failures"`
}

// TraceOutput holds the trace (log) of a CI/CD job, the end of it when it
// is longer than one response carries. Truncated is set when anything was
// left out, and OmittedBytes counts the bytes of the log, as GitLab stores
// it with the runner's markup and timestamps, that come before the part
// returned, or before the part searched when FailureSearch is set: a read
// with around_failures answers the lines around the failures it found in
// FailureSearch and leaves Trace empty. A read of a byte range sets
// NextByteOffset, the byte the text returned ends at, which is where a next
// read goes on. While the job runs it stops before a line break that ends a
// timestamped log, since the runner may still continue that line, and before a
// character or a piece of the runner's markup the log breaks off inside.
type TraceOutput struct {
	toolutil.HintableOutput
	JobID          int64               `json:"job_id"`
	Trace          string              `json:"trace"`
	Truncated      bool                `json:"truncated"`
	OmittedBytes   int                 `json:"omitted_bytes,omitempty"`
	NextByteOffset *int64              `json:"next_byte_offset,omitempty"`
	FailureSearch  *TraceFailureSearch `json:"failure_search,omitempty"`
}

// Trace retrieves the log of a CI/CD job via the GitLab Jobs trace API
// (GET /projects/:id/jobs/:job_id/trace), without the runner's markup
// ([toolutil.ScanLogMarkup]): its timestamp headers, with the lines it wrote
// in pieces joined, so tail_lines counts the lines the job printed, its
// section markers and its escape sequences. It returns the last tail_lines of
// that text when the caller asked for them, and its last [maxTraceBytes] at
// most ([logTail]), reading only the end of the log ([traceTail]). It used to
// return the first [maxTraceBytes], and a job's failure is almost always at
// the end of its log.
//
// With around_failures it answers instead the lines around each line of the
// same text that matches a failure pattern ([searchFailures]), searched over
// the part of the log the tail is cut from ([tracePart]). With byte_offset or
// byte_limit it reads the log forward instead ([traceRange]), and a
// byte_offset the instance is not known to read is refused before the request
// ([checkOffsetIsRead]). Such a range that reaches the end of the log also
// reads the job when that end is a line break of a timestamped log, or falls
// inside a character or a piece of markup, to know whether the job can still
// write what follows ([jobMayStillWrite]).
func Trace(ctx context.Context, client *gitlabclient.Client, input TraceInput) (TraceOutput, error) {
	if err := ctx.Err(); err != nil {
		return TraceOutput{}, err
	}
	if input.ProjectID == "" {
		return TraceOutput{}, errors.New("jobTrace: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}

	if input.JobID <= 0 {
		return TraceOutput{}, toolutil.ErrRequiredInt64(toolJobTrace, "job_id")
	}
	if input.TailLines < 0 || input.TailLines > maxTraceTailLines {
		return TraceOutput{}, fmt.Errorf("%s: tail_lines must be between 1 and %d, or left out for the whole log", toolJobTrace, maxTraceTailLines)
	}
	if err := input.checkRange(); err != nil {
		return TraceOutput{}, err
	}
	var failure *regexp.Regexp
	if input.AroundFailures || input.FailurePattern != "" {
		var err error
		if failure, err = failurePattern(input); err != nil {
			return TraceOutput{}, err
		}
	}
	if err := checkOffsetIsRead(ctx, client, input); err != nil {
		return TraceOutput{}, err
	}

	reader, resp, err := client.GL().Jobs.GetTraceFile(string(input.ProjectID), input.JobID, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"byte_offset": input.ByteOffset, "byte_limit": input.ByteLimit}))
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return TraceOutput{}, toolutil.WrapErrWithHint(toolJobTrace, err,
				"the log is larger than this server reads from GitLab in one response; read part of it with byte_offset and byte_limit, which need GitLab 19.0, or read it from GitLab directly (GET /projects/:id/jobs/:job_id/trace)")
		}
		return TraceOutput{}, toolutil.WrapErrWithStatusHint(toolJobTrace, err, http.StatusNotFound,
			"verify job_id; trace logs are unavailable if the job has not started yet or its logs have been erased/expired")
	}

	if input.readsRange() {
		return traceRange(reader, input, func() bool {
			return jobMayStillWrite(ctx, client, input, resp.Header.Get("Date"))
		})
	}
	if failure != nil {
		return traceFailures(ctx, reader, input.JobID, failure, traceWindowBytes)
	}

	log, omitted := traceTail(reader, input.TailLines, traceWindowBytes)
	return TraceOutput{
		JobID:        input.JobID,
		Trace:        log,
		Truncated:    omitted > 0,
		OmittedBytes: omitted,
	}, nil
}

// tracePart reads the last window bytes of the log r holds and strips them
// of the runner's markup ([toolutil.ScanLogMarkup]). It returns the stripped
// part, where it starts in the log, and where in the part's text the first
// line that begins inside the part begins ([firstLineInside]), which is 0
// when the part is the whole log: the text from there on is the end of the
// log as stripping the whole log gives it.
//
// client-go hands the body back already read, so its size is known and the
// read cannot fail.
func tracePart(r *bytes.Reader, window int) (part toolutil.LogText, start, from int) {
	size := int(r.Size())
	start = max(size-window, 0)
	buf := make([]byte, size-start)
	_, _ = r.ReadAt(buf, int64(start)) // a bytes.Reader holding size bytes fills buf whole
	part = toolutil.ScanLogMarkup(string(buf))
	if start > 0 {
		from = firstLineInside(part, len(buf))
	}
	return part, start, from
}

// traceTail returns the end of the log r holds as [Trace] returns it, and
// how many bytes of the log, as GitLab stores it, come before that end, or
// 0 when nothing was left out.
//
// It reads only the last window bytes of the log and strips the markup of
// those alone ([toolutil.ScanLogMarkup]), so a call costs a few windows
// whatever the log's size, up to the client's response ceiling; it used to
// copy the whole log and strip all of it to keep 100 KB. The part read starts
// at the first line that begins inside it ([firstLineInside]), where the
// markup strips as it would in the whole log, since no header, marker or
// sequence crosses the end of a line once the pieces the runner wrote a line
// in are joined, or at a character when it holds no line start before its
// last byte. The end of the log is then exactly what stripping the whole log
// gives whenever the part read holds more text than [maxTraceBytes]; a part
// that holds less, all markup but a little text, is returned whole and what
// comes before it is counted as left out. The offset of the end returned is
// mapped back to the log by [toolutil.LogText.RawOffset], which reads the
// line it falls in and not the part again.
func traceTail(r *bytes.Reader, tailLines, window int) (log string, omitted int) {
	part, start, from := tracePart(r, window)
	text := part.Text[from:]
	log = text
	if tailLines > 0 {
		log = lastLines(log, tailLines)
	}
	log = logTail(log, maxTraceBytes)
	if start == 0 && len(log) == len(text) {
		return log, 0
	}
	return log, start + part.RawOffset(len(part.Text)-len(log))
}

// firstLineInside returns where, in the text of a part of size bytes read
// from inside a log, the first line that begins inside the part begins. The
// part's own first line may begin before the part does, and a line the runner
// wrote in pieces begins at its first piece, so a part that starts inside
// such a line leaves out the pieces of it the part holds as well. When the
// part holds no line start before its last byte, the text is cut at its first
// character instead, so what is kept of valid UTF-8 stays valid, keeping its
// last byte whatever bytes come before it.
func firstLineInside(part toolutil.LogText, size int) int {
	if i := strings.IndexByte(part.Text, '\n') + 1; i > 0 && part.RawOffset(i) < size {
		return i
	}
	from := 0
	for from < len(part.Text)-1 && !utf8.RuneStart(part.Text[from]) {
		from++
	}
	return from
}

// lastLines returns the last n lines of s, keeping a final line break, and
// s whole when it has no more than n lines.
func lastLines(s string, n int) string {
	cut := len(strings.TrimSuffix(s, "\n"))
	for range n {
		cut = strings.LastIndexByte(s[:cut], '\n')
		if cut < 0 {
			return s
		}
	}
	return s[cut+1:]
}

// logTail returns the last limit bytes of s at most. The kept part starts at
// a line, the first one that begins inside the last limit bytes, which is the
// first of them when the byte before them ends a line, so no line is shown
// cut at its start; a log with no line break there is cut at a character
// instead, so what is kept of valid UTF-8 stays valid. The last byte is
// always kept, whatever bytes come before it.
func logTail(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	start := len(s) - limit
	if s[start-1] != '\n' {
		if i := strings.IndexByte(s[start:len(s)-1], '\n'); i >= 0 {
			start += i + 1
		}
	}
	for start < len(s)-1 && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// ActionInput defines parameters for the actions that take a job and nothing
// else, erase and keep_artifacts.
type ActionInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	JobID     int64                `json:"job_id"     jsonschema:"Job ID to act on,required"`
}

// CancelInput defines parameters for canceling a job, with optional force cancel.
type CancelInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	JobID     int64                `json:"job_id"     jsonschema:"Job ID to cancel,required"`
	Force     bool                 `json:"force,omitempty" jsonschema:"Force a job stuck in the canceling state to canceled. Needs the Maintainer role and GitLab 17.11 or later. Leave it out for any other job, which GitLab would answer unchanged"`
}

// Cancel cancels an unfinished CI/CD job via the GitLab Jobs cancel API
// (POST /projects/:id/jobs/:job_id/cancel). When Force is true, the
// request carries force=true, which moves a job stuck in the canceling
// state to canceled (Maintainer role, GitLab 17.11 or later).
//
// It always calls the options variant, with a non-nil [gl.CancelJobOptions].
// That variant is the only binding that carries force: client-go marks it
// deprecated only because it plans to fold the option into CancelJob in v4.
// CancelJob itself delegates to it with a nil options pointer, which reaches
// the body as the four bytes `null`, so a call without force sends the empty
// object `{}` here instead.
func Cancel(ctx context.Context, client *gitlabclient.Client, input CancelInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("jobCancel: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}

	if input.JobID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("jobCancel", "job_id")
	}

	opts := &gl.CancelJobOptions{}
	if input.Force {
		opts.Force = new(true)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	j, _, err := client.GL().Jobs.CancelJobWithOptions(string(input.ProjectID), input.JobID, opts, gl.WithContext(ctx)) //nolint:staticcheck // SA1019: the only binding that carries force until client-go v4 folds it into CancelJob, and a non-nil value keeps a call without force from sending null.
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint("jobCancel", err,
				"canceling jobs requires the Developer role or higher, unless the project restricts who can cancel; force needs the Maintainer role; "+hintProtectedRef)
		}
		return Output{}, toolutil.WrapErrWithStatusHint("jobCancel", err, http.StatusNotFound,
			hintVerifyJobID)
	}
	return capturedJob(j, captured)
}

// RetryInput defines parameters for retrying a job, with the values its own
// inputs take in the new run.
type RetryInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	JobID     int64                `json:"job_id"     jsonschema:"Job ID to retry,required"`
	Inputs    map[string]any       `json:"inputs,omitempty" jsonschema:"Values for the inputs the job declares under its own inputs keyword in .gitlab-ci.yml, keyed by input name: string, number, boolean, or array of strings. Leave it out to keep the values of the job being retried. When it is sent, an input missing from it goes back to its default, and GitLab refuses a name the job does not declare, unless the job declares no inputs at all: then it runs as it is and ignores them. Needs GitLab 18.10 or later: 18.6 to 18.9 refuse it with 403, and an older one ignores it and retries the job as it was" secret:"names"`
}

// Retry retries a finished CI/CD job, a successful one included, via the
// GitLab Jobs retry API (POST /projects/:id/jobs/:job_id/retry), with new
// values for the job's inputs when the caller gives some. GitLab answers 403
// for a job Ci::Processable#retryable? refuses: one that has not succeeded,
// failed or started canceling, was already retried, is archived, or whose
// deployment was rejected.
func Retry(ctx context.Context, client *gitlabclient.Client, input RetryInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("jobRetry: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}

	if input.JobID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("jobRetry", "job_id")
	}
	// GitLab reads an empty object as no inputs at all, so none is sent.
	var inputs gl.PipelineInputsOption
	if len(input.Inputs) > 0 {
		var err error
		if inputs, err = toolutil.BuildPipelineInputs(input.Inputs); err != nil {
			return Output{}, toolutil.WrapErrWithHint("jobRetry", err, "inputs values must be string, number, boolean, or array of strings")
		}
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	j, _, err := client.GL().Jobs.RetryJob(string(input.ProjectID), input.JobID, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"inputs": inputs}))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint("jobRetry", err,
				"retrying jobs requires the Developer role or higher; a job can be retried once, after it succeeded, failed or started canceling, and not if it is archived or its deployment was rejected; "+hintProtectedRef)
		}
		return Output{}, toolutil.WrapErrWithStatusHint("jobRetry", err, http.StatusNotFound,
			hintVerifyJobID)
	}
	return capturedJob(j, captured)
}

// ToOutput converts a GitLab API [gl.Job] into the package's [Output],
// formatting timestamps as RFC 3339 strings and surfacing the embedded
// commit, pipeline, project, runner, user, and artifact sub-objects on
// their canonical keys (nested objects trimmed to the documented Jobs API
// field set per doc/api/jobs.md).
//
// The duration, queued duration and coverage come from measures, what GitLab
// sent for them, because client-go decodes all three as float64 and reads
// the null of a job that never started as 0. The user's three counts come
// from measures too, since client-go's User does not model them, and so do
// the keys of the pipeline gl.JobPipeline leaves out.
func ToOutput(j *gl.Job, measures toolutil.JobExtra) Output {
	out := Output{
		ID:             j.ID,
		Name:           j.Name,
		Stage:          j.Stage,
		Status:         j.Status,
		Ref:            j.Ref,
		Tag:            j.Tag,
		AllowFailure:   j.AllowFailure,
		Duration:       measures.Duration,
		QueuedDuration: measures.QueuedDuration,
		FailureReason:  j.FailureReason,
		WebURL:         j.WebURL,
		Coverage:       measures.Coverage,
		TagList:        j.TagList,
		Commit:         commitObject(j.Commit),
		Pipeline:       pipelineObject(j.Pipeline, measures.Pipeline),
		Project:        projectObject(j.Project),
		Runner:         runnerObject(j.Runner),
		User:           userObject(j.User, measures.User),
		Artifacts:      artifactObjects(j.Artifacts),
		ArtifactsFile:  artifactsFileObject(j.ArtifactsFile),
	}
	if j.CreatedAt != nil {
		out.CreatedAt = j.CreatedAt.Format(time.RFC3339)
	}
	if j.StartedAt != nil {
		out.StartedAt = j.StartedAt.Format(time.RFC3339)
	}
	if j.FinishedAt != nil {
		out.FinishedAt = j.FinishedAt.Format(time.RFC3339)
	}
	if j.ArtifactsExpireAt != nil {
		out.ArtifactsExpireAt = j.ArtifactsExpireAt.Format(time.RFC3339)
	}
	if j.ErasedAt != nil {
		out.ErasedAt = j.ErasedAt.Format(time.RFC3339)
	}
	return out
}

// ---------------------------------------------------------------------------
// Markdown formatters
// ---------------------------------------------------------------------------.

// ---------------------------------------------------------------------------
// TASK-024: additional job handlers
// ---------------------------------------------------------------------------.

// maxArtifactBytes is the largest artifact returned in one response, 1 MiB:
// an archive or report larger than it comes back with its size and no
// content ([readArtifactContent]), and a single text file with its first
// MiB ([readSingleArtifactContent]).
const maxArtifactBytes = 1 << 20

// ListProjectInput defines parameters for listing all jobs in a project.
//
// It offers no order_by, sort or include_retried. GET /projects/:id/jobs
// declares scope, ref and the pagination alone, all of them offered
// (gitlab-api-live.json,
// 19.5.0-ee), and its handler lists user_project.builds, retried jobs among
// them, ordered by id, newest first (lib/api/ci/jobs.rb:54-72 at v19.5.0-ee).
// The keyset pager keeps that order and answers 405 to any keyset order but
// id, and the offset pager reads no order at all, so none of the three did
// anything a caller wants (issue 1165).
type ListProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"      jsonschema:"Project ID or URL-encoded path,required"`
	Scope     []string             `json:"scope,omitempty" jsonschema:"Job statuses to list. Every status when omitted"`
	Ref       string               `json:"ref,omitempty"   jsonschema:"Only the jobs that ran for this branch or tag, by its exact name (e.g. main), never a pattern or a commit SHA. GitLab reads it from 18.9, and an older instance ignores it and lists the jobs of every ref"`
	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// listProjectJobsQuery is the query of GET /projects/:id/jobs: the options
// client-go models and the ref it does not. The list is a request of this
// package's own, so the param is a field beside them rather than one added
// to a client-go call.
type listProjectJobsQuery struct {
	gl.ListJobsOptions
	Ref string `url:"ref,omitempty" json:"ref,omitempty"`
}

// ListProject retrieves a paginated list of all CI/CD jobs in a project
// across pipelines via the GitLab Jobs API (GET /projects/:id/jobs), newest
// first and retried jobs included. Optional filters narrow it by job status
// and by the ref the jobs ran for.
func ListProject(ctx context.Context, client *gitlabclient.Client, input ListProjectInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, errors.New("jobListProject: project_id is required")
	}
	opts := &listProjectJobsQuery{Scope: scopeStates(input.Scope), Ref: input.Ref}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, input.KeysetPaginationInput)

	// Raw REST fetch so the documented archived/source/runner_manager and runner
	// extras (absent from gl.Job) are surfaced 1:1 with the Jobs API.
	path := fmt.Sprintf("projects/%s/jobs", gl.PathEscape(string(input.ProjectID)))
	jbs, resp, err := rawListJobs(client, path, opts, gl.WithContext(ctx), toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return ListOutput{}, toolutil.WrapErrWithHint("jobListProject", err, hintReadJobsRole)
		}
		return ListOutput{}, toolutil.WrapErrWithStatusHint("jobListProject", err, http.StatusNotFound,
			"verify the project exists with project.get; "+hintReadJobsRole)
	}
	return rawJobsOutput(jbs, resp), nil
}

// BridgeListInput defines parameters for listing pipeline bridge (trigger) jobs.
//
// It offers no ordering and no keyset pagination: both routes it is sent to
// declare scope, page and per_page and nothing else, and page them by offset
// alone (lib/api/ci/pipelines.rb, gitlab-api-live.json at 19.5.0), so an
// order_by, a sort or a keyset cursor reached nothing. include_retried is
// declared by neither and read by both, see [includeRetried].
type BridgeListInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"  jsonschema:"Project ID or URL-encoded path,required"`
	PipelineID     int64                `json:"pipeline_id" jsonschema:"Pipeline ID to list bridge jobs for,required"`
	Scope          []string             `json:"scope,omitempty" jsonschema:"Job statuses to list. Every status when omitted"`
	IncludeRetried bool                 `json:"include_retried,omitempty" jsonschema:"Include retried bridge jobs in the response"`
	toolutil.PaginationInput
}

// BridgeOutput represents a pipeline bridge (trigger) job.
type BridgeOutput struct {
	ID                 int64               `json:"id"`
	Name               string              `json:"name"`
	Stage              string              `json:"stage"`
	Status             string              `json:"status"`
	Ref                string              `json:"ref"`
	Tag                bool                `json:"tag"`
	AllowFailure       bool                `json:"allow_failure"`
	Duration           *float64            `json:"duration,omitempty"`
	QueuedDuration     *float64            `json:"queued_duration,omitempty"`
	FailureReason      string              `json:"failure_reason,omitempty"`
	WebURL             string              `json:"web_url"`
	Coverage           *float64            `json:"coverage,omitempty"`
	CreatedAt          string              `json:"created_at"`
	StartedAt          string              `json:"started_at,omitempty"`
	FinishedAt         string              `json:"finished_at,omitempty"`
	ErasedAt           string              `json:"erased_at,omitempty"`
	Commit             *CommitObject       `json:"commit,omitempty"`
	Pipeline           *PipelineInfoObject `json:"pipeline,omitempty"`
	User               *UserObject         `json:"user,omitempty"`
	DownstreamPipeline *PipelineInfoObject `json:"downstream_pipeline,omitempty"`
	// Project carries the one key GitLab renders under it on a job: whether
	// the job token may reach outside this project.
	Project *ProjectObject `json:"project,omitempty"`
}

// BridgeListOutput holds a paginated list of bridge jobs.
type BridgeListOutput struct {
	toolutil.HintableOutput
	Bridges    []BridgeOutput            `json:"bridges"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// TriggerJobToOutput converts a GitLab API [gl.TriggerJob] into the package's
// [BridgeOutput], formatting timestamps as RFC 3339 strings and surfacing
// the embedded commit, pipeline, user, and downstream_pipeline sub-objects
// on their canonical keys (nested objects trimmed to the documented Jobs API
// field set per doc/api/jobs.md).
func TriggerJobToOutput(b *gl.TriggerJob, extra toolutil.BridgeExtra) BridgeOutput {
	out := BridgeOutput{
		ID:                 b.ID,
		Name:               b.Name,
		Stage:              b.Stage,
		Status:             b.Status,
		Ref:                b.Ref,
		Tag:                b.Tag,
		AllowFailure:       b.AllowFailure,
		Duration:           extra.Duration,
		QueuedDuration:     extra.QueuedDuration,
		FailureReason:      b.FailureReason,
		WebURL:             b.WebURL,
		Coverage:           extra.Coverage,
		Commit:             commitObject(b.Commit),
		Pipeline:           pipelineInfoValueObject(b.Pipeline),
		User:               userObject(b.User, extra.User),
		DownstreamPipeline: pipelineInfoObject(b.DownstreamPipeline),
		Project:            bridgeProjectObject(extra.Project),
	}
	if b.CreatedAt != nil {
		out.CreatedAt = b.CreatedAt.Format(time.RFC3339)
	}
	if b.StartedAt != nil {
		out.StartedAt = b.StartedAt.Format(time.RFC3339)
	}
	if b.FinishedAt != nil {
		out.FinishedAt = b.FinishedAt.Format(time.RFC3339)
	}
	if b.ErasedAt != nil {
		out.ErasedAt = b.ErasedAt.Format(time.RFC3339)
	}
	return out
}

// opListBridges names the bridge list in its errors.
const opListBridges = "jobListBridges"

// The release that mounted the trigger_jobs route (gitlab-org/gitlab!241496,
// in 19.2), the first a pipeline's trigger jobs are listed through it on. The
// same release deprecated the bridges route, which it and every later release
// still serve.
const (
	triggerJobsSinceMajor = 19
	triggerJobsSinceMinor = 2
)

// ListBridges retrieves a paginated list of a pipeline's bridge (trigger)
// jobs via the GitLab Jobs API. An instance known to run GitLab 19.2 or later
// is asked through GET /projects/:id/pipelines/:pipeline_id/trigger_jobs, the
// route that release added, and any other, older or of a release the server
// cannot read, through GET /projects/:id/pipelines/:pipeline_id/bridges, which
// the same release deprecated and every release serves, which a trigger_jobs
// 404 is asked through as well ([listTriggerJobs]). Both are one helper in
// GitLab and answer with the same entity. Bridges only exist on pipelines
// that trigger downstream or multi-project pipelines.
func ListBridges(ctx context.Context, client *gitlabclient.Client, input BridgeListInput) (BridgeListOutput, error) {
	if err := ctx.Err(); err != nil {
		return BridgeListOutput{}, err
	}
	if input.ProjectID == "" {
		return BridgeListOutput{}, errors.New("jobListBridges: project_id is required")
	}
	if input.PipelineID <= 0 {
		return BridgeListOutput{}, toolutil.ErrRequiredInt64(opListBridges, "pipeline_id")
	}
	if client.AtLeast(ctx, triggerJobsSinceMajor, triggerJobsSinceMinor) {
		//gitlab:request alternatives: an instance on 19.2 or later is sent trigger_jobs in place of the deprecated bridges route below, which it is sent only after trigger_jobs answered 404
		return listTriggerJobs(ctx, client, input)
	}
	//gitlab:request alternatives: an instance older than 19.2, or one whose release is not known, is sent the deprecated bridges route instead of trigger_jobs
	return listBridgesRoute(ctx, client, input)
}

// listTriggerJobs lists a pipeline's trigger jobs through trigger_jobs, the
// route client-go v3.24.0 added ListPipelineTriggerJobs for. Its options
// carry the route's scope, page and per_page, and include_retried goes on
// through [includeRetried].
//
// A 404 is asked again through the bridges route. The release is read once per
// client and kept, and an instance upgraded one node at a time behind a
// balancer can answer that read from a node on 19.2 and the list from one
// still before it, which has no trigger_jobs route; a pipeline that is not
// there answers 404 on both routes, and the bridges route's refusal is the one
// reported.
func listTriggerJobs(ctx context.Context, client *gitlabclient.Client, input BridgeListInput) (BridgeListOutput, error) {
	opts := &gl.ListPipelineTriggerJobsOptions{Scope: scopeStates(input.Scope)}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	captureCtx, captured := gitlabclient.WithResponseCapture(ctx)
	jobs, resp, err := client.GL().Jobs.ListPipelineTriggerJobs(string(input.ProjectID), input.PipelineID, opts,
		gl.WithContext(captureCtx), includeRetried(input.IncludeRetried))
	if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
		//gitlab:request optional: the bridges route is asked only when trigger_jobs answered 404, as a node before 19.2 does while an instance is upgraded one node at a time
		return listBridgesRoute(ctx, client, input)
	}
	if err != nil {
		return BridgeListOutput{}, bridgeListError(err)
	}
	return bridgeListOutput(captured, resp, jobs)
}

// listBridgesRoute lists them through the bridges route, for an instance
// older than 19.2 or one whose release is not known. client-go v3.24.0
// deprecated ListPipelineBridges for ListPipelineTriggerJobs, and this call
// retires with the last instance this server serves that predates 19.2.
func listBridgesRoute(ctx context.Context, client *gitlabclient.Client, input BridgeListInput) (BridgeListOutput, error) {
	opts := &gl.ListJobsOptions{Scope: scopeStates(input.Scope)}
	if input.IncludeRetried {
		opts.IncludeRetried = new(true)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	bridges, resp, err := client.GL().Jobs.ListPipelineBridges(string(input.ProjectID), input.PipelineID, opts, gl.WithContext(ctx)) //nolint:staticcheck // SA1019: the one route an instance before 19.2 serves, see above.
	if err != nil {
		return BridgeListOutput{}, bridgeListError(err)
	}
	// client-go's Bridge and TriggerJob are one struct under two names, so the
	// bridges are converted as trigger jobs: a field one of them gains and the
	// other does not stops this from compiling.
	jobs := make([]*gl.TriggerJob, len(bridges))
	for i, b := range bridges {
		jobs[i] = (*gl.TriggerJob)(b)
	}
	return bridgeListOutput(captured, resp, jobs)
}

// includeRetried adds include_retried to the query client-go encoded for the
// trigger_jobs route, whose options client-go models without it. Neither
// route declares the parameter and GitLab reads it on both: the helper both
// routes run hands its params whole to Ci::JobsFinder, whose pipeline_jobs
// keeps a pipeline's retried jobs when params[:include_retried] is set, and
// Grape leaves an undeclared parameter in params as the string it arrived as.
// On the bridges route client-go's ListJobsOptions carries it. When the
// caller did not ask, it returns no option at all, which client-go skips, so
// the query goes out exactly as client-go encoded it.
func includeRetried(include bool) gl.RequestOptionFunc {
	if !include {
		return nil
	}
	return func(req *retryablehttp.Request) error {
		query := req.URL.Query()
		query.Set("include_retried", "true")
		req.URL.RawQuery = query.Encode()
		return nil
	}
}

// bridgeListError is what a refusal of either route is answered with: a 404
// names the pipeline, since bridges exist only on a pipeline that triggers
// another.
func bridgeListError(err error) error {
	return toolutil.WrapErrWithStatusHint(opListBridges, err, http.StatusNotFound,
		"verify pipeline_id with pipeline.list. Bridges only exist for pipelines that trigger downstream/multi-project pipelines")
}

// bridgeListOutput converts a page of trigger jobs into the list the action
// publishes, each with what it reads off the captured answer instead: the
// measures client-go decodes a null of as 0 and
// the project object neither of its structs models.
func bridgeListOutput(captured *gitlabclient.ResponseCapture, resp *gl.Response, jobs []*gl.TriggerJob) (BridgeListOutput, error) {
	extras, err := toolutil.CapturedBridges(captured, len(jobs))
	if err != nil {
		return BridgeListOutput{}, toolutil.WrapErr(opListBridges, err)
	}
	out := make([]BridgeOutput, len(jobs))
	for i, job := range jobs {
		out[i] = TriggerJobToOutput(job, extras[i])
	}
	return BridgeListOutput{Bridges: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ArtifactsOutput holds an artifact base64-encoded and its size in bytes.
// Truncated is set when the artifact was larger than one response carries,
// and then Content is empty: a prefix of an archive cannot be opened.
type ArtifactsOutput struct {
	toolutil.HintableOutput
	JobID     int64  `json:"job_id,omitempty"`
	Size      int    `json:"size"`
	Content   string `json:"content"`
	Truncated bool   `json:"truncated"`
}

// ArtifactsInput defines parameters for downloading one job's artifacts.
type ArtifactsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	JobID     int64                `json:"job_id"     jsonschema:"Job ID whose artifacts to download,required"`
	FileType  string               `json:"file_type,omitempty" jsonschema:"Which of the job's artifacts to download: archive (the default, the zip of the job's artifacts:paths) or a report type such as junit, cobertura, sast or dotenv. GitLab reads it from 19.4, and an older instance ignores it and answers with the archive"`

	DownloadMode string `json:"download_mode,omitempty" jsonschema:"How an instance that keeps artifacts in object storage serves the file: proxy to send it through GitLab, which works when this server cannot reach the storage, or direct to redirect to the storage. Leave it out for the instance's own setting, which GitLab also uses when it does not allow the mode asked for. GitLab reads it from 19.4"`
}

// GetArtifacts downloads one artifact of a specific CI/CD job via the GitLab
// Jobs artifacts API (GET /projects/:id/jobs/:job_id/artifacts): the archive
// by default, or the report file_type names, base64-encoded into the
// response when it fits [maxArtifactBytes] ([readArtifactContent]).
//
// It calls the options variant because the other binding sends no file_type.
// client-go marks that variant deprecated only because it plans to fold the
// options into GetJobArtifacts in v4, and says to use it meanwhile whenever
// the options are needed. A GET encodes the options as a query string, where
// an unset file_type is left out, so a call naming none asks for exactly what
// it asked for before.
func GetArtifacts(ctx context.Context, client *gitlabclient.Client, input ArtifactsInput) (ArtifactsOutput, error) {
	if err := ctx.Err(); err != nil {
		return ArtifactsOutput{}, err
	}
	if input.ProjectID == "" {
		return ArtifactsOutput{}, errors.New("jobGetArtifacts: project_id is required")
	}

	if input.JobID <= 0 {
		return ArtifactsOutput{}, toolutil.ErrRequiredInt64("jobGetArtifacts", "job_id")
	}

	opts := &gl.GetJobArtifactsOptions{}
	if input.FileType != "" {
		opts.FileType = new(gl.ArtifactFileTypeValue(input.FileType))
	}
	reader, _, err := client.GL().Jobs.GetJobArtifactsWithOptions(string(input.ProjectID), input.JobID, opts, gl.WithContext(ctx), //nolint:staticcheck // SA1019: the only binding that carries file_type until client-go v4 folds it into GetJobArtifacts.
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"download_mode": input.DownloadMode}))
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return ArtifactsOutput{}, toolutil.WrapErrWithHint("jobGetArtifacts", err, errArtifactTooLarge)
		}
		return ArtifactsOutput{}, toolutil.WrapErrWithStatusHint("jobGetArtifacts", err, http.StatusNotFound,
			"verify job_id and file_type; the job may have no artifact of that type, or its artifacts may have expired (controlled by .gitlab-ci.yml expire_in)")
	}
	return readArtifactContent(reader, input.JobID), nil
}

// DownloadArtifactsInput defines parameters for downloading artifacts by ref and job name.
type DownloadArtifactsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	RefName   string               `json:"ref_name"   jsonschema:"Branch or tag name,required"`
	JobName   string               `json:"job"        jsonschema:"Job name to download artifacts from, as the CI configuration names it and never its ID. To download one job's artifacts by its job_id use job.artifacts,required"`

	DownloadMode          string `json:"download_mode,omitempty" jsonschema:"How an instance that keeps artifacts in object storage serves the archive: proxy to send it through GitLab, which works when this server cannot reach the storage, or direct to redirect to the storage. Leave it out for the instance's own setting, which GitLab also uses when it does not allow the mode asked for. GitLab reads it from 19.4"`
	SearchRecentPipelines bool   `json:"search_recent_successful_pipelines,omitempty" jsonschema:"Look for the job through up to the 100 most recent successful pipelines of the ref, for a job the latest one did not run. Left out, only the latest successful pipeline is read. Needs GitLab 18.10 or later: 18.7 to 18.9 answer 404 when it is true unless their ci_search_recent_successful_pipelines feature flag is on, which it is not by default, and an older one ignores it"`
}

// DownloadArtifacts downloads the artifacts archive for the latest
// successful job on a given ref via the GitLab Jobs artifacts API
// (GET /projects/:id/jobs/artifacts/:ref_name/download). Useful for
// retrieving the most recent build output for a branch or tag without
// knowing the underlying job ID.
func DownloadArtifacts(ctx context.Context, client *gitlabclient.Client, input DownloadArtifactsInput) (ArtifactsOutput, error) {
	if err := ctx.Err(); err != nil {
		return ArtifactsOutput{}, err
	}
	if input.ProjectID == "" {
		return ArtifactsOutput{}, errors.New("jobDownloadArtifacts: project_id is required")
	}
	if input.RefName == "" {
		return ArtifactsOutput{}, errors.New("jobDownloadArtifacts: ref_name is required")
	}
	if err := toolutil.RejectTraversalArg("jobDownloadArtifacts", "ref_name", input.RefName); err != nil {
		return ArtifactsOutput{}, err
	}
	// GitLab requires the job on this route: the ref alone names a pipeline,
	// and the job is what picks whose artifacts come back.
	if input.JobName == "" {
		return ArtifactsOutput{}, errors.New("jobDownloadArtifacts: job is required")
	}
	opts := &gl.DownloadArtifactsFileOptions{Job: new(input.JobName)}

	// client-go places ref_name into the path as given, and the route takes
	// a slashed ref across segments, so each segment is escaped here.
	reader, _, err := client.GL().Jobs.DownloadArtifactsFile(string(input.ProjectID), toolutil.EscapePathSegments(input.RefName), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
			"download_mode": input.DownloadMode, "search_recent_successful_pipelines": input.SearchRecentPipelines,
		}))
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return ArtifactsOutput{}, toolutil.WrapErrWithHint("jobDownloadArtifacts", err, errRefArtifactTooLarge)
		}
		hint := hintRefArtifactsNotFound
		if input.SearchRecentPipelines {
			hint = hintRefArtifactsNotFoundInRecent
		}
		return ArtifactsOutput{}, toolutil.WrapErrWithStatusHint("jobDownloadArtifacts", err, http.StatusNotFound, hint)
	}
	return readArtifactContent(reader, 0), nil
}

// SingleArtifactInput defines parameters for downloading a single artifact file by job ID.
type SingleArtifactInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	JobID        int64                `json:"job_id"         jsonschema:"Job ID,required"`
	ArtifactPath string               `json:"artifact_path"  jsonschema:"Path to the artifact file within the archive. May include / to describe a directory structure (segments must not be . or ..),required"`
}

// SingleArtifactOutput holds the content of a single artifact file.
type SingleArtifactOutput struct {
	toolutil.HintableOutput
	JobID        int64  `json:"job_id,omitempty"`
	ArtifactPath string `json:"artifact_path"`
	Size         int    `json:"size"`
	Encoding     string `json:"encoding,omitempty"`
	Content      string `json:"content"`
	Truncated    bool   `json:"truncated"`
}

// DownloadSingleArtifact downloads a single artifact file by job ID
// and artifact path via the GitLab Jobs artifacts API
// (GET /projects/:id/jobs/:job_id/artifacts/:artifact_path), as text or
// base64 by what the file holds ([readSingleArtifactContent]).
func DownloadSingleArtifact(ctx context.Context, client *gitlabclient.Client, input SingleArtifactInput) (SingleArtifactOutput, error) {
	if err := ctx.Err(); err != nil {
		return SingleArtifactOutput{}, err
	}
	if input.ProjectID == "" {
		return SingleArtifactOutput{}, errors.New("jobDownloadSingleArtifact: project_id is required")
	}
	if input.ArtifactPath == "" {
		return SingleArtifactOutput{}, errors.New("jobDownloadSingleArtifact: artifact_path is required")
	}
	if err := toolutil.RejectTraversalArg("jobDownloadSingleArtifact", "artifact_path", input.ArtifactPath); err != nil {
		return SingleArtifactOutput{}, err
	}
	if input.JobID <= 0 {
		return SingleArtifactOutput{}, toolutil.ErrRequiredInt64("jobDownloadSingleArtifact", "job_id")
	}

	// client-go places artifact_path into the path as given, so each of its
	// segments is escaped here and its "/" kept.
	reader, _, err := client.GL().Jobs.DownloadSingleArtifactsFile(string(input.ProjectID), input.JobID, toolutil.EscapePathSegments(input.ArtifactPath), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return SingleArtifactOutput{}, toolutil.WrapErrWithHint("jobDownloadSingleArtifact", err, errSingleArtifactTooLarge)
		}
		return SingleArtifactOutput{}, toolutil.WrapErrWithStatusHint("jobDownloadSingleArtifact", err, http.StatusNotFound,
			"artifact_path not found within the job artifact archive, or job artifacts have expired. The paths are the job's artifacts:paths in .gitlab-ci.yml")
	}
	return readSingleArtifactContent(reader, input.JobID, input.ArtifactPath), nil
}

// SingleArtifactRefInput defines parameters for downloading a single artifact file by ref.
type SingleArtifactRefInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	RefName      string               `json:"ref_name"       jsonschema:"Branch or tag name,required"`
	ArtifactPath string               `json:"artifact_path"  jsonschema:"Path to the artifact file within the archive. May include / to describe a directory structure (segments must not be . or ..),required"`
	JobName      string               `json:"job"            jsonschema:"Job name,required"`

	SearchRecentPipelines bool `json:"search_recent_successful_pipelines,omitempty" jsonschema:"Look for the job through up to the 100 most recent successful pipelines of the ref, for a job the latest one did not run. Left out, only the latest successful pipeline is read. Needs GitLab 18.10 or later: 18.9 answers 404 when it is true unless its ci_search_recent_successful_pipelines feature flag is on, which it is not by default, and an older one ignores it"`
}

// DownloadSingleArtifactByRef downloads a single artifact file by ref,
// job name, and artifact path via the GitLab Jobs artifacts API
// (GET /projects/:id/jobs/artifacts/:ref_name/raw/:artifact_path), read as
// [DownloadSingleArtifact] reads it.
func DownloadSingleArtifactByRef(ctx context.Context, client *gitlabclient.Client, input SingleArtifactRefInput) (SingleArtifactOutput, error) {
	if err := ctx.Err(); err != nil {
		return SingleArtifactOutput{}, err
	}
	if input.ProjectID == "" {
		return SingleArtifactOutput{}, errors.New("jobDownloadSingleArtifactByRef: project_id is required")
	}
	if input.RefName == "" {
		return SingleArtifactOutput{}, errors.New("jobDownloadSingleArtifactByRef: ref_name is required")
	}
	if input.ArtifactPath == "" {
		return SingleArtifactOutput{}, errors.New("jobDownloadSingleArtifactByRef: artifact_path is required")
	}
	if err := toolutil.RejectTraversalArg("jobDownloadSingleArtifactByRef", "artifact_path", input.ArtifactPath); err != nil {
		return SingleArtifactOutput{}, err
	}
	if input.JobName == "" {
		return SingleArtifactOutput{}, errors.New("jobDownloadSingleArtifactByRef: job is required")
	}

	// client-go escapes ref_name itself and places artifact_path into the
	// path as given, so only artifact_path is escaped here, per segment.
	reader, _, err := client.GL().Jobs.DownloadSingleArtifactsFileByTagOrBranch(
		string(input.ProjectID), input.RefName, toolutil.EscapePathSegments(input.ArtifactPath),
		&gl.DownloadArtifactsFileOptions{Job: new(input.JobName)},
		gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"search_recent_successful_pipelines": input.SearchRecentPipelines}),
	)
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return SingleArtifactOutput{}, toolutil.WrapErrWithHint("jobDownloadSingleArtifactByRef", err, errSingleArtifactTooLarge)
		}
		hint := hintRefFileNotFound
		if input.SearchRecentPipelines {
			hint = hintRefFileNotFoundInRecent
		}
		return SingleArtifactOutput{}, toolutil.WrapErrWithStatusHint("jobDownloadSingleArtifactByRef", err, http.StatusNotFound, hint)
	}
	return readSingleArtifactContent(reader, 0, input.ArtifactPath), nil
}

// Erase erases a CI/CD job's trace log and artifacts via the GitLab
// Jobs erase API (POST /projects/:id/jobs/:job_id/erase). The job must
// be in a finished state; this operation is destructive and requires the
// Maintainer role, or the Developer role for whoever started the job on an
// unprotected branch or tag.
func Erase(ctx context.Context, client *gitlabclient.Client, input ActionInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("jobErase: project_id is required")
	}

	if input.JobID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("jobErase", "job_id")
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	j, _, err := client.GL().Jobs.EraseJob(string(input.ProjectID), input.JobID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint("jobErase", err,
				"erasing jobs requires the Maintainer role or higher, or the Developer role for whoever started the job on an unprotected branch or tag; the job must be finished (success/failed/canceled). Erase wipes the trace log and artifacts")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("jobErase", err, http.StatusNotFound,
			hintVerifyJobID)
	}
	return capturedJob(j, captured)
}

// KeepArtifacts prevents a CI/CD job's artifacts from being deleted
// when an expiration is configured. Calls the GitLab Jobs keep API
// (POST /projects/:id/jobs/:job_id/keep_artifacts), which clears the
// expire_at and retains the artifacts indefinitely. Requires the Developer
// role or higher.
func KeepArtifacts(ctx context.Context, client *gitlabclient.Client, input ActionInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("jobKeepArtifacts: project_id is required")
	}

	if input.JobID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("jobKeepArtifacts", "job_id")
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	j, _, err := client.GL().Jobs.KeepArtifacts(string(input.ProjectID), input.JobID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint("jobKeepArtifacts", err,
				"keeping artifacts requires the Developer role or higher; "+hintProtectedRef+"; this clears the artifact's expire_at so they are retained indefinitely")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("jobKeepArtifacts", err, http.StatusNotFound,
			"verify job_id; the job must have artifacts that have not yet been expired/erased")
	}
	return capturedJob(j, captured)
}

// PlayInput defines parameters for running a manual job with optional variables.
type PlayInput struct {
	ProjectID              toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	JobID                  int64                `json:"job_id"     jsonschema:"Job ID to run,required"`
	JobVariablesAttributes []JobVariableInput   `json:"job_variables_attributes,omitempty" jsonschema:"Job variables to inject into the manual job run"`
	JobInputs              map[string]any       `json:"job_inputs,omitempty" jsonschema:"Job input parameters keyed by input name. Values may be string, number, boolean, or array of strings, matching the inputs the job declares under its own inputs keyword in .gitlab-ci.yml. A job that declares none runs and ignores them." secret:"names"`
}

// JobVariableInput represents a variable to pass when playing a job. It mirrors
// gl.JobVariableOptions (key/value/variable_type).
type JobVariableInput struct {
	Key          string `json:"key"           jsonschema:"Variable key,required"`
	Value        string `json:"value"         jsonschema:"Variable value" secret:"true"`
	VariableType string `json:"variable_type,omitempty" jsonschema:"Variable type (env_var or file, default: env_var)"`
}

// Play triggers a manual CI/CD job via the GitLab Jobs play API
// (POST /projects/:id/jobs/:job_id/play) with optional job variables.
// Only jobs defined as "manual" in .gitlab-ci.yml and that have not
// yet run can be played; use [Retry] for jobs that already finished.
func Play(ctx context.Context, client *gitlabclient.Client, input PlayInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("jobPlay: project_id is required")
	}
	if input.JobID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("jobPlay", "job_id")
	}
	// No input converts to an empty map, which the option's omitempty leaves
	// out of the request exactly as it leaves out a nil one, so a guard on the
	// length could not be observed.
	inputs, err := toolutil.BuildPipelineInputs(input.JobInputs)
	if err != nil {
		return Output{}, toolutil.WrapErrWithHint("jobPlay", err,
			"job inputs must be string, number, boolean, or array of strings")
	}
	opts := &gl.PlayJobOptions{JobInputs: inputs}
	if len(input.JobVariablesAttributes) > 0 {
		vars := make([]*gl.JobVariableOptions, len(input.JobVariablesAttributes))
		for i, v := range input.JobVariablesAttributes {
			jv := &gl.JobVariableOptions{
				Key:   new(v.Key),
				Value: new(v.Value),
			}
			if v.VariableType != "" {
				jv.VariableType = new(gl.VariableTypeValue(v.VariableType))
			}
			vars[i] = jv
		}
		opts.JobVariablesAttributes = &vars
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	j, _, err := client.GL().Jobs.PlayJob(string(input.ProjectID), input.JobID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint("jobPlay", err,
				"job is not in a playable state. Only manual jobs (rules: when: manual) that have not yet run can be played; use job.retry for finished jobs")
		}
		if toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint("jobPlay", err,
				"playing manual jobs requires Developer+ role; protected branches/environments may require Maintainer+")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("jobPlay", err, http.StatusNotFound,
			hintVerifyJobID)
	}
	return capturedJob(j, captured)
}

// DeleteArtifactsInput defines parameters for deleting artifacts from a single job.
type DeleteArtifactsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	JobID     int64                `json:"job_id"     jsonschema:"Job ID to delete artifacts from,required"`
}

// DeleteArtifacts deletes the artifacts for a specific CI/CD job via
// the GitLab Jobs artifacts API (DELETE /projects/:id/jobs/:job_id/artifacts).
// Requires Maintainer+ role and a finished job.
func DeleteArtifacts(ctx context.Context, client *gitlabclient.Client, input DeleteArtifactsInput) error {
	if input.ProjectID == "" {
		return errors.New("jobDeleteArtifacts: project_id is required")
	}
	if input.JobID <= 0 {
		return toolutil.ErrRequiredInt64("jobDeleteArtifacts", "job_id")
	}
	_, err := client.GL().Jobs.DeleteArtifacts(string(input.ProjectID), input.JobID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return toolutil.WrapErrWithHint("jobDeleteArtifacts", err,
				"deleting artifacts requires Maintainer+ role; the job must be in a finished state")
		}
		return toolutil.WrapErrWithStatusHint("jobDeleteArtifacts", err, http.StatusNotFound,
			"verify job_id; the job may have no artifacts to delete")
	}
	return nil
}

// DeleteProjectArtifactsInput defines parameters for deleting all artifacts in a project.
type DeleteProjectArtifactsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// DeleteProjectArtifacts deletes every artifact in a project via the
// GitLab Jobs artifacts API (DELETE /projects/:id/artifacts). The
// operation is irreversible and requires Maintainer+ role.
func DeleteProjectArtifacts(ctx context.Context, client *gitlabclient.Client, input DeleteProjectArtifactsInput) error {
	if input.ProjectID == "" {
		return errors.New("jobDeleteProjectArtifacts: project_id is required")
	}
	_, err := client.GL().Jobs.DeleteProjectArtifacts(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return toolutil.WrapErrWithHint("jobDeleteProjectArtifacts", err,
				"bulk-deleting all project artifacts requires Maintainer+ role. This is irreversible across all jobs in the project")
		}
		return toolutil.WrapErrWithStatusHint("jobDeleteProjectArtifacts", err, http.StatusNotFound,
			"verify the project exists with project.get")
	}
	return nil
}

// errArtifactTooLarge is the way out for an archive or report the download
// by job ID will not return, whichever ceiling stopped it: one file of the
// archive can be read on its own, and its path is one of the job's
// artifacts:paths, since no action lists the entries of an archive.
const errArtifactTooLarge = "the artifact is too large to return in one MCP response; read one file of it with job.download_single_artifact, taking its path from the job's artifacts:paths in .gitlab-ci.yml"

// errRefArtifactTooLarge is [errArtifactTooLarge] for the download by ref,
// whose caller holds a ref and a job name and no job ID: the one-file read
// that takes the same two.
const errRefArtifactTooLarge = "the artifact is too large to return in one MCP response; read one file of it with job.download_single_artifact_by_ref for the same ref and job, taking its path from the job's artifacts:paths in .gitlab-ci.yml"

// The hints of a 404 on the two reads by ref. The wider search is offered only
// to a call that did not send it. A call that did is told of the releases that
// answer 404 to the parameter itself, before looking for any job, while their
// ci_search_recent_successful_pipelines feature flag is off: 18.7 to 18.9 for
// the archive, and 18.9 for one file, whose route takes it from there.
const (
	hintRefArtifactsNotFound         = "no successful job with the given job name found on this ref with non-expired artifacts. Verify ref_name exists and the latest successful pipeline produced artifacts, or, on GitLab 18.10 or later, set search_recent_successful_pipelines to look through earlier ones"
	hintRefArtifactsNotFoundInRecent = "no job with the given job name and non-expired artifacts found in the recent successful pipelines of this ref; verify ref_name and job. GitLab 18.7 to 18.9 also answer 404 to search_recent_successful_pipelines itself unless their ci_search_recent_successful_pipelines feature flag is on: on one of those, leave it out to read the latest successful pipeline"
	hintRefFileNotFound              = "no successful job with the given name on this ref produced an artifact at artifact_path, or artifacts expired; on GitLab 18.10 or later, set search_recent_successful_pipelines to look through earlier successful pipelines of the ref as well"
	hintRefFileNotFoundInRecent      = "no job with the given name in the recent successful pipelines of this ref produced an artifact at artifact_path, or artifacts expired. GitLab 18.9 also answers 404 to search_recent_successful_pipelines itself unless its ci_search_recent_successful_pipelines feature flag is on: there, leave it out to read the latest successful pipeline"
)

// errSingleArtifactTooLarge is the way out for one file the client-wide
// response ceiling stopped before any of it was read.
const errSingleArtifactTooLarge = "the file is larger than this server reads from GitLab in one response; download it from GitLab directly (GET /projects/:id/jobs/:job_id/artifacts/*artifact_path)"

// The encodings a single artifact's content is returned in.
const (
	encodingText   = "text"
	encodingBase64 = "base64"
)

// readArtifactContent returns a job's archive, or the report file_type
// named, base64-encoded when it holds at most [maxArtifactBytes], and its
// real size with Truncated set and no content when it is larger.
//
// A prefix is never returned: the zip archive keeps its central directory at
// the end, so its first MiB cannot be opened at all, and a gzip report's
// prefix cannot be decompressed whole either. It used to be returned anyway,
// base64-encoded, as some 350k tokens a model could do nothing with. client-go
// hands the body back already read, so its size is known without counting.
func readArtifactContent(reader *bytes.Reader, jobID int64) ArtifactsOutput {
	size := int(reader.Size())
	out := ArtifactsOutput{JobID: jobID, Size: size, Truncated: size > maxArtifactBytes}
	if out.Truncated {
		return out
	}
	data := make([]byte, size)
	_, _ = reader.Read(data) // a bytes.Reader holding size bytes fills data whole
	out.Content = base64.StdEncoding.EncodeToString(data)
	return out
}

// readSingleArtifactContent returns one artifact file: as text when its
// bytes are valid UTF-8, base64-encoded otherwise, the encoding field saying
// which, so a binary file reaches the caller byte for byte. Its bytes used to
// be put into a JSON string as they were, and every invalid UTF-8 byte came
// back as U+FFFD.
//
// A file over [maxArtifactBytes] reports its real size with Truncated set.
// Text keeps its first MiB, cut back to the last whole character so that what
// it returns is still valid UTF-8, since a prefix of a log or a report is
// readable; a binary keeps nothing, since a prefix of one is not.
func readSingleArtifactContent(reader *bytes.Reader, jobID int64, path string) SingleArtifactOutput {
	size := int(reader.Size())
	out := SingleArtifactOutput{JobID: jobID, ArtifactPath: path, Size: size, Truncated: size > maxArtifactBytes}
	data := make([]byte, min(size, maxArtifactBytes))
	_, _ = reader.Read(data) // a bytes.Reader holding at least len(data) bytes fills it whole
	if out.Truncated {
		data = withoutCutRune(data)
	}
	switch {
	case utf8.Valid(data):
		out.Encoding, out.Content = encodingText, string(data)
	case !out.Truncated:
		out.Encoding, out.Content = encodingBase64, base64.StdEncoding.EncodeToString(data)
	}
	return out
}

// withoutCutRune drops the bytes of a character a byte limit cut in two
// from the end of data, at most utf8.UTFMax-1 of them: what is left of a
// multi-byte character decodes as a one-byte error rune, and a whole one
// does not.
func withoutCutRune(data []byte) []byte {
	for range utf8.UTFMax - 1 {
		if r, n := utf8.DecodeLastRune(data); r != utf8.RuneError || n != 1 {
			break
		}
		data = data[:len(data)-1]
	}
	return data
}

// ---------------------------------------------------------------------------
// Markdown formatters for new types
// ---------------------------------------------------------------------------.
