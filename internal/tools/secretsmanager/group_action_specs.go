// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package secretsmanager

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// toolGroupAccessToken is the individual tool of the group twin.
const toolGroupAccessToken = "gitlab_group_secrets_manager_token_create"

// GroupActionSpecs returns the canonical spec of the group twin of the
// Secrets Manager token creation, aggregated into the gitlab_group group
// under the project action's name.
func GroupActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		toolutil.NewCreateActionSpec("secrets_manager_token_create", toolutil.RouteAction(client, CreateGroupToken), toolutil.ActionSpecOptions{
			Aliases: []string{
				toolGroupAccessToken,
				"group secrets manager access token",
				"openbao token for group",
				"get a token to read group secrets",
			},
			Tags:           []string{"group", "security", "secrets_manager"},
			Usage:          "Create a short-lived JWT for a group's Secrets Manager (OpenBao), with the server, namespace, KV mount and JWT auth role an external-secrets.io Vault provider needs. The token is a credential returned once. Beta: GitLab serves it behind the " + FeatureFlag + " feature flag, on Premium and Ultimate, for a group whose secrets manager is provisioned.",
			RelatedActions: []string{"group.get"},
			ParameterGuidance: map[string]toolutil.ParameterGuidance{
				"group_id": {
					SemanticRole:   "scope_group",
					ValueSource:    "Group ID or path whose Secrets Manager the token opens.",
					ExampleBinding: `params.group_id:"my-group"`,
				},
			},
			OpenWorld:    true,
			Edition:      "premium",
			OwnerPackage: "secretsmanager",
			IndividualTool: toolutil.IndividualToolSpec{
				Name:        toolGroupAccessToken,
				Title:       toolutil.TitleFromName(toolGroupAccessToken),
				Description: "Create a short-lived access token for a group's Secrets Manager (Premium, beta). Returns: the OpenBao server, namespace, KV mount, secrets path, JWT auth mount and role, the token and its expiry. See also: gitlab_group_get.",
			},
		}),
	}
}
