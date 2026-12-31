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

// CreateInput defines parameters for creating a new branch.
type CreateInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"  jsonschema:"Project ID or URL-encoded path,required"`
	BranchName string               `json:"branch_name" jsonschema:"New branch name (param 'branch_name' not 'branch' or 'name'),required"`
	Ref        string               `json:"ref"         jsonschema:"Branch name, tag, or commit SHA to create from,required"`
}

// Output represents a Git branch. It mirrors gl.Branch field-for-field,
// surfacing the full embedded commit object on the canonical commit key
// (C-IMPORTS).
type Output struct {
	toolutil.HintableOutput
	Name               string        `json:"name"`
	Merged             bool          `json:"merged"`
	Protected          bool          `json:"protected"`
	Default            bool          `json:"default"`
	WebURL             string        `json:"web_url"`
	Commit             *CommitOutput `json:"commit,omitempty"`
	CanPush            bool          `json:"can_push"`
	DevelopersCanPush  bool          `json:"developers_can_push"`
	DevelopersCanMerge bool          `json:"developers_can_merge"`
}

// ListInput defines parameters for listing branches. It mirrors
// gl.ListBranchesOptions, including the regex filter and keyset pagination via
// the embedded gl.ListOptions (sort, pagination, page_token); the route
// declares no order_by (issue 1670).
type ListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Search    string               `json:"search,omitempty"   jsonschema:"Filter branches by name (substring match)"`
	Regex     string               `json:"regex,omitempty"    jsonschema:"Filter branches whose names match this regular expression"`
	Sort      string               `json:"sort,omitempty"     jsonschema:"Order of the branches, a field and a direction in one value: name_asc, updated_asc or updated_desc. Omitted, GitLab sorts by name"`
	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// ListOutput holds a paginated list of branches.
type ListOutput struct {
	toolutil.HintableOutput
	Branches   []Output                  `json:"branches"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ProtectInput defines parameters for protecting a branch. It mirrors
// gl.ProtectRepositoryBranchesOptions, including the fine-grained
// allowed_to_{push,merge,unprotect} permission arrays (C-IMPORTS). The branch
// name or wildcard is accepted on branch_name (the SDK's name field).
//
// Community Edition declares neither allowed_to_merge nor allowed_to_unprotect
// nor unprotect_access_level, and only deploy keys in allowed_to_push, from
// 18.11, and drops the rest without a word. An Enterprise Edition instance
// takes a role there without a license, and stores an unprotect level that
// restricts nothing until the project's plan has the feature, so the tags give
// each to the instances where it works.
type ProtectInput struct {
	ProjectID                 toolutil.StringOrInt           `json:"project_id"                          jsonschema:"Project ID or URL-encoded path,required"`
	BranchName                string                         `json:"branch_name"                         jsonschema:"Branch name or wildcard (e.g. 'main' or 'release/*'),required"`
	PushAccessLevel           *int                           `json:"push_access_level,omitempty"         jsonschema:"Access level for push (0=No access 30=Developer 40=Maintainer 60=Admin on GitLab Self-Managed). Left out: Maintainer, or only the allowed_to_push entries when any is given. Beside an entry the most permissive of the two wins"`
	MergeAccessLevel          *int                           `json:"merge_access_level,omitempty"        jsonschema:"Access level for merge (0=No access 30=Developer 40=Maintainer 60=Admin on GitLab Self-Managed). Left out: Maintainer, or only the merge entries of an Enterprise Edition call that gives any. Beside an entry the most permissive of the two wins"`
	UnprotectAccessLevel      int                            `json:"unprotect_access_level,omitempty"    tier:"premium" jsonschema:"Access level allowed to unprotect (30=Developer 40=Maintainer 60=Admin on GitLab Self-Managed). 0 (No access) is not valid here. It restricts nothing in a project whose plan is Free, although GitLab stores and answers it"`
	AllowForcePush            *bool                          `json:"allow_force_push,omitempty"          jsonschema:"Allow force push to this branch"`
	AllowedToPush             []NewBranchPermissionInput     `json:"allowed_to_push,omitempty"           jsonschema:"Who may push, one per entry. Community Edition takes deploy keys alone, from GitLab 18.11. Enterprise Edition also takes what else the entry offers. The most permissive entry wins, so access level 0 closes nothing beside another entry"`
	AllowedToMerge            []NewBranchRolePermissionInput `json:"allowed_to_merge,omitempty"          build:"ee" jsonschema:"Who may merge, one per entry. GitLab takes a deploy key for pushing alone. The most permissive entry wins, so access level 0 closes nothing beside another entry"`
	AllowedToUnprotect        []NewBranchRolePermissionInput `json:"allowed_to_unprotect,omitempty"      tier:"premium" jsonschema:"Who may unprotect, one per entry. GitLab takes a deploy key for pushing alone. The entries restrict nothing in a project whose plan is Free, although GitLab stores and answers them"`
	CodeOwnerApprovalRequired *bool                          `json:"code_owner_approval_required,omitempty" tier:"premium" jsonschema:"Require CODEOWNERS approval for changes to matching files"`
}

// ProtectedOutput represents a protected branch. It mirrors gl.ProtectedBranch
// field-for-field, surfacing the full push/merge/unprotect access-level arrays
// on their canonical keys (C-IMPORTS).
//
// report is what a write found comparing the rule with what it was asked for,
// which the Markdown writes and marks the answer with. A read has none.
type ProtectedOutput struct {
	toolutil.HintableOutput
	ID                        int64                           `json:"id"`
	Name                      string                          `json:"name"`
	PushAccessLevels          []BranchAccessDescriptionOutput `json:"push_access_levels"`
	MergeAccessLevels         []BranchAccessDescriptionOutput `json:"merge_access_levels"`
	UnprotectAccessLevels     []BranchAccessDescriptionOutput `json:"unprotect_access_levels,omitempty" build:"ee"`
	AllowForcePush            bool                            `json:"allow_force_push"`
	CodeOwnerApprovalRequired bool                            `json:"code_owner_approval_required" build:"ee"`
	Inherited                 bool                            `json:"inherited" build:"ee"`

	report *toolutil.ProtectedRefReport
}

// UnprotectInput defines parameters for unprotecting a branch.
type UnprotectInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"  jsonschema:"Project ID or URL-encoded path,required"`
	BranchName string               `json:"branch_name" jsonschema:"Name of the protected branch to remove,required"`
}

// ProtectedListInput defines parameters for listing protected branches. It
// mirrors gl.ListProtectedBranchesOptions, including the search filter; the
// route declares no order_by or sort (issue 1670). GitLab pages the
// protected branch list by offset alone.
type ProtectedListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Search    string               `json:"search,omitempty"   jsonschema:"Filter protected branches by name (substring match)"`
	toolutil.PaginationInput
}

// ProtectedListOutput holds the list of protected branches.
type ProtectedListOutput struct {
	toolutil.HintableOutput
	Branches   []ProtectedOutput         `json:"branches"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ProtectedToOutput converts a GitLab API [gl.ProtectedBranch] to the
// MCP tool output format, surfacing the full push/merge/unprotect access-level
// arrays, and takes what the capture read beside the decode: whether the rule
// is inherited and the custom role name of each access level.
func ProtectedToOutput(b *gl.ProtectedBranch, extra toolutil.ProtectedBranchExtra) ProtectedOutput {
	return ProtectedOutput{
		ID:                        b.ID,
		Name:                      b.Name,
		PushAccessLevels:          branchAccessDescriptionsToOutput(b.PushAccessLevels, extra.PushAccessLevels),
		MergeAccessLevels:         branchAccessDescriptionsToOutput(b.MergeAccessLevels, extra.MergeAccessLevels),
		UnprotectAccessLevels:     branchAccessDescriptionsToOutput(b.UnprotectAccessLevels, extra.UnprotectAccessLevels),
		AllowForcePush:            b.AllowForcePush,
		CodeOwnerApprovalRequired: b.CodeOwnerApprovalRequired,
		Inherited:                 extra.Inherited,
	}
}

// Protect protects a branch in the specified GitLab project by calling
// the Protected Branches API. It configures the push and merge access levels
// the call names and optionally enables force push. Returns an error if the
// API call fails.
//
// GitLab answers 201 to a call it dropped a part of, so the rule it answers is
// compared with what was asked ([protectionAsked.compare]). A rule that was
// already there is compared the same way.
func Protect(ctx context.Context, client *gitlabclient.Client, input ProtectInput) (ProtectedOutput, error) {
	if err := ctx.Err(); err != nil {
		return ProtectedOutput{}, err
	}
	if input.ProjectID == "" {
		return ProtectedOutput{}, errors.New("branchProtect: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.BranchName == "" {
		return ProtectedOutput{}, toolutil.ErrRequiredString("branchProtect", "branch_name")
	}
	asked := input.asked()
	if err := toolutil.CheckCommunityReadsEntries(ctx, client, "branchProtect", asked.lists(ProtectedOutput{})[0]); err != nil {
		return ProtectedOutput{}, err
	}
	opts := &gl.ProtectRepositoryBranchesOptions{
		Name: new(input.BranchName),
	}
	// A level left out stays out: GitLab then gives it Maintainer, or no role
	// at all beside allowed_to_push or allowed_to_merge entries it reads, while
	// the 0 of "No access" would admit nobody.
	if input.PushAccessLevel != nil {
		opts.PushAccessLevel = new(gl.AccessLevelValue(*input.PushAccessLevel))
	}
	if input.MergeAccessLevel != nil {
		opts.MergeAccessLevel = new(gl.AccessLevelValue(*input.MergeAccessLevel))
	}
	if input.UnprotectAccessLevel != 0 {
		opts.UnprotectAccessLevel = new(gl.AccessLevelValue(input.UnprotectAccessLevel))
	}
	if input.AllowForcePush != nil {
		opts.AllowForcePush = input.AllowForcePush
	}
	if input.CodeOwnerApprovalRequired != nil {
		opts.CodeOwnerApprovalRequired = input.CodeOwnerApprovalRequired
	}
	opts.AllowedToPush = branchPermissionOptions(asked.pushEntries)
	opts.AllowedToMerge = branchPermissionOptions(asked.mergeEntries)
	opts.AllowedToUnprotect = branchPermissionOptions(asked.unprotectEntries)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	b, _, err := client.GL().ProtectedBranches.ProtectRepositoryBranches(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusConflict) {
			return protectedBranchAlreadyExists(ctx, client, input, captured, err)
		}
		return ProtectedOutput{}, toolutil.WrapErrWithStatusHint("branchProtect", err, http.StatusForbidden,
			"protecting branches requires Maintainer or Owner role")
	}
	extra, err := toolutil.CapturedProtectedBranch(captured)
	if err != nil {
		return ProtectedOutput{}, toolutil.WrapErr("branchProtect", err)
	}
	return asked.compare(ctx, client, toolutil.ProtectedRefCreated, ProtectedToOutput(b, extra)), nil
}

// protectedBranchAlreadyExists answers the 409 the protect call returns when
// the rule is already there, by reading the rule that exists and comparing it
// with what was asked. It is the success it amounts to when it holds all of it,
// and an answer that says nothing was changed when it does not: GitLab protects
// the default branch of every new project, so a call that asks for another role
// on it meets this answer first. protectErr is the original refusal, kept so a
// failure to read the existing rule is reported as what it is rather than as a
// bare not-found.
//
// It sits apart from Protect because the read has its own two failure modes and
// nesting them inside the error branch of another call buries both.
func protectedBranchAlreadyExists(
	ctx context.Context,
	client *gitlabclient.Client,
	input ProtectInput,
	captured *gitlabclient.ResponseCapture,
	protectErr error,
) (ProtectedOutput, error) {
	existing, _, err := client.GL().ProtectedBranches.GetProtectedBranch(string(input.ProjectID), input.BranchName, gl.WithContext(ctx))
	if err != nil {
		return ProtectedOutput{}, toolutil.WrapErrWithHint("branchProtect", protectErr,
			"protected branch rule already exists but could not retrieve current settings. Use branch.get_protected to view current rules, or branch.update_protected to modify them")
	}
	extra, err := toolutil.CapturedProtectedBranch(captured)
	if err != nil {
		return ProtectedOutput{}, toolutil.WrapErr("branchProtect", err)
	}
	return input.asked().compare(ctx, client, toolutil.ProtectedRefExisting, ProtectedToOutput(existing, extra)), nil
}

// UnprotectOutput holds the result of an unprotect operation.
type UnprotectOutput struct {
	toolutil.HintableOutput
	Status  string `json:"status"`
	Message string `json:"message"`
}

// Unprotect removes protection from a branch in the specified GitLab project.
// The operation is idempotent: if the branch is not protected, it returns
// success with an informational message instead of an error.
func Unprotect(ctx context.Context, client *gitlabclient.Client, input UnprotectInput) (UnprotectOutput, error) {
	if err := ctx.Err(); err != nil {
		return UnprotectOutput{}, err
	}
	if input.ProjectID == "" {
		return UnprotectOutput{}, errors.New("branchUnprotect: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.BranchName == "" {
		return UnprotectOutput{}, toolutil.ErrRequiredString("branchUnprotect", "branch_name")
	}
	_, err := client.GL().ProtectedBranches.UnprotectRepositoryBranches(string(input.ProjectID), input.BranchName, gl.WithContext(ctx))
	if err != nil {
		// 404 means the branch is not protected — idempotent success.
		if toolutil.IsNotFound(err) {
			return UnprotectOutput{
				Status:  "already_unprotected",
				Message: fmt.Sprintf("Branch %q in project %s is not protected. No action needed.", input.BranchName, input.ProjectID),
			}, nil
		}
		return UnprotectOutput{}, toolutil.WrapErrWithStatusHint("branchUnprotect", err, http.StatusForbidden,
			"unprotecting branches requires Maintainer or Owner role")
	}
	return UnprotectOutput{
		Status:  "success",
		Message: fmt.Sprintf("Protection removed from branch %q in project %s.", input.BranchName, input.ProjectID),
	}, nil
}

// ProtectedList retrieves a paginated list of protected branches for
// the specified GitLab project. Pagination parameters are forwarded to the API.
func ProtectedList(ctx context.Context, client *gitlabclient.Client, input ProtectedListInput) (ProtectedListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ProtectedListOutput{}, err
	}
	if input.ProjectID == "" {
		return ProtectedListOutput{}, errors.New("protectedBranchesList: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	opts := &gl.ListProtectedBranchesOptions{}
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	branches, resp, err := client.GL().ProtectedBranches.ListProtectedBranches(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return ProtectedListOutput{}, toolutil.WrapErrWithStatusHint("protectedBranchesList", err, http.StatusNotFound,
			"verify project_id with project.get")
	}
	extras, err := toolutil.CapturedProtectedBranches(captured, len(branches))
	if err != nil {
		return ProtectedListOutput{}, toolutil.WrapErr("protectedBranchesList", err)
	}
	out := make([]ProtectedOutput, len(branches))
	for i, b := range branches {
		out[i] = ProtectedToOutput(b, extras[i])
	}
	return ProtectedListOutput{Branches: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ToOutput converts a GitLab API [gl.Branch] to the MCP tool output
// format, surfacing the full embedded commit object when present.
func ToOutput(b *gl.Branch) Output {
	return Output{
		Name:               b.Name,
		Merged:             b.Merged,
		Protected:          b.Protected,
		Default:            b.Default,
		WebURL:             b.WebURL,
		Commit:             commitToOutput(b.Commit),
		CanPush:            b.CanPush,
		DevelopersCanPush:  b.DevelopersCanPush,
		DevelopersCanMerge: b.DevelopersCanMerge,
	}
}

// Create creates a new branch in the specified GitLab project from the
// given ref (branch, tag, or commit SHA). Returns the created branch details
// or an error if the ref does not exist or the branch already exists.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("branchCreate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.BranchName == "" {
		return Output{}, toolutil.ErrRequiredString("branchCreate", "branch_name")
	}
	b, _, err := client.GL().Branches.CreateBranch(string(input.ProjectID), &gl.CreateBranchOptions{
		Branch: new(input.BranchName),
		Ref:    new(input.Ref),
	}, gl.WithContext(ctx))
	if err != nil {
		if toolutil.ContainsAny(err, "invalid reference", "not found", "does not exist") {
			return Output{}, fmt.Errorf("branchCreate: ref '%s' not found. Use branch.list to see available branches or check the project's default branch: %w", input.Ref, err)
		}
		if toolutil.ContainsAny(err, "already exists") {
			return Output{}, toolutil.WrapErrWithHint("branchCreate", err,
				"a branch with this name already exists. Use branch.get to check it, or choose a different name")
		}
		// GitLab answers a name git refuses as a ref with 400 "Branch name is
		// invalid", and the ref hint below blamed the ref for it (issue 1333).
		if toolutil.ContainsAny(err, "Branch name is invalid") {
			return Output{}, toolutil.WrapErrWithHint("branchCreate", err,
				"the branch name breaks git's rules for a ref name: it cannot contain a space, ~, ^, :, ?, *, [, \\ or two dots in a row, cannot start with - or end with /, . or .lock, and no part between slashes can start with a dot. Choose a name without them")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("branchCreate", err, http.StatusBadRequest,
			"the ref must be an existing branch name, tag name, or commit SHA; creating branches requires Developer role or higher")
	}
	return ToOutput(b), nil
}

// List retrieves a paginated list of branches for the specified GitLab
// project. An optional search filter restricts results by branch name substring.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, errors.New("branchList: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	opts := &gl.ListBranchesOptions{}
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	if input.Regex != "" {
		opts.Regex = new(input.Regex)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, input.KeysetPaginationInput)
	if input.Sort != "" {
		opts.Sort = input.Sort
	}
	page, resp, err := client.GL().Branches.ListBranches(string(input.ProjectID), opts, gl.WithContext(ctx), toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("branchList", err, http.StatusNotFound,
			"verify project_id with project.get")
	}
	out := make([]Output, len(page))
	for i, b := range page {
		out[i] = ToOutput(b)
	}
	return ListOutput{Branches: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// GetInput defines parameters for retrieving a single branch.
type GetInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"  jsonschema:"Project ID or URL-encoded path,required"`
	BranchName string               `json:"branch_name" jsonschema:"Branch name to retrieve (param 'branch_name' not 'branch'),required"`
}

// Get retrieves a single branch by name from a GitLab project.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("branchGet: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.BranchName == "" {
		return Output{}, toolutil.ErrRequiredString("branchGet", "branch_name")
	}

	b, _, err := client.GL().Branches.GetBranch(string(input.ProjectID), input.BranchName, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("branchGet", err, http.StatusNotFound,
			"verify branch_name with branch.list; branch names are case-sensitive")
	}
	return ToOutput(b), nil
}

// DeleteInput defines parameters for deleting a branch.
type DeleteInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"  jsonschema:"Project ID or URL-encoded path,required"`
	BranchName string               `json:"branch_name" jsonschema:"Branch name to delete,required"`
}

// Delete deletes a branch from a GitLab project.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("branchDelete: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.BranchName == "" {
		return toolutil.ErrRequiredString("branchDelete", "branch_name")
	}

	_, err := client.GL().Branches.DeleteBranch(string(input.ProjectID), input.BranchName, gl.WithContext(ctx))
	if err != nil {
		if toolutil.ContainsAny(err, "protected branch") {
			return toolutil.WrapErrWithHint("branchDelete", err,
				"use branch.unprotect first, then retry deletion")
		}
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return toolutil.WrapErrWithHint("branchDelete", err,
				"branch not found. Use branch.list to verify the branch name")
		}
		return toolutil.WrapErrWithStatusHint("branchDelete", err, http.StatusForbidden,
			"the branch may be protected or the default branch. Use branch.unprotect first or change the default branch")
	}
	return nil
}

// DeleteMergedInput defines parameters for deleting all merged branches in a project.
type DeleteMergedInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// DeleteMerged deletes all branches that have been merged into the default branch.
// The default branch and protected branches are never deleted.
func DeleteMerged(ctx context.Context, client *gitlabclient.Client, input DeleteMergedInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("deleteMergedBranches: project_id is required")
	}
	_, err := client.GL().Branches.DeleteMergedBranches(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("deleteMergedBranches", err, http.StatusForbidden,
			"deleting merged branches requires Maintainer or Owner role; protected and default branches are skipped")
	}
	return nil
}

// ProtectedGetInput defines parameters for retrieving a single protected branch.
type ProtectedGetInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"  jsonschema:"Project ID or URL-encoded path,required"`
	BranchName string               `json:"branch_name" jsonschema:"Name of the protected branch,required"`
}

// ProtectedGet retrieves a single protected branch by name.
func ProtectedGet(ctx context.Context, client *gitlabclient.Client, input ProtectedGetInput) (ProtectedOutput, error) {
	if err := ctx.Err(); err != nil {
		return ProtectedOutput{}, err
	}
	if input.ProjectID == "" {
		return ProtectedOutput{}, errors.New("protectedBranchGet: project_id is required")
	}
	if input.BranchName == "" {
		return ProtectedOutput{}, toolutil.ErrRequiredString("protectedBranchGet", "branch_name")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	b, _, err := client.GL().ProtectedBranches.GetProtectedBranch(string(input.ProjectID), input.BranchName, gl.WithContext(ctx))
	if err != nil {
		return ProtectedOutput{}, toolutil.WrapErrWithStatusHint("protectedBranchGet", err, http.StatusNotFound,
			"the branch may not be protected. Use branch.list_protected to verify")
	}
	extra, err := toolutil.CapturedProtectedBranch(captured)
	if err != nil {
		return ProtectedOutput{}, toolutil.WrapErr("protectedBranchGet", err)
	}
	return ProtectedToOutput(b, extra), nil
}

// ProtectedUpdateInput defines parameters for updating a protected branch's
// settings. It mirrors gl.UpdateProtectedBranchOptions, including the
// fine-grained allowed_to_{push,merge,unprotect} permission arrays (C-IMPORTS),
// and adds unprotect_access_level, which those options lack. The tags give each
// param to the instances where it works, as on [ProtectInput].
//
// It has no name, although the route declares one for a new name and client-go
// sends it: the route's path is protected_branches/:name, and Grape gives a
// param of the path over one of the body, so GitLab reads the name the rule has
// and answers 200 with the rule under it. A name here renames nothing.
type ProtectedUpdateInput struct {
	ProjectID                 toolutil.StringOrInt        `json:"project_id"                          jsonschema:"Project ID or URL-encoded path,required"`
	BranchName                string                      `json:"branch_name"                         jsonschema:"Name of the protected branch to update,required"`
	AllowForcePush            *bool                       `json:"allow_force_push,omitempty"          jsonschema:"Allow force push to this branch"`
	CodeOwnerApprovalRequired *bool                       `json:"code_owner_approval_required,omitempty" tier:"premium" jsonschema:"Require CODEOWNERS approval"`
	AllowedToPush             []BranchPermissionInput     `json:"allowed_to_push,omitempty"           jsonschema:"Entries to add to who may push, and entries to remove by id with _destroy. Community Edition adds deploy keys alone, from GitLab 18.11, and removes an entry of any kind by its id from 19.7. Enterprise Edition also adds what else the entry offers. An added entry narrows nothing while an older one is wider, and a rule left with no push entry lets nobody push"`
	AllowedToMerge            []BranchRolePermissionInput `json:"allowed_to_merge,omitempty"          build:"ee" jsonschema:"Entries to add to who may merge, to change by id, or to remove by id with _destroy. GitLab takes a deploy key for pushing alone. An added entry narrows nothing while an older one is wider"`
	AllowedToUnprotect        []BranchRolePermissionInput `json:"allowed_to_unprotect,omitempty"      tier:"premium" jsonschema:"Entries to add to who may unprotect, to change by id, or to remove by id with _destroy. GitLab takes a deploy key for pushing alone. They restrict nothing in a project whose plan is Free, although GitLab stores and answers them"`
	UnprotectAccessLevel      int                         `json:"unprotect_access_level,omitempty"    tier:"premium" jsonschema:"Role allowed to unprotect the branch as well (30=Developer 40=Maintainer 60=Admin on GitLab Self-Managed). GitLab adds it to the roles the rule already has and refuses one it has. To replace a role, remove the old entry in the same call, with its id and _destroy in allowed_to_unprotect. It restricts nothing in a project whose plan is Free, although GitLab stores and answers it"`
}

// ProtectedUpdate updates settings on an existing protected branch. GitLab
// answers 200 to an update it dropped a part of, so the rule it answers is
// compared with what was asked, as [Protect] does.
func ProtectedUpdate(ctx context.Context, client *gitlabclient.Client, input ProtectedUpdateInput) (ProtectedOutput, error) {
	if err := ctx.Err(); err != nil {
		return ProtectedOutput{}, err
	}
	if input.ProjectID == "" {
		return ProtectedOutput{}, errors.New("protectedBranchUpdate: project_id is required")
	}
	if input.BranchName == "" {
		return ProtectedOutput{}, toolutil.ErrRequiredString("protectedBranchUpdate", "branch_name")
	}
	asked := input.asked()
	if err := asked.checkBeforeUpdate(ctx, client, "protectedBranchUpdate"); err != nil {
		return ProtectedOutput{}, err
	}
	opts := &gl.UpdateProtectedBranchOptions{}
	if input.AllowForcePush != nil {
		opts.AllowForcePush = input.AllowForcePush
	}
	if input.CodeOwnerApprovalRequired != nil {
		opts.CodeOwnerApprovalRequired = input.CodeOwnerApprovalRequired
	}
	opts.AllowedToPush = branchPermissionOptions(asked.pushEntries)
	opts.AllowedToMerge = branchPermissionOptions(asked.mergeEntries)
	opts.AllowedToUnprotect = branchPermissionOptions(asked.unprotectEntries)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	b, _, err := client.GL().ProtectedBranches.UpdateProtectedBranch(string(input.ProjectID), input.BranchName, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"unprotect_access_level": input.UnprotectAccessLevel}))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return ProtectedOutput{}, toolutil.WrapErrWithHint("protectedBranchUpdate", err,
				"updating protected branch settings requires Maintainer or Owner role")
		}
		if toolutil.IsProtectedRefEntryTaken(err) {
			return ProtectedOutput{}, toolutil.WrapErrWithHint("protectedBranchUpdate", err, toolutil.ProtectedRefEntryTakenHint(actionBranchGetProtected))
		}
		return ProtectedOutput{}, toolutil.WrapErrWithStatusHint("protectedBranchUpdate", err, http.StatusNotFound,
			toolutil.ProtectedRefNotFoundHint(actionBranchGetProtected, actionBranchProtect, asked.lists(ProtectedOutput{})...))
	}
	extra, err := toolutil.CapturedProtectedBranch(captured)
	if err != nil {
		return ProtectedOutput{}, toolutil.WrapErr("protectedBranchUpdate", err)
	}
	return asked.compare(ctx, client, toolutil.ProtectedRefUpdated, ProtectedToOutput(b, extra)), nil
}

// ---------------------------------------------------------------------------
// Markdown formatters
// ---------------------------------------------------------------------------.
