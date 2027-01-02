// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// approval_settings_test.go covers the approval settings API: the request
// each action sends, the rules it maps, the refusals before any request, the
// hint a refusal carries and the context each request carries.
package projects

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// settingsRequest is what one request of this slice carried.
type settingsRequest struct {
	method, path, query, body string
}

// settingsMock answers every request with status and body and records the
// last one.
type settingsMock struct {
	mu   sync.Mutex
	last settingsRequest
	hits int
}

// newSettingsMock returns a client for a mock answering status and body.
func newSettingsMock(t *testing.T, status int, body string) (*gitlab.Client, *settingsMock) {
	t.Helper()
	m := &settingsMock{}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		m.last = settingsRequest{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(raw)}
		m.hits++
		m.mu.Unlock()
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
	return client, m
}

// request returns the last request and how many were sent.
func (m *settingsMock) request() (settingsRequest, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.last, m.hits
}

// approvalSettingRuleJSON is one ProjectApprovalSettingRule of a security
// report rule.
const approvalSettingRuleJSON = `{"id":7,"name":"Security","rule_type":"report_approver","report_type":"scan_finding","approvals_required":2,` +
	`"users":[{"id":1,"username":"alice"}],"approvers":[{"id":1,"username":"alice"}],"groups":[{"id":3,"name":"sec","full_path":"sec"}],` +
	`"protected_branches":[{"id":4,"name":"main"}],"applies_to_all_protected_branches":false,"contains_hidden_groups":false,` +
	`"scanners":["sast"],"vulnerabilities_allowed":0,"severity_levels":["high"],"vulnerability_states":["newly_detected"],"coverage_minimum_threshold":80.5}`

// TestApprovalSettings_SendTheirRoute holds each action to its verb, route,
// query and body, and to the rule it maps.
func TestApprovalSettings_SendTheirRoute(t *testing.T) {
	tests := []struct {
		name              string
		status            int
		answer            string
		call              func(context.Context, *gitlab.Client) (any, error)
		method, path, qry string
		bodyHas           []string
		wantRuleName      string
	}{
		{
			name: "get", status: http.StatusOK, answer: `{"rules":[` + approvalSettingRuleJSON + `],"fallback_approvals_required":1}`,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return GetApprovalSettings(ctx, c, ApprovalSettingGetInput{ProjectID: "g/p", TargetBranch: "main"})
			},
			method: http.MethodGet, path: "/api/v4/projects/g%2Fp/approval_settings", qry: "target_branch=main", wantRuleName: "Security",
		},
		{
			name: "create", status: http.StatusCreated, answer: approvalSettingRuleJSON,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return CreateApprovalSettingRule(ctx, c, ApprovalSettingRuleCreateInput{
					ProjectID: "5", Name: "Security", ApprovalsRequired: 2,
					RuleType: "report_approver", Scanners: []string{"sast"}, UserIDs: []int64{1},
				})
			},
			method: http.MethodPost, path: "/api/v4/projects/5/approval_settings/rules",
			bodyHas: []string{`"name":"Security"`, `"approvals_required":2`, `"rule_type":"report_approver"`, `"scanners":["sast"]`, `"user_ids":[1]`}, wantRuleName: "Security",
		},
		{
			name: "update", status: http.StatusOK, answer: approvalSettingRuleJSON,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return UpdateApprovalSettingRule(ctx, c, ApprovalSettingRuleUpdateInput{
					ProjectID: "5", ApprovalRuleID: 7, RemoveHiddenGroups: new(true),
					ApprovalsRequired: new(int64(3)), UserIDs: []int64{},
				})
			},
			method: http.MethodPut, path: "/api/v4/projects/5/approval_settings/rules/7",
			bodyHas: []string{`"approvals_required":3`, `"remove_hidden_groups":true`, `"user_ids":[]`}, wantRuleName: "Security",
		},
		{
			name: "delete", status: http.StatusNoContent,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return DeleteApprovalSettingRule(ctx, c, ApprovalSettingRuleDeleteInput{ProjectID: "5", ApprovalRuleID: 7})
			},
			method: http.MethodDelete, path: "/api/v4/projects/5/approval_settings/rules/7",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, mock := newSettingsMock(t, tt.status, tt.answer)
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			got, _ := mock.request()
			if got.method != tt.method || got.path != tt.path || got.query != tt.qry {
				t.Errorf("request = %s %s?%s, want %s %s?%s", got.method, got.path, got.query, tt.method, tt.path, tt.qry)
			}
			for _, want := range tt.bodyHas {
				if !strings.Contains(got.body, want) {
					t.Errorf("body %s lacks %s", got.body, want)
				}
			}
			assertApprovalSettingsOutput(t, out, tt.wantRuleName)
		})
	}
}

// assertApprovalSettingsOutput holds an output to the rule the mock answered.
func assertApprovalSettingsOutput(t *testing.T, out any, wantRule string) {
	t.Helper()
	switch got := out.(type) {
	case ApprovalSettingsOutput:
		if len(got.Rules) != 1 || got.Rules[0].Name != wantRule || got.FallbackApprovalsRequired != 1 || len(got.Rules[0].Approvers) != 1 {
			t.Errorf("settings = %+v, want the one rule %q and the fallback", got, wantRule)
		}
	case ApprovalSettingRuleOutput:
		if got.ID != 7 || got.Name != wantRule || got.CoverageMinimumThreshold == nil || len(got.ProtectedBranches) != 1 || len(got.Groups) != 1 {
			t.Errorf("rule = %+v, want rule 7 %q with its branches and groups", got, wantRule)
		}
	case toolutil.VoidOutput:
		if !strings.Contains(got.Message, "deleted") {
			t.Errorf("output = %+v, want the deletion confirmed", got)
		}
	default:
		t.Errorf("output = %T, want an approval settings output", out)
	}
}

// TestApprovalSettings_Refusals covers the hint a refusal carries, an error
// that is not one, and the inputs refused before any request.
func TestApprovalSettings_Refusals(t *testing.T) {
	t.Run("forbidden carries the hint", func(t *testing.T) {
		client, _ := newSettingsMock(t, http.StatusForbidden, `{"message":"403 Forbidden"}`)
		if _, err := GetApprovalSettings(t.Context(), client, ApprovalSettingGetInput{ProjectID: "5"}); err == nil || !strings.Contains(err.Error(), "Premium or Ultimate") {
			t.Fatalf("error = %v, want the approval settings hint", err)
		}
	})
	t.Run("bad request carries the hint", func(t *testing.T) {
		client, _ := newSettingsMock(t, http.StatusBadRequest, `{"message":"400 Bad request"}`)
		if _, err := CreateApprovalSettingRule(t.Context(), client, ApprovalSettingRuleCreateInput{ProjectID: "5", Name: "x"}); err == nil || !strings.Contains(err.Error(), hintApprovalSettings) {
			t.Fatalf("error = %v, want the approval settings hint", err)
		}
	})
	t.Run("server error", func(t *testing.T) {
		client, _ := newSettingsMock(t, http.StatusInternalServerError, `{"message":"boom"}`)
		if _, err := DeleteApprovalSettingRule(t.Context(), client, ApprovalSettingRuleDeleteInput{ProjectID: "5", ApprovalRuleID: 7}); err == nil || strings.Contains(err.Error(), "Premium or Ultimate") {
			t.Fatalf("error = %v, want the plain error", err)
		}
	})
	t.Run("read server error", func(t *testing.T) {
		client, _ := newSettingsMock(t, http.StatusInternalServerError, `{"message":"boom"}`)
		if _, err := GetApprovalSettings(t.Context(), client, ApprovalSettingGetInput{ProjectID: "5"}); err == nil || strings.Contains(err.Error(), "Premium or Ultimate") {
			t.Fatalf("error = %v, want the plain error", err)
		}
	})
	refused := map[string]func(context.Context, *gitlab.Client) error{
		"get without project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetApprovalSettings(ctx, c, ApprovalSettingGetInput{})
			return err
		},
		"create without project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := CreateApprovalSettingRule(ctx, c, ApprovalSettingRuleCreateInput{Name: "x"})
			return err
		},
		"create without name": func(ctx context.Context, c *gitlab.Client) error {
			_, err := CreateApprovalSettingRule(ctx, c, ApprovalSettingRuleCreateInput{ProjectID: "5"})
			return err
		},
		"update without project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateApprovalSettingRule(ctx, c, ApprovalSettingRuleUpdateInput{ApprovalRuleID: 7})
			return err
		},
		"update without rule": func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateApprovalSettingRule(ctx, c, ApprovalSettingRuleUpdateInput{ProjectID: "5"})
			return err
		},
		"delete without project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := DeleteApprovalSettingRule(ctx, c, ApprovalSettingRuleDeleteInput{ApprovalRuleID: 7})
			return err
		},
		"delete without rule": func(ctx context.Context, c *gitlab.Client) error {
			_, err := DeleteApprovalSettingRule(ctx, c, ApprovalSettingRuleDeleteInput{ProjectID: "5"})
			return err
		},
	}
	for name, call := range refused {
		t.Run(name, func(t *testing.T) {
			client, mock := newSettingsMock(t, http.StatusOK, `{}`)
			if err := call(t.Context(), client); err == nil {
				t.Fatal("error = nil, want a refusal")
			}
			if _, hits := mock.request(); hits != 0 {
				t.Errorf("%d requests sent, want none", hits)
			}
		})
	}
}

// TestApprovalSettings_CarryTheCallersContext holds each request to the
// handler's context, and a cancelled one to no request at all.
func TestApprovalSettings_CarryTheCallersContext(t *testing.T) {
	calls := map[string]func(context.Context, *gitlab.Client) error{
		"get": func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetApprovalSettings(ctx, c, ApprovalSettingGetInput{ProjectID: "5"})
			return err
		},
		"create": func(ctx context.Context, c *gitlab.Client) error {
			_, err := CreateApprovalSettingRule(ctx, c, ApprovalSettingRuleCreateInput{ProjectID: "5", Name: "x"})
			return err
		},
		"update": func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateApprovalSettingRule(ctx, c, ApprovalSettingRuleUpdateInput{ProjectID: "5", ApprovalRuleID: 7})
			return err
		},
		"delete": func(ctx context.Context, c *gitlab.Client) error {
			_, err := DeleteApprovalSettingRule(ctx, c, ApprovalSettingRuleDeleteInput{ProjectID: "5", ApprovalRuleID: 7})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
		t.Run(name+" cancelled", func(t *testing.T) {
			client, mock := newSettingsMock(t, http.StatusOK, `{}`)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
			if _, hits := mock.request(); hits != 0 {
				t.Errorf("%d requests sent, want none", hits)
			}
		})
	}
}

// approvalSettingRuleValues are the values a rule test gives the fields GitLab
// reads as one of a set of words.
var approvalSettingRuleValues = map[string]any{
	"rule_type":            "report_approver",
	"report_type":          "code_coverage",
	"scanners":             []string{"sast"},
	"severity_levels":      []string{"high"},
	"vulnerability_states": []string{"newly_detected"},
}

// TestApprovalSettingRules_EveryOfferedField_ReachesTheBody sets every field
// the rule create and update inputs offer and holds each to the body, which
// is what R-PARAM reads from the request inventory.
func TestApprovalSettingRules_EveryOfferedField_ReachesTheBody(t *testing.T) {
	t.Run("POST /projects/:id/approval_settings/rules", func(t *testing.T) {
		var sent sentKeysRecorder
		input := ApprovalSettingRuleCreateInput{ProjectID: "42"}
		fillOffered(&input, approvalSettingRuleValues, "project_id")
		if _, err := CreateApprovalSettingRule(t.Context(), recordingClient(t, &sent, approvalSettingRuleJSON), input); err != nil {
			t.Fatalf("CreateApprovalSettingRule() error: %v", err)
		}
		sent.assertSent(t, offeredKeys(reflect.TypeFor[ApprovalSettingRuleCreateInput](), "project_id"), nil)
	})
	t.Run("PUT /projects/:id/approval_settings/rules/:approval_rule_id", func(t *testing.T) {
		var sent sentKeysRecorder
		input := ApprovalSettingRuleUpdateInput{ProjectID: "42"}
		fillOffered(&input, approvalSettingRuleValues, "project_id")
		if _, err := UpdateApprovalSettingRule(t.Context(), recordingClient(t, &sent, approvalSettingRuleJSON), input); err != nil {
			t.Fatalf("UpdateApprovalSettingRule() error: %v", err)
		}
		sent.assertSent(t, offeredKeys(reflect.TypeFor[ApprovalSettingRuleUpdateInput](), "project_id", "approval_rule_id"), nil)
	})
}

// TestCreateApprovalSettingRule_ReportLists_TellEmptyFromLeftOut holds the two
// lists GitLab gives a new rule defaults for to the three things a caller can
// say. A rule created without them takes GitLab's own levels and states, and an
// empty list is stored as given, which a create that dropped it turned into
// those defaults.
func TestCreateApprovalSettingRule_ReportLists_TellEmptyFromLeftOut(t *testing.T) {
	testutil.AssertPresence(t, map[string]any{"project_id": "42", "name": "Coverage", "approvals_required": 1}, []testutil.PresenceCase{
		{Name: "left out", Want: map[string]string{"severity_levels": "", "vulnerability_states": ""}},
		{
			Name:   "empty",
			Params: map[string]any{"severity_levels": []any{}, "vulnerability_states": []any{}},
			Want:   map[string]string{"severity_levels": `[]`, "vulnerability_states": `[]`},
		},
		{
			Name:   "given",
			Params: map[string]any{"severity_levels": []any{"high"}, "vulnerability_states": []any{"detected"}},
			Want:   map[string]string{"severity_levels": `["high"]`, "vulnerability_states": `["detected"]`},
		},
	}, func(t *testing.T, params map[string]any) testutil.Carried {
		t.Helper()
		input, err := toolutil.UnmarshalParams[ApprovalSettingRuleCreateInput](params)
		if err != nil {
			t.Fatalf("UnmarshalParams() error: %v", err)
		}
		client, recorder := testutil.RecordWrites(t, `{}`, approvalSettingRuleJSON)
		if _, err = CreateApprovalSettingRule(t.Context(), client, input); err != nil {
			t.Fatalf("CreateApprovalSettingRule() error: %v", err)
		}
		return recorder.Member
	})
}

// TestGetApprovalSettings_ProtectedBranchInherited_IsPublished verifies that
// a setting rule's protected branch carries the inherited flag GitLab sends
// beside the keys gl.ProtectedBranch models, and that a nil entry is skipped.
func TestGetApprovalSettings_ProtectedBranchInherited_IsPublished(t *testing.T) {
	answer := `{"rules":[{"id":7,"name":"Security","protected_branches":[null,{"id":4,"name":"main","inherited":false,"code_owner_approval_required":true}]}]}`
	client, _ := newSettingsMock(t, http.StatusOK, answer)
	out, err := GetApprovalSettings(t.Context(), client, ApprovalSettingGetInput{ProjectID: "5"})
	if err != nil {
		t.Fatalf("GetApprovalSettings() error: %v", err)
	}
	if len(out.Rules) != 1 || len(out.Rules[0].ProtectedBranches) != 1 {
		t.Fatalf("rules = %+v, want one rule naming one branch", out.Rules)
	}
	got := out.Rules[0].ProtectedBranches[0]
	if got.ID != 4 || got.Name != "main" || !got.CodeOwnerApprovalRequired || got.Inherited == nil || *got.Inherited {
		t.Errorf("branch = %+v, want main (4), code owner approval required, inherited false", got)
	}
}
