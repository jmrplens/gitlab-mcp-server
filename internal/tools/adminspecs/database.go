// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package adminspecs

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/datamanagement"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dbmigrations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/sidekiq"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// editionPremium is the tier the data management API needs: GitLab mounts it
// with route_setting :tier, :premium (ee/lib/api/admin/data_management.rb).
const editionPremium = "premium"

// The actions of database and background maintenance the specs below
// cross-link.
const (
	actionPendingMigrations = "admin.db_migration_pending_list"
	actionBBMList           = "admin.batched_background_migration_list"
	actionBBMGet            = "admin.batched_background_migration_get"
	actionBBMPause          = "admin.batched_background_migration_pause"
	actionBBMResume         = "admin.batched_background_migration_resume"
	actionBBOList           = "admin.batched_background_operation_list"
	actionBBOGet            = "admin.batched_background_operation_get"
	actionBBOStop           = "admin.batched_background_operation_stop"
	actionBBORestart        = "admin.batched_background_operation_restart"
	actionDictionaryList    = "admin.db_dictionary_table_list"
	actionDictionaryGet     = "admin.db_dictionary_table_get"
	actionConcurrencyGet    = "admin.sidekiq_concurrency_limit_get"
	actionConcurrencySet    = "admin.sidekiq_concurrency_limit_set"
	actionConcurrencyDelete = "admin.sidekiq_concurrency_limit_delete"
	actionDataList          = "admin.data_management_list"
	actionDataGet           = "admin.data_management_get"
	actionDataChecksum      = "admin.data_management_checksum"
	actionDataChecksumAll   = "admin.data_management_checksum_all"
)

// The individual tools of database and background maintenance, which key the
// metadata below.
const (
	toolPendingMigrations  = "gitlab_admin_db_migration_pending_list"
	toolBBMList            = "gitlab_admin_batched_background_migration_list"
	toolBBMGet             = "gitlab_admin_batched_background_migration_get"
	toolBBMPause           = "gitlab_admin_batched_background_migration_pause"
	toolBBMResume          = "gitlab_admin_batched_background_migration_resume"
	toolBBOList            = "gitlab_admin_batched_background_operation_list"
	toolBBOGet             = "gitlab_admin_batched_background_operation_get"
	toolBBOStop            = "gitlab_admin_batched_background_operation_stop"
	toolBBORestart         = "gitlab_admin_batched_background_operation_restart"
	toolDictionaryList     = "gitlab_admin_db_dictionary_table_list"
	toolDictionaryGet      = "gitlab_admin_db_dictionary_table_get"
	toolSidekiqQueueDelete = "gitlab_admin_sidekiq_queue_delete"
	toolConcurrencyGet     = "gitlab_admin_sidekiq_concurrency_limit_get"
	toolConcurrencySet     = "gitlab_admin_sidekiq_concurrency_limit_set"
	toolConcurrencyDelete  = "gitlab_admin_sidekiq_concurrency_limit_delete"
	toolDataList           = "gitlab_admin_data_management_list"
	toolDataGet            = "gitlab_admin_data_management_get"
	toolDataChecksum       = "gitlab_admin_data_management_checksum"
	toolDataChecksumAll    = "gitlab_admin_data_management_checksum_all"
)

// databaseNames are the databases GitLab's code knows, which is what its
// database parameters take: Gitlab::Database.all_database_names reads
// db/database_connections and its ee sibling at GitLab 19.7.0-ee rather than
// the instance's configuration, so every instance of an edition takes the same
// list whether or not it keeps a database apart.
var databaseNames = []string{"main", "ci", "sec", "pm", "mr_diff", "geo", "embedding"}

// onDatabase returns the route of an action that names one of [databaseNames]
// in param with what the two of the ee sibling need: Community Edition has no
// file for either, and the tracking database is Geo's, a Premium feature
// (ee/db/database_connections at v19.7.0-ee).
func onDatabase(param string, route toolutil.ActionRoute) toolutil.ActionRoute {
	return route.WithMemberNeeds(toolutil.ValueNeeds(param, map[string]string{
		"geo": editionPremium, "embedding": toolutil.NeedsEnterpriseBuild,
	}))
}

// databaseSpecs returns the admin actions of database and background
// maintenance issue 1948 reached: the pending migrations, the batched
// background migrations and operations, the database dictionary, the Sidekiq
// queue delete and concurrency limits, and Geo data management.
func databaseSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		adminReadSpec("db_migration_pending_list", ownerDBMigrations, onDatabase("database", toolutil.RouteAction(client, dbmigrations.ListPending)), toolPendingMigrations),
		adminReadSpec("batched_background_migration_list", ownerDBMigrations, onDatabase("database", toolutil.RouteAction(client, dbmigrations.ListBatchedMigrations)), toolBBMList),
		adminReadSpec("batched_background_migration_get", ownerDBMigrations, onDatabase("database", toolutil.RouteAction(client, dbmigrations.GetBatchedMigration)), toolBBMGet),
		adminConfirmedUpdateSpec("batched_background_migration_pause", ownerDBMigrations, onDatabase("database", toolutil.RouteAction(client, dbmigrations.PauseBatchedMigration)), toolBBMPause),
		adminUpdateSpec("batched_background_migration_resume", ownerDBMigrations, onDatabase("database", toolutil.RouteAction(client, dbmigrations.ResumeBatchedMigration)), toolBBMResume),
		adminReadSpec("batched_background_operation_list", ownerDBMigrations, onDatabase("database", toolutil.RouteAction(client, dbmigrations.ListBatchedOperations)), toolBBOList),
		adminReadSpec("batched_background_operation_get", ownerDBMigrations, onDatabase("database", toolutil.RouteAction(client, dbmigrations.GetBatchedOperation)), toolBBOGet),
		adminConfirmedUpdateSpec("batched_background_operation_stop", ownerDBMigrations, onDatabase("database", toolutil.RouteAction(client, dbmigrations.StopBatchedOperation)), toolBBOStop),
		adminUpdateSpec("batched_background_operation_restart", ownerDBMigrations, onDatabase("database", toolutil.RouteAction(client, dbmigrations.RestartBatchedOperation)), toolBBORestart),
		withEnums(adminReadSpec("db_dictionary_table_list", ownerDBMigrations, onDatabase("database_name", toolutil.RouteAction(client, dbmigrations.ListDictionaryTables)), toolDictionaryList),
			toolutil.SchemaEnumOverride("table_size", "small", "medium", "large", "over_limit")),
		adminReadSpec("db_dictionary_table_get", ownerDBMigrations, toolutil.RouteAction(client, dbmigrations.GetDictionaryTable), toolDictionaryGet),
		adminDeleteSpec("sidekiq_queue_delete", ownerSidekiq, toolutil.DestructiveAction(client, sidekiq.DeleteQueueJobs), toolSidekiqQueueDelete),
		adminReadSpec("sidekiq_concurrency_limit_get", ownerSidekiq, toolutil.RouteAction(client, sidekiq.GetConcurrencyLimit), toolConcurrencyGet),
		adminUpdateSpec("sidekiq_concurrency_limit_set", ownerSidekiq, toolutil.RouteAction(client, sidekiq.SetConcurrencyLimit), toolConcurrencySet),
		adminDeleteSpec("sidekiq_concurrency_limit_delete", ownerSidekiq, toolutil.DestructiveAction(client, sidekiq.DeleteConcurrencyLimit), toolConcurrencyDelete),
		premiumSpec(withEnums(adminReadSpec("data_management_list", ownerDataManagement, toolutil.RouteAction(client, datamanagement.List), toolDataList),
			toolutil.SchemaEnumOverride("checksum_state", "pending", "started", "succeeded", "failed", "disabled"),
			toolutil.SchemaEnumOverride("sort", "asc", "desc"))),
		premiumSpec(adminReadSpec("data_management_get", ownerDataManagement, toolutil.RouteAction(client, datamanagement.Get), toolDataGet)),
		premiumSpec(adminUpdateSpec("data_management_checksum", ownerDataManagement, toolutil.RouteAction(client, datamanagement.RecordChecksum), toolDataChecksum)),
		premiumSpec(withEnums(adminUpdateSpec("data_management_checksum_all", ownerDataManagement, toolutil.RouteAction(client, datamanagement.ModelChecksum), toolDataChecksumAll),
			toolutil.SchemaEnumOverride("checksum_state", "started", "succeeded", "failed", "disabled"))),
	}
}

// premiumSpec marks spec as one GitLab serves on Premium and above.
func premiumSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.Edition = editionPremium
	return spec
}

// withEnums publishes the value lists GitLab enforces on spec's parameters,
// each taken from the route's values: declaration.
func withEnums(spec toolutil.ActionSpec, overrides ...toolutil.InputSchemaOverride) toolutil.ActionSpec {
	spec.InputSchemaOverrides = append(spec.InputSchemaOverrides, overrides...)
	return spec
}

// adminConfirmedUpdateSpec is an update that asks for confirmation. It is
// what halting a batched background migration or operation takes: GitLab
// carries either on from where it stood only on an explicit resume or
// restart, the rows it has not reached stay as they are meanwhile, and a
// migration left paused holds up the next upgrade, whose checks want every
// batched migration finished.
func adminConfirmedUpdateSpec(name, owner string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := adminOptions(owner, individualTool)
	options.Destructive = true
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// Parameter guidance the database actions share.
var (
	guidanceDatabase = toolutil.ParameterGuidance{
		SemanticRole:   "database_name",
		ValueSource:    "Name of one of the instance's databases: main, or another such as ci on an instance that keeps it apart.",
		ExampleBinding: `params.database:"main"`,
	}
	guidanceBBMID = toolutil.ParameterGuidance{
		SemanticRole:   "batched_background_migration_id",
		ValueSource:    "Migration numeric ID from admin.batched_background_migration_list output.",
		ExampleBinding: "params.id:12",
	}
	guidanceBBOID = toolutil.ParameterGuidance{
		SemanticRole:     "batched_background_operation_id",
		ValueSource:      "The trailing number of the operation ID admin.batched_background_operation_list shows.",
		ExampleBinding:   "params.id:1",
		CommonConfusions: []string{"The list shows IDs such as cell_local:1:1. Pass 1, the number after the last colon, not the whole string."},
	}
	guidanceWorkerClass = toolutil.ParameterGuidance{
		SemanticRole:   "sidekiq_worker_class",
		ValueSource:    "Registered Sidekiq worker class name. A namespaced class keeps its :: separator.",
		ExampleBinding: `params.worker_class:"AuthorizedProjectsWorker"`,
	}
	guidanceModelName = toolutil.ParameterGuidance{
		SemanticRole:     "data_management_model_name",
		ValueSource:      "Plural name of a data model Geo replicates, such as projects, lfs_objects, uploads, job_artifacts or merge_request_diffs.",
		ExampleBinding:   `params.model_name:"projects"`,
		CommonConfusions: []string{"GitLab refuses the singular (project). Pass the plural (projects)."},
	}
)

// databaseMeta is the discovery metadata of the actions databaseSpecs
// returns, keyed by individual tool name as adminActionMeta is.
var databaseMeta = map[string]adminActionMetaEntry{
	toolPendingMigrations: {
		usage:       "List the database migrations GitLab has not run yet, for one database (main by default). An empty list means the schema is current.",
		aliases:     []string{"pending migrations", "list pending database migrations", "unapplied migrations"},
		related:     []string{actionMigrationMark, actionBBMList},
		description: "List pending database migrations. Returns: the pending migrations with version, name and filename, the database and how many are pending. See also: gitlab_mark_migration, gitlab_admin_batched_background_migration_list.",
		guidance:    map[string]toolutil.ParameterGuidance{"database": guidanceDatabase},
	},
	toolBBMList: {
		usage:       "List a database's batched background migrations with their status and progress, twenty at most, optionally for one job class.",
		aliases:     []string{"list batched background migrations", "background migrations status", "batched migrations"},
		related:     []string{actionBBMGet, actionBBMPause, actionBBMResume},
		description: "List batched background migrations. Returns: the migrations with id, job class, table, status and progress. See also: gitlab_admin_batched_background_migration_get, gitlab_admin_batched_background_migration_pause.",
		guidance:    map[string]toolutil.ParameterGuidance{"database": guidanceDatabase},
	},
	toolBBMGet: {
		usage:       "Get one batched background migration by id, with its progress and estimated time remaining.",
		aliases:     []string{"get batched background migration", "background migration progress", "batched migration details"},
		related:     []string{actionBBMList, actionBBMPause, actionBBMResume},
		description: "Get a batched background migration. Returns: the migration with job class, table, column, status, progress and estimate. See also: gitlab_admin_batched_background_migration_list, gitlab_admin_batched_background_migration_resume.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceBBMID, "database": guidanceDatabase},
	},
	toolBBMPause: {
		usage:       "Pause an active batched background migration by id, instance-wide, until it is resumed. Requires confirmation.",
		aliases:     []string{"pause batched background migration", "pause background migration", "hold batched migration"},
		related:     []string{actionBBMResume, actionBBMGet, actionBBMList},
		description: "Pause a batched background migration. Requires confirmation. Returns: the migration with its new status. See also: gitlab_admin_batched_background_migration_resume, gitlab_admin_batched_background_migration_get.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceBBMID, "database": guidanceDatabase},
	},
	toolBBMResume: {
		usage:       "Resume a paused batched background migration by id.",
		aliases:     []string{"resume batched background migration", "resume background migration", "continue batched migration"},
		related:     []string{actionBBMPause, actionBBMGet, actionBBMList},
		description: "Resume a batched background migration. Returns: the migration with its new status. See also: gitlab_admin_batched_background_migration_pause, gitlab_admin_batched_background_migration_get.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceBBMID, "database": guidanceDatabase},
	},
	toolBBOList: {
		usage:       "List a database's batched background operations, the cell-local successor of batched background migrations, twenty at most, optionally for one job class.",
		aliases:     []string{"list batched background operations", "background operations status", "batched operations"},
		related:     []string{actionBBOGet, actionBBOStop, actionBBORestart},
		description: "List batched background operations. Returns: the operations with their cell_local id, partition, job class, table and status. See also: gitlab_admin_batched_background_operation_get, gitlab_admin_batched_background_migration_list.",
		guidance:    map[string]toolutil.ParameterGuidance{"database": guidanceDatabase},
	},
	toolBBOGet: {
		usage:       "Get one batched background operation by the trailing number of its id (1 for cell_local:1:1).",
		aliases:     []string{"get batched background operation", "background operation details", "batched operation status"},
		related:     []string{actionBBOList, actionBBOStop, actionBBORestart},
		description: "Get a batched background operation. Returns: the operation with partition, job class, table, column, status and times. See also: gitlab_admin_batched_background_operation_list, gitlab_admin_batched_background_operation_stop.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceBBOID, "database": guidanceDatabase},
	},
	toolBBOStop: {
		usage:       "Stop a queued, active or paused batched background operation by the trailing number of its id. It stays stopped until restarted. Requires confirmation.",
		aliases:     []string{"stop batched background operation", "halt background operation", "cancel batched operation"},
		related:     []string{actionBBORestart, actionBBOGet, actionBBOList},
		description: "Stop a batched background operation. Requires confirmation. Returns: the operation with its new status. See also: gitlab_admin_batched_background_operation_restart, gitlab_admin_batched_background_operation_get.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceBBOID, "database": guidanceDatabase},
	},
	toolBBORestart: {
		usage:       "Restart a stopped batched background operation by the trailing number of its id.",
		aliases:     []string{"restart batched background operation", "resume background operation", "rerun batched operation"},
		related:     []string{actionBBOStop, actionBBOGet, actionBBOList},
		description: "Restart a batched background operation. Returns: the operation with its new status. See also: gitlab_admin_batched_background_operation_stop, gitlab_admin_batched_background_operation_get.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceBBOID, "database": guidanceDatabase},
	},
	toolDictionaryList: {
		usage:       "List the tables of a database's dictionary with their size classification and feature categories, optionally of one size only.",
		aliases:     []string{"list database dictionary tables", "database tables", "table size classification"},
		related:     []string{actionDictionaryGet, actionPendingMigrations},
		description: "List database dictionary tables. Returns: every table of the database with its size and feature categories. See also: gitlab_admin_db_dictionary_table_get, gitlab_admin_db_migration_pending_list.",
		guidance:    map[string]toolutil.ParameterGuidance{"database_name": guidanceDatabase},
	},
	toolDictionaryGet: {
		usage:       "Get one table's entry in a database's dictionary by database_name (main or ci) and table_name.",
		aliases:     []string{"get database dictionary table", "table feature category", "database table details"},
		related:     []string{actionDictionaryList, actionPendingMigrations},
		description: "Get a database dictionary table. Returns: the table with its size and feature categories. See also: gitlab_admin_db_dictionary_table_list.",
		guidance:    map[string]toolutil.ParameterGuidance{"database_name": guidanceDatabase},
	},
	toolSidekiqQueueDelete: {
		usage:       "Delete the jobs of a Sidekiq queue whose metadata matches every key given, such as user, project or worker_class. At least one key is required. GitLab stops after thirty seconds, and completed false means the same call again deletes more.",
		aliases:     []string{"delete sidekiq jobs", "drop sidekiq queue jobs", "purge background jobs"},
		related:     []string{actionSidekiqQueueMet, actionSidekiqJobStats, actionConcurrencyGet},
		description: "Delete jobs from a Sidekiq queue. Requires confirmation. Returns: how many jobs were deleted, the queue's size after and whether the whole queue was gone through. See also: gitlab_get_sidekiq_queue_metrics, gitlab_get_sidekiq_job_stats.",
		guidance: map[string]toolutil.ParameterGuidance{
			"queue_name": {
				SemanticRole:   "sidekiq_queue_name",
				ValueSource:    "Queue name from admin.sidekiq_queue_metrics output.",
				ExampleBinding: `params.queue_name:"default"`,
			},
		},
	},
	toolConcurrencyGet: {
		usage:       "Get a Sidekiq worker's concurrency limit: its class, adaptive and effective limits, any override and its lifetime, and its running and deferred jobs. GitLab 19.6 and later.",
		aliases:     []string{"get sidekiq concurrency limit", "worker concurrency", "sidekiq throttling status"},
		related:     []string{actionConcurrencySet, actionConcurrencyDelete, actionSidekiqQueueMet},
		description: "Get a Sidekiq worker concurrency limit. Returns: the worker's limits, override, job counts and middleware state. See also: gitlab_admin_sidekiq_concurrency_limit_set, gitlab_get_sidekiq_queue_metrics.",
		guidance:    map[string]toolutil.ParameterGuidance{"worker_class": guidanceWorkerClass},
	},
	toolConcurrencySet: {
		usage:       "Set or replace a temporary override of a Sidekiq worker's concurrency limit, for ttl seconds (1800 by default). Lowering a limit stops no running job.",
		aliases:     []string{"set sidekiq concurrency limit", "throttle sidekiq worker", "override worker concurrency"},
		related:     []string{actionConcurrencyGet, actionConcurrencyDelete},
		description: "Set a Sidekiq worker concurrency limit override. Returns: the worker's limits with the override in place. See also: gitlab_admin_sidekiq_concurrency_limit_get, gitlab_admin_sidekiq_concurrency_limit_delete.",
		guidance:    map[string]toolutil.ParameterGuidance{"worker_class": guidanceWorkerClass},
	},
	toolConcurrencyDelete: {
		usage:       "Clear the override of a Sidekiq worker's concurrency limit, so its adaptive limit, or else its default, applies again.",
		aliases:     []string{"delete sidekiq concurrency override", "clear worker concurrency override", "reset sidekiq concurrency"},
		related:     []string{actionConcurrencyGet, actionConcurrencySet},
		description: "Delete a Sidekiq worker concurrency limit override. Returns: the worker's limits after the override is cleared. See also: gitlab_admin_sidekiq_concurrency_limit_get, gitlab_admin_sidekiq_concurrency_limit_set.",
		guidance:    map[string]toolutil.ParameterGuidance{"worker_class": guidanceWorkerClass},
	},
	toolDataList: {
		usage:       "List the records of a data model Geo replicates, such as projects or uploads, by page or by keyset, optionally by identifier or checksum state. sort applies with keyset pagination only, and pages are always ascending. Premium, administrators only.",
		aliases:     []string{"list data management records", "geo data model records", "replicated records"},
		related:     []string{actionDataGet, actionDataChecksum, actionDataChecksumAll},
		description: "List data management records. Returns: the records with identifier, model class, size and checksum information, with pagination. See also: gitlab_admin_data_management_get, gitlab_admin_data_management_checksum_all.",
		guidance:    map[string]toolutil.ParameterGuidance{"model_name": guidanceModelName},
	},
	toolDataGet: {
		usage:       "Get one record of a data model by its identifier: an integer, or the base64 string GitLab answers for a composite key.",
		aliases:     []string{"get data management record", "geo record details", "replicated record checksum"},
		related:     []string{actionDataList, actionDataChecksum},
		description: "Get a data management record. Returns: the record with model class, size and checksum information. See also: gitlab_admin_data_management_list, gitlab_admin_data_management_checksum.",
		guidance:    map[string]toolutil.ParameterGuidance{"model_name": guidanceModelName},
	},
	toolDataChecksum: {
		usage:       "Recalculate the checksum of one record of a data model Geo verifies. GitLab serves it only on a Geo primary site.",
		aliases:     []string{"recalculate record checksum", "reverify geo record", "data management checksum"},
		related:     []string{actionDataGet, actionDataChecksumAll},
		description: "Recalculate a record's checksum. Returns: the record with its checksum information. See also: gitlab_admin_data_management_get, gitlab_admin_data_management_checksum_all.",
		guidance:    map[string]toolutil.ParameterGuidance{"model_name": guidanceModelName},
	},
	toolDataChecksumAll: {
		usage:       "Queue, in one call, the recalculation of the checksums of all records of a data model, or of those the identifiers and checksum state name, instead of admin.data_management_checksum once per record. GitLab serves it only on a Geo primary site.",
		aliases:     []string{"recalculate all checksums", "reverify geo model", "bulk data management checksum"},
		related:     []string{actionDataList, actionDataChecksum},
		description: "Recalculate a model's checksums. Returns: GitLab's status and message for the queued recalculation. See also: gitlab_admin_data_management_list, gitlab_admin_data_management_checksum.",
		guidance:    map[string]toolutil.ParameterGuidance{"model_name": guidanceModelName},
	},
}

// The action IDs of the database specs' metadata that name actions of the
// shared table.
const (
	actionMigrationMark = "admin.db_migration_mark"
)
