// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package integrations

import (
	"context"
	"net/http"
	"slices"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// slugSlackSlashCommands is the one published slug GitLab 19.7 does not list:
// releases before 19.0 serve it and later ones answer 400.
const slugSlackSlashCommands = "slack-slash-commands"

// integrationSlugs are the integrations the read and the delete of the
// project and of the group route take between them
// (Helpers::IntegrationsHelpers.integrations in lib/api and its EE
// counterpart at GitLab 19.7.0-ee), with [slugSlackSlashCommands] for an
// older instance. workday, which only a group has, is in
// [groupIntegrationSlugs] alone, and the mock integrations of a development
// GitLab are left out.
var integrationSlugs = []string{
	"asana", "assembla", "bamboo", "bugzilla", "buildkite", "campfire", "clickup", "confluence",
	"custom-issue-tracker", "datadog", "diffblue-cover", "discord", "drone-ci", "emails-on-push", "ewm",
	"external-wiki", "git-guardian", "gitlab-slack-application",
	"google-cloud-platform-workload-identity-federation", "hangouts-chat", "harbor", "irker",
	"jira", "jira-cloud-app", "linear", "matrix", "mattermost", "mattermost-slash-commands",
	"microsoft-teams", "packagist", "phorge", "pipelines-email", "pivotaltracker", "pumble", "pushover",
	"redmine", "slack", slugSlackSlashCommands, "squash-tm", "teamcity", "telegram", "unify-circuit",
	"webex-teams", "youtrack", "zentao",
}

// projectIntegrationSlugs adds the integrations a project alone has, which a
// group route answers with "Integration not available"
// (PROJECT_LEVEL_ONLY_INTEGRATION_NAMES and its EE counterpart).
var projectIntegrationSlugs = slices.Concat(integrationSlugs, []string{
	"apple-app-store", "github", "google-cloud-platform-artifact-registry", "google-play", "jenkins",
})

// groupIntegrationSlugs adds the one a group alone has.
var groupIntegrationSlugs = slices.Concat(integrationSlugs, []string{"workday"})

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
