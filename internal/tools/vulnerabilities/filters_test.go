// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// filters_test.go covers the filters the vulnerability lists and counts take:
// what each sends, what a call that gives none sends, the values each
// publishes, and what is refused before GitLab is asked.
package vulnerabilities

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/graphqlschema"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// sentQuery is one GraphQL request as it reached the mock.
type sentQuery struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

// filterScope is one action that filters vulnerabilities: how it names what
// it lists, the document it trims, an empty answer to it, and which filters
// it takes.
type filterScope struct {
	action, document, answer string
	base                     map[string]any
	baseVariables            map[string]any
	advanced, group, instance,
	list bool
}

const (
	emptyConnection = `{"nodes": [], "pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""}}`
	countsAnswer    = `{"critical": 1, "high": 2, "medium": 3, "low": 4, "info": 5, "unknown": 6}`
)

// filterScopes is every action the filters are offered on.
func filterScopes() []filterScope {
	return []filterScope{
		{
			action: "list", document: queryListVulnerabilities, answer: `{"project": {"vulnerabilities": ` + emptyConnection + `}}`,
			base: map[string]any{"project_path": "g/p"}, baseVariables: map[string]any{"projectPath": "g/p", "first": float64(20)},
			advanced: true, list: true,
		},
		{
			action: specGroupList, document: queryListGroupVulnerabilities, answer: `{"group": {"vulnerabilities": ` + emptyConnection + `}}`,
			base: map[string]any{"group_path": "g"}, baseVariables: map[string]any{"groupPath": "g", "first": float64(20)},
			advanced: true, group: true, list: true,
		},
		{
			action: specInstanceList, document: queryListInstanceVulnerabilities, answer: `{"vulnerabilities": ` + emptyConnection + `}`,
			base: map[string]any{}, baseVariables: map[string]any{"first": float64(20)},
			instance: true, list: true,
		},
		{
			action: "severity_count", document: querySeverityCount, answer: `{"project": {"vulnerabilitySeveritiesCount": ` + countsAnswer + `}}`,
			base: map[string]any{"project_path": "g/p"}, baseVariables: map[string]any{"projectPath": "g/p"},
			advanced: true,
		},
		{
			action: specGroupSeverityCount, document: queryGroupSeverityCount, answer: `{"group": {"vulnerabilitySeveritiesCount": ` + countsAnswer + `}}`,
			base: map[string]any{"group_path": "g"}, baseVariables: map[string]any{"groupPath": "g"},
			advanced: true, group: true,
		},
		{
			action: specInstanceSeverityCount, document: queryInstanceSeverityCount, answer: `{"instanceSecurityDashboard": {"vulnerabilitySeveritiesCount": ` + countsAnswer + `}}`,
			base: map[string]any{}, baseVariables: map[string]any{},
			instance: true,
		},
	}
}

// filterCase is one filter: the input a caller gives it and the variable it
// is sent as.
type filterCase struct {
	param    string
	value    any
	variable string
	sent     any
}

// everyScopeFilters are the filters every action takes.
func everyScopeFilters() []filterCase {
	return []filterCase{
		{"severity", []any{"CRITICAL", "HIGH"}, "severity", []any{"CRITICAL", "HIGH"}},
		{"state", []any{"DETECTED"}, "state", []any{"DETECTED"}},
		{"scanner", []any{"semgrep"}, "scanner", []any{"semgrep"}},
		{"scanner_gid", []any{float64(7), "gid://gitlab/Vulnerabilities::Scanner/8"}, "scannerId", []any{"gid://gitlab/Vulnerabilities::Scanner/7", "gid://gitlab/Vulnerabilities::Scanner/8"}},
		{"report_type", []any{"SAST"}, "reportType", []any{"SAST"}},
		{"cluster_agent_id", []any{"3"}, "clusterAgentId", []any{"gid://gitlab/Clusters::Agent/3"}},
		{"dismissal_reason", []any{"USED_IN_TESTS"}, "dismissalReason", []any{"USED_IN_TESTS"}},
		{"owasp_top_ten", []any{"A1_2017", "A2_2017"}, "owaspTopTen", []any{"A1_2017", "A2_2017"}},
		{"has_issues", true, "hasIssues", true},
		{"has_merge_request", false, "hasMergeRequest", false},
		{"has_remediations", true, "hasRemediations", true},
		{"has_resolution", false, "hasResolution", false},
		{"has_ai_resolution", true, "hasAiResolution", true},
	}
}

// advancedFilters are the filters a project and a group take besides.
func advancedFilters() []filterCase {
	return []filterCase{
		{"image", []any{"alpine:3.7"}, "image", []any{"alpine:3.7"}},
		{"identifier_name", "CVE-2026-1234", "identifierName", "CVE-2026-1234"},
		{"owasp_top_ten_2021", []any{"NONE"}, "owaspTopTen2021", []any{"NONE"}},
		{"owasp_top_ten_2025", []any{"A01_2025"}, "owaspTopTen2025", []any{"A01_2025"}},
		{"reachability", "IN_USE", "reachability", "IN_USE"},
		{"validity_check", []any{"ACTIVE"}, "validityCheck", []any{"ACTIVE"}},
		{"policy_violations", []any{"DISMISSED_IN_MR"}, "policyViolations", []any{"DISMISSED_IN_MR"}},
		{"policy_auto_dismissed", false, "policyAutoDismissed", false},
		{"false_positive", true, "falsePositive", true},
		{"malware", false, "malware", false},
		{"due_date_after", "2026-12-01", "dueDateAfter", "2026-12-01"},
		{"due_date_before", "2026-12-31", "dueDateBefore", "2026-12-31"},
		{"due_date_wildcard", "NONE", "dueDateWildcard", "NONE"},
		{"tracked_ref_ids", []any{float64(5)}, "trackedRefIds", []any{"gid://gitlab/Security::ProjectTrackedContext/5"}},
		{"tracked_refs_scope", "ALL_REFS", "trackedRefsScope", "ALL_REFS"},
		{"security_boundary", []any{"USER_INPUT"}, "securityBoundary", []any{"USER_INPUT"}},
		{"authentication", []any{"NOT_REQUIRED"}, "authentication", []any{"NOT_REQUIRED"}},
		{"authorization", []any{"ELEVATED"}, "authorization", []any{"ELEVATED"}},
		{"sensitive_data", []any{"SENSITIVE"}, "sensitiveData", []any{"SENSITIVE"}},
	}
}

// filters returns the filters s takes, with the ones only its kind does.
func (s filterScope) filters() []filterCase {
	cases := everyScopeFilters()
	if s.advanced {
		cases = append(cases, advancedFilters()...)
	}
	if s.group {
		given := []any{map[string]any{"operator": "IS_ONE_OF", "attributes": []any{float64(9)}}}
		sent := []any{map[string]any{"operator": "IS_ONE_OF", "attributes": []any{"gid://gitlab/Security::Attribute/9"}}}
		cases = append(cases, filterCase{"security_attributes", given, "securityAttributesFilters", sent})
	}
	if s.group || s.instance {
		cases = append(cases, filterCase{"project_id", []any{float64(42), "gid://gitlab/Project/43"}, "projectId", []any{"42", "43"}})
	}
	if s.list {
		return append(cases, filterCase{"sort", "detected_asc", "sort", "detected_asc"})
	}
	return append(cases, filterCase{"capped", true, "capped", true})
}

// runScope runs one action of the package through its route, the way every
// surface does, and returns what reached GitLab: nil when nothing did.
func runScope(t *testing.T, s filterScope, params map[string]any) (any, *sentQuery, error) {
	t.Helper()
	var sent atomic.Pointer[sentQuery]
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading the request: %v", err)
		}
		var query sentQuery
		if err = json.Unmarshal(body, &query); err != nil {
			t.Errorf("the request is not a GraphQL one: %v", err)
		}
		sent.Store(&query)
		testutil.RespondGraphQL(w, http.StatusOK, s.answer)
	}))
	for _, spec := range ActionSpecs(client) {
		if spec.Name == s.action {
			out, err := spec.Route.Handler(t.Context(), params)
			return out, sent.Load(), err
		}
	}
	t.Fatalf("the package has no action %q", s.action)
	return nil, nil, nil
}

// with returns the parameters of s with one more given.
func (s filterScope) with(param string, value any) map[string]any {
	return withAll(s.base, param, value)
}

// TestFilters_EachGiven_IsSentAloneUnderItsOwnArgument gives every filter of
// every action on its own and reads the request: the variable it fills, with
// the value GitLab takes, and a document that declares and spends that one
// filter and no other.
//
// The document is asserted beside the variables because GitLab refuses a
// whole request that names an argument it does not have, so a filter the
// caller did not give must not be in it at all: a list naming dueDateAfter
// would fail on every GitLab before 19.6.
func TestFilters_EachGiven_IsSentAloneUnderItsOwnArgument(t *testing.T) {
	for _, scope := range filterScopes() {
		for _, filter := range scope.filters() {
			t.Run(scope.action+"/"+filter.param, func(t *testing.T) {
				_, sent, err := runScope(t, scope, scope.with(filter.param, filter.value))
				if err != nil {
					t.Fatalf("%s(%s) error = %v", scope.action, filter.param, err)
				}
				want := maps.Clone(scope.baseVariables)
				want[filter.variable] = filter.sent
				if !reflect.DeepEqual(sent.Variables, want) {
					t.Errorf("variables = %v, want %v", sent.Variables, want)
				}
				assertNamesOnly(t, sent.Query, slices.Collect(maps.Keys(want)))
			})
		}
	}
}

// TestScannerGID_TheScannerIDAVulnerabilityAnswers_IsTheOneSent reads a
// vulnerability and filters every action by the scanner.id it answered.
// GitLab wraps a vulnerability's scanner before it names it, so the ID it
// answers is typed after the wrapper, and its own scannerId argument takes
// the record's type alone. A pipeline's finding names the record itself.
func TestScannerGID_TheScannerIDAVulnerabilityAnswers_IsTheOneSent(t *testing.T) {
	const record = "gid://gitlab/Vulnerabilities::Scanner/7"
	for name, answered := range map[string]string{
		"typed after the wrapper": "gid://gitlab/Representation::VulnerabilityScannerEntry/7",
		"typed after the record":  record,
	} {
		t.Run(name, func(t *testing.T) {
			get := getScope(`{"id": "gid://gitlab/Vulnerability/42", "scanner": {"id": "` + answered + `", "name": "Semgrep"}}`)
			read, _, err := runScope(t, get, get.base)
			if err != nil {
				t.Fatalf("get error = %v", err)
			}
			got, _ := read.(GetOutput)
			scanner := got.Vulnerability.Scanner
			if scanner == nil || scanner.ID != record {
				t.Fatalf("GitLab answered the scanner %q and the vulnerability publishes %+v, want the ID %q", answered, scanner, record)
			}
			for _, scope := range filterScopes() {
				t.Run(scope.action, func(t *testing.T) {
					_, sent, sendErr := runScope(t, scope, scope.with("scanner_gid", []any{scanner.ID}))
					if sendErr != nil {
						t.Fatalf("%s error = %v", scope.action, sendErr)
					}
					if want := []any{record}; !reflect.DeepEqual(sent.Variables["scannerId"], want) {
						t.Errorf("scannerId = %v, want %v", sent.Variables["scannerId"], want)
					}
				})
			}
		})
	}
}

// servedDescription returns the description one property of an action's input
// is served with.
func servedDescription(t *testing.T, action, property string) string {
	t.Helper()
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())) {
		if spec.Name != action {
			continue
		}
		properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
		schema, _ := properties[property].(map[string]any)
		description, _ := schema["description"].(string)
		return description
	}
	t.Fatalf("the package has no action %q", action)
	return ""
}

// TestSecurityAttributes_Description_NamesTheReleaseItNeeds holds the filter
// to saying which GitLab has it: 19.5 added securityAttributesFilters to the
// group's list and to its count, and an older one refuses the whole document.
func TestSecurityAttributes_Description_NamesTheReleaseItNeeds(t *testing.T) {
	for _, action := range []string{specGroupList, specGroupSeverityCount} {
		t.Run(action, func(t *testing.T) {
			if got := servedDescription(t, action, "security_attributes"); !strings.Contains(got, "GitLab 19.5") {
				t.Errorf("security_attributes description = %q, want it to name GitLab 19.5", got)
			}
		})
	}
}

// assertNamesOnly fails unless document declares exactly the variables named
// and spends each of them once.
func assertNamesOnly(t *testing.T, document string, names []string) {
	t.Helper()
	declared := map[string]int{}
	for word := range strings.FieldsFuncSeq(document, func(r rune) bool { return strings.ContainsRune(" \n(){}:,!", r) }) {
		if name, isVariable := strings.CutPrefix(word, "$"); isVariable {
			declared[name]++
		}
	}
	want := map[string]int{}
	for _, name := range names {
		want[name] = 2
	}
	if !maps.Equal(declared, want) {
		t.Errorf("the document names %v, want each of %v declared and spent once:\n%s", declared, names, document)
	}
}

// TestFilters_NoneGiven_TheDocumentNamesNone holds a call that filters by
// nothing to a document with no filter in it, and so to the oldest GitLab the
// selection itself works on.
func TestFilters_NoneGiven_TheDocumentNamesNone(t *testing.T) {
	for _, scope := range filterScopes() {
		t.Run(scope.action, func(t *testing.T) {
			_, sent, err := runScope(t, scope, scope.base)
			if err != nil {
				t.Fatalf("%s() error = %v", scope.action, err)
			}
			if len(sent.Variables)+len(scope.baseVariables) > 0 && !reflect.DeepEqual(sent.Variables, scope.baseVariables) {
				t.Errorf("variables = %v, want %v", sent.Variables, scope.baseVariables)
			}
			assertNamesOnly(t, sent.Query, slices.Collect(maps.Keys(scope.baseVariables)))
		})
	}
}

// TestFilters_EmptyValue_IsNotSent gives every list and text filter its empty
// value, which a model sends for one it means to leave out, and expects the
// request of a call that never named it.
func TestFilters_EmptyValue_IsNotSent(t *testing.T) {
	for _, scope := range filterScopes() {
		t.Run(scope.action, func(t *testing.T) {
			params := maps.Clone(scope.base)
			for _, filter := range scope.filters() {
				switch filter.value.(type) {
				case []any:
					params[filter.param] = []any{}
				case string:
					params[filter.param] = ""
				}
			}
			_, sent, err := runScope(t, scope, params)
			if err != nil {
				t.Fatalf("%s() error = %v", scope.action, err)
			}
			assertNamesOnly(t, sent.Query, slices.Collect(maps.Keys(scope.baseVariables)))
		})
	}
}

// TestFilters_WhatGitLabRefuses_IsRefusedBeforeAnyRequest covers the
// combinations and values GitLab would refuse, each refused here in words
// that name the input and what to send instead.
func TestFilters_WhatGitLabRefuses_IsRefusedBeforeAnyRequest(t *testing.T) {
	manyFilters := slices.Repeat([]any{map[string]any{"operator": "IS_ONE_OF", "attributes": []any{float64(1)}}}, 21)
	allRefs := map[string]any{"tracked_refs_scope": "ALL_REFS"}
	tests := []struct {
		name   string
		params map[string]any
		want   []string
	}{
		{"none beside a 2017 category", map[string]any{"owasp_top_ten": []any{"NONE", "A1_2017"}}, []string{"owasp_top_ten: NONE", "send it alone"}},
		{"none beside a 2021 category", map[string]any{"owasp_top_ten_2021": []any{"A01_2021", "NONE"}}, []string{"owasp_top_ten_2021: NONE"}},
		{"none beside a 2025 category", map[string]any{"owasp_top_ten_2025": []any{"A01_2025", "NONE"}}, []string{"owasp_top_ten_2025: NONE"}},
		{"wildcard with a start date", map[string]any{"due_date_wildcard": "ANY", "due_date_after": "2026-12-01"}, []string{"due_date_wildcard cannot be combined with due_date_after"}},
		{"wildcard with an end date", map[string]any{"due_date_wildcard": "NONE", "due_date_before": "2026-12-01"}, []string{"due_date_wildcard cannot be combined with due_date_before"}},
		{"a due date that is no date", map[string]any{"due_date_after": "01/12/2026"}, []string{`due_date_after "01/12/2026"`, "YYYY-MM-DD"}},
		{"malware over every ref", withAll(allRefs, "malware", false), []string{"malware cannot be combined with tracked_refs_scope ALL_REFS", "DEFAULT_BRANCHES"}},
		{"security_boundary over every ref", withAll(allRefs, "security_boundary", []any{"ISOLATED"}), []string{"security_boundary cannot be combined"}},
		{"authentication over every ref", withAll(allRefs, "authentication", []any{"REQUIRED"}), []string{"authentication cannot be combined"}},
		{"authorization over every ref", withAll(allRefs, "authorization", []any{"STANDARD"}), []string{"authorization cannot be combined"}},
		{"sensitive_data over every ref", withAll(allRefs, "sensitive_data", []any{"UNKNOWN"}), []string{"sensitive_data cannot be combined"}},
		{"a scanner's external ID as its record", map[string]any{"scanner_gid": []any{"semgrep"}}, []string{`scanner_gid: "semgrep"`, "gid://gitlab/Vulnerabilities::Scanner/<id>"}},
		{"another record's global ID", map[string]any{"cluster_agent_id": []any{"gid://gitlab/Project/3"}}, []string{"cluster_agent_id", "Clusters::Agent"}},
		{"a tracked ref by name", map[string]any{"tracked_ref_ids": []any{"main"}}, []string{`tracked_ref_ids: "main"`}},
		{"a zero ID", map[string]any{"scanner_gid": []any{float64(0)}}, []string{`scanner_gid: "0"`}},
		{"a project path as an ID", map[string]any{"project_id": []any{"g/p"}}, []string{`project_id: "g/p"`, "project.get"}},
		{"too many attribute filters", map[string]any{"security_attributes": manyFilters}, []string{"at most 20 filters, and got 21"}},
		{"an unknown operator", map[string]any{"security_attributes": []any{map[string]any{"operator": "IN", "attributes": []any{float64(1)}}}}, []string{"security_attributes[0]", "IS_NOT_ONE_OF"}},
		{"a filter with no attribute", map[string]any{"security_attributes": []any{map[string]any{"operator": "IS_ONE_OF", "attributes": []any{}}}}, []string{"between 1 and 20 attributes, and got 0"}},
		{"too many attributes", map[string]any{"security_attributes": []any{map[string]any{"operator": "IS_ONE_OF", "attributes": slices.Repeat([]any{float64(1)}, 21)}}}, []string{"between 1 and 20 attributes, and got 21"}},
		{"an attribute by name", map[string]any{"security_attributes": []any{map[string]any{"operator": "IS_ONE_OF", "attributes": []any{"pii"}}}}, []string{`"pii"`, "Security::Attribute"}},
	}
	for _, scope := range filterScopes() {
		if !scope.group {
			continue
		}
		for _, tt := range tests {
			t.Run(scope.action+"/"+tt.name, func(t *testing.T) {
				params := maps.Clone(scope.base)
				maps.Copy(params, tt.params)
				_, sent, err := runScope(t, scope, params)
				assertRefusedBefore(t, sent, err, tt.want)
			})
		}
	}
}

// TestSecurityAttributeVariable_AsManyAsGitLabTakes_AreSent verifies that the
// two ceilings are the counts GitLab takes and not one less: twenty filters,
// each of twenty attributes, are all read, every one with all it names. The
// two operators take turns, since one read as the other turns its filter
// inside out.
func TestSecurityAttributeVariable_AsManyAsGitLabTakes_AreSent(t *testing.T) {
	operators := []string{"IS_ONE_OF", "IS_NOT_ONE_OF"}
	filters := make([]SecurityAttributeFilterInput, 0, maxSecurityAttributeFilters)
	want := make([]map[string]any, 0, maxSecurityAttributeFilters)
	for i := range maxSecurityAttributeFilters {
		operator := operators[i%len(operators)]
		filters = append(filters, SecurityAttributeFilterInput{
			Operator:   operator,
			Attributes: slices.Repeat([]toolutil.StringOrInt{"9"}, maxSecurityAttributeFilters),
		})
		want = append(want, map[string]any{
			"operator":   operator,
			"attributes": slices.Repeat([]string{"gid://gitlab/Security::Attribute/9"}, maxSecurityAttributeFilters),
		})
	}
	sent, err := securityAttributeVariable(filters)
	if err != nil {
		t.Fatalf("securityAttributeVariable() error = %v, want every filter sent", err)
	}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("securityAttributeVariable() = %v, want %v", sent, want)
	}
}

// withAll returns params with one more given.
func withAll(params map[string]any, param string, value any) map[string]any {
	out := maps.Clone(params)
	out[param] = value
	return out
}

// assertRefusedBefore fails unless err holds every fragment and nothing
// reached GitLab.
func assertRefusedBefore(t *testing.T, sent *sentQuery, err error, fragments []string) {
	t.Helper()
	if sent != nil {
		t.Errorf("a refused call sent %v", sent.Variables)
	}
	if err == nil {
		t.Fatal("error = nil, want a refusal")
	}
	for _, fragment := range fragments {
		if !strings.Contains(err.Error(), fragment) {
			t.Errorf("error = %q, want it to hold %q", err, fragment)
		}
	}
}

// TestFilters_ProjectAndInstance_RefuseTheirOwnInvalidValues covers the
// refusals the group table reaches through the group's handlers alone: each
// action joins its own filter structs, and one it forgot would send the
// value.
func TestFilters_ProjectAndInstance_RefuseTheirOwnInvalidValues(t *testing.T) {
	for _, scope := range filterScopes() {
		t.Run(scope.action, func(t *testing.T) {
			_, sent, err := runScope(t, scope, scope.with("scanner_gid", []any{"semgrep"}))
			assertRefusedBefore(t, sent, err, []string{"scanner_gid"})
			if scope.advanced {
				_, sent, err = runScope(t, scope, scope.with("due_date_before", "soon"))
				assertRefusedBefore(t, sent, err, []string{"due_date_before"})
			}
			if scope.instance {
				_, sent, err = runScope(t, scope, scope.with("project_id", []any{"g/p"}))
				assertRefusedBefore(t, sent, err, []string{"project_id"})
			}
			if scope.list {
				_, sent, err = runScope(t, scope, withAll(scope.with("first", float64(5)), "last", float64(5)))
				assertRefusedBefore(t, sent, err, []string{"first and last"})
			}
		})
	}
}

// TestFilterEnums_HeldToThePinnedSchema compares the values every closed
// filter publishes with the enum the action's own document declares the
// variable with, so a value GitLab adds fails here the day the pin moves. The
// values are read out of the schema a client is served, items included.
func TestFilterEnums_HeldToThePinnedSchema(t *testing.T) {
	schema, err := graphqlschema.Schema()
	if err != nil {
		t.Fatalf("graphqlschema.Schema() error: %v", err)
	}
	specs := map[string]toolutil.ActionSpec{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())) {
		specs[spec.Name] = spec
	}
	closed := 0
	for _, scope := range filterScopes() {
		parsed, parseErr := graphqlschema.ParseAgainst(schema, scope.document)
		if parseErr != nil {
			t.Fatalf("the pinned schema refuses the %s document: %v", scope.action, parseErr)
		}
		properties, _ := specs[scope.action].Route.InputSchema["properties"].(map[string]any)
		for _, filter := range scope.filters() {
			definition := schema.Types[parsed.Operations[0].VariableDefinitions.ForName(filter.variable).Type.Name()]
			if len(definition.EnumValues) == 0 {
				continue
			}
			closed++
			t.Run(scope.action+"/"+filter.param, func(t *testing.T) {
				want := make([]string, 0, len(definition.EnumValues))
				for _, value := range definition.EnumValues {
					want = append(want, value.Name)
				}
				slices.Sort(want)
				if got := publishedEnum(properties[filter.param]); !slices.Equal(got, want) {
					t.Errorf("%s publishes %v, want the pinned %s %v", filter.param, got, definition.Name, want)
				}
			})
		}
	}
	if closed == 0 {
		t.Error("no filter is a closed one, so nothing was compared")
	}
	operators := schema.Types["AttributeFilterOperator"].EnumValues
	if len(operators) != len(securityAttributeOperators) {
		t.Errorf("the pinned AttributeFilterOperator holds %d values, and security_attributes publishes %v", len(operators), securityAttributeOperators)
	}
}

// publishedEnum returns the values one property of a served input schema takes,
// sorted: its own, or its items' when it is a list.
func publishedEnum(property any) []string {
	schema, _ := property.(map[string]any)
	if items, isList := schema["items"].(map[string]any); isList {
		schema = items
	}
	enum, _ := schema["enum"].([]any)
	values := make([]string, 0, len(enum))
	for _, value := range enum {
		text, _ := value.(string)
		values = append(values, text)
	}
	slices.Sort(values)
	return values
}

// TestFilters_AdvancedSearchMissing_TheRefusalSaysWhatToLeaveOut covers what
// GitLab answers a filter that needs its search index with on an instance
// without one: HTTP 200, the list or the count null, and a message that names
// no filter. The count used to be read by value, so the same answer would
// have read as no vulnerabilities at all.
func TestFilters_AdvancedSearchMissing_TheRefusalSaysWhatToLeaveOut(t *testing.T) {
	const refusal = `"errors": [{"message": "Require advanced vulnerability management to be enabled!"}]`
	answers := map[string]string{
		"list":                    `{"data": {"project": {"vulnerabilities": null}}, ` + refusal + `}`,
		specGroupList:             `{"data": {"group": {"vulnerabilities": null}}, ` + refusal + `}`,
		specInstanceList:          `{"data": {"vulnerabilities": null}, ` + refusal + `}`,
		"severity_count":          `{"data": {"project": {"vulnerabilitySeveritiesCount": null}}, ` + refusal + `}`,
		specGroupSeverityCount:    `{"data": {"group": {"vulnerabilitySeveritiesCount": null}}, ` + refusal + `}`,
		specInstanceSeverityCount: `{"data": {"instanceSecurityDashboard": {"vulnerabilitySeveritiesCount": null}}, ` + refusal + `}`,
	}
	for _, scope := range filterScopes() {
		t.Run(scope.action, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, answers[scope.action])
			}))
			for _, spec := range ActionSpecs(client) {
				if spec.Name != scope.action {
					continue
				}
				_, err := spec.Route.Handler(t.Context(), scope.base)
				if err == nil {
					t.Fatal("error = nil, want GitLab's refusal")
				}
				for _, want := range []string{"Require advanced vulnerability management", "needs advanced search", "severity, state"} {
					t.Run(want, func(t *testing.T) {
						if !strings.Contains(err.Error(), want) {
							t.Errorf("error = %q, want it to hold %q", err, want)
						}
					})
				}
			}
		})
	}
}
