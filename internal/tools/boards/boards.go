// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package boards

import (
	"context"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ---------------------------------------------------------------------------
// Shared output types
// ---------------------------------------------------------------------------.

// BoardOutput represents a GitLab issue board. Sub-objects (project, milestone,
// assignee, labels, lists) mirror the client-go gl.IssueBoard struct field for
// field on their canonical json keys (1:1 audit policy: full nested objects).
type BoardOutput struct {
	toolutil.HintableOutput
	ID              int64                 `json:"id"`
	Name            string                `json:"name"`
	Project         *ProjectOutput        `json:"project,omitempty"`
	Milestone       *MilestoneOutput      `json:"milestone,omitempty" build:"registration"`
	Assignee        *BasicUserOutput      `json:"assignee,omitempty" build:"registration"`
	Weight          *int64                `json:"weight,omitempty" build:"registration"`
	Labels          []*LabelDetailsOutput `json:"labels,omitempty" build:"registration"`
	HideBacklogList bool                  `json:"hide_backlog_list"`
	HideClosedList  bool                  `json:"hide_closed_list"`
	Lists           []BoardListOutput     `json:"lists,omitempty"`
	// Group is the group reference ee/lib/ee/api/entities/board.rb renders on a
	// board, null on one that belongs to a project.
	Group *toolutil.BasicGroupDetailsOutput `json:"group,omitempty" build:"ee"`
}

// BoardListOutput represents a single list within a board. Sub-objects (label,
// assignee, milestone, iteration, status) mirror the client-go gl.BoardList
// struct on their canonical json keys (1:1 audit policy: full nested objects).
type BoardListOutput struct {
	toolutil.HintableOutput
	ID        int64                    `json:"id"`
	Label     *LabelOutput             `json:"label,omitempty"`
	Assignee  *BoardListAssigneeOutput `json:"assignee,omitempty" tier:"premium"`
	Milestone *MilestoneOutput         `json:"milestone,omitempty" tier:"premium"`
	Iteration *IterationOutput         `json:"iteration,omitempty" tier:"premium"`
	Position  int64                    `json:"position"`
	// MaxIssueCount, MaxIssueWeight and LimitMetric are the list's
	// work-in-progress limits, which ee/lib/ee/api/entities/list.rb exposes
	// only where they are available (the board parent's wip_limits licensed
	// feature, Premium), so a Free schema does not advertise them.
	MaxIssueCount  int64 `json:"max_issue_count,omitempty" tier:"premium"`
	MaxIssueWeight int64 `json:"max_issue_weight,omitempty" tier:"premium"`
	// LimitMetric is what the list's work-in-progress limit is counted by
	// (all_metrics, issue_count or issue_weights, or null), which GitLab sends
	// on every list where those limits are available, null on a list with no
	// limit.
	LimitMetric string `json:"limit_metric,omitempty" tier:"premium"`
	// Status is the work item status a status list is for, which
	// ee/lib/ee/api/entities/list.rb sends from 19.6 on such a list only.
	Status *toolutil.WorkItemStatusOutput `json:"status,omitempty" tier:"premium"`
}

// ListBoardsOutput represents a paginated list of boards.
type ListBoardsOutput struct {
	toolutil.HintableOutput
	Boards     []BoardOutput             `json:"boards"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListBoardListsOutput represents a paginated list of board lists.
type ListBoardListsOutput struct {
	toolutil.HintableOutput
	Lists      []BoardListOutput         `json:"lists"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ---------------------------------------------------------------------------
// Converters
// ---------------------------------------------------------------------------.

// convertBoard maps a GitLab project issue board into the MCP output shape,
// surfacing the full project/milestone/assignee/label sub-objects, and the
// group reference and the weight scope read off the captured answer beside the
// SDK's decode. The weight is read there because client-go decodes the null of a
// board with no weight scope as 0, which is a scope of its own.
func convertBoard(b *gl.IssueBoard, extra toolutil.BoardExtra) BoardOutput {
	out := BoardOutput{
		ID:              b.ID,
		Name:            b.Name,
		Project:         projectOutput(b.Project),
		Milestone:       milestoneOutput(b.Milestone),
		Assignee:        basicUserOutput(b.Assignee),
		Weight:          extra.Weight,
		Labels:          labelDetailsOutputs(b.Labels),
		HideBacklogList: b.HideBacklogList,
		HideClosedList:  b.HideClosedList,
		Group:           extra.Group,
	}
	for _, l := range b.Lists {
		out.Lists = append(out.Lists, convertBoardList(l))
	}
	return out
}

// convertBoardList maps a GitLab board list into the MCP output shape,
// surfacing the full label/assignee/milestone/iteration/status sub-objects.
func convertBoardList(l *gl.BoardList) BoardListOutput {
	return BoardListOutput{
		Status:         toolutil.NewBoardListStatusOutput(l.Status),
		ID:             l.ID,
		Label:          labelOutput(l.Label),
		Assignee:       boardListAssigneeOutput(l.Assignee),
		Milestone:      milestoneOutput(l.Milestone),
		Iteration:      iterationOutput(l.Iteration),
		Position:       l.Position,
		MaxIssueCount:  l.MaxIssueCount,
		MaxIssueWeight: l.MaxIssueWeight,
		LimitMetric:    l.LimitMetric,
	}
}

// ---------------------------------------------------------------------------
// Refusals
// ---------------------------------------------------------------------------.

// The hints a refusal of a project board route carries, written from what
// GitLab answers at v19.4.1-ee (lib/api/boards.rb, lib/api/boards_responses.rb,
// the EE list create service and the roles under config/authz/roles), and for
// a status list, which the API creates from 19.6, at v19.6.1-ee.
const (
	// boardsAccessHint follows a permission refusal of a read. The four reads
	// are authorized on read_issue_board, which every role from Guest holds and
	// which ProjectPolicy withholds while the project's issues feature is
	// disabled, or limited to project members and the caller is not one.
	boardsAccessHint = "a project's issue boards follow its issues feature, which GitLab refuses while issues are disabled in the project, or limited to project members and the caller is not one"

	// boardsManageHint follows a permission refusal of a write. Board writes
	// are authorized on admin_issue_board and list writes on
	// admin_issue_board_list, which config/authz/roles/planner.yml grants, and
	// which ProjectPolicy withholds from every role while the issues feature
	// is disabled or the project or an ancestor group is archived. No license
	// is checked on any of them: a project may have several boards on every
	// tier (Project#multiple_issue_boards_available? is true), and GitLab
	// deletes a project's last board like any other.
	boardsManageHint = "managing a project's issue boards and their lists needs at least the Planner role on the project, and GitLab refuses it to every role while the project's issues feature is disabled or the project or one of its parent groups is archived"

	// listTypeLicenseHint follows the 400 an Enterprise instance answers a
	// list type its license or the project's plan lacks with
	// (EE::Boards::Lists::CreateService#license_validation_error). An iteration
	// or a status list in a personal namespace is refused in the same words
	// whatever the license includes, since GitLab keeps both to groups
	// (GitlabSubscriptions::Features::GROUP_ONLY_LICENSED_FEATURES): a licensed
	// 19.6.1 answered it for a status list, so the hint names both causes.
	listTypeLicenseHint = "assignee, milestone, iteration and status lists need GitLab Premium or Ultimate in the license or plan this project is on, and iteration and status lists also need the project to belong to a group, since GitLab refuses them in a personal namespace whatever the license includes. A label list (label_id) needs neither"

	// listScopeHint follows every other 400 of a list creation: Grape's own
	// parameter rules (a Community Edition route requires label_id, an
	// Enterprise one takes exactly one of the five, status_id among them from
	// 19.6), a target the project cannot use ("Label not found", "Status not
	// found") and a second list for one the board already has ("Label has
	// already been taken", "A list for this status already exists on the
	// board"). A status is read in the top-level group
	// (WorkItems::Statuses::Finder): one of its custom statuses when it has
	// any, and a system-defined one otherwise.
	listScopeHint = "exactly one of label_id, assignee_id, milestone_id, iteration_id or status_id must be set, GitLab before 19.6 does not take status_id, and a Community Edition instance takes label_id alone. The id must name a label, milestone or iteration this project can use (its own or a parent group's, see project.label_list and project.milestone_list), an existing user, or a status of the top-level group: a custom status where the group has them, and a system-defined one otherwise. A board holds one list per label, assignee, milestone, iteration or status, so GitLab refuses a list the board has already (project.board_list_list shows them)"

	// listTypeLicenseClause follows listScopeHint on a 400 refusing an
	// assignee, milestone, iteration or status list in words other than the
	// English license refusal. GitLab writes that refusal in the caller's
	// preferred language (API::Helpers#current_user sets Gitlab::I18n.locale
	// from it, and the message is built with _()), so listTypeLicenseRefusal
	// matches it only for a caller whose GitLab speaks English, and a licensed
	// list type refused in any other language is told about the license here.
	listTypeLicenseClause = "Assignee, milestone, iteration and status lists are refused with a 400 as well on an instance whose license or plan does not include them, and iteration and status lists in a personal namespace whatever it includes, in the language set in the caller's GitLab preferences. A label list (label_id) needs neither the license nor a group"
)

// listTypeLicenseRefusal is the fixed part of the message GitLab refuses a
// list type the license lacks with ("Assignee lists not available with your
// current license", and the same for milestone, iteration and status lists),
// and an iteration or status list in a personal namespace, when the caller's
// preferred language is English.
const listTypeLicenseRefusal = "lists not available with your current license"

// boardRefusal wraps GitLab's refusal of a project board route: a permission
// refusal, the plain 401 or 403 [toolutil.IsPermissionRefusal] recognizes,
// carries permissionHint, a 404 carries notFoundHint, and anything else
// GitLab's own message. The permission hint is keyed on the refusal rather
// than on a status, since a 403 naming an RFC 6750 code refuses the token's
// scope rather than the caller's role, and some routes answer a missing
// permission with 401.
func boardRefusal(operation string, err error, permissionHint, notFoundHint string) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(operation, err, permissionHint)
	}
	return toolutil.WrapErrWithStatusHint(operation, err, http.StatusNotFound, notFoundHint)
}

// ---------------------------------------------------------------------------
// Formatters
// ---------------------------------------------------------------------------.

// ---------------------------------------------------------------------------
// Board CRUD handlers
// ---------------------------------------------------------------------------.

// ListBoardsInput represents input for listing project issue boards. The
// offset pagination maps onto the embedded gl.ListOptions; its order_by and
// sort are not offered, since the route declares neither (issue 1670), nor
// are its keyset fields, since GitLab pages this list by offset alone.
type ListBoardsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"         jsonschema:"Project ID or path,required"`
	toolutil.PaginationInput
}

// ListBoards lists all issue boards for a project.
func ListBoards(ctx context.Context, client *gitlabclient.Client, input ListBoardsInput) (ListBoardsOutput, error) {
	if input.ProjectID == "" {
		return ListBoardsOutput{}, toolutil.WrapErrWithMessage("board_list", toolutil.ErrFieldRequired("project_id"))
	}
	opts := &gl.ListIssueBoardsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	boards, resp, err := client.GL().Boards.ListIssueBoards(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListBoardsOutput{}, boardRefusal("board_list", err, boardsAccessHint,
			"verify the project exists with project.get")
	}
	extras, err := toolutil.CapturedBoards(captured, len(boards))
	if err != nil {
		return ListBoardsOutput{}, toolutil.WrapErr("board_list", err)
	}
	out := ListBoardsOutput{Pagination: toolutil.PaginationFromResponse(resp)}
	for i, b := range boards {
		out.Boards = append(out.Boards, convertBoard(b, extras[i]))
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	toolutil.FillEmbeddedLabels(captured, &out)
	return out, nil
}

// GetBoardInput represents input for getting a single board.
type GetBoardInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	BoardID   int64                `json:"board_id" jsonschema:"Board ID,required"`
}

// GetBoard retrieves a single issue board.
func GetBoard(ctx context.Context, client *gitlabclient.Client, input GetBoardInput) (BoardOutput, error) {
	if input.ProjectID == "" {
		return BoardOutput{}, toolutil.WrapErrWithMessage("board_get", toolutil.ErrFieldRequired("project_id"))
	}
	if input.BoardID == 0 {
		return BoardOutput{}, toolutil.WrapErrWithMessage("board_get", toolutil.ErrFieldRequired("board_id"))
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	board, _, err := client.GL().Boards.GetIssueBoard(string(input.ProjectID), input.BoardID, gl.WithContext(ctx))
	if err != nil {
		return BoardOutput{}, boardRefusal("board_get", err, boardsAccessHint,
			"verify board_id with project.board_list. board_id is the global board ID, not an IID")
	}
	extra, err := toolutil.CapturedBoard(captured)
	if err != nil {
		return BoardOutput{}, toolutil.WrapErr("board_get", err)
	}
	out := convertBoard(board, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	toolutil.FillEmbeddedLabels(captured, &out)
	return out, nil
}

// CreateBoardInput represents input for creating a board.
type CreateBoardInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	Name      string               `json:"name" jsonschema:"Board name,required"`
}

// CreateBoard creates a new issue board.
func CreateBoard(ctx context.Context, client *gitlabclient.Client, input CreateBoardInput) (BoardOutput, error) {
	if input.ProjectID == "" {
		return BoardOutput{}, toolutil.WrapErrWithMessage("board_create", toolutil.ErrFieldRequired("project_id"))
	}
	if input.Name == "" {
		return BoardOutput{}, toolutil.WrapErrWithMessage("board_create", toolutil.ErrFieldRequired("name"))
	}
	opts := &gl.CreateIssueBoardOptions{
		Name: new(input.Name),
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	board, _, err := client.GL().Boards.CreateIssueBoard(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return BoardOutput{}, boardRefusal("board_create", err, boardsManageHint,
			"verify the project exists with project.get")
	}
	extra, err := toolutil.CapturedBoard(captured)
	if err != nil {
		return BoardOutput{}, toolutil.WrapErr("board_create", err)
	}
	out := convertBoard(board, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	toolutil.FillEmbeddedLabels(captured, &out)
	return out, nil
}

// UpdateBoardInput represents input for updating a board. The four scope
// fields need scoped_issue_board, which registration features open without a
// license: elsewhere GitLab updates the board and leaves the scope out, so its
// schema does not offer them (EE::Boards::UpdateService#permitted_params and
// STARTER_FEATURES_WITH_USAGE_PING in
// ee/app/models/gitlab_subscriptions/features.rb at v19.7.0-ee). Weight is a pointer because 0 is a
// scope of its own: GitLab reads only nil and -1 as no weight scope
// (EMPTY_SCOPE_STATE in ee/app/models/ee/board.rb), and an issue created on a
// board scoped to 0 gets weight 0. MilestoneID is a pointer for the same
// reason: 0 is the predefined No Milestone scope and -1 the empty one
// (Timebox::None and Timebox::Any). AssigneeID is a pointer because GitLab
// looks the assignee up by its ID and clears the scope when no user has it,
// which 0 never matches (issue 1306).
type UpdateBoardInput struct {
	ProjectID       toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	BoardID         int64                `json:"board_id" jsonschema:"Board ID,required"`
	Name            string               `json:"name,omitempty" jsonschema:"Board name"`
	AssigneeID      *int64               `json:"assignee_id,omitempty" build:"registration" jsonschema:"User ID of the assignee the board is scoped to. A scope needs Premium or Ultimate, or a self-managed Enterprise Edition on Free with registration features turned on: anywhere else GitLab ignores it. Pass 0 to remove the assignee from the scope. Omit the field to leave it untouched"`
	MilestoneID     *int64               `json:"milestone_id,omitempty" build:"registration" jsonschema:"Milestone ID the board is scoped to: 0 for issues with no milestone, -1 to remove the milestone from the scope, -2 for upcoming and -3 for started milestones. Needs what assignee_id needs. Omit the field to leave it untouched"`
	Labels          []string             `json:"labels,omitempty" build:"registration" jsonschema:"Label names the board is scoped to. Needs what assignee_id needs. Pass [] to remove every label from the scope. Omit the field to leave it untouched"`
	Weight          *int64               `json:"weight,omitempty" build:"registration" jsonschema:"Weight from 0 to 9 the board is scoped to. Needs what assignee_id needs"`
	HideBacklogList *bool                `json:"hide_backlog_list,omitempty" jsonschema:"Hide the Open list"`
	HideClosedList  *bool                `json:"hide_closed_list,omitempty" jsonschema:"Hide the Closed list"`
}

// UpdateBoard updates an existing issue board.
func UpdateBoard(ctx context.Context, client *gitlabclient.Client, input UpdateBoardInput) (BoardOutput, error) {
	if input.ProjectID == "" {
		return BoardOutput{}, toolutil.WrapErrWithMessage("board_update", toolutil.ErrFieldRequired("project_id"))
	}
	if input.BoardID == 0 {
		return BoardOutput{}, toolutil.WrapErrWithMessage("board_update", toolutil.ErrFieldRequired("board_id"))
	}
	opts := &gl.UpdateIssueBoardOptions{}
	if input.Name != "" {
		opts.Name = new(input.Name)
	}
	opts.AssigneeID = input.AssigneeID
	opts.MilestoneID = input.MilestoneID
	// Presence decides, never emptiness: [] removes every label from the scope
	// (issue 1306).
	if input.Labels != nil {
		lbls := gl.LabelOptions(input.Labels)
		opts.Labels = &lbls
	}
	if input.Weight != nil {
		opts.Weight = input.Weight
	}
	if input.HideBacklogList != nil {
		opts.HideBacklogList = input.HideBacklogList
	}
	if input.HideClosedList != nil {
		opts.HideClosedList = input.HideClosedList
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	board, _, err := client.GL().Boards.UpdateIssueBoard(string(input.ProjectID), input.BoardID, opts, gl.WithContext(ctx))
	if err != nil {
		return BoardOutput{}, boardRefusal("board_update", err, boardsManageHint,
			"verify board_id with project.board_list")
	}
	extra, err := toolutil.CapturedBoard(captured)
	if err != nil {
		return BoardOutput{}, toolutil.WrapErr("board_update", err)
	}
	out := convertBoard(board, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	toolutil.FillEmbeddedLabels(captured, &out)
	return out, nil
}

// DeleteBoardInput represents input for deleting a board.
type DeleteBoardInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	BoardID   int64                `json:"board_id" jsonschema:"Board ID,required"`
}

// DeleteBoard deletes an issue board.
func DeleteBoard(ctx context.Context, client *gitlabclient.Client, input DeleteBoardInput) error {
	if input.ProjectID == "" {
		return toolutil.WrapErrWithMessage("board_delete", toolutil.ErrFieldRequired("project_id"))
	}
	if input.BoardID == 0 {
		return toolutil.WrapErrWithMessage("board_delete", toolutil.ErrFieldRequired("board_id"))
	}
	_, err := client.GL().Boards.DeleteIssueBoard(string(input.ProjectID), input.BoardID, gl.WithContext(ctx))
	if err != nil {
		return boardRefusal("board_delete", err, boardsManageHint,
			"verify board_id with project.board_list")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Board List CRUD handlers
// ---------------------------------------------------------------------------.

// ListBoardListsInput represents input for listing board lists. The offset
// pagination maps onto the embedded gl.ListOptions; its order_by and sort are
// not offered, since the route declares neither (issue 1670), nor are its
// keyset fields, since GitLab pages this list by offset alone.
type ListBoardListsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"         jsonschema:"Project ID or path,required"`
	BoardID   int64                `json:"board_id"           jsonschema:"Board ID,required"`
	toolutil.PaginationInput
}

// ListBoardLists lists all lists in a board.
func ListBoardLists(ctx context.Context, client *gitlabclient.Client, input ListBoardListsInput) (ListBoardListsOutput, error) {
	if input.ProjectID == "" {
		return ListBoardListsOutput{}, toolutil.WrapErrWithMessage("board_list_list", toolutil.ErrFieldRequired("project_id"))
	}
	if input.BoardID == 0 {
		return ListBoardListsOutput{}, toolutil.WrapErrWithMessage("board_list_list", toolutil.ErrFieldRequired("board_id"))
	}
	opts := &gl.GetIssueBoardListsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	lists, resp, err := client.GL().Boards.GetIssueBoardLists(string(input.ProjectID), input.BoardID, opts, gl.WithContext(ctx))
	if err != nil {
		return ListBoardListsOutput{}, boardRefusal("board_list_list", err, boardsAccessHint,
			"verify project_id and board_id with project.board_list")
	}
	out := ListBoardListsOutput{Pagination: toolutil.PaginationFromResponse(resp)}
	for _, l := range lists {
		out.Lists = append(out.Lists, convertBoardList(l))
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	toolutil.FillEmbeddedLabels(captured, &out)
	return out, nil
}

// GetBoardListInput represents input for getting a single board list.
type GetBoardListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	BoardID   int64                `json:"board_id" jsonschema:"Board ID,required"`
	ListID    int64                `json:"list_id" jsonschema:"Board list ID,required"`
}

// GetBoardList retrieves a single board list.
func GetBoardList(ctx context.Context, client *gitlabclient.Client, input GetBoardListInput) (BoardListOutput, error) {
	if input.ProjectID == "" {
		return BoardListOutput{}, toolutil.WrapErrWithMessage("board_list_get", toolutil.ErrFieldRequired("project_id"))
	}
	if input.BoardID == 0 {
		return BoardListOutput{}, toolutil.WrapErrWithMessage("board_list_get", toolutil.ErrFieldRequired("board_id"))
	}
	if input.ListID == 0 {
		return BoardListOutput{}, toolutil.WrapErrWithMessage("board_list_get", toolutil.ErrFieldRequired("list_id"))
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	list, _, err := client.GL().Boards.GetIssueBoardList(string(input.ProjectID), input.BoardID, input.ListID, gl.WithContext(ctx))
	if err != nil {
		return BoardListOutput{}, boardRefusal("board_list_get", err, boardsAccessHint,
			"verify board_id and list_id with project.board_list_list")
	}
	out := convertBoardList(list)
	toolutil.FillEmbeddedUsers(captured, &out)
	toolutil.FillEmbeddedLabels(captured, &out)
	return out, nil
}

// CreateBoardListInput represents input for creating a board list. The
// assignee, milestone, iteration and status list types are tagged Premium
// because doc/api/boards.md marks them "Premium and Ultimate only": a Free
// instance creates a label list from label_id and refuses the other four. An
// iteration or a status list needs a project that belongs to a group as well,
// which that page does not say: see listTypeLicenseHint.
type CreateBoardListInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	BoardID     int64                `json:"board_id" jsonschema:"Board ID,required"`
	LabelID     int64                `json:"label_id,omitempty" jsonschema:"Label ID to create a label list"`
	AssigneeID  int64                `json:"assignee_id,omitempty" tier:"premium" jsonschema:"User ID to create an assignee list"`
	MilestoneID int64                `json:"milestone_id,omitempty" tier:"premium" jsonschema:"Milestone ID to create a milestone list"`
	IterationID int64                `json:"iteration_id,omitempty" tier:"premium" jsonschema:"Iteration ID to create an iteration list, only in a project that belongs to a group"`
	StatusID    int64                `json:"status_id,omitempty" tier:"premium" jsonschema:"Work item status ID to create a status list (GitLab 19.6 and later, only in a project that belongs to a group): the number of one of the top-level group's custom statuses where it has them, and otherwise of a system-defined status: 1 To do, 2 In progress, 3 Done, 4 Won't do, 5 Duplicate"`
}

// CreateBoardList creates a new board list.
func CreateBoardList(ctx context.Context, client *gitlabclient.Client, input CreateBoardListInput) (BoardListOutput, error) {
	if input.ProjectID == "" {
		return BoardListOutput{}, toolutil.WrapErrWithMessage("board_list_create", toolutil.ErrFieldRequired("project_id"))
	}
	if input.BoardID == 0 {
		return BoardListOutput{}, toolutil.WrapErrWithMessage("board_list_create", toolutil.ErrFieldRequired("board_id"))
	}
	opts := &gl.CreateIssueBoardListOptions{}
	if input.LabelID != 0 {
		opts.LabelID = new(input.LabelID)
	}
	if input.AssigneeID != 0 {
		opts.AssigneeID = new(input.AssigneeID)
	}
	if input.MilestoneID != 0 {
		opts.MilestoneID = new(input.MilestoneID)
	}
	if input.IterationID != 0 {
		opts.IterationID = new(input.IterationID)
	}
	if input.StatusID != 0 {
		opts.StatusID = new(input.StatusID)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	list, _, err := client.GL().Boards.CreateIssueBoardList(string(input.ProjectID), input.BoardID, opts, gl.WithContext(ctx))
	if err != nil {
		licensedType := input.AssigneeID != 0 || input.MilestoneID != 0 || input.IterationID != 0 || input.StatusID != 0
		return BoardListOutput{}, createBoardListError(err, licensedType)
	}
	out := convertBoardList(list)
	toolutil.FillEmbeddedUsers(captured, &out)
	toolutil.FillEmbeddedLabels(captured, &out)
	return out, nil
}

// createBoardListError wraps GitLab's refusal of a column creation with the
// hint its cause calls for. Every refusal of what was sent is a 400:
// API::BoardsResponses#create_list renders the service's first error with that
// status, and Grape answers its own parameter rules with it. A list type the
// license or the project's plan lacks, or the personal namespace it is asked
// for in does not take, is one of those 400s, so the license is named on a 400
// and never on a 403, which this route answers only for a caller without
// admin_issue_board_list. GitLab's English message alone says for certain that
// one of the two refused it; GitLab translates that message, so a 400 refusing
// an assignee, milestone, iteration or status list (licensedType) in any other
// words names both beside the scope, and a 400 refusing a label list, which
// neither gates, names neither.
func createBoardListError(err error, licensedType bool) error {
	if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
		if toolutil.ContainsAny(err, listTypeLicenseRefusal) {
			return toolutil.WrapErrWithHint("board_list_create", err, listTypeLicenseHint)
		}
		if licensedType {
			return toolutil.WrapErrWithHint("board_list_create", err, listScopeHint+". "+listTypeLicenseClause)
		}
		return toolutil.WrapErrWithHint("board_list_create", err, listScopeHint)
	}
	return boardRefusal("board_list_create", err, boardsManageHint,
		"verify project_id and board_id with project.board_list")
}

// UpdateBoardListInput represents input for updating (reordering) a board list.
type UpdateBoardListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	BoardID   int64                `json:"board_id" jsonschema:"Board ID,required"`
	ListID    int64                `json:"list_id" jsonschema:"Board list ID,required"`
	Position  int64                `json:"position" jsonschema:"New position of the list,required"`
}

// UpdateBoardList reorders a board list.
func UpdateBoardList(ctx context.Context, client *gitlabclient.Client, input UpdateBoardListInput) (BoardListOutput, error) {
	if input.ProjectID == "" {
		return BoardListOutput{}, toolutil.WrapErrWithMessage("board_list_update", toolutil.ErrFieldRequired("project_id"))
	}
	if input.BoardID == 0 {
		return BoardListOutput{}, toolutil.WrapErrWithMessage("board_list_update", toolutil.ErrFieldRequired("board_id"))
	}
	if input.ListID == 0 {
		return BoardListOutput{}, toolutil.WrapErrWithMessage("board_list_update", toolutil.ErrFieldRequired("list_id"))
	}
	opts := &gl.UpdateIssueBoardListOptions{
		Position: new(input.Position),
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	list, _, err := client.GL().Boards.UpdateIssueBoardList(string(input.ProjectID), input.BoardID, input.ListID, opts, gl.WithContext(ctx))
	if err != nil {
		return BoardListOutput{}, boardRefusal("board_list_update", err, boardsManageHint,
			"verify board_id and list_id with project.board_list_list. Position is 0-based and must be within the current list count")
	}
	out := convertBoardList(list)
	toolutil.FillEmbeddedUsers(captured, &out)
	toolutil.FillEmbeddedLabels(captured, &out)
	return out, nil
}

// DeleteBoardListInput represents input for deleting a board list.
type DeleteBoardListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	BoardID   int64                `json:"board_id" jsonschema:"Board ID,required"`
	ListID    int64                `json:"list_id" jsonschema:"Board list ID,required"`
}

// DeleteBoardList deletes a board list.
func DeleteBoardList(ctx context.Context, client *gitlabclient.Client, input DeleteBoardListInput) error {
	if input.ProjectID == "" {
		return toolutil.WrapErrWithMessage("board_list_delete", toolutil.ErrFieldRequired("project_id"))
	}
	if input.BoardID == 0 {
		return toolutil.WrapErrWithMessage("board_list_delete", toolutil.ErrFieldRequired("board_id"))
	}
	if input.ListID == 0 {
		return toolutil.WrapErrWithMessage("board_list_delete", toolutil.ErrFieldRequired("list_id"))
	}
	_, err := client.GL().Boards.DeleteIssueBoardList(string(input.ProjectID), input.BoardID, input.ListID, gl.WithContext(ctx))
	if err != nil {
		return boardRefusal("board_list_delete", err, boardsManageHint,
			"verify board_id and list_id with project.board_list_list")
	}
	return nil
}
