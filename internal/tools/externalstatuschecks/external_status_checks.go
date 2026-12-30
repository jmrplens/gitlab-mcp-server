// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package externalstatuschecks

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// MergeStatusCheckOutput represents a single external status check attached to a merge request.
type MergeStatusCheckOutput struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	ExternalURL string `json:"external_url"`
	Status      string `json:"status"`
}

// ProjectStatusCheckOutput represents a project-level external status check including its HMAC and protected branch scope.
type ProjectStatusCheckOutput struct {
	toolutil.HintableOutput
	ID                int64                   `json:"id"`
	Name              string                  `json:"name"`
	ProjectID         int64                   `json:"project_id"`
	ExternalURL       string                  `json:"external_url"`
	HMAC              bool                    `json:"hmac"`
	ProtectedBranches []ProtectedBranchOutput `json:"protected_branches,omitempty"`
}

// ProtectedBranchOutput is a protected branch a project external status check
// applies to, published whole: ee/lib/api/entities/external_status_check.rb
// renders it with ::API::Entities::ProtectedBranch. That entity sends no
// project_id, created_at or updated_at, so gl.StatusCheckProtectedBranch's
// fields for them are left out rather than published empty, and it sends the
// access levels, allow_force_push and inherited, which
// gl.StatusCheckProtectedBranch does not model and which are read from the
// captured answer (ADR-0021, [statusCheckExtra]).
type ProtectedBranchOutput struct {
	ID                        int64                         `json:"id"`
	Name                      string                        `json:"name"`
	PushAccessLevels          []ProtectedBranchAccessOutput `json:"push_access_levels,omitempty"`
	MergeAccessLevels         []ProtectedBranchAccessOutput `json:"merge_access_levels,omitempty"`
	UnprotectAccessLevels     []ProtectedBranchAccessOutput `json:"unprotect_access_levels,omitempty"`
	AllowForcePush            bool                          `json:"allow_force_push"`
	CodeOwnerApprovalRequired bool                          `json:"code_owner_approval_required"`
	// Inherited says whether a group rather than the project protects the
	// branch; nil when GitLab sent no inherited key.
	Inherited *bool `json:"inherited,omitempty"`
}

// ProtectedBranchAccessOutput is one access level of a protected branch a
// status check applies to, every key lib/api/entities/protected_ref_access.rb
// and its EE extension send. GitLab omits deploy_key_id on a level that cannot
// hold one and the member role keys where custom roles are not licensed, so a
// zero is omitted as well.
type ProtectedBranchAccessOutput struct {
	ID                     int64  `json:"id"`
	AccessLevel            int    `json:"access_level"`
	AccessLevelDescription string `json:"access_level_description"`
	DeployKeyID            int64  `json:"deploy_key_id,omitempty"`
	UserID                 int64  `json:"user_id,omitempty"`
	GroupID                int64  `json:"group_id,omitempty"`
	MemberRoleID           int64  `json:"member_role_id,omitempty"`
	MemberRoleName         string `json:"member_role_name,omitempty"`
}

// statusCheckExtra is what a project status check sends that
// gl.ProjectStatusCheck does not carry: the keys of each protected branch
// gl.StatusCheckProtectedBranch leaves out, in the order GitLab sent them.
type statusCheckExtra struct {
	ProtectedBranches []protectedBranchExtra `json:"protected_branches"`
}

// protectedBranchExtra is the rest of the ProtectedBranch entity one branch
// of a status check is rendered with. It reads none of the keys
// gl.StatusCheckProtectedBranch models, so nothing is read twice.
type protectedBranchExtra struct {
	PushAccessLevels      []ProtectedBranchAccessOutput `json:"push_access_levels"`
	MergeAccessLevels     []ProtectedBranchAccessOutput `json:"merge_access_levels"`
	UnprotectAccessLevels []ProtectedBranchAccessOutput `json:"unprotect_access_levels"`
	AllowForcePush        bool                          `json:"allow_force_push"`
	Inherited             *bool                         `json:"inherited"`
}

// capturedStatusCheck converts a status check client-go decoded with what
// its captured answer carried beside it, or reports an answer the reader
// cannot hold, under op.
func capturedStatusCheck(op string, c *gl.ProjectStatusCheck, captured *gitlabclient.ResponseCapture) (ProjectStatusCheckOutput, error) {
	var extra statusCheckExtra
	if err := captured.Decode(&extra); err != nil {
		return ProjectStatusCheckOutput{}, toolutil.WrapErr(op, err)
	}
	return toProjectStatusCheckOutput(c, extra), nil
}

// ListMergeStatusCheckOutput is the paginated result of listing merge request external status checks.
type ListMergeStatusCheckOutput struct {
	toolutil.HintableOutput
	Items      []MergeStatusCheckOutput  `json:"items"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListProjectStatusCheckOutput is the paginated result of listing project external status checks.
type ListProjectStatusCheckOutput struct {
	toolutil.HintableOutput
	Items      []ProjectStatusCheckOutput `json:"items"`
	Pagination toolutil.PaginationOutput  `json:"pagination"`
}

func toMergeStatusCheckOutput(c *gl.MergeStatusCheck) MergeStatusCheckOutput {
	return MergeStatusCheckOutput{
		ID:          c.ID,
		Name:        c.Name,
		ExternalURL: c.ExternalURL,
		Status:      c.Status,
	}
}

// toProjectStatusCheckOutput converts a status check, pairing each protected
// branch with the extra GitLab sent at the same position of the array; a
// branch with no extra at its position keeps the keys client-go models alone.
func toProjectStatusCheckOutput(c *gl.ProjectStatusCheck, extra statusCheckExtra) ProjectStatusCheckOutput {
	out := ProjectStatusCheckOutput{
		ID:          c.ID,
		Name:        c.Name,
		ProjectID:   c.ProjectID,
		ExternalURL: c.ExternalURL,
		HMAC:        c.HMAC,
	}
	for i, pb := range c.ProtectedBranches {
		branch := ProtectedBranchOutput{
			ID:                        pb.ID,
			Name:                      pb.Name,
			CodeOwnerApprovalRequired: pb.CodeOwnerApprovalRequired,
		}
		if i < len(extra.ProtectedBranches) {
			sent := extra.ProtectedBranches[i]
			branch.PushAccessLevels = sent.PushAccessLevels
			branch.MergeAccessLevels = sent.MergeAccessLevels
			branch.UnprotectAccessLevels = sent.UnprotectAccessLevels
			branch.AllowForcePush = sent.AllowForcePush
			branch.Inherited = sent.Inherited
		}
		out.ProtectedBranches = append(out.ProtectedBranches, branch)
	}
	return out
}

// ListProjectStatusChecksInput defines parameters for the ListProjectStatusChecks action.
type ListProjectStatusChecksInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	toolutil.PaginationInput
}

// The hints a refused caller is given. Every status check route answers a
// project whose namespace lacks the Ultimate feature with 401 from one
// before-block (ee/lib/api/status_checks.rb:16), and the project list and the
// update answer a missing role with 401 too (:67, and
// ee/app/services/external_status_checks/update_service.rb:40), so theirs are
// keyed on toolutil.IsPermissionRefusal rather than on a status. From 19.5
// the create and the delete authorize the ability their service checks
// before the service runs, and answer a missing role with 403. Before 19.5
// they lost the role refusal on the way out, answering it with 500 and with
// 204. Theirs are therefore keyed on the status, like the merge request
// routes'.
const (
	// hintStatusCheckLicense is the license every route checks first.
	hintStatusCheckLicense = "external status checks need an Ultimate license on the project's namespace (on GitLab.com, the plan of its top-level group), and GitLab answers a project without it with 401 on every status check route"
	// hintStatusCheckMaintainer is the license together with the role the
	// project list and the update check next.
	hintStatusCheckMaintainer = "reading or changing a project's external status checks needs the Maintainer role, and an Ultimate license on the project's namespace; GitLab answers the lack of either with 401. Verify project_id with project.get"
)

// refusedForLicense reports whether err is the 401 a status check route
// answers when the project's namespace lacks Ultimate, on a route that
// refuses a missing role with a 403 of its own: the merge request routes, and
// from 19.5 the create and the delete (the route's authorize! call). There
// the two are told apart by status, not read as one refusal.
func refusedForLicense(err error) bool {
	return toolutil.IsHTTPStatus(err, http.StatusUnauthorized) && toolutil.IsPermissionRefusal(err)
}

// The hints the create and the delete give the 403 GitLab answers from 19.5
// a caller without the Maintainer role on the project. The delete's says the check is still
// there, since a release before 19.5 answered the same caller as though it
// had been deleted.
const (
	hintStatusCheckCreateForbidden = "creating an external status check needs the Maintainer role on the project. Verify project_id with project.get"
	hintStatusCheckDeleteForbidden = "deleting an external status check needs the Maintainer role on the project, and the check was left in place. Verify project_id with project.get"
)

// hintStatusCheckCreateRole is what a create refused for the role on a
// release before 19.5 needs. The role is not refused with 401 there, nor with
// 403: the create service builds its refusal without a status, so GitLab
// answers it with 500 and the body {"message":["Not allowed"]}, which reads as a fault of the instance
// unless the hint says otherwise. From 19.5 the route answers 403 instead,
// which hintStatusCheckCreateForbidden is for.
const hintStatusCheckCreateRole = "creating an external status check needs the Maintainer role on the project, and GitLab answers a caller without it with a server error saying \"Not allowed\" rather than a refusal. Verify project_id with project.get"

// createRefusedForRole reports whether err is the answer a create gets from a
// release before 19.5 for a caller without the Maintainer role: a 500
// carrying the create service's "Not allowed" (ee/app/services/external_status_checks/create_service.rb:32-38,
// rendered by ee/lib/api/status_checks.rb:53 with no status). The message
// is what tells it apart from a 500 the instance answers for any other fault.
// From 19.5 the route authorizes the ability before the service runs and
// answers that caller 403 ([refusedForRole]), so only an older release still
// sends this answer, and it is kept for those.
func createRefusedForRole(err error) bool {
	return toolutil.IsHTTPStatus(err, http.StatusInternalServerError) &&
		strings.Contains(toolutil.ExtractGitLabMessage(err), "Not allowed")
}

// refusedForRole reports whether err is the 403 a status check route answers
// a caller whose role falls short: on a merge request route the role on the
// merge request, and on the create and the delete, from 19.5, the Maintainer
// role on the project. No release before 19.5 answered the create or the
// delete 403 for the role, so the hint keyed on it needs no version check:
// it is only ever given where it is true.
func refusedForRole(err error) bool {
	return toolutil.IsHTTPStatus(err, http.StatusForbidden) && toolutil.IsPermissionRefusal(err)
}

// ListProjectStatusChecks lists project-level external status checks.
func ListProjectStatusChecks(ctx context.Context, client *gitlabclient.Client, input ListProjectStatusChecksInput) (ListProjectStatusCheckOutput, error) {
	return listProjectStatusChecks(ctx, input.ProjectID, "listProjectStatusChecks",
		"deprecated endpoint - prefer external_status_check.list_project; "+hintStatusCheckMaintainer,
		func(projectID string, opts ...gl.RequestOptionFunc) ([]*gl.ProjectStatusCheck, *gl.Response, error) {
			listOptions := &gl.ListOptions{}
			toolutil.ApplyListOptions(listOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
			return client.GL().ExternalStatusChecks.ListProjectStatusChecks(projectID, listOptions, opts...)
		})
}

func listProjectStatusChecks(ctx context.Context, projectID toolutil.StringOrInt, operation, permissionHint string, list func(string, ...gl.RequestOptionFunc) ([]*gl.ProjectStatusCheck, *gl.Response, error)) (ListProjectStatusCheckOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListProjectStatusCheckOutput{}, err
	}
	if projectID == "" {
		return ListProjectStatusCheckOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	checks, resp, err := list(string(projectID), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return ListProjectStatusCheckOutput{}, toolutil.WrapErrWithHint(operation, err, permissionHint)
		}
		return ListProjectStatusCheckOutput{}, toolutil.WrapErrWithMessage(operation, err)
	}
	var extras []statusCheckExtra
	if err = captured.Decode(&extras); err != nil {
		return ListProjectStatusCheckOutput{}, toolutil.WrapErr(operation, err)
	}
	if len(extras) != len(checks) {
		return ListProjectStatusCheckOutput{}, toolutil.WrapErr(operation,
			fmt.Errorf("the captured answer holds %d status checks and the SDK decoded %d", len(extras), len(checks)))
	}
	items := make([]ProjectStatusCheckOutput, len(checks))
	for i, c := range checks {
		items[i] = toProjectStatusCheckOutput(c, extras[i])
	}
	return ListProjectStatusCheckOutput{Items: items, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ListProjectMRInput defines parameters for the ListProjectMRExternalStatusChecks action.
type ListProjectMRInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request internal ID,required"`
	toolutil.PaginationInput
}

// ListProjectMRExternalStatusChecks lists external status checks for a project merge request.
func ListProjectMRExternalStatusChecks(ctx context.Context, client *gitlabclient.Client, input ListProjectMRInput) (ListMergeStatusCheckOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListMergeStatusCheckOutput{}, err
	}
	if input.ProjectID == "" {
		return ListMergeStatusCheckOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.MRIID <= 0 {
		return ListMergeStatusCheckOutput{}, toolutil.ErrRequiredInt64("listProjectMRExternalStatusChecks", "merge_request_iid")
	}
	opts := &gl.ListProjectMergeRequestExternalStatusChecksOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	checks, resp, err := client.GL().ExternalStatusChecks.ListProjectMergeRequestExternalStatusChecks(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx))
	if err != nil {
		if refusedForLicense(err) {
			return ListMergeStatusCheckOutput{}, toolutil.WrapErrWithHint("listProjectMRExternalStatusChecks", err, hintStatusCheckLicense)
		}
		if refusedForRole(err) {
			return ListMergeStatusCheckOutput{}, toolutil.WrapErrWithHint("listProjectMRExternalStatusChecks", err,
				"reading a merge request's status checks needs at least the Reporter role on the project")
		}
		return ListMergeStatusCheckOutput{}, toolutil.WrapErrWithStatusHint("listProjectMRExternalStatusChecks", err, http.StatusNotFound,
			"verify merge_request_iid (project-scoped, not the global ID) with merge_request.list")
	}
	items := make([]MergeStatusCheckOutput, len(checks))
	for i, c := range checks {
		items[i] = toMergeStatusCheckOutput(c)
	}
	return ListMergeStatusCheckOutput{Items: items, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ListProjectInput defines parameters for the ListProjectExternalStatusChecks action.
type ListProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	toolutil.PaginationInput
}

// ListProjectExternalStatusChecks lists external status checks for a project.
func ListProjectExternalStatusChecks(ctx context.Context, client *gitlabclient.Client, input ListProjectInput) (ListProjectStatusCheckOutput, error) {
	return listProjectStatusChecks(ctx, input.ProjectID, "listProjectExternalStatusChecks", hintStatusCheckMaintainer,
		func(projectID string, opts ...gl.RequestOptionFunc) ([]*gl.ProjectStatusCheck, *gl.Response, error) {
			listOptions := &gl.ListProjectExternalStatusChecksOptions{}
			toolutil.ApplyListOptions(&listOptions.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
			return client.GL().ExternalStatusChecks.ListProjectExternalStatusChecks(projectID, listOptions, opts...)
		})
}

// CreateProjectInput defines parameters for the CreateProjectExternalStatusCheck action.
type CreateProjectInput struct {
	ProjectID          toolutil.StringOrInt `json:"project_id"            jsonschema:"Project ID or URL-encoded path,required"`
	Name               string               `json:"name"                  jsonschema:"Name of the external status check,required"`
	ExternalURL        string               `json:"external_url"          jsonschema:"External URL for the status check,required" secret:"url"`
	SharedSecret       string               `json:"shared_secret,omitempty" jsonschema:"Shared secret for HMAC verification" secret:"true"`
	ProtectedBranchIDs []int64              `json:"protected_branch_ids,omitempty" jsonschema:"IDs of protected branches to scope the check to"`
}

// CreateProjectExternalStatusCheck creates an external status check for a project.
func CreateProjectExternalStatusCheck(ctx context.Context, client *gitlabclient.Client, input CreateProjectInput) (ProjectStatusCheckOutput, error) {
	if err := ctx.Err(); err != nil {
		return ProjectStatusCheckOutput{}, err
	}
	if input.ProjectID == "" {
		return ProjectStatusCheckOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.Name == "" {
		return ProjectStatusCheckOutput{}, toolutil.ErrFieldRequired("name")
	}
	if input.ExternalURL == "" {
		return ProjectStatusCheckOutput{}, toolutil.ErrFieldRequired("external_url")
	}
	opts := &gl.CreateProjectExternalStatusCheckOptions{
		Name:        new(input.Name),
		ExternalURL: new(input.ExternalURL),
	}
	if input.SharedSecret != "" {
		opts.SharedSecret = new(input.SharedSecret)
	}
	if len(input.ProtectedBranchIDs) > 0 {
		opts.ProtectedBranchIDs = &input.ProtectedBranchIDs
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	check, _, err := client.GL().ExternalStatusChecks.CreateProjectExternalStatusCheck(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		if refusedForLicense(err) {
			return ProjectStatusCheckOutput{}, toolutil.WrapErrWithHint("createProjectExternalStatusCheck", err, hintStatusCheckLicense)
		}
		if refusedForRole(err) {
			return ProjectStatusCheckOutput{}, toolutil.WrapErrWithHint("createProjectExternalStatusCheck", err, hintStatusCheckCreateForbidden)
		}
		if createRefusedForRole(err) {
			return ProjectStatusCheckOutput{}, toolutil.WrapErrWithHint("createProjectExternalStatusCheck", err, hintStatusCheckCreateRole)
		}
		return ProjectStatusCheckOutput{}, toolutil.WrapErrWithStatusHint("createProjectExternalStatusCheck", err, http.StatusBadRequest,
			"name must be unique within the project; external_url must be a valid HTTPS URL reachable from GitLab; protected_branch_ids must be IDs (not names) from branch.list_protected")
	}
	return capturedStatusCheck("createProjectExternalStatusCheck", check, captured)
}

// DeleteProjectInput defines parameters for the DeleteProjectExternalStatusCheck action.
type DeleteProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	CheckID   int64                `json:"check_id"   jsonschema:"External status check ID to delete,required"`
}

// DeleteProjectExternalStatusCheck deletes an external status check from a project.
func DeleteProjectExternalStatusCheck(ctx context.Context, client *gitlabclient.Client, input DeleteProjectInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if input.CheckID <= 0 {
		return toolutil.ErrRequiredInt64("deleteProjectExternalStatusCheck", "check_id")
	}
	_, err := client.GL().ExternalStatusChecks.DeleteProjectExternalStatusCheck(string(input.ProjectID), input.CheckID, &gl.DeleteProjectExternalStatusCheckOptions{}, gl.WithContext(ctx))
	if err != nil {
		// The license check answers 401, and from 19.5 a caller without the
		// Maintainer role is answered 403 before the service runs. Before
		// 19.5 the route discarded the refusal its service returned and
		// answered that caller 204 with nothing deleted, which nothing on the wire
		// tells apart from a deletion, so the action's usage asks the caller
		// to confirm one on those releases.
		if refusedForLicense(err) {
			return toolutil.WrapErrWithHint("deleteProjectExternalStatusCheck", err, hintStatusCheckLicense)
		}
		if refusedForRole(err) {
			return toolutil.WrapErrWithHint("deleteProjectExternalStatusCheck", err, hintStatusCheckDeleteForbidden)
		}
		return toolutil.WrapErrWithStatusHint("deleteProjectExternalStatusCheck", err, http.StatusNotFound,
			"verify check_id with external_status_check.list_project")
	}
	return nil
}

// UpdateProjectInput defines parameters for the UpdateProjectExternalStatusCheck action.
type UpdateProjectInput struct {
	ProjectID          toolutil.StringOrInt `json:"project_id"            jsonschema:"Project ID or URL-encoded path,required"`
	CheckID            int64                `json:"check_id"              jsonschema:"External status check ID to update,required"`
	Name               string               `json:"name,omitempty"        jsonschema:"Updated name"`
	ExternalURL        string               `json:"external_url,omitempty" jsonschema:"Updated external URL" secret:"url"`
	SharedSecret       *string              `json:"shared_secret,omitempty" jsonschema:"Updated shared secret for HMAC verification. Pass an empty string to remove it, after which GitLab stops signing its requests. Omit the field to leave it untouched" secret:"true"`
	ProtectedBranchIDs []int64              `json:"protected_branch_ids,omitempty" jsonschema:"Updated protected branch IDs. Pass [] to scope the check to every branch again. Omit the field to leave them untouched"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms pointing the check at the host external_url names, or replacing or removing its shared secret. Pass true only after the user approves that. Only required when the call sends external_url or shared_secret. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// confirmStatusCheckDelivery asks the caller to confirm an update that
// points an external status check at a host, or replaces or removes its shared
// secret, and returns nil when the update may proceed.
//
// Updating a check is not destructive by itself, and is deliberately not
// classified as such: its name and the branches it covers are undone by the
// same action. Two settings are not. external_url is where GitLab sends
// every merge request of the project from then on, which is what creating
// the check does and why that is destructive. And shared_secret is
// write-only: GitLab never returns it, so the one an update replaces or
// removes is gone unless the caller kept it, and without one GitLab stops
// signing what it sends the check.
//
// The arguments alone decide. GitLab publishes no route for one check, only
// the project's list, so telling an address that differs from the current
// one would cost a paged read on every such update, and an update that names
// the address is in practice the one that changes it. The question shows the
// address as its origin alone, fenced as a value, and never the secret.
func confirmStatusCheckDelivery(ctx context.Context, input UpdateProjectInput) error {
	var changes []i18n.Message
	if input.ExternalURL != "" {
		changes = append(changes, i18n.New(i18n.ConfirmStatusCheckURL, i18n.S("url", toolutil.ConsentURLOrigin(input.ExternalURL))))
	}
	if input.SharedSecret != nil {
		if *input.SharedSecret == "" {
			changes = append(changes, i18n.New(i18n.ConfirmStatusCheckSecretRemoved))
		} else {
			changes = append(changes, i18n.New(i18n.ConfirmStatusCheckSecret))
		}
	}
	if len(changes) == 0 {
		return nil
	}
	question := i18n.New(i18n.ConfirmStatusCheck,
		i18n.S("check", strconv.FormatInt(input.CheckID, 10)),
		i18n.M("target", toolutil.ConfirmTargetProject(string(input.ProjectID))),
		i18n.L("changes", changes...))
	return toolutil.ConfirmGuardedCall(ctx, "updateProjectExternalStatusCheck", toolutil.StatusCheckConfirmID, question,
		"the user declined changing where the check sends merge requests or its shared secret; send the update without external_url and shared_secret, or leave the check as it is")
}

// UpdateProjectExternalStatusCheck updates an external status check for a
// project. An update that sends external_url or shared_secret is confirmed
// first, as [confirmStatusCheckDelivery] describes.
func UpdateProjectExternalStatusCheck(ctx context.Context, client *gitlabclient.Client, input UpdateProjectInput) (ProjectStatusCheckOutput, error) {
	if err := ctx.Err(); err != nil {
		return ProjectStatusCheckOutput{}, err
	}
	if input.ProjectID == "" {
		return ProjectStatusCheckOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.CheckID <= 0 {
		return ProjectStatusCheckOutput{}, toolutil.ErrRequiredInt64("updateProjectExternalStatusCheck", "check_id")
	}
	if err := confirmStatusCheckDelivery(ctx, input); err != nil {
		return ProjectStatusCheckOutput{}, err
	}
	opts := &gl.UpdateProjectExternalStatusCheckOptions{}
	if input.Name != "" {
		opts.Name = new(input.Name)
	}
	if input.ExternalURL != "" {
		opts.ExternalURL = new(input.ExternalURL)
	}
	// Presence decides, never emptiness: "" removes the shared secret, and []
	// takes every protected branch off the check, which GitLab stores (measured
	// on 19.5.0-ee, issue 1306).
	opts.SharedSecret = input.SharedSecret
	if input.ProtectedBranchIDs != nil {
		opts.ProtectedBranchIDs = &input.ProtectedBranchIDs
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	check, _, err := client.GL().ExternalStatusChecks.UpdateProjectExternalStatusCheck(string(input.ProjectID), input.CheckID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return ProjectStatusCheckOutput{}, toolutil.WrapErrWithHint("updateProjectExternalStatusCheck", err, hintStatusCheckMaintainer)
		}
		return ProjectStatusCheckOutput{}, toolutil.WrapErrWithStatusHint("updateProjectExternalStatusCheck", err, http.StatusNotFound,
			"verify check_id with external_status_check.list_project; name must remain unique; external_url must be valid HTTPS")
	}
	return capturedStatusCheck("updateProjectExternalStatusCheck", check, captured)
}

// RetryProjectInput defines parameters for the RetryFailedExternalStatusCheckForProjectMR action.
type RetryProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request internal ID,required"`
	CheckID   int64                `json:"check_id"   jsonschema:"External status check ID to retry,required"`
}

// RetryFailedExternalStatusCheckForProjectMR retries a failed external status check for a project merge request.
func RetryFailedExternalStatusCheckForProjectMR(ctx context.Context, client *gitlabclient.Client, input RetryProjectInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if input.MRIID <= 0 {
		return toolutil.ErrRequiredInt64("retryFailedExternalStatusCheckForProjectMR", "merge_request_iid")
	}
	if input.CheckID <= 0 {
		return toolutil.ErrRequiredInt64("retryFailedExternalStatusCheckForProjectMR", "check_id")
	}
	_, err := client.GL().ExternalStatusChecks.RetryFailedExternalStatusCheckForProjectMergeRequest(string(input.ProjectID), input.MRIID, input.CheckID, &gl.RetryFailedExternalStatusCheckForProjectMergeRequestOptions{}, gl.WithContext(ctx))
	if err != nil {
		if refusedForLicense(err) {
			return toolutil.WrapErrWithHint("retryFailedExternalStatusCheckForProjectMR", err, hintStatusCheckLicense)
		}
		if refusedForRole(err) {
			return toolutil.WrapErrWithHint("retryFailedExternalStatusCheckForProjectMR", err,
				"retrying a status check needs at least the Developer role on the project")
		}
		return toolutil.WrapErrWithStatusHint("retryFailedExternalStatusCheckForProjectMR", err, http.StatusUnprocessableEntity,
			"check must currently be in 'failed' state to retry; verify status with external_status_check.list_project_mr_checks; rate-limited per project")
	}
	return nil
}

// SetProjectStatusInput defines parameters for the SetProjectMRExternalStatusCheckStatus action.
type SetProjectStatusInput struct {
	ProjectID             toolutil.StringOrInt `json:"project_id"                jsonschema:"Project ID or URL-encoded path,required"`
	MRIID                 int64                `json:"merge_request_iid"                    jsonschema:"Merge request internal ID,required"`
	SHA                   string               `json:"sha"                       jsonschema:"Full SHA of the merge request's head commit, 40 hex characters or 64 in a SHA-256 repository, as merge_request.get returns it in sha. GitLab answers 409 when it is not the head,required"`
	ExternalStatusCheckID int64                `json:"external_status_check_id"  jsonschema:"External status check ID to update,required"`
	Status                string               `json:"status"                    jsonschema:"Status to set: passed, failed or pending,required"`
}

// SetProjectMRExternalStatusCheckStatus sets the status of an external status check for a project merge request.
func SetProjectMRExternalStatusCheckStatus(ctx context.Context, client *gitlabclient.Client, input SetProjectStatusInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if input.MRIID <= 0 {
		return toolutil.ErrRequiredInt64("setProjectMRExternalStatusCheckStatus", "merge_request_iid")
	}
	if input.SHA == "" {
		return toolutil.ErrFieldRequired("sha")
	}
	if input.ExternalStatusCheckID <= 0 {
		return toolutil.ErrRequiredInt64("setProjectMRExternalStatusCheckStatus", "external_status_check_id")
	}
	if input.Status == "" {
		return toolutil.ErrFieldRequired("status")
	}
	opts := &gl.SetProjectMergeRequestExternalStatusCheckStatusOptions{
		SHA:                   new(input.SHA),
		ExternalStatusCheckID: new(input.ExternalStatusCheckID),
		Status:                new(input.Status),
	}
	_, err := client.GL().ExternalStatusChecks.SetProjectMergeRequestExternalStatusCheckStatus(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx))
	if err != nil {
		if refusedForLicense(err) {
			return toolutil.WrapErrWithHint("setProjectMRExternalStatusCheckStatus", err, hintStatusCheckLicense)
		}
		if refusedForRole(err) {
			return toolutil.WrapErrWithHint("setProjectMRExternalStatusCheckStatus", err,
				"setting a status check's status needs permission to approve the merge request")
		}
		return toolutil.WrapErrWithStatusHint("setProjectMRExternalStatusCheckStatus", err, http.StatusBadRequest,
			"sha must match the current MR head (use merge_request.get to confirm); status must be 'passed', 'failed' or 'pending'; only the external service that created the check (HMAC-authenticated) can set its status")
	}
	return nil
}
