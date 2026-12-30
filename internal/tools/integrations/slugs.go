// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package integrations

import (
	"context"
	"maps"
	"net/http"
	"slices"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// slugSlackSlashCommands is the one published slug GitLab 19.7 does not
	// list: releases before 19.0 serve it and later ones answer 400.
	slugSlackSlashCommands = "slack-slash-commands"
	// slugJiraCloudApp is the integration a delete does not take: GitLab
	// answers "You cannot disable the GitLab for Jira Cloud app integration
	// from the API" with a 422 on both routes
	// (lib/api/integrations/integratable_operations.rb at v19.7.0-ee).
	slugJiraCloudApp = "jira-cloud-app"
	// slugSlackApplication is the name the project delete took for the GitLab
	// for Slack app before it published GitLab's own,
	// gitlab-slack-application, and the only one release 3.10.1 took.
	slugSlackApplication = "slack-application"
)

// integrationSlugs are the integrations a project and a group both have
// (Helpers::IntegrationsHelpers.integrations in lib/api and its EE
// counterpart at GitLab 19.7.0-ee), with [slugSlackSlashCommands] for an
// older instance. The mock integrations of a development GitLab are left
// out.
var integrationSlugs = []string{
	"asana", "assembla", "bamboo", "bugzilla", "buildkite", "campfire", "clickup", "confluence",
	"custom-issue-tracker", "datadog", "diffblue-cover", "discord", "drone-ci", "emails-on-push", "ewm",
	"external-wiki", "git-guardian", "gitlab-slack-application",
	"google-cloud-platform-workload-identity-federation", "hangouts-chat", "harbor", "irker",
	"jira", slugJiraCloudApp, "linear", "matrix", "mattermost", "mattermost-slash-commands",
	"microsoft-teams", "packagist", "phorge", "pipelines-email", "pivotaltracker", "pumble", "pushover",
	"redmine", "slack", slugSlackSlashCommands, "squash-tm", "teamcity", "telegram", "unify-circuit",
	"webex-teams", "youtrack",
}

// projectIntegrationSlugs adds the integrations a project alone has, which a
// group route answers with "Integration not available"
// (PROJECT_LEVEL_ONLY_INTEGRATION_NAMES and its EE counterpart).
var projectIntegrationSlugs = slices.Concat(integrationSlugs, []string{
	"apple-app-store", "github", "google-cloud-platform-artifact-registry", "google-play", "jenkins",
})

// groupIntegrationSlugs adds the two a group alone has: workday, and zentao,
// which GitLab disables on every project (Project#disabled_integrations in
// app/models/project.rb at v19.7.0-ee) and so answers there with a 404.
var groupIntegrationSlugs = slices.Concat(integrationSlugs, []string{"workday", "zentao"})

// The slugs a delete takes: those a read does but [slugJiraCloudApp], and on
// a project [slugSlackApplication] beside them.
var (
	projectIntegrationDeleteSlugs = append(deletableSlugs(projectIntegrationSlugs), slugSlackApplication)
	groupIntegrationDeleteSlugs   = deletableSlugs(groupIntegrationSlugs)
)

// editionSlugs are the integrations only Enterprise Edition has, each with
// what an instance needs for it. Only workday always needs a license. No
// license gates git-guardian, whose page says Premium, and github asks for a
// feature an administrator also gets without one, by turning on GitLab's
// registration features (github_integration in
// PREMIUM_FEATURES_WITH_USAGE_PING), which nothing the server reads tells
// apart. Workday and the Google Cloud ones are also kept to GitLab.com, by
// Gitlab::Saas, which the description of the slug says, since a need names a
// tier or a build alone (ee/app/models/ee/project.rb,
// ee/app/models/concerns/ee/integrations/base/integration.rb and
// ee/app/models/gitlab_subscriptions/features.rb at v19.7.0-ee).
var editionSlugs = map[string]string{
	"workday":      "ultimate",
	"git-guardian": toolutil.NeedsEnterpriseBuild, "github": toolutil.NeedsEnterpriseBuild,
	"google-cloud-platform-artifact-registry":            toolutil.NeedsEnterpriseBuild,
	"google-cloud-platform-workload-identity-federation": toolutil.NeedsEnterpriseBuild,
}

// slugNeeds says it by the path of each value of the slug input that slugs, the
// ones an action takes, holds ([toolutil.ActionRoute.WithMemberNeeds]).
func slugNeeds(slugs []string) map[string]string {
	needs := maps.Clone(editionSlugs)
	maps.DeleteFunc(needs, func(slug, _ string) bool { return !slices.Contains(slugs, slug) })
	return toolutil.ValueNeeds("slug", needs)
}

// deletableSlugs returns slugs without the one integration the API cannot
// disable.
func deletableSlugs(slugs []string) []string {
	return slices.DeleteFunc(slices.Clone(slugs), func(slug string) bool { return slug == slugJiraCloudApp })
}

// getIntegrationAt reads the integration at path, for a slug client-go has no
// typed service for.
func getIntegrationAt(ctx context.Context, client *gitlabclient.Client, path string) (*gl.Integration, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	var integration gl.Integration
	if _, err = client.GL().Do(req, &integration); err != nil {
		return nil, err
	}
	return &integration, nil
}

// deleteIntegrationAt disables the integration at path, for a slug client-go
// has no typed service for.
func deleteIntegrationAt(ctx context.Context, client *gitlabclient.Client, path string) error {
	req, err := client.GL().NewRequest(http.MethodDelete, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return err
	}
	_, err = client.GL().Do(req, nil)
	return err
}
