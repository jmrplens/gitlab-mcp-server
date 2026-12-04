// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package secretsmanager

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// toolProjectAccessToken is the individual tool of the token creation.
const toolProjectAccessToken = "gitlab_project_secrets_manager_token_create"

// ActionSpecs returns the canonical spec of the Secrets Manager token
// creation, aggregated into the gitlab_project group.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		toolutil.NewCreateActionSpec("secrets_manager_token_create", toolutil.RouteAction(client, CreateProjectAccessToken), toolutil.ActionSpecOptions{
			Aliases: []string{
				toolProjectAccessToken,
				"secrets manager access token",
				"openbao token for project",
				"get a token to read project secrets",
			},
			Tags:           []string{"project", "security", "secrets_manager"},
			Usage:          "Create a short-lived JWT for a project's Secrets Manager (OpenBao), with the server, namespace, KV mount and JWT auth role an external-secrets.io Vault provider needs. The token is a credential returned once. Beta: GitLab serves it behind the " + FeatureFlag + " feature flag, on Premium and Ultimate, for a project whose secrets manager is provisioned.",
			RelatedActions: []string{"project.get"},
			ParameterGuidance: map[string]toolutil.ParameterGuidance{
				"project_id": {
					SemanticRole:   "scope_project",
					ValueSource:    "Project ID or path whose Secrets Manager the token opens.",
					ExampleBinding: `params.project_id:"group/project"`,
				},
			},
			OpenWorld:    true,
			Edition:      "premium",
			OwnerPackage: "secretsmanager",
			IndividualTool: toolutil.IndividualToolSpec{
				Name:        toolProjectAccessToken,
				Title:       toolutil.TitleFromName(toolProjectAccessToken),
				Description: "Create a short-lived access token for a project's Secrets Manager (Premium, beta). Returns: the OpenBao server, namespace, KV mount, secrets path, JWT auth mount and role, the token and its expiry. See also: gitlab_project_get.",
			},
		}),
	}
}
