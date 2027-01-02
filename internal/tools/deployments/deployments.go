// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package deployments

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	errDeploymentIDRequired = "deployment_id is required and must be > 0"
	opCreateDeployment      = "create deployment"
	opUpdateDeployment      = "update deployment"
)

// ---------------------------------------------------------------------------
// Input types
// ---------------------------------------------------------------------------.

// ListInput contains parameters for listing project deployments.
type ListInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"                jsonschema:"Project ID or URL-encoded path,required"`
	OrderBy        string               `json:"order_by,omitempty"        jsonschema:"Order by id or iid or created_at or updated_at or finished_at (default: id). finished_at needs finished_after or finished_before, or a status of success, failed or canceled"`
	Sort           string               `json:"sort,omitempty"            jsonschema:"Sort order: asc or desc (default: asc)"`
	Environment    string               `json:"environment,omitempty"     jsonschema:"Filter by environment name"`
	Status         string               `json:"status,omitempty"          jsonschema:"Filter by status: created or running or success or failed or canceled or skipped or blocked"`
	UpdatedAfter   string               `json:"updated_after,omitempty"   jsonschema:"Return deployments updated after this RFC3339 timestamp. Needs order_by updated_at, and cannot be combined with finished_after or finished_before"`
	UpdatedBefore  string               `json:"updated_before,omitempty"  jsonschema:"Return deployments updated before this RFC3339 timestamp. Needs order_by updated_at, and cannot be combined with finished_after or finished_before"`
	FinishedAfter  string               `json:"finished_after,omitempty"  jsonschema:"Return deployments finished after this RFC3339 timestamp. Needs order_by finished_at and status success, and cannot be combined with updated_after or updated_before"`
	FinishedBefore string               `json:"finished_before,omitempty" jsonschema:"Return deployments finished before this RFC3339 timestamp. Needs order_by finished_at and status success, and cannot be combined with updated_after or updated_before"`
	toolutil.PaginationInput
}

// GetInput contains parameters for retrieving a single deployment.
type GetInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	DeploymentID int                  `json:"deployment_id"  jsonschema:"Deployment ID,required"`
}

// CreateInput contains parameters for creating a deployment.
type CreateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	Environment string               `json:"environment"       jsonschema:"Name of the environment to deploy to,required"`
	Ref         string               `json:"ref"               jsonschema:"Git branch or tag to deploy,required"`
	SHA         string               `json:"sha"               jsonschema:"Git SHA to deploy,required"`
	Tag         *bool                `json:"tag,omitempty"     jsonschema:"Whether the ref is a tag: false for a branch ref, true for a tag ref,required"`
	Status      string               `json:"status,omitempty"  jsonschema:"Initial deployment status: running or success or failed or canceled. GitLab 19 rejects created when creating a deployment,required"`
}

// UpdateInput contains parameters for updating a deployment status.
type UpdateInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	DeploymentID int                  `json:"deployment_id"  jsonschema:"Deployment ID,required"`
	Status       string               `json:"status"         jsonschema:"New deployment status: running or success or failed or canceled,required"`
}

// DeleteInput contains parameters for deleting a deployment.
type DeleteInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	DeploymentID int                  `json:"deployment_id"  jsonschema:"Deployment ID,required"`
}

// ---------------------------------------------------------------------------
// Output types
// ---------------------------------------------------------------------------.

// Output represents a single deployment in MCP responses, reconciled 1:1 with
// the documented Deployments API response (doc/api/deployments.md). The nested
// user, environment, and deployable objects are documented reference subsets of
// the corresponding gl.Deployment sub-objects.
type Output struct {
	toolutil.HintableOutput
	ID          int                `json:"id"`
	IID         int                `json:"iid"`
	Ref         string             `json:"ref"`
	SHA         string             `json:"sha"`
	Status      string             `json:"status"`
	CreatedAt   string             `json:"created_at,omitempty"`
	UpdatedAt   string             `json:"updated_at,omitempty"`
	User        *UserOutput        `json:"user,omitempty"`
	Environment *EnvironmentOutput `json:"environment,omitempty"`
	Deployable  *DeployableOutput  `json:"deployable,omitempty"`
	// Approvals is what has been recorded against the deployment,
	// ApprovalSummary the rules it is counted against, and
	// PendingApprovalCount how many are still outstanding. A deployment that
	// needs no approval carries them empty, on any Enterprise Edition build.
	Approvals            []toolutil.DeploymentApprovalOutput       `json:"approvals,omitempty" build:"ee"`
	ApprovalSummary      *toolutil.DeploymentApprovalSummaryOutput `json:"approval_summary,omitempty" build:"ee"`
	PendingApprovalCount int64                                     `json:"pending_approval_count" build:"ee"`
}

// ListOutput represents a paginated list of deployments.
type ListOutput struct {
	toolutil.HintableOutput
	Deployments []Output                  `json:"deployments"`
	Pagination  toolutil.PaginationOutput `json:"pagination"`
}

// ---------------------------------------------------------------------------
// Raw REST superset fetch
// ---------------------------------------------------------------------------.

// deploymentAPI is the raw-fetch superset of a deployment. It embeds the SDK
// gitlab.Deployment so every documented scalar and sub-object decodes through the
// SDK's own unmarshalling, and overrides the deployable key with deployableAPI to
// additionally capture the documented deployable.project object that the SDK omits.
//
// The named Deployable field shadows the embedded gitlab.Deployment.Deployable
// for the "deployable" JSON key (encoding/json prefers the shallower field), so a
// single Do(&superset) unmarshal yields both the full SDK deployment shape and the
// raw project sub-object. The embedded deployment's own Deployable stays zero and
// is never read.
type deploymentAPI struct {
	gitlab.Deployment
	Deployable deployableAPI `json:"deployable"`
	// The extended deployment entity sends these two on every deployment and
	// the SDK's struct carries neither. The third field of that entity,
	// pending_approval_count, decodes into the embedded Deployment, which
	// models it since client-go v3.46.1.
	Approvals       []toolutil.DeploymentApprovalOutput       `json:"approvals"`
	ApprovalSummary *toolutil.DeploymentApprovalSummaryOutput `json:"approval_summary"`
}

// deployableAPI is the raw-fetch superset of gl.DeploymentDeployable. It embeds
// the SDK type for all documented deployable fields and adds the SDK-missing
// project sub-object. A nil Project (older instances omit the key) is naturally
// tolerated and yields an omitted output field.
type deployableAPI struct {
	gitlab.DeploymentDeployable
	Project *DeployableProjectOutput `json:"project,omitempty"`
}

// rawGetDeployment issues a raw REST GET against a single-deployment path,
// decoding the documented superset (including deployable.project) into a
// [deploymentAPI]. A single unmarshal is naturally tolerant of older instances
// that omit deployable.project. The single-resource path carries no pagination,
// so the gl.Response is not returned.
func rawGetDeployment(ctx context.Context, client *gitlabclient.Client, path string) (*deploymentAPI, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gitlab.RequestOptionFunc{gitlab.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	var d deploymentAPI
	_, err = client.GL().Do(req, &d)
	return &d, err
}

// rawListDeployments issues a raw REST GET against the deployments list path,
// decoding the documented superset into a slice of [deploymentAPI]. The opts
// encode ordering, filters, and pagination via their url struct tags, and the
// returned gl.Response preserves the pagination headers for
// [toolutil.PaginationFromResponse].
func rawListDeployments(ctx context.Context, client *gitlabclient.Client, path string, opts *gitlab.ListProjectDeploymentsOptions) ([]*deploymentAPI, *gitlab.Response, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, opts, []gitlab.RequestOptionFunc{gitlab.WithContext(ctx)})
	if err != nil {
		return nil, nil, err
	}
	var deployments []*deploymentAPI
	resp, err := client.GL().Do(req, &deployments)
	return deployments, resp, err
}

// ---------------------------------------------------------------------------
// Converter
// ---------------------------------------------------------------------------.

// toOutput converts the GitLab API response to the tool output format, filling
// from the decoded deployment and from what the capture read beside it.
func toOutput(d *gitlab.Deployment, extra toolutil.DeploymentExtra) Output {
	return Output{
		ID:                   int(d.ID),
		IID:                  int(d.IID),
		Ref:                  d.Ref,
		SHA:                  d.SHA,
		Status:               d.Status,
		Approvals:            extra.Approvals,
		ApprovalSummary:      extra.ApprovalSummary,
		PendingApprovalCount: pendingApprovalCount(d),
		CreatedAt:            toolutil.FormatTimePtr(d.CreatedAt),
		UpdatedAt:            toolutil.FormatTimePtr(d.UpdatedAt),
		User:                 projectUserOutput(d.User),
		Environment:          environmentOutput(d.Environment),
		Deployable:           deployableOutput(d.Deployable, nil),
	}
}

// toOutputAPI converts the raw-fetch superset to the tool output format,
// surfacing the SDK-missing deployable.project object alongside the standard
// SDK-decoded fields.
func toOutputAPI(d *deploymentAPI) Output {
	return Output{
		ID:          int(d.ID),
		IID:         int(d.IID),
		Ref:         d.Ref,
		SHA:         d.SHA,
		Status:      d.Status,
		CreatedAt:   toolutil.FormatTimePtr(d.CreatedAt),
		UpdatedAt:   toolutil.FormatTimePtr(d.UpdatedAt),
		User:        projectUserOutput(d.User),
		Environment: environmentOutput(d.Environment),
		Deployable:  deployableOutput(d.Deployable.DeploymentDeployable, d.Deployable.Project),

		Approvals:            d.Approvals,
		ApprovalSummary:      d.ApprovalSummary,
		PendingApprovalCount: pendingApprovalCount(&d.Deployment),
	}
}

// pendingApprovalCount is how many approvals the deployment still waits for.
// GitLab's extended deployment entity exposes the count under no condition,
// so an answer without it is an older instance's, and a deployment that names
// no outstanding approval is one waiting for none.
func pendingApprovalCount(d *gitlab.Deployment) int64 {
	if d.PendingApprovalCount == nil {
		return 0
	}
	return *d.PendingApprovalCount
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------.

// List lists resources for the deployments package.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if input.ProjectID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if err := ctx.Err(); err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gitlab.ListProjectDeploymentsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.OrderBy != "" {
		opts.OrderBy = &input.OrderBy
	}
	if input.Sort != "" {
		opts.Sort = &input.Sort
	}
	if input.Environment != "" {
		opts.Environment = &input.Environment
	}
	if input.Status != "" {
		opts.Status = &input.Status
	}
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "updated_after", Value: input.UpdatedAfter, Dest: &opts.UpdatedAfter},
		toolutil.TimeInput{Field: "updated_before", Value: input.UpdatedBefore, Dest: &opts.UpdatedBefore},
		toolutil.TimeInput{Field: "finished_after", Value: input.FinishedAfter, Dest: &opts.FinishedAfter},
		toolutil.TimeInput{Field: "finished_before", Value: input.FinishedBefore, Dest: &opts.FinishedBefore},
	); err != nil {
		return ListOutput{}, err
	}

	// Raw REST fetch so the documented deployable.project object
	// ({ci_job_token_scope_enabled}), absent from gl.DeploymentDeployable, is
	// surfaced 1:1 with the Deployments API. A single unmarshal is naturally
	// tolerant of older instances that omit the field.
	path := fmt.Sprintf("projects/%s/deployments", gitlab.PathEscape(string(input.ProjectID)))
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	deployments, resp, err := rawListDeployments(ctx, client, path, opts)
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("list deployments", err, http.StatusNotFound,
			"verify project_id with project.get; deployments are populated by CI/CD jobs that run in environments")
	}

	items := make([]Output, 0, len(deployments))
	for _, d := range deployments {
		items = append(items, toOutputAPI(d))
	}
	toolutil.FillEmbeddedUsers(captured, &items)

	return ListOutput{
		Deployments: items,
		Pagination:  toolutil.PaginationFromResponse(resp),
	}, nil
}

// Get retrieves resources for the deployments package.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.DeploymentID == 0 {
		return Output{}, errors.New(errDeploymentIDRequired)
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	// Raw REST fetch so the documented deployable.project object
	// ({ci_job_token_scope_enabled}), absent from gl.DeploymentDeployable, is
	// surfaced 1:1 with the Deployments API. A single unmarshal is naturally
	// tolerant of older instances that omit the field.
	path := fmt.Sprintf("projects/%s/deployments/%d", gitlab.PathEscape(string(input.ProjectID)), input.DeploymentID)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	d, err := rawGetDeployment(ctx, client, path)
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("get deployment", err, http.StatusNotFound,
			"verify deployment_id with environment.deployment_list. Deployment IDs are project-scoped")
	}

	out := toOutputAPI(d)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// Create creates resources for the deployments package.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.Environment == "" {
		return Output{}, toolutil.ErrFieldRequired("environment")
	}
	if input.Ref == "" {
		return Output{}, toolutil.ErrFieldRequired("ref")
	}
	if input.SHA == "" {
		return Output{}, toolutil.ErrFieldRequired("sha")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gitlab.CreateProjectDeploymentOptions{
		Environment: &input.Environment,
		Ref:         &input.Ref,
		SHA:         &input.SHA,
	}
	if input.Tag != nil {
		opts.Tag = input.Tag
	}
	if input.Status != "" {
		status := gitlab.DeploymentStatusValue(input.Status)
		opts.Status = &status
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	d, _, err := client.GL().Deployments.CreateProjectDeployment(string(input.ProjectID), opts, gitlab.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint(opCreateDeployment, err,
				"creating a deployment requires Developer role or higher, and on a protected environment being among those allowed to deploy to it")
		}
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			// GitLab 19 rejects requests that omit tag or that pass status
			// "created"; each drift needs its own corrective field hint.
			switch {
			case toolutil.ContainsAny(err, "tag is missing"):
				return Output{}, toolutil.WrapErrWithHint(opCreateDeployment, err,
					"GitLab 19 requires the tag field explicitly. Retry with tag:false for branch refs or tag:true for tag refs")
			case toolutil.ContainsAny(err, "status does not have a valid value"):
				return Output{}, toolutil.WrapErrWithHint(opCreateDeployment, err,
					"the API accepts status running, success, failed, or canceled when creating a deployment. GitLab 19 rejects 'created'; retry with one of the accepted values")
			}
			return Output{}, toolutil.WrapErrWithHint(opCreateDeployment, err,
				"sha has to be a commit of the project and ref an existing branch or tag. GitLab creates the environment when no environment has that name")
		}
		return Output{}, toolutil.WrapErrWithMessage(opCreateDeployment, err)
	}
	extra, err := toolutil.CapturedDeployment(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(opCreateDeployment, err)
	}

	out := toOutput(d, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// Update updates resources for the deployments package.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.DeploymentID == 0 {
		return Output{}, errors.New(errDeploymentIDRequired)
	}
	if input.Status == "" {
		return Output{}, toolutil.ErrFieldRequired("status")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	status := gitlab.DeploymentStatusValue(input.Status)
	opts := &gitlab.UpdateProjectDeploymentOptions{
		Status: &status,
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	d, _, err := client.GL().Deployments.UpdateProjectDeployment(string(input.ProjectID), int64(input.DeploymentID), opts, gitlab.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint(opUpdateDeployment, err,
				"status takes running, success, failed or canceled. GitLab refuses the status it already has, and running for a deployment that has already started or finished")
		}
		return Output{}, toolutil.WrapErrWithStatusHint(opUpdateDeployment, err, http.StatusNotFound,
			"verify deployment_id with environment.deployment_list")
	}
	extra, err := toolutil.CapturedDeployment(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(opUpdateDeployment, err)
	}

	out := toOutput(d, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// Delete deletes resources for the deployments package.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if input.DeploymentID == 0 {
		return errors.New(errDeploymentIDRequired)
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	_, err := client.GL().Deployments.DeleteProjectDeployment(string(input.ProjectID), int64(input.DeploymentID), gitlab.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return toolutil.WrapErrWithHint("delete deployment", err,
				"deleting a deployment requires Maintainer role or higher, and on a protected environment being among those allowed to deploy to it")
		}
		return toolutil.WrapErrWithStatusHint("delete deployment", err, http.StatusNotFound,
			"verify deployment_id with environment.deployment_list")
	}
	return nil
}

// Approve or Reject Deployment.

// ApproveOrRejectInput defines parameters for approving or rejecting a blocked deployment.
type ApproveOrRejectInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	DeploymentID  int                  `json:"deployment_id" jsonschema:"Deployment ID,required"`
	Status        string               `json:"status" jsonschema:"Approval status: approved or rejected,required"`
	Comment       string               `json:"comment,omitempty" jsonschema:"Optional comment for the approval or rejection"`
	RepresentedAs string               `json:"represented_as,omitempty" jsonschema:"Name of the approval rule to act as, when the user belongs to multiple approval rules"`
}

// ApproveOrRejectOutput represents the result of approving or rejecting a
// deployment: the sentence this server composes, and the approval GitLab
// recorded (Entities::Deployments::Approval), which client-go's
// ApproveOrRejectProjectDeployment does not decode at all and is read from the
// captured response (ADR-0021).
type ApproveOrRejectOutput struct {
	toolutil.HintableOutput
	Message  string                             `json:"message"`
	Approval *toolutil.DeploymentApprovalOutput `json:"approval,omitempty"`
}

// approvalError wraps what GitLab answered an approval with, under the hint
// its status means. The route asks for the right to read the deployment and
// answers 403 without it; everything about the approval itself, the approver
// included, is refused with a 400 whose message names the reason; and it is
// mounted by the Enterprise Edition alone, so a 404 is either a deployment the
// project does not have or an instance without the route.
func approvalError(err error) error {
	const op = "approve_or_reject_deployment"
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err,
			"this user may not read the deployments of this project, which a member needs Reporter role or higher for")
	}
	if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
		return toolutil.WrapErrWithHint(op, err,
			"GitLab takes an approval only for a deployment that is waiting for one, from a user allowed to approve it. See what it waits for with environment.deployment_get")
	}
	return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
		"verify deployment_id with environment.deployment_list. A GitLab Community Edition instance has no deployment approvals and answers this for every deployment")
}

// ApproveOrReject approves or rejects a blocked deployment.
func ApproveOrReject(ctx context.Context, client *gitlabclient.Client, input ApproveOrRejectInput) (ApproveOrRejectOutput, error) {
	if input.ProjectID == "" {
		return ApproveOrRejectOutput{}, errors.New("approve_or_reject_deployment: project_id is required")
	}
	if input.DeploymentID == 0 {
		return ApproveOrRejectOutput{}, errors.New("approve_or_reject_deployment: deployment_id is required")
	}
	if input.Status != "approved" && input.Status != "rejected" {
		return ApproveOrRejectOutput{}, toolutil.ErrInvalidEnum("status", input.Status, []string{"approved", "rejected"})
	}

	opts := &gitlab.ApproveOrRejectProjectDeploymentOptions{
		Status: new(gitlab.DeploymentApprovalStatus(input.Status)),
	}
	if input.Comment != "" {
		opts.Comment = new(input.Comment)
	}
	if input.RepresentedAs != "" {
		opts.RepresentedAs = new(input.RepresentedAs)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	_, err := client.GL().Deployments.ApproveOrRejectProjectDeployment(
		string(input.ProjectID), int64(input.DeploymentID), opts, gitlab.WithContext(ctx),
	)
	if err != nil {
		return ApproveOrRejectOutput{}, approvalError(err)
	}
	var approval toolutil.DeploymentApprovalOutput
	if err = captured.Decode(&approval); err != nil {
		return ApproveOrRejectOutput{}, toolutil.WrapErr("approve_or_reject_deployment", err)
	}

	return ApproveOrRejectOutput{
		Message:  fmt.Sprintf("Deployment #%d %s successfully", input.DeploymentID, input.Status),
		Approval: &approval,
	}, nil
}
