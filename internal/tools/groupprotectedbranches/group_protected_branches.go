// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupprotectedbranches

import (
	"context"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// AccessLevelOutput represents an access description for a group protected
// branch. GitLab sends member_role_id and member_role_name on an entry that
// grants a custom role, which needs an Ultimate license
// (ee/lib/ee/api/entities/protected_ref_access.rb). client-go does not model
// the name, so it is read off the captured response
// (toolutil.GroupProtectedBranchExtra).
type AccessLevelOutput struct {
	ID                     int64  `json:"id"`
	AccessLevel            int    `json:"access_level"`
	AccessLevelDescription string `json:"access_level_description"`
	DeployKeyID            int64  `json:"deploy_key_id,omitempty"`
	UserID                 int64  `json:"user_id,omitempty"`
	GroupID                int64  `json:"group_id,omitempty"`
	MemberRoleID           int64  `json:"member_role_id,omitempty" tier:"ultimate"`
	MemberRoleName         string `json:"member_role_name,omitempty" tier:"ultimate"`
}

// Output represents a single group-level protected branch. report is what a
// write found comparing the rule with what it was asked for, which the Markdown
// writes and marks the answer with. A read has none.
type Output struct {
	toolutil.HintableOutput
	ID                        int64               `json:"id"`
	Name                      string              `json:"name"`
	PushAccessLevels          []AccessLevelOutput `json:"push_access_levels"`
	MergeAccessLevels         []AccessLevelOutput `json:"merge_access_levels"`
	UnprotectAccessLevels     []AccessLevelOutput `json:"unprotect_access_levels"`
	AllowForcePush            bool                `json:"allow_force_push"`
	CodeOwnerApprovalRequired bool                `json:"code_owner_approval_required"`

	report *toolutil.ProtectedRefReport
}

// ListOutput holds a paginated list of group protected branches.
type ListOutput struct {
	toolutil.HintableOutput
	Branches   []Output                  `json:"branches"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// toAccessLevels converts one access level array, with the custom role name of
// each entry taken from the captured extra at the same index.
func toAccessLevels(src []*gl.GroupBranchAccessDescription, extras []toolutil.ProtectedRefAccessExtra) []AccessLevelOutput {
	out := make([]AccessLevelOutput, len(src))
	for i, a := range src {
		out[i] = AccessLevelOutput{
			ID:                     a.ID,
			AccessLevel:            int(a.AccessLevel),
			AccessLevelDescription: a.AccessLevelDescription,
			DeployKeyID:            a.DeployKeyID,
			UserID:                 a.UserID,
			GroupID:                a.GroupID,
			MemberRoleID:           a.MemberRoleID,
			MemberRoleName:         toolutil.MemberRoleNameAt(extras, i),
		}
	}
	return out
}

// toOutput converts a group protected branch, taking the custom role names of
// its access levels from what the capture read beside the SDK's decode.
func toOutput(b *gl.GroupProtectedBranch, extra toolutil.GroupProtectedBranchExtra) Output {
	return Output{
		ID:                        b.ID,
		Name:                      b.Name,
		PushAccessLevels:          toAccessLevels(b.PushAccessLevels, extra.PushAccessLevels),
		MergeAccessLevels:         toAccessLevels(b.MergeAccessLevels, extra.MergeAccessLevels),
		UnprotectAccessLevels:     toAccessLevels(b.UnprotectAccessLevels, extra.UnprotectAccessLevels),
		AllowForcePush:            b.AllowForcePush,
		CodeOwnerApprovalRequired: b.CodeOwnerApprovalRequired,
	}
}

// NewBranchPermissionInput is a permission entry of the protect operation: what
// [BranchPermissionInput] is without the id and _destroy, which name an entry a
// rule already has. The route declares both for a new rule too, answers a bare
// 404 to the id, and drops the entry _destroy marks.
type NewBranchPermissionInput struct {
	MemberRoleID *int64 `json:"member_role_id,omitempty" jsonschema:"Custom member role ID (Ultimate only)" tier:"ultimate"`
	AccessLevel  *int   `json:"access_level,omitempty"   jsonschema:"Role granted the access"`
}

// BranchPermissionInput represents a permission entry of the update operation.
// A custom member role needs an Ultimate license
// (doc/api/group_protected_branches.md).
//
// The route declares user_id, group_id and deploy_key_id too, since it shares
// its params with the project's, and a group's rule takes none of the three:
// "Group protected branches accept only access_level and member_role_id"
// (ee/lib/ee/api/helpers/protected_branches_helpers.rb).
type BranchPermissionInput struct {
	ID           *int64 `json:"id,omitempty"             jsonschema:"ID of an existing entry, which the rule lists, to change or to remove"`
	MemberRoleID *int64 `json:"member_role_id,omitempty" jsonschema:"Custom member role ID (Ultimate only)" tier:"ultimate"`
	AccessLevel  *int   `json:"access_level,omitempty"   jsonschema:"Role granted the access"`
	Destroy      *bool  `json:"_destroy,omitempty"       jsonschema:"Set true to remove the entry that id names"`
}

// ListInput defines parameters for the List action which retrieves group-level
// protected branches. It supports offset pagination alone, since GitLab pages
// this list by offset.
type ListInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Search  string               `json:"search,omitempty"   jsonschema:"Search by branch name"`
	toolutil.PaginationInput
}

// GetInput defines parameters for the Get action which retrieves a single group-level protected branch.
type GetInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Branch  string               `json:"branch"   jsonschema:"Branch name or wildcard,required"`
}

// ProtectInput defines parameters for the Protect action which creates a group-level protected branch rule.
type ProtectInput struct {
	GroupID                   toolutil.StringOrInt       `json:"group_id"                            jsonschema:"Group ID or URL-encoded path,required"`
	Name                      string                     `json:"name"                                jsonschema:"Branch name or wildcard to protect,required"`
	PushAccessLevel           *int                       `json:"push_access_level,omitempty"         jsonschema:"Role allowed to push"`
	MergeAccessLevel          *int                       `json:"merge_access_level,omitempty"        jsonschema:"Role allowed to merge"`
	UnprotectAccessLevel      *int                       `json:"unprotect_access_level,omitempty"    jsonschema:"Role allowed to unprotect. GitLab stores and answers it, and it restricts nobody on a group's rule"`
	AllowForcePush            *bool                      `json:"allow_force_push,omitempty"          jsonschema:"Allow force push"`
	CodeOwnerApprovalRequired *bool                      `json:"code_owner_approval_required,omitempty" jsonschema:"Require code owner approval"`
	AllowedToPush             []NewBranchPermissionInput `json:"allowed_to_push,omitempty"           jsonschema:"Who may push, one role per entry. The most permissive entry wins, so access level 0 closes nothing beside another entry"`
	AllowedToMerge            []NewBranchPermissionInput `json:"allowed_to_merge,omitempty"          jsonschema:"Who may merge, one role per entry. The most permissive entry wins, so access level 0 closes nothing beside another entry"`
	AllowedToUnprotect        []NewBranchPermissionInput `json:"allowed_to_unprotect,omitempty"      jsonschema:"Who may unprotect, one role per entry. GitLab stores and answers them, and they restrict nobody on a group's rule"`
}

// UnknownFieldHint implements [toolutil.UnknownFieldHinter].
func (ProtectInput) UnknownFieldHint(field string) string {
	return toolutil.NewProtectedRefEntryHint(field, actionUpdate)
}

// UpdateInput defines parameters for the Update action which modifies a group-level protected branch rule.
//
// It has no name, although the route declares one for a new name and client-go
// sends it: the route's path is protected_branches/:name, and Grape gives a
// param of the path over one of the body, so a name here renames nothing.
type UpdateInput struct {
	GroupID                   toolutil.StringOrInt    `json:"group_id"                            jsonschema:"Group ID or URL-encoded path,required"`
	Branch                    string                  `json:"branch"                              jsonschema:"Branch name or wildcard,required"`
	AllowForcePush            *bool                   `json:"allow_force_push,omitempty"          jsonschema:"Allow force push"`
	CodeOwnerApprovalRequired *bool                   `json:"code_owner_approval_required,omitempty" jsonschema:"Require code owner approval"`
	AllowedToPush             []BranchPermissionInput `json:"allowed_to_push,omitempty"           jsonschema:"Roles to add to who may push, entries to change by id, or to remove by id with _destroy. An added role narrows nothing while an older entry is wider"`
	AllowedToMerge            []BranchPermissionInput `json:"allowed_to_merge,omitempty"          jsonschema:"Roles to add to who may merge, entries to change by id, or to remove by id with _destroy. An added role narrows nothing while an older entry is wider"`
	AllowedToUnprotect        []BranchPermissionInput `json:"allowed_to_unprotect,omitempty"      jsonschema:"Roles to add to who may unprotect, entries to change by id, or to remove by id with _destroy. GitLab stores and answers them, and they restrict nobody on a group's rule"`
	UnprotectAccessLevel      *int                    `json:"unprotect_access_level,omitempty"    jsonschema:"Role allowed to unprotect the branch as well (30=Developer, 40=Maintainer, 60=Admin on GitLab Self-Managed). GitLab adds it to the roles the rule already has and refuses one it has. To replace a role, remove the old entry in the same call, with its id and _destroy in allowed_to_unprotect. It restricts nobody on a group's rule"`
}

// UnprotectInput defines parameters for the Unprotect action which removes a group-level protected branch rule.
type UnprotectInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Branch  string               `json:"branch"   jsonschema:"Branch name or wildcard to unprotect,required"`
}

func toBranchPermissions(input []BranchPermissionInput) *[]*gl.GroupBranchPermissionOptions {
	if len(input) == 0 {
		return nil
	}
	perms := make([]*gl.GroupBranchPermissionOptions, len(input))
	for i, p := range input {
		o := &gl.GroupBranchPermissionOptions{
			ID:           p.ID,
			MemberRoleID: p.MemberRoleID,
			Destroy:      p.Destroy,
		}
		if p.AccessLevel != nil {
			v := gl.AccessLevelValue(*p.AccessLevel)
			o.AccessLevel = &v
		}
		perms[i] = o
	}
	return &perms
}

// List retrieves all group-level protected branches.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.GroupID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("group_id")
	}
	opts := &gl.ListGroupProtectedBranchesOptions{}
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	branches, resp, err := client.GL().GroupProtectedBranches.ListProtectedBranches(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("listGroupProtectedBranches", err, http.StatusForbidden,
			"requires Owner role + Premium/Ultimate; verify group_id with group.list; group protected branches cascade to all projects in the group")
	}
	extras, err := toolutil.CapturedGroupProtectedBranches(captured, len(branches))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("listGroupProtectedBranches", err)
	}
	out := make([]Output, len(branches))
	for i, b := range branches {
		out[i] = toOutput(b, extras[i])
	}
	return ListOutput{
		Branches:   out,
		Pagination: toolutil.PaginationFromResponse(resp),
	}, nil
}

// Get retrieves a single group-level protected branch.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.GroupID == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	if input.Branch == "" {
		return Output{}, toolutil.ErrFieldRequired("branch")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	b, _, err := client.GL().GroupProtectedBranches.GetProtectedBranch(string(input.GroupID), input.Branch, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("getGroupProtectedBranch", err, http.StatusNotFound,
			"verify group_id and name (branch name or wildcard like 'release/*'); name supports wildcards but matching is exact. Use group.protected_branch_list to enumerate")
	}
	extra, err := toolutil.CapturedGroupProtectedBranch(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("getGroupProtectedBranch", err)
	}
	return toOutput(b, extra), nil
}

// Protect creates a new group-level protected branch rule. The rule GitLab
// answers is compared with what was asked ([protectionAsked.compare]), and so
// is one the group already had.
func Protect(ctx context.Context, client *gitlabclient.Client, input ProtectInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.GroupID == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	if input.Name == "" {
		return Output{}, toolutil.ErrFieldRequired("name")
	}
	asked := input.asked()
	opts := &gl.ProtectGroupRepositoryBranchesOptions{
		Name:                      new(input.Name),
		AllowForcePush:            input.AllowForcePush,
		CodeOwnerApprovalRequired: input.CodeOwnerApprovalRequired,
		AllowedToPush:             toBranchPermissions(asked.pushEntries),
		AllowedToMerge:            toBranchPermissions(asked.mergeEntries),
		AllowedToUnprotect:        toBranchPermissions(asked.unprotectEntries),
	}
	if input.PushAccessLevel != nil {
		v := gl.AccessLevelValue(*input.PushAccessLevel)
		opts.PushAccessLevel = &v
	}
	if input.MergeAccessLevel != nil {
		v := gl.AccessLevelValue(*input.MergeAccessLevel)
		opts.MergeAccessLevel = &v
	}
	if input.UnprotectAccessLevel != nil {
		v := gl.AccessLevelValue(*input.UnprotectAccessLevel)
		opts.UnprotectAccessLevel = &v
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	b, _, err := client.GL().GroupProtectedBranches.ProtectRepositoryBranches(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusConflict) {
			return protectedBranchAlreadyExists(ctx, client, input, err)
		}
		return Output{}, toolutil.WrapErrWithStatusHint("protectGroupBranch", err, http.StatusBadRequest,
			"requires Owner + Premium/Ultimate; name supports wildcards (e.g. 'release/*'); push_access_level and merge_access_level: 0=No one, 30=Developer, 40=Maintainer, 60=Admin; allow_force_push=false recommended")
	}
	extra, err := toolutil.CapturedGroupProtectedBranch(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("protectGroupBranch", err)
	}
	return asked.compare(toolutil.ProtectedRefCreated, toOutput(b, extra)), nil
}

// Update modifies a group-level protected branch rule. The rule GitLab answers
// is compared with what was asked, as [Protect] does.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.GroupID == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	if input.Branch == "" {
		return Output{}, toolutil.ErrFieldRequired("branch")
	}
	asked := input.asked()
	if err := toolutil.CheckProtectedRefEntries("updateGroupProtectedBranch", asked.lists(Output{})...); err != nil {
		return Output{}, err
	}
	opts := &gl.UpdateGroupProtectedBranchOptions{
		AllowForcePush:            input.AllowForcePush,
		CodeOwnerApprovalRequired: input.CodeOwnerApprovalRequired,
		AllowedToPush:             toBranchPermissions(input.AllowedToPush),
		AllowedToMerge:            toBranchPermissions(input.AllowedToMerge),
		AllowedToUnprotect:        toBranchPermissions(input.AllowedToUnprotect),
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	b, _, err := client.GL().GroupProtectedBranches.UpdateProtectedBranch(string(input.GroupID), input.Branch, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"unprotect_access_level": input.UnprotectAccessLevel}))
	if err != nil {
		if toolutil.IsProtectedRefEntryTaken(err) {
			return Output{}, toolutil.WrapErrWithHint("updateGroupProtectedBranch", err, toolutil.ProtectedRefEntryTakenHint(actionGet))
		}
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return Output{}, toolutil.WrapErrWithHint("updateGroupProtectedBranch", err,
				toolutil.ProtectedRefNotFoundHint(actionGet, actionProtect, asked.lists(Output{})...))
		}
		return Output{}, toolutil.WrapErrWithStatusHint("updateGroupProtectedBranch", err, http.StatusBadRequest,
			"verify name with group.protected_branch_list; partial updates merge with existing config. Unset fields keep current values; provide _destroy=true to remove access level entries")
	}
	extra, err := toolutil.CapturedGroupProtectedBranch(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("updateGroupProtectedBranch", err)
	}
	return asked.compare(toolutil.ProtectedRefUpdated, toOutput(b, extra)), nil
}

// Unprotect removes a group-level protected branch rule.
func Unprotect(ctx context.Context, client *gitlabclient.Client, input UnprotectInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.GroupID == "" {
		return toolutil.ErrFieldRequired("group_id")
	}
	if input.Branch == "" {
		return toolutil.ErrFieldRequired("branch")
	}
	_, err := client.GL().GroupProtectedBranches.UnprotectRepositoryBranches(string(input.GroupID), input.Branch, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("unprotectGroupBranch", err, http.StatusForbidden,
			"requires Owner + Premium/Ultimate; verify name with group.protected_branch_list; unprotection cascades and removes restrictions on all subgroup projects. Irreversible")
	}
	return nil
}
