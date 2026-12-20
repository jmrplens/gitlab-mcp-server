// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package pipelines

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs the hints name, beside the ones action_specs.go
// already declares. A hint names the ID every surface resolves, so it is never
// a tool name the serving surface does not register.
const (
	actionPipelineVariables  = "pipeline.variables"
	actionPipelineTestReport = "pipeline.test_report"
	actionPipelineWait       = "pipeline.wait"
	actionJobList            = "job.list"
	actionJobTrace           = "job.trace"
)

type pipelineNotFoundOutput struct {
	Identifier string
}

func formatPipelineNotFound(out pipelineNotFoundOutput) *mcp.CallToolResult {
	return toolutil.NotFoundResult(
		"Pipeline", out.Identifier,
		"Use pipeline.list with project_id to list pipelines",
		"Verify the pipeline_id is correct for this project",
	)
}

// FormatListMarkdown renders a page of pipelines as a Markdown table: a
// collection of objects that share columns.
//
// The heading counts what the response can vouch for rather than
// Pagination.TotalItems alone, which a response may not carry (GitLab sends
// no total past 10,000 rows): "Pipelines (0)" above a table of rows was what
// a reader saw on such a page.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Pipelines) == 0 {
		return toolutil.EmptyMessage("pipelines")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Pipelines", len(out.Pipelines), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Status", "Source", "Ref", "SHA"))
	for _, p := range out.Pipelines {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink(fmt.Sprintf("#%d", p.ID), p.WebURL),
			pipelineStatusCell(p.Status),
			toolutil.EscapeMdTableCell(p.Source),
			toolutil.EscapeMdTableCell(p.Ref),
			toolutil.EscapeMdTableCell(shortSHA(p.SHA)),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionPipelineGet, "see one pipeline in full"),
		toolutil.HintAction(actionJobList, "see the jobs of a pipeline"),
	)
	return b.String()
}

// pipelineStatusCell renders a pipeline status with its glyph, and nothing
// when GitLab sent no status.
func pipelineStatusCell(status string) string {
	if strings.TrimSpace(status) == "" {
		return ""
	}
	return toolutil.PipelineStatusEmoji(status) + " " + toolutil.EscapeMdTableCell(status)
}

// shortSHA is the abbreviation a commit SHA is shown by in a table cell: its
// first eight characters, or the whole of a shorter one.
func shortSHA(sha string) string {
	return sha[:min(len(sha), 8)]
}

// FormatDetailMarkdown renders one pipeline as the card of a single object.
func FormatDetailMarkdown(p DetailOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, pipelineHeading(p))
	writePipelineDetail(c, p, "")
	c.End(pipelineDetailHints()...)
	return b.String()
}

// FormatLatestMarkdown renders the answer of pipeline.latest as the card of
// its pipeline. When the pipeline is the one the list fell back to, the head
// commit of the ref is written beside the pipeline's own and the note saying
// why after the rows, so a reader never takes it for GitLab's latest.
func FormatLatestMarkdown(out LatestOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, pipelineHeading(out.DetailOutput))
	writePipelineDetail(c, out.DetailOutput, out.HeadSHA)
	// The note is one of this server's two sentences, and a field of the
	// output all the same, so it is escaped as any value is: either sentence
	// renders unchanged, and a value the type is filled with otherwise cannot
	// reach the page as a tag or a link.
	c.Note(toolutil.EscapeMdTableCell(out.FallbackNote))
	c.End(pipelineDetailHints()...)
	return b.String()
}

// pipelineDetailHints are the next steps every card of one pipeline closes
// with.
func pipelineDetailHints() []string {
	return []string{
		toolutil.HintAction(actionJobList, "see the jobs of this pipeline"),
		toolutil.HintAction(actionPipelineVariables, "see the variables it ran with"),
		toolutil.HintAction(actionPipelineTestReport, "see its test results"),
	}
}

// pipelineHeading composes the card's heading: the status as a glyph, the
// pipeline's ID and status, and the archived marker an archived pipeline
// carries. Without that marker a reader cannot tell an archived pipeline from
// a live one, and an archived pipeline can neither be retried nor cancelled.
func pipelineHeading(p DetailOutput) string {
	heading := fmt.Sprintf("%s Pipeline #%d: %s", toolutil.PipelineStatusEmoji(p.Status), p.ID, p.Status)
	if p.Archived {
		heading += " " + toolutil.EmojiArchived
	}
	return heading
}

// writePipelineDetail writes the pipeline's own rows onto the card it is
// given, so the wait result can show the same fields under its own H3 instead
// of embedding a second H2 and a second guidance section. headSHA is the
// commit at the head of the ref when it is not the pipeline's, written beside
// the pipeline's own, and nothing when it is empty.
func writePipelineDetail(c *toolutil.Card, p DetailOutput, headSHA string) {
	c.Int("IID", p.IID)
	c.Field("Source", p.Source)
	// A ref is not an identifier: git check-ref-format permits '|', '<' and
	// '>', so a pushable branch could end this row or open a tag in it.
	c.Field("Ref", p.Ref)
	c.Bool("Tag", p.Tag)
	c.Code("SHA", p.SHA)
	c.Code("Head SHA", headSHA)
	c.Code("Before SHA", p.BeforeSHA)
	// The pipeline name comes from workflow:name in .gitlab-ci.yml, which is
	// free text and interpolates CI variables besides.
	c.Field("Name", p.Name)
	c.Field("Detailed Status", detailedStatusLabel(p))
	c.Flag(toolutil.EmojiArchived, "Archived", p.Archived)
	// A pipeline that has not run has no duration and no queue time: GitLab
	// sends null for both, and the rows are left out rather than read as 0s.
	if p.Duration != nil {
		c.Field("Duration", fmt.Sprintf("%ds", *p.Duration))
	}
	if p.QueuedDuration != nil {
		c.Field("Queued", fmt.Sprintf("%ds", *p.QueuedDuration))
	}
	if p.Coverage != "" {
		c.Field("Coverage", p.Coverage+"%")
	}
	// GitLab quotes the user's own CI file back in this message, job and stage
	// names included, and a Psych parse error carries "(<unknown>)".
	c.Text("YAML Errors", p.YamlErrors)
	if p.User != nil {
		c.Markdown("User", toolutil.MdUserLink(p.User.Username, p.User.WebURL))
	}
	c.Time("Created", p.CreatedAt)
	c.Time("Started", p.StartedAt)
	c.Time("Finished", p.FinishedAt)
	c.URL(p.WebURL)
}

// detailedStatusLabel is the human label GitLab computes for a pipeline's
// status, shown only when it says more than the status word already on the
// card: GitLab sends "passed" for a successful pipeline and "failed (allowed
// to fail)" for one whose only failures were allowed, which the bare status
// cannot express.
func detailedStatusLabel(p DetailOutput) string {
	if p.DetailedStatus == nil {
		return ""
	}
	label := strings.TrimSpace(p.DetailedStatus.Label)
	if label == "" || strings.EqualFold(label, p.Status) {
		return ""
	}
	return label
}

// FormatVariablesMarkdown renders a pipeline's variables as a Markdown table.
func FormatVariablesMarkdown(out VariablesOutput) string {
	if len(out.Variables) == 0 {
		return toolutil.EmptyMessage("pipeline variables")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Pipeline Variables", len(out.Variables), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("Key", "Value", "Type", "Raw"))
	for _, v := range out.Variables {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(v.Key),
			toolutil.EscapeMdTableCell(v.Value),
			toolutil.EscapeMdTableCell(v.VariableType),
			toolutil.BoolEmoji(v.Raw),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionPipelineGet, "see the pipeline these variables ran"),
	)
	return b.String()
}

// What the Markdown of one test report shows of its cases: the failed and
// errored ones only, since the passed and skipped ones are in the structured
// test_cases and a model reading the text wants to know what broke. The two
// bound the failure output to the 100 KiB one job trace read returns; the
// name, classname and file each case adds, the name twice, are already cut
// to [maxTestCaseFieldBytes], so the whole list stays within about 200 KiB.
const (
	// maxMarkdownFailingCases is the most failed or errored cases the
	// Markdown lists.
	maxMarkdownFailingCases = 50
	// maxMarkdownCaseOutputBytes is the head of one case's output the
	// Markdown shows, 2 KiB.
	maxMarkdownCaseOutputBytes = 2 << 10
)

// FormatTestReportMarkdown renders a pipeline's test report as the card of one
// object: the totals as rows, the suites as the nested collection they are,
// then the failed and errored cases with the head of each one's output in a
// fence sized to it, since the output is the test run's own text.
func FormatTestReportMarkdown(out TestReportOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Pipeline Test Report")
	writeTestReportTotals(c, out.TotalCount, out.TotalTime, out.SuccessCount, out.FailedCount, out.SkippedCount, out.ErrorCount)
	writeTestSuites(c, testSuiteOutputs(out.TestSuites))
	writeFailingTestCases(c, out.TestSuites)
	c.End(
		toolutil.HintAction(actionJobList, "see the jobs these suites ran in"),
		toolutil.HintAction(actionJobTrace, "read a failing job's log, up to its last 100 KB"),
	)
	return b.String()
}

// FormatTestReportSummaryMarkdown renders a pipeline's test report summary as
// the card of one object.
func FormatTestReportSummaryMarkdown(out TestReportSummaryOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Pipeline Test Report Summary")
	t := out.Total
	writeTestReportTotals(c, t.Count, t.Time, t.Success, t.Failed, t.Skipped, t.Error)
	if t.SuiteError != nil {
		c.Field("Suite error", *t.SuiteError)
	}
	writeTestSuites(c, testSuiteSummaryOutputs(out.TestSuites))
	c.End(
		toolutil.HintAction(actionPipelineTestReport, "see each suite's test cases and the output of the failing ones"),
		toolutil.HintAction(actionJobList, "investigate failures job by job"),
	)
	return b.String()
}

type testSuiteMarkdown struct {
	Name         string
	TotalTime    float64
	TotalCount   int64
	SuccessCount int64
	FailedCount  int64
	SkippedCount int64
	ErrorCount   int64
	SuiteError   *string
}

// writeTestReportTotals writes one row per count. The four counts used to
// share a line separated by pipes, which is a table row anywhere a renderer
// looks for one and four values a reader has to parse out of one item.
func writeTestReportTotals(c *toolutil.Card, totalCount int64, totalTime float64, successCount, failedCount, skippedCount, errorCount int64) {
	c.Int("Total", totalCount)
	c.Field("Time", fmt.Sprintf("%.2fs", totalTime))
	c.Int("Passed", successCount)
	c.Int("Failed", failedCount)
	c.Int("Skipped", skippedCount)
	c.Int("Errors", errorCount)
}

// suiteNotParsed is what a suite's count cells read when GitLab could not
// parse its JUnit report: GitLab sends every count as 0 then, which would
// read as a suite that ran no test.
const suiteNotParsed = "not parsed"

// writeTestSuites writes the suites as the nested collection of a card, and
// the reason of each suite GitLab could not parse as a second one.
func writeTestSuites(c *toolutil.Card, suites []testSuiteMarkdown) {
	if len(suites) == 0 {
		return
	}
	table := c.Table("Test Suites", "Suite", "Total", "Passed", "Failed", "Skipped", "Errors", "Time")
	var unparsed []testSuiteMarkdown
	for _, suite := range suites {
		if suite.SuiteError != nil {
			unparsed = append(unparsed, suite)
			table.Row(toolutil.EscapeMdTableCell(suite.Name), suiteNotParsed, "", "", "", "", "")
			continue
		}
		table.Row(
			toolutil.EscapeMdTableCell(suite.Name),
			strconv.FormatInt(suite.TotalCount, 10),
			strconv.FormatInt(suite.SuccessCount, 10),
			strconv.FormatInt(suite.FailedCount, 10),
			strconv.FormatInt(suite.SkippedCount, 10),
			strconv.FormatInt(suite.ErrorCount, 10),
			fmt.Sprintf("%.2fs", suite.TotalTime),
		)
	}
	if len(unparsed) == 0 {
		return
	}
	errs := c.Table("Suite Errors", "Suite", "Error")
	for _, suite := range unparsed {
		errs.Row(toolutil.EscapeMdTableCell(suite.Name), toolutil.EscapeMdTableCell(*suite.SuiteError))
	}
}

// failingTestCase is one failed or errored case the Markdown lists, with the
// suite it belongs to.
type failingTestCase struct {
	suite string
	tc    TestCaseOutput
}

// writeFailingTestCases lists the report's failed and errored cases, at most
// [maxMarkdownFailingCases], as a table, then the head of each one's output
// under a heading naming it, in a fence sized to the output so that a fence
// inside the test's text cannot close it. A note says when the list, an
// output or the structured test_cases leave cases out.
func writeFailingTestCases(c *toolutil.Card, suites []TestSuiteOutput) {
	var failing []failingTestCase
	var reported, omitted int64
	for _, suite := range suites {
		reported += suite.FailedCount + suite.ErrorCount
		omitted += int64(suite.TestCasesOmitted)
		for _, tc := range suite.TestCases {
			if tc.Status == testCaseStatusFailed || tc.Status == testCaseStatusError {
				failing = append(failing, failingTestCase{suite: suite.Name, tc: tc})
			}
		}
	}
	shown := failing[:min(len(failing), maxMarkdownFailingCases)]
	if len(shown) > 0 {
		table := c.Table("Failing Test Cases", "Suite", "Status", "Name", "Classname", "File", "Time")
		for _, f := range shown {
			table.Row(
				toolutil.EscapeMdTableCell(f.suite),
				toolutil.EscapeMdTableCell(f.tc.Status),
				toolutil.EscapeMdTableCell(f.tc.Name),
				toolutil.EscapeMdTableCell(f.tc.Classname),
				toolutil.CellOr(f.tc.File, "-"),
				fmt.Sprintf("%.2fs", f.tc.ExecutionTime),
			)
		}
		cut := false
		for _, f := range shown {
			body, truncated := failureOutputText(f.tc)
			cut = cut || truncated
			c.Fence(f.suite+" › "+f.tc.Name, "text", body)
		}
		if cut {
			c.Note(fmt.Sprintf("Each output above is at most its first %d KiB; system_output in test_cases carries up to %d KiB of it.", maxMarkdownCaseOutputBytes>>10, maxTestCaseOutputBytes>>10))
		}
	}
	if int64(len(shown)) < reported {
		c.Note(fmt.Sprintf("%d of the report's %d failed or errored cases are listed.", len(shown), reported))
	}
	if omitted > 0 {
		c.Note(fmt.Sprintf("test_cases leaves out %d cases GitLab sent, each suite's last ones (passed and skipped first, failed or errored ones too when a suite has more of them than the bounds): it carries at most %d cases per suite and %d per report.", omitted, maxSuiteTestCases, maxReportTestCases))
	}
}

// failureOutputText is the head of a failing case's output the Markdown
// shows, and whether it was cut here or before. A null output has nothing to
// cut: boundedSystemOutput never leaves one marked truncated.
func failureOutputText(tc TestCaseOutput) (string, bool) {
	var text string
	switch v := tc.SystemOutput.(type) {
	case nil:
		return "", false
	case string:
		text = v
	default:
		text = jsonText(v)
	}
	head := textHead(text, maxMarkdownCaseOutputBytes)
	return head, tc.SystemOutputTruncated || len(head) < len(text)
}

func testSuiteOutputs(suites []TestSuiteOutput) []testSuiteMarkdown {
	out := make([]testSuiteMarkdown, 0, len(suites))
	for _, suite := range suites {
		out = append(out, testSuiteMarkdown{
			Name:         suite.Name,
			TotalTime:    suite.TotalTime,
			TotalCount:   suite.TotalCount,
			SuccessCount: suite.SuccessCount,
			FailedCount:  suite.FailedCount,
			SkippedCount: suite.SkippedCount,
			ErrorCount:   suite.ErrorCount,
			SuiteError:   suite.SuiteError,
		})
	}
	return out
}

func testSuiteSummaryOutputs(suites []TestSuiteSummaryOutput) []testSuiteMarkdown {
	out := make([]testSuiteMarkdown, 0, len(suites))
	for _, suite := range suites {
		out = append(out, testSuiteMarkdown{
			Name:         suite.Name,
			TotalTime:    suite.TotalTime,
			TotalCount:   suite.TotalCount,
			SuccessCount: suite.SuccessCount,
			FailedCount:  suite.FailedCount,
			SkippedCount: suite.SkippedCount,
			ErrorCount:   suite.ErrorCount,
			SuiteError:   suite.SuiteError,
		})
	}
	return out
}

// FormatWaitMarkdown renders the wait result as the card of the pipeline that
// was waited for: the wait's own rows, then the pipeline's fields under one
// H3, and one guidance section at the end.
//
// The pipeline used to be embedded by calling [FormatDetailMarkdown], which
// wrote a second H2 under the H3 and a guidance section in the middle of the
// response, where ExtractHints never looked.
func FormatWaitMarkdown(out WaitOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, waitHeading(out))
	// The poller writes this duration itself, with time.Duration.String over
	// time.Since, so it is the server's own text rather than GitLab's.
	c.Field("Waited", out.WaitedFor)
	c.Int("Polls", int64(out.PollCount))
	c.Field("Final Status", out.FinalStatus)
	c.Warn("Timed Out", out.TimedOut)
	writePipelineDetail(c.Section("Pipeline Details"), out.Pipeline, "")
	c.End(waitHints(out)...)
	return b.String()
}

// waitHeading names the outcome: the timer glyph and the status still running
// when the wait gave up, and the pipeline's own status glyph otherwise.
func waitHeading(out WaitOutput) string {
	if out.TimedOut {
		return fmt.Sprintf("⏰ Pipeline #%d: Timed Out (current: %s)", out.Pipeline.ID, out.Pipeline.Status)
	}
	return fmt.Sprintf("%s Pipeline #%d: %s", toolutil.PipelineStatusEmoji(out.FinalStatus), out.Pipeline.ID, out.FinalStatus)
}

// waitHints names what a caller can do next with the outcome the wait
// reached, and nothing when the pipeline simply succeeded.
//
// It is written as two ifs rather than a switch because a case expression
// carries no statement counter of its own, so a mutation tool counts it as
// never covered and leaves its mutant unrun however well the tests hold it.
func waitHints(out WaitOutput) []string {
	if out.TimedOut {
		return []string{
			toolutil.HintAction(actionPipelineWait, "keep waiting for this pipeline"),
			toolutil.HintAction(actionPipelineCancel, "abort it instead"),
		}
	}
	if out.FinalStatus == "failed" {
		return []string{
			toolutil.HintAction(actionJobList, "find the jobs that failed"),
			toolutil.HintAction(actionPipelineRetry, "retry the failed jobs"),
		}
	}
	return nil
}

func formatWaitResult(out WaitOutput) *mcp.CallToolResult {
	result := toolutil.ToolResultAnnotated(FormatWaitMarkdown(out), toolutil.ContentDetail)
	if out.TimedOut {
		result.IsError = true
	}
	return result
}

func init() {
	toolutil.RegisterMarkdownResult(formatPipelineNotFound)
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatListMineMarkdown)
	toolutil.RegisterMarkdown(FormatListWithUserMarkdown)
	toolutil.RegisterMarkdown(FormatDetailMarkdown)
	toolutil.RegisterMarkdown(FormatLatestMarkdown)
	toolutil.RegisterMarkdown(FormatVariablesMarkdown)
	toolutil.RegisterMarkdown(FormatTestReportMarkdown)
	toolutil.RegisterMarkdown(FormatTestReportSummaryMarkdown)
	toolutil.RegisterMarkdownResult(formatWaitResult)
}
