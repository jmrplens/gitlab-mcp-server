// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package adminspecs

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/billingadmin"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/license"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ownerBillingAdmin is the owner package of the namespace billing actions.
const ownerBillingAdmin = "billingadmin"

// The licensing and billing actions the metadata below cross-links.
const (
	actionLicenseList        = "admin.license_list"
	actionLicenseGetByID     = "admin.license_get_by_id"
	actionLicenseRefresh     = "admin.license_refresh_billable_users"
	actionLicenseGet         = "admin.license_get"
	actionSubscriptionGet    = "admin.namespace_subscription_get"
	actionSubscriptionCreate = "admin.namespace_subscription_create"
	actionSubscriptionUpdate = "admin.namespace_subscription_update"
	actionNamespaceUpdate    = "admin.namespace_update"
	actionMinutesCreate      = "admin.namespace_compute_minutes_create"
	actionMinutesMove        = "admin.namespace_compute_minutes_move"
	actionExclusionList      = "admin.storage_limit_exclusion_list"
	actionExclusionCreate    = "admin.storage_limit_exclusion_create"
	actionExclusionDelete    = "admin.storage_limit_exclusion_delete"
	actionAddOnGet           = "admin.namespace_add_on_purchase_get"
	actionAddOnCreate        = "admin.namespace_add_on_purchase_create"
	actionAddOnUpdate        = "admin.namespace_add_on_purchase_update"
	actionNamespaceGet       = "user.namespace_get"
)

// The individual tools of the licensing and billing actions, which key the
// metadata below.
const (
	toolLicenseList          = "gitlab_admin_license_list"
	toolLicenseGetByID       = "gitlab_admin_license_get_by_id"
	toolLicenseUsageExport   = "gitlab_admin_license_usage_export"
	toolLicenseRefresh       = "gitlab_admin_license_refresh_billable_users"
	toolSubscriptionGet      = "gitlab_admin_namespace_subscription_get"
	toolSubscriptionCreate   = "gitlab_admin_namespace_subscription_create"
	toolSubscriptionUpdate   = "gitlab_admin_namespace_subscription_update"
	toolNamespaceUpdate      = "gitlab_admin_namespace_update"
	toolMinutesCreate        = "gitlab_admin_namespace_compute_minutes_create"
	toolMinutesMove          = "gitlab_admin_namespace_compute_minutes_move"
	toolExclusionList        = "gitlab_admin_storage_limit_exclusion_list"
	toolExclusionCreate      = "gitlab_admin_storage_limit_exclusion_create"
	toolExclusionDelete      = "gitlab_admin_storage_limit_exclusion_delete"
	toolAddOnGet             = "gitlab_admin_namespace_add_on_purchase_get"
	toolAddOnCreate          = "gitlab_admin_namespace_add_on_purchase_create"
	toolAddOnUpdate          = "gitlab_admin_namespace_add_on_purchase_update"
	toolCreditCardValidation = "gitlab_admin_credit_card_validation_update" //#nosec G101 -- tool name, not a credential
)

// billingSpecs returns the admin actions of licensing and namespace billing
// issue 1950 reaches: the licenses the instance holds, their usage export
// and billable users, and a namespace's subscription, plan settings, compute
// minutes, storage limit exclusion and add-on purchases, and the record of a
// user's credit card validation.
//
// The four license actions are Free like the license actions before them, on
// an Enterprise Edition instance ([licenseSpec]): they read and refresh the
// license that makes an instance paid. The namespace billing routes are served
// from Premium ([premiumEnterpriseCodeSpec]), except the three of the storage
// limit exclusions, which GitLab answers on GitLab.com alone ([dotComSpec]).
// The card validation is the Community Edition's own route.
//
// The usage export is sent as a GET and still classified as a write: when the
// current license is an offline cloud license, GitLab's after hook on the
// route records the export in the instance-wide license_usage_data_exported
// setting (ee/lib/api/license.rb:29-31 at v19.6.1-ee), which tracks whether
// the usage report that license owes has been exported. Read-only mode and
// safe mode keep that change off a session that asked for none.
func billingSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		licenseSpec(adminReadSpec("license_list", ownerLicense, toolutil.RouteAction(client, license.List), toolLicenseList)),
		licenseSpec(adminReadSpec("license_get_by_id", ownerLicense, toolutil.RouteAction(client, license.GetByID), toolLicenseGetByID)),
		licenseSpec(adminUpdateSpec("license_usage_export", ownerLicense, toolutil.RouteAction(client, license.UsageExport), toolLicenseUsageExport)),
		licenseSpec(adminUpdateSpec("license_refresh_billable_users", ownerLicense, toolutil.RouteAction(client, license.RefreshBillableUsers), toolLicenseRefresh)),
		premiumEnterpriseCodeSpec(adminReadSpec("namespace_subscription_get", ownerBillingAdmin, toolutil.RouteAction(client, billingadmin.SubscriptionGet), toolSubscriptionGet)),
		premiumEnterpriseCodeSpec(adminCreateSpec("namespace_subscription_create", ownerBillingAdmin, toolutil.RouteAction(client, billingadmin.SubscriptionCreate), toolSubscriptionCreate)),
		premiumEnterpriseCodeSpec(adminUpdateSpec("namespace_subscription_update", ownerBillingAdmin, toolutil.RouteAction(client, billingadmin.SubscriptionUpdate), toolSubscriptionUpdate)),
		premiumEnterpriseCodeSpec(adminUpdateSpec("namespace_update", ownerBillingAdmin, toolutil.RouteAction(client, billingadmin.NamespaceUpdate), toolNamespaceUpdate)),
		premiumEnterpriseCodeSpec(adminCreateSpec("namespace_compute_minutes_create", ownerBillingAdmin, toolutil.RouteAction(client, billingadmin.MinutesCreate), toolMinutesCreate)),
		premiumEnterpriseCodeSpec(effectConfirmedUpdateSpec("namespace_compute_minutes_move", ownerBillingAdmin, toolutil.DestructiveAction(client, billingadmin.MinutesMove), toolMinutesMove)),
		dotComSpec(adminReadSpec("storage_limit_exclusion_list", ownerBillingAdmin, toolutil.RouteAction(client, billingadmin.ExclusionList), toolExclusionList)),
		dotComSpec(adminCreateSpec("storage_limit_exclusion_create", ownerBillingAdmin, toolutil.RouteAction(client, billingadmin.ExclusionCreate), toolExclusionCreate)),
		dotComSpec(adminDeleteSpec("storage_limit_exclusion_delete", ownerBillingAdmin, toolutil.DestructiveVoidAction(client, billingadmin.ExclusionDelete), toolExclusionDelete)),
		premiumEnterpriseCodeSpec(adminReadSpec("namespace_add_on_purchase_get", ownerBillingAdmin, toolutil.RouteAction(client, billingadmin.AddOnGet), toolAddOnGet)),
		premiumEnterpriseCodeSpec(adminCreateSpec("namespace_add_on_purchase_create", ownerBillingAdmin, toolutil.RouteAction(client, billingadmin.AddOnCreate), toolAddOnCreate)),
		premiumEnterpriseCodeSpec(adminUpdateSpec("namespace_add_on_purchase_update", ownerBillingAdmin, toolutil.RouteAction(client, billingadmin.AddOnUpdate), toolAddOnUpdate)),
		adminUpdateSpec("credit_card_validation_update", ownerBillingAdmin, toolutil.RouteAction(client, billingadmin.CreditCardUpdate), toolCreditCardValidation),
	}
}

// Parameter guidance the billing actions share.
var (
	guidanceBillingNamespace = toolutil.ParameterGuidance{
		SemanticRole:   "namespace_id",
		ValueSource:    "Namespace numeric ID or full path from user.namespace_get or user.namespace_list output.",
		ExampleBinding: `params.namespace_id:"acme"`,
	}
	guidanceAddOnName = toolutil.ParameterGuidance{
		SemanticRole:   "add_on_name",
		ValueSource:    "Name of a GitLab add-on, such as code_suggestions for GitLab Duo Pro or duo_enterprise.",
		ExampleBinding: `params.add_on_name:"code_suggestions"`,
	}
	guidanceLicenseID = toolutil.ParameterGuidance{
		SemanticRole:   "license_id",
		ValueSource:    "License numeric ID from admin.license_list output.",
		ExampleBinding: "params.id:2",
	}
)

// billingMeta is the discovery metadata of the actions billingSpecs returns,
// keyed by individual tool name as adminActionMeta is.
var billingMeta = map[string]adminActionMetaEntry{
	toolLicenseList: {
		usage:       "List every license the instance holds, current, past and future, with plan, dates, licensee and user limit. Administrators only.",
		aliases:     []string{"list licenses", "all licenses", "license history"},
		related:     []string{actionLicenseGetByID, actionLicenseGet, "admin.license_add"},
		description: "List all licenses. Returns: the licenses with id, plan, dates, licensee, add-ons and user limit. See also: gitlab_admin_license_get_by_id, gitlab_get_license.",
	},
	toolLicenseGetByID: {
		usage:       "Get one license the instance holds by its id, not only the current one, with its active users.",
		aliases:     []string{"get license by id", "show license", "license details by id"},
		related:     []string{actionLicenseList, actionLicenseRefresh, "admin.license_delete"},
		description: "Get a license by id. Returns: the license with plan, dates, licensee, add-ons, user limit and active users. See also: gitlab_admin_license_list, gitlab_delete_license.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceLicenseID},
	},
	toolLicenseUsageExport: {
		usage:       "Download the usage export of the current license: the CSV of its historical active user counts, as GitLab's sales team asks for at renewal. The license key GitLab puts in the first row is redacted. With an offline cloud license GitLab also records that the usage was exported, an instance setting, so read-only mode withholds the action.",
		aliases:     []string{"license usage export", "download license usage", "historical user count csv"},
		related:     []string{actionLicenseGet, actionLicenseList},
		description: "Download the license usage export, its license key redacted. With an offline cloud license GitLab records the export in an instance setting. Returns: the CSV content and its size. See also: gitlab_get_license.",
	},
	toolLicenseRefresh: {
		usage:       "Ask GitLab to recalculate a license's billable users now instead of waiting for the daily job. GitLab recalculates in the background.",
		aliases:     []string{"refresh billable users", "recalculate billable users", "update license user count"},
		related:     []string{actionLicenseGetByID, actionLicenseList},
		description: "Recalculate a license's billable users. Returns: GitLab's acceptance. See also: gitlab_admin_license_get_by_id.",
		guidance:    map[string]toolutil.ParameterGuidance{"id": guidanceLicenseID},
	},
	toolSubscriptionGet: {
		usage:       "Get a namespace's GitLab subscription: its plan, seats and billing period. A namespace with none answers every field null.",
		aliases:     []string{"namespace subscription", "group subscription plan", "subscription seats"},
		related:     []string{actionSubscriptionUpdate, actionSubscriptionCreate, actionNamespaceGet},
		description: "Get a namespace's subscription. Returns: the plan, seat usage and billing dates. See also: gitlab_admin_namespace_subscription_update, gitlab_namespace_get.",
		guidance:    map[string]toolutil.ParameterGuidance{"namespace_id": guidanceBillingNamespace},
	},
	toolSubscriptionCreate: {
		usage:       "Create a namespace's GitLab subscription from a start date, with its plan code, seats, end date and trial settings. Administrators only, Enterprise Edition. GitLab deprecated this route in 17.7 for its subscription portal's internal API.",
		aliases:     []string{"create namespace subscription", "add group subscription", "assign plan to namespace"},
		related:     []string{actionSubscriptionGet, actionSubscriptionUpdate},
		description: "Create a namespace's subscription, through a route GitLab deprecated in 17.7. Returns: the plan, seat usage and billing dates. See also: gitlab_admin_namespace_subscription_get.",
		guidance:    map[string]toolutil.ParameterGuidance{"namespace_id": guidanceBillingNamespace},
	},
	toolSubscriptionUpdate: {
		usage:       "Change a namespace's GitLab subscription: its plan code, seats, dates or trial settings. A field left out keeps its value. GitLab deprecated this route in 17.7 for its subscription portal's internal API.",
		aliases:     []string{"update namespace subscription", "change group plan", "change subscription seats"},
		related:     []string{actionSubscriptionGet, actionNamespaceUpdate},
		description: "Update a namespace's subscription, through a route GitLab deprecated in 17.7. Returns: the plan, seat usage and billing dates. See also: gitlab_admin_namespace_subscription_get, gitlab_admin_namespace_update.",
		guidance:    map[string]toolutil.ParameterGuidance{"namespace_id": guidanceBillingNamespace},
	},
	toolNamespaceUpdate: {
		usage:       "Change a namespace's plan settings: its compute minutes quota and extra minutes, its additional purchased storage, and its subscription with them. GitLab deprecated this route in 17.8 for its subscription portal's internal API.",
		aliases:     []string{"update namespace limits", "set compute minutes quota", "set namespace storage purchase"},
		related:     []string{actionNamespaceGet, actionSubscriptionUpdate, actionMinutesCreate},
		description: "Update a namespace's plan settings, through a route GitLab deprecated in 17.8. Returns: the namespace with its plan, minutes, storage and seat settings. See also: gitlab_namespace_get, gitlab_admin_namespace_subscription_update.",
		guidance:    map[string]toolutil.ParameterGuidance{"namespace_id": guidanceBillingNamespace},
	},
	toolMinutesCreate: {
		usage:       "Record compute minute packs a namespace bought, each with its minutes, expiry and purchase ID. GitLab deprecated this route in 17.7 for its subscription portal's internal API.",
		aliases:     []string{"add compute minutes", "record minutes purchase", "buy ci minutes"},
		related:     []string{actionMinutesMove, actionNamespaceUpdate},
		description: "Record a namespace's compute minute packs, through a route GitLab deprecated in 17.7. Returns: the recorded packs. See also: gitlab_admin_namespace_compute_minutes_move.",
	},
	toolMinutesMove: {
		usage:       "Move every purchased compute minute pack of a namespace to another namespace. GitLab moves them in the background. Requires confirmation. GitLab deprecated this route in 17.7 for its subscription portal's internal API.",
		aliases:     []string{"move compute minutes", "transfer minutes packs", "move ci minutes"},
		related:     []string{actionMinutesCreate, actionNamespaceUpdate},
		description: "Move a namespace's compute minute packs, through a route GitLab deprecated in 17.7. Requires confirmation. Returns: GitLab's acceptance. See also: gitlab_admin_namespace_compute_minutes_create.",
	},
	toolExclusionList: {
		usage:       "List the namespaces excluded from the storage limit, with the reason. GitLab serves it on GitLab.com only.",
		aliases:     []string{"list storage limit exclusions", "namespaces excluded from storage limit"},
		related:     []string{actionExclusionCreate, actionExclusionDelete},
		description: "List storage limit exclusions. Returns: the exclusions with namespace and reason, with pagination. See also: gitlab_admin_storage_limit_exclusion_create.",
	},
	toolExclusionCreate: {
		usage:       "Exclude a namespace from the storage limit, giving the reason. GitLab serves it on GitLab.com only.",
		aliases:     []string{"exclude namespace from storage limit", "storage limit exception"},
		related:     []string{actionExclusionList, actionExclusionDelete},
		description: "Exclude a namespace from the storage limit. Returns: the exclusion with namespace and reason. See also: gitlab_admin_storage_limit_exclusion_delete.",
		guidance:    map[string]toolutil.ParameterGuidance{"namespace_id": guidanceBillingNamespace},
	},
	toolExclusionDelete: {
		usage:       "Remove a namespace's storage limit exclusion, so the limit applies to it again. GitLab serves it on GitLab.com only.",
		aliases:     []string{"remove storage limit exclusion", "delete storage exclusion"},
		related:     []string{actionExclusionList, actionExclusionCreate},
		description: "Remove a storage limit exclusion. Requires confirmation. Returns: a deletion confirmation. See also: gitlab_admin_storage_limit_exclusion_list.",
		guidance:    map[string]toolutil.ParameterGuidance{"namespace_id": guidanceBillingNamespace},
	},
	toolAddOnGet: {
		usage:       "Get a namespace's purchase of one add-on, such as code_suggestions, with its seats and dates. GitLab deprecated this route in 17.7 for its subscription portal's internal API.",
		aliases:     []string{"get add-on purchase", "duo seats purchase", "namespace add-on"},
		related:     []string{actionAddOnCreate, actionAddOnUpdate, actionSubscriptionGet},
		description: "Get a namespace's add-on purchase, through a route GitLab deprecated in 17.7. Returns: the purchase with add-on, quantity, dates and purchase ID. See also: gitlab_admin_namespace_add_on_purchase_update.",
		guidance:    map[string]toolutil.ParameterGuidance{"namespace_id": guidanceBillingNamespace, "add_on_name": guidanceAddOnName},
	},
	toolAddOnCreate: {
		usage:       "Record a namespace's purchase of an add-on, such as code_suggestions, with its seats, start and expiry dates and purchase ID. GitLab deprecated this route in 17.7 for its subscription portal's internal API.",
		aliases:     []string{"create add-on purchase", "add duo seats", "record add-on purchase"},
		related:     []string{actionAddOnGet, actionAddOnUpdate},
		description: "Record a namespace's add-on purchase, through a route GitLab deprecated in 17.7. Returns: the purchase with add-on, quantity, dates and purchase ID. See also: gitlab_admin_namespace_add_on_purchase_get.",
		guidance:    map[string]toolutil.ParameterGuidance{"namespace_id": guidanceBillingNamespace, "add_on_name": guidanceAddOnName},
	},
	toolAddOnUpdate: {
		usage:       "Change a namespace's purchase of an add-on: its seats, trial flag or purchase ID. GitLab requires both started_on and expires_on on every update. GitLab deprecated this route in 17.7 for its subscription portal's internal API.",
		aliases:     []string{"update add-on purchase", "change duo seats", "extend add-on purchase"},
		related:     []string{actionAddOnGet, actionAddOnCreate},
		description: "Update a namespace's add-on purchase, through a route GitLab deprecated in 17.7. Returns: the purchase with add-on, quantity, dates and purchase ID. See also: gitlab_admin_namespace_add_on_purchase_get.",
		guidance:    map[string]toolutil.ParameterGuidance{"namespace_id": guidanceBillingNamespace, "add_on_name": guidanceAddOnName},
	},
	toolCreditCardValidation: {
		usage:       "Record that a user validated a credit card, with the card's network, last four digits, expiry and holder, as GitLab's subscription portal does. The user is named by numeric ID only. The mask number must be exactly four digits, never the whole card number, or nothing is sent. The card data is never shown back. GitLab deprecated this route in 17.7 for its subscription portal's internal API.",
		aliases:     []string{"credit card validation", "mark user card validated", "record card verification"},
		related:     []string{"user.get"},
		description: "Record a user's credit card validation, through a route GitLab deprecated in 17.7. Returns: the user ID and the validation time, nothing of the card. See also: gitlab_get_user.",
	},
}
