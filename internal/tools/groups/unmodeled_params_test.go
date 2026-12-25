// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// unmodeled_params_test.go covers the params of the group routes client-go
// does not model: each reaches its route under GitLab's own key with the
// caller's value and nothing beside it, one left out is not sent, and what
// GitLab would take and not do is refused before any request.
package groups

import (
	"context"
	"encoding/base64"
	"encoding/json"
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

// sentRequest runs call against a GitLab that answers with response and
// returns the one request it was sent.
func sentRequest(t *testing.T, response string, call func(*gitlabclient.Client) error) (*http.Request, string) {
	t.Helper()
	var sent *http.Request
	var body string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read the request body: %v", err)
			http.Error(w, "read the request body", http.StatusInternalServerError)
			return
		}
		sent, body = r, string(raw)
		testutil.RespondJSON(w, http.StatusOK, response)
	}))
	if err := call(client); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sent == nil {
		t.Fatal("no request was sent")
	}
	return sent, body
}

// assertBody holds a JSON body to exactly want, given as JSON.
func assertBody(t *testing.T, body, want string) {
	t.Helper()
	var sent, expected map[string]any
	if err := json.Unmarshal([]byte(body), &sent); err != nil {
		t.Fatalf("request body %q is not an object: %v", body, err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatalf("expected body %q is not an object: %v", want, err)
	}
	if !reflect.DeepEqual(sent, expected) {
		t.Errorf("request body = %v, want %v", sent, expected)
	}
}

// sharedSettingsCases are the settings the create and the update both send,
// each with the value it carries and the JSON it becomes. A boolean is given
// false, which only a pointer tells from a setting left out.
var sharedSettingsCases = map[string]struct {
	input SharedSettingsInput
	want  string
}{
	"duo_auto_mode_availability":                  {SharedSettingsInput{DuoAutoModeAvailability: "never_on"}, `"never_on"`},
	"duo_code_suggestions_availability":           {SharedSettingsInput{DuoCodeSuggestionsAvailability: new(false)}, `false`},
	"duo_custom_agents_availability":              {SharedSettingsInput{DuoCustomAgentsAvailability: new(false)}, `false`},
	"duo_custom_flows_availability":               {SharedSettingsInput{DuoCustomFlowsAvailability: new(false)}, `false`},
	"duo_external_agents_availability":            {SharedSettingsInput{DuoExternalAgentsAvailability: new(false)}, `false`},
	"duo_foundational_flows_availability":         {SharedSettingsInput{DuoFoundationalFlowsAvailability: new(false)}, `false`},
	"duo_scheduled_automations_availability":      {SharedSettingsInput{DuoScheduledAutomationsAvailability: new(false)}, `false`},
	"tool_approval_for_session_availability":      {SharedSettingsInput{ToolApprovalForSessionAvailability: "default_off"}, `"default_off"`},
	"resource_access_token_notify_inherited":      {SharedSettingsInput{ResourceAccessTokenNotifyInherited: new(false)}, `false`},
	"lock_resource_access_token_notify_inherited": {SharedSettingsInput{LockResourceAccessTokenNotifyInherited: new(true)}, `true`},
}

// updateSettingsCases are the settings the update alone sends.
var updateSettingsCases = map[string]struct {
	input UpdateSettingsInput
	want  string
}{
	"show_diff_preview_in_email":        {UpdateSettingsInput{ShowDiffPreviewInEmail: new(false)}, `false`},
	"amazon_q_auto_review_enabled":      {UpdateSettingsInput{AmazonQAutoReviewEnabled: new(false)}, `false`},
	"auto_duo_code_review_enabled":      {UpdateSettingsInput{AutoDuoCodeReviewEnabled: new(false)}, `false`},
	"duo_code_review_decisions_enabled": {UpdateSettingsInput{DuoCodeReviewDecisions: new(false)}, `false`},
	"duo_code_review_level_allowed":     {UpdateSettingsInput{DuoCodeReviewLevelAllowed: new(false)}, `false`},
	"duo_code_review_default_level":     {UpdateSettingsInput{DuoCodeReviewDefaultLevel: "standard"}, `"standard"`},
	"duo_core_features_enabled":         {UpdateSettingsInput{DuoCoreFeaturesEnabled: new(false)}, `false`},
	"model_prompt_cache_enabled":        {UpdateSettingsInput{ModelPromptCacheEnabled: new(false)}, `false`},
	"duo_template_project_id":           {UpdateSettingsInput{DuoTemplateProjectID: toolutil.NullableOf(int64(42))}, `42`},
	"enabled_foundational_flows":        {UpdateSettingsInput{EnabledFoundationalFlows: []string{"developer/v1", "fix_pipeline/v1"}}, `["developer/v1","fix_pipeline/v1"]`},
	"foundational_agents_statuses": {
		UpdateSettingsInput{FoundationalAgentsStatuses: []FoundationalAgentStatusInput{{Reference: "duo_planner", Enabled: new(false)}, {Reference: "analytics_agent", Enabled: new(true)}}},
		`[{"reference":"duo_planner","enabled":false},{"reference":"analytics_agent","enabled":true}]`,
	},
	"duo_namespace_access_rules": {
		UpdateSettingsInput{DuoNamespaceAccessRules: []DuoNamespaceAccessRuleInput{{ThroughNamespaceID: new(int64(7)), Features: []string{"duo_classic", "duo_agent_platform"}}, {Features: []string{"duo_classic"}}}},
		`[{"through_namespace":{"id":7},"features":["duo_classic","duo_agent_platform"]},{"features":["duo_classic"]}]`,
	},
	"ai_governance_dap_dashboard_enabled":                  {UpdateSettingsInput{GovernanceDuoDashboard: new(false)}, `false`},
	"lock_ai_governance_dap_dashboard_enabled":             {UpdateSettingsInput{LockGovernanceDuoDashboard: new(false)}, `false`},
	"ai_governance_external_agents_dashboard_enabled":      {UpdateSettingsInput{GovernanceAgentsDashboard: new(false)}, `false`},
	"lock_ai_governance_external_agents_dashboard_enabled": {UpdateSettingsInput{LockGovernanceAgentsDashboard: new(false)}, `false`},
	"ai_governance_mcp_auditing_enabled":                   {UpdateSettingsInput{GovernanceMCPAuditing: new(false)}, `false`},
	"lock_ai_governance_mcp_auditing_enabled":              {UpdateSettingsInput{LockGovernanceMCPAuditing: new(false)}, `false`},
}

// TestCreateAndUpdate_SharedSettings_AreSentUnderTheirOwnKey verifies that
// each setting both routes take reaches POST /groups and PUT /groups/:id
// alone.
func TestCreateAndUpdate_SharedSettings_AreSentUnderTheirOwnKey(t *testing.T) {
	for param, tc := range sharedSettingsCases {
		t.Run(param, func(t *testing.T) {
			t.Run("create", func(t *testing.T) {
				request, body := sentRequest(t, `{"id":1,"name":"g"}`, func(client *gitlabclient.Client) error {
					_, err := Create(t.Context(), client, CreateInput{Name: "g", SharedSettingsInput: tc.input})
					return err
				})
				if request.Method != http.MethodPost || request.URL.Path != "/api/v4/groups" {
					t.Errorf("request = %s %s, want POST /api/v4/groups", request.Method, request.URL.Path)
				}
				assertBody(t, body, `{"name":"g","`+param+`":`+tc.want+`}`)
			})
			t.Run("update", func(t *testing.T) {
				_, body := sentRequest(t, `{"id":1,"name":"g"}`, func(client *gitlabclient.Client) error {
					_, err := Update(t.Context(), client, UpdateInput{GroupID: "1", SharedSettingsInput: tc.input})
					return err
				})
				assertBody(t, body, `{"`+param+`":`+tc.want+`}`)
			})
		})
	}
}

// TestUpdate_SettingsOfTheUpdateAlone_AreSentUnderTheirOwnKey verifies that
// each setting only PUT /groups/:id takes reaches it alone.
func TestUpdate_SettingsOfTheUpdateAlone_AreSentUnderTheirOwnKey(t *testing.T) {
	for param, tc := range updateSettingsCases {
		t.Run(param, func(t *testing.T) {
			request, body := sentRequest(t, `{"id":1,"name":"g"}`, func(client *gitlabclient.Client) error {
				_, err := Update(t.Context(), client, UpdateInput{GroupID: "1", UpdateSettingsInput: tc.input})
				return err
			})
			if request.Method != http.MethodPut || request.URL.Path != "/api/v4/groups/1" {
				t.Errorf("request = %s %s, want PUT /api/v4/groups/1", request.Method, request.URL.Path)
			}
			assertBody(t, body, `{"`+param+`":`+tc.want+`}`)
		})
	}
}

// TestUpdate_EmptyLists_AreSentAsEmpty verifies that an empty list, which
// clears what the group stores, is told from one left out.
func TestUpdate_EmptyLists_AreSentAsEmpty(t *testing.T) {
	_, body := sentRequest(t, `{"id":1,"name":"g"}`, func(client *gitlabclient.Client) error {
		_, err := Update(t.Context(), client, UpdateInput{
			GroupID:                    "1",
			EnabledFoundationalFlows:   []string{},
			FoundationalAgentsStatuses: []FoundationalAgentStatusInput{},
			DuoNamespaceAccessRules:    []DuoNamespaceAccessRuleInput{},
		})
		return err
	})
	assertBody(t, body, `{"enabled_foundational_flows":[],"foundational_agents_statuses":[],"duo_namespace_access_rules":[]}`)
}

// TestUpdate_TemplateProjectNull_IsSentAsNull verifies that a null, which
// removes the template project of the group, is told from one left out:
// ee/app/services/ee/groups/update_service.rb stores what the key carries and
// refuses 0 as a project it cannot find.
func TestUpdate_TemplateProjectNull_IsSentAsNull(t *testing.T) {
	_, body := sentRequest(t, `{"id":1,"name":"g"}`, func(client *gitlabclient.Client) error {
		_, err := Update(t.Context(), client, UpdateInput{GroupID: "1", DuoTemplateProjectID: toolutil.NullableNull[int64]()})
		return err
	})
	assertBody(t, body, `{"duo_template_project_id":null}`)
}

// TestUpdate_CodeReviewFlowConsent_GoesWithTheFlows verifies that the consent
// is sent beside the flow selection GitLab reads it with.
func TestUpdate_CodeReviewFlowConsent_GoesWithTheFlows(t *testing.T) {
	_, body := sentRequest(t, `{"id":1,"name":"g"}`, func(client *gitlabclient.Client) error {
		_, err := Update(t.Context(), client, UpdateInput{
			GroupID: "1", CreateCodeReviewFlowConsent: new(true), EnabledFoundationalFlows: []string{"code_review/v1"},
		})
		return err
	})
	assertBody(t, body, `{"create_code_review_flow_consent":true,"enabled_foundational_flows":["code_review/v1"]}`)
}

// TestUpdate_SettingsGitLabWouldNotApply_AreRefusedBeforeAnyRequest verifies
// that a consent GitLab would skip and a list entry that does not say what it
// does are refused with what to send instead.
func TestUpdate_SettingsGitLabWouldNotApply_AreRefusedBeforeAnyRequest(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input UpdateSettingsInput
		want  string
	}{
		{"a consent without the flows", UpdateSettingsInput{CreateCodeReviewFlowConsent: new(true)}, "Send the whole flow selection with it, code_review/v1 included"},
		{"an agent without its state", UpdateSettingsInput{FoundationalAgentsStatuses: []FoundationalAgentStatusInput{{Reference: "duo_planner", Enabled: new(true)}, {Reference: "analytics_agent"}}}, "foundational_agents_statuses[1] needs both reference and enabled"},
		{"an agent without its reference", UpdateSettingsInput{FoundationalAgentsStatuses: []FoundationalAgentStatusInput{{Enabled: new(true)}}}, "foundational_agents_statuses[0] needs both reference and enabled"},
		{"a rule without its features", UpdateSettingsInput{DuoNamespaceAccessRules: []DuoNamespaceAccessRuleInput{{ThroughNamespaceID: new(int64(7))}}}, "duo_namespace_access_rules[0] names no feature, and GitLab drops such a rule. Leave the rule out"},
		{"a rule with no feature, which alone would lift every limit", UpdateSettingsInput{DuoNamespaceAccessRules: []DuoNamespaceAccessRuleInput{{ThroughNamespaceID: new(int64(7)), Features: []string{"duo_classic"}}, {Features: []string{}}}}, "duo_namespace_access_rules[1] names no feature"},
		{"a rule for the subgroup 0, which is not the rule for everybody", UpdateSettingsInput{DuoNamespaceAccessRules: []DuoNamespaceAccessRuleInput{{Features: []string{"duo_classic"}}, {ThroughNamespaceID: new(int64(0)), Features: []string{"duo_classic"}}}}, "duo_namespace_access_rules[1] has through_namespace_id 0, which is no subgroup"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := Update(t.Context(), client, UpdateInput{GroupID: "1", UpdateSettingsInput: tc.input})
			if err == nil || !strings.HasPrefix(err.Error(), "groupUpdate: ") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one that says %q", err, tc.want)
			}
		})
	}
}

// TestCreate_LDAPLink_IsSentWholeOrRefused verifies that a new group is
// linked with both halves of an LDAP link, and that one half alone is refused
// before any request, a zero access level counting as given.
func TestCreate_LDAPLink_IsSentWholeOrRefused(t *testing.T) {
	t.Run("whole", func(t *testing.T) {
		_, body := sentRequest(t, `{"id":1,"name":"g"}`, func(client *gitlabclient.Client) error {
			_, err := Create(t.Context(), client, CreateInput{Name: "g", LDAPCN: "engineers", LDAPAccess: new(30)})
			return err
		})
		assertBody(t, body, `{"name":"g","ldap_cn":"engineers","ldap_access":30}`)
	})
	for name, half := range map[string]LDAPLinkInput{"the name alone": {LDAPCN: "engineers"}, "the level alone": {LDAPAccess: new(30)}} {
		t.Run(name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := Create(t.Context(), client, CreateInput{Name: "g", LDAPLinkInput: half})
			if err == nil || !strings.Contains(err.Error(), "groupCreate: ldap_cn and ldap_access go together") {
				t.Fatalf("error = %v, want one that says the two go together", err)
			}
		})
	}
}

// TestCreate_WithAnAvatar_SendsTheSettingsInTheForm verifies that the
// settings client-go does not model reach a create that uploads an avatar
// too, whose body is a multipart form rather than JSON.
func TestCreate_WithAnAvatar_SendsTheSettingsInTheForm(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("the create is no multipart form: %v", err)
		} else if got := r.MultipartForm.Value; !slices.Equal(got["duo_auto_mode_availability"], []string{"never_on"}) ||
			!slices.Equal(got["ldap_cn"], []string{"engineers"}) || !slices.Equal(got["ldap_access"], []string{"30"}) {
			t.Errorf("form = %v, want duo_auto_mode_availability=never_on, ldap_cn=engineers and ldap_access=30", got)
		}
		testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"name":"g"}`)
	}))
	_, err := Create(t.Context(), client, CreateInput{
		Name:                    "g",
		Avatar:                  &AvatarInput{Filename: "a.png", ContentBase64: base64.StdEncoding.EncodeToString([]byte("png"))},
		DuoAutoModeAvailability: "never_on",
		LDAPCN:                  "engineers",
		LDAPAccess:              new(30),
	})
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
}

// TestLists_FiltersClientGoDoesNotModel_ReachTheQuery verifies that each
// filter of the member and project lists is sent under GitLab's own key when
// the caller gives it, and not at all otherwise.
func TestLists_FiltersClientGoDoesNotModel_ReachTheQuery(t *testing.T) {
	directMembers := func(input MemberDirectListInput) func(context.Context, *gitlabclient.Client) error {
		return func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := MemberDirectList(ctx, client, input)
			return err
		}
	}
	allMembers := func(input MembersListInput) func(context.Context, *gitlabclient.Client) error {
		return func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := MembersList(ctx, client, input)
			return err
		}
	}
	projects := func(input ListProjectsInput) func(context.Context, *gitlabclient.Client) error {
		return func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ListProjects(ctx, client, input)
			return err
		}
	}
	sharedProjects := func(input ListSharedProjectsInput) func(context.Context, *gitlabclient.Client) error {
		return func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ListSharedProjects(ctx, client, input)
			return err
		}
	}
	attributes := map[string]string{"location": "antarctica", "team": "a b"}
	for _, tc := range []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
		path string
		want url.Values
	}{
		{"direct members", directMembers(MemberDirectListInput{GroupID: "1", SkipUsers: []int64{3, 5}, WithSAMLIdentity: true}), "/members", url.Values{"skip_users[]": {"3", "5"}, "with_saml_identity": {"true"}}},
		{"direct members, none given", directMembers(MemberDirectListInput{GroupID: "1"}), "/members", nil},
		{"all members", allMembers(MembersListInput{GroupID: "1", State: "awaiting"}), "/members/all", url.Values{"state": {"awaiting"}}},
		{"all members, none given", allMembers(MembersListInput{GroupID: "1"}), "/members/all", nil},
		{"projects", projects(ListProjectsInput{GroupID: "1", IncludeAncestorGroups: true, CustomAttributes: attributes}), "/projects", url.Values{"include_ancestor_groups": {"true"}, "custom_attributes[location]": {"antarctica"}, "custom_attributes[team]": {"a b"}}},
		{"projects, none given", projects(ListProjectsInput{GroupID: "1"}), "/projects", nil},
		{"shared projects", sharedProjects(ListSharedProjectsInput{GroupID: "1", CustomAttributes: attributes}), "/projects/shared", url.Values{"custom_attributes[location]": {"antarctica"}, "custom_attributes[team]": {"a b"}}},
		{"shared projects, none given", sharedProjects(ListSharedProjectsInput{GroupID: "1"}), "/projects/shared", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, _ := sentRequest(t, `[]`, func(client *gitlabclient.Client) error { return tc.call(t.Context(), client) })
			if request.URL.Path != "/api/v4/groups/1"+tc.path {
				t.Errorf("path = %s, want /api/v4/groups/1%s", request.URL.Path, tc.path)
			}
			got := request.URL.Query()
			maps.DeleteFunc(got, func(key string, _ []string) bool { return key == "page" || key == "per_page" })
			if len(got) != len(tc.want) || len(tc.want) > 0 && !reflect.DeepEqual(got, tc.want) {
				t.Errorf("query = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestHookWrites_DeliverySettings_AreSentAsGiven verifies that each of the
// three settings client-go's hook options lack reaches the add and the edit
// under its own key, false included.
func TestHookWrites_DeliverySettings_AreSentAsGiven(t *testing.T) {
	for param, tc := range map[string]struct {
		add  AddHookDeliveryInput
		edit EditHookDeliveryInput
	}{
		"duo_flow_callback_enabled": {AddHookDeliveryInput{DuoFlowCallbackEnabled: new(false)}, EditHookDeliveryInput{DuoFlowCallbackEnabled: new(false)}},
		"log_successful_deliveries": {AddHookDeliveryInput{LogSuccessfulDeliveries: new(false)}, EditHookDeliveryInput{LogSuccessfulDeliveries: new(false)}},
		"log_failed_deliveries":     {AddHookDeliveryInput{LogFailedDeliveries: new(false)}, EditHookDeliveryInput{LogFailedDeliveries: new(false)}},
	} {
		t.Run(param, func(t *testing.T) {
			t.Run("add", func(t *testing.T) {
				_, body := sentRequest(t, `{"id":3,"url":"https://h.example"}`, func(client *gitlabclient.Client) error {
					_, err := AddHook(t.Context(), client, AddHookInput{GroupID: "1", URL: "https://h.example", AddHookDeliveryInput: tc.add})
					return err
				})
				assertBody(t, body, `{"url":"https://h.example","`+param+`":false}`)
			})
			t.Run("edit", func(t *testing.T) {
				_, body := sentRequest(t, `{"id":3,"url":"https://h.example"}`, func(client *gitlabclient.Client) error {
					_, err := EditHook(t.Context(), client, EditHookInput{GroupID: "1", HookID: 3, EditHookDeliveryInput: tc.edit})
					return err
				})
				assertBody(t, body, `{"`+param+`":false}`)
			})
		})
	}
}

// TestInputDescriptions_ParamGitLabMayNotApply_SaysWhen holds the
// description of a param GitLab takes without an error and does not always
// apply to the condition it depends on, since the answer to the call does
// not show that it was dropped.
func TestInputDescriptions_ParamGitLabMayNotApply_SaysWhen(t *testing.T) {
	members, settings := reflect.TypeFor[MemberDirectListInput](), reflect.TypeFor[UpdateSettingsInput]()
	for _, tc := range []struct {
		input reflect.Type
		field string
		want  string
	}{
		{members, "SkipUsers", "Community Edition ignores it and lists every member"},
		{settings, "EnabledFoundationalFlows", "the whole field where the group has no GitLab Duo"},
		{settings, "FoundationalAgentsStatuses", "GitLab drops it where the group has no GitLab Duo"},
		{settings, "GovernanceDuoDashboard", "takes effect only while ai_governance_enabled is on"},
		{settings, "GovernanceAgentsDashboard", "Applies as ai_governance_dap_dashboard_enabled does"},
		{settings, "GovernanceMCPAuditing", "Applies as ai_governance_dap_dashboard_enabled does"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			field, ok := tc.input.FieldByName(tc.field)
			if !ok {
				t.Fatalf("%s has no field %s", tc.input, tc.field)
			}
			if description := field.Tag.Get("jsonschema"); !strings.Contains(description, tc.want) {
				t.Errorf("description = %q, want it to say %q", description, tc.want)
			}
		})
	}
}

// TestEditHookDeliveryInput_Descriptions_SayWhatAnOlderInstanceRefuses holds
// the edit's descriptions to what an instance without the setting answers:
// it drops the param, so an edit of it alone has no parameters, a 400.
func TestEditHookDeliveryInput_Descriptions_SayWhatAnOlderInstanceRefuses(t *testing.T) {
	declared := reflect.TypeFor[EditHookDeliveryInput]()
	for field := range declared.Fields() {
		t.Run(field.Name, func(t *testing.T) {
			if description := field.Tag.Get("jsonschema"); !strings.Contains(description, "refuses an edit that sends nothing else") {
				t.Errorf("description = %q, want it to say an older instance refuses an edit of it alone", description)
			}
		})
	}
}
