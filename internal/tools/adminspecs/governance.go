// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package adminspecs

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/admintokens"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/aicatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/bulkimports"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/experiments"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/instancesshcerts"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/systemhooks"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/topics"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/usagedata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The owner packages of the governance actions that have no other admin
// action.
const (
	ownerAICatalog        = "aicatalog"
	ownerInstanceSSHCerts = "instancesshcerts"
	ownerAdminTokens      = "admintokens"
	ownerExperiments      = "experiments"
)

// The governance actions the metadata below cross-links.
const (
	actionSSHCertList         = "admin.ssh_cert_list"
	actionSSHCertCreate       = "admin.ssh_cert_create"
	actionSSHCertDelete       = "admin.ssh_cert_delete"
	actionTokenIdentify       = "admin.token_identify" //#nosec G101 -- action ID, not a credential
	actionTokenRevoke         = "admin.token_revoke"   //#nosec G101 -- action ID, not a credential
	actionHookHeaderSet       = "admin.system_hook_set_custom_header"
	actionHookHeaderDelete    = "admin.system_hook_delete_custom_header"
	actionUsageIncrement      = "admin.usage_data_increment_counter"
	actionUsageIncrementUsers = "admin.usage_data_increment_unique_users"
	actionExperimentList      = "admin.experiment_list"
	actionExperimentGet       = "admin.experiment_assignment_get"
	actionExperimentCreate    = "admin.experiment_assignment_create"
	actionExperimentDelete    = "admin.experiment_assignment_delete"
	actionExperimentCache     = "admin.experiment_cache_delete"
	actionOfflineExportList   = "admin.offline_export_list"
	actionOfflineExportGet    = "admin.offline_export_get"
	actionOfflineExportCreate = "admin.offline_export_create"
	actionOfflineExportCancel = "admin.offline_export_cancel"
	actionOfflineImportList   = "admin.offline_import_list"
	actionOfflineImportCreate = "admin.offline_import_create"
)

// The individual tools of the governance actions, which key the metadata
// below.
const (
	toolAICatalogSeed       = "gitlab_admin_ai_catalog_seed_external_agents"
	toolSSHCertList         = "gitlab_admin_ssh_cert_list"
	toolSSHCertCreate       = "gitlab_admin_ssh_cert_create"
	toolSSHCertDelete       = "gitlab_admin_ssh_cert_delete"
	toolTokenIdentify       = "gitlab_admin_token_identify"
	toolTokenRevoke         = "gitlab_admin_token_revoke"
	toolHookHeaderSet       = "gitlab_admin_system_hook_set_custom_header"
	toolHookHeaderDelete    = "gitlab_admin_system_hook_delete_custom_header"
	toolTopicMerge          = "gitlab_admin_topic_merge"
	toolUsageIncrement      = "gitlab_admin_usage_data_increment_counter"
	toolUsageIncrementUsers = "gitlab_admin_usage_data_increment_unique_users"
	toolExperimentList      = "gitlab_admin_experiment_list"
	toolExperimentGet       = "gitlab_admin_experiment_assignment_get"
	toolExperimentCreate    = "gitlab_admin_experiment_assignment_create"
	toolExperimentDelete    = "gitlab_admin_experiment_assignment_delete"
	toolExperimentCache     = "gitlab_admin_experiment_cache_delete"
	toolOfflineExportList   = "gitlab_admin_offline_export_list"
	toolOfflineExportGet    = "gitlab_admin_offline_export_get"
	toolOfflineExportCreate = "gitlab_admin_offline_export_create"
	toolOfflineExportCancel = "gitlab_admin_offline_export_cancel"
	toolOfflineImportList   = "gitlab_admin_offline_import_list"
	toolOfflineImportCreate = "gitlab_admin_offline_import_create"
)

// governanceSpecs returns the admin actions of governance and offline
// transfer issue 1952 reaches: the AI catalog seed, the instance SSH
// certificates, the token information API, a system hook's custom headers,
// the topic merge, the Service Ping increments, the experiments API and the
// offline transfer.
func governanceSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		premiumEnterpriseCodeSpec(adminCreateSpec("ai_catalog_seed_external_agents", ownerAICatalog, toolutil.RouteAction(client, aicatalog.SeedExternalAgents), toolAICatalogSeed)),
		adminReadSpec("ssh_cert_list", ownerInstanceSSHCerts, toolutil.RouteAction(client, instancesshcerts.List), toolSSHCertList),
		adminConfirmedCreateSpec("ssh_cert_create", ownerInstanceSSHCerts, toolutil.RouteAction(client, instancesshcerts.Create), toolSSHCertCreate),
		adminDeleteSpec("ssh_cert_delete", ownerInstanceSSHCerts, toolutil.DestructiveVoidAction(client, instancesshcerts.Delete), toolSSHCertDelete),
		adminReadSpec("token_identify", ownerAdminTokens, toolutil.RouteAction(client, admintokens.Identify), toolTokenIdentify),
		adminDeleteSpec("token_revoke", ownerAdminTokens, toolutil.DestructiveVoidAction(client, admintokens.Revoke), toolTokenRevoke),
		adminUpdateSpec("system_hook_set_custom_header", ownerSystemHooks, toolutil.RouteVoidAction(client, systemhooks.SetCustomHeader), toolHookHeaderSet),
		adminDeleteSpec("system_hook_delete_custom_header", ownerSystemHooks, toolutil.DestructiveVoidAction(client, systemhooks.DeleteCustomHeader), toolHookHeaderDelete),
		effectConfirmedUpdateSpec("topic_merge", ownerTopics, toolutil.DestructiveAction(client, topics.Merge), toolTopicMerge),
		adminCreateSpec("usage_data_increment_counter", ownerUsageData, toolutil.RouteAction(client, usagedata.IncrementCounter), toolUsageIncrement),
		adminCreateSpec("usage_data_increment_unique_users", ownerUsageData, toolutil.RouteAction(client, usagedata.IncrementUniqueUsers), toolUsageIncrementUsers),
		dotComSpec(adminReadSpec("experiment_list", ownerExperiments, toolutil.RouteAction(client, experiments.List), toolExperimentList)),
		dotComSpec(adminReadSpec("experiment_assignment_get", ownerExperiments, toolutil.RouteAction(client, experiments.AssignmentGet), toolExperimentGet)),
		dotComSpec(adminCreateSpec("experiment_assignment_create", ownerExperiments, toolutil.RouteAction(client, experiments.AssignmentCreate), toolExperimentCreate)),
		dotComSpec(adminDeleteSpec("experiment_assignment_delete", ownerExperiments, toolutil.DestructiveVoidAction(client, experiments.AssignmentDelete), toolExperimentDelete)),
		dotComSpec(adminDeleteSpec("experiment_cache_delete", ownerExperiments, toolutil.DestructiveVoidAction(client, experiments.CacheDelete), toolExperimentCache)),
		adminReadSpec("offline_export_list", ownerBulkImports, toolutil.RouteAction(client, bulkimports.OfflineExportList), toolOfflineExportList),
		adminReadSpec("offline_export_get", ownerBulkImports, toolutil.RouteAction(client, bulkimports.OfflineExportGet), toolOfflineExportGet),
		effectConfirmedCreateSpec("offline_export_create", ownerBulkImports, toolutil.DestructiveAction(client, bulkimports.OfflineExportCreate), toolOfflineExportCreate),
		adminUpdateSpec("offline_export_cancel", ownerBulkImports, toolutil.RouteAction(client, bulkimports.OfflineExportCancel), toolOfflineExportCancel),
		adminReadSpec("offline_import_list", ownerBulkImports, toolutil.RouteAction(client, bulkimports.OfflineImportList), toolOfflineImportList),
		adminCreateSpec("offline_import_create", ownerBulkImports, toolutil.RouteAction(client, bulkimports.OfflineImportCreate), toolOfflineImportCreate),
	}
}

// premiumEnterpriseCodeSpec marks spec as an action over a route only GitLab's
// Enterprise Edition codebase mounts and that GitLab documents for a paid tier
// or that has nothing to act on without one, so it is served from Premium. That
// a route is in that codebase is not by itself a reason for the tier: an
// instance of the build without a license mounts it too, and one GitLab answers
// there is marked EnterpriseBuildOnly instead ([licenseSpec]).
func premiumEnterpriseCodeSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.Edition = editionPremium
	return spec
}

// licenseSpec marks spec as one of the license actions. GitLab mounts the
// routes only in its Enterprise Edition and answers them there with or without
// a license, which is what installing one needs. On GitLab.com they are for its
// own administrators, whose license no caller of this server manages.
func licenseSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.EnterpriseBuildOnly = true
	spec.SelfManagedOnly = true
	return spec
}

// dotComSpec marks spec as an action GitLab answers on GitLab.com alone,
// whatever license a self-managed instance has: the experiments API refuses
// every caller who is not a member of GitLab's own group there, and the storage
// limit exclusions exist only where namespace storage limits are enforced.
func dotComSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.GitLabDotComOnly = true
	return spec
}

// effectConfirmedUpdateSpec is an update that asks for confirmation for the
// effect it has rather than for its name. Two actions take it:
//
//   - topic_merge: GitLab deletes the source topic and moves its projects to
//     the target, and no call splits them again.
//   - namespace_compute_minutes_move (billing.go): GitLab hands every
//     purchased compute minute pack of the namespace to the target, and no
//     route hands them back short of moving them again from the target.
func effectConfirmedUpdateSpec(name, owner string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := adminOptions(owner, individualTool)
	options.Destructive = true
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// effectConfirmedCreateSpec is a create that asks for confirmation for the
// effect it has. offline_export_create takes it: GitLab writes the groups and
// projects named, their repositories and issues among them, to the bucket
// the call names, with credentials the call supplies, which is where a model
// reading untrusted text could send them.
func effectConfirmedCreateSpec(name, owner string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := adminOptions(owner, individualTool)
	options.Destructive = true
	return toolutil.NewCreateActionSpec(name, route, options)
}

// Parameter guidance the governance actions share.
var (
	guidanceExperimentName = toolutil.ParameterGuidance{
		SemanticRole:   "experiment_name",
		ValueSource:    "The key of an experiment from admin.experiment_list output.",
		ExampleBinding: `params.experiment_name:"lightweight_trial_registration_redesign"`,
	}
	guidanceHookID = toolutil.ParameterGuidance{
		SemanticRole:   "system_hook_id",
		ValueSource:    "System hook numeric ID from admin.system_hook_list output.",
		ExampleBinding: "params.id:7",
	}
	guidanceBucket = toolutil.ParameterGuidance{
		SemanticRole:     "object_storage_bucket",
		ValueSource:      "Name of a bucket the caller controls, reached with exactly one of the five storage configurations.",
		ExampleBinding:   `params.bucket:"gitlab-offline-transfer-acme"`,
		CommonConfusions: []string{"Pass exactly one configuration, such as aws_s3_configuration, not several."},
	}
)

// governanceMeta is the discovery metadata of the actions governanceSpecs
// returns, keyed by individual tool name as adminActionMeta is.
var governanceMeta = map[string]adminActionMetaEntry{
	toolAICatalogSeed: {
		usage:       "Seed the AI catalog with the external agents GitLab manages, from the definitions GitLab ships. Administrators only, Enterprise Edition.",
		aliases:     []string{"seed ai catalog", "seed external agents", "load gitlab managed agents"},
		related:     []string{"duo.workflow_create"},
		description: "Seed the AI catalog's external agents. Returns: GitLab's confirmation message. See also: gitlab_duo_workflow_create.",
	},
	toolSSHCertList: {
		usage:       "List the certificate authorities whose signed SSH user certificates the whole instance accepts, newest first. Needs the instance_ssh_certificates feature flag on a self-managed instance.",
		aliases:     []string{"list instance ssh certificates", "instance ssh certificate authorities", "trusted ssh cas"},
		related:     []string{actionSSHCertCreate, actionSSHCertDelete, "group.ssh_cert_list"},
		description: "List instance SSH certificate authorities. Returns: the certificates with id, title, key, fingerprint and creation time, with pagination. See also: gitlab_admin_ssh_cert_create, gitlab_admin_ssh_cert_delete.",
	},
	toolSSHCertCreate: {
		usage:       "Add a certificate authority whose signed SSH user certificates the whole instance accepts from then on. Whoever holds its private key can sign in over SSH as any user it names. Requires confirmation.",
		aliases:     []string{"add instance ssh certificate", "trust ssh certificate authority", "create instance ssh ca"},
		related:     []string{actionSSHCertList, actionSSHCertDelete},
		description: "Add an instance SSH certificate authority. Requires confirmation. Returns: the certificate with id, title, key and fingerprint. See also: gitlab_admin_ssh_cert_list, gitlab_admin_ssh_cert_delete.",
	},
	toolSSHCertDelete: {
		usage:       "Delete an instance SSH certificate authority by id. GitLab stops accepting the certificates it signed at once.",
		aliases:     []string{"delete instance ssh certificate", "remove ssh certificate authority", "distrust ssh ca"},
		related:     []string{actionSSHCertList, actionSSHCertCreate},
		description: "Delete an instance SSH certificate authority. Requires confirmation. Returns: a deletion confirmation. See also: gitlab_admin_ssh_cert_list.",
	},
	toolTokenIdentify: {
		usage:       "Identify any token GitLab issued, such as a personal, project, group or deploy token, a runner or agent token or a feed token, and read GitLab's record of it: owner, scopes, state and dates. The token travels in the request body and is never shown back.",
		aliases:     []string{"identify token", "who owns this token", "token information", "look up leaked token"},
		related:     []string{actionTokenRevoke, "access.token_personal_list"},
		description: "Identify a token. Returns: GitLab's record of the token with the fields its type has, never its value. See also: gitlab_admin_token_revoke.",
	},
	toolTokenRevoke: {
		usage:       "Revoke any token GitLab issued, given the token itself, such as one found leaked. It stops working at once and no call restores it.",
		aliases:     []string{"revoke any token", "revoke leaked token", "invalidate token"},
		related:     []string{actionTokenIdentify},
		description: "Revoke a token. Requires confirmation. Returns: a revocation confirmation. See also: gitlab_admin_token_identify.",
	},
	toolHookHeaderSet: {
		usage:       "Set a custom HTTP header a system hook sends with every delivery, such as an authorization header. Replacing a header the hook already has requires confirmation, since its value cannot be read back.",
		aliases:     []string{"set system hook header", "add system hook custom header", "system hook authorization header"},
		related:     []string{actionHookHeaderDelete, actionSystemHookGet, actionSystemHookEdit},
		description: "Set a custom header on a system hook. Replacing an existing header requires confirmation. Returns: a success status. See also: gitlab_admin_system_hook_delete_custom_header, gitlab_get_system_hook.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceHookID},
	},
	toolHookHeaderDelete: {
		usage:       "Delete a custom HTTP header from a system hook by the header's name.",
		aliases:     []string{"delete system hook header", "remove system hook custom header"},
		related:     []string{actionHookHeaderSet, actionSystemHookGet},
		description: "Delete a custom header from a system hook. Requires confirmation. Returns: a deletion confirmation. See also: gitlab_admin_system_hook_set_custom_header, gitlab_get_system_hook.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceHookID},
	},
	toolTopicMerge: {
		usage:       "Merge one project topic into another: GitLab moves the source topic's projects to the target and deletes the source. Both must belong to the same organization. Requires confirmation.",
		aliases:     []string{"merge topics", "combine project topics", "fold topic into another"},
		related:     []string{actionTopicList, actionTopicGet, actionTopicDelete},
		description: "Merge a topic into another. Requires confirmation. Returns: the target topic with its project count. See also: gitlab_list_topics, gitlab_get_topic.",
	},
	toolUsageIncrement: {
		usage:       "Add one to the counter of a Service Ping event the instance's event definitions declare.",
		aliases:     []string{"increment usage counter", "count service ping event", "bump usage data counter"},
		related:     []string{actionUsageIncrementUsers, "admin.usage_data_track_event", actionUsageDataMetaDefs},
		description: "Increment a Service Ping event counter. Returns: the event and the accepted status. See also: gitlab_admin_usage_data_increment_unique_users, gitlab_track_event.",
	},
	toolUsageIncrementUsers: {
		usage:       "Record the caller as a unique user of a Service Ping event the instance's event definitions declare.",
		aliases:     []string{"increment unique users", "record unique user event", "service ping unique user"},
		related:     []string{actionUsageIncrement, "admin.usage_data_track_event", actionUsageDataMetaDefs},
		description: "Record a unique user of a Service Ping event. Returns: the event and the accepted status. See also: gitlab_admin_usage_data_increment_counter, gitlab_track_event.",
	},
	toolExperimentList: {
		usage:       "List the experiments the instance defines with their rollout state and the context keys each declares. GitLab answers GitLab team members only.",
		aliases:     []string{"list experiments", "gitlab experiments", "experiment rollout state"},
		related:     []string{actionExperimentGet, actionExperimentCreate, actionFeatureList},
		description: "List experiments. Returns: the experiments with key, context keys, definition and current rollout status. See also: gitlab_admin_experiment_assignment_get.",
	},
	toolExperimentGet: {
		usage:       "Get the variant one context of an experiment is assigned: the caller by default, or the user, namespace and project the context names. GitLab answers GitLab team members only.",
		aliases:     []string{"get experiment assignment", "which experiment variant", "experiment variant for user"},
		related:     []string{actionExperimentList, actionExperimentCreate, actionExperimentDelete},
		description: "Get an experiment assignment. Returns: the experiment, variant, context key and whether it is cached. See also: gitlab_admin_experiment_assignment_create.",
		guidance:    map[string]toolutil.ParameterGuidance{"experiment_name": guidanceExperimentName},
	},
	toolExperimentCreate: {
		usage:       "Force a variant, such as control or candidate, on one context of an experiment. It persists until overwritten or cleared. GitLab answers GitLab team members only.",
		aliases:     []string{"force experiment variant", "assign experiment variant", "set experiment assignment"},
		related:     []string{actionExperimentGet, actionExperimentDelete},
		description: "Force an experiment assignment. Returns: the experiment, variant, context key and whether it is cached. See also: gitlab_admin_experiment_assignment_delete.",
		guidance:    map[string]toolutil.ParameterGuidance{"experiment_name": guidanceExperimentName},
	},
	toolExperimentDelete: {
		usage:       "Clear the variant one context of an experiment is assigned, returning it to the experiment's rollout. GitLab answers GitLab team members only.",
		aliases:     []string{"clear experiment assignment", "reset experiment variant", "remove forced variant"},
		related:     []string{actionExperimentGet, actionExperimentCreate, actionExperimentCache},
		description: "Clear an experiment assignment. Requires confirmation. Returns: a deletion confirmation. See also: gitlab_admin_experiment_assignment_get.",
		guidance:    map[string]toolutil.ParameterGuidance{"experiment_name": guidanceExperimentName},
	},
	toolExperimentCache: {
		usage:       "Drop every cached assignment of an experiment by its cache key, such as one whose code was removed. GitLab answers GitLab team members only.",
		aliases:     []string{"clear experiment cache", "drop experiment assignments", "purge experiment cache"},
		related:     []string{actionExperimentList, actionExperimentDelete},
		description: "Delete an experiment's cached assignments. Requires confirmation. Returns: a deletion confirmation. See also: gitlab_admin_experiment_list.",
	},
	toolOfflineExportList: {
		usage:       "List the caller's offline transfer exports, newest first by default, optionally of one status. Needs the offline_transfer_exports feature flag and setting.",
		aliases:     []string{"list offline exports", "offline transfer exports", "air gapped migration exports"},
		related:     []string{actionOfflineExportGet, actionOfflineExportCreate, actionBulkImportList},
		description: "List offline transfer exports. Returns: the exports with id, status, bucket, export prefix and failures, with pagination. See also: gitlab_admin_offline_export_get, gitlab_admin_offline_export_create.",
	},
	toolOfflineExportGet: {
		usage:       "Get one offline transfer export by id, with its status, bucket and export prefix.",
		aliases:     []string{"get offline export", "offline export status", "offline transfer export details"},
		related:     []string{actionOfflineExportList, actionOfflineExportCancel, actionOfflineImportCreate},
		description: "Get an offline transfer export. Returns: the export with status, bucket, export prefix and failures. See also: gitlab_admin_offline_export_list.",
	},
	toolOfflineExportCancel: {
		usage:       "Cancel an offline transfer export the caller started, by id. An export that already finished, failed or was canceled keeps its status, and jobs already running may finish. GitLab 19.7 and later.",
		aliases:     []string{"cancel offline export", "stop offline export", "abort offline transfer export"},
		related:     []string{actionOfflineExportGet, actionOfflineExportList, actionOfflineExportCreate},
		description: "Cancel an offline transfer export. Returns: the export with its status after the call. See also: gitlab_admin_offline_export_get, gitlab_admin_offline_export_list.",
	},
	toolOfflineImportList: {
		usage:       "List the offline transfer imports the caller started, newest first by default, optionally of one status. Needs the offline_transfer_imports feature flag and setting. GitLab 19.7 and later.",
		aliases:     []string{"list offline imports", "offline transfer imports", "air gapped migration imports"},
		related:     []string{actionOfflineImportCreate, actionBulkImportGet, actionOfflineExportList},
		description: "List offline transfer imports. Returns: the imports with id, status, bucket, export prefix and failures, with pagination. See also: gitlab_admin_offline_import_create, gitlab_get_bulk_import.",
	},
	toolOfflineExportCreate: {
		usage:       "Export groups and projects to an object storage bucket for an offline transfer to an instance that cannot reach this one. GitLab writes their content to the bucket named, with the credentials given. Requires confirmation.",
		aliases:     []string{"start offline export", "export groups to bucket", "offline transfer export"},
		related:     []string{actionOfflineExportGet, actionOfflineExportList, actionOfflineImportCreate},
		description: "Start an offline transfer export. Requires confirmation. Returns: the export with id, status, bucket and export prefix. See also: gitlab_admin_offline_export_get, gitlab_admin_offline_import_create.",
		guidance:    map[string]toolutil.ParameterGuidance{"bucket": guidanceBucket},
	},
	toolOfflineImportCreate: {
		usage:       "Import an offline transfer export another instance wrote to an object storage bucket, by entities or the whole export with import_all. Needs the offline_transfer_imports feature flag and setting.",
		aliases:     []string{"start offline import", "import from bucket", "offline transfer import"},
		related:     []string{actionBulkImportGet, actionBulkImportEntList, actionOfflineImportList, actionOfflineExportCreate},
		description: "Start an offline transfer import. Returns: the bulk import it runs as, with id, status and source type. See also: gitlab_get_bulk_import, gitlab_admin_offline_export_create.",
		guidance:    map[string]toolutil.ParameterGuidance{"bucket": guidanceBucket},
	},
}
