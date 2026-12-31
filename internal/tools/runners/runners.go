// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package runners

import (
	"context"
	"errors"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/jobs"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const errRunnerIDRequired = "runner_id is required and must be > 0"

// Operation names, each used by its handler's request, hint and capture
// errors alike.
const (
	opUpdateRunner        = "update runner details"
	opEnableProjectRunner = "enable project runner"
	opRegisterRunner      = "register new runner"
)

// hintRunnerNotFound is the 404 hint shared by runner tools.
const hintRunnerNotFound = "runner not found. Verify runner_id with runner.list"

// ---------------------------------------------------------------------------
// Output types
// ---------------------------------------------------------------------------.

// Output represents a GitLab CI Runner in responses. Field set mirrors
// gl.Runner one-to-one, including the deprecated Active/IPAddress fields and the
// registration Token/TokenExpiresAt returned by create/register endpoints,
// plus what lib/api/entities/ci/runner.rb sends on every runner and the SDK
// does not carry, read from the captured response (ADR-0021): when it was
// created, who created it when the caller may read that user, and the job
// execution status.
type Output struct {
	toolutil.HintableOutput
	ID                 int64                     `json:"id"`
	Description        string                    `json:"description"`
	Name               string                    `json:"name"`
	Paused             bool                      `json:"paused"`
	IsShared           bool                      `json:"is_shared"`
	RunnerType         string                    `json:"runner_type"`
	Online             bool                      `json:"online"`
	Status             string                    `json:"status"`
	CreatedAt          string                    `json:"created_at,omitempty"`
	CreatedBy          *toolutil.UserBasicOutput `json:"created_by,omitempty"`
	JobExecutionStatus string                    `json:"job_execution_status,omitempty"`
	// UUID is the runner's UUID, which
	// lib/api/entities/ci/runner_with_uuid.rb sends from 19.6 on the runner
	// lists and on one runner (runners.md).
	UUID string `json:"uuid,omitempty"`
	// Active mirrors the deprecated gl.Runner.Active flag (use Paused instead).
	Active bool `json:"active"`
	// IPAddress mirrors the deprecated gl.Runner.IPAddress (empty from 17.0 on).
	IPAddress string `json:"ip_address,omitempty"`
	// Token is the authentication token returned by register/create responses.
	Token string `json:"token,omitempty"`
	// TokenExpiresAt is the registration token expiry returned by register.
	TokenExpiresAt string `json:"token_expires_at,omitempty"`
}

// RunnerDetailsProjectOutput mirrors gl.RunnerDetailsProject one-to-one.
type RunnerDetailsProjectOutput struct {
	ID                int64  `json:"id"`
	Name              string `json:"name"`
	NameWithNamespace string `json:"name_with_namespace"`
	Path              string `json:"path"`
	PathWithNamespace string `json:"path_with_namespace"`
}

// RunnerDetailsGroupOutput mirrors gl.RunnerDetailsGroup one-to-one.
type RunnerDetailsGroupOutput struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	WebURL string `json:"web_url"`
}

// DetailsOutput represents detailed runner information. Field set mirrors
// gl.RunnerDetails one-to-one, including the deprecated
// Active/Architecture/Platform/Revision/Version/IPAddress fields and the full
// Groups/Projects sub-object arrays.
//
// The one field of gl.RunnerDetails it does not carry is Token. GitLab mints a
// runner's authentication token once, at registration, and answers with it
// there and nowhere else: the responses of GET /runners/:id and PUT /runners/:id
// name every field below and no token (GitLab's own generated OpenAPI document),
// while POST /runners answers with id, token and token_expires_at, which is what
// [Output] carries. Publishing it here promised a secret the endpoint never
// sends, so a model was told to read a value that is always empty.
type DetailsOutput struct {
	toolutil.HintableOutput
	ID              int64                        `json:"id"`
	Description     string                       `json:"description"`
	Name            string                       `json:"name"`
	Paused          bool                         `json:"paused"`
	IsShared        bool                         `json:"is_shared"`
	RunnerType      string                       `json:"runner_type"`
	Online          bool                         `json:"online"`
	Status          string                       `json:"status"`
	ContactedAt     string                       `json:"contacted_at,omitempty"`
	MaintenanceNote string                       `json:"maintenance_note,omitempty"`
	TagList         []string                     `json:"tag_list,omitempty"`
	RunUntagged     bool                         `json:"run_untagged"`
	Locked          bool                         `json:"locked"`
	AccessLevel     string                       `json:"access_level"`
	MaximumTimeout  int64                        `json:"maximum_timeout,omitempty"`
	Groups          []RunnerDetailsGroupOutput   `json:"groups,omitempty"`
	Projects        []RunnerDetailsProjectOutput `json:"projects,omitempty"`
	// CreatedAt, CreatedBy and JobExecutionStatus are what
	// lib/api/entities/ci/runner.rb sends on every runner and
	// gl.RunnerDetails does not carry, read from the captured response
	// (ADR-0021); created_by is sent to a caller allowed to read the user.
	CreatedAt          string                    `json:"created_at,omitempty"`
	CreatedBy          *toolutil.UserBasicOutput `json:"created_by,omitempty"`
	JobExecutionStatus string                    `json:"job_execution_status,omitempty"`
	// TokenExpiresAt is when the runner's authentication token expires, which
	// lib/api/entities/ci/runner_details.rb sends from 19.5 to a caller allowed
	// to read the runner's sensitive data, also read from the capture.
	TokenExpiresAt string `json:"token_expires_at,omitempty"`
	// UUID is the runner's UUID, which
	// lib/api/entities/ci/runner_with_uuid.rb sends from 19.6 on the runner
	// lists and on one runner (runners.md).
	UUID string `json:"uuid,omitempty"`
	// Active mirrors the deprecated gl.RunnerDetails.Active flag.
	Active bool `json:"active"`
	// Architecture mirrors the deprecated gl.RunnerDetails.Architecture.
	Architecture string `json:"architecture,omitempty"`
	// Platform mirrors the deprecated gl.RunnerDetails.Platform.
	Platform string `json:"platform,omitempty"`
	// Revision mirrors the deprecated gl.RunnerDetails.Revision.
	Revision string `json:"revision,omitempty"`
	// Version mirrors the deprecated gl.RunnerDetails.Version.
	Version string `json:"version,omitempty"`
	// IPAddress mirrors the deprecated gl.RunnerDetails.IPAddress.
	IPAddress string `json:"ip_address,omitempty"`
}

// ListOutput holds a paginated list of runners.
type ListOutput struct {
	toolutil.HintableOutput
	Runners    []Output                  `json:"runners"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// JobListOutput holds a paginated list of runner jobs.
type JobListOutput struct {
	toolutil.HintableOutput
	Jobs       []jobs.Output             `json:"jobs"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// AuthTokenOutput represents a runner authentication token.
type AuthTokenOutput struct {
	toolutil.HintableOutput
	Token     string `json:"token"`
	ExpiresAt string `json:"token_expires_at,omitempty"`
}

// RegTokenOutput represents a runner *registration* token, carrying exactly
// the fields [AuthTokenOutput] carries and published under the same JSON keys,
// so the actions' schemas are unchanged.
//
// It is a type of its own because the Markdown registry is keyed by type: the
// two tokens are different secrets used in different places, and while the
// three registration resets answered with AuthTokenOutput the registry could
// hold one formatter for the pair. The first registration won, so every
// registration-token reset rendered under the heading "Runner Authentication
// Token" and the auth-token reset was the one that never reached its own
// formatter at all.
type RegTokenOutput struct {
	toolutil.HintableOutput
	Token     string `json:"token"`
	ExpiresAt string `json:"token_expires_at,omitempty"`
}

// ---------------------------------------------------------------------------
// Converters
// ---------------------------------------------------------------------------.

// toOutput converts the GitLab API response to the tool output format, and
// takes the fields the capture read beside the SDK.
func toOutput(r *gl.Runner, extra toolutil.RunnerExtra) Output {
	out := Output{
		ID:                 r.ID,
		Description:        r.Description,
		Name:               r.Name,
		Paused:             r.Paused,
		IsShared:           r.IsShared,
		RunnerType:         r.RunnerType,
		Online:             r.Online,
		Status:             r.Status,
		Active:             r.Active,    //nolint:staticcheck // SA1019: deprecated in client-go, still sent by GitLab, mirrored for 1:1 fidelity; use Paused.
		IPAddress:          r.IPAddress, //nolint:staticcheck // SA1019: deprecated in client-go, still sent by GitLab, mirrored for 1:1 fidelity.
		Token:              r.Token,
		CreatedAt:          toolutil.FormatTimePtr(extra.CreatedAt),
		CreatedBy:          extra.CreatedBy,
		JobExecutionStatus: extra.JobExecutionStatus,
		UUID:               r.UUID,
	}
	if r.TokenExpiresAt != nil {
		out.TokenExpiresAt = r.TokenExpiresAt.Format(time.RFC3339)
	}
	return out
}

// toDetailsOutput converts the GitLab API response to the tool output
// format, and takes the fields the capture read beside the SDK.
func toDetailsOutput(d *gl.RunnerDetails, extra toolutil.RunnerExtra) DetailsOutput {
	out := DetailsOutput{
		ID:                 d.ID,
		Description:        d.Description,
		Name:               d.Name,
		Paused:             d.Paused,
		IsShared:           d.IsShared,
		RunnerType:         d.RunnerType,
		Online:             d.Online,
		Status:             d.Status,
		MaintenanceNote:    d.MaintenanceNote,
		TagList:            d.TagList,
		RunUntagged:        d.RunUntagged,
		Locked:             d.Locked,
		AccessLevel:        d.AccessLevel,
		MaximumTimeout:     d.MaximumTimeout,
		Active:             d.Active,       //nolint:staticcheck // SA1019: deprecated in client-go, still sent by GitLab, mirrored for 1:1 fidelity; use Paused.
		Architecture:       d.Architecture, //nolint:staticcheck // SA1019: deprecated in client-go, still sent by GitLab, mirrored for 1:1 fidelity.
		Platform:           d.Platform,     //nolint:staticcheck // SA1019: deprecated in client-go, still sent by GitLab, mirrored for 1:1 fidelity.
		Revision:           d.Revision,     //nolint:staticcheck // SA1019: deprecated in client-go, still sent by GitLab, mirrored for 1:1 fidelity.
		Version:            d.Version,      //nolint:staticcheck // SA1019: deprecated in client-go, still sent by GitLab, mirrored for 1:1 fidelity.
		IPAddress:          d.IPAddress,    //nolint:staticcheck // SA1019: deprecated in client-go, still sent by GitLab, mirrored for 1:1 fidelity.
		CreatedAt:          toolutil.FormatTimePtr(extra.CreatedAt),
		CreatedBy:          extra.CreatedBy,
		JobExecutionStatus: extra.JobExecutionStatus,
		TokenExpiresAt:     toolutil.FormatTimePtr(extra.TokenExpiresAt),
		UUID:               d.UUID,
	}
	for _, g := range d.Groups {
		out.Groups = append(out.Groups, RunnerDetailsGroupOutput{
			ID:     g.ID,
			Name:   g.Name,
			WebURL: g.WebURL,
		})
	}
	for _, p := range d.Projects {
		out.Projects = append(out.Projects, RunnerDetailsProjectOutput{
			ID:                p.ID,
			Name:              p.Name,
			NameWithNamespace: p.NameWithNamespace,
			Path:              p.Path,
			PathWithNamespace: p.PathWithNamespace,
		})
	}
	if d.ContactedAt != nil {
		out.ContactedAt = d.ContactedAt.Format(time.RFC3339)
	}
	return out
}

// runnerListRequest carries the union of filter and pagination parameters
// supported by ListRunners, ListProjectRunners, and ListGroupsRunners. Scope
// applies only to the owned/all/project endpoints (gl.ListRunnersOptions and
// its gl.ListProjectRunnersOptions alias): the group's takes none.
type runnerListRequest struct {
	Type          string   `json:"type,omitempty"`
	Status        string   `json:"status,omitempty"`
	Paused        *bool    `json:"paused,omitempty"`
	TagList       []string `json:"tag_list,omitempty"`
	Scope         string   `json:"scope,omitempty"`
	VersionPrefix string   `json:"version_prefix,omitempty"`
	toolutil.PaginationInput
}

// runnerTagList returns a pointer to the request tag list, or nil when empty,
// matching the gl options' *[]string shape.
func runnerTagList(tags []string) *[]string {
	if len(tags) == 0 {
		return nil
	}
	return &tags
}

func buildListRunnersOptions(req runnerListRequest) *gl.ListRunnersOptions {
	opts := &gl.ListRunnersOptions{Paused: req.Paused}
	if req.Type != "" {
		opts.Type = &req.Type
	}
	if req.Status != "" {
		opts.Status = &req.Status
	}
	if tags := runnerTagList(req.TagList); tags != nil {
		opts.TagList = tags
	}
	if req.Scope != "" {
		opts.Scope = &req.Scope //nolint:staticcheck // Scope is deprecated in client-go but mirrored 1:1.
	}
	applyRunnerListOptions(&opts.ListOptions, req)
	return opts
}

func buildProjectRunnersOptions(req runnerListRequest) *gl.ListProjectRunnersOptions {
	opts := &gl.ListProjectRunnersOptions{Paused: req.Paused}
	if req.Type != "" {
		opts.Type = &req.Type
	}
	if req.Status != "" {
		opts.Status = &req.Status
	}
	if tags := runnerTagList(req.TagList); tags != nil {
		opts.TagList = tags
	}
	if req.Scope != "" {
		opts.Scope = &req.Scope //nolint:staticcheck // Scope is deprecated in client-go but mirrored 1:1.
	}
	applyRunnerListOptions(&opts.ListOptions, req)
	return opts
}

func buildGroupRunnersOptions(req runnerListRequest) *gl.ListGroupsRunnersOptions {
	opts := &gl.ListGroupsRunnersOptions{}
	if req.Type != "" {
		opts.Type = &req.Type
	}
	if req.Status != "" {
		opts.Status = &req.Status
	}
	if tags := runnerTagList(req.TagList); tags != nil {
		opts.TagList = tags
	}
	applyRunnerListOptions(&opts.ListOptions, req)
	return opts
}

// applyRunnerListOptions wires offset pagination onto the embedded
// gl.ListOptions shared by every runner list endpoint, all of which GitLab
// pages by offset alone. None of the four routes declares order_by or sort,
// and apply_filter in lib/api/ci/runners.rb (v19.6.1-ee) reads neither, so
// the listings offer no ordering (issue 1670).
func applyRunnerListOptions(opts *gl.ListOptions, req runnerListRequest) {
	if opts == nil {
		return
	}
	toolutil.ApplyListOptions(opts, req.PaginationInput, toolutil.KeysetPaginationInput{})
}

func listOutput(runners []*gl.Runner, extras []toolutil.RunnerExtra, resp *gl.Response) ListOutput {
	items := make([]Output, len(runners))
	for i, r := range runners {
		items[i] = toOutput(r, extras[i])
	}
	return ListOutput{Runners: items, Pagination: toolutil.PaginationFromResponse(resp)}
}

func listRunners(ctx context.Context, req runnerListRequest, operation, hint string, list func(context.Context, *gl.ListRunnersOptions) ([]*gl.Runner, *gl.Response, error)) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	runners, resp, err := list(ctx, buildListRunnersOptions(req))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint(operation, err, http.StatusUnprocessableEntity, hint)
	}
	extras, err := toolutil.CapturedRunners(captured, len(runners))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(operation, err)
	}
	return listOutput(runners, extras, resp), nil
}

func listScopedRunners(ctx context.Context, scopeID toolutil.StringOrInt, requiredField, operation, hint string, req runnerListRequest, list func(context.Context, string, runnerListRequest) ([]*gl.Runner, *gl.Response, error)) (ListOutput, error) {
	if scopeID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired(requiredField)
	}
	if err := ctx.Err(); err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	runners, resp, err := list(ctx, string(scopeID), req)
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint(operation, err, http.StatusNotFound, hint)
	}
	extras, err := toolutil.CapturedRunners(captured, len(runners))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(operation, err)
	}
	return listOutput(runners, extras, resp), nil
}

// ---------------------------------------------------------------------------
// ListRunners — list owned runners
// ---------------------------------------------------------------------------.

// ListInput defines parameters for listing owned runners.
type ListInput struct {
	Type    string   `json:"type,omitempty"     jsonschema:"Runner type filter: instance_type, group_type, project_type"`
	Status  string   `json:"status,omitempty"   jsonschema:"Runner status filter: online, offline, stale, never_contacted"`
	Paused  *bool    `json:"paused,omitempty"   jsonschema:"Filter by paused state"`
	TagList []string `json:"tag_list,omitempty" jsonschema:"List of tags to filter by"`
	Scope   string   `json:"scope,omitempty"    jsonschema:"Deprecated runner scope filter: active, paused, online, offline, stale or never_contacted. GitLab refuses a runner type here. Prefer type and status instead"`

	VersionPrefix string `json:"version_prefix,omitempty" jsonschema:"Only the runners with a manager whose GitLab Runner version starts with this, digits and dots alone (e.g. 18. or 18.7.). GitLab reads it from 16.6, and an older instance ignores it and lists every runner"`
	toolutil.PaginationInput
}

// List returns owned runners with optional filters.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	return listRunners(ctx, runnerListRequest(input), "list runners", "status filter must be one of active|paused|online|offline|never_contacted|stale and type must be instance_type|group_type|project_type",
		func(ctx context.Context, opts *gl.ListRunnersOptions) ([]*gl.Runner, *gl.Response, error) {
			return client.GL().Runners.ListRunners(opts, gl.WithContext(ctx),
				toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"version_prefix": input.VersionPrefix}))
		})
}

// ---------------------------------------------------------------------------
// GetRunnerDetails
// ---------------------------------------------------------------------------.

// GetInput defines parameters for getting runner details.
type GetInput struct {
	RunnerID int64 `json:"runner_id" jsonschema:"Runner ID,required"`

	IncludeProjects *bool `json:"include_projects,omitempty" jsonschema:"false leaves the projects the runner is assigned to out of the answer, which is faster for a runner with many. GitLab includes them when it is left out, and reads it from 18.6"`
}

// Get returns detailed information about a specific runner.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (DetailsOutput, error) {
	if input.RunnerID == 0 {
		return DetailsOutput{}, errors.New(errRunnerIDRequired)
	}
	if err := ctx.Err(); err != nil {
		return DetailsOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	d, _, err := client.GL().Runners.GetRunnerDetails(int(input.RunnerID), gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"include_projects": input.IncludeProjects}))
	if err != nil {
		return DetailsOutput{}, toolutil.WrapErrWithStatusHint("get runner details", err, http.StatusNotFound,
			"runner not found or already deleted. Use runner.list_all (admin) or runner.list to discover current runner_id values")
	}
	extra, err := toolutil.CapturedRunner(captured)
	if err != nil {
		return DetailsOutput{}, toolutil.WrapErr("get runner details", err)
	}
	return toDetailsOutput(d, extra), nil
}

// ---------------------------------------------------------------------------
// UpdateRunnerDetails
// ---------------------------------------------------------------------------.

// UpdateInput defines parameters for updating a runner.
type UpdateInput struct {
	RunnerID int64 `json:"runner_id"                    jsonschema:"Runner ID,required"`
	// The description and the maintenance note are pointers so the empty
	// string that clears either reaches GitLab: Ci::Runner validates their
	// length only (issue 1306).
	Description     *string  `json:"description,omitempty"        jsonschema:"Runner description. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Paused          *bool    `json:"paused,omitempty"             jsonschema:"Pause/unpause the runner"`
	TagList         []string `json:"tag_list,omitempty"           jsonschema:"List of runner tags. Pass [] to remove every tag. Omit the field to leave them untouched"`
	RunUntagged     *bool    `json:"run_untagged,omitempty"       jsonschema:"Whether to run untagged jobs"`
	Locked          *bool    `json:"locked,omitempty"             jsonschema:"Whether runner is locked to current project"`
	AccessLevel     string   `json:"access_level,omitempty"       jsonschema:"Which jobs the runner takes: not_protected those of every ref, ref_protected those of protected refs alone"`
	MaximumTimeout  *int64   `json:"maximum_timeout,omitempty"    jsonschema:"Maximum job timeout in seconds"`
	MaintenanceNote *string  `json:"maintenance_note,omitempty"   jsonschema:"Maintenance note for the runner. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Active          *bool    `json:"active,omitempty"             jsonschema:"Deprecated: runner active state. Prefer paused instead"`
}

// Update modifies a runner's configuration and returns updated details.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (DetailsOutput, error) {
	if input.RunnerID == 0 {
		return DetailsOutput{}, errors.New(errRunnerIDRequired)
	}
	if err := ctx.Err(); err != nil {
		return DetailsOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gl.UpdateRunnerDetailsOptions{
		Description:     input.Description,
		MaintenanceNote: input.MaintenanceNote,
	}
	if input.Paused != nil {
		opts.Paused = input.Paused
	}
	// Presence decides, never emptiness: [] removes every tag, which GitLab
	// stores (measured on 19.5.0-ee, issue 1306).
	if input.TagList != nil {
		opts.TagList = &input.TagList
	}
	if input.RunUntagged != nil {
		opts.RunUntagged = input.RunUntagged
	}
	if input.Locked != nil {
		opts.Locked = input.Locked
	}
	if input.AccessLevel != "" {
		opts.AccessLevel = new(input.AccessLevel)
	}
	if input.MaximumTimeout != nil {
		opts.MaximumTimeout = input.MaximumTimeout
	}
	if input.Active != nil {
		opts.Active = input.Active //nolint:staticcheck // Active is deprecated in client-go but mirrored 1:1.
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	d, _, err := client.GL().Runners.UpdateRunnerDetails(int(input.RunnerID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return DetailsOutput{}, toolutil.WrapErrWithHint(opUpdateRunner, err,
				"updating instance runners requires an admin token; group/project runners require Owner/Maintainer role on the owning scope")
		}
		return DetailsOutput{}, toolutil.WrapErrWithStatusHint(opUpdateRunner, err, http.StatusNotFound,
			hintRunnerNotFound)
	}
	extra, err := toolutil.CapturedRunner(captured)
	if err != nil {
		return DetailsOutput{}, toolutil.WrapErr(opUpdateRunner, err)
	}
	return toDetailsOutput(d, extra), nil
}

// ---------------------------------------------------------------------------
// RemoveRunner
// ---------------------------------------------------------------------------.

// RemoveInput defines parameters for removing a runner.
type RemoveInput struct {
	RunnerID int64 `json:"runner_id" jsonschema:"Runner ID to remove,required"`
}

// Remove deletes a runner by its ID.
func Remove(ctx context.Context, client *gitlabclient.Client, input RemoveInput) error {
	if input.RunnerID == 0 {
		return errors.New(errRunnerIDRequired)
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	_, err := client.GL().Runners.RemoveRunner(int(input.RunnerID), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return toolutil.WrapErrWithHint("remove runner", err,
				"removing instance runners requires an admin token; for project runners use runner.disable_project instead, for group runners require Owner role")
		}
		return toolutil.WrapErrWithStatusHint("remove runner", err, http.StatusNotFound,
			"runner already deleted or never existed. Nothing to remove")
	}
	return nil
}

// ---------------------------------------------------------------------------
// ListRunnerJobs
// ---------------------------------------------------------------------------.

// ListJobsInput defines parameters for listing jobs processed by a runner.
type ListJobsInput struct {
	RunnerID int64  `json:"runner_id"           jsonschema:"Runner ID,required"`
	Status   string `json:"status,omitempty"    jsonschema:"Job status filter: created, waiting_for_resource, preparing, waiting_for_callback, pending, running, success, failed, canceling, canceled, skipped, manual, or scheduled"`
	OrderBy  string `json:"order_by,omitempty"  jsonschema:"Order by field: id, the only one GitLab takes. GitLab applies sort only when order_by is sent"`
	Sort     string `json:"sort,omitempty"      jsonschema:"Sort direction: asc or desc (the default), with order_by set"`
	SystemID string `json:"system_id,omitempty" jsonschema:"Only the jobs that ran on the manager with this system ID, the system_id runner.list_managers answers (e.g. s_89e5e9956577). A system ID the runner does not have answers no jobs. GitLab reads it from 16.8, and an older instance ignores it and lists the jobs of every manager"`
	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// ListJobs returns jobs processed by a specific runner.
func ListJobs(ctx context.Context, client *gitlabclient.Client, input ListJobsInput) (JobListOutput, error) {
	if input.RunnerID == 0 {
		return JobListOutput{}, errors.New(errRunnerIDRequired)
	}
	if err := ctx.Err(); err != nil {
		return JobListOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gl.ListRunnerJobsOptions{}
	if input.Status != "" {
		opts.Status = new(input.Status)
	}
	if input.OrderBy != "" {
		opts.OrderBy = new(input.OrderBy)
	}
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, input.KeysetPaginationInput)

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	// The continuation goes last: it replaces the whole query with that of
	// GitLab's own link, which holds the system_id the listing began with.
	jobList, resp, err := client.GL().Runners.ListRunnerJobs(int(input.RunnerID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"system_id": input.SystemID}),
		toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		return JobListOutput{}, toolutil.WrapErrWithStatusHint("list runner jobs", err, http.StatusNotFound,
			"runner not found. Verify runner_id with runner.get or runner.list")
	}
	return toJobListOutput(jobList, resp, captured)
}

// toJobListOutput converts a page of a runner's jobs, each with the measures
// its captured answer carried, or reports an answer the reader cannot hold.
func toJobListOutput(jobList []*gl.Job, resp *gl.Response, captured *gitlabclient.ResponseCapture) (JobListOutput, error) {
	measures, err := toolutil.CapturedJobs(captured, len(jobList))
	if err != nil {
		return JobListOutput{}, toolutil.WrapErr("list runner jobs", err)
	}
	items := make([]jobs.Output, len(jobList))
	for i, j := range jobList {
		items[i] = jobs.ToOutput(j, measures[i])
	}
	return JobListOutput{Jobs: items, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ---------------------------------------------------------------------------
// ListProjectRunners
// ---------------------------------------------------------------------------.

// ListProjectInput defines parameters for listing project runners.
type ListProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"         jsonschema:"Project ID or URL-encoded path,required"`
	Type      string               `json:"type,omitempty"     jsonschema:"Runner type filter: instance_type, group_type, project_type"`
	Status    string               `json:"status,omitempty"   jsonschema:"Runner status filter: online, offline, stale, never_contacted"`
	Paused    *bool                `json:"paused,omitempty"   jsonschema:"Filter by paused state"`
	TagList   []string             `json:"tag_list,omitempty" jsonschema:"List of tags to filter by"`
	Scope     string               `json:"scope,omitempty"    jsonschema:"Deprecated runner scope filter: a runner type (instance_type, group_type, project_type, or their legacy spellings shared and specific) or a status (active, paused, online, offline, stale, never_contacted). Prefer type and status instead"`

	VersionPrefix string `json:"version_prefix,omitempty" jsonschema:"Only the runners with a manager whose GitLab Runner version starts with this, digits and dots alone (e.g. 18. or 18.7.). GitLab reads it from 16.6, and an older instance ignores it and lists every runner"`
	toolutil.PaginationInput
}

// ListProject returns runners assigned to a specific project.
func ListProject(ctx context.Context, client *gitlabclient.Client, input ListProjectInput) (ListOutput, error) {
	return listScopedRunners(ctx, input.ProjectID, "project_id", "list project runners",
		"verify the project exists with project.get - use namespace/project path or numeric ID",
		runnerListRequest{
			Type: input.Type, Status: input.Status, Paused: input.Paused, TagList: input.TagList,
			Scope: input.Scope, PaginationInput: input.PaginationInput,
		},
		func(ctx context.Context, scopeID string, req runnerListRequest) ([]*gl.Runner, *gl.Response, error) {
			return client.GL().Runners.ListProjectRunners(scopeID, buildProjectRunnersOptions(req), gl.WithContext(ctx),
				toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"version_prefix": input.VersionPrefix}))
		})
}

// ---------------------------------------------------------------------------
// EnableProjectRunner
// ---------------------------------------------------------------------------.

// EnableProjectInput defines parameters for assigning a runner to a project.
type EnableProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	RunnerID  int64                `json:"runner_id"  jsonschema:"Runner ID to assign,required"`
}

// EnableProject assigns a runner to a project.
func EnableProject(ctx context.Context, client *gitlabclient.Client, input EnableProjectInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.RunnerID == 0 {
		return Output{}, errors.New(errRunnerIDRequired)
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gl.EnableProjectRunnerOptions{
		RunnerID: input.RunnerID,
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	r, _, err := client.GL().Runners.EnableProjectRunner(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint(opEnableProjectRunner, err,
				"runner is locked to another project (set locked=false via runner.update first), is a group/instance runner that cannot be enabled per-project, or you need Maintainer/Owner role")
		}
		return Output{}, toolutil.WrapErrWithStatusHint(opEnableProjectRunner, err, http.StatusNotFound,
			"runner_id or project_id not found. Verify with runner.list and project.get")
	}
	extra, err := toolutil.CapturedRunner(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(opEnableProjectRunner, err)
	}
	return toOutput(r, extra), nil
}

// ---------------------------------------------------------------------------
// DisableProjectRunner
// ---------------------------------------------------------------------------.

// DisableProjectInput defines parameters for removing a runner from a project.
type DisableProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	RunnerID  int64                `json:"runner_id"  jsonschema:"Runner ID to remove from project,required"`
}

// DisableProject removes a runner from a project.
func DisableProject(ctx context.Context, client *gitlabclient.Client, input DisableProjectInput) error {
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if input.RunnerID == 0 {
		return errors.New(errRunnerIDRequired)
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	_, err := client.GL().Runners.DisableProjectRunner(string(input.ProjectID), input.RunnerID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("disable project runner", err, http.StatusNotFound,
			"runner is not currently assigned to this project. Use runner.list_project to see assigned runners")
	}
	return nil
}

// ---------------------------------------------------------------------------
// ListGroupsRunners
// ---------------------------------------------------------------------------.

// ListGroupInput defines parameters for listing group runners. The group
// runners endpoint takes no scope, so none is offered here.
type ListGroupInput struct {
	GroupID toolutil.StringOrInt `json:"group_id"           jsonschema:"Group ID or URL-encoded path,required"`
	Type    string               `json:"type,omitempty"     jsonschema:"Runner type filter: instance_type, group_type, project_type"`
	Status  string               `json:"status,omitempty"   jsonschema:"Runner status filter: online, offline, stale, never_contacted"`
	Paused  *bool                `json:"paused,omitempty"   jsonschema:"true for the runners that take no new jobs, false for the ones that do. Left out, both are listed"`
	TagList []string             `json:"tag_list,omitempty" jsonschema:"List of tags to filter by"`

	VersionPrefix string `json:"version_prefix,omitempty" jsonschema:"Only the runners with a manager whose GitLab Runner version starts with this, digits and dots alone (e.g. 18. or 18.7.). GitLab reads it from 16.6, and an older instance ignores it and lists every runner"`
	toolutil.PaginationInput
}

// ListGroup returns runners available in a specific group.
func ListGroup(ctx context.Context, client *gitlabclient.Client, input ListGroupInput) (ListOutput, error) {
	return listScopedRunners(ctx, input.GroupID, "group_id", "list group runners",
		"verify the group exists with group.get - use group full_path or numeric ID",
		runnerListRequest{
			Type: input.Type, Status: input.Status, TagList: input.TagList,
			PaginationInput: input.PaginationInput,
		},
		func(ctx context.Context, scopeID string, req runnerListRequest) ([]*gl.Runner, *gl.Response, error) {
			return client.GL().Runners.ListGroupsRunners(scopeID, buildGroupRunnersOptions(req), gl.WithContext(ctx),
				toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"paused": input.Paused, "version_prefix": input.VersionPrefix}))
		})
}

// ---------------------------------------------------------------------------
// RegisterNewRunner
// ---------------------------------------------------------------------------.

// RegisterInfoInput mirrors gl.RegisterNewRunnerInfoOptions: the optional
// "info" hashmap describing the runner manager registering.
type RegisterInfoInput struct {
	Name         string `json:"name,omitempty"         jsonschema:"Runner manager name"`
	Version      string `json:"version,omitempty"      jsonschema:"Runner version"`
	Revision     string `json:"revision,omitempty"     jsonschema:"Runner revision"`
	Platform     string `json:"platform,omitempty"     jsonschema:"Runner platform (e.g. linux)"`
	Architecture string `json:"architecture,omitempty" jsonschema:"Runner architecture (e.g. amd64)"`
}

// RegisterInput defines parameters for registering a new runner.
type RegisterInput struct {
	Token           string             `json:"token"                      jsonschema:"Registration token,required" secret:"true"`
	Description     string             `json:"description,omitempty"      jsonschema:"Runner description"`
	Info            *RegisterInfoInput `json:"info,omitempty"             jsonschema:"Runner manager info hashmap (name, version, revision, platform, architecture)"`
	Paused          *bool              `json:"paused,omitempty"           jsonschema:"Register in paused state"`
	Locked          *bool              `json:"locked,omitempty"           jsonschema:"Lock runner to current project"`
	RunUntagged     *bool              `json:"run_untagged,omitempty"     jsonschema:"Whether to run untagged jobs"`
	TagList         []string           `json:"tag_list,omitempty"         jsonschema:"List of runner tags"`
	AccessLevel     string             `json:"access_level,omitempty"     jsonschema:"Which jobs the runner takes: not_protected those of every ref, ref_protected those of protected refs alone"`
	MaximumTimeout  *int64             `json:"maximum_timeout,omitempty"  jsonschema:"Maximum job timeout in seconds"`
	MaintenanceNote string             `json:"maintenance_note,omitempty" jsonschema:"Maintenance note"`
	Active          *bool              `json:"active,omitempty"           jsonschema:"Deprecated: registration active state. Prefer paused instead"`
}

// buildRegisterInfo maps the optional info hashmap input onto the client-go
// gl.RegisterNewRunnerInfoOptions, returning nil when no field is set.
func buildRegisterInfo(in *RegisterInfoInput) *gl.RegisterNewRunnerInfoOptions {
	if in == nil {
		return nil
	}
	info := &gl.RegisterNewRunnerInfoOptions{}
	set := false
	if in.Name != "" {
		info.Name = new(in.Name)
		set = true
	}
	if in.Version != "" {
		info.Version = new(in.Version)
		set = true
	}
	if in.Revision != "" {
		info.Revision = new(in.Revision)
		set = true
	}
	if in.Platform != "" {
		info.Platform = new(in.Platform)
		set = true
	}
	if in.Architecture != "" {
		info.Architecture = new(in.Architecture)
		set = true
	}
	if !set {
		return nil
	}
	return info
}

// Register creates a new runner with the given registration token.
func Register(ctx context.Context, client *gitlabclient.Client, input RegisterInput) (Output, error) {
	if input.Token == "" {
		return Output{}, toolutil.ErrFieldRequired("token")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gl.RegisterNewRunnerOptions{
		Token: new(input.Token),
	}
	if input.Description != "" {
		opts.Description = new(input.Description)
	}
	if info := buildRegisterInfo(input.Info); info != nil {
		opts.Info = info
	}
	if input.Paused != nil {
		opts.Paused = input.Paused
	}
	if input.Locked != nil {
		opts.Locked = input.Locked
	}
	if input.RunUntagged != nil {
		opts.RunUntagged = input.RunUntagged
	}
	if len(input.TagList) > 0 {
		opts.TagList = &input.TagList
	}
	if input.AccessLevel != "" {
		opts.AccessLevel = new(input.AccessLevel)
	}
	if input.MaximumTimeout != nil {
		opts.MaximumTimeout = input.MaximumTimeout
	}
	if input.MaintenanceNote != "" {
		opts.MaintenanceNote = new(input.MaintenanceNote)
	}
	if input.Active != nil {
		opts.Active = input.Active //nolint:staticcheck // Active is deprecated in client-go but mirrored 1:1.
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	r, _, err := client.GL().Runners.RegisterNewRunner(opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint(opRegisterRunner, err,
				"registration token is invalid, expired, or has been revoked. Obtain a fresh token via runner.reset_instance_reg_token (admin), runner.reset_group_reg_token, or runner.reset_project_reg_token")
		}
		return Output{}, toolutil.WrapErrWithStatusHint(opRegisterRunner, err, http.StatusUnprocessableEntity,
			"validation failed. Ensure token is non-empty and any tag_list entries are valid")
	}
	extra, err := toolutil.CapturedRunner(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(opRegisterRunner, err)
	}
	return toOutput(r, extra), nil
}

// ---------------------------------------------------------------------------
// DeleteRegisteredRunnerByID
// ---------------------------------------------------------------------------.

// DeleteByIDInput defines parameters for deleting a registered runner by ID.
type DeleteByIDInput struct {
	RunnerID int64 `json:"runner_id" jsonschema:"Runner ID to delete,required"`
}

// DeleteByID deletes a registered runner by its ID.
func DeleteByID(ctx context.Context, client *gitlabclient.Client, input DeleteByIDInput) error {
	if input.RunnerID == 0 {
		return errors.New(errRunnerIDRequired)
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	_, err := client.GL().Runners.DeleteRegisteredRunnerByID(input.RunnerID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("delete registered runner", err, http.StatusNotFound,
			"runner already deleted or never existed. Nothing to remove")
	}
	return nil
}

// ---------------------------------------------------------------------------
// VerifyRegisteredRunner
// ---------------------------------------------------------------------------.

// VerifyInput defines parameters for verifying a runner token.
type VerifyInput struct {
	Token    string `json:"token" jsonschema:"Runner authentication token to verify,required" secret:"true"`
	SystemID string `json:"system_id,omitempty" jsonschema:"The system ID of the machine the runner runs on, the content of its .runner_system_id file (e.g. s_89e5e9956577). GitLab asks for it with a token that starts with glrt-, records the contact under that manager, and registers the manager when the runner has none with that ID"`
}

// Verify checks whether a runner authentication token is valid.
func Verify(ctx context.Context, client *gitlabclient.Client, input VerifyInput) error {
	if input.Token == "" {
		return toolutil.ErrFieldRequired("token")
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gl.VerifyRegisteredRunnerOptions{
		Token: new(input.Token),
	}
	_, err := client.GL().Runners.VerifyRegisteredRunner(opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"system_id": input.SystemID}))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("verify runner", err, http.StatusForbidden,
			"runner authentication token is invalid, expired, or has been reset. Obtain a fresh token via runner.reset_token or re-register the runner")
	}
	return nil
}

// ---------------------------------------------------------------------------
// ResetRunnerAuthenticationToken
// ---------------------------------------------------------------------------.

// ResetAuthTokenInput defines parameters for resetting a runner's auth token.
type ResetAuthTokenInput struct {
	RunnerID int64 `json:"runner_id" jsonschema:"Runner ID,required"`
}

// ResetAuthToken resets the authentication token for a runner.
func ResetAuthToken(ctx context.Context, client *gitlabclient.Client, input ResetAuthTokenInput) (AuthTokenOutput, error) {
	if input.RunnerID == 0 {
		return AuthTokenOutput{}, errors.New(errRunnerIDRequired)
	}
	if err := ctx.Err(); err != nil {
		return AuthTokenOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	t, _, err := client.GL().Runners.ResetRunnerAuthenticationToken(input.RunnerID, gl.WithContext(ctx))
	if err != nil {
		return AuthTokenOutput{}, toolutil.WrapErrWithStatusHint("reset runner auth token", err, http.StatusNotFound,
			hintRunnerNotFound)
	}

	return toAuthTokenOutput(t), nil
}

// toAuthTokenOutput converts the token a reset answers with, by ID or by the
// current token alike (Entities::Ci::ResetTokenResult, whose expiry GitLab
// sends only for a token that expires).
func toAuthTokenOutput(t *gl.RunnerAuthenticationToken) AuthTokenOutput {
	out := AuthTokenOutput{}
	if t.Token != nil {
		out.Token = *t.Token
	}
	if t.TokenExpiresAt != nil {
		out.ExpiresAt = t.TokenExpiresAt.Format(time.RFC3339)
	}
	return out
}

// ---------------------------------------------------------------------------
// ResetRunnerAuthenticationTokenByToken
// ---------------------------------------------------------------------------.

// ResetAuthTokenByTokenInput defines parameters for resetting a runner's
// authentication token with the token itself.
type ResetAuthTokenByTokenInput struct {
	Token string `json:"token" jsonschema:"Current runner authentication token, which the reset invalidates,required" secret:"true"`
}

// ResetAuthTokenByToken resets a runner's authentication token with the
// current one (POST /runners/reset_authentication_token). GitLab finds the
// runner by the token the caller passes rather than by the user, which is
// what lets a runner rotate its own token, and answers with the new token.
func ResetAuthTokenByToken(ctx context.Context, client *gitlabclient.Client, input ResetAuthTokenByTokenInput) (AuthTokenOutput, error) {
	if input.Token == "" {
		return AuthTokenOutput{}, toolutil.ErrFieldRequired("token")
	}

	opts := &gl.ResetRunnerAuthenticationTokenByTokenOptions{Token: new(input.Token)}
	t, _, err := client.GL().Runners.ResetRunnerAuthenticationTokenByToken(opts, gl.WithContext(ctx))
	if err != nil {
		return AuthTokenOutput{}, toolutil.WrapErrWithStatusHint("reset runner auth token by token", err, http.StatusForbidden,
			"the runner authentication token is invalid, expired or already reset, or the runner's token rotation deadline has passed (Premium and Ultimate). Reset it by its ID with runner.reset_token instead")
	}
	return toAuthTokenOutput(t), nil
}

// ---------------------------------------------------------------------------
// GetRunnerRouterDiscovery
// ---------------------------------------------------------------------------.

// RouterDiscoveryInput defines parameters for discovering the Job Router a
// runner connects to.
type RouterDiscoveryInput struct {
	Token string `json:"token" jsonschema:"Runner authentication token, sent as the Runner-Token header GitLab authenticates the runner by,required" secret:"true"`
}

// RouterDiscoveryOutput is the Job Router discovery information
// (Entities::Ci::JobRouter::DiscoveryInformation), whose one key client-go
// models.
type RouterDiscoveryOutput struct {
	toolutil.HintableOutput
	ServerURL string `json:"server_url"`
}

// RouterDiscovery reads the Job Router URL for the runner whose token is
// passed (GET /runners/router/discovery), a route GitLab added in 18.7 behind
// the job_router and job_router_instance_runners feature flags.
func RouterDiscovery(ctx context.Context, client *gitlabclient.Client, input RouterDiscoveryInput) (RouterDiscoveryOutput, error) {
	if input.Token == "" {
		return RouterDiscoveryOutput{}, toolutil.ErrFieldRequired("token")
	}

	d, _, err := client.GL().Runners.GetRunnerRouterDiscovery(input.Token, gl.WithContext(ctx))
	if err != nil {
		return RouterDiscoveryOutput{}, routerDiscoveryError(err)
	}
	return RouterDiscoveryOutput{ServerURL: d.ServerURL}, nil
}

// routerDiscoveryError says what GitLab meant by each refusal of the Job
// Router discovery (lib/api/ci/runner.rb): 501 while the GitLab agent server
// or the Job Router's feature flags are off, 403 for a token it does not know,
// and 404 from an instance that has no such route.
func routerDiscoveryError(err error) error {
	const op = "runner router discovery"
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotImplemented):
		return toolutil.WrapErrWithHint(op, err,
			"the Job Router is not available on this instance. GitLab serves it only with the GitLab agent server (KAS) enabled and the feature flags job_router and job_router_instance_runners on, which are disabled by default")
	case toolutil.IsHTTPStatus(err, http.StatusForbidden):
		return toolutil.WrapErrWithHint(op, err,
			"the runner authentication token is invalid or expired. Check it with runner.verify")
	}
	return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
		"GitLab added this route in 18.7, and an older instance answers 404")
}

// ---------------------------------------------------------------------------
// ListAllRunners — admin list of all runners (instance-level)
// ---------------------------------------------------------------------------.

// ListAllInput defines parameters for listing all runners (admin).
type ListAllInput struct {
	Type    string   `json:"type,omitempty"     jsonschema:"Runner type filter: instance_type, group_type, project_type"`
	Status  string   `json:"status,omitempty"   jsonschema:"Runner status filter: online, offline, stale, never_contacted"`
	Paused  *bool    `json:"paused,omitempty"   jsonschema:"Filter by paused state"`
	TagList []string `json:"tag_list,omitempty" jsonschema:"List of tags to filter by"`
	Scope   string   `json:"scope,omitempty"    jsonschema:"Deprecated runner scope filter: a runner type (instance_type, group_type, project_type, or their legacy spellings shared and specific) or a status (active, paused, online, offline, stale, never_contacted). Prefer type and status instead"`

	VersionPrefix string `json:"version_prefix,omitempty" jsonschema:"Only the runners with a manager whose GitLab Runner version starts with this, digits and dots alone (e.g. 18. or 18.7.). GitLab reads it from 16.6, and an older instance ignores it and lists every runner"`
	toolutil.PaginationInput
}

// ListAll returns all runners across the GitLab instance (admin endpoint).
func ListAll(ctx context.Context, client *gitlabclient.Client, input ListAllInput) (ListOutput, error) {
	return listRunners(ctx, runnerListRequest(input), "list all runners", "listing all instance runners requires an admin token - use runner.list (scoped to your accessible runners) instead",
		func(ctx context.Context, opts *gl.ListRunnersOptions) ([]*gl.Runner, *gl.Response, error) {
			return client.GL().Runners.ListAllRunners(opts, gl.WithContext(ctx),
				toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"version_prefix": input.VersionPrefix}))
		})
}

// ---------------------------------------------------------------------------
// DeleteRegisteredRunner — delete runner by authentication token
// ---------------------------------------------------------------------------.

// DeleteByTokenInput defines parameters for deleting a runner by its token.
type DeleteByTokenInput struct {
	Token string `json:"token" jsonschema:"Runner authentication token,required" secret:"true"`
}

// DeleteByToken deletes a registered runner using its authentication token.
func DeleteByToken(ctx context.Context, client *gitlabclient.Client, input DeleteByTokenInput) error {
	if input.Token == "" {
		return toolutil.ErrFieldRequired("token")
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gl.DeleteRegisteredRunnerOptions{
		Token: new(input.Token),
	}
	_, err := client.GL().Runners.DeleteRegisteredRunner(opts, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("delete registered runner by token", err, http.StatusForbidden,
			"authentication token is invalid or already revoked. If you have the runner_id, use runner.delete_registered instead")
	}
	return nil
}

// ---------------------------------------------------------------------------
// ResetInstanceRunnerRegistrationToken
// ---------------------------------------------------------------------------.

// ResetInstanceRegTokenInput is an empty struct for the instance reg token reset (no parameters needed).
type ResetInstanceRegTokenInput struct{}

// ResetInstanceRegToken resets the instance-level runner registration token.
//
// Deprecated: Scheduled for removal in GitLab 20.0.
func ResetInstanceRegToken(ctx context.Context, client *gitlabclient.Client, _ ResetInstanceRegTokenInput) (RegTokenOutput, error) {
	if err := ctx.Err(); err != nil {
		return RegTokenOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	t, _, err := client.GL().Runners.ResetInstanceRunnerRegistrationToken(gl.WithContext(ctx))
	if err != nil {
		return RegTokenOutput{}, toolutil.WrapErrWithStatusHint("reset instance runner registration token", err, http.StatusForbidden,
			"resetting the instance-level registration token requires an admin token. For group/project scopes use runner.reset_group_reg_token / runner.reset_project_reg_token")
	}
	return toRegTokenOutput(t), nil
}

// ---------------------------------------------------------------------------
// ResetGroupRunnerRegistrationToken
// ---------------------------------------------------------------------------.

// ResetGroupRegTokenInput defines parameters for resetting group runner reg token.
type ResetGroupRegTokenInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
}

// ResetGroupRegToken resets a group's runner registration token.
//
// Deprecated: Scheduled for removal in GitLab 20.0.
func ResetGroupRegToken(ctx context.Context, client *gitlabclient.Client, input ResetGroupRegTokenInput) (RegTokenOutput, error) {
	if input.GroupID == "" {
		return RegTokenOutput{}, toolutil.ErrFieldRequired("group_id")
	}
	if err := ctx.Err(); err != nil {
		return RegTokenOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	t, _, err := client.GL().Runners.ResetGroupRunnerRegistrationToken(string(input.GroupID), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return RegTokenOutput{}, toolutil.WrapErrWithHint("reset group runner registration token", err,
				"resetting a group runner registration token requires Owner role on the group")
		}
		return RegTokenOutput{}, toolutil.WrapErrWithStatusHint("reset group runner registration token", err, http.StatusNotFound,
			"verify the group exists with group.get")
	}
	return toRegTokenOutput(t), nil
}

// ---------------------------------------------------------------------------
// ResetProjectRunnerRegistrationToken
// ---------------------------------------------------------------------------.

// ResetProjectRegTokenInput defines parameters for resetting project runner reg token.
type ResetProjectRegTokenInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// ResetProjectRegToken resets a project's runner registration token.
//
// Deprecated: Scheduled for removal in GitLab 20.0.
func ResetProjectRegToken(ctx context.Context, client *gitlabclient.Client, input ResetProjectRegTokenInput) (RegTokenOutput, error) {
	if input.ProjectID == "" {
		return RegTokenOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if err := ctx.Err(); err != nil {
		return RegTokenOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	t, _, err := client.GL().Runners.ResetProjectRunnerRegistrationToken(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return RegTokenOutput{}, toolutil.WrapErrWithHint("reset project runner registration token", err,
				"resetting a project runner registration token requires Maintainer or Owner role on the project")
		}
		return RegTokenOutput{}, toolutil.WrapErrWithStatusHint("reset project runner registration token", err, http.StatusNotFound,
			"verify the project exists with project.get")
	}
	return toRegTokenOutput(t), nil
}

// toRegTokenOutput converts a RunnerRegistrationToken to RegTokenOutput.
func toRegTokenOutput(t *gl.RunnerRegistrationToken) RegTokenOutput {
	out := RegTokenOutput{}
	if t.Token != nil {
		out.Token = *t.Token
	}
	if t.TokenExpiresAt != nil {
		out.ExpiresAt = t.TokenExpiresAt.Format(time.RFC3339)
	}
	return out
}

// ---------------------------------------------------------------------------
// ListRunnerManagers — list managers for a specific runner
// ---------------------------------------------------------------------------.

// ManagerOutput represents a runner manager in responses.
type ManagerOutput struct {
	ID           int64  `json:"id"`
	SystemID     string `json:"system_id"`
	Version      string `json:"version"`
	Revision     string `json:"revision"`
	Platform     string `json:"platform"`
	Architecture string `json:"architecture"`
	CreatedAt    string `json:"created_at,omitempty"`
	ContactedAt  string `json:"contacted_at,omitempty"`
	IPAddress    string `json:"ip_address"`
	Status       string `json:"status"`
	// JobExecutionStatus is what the manager is doing now. A runner's own
	// status is the aggregate of its managers'.
	JobExecutionStatus string `json:"job_execution_status,omitempty"`
}

// ManagerListOutput holds a list of runner managers.
type ManagerListOutput struct {
	toolutil.HintableOutput
	Managers []ManagerOutput `json:"managers"`
}

// ListManagersInput defines parameters for listing runner managers.
type ListManagersInput struct {
	RunnerID int64 `json:"runner_id" jsonschema:"Runner ID,required"`
}

// ListManagers retrieves all managers for a specific runner.
func ListManagers(ctx context.Context, client *gitlabclient.Client, input ListManagersInput) (ManagerListOutput, error) {
	if input.RunnerID == 0 {
		return ManagerListOutput{}, errors.New(errRunnerIDRequired)
	}
	if err := ctx.Err(); err != nil {
		return ManagerListOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	managers, _, err := client.GL().Runners.ListRunnerManagers(int(input.RunnerID), gl.WithContext(ctx))
	if err != nil {
		return ManagerListOutput{}, toolutil.WrapErrWithStatusHint("list runner managers", err, http.StatusNotFound,
			hintRunnerNotFound)
	}
	extras, err := toolutil.CapturedRunnerManagers(captured, len(managers))
	if err != nil {
		return ManagerListOutput{}, toolutil.WrapErr("list runner managers", err)
	}

	items := make([]ManagerOutput, len(managers))
	for i, m := range managers {
		items[i] = toManagerOutput(m, extras[i])
	}
	return ManagerListOutput{Managers: items}, nil
}

// toManagerOutput converts the GitLab API response to the tool output format,
// filling from the decoded manager and from what the capture read beside it.
func toManagerOutput(m *gl.RunnerManager, extra toolutil.RunnerManagerExtra) ManagerOutput {
	out := ManagerOutput{
		ID:                 m.ID,
		SystemID:           m.SystemID,
		Version:            m.Version,
		Revision:           m.Revision,
		Platform:           m.Platform,
		Architecture:       m.Architecture,
		IPAddress:          m.IPAddress,
		Status:             m.Status,
		JobExecutionStatus: extra.JobExecutionStatus,
	}
	if m.CreatedAt != nil {
		out.CreatedAt = m.CreatedAt.Format(time.RFC3339)
	}
	if m.ContactedAt != nil {
		out.ContactedAt = m.ContactedAt.Format(time.RFC3339)
	}
	return out
}

// ---------------------------------------------------------------------------
// Markdown formatters
// ---------------------------------------------------------------------------.
