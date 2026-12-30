// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitems

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// LinkedItem represents a linked work item summary.
type LinkedItem struct {
	IID      int64  `json:"iid"`
	LinkType string `json:"link_type"`
	Path     string `json:"path,omitempty"`
}

// ChildItem is a summary reference to a child work item in the hierarchy.
type ChildItem struct {
	IID  int64  `json:"iid" jsonschema:"Internal ID (IID) of the child work item"`
	Path string `json:"path,omitempty" jsonschema:"Namespace full path of the child work item"`
}

// WorkItemItem is a summary of a work item.
//
// The widget-backed fields below (color, dates, health status, iteration,
// milestone, parent, status, weight) arrive on every get, create and update,
// because the static fragment client-go uses for those three selects them
// unconditionally. On the list path they arrive only when the query asked for
// them: see [listReturnedFields].
//
// Author, assignees and labels carry the whole object client-go carries rather
// than a name, because the fragment already pays for the whole object: the
// UserCoreBasic fragment fetches id, username, name, state, avatarUrl, webUrl
// and createdAt, and the labels fragment fetches id, title, color, description,
// descriptionHtml and textColor. Publishing the name alone threw away every
// other field the request had already spent. The Markdown formatter still
// prints names, which is what a reader of the rendered text wants.
//
// Status and color are tagged Premium for the reason the list path already
// gated them: client-go groups both with health status, iteration and weight as
// fields that exist only in the Enterprise schema, and GitLab documents work
// item status at "Tier: Premium, Ultimate"
// (https://docs.gitlab.com/user/work_items/status/) and the epic the color
// widget belongs to at the same pair
// (https://docs.gitlab.com/user/group/epics/manage_epics/), both read on
// 2026-09-07. Until now the two were advertised to every tier while being asked
// for only on Enterprise instances.
type WorkItemItem struct {
	ID           int64                          `json:"id"`
	IID          int64                          `json:"iid"`
	Type         string                         `json:"type"`
	State        string                         `json:"state"`
	Status       string                         `json:"status,omitempty" tier:"premium" jsonschema:"Name of the work item status in the namespace's lifecycle"`
	Title        string                         `json:"title"`
	Description  string                         `json:"description,omitempty"`
	WebURL       string                         `json:"web_url,omitempty"`
	Author       *toolutil.UserCoreOutput       `json:"author,omitempty" jsonschema:"User who created the work item"`
	Assignees    []*toolutil.UserCoreOutput     `json:"assignees,omitempty" jsonschema:"Users assigned to the work item"`
	Labels       []*toolutil.LabelDetailsOutput `json:"labels,omitempty" jsonschema:"Labels applied to the work item, each with its id, name, color, description and text color"`
	LinkedItems  []LinkedItem                   `json:"linked_items,omitempty"`
	Parent       *ChildItem                     `json:"parent,omitempty" jsonschema:"Parent work item in the hierarchy (namespace path and IID)"`
	Children     []ChildItem                    `json:"children,omitempty" jsonschema:"Child work items in the hierarchy (each with namespace path and IID)"`
	Color        string                         `json:"color,omitempty" tier:"premium" jsonschema:"Color of the work item as a hex code (e.g. #fefefe)"`
	MilestoneID  int64                          `json:"milestone_id,omitempty" jsonschema:"Numeric ID of the milestone the work item belongs to"`
	IterationID  int64                          `json:"iteration_id,omitempty" tier:"premium" jsonschema:"Numeric ID of the iteration the work item belongs to"`
	Weight       *int64                         `json:"weight,omitempty" tier:"premium" jsonschema:"Weight of the work item"`
	HealthStatus string                         `json:"health_status,omitempty" tier:"ultimate" jsonschema:"Health status (onTrack/needsAttention/atRisk)"`
	StartDate    string                         `json:"start_date,omitempty" jsonschema:"Start date (YYYY-MM-DD)"`
	DueDate      string                         `json:"due_date,omitempty" jsonschema:"Due date (YYYY-MM-DD)"`
	Confidential bool                           `json:"confidential,omitempty"`
	LockVersion  *int64                         `json:"lock_version,omitempty" jsonschema:"Version GitLab raises each time the work item is updated, 0 included as a valid version"`
	CreatedAt    string                         `json:"created_at,omitempty"`
	UpdatedAt    string                         `json:"updated_at,omitempty"`
	ClosedAt     string                         `json:"closed_at,omitempty"`
}

// workItemToItem maps work item to item between API and evaluator models.
func workItemToItem(wi *gl.WorkItem) WorkItemItem {
	item := WorkItemItem{
		ID:           wi.ID,
		IID:          wi.IID,
		Type:         wi.Type,
		State:        wi.State,
		Title:        wi.Title,
		Description:  wi.Description,
		WebURL:       wi.WebURL,
		Confidential: wi.Confidential,
		LockVersion:  wi.LockVersion,
	}
	if wi.Status != nil {
		item.Status = *wi.Status
	}
	item.Author = toolutil.NewUserCoreOutput(wi.Author)
	item.Assignees = toolutil.NewUserCoreOutputs(wi.Assignees)
	item.Labels = labelOutputs(wi.Labels)
	for _, li := range wi.LinkedItems {
		item.LinkedItems = append(item.LinkedItems, LinkedItem{
			IID:      li.IID,
			LinkType: li.LinkType,
			Path:     li.NamespacePath,
		})
	}
	for _, c := range wi.Children {
		item.Children = append(item.Children, ChildItem{
			IID:  c.IID,
			Path: c.NamespacePath,
		})
	}
	applyWidgetFields(&item, wi)
	// RFC 3339 rather than time.Time's own String(), which is what every other
	// timestamp in this server emits (toolutil.FormatTimePtr) and what the raw
	// GraphQL list handler passed through verbatim before it moved onto the SDK.
	item.CreatedAt = toolutil.FormatTimePtr(wi.CreatedAt)
	item.UpdatedAt = toolutil.FormatTimePtr(wi.UpdatedAt)
	item.ClosedAt = toolutil.FormatTimePtr(wi.ClosedAt)
	return item
}

// labelOutputs converts the labels widget into the shared label object.
//
// toolutil.NewLabelDetailsOutputs cannot be used: client-go returns a value
// slice here and a pointer slice on every REST domain, so the shared converter
// takes the shape this one does not have.
func labelOutputs(labels []gl.LabelDetails) []*toolutil.LabelDetailsOutput {
	if len(labels) == 0 {
		return nil
	}
	out := make([]*toolutil.LabelDetailsOutput, 0, len(labels))
	for _, l := range labels {
		out = append(out, &toolutil.LabelDetailsOutput{
			ID:              l.ID,
			Name:            l.Name,
			Color:           l.Color,
			Description:     l.Description,
			DescriptionHTML: l.DescriptionHTML,
			TextColor:       l.TextColor,
		})
	}
	return out
}

// applyWidgetFields copies the widget-backed values of wi onto item.
//
// Each is a pointer on the SDK type because the widget it comes from may be
// absent from the answer: a work item type that carries no weight widget, or a
// list query that did not ask for it, is not a work item of weight zero.
func applyWidgetFields(item *WorkItemItem, wi *gl.WorkItem) {
	if wi.Parent != nil {
		item.Parent = &ChildItem{IID: wi.Parent.IID, Path: wi.Parent.NamespacePath}
	}
	if wi.Color != nil {
		item.Color = *wi.Color
	}
	if wi.MilestoneID != nil {
		item.MilestoneID = *wi.MilestoneID
	}
	if wi.IterationID != nil {
		item.IterationID = *wi.IterationID
	}
	if wi.HealthStatus != nil {
		item.HealthStatus = *wi.HealthStatus
	}
	item.Weight = wi.Weight
	item.StartDate = toolutil.FormatISOTimePtr(wi.StartDate)
	item.DueDate = toolutil.FormatISOTimePtr(wi.DueDate)
}

// Get.

// GetInput is the input for getting a single work item.
type GetInput struct {
	FullPath string `json:"full_path" jsonschema:"Full path of the project or group (e.g. my-group/my-project),required"`
	IID      int64  `json:"work_item_iid" jsonschema:"Work item IID,required"`

	Include []string `json:"include,omitempty" jsonschema:"Widgets to read beside the fields always returned, each under its name in features. A collection comes back as its first entries and says whether there are more. agent_plan, ai_session, custom_fields, decision_log and escalation_policy need Premium, and progress, requirement_legacy, test_reports, verification_status and vulnerabilities need Ultimate. A widget the item does not have is left out. An older GitLab refuses the whole read over one that needs a later release: development needs 19.4, escalation_policy, escalation_status and severity 19.5, decision_log and requester 19.6, agent_plan and ai_session 19.7"`
}

// GetOutput is a single work item, as a creation and an update answer it.
type GetOutput struct {
	toolutil.HintableOutput
	WorkItem WorkItemItem `json:"work_item"`
}

// ReadOutput is a single work item with the widgets the read named.
type ReadOutput struct {
	GetOutput
	Features *toolutil.WorkItemFeatures `json:"features,omitempty" jsonschema:"The widgets include named, without the ones the item does not have"`
}

// Get retrieves a single work item by IID.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (ReadOutput, error) {
	if input.IID <= 0 {
		return ReadOutput{}, toolutil.ErrRequiredInt64("get_work_item", "work_item_iid")
	}
	ctx, included, err := toolutil.IncludeWorkItemFeatures(ctx, input.Include, toolutil.WorkItemFeatureNames())
	if err != nil {
		return ReadOutput{}, fmt.Errorf("get_work_item: %w", err)
	}
	wi, _, err := client.GL().WorkItems.GetWorkItem(input.FullPath, input.IID, gl.WithContext(ctx),
		toolutil.WorkItemDocumentForBuild(client), toolutil.SendWorkItemInclude(client, included))
	if err != nil {
		if hint := included.Hint(err); hint != "" {
			return ReadOutput{}, toolutil.WrapErrWithHint("get_work_item", err, hint)
		}
		return ReadOutput{}, toolutil.WrapErrWithStatusHint("get_work_item", err, http.StatusNotFound,
			"verify full_path (group or project path) and iid (work item IID) with issue.work_item_list; Work Items API is experimental. Verify GitLab version supports the work item type")
	}
	features, err := included.Features()
	if err != nil {
		return ReadOutput{}, toolutil.WrapErr("get_work_item", err)
	}
	return ReadOutput{WorkItem: workItemToItem(wi), Features: features}, nil
}

// List.

// ListInput is the input for listing work items.
//
// The cursor parameters come from the shared type because this connection is
// one GitLab really does page in both directions: the SDK's own document
// declares first, after, last and before, and the output reports a previous
// page and a start cursor. Publishing only the forward half named a cursor no
// parameter here could spend.
type ListInput struct {
	FullPath       string   `json:"full_path" jsonschema:"Full path of the project or group,required"`
	State          string   `json:"state,omitempty" jsonschema:"Filter by state (opened/closed/all)"`
	Search         string   `json:"search,omitempty" jsonschema:"Search in title and description"`
	In             []string `json:"in,omitempty" jsonschema:"Fields the search term is matched against: TITLE or DESCRIPTION. Only meaningful together with search"`
	Types          []string `json:"types,omitempty" jsonschema:"Filter by work item types, IssueType enum values such as ISSUE or TASK"`
	AuthorUsername string   `json:"author_username,omitempty" jsonschema:"Filter by author username"`

	AssigneeUsernames  []string `json:"assignee_usernames,omitempty" jsonschema:"Filter by assignee usernames"`
	AssigneeWildcardID string   `json:"assignee_wildcard_id,omitempty" jsonschema:"Assignee wildcard filter: ANY, ME or NONE"`
	MyReactionEmoji    string   `json:"my_reaction_emoji,omitempty" jsonschema:"Filter by the emoji the authenticated user reacted with"`
	Subscribed         string   `json:"subscribed,omitempty" jsonschema:"Filter by the authenticated user's subscription: EXPLICITLY_SUBSCRIBED or EXPLICITLY_UNSUBSCRIBED"`
	// GitLab types both arguments String and compares the value against a
	// numeric column without parsing it, so a gid:// form casts to 0 and
	// silently matches nothing.
	CRMContactID      string `json:"crm_contact_id,omitempty" jsonschema:"Filter by CRM contact numeric ID as a string, e.g. 1. Not a global ID"`
	CRMOrganizationID string `json:"crm_organization_id,omitempty" jsonschema:"Filter by CRM organization numeric ID as a string, e.g. 1. Not a global ID"`

	// The two identifier filters are deliberately different shapes because
	// GitLab types them differently: ids takes full global IDs and iids takes
	// the numbers shown in the UI, as strings.
	IDs       []string `json:"ids,omitempty" jsonschema:"Filter by work item global IDs, each the full gid://gitlab/WorkItem/<id> form"`
	IIDs      []string `json:"iids,omitempty" jsonschema:"Filter by work item internal IDs (IIDs) as strings, e.g. 12"`
	ParentIDs []string `json:"parent_ids,omitempty" jsonschema:"Filter by parent work item global IDs, each the full gid://gitlab/WorkItem/<id> form. Pairs with include_descendants"`

	LabelName            []string `json:"label_name,omitempty" jsonschema:"Filter by label names"`
	MilestoneTitle       []string `json:"milestone_title,omitempty" jsonschema:"Filter by milestone titles. Titles, not the milestone_id that create and update take"`
	MilestoneWildcardID  string   `json:"milestone_wildcard_id,omitempty" jsonschema:"Milestone wildcard filter: ANY, NONE, STARTED or UPCOMING"`
	ReleaseTag           []string `json:"release_tag,omitempty" jsonschema:"Filter by release tags"`
	ReleaseTagWildcardID string   `json:"release_tag_wildcard_id,omitempty" jsonschema:"Release tag wildcard filter: ANY or NONE"`

	IterationID         []string `json:"iteration_id,omitempty" tier:"premium" jsonschema:"Filter by iteration global IDs, each the full gid://gitlab/Iteration/<id> form. Unlike the iteration_id create and update take, this one is a list of global IDs rather than a single numeric ID"`
	IterationCadenceID  []string `json:"iteration_cadence_id,omitempty" tier:"premium" jsonschema:"Filter by iteration cadence global IDs, each the full gid://gitlab/Iterations::Cadence/<id> form"`
	IterationWildcardID string   `json:"iteration_wildcard_id,omitempty" tier:"premium" jsonschema:"Iteration wildcard filter: ANY, CURRENT or NONE"`
	Weight              string   `json:"weight,omitempty" tier:"premium" jsonschema:"Filter by weight. GitLab types this filter as a string, so send 3 quoted rather than as a number"`
	WeightWildcardID    string   `json:"weight_wildcard_id,omitempty" tier:"premium" jsonschema:"Weight wildcard filter: ANY or NONE"`
	HealthStatusFilter  string   `json:"health_status_filter,omitempty" tier:"ultimate" jsonschema:"Filter by health status: onTrack, needsAttention, atRisk, ANY or NONE. Case sensitive"`

	ClosedAfter   string `json:"closed_after,omitempty" jsonschema:"Match work items closed after this timestamp. ISO 8601 date-time such as 2025-01-01T00:00:00Z. A bare date is read as midnight UTC"`
	ClosedBefore  string `json:"closed_before,omitempty" jsonschema:"Match work items closed before this timestamp. ISO 8601 date-time such as 2025-01-01T00:00:00Z. A bare date is read as midnight UTC"`
	CreatedAfter  string `json:"created_after,omitempty" jsonschema:"Match work items created after this timestamp. ISO 8601 date-time such as 2025-01-01T00:00:00Z. A bare date is read as midnight UTC"`
	CreatedBefore string `json:"created_before,omitempty" jsonschema:"Match work items created before this timestamp. ISO 8601 date-time such as 2025-01-01T00:00:00Z. A bare date is read as midnight UTC"`
	DueAfter      string `json:"due_after,omitempty" jsonschema:"Match work items due after this timestamp. ISO 8601 date-time such as 2025-01-01T00:00:00Z. A bare date is read as midnight UTC"`
	DueBefore     string `json:"due_before,omitempty" jsonschema:"Match work items due before this timestamp. ISO 8601 date-time such as 2025-01-01T00:00:00Z. A bare date is read as midnight UTC"`
	UpdatedAfter  string `json:"updated_after,omitempty" jsonschema:"Match work items updated after this timestamp. ISO 8601 date-time such as 2025-01-01T00:00:00Z. A bare date is read as midnight UTC"`
	UpdatedBefore string `json:"updated_before,omitempty" jsonschema:"Match work items updated before this timestamp. ISO 8601 date-time such as 2025-01-01T00:00:00Z. A bare date is read as midnight UTC"`

	Confidential       *bool  `json:"confidential,omitempty" jsonschema:"Filter by confidentiality"`
	Sort               string `json:"sort,omitempty" jsonschema:"Sort order, a WorkItemSort enum value such as CREATED_DESC or TITLE_ASC"`
	IncludeAncestors   *bool  `json:"include_ancestors,omitempty" jsonschema:"Include ancestor work items"`
	IncludeDescendants *bool  `json:"include_descendants,omitempty" jsonschema:"Include descendant work items"`

	// ReturnedFields selects the GraphQL fragment, not the result set: it
	// decides which fields of each matching work item come back, and no work
	// item is included or excluded by it. Naming a subset makes a listing
	// smaller and cheaper; naming none asks for the per-tier default set.
	ReturnedFields []string `json:"returned_fields,omitempty" jsonschema:"Fields of each work item the query asks for. Selects what comes back, not which work items match: an unselected field is absent from every item, except id, iid, type, state and title, which every item carries and which read 0 or an empty string when unselected. Omit for the default set, which is every Community Edition field plus the five paid ones on a Premium or Ultimate instance: color, iteration, status and weight need Premium and healthStatus needs Ultimate. A GitLab older than 18.9 refuses the default set and any list that names assignees, hierarchy, labels, linkedItems, milestone, startAndDueDate or one of those five, so name the others alone there"`
	FilterInputs
	toolutil.GraphQLCursorPaginationInput
}

// ListOutput is the output for listing work items.
type ListOutput struct {
	toolutil.HintableOutput
	WorkItems  []WorkItemItem                   `json:"work_items"`
	Pagination toolutil.GraphQLPaginationOutput `json:"pagination"`
}

const errHintWorkItemsFullPath = "verify full_path with project.list or group.list; Work Items API requires Premium/Ultimate for some types (Epic, Objective, Key Result)"

// buildListOptions translates the tool input into SDK list options.
//
// Every filter [gl.ListWorkItemsOptions] accepts is exposed, and client-go
// declares a GraphQL variable and passes an argument for each one it finds
// set, so nothing here needs a document of its own. The filters it has no
// field for are added to that document by [filterOption].
//
// The cursor arrives already resolved, so exactly one of first and last
// reaches GitLab: the cursor picks the direction and the count only sizes the
// page.
func buildListOptions(input ListInput, cursor toolutil.GraphQLCursor) (*gl.ListWorkItemsOptions, error) {
	opts := &gl.ListWorkItemsOptions{}
	applyCursorOptions(opts, cursor)
	applyScopeFilters(opts, input)
	applyPeopleFilters(opts, input)
	applyIdentifierFilters(opts, input)
	applyPlanningFilters(opts, input)
	if err := applyTimeFilters(opts, input); err != nil {
		return nil, err
	}
	return opts, nil
}

func applyCursorOptions(opts *gl.ListWorkItemsOptions, cursor toolutil.GraphQLCursor) {
	if cursor.First != nil {
		opts.First = new(int64(*cursor.First))
	}
	if cursor.Last != nil {
		opts.Last = new(int64(*cursor.Last))
	}
	if cursor.After != "" {
		opts.After = new(cursor.After)
	}
	if cursor.Before != "" {
		opts.Before = new(cursor.Before)
	}
}

// applyScopeFilters sets the filters that decide which work items of the
// namespace are in scope at all: state, text search, type and hierarchy.
//
// A list filter is handed over as the caller gave it, and only the scalar ones
// are guarded. buildListWorkItemsQuery declares a GraphQL variable for a list
// filter only when its own len is above zero, so a nil slice and an empty one
// build byte-identical requests and a guard here would be a copy of that
// decision rather than a decision of its own. The scalars are the other shape:
// a pointer to "" is a variable GitLab receives and, for the enum-valued ones,
// refuses.
func applyScopeFilters(opts *gl.ListWorkItemsOptions, input ListInput) {
	if input.State != "" {
		opts.State = &input.State
	}
	if input.Search != "" {
		opts.Search = &input.Search
	}
	opts.In = input.In
	opts.Types = upperEach(input.Types)
	if input.Confidential != nil {
		opts.Confidential = input.Confidential
	}
	if input.Sort != "" {
		opts.Sort = &input.Sort
	}
	if input.IncludeAncestors != nil {
		opts.IncludeAncestors = input.IncludeAncestors
	}
	if input.IncludeDescendants != nil {
		opts.IncludeDescendants = input.IncludeDescendants
	}
}

// applyPeopleFilters sets the filters keyed on a person: the author, the
// assignees, the caller's own reaction and subscription, and the CRM records a
// work item is attached to.
func applyPeopleFilters(opts *gl.ListWorkItemsOptions, input ListInput) {
	if input.AuthorUsername != "" {
		opts.AuthorUsername = &input.AuthorUsername
	}
	opts.AssigneeUsernames = input.AssigneeUsernames
	if input.AssigneeWildcardID != "" {
		opts.AssigneeWildcardID = &input.AssigneeWildcardID
	}
	if input.MyReactionEmoji != "" {
		opts.MyReactionEmoji = &input.MyReactionEmoji
	}
	if input.Subscribed != "" {
		opts.Subscribed = &input.Subscribed
	}
	if input.CRMContactID != "" {
		opts.CRMContactID = &input.CRMContactID
	}
	if input.CRMOrganizationID != "" {
		opts.CRMOrganizationID = &input.CRMOrganizationID
	}
}

// applyIdentifierFilters sets the filters that name work items outright.
//
// client-go passes all three through verbatim, without the newGIDStrings
// wrapping it applies on create and update, so ids and parent_ids have to
// arrive as full global IDs and iids as the plain numbers.
func applyIdentifierFilters(opts *gl.ListWorkItemsOptions, input ListInput) {
	opts.IDs = input.IDs
	opts.IIDs = input.IIDs
	opts.ParentIDs = input.ParentIDs
}

// applyPlanningFilters sets the filters over the planning widgets: labels,
// milestone, release, iteration, weight and health status.
func applyPlanningFilters(opts *gl.ListWorkItemsOptions, input ListInput) {
	opts.LabelName = input.LabelName
	opts.MilestoneTitle = input.MilestoneTitle
	if input.MilestoneWildcardID != "" {
		opts.MilestoneWildcardID = &input.MilestoneWildcardID
	}
	opts.ReleaseTag = input.ReleaseTag
	if input.ReleaseTagWildcardID != "" {
		opts.ReleaseTagWildcardID = &input.ReleaseTagWildcardID
	}
	opts.IterationID = input.IterationID
	opts.IterationCadenceID = input.IterationCadenceID
	if input.IterationWildcardID != "" {
		opts.IterationWildcardID = &input.IterationWildcardID
	}
	if input.Weight != "" {
		opts.Weight = &input.Weight
	}
	if input.WeightWildcardID != "" {
		opts.WeightWildcardID = &input.WeightWildcardID
	}
	if input.HealthStatusFilter != "" {
		opts.HealthStatusFilter = &input.HealthStatusFilter
	}
}

// applyTimeFilters parses the eight date-range filters and refuses the whole
// call on the first one it cannot read.
//
// Dropping an unparseable filter silently would be the dangerous half of the
// choice: a list narrowed by a date the server ignored answers with more work
// items than were asked for, and nothing in the answer says the range was not
// applied.
func applyTimeFilters(opts *gl.ListWorkItemsOptions, input ListInput) error {
	return toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "closed_after", Value: input.ClosedAfter, Dest: &opts.ClosedAfter},
		toolutil.TimeInput{Field: "closed_before", Value: input.ClosedBefore, Dest: &opts.ClosedBefore},
		toolutil.TimeInput{Field: "created_after", Value: input.CreatedAfter, Dest: &opts.CreatedAfter},
		toolutil.TimeInput{Field: "created_before", Value: input.CreatedBefore, Dest: &opts.CreatedBefore},
		toolutil.TimeInput{Field: "due_after", Value: input.DueAfter, Dest: &opts.DueAfter},
		toolutil.TimeInput{Field: "due_before", Value: input.DueBefore, Dest: &opts.DueBefore},
		toolutil.TimeInput{Field: "updated_after", Value: input.UpdatedAfter, Dest: &opts.UpdatedAfter},
		toolutil.TimeInput{Field: "updated_before", Value: input.UpdatedBefore, Dest: &opts.UpdatedBefore},
	)
}

// listReturnedFields picks the field set client-go renders into the WorkItem
// fragment of a list query.
//
// An explicit returned_fields wins, because a caller who named a subset asked
// for a smaller answer than the default and the default would undo that. The
// names are passed through verbatim: client-go refuses one it does not know
// before the request is built, and the dispatchers refuse a paid one the
// instance does not serve before the handler runs ([returnedFieldNeeds]), so
// neither needs a second opinion here.
//
// Until this existed, list asked for the CE default alone, and the five names
// above were requested by nothing: every listed work item came back with no
// status, whatever the instance held, and the Markdown list printed a Status
// column that was permanently blank. get, create and update never had that
// problem, because the static fragment client-go uses for those three selects
// all five unconditionally, which [toolutil.WorkItemDocumentForBuild] takes
// back out on Community Edition.
//
// The choice is made per call from the resolved tier rather than once, because
// in HTTP mode one process serves many instances and the tier is a property of
// the credential's pool entry, not of the build.
func listReturnedFields(client *gitlabclient.Client, input ListInput) []string {
	if len(input.ReturnedFields) > 0 {
		return input.ReturnedFields
	}
	fields := gl.WorkItemDefaultListFields()
	if client.IsEnterprise() {
		fields = append(fields, toolutil.EnterpriseWorkItemFields()...)
	}
	return fields
}

// upperEach uppercases every entry of an enum-valued filter.
//
// The values reach GitLab as a GraphQL IssueType, which is case sensitive:
// "Issue" is answered with "Expected \"Issue\" to be one of: ISSUE, INCIDENT,
// ..." and nothing is executed. That is what this server sent until the pinned
// schema started judging the variables, and no test could see it because the
// mock answered whatever it was asked. Normalising rather than only publishing
// the enum keeps a caller who learned the old spelling working.
func upperEach(values []string) []string {
	upper := make([]string, len(values))
	for i, value := range values {
		upper[i] = strings.ToUpper(value)
	}
	return upper
}

// List retrieves work items for a project or group.
//
// The SDK's CE-safe default field set is a superset of the query this handler
// used to send: assignees, labels and linked items come back on every listed
// item instead of only on [Get]. The five Enterprise-only widgets are asked
// for on top of it when the instance can answer them: see
// [listReturnedFields].
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if input.FullPath == "" {
		return ListOutput{}, toolutil.ErrRequiredString("list_work_items", "full_path")
	}
	// The direction is resolved by the shared helper rather than here, so that
	// this domain and the ones querying GraphQL directly answer a backward
	// request the same way.
	cursor, err := input.Resolve()
	if err != nil {
		return ListOutput{}, fmt.Errorf("list_work_items: %w", err)
	}
	opts, err := buildListOptions(input, cursor)
	if err != nil {
		return ListOutput{}, fmt.Errorf("list_work_items: %w", err)
	}
	opts.ReturnedFields = listReturnedFields(client, input)
	filters, err := filterOption(input)
	if err != nil {
		return ListOutput{}, fmt.Errorf("list_work_items: %w", err)
	}

	items, resp, err := client.GL().WorkItems.ListWorkItems(input.FullPath, opts, gl.WithContext(ctx), filters)
	if err != nil {
		// A query-level failure arrives as GraphQLResponseError with HTTP 200,
		// so the status-keyed hint would never fire for it.
		if _, isGraphQLErr := errors.AsType[*gl.GraphQLResponseError](err); isGraphQLErr {
			return ListOutput{}, toolutil.WrapErrWithHint("list_work_items", err, errHintWorkItemsFullPath)
		}
		return ListOutput{}, toolutil.WrapErrWithStatusHint("list_work_items", err, http.StatusNotFound,
			errHintWorkItemsFullPath)
	}

	result := make([]WorkItemItem, 0, len(items))
	for _, item := range items {
		result = append(result, workItemToItem(item))
	}
	out := ListOutput{WorkItems: result, Pagination: pagination(resp)}
	return out, nil
}

// Create.

// CreateInput is the input for creating a work item.
type CreateInput struct {
	FullPath       string             `json:"full_path" jsonschema:"Full path of the project or group,required"`
	WorkItemTypeID string             `json:"work_item_type_id" jsonschema:"Global ID of work item type (e.g. gid://gitlab/WorkItems::Type/1 for Issue),required"`
	Title          string             `json:"title" jsonschema:"Title of the work item,required"`
	Description    string             `json:"description,omitempty" jsonschema:"Description of the work item"`
	Confidential   *bool              `json:"confidential,omitempty" jsonschema:"Whether the work item is confidential"`
	AssigneeIDs    []int64            `json:"assignee_ids,omitempty" jsonschema:"Global IDs of assignees"`
	MilestoneID    *int64             `json:"milestone_id,omitempty" jsonschema:"Global ID of the milestone"`
	LabelIDs       []int64            `json:"label_ids,omitempty" jsonschema:"Global IDs of labels"`
	CRMContactIDs  []int64            `json:"crm_contact_ids,omitempty" jsonschema:"CRM contact IDs to attach to the new work item"`
	ParentID       *int64             `json:"parent_id,omitempty" jsonschema:"Global ID of the parent work item. Creates the item already under its parent, which otherwise takes a create followed by an update"`
	IterationID    *int64             `json:"iteration_id,omitempty" tier:"premium" jsonschema:"Global ID of the iteration"`
	Weight         *int64             `json:"weight,omitempty" tier:"premium" jsonschema:"Weight of the work item"`
	HealthStatus   string             `json:"health_status,omitempty" tier:"ultimate" jsonschema:"Health status (onTrack/needsAttention/atRisk)"`
	Color          string             `json:"color,omitempty" tier:"premium" jsonschema:"Color hex code (e.g. #fefefe)"`
	Status         string             `json:"status,omitempty" tier:"premium" jsonschema:"Work item status: TODO, IN_PROGRESS, DONE, WONT_DO, or DUPLICATE. Not available in a personal namespace"`
	StatusName     string             `json:"status_name,omitempty" tier:"premium" jsonschema:"Status by the name it has in the namespace, a custom one included, e.g. In progress. Matched whatever its case. Refused beside status. Not available in a personal namespace. Needs GitLab 19.1 or later"`
	DueDate        string             `json:"due_date,omitempty" jsonschema:"Due date (YYYY-MM-DD)"`
	StartDate      string             `json:"start_date,omitempty" jsonschema:"Start date (YYYY-MM-DD)"`
	CreatedAt      string             `json:"created_at,omitempty" jsonschema:"Creation timestamp to record instead of now. ISO 8601 date-time such as 2025-01-01T00:00:00Z. GitLab accepts it from instance administrators and project owners only"`
	CreateSource   string             `json:"create_source,omitempty" jsonschema:"Name of whatever triggered the creation. Recorded for tracking and changes nothing about the work item"`
	LinkedItems    *CreateLinkedItems `json:"linked_items,omitempty" jsonschema:"Linked work items to add on creation"`
	CreateWidgetInputs
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the description carries. Pass true only after the user approves that. Only required when a line of the description begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// CreateLinkedItems specifies work items to link during creation.
type CreateLinkedItems struct {
	WorkItemIDs []int64 `json:"work_item_ids" jsonschema:"Global IDs of work items to link,required"`
	LinkType    string  `json:"link_type" jsonschema:"How the new work item relates to the ones it links. RELATED is a plain relation,required"`
}

// Create creates a new work item.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (GetOutput, error) {
	opts, err := buildCreateOptions(input)
	if err != nil {
		return GetOutput{}, fmt.Errorf("create_work_item: %w", err)
	}
	widgets, err := createWidgetOption(input)
	if err != nil {
		return GetOutput{}, fmt.Errorf("create_work_item: %w", err)
	}
	if askErr := toolutil.ConfirmQuickActions(ctx, "create_work_item", input.Description); askErr != nil {
		return GetOutput{}, askErr
	}

	ctx, capture := gitlabclient.WithResponseCapture(ctx)
	wi, resp, err := client.GL().WorkItems.CreateWorkItem(input.FullPath, gl.WorkItemTypeID(input.WorkItemTypeID), opts, gl.WithContext(ctx),
		toolutil.WorkItemDocumentForBuild(client), toolutil.WorkItemStatusNameOption(input.StatusName), widgets)
	if err != nil {
		if input.VulnerabilityID != nil {
			if unlinked := unlinkedCreation(capture, err); unlinked != nil {
				return GetOutput{}, unlinked
			}
		}
		// A creation GitLab ran and answered without the work item, null with
		// no error or nulled by its non-null type, which client-go reports as
		// an empty response and as a failed mutation, is one a fine-grained
		// session is told probably committed (issue 1103). The creation is one
		// request; updating sends a lookup of the work item first, whose null
		// is a write that never ran, so it is not read this way.
		return GetOutput{}, toolutil.UnconfirmedWrite(client, resp, "create_work_item", "work item", err,
			toolutil.WrapErrWithStatusHint("create_work_item", err, http.StatusBadRequest,
				"work_item_type_id must be a valid type GID; verify type compatibility with full_path (e.g. Epic only at group level + Premium); title is required; Work Items API is experimental"))
	}
	return GetOutput{WorkItem: workItemToItem(wi)}, nil
}

// pagination reads the cursor metadata client-go hangs off a list's response.
// client-go sets it on every list it answers, so the guard is for an answer
// that reaches here without it rather than for one that does today.
func pagination(resp *gl.Response) toolutil.GraphQLPaginationOutput {
	if resp == nil || resp.PageInfo == nil {
		return toolutil.GraphQLPaginationOutput{}
	}
	return toolutil.GraphQLPaginationOutput{
		HasNextPage:     resp.PageInfo.HasNextPage,
		HasPreviousPage: resp.PageInfo.HasPreviousPage,
		EndCursor:       resp.PageInfo.EndCursor,
		StartCursor:     resp.PageInfo.StartCursor,
	}
}

// buildCreateOptions translates the tool input into SDK create options.
//
// client-go folds each of these into the widget of the WorkItemCreateInput
// that owns it, global ID wrapping included, so every field here is a plain
// numeric ID or a plain string.
func buildCreateOptions(input CreateInput) (*gl.CreateWorkItemOptions, error) {
	if err := toolutil.CheckWorkItemStatus(input.Status, input.StatusName); err != nil {
		return nil, err
	}
	opts := &gl.CreateWorkItemOptions{
		Title: input.Title,
	}
	applyCreateCore(opts, input)
	if err := applyCreateWidgets(opts, input); err != nil {
		return nil, err
	}
	createdAt, err := toolutil.ParseTimeField("created_at", input.CreatedAt)
	if err != nil {
		return nil, err
	}
	opts.CreatedAt = createdAt
	// Only the nil check is ours: client-go folds the linked items into a
	// widget of its own on the same non-empty-length condition, so a second
	// copy of that length test here decided nothing a caller could see.
	if input.LinkedItems != nil {
		opts.LinkedItems = &gl.CreateWorkItemOptionsLinkedItems{
			LinkType:    &input.LinkedItems.LinkType,
			WorkItemIDs: input.LinkedItems.WorkItemIDs,
		}
	}
	return opts, nil
}

// applyCreateCore sets the fields every work item type carries.
func applyCreateCore(opts *gl.CreateWorkItemOptions, input CreateInput) {
	if input.Description != "" {
		opts.Description = new(input.Description)
	}
	if input.Confidential != nil {
		opts.Confidential = input.Confidential
	}
	if input.Status != "" {
		status := toolutil.WorkItemStatusGID(input.Status)
		opts.Status = &status
	}
	// The three id lists are handed over as the caller gave them, for the
	// reason applyScopeFilters states: client-go builds each one's widget only
	// when its own len is above zero.
	opts.AssigneeIDs = input.AssigneeIDs
	opts.LabelIDs = input.LabelIDs
	opts.CRMContactIDs = input.CRMContactIDs
	if input.CreateSource != "" {
		opts.CreateSource = new(input.CreateSource)
	}
}

// applyCreateWidgets sets the fields that reach GitLab through a widget of
// their own, each of which a work item type may or may not have.
func applyCreateWidgets(opts *gl.CreateWorkItemOptions, input CreateInput) error {
	if input.MilestoneID != nil {
		opts.MilestoneID = input.MilestoneID
	}
	if input.ParentID != nil {
		opts.ParentID = input.ParentID
	}
	if input.IterationID != nil {
		opts.IterationID = input.IterationID
	}
	if input.Weight != nil {
		opts.Weight = input.Weight
	}
	if input.HealthStatus != "" {
		opts.HealthStatus = new(input.HealthStatus)
	}
	if input.Color != "" {
		opts.Color = new(input.Color)
	}
	// A date that does not parse refuses the call. Both used to be dropped and
	// the creation reported as a success, so a work item asked for with a due
	// date came back without one and nothing in the answer said so.
	return toolutil.ParseDateInputs(
		toolutil.DateInput{Field: "start_date", Value: input.StartDate, Dest: &opts.StartDate},
		toolutil.DateInput{Field: "due_date", Value: input.DueDate, Dest: &opts.DueDate},
	)
}

// Update.

// UpdateInput is the input for updating a work item.
type UpdateInput struct {
	FullPath       string  `json:"full_path" jsonschema:"Full path of the project or group (e.g. my-group/my-project),required"`
	IID            int64   `json:"work_item_iid" jsonschema:"Work item IID,required"`
	Title          string  `json:"title,omitempty" jsonschema:"New title"`
	StateEvent     string  `json:"state_event,omitempty" jsonschema:"State event: CLOSE or REOPEN"`
	Description    *string `json:"description,omitempty" jsonschema:"New description. Pass an empty string to remove the description. Omit the field to leave it untouched"`
	AssigneeIDs    []int64 `json:"assignee_ids,omitempty" jsonschema:"Global IDs of assignees. Replaces the current assignees. Pass an empty array [] to remove every assignee. An ID of 0 or below is refused. Omit the field to leave assignees untouched"`
	MilestoneID    *int64  `json:"milestone_id,omitempty" jsonschema:"Global ID of the milestone. Pass 0 to remove the work item from its milestone. Omit the field to leave it untouched"`
	CRMContactIDs  []int64 `json:"crm_contact_ids,omitempty" jsonschema:"CRM contact IDs. Replaces the current contacts. Pass an empty array [] to remove every contact. An ID of 0 or below is refused. Omit the field to leave contacts untouched"`
	ParentID       *int64  `json:"parent_id,omitempty" jsonschema:"Global ID of the parent work item. Pass 0 to remove the parent. Omit the field to leave it untouched"`
	AddLabelIDs    []int64 `json:"add_label_ids,omitempty" jsonschema:"Global IDs of labels to add"`
	RemoveLabelIDs []int64 `json:"remove_label_ids,omitempty" jsonschema:"Global IDs of labels to remove"`
	StartDate      *string `json:"start_date,omitempty" jsonschema:"Start date (YYYY-MM-DD). Pass an empty string to remove the start date. Omit the field to leave it untouched"`
	DueDate        *string `json:"due_date,omitempty" jsonschema:"Due date (YYYY-MM-DD). Pass an empty string to remove the due date. Omit the field to leave it untouched"`
	// Weight tells null from absence, which a pointer cannot: null removes
	// the weight, 0 is a weight of its own (issue 1390).
	Weight       toolutil.Nullable[int64] `json:"weight,omitzero" tier:"premium" jsonschema:"Weight of the work item, 0 or higher. 0 is a weight of its own. Pass null to remove the weight. Omit the field to leave it untouched"`
	HealthStatus *string                  `json:"health_status,omitempty" tier:"ultimate" jsonschema:"Health status: onTrack, needsAttention or atRisk. Omit the field to leave it untouched, and send clear_health_status true to remove it"`
	// ClearHealthStatus removes the health status, which "" cannot: the
	// served enum takes non-empty strings only (issue 1508).
	ClearHealthStatus bool   `json:"clear_health_status,omitempty" tier:"ultimate" jsonschema:"Set true to remove the health status. Refused beside health_status"`
	IterationID       *int64 `json:"iteration_id,omitempty" tier:"premium" jsonschema:"Global ID of the iteration. Pass 0 to remove the work item from its iteration. Omit the field to leave it untouched"`
	Color             string `json:"color,omitempty" tier:"premium" jsonschema:"Color hex code (e.g. #fefefe)"`
	Status            string `json:"status,omitempty" tier:"premium" jsonschema:"Work item status: TODO, IN_PROGRESS, DONE, WONT_DO, or DUPLICATE. Not available in a personal namespace"`
	StatusName        string `json:"status_name,omitempty" tier:"premium" jsonschema:"Status by the name it has in the namespace, a custom one included, e.g. In progress. Matched whatever its case. Refused beside status. Not available in a personal namespace. Needs GitLab 19.1 or later"`
	LockVersion       *int64 `json:"lock_version,omitempty" jsonschema:"The lock_version issue.work_item_get returned, 0 included. A change of the title or description is refused when either changed after that read. Omit the field to skip the check. Needs GitLab 19.7 or later, and an older instance refuses the update that carries it"`
	UpdateWidgetInputs
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the handler reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms removing existing assignees or CRM contacts when assignee_ids or crm_contact_ids is an empty array, required only when entries would actually be deleted, and taking the work item out of its parent when parent_id is 0. Also confirms running the quick actions the description carries, required when a line of it begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Pass true only after the user approves"`
}

// Update modifies an existing work item.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (GetOutput, error) {
	if input.IID <= 0 {
		return GetOutput{}, toolutil.ErrRequiredInt64("update_work_item", "work_item_iid")
	}
	// The options are built before the clearing guard so a malformed date is
	// refused without first spending a round trip to read the current
	// assignees, which would have been read only to reject the call anyway.
	opts, removals, buildErr := buildUpdateOptions(input)
	if buildErr != nil {
		return GetOutput{}, fmt.Errorf("update_work_item: %w", buildErr)
	}
	widgets, widgetErr := updateWidgetOption(input)
	if widgetErr != nil {
		return GetOutput{}, fmt.Errorf("update_work_item: %w", widgetErr)
	}
	// The description is asked about before the clearing guard, which reads
	// the work item: a text decides by itself.
	if err := toolutil.ConfirmQuickActionsOptional(ctx, "update_work_item", input.Description); err != nil {
		return GetOutput{}, err
	}
	// The parent is decided by the arguments alone, so it is asked about
	// before the clearing guard reads the work item.
	if err := confirmParentRemoval(ctx, input); err != nil {
		return GetOutput{}, err
	}
	if err := confirmListClearing(ctx, client, input); err != nil {
		return GetOutput{}, err
	}
	wi, resp, err := client.GL().WorkItems.UpdateWorkItem(input.FullPath, input.IID, opts, gl.WithContext(ctx), removals,
		toolutil.WorkItemDocumentForBuild(client), toolutil.WorkItemStatusNameOption(input.StatusName), widgets)
	if err != nil {
		if input.LockVersion != nil {
			if refused := toolutil.WorkItemLockRefusal("update_work_item", resp, err,
				"Read the work item again with issue.work_item_get and retry with the lock_version it returns"); refused != nil {
				return GetOutput{}, refused
			}
		}
		// Counting a thumbs up locks the row of the item, and Rails raises when
		// the call has changed that row already (Issue#update_upvotes_count in
		// app/models/issue.rb at v19.7.0-ee).
		if input.AwardEmoji != nil && toolutil.IsHTTPStatus(err, http.StatusInternalServerError) {
			return GetOutput{}, toolutil.WrapErrWithHint("update_work_item", err,
				"GitLab 19.7 fails this way, and saves nothing, when a thumbs up changes in the same call as a field of the item: send award_emoji in a call of its own")
		}
		return GetOutput{}, toolutil.WrapErrWithStatusHint("update_work_item", err, http.StatusBadRequest,
			"verify full_path + iid with issue.work_item_list; only widget-supported fields can be updated for the type; state_event values: close|reopen")
	}
	return GetOutput{WorkItem: workItemToItem(wi)}, nil
}

// buildUpdateOptions translates the tool input into SDK update options and the
// request option that sends the removals the input asks for, nil when it asks
// for none.
//
// The milestone, parent, iteration, dates, health status and weight follow
// the clearing convention of [toolutil.WorkItemWidgetInputs]: 0 removes a
// reference, "" removes a date, clear_health_status the health status and
// null the weight, which client-go cannot send by itself. An empty description is sent as one,
// since the description widget takes "" and client-go sends whatever pointer
// it is handed.
func buildUpdateOptions(input UpdateInput) (*gl.UpdateWorkItemOptions, gl.RequestOptionFunc, error) {
	if err := toolutil.CheckWorkItemStatus(input.Status, input.StatusName); err != nil {
		return nil, nil, err
	}
	opts := &gl.UpdateWorkItemOptions{Description: input.Description, LockVersion: input.LockVersion}
	if input.Title != "" {
		opts.Title = &input.Title
	}
	if input.StateEvent != "" {
		ev := gl.WorkItemStateEvent(input.StateEvent)
		opts.StateEvent = &ev
	}
	if err := toolutil.CheckWorkItemIDList("assignee_ids", input.AssigneeIDs); err != nil {
		return nil, nil, err
	}
	if err := toolutil.CheckWorkItemIDList("crm_contact_ids", input.CRMContactIDs); err != nil {
		return nil, nil, err
	}
	if input.AssigneeIDs != nil {
		opts.AssigneeIDs = input.AssigneeIDs
	}
	if input.CRMContactIDs != nil {
		opts.CRMContactIDs = contactsToSend(input.CRMContactsOperationMode, input.CRMContactIDs)
	}
	// Both label lists go over as given: client-go builds the labels widget
	// only when one of them has entries, so guarding them here was a copy of
	// its decision.
	opts.AddLabelIDs = input.AddLabelIDs
	opts.RemoveLabelIDs = input.RemoveLabelIDs
	removals, err := toolutil.ApplyWorkItemWidgets(opts, toolutil.WorkItemWidgetInputs{
		MilestoneID:       input.MilestoneID,
		ParentID:          input.ParentID,
		IterationID:       input.IterationID,
		StartDate:         input.StartDate,
		DueDate:           input.DueDate,
		HealthStatus:      input.HealthStatus,
		ClearHealthStatus: input.ClearHealthStatus,
		Weight:            input.Weight,
	})
	if err != nil {
		return nil, nil, err
	}
	if input.Color != "" {
		opts.Color = &input.Color
	}
	if input.Status != "" {
		status := toolutil.WorkItemStatusGID(input.Status)
		opts.Status = &status
	}
	return opts, removals, nil
}

// Delete.

// DeleteInput is the input for deleting a work item.
type DeleteInput struct {
	FullPath string `json:"full_path" jsonschema:"Full path of the project or group (e.g. my-group/my-project),required"`
	IID      int64  `json:"work_item_iid" jsonschema:"Work item IID,required"`
}

// Delete permanently removes a work item by IID.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.IID <= 0 {
		return toolutil.ErrRequiredInt64("delete_work_item", "work_item_iid")
	}
	_, err := client.GL().WorkItems.DeleteWorkItem(input.FullPath, input.IID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("delete_work_item", err, http.StatusForbidden,
			"only the author or a Maintainer/Owner can delete; verify full_path + iid; deletion is irreversible. Some work item types are protected (e.g. system-managed)")
	}
	return nil
}

// List Work Item Types.

// WorkItemTypeOutput represents a work item type.
type WorkItemTypeOutput struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

// WorkItemTypeListOutput holds a list of work item types.
type WorkItemTypeListOutput struct {
	toolutil.HintableOutput
	Types      []WorkItemTypeOutput             `json:"types"`
	Pagination toolutil.GraphQLPaginationOutput `json:"pagination"`
}

// ListWorkItemTypesInput defines parameters for listing work item types.
//
// The cursor parameters come from the shared type so that this connection,
// which the SDK query pages in both directions, answers a backward request the
// way every other cursor-paginated list here does.
type ListWorkItemTypesInput struct {
	FullPath      string `json:"full_path"            jsonschema:"Project or group full path (namespace path),required"`
	Name          string `json:"name,omitempty"       jsonschema:"Filter by work item type name, an IssueType enum value such as ISSUE or TASK"`
	OnlyAvailable *bool  `json:"only_available,omitempty" jsonschema:"True for only the types the authenticated user can use, false for every type unfiltered. Left out: the types the namespace's license and feature flags serve"`
	toolutil.GraphQLCursorPaginationInput
}

// ListWorkItemTypes lists work item types (system-defined and custom) for a namespace.
func ListWorkItemTypes(ctx context.Context, client *gitlabclient.Client, input ListWorkItemTypesInput) (WorkItemTypeListOutput, error) {
	if input.FullPath == "" {
		return WorkItemTypeListOutput{}, toolutil.ErrRequiredString("list_work_item_types", "full_path")
	}
	// The direction is resolved by the shared helper rather than here, so that
	// this domain and the ones querying GraphQL directly answer a backward
	// request the same way. A bare before used to reach GitLab with no count
	// at all, and graphql-ruby then fills first from its own default page
	// size, which answers the head of the list rather than the previous page.
	cursor, err := input.Resolve()
	if err != nil {
		return WorkItemTypeListOutput{}, fmt.Errorf("list_work_item_types: %w", err)
	}
	opts := &gl.ListWorkItemTypesOptions{OnlyAvailable: input.OnlyAvailable}
	if input.Name != "" {
		name := strings.ToUpper(input.Name)
		opts.Name = &name
	}
	if cursor.First != nil {
		opts.First = new(int64(*cursor.First))
	}
	if cursor.After != "" {
		opts.After = new(cursor.After)
	}
	if cursor.Last != nil {
		opts.Last = new(int64(*cursor.Last))
	}
	if cursor.Before != "" {
		opts.Before = new(cursor.Before)
	}
	types, resp, err := client.GL().WorkItems.ListWorkItemTypes(input.FullPath, opts, gl.WithContext(ctx))
	if err != nil {
		return WorkItemTypeListOutput{}, toolutil.WrapErrWithStatusHint("list_work_item_types", err, http.StatusNotFound,
			"verify full_path with project.list or group.list; Work Items API requires Premium/Ultimate for some types")
	}
	out := make([]WorkItemTypeOutput, 0, len(types))
	for _, t := range types {
		out = append(out, WorkItemTypeOutput{
			ID:      string(t.ID),
			Name:    t.Name,
			Enabled: t.Enabled,
		})
	}
	return WorkItemTypeListOutput{Types: out, Pagination: pagination(resp)}, nil
}

// Markdown Formatters.
