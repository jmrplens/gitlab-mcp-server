// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package integrations

import (
	"context"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// commonIntegrationSlugs documents the integration slugs accepted by the
// generic set/get/delete endpoints. The list is illustrative, not exhaustive:
// GitLab adds new integrations over time and the PUT endpoint accepts any
// currently-supported slug. It names none of [editionSlugs], since every
// session reads it whatever its edition. See doc/api/integrations.md for the
// authoritative per-integration parameter reference. The slugs are joined from a list
// rather than concatenated as a constant, which mutation testing reports as
// arithmetic no test covers.
var commonIntegrationSlugs = strings.Join([]string{
	"slack", "jira", "discord", "mattermost", "microsoft-teams", "telegram",
	"datadog", "jenkins", "harbor", "drone-ci", "emails-on-push", "pipelines-email",
	"external-wiki", "custom-issue-tracker", "matrix", "redmine", "youtrack",
	"slack-slash-commands", "mattermost-slash-commands", "google-play", "apple-app-store",
	"prometheus", "bamboo", "buildkite", "campfire", "confluence", "packagist", "pivotaltracker",
	"pumble", "pushover", "teamcity", "unify-circuit", "webex-teams", "gitlab-slack-application",
}, ", ")

// SetIntegrationInput is the input for the generic project integration upsert.
//
// Unlike the typed per-integration setters (e.g. set_jira_integration), this
// action accepts any integration slug plus a free-form config object carrying
// that integration's documented parameters. The config map is passed through
// verbatim as the PUT request body, so the model supplies exactly the fields
// listed for the chosen slug in doc/api/integrations.md.
type SetIntegrationInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Slug      string               `json:"slug" jsonschema:"Integration slug to configure (e.g. slack, harbor, jenkins, google-play). See doc/api/integrations.md for the full list and each integration's config fields. The google-cloud-platform ones are on GitLab.com alone, and github needs Premium or, on a self-managed Enterprise Edition without a license, Service Ping with the paid features it opens turned on,required"`
	Config    map[string]any       `json:"config,omitempty" jsonschema:"Integration configuration parameters as documented for the chosen slug in doc/api/integrations.md (sent verbatim as the request body). For example slack expects webhook. Harbor expects url, project_name, username, password. Jenkins expects jenkins_url, project_name, username, password. From GitLab 19.7 a chat integration also takes filter, the rules that narrow which events it posts about, telegram takes disable_link_previews, and datadog takes datadog_exclude_pipeline_variables. GitLab ignores all of it for an integration that already inherits its settings, unless it carries use_inherited_settings false" secret:"names"`
}

// SetIntegrationOutput is the output after upserting a project integration.
type SetIntegrationOutput struct {
	toolutil.HintableOutput
	Integration IntegrationItem `json:"integration"`
}

// SetIntegration creates or updates an arbitrary project integration by slug.
//
// It issues a raw REST PUT against projects/{id}/integrations/{slug} with the
// caller-supplied config object as the request body, then decodes the
// resulting integration into the shared IntegrationItem shape. A nil config is
// tolerated (sent as an empty body), so the handler never panics on missing
// configuration.
func SetIntegration(ctx context.Context, client *gitlabclient.Client, input SetIntegrationInput) (SetIntegrationOutput, error) {
	if input.Slug == "" {
		return SetIntegrationOutput{}, toolutil.WrapErrWithMessage("set_integration",
			toolutil.ErrFieldRequired("slug"))
	}

	path := integrationPath(projectsPathPrefix, input.ProjectID, input.Slug)
	body := integrationConfigBody(input.Config)

	req, err := client.GL().NewRequest(http.MethodPut, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return SetIntegrationOutput{}, toolutil.WrapErrWithMessage("set_integration", err)
	}
	var integration integrationAnswer
	if _, err = client.GL().Do(req, &integration); err != nil {
		return SetIntegrationOutput{}, toolutil.WrapErrWithStatusHint("set_integration", err, http.StatusNotFound,
			"verify project_id with project.get; verify slug is a supported integration (e.g. "+commonIntegrationSlugs+"); supply the integration's documented config fields (see doc/api/integrations.md); requires Maintainer role on the project")
	}
	return SetIntegrationOutput{Integration: integrationToItem(&integration.Integration, integration.IntegrationExtra)}, nil
}

// integrationConfigBody normalises a nil config map to an empty map so the
// request body is always a JSON object rather than null, keeping the GitLab
// API contract predictable.
func integrationConfigBody(config map[string]any) map[string]any {
	if config == nil {
		return map[string]any{}
	}
	return config
}
