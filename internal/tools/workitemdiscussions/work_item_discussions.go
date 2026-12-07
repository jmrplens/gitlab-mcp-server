// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemdiscussions

import (
	"context"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemrest"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a work item's threads, with the escaped project, namespace
// or group, the work item's IID and, in the second of each set, the escaped
// discussion ID in their segments (lib/api/work_items/discussions.rb).
// client-go models none of them, so every request is built here.
const (
	projectDiscussionsPathFormat   = "projects/%s/-/work_items/%d/discussions"
	projectDiscussionPathFormat    = "projects/%s/-/work_items/%d/discussions/%s"
	namespaceDiscussionsPathFormat = "namespaces/%s/-/work_items/%d/discussions"
	namespaceDiscussionPathFormat  = "namespaces/%s/-/work_items/%d/discussions/%s"
	groupDiscussionPathFormat      = "groups/%s/-/work_items/%d/discussions/%s"
)

// The hints a refused thread request carries.
const (
	hintProjectWorkItem   = "verify project_id and work_item_iid with issue.work_item_list (the work item's iid, as its URL shows it)"
	hintNamespaceWorkItem = "verify namespace_id (a namespace ID, or the full path of a group or a project) and work_item_iid with issue.work_item_list"
	hintGroupWorkItem     = "verify group_id and work_item_iid (the epic's iid) with group.epic_list, and discussion_id with group.epic_discussion_list"
	hintProjectThread     = "verify discussion_id with issue.work_item_discussion_list"
	hintNamespaceThread   = "verify discussion_id with issue.namespace_work_item_discussion_list"
	hintResolveForbidden  = "resolving a thread needs a role that can resolve it (at least the Reporter role, or authorship of the thread) and a thread with a resolvable note; a single comment is not resolvable"
	hintCreateForbidden   = "starting a thread needs a role that can read the work item and create notes on it, and GitLab refuses a note whose quick actions the token's scopes do not allow"
)

// Output is a thread of a project's work item: a type of its own over
// [toolutil.DiscussionThreadOutput], so the Markdown registry renders it with
// next steps naming the project actions.
type Output toolutil.DiscussionThreadOutput

// NamespaceOutput is a thread of a namespace's work item.
type NamespaceOutput toolutil.DiscussionThreadOutput

// GroupOutput is a thread of a group's work item, as the group resolve
// answers it.
type GroupOutput toolutil.DiscussionThreadOutput

// ListOutput is one page of a project work item's threads. GitLab pages it
// by cursor, so its successor is the pagination block's next_page_token.
type ListOutput struct {
	toolutil.HintableOutput
	Discussions []Output                  `json:"discussions"`
	Pagination  toolutil.PaginationOutput `json:"pagination"`
}

// NamespaceListOutput is one page of a namespace work item's threads.
type NamespaceListOutput struct {
	toolutil.HintableOutput
	Discussions []Output                  `json:"discussions"`
	Pagination  toolutil.PaginationOutput `json:"pagination"`
}

// ListFilters are the filter and the sort a thread listing takes.
type ListFilters struct {
	ActivityFilter string `json:"activity_filter,omitempty" jsonschema:"Which threads to list by the notes they hold: all_notes (GitLab's default), only_comments or only_activity (system notes alone)"`
	Sort           string `json:"sort,omitempty"            jsonschema:"Creation order: asc (GitLab's default) or desc"`
}

// ListInput names the project work item whose threads are listed.
type ListInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	ListFilters
	workitemrest.CursorPage
}

// NamespaceListInput names the namespace work item whose threads are listed.
type NamespaceListInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	ListFilters
	workitemrest.CursorPage
}

// GetInput names one thread of a project's work item.
type GetInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID  int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"ID of the discussion thread, as the thread list answers it,required"`
}

// NamespaceGetInput names one thread of a namespace's work item.
type NamespaceGetInput struct {
	NamespaceID  toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID  int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"ID of the discussion thread, as the thread list answers it,required"`
}

// CreateFields are what a new thread's first note carries.
type CreateFields struct {
	Body      string `json:"body"                 jsonschema:"Content of the thread's first note (Markdown supported),required"`
	Internal  *bool  `json:"internal,omitempty"   jsonschema:"Make the thread internal, visible only to members whose role lets them read internal notes (GitLab's default: false)"`
	CreatedAt string `json:"created_at,omitempty" jsonschema:"Backdate the note to this RFC 3339 timestamp (e.g. 2026-01-15T10:00:00Z). GitLab applies it only for an administrator or an owner of the project or group, and ignores it otherwise"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with a quick action GitLab runs when it saves the text, such as /unassign or /remove_parent. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// CreateInput describes a thread to start on a project's work item.
type CreateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	CreateFields
}

// NamespaceCreateInput describes a thread to start on a namespace's work
// item.
type NamespaceCreateInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	CreateFields
}

// ResolveInput names a thread of a project's work item to resolve or reopen.
type ResolveInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID  int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"ID of the discussion thread, as the thread list answers it,required"`
	Resolved     bool                 `json:"resolved"      jsonschema:"True to resolve the thread, false to reopen it,required"`
}

// NamespaceResolveInput names a thread of a namespace's work item to resolve
// or reopen.
type NamespaceResolveInput struct {
	NamespaceID  toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID  int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"ID of the discussion thread, as the thread list answers it,required"`
	Resolved     bool                 `json:"resolved"      jsonschema:"True to resolve the thread, false to reopen it,required"`
}

// GroupResolveInput names a thread of a group's work item (an epic) to
// resolve or reopen.
type GroupResolveInput struct {
	GroupID      toolutil.StringOrInt `json:"group_id"      jsonschema:"Group ID or URL-encoded full path,required"`
	WorkItemIID  int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the group's work item, the epic's iid,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"ID of the discussion thread, as group.epic_discussion_list answers it,required"`
	Resolved     bool                 `json:"resolved"      jsonschema:"True to resolve the thread, false to reopen it,required"`
}

// threadListQuery is the query of a thread listing, each value left out when
// empty so GitLab applies its default.
type threadListQuery struct {
	ActivityFilter string `url:"activity_filter,omitempty" json:"activity_filter,omitempty"`
	Sort           string `url:"sort,omitempty"            json:"sort,omitempty"`
	PerPage        int    `url:"per_page,omitempty"        json:"per_page,omitempty"`
	Cursor         string `url:"cursor,omitempty"          json:"cursor,omitempty"`
}

// noteCreateBody is the POST body of a thread's first note and of a reply;
// a reply carries no internal flag, which the thread's first note decides.
type noteCreateBody struct {
	Body      string     `json:"body"`
	Internal  *bool      `json:"internal,omitempty"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
}

// resolveBody is the body of a resolve: resolved, always sent.
type resolveBody struct {
	Resolved bool `json:"resolved"`
}

// listThreads sends a thread listing to path and decodes the page with what
// the captured answer adds to each thread and note.
func listThreads(ctx context.Context, client *gitlabclient.Client, op, path string, f ListFilters, page workitemrest.CursorPage) ([]Output, toolutil.PaginationOutput, error) {
	query := threadListQuery{ActivityFilter: f.ActivityFilter, Sort: f.Sort, PerPage: page.PerPage, Cursor: page.Cursor()}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(http.MethodGet, path, query, []gl.RequestOptionFunc{gl.WithContext(ctx), page.Continuation()})
	if err != nil {
		return nil, toolutil.PaginationOutput{}, err
	}
	var discussions []*gl.Discussion
	resp, err := client.GL().Do(req, &discussions)
	if err != nil {
		return nil, toolutil.PaginationOutput{}, err
	}
	threads, err := toolutil.CapturedThreads[Output](op, discussions, captured)
	if err != nil {
		return nil, toolutil.PaginationOutput{}, err
	}
	return threads, toolutil.PaginationFromResponse(resp), nil
}

// doThread sends a request answered with one thread and decodes it, in T,
// with what the captured answer adds. A create, the one POST it sends, whose
// body held only quick actions is answered with GitLab's commands-only 202
// rather than a thread, and decodes to the commands it ran
// ([toolutil.CapturedDiscussionWrite]), or, when client-go could not decode
// that 202, fails as that answer unread
// ([toolutil.CommandsOnlyDecodeError]). A read and a resolve run no quick
// action and are answered with the thread alone, so they read it as one
// ([toolutil.CapturedDiscussion]) whatever the status. Every error is
// returned as it is, for the caller to wrap under its operation once.
func doThread[T any](ctx context.Context, client *gitlabclient.Client, method, path string, body any) (T, error) {
	var zero T
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return zero, err
	}
	create := method == http.MethodPost
	d := new(gl.Discussion)
	resp, err := client.GL().Do(req, d)
	if err != nil {
		if create {
			return zero, toolutil.CommandsOnlyDecodeError(resp, err)
		}
		return zero, err
	}
	var extra toolutil.DiscussionExtra
	if create {
		extra, err = toolutil.CapturedDiscussionWrite(resp, captured)
	} else {
		extra, err = toolutil.CapturedDiscussion(captured)
	}
	if err != nil {
		return zero, err
	}
	return toolutil.DiscussionThreadOutputAs[T](d, extra), nil
}

// threadCreateBody validates a new thread's fields under op, asks for the
// confirmation of a quick action the body carries, and builds the body.
func threadCreateBody(ctx context.Context, op string, f CreateFields) (*noteCreateBody, error) {
	if f.Body == "" {
		return nil, toolutil.ErrRequiredString(op, "body")
	}
	createdAt, err := toolutil.ParseTimeField("created_at", f.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	if confirmErr := toolutil.ConfirmQuickActions(ctx, op, f.Body); confirmErr != nil {
		return nil, confirmErr
	}
	return &noteCreateBody{Body: toolutil.NormalizeText(f.Body), Internal: f.Internal, CreatedAt: createdAt}, nil
}

// wrapRead wraps a refused read under op, a 404 with the hint naming what to
// verify and the flag.
func wrapRead(op string, err error, verify string) error {
	return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, workitemrest.NotFoundHint(verify))
}

// wrapCreate wraps a refused thread or reply under op.
func wrapCreate(op string, err error, verify string) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, hintCreateForbidden)
	}
	return wrapRead(op, err, verify)
}

// wrapResolve wraps a refused resolve under op: GitLab answers 403 when the
// caller cannot resolve the thread and 404 for a thread or a work item it
// cannot find.
func wrapResolve(op string, err error, verify string) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, hintResolveForbidden)
	}
	if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
		return toolutil.WrapErrWithHint(op, err, workitemrest.NotFoundHint(verify))
	}
	return toolutil.WrapErrWithMessage(op, err)
}

// ListProject lists a page of a project work item's threads, through GET
// /projects/:id/-/work_items/:work_item_iid/discussions.
func ListProject(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	const op = "work_item_discussion_list"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID); err != nil {
		return ListOutput{}, err
	}
	if err := input.Check(op); err != nil {
		return ListOutput{}, err
	}
	path := fmt.Sprintf(projectDiscussionsPathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	threads, pagination, err := listThreads(ctx, client, op, path, input.ListFilters, input.CursorPage)
	if err != nil {
		return ListOutput{}, wrapRead(op, err, hintProjectWorkItem)
	}
	return ListOutput{Discussions: threads, Pagination: pagination}, nil
}

// ListNamespace lists a page of a namespace work item's threads, through GET
// /namespaces/:id/-/work_items/:work_item_iid/discussions.
func ListNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceListInput) (NamespaceListOutput, error) {
	const op = "namespace_work_item_discussion_list"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID); err != nil {
		return NamespaceListOutput{}, err
	}
	if err := input.Check(op); err != nil {
		return NamespaceListOutput{}, err
	}
	path := fmt.Sprintf(namespaceDiscussionsPathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	threads, pagination, err := listThreads(ctx, client, op, path, input.ListFilters, input.CursorPage)
	if err != nil {
		return NamespaceListOutput{}, wrapRead(op, err, hintNamespaceWorkItem)
	}
	return NamespaceListOutput{Discussions: threads, Pagination: pagination}, nil
}

// GetProject reads one thread of a project's work item with its notes,
// through GET /projects/:id/-/work_items/:work_item_iid/discussions/:discussion_id.
func GetProject(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	const op = "work_item_discussion_get"
	if err := workitemrest.RequireThread(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID, input.DiscussionID); err != nil {
		return Output{}, err
	}
	path := fmt.Sprintf(projectDiscussionPathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID))
	out, err := doThread[Output](ctx, client, http.MethodGet, path, nil)
	if err != nil {
		return Output{}, wrapRead(op, err, hintProjectThread)
	}
	return out, nil
}

// GetNamespace reads one thread of a namespace's work item with its notes,
// through GET /namespaces/:id/-/work_items/:work_item_iid/discussions/:discussion_id.
func GetNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceGetInput) (NamespaceOutput, error) {
	const op = "namespace_work_item_discussion_get"
	if err := workitemrest.RequireThread(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID, input.DiscussionID); err != nil {
		return NamespaceOutput{}, err
	}
	path := fmt.Sprintf(namespaceDiscussionPathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID))
	out, err := doThread[NamespaceOutput](ctx, client, http.MethodGet, path, nil)
	if err != nil {
		return NamespaceOutput{}, wrapRead(op, err, hintNamespaceThread)
	}
	return out, nil
}

// CreateProject starts a thread on a project's work item, through POST
// /projects/:id/-/work_items/:work_item_iid/discussions. A quick action the
// body carries is confirmed before anything is sent.
func CreateProject(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	const op = "work_item_discussion_create"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID); err != nil {
		return Output{}, err
	}
	body, err := threadCreateBody(ctx, op, input.CreateFields)
	if err != nil {
		return Output{}, err
	}
	path := fmt.Sprintf(projectDiscussionsPathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	out, err := doThread[Output](ctx, client, http.MethodPost, path, body)
	if err != nil {
		return Output{}, wrapCreate(op, err, hintProjectWorkItem)
	}
	return out, nil
}

// CreateNamespace starts a thread on a namespace's work item, through POST
// /namespaces/:id/-/work_items/:work_item_iid/discussions.
func CreateNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceCreateInput) (NamespaceOutput, error) {
	const op = "namespace_work_item_discussion_create"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID); err != nil {
		return NamespaceOutput{}, err
	}
	body, err := threadCreateBody(ctx, op, input.CreateFields)
	if err != nil {
		return NamespaceOutput{}, err
	}
	path := fmt.Sprintf(namespaceDiscussionsPathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	out, err := doThread[NamespaceOutput](ctx, client, http.MethodPost, path, body)
	if err != nil {
		return NamespaceOutput{}, wrapCreate(op, err, hintNamespaceWorkItem)
	}
	return out, nil
}

// ResolveProject resolves or reopens a thread of a project's work item,
// through PUT /projects/:id/-/work_items/:work_item_iid/discussions/:discussion_id,
// and answers the thread as GitLab left it.
func ResolveProject(ctx context.Context, client *gitlabclient.Client, input ResolveInput) (Output, error) {
	const op = "work_item_discussion_resolve"
	if err := workitemrest.RequireThread(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID, input.DiscussionID); err != nil {
		return Output{}, err
	}
	path := fmt.Sprintf(projectDiscussionPathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID))
	out, err := doThread[Output](ctx, client, http.MethodPut, path, resolveBody{Resolved: input.Resolved})
	if err != nil {
		return Output{}, wrapResolve(op, err, hintProjectThread)
	}
	return out, nil
}

// ResolveNamespace resolves or reopens a thread of a namespace's work item,
// through PUT /namespaces/:id/-/work_items/:work_item_iid/discussions/:discussion_id.
func ResolveNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceResolveInput) (NamespaceOutput, error) {
	const op = "namespace_work_item_discussion_resolve"
	if err := workitemrest.RequireThread(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID, input.DiscussionID); err != nil {
		return NamespaceOutput{}, err
	}
	path := fmt.Sprintf(namespaceDiscussionPathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID))
	out, err := doThread[NamespaceOutput](ctx, client, http.MethodPut, path, resolveBody{Resolved: input.Resolved})
	if err != nil {
		return NamespaceOutput{}, wrapResolve(op, err, hintNamespaceThread)
	}
	return out, nil
}

// ResolveGroup resolves or reopens a thread of a group's work item, through
// PUT /groups/:id/-/work_items/:work_item_iid/discussions/:discussion_id. A
// group's work items are epics, so the route answers only on a licensed
// instance.
func ResolveGroup(ctx context.Context, client *gitlabclient.Client, input GroupResolveInput) (GroupOutput, error) {
	const op = "group_work_item_discussion_resolve"
	if err := workitemrest.RequireThread(ctx, op, workitemrest.ParamGroupID, input.GroupID, input.WorkItemIID, input.DiscussionID); err != nil {
		return GroupOutput{}, err
	}
	path := fmt.Sprintf(groupDiscussionPathFormat, gl.PathEscape(input.GroupID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID))
	out, err := doThread[GroupOutput](ctx, client, http.MethodPut, path, resolveBody{Resolved: input.Resolved})
	if err != nil {
		return GroupOutput{}, wrapResolve(op, err, hintGroupWorkItem)
	}
	return out, nil
}
