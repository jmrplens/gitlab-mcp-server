// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dorametrics

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionSpecs returns canonical specs for DORA metric actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		doraMetricReadSpec("project", toolutil.RouteAction(client, GetProjectMetrics), "gitlab_get_project_dora_metrics"),
		doraMetricReadSpec("group", toolutil.RouteAction(client, GetGroupMetrics), "gitlab_get_group_dora_metrics"),
		deploymentFrequencySpec(toolutil.RouteAction(client, GetDeploymentFrequency)),
	}
}

// deploymentFrequencyTool is the individual tool of the deployment frequency
// read, named domain first as every new action is.
const deploymentFrequencyTool = "gitlab_dora_metrics_deployment_frequency"

// deploymentFrequencySpec is the read of GET
// /projects/:id/analytics/deployment_frequency: the successful deployments to
// one named environment of a project, counted per bucket of a window. It is
// the older of GitLab's two deployment frequency reads, and the only one that
// filters by an environment's name rather than by its tier.
func deploymentFrequencySpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec("deployment_frequency", route, toolutil.ActionSpecOptions{
		Usage: "Counts the successful deployments to one environment of a project_id, by its name, in each bucket of a window " +
			"from `from` (inclusive) to `to` (exclusive, now by default). interval is the bucket size (all, the default, " +
			"monthly or daily). GitLab refuses a window longer than three months. For a prompt like `last 30 days`, compute " +
			"from as a date or timestamp and leave to out. To filter by environment tier rather than name, use dora_metrics.project.",
		Aliases: []string{
			deploymentFrequencyTool,
			"deployment frequency by environment",
			"successful deployments per day",
			"count deployments to an environment",
			"project analytics deployment frequency",
		},
		Tags:           []string{"analytics", "dora", "deployments"},
		RelatedActions: []string{"dora_metrics.project", "environment.deployment_list"},
		OpenWorld:      true,
		Edition:        "ultimate",
		OwnerPackage:   "dorametrics",
		IndividualTool: toolutil.IndividualToolSpec{
			Name:  deploymentFrequencyTool,
			Title: toolutil.TitleFromName(deploymentFrequencyTool),
			Description: "Count a project's successful deployments to one named environment over a window of up to three months. " +
				"Returns: one bucket per interval (all, monthly or daily) with its from and to dates and the number of deployments " +
				"that finished in it. See also: gitlab_get_project_dora_metrics.",
		},
		InputSchemaOverrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("interval", map[string]any{
				"enum": []any{"all", "monthly", "daily"},
			}),
		},
	})
}

func doraMetricReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Tags: []string{"analytics", "dora"},
		OpenWorld:      true,
		Edition:        "premium",
		OwnerPackage:   "dorametrics",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
		InputSchemaOverrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("metric", map[string]any{
				"enum": []any{"deployment_frequency", "lead_time_for_changes", "time_to_restore_service", "change_failure_rate"},
			}),
			toolutil.SchemaPropertyOverride("interval", map[string]any{
				"enum": []any{"daily", "monthly", "all"},
			}),
			// Environment.tiers, which ee/lib/api/dora/metrics.rb takes each
			// tier of the list from.
			toolutil.SchemaItemsEnumOverride("environment_tiers", "production", "staging", "testing", "development", "other"),
		},
	}
	switch name {
	case "project":
		options.Usage = "Retrieves one DORA metric (deployment_frequency, lead_time_for_changes, time_to_restore_service, or change_failure_rate) for a project_id over a date window. interval is the bucket size (daily, monthly, all). For a prompt like `last 30 days`, compute start_date and end_date as YYYY-MM-DD and pass them. There is no `days` or `days_back` parameter."
		options.Aliases = []string{
			individualTool,
			"project deployment frequency",
			"project lead time for changes",
			"project change failure rate",
			"project time to restore service",
			"project devops performance metrics",
		}
		options.RelatedActions = []string{"dora_metrics.group", "dora_metrics.deployment_frequency"}
		options.IndividualTool.Description = "Get the four DORA DevOps performance metrics for a project over a date window. Returns: one time series of date/value data points for the requested metric (deployment frequency, lead time for changes, time to restore service, or change failure rate), bucketed by interval. See also: gitlab_get_group_dora_metrics."
	case "group":
		options.Usage = "Retrieves one DORA metric (deployment_frequency, lead_time_for_changes, time_to_restore_service, or change_failure_rate) for a group_id over a date window. interval is the bucket size (daily, monthly, all). For a prompt like `last 30 days`, compute start_date and end_date as YYYY-MM-DD and pass them. There is no `days` or `days_back` parameter."
		options.Aliases = []string{
			individualTool,
			"group deployment frequency",
			"group lead time for changes",
			"group change failure rate",
			"group time to restore service",
			"group devops performance metrics",
		}
		options.RelatedActions = []string{"dora_metrics.project"}
		options.IndividualTool.Description = "Get the four DORA DevOps performance metrics aggregated across a group over a date window. Returns: one time series of date/value data points for the requested metric (deployment frequency, lead time for changes, time to restore service, or change failure rate), bucketed by interval. See also: gitlab_get_project_dora_metrics."
	}
	return toolutil.NewReadActionSpec(name, route, options)
}
