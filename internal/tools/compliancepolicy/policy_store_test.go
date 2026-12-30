// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliancepolicy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes the policy store actions send, for group "team/sub" (escaped as
// one segment), organization 1 and policy 7.
const (
	triggersRoute         = "/api/v4/security/policy_store/triggers"
	actionsRoute          = "/api/v4/security/policy_store/actions"
	rulesRoute            = "/api/v4/security/policy_store/rules"
	groupStoreRoute       = "/api/v4/groups/team%2Fsub/security/policy_store"
	groupPolicyRoute      = "/api/v4/groups/team%2Fsub/security/policy_store/7"
	organizationStoreRoot = "/api/v4/organizations/1/security/policy_store"
	organizationPolicy    = "/api/v4/organizations/1/security/policy_store/7"
)

// groupPolicyAnswer is a policy as API::Entities::Govern::Policy renders a
// group's, with a custom rule whose value is Rego and an action with an
// object value, and a name a Markdown table would break on.
const groupPolicyAnswer = `{
	"id":7,"organization_id":1,"namespace_id":5,"name":"Block | settings","description":"keeps settings",
	"version":2,"trigger_type":"project.before_settings_update",
	"rules":[{"type":"custom","value":"package governance"},{"type":"calendar","value":{"days":["monday"]}}],
	"policy_rego":"package governance\n","actions":[{"type":"block"},{"type":"require_approval","value":{"approvals":2}}],
	"policy_scope":{"match_mode":"any","projects":{"including":[12]}},"scope_dimensions":["projects"],
	"scope_rego":"package gitlab.scope\n",
	"violation_details":[{"path":"project.settings.visibility","expected":"private"},{"path":"project.settings.squash_option"}],
	"mode":"enforce","lifecycle_state":"active",
	"created_at":"2026-08-07T13:56:32.985Z","updated_at":"2026-08-07T14:02:47.198Z"
}`

// organizationPolicyAnswer is an organization-wide policy: no group, no
// description, no compiled Rego, no structured scope and no violation details
// derived yet, each sent as null.
const organizationPolicyAnswer = `{
	"id":7,"organization_id":1,"namespace_id":null,"name":"Org wide","description":null,"version":1,
	"trigger_type":"deployment_requested","rules":[],"policy_rego":null,"actions":[],"policy_scope":null,
	"scope_dimensions":null,"violation_details":null,"scope_rego":"package gitlab.scope\n","mode":"warn","lifecycle_state":"disabled",
	"created_at":"2026-08-07T13:56:32.985Z","updated_at":"2026-08-07T13:56:32.985Z"
}`

// recordedRequest is what a mock saw of the one request it answered.
type recordedRequest struct {
	method string
	path   string
	query  url.Values
	body   map[string]json.RawMessage
}

// recordingClient answers every request with status and body and records the
// last one, its escaped path included.
func recordingClient(t *testing.T, status int, body string) (*gitlabclient.Client, *recordedRequest) {
	t.Helper()
	got := &recordedRequest{}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.method = r.Method
		got.path = r.URL.EscapedPath()
		got.query = r.URL.Query()
		raw, _ := io.ReadAll(r.Body)
		got.body = nil
		_ = json.Unmarshal(raw, &got.body)
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
	return client, got
}

// TestListCatalogs_SendTheirRouteAndDecodeEveryRow asserts that each catalog
// read sends a GET of its route with no query and keeps every row, a trigger
// with its kind.
func TestListCatalogs_SendTheirRouteAndDecodeEveryRow(t *testing.T) {
	t.Run("triggers", func(t *testing.T) {
		client, got := recordingClient(t, http.StatusOK, `[{"id":"project.after_create","name":"Project created","kind":"event"},{"id":"deployment_requested","name":"Deployment requested","kind":"gate"}]`)
		out, err := ListTriggers(t.Context(), client, TriggerListInput{})
		if err != nil {
			t.Fatalf("ListTriggers() error: %v", err)
		}
		assertSent(t, got, http.MethodGet, triggersRoute)
		want := []TriggerOutput{{ID: "project.after_create", Name: "Project created", Kind: "event"}, {ID: "deployment_requested", Name: "Deployment requested", Kind: "gate"}}
		if !slices.Equal(out.Triggers, want) {
			t.Errorf("Triggers = %+v, want %+v", out.Triggers, want)
		}
	})
	t.Run("actions", func(t *testing.T) {
		client, got := recordingClient(t, http.StatusOK, `[{"id":"block","name":"Block"},{"id":"set_setting","name":"Set project setting"}]`)
		out, err := ListActionKinds(t.Context(), client, ActionKindListInput{})
		if err != nil {
			t.Fatalf("ListActionKinds() error: %v", err)
		}
		assertSent(t, got, http.MethodGet, actionsRoute)
		want := []CatalogEntryOutput{{ID: "block", Name: "Block"}, {ID: "set_setting", Name: "Set project setting"}}
		if !slices.Equal(out.Actions, want) {
			t.Errorf("Actions = %+v, want %+v", out.Actions, want)
		}
	})
	t.Run("rules", func(t *testing.T) {
		client, got := recordingClient(t, http.StatusOK, `[{"id":"custom","name":"Custom"}]`)
		out, err := ListRuleKinds(t.Context(), client, RuleKindListInput{})
		if err != nil {
			t.Fatalf("ListRuleKinds() error: %v", err)
		}
		assertSent(t, got, http.MethodGet, rulesRoute)
		if !slices.Equal(out.Rules, []CatalogEntryOutput{{ID: "custom", Name: "Custom"}}) {
			t.Errorf("Rules = %+v, want the custom rule", out.Rules)
		}
	})
}

// TestListCatalogs_EmptyAnswer_IsAnEmptyList asserts that a catalog GitLab
// answers empty reaches the output as [] rather than null.
func TestListCatalogs_EmptyAnswer_IsAnEmptyList(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, `[]`)
	triggers, err := ListTriggers(t.Context(), client, TriggerListInput{})
	if err != nil || triggers.Triggers == nil {
		t.Errorf("ListTriggers() = %#v, %v, want an empty list", triggers.Triggers, err)
	}
	actions, err := ListActionKinds(t.Context(), client, ActionKindListInput{})
	if err != nil || actions.Actions == nil {
		t.Errorf("ListActionKinds() = %#v, %v, want an empty list", actions.Actions, err)
	}
	rules, err := ListRuleKinds(t.Context(), client, RuleKindListInput{})
	if err != nil || rules.Rules == nil {
		t.Errorf("ListRuleKinds() = %#v, %v, want an empty list", rules.Rules, err)
	}
}

// TestListGroupPolicies_SendsTheFiltersAndReadsTheNextPage asserts that the
// group listing escapes the group's path as one segment, sends the filters
// and the page the caller set and nothing else, and reads whether another
// page follows from X-Next-Page alone, GitLab sending no total.
func TestListGroupPolicies_SendsTheFiltersAndReadsTheNextPage(t *testing.T) {
	cases := []struct {
		name  string
		input GroupPolicyListInput
		want  url.Values
	}{
		{name: "nothing but the group", input: GroupPolicyListInput{GroupID: "team/sub"}, want: url.Values{}},
		{
			name:  "filters and page",
			input: GroupPolicyListInput{GroupID: "team/sub", TriggerType: "project.after_create", LifecycleState: "all", PaginationInput: toolutil.PaginationInput{Page: 2, PerPage: 50}},
			want:  url.Values{"trigger_type": {"project.after_create"}, "lifecycle_state": {"all"}, "page": {"2"}, "per_page": {"50"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			var gotQuery url.Values
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath, gotQuery = r.URL.EscapedPath(), r.URL.Query()
				testutil.RespondJSONWithPagination(w, http.StatusOK, "["+groupPolicyAnswer+"]",
					testutil.PaginationHeaders{Page: "2", PerPage: "50", NextPage: "3", PrevPage: "1"})
			}))
			out, err := ListGroupPolicies(t.Context(), client, tc.input)
			if err != nil {
				t.Fatalf("ListGroupPolicies() error: %v", err)
			}
			if gotPath != groupStoreRoute {
				t.Errorf("path = %s, want %s", gotPath, groupStoreRoute)
			}
			assertExactQuery(t, gotQuery, tc.want)
			if len(out.Policies) != 1 || out.Policies[0].ID != 7 {
				t.Fatalf("Policies = %+v, want policy 7", out.Policies)
			}
			if !out.Pagination.HasMore || out.Pagination.NextPage != 3 || out.Pagination.TotalItems != 0 {
				t.Errorf("Pagination = %+v, want a next page 3 and no total", out.Pagination)
			}
		})
	}
}

// TestListOrganizationPolicies_SendsEveryNamespaceID asserts that the
// organization listing sends namespace_ids as the array GitLab declares, one
// namespace_ids[] per ID, beside the other filters.
func TestListOrganizationPolicies_SendsEveryNamespaceID(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, "["+organizationPolicyAnswer+"]")
	out, err := ListOrganizationPolicies(t.Context(), client, OrganizationPolicyListInput{
		OrganizationID: 1, NamespaceIDs: []int64{5, 9}, TriggerType: "deployment_requested", LifecycleState: "disabled",
	})
	if err != nil {
		t.Fatalf("ListOrganizationPolicies() error: %v", err)
	}
	assertSent(t, got, http.MethodGet, organizationStoreRoot)
	assertExactQuery(t, got.query, url.Values{"namespace_ids[]": {"5", "9"}, "trigger_type": {"deployment_requested"}, "lifecycle_state": {"disabled"}})
	if len(out.Policies) != 1 || out.Policies[0].NamespaceID != nil {
		t.Errorf("Policies = %+v, want the organization-wide policy", out.Policies)
	}
}

// TestListOrganizationPolicies_SendsThePage asserts that the organization
// listing sends the page and its size when the caller names them, as the
// group listing does, and reads the next page from X-Next-Page.
func TestListOrganizationPolicies_SendsThePage(t *testing.T) {
	var got url.Values
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		testutil.RespondJSONWithPagination(w, http.StatusOK, "["+organizationPolicyAnswer+"]",
			testutil.PaginationHeaders{Page: "3", PerPage: "25", NextPage: "4", PrevPage: "2"})
	}))
	out, err := ListOrganizationPolicies(t.Context(), client, OrganizationPolicyListInput{
		OrganizationID: 1, Page: 3, PerPage: 25,
	})
	if err != nil {
		t.Fatalf("ListOrganizationPolicies() error: %v", err)
	}
	assertExactQuery(t, got, url.Values{"page": {"3"}, "per_page": {"25"}})
	if !out.Pagination.HasMore || out.Pagination.NextPage != 4 {
		t.Errorf("Pagination = %+v, want a next page 4", out.Pagination)
	}
}

// TestListPolicies_PageToken_FollowsTheNextPageOfGitLab197 asserts that both
// listings page the way GitLab 19.7 does: the token of X-Next-Page-Token is
// published as next_page_token, even one of digits alone that X-Next-Page
// repeats and would read as a page number, and passed back it is the only
// position the request carries, since 19.7 answers 400 to page.
func TestListPolicies_PageToken_FollowsTheNextPageOfGitLab197(t *testing.T) {
	calls := map[string]func(context.Context, *gitlabclient.Client, PolicyPageInput) (PolicyListOutput, error){
		"group": func(ctx context.Context, c *gitlabclient.Client, page PolicyPageInput) (PolicyListOutput, error) {
			return ListGroupPolicies(ctx, c, GroupPolicyListInput{GroupID: "team/sub", PolicyPageInput: page})
		},
		"organization": func(ctx context.Context, c *gitlabclient.Client, page PolicyPageInput) (PolicyListOutput, error) {
			return ListOrganizationPolicies(ctx, c, OrganizationPolicyListInput{OrganizationID: 1, PolicyPageInput: page})
		},
	}
	for name, list := range calls {
		t.Run(name, func(t *testing.T) {
			var got url.Values
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.URL.Query()
				w.Header().Set("X-Per-Page", "1")
				if !got.Has("page_token") {
					w.Header().Set("X-Next-Page-Token", "41")
					w.Header().Set("X-Next-Page", "41")
				}
				testutil.RespondJSON(w, http.StatusOK, "["+groupPolicyAnswer+"]")
			}))
			first, err := list(t.Context(), client, PolicyPageInput{PerPage: 1})
			if err != nil {
				t.Fatalf("first page error: %v", err)
			}
			assertExactQuery(t, got, url.Values{"per_page": {"1"}})
			if want := (toolutil.PaginationOutput{PerPage: 1, HasMore: true, NextPageToken: "41"}); first.Pagination != want {
				t.Fatalf("Pagination = %+v, want %+v", first.Pagination, want)
			}
			last, err := list(t.Context(), client, PolicyPageInput{PerPage: 1, PageToken: first.Pagination.NextPageToken})
			if err != nil {
				t.Fatalf("second page error: %v", err)
			}
			assertExactQuery(t, got, url.Values{"per_page": {"1"}, "page_token": {"41"}})
			if want := (toolutil.PaginationOutput{PerPage: 1}); last.Pagination != want {
				t.Errorf("Pagination of the last page = %+v, want %+v", last.Pagination, want)
			}
		})
	}
}

// TestListPolicies_PageRefused_SaysHowToPage asserts that the 400 GitLab 19.7
// answers page with names page_token, and not the limits of a policy a
// listing never sent.
func TestListPolicies_PageRefused_SaysHowToPage(t *testing.T) {
	client, _ := recordingClient(t, http.StatusBadRequest, `{"message":"400 Bad request - page is not supported, use page_token"}`)
	_, err := ListGroupPolicies(t.Context(), client, GroupPolicyListInput{GroupID: "team/sub", Page: 2})
	if err == nil || !strings.Contains(err.Error(), hintPolicyStoreListing) || strings.Contains(err.Error(), hintPolicyStoreInvalid) {
		t.Errorf("error = %v, want the hint of a refused listing alone", err)
	}
}

// TestGetPolicy_DecodesEveryAttribute asserts that a group policy and an
// organization policy are read from their own routes and that every attribute
// of the entity reaches the output: times in RFC 3339, rule values of both
// shapes, and each null left empty with the entry lists never nil.
func TestGetPolicy_DecodesEveryAttribute(t *testing.T) {
	t.Run("group", func(t *testing.T) {
		client, got := recordingClient(t, http.StatusOK, groupPolicyAnswer)
		out, err := GetGroupPolicy(t.Context(), client, GroupPolicyGetInput{GroupID: "team/sub", PolicyID: 7})
		if err != nil {
			t.Fatalf("GetGroupPolicy() error: %v", err)
		}
		assertSent(t, got, http.MethodGet, groupPolicyRoute)
		assertGroupPolicyScalars(t, out)
		assertGroupPolicyEntries(t, out)
	})
	t.Run("organization", func(t *testing.T) {
		client, got := recordingClient(t, http.StatusOK, organizationPolicyAnswer)
		out, err := GetOrganizationPolicy(t.Context(), client, OrganizationPolicyGetInput{OrganizationID: 1, PolicyID: 7})
		if err != nil {
			t.Fatalf("GetOrganizationPolicy() error: %v", err)
		}
		assertSent(t, got, http.MethodGet, organizationPolicy)
		if out.NamespaceID != nil || out.Description != "" || out.PolicyRego != "" || out.PolicyScope != nil ||
			out.ScopeDimensions != nil || out.ViolationDetails != nil || out.Rules == nil || out.Actions == nil || out.LifecycleState != "disabled" {
			t.Errorf("policy = %+v, want the nulls empty and the entry lists []", out)
		}
	})
}

// assertGroupPolicyScalars holds a decoded groupPolicyAnswer to every
// attribute it carries beside its entries, the times in RFC 3339.
func assertGroupPolicyScalars(t *testing.T, out PolicyOutput) {
	t.Helper()
	want := PolicyOutput{
		ID: 7, OrganizationID: 1, Name: "Block | settings", Description: "keeps settings", Version: 2,
		TriggerType: "project.before_settings_update", PolicyRego: "package governance\n",
		ScopeRego: "package gitlab.scope\n", Mode: "enforce", LifecycleState: "active",
		CreatedAt: "2026-08-07T13:56:32Z", UpdatedAt: "2026-08-07T14:02:47Z",
	}
	scalars := out
	scalars.NamespaceID, scalars.Rules, scalars.Actions, scalars.PolicyScope, scalars.ScopeDimensions = nil, nil, nil, nil, nil
	scalars.ViolationDetails = nil
	if !reflect.DeepEqual(scalars, want) {
		t.Errorf("policy = %+v, want %+v", scalars, want)
	}
	if out.NamespaceID == nil || *out.NamespaceID != 5 {
		t.Errorf("NamespaceID = %v, want group 5", out.NamespaceID)
	}
	if !slices.Equal(out.ScopeDimensions, []string{"projects"}) || out.PolicyScope["match_mode"] != "any" {
		t.Errorf("scope = %v and %v, want the projects dimension and match_mode any", out.ScopeDimensions, out.PolicyScope)
	}
}

// assertGroupPolicyEntries holds a decoded groupPolicyAnswer's rules and
// actions to what it carries: a value of either shape, and none at all.
func assertGroupPolicyEntries(t *testing.T, out PolicyOutput) {
	t.Helper()
	wantRules := []PolicyEntryOutput{
		{Type: "custom", Value: "package governance"},
		{Type: "calendar", Value: map[string]any{"days": []any{"monday"}}},
	}
	if !reflect.DeepEqual(out.Rules, wantRules) {
		t.Errorf("Rules = %#v, want %#v", out.Rules, wantRules)
	}
	wantActions := []PolicyEntryOutput{
		{Type: "block"},
		{Type: "require_approval", Value: map[string]any{"approvals": float64(2)}},
	}
	if !reflect.DeepEqual(out.Actions, wantActions) {
		t.Errorf("Actions = %#v, want %#v", out.Actions, wantActions)
	}
	wantDetails := []ViolationDetailOutput{
		{Path: "project.settings.visibility", Expected: "private"}, {Path: "project.settings.squash_option"},
	}
	if !reflect.DeepEqual(out.ViolationDetails, wantDetails) {
		t.Errorf("ViolationDetails = %#v, want %#v", out.ViolationDetails, wantDetails)
	}
}

// TestCreatePolicy_SendsTheDocumentedBody asserts that a create posts the
// policy as JSON to its scope's route: a custom rule's Rego as a string, a
// calendar rule's and an action's value as objects, and nothing the caller
// left out.
func TestCreatePolicy_SendsTheDocumentedBody(t *testing.T) {
	fields := PolicyCreateFields{
		Name: "Block", TriggerType: "project.after_create", Mode: "audit",
		Rules: []RuleInput{
			{Type: "custom", Value: "package governance"},
			{Type: "calendar", Value: map[string]any{"days": []any{"monday"}}},
		},
		Actions:     []ActionInput{{Type: "block"}, {Type: "require_approval", Value: map[string]any{"approvals": 2}}},
		PolicyScope: map[string]any{"match_mode": "all"},
	}
	cases := []struct {
		name  string
		route string
		call  func(context.Context, *gitlabclient.Client) (PolicyOutput, error)
	}{
		{name: "group", route: groupStoreRoute, call: func(ctx context.Context, c *gitlabclient.Client) (PolicyOutput, error) {
			return CreateGroupPolicy(ctx, c, GroupPolicyCreateInput{GroupID: "team/sub", PolicyCreateFields: fields})
		}},
		{name: "organization", route: organizationStoreRoot, call: func(ctx context.Context, c *gitlabclient.Client) (PolicyOutput, error) {
			return CreateOrganizationPolicy(ctx, c, OrganizationPolicyCreateInput{OrganizationID: 1, PolicyCreateFields: fields})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, got := recordingClient(t, http.StatusCreated, groupPolicyAnswer)
			out, err := tc.call(t.Context(), client)
			if err != nil {
				t.Fatalf("create error: %v", err)
			}
			assertSent(t, got, http.MethodPost, tc.route)
			want := map[string]string{
				"name":         `"Block"`,
				"trigger_type": `"project.after_create"`,
				"mode":         `"audit"`,
				"rules":        `[{"type":"custom","value":"package governance"},{"type":"calendar","value":{"days":["monday"]}}]`,
				"actions":      `[{"type":"block"},{"type":"require_approval","value":{"approvals":2}}]`,
				"policy_scope": `{"match_mode":"all"}`,
			}
			assertBody(t, got.body, want)
			if out.ID != 7 {
				t.Errorf("output = %+v, want the policy GitLab answered", out)
			}
		})
	}
}

// TestCreatePolicy_EveryField_ReachesTheBody asserts that a create sends every
// field PolicyCreateFields offers under the name GitLab declares on POST
// .../security/policy_store, in a group and in an organization. GitLab refuses
// policy_scope beside a non-empty scope_rego, so each scope form is sent by a
// call of its own.
func TestCreatePolicy_EveryField_ReachesTheBody(t *testing.T) {
	base := PolicyCreateFields{
		Name: "Block", TriggerType: "project.after_create", Description: "keeps settings",
		Mode: "enforce", LifecycleState: "disabled",
		Rules:   []RuleInput{{Type: "custom", Value: "package governance"}},
		Actions: []ActionInput{{Type: "require_approval", Value: map[string]any{"approvals": 2}}},
	}
	wantBase := map[string]string{
		"name": `"Block"`, "trigger_type": `"project.after_create"`, "description": `"keeps settings"`,
		"mode": `"enforce"`, "lifecycle_state": `"disabled"`,
		"rules":   `[{"type":"custom","value":"package governance"}]`,
		"actions": `[{"type":"require_approval","value":{"approvals":2}}]`,
	}
	scopes := []struct {
		name   string
		set    func(*PolicyCreateFields)
		member string
		value  string
	}{
		{name: "policy_scope", set: func(f *PolicyCreateFields) { f.PolicyScope = map[string]any{"match_mode": "any"} }, member: "policy_scope", value: `{"match_mode":"any"}`},
		{name: "scope_rego", set: func(f *PolicyCreateFields) { f.ScopeRego = "package gitlab.scope" }, member: "scope_rego", value: `"package gitlab.scope"`},
	}
	for _, scope := range scopes {
		fields := base
		scope.set(&fields)
		want := map[string]string{scope.member: scope.value}
		maps.Copy(want, wantBase)
		t.Run("group/"+scope.name, func(t *testing.T) {
			client, got := recordingClient(t, http.StatusCreated, groupPolicyAnswer)
			if _, err := CreateGroupPolicy(t.Context(), client, GroupPolicyCreateInput{GroupID: "team/sub", PolicyCreateFields: fields}); err != nil {
				t.Fatalf("CreateGroupPolicy() error: %v", err)
			}
			assertSent(t, got, http.MethodPost, groupStoreRoute)
			assertBody(t, got.body, want)
		})
		t.Run("organization/"+scope.name, func(t *testing.T) {
			client, got := recordingClient(t, http.StatusCreated, organizationPolicyAnswer)
			if _, err := CreateOrganizationPolicy(t.Context(), client, OrganizationPolicyCreateInput{OrganizationID: 1, PolicyCreateFields: fields}); err != nil {
				t.Fatalf("CreateOrganizationPolicy() error: %v", err)
			}
			assertSent(t, got, http.MethodPost, organizationStoreRoot)
			assertBody(t, got.body, want)
		})
	}
}

// TestUpdatePolicy_EveryField_ReachesTheBody asserts that an update sends
// every field PolicyUpdateFields offers under the name GitLab declares on
// PATCH .../security/policy_store/:policy_id, in a group and in an
// organization: an empty scope_rego beside policy_scope is the documented way
// to retire an authored program, so all nine travel in one call.
func TestUpdatePolicy_EveryField_ReachesTheBody(t *testing.T) {
	name, description, trigger := "Renamed", "now audited", "project.after_transfer"
	mode, state, rego := "audit", "active", ""
	rules := []RuleInput{{Type: "calendar", Value: map[string]any{"days": []any{"friday"}}}}
	actions := []ActionInput{{Type: "require_approval", Value: map[string]any{"approvals": 2}}}
	scope := map[string]any{"match_mode": "all"}
	fields := PolicyUpdateFields{
		Name: &name, Description: &description, TriggerType: &trigger, Rules: &rules, Actions: &actions,
		Mode: &mode, LifecycleState: &state, PolicyScope: &scope, ScopeRego: &rego,
	}
	want := map[string]string{
		"name": `"Renamed"`, "description": `"now audited"`, "trigger_type": `"project.after_transfer"`,
		"rules":   `[{"type":"calendar","value":{"days":["friday"]}}]`,
		"actions": `[{"type":"require_approval","value":{"approvals":2}}]`,
		"mode":    `"audit"`, "lifecycle_state": `"active"`, "policy_scope": `{"match_mode":"all"}`, "scope_rego": `""`,
	}
	t.Run("group", func(t *testing.T) {
		client, got := recordingClient(t, http.StatusOK, groupPolicyAnswer)
		if _, err := UpdateGroupPolicy(t.Context(), client, GroupPolicyUpdateInput{GroupID: "team/sub", PolicyID: 7, PolicyUpdateFields: fields}); err != nil {
			t.Fatalf("UpdateGroupPolicy() error: %v", err)
		}
		assertSent(t, got, http.MethodPatch, groupPolicyRoute)
		assertBody(t, got.body, want)
	})
	t.Run("organization", func(t *testing.T) {
		client, got := recordingClient(t, http.StatusOK, organizationPolicyAnswer)
		if _, err := UpdateOrganizationPolicy(t.Context(), client, OrganizationPolicyUpdateInput{OrganizationID: 1, PolicyID: 7, PolicyUpdateFields: fields}); err != nil {
			t.Fatalf("UpdateOrganizationPolicy() error: %v", err)
		}
		assertSent(t, got, http.MethodPatch, organizationPolicy)
		assertBody(t, got.body, want)
	})
}

// TestUpdatePolicy_SendsOnlyWhatTheCallerNamed asserts that an update
// patches its scope's route with exactly the fields the caller sent, a field
// sent empty kept empty so GitLab can clear it, and an empty list of actions
// sent as [] rather than dropped.
func TestUpdatePolicy_SendsOnlyWhatTheCallerNamed(t *testing.T) {
	empty := ""
	disabled := "disabled"
	noActions := []ActionInput{}
	fields := PolicyUpdateFields{Description: &empty, LifecycleState: &disabled, Actions: &noActions}
	cases := []struct {
		name  string
		route string
		call  func(context.Context, *gitlabclient.Client) (PolicyOutput, error)
	}{
		{name: "group", route: groupPolicyRoute, call: func(ctx context.Context, c *gitlabclient.Client) (PolicyOutput, error) {
			return UpdateGroupPolicy(ctx, c, GroupPolicyUpdateInput{GroupID: "team/sub", PolicyID: 7, PolicyUpdateFields: fields})
		}},
		{name: "organization", route: organizationPolicy, call: func(ctx context.Context, c *gitlabclient.Client) (PolicyOutput, error) {
			return UpdateOrganizationPolicy(ctx, c, OrganizationPolicyUpdateInput{OrganizationID: 1, PolicyID: 7, PolicyUpdateFields: fields})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, got := recordingClient(t, http.StatusOK, groupPolicyAnswer)
			if _, err := tc.call(t.Context(), client); err != nil {
				t.Fatalf("update error: %v", err)
			}
			assertSent(t, got, http.MethodPatch, tc.route)
			assertBody(t, got.body, map[string]string{"description": `""`, "lifecycle_state": `"disabled"`, "actions": `[]`})
		})
	}
}

// TestUpdatePolicy_EachFieldAlone_IsAChange asserts that every field on its
// own is something to change: an update naming that one is sent, and sends
// nothing else.
func TestUpdatePolicy_EachFieldAlone_IsAChange(t *testing.T) {
	cases := []struct {
		name   string
		fields PolicyUpdateFields
		want   string
	}{
		{name: "name", fields: PolicyUpdateFields{Name: new("x")}, want: `"x"`},
		{name: "description", fields: PolicyUpdateFields{Description: new("x")}, want: `"x"`},
		{name: "trigger_type", fields: PolicyUpdateFields{TriggerType: new("x")}, want: `"x"`},
		{name: "rules", fields: PolicyUpdateFields{Rules: &[]RuleInput{}}, want: `[]`},
		{name: "actions", fields: PolicyUpdateFields{Actions: &[]ActionInput{}}, want: `[]`},
		{name: "mode", fields: PolicyUpdateFields{Mode: new("x")}, want: `"x"`},
		{name: "lifecycle_state", fields: PolicyUpdateFields{LifecycleState: new("x")}, want: `"x"`},
		{name: "policy_scope", fields: PolicyUpdateFields{PolicyScope: &map[string]any{"match_mode": "any"}}, want: `{"match_mode":"any"}`},
		{name: "scope_rego", fields: PolicyUpdateFields{ScopeRego: new("x")}, want: `"x"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, got := recordingClient(t, http.StatusOK, groupPolicyAnswer)
			if _, err := UpdateGroupPolicy(t.Context(), client, GroupPolicyUpdateInput{GroupID: "team/sub", PolicyID: 7, PolicyUpdateFields: tc.fields}); err != nil {
				t.Fatalf("UpdateGroupPolicy() error: %v", err)
			}
			assertBody(t, got.body, map[string]string{tc.name: tc.want})
		})
	}
}

// TestGetPolicy_NullTexts_AreEmpty asserts that a policy GitLab answers with
// no description and neither Rego program publishes each as empty.
func TestGetPolicy_NullTexts_AreEmpty(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, `{"id":7,"organization_id":1,"name":"Block","description":null,"policy_rego":null,"scope_rego":null}`)
	out, err := GetGroupPolicy(t.Context(), client, GroupPolicyGetInput{GroupID: "team/sub", PolicyID: 7})
	if err != nil {
		t.Fatalf("GetGroupPolicy() error: %v", err)
	}
	if out.ID != 7 || out.Name != "Block" || out.Description != "" || out.PolicyRego != "" || out.ScopeRego != "" {
		t.Errorf("GetGroupPolicy() = %+v, want policy 7 with its three texts empty", out)
	}
}

// TestDeletePolicy_SendsTheDeleteOfItsScope asserts that each delete sends
// DELETE of its scope's policy route and takes GitLab's 204 as success.
func TestDeletePolicy_SendsTheDeleteOfItsScope(t *testing.T) {
	t.Run("group", func(t *testing.T) {
		client, got := recordingClient(t, http.StatusNoContent, "")
		if err := DeleteGroupPolicy(t.Context(), client, GroupPolicyDeleteInput{GroupID: "team/sub", PolicyID: 7}); err != nil {
			t.Fatalf("DeleteGroupPolicy() error: %v", err)
		}
		assertSent(t, got, http.MethodDelete, groupPolicyRoute)
	})
	t.Run("organization", func(t *testing.T) {
		client, got := recordingClient(t, http.StatusNoContent, "")
		if err := DeleteOrganizationPolicy(t.Context(), client, OrganizationPolicyDeleteInput{OrganizationID: 1, PolicyID: 7}); err != nil {
			t.Fatalf("DeleteOrganizationPolicy() error: %v", err)
		}
		assertSent(t, got, http.MethodDelete, organizationPolicy)
	})
}

// TestPolicyStore_RefusedBeforeAnyRequest asserts that a call missing what
// GitLab requires, or one GitLab would refuse for its shape, is refused with
// words naming the parameter and that nothing reaches GitLab, which the
// forbidding mock checks.
func TestPolicyStore_RefusedBeforeAnyRequest(t *testing.T) {
	rules := []RuleInput{{Type: "custom", Value: "package governance"}}
	valid := PolicyCreateFields{Name: "Block", TriggerType: "project.after_create", Rules: rules}
	name := "renamed"
	rego := "package x"
	emptyRego := ""
	untyped := []RuleInput{{Value: "package x"}}
	cases := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
		want string
	}{
		{name: "group list without a group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListGroupPolicies(ctx, c, GroupPolicyListInput{})
			return err
		}},
		{name: "organization list without an organization", want: "organization_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListOrganizationPolicies(ctx, c, OrganizationPolicyListInput{})
			return err
		}},
		{name: "group get without a group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetGroupPolicy(ctx, c, GroupPolicyGetInput{PolicyID: 7})
			return err
		}},
		{name: "group get without a policy", want: "policy_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetGroupPolicy(ctx, c, GroupPolicyGetInput{GroupID: "team/sub"})
			return err
		}},
		{name: "organization get without an organization", want: "organization_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetOrganizationPolicy(ctx, c, OrganizationPolicyGetInput{PolicyID: 7})
			return err
		}},
		{name: "organization get without a policy", want: "policy_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetOrganizationPolicy(ctx, c, OrganizationPolicyGetInput{OrganizationID: 1})
			return err
		}},
		{name: "group create without a group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateGroupPolicy(ctx, c, GroupPolicyCreateInput{PolicyCreateFields: valid})
			return err
		}},
		{name: "organization create without an organization", want: "organization_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateOrganizationPolicy(ctx, c, OrganizationPolicyCreateInput{PolicyCreateFields: valid})
			return err
		}},
		{name: "create without a name", want: "name", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateOrganizationPolicy(ctx, c, OrganizationPolicyCreateInput{OrganizationID: 1, TriggerType: "x", Rules: rules})
			return err
		}},
		{name: "create without a trigger", want: "trigger_type", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateGroupPolicy(ctx, c, GroupPolicyCreateInput{GroupID: "team/sub", Name: "x", Rules: rules})
			return err
		}},
		{name: "create without a rule", want: errPolicyCreateNeedsRules, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateGroupPolicy(ctx, c, GroupPolicyCreateInput{GroupID: "team/sub", Name: "x", TriggerType: "y"})
			return err
		}},
		{name: "create with an untyped rule", want: errPolicyEntryNeedsType, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateGroupPolicy(ctx, c, GroupPolicyCreateInput{GroupID: "team/sub", Name: "x", TriggerType: "y", Rules: untyped})
			return err
		}},
		{name: "create with an untyped action", want: errPolicyEntryNeedsType, call: func(ctx context.Context, c *gitlabclient.Client) error {
			fields := valid
			fields.Actions = []ActionInput{{}}
			_, err := CreateGroupPolicy(ctx, c, GroupPolicyCreateInput{GroupID: "team/sub", PolicyCreateFields: fields})
			return err
		}},
		{name: "create with both scope forms", want: errPolicyScopeAndRegoExclusive, call: func(ctx context.Context, c *gitlabclient.Client) error {
			fields := valid
			fields.PolicyScope, fields.ScopeRego = map[string]any{"match_mode": "all"}, rego
			_, err := CreateGroupPolicy(ctx, c, GroupPolicyCreateInput{GroupID: "team/sub", PolicyCreateFields: fields})
			return err
		}},
		{name: "group update naming nothing", want: errPolicyUpdateNamesNothing, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateGroupPolicy(ctx, c, GroupPolicyUpdateInput{GroupID: "team/sub", PolicyID: 7})
			return err
		}},
		{name: "organization update naming nothing", want: errPolicyUpdateNamesNothing, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateOrganizationPolicy(ctx, c, OrganizationPolicyUpdateInput{OrganizationID: 1, PolicyID: 7})
			return err
		}},
		{name: "update without a policy", want: "policy_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateOrganizationPolicy(ctx, c, OrganizationPolicyUpdateInput{OrganizationID: 1, Name: &name})
			return err
		}},
		{name: "group update without a policy", want: "policy_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateGroupPolicy(ctx, c, GroupPolicyUpdateInput{GroupID: "team/sub", Name: &name})
			return err
		}},
		{name: "update with an untyped rule", want: errPolicyEntryNeedsType, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateGroupPolicy(ctx, c, GroupPolicyUpdateInput{GroupID: "team/sub", PolicyID: 7, Rules: &untyped})
			return err
		}},
		{name: "update with both scope forms", want: errPolicyScopeAndRegoExclusive, call: func(ctx context.Context, c *gitlabclient.Client) error {
			scope := map[string]any{"match_mode": "any"}
			_, err := UpdateGroupPolicy(ctx, c, GroupPolicyUpdateInput{GroupID: "team/sub", PolicyID: 7, PolicyScope: &scope, ScopeRego: &rego})
			return err
		}},
		{name: "group delete without a policy", want: "policy_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteGroupPolicy(ctx, c, GroupPolicyDeleteInput{GroupID: "team/sub"})
		}},
		{name: "organization delete without an organization", want: "organization_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteOrganizationPolicy(ctx, c, OrganizationPolicyDeleteInput{PolicyID: 7})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			err := tc.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
		})
	}
	t.Run("an empty scope_rego beside policy_scope recompiles and is sent", func(t *testing.T) {
		scope := map[string]any{"match_mode": "any"}
		client, got := recordingClient(t, http.StatusOK, groupPolicyAnswer)
		_, err := UpdateGroupPolicy(t.Context(), client, GroupPolicyUpdateInput{GroupID: "team/sub", PolicyID: 7, PolicyScope: &scope, ScopeRego: &emptyRego})
		if err != nil {
			t.Fatalf("UpdateGroupPolicy() error: %v", err)
		}
		assertBody(t, got.body, map[string]string{"policy_scope": `{"match_mode":"any"}`, "scope_rego": `""`})
	})
}

// TestPolicyStore_CanceledContext_SendsNothing asserts that every helper
// returns the cancellation of a context that has already ended without
// sending a request.
func TestPolicyStore_CanceledContext_SendsNothing(t *testing.T) {
	name := "x"
	calls := map[string]func(context.Context, *gitlabclient.Client) error{
		"catalog": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListTriggers(ctx, c, TriggerListInput{})
			return err
		},
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListGroupPolicies(ctx, c, GroupPolicyListInput{GroupID: "team/sub"})
			return err
		},
		"get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetOrganizationPolicy(ctx, c, OrganizationPolicyGetInput{OrganizationID: 1, PolicyID: 7})
			return err
		},
		"create": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateGroupPolicy(ctx, c, GroupPolicyCreateInput{GroupID: "team/sub", Name: "x", TriggerType: "y", Rules: []RuleInput{{Type: "custom"}}})
			return err
		},
		"update": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateGroupPolicy(ctx, c, GroupPolicyUpdateInput{GroupID: "team/sub", PolicyID: 7, Name: &name})
			return err
		},
		"delete": func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteGroupPolicy(ctx, c, GroupPolicyDeleteInput{GroupID: "team/sub", PolicyID: 7})
		},
	}
	for label, call := range calls {
		t.Run(label, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := call(testutil.CancelledCtx(t), client); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestPolicyStore_RequestThatCannotBeBuilt_ReturnsTheError asserts that every
// helper returns the failure that refuses its request before it is sent.
func TestPolicyStore_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	name := "x"
	tests := []struct {
		name         string
		method, path string
		call         func(context.Context, *gitlabclient.Client) error
	}{
		{name: "catalog", method: http.MethodGet, path: triggersRoute, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListTriggers(ctx, c, TriggerListInput{})
			return err
		}},
		{name: "list", method: http.MethodGet, path: groupStoreRoute, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListGroupPolicies(ctx, c, GroupPolicyListInput{GroupID: "team/sub"})
			return err
		}},
		{name: "get", method: http.MethodGet, path: groupStoreRoute + "/7", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetGroupPolicy(ctx, c, GroupPolicyGetInput{GroupID: "team/sub", PolicyID: 7})
			return err
		}},
		{name: "create", method: http.MethodPost, path: groupStoreRoute, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateGroupPolicy(ctx, c, GroupPolicyCreateInput{GroupID: "team/sub", Name: "x", TriggerType: "y", Rules: []RuleInput{{Type: "custom"}}})
			return err
		}},
		{name: "update", method: http.MethodPatch, path: groupStoreRoute + "/7", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateGroupPolicy(ctx, c, GroupPolicyUpdateInput{GroupID: "team/sub", PolicyID: 7, Name: &name})
			return err
		}},
		{name: "delete", method: http.MethodDelete, path: groupStoreRoute + "/7", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteGroupPolicy(ctx, c, GroupPolicyDeleteInput{GroupID: "team/sub", PolicyID: 7})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			refused.AssertOnly(t, tt.call(t.Context(), client), tt.method, tt.path)
		})
	}
}

// TestPolicyStore_PassesTheCallersContext asserts that every request the
// helpers build carries the caller's context: the mock cancels it on
// arrival, so only a request that carried it returns the cancellation.
func TestPolicyStore_PassesTheCallersContext(t *testing.T) {
	name := "x"
	calls := map[string]func(context.Context, *gitlabclient.Client) error{
		"catalog": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListRuleKinds(ctx, c, RuleKindListInput{})
			return err
		},
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListOrganizationPolicies(ctx, c, OrganizationPolicyListInput{OrganizationID: 1})
			return err
		},
		"get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetGroupPolicy(ctx, c, GroupPolicyGetInput{GroupID: "team/sub", PolicyID: 7})
			return err
		},
		"create": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateOrganizationPolicy(ctx, c, OrganizationPolicyCreateInput{OrganizationID: 1, Name: "x", TriggerType: "y", Rules: []RuleInput{{Type: "custom"}}})
			return err
		},
		"update": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateOrganizationPolicy(ctx, c, OrganizationPolicyUpdateInput{OrganizationID: 1, PolicyID: 7, Name: &name})
			return err
		},
		"delete": func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteOrganizationPolicy(ctx, c, OrganizationPolicyDeleteInput{OrganizationID: 1, PolicyID: 7})
		},
	}
	for label, call := range calls {
		t.Run(label, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestPolicyStoreError_EachRefusalCarriesItsHint asserts that a refusal opens
// by naming the operation and carries the hint for its cause, and no other:
// the experiment's switches for a 404, what the store requires for a
// permission refusal, the documented limits for a 400, the default
// organization for GitLab.com's 422 to an organization policy, and GitLab's
// own words for anything else.
func TestPolicyStoreError_EachRefusalCarriesItsHint(t *testing.T) {
	hints := []string{hintPolicyStoreNotFound, hintPolicyStoreRefused, hintPolicyStoreInvalid, hintPolicyStoreDefault}
	fields := PolicyCreateFields{Name: "x", TriggerType: "y", Rules: []RuleInput{{Type: "custom"}}}
	cases := []struct {
		name   string
		status int
		body   string
		op     string
		call   func(context.Context, *gitlabclient.Client) error
		want   string
	}{
		{
			name: "experiment off", status: http.StatusNotFound, body: `{"message":"404 Not Found"}`, op: opListPolicyTriggers, want: hintPolicyStoreNotFound,
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := ListTriggers(ctx, c, TriggerListInput{})
				return err
			},
		},
		{
			name: "actions while the experiment is off", status: http.StatusNotFound, body: `{"message":"404 Not Found"}`, op: opListPolicyActions, want: hintPolicyStoreNotFound,
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := ListActionKinds(ctx, c, ActionKindListInput{})
				return err
			},
		},
		{
			name: "rules while the experiment is off", status: http.StatusNotFound, body: `{"message":"404 Not Found"}`, op: opListPolicyRules, want: hintPolicyStoreNotFound,
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := ListRuleKinds(ctx, c, RuleKindListInput{})
				return err
			},
		},
		{
			name: "not opted in", status: http.StatusForbidden, body: `{"message":"403 Forbidden - Group has not opted in"}`, op: opListGroupPolicies, want: hintPolicyStoreRefused,
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := ListGroupPolicies(ctx, c, GroupPolicyListInput{GroupID: "team/sub"})
				return err
			},
		},
		{
			name: "invalid policy", status: http.StatusBadRequest, body: `{"message":"rules[0] is blank"}`, op: opCreateGroupPolicy, want: hintPolicyStoreInvalid,
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := CreateGroupPolicy(ctx, c, GroupPolicyCreateInput{GroupID: "team/sub", PolicyCreateFields: fields})
				return err
			},
		},
		{
			name: "default organization", status: http.StatusUnprocessableEntity, body: `{"message":"default organization"}`, op: opCreateOrganizationPolicy, want: hintPolicyStoreDefault,
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := CreateOrganizationPolicy(ctx, c, OrganizationPolicyCreateInput{OrganizationID: 1, PolicyCreateFields: fields})
				return err
			},
		},
		{
			name: "a group's 422", status: http.StatusUnprocessableEntity, body: `{"message":"unprocessable"}`, op: opCreateGroupPolicy, want: "unprocessable",
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := CreateGroupPolicy(ctx, c, GroupPolicyCreateInput{GroupID: "team/sub", PolicyCreateFields: fields})
				return err
			},
		},
		{
			name: "engine error", status: http.StatusInternalServerError, body: `{"message":"engine fault"}`, op: opDeleteOrganizationPolicy, want: "engine fault",
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				return DeleteOrganizationPolicy(ctx, c, OrganizationPolicyDeleteInput{OrganizationID: 1, PolicyID: 7})
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := recordingClient(t, tc.status, tc.body)
			err := tc.call(t.Context(), client)
			if err == nil {
				t.Fatal("error = nil, want the refusal")
			}
			if !strings.HasPrefix(err.Error(), tc.op+": ") {
				t.Errorf("error %q does not open by naming %q", err, tc.op)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not carry %q", err, tc.want)
			}
			for _, hint := range hints {
				if hint != tc.want && strings.Contains(err.Error(), hint) {
					t.Errorf("error %q carries %q, which does not apply", err, hint)
				}
			}
		})
	}
}

// TestActionSpecs_PolicyStoreRoutes_ReachTheirHandlers drives every policy
// store action through its catalog route, as a dispatcher does, and asserts
// each answers with the method and the path of its own route.
func TestActionSpecs_PolicyStoreRoutes_ReachTheirHandlers(t *testing.T) {
	var gotMethod, gotPath string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.EscapedPath()
		switch {
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/policy_store") && r.Method == http.MethodGet,
			strings.HasPrefix(r.URL.Path, "/api/v4/security/"):
			testutil.RespondJSON(w, http.StatusOK, `[]`)
		default:
			testutil.RespondJSON(w, http.StatusOK, groupPolicyAnswer)
		}
	}))
	specs := map[string]toolutil.ActionSpec{}
	for _, spec := range ActionSpecs(client) {
		specs[spec.Name] = spec
	}
	rules := []any{map[string]any{"type": "custom", "value": "package governance"}}
	cases := []struct {
		action string
		args   map[string]any
		method string
		path   string
	}{
		{"store_trigger_list", map[string]any{}, http.MethodGet, triggersRoute},
		{"store_action_list", map[string]any{}, http.MethodGet, actionsRoute},
		{"store_rule_list", map[string]any{}, http.MethodGet, rulesRoute},
		{"store_tool_call_snapshot", map[string]any{"project_id": "team/app"}, http.MethodGet, snapshotRoute},
		{"store_group_list", map[string]any{"group_id": "team/sub"}, http.MethodGet, groupStoreRoute},
		{"store_group_get", map[string]any{"group_id": "team/sub", "policy_id": 7}, http.MethodGet, groupPolicyRoute},
		{"store_group_create", map[string]any{"group_id": "team/sub", "name": "x", "trigger_type": "project.after_create", "rules": rules}, http.MethodPost, groupStoreRoute},
		{"store_group_update", map[string]any{"group_id": "team/sub", "policy_id": 7, "mode": "audit"}, http.MethodPatch, groupPolicyRoute},
		{"store_group_delete", map[string]any{"group_id": "team/sub", "policy_id": 7}, http.MethodDelete, groupPolicyRoute},
		{"store_organization_list", map[string]any{"organization_id": 1}, http.MethodGet, organizationStoreRoot},
		{"store_organization_get", map[string]any{"organization_id": 1, "policy_id": 7}, http.MethodGet, organizationPolicy},
		{"store_organization_create", map[string]any{"organization_id": 1, "name": "x", "trigger_type": "deployment_requested", "rules": rules}, http.MethodPost, organizationStoreRoot},
		{"store_organization_update", map[string]any{"organization_id": 1, "policy_id": 7, "name": "y"}, http.MethodPatch, organizationPolicy},
		{"store_organization_delete", map[string]any{"organization_id": 1, "policy_id": 7}, http.MethodDelete, organizationPolicy},
	}
	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
			spec, ok := specs[tc.action]
			if !ok {
				t.Fatalf("no ActionSpec named %q", tc.action)
			}
			gotMethod, gotPath = "", ""
			if _, err := spec.Route.Handler(t.Context(), tc.args); err != nil {
				t.Fatalf("Route.Handler error: %v", err)
			}
			if gotMethod != tc.method || gotPath != tc.path {
				t.Errorf("sent %s %s, want %s %s", gotMethod, gotPath, tc.method, tc.path)
			}
		})
	}
}

// TestActionSpecs_PolicyStore_DestructiveOnlyForDeletes asserts that the two
// deletes are the destructive policy store actions and every read is read
// only, which decides what asks for confirmation.
func TestActionSpecs_PolicyStore_DestructiveOnlyForDeletes(t *testing.T) {
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		if !strings.HasPrefix(spec.Name, "store_") {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			isDelete := strings.HasSuffix(spec.Name, "_delete")
			isRead := strings.HasSuffix(spec.Name, "_list") || strings.HasSuffix(spec.Name, "_get") || strings.HasSuffix(spec.Name, "_snapshot")
			if spec.Destructive != isDelete {
				t.Errorf("Destructive = %t, want %t", spec.Destructive, isDelete)
			}
			if spec.ReadOnly != isRead {
				t.Errorf("ReadOnly = %t, want %t", spec.ReadOnly, isRead)
			}
			if spec.Edition != "ultimate" || spec.IndividualTool.Description == "" || spec.Usage == "" {
				t.Errorf("spec = edition %q, description %q, usage %q; want an Ultimate action that describes itself", spec.Edition, spec.IndividualTool.Description, spec.Usage)
			}
		})
	}
}

// assertSent holds the request a mock recorded to a method and an escaped
// path.
func assertSent(t *testing.T, got *recordedRequest, method, path string) {
	t.Helper()
	if got.method != method || got.path != path {
		t.Errorf("sent %s %s, want %s %s", got.method, got.path, method, path)
	}
}

// assertExactQuery holds a query to exactly the params want names, each with
// its values in order.
func assertExactQuery(t *testing.T, got, want url.Values) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("query = %v, want %v", got, want)
	}
	for key, values := range want {
		if !slices.Equal(got[key], values) {
			t.Errorf("query %s = %v, want %v", key, got[key], values)
		}
	}
}

// assertBody holds a JSON body to exactly the members want names, each
// encoded as want spells it.
func assertBody(t *testing.T, got map[string]json.RawMessage, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("body members = %v, want exactly %v", keysOf(got), want)
	}
	for key, value := range want {
		if string(got[key]) != value {
			t.Errorf("body %s = %s, want %s", key, got[key], value)
		}
	}
}

// keysOf lists a body's members for a failure message.
func keysOf(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
