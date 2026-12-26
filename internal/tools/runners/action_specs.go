// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package runners

import (
	"context"
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/runnercontrollers"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/runnercontrollerscopes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/runnercontrollertokens"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Individual tool names that appear in multiple places (ActionSpecs
// registrations and runnerActionMeta map keys). Centralizing them here lets
// the compiler catch typos at build time.
const (
	toolRunnerListProject      = "gitlab_runner_list_project"
	toolRunnerEnableProject    = "gitlab_runner_enable_project"
	toolRunnerDisableProject   = "gitlab_runner_disable_project"
	toolRunnerDeleteRegistered = "gitlab_runner_delete_registered"
	toolRunnerDeleteByToken    = "gitlab_runner_delete_by_token"
	toolRunnerResetInstanceReg = "gitlab_runner_reset_instance_reg_token"
	toolRunnerResetGroupReg    = "gitlab_runner_reset_group_reg_token"
	toolRunnerResetProjectReg  = "gitlab_runner_reset_project_reg_token"
	toolRunnerListManagers     = "gitlab_runner_list_managers"
	toolRunnerResetByToken     = "gitlab_runner_reset_token_by_token"
	toolRunnerRouterDiscovery  = "gitlab_runner_router_discovery"
	toolRunnerProjects         = "gitlab_runner_projects"
)

// Canonical catalog IDs, the one form every surface resolves: what a
// RelatedActions list carries and what the Markdown hints name.
//
// They are separate constants from the individual tool names above because the
// two are different names for the same action: the tool name is what the
// individual surface registers, and the ID is what gitlab_find_action
// publishes and gitlab_execute_action takes. Every related list in this file
// used to be spelled with the tool names, which resolve through the alias each
// spec declares, so the cross-links worked when a model followed one and none
// of them could be looked up in a listing. The hints had it right from the
// start, which is what made the split easy to miss: both sets of constants
// existed, in two files, and only one named IDs.
//
// Each ID is spelled out rather than concatenated onto the domain, so it reads
// as the string a model receives and gives the mutation run no operator to
// flip in a declaration no test can execute;
// TestMarkdownHints_ActionConstants_NameActionsTheCatalogHolds holds every one
// to the name its spec registers.
const (
	// actionJobGet belongs to another group, and is named here because a
	// runner's job list cross-links to it.
	actionJobGet = "job.get"
	// actionProjectGet belongs to another group too: it returns whole a
	// project the runner's details embed as a compact row.
	actionProjectGet = "project.get"

	actionRunnerList              = "runner.list"
	actionRunnerListAll           = "runner.list_all"
	actionRunnerGet               = "runner.get"
	actionRunnerUpdate            = "runner.update"
	actionRunnerRemove            = "runner.remove"
	actionRunnerJobs              = "runner.jobs"
	actionRunnerListProject       = "runner.list_project"
	actionRunnerEnableProject     = "runner.enable_project"
	actionRunnerDisableProject    = "runner.disable_project"
	actionRunnerListGroup         = "runner.list_group"
	actionRunnerRegister          = "runner.register"
	actionRunnerDeleteRegistered  = "runner.delete_registered"
	actionRunnerDeleteByToken     = "runner.delete_by_token"
	actionRunnerVerify            = "runner.verify"
	actionRunnerResetToken        = "runner.reset_token"
	actionRunnerResetTokenByToken = "runner.reset_token_by_token"
	actionRunnerRouterDiscovery   = "runner.router_discovery"
	actionRunnerResetInstanceReg  = "runner.reset_instance_reg_token"
	actionRunnerResetGroupReg     = "runner.reset_group_reg_token"
	actionRunnerResetProjectReg   = "runner.reset_project_reg_token"
	actionRunnerListManagers      = "runner.list_managers"
	actionRunnerProjects          = "runner.projects"
)

// ActionSpecs returns canonical specs for runner and runner controller actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	specs := []toolutil.ActionSpec{
		runnerReadSpec("list", toolutil.RouteAction(client, List), "gitlab_runner_list"),
		runnerReadSpec("list_all", toolutil.RouteAction(client, ListAll), "gitlab_runner_list_all"),
		runnerReadSpec("get", toolutil.RouteAction(client, Get), "gitlab_runner_get"),
		runnerUpdateSpec("update", toolutil.RouteAction(client, Update), "gitlab_runner_update"),
		runnerUpdateSpec("remove", toolutil.DestructiveAction(client, removeOutput), "gitlab_runner_remove"),
		runnerReadSpec("jobs", toolutil.RouteAction(client, ListJobs), "gitlab_runner_jobs"),
		runnerReadSpec("list_project", toolutil.RouteAction(client, ListProject), toolRunnerListProject),
		runnerEnableSpec("enable_project", toolutil.RouteAction(client, EnableProject), toolRunnerEnableProject),
		runnerUpdateSpec("disable_project", toolutil.DestructiveAction(client, disableProjectOutput), toolRunnerDisableProject),
		runnerReadSpec("list_group", toolutil.RouteAction(client, ListGroup), "gitlab_runner_list_group"),
		runnerCreateSpec("register", toolutil.RouteAction(client, Register), "gitlab_runner_register"),
		runnerUpdateSpec("delete_registered", toolutil.DestructiveAction(client, deleteByIDOutput), toolRunnerDeleteRegistered),
		runnerUpdateSpec("delete_by_token", toolutil.DestructiveAction(client, deleteByTokenOutput), toolRunnerDeleteByToken),
		// A verification stores something: GitLab records a contact and creates
		// the manager system_id names when the runner has none with that ID
		// (authenticate_runner! in lib/api/ci/helpers/runner.rb), so it is a
		// write that read-only mode withholds and safe mode previews.
		runnerUpdateSpec("verify", toolutil.RouteAction(client, verifyOutput), "gitlab_runner_verify"),
		runnerTokenResetSpec("reset_token", toolutil.RouteAction(client, ResetAuthToken), "gitlab_runner_reset_token"),
		runnerTokenResetSpec("reset_token_by_token", toolutil.RouteAction(client, ResetAuthTokenByToken), toolRunnerResetByToken),
		runnerReadSpec("router_discovery", toolutil.RouteAction(client, RouterDiscovery), toolRunnerRouterDiscovery),
		runnerTokenResetSpec("reset_instance_reg_token", toolutil.RouteAction(client, ResetInstanceRegToken), toolRunnerResetInstanceReg),
		runnerTokenResetSpec("reset_group_reg_token", toolutil.RouteAction(client, ResetGroupRegToken), toolRunnerResetGroupReg),
		runnerTokenResetSpec("reset_project_reg_token", toolutil.RouteAction(client, ResetProjectRegToken), toolRunnerResetProjectReg),
		runnerReadSpec("list_managers", toolutil.RouteAction(client, ListManagers), toolRunnerListManagers),
		runnerReadSpec("projects", toolutil.RouteAction(client, ListProjects), toolRunnerProjects),
	}
	specs = append(specs, runnercontrollers.ActionSpecs(client)...)
	specs = append(specs, runnercontrollerscopes.ActionSpecs(client)...)
	specs = append(specs, runnercontrollertokens.ActionSpecs(client)...)
	return specs
}

func removeOutput(ctx context.Context, client *gitlabclient.Client, input RemoveInput) (toolutil.DeleteOutput, error) {
	if err := Remove(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult("runner")
	return out, nil
}

func disableProjectOutput(ctx context.Context, client *gitlabclient.Client, input DisableProjectInput) (toolutil.DeleteOutput, error) {
	if err := DisableProject(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult("project runner assignment")
	return out, nil
}

func deleteByIDOutput(ctx context.Context, client *gitlabclient.Client, input DeleteByIDInput) (toolutil.DeleteOutput, error) {
	if err := DeleteByID(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult("registered runner")
	return out, nil
}

func deleteByTokenOutput(ctx context.Context, client *gitlabclient.Client, input DeleteByTokenInput) (toolutil.DeleteOutput, error) {
	if err := DeleteByToken(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult("registered runner")
	return out, nil
}

func verifyOutput(ctx context.Context, client *gitlabclient.Client, input VerifyInput) (toolutil.DeleteOutput, error) {
	if err := Verify(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: "success", Message: "Runner token is valid."}, nil
}

func runnerReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, runnerOptions(name, individualTool))
}

func runnerCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, runnerOptions(name, individualTool))
}

func runnerUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, runnerOptions(name, individualTool))
}

// runnerEnableSpec is the create of enable_project, which asks for
// confirmation. Assigning a runner to a project hands the jobs of the project
// to the machine behind that runner: from then on it picks them up with the
// variables, the job token and the repository each job carries, and
// disable_project ends the assignment and recalls nothing a job already
// delivered. The runner is a parameter a model can take from text the user
// never read, so this is the project handed to a party the call names, which
// the catalog classifies as it does enabling a deploy key. register is not
// classified: it answers with a token for a runner nobody runs yet, and names
// no machine. Only the destructive bit is added to the create.
func runnerEnableSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := runnerOptions(name, individualTool)
	options.Destructive = true
	return toolutil.NewCreateActionSpec(name, route, options)
}

// runnerTokenResetSpec is an update that asks for confirmation. A reset ends
// the token it replaces and no call brings it back: after an authentication
// token is reset the runner is locked out until it is given the new one, and
// after a registration token is reset nobody registers a runner with the old
// one. That is a credential revoked with another issued in its place, so the
// five resets answer as the revocations elsewhere in the catalog do. Only the
// destructive bit is added to the update.
func runnerTokenResetSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := runnerOptions(name, individualTool)
	options.Destructive = true
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// The two sentences every reset's usage says about the token it replaces.
const (
	runnerAuthTokenResetWarning = "Destructive: the runner stops authenticating until it is given the new token, so confirm with the user first."
	runnerRegTokenResetWarning  = "Destructive: the previous registration token stops working, so confirm with the user first."
)

func runnerOptions(actionName, individualTool string) toolutil.ActionSpecOptions {
	usage := "Use to execute runners domain action."
	options := toolutil.ActionSpecOptions{
		Aliases:              []string{individualTool},
		Usage:                usage,
		Tags:                 []string{"runner"},
		ParameterGuidance:    runnerParameterGuidance(actionName),
		InputSchemaOverrides: runnerListInputSchemaOverrides(actionName),
		OpenWorld:            true,
		OwnerPackage:         "runners",
		IndividualTool:       toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	decorateRunnerMeta(&options, individualTool)
	return options
}

// runnerListInputSchemaOverrides returns input-schema enum overrides for the
// runner list actions (list, list_all, list_project, list_group) and for the
// runner jobs action. Returns nil for all other actions.
//
// The deprecated scope filter accepts a different set per endpoint
// (lib/api/ci/runners.rb at v19.6.1-ee, issue 1670): the admin list_all
// endpoint (:210) and the project endpoint (:485) take every
// ::Ci::Runner::AVAILABLE_SCOPES value, the runner types and their legacy
// specific and shared spellings among them; the owned endpoint (:187) takes
// only the statuses and refuses a type with 400 although its params declare
// every scope; and the group endpoint has no scope parameter at all.
func runnerListInputSchemaOverrides(actionName string) []toolutil.InputSchemaOverride {
	switch actionName {
	case "jobs":
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("status", "created", "waiting_for_resource", "preparing", "waiting_for_callback", "pending", "running", "success", "failed", "canceling", "canceled", "skipped", "manual", "scheduled"),
			// ::Ci::RunnerJobsFinder::ALLOWED_INDEXED_COLUMNS, which
			// GET /runners/:id/jobs declares for order_by
			// (lib/api/ci/runners.rb:401 at v19.6.1-ee, issue 1670).
			toolutil.SchemaEnumOverride("order_by", "id"),
		}
	case "list":
		return append(runnerListFilterOverrides(), toolutil.SchemaEnumOverride("scope", runnerStatusScopes...))
	case "list_project", "list_all":
		return append(runnerListFilterOverrides(), toolutil.SchemaEnumOverride("scope", runnerAllScopes...))
	case "list_group":
		return runnerListFilterOverrides()
	case "register", "update":
		return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("access_level", "not_protected", "ref_protected")}
	default:
		return nil
	}
}

// runnerStatusScopes are the scopes GET /runners takes, the statuses with
// the deprecated active and paused (::Ci::Runner::AVAILABLE_STATUSES_INCL_DEPRECATED).
var runnerStatusScopes = []string{"active", "paused", "online", "offline", "stale", "never_contacted"}

// runnerAllScopes are the scopes GET /runners/all and GET
// /projects/:id/runners take, ::Ci::Runner::AVAILABLE_SCOPES: the legacy type
// spellings, the runner types and every status.
var runnerAllScopes = []string{
	"specific", "shared", "instance_type", "group_type", "project_type",
	"active", "paused", "online", "offline", "stale", "never_contacted",
}

// runnerListFilterOverrides returns the overrides shared by every runner list
// action: the type and status enums and the form of a version prefix.
func runnerListFilterOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("type", map[string]any{
			"enum":        []any{"instance_type", "group_type", "project_type"},
			"description": "Runner type filter: instance_type (instance-level shared runners), group_type (group runners), or project_type (project-specific runners).",
		}),
		toolutil.SchemaPropertyOverride("status", map[string]any{
			"enum":        []any{"online", "offline", "stale", "never_contacted"},
			"description": "Runner status filter: online, offline, stale, or never_contacted.",
		}),
		// GitLab refuses a version_prefix that does not begin so
		// (lib/api/ci/runners.rb:29 at v19.7.0-ee).
		toolutil.SchemaPatternOverride("version_prefix", `^[0-9.+]+`),
	}
}

// decorateRunnerMeta fills the discovery metadata gap (R-META) for runner
// actions: natural-language Aliases, RelatedActions cross-links, and the
// "Returns: … See also: …" individual-tool description the model sees. It is a
// no-op for any tool not present in runnerActionMeta.
//
// The map lookup is the only guard: every entry carries all four fields, so a
// second "was this one set" guard around each assignment could never decide
// anything, and a branch nothing can reach is a branch nothing can hold to its
// promise. TestRunnerActionMeta_EveryEntry_CarriesAllFourFields is what keeps
// that invariant true as entries are added.
func decorateRunnerMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	meta, ok := runnerActionMeta[individualTool]
	if !ok {
		return
	}
	options.Usage = meta.usage
	options.Aliases = append(append([]string(nil), individualTool), meta.aliases...)
	options.RelatedActions = append([]string(nil), meta.related...)
	options.IndividualTool.Description = meta.description
}

// runnerActionMetaEntry is the discovery metadata for one runner action.
type runnerActionMetaEntry struct {
	usage       string
	aliases     []string
	related     []string
	description string
}

// resetScopedRegTokenEntry builds the runnerActionMetaEntry for a scoped runner
// registration-token reset action. The group and project variants share the same
// sentence structure; only the scope name, the scope-ID parameter name, and the
// two siblings differ.
//
// Each sibling arrives under both of its names: the canonical ID the related
// list carries, which is what the discovery tools publish, and the individual
// tool name the description's "See also" spells, which is what a model can
// call on that surface.
//
// Two shapes here are load-bearing for `make check-action-ids`, which folds a
// cross-link with the type checker rather than matching text. The siblings are
// six plain strings rather than two structs, because a field read off a struct
// parameter is a value that gate cannot fold; and the two that carry IDs are
// named for what they carry, because the gate follows a parameter out to its
// callers only when the name says it holds related actions. Hidden either way,
// these two entries would be the only cross-links in the tree nothing judges,
// and under the gate an unfoldable site fails rather than passing in silence.
func resetScopedRegTokenEntry(scope, scopeParam, relatedFirst, firstTool, relatedSecond, secondTool string) runnerActionMetaEntry {
	return runnerActionMetaEntry{
		usage: fmt.Sprintf(
			"Reset a %s's runner registration token by %s (deprecated registration flow). "+
				runnerRegTokenResetWarning+" Use only for legacy %s-scoped runner registration. Modern flows use runner.register with a created token.",
			scope, scopeParam, scope,
		),
		aliases: []string{
			"reset " + scope + " registration token",
			"rotate " + scope + " runner registration token",
			"renew " + scope + " registration token",
			"regenerate " + scope + " runner token",
		},
		related: []string{relatedFirst, relatedSecond},
		description: fmt.Sprintf(
			"Reset a %s's runner registration token by %s (deprecated). Requires confirmation. "+
				"Returns: the new registration token and its expiry. See also: %s, %s.",
			scope, scopeParam, firstTool, secondTool,
		),
	}
}

// runnerActionMeta maps each individual runner tool to its discovery metadata.
// Every entry's description follows the norm's "Returns: … See also: …" form so
// the model sees the result shape and adjacent tools.
var runnerActionMeta = map[string]runnerActionMetaEntry{
	// Owned-runner inspection actions.
	"gitlab_runner_list": {
		usage:       "List runners owned by the authenticated user. Use type, status, tag_list, version_prefix, and scope filters to narrow results when the prompt asks for the caller's own runners. Prefer runner.list_all for an instance-wide admin view.",
		aliases:     []string{"list owned runners", "my runners", "show my runners", "browse my runners"},
		related:     []string{actionRunnerListAll, actionRunnerGet, actionRunnerListProject, actionRunnerListGroup},
		description: "List runners owned by the authenticated user, with type/status/tag/scope filters and pagination. Returns: runners with id, name, type, status, paused/shared/online flags, plus pagination metadata. See also: gitlab_runner_get, gitlab_runner_list_all, gitlab_runner_list_project.",
	},
	"gitlab_runner_list_all": {
		usage:       "List every runner registered on the instance (requires an admin token). Use when the prompt asks for a fleet-wide or instance-level inventory rather than the caller's own runners. version_prefix finds the runners still on an old GitLab Runner release.",
		aliases:     []string{"list all runners", "instance runners", "show all runners", "browse instance runners"},
		related:     []string{actionRunnerList, actionRunnerGet},
		description: "List every runner on the instance (admin token required), with type/status/tag/scope filters and pagination. Returns: runners with id, name, type, status, flags, plus pagination metadata. See also: gitlab_runner_list, gitlab_runner_get.",
	},
	"gitlab_runner_get": {
		usage:       "Get the full configuration of one runner by its numeric runner_id. Use after a runner.list result or when the prompt names a concrete runner to inspect tags, lock state, access level, and timeout. Send include_projects:false when the projects it serves are not wanted.",
		aliases:     []string{"get runner", "runner details", "show runner", "fetch runner"},
		related:     []string{actionRunnerList, actionRunnerUpdate, actionRunnerJobs, actionRunnerListManagers},
		description: "Get full configuration for one runner by numeric runner_id. Returns: runner details including tags, locked, access level, maximum timeout, contact time, and associated groups/projects. See also: gitlab_runner_list, gitlab_runner_update, gitlab_runner_jobs.",
	},
	// Runner lifecycle actions.
	"gitlab_runner_update": {
		usage:       "Update a runner's configuration by runner_id. Set description, paused, tag_list, locked, access_level, or maximum_timeout. Pass only the fields the prompt asks to change (e.g. paused to pause or resume a runner).",
		aliases:     []string{"update runner", "edit runner", "pause runner", "resume runner", "modify runner"},
		related:     []string{actionRunnerGet, actionRunnerRemove},
		description: "Update a runner's configuration (description, pause state, tags, locked, access level, timeout) by runner_id. Returns: the updated runner details. See also: gitlab_runner_get, gitlab_runner_remove.",
	},
	"gitlab_runner_remove": {
		usage:       "Remove (unregister) a runner by its numeric runner_id. Use runner.list or runner.list_project to obtain the runner_id first. Destructive: the runner is permanently deleted.",
		aliases:     []string{"remove runner", "unregister runner", "delete runner", "drop runner"},
		related:     []string{actionRunnerGet, actionRunnerDisableProject, actionRunnerDeleteRegistered},
		description: "Remove (unregister) a runner by numeric runner_id. Returns: a success confirmation. See also: gitlab_runner_disable_project, gitlab_runner_delete_registered, gitlab_runner_get.",
	},
	"gitlab_runner_jobs": {
		usage:       "List the CI jobs processed by a runner, identified by runner_id. Use status, order_by, and sort filters when the prompt asks which jobs a specific runner has executed, and system_id for the jobs of one of its managers.",
		aliases:     []string{"runner jobs", "jobs processed by runner", "list jobs for runner", "show runner jobs"},
		related:     []string{actionRunnerGet, actionRunnerList},
		description: "List jobs processed by a runner, with status/order/sort filters and pagination. Returns: jobs with id, name, status, stage, ref, and duration, plus pagination metadata. See also: gitlab_runner_get, gitlab_job_get.",
	},
	// Project and group assignment actions.
	toolRunnerListProject: {
		usage:       "List the runners assigned to a project, identified by project_id. Use when the prompt scopes runners to one project. Use runner.enable_project or runner.disable_project to change those assignments.",
		aliases:     []string{"list project runners", "runners for project", "show project runners", "browse project runners"},
		related:     []string{actionRunnerEnableProject, actionRunnerDisableProject, actionRunnerList},
		description: "List runners assigned to a project, with type/status/tag/scope filters and pagination. Returns: runners with id, name, type, status, flags, plus pagination metadata. See also: gitlab_runner_enable_project, gitlab_runner_disable_project, gitlab_runner_list.",
	},
	toolRunnerEnableProject: {
		usage:       "Assign an existing runner to a project. Provide project_id for the target project and runner_id for the runner to enable. Use runner.list to find an available runner_id first. Destructive: from then on the machine behind that runner picks up the project's jobs, with the variables, the job token and the repository each one carries, and unassigning it recalls nothing a job delivered, so confirm with the user first.",
		aliases:     []string{"enable project runner", "assign runner to project", "attach runner to project"},
		related:     []string{actionRunnerDisableProject, actionRunnerListProject},
		description: "Assign an existing runner to a project by project_id and runner_id. Requires confirmation. Returns: the enabled runner. See also: gitlab_runner_disable_project, gitlab_runner_list_project.",
	},
	toolRunnerDisableProject: {
		usage:       "Remove a runner assignment from a project. Provide project_id for the project and runner_id for the runner to unassign. This detaches the runner without unregistering it (use runner.remove to delete the runner itself).",
		aliases:     []string{"disable project runner", "unassign runner from project", "detach runner from project"},
		related:     []string{actionRunnerEnableProject, actionRunnerListProject},
		description: "Remove a runner assignment from a project by project_id and runner_id. Returns: a success confirmation. See also: gitlab_runner_enable_project, gitlab_runner_list_project.",
	},
	"gitlab_runner_list_group": {
		usage:       "List the runners available to a group, identified by group_id, including group-specific and shared runners. Use type, status, paused, and version_prefix filters when the prompt scopes runners to a group or subgroup.",
		aliases:     []string{"list group runners", "runners for group", "show group runners", "browse group runners"},
		related:     []string{actionRunnerList, actionRunnerListProject},
		description: "List runners available in a group (specific and shared), with type/status/tag filters and pagination. Returns: runners with id, name, type, status, flags, plus pagination metadata. See also: gitlab_runner_list, gitlab_runner_list_project.",
	},
	// Runner registration actions.
	"gitlab_runner_register": {
		usage:       "Register a new runner using a registration token. Provide the token plus optional description, tag_list, locked, run_untagged, and access_level. The response includes the runner's authentication token needed to configure the runner agent.",
		aliases:     []string{"register runner", "create runner", "new runner", "provision runner"},
		related:     []string{actionRunnerVerify, actionRunnerList},
		description: "Register a new runner with a registration token, optional info hashmap, tags, and configuration. Returns: the created runner including its authentication token. See also: gitlab_runner_verify, gitlab_runner_list.",
	},
	toolRunnerDeleteRegistered: {
		usage:       "Delete a registered runner by its numeric runner_id. Use this runner-registration-API variant when you have the runner_id. Prefer runner.delete_by_token when only the authentication token is known.",
		aliases:     []string{"delete registered runner", "delete runner by id", "remove registered runner", "unregister runner by id"},
		related:     []string{actionRunnerDeleteByToken, actionRunnerRemove},
		description: "Delete a registered runner by its numeric runner_id. Returns: a success confirmation. See also: gitlab_runner_delete_by_token, gitlab_runner_remove.",
	},
	toolRunnerDeleteByToken: {
		usage:       "Delete a registered runner using its authentication token instead of a runner_id. Use when the runner agent's token is available but the numeric runner_id is not. Prefer runner.delete_registered when you have the runner_id.",
		aliases:     []string{"delete runner by token", "unregister runner by token", "remove runner by token", "drop runner by token"},
		related:     []string{actionRunnerDeleteRegistered, actionRunnerRemove},
		description: "Delete a registered runner by its authentication token. Returns: a success confirmation. See also: gitlab_runner_delete_registered, gitlab_runner_remove.",
	},
	"gitlab_runner_verify": {
		usage:       "Verify that a runner authentication token is valid. Use to check a token before configuring a runner agent or after runner.reset_token. The runner's configuration is not changed, but GitLab counts the check as a contact from the runner, under the manager system_id names when it is sent, which it creates when the runner has none with that ID: that is why this is a write, which read-only mode withholds.",
		aliases:     []string{"verify runner token", "validate runner token", "check runner token", "test runner token"},
		related:     []string{actionRunnerRegister, actionRunnerResetToken},
		description: "Verify that a runner authentication token is valid. Returns: a success confirmation when the token authenticates. See also: gitlab_runner_register, gitlab_runner_reset_token.",
	},
	"gitlab_runner_reset_token": {
		usage:       "Reset a runner's authentication token by runner_id, invalidating the previous token. " + runnerAuthTokenResetWarning + " Use when a runner token is compromised or must be rotated. The response returns the new token.",
		aliases:     []string{"reset runner token", "rotate runner authentication token", "renew runner token", "regenerate runner token"},
		related:     []string{actionRunnerVerify, actionRunnerGet},
		description: "Reset a runner's authentication token by runner_id. Requires confirmation. Returns: the new token and its expiry. See also: gitlab_runner_verify, gitlab_runner_get.",
	},
	toolRunnerResetByToken: {
		usage:       "Reset a runner's authentication token with the current token instead of a runner_id, invalidating the current one. " + runnerAuthTokenResetWarning + " GitLab finds the runner by the token passed, which is how a runner rotates its own token. The response returns the new token. Prefer runner.reset_token when you have the runner_id.",
		aliases:     []string{"reset runner token by token", "rotate runner token with current token", "self rotate runner token", "renew runner token using token"},
		related:     []string{actionRunnerVerify, actionRunnerResetToken},
		description: "Reset a runner's authentication token with its current authentication token. Requires confirmation. Returns: the new token and its expiry. See also: gitlab_runner_verify, gitlab_runner_reset_token.",
	},
	toolRunnerRouterDiscovery: {
		usage:       "Discover the Job Router URL a runner connects to, authenticated by the runner's authentication token. Needs GitLab 18.7 or later with the Job Router on: it sits behind the job_router and job_router_instance_runners feature flags, disabled by default, and GitLab answers 501 while it is off.",
		aliases:     []string{"runner job router discovery", "discover job router", "job router url for runner", "runner router server url"},
		related:     []string{actionRunnerVerify, actionRunnerGet},
		description: "Discover the Job Router information for a runner by its authentication token (GitLab 18.7 or later, behind feature flags). Returns: the Job Router server URL. See also: gitlab_runner_verify, gitlab_runner_get.",
	},
	// Deprecated registration-token reset actions.
	toolRunnerResetInstanceReg: {
		usage:       "Reset the instance-wide runner registration token (admin only, deprecated registration flow). " + runnerRegTokenResetWarning + " Use only for legacy instance-level runner registration. Modern flows use runner.register with a created token.",
		aliases:     []string{"reset instance registration token", "rotate instance runner registration token", "renew instance registration token", "regenerate instance runner token"},
		related:     []string{actionRunnerResetGroupReg, actionRunnerResetProjectReg},
		description: "Reset the instance-level runner registration token (deprecated, admin only). Requires confirmation. Returns: the new registration token and its expiry. See also: gitlab_runner_reset_group_reg_token, gitlab_runner_reset_project_reg_token.",
	},
	toolRunnerResetGroupReg: resetScopedRegTokenEntry("group", "group_id",
		actionRunnerResetInstanceReg, toolRunnerResetInstanceReg,
		actionRunnerResetProjectReg, toolRunnerResetProjectReg),
	toolRunnerResetProjectReg: resetScopedRegTokenEntry("project", "project_id",
		actionRunnerResetInstanceReg, toolRunnerResetInstanceReg,
		actionRunnerResetGroupReg, toolRunnerResetGroupReg),
	// Manager inspection.
	toolRunnerListManagers: {
		usage:       "List the managers (individual runner processes/hosts) of a runner by runner_id. Use to see each manager's system id, version, platform, architecture, status, and contact IP for a single runner.",
		aliases:     []string{"list runner managers", "runner managers", "show runner managers", "browse runner managers"},
		related:     []string{actionRunnerGet, actionRunnerList},
		description: "List the managers of a runner by runner_id. Returns: runner managers with system id, version, revision, platform, architecture, status, and IP. See also: gitlab_runner_get, gitlab_runner_list.",
	},
	// Assignment inspection.
	toolRunnerProjects: {
		usage:       "List the projects a runner is assigned to, identified by runner_id, as full project rows with pagination. Use when the prompt asks which projects a project runner serves. Only projects the caller can read are listed, and an instance runner is assigned to none. runner.list_project goes the other way, from a project to its runners.",
		aliases:     []string{"runner projects", "projects of runner", "projects assigned to runner", "which projects use runner"},
		related:     []string{actionRunnerGet, actionRunnerListProject, actionRunnerEnableProject, actionRunnerDisableProject},
		description: "List the projects a runner is assigned to by runner_id, limited to those the caller can read, with pagination. Returns: projects with id, name, path, visibility, default branch, web URL and namespace, plus pagination metadata. See also: gitlab_runner_get, gitlab_runner_list_project, gitlab_runner_enable_project.",
	},
}

func runnerParameterGuidance(actionName string) map[string]toolutil.ParameterGuidance {
	guidance := make(map[string]toolutil.ParameterGuidance)
	if runnerActionUsesRunnerID(actionName) {
		guidance["runner_id"] = toolutil.ParameterGuidance{
			SemanticRole: "runner_identifier",
			ValueSource:  "Use runner.list, runner.list_project, runner.list_group, or runner.get. runner_id is the global runner ID.",
			CommonConfusions: []string{
				"Do not pass project_id as runner_id.",
				"For project assignment actions, project_id identifies the project scope while runner_id identifies the runner.",
			},
		}
	}
	if runnerActionUsesProjectID(actionName) {
		guidance["project_id"] = toolutil.ParameterGuidance{
			SemanticRole: "scope_owner_project",
			ValueSource:  "Use project.get or project.list outputs. Accepts numeric ID or namespace/project path.",
			CommonConfusions: []string{
				"project_id identifies the project scope, not the runner.",
				"Use runner_id for the runner to enable, disable, reset, or inspect.",
			},
		}
	}
	if runnerActionUsesGroupID(actionName) {
		guidance["group_id"] = toolutil.ParameterGuidance{
			SemanticRole: "scope_owner_group",
			ValueSource:  "Use group.get or group.list outputs. Accepts numeric ID or full group path.",
		}
	}
	if len(guidance) == 0 {
		return nil
	}
	return guidance
}

func runnerActionUsesRunnerID(actionName string) bool {
	switch actionName {
	case "get", "update", "remove", "jobs", "projects", "enable_project", "disable_project", "delete_registered", "reset_token":
		return true
	default:
		return false
	}
}

func runnerActionUsesProjectID(actionName string) bool {
	switch actionName {
	case "list_project", "enable_project", "disable_project", "reset_project_reg_token":
		return true
	default:
		return false
	}
}

func runnerActionUsesGroupID(actionName string) bool {
	switch actionName {
	case "list_group", "reset_group_reg_token":
		return true
	default:
		return false
	}
}
