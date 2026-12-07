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

// TestFormatMemberImportMarkdown_ListsMembersInOrder holds the reasons to
// username order, so the same answer renders the same text.
func TestFormatMemberImportMarkdown_ListsMembersInOrder(t *testing.T) {
	got := FormatMemberImportMarkdown(MemberImportOutput{Status: "error", MemberErrors: map[string]string{"zed": "late", "bob": "refused"}})
	if strings.Index(got, "bob") > strings.Index(got, "zed") {
		t.Errorf("bob listed after zed:\n%s", got)
	}
}
