// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemrelations

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the nine lists at each of the three scopes, with the
// container's escaped ID or path and the work item's IID in their segments.
// client-go models none of them, so each request is built here.
const (
	projectAwardEmojiPath        = "projects/%s/-/work_items/%d/award_emoji"
	projectClosingMRsPath        = "projects/%s/-/work_items/%d/closing_merge_requests"
	projectTodosPath             = "projects/%s/-/work_items/%d/current_user_todos"
	projectEmailParticipantsPath = "projects/%s/-/work_items/%d/email_participants"
	projectFeatureFlagsPath      = "projects/%s/-/work_items/%d/feature_flags"
	projectLinkedItemsPath       = "projects/%s/-/work_items/%d/linked_items"
	projectLinkedResourcesPath   = "projects/%s/-/work_items/%d/linked_resources"
	projectRelatedBranchesPath   = "projects/%s/-/work_items/%d/related_branches"
	projectRelatedMRsPath        = "projects/%s/-/work_items/%d/related_merge_requests"

	namespaceAwardEmojiPath        = "namespaces/%s/-/work_items/%d/award_emoji"
	namespaceClosingMRsPath        = "namespaces/%s/-/work_items/%d/closing_merge_requests"
	namespaceTodosPath             = "namespaces/%s/-/work_items/%d/current_user_todos"
	namespaceEmailParticipantsPath = "namespaces/%s/-/work_items/%d/email_participants"
	namespaceFeatureFlagsPath      = "namespaces/%s/-/work_items/%d/feature_flags"
	namespaceLinkedItemsPath       = "namespaces/%s/-/work_items/%d/linked_items"
	namespaceLinkedResourcesPath   = "namespaces/%s/-/work_items/%d/linked_resources"
	namespaceRelatedBranchesPath   = "namespaces/%s/-/work_items/%d/related_branches"
	namespaceRelatedMRsPath        = "namespaces/%s/-/work_items/%d/related_merge_requests"

	groupAwardEmojiPath        = "groups/%s/-/work_items/%d/award_emoji"
	groupClosingMRsPath        = "groups/%s/-/work_items/%d/closing_merge_requests"
	groupTodosPath             = "groups/%s/-/work_items/%d/current_user_todos"
	groupEmailParticipantsPath = "groups/%s/-/work_items/%d/email_participants"
	groupFeatureFlagsPath      = "groups/%s/-/work_items/%d/feature_flags"
	groupLinkedItemsPath       = "groups/%s/-/work_items/%d/linked_items"
	groupLinkedResourcesPath   = "groups/%s/-/work_items/%d/linked_resources"
	groupRelatedBranchesPath   = "groups/%s/-/work_items/%d/related_branches"
	groupRelatedMRsPath        = "groups/%s/-/work_items/%d/related_merge_requests"
)

// The operations each error is wrapped with, one per list whatever its
// scope.
const (
	opAwardEmoji        = "work_item_award_emoji_list"
	opClosingMRs        = "work_item_closing_mr_list"
	opTodos             = "work_item_todo_list"
	opEmailParticipants = "work_item_email_participant_list"
	opFeatureFlags      = "work_item_feature_flag_list"
	opLinkedItems       = "work_item_linked_item_list"
	opLinkedResources   = "work_item_linked_resource_list"
	opRelatedBranches   = "work_item_related_branch_list"
	opRelatedMRs        = "work_item_related_mr_list"
)

// The parameters that name the work item, which a refusal before any
// request names.
const (
	paramProjectID   = "project_id"
	paramNamespaceID = "namespace_id"
	paramGroupID     = "group_id"
	paramWorkItemIID = "work_item_iid"
)

// The hints a refusal carries. GitLab answers 404 while the
// work_item_rest_api flag is off for the caller, which it is by default, as
// it does for a work item that does not exist or that the caller cannot
// read; and 400 for a cursor it cannot read or a value outside a parameter's
// set. The email participant lists answer 404 for one more cause: a work item
// whose type has no email participants widget, which only issues, incidents,
// tasks and tickets have (lib/api/work_items/email_participants.rb), so an
// epic is refused with "Email participants are not available for this work
// item type".
const (
	hintNotFound                  = "GitLab serves the work item REST API only while the work_item_rest_api feature flag is on for the caller, which it is not by default, and answers 404 while it is off; otherwise check the namespace and the work_item_iid with issue.work_item_get"
	hintEmailParticipantsNotFound = "only issues, incidents, tasks and tickets have email participants, and GitLab answers 404 for any other work item type, an epic included; " + hintNotFound
	hintBadRequest                = "pass page_token back exactly as next_page_token published it, keep per_page between 1 and 100, and use only the values each filter documents"
)

// pageQuery is the query every list sends: the cursor of the page it asks
// for and the page size. A value left empty is not sent.
type pageQuery struct {
	Cursor  string `url:"cursor,omitempty"`
	PerPage int    `url:"per_page,omitempty"`
}

// todoQuery is the query of a to-do list.
type todoQuery struct {
	pageQuery
	State string `url:"state,omitempty"`
}

// emailParticipantQuery is the query of an email participant list.
type emailParticipantQuery struct {
	pageQuery
	Fields []string `url:"fields,omitempty,comma"`
}

// linkedItemQuery is the query of a linked item list.
type linkedItemQuery struct {
	pageQuery
	State    string   `url:"state,omitempty"`
	LinkType string   `url:"link_type,omitempty"`
	Fields   []string `url:"fields,omitempty,comma"`
	Features []string `url:"features,omitempty,comma"`
}

// query maps the page onto the query: a page_token that is a next link a
// previous response published is applied whole by
// [toolutil.KeysetContinuation], and any other is a bare cursor, sent as
// one.
func (p Page) query() pageQuery {
	q := pageQuery{PerPage: p.PerPage}
	if !strings.Contains(p.PageToken, "?") {
		q.Cursor = p.PageToken
	}
	return q
}

// check refuses, before any request, a call that has ended or names no
// project or no work item.
func (w ProjectWorkItem) check(ctx context.Context, op string) error {
	return toolutil.RequireProjectItem(ctx, op, w.ProjectID, paramWorkItemIID, w.WorkItemIID)
}

// check refuses, before any request, a call that has ended or names no
// namespace or no work item.
func (w NamespaceWorkItem) check(ctx context.Context, op string) error {
	return requireItem(ctx, op, paramNamespaceID, w.NamespaceID, w.WorkItemIID)
}

// check refuses, before any request, a call that has ended or names no group
// or no work item.
func (w GroupWorkItem) check(ctx context.Context, op string) error {
	return requireItem(ctx, op, paramGroupID, w.GroupID, w.WorkItemIID)
}

// requireItem refuses a call that has ended, names no container under field
// or names no positive work item IID.
func requireItem(ctx context.Context, op, field string, container toolutil.StringOrInt, iid int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(container.String()) == "" {
		return toolutil.ErrRequiredString(op, field)
	}
	if iid <= 0 {
		return toolutil.ErrRequiredInt64(op, paramWorkItemIID)
	}
	return nil
}

// get sends the GET of one page of a list with the query given, decoding the
// rows into into.
func get(ctx context.Context, client *gitlabclient.Client, op, path string, query any, pageToken string, into any) (*gl.Response, error) {
	continuation := toolutil.KeysetContinuation(toolutil.KeysetPaginationInput{PageToken: pageToken})
	req, err := client.GL().NewRequest(http.MethodGet, path, query, []gl.RequestOptionFunc{gl.WithContext(ctx), continuation})
	if err != nil {
		return nil, toolutil.WrapErr(op, err)
	}
	resp, err := client.GL().Do(req, into)
	if err != nil {
		return nil, refusal(op, err)
	}
	return resp, nil
}

// paged finishes a list: the output with the pagination the response names,
// or the zero output and the error.
func paged[O any](out *O, pagination *toolutil.PaginationOutput, resp *gl.Response, err error) (O, error) {
	if err != nil {
		var zero O
		return zero, err
	}
	*pagination = toolutil.PaginationFromResponse(resp)
	return *out, nil
}

// refusal wraps what GitLab refused a list with, adding the way out the
// status names: the cursor and filter rules on a 400, and on a 404 the
// feature flag, preceded on an email participant list by the work item types
// that have email participants.
func refusal(op string, err error) error {
	if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
		return toolutil.WrapErrWithHint(op, err, hintBadRequest)
	}
	notFound := hintNotFound
	if op == opEmailParticipants {
		notFound = hintEmailParticipantsNotFound
	}
	return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, notFound)
}

// ProjectAwardEmoji lists the emoji reactions on a project's work item,
// through GET /projects/:id/-/work_items/:work_item_iid/award_emoji.
func ProjectAwardEmoji(ctx context.Context, client *gitlabclient.Client, input ProjectListInput) (AwardEmojiListOutput, error) {
	if err := input.check(ctx, opAwardEmoji); err != nil {
		return AwardEmojiListOutput{}, err
	}
	out := AwardEmojiListOutput{AwardEmoji: []AwardEmojiOutput{}}
	path := fmt.Sprintf(projectAwardEmojiPath, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opAwardEmoji, path, input.query(), input.PageToken, &out.AwardEmoji)
	return paged(&out, &out.Pagination, resp, err)
}

// NamespaceAwardEmoji lists the emoji reactions on a namespace's work item,
// through GET /namespaces/:id/-/work_items/:work_item_iid/award_emoji.
func NamespaceAwardEmoji(ctx context.Context, client *gitlabclient.Client, input NamespaceListInput) (AwardEmojiListOutput, error) {
	if err := input.check(ctx, opAwardEmoji); err != nil {
		return AwardEmojiListOutput{}, err
	}
	out := AwardEmojiListOutput{AwardEmoji: []AwardEmojiOutput{}}
	path := fmt.Sprintf(namespaceAwardEmojiPath, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opAwardEmoji, path, input.query(), input.PageToken, &out.AwardEmoji)
	return paged(&out, &out.Pagination, resp, err)
}

// GroupAwardEmoji lists the emoji reactions on a group's work item, through
// GET /groups/:id/-/work_items/:work_item_iid/award_emoji.
func GroupAwardEmoji(ctx context.Context, client *gitlabclient.Client, input GroupListInput) (AwardEmojiListOutput, error) {
	if err := input.check(ctx, opAwardEmoji); err != nil {
		return AwardEmojiListOutput{}, err
	}
	out := AwardEmojiListOutput{AwardEmoji: []AwardEmojiOutput{}}
	path := fmt.Sprintf(groupAwardEmojiPath, gl.PathEscape(input.GroupID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opAwardEmoji, path, input.query(), input.PageToken, &out.AwardEmoji)
	return paged(&out, &out.Pagination, resp, err)
}

// ProjectClosingMRs lists the merge requests that close a project's work
// item when they merge, through GET
// /projects/:id/-/work_items/:work_item_iid/closing_merge_requests.
func ProjectClosingMRs(ctx context.Context, client *gitlabclient.Client, input ProjectListInput) (ClosingMergeRequestListOutput, error) {
	if err := input.check(ctx, opClosingMRs); err != nil {
		return ClosingMergeRequestListOutput{}, err
	}
	out := ClosingMergeRequestListOutput{ClosingMergeRequests: []ClosingMergeRequestOutput{}}
	path := fmt.Sprintf(projectClosingMRsPath, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opClosingMRs, path, input.query(), input.PageToken, &out.ClosingMergeRequests)
	return paged(&out, &out.Pagination, resp, err)
}

// NamespaceClosingMRs lists the merge requests that close a namespace's work
// item when they merge, through GET
// /namespaces/:id/-/work_items/:work_item_iid/closing_merge_requests.
func NamespaceClosingMRs(ctx context.Context, client *gitlabclient.Client, input NamespaceListInput) (ClosingMergeRequestListOutput, error) {
	if err := input.check(ctx, opClosingMRs); err != nil {
		return ClosingMergeRequestListOutput{}, err
	}
	out := ClosingMergeRequestListOutput{ClosingMergeRequests: []ClosingMergeRequestOutput{}}
	path := fmt.Sprintf(namespaceClosingMRsPath, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opClosingMRs, path, input.query(), input.PageToken, &out.ClosingMergeRequests)
	return paged(&out, &out.Pagination, resp, err)
}

// GroupClosingMRs lists the merge requests that close a group's work item
// when they merge, through GET
// /groups/:id/-/work_items/:work_item_iid/closing_merge_requests.
func GroupClosingMRs(ctx context.Context, client *gitlabclient.Client, input GroupListInput) (ClosingMergeRequestListOutput, error) {
	if err := input.check(ctx, opClosingMRs); err != nil {
		return ClosingMergeRequestListOutput{}, err
	}
	out := ClosingMergeRequestListOutput{ClosingMergeRequests: []ClosingMergeRequestOutput{}}
	path := fmt.Sprintf(groupClosingMRsPath, gl.PathEscape(input.GroupID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opClosingMRs, path, input.query(), input.PageToken, &out.ClosingMergeRequests)
	return paged(&out, &out.Pagination, resp, err)
}

// query maps a to-do list's filter and page onto its query.
func (f TodoFilter) query(p Page) todoQuery {
	return todoQuery{pageQuery: p.query(), State: f.State}
}

// ProjectTodos lists the caller's to-do items on a project's work item,
// through GET /projects/:id/-/work_items/:work_item_iid/current_user_todos.
func ProjectTodos(ctx context.Context, client *gitlabclient.Client, input ProjectTodoListInput) (TodoListOutput, error) {
	if err := input.check(ctx, opTodos); err != nil {
		return TodoListOutput{}, err
	}
	out := TodoListOutput{Todos: []TodoOutput{}}
	path := fmt.Sprintf(projectTodosPath, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opTodos, path, input.TodoFilter.query(input.Page), input.PageToken, &out.Todos)
	return paged(&out, &out.Pagination, resp, err)
}

// NamespaceTodos lists the caller's to-do items on a namespace's work item,
// through GET /namespaces/:id/-/work_items/:work_item_iid/current_user_todos.
func NamespaceTodos(ctx context.Context, client *gitlabclient.Client, input NamespaceTodoListInput) (TodoListOutput, error) {
	if err := input.check(ctx, opTodos); err != nil {
		return TodoListOutput{}, err
	}
	out := TodoListOutput{Todos: []TodoOutput{}}
	path := fmt.Sprintf(namespaceTodosPath, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opTodos, path, input.TodoFilter.query(input.Page), input.PageToken, &out.Todos)
	return paged(&out, &out.Pagination, resp, err)
}

// GroupTodos lists the caller's to-do items on a group's work item, through
// GET /groups/:id/-/work_items/:work_item_iid/current_user_todos.
func GroupTodos(ctx context.Context, client *gitlabclient.Client, input GroupTodoListInput) (TodoListOutput, error) {
	if err := input.check(ctx, opTodos); err != nil {
		return TodoListOutput{}, err
	}
	out := TodoListOutput{Todos: []TodoOutput{}}
	path := fmt.Sprintf(groupTodosPath, gl.PathEscape(input.GroupID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opTodos, path, input.TodoFilter.query(input.Page), input.PageToken, &out.Todos)
	return paged(&out, &out.Pagination, resp, err)
}

// query maps an email participant list's fields and page onto its query.
func (f EmailParticipantFields) query(p Page) emailParticipantQuery {
	return emailParticipantQuery{pageQuery: p.query(), Fields: f.Fields}
}

// ProjectEmailParticipants lists the email participants of a project's work
// item, through GET
// /projects/:id/-/work_items/:work_item_iid/email_participants.
func ProjectEmailParticipants(ctx context.Context, client *gitlabclient.Client, input ProjectEmailParticipantListInput) (EmailParticipantListOutput, error) {
	if err := input.check(ctx, opEmailParticipants); err != nil {
		return EmailParticipantListOutput{}, err
	}
	out := EmailParticipantListOutput{EmailParticipants: []EmailParticipantOutput{}}
	path := fmt.Sprintf(projectEmailParticipantsPath, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opEmailParticipants, path, input.EmailParticipantFields.query(input.Page), input.PageToken, &out.EmailParticipants)
	return paged(&out, &out.Pagination, resp, err)
}

// NamespaceEmailParticipants lists the email participants of a namespace's
// work item, through GET
// /namespaces/:id/-/work_items/:work_item_iid/email_participants.
func NamespaceEmailParticipants(ctx context.Context, client *gitlabclient.Client, input NamespaceEmailParticipantListInput) (EmailParticipantListOutput, error) {
	if err := input.check(ctx, opEmailParticipants); err != nil {
		return EmailParticipantListOutput{}, err
	}
	out := EmailParticipantListOutput{EmailParticipants: []EmailParticipantOutput{}}
	path := fmt.Sprintf(namespaceEmailParticipantsPath, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opEmailParticipants, path, input.EmailParticipantFields.query(input.Page), input.PageToken, &out.EmailParticipants)
	return paged(&out, &out.Pagination, resp, err)
}

// GroupEmailParticipants lists the email participants of a group's work
// item, through GET
// /groups/:id/-/work_items/:work_item_iid/email_participants.
func GroupEmailParticipants(ctx context.Context, client *gitlabclient.Client, input GroupEmailParticipantListInput) (EmailParticipantListOutput, error) {
	if err := input.check(ctx, opEmailParticipants); err != nil {
		return EmailParticipantListOutput{}, err
	}
	out := EmailParticipantListOutput{EmailParticipants: []EmailParticipantOutput{}}
	path := fmt.Sprintf(groupEmailParticipantsPath, gl.PathEscape(input.GroupID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opEmailParticipants, path, input.EmailParticipantFields.query(input.Page), input.PageToken, &out.EmailParticipants)
	return paged(&out, &out.Pagination, resp, err)
}

// ProjectFeatureFlags lists the feature flags linked to a project's work
// item, through GET /projects/:id/-/work_items/:work_item_iid/feature_flags.
func ProjectFeatureFlags(ctx context.Context, client *gitlabclient.Client, input ProjectListInput) (FeatureFlagListOutput, error) {
	if err := input.check(ctx, opFeatureFlags); err != nil {
		return FeatureFlagListOutput{}, err
	}
	out := FeatureFlagListOutput{FeatureFlags: []FeatureFlagOutput{}}
	path := fmt.Sprintf(projectFeatureFlagsPath, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opFeatureFlags, path, input.query(), input.PageToken, &out.FeatureFlags)
	return paged(&out, &out.Pagination, resp, err)
}

// NamespaceFeatureFlags lists the feature flags linked to a namespace's work
// item, through GET
// /namespaces/:id/-/work_items/:work_item_iid/feature_flags.
func NamespaceFeatureFlags(ctx context.Context, client *gitlabclient.Client, input NamespaceListInput) (FeatureFlagListOutput, error) {
	if err := input.check(ctx, opFeatureFlags); err != nil {
		return FeatureFlagListOutput{}, err
	}
	out := FeatureFlagListOutput{FeatureFlags: []FeatureFlagOutput{}}
	path := fmt.Sprintf(namespaceFeatureFlagsPath, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opFeatureFlags, path, input.query(), input.PageToken, &out.FeatureFlags)
	return paged(&out, &out.Pagination, resp, err)
}

// GroupFeatureFlags lists the feature flags linked to a group's work item,
// through GET /groups/:id/-/work_items/:work_item_iid/feature_flags.
func GroupFeatureFlags(ctx context.Context, client *gitlabclient.Client, input GroupListInput) (FeatureFlagListOutput, error) {
	if err := input.check(ctx, opFeatureFlags); err != nil {
		return FeatureFlagListOutput{}, err
	}
	out := FeatureFlagListOutput{FeatureFlags: []FeatureFlagOutput{}}
	path := fmt.Sprintf(groupFeatureFlagsPath, gl.PathEscape(input.GroupID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opFeatureFlags, path, input.query(), input.PageToken, &out.FeatureFlags)
	return paged(&out, &out.Pagination, resp, err)
}

// query maps a linked item list's filter and page onto its query.
func (f LinkedItemFilter) query(p Page) linkedItemQuery {
	return linkedItemQuery{pageQuery: p.query(), State: f.State, LinkType: f.LinkType, Fields: f.Fields, Features: f.Features}
}

// ProjectLinkedItems lists the items linked to a project's work item,
// through GET /projects/:id/-/work_items/:work_item_iid/linked_items.
func ProjectLinkedItems(ctx context.Context, client *gitlabclient.Client, input ProjectLinkedItemListInput) (LinkedItemListOutput, error) {
	if err := input.check(ctx, opLinkedItems); err != nil {
		return LinkedItemListOutput{}, err
	}
	out := LinkedItemListOutput{LinkedItems: []LinkedItemOutput{}}
	path := fmt.Sprintf(projectLinkedItemsPath, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opLinkedItems, path, input.LinkedItemFilter.query(input.Page), input.PageToken, &out.LinkedItems)
	return paged(&out, &out.Pagination, resp, err)
}

// NamespaceLinkedItems lists the items linked to a namespace's work item,
// through GET /namespaces/:id/-/work_items/:work_item_iid/linked_items.
func NamespaceLinkedItems(ctx context.Context, client *gitlabclient.Client, input NamespaceLinkedItemListInput) (LinkedItemListOutput, error) {
	if err := input.check(ctx, opLinkedItems); err != nil {
		return LinkedItemListOutput{}, err
	}
	out := LinkedItemListOutput{LinkedItems: []LinkedItemOutput{}}
	path := fmt.Sprintf(namespaceLinkedItemsPath, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opLinkedItems, path, input.LinkedItemFilter.query(input.Page), input.PageToken, &out.LinkedItems)
	return paged(&out, &out.Pagination, resp, err)
}

// GroupLinkedItems lists the items linked to a group's work item, through
// GET /groups/:id/-/work_items/:work_item_iid/linked_items.
func GroupLinkedItems(ctx context.Context, client *gitlabclient.Client, input GroupLinkedItemListInput) (LinkedItemListOutput, error) {
	if err := input.check(ctx, opLinkedItems); err != nil {
		return LinkedItemListOutput{}, err
	}
	out := LinkedItemListOutput{LinkedItems: []LinkedItemOutput{}}
	path := fmt.Sprintf(groupLinkedItemsPath, gl.PathEscape(input.GroupID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opLinkedItems, path, input.LinkedItemFilter.query(input.Page), input.PageToken, &out.LinkedItems)
	return paged(&out, &out.Pagination, resp, err)
}

// ProjectLinkedResources lists the resources linked to a project's work
// item, through GET
// /projects/:id/-/work_items/:work_item_iid/linked_resources.
func ProjectLinkedResources(ctx context.Context, client *gitlabclient.Client, input ProjectListInput) (LinkedResourceListOutput, error) {
	if err := input.check(ctx, opLinkedResources); err != nil {
		return LinkedResourceListOutput{}, err
	}
	out := LinkedResourceListOutput{LinkedResources: []LinkedResourceOutput{}}
	path := fmt.Sprintf(projectLinkedResourcesPath, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opLinkedResources, path, input.query(), input.PageToken, &out.LinkedResources)
	return paged(&out, &out.Pagination, resp, err)
}

// NamespaceLinkedResources lists the resources linked to a namespace's work
// item, through GET
// /namespaces/:id/-/work_items/:work_item_iid/linked_resources.
func NamespaceLinkedResources(ctx context.Context, client *gitlabclient.Client, input NamespaceListInput) (LinkedResourceListOutput, error) {
	if err := input.check(ctx, opLinkedResources); err != nil {
		return LinkedResourceListOutput{}, err
	}
	out := LinkedResourceListOutput{LinkedResources: []LinkedResourceOutput{}}
	path := fmt.Sprintf(namespaceLinkedResourcesPath, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opLinkedResources, path, input.query(), input.PageToken, &out.LinkedResources)
	return paged(&out, &out.Pagination, resp, err)
}

// GroupLinkedResources lists the resources linked to a group's work item,
// through GET /groups/:id/-/work_items/:work_item_iid/linked_resources.
func GroupLinkedResources(ctx context.Context, client *gitlabclient.Client, input GroupListInput) (LinkedResourceListOutput, error) {
	if err := input.check(ctx, opLinkedResources); err != nil {
		return LinkedResourceListOutput{}, err
	}
	out := LinkedResourceListOutput{LinkedResources: []LinkedResourceOutput{}}
	path := fmt.Sprintf(groupLinkedResourcesPath, gl.PathEscape(input.GroupID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opLinkedResources, path, input.query(), input.PageToken, &out.LinkedResources)
	return paged(&out, &out.Pagination, resp, err)
}

// ProjectRelatedBranches lists the branches named after a project's work
// item, through GET
// /projects/:id/-/work_items/:work_item_iid/related_branches.
func ProjectRelatedBranches(ctx context.Context, client *gitlabclient.Client, input ProjectListInput) (RelatedBranchListOutput, error) {
	if err := input.check(ctx, opRelatedBranches); err != nil {
		return RelatedBranchListOutput{}, err
	}
	out := RelatedBranchListOutput{Branches: []RelatedBranchOutput{}}
	path := fmt.Sprintf(projectRelatedBranchesPath, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opRelatedBranches, path, input.query(), input.PageToken, &out.Branches)
	return paged(&out, &out.Pagination, resp, err)
}

// NamespaceRelatedBranches lists the branches named after a namespace's work
// item, through GET
// /namespaces/:id/-/work_items/:work_item_iid/related_branches.
func NamespaceRelatedBranches(ctx context.Context, client *gitlabclient.Client, input NamespaceListInput) (RelatedBranchListOutput, error) {
	if err := input.check(ctx, opRelatedBranches); err != nil {
		return RelatedBranchListOutput{}, err
	}
	out := RelatedBranchListOutput{Branches: []RelatedBranchOutput{}}
	path := fmt.Sprintf(namespaceRelatedBranchesPath, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opRelatedBranches, path, input.query(), input.PageToken, &out.Branches)
	return paged(&out, &out.Pagination, resp, err)
}

// GroupRelatedBranches lists the branches named after a group's work item,
// through GET /groups/:id/-/work_items/:work_item_iid/related_branches.
func GroupRelatedBranches(ctx context.Context, client *gitlabclient.Client, input GroupListInput) (RelatedBranchListOutput, error) {
	if err := input.check(ctx, opRelatedBranches); err != nil {
		return RelatedBranchListOutput{}, err
	}
	out := RelatedBranchListOutput{Branches: []RelatedBranchOutput{}}
	path := fmt.Sprintf(groupRelatedBranchesPath, gl.PathEscape(input.GroupID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opRelatedBranches, path, input.query(), input.PageToken, &out.Branches)
	return paged(&out, &out.Pagination, resp, err)
}

// ProjectRelatedMRs lists the merge requests that mention a project's work
// item, through GET
// /projects/:id/-/work_items/:work_item_iid/related_merge_requests.
func ProjectRelatedMRs(ctx context.Context, client *gitlabclient.Client, input ProjectListInput) (RelatedMergeRequestListOutput, error) {
	if err := input.check(ctx, opRelatedMRs); err != nil {
		return RelatedMergeRequestListOutput{}, err
	}
	out := RelatedMergeRequestListOutput{MergeRequests: []MergeRequestOutput{}}
	path := fmt.Sprintf(projectRelatedMRsPath, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opRelatedMRs, path, input.query(), input.PageToken, &out.MergeRequests)
	return paged(&out, &out.Pagination, resp, err)
}

// NamespaceRelatedMRs lists the merge requests that mention a namespace's
// work item, through GET
// /namespaces/:id/-/work_items/:work_item_iid/related_merge_requests.
func NamespaceRelatedMRs(ctx context.Context, client *gitlabclient.Client, input NamespaceListInput) (RelatedMergeRequestListOutput, error) {
	if err := input.check(ctx, opRelatedMRs); err != nil {
		return RelatedMergeRequestListOutput{}, err
	}
	out := RelatedMergeRequestListOutput{MergeRequests: []MergeRequestOutput{}}
	path := fmt.Sprintf(namespaceRelatedMRsPath, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opRelatedMRs, path, input.query(), input.PageToken, &out.MergeRequests)
	return paged(&out, &out.Pagination, resp, err)
}

// GroupRelatedMRs lists the merge requests that mention a group's work item,
// through GET /groups/:id/-/work_items/:work_item_iid/related_merge_requests.
func GroupRelatedMRs(ctx context.Context, client *gitlabclient.Client, input GroupListInput) (RelatedMergeRequestListOutput, error) {
	if err := input.check(ctx, opRelatedMRs); err != nil {
		return RelatedMergeRequestListOutput{}, err
	}
	out := RelatedMergeRequestListOutput{MergeRequests: []MergeRequestOutput{}}
	path := fmt.Sprintf(groupRelatedMRsPath, gl.PathEscape(input.GroupID.String()), input.WorkItemIID)
	resp, err := get(ctx, client, opRelatedMRs, path, input.query(), input.PageToken, &out.MergeRequests)
	return paged(&out, &out.Pagination, resp, err)
}
