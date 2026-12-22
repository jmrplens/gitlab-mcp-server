// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical output shapes mirrored from client-go sub-objects. Per the 1:1
// audit policy (full nested objects) these surface every field of the SDK
// struct and are replicated here as local types rather than imported from
// sibling packages to preserve the zero-import-cycle constraint (C-IMPORTS).
//
// This file covers the merge-request sub-objects surfaced on the canonical
// json keys: author/assignee/assignees/reviewers/merge_user/closed_by/merged_by
// (BasicUserOutput), milestone (MilestoneOutput), references (ReferencesOutput),
// label_details (LabelDetailsOutput), task_completion_status
// (TaskCompletionStatusOutput), head_pipeline (PipelineOutput), pipeline
// (PipelineInfoOutput), user (MergeRequestUserOutput), and diff_refs
// (DiffRefsOutput, defined in merge_requests.go).

// MilestoneOutput mirrors gl.Milestone (the merge-request milestone object).

// ReferencesOutput mirrors gl.IssueReferences (the merge-request references object).

// LabelDetailsOutput mirrors gl.LabelDetails.

// TaskCompletionStatusOutput mirrors gl.TasksCompletionStatus.

// timeStatsPtr converts gl.TimeStats to the pure nested *toolutil.TimeStatsOutput
// (no next_steps) used by Output.TimeStats and BlockingMergeRequestOutput.TimeStats.
// Standalone handlers use timeStatsToOutput instead to get next_steps at the top level.
func timeStatsPtr(t *gl.TimeStats) *toolutil.TimeStatsOutput {
	return toolutil.NewTimeStatsOutput(t)
}

// MergeRequestUserOutput mirrors gl.MergeRequestUser (the MR "user" object,
// describing the current user's relationship to the merge request).

// PipelineInfoOutput mirrors gl.PipelineInfo (the compact pipeline object on the
// merge-request "pipeline" key).

// BlockingMergeRequestOutput mirrors gl.BlockingMergeRequest (the
// blocking_merge_request object on a merge-request dependency). It is a
// BasicMergeRequest-shaped object surfaced 1:1 with the SDK field set. Its
// author is rendered with lib/api/entities/merge_request_author.rb, as on
// every MergeRequestBasic, so it carries bot; its other users are UserBasic.
// gl.BlockingMergeRequest's auto_merge is left out: MergeRequestBasic
// exposes no such key at GitLab 19.7, so it would always read false.
type BlockingMergeRequestOutput struct {
	ID                          int64                                `json:"id"`
	IID                         int64                                `json:"iid"`
	TargetBranch                string                               `json:"target_branch"`
	SourceBranch                string                               `json:"source_branch"`
	ProjectID                   int64                                `json:"project_id"`
	Title                       string                               `json:"title"`
	State                       string                               `json:"state"`
	CreatedAt                   string                               `json:"created_at,omitempty"`
	UpdatedAt                   string                               `json:"updated_at,omitempty"`
	Upvotes                     int64                                `json:"upvotes"`
	Downvotes                   int64                                `json:"downvotes"`
	Author                      *toolutil.MergeRequestAuthorOutput   `json:"author,omitempty"`
	Assignee                    *toolutil.BasicUserOutput            `json:"assignee,omitempty"`
	Assignees                   []*toolutil.BasicUserOutput          `json:"assignees,omitempty"`
	Reviewers                   []*toolutil.BasicUserOutput          `json:"reviewers,omitempty"`
	SourceProjectID             int64                                `json:"source_project_id"`
	TargetProjectID             int64                                `json:"target_project_id"`
	Labels                      []string                             `json:"labels"`
	Description                 string                               `json:"description"`
	Draft                       bool                                 `json:"draft"`
	Milestone                   string                               `json:"milestone,omitempty"`
	DetailedMergeStatus         string                               `json:"detailed_merge_status"`
	MergedAt                    string                               `json:"merged_at,omitempty"`
	ClosedBy                    *toolutil.BasicUserOutput            `json:"closed_by,omitempty"`
	ClosedAt                    string                               `json:"closed_at,omitempty"`
	SHA                         string                               `json:"sha"`
	MergeCommitSHA              string                               `json:"merge_commit_sha"`
	SquashCommitSHA             string                               `json:"squash_commit_sha"`
	UserNotesCount              int64                                `json:"user_notes_count"`
	ShouldRemoveSourceBranch    *bool                                `json:"should_remove_source_branch,omitempty"`
	ForceRemoveSourceBranch     bool                                 `json:"force_remove_source_branch"`
	WebURL                      string                               `json:"web_url"`
	References                  *toolutil.ReferencesOutput           `json:"references,omitempty"`
	DiscussionLocked            *bool                                `json:"discussion_locked,omitempty"`
	TimeStats                   *toolutil.TimeStatsOutput            `json:"time_stats,omitempty"`
	Squash                      bool                                 `json:"squash"`
	TaskCompletionStatus        *toolutil.TaskCompletionStatusOutput `json:"task_completion_status,omitempty"`
	HasConflicts                bool                                 `json:"has_conflicts"`
	BlockingDiscussionsResolved bool                                 `json:"blocking_discussions_resolved"`
	MergeUser                   *toolutil.BasicUserOutput            `json:"merge_user,omitempty"`
	MergeAfter                  string                               `json:"merge_after,omitempty"`
	Imported                    bool                                 `json:"imported"`
	ImportedFrom                string                               `json:"imported_from"`
	PreparedAt                  string                               `json:"prepared_at,omitempty"`
	SquashOnMerge               bool                                 `json:"squash_on_merge"`
	WorkInProgress              bool                                 `json:"work_in_progress"`
	MergeWhenPipelineSucceeds   bool                                 `json:"merge_when_pipeline_succeeds"`
	MergedBy                    *toolutil.BasicUserOutput            `json:"merged_by,omitempty"`
	ApprovalsBeforeMerge        *int64                               `json:"approvals_before_merge,omitempty" tier:"premium"`
	Reference                   string                               `json:"reference"`
	MergeStatus                 string                               `json:"merge_status"`
	// AllowCollaboration and its deprecated alias AllowMaintainerToPush are
	// sent by lib/api/entities/merge_request_basic.rb only for a merge request
	// from a fork, and gl.BlockingMergeRequest models neither, so they are
	// read from the captured answer ([forkCollaborationExtra]) and nil when
	// GitLab sent none.
	AllowCollaboration    *bool `json:"allow_collaboration,omitempty"`
	AllowMaintainerToPush *bool `json:"allow_maintainer_to_push,omitempty"`
}

// blockingMergeRequestOutput converts gl.BlockingMergeRequest to its output
// shape. The SDK passes the value by value (non-pointer) so this always
// returns a populated pointer.
func blockingMergeRequestOutput(b gl.BlockingMergeRequest) *BlockingMergeRequestOutput {
	out := &BlockingMergeRequestOutput{
		ID: b.ID, IID: b.Iid, TargetBranch: b.TargetBranch, SourceBranch: b.SourceBranch,
		ProjectID: b.ProjectID, Title: b.Title, State: b.State,
		CreatedAt: formatTimeValue(b.CreatedAt), UpdatedAt: formatTimeValue(b.UpdatedAt),
		Upvotes: b.Upvotes, Downvotes: b.Downvotes,
		Author: toolutil.NewMergeRequestAuthorOutput(b.Author), Assignee: toolutil.NewBasicUserOutput(b.Assignee),
		Assignees: toolutil.NewBasicUserOutputs(b.Assignees), Reviewers: toolutil.NewBasicUserOutputs(b.Reviewers),
		SourceProjectID: b.SourceProjectID, TargetProjectID: b.TargetProjectID,
		Labels: labelOptionsToStrings(b.Labels), Description: b.Description, Draft: b.Draft,
		Milestone: derefString(b.Milestone), DetailedMergeStatus: b.DetailedMergeStatus,
		MergedAt: toolutil.FormatTimePtr(b.MergedAt), ClosedBy: toolutil.NewBasicUserOutput(b.ClosedBy), ClosedAt: toolutil.FormatTimePtr(b.ClosedAt),
		SHA: b.Sha, MergeCommitSHA: b.MergeCommitSha, SquashCommitSHA: b.SquashCommitSha,
		UserNotesCount: b.UserNotesCount, ShouldRemoveSourceBranch: b.ShouldRemoveSourceBranch,
		ForceRemoveSourceBranch: b.ForceRemoveSourceBranch, WebURL: b.WebURL,
		References: toolutil.NewReferencesOutput(b.References), DiscussionLocked: b.DiscussionLocked,
		TimeStats: timeStatsPtr(b.TimeStats), Squash: b.Squash,
		TaskCompletionStatus: toolutil.NewTaskCompletionStatusOutput(b.TaskCompletionStatus),
		HasConflicts:         b.HasConflicts, BlockingDiscussionsResolved: b.BlockingDiscussionsResolved,
		MergeUser: toolutil.NewBasicUserOutput(b.MergeUser), MergeAfter: formatTimeValue(b.MergeAfter),
		Imported: b.Imported, ImportedFrom: b.ImportedFrom, PreparedAt: toolutil.FormatTimePtr(b.PreparedAt),
		SquashOnMerge:             b.SquashOnMerge,
		WorkInProgress:            b.WorkInProgress,                        //nolint:staticcheck // SA1019: mirrored for 1:1 SDK fidelity; use Draft.
		MergeWhenPipelineSucceeds: b.MergeWhenPipelineSucceeds,             //nolint:staticcheck // SA1019: mirrored for 1:1 SDK fidelity; use AutoMerge.
		MergedBy:                  toolutil.NewBasicUserOutput(b.MergedBy), //nolint:staticcheck // SA1019: mirrored for 1:1 SDK fidelity; use MergeUser.
		ApprovalsBeforeMerge:      b.ApprovalsBeforeMerge,                  //nolint:staticcheck // SA1019: mirrored for 1:1 SDK fidelity.
		Reference:                 b.Reference,                             //nolint:staticcheck // SA1019: mirrored for 1:1 SDK fidelity; use References.
		MergeStatus:               b.MergeStatus,                           //nolint:staticcheck // SA1019: mirrored for 1:1 SDK fidelity; use DetailedMergeStatus.
	}
	return out
}

// formatTimeValue renders a non-pointer time.Time as RFC 3339, or "" when zero.
func formatTimeValue(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

// derefString returns the pointed-to string or "" when nil.
func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// labelOptionsToStrings converts a *gl.LabelOptions to a []string, returning an
// empty slice when nil.
func labelOptionsToStrings(l *gl.LabelOptions) []string {
	if l == nil {
		return []string{}
	}
	return []string(*l)
}

// mergeRequestUserOutputPtr converts a gl.MergeRequestUser value (passed
// by value in the SDK) into the canonical MergeRequestUserOutput pointer.
// The wrapper exists so the call site reads naturally alongside the
// other output converters in this file.
func mergeRequestUserOutputPtr(u gl.MergeRequestUser) *toolutil.MergeRequestUserOutput {
	return toolutil.NewMergeRequestUserOutput(&u)
}
