// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains canonical-route tests for issue actions.
package issues

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestActionIDs_AreTheDomainPlusTheSpecName holds each action ID this
// package names to the domain and the spec name it is registered under, the
// property the IDs kept by being concatenated from the two before they were
// written out.
func TestActionIDs_AreTheDomainPlusTheSpecName(t *testing.T) {
	for _, tc := range []struct{ id, spec string }{
		{actionIssueCreate, specCreate},
		{actionIssueGet, specGet},
		{actionIssueList, specList},
		{actionIssueListGroup, specListGroup},
		{actionIssueUpdate, specUpdate},
		{actionIssueDelete, specDelete},
		{actionIssueSubscribe, specSubscribe},
		{actionIssueUnsubscribe, specUnsubscribe},
		{actionIssueTimeEstSet, specTimeEstimateSet},
		{actionIssueTimeEstReset, specTimeEstimateReset},
		{actionIssueSpentTimeAdd, specSpentTimeAdd},
		{actionIssueSpentTimeReset, specSpentTimeReset},
		{actionIssueTimeStatsGet, specTimeStatsGet},
		{actionIssueMRsClosing, specMRsClosing},
		{actionIssueMRsRelated, specMRsRelated},
		{actionIssueMove, specMove},
		{actionIssueClone, specClone},
		{actionIssueMetricImageList, specMetricImageList},
		{actionIssueMetricImageUpload, specMetricImageUpload},
		{actionIssueMetricImageUpdate, specMetricImageUpdate},
		{actionIssueMetricImageDelete, specMetricImageDelete},
		{actionIssueNoteList, "note_list"},
		{actionIssueNoteCreate, "note_create"},
	} {
		t.Run(tc.spec, func(t *testing.T) {
			if want := domainIssue + tc.spec; tc.id != want {
				t.Errorf("action ID = %q, want %q, the domain plus the spec name", tc.id, want)
			}
		})
	}
}

// TestActionSpecs_CallRoutes exercises issue actions through their canonical routes.
func TestActionSpecs_CallRoutes(t *testing.T) {
	byTool := issueSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))))
	pid := testProjectID

	tests := []struct {
		tool string
		args map[string]any
	}{
		{"gitlab_issue_create", map[string]any{"project_id": pid, "title": "Test"}},
		{"gitlab_issue_get", map[string]any{"project_id": pid, "issue_iid": 10}},
		{"gitlab_issue_get_by_id", map[string]any{"issue_id": 10}},
		{"gitlab_issue_list", map[string]any{"project_id": pid}},
		{"gitlab_issue_list_all", map[string]any{}},
		{"gitlab_issue_list_group", map[string]any{"group_id": "99"}},
		{"gitlab_issue_update", map[string]any{"project_id": pid, "issue_iid": 10, "title": "Updated"}},
		{"gitlab_issue_delete", map[string]any{"project_id": pid, "issue_iid": 10}},
		{"gitlab_issue_reorder", map[string]any{"project_id": pid, "issue_iid": 10, "move_after_id": 5}},
		{"gitlab_issue_move", map[string]any{"project_id": pid, "issue_iid": 10, "to_project_id": 99}},
		{"gitlab_issue_subscribe", map[string]any{"project_id": pid, "issue_iid": 10}},
		{"gitlab_issue_unsubscribe", map[string]any{"project_id": pid, "issue_iid": 10}},
		{"gitlab_issue_create_todo", map[string]any{"project_id": pid, "issue_iid": 10}},
		{"gitlab_issue_time_estimate_set", map[string]any{"project_id": pid, "issue_iid": 10, "duration": "3h"}},
		{"gitlab_issue_time_estimate_reset", map[string]any{"project_id": pid, "issue_iid": 10}},
		{"gitlab_issue_spent_time_add", map[string]any{"project_id": pid, "issue_iid": 10, "duration": "1h"}},
		{"gitlab_issue_spent_time_reset", map[string]any{"project_id": pid, "issue_iid": 10}},
		{"gitlab_issue_time_stats_get", map[string]any{"project_id": pid, "issue_iid": 10}},
		{"gitlab_issue_participants", map[string]any{"project_id": pid, "issue_iid": 10}},
		{"gitlab_issue_mrs_closing", map[string]any{"project_id": pid, "issue_iid": 10}},
		{"gitlab_issue_mrs_related", map[string]any{"project_id": pid, "issue_iid": 10}},
		{toolIssueClone, map[string]any{"project_id": pid, "issue_iid": 10, "to_project_id": 99, "with_notes": true}},
		{toolIssueUserAgentDetail, map[string]any{"project_id": pid, "issue_iid": 10}},
		{toolIssueMetricImageList, map[string]any{"project_id": pid, "issue_iid": 10}},
		{toolIssueMetricImageUpload, map[string]any{"project_id": pid, "issue_iid": 10, "filename": "chart.png", "content_base64": "iVBORw0KGgo="}},
		{toolIssueMetricImageUpdate, map[string]any{"project_id": pid, "issue_iid": 10, "metric_image_id": 23, "url_text": "dashboard"}},
		{toolIssueMetricImageDelete, map[string]any{"project_id": pid, "issue_iid": 10, "metric_image_id": 23, "confirm": true}},
	}

	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			result, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.tool, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.tool)
			}
		})
	}
}

// TestGroupActionSpecs_CallRoutes exercises issue actions exposed through the group meta-tool.
func TestGroupActionSpecs_CallRoutes(t *testing.T) {
	byTool := issueSpecsByTool(t, GroupActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))))

	result, err := byTool["gitlab_issue_list_group"].Route.Handler(t.Context(), map[string]any{"group_id": "99"})
	if err != nil {
		t.Fatalf("Route.Handler(gitlab_issue_list_group) error: %v", err)
	}
	if result == nil {
		t.Fatal("Route.Handler(gitlab_issue_list_group) returned nil")
	}
	spec := byTool["gitlab_issue_list_group"]
	if !spec.ReadOnly || !spec.Idempotent {
		t.Fatalf("group issue spec read-only/idempotent = %v/%v, want true/true", spec.ReadOnly, spec.Idempotent)
	}
}

// TestActionSpecs_UpdateStateEventGuidance verifies issue update exposes the
// state transition hints needed by meta and dynamic surfaces.
func TestActionSpecs_UpdateStateEventGuidance(t *testing.T) {
	byTool := issueSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))))
	spec := byTool["gitlab_issue_update"]

	if !strings.Contains(spec.Usage, "state_event") || !strings.Contains(spec.Usage, "issue.close") || !strings.Contains(spec.Usage, "issue.reopen") {
		t.Fatalf("Usage = %q, want state_event and lifecycle alias guidance", spec.Usage)
	}
	guidance, ok := spec.ParameterGuidance["state_event"]
	if !ok {
		t.Fatal("state_event parameter guidance missing")
	}
	if guidance.SemanticRole != "issue_state_transition" {
		t.Fatalf("state_event guidance = %+v, want transition role", guidance)
	}
	// The binding is served verbatim to a model, so it has to name the
	// parameter as the caller spells it. Asking only that it contains "close"
	// admitted `{paramStateEvent:"close"}`, which is the Go constant's
	// identifier rather than its value, and told a model to send a key that
	// does not exist.
	if guidance.ExampleBinding != `params.`+paramStateEvent+`:"close"` {
		t.Fatalf("state_event ExampleBinding = %q, want the parameter named as a caller spells it", guidance.ExampleBinding)
	}

	properties, ok := spec.Route.InputSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("InputSchema properties missing: %#v", spec.Route.InputSchema)
	}
	stateEventSchema, ok := properties["state_event"].(map[string]any)
	if !ok {
		t.Fatalf("state_event schema missing: %#v", properties["state_event"])
	}
	values, ok := stateEventSchema["enum"].([]any)
	if !ok || len(values) != 2 || values[0] != "close" || values[1] != "reopen" {
		t.Fatalf("state_event enum = %#v, want close/reopen", stateEventSchema["enum"])
	}
}

// TestActionSpecs_PrimaryMetadata verifies richer catalog metadata for the
// primary issue actions surfaced most often in meta and dynamic workflows.
func TestActionSpecs_PrimaryMetadata(t *testing.T) {
	byTool := issueSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))))

	createSpec := byTool["gitlab_issue_create"]
	if !strings.Contains(createSpec.Usage, "Create a new issue in a known project") {
		t.Fatalf("create Usage = %q", createSpec.Usage)
	}
	if !slices.Contains(createSpec.Aliases, "file issue") {
		t.Fatalf("create Aliases = %v, want file issue", createSpec.Aliases)
	}
	if guidance := createSpec.ParameterGuidance["title"]; guidance.SemanticRole != "issue_title" {
		t.Fatalf("create title guidance = %+v, want issue_title", guidance)
	}
	if !strings.Contains(createSpec.IndividualTool.Description, "Returns:") || !strings.Contains(createSpec.IndividualTool.Description, "See also:") {
		t.Fatalf("create description = %q, want Returns/See also sections", createSpec.IndividualTool.Description)
	}

	getSpec := byTool["gitlab_issue_get"]
	if !strings.Contains(getSpec.Usage, "project_id plus issue_iid") {
		t.Fatalf("get Usage = %q", getSpec.Usage)
	}
	if guidance := getSpec.ParameterGuidance["issue_iid"]; guidance.SemanticRole != "issue_iid" {
		t.Fatalf("get issue_iid guidance = %+v, want issue_iid", guidance)
	}
	// The note list is issue.note_list. This assertion asked for
	// issue.notes_list, which is not an action, so it was holding the spec to
	// a cross-link a model could not follow.
	if !slices.Contains(getSpec.RelatedActions, actionIssueNoteList) {
		t.Fatalf("get RelatedActions = %v, want %s", getSpec.RelatedActions, actionIssueNoteList)
	}

	listSpec := byTool["gitlab_issue_list"]
	if !slices.Contains(listSpec.Aliases, "list project issues") {
		t.Fatalf("list Aliases = %v, want list project issues", listSpec.Aliases)
	}
	if guidance := listSpec.ParameterGuidance["order_by"]; guidance.SemanticRole != "issue_list_sort_field" {
		t.Fatalf("list order_by guidance = %+v, want issue_list_sort_field", guidance)
	}

	// The list_all usage is held to what it says about scope by
	// TestActionSpecs_ListAll_SaysWhatAnOmittedScopeReturns. This used to
	// assert "across all accessible projects", which pinned the sentence that
	// told a model an omitted scope listed everything (issue 1172).
	if allSpec := byTool["gitlab_issue_list_all"]; !slices.Contains(allSpec.Aliases, "list all issues") {
		t.Fatalf("list_all Aliases = %v, want list all issues", allSpec.Aliases)
	}

	// The issue.list_group canonical action (projected from ActionSpecs) must
	// carry natural-language aliases so it is not aliases_only (1:1 audit). They
	// must be DISTINCT from the group.issues projection's aliases because the
	// action catalog rejects an alias that maps to two canonical actions.
	listGroupSpec := byTool["gitlab_issue_list_group"]
	if !slices.Contains(listGroupSpec.Aliases, "group-scoped issue list") {
		t.Fatalf("issue.list_group Aliases = %v, want group-scoped issue list", listGroupSpec.Aliases)
	}
	if len(listGroupSpec.Aliases) < 2 {
		t.Fatalf("issue.list_group Aliases = %v, want natural-language aliases beyond the tool name", listGroupSpec.Aliases)
	}

	groupSpecs := issueSpecsByTool(t, GroupActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))))
	groupSpec := groupSpecs["gitlab_issue_list_group"]
	if !slices.Contains(groupSpec.Aliases, "list group issues") {
		t.Fatalf("group list Aliases = %v, want list group issues", groupSpec.Aliases)
	}
	// No alias may appear on both projections (catalog uniqueness invariant).
	for _, a := range listGroupSpec.Aliases {
		if slices.Contains(groupSpec.Aliases, a) {
			t.Fatalf("alias %q present on both issue.list_group and group.issues projections", a)
		}
	}
	if guidance := groupSpec.ParameterGuidance["group_id"]; guidance.SemanticRole != "scope_group" {
		t.Fatalf("group_id guidance = %+v, want scope_group", guidance)
	}
}

// TestActionSpecs_DeleteOutput verifies issue delete preserves its success message.
func TestActionSpecs_DeleteOutput(t *testing.T) {
	byTool := issueSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))))

	result, err := byTool["gitlab_issue_delete"].Route.Handler(t.Context(), map[string]any{"project_id": testProjectID, "issue_iid": 10})
	if err != nil {
		t.Fatalf("Route.Handler(gitlab_issue_delete) error: %v", err)
	}
	out, ok := result.(toolutil.DeleteOutput)
	if !ok {
		t.Fatalf("Route.Handler(gitlab_issue_delete) returned %T, want toolutil.DeleteOutput", result)
	}
	if out.Message != "Successfully deleted issue #10 from project 42." {
		t.Fatalf("delete message = %q", out.Message)
	}
}

// TestActionSpecs_DeleteErrorPropagates verifies issue delete backend errors propagate.
func TestActionSpecs_DeleteErrorPropagates(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
			return
		}
		http.NotFound(w, r)
	}))
	byTool := issueSpecsByTool(t, ActionSpecs(client))

	_, err := byTool["gitlab_issue_delete"].Route.Handler(t.Context(), map[string]any{"project_id": testProjectID, "issue_iid": 10})
	if err == nil {
		t.Fatal("Route.Handler(gitlab_issue_delete) expected error")
	}
}

// TestActionSpecs_GetEmbedsCanonicalResource preserves the rich individual
// result shape that gitlab_issue_get exposed before catalog projection: the
// spec declares the canonical resource, and the dispatchers embed it the way
// [toolutil.EmbedCanonicalResource] does here with the call's parameters.
func TestActionSpecs_GetEmbedsCanonicalResource(t *testing.T) {
	byTool := issueSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))))
	spec := byTool["gitlab_issue_get"]
	if spec.EmbeddedResourcePolicy != toolutil.ActionSpecEmbeddedAlways || spec.EmbeddedResource != "gitlab://project/{project_id}/issue/{issue_iid}" {
		t.Fatalf("issue.get embedded resource = policy %q template %q", spec.EmbeddedResourcePolicy, spec.EmbeddedResource)
	}

	params := map[string]any{"project_id": testProjectID, "issue_iid": 10}
	raw, err := spec.Route.Handler(t.Context(), params)
	if err != nil {
		t.Fatalf("Route.Handler(gitlab_issue_get) error: %v", err)
	}
	out, ok := raw.(getOutput)
	if !ok {
		t.Fatalf("Route.Handler(gitlab_issue_get) returned %T, want getOutput", raw)
	}
	result := toolutil.MarkdownForResult(out)
	if result == nil {
		t.Fatal("MarkdownForResult(getOutput) returned nil")
	}
	toolutil.EmbedCanonicalResource(result, spec.EmbeddedResource, params, out)
	var found *mcp.EmbeddedResource
	for _, content := range result.Content {
		if embedded, isEmbedded := content.(*mcp.EmbeddedResource); isEmbedded {
			found = embedded
			break
		}
	}
	if found == nil || found.Resource == nil {
		t.Fatal("expected EmbeddedResource in gitlab_issue_get markdown result")
	}
	if found.Resource.URI != "gitlab://project/42/issue/10" {
		t.Fatalf("embedded URI = %q, want gitlab://project/42/issue/10", found.Resource.URI)
	}
	if found.Resource.MIMEType != "application/json" {
		t.Fatalf("embedded MIME = %q, want application/json", found.Resource.MIMEType)
	}
	if found.Resource.Text == "" {
		t.Fatal("embedded Text payload empty")
	}
}

// TestCatalogSurface_DeleteConfirmDeclined covers destructive confirmation when the user declines.
func TestCatalogSurface_DeleteConfirmDeclined(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	byTool := issueSpecsByTool(t, ActionSpecs(client))

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	toolutil.RegisterSurfaceToolFromSpec(server, byTool["gitlab_issue_delete"], toolutil.SurfaceToolRegisterOptions{
		Description: "Test issue destructive confirmation.",
		Icons:       toolutil.IconIssue,
	})

	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	serverSession, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "decline"}, nil
		},
	})
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		session.Close()
		_ = serverSession.Wait()
	})

	result, callErr := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "gitlab_issue_delete",
		Arguments: map[string]any{"project_id": testProjectID, "issue_iid": 10},
	})
	if callErr != nil {
		t.Fatalf("CallTool error: %v", callErr)
	}
	if result == nil {
		t.Fatal("expected non-nil result for declined confirmation")
	}
}

// TestActionSpecs_ListAll_SaysWhatAnOmittedScopeReturns holds every text a
// model reads about issue.list_all to the default of the route it calls.
//
// GET /issues answers with scope=created_by_me when no scope is sent, so a
// call naming no scope returns the issues the caller opened and nobody
// else's. The usage, the individual tool's description and the scope
// parameter described the action as listing the issues visible to the caller
// across every accessible project, which is what scope=all does (issue 1172).
// Each text is served on its own by some surface, so each has to say both
// halves: what an omitted scope returns, and the value that lists everything.
//
// GitLab.com may refuse that value on this route, and the usage recommended it
// for a cross-project overview, which led a model there to a 400 (issue 1779).
// So each text also says that GitLab.com may refuse it and what answers there
// when it does: the two scopes it accepts, or a group's or a project's list,
// which the usage names by their canonical IDs. The refusal is conditional:
// GitLab.com applies it behind restrict_global_issues_scope_all, a flag whose
// actor is the caller and which it is rolling out to a share of users, so no
// text may say that GitLab.com refuses the value outright and steer a caller
// it still answers away from a working read.
//
// Whatever the scope, GET /issues leaves out the issues of archived projects,
// since non_archived defaults to true, so each text bounds scope=all to the
// projects that are not archived and none of them reads as a complete list of
// what the caller can see, and the usage and the description name the filter
// that returns the rest.
func TestActionSpecs_ListAll_SaysWhatAnOmittedScopeReturns(t *testing.T) {
	spec := issueSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))))["gitlab_issue_list_all"]
	scopeDescription, _ := servedProperty(t, spec, "scope")["description"].(string)
	for _, tt := range []struct {
		name      string
		text      string
		fragments []string
	}{
		{"usage", spec.Usage, []string{"omitted", "scope=created_by_me", "scope=all", "GitLab.com may refuse scope=all", "When it does", "scope=assigned_to_me", actionIssueListGroup + " or " + actionIssueList + ",", "not archived", "issues of archived projects unless non_archived is false"}},
		{"individual description", spec.IndividualTool.Description, []string{"omitted", "scope=created_by_me", "scope=all", "GitLab.com may refuse", "if it does", "scope=assigned_to_me", "a group's or a project's issues", "not archived", "non_archived=false for an archived project's issues"}},
		{"scope parameter", scopeDescription, []string{"omitted", "created_by_me", "all (every issue", "GitLab.com may refuse", "if it does", "a group's or a project's issues", "not archived"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, fragment := range tt.fragments {
				if !strings.Contains(tt.text, fragment) {
					t.Errorf("%s = %q, want it to carry %q", tt.name, tt.text, fragment)
				}
			}
			if strings.Contains(tt.text, "GitLab.com refuses") {
				t.Errorf("%s = %q, which says GitLab.com refuses scope=all outright; it refuses it only for the users its feature flag is enabled for", tt.name, tt.text)
			}
		})
	}
}

// TestActionSpecs_ListGroup_SaysArchivedProjectsAreLeftOut holds both
// projections of the group issue list to the default of the route they call:
// GET /groups/:id/issues defaults non_archived to true, so the list leaves out
// the issues of the group's archived projects, and each usage says so and names
// the filter and the project list that return them.
func TestActionSpecs_ListGroup_SaysArchivedProjectsAreLeftOut(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	specs := map[string]toolutil.ActionSpec{}
	for _, spec := range append(ActionSpecs(client), GroupActionSpecs(client)...) {
		specs[spec.Name] = spec
	}
	for _, name := range []string{specListGroup, specGroupIssues} {
		t.Run(name, func(t *testing.T) {
			spec, ok := specs[name]
			if !ok {
				t.Fatalf("no spec named %q", name)
			}
			for _, fragment := range []string{"issues of archived projects unless non_archived is false", actionIssueList + "."} {
				if !strings.Contains(spec.Usage, fragment) {
					t.Errorf("usage = %q, want it to carry %q", spec.Usage, fragment)
				}
			}
		})
	}
	if description := specs[specGroupIssues].IndividualTool.Description; !strings.Contains(description, "not archived") {
		t.Errorf("individual description = %q, want it to say archived projects are left out", description)
	}
}

// TestActionSpecs_IssueLists_PublishDueDateAsTheKeywordsGitLabMatches holds
// the due_date filter of every issue listing to what GitLab's finder matches:
// one of eight keywords, and no date. The schema used to carry format "date"
// from the name alone, so a model sent a date, GitLab matched it against no
// keyword and answered with the list unfiltered (issue 1308).
func TestActionSpecs_IssueLists_PublishDueDateAsTheKeywordsGitLabMatches(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	specs := map[string]toolutil.ActionSpec{}
	for _, spec := range append(ActionSpecs(client), GroupActionSpecs(client)...) {
		specs[spec.Name] = spec
	}
	for _, name := range []string{specList, specListAll, specListGroup, specGroupIssues} {
		t.Run(name, func(t *testing.T) {
			spec, ok := specs[name]
			if !ok {
				t.Fatalf("no spec named %q", name)
			}
			dueDate := servedProperty(t, spec, "due_date")
			if format, has := dueDate["format"]; has {
				t.Errorf("%s due_date format = %v, want none: it is a keyword filter", name, format)
			}
			enum, _ := dueDate["enum"].([]any)
			got := make([]string, 0, len(enum))
			for _, value := range enum {
				got = append(got, value.(string))
			}
			if !slices.Equal(got, dueDateFilterKeywords) {
				t.Errorf("%s due_date enum = %v, want %v", name, got, dueDateFilterKeywords)
			}
		})
	}
}

// TestActionSpecs_IssueLists_OfferOnlyTheNegatedFiltersGitLabReads holds the
// not_ filters of every issue listing to the members GitLab declares in the
// not[...] hash of its three issue list routes, the negatable_issue_filter_params
// of lib/api/issues.rb: the finder is handed the declared params alone, so
// not[search], not[in] and not[my_reaction_emoji] were dropped and the list
// came back unfiltered. An author and an assignee are declared as one integer
// each, so a list of them was read as its last ID.
func TestActionSpecs_IssueLists_OfferOnlyTheNegatedFiltersGitLabReads(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	specs := map[string]toolutil.ActionSpec{}
	for _, spec := range append(ActionSpecs(client), GroupActionSpecs(client)...) {
		specs[spec.Name] = spec
	}
	want := []string{
		"not_assignee_id", "not_assignee_username", "not_author_id",
		"not_author_username", "not_iids", "not_iteration_id", "not_iteration_title",
		"not_labels", "not_milestone", "not_milestone_id", "not_weight",
	}
	for _, name := range []string{specList, specListAll, specListGroup, specGroupIssues} {
		t.Run(name, func(t *testing.T) {
			spec, ok := specs[name]
			if !ok {
				t.Fatalf("no spec named %q", name)
			}
			properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
			var got []string
			for property := range properties {
				if strings.HasPrefix(property, "not_") {
					got = append(got, property)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("%s offers %v, want %v", name, got, want)
			}
			for _, field := range []string{"not_assignee_id", "not_author_id"} {
				if kind := fmt.Sprint(servedProperty(t, spec, field)["type"]); kind != "[null integer]" {
					t.Errorf("%s %s type = %s, want one integer, the one ID GitLab takes", name, field, kind)
				}
			}
		})
	}
}

// gitlabIssueOrderByFields is every value GitLab's three issue list routes
// accept for order_by, written out from GitLab's source rather than read from
// the package: the sort_options of lib/api/helpers/issues_helpers.rb, which
// GET /issues, GET /groups/:id/issues and GET /projects/:id/issues all
// declare as the values of order_by through the issues_params block of
// lib/api/issues.rb, and weight, which the Enterprise Edition override in
// ee/lib/ee/api/helpers/issues_helpers.rb appends. Grape answers any other
// value with a 400 before the finder runs.
var gitlabIssueOrderByFields = []string{
	"created_at", "due_date", "label_priority", "milestone_due", "popularity",
	"priority", "relative_position", "title", "updated_at", "weight",
}

// TestActionSpecs_IssueLists_PublishOrderByAsTheFieldsGitLabSortsBy holds the
// order_by of every issue listing to the values GitLab's routes accept, in
// the enum and in the description a model reads beside it. The description
// listed every value but title, the one alphabetical order needs, and the
// enum offered id, which GitLab refuses (issue 1688, P6).
func TestActionSpecs_IssueLists_PublishOrderByAsTheFieldsGitLabSortsBy(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	specs := map[string]toolutil.ActionSpec{}
	for _, spec := range append(ActionSpecs(client), GroupActionSpecs(client)...) {
		specs[spec.Name] = spec
	}
	for _, name := range []string{specList, specListAll, specListGroup, specGroupIssues} {
		t.Run(name, func(t *testing.T) {
			spec, ok := specs[name]
			if !ok {
				t.Fatalf("no spec named %q", name)
			}
			orderBy := servedProperty(t, spec, "order_by")
			if got := stringEnum(orderBy); !slices.Equal(got, gitlabIssueOrderByFields) {
				t.Errorf("%s order_by enum = %v, want %v", name, got, gitlabIssueOrderByFields)
			}
			description, _ := orderBy["description"].(string)
			named := snakeCaseWords(description)
			for _, field := range gitlabIssueOrderByFields {
				// The description is one for every instance, so it leaves the
				// value a license pays for to the enum, which the catalog
				// prunes.
				need, paid := spec.Route.MemberNeeds[toolutil.ValuePath("order_by", field)]
				if named[field] == paid {
					t.Errorf("%s order_by description = %q, want it to name %s = %t", name, description, field, !paid)
				}
				if paid != (field == "weight") || paid && need != "premium" {
					t.Errorf("%s order_by=%s needs %q, want weight alone to need premium", name, field, need)
				}
			}
		})
	}
	t.Run("list guidance", func(t *testing.T) {
		guidance := specs[specList].ParameterGuidance["order_by"]
		if !strings.Contains(guidance.ValueSource, "title for alphabetical order") {
			t.Errorf("list order_by guidance value source = %q, want it to offer title for alphabetical order", guidance.ValueSource)
		}
	})
}

// stringEnum returns the enum a served schema property carries, as strings.
func stringEnum(property map[string]any) []string {
	enum, _ := property["enum"].([]any)
	values := make([]string, 0, len(enum))
	for _, value := range enum {
		values = append(values, value.(string))
	}
	return values
}

// snakeCaseWords returns the set of lowercase snake_case words text carries,
// so a field name is matched as a whole word and not inside a longer one.
func snakeCaseWords(text string) map[string]bool {
	words := map[string]bool{}
	for _, word := range strings.FieldsFunc(text, func(r rune) bool { return r != '_' && (r < 'a' || r > 'z') }) {
		words[word] = true
	}
	return words
}

// TestCatalogSurface_IssueListOrderBy_SendsTitleAndRefusesID calls the
// individual issue list tool as a model does. order_by=title reaches GitLab
// as it was asked, and order_by=id, which GitLab answers with a 400, is
// refused by the served schema before any request is sent.
func TestCatalogSurface_IssueListOrderBy_SendsTitleAndRefusesID(t *testing.T) {
	tests := []struct {
		name     string
		orderBy  string
		wantSent bool
	}{
		{name: "title reaches GitLab", orderBy: "title", wantSent: true},
		{name: "id is refused before any request", orderBy: "id", wantSent: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent atomic.Pointer[string]
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				orderBy := r.URL.Query().Get("order_by")
				sent.Store(&orderBy)
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
			toolutil.RegisterSurfaceToolFromSpec(server, issueSpecsByTool(t, ActionSpecs(client))["gitlab_issue_list"], toolutil.SurfaceToolRegisterOptions{
				Description: "Test issue list ordering.",
				Icons:       toolutil.IconIssue,
			})
			st, ct := mcp.NewInMemoryTransports()
			serverSession, err := server.Connect(t.Context(), st, nil)
			if err != nil {
				t.Fatalf("server connect: %v", err)
			}
			session, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0.0.1"}, nil).Connect(t.Context(), ct, nil)
			if err != nil {
				t.Fatalf("client connect: %v", err)
			}
			t.Cleanup(func() {
				session.Close()
				_ = serverSession.Wait()
			})

			result, callErr := session.CallTool(t.Context(), &mcp.CallToolParams{
				Name:      "gitlab_issue_list",
				Arguments: map[string]any{"project_id": testProjectID, "order_by": tt.orderBy},
			})
			refused := callErr != nil || result.IsError
			got := sent.Load()
			if tt.wantSent {
				if refused {
					t.Fatalf("CallTool(order_by=%s) refused: err %v, result %+v", tt.orderBy, callErr, result)
				}
				switch {
				case got == nil:
					t.Errorf("order_by=%s sent no request, want one carrying it", tt.orderBy)
				case *got != tt.orderBy:
					t.Errorf("order_by sent = %q, want %q", *got, tt.orderBy)
				}
				return
			}
			if !refused {
				t.Errorf("CallTool(order_by=%s) = %+v, want it refused by the schema", tt.orderBy, result)
			}
			if got != nil {
				t.Errorf("order_by=%s reached GitLab as %q, want no request", tt.orderBy, *got)
			}
		})
	}
}

// servedProperty returns the schema the served input schema of spec carries
// for the named parameter, with every override already applied.
func servedProperty(t *testing.T, spec toolutil.ActionSpec, name string) map[string]any {
	t.Helper()
	properties, ok := spec.Route.InputSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("%s input schema carries no properties: %#v", spec.IndividualTool.Name, spec.Route.InputSchema)
	}
	property, ok := properties[name].(map[string]any)
	if !ok {
		t.Fatalf("%s input schema carries no %q property: %#v", spec.IndividualTool.Name, name, properties[name])
	}
	return property
}

func issueSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		toolName := spec.IndividualTool.Name
		if toolName == "" {
			t.Fatalf("spec %s missing IndividualTool.Name", spec.Name)
		}
		if _, exists := byTool[toolName]; exists {
			t.Fatalf("duplicate individual tool %q", toolName)
		}
		byTool[toolName] = spec
	}
	return byTool
}

// TestDecorateIssueMeta_UnknownToolIsNoOp verifies decorateIssueMeta leaves the
// options untouched for tools that have no entry in issueActionMeta (the early
// return path), e.g. actions whose dedicated spec builders already set rich
// metadata.
func TestDecorateIssueMeta_UnknownToolIsNoOp(t *testing.T) {
	opts := toolutil.ActionSpecOptions{
		Usage:          "original usage",
		Aliases:        []string{"original"},
		RelatedActions: []string{"issue.get"},
	}
	opts.IndividualTool.Description = "original description"

	decorateIssueMeta(&opts, "gitlab_issue_not_a_real_tool")

	if opts.Usage != "original usage" {
		t.Fatalf("Usage = %q, want unchanged", opts.Usage)
	}
	if !slices.Equal(opts.Aliases, []string{"original"}) {
		t.Fatalf("Aliases = %v, want unchanged", opts.Aliases)
	}
	if !slices.Equal(opts.RelatedActions, []string{"issue.get"}) {
		t.Fatalf("RelatedActions = %v, want unchanged", opts.RelatedActions)
	}
	if opts.IndividualTool.Description != "original description" {
		t.Fatalf("Description = %q, want unchanged", opts.IndividualTool.Description)
	}
}
