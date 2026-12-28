// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// wantMarkdown fails unless a render opens with want, which leaves out the
// next steps, and unless those hold every one of hints and no other line.
func wantMarkdown(t *testing.T, got, want string, hints ...string) {
	t.Helper()
	body, steps, _ := strings.Cut(got, "\n---\n")
	if body != want {
		t.Errorf("body = %s\nwant %s", body, want)
	}
	if lines := strings.Count(steps, "\n- "); lines != len(hints) {
		t.Errorf("%d next steps, want %d: %s", lines, len(hints), steps)
	}
	for _, hint := range hints {
		if !strings.Contains(steps, hint) {
			t.Errorf("next steps lack %q: %s", hint, steps)
		}
	}
}

// frameworkCard is the card of the framework of the tests.
const frameworkCard = "## Compliance Framework: SOC 2\n\n- **ID**: 7\n- **Description**: Audit\n- **Color**: `#112233`\n- **Default**: ✅\n" +
	"- **Updated**: 1 Dec 2026 10:00 UTC\n- **Page**: `/groups/my-group/-/security/compliance_dashboard/frameworks/7`\n"

// requirementTable is the table of the requirement of the tests.
const requirementTable = "\n### Requirements\n\n| ID | Requirement | Description | Controls |\n| --- | --- | --- | --- |\n" +
	"| 11 | Scanning | Scan it | scanner_sast_running (21), Vault (22) |\n"

// TestFormatFrameworkListMarkdown_RendersThePage verifies the table, the total
// rather than the page's length, the cursors, and what a page answered in part
// says.
func TestFormatFrameworkListMarkdown_RendersThePage(t *testing.T) {
	out := ListFrameworksOutput{Frameworks: []Framework{wantFramework()}, TotalCount: new(int64(30)), Pagination: wantPage()}
	const want = "## Compliance Frameworks (30)\n\n| ID | Name | Default | Description | Updated |\n| --- | --- | --- | --- | --- |\n" +
		"| 7 | SOC 2 | ✅ | Audit | 1 Dec 2026 10:00 UTC |\n\nShowing 1 items | next page cursor: `end` | prev page cursor: `start`\n"
	wantMarkdown(t, FormatFrameworkListMarkdown(out), want, actionFrameworkGet, actionProjectFrameworkSet)
	out.partial = "one hidden"
	wantMarkdown(t, FormatFrameworkListMarkdown(out), want, "one hidden", actionFrameworkGet, actionProjectFrameworkSet)
	if got := FormatFrameworkListMarkdown(ListFrameworksOutput{}); !strings.Contains(got, "No compliance frameworks found") {
		t.Errorf("an empty page = %q", got)
	}
}

// TestFormatFrameworkListMarkdown_UnknownTotal_IsSaid verifies a page of a
// release that does not count the frameworks: the heading does not give the
// page's length as the total when there is another page, and a next step says
// that the total is unknown. The only page there is holds all of them, so it
// has nothing to say.
func TestFormatFrameworkListMarkdown_UnknownTotal_IsSaid(t *testing.T) {
	const unknown = "how many match in all is unknown"
	for _, tt := range []struct {
		name    string
		page    toolutil.GraphQLPaginationOutput
		heading string
		said    bool
	}{
		{"another page", toolutil.GraphQLPaginationOutput{HasNextPage: true, EndCursor: "end"}, "## Compliance Frameworks (1 shown, more available)\n", true},
		{"the last of several", toolutil.GraphQLPaginationOutput{HasPreviousPage: true, StartCursor: "start"}, "## Compliance Frameworks (1)\n", true},
		{"the only one", toolutil.GraphQLPaginationOutput{}, "## Compliance Frameworks (1)\n", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatFrameworkListMarkdown(ListFrameworksOutput{Frameworks: []Framework{wantFramework()}, Pagination: tt.page})
			if !strings.HasPrefix(got, tt.heading) || strings.Contains(got, unknown) != tt.said {
				t.Errorf("render = %s\nwant the heading %q and the unknown total said: %v", got, tt.heading, tt.said)
			}
		})
	}
}

// TestFormatFrameworkMarkdown_UnknownPolicies_AreSaid verifies that a framework
// of a release that does not answer its security policies says that they are
// unknown, where silence would read as none.
func TestFormatFrameworkMarkdown_UnknownPolicies_AreSaid(t *testing.T) {
	out := GetFrameworkOutput{Framework: wantFramework(), SecurityPoliciesUnknown: true, Projects: []ProjectRef{}}
	wantMarkdown(t, FormatFrameworkMarkdown(out), frameworkCard+"- **Projects**: 0\n- **Security policies**: unknown before GitLab 19.0\n",
		actionFrameworkUpdate, actionFrameworkDelete)
}

// TestFormatFrameworkMarkdown_RendersItsParts verifies the card of a framework
// with every part and of one with none.
func TestFormatFrameworkMarkdown_RendersItsParts(t *testing.T) {
	bare := GetFrameworkOutput{Framework: wantFramework(), Projects: []ProjectRef{}}
	wantMarkdown(t, FormatFrameworkMarkdown(bare), frameworkCard+"- **Projects**: 0\n", actionFrameworkUpdate, actionFrameworkDelete)

	whole := GetFrameworkOutput{
		Framework: wantFramework(), Requirements: []FrameworkRequirement{wantRequirement()},
		SecurityPolicies:     []FrameworkPolicy{{Name: "SAST", Type: "scan", HasActiveProjects: new(false), Source: "my-group", Inherited: true}, {Name: "Old"}},
		MoreSecurityPolicies: true,
		Projects:             []ProjectRef{{ID: 42, FullPath: "my-group/app", WebURL: "https://gitlab.example.com/my-group/app"}},
		ProjectsCount:        3, partial: "one hidden",
	}
	want := frameworkCard + "- **Projects**: 3\n" + requirementTable +
		"\n### Security Policies\n\n| Name | Type | Source | Inherited | Active projects |\n| --- | --- | --- | --- | --- |\n| SAST | scan | my-group | ✅ | ❌ |\n| Old |  |  | ❌ |  |\n" +
		"\n### Projects\n\n| ID | Project |\n| --- | --- |\n| 42 | [my-group/app](https://gitlab.example.com/my-group/app) |\n\nShowing 1 items | no more pages\n"
	wantMarkdown(t, FormatFrameworkMarkdown(whole), want, "clickable links", "one hidden", "first 20 security policies", actionFrameworkUpdate, actionFrameworkDelete)
}

// TestFormatRequirementWriteMarkdown_ListsTheControls verifies the card of a
// requirement with an internal and an external control, whose table says what
// each checks, and of one with none.
func TestFormatRequirementWriteMarkdown_ListsTheControls(t *testing.T) {
	const card = "## Compliance Requirement: Scanning\n\n- **ID**: 11\n- **Description**: Scan it\n"
	out := RequirementWriteOutput{FrameworkRequirement: wantRequirement(), Warnings: []string{"first"}}
	wantMarkdown(t, FormatRequirementWriteMarkdown(out), card+"- **Warning**: first\n"+
		"\n### Controls\n\n| ID | Control | Type | Checks | Pinged |\n| --- | --- | --- | --- | --- |\n"+
		"| 21 | scanner_sast_running | internal | `{\"field\":\"scanner_sast_running\"}` |  |\n"+
		"| 22 | Vault | external | `https://audit.example.com/hook` | ✅ |\n", actionControlCreate, actionRequirementUpdate)
	out.Controls, out.Warnings = nil, nil
	wantMarkdown(t, FormatRequirementWriteMarkdown(out), card, actionControlCreate, actionRequirementUpdate)
}

// TestFormatControlWriteMarkdown_ShowsWhatItsTypeHas verifies that an internal
// control shows its expression and an external one its address and its ping.
func TestFormatControlWriteMarkdown_ShowsWhatItsTypeHas(t *testing.T) {
	controls := wantRequirement().Controls
	wantMarkdown(t, FormatControlWriteMarkdown(ControlWriteOutput{Control: controls[0]}),
		"## Compliance Control: scanner_sast_running\n\n- **ID**: 21\n- **Name**: `scanner_sast_running`\n- **Type**: internal\n- **Expression**: `{\"field\":\"scanner_sast_running\"}`\n",
		actionControlUpdate, actionControlDelete)
	wantMarkdown(t, FormatControlWriteMarkdown(ControlWriteOutput{Control: controls[1], Warnings: []string{"first"}}),
		"## Compliance Control: Vault\n\n- **ID**: 22\n- **Name**: `external_control`\n- **Type**: external\n- **Address**: `https://audit.example.com/hook`\n- **Pinged**: ✅\n- **Warning**: first\n",
		actionControlUpdate, actionControlDelete)
}

// TestFormatControlLibraryMarkdown_ListsTheChecks verifies the table of the
// checks and what an empty library says.
func TestFormatControlLibraryMarkdown_ListsTheChecks(t *testing.T) {
	out := ControlLibraryOutput{Controls: []LibraryControl{{ID: "has_forks", Name: "Forks exist", Expression: `{"field":"has_forks"}`}}}
	wantMarkdown(t, FormatControlLibraryMarkdown(out),
		"## Compliance Control Library (1)\n\n| ID | Checks | Expression |\n| --- | --- | --- |\n| `has_forks` | Forks exist | `{\"field\":\"has_forks\"}` |\n",
		actionControlCreate, actionRequirementCreate)
	if got := FormatControlLibraryMarkdown(ControlLibraryOutput{}); !strings.Contains(got, "No compliance controls found") {
		t.Errorf("an empty library = %q", got)
	}
}

// TestFormatFrameworkWrites_ShowTheWarnings verifies that what GitLab left
// undone is on the card of every framework write.
func TestFormatFrameworkWrites_ShowTheWarnings(t *testing.T) {
	const warnings = "- **Warning**: first\n- **Warning**: second\n"
	written := FrameworkWriteOutput{Framework: wantFramework()}
	wantMarkdown(t, FormatFrameworkWriteMarkdown(written), frameworkCard, actionFrameworkGet, actionFrameworkUpdate)
	written.Warnings = []string{"first", "second"}
	wantMarkdown(t, FormatFrameworkWriteMarkdown(written), frameworkCard+warnings, actionFrameworkGet, actionFrameworkUpdate)

	made := CreateFromTemplateOutput{FrameworkWriteOutput: written, Requirements: []FrameworkRequirement{wantRequirement()}}
	wantMarkdown(t, FormatFrameworkFromTemplateMarkdown(made), frameworkCard+warnings+requirementTable, actionProjectFrameworkSet, actionFrameworkUpdate)
}

// TestFormatProjectFrameworksMarkdown_NamesTheSet verifies a project with
// frameworks and one left with none.
func TestFormatProjectFrameworksMarkdown_NamesTheSet(t *testing.T) {
	const card = "## Compliance Frameworks of my-group/app\n\n- **Project ID**: 42\n- **Project**: [App](https://gitlab.example.com/my-group/app)\n"
	out := SetProjectFrameworksOutput{
		Project:    ProjectRef{ID: 42, Name: "App", FullPath: "my-group/app", WebURL: "https://gitlab.example.com/my-group/app"},
		Frameworks: []FrameworkRef{{ID: 7, Name: "SOC 2"}, {ID: 9, Name: "ISO"}},
		Warnings:   []string{"skipped"},
	}
	wantMarkdown(t, FormatProjectFrameworksMarkdown(out), card+"- **Frameworks**: SOC 2 (7), ISO (9)\n- **Warning**: skipped\n", "clickable links", actionFrameworkGet)
	out.Frameworks, out.Warnings = nil, nil
	wantMarkdown(t, FormatProjectFrameworksMarkdown(out), card+"- **Frameworks**: none\n", "clickable links", actionFrameworkGet)
	out.Project.WebURL = ""
	wantMarkdown(t, FormatProjectFrameworksMarkdown(out),
		"## Compliance Frameworks of my-group/app\n\n- **Project ID**: 42\n- **Project**: App\n- **Frameworks**: none\n", actionFrameworkGet)
}

// TestFormatTemplateListMarkdown_ListOrCard verifies the table of several
// templates, the card of one with its requirements, and none.
func TestFormatTemplateListMarkdown_ListOrCard(t *testing.T) {
	one := wantTemplate()
	const row = "| `soc2` | SOC 2 | 1 | SOC 2 requirements |\n"
	wantMarkdown(t, FormatTemplateListMarkdown(ListTemplatesOutput{Templates: []Template{one, one}}),
		"## Compliance Framework Templates (2)\n\n| ID | Name | Version | Description |\n| --- | --- | --- | --- |\n"+row+row, actionTemplateList, actionFrameworkFromTemplate)

	const card = "## Compliance Framework Template: SOC 2\n\n- **ID**: `soc2`\n- **Version**: 1\n- **Description**: SOC 2 requirements\n- **Color**: `#D03E38`\n"
	wantMarkdown(t, FormatTemplateListMarkdown(ListTemplatesOutput{Templates: []Template{one}}), card, actionFrameworkFromTemplate)
	one.Requirements = []TemplateRequirement{{Name: "Scanning", Description: "Scan it", Controls: []TemplateControl{{Name: "a"}, {Name: "b"}}}}
	wantMarkdown(t, FormatTemplateListMarkdown(ListTemplatesOutput{Templates: []Template{one}}),
		card+"\n### Requirements\n\n| Requirement | Description | Controls |\n| --- | --- | --- |\n| Scanning | Scan it | a, b |\n", actionFrameworkFromTemplate)

	if got := FormatTemplateListMarkdown(ListTemplatesOutput{}); !strings.Contains(got, "No compliance framework templates found") {
		t.Errorf("no template = %q", got)
	}
}
