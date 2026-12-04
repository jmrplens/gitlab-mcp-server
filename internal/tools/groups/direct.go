// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groups

import (
	"context"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// MemberDirectList lists a page of a group's direct members, through
// Groups.ListGroupMembers (GET /groups/:id/members). group.members lists
// every member, the inherited ones included, through GET
// /groups/:id/members/all; this action leaves out a member who reaches the
// group only through an ancestor or an invited group.
func MemberDirectList(ctx context.Context, client *gitlabclient.Client, input MembersListInput) (MemberListOutput, error) {
	const op = "group_member_direct_list"
	if err := ctx.Err(); err != nil {
		return MemberListOutput{}, err
	}
	if input.GroupID == "" {
		return MemberListOutput{}, toolutil.ErrRequiredString(op, paramGroupID)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	members, resp, err := client.GL().Groups.ListGroupMembers(string(input.GroupID), membersListOptions(input), gl.WithContext(ctx))
	if err != nil {
		return MemberListOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify group_id with group.get; private group membership requires the caller to be a member")
	}
	extras, err := toolutil.CapturedMembers(captured, len(members))
	if err != nil {
		return MemberListOutput{}, toolutil.WrapErr(op, err)
	}
	out := MemberListOutput{Members: make([]MemberOutput, len(members)), Pagination: toolutil.PaginationFromResponse(resp)}
	for i, m := range members {
		out.Members[i] = MemberToOutput(m, extras[i])
	}
	return out, nil
}

// SubgroupDirectList lists a page of a group's direct subgroups, through
// Groups.ListSubGroups (GET /groups/:id/subgroups). group.subgroups lists the
// descendant groups at every depth through GET /groups/:id/descendant_groups;
// the two routes take the same filters.
func SubgroupDirectList(ctx context.Context, client *gitlabclient.Client, input SubgroupsListInput) (ListOutput, error) {
	const op = "group_subgroup_direct_list"
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.GroupID == "" {
		return ListOutput{}, toolutil.ErrRequiredString(op, paramGroupID)
	}
	opts, err := subgroupsListOptions(input)
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	groups, resp, err := client.GL().Groups.ListSubGroups(string(input.GroupID), (*gl.ListSubGroupsOptions)(opts), gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify group_id with group.get; this lists the direct subgroups only, group.subgroups lists every descendant")
	}
	return groupListOutput(op, groups, resp, captured)
}
