// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// compliancepolicy_test.go covers the instance's compliance policy
// settings: the read, and the two refusals the update makes, one before
// GitLab is asked and one from GitLab. Nothing here changes the setting,
// which is instance-wide and would be visible to every other test.
//
// It also covers the policy store, the Ultimate experiment that keeps the
// security policies of an organization and of a group: its catalogs, an
// organization policy's whole life, and the refusal of a group that has not
// opted in, which no API can opt in.

package ee

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/compliancepolicy"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestCompliancePolicy_Settings_ReadAndTheUpdateRefusals reads the
// settings on every surface, then asks for an update with no namespace,
// which the handler refuses before any request, and one naming a namespace
// that does not exist, which GitLab refuses.
//
// Replaces: TestMeta_CompliancePolicy
func TestCompliancePolicy_Settings_ReadAndTheUpdateRefusals(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.Tier(edition.Ultimate)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)

		settings := harness.Do[compliancepolicy.Output](s, actionCompliancePolicyGet, nil)
		if settings.CSPNamespaceID == nil {
			e.T.Log("no compliance policy namespace is set")
		} else {
			e.T.Logf("the compliance policy namespace is %d", *settings.CSPNamespaceID)
		}

		refused := harness.ExpectToolError(s, actionCompliancePolicyUpdate, nil, "csp_namespace_id")
		assertMentions(e, "the update with no namespace", refused, "required")

		refused = harness.ExpectToolError(s, actionCompliancePolicyUpdate, map[string]any{"csp_namespace_id": missingID}, "csp_namespace_id")
		assertMentions(e, "the update naming a missing namespace", refused, "top-level group", "lock")
	})
}

// flagPolicyStore is the feature flag GitLab serves the policy store behind,
// off by default (doc/api/policy_store.md).
const flagPolicyStore = "security_policies_v2"

// flagToolCallSnapshot is the flag of the AI tool call policy snapshot, off by
// default too and asked beside the policy store's.
const flagToolCallSnapshot = "ai_tool_call_policy_snapshot"

// defaultOrganizationID is the organization a self-managed instance creates
// on install and puts every user and group in.
const defaultOrganizationID = int64(1)

// policyStoreSetting is the application setting that turns the experiment on
// for the instance, which client-go's UpdateSettingsOptions does not model.
const policyStoreSetting = "policy_store_experiment_enabled"

// organizationOptInDocument opts an organization in to, or out of, the
// policy store experiment.
const organizationOptInDocument = `mutation($id: OrganizationsOrganizationID!, $enabled: Boolean) {
  organizationUpdate(input: {id: $id, policyStoreExperimentEnabled: $enabled}) { errors }
}`

// TestCompliancePolicy_PolicyStore_CatalogsAndAnOrganizationPolicysLife turns
// the experiment on for the instance and the default organization, then on
// every surface reads the three catalogs, creates a disabled organization
// policy, reads it, finds it in the listing, changes its mode and deletes it,
// and asserts that each of the five group routes is refused for a group that
// has not opted in, which GitLab answers 403 and no API can change. A flag
// this GitLab does not define belongs to a release the policy store predates,
// and the scenario logs it and stops.
//
// The policy is created disabled and stays so, because an active
// organization policy would act on every other test's deployments.
//
// The setting is written before the flag on purpose. Each Puma process keeps
// the application settings for application_settings_cache_seconds (60 s by
// default), and the opt-in answers "Policy Store experiment is not available
// for this organization" while the process it reaches still holds the setting
// off (Organization#policy_store_experiment_available?), so the flag's wait for
// its own cache, about 61 s from the flag write, covers the setting's too.
func TestCompliancePolicy_PolicyStore_CatalogsAndAnOrganizationPolicysLife(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.Tier(edition.Ultimate)), harness.Locks(harness.LockInstanceGlobal))

	if !fixture.FeatureDefined(e, flagPolicyStore) {
		e.T.Logf("this GitLab does not define %s, so the policy store is not in this release", flagPolicyStore)
		return
	}
	enablePolicyStoreSetting(e)
	fixture.PinFeature(e, flagPolicyStore, true)
	optInOrganization(e, defaultOrganizationID)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e)
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)

		triggers := harness.Do[compliancepolicy.TriggerListOutput](s, actionPolicyStoreTriggerList, nil)
		if !slices.ContainsFunc(triggers.Triggers, func(t compliancepolicy.TriggerOutput) bool { return t.ID == "deployment_requested" }) {
			e.T.Errorf("triggers = %+v, want deployment_requested among them", triggers.Triggers)
		}
		actions := harness.Do[compliancepolicy.ActionKindListOutput](s, actionPolicyStoreActionList, nil)
		if !slices.ContainsFunc(actions.Actions, func(a compliancepolicy.CatalogEntryOutput) bool { return a.ID == "block" }) {
			e.T.Errorf("actions = %+v, want block among them", actions.Actions)
		}
		// The AI agent tool call trigger and the action only it takes came
		// with GitLab 19.7.
		if e.GitLabAtLeast(19, 7) && !slices.ContainsFunc(actions.Actions, func(a compliancepolicy.CatalogEntryOutput) bool { return a.ID == "ask_user" }) {
			e.T.Errorf("actions = %+v, want ask_user among them", actions.Actions)
		}
		rules := harness.Do[compliancepolicy.RuleKindListOutput](s, actionPolicyStoreRuleList, nil)
		if !slices.ContainsFunc(rules.Rules, func(r compliancepolicy.CatalogEntryOutput) bool { return r.ID == "custom" }) {
			e.T.Errorf("rules = %+v, want custom among them", rules.Rules)
		}

		name := e.Name("policy")
		created := harness.Do[compliancepolicy.PolicyOutput](s, actionPolicyStoreOrganizationCreate, map[string]any{
			"organization_id": defaultOrganizationID,
			"name":            name,
			"trigger_type":    "deployment_requested",
			"rules":           []map[string]any{{"type": "custom", "value": "package governance"}},
			"actions":         []map[string]any{{"type": "block"}},
			"mode":            "audit",
			"lifecycle_state": "disabled",
		})
		e.Defer("policy store policy "+name, func(ctx context.Context) error {
			return deleteOrganizationPolicy(ctx, e, defaultOrganizationID, created.ID)
		})
		if created.Name != name || created.NamespaceID != nil || created.LifecycleState != "disabled" || created.Version != 1 {
			e.T.Errorf("created = %+v, want the disabled organization-wide policy %s at version 1", created, name)
		}
		policy := map[string]any{"organization_id": defaultOrganizationID, "policy_id": created.ID}

		got := harness.Do[compliancepolicy.PolicyOutput](s, actionPolicyStoreOrganizationGet, policy)
		if got.ID != created.ID || got.TriggerType != "deployment_requested" || len(got.Rules) != 1 || len(got.Actions) != 1 {
			e.T.Errorf("read = %+v, want the policy as created", got)
		}
		listed := harness.Do[compliancepolicy.PolicyListOutput](s, actionPolicyStoreOrganizationList, map[string]any{
			"organization_id": defaultOrganizationID, "lifecycle_state": "disabled", "trigger_type": "deployment_requested", "per_page": 100,
		})
		if !slices.ContainsFunc(listed.Policies, func(p compliancepolicy.PolicyOutput) bool { return p.ID == created.ID }) {
			e.T.Errorf("disabled listing = %+v, want policy %d", listed.Policies, created.ID)
		}
		updated := harness.Do[compliancepolicy.PolicyOutput](s, actionPolicyStoreOrganizationUpdate, withParams(policy, map[string]any{"mode": "warn"}))
		if updated.Mode != "warn" || updated.Version != created.Version+1 || updated.LifecycleState != "disabled" {
			e.T.Errorf("updated = %+v, want mode warn at the next version and still disabled", updated)
		}
		harness.DoVoid(s, actionPolicyStoreOrganizationDelete, policy)
		harness.Refused(s, actionPolicyStoreOrganizationGet, policy, harness.FailureNotFound)

		groupPolicy := map[string]any{"group_id": group.IDParam(), "policy_id": created.ID}
		harness.Refused(s, actionPolicyStoreGroupList, map[string]any{"group_id": group.IDParam()}, harness.FailureForbidden)
		harness.Refused(s, actionPolicyStoreGroupGet, groupPolicy, harness.FailureForbidden)
		harness.Refused(s, actionPolicyStoreGroupCreate, map[string]any{
			"group_id":     group.IDParam(),
			"name":         name,
			"trigger_type": "project.after_create",
			"rules":        []map[string]any{{"type": "custom", "value": "package governance"}},
		}, harness.FailureForbidden)
		harness.Refused(s, actionPolicyStoreGroupUpdate, withParams(groupPolicy, map[string]any{"mode": "warn"}), harness.FailureForbidden)
		harness.Refused(s, actionPolicyStoreGroupDelete, groupPolicy, harness.FailureForbidden)
	})
}

// TestCompliancePolicy_ToolCallSnapshot_NamesItsFlagAndItsOptIn reads the AI
// agent tool call policies of a project on both sides of the two feature
// flags GitLab 19.7 serves them behind. With a flag off GitLab answers 404 and
// the refusal names it. With both on it answers 403, since the project's
// top-level group has not opted in to the experiment, which only the group's
// settings page does, so a snapshot is out of this suite's reach.
func TestCompliancePolicy_ToolCallSnapshot_NamesItsFlagAndItsOptIn(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.Tier(edition.Ultimate), harness.GitLabAtLeast(19, 7)), harness.Locks(harness.LockInstanceGlobal))
	project := fixture.NewProject(e, fixture.InGroup(fixture.NewGroup(e)))
	params := map[string]any{"project_id": project.IDParam()}

	if !fixture.ReadFeature(e, flagToolCallSnapshot).On() {
		text := harness.Refused(e.On(harness.SurfaceDynamic), actionPolicyStoreToolCallSnapshot, params, harness.FailureNotFound)
		assertMentions(e, "the snapshot refused with its flag off", text, flagToolCallSnapshot, flagPolicyStore)
	}

	enablePolicyStoreSetting(e)
	fixture.PinFeature(e, flagPolicyStore, true)
	fixture.PinFeature(e, flagToolCallSnapshot, true)
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		text := harness.Refused(e.On(surface), actionPolicyStoreToolCallSnapshot, params, harness.FailureForbidden)
		assertMentions(e, "the snapshot of a group that has not opted in", text, "opted in to the policy store experiment")
	})
}

// deleteOrganizationPolicy deletes a policy the scenario created, which the
// scenario deletes itself unless it failed first, so a policy already gone is
// not an error. client-go has no method for the route.
func deleteOrganizationPolicy(ctx context.Context, e *harness.Env, organizationID, policyID int64) error {
	route := fmt.Sprintf("organizations/%d/security/policy_store/%d", organizationID, policyID)
	req, err := e.Client().GL().NewRequest(http.MethodDelete, route, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return err
	}
	if _, err = e.Client().GL().Do(req, nil); err != nil && !fixture.IsStatus(err, http.StatusNotFound) {
		return err
	}
	return nil
}

// enablePolicyStoreSetting turns the instance's policy store setting on and
// puts back the value it had when the test ends. Neither client-go's Settings
// nor its UpdateSettingsOptions models the setting, so both requests are built
// here.
func enablePolicyStoreSetting(e *harness.Env) {
	e.T.Helper()
	client := e.Client()
	read, err := client.GL().NewRequest(http.MethodGet, "application/settings", nil, []gl.RequestOptionFunc{gl.WithContext(e.Ctx)})
	if err != nil {
		e.T.Fatalf("building the settings read: %v", err)
	}
	var settings map[string]any
	if _, err = client.GL().Do(read, &settings); err != nil {
		e.T.Fatalf("reading the application settings: %v", err)
	}
	before, _ := settings[policyStoreSetting].(bool)
	put := func(ctx context.Context, value bool) error {
		req, buildErr := client.GL().NewRequest(http.MethodPut, "application/settings", map[string]any{policyStoreSetting: value}, []gl.RequestOptionFunc{gl.WithContext(ctx)})
		if buildErr != nil {
			return buildErr
		}
		_, doErr := client.GL().Do(req, nil)
		return doErr
	}
	e.Defer("application setting "+policyStoreSetting, func(ctx context.Context) error { return put(ctx, before) })
	if err = put(e.Ctx, true); err != nil {
		e.T.Fatalf("turning %s on: %v", policyStoreSetting, err)
	}
}

// optInOrganization opts the organization in to the policy store experiment
// and out again when the test ends, which a fresh instance's organization
// starts as: GitLab exposes the opt-in only to its update mutation.
func optInOrganization(e *harness.Env, organizationID int64) {
	e.T.Helper()
	optIn := func(ctx context.Context, enabled bool) error {
		var answer struct {
			Data struct {
				OrganizationUpdate struct {
					Errors []string `json:"errors"`
				} `json:"organizationUpdate"`
			} `json:"data"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		variables := map[string]any{"id": "gid://gitlab/Organizations::Organization/" + strconv.FormatInt(organizationID, 10), "enabled": enabled}
		if _, err := e.Client().GL().GraphQL.Do(gl.GraphQLQuery{Query: organizationOptInDocument, Variables: variables}, &answer, gl.WithContext(ctx)); err != nil {
			return err
		}
		if len(answer.Errors) > 0 {
			return fmt.Errorf("organizationUpdate was refused: %+v", answer.Errors)
		}
		if len(answer.Data.OrganizationUpdate.Errors) > 0 {
			return fmt.Errorf("organizationUpdate answered errors: %v", answer.Data.OrganizationUpdate.Errors)
		}
		return nil
	}
	e.Defer("policy store opt-in of organization "+strconv.FormatInt(organizationID, 10), func(ctx context.Context) error { return optIn(ctx, false) })
	if err := optIn(e.Ctx, true); err != nil {
		e.T.Fatalf("opting organization %d in to the policy store: %v", organizationID, err)
	}
}
