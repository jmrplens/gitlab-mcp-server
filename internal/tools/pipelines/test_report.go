// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package pipelines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// What one read of a pipeline's test report carries. GitLab sends every case
// of every suite, passing ones with their system-out, so a report of a large
// suite runs to megabytes of text a model pays for and mostly does not need.
// GitLab orders each suite's cases errored, failed, passed and skipped, the
// slowest first within each, so a prefix of a suite keeps its failures; the
// bounds below keep such a prefix and count what they leave out.
const (
	// maxSuiteTestCases is the most cases one suite publishes.
	maxSuiteTestCases = 100
	// maxReportTestCases is the most cases the whole report publishes,
	// shared out among the suites errored and failed cases first.
	maxReportTestCases = 250
	// maxTestCaseOutputBytes is the head of one case's system_output that
	// is published, 4 KiB: GitLab writes the failure or error text first,
	// then the system-out and the system-err, so the head is the part that
	// says why the case failed. With [maxReportTestCases] it bounds the
	// output of the cases to about the megabyte one artifact read returns.
	// A stack_trace is cut to the same head, should a parser ever fill it.
	maxTestCaseOutputBytes = 4 << 10
	// maxTestCaseFieldBytes is the head of a case's name, classname and
	// file that is published, 512 bytes, and the longest attachment_url:
	// GitLab's JUnit parser copies each from the uploaded file without a
	// limit, and a self-managed instance accepts a JUnit artifact of any
	// size by default. An attachment_url over it is left out, since the
	// head of an address leads somewhere else. With the two bounds above,
	// one case publishes at most about 10 KiB of GitLab's text and the
	// report about 2.5 MiB, the stack traces' share of it null today.
	maxTestCaseFieldBytes = 512
	// maxSuiteErrorBytes is the head of a suite_error that is published,
	// 1 KiB. GitLab builds it from the parse error of a job's JUnit file,
	// which can quote the content that broke the parser, so it is as
	// unbounded as the file; the head names the error. A suite's name, the
	// job's name GitLab copies from the pipeline's configuration, is cut to
	// [maxTestCaseFieldBytes] like a case's.
	maxSuiteErrorBytes = 1 << 10
)

// The statuses GitLab gives a test case (Gitlab::Ci::Reports::TestCase) that
// mark it as failing, and that the bounds keep ahead of the rest.
const (
	testCaseStatusFailed = "failed"
	testCaseStatusError  = "error"
)

// TestCaseOutput is one test case of a suite, as TestCaseEntity presents it.
type TestCaseOutput struct {
	Status        string  `json:"status"`
	Name          string  `json:"name"`
	Classname     string  `json:"classname"`
	File          string  `json:"file"`
	ExecutionTime float64 `json:"execution_time"`
	// SystemOutput is a string for every case but a skipped one, whose
	// <skipped> element GitLab parses and sends as it is: absent, text, or
	// an object of its attributes.
	SystemOutput          any                   `json:"system_output" jsonschema:"For a failed or errored case the failure or error text followed by its system-out and system-err, for a passed one its system-out, and for a skipped one the skipped element as GitLab parsed it: null, a string, or an object of its attributes"`
	SystemOutputTruncated bool                  `json:"system_output_truncated,omitempty" jsonschema:"Set when system_output is only the head of what GitLab sent. An object too long to publish is then its JSON text, cut"`
	StackTrace            *string               `json:"stack_trace"`
	RecentFailures        *RecentFailuresOutput `json:"recent_failures"`
	AttachmentURL         string                `json:"attachment_url,omitempty"`
	FieldsTruncated       bool                  `json:"fields_truncated,omitempty" jsonschema:"Set when name, classname, file or stack_trace is only the head of what GitLab sent, or attachment_url was too long to publish and is left out"`
}

// RecentFailuresOutput mirrors gl.RecentFailures: how often the case failed
// recently on the project's default branch.
type RecentFailuresOutput struct {
	Count      int64  `json:"count"`
	BaseBranch string `json:"base_branch"`
}

// TestSuiteOutput represents a test suite within a test report.
type TestSuiteOutput struct {
	Name             string           `json:"name"`
	TotalTime        float64          `json:"total_time"`
	TotalCount       int64            `json:"total_count"`
	SuccessCount     int64            `json:"success_count"`
	FailedCount      int64            `json:"failed_count"`
	SkippedCount     int64            `json:"skipped_count"`
	ErrorCount       int64            `json:"error_count"`
	SuiteError       *string          `json:"suite_error" jsonschema:"Why GitLab could not parse a JUnit report of the suite. Every count then reads 0 and test_cases is empty"`
	FieldsTruncated  bool             `json:"fields_truncated,omitempty" jsonschema:"Set when name or suite_error is only the head of what GitLab sent"`
	TestCases        []TestCaseOutput `json:"test_cases"`
	TestCasesOmitted int              `json:"test_cases_omitted,omitempty" jsonschema:"How many of the suite's cases GitLab sent that test_cases leaves out, from its end as GitLab ordered it, errored and failed first: the passed and skipped ones go first, and failed or errored ones only when the suite has more of them than the per-suite or per-report bound"`
}

// boundedSuiteFields returns a suite's name and suite_error within
// [maxTestCaseFieldBytes] and [maxSuiteErrorBytes], and whether either was
// cut.
func boundedSuiteFields(name string, suiteError *string) (boundedName string, boundedError *string, truncated bool) {
	boundedName = textHead(name, maxTestCaseFieldBytes)
	truncated = len(boundedName) < len(name)
	if suiteError == nil {
		return boundedName, nil, truncated
	}
	head := textHead(*suiteError, maxSuiteErrorBytes)
	return boundedName, &head, truncated || len(head) < len(*suiteError)
}

// TestReportOutput represents a pipeline test report.
type TestReportOutput struct {
	toolutil.HintableOutput
	TotalTime    float64           `json:"total_time"`
	TotalCount   int64             `json:"total_count"`
	SuccessCount int64             `json:"success_count"`
	FailedCount  int64             `json:"failed_count"`
	SkippedCount int64             `json:"skipped_count"`
	ErrorCount   int64             `json:"error_count"`
	TestSuites   []TestSuiteOutput `json:"test_suites"`
}

// capturedTestReport reads off the captured report the one key client-go's
// PipelineTestSuites does not model: each suite's suite_error, in the order
// GitLab sends the suites.
type capturedTestReport struct {
	TestSuites []capturedTestSuite `json:"test_suites"`
}

// capturedTestSuite is one suite of a [capturedTestReport].
type capturedTestSuite struct {
	SuiteError *string `json:"suite_error"`
}

// suiteErrorAt is the suite_error of the i-th suite the capture read, nil
// past its end. The capture decodes the bytes the SDK decoded, so both hold
// the same suites.
func (c capturedTestReport) suiteErrorAt(i int) *string {
	if i >= len(c.TestSuites) {
		return nil
	}
	return c.TestSuites[i].SuiteError
}

// GetTestReport retrieves the test report for a specific pipeline: its
// totals and, per suite, its counts, the suite_error GitLab reports for a
// JUnit file it could not parse, and its test cases within the bounds above.
func GetTestReport(ctx context.Context, client *gitlabclient.Client, input GetInput) (TestReportOutput, error) {
	if err := ctx.Err(); err != nil {
		return TestReportOutput{}, err
	}
	if input.ProjectID == "" {
		return TestReportOutput{}, errors.New("pipelineGetTestReport: project_id is required")
	}
	if input.PipelineID <= 0 {
		return TestReportOutput{}, toolutil.ErrRequiredInt64("pipelineGetTestReport", "pipeline_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	report, _, err := client.GL().Pipelines.GetPipelineTestReport(string(input.ProjectID), input.PipelineID, gl.WithContext(ctx))
	if err != nil {
		return TestReportOutput{}, toolutil.WrapErrWithStatusHint("pipelineGetTestReport", err, http.StatusNotFound,
			"verify pipeline_id with pipeline.list. Test reports require at least one job that uploaded a JUnit-format artifact")
	}
	var extra capturedTestReport
	if err = captured.Decode(&extra); err != nil {
		return TestReportOutput{}, toolutil.WrapErr("pipelineGetTestReport", err)
	}
	cases := make([][]*gl.PipelineTestCases, len(report.TestSuites))
	for i, s := range report.TestSuites {
		if s != nil {
			cases[i] = presentTestCases(s.TestCases)
		}
	}
	keep := keptTestCases(cases)
	suites := make([]TestSuiteOutput, len(report.TestSuites))
	for i, s := range report.TestSuites {
		if s == nil {
			s = &gl.PipelineTestSuites{}
		}
		name, suiteError, truncated := boundedSuiteFields(s.Name, extra.suiteErrorAt(i))
		suites[i] = TestSuiteOutput{
			Name:             name,
			TotalTime:        s.TotalTime,
			TotalCount:       s.TotalCount,
			SuccessCount:     s.SuccessCount,
			FailedCount:      s.FailedCount,
			SkippedCount:     s.SkippedCount,
			ErrorCount:       s.ErrorCount,
			SuiteError:       suiteError,
			FieldsTruncated:  truncated,
			TestCases:        testCaseOutputs(cases[i][:keep[i]]),
			TestCasesOmitted: len(cases[i]) - keep[i],
		}
	}
	return TestReportOutput{
		TotalTime:    report.TotalTime,
		TotalCount:   report.TotalCount,
		SuccessCount: report.SuccessCount,
		FailedCount:  report.FailedCount,
		SkippedCount: report.SkippedCount,
		ErrorCount:   report.ErrorCount,
		TestSuites:   suites,
	}, nil
}

// presentTestCases is a suite's cases without the null entries GitLab's
// array could hold, which carry nothing to publish: neither the bounds nor
// test_cases_omitted count them, so a null never takes a slot a failure
// needs, nor stops the failing prefix early, nor reads as a case left out.
func presentTestCases(cases []*gl.PipelineTestCases) []*gl.PipelineTestCases {
	present := make([]*gl.PipelineTestCases, 0, len(cases))
	for _, c := range cases {
		if c != nil {
			present = append(present, c)
		}
	}
	return present
}

// keptTestCases says how many cases of each suite the report publishes,
// always a prefix of the suite's present cases as GitLab ordered them. Each
// suite may publish [maxSuiteTestCases] and the report [maxReportTestCases];
// the report's share goes first to every suite's leading errored and failed
// cases, and only what is left to the passed and skipped ones, so a failure
// in a later suite is never dropped for a passing case in an earlier one.
func keptTestCases(suites [][]*gl.PipelineTestCases) []int {
	keep := make([]int, len(suites))
	budget := maxReportTestCases
	for i, cases := range suites {
		n := min(failingPrefix(cases), maxSuiteTestCases, budget)
		keep[i] = n
		budget -= n
	}
	for i, cases := range suites {
		n := min(min(len(cases), maxSuiteTestCases)-keep[i], budget)
		keep[i] += n
		budget -= n
	}
	return keep
}

// failingPrefix counts the errored and failed cases a suite's present cases
// lead with.
func failingPrefix(cases []*gl.PipelineTestCases) int {
	for i, c := range cases {
		if c.Status != testCaseStatusError && c.Status != testCaseStatusFailed {
			return i
		}
	}
	return len(cases)
}

// testCaseOutputs converts the present cases a suite publishes, each
// system_output and stack_trace bounded to [maxTestCaseOutputBytes] and each
// name, classname, file and attachment_url to [maxTestCaseFieldBytes].
func testCaseOutputs(cases []*gl.PipelineTestCases) []TestCaseOutput {
	out := make([]TestCaseOutput, 0, len(cases))
	for _, c := range cases {
		output, truncated := boundedSystemOutput(c.SystemOutput)
		tc := TestCaseOutput{
			Status:                c.Status,
			Name:                  textHead(c.Name, maxTestCaseFieldBytes),
			Classname:             textHead(c.Classname, maxTestCaseFieldBytes),
			File:                  textHead(c.File, maxTestCaseFieldBytes),
			ExecutionTime:         c.ExecutionTime,
			SystemOutput:          output,
			SystemOutputTruncated: truncated,
		}
		if len(c.AttachmentURL) <= maxTestCaseFieldBytes {
			tc.AttachmentURL = c.AttachmentURL
		}
		// GitLab sends null where no parser set a stack trace, which is
		// every case today; client-go reads it as "".
		if c.StackTrace != "" {
			tc.StackTrace = new(textHead(c.StackTrace, maxTestCaseOutputBytes))
		}
		tc.FieldsTruncated = len(tc.Name) < len(c.Name) || len(tc.Classname) < len(c.Classname) ||
			len(tc.File) < len(c.File) || len(tc.AttachmentURL) < len(c.AttachmentURL) ||
			len(c.StackTrace) > maxTestCaseOutputBytes
		if c.RecentFailures != nil {
			tc.RecentFailures = &RecentFailuresOutput{Count: c.RecentFailures.Count, BaseBranch: c.RecentFailures.BaseBranch}
		}
		out = append(out, tc)
	}
	return out
}

// boundedSystemOutput returns a case's system_output within
// [maxTestCaseOutputBytes], and whether it was cut. A string keeps its head;
// a value GitLab parsed into an object keeps its shape when it fits, and is
// otherwise published as the head of its JSON text.
func boundedSystemOutput(v any) (any, bool) {
	if s, ok := v.(string); ok {
		if len(s) <= maxTestCaseOutputBytes {
			return s, false
		}
		return textHead(s, maxTestCaseOutputBytes), true
	}
	if v == nil {
		return nil, false
	}
	text := jsonText(v)
	if len(text) <= maxTestCaseOutputBytes {
		return v, false
	}
	return textHead(text, maxTestCaseOutputBytes), true
}

// jsonText is v as JSON text, or as fmt prints it when it does not marshal,
// which a value json.Unmarshal produced always does.
func jsonText(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(raw)
}

// textHead returns the longest prefix of s that holds at most limit bytes
// and ends on a whole rune.
func textHead(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	end := limit
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

// TestReportTotalOutput is a summary's total, as GitLab sends it.
type TestReportTotalOutput struct {
	Time       float64 `json:"time"`
	Count      int64   `json:"count"`
	Success    int64   `json:"success"`
	Failed     int64   `json:"failed"`
	Skipped    int64   `json:"skipped"`
	Error      int64   `json:"error"`
	SuiteError *string `json:"suite_error" jsonschema:"Why GitLab could not parse a JUnit report of the pipeline, when one failed to parse"`
	// SuiteErrorTruncated is set when SuiteError is only the head of what
	// GitLab sent.
	SuiteErrorTruncated bool `json:"suite_error_truncated,omitempty" jsonschema:"Set when suite_error is only the head of what GitLab sent"`
}

// TestReportSummaryOutput represents a pipeline test report summary.
type TestReportSummaryOutput struct {
	toolutil.HintableOutput
	Total      TestReportTotalOutput    `json:"total"`
	TestSuites []TestSuiteSummaryOutput `json:"test_suites"`
}

// TestSuiteSummaryOutput represents a test suite summary.
type TestSuiteSummaryOutput struct {
	Name         string  `json:"name"`
	TotalTime    float64 `json:"total_time"`
	TotalCount   int64   `json:"total_count"`
	SuccessCount int64   `json:"success_count"`
	FailedCount  int64   `json:"failed_count"`
	SkippedCount int64   `json:"skipped_count"`
	ErrorCount   int64   `json:"error_count"`
	BuildIDs     []int64 `json:"build_ids"`
	SuiteError   *string `json:"suite_error" jsonschema:"Why GitLab could not parse a JUnit report of the suite. Every count then reads 0"`
	// FieldsTruncated is set when Name or SuiteError is only the head of
	// what GitLab sent.
	FieldsTruncated bool `json:"fields_truncated,omitempty" jsonschema:"Set when name or suite_error is only the head of what GitLab sent"`
}

// GetTestReportSummary retrieves the test report summary for a specific pipeline.
func GetTestReportSummary(ctx context.Context, client *gitlabclient.Client, input GetInput) (TestReportSummaryOutput, error) {
	if err := ctx.Err(); err != nil {
		return TestReportSummaryOutput{}, err
	}
	if input.ProjectID == "" {
		return TestReportSummaryOutput{}, errors.New("pipelineGetTestReportSummary: project_id is required")
	}
	if input.PipelineID <= 0 {
		return TestReportSummaryOutput{}, toolutil.ErrRequiredInt64("pipelineGetTestReportSummary", "pipeline_id")
	}
	summary, _, err := client.GL().Pipelines.GetPipelineTestReportSummary(string(input.ProjectID), input.PipelineID, gl.WithContext(ctx))
	if err != nil {
		return TestReportSummaryOutput{}, toolutil.WrapErrWithStatusHint("pipelineGetTestReportSummary", err, http.StatusNotFound,
			"verify pipeline_id with pipeline.list. Test report summary requires JUnit artifacts uploaded by pipeline jobs")
	}
	suites := make([]TestSuiteSummaryOutput, len(summary.TestSuites))
	for i, s := range summary.TestSuites {
		name, suiteError, truncated := boundedSuiteFields(s.Name, s.SuiteError)
		suites[i] = TestSuiteSummaryOutput{
			Name:            name,
			TotalTime:       s.TotalTime,
			TotalCount:      s.TotalCount,
			SuccessCount:    s.SuccessCount,
			FailedCount:     s.FailedCount,
			SkippedCount:    s.SkippedCount,
			ErrorCount:      s.ErrorCount,
			BuildIDs:        s.BuildIDs,
			SuiteError:      suiteError,
			FieldsTruncated: truncated,
		}
	}
	_, totalError, totalTruncated := boundedSuiteFields("", summary.Total.SuiteError)
	return TestReportSummaryOutput{
		Total: TestReportTotalOutput{
			Time:                summary.Total.Time,
			Count:               summary.Total.Count,
			Success:             summary.Total.Success,
			Failed:              summary.Total.Failed,
			Skipped:             summary.Total.Skipped,
			Error:               summary.Total.Error,
			SuiteError:          totalError,
			SuiteErrorTruncated: totalTruncated,
		},
		TestSuites: suites,
	}, nil
}
