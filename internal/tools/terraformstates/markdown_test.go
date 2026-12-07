// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the cards and tables of the state file and
// protection rule actions: what each shows, what it leaves to the structured
// output, and the escaping of the values GitLab authored.
package terraformstates

import (
	"strings"
	"testing"
)

// TestFormatStateFileMarkdown_NeverShowsTheDocument holds the download card
// to naming what was downloaded, in each of its three cases, and never
// printing the document, which can hold secrets.
func TestFormatStateFileMarkdown_NeverShowsTheDocument(t *testing.T) {
	tests := []struct {
		name string
		out  StateFileOutput
		want []string
	}{
		{
			name: "latest text", out: StateFileOutput{ProjectID: "1", Name: "prod", SizeBytes: 12, Content: `{"secret":1}`},
			want: []string{"Terraform State: prod", "latest", "12 bytes", "structured output's content"},
		},
		{
			name: "version base64", out: StateFileOutput{ProjectID: "1", Name: "prod", Serial: 4, SizeBytes: 2, ContentBase64: "//4="},
			want: []string{"**Serial**: 4", "content_base64"},
		},
		{
			name: "empty", out: StateFileOutput{ProjectID: "1", Name: "prod"},
			want: []string{"holds no version yet"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := FormatStateFileMarkdown(tt.out)
			for _, want := range tt.want {
				if !strings.Contains(md, want) {
					t.Errorf("markdown lacks %q:\n%s", want, md)
				}
			}
			if strings.Contains(md, `{"secret":1}`) || strings.Contains(md, "//4=") {
				t.Errorf("markdown shows the document:\n%s", md)
			}
		})
	}
}

// TestFormatWriteMarkdown_PointsToTheDownload holds the write card to its
// outcome and next step.
func TestFormatWriteMarkdown_PointsToTheDownload(t *testing.T) {
	md := FormatWriteMarkdown(WriteOutput{Success: true, Message: "State 'prod' written", Name: "prod"})
	if !strings.Contains(md, "State 'prod' written") || !strings.Contains(md, actionTerraformStateDownload) {
		t.Errorf("markdown = %s", md)
	}
}

// TestFormatProtectionRuleMarkdown_ShowsEveryField holds the rule card and
// the delete card to the fields they show.
func TestFormatProtectionRuleMarkdown_ShowsEveryField(t *testing.T) {
	md := FormatProtectionRuleMarkdown(ProtectionRuleOutput{ID: 1, ProjectID: 4, StateName: "prod", MinimumAccessLevelForWrite: "owner", AllowedFrom: "ci_only"})
	for _, want := range []string{"#1", "prod", "owner", "ci_only", actionProtectionRuleList} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown lacks %q:\n%s", want, md)
			}
		})
	}
	deleted := FormatProtectionRuleDeleteMarkdown(ProtectionRuleDeleteOutput{Success: true, Message: "deleted"})
	if !strings.Contains(deleted, "deleted") || !strings.Contains(deleted, actionProtectionRuleList) {
		t.Errorf("delete markdown = %s", deleted)
	}
}

// TestFormatProtectionRuleListMarkdown_EscapesTheStateName holds the table to
// a row per rule with a state name GitLab authored escaped, and to the empty
// message when there is none.
func TestFormatProtectionRuleListMarkdown_EscapesTheStateName(t *testing.T) {
	md := FormatProtectionRuleListMarkdown(ProtectionRuleListOutput{Rules: []ProtectionRuleOutput{
		{ID: 7, StateName: "a|b", MinimumAccessLevelForWrite: "maintainer", AllowedFrom: "anywhere"},
	}})
	if !strings.Contains(md, "| 7 | a&#124;b |") {
		t.Errorf("markdown = %s, want the escaped state name in row 7", md)
	}
	if empty := FormatProtectionRuleListMarkdown(ProtectionRuleListOutput{}); !strings.Contains(empty, "No Terraform state protection rules") {
		t.Errorf("empty markdown = %s", empty)
	}
}
