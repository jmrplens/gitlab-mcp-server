// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// work_item_include_test.go holds a work item read that names features to
// what GitLab receives and what the caller gets back: the selection is one
// both pinned schemas accept, each type decodes what GitLab types the field
// as, and a read that names nothing is client-go's own.
package toolutil

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/vektah/gqlparser/v2/ast"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/graphqlschema"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// readWorkItemIncluding reads a work item naming features and returns them
// with the query and the variables GitLab received. The mock answers the item
// with included as its extra selection.
func readWorkItemIncluding(t *testing.T, included string, names ...string) (features *WorkItemFeatures, query string, variables map[string]any) {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if err = json.Unmarshal(raw, &body); err != nil {
			t.Errorf("decode query: %v", err)
		}
		query, variables = body.Query, body.Variables
		testutil.RespondJSON(w, http.StatusOK, `{"data":{"namespace":{"workItem":{"id":"gid://gitlab/WorkItem/1","iid":"42","title":"T","included":`+included+`}}}}`)
	}))
	ctx, include, err := IncludeWorkItemFeatures(t.Context(), names, WorkItemFeatureNames())
	if err != nil {
		t.Fatalf("IncludeWorkItemFeatures: %v", err)
	}
	item, _, err := client.GL().WorkItems.GetWorkItem("g/p", 42, gl.WithContext(ctx), SendWorkItemInclude(client, include))
	if err != nil {
		t.Fatalf("GetWorkItem: %v", err)
	}
	if item.IID != 42 || item.Title != "T" {
		t.Errorf("client-go read %+v, want the item GitLab sent", item)
	}
	if features, err = include.Features(); err != nil {
		t.Fatalf("Features: %v", err)
	}
	return features, query, variables
}

// TestWorkItemInclude_EachFeature_SelectsWhatItsTypeDecodes reads each feature
// alone and walks the selection GitLab received against the type it is decoded
// into, on the schema of the release, so that a field GitLab types as
// something else than the Go field reading it fails here rather than in the
// decode of a real answer.
func TestWorkItemInclude_EachFeature_SelectsWhatItsTypeDecodes(t *testing.T) {
	release, err := graphqlschema.ReleaseSchema()
	if err != nil {
		t.Fatalf("ReleaseSchema: %v", err)
	}
	names := WorkItemFeatureNames()
	if len(names) != 26 {
		t.Errorf("%d features can be named, want the 26 of GitLab's 37 client-go does not read", len(names))
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			_, query, variables := readWorkItemIncluding(t, "null", name)
			parsed, parseErr := graphqlschema.ParseAgainst(release, query)
			if parseErr != nil {
				t.Fatalf("the release refuses the query: %v", parseErr)
			}
			included := selectedField(parsed.Operations[0].SelectionSet, "namespace", "workItem", "included")
			if included == nil || len(included.SelectionSet) != 1 {
				t.Fatalf("the query selects %v, want the one feature", included)
			}
			checkSelection(t, "features", reflect.TypeFor[WorkItemFeatures](), included.SelectionSet)
			cost, costErr := testutil.GitLabQueryComplexity(query, variables)
			if costErr != nil {
				t.Fatalf("GitLabQueryComplexity: %v", costErr)
			}
			// The estimate charges a connection what one entry costs, so the
			// room below the limit is for what GitLab adds to it.
			if room := testutil.GitLabAuthenticatedMaxComplexity - cost; room < 50 {
				t.Errorf("the query costs %d, which leaves %d below GitLab's limit, want 50", cost, room)
			}
		})
	}
}

// TestWorkItemIncludeNeeds_AreThePaidFeatures names the features a license pays
// for by the path of each in the include input, so that one a new release adds
// is looked at against what Community Edition's schema has.
func TestWorkItemIncludeNeeds_AreThePaidFeatures(t *testing.T) {
	want := map[string]string{
		"include[]=agent_plan": "premium", "include[]=ai_session": "premium", "include[]=custom_fields": "premium",
		"include[]=decision_log": "premium", "include[]=escalation_policy": "premium",
		"include[]=progress": "ultimate", "include[]=requirement_legacy": "ultimate", "include[]=test_reports": "ultimate",
		"include[]=verification_status": "ultimate", "include[]=vulnerabilities": "ultimate",
	}
	if got := WorkItemIncludeNeeds(); !reflect.DeepEqual(got, want) {
		t.Errorf("WorkItemIncludeNeeds() = %v, want %v", got, want)
	}
}

// TestWorkItemSortNeeds_AreTheOrdersOfThePaidWidgets takes every order the
// schema of the release has and holds the ones of a paid widget, in both
// directions, to the tier of that widget, so that an order GitLab renames or
// adds to one of them is not offered where Community Edition refuses it.
func TestWorkItemSortNeeds_AreTheOrdersOfThePaidWidgets(t *testing.T) {
	release, err := graphqlschema.ReleaseSchema()
	if err != nil {
		t.Fatalf("ReleaseSchema: %v", err)
	}
	paid := map[string]string{"BLOCKING_ISSUES": "premium", "HEALTH_STATUS": "ultimate", "STATUS": "premium", "WEIGHT": "premium"}
	want := map[string]string{}
	for _, order := range release.Types["WorkItemSort"].EnumValues {
		widget := strings.TrimSuffix(strings.TrimSuffix(order.Name, "_ASC"), "_DESC")
		if tier, found := paid[widget]; found {
			want["sort="+order.Name] = tier
		}
	}
	if len(want) != 2*len(paid) {
		t.Errorf("the release orders by a paid widget in %d ways, want both directions of %d", len(want), len(paid))
	}
	if got := WorkItemSortNeeds(); !reflect.DeepEqual(got, want) {
		t.Errorf("WorkItemSortNeeds() = %v, want %v", got, want)
	}
}

// selectedField follows path, names as the answer spells them, down a
// selection, and is nil when the selection does not hold it.
func selectedField(set ast.SelectionSet, path ...string) *ast.Field {
	var at *ast.Field
	for _, name := range path {
		at = nil
		for _, selection := range set {
			if field, ok := selection.(*ast.Field); ok && field.Alias == name {
				at, set = field, field.SelectionSet
				break
			}
		}
		if at == nil {
			return nil
		}
	}
	return at
}

// checkSelection holds each field of set to the field of t that decodes it.
func checkSelection(t *testing.T, at string, decoded reflect.Type, set ast.SelectionSet) {
	t.Helper()
	byKey := map[string]reflect.StructField{}
	for field := range decoded.Fields() {
		byKey[jsonName(field)] = field
	}
	for _, selection := range set {
		if fragment, ok := selection.(*ast.InlineFragment); ok {
			checkSelection(t, at, decoded, fragment.SelectionSet)
			continue
		}
		field, ok := selection.(*ast.Field)
		if !ok {
			t.Errorf("%s selects a %T", at, selection)
			continue
		}
		path := at + "." + field.Alias
		target, known := byKey[field.Alias]
		if !known {
			t.Errorf("%s is selected and nothing decodes it", path)
			continue
		}
		checkFieldType(t, path, target.Type, field)
	}
}

// checkFieldType holds one field to the Go type that decodes it.
func checkFieldType(t *testing.T, path string, decoded reflect.Type, field *ast.Field) {
	t.Helper()
	isList := field.Definition.Type.Elem != nil
	if decoded.Kind() == reflect.Pointer {
		decoded = decoded.Elem()
	}
	if isList != (decoded.Kind() == reflect.Slice) {
		t.Errorf("%s is a %s, decoded into %s", path, field.Definition.Type, decoded)
		return
	}
	if isList {
		decoded = decoded.Elem()
	}
	if len(field.SelectionSet) > 0 {
		checkSelection(t, path, decoded, field.SelectionSet)
		return
	}
	want := reflect.String
	switch name := field.Definition.Type.Name(); name {
	case "Int":
		want = reflect.Int64
	case "Float":
		want = reflect.Float64
	case "Boolean":
		want = reflect.Bool
	default:
		if decoded == reflect.TypeFor[WorkItemFeatureNumber]() && (strings.HasSuffix(name, "ID") || field.Name == "iid") {
			want = reflect.Int64
		}
	}
	if decoded.Kind() != want {
		t.Errorf("%s is a %s, decoded into %s", path, field.Definition.Type, decoded)
	}
}

// TestWorkItemInclude_Answer_IsPublishedAsNamed decodes an answer and
// publishes it: identifiers as numbers, the value of a custom field under the
// key of its type, the first page of a collection with whether there is more,
// and nothing for a feature the item does not have.
func TestWorkItemInclude_Answer_IsPublishedAsNamed(t *testing.T) {
	features, query, _ := readWorkItemIncluding(t, `{
		"custom_fields": {"custom_field_values": [
			{"custom_field": {"id": "gid://gitlab/Issuables::CustomField/1", "name": "Area", "field_type": "TEXT"}, "text_value": "Docs"},
			{"custom_field": {"id": "gid://gitlab/Issuables::CustomField/2", "name": "Cost", "field_type": "NUMBER"}, "number_value": 0},
			{"custom_field": {"id": "gid://gitlab/Issuables::CustomField/3", "name": "Team", "field_type": "SINGLE_SELECT"}, "selected_options": [{"id": "gid://gitlab/Issuables::CustomFieldSelectOption/7", "value": "Core"}]}
		]},
		"development": {"will_auto_close_by_merge_request": true, "closing_merge_requests_count": 1, "closing_merge_requests": {
			"items": [{"from_mr_description": true, "merge_request": {"id": "gid://gitlab/MergeRequest/90", "iid": "12", "reference": "g/p!12", "title": "Fix", "state": "opened", "draft": false}}],
			"page_info": {"has_next_page": true}
		}, "related_branches": null},
		"notes": {"discussion_locked": false, "notes": {"items": [{"id": "gid://gitlab/LabelNote/0f3c", "body": "added ~bug", "system": true, "internal": false, "created_at": "2026-01-02T00:00:00Z", "updated_at": "2026-01-02T00:00:00Z"}], "page_info": {"has_next_page": false}}},
		"severity": null
	}`, "severity", "notes", "development", "custom_fields", "notes")

	order := []string{"custom_fields: customFields {", "development {", "notes {", "severity {"}
	last := -1
	// sequential: each feature is held to the place of the one before it.
	for _, selected := range order {
		at := strings.Index(query, selected)
		if at <= last {
			t.Errorf("%q stands at %d, want each feature once and in the order they are published: %s", selected, at, query)
		}
		last = at
	}

	got, err := json.Marshal(features)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	const want = `{"custom_fields":{"custom_field_values":[` +
		`{"custom_field":{"id":1,"name":"Area","field_type":"TEXT"},"text_value":"Docs"},` +
		`{"custom_field":{"id":2,"name":"Cost","field_type":"NUMBER"},"number_value":0},` +
		`{"custom_field":{"id":3,"name":"Team","field_type":"SINGLE_SELECT"},"selected_options":[{"id":7,"value":"Core"}]}]},` +
		`"development":{"will_auto_close_by_merge_request":true,"closing_merge_requests_count":1,"closing_merge_requests":{` +
		`"items":[{"from_mr_description":true,"merge_request":{"id":90,"iid":12,"reference":"g/p!12","title":"Fix","state":"opened","draft":false}}],` +
		`"page_info":{"has_next_page":true}}},` +
		`"notes":{"discussion_locked":false,"notes":{"items":[{"body":"added ~bug","system":true,"internal":false,"created_at":"2026-01-02T00:00:00Z","updated_at":"2026-01-02T00:00:00Z"}],"page_info":{"has_next_page":false}}}}`
	if string(got) != want {
		t.Errorf("published\n%s\nwant\n%s", got, want)
	}
}

// TestWorkItemFeaturePage_NullEntries_AreLeftOut verifies that an entry of a
// collection GitLab answered null is not published as an empty record, that a
// page of nothing else is an empty one, and that a page it does not decode
// from fails the read.
func TestWorkItemFeaturePage_NullEntries_AreLeftOut(t *testing.T) {
	tests := []struct{ name, items, want string }{
		{"one beside nulls", `[null, {"username": "ana", "name": "Ana"}, null]`, `[{"username":"ana","name":"Ana"}]`},
		{"nulls alone", `[null]`, `[]`},
		{"no entry", `[]`, `[]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			features, _, _ := readWorkItemIncluding(t, `{"participants": {"participants": {"items": `+tt.items+`, "page_info": {"has_next_page": true}}}}`, "participants")
			got, err := json.Marshal(features.Participants.Participants)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			if want := `{"items":` + tt.want + `,"page_info":{"has_next_page":true}}`; string(got) != want {
				t.Errorf("published %s, want %s", got, want)
			}
		})
	}
	t.Run("not a page", func(t *testing.T) {
		if err := json.Unmarshal([]byte(`{"items": 7}`), new(WorkItemFeaturePage[WorkItemFeatureUser])); err == nil {
			t.Error("error = nil, want the page refused")
		}
	})
}

// TestWorkItemVerificationStatusFeature_DescribesTheValuesGitLabAnswers
// verifies the published values are the ones a read answers. GitLab maps a
// passed test report to satisfied (STATUS_MAP in
// ee/app/models/work_items/widgets/verification_status.rb), so the passed an
// update sends is never read back under that name.
func TestWorkItemVerificationStatusFeature_DescribesTheValuesGitLabAnswers(t *testing.T) {
	field, ok := reflect.TypeFor[WorkItemVerificationStatusFeature]().FieldByName("VerificationStatus")
	if !ok {
		t.Fatal("the feature has no VerificationStatus field")
	}
	if got, want := field.Tag.Get("jsonschema"), "unverified, satisfied or failed"; got != want {
		t.Errorf("described as %q, want %q", got, want)
	}
}

// TestWorkItemInclude_NothingNamed_LeavesTheReadAlone verifies a call that
// names no feature sends client-go's own query and gets no features.
func TestWorkItemInclude_NothingNamed_LeavesTheReadAlone(t *testing.T) {
	ctx, include, err := IncludeWorkItemFeatures(t.Context(), nil, WorkItemFeatureNames())
	if err != nil || ctx != t.Context() || SendWorkItemInclude(nil, include) != nil {
		t.Errorf("IncludeWorkItemFeatures = %v, error %v, want the call's own context, no option and no error", ctx, err)
	}
	features, query, _ := readWorkItemIncluding(t, "null")
	if features != nil || strings.Contains(query, "included") {
		t.Errorf("features = %v for the query %s, want none asked for", features, query)
	}
}

// TestWorkItemInclude_DevelopmentOfEachBuild_AsksForWhatItsSchemaHas names the
// one feature every instance has that holds a field only Enterprise Edition's
// schema defines, its feature flags. Community Edition 19.7.0 refused the whole
// read over that field; it is asked for the rest of the feature.
func TestWorkItemInclude_DevelopmentOfEachBuild_AsksForWhatItsSchemaHas(t *testing.T) {
	for _, tc := range []struct {
		build string
		flags bool
	}{{"false", false}, {"true", true}} {
		t.Run("enterprise "+tc.build, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"version":"19.7.0","revision":"abc","enterprise":`+tc.build+`}`)
			}))
			if _, err := client.Initialize(t.Context()); err != nil {
				t.Fatalf("initialize the client: %v", err)
			}
			_, include, err := IncludeWorkItemFeatures(t.Context(), []string{"development"}, WorkItemFeatureNames())
			if err != nil {
				t.Fatalf("IncludeWorkItemFeatures: %v", err)
			}
			req, err := retryablehttp.NewRequestWithContext(t.Context(), http.MethodPost, "https://gitlab.example.com/api/graphql",
				[]byte(`{"query":"{ workItem(iid: $iid) { id } }","variables":{}}`))
			if err != nil {
				t.Fatalf("build the request: %v", err)
			}
			if err = SendWorkItemInclude(client, include)(req); err != nil {
				t.Fatalf("SendWorkItemInclude: %v", err)
			}
			sent, err := req.BodyBytes()
			if err != nil {
				t.Fatalf("read the request: %v", err)
			}
			if !strings.Contains(string(sent), "closingMergeRequests") || !strings.Contains(string(sent), "relatedBranches") {
				t.Errorf("the read asks for %s, want the merge requests and branches of development", sent)
			}
			if got := strings.Contains(string(sent), "featureFlags"); got != tc.flags {
				t.Errorf("the read asks for the feature flags: %t, want %t: %s", got, tc.flags, sent)
			}
		})
	}
}

// TestGraphQLSelection_AMarkedField_IsLeftOutOnCommunityAlone holds the
// selection written for Community Edition to the fields its schema has: one a
// license pays for and one another edition alone has are both left out, by the
// tag each carries, and every other build is asked for all three.
func TestGraphQLSelection_AMarkedField_IsLeftOutOnCommunityAlone(t *testing.T) {
	type marked struct {
		State  string `json:"state"`
		Weight int    `json:"weight"  tier:"premium"`
		Flags  int    `json:"flags"   build:"ee"`
	}
	for _, tc := range []struct {
		name      string
		community bool
		want      string
	}{
		{"Community Edition", true, " { state }"},
		{"another build", false, " { state weight flags }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selection := graphQLSelection{community: tc.community}
			selection.writeObject(reflect.TypeFor[marked]())
			if got := selection.String(); got != tc.want {
				t.Errorf("the selection is %q, want %q", got, tc.want)
			}
		})
	}
}

// TestWorkItemInclude_NotOffered_IsRefused verifies a feature the action does
// not offer is refused by naming the ones it does.
func TestWorkItemInclude_NotOffered_IsRefused(t *testing.T) {
	_, _, err := IncludeWorkItemFeatures(t.Context(), []string{"notes", "severity"}, []string{"notes", "participants"})
	if err == nil || err.Error() != `invalid include "severity", must be one of: notes, participants` {
		t.Errorf("error = %v, want the refusal of severity", err)
	}
}

// TestWorkItemInclude_UnreadableAnswer_IsAnError verifies an answer the
// features do not decode from fails the read rather than losing them.
func TestWorkItemInclude_UnreadableAnswer_IsAnError(t *testing.T) {
	_, include, err := IncludeWorkItemFeatures(t.Context(), []string{"severity"}, WorkItemFeatureNames())
	if err != nil {
		t.Fatalf("IncludeWorkItemFeatures: %v", err)
	}
	if _, err = include.Features(); err == nil {
		t.Error("Features before any answer reported no error")
	}
}

// TestWorkItemInclude_Hint_NamesWhatToChange verifies the two refusals the
// include brings about say what to send instead, and no other refusal is
// blamed on it.
func TestWorkItemInclude_Hint_NamesWhatToChange(t *testing.T) {
	named, none := &WorkItemInclude{names: []string{"notes"}}, &WorkItemInclude{}
	tooComplex := errors.New("GraphQL query failed (GraphQL errors: Query has complexity of 300, which exceeds max complexity of 250)")
	cases := []struct {
		name    string
		include *WorkItemInclude
		err     error
		want    string
	}{
		{"too complex", named, tooComplex, "name fewer widgets"},
		{"unknown widget", &WorkItemInclude{names: []string{"notes", "agent_plan"}}, errors.New("Field 'agentPlan' doesn't exist on type 'WorkItemFeatures'"), "out of include"},
		{"the one widget named", &WorkItemInclude{names: []string{"agent_plan"}}, errors.New("Field 'agentPlan' doesn't exist on type 'WorkItemFeatures'"), "out of include"},
		{"unknown field of a widget", named, errors.New("Field 'softwareFactory' doesn't exist on type 'WorkItemWidgetAgentPlan'"), "out of include"},
		{"widget client-go selects", &WorkItemInclude{names: []string{"agent_plan"}}, errors.New("Field 'agentPlan' doesn't exist on type 'WorkItemFeatures', Field 'color' doesn't exist on type 'WorkItemFeatures'"), ""},
		{"something else", named, errors.New("404 Not Found"), ""},
		{"nothing named", none, tooComplex, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.include.Hint(tc.err)
			if (got == "") != (tc.want == "") || !strings.Contains(got, tc.want) {
				t.Errorf("Hint = %q, want one holding %q", got, tc.want)
			}
		})
	}
}

// TestWorkItemIncludeOverride_PublishesTheFeaturesOffered verifies the schema
// closes the entries of include to the features an action offers.
func TestWorkItemIncludeOverride_PublishesTheFeaturesOffered(t *testing.T) {
	override := WorkItemIncludeOverride([]string{"notes", "participants"})
	if want := []any{"notes", "participants"}; override.PropertyPath != "include" || !override.Items || !reflect.DeepEqual(override.Values["enum"], want) {
		t.Errorf("override = %+v, want the entries of include closed to %v", override, want)
	}
}

// TestWriteWorkItemFeatures_CardShowsWhatWasAskedFor verifies the card shows
// the widgets as the answer carries them, says so when the item has none of
// the ones named, and is as it was when the call named none.
func TestWriteWorkItemFeatures_CardShowsWhatWasAskedFor(t *testing.T) {
	cases := []struct {
		name     string
		features *WorkItemFeatures
		want     string
	}{
		{"none asked for", nil, "## Card\n\n"},
		{"none there", &WorkItemFeatures{}, "## Card\n\nGitLab answered none of the widgets include names: the item has none of them, or the token may not read them.\n"},
		{"one", &WorkItemFeatures{Severity: &WorkItemSeverityFeature{Severity: "HIGH"}}, "## Card\n\n### Included widgets\n\n```json\n{\n  \"severity\": {\n    \"severity\": \"HIGH\"\n  }\n}\n```\n"},
		{"an instant", &WorkItemFeatures{AgentPlan: &WorkItemAgentPlanFeature{UpdatedAt: "2026-12-01T10:30:00Z"}}, "## Card\n\n### Included widgets\n\n```json\n{\n  \"agent_plan\": {\n    \"ai_planning_enabled\": false,\n    \"has_content\": false,\n    \"updated_at\": \"1 Dec 2026 10:30 UTC\"\n  }\n}\n```\n"},
		{"one JSON has no spelling for", &WorkItemFeatures{CustomFields: &WorkItemCustomFieldsFeature{CustomFieldValues: []WorkItemCustomFieldOutput{{NumberValue: new(math.NaN())}}}}, "## Card\n\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			WriteWorkItemFeatures(NewCard(&b, "Card"), tc.features)
			if b.String() != tc.want {
				t.Errorf("card = %q, want %q", b.String(), tc.want)
			}
		})
	}
}
