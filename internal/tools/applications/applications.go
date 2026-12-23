// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package applications

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/tokengrantdata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ---------------------------------------------------------------------------
// List
// ---------------------------------------------------------------------------.

// ListInput is the input for listing applications. It mirrors
// gl.ListApplicationsOptions, which embeds gl.ListOptions, exposing its offset
// pagination alone: its keyset fields are not offered, since GitLab pages this
// list by offset, and neither are order_by and sort, which the route does not
// declare (issue 1670).
type ListInput struct {
	toolutil.PaginationInput
}

// ApplicationItem represents a single application.
type ApplicationItem struct {
	ID              int64    `json:"id"`
	ApplicationID   string   `json:"application_id"`
	ApplicationName string   `json:"application_name"`
	Secret          string   `json:"secret"`
	CallbackURL     string   `json:"callback_url"`
	Confidential    bool     `json:"confidential"`
	Scopes          []string `json:"scopes,omitempty"`
	// GranularScopes and Warnings are what POST /applications adds from 19.6
	// that client-go's Application does not model, read from the captured
	// response (ADR-0021): the granular scopes the application declares,
	// while the granular_oauth_tokens feature flag is on for the caller, and
	// the warnings GitLab raised about them. No other route sends either.
	GranularScopes []toolutil.TokenGranularScopeOutput `json:"granular_scopes,omitempty"`
	Warnings       []string                            `json:"warnings,omitempty"`
}

// createdExtra is what the create answer carries beside client-go's decode.
type createdExtra struct {
	GranularScopes []toolutil.TokenGranularScopeOutput `json:"granular_scopes"`
	Warnings       []string                            `json:"warnings"`
}

// ListOutput is the output for listing applications.
type ListOutput struct {
	toolutil.HintableOutput
	Applications []ApplicationItem         `json:"applications"`
	Pagination   toolutil.PaginationOutput `json:"pagination"`
}

// List retrieves all applications (admin).
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	opts := &gl.ListApplicationsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	apps, resp, err := client.GL().Applications.ListApplications(opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("list_applications", err, http.StatusForbidden, "requires administrator access")
	}

	items := make([]ApplicationItem, 0, len(apps))
	for _, a := range apps {
		items = append(items, toItem(a))
	}

	return ListOutput{
		Applications: items,
		Pagination:   toolutil.PaginationFromResponse(resp),
	}, nil
}

// ---------------------------------------------------------------------------
// Create
// ---------------------------------------------------------------------------.

// CreateInput is the input for creating an application.
type CreateInput struct {
	Name         string `json:"name" jsonschema:"Application name,required"`
	RedirectURI  string `json:"redirect_uri" jsonschema:"OAuth2 redirect URI, an absolute URL such as https://example.com/callback. Several are written one per line, separated by a newline,required"`
	Scopes       string `json:"scopes" jsonschema:"Space-separated list of scopes,required"`
	Confidential *bool  `json:"confidential,omitempty" jsonschema:"Whether application is confidential"`

	GranularScopes []tokengrantdata.GranularScopeInput `json:"granular_scopes,omitempty" jsonschema:"Fine-grained permissions to declare on the application, at most 20 projects and groups in all. An empty array declares an empty set, and leaving it out declares none. Needs the granular_oauth_tokens feature flag. GitLab reads it from 19.6, and an older instance ignores it"`
}

// AccessValues are the access values an instance application can declare: it
// belongs to no user, so GitLab refuses personal_projects on it
// (Authz::GranularScope's instance boundary rule).
var AccessValues = slices.DeleteFunc(slices.Clone(tokengrantdata.AccessValues), func(access string) bool {
	return access == string(gl.GranularScopeAccessPersonalProjects)
})

// granularScopesHint explains the 404 the create answers a set with.
const granularScopesHint = "GitLab answers 404 to granular_scopes when the granular_oauth_tokens feature flag is off for you, and for a project or group in it you cannot see; leave granular_scopes out to send classic scopes alone"

// validateGranularScopes refuses, before anything is sent, a set GitLab would
// refuse or read otherwise than the caller wrote it.
func validateGranularScopes(scopes []tokengrantdata.GranularScopeInput) error {
	if err := tokengrantdata.ValidateScopes(scopes); err != nil {
		return err
	}
	for i, scope := range scopes {
		if !slices.Contains(AccessValues, scope.Access) {
			return fmt.Errorf("granular_scopes[%d].access %s is refused on an instance application, which belongs to no user: send one of %s", i, scope.Access, strings.Join(AccessValues, ", "))
		}
	}
	return nil
}

// CreateOutput is the output for creating an application.
type CreateOutput struct {
	toolutil.HintableOutput
	ApplicationItem
}

// Create creates a new OAuth2 application (admin).
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (CreateOutput, error) {
	if err := validateGranularScopes(input.GranularScopes); err != nil {
		return CreateOutput{}, fmt.Errorf("create_application: %w", err)
	}
	opts := &gl.CreateApplicationOptions{
		Name:         new(input.Name),
		RedirectURI:  new(input.RedirectURI),
		Scopes:       new(input.Scopes),
		Confidential: input.Confidential,
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	app, _, err := client.GL().Applications.CreateApplication(opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"granular_scopes": input.GranularScopes}))
	if err != nil {
		if input.GranularScopes != nil && toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return CreateOutput{}, toolutil.WrapErrWithHint("create_application", err, granularScopesHint)
		}
		return CreateOutput{}, toolutil.WrapErrWithStatusHint("create_application", err, http.StatusBadRequest, "verify redirect_uri is a valid URL and scopes are valid. Requires administrator access")
	}
	var extra createdExtra
	if decodeErr := captured.Decode(&extra); decodeErr != nil {
		return CreateOutput{}, toolutil.WrapErr("create_application", decodeErr)
	}

	item := toItem(app)
	item.GranularScopes = extra.GranularScopes
	item.Warnings = extra.Warnings
	return CreateOutput{ApplicationItem: item}, nil
}

// ---------------------------------------------------------------------------
// Renew secret
// ---------------------------------------------------------------------------.

// RenewSecretInput is the input for renewing an application secret.
type RenewSecretInput struct {
	ID int64 `json:"id" jsonschema:"Application ID whose secret should be renewed,required"`
}

// RenewSecretOutput is the output for renewing an application secret. It carries
// the application record including the freshly generated secret.
type RenewSecretOutput struct {
	toolutil.HintableOutput
	ApplicationItem
}

// RenewSecret renews (rotates) the secret of an existing OAuth application
// (admin). The previous secret is invalidated, so any client using it must be
// updated with the new value returned here.
func RenewSecret(ctx context.Context, client *gitlabclient.Client, input RenewSecretInput) (RenewSecretOutput, error) {
	if input.ID <= 0 {
		return RenewSecretOutput{}, toolutil.ErrRequiredInt64("renew_application_secret", "id")
	}
	app, _, err := client.GL().Applications.RenewApplicationSecret(input.ID, gl.WithContext(ctx))
	if err != nil {
		return RenewSecretOutput{}, toolutil.WrapErrWithStatusHint("renew_application_secret", err, http.StatusNotFound, "verify application id with admin.application_list. Requires administrator access")
	}
	return RenewSecretOutput{ApplicationItem: toItem(app)}, nil
}

// ---------------------------------------------------------------------------
// Delete
// ---------------------------------------------------------------------------.

// DeleteInput is the input for deleting an application.
type DeleteInput struct {
	ID int64 `json:"id" jsonschema:"Application ID to delete,required"`
}

// Delete deletes an application (admin).
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.ID <= 0 {
		return toolutil.ErrRequiredInt64("delete_application", "id")
	}
	_, err := client.GL().Applications.DeleteApplication(input.ID, gl.WithContext(ctx))
	if err != nil {
		// The hint names the numeric id this action takes, not the
		// application_id the list output also carries: that one is the OAuth
		// client string, and a model told to "verify application_id" reads it
		// off the same row and sends a string where an id belongs.
		return toolutil.WrapErrWithStatusHint("delete_application", err, http.StatusNotFound, "verify application id with admin.application_list")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Formatters
// ---------------------------------------------------------------------------.

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------.

// toItem converts the GitLab API response to the tool output format.
func toItem(a *gl.Application) ApplicationItem {
	return ApplicationItem{
		ID:              a.ID,
		ApplicationID:   a.ApplicationID,
		ApplicationName: a.ApplicationName,
		Secret:          a.Secret,
		CallbackURL:     a.CallbackURL,
		Confidential:    a.Confidential,
		Scopes:          a.Scopes,
	}
}
