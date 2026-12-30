// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_settings_test.go covers the formatters of the approval settings,
// webhook events, locations and member import: what each renders, the empty
// states, the escaping of what GitLab authored and the next step each hints.
package projects

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestSettingsFormatters_RenderWhatTheyWereGiven holds each formatter to the
// values it must show, escaped where GitLab authored them, and to its hint.
func TestSettingsFormatters_RenderWhatTheyWereGiven(t *testing.T) {
	rule := ApprovalSettingRuleOutput{
		ID: 7, Name: "Sec|urity", RuleType: "report_approver", ReportType: "scan_finding", ApprovalsRequired: 2,
		Users: []*toolutil.BasicUserOutput{{Username: "alice"}}, Groups: []*ApprovalGroupOutput{{FullPath: "org/sec", Name: "sec"}},
		Approvers: []*toolutil.BasicUserOutput{{Username: "alice"}}, Scanners: []string{"sast"}, SeverityLevels: []string{"high"},
	}
	tests := []struct {
		name string
		got  string
		want []string
	}{
		{
			name: "settings", got: FormatApprovalSettingsMarkdown(ApprovalSettingsOutput{Rules: []ApprovalSettingRuleOutput{rule}, FallbackApprovalsRequired: 1}),
			want: []string{"Approval Settings", "Sec&#124;urity", "report_approver", "alice", "project.approval_setting_rule_create"},
		},
		{
			name: "settings without rules", got: FormatApprovalSettingsMarkdown(ApprovalSettingsOutput{}),
			want: []string{"no approval rule"},
		},
		{
			name: "rule", got: FormatApprovalSettingRuleMarkdown(rule),
			want: []string{"Approval Rule", "scan_finding", "sast", "high", actionApprovalSettingGet},
		},
		{
			name: "events", got: FormatHookEventListMarkdown(HookEventListOutput{Events: []HookEventOutput{
				{ID: 1, Trigger: "push|hooks", ResponseStatus: "internal error", ExecutionDuration: 1.5, CreatedAt: "2026-12-01T10:00:00Z"},
			}}),
			want: []string{"Webhook Events", "push&#124;hooks", "internal error", "1.50", actionHookEventResend},
		},
		{
			name: "no events", got: FormatHookEventListMarkdown(HookEventListOutput{}),
			want: []string{"webhook events"},
		},
		{
			name: "resend", got: FormatHookEventResendMarkdown(HookEventResendOutput{HookID: 9, HookEventID: 1, ResponseStatus: "200"}),
			want: []string{"Webhook Event 1 Resent", "200", actionHookEventList},
		},
		{
			name: "locations", got: FormatLocationListMarkdown(LocationListOutput{Locations: []LocationOutput{
				{ID: 3, FullName: "Security", FullPath: "org/se|c", WebURL: "https://gitlab.example.com/org/sec"},
			}}),
			want: []string{"[Security](https://gitlab.example.com/org/sec)", "org/se&#124;c", toolutil.HintPreserveLinks},
		},
		{
			name: "no locations", got: FormatLocationListMarkdown(LocationListOutput{}),
			want: []string{"locations"},
		},
		{
			name: "no share locations", got: FormatLocationListMarkdown(LocationListOutput{emptyHint: hintShareLocationsEmpty}),
			want: []string{"locations", "Maintainer role", "group-sharing lock"},
		},
		{
			name: "import", got: FormatMemberImportMarkdown(MemberImportOutput{
				Status: "error", TotalMembersCount: 2, MemberErrors: map[string]string{"zed": "late", "bob": "re|fused"},
			}),
			want: []string{"Member Import", "error", "Members not imported", "re&#124;fused", actionProjectMembers},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.want {
				if !strings.Contains(tt.got, want) {
					t.Errorf("markdown lacks %q:\n%s", want, tt.got)
				}
			}
		})
	}
}

// TestApprovalSettingsMarkdown_ApproverGroups_NameGroupGet verifies the next
// step the approval settings of a project and one of their rules add for the
// approver groups the rules embed, the same compact rows an approval rule
// embeds: group.get with the first group that carries an ID, found past a rule
// with no group, a null entry and a group without an ID, and no such step when
// no group of any rule carries one.
func TestApprovalSettingsMarkdown_ApproverGroups_NameGroupGet(t *testing.T) {
	const (
		settingsHints = "\n---\n💡 **Next steps:**\n" +
			"- Use action 'project.approval_setting_rule_create' to add a rule\n"
		ruleHints = "\n---\n💡 **Next steps:**\n" +
			"- Use action 'project.approval_setting_get' to read every rule of the project\n"
	)
	for _, tc := range []struct {
		name   string
		groups []*ApprovalGroupOutput
		names  string
		hint   string
	}{
		{
			name:   "a group with an ID",
			groups: []*ApprovalGroupOutput{nil, {Name: "unnamed"}, {ID: 31, Name: "sec"}, {ID: 32, Name: "qa"}},
			names:  "unnamed, sec, qa",
			hint:   strings.Replace(approverGroupHint, "%s", "31", 1),
		},
		{name: "no group with an ID", groups: []*ApprovalGroupOutput{nil, {Name: "unnamed"}}, names: "unnamed"},
	} {
		rule := ApprovalSettingRuleOutput{ID: 7, Name: "Security", RuleType: "regular", ApprovalsRequired: 2, Groups: tc.groups}
		t.Run("settings/"+tc.name, func(t *testing.T) {
			got := FormatApprovalSettingsMarkdown(ApprovalSettingsOutput{Rules: []ApprovalSettingRuleOutput{
				{ID: 6, Name: "Any", RuleType: "any_approver", ApprovalsRequired: 1}, rule,
			}})
			want := "## Approval Settings\n\n" +
				"- **Fallback approvals required**: 0\n\n" +
				"### Rules\n\n" +
				"| ID | Name | Type | Approvals | All Protected | Users | Groups |\n" +
				"| --- | --- | --- | --- | --- | --- | --- |\n" +
				"| 6 | Any | any_approver | 1 | ❌ |  |  |\n" +
				"| 7 | Security | regular | 2 | ❌ |  | " + tc.names + " |\n" + settingsHints + tc.hint
			if got != want {
				t.Errorf("FormatApprovalSettingsMarkdown()\n got: %q\nwant: %q", got, want)
			}
		})
		t.Run("rule/"+tc.name, func(t *testing.T) {
			got := FormatApprovalSettingRuleMarkdown(rule)
			want := "## Approval Rule: Security\n\n" +
				"- **ID**: 7\n" +
				"- **Approvals Required**: 2\n" +
				"- **Rule Type**: regular\n" +
				"- **Applies to all protected branches**: ❌\n" +
				"- **Groups**: " + tc.names + "\n" + ruleHints + tc.hint
			if got != want {
				t.Errorf("FormatApprovalSettingRuleMarkdown()\n got: %q\nwant: %q", got, want)
			}
		})
	}
}

// TestFormatMemberImportMarkdown_EveryMemberImported_NamesNoneLeftOut holds a
// complete import to a card without the table of members left out.
func TestFormatMemberImportMarkdown_EveryMemberImported_NamesNoneLeftOut(t *testing.T) {
	got := FormatMemberImportMarkdown(MemberImportOutput{Status: "success", TotalMembersCount: 2})
	if strings.Contains(got, "Members not imported") {
		t.Errorf("a complete import names members left out:\n%s", got)
	}
}

// TestFormatMemberImportMarkdown_ListsMembersInOrder holds the reasons to
// username order, so the same answer renders the same text.
func TestFormatMemberImportMarkdown_ListsMembersInOrder(t *testing.T) {
	got := FormatMemberImportMarkdown(MemberImportOutput{Status: "error", MemberErrors: map[string]string{"zed": "late", "bob": "refused"}})
	if strings.Index(got, "bob") > strings.Index(got, "zed") {
		t.Errorf("bob listed after zed:\n%s", got)
	}
}
