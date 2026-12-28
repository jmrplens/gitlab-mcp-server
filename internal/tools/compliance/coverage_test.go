// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"reflect"
	"strings"
	"testing"
)

// The five parts of an overview as GitLab answers them. The counts carry the
// field of 19.6 where notApplicable is written.
const (
	summaryJSON      = `"complianceFrameworkCoverageSummary":{"totalProjects":9,"coveredCount":4}`
	requirementsJSON = `"complianceRequirementCoverage":{"passed":5,"failed":1,"pending":2,"notApplicable":0}`
	controlsJSON     = `"complianceRequirementControlCoverage":{"passed":8,"failed":3,"pending":4,"notApplicable":6}`
	detailsJSON      = `"complianceFrameworksCoverageDetails":{"nodes":[{"coveredCount":4,"framework":{"id":"gid://gitlab/ComplianceManagement::Framework/7","name":"SOC 2"}}],"pageInfo":{"hasNextPage":true}}`
	attentionJSON    = `"complianceFrameworksNeedingAttention":{"nodes":[{"projectsCount":2,"requirementsCount":3,"framework":{"id":"gid://gitlab/ComplianceManagement::Framework/9","name":"ISO"},
		"requirementsWithoutControls":[{"id":"gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirement/12","name":"Backups"}]}],"pageInfo":{"hasNextPage":false}}`
)

// coverageAnswer is the answer of an overview made of parts.
func coverageAnswer(parts ...string) string {
	return `{"data":{"group":{` + strings.Join(parts, ",") + `}}}`
}

// wantCoverage is what the five parts are published as.
func wantCoverage() GetCoverageOutput {
	return GetCoverageOutput{
		ActiveProjects: 9, CoveredProjects: 4,
		Requirements:   &CoverageCounts{Passed: 5, Failed: 1, Pending: 2, NotApplicable: new(int64(0))},
		Controls:       &CoverageCounts{Passed: 8, Failed: 3, Pending: 4, NotApplicable: new(int64(6))},
		Frameworks:     []FrameworkCoverage{{ID: 7, Name: "SOC 2", CoveredProjects: 4}},
		MoreFrameworks: true,
		NeedingAttention: []FrameworkAttention{{
			ID: 9, Name: "ISO", ProjectsCount: 2, RequirementsCount: 3,
			RequirementsWithoutControls: []RequirementRef{{ID: 12, Name: "Backups"}},
		}},
	}
}

// TestGetCoverage_PublishesTheOverview verifies the five parts of the overview
// and that one request reads them.
func TestGetCoverage_PublishesTheOverview(t *testing.T) {
	client, got := serve(t, reply{field: "notApplicable", body: coverageAnswer(summaryJSON, requirementsJSON, controlsJSON, detailsJSON, attentionJSON)})
	out, err := GetCoverage(t.Context(), client, GetCoverageInput{GroupPath: " my-group "})
	if err != nil {
		t.Fatalf("GetCoverage() error = %v", err)
	}
	if want := wantCoverage(); !reflect.DeepEqual(out, want) {
		t.Errorf("out = %+v, want %+v", out, want)
	}
	if want := map[string]any{"fullPath": "my-group"}; !reflect.DeepEqual((*got)[0].Variables, want) {
		t.Errorf("variables = %#v, want %#v", (*got)[0].Variables, want)
	}
}

// TestGetCoverage_OlderRelease_IsReadWithoutTheNewerCount verifies that a
// release before 19.6 is asked again without the count it lacks.
func TestGetCoverage_OlderRelease_IsReadWithoutTheNewerCount(t *testing.T) {
	client, got := serve(
		t,
		reply{field: "notApplicable", body: `{"errors":[{"message":"Field 'notApplicable' doesn't exist","extensions":{"code":"undefinedField"}}]}`},
		reply{field: "pending", body: coverageAnswer(summaryJSON, `"complianceRequirementCoverage":{"passed":5}`, `"complianceRequirementControlCoverage":{"passed":8}`, detailsJSON, attentionJSON)},
	)
	out, err := GetCoverage(t.Context(), client, GetCoverageInput{GroupPath: "g"})
	if err != nil {
		t.Fatalf("GetCoverage() error = %v", err)
	}
	if want := (&CoverageCounts{Passed: 5}); !reflect.DeepEqual(out.Requirements, want) || out.partial != "" {
		t.Errorf("Requirements = %+v partial %q, want %+v", out.Requirements, out.partial, want)
	}
	if strings.Contains((*got)[1].Query, "notApplicable") {
		t.Errorf("the second document still selects notApplicable: %s", (*got)[1].Query)
	}
}

// attentionWith is the part of what needs attention with one framework whose
// requirements without controls are as given.
func attentionWith(requirements string) string {
	return `"complianceFrameworksNeedingAttention":{"nodes":[{"projectsCount":2,"requirementsCount":3,"framework":{"id":"gid://gitlab/ComplianceManagement::Framework/9","name":"ISO"},"requirementsWithoutControls":` + requirements + `}],"pageInfo":{"hasNextPage":false}}`
}

// TestGetCoverage_HiddenPart_IsCounted verifies that a part GitLab answers null
// is counted and left out, and never read as zeros or as an empty list with
// nothing said of it.
func TestGetCoverage_HiddenPart_IsCounted(t *testing.T) {
	tests := []struct {
		name  string
		parts []string
		want  string
	}{
		{"the requirements", []string{controlsJSON, detailsJSON, attentionJSON}, "answered 1 of"},
		{"the controls", []string{requirementsJSON, detailsJSON, attentionJSON}, "answered 1 of"},
		{"the frameworks", []string{requirementsJSON, controlsJSON, attentionJSON}, "answered 1 of"},
		{"what needs attention", []string{requirementsJSON, controlsJSON, detailsJSON}, "answered 1 of"},
		{"every part but the summary", nil, "answered 4 of"},
		{"two frameworks", []string{requirementsJSON, controlsJSON, `"complianceFrameworksCoverageDetails":{"nodes":[null,null],"pageInfo":{}}`, attentionJSON}, "answered 2 of"},
		{"the list of frameworks", []string{requirementsJSON, controlsJSON, `"complianceFrameworksCoverageDetails":{"nodes":null,"pageInfo":{}}`, attentionJSON}, "answered 1 of"},
		{"two requirements nothing checks", []string{requirementsJSON, controlsJSON, detailsJSON, attentionWith(`[null,null]`)}, "answered 2 of"},
		{"the requirements nothing checks", []string{requirementsJSON, controlsJSON, detailsJSON, attentionWith(`null`)}, "answered 1 of"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := serve(t, reply{field: "complianceFrameworkCoverageSummary", body: coverageAnswer(append([]string{summaryJSON}, tt.parts...)...)})
			out, err := GetCoverage(t.Context(), client, GetCoverageInput{GroupPath: "g"})
			if err != nil || !strings.Contains(out.partial, tt.want) {
				t.Errorf("partial = %q, error = %v, want %q", out.partial, err, tt.want)
			}
			if out.Frameworks == nil || out.NeedingAttention == nil {
				t.Errorf("out = %+v, want lists rather than nil", out)
			}
		})
	}
}

// TestGetCoverage_Withheld_SaysWhoMayReadIt verifies that a group whose
// overview GitLab does not show is an error, never an overview of zeros.
func TestGetCoverage_Withheld_SaysWhoMayReadIt(t *testing.T) {
	client, _ := serve(t, reply{field: "complianceFrameworkCoverageSummary", body: `{"data":{"group":{}}}`})
	_, err := GetCoverage(t.Context(), client, GetCoverageInput{GroupPath: "g"})
	wantError(t, err, opCoverageGet, "unknown rather than none", needsCoverage)
}

// TestFormatCoverageMarkdown_RendersTheOverview verifies the card with every
// part, with one of the counts alone, and with none.
func TestFormatCoverageMarkdown_RendersTheOverview(t *testing.T) {
	const card = "## Compliance Coverage\n\n- **Active projects**: 9\n- **Projects with a framework**: 4\n"
	const states = "\n### States\n\n| Of | Passed | Failed | Pending | Not applicable |\n| --- | --- | --- | --- | --- |\n"
	const requirements, controls = "| Requirements | 5 | 1 | 2 | 0 |\n", "| Controls | 8 | 3 | 4 | 6 |\n"
	whole := wantCoverage()
	whole.partial = "one hidden"
	wantMarkdown(t, FormatCoverageMarkdown(whole), card+states+requirements+controls+
		"\n### Frameworks\n\n| ID | Framework | Projects |\n| --- | --- | --- |\n| 7 | SOC 2 | 4 |\n"+
		"\n### Needing Attention\n\n| ID | Framework | Projects | Requirements | Requirements without controls |\n| --- | --- | --- | --- | --- |\n| 9 | ISO | 2 | 3 | Backups (12) |\n",
		"one hidden", "first 100 frameworks", actionStatusList, actionFrameworkUpdate)

	tests := []struct {
		name string
		out  GetCoverageOutput
		want string
		more bool
	}{
		{"nothing else", GetCoverageOutput{}, card, false},
		{"requirements alone", GetCoverageOutput{Requirements: whole.Requirements}, card + states + requirements, false},
		{"controls alone", GetCoverageOutput{Controls: whole.Controls, MoreNeedingAttention: true}, card + states + controls, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.out.ActiveProjects, tt.out.CoveredProjects = 9, 4
			hints := []string{actionStatusList, actionFrameworkUpdate}
			if tt.more {
				hints = append(hints, "first 100 frameworks")
			}
			wantMarkdown(t, FormatCoverageMarkdown(tt.out), tt.want, hints...)
		})
	}
}
