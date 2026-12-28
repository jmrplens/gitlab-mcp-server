// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// projectRefJSON is the project of the reports' records, controlRefJSON their
// control with its place, and the want functions what they are published as.
const (
	projectRefJSON = `{"id":"gid://gitlab/Project/42","name":"App","fullPath":"my-group/app","webUrl":"https://gitlab.example.com/my-group/app"}`
	controlRefJSON = `{"id":"gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirementsControl/21","name":"minimum_approvals_required_2","controlType":"internal","externalControlName":"",
		"complianceRequirement":{"id":"gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirement/11","name":"Reviews","framework":{"id":"gid://gitlab/ComplianceManagement::Framework/7","name":"SOC 2"}}}`
)

func wantProjectRef() ProjectRef {
	return ProjectRef{ID: 42, Name: "App", FullPath: "my-group/app", WebURL: "https://gitlab.example.com/my-group/app"}
}

func wantControlRef() ControlRef {
	return ControlRef{
		ID: 21, Name: "minimum_approvals_required_2", ControlType: "internal",
		Requirement: &RequirementRef{ID: 11, Name: "Reviews"}, Framework: &FrameworkRef{ID: 7, Name: "SOC 2"},
	}
}

// pagedRead is a report asked for with a page and no filter: how many records
// it returned and what it says of the ones it did not.
type pagedRead struct {
	name, owner, field, needs string
	ask                       func(context.Context, *gitlabclient.Client, toolutil.GraphQLCursorPaginationInput) (int, string, error)
}

// pagedReads are the reports that page.
func pagedReads() []pagedRead {
	return []pagedRead{
		{"violation_list", "group", "projectComplianceViolations(", needsViolations, func(ctx context.Context, client *gitlabclient.Client, p toolutil.GraphQLCursorPaginationInput) (int, string, error) {
			out, err := ListViolations(ctx, client, ListViolationsInput{GroupPath: "g", GraphQLCursorPaginationInput: p})
			return len(out.Violations), out.partial, err
		}},
		{"compliance_status_list", "group", "projectComplianceRequirementsStatus(", needsGroupStatus, func(ctx context.Context, client *gitlabclient.Client, p toolutil.GraphQLCursorPaginationInput) (int, string, error) {
			out, err := ListStatuses(ctx, client, ListStatusesInput{GroupPath: "g", GraphQLCursorPaginationInput: p})
			return len(out.Statuses), out.partial, err
		}},
		{"compliance_status_list_project", "project", "complianceRequirementStatuses(", needsProjectStatus, func(ctx context.Context, client *gitlabclient.Client, p toolutil.GraphQLCursorPaginationInput) (int, string, error) {
			out, err := ListProjectStatuses(ctx, client, ListProjectStatusesInput{ProjectPath: "g/p", GraphQLCursorPaginationInput: p})
			return len(out.Statuses), out.partial, err
		}},
		{"control_status_list_project", "project", "complianceControlStatus(", needsProjectStatus, func(ctx context.Context, client *gitlabclient.Client, p toolutil.GraphQLCursorPaginationInput) (int, string, error) {
			out, err := ListControlStatuses(ctx, client, ListControlStatusesInput{ProjectPath: "g/p", GraphQLCursorPaginationInput: p})
			return len(out.Statuses), out.partial, err
		}},
	}
}

// TestReports_AnswerInPart_IsAccountedFor verifies every paged report against
// a page GitLab did not answer whole: a record it hides is named, a page of
// nothing else is an error, and a report it withholds is an error saying who
// may read it, never an empty one.
func TestReports_AnswerInPart_IsAccountedFor(t *testing.T) {
	for _, r := range pagedReads() {
		ask := func(t *testing.T, list, errs string) (int, string, error) {
			t.Helper()
			client, _ := serve(t, reply{field: r.owner + "(fullPath", body: `{"data":{"owner":{"list":` + list + `}}` + errs + `}`})
			return r.ask(t.Context(), client, toolutil.GraphQLCursorPaginationInput{})
		}
		t.Run(r.name+" none", func(t *testing.T) {
			if shown, partial, err := ask(t, `{"nodes":[],"pageInfo":{}}`, ""); shown != 0 || partial != "" || err != nil {
				t.Errorf("%d records, partial %q, error %v, want none at all", shown, partial, err)
			}
		})
		t.Run(r.name+" a hidden record", func(t *testing.T) {
			if shown, partial, err := ask(t, `{"nodes":[null,{"id":"1"}],"pageInfo":{}}`, ""); shown != 1 || !strings.Contains(partial, "1 of the page's items null") || err != nil {
				t.Errorf("%d records, partial %q, error %v, want one and the hidden one named", shown, partial, err)
			}
		})
		t.Run(r.name+" nothing but hidden records", func(t *testing.T) {
			_, _, err := ask(t, `{"nodes":[null],"pageInfo":{}}`, "")
			wantError(t, err, "1 of the page's items null")
		})
		t.Run(r.name+" withheld", func(t *testing.T) {
			_, _, err := ask(t, `null`, "")
			wantError(t, err, "unknown rather than none", r.needs)
		})
		t.Run(r.name+" records withheld", func(t *testing.T) {
			_, _, err := ask(t, `{"nodes":null,"pageInfo":{}}`, "")
			wantError(t, err, "unknown rather than none", r.needs)
		})
		t.Run(r.name+" withheld with a reason", func(t *testing.T) {
			_, _, err := ask(t, `null`, `,`+denied)
			wantError(t, err, "you don't have permission", r.needs)
		})
	}
}

// TestReports_PagedBothWays_IsRefused verifies that a page asked for from both
// ends is refused before any request, by the name of the action.
func TestReports_PagedBothWays_IsRefused(t *testing.T) {
	both := toolutil.GraphQLCursorPaginationInput{First: new(1), Last: new(1)}
	refusals := make([]refusal, 0, len(pagedReads()))
	for _, r := range pagedReads() {
		refusals = append(refusals, refusal{r.name, func(ctx context.Context, client *gitlabclient.Client) error {
			_, _, err := r.ask(ctx, client, both)
			return err
		}, "first"})
	}
	wantRefusals(t, append(refusals, refusal{"violation_get", with(GetViolation, GetViolationInput{ViolationID: 31, GraphQLCursorPaginationInput: both}), opViolationGet}))
}

// TestReports_BadInput_IsRefusedBeforeAnyRequest verifies that what GitLab
// could not answer is refused by the name of its field.
func TestReports_BadInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	wantRefusals(t, []refusal{
		{"violations without a group", with(ListViolations, ListViolationsInput{GroupPath: " "}), "group_path"},
		{"violations of project zero", with(ListViolations, ListViolationsInput{GroupPath: "g", ProjectID: new(int64(0))}), "project_id"},
		{"violations of a negative control", with(ListViolations, ListViolationsInput{GroupPath: "g", ControlID: new(int64(-1))}), "control_id"},
		{"violations after no date", with(ListViolations, ListViolationsInput{GroupPath: "g", CreatedAfter: "soon"}), "created_after"},
		{"violations before no date", with(ListViolations, ListViolationsInput{GroupPath: "g", CreatedBefore: "soon"}), "created_before"},
		{"get without an ID", with(GetViolation, GetViolationInput{}), "violation_id"},
		{"update without an ID", with(UpdateViolation, UpdateViolationInput{Status: "RESOLVED"}), "violation_id"},
		{"update without a status", with(UpdateViolation, UpdateViolationInput{ViolationID: 31}), "status"},
		{"link without an ID", with(LinkViolationIssue, ViolationIssueInput{ProjectPath: "g/p", IssueIID: 5}), "violation_id"},
		{"link without a project", with(LinkViolationIssue, ViolationIssueInput{ViolationID: 31, IssueIID: 5}), "project_path"},
		{"link without an issue", with(LinkViolationIssue, ViolationIssueInput{ViolationID: 31, ProjectPath: "g/p"}), "issue_iid"},
		{"unlink without an issue", with(UnlinkViolationIssue, ViolationIssueInput{ViolationID: 31, ProjectPath: "g/p"}), "issue_iid"},
		{"statuses without a group", with(ListStatuses, ListStatusesInput{}), "group_path"},
		{"statuses of framework zero", with(ListStatuses, ListStatusesInput{GroupPath: "g", FrameworkID: new(int64(0))}), "framework_id"},
		{"project statuses without a project", with(ListProjectStatuses, ListProjectStatusesInput{}), "project_path"},
		{"project statuses of requirement zero", with(ListProjectStatuses, ListProjectStatusesInput{ProjectPath: "g/p", RequirementID: new(int64(0))}), "requirement_id"},
		{"control statuses without a project", with(ListControlStatuses, ListControlStatusesInput{}), "project_path"},
		{"control statuses of requirement zero", with(ListControlStatuses, ListControlStatusesInput{ProjectPath: "g/p", RequirementID: new(int64(0))}), "requirement_id"},
		{"coverage without a group", with(GetCoverage, GetCoverageInput{}), "group_path"},
	})
}

// TestCappedHint_IsSaidOnceAndOnlyWhenItCanBeTrue verifies when a report says
// that GitLab may have left records out: on the last page of a report it cuts,
// once the pages can add up to the cap.
func TestCappedHint_IsSaidOnceAndOnlyWhenItCanBeTrue(t *testing.T) {
	last := toolutil.GraphQLPaginationOutput{HasPreviousPage: true}
	tests := []struct {
		name   string
		capped bool
		page   toolutil.GraphQLPaginationOutput
		shown  int
		want   bool
	}{
		{"a report GitLab answers whole", false, last, reportCap, false},
		{"a page with another after it", true, toolutil.GraphQLPaginationOutput{HasNextPage: true}, reportCap, false},
		{"the last of several pages", true, last, 1, true},
		{"one page under the cap", true, toolutil.GraphQLPaginationOutput{}, reportCap - 1, false},
		{"one page at the cap", true, toolutil.GraphQLPaginationOutput{}, reportCap, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cappedHint(tt.capped, tt.page, tt.shown); (got != "") != tt.want {
				t.Errorf("cappedHint() = %q, want one %v", got, tt.want)
			}
		})
	}
	if got := cappedHint(true, last, 1); !strings.Contains(got, "at most 100 records") {
		t.Errorf("cappedHint() = %q, want it to name the cap", got)
	}
}

// TestReportDocuments_StayUnderTheComplexityLimit holds every document of the
// violations and the reports, at the largest page a caller may ask for, under
// the 250 points GitLab allows an authenticated caller.
func TestReportDocuments_StayUnderTheComplexityLimit(t *testing.T) {
	vars := map[string]any{"fullPath": "g", "id": "1", "first": 100}
	documents := map[string]string{
		"violation_list": queryListViolations, "violation_get": queryGetViolation, "control_status_list_project": queryListControlStatuses,
		"compliance_status_list":         toolutil.TrimGraphQLDocument(queryListStatuses, vars, flagNotApplicable),
		"compliance_status_list_project": toolutil.TrimGraphQLDocument(queryListProjectStatuses, vars, flagNotApplicable),
		"framework_coverage_get":         toolutil.TrimGraphQLDocument(queryCoverage, vars, flagNotApplicable),
		"violation_update":               mutationUpdateViolation,
		"violation_issue_link_create":    mutationLinkViolationIssue,
		"violation_issue_link_delete":    mutationUnlinkViolationIssue,
	}
	for name, document := range documents {
		t.Run(name, func(t *testing.T) {
			got, err := testutil.GitLabQueryComplexity(document, map[string]any{"first": 100})
			if err != nil {
				t.Fatalf("GitLabQueryComplexity() error = %v", err)
			}
			t.Logf("complexity %d", got)
			if got > 250 {
				t.Errorf("complexity = %d, want at most 250", got)
			}
		})
	}
}
