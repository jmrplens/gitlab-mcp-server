// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the nine list formatters: the empty message, the
// rows each writes with what GitLab authored escaped, the link a row carries
// and the next steps each names.
package workitemrelations

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestFormatters_EmptyPage_SayNothingWasFound holds every formatter to the
// one sentence an empty list renders.
func TestFormatters_EmptyPage_SayNothingWasFound(t *testing.T) {
	tests := []struct {
		name, got, want string
	}{
		{"award emoji", FormatAwardEmojiListMarkdown(AwardEmojiListOutput{}), "No emoji reactions found."},
		{"closing", FormatClosingMergeRequestListMarkdown(ClosingMergeRequestListOutput{}), "No merge requests that close this work item found."},
		{"related", FormatRelatedMergeRequestListMarkdown(RelatedMergeRequestListOutput{}), "No merge requests related to this work item found."},
		{"todos", FormatTodoListMarkdown(TodoListOutput{}), "No to-do items on this work item found."},
		{"emails", FormatEmailParticipantListMarkdown(EmailParticipantListOutput{}), "No email participants found."},
		{"flags", FormatFeatureFlagListMarkdown(FeatureFlagListOutput{}), "No feature flags linked to this work item found."},
		{"linked items", FormatLinkedItemListMarkdown(LinkedItemListOutput{}), "No linked items found."},
		{"linked resources", FormatLinkedResourceListMarkdown(LinkedResourceListOutput{}), "No linked resources found."},
		{"branches", FormatRelatedBranchListMarkdown(RelatedBranchListOutput{}), "No branches related to this work item found."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if strings.TrimSpace(tt.got) != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}

// TestFormatters_Rows_EscapeWhatGitLabAuthoredAndNameTheNextStep renders one
// row of each list whose GitLab-authored text carries a pipe, and holds the
// table to the escaped cell and the next step each names.
func TestFormatters_Rows_EscapeWhatGitLabAuthoredAndNameTheNextStep(t *testing.T) {
	user := &UserOutput{ID: 1, Username: "ro|ot"}
	mr := MergeRequestOutput{ID: 31, IID: 3, ProjectID: 5, Title: "Fix | bug", State: "opened", Author: user, SourceBranch: "fi|x", WebURL: "https://gitlab.example.com/g/p/-/merge_requests/3"}
	tests := []struct {
		name  string
		got   string
		wants []string
	}{
		{
			"award emoji", FormatAwardEmojiListMarkdown(AwardEmojiListOutput{AwardEmoji: []AwardEmojiOutput{{ID: 7, Name: "thumbs|up", User: user}}}),
			[]string{"thumbs&#124;up", "ro&#124;ot", actionWorkItemGet},
		},
		{
			"closing", FormatClosingMergeRequestListMarkdown(ClosingMergeRequestListOutput{ClosingMergeRequests: []ClosingMergeRequestOutput{{ID: 9, FromMRDescription: true, MergeRequest: &mr}}}),
			[]string{"[!3 Fix &#124; bug](https://gitlab.example.com/g/p/-/merge_requests/3)", actionMergeRequest, toolutil.HintPreserveLinks},
		},
		{
			"related", FormatRelatedMergeRequestListMarkdown(RelatedMergeRequestListOutput{MergeRequests: []MergeRequestOutput{mr}}),
			[]string{"[!3 Fix &#124; bug]", "fi&#124;x", "ro&#124;ot", actionMergeRequest},
		},
		{
			"todos", FormatTodoListMarkdown(TodoListOutput{Todos: []TodoOutput{{ID: 11, ActionName: "mark|ed", State: "pending", TargetType: "Issue", TargetURL: "https://gitlab.example.com/g/p/-/issues/2", Author: user}}}),
			[]string{"mark&#124;ed", "[Issue](https://gitlab.example.com/g/p/-/issues/2)", actionTodoMarkDone},
		},
		{
			"emails", FormatEmailParticipantListMarkdown(EmailParticipantListOutput{EmailParticipants: []EmailParticipantOutput{{ID: 13, Email: "a|b@example.com"}}}),
			[]string{"a&#124;b", actionWorkItemGet},
		},
		{
			"flags", FormatFeatureFlagListMarkdown(FeatureFlagListOutput{FeatureFlags: []FeatureFlagOutput{{ID: 17, Name: "new|ui", Active: true}}}),
			[]string{"new&#124;ui", actionFeatureFlag},
		},
		{
			"linked items", FormatLinkedItemListMarkdown(LinkedItemListOutput{LinkedItems: []LinkedItemOutput{{ID: 19, IID: 4, Title: "Blocked | task", LinkType: "blocks", WebURL: "https://gitlab.example.com/g/p/-/work_items/4"}}}),
			[]string{"[Blocked &#124; task](https://gitlab.example.com/g/p/-/work_items/4)", "blocks", actionWorkItemGet},
		},
		{
			"linked resources", FormatLinkedResourceListMarkdown(LinkedResourceListOutput{LinkedResources: []LinkedResourceOutput{{URL: "https://zoom.us/j/123456789"}}}),
			[]string{"<https://zoom.us/j/123456789>"},
		},
		{
			"branches", FormatRelatedBranchListMarkdown(RelatedBranchListOutput{Branches: []RelatedBranchOutput{{Name: "2-fix|it", PipelineStatus: &PipelineStatusOutput{Text: "Passed"}}}}),
			[]string{"2-fix&#124;it", "Passed", actionBranchGet},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.wants {
				if !strings.Contains(tt.got, want) {
					t.Errorf("markdown lacks %q:\n%s", want, tt.got)
				}
			}
		})
	}
}

// TestFormatters_AbsentNesting_LeavesTheCellEmpty holds a row whose user,
// pipeline or merge request GitLab did not send to an empty cell rather than a
// failure.
func TestFormatters_AbsentNesting_LeavesTheCellEmpty(t *testing.T) {
	award := FormatAwardEmojiListMarkdown(AwardEmojiListOutput{AwardEmoji: []AwardEmojiOutput{{ID: 7, Name: "thumbsup"}}})
	if !strings.Contains(award, "| 7 | :thumbsup: |  |") {
		t.Errorf("award row = %s, want an empty user cell", award)
	}
	branches := FormatRelatedBranchListMarkdown(RelatedBranchListOutput{Branches: []RelatedBranchOutput{{Name: "2-fix", ComparePath: "/g/p/-/compare/main...2-fix"}}})
	if !strings.Contains(branches, "| 2-fix |  | /g/p/-/compare/main...2-fix |") {
		t.Errorf("branch row = %s, want an empty pipeline cell", branches)
	}
	closing := FormatClosingMergeRequestListMarkdown(ClosingMergeRequestListOutput{ClosingMergeRequests: []ClosingMergeRequestOutput{{ID: 9}}})
	if !strings.Contains(closing, "|  |  |  |") {
		t.Errorf("closing row = %s, want empty merge request cells", closing)
	}
}

// TestFormatters_MoreAvailable_SayTheListGoesOn holds a page with a successor
// to a heading that says more follow.
func TestFormatters_MoreAvailable_SayTheListGoesOn(t *testing.T) {
	out := LinkedResourceListOutput{
		LinkedResources: []LinkedResourceOutput{{URL: "https://zoom.us/j/1"}},
		Pagination:      toolutil.PaginationOutput{HasMore: true, NextPageToken: "https://gitlab.example.com/api/v4/x?cursor=y"},
	}
	if got := FormatLinkedResourceListMarkdown(out); !strings.Contains(got, "more available") {
		t.Errorf("markdown = %s, want the heading to say more are available", got)
	}
}
