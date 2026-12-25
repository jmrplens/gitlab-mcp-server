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

// MemberDirectListInput names the group whose direct members are listed and
// the filters GET /groups/:id/members takes. It has no order_by or sort:
// that route declares neither and GitLab never reads them there, so an
// ordering sent to it would be dropped without an error.
type MemberDirectListInput struct {
	GroupID      toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Query        string               `json:"query,omitempty"          jsonschema:"Filter members by name or username"`
	UserIDs      []int64              `json:"user_ids,omitempty"       jsonschema:"Filter the result to the given user IDs"`
	ShowSeatInfo *bool                `json:"show_seat_info,omitempty" jsonschema:"Include seat information for each member (Premium/Ultimate)"`
	SkipUsers    []int64              `json:"skip_users,omitempty"     jsonschema:"Leave out the members with these user IDs. Only a GitLab Enterprise Edition instance applies it, and Community Edition ignores it and lists every member"`

	WithSAMLIdentity bool `json:"with_saml_identity,omitempty" tier:"premium" jsonschema:"Limit to the members with a linked SAML identity (Premium/Ultimate). It takes a group with SAML single sign-on and a caller who may see its identities, such as an Owner: GitLab ignores the filter otherwise and lists every member"`
	toolutil.PaginationInput
}

// memberDirectListOptions builds the query of the direct members listing:
// the page and the three filters, and nothing else.
func memberDirectListOptions(input MemberDirectListInput) *gl.ListGroupMembersOptions {
	opts := &gl.ListGroupMembersOptions{ShowSeatInfo: input.ShowSeatInfo}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Query != "" {
		opts.Query = new(input.Query)
	}
	if len(input.UserIDs) > 0 {
		opts.UserIDs = &input.UserIDs
	}
	return opts
}

// MemberDirectList lists a page of a group's direct members, through
// Groups.ListGroupMembers (GET /groups/:id/members). group.members lists
// every member, the inherited ones included, through GET
// /groups/:id/members/all; this action leaves out a member who reaches the
// group only through an ancestor or an invited group.
func MemberDirectList(ctx context.Context, client *gitlabclient.Client, input MemberDirectListInput) (MemberListOutput, error) {
	const op = "group_member_direct_list"
	if err := ctx.Err(); err != nil {
		return MemberListOutput{}, err
	}
	if input.GroupID == "" {
		return MemberListOutput{}, toolutil.ErrRequiredString(op, paramGroupID)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	members, resp, err := client.GL().Groups.ListGroupMembers(string(input.GroupID), memberDirectListOptions(input), gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"skip_users": input.SkipUsers, "with_saml_identity": input.WithSAMLIdentity}))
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
	toolutil.FillEmbeddedUsers(captured, &out)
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
