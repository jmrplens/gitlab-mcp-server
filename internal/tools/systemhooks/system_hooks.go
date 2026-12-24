// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package systemhooks

import (
	"context"
	"errors"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Types.

// HookItem represents a system hook.
type HookItem struct {
	ID                     int64              `json:"id"`
	URL                    string             `json:"url"`
	Name                   string             `json:"name,omitempty"`
	Description            string             `json:"description,omitempty"`
	CreatedAt              string             `json:"created_at,omitempty"`
	PushEvents             bool               `json:"push_events"`
	PushEventsBranchFilter string             `json:"push_events_branch_filter,omitempty"`
	BranchFilterStrategy   string             `json:"branch_filter_strategy,omitempty"`
	TagPushEvents          bool               `json:"tag_push_events"`
	MergeRequestsEvents    bool               `json:"merge_requests_events"`
	RepositoryUpdateEvents bool               `json:"repository_update_events"`
	EnableSSLVerification  bool               `json:"enable_ssl_verification"`
	URLVariables           []HookURLVariable  `json:"url_variables,omitempty"`
	CustomHeaders          []HookCustomHeader `json:"custom_headers,omitempty"`
	CustomWebhookTemplate  string             `json:"custom_webhook_template,omitempty"`
	AlertStatus            string             `json:"alert_status,omitempty"`
	DisabledUntil          string             `json:"disabled_until,omitempty"`
	OrganizationID         int64              `json:"organization_id,omitempty"`
	TokenPresent           bool               `json:"token_present"`
	SigningTokenPresent    bool               `json:"signing_token_present"`
	// HookDeliveryLogging says which deliveries GitLab records in the hook's
	// recent events. lib/api/entities/system_hook.rb sends both keys from
	// 19.7 and client-go's Hook models neither, so they are read from the
	// captured answer (ADR-0021).
	toolutil.HookDeliveryLogging
}

// HookURLVariable represents a masked URL variable configured on a system hook.
type HookURLVariable struct {
	Key string `json:"key"`
}

// HookCustomHeader represents a custom header the hook sends with every
// delivery. Only the name is surfaced: GitLab masks the value, which is
// secret-bearing.
type HookCustomHeader struct {
	Key string `json:"key"`
}

// HookEventItem represents a hook test event.
type HookEventItem struct {
	EventName  string `json:"event_name"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	ProjectID  int64  `json:"project_id"`
	OwnerName  string `json:"owner_name"`
	OwnerEmail string `json:"owner_email"`
}

// ListInput holds the page of system hooks to list. GitLab pages GET /hooks,
// and client-go's ListHooks takes no options struct, so the page travels as a
// request option.
type ListInput struct {
	toolutil.PaginationInput
}

// ListOutput contains one page of system hooks and the pagination GitLab sent
// with it.
type ListOutput struct {
	toolutil.HintableOutput
	Hooks      []HookItem                `json:"hooks"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// GetInput is the input for getting a system hook.
type GetInput struct {
	ID int64 `json:"id" jsonschema:"System hook ID,required"`
}

// GetOutput wraps a single hook.
type GetOutput struct {
	toolutil.HintableOutput
	Hook HookItem `json:"hook"`
}

// AddInput is the input for adding a system hook.
type AddInput struct {
	URL                    string `json:"url"                       jsonschema:"Hook URL to receive events,required" secret:"true"`
	Name                   string `json:"name,omitempty"            jsonschema:"Descriptive name for the hook"`
	Description            string `json:"description,omitempty"     jsonschema:"Description for the hook"`
	Token                  string `json:"token,omitempty"           jsonschema:"Secret token for payload validation" secret:"true"`
	SigningToken           string `json:"signing_token,omitempty"   jsonschema:"Write-only signing token for webhook signature validation" secret:"true"`
	PushEvents             *bool  `json:"push_events,omitempty"             jsonschema:"Trigger on push events"`
	PushEventsBranchFilter string `json:"push_events_branch_filter,omitempty" jsonschema:"Branch filter for push events (wildcard, regex, or branch name)"`
	BranchFilterStrategy   string `json:"branch_filter_strategy,omitempty" jsonschema:"How push_events_branch_filter is read. all_branches ignores it. Defaults to wildcard"`
	CustomWebhookTemplate  string `json:"custom_webhook_template,omitempty" jsonschema:"Custom payload template (JSON) sent instead of the default webhook body"`
	TagPushEvents          *bool  `json:"tag_push_events,omitempty"         jsonschema:"Trigger on tag push events"`
	MergeRequestsEvents    *bool  `json:"merge_requests_events,omitempty"   jsonschema:"Trigger on merge request events"`
	RepositoryUpdateEvents *bool  `json:"repository_update_events,omitempty" jsonschema:"Trigger on repository update events"`
	EnableSSLVerification  *bool  `json:"enable_ssl_verification,omitempty" jsonschema:"Enable SSL verification for the hook URL"`

	CustomHeaders           []HookCustomHeaderInput `json:"custom_headers,omitempty" jsonschema:"Custom HTTP headers sent with every delivery, one key and value each. A hook holds at most 20"`
	URLVariables            []HookURLVariableInput  `json:"url_variables,omitempty" jsonschema:"Values for the {key} placeholders of url, one key and value each, so a secret in the address is stored apart from it. Every placeholder needs one. A hook holds at most 20"`
	LogSuccessfulDeliveries *bool                   `json:"log_successful_deliveries,omitempty" jsonschema:"Record successful deliveries in the hook's recent events. false when omitted. From GitLab 19.7, and an older instance ignores it"`
	LogFailedDeliveries     *bool                   `json:"log_failed_deliveries,omitempty" jsonschema:"Record failed deliveries in the hook's recent events. true when omitted. From GitLab 19.7, and an older instance ignores it"`
}

// AddOutput wraps the added hook.
type AddOutput struct {
	toolutil.HintableOutput
	Hook HookItem `json:"hook"`
}

// EditInput is the input for editing a system hook.
type EditInput struct {
	ID                     int64   `json:"id"                        jsonschema:"System hook ID to edit,required"`
	URL                    string  `json:"url,omitempty"             jsonschema:"Updated hook URL. A change clears the hook's secret token unless the same edit sends token, and clears every custom header" secret:"true"`
	Name                   *string `json:"name,omitempty"            jsonschema:"Updated hook name. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Description            *string `json:"description,omitempty"     jsonschema:"Updated hook description. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Token                  *string `json:"token,omitempty"           jsonschema:"Updated secret token for payload validation. Pass an empty string to remove it. Omit the field to leave it untouched, except that GitLab clears it when url changes, so send it again with a new url if the hook has one (token_present)" secret:"true"`
	SigningToken           string  `json:"signing_token,omitempty"   jsonschema:"Updated write-only signing token for webhook signature validation" secret:"true"`
	PushEvents             *bool   `json:"push_events,omitempty"             jsonschema:"Trigger on push events"`
	PushEventsBranchFilter *string `json:"push_events_branch_filter,omitempty" jsonschema:"Branch filter for push events (wildcard, regex, or branch name). Pass an empty string to remove it. Omit the field to leave it untouched"`
	BranchFilterStrategy   string  `json:"branch_filter_strategy,omitempty" jsonschema:"How push_events_branch_filter is read. all_branches ignores it"`
	CustomWebhookTemplate  *string `json:"custom_webhook_template,omitempty" jsonschema:"Updated custom payload template (JSON) sent instead of the default webhook body. Pass an empty string to remove it. Omit the field to leave it untouched"`
	TagPushEvents          *bool   `json:"tag_push_events,omitempty"         jsonschema:"Trigger on tag push events"`
	MergeRequestsEvents    *bool   `json:"merge_requests_events,omitempty"   jsonschema:"Trigger on merge request events"`
	RepositoryUpdateEvents *bool   `json:"repository_update_events,omitempty" jsonschema:"Trigger on repository update events"`
	EnableSSLVerification  *bool   `json:"enable_ssl_verification,omitempty" jsonschema:"Enable SSL verification for the hook URL"`

	CustomHeaders           []HookCustomHeaderInput `json:"custom_headers,omitempty" jsonschema:"Custom HTTP headers to set, one key and value each. The hook's other headers are kept, and it holds at most 20. An edit that changes the resulting address clears every custom header, so send url first and custom_headers in a second edit. The two together are refused"`
	URLVariables            []HookURLVariableInput  `json:"url_variables,omitempty" jsonschema:"Values to set for the {key} placeholders of the hook URL, one key and value each. The hook's other variables are kept, and it holds at most 20. To change the address or a value it uses on a hook that has variables, first send a url without placeholders, then in a second edit the new url with a url_variables entry for each of its placeholders and the hook's token if it has one, then its custom_headers in a third: a new address clears the token and the headers, and the variables too when they go with it in one edit"`
	LogSuccessfulDeliveries *bool                   `json:"log_successful_deliveries,omitempty" jsonschema:"Record successful deliveries in the hook's recent events. From GitLab 19.7. An older instance ignores it beside other fields, and refuses an edit that sends nothing else"`
	LogFailedDeliveries     *bool                   `json:"log_failed_deliveries,omitempty" jsonschema:"Record failed deliveries in the hook's recent events. From GitLab 19.7. An older instance ignores it beside other fields, and refuses an edit that sends nothing else"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms an edit that points the system hook at another URL, removes its token, or replaces a secret that cannot be read back: its token, its signing token, or a URL variable or custom header it already has. Pass true only after the user approves that. Only required when the call does one of those, or sends a URL, a URL variable or a custom header to a hook that cannot be read. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// EditOutput wraps the edited hook.
type EditOutput struct {
	toolutil.HintableOutput
	Hook HookItem `json:"hook"`
}

// TestInput is the input for testing a system hook.
type TestInput struct {
	ID int64 `json:"id" jsonschema:"System hook ID to test,required"`
}

// TestOutput wraps the test event result.
type TestOutput struct {
	toolutil.HintableOutput
	Event HookEventItem `json:"event"`
}

// DeleteInput is the input for deleting a system hook.
type DeleteInput struct {
	ID int64 `json:"id" jsonschema:"System hook ID to delete,required"`
}

// SetURLVariableInput is the input for creating or updating a system hook URL variable.
type SetURLVariableInput struct {
	ID    int64  `json:"id"    jsonschema:"System hook ID,required"`
	Key   string `json:"key"   jsonschema:"URL variable key name. Letters, then digits if any, and further groups of letters and digits joined by a dot, an underscore or a hyphen,required"`
	Value string `json:"value" jsonschema:"URL variable value, 1 to 2048 characters. A new value for a variable the hook's URL uses is refused here: change it with admin.system_hook_edit as its url_variables field says,required" secret:"true"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms replacing a URL variable the system hook already has, whose current value cannot be read back and may be part of the address it delivers to. Pass true only after the user approves that. Only required when the hook has the key, or cannot be read. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteURLVariableInput is the input for deleting a system hook URL variable.
type DeleteURLVariableInput struct {
	ID  int64  `json:"id"  jsonschema:"System hook ID,required"`
	Key string `json:"key" jsonschema:"URL variable key name to delete,required"`
}

// Helpers.

// capturedItem finishes a handler that answers with one hook, reading the keys
// client-go does not model off the captured answer.
func capturedItem(op string, h *gl.Hook, captured *gitlabclient.ResponseCapture) (HookItem, error) {
	logging, err := toolutil.CapturedHookDeliveryLogging(captured)
	if err != nil {
		return HookItem{}, toolutil.WrapErr(op, err)
	}
	return toItem(h, logging), nil
}

// toItem converts the GitLab API response to the tool output format.
func toItem(h *gl.Hook, logging toolutil.HookDeliveryLogging) HookItem {
	createdAt := ""
	if h.CreatedAt != nil {
		createdAt = h.CreatedAt.Format(time.RFC3339)
	}
	return HookItem{
		ID:                     h.ID,
		URL:                    h.URL,
		Name:                   h.Name,
		Description:            h.Description,
		CreatedAt:              createdAt,
		PushEvents:             h.PushEvents,
		PushEventsBranchFilter: h.PushEventsBranchFilter,
		BranchFilterStrategy:   h.BranchFilterStrategy,
		TagPushEvents:          h.TagPushEvents,
		MergeRequestsEvents:    h.MergeRequestsEvents,
		RepositoryUpdateEvents: h.RepositoryUpdateEvents,
		EnableSSLVerification:  h.EnableSSLVerification,
		URLVariables:           hookURLVariablesToOutput(h.URLVariables),
		CustomHeaders:          hookCustomHeadersToOutput(h.CustomHeaders),
		CustomWebhookTemplate:  h.CustomWebhookTemplate,
		AlertStatus:            h.AlertStatus,
		DisabledUntil:          toolutil.FormatTimePtr(h.DisabledUntil),
		OrganizationID:         h.OrganizationID,
		TokenPresent:           h.TokenPresent,
		SigningTokenPresent:    h.SigningTokenPresent,
		HookDeliveryLogging:    logging,
	}
}

func hookURLVariablesToOutput(variables []gl.HookURLVariable) []HookURLVariable {
	if len(variables) == 0 {
		return nil
	}
	out := make([]HookURLVariable, len(variables))
	for i, variable := range variables {
		out[i] = HookURLVariable{Key: variable.Key}
	}
	return out
}

// hookCustomHeadersToOutput keeps each header's name and drops its value,
// which GitLab masks on the way out and which is secret-bearing.
func hookCustomHeadersToOutput(headers []gl.HookCustomHeader) []HookCustomHeader {
	if len(headers) == 0 {
		return nil
	}
	out := make([]HookCustomHeader, len(headers))
	for i, header := range headers {
		out[i] = HookCustomHeader{Key: header.Key}
	}
	return out
}

type hookOptions struct {
	URL                    string
	Name                   string
	Description            string
	Token                  string
	SigningToken           string
	PushEvents             *bool
	PushEventsBranchFilter string
	BranchFilterStrategy   string
	CustomWebhookTemplate  string
	TagPushEvents          *bool
	MergeRequestsEvents    *bool
	RepositoryUpdateEvents *bool
	EnableSSLVerification  *bool
}

func hookOptionsFromAdd(input AddInput) hookOptions {
	return hookOptions{
		URL:                    input.URL,
		Name:                   input.Name,
		Description:            input.Description,
		Token:                  input.Token,
		SigningToken:           input.SigningToken,
		PushEvents:             input.PushEvents,
		PushEventsBranchFilter: input.PushEventsBranchFilter,
		BranchFilterStrategy:   input.BranchFilterStrategy,
		CustomWebhookTemplate:  input.CustomWebhookTemplate,
		TagPushEvents:          input.TagPushEvents,
		MergeRequestsEvents:    input.MergeRequestsEvents,
		RepositoryUpdateEvents: input.RepositoryUpdateEvents,
		EnableSSLVerification:  input.EnableSSLVerification,
	}
}

func hookOptionsFromEdit(input EditInput) hookOptions {
	return hookOptions{
		URL:                    input.URL,
		SigningToken:           input.SigningToken,
		PushEvents:             input.PushEvents,
		BranchFilterStrategy:   input.BranchFilterStrategy,
		TagPushEvents:          input.TagPushEvents,
		MergeRequestsEvents:    input.MergeRequestsEvents,
		RepositoryUpdateEvents: input.RepositoryUpdateEvents,
		EnableSSLVerification:  input.EnableSSLVerification,
	}
}

func applyHookOptions(input hookOptions, opts *gl.AddHookOptions) {
	if input.URL != "" {
		opts.URL = new(input.URL)
	}
	if input.Name != "" {
		opts.Name = new(input.Name)
	}
	if input.Description != "" {
		opts.Description = new(input.Description)
	}
	if input.Token != "" {
		opts.Token = new(input.Token)
	}
	if input.SigningToken != "" {
		opts.SigningToken = new(input.SigningToken)
	}
	if input.PushEvents != nil {
		opts.PushEvents = input.PushEvents
	}
	if input.PushEventsBranchFilter != "" {
		opts.PushEventsBranchFilter = new(input.PushEventsBranchFilter)
	}
	if input.BranchFilterStrategy != "" {
		opts.BranchFilterStrategy = new(gl.BranchFilterStrategy(input.BranchFilterStrategy))
	}
	if input.CustomWebhookTemplate != "" {
		opts.CustomWebhookTemplate = new(input.CustomWebhookTemplate)
	}
	if input.TagPushEvents != nil {
		opts.TagPushEvents = input.TagPushEvents
	}
	if input.MergeRequestsEvents != nil {
		opts.MergeRequestsEvents = input.MergeRequestsEvents
	}
	if input.RepositoryUpdateEvents != nil {
		opts.RepositoryUpdateEvents = input.RepositoryUpdateEvents
	}
	if input.EnableSSLVerification != nil {
		opts.EnableSSLVerification = input.EnableSSLVerification
	}
}

func hookAddOptions(input AddInput) *gl.AddHookOptions {
	opts := &gl.AddHookOptions{}
	applyHookOptions(hookOptionsFromAdd(input), opts)
	return opts
}

func hookEditOptions(input EditInput) *gl.EditHookOptions {
	addOptions := &gl.AddHookOptions{}
	applyHookOptions(hookOptionsFromEdit(input), addOptions)
	editOptions := gl.EditHookOptions(*addOptions)
	// The settings an edit can remove go through as given, since an empty one
	// is the caller removing it (issue 1306): WebHooks::Hook validates a
	// name's length only, so an empty name is one GitLab stores.
	editOptions.Name = input.Name
	editOptions.Description = input.Description
	editOptions.Token = input.Token
	editOptions.PushEventsBranchFilter = input.PushEventsBranchFilter
	editOptions.CustomWebhookTemplate = input.CustomWebhookTemplate
	return &editOptions
}

// Handlers.

// List retrieves one page of the instance's system hooks.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	hooks, resp, err := client.GL().SystemHooks.ListHooks(gl.WithContext(ctx), toolutil.PaginationRequestOption(input.PaginationInput))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("system_hook_list", err, http.StatusForbidden,
			"requires administrator access; system hooks are instance-wide and only available on self-managed instances")
	}
	logging, err := toolutil.CapturedHooksDeliveryLogging(captured, len(hooks))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("system_hook_list", err)
	}
	items := make([]HookItem, 0, len(hooks))
	for i, h := range hooks {
		items = append(items, toItem(h, logging[i]))
	}
	return ListOutput{Hooks: items, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// Get retrieves a single system hook.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (GetOutput, error) {
	if input.ID <= 0 {
		return GetOutput{}, toolutil.ErrRequiredInt64("system_hook_get", "id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	hook, _, err := client.GL().SystemHooks.GetHook(input.ID, gl.WithContext(ctx))
	if err != nil {
		return GetOutput{}, toolutil.WrapErrWithStatusHint("system_hook_get", err, http.StatusNotFound,
			"verify hook_id with admin.system_hook_list; admin-only on self-managed instances")
	}
	item, err := capturedItem("system_hook_get", hook, captured)
	if err != nil {
		return GetOutput{}, err
	}
	return GetOutput{Hook: item}, nil
}

// Add creates a new system hook.
func Add(ctx context.Context, client *gitlabclient.Client, input AddInput) (AddOutput, error) {
	if input.URL == "" {
		return AddOutput{}, toolutil.ErrRequiredString("system_hook_add", "url")
	}
	if _, err := readHookKeys("system_hook_add", input.CustomHeaders, input.URLVariables); err != nil {
		return AddOutput{}, err
	}
	opts := hookAddOptions(input)

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	hook, _, err := client.GL().SystemHooks.AddHook(opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(hookUnmodeled(input.CustomHeaders, input.URLVariables, input.LogSuccessfulDeliveries, input.LogFailedDeliveries)))
	if err != nil {
		return AddOutput{}, toolutil.WrapErrWithStatusHint("system_hook_add", err, http.StatusBadRequest,
			"requires administrator; url must be HTTP(S) and reachable from the instance; token is shared secret for X-Gitlab-Token header; enable specific event flags (push_events, tag_push_events, merge_requests_events, etc.)")
	}
	item, err := capturedItem("system_hook_add", hook, captured)
	if err != nil {
		return AddOutput{}, err
	}
	return AddOutput{Hook: item}, nil
}

// Edit updates an existing system hook. An edit that redirects the hook,
// removes its token or replaces a secret of its own is confirmed first, as
// [confirmHookChange] describes.
//
// Custom headers beside a URL are refused: GitLab clears every custom header
// of a hook whose address changes, the ones of the same request included
// (WebHooks::Hook#reset_custom_headers), and answers 200, so the headers
// would be lost without a word.
func Edit(ctx context.Context, client *gitlabclient.Client, input EditInput) (EditOutput, error) {
	if input.ID <= 0 {
		return EditOutput{}, toolutil.ErrRequiredInt64("system_hook_edit", "id")
	}
	keys, err := readHookKeys("system_hook_edit", input.CustomHeaders, input.URLVariables)
	if err != nil {
		return EditOutput{}, err
	}
	if input.URL != "" && len(keys.headers) > 0 {
		return EditOutput{}, errors.New("system_hook_edit: custom_headers cannot be sent with url, since GitLab clears every custom header when the address changes: send the url first, then custom_headers in a second edit, or leave url out if it does not change")
	}
	edit := toolutil.HookEdit{
		URL: input.URL, SigningToken: input.SigningToken != "",
		URLVariableKeys: keys.variables, CustomHeaderKeys: keys.headers,
	}.WithToken(input.Token)
	err = confirmHookChange(ctx, client, "system_hook_edit", input.ID, edit)
	if err != nil {
		return EditOutput{}, err
	}
	opts := hookEditOptions(input)

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	hook, _, err := client.GL().SystemHooks.EditHook(input.ID, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(hookUnmodeled(input.CustomHeaders, input.URLVariables, input.LogSuccessfulDeliveries, input.LogFailedDeliveries)))
	if err != nil {
		return EditOutput{}, toolutil.WrapErrWithStatusHint("system_hook_edit", err, http.StatusNotFound,
			"verify hook_id with admin.system_hook_list; admin-only on self-managed instances; unset fields keep current values")
	}
	item, err := capturedItem("system_hook_edit", hook, captured)
	if err != nil {
		return EditOutput{}, err
	}
	return EditOutput{Hook: item}, nil
}

// Test triggers a test event for a system hook.
func Test(ctx context.Context, client *gitlabclient.Client, input TestInput) (TestOutput, error) {
	if input.ID <= 0 {
		return TestOutput{}, toolutil.ErrRequiredInt64("system_hook_test", "id")
	}
	event, _, err := client.GL().SystemHooks.TestHook(input.ID, gl.WithContext(ctx))
	if err != nil {
		return TestOutput{}, toolutil.WrapErrWithStatusHint("system_hook_test", err, http.StatusNotFound,
			"verify hook_id with admin.system_hook_list; test triggers a sample push event. Verify the receiving endpoint is reachable")
	}
	return TestOutput{Event: HookEventItem{
		EventName:  event.EventName,
		Name:       event.Name,
		Path:       event.Path,
		ProjectID:  event.ProjectID,
		OwnerName:  event.OwnerName,
		OwnerEmail: event.OwnerEmail,
	}}, nil
}

// Delete removes a system hook.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.ID <= 0 {
		return toolutil.ErrRequiredInt64("system_hook_delete", "id")
	}
	_, err := client.GL().SystemHooks.DeleteHook(input.ID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("system_hook_delete", err, http.StatusForbidden,
			"requires administrator access; deletion is irreversible. Verify hook_id with admin.system_hook_list before deleting")
	}
	return nil
}

// SetURLVariable creates or updates a URL variable for a system hook.
// Replacing a variable the hook already has is confirmed first, as
// [confirmHookChange] describes.
func SetURLVariable(ctx context.Context, client *gitlabclient.Client, input SetURLVariableInput) error {
	if input.ID <= 0 {
		return toolutil.ErrRequiredInt64("system_hook_set_url_variable", "id")
	}
	if input.Key == "" {
		return toolutil.ErrRequiredString("system_hook_set_url_variable", "key")
	}
	if err := toolutil.RejectTraversalArg("system_hook_set_url_variable", "key", input.Key); err != nil {
		return err
	}
	if input.Value == "" {
		return toolutil.ErrRequiredString("system_hook_set_url_variable", "value")
	}
	if err := confirmHookChange(ctx, client, "system_hook_set_url_variable", input.ID,
		toolutil.HookEdit{URLVariableKeys: []string{input.Key}}); err != nil {
		return err
	}
	opts := &gl.SetHookURLVariableOptions{Value: &input.Value}
	// client-go places the key into the path as given, so it is escaped here
	// as the one segment the route gives it.
	_, err := client.GL().SystemHooks.SetHookURLVariable(input.ID, toolutil.EscapePathSegment(input.Key), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
			return toolutil.WrapErrWithHint("system_hook_set_url_variable", err,
				"a key starts with a letter and holds letters, digits after them, and dots, underscores or hyphens between groups; a value is 1 to 2048 characters. "+
					"GitLab also refuses a new value for a variable its URL uses: send admin.system_hook_edit with a url without placeholders, then a second admin.system_hook_edit with the url, a url_variables entry for each placeholder and its token if the hook has one, then a third with its custom_headers, since a new address clears the token and the headers")
		}
		return toolutil.WrapErrWithStatusHint("system_hook_set_url_variable", err, http.StatusNotFound,
			"verify hook_id with admin.system_hook_list; URL variable keys are case-sensitive and referenced by placeholders in the hook URL")
	}
	return nil
}

// DeleteURLVariable deletes a URL variable from a system hook.
func DeleteURLVariable(ctx context.Context, client *gitlabclient.Client, input DeleteURLVariableInput) error {
	if input.ID <= 0 {
		return toolutil.ErrRequiredInt64("system_hook_delete_url_variable", "id")
	}
	if input.Key == "" {
		return toolutil.ErrRequiredString("system_hook_delete_url_variable", "key")
	}
	if err := toolutil.RejectTraversalArg("system_hook_delete_url_variable", "key", input.Key); err != nil {
		return err
	}
	// The key is escaped as SetURLVariable escapes it.
	_, err := client.GL().SystemHooks.DeleteHookURLVariable(input.ID, toolutil.EscapePathSegment(input.Key), gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("system_hook_delete_url_variable", err, http.StatusNotFound,
			"variable key not currently set on this hook, or hook not found; use admin.system_hook_get to inspect configured URL variables")
	}
	return nil
}

// Markdown formatters.
