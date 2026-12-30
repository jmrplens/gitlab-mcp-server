// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// errHintEpicListPath is the hint both list paths attach to a 404: either one
// can be reached with a group path that does not resolve, or on an instance
// whose license does not carry epics at all.
const errHintEpicListPath = "verify full_path with group.list; epics require GitLab Premium or Ultimate"

// LinkedItem represents a linked work item summary.
type LinkedItem struct {
	IID      int64  `json:"iid"`
	LinkType string `json:"link_type"`
	Path     string `json:"path,omitempty"`
}

// ChildItem is a summary reference to a child epic in the hierarchy. It
// mirrors the shape the work items domain publishes for the same widget.
type ChildItem struct {
	IID  int64  `json:"iid" jsonschema:"Internal ID (IID) of the child epic"`
	Path string `json:"path,omitempty" jsonschema:"Namespace full path of the child epic"`
}

// CreateLinkedItems specifies epics to link while the epic is being created.
// It mirrors the work items domain's shape for the same widget so one API
// carries one call shape on both tools.
type CreateLinkedItems struct {
	WorkItemIDs []int64 `json:"work_item_ids" jsonschema:"Global IDs of epics or work items to link,required"`
	LinkType    string  `json:"link_type" jsonschema:"Link type: BLOCKS, BLOCKED_BY, or RELATED,required"`
}

// BasicUserOutput mirrors gl.BasicUser (and the compatible gl.EpicAuthor),
// the compact user object embedded on the epic author and assignees keys.
// Per the 1:1 audit policy (full nested objects, C-IMPORTS) the SDK
// sub-object is replicated here rather than imported from a sibling package
// to preserve the zero-import-cycle constraint.
// locked and public_email are on the REST author and on neither SDK type: a
// live GET /api/v4/groups/gitlab-org/epics on 2026-09-07 answered with all
// eight keys of GitLab's user entity, and gl.EpicAuthor declares six. They stay
// empty on the Work Items path, whose author fragment selects id, username,
// name, state, createdAt, avatarUrl and webUrl.
type BasicUserOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Name        string `json:"name,omitempty"`
	State       string `json:"state,omitempty"`
	Locked      bool   `json:"locked,omitempty"`
	PublicEmail string `json:"public_email,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// basicUserFromUser converts a gl.BasicUser (Work Items API author/assignee)
// to its output shape, returning nil when the SDK value is nil.
func basicUserFromUser(u *gl.BasicUser) *BasicUserOutput {
	if u == nil {
		return nil
	}
	out := &BasicUserOutput{
		ID: u.ID, Username: u.Username, Name: u.Name, State: u.State,
		AvatarURL: u.AvatarURL, WebURL: u.WebURL,
	}
	if u.CreatedAt != nil {
		out.CreatedAt = u.CreatedAt.Format(time.RFC3339)
	}
	return out
}

// basicUsersFromUsers converts a slice of gl.BasicUser, skipping nil elements
// and returning nil for an empty or all-nil slice.
func basicUsersFromUsers(users []*gl.BasicUser) []*BasicUserOutput {
	if len(users) == 0 {
		return nil
	}
	out := make([]*BasicUserOutput, 0, len(users))
	for _, u := range users {
		if v := basicUserFromUser(u); v != nil {
			out = append(out, v)
		}
	}
	return out
}

// epicAuthorAPI decodes the REST epic author in full: gl.EpicAuthor plus the
// two keys GitLab sends that it does not declare. The epic response carries no
// created_at for its author, so that field stays empty on this path.
type epicAuthorAPI struct {
	gl.EpicAuthor
	Locked      bool   `json:"locked"`
	PublicEmail string `json:"public_email"`
}

// basicUserFromEpicAuthor converts a raw-fetched REST epic author to its output
// shape, returning nil when the response carried none.
func basicUserFromEpicAuthor(a *epicAuthorAPI) *BasicUserOutput {
	if a == nil {
		return nil
	}
	return &BasicUserOutput{
		ID: a.ID, Username: a.Username, Name: a.Name, State: a.State,
		Locked: a.Locked, PublicEmail: a.PublicEmail,
		AvatarURL: a.AvatarURL, WebURL: a.WebURL,
	}
}

// ResourceLinksOutput mirrors the `_links` object GitLab renders on a REST
// epic: the API URLs of the epic itself, its issues, its group and its parent.
// gl.Epic declares none of it.
type ResourceLinksOutput struct {
	Self       string `json:"self,omitempty"`
	EpicIssues string `json:"epic_issues,omitempty"`
	Group      string `json:"group,omitempty"`
	Parent     string `json:"parent,omitempty"`
}

// epicLabels decodes GitLab's dual-shape `labels` array on an epic: label names
// by default, and full label objects when with_labels_details is asked for.
//
// gl.Epic types the key []string alone, so with_labels_details=true made the
// whole response undecodable and the action answered a JSON error rather than
// the epics that matched. Both shapes fill Names, so a caller that never asked
// for the detail sees the same output it always did.
type epicLabels struct {
	Names   []string
	Details []*toolutil.LabelDetailsOutput
}

// UnmarshalJSON implements [json.Unmarshaler] for the dual-shape labels array.
func (l *epicLabels) UnmarshalJSON(data []byte) error {
	var names []string
	if err := json.Unmarshal(data, &names); err == nil {
		l.Names = names
		return nil
	}
	var details []*toolutil.LabelDetailsOutput
	if err := json.Unmarshal(data, &details); err != nil {
		return fmt.Errorf("epic labels: %w", err)
	}
	l.Details = details
	for _, d := range details {
		if d != nil {
			l.Names = append(l.Names, d.Name)
		}
	}
	return nil
}

// epicAPI decodes a REST epic in full: gl.Epic plus the twelve fields GitLab
// sends that it does not declare, and the dual-shape labels array it cannot
// decode.
//
// The fields are GitLab's own, not ours to infer: its generated OpenAPI
// document listed all twelve on each of the five epic GETs when this was
// written (GET /api/v4/groups/{id}/-/epics).
// Two further oracles corroborate them, so every field rests on the record plus
// at least one of them: live gitlab.com GETs on 2026-09-07 carried all twelve,
// while doc/api/epics.md prints all but web_edit_url, which it never mentions,
// and text_color, which appears only in its with_labels_details parameter row.
// Reading them costs no extra round trip, since they arrive on the response
// client-go already asks for and discards.
//
// subscribed and reference are deliberately not among them, and the record is
// why they once were: it says what the entity can render, not what a route
// does. ee/lib/api/entities/epic.rb exposes subscribed only under
// options.fetch(:include_subscribed, false), which ee/lib/api/epics.rb passes
// on GET :id/epics/:epic_iid alone, a route neither path here calls; it exposes
// reference only under with_reference, which nothing sets and which GitLab has
// retired in favor of references. Both were the zero value on every response
// these two actions ever returned.
//
// Author and Labels shadow the embedded gl.Epic fields of the same name: the
// shallower field is the one encoding/json fills, so the embedded ones stay
// empty and every read goes through these.
type epicAPI struct {
	gl.Epic
	Author                       *epicAuthorAPI             `json:"author"`
	Labels                       epicLabels                 `json:"labels"`
	ParentIID                    int64                      `json:"parent_iid"`
	Color                        string                     `json:"color"`
	TextColor                    string                     `json:"text_color"`
	WebEditURL                   string                     `json:"web_edit_url"`
	WorkItemID                   int64                      `json:"work_item_id"`
	References                   *toolutil.ReferencesOutput `json:"references"`
	Imported                     bool                       `json:"imported"`
	ImportedFrom                 string                     `json:"imported_from"`
	Links                        *ResourceLinksOutput       `json:"_links"`
	EndDate                      *gl.ISOTime                `json:"end_date"`
	StartDateFromInheritedSource *gl.ISOTime                `json:"start_date_from_inherited_source"`
	DueDateFromInheritedSource   *gl.ISOTime                `json:"due_date_from_inherited_source"`
}

// epicsListPath and epicChildrenPath are the two REST paths this package
// fetches raw, spelled the way client-go's own routes spell them.
func epicsListPath(fullPath string) string {
	return fmt.Sprintf("groups/%s/epics", gl.PathEscape(fullPath))
}

func epicChildrenPath(fullPath string, iid int64) string {
	return fmt.Sprintf("groups/%s/epics/%d/epics", gl.PathEscape(fullPath), iid)
}

// rawListEpics issues a raw REST GET against an epics list path, decoding the
// full documented response into the [epicAPI] superset instead of gl.Epic. The
// supplied opts encode the filters and pagination via their url struct tags,
// and the returned gl.Response preserves the pagination headers
// [toolutil.PaginationFromResponse] reads.
func rawListEpics(
	ctx context.Context, client *gitlabclient.Client, path string, opts *epicListOptions,
) ([]*epicAPI, *gl.Response, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, opts, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, nil, err
	}
	var epics []*epicAPI
	resp, err := client.GL().Do(req, &epics)
	return epics, resp, err
}

// ListInput defines parameters for listing group epics.
//
// Two GitLab APIs answer this action and the filters decide which: a request
// naming only what the REST epics endpoint accepts is served by it, and
// anything below that only Namespace.workItems can express routes the whole
// request through the Work Items GraphQL query. [workItemsPathReason] is the
// one place that decision is made, so a filter added here and forgotten there
// is silently dropped rather than refused.
//
// The page request follows the same split, and [validateListPagination]
// enforces it: page, per_page, pagination and page_token are the REST
// endpoint's, first, after, last and before are the query's, and asking for one
// beside a filter that routes to the other is refused rather than answered with
// a page nobody asked for.
type ListInput struct {
	FullPath           string   `json:"full_path" jsonschema:"Full path of the group (e.g. my-group or my-group/sub-group),required"`
	State              string   `json:"state,omitempty" jsonschema:"Filter by state (opened/closed/all)"`
	Search             string   `json:"search,omitempty" jsonschema:"Search in title and description"`
	In                 []string `json:"in,omitempty" jsonschema:"Fields the search term is matched against: TITLE, DESCRIPTION, or both. Both are searched when omitted"`
	AuthorUsername     string   `json:"author_username,omitempty" jsonschema:"Filter by author username"`
	AuthorID           *int64   `json:"author_id,omitempty" jsonschema:"Filter by author user ID. Accepted by the REST epics endpoint only, so it is dropped when another filter routes the request through the Work Items API, where author_username is the equivalent"`
	AssigneeUsernames  []string `json:"assignee_usernames,omitempty" jsonschema:"Filter by assignee usernames"`
	AssigneeWildcardID string   `json:"assignee_wildcard_id,omitempty" jsonschema:"Filter by assignment state rather than by user: ANY, ME, or NONE"`
	IIDs               []string `json:"iids,omitempty" jsonschema:"Fetch only these epic IIDs, each as a decimal string (e.g. [\"12\", \"34\"])"`
	IDs                []string `json:"ids,omitempty" jsonschema:"Fetch only these epics by global ID, in full gid://gitlab/WorkItem/123 form. Unlike every other id input here this is not a bare number"`
	// An epic under another epic is the multi-level hierarchy
	// docs.gitlab.com/user/work_items/child_items/ puts at Tier: Ultimate
	// under "Work with multi-level hierarchies", so a filter that selects by
	// one names something no lower tier can have.
	ParentIDs           []string `json:"parent_ids,omitempty" tier:"ultimate" jsonschema:"Return only epics whose parent is one of these global IDs, in full gid://gitlab/WorkItem/123 form"`
	LabelName           []string `json:"label_name,omitempty" jsonschema:"Filter by label names"`
	MilestoneTitle      []string `json:"milestone_title,omitempty" jsonschema:"Filter by the titles of the milestones assigned to the epic"`
	MilestoneWildcardID string   `json:"milestone_wildcard_id,omitempty" jsonschema:"Filter by milestone assignment rather than by title: ANY, NONE, STARTED, or UPCOMING"`
	MyReactionEmoji     string   `json:"my_reaction_emoji,omitempty" jsonschema:"Filter by reaction emoji the authenticated user awarded (e.g. thumbsup or None/Any)"`
	Confidential        *bool    `json:"confidential,omitempty" jsonschema:"Filter by confidentiality"`
	Subscribed          string   `json:"subscribed,omitempty" jsonschema:"Filter by the authenticated user's subscription: EXPLICITLY_SUBSCRIBED or EXPLICITLY_UNSUBSCRIBED"`
	HealthStatusFilter  string   `json:"health_status_filter,omitempty" tier:"ultimate" jsonschema:"Filter by health status: onTrack, needsAttention, atRisk, or the wildcards ANY and NONE"`
	Weight              string   `json:"weight,omitempty" tier:"premium" jsonschema:"Filter by weight, as a decimal string (e.g. \"5\")"`
	WeightWildcardID    string   `json:"weight_wildcard_id,omitempty" tier:"premium" jsonschema:"Filter by whether a weight is set rather than by its value: ANY or NONE"`
	OrderBy             string   `json:"order_by,omitempty" jsonschema:"Order epics by field (created_at, updated_at, title). Defaults to created_at"`
	Sort                string   `json:"sort,omitempty" jsonschema:"Sort order (asc or desc). Defaults to desc"`
	CreatedAfter        string   `json:"created_after,omitempty" jsonschema:"Return epics created after date (ISO 8601, e.g. 2025-01-01T00:00:00Z)"`
	CreatedBefore       string   `json:"created_before,omitempty" jsonschema:"Return epics created before date (ISO 8601, e.g. 2025-12-31T23:59:59Z)"`
	UpdatedAfter        string   `json:"updated_after,omitempty" jsonschema:"Return epics updated on or after date (ISO 8601, e.g. 2025-01-01T00:00:00Z)"`
	UpdatedBefore       string   `json:"updated_before,omitempty" jsonschema:"Return epics updated on or before date (ISO 8601, e.g. 2025-12-31T23:59:59Z)"`
	ClosedAfter         string   `json:"closed_after,omitempty" jsonschema:"Return epics closed on or after date (ISO 8601, e.g. 2025-01-01T00:00:00Z)"`
	ClosedBefore        string   `json:"closed_before,omitempty" jsonschema:"Return epics closed on or before date (ISO 8601, e.g. 2025-12-31T23:59:59Z)"`
	DueAfter            string   `json:"due_after,omitempty" jsonschema:"Return epics due on or after date (ISO 8601, e.g. 2025-01-01T00:00:00Z)"`
	DueBefore           string   `json:"due_before,omitempty" jsonschema:"Return epics due on or before date (ISO 8601, e.g. 2025-12-31T23:59:59Z)"`
	WithLabelsDetails   *bool    `json:"with_labels_details,omitempty" jsonschema:"If true, return more details (name, color, description) for each label in the labels field. Accepted by the REST epics endpoint only, so it is dropped when another filter routes the request through the Work Items API"`
	IncludeAncestors    *bool    `json:"include_ancestors,omitempty" jsonschema:"Include epics from ancestor groups"`
	IncludeDescendants  *bool    `json:"include_descendants,omitempty" jsonschema:"Include epics from descendant groups"`

	NotAuthorID                *int64   `json:"not_author_id,omitempty" jsonschema:"Exclude epics created by the user with this ID. Refused beside not_author_username, and beside a filter only the Work Items API answers, which takes not_author_username alone"`
	NotParentIDs               []string `json:"not_parent_ids,omitempty" tier:"ultimate" jsonschema:"Exclude epics whose parent is one of these global IDs, in full gid://gitlab/WorkItem/123 form"`
	ParentWildcardID           string   `json:"parent_wildcard_id,omitempty" tier:"ultimate" jsonschema:"Filter by whether an epic has a parent epic: ANY or NONE. Refused beside parent_ids"`
	IncludeDescendantWorkItems *bool    `json:"include_descendant_work_items,omitempty" tier:"ultimate" jsonschema:"With parent_ids, match the epics at every level below each parent instead of its direct children only"`
	Status                     string   `json:"status,omitempty" tier:"premium" jsonschema:"Filter by one of the five default statuses: TODO, IN_PROGRESS, DONE, WONT_DO or DUPLICATE. For a status the namespace defines, send status_name. Needs GitLab 19.7 or later, since an older one gives epics no status"`
	StatusName                 string   `json:"status_name,omitempty" tier:"premium" jsonschema:"Filter by a status by the name it has in the namespace, a custom one included. Refused beside status. Needs GitLab 19.7 or later, since an older one gives epics no status"`
	toolutil.WorkItemFilterInputs
	toolutil.GraphQLCursorPaginationInput
	toolutil.PaginationInput
}

// usesWorkItemsPath reports whether the request names anything only the Work
// Items query can express.
func usesWorkItemsPath(in ListInput) bool {
	return workItemsPathReason(in) != ""
}

// workItemsPathReason names the first parameter that sends the whole request
// through the Work Items query, or "" when the REST epics endpoint can answer
// it.
//
// It names the parameter rather than reporting a bare yes so a refusal can say
// what took the request off the REST path: a caller told only that page is
// unavailable has no way to find which of their filters made it so.
//
// gl.ListGroupEpicsOptions carries none of these, so a filter left out of this
// list reaches GitLab on neither path: the REST endpoint is asked for an
// unfiltered page and the caller is handed it with no error. Every filter
// added to [ListInput] that the REST endpoint does not accept belongs here.
func workItemsPathReason(in ListInput) string {
	if name := namesWorkItemsIdentity(in); name != "" {
		return name
	}
	return namesWorkItemsAttribute(in)
}

// namesWorkItemsIdentity covers the filters that name epics, people or a page
// position outright.
//
// author_username and confidential are not here: the REST epics endpoint
// takes both (ee/lib/api/epics.rb), and [epicListOptions] writes them beside
// what client-go's ListGroupEpicsOptions models, so either one alone keeps the
// REST endpoint and its offset pages.
//
// Separate ifs rather than a tagless switch here and in
// [namesWorkItemsAttribute]: a case expression carries no statement counter,
// so the mutation tool reports every mutant of one as not covered whatever the
// tests assert.
func namesWorkItemsIdentity(in ListInput) string {
	if in.After != "" {
		return "after"
	}
	if in.Before != "" {
		return "before"
	}
	if in.Last != nil {
		return "last"
	}
	if len(in.AssigneeUsernames) > 0 {
		return "assignee_usernames"
	}
	if in.AssigneeWildcardID != "" {
		return "assignee_wildcard_id"
	}
	if len(in.IIDs) > 0 {
		return "iids"
	}
	if len(in.IDs) > 0 {
		return "ids"
	}
	if len(in.ParentIDs) > 0 {
		return "parent_ids"
	}
	if len(in.NotParentIDs) > 0 {
		return "not_parent_ids"
	}
	if in.ParentWildcardID != "" {
		return "parent_wildcard_id"
	}
	if in.IncludeDescendantWorkItems != nil {
		return "include_descendant_work_items"
	}
	return ""
}

// namesWorkItemsAttribute covers the filters that describe an epic rather than
// naming one.
func namesWorkItemsAttribute(in ListInput) string {
	if len(in.In) > 0 {
		return "in"
	}
	if len(in.MilestoneTitle) > 0 {
		return "milestone_title"
	}
	if in.MilestoneWildcardID != "" {
		return "milestone_wildcard_id"
	}
	if in.ClosedAfter != "" {
		return "closed_after"
	}
	if in.ClosedBefore != "" {
		return "closed_before"
	}
	if in.DueAfter != "" {
		return "due_after"
	}
	if in.DueBefore != "" {
		return "due_before"
	}
	if in.HealthStatusFilter != "" {
		return "health_status_filter"
	}
	if in.Weight != "" {
		return "weight"
	}
	if in.WeightWildcardID != "" {
		return "weight_wildcard_id"
	}
	if in.Subscribed != "" {
		return "subscribed"
	}
	if in.Status != "" {
		return "status"
	}
	if in.StatusName != "" {
		return "status_name"
	}
	// The REST endpoint excludes labels and one author too, so neither moves
	// a listing off it.
	filters := in.WorkItemFilterInputs
	filters.NotLabelName = nil
	if len(filters.NotAuthorUsername) == 1 {
		filters.NotAuthorUsername = nil
	}
	return filters.FirstGiven()
}

// validateNegatedAuthor refuses not_author_id beside not_author_username,
// which the REST endpoint answers with 400, and beside a filter the Work Items
// query answers, which excludes an author by username alone. Dropping it, as
// author_id is dropped there, would answer with the very epics the caller
// asked to leave out.
func validateNegatedAuthor(in ListInput) error {
	if in.NotAuthorID == nil {
		return nil
	}
	if len(in.NotAuthorUsername) > 0 {
		return errors.New("epicList: not_author_id and not_author_username cannot be sent together. Send one of them")
	}
	if reason := workItemsPathReason(in); reason != "" {
		return fmt.Errorf("epicList: not_author_id cannot be combined with %s, which is answered by the Work Items API. "+
			"Send not_author_username instead", reason)
	}
	return nil
}

// validateListPagination refuses an offset page request that the Work Items
// query cannot honor.
//
// The two parameters below reach GitLab through gl.ListOptions, which only the
// REST epics endpoint is given, so a request combining one of them with a
// Work-Items-only filter used to be answered with the first cursor page and no
// word about it: page=2 came back as page one, which reads as a list that ends
// where it does not. Mapping them onto first and after is not available either,
// since a cursor cannot be computed from a page number without walking the
// pages before it. Refusing names both halves instead, so the caller can drop
// one or ask for the other API's page shape.
func validateListPagination(in ListInput) error {
	reason := workItemsPathReason(in)
	if reason == "" {
		return nil
	}
	named := offsetPaginationNames(in)
	if len(named) == 0 {
		return nil
	}
	return fmt.Errorf(
		"epicList: %s cannot be combined with %s, which is answered by the Work Items API. "+
			"That API pages by cursor: send first and after (or last and before), "+
			"or drop %s to page this list with %s",
		strings.Join(named, " and "), reason, reason, strings.Join(named, " and "),
	)
}

// offsetPaginationNames lists the page parameters the request carries that only
// the REST epics endpoint can spend.
func offsetPaginationNames(in ListInput) []string {
	var named []string
	if in.Page > 0 {
		named = append(named, "page")
	}
	if in.PerPage > 0 {
		named = append(named, "per_page")
	}
	return named
}

// The two directions order_by and sort accept, spelled the way the REST epics
// endpoint spells them and the way this action publishes them.
const (
	sortAscending  = "asc"
	sortDescending = "desc"
)

// epicOrderByFields maps the order_by vocabulary this action publishes onto
// the field half of a WorkItemSort value.
//
// The REST endpoint takes the ordering as two parameters and the Work Items
// query takes it as one enum, so the pair is translated here rather than at
// either call site.
var epicOrderByFields = map[string]string{
	"created_at": "CREATED",
	"updated_at": "UPDATED",
	"title":      "TITLE",
}

// validateListOrdering refuses an ordering value outside the published
// vocabulary before either API is asked for a page.
//
// Neither path diagnoses one on its own. The REST endpoint answers 400 naming
// a parameter, and the Work Items query answers HTTP 200 carrying a GraphQL
// coercion error, which the status-keyed hint on this handler never fires for.
func validateListOrdering(input ListInput) error {
	if input.OrderBy != "" {
		if _, ok := epicOrderByFields[input.OrderBy]; !ok {
			return fmt.Errorf("epicList: order_by must be created_at, updated_at or title, got %q", input.OrderBy)
		}
	}
	switch input.Sort {
	case "", sortAscending, sortDescending:
		return nil
	default:
		return fmt.Errorf("epicList: sort must be %s or %s, got %q", sortAscending, sortDescending, input.Sort)
	}
}

// workItemsSort renders the order_by and sort pair as the single WorkItemSort
// value the Work Items query takes.
//
// The vocabulary this action publishes for sort is the REST endpoint's (asc,
// desc), and WorkItemSort has neither member: forwarding it verbatim asked
// GitLab to coerce "desc" into an enum of CREATED_DESC, TITLE_ASC and the
// rest, so no value of sort was valid on both the schema and this path. An
// omitted half falls back to what the REST endpoint defaults to, created_at
// descending, so the two paths order a page the same way.
func workItemsSort(orderBy, sort string) *string {
	if orderBy == "" && sort == "" {
		return nil
	}
	field, ok := epicOrderByFields[orderBy]
	if !ok {
		field = epicOrderByFields["created_at"]
	}
	direction := "DESC"
	if sort == sortAscending {
		direction = "ASC"
	}
	value := field + "_" + direction
	return &value
}

// GetInput defines parameters for getting a single epic.
type GetInput struct {
	FullPath string `json:"full_path" jsonschema:"Full path of the group (e.g. my-group),required"`
	IID      int64  `json:"epic_iid" jsonschema:"Epic IID within the group,required"`

	Include []string `json:"include,omitempty" jsonschema:"Widgets to read beside the fields always returned, each under its name in features. A collection comes back as its first entries and says whether there are more. ai_session needs GitLab 19.7 or later, and an older one refuses the whole read over it"`
}

// epicFeatures are the features an epic has among the ones a read can name,
// by the widgets GitLab gives the type (ee/app/models/work_items/
// types_framework/system_defined/definitions/epic.rb, at v19.7.0-ee). That
// list has verification_status too, which is left out because it reads the
// requirement of the work item and an epic has none, so GitLab answers
// unverified for every epic (ee/app/models/work_items/widgets/
// verification_status.rb).
var epicFeatures = []string{
	"ai_session", "award_emoji", "current_user_todos", "custom_fields", "description",
	"notes", "notifications", "participants", "time_tracking",
}

// ReadOutput is a single epic with the widgets the read named.
type ReadOutput struct {
	Output
	Features *toolutil.WorkItemFeatures `json:"features,omitempty" jsonschema:"The widgets include named"`
}

// GetLinksInput defines parameters for listing child epics (REST).
type GetLinksInput struct {
	FullPath string `json:"full_path" jsonschema:"Full path of the group (e.g. my-group),required"`
	IID      int64  `json:"epic_iid" jsonschema:"Epic IID within the group,required"`
}

// CreateInput defines parameters for creating a new epic.
type CreateInput struct {
	FullPath     string  `json:"full_path" jsonschema:"Full path of the group (e.g. my-group),required"`
	Title        string  `json:"title" jsonschema:"Epic title,required"`
	Description  string  `json:"description,omitempty" jsonschema:"Epic description (Markdown supported)"`
	Confidential *bool   `json:"confidential,omitempty" jsonschema:"Whether the epic is confidential"`
	Color        string  `json:"color,omitempty" jsonschema:"Epic color (hex format, e.g. #FF0000)"`
	StartDate    string  `json:"start_date,omitempty" jsonschema:"Start date (YYYY-MM-DD)"`
	DueDate      string  `json:"due_date,omitempty" jsonschema:"Due date (YYYY-MM-DD)"`
	CreatedAt    string  `json:"created_at,omitempty" jsonschema:"Creation timestamp to record instead of now (ISO 8601, e.g. 2025-01-01T00:00:00Z, or a date read as midnight UTC). Honored for group owners and administrators only. A value that does not parse is refused"`
	CreateSource string  `json:"create_source,omitempty" jsonschema:"Free-text label recording what triggered the creation. Used by GitLab for tracking only and never shown on the epic"`
	AssigneeIDs  []int64 `json:"assignee_ids,omitempty" jsonschema:"Global IDs of assignees"`
	LabelIDs     []int64 `json:"label_ids,omitempty" jsonschema:"Global IDs of labels"`
	MilestoneID  *int64  `json:"milestone_id,omitempty" jsonschema:"Global ID of the milestone to assign to the epic"`
	// Making an epic a sub-epic is the Ultimate multi-level hierarchy
	// [ListInput.ParentIDs] cites.
	ParentID     *int64             `json:"parent_id,omitempty" tier:"ultimate" jsonschema:"Global ID of the parent epic, which makes this one a sub-epic in the same call"`
	LinkedItems  *CreateLinkedItems `json:"linked_items,omitempty" tier:"premium" jsonschema:"Epics to link to the new one, all with the same link type"`
	Weight       *int64             `json:"weight,omitempty" tier:"premium" jsonschema:"Weight of the epic"`
	HealthStatus string             `json:"health_status,omitempty" tier:"ultimate" jsonschema:"Health status (onTrack/needsAttention/atRisk)"`
	Status       string             `json:"status,omitempty" tier:"premium" jsonschema:"One of the five default statuses: TODO, IN_PROGRESS, DONE, WONT_DO or DUPLICATE. For a status the namespace defines, send status_name. When the namespace does not use the status or the user may not set it, GitLab gives the epic the default one with no error. Needs GitLab 19.7 or later"`
	StatusName   string             `json:"status_name,omitempty" tier:"premium" jsonschema:"Status by the name it has in the namespace, a custom one included, e.g. In progress. Matched whatever its case. Refused beside status. Needs GitLab 19.7 or later"`
	toolutil.WorkItemContentInputs
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the description carries. Pass true only after the user approves that. Only required when a line of the description begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// UpdateInput defines parameters for updating an existing epic.
//
// An Epic work item carries neither the ITERATION nor the CRM_CONTACTS widget,
// so the mutation refuses both and this action takes neither. GitLab 19.7
// lists the widgets of the type in
// ee/app/models/work_items/types_framework/system_defined/definitions/epic.rb.
// STATUS is among them: epics got it in 19.5 behind a flag that 19.7 turns on
// everywhere (work_item_status_for_epics).
type UpdateInput struct {
	FullPath    string  `json:"full_path" jsonschema:"Full path of the group (e.g. my-group),required"`
	IID         int64   `json:"epic_iid" jsonschema:"Epic IID within the group,required"`
	Title       string  `json:"title,omitempty" jsonschema:"Updated epic title"`
	Description *string `json:"description,omitempty" jsonschema:"Updated description (Markdown supported). Pass an empty string to remove the description. Omit the field to leave it untouched"`
	StateEvent  string  `json:"state_event,omitempty" jsonschema:"State event: CLOSE or REOPEN"`
	// Reparenting reaches the same hierarchy creating one does, so it carries
	// the tier [ListInput.ParentIDs] cites.
	ParentID       *int64  `json:"parent_id,omitempty" tier:"ultimate" jsonschema:"Global ID of the parent epic work item. Pass 0 to remove the parent. Omit the field to leave it untouched"`
	Color          string  `json:"color,omitempty" jsonschema:"Epic color (hex format)"`
	StartDate      *string `json:"start_date,omitempty" jsonschema:"Start date (YYYY-MM-DD). Pass an empty string to remove the start date. Omit the field to leave it untouched"`
	DueDate        *string `json:"due_date,omitempty" jsonschema:"Due date (YYYY-MM-DD). Pass an empty string to remove the due date. Omit the field to leave it untouched"`
	AddLabelIDs    []int64 `json:"add_label_ids,omitempty" jsonschema:"Global IDs of labels to add"`
	RemoveLabelIDs []int64 `json:"remove_label_ids,omitempty" jsonschema:"Global IDs of labels to remove"`
	AssigneeIDs    []int64 `json:"assignee_ids,omitempty" jsonschema:"Global IDs of assignees (empty array to remove all). An ID of 0 or below is refused"`
	MilestoneID    *int64  `json:"milestone_id,omitempty" jsonschema:"Global ID of the milestone to assign to the epic. Pass 0 to remove the epic from its milestone. Omit the field to leave it untouched"`
	// Weight tells null from absence, which a pointer cannot: null removes
	// the weight, 0 is a weight of its own (issue 1390).
	Weight       toolutil.Nullable[int64] `json:"weight,omitzero" tier:"premium" jsonschema:"Weight of the epic, 0 or higher. 0 is a weight of its own. Pass null to remove the weight. Omit the field to leave it untouched"`
	HealthStatus *string                  `json:"health_status,omitempty" tier:"ultimate" jsonschema:"Health status: onTrack, needsAttention or atRisk. Omit the field to leave it untouched, and send clear_health_status true to remove it"`
	// ClearHealthStatus removes the health status, which "" cannot: the
	// served enum takes non-empty strings only (issue 1508).
	ClearHealthStatus bool   `json:"clear_health_status,omitempty" tier:"ultimate" jsonschema:"Set true to remove the health status. Refused beside health_status"`
	Status            string `json:"status,omitempty" tier:"premium" jsonschema:"One of the five default statuses: TODO, IN_PROGRESS, DONE, WONT_DO or DUPLICATE. For a status the namespace defines, send status_name. When the namespace does not use the status or the user may not set it, GitLab leaves the epic's status as it was with no error. Needs GitLab 19.7 or later"`
	StatusName        string `json:"status_name,omitempty" tier:"premium" jsonschema:"Status by the name it has in the namespace, a custom one included, e.g. In progress. Matched whatever its case. Refused beside status. Needs GitLab 19.7 or later"`
	LockVersion       *int64 `json:"lock_version,omitempty" jsonschema:"The lock_version group.epic_get returned, 0 included. A change of the title or description is refused when either changed after that read. Omit the field to skip the check. Needs GitLab 19.7 or later, and an older instance refuses the update that carries it"`
	Confidential      *bool  `json:"confidential,omitempty" jsonschema:"Whether the epic is confidential. Ignored without an error when the token's user may not edit the item's metadata"`
	toolutil.WorkItemContentInputs
	toolutil.WorkItemActivityInputs
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms taking the epic out of its parent epic when parent_id is 0, and removing every current assignee when assignee_ids is []. Also confirms running the quick actions the description carries. Pass true only after the user approves that. Required when one of those fields removes something, or when a line of the description begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteInput defines parameters for deleting an epic.
type DeleteInput struct {
	FullPath string `json:"full_path" jsonschema:"Full path of the group (e.g. my-group),required"`
	IID      int64  `json:"epic_iid" jsonschema:"Epic IID within the group,required"`
}

// Output represents a single epic (backed by a Work Item of type Epic, or by
// the REST epic for the list and child-epic links endpoints). Per the 1:1 audit
// policy it carries the union of what each source exposes; fields absent on a
// given source stay at their zero value.
//
// There is no iteration_id. It was always null: an Epic work item does not
// carry the ITERATION widget (see [UpdateInput]), and it is not a field of the
// REST epic. status is no field of the REST epic either, so only the Work
// Items reads fill it. There is no user_notes_count and no
// url either: gl.Epic declares both, and GitLab's OpenAPI record, its
// doc/api/epics.md example bodies and a live gitlab.com response agree that no
// epic endpoint sends either one.
//
// There is no subscribed and no reference for the reason [epicAPI] records: the
// entity renders each one only under an option no route this package calls
// passes.
type Output struct {
	toolutil.HintableOutput
	ID           int64                          `json:"id"`
	IID          int64                          `json:"iid"`
	Type         string                         `json:"type"`
	State        string                         `json:"state"`
	Title        string                         `json:"title"`
	Description  string                         `json:"description,omitempty"`
	WebURL       string                         `json:"web_url,omitempty"`
	WebEditURL   string                         `json:"web_edit_url,omitempty"`
	GroupID      int64                          `json:"group_id,omitempty"`
	ParentID     int64                          `json:"parent_id,omitempty"`
	WorkItemID   int64                          `json:"work_item_id,omitempty"`
	Author       *BasicUserOutput               `json:"author,omitempty"`
	Assignees    []*BasicUserOutput             `json:"assignees,omitempty"`
	Labels       []string                       `json:"labels,omitempty"`
	LabelDetails []*toolutil.LabelDetailsOutput `json:"label_details,omitempty"`
	LinkedItems  []LinkedItem                   `json:"linked_items,omitempty" tier:"premium"`
	Children     []ChildItem                    `json:"children,omitempty"`
	Confidential bool                           `json:"confidential,omitempty"`
	LockVersion  *int64                         `json:"lock_version,omitempty" jsonschema:"Version GitLab raises each time the epic's work item is updated, 0 included as a valid version. Sent only by the Work Items reads (get, create, update, and a list a Work Items filter routes there), since the REST epics endpoint a list otherwise uses does not send it"`
	Color        string                         `json:"color,omitempty"`
	TextColor    string                         `json:"text_color,omitempty"`

	StartDate                    string `json:"start_date,omitempty"`
	StartDateIsFixed             bool   `json:"start_date_is_fixed,omitempty"`
	StartDateFixed               string `json:"start_date_fixed,omitempty"`
	StartDateFromMilestones      string `json:"start_date_from_milestones,omitempty"`
	StartDateFromInheritedSource string `json:"start_date_from_inherited_source,omitempty"`
	DueDate                      string `json:"due_date,omitempty"`
	DueDateIsFixed               bool   `json:"due_date_is_fixed,omitempty"`
	DueDateFixed                 string `json:"due_date_fixed,omitempty"`
	DueDateFromMilestones        string `json:"due_date_from_milestones,omitempty"`
	DueDateFromInheritedSource   string `json:"due_date_from_inherited_source,omitempty"`
	EndDate                      string `json:"end_date,omitempty"`

	Status       string                     `json:"status,omitempty" tier:"premium" jsonschema:"Name of the epic's status, a custom one included. Sent only by the Work Items reads, as lock_version is, and from GitLab 19.7"`
	HealthStatus string                     `json:"health_status,omitempty" tier:"ultimate"`
	Weight       *int64                     `json:"weight,omitempty" tier:"premium"`
	MilestoneID  *int64                     `json:"milestone_id,omitempty"`
	Upvotes      int64                      `json:"upvotes,omitempty"`
	Downvotes    int64                      `json:"downvotes,omitempty"`
	References   *toolutil.ReferencesOutput `json:"references,omitempty"`
	Imported     bool                       `json:"imported,omitempty"`
	ImportedFrom string                     `json:"imported_from,omitempty"`
	Links        *ResourceLinksOutput       `json:"_links,omitempty"`
	ParentIID    int64                      `json:"parent_iid,omitempty"`
	ParentPath   string                     `json:"parent_path,omitempty"`
	CreatedAt    string                     `json:"created_at,omitempty"`
	UpdatedAt    string                     `json:"updated_at,omitempty"`
	ClosedAt     string                     `json:"closed_at,omitempty"`
}

// ListOutput holds a page of epics plus the pagination block of whichever API
// answered.
//
// The two blocks are mutually exclusive and both are omitted when empty, so
// the one a response carries is what tells a caller which path served it: the
// REST epics endpoint pages by number and reports X-Next-Page, while the Work
// Items query pages by cursor and reports pageInfo. Publishing one shape for
// both would mean answering a full REST page with has_next_page false, which
// is how a caller stops paging one item short of the rest of the list.
type ListOutput struct {
	toolutil.HintableOutput
	Epics            []Output                          `json:"epics"`
	Pagination       *toolutil.GraphQLPaginationOutput `json:"pagination,omitempty"`
	OffsetPagination *toolutil.PaginationOutput        `json:"offset_pagination,omitempty"`
}

// LinksOutput holds child epics of a parent epic (REST-backed).
type LinksOutput struct {
	toolutil.HintableOutput
	ChildEpics []LinksItem `json:"child_epics"`
}

// LinksItem is the child-epic output for the GetLinks REST endpoint. Per the
// 1:1 audit policy it surfaces the whole REST epic: every field of gl.Epic
// GitLab sends, plus the twelve it sends that gl.Epic does not declare
// (see [epicAPI]). The author is a full nested object.
//
// user_notes_count, url, subscribed and reference are absent for the reasons
// [Output] and [epicAPI] record.
//
// There is no label_details either, and unlike the four above that is this
// endpoint rather than the entity: ee/lib/api/epic_links.rb declares GET
// /groups/:id/-/epics/:epic_iid/epics with id and epic_iid alone and presents
// the entity with no options, so the labels array is always titles here.
// with_labels_details belongs to the list endpoint, which fills [Output]'s
// label_details; the dual-shape decoder stays because that path needs it.
type LinksItem struct {
	ID           int64            `json:"id"`
	IID          int64            `json:"iid"`
	GroupID      int64            `json:"group_id,omitempty"`
	ParentID     int64            `json:"parent_id,omitempty"`
	ParentIID    int64            `json:"parent_iid,omitempty"`
	WorkItemID   int64            `json:"work_item_id,omitempty"`
	Title        string           `json:"title"`
	Description  string           `json:"description,omitempty"`
	State        string           `json:"state"`
	WebURL       string           `json:"web_url,omitempty"`
	WebEditURL   string           `json:"web_edit_url,omitempty"`
	Author       *BasicUserOutput `json:"author,omitempty"`
	Labels       []string         `json:"labels,omitempty"`
	Confidential bool             `json:"confidential,omitempty"`
	Color        string           `json:"color,omitempty"`
	TextColor    string           `json:"text_color,omitempty"`

	StartDate                    string `json:"start_date,omitempty"`
	StartDateIsFixed             bool   `json:"start_date_is_fixed,omitempty"`
	StartDateFixed               string `json:"start_date_fixed,omitempty"`
	StartDateFromMilestones      string `json:"start_date_from_milestones,omitempty"`
	StartDateFromInheritedSource string `json:"start_date_from_inherited_source,omitempty"`
	DueDate                      string `json:"due_date,omitempty"`
	DueDateIsFixed               bool   `json:"due_date_is_fixed,omitempty"`
	DueDateFixed                 string `json:"due_date_fixed,omitempty"`
	DueDateFromMilestones        string `json:"due_date_from_milestones,omitempty"`
	DueDateFromInheritedSource   string `json:"due_date_from_inherited_source,omitempty"`
	EndDate                      string `json:"end_date,omitempty"`

	Upvotes      int64                      `json:"upvotes,omitempty"`
	Downvotes    int64                      `json:"downvotes,omitempty"`
	References   *toolutil.ReferencesOutput `json:"references,omitempty"`
	Imported     bool                       `json:"imported,omitempty"`
	ImportedFrom string                     `json:"imported_from,omitempty"`
	Links        *ResourceLinksOutput       `json:"_links,omitempty"`
	CreatedAt    string                     `json:"created_at,omitempty"`
	UpdatedAt    string                     `json:"updated_at,omitempty"`
	ClosedAt     string                     `json:"closed_at,omitempty"`
}

// toOutput converts a GitLab Work Item to the epic Output format.
//
// work_item_id repeats the id here on purpose: on this path the identifier
// GitLab hands back is the work item's, so the key the REST path fills from a
// field of its own carries the same value rather than nothing.
func toOutput(wi *gl.WorkItem) Output {
	out := Output{
		ID:           wi.ID,
		IID:          wi.IID,
		WorkItemID:   wi.ID,
		Type:         wi.Type,
		State:        wi.State,
		Title:        wi.Title,
		Description:  wi.Description,
		WebURL:       wi.WebURL,
		Confidential: wi.Confidential,
		LockVersion:  wi.LockVersion,
		Weight:       wi.Weight,
		MilestoneID:  wi.MilestoneID,
	}
	out.Author = basicUserFromUser(wi.Author)
	out.Assignees = basicUsersFromUsers(wi.Assignees)
	// The work item query fetches each label whole, so label_details costs
	// nothing here: the names alone were the discarded half of what arrived.
	for _, l := range wi.Labels {
		out.Labels = append(out.Labels, l.Name)
		out.LabelDetails = append(out.LabelDetails, &toolutil.LabelDetailsOutput{
			ID: l.ID, Name: l.Name, Color: l.Color,
			Description: l.Description, DescriptionHTML: l.DescriptionHTML, TextColor: l.TextColor,
		})
	}
	for _, li := range wi.LinkedItems {
		out.LinkedItems = append(out.LinkedItems, LinkedItem{
			IID:      li.IID,
			LinkType: li.LinkType,
			Path:     li.NamespacePath,
		})
	}
	for _, child := range wi.Children {
		out.Children = append(out.Children, ChildItem{IID: child.IID, Path: child.NamespacePath})
	}
	if wi.Color != nil {
		out.Color = *wi.Color
	}
	if wi.HealthStatus != nil {
		out.HealthStatus = *wi.HealthStatus
	}
	if wi.Status != nil {
		out.Status = *wi.Status
	}
	if wi.Parent != nil {
		out.ParentIID = wi.Parent.IID
		out.ParentPath = wi.Parent.NamespacePath
	}
	if wi.StartDate != nil {
		out.StartDate = time.Time(*wi.StartDate).Format(time.DateOnly)
	}
	if wi.DueDate != nil {
		out.DueDate = time.Time(*wi.DueDate).Format(time.DateOnly)
	}
	if wi.CreatedAt != nil {
		out.CreatedAt = wi.CreatedAt.Format(time.RFC3339)
	}
	if wi.UpdatedAt != nil {
		out.UpdatedAt = wi.UpdatedAt.Format(time.RFC3339)
	}
	if wi.ClosedAt != nil {
		out.ClosedAt = wi.ClosedAt.Format(time.RFC3339)
	}
	return out
}

// formatISODate renders an optional gl.ISOTime as YYYY-MM-DD, or "" when nil.
func formatISODate(t *gl.ISOTime) string {
	if t == nil {
		return ""
	}
	return time.Time(*t).Format(time.DateOnly)
}

// toLinkItem converts a raw-fetched REST epic to the LinksItem format.
//
// It and [epicToOutput] take [epicAPI] rather than gl.Epic, and that is also
// what keeps the 1:1 struct audit (cmd/audit_1to1 -scope=structs) from pairing
// either output with gl.Epic, since the audit pairs a converter's result with
// the client-go struct it takes. Whoever makes a converter take *gl.Epic again
// will see that audit report findings this package has already answered, and
// should declare them in its tables with the evidence recorded here rather
// than change either output:
//
//   - missing from both outputs: user_notes_count and url, which gl.Epic
//     declares and no epic endpoint sends ([Output]). Those are
//     docOmittedFields entries, and the only two such a pairing raises.
//   - extra on LinksItem: the twelve fields [epicAPI] adds to gl.Epic, which
//     GitLab sends and gl.Epic does not declare. Those are docAddedFields
//     entries; [Output]'s are already answered by the whole-type entry its
//     GraphQL pairing needs.
//
// subscribed, reference and label_details need nothing: gl.Epic declares none
// of the three, so a gl.Epic pairing raises no finding for them. Why an output
// here leaves them out is recorded on [epicAPI], [Output] and [LinksItem].
//
// The tables carry none of the findings above today on purpose. A declaration that answers
// no finding is reported as stale, so one kept for a pairing that does not
// exist is the state that rule forbids, and this comment is where the decision
// waits instead.
func toLinkItem(e *epicAPI) LinksItem {
	item := LinksItem{
		ID:           e.ID,
		IID:          e.IID,
		GroupID:      e.GroupID,
		ParentID:     e.ParentID,
		ParentIID:    e.ParentIID,
		WorkItemID:   e.WorkItemID,
		Title:        e.Title,
		Description:  e.Description,
		State:        e.State,
		WebURL:       e.WebURL,
		WebEditURL:   e.WebEditURL,
		Author:       basicUserFromEpicAuthor(e.Author),
		Labels:       e.Labels.Names,
		Confidential: e.Confidential,
		Color:        e.Color,
		TextColor:    e.TextColor,
		References:   e.References,
		Imported:     e.Imported,
		ImportedFrom: e.ImportedFrom,
		Links:        e.Links,
		Upvotes:      e.Upvotes,
		Downvotes:    e.Downvotes,
		CreatedAt:    toolutil.FormatTimePtr(e.CreatedAt),
		UpdatedAt:    toolutil.FormatTimePtr(e.UpdatedAt),
		ClosedAt:     toolutil.FormatTimePtr(e.ClosedAt),
	}
	applyLinkItemDates(&item, e)
	return item
}

// applyLinkItemDates copies the ten date fields of a REST epic, keeping
// [toLinkItem] to one screen.
func applyLinkItemDates(item *LinksItem, e *epicAPI) {
	item.StartDate = formatISODate(e.StartDate)
	item.StartDateIsFixed = e.StartDateIsFixed
	item.StartDateFixed = formatISODate(e.StartDateFixed)
	item.StartDateFromMilestones = formatISODate(e.StartDateFromMilestones)
	item.StartDateFromInheritedSource = formatISODate(e.StartDateFromInheritedSource)
	item.DueDate = formatISODate(e.DueDate)
	item.DueDateIsFixed = e.DueDateIsFixed
	item.DueDateFixed = formatISODate(e.DueDateFixed)
	item.DueDateFromMilestones = formatISODate(e.DueDateFromMilestones)
	item.DueDateFromInheritedSource = formatISODate(e.DueDateFromInheritedSource)
	item.EndDate = formatISODate(e.EndDate)
}

// epicToOutput converts a raw-fetched REST epic to the epic Output format.
//
// parent_iid comes from GitLab's own field, never from ParentID: the response
// carries the two as different numbers, and filling the internal ID from the
// global one published a parent a caller could feed back to epic_get and reach
// the wrong epic. gl.Epic declares only ParentID, which is why the raw fetch
// exists.
func epicToOutput(e *epicAPI) Output {
	out := Output{
		ID:           e.ID,
		IID:          e.IID,
		Type:         "Epic",
		State:        e.State,
		Title:        e.Title,
		Description:  e.Description,
		WebURL:       e.WebURL,
		WebEditURL:   e.WebEditURL,
		GroupID:      e.GroupID,
		ParentID:     e.ParentID,
		ParentIID:    e.ParentIID,
		WorkItemID:   e.WorkItemID,
		Author:       basicUserFromEpicAuthor(e.Author),
		Labels:       e.Labels.Names,
		LabelDetails: e.Labels.Details,
		Confidential: e.Confidential,
		Color:        e.Color,
		TextColor:    e.TextColor,
		References:   e.References,
		Imported:     e.Imported,
		ImportedFrom: e.ImportedFrom,
		Links:        e.Links,
		Upvotes:      e.Upvotes,
		Downvotes:    e.Downvotes,
		CreatedAt:    toolutil.FormatTimePtr(e.CreatedAt),
		UpdatedAt:    toolutil.FormatTimePtr(e.UpdatedAt),
		ClosedAt:     toolutil.FormatTimePtr(e.ClosedAt),
	}
	applyOutputDates(&out, e)
	return out
}

// applyOutputDates copies the eleven date fields of a REST epic, keeping
// [epicToOutput] to one screen.
func applyOutputDates(out *Output, e *epicAPI) {
	out.StartDate = formatISODate(e.StartDate)
	out.StartDateIsFixed = e.StartDateIsFixed
	out.StartDateFixed = formatISODate(e.StartDateFixed)
	out.StartDateFromMilestones = formatISODate(e.StartDateFromMilestones)
	out.StartDateFromInheritedSource = formatISODate(e.StartDateFromInheritedSource)
	out.DueDate = formatISODate(e.DueDate)
	out.DueDateIsFixed = e.DueDateIsFixed
	out.DueDateFixed = formatISODate(e.DueDateFixed)
	out.DueDateFromMilestones = formatISODate(e.DueDateFromMilestones)
	out.DueDateFromInheritedSource = formatISODate(e.DueDateFromInheritedSource)
	out.EndDate = formatISODate(e.EndDate)
}

// epicListOptions is the query of a REST epic listing: what client-go's
// ListGroupEpicsOptions writes, and the author_username, confidential and not
// filters ee/lib/api/epics.rb declares on the same route, which the struct
// does not model. The query encoder flattens the embedded struct, so they are
// one query.
type epicListOptions struct {
	gl.ListGroupEpicsOptions
	AuthorUsername    *string          `url:"author_username,omitempty" json:"author_username,omitempty"`
	Confidential      *bool            `url:"confidential,omitempty" json:"confidential,omitempty"`
	NotAuthorID       *int64           `url:"not[author_id],omitempty" json:"not[author_id],omitempty"`
	NotAuthorUsername *string          `url:"not[author_username],omitempty" json:"not[author_username],omitempty"`
	NotLabels         *gl.LabelOptions `url:"not[labels],omitempty" json:"not[labels],omitempty"`
}

// buildEpicListOptions maps a ListInput onto the REST listing's query,
// setting only the filter, ordering, date, and pagination parameters the
// caller supplied, and refusing a date filter it cannot read.
func buildEpicListOptions(input ListInput) (*epicListOptions, error) {
	perPage := int64(20)
	if input.First != nil && *input.First > 0 && *input.First <= toolutil.GraphQLMaxFirst {
		perPage = int64(*input.First)
	}
	opts := &epicListOptions{PerPage: perPage}
	if input.State != "" {
		opts.State = &input.State
	}
	if input.Search != "" {
		opts.Search = &input.Search
	}
	if input.AuthorID != nil {
		opts.AuthorID = input.AuthorID
	}
	if input.AuthorUsername != "" {
		opts.AuthorUsername = &input.AuthorUsername
	}
	if input.Confidential != nil {
		opts.Confidential = input.Confidential
	}
	opts.NotAuthorID = input.NotAuthorID
	// A list of several authors goes to the Work Items query instead, see
	// namesWorkItemsAttribute.
	for _, username := range input.NotAuthorUsername {
		opts.NotAuthorUsername = &username
	}
	if len(input.NotLabelName) > 0 {
		opts.NotLabels = new(gl.LabelOptions(input.NotLabelName))
	}
	if len(input.LabelName) > 0 {
		labels := gl.LabelOptions(input.LabelName)
		opts.Labels = &labels
	}
	if input.MyReactionEmoji != "" {
		opts.MyReactionEmoji = &input.MyReactionEmoji
	}
	if input.OrderBy != "" {
		opts.OrderBy = &input.OrderBy
	}
	if input.Sort != "" {
		opts.Sort = &input.Sort
	}
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: input.CreatedAfter, Dest: &opts.CreatedAfter},
		toolutil.TimeInput{Field: "created_before", Value: input.CreatedBefore, Dest: &opts.CreatedBefore},
		toolutil.TimeInput{Field: "updated_after", Value: input.UpdatedAfter, Dest: &opts.UpdatedAfter},
		toolutil.TimeInput{Field: "updated_before", Value: input.UpdatedBefore, Dest: &opts.UpdatedBefore},
	); err != nil {
		return nil, err
	}
	if input.WithLabelsDetails != nil {
		opts.WithLabelDetails = input.WithLabelsDetails
	}
	if input.IncludeAncestors != nil {
		opts.IncludeAncestorGroups = input.IncludeAncestors
	}
	if input.IncludeDescendants != nil {
		opts.IncludeDescendantGroups = input.IncludeDescendants
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	return opts, nil
}

// List retrieves epics for a group using the Work Items API with type filter.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.FullPath == "" {
		return ListOutput{}, errors.New("epicList: full_path is required. Use group.list to find the group path first")
	}
	if err := validateListOrdering(input); err != nil {
		return ListOutput{}, err
	}
	if err := validateListPagination(input); err != nil {
		return ListOutput{}, err
	}
	if err := validateNegatedAuthor(input); err != nil {
		return ListOutput{}, err
	}
	if usesWorkItemsPath(input) {
		return listWithWorkItems(ctx, client, input)
	}

	opts, err := buildEpicListOptions(input)
	if err != nil {
		return ListOutput{}, fmt.Errorf("epicList: %w", err)
	}
	items, resp, err := rawListEpics(ctx, client, epicsListPath(input.FullPath), opts)
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("epicList", err, http.StatusNotFound,
			errHintEpicListPath)
	}
	out := make([]Output, 0, len(items))
	for _, epic := range items {
		out = append(out, epicToOutput(epic))
	}
	offset := toolutil.PaginationFromResponse(resp)
	return ListOutput{Epics: out, OffsetPagination: &offset}, nil
}

func listWithWorkItems(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	// The direction is resolved by the shared helper rather than here, so a
	// backward request is answered the way every other cursor-paged domain
	// answers one, with exactly one of first and last reaching GitLab.
	cursor, err := input.Resolve()
	if err != nil {
		return ListOutput{}, fmt.Errorf("epicList: %w", err)
	}

	opts, err := buildWorkItemsListOptions(input, cursor)
	if err != nil {
		return ListOutput{}, fmt.Errorf("epicList: %w", err)
	}
	filters, err := workItemsFilterOption(input)
	if err != nil {
		return ListOutput{}, fmt.Errorf("epicList: %w", err)
	}
	items, resp, err := client.GL().WorkItems.ListWorkItems(input.FullPath, opts, gl.WithContext(ctx), filters)
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("epicList", err, http.StatusNotFound,
			errHintEpicListPath)
	}
	out := make([]Output, 0, len(items))
	for _, wi := range items {
		out = append(out, toOutput(wi))
	}
	return ListOutput{Epics: out, Pagination: cursorPagination(resp)}, nil
}

// cursorPagination reads the cursor metadata client-go hangs off the work
// items listing's response, or nil when there is none. client-go sets it on
// every list it answers, so the guard is for an answer that reaches here
// without it rather than for one that does today.
func cursorPagination(resp *gl.Response) *toolutil.GraphQLPaginationOutput {
	if resp == nil || resp.PageInfo == nil {
		return nil
	}
	return &toolutil.GraphQLPaginationOutput{
		HasNextPage:     resp.PageInfo.HasNextPage,
		HasPreviousPage: resp.PageInfo.HasPreviousPage,
		EndCursor:       resp.PageInfo.EndCursor,
		StartCursor:     resp.PageInfo.StartCursor,
	}
}

// buildWorkItemsListOptions maps a ListInput onto the Work Items query
// options, splitting the assignment across helpers so no single one carries
// the whole filter set, and refusing a date filter it cannot read.
func buildWorkItemsListOptions(input ListInput, cursor toolutil.GraphQLCursor) (*gl.ListWorkItemsOptions, error) {
	opts := &gl.ListWorkItemsOptions{
		Types: []string{"EPIC"},
		// As of client-go v2.49.0, ListWorkItems returns only CE fields by
		// default; EE fields are omitted unless requested via ReturnedFields.
		// Epics are Premium/Ultimate and the output maps EE fields (weight,
		// color, health_status, status), so opt into them explicitly or they
		// silently come back empty. iteration is deliberately not asked for:
		// an Epic does not carry that widget, see [UpdateInput].
		ReturnedFields: append(append([]string(nil), gl.WorkItemDefaultListFields()...),
			"color", "healthStatus", "status", "weight"),
	}
	applyWorkItemsCursor(opts, cursor)
	applyWorkItemsTextFilters(opts, input)
	applyWorkItemsIdentityFilters(opts, input)
	applyWorkItemsAttributeFilters(opts, input)
	if err := applyWorkItemsTimeFilters(opts, input); err != nil {
		return nil, err
	}
	return opts, nil
}

// workItemsFilterOption is the request option that sends the filters
// client-go's ListWorkItemsOptions has no field for, nil when the caller gave
// none of them.
func workItemsFilterOption(input ListInput) (gl.RequestOptionFunc, error) {
	if err := toolutil.CheckWorkItemStatus(input.Status, input.StatusName); err != nil {
		return nil, err
	}
	filters, err := input.Params(map[string]string{
		"closed_after": input.ClosedAfter, "closed_before": input.ClosedBefore,
		"created_after": input.CreatedAfter, "created_before": input.CreatedBefore,
		"due_after": input.DueAfter, "due_before": input.DueBefore,
		"updated_after": input.UpdatedAfter, "updated_before": input.UpdatedBefore,
	})
	if err != nil {
		return nil, err
	}
	filters["status[id]"] = toolutil.WorkItemStatusGID(input.Status)
	filters["status[name]"] = input.StatusName
	parents := toolutil.WorkItemParentFilters{
		ParentIDs:                  input.ParentIDs,
		NotParentIDs:               input.NotParentIDs,
		ParentWildcardID:           input.ParentWildcardID,
		IncludeDescendantWorkItems: input.IncludeDescendantWorkItems,
	}
	err = parents.AddTo(filters)
	if err != nil {
		return nil, err
	}
	return toolutil.SendWorkItemFilters(filters), nil
}

// applyWorkItemsCursor puts the resolved page request on the options.
func applyWorkItemsCursor(opts *gl.ListWorkItemsOptions, cursor toolutil.GraphQLCursor) {
	if cursor.First != nil {
		opts.First = new(int64(*cursor.First))
	}
	if cursor.Last != nil {
		opts.Last = new(int64(*cursor.Last))
	}
	if cursor.After != "" {
		opts.After = &cursor.After
	}
	if cursor.Before != "" {
		opts.Before = &cursor.Before
	}
}

// applyWorkItemsTextFilters copies the free-text and label filters.
func applyWorkItemsTextFilters(opts *gl.ListWorkItemsOptions, input ListInput) {
	if input.State != "" {
		opts.State = &input.State
	}
	if input.Search != "" {
		opts.Search = &input.Search
	}
	if len(input.In) > 0 {
		opts.In = input.In
	}
	if input.AuthorUsername != "" {
		opts.AuthorUsername = &input.AuthorUsername
	}
	if input.MyReactionEmoji != "" {
		opts.MyReactionEmoji = &input.MyReactionEmoji
	}
	if len(input.LabelName) > 0 {
		opts.LabelName = input.LabelName
	}
	if input.Confidential != nil {
		opts.Confidential = input.Confidential
	}
}

// applyWorkItemsIdentityFilters copies the filters that name epics or people
// outright rather than describing them.
func applyWorkItemsIdentityFilters(opts *gl.ListWorkItemsOptions, input ListInput) {
	if len(input.AssigneeUsernames) > 0 {
		opts.AssigneeUsernames = input.AssigneeUsernames
	}
	if input.AssigneeWildcardID != "" {
		opts.AssigneeWildcardID = &input.AssigneeWildcardID
	}
	if len(input.IIDs) > 0 {
		opts.IIDs = input.IIDs
	}
	if len(input.IDs) > 0 {
		opts.IDs = input.IDs
	}
	if len(input.ParentIDs) > 0 {
		opts.ParentIDs = input.ParentIDs
	}
}

// applyWorkItemsAttributeFilters copies the filters keyed on an epic's own
// attributes, plus ordering and the ancestry scope.
func applyWorkItemsAttributeFilters(opts *gl.ListWorkItemsOptions, input ListInput) {
	if len(input.MilestoneTitle) > 0 {
		opts.MilestoneTitle = input.MilestoneTitle
	}
	if input.MilestoneWildcardID != "" {
		opts.MilestoneWildcardID = &input.MilestoneWildcardID
	}
	if input.HealthStatusFilter != "" {
		opts.HealthStatusFilter = &input.HealthStatusFilter
	}
	if input.Weight != "" {
		opts.Weight = &input.Weight
	}
	if input.WeightWildcardID != "" {
		opts.WeightWildcardID = &input.WeightWildcardID
	}
	if input.Subscribed != "" {
		opts.Subscribed = &input.Subscribed
	}
	opts.Sort = workItemsSort(input.OrderBy, input.Sort)
	if input.IncludeAncestors != nil {
		opts.IncludeAncestors = input.IncludeAncestors
	}
	if input.IncludeDescendants != nil {
		opts.IncludeDescendants = input.IncludeDescendants
	}
}

// applyWorkItemsTimeFilters copies the four date ranges, refusing the call on
// the first value it cannot read.
//
// The created and updated pairs are here rather than only on the REST path
// because a caller combining one of them with a Work-Items-only filter reaches
// this query, and until they were wired the date half of such a request was
// dropped without a word.
func applyWorkItemsTimeFilters(opts *gl.ListWorkItemsOptions, input ListInput) error {
	return toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: input.CreatedAfter, Dest: &opts.CreatedAfter},
		toolutil.TimeInput{Field: "created_before", Value: input.CreatedBefore, Dest: &opts.CreatedBefore},
		toolutil.TimeInput{Field: "updated_after", Value: input.UpdatedAfter, Dest: &opts.UpdatedAfter},
		toolutil.TimeInput{Field: "updated_before", Value: input.UpdatedBefore, Dest: &opts.UpdatedBefore},
		toolutil.TimeInput{Field: "closed_after", Value: input.ClosedAfter, Dest: &opts.ClosedAfter},
		toolutil.TimeInput{Field: "closed_before", Value: input.ClosedBefore, Dest: &opts.ClosedBefore},
		toolutil.TimeInput{Field: "due_after", Value: input.DueAfter, Dest: &opts.DueAfter},
		toolutil.TimeInput{Field: "due_before", Value: input.DueBefore, Dest: &opts.DueBefore},
	)
}

// Get retrieves a single epic by its IID using the Work Items API.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (ReadOutput, error) {
	if err := ctx.Err(); err != nil {
		return ReadOutput{}, err
	}
	if input.FullPath == "" {
		return ReadOutput{}, errors.New("epicGet: full_path is required. Use group.list to find the group path first")
	}
	if input.IID <= 0 {
		return ReadOutput{}, toolutil.ErrRequiredInt64("epicGet", "epic_iid")
	}
	ctx, included, err := toolutil.IncludeWorkItemFeatures(ctx, input.Include, epicFeatures)
	if err != nil {
		return ReadOutput{}, fmt.Errorf("epicGet: %w", err)
	}
	wi, _, err := client.GL().WorkItems.GetWorkItem(input.FullPath, input.IID, gl.WithContext(ctx), toolutil.SendWorkItemInclude(client, included))
	if err != nil {
		if hint := included.Hint(err); hint != "" {
			return ReadOutput{}, toolutil.WrapErrWithHint("epicGet", err, hint)
		}
		return ReadOutput{}, toolutil.WrapErrWithStatusHint("epicGet", err, http.StatusNotFound,
			"verify iid with group.epic_list; full_path must be the group path (e.g. group/subgroup) where the epic lives")
	}
	features, err := included.Features()
	if err != nil {
		return ReadOutput{}, toolutil.WrapErr("epicGet", err)
	}
	return ReadOutput{Output: toOutput(wi), Features: features}, nil
}

// GetLinks retrieves all child epics of a parent epic.
// This handler uses the REST API because client-go v2 does not yet expose
// a GraphQL query for work item children.
func GetLinks(ctx context.Context, client *gitlabclient.Client, input GetLinksInput) (LinksOutput, error) {
	if err := ctx.Err(); err != nil {
		return LinksOutput{}, err
	}
	if input.FullPath == "" {
		return LinksOutput{}, errors.New("epicGetLinks: full_path is required. Use group.list to find the group path first")
	}
	if input.IID <= 0 {
		return LinksOutput{}, toolutil.ErrRequiredInt64("epicGetLinks", "epic_iid")
	}
	epics, _, err := rawListEpics(ctx, client, epicChildrenPath(input.FullPath, input.IID), nil)
	if err != nil {
		return LinksOutput{}, toolutil.WrapErrWithStatusHint("epicGetLinks", err, http.StatusNotFound,
			"verify iid with group.epic_list; child epics are returned only when the parent epic exists in the given group")
	}
	out := make([]LinksItem, len(epics))
	for i, e := range epics {
		out[i] = toLinkItem(e)
	}
	return LinksOutput{ChildEpics: out}, nil
}

// Create creates a new epic using the Work Items API with the Epic type.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.FullPath == "" {
		return Output{}, errors.New("epicCreate: full_path is required. Use group.list to find the group path first")
	}
	if input.Title == "" {
		return Output{}, errors.New("epicCreate: title is required")
	}
	opts, err := buildCreateOptions(input)
	if err != nil {
		return Output{}, fmt.Errorf("epicCreate: %w", err)
	}
	widgets, err := createWidgetOption(input)
	if err != nil {
		return Output{}, fmt.Errorf("epicCreate: %w", err)
	}
	if askErr := toolutil.ConfirmQuickActions(ctx, "epicCreate", input.Description); askErr != nil {
		return Output{}, askErr
	}
	wi, resp, err := client.GL().WorkItems.CreateWorkItem(input.FullPath, gl.WorkItemTypeEpic, opts, gl.WithContext(ctx),
		toolutil.WorkItemStatusNameOption(input.StatusName), widgets)
	if err != nil {
		// A creation GitLab ran and answered without the epic, null with no
		// error or nulled by its non-null type, which client-go reports as an
		// empty response and as a failed mutation, is one a fine-grained
		// session is told probably committed (issue 1103): GitLab declares
		// WorkItem at the project boundary only, so an epic resolves none for
		// such a token and is answered null after it exists.
		return Output{}, toolutil.UnconfirmedWrite(client, resp, "epicCreate", "epic", err,
			mutationRefusal("epicCreate", err,
				"creating an epic requires the Planner role, or Reporter or higher, in the group; epics require GitLab Premium or Ultimate"))
	}
	return toOutput(wi), nil
}

// buildCreateOptions maps a CreateInput onto the Work Items create options,
// refusing a date or a creation time it cannot read and a status named twice.
func buildCreateOptions(input CreateInput) (*gl.CreateWorkItemOptions, error) {
	if err := toolutil.CheckWorkItemStatus(input.Status, input.StatusName); err != nil {
		return nil, err
	}
	opts := &gl.CreateWorkItemOptions{Title: input.Title}
	if input.Status != "" {
		opts.Status = new(toolutil.WorkItemStatusGID(input.Status))
	}
	if err := parseCreateDates(input, opts); err != nil {
		return nil, err
	}
	if input.Description != "" {
		desc := toolutil.NormalizeText(input.Description)
		opts.Description = &desc
	}
	if input.Confidential != nil {
		opts.Confidential = input.Confidential
	}
	if input.CreateSource != "" {
		opts.CreateSource = &input.CreateSource
	}
	if len(input.AssigneeIDs) > 0 {
		opts.AssigneeIDs = input.AssigneeIDs
	}
	if len(input.LabelIDs) > 0 {
		opts.LabelIDs = input.LabelIDs
	}
	if input.MilestoneID != nil {
		opts.MilestoneID = input.MilestoneID
	}
	if input.ParentID != nil {
		opts.ParentID = input.ParentID
	}
	if input.LinkedItems != nil && len(input.LinkedItems.WorkItemIDs) > 0 {
		opts.LinkedItems = &gl.CreateWorkItemOptionsLinkedItems{
			LinkType:    &input.LinkedItems.LinkType,
			WorkItemIDs: input.LinkedItems.WorkItemIDs,
		}
	}
	if input.Weight != nil {
		opts.Weight = input.Weight
	}
	if input.HealthStatus != "" {
		opts.HealthStatus = &input.HealthStatus
	}
	if input.Color != "" {
		opts.Color = &input.Color
	}
	return opts, nil
}

// parseCreateDates reads the creation time and the two dates of a new epic
// into opts, refusing the first value that does not parse.
func parseCreateDates(input CreateInput, opts *gl.CreateWorkItemOptions) error {
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_at", Value: input.CreatedAt, Dest: &opts.CreatedAt},
	); err != nil {
		return err
	}
	return toolutil.ParseDateInputs(
		toolutil.DateInput{Field: "start_date", Value: input.StartDate, Dest: &opts.StartDate},
		toolutil.DateInput{Field: "due_date", Value: input.DueDate, Dest: &opts.DueDate},
	)
}

// Update modifies an existing epic using the Work Items API.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.FullPath == "" {
		return Output{}, errors.New("epicUpdate: full_path is required. Use group.list to find the group path first")
	}
	if input.IID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("epicUpdate", "epic_iid")
	}
	opts, removals, err := buildUpdateOptions(input)
	if err != nil {
		return Output{}, fmt.Errorf("epicUpdate: %w", err)
	}
	widgets, err := updateWidgetOption(input)
	if err != nil {
		return Output{}, fmt.Errorf("epicUpdate: %w", err)
	}
	if askErr := toolutil.ConfirmQuickActionsOptional(ctx, "epicUpdate", input.Description); askErr != nil {
		return Output{}, askErr
	}
	if askErr := confirmUpdateRemovals(ctx, client, input); askErr != nil {
		return Output{}, askErr
	}
	wi, resp, err := client.GL().WorkItems.UpdateWorkItem(input.FullPath, input.IID, opts, gl.WithContext(ctx), removals,
		toolutil.WorkItemStatusNameOption(input.StatusName), widgets)
	if err != nil {
		if input.LockVersion != nil {
			if refused := toolutil.WorkItemLockRefusal("epicUpdate", resp, err,
				"Read the epic again with group.epic_get and retry with the lock_version it returns"); refused != nil {
				return Output{}, refused
			}
		}
		// An epic counts its thumbs up as any work item does: the count locks
		// the row, and Rails raises when the call has changed that row already
		// (Issue#update_upvotes_count in app/models/issue.rb at v19.7.0-ee).
		if input.AwardEmoji != nil && toolutil.IsHTTPStatus(err, http.StatusInternalServerError) {
			return Output{}, toolutil.WrapErrWithHint("epicUpdate", err,
				"GitLab 19.7 fails this way, and saves nothing, when a thumbs up changes in the same call as a field of the epic: send award_emoji in a call of its own")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("epicUpdate", err, http.StatusBadRequest,
			"state_event must be 'close' or 'reopen'; verify iid with group.epic_list")
	}
	return toOutput(wi), nil
}

// buildUpdateOptions maps an UpdateInput onto the Work Items update options
// and the request option that sends the removals the input asks for, nil when
// it asks for none, refusing a date it cannot read, a negative reference and a
// status named twice.
//
// The parent, milestone, dates and health status follow the clearing
// convention of [toolutil.WorkItemWidgetInputs]: 0 removes a reference, ""
// removes a date and clear_health_status the health status, which client-go
// cannot send by itself. An empty description is sent as one.
func buildUpdateOptions(input UpdateInput) (*gl.UpdateWorkItemOptions, gl.RequestOptionFunc, error) {
	if err := toolutil.CheckWorkItemStatus(input.Status, input.StatusName); err != nil {
		return nil, nil, err
	}
	opts := &gl.UpdateWorkItemOptions{LockVersion: input.LockVersion}
	if input.Status != "" {
		opts.Status = new(toolutil.WorkItemStatusGID(input.Status))
	}
	if input.Title != "" {
		opts.Title = &input.Title
	}
	if input.Description != nil {
		desc := toolutil.NormalizeText(*input.Description)
		opts.Description = &desc
	}
	if input.StateEvent != "" {
		ev := gl.WorkItemStateEvent(input.StateEvent)
		opts.StateEvent = &ev
	}
	if input.Color != "" {
		opts.Color = &input.Color
	}
	if len(input.AddLabelIDs) > 0 {
		opts.AddLabelIDs = input.AddLabelIDs
	}
	if len(input.RemoveLabelIDs) > 0 {
		opts.RemoveLabelIDs = input.RemoveLabelIDs
	}
	if err := toolutil.CheckWorkItemIDList("assignee_ids", input.AssigneeIDs); err != nil {
		return nil, nil, err
	}
	if input.AssigneeIDs != nil {
		opts.AssigneeIDs = input.AssigneeIDs
	}
	// A date that does not parse refuses the call. It used to be dropped, and
	// the unchanged epic came back as the answer to an update that had asked
	// to move it (issue 1302). A null weight removes the epic's weight, which
	// GitLab does only for weightWidget {weight: null} (issue 1390).
	removals, err := toolutil.ApplyWorkItemWidgets(opts, toolutil.WorkItemWidgetInputs{
		MilestoneID:       input.MilestoneID,
		ParentID:          input.ParentID,
		StartDate:         input.StartDate,
		DueDate:           input.DueDate,
		HealthStatus:      input.HealthStatus,
		ClearHealthStatus: input.ClearHealthStatus,
		Weight:            input.Weight,
	})
	if err != nil {
		return nil, nil, err
	}
	return opts, removals, nil
}

// Delete permanently removes an epic using the Work Items API.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.FullPath == "" {
		return errors.New("epicDelete: full_path is required. Use group.list to find the group path first")
	}
	if input.IID <= 0 {
		return toolutil.ErrRequiredInt64("epicDelete", "epic_iid")
	}
	_, err := client.GL().WorkItems.DeleteWorkItem(input.FullPath, input.IID, gl.WithContext(ctx))
	if err != nil {
		return mutationRefusal("epicDelete", err,
			"deleting an epic requires the Planner or Owner role in the group, or being a member of it who authored the epic")
	}
	return nil
}

// mutationRefusal words the error of an epic mutation, with hint, which names
// a role, only when GitLab refused the caller a permission. A Work Items
// mutation answers that with a 200 and a top-level error, so no status names
// it, and the 401 and 403 of the GraphQL endpoint are its own checks of the
// token and the account, which no role answers.
func mutationRefusal(op string, err error, hint string) error {
	if toolutil.ContainsAny(err, "don't have permission to perform this action") {
		return toolutil.WrapErrWithHint(op, err, hint)
	}
	return toolutil.WrapErrWithMessage(op, err)
}
