// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groups

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// HookInput defines common parameters for creating or editing a group hook.
// Its URL is the edit's, which GitLab leaves optional; [AddHookInput]
// declares the add's own, which GitLab requires.
type HookInput struct {
	URL                       string                  `json:"url,omitempty"                        jsonschema:"New webhook URL" secret:"true"`
	Name                      *string                 `json:"name,omitempty"                       jsonschema:"Hook name. On an edit, pass an empty string to remove it. Omit the field to leave it untouched"`
	Description               *string                 `json:"description,omitempty"                jsonschema:"Hook description. On an edit, pass an empty string to remove it. Omit the field to leave it untouched"`
	Token                     *string                 `json:"token,omitempty"                      jsonschema:"Secret token for payload validation. On an edit, pass an empty string to remove it. Omit the field to leave it untouched" secret:"true"`
	SigningToken              string                  `json:"signing_token,omitempty"              jsonschema:"Write-only signing token for webhook signature validation" secret:"true"`
	PushEvents                *bool                   `json:"push_events,omitempty"                jsonschema:"Trigger on push events"`
	TagPushEvents             *bool                   `json:"tag_push_events,omitempty"            jsonschema:"Trigger on tag push events"`
	MergeRequestsEvents       *bool                   `json:"merge_requests_events,omitempty"      jsonschema:"Trigger on merge request events"`
	IssuesEvents              *bool                   `json:"issues_events,omitempty"              jsonschema:"Trigger on issue events"`
	NoteEvents                *bool                   `json:"note_events,omitempty"                jsonschema:"Trigger on comment events"`
	JobEvents                 *bool                   `json:"job_events,omitempty"                 jsonschema:"Trigger on job events"`
	PipelineEvents            *bool                   `json:"pipeline_events,omitempty"            jsonschema:"Trigger on pipeline events"`
	WikiPageEvents            *bool                   `json:"wiki_page_events,omitempty"           jsonschema:"Trigger on wiki page events"`
	DeploymentEvents          *bool                   `json:"deployment_events,omitempty"          jsonschema:"Trigger on deployment events"`
	ReleasesEvents            *bool                   `json:"releases_events,omitempty"            jsonschema:"Trigger on release events"`
	MilestoneEvents           *bool                   `json:"milestone_events,omitempty"           jsonschema:"Trigger on milestone events"`
	FeatureFlagEvents         *bool                   `json:"feature_flag_events,omitempty"        jsonschema:"Trigger on feature flag events"`
	SubGroupEvents            *bool                   `json:"subgroup_events,omitempty"            jsonschema:"Trigger on subgroup events"`
	MemberEvents              *bool                   `json:"member_events,omitempty"              jsonschema:"Trigger on member events"`
	VulnerabilityEvents       *bool                   `json:"vulnerability_events,omitempty"       jsonschema:"Trigger on vulnerability events"`
	ConfidentialIssuesEvents  *bool                   `json:"confidential_issues_events,omitempty" jsonschema:"Trigger on confidential issue events"`
	ConfidentialNoteEvents    *bool                   `json:"confidential_note_events,omitempty"   jsonschema:"Trigger on confidential note events"`
	EnableSSLVerification     *bool                   `json:"enable_ssl_verification,omitempty"    jsonschema:"Enable SSL verification for the hook endpoint"`
	PushEventsBranchFilter    *string                 `json:"push_events_branch_filter,omitempty"  jsonschema:"Branch filter for push events (e.g. 'main'). On an edit, pass an empty string to remove it. Omit the field to leave it untouched"`
	BranchFilterStrategy      string                  `json:"branch_filter_strategy,omitempty"      jsonschema:"Branch filter strategy (wildcard, regex, all_branches)"`
	EmojiEvents               *bool                   `json:"emoji_events,omitempty"                jsonschema:"Trigger on emoji events"`
	ResourceAccessTokenEvents *bool                   `json:"resource_access_token_events,omitempty" jsonschema:"Trigger on resource access token events"`
	ProjectEvents             *bool                   `json:"project_events,omitempty"               jsonschema:"Trigger on project events (group-level)"`
	CustomWebhookTemplate     *string                 `json:"custom_webhook_template,omitempty"      jsonschema:"Custom payload template (JSON) sent instead of the default webhook body. On an edit, pass an empty string to remove it. Omit the field to leave it untouched"`
	CustomHeaders             []HookCustomHeaderInput `json:"custom_headers,omitempty"  jsonschema:"Custom HTTP headers added to webhook requests"`
	URLVariables              []HookURLVariableInput  `json:"url_variables,omitempty"   jsonschema:"Values for the {name} placeholders of the webhook URL, one key and value each. On an edit, each one named is set and the hook's other variables are kept"`
}

// HookCustomHeaderInput is a single custom HTTP header sent with webhook
// requests. It mirrors gl.HookCustomHeader on add/edit.
type HookCustomHeaderInput struct {
	Key   string `json:"key"   jsonschema:"Header name,required"`
	Value string `json:"value" jsonschema:"Header value (write-only. Not returned by the API),required" secret:"true"`
}

// HookURLVariableInput is one value of a webhook URL's {name} placeholders,
// which GitLab substitutes when it delivers. It mirrors gl.HookURLVariable on
// add and edit.
type HookURLVariableInput struct {
	Key   string `json:"key"   jsonschema:"Variable name, as the placeholder in the URL spells it,required"`
	Value string `json:"value" jsonschema:"Variable value (write-only. Masked on read),required" secret:"true"`
}

// ListHooksInput defines parameters for listing group hooks.
type ListHooksInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	toolutil.PaginationInput
}

// GetHookInput defines parameters for retrieving a single group hook.
type GetHookInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	HookID  int64                `json:"hook_id"  jsonschema:"Hook ID,required"`
}

// AddHookInput defines parameters for adding a new group hook.
type AddHookInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	// URL shadows the shared field, so the schema of a new hook can say what
	// GitLab says of it: POST /groups/:id/hooks requires url, and the edit
	// that shares the other fields does not.
	URL string `json:"url" jsonschema:"Webhook URL,required" secret:"true"`
	HookInput
	AddHookDeliveryInput
}

// EditHookInput defines parameters for editing an existing group hook.
type EditHookInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	HookID  int64                `json:"hook_id"  jsonschema:"Hook ID to edit,required"`
	HookInput
	EditHookDeliveryInput
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms an edit that points the webhook at another URL, removes its token, or replaces a secret that cannot be read back: its token, its signing token, or a URL variable or custom header it already has. Pass true only after the user approves that. Only required when the call does one of those, or sends a URL, a URL variable or a custom header to a webhook that cannot be read. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteHookInput defines parameters for deleting a group hook.
type DeleteHookInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	HookID  int64                `json:"hook_id"  jsonschema:"Hook ID to delete,required"`
}

// HookURLVariable represents a templated webhook URL variable used to substitute
// placeholders like {var_name} in a webhook URL with secret values resolved
// server-side. Mirrors gl.HookURLVariable (Key + Value); the value is write-only
// and masked on read, so it is omitted unless GitLab returns it.
type HookURLVariable struct {
	Key   string `json:"key"`
	Value string `json:"value,omitempty"`
}

// HookCustomHeaderOutput mirrors gl.HookCustomHeader (a custom_headers entry).
// The value is write-only and masked on read.
type HookCustomHeaderOutput struct {
	Key   string `json:"key"`
	Value string `json:"value,omitempty"`
}

// HookOutput represents a GitLab group webhook.
type HookOutput struct {
	toolutil.HintableOutput
	ID                        int64                    `json:"id"`
	URL                       string                   `json:"url"`
	Name                      string                   `json:"name,omitempty"`
	Description               string                   `json:"description,omitempty"`
	GroupID                   int64                    `json:"group_id"`
	PushEvents                bool                     `json:"push_events"`
	TagPushEvents             bool                     `json:"tag_push_events"`
	MergeRequestsEvents       bool                     `json:"merge_requests_events"`
	IssuesEvents              bool                     `json:"issues_events"`
	NoteEvents                bool                     `json:"note_events"`
	JobEvents                 bool                     `json:"job_events"`
	PipelineEvents            bool                     `json:"pipeline_events"`
	WikiPageEvents            bool                     `json:"wiki_page_events"`
	DeploymentEvents          bool                     `json:"deployment_events"`
	ReleasesEvents            bool                     `json:"releases_events"`
	SubGroupEvents            bool                     `json:"subgroup_events"`
	MemberEvents              bool                     `json:"member_events"`
	ConfidentialIssuesEvents  bool                     `json:"confidential_issues_events"`
	ConfidentialNoteEvents    bool                     `json:"confidential_note_events"`
	EnableSSLVerification     bool                     `json:"enable_ssl_verification"`
	AlertStatus               string                   `json:"alert_status,omitempty"`
	DisabledUntil             string                   `json:"disabled_until,omitempty"`
	URLVariables              []HookURLVariable        `json:"url_variables,omitempty"`
	FeatureFlagEvents         bool                     `json:"feature_flag_events"`
	MilestoneEvents           bool                     `json:"milestone_events"`
	VulnerabilityEvents       bool                     `json:"vulnerability_events"`
	EmojiEvents               bool                     `json:"emoji_events"`
	ResourceAccessTokenEvents bool                     `json:"resource_access_token_events"`
	ProjectEvents             bool                     `json:"project_events"`
	PushEventsBranchFilter    string                   `json:"push_events_branch_filter,omitempty"`
	BranchFilterStrategy      string                   `json:"branch_filter_strategy,omitempty"`
	TokenPresent              bool                     `json:"token_present"`
	SigningTokenPresent       bool                     `json:"signing_token_present"`
	CreatedAt                 string                   `json:"created_at,omitempty"`
	CustomWebhookTemplate     string                   `json:"custom_webhook_template,omitempty"`
	CustomHeaders             []HookCustomHeaderOutput `json:"custom_headers,omitempty"`
	// RepositoryUpdateEvents is sent on every group hook and client-go models
	// it on the project hook and the system hook only, so it is read from the
	// captured answer (ADR-0021).
	RepositoryUpdateEvents bool `json:"repository_update_events"`
	// DuoFlowCallbackEnabled says whether GitLab Duo flow events are sent to
	// the hook. GitLab sends it on every group hook from 19.4 and client-go
	// does not model it, so it is read from the captured answer too, and is
	// absent from an older instance's answer rather than reported off.
	DuoFlowCallbackEnabled *bool `json:"duo_flow_callback_enabled,omitempty"`
	// HookDeliveryLogging says which deliveries group.hook_event_list can
	// find, sent from 19.7 and read from the captured answer too.
	toolutil.HookDeliveryLogging
}

// HookListOutput holds a paginated list of group hooks.
type HookListOutput struct {
	toolutil.HintableOutput
	Hooks      []HookOutput              `json:"hooks"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// hookOutput finishes a handler that answers with one hook, reading the key
// client-go does not model off the captured answer.
func hookOutput(op string, h *gl.GroupHook, captured *gitlabclient.ResponseCapture) (HookOutput, error) {
	extra, err := toolutil.CapturedGroupHook(captured)
	if err != nil {
		return HookOutput{}, toolutil.WrapErr(op, err)
	}
	return hookToOutput(h, extra), nil
}

// hookToOutput converts a GitLab API [gl.GroupHook] to the MCP tool output format.
func hookToOutput(h *gl.GroupHook, extra toolutil.GroupHookExtra) HookOutput {
	out := HookOutput{
		RepositoryUpdateEvents:    extra.RepositoryUpdateEvents,
		DuoFlowCallbackEnabled:    extra.DuoFlowCallbackEnabled,
		HookDeliveryLogging:       extra.HookDeliveryLogging,
		ID:                        h.ID,
		URL:                       h.URL,
		Name:                      h.Name,
		Description:               h.Description,
		GroupID:                   h.GroupID,
		PushEvents:                h.PushEvents,
		TagPushEvents:             h.TagPushEvents,
		MergeRequestsEvents:       h.MergeRequestsEvents,
		IssuesEvents:              h.IssuesEvents,
		NoteEvents:                h.NoteEvents,
		JobEvents:                 h.JobEvents,
		PipelineEvents:            h.PipelineEvents,
		WikiPageEvents:            h.WikiPageEvents,
		DeploymentEvents:          h.DeploymentEvents,
		ReleasesEvents:            h.ReleasesEvents,
		SubGroupEvents:            h.SubGroupEvents,
		MemberEvents:              h.MemberEvents,
		ConfidentialIssuesEvents:  h.ConfidentialIssuesEvents,
		ConfidentialNoteEvents:    h.ConfidentialNoteEvents,
		EnableSSLVerification:     h.EnableSSLVerification,
		AlertStatus:               h.AlertStatus,
		FeatureFlagEvents:         h.FeatureFlagEvents,
		MilestoneEvents:           h.MilestoneEvents,
		VulnerabilityEvents:       h.VulnerabilityEvents,
		EmojiEvents:               h.EmojiEvents,
		ResourceAccessTokenEvents: h.ResourceAccessTokenEvents,
		ProjectEvents:             h.ProjectEvents,
		PushEventsBranchFilter:    h.PushEventsBranchFilter,
		BranchFilterStrategy:      h.BranchFilterStrategy,
		TokenPresent:              h.TokenPresent,
		SigningTokenPresent:       h.SigningTokenPresent,
		CustomWebhookTemplate:     h.CustomWebhookTemplate,
	}
	if len(h.URLVariables) > 0 {
		// url_variables mirrors gl.HookURLVariable as a []object (Key + Value),
		// but the Value is a secret that GitLab masks on read; it is
		// deliberately not propagated so the output never carries secrets.
		out.URLVariables = make([]HookURLVariable, len(h.URLVariables))
		for i, v := range h.URLVariables {
			out.URLVariables[i] = HookURLVariable{Key: v.Key}
		}
	}
	if len(h.CustomHeaders) > 0 {
		// custom_headers mirrors gl.HookCustomHeader as a []object (Key +
		// Value); the Value is secret and masked on read, so only the key is
		// surfaced.
		out.CustomHeaders = make([]HookCustomHeaderOutput, 0, len(h.CustomHeaders))
		for _, c := range h.CustomHeaders {
			if c == nil {
				continue
			}
			out.CustomHeaders = append(out.CustomHeaders, HookCustomHeaderOutput{Key: c.Key})
		}
	}
	if h.CreatedAt != nil {
		out.CreatedAt = h.CreatedAt.Format(time.RFC3339)
	}
	if h.DisabledUntil != nil {
		out.DisabledUntil = h.DisabledUntil.Format(time.RFC3339)
	}
	return out
}

// ListHooks retrieves a paginated list of webhooks for a group.
func ListHooks(ctx context.Context, client *gitlabclient.Client, input ListHooksInput) (HookListOutput, error) {
	if err := ctx.Err(); err != nil {
		return HookListOutput{}, err
	}
	if input.GroupID == "" {
		return HookListOutput{}, errors.New("ListHooks: group_id is required")
	}

	opts := &gl.ListGroupHooksOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	hooks, resp, err := client.GL().Groups.ListGroupHooks(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return HookListOutput{}, toolutil.WrapErrWithStatusHint("ListHooks", err, http.StatusForbidden,
			"requires Owner role on the group; verify group_id with group.list; group webhooks fire for events in the group and all its subgroups/projects")
	}

	extras, err := toolutil.CapturedGroupHooks(captured, len(hooks))
	if err != nil {
		return HookListOutput{}, toolutil.WrapErr("ListHooks", err)
	}
	out := HookListOutput{
		Hooks:      make([]HookOutput, len(hooks)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, h := range hooks {
		out.Hooks[i] = hookToOutput(h, extras[i])
	}
	return out, nil
}

// GetHook retrieves a single group webhook by its ID.
func GetHook(ctx context.Context, client *gitlabclient.Client, input GetHookInput) (HookOutput, error) {
	if err := ctx.Err(); err != nil {
		return HookOutput{}, err
	}
	if input.GroupID == "" {
		return HookOutput{}, errors.New("GetHook: group_id is required")
	}
	if input.HookID <= 0 {
		return HookOutput{}, toolutil.ErrRequiredInt64("GetHook", "hook_id")
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	h, _, err := client.GL().Groups.GetGroupHook(string(input.GroupID), input.HookID, gl.WithContext(ctx))
	if err != nil {
		return HookOutput{}, toolutil.WrapErrWithStatusHint("GetHook", err, http.StatusNotFound,
			"verify group_id + hook_id with group.hook_list; requires Owner role")
	}
	return hookOutput("GetHook", h, captured)
}

func applyGroupHookOptions(input HookInput, opts *gl.AddGroupHookOptions) {
	applyGroupHookIdentityOptions(input, opts)
	applyGroupHookEventOptions(input, opts)
}

func applyGroupHookIdentityOptions(input HookInput, opts *gl.AddGroupHookOptions) {
	if input.URL != "" {
		opts.URL = new(input.URL)
	}
	// The name, description, token, branch filter and custom template go
	// through as given: on an edit an empty one is the caller removing it
	// (issue 1306), and WebHooks::Hook validates a name's length only.
	opts.Name = input.Name
	opts.Description = input.Description
	opts.Token = input.Token
	opts.PushEventsBranchFilter = input.PushEventsBranchFilter
	opts.CustomWebhookTemplate = input.CustomWebhookTemplate
	if input.SigningToken != "" {
		opts.SigningToken = new(input.SigningToken)
	}
	if input.EnableSSLVerification != nil {
		opts.EnableSSLVerification = input.EnableSSLVerification
	}
	if input.BranchFilterStrategy != "" {
		opts.BranchFilterStrategy = new(input.BranchFilterStrategy)
	}
	if headers := customHeaderOptions(input.CustomHeaders); headers != nil {
		opts.CustomHeaders = headers
	}
	for _, v := range input.URLVariables {
		opts.URLVariables = append(opts.URLVariables, gl.HookURLVariable{Key: v.Key, Value: v.Value})
	}
}

// customHeaderOptions converts HookCustomHeaderInput values into the SDK
// pointer-slice shape, returning nil when no header was supplied.
func customHeaderOptions(headers []HookCustomHeaderInput) *[]*gl.HookCustomHeader {
	if len(headers) == 0 {
		return nil
	}
	out := make([]*gl.HookCustomHeader, len(headers))
	for i, h := range headers {
		out[i] = &gl.HookCustomHeader{Key: h.Key, Value: h.Value}
	}
	return &out
}

func applyGroupHookEventOptions(input HookInput, opts *gl.AddGroupHookOptions) {
	// Table-driven assignment keeps cyclomatic complexity flat as new
	// event-flag fields are added to HookInput. The slice pairs each
	// input pointer with the destination field pointer on the GitLab
	// options struct; the loop handles the nil-check once.
	pairs := []struct {
		src *bool
		dst **bool
	}{
		{input.PushEvents, &opts.PushEvents},
		{input.TagPushEvents, &opts.TagPushEvents},
		{input.MergeRequestsEvents, &opts.MergeRequestsEvents},
		{input.IssuesEvents, &opts.IssuesEvents},
		{input.NoteEvents, &opts.NoteEvents},
		{input.JobEvents, &opts.JobEvents},
		{input.PipelineEvents, &opts.PipelineEvents},
		{input.WikiPageEvents, &opts.WikiPageEvents},
		{input.DeploymentEvents, &opts.DeploymentEvents},
		{input.ReleasesEvents, &opts.ReleasesEvents},
		{input.MilestoneEvents, &opts.MilestoneEvents},
		{input.FeatureFlagEvents, &opts.FeatureFlagEvents},
		{input.SubGroupEvents, &opts.SubGroupEvents},
		{input.MemberEvents, &opts.MemberEvents},
		{input.VulnerabilityEvents, &opts.VulnerabilityEvents},
		{input.ConfidentialIssuesEvents, &opts.ConfidentialIssuesEvents},
		{input.ConfidentialNoteEvents, &opts.ConfidentialNoteEvents},
		{input.EmojiEvents, &opts.EmojiEvents},
		{input.ResourceAccessTokenEvents, &opts.ResourceAccessTokenEvents},
		{input.ProjectEvents, &opts.ProjectEvents},
	}
	for _, p := range pairs {
		if p.src != nil {
			*p.dst = p.src
		}
	}
}

// applyAddHookOpts builds the AddGroupHookOptions from HookInput.
func applyAddHookOpts(input HookInput) *gl.AddGroupHookOptions {
	opts := &gl.AddGroupHookOptions{}
	applyGroupHookOptions(input, opts)
	return opts
}

func groupEditHookOptionsFromAdd(opts *gl.AddGroupHookOptions) *gl.EditGroupHookOptions {
	return &gl.EditGroupHookOptions{
		URL:                       opts.URL,
		Name:                      opts.Name,
		Description:               opts.Description,
		PushEvents:                opts.PushEvents,
		PushEventsBranchFilter:    opts.PushEventsBranchFilter,
		BranchFilterStrategy:      opts.BranchFilterStrategy,
		IssuesEvents:              opts.IssuesEvents,
		ConfidentialIssuesEvents:  opts.ConfidentialIssuesEvents,
		MergeRequestsEvents:       opts.MergeRequestsEvents,
		TagPushEvents:             opts.TagPushEvents,
		NoteEvents:                opts.NoteEvents,
		ConfidentialNoteEvents:    opts.ConfidentialNoteEvents,
		JobEvents:                 opts.JobEvents,
		PipelineEvents:            opts.PipelineEvents,
		WikiPageEvents:            opts.WikiPageEvents,
		DeploymentEvents:          opts.DeploymentEvents,
		FeatureFlagEvents:         opts.FeatureFlagEvents,
		ReleasesEvents:            opts.ReleasesEvents,
		MilestoneEvents:           opts.MilestoneEvents,
		SubGroupEvents:            opts.SubGroupEvents,
		MemberEvents:              opts.MemberEvents,
		VulnerabilityEvents:       opts.VulnerabilityEvents,
		EmojiEvents:               opts.EmojiEvents,
		ResourceAccessTokenEvents: opts.ResourceAccessTokenEvents,
		ProjectEvents:             opts.ProjectEvents,
		EnableSSLVerification:     opts.EnableSSLVerification,
		Token:                     opts.Token,
		SigningToken:              opts.SigningToken,
		CustomWebhookTemplate:     opts.CustomWebhookTemplate,
		CustomHeaders:             opts.CustomHeaders,
		URLVariables:              opts.URLVariables,
	}
}

// applyEditHookOpts builds the EditGroupHookOptions from HookInput.
func applyEditHookOpts(input HookInput) *gl.EditGroupHookOptions {
	return groupEditHookOptionsFromAdd(applyAddHookOpts(input))
}

// AddHook adds a new webhook to a group. Requires the webhook URL.
func AddHook(ctx context.Context, client *gitlabclient.Client, input AddHookInput) (HookOutput, error) {
	if err := ctx.Err(); err != nil {
		return HookOutput{}, err
	}
	if input.GroupID == "" {
		return HookOutput{}, errors.New("AddHook: group_id is required")
	}
	if input.URL == "" {
		return HookOutput{}, errors.New("AddHook: url is required")
	}
	if err := input.requirePairs("AddHook"); err != nil {
		return HookOutput{}, err
	}

	hook := input.HookInput
	hook.URL = input.URL
	opts := applyAddHookOpts(hook)

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	h, _, err := client.GL().Groups.AddGroupHook(string(input.GroupID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(hookDelivery(input.DuoFlowCallbackEnabled, input.LogSuccessfulDeliveries, input.LogFailedDeliveries)))
	if err != nil {
		return HookOutput{}, toolutil.WrapErrWithStatusHint("AddHook", err, http.StatusBadRequest,
			"requires Owner role; url must be HTTP(S) and reachable; token is shared secret for X-Gitlab-Token header; enable specific event flags (push_events, merge_requests_events, etc.); enable_ssl_verification recommended")
	}
	return hookOutput("AddHook", h, captured)
}

// EditHook updates an existing group webhook configuration. An edit that
// redirects the webhook or replaces one of its secrets is confirmed first, as
// [confirmHookChange] describes.
func EditHook(ctx context.Context, client *gitlabclient.Client, input EditHookInput) (HookOutput, error) {
	if err := ctx.Err(); err != nil {
		return HookOutput{}, err
	}
	if input.GroupID == "" {
		return HookOutput{}, errors.New("EditHook: group_id is required")
	}
	if input.HookID <= 0 {
		return HookOutput{}, toolutil.ErrRequiredInt64("EditHook", "hook_id")
	}
	if err := input.requirePairs("EditHook"); err != nil {
		return HookOutput{}, err
	}
	if err := confirmHookChange(ctx, client, "EditHook", string(input.GroupID), input.HookID, input.hookEdit()); err != nil {
		return HookOutput{}, err
	}

	opts := applyEditHookOpts(input.HookInput)

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	h, _, err := client.GL().Groups.EditGroupHook(string(input.GroupID), input.HookID, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(hookDelivery(input.DuoFlowCallbackEnabled, input.LogSuccessfulDeliveries, input.LogFailedDeliveries)))
	if err != nil {
		return HookOutput{}, toolutil.WrapErrWithStatusHint("EditHook", err, http.StatusNotFound,
			"verify hook_id with group.hook_list; requires Owner role; updates merge with existing config. Unset fields keep current values")
	}
	return hookOutput("EditHook", h, captured)
}

// DeleteHook removes a webhook from a group.
func DeleteHook(ctx context.Context, client *gitlabclient.Client, input DeleteHookInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.GroupID == "" {
		return errors.New("DeleteHook: group_id is required")
	}
	if input.HookID <= 0 {
		return toolutil.ErrRequiredInt64("DeleteHook", "hook_id")
	}

	_, err := client.GL().Groups.DeleteGroupHook(string(input.GroupID), input.HookID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("DeleteHook", err, http.StatusForbidden,
			"requires Owner role; verify hook_id with group.hook_list; deletion is irreversible")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Hook Markdown formatters
// ---------------------------------------------------------------------------.

// enabledEvents returns a comma-separated list of enabled event types.
//
// Every flag [HookOutput] carries is named here. Six of them were missing
// until the markdown audit (issue 697), so a hook subscribed to nothing but
// confidential notes or project events read as "none" in the card and in the
// list while the JSON said otherwise.
func enabledEvents(h HookOutput) string {
	flags := []struct {
		name string
		on   bool
	}{
		{"push", h.PushEvents},
		{"tag_push", h.TagPushEvents},
		{"merge_request", h.MergeRequestsEvents},
		{"issues", h.IssuesEvents},
		{"note", h.NoteEvents},
		{"job", h.JobEvents},
		{"pipeline", h.PipelineEvents},
		{"wiki", h.WikiPageEvents},
		{"deployment", h.DeploymentEvents},
		{"releases", h.ReleasesEvents},
		{"milestone", h.MilestoneEvents},
		{"feature_flag", h.FeatureFlagEvents},
		{"subgroup", h.SubGroupEvents},
		{"member", h.MemberEvents},
		{"vulnerability", h.VulnerabilityEvents},
		{"confidential_issues", h.ConfidentialIssuesEvents},
		{"confidential_note", h.ConfidentialNoteEvents},
		{"emoji", h.EmojiEvents},
		{"resource_access_token", h.ResourceAccessTokenEvents},
		{"project", h.ProjectEvents},
		{"repository_update", h.RepositoryUpdateEvents},
		{"duo_flow_callback", h.DuoFlowCallbackEnabled != nil && *h.DuoFlowCallbackEnabled},
	}
	events := make([]string, 0, len(flags))
	for _, flag := range flags {
		if flag.on {
			events = append(events, flag.name)
		}
	}
	if len(events) == 0 {
		return "none"
	}
	return strings.Join(events, ", ")
}

// ---------------------------------------------------------------------------
// Hook sub-operations: custom headers, URL variables, test triggers, resends.
// These mirror the project-hook equivalents for input/output shape.
// ---------------------------------------------------------------------------.

// SetHookCustomHeaderInput defines parameters for setting a custom header on a group webhook.
type SetHookCustomHeaderInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	HookID  int64                `json:"hook_id"  jsonschema:"Webhook ID,required"`
	Key     string               `json:"key"      jsonschema:"Custom header key name,required"`
	Value   string               `json:"value"    jsonschema:"Custom header value (write-only),required" secret:"true"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms replacing a custom header the webhook already has, whose current value cannot be read back. Pass true only after the user approves that. Only required when the webhook has the key, or cannot be read. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// SetHookCustomHeader creates or updates a custom header on a group webhook.
// Replacing a header the webhook already has is confirmed first, as
// [confirmHookChange] describes.
func SetHookCustomHeader(ctx context.Context, client *gitlabclient.Client, input SetHookCustomHeaderInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.GroupID == "" {
		return errors.New("groupSetHookCustomHeader: group_id is required")
	}
	if input.HookID <= 0 {
		return toolutil.ErrRequiredInt64("groupSetHookCustomHeader", "hook_id")
	}
	if input.Key == "" {
		return errors.New("groupSetHookCustomHeader: key is required")
	}
	if err := toolutil.RejectTraversalArg("groupSetHookCustomHeader", "key", input.Key); err != nil {
		return err
	}
	if err := confirmHookChange(ctx, client, "groupSetHookCustomHeader", string(input.GroupID), input.HookID,
		toolutil.HookEdit{CustomHeaderKeys: []string{input.Key}}); err != nil {
		return err
	}
	opts := &gl.SetHookCustomHeaderOptions{Value: &input.Value}
	// client-go places the key into the path as given, so it is escaped here
	// as the one segment the route gives it; the other hook sub-operations
	// escape their key or trigger the same way.
	_, err := client.GL().Groups.SetGroupCustomHeader(string(input.GroupID), input.HookID, toolutil.EscapePathSegment(input.Key), opts, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("groupSetHookCustomHeader", err, http.StatusNotFound,
			"webhook not found. Use group.hook_list to verify hook_id; requires Owner role")
	}
	return nil
}

// DeleteHookCustomHeaderInput defines parameters for deleting a custom header from a group webhook.
type DeleteHookCustomHeaderInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	HookID  int64                `json:"hook_id"  jsonschema:"Webhook ID,required"`
	Key     string               `json:"key"      jsonschema:"Custom header key name to delete,required"`
}

// DeleteHookCustomHeader removes a custom header from a group webhook.
func DeleteHookCustomHeader(ctx context.Context, client *gitlabclient.Client, input DeleteHookCustomHeaderInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.GroupID == "" {
		return errors.New("groupDeleteHookCustomHeader: group_id is required")
	}
	if input.HookID <= 0 {
		return toolutil.ErrRequiredInt64("groupDeleteHookCustomHeader", "hook_id")
	}
	if input.Key == "" {
		return errors.New("groupDeleteHookCustomHeader: key is required")
	}
	if err := toolutil.RejectTraversalArg("groupDeleteHookCustomHeader", "key", input.Key); err != nil {
		return err
	}
	_, err := client.GL().Groups.DeleteGroupCustomHeader(string(input.GroupID), input.HookID, toolutil.EscapePathSegment(input.Key), gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("groupDeleteHookCustomHeader", err, http.StatusNotFound,
			"header key not currently set on this hook (or hook not found). Use group.hook_get to inspect configured custom headers")
	}
	return nil
}

// SetHookURLVariableInput defines parameters for setting a URL variable on a group webhook.
type SetHookURLVariableInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	HookID  int64                `json:"hook_id"  jsonschema:"Webhook ID,required"`
	Key     string               `json:"key"      jsonschema:"URL variable key name. Letters, then digits if any, and further groups of letters and digits joined by a dot, an underscore or a hyphen,required"`
	Value   string               `json:"value"    jsonschema:"URL variable value (write-only), 1 to 2048 characters,required" secret:"true"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms replacing a URL variable the webhook already has, whose current value cannot be read back and may be part of the address it delivers to. Pass true only after the user approves that. Only required when the webhook has the key, or cannot be read. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// SetHookURLVariable creates or updates a templated URL variable on a group
// webhook. Replacing a variable the webhook already has is confirmed first,
// as [confirmHookChange] describes.
func SetHookURLVariable(ctx context.Context, client *gitlabclient.Client, input SetHookURLVariableInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.GroupID == "" {
		return errors.New("groupSetHookURLVariable: group_id is required")
	}
	if input.HookID <= 0 {
		return toolutil.ErrRequiredInt64("groupSetHookURLVariable", "hook_id")
	}
	if input.Key == "" {
		return errors.New("groupSetHookURLVariable: key is required")
	}
	if err := toolutil.RejectTraversalArg("groupSetHookURLVariable", "key", input.Key); err != nil {
		return err
	}
	if err := confirmHookChange(ctx, client, "groupSetHookURLVariable", string(input.GroupID), input.HookID,
		toolutil.HookEdit{URLVariableKeys: []string{input.Key}}); err != nil {
		return err
	}
	opts := &gl.SetHookURLVariableOptions{Value: &input.Value}
	_, err := client.GL().Groups.SetGroupHookURLVariable(string(input.GroupID), input.HookID, toolutil.EscapePathSegment(input.Key), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
			return toolutil.WrapErrWithHint("groupSetHookURLVariable", err,
				"a key starts with a letter and holds letters, digits after them, and dots, underscores or hyphens between groups; a value is 1 to 2048 characters")
		}
		return toolutil.WrapErrWithStatusHint("groupSetHookURLVariable", err, http.StatusNotFound,
			"webhook not found. Use group.hook_list to verify hook_id; requires Owner role")
	}
	return nil
}

// DeleteHookURLVariableInput defines parameters for deleting a URL variable from a group webhook.
type DeleteHookURLVariableInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	HookID  int64                `json:"hook_id"  jsonschema:"Webhook ID,required"`
	Key     string               `json:"key"      jsonschema:"URL variable key name to delete,required"`
}

// DeleteHookURLVariable removes a templated URL variable from a group webhook.
func DeleteHookURLVariable(ctx context.Context, client *gitlabclient.Client, input DeleteHookURLVariableInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.GroupID == "" {
		return errors.New("groupDeleteHookURLVariable: group_id is required")
	}
	if input.HookID <= 0 {
		return toolutil.ErrRequiredInt64("groupDeleteHookURLVariable", "hook_id")
	}
	if input.Key == "" {
		return errors.New("groupDeleteHookURLVariable: key is required")
	}
	if err := toolutil.RejectTraversalArg("groupDeleteHookURLVariable", "key", input.Key); err != nil {
		return err
	}
	_, err := client.GL().Groups.DeleteGroupHookURLVariable(string(input.GroupID), input.HookID, toolutil.EscapePathSegment(input.Key), gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("groupDeleteHookURLVariable", err, http.StatusNotFound,
			"variable key not currently set on this hook (or hook not found). Use group.hook_get to inspect configured URL variables")
	}
	return nil
}

// TestHookInput defines parameters for triggering a test group hook event.
type TestHookInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	HookID  int64                `json:"hook_id"  jsonschema:"Webhook ID,required"`
	Trigger string               `json:"trigger"  jsonschema:"Event type to test: push_events, tag_push_events, issues_events, confidential_issues_events, note_events, merge_requests_events, job_events, pipeline_events, wiki_page_events, releases_events, milestone_events, emoji_events, resource_access_token_events, or vulnerability_events (which tests on the group's first project with a vulnerability),required"`
}

// TestHook triggers a test event for a group webhook.
func TestHook(ctx context.Context, client *gitlabclient.Client, input TestHookInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.GroupID == "" {
		return errors.New("groupTestHook: group_id is required")
	}
	if input.HookID <= 0 {
		return toolutil.ErrRequiredInt64("groupTestHook", "hook_id")
	}
	if input.Trigger == "" {
		return errors.New("groupTestHook: trigger is required (e.g. push_events, pipeline_events)")
	}
	if err := toolutil.RejectTraversalArg("groupTestHook", "trigger", input.Trigger); err != nil {
		return err
	}
	_, err := client.GL().Groups.TriggerTestGroupHook(string(input.GroupID), input.HookID, gl.GroupHookTrigger(toolutil.EscapePathSegment(input.Trigger)), gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("groupTestHook", err, http.StatusNotFound,
			"webhook not found, or trigger is not a valid event type. Use group.hook_list to verify hook_id; requires Owner role")
	}
	return nil
}

// ResendHookEventInput defines parameters for resending a group hook event.
type ResendHookEventInput struct {
	GroupID     toolutil.StringOrInt `json:"group_id"      jsonschema:"Group ID or URL-encoded path,required"`
	HookID      int64                `json:"hook_id"       jsonschema:"Webhook ID,required"`
	HookEventID int64                `json:"hook_event_id" jsonschema:"ID of the hook event to resend,required"`
}

// ResendHookEvent resends a specific previously-delivered group hook event.
func ResendHookEvent(ctx context.Context, client *gitlabclient.Client, input ResendHookEventInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.GroupID == "" {
		return errors.New("groupResendHookEvent: group_id is required")
	}
	if input.HookID <= 0 {
		return toolutil.ErrRequiredInt64("groupResendHookEvent", "hook_id")
	}
	if input.HookEventID <= 0 {
		return toolutil.ErrRequiredInt64("groupResendHookEvent", "hook_event_id")
	}
	_, err := client.GL().Groups.ResendGroupHookEvent(string(input.GroupID), input.HookID, input.HookEventID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("groupResendHookEvent", err, http.StatusNotFound,
			"webhook or hook event not found. Verify hook_id and hook_event_id; requires Owner role")
	}
	return nil
}
