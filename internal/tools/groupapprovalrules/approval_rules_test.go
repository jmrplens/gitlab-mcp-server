// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// approval_rules_test.go covers the three group approval rule handlers: the
// route, verb, query and body each sends, the rule it publishes, the
// refusals before any request, the hints GitLab's refusals carry, the
// context each request carries, and the renderings.
package groupapprovalrules

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// ruleBody is one API::Entities::GroupApprovalRule.
const ruleBody = `{"id":3,"name":"security","rule_type":"regular","approvals_required":2,` +
	`"eligible_approvers":[{"id":7,"username":"jdoe","name":"J Doe"}],"users":[{"id":7,"username":"jdoe","name":"J Doe"}],` +
	`"groups":[{"id":9,"name":"sec","full_path":"acme/sec"}],"contains_hidden_groups":false,"report_type":null,` +
	`"applies_to_all_protected_branches":true}`

// ruleRequest is what one request carried.
type ruleRequest struct {
	method, path, query, body string
}

// ruleClient answers every request with status and body and stores what the
// request carried.
func ruleClient(t *testing.T, status int, body string, got *atomic.Value) *gitlab.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		got.Store(ruleRequest{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(sent)})
		testutil.RespondJSON(w, status, body)
	}))
}

// TestApprovalRules_Routes_SendTheRequestAndPublishTheRule holds each
// handler to its route, query or body and to the rule GitLab answered.
func TestApprovalRules_Routes_SendTheRequestAndPublishTheRule(t *testing.T) {
	name := "renamed"
	tests := []struct {
		name     string
		response string
		call     func(context.Context, *gitlab.Client) (Output, error)
		want     ruleRequest
	}{
		{name: "list", response: "[" + ruleBody + "]", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
			out, err := List(ctx, c, ListInput{GroupID: "acme", Page: 2, PerPage: 5})
			if err != nil || len(out.Rules) != 1 {
				return Output{}, errors.Join(err, errors.New("no rule listed"))
			}
			return out.Rules[0], nil
		}, want: ruleRequest{method: http.MethodGet, path: "/api/v4/groups/acme/approval_rules", query: "page=2&per_page=5"}},
		{name: "create", response: ruleBody, call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
			return Create(ctx, c, CreateInput{GroupID: "acme", Name: "security", ApprovalsRequired: 2, UserIDs: []int64{7}})
		}, want: ruleRequest{method: http.MethodPost, path: "/api/v4/groups/acme/approval_rules", body: `{"name":"security","approvals_required":2,"user_ids":[7]}`}},
		{name: "update", response: ruleBody, call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
			return Update(ctx, c, UpdateInput{GroupID: "acme", ApprovalRuleID: 3, Name: &name})
		}, want: ruleRequest{method: http.MethodPut, path: "/api/v4/groups/acme/approval_rules/3", body: `{"name":"renamed"}`}},
		{name: "create with every field", response: ruleBody, call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
			return Create(ctx, c, CreateInput{GroupID: "acme", Name: "security", ApprovalsRequired: 2, RuleType: "regular", UserIDs: []int64{7}, GroupIDs: []int64{9}})
		}, want: ruleRequest{
			method: http.MethodPost, path: "/api/v4/groups/acme/approval_rules",
			body: `{"name":"security","approvals_required":2,"rule_type":"regular","user_ids":[7],"group_ids":[9]}`,
		}},
		{name: "update with every field", response: ruleBody, call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
			required, ruleType, users, groups := int64(2), "regular", []int64{7}, []int64{9}
			return Update(ctx, c, UpdateInput{
				GroupID: "acme", ApprovalRuleID: 3, Name: &name, ApprovalsRequired: &required,
				RuleType: &ruleType, UserIDs: &users, GroupIDs: &groups,
			})
		}, want: ruleRequest{
			method: http.MethodPut, path: "/api/v4/groups/acme/approval_rules/3",
			body: `{"name":"renamed","approvals_required":2,"rule_type":"regular","user_ids":[7],"group_ids":[9]}`,
		}},
		{name: "update the type alone", response: ruleBody, call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
			return Update(ctx, c, UpdateInput{GroupID: "acme", ApprovalRuleID: 3, RuleType: new("any_approver")})
		}, want: ruleRequest{method: http.MethodPut, path: "/api/v4/groups/acme/approval_rules/3", body: `{"rule_type":"any_approver"}`}},
		{name: "update to no users", response: ruleBody, call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
			return Update(ctx, c, UpdateInput{GroupID: "acme", ApprovalRuleID: 3, UserIDs: &[]int64{}})
		}, want: ruleRequest{method: http.MethodPut, path: "/api/v4/groups/acme/approval_rules/3", body: `{"user_ids":[]}`}},
		{name: "update the groups alone", response: ruleBody, call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
			return Update(ctx, c, UpdateInput{GroupID: "acme", ApprovalRuleID: 3, GroupIDs: &[]int64{9}})
		}, want: ruleRequest{method: http.MethodPut, path: "/api/v4/groups/acme/approval_rules/3", body: `{"group_ids":[9]}`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			rule, err := tt.call(t.Context(), ruleClient(t, http.StatusOK, tt.response, &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if sent := got.Load().(ruleRequest); sent.method != tt.want.method || sent.path != tt.want.path || sent.query != tt.want.query || strings.TrimSpace(sent.body) != tt.want.body {
				t.Errorf("request = %+v, want %+v", sent, tt.want)
			}
			if rule.ID != 3 || rule.ApprovalsRequired != 2 || len(rule.Groups) != 1 || rule.GroupID != "acme" || !rule.AppliesToAllProtectedBranches {
				t.Errorf("rule = %+v", rule)
			}
		})
	}
}

// TestApprovalRules_InvalidInput_IsRefusedBeforeAnyRequest holds every
// refusal the handlers make themselves to sending nothing.
func TestApprovalRules_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
		want string
	}{
		{name: "list without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := List(ctx, c, ListInput{})
			return err
		}, want: paramGroupID},
		{name: "create without a name", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{GroupID: "acme"})
			return err
		}, want: paramRuleName},
		{name: "create with negative approvals", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{GroupID: "acme", Name: "x", ApprovalsRequired: -1})
			return err
		}, want: "zero or more"},
		{name: "update without a rule", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Update(ctx, c, UpdateInput{GroupID: "acme"})
			return err
		}, want: paramRuleID},
		{name: "update that changes nothing", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Update(ctx, c, UpdateInput{GroupID: "acme", ApprovalRuleID: 3})
			return err
		}, want: "name, approvals_required, rule_type, user_ids or group_ids"},
		{name: "update with negative approvals", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Update(ctx, c, UpdateInput{GroupID: "acme", ApprovalRuleID: 3, ApprovalsRequired: new(int64(-1))})
			return err
		}, want: "approvals_required must be zero or more"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, ruleBody)
			}))
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
			if requests.Load() != 0 {
				t.Errorf("sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestApprovalRules_Refusals_CarryTheHint holds each refusal status to the
// hint that names its way out.
func TestApprovalRules_Refusals_CarryTheHint(t *testing.T) {
	tests := []struct {
		name   string
		status int
		want   string
	}{
		{name: "flag off", status: http.StatusNotFound, want: "approval_group_rules"},
		{name: "bad body", status: http.StatusBadRequest, want: "1024 characters"},
		{name: "not an owner", status: http.StatusForbidden, want: "Owner role"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			_, err := Create(t.Context(), ruleClient(t, tt.status, `{"message":"refused"}`, &got), CreateInput{GroupID: "acme", Name: "x"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one carrying %q", err, tt.want)
			}
		})
	}
}

// ruleCall is one approval rule action called with valid input, the operation
// its errors name and the request it sends.
type ruleCall struct {
	name, op, method, path string
	call                   func(context.Context, *gitlab.Client) error
}

// ruleCalls is every approval rule action.
func ruleCalls() []ruleCall {
	const route = "/api/v4/groups/acme/approval_rules"
	return []ruleCall{
		{name: "list", op: opList, method: http.MethodGet, path: route, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := List(ctx, c, ListInput{GroupID: "acme"})
			return err
		}},
		{name: "create", op: opCreate, method: http.MethodPost, path: route, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{GroupID: "acme", Name: "x"})
			return err
		}},
		{name: "update", op: opUpdate, method: http.MethodPut, path: route + "/3", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Update(ctx, c, UpdateInput{GroupID: "acme", ApprovalRuleID: 3, ApprovalsRequired: new(int64(2))})
			return err
		}},
	}
}

// TestApprovalRules_CarryTheCallersContext holds each request to the
// handler's context.
func TestApprovalRules_CarryTheCallersContext(t *testing.T) {
	for _, tt := range ruleCalls() {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, ruleBody)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestApprovalRules_OnAnEndedContext_AnswerItsErrorAlone verifies every action
// called after its context ended answers the context's error with nothing
// around it, and sends nothing.
func TestApprovalRules_OnAnEndedContext_AnswerItsErrorAlone(t *testing.T) {
	for _, tt := range ruleCalls() {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := tt.call(testutil.CancelledCtx(t), client); err == nil || err.Error() != context.Canceled.Error() {
				t.Errorf("error = %v, want %q alone", err, context.Canceled)
			}
		})
	}
}

// TestApprovalRules_RequestNotBuilt_EndsTheAction verifies a request client-go
// does not build ends the action with that error under the action's name, and
// is the only one asked for.
func TestApprovalRules_RequestNotBuilt_EndsTheAction(t *testing.T) {
	for _, tt := range ruleCalls() {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want it under %q", err, tt.op)
			}
		})
	}
}

// TestActionSpecs_EveryAction_DeclaresItsMetadata holds the three specs to
// their names, to an individual tool and the owner of their own, to the
// Premium edition, and to a usage naming the feature flag, aliases, related
// actions and a description each.
func TestActionSpecs_EveryAction_DeclaresItsMetadata(t *testing.T) {
	wantTools := map[string]string{nameList: toolList, nameCreate: toolCreate, nameUpdate: toolUpdate}
	specs := ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t)))
	if len(specs) != len(wantTools) {
		t.Fatalf("len(ActionSpecs()) = %d, want %d", len(specs), len(wantTools))
	}
	schemas := map[string]map[string]any{}
	for _, spec := range specs {
		schemas[spec.Name] = spec.Route.InputSchema
		t.Run(spec.Name, func(t *testing.T) {
			if want := wantTools[spec.Name]; want == "" || spec.IndividualTool.Name != want {
				t.Errorf("individual tool = %q, want %q", spec.IndividualTool.Name, want)
			}
			if spec.OwnerPackage != ownerPackage || spec.Edition != "premium" || spec.Destructive {
				t.Errorf("owner = %q, edition = %q, destructive = %t, want %q, premium and none destructive", spec.OwnerPackage, spec.Edition, spec.Destructive, ownerPackage)
			}
			if !strings.HasSuffix(spec.Usage, flagNote) || spec.IndividualTool.Description == "" {
				t.Errorf("usage = %q, description = %q, want both, the usage naming the feature flag", spec.Usage, spec.IndividualTool.Description)
			}
			if len(spec.Aliases) < 2 || spec.Aliases[0] != spec.IndividualTool.Name || len(spec.RelatedActions) == 0 {
				t.Errorf("aliases = %q, related = %q, want the tool's name first and at least one of each", spec.Aliases, spec.RelatedActions)
			}
			if _, taken := spec.Route.InputSchema["properties"].(map[string]any)["rule_type"]; taken != (spec.Name != nameList) {
				t.Errorf("takes rule_type = %t, want it on the two writes alone", taken)
			}
		})
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		nameCreate + ".rule_type": {"any_approver", "regular", "report_approver"},
		nameUpdate + ".rule_type": {"any_approver", "regular", "report_approver"},
	})
}
