// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// unmodeled_params_test.go covers the params of the project routes client-go
// does not model: each reaches its route under GitLab's own key with the
// caller's value and nothing beside it, one left out is not sent, and what
// GitLab would take and not do is refused before any request.
package projects

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// createSettingsCases are the settings the two project creates send ahead of
// client-go, each false, which only a pointer tells from one left out.
var createSettingsCases = map[string]CreateSettingsInput{
	"auto_duo_code_review_enabled":     {AutoDuoCodeReviewEnabled: new(false)},
	"duo_remote_flows_enabled":         {DuoRemoteFlowsEnabled: new(false)},
	"mr_default_target_self":           {MergeRequestDefaultTargetSelf: new(false)},
	"prevent_merge_without_jira_issue": {PreventMergeWithoutJiraIssue: new(false)},
	"show_diff_preview_in_email":       {ShowDiffPreviewInEmail: new(false)},
	"spp_repository_pipeline_access":   {SPPRepositoryPipelineAccess: new(false)},
}

// TestCreateAndCreateForUser_Settings_AreSentUnderTheirOwnKey verifies that
// each setting reaches POST /projects and POST /projects/user/:user_id
// alone.
func TestCreateAndCreateForUser_Settings_AreSentUnderTheirOwnKey(t *testing.T) {
	for param, settings := range createSettingsCases {
		t.Run(param, func(t *testing.T) {
			want := `{"name":"p","` + param + `":false}`
			t.Run("create", func(t *testing.T) {
				client := bodyAssertingClient(t, http.MethodPost, "/api/v4/projects", want, http.StatusCreated, `{"id":1}`)
				if _, err := Create(t.Context(), client, CreateInput{Name: "p", CreateSettingsInput: settings}); err != nil {
					t.Fatalf(fmtUnexpErr, err)
				}
			})
			t.Run("create for a user", func(t *testing.T) {
				client := bodyAssertingClient(t, http.MethodPost, "/api/v4/projects/user/7", want, http.StatusCreated, `{"id":1}`)
				if _, err := CreateForUser(t.Context(), client, CreateForUserInput{UserID: 7, Name: "p", CreateSettingsInput: settings}); err != nil {
					t.Fatalf(fmtUnexpErr, err)
				}
			})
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
		} else if got := r.MultipartForm.Value["show_diff_preview_in_email"]; !slices.Equal(got, []string{"false"}) {
			t.Errorf("show_diff_preview_in_email = %q, want false", got)
		}
		testutil.RespondJSON(w, http.StatusCreated, `{"id":1}`)
	}))
	_, err := Create(t.Context(), client, CreateInput{
		Name:                   "p",
		Avatar:                 &AvatarInput{Filename: "a.png", ContentBase64: base64.StdEncoding.EncodeToString([]byte("png"))},
		ShowDiffPreviewInEmail: new(false),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestUpdate_SettingsClientGoDoesNotModel_AreSentUnderTheirOwnKey verifies
// that each setting only PUT /projects/:id takes reaches it alone, a zero
// count included.
func TestUpdate_SettingsClientGoDoesNotModel_AreSentUnderTheirOwnKey(t *testing.T) {
	for param, tc := range map[string]struct {
		input UpdateSettingsInput
		want  string
	}{
		"duo_dependency_bump_breaking_changes_enabled": {UpdateSettingsInput{DuoDependencyBumpBreakingChanges: new(false)}, "false"},
		"fallback_approvals_required":                  {UpdateSettingsInput{FallbackApprovalsRequired: new(int64(0))}, "0"},
		"security_policy_pipeline_must_succeed":        {UpdateSettingsInput{SecurityPolicyPipelineMustSucceed: new(false)}, "false"},
		"show_diff_preview_in_email":                   {UpdateSettingsInput{ShowDiffPreviewInEmail: new(false)}, "false"},
	} {
		t.Run(param, func(t *testing.T) {
			client := bodyAssertingClient(t, http.MethodPut, pathProject42, `{"`+param+`":`+tc.want+`}`, http.StatusOK, `{"id":42}`)
			if _, err := Update(t.Context(), client, UpdateInput{ProjectID: "42", UpdateSettingsInput: tc.input}); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestUpdate_MirrorBranchRegexBesideAnUnmodeledSetting_IsSent verifies that
// the refusal of an update whose only setting is mirror_branch_regex counts
// the settings client-go does not model, any of which makes GitLab take it.
// The mirror is read first, since a regex can widen what one that overwrites
// diverged branches reaches.
func TestUpdate_MirrorBranchRegexBesideAnUnmodeledSetting_IsSent(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+pathProject42MirrorPull, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, pullMirrorJSON)
	})
	var updated atomic.Bool
	mux.HandleFunc("PUT "+pathProject42, func(w http.ResponseWriter, r *http.Request) {
		updated.Store(true)
		assertRequestBodyIs(t, r, `{"mirror_branch_regex":"^release/","show_diff_preview_in_email":true}`)
		testutil.RespondJSON(w, http.StatusOK, `{"id":42}`)
	})
	_, err := Update(t.Context(), testutil.NewTestClient(t, mux), UpdateInput{
		ProjectID: "42", MirrorBranchRegex: new("^release/"), ShowDiffPreviewInEmail: new(true),
	})
	if err != nil || !updated.Load() {
		t.Fatalf("Update() error = %v, updated = %v; want the update sent", err, updated.Load())
	}
}

// approvalRuleReportCases are the report params a rule create and a rule
// update both send, with the JSON each becomes.
var approvalRuleReportCases = map[string]struct {
	input ApprovalRuleReportInput
	want  string
}{
	"scanners":                {ApprovalRuleReportInput{Scanners: []string{"sast", "dast"}}, `["sast","dast"]`},
	"severity_levels":         {ApprovalRuleReportInput{SeverityLevels: []string{"critical"}}, `["critical"]`},
	"vulnerability_states":    {ApprovalRuleReportInput{VulnerabilityStates: []string{"detected"}}, `["detected"]`},
	"vulnerabilities_allowed": {ApprovalRuleReportInput{VulnerabilitiesAllowed: new(int64(0))}, `0`},
}

// TestApprovalRules_ReportParams_AreSentUnderTheirOwnKey verifies that each
// report param reaches the create and the update of an approval rule.
func TestApprovalRules_ReportParams_AreSentUnderTheirOwnKey(t *testing.T) {
	for param, tc := range approvalRuleReportCases {
		t.Run(param, func(t *testing.T) {
			t.Run("create", func(t *testing.T) {
				client := bodyAssertingClient(t, http.MethodPost, pathProject42ApprovalRules,
					`{"name":"review","approvals_required":1,"`+param+`":`+tc.want+`}`, http.StatusCreated, approvalRuleJSON)
				_, err := CreateApprovalRule(t.Context(), client, CreateApprovalRuleInput{ProjectID: "42", Name: "review", ApprovalsRequired: 1, ApprovalRuleReportInput: tc.input})
				if err != nil {
					t.Fatalf(fmtUnexpErr, err)
				}
			})
			t.Run("update", func(t *testing.T) {
				client := bodyAssertingClient(t, http.MethodPut, pathProject42ApprovalRules+"/10", `{"`+param+`":`+tc.want+`}`, http.StatusOK, approvalRuleJSON)
				_, err := UpdateApprovalRule(t.Context(), client, UpdateApprovalRuleInput{ProjectID: "42", RuleID: 10, ApprovalRuleReportInput: tc.input})
				if err != nil {
					t.Fatalf(fmtUnexpErr, err)
				}
			})
		})
	}
}

// TestApprovalRules_CoverageThreshold_KeepsItsFraction verifies that the
// threshold of a coverage rule is sent and read back as the fraction GitLab
// holds.
func TestApprovalRules_CoverageThreshold_KeepsItsFraction(t *testing.T) {
	const answer = `{"id":10,"name":"Coverage-Check","report_type":"code_coverage","coverage_minimum_threshold":80.5}`
	t.Run("create", func(t *testing.T) {
		client := bodyAssertingClient(t, http.MethodPost, pathProject42ApprovalRules,
			`{"name":"Coverage-Check","approvals_required":1,"rule_type":"report_approver","report_type":"code_coverage","coverage_minimum_threshold":80.5}`, http.StatusCreated, answer)
		out, err := CreateApprovalRule(t.Context(), client, CreateApprovalRuleInput{
			ProjectID: "42", Name: "Coverage-Check", ApprovalsRequired: 1, RuleType: "report_approver", ReportType: "code_coverage", CoverageMinimumThreshold: new(80.5),
		})
		if err != nil || out.CoverageMinimumThreshold == nil || *out.CoverageMinimumThreshold != 80.5 {
			t.Fatalf("CreateApprovalRule() = %v, %v; want the threshold 80.5", out.CoverageMinimumThreshold, err)
		}
	})
	t.Run("update", func(t *testing.T) {
		client := bodyAssertingClient(t, http.MethodPut, pathProject42ApprovalRules+"/10", `{"coverage_minimum_threshold":80.5}`, http.StatusOK, answer)
		out, err := UpdateApprovalRule(t.Context(), client, UpdateApprovalRuleInput{ProjectID: "42", RuleID: 10, CoverageMinimumThreshold: toolutil.NullableOf(80.5)})
		if err != nil || out.CoverageMinimumThreshold == nil || *out.CoverageMinimumThreshold != 80.5 {
			t.Fatalf("UpdateApprovalRule() = %v, %v; want the threshold 80.5", out.CoverageMinimumThreshold, err)
		}
	})
}

// TestUpdateApprovalRule_CoverageThreshold_NullRemovesItAndZeroIsOne verifies
// that the update tells a null, which removes the threshold, from 0, which is
// a threshold, and from one left out.
func TestUpdateApprovalRule_CoverageThreshold_NullRemovesItAndZeroIsOne(t *testing.T) {
	for want, threshold := range map[string]toolutil.Nullable[float64]{
		`{"coverage_minimum_threshold":null}`: toolutil.NullableNull[float64](),
		`{"coverage_minimum_threshold":0}`:    toolutil.NullableOf(0.0),
		`{}`:                                  {},
	} {
		t.Run(want, func(t *testing.T) {
			client := bodyAssertingClient(t, http.MethodPut, pathProject42ApprovalRules+"/10", want, http.StatusOK, approvalRuleJSON)
			_, err := UpdateApprovalRule(t.Context(), client, UpdateApprovalRuleInput{ProjectID: "42", RuleID: 10, CoverageMinimumThreshold: threshold})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestUpdateApprovalRule_EmptyReportLists_ClearThem verifies that an empty
// report list, which clears what the rule stores, is told from one left out.
func TestUpdateApprovalRule_EmptyReportLists_ClearThem(t *testing.T) {
	client := bodyAssertingClient(t, http.MethodPut, pathProject42ApprovalRules+"/10",
		`{"scanners":[],"severity_levels":[],"vulnerability_states":[]}`, http.StatusOK, approvalRuleJSON)
	_, err := UpdateApprovalRule(t.Context(), client, UpdateApprovalRuleInput{
		ProjectID: "42", RuleID: 10, Scanners: []string{}, SeverityLevels: []string{}, VulnerabilityStates: []string{},
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestUpdateApprovalRule_RemoveHiddenGroups_GoesWithTheGroups verifies that
// the hidden groups are dropped beside the visible groups to keep.
func TestUpdateApprovalRule_RemoveHiddenGroups_GoesWithTheGroups(t *testing.T) {
	client := bodyAssertingClient(t, http.MethodPut, pathProject42ApprovalRules+"/10", `{"group_ids":[3],"remove_hidden_groups":true}`, http.StatusOK, approvalRuleJSON)
	_, err := UpdateApprovalRule(t.Context(), client, UpdateApprovalRuleInput{ProjectID: "42", RuleID: 10, GroupIDs: []int64{3}, RemoveHiddenGroups: new(true)})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestApprovalRules_ParamsGitLabWouldNotApply_AreRefusedBeforeAnyRequest
// verifies that a threshold GitLab refuses or never reads, a negative
// allowance and a hidden group removal it would skip are refused with what
// to send instead.
func TestApprovalRules_ParamsGitLabWouldNotApply_AreRefusedBeforeAnyRequest(t *testing.T) {
	create := func(input CreateApprovalRuleInput) func(context.Context, *gitlabclient.Client) error {
		input.ProjectID, input.Name = "42", "Coverage-Check"
		return func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := CreateApprovalRule(ctx, client, input)
			return err
		}
	}
	update := func(input UpdateApprovalRuleInput) func(context.Context, *gitlabclient.Client) error {
		input.ProjectID, input.RuleID = "42", 10
		return func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := UpdateApprovalRule(ctx, client, input)
			return err
		}
	}
	for _, tc := range []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
		want string
	}{
		{"a threshold on a rule that reads no coverage", create(CreateApprovalRuleInput{CoverageMinimumThreshold: new(80.0)}), "projectCreateApprovalRule: coverage_minimum_threshold is for a coverage rule. Send report_type code_coverage with it"},
		{"a create over a hundred", create(CreateApprovalRuleInput{ReportType: "code_coverage", CoverageMinimumThreshold: new(100.5)}), "projectCreateApprovalRule: coverage_minimum_threshold is a percentage from 0 to 100, got 100.5"},
		{"an update below zero", update(UpdateApprovalRuleInput{CoverageMinimumThreshold: toolutil.NullableOf(-1.0)}), "projectUpdateApprovalRule: coverage_minimum_threshold is a percentage from 0 to 100, got -1"},
		{"a negative allowance", update(UpdateApprovalRuleInput{VulnerabilitiesAllowed: new(int64(-1))}), "projectUpdateApprovalRule: vulnerabilities_allowed is 0 or more, got -1"},
		{"hidden groups alone", update(UpdateApprovalRuleInput{RemoveHiddenGroups: new(true)}), "projectUpdateApprovalRule: remove_hidden_groups is read only beside group_ids"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := tc.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one that says %q", err, tc.want)
			}
		})
	}
}

// TestCreateApprovalRule_ThresholdAtEitherEnd_IsSent verifies that 0 and 100
// are percentages the create takes.
func TestCreateApprovalRule_ThresholdAtEitherEnd_IsSent(t *testing.T) {
	for want, threshold := range map[string]float64{"0": 0, "100": 100} {
		t.Run(want, func(t *testing.T) {
			client := bodyAssertingClient(t, http.MethodPost, pathProject42ApprovalRules,
				`{"name":"Coverage-Check","approvals_required":1,"report_type":"code_coverage","coverage_minimum_threshold":`+want+`}`, http.StatusCreated, approvalRuleJSON)
			_, err := CreateApprovalRule(t.Context(), client, CreateApprovalRuleInput{
				ProjectID: "42", Name: "Coverage-Check", ApprovalsRequired: 1, ReportType: "code_coverage",
				CoverageMinimumThreshold: &threshold,
			})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestHookWrites_DeliverySettings_AreSentAsGiven verifies that each of the
// three settings client-go's hook options lack reaches the add and the edit
// under its own key, false included, and that the answer's values are read.
func TestHookWrites_DeliverySettings_AreSentAsGiven(t *testing.T) {
	const answer = `{"id":3,"url":"https://h.example","duo_flow_callback_enabled":false,"log_successful_deliveries":true,"log_failed_deliveries":false}`
	assertRead := func(t *testing.T, out HookOutput, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf(fmtUnexpErr, err)
		}
		if out.ID != 3 || out.DuoFlowCallbackEnabled == nil || *out.DuoFlowCallbackEnabled ||
			out.LogSuccessfulDeliveries == nil || !*out.LogSuccessfulDeliveries || out.LogFailedDeliveries == nil || *out.LogFailedDeliveries {
			t.Errorf("hook = %+v, want hook 3 with the three settings of the answer", out)
		}
	}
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
				client := bodyAssertingClient(t, http.MethodPost, pathProject42Hooks, `{"url":"https://h.example","`+param+`":false}`, http.StatusCreated, answer)
				out, err := AddHook(t.Context(), client, AddHookInput{ProjectID: "42", URL: "https://h.example", AddHookDeliveryInput: tc.add})
				assertRead(t, out, err)
			})
			t.Run("edit", func(t *testing.T) {
				client := bodyAssertingClient(t, http.MethodPut, pathProject42Hooks+"/3", `{"`+param+`":false}`, http.StatusOK, answer)
				out, err := EditHook(t.Context(), client, EditHookInput{ProjectID: "42", HookID: 3, EditHookDeliveryInput: tc.edit})
				assertRead(t, out, err)
			})
		})
	}
}

// TestHookWrites_AnswerItCannotRead_IsAnError verifies that a written hook
// whose settings are not booleans is an error on both writes rather than a
// hook with the key quietly dropped.
func TestHookWrites_AnswerItCannotRead_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":3,"log_failed_deliveries":"often"}`)
	}))
	if _, err := AddHook(t.Context(), client, AddHookInput{ProjectID: "42", URL: "https://h.example"}); err == nil || !strings.Contains(err.Error(), "projectAddHook") {
		t.Errorf("AddHook() error = %v, want the decode failure", err)
	}
	if _, err := EditHook(t.Context(), client, EditHookInput{ProjectID: "42", HookID: 3}); err == nil || !strings.Contains(err.Error(), "projectEditHook") {
		t.Errorf("EditHook() error = %v, want the decode failure", err)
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

// TestStarts_TheirOneParam_IsSentOnlyWhenGiven verifies that a housekeeping
// run carries its task and a mirror pull its force, and that neither sends a
// body when the caller gave none, as before the params were offered.
func TestStarts_TheirOneParam_IsSentOnlyWhenGiven(t *testing.T) {
	housekeeping := func(input StartHousekeepingInput) func(context.Context, *gitlabclient.Client) error {
		return func(ctx context.Context, client *gitlabclient.Client) error {
			return StartHousekeeping(ctx, client, input)
		}
	}
	mirroring := func(input StartMirroringInput) func(context.Context, *gitlabclient.Client) error {
		return func(ctx context.Context, client *gitlabclient.Client) error {
			return StartMirroring(ctx, client, input)
		}
	}
	for _, tc := range []struct {
		name, path, body string
		call             func(context.Context, *gitlabclient.Client) error
	}{
		{"housekeeping with a task", "/housekeeping", `{"task":"prune"}`, housekeeping(StartHousekeepingInput{ProjectID: "42", Task: "prune"})},
		{"housekeeping", "/housekeeping", "", housekeeping(StartHousekeepingInput{ProjectID: "42"})},
		{"a forced mirror pull", "/mirror/pull", `{"force":true}`, mirroring(StartMirroringInput{ProjectID: "42", Force: true})},
		{"a mirror pull", "/mirror/pull", "", mirroring(StartMirroringInput{ProjectID: "42"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != pathProject42+tc.path {
					t.Errorf("request = %s %s, want POST %s%s", r.Method, r.URL.Path, pathProject42, tc.path)
				}
				if tc.body != "" {
					assertRequestBodyIs(t, r, tc.body)
				} else if r.ContentLength != 0 {
					t.Errorf("the request carries %d bytes, want no body", r.ContentLength)
				}
				w.WriteHeader(http.StatusCreated)
			}))
			if err := tc.call(t.Context(), client); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestStartMirroring_PausedMirror_NamesTheForce verifies that the 403 GitLab
// answers for a mirror its failures paused says how to resume it.
func TestStartMirroring_PausedMirror_NamesTheForce(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Mirroring for the project is on pause"}`)
	}))
	err := StartMirroring(t.Context(), client, StartMirroringInput{ProjectID: "42"})
	if err == nil || !strings.Contains(err.Error(), "force true") {
		t.Fatalf("error = %v, want one that names force", err)
	}
}

// TestStartMirroring_AnotherRefusal_DoesNotNameTheForce verifies that a 403
// about anything but a paused mirror is not answered with the force: it would
// be refused again, and the caller told the mirror had failed.
func TestStartMirroring_AnotherRefusal_DoesNotNameTheForce(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	err := StartMirroring(t.Context(), client, StartMirroringInput{ProjectID: "42"})
	if err == nil || strings.Contains(err.Error(), "force true") {
		t.Fatalf("error = %v, want the refusal without the force", err)
	}
}

// TestShareProjectWithGroup_MemberRole_IsSent verifies that the custom role
// the group's members get reaches the share beside its base access level.
func TestShareProjectWithGroup_MemberRole_IsSent(t *testing.T) {
	client := bodyAssertingClient(t, http.MethodPost, pathProject42+"/share",
		`{"group_id":7,"group_access":30,"expires_at":null,"member_role_id":5}`, http.StatusCreated, `{"id":1,"project_id":42,"group_id":7,"group_access":30,"member_role_id":5}`)
	out, err := ShareProjectWithGroup(t.Context(), client, ShareProjectInput{ProjectID: "42", GroupID: 7, GroupAccess: 30, MemberRoleID: 5})
	if err != nil || out.MemberRoleID != 5 {
		t.Fatalf("ShareProjectWithGroup() = %+v, %v; want role 5 on the link", out, err)
	}
}

// TestSendProjectRequest_RefusedWhileBuilt_ReturnsTheError verifies that a
// request the package builds itself and cannot build is an error, and is not
// sent. The refusal comes from a default option of the client, since no
// input reaches it.
func TestSendProjectRequest_RefusedWhileBuilt_ReturnsTheError(t *testing.T) {
	errRefused := errors.New("refused while it was built")
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if err := gl.WithRequestOptions(func(*retryablehttp.Request) error { return errRefused })(client.GL()); err != nil {
		t.Fatalf("install the refusal: %v", err)
	}
	if _, err := GetApprovalSettings(t.Context(), client, ApprovalSettingGetInput{ProjectID: "42"}); !errors.Is(err, errRefused) {
		t.Errorf("error = %v, want the refusal", err)
	}
}

// TestApprovalSettingRuleWrites_NotFound_CarryTheHint verifies that a
// refused write of an approval settings rule says what it needs, as a
// refused read does.
func TestApprovalSettingRuleWrites_NotFound_CarryTheHint(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))
	_, err := UpdateApprovalSettingRule(t.Context(), client, ApprovalSettingRuleUpdateInput{ProjectID: "42", ApprovalRuleID: 7})
	if err == nil || !strings.Contains(err.Error(), hintApprovalSettings) {
		t.Fatalf("error = %v, want the approval settings hint", err)
	}
}
