// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// protection_rules_test.go covers the four Terraform state protection rule
// actions: the route, method and body each sends, the entity they publish,
// the refusals before any request, the hints GitLab's refusals carry and the
// context each request carries.
package terraformstates

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// ruleBody is one API::Entities::Terraform::StateProtectionRule.
const ruleBody = `{"id":1,"project_id":4,"state_name":"production","minimum_access_level_for_write":"maintainer","allowed_from":"anywhere"}`

// TestProtectionRule_Actions_SendTheirRequest holds each action to its
// method, route and body, and to the rule it publishes.
func TestProtectionRule_Actions_SendTheirRequest(t *testing.T) {
	tests := []struct {
		name   string
		status int
		answer string
		call   func(context.Context, *gitlab.Client) (int64, error)
		want   fileRequest
	}{
		{name: "list", status: http.StatusOK, answer: "[" + ruleBody + "]", call: func(ctx context.Context, c *gitlab.Client) (int64, error) {
			out, err := ListProtectionRules(ctx, c, ProtectionRuleListInput{ProjectID: "group/project"})
			if len(out.Rules) != 1 {
				return 0, err
			}
			return out.Rules[0].ID, err
		}, want: fileRequest{method: http.MethodGet, path: "/api/v4/projects/group%2Fproject/terraform/state_protection_rules"}},
		{name: "create", status: http.StatusCreated, answer: ruleBody, call: func(ctx context.Context, c *gitlab.Client) (int64, error) {
			out, err := CreateProtectionRule(ctx, c, ProtectionRuleCreateInput{ProjectID: "4", StateName: "production", MinimumAccessLevelForWrite: "maintainer"})
			return out.ID, err
		}, want: fileRequest{
			method: http.MethodPost, path: "/api/v4/projects/4/terraform/state_protection_rules",
			body: `{"state_name":"production","minimum_access_level_for_write":"maintainer"}`,
		}},
		{name: "update", status: http.StatusOK, answer: ruleBody, call: func(ctx context.Context, c *gitlab.Client) (int64, error) {
			out, err := UpdateProtectionRule(ctx, c, ProtectionRuleUpdateInput{ProjectID: "4", RuleID: 1, AllowedFrom: "ci_only"})
			return out.ID, err
		}, want: fileRequest{method: http.MethodPatch, path: "/api/v4/projects/4/terraform/state_protection_rules/1", body: `{"allowed_from":"ci_only"}`}},
		{name: "create with every field", status: http.StatusCreated, answer: ruleBody, call: func(ctx context.Context, c *gitlab.Client) (int64, error) {
			out, err := CreateProtectionRule(ctx, c, ProtectionRuleCreateInput{
				ProjectID: "4", StateName: "production", MinimumAccessLevelForWrite: "maintainer", AllowedFrom: "ci_only",
			})
			return out.ID, err
		}, want: fileRequest{
			method: http.MethodPost, path: "/api/v4/projects/4/terraform/state_protection_rules",
			body: `{"state_name":"production","minimum_access_level_for_write":"maintainer","allowed_from":"ci_only"}`,
		}},
		{name: "update with every field", status: http.StatusOK, answer: ruleBody, call: func(ctx context.Context, c *gitlab.Client) (int64, error) {
			out, err := UpdateProtectionRule(ctx, c, ProtectionRuleUpdateInput{
				ProjectID: "4", RuleID: 1, StateName: "staging", MinimumAccessLevelForWrite: "owner", AllowedFrom: "ci_only",
			})
			return out.ID, err
		}, want: fileRequest{
			method: http.MethodPatch, path: "/api/v4/projects/4/terraform/state_protection_rules/1",
			body: `{"state_name":"staging","minimum_access_level_for_write":"owner","allowed_from":"ci_only"}`,
		}},
		{name: "delete", status: http.StatusNoContent, call: func(ctx context.Context, c *gitlab.Client) (int64, error) {
			out, err := DeleteProtectionRule(ctx, c, ProtectionRuleDeleteInput{ProjectID: "4", RuleID: 1})
			if !out.Success {
				return 0, err
			}
			return 1, err
		}, want: fileRequest{method: http.MethodDelete, path: "/api/v4/projects/4/terraform/state_protection_rules/1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			id, err := tt.call(t.Context(), fileClient(t, tt.status, tt.answer, &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			sent := got.Load().(fileRequest)
			if sent.method != tt.want.method || sent.path != tt.want.path || strings.TrimSpace(sent.body) != tt.want.body {
				t.Errorf("request = %+v, want %+v", sent, tt.want)
			}
			if id != 1 {
				t.Errorf("published rule ID = %d, want 1", id)
			}
		})
	}
}

// TestProtectionRule_List_Empty_PublishesAnEmptyList holds an empty answer to
// an empty list rather than a null one, whichever way it is spelled.
func TestProtectionRule_List_Empty_PublishesAnEmptyList(t *testing.T) {
	for _, body := range []string{"[]", "null"} {
		t.Run(body, func(t *testing.T) {
			var got atomic.Value
			out, err := ListProtectionRules(t.Context(), fileClient(t, http.StatusOK, body, &got), ProtectionRuleListInput{ProjectID: "4"})
			if err != nil || out.Rules == nil || len(out.Rules) != 0 {
				t.Errorf("output = %+v, error = %v, want an empty list", out, err)
			}
		})
	}
}

// TestSendRule_BodyThatDoesNotEncode_SendsNothing holds a body the JSON
// encoder refuses to an error before any request.
func TestSendRule_BodyThatDoesNotEncode_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("sendRule() sent a request for a body that does not encode")
		w.WriteHeader(http.StatusOK)
	}))
	if err := sendRule(t.Context(), client, opRuleCreate, http.MethodPost, "projects/4/terraform/state_protection_rules", make(chan int), nil); err == nil {
		t.Error("sendRule() error = nil, want the encoding refused")
	}
}

// TestProtectionRule_Refusals_CarryTheirHints holds the flag's 404 and a
// refused value to the hints they carry, and any other status to GitLab's
// message.
func TestProtectionRule_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name   string
		status int
		want   string
	}{
		{name: "flag off", status: http.StatusNotFound, want: "protected_terraform_states"},
		{name: "bad value", status: http.StatusBadRequest, want: "minimum_access_level_for_write"},
		{name: "duplicate", status: http.StatusUnprocessableEntity, want: "one rule per state name"},
		{name: "forbidden", status: http.StatusForbidden, want: "refused by test"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			_, err := ListProtectionRules(t.Context(), fileClient(t, tt.status, `{"message":"refused by test"}`, &got), ProtectionRuleListInput{ProjectID: "4"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestProtectionRule_Refusals_SendNothing holds every refusal before a
// request to the parameter it names.
func TestProtectionRule_Refusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	tests := []struct {
		name, want string
		call       func(context.Context) error
	}{
		{name: "list without project", want: "project_id", call: func(ctx context.Context) error {
			_, err := ListProtectionRules(ctx, client, ProtectionRuleListInput{})
			return err
		}},
		{name: "create without state name", want: "state_name", call: func(ctx context.Context) error {
			_, err := CreateProtectionRule(ctx, client, ProtectionRuleCreateInput{ProjectID: "4", MinimumAccessLevelForWrite: "owner"})
			return err
		}},
		{name: "create without level", want: "minimum_access_level_for_write", call: func(ctx context.Context) error {
			_, err := CreateProtectionRule(ctx, client, ProtectionRuleCreateInput{ProjectID: "4", StateName: "s"})
			return err
		}},
		{name: "create without project", want: "project_id", call: func(ctx context.Context) error {
			_, err := CreateProtectionRule(ctx, client, ProtectionRuleCreateInput{StateName: "s", MinimumAccessLevelForWrite: "owner"})
			return err
		}},
		{name: "update without rule", want: "rule_id", call: func(ctx context.Context) error {
			_, err := UpdateProtectionRule(ctx, client, ProtectionRuleUpdateInput{ProjectID: "4"})
			return err
		}},
		{name: "delete without rule", want: "rule_id", call: func(ctx context.Context) error {
			_, err := DeleteProtectionRule(ctx, client, ProtectionRuleDeleteInput{ProjectID: "4"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(t.Context()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %s", err, tt.want)
			}
		})
	}
}

// TestProtectionRule_Requests_CarryTheCallersContext proves each action hands
// its context to the request it sends.
func TestProtectionRule_Requests_CarryTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "list", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListProtectionRules(ctx, c, ProtectionRuleListInput{ProjectID: "4"})
			return err
		}},
		{name: "create", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := CreateProtectionRule(ctx, c, ProtectionRuleCreateInput{ProjectID: "4", StateName: "s", MinimumAccessLevelForWrite: "owner"})
			return err
		}},
		{name: "update", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateProtectionRule(ctx, c, ProtectionRuleUpdateInput{ProjectID: "4", RuleID: 1})
			return err
		}},
		{name: "delete", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := DeleteProtectionRule(ctx, c, ProtectionRuleDeleteInput{ProjectID: "4", RuleID: 1})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}
