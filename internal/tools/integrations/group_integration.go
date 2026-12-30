// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package integrations

import (
	"context"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Group integration generic tools.
//
// GitLab's group integration API is uniform with the project one:
//
//   - GET    /groups/:id/integrations        (list active integrations)
//   - GET    /groups/:id/integrations/:slug  (read one)
//   - PUT    /groups/:id/integrations/:slug  (create/update with config body)
//   - DELETE /groups/:id/integrations/:slug  (disable/remove)
//
// These tools require GitLab Premium/Ultimate (self-managed EE or GitLab.com)
// for most slugs and Owner role on the group, mirroring the existing
// group-level Datadog tools.

const (
	groupsPathPrefix      = "groups/"
	projectsPathPrefix    = "projects/"
	integrationsPathInfix = "/integrations/"
)

// integrationPath builds the path of one integration under a project or a
// group, the scope prefix naming which. Both caller-supplied values are
// escaped into a segment each: the slug is free text a caller types, and one
// carrying a slash would otherwise name another endpoint of the same scope.
// It is one function for the four raw requests because the escaping is the
// property, and a copy at each call site is a copy a later edit can drop
// without any request a real integration makes changing shape.
func integrationPath(scopePrefix string, id toolutil.StringOrInt, slug string) string {
	return scopePrefix + gl.PathEscape(string(id)) + integrationsPathInfix + gl.PathEscape(slug)
}

// ListGroupIntegrations (read).

// ListGroupIntegrationsInput is the input for listing a group's active integrations.
type ListGroupIntegrationsInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
}

// ListGroupIntegrationsOutput is the output for listing group integrations.
type ListGroupIntegrationsOutput struct {
	toolutil.HintableOutput
	Integrations []IntegrationItem `json:"integrations"`
}

// ListGroupIntegrations returns all active integrations configured on a group.
func ListGroupIntegrations(ctx context.Context, client *gitlabclient.Client, input ListGroupIntegrationsInput) (ListGroupIntegrationsOutput, error) {
	ctx, capture := gitlabclient.WithResponseCapture(ctx)
	integrations, _, err := client.GL().Integrations.ListActiveGroupIntegrations(string(input.GroupID), nil, gl.WithContext(ctx))
	if err != nil {
		return ListGroupIntegrationsOutput{}, toolutil.WrapErrWithStatusHint("list_group_integrations", err, http.StatusForbidden,
			"requires Owner role on the group; verify group_id with group.get; lists active integrations only")
	}
	extras, err := toolutil.CapturedIntegrations(capture, len(integrations))
	if err != nil {
		return ListGroupIntegrationsOutput{}, toolutil.WrapErr("list_group_integrations", err)
	}
	items := make([]IntegrationItem, 0, len(integrations))
	for i, s := range integrations {
		if s == nil {
			continue
		}
		items = append(items, integrationToItem(s, extras[i]))
	}
	return ListGroupIntegrationsOutput{Integrations: items}, nil
}

// GetGroupIntegration (read by slug).

// GetGroupIntegrationInput is the input for reading one group integration by slug.
type GetGroupIntegrationInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Slug    string               `json:"slug" jsonschema:"Integration slug to read. slack-slash-commands is taken before GitLab 19.0 alone. workday and the google-cloud-platform one are on GitLab.com alone,required"`
}

// GetGroupIntegrationOutput is the output for a single group integration.
type GetGroupIntegrationOutput struct {
	toolutil.HintableOutput
	Integration IntegrationItem `json:"integration"`
}

// GetGroupIntegration reads one group integration by slug via raw REST.
func GetGroupIntegration(ctx context.Context, client *gitlabclient.Client, input GetGroupIntegrationInput) (GetGroupIntegrationOutput, error) {
	if input.Slug == "" {
		return GetGroupIntegrationOutput{}, toolutil.WrapErrWithMessage("get_group_integration", toolutil.ErrFieldRequired("slug"))
	}
	path := integrationPath(groupsPathPrefix, input.GroupID, input.Slug)
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return GetGroupIntegrationOutput{}, toolutil.WrapErrWithMessage("get_group_integration", err)
	}
	var integration integrationAnswer
	if _, err = client.GL().Do(req, &integration); err != nil {
		return GetGroupIntegrationOutput{}, toolutil.WrapErrWithStatusHint("get_group_integration", err, http.StatusNotFound,
			"verify group_id with group.get; the integration must be active on the group; use project.integration_list_group to enumerate enabled integrations; requires Owner role")
	}
	return GetGroupIntegrationOutput{Integration: integrationToItem(&integration.Integration, integration.IntegrationExtra)}, nil
}

// SetGroupIntegration (mutate).

// SetGroupIntegrationInput is the input for the generic group integration upsert.
type SetGroupIntegrationInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Slug    string               `json:"slug" jsonschema:"Integration slug to configure (e.g. slack, jira, harbor). A group also takes workday, which a project does not: on a top-level group of GitLab.com with Ultimate, from GitLab 19.7, while the workday_integration feature flag is on. The google-cloud-platform one is on GitLab.com alone as well. See doc/api/group_integrations.md for the supported list and each integration's config fields,required"`
	Config  map[string]any       `json:"config,omitempty" jsonschema:"Integration configuration parameters as documented for the chosen slug in doc/api/group_integrations.md (sent verbatim as the request body). For example workday expects people_report_url, workforce_units_report_url and token_url, all three https, with client_id, client_secret and refresh_token. From GitLab 19.7 telegram also takes disable_link_previews, and datadog takes datadog_exclude_pipeline_variables. GitLab ignores all of it for an integration that already inherits its settings, unless it carries use_inherited_settings false" secret:"names"`
}

// SetGroupIntegrationOutput is the output after upserting a group integration.
type SetGroupIntegrationOutput struct {
	toolutil.HintableOutput
	Integration IntegrationItem `json:"integration"`
}

// SetGroupIntegration creates or updates an arbitrary group integration by slug
// via raw REST PUT, passing the caller-supplied config object through as the
// request body.
func SetGroupIntegration(ctx context.Context, client *gitlabclient.Client, input SetGroupIntegrationInput) (SetGroupIntegrationOutput, error) {
	if input.Slug == "" {
		return SetGroupIntegrationOutput{}, toolutil.WrapErrWithMessage("set_group_integration", toolutil.ErrFieldRequired("slug"))
	}
	path := integrationPath(groupsPathPrefix, input.GroupID, input.Slug)
	body := integrationConfigBody(input.Config)

	req, err := client.GL().NewRequest(http.MethodPut, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return SetGroupIntegrationOutput{}, toolutil.WrapErrWithMessage("set_group_integration", err)
	}
	var integration integrationAnswer
	if _, err = client.GL().Do(req, &integration); err != nil {
		return SetGroupIntegrationOutput{}, toolutil.WrapErrWithStatusHint("set_group_integration", err, http.StatusForbidden,
			"requires Owner role on the group; verify group_id with group.get; verify slug is supported (see doc/api/group_integrations.md); supply the integration's documented config fields; some integrations require GitLab Premium/Ultimate")
	}
	return SetGroupIntegrationOutput{Integration: integrationToItem(&integration.Integration, integration.IntegrationExtra)}, nil
}

// DeleteGroupIntegration (destructive).

// DeleteGroupIntegrationInput is the input for disabling a group integration by slug.
type DeleteGroupIntegrationInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Slug    string               `json:"slug" jsonschema:"Integration slug to disable. The API cannot disable jira-cloud-app. slack-slash-commands is taken before GitLab 19.0 alone. workday and the google-cloud-platform one are on GitLab.com alone,required"`
}

// DeleteGroupIntegration disables/removes a group integration by slug via raw REST DELETE.
func DeleteGroupIntegration(ctx context.Context, client *gitlabclient.Client, input DeleteGroupIntegrationInput) error {
	if input.Slug == "" {
		return toolutil.WrapErrWithMessage("delete_group_integration", toolutil.ErrFieldRequired("slug"))
	}
	path := integrationPath(groupsPathPrefix, input.GroupID, input.Slug)
	req, err := client.GL().NewRequest(http.MethodDelete, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErrWithMessage("delete_group_integration", err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return toolutil.WrapErrWithStatusHint("delete_group_integration", err, http.StatusForbidden,
			"requires Owner role on the group; verify slug with project.integration_list_group; deactivates the integration (configuration is removed)")
	}
	return nil
}
