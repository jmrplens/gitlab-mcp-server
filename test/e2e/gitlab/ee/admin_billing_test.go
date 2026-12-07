// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// admin_billing_test.go covers the admin actions of licensing and namespace
// billing (issue 1950) and the AI catalog seed of governance (issue 1952)
// that only an Enterprise Edition instance serves, once per surface: the
// licenses the instance holds, a throwaway group's subscription, plan
// settings, compute minutes and add-on purchase, and the storage limit
// exclusions, which a self-managed instance refuses as GitLab.com only.

package ee

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/aicatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/billingadmin"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/license"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The add-on the billing scenario purchases and the plan it subscribes the
// group to.
const (
	billingAddOn = "code_suggestions"
	billingPlan  = "premium"
)

// TestAdminAICatalog_SeedExternalAgents seeds the AI catalog on every
// surface. GitLab seeds the agents once per instance and refuses a second
// seed as already done, so a call is held to either answer, and to no other.
func TestAdminAICatalog_SeedExternalAgents(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		seeded, err := harness.Try[aicatalog.SeedOutput](e.On(surface), actionAdminAICatalogSeed, nil)
		switch {
		case err == nil && !strings.Contains(seeded.Message, "seeded"):
			e.T.Errorf("%s answered %+v, want GitLab's confirmation", actionAdminAICatalogSeed, seeded)
		case err != nil && !strings.Contains(err.Error(), "already seeded"):
			e.T.Errorf("%s was refused with %q, want the refusal of an instance already seeded", actionAdminAICatalogSeed, firstLine(err.Error()))
		}
	})
}

// TestAdminLicenses_ReadExportAndRefresh lists the instance's licenses, reads
// the first by its ID, downloads the usage export and asks for the billable
// users to be recalculated, on every surface. GitLab may throttle the
// recalculation, which is held to its rate limit refusal.
func TestAdminLicenses_ReadExportAndRefresh(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin), harness.Locks(harness.LockInstanceLicense))
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		listed := harness.Do[license.ListOutput](s, actionAdminLicenseList, nil)
		if len(listed.Licenses) == 0 {
			e.T.Fatalf("%s answered no license on a licensed instance", actionAdminLicenseList)
		}
		id := listed.Licenses[0].ID
		got := harness.Do[license.GetOutput](s, actionAdminLicenseGetByID, map[string]any{"id": id})
		if got.License.ID != id || got.License.Plan == "" {
			e.T.Errorf("%s answered %+v, want license %d with its plan", actionAdminLicenseGetByID, got.License, id)
		}
		export := harness.Do[license.UsageExportOutput](s, actionAdminLicenseUsageExport, nil)
		if export.SizeBytes == 0 || !strings.HasPrefix(export.Content, "License Key,"+toolutil.RedactedSecretValue) {
			e.T.Errorf("%s answered %d byte(s) of %d sent, want the CSV opening with its license key redacted", actionAdminLicenseUsageExport, len(export.Content), export.SizeBytes)
		}
		refreshed, err := harness.Try[license.RefreshOutput](s, actionAdminLicenseRefreshUsers, map[string]any{"id": id})
		switch {
		case err == nil && !refreshed.Success:
			e.T.Errorf("%s answered %+v, want GitLab's acceptance", actionAdminLicenseRefreshUsers, refreshed)
		case err != nil && !strings.Contains(err.Error(), "429"):
			e.T.Errorf("%s was refused with %q, want the acceptance or the rate limit", actionAdminLicenseRefreshUsers, firstLine(err.Error()))
		}
	})
}

// TestAdminNamespaceBilling_SubscriptionMinutesAndAddOns subscribes a
// throwaway group, changes its seats and its compute minutes quota, records
// a compute minute pack and moves it to a second group, and records, reads
// and changes an add-on purchase, on every surface.
//
// Each surface makes its own pair of groups: GitLab keeps one subscription
// per namespace (validates :namespace_id, uniqueness: true in
// ee/app/models/gitlab_subscription.rb) and one purchase of an add-on, so a
// second surface creating either on a shared group would be refused 400.
func TestAdminNamespaceBilling_SubscriptionMinutesAndAddOns(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin))
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		from := fixture.NewGroup(e, fixture.WithGroupNamePrefix("adm-billing"))
		to := fixture.NewGroup(e, fixture.WithGroupNamePrefix("adm-billing-to"))
		s := e.On(surface)
		namespace := map[string]any{"namespace_id": strconv.FormatInt(from.ID, 10)}
		today := time.Now().UTC().Format(time.DateOnly)
		nextYear := time.Now().UTC().AddDate(1, 0, 0).Format(time.DateOnly)

		before := harness.Do[billingadmin.SubscriptionOutput](s, actionAdminSubscriptionGet, namespace)
		e.T.Logf("%s before the create answered the plan %v", actionAdminSubscriptionGet, before.Plan.Code)
		subscribed := harness.Do[billingadmin.SubscriptionOutput](s, actionAdminSubscriptionCreate, withParams(namespace, map[string]any{
			"start_date": today, "end_date": nextYear, "plan_code": billingPlan, "seats": 10,
		}))
		if subscribed.Plan.Code == nil || *subscribed.Plan.Code != billingPlan {
			e.T.Errorf("%s answered %+v, want the %s plan", actionAdminSubscriptionCreate, subscribed.Plan, billingPlan)
		}
		updated := harness.Do[billingadmin.SubscriptionOutput](s, actionAdminSubscriptionUpdate, withParams(namespace, map[string]any{"seats": 12}))
		if updated.Usage.SeatsInSubscription == nil || *updated.Usage.SeatsInSubscription != 12 {
			e.T.Errorf("%s answered %+v, want 12 seats", actionAdminSubscriptionUpdate, updated.Usage)
		}

		// GitLab shows the quota only to an administrator of GitLab.com
		// (update_subscription_limit in ee/app/policies/ee/group_policy.rb), so a
		// self-managed instance answers the update without it: the namespace
		// is what is held here, and the quota only when one comes back.
		limits := harness.Do[billingadmin.NamespaceOutput](s, actionAdminNamespaceUpdate, withParams(namespace, map[string]any{"shared_runners_minutes_limit": 400}))
		if limits.ID != from.ID || (limits.SharedRunnersMinutesLimit != nil && *limits.SharedRunnersMinutesLimit != 400) {
			e.T.Errorf("%s answered %+v, want group %d with a quota of 400 minutes or none shown", actionAdminNamespaceUpdate, limits, from.ID)
		}

		// A pack's purchase_xid takes at most 50 characters
		// (ee/app/models/ci/minutes/additional_pack.rb), fewer than a generated
		// name carries, so it is a short one of its own.
		packs := harness.Do[billingadmin.MinutesCreateOutput](s, actionAdminMinutesCreate, withParams(namespace, map[string]any{
			"packs": []map[string]any{{"number_of_minutes": 1000, "expires_at": nextYear, "purchase_xid": "e2e-minutes-" + strconv.FormatInt(time.Now().UnixNano(), 36)}},
		}))
		if len(packs.Packs) != 1 || packs.Packs[0].NumberOfMinutes != 1000 {
			e.T.Errorf("%s answered %+v, want the one pack of 1000 minutes", actionAdminMinutesCreate, packs)
		}
		moved := harness.Do[billingadmin.MinutesMoveOutput](s, actionAdminMinutesMove, withParams(namespace, map[string]any{"target_id": strconv.FormatInt(to.ID, 10)}))
		e.T.Logf("%s answered %q", actionAdminMinutesMove, moved.Message)

		addOn := withParams(namespace, map[string]any{"add_on_name": billingAddOn})
		created := harness.Do[billingadmin.AddOnPurchase](s, actionAdminAddOnCreate, withParams(addOn, map[string]any{
			"quantity": 5, "started_on": today, "expires_on": nextYear, "purchase_xid": e.Name("addon"),
		}))
		if created.Quantity != 5 || created.NamespaceID != from.ID {
			e.T.Errorf("%s answered %+v, want 5 seats on group %d", actionAdminAddOnCreate, created, from.ID)
		}
		read := harness.Do[billingadmin.AddOnPurchase](s, actionAdminAddOnGet, addOn)
		if read.Quantity != 5 {
			e.T.Errorf("%s answered %+v, want the 5 seats just recorded", actionAdminAddOnGet, read)
		}
		changed := harness.Do[billingadmin.AddOnPurchase](s, actionAdminAddOnUpdate, withParams(addOn, map[string]any{
			"quantity": 7, "started_on": today, "expires_on": nextYear,
		}))
		if changed.Quantity != 7 {
			e.T.Errorf("%s answered %+v, want 7 seats", actionAdminAddOnUpdate, changed)
		}
	})
}

// TestAdminStorageLimitExclusions_AnswerGitLabComOnly holds the list, the
// creation and the removal of a storage limit exclusion to the 403 a
// self-managed instance answers them with, which names GitLab.com, on every
// surface.
func TestAdminStorageLimitExclusions_AnswerGitLabComOnly(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin))
	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("adm-storage"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		namespace := map[string]any{"namespace_id": strconv.FormatInt(group.ID, 10)}
		assertGitLabComOnly(e, s, actionAdminExclusionList, nil)
		assertGitLabComOnly(e, s, actionAdminExclusionCreate, withParams(namespace, map[string]any{"reason": "e2e"}))
		assertGitLabComOnly(e, s, actionAdminExclusionDelete, namespace)
	})
}

// assertGitLabComOnly holds one call to the 403 GitLab answers a route it
// serves on GitLab.com only, which names GitLab.com.
func assertGitLabComOnly(e *harness.Env, s *harness.Session, id harness.ActionID, params map[string]any) {
	e.T.Helper()
	refusal := harness.Refused(s, id, params, harness.FailureForbidden)
	if !strings.Contains(refusal, "GitLab.com only") {
		e.T.Errorf("%s was refused with %q, want the refusal that names GitLab.com", id, firstLine(refusal))
	}
}
