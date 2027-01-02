// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package issues

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Shared hints used by error wrappers (kept as constants to satisfy S1192).
const (
	hintVerifyIssue        = "verify project_id and issue_iid with issue.get"
	hintConfirmIssueExists = "verify project_id and issue_iid; use issue.get to confirm the issue exists"
)

// CreateInput defines parameters for creating a new issue.
type CreateInput struct {
	// Basic metadata
	ProjectID   toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Title       string               `json:"title" jsonschema:"Issue title,required"`
	IID         int64                `json:"iid,omitempty" jsonschema:"Explicit issue IID to assign (requires admin permissions. Normally GitLab assigns the next IID automatically)"`
	Description string               `json:"description,omitempty" jsonschema:"Issue description (Markdown supported)"`
	IssueType   string               `json:"issue_type,omitempty" jsonschema:"Issue type: issue, incident, task or ticket, or another one the schema lists"`

	// Assignment and tracking
	AssigneeID  int64    `json:"assignee_id,omitempty" jsonschema:"Single user ID to assign (use assignee_ids for multiple)"`
	AssigneeIDs []int64  `json:"assignee_ids,omitempty" jsonschema:"User IDs to assign. More than one needs Premium or Ultimate: below them, on an unlicensed instance or a Free GitLab.com namespace, GitLab keeps only the first"`
	Labels      []string `json:"labels,omitempty" jsonschema:"Label names to apply"`
	// Issuable::Callbacks::Labels adds AddLabels to Labels and then takes
	// RemoveLabels off, which it looks up after it creates the names of
	// AddLabels and before those of Labels. A quick action of the description
	// hands it the same two changes by ID, and it reads no title where it has
	// an ID.
	AddLabels    []string `json:"add_labels,omitempty" jsonschema:"Label names to apply beside labels, or alone. GitLab creates one that does not exist when the caller may create labels, and ignores add_labels when a /label quick action of the description adds a label"`
	RemoveLabels []string `json:"remove_labels,omitempty" jsonschema:"Label names to leave off the new issue, whether labels, add_labels or a /label quick action of the description brings them. A name in labels that is no label yet is the exception: GitLab creates it and it stays on. GitLab ignores remove_labels when an /unlabel quick action of the description names a label"`
	MilestoneID  int64    `json:"milestone_id,omitempty" jsonschema:"Milestone ID to associate. Mutually exclusive with milestone"`
	Milestone    string   `json:"milestone,omitempty" jsonschema:"Title of a project or ancestor-group milestone to associate, matched exactly (case-sensitive). GitLab leaves the issue without a milestone when no milestone has that title. Mutually exclusive with milestone_id"`
	EpicID       int64    `json:"epic_id,omitempty" tier:"premium" jsonschema:"Epic ID to associate the issue with"`
	Weight       *int64   `json:"weight,omitempty" tier:"premium" jsonschema:"Issue weight, 0 or higher"`
	DueDate      string   `json:"due_date,omitempty" jsonschema:"Due date in YYYY-MM-DD format"`
	StartDate    string   `json:"start_date,omitempty" jsonschema:"Start date in YYYY-MM-DD format. GitLab reads it from 19.1"`
	Severity     string   `json:"severity,omitempty" jsonschema:"Severity of an incident (unknown, low, medium, high, critical). GitLab applies it to incidents only"`

	// Behavior flags
	Confidential *bool  `json:"confidential,omitempty" jsonschema:"Mark issue as confidential"`
	CreatedAt    string `json:"created_at,omitempty" jsonschema:"Creation date override (ISO 8601, requires admin permissions)"`
	// GitLab drops discussion_locked for a caller who cannot administer the
	// issue rather than refusing it (IssuableBaseService#filter_params).
	DiscussionLocked *bool `json:"discussion_locked,omitempty" jsonschema:"Create the issue with its discussion locked, so only project members can comment. GitLab ignores it, without an error, unless the caller may administer the project's issues, so check discussion_locked in the answer"`

	// Discussion resolution
	MergeRequestToResolveDiscussionsOf int64  `json:"merge_request_to_resolve_discussions_of,omitempty" jsonschema:"MR IID whose unresolved discussions become issues"`
	DiscussionToResolve                string `json:"discussion_to_resolve,omitempty" jsonschema:"Discussion ID to mark as resolved by this issue"`

	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the description carries. Pass true only after the user approves that. Only required when a line of the description begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// BasicOutput is an issue as API::Entities::IssueBasic renders it, which is
// what a search hit and a merge request's closing and related issues carry.
// [Output] embeds it and adds what only the issues API's own routes send.
type BasicOutput struct {
	toolutil.HintableOutput
	ID int64 `json:"id"`
	// IID is the issue's own project-scoped internal ID, mirroring the SDK
	// json key `iid`. Distinct from the global `id`.
	IID         int64    `json:"iid" jsonschema:"Project-scoped internal ID (the #N shown in GitLab). Pass this value as issue_iid to other issue operations. Distinct from the global id."`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	State       string   `json:"state"`
	Labels      []string `json:"labels"`
	// Author is the full author object mirrored from the SDK (1:1 fidelity).
	Author *toolutil.IssueUserOutput `json:"author,omitempty"`
	// Assignees is the list of full assignee objects mirrored from the SDK.
	Assignees []*toolutil.IssueUserOutput `json:"assignees"`
	// Assignee is the singular (deprecated upstream) assignee object.
	Assignee *toolutil.IssueUserOutput `json:"assignee,omitempty"`
	// Milestone is the full milestone object mirrored from the SDK.
	Milestone *toolutil.MRMilestoneOutput `json:"milestone,omitempty"`
	// ClosedBy is the full closer object mirrored from the SDK.
	ClosedBy         *toolutil.IssueUserOutput `json:"closed_by,omitempty"`
	WebURL           string                    `json:"web_url"`
	CreatedAt        string                    `json:"created_at"`
	UpdatedAt        string                    `json:"updated_at"`
	ClosedAt         string                    `json:"closed_at"`
	DueDate          string                    `json:"due_date"`
	Confidential     bool                      `json:"confidential"`
	DiscussionLocked bool                      `json:"discussion_locked"`
	ProjectID        int64                     `json:"project_id"`
	// Weight is read off the captured answer as a pointer, since client-go
	// decodes it into an int64 and so reads GitLab's null, an issue with no
	// weight, as the weight 0, which is a weight of its own (issue 1390).
	Weight            *int64 `json:"weight,omitempty" tier:"premium"`
	IssueType         string `json:"issue_type,omitempty"`
	MergeRequestCount int64  `json:"merge_requests_count,omitempty"`
	UserNotesCount    int64  `json:"user_notes_count,omitempty"`
	Upvotes           int64  `json:"upvotes,omitempty"`
	Downvotes         int64  `json:"downvotes,omitempty"`
	// Additive 1:1 fields surfaced from the SDK Issue (full sub-objects and
	// scalars not previously exposed). Two of client-go's keys are not among
	// them. external_id is filled only from the string id of an external
	// tracker's issue, which no issues route and no search renders; the two
	// merge request listings that can return one list such an issue apart,
	// as the entity GitLab renders it. label_details is filled only where a
	// route takes with_labels_details, which search and those two listings
	// do not, so it sits on Output, whose routes do.
	TimeStats            *TimeStatsOutput                     `json:"time_stats,omitempty"`
	TaskCompletionStatus *toolutil.TaskCompletionStatusOutput `json:"task_completion_status,omitempty"`
	// What lib/api/entities/issue_basic.rb sends that client-go's Issue does
	// not model, read from the captured response (ADR-0021).
	// blocking_issues_count needs the build and no tier: ee/lib/ee/api/
	// entities/issue_basic.rb exposes it under no licensed feature, so an
	// Enterprise build sends it licensed or not, and a Community one sends
	// nothing.
	BlockingIssuesCount *int64 `json:"blocking_issues_count,omitempty" build:"ee"`
	StartDate           string `json:"start_date,omitempty"`
	Type                string `json:"type,omitempty"`
}

// Output is an issue as the fifteen routes of the issues API render it:
// API::Entities::Issue, which is the basic entity above plus what only a
// request through those routes carries.
//
// The split is what lets each field sit where GitLab sends it. A search hit
// renders IssueBasic (lib/api/search.rb keys issues to it) and so does a merge
// request's closing issue, and those two used to be handed a type declaring an
// epic, an iteration, a health_status and five more keys their route cannot
// give them.
type Output struct {
	BasicOutput
	HealthStatus       string                     `json:"health_status,omitempty" tier:"ultimate"`
	Subscribed         bool                       `json:"subscribed"`
	MovedToID          int64                      `json:"moved_to_id,omitempty"`
	EpicIssueID        int64                      `json:"epic_issue_id,omitempty" tier:"premium"`
	ServiceDeskReplyTo string                     `json:"service_desk_reply_to,omitempty"`
	References         *toolutil.ReferencesOutput `json:"references,omitempty"`
	Epic               *toolutil.EpicOutput       `json:"epic,omitempty" tier:"premium"`
	Iteration          *toolutil.IterationOutput  `json:"iteration,omitempty" tier:"premium"`
	Links              *toolutil.IssueLinksOutput `json:"_links,omitempty"`
	// LabelDetails is the labels array as label objects, which client-go's
	// Issue.UnmarshalJSON re-keys here when a route renders them that way:
	// only under with_labels_details, which the issue listings take.
	LabelDetails []*toolutil.LabelDetailsOutput `json:"label_details,omitempty"`
	// What only lib/api/entities/issue.rb adds, read from the captured
	// response (ADR-0021).
	EpicIID      *int64 `json:"epic_iid,omitempty" tier:"premium"`
	HasTasks     *bool  `json:"has_tasks,omitempty"`
	Imported     *bool  `json:"imported,omitempty"`
	ImportedFrom string `json:"imported_from,omitempty"`
	Severity     string `json:"severity,omitempty"`
	TaskStatus   string `json:"task_status,omitempty"`
	// LockVersion is what lib/api/entities/issue_details.rb adds from GitLab
	// 19.7 on: the answers of the project routes that read, create and update
	// one issue. A listing never carries it. 0 is the version of an issue
	// whose title and description were never changed, so it is published.
	LockVersion *int64 `json:"lock_version,omitempty"`
}

// GetInput defines parameters for retrieving a single issue.
type GetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Issue IID (project-scoped internal ID, not 'issue_id'),required"`
}

// ListInput defines filters for listing project issues.
//
// It offers no negated search, search scope or reaction, and neither do
// [ListGroupInput] and [ListAllInput]: client-go models not[search], not[in]
// and not[my_reaction_emoji] on the three lists, GitLab declares none of them
// (negatable_issue_filter_params in lib/api/issues.rb) and hands its finder
// the declared params alone, so each one would answer with the whole list.
// doc/api/issues.md lists the three among what not accepts on the group and
// the project list, at v19.7.0-ee: the page is wrong, and the code decides.
type ListInput struct {
	ProjectID           toolutil.StringOrInt `json:"project_id"                     jsonschema:"Project ID or URL-encoded path,required"`
	State               string               `json:"state,omitempty"                jsonschema:"Filter by state (opened, closed, all)"`
	Labels              []string             `json:"labels,omitempty"               jsonschema:"Label names to filter by"`
	NotLabels           []string             `json:"not_labels,omitempty"           jsonschema:"Label names to exclude"`
	WithLabelsDetails   *bool                `json:"with_labels_details,omitempty"  jsonschema:"Return label objects with full details (id, name, color, description) instead of just names"`
	Milestone           string               `json:"milestone,omitempty"            jsonschema:"Milestone title to filter by"`
	NotMilestone        string               `json:"not_milestone,omitempty"        jsonschema:"Milestone title to exclude"`
	Scope               string               `json:"scope,omitempty"                jsonschema:"Filter by scope (created_by_me, assigned_to_me, all)"`
	Search              string               `json:"search,omitempty"               jsonschema:"Search in title and description"`
	In                  string               `json:"in,omitempty"                   jsonschema:"Fields the search query applies to (title, description, or title,description)"`
	AssigneeID          toolutil.StringOrInt `json:"assignee_id,omitempty"          jsonschema:"Filter by assignee: a user ID, None for issues nobody is assigned, or Any for issues somebody is"`
	NotAssigneeID       *int64               `json:"not_assignee_id,omitempty"      jsonschema:"Exclude issues assigned to this user ID"`
	AssigneeUsername    string               `json:"assignee_username,omitempty"    jsonschema:"Filter by assignee username"`
	NotAssigneeUsername string               `json:"not_assignee_username,omitempty" jsonschema:"Exclude issues assigned to this username"`
	AuthorID            *int64               `json:"author_id,omitempty"            jsonschema:"Filter by author user ID"`
	NotAuthorID         *int64               `json:"not_author_id,omitempty"        jsonschema:"Exclude issues authored by this user ID"`
	AuthorUsername      string               `json:"author_username,omitempty"      jsonschema:"Filter by author username"`
	NotAuthorUsername   string               `json:"not_author_username,omitempty"  jsonschema:"Exclude issues authored by this username"`
	MyReactionEmoji     string               `json:"my_reaction_emoji,omitempty"    jsonschema:"Filter by issues you reacted to with this emoji (e.g. thumbsup, or None/Any)"`
	IIDs                []int64              `json:"iids,omitempty"                 jsonschema:"Filter by issue internal IDs"`
	IssueType           string               `json:"issue_type,omitempty"           jsonschema:"Filter by issue type: issue, incident, task or ticket, or another one the schema lists"`
	IterationID         *int64               `json:"iteration_id,omitempty"         tier:"premium" jsonschema:"Filter by iteration ID. Refused beside iteration_title"`
	Confidential        *bool                `json:"confidential,omitempty"         jsonschema:"Filter by confidential status"`
	DueDate             string               `json:"due_date,omitempty"             jsonschema:"Filter by due date keyword, not a date: 0 (no due date), any, overdue, today, tomorrow, week, month or next_month_and_previous_two_weeks"`
	CreatedAfter        string               `json:"created_after,omitempty"        jsonschema:"Return issues created after date (ISO 8601 format, e.g. 2025-01-01T00:00:00Z)"`
	CreatedBefore       string               `json:"created_before,omitempty"       jsonschema:"Return issues created before date (ISO 8601 format, e.g. 2025-12-31T23:59:59Z)"`
	UpdatedAfter        string               `json:"updated_after,omitempty"        jsonschema:"Return issues updated after date (ISO 8601 format, e.g. 2025-01-01T00:00:00Z)"`
	UpdatedBefore       string               `json:"updated_before,omitempty"       jsonschema:"Return issues updated before date (ISO 8601 format, e.g. 2025-12-31T23:59:59Z)"`
	OrderBy             string               `json:"order_by,omitempty"             jsonschema:"Field to order by: created_at (the default), due_date, label_priority, milestone_due, popularity, priority, relative_position, title or updated_at, or another one the schema lists"`
	Sort                string               `json:"sort,omitempty"                 jsonschema:"Sort direction (asc, desc)"`
	PlanningFilters
	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// ListOutput holds a paginated list of issues.
type ListOutput struct {
	toolutil.HintableOutput
	Issues     []Output                  `json:"issues"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// UpdateInput defines parameters for updating an existing issue.
type UpdateInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID     int64                `json:"issue_iid"               jsonschema:"Issue IID (project-scoped internal ID, not 'issue_id'),required"`
	Title        string               `json:"title,omitempty"         jsonschema:"New title"`
	Description  *string              `json:"description,omitempty"   jsonschema:"New description (Markdown supported). Pass an empty string to remove the description. Omit the field to leave it untouched"`
	StateEvent   string               `json:"state_event,omitempty"   jsonschema:"State transition (close, reopen)"`
	AssigneeID   *int64               `json:"assignee_id,omitempty"       jsonschema:"Single user ID to assign (use assignee_ids for multiple). Pass 0 to remove every assignee. Omit the field to leave them untouched"`
	AssigneeIDs  []int64              `json:"assignee_ids,omitempty"  jsonschema:"User IDs that replace the issue's assignees. More than one needs Premium or Ultimate: below them, on an unlicensed instance or a Free GitLab.com namespace, GitLab keeps only the first. Pass [] or [0] to remove every assignee. Omit the field to leave them untouched"`
	Labels       []string             `json:"labels,omitempty"        jsonschema:"Label names that replace all labels on the issue. Pass [] to remove every label. Omit the field to leave them untouched"`
	AddLabels    []string             `json:"add_labels,omitempty"    jsonschema:"Label names to add without removing existing"`
	RemoveLabels []string             `json:"remove_labels,omitempty" jsonschema:"Label names to remove"`
	EpicID       *int64               `json:"epic_id,omitempty"       tier:"premium" jsonschema:"Epic ID to associate. Pass 0 to take the issue out of its epic. Omit the field to leave it untouched"`
	MilestoneID  *int64               `json:"milestone_id,omitempty"  jsonschema:"New milestone ID (0 to unset. Omit to leave unchanged). Mutually exclusive with milestone"`
	Milestone    string               `json:"milestone,omitempty"     jsonschema:"Title of a project or ancestor-group milestone to assign, matched exactly (case-sensitive). GitLab leaves the milestone unchanged when no milestone has that title. Use milestone_id 0 to unset. Mutually exclusive with milestone_id"`
	DueDate      *string              `json:"due_date,omitempty"      jsonschema:"New due date in YYYY-MM-DD format. Pass an empty string to remove the due date. Omit the field to leave it untouched"`
	StartDate    *string              `json:"start_date,omitempty"    jsonschema:"New start date in YYYY-MM-DD format. Pass an empty string to remove the start date. Omit the field to leave it untouched. GitLab reads it from 19.1"`
	Severity     string               `json:"severity,omitempty"      jsonschema:"New severity of an incident (unknown, low, medium, high, critical). GitLab applies it to incidents only"`
	Confidential *bool                `json:"confidential,omitempty"  jsonschema:"Update confidential flag"`
	IssueType    string               `json:"issue_type,omitempty"    jsonschema:"Issue type: issue, incident, task or ticket, or another one the schema lists"`
	// Weight tells null from absence, which a pointer cannot: null removes
	// the weight, 0 is a weight of its own, and a key left out leaves the
	// weight as it is (issue 1390).
	Weight           toolutil.Nullable[int64] `json:"weight,omitzero"         tier:"premium" jsonschema:"Issue weight, 0 or higher. 0 is a weight of its own. Pass null to remove the weight. Omit the field to leave it untouched"`
	DiscussionLocked *bool                    `json:"discussion_locked,omitempty" jsonschema:"Lock discussions on this issue"`
	UpdatedAt        string                   `json:"updated_at,omitempty"    jsonschema:"Update timestamp override (ISO 8601/RFC 3339, requires admin permissions)"`
	LockVersion      *int64                   `json:"lock_version,omitempty"  jsonschema:"The lock_version issue.get returned, 0 included. A change of the title or description is refused with 409 when either changed after that read. Omit the field to skip the check. GitLab reads it from 19.7 and ignores it before"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms taking the issue out of its epic when epic_id is 0, and removing every current assignee when assignee_ids is [] or begins with 0, or assignee_id is 0. Also confirms running the quick actions the description carries. Pass true only after the user approves that. Required when one of those fields removes something, or when a line of the description begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteInput defines parameters for deleting an issue.
type DeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Issue IID (project-scoped internal ID, not 'issue_id'),required"`
}

// ListGroupInput defines parameters for listing issues across a group.
type ListGroupInput struct {
	GroupID             toolutil.StringOrInt `json:"group_id"                       jsonschema:"Group ID or URL-encoded path,required"`
	State               string               `json:"state,omitempty"                jsonschema:"Filter by state (opened, closed, all)"`
	Labels              []string             `json:"labels,omitempty"               jsonschema:"Label names to filter by"`
	NotLabels           []string             `json:"not_labels,omitempty"           jsonschema:"Label names to exclude"`
	WithLabelsDetails   *bool                `json:"with_labels_details,omitempty"  jsonschema:"Return label objects with full details instead of just names"`
	Milestone           string               `json:"milestone,omitempty"            jsonschema:"Milestone title to filter by"`
	NotMilestone        string               `json:"not_milestone,omitempty"        jsonschema:"Milestone title to exclude"`
	Scope               string               `json:"scope,omitempty"                jsonschema:"Scope (created_by_me, assigned_to_me, all)"`
	Search              string               `json:"search,omitempty"               jsonschema:"Search in title and description"`
	In                  string               `json:"in,omitempty"                   jsonschema:"Fields the search query applies to (title, description, or title,description)"`
	AssigneeID          toolutil.StringOrInt `json:"assignee_id,omitempty"          jsonschema:"Filter by assignee: a user ID, None for issues nobody is assigned, or Any for issues somebody is"`
	NotAssigneeID       *int64               `json:"not_assignee_id,omitempty"      jsonschema:"Exclude issues assigned to this user ID"`
	AssigneeUsername    string               `json:"assignee_username,omitempty"    jsonschema:"Filter by assignee username"`
	NotAssigneeUsername string               `json:"not_assignee_username,omitempty" jsonschema:"Exclude issues assigned to this username"`
	AuthorID            *int64               `json:"author_id,omitempty"            jsonschema:"Filter by author user ID"`
	NotAuthorID         *int64               `json:"not_author_id,omitempty"        jsonschema:"Exclude issues authored by this user ID"`
	AuthorUsername      string               `json:"author_username,omitempty"      jsonschema:"Filter by author username"`
	NotAuthorUsername   string               `json:"not_author_username,omitempty"  jsonschema:"Exclude issues authored by this username"`
	MyReactionEmoji     string               `json:"my_reaction_emoji,omitempty"    jsonschema:"Filter by issues you reacted to with this emoji (or None/Any)"`
	IIDs                []int64              `json:"iids,omitempty"                 jsonschema:"Filter by issue internal IDs"`
	IssueType           string               `json:"issue_type,omitempty"           jsonschema:"Filter by issue type: issue, incident, task or ticket, or another one the schema lists"`
	IterationID         *int64               `json:"iteration_id,omitempty"         tier:"premium" jsonschema:"Filter by iteration ID. Refused beside iteration_title"`
	Confidential        *bool                `json:"confidential,omitempty"         jsonschema:"Filter by confidential status"`
	DueDate             string               `json:"due_date,omitempty"             jsonschema:"Filter by due date keyword, not a date: 0 (no due date), any, overdue, today, tomorrow, week, month or next_month_and_previous_two_weeks"`
	OrderBy             string               `json:"order_by,omitempty"             jsonschema:"Field to order by: created_at (the default), due_date, label_priority, milestone_due, popularity, priority, relative_position, title or updated_at, or another one the schema lists"`
	Sort                string               `json:"sort,omitempty"                 jsonschema:"Sort direction (asc, desc)"`
	CreatedAfter        string               `json:"created_after,omitempty"        jsonschema:"Return issues created after date (ISO 8601)"`
	CreatedBefore       string               `json:"created_before,omitempty"       jsonschema:"Return issues created before date (ISO 8601)"`
	UpdatedAfter        string               `json:"updated_after,omitempty"        jsonschema:"Return issues updated after date (ISO 8601)"`
	UpdatedBefore       string               `json:"updated_before,omitempty"       jsonschema:"Return issues updated before date (ISO 8601)"`
	NonArchived         *bool                `json:"non_archived,omitempty"         jsonschema:"Whether to leave out the issues of an archived project, which GitLab does unless it is false. Pass false to return them as well"`
	PlanningFilters
	toolutil.PaginationInput
}

// ListGroupOutput holds a paginated list of group issues.
type ListGroupOutput struct {
	toolutil.HintableOutput
	Issues     []Output                  `json:"issues"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ToBasicOutput converts a GitLab API [gl.Issue] to [BasicOutput], pairing
// what the SDK decoded with the extra fields read off the captured response.
// It extracts author, milestone and assignees, formats timestamps as RFC 3339
// strings, and normalizes nil labels and assignees to empty slices.
func ToBasicOutput(issue *gl.Issue, extra toolutil.IssueBasicExtra) BasicOutput {
	out := BasicOutput{
		ID:          issue.ID,
		IID:         issue.IID,
		Title:       issue.Title,
		Description: issue.Description,
		State:       issue.State,
		Labels:      []string(issue.Labels),
		WebURL:      issue.WebURL,
	}
	if out.Labels == nil {
		out.Labels = []string{}
	}
	out.Author = toolutil.NewIssueUserOutputFromIssueAuthor(issue.Author)
	out.Milestone = mrMilestoneOutputPtr(issue.Milestone)
	out.Assignees = toolutil.NewIssueUserOutputsFromIssueAssignees(issue.Assignees)
	if out.Assignees == nil {
		out.Assignees = []*toolutil.IssueUserOutput{}
	}
	// The singular Assignee field is deprecated upstream in favor of Assignees,
	// but the 1:1 audit requires surfacing every SDK field, so it is mirrored
	// verbatim.
	out.Assignee = toolutil.NewIssueUserOutputFromIssueAssignee(issue.Assignee) //nolint:staticcheck // SA1019: surfaced for 1:1 SDK fidelity
	if issue.CreatedAt != nil {
		out.CreatedAt = issue.CreatedAt.Format(time.RFC3339)
	}
	if issue.UpdatedAt != nil {
		out.UpdatedAt = issue.UpdatedAt.Format(time.RFC3339)
	}
	if issue.ClosedAt != nil {
		out.ClosedAt = issue.ClosedAt.Format(time.RFC3339)
	}
	if issue.DueDate != nil {
		out.DueDate = time.Time(*issue.DueDate).Format("2006-01-02")
	}
	out.Confidential = issue.Confidential
	out.DiscussionLocked = issue.DiscussionLocked
	out.ProjectID = issue.ProjectID
	out.Weight = extra.Weight
	out.MergeRequestCount = issue.MergeRequestCount
	if issue.IssueType != nil {
		out.IssueType = *issue.IssueType
	}
	out.ClosedBy = toolutil.NewIssueUserOutputFromIssueCloser(issue.ClosedBy)
	out.UserNotesCount = issue.UserNotesCount
	out.Upvotes = issue.Upvotes
	out.Downvotes = issue.Downvotes
	out.TimeStats = timeStatsPtr(issue.TimeStats)
	out.TaskCompletionStatus = toolutil.NewTaskCompletionStatusOutput(issue.TaskCompletionStatus)
	out.BlockingIssuesCount = extra.BlockingIssuesCount
	out.StartDate = extra.StartDate
	out.Type = extra.Type
	return out
}

// issueOutput finishes a handler that answers with one issue: it reads the
// fields client-go does not model off the captured answer and pairs them with
// what the SDK decoded.
func issueOutput(op string, issue *gl.Issue, captured *gitlabclient.ResponseCapture) (Output, error) {
	extra, err := toolutil.CapturedIssue(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	out := ToOutput(issue, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// issueListOutput finishes a handler that answers with a page of issues, one
// extra per issue in order.
func issueListOutput(op string, issues []*gl.Issue, resp *gl.Response, captured *gitlabclient.ResponseCapture) (ListOutput, error) {
	extras, err := toolutil.CapturedIssues(captured, len(issues))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(op, err)
	}
	out := make([]Output, len(issues))
	for i, issue := range issues {
		out[i] = ToOutput(issue, extras[i])
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return ListOutput{Issues: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ToBasicOutputs converts a page of issues as API::Entities::IssueBasic
// renders them, one extra per issue in order. It is what a package outside
// this one calls when its own route presents the basic entity rather than the
// full issue: search, and the merge request's closed and related issues,
// which convert a whole page before setting an external tracker's rows apart.
func ToBasicOutputs(list []*gl.Issue, captured *gitlabclient.ResponseCapture) ([]BasicOutput, error) {
	extras, err := toolutil.CapturedIssueBasics(captured, len(list))
	if err != nil {
		return nil, err
	}
	out := make([]BasicOutput, len(list))
	for i, issue := range list {
		out[i] = ToBasicOutput(issue, extras[i])
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ToOutput converts an issue as the issues API renders it: everything
// [ToBasicOutput] carries plus what only API::Entities::Issue adds.
func ToOutput(issue *gl.Issue, extra toolutil.IssueExtra) Output {
	out := Output{BasicOutput: ToBasicOutput(issue, extra.IssueBasicExtra)}
	out.LabelDetails = toolutil.NewLabelDetailsOutputs(issue.LabelDetails)
	out.HealthStatus = issue.HealthStatus
	out.References = toolutil.NewReferencesOutput(issue.References)
	out.Subscribed = issue.Subscribed
	out.MovedToID = issue.MovedToID
	out.EpicIssueID = issue.EpicIssueID
	out.ServiceDeskReplyTo = issue.ServiceDeskReplyTo
	out.Epic = toolutil.NewEpicOutput(issue.Epic)
	out.Iteration = toolutil.NewIterationOutputFromGroupIteration(issue.Iteration)
	out.Links = toolutil.NewIssueLinksOutput(issue.Links)
	out.EpicIID = extra.EpicIID
	out.HasTasks = extra.HasTasks
	out.Imported = extra.Imported
	out.ImportedFrom = extra.ImportedFrom
	out.Severity = extra.Severity
	out.TaskStatus = extra.TaskStatus
	out.LockVersion = issue.LockVersion
	return out
}

// Create creates a new issue in the specified GitLab project.
// It maps all optional fields (description, labels, assignees, milestone,
// due date, confidential) to the GitLab API request.
// Returns the created issue or an error if the API call fails.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("issueCreate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if err := toolutil.ConfirmQuickActions(ctx, "issueCreate", input.Description); err != nil {
		return Output{}, err
	}
	opts, err := buildCreateOpts(input)
	if err != nil {
		return Output{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	issue, _, err := client.GL().Issues.CreateIssue(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
			"add_labels":        labelOptions(input.AddLabels),
			"remove_labels":     labelOptions(input.RemoveLabels),
			"discussion_locked": input.DiscussionLocked,
		}))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return Output{}, toolutil.WrapErrWithHint("issueCreate", err,
				"verify project_id with project.get; the project must exist and your token must have at least Reporter role")
		}
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
			return Output{}, toolutil.WrapErrWithHint("issueCreate", err,
				"check that referenced labels, assignee_ids and milestone_id exist in this project (use project.label_list, user.get, project.milestone_list)")
		}
		return Output{}, toolutil.WrapErrWithMessage("issueCreate", err)
	}
	return issueOutput("issueCreate", issue, captured)
}

// buildCreateOpts maps CreateInput fields to the GitLab API create options.
func buildCreateOpts(input CreateInput) (*gl.CreateIssueOptions, error) {
	if err := checkWeight("issueCreate", input.Weight); err != nil {
		return nil, err
	}
	if err := checkMilestoneChoice("issueCreate", input.Milestone, input.MilestoneID != 0); err != nil {
		return nil, err
	}
	opts := &gl.CreateIssueOptions{
		Title: new(input.Title),
	}
	if input.IID != 0 {
		opts.IID = new(input.IID)
	}
	if input.Description != "" {
		opts.Description = new(toolutil.NormalizeText(input.Description))
	}
	if input.AssigneeID != 0 {
		opts.AssigneeID = new(input.AssigneeID)
	}
	if len(input.AssigneeIDs) > 0 {
		opts.AssigneeIDs = &input.AssigneeIDs
	}
	opts.Labels = labelOptions(input.Labels)
	if input.MilestoneID > 0 {
		opts.MilestoneID = new(input.MilestoneID)
	}
	if input.DueDate != "" {
		d, err := parseDueDate(input.DueDate)
		if err != nil {
			return nil, err
		}
		opts.DueDate = d
	}
	if input.StartDate != "" {
		d, err := toolutil.ParseDateField("start_date", input.StartDate)
		if err != nil {
			return nil, err
		}
		opts.StartDate = d
	}
	applyCreateExtraOpts(opts, input)
	createdAt, err := toolutil.ParseTimeField("created_at", input.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("issueCreate: %w", err)
	}
	opts.CreatedAt = createdAt
	if input.MergeRequestToResolveDiscussionsOf > 0 {
		opts.MergeRequestToResolveDiscussionsOf = new(input.MergeRequestToResolveDiscussionsOf)
	}
	if input.DiscussionToResolve != "" {
		opts.DiscussionToResolve = new(input.DiscussionToResolve)
	}
	return opts, nil
}

// applyCreateExtraOpts sets optional non-error-returning fields on the create options.
func applyCreateExtraOpts(opts *gl.CreateIssueOptions, input CreateInput) {
	if input.Confidential != nil {
		opts.Confidential = input.Confidential
	}
	if input.IssueType != "" {
		opts.IssueType = new(input.IssueType)
	}
	opts.Weight = input.Weight
	if input.EpicID > 0 {
		opts.EpicID = new(input.EpicID)
	}
	if input.Milestone != "" {
		opts.Milestone = new(input.Milestone)
	}
	if input.Severity != "" {
		opts.Severity = new(input.Severity)
	}
}

// checkMilestoneChoice refuses a milestone named both by title and by ID
// before any request. lib/api/issues.rb declares milestone and milestone_id
// mutually exclusive and answers 400 for the pair, so the refusal names both
// and says to keep one.
func checkMilestoneChoice(op, title string, idSet bool) error {
	if title != "" && idSet {
		return fmt.Errorf("%s: milestone and milestone_id are mutually exclusive, so pass the milestone's title or its ID, not both", op)
	}
	return nil
}

// checkWeight refuses a weight below 0 before any request, naming the field
// and quoting the value. 0 is a weight of its own and is sent like any other,
// which a plain int64 behind a "> 0" guard could not do (issue 1297).
func checkWeight(op string, weight *int64) error {
	if weight != nil && *weight < 0 {
		return fmt.Errorf("%s: weight must be 0 or higher, got %d", op, *weight)
	}
	return nil
}

// Get retrieves a single issue by its internal ID from a GitLab project.
// Returns the issue details or an error if the issue is not found.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("issueGet: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.IssueIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("issueGet", "issue_iid")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	issue, _, err := client.GL().Issues.GetIssue(string(input.ProjectID), input.IssueIID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return Output{}, toolutil.WrapErrWithHint("issueGet", err,
				"verify project_id and issue_iid; use issue.list to see existing issues in the project")
		}
		return Output{}, toolutil.WrapErrWithMessage("issueGet", err)
	}
	return issueOutput("issueGet", issue, captured)
}

// optStr returns a pointer to s, or nil when s is empty, so optional string
// filters are omitted from the query rather than sent as an empty value.
func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// labelOptions converts a label-name slice into a *gl.LabelOptions, or nil when
// empty.
func labelOptions(values []string) *gl.LabelOptions {
	if len(values) == 0 {
		return nil
	}
	labels := gl.LabelOptions(values)
	return &labels
}

// optIIDs returns a pointer to the IID slice, or nil when empty.
func optIIDs(iids []int64) *[]int64 {
	if len(iids) == 0 {
		return nil
	}
	return &iids
}

// oneID puts one ID in the list client-go types the negated author and
// assignee of the global list as, or returns nil when the caller left it out.
// GitLab declares each as one integer and reads the last of several.
func oneID(id *int64) *[]int64 {
	if id == nil {
		return nil
	}
	return &[]int64{*id}
}

// List retrieves a paginated list of issues for a GitLab project.
// Supports filtering by state, labels, milestone, search text, assignee,
// author, negation filters, iteration, and sorting. Returns the issues with
// pagination metadata.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, errors.New("issueList: project_id is required. Use project.list to find the project ID first, then pass it as project_id")
	}
	assignee, filterErr := toolutil.AssigneeFilter("assignee_id", input.AssigneeID)
	if filterErr != nil {
		return ListOutput{}, fmt.Errorf("issueList: %w", filterErr)
	}
	planning, filterErr := input.read(listedBeside{input.Milestone, input.NotMilestone, input.IterationID}, true)
	if filterErr != nil {
		return ListOutput{}, fmt.Errorf("issueList: %w", filterErr)
	}
	opts := &gl.ListProjectIssuesOptions{
		State:               optStr(input.State),
		Labels:              labelOptions(input.Labels),
		NotLabels:           labelOptions(input.NotLabels),
		WithLabelDetails:    input.WithLabelsDetails,
		Milestone:           optStr(input.Milestone),
		NotMilestone:        optStr(input.NotMilestone),
		Scope:               optStr(input.Scope),
		Search:              optStr(input.Search),
		In:                  optStr(input.In),
		AssigneeID:          assignee,
		NotAssigneeID:       input.NotAssigneeID,
		AssigneeUsername:    optStr(input.AssigneeUsername),
		NotAssigneeUsername: optStr(input.NotAssigneeUsername),
		AuthorID:            input.AuthorID,
		NotAuthorID:         input.NotAuthorID,
		AuthorUsername:      optStr(input.AuthorUsername),
		NotAuthorUsername:   optStr(input.NotAuthorUsername),
		MyReactionEmoji:     optStr(input.MyReactionEmoji),
		IIDs:                optIIDs(input.IIDs),
		IssueType:           optStr(input.IssueType),
		IterationID:         input.IterationID,
		Confidential:        input.Confidential,
		OrderBy:             optStr(input.OrderBy),
		Sort:                optStr(input.Sort),
		MilestoneID:         optStr(input.MilestoneID),
		NotMilestoneID:      optStr(input.NotMilestoneID),
		NotIIDs:             optIIDs(input.NotIIDs),
		ClosedByID:          input.ClosedByID,
		EpicID:              planning.epicID,
		Weight:              planning.weight,
		NotWeight:           input.NotWeight,
		IterationTitle:      optStr(input.IterationTitle),
		NotIterationID:      planning.notIterationID,
		NotIterationTitle:   optStr(input.NotIterationTitle),
		HealthStatus:        optStr(input.HealthStatus),
	}
	if err := applyIssueListFilters(
		issueListFilterValues{input.CreatedAfter, input.CreatedBefore, input.UpdatedAfter, input.UpdatedBefore, input.DueDate},
		issueListFilterDests{&opts.CreatedAfter, &opts.CreatedBefore, &opts.UpdatedAfter, &opts.UpdatedBefore, &opts.DueDate},
	); err != nil {
		return ListOutput{}, fmt.Errorf("issueList: %w", err)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, input.KeysetPaginationInput)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	issues, resp, err := client.GL().Issues.ListProjectIssues(string(input.ProjectID), opts, gl.WithContext(ctx), toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("issueList", err, http.StatusNotFound,
			"verify the project exists with project.get. Issues must be enabled in project settings")
	}
	return issueListOutput("issueList", issues, resp, captured)
}

// buildUpdateOpts maps UpdateInput fields to the GitLab API update options.
// A field the caller left out is left unset. The fields an update can empty
// decide presence by nil rather than by their value, so the value that
// empties each one reaches GitLab (issue 1297): a description of "" is sent
// as "", a due date or start date of "" as null through client-go's
// ResetDueDate and ResetStartDate, an empty assignee list as [], an empty
// label list as "", a weight of 0 as 0 and a null weight as null through
// client-go's ResetWeight. Returns an error if due_date or start_date does not
// parse, the weight is negative, or the milestone is named both by title and
// by ID.
func buildUpdateOpts(input UpdateInput) (*gl.UpdateIssueOptions, error) {
	if err := checkWeight("issueUpdate", input.Weight.Ptr()); err != nil {
		return nil, err
	}
	if err := checkMilestoneChoice("issueUpdate", input.Milestone, input.MilestoneID != nil); err != nil {
		return nil, err
	}
	opts := &gl.UpdateIssueOptions{}
	if input.Title != "" {
		opts.Title = new(input.Title)
	}
	if input.Description != nil {
		opts.Description = new(toolutil.NormalizeText(*input.Description))
	}
	if input.StateEvent != "" {
		opts.StateEvent = new(input.StateEvent)
	}
	// assignee_id 0 unassigns everybody and epic_id 0 takes the issue out of
	// its epic, so presence is decided by nil for both and never by the
	// value (issue 1306).
	if input.AssigneeID != nil {
		opts.AssigneeID = input.AssigneeID
	}
	if input.AssigneeIDs != nil {
		opts.AssigneeIDs = &input.AssigneeIDs
	}
	if input.Labels != nil {
		labels := gl.LabelOptions(input.Labels)
		opts.Labels = &labels
	}
	opts.AddLabels = labelOptions(input.AddLabels)
	opts.RemoveLabels = labelOptions(input.RemoveLabels)
	if input.MilestoneID != nil {
		opts.MilestoneID = input.MilestoneID
	}
	if input.Milestone != "" {
		opts.Milestone = new(input.Milestone)
	}
	if input.DueDate != nil {
		d, err := parseDueDate(*input.DueDate)
		if err != nil {
			return nil, err
		}
		opts.DueDate = d
		opts.ResetDueDate = d == nil
	}
	// An empty start date is the caller removing it, which client-go sends
	// as null through ResetStartDate, as it does the due date.
	if input.StartDate != nil {
		d, err := toolutil.ParseDateField("start_date", *input.StartDate)
		if err != nil {
			return nil, err
		}
		opts.StartDate = d
		opts.ResetStartDate = d == nil
	}
	if input.Confidential != nil {
		opts.Confidential = input.Confidential
	}
	if input.IssueType != "" {
		opts.IssueType = new(input.IssueType)
	}
	if input.Severity != "" {
		opts.Severity = new(input.Severity)
	}
	// GitLab removes a weight when it is sent null, which ResetWeight writes;
	// 0 is a weight and goes out as one.
	opts.Weight = input.Weight.Ptr()
	opts.ResetWeight = input.Weight.IsNull()
	opts.EpicID = input.EpicID
	if input.DiscussionLocked != nil {
		opts.DiscussionLocked = input.DiscussionLocked
	}
	updatedAt, err := toolutil.ParseTimeField("updated_at", input.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("issueUpdate: %w", err)
	}
	opts.UpdatedAt = updatedAt
	opts.LockVersion = input.LockVersion
	return opts, nil
}

// Update modifies an existing issue in a GitLab project.
// Only non-zero fields in the input are applied. Supports changing title,
// description, state, assignees, labels (replace, add, remove), milestone,
// due date, and confidential flag. Returns the updated issue.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("issueUpdate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.IssueIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("issueUpdate", "issue_iid")
	}
	if err := toolutil.ConfirmQuickActionsOptional(ctx, "issueUpdate", input.Description); err != nil {
		return Output{}, err
	}
	opts, err := buildUpdateOpts(input)
	if err != nil {
		return Output{}, err
	}
	// After the options, so a malformed date is refused before the guard
	// spends a read on the assignees.
	if askErr := confirmUpdateRemovals(ctx, client, input); askErr != nil {
		return Output{}, askErr
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	issue, _, err := client.GL().Issues.UpdateIssue(string(input.ProjectID), input.IssueIID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return Output{}, toolutil.WrapErrWithHint("issueUpdate", err,
				"verify project_id and issue_iid. Use issue.list to check available issues")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("issueUpdate", err, http.StatusConflict,
			"the title or description changed after the issue was read. Label and state changes of this request may already be applied. Read the issue again with issue.get and retry with the lock_version it returns")
	}
	return issueOutput("issueUpdate", issue, captured)
}

// Delete permanently removes an issue from a GitLab project.
// Returns an error if the issue does not exist or the user lacks permission.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("issueDelete: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.IssueIID <= 0 {
		return toolutil.ErrRequiredInt64("issueDelete", "issue_iid")
	}
	_, err := client.GL().Issues.DeleteIssue(string(input.ProjectID), input.IssueIID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return toolutil.WrapErrWithHint("issueDelete", err,
				"only project owners or administrators can delete issues. Use issue.update with state_event='close' instead")
		}
		return toolutil.WrapErrWithMessage("issueDelete", err)
	}
	return nil
}

// issueListFilterValues are the filters the three issue lists share, as the
// caller wrote them.
type issueListFilterValues struct {
	createdAfter, createdBefore, updatedAfter, updatedBefore, dueDate string
}

// issueListFilterDests are where each list's options take those filters.
type issueListFilterDests struct {
	createdAfter, createdBefore, updatedAfter, updatedBefore **time.Time
	dueDate                                                  **string
}

// applyIssueListFilters parses the created and updated bounds and the due
// date keyword the three issue lists share into their option fields, refusing
// the call on the first value that does not parse. Each of them used to reach
// GitLab as nothing, or as a value GitLab ignores, and the list went out
// unfiltered (issue 1308).
func applyIssueListFilters(values issueListFilterValues, dests issueListFilterDests) error {
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: values.createdAfter, Dest: dests.createdAfter},
		toolutil.TimeInput{Field: "created_before", Value: values.createdBefore, Dest: dests.createdBefore},
		toolutil.TimeInput{Field: "updated_after", Value: values.updatedAfter, Dest: dests.updatedAfter},
		toolutil.TimeInput{Field: "updated_before", Value: values.updatedBefore, Dest: dests.updatedBefore},
	); err != nil {
		return err
	}
	dueDate, err := dueDateFilter(values.dueDate)
	if err != nil {
		return err
	}
	*dests.dueDate = dueDate
	return nil
}

// dueDateFilterKeywords are the values the due_date filter of an issue list
// matches, in the order GitLab's Issue model declares them. GitLab's finder
// compares the parameter with each name in turn and applies no filter when
// none matches, so a date, which is what a caller sends to a parameter named
// due_date, answers with the whole list.
var dueDateFilterKeywords = []string{"0", "any", "overdue", "today", "tomorrow", "week", "month", "next_month_and_previous_two_weeks"}

// dueDateFilter reads the due_date filter of an issue list, refusing a value
// that is none of [dueDateFilterKeywords] before any request is made.
func dueDateFilter(value string) (*string, error) {
	if value == "" {
		return nil, nil //nolint:nilnil // an empty value is the filter left out, which the caller sends as nothing
	}
	if !slices.Contains(dueDateFilterKeywords, value) {
		return nil, fmt.Errorf("due_date must be one of 0 (no due date), any, overdue, today, tomorrow, week, month or next_month_and_previous_two_weeks; it filters by keyword and takes no date, got %q", value)
	}
	return &value, nil
}

// parseDueDate reads a due date through the parser every date input shares:
// YYYY-MM-DD, or an RFC 3339 timestamp read for the day it names, which
// GitLab's Date parameter coerces the same way.
func parseDueDate(s string) (*gl.ISOTime, error) {
	return toolutil.ParseDateField("due_date", s)
}

// ListGroup retrieves a paginated list of issues across the projects of a
// group. GitLab defaults non_archived to true on this route, so the issues of
// archived projects are left out unless the caller passes it false.
func ListGroup(ctx context.Context, client *gitlabclient.Client, input ListGroupInput) (ListGroupOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListGroupOutput{}, err
	}
	if input.GroupID == "" {
		return ListGroupOutput{}, errors.New("issueListGroup: group_id is required. Use group.list to find the ID first, then pass it as group_id")
	}
	assignee, filterErr := toolutil.AssigneeFilter("assignee_id", input.AssigneeID)
	if filterErr != nil {
		return ListGroupOutput{}, fmt.Errorf("issueListGroup: %w", filterErr)
	}
	planning, filterErr := input.read(listedBeside{input.Milestone, input.NotMilestone, input.IterationID}, true)
	if filterErr != nil {
		return ListGroupOutput{}, fmt.Errorf("issueListGroup: %w", filterErr)
	}

	opts := &gl.ListGroupIssuesOptions{
		NonArchived:         input.NonArchived,
		State:               optStr(input.State),
		Labels:              labelOptions(input.Labels),
		NotLabels:           labelOptions(input.NotLabels),
		WithLabelDetails:    input.WithLabelsDetails,
		Milestone:           optStr(input.Milestone),
		NotMilestone:        optStr(input.NotMilestone),
		Scope:               optStr(input.Scope),
		Search:              optStr(input.Search),
		In:                  optStr(input.In),
		AssigneeID:          assignee,
		NotAssigneeID:       input.NotAssigneeID,
		AssigneeUsername:    optStr(input.AssigneeUsername),
		NotAssigneeUsername: optStr(input.NotAssigneeUsername),
		AuthorID:            input.AuthorID,
		NotAuthorID:         input.NotAuthorID,
		AuthorUsername:      optStr(input.AuthorUsername),
		NotAuthorUsername:   optStr(input.NotAuthorUsername),
		MyReactionEmoji:     optStr(input.MyReactionEmoji),
		IIDs:                optIIDs(input.IIDs),
		IssueType:           optStr(input.IssueType),
		IterationID:         input.IterationID,
		Confidential:        input.Confidential,
		OrderBy:             optStr(input.OrderBy),
		Sort:                optStr(input.Sort),
		MilestoneID:         optStr(input.MilestoneID),
		NotMilestoneID:      optStr(input.NotMilestoneID),
		NotIIDs:             optIIDs(input.NotIIDs),
		ClosedByID:          input.ClosedByID,
		EpicID:              planning.epicID,
		Weight:              planning.weight,
		NotWeight:           input.NotWeight,
		IterationTitle:      optStr(input.IterationTitle),
		NotIterationID:      planning.notIterationID,
		NotIterationTitle:   optStr(input.NotIterationTitle),
		HealthStatus:        optStr(input.HealthStatus),
	}
	if err := applyIssueListFilters(
		issueListFilterValues{input.CreatedAfter, input.CreatedBefore, input.UpdatedAfter, input.UpdatedBefore, input.DueDate},
		issueListFilterDests{&opts.CreatedAfter, &opts.CreatedBefore, &opts.UpdatedAfter, &opts.UpdatedBefore, &opts.DueDate},
	); err != nil {
		return ListGroupOutput{}, fmt.Errorf("issueListGroup: %w", err)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	issues, resp, err := client.GL().Issues.ListGroupIssues(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListGroupOutput{}, toolutil.WrapErrWithStatusHint("issueListGroup", err, http.StatusNotFound,
			"verify the group exists with group.get. Use full_path or numeric ID")
	}

	page, err := issueListOutput("issueListGroup", issues, resp, captured)
	if err != nil {
		return ListGroupOutput{}, err
	}
	return ListGroupOutput{Issues: page.Issues, Pagination: page.Pagination}, nil
}

// ListAllInput defines parameters for GitLab's global issue list, GET /issues
// (no project scope), which answers only the issues the caller created unless
// Scope names another scope.
type ListAllInput struct {
	State               string               `json:"state,omitempty"                jsonschema:"Filter by state (opened, closed, all)"`
	Labels              []string             `json:"labels,omitempty"               jsonschema:"Label names to filter by"`
	NotLabels           []string             `json:"not_labels,omitempty"           jsonschema:"Label names to exclude"`
	WithLabelsDetails   *bool                `json:"with_labels_details,omitempty"  jsonschema:"Return label objects with full details instead of just names"`
	Milestone           string               `json:"milestone,omitempty"            jsonschema:"Milestone title to filter by"`
	NotMilestone        string               `json:"not_milestone,omitempty"        jsonschema:"Milestone title to exclude"`
	Scope               string               `json:"scope,omitempty"                jsonschema:"Which issues to return: created_by_me (the caller's own, and GitLab's default when scope is omitted), assigned_to_me, or all (every issue the caller can see in a project that is not archived, which GitLab.com may refuse on this list, and if it does, list a group's or a project's issues instead)"`
	Search              string               `json:"search,omitempty"               jsonschema:"Search in title and description"`
	In                  string               `json:"in,omitempty"                   jsonschema:"Fields the search query applies to (title, description, or title,description)"`
	AssigneeID          toolutil.StringOrInt `json:"assignee_id,omitempty"          jsonschema:"Filter by assignee: a user ID, None for issues nobody is assigned, or Any for issues somebody is"`
	NotAssigneeID       *int64               `json:"not_assignee_id,omitempty"      jsonschema:"Exclude issues assigned to this user ID"`
	AssigneeUsername    string               `json:"assignee_username,omitempty"    jsonschema:"Filter by assignee username"`
	NotAssigneeUsername string               `json:"not_assignee_username,omitempty" jsonschema:"Exclude issues assigned to this username"`
	AuthorID            *int64               `json:"author_id,omitempty"            jsonschema:"Filter by author user ID"`
	NotAuthorID         *int64               `json:"not_author_id,omitempty"        jsonschema:"Exclude issues authored by this user ID"`
	AuthorUsername      string               `json:"author_username,omitempty"      jsonschema:"Filter by author username"`
	NotAuthorUsername   string               `json:"not_author_username,omitempty"  jsonschema:"Exclude issues authored by this username"`
	MyReactionEmoji     string               `json:"my_reaction_emoji,omitempty"    jsonschema:"Filter by issues you reacted to with this emoji (or None/Any)"`
	IIDs                []int64              `json:"iids,omitempty"                 jsonschema:"Filter by issue internal IDs"`
	IssueType           string               `json:"issue_type,omitempty"           jsonschema:"Filter by issue type: issue, incident, task or ticket, or another one the schema lists"`
	IterationID         *int64               `json:"iteration_id,omitempty"         tier:"premium" jsonschema:"Filter by iteration ID. Refused beside iteration_title"`
	Confidential        *bool                `json:"confidential,omitempty"         jsonschema:"Filter by confidential status"`
	DueDate             string               `json:"due_date,omitempty"             jsonschema:"Filter by due date keyword, not a date: 0 (no due date), any, overdue, today, tomorrow, week, month or next_month_and_previous_two_weeks"`
	OrderBy             string               `json:"order_by,omitempty"             jsonschema:"Field to order by: created_at (the default), due_date, label_priority, milestone_due, popularity, priority, relative_position, title or updated_at, or another one the schema lists"`
	Sort                string               `json:"sort,omitempty"                 jsonschema:"Sort direction (asc, desc)"`
	CreatedAfter        string               `json:"created_after,omitempty"        jsonschema:"Return issues created after date (ISO 8601)"`
	CreatedBefore       string               `json:"created_before,omitempty"       jsonschema:"Return issues created before date (ISO 8601)"`
	UpdatedAfter        string               `json:"updated_after,omitempty"        jsonschema:"Return issues updated after date (ISO 8601)"`
	UpdatedBefore       string               `json:"updated_before,omitempty"       jsonschema:"Return issues updated before date (ISO 8601)"`
	NonArchived         *bool                `json:"non_archived,omitempty"         jsonschema:"Whether to leave out the issues of an archived project, which GitLab does unless it is false. Pass false to return them as well"`
	PlanningFilters
	toolutil.PaginationInput
}

// ListAllOutput holds a page of issues from the global scope. It carries the
// same fields as [ListOutput] and exists to be a type of its own: the Markdown
// registry is keyed by the Go type, so while both list actions answered with
// one type only one formatter could be registered for the two of them, and the
// global listing rendered under the project listing's heading and hints,
// telling a reader to pass a project_id the action does not take.
type ListAllOutput ListOutput

// scopeAllRefusal is the sentence GitLab.com refuses scope=all on the global
// issue list with when it does: reject_global_scope_all! in lib/api/issues.rb,
// behind the gitlab_com_derisk feature flag restrict_global_issues_scope_all
// (19.6, off by default), answers a 400 whose message is "400 Bad request - ",
// this sentence and the scopes and lists to use instead. The flag's actor is
// the caller and GitLab.com is rolling it out to a share of users, so one
// caller may be refused while another is answered; the handler sends what it
// was given and reads the answer. The status alone does not say it, since
// GitLab answers 400 for any parameter it cannot read.
const scopeAllRefusal = "`scope=all` is not supported on this endpoint"

// hintScopeAllRefused is the remedy for that refusal, shown only once
// GitLab.com has refused. GitLab Self-Managed and Dedicated accept scope=all
// here, so the action keeps offering it, and the project and group lists
// answer with the issues the caller can see in them whatever the instance.
// The group list, like this one, defaults non_archived to true, so it leaves
// out the issues of archived projects until it is passed false, while the
// project list returns them always.
const hintScopeAllRefused = "GitLab.com refused scope=all on the global issue list, a restriction it is rolling out per user and GitLab Self-Managed and Dedicated do not apply: pass scope=created_by_me or scope=assigned_to_me, or list one group's or project's issues with issue.list_group or issue.list, which return the issues the caller can see in it. The group list leaves out the issues of archived projects unless non_archived is false, as this one does, and the project list returns them"

// refusesGlobalScopeAll reports whether GitLab answered err with GitLab.com's
// refusal of scope=all on the global issue list (issue 1779).
func refusesGlobalScopeAll(err error) bool {
	return toolutil.IsHTTPStatus(err, http.StatusBadRequest) && toolutil.ContainsAny(err, scopeAllRefusal)
}

// ListAll retrieves a page of GitLab's global issue list. The scope is passed
// through as the caller wrote it, so an omitted one gets GitLab's default,
// created_by_me: the issues the caller created, not every issue it can see,
// which takes scope=all, and which GitLab.com may refuse on this list. Whatever
// the scope, GitLab leaves out the issues of archived projects unless
// non_archived is false.
func ListAll(ctx context.Context, client *gitlabclient.Client, input ListAllInput) (ListAllOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListAllOutput{}, err
	}
	assignee, filterErr := toolutil.AssigneeFilter("assignee_id", input.AssigneeID)
	if filterErr != nil {
		return ListAllOutput{}, fmt.Errorf("issueListAll: %w", filterErr)
	}
	planning, filterErr := input.read(listedBeside{input.Milestone, input.NotMilestone, input.IterationID}, false)
	if filterErr != nil {
		return ListAllOutput{}, fmt.Errorf("issueListAll: %w", filterErr)
	}

	opts := &gl.ListIssuesOptions{
		NonArchived:         input.NonArchived,
		State:               optStr(input.State),
		Labels:              labelOptions(input.Labels),
		NotLabels:           labelOptions(input.NotLabels),
		WithLabelDetails:    input.WithLabelsDetails,
		Milestone:           optStr(input.Milestone),
		NotMilestone:        optStr(input.NotMilestone),
		Scope:               optStr(input.Scope),
		Search:              optStr(input.Search),
		In:                  optStr(input.In),
		AssigneeID:          assignee,
		NotAssigneeID:       oneID(input.NotAssigneeID),
		AssigneeUsername:    optStr(input.AssigneeUsername),
		NotAssigneeUsername: optStr(input.NotAssigneeUsername),
		AuthorID:            input.AuthorID,
		NotAuthorID:         oneID(input.NotAuthorID),
		AuthorUsername:      optStr(input.AuthorUsername),
		NotAuthorUsername:   optStr(input.NotAuthorUsername),
		MyReactionEmoji:     optStr(input.MyReactionEmoji),
		IIDs:                optIIDs(input.IIDs),
		IssueType:           optStr(input.IssueType),
		IterationID:         input.IterationID,
		Confidential:        input.Confidential,
		OrderBy:             optStr(input.OrderBy),
		Sort:                optStr(input.Sort),
		MilestoneID:         optStr(input.MilestoneID),
		NotMilestoneID:      optStr(input.NotMilestoneID),
		NotIIDs:             optIIDs(input.NotIIDs),
		ClosedByID:          input.ClosedByID,
		EpicID:              planning.epicID,
		Weight:              planning.weight,
		NotWeight:           input.NotWeight,
		IterationTitle:      optStr(input.IterationTitle),
		NotIterationID:      planning.notIterationID,
		NotIterationTitle:   optStr(input.NotIterationTitle),
		HealthStatus:        optStr(input.HealthStatus),
	}
	if err := applyIssueListFilters(
		issueListFilterValues{input.CreatedAfter, input.CreatedBefore, input.UpdatedAfter, input.UpdatedBefore, input.DueDate},
		issueListFilterDests{&opts.CreatedAfter, &opts.CreatedBefore, &opts.UpdatedAfter, &opts.UpdatedBefore, &opts.DueDate},
	); err != nil {
		return ListAllOutput{}, fmt.Errorf("issueListAll: %w", err)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	result, resp, err := client.GL().Issues.ListIssues(opts, gl.WithContext(ctx))
	if err != nil {
		if refusesGlobalScopeAll(err) {
			return ListAllOutput{}, toolutil.WrapErrWithHint("issueListAll", err, hintScopeAllRefused)
		}
		// No scope is a remedy for this 401. GET /issues demands a user only
		// when scope is not all, and the API guard refuses a token it cannot
		// use whatever the scope, so the one cause left is the token.
		return ListAllOutput{}, toolutil.WrapErrWithStatusHint("issueListAll", err, http.StatusUnauthorized,
			"GitLab answers the global issue list with 401 only when it refused the token itself, not for a missing permission: check that the token is valid, has not expired and has not been revoked")
	}

	page, err := issueListOutput("issueListAll", result, resp, captured)
	return ListAllOutput(page), err
}

// GetByIDInput defines parameters for retrieving an issue by its global ID.
type GetByIDInput struct {
	IssueID int64 `json:"issue_id" jsonschema:"The global issue ID (not the project-scoped IID),required"`
}

// GetByID retrieves a single issue by its global numeric ID.
func GetByID(ctx context.Context, client *gitlabclient.Client, input GetByIDInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.IssueID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("issueGetByID", "issue_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	issue, _, err := client.GL().Issues.GetIssueByID(input.IssueID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("issueGetByID", err, http.StatusNotFound,
			"issue_id is the global database ID, not the project-scoped iid; for iid lookups use issue.get with project_id+issue_iid")
	}
	return issueOutput("issueGetByID", issue, captured)
}

// ReorderInput defines parameters for reordering an issue.
type ReorderInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID     int64                `json:"issue_iid"               jsonschema:"Issue internal ID,required"`
	MoveAfterID  *int64               `json:"move_after_id,omitempty"  jsonschema:"ID of issue to position after"`
	MoveBeforeID *int64               `json:"move_before_id,omitempty" jsonschema:"ID of issue to position before"`
}

// Reorder changes the position of an issue relative to other issues.
func Reorder(ctx context.Context, client *gitlabclient.Client, input ReorderInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("issueReorder: project_id is required")
	}
	if input.IssueIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("issueReorder", "issue_iid")
	}
	opts := &gl.ReorderIssueOptions{
		MoveAfterID:  input.MoveAfterID,
		MoveBeforeID: input.MoveBeforeID,
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	issue, _, err := client.GL().Issues.ReorderIssue(string(input.ProjectID), input.IssueIID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint("issueReorder", err,
				"exactly one of move_after_id or move_before_id must be set, and the referenced issue must be in the same project as issue_iid")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("issueReorder", err, http.StatusNotFound,
			hintVerifyIssue)
	}
	return issueOutput("issueReorder", issue, captured)
}

// MoveInput defines parameters for moving an issue to another project.
type MoveInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"     jsonschema:"Source project ID or URL-encoded path,required"`
	IssueIID    int64                `json:"issue_iid"      jsonschema:"Issue internal ID,required"`
	ToProjectID int64                `json:"to_project_id"  jsonschema:"Target project ID to move issue to,required"`
}

// Move moves an issue from one project to another.
func Move(ctx context.Context, client *gitlabclient.Client, input MoveInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("issueMove: project_id is required")
	}
	if input.IssueIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("issueMove", "issue_iid")
	}
	if input.ToProjectID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("issueMove", "to_project_id")
	}
	opts := &gl.MoveIssueOptions{
		ToProjectID: new(input.ToProjectID),
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	issue, _, err := client.GL().Issues.MoveIssue(string(input.ProjectID), input.IssueIID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint("issueMove", err,
				"target project not found or you lack access. Use project.list to verify the target project")
		}
		return Output{}, toolutil.WrapErrWithMessage("issueMove", err)
	}
	return issueOutput("issueMove", issue, captured)
}

// SubscribeInput defines parameters for subscribing to an issue.
type SubscribeInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Issue internal ID,required"`
}

// Subscribe subscribes the authenticated user to an issue for notifications.
func Subscribe(ctx context.Context, client *gitlabclient.Client, input SubscribeInput) (Output, error) {
	return changeIssueSubscription(ctx, client, input.ProjectID, input.IssueIID, "issueSubscribe",
		func(ctx context.Context, projectID string, issueIID int64) (*gl.Issue, *gl.Response, error) {
			return client.GL().Issues.SubscribeToIssue(projectID, issueIID, gl.WithContext(ctx))
		})
}

// UnsubscribeInput defines parameters for unsubscribing from an issue.
type UnsubscribeInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Issue internal ID,required"`
}

// Unsubscribe removes the authenticated user's subscription from an issue.
func Unsubscribe(ctx context.Context, client *gitlabclient.Client, input UnsubscribeInput) (Output, error) {
	return changeIssueSubscription(ctx, client, input.ProjectID, input.IssueIID, "issueUnsubscribe",
		func(ctx context.Context, projectID string, issueIID int64) (*gl.Issue, *gl.Response, error) {
			return client.GL().Issues.UnsubscribeFromIssue(projectID, issueIID, gl.WithContext(ctx))
		})
}

// changeIssueSubscription is the shared implementation behind [Subscribe]
// and [Unsubscribe]. It calls the provided change function (which performs
// the subscribe or unsubscribe API call) and falls back to a fresh [Get]
// when GitLab returns io.EOF or 304 Not Modified (no change occurred).
func changeIssueSubscription(ctx context.Context, client *gitlabclient.Client, projectID toolutil.StringOrInt, issueIID int64, operation string, change func(context.Context, string, int64) (*gl.Issue, *gl.Response, error)) (Output, error) {
	// The capture is installed here rather than in the two callers so the
	// closure they pass runs under it: it is what carries the fields the SDK
	// does not model.
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if projectID == "" {
		return Output{}, fmt.Errorf("%s: project_id is required", operation)
	}
	if issueIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64(operation, "issue_iid")
	}
	issue, _, err := change(ctx, string(projectID), issueIID)
	if err != nil {
		if errors.Is(err, io.EOF) || toolutil.IsHTTPStatus(err, http.StatusNotModified) {
			return Get(ctx, client, GetInput{ProjectID: projectID, IssueIID: issueIID})
		}
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return Output{}, toolutil.WrapErrWithHint(operation, err, hintConfirmIssueExists)
		}
		return Output{}, toolutil.WrapErrWithMessage(operation, err)
	}
	return issueOutput(operation, issue, captured)
}

// CreateTodoInput defines parameters for creating a to-do for an issue.
type CreateTodoInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Issue internal ID,required"`
}

// TodoOutput represents a to-do item created from an issue.
//
// POST /projects/:id/issues/:issue_iid/todo presents lib/api/entities/todo.rb.
// The to-do carries its own keys, its author and the instant it last changed;
// the issue it points at is the one the caller named, kept here as its title
// and URL, and the project it belongs to is the one the caller named too, so
// both are left to issue.get and project.get rather than repeated on a
// confirmation. A to-do raised on a project's issue belongs to no group, so the
// entity's group is never sent on this route.
type TodoOutput struct {
	toolutil.HintableOutput
	ID          int64                     `json:"id"`
	ActionName  string                    `json:"action_name"`
	TargetType  string                    `json:"target_type"`
	TargetTitle string                    `json:"target_title"`
	TargetURL   string                    `json:"target_url"`
	Author      *toolutil.UserBasicOutput `json:"author,omitempty"`
	Body        string                    `json:"body,omitempty"`
	State       string                    `json:"state"`
	CreatedAt   string                    `json:"created_at,omitempty"`
	UpdatedAt   string                    `json:"updated_at,omitempty"`
}

// CreateTodo creates a to-do item for the authenticated user on the specified
// issue.
//
// GitLab answers 304 Not Modified, with no body, when the caller already has a
// pending to-do on the issue. client-go does not treat that status as an error
// and then fails to decode the empty body, which used to reach the caller as a
// bare end-of-input error; it is reported as the pending to-do it is.
func CreateTodo(ctx context.Context, client *gitlabclient.Client, input CreateTodoInput) (TodoOutput, error) {
	if err := ctx.Err(); err != nil {
		return TodoOutput{}, err
	}
	if input.ProjectID == "" {
		return TodoOutput{}, errors.New("issueCreateTodo: project_id is required")
	}
	if input.IssueIID <= 0 {
		return TodoOutput{}, toolutil.ErrRequiredInt64("issueCreateTodo", "issue_iid")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	todo, resp, err := client.GL().Issues.CreateTodo(string(input.ProjectID), input.IssueIID, gl.WithContext(ctx))
	if err != nil {
		if resp != nil && resp.Response != nil && resp.StatusCode == http.StatusNotModified {
			err = &gl.ErrorResponse{Response: resp.Response, Message: "a pending todo for this issue already exists"}
			return TodoOutput{}, toolutil.WrapErrWithHint("issueCreateTodo", err,
				"a pending todo for this issue already exists for the authenticated user. Use user.todo_list to inspect it")
		}
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return TodoOutput{}, toolutil.WrapErrWithHint("issueCreateTodo", err,
				hintConfirmIssueExists)
		}
		return TodoOutput{}, toolutil.WrapErrWithMessage("issueCreateTodo", err)
	}
	extra, err := toolutil.CapturedTodo(captured)
	if err != nil {
		return TodoOutput{}, toolutil.WrapErr("issueCreateTodo", err)
	}
	out := TodoOutput{
		ID:         todo.ID,
		ActionName: string(todo.ActionName),
		TargetType: string(todo.TargetType),
		TargetURL:  todo.TargetURL,
		Author:     toolutil.UserBasicFrom(todo.Author, extra.Author),
		Body:       todo.Body,
		State:      todo.State,
		CreatedAt:  toolutil.RFC3339Ptr(todo.CreatedAt),
		UpdatedAt:  toolutil.RFC3339Ptr(todo.UpdatedAt),
	}
	if todo.Target != nil {
		out.TargetTitle = todo.Target.Title
	}
	return out, nil
}

// Time tracking & related types.

// TimeStatsOutput represents time tracking statistics for an issue.
type TimeStatsOutput struct {
	toolutil.HintableOutput
	HumanTimeEstimate   string `json:"human_time_estimate"`
	HumanTotalTimeSpent string `json:"human_total_time_spent"`
	TimeEstimate        int64  `json:"time_estimate"`
	TotalTimeSpent      int64  `json:"total_time_spent"`
}

// timeStatsToOutput converts the GitLab API response to the tool output format.
func timeStatsToOutput(ts *gl.TimeStats) TimeStatsOutput {
	if ts == nil {
		return TimeStatsOutput{}
	}
	return TimeStatsOutput{
		HumanTimeEstimate:   ts.HumanTimeEstimate,
		HumanTotalTimeSpent: ts.HumanTotalTimeSpent,
		TimeEstimate:        ts.TimeEstimate,
		TotalTimeSpent:      ts.TotalTimeSpent,
	}
}

// SetTimeEstimateInput defines parameters for setting a time estimate on an issue.
type SetTimeEstimateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Issue internal ID,required"`
	Duration  string               `json:"duration"   jsonschema:"Human-readable duration (e.g. 3h30m, 1w2d),required"`
}

// SetTimeEstimate sets the time estimate for an issue.
func SetTimeEstimate(ctx context.Context, client *gitlabclient.Client, input SetTimeEstimateInput) (TimeStatsOutput, error) {
	if err := ctx.Err(); err != nil {
		return TimeStatsOutput{}, err
	}
	if input.ProjectID == "" {
		return TimeStatsOutput{}, errors.New("issueSetTimeEstimate: project_id is required")
	}
	if input.IssueIID <= 0 {
		return TimeStatsOutput{}, toolutil.ErrRequiredInt64("issueSetTimeEstimate", "issue_iid")
	}
	if input.Duration == "" {
		return TimeStatsOutput{}, errors.New("issueSetTimeEstimate: duration is required")
	}
	ts, _, err := client.GL().Issues.SetTimeEstimate(string(input.ProjectID), input.IssueIID,
		&gl.SetTimeEstimateOptions{Duration: new(input.Duration)}, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return TimeStatsOutput{}, toolutil.WrapErrWithHint("issueSetTimeEstimate", err,
				"duration must be in human-readable format like '3h30m', '1w2d', or '45m'; bare numbers are rejected")
		}
		return TimeStatsOutput{}, toolutil.WrapErrWithMessage("issueSetTimeEstimate", err)
	}
	return timeStatsToOutput(ts), nil
}

// ResetTimeEstimate resets the time estimate for an issue back to zero.
func ResetTimeEstimate(ctx context.Context, client *gitlabclient.Client, input GetInput) (TimeStatsOutput, error) {
	if err := ctx.Err(); err != nil {
		return TimeStatsOutput{}, err
	}
	if input.ProjectID == "" {
		return TimeStatsOutput{}, errors.New("issueResetTimeEstimate: project_id is required")
	}
	if input.IssueIID <= 0 {
		return TimeStatsOutput{}, toolutil.ErrRequiredInt64("issueResetTimeEstimate", "issue_iid")
	}
	ts, _, err := client.GL().Issues.ResetTimeEstimate(string(input.ProjectID), input.IssueIID, gl.WithContext(ctx))
	if err != nil {
		return TimeStatsOutput{}, toolutil.WrapErrWithStatusHint("issueResetTimeEstimate", err, http.StatusNotFound,
			hintVerifyIssue)
	}
	return timeStatsToOutput(ts), nil
}

// AddSpentTimeInput defines parameters for adding spent time to an issue.
type AddSpentTimeInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Issue internal ID,required"`
	Duration  string               `json:"duration"   jsonschema:"Human-readable duration (e.g. 1h, 30m, 1w2d),required"`
	Summary   string               `json:"summary,omitempty" jsonschema:"Optional summary of work done"`
}

// AddSpentTime adds spent time for an issue.
func AddSpentTime(ctx context.Context, client *gitlabclient.Client, input AddSpentTimeInput) (TimeStatsOutput, error) {
	if err := ctx.Err(); err != nil {
		return TimeStatsOutput{}, err
	}
	if input.ProjectID == "" {
		return TimeStatsOutput{}, errors.New("issueAddSpentTime: project_id is required")
	}
	if input.IssueIID <= 0 {
		return TimeStatsOutput{}, toolutil.ErrRequiredInt64("issueAddSpentTime", "issue_iid")
	}
	if input.Duration == "" {
		return TimeStatsOutput{}, errors.New("issueAddSpentTime: duration is required")
	}
	opts := &gl.AddSpentTimeOptions{Duration: new(input.Duration)}
	if input.Summary != "" {
		opts.Summary = new(input.Summary)
	}
	ts, _, err := client.GL().Issues.AddSpentTime(string(input.ProjectID), input.IssueIID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return TimeStatsOutput{}, toolutil.WrapErrWithHint("issueAddSpentTime", err,
				"duration must be in human-readable format like '1h', '30m', or '1w2d'; bare numbers are rejected")
		}
		return TimeStatsOutput{}, toolutil.WrapErrWithMessage("issueAddSpentTime", err)
	}
	return timeStatsToOutput(ts), nil
}

// ResetSpentTime resets the total spent time for an issue.
func ResetSpentTime(ctx context.Context, client *gitlabclient.Client, input GetInput) (TimeStatsOutput, error) {
	if err := ctx.Err(); err != nil {
		return TimeStatsOutput{}, err
	}
	if input.ProjectID == "" {
		return TimeStatsOutput{}, errors.New("issueResetSpentTime: project_id is required")
	}
	if input.IssueIID <= 0 {
		return TimeStatsOutput{}, toolutil.ErrRequiredInt64("issueResetSpentTime", "issue_iid")
	}
	ts, _, err := client.GL().Issues.ResetSpentTime(string(input.ProjectID), input.IssueIID, gl.WithContext(ctx))
	if err != nil {
		return TimeStatsOutput{}, toolutil.WrapErrWithStatusHint("issueResetSpentTime", err, http.StatusNotFound,
			hintVerifyIssue)
	}
	return timeStatsToOutput(ts), nil
}

// GetTimeStats retrieves total time tracking statistics for an issue.
func GetTimeStats(ctx context.Context, client *gitlabclient.Client, input GetInput) (TimeStatsOutput, error) {
	if err := ctx.Err(); err != nil {
		return TimeStatsOutput{}, err
	}
	if input.ProjectID == "" {
		return TimeStatsOutput{}, errors.New("issueGetTimeStats: project_id is required")
	}
	if input.IssueIID <= 0 {
		return TimeStatsOutput{}, toolutil.ErrRequiredInt64("issueGetTimeStats", "issue_iid")
	}
	ts, _, err := client.GL().Issues.GetTimeSpent(string(input.ProjectID), input.IssueIID, gl.WithContext(ctx))
	if err != nil {
		return TimeStatsOutput{}, toolutil.WrapErrWithStatusHint("issueGetTimeStats", err, http.StatusNotFound,
			hintVerifyIssue)
	}
	return timeStatsToOutput(ts), nil
}

// ParticipantOutput represents a participant in an issue: the whole of
// lib/api/entities/user_basic.rb, which GET
// /projects/:id/issues/:issue_iid/participants presents. locked and
// public_email are read from the captured response, since client-go decodes
// the participants into BasicUser, which models neither.
type ParticipantOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Name        string `json:"name"`
	State       string `json:"state,omitempty"`
	Locked      bool   `json:"locked"`
	PublicEmail string `json:"public_email,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	WebURL      string `json:"web_url"`
}

// ParticipantsInput defines parameters for listing an issue's participants,
// and the page of them to list.
//
// GitLab pages the list: the route presents paginate(participants), which
// reads page and per_page from the request whether or not the route declares
// them, and it declares neither. client-go's GetParticipants takes no options
// struct either, so the page travels as a request option.
type ParticipantsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Issue IID (project-scoped internal ID, not 'issue_id'),required"`
	toolutil.PaginationInput
}

// ParticipantsOutput holds one page of an issue's participants.
type ParticipantsOutput struct {
	toolutil.HintableOutput
	Participants []ParticipantOutput       `json:"participants"`
	Pagination   toolutil.PaginationOutput `json:"pagination"`
}

// GetParticipants retrieves one page of the participants in an issue.
func GetParticipants(ctx context.Context, client *gitlabclient.Client, input ParticipantsInput) (ParticipantsOutput, error) {
	if err := ctx.Err(); err != nil {
		return ParticipantsOutput{}, err
	}
	if input.ProjectID == "" {
		return ParticipantsOutput{}, errors.New("issueGetParticipants: project_id is required")
	}
	if input.IssueIID <= 0 {
		return ParticipantsOutput{}, toolutil.ErrRequiredInt64("issueGetParticipants", "issue_iid")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	users, resp, err := client.GL().Issues.GetParticipants(string(input.ProjectID), input.IssueIID, gl.WithContext(ctx), toolutil.PaginationRequestOption(input.PaginationInput))
	if err != nil {
		return ParticipantsOutput{}, toolutil.WrapErrWithStatusHint("issueGetParticipants", err, http.StatusNotFound,
			hintVerifyIssue)
	}
	extras, err := toolutil.CapturedUserBasics(captured, len(users))
	if err != nil {
		return ParticipantsOutput{}, toolutil.WrapErr("issueGetParticipants", err)
	}
	out := make([]ParticipantOutput, len(users))
	for i, u := range users {
		out[i] = ParticipantOutput{
			ID:          u.ID,
			Username:    u.Username,
			Name:        u.Name,
			State:       u.State,
			Locked:      extras[i].Locked,
			PublicEmail: extras[i].PublicEmail,
			AvatarURL:   u.AvatarURL,
			WebURL:      u.WebURL,
		}
	}
	return ParticipantsOutput{Participants: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// RelatedMROutput mirrors gl.BasicMergeRequest, the merge-request object the
// closing-MR issue endpoint returns, and what [RelatedMRDetailOutput], the
// row of the related-MR one, shares with it. Per the 1:1 audit
// policy it surfaces every SDK field with the correct type: user objects
// (author, assignee, assignees, reviewers, merge_user, merged_by, closed_by)
// are full *toolutil.BasicUserOutput/[]*toolutil.BasicUserOutput rather than flattened
// usernames, and milestone/references/time_stats/task_completion_status/
// label_details are full nested objects reusing the issue sub-object shapes.
//
// The canonical author key carries the full user object. The MR's own internal
// id is surfaced on iid (the BasicMergeRequest.iid field).
type RelatedMROutput struct {
	ID                          int64                                `json:"id"`
	IID                         int64                                `json:"iid"`
	ProjectID                   int64                                `json:"project_id"`
	Title                       string                               `json:"title"`
	State                       string                               `json:"state"`
	Description                 string                               `json:"description"`
	SourceBranch                string                               `json:"source_branch"`
	TargetBranch                string                               `json:"target_branch"`
	SourceProjectID             int64                                `json:"source_project_id"`
	TargetProjectID             int64                                `json:"target_project_id"`
	Author                      *toolutil.MergeRequestAuthorOutput   `json:"author"`
	Assignee                    *toolutil.BasicUserOutput            `json:"assignee"`
	Assignees                   []*toolutil.BasicUserOutput          `json:"assignees"`
	Reviewers                   []*toolutil.BasicUserOutput          `json:"reviewers"`
	MergeUser                   *toolutil.BasicUserOutput            `json:"merge_user"`
	MergedBy                    *toolutil.BasicUserOutput            `json:"merged_by"`
	ClosedBy                    *toolutil.BasicUserOutput            `json:"closed_by"`
	Milestone                   *toolutil.MRMilestoneOutput          `json:"milestone"`
	Labels                      []string                             `json:"labels"`
	References                  *toolutil.ReferencesOutput           `json:"references"`
	TimeStats                   *TimeStatsOutput                     `json:"time_stats"`
	TaskCompletionStatus        *toolutil.TaskCompletionStatusOutput `json:"task_completion_status"`
	Draft                       bool                                 `json:"draft"`
	Imported                    bool                                 `json:"imported"`
	ImportedFrom                string                               `json:"imported_from"`
	DetailedMergeStatus         string                               `json:"detailed_merge_status"`
	MergeWhenPipelineSucceeds   bool                                 `json:"merge_when_pipeline_succeeds"`
	SHA                         string                               `json:"sha"`
	MergeCommitSHA              string                               `json:"merge_commit_sha"`
	SquashCommitSHA             string                               `json:"squash_commit_sha"`
	Squash                      bool                                 `json:"squash"`
	SquashOnMerge               bool                                 `json:"squash_on_merge"`
	ShouldRemoveSourceBranch    bool                                 `json:"should_remove_source_branch"`
	ForceRemoveSourceBranch     bool                                 `json:"force_remove_source_branch"`
	AllowCollaboration          bool                                 `json:"allow_collaboration"`
	AllowMaintainerToPush       bool                                 `json:"allow_maintainer_to_push"`
	DiscussionLocked            bool                                 `json:"discussion_locked"`
	HasConflicts                bool                                 `json:"has_conflicts"`
	BlockingDiscussionsResolved bool                                 `json:"blocking_discussions_resolved"`
	Upvotes                     int64                                `json:"upvotes"`
	Downvotes                   int64                                `json:"downvotes"`
	UserNotesCount              int64                                `json:"user_notes_count"`
	CreatedAt                   string                               `json:"created_at,omitempty"`
	UpdatedAt                   string                               `json:"updated_at,omitempty"`
	MergedAt                    string                               `json:"merged_at,omitempty"`
	MergeAfter                  string                               `json:"merge_after,omitempty"`
	PreparedAt                  string                               `json:"prepared_at,omitempty"`
	ClosedAt                    string                               `json:"closed_at,omitempty"`
	WebURL                      string                               `json:"web_url"`
	// The keys lib/api/entities/merge_request_basic.rb sends on every merge
	// request that client-go's BasicMergeRequest does not model, read from the
	// captured response (ADR-0021) and described on
	// [toolutil.MergeRequestExtra]. Its title_html and description_html are not
	// here: they wait on the render_html option, which neither the closed-by nor
	// the related-merge-requests route declares, so this response has never
	// carried them.
	ApprovalsBeforeMerge *int64 `json:"approvals_before_merge,omitempty" tier:"premium"`
	MergeStatus          string `json:"merge_status,omitempty"`
	Reference            string `json:"reference,omitempty"`
	WorkInProgress       bool   `json:"work_in_progress"`
}

// RelatedMRsOutput holds a paginated list of the merge requests that close an
// issue on merge.
type RelatedMRsOutput struct {
	toolutil.HintableOutput
	MergeRequests []RelatedMROutput         `json:"merge_requests"`
	Pagination    toolutil.PaginationOutput `json:"pagination"`
}

// RelatedMRDetailOutput is one merge request the related-MR endpoint returns.
// That route presents API::Entities::MergeRequest, the entity of a single
// merge request, where the closing-MR one presents MergeRequestBasic, so its
// rows carry what only the former sends. client-go decodes both routes into
// BasicMergeRequest, so the keys here are read from the captured response
// (ADR-0021).
type RelatedMRDetailOutput struct {
	RelatedMROutput
	ChangesCount                string                           `json:"changes_count,omitempty"`
	MergeError                  string                           `json:"merge_error,omitempty"`
	DiffRefs                    *toolutil.DiffRefsOutput         `json:"diff_refs,omitempty"`
	User                        *toolutil.MergeRequestUserOutput `json:"user,omitempty"`
	Pipeline                    *toolutil.PipelineInfoOutput     `json:"pipeline,omitempty"`
	HeadPipeline                *toolutil.PipelineOutput         `json:"head_pipeline,omitempty"`
	LatestBuildStartedAt        string                           `json:"latest_build_started_at,omitempty"`
	LatestBuildFinishedAt       string                           `json:"latest_build_finished_at,omitempty"`
	FirstDeployedToProductionAt string                           `json:"first_deployed_to_production_at,omitempty"`
	// LockVersion is sent from GitLab 19.7 on.
	LockVersion *int64 `json:"lock_version,omitempty"`
}

// RelatedMRsDetailOutput holds a paginated list of the merge requests related
// to an issue.
type RelatedMRsDetailOutput struct {
	toolutil.HintableOutput
	MergeRequests []RelatedMRDetailOutput   `json:"merge_requests"`
	Pagination    toolutil.PaginationOutput `json:"pagination"`
}

// relatedMRDetail is what a related merge request carries beyond client-go's
// BasicMergeRequest, under the names and types client-go's MergeRequest gives
// the same keys.
type relatedMRDetail struct {
	ChangesCount                string               `json:"changes_count"`
	MergeError                  string               `json:"merge_error"`
	DiffRefs                    *relatedMRDiffRefs   `json:"diff_refs"`
	User                        *gl.MergeRequestUser `json:"user"`
	Pipeline                    *gl.PipelineInfo     `json:"pipeline"`
	HeadPipeline                *gl.Pipeline         `json:"head_pipeline"`
	LatestBuildStartedAt        *time.Time           `json:"latest_build_started_at"`
	LatestBuildFinishedAt       *time.Time           `json:"latest_build_finished_at"`
	FirstDeployedToProductionAt *time.Time           `json:"first_deployed_to_production_at"`
	LockVersion                 *int64               `json:"lock_version"`
}

// relatedMRDiffRefs is the diff_refs object of a merge request, null until
// GitLab has created its first diff.
type relatedMRDiffRefs struct {
	BaseSHA  string `json:"base_sha"`
	HeadSHA  string `json:"head_sha"`
	StartSHA string `json:"start_sha"`
}

// basicMRToOutput converts a gl.BasicMergeRequest into the full-fidelity
// RelatedMROutput, surfacing every SDK field with nested user/milestone/
// references/time-stats objects and the keys the SDK does not model from what
// the capture read beside it.
func basicMRToOutput(mr *gl.BasicMergeRequest, extra toolutil.MergeRequestExtra) RelatedMROutput {
	out := RelatedMROutput{
		ID:              mr.ID,
		IID:             mr.IID,
		ProjectID:       mr.ProjectID,
		Title:           mr.Title,
		State:           mr.State,
		Description:     mr.Description,
		SourceBranch:    mr.SourceBranch,
		TargetBranch:    mr.TargetBranch,
		SourceProjectID: mr.SourceProjectID,
		TargetProjectID: mr.TargetProjectID,
		Author:          toolutil.NewMergeRequestAuthorOutput(mr.Author),
		Assignee:        toolutil.NewBasicUserOutput(mr.Assignee),
		Assignees:       toolutil.NewBasicUserOutputs(mr.Assignees),
		Reviewers:       toolutil.NewBasicUserOutputs(mr.Reviewers),
		MergeUser:       toolutil.NewBasicUserOutput(mr.MergeUser),
		// MergedBy is deprecated in the SDK in favor of MergeUser, but the 1:1
		// audit requires surfacing every BasicMergeRequest field the API still
		// returns, so it is mirrored additively under merged_by.
		MergedBy:                    toolutil.NewBasicUserOutput(mr.MergedBy), //nolint:staticcheck // SA1019: intentional 1:1 fidelity for deprecated merged_by
		ClosedBy:                    toolutil.NewBasicUserOutput(mr.ClosedBy),
		Milestone:                   mrMilestoneOutputPtr(mr.Milestone),
		Labels:                      []string(mr.Labels),
		References:                  toolutil.NewReferencesOutput(mr.References),
		TimeStats:                   timeStatsPtr(mr.TimeStats),
		TaskCompletionStatus:        toolutil.NewTaskCompletionStatusOutput(mr.TaskCompletionStatus),
		Draft:                       mr.Draft,
		Imported:                    mr.Imported,
		ImportedFrom:                mr.ImportedFrom,
		DetailedMergeStatus:         mr.DetailedMergeStatus,
		MergeWhenPipelineSucceeds:   mr.MergeWhenPipelineSucceeds,
		SHA:                         mr.SHA,
		MergeCommitSHA:              mr.MergeCommitSHA,
		SquashCommitSHA:             mr.SquashCommitSHA,
		Squash:                      mr.Squash,
		SquashOnMerge:               mr.SquashOnMerge,
		ShouldRemoveSourceBranch:    mr.ShouldRemoveSourceBranch,
		ForceRemoveSourceBranch:     mr.ForceRemoveSourceBranch,
		AllowCollaboration:          mr.AllowCollaboration,
		AllowMaintainerToPush:       mr.AllowMaintainerToPush,
		DiscussionLocked:            mr.DiscussionLocked,
		HasConflicts:                mr.HasConflicts,
		BlockingDiscussionsResolved: mr.BlockingDiscussionsResolved,
		Upvotes:                     mr.Upvotes,
		Downvotes:                   mr.Downvotes,
		UserNotesCount:              mr.UserNotesCount,
		CreatedAt:                   toolutil.FormatTimePtr(mr.CreatedAt),
		UpdatedAt:                   toolutil.FormatTimePtr(mr.UpdatedAt),
		MergedAt:                    toolutil.FormatTimePtr(mr.MergedAt),
		MergeAfter:                  toolutil.FormatTimePtr(mr.MergeAfter),
		PreparedAt:                  toolutil.FormatTimePtr(mr.PreparedAt),
		ClosedAt:                    toolutil.FormatTimePtr(mr.ClosedAt),
		WebURL:                      mr.WebURL,
		ApprovalsBeforeMerge:        extra.ApprovalsBeforeMerge,
		MergeStatus:                 extra.MergeStatus,
		Reference:                   extra.Reference,
		WorkInProgress:              extra.WorkInProgress,
	}
	return out
}

// relatedMRsOutput converts a page of basic merge requests into a
// [RelatedMRsOutput] with pagination metadata derived from resp, one captured
// extra per merge request in order.
func relatedMRsOutput(op string, mrs []*gl.BasicMergeRequest, resp *gl.Response, capture *gitlabclient.ResponseCapture) (RelatedMRsOutput, error) {
	extras, err := toolutil.CapturedMergeRequests(capture, len(mrs))
	if err != nil {
		return RelatedMRsOutput{}, toolutil.WrapErr(op, err)
	}
	out := make([]RelatedMROutput, len(mrs))
	for i, mr := range mrs {
		out[i] = basicMRToOutput(mr, extras[i])
	}
	toolutil.FillEmbeddedUsers(capture, &out)
	return RelatedMRsOutput{MergeRequests: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// relatedMRsDetailOutput is [relatedMRsOutput] for the related-MR endpoint,
// whose rows also carry the keys only a single merge request's entity sends.
// The two decodes read the same bytes the SDK's did, so once the first one
// holds its count to the SDK's the second cannot differ from it.
func relatedMRsDetailOutput(op string, mrs []*gl.BasicMergeRequest, resp *gl.Response, capture *gitlabclient.ResponseCapture) (RelatedMRsDetailOutput, error) {
	extras, err := toolutil.CapturedMergeRequests(capture, len(mrs))
	if err != nil {
		return RelatedMRsDetailOutput{}, toolutil.WrapErr(op, err)
	}
	var details []relatedMRDetail
	if err = capture.Decode(&details); err != nil {
		return RelatedMRsDetailOutput{}, toolutil.WrapErr(op, err)
	}
	out := make([]RelatedMRDetailOutput, len(mrs))
	for i, mr := range mrs {
		out[i] = relatedMRDetailOutput(mr, extras[i], details[i])
	}
	toolutil.FillEmbeddedUsers(capture, &out)
	return RelatedMRsDetailOutput{MergeRequests: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// relatedMRDetailOutput converts one merge request of the related-MR endpoint.
func relatedMRDetailOutput(mr *gl.BasicMergeRequest, extra toolutil.MergeRequestExtra, detail relatedMRDetail) RelatedMRDetailOutput {
	out := RelatedMRDetailOutput{
		RelatedMROutput:             basicMRToOutput(mr, extra),
		ChangesCount:                detail.ChangesCount,
		MergeError:                  detail.MergeError,
		User:                        toolutil.NewMergeRequestUserOutput(detail.User),
		Pipeline:                    toolutil.NewPipelineInfoOutput(detail.Pipeline),
		HeadPipeline:                toolutil.NewPipelineOutput(detail.HeadPipeline, extra.HeadPipeline),
		LatestBuildStartedAt:        toolutil.FormatTimePtr(detail.LatestBuildStartedAt),
		LatestBuildFinishedAt:       toolutil.FormatTimePtr(detail.LatestBuildFinishedAt),
		FirstDeployedToProductionAt: toolutil.FormatTimePtr(detail.FirstDeployedToProductionAt),
		LockVersion:                 detail.LockVersion,
	}
	if detail.DiffRefs != nil {
		out.DiffRefs = &toolutil.DiffRefsOutput{
			BaseSHA:  detail.DiffRefs.BaseSHA,
			HeadSHA:  detail.DiffRefs.HeadSHA,
			StartSHA: detail.DiffRefs.StartSHA,
		}
	}
	return out
}

// mrListOptions captures the shared list-query parameters for the issue <->
// merge request link list helpers so the closing-MR and related-MR handlers
// can build the underlying gl.ListOptions once. GitLab pages both lists by
// offset alone, and neither route declares order_by or sort (issue 1670), so
// offset pagination is all it carries.
type mrListOptions struct {
	pagination toolutil.PaginationInput
}

// applyTo populates a [gl.ListOptions] from the captured input's offset
// pagination via ApplyListOptions.
func (o mrListOptions) applyTo(opts *gl.ListOptions) {
	toolutil.ApplyListOptions(opts, o.pagination, toolutil.KeysetPaginationInput{})
}

// issueMergeRequestsListArgs parameterises [listIssueMergeRequests] so the
// closing-MR and related-MR list handlers can share validation and the
// request shape while differing only in the GitLab API call and hint.
type issueMergeRequestsListArgs struct {
	projectID toolutil.StringOrInt
	issueIID  int64
	listOpts  mrListOptions
	operation string
	hint      string
	list      func(string, int64, mrListOptions, ...gl.RequestOptionFunc) ([]*gl.BasicMergeRequest, *gl.Response, error)
}

// issueMergeRequestsPage is what GitLab answered to one of the two lists, for
// the caller to convert by the entity its route presents.
type issueMergeRequestsPage struct {
	mrs      []*gl.BasicMergeRequest
	resp     *gl.Response
	captured *gitlabclient.ResponseCapture
}

// listIssueMergeRequests validates the inputs and invokes the supplied list
// function (closing or related MRs).
func listIssueMergeRequests(ctx context.Context, args issueMergeRequestsListArgs) (issueMergeRequestsPage, error) {
	if err := ctx.Err(); err != nil {
		return issueMergeRequestsPage{}, err
	}
	if args.projectID == "" {
		return issueMergeRequestsPage{}, fmt.Errorf("%s: project_id is required", args.operation)
	}
	if args.issueIID <= 0 {
		return issueMergeRequestsPage{}, toolutil.ErrRequiredInt64(args.operation, "issue_iid")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	mrs, resp, err := args.list(string(args.projectID), args.issueIID, args.listOpts, gl.WithContext(ctx))
	if err != nil {
		return issueMergeRequestsPage{}, toolutil.WrapErrWithStatusHint(args.operation, err, http.StatusNotFound, args.hint)
	}
	return issueMergeRequestsPage{mrs: mrs, resp: resp, captured: captured}, nil
}

// ListMRsClosingInput defines parameters for listing MRs that close an issue on merge.
type ListMRsClosingInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"         jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"          jsonschema:"Issue internal ID,required"`
	toolutil.PaginationInput
}

// ListMRsClosing retrieves merge requests that will close this issue on merge.
func ListMRsClosing(ctx context.Context, client *gitlabclient.Client, input ListMRsClosingInput) (RelatedMRsOutput, error) {
	page, err := listIssueMergeRequests(ctx, issueMergeRequestsListArgs{
		projectID: input.ProjectID, issueIID: input.IssueIID,
		listOpts:  mrListOptions{pagination: input.PaginationInput},
		operation: "issueListMRsClosing",
		hint:      "verify project_id and issue_iid with issue.get - only MRs that include 'Closes #N' are returned",
		list: func(projectID string, issueIID int64, lo mrListOptions, opts ...gl.RequestOptionFunc) ([]*gl.BasicMergeRequest, *gl.Response, error) {
			listOptions := &gl.ListMergeRequestsClosingIssueOptions{}
			lo.applyTo(&listOptions.ListOptions)
			return client.GL().Issues.ListMergeRequestsClosingIssue(projectID, issueIID, listOptions, opts...)
		},
	})
	if err != nil {
		return RelatedMRsOutput{}, err
	}
	return relatedMRsOutput("issueListMRsClosing", page.mrs, page.resp, page.captured)
}

// ListMRsRelatedInput defines parameters for listing MRs related to an issue.
type ListMRsRelatedInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"         jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"          jsonschema:"Issue internal ID,required"`
	toolutil.PaginationInput
}

// ListMRsRelated retrieves merge requests related to this issue.
func ListMRsRelated(ctx context.Context, client *gitlabclient.Client, input ListMRsRelatedInput) (RelatedMRsDetailOutput, error) {
	page, err := listIssueMergeRequests(ctx, issueMergeRequestsListArgs{
		projectID: input.ProjectID, issueIID: input.IssueIID,
		listOpts:  mrListOptions{pagination: input.PaginationInput},
		operation: "issueListMRsRelated",
		hint:      "verify project_id and issue_iid with issue.get - returns MRs mentioning the issue in description/notes (broader than 'closing')",
		list: func(projectID string, issueIID int64, lo mrListOptions, opts ...gl.RequestOptionFunc) ([]*gl.BasicMergeRequest, *gl.Response, error) {
			listOptions := &gl.ListMergeRequestsRelatedToIssueOptions{}
			lo.applyTo(&listOptions.ListOptions)
			return client.GL().Issues.ListMergeRequestsRelatedToIssue(projectID, issueIID, listOptions, opts...)
		},
	})
	if err != nil {
		return RelatedMRsDetailOutput{}, err
	}
	return relatedMRsDetailOutput("issueListMRsRelated", page.mrs, page.resp, page.captured)
}
