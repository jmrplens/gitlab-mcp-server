// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package environments

import (
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The spec names of this package's own actions. They are the names the specs
// are registered under, not what a caller names: the catalog qualifies each
// with the domain of the group these specs join, so every published ID goes
// through [canonicalID].
const (
	actionNameList   = "list"
	actionNameGet    = "get"
	actionNameCreate = "create"
	actionNameUpdate = "update"
	actionNameDelete = "delete"
	actionNameStop   = "stop"

	actionNameStopStale        = "stop_stale"
	actionNameDeleteReviewApps = "delete_review_apps"
)

// catalogDomain is the domain the environment specs are published under, the
// gitlab_environment group's own, and domainPrefix is it with the separator a
// canonical ID puts between the domain and the action. The deployment,
// protected environment and freeze period packages join the same group, which
// is why a deployment action's ID reads "environment.deployment_list" and
// there is no deployment domain for it to live in.
//
// The IDs here and below are written out rather than concatenated, which
// mutation testing reports as uncovered arithmetic;
// TestCanonicalIDs_AreTheSpecNamesUnderTheCatalogDomain holds each to the
// domain plus its spec name.
const (
	catalogDomain = "environment"
	domainPrefix  = "environment."
)

// The canonical IDs of this package's own actions, and of the sibling
// packages' actions the cross-links name. Every one of ours is its spec name
// above with [domainPrefix] in front, so a rename moves both at once; both the
// RelatedActions below and the Markdown hints in markdown.go read this block,
// so the two cannot drift. They had, and the comment markdown.go carried
// recorded the drift rather than fixing it.
//
// A deployment belongs to the environment group, so its IDs are qualified the
// same way. A CI variable and a feature flag are domains of their own.
const (
	actionEnvironmentList   = "environment.list"
	actionEnvironmentGet    = "environment.get"
	actionEnvironmentCreate = "environment.create"
	actionEnvironmentUpdate = "environment.update"
	actionEnvironmentDelete = "environment.delete"
	actionEnvironmentStop   = "environment.stop"

	actionEnvironmentStopStale        = "environment.stop_stale"
	actionEnvironmentDeleteReviewApps = "environment.delete_review_apps"

	actionDeploymentList   = "environment.deployment_list"
	actionDeploymentCreate = "environment.deployment_create"

	actionCIVariableList  = "ci_variable.list"
	actionFeatureFlagList = "feature_flags.feature_flag_list"
)

const paramEnvironmentID = "environment_id"

// ActionSpecs returns canonical specs for environment actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		environmentReadSpec(actionNameList, toolutil.RouteAction(client, List), "gitlab_environment_list"),
		environmentReadSpec(actionNameGet, environmentGetRoute(client), "gitlab_environment_get").
			WithEmbeddedResource("gitlab://project/{project_id}/environment/{environment_id}"),
		environmentCreateSpec(actionNameCreate, toolutil.RouteAction(client, Create), "gitlab_environment_create"),
		environmentUpdateSpec(actionNameUpdate, toolutil.RouteAction(client, Update), "gitlab_environment_update"),
		environmentDeleteSpec(actionNameDelete, toolutil.DestructiveVoidAction(client, Delete), "gitlab_environment_delete"),
		environmentStopSpec(client),
		environmentStopStaleSpec(client),
		environmentDeleteReviewAppsSpec(client),
	}
}

func environmentGetRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	return toolutil.RouteAction(client, Get).WrapNotFound(func(params map[string]any) any {
		return environmentNotFoundOutput{Identifier: fmt.Sprintf("ID %s in project %s",
			toolutil.ParamText(params[paramEnvironmentID]), toolutil.ParamText(params["project_id"]))}
	})
}

func environmentReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, environmentOptionsForAction(name, individualTool))
}

func environmentCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, environmentOptionsForAction(name, individualTool))
}

func environmentUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, environmentOptionsForAction(name, individualTool))
}

func environmentDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, environmentOptionsForAction(name, individualTool))
}

func environmentStopSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := environmentOptionsForAction(actionNameStop, "gitlab_environment_stop")
	return toolutil.NewDeleteActionSpec(actionNameStop, toolutil.DestructiveAction(client, Stop), options)
}

// environmentStopStaleSpec is the stop of every environment of a project last
// touched before a time. It is destructive the way a single stop is, and
// repeating it with the same time stops nothing more.
func environmentStopStaleSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := environmentOptionsForAction(actionNameStopStale, "gitlab_environment_stop_stale")
	return toolutil.NewDeleteActionSpec(actionNameStopStale, toolutil.DestructiveAction(client, StopStale), options)
}

// environmentDeleteReviewAppsSpec schedules a project's stopped review apps
// for deletion. GitLab runs it as a dry run unless dry_run is false, but the
// call can delete, so it is confirmed like any other delete. Unlike a delete
// it is not idempotent: GitLab takes at most limit review apps that are not
// yet scheduled, so with more of them than limit a repeated call schedules the
// next batch, and a retry after a lost answer would delete more than the
// caller approved. Only the destructive bit is added to the additive spec.
func environmentDeleteReviewAppsSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := environmentOptionsForAction(actionNameDeleteReviewApps, "gitlab_environment_delete_review_apps")
	options.Destructive = true
	return toolutil.NewAdditiveActionSpec(actionNameDeleteReviewApps, toolutil.DestructiveAction(client, DeleteReviewApps), options)
}

func environmentOptionsForAction(actionName, individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute environments domain action.", Tags: []string{"environment", "deployment"},
		RelatedActions: []string{actionDeploymentList, actionCIVariableList, actionFeatureFlagList},
		OpenWorld:      true,
		OwnerPackage:   "environments",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}

	switch actionName {
	case actionNameList:
		options.Usage = "List environments in one project with filters and pagination. Use this to discover environment IDs before get/update/stop/delete operations."
		options.Aliases = []string{"list environments", "show environments", "find environments"}
		options.RelatedActions = []string{actionEnvironmentGet, actionEnvironmentStop, actionDeploymentList}
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("states", map[string]any{"enum": []any{"available", "stopping", "stopped"}}),
		}
	case actionNameGet:
		options.Usage = "Get one environment by environment_id. Use when inspecting state, tier, external URL, and stop behavior of a specific environment."
		options.Aliases = []string{"get environment", "show environment details", "lookup environment"}
		options.RelatedActions = []string{actionEnvironmentList, actionEnvironmentUpdate, actionEnvironmentStop}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramEnvironmentID: {
				SemanticRole:   paramEnvironmentID,
				ValueSource:    "Environment numeric ID from environment list output.",
				ExampleBinding: "params.environment_id:7",
			},
		}
	case actionNameCreate:
		options.Usage = "Create an environment in a project. Use when introducing new runtime targets such as review, staging, or production environments."
		options.Aliases = []string{"create environment", "new environment", "add environment"}
		options.RelatedActions = []string{actionEnvironmentList, actionEnvironmentUpdate, actionDeploymentCreate}
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("tier", map[string]any{"enum": []any{"production", "staging", "testing", "development", "other"}}),
			toolutil.SchemaPropertyOverride("auto_stop_setting", map[string]any{"enum": []any{"always", "with_action"}}),
		}
	case actionNameUpdate:
		options.Usage = "Update an existing environment by environment_id. Use to change its description, external URL, tier, cluster agent, Kubernetes namespace, Flux resource path, or auto-stop setting. An environment cannot be renamed. Create one with the new name instead, then stop and delete the old one."
		options.Aliases = []string{"update environment", "edit environment", "modify environment"}
		options.RelatedActions = []string{actionEnvironmentGet, actionEnvironmentList, actionEnvironmentStop}
		options.IndividualTool.Description = "Update an existing environment in a project. Returns: the updated environment with state, tier, external URL, cluster agent, Kubernetes namespace, Flux resource path, and auto-stop settings. See also: gitlab_environment_get, gitlab_environment_list, gitlab_environment_stop."
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("tier", map[string]any{"enum": []any{"production", "staging", "testing", "development", "other"}}),
			toolutil.SchemaPropertyOverride("auto_stop_setting", map[string]any{"enum": []any{"always", "with_action"}}),
		}
	case actionNameDelete:
		options.Usage = "Delete an environment by environment_id. The environment must be stopped first. Use to permanently remove a runtime target that is no longer used."
		options.Aliases = []string{"delete environment", "remove environment", "destroy environment"}
		options.RelatedActions = []string{actionEnvironmentStop, actionEnvironmentList, actionEnvironmentGet}
		options.IndividualTool.Description = "Delete a stopped environment from a project. Returns: a success confirmation naming the deleted environment. See also: gitlab_environment_stop, gitlab_environment_list, gitlab_environment_get."
	case actionNameStop:
		options.Usage = "Stop an active environment. This is modeled as a delete-style action but intentionally marked non-destructive because it changes runtime state without deleting the environment resource."
		options.Aliases = []string{"stop environment", "pause environment", "halt environment"}
		options.RelatedActions = []string{actionEnvironmentGet, actionDeploymentList}
	case actionNameStopStale:
		options.Usage = "Stop every environment of a project last modified or deployed to before a time, between 10 years ago and 1 week ago. GitLab leaves protected environments out and stops the rest in the background, so the answer names none of them. List the environments afterwards to see which stopped."
		options.Aliases = []string{"stop stale environments", "stop old environments", "clean up stale environments"}
		options.RelatedActions = []string{actionEnvironmentList, actionEnvironmentStop, actionEnvironmentDelete}
		options.IndividualTool.Description = "Stop every environment of a project last modified or deployed to before a time, protected environments excepted, and the stops run in the background. Returns: the request's status and GitLab's message. See also: gitlab_environment_list, gitlab_environment_stop, gitlab_environment_delete."
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"before": {
				SemanticRole:   "stale_environment_cutoff",
				ValueSource:    "An ISO 8601 time between 10 years ago and 1 week ago. The environments not modified or deployed to since then are stopped.",
				ExampleBinding: `params.before:"2026-01-01T00:00:00Z"`,
			},
		}
	case actionNameDeleteReviewApps:
		options.Usage = "Schedule a project's stopped review apps, the environments of the review/ folder, for deletion a week later. GitLab takes those created before a time, 30 days ago by default, up to a limit of 100 by default, and only reports them unless dry_run is false. GitLab refuses the whole request when none matches or one of them is protected from the token."
		options.Aliases = []string{"delete review apps", "clean up review apps", "schedule review apps for deletion"}
		options.RelatedActions = []string{actionEnvironmentList, actionEnvironmentStop, actionEnvironmentDelete}
		options.IndividualTool.Description = "Schedule a project's stopped review apps for deletion a week later, or with dry_run unset or true only report the ones it would schedule. Returns: the review apps scheduled and the ones the token may not delete. See also: gitlab_environment_list, gitlab_environment_stop, gitlab_environment_delete."
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("limit", map[string]any{"minimum": reviewAppsLimitMin, "maximum": reviewAppsLimitMax}),
		}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"dry_run": {
				SemanticRole:   "review_app_deletion_dry_run",
				ValueSource:    "Leave it unset to see which review apps GitLab would schedule, then pass false to schedule them.",
				ExampleBinding: "params.dry_run:false",
			},
		}
	}

	return options
}
