// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_admin_infra_db_test.go names the admin actions of a project's
// infrastructure (issue 1954) and of database and background maintenance
// (issue 1948) that any instance serves, once each, for the reason
// actions_test.go gives: the static gate reads typed constants and a literal
// would be invisible to it.

package common

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// The Terraform state downloads and write, and the protection rules of a
// project's states.
const (
	actionAdminTerraformStateDownload    harness.ActionID = "admin.terraform_state_download"
	actionAdminTerraformStateVersionDl   harness.ActionID = "admin.terraform_state_version_download"
	actionAdminTerraformStateWrite       harness.ActionID = "admin.terraform_state_write"
	actionAdminTerraformRuleList         harness.ActionID = "admin.terraform_state_protection_rule_list"
	actionAdminTerraformRuleCreate       harness.ActionID = "admin.terraform_state_protection_rule_create"
	actionAdminTerraformRuleUpdate       harness.ActionID = "admin.terraform_state_protection_rule_update"
	actionAdminTerraformRuleDelete       harness.ActionID = "admin.terraform_state_protection_rule_delete"
	actionAdminSecureFileDownload        harness.ActionID = "admin.secure_file_download"
	actionAdminErrorTrackingCreateConfig harness.ActionID = "admin.error_tracking_create_settings"
)

// The database maintenance reads and writes: the pending migrations, the
// batched background migrations and operations, the database dictionary,
// and the Sidekiq queue delete and concurrency limits. The read, pause and
// resume of one batched background migration run on the one the Docker
// orchestrator seeds, since a fresh instance holds none.
const (
	actionAdminPendingMigrations   harness.ActionID = "admin.db_migration_pending_list"
	actionAdminBBMList             harness.ActionID = "admin.batched_background_migration_list"
	actionAdminBBMGet              harness.ActionID = "admin.batched_background_migration_get"
	actionAdminBBMPause            harness.ActionID = "admin.batched_background_migration_pause"
	actionAdminBBMResume           harness.ActionID = "admin.batched_background_migration_resume"
	actionAdminBBOList             harness.ActionID = "admin.batched_background_operation_list"
	actionAdminBBOGet              harness.ActionID = "admin.batched_background_operation_get"
	actionAdminBBOStop             harness.ActionID = "admin.batched_background_operation_stop"
	actionAdminBBORestart          harness.ActionID = "admin.batched_background_operation_restart"
	actionAdminDictionaryTableList harness.ActionID = "admin.db_dictionary_table_list"
	actionAdminDictionaryTableGet  harness.ActionID = "admin.db_dictionary_table_get"
	actionAdminSidekiqQueueDelete  harness.ActionID = "admin.sidekiq_queue_delete"
	actionAdminConcurrencyGet      harness.ActionID = "admin.sidekiq_concurrency_limit_get"
	actionAdminConcurrencySet      harness.ActionID = "admin.sidekiq_concurrency_limit_set"
	actionAdminConcurrencyDelete   harness.ActionID = "admin.sidekiq_concurrency_limit_delete"
)
