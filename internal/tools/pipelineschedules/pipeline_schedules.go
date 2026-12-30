// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package pipelineschedules

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Operation names and shared hints used by error wrappers (kept as constants to satisfy S1192).
const (
	opCreatePipelineSchedule = "create pipeline schedule"
	opRunPipelineSchedule    = "run pipeline schedule"
	opUpdatePipelineSchedule = "update pipeline schedule"
	hintVerifyScheduleID     = "verify schedule_id with pipeline.schedule_list"
)

// ---------------------------------------------------------------------------
// Input types
// ---------------------------------------------------------------------------.

// ListInput contains parameters for listing pipeline schedules.
type ListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	Scope     string               `json:"scope,omitempty"   jsonschema:"Filter by scope: active or inactive"`
	toolutil.PaginationInput
}

// GetInput contains parameters for retrieving a single pipeline schedule.
type GetInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"   jsonschema:"Project ID or URL-encoded path,required"`
	ScheduleID int                  `json:"schedule_id"  jsonschema:"Pipeline schedule ID,required"`
}

// CreateInput contains parameters for creating a pipeline schedule.
type CreateInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	Description  string               `json:"description"             jsonschema:"Schedule description,required"`
	Ref          string               `json:"ref"                     jsonschema:"Branch or tag to run the pipeline on,required"`
	Cron         string               `json:"cron"                    jsonschema:"Cron expression (e.g. 0 1 * * *),required"`
	CronTimezone string               `json:"cron_timezone,omitempty" jsonschema:"Cron timezone (e.g. UTC or America/New_York)"`
	Active       *bool                `json:"active,omitempty"        jsonschema:"Whether the schedule is active (default: true)"`
	Inputs       []InputObject        `json:"inputs,omitempty"        jsonschema:"Pipeline inputs to seed on the schedule. Each entry has name and value"`
}

// UpdateInput contains parameters for editing a pipeline schedule.
type UpdateInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	ScheduleID   int                  `json:"schedule_id"             jsonschema:"Pipeline schedule ID,required"`
	Description  string               `json:"description,omitempty"   jsonschema:"Updated description"`
	Ref          string               `json:"ref,omitempty"           jsonschema:"Updated branch or tag"`
	Cron         string               `json:"cron,omitempty"          jsonschema:"Updated cron expression"`
	CronTimezone string               `json:"cron_timezone,omitempty" jsonschema:"Updated cron timezone"`
	Active       *bool                `json:"active,omitempty"        jsonschema:"Enable or disable the schedule"`
	Inputs       []InputObject        `json:"inputs,omitempty"        jsonschema:"Pipeline inputs to set on the schedule. Each entry has name, value, and optional destroy"`
}

// DeleteInput contains parameters for deleting a pipeline schedule.
type DeleteInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"   jsonschema:"Project ID or URL-encoded path,required"`
	ScheduleID int                  `json:"schedule_id"  jsonschema:"Pipeline schedule ID,required"`
}

// RunInput contains parameters for triggering a pipeline schedule.
type RunInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"   jsonschema:"Project ID or URL-encoded path,required"`
	ScheduleID int                  `json:"schedule_id"  jsonschema:"Pipeline schedule ID,required"`
}

// ---------------------------------------------------------------------------
// Output types
// ---------------------------------------------------------------------------.

// Output represents a single pipeline schedule in MCP responses.
type Output struct {
	toolutil.HintableOutput
	ID           int                   `json:"id"`
	Description  string                `json:"description"`
	Ref          string                `json:"ref"`
	Cron         string                `json:"cron"`
	CronTimezone string                `json:"cron_timezone"`
	NextRunAt    string                `json:"next_run_at,omitempty"`
	Active       bool                  `json:"active"`
	Owner        *OwnerOutput          `json:"owner,omitempty"`
	LastPipeline *LastPipelineOutput   `json:"last_pipeline,omitempty"`
	Variables    []VariableObject      `json:"variables,omitempty"`
	Inputs       []ScheduleInputOutput `json:"inputs,omitempty"`
	CreatedAt    string                `json:"created_at,omitempty"`
	UpdatedAt    string                `json:"updated_at,omitempty"`
}

// ListOutput represents a paginated list of pipeline schedules.
type ListOutput struct {
	toolutil.HintableOutput
	Schedules  []Output                  `json:"schedules"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ---------------------------------------------------------------------------
// Converter
// ---------------------------------------------------------------------------.

// toOutput converts the GitLab API response to the tool output format.
func toOutput(s *gitlab.PipelineSchedule) Output {
	out := Output{
		ID:           int(s.ID),
		Description:  s.Description,
		Ref:          s.Ref,
		Cron:         s.Cron,
		CronTimezone: s.CronTimezone,
		Active:       s.Active,
		Owner:        ownerOutput(s.Owner),
		LastPipeline: lastPipelineOutput(s.LastPipeline),
		Variables:    variableObjects(s.Variables),
		Inputs:       inputObjects(s.Inputs),
	}
	if s.NextRunAt != nil {
		out.NextRunAt = s.NextRunAt.Format(time.RFC3339)
	}
	if s.CreatedAt != nil {
		out.CreatedAt = s.CreatedAt.Format(time.RFC3339)
	}
	if s.UpdatedAt != nil {
		out.UpdatedAt = s.UpdatedAt.Format(time.RFC3339)
	}
	return out
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------.

// List lists resources for the pipelineschedules package.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if input.ProjectID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if err := ctx.Err(); err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gitlab.ListPipelineSchedulesOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Scope != "" {
		scope := gitlab.PipelineScheduleScopeValue(input.Scope)
		opts.Scope = &scope
	}

	schedules, resp, err := client.GL().PipelineSchedules.ListPipelineSchedules(string(input.ProjectID), opts, gitlab.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return ListOutput{}, toolutil.WrapErrWithHint("list pipeline schedules", err,
				"listing pipeline schedules requires the Reporter role or higher, unless the project's pipelines are public")
		}
		return ListOutput{}, toolutil.WrapErrWithStatusHint("list pipeline schedules", err, http.StatusNotFound,
			"verify the project exists with project.get; its schedules need the Reporter role or higher unless its pipelines are public")
	}

	items := make([]Output, 0, len(schedules))
	for _, s := range schedules {
		items = append(items, toOutput(s))
	}

	return ListOutput{
		Schedules:  items,
		Pagination: toolutil.PaginationFromResponse(resp),
	}, nil
}

// Get retrieves resources for the pipelineschedules package.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.ScheduleID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("getPipelineSchedule", "schedule_id")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	s, _, err := client.GL().PipelineSchedules.GetPipelineSchedule(string(input.ProjectID), int64(input.ScheduleID), gitlab.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("get pipeline schedule", err, http.StatusNotFound,
			"verify schedule_id with pipeline.schedule_list. schedule_id is the database ID, not a name")
	}

	return capturedScheduleOutput("get pipeline schedule", s, captured)
}

// Create creates resources for the pipelineschedules package.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.Description == "" {
		return Output{}, toolutil.ErrFieldRequired("description")
	}
	if input.Ref == "" {
		return Output{}, toolutil.ErrFieldRequired("ref")
	}
	if input.Cron == "" {
		return Output{}, toolutil.ErrFieldRequired("cron")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gitlab.CreatePipelineScheduleOptions{
		Description: &input.Description,
		Ref:         &input.Ref,
		Cron:        &input.Cron,
	}
	if input.CronTimezone != "" {
		opts.CronTimezone = &input.CronTimezone
	}
	if input.Active != nil {
		opts.Active = input.Active
	}
	// toPipelineInputs answers an empty list with nil, which omitempty drops.
	opts.Inputs = toPipelineInputs(input.Inputs)

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	s, _, err := client.GL().PipelineSchedules.CreatePipelineSchedule(string(input.ProjectID), opts, gitlab.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint(opCreatePipelineSchedule, err,
				"check cron expression format (5-field standard cron, e.g. '0 4 * * *') and that ref refers to an existing branch or tag")
		}
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint(opCreatePipelineSchedule, err,
				"creating pipeline schedules requires Developer+ role on the project")
		}
		return Output{}, toolutil.WrapErrWithStatusHint(opCreatePipelineSchedule, err, http.StatusNotFound,
			"verify the project exists with project.get")
	}

	return capturedScheduleOutput(opCreatePipelineSchedule, s, captured)
}

// Update updates resources for the pipelineschedules package.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.ScheduleID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("updatePipelineSchedule", "schedule_id")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gitlab.EditPipelineScheduleOptions{}
	if input.Description != "" {
		opts.Description = &input.Description
	}
	if input.Ref != "" {
		opts.Ref = &input.Ref
	}
	if input.Cron != "" {
		opts.Cron = &input.Cron
	}
	if input.CronTimezone != "" {
		opts.CronTimezone = &input.CronTimezone
	}
	if input.Active != nil {
		opts.Active = input.Active
	}
	// toPipelineInputs answers an empty list with nil, which omitempty drops.
	opts.Inputs = toPipelineInputs(input.Inputs)

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	s, _, err := client.GL().PipelineSchedules.EditPipelineSchedule(string(input.ProjectID), int64(input.ScheduleID), opts, gitlab.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint(opUpdatePipelineSchedule, err,
				"only the schedule owner can edit. Use pipeline.schedule_take_ownership first (requires Maintainer+) to become the owner")
		}
		return Output{}, toolutil.WrapErrWithStatusHint(opUpdatePipelineSchedule, err, http.StatusNotFound,
			hintVerifyScheduleID)
	}

	return capturedScheduleOutput(opUpdatePipelineSchedule, s, captured)
}

// Delete deletes resources for the pipelineschedules package.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if input.ScheduleID <= 0 {
		return toolutil.ErrRequiredInt64("deletePipelineSchedule", "schedule_id")
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	_, err := client.GL().PipelineSchedules.DeletePipelineSchedule(string(input.ProjectID), int64(input.ScheduleID), gitlab.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return toolutil.WrapErrWithHint("delete pipeline schedule", err,
				"only the schedule owner or a Maintainer+ can delete a pipeline schedule")
		}
		return toolutil.WrapErrWithStatusHint("delete pipeline schedule", err, http.StatusNotFound,
			hintVerifyScheduleID)
	}
	return nil
}

// Run runs resources for the pipelineschedules package.
func Run(ctx context.Context, client *gitlabclient.Client, input RunInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.ScheduleID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("runPipelineSchedule", "schedule_id")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	_, err := client.GL().PipelineSchedules.RunPipelineSchedule(string(input.ProjectID), int64(input.ScheduleID), gitlab.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint(opRunPipelineSchedule, err,
				"running a schedule requires the Developer role or higher and, when its ref is protected, the right to run pipelines on that ref; it does not take the schedule's ownership")
		}
		if toolutil.IsHTTPStatus(err, http.StatusTooManyRequests) {
			return Output{}, toolutil.WrapErrWithHint(opRunPipelineSchedule, err,
				"manual schedule runs are rate-limited (1 per minute by default). Wait and retry")
		}
		return Output{}, toolutil.WrapErrWithStatusHint(opRunPipelineSchedule, err, http.StatusNotFound,
			hintVerifyScheduleID)
	}

	// Fetch the schedule after triggering to return current state.
	readCtx, captured := gitlabclient.WithResponseCapture(ctx)
	//gitlab:request mandatory: the action answers with the schedule as it stands after the run, and a failed read fails the call
	s, _, err := client.GL().PipelineSchedules.GetPipelineSchedule(string(input.ProjectID), int64(input.ScheduleID), gitlab.WithContext(readCtx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithMessage("get pipeline schedule after run", err)
	}

	return capturedScheduleOutput("get pipeline schedule after run", s, captured)
}

// Take Ownership.

// TakeOwnershipInput defines parameters for taking ownership of a pipeline schedule.
type TakeOwnershipInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ScheduleID int                  `json:"schedule_id" jsonschema:"Pipeline schedule ID,required"`
}

// TakeOwnership takes ownership of a pipeline schedule, making the current user the owner.
func TakeOwnership(ctx context.Context, client *gitlabclient.Client, input TakeOwnershipInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, errors.New("take_ownership_pipeline_schedule: project_id is required")
	}
	if input.ScheduleID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("takeOwnershipPipelineSchedule", "schedule_id")
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	s, _, err := client.GL().PipelineSchedules.TakeOwnershipOfPipelineSchedule(
		string(input.ProjectID), int64(input.ScheduleID), gitlab.WithContext(ctx),
	)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint("take_ownership_pipeline_schedule", err,
				"taking ownership of a pipeline schedule requires Maintainer+ role on the project")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("take_ownership_pipeline_schedule", err, http.StatusNotFound,
			hintVerifyScheduleID)
	}
	return capturedScheduleOutput("take_ownership_pipeline_schedule", s, captured)
}

// Schedule Variables.

// VariableOutput represents a pipeline schedule variable: every key
// lib/api/entities/ci/variable.rb sends for a Ci::PipelineScheduleVariable.
// Raw says whether GitLab leaves variable references in the value unexpanded;
// the entity sends it because the model has a raw column, which is never null.
// The entity's hidden, protected, masked, environment_scope and description
// wait on the presented object responding to them, which a schedule variable
// does not, so GitLab never sends them here.
type VariableOutput struct {
	toolutil.HintableOutput
	Key          string `json:"key"`
	Value        string `json:"value"`
	VariableType string `json:"variable_type"`
	Raw          bool   `json:"raw"`
}

// variableOutput converts the variable a create or an edit answered with.
func variableOutput(v *gitlab.PipelineVariable) VariableOutput {
	return VariableOutput{Key: v.Key, Value: v.Value, VariableType: string(v.VariableType), Raw: v.Raw}
}

// CreateVariableInput defines parameters for creating a pipeline schedule variable.
type CreateVariableInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ScheduleID   int                  `json:"schedule_id" jsonschema:"Pipeline schedule ID,required"`
	Key          string               `json:"key" jsonschema:"Variable key,required"`
	Value        string               `json:"value" jsonschema:"Variable value. Required when creating a schedule variable,required" secret:"true"`
	VariableType string               `json:"variable_type,omitempty" jsonschema:"Variable type: env_var (default) or file"`
}

// CreateVariable creates a new variable for a pipeline schedule.
func CreateVariable(ctx context.Context, client *gitlabclient.Client, input CreateVariableInput) (VariableOutput, error) {
	if input.ProjectID == "" {
		return VariableOutput{}, errors.New("create_pipeline_schedule_variable: project_id is required")
	}
	if input.ScheduleID <= 0 {
		return VariableOutput{}, toolutil.ErrRequiredInt64("createPipelineScheduleVariable", "schedule_id")
	}
	if input.Key == "" {
		return VariableOutput{}, errors.New("create_pipeline_schedule_variable: key is required")
	}
	if input.Value == "" {
		return VariableOutput{}, errors.New("create_pipeline_schedule_variable: value is required")
	}

	opts := &gitlab.CreatePipelineScheduleVariableOptions{
		Key:   new(input.Key),
		Value: new(input.Value),
	}
	if input.VariableType != "" {
		opts.VariableType = new(gitlab.VariableTypeValue(input.VariableType))
	}

	v, _, err := client.GL().PipelineSchedules.CreatePipelineScheduleVariable(
		string(input.ProjectID), int64(input.ScheduleID), opts, gitlab.WithContext(ctx),
	)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return VariableOutput{}, toolutil.WrapErrWithHint("create_pipeline_schedule_variable", err,
				"variable key must match /^[A-Za-z_][A-Za-z0-9_]*$/ and may already exist on this schedule. Use pipeline.schedule_edit_variable to update existing keys")
		}
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return VariableOutput{}, toolutil.WrapErrWithHint("create_pipeline_schedule_variable", err,
				hintScheduleVariableWriteRefused)
		}
		return VariableOutput{}, toolutil.WrapErrWithStatusHint("create_pipeline_schedule_variable", err, http.StatusNotFound,
			hintVerifyScheduleID)
	}
	return variableOutput(v), nil
}

// EditVariableInput defines parameters for editing a pipeline schedule variable.
type EditVariableInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ScheduleID   int                  `json:"schedule_id" jsonschema:"Pipeline schedule ID,required"`
	Key          string               `json:"key" jsonschema:"Variable key to edit,required"`
	Value        string               `json:"value" jsonschema:"New variable value. Required when editing a schedule variable,required" secret:"true"`
	VariableType string               `json:"variable_type,omitempty" jsonschema:"Variable type: env_var or file"`
}

// EditVariable edits an existing pipeline schedule variable.
func EditVariable(ctx context.Context, client *gitlabclient.Client, input EditVariableInput) (VariableOutput, error) {
	if input.ProjectID == "" {
		return VariableOutput{}, errors.New("edit_pipeline_schedule_variable: project_id is required")
	}
	if input.ScheduleID <= 0 {
		return VariableOutput{}, toolutil.ErrRequiredInt64("editPipelineScheduleVariable", "schedule_id")
	}
	if input.Key == "" {
		return VariableOutput{}, errors.New("edit_pipeline_schedule_variable: key is required")
	}
	if err := toolutil.RejectTraversalArg("edit_pipeline_schedule_variable", "key", input.Key); err != nil {
		return VariableOutput{}, err
	}
	if input.Value == "" {
		return VariableOutput{}, errors.New("edit_pipeline_schedule_variable: value is required")
	}

	opts := &gitlab.EditPipelineScheduleVariableOptions{
		Value: new(input.Value),
	}
	if input.VariableType != "" {
		opts.VariableType = new(gitlab.VariableTypeValue(input.VariableType))
	}

	// client-go places the key into the path as given, so it is escaped here
	// as the one segment the route gives it.
	v, _, err := client.GL().PipelineSchedules.EditPipelineScheduleVariable(
		string(input.ProjectID), int64(input.ScheduleID), toolutil.EscapePathSegment(input.Key), opts, gitlab.WithContext(ctx),
	)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return VariableOutput{}, toolutil.WrapErrWithHint("edit_pipeline_schedule_variable", err,
				hintScheduleVariableWriteRefused)
		}
		return VariableOutput{}, toolutil.WrapErrWithStatusHint("edit_pipeline_schedule_variable", err, http.StatusNotFound,
			hintScheduleVariableNotFound)
	}
	return variableOutput(v), nil
}

// scheduleVariablePathFormat is GET /projects/:id/pipeline_schedules/
// :pipeline_schedule_id/variables/:key (lib/api/ci/pipeline_schedules.rb).
// client-go's PipelineSchedulesService creates, edits and deletes one
// variable but has no method to read it, so GetVariable builds the GET
// through NewRequest with the caller's context.
const scheduleVariablePathFormat = "projects/%s/pipeline_schedules/%d/variables/%s"

// opGetScheduleVariable is the operation GetVariable wraps its errors with.
const opGetScheduleVariable = "get_pipeline_schedule_variable"

// hintScheduleVariableNotFound is what a 404 of a variable read, edit or
// delete tells the caller to check.
const hintScheduleVariableNotFound = "verify the variable key exists on this schedule with pipeline.schedule_get"

// hintScheduleVariableWriteRefused is what a 403 of a variable create or edit
// tells the caller. GitLab checks who may set pipeline variables in the project
// before it checks the schedule's owner, so the owner can be refused as well,
// and taking the ownership, which no call gives back, would not help there.
const hintScheduleVariableWriteRefused = "only the schedule owner can create or edit its variables, and the project may also limit who can set pipeline variables, which taking ownership does not change. If you are a Maintainer and not the owner, use pipeline.schedule_take_ownership first"

// GetVariableInput names one variable of a pipeline schedule by its key.
type GetVariableInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ScheduleID int                  `json:"schedule_id" jsonschema:"Pipeline schedule ID,required"`
	Key        string               `json:"key" jsonschema:"Variable key to read,required"`
}

// GetVariable reads one variable of a pipeline schedule, its value included.
// Only the schedule's owner, or a Maintainer, may read it: GitLab answers
// anyone else with 403.
func GetVariable(ctx context.Context, client *gitlabclient.Client, input GetVariableInput) (VariableOutput, error) {
	if err := ctx.Err(); err != nil {
		return VariableOutput{}, err
	}
	if input.ProjectID == "" {
		return VariableOutput{}, errors.New(opGetScheduleVariable + ": project_id is required")
	}
	if input.ScheduleID <= 0 {
		return VariableOutput{}, toolutil.ErrRequiredInt64(opGetScheduleVariable, "schedule_id")
	}
	if input.Key == "" {
		return VariableOutput{}, errors.New(opGetScheduleVariable + ": key is required")
	}
	if err := toolutil.RejectTraversalArg(opGetScheduleVariable, "key", input.Key); err != nil {
		return VariableOutput{}, err
	}
	path := fmt.Sprintf(scheduleVariablePathFormat, gitlab.PathEscape(string(input.ProjectID)), input.ScheduleID, toolutil.EscapePathSegment(input.Key))
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gitlab.RequestOptionFunc{gitlab.WithContext(ctx)})
	if err != nil {
		return VariableOutput{}, toolutil.WrapErr(opGetScheduleVariable, err)
	}
	var v gitlab.PipelineVariable
	if _, err = client.GL().Do(req, &v); err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return VariableOutput{}, toolutil.WrapErrWithHint(opGetScheduleVariable, err,
				"reading a schedule variable needs the schedule's ownership or the Maintainer role; pipeline.schedule_get lists the keys without values")
		}
		return VariableOutput{}, toolutil.WrapErrWithStatusHint(opGetScheduleVariable, err, http.StatusNotFound,
			hintScheduleVariableNotFound)
	}
	return variableOutput(&v), nil
}

// DeleteVariableInput defines parameters for deleting a pipeline schedule variable.
type DeleteVariableInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ScheduleID int                  `json:"schedule_id" jsonschema:"Pipeline schedule ID,required"`
	Key        string               `json:"key" jsonschema:"Variable key to delete,required"`
}

// DeleteVariable deletes a pipeline schedule variable by key.
func DeleteVariable(ctx context.Context, client *gitlabclient.Client, input DeleteVariableInput) error {
	if input.ProjectID == "" {
		return errors.New("delete_pipeline_schedule_variable: project_id is required")
	}
	if input.ScheduleID <= 0 {
		return toolutil.ErrRequiredInt64("deletePipelineScheduleVariable", "schedule_id")
	}
	if input.Key == "" {
		return errors.New("delete_pipeline_schedule_variable: key is required")
	}
	if err := toolutil.RejectTraversalArg("delete_pipeline_schedule_variable", "key", input.Key); err != nil {
		return err
	}

	// The key is escaped as EditVariable escapes it.
	_, _, err := client.GL().PipelineSchedules.DeletePipelineScheduleVariable(
		string(input.ProjectID), int64(input.ScheduleID), toolutil.EscapePathSegment(input.Key), gitlab.WithContext(ctx),
	)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return toolutil.WrapErrWithHint("delete_pipeline_schedule_variable", err,
				"only the schedule owner or a Maintainer can delete a schedule variable, and the project may also limit who can set pipeline variables")
		}
		return toolutil.WrapErrWithStatusHint("delete_pipeline_schedule_variable", err, http.StatusNotFound,
			hintScheduleVariableNotFound)
	}
	return nil
}

// List Pipelines Triggered by Schedule.

// ListTriggeredPipelinesInput defines parameters for listing pipelines triggered by a schedule.
type ListTriggeredPipelinesInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"  jsonschema:"Project ID or URL-encoded path,required"`
	ScheduleID int                  `json:"schedule_id" jsonschema:"Pipeline schedule ID,required"`
	Sort       string               `json:"sort,omitempty"     jsonschema:"Sort direction for triggered pipelines: asc or desc (default asc)"`
	Scope      string               `json:"scope,omitempty"    jsonschema:"Only the pipelines in this scope: running, pending or finished for their state, branches or tags for the latest one alone of each branch or tag that still exists, which is one run at most of a schedule that keeps its ref. GitLab reads it from 18.6, and an older instance ignores it and lists every run"`
	Status     string               `json:"status,omitempty"   jsonschema:"Only the pipelines with this status: created, waiting_for_resource, preparing, waiting_for_callback, pending, running, success, failed, canceling, canceled, skipped, manual, or scheduled. GitLab reads it from 18.6, and an older instance ignores it and lists every run"`

	CreatedAfter  string `json:"created_after,omitempty"  jsonschema:"Only the pipelines created after this time (ISO 8601, e.g. 2025-01-01T00:00:00Z). GitLab reads it from 18.6, and an older instance ignores it and lists every run"`
	CreatedBefore string `json:"created_before,omitempty" jsonschema:"Only the pipelines created before this time (ISO 8601, e.g. 2025-12-31T23:59:59Z). GitLab reads it from 18.6, and an older instance ignores it and lists every run"`
	UpdatedAfter  string `json:"updated_after,omitempty"  jsonschema:"Only the pipelines updated after this time (ISO 8601, e.g. 2025-01-01T00:00:00Z). GitLab reads it from 18.6, and an older instance ignores it and lists every run"`
	UpdatedBefore string `json:"updated_before,omitempty" jsonschema:"Only the pipelines updated before this time (ISO 8601, e.g. 2025-12-31T23:59:59Z). GitLab reads it from 18.6, and an older instance ignores it and lists every run"`
	toolutil.PaginationInput
}

// TriggeredPipelineOutput is a documented reference subset per
// doc/api/pipeline_schedules.md. It represents a pipeline triggered by a
// schedule, limited to the fields the official "List all pipelines triggered by
// a pipeline schedule" response documents: id, iid, project_id, status, source,
// ref, sha, web_url, created_at, updated_at.
type TriggeredPipelineOutput struct {
	ID        int    `json:"id"`
	IID       int    `json:"iid"`
	ProjectID int    `json:"project_id"`
	Ref       string `json:"ref"`
	SHA       string `json:"sha"`
	Status    string `json:"status"`
	Source    string `json:"source"`
	WebURL    string `json:"web_url"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// TriggeredPipelinesListOutput represents the paginated result of pipelines triggered by a schedule.
type TriggeredPipelinesListOutput struct {
	toolutil.HintableOutput
	Pipelines  []TriggeredPipelineOutput `json:"pipelines"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListTriggeredPipelines lists all pipelines triggered by a specific schedule.
func ListTriggeredPipelines(ctx context.Context, client *gitlabclient.Client, input ListTriggeredPipelinesInput) (TriggeredPipelinesListOutput, error) {
	if input.ProjectID == "" {
		return TriggeredPipelinesListOutput{}, errors.New("list_triggered_pipelines: project_id is required")
	}
	if input.ScheduleID <= 0 {
		return TriggeredPipelinesListOutput{}, toolutil.ErrRequiredInt64("listTriggeredPipelines", "schedule_id")
	}

	opts := &gitlab.ListPipelinesTriggeredByScheduleOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Sort != "" {
		opts.Sort = input.Sort
	}
	var createdAfter, createdBefore, updatedAfter, updatedBefore *time.Time
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: input.CreatedAfter, Dest: &createdAfter},
		toolutil.TimeInput{Field: "created_before", Value: input.CreatedBefore, Dest: &createdBefore},
		toolutil.TimeInput{Field: "updated_after", Value: input.UpdatedAfter, Dest: &updatedAfter},
		toolutil.TimeInput{Field: "updated_before", Value: input.UpdatedBefore, Dest: &updatedBefore},
	); err != nil {
		return TriggeredPipelinesListOutput{}, fmt.Errorf("list_triggered_pipelines: %w", err)
	}

	pipelines, resp, err := client.GL().PipelineSchedules.ListPipelinesTriggeredBySchedule(
		string(input.ProjectID), int64(input.ScheduleID), opts, gitlab.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
			"scope": input.Scope, "status": input.Status,
			"created_after": createdAfter, "created_before": createdBefore,
			"updated_after": updatedAfter, "updated_before": updatedBefore,
		}),
	)
	if err != nil {
		return TriggeredPipelinesListOutput{}, toolutil.WrapErrWithStatusHint("list_triggered_pipelines", err, http.StatusNotFound,
			hintVerifyScheduleID)
	}

	items := make([]TriggeredPipelineOutput, 0, len(pipelines))
	for _, p := range pipelines {
		item := TriggeredPipelineOutput{
			ID:        int(p.ID),
			IID:       int(p.IID),
			ProjectID: int(p.ProjectID),
			Ref:       p.Ref,
			SHA:       p.SHA,
			Status:    p.Status,
			Source:    string(p.Source),
			WebURL:    p.WebURL,
		}
		if p.CreatedAt != nil {
			item.CreatedAt = p.CreatedAt.Format(time.RFC3339)
		}
		if p.UpdatedAt != nil {
			item.UpdatedAt = p.UpdatedAt.Format(time.RFC3339)
		}
		items = append(items, item)
	}

	return TriggeredPipelinesListOutput{
		Pipelines:  items,
		Pagination: toolutil.PaginationFromResponse(resp),
	}, nil
}

// Formatters for new types.
