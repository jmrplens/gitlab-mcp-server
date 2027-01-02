// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package pipelinetriggers

import (
	"context"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ──────────────────────────────────────────────
// Output types
// ──────────────────────────────────────────────.

// Output mirrors gl.PipelineTrigger, a single pipeline trigger token. Per the
// 1:1 audit policy the owner is surfaced as the full nested user object on the
// canonical owner key.
type Output struct {
	toolutil.HintableOutput
	ID          int64       `json:"id"`
	Description string      `json:"description"`
	Token       string      `json:"token"`
	Owner       *UserOutput `json:"owner,omitempty"`
	CreatedAt   string      `json:"created_at,omitempty"`
	UpdatedAt   string      `json:"updated_at,omitempty"`
	LastUsed    string      `json:"last_used,omitempty"`
	ExpiresAt   string      `json:"expires_at,omitempty"`

	// minted says this value is the answer to the call that created the token,
	// which is the one card that prints it in full; every other card prints the
	// prefix alone. It is unexported so that nothing about the published shape
	// moves: GitLab returns the token from get and from list too, and the 1:1
	// policy keeps it on the structured output of all three. What changes is
	// only how much of it this server writes into the Markdown a model reads.
	minted bool
}

// ListOutput represents a paginated list of pipeline triggers.
type ListOutput struct {
	toolutil.HintableOutput
	Triggers   []Output                  `json:"triggers"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// RunOutput mirrors gl.Pipeline, the result of triggering a pipeline. Per the
// 1:1 audit policy every Pipeline field is surfaced, with the user and
// detailed_status sub-objects preserved as full nested objects. The two
// durations are read from the captured response (ADR-0021): GitLab sends null
// for a pipeline that has not run, which a just-triggered one has not, and
// client-go decodes that null as 0, so they are left out then and a measured 0
// is kept.
type RunOutput struct {
	toolutil.HintableOutput
	ID             int64                 `json:"id"`
	IID            int64                 `json:"iid,omitempty"`
	ProjectID      int64                 `json:"project_id,omitempty"`
	Status         string                `json:"status"`
	Source         string                `json:"source,omitempty"`
	Ref            string                `json:"ref"`
	Name           string                `json:"name,omitempty"`
	SHA            string                `json:"sha"`
	BeforeSHA      string                `json:"before_sha,omitempty"`
	Tag            bool                  `json:"tag,omitempty"`
	Archived       bool                  `json:"archived"`
	YamlErrors     string                `json:"yaml_errors,omitempty"`
	User           *BasicUserOutput      `json:"user,omitempty"`
	Duration       *int64                `json:"duration,omitempty"`
	QueuedDuration *int64                `json:"queued_duration,omitempty"`
	Coverage       string                `json:"coverage,omitempty"`
	WebURL         string                `json:"web_url"`
	DetailedStatus *DetailedStatusOutput `json:"detailed_status,omitempty"`
	CreatedAt      string                `json:"created_at,omitempty"`
	UpdatedAt      string                `json:"updated_at,omitempty"`
	StartedAt      string                `json:"started_at,omitempty"`
	FinishedAt     string                `json:"finished_at,omitempty"`
	CommittedAt    string                `json:"committed_at,omitempty"`
}

// ──────────────────────────────────────────────
// Input types
// ──────────────────────────────────────────────.

// ListInput contains parameters for listing pipeline triggers. It embeds
// offset pagination (PaginationInput) alone: its keyset fields are not
// offered, since GitLab pages this list by offset, and neither are order_by
// and sort, which the route does not declare (issue 1670).
type ListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	toolutil.PaginationInput
}

// GetInput contains parameters for getting a pipeline trigger.
type GetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	TriggerID int64                `json:"trigger_id" jsonschema:"Pipeline trigger ID,required"`
}

// CreateInput contains parameters for creating a pipeline trigger.
type CreateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	Description string               `json:"description" jsonschema:"Trigger token description,required"`
	ExpiresAt   string               `json:"expires_at,omitempty" jsonschema:"When the token stops working (ISO 8601, e.g. 2026-12-31T00:00:00Z). GitLab refuses one past the longest life it allows an access token, naming the date it has to be before. Left out, the token does not expire, and no later call can set it. Needs GitLab 18.6 or later: an older one can ignore it and create a token that never expires, so the call is refused there, and where the version cannot be read"`
}

// UpdateInput contains parameters for updating a pipeline trigger.
type UpdateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	TriggerID   int64                `json:"trigger_id" jsonschema:"Pipeline trigger ID,required"`
	Description *string              `json:"description,omitempty" jsonschema:"New trigger token description. Pass an empty string to remove it. Omit the field to leave it untouched"`
}

// DeleteInput contains parameters for deleting a pipeline trigger.
type DeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	TriggerID int64                `json:"trigger_id" jsonschema:"Pipeline trigger ID,required"`
}

// RunInput contains parameters for triggering a pipeline. It mirrors
// gl.RunPipelineTriggerOptions: variables maps directly to the SDK's
// map[string]string CI/CD variable shape, and inputs carries typed pipeline
// input parameters.
type RunInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	Ref       string               `json:"ref" jsonschema:"Branch or tag name to run pipeline on,required"`
	Token     string               `json:"token" jsonschema:"Pipeline trigger token,required" secret:"true"`
	Variables map[string]string    `json:"variables,omitempty" jsonschema:"Map of CI/CD variable name to value injected into the triggered pipeline." secret:"values"`
	Inputs    map[string]any       `json:"inputs,omitempty" jsonschema:"Map of pipeline input name to value (string, number, boolean, or array of strings) for inputs declared in the pipeline spec." secret:"names"`
}

// ──────────────────────────────────────────────
// Handlers
// ──────────────────────────────────────────────.

// ListTriggers lists pipeline triggers for a project.
func ListTriggers(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if input.ProjectID == "" {
		return ListOutput{}, toolutil.WrapErrWithMessage("pipeline_trigger_list", toolutil.ErrFieldRequired("project_id"))
	}
	opts := &gl.ListPipelineTriggersOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	triggers, resp, err := client.GL().PipelineTriggers.ListPipelineTriggers(
		string(input.ProjectID), opts, gl.WithContext(ctx),
	)
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("pipeline_trigger_list", err, http.StatusNotFound,
			"verify the project exists with project.get and that you have Maintainer+ role (trigger tokens are sensitive)")
	}
	extras, err := toolutil.CapturedPipelineTriggers(captured, len(triggers))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("pipeline_trigger_list", err)
	}
	out := ListOutput{
		Triggers:   make([]Output, 0, len(triggers)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, t := range triggers {
		out.Triggers = append(out.Triggers, convertTrigger(t, extras[i]))
	}
	return out, nil
}

// GetTrigger gets a single pipeline trigger.
func GetTrigger(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.WrapErrWithMessage("pipeline_trigger_get", toolutil.ErrFieldRequired("project_id"))
	}
	if input.TriggerID == 0 {
		return Output{}, toolutil.WrapErrWithMessage("pipeline_trigger_get", toolutil.ErrFieldRequired("trigger_id"))
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	t, _, err := client.GL().PipelineTriggers.GetPipelineTrigger(
		string(input.ProjectID), input.TriggerID, gl.WithContext(ctx),
	)
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("pipeline_trigger_get", err, http.StatusNotFound,
			"verify trigger_id with pipeline.trigger_list. Trigger tokens are scoped to a single project")
	}
	extra, err := toolutil.CapturedPipelineTrigger(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("pipeline_trigger_get", err)
	}
	return convertTrigger(t, extra), nil
}

// readsExpirySinceMajor and readsExpirySinceMinor are the first release that
// always gives a new trigger token the expiry it is asked for. From 17.9 to
// 18.5 app/services/ci/pipeline_triggers/create_service.rb keeps it only with
// the trigger_token_expiration feature flag on, which no route tells this
// server, and an older release does not know the parameter.
const (
	readsExpirySinceMajor = 18
	readsExpirySinceMinor = 6
)

// checkExpiryIsRead refuses an expiry on an instance not known to read it,
// before anything is sent: an older one drops it, creates a token that never
// expires and answers with success. A token asked for without an expiry reads
// no version.
func checkExpiryIsRead(ctx context.Context, client *gitlabclient.Client, expiresAt *time.Time) error {
	if expiresAt == nil {
		return nil
	}
	reads, instance := client.RunsRelease(ctx, readsExpirySinceMajor, readsExpirySinceMinor)
	if reads {
		return nil
	}
	return fmt.Errorf("no token was created: GitLab reads expires_at from %d.%d, an older one can ignore it and create a token that never expires, and %s. Leave expires_at out to create a token that does not expire, and delete it with pipeline.trigger_delete when it is no longer needed",
		readsExpirySinceMajor, readsExpirySinceMinor, instance)
}

// CreateTrigger creates a new pipeline trigger. An expiry the instance is not
// known to read is refused before the request ([checkExpiryIsRead]).
func CreateTrigger(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.WrapErrWithMessage("pipeline_trigger_create", toolutil.ErrFieldRequired("project_id"))
	}
	if input.Description == "" {
		return Output{}, toolutil.WrapErrWithMessage("pipeline_trigger_create", toolutil.ErrFieldRequired("description"))
	}
	opts := &gl.AddPipelineTriggerOptions{
		Description: new(input.Description),
	}
	expiresAt, err := toolutil.ParseTimeField("expires_at", input.ExpiresAt)
	if err != nil {
		return Output{}, fmt.Errorf("pipeline_trigger_create: %w", err)
	}
	if err = checkExpiryIsRead(ctx, client, expiresAt); err != nil {
		return Output{}, fmt.Errorf("pipeline_trigger_create: %w", err)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	t, _, err := client.GL().PipelineTriggers.AddPipelineTrigger(
		string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"expires_at": expiresAt}),
	)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint("pipeline_trigger_create", err,
				"creating trigger tokens requires Maintainer+ role on the project")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("pipeline_trigger_create", err, http.StatusNotFound,
			"verify the project exists with project.get")
	}
	extra, err := toolutil.CapturedPipelineTrigger(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("pipeline_trigger_create", err)
	}
	out := convertTrigger(t, extra)
	out.minted = true
	return out, nil
}

// UpdateTrigger updates a pipeline trigger.
func UpdateTrigger(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.WrapErrWithMessage("pipeline_trigger_update", toolutil.ErrFieldRequired("project_id"))
	}
	if input.TriggerID == 0 {
		return Output{}, toolutil.WrapErrWithMessage("pipeline_trigger_update", toolutil.ErrFieldRequired("trigger_id"))
	}
	// An empty description is the caller removing it: Ci::Trigger validates
	// its length only (issue 1306).
	opts := &gl.EditPipelineTriggerOptions{Description: input.Description}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	t, _, err := client.GL().PipelineTriggers.EditPipelineTrigger(
		string(input.ProjectID), input.TriggerID, opts, gl.WithContext(ctx),
	)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint("pipeline_trigger_update", err,
				"only the trigger owner or Maintainer+ can edit trigger tokens")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("pipeline_trigger_update", err, http.StatusNotFound,
			"verify trigger_id with pipeline.trigger_list")
	}
	extra, err := toolutil.CapturedPipelineTrigger(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("pipeline_trigger_update", err)
	}
	return convertTrigger(t, extra), nil
}

// DeleteTrigger deletes a pipeline trigger.
func DeleteTrigger(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.ProjectID == "" {
		return toolutil.WrapErrWithMessage("pipeline_trigger_delete", toolutil.ErrFieldRequired("project_id"))
	}
	if input.TriggerID == 0 {
		return toolutil.WrapErrWithMessage("pipeline_trigger_delete", toolutil.ErrFieldRequired("trigger_id"))
	}
	_, err := client.GL().PipelineTriggers.DeletePipelineTrigger(
		string(input.ProjectID), input.TriggerID, gl.WithContext(ctx),
	)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return toolutil.WrapErrWithHint("pipeline_trigger_delete", err,
				"only the trigger owner or Maintainer+ can delete trigger tokens. The token is invalidated immediately on deletion")
		}
		return toolutil.WrapErrWithStatusHint("pipeline_trigger_delete", err, http.StatusNotFound,
			"verify trigger_id with pipeline.trigger_list")
	}
	return nil
}

// RunTrigger triggers a pipeline using a trigger token.
func RunTrigger(ctx context.Context, client *gitlabclient.Client, input RunInput) (RunOutput, error) {
	if input.ProjectID == "" {
		return RunOutput{}, toolutil.WrapErrWithMessage("pipeline_trigger_run", toolutil.ErrFieldRequired("project_id"))
	}
	if input.Ref == "" {
		return RunOutput{}, toolutil.WrapErrWithMessage("pipeline_trigger_run", toolutil.ErrFieldRequired("ref"))
	}
	if input.Token == "" {
		return RunOutput{}, toolutil.WrapErrWithMessage("pipeline_trigger_run", toolutil.ErrFieldRequired("token"))
	}
	// Variables and inputs are passed whatever their length: client-go tags
	// both omitempty, so an empty map is left out of the body, the same
	// request a guard on the length would send.
	inputs, err := buildPipelineInputs(input.Inputs)
	if err != nil {
		return RunOutput{}, toolutil.WrapErrWithMessage("pipeline_trigger_run", err)
	}
	opts := &gl.RunPipelineTriggerOptions{
		Ref:       new(input.Ref),
		Token:     new(input.Token),
		Variables: input.Variables,
		Inputs:    inputs,
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	p, _, err := client.GL().PipelineTriggers.RunPipelineTrigger(
		string(input.ProjectID), opts, gl.WithContext(ctx),
	)
	if err != nil {
		// GitLab looks the token input up as a trigger token and then as a
		// CI/CD job token (app/services/ci/pipeline_trigger_service.rb). One it
		// finds as neither, or a trigger token of another project, is a 404,
		// and only a job token it found and no longer accepts is a 401.
		if toolutil.IsHTTPStatus(err, http.StatusUnauthorized) {
			return RunOutput{}, toolutil.WrapErrWithHint("pipeline_trigger_run", err,
				"if the token input is a CI/CD job token, GitLab accepts it only while its job runs; pass the token of a running job, or a trigger token, which does not depend on a job")
		}
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return RunOutput{}, toolutil.WrapErrWithHint("pipeline_trigger_run", err,
				"the ref does not exist, the project has no .gitlab-ci.yml, or CI/CD is disabled. Verify with branch.get/tag.get and template.lint")
		}
		return RunOutput{}, toolutil.WrapErrWithStatusHint("pipeline_trigger_run", err, http.StatusNotFound,
			"verify project_id, and that the token input is a trigger token of that project that has not been deleted; pipeline.trigger_list lists them (Maintainer+), showing in full only the ones you created")
	}
	extra, err := toolutil.CapturedPipeline(captured)
	if err != nil {
		return RunOutput{}, toolutil.WrapErr("pipeline_trigger_run", err)
	}
	out := convertPipeline(p, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ──────────────────────────────────────────────
// Converters
// ──────────────────────────────────────────────.

// convertTrigger maps a GitLab pipeline trigger into the MCP output shape,
// surfacing the full owner user object on the canonical owner key.
func convertTrigger(t *gl.PipelineTrigger, extra toolutil.PipelineTriggerExtra) Output {
	return Output{
		ID:          t.ID,
		Description: t.Description,
		Token:       t.Token,
		Owner:       userOutput(t.Owner),
		CreatedAt:   toolutil.FormatTimePtr(t.CreatedAt),
		UpdatedAt:   toolutil.FormatTimePtr(t.UpdatedAt),
		LastUsed:    toolutil.FormatTimePtr(t.LastUsed),
		ExpiresAt:   toolutil.FormatTimePtr(extra.ExpiresAt),
	}
}

// convertPipeline maps a triggered GitLab pipeline into the run output shape,
// surfacing every gl.Pipeline field plus the nested user and detailed_status
// sub-objects, and takes the two durations as GitLab sent them from what the
// capture read beside the SDK.
func convertPipeline(p *gl.Pipeline, extra toolutil.PipelineExtra) RunOutput {
	return RunOutput{
		ID:             p.ID,
		IID:            p.IID,
		ProjectID:      p.ProjectID,
		Status:         p.Status,
		Source:         string(p.Source),
		Ref:            p.Ref,
		Name:           p.Name,
		SHA:            p.SHA,
		BeforeSHA:      p.BeforeSHA,
		Tag:            p.Tag,
		Archived:       p.Archived,
		YamlErrors:     p.YamlErrors,
		User:           basicUserOutput(p.User),
		Duration:       extra.Duration,
		QueuedDuration: extra.QueuedDuration,
		Coverage:       p.Coverage,
		WebURL:         p.WebURL,
		DetailedStatus: detailedStatusOutput(p.DetailedStatus),
		CreatedAt:      toolutil.FormatTimePtr(p.CreatedAt),
		UpdatedAt:      toolutil.FormatTimePtr(p.UpdatedAt),
		StartedAt:      toolutil.FormatTimePtr(p.StartedAt),
		FinishedAt:     toolutil.FormatTimePtr(p.FinishedAt),
		CommittedAt:    toolutil.FormatTimePtr(p.CommittedAt),
	}
}

// buildPipelineInputs converts a generic inputs map into the SDK's
// gl.PipelineInputsOption, wrapping each value with the type-safe
// gl.NewPipelineInputValue constructor. Supported value types are string,
// bool, number (float64/int from JSON), and arrays of strings. JSON numbers
// arrive as float64, so they are forwarded as float64.
func buildPipelineInputs(raw map[string]any) (gl.PipelineInputsOption, error) {
	inputs := make(gl.PipelineInputsOption, len(raw))
	for key, val := range raw {
		switch v := val.(type) {
		case string:
			inputs[key] = gl.NewPipelineInputValue(v)
		case bool:
			inputs[key] = gl.NewPipelineInputValue(v)
		case float64:
			inputs[key] = gl.NewPipelineInputValue(v)
		case int:
			inputs[key] = gl.NewPipelineInputValue(v)
		case int64:
			inputs[key] = gl.NewPipelineInputValue(v)
		case []string:
			inputs[key] = gl.NewPipelineInputValue(v)
		case []any:
			strs := make([]string, 0, len(v))
			for _, item := range v {
				s, ok := item.(string)
				if !ok {
					return nil, fmt.Errorf("input %q: array elements must be strings", key)
				}
				strs = append(strs, s)
			}
			inputs[key] = gl.NewPipelineInputValue(strs)
		default:
			return nil, fmt.Errorf("input %q: unsupported value type %T (use string, number, boolean, or array of strings)", key, val)
		}
	}
	return inputs, nil
}

// ──────────────────────────────────────────────
// Markdown formatters
// ──────────────────────────────────────────────.
