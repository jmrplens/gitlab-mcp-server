// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemchildren

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemrest"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a work item's children at the two scopes, with the
// container's escaped ID or path, the parent's IID and, for a reorder, the
// child's ID in their segments. client-go models none of them, so each
// request is built here.
const (
	projectChildrenPath   = "projects/%s/-/work_items/%d/children"
	projectChildPath      = "projects/%s/-/work_items/%d/children/%d"
	namespaceChildrenPath = "namespaces/%s/-/work_items/%d/children"
	namespaceChildPath    = "namespaces/%s/-/work_items/%d/children/%d"
)

// The operations each error is wrapped with.
const (
	opList    = "work_item_child_list"
	opReorder = "work_item_child_reorder"
)

// The parameters of a reorder a refusal before any request names; the scope
// and the work item are named by workitemrest's.
const (
	paramChildID      = "child_id"
	paramMoveBeforeID = "move_before_id"
	paramMoveAfterID  = "move_after_id"
)

// The hints a refusal carries. GitLab answers 404 while the
// work_item_rest_api flag is off for the caller, which it is by default, as
// it does for a work item the caller cannot read ([workitemrest.NotFoundHint]
// adds the flag to what to verify). A reorder also answers 404 when child_id,
// or the sibling move_before_id or move_after_id names, is not a child of
// this parent, and when the sibling is one the caller cannot read
// (find_sibling_work_item! and find_readable_sibling_work_item! in GitLab's
// lib/api/helpers/work_items/hierarchy_finders.rb). GitLab answers 400 for a
// cursor it cannot read, and 422 for a reorder ReorderService could not save:
// the child's link to the parent broke a rule of WorkItems::ParentLink when
// saved at its new position (a parent and child in different organizations
// among them), or, on Premium and Ultimate, the move of the synced epic
// record failed.
const (
	verifyNotFound        = "check the namespace and the work_item_iid with issue.work_item_get, and that child_id is the ID (not the IID) of one of its children"
	verifyReorderNotFound = "check the namespace and the work_item_iid with issue.work_item_get, and that child_id and move_before_id or move_after_id are each the ID (not the IID) of a child of this parent that the caller can read; issue.work_item_child_list or issue.namespace_work_item_child_list lists them"
	hintBadRequest        = "pass page_token back exactly as next_page_token published it, keep per_page between 1 and 100, and use state opened or closed"
	hintReorder           = "GitLab could not save the child at its new position and left the order as it was: the message names the rule the child's link to this parent broke, such as a parent and child in different organizations; on Premium and Ultimate, \"Couldn't re-order due to an internal error.\" means the synced epic could not be moved, and the same call can be retried"
)

// The hints of a 404: hintNotFound for a list, hintReorderNotFound for a
// reorder, which names the sibling as well as the child.
var (
	hintNotFound        = workitemrest.NotFoundHint(verifyNotFound)
	hintReorderNotFound = workitemrest.NotFoundHint(verifyReorderNotFound)
)

// errNoSibling is the refusal of a reorder that names no sibling to move the
// child next to, which GitLab requires one of.
var errNoSibling = errors.New("pass move_before_id, the ID of the sibling the child goes after, or move_after_id, the ID of the sibling the child goes before")

// ProjectWorkItem names a work item of a project.
type ProjectWorkItem struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded path,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (IID) of the parent work item in the project, the number its URL shows,required"`
}

// NamespaceWorkItem names a work item of a namespace by the namespace's ID or
// full path. A project's full path names the project's own namespace.
type NamespaceWorkItem struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"  jsonschema:"ID or URL-encoded full path of the namespace that holds the parent work item: a group's, or a project's full path for a project's work item,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (IID) of the parent work item in the namespace, the number its URL shows,required"`
}

// ListFilter is the filter, the field selection and the page of a child
// list. GitLab pages it by an opaque cursor only, so there is no page number.
type ListFilter struct {
	State    string   `json:"state,omitempty"    jsonschema:"Return only children in this state: opened or closed"`
	Fields   []string `json:"fields,omitempty"   jsonschema:"Base fields of each child to return, such as state, confidential, created_at, updated_at, closed_at, author, work_item_type, reference and web_url. GitLab returns id, iid, global_id and title when it is left out. create_note_email is never returned"`
	Features []string `json:"features,omitempty" jsonschema:"Feature payloads of each child to return, such as description, assignees, labels, milestone and start_and_due_date. None is returned unless named"`
	workitemrest.CursorPage
}

// Move names the child to move and the sibling to place it next to.
type Move struct {
	ChildID      int64 `json:"child_id"                 jsonschema:"ID (not IID) of the child work item to move, as the child list publishes it,required"`
	MoveBeforeID int64 `json:"move_before_id,omitempty" jsonschema:"ID (not IID) of the sibling the child goes after (GitLab: the sibling positioned before the child). When it is given, move_after_id is ignored. One of the two is required"`
	MoveAfterID  int64 `json:"move_after_id,omitempty"  jsonschema:"ID (not IID) of the sibling the child goes before (GitLab: the sibling positioned after the child). One of move_before_id and move_after_id is required"`
}

// ProjectListInput lists the children of a project's work item.
type ProjectListInput struct {
	ProjectWorkItem
	ListFilter
}

// NamespaceListInput lists the children of a namespace's work item.
type NamespaceListInput struct {
	NamespaceWorkItem
	ListFilter
}

// ProjectReorderInput moves a child of a project's work item.
type ProjectReorderInput struct {
	ProjectWorkItem
	Move
}

// NamespaceReorderInput moves a child of a namespace's work item.
type NamespaceReorderInput struct {
	NamespaceWorkItem
	Move
}

// UserOutput is API::Entities::UserBasic as a child nests its author.
type UserOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Name        string `json:"name,omitempty"`
	PublicEmail string `json:"public_email,omitempty"`
	State       string `json:"state,omitempty"`
	Locked      *bool  `json:"locked,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	AvatarPath  string `json:"avatar_path,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
}

// WorkItemTypeOutput is the type of a work item,
// API::Entities::WorkItems::Type.
type WorkItemTypeOutput struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	IconName string `json:"icon_name,omitempty"`
}

// Output is one child work item, API::Entities::WorkItemBasic. Only id,
// global_id, iid and title come back unless the fields parameter names more,
// and features only when the features parameter names some.
//
// create_note_email is left out even when fields names it: it is the address
// GitLab mints for the token's own user to comment by email, carrying that
// user's incoming email token, so it is a credential and not a property of
// the child.
type Output struct {
	toolutil.HintableOutput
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

// ListOutput is one page of a work item's children.
type ListOutput struct {
	toolutil.HintableOutput
	Children   []Output                  `json:"children"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// listQuery is the query of a child list. A value left empty is not sent.
type listQuery struct {
	Cursor   string   `url:"cursor,omitempty"`
	PerPage  int      `url:"per_page,omitempty"`
	State    string   `url:"state,omitempty"`
	Fields   []string `url:"fields,omitempty,comma"`
	Features []string `url:"features,omitempty,comma"`
}

// reorderBody is the body of a reorder, which names the sibling to place the
// child next to.
type reorderBody struct {
	MoveBeforeID int64 `json:"move_before_id,omitempty"`
	MoveAfterID  int64 `json:"move_after_id,omitempty"`
}

// query maps the filter onto the query: a page_token that is a next link a
// previous response published is applied whole by the page's continuation,
// and any other is a bare cursor, sent as one ([workitemrest.CursorPage]
// decides which by the test the continuation applies).
func (f ListFilter) query() listQuery {
	return listQuery{Cursor: f.Cursor(), PerPage: f.PerPage, State: f.State, Fields: f.Fields, Features: f.Features}
}

// body maps the move onto the body of the reorder.
func (m Move) body() reorderBody {
	return reorderBody{MoveBeforeID: m.MoveBeforeID, MoveAfterID: m.MoveAfterID}
}

// check refuses, before any request, a move that names no child, a sibling
// ID that is negative, or no sibling. A negative ID is refused by name rather
// than sent: the body leaves out only a zero, and GitLab lets move_before_id
// win over move_after_id, so move_before_id -1 beside a valid move_after_id
// would be the one it reads and refuses.
func (m Move) check(op string) error {
	if m.ChildID <= 0 {
		return toolutil.ErrRequiredInt64(op, paramChildID)
	}
	if m.MoveBeforeID < 0 {
		return fmt.Errorf("%s: %s must be the positive ID of a sibling, got %d", op, paramMoveBeforeID, m.MoveBeforeID)
	}
	if m.MoveAfterID < 0 {
		return fmt.Errorf("%s: %s must be the positive ID of a sibling, got %d", op, paramMoveAfterID, m.MoveAfterID)
	}
	if m.MoveBeforeID == 0 && m.MoveAfterID == 0 {
		return fmt.Errorf("%s: %w", op, errNoSibling)
	}
	return nil
}

// check refuses, before any request, a call that has ended or names no
// project or no work item.
func (w ProjectWorkItem) check(ctx context.Context, op string) error {
	return workitemrest.RequireTarget(ctx, op, workitemrest.ParamProjectID, w.ProjectID, w.WorkItemIID)
}

// check refuses, before any request, a call that has ended or names no
// namespace or no work item.
func (w NamespaceWorkItem) check(ctx context.Context, op string) error {
	return workitemrest.RequireTarget(ctx, op, workitemrest.ParamNamespaceID, w.NamespaceID, w.WorkItemIID)
}

// ListProject lists the children of a project's work item, through GET
// /projects/:id/-/work_items/:work_item_iid/children.
func ListProject(ctx context.Context, client *gitlabclient.Client, input ProjectListInput) (ListOutput, error) {
	if err := input.check(ctx, opList); err != nil {
		return ListOutput{}, err
	}
	path := fmt.Sprintf(projectChildrenPath, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	return list(ctx, client, path, input.ListFilter)
}

// ListNamespace lists the children of a namespace's work item, through GET
// /namespaces/:id/-/work_items/:work_item_iid/children.
func ListNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceListInput) (ListOutput, error) {
	if err := input.check(ctx, opList); err != nil {
		return ListOutput{}, err
	}
	path := fmt.Sprintf(namespaceChildrenPath, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	return list(ctx, client, path, input.ListFilter)
}

// ReorderProject moves a child of a project's work item before or after a
// sibling, through PUT
// /projects/:id/-/work_items/:work_item_iid/children/:child_id.
func ReorderProject(ctx context.Context, client *gitlabclient.Client, input ProjectReorderInput) (Output, error) {
	if err := input.ProjectWorkItem.check(ctx, opReorder); err != nil {
		return Output{}, err
	}
	if err := input.Move.check(opReorder); err != nil {
		return Output{}, err
	}
	path := fmt.Sprintf(projectChildPath, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID, input.ChildID)
	return reorder(ctx, client, path, input.body())
}

// ReorderNamespace moves a child of a namespace's work item before or after
// a sibling, through PUT
// /namespaces/:id/-/work_items/:work_item_iid/children/:child_id.
func ReorderNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceReorderInput) (Output, error) {
	if err := input.NamespaceWorkItem.check(ctx, opReorder); err != nil {
		return Output{}, err
	}
	if err := input.Move.check(opReorder); err != nil {
		return Output{}, err
	}
	path := fmt.Sprintf(namespaceChildPath, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID, input.ChildID)
	return reorder(ctx, client, path, input.body())
}

// list sends the GET of one page of children and decodes it, refusing first
// a per_page GitLab would refuse.
func list(ctx context.Context, client *gitlabclient.Client, path string, filter ListFilter) (ListOutput, error) {
	if err := filter.Check(opList); err != nil {
		return ListOutput{}, err
	}
	req, err := client.GL().NewRequest(http.MethodGet, path, filter.query(), []gl.RequestOptionFunc{gl.WithContext(ctx), filter.Continuation()})
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(opList, err)
	}
	out := ListOutput{Children: []Output{}}
	resp, err := client.GL().Do(req, &out.Children)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return ListOutput{}, toolutil.WrapErrWithHint(opList, err, hintBadRequest)
		}
		return ListOutput{}, toolutil.WrapErrWithStatusHint(opList, err, http.StatusNotFound, hintNotFound)
	}
	out.Pagination = toolutil.PaginationFromResponse(resp)
	return out, nil
}

// newRequest builds the reorder's request. It is a test seam: for the fixed
// PUT, a path gl.PathEscape built and a body of two integers, client-go's
// NewRequest has no input it can refuse.
var newRequest = (*gl.Client).NewRequest

// reorder sends the PUT that moves a child and decodes the child GitLab
// answers with.
func reorder(ctx context.Context, client *gitlabclient.Client, path string, body reorderBody) (Output, error) {
	req, err := newRequest(client.GL(), http.MethodPut, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, toolutil.WrapErr(opReorder, err)
	}
	var out Output
	if _, err = client.GL().Do(req, &out); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
			return Output{}, toolutil.WrapErrWithHint(opReorder, err, hintReorder)
		}
		return Output{}, toolutil.WrapErrWithStatusHint(opReorder, err, http.StatusNotFound, hintReorderNotFound)
	}
	return out, nil
}
