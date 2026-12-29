// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package branches

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two routes of the branches API that protect and unprotect one existing
// branch, PUT /projects/:id/repository/branches/:branch/protect and
// /unprotect. lib/api/branches.rb keeps them beside the protected branches
// API, noting they will be deprecated in its favor, and doc/api/branches.md
// sends a reader to that API instead.
const (
	legacyProtectPathFormat   = branchPathFormat + "/protect"
	legacyUnprotectPathFormat = branchPathFormat + "/unprotect"
)

// legacyProtectionHint is the hint of a permission refusal of either route:
// both call authorize_admin_project.
const legacyProtectionHint = "changing a branch's protection requires the Maintainer or Owner role on the project"

// legacyBranchNotFoundHint is the hint of a 404 on either route, which GitLab
// answers for a branch the repository does not hold (find_branch!) and for a
// project the token cannot see.
const legacyBranchNotFoundHint = "the branch must exist; verify branch_name with branch.exists or branch.list (names are case-sensitive), and project_id with project.get. " +
	"To protect a wildcard or a branch not created yet, use branch.protect"

// LegacyProtectInput defines parameters for protecting an existing branch
// through the branches API, with every param the route declares.
type LegacyProtectInput struct {
	ProjectID          toolutil.StringOrInt `json:"project_id"                     jsonschema:"Project ID or URL-encoded path,required"`
	BranchName         string               `json:"branch_name"                    jsonschema:"Name of an existing branch, not a wildcard (branch.protect takes one),required"`
	DevelopersCanPush  *bool                `json:"developers_can_push,omitempty"  jsonschema:"When true, Developers and Maintainers may push. When false, only Maintainers. On a new rule an omitted value means Maintainers. On an existing rule an omitted value leaves the push access unchanged. A given one removes every push access entry on Community Edition, deploy keys included. On Enterprise Edition true removes the entries at level 30, and false the ones at 30 and 40, where GitLab also stores deploy keys, users, groups and custom roles"`
	DevelopersCanMerge *bool                `json:"developers_can_merge,omitempty" jsonschema:"When true, Developers and Maintainers may merge. When false, only Maintainers. On a new rule an omitted value means Maintainers. On an existing rule an omitted value leaves the merge access unchanged. A given one removes every merge access entry on Community Edition. On Enterprise Edition true removes the entries at level 30, and false the ones at 30 and 40, where GitLab also stores users, groups and custom roles"`
}

// legacyProtectBody is the JSON body of the protect route. Each flag is sent
// only when the caller gave it, which is what tells GitLab's
// LegacyApiUpdateService to leave that access unchanged on an existing rule.
type legacyProtectBody struct {
	DevelopersCanPush  *bool `json:"developers_can_push,omitempty"`
	DevelopersCanMerge *bool `json:"developers_can_merge,omitempty"`
}

// LegacyUnprotectInput defines parameters for unprotecting an existing branch
// through the branches API.
type LegacyUnprotectInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"  jsonschema:"Project ID or URL-encoded path,required"`
	BranchName string               `json:"branch_name" jsonschema:"Name of an existing branch whose protection rule of the same name is removed,required"`
}

// LegacyProtect protects an existing branch with PUT
// /projects/:id/repository/branches/:branch/protect, creating the protection
// rule of that exact name or updating the one there, and answers the branch
// with its protected and developers_can_* flags. client-go has no method for
// the route, so the request is built here and the answer, GitLab's
// API::Entities::Branch, is decoded into client-go's Branch.
func LegacyProtect(ctx context.Context, client *gitlabclient.Client, input LegacyProtectInput) (Output, error) {
	const op = "branchLegacyProtect"
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New(op + ": project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.BranchName == "" {
		return Output{}, toolutil.ErrRequiredString(op, paramBranchName)
	}
	body := legacyProtectBody{DevelopersCanPush: input.DevelopersCanPush, DevelopersCanMerge: input.DevelopersCanMerge}
	return sendLegacyProtection(ctx, client, op, legacyProtectPathFormat, input.ProjectID, input.BranchName, &body)
}

// LegacyUnprotect removes the protection rule named exactly as an existing
// branch with PUT /projects/:id/repository/branches/:branch/unprotect, and
// answers the branch. GitLab answers the same 200 when no rule of that name
// was there, so the call is idempotent; a wildcard rule that matches the
// branch is left in place, and the answer's protected flag then stays true.
func LegacyUnprotect(ctx context.Context, client *gitlabclient.Client, input LegacyUnprotectInput) (Output, error) {
	const op = "branchLegacyUnprotect"
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New(op + ": project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.BranchName == "" {
		return Output{}, toolutil.ErrRequiredString(op, paramBranchName)
	}
	return sendLegacyProtection(ctx, client, op, legacyUnprotectPathFormat, input.ProjectID, input.BranchName, nil)
}

// sendLegacyProtection sends the PUT of one of the two routes and converts
// the branch GitLab answers. body is nil for the unprotect route, which takes
// no param besides the path's.
func sendLegacyProtection(
	ctx context.Context,
	client *gitlabclient.Client,
	op, pathFormat string,
	projectID toolutil.StringOrInt,
	branchName string,
	body *legacyProtectBody,
) (Output, error) {
	path := fmt.Sprintf(pathFormat, gl.PathEscape(string(projectID)), gl.PathEscape(branchName))
	var opt any
	if body != nil {
		opt = body
	}
	req, err := client.GL().NewRequest(http.MethodPut, path, opt, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, toolutil.WrapErrWithMessage(op, err)
	}
	var branch gl.Branch
	if _, err = client.GL().Do(req, &branch); err != nil {
		switch {
		case toolutil.IsPermissionRefusal(err):
			return Output{}, toolutil.WrapErrWithHint(op, err, legacyProtectionHint)
		case toolutil.IsHTTPStatus(err, http.StatusNotFound):
			return Output{}, toolutil.WrapErrWithHint(op, err, legacyBranchNotFoundHint)
		}
		return Output{}, toolutil.WrapErrWithMessage(op, err)
	}
	return ToOutput(&branch), nil
}
