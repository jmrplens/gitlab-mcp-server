// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupmembers

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The member routes ee/lib/ee/api/members.rb mounts for a group in GitLab's
// Enterprise Edition that client-go models none of: the LDAP access level
// override, the approval of members awaiting it, the pending members, a
// user's membership state, and a billable member's memberships through an
// invited group. Every request is built here.
const (
	memberOverridePathFormat   = "groups/%s/members/%d/override"
	memberApprovePathFormat    = "groups/%s/members/%d/approve"
	memberApproveAllPathFormat = "groups/%s/members/approve_all"
	pendingMembersPathFormat   = "groups/%s/pending_members"
	memberStatePathFormat      = "groups/%s/members/%d/state"
	billableIndirectPathFormat = "groups/%s/billable_members/%d/indirect"
)

// The hints a refused member request carries. The approval routes answer 400
// to three things: a subgroup, a caller without the Owner role, and a write
// with no membership awaiting approval to act on, which GitLab names "No
// memberships found". None of them is about a license, which GitLab does not
// check there. The override of a member who is not LDAP-synced is answered 403
// or 404.
const (
	topLevelOwnerHint    = "this works on a top-level group only and needs the Owner role on it (GitLab answers 400 otherwise)"
	noMembershipHint     = "no membership was in the state this changes, so nothing was changed; list those awaiting approval with group.group_pending_member_list"
	overrideHint         = "the override applies to a member GitLab synced from an LDAP group link only; verify user_id with group.group_member_get, and it needs the Owner role and GitLab Premium or Ultimate"
	billableIndirectHint = "this works on a top-level group only and needs the Owner role on it; verify user_id with group.group_billable_members_list, and GitLab answers 404 for a user who is not a billable member"
	memberStateValues    = "awaiting or active"
)

// OverrideInput names the member whose LDAP access level override is set or
// removed.
type OverrideInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	UserID  int64                `json:"user_id" jsonschema:"User ID of the member,required"`
}

// ApproveInput names the membership to approve.
type ApproveInput struct {
	GroupID  toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path of a top-level group,required"`
	MemberID int64                `json:"member_id" jsonschema:"ID of the membership awaiting approval, the id group.group_pending_member_list answers,required"`
}

// ApproveAllInput names the top-level group whose pending members are all
// approved.
type ApproveAllInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path of a top-level group,required"`
}

// PendingListInput names the top-level group whose pending members are
// listed.
type PendingListInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path of a top-level group,required"`
	toolutil.PaginationInput
}

// StateUpdateInput sets a user's membership state across a group's
// hierarchy.
type StateUpdateInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path of a top-level group,required"`
	UserID  int64                `json:"user_id" jsonschema:"User ID whose memberships change state,required"`
	State   string               `json:"state" jsonschema:"New state of the user's memberships: awaiting (held for approval, no seat) or active,required"`
}

// BillableIndirectInput names the billable member whose indirect memberships
// are listed.
type BillableIndirectInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path of a top-level group,required"`
	UserID  int64                `json:"user_id" jsonschema:"User ID of the billable member,required"`
	toolutil.PaginationInput
}

// PendingMemberOutput is one member awaiting approval, or one invited by
// email without an account, as GitLab's API::Entities::PendingMember exposes
// it. The name, username and web URL are absent for an invitation.
type PendingMemberOutput struct {
	ID        int64  `json:"id"`
	Name      string `json:"name,omitempty"`
	Username  string `json:"username,omitempty"`
	Email     string `json:"email,omitempty"`
	WebURL    string `json:"web_url,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
	Invited   bool   `json:"invited"`
	Approved  bool   `json:"approved"`
}

// PendingMembersOutput is a page of a group's pending members.
type PendingMembersOutput struct {
	toolutil.HintableOutput
	Members    []PendingMemberOutput     `json:"members"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// memberStateBody is the PUT body of a membership state.
type memberStateBody struct {
	State string `json:"state"`
}

// requireGroup checks the group a member action names.
func requireGroup(ctx context.Context, op string, groupID toolutil.StringOrInt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if groupID == "" {
		return toolutil.ErrRequiredString(op, "group_id")
	}
	return nil
}

// requireGroupID checks the group and one numeric identifier a member action
// names.
func requireGroupID(ctx context.Context, op string, groupID toolutil.StringOrInt, field string, id int64) error {
	if err := requireGroup(ctx, op, groupID); err != nil {
		return err
	}
	if id <= 0 {
		return toolutil.ErrRequiredInt64(op, field)
	}
	return nil
}

// doOverride sends the override's POST or DELETE and decodes the member it
// answers with the keys client-go's GroupMember omits.
func doOverride(ctx context.Context, client *gitlabclient.Client, method, path string) (Output, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(method, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, err
	}
	member := new(gl.GroupMember)
	if _, err = client.GL().Do(req, member); err != nil {
		return Output{}, err
	}
	extra, err := toolutil.CapturedMember(captured)
	if err != nil {
		return Output{}, err
	}
	out := convertMember(member, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// overrideWrap wraps a refused override with the hint that names the members
// it applies to.
func overrideWrap(op string, err error) error {
	if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, overrideHint)
	}
	return toolutil.WrapErrWithMessage(op, err)
}

// SetOverride lets a member's access level differ from the one LDAP group
// sync gives, through POST /groups/:id/members/:user_id/override.
func SetOverride(ctx context.Context, client *gitlabclient.Client, input OverrideInput) (Output, error) {
	const op = "group_member_override_set"
	if err := requireGroupID(ctx, op, input.GroupID, "user_id", input.UserID); err != nil {
		return Output{}, err
	}
	out, err := doOverride(ctx, client, http.MethodPost, fmt.Sprintf(memberOverridePathFormat, gl.PathEscape(string(input.GroupID)), input.UserID))
	if err != nil {
		return Output{}, overrideWrap(op, err)
	}
	return out, nil
}

// RemoveOverride returns a member's access level to the one LDAP group sync
// gives, through DELETE /groups/:id/members/:user_id/override.
func RemoveOverride(ctx context.Context, client *gitlabclient.Client, input OverrideInput) (Output, error) {
	const op = "group_member_override_remove"
	if err := requireGroupID(ctx, op, input.GroupID, "user_id", input.UserID); err != nil {
		return Output{}, err
	}
	out, err := doOverride(ctx, client, http.MethodDelete, fmt.Sprintf(memberOverridePathFormat, gl.PathEscape(string(input.GroupID)), input.UserID))
	if err != nil {
		return Output{}, overrideWrap(op, err)
	}
	return out, nil
}

// sendNoContent sends a request GitLab answers with no body, wrapping a
// refusal with the hint the three approval writes share.
func sendNoContent(ctx context.Context, client *gitlabclient.Client, op, method, path string, body any) error {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) && toolutil.ContainsAny(err, "No memberships found") {
			return toolutil.WrapErrWithHint(op, err, noMembershipHint)
		}
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsHTTPStatus(err, http.StatusNotFound) ||
			toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsPermissionRefusal(err) {
			return toolutil.WrapErrWithHint(op, err, topLevelOwnerHint)
		}
		return toolutil.WrapErrWithMessage(op, err)
	}
	return nil
}

// Approve activates one membership awaiting approval, with the user's other
// memberships in the group's hierarchy, through PUT
// /groups/:id/members/:member_id/approve.
func Approve(ctx context.Context, client *gitlabclient.Client, input ApproveInput) (toolutil.VoidOutput, error) {
	const op = "group_member_approve"
	if err := requireGroupID(ctx, op, input.GroupID, "member_id", input.MemberID); err != nil {
		return toolutil.VoidOutput{}, err
	}
	if err := sendNoContent(ctx, client, op, http.MethodPut, fmt.Sprintf(memberApprovePathFormat, gl.PathEscape(string(input.GroupID)), input.MemberID), nil); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: "success", Message: fmt.Sprintf("Approved membership %d in group %s.", input.MemberID, input.GroupID)}, nil
}

// ApproveAll activates every membership awaiting approval in a top-level
// group's hierarchy, through POST /groups/:id/members/approve_all.
func ApproveAll(ctx context.Context, client *gitlabclient.Client, input ApproveAllInput) (toolutil.VoidOutput, error) {
	const op = "group_member_approve_all"
	if err := requireGroup(ctx, op, input.GroupID); err != nil {
		return toolutil.VoidOutput{}, err
	}
	if err := sendNoContent(ctx, client, op, http.MethodPost, fmt.Sprintf(memberApproveAllPathFormat, gl.PathEscape(string(input.GroupID))), nil); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: "success", Message: fmt.Sprintf("Approved every pending membership in group %s.", input.GroupID)}, nil
}

// UpdateState sets a user's memberships across a top-level group's hierarchy
// to awaiting or active, through PUT /groups/:id/members/:user_id/state.
func UpdateState(ctx context.Context, client *gitlabclient.Client, input StateUpdateInput) (toolutil.VoidOutput, error) {
	const op = "group_member_state_update"
	if err := requireGroupID(ctx, op, input.GroupID, "user_id", input.UserID); err != nil {
		return toolutil.VoidOutput{}, err
	}
	if input.State != "awaiting" && input.State != "active" {
		return toolutil.VoidOutput{}, fmt.Errorf("%s: state %q is not %s", op, input.State, memberStateValues)
	}
	path := fmt.Sprintf(memberStatePathFormat, gl.PathEscape(string(input.GroupID)), input.UserID)
	if err := sendNoContent(ctx, client, op, http.MethodPut, path, &memberStateBody{State: input.State}); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: "success", Message: fmt.Sprintf("Set the memberships of user %d in group %s to %s.", input.UserID, input.GroupID, input.State)}, nil
}

// ListPending lists a page of the members awaiting approval and the email
// invitations without an account of a top-level group and its hierarchy,
// through GET /groups/:id/pending_members.
func ListPending(ctx context.Context, client *gitlabclient.Client, input PendingListInput) (PendingMembersOutput, error) {
	const op = "group_pending_member_list"
	if err := requireGroup(ctx, op, input.GroupID); err != nil {
		return PendingMembersOutput{}, err
	}
	opts := &gl.ListOptions{}
	toolutil.ApplyListOptions(opts, input.PaginationInput, toolutil.KeysetPaginationInput{})
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(pendingMembersPathFormat, gl.PathEscape(string(input.GroupID))), opts, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return PendingMembersOutput{}, toolutil.WrapErr(op, err)
	}
	var members []*PendingMemberOutput
	resp, err := client.GL().Do(req, &members)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsPermissionRefusal(err) {
			return PendingMembersOutput{}, toolutil.WrapErrWithHint(op, err, topLevelOwnerHint)
		}
		return PendingMembersOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, "verify group_id with group.get")
	}
	out := PendingMembersOutput{Members: make([]PendingMemberOutput, 0, len(members)), Pagination: toolutil.PaginationFromResponse(resp)}
	for _, m := range members {
		if m != nil {
			out.Members = append(out.Members, *m)
		}
	}
	return out, nil
}

// ListBillableIndirect lists a page of the memberships a billable member of a
// top-level group holds through an invited group, through GET
// /groups/:id/billable_members/:user_id/indirect.
// group.group_billable_member_memberships_list lists the direct ones.
func ListBillableIndirect(ctx context.Context, client *gitlabclient.Client, input BillableIndirectInput) (BillableMembershipsOutput, error) {
	const op = "group_billable_member_indirect_list"
	if err := requireGroupID(ctx, op, input.GroupID, "user_id", input.UserID); err != nil {
		return BillableMembershipsOutput{}, err
	}
	opts := &gl.ListOptions{}
	toolutil.ApplyListOptions(opts, input.PaginationInput, toolutil.KeysetPaginationInput{})
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(billableIndirectPathFormat, gl.PathEscape(string(input.GroupID)), input.UserID), opts, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return BillableMembershipsOutput{}, toolutil.WrapErr(op, err)
	}
	var memberships []*gl.BillableUserMembership
	resp, err := client.GL().Do(req, &memberships)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return BillableMembershipsOutput{}, toolutil.WrapErrWithHint(op, err, billableIndirectHint)
		}
		return BillableMembershipsOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	out := BillableMembershipsOutput{Memberships: make([]BillableMembershipOutput, 0, len(memberships)), Pagination: toolutil.PaginationFromResponse(resp)}
	for _, m := range memberships {
		if m != nil {
			out.Memberships = append(out.Memberships, convertBillableMembership(m))
		}
	}
	return out, nil
}
