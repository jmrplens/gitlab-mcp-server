// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package adminspecs

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/alertmanagement"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/appearance"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/applications"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/appstatistics"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/broadcastmessages"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/bulkimports"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/clusteragents"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/customattributes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dbmigrations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dependencyproxy"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/errortracking"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/features"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/importservice"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/license"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/metadata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/planlimits"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/securefiles"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/settings"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/sidekiq"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/systemhooks"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/terraformstates"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/topics"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/usagedata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	actionAdminSettingsGet = actionSettingsGet
	actionAdminMetadataGet = actionMetadataGet
)

// Owner packages. This package declares the instance-administration specs and
// issues no request of its own: every admin handler lives in the domain
// package its route names, and that is the package the request recording
// writes down. The owner is therefore stated per action, beside the route it
// has to agree with, and never as one name for the whole file.
//
// It matters because the owner is a join key rather than a label. The request
// inventory names a package and nothing else, so an action owned by a package
// that issues nothing can be joined to no recording at all, and an action
// owned by the wrong package is attributed to somebody else's requests.
// TestActionSpecs_OwnerPackage_IsThePackageTheHandlerComesFrom holds each of
// these against the package its route's input type comes from, so a
// copy-pasted constant fails rather than lands.
const (
	ownerActiveContext     = "activecontext"
	ownerAlertManagement   = "alertmanagement"
	ownerAppStatistics     = "appstatistics"
	ownerAppearance        = "appearance"
	ownerApplications      = "applications"
	ownerBroadcastMessages = "broadcastmessages"
	ownerBulkImports       = "bulkimports"
	ownerClusterAgents     = "clusteragents"
	ownerCustomAttributes  = "customattributes"
	ownerDataManagement    = "datamanagement"
	ownerDBMigrations      = "dbmigrations"
	ownerDependencyProxy   = "dependencyproxy"
	ownerErrorTracking     = "errortracking"
	ownerFeatures          = "features"
	ownerImportService     = "importservice"
	ownerLicense           = "license"
	ownerMetadata          = "metadata"
	ownerPlanLimits        = "planlimits"
	ownerSearchAdmin       = "searchadmin"
	ownerSecureFiles       = "securefiles"
	ownerSettings          = "settings"
	ownerSidekiq           = "sidekiq"
	ownerSystemHooks       = "systemhooks"
	ownerTerraformStates   = "terraformstates"
	ownerTopics            = "topics"
	ownerUsageData         = "usagedata"
	ownerZoekt             = "zoekt"
)

// adminOwnerTags is the domain tag set each owner package contributes to its
// own actions, beside the "admin" every action in this group carries.
//
// It is here because each of those packages used to declare a full set of
// specs of its own that nothing ever aggregated, and the tags were the part of
// that metadata this group had no copy of: a model searching for "sidekiq" or
// "secure file" matched the tag in a spec no surface served, while the served
// one was tagged "admin" and nothing else. The table is keyed by owner rather
// than by action because that is the grain the tags were written at, and it
// leaves an action free to append its own on top.
var adminOwnerTags = map[string][]string{
	ownerActiveContext:     {"active-context", "semantic-search"},
	ownerAdminTokens:       {"token"},
	ownerAICatalog:         {"ai-catalog", "duo"},
	ownerAlertManagement:   {"alert", "metric-image"},
	ownerAppStatistics:     {"statistics", "instance"},
	ownerAppearance:        {tagAppearance, "branding"},
	ownerApplications:      {"application"},
	ownerBillingAdmin:      {"billing", "subscription"},
	ownerBroadcastMessages: {"broadcast"},
	ownerBulkImports:       {"import"},
	ownerClusterAgents:     {"cluster-agent"},
	ownerCustomAttributes:  {"custom-attribute"},
	ownerDataManagement:    {"data-management", "geo"},
	ownerDBMigrations:      {"database"},
	ownerDependencyProxy:   {"dependency-proxy"},
	ownerErrorTracking:     {"error-tracking"},
	ownerExperiments:       {"experiment"},
	ownerFeatures:          {"feature"},
	ownerImportService:     {"import"},
	ownerInstanceSSHCerts:  {"ssh-certificate"},
	ownerLicense:           {"license"},
	ownerMetadata:          {"metadata", "version"},
	ownerPlanLimits:        {"plan-limit"},
	ownerSearchAdmin:       {"advanced-search", "knowledge-graph"},
	ownerSecureFiles:       {"secure-file"},
	ownerSettings:          {"settings", "application_settings"},
	ownerSidekiq:           {"sidekiq", "metrics"},
	ownerSystemHooks:       {"system-hook"},
	ownerTerraformStates:   {"terraform-state"},
	ownerTopics:            {"topic"},
	ownerUsageData:         {"usage-data"},
	ownerZoekt:             {"zoekt", "code-search"},
}

const (
	actionSystemHookGet      = "admin.system_hook_get"
	actionSettingsGet        = "admin.settings_get"
	actionBulkImportGet      = "admin.bulk_import_get"
	actionBulkImportEntList  = "admin.bulk_import_entity_list"
	actionUsageDataPing      = "admin.usage_data_service_ping"
	actionTerraformStateList = "admin.terraform_state_list"
	actionTerraformStateGet  = "admin.terraform_state_get"
	actionSystemHookList     = "admin.system_hook_list"
	actionSystemHookEdit     = "admin.system_hook_edit"
	actionClusterAgentTokLst = "admin.cluster_agent_token_list"
	actionTopicList          = "admin.topic_list"
	actionSystemHookTest     = "admin.system_hook_test"
	actionMetadataGet        = "admin.metadata_get"
	actionImportGitHub       = "admin.import_github"
	actionErrTrackingList    = "admin.error_tracking_list"
	actionErrTrackingGet     = "admin.error_tracking_get_settings"
	actionClusterAgentTokCrt = "admin.cluster_agent_token_create"
	actionBroadcastMsgList   = "admin.broadcast_message_list"
	tagAppearance            = "appearance"
	actionUsageDataQueries   = "admin.usage_data_queries"
	actionUsageDataNonSQL    = "admin.usage_data_non_sql_metrics"
	actionUsageDataMetaDefs  = "admin.usage_data_metric_definitions"
	actionTopicUpdate        = "admin.topic_update"
	actionTopicGet           = "admin.topic_get"
	actionTopicDelete        = "admin.topic_delete"
	actionTerraformStateLock = "admin.terraform_state_lock"
	actionSidekiqQueueMet    = "admin.sidekiq_queue_metrics"
	actionSidekiqProcMet     = "admin.sidekiq_process_metrics"
	actionSidekiqJobStats    = "admin.sidekiq_job_stats"
	actionSidekiqCmpMet      = "admin.sidekiq_compound_metrics"
	actionSecureFileList     = "admin.secure_file_list"
	actionSecureFileGet      = "admin.secure_file_get"
	actionSecureFileDel      = "admin.secure_file_delete"
	actionSecureFileCreate   = "admin.secure_file_create"
	actionFeatureSet         = "admin.feature_set"
	actionFeatureList        = "admin.feature_list"
	actionFeatureListDefs    = "admin.feature_list_definitions"
	actionFeatureDelete      = "admin.feature_delete"
	actionCustomAttrSet      = "admin.custom_attr_set"
	actionCustomAttrList     = "admin.custom_attr_list"
	actionCustomAttrGet      = "admin.custom_attr_get"
	actionCustomAttrDel      = "admin.custom_attr_delete"
	actionApplicationList    = "admin.application_list"
	actionApplicationCreate  = "admin.application_create"
	actionApplicationDelete  = "admin.application_delete"
	actionClusterAgentTokRev = "admin.cluster_agent_token_revoke"
	actionClusterAgentTokGet = "admin.cluster_agent_token_get"
	actionClusterAgentList   = "admin.cluster_agent_list"
	actionBulkImportList     = "admin.bulk_import_list"
	actionBroadcastMsgUpd    = "admin.broadcast_message_update"
	actionBroadcastMsgGet    = "admin.broadcast_message_get"
	actionBroadcastMsgDel    = "admin.broadcast_message_delete"
	actionAlertImgUpload     = "admin.alert_metric_image_upload"
	actionAlertImgUpdate     = "admin.alert_metric_image_update"
	actionAlertImgList       = "admin.alert_metric_image_list"
	actionAlertImgDelete     = "admin.alert_metric_image_delete"
)

// adminAreas are the builders of the admin actions issue 1614 reached, one
// per area and each in a file of its own beside its discovery metadata, in
// the order the catalog lists them after the actions below. They are separate
// so that each area is added and changed without touching another's lines.
var adminAreas = []func(*gitlabclient.Client) []toolutil.ActionSpec{
	projectInfraSpecs,
	databaseSpecs,
	governanceSpecs,
	billingSpecs,
	searchSpecs,
}

// ActionSpecs returns canonical specs for gitlab_admin meta-tool actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	specs := baseSpecs(client)
	for _, area := range adminAreas {
		specs = append(specs, area(client)...)
	}
	return specs
}

// baseSpecs returns the admin actions that predate the per-area files.
func baseSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		adminReadSpec("topic_list", ownerTopics, toolutil.RouteAction(client, topics.List), "gitlab_list_topics"),
		adminReadSpec("topic_get", ownerTopics, toolutil.RouteAction(client, topics.Get), "gitlab_get_topic"),
		adminCreateSpec("topic_create", ownerTopics, toolutil.RouteAction(client, topics.Create), "gitlab_create_topic"),
		adminUpdateSpec("topic_update", ownerTopics, toolutil.RouteAction(client, topics.Update), "gitlab_update_topic"),
		adminDeleteSpec("topic_delete", ownerTopics, toolutil.DestructiveVoidAction(client, topics.Delete), "gitlab_delete_topic"),
		adminSettingsGetSpec(client),
		adminUpdateSpec("settings_update", ownerSettings, toolutil.RouteAction(client, settings.Update).WithMemberNeeds(settings.EditionNeeds()), "gitlab_update_settings"),
		adminAppearanceGetSpec(client),
		adminAppearanceUpdateSpec(client),
		adminReadSpec("broadcast_message_list", ownerBroadcastMessages, toolutil.RouteAction(client, broadcastmessages.List), "gitlab_list_broadcast_messages"),
		adminReadSpec("broadcast_message_get", ownerBroadcastMessages, toolutil.RouteAction(client, broadcastmessages.Get), "gitlab_get_broadcast_message"),
		adminCreateSpec("broadcast_message_create", ownerBroadcastMessages, toolutil.RouteAction(client, broadcastmessages.Create), "gitlab_create_broadcast_message"),
		adminUpdateSpec("broadcast_message_update", ownerBroadcastMessages, toolutil.RouteAction(client, broadcastmessages.Update), "gitlab_update_broadcast_message"),
		adminDeleteSpec("broadcast_message_delete", ownerBroadcastMessages, toolutil.DestructiveAction(client, broadcastmessages.DeleteOutput), "gitlab_delete_broadcast_message"),
		adminReadSpec("feature_list", ownerFeatures, toolutil.RouteAction(client, features.List), "gitlab_list_features"),
		adminReadSpec("feature_list_definitions", ownerFeatures, toolutil.RouteAction(client, features.ListDefinitions), "gitlab_list_feature_definitions"),
		adminUpdateCreateIndividualSpec("feature_set", ownerFeatures, features.SetRoute(client), "gitlab_set_feature_flag"),
		adminDeleteSpec("feature_delete", ownerFeatures, toolutil.DestructiveVoidAction(client, features.Delete), "gitlab_delete_feature_flag"),
		licenseSpec(adminReadSpec("license_get", ownerLicense, toolutil.RouteAction(client, license.Get), "gitlab_get_license")),
		licenseSpec(adminCreateSpec("license_add", ownerLicense, toolutil.RouteAction(client, license.Add), "gitlab_add_license")),
		licenseSpec(adminDeleteSpec("license_delete", ownerLicense, toolutil.DestructiveVoidAction(client, license.Delete), "gitlab_delete_license")),
		adminReadSpec("system_hook_list", ownerSystemHooks, toolutil.RouteAction(client, systemhooks.List), "gitlab_list_system_hooks"),
		adminReadSpec("system_hook_get", ownerSystemHooks, toolutil.RouteAction(client, systemhooks.Get), "gitlab_get_system_hook"),
		adminConfirmedCreateSpec("system_hook_add", ownerSystemHooks, toolutil.RouteAction(client, systemhooks.Add), "gitlab_add_system_hook"),
		adminSystemHookEditSpec(client),
		// Classified as a create, not a read, and deliberately without an
		// annotation override. Firing a test event makes GitLab POST a sample
		// payload to the hook's URL, which is an observable side effect on a
		// third-party endpoint even though nothing on the instance changes.
		// The override that used to claim read-only here was inert anyway:
		// IndividualToolAnnotationOverrides.NarrowingOnly drops any claim that
		// widens the base classification, so it never reached a served tool.
		adminCreateSpec("system_hook_test", ownerSystemHooks, toolutil.RouteAction(client, systemhooks.Test), "gitlab_test_system_hook"),
		adminSystemHookSetURLVariableSpec(client),
		adminSystemHookDeleteURLVariableSpec(client),
		adminDeleteSpec("system_hook_delete", ownerSystemHooks, toolutil.DestructiveVoidAction(client, systemhooks.Delete), "gitlab_delete_system_hook"),
		adminReadSpec("sidekiq_queue_metrics", ownerSidekiq, toolutil.RouteAction(client, sidekiq.GetQueueMetrics), "gitlab_get_sidekiq_queue_metrics"),
		adminReadSpec("sidekiq_process_metrics", ownerSidekiq, toolutil.RouteAction(client, sidekiq.GetProcessMetrics), "gitlab_get_sidekiq_process_metrics"),
		adminReadSpec("sidekiq_job_stats", ownerSidekiq, toolutil.RouteAction(client, sidekiq.GetJobStats), "gitlab_get_sidekiq_job_stats"),
		adminReadSpec("sidekiq_compound_metrics", ownerSidekiq, toolutil.RouteAction(client, sidekiq.GetCompoundMetrics), "gitlab_get_sidekiq_compound_metrics"),
		adminReadSpec("plan_limits_get", ownerPlanLimits, toolutil.RouteAction(client, planlimits.Get).WithMemberNeeds(planNeeds()), "gitlab_get_plan_limits"),
		adminUpdateSpec("plan_limits_change", ownerPlanLimits, toolutil.RouteAction(client, planlimits.Change).WithMemberNeeds(planNeeds()), "gitlab_change_plan_limits"),
		adminReadSpec("usage_data_service_ping", ownerUsageData, toolutil.RouteAction(client, usagedata.GetServicePing), "gitlab_get_service_ping"),
		adminReadSpec("usage_data_non_sql_metrics", ownerUsageData, toolutil.RouteAction(client, usagedata.GetNonSQLMetrics), "gitlab_get_non_sql_metrics"),
		adminReadSpec("usage_data_queries", ownerUsageData, toolutil.RouteAction(client, usagedata.GetQueries), "gitlab_get_usage_queries"),
		adminReadSpec("usage_data_metric_definitions", ownerUsageData, toolutil.RouteAction(client, usagedata.GetMetricDefinitions), "gitlab_get_metric_definitions"),
		adminCreateSpec("usage_data_track_event", ownerUsageData, toolutil.RouteAction(client, usagedata.TrackEvent), "gitlab_track_event"),
		adminCreateSpec("usage_data_track_events", ownerUsageData, toolutil.RouteAction(client, usagedata.TrackEvents), "gitlab_track_events"),
		adminDeleteSpec("db_migration_mark", ownerDBMigrations, onDatabase("database", toolutil.DestructiveAction(client, dbmigrations.Mark)), "gitlab_mark_migration"),
		adminReadSpec("application_list", ownerApplications, toolutil.RouteAction(client, applications.List), "gitlab_list_applications"),
		adminCreateSpec("application_create", ownerApplications, toolutil.RouteAction(client, applications.Create), "gitlab_create_application"),
		adminConfirmedCreateSpec("application_renew_secret", ownerApplications, toolutil.RouteAction(client, applications.RenewSecret), "gitlab_renew_application_secret"),
		adminDeleteSpec("application_delete", ownerApplications, toolutil.DestructiveVoidAction(client, applications.Delete), "gitlab_delete_application"),
		adminApplicationStatisticsGetSpec(client),
		adminMetadataGetSpec(client),
		adminReadSpec("custom_attr_list", ownerCustomAttributes, customattributes.AnswerUnresolved(toolutil.RouteAction(client, customattributes.List)), "gitlab_list_custom_attributes"),
		adminReadSpec("custom_attr_get", ownerCustomAttributes, customattributes.AnswerUnresolved(toolutil.RouteAction(client, customattributes.Get)), "gitlab_get_custom_attribute"),
		adminUpdateCreateIndividualSpec("custom_attr_set", ownerCustomAttributes, customattributes.AnswerUnresolved(toolutil.RouteAction(client, customattributes.Set)), "gitlab_set_custom_attribute"),
		adminDeleteSpec("custom_attr_delete", ownerCustomAttributes, customattributes.AnswerUnresolved(toolutil.DestructiveAction(client, customattributes.DeleteOutput)), "gitlab_delete_custom_attribute"),
		adminCreateSpec("bulk_import_start", ownerBulkImports, toolutil.RouteAction(client, bulkimports.StartMigration), "gitlab_start_bulk_import"),
		adminReadSpec("bulk_import_list", ownerBulkImports, toolutil.RouteAction(client, bulkimports.List), "gitlab_list_bulk_imports"),
		adminReadSpec("bulk_import_get", ownerBulkImports, toolutil.RouteAction(client, bulkimports.Get), "gitlab_get_bulk_import"),
		adminUpdateSpec("bulk_import_cancel", ownerBulkImports, toolutil.RouteAction(client, bulkimports.Cancel), "gitlab_cancel_bulk_import"),
		adminReadSpec("bulk_import_entity_list", ownerBulkImports, toolutil.RouteAction(client, bulkimports.ListEntities), "gitlab_list_bulk_import_entities"),
		adminReadSpec("bulk_import_entity_get", ownerBulkImports, toolutil.RouteAction(client, bulkimports.GetEntity), "gitlab_get_bulk_import_entity"),
		adminListSpec("bulk_import_entity_failures", ownerBulkImports, toolutil.RouteAction(client, bulkimports.ListEntityFailures), "gitlab_list_bulk_import_entity_failures"),
		adminReadSpec("error_tracking_list", ownerErrorTracking, toolutil.RouteAction(client, errortracking.ListClientKeys), "gitlab_list_error_tracking_client_keys"),
		adminCreateSpec("error_tracking_create", ownerErrorTracking, toolutil.RouteAction(client, errortracking.CreateClientKey), "gitlab_create_error_tracking_client_key"),
		adminDeleteSpec("error_tracking_delete", ownerErrorTracking, toolutil.DestructiveVoidAction(client, errortracking.DeleteClientKey), "gitlab_delete_error_tracking_client_key"),
		adminReadSpec("error_tracking_get_settings", ownerErrorTracking, toolutil.RouteAction(client, errortracking.GetSettings), "gitlab_get_error_tracking_settings"),
		adminUpdateSpec("error_tracking_update_settings", ownerErrorTracking, toolutil.RouteAction(client, errortracking.EnableDisable), "gitlab_enable_disable_error_tracking"),
		adminReadSpec("alert_metric_image_list", ownerAlertManagement, toolutil.RouteAction(client, alertmanagement.ListMetricImages), "gitlab_list_alert_metric_images"),
		adminCreateSpec("alert_metric_image_upload", ownerAlertManagement, toolutil.RouteAction(client, alertmanagement.UploadMetricImage), "gitlab_upload_alert_metric_image"),
		adminUpdateSpec("alert_metric_image_update", ownerAlertManagement, toolutil.RouteAction(client, alertmanagement.UpdateMetricImage), "gitlab_update_alert_metric_image"),
		adminDeleteSpec("alert_metric_image_delete", ownerAlertManagement, toolutil.DestructiveVoidAction(client, alertmanagement.DeleteMetricImage), "gitlab_delete_alert_metric_image"),
		adminReadSpec("secure_file_list", ownerSecureFiles, toolutil.RouteAction(client, securefiles.List), "gitlab_list_secure_files"),
		adminReadSpec("secure_file_get", ownerSecureFiles, toolutil.RouteAction(client, securefiles.Show), "gitlab_show_secure_file"),
		adminCreateSpec("secure_file_create", ownerSecureFiles, toolutil.RouteAction(client, securefiles.Create), "gitlab_create_secure_file"),
		adminDeleteSpec("secure_file_delete", ownerSecureFiles, toolutil.DestructiveVoidAction(client, securefiles.Remove), "gitlab_remove_secure_file"),
		adminReadSpec("terraform_state_list", ownerTerraformStates, toolutil.RouteAction(client, terraformstates.List), "gitlab_list_terraform_states"),
		adminReadSpec("terraform_state_get", ownerTerraformStates, toolutil.RouteAction(client, terraformstates.Get), "gitlab_get_terraform_state"),
		adminDeleteSpec("terraform_state_delete", ownerTerraformStates, toolutil.DestructiveVoidAction(client, terraformstates.Delete), "gitlab_delete_terraform_state"),
		adminUpdateSpec("terraform_state_lock", ownerTerraformStates, toolutil.RouteAction(client, terraformstates.Lock), "gitlab_lock_terraform_state"),
		adminTerraformStateUnlockSpec(client),
		adminDeleteSpec("terraform_version_delete", ownerTerraformStates, toolutil.DestructiveVoidAction(client, terraformstates.DeleteVersion), "gitlab_delete_terraform_state_version"),
		adminReadSpec("cluster_agent_list", ownerClusterAgents, toolutil.RouteAction(client, clusteragents.ListAgents), "gitlab_list_cluster_agents"),
		adminReadSpec("cluster_agent_get", ownerClusterAgents, toolutil.RouteAction(client, clusteragents.GetAgent), "gitlab_get_cluster_agent"),
		adminCreateSpec("cluster_agent_register", ownerClusterAgents, toolutil.RouteAction(client, clusteragents.RegisterAgent), "gitlab_register_cluster_agent"),
		adminDeleteSpec("cluster_agent_delete", ownerClusterAgents, toolutil.DestructiveVoidAction(client, clusteragents.DeleteAgent), "gitlab_delete_cluster_agent"),
		adminReadSpec("cluster_agent_token_list", ownerClusterAgents, toolutil.RouteAction(client, clusteragents.ListAgentTokens), "gitlab_list_cluster_agent_tokens"),
		adminReadSpec("cluster_agent_token_get", ownerClusterAgents, toolutil.RouteAction(client, clusteragents.GetAgentToken), "gitlab_get_cluster_agent_token"),
		adminCreateSpec("cluster_agent_token_create", ownerClusterAgents, toolutil.RouteAction(client, clusteragents.CreateAgentToken), "gitlab_create_cluster_agent_token"),
		adminDeleteSpec("cluster_agent_token_revoke", ownerClusterAgents, toolutil.DestructiveVoidAction(client, clusteragents.RevokeAgentToken), "gitlab_revoke_cluster_agent_token"),
		adminDeleteSpec("dependency_proxy_delete", ownerDependencyProxy, toolutil.DestructiveVoidAction(client, dependencyproxy.Purge), "gitlab_purge_dependency_proxy"),
		adminCreateSpec("import_github", ownerImportService, toolutil.RouteAction(client, importservice.ImportFromGitHub), "gitlab_import_from_github"),
		adminUpdateSpec("import_cancel_github", ownerImportService, toolutil.RouteAction(client, importservice.CancelGitHubImport), "gitlab_cancel_github_import"),
		premiumSpec(adminUpdateSpec("import_restore_github_updates", ownerImportService, toolutil.RouteAction(client, importservice.RestoreGitHubUpdates), "gitlab_admin_import_restore_github_updates")),
		adminCreateSpec("import_gists", ownerImportService, toolutil.RouteVoidAction(client, importservice.ImportGists), "gitlab_import_github_gists"),
		adminCreateSpec("import_bitbucket", ownerImportService, toolutil.RouteAction(client, importservice.ImportFromBitbucketCloud), "gitlab_import_from_bitbucket_cloud"),
		adminCreateSpec("import_bitbucket_server", ownerImportService, toolutil.RouteAction(client, importservice.ImportFromBitbucketServer), "gitlab_import_from_bitbucket_server"),
	}
}

func adminReadSpec(name, owner string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, adminOptions(owner, individualTool))
}

// adminListSpec is adminReadSpec for a list the output's shape cannot show:
// one published beside the identifiers it was asked for, with no pagination
// block, which the catalog would derive as a read of one object.
func adminListSpec(name, owner string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := adminOptions(owner, individualTool)
	options.ContentKind = toolutil.ActionSpecContentList
	return toolutil.NewReadActionSpec(name, route, options)
}

func adminCreateSpec(name, owner string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, adminOptions(owner, individualTool))
}

// adminConfirmedCreateSpec is a create that asks for confirmation. Only the
// destructive bit is added: the constructor stays the create's, since
// repeating any of these calls creates another object. Three actions take it:
//
//   - application_renew_secret: renewing an OAuth application's secret
//     invalidates the previous one at once and no call brings it back, so
//     every client configured with it stops authenticating until it is given
//     the new value: a credential revoked with another issued in its place,
//     which the catalog classifies as it does a revocation.
//   - system_hook_add: a system hook deletes nothing, and from then on GitLab
//     posts the events of the whole instance (users and projects created,
//     with their addresses, pushes and merge requests of every project) to
//     the host named in its url, which is a parameter a model can take from
//     text the user never read. That is what project.hook_add and
//     project.mirror_add are destructive for, at the widest scope, and
//     system_hook_delete stops the delivery without recalling what was sent.
//   - ssh_cert_create: whoever holds the private key of the certificate
//     authority it adds can sign in over SSH as any user of the instance from
//     then on, which is what group.ssh_cert_create is destructive for at the
//     scope of one group. See governanceSpecs in governance.go.
func adminConfirmedCreateSpec(name, owner string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := adminOptions(owner, individualTool)
	options.Destructive = true
	return toolutil.NewCreateActionSpec(name, route, options)
}

func adminUpdateSpec(name, owner string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, adminOptions(owner, individualTool))
}

func adminDeleteSpec(name, owner string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, adminOptions(owner, individualTool))
}

func adminUpdateCreateIndividualSpec(name, owner string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	individualIdempotent := false
	options := adminOptions(owner, individualTool)
	options.IndividualTool.AnnotationOverrides.Idempotent = &individualIdempotent
	return toolutil.NewUpdateActionSpec(name, route, options)
}

func adminSystemHookEditSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := adminOptions(ownerSystemHooks, "gitlab_edit_system_hook")
	options.IndividualTool.Description = "Edit an instance system hook, including event triggers, SSL verification, URL settings, custom headers and delivery logging. Pointing it at another URL or replacing a token, a URL variable or a custom header requires confirmation. Returns: the updated system hook object. See also: gitlab_get_system_hook, gitlab_list_system_hooks, gitlab_test_system_hook."
	return toolutil.NewUpdateActionSpec("system_hook_edit", toolutil.RouteAction(client, systemhooks.Edit), options)
}

func adminSystemHookSetURLVariableSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := adminOptions(ownerSystemHooks, "gitlab_set_system_hook_url_variable")
	options.IndividualTool.Description = "Create or update one URL variable for an instance system hook. Replacing a variable the hook already has requires confirmation. Returns: a success status and message naming the variable key. See also: gitlab_edit_system_hook, gitlab_get_system_hook."
	return toolutil.NewUpdateActionSpec("system_hook_set_url_variable", toolutil.RouteVoidAction(client, systemhooks.SetURLVariable), options)
}

func adminSystemHookDeleteURLVariableSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := adminOptions(ownerSystemHooks, "gitlab_delete_system_hook_url_variable")
	options.IndividualTool.Description = "Delete one URL variable from an instance system hook. Returns: a success status and message naming the variable key. See also: gitlab_set_system_hook_url_variable, gitlab_get_system_hook."
	return toolutil.NewDeleteActionSpec("system_hook_delete_url_variable", toolutil.DestructiveVoidAction(client, systemhooks.DeleteURLVariable), options)
}

func adminSettingsGetSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := adminOptions(ownerSettings, "gitlab_get_settings")
	options.Usage = "Read current GitLab application settings. Send names for a few of the eight hundred, with what the ones this server describes take and do. Credentials are shown as REDACTED. Use this for instance or application settings, not for server metadata or version information."
	options.Aliases = []string{"application settings", "instance settings", "current settings", "admin settings", "gitlab settings"}
	options.RelatedActions = []string{"admin.settings_update", "admin.appearance_get", actionAdminMetadataGet}
	options.IndividualTool.Description = "Get the current GitLab application (instance) settings. Returns: the full application settings object including sign-up, visibility, CI/CD, and rate-limit configuration, or with names only the settings they match, what the ones this server describes take and do, and the others in undescribed_settings. A credential is shown as REDACTED. See also: gitlab_update_settings, gitlab_get_appearance, gitlab_get_metadata."
	return toolutil.NewReadActionSpec("settings_get", toolutil.RouteAction(client, settings.Get), options)
}

func adminMetadataGetSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := adminOptions(ownerMetadata, "gitlab_get_metadata")
	options.Usage = "Read GitLab instance metadata such as version, revision and, from GitLab 19.6, the licensed plan. Do not use this for application settings."
	options.Aliases = []string{"instance metadata", "gitlab version", "server metadata", "gitlab revision"}
	options.RelatedActions = []string{actionAdminSettingsGet, "admin.app_statistics_get", "server.health_check"}
	options.IndividualTool.Description = "Get GitLab instance metadata such as version, revision, KAS endpoints, enterprise edition flag, and the plan the instance is licensed for (GitLab 19.6 and later). Returns: the current instance metadata object. See also: gitlab_server_status, gitlab_get_settings, gitlab_get_application_statistics."
	return toolutil.NewReadActionSpec("metadata_get", toolutil.RouteAction(client, metadata.Get), options)
}

func adminAppearanceGetSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := adminOptions(ownerAppearance, "gitlab_get_appearance")
	options.Usage = "Read the current GitLab application appearance and branding settings. Use this for logos, banners, PWA labels, and instance message colors rather than general application settings or version metadata."
	options.Aliases = []string{tagAppearance, "application appearance", "instance appearance", "branding settings", "gitlab appearance"}
	options.RelatedActions = []string{actionAdminSettingsGet, actionAdminMetadataGet, "admin.appearance_update"}
	options.IndividualTool.Description = "Get the current GitLab application appearance and branding settings. Returns: the instance appearance object including title, messages, logos, and PWA labels. See also: gitlab_update_appearance, gitlab_get_settings, gitlab_get_metadata."
	return toolutil.NewReadActionSpec("appearance_get", toolutil.RouteAction(client, appearance.Get), options)
}

func adminAppearanceUpdateSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := adminOptions(ownerAppearance, "gitlab_update_appearance")
	options.Usage = "Update GitLab application appearance and branding settings such as title, messages, colors, PWA labels, and profile guidance text. Requires administrator access and changes the instance UI immediately."
	options.Aliases = []string{"update appearance", "change appearance", "update branding", "change branding", "appearance settings update"}
	options.RelatedActions = []string{"admin.appearance_get", actionAdminSettingsGet, actionAdminMetadataGet}
	options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		"title": {
			SemanticRole:   "instance_brand_title",
			ValueSource:    "Instance branding title shown in the GitLab UI header.",
			ExampleBinding: `params.title:"GitLab Engineering"`,
		},
		"message_background_color": {
			SemanticRole:     "hex_color",
			ValueSource:      "Hex color string such as #e75e40 for the appearance banner background.",
			CommonConfusions: []string{"Provide a CSS-style hex color such as #ffffff. Do not send color names or RGB tuples."},
		},
		"message_font_color": {
			SemanticRole:     "hex_color",
			ValueSource:      "Hex color string such as #ffffff for the appearance banner text.",
			CommonConfusions: []string{"Provide a CSS-style hex color such as #000000. Do not send color names or RGB tuples."},
		},
	}
	options.IndividualTool.Description = "Update GitLab application appearance and branding settings. Returns: the updated appearance object after GitLab applies the change. See also: gitlab_get_appearance, gitlab_get_settings, gitlab_get_metadata."
	return toolutil.NewUpdateActionSpec("appearance_update", toolutil.RouteAction(client, appearance.Update), options)
}

func adminApplicationStatisticsGetSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := adminOptions(ownerAppStatistics, "gitlab_get_application_statistics")
	options.Usage = "Read GitLab instance-wide application statistics such as totals for users, groups, projects, issues, and merge requests. Requires administrator access."
	options.Aliases = []string{"application statistics", "instance statistics", "gitlab statistics", "admin statistics"}
	options.RelatedActions = []string{actionAdminMetadataGet, "server.health_check"}
	options.IndividualTool.Description = "Get GitLab application statistics for the current instance. Returns: aggregate counts for users, groups, projects, issues, merge requests, and related records. See also: gitlab_get_metadata, gitlab_server_status."
	return toolutil.NewReadActionSpec("app_statistics_get", toolutil.RouteAction(client, appstatistics.Get), options)
}

func adminTerraformStateUnlockSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := adminOptions(ownerTerraformStates, "gitlab_unlock_terraform_state")
	options.Tags = append(options.Tags, "terraform", "terraform_state", "state", "lock", "unlock")
	options.Usage = "Unlock a GitLab Terraform state by project_id and state name. Use params.name for the Terraform state name. Do not send the state name as id. Pass lock_id to release only the lock taken under that ID, or leave it out to release the lock whatever its ID."
	options.Aliases = []string{"terraform_state.unlock", "unlock terraform state", "unlock terraform state lock", "terraform state unlock"}
	options.RelatedActions = []string{actionTerraformStateGet, actionTerraformStateLock, actionTerraformStateList}
	options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		"name": {
			SemanticRole: "terraform_state_name",
			ValueSource:  "Terraform state name from the prompt or admin.terraform_state_list output.",
			CommonConfusions: []string{
				"Do not send the state name as id. Use params.name.",
			},
		},
	}
	options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("name", map[string]any{"description": "Terraform state name. Use params.name for values such as production or eval-unlock-123. Do not use id."}),
	}
	options.IndividualTool.Description = "Unlock a project Terraform state by project_id and state name, by the lock's lock_id or whatever its ID. Returns: whether the lock was released. See also: gitlab_lock_terraform_state, gitlab_get_terraform_state, gitlab_list_terraform_states."
	return toolutil.NewDeleteActionSpec("terraform_state_unlock", toolutil.DestructiveAction(client, terraformstates.Unlock), options)
}

// adminOptions builds the shared options for one admin action. The owner is
// the domain package whose handler the action routes to, never this one: see
// the owner constants above for why the distinction is load-bearing.
func adminOptions(owner, individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute adminspecs domain action.", Tags: adminTags(owner),
		OpenWorld:      true,
		OwnerPackage:   owner,
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	decorateAdminMeta(&options, individualTool)
	// Assigned unconditionally: nothing above sets InputSchemaOverrides, so the
	// length guard this replaced wrote nil over nil for every action the switch
	// does not name and could not change an answer either way.
	options.InputSchemaOverrides = adminInputSchemaOverrides(individualTool)
	return options
}

// adminTags returns a fresh tag slice for one owner: "admin" first, then
// whatever adminOwnerTags holds for it. A new slice per call, because an
// action that appends its own tags would otherwise write into the table.
func adminTags(owner string) []string {
	tags := make([]string, 0, 1+len(adminOwnerTags[owner]))
	tags = append(tags, "admin")
	return append(tags, adminOwnerTags[owner]...)
}

// enterprisePlans are the plans Enterprise Edition adds to default, the only
// one Community Edition has: ee/app/models/ee/gitlab_subscriptions/
// system_defined/plan.rb overrides all_plans at v19.7.0-ee. Its build decides,
// with or without a license.
var enterprisePlans = []string{
	"free", "bronze", "silver", "premium", "gold", "ultimate",
	"ultimate_trial", "ultimate_trial_paid_customer", "premium_trial", "opensource",
}

// planNeeds says it by the path of each value of plan_name
// ([toolutil.ActionRoute.WithMemberNeeds]).
func planNeeds() map[string]string {
	needs := make(map[string]string, len(enterprisePlans))
	for _, plan := range enterprisePlans {
		needs[plan] = toolutil.NeedsEnterpriseBuild
	}
	return toolutil.ValueNeeds("plan_name", needs)
}

// adminInputSchemaOverrides returns the JSON Schema patches for admin actions
// whose parameters GitLab restricts to a closed set or to a format, or whose
// description read as a value list when the value is free-form. Every enum is taken from the
// GitLab API documentation, or from the `values:` list the API enforces when
// the documentation names none (bulk import statuses), never from the SDK,
// which types all of these as plain strings. Descriptions are replaced only
// where the struct tag disagreed with GitLab.
func adminInputSchemaOverrides(individualTool string) []toolutil.InputSchemaOverride {
	switch individualTool {
	case "gitlab_create_broadcast_message", "gitlab_update_broadcast_message":
		// Docs: https://docs.gitlab.com/api/broadcast_messages/
		// API: lib/api/admin/broadcast_messages.rb restricts both to the
		// System::BroadcastMessage enums; the docs list the themes, and
		// dark/light were missing from the struct tag. target_access_levels
		// is held to ALLOWED_TARGET_ACCESS_LEVELS, which has no Security
		// Manager (issue 1280).
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("broadcast_type", "banner", "notification"),
			toolutil.BroadcastTargetAccessLevels.SchemaItemsOverride("target_access_levels"),
			toolutil.SchemaPropertyOverride("theme", map[string]any{
				"enum":        []any{"indigo", "light-indigo", "blue", "light-blue", "green", "light-green", "red", "light-red", "dark", "light"},
				"description": "Color theme, banners only: indigo (default), light-indigo, blue, light-blue, green, light-green, red, light-red, dark, or light.",
			}),
		}
	case "gitlab_list_bulk_imports", "gitlab_list_bulk_import_entities", toolOfflineImportList:
		// Docs: https://docs.gitlab.com/api/bulk_imports/ say only "Import status";
		// API: lib/api/bulk_imports.rb enforces BulkImport.all_human_statuses and
		// BulkImports::Entity.all_human_statuses, and an offline import takes
		// Import::Offline::Import.all_human_statuses at GitLab 19.7, the same six
		// states in all three.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("status", "created", "started", "finished", "timeout", "failed", "canceled"),
		}
	case "gitlab_start_bulk_import":
		// Docs: https://docs.gitlab.com/api/bulk_imports/#start-a-new-group-or-project-migration
		// The source instance's URL sits inside configuration, where the
		// central URL format does not reach, so find's example published it
		// with no format (issue 1272).
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("entities.source_type", "group_entity", "project_entity"),
			toolutil.SchemaFormatOverride("configuration.url", "uri"),
		}
	case "gitlab_update_settings":
		// API: lib/api/settings.rb declares some eight hundred settings. The
		// package names the few a wrong value is expensive for and the closed
		// lists, and leaves the object open to the rest.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("settings", map[string]any{"properties": settings.UpdateSettingsProperties()}),
		}
	case toolCreditCardValidation:
		// API: lib/api/users.rb requires credit_card_validated_at as a
		// DateTime, and the handler refuses any other value before the
		// request.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaFormatOverride("credit_card_validated_at", "date-time"),
		}
	case toolMinutesCreate:
		// API: ee/lib/api/ci/minutes.rb requires each pack's expires_at as a
		// Date; the central date format reaches top-level parameters only,
		// so a pack's is published here.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaFormatOverride("packs.expires_at", "date"),
		}
	case "gitlab_import_from_bitbucket_cloud":
		// API: lib/api/import_bitbucket.rb sends bitbucket_email to Bitbucket
		// as the account the API token authenticates, an Atlassian account's
		// email address, and find's example wrote "value" for it (issue 1272).
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaFormatOverride("bitbucket_email", "email"),
		}
	case "gitlab_list_custom_attributes", "gitlab_get_custom_attribute", "gitlab_set_custom_attribute", "gitlab_delete_custom_attribute":
		// Docs: https://docs.gitlab.com/api/custom_attributes/ (users, groups, projects);
		// resource_type selects the endpoint family and the handler rejects any other value.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("resource_type", "user", "group", "project"),
		}
	case "gitlab_mark_migration", toolPendingMigrations, toolBBMList, toolBBMGet, toolBBMPause, toolBBMResume,
		toolBBOList, toolBBOGet, toolBBOStop, toolBBORestart:
		return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("database", databaseNames...)}
	case toolDictionaryList:
		return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("database_name", databaseNames...)}
	case toolDictionaryGet:
		// API: lib/api/admin/dictionary.rb declares these two alone at GitLab
		// 19.7.
		return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("database_name", "main", "ci")}
	case "gitlab_get_plan_limits", "gitlab_change_plan_limits":
		// API: lib/api/admin/plan_limits.rb takes
		// GitlabSubscriptions::SystemDefined::Plan.all_plans, the plans of
		// GitLab.com and its trials beside default.
		return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("plan_name",
			append([]string{"default"}, enterprisePlans...)...)}
	case toolOfflineImportCreate:
		return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("entities.source_type", "group_entity", "project_entity")}
	case toolOfflineExportList:
		// API: Import::Offline::Export.all_human_statuses at GitLab 19.7.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("status", "created", "started", "finished", "failed", "canceled"),
		}
	case "gitlab_add_system_hook", "gitlab_edit_system_hook":
		// API: lib/api/system_hooks.rb takes WebHook.branch_filter_strategies.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("branch_filter_strategy", "wildcard", "regex", "all_branches"),
		}
	case "gitlab_set_feature_flag":
		// Docs: https://docs.gitlab.com/api/features/#set-or-create-a-feature
		// key: "percentage_of_actors or percentage_of_time (default)";
		// project: a path, or several separated by commas, so no enum.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("key", "percentage_of_actors", "percentage_of_time"),
			toolutil.SchemaPropertyOverride("project", map[string]any{
				"description": "Project path such as gitlab-org/gitlab-foss. Separate several paths with commas.",
			}),
		}
	case "gitlab_create_application":
		// Docs: https://docs.gitlab.com/api/applications/#create-an-application
		// An instance application belongs to no user, so GitLab refuses a
		// scope reaching personal projects on it.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("granular_scopes.access", applications.AccessValues...),
			toolutil.SchemaPropertyOverride("granular_scopes.access", map[string]any{
				"description": "Resources the scope reaches: all_memberships (every project and group the authorizing user is a member of), selected_memberships (the projects and groups named in project_ids and group_ids), user (the user's own profile, tokens and namespaces) or instance.",
			}),
		}
	case "gitlab_import_from_github":
		// Docs: https://docs.gitlab.com/api/import/
		// API: lib/api/import_github.rb holds pagination_limit to 1..100.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("timeout_strategy", "optimistic", "pessimistic"),
			toolutil.SchemaPropertyOverride("pagination_limit", map[string]any{"minimum": 1, "maximum": 100}),
		}
	case "gitlab_import_from_bitbucket_server":
		// Docs: https://docs.gitlab.com/api/import/ (the row of the GitHub import).
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("timeout_strategy", "optimistic", "pessimistic"),
		}
	}
	return nil
}

// adminActionMetaEntry is the discovery metadata for one admin action.
type adminActionMetaEntry struct {
	usage       string
	aliases     []string
	related     []string
	description string
	// guidance names the parameters whose meaning a model gets wrong without
	// being told, keyed as the input schema spells them. Only parameters the
	// action's own input declares belong here: the projection refuses a spec
	// whose guidance names a parameter the schema has no property for.
	guidance map[string]toolutil.ParameterGuidance
}

// decorateAdminMeta fills non-generic Usage, natural-language Aliases,
// RelatedActions, and the "Returns: … See also: …" individual-tool description
// for every admin action that would otherwise inherit the generic placeholder
// metadata from adminOptions. Actions whose dedicated builders already set rich
// metadata (settings_get, metadata_get, appearance_*, app_statistics_get,
// system_hook_edit/set/delete URL variable, terraform_state_unlock) are absent
// from the map and left untouched. When an entry omits usage, any tailored Usage
// already set by a dedicated builder is preserved while aliases, related actions,
// and the description are still added.
func decorateAdminMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	for _, table := range adminMetaTables {
		if meta, ok := table[individualTool]; ok {
			applyAdminMeta(options, meta)
			return
		}
	}
}

// adminMetaTables are the discovery metadata tables decorateAdminMeta reads:
// the shared one below and one per area file. An individual tool name is a
// key of one table at most, which
// TestAdminMetaTables_EveryToolIsDescribedOnce holds.
var adminMetaTables = []map[string]adminActionMetaEntry{
	adminActionMeta,
	projectInfraMeta,
	databaseMeta,
	governanceMeta,
	billingMeta,
	searchMeta,
}

// applyAdminMeta copies onto options the fields this entry states, and only
// those: a field the entry omits keeps whatever the dedicated builder wrote,
// which is how the three system-hook entries carry aliases and related actions
// for an action whose description is written by hand. The preservation is the
// contract rather than an accident of the table as it stands today, so it is
// asserted directly instead of through the specs, where no entry omits an
// alias list and nothing would notice a field being overwritten with nothing.
func applyAdminMeta(options *toolutil.ActionSpecOptions, meta adminActionMetaEntry) {
	if meta.usage != "" {
		options.Usage = meta.usage
	}
	if len(meta.aliases) > 0 {
		options.Aliases = append([]string(nil), meta.aliases...)
	}
	if len(meta.related) > 0 {
		options.RelatedActions = append([]string(nil), meta.related...)
	}
	if meta.description != "" {
		options.IndividualTool.Description = meta.description
	}
	for name, guidance := range meta.guidance {
		if options.ParameterGuidance == nil {
			options.ParameterGuidance = make(map[string]toolutil.ParameterGuidance, len(meta.guidance))
		}
		options.ParameterGuidance[name] = guidance
	}
}

// Parameter guidance several actions of one family share. A sibling pair such
// as admin.topic_get and admin.topic_delete takes the same identifier and is
// confused in the same way, so the sentence a model reads for one is the
// sentence it reads for the other, written once.
var (
	guidanceTopicID = toolutil.ParameterGuidance{
		SemanticRole:   "topic_id",
		ValueSource:    "Topic numeric ID from admin.topic_list or admin.topic_get output.",
		ExampleBinding: "params.topic_id:1",
	}
	guidanceBroadcastMessageID = toolutil.ParameterGuidance{
		SemanticRole:   "broadcast_message_id",
		ValueSource:    "Broadcast message numeric ID from admin.broadcast_message_list or admin.broadcast_message_get output.",
		ExampleBinding: "params.id:1",
	}
	guidanceClusterAgentID = toolutil.ParameterGuidance{
		SemanticRole:   "cluster_agent_id",
		ValueSource:    "Agent numeric ID from admin.cluster_agent_list or admin.cluster_agent_get output.",
		ExampleBinding: "params.agent_id:5",
	}
	guidanceOAuthApplicationID = toolutil.ParameterGuidance{
		SemanticRole:   "oauth_application_id",
		ValueSource:    "Numeric application ID from admin.application_list output.",
		ExampleBinding: "params.id:12",
	}
	guidanceCustomAttrResourceID = toolutil.ParameterGuidance{
		SemanticRole:     "target_resource",
		ValueSource:      "The numeric ID of the resource, or its name: the full path of a group or a project, or the username of a user.",
		ExampleBinding:   `params.resource_id:"group/project"`,
		CommonConfusions: []string{"resource_type says what the value names, so a project's path needs resource_type project. A name is read into its ID with one more request first."},
	}
	guidancePlanName = toolutil.ParameterGuidance{
		SemanticRole:   "plan_name",
		ValueSource:    "Plan name whose limits are read or changed: default on a self-managed instance, which has no other plan.",
		ExampleBinding: `params.plan_name:"default"`,
	}
	guidanceFeatureFlagName = toolutil.ParameterGuidance{
		SemanticRole:   "feature_flag_name",
		ValueSource:    "Feature flag name from admin.feature_list or admin.feature_list_definitions output.",
		ExampleBinding: `params.name:"flag1"`,
	}
)

// adminActionMeta maps each individual admin tool to its discovery metadata.
// Entries cover every admin action that routes through the shared adminOptions
// placeholder; actions handled by dedicated builders with bespoke metadata are
// intentionally omitted so their tailored text is preserved.
//
// A flat, reviewable lookup table: one entry per admin action.
var adminActionMeta = map[string]adminActionMetaEntry{
	"gitlab_list_topics": {
		usage:       "List instance project topics, optionally filtered by a search term. Topics group related projects across the instance.",
		aliases:     []string{"list topics", "show project topics", "browse topics"},
		related:     []string{actionTopicGet, "admin.topic_create", actionTopicUpdate},
		description: "List instance project topics. Returns: an array of topics with id, name, title, description, and project counts. See also: gitlab_get_topic, gitlab_create_topic.",
	},
	"gitlab_get_topic": {
		usage:       "Get one instance project topic by its numeric topic id.",
		aliases:     []string{"get topic", "show topic", "topic details"},
		related:     []string{actionTopicList, actionTopicUpdate, actionTopicDelete},
		description: "Get a single project topic by id. Returns: the topic with id, name, title, description, avatar, and project count. See also: gitlab_list_topics, gitlab_update_topic.",
		guidance:    map[string]toolutil.ParameterGuidance{"topic_id": guidanceTopicID},
	},
	"gitlab_create_topic": {
		usage:       "Create a new instance project topic (admin only). Provide name and title, and optionally description and avatar.",
		aliases:     []string{"create topic", "add topic", "new project topic"},
		related:     []string{actionTopicList, actionTopicUpdate, actionTopicDelete},
		description: "Create an instance project topic. Returns: the created topic with id, name, title, and description. See also: gitlab_update_topic, gitlab_list_topics.",
	},
	"gitlab_update_topic": {
		usage:       "Update an existing project topic by id (admin only). Send only the fields to change: name, title, description, avatar, or remove_avatar to remove the image.",
		aliases:     []string{"update topic", "edit topic", "rename topic"},
		related:     []string{actionTopicGet, actionTopicList, actionTopicDelete},
		description: "Update a project topic. Returns: the updated topic. See also: gitlab_get_topic, gitlab_delete_topic.",
		guidance:    map[string]toolutil.ParameterGuidance{"topic_id": guidanceTopicID},
	},
	"gitlab_delete_topic": {
		usage:       "Delete a project topic by id (admin only). Projects keep their other topics. This only removes the topic definition.",
		aliases:     []string{"delete topic", "remove topic", "drop project topic"},
		related:     []string{actionTopicGet, actionTopicList, "admin.topic_create"},
		description: "Delete a project topic. Returns: a success status. See also: gitlab_get_topic, gitlab_create_topic.",
		guidance:    map[string]toolutil.ParameterGuidance{"topic_id": guidanceTopicID},
	},
	"gitlab_update_settings": {
		usage:       "Update GitLab application (instance) settings such as sign-up restrictions, default visibility, CI/CD defaults, rate limits, and feature toggles. Send only the keys to change. Read unconfirmed_settings in the answer: GitLab drops a setting its license lacks without an error. Requires administrator access.",
		aliases:     []string{"update application settings", "change instance settings", "configure gitlab settings", "edit admin settings"},
		related:     []string{actionSettingsGet, "admin.appearance_update", actionMetadataGet},
		description: "Update GitLab application settings, any of those GitLab 19.7 takes. Returns: the application settings object GitLab answered with, its credentials shown as REDACTED, and in unconfirmed_settings the ones of the patch it does not show as sent. An unknown name, or a value a setting does not take, is refused with what it takes and nothing is sent, so the patch is all or nothing. See also: gitlab_get_settings, gitlab_update_appearance.",
		guidance: map[string]toolutil.ParameterGuidance{
			"settings": {
				SemanticRole:   "settings_patch",
				ValueSource:    "Map of setting keys to desired values, in the snake_case spelling the GitLab API expects.",
				ExampleBinding: `params.settings:{"signup_enabled":false}`,
			},
		},
	},
	"gitlab_list_broadcast_messages": {
		usage:       "List all broadcast messages shown to users across the instance, including active and scheduled banners and notifications.",
		aliases:     []string{"list broadcast messages", "show announcements", "instance banners"},
		related:     []string{actionBroadcastMsgGet, "admin.broadcast_message_create", actionBroadcastMsgUpd},
		description: "List instance broadcast messages. Returns: an array of broadcast messages with id, message, theme, target, starts_at, and ends_at. See also: gitlab_get_broadcast_message, gitlab_create_broadcast_message.",
	},
	"gitlab_get_broadcast_message": {
		usage:       "Get one broadcast message by id.",
		aliases:     []string{"get broadcast message", "show announcement", "broadcast details"},
		related:     []string{actionBroadcastMsgList, actionBroadcastMsgUpd, actionBroadcastMsgDel},
		description: "Get a broadcast message by id. Returns: the message with text, theme, target, and schedule. See also: gitlab_list_broadcast_messages, gitlab_update_broadcast_message.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceBroadcastMessageID},
	},
	"gitlab_create_broadcast_message": {
		usage:       "Create a broadcast message banner or notification (admin only). Provide message text and optionally theme, target_path, broadcast_type, dismissable, starts_at, and ends_at.",
		aliases:     []string{"create broadcast message", "add announcement", "post instance banner"},
		related:     []string{actionBroadcastMsgList, actionBroadcastMsgUpd, actionBroadcastMsgDel},
		description: "Create a broadcast message. Returns: the created message with id, theme, target, and schedule. See also: gitlab_update_broadcast_message, gitlab_list_broadcast_messages.",
	},
	"gitlab_update_broadcast_message": {
		usage:       "Update a broadcast message by id (admin only). Send only the fields to change such as message, theme, schedule, or target.",
		aliases:     []string{"update broadcast message", "edit announcement", "change instance banner"},
		related:     []string{actionBroadcastMsgGet, actionBroadcastMsgList, actionBroadcastMsgDel},
		description: "Update a broadcast message. Returns: the updated message. See also: gitlab_get_broadcast_message, gitlab_delete_broadcast_message.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceBroadcastMessageID},
	},
	"gitlab_delete_broadcast_message": {
		usage:       "Delete a broadcast message by id (admin only), removing the banner or notification from the instance.",
		aliases:     []string{"delete broadcast message", "remove announcement", "dismiss instance banner"},
		related:     []string{actionBroadcastMsgGet, actionBroadcastMsgList, "admin.broadcast_message_create"},
		description: "Delete a broadcast message. Returns: a success status. See also: gitlab_get_broadcast_message, gitlab_create_broadcast_message.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceBroadcastMessageID},
	},
	"gitlab_list_features": {
		usage:       "List all defined feature flags and their current gate state on the instance. Use list_feature_definitions for the flag catalog with metadata.",
		aliases:     []string{"list feature flags", "show feature toggles", "instance features"},
		related:     []string{actionFeatureListDefs, actionFeatureSet, actionFeatureDelete},
		description: "List instance feature flags. Returns: an array of features with name, state, and gates (boolean, actors, groups, percentages). See also: gitlab_list_feature_definitions, gitlab_set_feature_flag.",
	},
	"gitlab_list_feature_definitions": {
		usage:       "List feature flag definitions (the catalog) with metadata such as type, group, default state, and introduction milestone.",
		aliases:     []string{"list feature definitions", "feature flag catalog", "show feature metadata"},
		related:     []string{actionFeatureList, actionFeatureSet, actionFeatureDelete},
		description: "List feature flag definitions. Returns: an array of definitions with name, type, default_enabled, group, and milestone. See also: gitlab_list_features, gitlab_set_feature_flag.",
	},
	"gitlab_set_feature_flag": {
		usage:       "Set or update a feature flag's gate (admin only). Provide name and a value such as true/false, a percentage, or scope it to feature_group, user, group, namespace, project, repository, organization, runner, or endpoint.",
		aliases:     []string{"set feature flag", "enable feature flag", "toggle feature", "configure feature gate"},
		related:     []string{actionFeatureList, actionFeatureListDefs, actionFeatureDelete},
		description: "Set a feature flag gate. Returns: the updated feature with its name, state, and gate values. See also: gitlab_list_features, gitlab_delete_feature_flag.",
		guidance: map[string]toolutil.ParameterGuidance{
			"name": guidanceFeatureFlagName,
			"value": {
				SemanticRole:   "feature_flag_value",
				ValueSource:    "Desired gate value: a boolean, a percentage, or a string GitLab accepts for the gate.",
				ExampleBinding: "params.value:true",
			},
			"endpoint": {
				SemanticRole:   "feature_flag_endpoint",
				ValueSource:    "Caller ID of the code path: the method and route pattern of a REST endpoint, or the controller and action.",
				ExampleBinding: `params.endpoint:"GET /api/v4/projects/:id"`,
			},
		},
	},
	"gitlab_delete_feature_flag": {
		usage:       "Delete a feature flag by name (admin only), removing all of its gates and resetting it to its default state. GitLab can answer success and keep a flag that was first set less than a minute before, so delete such a flag again a minute later.",
		aliases:     []string{"delete feature flag", "remove feature toggle", "reset feature gate"},
		related:     []string{actionFeatureList, actionFeatureSet, actionFeatureListDefs},
		description: "Delete a feature flag. Returns: a success status, which GitLab can also give when it kept a flag first set less than a minute before. Delete such a flag again a minute later. See also: gitlab_set_feature_flag, gitlab_list_features.",
		guidance:    map[string]toolutil.ParameterGuidance{"name": guidanceFeatureFlagName},
	},
	"gitlab_get_license": {
		usage:       "Get the currently installed GitLab Enterprise license, including plan, expiration, user limits, and add-on entitlements. Requires administrator access.",
		aliases:     []string{"get license", "show current license", "instance license details", "license status"},
		related:     []string{"admin.license_add", "admin.license_delete", actionMetadataGet},
		description: "Get the active instance license. Returns: the license with plan, expires_at, user_limit, active_users, and add-ons. See also: gitlab_add_license, gitlab_delete_license.",
	},
	"gitlab_add_license": {
		usage:       "Install a new GitLab Enterprise license (admin only). Provide the license key string. Replaces the active license entitlements.",
		aliases:     []string{"add license", "install license", "upload license key", "activate license"},
		related:     []string{"admin.license_get", "admin.license_delete"},
		description: "Add a GitLab Enterprise license. Returns: the installed license with plan, expiration, and entitlements. See also: gitlab_get_license, gitlab_delete_license.",
		guidance: map[string]toolutil.ParameterGuidance{
			"license": {
				SemanticRole:   "license_payload",
				ValueSource:    "The encoded license text the administrator was issued, sent whole.",
				ExampleBinding: `params.license:"base64-license-data"`,
			},
		},
	},
	"gitlab_delete_license": {
		usage:       "Delete an installed license by id (admin only). Removing the active license downgrades the instance to Community/Free features.",
		aliases:     []string{"delete license", "remove license", "uninstall license"},
		related:     []string{"admin.license_get", "admin.license_add"},
		description: "Delete an instance license. Returns: a success status. See also: gitlab_get_license, gitlab_add_license.",
		guidance: map[string]toolutil.ParameterGuidance{
			"id": {
				SemanticRole:   "license_id",
				ValueSource:    "License numeric ID from admin.license_get or admin.license_add output.",
				ExampleBinding: "params.id:1",
			},
		},
	},
	"gitlab_list_system_hooks": {
		usage:       "List instance-wide system hooks that fire on global events such as project, group, user, and key changes, one page at a time with page and per_page. Distinct from per-project webhooks.",
		aliases:     []string{"list system hooks", "show instance webhooks", "system hook list"},
		related:     []string{actionSystemHookGet, "admin.system_hook_add", actionSystemHookTest},
		description: "List instance system hooks. Returns: an array of system hooks with id, url, and event triggers, with pagination metadata. See also: gitlab_get_system_hook, gitlab_add_system_hook.",
	},
	"gitlab_get_system_hook": {
		usage:       "Get one instance system hook by its numeric hook id.",
		aliases:     []string{"get system hook", "show instance webhook", "system hook details"},
		related:     []string{actionSystemHookList, actionSystemHookEdit, actionSystemHookTest},
		description: "Get a system hook by id. Returns: the system hook with url, event triggers, and SSL verification setting. See also: gitlab_list_system_hooks, gitlab_edit_system_hook.",
	},
	"gitlab_add_system_hook": {
		usage:       "Add an instance system hook (admin only). Provide url and optionally a token, SSL verification flag, custom_headers, url_variables, which event triggers to enable, and which deliveries to record. " + toolutil.HookAddUsage,
		aliases:     []string{"add system hook", "create instance webhook", "register system hook"},
		related:     []string{actionSystemHookList, actionSystemHookEdit, actionSystemHookTest},
		description: "Add an instance system hook. Requires confirmation. Returns: the created system hook with id, url, and triggers. See also: gitlab_edit_system_hook, gitlab_test_system_hook.",
	},
	"gitlab_test_system_hook": {
		usage:       "Fire a test event against an instance system hook by id to verify it is reachable and configured correctly.",
		aliases:     []string{"test system hook", "ping system hook", "verify instance webhook"},
		related:     []string{actionSystemHookGet, actionSystemHookEdit, actionSystemHookList},
		description: "Send a test event to a system hook. Returns: the delivery status of the test event. See also: gitlab_get_system_hook, gitlab_edit_system_hook.",
	},
	"gitlab_delete_system_hook": {
		usage:       "Delete an instance system hook by id (admin only), stopping it from receiving global event notifications.",
		aliases:     []string{"delete system hook", "remove instance webhook", "unregister system hook"},
		related:     []string{actionSystemHookGet, actionSystemHookList, "admin.system_hook_add"},
		description: "Delete an instance system hook. Returns: a success status. See also: gitlab_get_system_hook, gitlab_add_system_hook.",
	},
	// system_hook_edit/set_url_variable/delete_url_variable have dedicated builders
	// that set bespoke "Returns: … See also: …" descriptions; only Usage, Aliases,
	// and RelatedActions are filled here (description omitted to preserve the
	// builder text).
	"gitlab_edit_system_hook": {
		usage:   "Edit an instance system hook by id (admin only). Send only the fields to change: url, token, custom_headers, url_variables, event triggers, SSL verification, or which deliveries to record. " + toolutil.HookEditUsage,
		aliases: []string{"edit system hook", "update instance webhook", "change system hook"},
		related: []string{actionSystemHookGet, actionSystemHookList, actionSystemHookTest},
	},
	"gitlab_set_system_hook_url_variable": {
		usage:   "Create or update one URL variable for an instance system hook (admin only). Provide the hook id, variable key, and value. " + toolutil.HookSetValueUsage,
		aliases: []string{"set system hook url variable", "add system hook url variable", "configure system hook variable"},
		related: []string{"admin.system_hook_delete_url_variable", actionSystemHookEdit, actionSystemHookGet},
	},
	"gitlab_delete_system_hook_url_variable": {
		usage:   "Delete one URL variable from an instance system hook (admin only). Provide the hook id and variable key.",
		aliases: []string{"delete system hook url variable", "remove system hook url variable", "clear system hook variable"},
		related: []string{"admin.system_hook_set_url_variable", actionSystemHookEdit, actionSystemHookGet},
	},
	"gitlab_get_sidekiq_queue_metrics": {
		usage:       "Get Sidekiq background-job queue metrics for the instance, including per-queue backlog and latency.",
		aliases:     []string{"sidekiq queue metrics", "background job queues", "show sidekiq queues"},
		related:     []string{actionSidekiqProcMet, actionSidekiqJobStats, actionSidekiqCmpMet},
		description: "Get Sidekiq queue metrics. Returns: per-queue backlog and latency figures. See also: gitlab_get_sidekiq_process_metrics, gitlab_get_sidekiq_compound_metrics.",
	},
	"gitlab_get_sidekiq_process_metrics": {
		usage:       "Get Sidekiq process metrics for the instance, listing running Sidekiq processes and their state.",
		aliases:     []string{"sidekiq process metrics", "background job processes", "show sidekiq workers"},
		related:     []string{actionSidekiqQueueMet, actionSidekiqJobStats, actionSidekiqCmpMet},
		description: "Get Sidekiq process metrics. Returns: the list of Sidekiq processes with concurrency and queue assignments. See also: gitlab_get_sidekiq_queue_metrics, gitlab_get_sidekiq_compound_metrics.",
	},
	"gitlab_get_sidekiq_job_stats": {
		usage:       "Get aggregate Sidekiq job statistics for the instance such as processed, failed, and enqueued counts.",
		aliases:     []string{"sidekiq job stats", "background job statistics", "show sidekiq jobs"},
		related:     []string{actionSidekiqQueueMet, actionSidekiqProcMet, actionSidekiqCmpMet},
		description: "Get Sidekiq job statistics. Returns: aggregate counts of processed, failed, and enqueued jobs. See also: gitlab_get_sidekiq_queue_metrics, gitlab_get_sidekiq_compound_metrics.",
	},
	"gitlab_get_sidekiq_compound_metrics": {
		usage:       "Get all Sidekiq metrics in one call: queue, process, and job statistics combined.",
		aliases:     []string{"sidekiq compound metrics", "all sidekiq metrics", "combined background job metrics"},
		related:     []string{actionSidekiqQueueMet, actionSidekiqProcMet, actionSidekiqJobStats},
		description: "Get combined Sidekiq metrics. Returns: queue, process, and job statistics in a single object. See also: gitlab_get_sidekiq_queue_metrics, gitlab_get_sidekiq_job_stats.",
	},
	"gitlab_get_plan_limits": {
		usage:       "Get the configured plan limits for a plan (admin only). Leave plan_name out for default, the one plan a self-managed instance has, to read its resource caps.",
		aliases:     []string{"get plan limits", "show plan caps", "instance plan limits"},
		related:     []string{"admin.plan_limits_change", actionSettingsGet},
		description: "Get plan limits for a plan. Returns: every limit GitLab sends (package file sizes, CI/CD, dotenv, namespace storage, webhook and Service Desk rates) and the change history of the storage limits. See also: gitlab_change_plan_limits, gitlab_get_settings.",
		guidance:    map[string]toolutil.ParameterGuidance{"plan_name": guidancePlanName},
	},
	"gitlab_change_plan_limits": {
		usage:       "Change plan limits for a plan (admin only). Provide plan_name and only the package file size limits to change, such as npm_max_file_size. The other limits the read returns are not accepted here.",
		aliases:     []string{"change plan limits", "update plan caps", "set plan limits"},
		related:     []string{"admin.plan_limits_get", actionSettingsGet},
		description: "Change plan limits. Returns: every limit of the plan after the change, as the read returns them. See also: gitlab_get_plan_limits, gitlab_get_settings.",
		guidance:    map[string]toolutil.ParameterGuidance{"plan_name": guidancePlanName},
	},
	"gitlab_get_service_ping": {
		usage:       "Get the latest Service Ping (usage data) payload that GitLab reports for the instance.",
		aliases:     []string{"get service ping", "usage ping", "instance usage data"},
		related:     []string{actionUsageDataNonSQL, actionUsageDataQueries, actionUsageDataMetaDefs},
		description: "Get the Service Ping payload. Returns: the aggregated instance usage data report. See also: gitlab_get_non_sql_metrics, gitlab_get_usage_queries.",
	},
	"gitlab_get_non_sql_metrics": {
		usage:       "Get the non-SQL Service Ping metrics for the instance (metrics not derived from database queries).",
		aliases:     []string{"non-sql metrics", "service ping non-sql", "usage data non-sql metrics"},
		related:     []string{actionUsageDataPing, actionUsageDataQueries, actionUsageDataMetaDefs},
		description: "Get non-SQL usage metrics. Returns: the non-SQL portion of the Service Ping data. See also: gitlab_get_service_ping, gitlab_get_usage_queries.",
	},
	"gitlab_get_usage_queries": {
		usage:       "Get the SQL queries that GitLab uses to build Service Ping metrics, useful for auditing what usage data is collected.",
		aliases:     []string{"usage queries", "service ping queries", "usage data sql queries"},
		related:     []string{actionUsageDataPing, actionUsageDataNonSQL, actionUsageDataMetaDefs},
		description: "Get usage data queries. Returns: the SQL query definitions backing Service Ping metrics. See also: gitlab_get_service_ping, gitlab_get_metric_definitions.",
	},
	"gitlab_get_metric_definitions": {
		usage:       "Get the Service Ping metric definitions (the dictionary describing each usage metric, its category, and data type). Set include_paths to also learn which source file defines each one.",
		aliases:     []string{"metric definitions", "usage metric dictionary", "service ping metric definitions"},
		related:     []string{actionUsageDataPing, actionUsageDataQueries, actionUsageDataNonSQL},
		description: "Get usage metric definitions. Returns: the metric dictionary with key, description, and category for each Service Ping metric. See also: gitlab_get_service_ping, gitlab_get_usage_queries.",
	},
	"gitlab_track_event": {
		usage:       "Track a single internal usage event. Any signed-in user can call it. Provide the event name and optional context for usage analytics, the project by project_id or by project_path.",
		aliases:     []string{"track event", "record usage event", "send analytics event"},
		related:     []string{"admin.usage_data_track_events", actionUsageDataPing},
		description: "Track one usage event. Returns: a success status. See also: gitlab_track_events, gitlab_get_service_ping.",
		guidance: map[string]toolutil.ParameterGuidance{
			"event": {
				SemanticRole:   "usage_event_name",
				ValueSource:    "The single internal event name to record.",
				ExampleBinding: `params.event:"my_event"`,
			},
		},
	},
	"gitlab_track_events": {
		usage:       "Track multiple internal usage events in one call. Any signed-in user can call it. Provide an array of events with names and context.",
		aliases:     []string{"track events", "record usage events batch", "send analytics events"},
		related:     []string{"admin.usage_data_track_event", actionUsageDataPing},
		description: "Track multiple usage events. Returns: a success status. See also: gitlab_track_event, gitlab_get_service_ping.",
		guidance: map[string]toolutil.ParameterGuidance{
			"events": {
				SemanticRole:   "usage_event_batch",
				ValueSource:    "Array of event objects to record in one request.",
				ExampleBinding: `params.events:[{"event":"my_event"}]`,
			},
		},
	},
	"gitlab_mark_migration": {
		usage:       "Mark a pending database migration as successfully executed (admin only), so db:migrate skips it. Provide the migration version and, for a database other than main, its name. Use only for a failing migration judged safe to skip.",
		aliases:     []string{"mark migration", "mark database migration done", "force migration complete"},
		related:     []string{actionSettingsGet, actionMetadataGet},
		description: "Mark a database migration as complete. Returns: a success status. See also: gitlab_get_settings, gitlab_get_metadata.",
		guidance: map[string]toolutil.ParameterGuidance{
			"version": {
				SemanticRole:   "migration_version",
				ValueSource:    "The migration's timestamp version, as GitLab names it in the migration file.",
				ExampleBinding: "params.version:20240115100000",
			},
		},
	},
	"gitlab_list_applications": {
		usage:       "List instance-level OAuth applications registered for the GitLab instance (admin only).",
		aliases:     []string{"list applications", "list oauth applications", "instance oauth apps"},
		related:     []string{actionApplicationCreate, actionApplicationDelete},
		description: "List instance OAuth applications. Returns: an array of applications with id, application_id, name, redirect URIs, and scopes. See also: gitlab_create_application, gitlab_delete_application.",
	},
	"gitlab_create_application": {
		usage:       "Create an instance-level OAuth application (admin only). Provide name, redirect_uri, and scopes. Optionally mark it confidential, and declare its fine-grained permissions in granular_scopes.",
		aliases:     []string{"create application", "register oauth application", "add instance oauth app"},
		related:     []string{actionApplicationList, actionApplicationDelete},
		description: "Create an instance OAuth application. Returns: the application with application_id and secret (shown once). See also: gitlab_list_applications, gitlab_delete_application.",
		guidance: map[string]toolutil.ParameterGuidance{
			"name": {
				SemanticRole:   "oauth_application_name",
				ValueSource:    "Human-readable name for the OAuth application.",
				ExampleBinding: `params.name:"CI Dashboard"`,
			},
			"redirect_uri": {
				SemanticRole:   "oauth_redirect_uri",
				ValueSource:    "Authorized callback URL the OAuth flow returns to.",
				ExampleBinding: `params.redirect_uri:"https://example.com/oauth/callback"`,
			},
			"scopes": {
				SemanticRole:   "oauth_scopes",
				ValueSource:    "Space-delimited list of scopes GitLab OAuth supports.",
				ExampleBinding: `params.scopes:"read_user api"`,
			},
		},
	},
	"gitlab_renew_application_secret": {
		usage:       "Renew (rotate) the secret of an instance-level OAuth application by id (admin only). Destructive: the previous secret is invalidated immediately, so confirm with the user first, and update every client that uses it with the new value returned.",
		aliases:     []string{"renew application secret", "rotate oauth secret", "regenerate application secret", "reset oauth client secret"},
		related:     []string{actionApplicationList, actionApplicationCreate},
		description: "Renew an instance OAuth application secret. Requires confirmation. Returns: the application with its freshly generated secret (shown once). See also: gitlab_list_applications, gitlab_create_application.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceOAuthApplicationID},
	},
	"gitlab_delete_application": {
		usage:       "Delete an instance-level OAuth application by id (admin only), revoking its credentials.",
		aliases:     []string{"delete application", "remove oauth application", "revoke instance oauth app"},
		related:     []string{actionApplicationList, actionApplicationCreate},
		description: "Delete an instance OAuth application. Returns: a success status. See also: gitlab_list_applications, gitlab_create_application.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceOAuthApplicationID},
	},
	"gitlab_list_custom_attributes": {
		usage:       "List custom attributes set on a user, group, or project (admin only). Custom attributes are admin-only key/value metadata.",
		aliases:     []string{"list custom attributes", "show custom attributes", "custom metadata list"},
		related:     []string{actionCustomAttrGet, actionCustomAttrSet, actionCustomAttrDel},
		description: "List custom attributes for a resource. Returns: an array of key/value custom attributes. See also: gitlab_get_custom_attribute, gitlab_set_custom_attribute.",
		guidance:    map[string]toolutil.ParameterGuidance{"resource_id": guidanceCustomAttrResourceID},
	},
	"gitlab_get_custom_attribute": {
		usage:       "Get one custom attribute by key for a user, group, or project (admin only).",
		aliases:     []string{"get custom attribute", "show custom attribute", "read custom metadata"},
		related:     []string{actionCustomAttrList, actionCustomAttrSet, actionCustomAttrDel},
		description: "Get a custom attribute by key. Returns: the attribute with key and value. See also: gitlab_list_custom_attributes, gitlab_set_custom_attribute.",
		guidance:    map[string]toolutil.ParameterGuidance{"resource_id": guidanceCustomAttrResourceID},
	},
	"gitlab_set_custom_attribute": {
		usage:       "Set (create or update) a custom attribute by key on a user, group, or project (admin only). Provide key and value.",
		aliases:     []string{"set custom attribute", "create custom attribute", "update custom metadata"},
		related:     []string{actionCustomAttrList, actionCustomAttrGet, actionCustomAttrDel},
		description: "Set a custom attribute. Returns: the stored attribute with key and value. See also: gitlab_get_custom_attribute, gitlab_delete_custom_attribute.",
		guidance:    map[string]toolutil.ParameterGuidance{"resource_id": guidanceCustomAttrResourceID},
	},
	"gitlab_delete_custom_attribute": {
		usage:       "Delete a custom attribute by key from a user, group, or project (admin only).",
		aliases:     []string{"delete custom attribute", "remove custom attribute", "clear custom metadata"},
		related:     []string{actionCustomAttrList, actionCustomAttrGet, actionCustomAttrSet},
		description: "Delete a custom attribute. Returns: a success status. See also: gitlab_get_custom_attribute, gitlab_set_custom_attribute.",
		guidance:    map[string]toolutil.ParameterGuidance{"resource_id": guidanceCustomAttrResourceID},
	},
	"gitlab_start_bulk_import": {
		usage:       "Start a group/project migration by direct transfer from another GitLab instance. Provide the source instance URL, access token, and entities to import. Any signed-in user may start one once an administrator has enabled direct transfer. The access token needs the Owner role on a source group or the Maintainer role on a source project, and the user a role in the destination that can create subgroups or import projects.",
		aliases:     []string{"start bulk import", "migrate by direct transfer", "begin gitlab migration"},
		related:     []string{actionBulkImportList, actionBulkImportGet, actionBulkImportEntList},
		description: "Start a bulk import (direct transfer). Returns: the created bulk import with id and status. See also: gitlab_list_bulk_imports, gitlab_get_bulk_import.",
	},
	"gitlab_list_bulk_imports": {
		usage:       "List bulk imports (direct-transfer migrations) started by the authenticated user, with their status.",
		aliases:     []string{"list bulk imports", "show migrations", "direct transfer imports"},
		related:     []string{"admin.bulk_import_start", actionBulkImportGet, actionBulkImportEntList},
		description: "List bulk imports. Returns: an array of bulk imports with id, status, source_type, and timestamps. See also: gitlab_start_bulk_import, gitlab_get_bulk_import.",
	},
	"gitlab_get_bulk_import": {
		usage:       "Get one bulk import (direct-transfer migration) by id to inspect its overall status.",
		aliases:     []string{"get bulk import", "show migration", "bulk import status"},
		related:     []string{actionBulkImportList, "admin.bulk_import_cancel", actionBulkImportEntList},
		description: "Get a bulk import by id. Returns: the bulk import with status, source URL, and timestamps. See also: gitlab_list_bulk_imports, gitlab_list_bulk_import_entities.",
	},
	"gitlab_cancel_bulk_import": {
		usage:       "Cancel an in-progress bulk import (direct-transfer migration) by id.",
		aliases:     []string{"cancel bulk import", "stop migration", "abort direct transfer"},
		related:     []string{actionBulkImportGet, actionBulkImportList, actionBulkImportEntList},
		description: "Cancel a bulk import. Returns: the bulk import with its updated (canceled) status. See also: gitlab_get_bulk_import, gitlab_list_bulk_imports.",
	},
	"gitlab_list_bulk_import_entities": {
		usage:       "List the entities (groups and projects) being migrated within a bulk import, with per-entity status. Provide the bulk import id.",
		aliases:     []string{"list bulk import entities", "migration entities", "show import entities"},
		related:     []string{actionBulkImportGet, "admin.bulk_import_entity_get", "admin.bulk_import_entity_failures"},
		description: "List bulk import entities. Returns: an array of migrated entities with id, source_full_path, entity_type, and status. See also: gitlab_get_bulk_import_entity, gitlab_list_bulk_import_entity_failures.",
	},
	"gitlab_get_bulk_import_entity": {
		usage:       "Get one entity (group or project) within a bulk import by import id and entity id to inspect its migration status.",
		aliases:     []string{"get bulk import entity", "migration entity status", "show import entity"},
		related:     []string{actionBulkImportEntList, "admin.bulk_import_entity_failures", actionBulkImportGet},
		description: "Get a bulk import entity. Returns: the entity with source path, destination path, entity_type, and status. See also: gitlab_list_bulk_import_entities, gitlab_list_bulk_import_entity_failures.",
	},
	"gitlab_list_bulk_import_entity_failures": {
		usage:       "List the failures recorded for one bulk import entity, useful for diagnosing partial migrations. Provide import id and entity id.",
		aliases:     []string{"list bulk import entity failures", "migration failures", "show import errors"},
		related:     []string{"admin.bulk_import_entity_get", actionBulkImportEntList, actionBulkImportGet},
		description: "List bulk import entity failures. Returns: an array of failure records with relation, exception, and correlation id. See also: gitlab_get_bulk_import_entity, gitlab_list_bulk_import_entities.",
	},
	"gitlab_list_error_tracking_client_keys": {
		usage:       "List the error-tracking client keys configured for a project (used by the integrated error tracking feature). Provide project_id.",
		aliases:     []string{"list error tracking client keys", "error tracking keys", "show sentry client keys"},
		related:     []string{"admin.error_tracking_create", "admin.error_tracking_delete", actionErrTrackingGet},
		description: "List error-tracking client keys. Returns: an array of client keys with id, public_key, and sentry_dsn. See also: gitlab_create_error_tracking_client_key, gitlab_get_error_tracking_settings.",
	},
	"gitlab_create_error_tracking_client_key": {
		usage:       "Create an error-tracking client key for a project's integrated error tracking. Provide project_id.",
		aliases:     []string{"create error tracking client key", "add error tracking key", "new sentry client key"},
		related:     []string{actionErrTrackingList, "admin.error_tracking_delete", actionErrTrackingGet},
		description: "Create an error-tracking client key. Returns: the created client key with public_key and sentry_dsn. See also: gitlab_list_error_tracking_client_keys, gitlab_get_error_tracking_settings.",
	},
	"gitlab_delete_error_tracking_client_key": {
		usage:       "Delete an error-tracking client key from a project by project_id and key id.",
		aliases:     []string{"delete error tracking client key", "remove error tracking key", "revoke sentry client key"},
		related:     []string{actionErrTrackingList, "admin.error_tracking_create", actionErrTrackingGet},
		description: "Delete an error-tracking client key. Returns: a success status. See also: gitlab_list_error_tracking_client_keys, gitlab_create_error_tracking_client_key.",
		guidance: map[string]toolutil.ParameterGuidance{
			"key_id": {
				SemanticRole:   "error_tracking_key_id",
				ValueSource:    "Client key numeric ID from admin.error_tracking_list output.",
				ExampleBinding: "params.key_id:10",
			},
		},
	},
	"gitlab_get_error_tracking_settings": {
		usage:       "Get the integrated error-tracking settings for a project, including whether it is enabled. Provide project_id.",
		aliases:     []string{"get error tracking settings", "error tracking config", "show error tracking status"},
		related:     []string{"admin.error_tracking_update_settings", actionErrTrackingList},
		description: "Get error-tracking settings. Returns: the settings with active flag and integrated mode. See also: gitlab_enable_disable_error_tracking, gitlab_list_error_tracking_client_keys.",
	},
	"gitlab_enable_disable_error_tracking": {
		usage:       "Enable or disable integrated error tracking for a project. Provide project_id and the active flag (and integrated mode where applicable).",
		aliases:     []string{"enable error tracking", "disable error tracking", "toggle error tracking"},
		related:     []string{actionErrTrackingGet, actionErrTrackingList},
		description: "Enable or disable error tracking. Returns: the updated error-tracking settings. See also: gitlab_get_error_tracking_settings, gitlab_list_error_tracking_client_keys.",
	},
	"gitlab_list_alert_metric_images": {
		usage:       "List the metric images attached to an alert in a project's incident/alert management. Provide project_id and alert_iid.",
		aliases:     []string{"list alert metric images", "alert metric screenshots", "show alert images"},
		related:     []string{actionAlertImgUpload, actionAlertImgUpdate, actionAlertImgDelete},
		description: "List alert metric images. Returns: an array of metric images with id, filename, url, and url_text. See also: gitlab_upload_alert_metric_image, gitlab_update_alert_metric_image.",
	},
	"gitlab_upload_alert_metric_image": {
		usage:       "Upload a metric image to an alert in a project. Provide project_id, alert_iid, and the image file. Optionally a url and url_text.",
		aliases:     []string{"upload alert metric image", "attach alert screenshot", "add alert metric image"},
		related:     []string{actionAlertImgList, actionAlertImgUpdate, actionAlertImgDelete},
		description: "Upload an alert metric image. Returns: the uploaded metric image with id, filename, and url. See also: gitlab_list_alert_metric_images, gitlab_update_alert_metric_image.",
	},
	"gitlab_update_alert_metric_image": {
		usage:       "Update the url or url_text of an existing alert metric image. Provide project_id, alert_iid, and image id.",
		aliases:     []string{"update alert metric image", "edit alert image link", "change alert metric image"},
		related:     []string{actionAlertImgList, actionAlertImgUpload, actionAlertImgDelete},
		description: "Update an alert metric image. Returns: the updated metric image. See also: gitlab_list_alert_metric_images, gitlab_delete_alert_metric_image.",
	},
	"gitlab_delete_alert_metric_image": {
		usage:       "Delete a metric image from an alert. Provide project_id, alert_iid, and image id.",
		aliases:     []string{"delete alert metric image", "remove alert screenshot", "drop alert metric image"},
		related:     []string{actionAlertImgList, actionAlertImgUpload, actionAlertImgUpdate},
		description: "Delete an alert metric image. Returns: a success status. See also: gitlab_list_alert_metric_images, gitlab_upload_alert_metric_image.",
	},
	"gitlab_list_secure_files": {
		usage:       "List the CI/CD secure files stored for a project (certificates, provisioning profiles, and similar). Provide project_id.",
		aliases:     []string{"list secure files", "ci secure files", "show project secure files"},
		related:     []string{actionSecureFileGet, actionSecureFileCreate, actionSecureFileDel},
		description: "List project secure files. Returns: an array of secure files with id, name, checksum, and created_at. See also: gitlab_show_secure_file, gitlab_create_secure_file.",
	},
	"gitlab_show_secure_file": {
		usage:       "Get metadata for one CI/CD secure file by project_id and secure file id.",
		aliases:     []string{"show secure file", "get secure file", "secure file details"},
		related:     []string{actionSecureFileList, actionSecureFileCreate, actionSecureFileDel},
		description: "Show a secure file. Returns: the secure file with id, name, checksum, and metadata. See also: gitlab_list_secure_files, gitlab_create_secure_file.",
	},
	"gitlab_create_secure_file": {
		usage:       "Upload a CI/CD secure file to a project. Provide project_id, the name, and the file content.",
		aliases:     []string{"create secure file", "upload secure file", "add ci secure file"},
		related:     []string{actionSecureFileList, actionSecureFileGet, actionSecureFileDel},
		description: "Create a secure file. Returns: the created secure file with id, name, and checksum. See also: gitlab_list_secure_files, gitlab_show_secure_file.",
	},
	"gitlab_remove_secure_file": {
		usage:       "Remove a CI/CD secure file from a project by project_id and secure file id.",
		aliases:     []string{"remove secure file", "delete secure file", "drop ci secure file"},
		related:     []string{actionSecureFileList, actionSecureFileGet, actionSecureFileCreate},
		description: "Remove a secure file. Returns: a success status. See also: gitlab_list_secure_files, gitlab_create_secure_file.",
	},
	"gitlab_list_terraform_states": {
		usage:       "List the Terraform states stored in a project's Terraform state backend, with who holds each lock and who or what job wrote the latest version. Provide project_path, the full path, not an ID.",
		aliases:     []string{"list terraform states", "show terraform states", "project terraform states"},
		related:     []string{actionTerraformStateGet, actionTerraformStateLock, "admin.terraform_state_delete"},
		description: "List Terraform states. Returns: an array of states with name, when and by whom each was locked, whether a protection rule covers it, and the latest version's serial, author and job. See also: gitlab_get_terraform_state, gitlab_lock_terraform_state.",
	},
	"gitlab_get_terraform_state": {
		usage:       "Get one Terraform state by project_path (the full path, not an ID) and state name: who holds its lock, who or what job wrote the latest version, and its stored versions, newest first. Page the versions with versions_first and versions_after. The versions need GitLab 19.5.",
		aliases:     []string{"get terraform state", "show terraform state", "terraform state details", "list terraform state versions"},
		related:     []string{actionTerraformStateList, actionTerraformStateLock, "admin.terraform_state_unlock"},
		description: "Get a Terraform state. Returns: the state with name, lock holder, the latest version's serial, author and job, and a page of its versions with their serial, author and job. See also: gitlab_list_terraform_states, gitlab_lock_terraform_state.",
	},
	"gitlab_delete_terraform_state": {
		usage:       "Delete a Terraform state by project_id and state name (admin/maintainer). Removes all versions of the state.",
		aliases:     []string{"delete terraform state", "remove terraform state", "drop terraform state"},
		related:     []string{actionTerraformStateGet, actionTerraformStateList, "admin.terraform_version_delete"},
		description: "Delete a Terraform state. Returns: a success status. See also: gitlab_get_terraform_state, gitlab_delete_terraform_state_version.",
	},
	"gitlab_lock_terraform_state": {
		usage:       "Lock a Terraform state to prevent concurrent applies. Provide project_id, the state name and a lock_id to take the lock under. The rest of terraform's lock info, operation, info, who, version, created and path, is optional.",
		aliases:     []string{"lock terraform state", "acquire terraform state lock", "terraform state lock"},
		related:     []string{"admin.terraform_state_unlock", actionTerraformStateGet, actionTerraformStateList},
		description: "Lock a Terraform state under a lock ID. Returns: the lock GitLab took, with its ID, holder and creation time. See also: gitlab_unlock_terraform_state, gitlab_get_terraform_state.",
	},
	"gitlab_delete_terraform_state_version": {
		usage:       "Delete a single version of a Terraform state by project_id, state name, and serial/version number.",
		aliases:     []string{"delete terraform state version", "remove terraform state version", "drop terraform state serial"},
		related:     []string{"admin.terraform_state_delete", actionTerraformStateGet, actionTerraformStateList},
		description: "Delete a Terraform state version. Returns: a success status. See also: gitlab_delete_terraform_state, gitlab_get_terraform_state.",
	},
	"gitlab_list_cluster_agents": {
		usage:       "List the GitLab Agents for Kubernetes registered in a project. Provide project_id.",
		aliases:     []string{"list cluster agents", "list kubernetes agents", "show k8s agents"},
		related:     []string{"admin.cluster_agent_get", "admin.cluster_agent_register", actionClusterAgentTokLst},
		description: "List project cluster agents. Returns: an array of agents with id, name, and created_at. See also: gitlab_get_cluster_agent, gitlab_register_cluster_agent.",
	},
	"gitlab_get_cluster_agent": {
		usage:       "Get one GitLab Agent for Kubernetes by project_id and agent id.",
		aliases:     []string{"get cluster agent", "get kubernetes agent", "show k8s agent"},
		related:     []string{actionClusterAgentList, "admin.cluster_agent_delete", actionClusterAgentTokLst},
		description: "Get a cluster agent. Returns: the agent with id, name, config project, and created_at. See also: gitlab_list_cluster_agents, gitlab_list_cluster_agent_tokens.",
		guidance:    map[string]toolutil.ParameterGuidance{"agent_id": guidanceClusterAgentID},
	},
	"gitlab_register_cluster_agent": {
		usage:       "Register a new GitLab Agent for Kubernetes in a project. Provide project_id and the agent name.",
		aliases:     []string{"register cluster agent", "create kubernetes agent", "add k8s agent"},
		related:     []string{actionClusterAgentList, "admin.cluster_agent_delete", actionClusterAgentTokCrt},
		description: "Register a cluster agent. Returns: the created agent with id and name. See also: gitlab_list_cluster_agents, gitlab_create_cluster_agent_token.",
	},
	"gitlab_delete_cluster_agent": {
		usage:       "Delete a GitLab Agent for Kubernetes from a project by project_id and agent id.",
		aliases:     []string{"delete cluster agent", "remove kubernetes agent", "unregister k8s agent"},
		related:     []string{actionClusterAgentList, "admin.cluster_agent_get", "admin.cluster_agent_register"},
		description: "Delete a cluster agent. Returns: a success status. See also: gitlab_get_cluster_agent, gitlab_register_cluster_agent.",
		guidance:    map[string]toolutil.ParameterGuidance{"agent_id": guidanceClusterAgentID},
	},
	"gitlab_list_cluster_agent_tokens": {
		usage:       "List the tokens for a GitLab Agent for Kubernetes. Provide project_id and agent id.",
		aliases:     []string{"list cluster agent tokens", "kubernetes agent tokens", "show k8s agent tokens"},
		related:     []string{actionClusterAgentTokGet, actionClusterAgentTokCrt, actionClusterAgentTokRev},
		description: "List cluster agent tokens. Returns: an array of agent tokens with id, name, and status. See also: gitlab_get_cluster_agent_token, gitlab_create_cluster_agent_token.",
		guidance:    map[string]toolutil.ParameterGuidance{"agent_id": guidanceClusterAgentID},
	},
	"gitlab_get_cluster_agent_token": {
		usage:       "Get one cluster agent token by project_id, agent id, and token id.",
		aliases:     []string{"get cluster agent token", "kubernetes agent token details", "show k8s agent token"},
		related:     []string{actionClusterAgentTokLst, actionClusterAgentTokCrt, actionClusterAgentTokRev},
		description: "Get a cluster agent token. Returns: the token with id, name, status, and last_used_at. See also: gitlab_list_cluster_agent_tokens, gitlab_create_cluster_agent_token.",
		guidance:    map[string]toolutil.ParameterGuidance{"agent_id": guidanceClusterAgentID},
	},
	"gitlab_create_cluster_agent_token": {
		usage:       "Create a token for a GitLab Agent for Kubernetes. Provide project_id, agent id, and a token name.",
		aliases:     []string{"create cluster agent token", "new kubernetes agent token", "add k8s agent token"},
		related:     []string{actionClusterAgentTokLst, actionClusterAgentTokGet, actionClusterAgentTokRev},
		description: "Create a cluster agent token. Returns: the created token including the secret value (shown once). See also: gitlab_list_cluster_agent_tokens, gitlab_revoke_cluster_agent_token.",
		guidance:    map[string]toolutil.ParameterGuidance{"agent_id": guidanceClusterAgentID},
	},
	"gitlab_revoke_cluster_agent_token": {
		usage:       "Revoke a cluster agent token by project_id, agent id, and token id, immediately invalidating it.",
		aliases:     []string{"revoke cluster agent token", "delete kubernetes agent token", "invalidate k8s agent token"},
		related:     []string{actionClusterAgentTokLst, actionClusterAgentTokGet, actionClusterAgentTokCrt},
		description: "Revoke a cluster agent token. Returns: a success status. See also: gitlab_get_cluster_agent_token, gitlab_create_cluster_agent_token.",
		guidance:    map[string]toolutil.ParameterGuidance{"agent_id": guidanceClusterAgentID},
	},
	"gitlab_purge_dependency_proxy": {
		usage:       "Purge the dependency proxy cache for a group, freeing storage used by cached upstream images. Provide the group id.",
		aliases:     []string{"purge dependency proxy", "clear dependency proxy cache", "flush dependency proxy"},
		related:     []string{"group.get", actionSettingsGet},
		description: "Purge a group's dependency proxy cache. Returns: a success status. See also: gitlab_group_get, gitlab_get_settings.",
	},
	"gitlab_import_from_github": {
		usage:       "Import a repository from GitHub into GitLab. Provide a GitHub personal access token, the repo_id, and the target namespace. For a large repository GitHub answers with 500 or 502, lower pagination_limit.",
		aliases:     []string{"import from github", "migrate github repository", "github import"},
		related:     []string{"admin.import_cancel_github", "admin.import_gists", "admin.import_bitbucket"},
		description: "Import a repository from GitHub. Returns: the created project for the imported repository with its import status. See also: gitlab_cancel_github_import, gitlab_import_github_gists.",
	},
	"gitlab_cancel_github_import": {
		usage:       "Cancel an in-progress GitHub import for a project. Provide the project_id of the importing project.",
		aliases:     []string{"cancel github import", "stop github migration", "abort github import"},
		related:     []string{actionImportGitHub, "admin.import_gists"},
		description: "Cancel a GitHub import. Returns: the project with its updated import status. See also: gitlab_import_from_github, gitlab_import_github_gists.",
	},
	"gitlab_admin_import_restore_github_updates": {
		usage:       "Reconnect the updates a project imported from GitHub with continuous sync receives, after GitLab disconnected them because the GitHub personal access token was revoked or expired. Pass a new token that can read the GitHub repository, which GitLab stores in place of the old one. GitLab 19.7 and later.",
		aliases:     []string{"restore github updates", "reconnect github continuous sync", "replace expired github import token"},
		related:     []string{actionImportGitHub, "project.get"},
		description: "Restore a project's GitHub updates with a new token (Premium). Returns: which side owns the repository, whether the project is read-only and how current each type of data is. See also: gitlab_import_from_github, gitlab_project_get.",
	},
	"gitlab_import_github_gists": {
		usage:       "Import the authenticated user's GitHub gists into GitLab snippets. Provide a GitHub personal access token.",
		aliases:     []string{"import github gists", "migrate gists", "import gists to snippets"},
		related:     []string{actionImportGitHub, "admin.import_cancel_github"},
		description: "Import GitHub gists into snippets. Returns: a success status. The import runs asynchronously. See also: gitlab_import_from_github, gitlab_cancel_github_import.",
	},
	"gitlab_import_from_bitbucket_cloud": {
		usage:       "Import a repository from Bitbucket Cloud into GitLab. Provide Bitbucket credentials, the source repo, and the target namespace.",
		aliases:     []string{"import from bitbucket cloud", "migrate bitbucket cloud repository", "bitbucket cloud import"},
		related:     []string{"admin.import_bitbucket_server", actionImportGitHub},
		description: "Import a repository from Bitbucket Cloud. Returns: the created project for the imported repository. See also: gitlab_import_from_bitbucket_server, gitlab_import_from_github.",
	},
	"gitlab_import_from_bitbucket_server": {
		usage:       "Import a repository from a self-hosted Bitbucket Server into GitLab. Provide the Bitbucket Server URL, credentials, the source project/repo, and the target namespace.",
		aliases:     []string{"import from bitbucket server", "migrate bitbucket server repository", "bitbucket server import"},
		related:     []string{"admin.import_bitbucket", actionImportGitHub},
		description: "Import a repository from Bitbucket Server. Returns: the created project for the imported repository. See also: gitlab_import_from_bitbucket_cloud, gitlab_import_from_github.",
	},
}
