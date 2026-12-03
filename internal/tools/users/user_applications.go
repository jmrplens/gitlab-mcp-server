// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package users

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the OAuth applications the caller owns
// (lib/api/user_applications.rb, GitLab 19.0). admin.application_* manage the
// instance's applications through /applications; client-go models those and
// none of these, so each handler builds its request here.
const (
	userApplicationsPath       = "user/applications"
	userApplicationPathFormat  = "user/applications/%d"
	opUserApplicationList      = "user_application_list"
	opUserApplicationGet       = "user_application_get"
	opUserApplicationCreate    = "user_application_create"
	opUserApplicationUpdate    = "user_application_update"
	opUserApplicationDelete    = "user_application_delete"
	userApplicationNotFound    = "verify id with user.application_list; it is the application's numeric id, not its application_id (the OAuth client ID), and only applications you own are found"
	userApplicationInvalidHint = "redirect_uri must be an absolute URL (several go one per line), and scopes a space-separated list of scopes GitLab knows, such as api read_user openid"
)

// UserApplicationOutput is an OAuth application the caller owns, as
// API::Entities::Application sends it, with the secret and the warnings
// API::Entities::ApplicationWithSecret adds on the create.
type UserApplicationOutput struct {
	toolutil.HintableOutput
	ID              int64                               `json:"id"`
	ApplicationID   string                              `json:"application_id"`
	ApplicationName string                              `json:"application_name"`
	CallbackURL     string                              `json:"callback_url"`
	Confidential    bool                                `json:"confidential"`
	Scopes          []string                            `json:"scopes,omitempty"`
	GranularScopes  []toolutil.TokenGranularScopeOutput `json:"granular_scopes,omitempty"`
	Secret          string                              `json:"secret,omitempty"`
	Warnings        []string                            `json:"warnings,omitempty"`
}

// UserApplicationListInput is the page of the caller's applications to list.
type UserApplicationListInput struct {
	toolutil.PaginationInput
}

// UserApplicationListOutput is one page of the caller's applications.
type UserApplicationListOutput struct {
	toolutil.HintableOutput
	Applications []UserApplicationOutput   `json:"applications"`
	Pagination   toolutil.PaginationOutput `json:"pagination"`
}

// UserApplicationIDInput names one of the caller's applications.
type UserApplicationIDInput struct {
	ID int64 `json:"id" jsonschema:"ID of the application, which differs from its application_id (the OAuth client ID),required"`
}

// UserApplicationCreateInput holds every param POST /user/applications
// declares.
type UserApplicationCreateInput struct {
	Name         string `json:"name"                   jsonschema:"Name of the application,required"`
	RedirectURI  string `json:"redirect_uri"           jsonschema:"Redirect URI of the application, an absolute URL such as https://example.com/callback. Several are written one per line, separated by a newline,required"`
	Scopes       string `json:"scopes"                 jsonschema:"Scopes available to the application, separated by spaces, such as api read_user,required"`
	Confidential *bool  `json:"confidential,omitempty" jsonschema:"If true (the default), the application can store its client secret securely. Set false for a native mobile app or a single-page app, which cannot keep it"`
}

// UserApplicationUpdateInput holds every param PUT /user/applications/:id
// declares. A field left out keeps its value.
type UserApplicationUpdateInput struct {
	ID     int64   `json:"id"               jsonschema:"ID of the application, which differs from its application_id (the OAuth client ID),required"`
	Name   *string `json:"name,omitempty"   jsonschema:"New name of the application"`
	Scopes *string `json:"scopes,omitempty" jsonschema:"New scopes of the application, separated by spaces, replacing the ones it had"`
}

// userApplicationCreateBody is the JSON body of the create.
type userApplicationCreateBody struct {
	Name         string `json:"name"`
	RedirectURI  string `json:"redirect_uri"`
	Scopes       string `json:"scopes"`
	Confidential *bool  `json:"confidential,omitempty"`
}

// userApplicationUpdateBody is the JSON body of the update.
type userApplicationUpdateBody struct {
	Name   *string `json:"name,omitempty"`
	Scopes *string `json:"scopes,omitempty"`
}

// UserApplicationList lists the OAuth applications the caller owns (GET
// /user/applications), which GitLab pages.
func UserApplicationList(ctx context.Context, client *gitlabclient.Client, input UserApplicationListInput) (UserApplicationListOutput, error) {
	if err := ctx.Err(); err != nil {
		return UserApplicationListOutput{}, err
	}
	var query gl.ListOptions
	toolutil.ApplyListOptions(&query, input.PaginationInput, toolutil.KeysetPaginationInput{})
	var apps []UserApplicationOutput
	resp, err := accountGet(ctx, client, userApplicationsPath, &query, &apps)
	if err != nil {
		return UserApplicationListOutput{}, toolutil.WrapErr(opUserApplicationList, err)
	}
	if apps == nil {
		apps = []UserApplicationOutput{}
	}
	return UserApplicationListOutput{Applications: apps, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// UserApplicationGet reads one OAuth application the caller owns (GET
// /user/applications/:id).
func UserApplicationGet(ctx context.Context, client *gitlabclient.Client, input UserApplicationIDInput) (UserApplicationOutput, error) {
	if err := ctx.Err(); err != nil {
		return UserApplicationOutput{}, err
	}
	if input.ID <= 0 {
		return UserApplicationOutput{}, toolutil.ErrRequiredInt64(opUserApplicationGet, "id")
	}
	var out UserApplicationOutput
	if _, err := accountGet(ctx, client, fmt.Sprintf(userApplicationPathFormat, input.ID), nil, &out); err != nil {
		return UserApplicationOutput{}, toolutil.WrapErrWithStatusHint(opUserApplicationGet, err, http.StatusNotFound, userApplicationNotFound)
	}
	return out, nil
}

// UserApplicationCreate creates an OAuth application owned by the caller
// (POST /user/applications). The answer carries the client secret, which
// GitLab shows this once.
func UserApplicationCreate(ctx context.Context, client *gitlabclient.Client, input UserApplicationCreateInput) (UserApplicationOutput, error) {
	if err := ctx.Err(); err != nil {
		return UserApplicationOutput{}, err
	}
	for field, value := range map[string]string{"name": input.Name, "redirect_uri": input.RedirectURI, "scopes": input.Scopes} {
		if strings.TrimSpace(value) == "" {
			return UserApplicationOutput{}, toolutil.WrapErrWithMessage(opUserApplicationCreate, toolutil.ErrFieldRequired(field))
		}
	}
	body := userApplicationCreateBody(input)
	var out UserApplicationOutput
	if _, err := accountPost(ctx, client, userApplicationsPath, body, &out); err != nil {
		return UserApplicationOutput{}, toolutil.WrapErrWithStatusHint(opUserApplicationCreate, err, http.StatusBadRequest, userApplicationInvalidHint)
	}
	return out, nil
}

// UserApplicationUpdate renames an OAuth application the caller owns or
// changes its scopes (PUT /user/applications/:id).
func UserApplicationUpdate(ctx context.Context, client *gitlabclient.Client, input UserApplicationUpdateInput) (UserApplicationOutput, error) {
	if err := ctx.Err(); err != nil {
		return UserApplicationOutput{}, err
	}
	if input.ID <= 0 {
		return UserApplicationOutput{}, toolutil.ErrRequiredInt64(opUserApplicationUpdate, "id")
	}
	if input.Name == nil && input.Scopes == nil {
		return UserApplicationOutput{}, toolutil.WrapErrWithMessage(opUserApplicationUpdate,
			errors.New("nothing to update: give name, scopes or both"))
	}
	body := userApplicationUpdateBody{Name: input.Name, Scopes: input.Scopes}
	var out UserApplicationOutput
	if _, err := accountPut(ctx, client, fmt.Sprintf(userApplicationPathFormat, input.ID), body, &out); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return UserApplicationOutput{}, toolutil.WrapErrWithHint(opUserApplicationUpdate, err, userApplicationInvalidHint)
		}
		return UserApplicationOutput{}, toolutil.WrapErrWithStatusHint(opUserApplicationUpdate, err, http.StatusNotFound, userApplicationNotFound)
	}
	return out, nil
}

// UserApplicationDelete deletes an OAuth application the caller owns (DELETE
// /user/applications/:id), which revokes every token issued through it.
func UserApplicationDelete(ctx context.Context, client *gitlabclient.Client, input UserApplicationIDInput) (toolutil.DeleteOutput, error) {
	if err := ctx.Err(); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	if input.ID <= 0 {
		return toolutil.DeleteOutput{}, toolutil.ErrRequiredInt64(opUserApplicationDelete, "id")
	}
	if _, err := accountDelete(ctx, client, fmt.Sprintf(userApplicationPathFormat, input.ID), nil, nil); err != nil {
		return toolutil.DeleteOutput{}, toolutil.WrapErrWithStatusHint(opUserApplicationDelete, err, http.StatusNotFound, userApplicationNotFound)
	}
	_, out, _ := toolutil.DeleteResult(fmt.Sprintf("OAuth application %d", input.ID))
	return out, nil
}

// FormatUserApplicationMarkdownString renders one of the caller's OAuth
// applications as a card, its secret flagged to be stored when the create
// answered one.
func FormatUserApplicationMarkdownString(o UserApplicationOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "OAuth Application: "+o.ApplicationName)
	card.Int("ID", o.ID)
	card.Code("Application ID", o.ApplicationID)
	card.Field("Callback URL", o.CallbackURL)
	card.Bool("Confidential", o.Confidential)
	card.Field("Scopes", strings.Join(o.Scopes, ", "))
	card.Secret("Secret", o.Secret)
	if len(o.Warnings) > 0 {
		table := card.Table("Warnings", "Message")
		for _, warning := range o.Warnings {
			table.Row(toolutil.EscapeMdTableCell(warning))
		}
	}
	card.End(toolutil.HintAction(actionUserApplicationList, "list your OAuth applications"))
	return b.String()
}

// FormatUserApplicationListMarkdownString renders a page of the caller's
// OAuth applications.
func FormatUserApplicationListMarkdownString(o UserApplicationListOutput) string {
	if len(o.Applications) == 0 {
		return toolutil.EmptyMessage("OAuth applications")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Your OAuth Applications", len(o.Applications), o.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Application ID", "Callback URL", "Confidential", "Scopes"))
	for _, a := range o.Applications {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(a.ID, 10),
			toolutil.EscapeMdTableCell(a.ApplicationName),
			toolutil.MdCodeSpanCell(a.ApplicationID),
			toolutil.EscapeMdTableCell(a.CallbackURL),
			toolutil.BoolEmoji(a.Confidential),
			toolutil.EscapeMdTableCell(strings.Join(a.Scopes, ", ")),
		))
	}
	toolutil.WriteListFooter(&b, o.Pagination, false,
		toolutil.HintAction(actionUserApplicationGet, "read one application"))
	return b.String()
}
