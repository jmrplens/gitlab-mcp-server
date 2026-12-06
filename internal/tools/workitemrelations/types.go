// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemrelations

import (
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemrest"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ProjectWorkItem names a work item of a project, the scope of the
// issue.work_item_* lists.
type ProjectWorkItem struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded path,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (IID) of the work item in the project, the number its URL shows,required"`
}

// NamespaceWorkItem names a work item of a namespace by the namespace's ID or
// full path, the scope of the issue.namespace_work_item_* lists. A project's
// full path names the project's own namespace.
type NamespaceWorkItem struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"  jsonschema:"ID or URL-encoded full path of the namespace that holds the work item: a group's, or a project's full path for a project's work item,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (IID) of the work item in the namespace, the number its URL shows,required"`
}

// GroupWorkItem names a work item of a group, an epic, the scope of the
// issue.group_work_item_* lists.
type GroupWorkItem struct {
	GroupID     toolutil.StringOrInt `json:"group_id"      jsonschema:"Group ID or URL-encoded path,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (IID) of the group's work item, such as an epic's, the number its URL shows,required"`
}

// TodoFilter is the filter of the to-do lists.
type TodoFilter struct {
	State string `json:"state,omitempty" jsonschema:"Return only the caller's to-do items in this state: pending or done. Both are returned when it is left out"`
}

// EmailParticipantFields is the field selection of the email participant
// lists.
type EmailParticipantFields struct {
	Fields []string `json:"fields,omitempty" jsonschema:"Fields of each participant to return, among id, email, created_at and updated_at. GitLab returns id and email when it is left out"`
}

// LinkedItemFilter is the filter and field selection of the linked item
// lists.
type LinkedItemFilter struct {
	State    string   `json:"state,omitempty"     jsonschema:"Return only linked items in this state: opened or closed"`
	LinkType string   `json:"link_type,omitempty" jsonschema:"Return only links of this type, from the side of this work item: relates_to, blocks or is_blocked_by (the last two need Premium). Every type is returned when it is left out"`
	Fields   []string `json:"fields,omitempty"    jsonschema:"Base fields of each linked item to return, such as state, confidential, created_at, updated_at, closed_at, author, work_item_type, reference and web_url. GitLab returns id, iid, global_id and title when it is left out. create_note_email is never returned"`
	Features []string `json:"features,omitempty"  jsonschema:"Feature payloads of each linked item to return, such as description, assignees, labels, milestone and start_and_due_date. None is returned unless named"`
}

// ProjectListInput lists one relation of a project's work item.
type ProjectListInput struct {
	ProjectWorkItem
	workitemrest.CursorPage
}

// NamespaceListInput lists one relation of a namespace's work item.
type NamespaceListInput struct {
	NamespaceWorkItem
	workitemrest.CursorPage
}

// GroupListInput lists one relation of a group's work item.
type GroupListInput struct {
	GroupWorkItem
	workitemrest.CursorPage
}

// ProjectTodoListInput lists the caller's to-do items on a project's work
// item.
type ProjectTodoListInput struct {
	ProjectWorkItem
	TodoFilter
	workitemrest.CursorPage
}

// NamespaceTodoListInput lists the caller's to-do items on a namespace's
// work item.
type NamespaceTodoListInput struct {
	NamespaceWorkItem
	TodoFilter
	workitemrest.CursorPage
}

// GroupTodoListInput lists the caller's to-do items on a group's work item.
type GroupTodoListInput struct {
	GroupWorkItem
	TodoFilter
	workitemrest.CursorPage
}

// ProjectEmailParticipantListInput lists the email participants of a
// project's work item.
type ProjectEmailParticipantListInput struct {
	ProjectWorkItem
	EmailParticipantFields
	workitemrest.CursorPage
}

// NamespaceEmailParticipantListInput lists the email participants of a
// namespace's work item.
type NamespaceEmailParticipantListInput struct {
	NamespaceWorkItem
	EmailParticipantFields
	workitemrest.CursorPage
}

// GroupEmailParticipantListInput lists the email participants of a group's
// work item.
type GroupEmailParticipantListInput struct {
	GroupWorkItem
	EmailParticipantFields
	workitemrest.CursorPage
}

// ProjectLinkedItemListInput lists the items linked to a project's work
// item.
type ProjectLinkedItemListInput struct {
	ProjectWorkItem
	LinkedItemFilter
	workitemrest.CursorPage
}

// NamespaceLinkedItemListInput lists the items linked to a namespace's work
// item.
type NamespaceLinkedItemListInput struct {
	NamespaceWorkItem
	LinkedItemFilter
	workitemrest.CursorPage
}

// GroupLinkedItemListInput lists the items linked to a group's work item.
type GroupLinkedItemListInput struct {
	GroupWorkItem
	LinkedItemFilter
	workitemrest.CursorPage
}

// UserOutput is API::Entities::UserBasic as a row nests it.
type UserOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Name        string `json:"name,omitempty"`
	PublicEmail string `json:"public_email,omitempty"`
	State       string `json:"state,omitempty"`
	Locked      *bool  `json:"locked,omitempty"`
	Bot         *bool  `json:"bot,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	AvatarPath  string `json:"avatar_path,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
}

// AwardEmojiOutput is one emoji reaction, API::Entities::AwardEmoji.
type AwardEmojiOutput struct {
	ID            int64       `json:"id"`
	Name          string      `json:"name"`
	User          *UserOutput `json:"user,omitempty"`
	CreatedAt     string      `json:"created_at,omitempty"`
	UpdatedAt     string      `json:"updated_at,omitempty"`
	AwardableID   int64       `json:"awardable_id"`
	AwardableType string      `json:"awardable_type"`
	URL           string      `json:"url,omitempty"`
}

// AwardEmojiListOutput is one page of a work item's emoji reactions.
type AwardEmojiListOutput struct {
	toolutil.HintableOutput
	AwardEmoji []AwardEmojiOutput        `json:"award_emoji"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// MergeRequestOutput is one merge request as
// API::Entities::MergeRequestBasic renders it.
type MergeRequestOutput struct {
	ID                          int64                       `json:"id"`
	IID                         int64                       `json:"iid"`
	ProjectID                   int64                       `json:"project_id"`
	Title                       string                      `json:"title"`
	Description                 string                      `json:"description,omitempty"`
	DescriptionHTML             string                      `json:"description_html,omitempty"`
	State                       string                      `json:"state"`
	Draft                       bool                        `json:"draft"`
	WorkInProgress              bool                        `json:"work_in_progress"`
	SourceBranch                string                      `json:"source_branch,omitempty"`
	TargetBranch                string                      `json:"target_branch,omitempty"`
	SourceProjectID             int64                       `json:"source_project_id,omitempty"`
	TargetProjectID             int64                       `json:"target_project_id,omitempty"`
	Author                      *UserOutput                 `json:"author,omitempty"`
	Assignee                    *UserOutput                 `json:"assignee,omitempty"`
	Assignees                   []UserOutput                `json:"assignees,omitempty"`
	Reviewers                   []UserOutput                `json:"reviewers,omitempty"`
	MergedBy                    *UserOutput                 `json:"merged_by,omitempty"`
	MergeUser                   *UserOutput                 `json:"merge_user,omitempty"`
	Labels                      []string                    `json:"labels,omitempty"`
	Milestone                   *MilestoneOutput            `json:"milestone,omitempty"`
	MergeStatus                 string                      `json:"merge_status,omitempty"`
	DetailedMergeStatus         string                      `json:"detailed_merge_status,omitempty"`
	MergeWhenPipelineSucceeds   bool                        `json:"merge_when_pipeline_succeeds"`
	MergeAfter                  string                      `json:"merge_after,omitempty"`
	SHA                         string                      `json:"sha,omitempty"`
	MergeCommitSHA              string                      `json:"merge_commit_sha,omitempty"`
	SquashCommitSHA             string                      `json:"squash_commit_sha,omitempty"`
	Squash                      bool                        `json:"squash"`
	SquashOnMerge               bool                        `json:"squash_on_merge"`
	DiscussionLocked            *bool                       `json:"discussion_locked,omitempty"`
	ShouldRemoveSourceBranch    *bool                       `json:"should_remove_source_branch,omitempty"`
	ForceRemoveSourceBranch     *bool                       `json:"force_remove_source_branch,omitempty"`
	AllowCollaboration          *bool                       `json:"allow_collaboration,omitempty"`
	AllowMaintainerToPush       *bool                       `json:"allow_maintainer_to_push,omitempty"`
	HasConflicts                bool                        `json:"has_conflicts"`
	BlockingDiscussionsResolved bool                        `json:"blocking_discussions_resolved"`
	ApprovalsBeforeMerge        *int64                      `json:"approvals_before_merge,omitempty"`
	UserNotesCount              int64                       `json:"user_notes_count"`
	Upvotes                     int64                       `json:"upvotes"`
	Downvotes                   int64                       `json:"downvotes"`
	Imported                    bool                        `json:"imported"`
	ImportedFrom                string                      `json:"imported_from,omitempty"`
	Reference                   string                      `json:"reference,omitempty"`
	References                  *ReferencesOutput           `json:"references,omitempty"`
	ClosedBy                    *UserOutput                 `json:"closed_by,omitempty"`
	ClosedAt                    string                      `json:"closed_at,omitempty"`
	TimeStats                   *TimeStatsOutput            `json:"time_stats,omitempty"`
	TaskCompletionStatus        *TaskCompletionStatusOutput `json:"task_completion_status,omitempty"`
	WebURL                      string                      `json:"web_url,omitempty"`
	CreatedAt                   string                      `json:"created_at,omitempty"`
	UpdatedAt                   string                      `json:"updated_at,omitempty"`
	PreparedAt                  string                      `json:"prepared_at,omitempty"`
	MergedAt                    string                      `json:"merged_at,omitempty"`
}

// MilestoneOutput is the milestone of a merge request,
// API::Entities::Milestone.
type MilestoneOutput struct {
	ID          int64  `json:"id"`
	IID         int64  `json:"iid"`
	ProjectID   int64  `json:"project_id,omitempty"`
	GroupID     int64  `json:"group_id,omitempty"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	State       string `json:"state,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
	DueDate     string `json:"due_date,omitempty"`
	StartDate   string `json:"start_date,omitempty"`
	Expired     *bool  `json:"expired,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
}

// ReferencesOutput is the three ways GitLab spells a merge request's
// reference, API::Entities::IssuableReferences.
type ReferencesOutput struct {
	Short    string `json:"short,omitempty"`
	Relative string `json:"relative,omitempty"`
	Full     string `json:"full,omitempty"`
}

// TimeStatsOutput is a merge request's time tracking,
// API::Entities::IssuableTimeStats.
type TimeStatsOutput struct {
	TimeEstimate        int64  `json:"time_estimate"`
	TotalTimeSpent      int64  `json:"total_time_spent"`
	HumanTimeEstimate   string `json:"human_time_estimate,omitempty"`
	HumanTotalTimeSpent string `json:"human_total_time_spent,omitempty"`
}

// TaskCompletionStatusOutput is how many of a merge request's task list
// items are done, API::Entities::TaskCompletionStatus.
type TaskCompletionStatusOutput struct {
	Count          int64 `json:"count"`
	CompletedCount int64 `json:"completed_count"`
}

// ClosingMergeRequestOutput is one merge request that closes the work item
// when it merges, API::Entities::WorkItems::Features::ClosingMergeRequest.
type ClosingMergeRequestOutput struct {
	ID                int64               `json:"id"`
	FromMRDescription bool                `json:"from_mr_description"`
	MergeRequest      *MergeRequestOutput `json:"merge_request,omitempty"`
}

// ClosingMergeRequestListOutput is one page of the merge requests that close
// a work item.
type ClosingMergeRequestListOutput struct {
	toolutil.HintableOutput
	ClosingMergeRequests []ClosingMergeRequestOutput `json:"closing_merge_requests"`
	Pagination           toolutil.PaginationOutput   `json:"pagination"`
}

// RelatedMergeRequestListOutput is one page of the merge requests that
// mention a work item.
type RelatedMergeRequestListOutput struct {
	toolutil.HintableOutput
	MergeRequests []MergeRequestOutput      `json:"merge_requests"`
	Pagination    toolutil.PaginationOutput `json:"pagination"`
}

// TodoProjectOutput is the project a to-do item belongs to,
// API::Entities::ProjectIdentity.
type TodoProjectOutput struct {
	ID                int64  `json:"id"`
	Description       string `json:"description,omitempty"`
	Name              string `json:"name,omitempty"`
	NameWithNamespace string `json:"name_with_namespace,omitempty"`
	Path              string `json:"path,omitempty"`
	PathWithNamespace string `json:"path_with_namespace,omitempty"`
	CreatedAt         string `json:"created_at,omitempty"`
}

// TodoOutput is one of the caller's to-do items, API::Entities::Todo. Its
// group is the namespace a group's to-do item belongs to.
type TodoOutput struct {
	ID         int64              `json:"id"`
	Project    *TodoProjectOutput `json:"project,omitempty"`
	Group      *NamespaceOutput   `json:"group,omitempty"`
	Author     *UserOutput        `json:"author,omitempty"`
	ActionName string             `json:"action_name"`
	TargetType string             `json:"target_type"`
	Target     map[string]any     `json:"target,omitempty"`
	TargetURL  string             `json:"target_url,omitempty"`
	Body       string             `json:"body,omitempty"`
	State      string             `json:"state"`
	CreatedAt  string             `json:"created_at,omitempty"`
	UpdatedAt  string             `json:"updated_at,omitempty"`
}

// TodoListOutput is one page of the caller's to-do items on a work item.
type TodoListOutput struct {
	toolutil.HintableOutput
	Todos      []TodoOutput              `json:"todos"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// EmailParticipantOutput is one email participant,
// API::Entities::WorkItems::EmailParticipant.
type EmailParticipantOutput struct {
	ID        int64  `json:"id"`
	Email     string `json:"email,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// EmailParticipantListOutput is one page of a work item's email
// participants.
type EmailParticipantListOutput struct {
	toolutil.HintableOutput
	EmailParticipants []EmailParticipantOutput  `json:"email_participants"`
	Pagination        toolutil.PaginationOutput `json:"pagination"`
}

// FeatureFlagOutput is one feature flag linked to a work item,
// API::Entities::WorkItems::Features::FeatureFlag.
type FeatureFlagOutput struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Active    bool   `json:"active"`
	Path      string `json:"path,omitempty"`
	Reference string `json:"reference,omitempty"`
}

// FeatureFlagListOutput is one page of the feature flags linked to a work
// item.
type FeatureFlagListOutput struct {
	toolutil.HintableOutput
	FeatureFlags []FeatureFlagOutput       `json:"feature_flags"`
	Pagination   toolutil.PaginationOutput `json:"pagination"`
}

// WorkItemTypeOutput is the type of a work item,
// API::Entities::WorkItems::Type.
type WorkItemTypeOutput struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	IconName string `json:"icon_name,omitempty"`
}

// LinkedItemOutput is one item linked to the work item,
// API::Entities::WorkItems::LinkedWorkItem. Only id, global_id, iid, title
// and the link's own fields come back unless the fields parameter names
// more, and features only when the features parameter names some.
//
// create_note_email is left out even when fields names it: it is the address
// GitLab mints for the token's own user to comment by email, carrying that
// user's incoming email token, so it is a credential and not a property of
// the linked item.
type LinkedItemOutput struct {
	ID                      int64               `json:"id"`
	GlobalID                string              `json:"global_id,omitempty"`
	IID                     int64               `json:"iid"`
	Title                   string              `json:"title"`
	TitleHTML               string              `json:"title_html,omitempty"`
	State                   string              `json:"state,omitempty"`
	Confidential            *bool               `json:"confidential,omitempty"`
	Imported                *bool               `json:"imported,omitempty"`
	Hidden                  *bool               `json:"hidden,omitempty"`
	LockVersion             *int64              `json:"lock_version,omitempty"`
	CreatedAt               string              `json:"created_at,omitempty"`
	UpdatedAt               string              `json:"updated_at,omitempty"`
	ClosedAt                string              `json:"closed_at,omitempty"`
	Author                  *UserOutput         `json:"author,omitempty"`
	ExternalAuthor          string              `json:"external_author,omitempty"`
	ClosedBy                *UserOutput         `json:"closed_by,omitempty"`
	WorkItemType            *WorkItemTypeOutput `json:"work_item_type,omitempty"`
	Namespace               *NamespaceOutput    `json:"namespace,omitempty"`
	DuplicatedToWorkItemURL string              `json:"duplicated_to_work_item_url,omitempty"`
	MovedToWorkItemURL      string              `json:"moved_to_work_item_url,omitempty"`
	MovedToID               *int64              `json:"moved_to_id,omitempty"`
	Reference               string              `json:"reference,omitempty"`
	WebURL                  string              `json:"web_url,omitempty"`
	WebPath                 string              `json:"web_path,omitempty"`
	UserPermissions         map[string]bool     `json:"user_permissions,omitempty"`
	UserDiscussionsCount    *int64              `json:"user_discussions_count,omitempty"`
	HasChildren             *bool               `json:"has_children,omitempty"`
	Features                map[string]any      `json:"features,omitempty"`
	LinkID                  int64               `json:"link_id"`
	LinkType                string              `json:"link_type"`
	LinkCreatedAt           string              `json:"link_created_at,omitempty"`
	LinkUpdatedAt           string              `json:"link_updated_at,omitempty"`
}

// NamespaceOutput is the project or group namespace a work item belongs to,
// API::Entities::NamespaceBasic.
type NamespaceOutput struct {
	ID        int64  `json:"id"`
	Name      string `json:"name,omitempty"`
	Path      string `json:"path,omitempty"`
	Kind      string `json:"kind,omitempty"`
	FullPath  string `json:"full_path,omitempty"`
	ParentID  *int64 `json:"parent_id,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
	WebURL    string `json:"web_url,omitempty"`
}

// LinkedItemListOutput is one page of the items linked to a work item.
type LinkedItemListOutput struct {
	toolutil.HintableOutput
	LinkedItems []LinkedItemOutput        `json:"linked_items"`
	Pagination  toolutil.PaginationOutput `json:"pagination"`
}

// LinkedResourceOutput is one resource linked to a work item, such as a Zoom
// meeting, API::Entities::WorkItems::LinkedResource.
type LinkedResourceOutput struct {
	URL string `json:"url"`
}

// LinkedResourceListOutput is one page of the resources linked to a work
// item.
type LinkedResourceListOutput struct {
	toolutil.HintableOutput
	LinkedResources []LinkedResourceOutput    `json:"linked_resources"`
	Pagination      toolutil.PaginationOutput `json:"pagination"`
}

// PipelineStatusOutput is the status of a branch's latest pipeline, the part
// of DetailedStatusEntity a row publishes.
type PipelineStatusOutput struct {
	Text        string `json:"text,omitempty"`
	Label       string `json:"label,omitempty"`
	Group       string `json:"group,omitempty"`
	Icon        string `json:"icon,omitempty"`
	DetailsPath string `json:"details_path,omitempty"`
}

// RelatedBranchOutput is one branch named after the work item,
// API::Entities::WorkItems::Features::RelatedBranch.
type RelatedBranchOutput struct {
	Name           string                `json:"name"`
	ComparePath    string                `json:"compare_path,omitempty"`
	PipelineStatus *PipelineStatusOutput `json:"pipeline_status,omitempty"`
}

// RelatedBranchListOutput is one page of the branches named after a work
// item.
type RelatedBranchListOutput struct {
	toolutil.HintableOutput
	Branches   []RelatedBranchOutput     `json:"branches"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}
