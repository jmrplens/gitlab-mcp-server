// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// security_findings_test.go covers the actions on one security finding, named
// by its UUID, on findings the default branch does not hold: a pipeline of
// another branch reports them, so none has a vulnerability until the first
// action creates it. That is the case these actions exist for, and the one
// the vulnerability actions cannot reach.
//
// Every surface takes a finding of its own out of the three the pipeline
// reports, and what each write did is read back through security_finding.get
// or vulnerability.get rather than out of the write's own answer.

package ee

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/securityfindings"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/vulnerabilities"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The severity and the scanner the branch's report gives every finding.
const (
	branchFindingSeverity = "CRITICAL"
	branchFindingScanner  = "E2E Fixture"
)

// unknownFindingUUID is written as GitLab writes a finding's UUID and names
// none.
const unknownFindingUUID = "00000000-0000-5000-8000-000000000000"

// branchFinding is one finding of the branch's report, with the patch the
// report proposes for it. Each patch applies to [vulnerableSource] on its own.
type branchFinding struct {
	id, name, cwe string
	line          int
	summary, diff string
}

// branchFindings are the three, one for each surface.
var branchFindings = []branchFinding{
	{
		id: "e2e-branch-sqli-0001", name: "Branch SQL Injection", cwe: "89", line: 9, summary: "Bind the user name as a parameter",
		diff: `diff --git a/app.py b/app.py
--- a/app.py
+++ b/app.py
@@ -8,3 +8,3 @@
 user = input("username: ")
-cur.execute("SELECT * FROM users WHERE name = '" + user + "'")
+cur.execute("SELECT * FROM users WHERE name = ?", (user,))

`,
	},
	{
		id: "e2e-branch-cmdi-0002", name: "Branch Command Injection", cwe: "78", line: 13, summary: "List the directory without a shell",
		diff: `diff --git a/app.py b/app.py
--- a/app.py
+++ b/app.py
@@ -12,3 +12,3 @@
 cmd = input("cmd: ")
-os.system("ls " + cmd)
+os.listdir(cmd)

`,
	},
	{
		id: "e2e-branch-eval-0003", name: "Branch Code Injection", cwe: "95", line: 17, summary: "Read the expression as a number",
		diff: `diff --git a/app.py b/app.py
--- a/app.py
+++ b/app.py
@@ -16,2 +16,2 @@
 expr = input("expr: ")
-result = eval(expr)
+result = int(expr)
`,
	},
}

// branchReport is the SAST report that publishes [branchFindings], which
// follows the secure-report schema 15.x.
func branchReport(e *harness.Env) string {
	e.T.Helper()

	scanner := map[string]any{"id": "e2e-fixture", "name": branchFindingScanner, "version": "1.0.0", "vendor": map[string]any{"name": "gitlab-mcp-server"}}
	reported := make([]any, 0, len(branchFindings))
	remediations := make([]any, 0, len(branchFindings))
	for _, finding := range branchFindings {
		reported = append(reported, map[string]any{
			"id": finding.id, "category": "sast", "name": finding.name, "message": finding.name, "description": finding.name + " (CWE-" + finding.cwe + ").",
			"severity": "Critical", "scanner": map[string]any{"id": "e2e-fixture", "name": branchFindingScanner},
			"location": map[string]any{"file": "app.py", "start_line": finding.line, "end_line": finding.line},
			"identifiers": []any{map[string]any{
				"type": "cwe", "name": "CWE-" + finding.cwe, "value": finding.cwe, "url": "https://cwe.mitre.org/data/definitions/" + finding.cwe + ".html",
			}},
		})
		remediations = append(remediations, map[string]any{
			"fixes": []any{map[string]any{"id": finding.id}}, "summary": finding.summary,
			"diff": base64.StdEncoding.EncodeToString([]byte(finding.diff)),
		})
	}
	report, err := json.Marshal(map[string]any{
		"version": "15.0.6",
		"scan": map[string]any{
			"analyzer": scanner, "scanner": scanner, "type": "sast", "status": "success",
			"start_time": "2026-01-01T00:00:00", "end_time": "2026-01-01T00:00:01",
		},
		"vulnerabilities": reported,
		"remediations":    remediations,
	})
	if err != nil {
		e.T.Fatalf("building the branch's SAST report: %v", err)
	}
	return string(report)
}

// branchReportPipeline is the pipeline that publishes report, built as
// [sastReportPipeline] is.
func branchReportPipeline(report string) string {
	return fmt.Sprintf(`sast:
  image: alpine:latest
  variables:
    GIT_STRATEGY: none
  script:
    - |
      printf '%%s' '%s' > gl-sast-report.json
  artifacts:
    when: always
    reports:
      sast: gl-sast-report.json
`, report)
}

// branchFindingsFixture is a project whose default branch no scanner looked
// at, and the pipeline of another branch that reported three findings.
type branchFindingsFixture struct {
	project     fixture.Project
	pipelineIID string
}

// buildBranchFindings commits the source on the default branch, the pipeline
// on another one, and runs it.
func buildBranchFindings(e *harness.Env) branchFindingsFixture {
	project := fixture.NewProject(e, fixture.WithNamePrefix("branchfindings"))
	fixture.CommitFile(e, project, project.DefaultBranch, "app.py", vulnerableSource, "add the intentionally vulnerable fixture source")
	branch := fixture.NewBranch(e, project, "scanned")
	fixture.CommitFile(e, project, branch.Name, fixture.CIFilePath, branchReportPipeline(branchReport(e)), "add the SAST report publishing pipeline "+fixture.SkipCIMarker)

	pipeline := fixture.NewPipeline(e, project, branch.Name)
	if pipeline.Status != "success" {
		logPipelineJobs(e, project, pipeline.ID)
		e.T.Fatalf("the SAST report pipeline %d ended %s, want success", pipeline.ID, pipeline.Status)
	}
	detail, _, err := e.Client().GL().Pipelines.GetPipeline(project.ID, pipeline.ID, gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("reading pipeline %d for its iid: %v", pipeline.ID, err)
	}
	return branchFindingsFixture{project: project, pipelineIID: strconv.FormatInt(detail.IID, 10)}
}

// TestSecurityFindings_BranchReport_ReadsAndMovesEveryState takes a finding of
// a branch nothing merged through its get, every state, a severity change, a
// due date, an issue and a merge request, and reads each back. It needs GitLab
// 19.7, the first whose dismiss, revert, severity and merge request mutations
// take the project of the finding, which this server sends.
func TestSecurityFindings_BranchReport_ReadsAndMovesEveryState(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedRunner, harness.Tier(edition.Ultimate), harness.GitLabAtLeast(19, 7)), harness.Locks(harness.LockRunner))

	harness.SurfacesWith(e, buildBranchFindings, func(e *harness.Env, surface harness.Surface, f branchFindingsFixture) {
		s := e.On(surface)
		reported := branchFindings[slices.Index(harness.AllSurfaces(), surface)%len(branchFindings)]

		// GitLab stores a report on Sidekiq after its pipeline ends.
		listed := harness.Eventually(s, actionSecurityFindingList, map[string]any{
			"project_path": f.project.Path, "pipeline_iid": f.pipelineIID, "state": everyFindingState, "first": 10,
		}, vulnerabilityReportInterval, vulnerabilityReportWait, func(out securityfindings.ListOutput) bool {
			return len(out.Findings) == len(branchFindings)
		})
		at := slices.IndexFunc(listed.Findings, func(finding securityfindings.FindingItem) bool { return finding.Title == reported.name })
		if at < 0 {
			e.T.Fatalf("the pipeline's findings do not hold %q: %+v", reported.name, listed.Findings)
		}
		finding := trackedFinding{e: e, s: s, f: f, uuid: listed.Findings[at].UUID}

		found := finding.read("before anything,", stateDetected)
		if found.VulnID != "" {
			e.T.Errorf("a finding of a branch nothing merged has the vulnerability %q, want none", found.VulnID)
		}
		if len(found.Remediations) != 1 || found.Remediations[0].Summary != reported.summary || !strings.Contains(found.Remediations[0].Diff, "app.py") {
			e.T.Errorf("the finding proposes %+v, want the one patch %q", found.Remediations, reported.summary)
		}
		missing := harness.Refused(s, actionSecurityFindingGet, map[string]any{
			"project_path": f.project.Path, "pipeline_iid": f.pipelineIID, "uuid": unknownFindingUUID,
		}, harness.FailureNotFound)
		assertMentions(e, "a finding the pipeline does not hold", missing, "security_finding.list")

		vulnerability := finding.movesThroughEveryState()
		finding.isDismissedWithAComment()
		finding.setsAndRemovesTheDueDate(vulnerability)
		finding.opensAnIssueAndAMergeRequest()
	})
}

// trackedFinding is the finding one surface took, with what it takes to read
// it and to change it.
type trackedFinding struct {
	e    *harness.Env
	s    *harness.Session
	f    branchFindingsFixture
	uuid string
}

// read is the finding as the get answers it now, held to the state a write is
// said to have left it in.
func (t trackedFinding) read(after, state string) securityfindings.FindingItem {
	t.e.T.Helper()

	got := harness.Do[securityfindings.GetOutput](t.s, actionSecurityFindingGet, map[string]any{
		"project_path": t.f.project.Path, "pipeline_iid": t.f.pipelineIID, "uuid": t.uuid,
	}).Finding
	if got.UUID != t.uuid || got.State != state {
		t.e.T.Errorf("%s the finding reads %q in state %s, want %q in %s", after, got.UUID, got.State, t.uuid, state)
	}
	return got
}

// change makes one write and holds its own answer to the state.
func (t trackedFinding) change(action harness.ActionID, state string, params map[string]any) {
	t.e.T.Helper()

	changed := harness.Do[securityfindings.StateChangeOutput](t.s, action,
		withParams(map[string]any{"project_path": t.f.project.Path, "uuid": t.uuid}, params)).Finding
	if changed.UUID != t.uuid || changed.State != state {
		t.e.T.Errorf("%s answered %q in state %s, want %q in %s", action, changed.UUID, changed.State, t.uuid, state)
	}
}

// movesThroughEveryState confirms the finding, lowers its severity, resolves
// it and takes it back to detected, and answers the vulnerability the first of
// them created, whose history holds the comment of each.
func (t trackedFinding) movesThroughEveryState() string {
	t.e.T.Helper()

	t.change(actionSecurityFindingStateConfirm, stateConfirmed, map[string]any{"comment": "e2e finding confirmation"})
	vulnerability := t.read("after the confirm", stateConfirmed).VulnID
	if vulnerability == "" {
		t.e.T.Fatal("the confirm of a finding with no vulnerability left it with none")
	}

	t.change(actionSecurityFindingDetectedSeverityReplace, stateConfirmed, map[string]any{"severity": "LOW"})
	lowered := t.read("after the severity change", stateConfirmed)
	overridden := slices.ContainsFunc(lowered.SeverityOverrides, func(o toolutil.VulnerabilitySeverityOverrideOutput) bool {
		return o.OriginalSeverity == branchFindingSeverity && o.NewSeverity == "LOW"
	})
	if lowered.Severity != "LOW" || !overridden {
		t.e.T.Errorf("after the severity change the finding reads %s with %+v, want LOW and the change from %s", lowered.Severity, lowered.SeverityOverrides, branchFindingSeverity)
	}

	t.change(actionSecurityFindingStateResolve, stateResolved, map[string]any{"comment": "e2e finding resolution"})
	t.read("after the resolve", stateResolved)
	t.change(actionSecurityFindingStateRevert, stateDetected, map[string]any{"comment": "e2e finding reversal"})
	t.read("after the revert", stateDetected)

	history := harness.Do[vulnerabilities.GetOutput](t.s, actionVulnerabilityGet, map[string]any{
		"id": vulnerability, "include": []string{"state_transitions"},
	}).Vulnerability.StateTransitions
	for state, comment := range map[string]string{
		stateConfirmed: "e2e finding confirmation", stateResolved: "e2e finding resolution", stateDetected: "e2e finding reversal",
	} {
		if !slices.ContainsFunc(history, func(transition vulnerabilities.StateTransitionItem) bool {
			return transition.ToState == state && transition.Comment == comment
		}) {
			t.e.T.Errorf("the vulnerability's history %+v has no change to %s with the comment %q", history, state, comment)
		}
	}
	return vulnerability
}

// isDismissedWithAComment dismisses the finding with a reason and a comment,
// then takes the comment away: an empty one is a comment, and the reason left
// out stays.
func (t trackedFinding) isDismissedWithAComment() {
	t.e.T.Helper()

	t.change(actionSecurityFindingStateDismiss, stateDismissed, map[string]any{"comment": e2eDismissalComment, "dismissal_reason": "USED_IN_TESTS"})
	dismissed := t.read("after the dismissal", stateDismissed)
	if dismissed.StateComment != e2eDismissalComment || dismissed.DismissalReason != "USED_IN_TESTS" || dismissed.DismissedBy == nil {
		t.e.T.Errorf("the dismissal reads comment %q, reason %q and author %+v, want %q, USED_IN_TESTS and somebody",
			dismissed.StateComment, dismissed.DismissalReason, dismissed.DismissedBy, e2eDismissalComment)
	}
	t.change(actionSecurityFindingStateDismiss, stateDismissed, map[string]any{"comment": ""})
	if emptied := t.read("after the comment is taken away", stateDismissed); emptied.StateComment != "" || emptied.DismissalReason != "USED_IN_TESTS" {
		t.e.T.Errorf("the dismissal reads comment %q and reason %q, want none and USED_IN_TESTS", emptied.StateComment, emptied.DismissalReason)
	}
}

// setsAndRemovesTheDueDate gives the finding a due date beside one no project
// has, takes it away, and reads both off its vulnerability.
func (t trackedFinding) setsAndRemovesTheDueDate(vulnerability string) {
	t.e.T.Helper()

	e, s, f, uuid := t.e, t.s, t.f, t.uuid
	const dueDate = "2030-01-31"
	due := func() string {
		return harness.Do[vulnerabilities.GetOutput](s, actionVulnerabilityGet, map[string]any{
			"id": vulnerability, "include": []string{"due_date"},
		}).Vulnerability.DueDate
	}
	given := harness.Do[securityfindings.SetDueDatesOutput](s, actionSecurityFindingRemediationSchedule, map[string]any{
		"project_path": f.project.Path, "updates": []any{
			map[string]any{"finding_uuid": uuid, "due_date": dueDate},
			map[string]any{"finding_uuid": unknownFindingUUID, "due_date": dueDate},
		},
	})
	if given.Assigned != 1 || given.Skipped != 1 || len(given.Errors) != 1 || given.Errors[0].FindingUUID != unknownFindingUUID {
		e.T.Errorf("setting one due date of two answered %+v, want one set and %s named", given, unknownFindingUUID)
	}
	if got := due(); got != dueDate {
		e.T.Errorf("the vulnerability is due %q, want %s", got, dueDate)
	}
	taken := harness.Do[securityfindings.SetDueDatesOutput](s, actionSecurityFindingRemediationSchedule, map[string]any{
		"project_path": f.project.Path, "updates": []any{map[string]any{"finding_uuid": uuid, "clear_due_date": true}},
	})
	if taken.Removed != 1 || len(taken.Errors) != 0 {
		e.T.Errorf("removing the due date answered %+v, want one removed", taken)
	}
	if got := due(); got != "" {
		e.T.Errorf("after the removal the vulnerability is due %q, want never", got)
	}
}

// opensAnIssueAndAMergeRequest opens both from the finding, which its get then
// answers linked to them and back in detected, and drives the two actions
// whose service no instance of the suite has at the refusal that names what is
// missing: Jira, and the validity checks.
func (t trackedFinding) opensAnIssueAndAMergeRequest() {
	t.e.T.Helper()

	e, s, f, uuid := t.e, t.s, t.f, t.uuid
	byID := map[string]any{"project_id": f.project.IDParam(), "uuid": uuid}
	byPath := map[string]any{"project_path": f.project.Path, "uuid": uuid}

	issue := harness.Do[securityfindings.CreateIssueOutput](s, actionSecurityFindingIssueCreate, byID).Issue
	linked := t.read("after the issue is opened", stateDetected).IssueLinks
	if issue.IID == 0 || !slices.ContainsFunc(linked, func(link toolutil.VulnerabilityIssueLinkOutput) bool {
		return link.LinkType == "CREATED" && link.Issue != nil && link.Issue.IID == issue.IID
	}) {
		e.T.Errorf("the finding's issues are %+v, want the issue %d it opened", linked, issue.IID)
	}

	opened := harness.Do[securityfindings.CreateMergeRequestOutput](s, actionSecurityFindingMergeRequestCreate, byPath).MergeRequest
	if fixes := t.read("after the merge request is opened", stateDetected).MergeRequest; opened.IID == 0 || fixes == nil || fixes.IID != opened.IID {
		e.T.Errorf("the finding's merge request is %+v, want the %d it opened", fixes, opened.IID)
	}

	noJira := harness.Refused(s, actionSecurityFindingExternalIssueCreate, byID, harness.FailureToolError)
	assertMentions(e, "a Jira issue with no Jira integration", noJira, "Jira integration")
	noChecks := harness.Refused(s, actionSecurityFindingSecretValidityCheck, byPath, harness.FailureToolError)
	assertMentions(e, "a token status with validity checks off", noChecks, "validity checks")
}
