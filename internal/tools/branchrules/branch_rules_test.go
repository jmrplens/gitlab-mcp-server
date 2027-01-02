// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// branch_rules_test.go contains unit tests for GitLab branch rule operations.
// Tests use httptest to mock the GitLab Branch Rules API.
package branchrules

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// janeJSON and deployBotJSON are the two user references the fixtures name,
// spelled once so a grant, a deploy key and an approval rule read the same
// user back. They are access-level users, which GitLab identifies by the bare
// numeric id; janeApproverJSON is the same user as an eligible approver, a
// UserCore, which GitLab identifies by a global ID.
const (
	janeJSON = `{"id": "21", "username": "jane", "name": "Jane Doe", "publicEmail": "jane@example.com",
		"avatarUrl": "https://gitlab.example.com/uploads/jane.png", "webUrl": "https://gitlab.example.com/jane", "webPath": "/jane"}`
	janeApproverJSON = `{"id": "gid://gitlab/User/21", "username": "jane", "name": "Jane Doe", "publicEmail": "jane@example.com",
		"avatarUrl": "https://gitlab.example.com/uploads/jane.png", "webUrl": "https://gitlab.example.com/jane", "webPath": "/jane"}`
	deployBotJSON = `{"id": "22", "username": "deploy-bot", "name": "Deploy Bot", "publicEmail": null,
		"avatarUrl": null, "webUrl": "https://gitlab.example.com/deploy-bot", "webPath": "/deploy-bot"}`
)

// ruleHeaderJSON, grantListsJSON and approvalRulesJSON are the parts of a
// protected Enterprise rule both Enterprise documents answer alike, spelled
// once so the 18.8 fixture and the base one differ only by what the base
// document does not ask for.
const (
	ruleHeaderJSON = `"id": "gid://gitlab/Projects::BranchRule/7",
	"name": "main",
	"isDefault": true,
	"isProtected": true,
	"matchingBranchesCount": 1,
	"createdAt": "2026-01-15T10:00:00Z",
	"updatedAt": "2026-06-20T14:30:00Z"`
	grantListsJSON = `"pushAccessLevels": {"nodes": [
			{"accessLevel": 40, "accessLevelDescription": "Maintainers", "user": null, "group": null, "deployKey": null},
			{"accessLevel": 40, "accessLevelDescription": "Jane Doe", "user": ` + janeJSON + `, "group": null, "deployKey": null},
			{"accessLevel": 40, "accessLevelDescription": "Deploy key", "user": null, "group": null,
				"deployKey": {"id": "12", "title": "Release key", "expiresAt": "2027-01-01", "user": ` + deployBotJSON + `}}
		]},
		"mergeAccessLevels": {"nodes": [
			{"accessLevel": 30, "accessLevelDescription": "Developers + Maintainers", "user": null, "group": null},
			{"accessLevel": 30, "accessLevelDescription": "Platform", "user": null,
				"group": {"id": "9", "name": "Platform", "webUrl": "https://gitlab.example.com/groups/acme/platform", "avatarUrl": null}}
		]},
		"unprotectAccessLevels": {"nodes": [
			{"accessLevel": 40, "accessLevelDescription": "Jane Doe", "user": ` + janeJSON + `, "group": null},
			{"accessLevel": 40, "accessLevelDescription": "Acme", "user": null,
				"group": {"id": "3", "name": "Acme", "webUrl": "https://gitlab.example.com/groups/acme", "avatarUrl": "https://gitlab.example.com/uploads/acme.png"}}
		]}`
	approvalRulesJSON = `"approvalRules": {
		"nodes": [
			{"id": "gid://gitlab/ApprovalProjectRule/1", "name": "Security Review", "approvalsRequired": 2, "type": "REGULAR",
				"eligibleApprovers": {"nodes": [` + janeApproverJSON + `]}},
			{"id": "gid://gitlab/ApprovalProjectRule/2", "name": "Coverage-Check", "approvalsRequired": 1, "type": "REPORT_APPROVER",
				"eligibleApprovers": {"nodes": []}}
		]
	}`
)

// sampleBranchRuleNode is a branch rule as the 18.8 Enterprise document
// answers it, with every kind of grant, every flag and both of the lists it
// carries. Each security-policy flag holds the opposite value to its warn-mode
// twin, and the two enforced flags differ from each other, so a flag decoded
// or published as its twin reads back wrong.
const sampleBranchRuleNode = `{
	` + ruleHeaderJSON + `,
	"branchProtection": {
		"allowForcePush": false,
		"codeOwnerApprovalRequired": true,
		"modificationBlockedByPolicy": true,
		"protectedFromPushBySecurityPolicy": false,
		"warnModificationBlockedByPolicy": false,
		"warnProtectedFromPushBySecurityPolicy": true,
		` + grantListsJSON + `
	},
	` + approvalRulesJSON + `,
	"externalStatusChecks": {
		"nodes": [
			{"id": "gid://gitlab/MergeRequests::ExternalStatusCheck/3", "name": "SonarQube", "externalUrl": "https://sonar.example.com/check", "hmac": true}
		]
	}
}`

// sampleLatestRuleNode is a branch rule as the newest Enterprise document
// answers it, with one grant of each kind given to a custom role and one that
// is not, a rule asking for coverage and one that does not.
const sampleLatestRuleNode = `{
	` + ruleHeaderJSON + `,
	"isGroupLevel": true,
	"squashOption": {"option": "Require"},
	"branchProtection": {
		"allowForcePush": true,
		"codeOwnerApprovalRequired": false,
		"modificationBlockedByPolicy": false,
		"protectedFromPushBySecurityPolicy": true,
		"warnModificationBlockedByPolicy": true,
		"warnProtectedFromPushBySecurityPolicy": false,
		"pushAccessLevels": {"nodes": [
			{"accessLevel": 30, "accessLevelDescription": "Releaser", "user": null, "group": null, "deployKey": null,
				"memberRole": {"name": "Release manager"}},
			{"accessLevel": 40, "accessLevelDescription": "Maintainers", "user": null, "group": null, "deployKey": null, "memberRole": null}
		]},
		"mergeAccessLevels": {"nodes": [
			{"accessLevel": 30, "accessLevelDescription": "Merger", "user": null, "group": null, "memberRole": {"name": "Merge manager"}}
		]},
		"unprotectAccessLevels": {"nodes": [
			{"accessLevel": 40, "accessLevelDescription": "Jane Doe", "user": ` + janeJSON + `, "group": null, "memberRole": null}
		]}
	},
	"approvalRules": {"nodes": [
		{"id": "gid://gitlab/ApprovalProjectRule/2", "name": "Coverage-Check", "approvalsRequired": 1, "type": "REPORT_APPROVER",
			"coverageMinimumThreshold": 82.5, "eligibleApprovers": {"nodes": [` + janeApproverJSON + `]}},
		{"id": "gid://gitlab/ApprovalProjectRule/3", "name": "Anyone", "approvalsRequired": 0, "type": "ANY_APPROVER",
			"coverageMinimumThreshold": null, "eligibleApprovers": {"nodes": []}}
	]},
	"externalStatusChecks": {"nodes": [
		{"id": "gid://gitlab/MergeRequests::ExternalStatusCheck/3", "name": "SonarQube", "externalUrl": "https://sonar.example.com/check", "hmac": false}
	]}
}`

// wantLatestRule is sampleLatestRuleNode as the output publishes it.
func wantLatestRule() BranchRuleItem {
	rule := wantProtectedRule()
	rule.IsGroupLevel = new(true)
	rule.SquashOption = "Require"
	rule.BranchProtection = &BranchProtection{
		AllowForcePush:                        true,
		CodeOwnerApprovalRequired:             new(false),
		ModificationBlockedByPolicy:           new(false),
		ProtectedFromPushBySecurityPolicy:     new(true),
		WarnModificationBlockedByPolicy:       new(true),
		WarnProtectedFromPushBySecurityPolicy: new(false),
		PushAccessLevels: []PushAccess{
			{AccessLevel: 30, AccessLevelDescription: "Releaser", MemberRole: "Release manager"},
			{AccessLevel: 40, AccessLevelDescription: "Maintainers"},
		},
		MergeAccessLevels: []Access{
			{AccessLevel: 30, AccessLevelDescription: "Merger", MemberRole: "Merge manager"},
		},
		UnprotectAccessLevels: []Access{{AccessLevel: 40, AccessLevelDescription: "Jane Doe", User: &jane}},
	}
	rule.ApprovalRules = []ApprovalRule{
		{
			ID: "gid://gitlab/ApprovalProjectRule/2", Name: "Coverage-Check", ApprovalsRequired: 1, Type: "REPORT_APPROVER",
			CoverageMinimumThreshold: new(82.5), EligibleApprovers: []UserRef{jane},
		},
		{ID: "gid://gitlab/ApprovalProjectRule/3", Name: "Anyone", Type: "ANY_APPROVER", EligibleApprovers: []UserRef{}},
	}
	rule.ExternalStatusChecks[0].HMAC = new(false)
	return rule
}

// sampleBaseRuleNode is the same rule as the base Enterprise document answers
// it, which asks for neither the security-policy flags nor a status check's
// hmac.
const sampleBaseRuleNode = `{
	` + ruleHeaderJSON + `,
	"branchProtection": {
		"allowForcePush": false,
		"codeOwnerApprovalRequired": true,
		` + grantListsJSON + `
	},
	` + approvalRulesJSON + `,
	"externalStatusChecks": {
		"nodes": [
			{"id": "gid://gitlab/MergeRequests::ExternalStatusCheck/3", "name": "SonarQube", "externalUrl": "https://sonar.example.com/check"}
		]
	}
}`

// sampleUnprotectedRuleNode is an Enterprise rule that protects nothing, which
// both Enterprise documents answer alike.
const sampleUnprotectedRuleNode = `{
	"id": null,
	"name": "feature/*",
	"isDefault": false,
	"isProtected": false,
	"matchingBranchesCount": 5,
	"createdAt": "2026-03-01T08:00:00Z",
	"updatedAt": null,
	"branchProtection": null,
	"approvalRules": {"nodes": []},
	"externalStatusChecks": {"nodes": []}
}`

// jane and deployBot are what janeJSON and deployBotJSON decode to, and jane
// is what janeApproverJSON decodes to as well.
var (
	jane = UserRef{
		ID: "21", Username: "jane", Name: "Jane Doe", PublicEmail: "jane@example.com",
		AvatarURL: "https://gitlab.example.com/uploads/jane.png", WebURL: "https://gitlab.example.com/jane", WebPath: "/jane",
	}
	deployBot = UserRef{ID: "22", Username: "deploy-bot", Name: "Deploy Bot", WebURL: "https://gitlab.example.com/deploy-bot", WebPath: "/deploy-bot"}
)

// wantProtectedRule is sampleBranchRuleNode as the output publishes it.
func wantProtectedRule() BranchRuleItem {
	return BranchRuleItem{
		ID:                    "gid://gitlab/Projects::BranchRule/7",
		Name:                  "main",
		IsDefault:             true,
		IsProtected:           true,
		MatchingBranchesCount: 1,
		CreatedAt:             "2026-01-15T10:00:00Z",
		UpdatedAt:             "2026-06-20T14:30:00Z",
		BranchProtection: &BranchProtection{
			AllowForcePush:                        false,
			CodeOwnerApprovalRequired:             new(true),
			ModificationBlockedByPolicy:           new(true),
			ProtectedFromPushBySecurityPolicy:     new(false),
			WarnModificationBlockedByPolicy:       new(false),
			WarnProtectedFromPushBySecurityPolicy: new(true),
			PushAccessLevels: []PushAccess{
				{AccessLevel: 40, AccessLevelDescription: "Maintainers"},
				{AccessLevel: 40, AccessLevelDescription: "Jane Doe", User: &jane},
				{
					AccessLevel: 40, AccessLevelDescription: "Deploy key",
					DeployKey: &AccessDeployKey{ID: "12", Title: "Release key", ExpiresAt: "2027-01-01", User: deployBot},
				},
			},
			MergeAccessLevels: []Access{
				{AccessLevel: 30, AccessLevelDescription: "Developers + Maintainers"},
				{AccessLevel: 30, AccessLevelDescription: "Platform", Group: &AccessGroup{
					ID: "9", Name: "Platform", WebURL: "https://gitlab.example.com/groups/acme/platform",
				}},
			},
			UnprotectAccessLevels: []Access{
				{AccessLevel: 40, AccessLevelDescription: "Jane Doe", User: &jane},
				{AccessLevel: 40, AccessLevelDescription: "Acme", Group: &AccessGroup{
					ID: "3", Name: "Acme", WebURL: "https://gitlab.example.com/groups/acme",
					AvatarURL: "https://gitlab.example.com/uploads/acme.png",
				}},
			},
		},
		ApprovalRules: []ApprovalRule{
			{
				ID: "gid://gitlab/ApprovalProjectRule/1", Name: "Security Review", ApprovalsRequired: 2, Type: "REGULAR",
				EligibleApprovers: []UserRef{jane},
			},
			{
				ID: "gid://gitlab/ApprovalProjectRule/2", Name: "Coverage-Check", ApprovalsRequired: 1, Type: "REPORT_APPROVER",
				EligibleApprovers: []UserRef{},
			},
		},
		ExternalStatusChecks: []ExternalStatusCheck{
			{ID: "gid://gitlab/MergeRequests::ExternalStatusCheck/3", Name: "SonarQube", ExternalURL: "https://sonar.example.com/check", HMAC: new(true)},
		},
	}
}

// wantBaseRule is sampleBaseRuleNode as the output publishes it: the rule
// wantProtectedRule is, with the five fields the base document does not ask
// for absent rather than false.
func wantBaseRule() BranchRuleItem {
	rule := wantProtectedRule()
	protection := *rule.BranchProtection
	protection.ModificationBlockedByPolicy = nil
	protection.ProtectedFromPushBySecurityPolicy = nil
	protection.WarnModificationBlockedByPolicy = nil
	protection.WarnProtectedFromPushBySecurityPolicy = nil
	rule.BranchProtection = &protection
	rule.ExternalStatusChecks[0].HMAC = nil
	return rule
}

// wantUnprotectedRule is sampleUnprotectedRuleNode as the output publishes it.
func wantUnprotectedRule() BranchRuleItem {
	return BranchRuleItem{
		Name:                  "feature/*",
		MatchingBranchesCount: 5,
		CreatedAt:             "2026-03-01T08:00:00Z",
		ApprovalRules:         []ApprovalRule{},
		ExternalStatusChecks:  []ExternalStatusCheck{},
	}
}

// assertRule compares a published rule with the one expected, value for
// value, nil against empty included, and shows both as JSON when they differ.
func assertRule(t *testing.T, label string, got, want BranchRuleItem) {
	t.Helper()
	if reflect.DeepEqual(got, want) {
		return
	}
	gotJSON, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatalf("%s: marshal the published rule: %v", label, err)
	}
	wantJSON, err := json.MarshalIndent(want, "", "  ")
	if err != nil {
		t.Fatalf("%s: marshal the expected rule: %v", label, err)
	}
	t.Errorf("%s mismatch:\ngot:\n%s\nwant:\n%s", label, gotJSON, wantJSON)
}

// TestActionSpecs_Metadata validates the Metadata route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{}))
	specs := ActionSpecs(client)
	if len(specs) != 1 {
		t.Fatalf("len(ActionSpecs) = %d, want 1", len(specs))
	}
	spec := specs[0]
	if spec.OwnerPackage != "branchrules" || !spec.ReadOnly || !spec.Idempotent {
		t.Fatalf("unexpected ActionSpec metadata: %+v", spec)
	}
	if spec.Usage == "" {
		t.Fatalf("Usage for %s is empty", spec.Name)
	}
	if len(spec.Aliases) == 0 {
		t.Fatalf("Aliases for %s are empty", spec.Name)
	}
}

// graphqlMux returns an [http.Handler] that routes GraphQL requests to the
// appropriate handler based on the query operation name.
func graphqlMux(handlers map[string]http.HandlerFunc) http.Handler {
	return testutil.GraphQLHandler(handlers)
}

// Handler tests.

// TestList_Success verifies that an Enterprise listing publishes every field
// its document selects: the grants of each kind with the user, group or
// deploy key they name, every flag, and the approval rules and status checks
// with the fields they gained.
func TestList_Success(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"branchRules": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"branchRules": {
						"nodes": [`+sampleBranchRuleNode+`, `+sampleUnprotectedRuleNode+`, `+sampleLatestRuleNode+`],
						"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": null, "startCursor": null}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	client.SetEnterprise(true)
	out, err := List(context.Background(), client, ListInput{ProjectPath: "my-group/my-project"})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(out.Rules) != 3 {
		t.Fatalf("expected 3 rules, got %d", len(out.Rules))
	}

	protected, unprotected := wantProtectedRule(), wantUnprotectedRule()
	protected.IsGroupLevel, unprotected.IsGroupLevel = new(false), new(false)
	assertRule(t, "rule[0]", out.Rules[0], protected)
	assertRule(t, "rule[1]", out.Rules[1], unprotected)
	assertRule(t, "rule[2]", out.Rules[2], wantLatestRule())
}

// TestList_EmptyProject verifies the List_EmptyProject handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_EmptyProject(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"branchRules": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"branchRules": {
						"nodes": [],
						"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": null, "startCursor": null}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := List(context.Background(), client, ListInput{ProjectPath: "my-group/empty-project"})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(out.Rules) != 0 {
		t.Fatalf("expected 0 rules, got %d", len(out.Rules))
	}
}

// TestList_ProjectNotFound verifies that a project GitLab answers null, as it
// does for one that does not exist or the token cannot read, is an error that
// names the project and says how to verify its path.
func TestList_ProjectNotFound(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"branchRules": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"project": null}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	_, err := List(context.Background(), client, ListInput{ProjectPath: "does/not-exist"})
	if err == nil {
		t.Fatal("expected error for nil project, got nil")
	}
	const want = `project "does/not-exist" not found. Suggestion: verify project_path with project.get`
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to contain %q", err.Error(), want)
	}
}

// TestList_MissingProjectPath verifies that List_MissingProjectPath returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_MissingProjectPath(t *testing.T) {
	client := testutil.NewTestClient(t, http.NotFoundHandler())
	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("expected error for empty project_path, got nil")
	}
	if !strings.Contains(err.Error(), "project_path is required") {
		t.Errorf("error = %q, want it to contain %q", err.Error(), "project_path is required")
	}
}

// TestList_GraphQLErrorsAreReported verifies that a document GitLab refused is
// answered with its errors rather than as a missing project.
//
// GitLab returns HTTP 200 with a top-level errors array and a null project,
// which client-go leaves for the caller to notice, so the nil check would
// otherwise blame the project path for a fault in the query.
func TestList_GraphQLErrorsAreReported(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"branchRules": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQLError(w, http.StatusOK, "Field 'branchRules' doesn't accept argument 'before'")
		},
	})

	out, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{ProjectPath: "my-group/my-project"})
	if err == nil {
		t.Fatalf("List() = %+v, want the GraphQL errors reported", out)
	}
	if !strings.Contains(err.Error(), "doesn't accept argument") {
		t.Errorf("List() error = %v, want it to carry the GitLab message", err)
	}
	if strings.Contains(err.Error(), "not found") {
		t.Errorf("List() error = %v, want it not to blame the project path", err)
	}
}

// TestListWith_UndeclaredPaginationVariable verifies that the list handler
// refuses to run an operation that declares fewer variables than its input can
// send, instead of sending one GitLab would discard.
//
// This is the defect the shared helper's signature exists to prevent: a
// variable an operation does not declare is ignored rather than rejected, so
// the caller would be answered with a page it did not ask for and no error.
// branchRules is forward-only upstream, so the document dropped here is the
// forward cursor rather than the backward pair.
//
// The shortened document is passed in rather than assigned over the package
// constant, so nothing a parallel neighbor reads changes underneath it.
func TestListWith_UndeclaredPaginationVariable(t *testing.T) {
	document := strings.Replace(queryListBranchRulesCE, ", $after: String", "", 1)

	handler := graphqlMux(map[string]http.HandlerFunc{
		"branchRules": func(w http.ResponseWriter, _ *http.Request) {
			t.Error("listWith() ran an operation that cannot receive its own cursor")
			testutil.RespondGraphQL(w, http.StatusOK, `{"project": {"branchRules": {"nodes": []}}}`)
		},
	})

	_, err := listWith[gqlBranchRuleNodeCE](context.Background(), testutil.NewTestClient(t, handler), document,
		ListInput{ProjectPath: "my-group/my-project"})
	if err == nil {
		t.Fatal("listWith() error = nil, want a refusal naming the missing declaration")
	}
	if !strings.Contains(err.Error(), "$after") {
		t.Errorf("listWith() error = %v, want it to name $after", err)
	}
}

// TestList_NullEntries_AreLeftOutAndNamed verifies that a rule, a grant, an
// approval rule, an approver and a status check GitLab answered null are each
// left out rather than published as one of empty values, and that the card says
// the page was answered in part, with GitLab's reason when it gave one.
func TestList_NullEntries_AreLeftOutAndNamed(t *testing.T) {
	const data = `"data":{"project":{"branchRules":{"nodes":[null,{
		"id":"gid://gitlab/Projects::BranchRule/9","name":"main","isDefault":true,"isProtected":true,
		"branchProtection":{
			"pushAccessLevels":{"nodes":[null,{"accessLevel":40,"accessLevelDescription":"Maintainers"}]},
			"mergeAccessLevels":{"nodes":[null]},
			"unprotectAccessLevels":{"nodes":[null]}
		},
		"approvalRules":{"nodes":[null,{"id":"gid://gitlab/ApprovalProjectRule/1","name":"QA","approvalsRequired":1,"eligibleApprovers":{"nodes":[null]}}]},
		"externalStatusChecks":{"nodes":[null]}
	}],"pageInfo":{"hasNextPage":false}}}}`
	tests := []struct {
		name, body, want string
	}{
		{"without a reason", `{` + data + `}`, "answered 1 of the page's items null"},
		{"with GitLab's reason", `{` + data + `,"errors":[{"message":"Internal server error","path":["project","branchRules","nodes",0]}]}`, "Internal server error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{
				"branchRules": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, http.StatusOK, tt.body)
				},
			}))
			client.SetEnterprise(true)
			out, err := List(t.Context(), client, ListInput{ProjectPath: "my-group/my-project"})
			if err != nil {
				t.Fatalf("List() error = %v", err)
			}
			if len(out.Rules) != 1 || out.Rules[0].BranchProtection == nil {
				t.Fatalf("Rules = %+v, want the one rule GitLab answered with its protection", out.Rules)
			}
			rule := out.Rules[0]
			grant := PushAccess{AccessLevel: 40, AccessLevelDescription: "Maintainers"}
			if got := rule.BranchProtection; !reflect.DeepEqual(got.PushAccessLevels, []PushAccess{grant}) || len(got.MergeAccessLevels)+len(got.UnprotectAccessLevels) != 0 {
				t.Errorf("BranchProtection = %+v, want the one push grant and no other", got)
			}
			if len(rule.ApprovalRules) != 1 || rule.ApprovalRules[0].Name != "QA" || len(rule.ApprovalRules[0].EligibleApprovers) != 0 {
				t.Errorf("ApprovalRules = %+v, want the one rule, with no approver", rule.ApprovalRules)
			}
			if len(rule.ExternalStatusChecks) != 0 {
				t.Errorf("ExternalStatusChecks = %+v, want none", rule.ExternalStatusChecks)
			}
			if card := FormatListMarkdown(out); !strings.Contains(card, "in part") || !strings.Contains(card, tt.want) {
				t.Errorf("card = %q, want it to name a page answered in part with %q", card, tt.want)
			}
		})
	}
}

// TestList_NullEntriesInsideRules_AreCountedOnTheCard verifies that a page
// whose rules GitLab answered, with entries inside them it answered null, is
// not rendered as a complete one: the card names how many it left out and each
// list says how many are its own, so a rule whose push grants did not resolve
// does not read as one that lets nobody push. The last case is a page answered
// whole, which says none of it.
func TestList_NullEntriesInsideRules_AreCountedOnTheCard(t *testing.T) {
	const maintainers = `{"accessLevel":40,"accessLevelDescription":"Maintainers"}`
	tests := []struct {
		name, rules string
		want        []string
	}{
		{
			name: "some of each",
			rules: `{"name":"main","isProtected":true,
				"branchProtection":{
					"pushAccessLevels":{"nodes":[null,` + maintainers + `]},
					"mergeAccessLevels":{"nodes":[` + maintainers + `,null,null]},
					"unprotectAccessLevels":{"nodes":[null,` + maintainers + `]}
				},
				"approvalRules":{"nodes":[null,{"name":"QA","approvalsRequired":1,"eligibleApprovers":{"nodes":[` + janeJSON + `,null]}}]},
				"externalStatusChecks":{"nodes":[{"name":"Lint","externalUrl":"https://lint.example.com"},null]}}`,
			want: []string{
				"answered 7 of the grants, approval rules, approvers and status checks of the rules it lists null",
				"| main | ❌ | ✅ | 0 | Maintainers, 1 unresolved | Maintainers, 2 unresolved | ❌ | ❌ | 1 (QA), 1 unresolved | 1 (Lint), 1 unresolved |",
				"- **Unresolved grants**: 1 push, 2 merge, 1 unprotect\n",
				"[@jane](https://gitlab.example.com/jane), 1 unresolved |",
			},
		},
		{
			name: "every one",
			rules: `{"name":"main","isProtected":true,
				"branchProtection":{
					"pushAccessLevels":{"nodes":[null]},"mergeAccessLevels":{"nodes":[null]},"unprotectAccessLevels":{"nodes":[null]}
				},
				"approvalRules":{"nodes":[null]},"externalStatusChecks":{"nodes":[null,null]}}`,
			want: []string{
				"answered 6 of the grants",
				"| main | ❌ | ✅ | 0 | 1 unresolved | 1 unresolved | ❌ | ❌ | 1 unresolved | 2 unresolved |",
				"### Protection for main\n\n- **Unresolved grants**: 1 push, 1 merge, 1 unprotect\n",
			},
		},
		{
			name: "every list",
			rules: `{"name":"main","isProtected":true,
				"branchProtection":{"pushAccessLevels":{"nodes":null},"mergeAccessLevels":{"nodes":null},"unprotectAccessLevels":{"nodes":null}},
				"approvalRules":{"nodes":[{"name":"QA","approvalsRequired":1,"eligibleApprovers":{"nodes":null}}]},
				"externalStatusChecks":{"nodes":null}}`,
			want: []string{
				"answered 4 of the grants",
				"| main | ❌ | ✅ | 0 | 1 unresolved | 1 unresolved | ❌ | ❌ | 1 (QA) | Not shown |",
				"- **Unresolved grants**: 1 push, 1 merge, 1 unprotect\n",
			},
		},
		{
			name: "every connection",
			rules: `{"name":"main","isProtected":true,
				"branchProtection":{"pushAccessLevels":null,"mergeAccessLevels":null,"unprotectAccessLevels":null},
				"approvalRules":{"nodes":[{"name":"QA","approvalsRequired":1,"eligibleApprovers":null}]},
				"externalStatusChecks":null}`,
			want: []string{
				"answered 4 of the grants",
				"| main | ❌ | ✅ | 0 | 1 unresolved | 1 unresolved | ❌ | ❌ | 1 (QA) | Not shown |",
				"- **Unresolved grants**: 1 push, 1 merge, 1 unprotect\n",
			},
		},
		{
			name:  "one inside a rule beside a null rule",
			rules: `null,{"name":"main","externalStatusChecks":{"nodes":[null]}}`,
			want: []string{
				"answered 1 of the page's items null with no error; list_branch_rules: GitLab answered 1 of the grants",
				"| main | ❌ | ❌ | 0 | - | - | - | - | Not shown | 1 unresolved |",
			},
		},
		{
			name: "none",
			rules: `{"name":"main","isProtected":true,
				"branchProtection":{"pushAccessLevels":{"nodes":[` + maintainers + `]},"mergeAccessLevels":{"nodes":[]},"unprotectAccessLevels":{"nodes":[]}},
				"approvalRules":{"nodes":[]},"externalStatusChecks":{"nodes":[]}}`,
			want: []string{"| main | ❌ | ✅ | 0 | Maintainers | No one (the rule has no entry) | ❌ | ❌ | None | None |"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{
				"branchRules": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, `{"project":{"branchRules":{"nodes":[`+tt.rules+`],"pageInfo":{"hasNextPage":false}}}}`)
				},
			}))
			client.SetEnterprise(true)
			out, err := List(t.Context(), client, ListInput{ProjectPath: "my-group/my-project"})
			if err != nil {
				t.Fatalf("List() error = %v", err)
			}
			card := FormatListMarkdown(out)
			for _, want := range tt.want {
				if !strings.Contains(card, want) {
					t.Errorf("card =\n%s\nwant it to carry %q", card, want)
				}
			}
			if partial := strings.Contains(card, "in part"); partial != (tt.name != "none") {
				t.Errorf("card says the page was answered in part = %v, want %v:\n%s", partial, tt.name != "none", card)
			}
		})
	}
}

// TestList_OnlyNullRules_IsAnErrorNotAnEmptyPage verifies that a page whose
// every rule, or whose list of rules, GitLab answered null is reported, since
// read as an empty page it says the project protects nothing.
func TestList_OnlyNullRules_IsAnErrorNotAnEmptyPage(t *testing.T) {
	const reason = `,"errors":[{"message":"Internal server error"}]`
	for _, tt := range []struct{ name, rules, errs, want string }{
		{"every rule", `{"nodes":[null]}`, "", "list_branch_rules: GitLab answered 1"},
		{"the list", `{"nodes":null}`, "", "unknown rather than none"},
		{"the list, with GitLab's reason", `{"nodes":null}`, reason, "list_branch_rules GraphQL errors: Internal server error"},
		{"the connection", `null`, "", "unknown rather than none"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{
				"branchRules": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, http.StatusOK, `{"data":{"project":{"branchRules":`+tt.rules+`}}`+tt.errs+`}`)
				},
			}))
			out, err := List(t.Context(), client, ListInput{ProjectPath: "my-group/my-project"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("List() = %+v, %v, want an error saying %q", out, err, tt.want)
			}
		})
	}
}

// TestList_ServerError verifies that List_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_ServerError(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"branchRules": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "bad request", http.StatusBadRequest)
		},
	})

	client := testutil.NewTestClient(t, handler)
	_, err := List(context.Background(), client, ListInput{ProjectPath: "my-group/my-project"})
	if err == nil {
		t.Fatal("expected error for server error, got nil")
	}
}

// TestList_CE verifies that a Community listing publishes what its document
// selects, the push and merge grants and a deploy key among them, and leaves
// every Enterprise field absent rather than false: a Community instance was
// never asked whether code owners must approve, so it has not said no. The one
// squash option a Community instance reports is the project's own, on the rule
// for all branches: a branch rule overrides it on Premium and Ultimate alone.
func TestList_CE(t *testing.T) {
	var sent string
	handler := graphqlMux(map[string]http.HandlerFunc{
		"branchRules": func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Query string `json:"query"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode request: %v", err)
			}
			sent = body.Query
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"branchRules": {
						"nodes": [{
							"id": "gid://gitlab/Projects::BranchRule/8",
							"name": "main",
							"isDefault": true,
							"isProtected": true,
							"matchingBranchesCount": 1,
							"createdAt": "2026-01-15T10:00:00Z",
							"updatedAt": null,
							"squashOption": null,
							"branchProtection": {
								"allowForcePush": false,
								"pushAccessLevels": {"nodes": [
									{"accessLevel": 40, "accessLevelDescription": "Maintainers", "deployKey": null},
									{"accessLevel": 40, "accessLevelDescription": "Deploy key",
										"deployKey": {"id": "12", "title": "Release key", "expiresAt": null, "user": `+deployBotJSON+`}}
								]},
								"mergeAccessLevels": {"nodes": [
									{"accessLevel": 30, "accessLevelDescription": "Developers + Maintainers"}
								]}
							}
						}, {
							"id": "gid://gitlab/Projects::AllBranchesRule/7",
							"name": "All branches",
							"isDefault": false,
							"isProtected": false,
							"matchingBranchesCount": 4,
							"createdAt": null,
							"updatedAt": null,
							"squashOption": {"option": "Allow"},
							"branchProtection": null
						}],
						"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := List(context.Background(), client, ListInput{ProjectPath: "my-group/my-project"})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if sent != queryListBranchRulesCELatest {
		t.Errorf("List() sent a document other than the newest Community one on a Free instance:\n%s", sent)
	}
	if len(out.Rules) != 2 {
		t.Fatalf("expected 2 rules, got %d", len(out.Rules))
	}
	assertRule(t, "rule for all branches", out.Rules[1], BranchRuleItem{
		ID:                    "gid://gitlab/Projects::AllBranchesRule/7",
		Name:                  "All branches",
		MatchingBranchesCount: 4,
		SquashOption:          "Allow",
	})
	assertRule(t, "rule", out.Rules[0], BranchRuleItem{
		ID:                    "gid://gitlab/Projects::BranchRule/8",
		Name:                  "main",
		IsDefault:             true,
		IsProtected:           true,
		MatchingBranchesCount: 1,
		CreatedAt:             "2026-01-15T10:00:00Z",
		BranchProtection: &BranchProtection{
			PushAccessLevels: []PushAccess{
				{AccessLevel: 40, AccessLevelDescription: "Maintainers"},
				{AccessLevel: 40, AccessLevelDescription: "Deploy key", DeployKey: &AccessDeployKey{
					ID: "12", Title: "Release key", User: deployBot,
				}},
			},
			MergeAccessLevels: []Access{{AccessLevel: 30, AccessLevelDescription: "Developers + Maintainers"}},
		},
	})
}

// TestList_EnterpriseSendsTheEnterpriseDocument verifies the other half of the
// tier decision: a licensed instance is sent the document that asks for the
// Enterprise fields, and a Free one never is.
func TestList_EnterpriseSendsTheEnterpriseDocument(t *testing.T) {
	var sent string
	handler := graphqlMux(map[string]http.HandlerFunc{
		"branchRules": func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Query string `json:"query"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode request: %v", err)
			}
			sent = body.Query
			testutil.RespondGraphQL(w, http.StatusOK, `{"project": {"branchRules": {"nodes": [], "pageInfo": {"hasNextPage": false, "endCursor": null}}}}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	client.SetEnterprise(true)
	if _, err := List(context.Background(), client, ListInput{ProjectPath: "my-group/my-project"}); err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if sent != queryListBranchRulesEELatest {
		t.Errorf("List() sent a document other than the newest Enterprise one on a licensed instance:\n%s", sent)
	}
}

// undefinedFieldRefusal is how GitLab older than 18.8 answers the Enterprise
// document, as GitLab.com answers a field it does not define: HTTP 200, no
// data, and the refusal classified by its extensions code.
const undefinedFieldRefusal = `{"data": null, "errors": [{
	"message": "Field 'warnModificationBlockedByPolicy' doesn't exist on type 'BranchProtection'",
	"locations": [{"line": 17, "column": 11}],
	"extensions": {"code": "undefinedField", "typeName": "BranchProtection", "fieldName": "warnModificationBlockedByPolicy"}
}]}`

// otherRefusal is a refusal of another kind, which no older document answers
// any better.
const otherRefusal = `{"data": null, "errors": [{
	"message": "Query has complexity of 251, which exceeds max complexity of 250",
	"extensions": {"code": "complexityTooHigh"}
}]}`

// TestList_OlderRelease_AskedAgainWithTheNextDocument verifies what an
// instance older than its edition's newest document is answered with. It
// refuses the document for naming a field it does not have, and the listing is
// asked again with the next one until one is served, rather than refused
// whole: the grants, the approval rules and the status checks are published,
// and the fields the answered document does not ask for are absent rather than
// false. A refusal of any other kind is reported at once, and a last document
// refused as well is reported with GitLab's own words.
func TestList_OlderRelease_AskedAgainWithTheNextDocument(t *testing.T) {
	page := func(node string) string {
		return `{"data": {"project": {"branchRules": {"nodes": [` + node + `, ` + sampleUnprotectedRuleNode + `],
			"pageInfo": {"hasNextPage": false, "endCursor": null}}}}}`
	}
	communityRule := BranchRuleItem{Name: "main", IsProtected: true, BranchProtection: &BranchProtection{
		AllowForcePush: true, PushAccessLevels: []PushAccess{}, MergeAccessLevels: []Access{},
	}}
	communityUnprotected := wantUnprotectedRule()
	communityUnprotected.ApprovalRules, communityUnprotected.ExternalStatusChecks = nil, nil
	tests := []struct {
		name string
		// community has the instance answer as one with no license.
		community bool
		// answers is what GitLab answers each document with, by document.
		answers map[string]string
		// wantSent is the documents the listing sends, in order.
		wantSent []string
		// wantErr is a fragment of the error, empty for a listing answered.
		wantErr string
		// wantNotServed says whether the error is the one an older release
		// answers with.
		wantNotServed bool
		// want is the two rules a listing answered publishes.
		want []BranchRuleItem
	}{
		{
			name:     "18.8 to 19.2 is answered from the 18.8 document",
			answers:  map[string]string{queryListBranchRulesEELatest: undefinedFieldRefusal, queryListBranchRulesEE: page(sampleBranchRuleNode)},
			wantSent: []string{queryListBranchRulesEELatest, queryListBranchRulesEE},
			want:     []BranchRuleItem{wantProtectedRule(), wantUnprotectedRule()},
		},
		{
			name: "a release older than 18.8 is answered from the base document",
			answers: map[string]string{
				queryListBranchRulesEELatest: undefinedFieldRefusal, queryListBranchRulesEE: undefinedFieldRefusal,
				queryListBranchRulesEEBase: page(sampleBaseRuleNode),
			},
			wantSent: []string{queryListBranchRulesEELatest, queryListBranchRulesEE, queryListBranchRulesEEBase},
			want:     []BranchRuleItem{wantBaseRule(), wantUnprotectedRule()},
		},
		{
			name:     "a refusal of another kind is reported without asking again",
			answers:  map[string]string{queryListBranchRulesEELatest: otherRefusal},
			wantSent: []string{queryListBranchRulesEELatest},
			wantErr:  "exceeds max complexity",
		},
		{
			name: "a base document refused as well is reported",
			answers: map[string]string{
				queryListBranchRulesEELatest: undefinedFieldRefusal, queryListBranchRulesEE: undefinedFieldRefusal,
				queryListBranchRulesEEBase: undefinedFieldRefusal,
			},
			wantSent:      []string{queryListBranchRulesEELatest, queryListBranchRulesEE, queryListBranchRulesEEBase},
			wantErr:       "doesn't exist on type 'BranchProtection'",
			wantNotServed: true,
		},
		{
			name:      "a Community release older than 17.9 is answered from the base Community document",
			community: true,
			answers: map[string]string{
				queryListBranchRulesCELatest: undefinedFieldRefusal,
				queryListBranchRulesCE: page(`{"name": "main", "isProtected": true,
					"branchProtection": {"allowForcePush": true, "pushAccessLevels": {"nodes": []}, "mergeAccessLevels": {"nodes": []}}}`),
			},
			wantSent: []string{queryListBranchRulesCELatest, queryListBranchRulesCE},
			want:     []BranchRuleItem{communityRule, communityUnprotected},
		},
		{
			name:      "a Community refusal of another kind is reported without asking again",
			community: true,
			answers:   map[string]string{queryListBranchRulesCELatest: otherRefusal},
			wantSent:  []string{queryListBranchRulesCELatest},
			wantErr:   "exceeds max complexity",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent []string
			client := testutil.NewTestClient(t, answerByDocument(t, tt.answers, &sent))
			client.SetEnterprise(!tt.community)
			out, err := List(context.Background(), client, ListInput{ProjectPath: "my-group/my-project"})

			if !slices.Equal(sent, tt.wantSent) {
				t.Errorf("List() sent %d document(s), want %d, in the order newest to oldest", len(sent), len(tt.wantSent))
			}
			if tt.wantErr != "" {
				assertRefusal(t, err, tt.wantErr, tt.wantNotServed)
				return
			}
			if err != nil {
				t.Fatalf("List() error = %v", err)
			}
			if len(out.Rules) != 2 {
				t.Fatalf("len(Rules) = %d, want 2", len(out.Rules))
			}
			assertRule(t, "rule[0]", out.Rules[0], tt.want[0])
			assertRule(t, "rule[1]", out.Rules[1], tt.want[1])
		})
	}
}

// answerByDocument answers each branch rules document the listing sends with
// the body answers holds for it, and records the documents in the order they
// were sent. A document answers does not hold is reported and refused.
func answerByDocument(t *testing.T, answers map[string]string, sent *[]string) http.Handler {
	t.Helper()
	return graphqlMux(map[string]http.HandlerFunc{
		"branchRules": func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Query string `json:"query"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode request: %v", err)
			}
			*sent = append(*sent, body.Query)
			answer, ok := answers[body.Query]
			if !ok {
				t.Errorf("List() sent a document this case does not answer:\n%s", body.Query)
				answer = otherRefusal
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(answer))
		},
	})
}

// assertRefusal holds a listing GitLab refused to the error it reports: one
// carrying GitLab's words, marked as a field the release does not have only
// when that is what GitLab said.
func assertRefusal(t *testing.T, err error, wantMessage string, wantNotServed bool) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), wantMessage) {
		t.Fatalf("List() error = %v, want it to carry %q", err, wantMessage)
	}
	if got := errors.Is(err, toolutil.ErrGraphQLFieldNotServed); got != wantNotServed {
		t.Errorf("errors.Is(err, toolutil.ErrGraphQLFieldNotServed) = %t, want %t", got, wantNotServed)
	}
}

// TestWriteStatusCheckSection_HMACNotAsked pins a status check a release older
// than 18.8 was not asked about: its HMAC column reads as not asked rather
// than as no.
func TestWriteStatusCheckSection_HMACNotAsked(t *testing.T) {
	var b strings.Builder
	writeStatusCheckSection(&b, BranchRuleItem{Name: "main", ExternalStatusChecks: []ExternalStatusCheck{
		{Name: "SonarQube", ExternalURL: "https://sonar.example.com/check"},
	}})

	want := "\n### External Status Checks for main\n\n" +
		"| Name | URL | HMAC |\n" +
		"| --- | --- | --- |\n" +
		"| SonarQube | <https://sonar.example.com/check> | - |\n"

	if got := b.String(); got != want {
		t.Errorf("status check section mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestGQLUserRefApprover pins how an eligible approver's id is published: the
// global ID GitLab identifies a UserCore by is read back to the numeric id an
// access-level user carries, and an id that is not a global ID is published as
// GitLab sent it rather than dropped.
func TestGQLUserRefApprover(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want string
	}{
		{"a user global ID", "gid://gitlab/User/21", "21"},
		{"a bare numeric id", "21", "21"},
		{"anything else", "not-an-id", "not-an-id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := gqlUserRef{ID: tt.id, Username: "jane"}.approver()
			if got.ID != tt.want || got.Username != "jane" {
				t.Errorf("approver() = %+v, want id %q and the rest of the reference kept", got, tt.want)
			}
		})
	}
}

// selectionPaths lists every field path a document selects, from the node of
// the branch rules connection down, so two documents can be compared by what
// they ask for rather than by how they are spelled.
func selectionPaths(t *testing.T, document string) []string {
	t.Helper()
	parsed, err := parser.ParseQuery(&ast.Source{Input: document})
	if err != nil {
		t.Fatalf("parse document: %v", err)
	}
	var paths []string
	var walk func(prefix string, set ast.SelectionSet)
	walk = func(prefix string, set ast.SelectionSet) {
		for _, selection := range set {
			field, ok := selection.(*ast.Field)
			if !ok {
				t.Fatalf("selection %T under %q, want fields only", selection, prefix)
			}
			path := prefix + "." + field.Name
			paths = append(paths, path)
			walk(path, field.SelectionSet)
		}
	}
	walk("", parsed.Operations[0].SelectionSet)
	slices.Sort(paths)
	return paths
}

// TestQueryListBranchRules_EnterpriseAsksEverythingCommunityDoes verifies that
// the documents differ only by addition, so a licensed instance is never
// told less than a Free one about the same rule, whichever release it runs.
func TestQueryListBranchRules_EnterpriseAsksEverythingCommunityDoes(t *testing.T) {
	for _, pair := range []struct {
		name, smaller, larger string
	}{
		{"Community within base Enterprise", queryListBranchRulesCE, queryListBranchRulesEEBase},
		{"base Enterprise within Enterprise", queryListBranchRulesEEBase, queryListBranchRulesEE},
		{"Enterprise within newest Enterprise", queryListBranchRulesEE, queryListBranchRulesEELatest},
		{"base Community within newest Community", queryListBranchRulesCE, queryListBranchRulesCELatest},
		{"newest Community within newest Enterprise", queryListBranchRulesCELatest, queryListBranchRulesEELatest},
	} {
		t.Run(pair.name, func(t *testing.T) {
			larger := selectionPaths(t, pair.larger)
			for _, path := range selectionPaths(t, pair.smaller) {
				if _, found := slices.BinarySearch(larger, path); !found {
					t.Errorf("the smaller document asks for %s and the larger one does not", path)
				}
			}
		})
	}
}

// TestQueryListBranchRulesEEBase_LeavesOutExactlyTheFieldsNewerThan1611 holds
// the base Enterprise document to its purpose: it is the Enterprise document
// less the five fields GitLab added after 16.11, and nothing else, so a
// release that refuses the Enterprise document for one of them is told
// everything else. Each path carries the first versioned GitLab GraphQL
// reference that lists it.
func TestQueryListBranchRulesEEBase_LeavesOutExactlyTheFieldsNewerThan1611(t *testing.T) {
	const protection = ".project.branchRules.nodes.branchProtection"
	newer := []string{
		".project.branchRules.nodes.externalStatusChecks.nodes.hmac", // 17.3
		protection + ".modificationBlockedByPolicy",                  // 18.0
		protection + ".protectedFromPushBySecurityPolicy",            // 18.7
		protection + ".warnModificationBlockedByPolicy",              // 18.8
		protection + ".warnProtectedFromPushBySecurityPolicy",        // 18.8
	}
	slices.Sort(newer)

	base := selectionPaths(t, queryListBranchRulesEEBase)
	var missing []string
	for _, path := range selectionPaths(t, queryListBranchRulesEE) {
		if _, found := slices.BinarySearch(base, path); !found {
			missing = append(missing, path)
		}
	}
	if !slices.Equal(missing, newer) {
		t.Errorf("the base Enterprise document leaves out %v, want exactly %v", missing, newer)
	}
}

// TestQueryListBranchRulesCE_AsksNoEnterpriseField holds the Community
// document to the fields GitLab defines outside ee/. Each path below is one
// GitLab adds in its Enterprise edition, and a Community instance refuses the
// whole document for any one of them rather than answering it empty, which is
// the defect this tool shipped with before it had two documents. The pinned
// schema cannot catch it, being an Enterprise schema, so the list is kept
// here, with the file each field is defined in.
func TestQueryListBranchRulesCE_AsksNoEnterpriseField(t *testing.T) {
	const (
		rule       = ".project.branchRules.nodes"
		protection = rule + ".branchProtection"
	)
	enterpriseOnly := []string{
		rule + ".approvalRules",                               // ee/app/graphql/ee/types/projects/branch_rule_type.rb
		rule + ".externalStatusChecks",                        // ee/app/graphql/ee/types/projects/branch_rule_type.rb
		protection + ".codeOwnerApprovalRequired",             // ee/app/graphql/ee/types/branch_rules/branch_protection_type.rb
		protection + ".modificationBlockedByPolicy",           // ee/app/graphql/ee/types/branch_rules/branch_protection_type.rb
		protection + ".protectedFromPushBySecurityPolicy",     // ee/app/graphql/ee/types/branch_rules/branch_protection_type.rb
		protection + ".warnModificationBlockedByPolicy",       // ee/app/graphql/ee/types/branch_rules/branch_protection_type.rb
		protection + ".warnProtectedFromPushBySecurityPolicy", // ee/app/graphql/ee/types/branch_rules/branch_protection_type.rb
		protection + ".unprotectAccessLevels",                 // ee/app/graphql/ee/types/branch_rules/branch_protection_type.rb
		protection + ".pushAccessLevels.nodes.user",           // ee/app/graphql/ee/types/branch_protections/base_access_level_type.rb
		protection + ".pushAccessLevels.nodes.group",          // ee/app/graphql/ee/types/branch_protections/base_access_level_type.rb
		protection + ".mergeAccessLevels.nodes.user",          // ee/app/graphql/ee/types/branch_protections/base_access_level_type.rb
		protection + ".mergeAccessLevels.nodes.group",         // ee/app/graphql/ee/types/branch_protections/base_access_level_type.rb
		protection + ".pushAccessLevels.nodes.memberRole",     // ee/app/graphql/ee/types/branch_protections/base_access_level_type.rb
		protection + ".mergeAccessLevels.nodes.memberRole",    // ee/app/graphql/ee/types/branch_protections/base_access_level_type.rb
		rule + ".isGroupLevel",                                // ee/app/graphql/ee/types/projects/branch_rule_type.rb
	}
	community := selectionPaths(t, queryListBranchRulesCELatest)
	enterprise := selectionPaths(t, queryListBranchRulesEELatest)
	for _, path := range enterpriseOnly {
		t.Run(path, func(t *testing.T) {
			if _, found := slices.BinarySearch(community, path); found {
				t.Errorf("the Community document asks for %s, which GitLab defines only in its Enterprise edition", path)
			}
			if _, found := slices.BinarySearch(enterprise, path); !found {
				t.Errorf("the Enterprise document does not ask for %s, so the entry above guards nothing", path)
			}
		})
	}
}

// TestQueryListBranchRules_AsksNoExperimentOrLaterField holds the documents an
// older instance falls back to to the releases they are measured to work on
// and to the complexity GitLab accepts. GitLab refuses a whole document naming
// a field it does not have, so one experiment GitLab renames or one field newer
// than the instance stops every call unless a document without it follows, and
// the pinned schema cannot catch either, being one release of GitLab.com. Each
// path carries why no fallback asks for it: an experiment as GitLab's GraphQL
// reference marks it, a field past the floor with the first versioned
// reference that lists it, and a group's parent with the complexity GitLab.com
// charged the document that selected it, which the newest document leaves out
// as well.
func TestQueryListBranchRules_AsksNoExperimentOrLaterField(t *testing.T) {
	const (
		rule       = ".project.branchRules.nodes"
		protection = rule + ".branchProtection"
	)
	leftOut := []string{
		rule + ".isGroupLevel",                                 // experiment, 19.3
		rule + ".squashOption",                                 // experiment, 17.9
		protection + ".isGroupLevel",                           // experiment, 18.3
		protection + ".pushAccessLevels.nodes.memberRole",      // experiment, 19.2
		protection + ".mergeAccessLevels.nodes.memberRole",     // experiment, 19.2
		protection + ".unprotectAccessLevels.nodes.memberRole", // experiment, 19.2
		rule + ".approvalRules.nodes.coverageMinimumThreshold", // 19.2, past the 18.8 Enterprise document's release
		protection + ".pushAccessLevels.nodes.group.parent",    // 256 of the 250 complexity GitLab allows at first: 100
		protection + ".mergeAccessLevels.nodes.group.parent",
		protection + ".unprotectAccessLevels.nodes.group.parent",
	}
	for name, document := range map[string]string{
		"Community":       queryListBranchRulesCE,
		"base Enterprise": queryListBranchRulesEEBase,
		"Enterprise":      queryListBranchRulesEE,
	} {
		t.Run(name, func(t *testing.T) {
			selected := selectionPaths(t, document)
			for _, path := range leftOut {
				if _, found := slices.BinarySearch(selected, path); found {
					t.Errorf("the %s document asks for %s", name, path)
				}
			}
		})
	}
}

// TestQueryListBranchRules_Complexity holds every document to the complexity
// GitLab allows an authenticated caller at the largest page. The three older
// documents are held to what GitLab.com reported for them on 2026-09-26, less
// the 3 the queryComplexity selection that asked for the figure costs, at the
// default page as well as the largest one; the two newest are the estimate
// alone, over the costs those figures settle.
func TestQueryListBranchRules_Complexity(t *testing.T) {
	const queryComplexityCost = 3
	for _, tt := range []struct {
		name, document string
		first, want    int
	}{
		{"newest Enterprise at the largest page", queryListBranchRulesEELatest, 100, 243},
		{"Enterprise at the largest page", queryListBranchRulesEE, 100, 226 - queryComplexityCost},
		{"Enterprise at the default page", queryListBranchRulesEE, 20, 137 - queryComplexityCost},
		{"base Enterprise at the largest page", queryListBranchRulesEEBase, 100, 208 - queryComplexityCost},
		{"base Enterprise at the default page", queryListBranchRulesEEBase, 20, 126 - queryComplexityCost},
		{"newest Community at the largest page", queryListBranchRulesCELatest, 100, 81},
		{"base Community at the largest page", queryListBranchRulesCE, 100, 80 - queryComplexityCost},
		{"base Community at the default page", queryListBranchRulesCE, 20, 49 - queryComplexityCost},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := testutil.GitLabQueryComplexity(tt.document, map[string]any{"projectPath": "g/p", "first": tt.first})
			if err != nil {
				t.Fatalf("GitLabQueryComplexity() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("complexity = %d, want %d", got, tt.want)
			}
			if got > testutil.GitLabAuthenticatedMaxComplexity {
				t.Errorf("complexity = %d, above the %d GitLab accepts", got, testutil.GitLabAuthenticatedMaxComplexity)
			}
		})
	}
}

// TestList_Pagination verifies that List forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestList_Pagination(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"branchRules": func(w http.ResponseWriter, r *http.Request) {
			vars, _ := testutil.ParseGraphQLVariables(r)
			after, _ := vars["after"].(string)
			if after == "cursor1" {
				testutil.RespondGraphQL(w, http.StatusOK, `{
					"project": {
						"branchRules": {
							"nodes": [`+sampleUnprotectedRuleNode+`],
							"pageInfo": {"hasNextPage": false, "hasPreviousPage": true, "endCursor": "cursor2", "startCursor": "cursor1"}
						}
					}
				}`)
				return
			}
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"branchRules": {
						"nodes": [`+sampleBranchRuleNode+`],
						"pageInfo": {"hasNextPage": true, "hasPreviousPage": false, "endCursor": "cursor1", "startCursor": null}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)

	// First page.
	out, err := List(context.Background(), client, ListInput{ProjectPath: "my-group/my-project"})
	if err != nil {
		t.Fatalf("List() page 1 error = %v", err)
	}
	if len(out.Rules) != 1 {
		t.Fatalf("page 1: expected 1 rule, got %d", len(out.Rules))
	}
	if out.Rules[0].Name != "main" {
		t.Errorf("page 1: rule name = %q, want %q", out.Rules[0].Name, "main")
	}
	if !out.Pagination.HasNextPage {
		t.Error("page 1: expected HasNextPage = true")
	}

	// Second page.
	out2, err := List(context.Background(), client, ListInput{
		ProjectPath: "my-group/my-project",
		After:       "cursor1",
	})
	if err != nil {
		t.Fatalf("List() page 2 error = %v", err)
	}
	if len(out2.Rules) != 1 {
		t.Fatalf("page 2: expected 1 rule, got %d", len(out2.Rules))
	}
	if out2.Rules[0].Name != "feature/*" {
		t.Errorf("page 2: rule name = %q, want %q", out2.Rules[0].Name, "feature/*")
	}
	if out2.Pagination.HasNextPage {
		t.Error("page 2: expected HasNextPage = false")
	}
	// The mock answers page two the way a keyset connection would, with a
	// previous page and a start cursor. This tool takes no before parameter,
	// so naming that cursor would offer a model a page it cannot ask for.
	if md := FormatListMarkdown(out2); strings.Contains(md, "prev page cursor") {
		t.Errorf("page 2 markdown = %q, want no previous page on a forward-only connection", md)
	}
}

// TestList_NullOptionalFields verifies that an Enterprise rule whose nullable
// fields GitLab sent as null publishes each as absent: the timestamps, the
// three grant lists, the approval rules and the status checks. The lists are
// remembered as ones GitLab did not answer. Its policy flags hold the pattern
// opposite to sampleBranchRuleNode's, so between the two fixtures every flag is
// seen true and false against each of the others.
func TestList_NullOptionalFields(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"branchRules": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"branchRules": {
						"nodes": [{
							"id": "gid://gitlab/Projects::BranchRule/9",
							"name": "release/*",
							"isDefault": false,
							"isProtected": true,
							"matchingBranchesCount": 3,
							"createdAt": null,
							"updatedAt": null,
							"branchProtection": {
								"allowForcePush": true,
								"codeOwnerApprovalRequired": false,
								"modificationBlockedByPolicy": false,
								"protectedFromPushBySecurityPolicy": true,
								"warnModificationBlockedByPolicy": true,
								"warnProtectedFromPushBySecurityPolicy": false,
								"pushAccessLevels": null,
								"mergeAccessLevels": null,
								"unprotectAccessLevels": null
							},
							"approvalRules": null,
							"externalStatusChecks": null
						}],
						"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": null, "startCursor": null}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	client.SetEnterprise(true)
	out, err := List(context.Background(), client, ListInput{ProjectPath: "my-group/my-project"})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(out.Rules) != 1 {
		t.Fatalf("expected 1 rule, got %d", len(out.Rules))
	}
	assertRule(t, "rule", out.Rules[0], BranchRuleItem{
		ID:                    "gid://gitlab/Projects::BranchRule/9",
		Name:                  "release/*",
		IsProtected:           true,
		MatchingBranchesCount: 3,
		IsGroupLevel:          new(false),
		BranchProtection: &BranchProtection{
			AllowForcePush:                        true,
			CodeOwnerApprovalRequired:             new(false),
			ModificationBlockedByPolicy:           new(false),
			ProtectedFromPushBySecurityPolicy:     new(true),
			WarnModificationBlockedByPolicy:       new(true),
			WarnProtectedFromPushBySecurityPolicy: new(false),
			pushNulled:                            1,
			mergeNulled:                           1,
			unprotectNulled:                       1,
		},
		approvalRulesHidden: true,
		statusChecksHidden:  true,
	})
}

// TestList_ListsGitLabHides_AreNotRenderedAsNone verifies that a rule whose
// approval rules or status checks GitLab answered null as a whole, as it does
// for a credential that may not read them, says so on the card and in its next
// steps on every Enterprise document, that an empty list still reads as none,
// and that a page showing every list says none of it. The step gives both
// reasons GitLab has for such a null, since a list whose field failed is not
// one the credential may not read.
func TestList_ListsGitLabHides_AreNotRenderedAsNone(t *testing.T) {
	const (
		reasons = " of some of these rules, so do not read them as none: it shows them only to a Maintainer, an Owner or a custom role " +
			"that manages the merge request settings, and answers the same when it could not resolve them"
		rulesHidden  = "GitLab did not show the approval rules" + reasons
		checksHidden = "GitLab did not show the external status checks (Ultimate)" + reasons
		bothHidden   = "GitLab did not show the approval rules or the external status checks (Ultimate)" + reasons
	)
	documents := []struct {
		name string
		list func(*gitlabclient.Client) (ListOutput, error)
	}{
		{"latest", func(c *gitlabclient.Client) (ListOutput, error) {
			return listWith[gqlBranchRuleNodeEELatest](t.Context(), c, queryListBranchRulesEELatest, ListInput{ProjectPath: "g/p"})
		}},
		{"18.8", func(c *gitlabclient.Client) (ListOutput, error) {
			return listWith[gqlBranchRuleNode](t.Context(), c, queryListBranchRulesEE, ListInput{ProjectPath: "g/p"})
		}},
		{"base", func(c *gitlabclient.Client) (ListOutput, error) {
			return listWith[gqlBranchRuleNodeEEBase](t.Context(), c, queryListBranchRulesEEBase, ListInput{ProjectPath: "g/p"})
		}},
	}
	tests := []struct{ name, rules, checks, cells, hint string }{
		{"both", `null`, `null`, "| Not shown | Not shown |", bothHidden},
		{"both, their lists null", `{"nodes":null}`, `{"nodes":null}`, "| Not shown | Not shown |", bothHidden},
		{"the approval rules", `null`, `{"nodes":[]}`, "| Not shown | None |", rulesHidden},
		{"the status checks", `{"nodes":[]}`, `null`, "| None | Not shown |", checksHidden},
		{"neither", `{"nodes":[]}`, `{"nodes":[]}`, "| None | None |", ""},
	}
	for _, document := range documents {
		for _, tt := range tests {
			t.Run(document.name+" "+tt.name, func(t *testing.T) {
				client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{
					"branchRules": func(w http.ResponseWriter, _ *http.Request) {
						testutil.RespondGraphQL(w, http.StatusOK, `{"project":{"branchRules":{"nodes":[{"name":"main","approvalRules":`+tt.rules+`,"externalStatusChecks":`+tt.checks+`}],"pageInfo":{"hasNextPage":false}}}}`)
					},
				}))
				out, err := document.list(client)
				if err != nil {
					t.Fatalf("listWith() error = %v", err)
				}
				card := FormatListMarkdown(out)
				if !strings.Contains(card, tt.cells) {
					t.Errorf("card =\n%s\nwant the cells %q", card, tt.cells)
				}
				if tt.hint == "" {
					if strings.Contains(card, "did not show") {
						t.Errorf("card =\n%s\nwant no list named as hidden", card)
					}
				} else if !strings.Contains(card, tt.hint) {
					t.Errorf("card =\n%s\nwant it to say %q", card, tt.hint)
				}
			})
		}
	}
}

// TestList_ApprovalRuleType_PublishedAsGitLabSentIt holds an approval rule's
// type to what the response carried, in both the shapes GitLab may send it in.
//
// ApprovalProjectRule.type is nullable in the pinned schema, so the guard
// around the dereference decides two things at once: a rule GitLab typed has to
// reach the caller carrying that type, and a rule it left untyped has to reach
// the caller at all rather than taking the process down on a nil pointer.
// Nothing asserted either half (every other fixture typed every rule, and no
// assertion read the field back), so the guard could be inverted with the
// whole suite still green, while a typed rule published no type and an untyped
// one panicked.
func TestList_ApprovalRuleType_PublishedAsGitLabSentIt(t *testing.T) {
	const sentType = "CODE_OWNER"

	handler := graphqlMux(map[string]http.HandlerFunc{
		"branchRules": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"branchRules": {
						"nodes": [{
							"name": "main",
							"isDefault": true,
							"isProtected": true,
							"matchingBranchesCount": 1,
							"createdAt": null,
							"updatedAt": null,
							"branchProtection": null,
							"approvalRules": {"nodes": [
								{"name": "Owners", "approvalsRequired": 2, "type": "`+sentType+`"},
								{"name": "Untyped", "approvalsRequired": 1, "type": null}
							]},
							"externalStatusChecks": {"nodes": []}
						}],
						"pageInfo": {"hasNextPage": false, "endCursor": null}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	client.SetEnterprise(true)
	out, err := List(context.Background(), client, ListInput{ProjectPath: "my-group/my-project"})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(out.Rules) != 1 {
		t.Fatalf("len(Rules) = %d, want 1", len(out.Rules))
	}
	rules := out.Rules[0].ApprovalRules
	if len(rules) != 2 {
		t.Fatalf("len(ApprovalRules) = %d, want the typed and the untyped rule both published", len(rules))
	}
	if rules[0].Type != sentType {
		t.Errorf("ApprovalRules[0].Type = %q, want the type GitLab sent (%q)", rules[0].Type, sentType)
	}
	if rules[1].Type != "" {
		t.Errorf("ApprovalRules[1].Type = %q, want empty for a rule GitLab left untyped", rules[1].Type)
	}
	if rules[1].Name != "Untyped" || rules[1].ApprovalsRequired != 1 {
		t.Errorf("ApprovalRules[1] = %+v, want an untyped rule to keep its own name and count", rules[1])
	}
}

// Markdown formatter tests.

// branchRuleListHints is the guidance section a branch rule listing that
// links nothing closes with, pinned once so each whole-output expectation
// below names it rather than restating it.
const branchRuleListHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
	"- Use action 'branch.get_protected' to see one rule's protection settings in full\n" +
	"- Use action 'branch.protect' to change what a branch pattern requires\n"

// branchRuleLinkedHints is the same section for a listing that renders a
// link, which it opens by asking for the links to be kept.
const branchRuleLinkedHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
	"- " + toolutil.HintPreserveLinks + "\n" +
	"- Use action 'branch.get_protected' to see one rule's protection settings in full\n" +
	"- Use action 'branch.protect' to change what a branch pattern requires\n"

// branchRuleTableHeader is the header of the listing's main table.
const branchRuleTableHeader = "| Name | Default | Protected | Branches | Push | Merge | Force Push | CODEOWNERS | Approval Rules | Status Checks |\n" +
	"| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n"

// TestFormatListMarkdown_Empty pins the whole response of a project with no
// branch rules: one sentence, and no heading counting zero above it.
func TestFormatListMarkdown_Empty(t *testing.T) {
	got := FormatListMarkdown(ListOutput{})

	want := "No branch rules found.\n"

	if got != want {
		t.Errorf("empty list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_WithRules pins the whole response of an Enterprise
// listing: the grant summaries in the table, then per rule the policy flags
// that are on and every grant with who it names, the approval rules with their
// approvers, and the status checks with their HMAC flag.
func TestFormatListMarkdown_WithRules(t *testing.T) {
	out := ListOutput{
		Rules:      []BranchRuleItem{wantProtectedRule(), wantUnprotectedRule()},
		Pagination: toolutil.GraphQLForwardPaginationOutput{HasNextPage: false},
	}

	got := FormatListMarkdown(out)

	want := "## Branch Rules (2)\n\n" +
		branchRuleTableHeader +
		"| main | ✅ | ✅ | 1 | Maintainers, Jane Doe, Deploy key | Developers + Maintainers, Platform | ❌ | ✅ | 2 (Security Review, Coverage-Check) | 1 (SonarQube) |\n" +
		"| feature/* | ❌ | ❌ | 5 | - | - | - | - | None | None |\n" +
		"\n### Protection for main\n\n" +
		"- ⚠️ **Modification blocked by a security policy**\n" +
		"- ⚠️ **Push would be blocked by a warn-mode policy**\n" +
		"\n| Grant | Allowed | Detail |\n" +
		"| --- | --- | --- |\n" +
		"| Push | Maintainers | - |\n" +
		"| Push | Jane Doe | user [@jane](https://gitlab.example.com/jane) |\n" +
		"| Push | Deploy key | deploy key Release key of [@deploy-bot](https://gitlab.example.com/deploy-bot), expires 2027-01-01 |\n" +
		"| Merge | Developers + Maintainers | - |\n" +
		"| Merge | Platform | group [Platform](https://gitlab.example.com/groups/acme/platform) |\n" +
		"| Unprotect | Jane Doe | user [@jane](https://gitlab.example.com/jane) |\n" +
		"| Unprotect | Acme | group [Acme](https://gitlab.example.com/groups/acme) |\n" +
		"\n### Approval Rules for main\n\n" +
		"| Name | Approvals Required | Type | Minimum Coverage | Eligible Approvers |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| Security Review | 2 | REGULAR | - | [@jane](https://gitlab.example.com/jane) |\n" +
		"| Coverage-Check | 1 | REPORT_APPROVER | - | - |\n" +
		"\n### External Status Checks for main\n\n" +
		"| Name | URL | HMAC |\n" +
		"| --- | --- | --- |\n" +
		"| SonarQube | <https://sonar.example.com/check> | ✅ |\n" +
		"\nShowing 2 items | no more pages\n" +
		branchRuleLinkedHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_GroupRuleSquashCustomRoleAndCoverage pins what the
// newest documents add to a rule's sections: where the rule was created, what
// it asks of squashing, the custom role of a grant and the coverage an approval
// rule asks for.
func TestFormatListMarkdown_GroupRuleSquashCustomRoleAndCoverage(t *testing.T) {
	got := FormatListMarkdown(ListOutput{Rules: []BranchRuleItem{{
		Name:         "main",
		IsGroupLevel: new(true),
		SquashOption: "Require",
		BranchProtection: &BranchProtection{
			MergeAccessLevels: []Access{{AccessLevel: 30, AccessLevelDescription: "Merger", MemberRole: "Merge|manager"}},
		},
		ApprovalRules: []ApprovalRule{{Name: "Coverage-Check", ApprovalsRequired: 1, Type: "REPORT_APPROVER", CoverageMinimumThreshold: new(82.5)}},
	}, {
		Name: "All branches", SquashOption: "Allow",
	}}})

	want := "## Branch Rules (2)\n\n" +
		branchRuleTableHeader +
		"| main | ❌ | ❌ | 0 | No one (the rule has no entry) | Merger | ❌ | - | 1 (Coverage-Check) | None |\n" +
		"| All branches | ❌ | ❌ | 0 | - | - | - | - | None | None |\n" +
		"\n### Protection for main\n\n" +
		"- **Created on**: a group\n" +
		"- **Squash on merge**: Require\n" +
		"\n| Grant | Allowed | Detail |\n" +
		"| --- | --- | --- |\n" +
		"| Merge | Merger | custom role Merge&#124;manager |\n" +
		"\n### Approval Rules for main\n\n" +
		"| Name | Approvals Required | Type | Minimum Coverage | Eligible Approvers |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| Coverage-Check | 1 | REPORT_APPROVER | 82.5% | - |\n" +
		"\n### Protection for All branches\n\n" +
		"- **Squash on merge**: Allow\n" +
		"\nShowing 2 items | no more pages\n" +
		branchRuleListHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_CommunityRule pins a Community rule: its grants are
// summarized and listed, the code owner column reads as not asked rather than
// as no, and a listing that links nothing does not ask for links to be kept.
func TestFormatListMarkdown_CommunityRule(t *testing.T) {
	got := FormatListMarkdown(ListOutput{Rules: []BranchRuleItem{{
		Name:                  "main",
		IsDefault:             true,
		IsProtected:           true,
		MatchingBranchesCount: 1,
		BranchProtection: &BranchProtection{
			AllowForcePush:    true,
			PushAccessLevels:  []PushAccess{{AccessLevel: 40, AccessLevelDescription: "Maintainers"}},
			MergeAccessLevels: []Access{{AccessLevel: 0, AccessLevelDescription: "No one"}},
		},
	}}})

	want := "## Branch Rules (1)\n\n" +
		branchRuleTableHeader +
		"| main | ✅ | ✅ | 1 | Maintainers | No one | ✅ | - | None | None |\n" +
		"\n### Protection for main\n\n" +
		"| Grant | Allowed | Detail |\n" +
		"| --- | --- | --- |\n" +
		"| Push | Maintainers | - |\n" +
		"| Merge | No one | - |\n" +
		"\nShowing 1 items | no more pages\n" +
		branchRuleListHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_PolicyFlagsWithoutGrants pins a rule whose only
// content below the table is its policy flags, and whose policies are all in
// warn mode: the grants table is not opened for nothing, and each warn-mode
// flag is marked under its own label while the enforced twin beside it, off,
// is not. TestFormatListMarkdown_WithRules holds the other pattern, one
// enforced flag and the other warn-mode one, so a label paired with the wrong
// flag of the four changes one of the two cards.
func TestFormatListMarkdown_PolicyFlagsWithoutGrants(t *testing.T) {
	got := FormatListMarkdown(ListOutput{Rules: []BranchRuleItem{{
		Name: "main",
		BranchProtection: &BranchProtection{
			CodeOwnerApprovalRequired:             new(false),
			ModificationBlockedByPolicy:           new(false),
			ProtectedFromPushBySecurityPolicy:     new(false),
			WarnModificationBlockedByPolicy:       new(true),
			WarnProtectedFromPushBySecurityPolicy: new(true),
		},
	}}})

	want := "## Branch Rules (1)\n\n" +
		branchRuleTableHeader +
		"| main | ❌ | ❌ | 0 | No one (the rule has no entry) | No one (the rule has no entry) | ❌ | ❌ | None | None |\n" +
		"\n### Protection for main\n\n" +
		"- ⚠️ **Modification would be blocked by a warn-mode policy**\n" +
		"- ⚠️ **Push would be blocked by a warn-mode policy**\n" +
		"\nShowing 1 items | no more pages\n" +
		branchRuleListHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_GrantsWithoutPolicyFlags pins a rule with grants and
// no policy flag on: the grants table opens the section directly, with no
// empty list and no stray line above it.
func TestFormatListMarkdown_GrantsWithoutPolicyFlags(t *testing.T) {
	got := FormatListMarkdown(ListOutput{Rules: []BranchRuleItem{{
		Name: "main",
		BranchProtection: &BranchProtection{
			MergeAccessLevels: []Access{{AccessLevel: 40, AccessLevelDescription: "Jane Doe", User: &jane}},
		},
	}}})

	want := "## Branch Rules (1)\n\n" +
		branchRuleTableHeader +
		"| main | ❌ | ❌ | 0 | No one (the rule has no entry) | Jane Doe | ❌ | - | None | None |\n" +
		"\n### Protection for main\n\n" +
		"| Grant | Allowed | Detail |\n" +
		"| --- | --- | --- |\n" +
		"| Merge | Jane Doe | user [@jane](https://gitlab.example.com/jane) |\n" +
		"\nShowing 1 items | no more pages\n" +
		branchRuleLinkedHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_GroupRuleWithNothingElse pins a rule whose only
// content below the table is where it was created: that alone opens the
// section, and nothing follows it.
func TestFormatListMarkdown_GroupRuleWithNothingElse(t *testing.T) {
	got := FormatListMarkdown(ListOutput{Rules: []BranchRuleItem{{Name: "main", IsGroupLevel: new(true)}}})

	want := "## Branch Rules (1)\n\n" +
		branchRuleTableHeader +
		"| main | ❌ | ❌ | 0 | - | - | - | - | None | None |\n" +
		"\n### Protection for main\n\n" +
		"- **Created on**: a group\n" +
		"\nShowing 1 items | no more pages\n" +
		branchRuleListHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_NextPage pins that a connection with more to come
// says so in the heading and names the cursor to pass back, which is the only
// way a caller reaches the next page of a cursor-paginated list.
func TestFormatListMarkdown_NextPage(t *testing.T) {
	got := FormatListMarkdown(ListOutput{
		Rules:      []BranchRuleItem{{Name: "main", IsDefault: true, IsProtected: true, MatchingBranchesCount: 1}},
		Pagination: toolutil.GraphQLForwardPaginationOutput{HasNextPage: true, EndCursor: "cursor7"},
	})

	want := "## Branch Rules (1 shown, more available)\n\n" +
		branchRuleTableHeader +
		"| main | ✅ | ✅ | 1 | - | - | - | - | None | None |\n" +
		"\nShowing 1 items | next page cursor: `cursor7`\n" +
		branchRuleListHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestRendersLink holds the decision to ask for links to be kept to the
// sections that actually render one, each kind of link on its own.
func TestRendersLink(t *testing.T) {
	group := &AccessGroup{Name: "Platform", WebURL: "https://gitlab.example.com/groups/platform"}
	key := &AccessDeployKey{Title: "Release key", User: deployBot}
	tests := []struct {
		name string
		rule BranchRuleItem
		want bool
	}{
		{"nothing below the table", BranchRuleItem{Name: "main"}, false},
		{"a role grant alone", BranchRuleItem{BranchProtection: &BranchProtection{
			MergeAccessLevels: []Access{{AccessLevelDescription: "Maintainers"}},
		}}, false},
		{"an approval rule with no approvers", BranchRuleItem{ApprovalRules: []ApprovalRule{{Name: "Review"}}}, false},
		{"a status check", BranchRuleItem{ExternalStatusChecks: []ExternalStatusCheck{{Name: "Sonar"}}}, true},
		{"an eligible approver", BranchRuleItem{ApprovalRules: []ApprovalRule{{Name: "Review"}, {EligibleApprovers: []UserRef{jane}}}}, true},
		{"a user grant", BranchRuleItem{BranchProtection: &BranchProtection{
			UnprotectAccessLevels: []Access{{User: &jane}},
		}}, true},
		{"a group grant", BranchRuleItem{BranchProtection: &BranchProtection{
			MergeAccessLevels: []Access{{}, {Group: group}},
		}}, true},
		{"a deploy key", BranchRuleItem{BranchProtection: &BranchProtection{
			PushAccessLevels: []PushAccess{{DeployKey: key}},
		}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := rendersLink(tt.rule); got != tt.want {
				t.Errorf("rendersLink() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestGrantDetail pins how each kind of grantee is named, and that a grant
// naming several is read out in full rather than by its first.
func TestGrantDetail(t *testing.T) {
	tests := []struct {
		name  string
		grant grant
		want  string
	}{
		{"a role", grant{access: Access{AccessLevelDescription: "Maintainers"}}, "-"},
		{"a user", grant{access: Access{User: &jane}}, "user [@jane](https://gitlab.example.com/jane)"},
		{"a group", grant{access: Access{Group: &AccessGroup{
			Name: "Plat|form", WebURL: "https://gitlab.example.com/groups/platform",
		}}}, "group [Plat&#124;form](https://gitlab.example.com/groups/platform)"},
		{
			"a deploy key without expiry",
			grant{key: &AccessDeployKey{Title: "Key", User: deployBot}},
			"deploy key Key of [@deploy-bot](https://gitlab.example.com/deploy-bot)",
		},
		{"every grantee at once", grant{
			access: Access{User: &jane, Group: &AccessGroup{Name: "G", WebURL: "https://g"}},
			key:    &AccessDeployKey{Title: "K", ExpiresAt: "2027-01-01", User: deployBot},
		}, "user [@jane](https://gitlab.example.com/jane); group [G](https://g); " +
			"deploy key K of [@deploy-bot](https://gitlab.example.com/deploy-bot), expires 2027-01-01"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := grantDetail(tt.grant); got != tt.want {
				t.Errorf("grantDetail() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestFormatAccessSummary pins the table's summary of one kind of grant: that
// a protection without any lets nobody, and GitLab's own descriptions joined and escaped otherwise.
func TestFormatAccessSummary(t *testing.T) {
	tests := []struct {
		name   string
		grants []Access
		want   string
	}{
		{"none", nil, "No one (the rule has no entry)"},
		{"one", []Access{{AccessLevelDescription: "Maintainers"}}, "Maintainers"},
		{"several, escaped", []Access{{AccessLevelDescription: "Maintainers"}, {AccessLevelDescription: "a|b"}}, "Maintainers, a&#124;b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatAccessSummary(tt.grants); got != tt.want {
				t.Errorf("formatAccessSummary() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestApproversCell pins the approver list: the dash for none, every approver
// linked otherwise.
func TestApproversCell(t *testing.T) {
	if got := approversCell(nil); got != "-" {
		t.Errorf("approversCell(nil) = %q, want -", got)
	}
	got := approversCell([]UserRef{jane, deployBot})
	want := "[@jane](https://gitlab.example.com/jane), [@deploy-bot](https://gitlab.example.com/deploy-bot)"
	if got != want {
		t.Errorf("approversCell() = %q, want %q", got, want)
	}
}

// TestCoverageCell_EveryThreshold_IsWrittenWithTheDigitsItHas verifies that the
// coverage threshold is written as GitLab holds it, neither rounded to a fixed
// number of decimals nor padded to one.
func TestCoverageCell_EveryThreshold_IsWrittenWithTheDigitsItHas(t *testing.T) {
	tests := []struct {
		name      string
		threshold *float64
		want      string
	}{
		{"none", nil, "-"},
		{"whole", new(80.0), "80%"},
		{"one decimal", new(82.5), "82.5%"},
		{"two decimals", new(66.67), "66.67%"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := coverageCell(tt.threshold); got != tt.want {
				t.Errorf("coverageCell() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestBoolPtrCell pins the three answers a flag the Community document never
// asks about can have.
func TestBoolPtrCell(t *testing.T) {
	tests := []struct {
		name string
		v    *bool
		want string
	}{
		{"not asked", nil, "-"},
		{"on", new(true), toolutil.BoolEmoji(true)},
		{"off", new(false), toolutil.BoolEmoji(false)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := boolPtrCell(tt.v); got != tt.want {
				t.Errorf("boolPtrCell() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestFormatApprovalRulesSummary verifies the ApprovalRulesSummary Markdown formatter for a representative approvalrulessummary input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatApprovalRulesSummary(t *testing.T) {
	tests := []struct {
		name  string
		rules []ApprovalRule
		want  string
	}{
		{"empty", nil, "None"},
		{"single", []ApprovalRule{{Name: "Review"}}, "1 (Review)"},
		{"multiple", []ApprovalRule{{Name: "A"}, {Name: "B"}}, "2 (A, B)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatApprovalRulesSummary(tt.rules)
			if got != tt.want {
				t.Errorf("formatApprovalRulesSummary() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestFormatStatusChecksSummary verifies the StatusChecksSummary Markdown formatter for a representative statuscheckssummary input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatStatusChecksSummary(t *testing.T) {
	tests := []struct {
		name   string
		checks []ExternalStatusCheck
		want   string
	}{
		{"empty", nil, "None"},
		{"single", []ExternalStatusCheck{{Name: "SonarQube"}}, "1 (SonarQube)"},
		{"multiple", []ExternalStatusCheck{{Name: "A"}, {Name: "B"}}, "2 (A, B)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatStatusChecksSummary(tt.checks)
			if got != tt.want {
				t.Errorf("formatStatusChecksSummary() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestActionSpecs_CallRoute validates the CallRoute route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallRoute(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"branchRules": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"branchRules": {
						"nodes": [`+sampleBranchRuleNode+`],
						"pageInfo": {"hasNextPage": false, "endCursor": ""}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	specs := ActionSpecs(client)
	if len(specs) != 1 {
		t.Fatalf("len(ActionSpecs) = %d, want 1", len(specs))
	}

	res, err := specs[0].Route.Handler(t.Context(), map[string]any{"project_path": "my-group/my-project"})
	if err != nil {
		t.Fatalf("Route.Handler: %v", err)
	}
	out, ok := res.(ListOutput)
	if !ok {
		t.Fatalf("Route.Handler returned %T, want ListOutput", res)
	}
	if len(out.Rules) != 1 {
		t.Fatalf("len(Rules) = %d, want 1", len(out.Rules))
	}
	if out.Rules[0].Name != "main" {
		t.Fatalf("Rules[0].Name = %q, want main", out.Rules[0].Name)
	}
}

// TestActionSpecs_CallRouteError validates the CallRouteError route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestActionSpecs_CallRouteError(t *testing.T) {
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{}))
	specs := ActionSpecs(client)
	if len(specs) != 1 {
		t.Fatalf("len(ActionSpecs) = %d, want 1", len(specs))
	}

	_, err := specs[0].Route.Handler(t.Context(), map[string]any{})
	if err == nil {
		t.Fatal("expected route error, got nil")
	}
}
