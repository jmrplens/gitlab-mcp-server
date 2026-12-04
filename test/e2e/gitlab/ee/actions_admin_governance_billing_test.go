// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_admin_governance_billing_test.go names the admin actions of
// governance (issue 1952) and of licensing and namespace billing (issue
// 1950) that only an Enterprise Edition instance serves, once each, for the
// reason actions_test.go gives. The five experiments actions answer GitLab
// team members only, so their scenario holds each to the 403 an instance
// answers only because it mounts the route.

package ee

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// The AI catalog seed and the licenses the instance holds.
const (
	actionAdminAICatalogSeed       harness.ActionID = "admin.ai_catalog_seed_external_agents"
	actionAdminLicenseList         harness.ActionID = "admin.license_list"
	actionAdminLicenseGetByID      harness.ActionID = "admin.license_get_by_id"
	actionAdminLicenseUsageExport  harness.ActionID = "admin.license_usage_export"
	actionAdminLicenseRefreshUsers harness.ActionID = "admin.license_refresh_billable_users"
)

// The experiments API, which answers GitLab team members only.
const (
	actionAdminExperimentList             harness.ActionID = "admin.experiment_list"
	actionAdminExperimentAssignmentGet    harness.ActionID = "admin.experiment_assignment_get"
	actionAdminExperimentAssignmentCreate harness.ActionID = "admin.experiment_assignment_create"
	actionAdminExperimentAssignmentDelete harness.ActionID = "admin.experiment_assignment_delete"
	actionAdminExperimentCacheDelete      harness.ActionID = "admin.experiment_cache_delete"
)

// A namespace's subscription, plan settings, compute minutes, add-on
// purchases and storage limit exclusion.
const (
	actionAdminSubscriptionGet    harness.ActionID = "admin.namespace_subscription_get"
	actionAdminSubscriptionCreate harness.ActionID = "admin.namespace_subscription_create"
	actionAdminSubscriptionUpdate harness.ActionID = "admin.namespace_subscription_update"
	actionAdminNamespaceUpdate    harness.ActionID = "admin.namespace_update"
	actionAdminMinutesCreate      harness.ActionID = "admin.namespace_compute_minutes_create"
	actionAdminMinutesMove        harness.ActionID = "admin.namespace_compute_minutes_move"
	actionAdminAddOnGet           harness.ActionID = "admin.namespace_add_on_purchase_get"
	actionAdminAddOnCreate        harness.ActionID = "admin.namespace_add_on_purchase_create"
	actionAdminAddOnUpdate        harness.ActionID = "admin.namespace_add_on_purchase_update"
	actionAdminExclusionList      harness.ActionID = "admin.storage_limit_exclusion_list"
	actionAdminExclusionCreate    harness.ActionID = "admin.storage_limit_exclusion_create"
	actionAdminExclusionDelete    harness.ActionID = "admin.storage_limit_exclusion_delete"
)
