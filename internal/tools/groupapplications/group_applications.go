// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupapplications

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The operations each error is wrapped with, and the params they name.
const (
	opList          = "group_application_list"
	opGet           = "group_application_get"
	opCreate        = "group_application_create"
	opUpdate        = "group_application_update"
	opDelete        = "group_application_delete"
	paramGroupID    = "group_id"
	paramAppID      = "application_id"
	hintApplication = "verify group_id with group.get and application_id (the numeric id, not the OAuth client application_id string) with group.application_list; GitLab serves a group's applications from 19.6 on"
	hintCreate      = "name, redirect_uri (an absolute URL, several written one per line) and scopes (space-separated, such as api read_user) are required"
	hintOwnerRole   = "managing a group's applications requires the Owner role in the group"
)

// refusedErr wraps what GitLab refused an application request with: the Owner
// role when its answer leaves a missing permission open, the identifiers when
// it found no such group or application, and GitLab's own message alone
// otherwise, which for an update is the field it refused.
func refusedErr(operation string, err error) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(operation, err, hintOwnerRole)
	}
	return toolutil.WrapErrWithStatusHint(operation, err, http.StatusNotFound, hintApplication)
}

// wrapCreateErr names the fields for a create GitLab refused as invalid and
// the Owner role for one it refused as a missing permission.
func wrapCreateErr(err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(opCreate, err, hintCreate)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(opCreate, err, hintOwnerRole)
	default:
		return toolutil.WrapErrWithMessage(opCreate, err)
	}
}

// Output is one OAuth application a group owns. Secret is set only on the
// answer of a create, the one time GitLab shows it.
type Output struct {
	toolutil.HintableOutput
	ID              int64    `json:"id"`
	ApplicationID   string   `json:"application_id"`
	ApplicationName string   `json:"application_name"`
	CallbackURL     string   `json:"callback_url"`
	Confidential    bool     `json:"confidential"`
	Scopes          []string `json:"scopes,omitempty"`
	Secret          string   `json:"secret,omitempty"`
}

// ListOutput is one page of a group's applications.
type ListOutput struct {
	toolutil.HintableOutput
	Applications []Output                  `json:"applications"`
	Pagination   toolutil.PaginationOutput `json:"pagination"`
}

// ListInput names the group whose applications are listed.
type ListInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	toolutil.PaginationInput
}

// GetInput names one application of a group.
type GetInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id"       jsonschema:"Group ID or URL-encoded path,required"`
	ApplicationID int64                `json:"application_id" jsonschema:"Numeric ID of the application, the id group.application_list answers, not its OAuth client application_id,required"`
}

// CreateInput is an application to create in a group.
type CreateInput struct {
	GroupID      toolutil.StringOrInt `json:"group_id"               jsonschema:"Group ID or URL-encoded path,required"`
	Name         string               `json:"name"                   jsonschema:"Application name,required"`
	RedirectURI  string               `json:"redirect_uri"           jsonschema:"OAuth2 redirect URI, an absolute URL such as https://example.com/callback. Several are written one per line, separated by a newline,required"`
	Scopes       string               `json:"scopes"                 jsonschema:"Space-separated list of scopes, such as api read_user,required"`
	Confidential *bool                `json:"confidential,omitempty" jsonschema:"Whether the application can keep its secret confidential, true by default"`
}

// UpdateInput renames or rescopes an application of a group.
type UpdateInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id"         jsonschema:"Group ID or URL-encoded path,required"`
	ApplicationID int64                `json:"application_id"   jsonschema:"Numeric ID of the application, as group.application_list answers it,required"`
	Name          string               `json:"name,omitempty"   jsonschema:"New application name"`
	Scopes        string               `json:"scopes,omitempty" jsonschema:"New space-separated list of scopes, which replaces the current ones"`
}

// List lists the OAuth applications a group owns, through GET
// /groups/:id/applications.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := requireGroup(ctx, opList, input.GroupID); err != nil {
		return ListOutput{}, err
	}
	opts := &gl.ListGroupApplicationsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	apps, resp, err := client.GL().GroupApplications.ListGroupApplications(input.GroupID.String(), opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, refusedErr(opList, err)
	}
	out := ListOutput{Applications: make([]Output, 0, len(apps)), Pagination: toolutil.PaginationFromResponse(resp)}
	for _, app := range apps {
		out.Applications = append(out.Applications, toOutput(app))
	}
	return out, nil
}

// Get reads one OAuth application of a group, through GET
// /groups/:id/applications/:application_id.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := requireApplication(ctx, opGet, input.GroupID, input.ApplicationID); err != nil {
		return Output{}, err
	}
	app, _, err := client.GL().GroupApplications.GetGroupApplication(input.GroupID.String(), input.ApplicationID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, refusedErr(opGet, err)
	}
	return toOutput(app), nil
}

// Create creates an OAuth application a group owns, through POST
// /groups/:id/applications. The answer carries the application's secret,
// the one time GitLab shows it.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := requireGroup(ctx, opCreate, input.GroupID); err != nil {
		return Output{}, err
	}
	// A slice, not a map, so a call missing several fields always names the
	// same one: the first in this order.
	for _, required := range []struct{ field, value string }{
		{"name", input.Name},
		{"redirect_uri", input.RedirectURI},
		{"scopes", input.Scopes},
	} {
		if strings.TrimSpace(required.value) == "" {
			return Output{}, toolutil.ErrRequiredString(opCreate, required.field)
		}
	}
	opts := &gl.CreateGroupApplicationOptions{
		Name:         new(input.Name),
		RedirectURI:  new(input.RedirectURI),
		Scopes:       new(input.Scopes),
		Confidential: input.Confidential,
	}
	app, _, err := client.GL().GroupApplications.CreateGroupApplication(input.GroupID.String(), opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, wrapCreateErr(err)
	}
	out := toOutput(app)
	out.Secret = app.Secret
	return out, nil
}

// Update renames or rescopes an OAuth application of a group, through PUT
// /groups/:id/applications/:application_id.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if err := requireApplication(ctx, opUpdate, input.GroupID, input.ApplicationID); err != nil {
		return Output{}, err
	}
	if strings.TrimSpace(input.Name) == "" && strings.TrimSpace(input.Scopes) == "" {
		return Output{}, fmt.Errorf("%s: provide at least one of name or scopes", opUpdate)
	}
	opts := &gl.UpdateGroupApplicationOptions{}
	if strings.TrimSpace(input.Name) != "" {
		opts.Name = new(input.Name)
	}
	if strings.TrimSpace(input.Scopes) != "" {
		opts.Scopes = new(input.Scopes)
	}
	app, _, err := client.GL().GroupApplications.UpdateGroupApplication(input.GroupID.String(), input.ApplicationID, opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, refusedErr(opUpdate, err)
	}
	return toOutput(app), nil
}

// Delete deletes an OAuth application of a group, through DELETE
// /groups/:id/applications/:application_id. Every token it issued stops
// working.
func Delete(ctx context.Context, client *gitlabclient.Client, input GetInput) error {
	if err := requireApplication(ctx, opDelete, input.GroupID, input.ApplicationID); err != nil {
		return err
	}
	if _, err := client.GL().GroupApplications.DeleteGroupApplication(input.GroupID.String(), input.ApplicationID, gl.WithContext(ctx)); err != nil {
		return refusedErr(opDelete, err)
	}
	return nil
}

// requireGroup refuses, before any request, a call that has ended or names
// no group.
func requireGroup(ctx context.Context, op string, groupID toolutil.StringOrInt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if groupID.String() == "" {
		return toolutil.ErrRequiredString(op, paramGroupID)
	}
	return nil
}

// requireApplication is requireGroup for an action that names an
// application as well.
func requireApplication(ctx context.Context, op string, groupID toolutil.StringOrInt, applicationID int64) error {
	if err := requireGroup(ctx, op, groupID); err != nil {
		return err
	}
	if applicationID <= 0 {
		return toolutil.ErrRequiredInt64(op, paramAppID)
	}
	return nil
}

// toOutput converts an application without its secret, which only the
// create publishes.
func toOutput(app *gl.Application) Output {
	return Output{
		ID:              app.ID,
		ApplicationID:   app.ApplicationID,
		ApplicationName: app.ApplicationName,
		CallbackURL:     app.CallbackURL,
		Confidential:    app.Confidential,
		Scopes:          app.Scopes,
	}
}
