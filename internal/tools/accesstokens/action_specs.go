// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package accesstokens

import (
	"context"
	"fmt"
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionSpecs returns canonical specs for project, group, and personal access token actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		accessTokenReadSpec("token_project_list", toolutil.RouteAction(client, ProjectList), "gitlab_project_access_token_list"),
		accessTokenReadSpec("token_project_get", toolutil.RouteAction(client, ProjectGet), "gitlab_project_access_token_get"),
		accessTokenCreateSpec("token_project_create", toolutil.RouteAction(client, ProjectCreate), "gitlab_project_access_token_create"),
		accessTokenRotateSpec("token_project_rotate", toolutil.RouteAction(client, ProjectRotate), "gitlab_project_access_token_rotate"),
		accessTokenRotateSpec("token_project_rotate_self", toolutil.RouteAction(client, ProjectRotateSelf), "gitlab_project_access_token_rotate_self"),
		accessTokenDeleteSpec("token_project_revoke", toolutil.RouteAction(client, ProjectRevokeOutput), "gitlab_project_access_token_revoke"),
		accessTokenReadSpec("token_group_list", toolutil.RouteAction(client, GroupList), "gitlab_group_access_token_list"),
		accessTokenReadSpec("token_group_get", toolutil.RouteAction(client, GroupGet), "gitlab_group_access_token_get"),
		accessTokenCreateSpec("token_group_create", toolutil.RouteAction(client, GroupCreate), "gitlab_group_access_token_create"),
		accessTokenRotateSpec("token_group_rotate", toolutil.RouteAction(client, GroupRotate), "gitlab_group_access_token_rotate"),
		accessTokenRotateSpec("token_group_rotate_self", toolutil.RouteAction(client, GroupRotateSelf), "gitlab_group_access_token_rotate_self"),
		accessTokenDeleteSpec("token_group_revoke", toolutil.RouteAction(client, GroupRevokeOutput), "gitlab_group_access_token_revoke"),
		accessTokenReadSpec("token_personal_list", toolutil.RouteAction(client, PersonalList), "gitlab_personal_access_token_list"),
		accessTokenReadSpec("token_personal_get", toolutil.RouteAction(client, PersonalGet), "gitlab_personal_access_token_get"),
		accessTokenRotateSpec("token_personal_rotate", toolutil.RouteAction(client, PersonalRotate), "gitlab_personal_access_token_rotate"),
		accessTokenRotateSpec("token_personal_rotate_self", toolutil.RouteAction(client, PersonalRotateSelf), "gitlab_personal_access_token_rotate_self"),
		accessTokenDeleteSpec("token_personal_revoke", toolutil.RouteAction(client, PersonalRevokeOutput), "gitlab_personal_access_token_revoke"),
		accessTokenDeleteSpec("token_personal_revoke_self", toolutil.RouteAction(client, PersonalRevokeSelfOutput), "gitlab_personal_access_token_revoke_self"),
		personalSelfAssociationsSpec(client),
		tokenExchangeSpec(client),
	}
}

// personalSelfAssociationsSpec builds the read of the groups and projects the
// personal access token authenticating the request reaches. It is built apart
// from the token_personal_* family, whose options read the operation off the
// action name, because it reads what a token reaches rather than a token.
func personalSelfAssociationsSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	const individualTool = "gitlab_personal_access_token_self_associations"
	options := toolutil.ActionSpecOptions{
		Usage: "List the groups and projects the personal access token that authenticates this request reaches, with the user's access level in each. " +
			"Use to see what the current token can act on before choosing a project or group. Takes no token_id. " +
			"Without min_access_level GitLab also lists every public and internal group and project the user can see. Pass min_access_level (for example 10) to keep the memberships alone. " +
			"GitLab answers it only for a personal access token.",
		Aliases: []string{
			individualTool, "what can my token access", "list groups and projects my token reaches",
			"personal access token associations", "token memberships",
		},
		Tags:           []string{"access", "access_token", "token", "personal_access_tokens"},
		RelatedActions: []string{"user.current", "access.token_personal_list", "project.list", "group.list"},
		OpenWorld:      true,
		OwnerPackage:   "accesstokens",
		IndividualTool: toolutil.IndividualToolSpec{
			Name:  individualTool,
			Title: toolutil.TitleFromName(individualTool),
			Description: "List the groups and projects the personal access token used for this request reaches. " +
				"Returns: groups with their access level, visibility and parent, projects with the project and group access levels and their namespace, plus pagination metadata describing the projects. " +
				"See also: gitlab_personal_access_token_list, gitlab_user_current.",
		},
		InputSchemaOverrides: []toolutil.InputSchemaOverride{toolutil.FilterAccessLevels.SchemaOverride("min_access_level")},
		ParameterGuidance: map[string]toolutil.ParameterGuidance{
			"min_access_level": {
				SemanticRole:     "access_level",
				ValueSource:      "Lowest access level a group or project must grant the token's user to be listed: " + toolutil.FilterAccessLevels.Choices() + ".",
				ExampleBinding:   "params.min_access_level:30",
				CommonConfusions: []string{"Pass the numeric access level, not a role name. It filters both lists. Left out, GitLab lists every group and project the user can see, public and internal ones included."},
			},
		},
	}
	return toolutil.NewReadActionSpec("token_personal_self_associations", toolutil.RouteAction(client, PersonalSelfAssociations), options)
}

// tokenExchangeSpec builds the exchange of the request's credential for a
// short-lived JWT of one modular service. It mints a new credential, so it is
// a create, and it needs an Enterprise Edition instance, which alone mounts the
// route and asks no license for it.
func tokenExchangeSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	const individualTool = "gitlab_token_exchange"
	options := toolutil.ActionSpecOptions{
		Usage: "Exchange the credential of this request for a short-lived JWT scoped to one GitLab modular service, such as Artifact Central (audience gitlab-artifact-registry). " +
			"Use only when a client of that service needs a bearer token. The gitlab-repositories and gitlab-gitregister audiences mint for one project, named in resource, with the actions in scope. The JWT is a credential, returned once. GitLab marks the route experimental.",
		Aliases: []string{
			individualTool, "exchange token", "mint artifact registry token", "get short-lived jwt", "token exchange",
		},
		Tags:                []string{"access", "token", "token_exchange"},
		RelatedActions:      []string{"access.token_personal_self_associations", "access.token_personal_list"},
		OpenWorld:           true,
		EnterpriseBuildOnly: true,
		OwnerPackage:        "accesstokens",
		IndividualTool: toolutil.IndividualToolSpec{
			Name:  individualTool,
			Title: toolutil.TitleFromName(individualTool),
			Description: "Exchange this request's credential for a short-lived JWT of one modular service's audience. " +
				"Returns: the access token, its type, issued token type, granted lifetime in seconds and, for an audience bound to a resource, the granted scope. " +
				"See also: gitlab_personal_access_token_self_associations.",
		},
		InputSchemaOverrides: []toolutil.InputSchemaOverride{
			// Authn::TokenExchange::Audience.names at GitLab 19.7.0-ee. The
			// gitlab-bench-dev of GitLab.com's master is served only on a
			// development cluster that sets an environment variable.
			toolutil.SchemaEnumOverride("audience", "gitlab-artifact-registry", "gitlab-autoflow", "gitlab-repositories", "gitlab-gitregister"),
			toolutil.SchemaPropertyOverride("expires_in", map[string]any{"minimum": 1, "maximum": tokenExchangeMaxExpiresIn}),
		},
		ParameterGuidance: map[string]toolutil.ParameterGuidance{
			"audience": {
				ValueSource:      "Name of the modular service the token is for: gitlab-artifact-registry, or gitlab-autoflow, gitlab-repositories or gitlab-gitregister where its feature flag is on.",
				ExampleBinding:   `params.audience:"gitlab-artifact-registry"`,
				CommonConfusions: []string{"This names the service that will verify the token, not a GitLab project or group."},
			},
			"expires_in": {
				ValueSource:      "Lifetime to request, in seconds. GitLab defaults to 300 and grants no more than the audience allows.",
				ExampleBinding:   "params.expires_in:600",
				CommonConfusions: []string{"Seconds, not a date. The granted lifetime is in the answer's expires_in and may be shorter."},
			},
			"organization_id": {
				ValueSource:      "Numeric ID of the organization to mint for, when the caller belongs to more than one with Artifact Central.",
				ExampleBinding:   "params.organization_id:1",
				CommonConfusions: []string{"An organization ID, not a group or namespace ID. Leave it out unless GitLab answers that the organization is ambiguous."},
			},
			"resource": {
				ValueSource:      "Global ID of the project the token grants access to, built from the numeric ID project.get returns.",
				ExampleBinding:   `params.resource:"gid://gitlab/Project/1"`,
				CommonConfusions: []string{"Only gitlab-repositories and gitlab-gitregister read it, and both require it. A numeric ID alone is refused."},
			},
			"scope": {
				ValueSource:      "Actions to grant on the resource: read, write or both separated by a space.",
				ExampleBinding:   `params.scope:"read write"`,
				CommonConfusions: []string{"These are not access token scopes such as api or read_repository."},
			},
		},
	}
	return toolutil.NewCreateActionSpec("token_exchange", toolutil.RouteAction(client, TokenExchange), options)
}

// ProjectRevokeOutput revokes a project access token and returns the legacy success message shape.
func ProjectRevokeOutput(ctx context.Context, client *gitlabclient.Client, input ProjectRevokeInput) (toolutil.DeleteOutput, error) {
	if err := ProjectRevoke(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: "success", Message: "Successfully deleted project access token."}, nil
}

// GroupRevokeOutput revokes a group access token and returns the legacy success message shape.
func GroupRevokeOutput(ctx context.Context, client *gitlabclient.Client, input GroupRevokeInput) (toolutil.DeleteOutput, error) {
	if err := GroupRevoke(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: "success", Message: "Successfully deleted group access token."}, nil
}

// PersonalRevokeOutput revokes a personal access token and returns the legacy success message shape.
func PersonalRevokeOutput(ctx context.Context, client *gitlabclient.Client, input PersonalRevokeInput) (toolutil.DeleteOutput, error) {
	if err := PersonalRevoke(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: "success", Message: "Successfully deleted personal access token."}, nil
}

// PersonalRevokeSelfOutput revokes the current personal access token and returns the legacy success message shape.
func PersonalRevokeSelfOutput(ctx context.Context, client *gitlabclient.Client, input PersonalRevokeSelfInput) (toolutil.DeleteOutput, error) {
	if err := PersonalRevokeSelf(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: "success", Message: "Successfully deleted personal access token."}, nil
}

// accessTokenRotationWarning is what every rotation's usage says about the
// token it replaces.
const accessTokenRotationWarning = "Destructive: the current token stops working at once and only the new value returned here works from then on, so confirm with the user first."

func accessTokenReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, accessTokenOptions(name, individualTool))
}

func accessTokenCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, accessTokenOptions(name, individualTool))
}

// accessTokenRotateSpec is a create that asks for confirmation. GitLab revokes
// the rotated token in the same request and no call brings it back, which is
// what token_*_revoke does and why those are destructive: whatever still
// holds the old value stops authenticating at once. Only the destructive bit
// is added. The constructor stays the create's, since a rotation repeated
// issues another token rather than the same one.
func accessTokenRotateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := accessTokenOptions(name, individualTool)
	options.Destructive = true
	return toolutil.NewCreateActionSpec(name, route, options)
}

func accessTokenDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, accessTokenOptions(name, individualTool))
}

func accessTokenOptions(actionName, individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute accesstokens domain action.", Tags: []string{"access", "access_token", "token"},
		OpenWorld:      true,
		OwnerPackage:   "accesstokens",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	scope, operation := accessTokenScopeAndOperation(actionName)
	if scope == "" {
		return options
	}
	options.Usage = fmt.Sprintf("Use for GitLab %s access tokens: this action %s a %s-scoped API token.", scope, accessTokenOperationPhrase(operation), scope)
	if strings.HasSuffix(operation, "_self") {
		// The self variants act on the token that authenticates the request
		// itself; without this sentence they read identically to their
		// token_id-taking siblings and a model has no signal to pick one.
		options.Usage = fmt.Sprintf("Use for GitLab %s access tokens: this action %s the %s-scoped token that authenticates this request itself, with no token_id parameter.", scope, accessTokenOperationPhrase(operation), scope)
	}
	if operation == "rotate" || operation == "rotate_self" {
		options.Usage += " " + accessTokenRotationWarning
		options.IndividualTool.Description = accessTokenRotateDescription(scope, operation)
	}
	options.Aliases = accessTokenAliases(scope, operation)
	if operation == "list" {
		options.Usage = fmt.Sprintf("Use for GitLab %s access tokens: this action lists %s-scoped API tokens.", scope, scope)
		options.Tags = append(options.Tags, scope+"_access_tokens")
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("state", "all", "active", "inactive"),
			// The three token lists sort by a named order rather than a
			// direction (doc/api/personal_access_tokens.md,
			// project_access_tokens.md and group_access_tokens.md all document
			// the same eight values; client-go's AccessTokenSort declares
			// them). Declared here because the central `sort` enum would
			// otherwise inject asc/desc, which none of these endpoints accept.
			toolutil.SchemaEnumOverride("sort",
				"created_asc", "created_desc", "expires_asc", "expires_desc",
				"last_used_asc", "last_used_desc", "name_asc", "name_desc"),
		}
	}
	if operation == "create" {
		// Both create routes declare access_level with values:
		// options_with_owner, Guest to Owner (issue 1280).
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaItemsEnumOverride("scopes", toolutil.ResourceAccessTokenScopes()...),
			toolutil.AccessTokenAccessLevels.SchemaOverride("access_level"),
		}
	}
	options.RelatedActions = accessTokenRelatedActions(scope)
	if accessTokenNeedsTokenID(operation) {
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"token_id": {
				SemanticRole:     "access_token",
				ValueSource:      fmt.Sprintf("Access token ID returned by token_%s_list or token_%s_get.", scope, scope),
				CommonConfusions: []string{"Do not use project_id, group_id, or user_id as token_id. token_id identifies the access token itself."},
			},
		}
	}
	return options
}

// accessTokenRotateDescription is the individual tool description of a
// rotation. Every other action of the package takes the description the
// individual surface has always served, but a rotation is destructive and
// asks, and its description says so, as every action that replaces a
// credential does. The self variant names the counterpart of another scope
// it has always named.
func accessTokenRotateDescription(scope, operation string) string {
	if operation == "rotate_self" {
		counterpart := "personal"
		if scope == "personal" {
			counterpart = "project"
		}
		return fmt.Sprintf("Rotate the %s access token used for the current request: GitLab revokes it and issues a new value in one step, so this token stops working at once. Requires confirmation. Returns: JSON with the rotated access token including the new token value, shown only once. See also: gitlab_%s_access_token_rotate, gitlab_%s_access_token_rotate_self.", scope, scope, counterpart)
	}
	return fmt.Sprintf("Rotate a %s access token: GitLab revokes it and issues a new token value in one step, so the old token stops working at once. Optionally set a new expiry date. Requires confirmation. Returns: JSON with the rotated access token including the new token value, shown only once. See also: gitlab_%s_access_token_list, gitlab_%s_access_token_revoke.", scope, scope, scope)
}

func accessTokenAliases(scope, operation string) []string {
	switch operation {
	case "list":
		return []string{
			scope + " access tokens",
			fmt.Sprintf("list %s access tokens", scope),
			fmt.Sprintf("show %s access tokens", scope),
			fmt.Sprintf("browse %s access tokens", scope),
		}
	case "get":
		return []string{
			fmt.Sprintf("get %s access token", scope),
			fmt.Sprintf("show %s access token", scope),
			fmt.Sprintf("fetch %s access token", scope),
		}
	case "create":
		return []string{
			fmt.Sprintf("create %s access token", scope),
			fmt.Sprintf("new %s access token", scope),
			fmt.Sprintf("provision %s access token", scope),
		}
	case "rotate":
		return []string{
			fmt.Sprintf("rotate %s access token", scope),
			fmt.Sprintf("renew %s access token", scope),
			fmt.Sprintf("reset %s access token", scope),
		}
	case "rotate_self":
		return []string{
			fmt.Sprintf("rotate my %s access token", scope),
			fmt.Sprintf("renew my %s access token", scope),
			fmt.Sprintf("reset my %s access token", scope),
		}
	case "revoke":
		return []string{
			fmt.Sprintf("revoke %s access token", scope),
			fmt.Sprintf("delete %s access token", scope),
			fmt.Sprintf("remove %s access token", scope),
		}
	case "revoke_self":
		return []string{
			fmt.Sprintf("revoke my %s access token", scope),
			fmt.Sprintf("delete my %s access token", scope),
			fmt.Sprintf("remove my %s access token", scope),
		}
	}
	return []string{fmt.Sprintf("%s %s access token", strings.ReplaceAll(operation, "_", " "), scope)}
}

func accessTokenScopeAndOperation(actionName string) (scope, operation string) {
	for _, scope := range []string{"project", "group", "personal"} {
		prefix := "token_" + scope + "_"
		suffix, found := strings.CutPrefix(actionName, prefix)
		if found {
			return scope, suffix
		}
	}
	return "", ""
}

func accessTokenOperationPhrase(operation string) string {
	switch operation {
	case "list":
		return "lists"
	case "get":
		return "gets"
	case "create":
		return "creates"
	case "rotate", "rotate_self":
		return "rotates"
	case "revoke", "revoke_self":
		return "revokes"
	default:
		return strings.ReplaceAll(operation, "_", " ")
	}
}

func accessTokenNeedsTokenID(operation string) bool {
	switch operation {
	case "get", "rotate", "revoke":
		return true
	default:
		return false
	}
}

func accessTokenRelatedActions(scope string) []string {
	switch scope {
	case "project":
		return []string{"project.get", "access.deploy_key_list_project", "access.deploy_token_list_project"}
	case "group":
		return []string{"group.get"}
	case "personal":
		return []string{"user.current"}
	default:
		return nil
	}
}
