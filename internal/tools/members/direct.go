// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package members

import (
	"context"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opDirectList is the operation the direct member listing wraps its errors
// with.
const opDirectList = "projectMemberDirectList"

// DirectListInput defines parameters for listing a project's direct members.
// GET /projects/:id/members declares no ordering, so none is offered.
type DirectListInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"               jsonschema:"Project ID or URL-encoded path,required"`
	Query        string               `json:"query,omitempty"          jsonschema:"Filter members by name, email or username"`
	UserIDs      []int64              `json:"user_ids,omitempty"       jsonschema:"Filter the results to only the listed user IDs"`
	SkipUsers    []int64              `json:"skip_users,omitempty"     build:"ee" jsonschema:"Leave these user IDs out of the results. Needs GitLab Enterprise Edition"`
	ShowSeatInfo bool                 `json:"show_seat_info,omitempty" build:"ee" jsonschema:"Include seat usage information (is_using_seat) for each member. Needs GitLab Enterprise Edition"`
	toolutil.PaginationInput
}

// ListDirect retrieves the members of a project itself, without the ones it
// inherits from its parent groups, through GET /projects/:id/members, which
// client-go models as ProjectMembers.ListProjectMembers. project.members
// lists the inherited ones too.
func ListDirect(ctx context.Context, client *gitlabclient.Client, input DirectListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return ListOutput{}, toolutil.ErrRequiredString(opDirectList, paramProjectID)
	}
	opts := &gl.ListProjectMembersOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Query != "" {
		opts.Query = new(input.Query)
	}
	if input.ShowSeatInfo {
		opts.ShowSeatInfo = new(true)
	}
	if len(input.UserIDs) > 0 {
		opts.UserIDs = &input.UserIDs
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	members, resp, err := client.GL().ProjectMembers.ListProjectMembers(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"skip_users": input.SkipUsers}))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint(opDirectList, err, http.StatusNotFound,
			"verify project_id with project.get; this lists the project's own members, and project.members adds the ones inherited from parent groups")
	}
	extras, err := toolutil.CapturedMembers(captured, len(members))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(opDirectList, err)
	}
	out := ListOutput{Members: make([]Output, len(members)), Pagination: toolutil.PaginationFromResponse(resp)}
	for i, m := range members {
		out.Members[i] = ToOutput(m, extras[i])
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}
