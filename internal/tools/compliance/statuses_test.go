// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"
	"reflect"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// statusJSON is the status of a requirement as GitLab answers it, with more
// after its own fields, and wantStatus what it is published as.
func statusJSON(more string) string {
	return `{"id":"gid://gitlab/ComplianceManagement::ComplianceFramework::ProjectRequirementComplianceStatus/61","updatedAt":"2026-12-01T10:00:00Z","passCount":3,"failCount":1,"pendingCount":2,
		"project":` + projectRefJSON + `,"complianceFramework":{"id":"gid://gitlab/ComplianceManagement::Framework/7","name":"SOC 2"},
		"complianceRequirement":{"id":"gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirement/11","name":"Reviews"}` + more + `}`
}

func wantStatus(notApplicable *int64) RequirementStatus {
	return RequirementStatus{
		ID: 61, Project: wantProjectRef(), Framework: FrameworkRef{ID: 7, Name: "SOC 2"}, Requirement: RequirementRef{ID: 11, Name: "Reviews"},
		Passed: 3, Failed: 1, Pending: 2, NotApplicable: notApplicable, UpdatedAt: "2026-12-01T10:00:00Z",
	}
}

// statusRead is a list of statuses with its input bound.
type statusRead func(context.Context, *gitlabclient.Client) (ListStatusesOutput, error)

// TestStatusLists_SendTheirFilters verifies the filters and the order of both
// lists, what they publish, and which of them GitLab cuts.
func TestStatusLists_SendTheirFilters(t *testing.T) {
	const framework, requirement = "gid://gitlab/ComplianceManagement::Framework/7", "gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirement/11"
	group := func(input ListStatusesInput) statusRead {
		return func(ctx context.Context, client *gitlabclient.Client) (ListStatusesOutput, error) {
			return ListStatuses(ctx, client, input)
		}
	}
	project := func(input ListProjectStatusesInput) statusRead {
		return func(ctx context.Context, client *gitlabclient.Client) (ListStatusesOutput, error) {
			return ListProjectStatuses(ctx, client, input)
		}
	}
	tests := []struct {
		name   string
		read   statusRead
		capped bool
		want   map[string]any
	}{
		{"group", group(ListStatusesInput{GroupPath: " g "}), true, map[string]any{"fullPath": "g", "first": float64(20)}},
		{
			"group filtered",
			group(ListStatusesInput{
				GroupPath: "g", FrameworkID: new(int64(7)), RequirementID: new(int64(11)), OrderBy: "PROJECT",
				First: new(5), After: "c",
			}),
			true,
			map[string]any{"fullPath": "g", "first": float64(5), "after": "c", "orderBy": "PROJECT", "filters": map[string]any{"frameworkId": framework, "requirementId": requirement}},
		},
		{
			"group of one project", group(ListStatusesInput{GroupPath: "g", ProjectID: new(int64(42))}), false,
			map[string]any{"fullPath": "g", "first": float64(20), "filters": map[string]any{"projectId": "gid://gitlab/Project/42"}},
		},
		{"project", project(ListProjectStatusesInput{ProjectPath: " g/p "}), false, map[string]any{"fullPath": "g/p", "first": float64(20)}},
		{
			"project filtered",
			project(ListProjectStatusesInput{ProjectPath: "g/p", FrameworkID: new(int64(7)), RequirementID: new(int64(11)), OrderBy: "REQUIREMENT"}),
			false,
			map[string]any{"fullPath": "g/p", "first": float64(20), "orderBy": "REQUIREMENT", "filters": map[string]any{"frameworkId": framework, "requirementId": requirement}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, got := serve(t, reply{field: "notApplicableCount", body: `{"data":{"owner":{"list":{"nodes":[` + statusJSON(`,"notApplicableCount":0`) + `],` + pageJSON + `}}}}`})
			out, err := tt.read(t.Context(), client)
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if want := (ListStatusesOutput{Statuses: []RequirementStatus{wantStatus(new(int64(0)))}, Pagination: wantPage(), capped: tt.capped}); !reflect.DeepEqual(out, want) {
				t.Errorf("out = %+v, want %+v", out, want)
			}
			if !reflect.DeepEqual((*got)[0].Variables, tt.want) {
				t.Errorf("variables = %#v, want %#v", (*got)[0].Variables, tt.want)
			}
		})
	}
}

// notApplicableUndefined is the answer of a release before 19.6 to a document
// that selects a count it does not have.
const notApplicableUndefined = `{"errors":[{"message":"Field 'notApplicableCount' doesn't exist","extensions":{"code":"undefinedField"}}]}`

// TestStatusLists_OlderRelease_AreReadWithoutTheNewerCount verifies that a
// release before 19.6 is asked again without the count it lacks, and that the
// status then carries none rather than a zero.
func TestStatusLists_OlderRelease_AreReadWithoutTheNewerCount(t *testing.T) {
	reads := map[string]statusRead{
		"group": func(ctx context.Context, client *gitlabclient.Client) (ListStatusesOutput, error) {
			return ListStatuses(ctx, client, ListStatusesInput{GroupPath: "g"})
		},
		"project": func(ctx context.Context, client *gitlabclient.Client) (ListStatusesOutput, error) {
			return ListProjectStatuses(ctx, client, ListProjectStatusesInput{ProjectPath: "g/p"})
		},
	}
	for name, ask := range reads {
		t.Run(name, func(t *testing.T) {
			client, got := serve(
				t,
				reply{field: "notApplicableCount", body: notApplicableUndefined},
				reply{field: "pendingCount", body: `{"data":{"owner":{"list":{"nodes":[` + statusJSON("") + `],"pageInfo":{}}}}}`},
			)
			out, err := ask(t.Context(), client)
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if want := []RequirementStatus{wantStatus(nil)}; !reflect.DeepEqual(out.Statuses, want) {
				t.Errorf("Statuses = %+v, want %+v", out.Statuses, want)
			}
			if strings.Contains((*got)[1].Query, "notApplicableCount") {
				t.Errorf("the second document still selects notApplicableCount: %s", (*got)[1].Query)
			}
		})
	}
}

// TestListControlStatuses_SendsItsFilter verifies the filter under the name
// GitLab gives it here, and what a control's status is published as.
func TestListControlStatuses_SendsItsFilter(t *testing.T) {
	const requirement = "gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirement/11"
	tests := []struct {
		name  string
		input ListControlStatusesInput
		want  map[string]any
	}{
		{"none", ListControlStatusesInput{ProjectPath: " g/p "}, map[string]any{"fullPath": "g/p", "first": float64(20)}},
		{"one requirement", ListControlStatusesInput{ProjectPath: "g/p", RequirementID: new(int64(11))}, map[string]any{
			"fullPath": "g/p", "first": float64(20), "filters": map[string]any{"complianceRequirementId": requirement},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, got := serve(t, reply{field: "complianceControlStatus(", body: `{"data":{"owner":{"list":{"nodes":[
				{"id":"gid://gitlab/Status/71","status":"FAIL","updatedAt":"2026-12-01T10:00:00Z","complianceRequirementsControl":` + controlRefJSON + `}],` + pageJSON + `}}}}`})
			out, err := ListControlStatuses(t.Context(), client, tt.input)
			if err != nil {
				t.Fatalf("ListControlStatuses() error = %v", err)
			}
			want := ListControlStatusesOutput{
				Statuses:   []ControlStatus{{ID: 71, Status: "FAIL", UpdatedAt: "2026-12-01T10:00:00Z", Control: wantControlRef()}},
				Pagination: wantPage(),
			}
			if !reflect.DeepEqual(out, want) {
				t.Errorf("out = %+v, want %+v", out, want)
			}
			if !reflect.DeepEqual((*got)[0].Variables, tt.want) {
				t.Errorf("variables = %#v, want %#v", (*got)[0].Variables, tt.want)
			}
		})
	}
}

// TestFormatStatusListMarkdown_RendersThePage verifies the table, a count a
// release lacks, and that only a report GitLab cuts says so.
func TestFormatStatusListMarkdown_RendersThePage(t *testing.T) {
	const row = "| [my-group/app](https://gitlab.example.com/my-group/app) | SOC 2 (7) | Reviews (11) | 3 | 1 | 2 | "
	const table = "## Compliance Statuses (2)\n\n| Project | Framework | Requirement | Passed | Failed | Pending | Not applicable | Updated |\n| --- | --- | --- | --- | --- | --- | --- | --- |\n" +
		row + "4 | 1 Dec 2026 10:00 UTC |\n" + row + " | 1 Dec 2026 10:00 UTC |\n\nShowing 2 items | prev page cursor: `start`\n"
	out := ListStatusesOutput{
		Statuses:   []RequirementStatus{wantStatus(new(int64(4))), wantStatus(nil)},
		Pagination: toolutil.GraphQLPaginationOutput{HasPreviousPage: true, StartCursor: "start"},
	}
	wantMarkdown(t, FormatStatusListMarkdown(out), table, "clickable links", actionControlStatusList, actionFrameworkGet)
	out.capped, out.partial = true, "one hidden"
	wantMarkdown(t, FormatStatusListMarkdown(out), table, "clickable links", "one hidden", "at most 100 records", actionControlStatusList, actionFrameworkGet)
	if got := FormatStatusListMarkdown(ListStatusesOutput{}); !strings.Contains(got, "No compliance statuses found") {
		t.Errorf("an empty page = %q", got)
	}
}

// TestFormatControlStatusListMarkdown_RendersThePage verifies the table, with
// a control whose place GitLab does not show.
func TestFormatControlStatusListMarkdown_RendersThePage(t *testing.T) {
	out := ListControlStatusesOutput{Statuses: []ControlStatus{
		{ID: 71, Status: "FAIL", UpdatedAt: "2026-12-01T10:00:00Z", Control: wantControlRef()},
		{ID: 72, Status: "PENDING", UpdatedAt: "2026-12-01T10:00:00Z", Control: ControlRef{ID: 22, Name: "external_control", ControlType: "external", ExternalControlName: "Vault"}},
	}, partial: "one hidden"}
	wantMarkdown(t, FormatControlStatusListMarkdown(out),
		"## Compliance Control Statuses (2)\n\n| Control | Status | Type | Requirement | Framework | Updated |\n| --- | --- | --- | --- | --- | --- |\n"+
			"| minimum_approvals_required_2 | FAIL | internal | Reviews (11) | SOC 2 (7) | 1 Dec 2026 10:00 UTC |\n"+
			"| Vault | PENDING | external |  |  | 1 Dec 2026 10:00 UTC |\n\nShowing 2 items | no more pages\n",
		"one hidden", actionControlLibrary, actionFrameworkGet)
	if got := FormatControlStatusListMarkdown(ListControlStatusesOutput{}); !strings.Contains(got, "No compliance control statuses found") {
		t.Errorf("an empty page = %q", got)
	}
}
