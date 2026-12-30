// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"
	"reflect"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// frameworkJSON is a framework as GitLab answers it, and wantFramework what it
// is published as.
const frameworkJSON = `"id":"gid://gitlab/ComplianceManagement::Framework/7","name":"SOC 2","description":"Audit","color":"#112233",
	"default":true,"updatedAt":"2026-12-01T10:00:00Z","namespaceId":"gid://gitlab/Group/3","editPath":"/groups/my-group/-/security/compliance_dashboard/frameworks/7"`

func wantFramework() Framework {
	return Framework{
		ID: 7, GID: "gid://gitlab/ComplianceManagement::Framework/7", Name: "SOC 2", Description: "Audit", Color: "#112233",
		Default: true, NamespaceID: 3, UpdatedAt: "2026-12-01T10:00:00Z",
		EditPath: "/groups/my-group/-/security/compliance_dashboard/frameworks/7",
	}
}

// requirementJSON is a requirement with an internal control and an external
// one, and wantRequirement what it is published as.
const requirementJSON = `{"id":"gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirement/11","name":"Scanning","description":"Scan it",
	"complianceRequirementsControls":{"nodes":[
		{"id":"gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirementsControl/21","name":"scanner_sast_running","controlType":"internal","expression":"{\"field\":\"scanner_sast_running\"}","pingEnabled":false},
		{"id":"gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirementsControl/22","name":"external_control","controlType":"external","externalControlName":"Vault","externalUrl":"https://audit.example.com/hook","pingEnabled":true}]}}`

func wantRequirement() FrameworkRequirement {
	return FrameworkRequirement{
		ID: 11, GID: "gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirement/11", Name: "Scanning", Description: "Scan it",
		Controls: []Control{
			{ID: 21, GID: "gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirementsControl/21", Name: "scanner_sast_running", ControlType: "internal", Expression: `{"field":"scanner_sast_running"}`},
			{ID: 22, GID: "gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirementsControl/22", Name: "external_control", ControlType: "external", ExternalControlName: "Vault", ExternalURL: "https://audit.example.com/hook", PingEnabled: true},
		},
	}
}

// pageJSON is the cursors of a page with one before it and one after.
const pageJSON = `"pageInfo":{"hasNextPage":true,"hasPreviousPage":true,"endCursor":"end","startCursor":"start"}`

// wantPage is what [pageJSON] is published as.
func wantPage() toolutil.GraphQLPaginationOutput {
	return toolutil.GraphQLPaginationOutput{HasNextPage: true, HasPreviousPage: true, EndCursor: "end", StartCursor: "start"}
}

// TestListFrameworks_SendsItsFilters verifies that each filter reaches GitLab
// as given, that one left out is not sent, and that an empty list of IDs is
// not the same as none.
func TestListFrameworks_SendsItsFilters(t *testing.T) {
	const body = `{"data":{"namespace":{"complianceFrameworks":{"count":0,"nodes":[],"pageInfo":{}}}}}`
	tests := []struct {
		name  string
		input ListFrameworksInput
		want  map[string]any
	}{
		{"none", ListFrameworksInput{NamespacePath: " my-group "}, map[string]any{"fullPath": "my-group", "first": float64(20)}},
		{
			"all",
			ListFrameworksInput{
				NamespacePath: "my-group", Search: "soc", FrameworkIDs: []int64{7, 9}, Sort: "NAME_ASC",
				First: new(5), After: "c",
			},
			map[string]any{
				"fullPath": "my-group", "search": "soc", "sort": "NAME_ASC", "first": float64(5), "after": "c",
				"ids": []any{"gid://gitlab/ComplianceManagement::Framework/7", "gid://gitlab/ComplianceManagement::Framework/9"},
			},
		},
		{"no ID at all", ListFrameworksInput{NamespacePath: "g", FrameworkIDs: []int64{}}, map[string]any{"fullPath": "g", "ids": []any{}, "first": float64(20)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, got := serve(t, reply{field: "complianceFrameworks(", body: body})
			out, err := ListFrameworks(t.Context(), client, tt.input)
			if err != nil {
				t.Fatalf("ListFrameworks() error = %v", err)
			}
			if out.Frameworks == nil || len(out.Frameworks) != 0 {
				t.Errorf("Frameworks = %#v, want an empty list", out.Frameworks)
			}
			if !reflect.DeepEqual((*got)[0].Variables, tt.want) {
				t.Errorf("variables = %#v, want %#v", (*got)[0].Variables, tt.want)
			}
		})
	}
}

// TestListProjectFrameworks_SendsItsPathAndSort verifies the project's path
// and the sort.
func TestListProjectFrameworks_SendsItsPathAndSort(t *testing.T) {
	client, got := serve(t, reply{field: "project(fullPath", body: `{"data":{"project":{"complianceFrameworks":{"count":1,"nodes":[{` + frameworkJSON + `}],` + pageJSON + `}}}}`})
	out, err := ListProjectFrameworks(t.Context(), client, ListProjectFrameworksInput{ProjectPath: "my-group/app", Sort: "NAME_DESC"})
	if err != nil {
		t.Fatalf("ListProjectFrameworks() error = %v", err)
	}
	if want := (ListFrameworksOutput{Frameworks: []Framework{wantFramework()}, TotalCount: new(int64(1)), Pagination: wantPage()}); !reflect.DeepEqual(out, want) {
		t.Errorf("out = %+v, want %+v", out, want)
	}
	if want := map[string]any{"fullPath": "my-group/app", "sort": "NAME_DESC", "first": float64(20)}; !reflect.DeepEqual((*got)[0].Variables, want) {
		t.Errorf("variables = %#v, want %#v", (*got)[0].Variables, want)
	}
}

// undefined is GitLab's answer to a document that selects a field its release
// does not have.
func undefined(field string) string {
	return `{"errors":[{"message":"Field '` + field + `' doesn't exist on type 'T'","extensions":{"code":"undefinedField"}}]}`
}

// TestFrameworkLists_ReleaseWithoutTheCount_LeaveTheTotalUnknown verifies both
// lists against a release before 18.6, which does not count the frameworks: the
// page is read without the count and has no total, which is not a total of
// zero.
func TestFrameworkLists_ReleaseWithoutTheCount_LeaveTheTotalUnknown(t *testing.T) {
	const connection = `{"complianceFrameworks":{"nodes":[{` + frameworkJSON + `}],` + pageJSON + `}}`
	want := ListFrameworksOutput{Frameworks: []Framework{wantFramework()}, Pagination: wantPage()}
	lists := []struct {
		name, owner string
		ask         func(context.Context, *gitlabclient.Client) (ListFrameworksOutput, error)
	}{
		{"group", "namespace", func(ctx context.Context, client *gitlabclient.Client) (ListFrameworksOutput, error) {
			return ListFrameworks(ctx, client, ListFrameworksInput{NamespacePath: "g"})
		}},
		{"project", "project", func(ctx context.Context, client *gitlabclient.Client) (ListFrameworksOutput, error) {
			return ListProjectFrameworks(ctx, client, ListProjectFrameworksInput{ProjectPath: "g/p"})
		}},
	}
	for _, list := range lists {
		t.Run(list.name, func(t *testing.T) {
			client, got := serve(
				t,
				reply{field: " count", body: undefined("count")},
				reply{field: "complianceFrameworks(", body: `{"data":{"` + list.owner + `":` + connection + `}}`},
			)
			out, err := list.ask(t.Context(), client)
			if err != nil {
				t.Fatalf("list error = %v", err)
			}
			if !reflect.DeepEqual(out, want) {
				t.Errorf("out = %+v, want %+v", out, want)
			}
			if strings.Contains((*got)[1].Query, " count") {
				t.Errorf("the second document still selects count: %s", (*got)[1].Query)
			}
		})
	}
}

// TestFrameworkLists_AnswerInPart_IsAccountedFor verifies both lists against a
// page GitLab did not answer whole: a node it hides is named rather than
// dropped, a page of nothing else is an error, and a list it does not let the
// caller read is an error saying who may.
func TestFrameworkLists_AnswerInPart_IsAccountedFor(t *testing.T) {
	lists := []struct {
		name, parent, needs string
		ask                 func(context.Context, *gitlabclient.Client) (ListFrameworksOutput, error)
	}{
		{"group", "namespace", needsMembership, func(ctx context.Context, client *gitlabclient.Client) (ListFrameworksOutput, error) {
			return ListFrameworks(ctx, client, ListFrameworksInput{NamespacePath: "g"})
		}},
		{"project", "project", needsReporter, func(ctx context.Context, client *gitlabclient.Client) (ListFrameworksOutput, error) {
			return ListProjectFrameworks(ctx, client, ListProjectFrameworksInput{ProjectPath: "g/p"})
		}},
	}
	for _, l := range lists {
		list := func(t *testing.T, answer reply) (ListFrameworksOutput, error) {
			t.Helper()
			client, _ := serve(t, answer)
			return l.ask(t.Context(), client)
		}
		body := func(connection, errs string) reply {
			return reply{field: "complianceFrameworks(", body: `{"data":{"` + l.parent + `":{"complianceFrameworks":` + connection + `}}` + errs + `}`}
		}
		t.Run(l.name+" a hidden node", func(t *testing.T) {
			out, err := list(t, body(`{"count":2,"nodes":[null,{`+frameworkJSON+`}],"pageInfo":{}}`, ""))
			if err != nil || len(out.Frameworks) != 1 || !strings.Contains(out.partial, "1 of the page's items null") {
				t.Errorf("out = %+v partial %q, error = %v, want one framework and the hidden one named", out, out.partial, err)
			}
		})
		t.Run(l.name+" nothing but hidden nodes", func(t *testing.T) {
			_, err := list(t, body(`{"count":1,"nodes":[null],"pageInfo":{}}`, ""))
			wantError(t, err, "1 of the page's items null")
		})
		t.Run(l.name+" withheld", func(t *testing.T) {
			_, err := list(t, body(`null`, ""))
			wantError(t, err, "unknown rather than none", l.needs)
		})
		t.Run(l.name+" nodes withheld", func(t *testing.T) {
			_, err := list(t, body(`{"count":2,"nodes":null,"pageInfo":{}}`, ""))
			wantError(t, err, "unknown rather than none", l.needs)
		})
		t.Run(l.name+" withheld with a reason", func(t *testing.T) {
			_, err := list(t, body(`null`, `,`+denied))
			wantError(t, err, "you don't have permission", l.needs)
		})
	}
}

// TestFrameworkReads_BadInput_IsRefusedBeforeAnyRequest verifies that what
// GitLab could not answer is refused by the name of its field.
func TestFrameworkReads_BadInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	both := toolutil.GraphQLCursorPaginationInput{First: new(1), Last: new(1)}
	wantRefusals(t, []refusal{
		{"list without a path", with(ListFrameworks, ListFrameworksInput{NamespacePath: " "}), "namespace_path"},
		{"list with a bad ID", with(ListFrameworks, ListFrameworksInput{NamespacePath: "g", FrameworkIDs: []int64{0}}), "framework_ids"},
		{"list paged both ways", with(ListFrameworks, ListFrameworksInput{NamespacePath: "g", GraphQLCursorPaginationInput: both}), opFrameworkList},
		{"project list without a path", with(ListProjectFrameworks, ListProjectFrameworksInput{}), "project_path"},
		{"project list paged both ways", with(ListProjectFrameworks, ListProjectFrameworksInput{ProjectPath: "g/p", GraphQLCursorPaginationInput: both}), opFrameworkListProject},
		{"get without a path", with(GetFramework, GetFrameworkInput{FrameworkID: 7}), "namespace_path"},
		{"get without an ID", with(GetFramework, GetFrameworkInput{NamespacePath: "g"}), "framework_id"},
		{"get paged both ways", with(GetFramework, GetFrameworkInput{NamespacePath: "g", FrameworkID: 7, GraphQLCursorPaginationInput: both}), opFrameworkGet},
	})
}

// frameworkAnswer is the answer of a framework read whole, with more after its
// own fields.
func frameworkAnswer(more string) string {
	return `{"data":{"namespace":{"complianceFrameworks":{"nodes":[{` + frameworkJSON + more + `}]}}}}`
}

// TestGetFramework_PublishesWhatItIsMadeOf verifies every part of a framework:
// its requirements and controls, its policies with the source of each kind, and
// a page of its projects.
func TestGetFramework_PublishesWhatItIsMadeOf(t *testing.T) {
	client, got := serve(t, reply{field: "hasActiveProjects", body: frameworkAnswer(`,
		"complianceRequirements":{"nodes":[` + requirementJSON + `]},
		"securityPolicies":{"nodes":[
			{"name":"SAST","type":"scan_execution_policy","hasActiveProjects":true,"source":{"project":{"fullPath":"my-group/policies"}}},
			{"name":"Approve","type":"approval_policy","hasActiveProjects":false,"source":{"inherited":true,"namespace":{"fullPath":"my-group"}}},
			{"name":"Hidden","type":"approval_policy","source":null}],
			"pageInfo":{"hasNextPage":true}},
		"projects":{"count":3,"nodes":[{"id":"gid://gitlab/Project/42","name":"App","fullPath":"my-group/app","webUrl":"https://gitlab.example.com/my-group/app"},null],` + pageJSON + `}`)})
	out, err := GetFramework(t.Context(), client, GetFrameworkInput{
		NamespacePath: "my-group", FrameworkID: 7,
		Last: new(2), Before: "c",
	})
	if err != nil {
		t.Fatalf("GetFramework() error = %v", err)
	}
	want := GetFrameworkOutput{
		Framework:    wantFramework(),
		Requirements: []FrameworkRequirement{wantRequirement()},
		SecurityPolicies: []FrameworkPolicy{
			{Name: "SAST", Type: "scan_execution_policy", HasActiveProjects: new(true), Source: "my-group/policies"},
			{Name: "Approve", Type: "approval_policy", HasActiveProjects: new(false), Source: "my-group", Inherited: true},
			{Name: "Hidden", Type: "approval_policy"},
		},
		MoreSecurityPolicies: true,
		Projects:             []ProjectRef{{ID: 42, Name: "App", FullPath: "my-group/app", WebURL: "https://gitlab.example.com/my-group/app"}},
		ProjectsCount:        3,
		ProjectsPagination:   wantPage(),
		partial:              "get_compliance_framework: GitLab answered 1 of the page's items null with no error",
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("out = %+v, want %+v", out, want)
	}
	if want := map[string]any{"fullPath": "my-group", "id": "gid://gitlab/ComplianceManagement::Framework/7", "last": float64(2), "before": "c"}; !reflect.DeepEqual((*got)[0].Variables, want) {
		t.Errorf("variables = %#v, want %#v", (*got)[0].Variables, want)
	}
}

// emptyParts are the parts of a framework that has none.
const emptyParts = `,"complianceRequirements":{"nodes":[]},"securityPolicies":{"nodes":[],"pageInfo":{}},"projects":{"count":0,"nodes":[],"pageInfo":{}}`

// TestGetFramework_BareFramework_HasNoPart verifies a framework with no
// requirement, policy or project.
func TestGetFramework_BareFramework_HasNoPart(t *testing.T) {
	client, _ := serve(t, reply{field: "complianceFrameworks(", body: frameworkAnswer(emptyParts)})
	out, err := GetFramework(t.Context(), client, GetFrameworkInput{NamespacePath: "my-group", FrameworkID: 7})
	if err != nil {
		t.Fatalf("GetFramework() error = %v", err)
	}
	if want := (GetFrameworkOutput{Framework: wantFramework(), Projects: []ProjectRef{}}); !reflect.DeepEqual(out, want) {
		t.Errorf("out = %+v, want %+v", out, want)
	}
}

// TestGetFramework_HiddenPart_IsCounted verifies that each part GitLab answers
// null, a connection or a node at any depth, is counted rather than read as
// something the framework does not have.
func TestGetFramework_HiddenPart_IsCounted(t *testing.T) {
	const requirement = `"complianceRequirements":{"nodes":[]}`
	const policies = `"securityPolicies":{"nodes":[],"pageInfo":{}}`
	const projects = `"projects":{"count":0,"nodes":[],"pageInfo":{}}`
	tests := []struct{ name, part, hidden, want string }{
		{"requirements", requirement, `"complianceRequirements":null`, "answered 1 of"},
		{"a requirement and a control", requirement, `"complianceRequirements":{"nodes":[null,{"id":"1","complianceRequirementsControls":{"nodes":[null]}}]}`, "answered 2 of"},
		{"the controls of a requirement", requirement, `"complianceRequirements":{"nodes":[{"id":"1","complianceRequirementsControls":null}]}`, "answered 1 of"},
		{"policies", policies, `"securityPolicies":null`, "answered 1 of"},
		{"two policies", policies, `"securityPolicies":{"nodes":[null,null],"pageInfo":{}}`, "answered 2 of"},
		{"projects", projects, `"projects":null`, "answered 1 of"},
		{"a project", projects, `"projects":{"count":1,"nodes":[null],"pageInfo":{}}`, "answered 1 of"},
		{"the list of requirements", requirement, `"complianceRequirements":{"nodes":null}`, "answered 1 of"},
		{"the list of controls", requirement, `"complianceRequirements":{"nodes":[{"id":"1","complianceRequirementsControls":{"nodes":null}}]}`, "answered 1 of"},
		{"the list of policies", policies, `"securityPolicies":{"nodes":null,"pageInfo":{}}`, "answered 1 of"},
		{"the list of projects", projects, `"projects":{"count":3,"nodes":null,"pageInfo":{}}`, "answered 1 of"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := serve(t, reply{field: "complianceFrameworks(", body: frameworkAnswer(strings.Replace(emptyParts, tt.part, tt.hidden, 1))})
			out, err := GetFramework(t.Context(), client, GetFrameworkInput{NamespacePath: "my-group", FrameworkID: 7})
			if err != nil || !strings.Contains(out.partial, tt.want) {
				t.Errorf("partial = %q, error = %v, want %q", out.partial, err, tt.want)
			}
		})
	}
}

// TestGetFramework_OlderRelease_IsReadWithoutWhatItLacks verifies what each
// older release answers: one from 19.0 to 19.4 has the security policies and
// not whether they apply to an active project, and one before 19.0 has no
// policies to answer, which is said to be unknown and is not counted as
// something GitLab hides.
func TestGetFramework_OlderRelease_IsReadWithoutWhatItLacks(t *testing.T) {
	const bare = `,"complianceRequirements":{"nodes":[]},"projects":{"count":0,"nodes":[],"pageInfo":{}}`
	newest := reply{field: "hasActiveProjects", body: undefined("hasActiveProjects")}
	tests := []struct {
		name    string
		replies []reply
		// left is a field the last document must not select.
		left string
		want GetFrameworkOutput
	}{
		{
			"without hasActiveProjects",
			[]reply{newest, {field: "securityPolicies", body: frameworkAnswer(bare + `,"securityPolicies":{"nodes":[{"name":"SAST"}],"pageInfo":{}}`)}},
			"hasActiveProjects",
			GetFrameworkOutput{Framework: wantFramework(), SecurityPolicies: []FrameworkPolicy{{Name: "SAST"}}, Projects: []ProjectRef{}},
		},
		{
			"without securityPolicies",
			[]reply{newest, {field: "securityPolicies", body: undefined("securityPolicies")}, {field: "complianceRequirements", body: frameworkAnswer(bare)}},
			"securityPolicies",
			GetFrameworkOutput{Framework: wantFramework(), SecurityPoliciesUnknown: true, Projects: []ProjectRef{}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, got := serve(t, tt.replies...)
			out, err := GetFramework(t.Context(), client, GetFrameworkInput{NamespacePath: "my-group", FrameworkID: 7})
			if err != nil {
				t.Fatalf("GetFramework() error = %v", err)
			}
			if !reflect.DeepEqual(out, tt.want) {
				t.Errorf("out = %+v, want %+v", out, tt.want)
			}
			if last := (*got)[len(*got)-1].Query; strings.Contains(last, tt.left) {
				t.Errorf("the last document still selects %s: %s", tt.left, last)
			}
		})
	}
}

// TestGetFramework_NotAnswered_SaysWhy verifies the two ways a framework is
// missing from a group GitLab does answer, and the connection it withholds.
func TestGetFramework_NotAnswered_SaysWhy(t *testing.T) {
	tests := []struct {
		name, connection string
		want             []string
	}{
		{"no such framework", `{"nodes":[]}`, []string{"404 Not Found", "framework_id"}},
		{"a hidden framework", `{"nodes":[null]}`, []string{"404 Not Found", "framework_id"}},
		{"withheld", `null`, []string{"unknown rather than none", needsMembership}},
		{"the list withheld", `{"nodes":null}`, []string{"unknown rather than none", needsMembership}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := serve(t, reply{field: "complianceFrameworks(", body: `{"data":{"namespace":{"complianceFrameworks":` + tt.connection + `}}}`})
			_, err := GetFramework(t.Context(), client, GetFrameworkInput{NamespacePath: "my-group", FrameworkID: 7})
			wantError(t, err, tt.want...)
		})
	}
}

// TestFrameworkDocuments_StayUnderTheComplexityLimit holds each read, at the
// largest page a caller may ask for, under the 250 points GitLab allows an
// authenticated caller.
func TestFrameworkDocuments_StayUnderTheComplexityLimit(t *testing.T) {
	documents := map[string]string{
		"list":              toolutil.TrimGraphQLDocument(queryListFrameworks, map[string]any{"fullPath": "g", "first": 100}, flagCount),
		"list of a project": toolutil.TrimGraphQLDocument(queryListProjectFrameworks, map[string]any{"fullPath": "g/p", "first": 100}, flagCount),
		"get":               toolutil.TrimGraphQLDocument(queryGetFramework, map[string]any{"fullPath": "g", "id": "1", "first": 100}, flagSecurityPolicies, flagActiveProjects),
	}
	for name, document := range documents {
		t.Run(name, func(t *testing.T) {
			got, err := testutil.GitLabQueryComplexity(document, map[string]any{"first": 100})
			if err != nil {
				t.Fatalf("GitLabQueryComplexity() error = %v", err)
			}
			t.Logf("complexity %d", got)
			if got > 250 {
				t.Errorf("complexity = %d, want at most 250", got)
			}
		})
	}
}
