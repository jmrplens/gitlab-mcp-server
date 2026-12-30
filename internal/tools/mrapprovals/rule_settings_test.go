// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mrapprovals

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// The routes the two reads send, for !7 of project 42 and its rule 11.
const (
	ruleGetPath    = "/api/v4/projects/42/merge_requests/7/approval_rules/11"
	mrSettingsPath = "/api/v4/projects/42/merge_requests/7/approval_settings"
)

// ruleGetAnswer is one rule as API::Entities::MergeRequestApprovalRule
// renders it, overridden included.
const ruleGetAnswer = `{"id":11,"name":"Security","rule_type":"regular","approvals_required":2,"overridden":true,
	"eligible_approvers":[{"id":1,"username":"eve","name":"Eve"}],"users":[{"id":1,"username":"eve","name":"Eve"}],
	"groups":[],"contains_hidden_groups":false,"source_rule":null}`

// mrSettingsAnswer is API::Entities::MergeRequestApprovalSettings with one
// code owner rule a user approved and another commented on.
const mrSettingsAnswer = `{"approval_rules_overwritten":true,"rules":[{
	"id":21,"name":"Owners | core","rule_type":"code_owner","approvals_required":1,"approved":true,"overridden":false,
	"code_owner":true,"contains_hidden_groups":false,"section":"core",
	"users":[{"id":1,"username":"eve","name":"Eve"}],"groups":[{"id":5,"name":"core","path":"core","full_path":"g/core"}],
	"approvers":[{"id":1,"username":"eve","name":"Eve"}],"approved_by":[{"id":1,"username":"eve","name":"Eve"}],
	"commented_by":[{"id":2,"username":"bob","name":"Bob"}],"source_rule":{"approvals_required":1}
}]}`

// TestGetRule_SendsTheRouteAndDecodesTheRule asserts that the read sends
// GET .../approval_rules/:id and keeps the overridden flag.
func TestGetRule_SendsTheRouteAndDecodesTheRule(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != ruleGetPath {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, ruleGetAnswer)
	}))
	out, err := GetRule(context.Background(), client, GetRuleInput{ProjectID: "42", MRIID: 7, ApprovalRuleID: 11})
	if err != nil {
		t.Fatalf("GetRule() unexpected error: %v", err)
	}
	if out.ID != 11 || out.Name != "Security" || out.ApprovalsRequired != 2 || !out.Overridden || len(out.EligibleApprovers) != 1 {
		t.Errorf("rule = %+v, want rule 11 as GitLab sent it", out)
	}
}

// TestGetMRSettings_SendsTheRouteAndDecodesTheRules asserts that the read
// sends GET .../approval_settings with target_branch only when given, and
// publishes each rule with who approved and who commented.
func TestGetMRSettings_SendsTheRouteAndDecodesTheRules(t *testing.T) {
	cases := []struct {
		name      string
		input     MRSettingsInput
		wantQuery string
	}{
		{name: "no branch", input: MRSettingsInput{ProjectID: "42", MRIID: 7}, wantQuery: ""},
		{name: "a branch", input: MRSettingsInput{ProjectID: "42", MRIID: 7, TargetBranch: "release"}, wantQuery: "target_branch=release"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotQuery string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != mrSettingsPath {
					testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
					return
				}
				gotQuery = r.URL.RawQuery
				testutil.RespondJSON(w, http.StatusOK, mrSettingsAnswer)
			}))
			out, err := GetMRSettings(context.Background(), client, tc.input)
			if err != nil {
				t.Fatalf("GetMRSettings() unexpected error: %v", err)
			}
			if gotQuery != tc.wantQuery {
				t.Errorf("query = %q, want %q", gotQuery, tc.wantQuery)
			}
			if !out.ApprovalRulesOverwritten || len(out.Rules) != 1 {
				t.Fatalf("settings = %+v, want one rule, overwritten", out)
			}
			r := out.Rules[0]
			if r.ID != 21 || !r.Approved || !r.CodeOwner || len(r.ApprovedBy) != 1 || len(r.CommentedBy) != 1 || r.CommentedBy[0].Username != "bob" ||
				len(r.Groups) != 1 || r.SourceRule == nil || r.SourceRule.ApprovalsRequired != 1 {
				t.Errorf("rule = %+v, want rule 21 as GitLab sent it", r)
			}
		})
	}
}

// TestRuleSettingsReads_RefusedBeforeAnyRequest asserts that a call missing an
// identifier, or with a context already canceled, is refused before anything
// reaches GitLab.
func TestRuleSettingsReads_RefusedBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name string
		ctx  func(*testing.T) context.Context
		call func(context.Context, *gitlabclient.Client) error
		want string
	}{
		{name: "rule without project", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := GetRule(ctx, client, GetRuleInput{MRIID: 7, ApprovalRuleID: 11})
			return err
		}, want: "project_id is required"},
		{name: "rule without rule", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := GetRule(ctx, client, GetRuleInput{ProjectID: "42", MRIID: 7})
			return err
		}, want: "approval_rule_id"},
		{name: "settings without merge request", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := GetMRSettings(ctx, client, MRSettingsInput{ProjectID: "42"})
			return err
		}, want: "merge_request_iid"},
		{name: "settings canceled", ctx: testutil.CancelledCtx, call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := GetMRSettings(ctx, client, MRSettingsInput{ProjectID: "42", MRIID: 7})
			return err
		}, want: context.Canceled.Error()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.ctx != nil {
				ctx = tc.ctx(t)
			}
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := tc.call(ctx, client); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

// TestRuleSettingsReads_NotFound_NamesTheLicense asserts that a 404 of either
// read names the license and the identifiers, and a server error does not.
func TestRuleSettingsReads_NotFound_NamesTheLicense(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		wantHint bool
	}{
		{name: "not found", status: http.StatusNotFound, wantHint: true},
		{name: "server error", status: http.StatusInternalServerError, wantHint: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
			}))
			_, ruleErr := GetRule(context.Background(), client, GetRuleInput{ProjectID: "42", MRIID: 7, ApprovalRuleID: 11})
			_, settingsErr := GetMRSettings(context.Background(), client, MRSettingsInput{ProjectID: "42", MRIID: 7})
			for _, err := range []error{ruleErr, settingsErr} {
				if err == nil || strings.Contains(err.Error(), hintApprovalRulesPremium) != tc.wantHint {
					t.Errorf("error = %v, want the hint %t", err, tc.wantHint)
				}
			}
		})
	}
}

// TestRuleSettingsReads_RequestNotBuilt_EndTheRead verifies a request the
// client refuses to build ends each read with that error under its own
// operation, the read's one request being the refused one.
func TestRuleSettingsReads_RequestNotBuilt_EndTheRead(t *testing.T) {
	cases := []struct {
		op, path string
		call     func(context.Context, *gitlabclient.Client) error
	}{
		{op: opApprovalRuleGet, path: ruleGetPath, call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := GetRule(ctx, client, GetRuleInput{ProjectID: "42", MRIID: 7, ApprovalRuleID: 11})
			return err
		}},
		{op: opApprovalSettingMR, path: mrSettingsPath, call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := GetMRSettings(ctx, client, MRSettingsInput{ProjectID: "42", MRIID: 7})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.op, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tc.call(t.Context(), client)
			refused.AssertOnly(t, err, http.MethodGet, tc.path)
			if err == nil || !strings.HasPrefix(err.Error(), tc.op+":") {
				t.Errorf("error = %v, want it under %q", err, tc.op)
			}
		})
	}
}

// TestGetMRSettings_NullRule_IsLeftOut asserts that a null among the rules is
// left out rather than published as an empty rule.
func TestGetMRSettings_NullRule_IsLeftOut(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"approval_rules_overwritten":false,"rules":[null,{"id":21,"name":"core"}]}`)
	}))
	out, err := GetMRSettings(t.Context(), client, MRSettingsInput{ProjectID: "42", MRIID: 7})
	if err != nil {
		t.Fatalf("GetMRSettings() unexpected error: %v", err)
	}
	if len(out.Rules) != 1 || out.Rules[0].ID != 21 {
		t.Errorf("Rules = %+v, want rule 21 alone", out.Rules)
	}
}

// TestRuleSettingsReads_PassTheCallersContext asserts that both requests carry
// the caller's context.
func TestRuleSettingsReads_PassTheCallersContext(t *testing.T) {
	t.Run("rule", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, ruleGetAnswer)
		})
		if _, err := GetRule(ctx, client, GetRuleInput{ProjectID: "42", MRIID: 7, ApprovalRuleID: 11}); !errors.Is(err, context.Canceled) {
			t.Errorf("GetRule error = %v, want context.Canceled", err)
		}
	})
	t.Run("settings", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, mrSettingsAnswer)
		})
		if _, err := GetMRSettings(ctx, client, MRSettingsInput{ProjectID: "42", MRIID: 7}); !errors.Is(err, context.Canceled) {
			t.Errorf("GetMRSettings error = %v, want context.Canceled", err)
		}
	})
}

// TestFormatMRSettingsMarkdown_RendersTheRules asserts that the card lists
// each rule with its escaped name, who approved and who commented, and that
// a merge request without rules says so.
func TestFormatMRSettingsMarkdown_RendersTheRules(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, mrSettingsAnswer)
	}))
	out, err := GetMRSettings(context.Background(), client, MRSettingsInput{ProjectID: "42", MRIID: 7})
	if err != nil {
		t.Fatalf("GetMRSettings() unexpected error: %v", err)
	}
	md := FormatMRSettingsMarkdown(out)
	for _, want := range []string{"MR Approval Settings", "Owners &#124; core", "@eve", "@bob", actionApprovalRuleGet} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown does not hold %q:\n%s", want, md)
			}
		})
	}
	if empty := FormatMRSettingsMarkdown(MRSettingsOutput{}); !strings.Contains(empty, "No approval rules apply") {
		t.Errorf("empty markdown = %q", empty)
	}
}
