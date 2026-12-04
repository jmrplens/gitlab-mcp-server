// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the card of one group approval rule and the table
// of a page, their escaping and the approvers they name, and the empty page.
package groupapprovalrules

import (
	"strings"
	"testing"
)

// TestFormatMarkdown covers both renderings.
func TestFormatMarkdown(t *testing.T) {
	rule := Output{
		ID: 3, Name: "sec|urity", RuleType: "regular", ApprovalsRequired: 2,
		Users:  []RuleUserOutput{{ID: 7, Username: "jdoe"}},
		Groups: []RuleGroupOutput{{ID: 9, Name: "sec", FullPath: "acme/sec"}, {ID: 10, Name: "ops"}},
	}
	cases := map[string]struct {
		text string
		want []string
	}{
		"card":  {FormatOutputMarkdown(rule), []string{"Group Approval Rule: sec", "jdoe, acme/sec, ops", actionUpdate}},
		"table": {FormatListMarkdown(ListOutput{Rules: []Output{rule}}), []string{"Group Approval Rules", "sec&#124;urity", "jdoe, acme/sec, ops", actionCreate}},
		"empty": {FormatListMarkdown(ListOutput{}), []string{"No group approval rules"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			for _, want := range tc.want {
				t.Run(want, func(t *testing.T) {
					if !strings.Contains(tc.text, want) {
						t.Errorf("%s lacks %q:\n%s", name, want, tc.text)
					}
				})
			}
		})
	}
}
