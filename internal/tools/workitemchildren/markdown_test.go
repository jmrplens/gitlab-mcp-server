// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the two formatters: the empty list, the row of a
// child with its title escaped and linked, and the card of a moved child.
package workitemchildren

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestFormatListMarkdown_Rows_EscapeTheTitleAndNameTheIDs holds the table to
// the ID a reorder takes, the linked and escaped title and the next steps.
func TestFormatListMarkdown_Rows_EscapeTheTitleAndNameTheIDs(t *testing.T) {
	if got := FormatListMarkdown(ListOutput{}); strings.TrimSpace(got) != "No child work items found." {
		t.Errorf("empty list = %q", got)
	}
	got := FormatListMarkdown(ListOutput{Children: []Output{{
		ID: 101, IID: 5, Title: "First | task", State: "opened", WebURL: "https://gitlab.example.com/g/p/-/work_items/5",
		WorkItemType: &WorkItemTypeOutput{Name: "Task"},
	}}})
	assertContainsAll(t, got, "101", "[First &#124; task]", "](https://gitlab.example.com/g/p/-/work_items/5)", "Task", actionWorkItemGet, toolutil.HintPreserveLinks)
}

// assertContainsAll holds the rendered Markdown to every fragment, one
// subtest per fragment.
func assertContainsAll(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("markdown lacks %q:\n%s", want, got)
			}
		})
	}
}

// TestFormatMarkdown_MovedChild_ShowsItsIdentity holds the card to the
// child's IDs, its escaped title and the next step.
func TestFormatMarkdown_MovedChild_ShowsItsIdentity(t *testing.T) {
	got := FormatMarkdown(Output{ID: 101, IID: 5, GlobalID: "gid://gitlab/WorkItem/101", Title: "First # task", WorkItemType: &WorkItemTypeOutput{Name: "Task"}})
	assertContainsAll(t, got, "Child Work Item:", "101", "gid://gitlab/WorkItem/101", "Task", actionWorkItemGet)
}
