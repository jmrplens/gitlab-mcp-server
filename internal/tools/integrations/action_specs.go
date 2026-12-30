// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package integrations

import (
	"context"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	actionIntegrationList      = "project.integration_list"
	actionIntegrationGet       = "project.integration_get"
	actionIntegrationDelete    = "project.integration_delete"
	actionIntegrationSetJira   = "project.integration_set_jira"
	actionIntegrationSetGroup  = "project.integration_set_group"
	actionIntegrationListGroup = "project.integration_list_group"
	actionIntegrationGetGroup  = "project.integration_get_group"
	actionIntegrationDelGroup  = "project.integration_delete_group"
	actionGroupGet             = "group.get"
	tagIntegration             = "integration"
)

// ActionSpecs returns canonical specs for project integration actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		integrationReadSpec("integration_list", toolutil.RouteAction(client, List), "gitlab_list_integrations",
			"List all integrations (services) configured for a project, including their active status.\n\nReturns: JSON array of integration items with id, title, slug, and active flag.\n\nSee also: gitlab_get_integration, gitlab_set_jira_integration, gitlab_delete_integration."),
		integrationReadSpec("integration_get", toolutil.RouteAction(client, Get).WithMemberNeeds(slugNeeds(projectIntegrationSlugs)), "gitlab_get_integration",
			"Get details of a specific project integration by slug.\n\nReturns: JSON with integration details.\n\nSee also: gitlab_list_integrations, gitlab_delete_integration."),
		integrationDeleteSpec("integration_delete", toolutil.DestructiveAction(client, deleteOutput).WithMemberNeeds(slugNeeds(projectIntegrationDeleteSlugs)), "gitlab_delete_integration",
			"Delete (disable) a project integration by slug. gitlab-slack-application is the GitLab for Slack app.\n\nReturns: confirmation message.\n\nSee also: gitlab_list_integrations, gitlab_get_integration."),
		integrationCreateSpec("integration_set_jira", toolutil.RouteAction(client, SetJira), "gitlab_set_jira_integration",
			"Configure the Jira integration for a project. Sets up the connection to a Jira instance with URL, credentials, and event triggers. Requires confirmation.\n\nReturns: JSON with the configured Jira integration details.\n\nSee also: gitlab_list_integrations, gitlab_get_integration."),
		integrationCreateSpec("integration_set", toolutil.RouteAction(client, SetIntegration).WithMemberNeeds(slugNeeds(projectIntegrationSlugs)), "gitlab_set_integration",
			"Configure (create or update) any project integration by slug, passing the integration's documented parameters in a free-form `config` object. Use this generic action for integrations without a dedicated tool (e.g. slack, harbor, jenkins, google-play, apple-app-store, prometheus, microsoft-teams, mattermost, discord).\n\nCommon slugs: "+commonIntegrationSlugs+".\n\nThe `config` object is sent verbatim as the request body. See doc/api/integrations.md for the exact fields each integration accepts (for example slack expects `webhook`. Harbor expects `url`, `project_name`, `username`, `password`). Requires confirmation.\n\nReturns: JSON with the resulting integration details.\n\nSee also: gitlab_get_integration, gitlab_list_integrations, gitlab_delete_integration, gitlab_set_jira_integration."),

		// Generic group-level integration actions (group integration API mirrors the project one).
		groupIntegrationReadSpec("integration_list_group", toolutil.RouteAction(client, ListGroupIntegrations), "gitlab_list_group_integrations",
			"List all active integrations configured on a group. Requires Owner role (some integrations require GitLab Premium/Ultimate).\n\nReturns: JSON array of group integration items with id, title, slug, and active flag.\n\nSee also: gitlab_get_group_integration, gitlab_set_group_integration, gitlab_delete_group_integration."),
		groupIntegrationReadSpec("integration_get_group", toolutil.RouteAction(client, GetGroupIntegration).WithMemberNeeds(slugNeeds(groupIntegrationSlugs)), "gitlab_get_group_integration",
			"Get details of a specific group integration by slug. Requires Owner role on the group.\n\nReturns: JSON with the group integration details.\n\nSee also: gitlab_list_group_integrations, gitlab_set_group_integration, gitlab_delete_group_integration."),
		groupIntegrationCreateSpec("integration_set_group", toolutil.RouteAction(client, SetGroupIntegration).WithMemberNeeds(slugNeeds(groupIntegrationSlugs)), "gitlab_set_group_integration",
			"Configure (create or update) any group integration by slug, passing the integration's documented parameters in a free-form `config` object. Requires Owner role on the group (some integrations require GitLab Premium/Ultimate).\n\nThe `config` object is sent verbatim as the request body. See doc/api/group_integrations.md and doc/api/integrations.md for the per-integration fields. Requires confirmation.\n\nReturns: JSON with the resulting group integration details.\n\nSee also: gitlab_get_group_integration, gitlab_list_group_integrations, gitlab_delete_group_integration."),
		groupIntegrationDeleteSpec("integration_delete_group", toolutil.DestructiveAction(client, deleteGroupIntegrationOutput).WithMemberNeeds(slugNeeds(groupIntegrationDeleteSlugs)), "gitlab_delete_group_integration",
			"Delete (disable) a group integration by slug. Requires Owner role on the group.\n\nReturns: confirmation message.\n\nSee also: gitlab_list_group_integrations, gitlab_get_group_integration, gitlab_set_group_integration."),

		// Group-level Datadog integration (requires GitLab Premium/Ultimate on self-managed EE or GitLab.com).
		groupDatadogReadSpec("integration_get_group_datadog", toolutil.RouteAction(client, GetGroupDatadog), "gitlab_get_group_datadog_integration",
			"Read the Datadog integration configured on a group. Requires Owner role and GitLab Premium/Ultimate (self-managed EE or GitLab.com). The api_key is never returned.\n\nReturns: JSON with the group's Datadog integration details. The configuration lives in the nested properties object (api_url, datadog_env, datadog_service, datadog_site, datadog_tags, datadog_ci_visibility, archive_trace_events), which is the only shape it is published in. An older GitLab that sends the configuration flat is read into that same object.\n\nSee also: gitlab_set_group_datadog_integration, gitlab_delete_group_datadog_integration."),
		groupDatadogCreateSpec("integration_set_group_datadog", toolutil.RouteAction(client, SetGroupDatadog), "gitlab_set_group_datadog_integration",
			"Create or update the Datadog integration on a group. Requires Owner role and GitLab Premium/Ultimate (self-managed EE or GitLab.com). api_key is required on every call, use_inherited_settings=true included. api_url, datadog_env, datadog_service, datadog_site, datadog_tags, datadog_ci_visibility and archive_trace_events are optional. Requires confirmation.\n\nReturns: JSON with the updated Datadog integration details, whose configuration lives in the nested properties object.\n\nSee also: gitlab_get_group_datadog_integration, gitlab_delete_group_datadog_integration."),
		groupDatadogDeleteSpec("integration_delete_group_datadog", toolutil.DestructiveAction(client, deleteGroupDatadogOutput), "gitlab_delete_group_datadog_integration",
			"Remove the Datadog integration from a group. The stored api_key is cleared. Deletion is irreversible. Requires Owner role and GitLab Premium/Ultimate (self-managed EE or GitLab.com).\n\nReturns: confirmation message.\n\nSee also: gitlab_get_group_datadog_integration, gitlab_set_group_datadog_integration."),

		// The GitLab for Jira Cloud subscription and the Google Cloud setup scripts.
		toolutil.NewCreateActionSpec("jira_connect_subscribe", toolutil.RouteAction(client, SubscribeJiraConnect), integrationOptions(toolJiraConnectSubscribe,
			"Subscribe a group or user namespace to a GitLab for Jira Cloud installation, with the JWT the Jira app issued for it.\n\nReturns: the namespace and whether GitLab subscribed it.\n\nSee also: gitlab_list_integrations, gitlab_set_jira_integration.")),
		gitLabDotComSpec(integrationReadSpec("google_cloud_integration_script", toolutil.RouteAction(client, GetGoogleCloudIntegrationScript), toolGoogleCloudIntegrationScript,
			"Download the shell script that grants the Artifact Registry roles of the Google Cloud IAM integration in a Google Cloud project, for a project whose workload identity federation is set up. GitLab.com only.\n\nReturns: the script and its size.\n\nSee also: gitlab_list_integrations.")),
		gitLabDotComSpec(integrationReadSpec("google_cloud_runner_script", toolutil.RouteAction(client, GetGoogleCloudRunnerScript), toolGoogleCloudRunnerScript,
			"Download the shell script that prepares a Google Cloud project for GitLab runner provisioning. GitLab.com only.\n\nReturns: the script and its size.\n\nSee also: gitlab_list_integrations.")),
	}
}

// The individual tools of the Jira Cloud subscription and the Google Cloud
// setup scripts.
const (
	toolJiraConnectSubscribe         = "gitlab_project_jira_connect_subscribe"
	toolGoogleCloudIntegrationScript = "gitlab_project_google_cloud_integration_script"
	toolGoogleCloudRunnerScript      = "gitlab_project_google_cloud_runner_script"
)

// gitLabDotComSpec marks an action GitLab.com alone serves, on every tier:
// ee/lib/api/project_google_cloud_integration.rb answers not_found! unless
// the GitLab.com SaaS feature google_cloud_support is available, and GitLab's
// Google Cloud integration API page lists Free, Premium and Ultimate on
// GitLab.com. The catalog withholds it from a self-managed instance, which
// would answer every call with 404.
func gitLabDotComSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.GitLabDotComOnly = true
	return spec
}

func deleteOutput(ctx context.Context, client *gitlabclient.Client, input DeleteInput) (toolutil.DeleteOutput, error) {
	if err := Delete(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult(tagIntegration)
	return out, nil
}

func deleteGroupDatadogOutput(ctx context.Context, client *gitlabclient.Client, input DeleteGroupDatadogInput) (toolutil.DeleteOutput, error) {
	if err := DeleteGroupDatadog(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult(tagIntegration)
	return out, nil
}

func deleteGroupIntegrationOutput(ctx context.Context, client *gitlabclient.Client, input DeleteGroupIntegrationInput) (toolutil.DeleteOutput, error) {
	if err := DeleteGroupIntegration(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult(tagIntegration)
	return out, nil
}

func integrationReadSpec(name string, route toolutil.ActionRoute, individualTool, description string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, integrationOptions(individualTool, description))
}

// integrationSetUsage is what the four actions that configure an integration
// tell a model about the confirmation.
const integrationSetUsage = " Destructive: the call writes the whole integration, so GitLab sends the events it covers to the service the call names from then on and the credentials stored before are replaced and cannot be read back, so confirm with the user first."

// integrationSetSpec builds the spec of an action that configures an
// integration, from the options of its scope. The four of them are creates
// that ask for confirmation. Each call writes the integration whole: it
// names the service GitLab sends the project's or the group's events to
// from then on (a webhook, a URL, recipients), which is what adding a
// webhook does, and it replaces credentials GitLab never returns. The
// config of the two generic actions is a free map over dozens of slugs, so
// no argument tells the destination from a switch, and the typed two take
// their URL or their key on every call. integration_delete stops the
// delivery and recalls nothing. Only the destructive bit is added to the
// create.
func integrationSetSpec(name string, route toolutil.ActionRoute, options toolutil.ActionSpecOptions) toolutil.ActionSpec {
	options.Destructive = true
	options.Usage += integrationSetUsage
	return toolutil.NewCreateActionSpec(name, route, options)
}

func integrationCreateSpec(name string, route toolutil.ActionRoute, individualTool, description string) toolutil.ActionSpec {
	return integrationSetSpec(name, route, integrationOptions(individualTool, description))
}

func integrationDeleteSpec(name string, route toolutil.ActionRoute, individualTool, description string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, integrationOptions(individualTool, description))
}

func groupIntegrationReadSpec(name string, route toolutil.ActionRoute, individualTool, description string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, groupIntegrationOptions(individualTool, description))
}

func groupIntegrationCreateSpec(name string, route toolutil.ActionRoute, individualTool, description string) toolutil.ActionSpec {
	return integrationSetSpec(name, route, groupIntegrationOptions(individualTool, description))
}

func groupIntegrationDeleteSpec(name string, route toolutil.ActionRoute, individualTool, description string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, groupIntegrationOptions(individualTool, description))
}

func groupDatadogReadSpec(name string, route toolutil.ActionRoute, individualTool, description string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, groupDatadogOptions(individualTool, description))
}

func groupDatadogCreateSpec(name string, route toolutil.ActionRoute, individualTool, description string) toolutil.ActionSpec {
	return integrationSetSpec(name, route, groupDatadogOptions(individualTool, description))
}

func groupDatadogDeleteSpec(name string, route toolutil.ActionRoute, individualTool, description string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, groupDatadogOptions(individualTool, description))
}

// integrationActionMeta is the per-action discovery metadata (purpose-specific
// Usage sentence, natural-language aliases beyond the canonical tool name, and
// related canonical action IDs) used to satisfy the 1:1 metadata-completeness
// norm (R-META). The map is keyed by the individual tool name.
var integrationActionMeta = map[string]struct {
	usage   string
	aliases []string
	related []string
}{
	"gitlab_list_integrations": {
		usage:   "List every integration (service) wired up on a project to see what is active before reading or removing one.",
		aliases: []string{"list project integrations", "show project services", "what integrations are enabled"},
		related: []string{actionIntegrationGet, actionIntegrationSetJira, actionIntegrationDelete},
	},
	"gitlab_get_integration": {
		usage:   "Inspect one project integration by slug to read its active status and event-trigger configuration.",
		aliases: []string{"get integration details", "show service config", "view integration settings"},
		related: []string{actionIntegrationList, actionIntegrationDelete, actionIntegrationSetJira},
	},
	"gitlab_delete_integration": {
		usage:   "Disable and remove a project integration by slug when it is no longer needed.",
		aliases: []string{"disable integration", "remove project service", "turn off integration"},
		related: []string{actionIntegrationList, actionIntegrationGet},
	},
	"gitlab_set_jira_integration": {
		usage:   "Connect a project to a Jira instance, setting the URL, credentials, and which events sync to Jira. Every call turns the integration on, unless it inherits its settings, when the parent's state applies. Turn it off with " + actionIntegrationDelete + ".",
		aliases: []string{"configure jira", "set up jira integration", "connect project to jira"},
		related: []string{actionIntegrationList, actionIntegrationGet, actionIntegrationDelete},
	},
	"gitlab_set_integration": {
		usage:   "Configure any project integration by slug with a free-form config object when no dedicated tool exists (e.g. slack, harbor, jenkins, google-play). GitLab ignores active in config, so false does not turn an integration off: use " + actionIntegrationDelete + " for that.",
		aliases: []string{"configure integration", "set up project integration", "enable integration", "update integration config", "set slack integration", "set harbor integration", "set jenkins integration"},
		related: []string{actionIntegrationGet, actionIntegrationList, actionIntegrationDelete, actionIntegrationSetJira},
	},
	"gitlab_list_group_integrations": {
		usage:   "List every active integration wired up on a group to see what is enabled before reading or removing one.",
		aliases: []string{"list group integrations", "show group services", "what integrations are enabled on the group"},
		related: []string{actionIntegrationGetGroup, actionIntegrationSetGroup, actionIntegrationDelGroup},
	},
	"gitlab_get_group_integration": {
		usage:   "Inspect one group integration by slug to read its active status and configuration.",
		aliases: []string{"get group integration details", "show group service config", "view group integration settings"},
		related: []string{actionIntegrationListGroup, actionIntegrationSetGroup, actionIntegrationDelGroup},
	},
	"gitlab_set_group_integration": {
		usage:   "Configure any group integration by slug with a free-form config object, applying it across the group's projects. GitLab ignores active in config, so false does not turn an integration off: use " + actionIntegrationDelGroup + " for that.",
		aliases: []string{"configure group integration", "set up group integration", "enable group integration", "update group integration config"},
		related: []string{actionIntegrationGetGroup, actionIntegrationListGroup, actionIntegrationDelGroup},
	},
	"gitlab_delete_group_integration": {
		usage:   "Disable and remove a group integration by slug when it is no longer needed.",
		aliases: []string{"disable group integration", "remove group service", "turn off group integration"},
		related: []string{actionIntegrationListGroup, actionIntegrationGetGroup, actionIntegrationSetGroup},
	},
	"gitlab_get_group_datadog_integration": {
		usage:   "Read the Datadog integration on a group to confirm the configured site, env, service, and tags.",
		aliases: []string{"get group datadog config", "show group datadog integration", "view group datadog settings"},
		related: []string{"project.integration_set_group_datadog", "project.integration_delete_group_datadog", actionGroupGet},
	},
	"gitlab_set_group_datadog_integration": {
		usage:   "Create or update a group's Datadog integration so logs and CI traces forward to the chosen Datadog site. To keep pipeline variables from Datadog (GitLab 19.7), send datadog_exclude_pipeline_variables through " + actionIntegrationSetGroup + ", which takes any field of the integration.",
		aliases: []string{"configure group datadog", "set up group datadog", "update group datadog integration"},
		related: []string{"project.integration_get_group_datadog", "project.integration_delete_group_datadog", actionGroupGet},
	},
	"gitlab_delete_group_datadog_integration": {
		usage:   "Remove a group's Datadog integration and clear its stored API key when forwarding is no longer wanted.",
		aliases: []string{"disable group datadog", "remove group datadog integration", "delete group datadog config"},
		related: []string{"project.integration_get_group_datadog", "project.integration_set_group_datadog"},
	},
	toolJiraConnectSubscribe: {
		usage:   "Subscribe a namespace to a GitLab for Jira Cloud installation, the step the Jira app's configuration page takes, with the JWT the app issued. The JWT is sent to GitLab and never returned. Needs the Maintainer role on the namespace.",
		aliases: []string{"subscribe namespace to jira cloud", "link group to jira cloud app", "jira connect subscription"},
		related: []string{actionIntegrationList, actionIntegrationSetJira},
	},
	toolGoogleCloudIntegrationScript: {
		usage:   "Download the script that grants the Artifact Registry roles of a project's Google Cloud IAM integration in google_cloud_artifact_registry_project_id, which the script needs whatever enable_google_cloud_artifact_registry says; that flag, which GitLab requires, is sent as false when left out. The project's workload identity federation must be set up first. GitLab.com only, on every tier; Maintainer role.",
		aliases: []string{"google cloud integration setup script", "gcp iam integration script", "google artifact registry setup"},
		related: []string{actionIntegrationList, "project.google_cloud_runner_script"},
	},
	toolGoogleCloudRunnerScript: {
		usage:   "Download the script that prepares a Google Cloud project for GitLab runner provisioning, given its google_cloud_project_id. GitLab.com only, on every tier; Maintainer role.",
		aliases: []string{"google cloud runner setup script", "gcp runner provisioning script", "provision runners on google cloud"},
		related: []string{actionIntegrationList, "project.google_cloud_integration_script"},
	},
}

// applyIntegrationMeta overlays the per-action discovery metadata onto the
// shared spec options, replacing the generic Usage placeholder, the
// toolname-only alias, and the generic RelatedActions. Unknown tools keep the
// shared defaults.
func applyIntegrationMeta(opts toolutil.ActionSpecOptions, individualTool string) toolutil.ActionSpecOptions {
	meta, ok := integrationActionMeta[individualTool]
	if !ok {
		return opts
	}
	opts.Usage = meta.usage
	opts.Aliases = append([]string{individualTool}, meta.aliases...)
	opts.RelatedActions = append([]string(nil), meta.related...)
	switch individualTool {
	case "gitlab_get_integration":
		opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("slug", projectIntegrationSlugs...)}
	case "gitlab_delete_integration":
		opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("slug", projectIntegrationDeleteSlugs...)}
	case "gitlab_get_group_integration":
		opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("slug", groupIntegrationSlugs...)}
	case "gitlab_delete_group_integration":
		opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("slug", groupIntegrationDeleteSlugs...)}
	}
	return opts
}

func integrationOptions(individualTool, description string) toolutil.ActionSpecOptions {
	opts := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute integrations domain action.", Tags: []string{"project", tagIntegration},
		RelatedActions: []string{"project.get"},
		OpenWorld:      true,
		OwnerPackage:   "integrations",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool), Description: description},
	}
	return applyIntegrationMeta(opts, individualTool)
}

// groupIntegrationOptions returns the spec options shared by the generic
// group-level integration actions (list/get/set/delete). The group integration
// management API is Free tier (doc/api/group_integrations.md page tier = Free,
// Premium, Ultimate); it is gated on Owner role, not on a licensing tier.
func groupIntegrationOptions(individualTool, description string) toolutil.ActionSpecOptions {
	opts := integrationOptions(individualTool, description)
	opts.Tags = []string{"group", tagIntegration}
	if _, ok := integrationActionMeta[individualTool]; !ok {
		opts.RelatedActions = []string{actionGroupGet}
	}
	return applyIntegrationMeta(opts, individualTool)
}

// groupDatadogOptions returns the spec options shared by the three group-level
// Datadog integration actions. The group integration management API is Free tier
// (doc/api/group_integrations.md page tier = Free, Premium, Ultimate).
func groupDatadogOptions(individualTool, description string) toolutil.ActionSpecOptions {
	opts := integrationOptions(individualTool, description)
	opts.Tags = []string{"group", tagIntegration, "datadog"}
	// applyIntegrationMeta already set group-specific RelatedActions; only fall
	// back to the generic group.get when no per-action metadata was found.
	if _, ok := integrationActionMeta[individualTool]; !ok {
		opts.RelatedActions = []string{actionGroupGet}
	}
	return applyIntegrationMeta(opts, individualTool)
}
