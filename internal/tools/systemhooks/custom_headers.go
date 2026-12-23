// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// custom_headers.go sets and deletes the custom headers a system hook sends
// with every delivery, through the routes GitLab mounts beside the URL
// variables (lib/api/hooks/custom_headers.rb). client-go models them for the
// webhooks of a project and of a group only, so both requests are built here
// through NewRequest.

package systemhooks

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// customHeaderPath is the route of one custom header of a system hook, with
// the hook's ID and the escaped header name in their segments.
const customHeaderPath = "hooks/%d/custom_headers/%s"

// The operations the custom header actions wrap their errors with.
const (
	opSetCustomHeader    = "system_hook_set_custom_header"
	opDeleteCustomHeader = "system_hook_delete_custom_header"
)

// The hints of a refused custom header request. GitLab answers 404 for a
// hook it does not find and, on a delete, for a header the hook does not
// send, and 422 for a name or value it does not accept.
const (
	hintCustomHeaderNotFound = "verify id with admin.system_hook_list, and the header name with admin.system_hook_get, which lists the names of the hook's custom headers"
	hintCustomHeaderInvalid  = "GitLab refused the header's name or value. A name is at most 255 characters"
)

// SetCustomHeaderInput names the header to set on a system hook and its
// value.
type SetCustomHeaderInput struct {
	ID    int64  `json:"id"    jsonschema:"System hook ID,required"`
	Key   string `json:"key"   jsonschema:"Name of the HTTP header, such as Authorization or X-Api-Key. Letters, then digits if any, and further groups of letters and digits joined by a dot, an underscore or a hyphen, at most 255 characters,required"`
	Value string `json:"value" jsonschema:"Value of the header, which GitLab stores and never returns. One line of at most 2048 characters, with no space at either end and no encoded newline,required" secret:"true"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms replacing a custom header the system hook already has, whose current value cannot be read back. Pass true only after the user approves that. Only required when the hook has the header, or cannot be read. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteCustomHeaderInput names the header to delete from a system hook.
type DeleteCustomHeaderInput struct {
	ID  int64  `json:"id"  jsonschema:"System hook ID,required"`
	Key string `json:"key" jsonschema:"Name of the HTTP header to delete,required"`
}

// customHeaderBody is the body of the header's update.
type customHeaderBody struct {
	Value string `json:"value"`
}

// SetCustomHeader sets a custom header on a system hook, through PUT
// /hooks/:hook_id/custom_headers/:key. Replacing a header the hook already
// has is confirmed first, as [confirmHookChange] describes, because its value
// cannot be read back.
func SetCustomHeader(ctx context.Context, client *gitlabclient.Client, input SetCustomHeaderInput) error {
	if err := requireCustomHeader(ctx, opSetCustomHeader, input.ID, input.Key); err != nil {
		return err
	}
	if input.Value == "" {
		return toolutil.ErrRequiredString(opSetCustomHeader, "value")
	}
	if err := confirmHookChange(ctx, client, opSetCustomHeader, input.ID,
		toolutil.HookEdit{CustomHeaderKeys: []string{input.Key}}); err != nil {
		return err
	}
	path := fmt.Sprintf(customHeaderPath, input.ID, toolutil.EscapePathSegment(input.Key))
	req, err := client.GL().NewRequest(http.MethodPut, path, customHeaderBody{Value: input.Value}, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(opSetCustomHeader, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return customHeaderRefusal(opSetCustomHeader, err)
	}
	return nil
}

// DeleteCustomHeader deletes a custom header from a system hook, through
// DELETE /hooks/:hook_id/custom_headers/:key.
func DeleteCustomHeader(ctx context.Context, client *gitlabclient.Client, input DeleteCustomHeaderInput) error {
	if err := requireCustomHeader(ctx, opDeleteCustomHeader, input.ID, input.Key); err != nil {
		return err
	}
	path := fmt.Sprintf(customHeaderPath, input.ID, toolutil.EscapePathSegment(input.Key))
	req, err := client.GL().NewRequest(http.MethodDelete, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(opDeleteCustomHeader, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return customHeaderRefusal(opDeleteCustomHeader, err)
	}
	return nil
}

// requireCustomHeader refuses, before any request, a call that has ended or
// names no hook or no header, and a header name that would leave its path
// segment.
func requireCustomHeader(ctx context.Context, op string, id int64, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if id <= 0 {
		return toolutil.ErrRequiredInt64(op, "id")
	}
	if strings.TrimSpace(key) == "" {
		return toolutil.ErrRequiredString(op, "key")
	}
	return toolutil.RejectTraversalArg(op, "key", key)
}

// customHeaderRefusal wraps what GitLab refused a custom header request with,
// adding the way out its status names.
func customHeaderRefusal(op string, err error) error {
	if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
		return toolutil.WrapErrWithHint(op, err, hintCustomHeaderInvalid)
	}
	return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, hintCustomHeaderNotFound)
}
