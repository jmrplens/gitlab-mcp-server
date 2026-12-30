// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// compliance_test.go covers the compliance frameworks of a group: their whole
// life, the projects that carry them, the requirements and controls they are
// made of, the templates GitLab ships, and the violations and reports GitLab
// makes of them. Every write is proved by a read of GitLab's own, since the
// mutations report no error for a project they could not change.

package ee

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/compliance"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// frameworkColor is the label color the scenarios create frameworks with.
const frameworkColor = "#1aaa55"

// newFramework creates a framework in a group and returns it.
func newFramework(e *harness.Env, s *harness.Session, group fixture.Group, prefix string, extra map[string]any) compliance.FrameworkWriteOutput {
	e.T.Helper()
	name := e.Name(prefix)
	created := harness.Do[compliance.FrameworkWriteOutput](s, actionComplianceFrameworkCreate, withParams(map[string]any{
		"namespace_path": group.Path, "name": name, "description": "Made by the end-to-end suite", "color": frameworkColor,
	}, extra))
	if created.ID <= 0 || created.Name != name || created.Color != frameworkColor || created.NamespaceID != group.ID || len(created.Warnings) != 0 {
		e.T.Errorf("created = %+v, want the framework %s of group %d with no warning", created, name, group.ID)
	}
	return created
}

// carried reads the frameworks of a project and returns their IDs in order.
func carried(s *harness.Session, project fixture.Project) []int64 {
	listed := harness.Do[compliance.ListFrameworksOutput](s, actionComplianceFrameworkListProject, map[string]any{"project_path": project.Path})
	ids := make([]int64, 0, len(listed.Frameworks))
	for _, framework := range listed.Frameworks {
		ids = append(ids, framework.ID)
	}
	slices.Sort(ids)
	return ids
}

// TestCompliance_Frameworks_LiveInAGroupAndOnItsProjects walks a framework's
// life on every surface: it is created on a project, found by its name, read,
// renamed and taken off the project, kept while it is the group's default, and
// deleted once it is not. A call that takes a framework off a project is
// refused until it is confirmed, and a call that only adds one is not.
func TestCompliance_Frameworks_LiveInAGroupAndOnItsProjects(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("compliance"))
		project := fixture.NewProject(e, fixture.WithNamePrefix("compliance"), fixture.InGroup(group))

		first := newFramework(e, s, group, "first", map[string]any{"project_ids": []int64{project.ID}})
		second := newFramework(e, s, group, "second", nil)
		if got := carried(s, project); !slices.Equal(got, []int64{first.ID}) {
			e.T.Errorf("the project carries %v after the create, want %d alone", got, first.ID)
		}

		found := harness.Do[compliance.ListFrameworksOutput](s, actionComplianceFrameworkList,
			map[string]any{"namespace_path": group.Path, "search": first.Name, "first": 5})
		if found.TotalCount == nil || *found.TotalCount != 1 || len(found.Frameworks) != 1 || found.Frameworks[0].ID != first.ID {
			e.T.Errorf("the search answered %+v, want framework %d alone", found, first.ID)
		}

		identity := map[string]any{"framework_id": first.ID}
		reading := withParams(identity, map[string]any{"namespace_path": group.Path})
		got := harness.Do[compliance.GetFrameworkOutput](s, actionComplianceFrameworkGet, reading)
		if got.Name != first.Name || got.ProjectsCount != 1 || len(got.Projects) != 1 || got.Projects[0].ID != project.ID {
			e.T.Errorf("read = %+v, want %s on project %d", got, first.Name, project.ID)
		}

		assertProjectSetReplaces(e, s, project, first.ID, second.ID)

		removal := withParams(identity, map[string]any{"name": first.Name + " renamed", "remove_project_ids": []int64{project.ID}})
		harness.ExpectToolError(s, actionComplianceFrameworkUpdate, removal, "confirm=true")
		if after := carried(s, project); !slices.Contains(after, first.ID) {
			e.T.Errorf("the refused update took framework %d off the project: it carries %v", first.ID, after)
		}
		updated := harness.Do[compliance.FrameworkWriteOutput](s, actionComplianceFrameworkUpdate, withParams(removal, map[string]any{"confirm": true, "default": true}))
		if updated.Name != first.Name+" renamed" || !updated.Default || len(updated.Warnings) != 0 {
			e.T.Errorf("updated = %+v, want the new name, the default flag and no warning", updated)
		}
		if after := carried(s, project); slices.Contains(after, first.ID) {
			e.T.Errorf("the project still carries framework %d after the update: %v", first.ID, after)
		}

		refused := harness.ExpectToolError(s, actionComplianceFrameworkDelete, identity, "default")
		assertMentions(e, "the delete of the default framework", refused, "compliance.framework_update")
		harness.DoVoid(s, actionComplianceFrameworkUpdate, withParams(identity, map[string]any{"default": false}))
		harness.DoVoid(s, actionComplianceFrameworkDelete, identity)
		harness.Refused(s, actionComplianceFrameworkGet, reading, harness.FailureNotFound)
	})
}

// assertProjectSetReplaces holds compliance.project_framework_set to replacing
// what a project carries: adding asks nothing, leaving one out is refused until
// it is confirmed, and clearing takes every one.
func assertProjectSetReplaces(e *harness.Env, s *harness.Session, project fixture.Project, first, second int64) {
	e.T.Helper()
	target := map[string]any{"project_id": project.ID}
	both := []int64{first, second}
	slices.Sort(both)

	harness.DoVoid(s, actionComplianceProjectFrameworkSet, withParams(target, map[string]any{"framework_ids": both}))
	if got := carried(s, project); !slices.Equal(got, both) {
		e.T.Errorf("the project carries %v after both were set, want %v", got, both)
	}

	clearing := withParams(target, map[string]any{"clear_frameworks": true})
	harness.ExpectToolError(s, actionComplianceProjectFrameworkSet, clearing, "confirm=true")
	if got := carried(s, project); !slices.Equal(got, both) {
		e.T.Errorf("the refused clear left %v, want %v", got, both)
	}
	cleared := harness.Do[compliance.SetProjectFrameworksOutput](s, actionComplianceProjectFrameworkSet, withParams(clearing, map[string]any{"confirm": true}))
	if len(cleared.Frameworks) != 0 || len(cleared.Warnings) != 0 {
		e.T.Errorf("cleared = %+v, want no framework and no warning", cleared)
	}
	if got := carried(s, project); len(got) != 0 {
		e.T.Errorf("the project carries %v after the clear, want none", got)
	}

	harness.DoVoid(s, actionComplianceProjectFrameworkSet, withParams(target, map[string]any{"framework_ids": []int64{first}}))
	if got := carried(s, project); !slices.Equal(got, []int64{first}) {
		e.T.Errorf("the project carries %v after one was set, want %d", got, first)
	}
}

// The checks the requirement scenarios use, which every supported GitLab has.
const (
	checkSAST    = "scanner_sast_running"
	checkSecrets = "scanner_secret_detection_running" //#nosec G101 -- the name of a check, not a credential
)

// requirementOf reads a framework and returns the one requirement it is to
// have, with its controls by ID.
func requirementOf(e *harness.Env, s *harness.Session, framework compliance.FrameworkWriteOutput, group fixture.Group) (compliance.FrameworkRequirement, map[int64]compliance.Control) {
	e.T.Helper()
	got := harness.Do[compliance.GetFrameworkOutput](s, actionComplianceFrameworkGet,
		map[string]any{"namespace_path": group.Path, "framework_id": framework.ID})
	if len(got.Requirements) != 1 {
		e.T.Fatalf("framework %d has the requirements %+v, want one", framework.ID, got.Requirements)
	}
	controls := make(map[int64]compliance.Control, len(got.Requirements[0].Controls))
	for _, control := range got.Requirements[0].Controls {
		controls[control.ID] = control
	}
	return got.Requirements[0], controls
}

// assertControl holds the framework's one requirement to having a control
// under a name, and to how many it has beside it.
func assertControl(e *harness.Env, controls map[int64]compliance.Control, id int64, name string, count int) {
	e.T.Helper()
	if controls[id].Name != name || len(controls) != count {
		e.T.Errorf("the requirement has %+v, want %d controls with %s as %d", controls, count, name, id)
	}
}

// TestCompliance_Requirements_LiveInAFramework walks a requirement and its
// controls on every surface, each write proved by reading the framework: the
// requirement is created with a check of the library, a second control is
// added to it, changed and deleted, an external control that GitLab does not
// ping is added without a question and its secret replaced only once that is
// confirmed, and an update that replaces the controls is refused until it is.
func TestCompliance_Requirements_LiveInAFramework(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("compliance"))
		framework := newFramework(e, s, group, "requirements", nil)

		library := harness.Do[compliance.ControlLibraryOutput](s, actionComplianceControlLibraryList, nil)
		checks := make(map[string]compliance.LibraryControl, len(library.Controls))
		for _, check := range library.Controls {
			checks[check.ID] = check
		}
		if checks[checkSAST].Expression == "" || checks[checkSecrets].Expression == "" {
			e.T.Fatalf("the library has %d checks and lacks %s or %s with an expression", len(checks), checkSAST, checkSecrets)
		}

		created := harness.Do[compliance.RequirementWriteOutput](s, actionComplianceRequirementCreate, map[string]any{
			"framework_id": framework.ID, "name": "Scanning", "description": "Made by the end-to-end suite",
			"controls": []map[string]any{{"name": checkSAST, "control_type": "internal", "expression": checks[checkSAST].Expression}},
		})
		if created.ID <= 0 || len(created.Controls) != 1 || len(created.Warnings) != 0 {
			e.T.Fatalf("created = %+v, want one requirement with one control and no warning", created)
		}
		target := map[string]any{"requirement_id": created.ID}

		added := harness.Do[compliance.ControlWriteOutput](s, actionComplianceControlCreate, withParams(target, map[string]any{"name": "has_forks"}))
		_, controls := requirementOf(e, s, framework, group)
		assertControl(e, controls, created.Controls[0].ID, checkSAST, 2)
		assertControl(e, controls, added.ID, "has_forks", 2)

		control := map[string]any{"control_id": added.ID}
		harness.DoVoid(s, actionComplianceControlUpdate, withParams(control, map[string]any{"name": checkSecrets, "expression": checks[checkSecrets].Expression}))
		_, controls = requirementOf(e, s, framework, group)
		assertControl(e, controls, added.ID, checkSecrets, 2)
		harness.DoVoid(s, actionComplianceControlDelete, control)
		_, controls = requirementOf(e, s, framework, group)
		assertControl(e, controls, created.Controls[0].ID, checkSAST, 1)

		assertExternalControl(e, s, framework, group, target)

		replacing := withParams(target, map[string]any{"name": "Secrets", "controls": []map[string]any{{"name": checkSecrets}}})
		harness.ExpectToolError(s, actionComplianceRequirementUpdate, replacing, "confirm=true")
		if after, _ := requirementOf(e, s, framework, group); after.Name != "Scanning" || len(after.Controls) != 2 {
			e.T.Errorf("the refused update left %+v, want the requirement as it was", after)
		}
		harness.DoVoid(s, actionComplianceRequirementUpdate, withParams(replacing, map[string]any{"confirm": true}))
		if after, _ := requirementOf(e, s, framework, group); after.Name != "Secrets" || len(after.Controls) != 1 || after.Controls[0].Name != checkSecrets {
			e.T.Errorf("the requirement is %+v after the update, want Secrets with %s alone", after, checkSecrets)
		}

		harness.DoVoid(s, actionComplianceRequirementDelete, target)
		got := harness.Do[compliance.GetFrameworkOutput](s, actionComplianceFrameworkGet,
			map[string]any{"namespace_path": group.Path, "framework_id": framework.ID})
		if len(got.Requirements) != 0 {
			e.T.Errorf("the framework has %+v after the delete, want no requirement", got.Requirements)
		}
		harness.DoVoid(s, actionComplianceFrameworkDelete, map[string]any{"framework_id": framework.ID})
	})
}

// assertExternalControl adds an external control to a requirement. GitLab
// sends it nothing, since ping_enabled is off, so no host has to answer.
func assertExternalControl(e *harness.Env, s *harness.Session, framework compliance.FrameworkWriteOutput, group fixture.Group, target map[string]any) {
	e.T.Helper()
	const address = "https://example.com/e2e/control"
	external := map[string]any{
		"name": "external_control", "control_type": "external", "external_control_name": "Vault",
		"external_url": address, "secret_token": "e2e-control-secret",
	}
	harness.ExpectToolError(s, actionComplianceControlCreate, withParams(target, external), "confirm=true")
	made := harness.Do[compliance.ControlWriteOutput](s, actionComplianceControlCreate,
		withParams(target, withParams(external, map[string]any{"ping_enabled": false})))
	_, controls := requirementOf(e, s, framework, group)
	assertControl(e, controls, made.ID, "external_control", 2)
	if got := controls[made.ID]; got.ExternalControlName != "Vault" || got.ExternalURL != address || got.PingEnabled {
		e.T.Errorf("the external control is %+v, want Vault at %s and not pinged", got, address)
	}

	secret := map[string]any{"control_id": made.ID, "name": "external_control", "secret_token": "e2e-control-secret-2"}
	harness.ExpectToolError(s, actionComplianceControlUpdate, secret, "confirm=true")
	harness.DoVoid(s, actionComplianceControlUpdate, withParams(secret, map[string]any{"confirm": true, "external_control_name": "Vault 2"}))
	_, controls = requirementOf(e, s, framework, group)
	if got := controls[made.ID].ExternalControlName; got != "Vault 2" {
		e.T.Errorf("the external control is named %q after the update, want Vault 2", got)
	}
}

// The violation waits: GitLab merges once it has checked the merge request,
// and a background job turns the audit event of the merge into a violation.
const (
	violationInterval = 2 * time.Second
	violationWait     = 120 * time.Second
)

// checkApproval is the control a merge nobody approved breaks, one of the few
// GitLab records violations of.
const checkApproval = "minimum_approvals_required_1"

// brokenControl is a project that carries a framework with one requirement,
// and the control of it the project broke.
type brokenControl struct {
	group       fixture.Group
	project     fixture.Project
	framework   int64
	requirement int64
	control     int64
}

// newBrokenControl gives a project a framework that asks for one approval and
// merges a merge request nobody approved.
func newBrokenControl(e *harness.Env, s *harness.Session) brokenControl {
	e.T.Helper()
	group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("compliance"))
	open := newApprovalFixture(e, "violation", fixture.InGroup(group))
	framework := newFramework(e, s, group, "violations", map[string]any{"project_ids": []int64{open.project.ID}})
	requirement := harness.Do[compliance.RequirementWriteOutput](s, actionComplianceRequirementCreate, map[string]any{
		"framework_id": framework.ID, "name": "Reviews", "description": "Made by the end-to-end suite",
		"controls": []map[string]any{{"name": checkApproval}},
	})
	if len(requirement.Controls) != 1 {
		e.T.Fatalf("created = %+v, want one requirement with one control", requirement)
	}

	merged := harness.Eventually(s, actionMRMerge, map[string]any{"project_id": open.project.IDParam(), "merge_request_iid": open.mr.IID},
		violationInterval, violationWait, func(out mergerequests.Output) bool { return out.State == "merged" })
	if merged.IID != open.mr.IID {
		e.T.Errorf("the merge answered request !%d, want !%d", merged.IID, open.mr.IID)
	}
	return brokenControl{
		group: group, project: open.project,
		framework: framework.ID, requirement: requirement.ID, control: requirement.Controls[0].ID,
	}
}

// TestCompliance_Violations_AreReviewedAndTracked walks a violation on every
// surface: a merge nobody approved raises it, the filters find it and leave it
// out, it is read with the audit event of the merge, dismissed, and linked to
// an issue and unlinked again, each write proved by reading the violation. A
// second link of the same issue is refused.
func TestCompliance_Violations_AreReviewedAndTracked(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		broken := newBrokenControl(e, s)

		filters := map[string]any{"group_path": broken.group.Path, "project_id": broken.project.ID, "control_id": broken.control}
		detected := harness.Eventually(s, actionComplianceViolationList, withParams(filters, map[string]any{"status": []string{"DETECTED"}}),
			violationInterval, violationWait, func(out compliance.ListViolationsOutput) bool { return len(out.Violations) > 0 })
		if len(detected.Violations) != 1 {
			e.T.Fatalf("GitLab raised %+v, want one violation of the merge", detected.Violations)
		}
		violation := detected.Violations[0]
		if violation.Project.ID != broken.project.ID || violation.Control.ID != broken.control || violation.Control.Name != checkApproval ||
			violation.Control.Framework == nil || violation.Control.Framework.ID != broken.framework {
			e.T.Errorf("the violation is %+v, want %s of framework %d in project %d", violation, checkApproval, broken.framework, broken.project.ID)
		}
		none := harness.Do[compliance.ListViolationsOutput](s, actionComplianceViolationList, withParams(filters, map[string]any{"status": []string{"RESOLVED"}}))
		if len(none.Violations) != 0 {
			e.T.Errorf("the filter on RESOLVED answered %+v, want none", none.Violations)
		}

		target := map[string]any{"violation_id": violation.ID}
		read := harness.Do[compliance.GetViolationOutput](s, actionComplianceViolationGet, target)
		if read.AuditEvent.Name != "merge_request_merged" || read.AuditEvent.Details == "" || read.AuditEvent.EntityPath != broken.project.Path || len(read.Issues) != 0 {
			e.T.Errorf("read = %+v, want the audit event of the merge with its details and no issue", read)
		}

		dismissed := harness.Do[compliance.ViolationWriteOutput](s, actionComplianceViolationUpdate, withParams(target, map[string]any{"status": "DISMISSED"}))
		if dismissed.Status != "DISMISSED" || len(dismissed.Warnings) != 0 {
			e.T.Errorf("dismissed = %+v, want the new status and no warning", dismissed)
		}
		after := harness.Do[compliance.GetViolationOutput](s, actionComplianceViolationGet, withParams(target, map[string]any{"notes_filter": "ONLY_ACTIVITY"}))
		if after.Status != "DISMISSED" || len(after.Notes) == 0 || !after.Notes[0].System {
			e.T.Errorf("read = %+v after the update, want DISMISSED and GitLab's note of the change", after)
		}

		assertViolationIssue(e, s, broken.project, target)
	})
}

// assertViolationIssue links an issue to a violation, is refused the second
// time, and unlinks it.
func assertViolationIssue(e *harness.Env, s *harness.Session, project fixture.Project, target map[string]any) {
	e.T.Helper()
	issue := fixture.NewIssue(e, project, "Ask for an approval")
	link := withParams(target, map[string]any{"project_path": project.Path, "issue_iid": issue.IID})
	linked := func() []int64 {
		read := harness.Do[compliance.GetViolationOutput](s, actionComplianceViolationGet, target)
		iids := make([]int64, 0, len(read.Issues))
		for _, of := range read.Issues {
			iids = append(iids, of.IID)
		}
		return iids
	}

	harness.DoVoid(s, actionComplianceViolationIssueLink, link)
	if got := linked(); !slices.Equal(got, []int64{issue.IID}) {
		e.T.Errorf("the violation has the issues %v after the link, want %d", got, issue.IID)
	}
	harness.ExpectToolError(s, actionComplianceViolationIssueLink, link, "already linked")
	harness.DoVoid(s, actionComplianceViolationIssueUnlink, link)
	if got := linked(); len(got) != 0 {
		e.T.Errorf("the violation has the issues %v after the unlink, want none", got)
	}
}

// checkedControl is the external control the reports scenario has answered: its
// name, its secret, and how long its one answer may take.
const (
	checkedControlName   = "Vault"
	checkedControlSecret = "e2e-reports-secret"
	controlStatusTimeout = 30 * time.Second
)

// passExternalControl tells GitLab that a project passes an external control,
// as the host behind it would: no tool does, since GitLab takes the answer
// from the holder of the control's secret and not from a user. GitLab writes
// the status of the control and of its requirement before it answers, so a
// read that follows finds both.
func passExternalControl(e *harness.Env, project fixture.Project, control int64) {
	e.T.Helper()
	const body = "status=pass"
	path := fmt.Sprintf("/api/v4/projects/%d/compliance_external_controls/%d/status", project.ID, control)

	// GitLab refuses a time ahead of its clock, and one 15 seconds old.
	timestamp := strconv.FormatInt(time.Now().Add(-2*time.Second).Unix(), 10)
	random := make([]byte, 16)
	_, _ = rand.Read(random)
	nonce := hex.EncodeToString(random)
	signature := hmac.New(sha256.New, []byte(checkedControlSecret))
	signature.Write([]byte(timestamp + nonce + path + body))

	ctx, cancel := context.WithTimeout(e.Ctx, controlStatusTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, strings.TrimRight(e.Runtime().URL, "/")+path, strings.NewReader(body))
	if err != nil {
		e.T.Fatalf("building the answer of the external control: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Gitlab-Timestamp", timestamp)
	req.Header.Set("X-Gitlab-Nonce", nonce)
	req.Header.Set("X-Gitlab-Hmac-Sha256", hex.EncodeToString(signature.Sum(nil)))

	client := &http.Client{
		Transport: gitlabclient.HTTPTransport(strings.EqualFold(e.Setting(fixture.SettingSkipTLSVerify), "true")),
		Timeout:   controlStatusTimeout,
	}
	resp, err := client.Do(req)
	if err != nil {
		e.T.Fatalf("answering the external control: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if answer, _ := io.ReadAll(resp.Body); resp.StatusCode != http.StatusOK {
		e.T.Fatalf("GitLab answered HTTP %d to the external control, body %s", resp.StatusCode, answer)
	}
}

// reportedProject is a project whose framework has one requirement nothing
// checks, and one with an external control the project passes.
type reportedProject struct {
	group     fixture.Group
	project   fixture.Project
	framework int64
	unchecked int64
	checked   int64
	control   int64
}

// newReportedProject makes a group with a project that carries a framework and
// one that carries none, and has the control of the framework answered. GitLab
// runs its own checks some minutes after a project is given a framework,
// longer than a test should wait, and the answer to an external control is
// written at once.
func newReportedProject(e *harness.Env, s *harness.Session) reportedProject {
	e.T.Helper()
	group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("compliance"))
	covered := fixture.NewProject(e, fixture.WithNamePrefix("covered"), fixture.InGroup(group))
	fixture.NewProject(e, fixture.WithNamePrefix("uncovered"), fixture.InGroup(group))
	framework := newFramework(e, s, group, "reports", map[string]any{"project_ids": []int64{covered.ID}})
	unchecked := harness.Do[compliance.RequirementWriteOutput](s, actionComplianceRequirementCreate, map[string]any{
		"framework_id": framework.ID, "name": "Unchecked", "description": "Made by the end-to-end suite",
	})
	checked := harness.Do[compliance.RequirementWriteOutput](s, actionComplianceRequirementCreate, map[string]any{
		"framework_id": framework.ID, "name": "Checked", "description": "Made by the end-to-end suite",
		"controls": []map[string]any{{
			"name": "external_control", "control_type": "external", "external_control_name": checkedControlName,
			"external_url": "https://example.com/e2e/reports", "secret_token": checkedControlSecret, "ping_enabled": false,
		}},
	})
	if len(checked.Controls) != 1 {
		e.T.Fatalf("created = %+v, want one requirement with one control", checked)
	}
	passExternalControl(e, covered, checked.Controls[0].ID)
	return reportedProject{
		group: group, project: covered, framework: framework.ID,
		unchecked: unchecked.ID, checked: checked.ID, control: checked.Controls[0].ID,
	}
}

// assertPassed holds a list of requirement statuses to the one of the checked
// requirement, whose one control the project passes.
func assertPassed(e *harness.Env, list string, statuses []compliance.RequirementStatus, of reportedProject) {
	e.T.Helper()
	if len(statuses) != 1 {
		e.T.Errorf("the statuses of the %s are %+v, want the one of requirement %d", list, statuses, of.checked)
		return
	}
	got := statuses[0]
	if got.Project.ID != of.project.ID || got.Framework.ID != of.framework || got.Requirement.ID != of.checked {
		e.T.Errorf("the status of the %s is %+v, want requirement %d of framework %d in project %d", list, got, of.checked, of.framework, of.project.ID)
	}
	if got.Passed != 1 || got.Failed != 0 || got.Pending != 0 {
		e.T.Errorf("the status of the %s counts %d passed, %d failed and %d pending, want one passed", list, got.Passed, got.Failed, got.Pending)
	}
}

// assertControlPassed holds a list of control statuses to the one of the
// external control, named with its requirement and framework.
func assertControlPassed(e *harness.Env, statuses []compliance.ControlStatus, of reportedProject) {
	e.T.Helper()
	if len(statuses) != 1 {
		e.T.Errorf("the control statuses are %+v, want the one of control %d", statuses, of.control)
		return
	}
	got := statuses[0]
	if got.Status != "PASS" || got.Control.ID != of.control || got.Control.Name != "external_control" || got.Control.ExternalControlName != checkedControlName {
		e.T.Errorf("the control status is %+v, want control %d, %s, passed", got, of.control, checkedControlName)
	}
	if got.Control.Requirement == nil || got.Control.Requirement.ID != of.checked || got.Control.Framework == nil || got.Control.Framework.ID != of.framework {
		e.T.Errorf("the control is of %+v in %+v, want requirement %d of framework %d", got.Control.Requirement, got.Control.Framework, of.checked, of.framework)
	}
}

// TestCompliance_Reports_CoverAGroupAndItsProject reads the overview of a
// group with one project that carries a framework and one that does not, and
// the statuses of the first: the requirement whose external control it passes,
// that control, and none for the requirement without controls.
func TestCompliance_Reports_CoverAGroupAndItsProject(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate)))

	harness.SurfacesWith(e, func(e *harness.Env) reportedProject {
		return newReportedProject(e, e.On(harness.SurfaceDynamic))
	}, func(e *harness.Env, surface harness.Surface, of reportedProject) {
		s := e.On(surface)

		overview := harness.Do[compliance.GetCoverageOutput](s, actionComplianceCoverageGet, map[string]any{"group_path": of.group.Path})
		if overview.ActiveProjects != 2 || overview.CoveredProjects != 1 {
			e.T.Errorf("the overview is %+v, want one of two projects covered", overview)
		}
		for what, counts := range map[string]*compliance.CoverageCounts{"requirements": overview.Requirements, "controls": overview.Controls} {
			e.Run(what, func(e *harness.Env) {
				if counts == nil || counts.Passed != 1 || counts.Failed != 0 || counts.Pending != 0 {
					e.T.Errorf("the overview counts the %s as %+v, want one passed", what, counts)
				}
			})
		}
		if len(overview.Frameworks) != 1 || overview.Frameworks[0].ID != of.framework || overview.Frameworks[0].CoveredProjects != 1 {
			e.T.Errorf("the frameworks are %+v, want %d on one project", overview.Frameworks, of.framework)
		}
		if len(overview.NeedingAttention) != 1 || len(overview.NeedingAttention[0].RequirementsWithoutControls) != 1 ||
			overview.NeedingAttention[0].RequirementsWithoutControls[0].ID != of.unchecked {
			e.T.Errorf("needing attention = %+v, want the framework for its requirement %d without controls", overview.NeedingAttention, of.unchecked)
		}

		narrowed := map[string]any{"framework_id": of.framework, "requirement_id": of.checked, "order_by": "REQUIREMENT", "first": 5}
		grouped := harness.Do[compliance.ListStatusesOutput](s, actionComplianceStatusList,
			withParams(narrowed, map[string]any{"group_path": of.group.Path, "project_id": of.project.ID}))
		assertPassed(e, "group", grouped.Statuses, of)
		single := harness.Do[compliance.ListStatusesOutput](s, actionComplianceStatusListProject,
			withParams(narrowed, map[string]any{"project_path": of.project.Path}))
		assertPassed(e, "project", single.Statuses, of)

		controls := harness.Do[compliance.ListControlStatusesOutput](s, actionComplianceControlStatusList,
			map[string]any{"project_path": of.project.Path, "requirement_id": of.checked})
		assertControlPassed(e, controls.Statuses, of)
		none := harness.Do[compliance.ListControlStatusesOutput](s, actionComplianceControlStatusList,
			map[string]any{"project_path": of.project.Path, "requirement_id": of.unchecked})
		if len(none.Statuses) != 0 {
			e.T.Errorf("the control statuses are %+v, want none for a requirement without controls", none.Statuses)
		}
	})
}

// TestCompliance_Templates_AreReadAndMakeAFramework lists the templates, reads
// the first with what it creates, makes a framework of it under a name of the
// test's own and reads that framework back with the same requirements. A
// GitLab older than 19.1 has no templates, and the scenario logs it and stops.
func TestCompliance_Templates_AreReadAndMakeAFramework(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate)))
	if !e.GitLabAtLeast(19, 1) {
		e.T.Log("this GitLab predates the framework templates of 19.1")
		return
	}

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("compliance"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)

		listed := harness.Do[compliance.ListTemplatesOutput](s, actionComplianceTemplateList, nil)
		if len(listed.Templates) == 0 {
			e.T.Fatal("GitLab lists no framework template")
		}
		selected := map[string]any{"template_id": listed.Templates[0].ID}
		read := harness.Do[compliance.ListTemplatesOutput](s, actionComplianceTemplateList, selected)
		if len(read.Templates) != 1 || len(read.Templates[0].Requirements) == 0 {
			e.T.Fatalf("read = %+v, want template %s with its requirements", read, listed.Templates[0].ID)
		}
		template := read.Templates[0]

		name := e.Name("template")
		created := harness.Do[compliance.CreateFromTemplateOutput](s, actionComplianceFrameworkFromTemplate,
			withParams(selected, map[string]any{"namespace_path": group.Path, "name": name}))
		if created.Name != name || created.Color != template.Color || len(created.Warnings) != 0 {
			e.T.Errorf("created = %+v, want %s in the template's color with no warning", created, name)
		}
		got := harness.Do[compliance.GetFrameworkOutput](s, actionComplianceFrameworkGet,
			map[string]any{"namespace_path": group.Path, "framework_id": created.ID})
		if len(got.Requirements) != len(template.Requirements) {
			e.T.Errorf("the framework has %d requirements and its template %d", len(got.Requirements), len(template.Requirements))
		}
		harness.DoVoid(s, actionComplianceFrameworkDelete, map[string]any{"framework_id": created.ID})
	})
}
