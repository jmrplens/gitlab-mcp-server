// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// pipelines_test.go covers the creation of a pipeline through the server,
// which the old suite made only to build the pipeline its vulnerability
// scenario stood on, and a pipeline that ran nothing, read without the
// durations GitLab did not measure. The created pipeline is waited for, so
// it never contends with the next test's for the one runner the Docker
// stack registers.

package common

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/jobs"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/pipelines"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestPipeline_Create_RunsOnTheDefaultBranch creates a pipeline on every
// surface in a shared project carrying the e2e CI configuration, reads the
// ref and the commit off the answer, and waits for it to finish.
//
// Replaces: TestMeta_VulnerabilityLifecycle
func TestPipeline_Create_RunsOnTheDefaultBranch(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedRunner), harness.Locks(harness.LockRunner))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		project := fixture.NewProject(e, fixture.WithNamePrefix("pipecreate"))
		fixture.CIFile(e, project)
		return project
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)

		created := harness.Do[pipelines.DetailOutput](s, actionPipelineCreate, map[string]any{"project_id": project.IDParam(), "ref": project.DefaultBranch})
		if created.ID == 0 || created.Ref != project.DefaultBranch || created.SHA == "" {
			e.T.Fatalf("pipeline create answered %+v, want a pipeline on %q with an ID and a commit", created, project.DefaultBranch)
		}
		e.T.Logf("pipeline %d ended in %q", created.ID, fixture.WaitForPipeline(e, project, created.ID, 0))
	})
}

// junitCIYAML has two jobs that pass and upload a JUnit report each. One
// writes a suite with an errored, a failed, a passed and a skipped case,
// the skipped one carrying only a message attribute, which GitLab parses
// into an object; the other writes a file that is not XML, which GitLab
// reports as that suite's suite_error with every count at 0.
const junitCIYAML = `junit-cases:
  stage: test
  script:
    - |
      cat > report.xml <<'EOF'
      <?xml version="1.0" encoding="UTF-8"?>
      <testsuites>
        <testsuite name="e2e" tests="4" failures="1" errors="1" skipped="1">
          <testcase classname="e2e.Report" name="passes" time="0.1"></testcase>
          <testcase classname="e2e.Report" name="skips" time="0"><skipped message="not on this runner"/></testcase>
          <testcase classname="e2e.Report" name="fails" time="0.2"><failure message="mismatch">expected 1, got 2</failure></testcase>
          <testcase classname="e2e.Report" name="errors" time="0.3"><error message="boom">panic: boom</error></testcase>
        </testsuite>
      </testsuites>
      EOF
  artifacts:
    when: always
    reports:
      junit: report.xml
  tags: []

junit-broken:
  stage: test
  script:
    - echo "not xml" > broken.xml
  artifacts:
    when: always
    reports:
      junit: broken.xml
  tags: []
`

// The suites junitCIYAML's jobs report, which GitLab names after the jobs.
const (
	junitCasesSuite  = "junit-cases"
	junitBrokenSuite = "junit-broken"
)

// TestPipeline_TestReport_PublishesCasesAndSuiteErrors runs a pipeline whose
// jobs upload a JUnit report with a case of every status and one that does
// not parse, and reads both test reports on every surface. The report lists
// the cases in GitLab's order, errored and failed first whatever order the
// file wrote them in, with the failure text and the skipped case's parsed
// element, and names the suite it could not parse with its reason and no
// case; the summary publishes total as GitLab sends it, the suite's
// suite_error on the total as on the suite. GitLab writes the summary's rows
// when each job finishes, in a background job, so it is polled.
func TestPipeline_TestReport_PublishesCasesAndSuiteErrors(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedRunner), harness.Locks(harness.LockRunner))

	harness.SurfacesWith(e, func(e *harness.Env) map[string]any {
		project := fixture.NewProject(e, fixture.WithNamePrefix("pipejunit"))
		fixture.CommitFile(e, project, project.DefaultBranch, fixture.CIFilePath, junitCIYAML, "ci: add two jobs that upload JUnit reports "+fixture.SkipCIMarker)
		pipeline := fixture.NewPipeline(e, project, project.DefaultBranch)
		if pipeline.Status != "success" {
			e.T.Fatalf("the JUnit pipeline %d ended %q, want success", pipeline.ID, pipeline.Status)
		}
		return map[string]any{"project_id": project.IDParam(), "pipeline_id": pipeline.ID}
	}, func(e *harness.Env, surface harness.Surface, byID map[string]any) {
		s := e.On(surface)

		report := harness.Do[pipelines.TestReportOutput](s, actionPipelineTestReport, byID)
		checkJUnitCasesSuite(e, reportSuite(e, report, junitCasesSuite))
		broken := reportSuite(e, report, junitBrokenSuite)
		if broken.SuiteError == nil || *broken.SuiteError == "" || len(broken.TestCases) != 0 || broken.TotalCount != 0 {
			e.T.Errorf("suite %s answered %+v, want its suite_error, no case and no count", junitBrokenSuite, broken)
		}

		// Polled until both rows are written and the total has caught up with
		// them, since the background job writes one row per job and a read
		// between the two would hold a partial total.
		summary := harness.Eventually(s, actionPipelineTestReportSummary, byID, pipelineRetryPollInterval, pipelineRetryWait,
			func(out pipelines.TestReportSummaryOutput) bool {
				return len(out.TestSuites) == 2 && out.Total.Count == 4 && out.Total.SuiteError != nil
			})
		if summary.Total.Count != 4 || summary.Total.Failed != 1 || summary.Total.Error != 1 {
			e.T.Errorf("the summary's total = %+v, want 4 cases with one failed and one errored", summary.Total)
		}
		if summary.Total.SuiteError == nil || *summary.Total.SuiteError == "" {
			e.T.Errorf("the summary's total has suite_error %v, want the reason %s did not parse", summary.Total.SuiteError, junitBrokenSuite)
		}
		checkJUnitSummarySuites(e, summary.TestSuites)
	})
}

// checkJUnitSummarySuites holds the summary's rows to junitCIYAML's two
// jobs: one row for each suite, by name, the valid suite's with its four
// cases and no suite_error, the broken suite's with the reason it did not
// parse and no count, so a summary that drops either suite fails here
// rather than passing on the rows it has.
func checkJUnitSummarySuites(e *harness.Env, suites []pipelines.TestSuiteSummaryOutput) {
	e.T.Helper()
	byName := make(map[string]pipelines.TestSuiteSummaryOutput, len(suites))
	for _, suite := range suites {
		byName[suite.Name] = suite
	}
	cases, ok := byName[junitCasesSuite]
	if !ok || cases.TotalCount != 4 || cases.SuiteError != nil {
		e.T.Errorf("summary suite %s = %+v (present %v), want 4 cases and no suite_error", junitCasesSuite, cases, ok)
	}
	broken, ok := byName[junitBrokenSuite]
	if !ok || broken.SuiteError == nil || *broken.SuiteError == "" || broken.TotalCount != 0 {
		e.T.Errorf("summary suite %s = %+v (present %v), want its suite_error and no count", junitBrokenSuite, broken, ok)
	}
}

// checkJUnitCasesSuite holds the suite of junitCIYAML's valid report to what
// the file says: four cases, one of each status, in GitLab's order rather
// than the file's, the failed case's system_output the failure text and the
// skipped case's the element GitLab parsed into an object.
func checkJUnitCasesSuite(e *harness.Env, suite pipelines.TestSuiteOutput) {
	e.T.Helper()
	if suite.TotalCount != 4 || suite.SuccessCount != 1 || suite.FailedCount != 1 || suite.SkippedCount != 1 || suite.ErrorCount != 1 || suite.SuiteError != nil {
		e.T.Errorf("suite %s answered %+v, want 4 cases, one of each status, and no suite_error", junitCasesSuite, suite)
	}
	names := make([]string, 0, len(suite.TestCases))
	for _, tc := range suite.TestCases {
		names = append(names, tc.Status+":"+tc.Name)
	}
	if want := []string{"error:errors", "failed:fails", "success:passes", "skipped:skips"}; !slices.Equal(names, want) {
		e.T.Errorf("suite %s lists %v, want GitLab's order %v", junitCasesSuite, names, want)
		return
	}
	if out, ok := suite.TestCases[1].SystemOutput.(string); !ok || !strings.Contains(out, "expected 1, got 2") {
		e.T.Errorf("the failed case's system_output = %#v, want the failure text", suite.TestCases[1].SystemOutput)
	}
	if out, ok := suite.TestCases[3].SystemOutput.(map[string]any); !ok || out["message"] != "not on this runner" {
		e.T.Errorf("the skipped case's system_output = %#v, want the parsed element {message: not on this runner}", suite.TestCases[3].SystemOutput)
	}
}

// reportSuite is the suite of the report named name, failing the test when
// the report has none.
func reportSuite(e *harness.Env, report pipelines.TestReportOutput, name string) pipelines.TestSuiteOutput {
	e.T.Helper()
	for _, suite := range report.TestSuites {
		if suite.Name == name {
			return suite
		}
	}
	e.T.Fatalf("the test report has no suite %s: %+v", name, report.TestSuites)
	return pipelines.TestSuiteOutput{}
}

// neverRunCIYAML has one job and it is manual, so the pipeline it creates
// runs nothing: GitLab measures neither the pipeline nor the job, and sends
// their durations as null.
const neverRunCIYAML = `held:
  stage: test
  script:
    - echo "e2e job nobody plays"
  when: manual
  tags: []
`

// TestPipeline_NeverRan_PublishesNoDuration creates a pipeline whose only job
// is manual and reads it, its job list and the job on every surface. None of
// them may carry a duration or a queued duration: client-go decodes GitLab's
// null as 0, which read as a pipeline and a job that ran for zero seconds,
// and the server now reads both from the captured answer. Nothing runs, so
// it needs no runner.
func TestPipeline_NeverRan_PublishesNoDuration(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		project := fixture.NewProject(e, fixture.WithNamePrefix("pipenever"))
		fixture.CommitFile(e, project, project.DefaultBranch, fixture.CIFilePath, neverRunCIYAML, "ci: add a manual job nobody plays "+fixture.SkipCIMarker)
		return project
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		params := map[string]any{"project_id": project.IDParam()}

		pipeline := fixture.NewPipelineNoWait(e, project, project.DefaultBranch)
		byPipeline := withParams(params, map[string]any{"pipeline_id": pipeline.ID})

		got := harness.Do[pipelines.DetailOutput](s, actionPipelineGet, byPipeline)
		if got.Duration != nil || got.QueuedDuration != nil {
			e.T.Errorf("pipeline %d that ran nothing answered duration %v and queued duration %v, want neither", pipeline.ID, got.Duration, got.QueuedDuration)
		}

		listed := harness.Do[jobs.ListOutput](s, actionJobList, byPipeline)
		held := jobNamed(e, listed, "held")
		if held.Duration != nil || held.QueuedDuration != nil || held.Coverage != nil {
			e.T.Errorf("the manual job %d listed with duration %v, queued duration %v and coverage %v, want none", held.ID, held.Duration, held.QueuedDuration, held.Coverage)
		}
		one := harness.Do[jobs.Output](s, actionJobGet, withParams(params, map[string]any{"job_id": held.ID}))
		if one.Duration != nil || one.QueuedDuration != nil || one.Coverage != nil {
			e.T.Errorf("the manual job %d read with duration %v, queued duration %v and coverage %v, want none", one.ID, one.Duration, one.QueuedDuration, one.Coverage)
		}
	})
}
