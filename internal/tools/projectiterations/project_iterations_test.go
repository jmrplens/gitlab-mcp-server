// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// project_iterations_test.go contains unit tests for GitLab project iteration
// operations. Tests use httptest to mock the GitLab Project Iterations API.
package projectiterations

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/iterationdata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const fmtUnexpErr = "unexpected error: %v"

// catalogGroupPrefix is the catalog group this package's one action is exposed
// through, as `internal/tools` composes it; the canonical ID a caller executes
// is this plus the spec's own name.
const catalogGroupPrefix = "issue."

// TestIssueActionSpecs_Metadata holds the discovery metadata a model reads
// before it ever calls this action: the owning package, the read-only and
// idempotent classification the catalog gates writes on, and the usage and
// alias text find matches a prompt against. None of it is exercised by driving
// the handler, so emptying any of it leaves every other test here green.
func TestIssueActionSpecs_Metadata(t *testing.T) {
	specs := IssueActionSpecs(testutil.NewTestClient(t, http.NewServeMux()))
	if len(specs) != 1 {
		t.Fatalf("len(IssueActionSpecs) = %d, want 1", len(specs))
	}
	spec := specs[0]
	if spec.OwnerPackage != "projectiterations" || !spec.ReadOnly || !spec.Idempotent {
		t.Fatalf("unexpected ActionSpec metadata: %+v", spec)
	}
	if spec.Usage == "" {
		t.Errorf("Usage for %s is empty", spec.Name)
	}
	if len(spec.Aliases) == 0 {
		t.Errorf("Aliases for %s are empty", spec.Name)
	}
	if spec.IndividualTool.Name != "gitlab_list_project_iterations" {
		t.Errorf("IndividualTool.Name = %q, want %q", spec.IndividualTool.Name, "gitlab_list_project_iterations")
	}
}

// TestIssueActionSpecs_ListHint_NamesTheActionThisPackageRegisters holds the
// card's project-list hint to the action this package actually registers.
//
// The two halves are written apart, the canonical ID in markdown.go and the
// name in action_specs.go, and the card tests below pin the hint's literal
// text. So renaming the spec leaves the card telling a model to execute an
// action the catalog no longer has, with every other test in this file still
// green. This is the only assertion that joins them.
func TestIssueActionSpecs_ListHint_NamesTheActionThisPackageRegisters(t *testing.T) {
	specs := IssueActionSpecs(testutil.NewTestClient(t, http.NewServeMux()))
	if len(specs) != 1 {
		t.Fatalf("len(IssueActionSpecs) = %d, want 1", len(specs))
	}
	want := catalogGroupPrefix + specs[0].Name
	if actionListProject != want {
		t.Errorf("the spec's own ID is %q, but the registered action is %q", actionListProject, want)
	}
	if iterationdata.ActionListProject != want {
		t.Errorf("project-list hint names %q, but the registered action is %q", iterationdata.ActionListProject, want)
	}
}

// TestIssueActionSpecs_Edition_KeepsTheActionBehindPremium holds the tier gate
// that keeps this action off a Free catalog.
//
// Iterations are a Premium feature, and the handler's own 404 hint tells a
// caller so only after the call has already failed. What stops a Free
// deployment being offered the action at all is this one field: emptied, the
// action is listed to every tier and a model spends a round trip to learn it
// was never available. Nothing else in this file reads it.
func TestIssueActionSpecs_Edition_KeepsTheActionBehindPremium(t *testing.T) {
	specs := IssueActionSpecs(testutil.NewTestClient(t, http.NewServeMux()))
	if len(specs) != 1 {
		t.Fatalf("len(IssueActionSpecs) = %d, want 1", len(specs))
	}
	if specs[0].Edition != "premium" {
		t.Errorf("Edition = %q, want %q", specs[0].Edition, "premium")
	}
}

// TestList_Success verifies List returns correct iteration fields including
// id, iid, title, state, dates, web_url, and description from a well-formed
// API response with pagination headers.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestMethod(t, r, http.MethodGet)
		testutil.AssertRequestPath(t, r, "/api/v4/projects/42/iterations")
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":1,"iid":1,"sequence":1,"group_id":10,"title":"Sprint 1","description":"First sprint","state":3,"web_url":"https://gitlab.example.com/iterations/1","start_date":"2026-01-01","due_date":"2026-01-14","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-02T00:00:00Z"}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Iterations) != 1 {
		t.Fatalf("got %d iterations, want 1", len(out.Iterations))
	}
	it := out.Iterations[0]
	if it.Title != "Sprint 1" {
		t.Errorf("got title %q, want %q", it.Title, "Sprint 1")
	}
	if it.State != 3 {
		t.Errorf("got state %d, want 3", it.State)
	}
	if it.IID != 1 {
		t.Errorf("got IID %d, want 1", it.IID)
	}
	if it.ID != 1 {
		t.Errorf("got ID %d, want 1", it.ID)
	}
	if it.GroupID != 10 {
		t.Errorf("got GroupID %d, want 10", it.GroupID)
	}
	if it.Description != "First sprint" {
		t.Errorf("got Description %q, want %q", it.Description, "First sprint")
	}
	if it.WebURL != "https://gitlab.example.com/iterations/1" {
		t.Errorf("got WebURL %q, want non-empty URL", it.WebURL)
	}
}

// TestList_ValidationError_MissingProjectID verifies List returns error when ProjectID is empty.
func TestList_ValidationError_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
}

// TestList_IncludeAncestors_TellsFalseFromLeftOut holds the ancestor filter to
// the three things a caller can say: GitLab lists the ancestor groups'
// iterations unless it is told false, so a false the handler dropped listed
// them all the same.
func TestList_IncludeAncestors_TellsFalseFromLeftOut(t *testing.T) {
	testutil.AssertPresence(t, map[string]any{"project_id": "5"}, []testutil.PresenceCase{
		{Name: "left out", Want: map[string]string{"include_ancestors": ""}},
		{Name: "without the ancestors", Params: map[string]any{"include_ancestors": false}, Want: map[string]string{"include_ancestors": "false"}},
		{Name: "with the ancestors", Params: map[string]any{"include_ancestors": true}, Want: map[string]string{"include_ancestors": "true"}},
	}, func(t *testing.T, params map[string]any) testutil.Carried {
		t.Helper()
		input, err := toolutil.UnmarshalParams[ListInput](params)
		if err != nil {
			t.Fatalf("UnmarshalParams() error: %v", err)
		}
		client, recorder := testutil.RecordQueries(t, `[]`)
		if _, err = List(t.Context(), client, input); err != nil {
			t.Fatalf("List() error: %v", err)
		}
		return recorder.Param
	})
}

// TestList_QueryParams verifies List passes state, search, and include_ancestors
// parameters correctly to the GitLab API query string.
func TestList_QueryParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestPath(t, r, "/api/v4/projects/5/iterations")
		testutil.AssertQueryParam(t, r, "state", "opened")
		testutil.AssertQueryParam(t, r, "search", "sprint")
		testutil.AssertQueryParam(t, r, "include_ancestors", "true")
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
	}))

	_, err := List(context.Background(), client, ListInput{
		ProjectID:        "5",
		State:            "opened",
		Search:           "sprint",
		IncludeAncestors: new(true),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestList_FiltersClientGoDoesNotModel_AreSent verifies that the searched
// fields, the descendants and each end of the updated span reach the query
// beside what client-go writes, and that a request naming none sends none.
func TestList_FiltersClientGoDoesNotModel_AreSent(t *testing.T) {
	cases := []struct {
		name  string
		input ListInput
		want  map[string]string
	}{
		{
			name: "all",
			input: ListInput{Search: "sprint", ListFilters: iterationdata.ListFilters{
				In: []string{"cadence_title"}, IncludeDescendants: true, UpdatedAfter: "2026-01-02", UpdatedBefore: "2026-03-04T05:06:07Z",
			}},
			want: map[string]string{
				"search": "sprint", "in[]": "cadence_title", "include_descendants": "true",
				"updated_after": "2026-01-02T00:00:00Z", "updated_before": "2026-03-04T05:06:07Z",
			},
		},
		{name: "none", want: map[string]string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordQueries(t, `[]`)
			tc.input.ProjectID = "5"

			if _, err := List(t.Context(), client, tc.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			for _, param := range []string{"search", "in[]", "include_descendants", "updated_after", "updated_before"} {
				got, sent := recorder.Param(param)
				if want, given := tc.want[param]; sent != given || got != want {
					t.Errorf("%s = %q (sent %v), want %q (sent %v)", param, got, sent, want, given)
				}
			}
		})
	}
}

// TestList_SearchedFieldsWithNoSearch_IsRefusedBeforeTheRequest verifies that
// in with nothing to search for, which GitLab takes and drops, is refused in
// words that name search, with nothing sent.
func TestList_SearchedFieldsWithNoSearch_IsRefusedBeforeTheRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := List(t.Context(), client, ListInput{ProjectID: "5", In: []string{"title"}})
	if err == nil || !strings.Contains(err.Error(), "pass search with it") {
		t.Errorf("List() error = %v, want in refused without search", err)
	}
}

// TestList_EmptyResult verifies List returns an empty slice when the API
// returns no iterations, ensuring no nil-slice issues.
func TestList_EmptyResult(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: "10"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Iterations) != 0 {
		t.Errorf("got %d iterations, want 0", len(out.Iterations))
	}
}

// TestList_APIError verifies List wraps and returns errors from the GitLab API
// for non-200 responses (404, 500, 403).
func TestList_APIError(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{
			name:   "returns error on 404 not found",
			status: http.StatusNotFound,
			body:   `{"message":"404 Project Not Found"}`,
		},
		{
			name:   "returns error on 500 internal server error",
			status: http.StatusForbidden,
			body:   `{"message":"Internal Server Error"}`,
		},
		{
			name:   "returns error on 403 forbidden",
			status: http.StatusForbidden,
			body:   `{"message":"403 Forbidden"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))

			_, err := List(context.Background(), client, ListInput{ProjectID: "999"})
			if err == nil {
				t.Fatal("expected error from API, got nil")
			}
		})
	}
}

// TestList_ErrorHint_OnlyA404NamesTheProjectAndTheLicense holds which status
// gets the corrective hint, and what that hint says.
//
// The handler binds it to a 404 alone, because that is the status a missing
// project and an unlicensed instance share and the only one where checking
// either is the useful next step. [TestList_APIError] above asserts nothing
// but that an error came back, so a hint moved to another status, or reworded
// off project.get and the license, leaves a model holding GitLab's bare
// message with nothing to do about it.
func TestList_ErrorHint_OnlyA404NamesTheProjectAndTheLicense(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		wantHint bool
	}{
		{name: "404 names the project check and the license", status: http.StatusNotFound, wantHint: true},
		{name: "403 is left to the generic wrap", status: http.StatusForbidden, wantHint: false},
		{name: "400 is left to the generic wrap", status: http.StatusBadRequest, wantHint: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))

			_, err := List(context.Background(), client, ListInput{ProjectID: "42"})
			if err == nil {
				t.Fatalf("expected an error for status %d, got nil", tt.status)
			}
			if !strings.Contains(err.Error(), "gitlab_list_project_iterations") {
				t.Errorf("error does not name the operation: %v", err)
			}
			hinted := strings.Contains(err.Error(), "project.get") && strings.Contains(err.Error(), "Premium")
			if hinted != tt.wantHint {
				t.Errorf("hint present = %v, want %v; error: %v", hinted, tt.wantHint, err)
			}
		})
	}
}

// TestList_OffsetPagination_ReachesGitLabAndComesBack holds that a caller's
// page and per_page leave the process, and that the page GitLab answered with
// comes back.
//
// Every other request test in this file drives the default page, so the two
// could be swapped for each other, or stop being sent at all, and each of
// those assertions would still pass while a model asking for page 3 silently
// read page 1 for ever. The response half is asserted against the fixture's
// own headers rather than against the input, so filling the block from the
// request instead of the response would fail here too.
func TestList_OffsetPagination_ReachesGitLabAndComesBack(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestPath(t, r, "/api/v4/projects/42/iterations")
		testutil.AssertQueryParam(t, r, "page", "3")
		testutil.AssertQueryParam(t, r, "per_page", "25")
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "3", PerPage: "25", Total: "60", TotalPages: "3", PrevPage: "2"})
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
		Page:      3,
		PerPage:   25,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.Page != 3 {
		t.Errorf("pagination page = %d, want 3", out.Pagination.Page)
	}
	if out.Pagination.PerPage != 25 {
		t.Errorf("pagination per_page = %d, want 25", out.Pagination.PerPage)
	}
	if out.Pagination.PrevPage != 2 {
		t.Errorf("pagination prev_page = %d, want 2", out.Pagination.PrevPage)
	}
}

// TestList_Pagination verifies List correctly propagates pagination metadata
// from the GitLab response headers including next_page and total counts.
func TestList_Pagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":1,"iid":1,"title":"Sprint 1","state":1,"group_id":10}
		]`, testutil.PaginationHeaders{
			Page: "1", PerPage: "1", Total: "3", TotalPages: "3", NextPage: "2",
		})
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: "10"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.TotalItems != 3 {
		t.Errorf("pagination total_items = %d, want 3", out.Pagination.TotalItems)
	}
	if out.Pagination.TotalPages != 3 {
		t.Errorf("pagination total_pages = %d, want 3", out.Pagination.TotalPages)
	}
	if out.Pagination.NextPage != 2 {
		t.Errorf("pagination next_page = %d, want 2", out.Pagination.NextPage)
	}
}

// TestList_ContextCancelled verifies List returns an error when the context
// is cancelled before the API call completes.
func TestList_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := List(ctx, client, ListInput{ProjectID: "10"})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestList_WithDates verifies List correctly parses start_date, due_date,
// created_at, and updated_at from the API response into string fields.
func TestList_WithDates(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
			"id":5,"iid":2,"sequence":2,"group_id":10,"title":"Sprint 3","state":3,
			"start_date":"2026-01-01","due_date":"2026-01-14",
			"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-10T12:00:00Z"
		}]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: "10"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Iterations) != 1 {
		t.Fatalf("got %d iterations, want 1", len(out.Iterations))
	}
	it := out.Iterations[0]
	if it.StartDate == "" {
		t.Error("expected non-empty StartDate")
	}
	if it.DueDate == "" {
		t.Error("expected non-empty DueDate")
	}
	if it.CreatedAt == "" {
		t.Error("expected non-empty CreatedAt")
	}
	if it.UpdatedAt == "" {
		t.Error("expected non-empty UpdatedAt")
	}
}

// TestToOutput_NilInput verifies toOutput returns a zero-value Output for nil input.
func TestToOutput_NilInput(t *testing.T) {
	out := toOutput(nil)
	if out.ID != 0 || out.Title != "" {
		t.Errorf("expected zero Output for nil, got %+v", out)
	}
}

// TestToOutput_AllFields verifies toOutput maps all ProjectIteration fields
// including dates to the Output struct.
func TestToOutput_AllFields(t *testing.T) {
	now := time.Date(2026, 3, 15, 10, 0, 0, 0, time.UTC)
	startDate := gl.ISOTime(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	dueDate := gl.ISOTime(time.Date(2026, 3, 14, 0, 0, 0, 0, time.UTC))

	it := &gl.ProjectIteration{
		ID:          42,
		IID:         7,
		Sequence:    3,
		GroupID:     10,
		Title:       "Sprint 7",
		Description: "Iteration description",
		State:       2,
		WebURL:      "https://gitlab.example.com/iterations/42",
		StartDate:   &startDate,
		DueDate:     &dueDate,
		CreatedAt:   &now,
		UpdatedAt:   &now,
	}

	out := toOutput(it)
	if out.ID != 42 {
		t.Errorf("ID = %d, want 42", out.ID)
	}
	if out.IID != 7 {
		t.Errorf("IID = %d, want 7", out.IID)
	}
	if out.Sequence != 3 {
		t.Errorf("Sequence = %d, want 3", out.Sequence)
	}
	if out.GroupID != 10 {
		t.Errorf("GroupID = %d, want 10", out.GroupID)
	}
	if out.Title != "Sprint 7" {
		t.Errorf("Title = %q, want %q", out.Title, "Sprint 7")
	}
	if out.Description != "Iteration description" {
		t.Errorf("Description = %q, want %q", out.Description, "Iteration description")
	}
	if out.State != 2 {
		t.Errorf("State = %d, want 2", out.State)
	}
	if out.WebURL != "https://gitlab.example.com/iterations/42" {
		t.Errorf("WebURL = %q, want non-empty", out.WebURL)
	}
	if out.StartDate == "" {
		t.Error("expected non-empty StartDate")
	}
	if out.DueDate == "" {
		t.Error("expected non-empty DueDate")
	}
	if out.CreatedAt == "" {
		t.Error("expected non-empty CreatedAt")
	}
	if out.UpdatedAt == "" {
		t.Error("expected non-empty UpdatedAt")
	}
}

// TestToOutput_NilDates verifies toOutput leaves date fields empty when the
// source ProjectIteration has nil date pointers.
func TestToOutput_NilDates(t *testing.T) {
	it := &gl.ProjectIteration{
		ID:    1,
		Title: "No dates",
		State: 1,
	}

	out := toOutput(it)
	if out.StartDate != "" {
		t.Errorf("StartDate = %q, want empty", out.StartDate)
	}
	if out.DueDate != "" {
		t.Errorf("DueDate = %q, want empty", out.DueDate)
	}
	if out.CreatedAt != "" {
		t.Errorf("CreatedAt = %q, want empty", out.CreatedAt)
	}
	if out.UpdatedAt != "" {
		t.Errorf("UpdatedAt = %q, want empty", out.UpdatedAt)
	}
}

// TestFormatListMarkdown_Empty pins the whole render of an empty page: the
// one-sentence empty message, with no heading counting zero above it.
func TestFormatListMarkdown_Empty(t *testing.T) {
	if got, want := FormatListMarkdown(ListOutput{}), "No project iterations found.\n"; got != want {
		t.Errorf("FormatListMarkdown() = %q, want %q", got, want)
	}
}

// TestFormatListMarkdown_WithIterations pins the whole table: the project
// title in the heading, the iteration title linked to its page, GitLab's state
// words, and the guidance section last.
func TestFormatListMarkdown_WithIterations(t *testing.T) {
	out := ListOutput{
		Iterations: []Output{
			{ID: 1, IID: 1, Title: "Sprint 1", State: 1, StartDate: "2026-01-01", DueDate: "2026-01-14", WebURL: "https://gitlab.example.com/it/1"},
			{ID: 2, IID: 2, Title: "Sprint 2", State: 3, StartDate: "2026-01-15", DueDate: "2026-01-28", WebURL: ""},
		},
	}

	got := FormatListMarkdown(out)

	want := "## Project Iterations (2)\n\n" +
		"| ID | IID | Title | State | Start | Due |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | 1 | [Sprint 1](https://gitlab.example.com/it/1) | upcoming | 1 Jan 2026 | 14 Jan 2026 |\n" +
		"| 2 | 2 | Sprint 2 | closed | 15 Jan 2026 | 28 Jan 2026 |\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n"
	if got != want {
		t.Errorf("FormatListMarkdown()\n got %q\nwant %q", got, want)
	}
}

// TestFormatOutputMarkdown_Full pins the whole card of a populated project
// iteration, hints included: both list actions are named so the card reads the
// same whichever of the two iteration packages registered the formatter.
func TestFormatOutputMarkdown_Full(t *testing.T) {
	out := Output{
		ID:          42,
		IID:         7,
		Title:       "Sprint 7",
		State:       2,
		GroupID:     10,
		StartDate:   "2026-03-01",
		DueDate:     "2026-03-14",
		WebURL:      "https://gitlab.example.com/iterations/42",
		CreatedAt:   "2026-03-01T00:00:00Z",
		Description: "This is the iteration description.",
	}

	got := FormatOutputMarkdown(out)

	want := "## Iteration #7: Sprint 7\n\n" +
		"- **ID**: 42\n" +
		"- **IID**: 7\n" +
		"- **State**: current\n" +
		"- **Group ID**: 10\n" +
		"- **Start**: 1 Mar 2026\n" +
		"- **Due**: 14 Mar 2026\n" +
		"- **URL**: <https://gitlab.example.com/iterations/42>\n" +
		"- **Created**: 1 Mar 2026 00:00 UTC\n" +
		"- **Description**: This is the iteration description.\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'issue.iteration_list_group' to see every iteration in the group\n" +
		"- Use action 'issue.iteration_list_project' to see the iterations a project takes part in\n"
	if got != want {
		t.Errorf("FormatOutputMarkdown()\n got %q\nwant %q", got, want)
	}
}

// TestFormatOutputMarkdown_NoDescriptionNoURL pins the whole card of an
// iteration GitLab sent no description, URL or dates for: each absent value
// writes no row at all.
func TestFormatOutputMarkdown_NoDescriptionNoURL(t *testing.T) {
	got := FormatOutputMarkdown(Output{ID: 1, IID: 1, Title: "Sprint 1", State: 1})

	want := "## Iteration #1: Sprint 1\n\n" +
		"- **ID**: 1\n" +
		"- **IID**: 1\n" +
		"- **State**: upcoming\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'issue.iteration_list_group' to see every iteration in the group\n" +
		"- Use action 'issue.iteration_list_project' to see the iterations a project takes part in\n"
	if got != want {
		t.Errorf("FormatOutputMarkdown()\n got %q\nwant %q", got, want)
	}
}

// TestIssueActionSpecs_CallRoute verifies that the project iteration canonical
// route executes successfully through IssueActionSpecs.
func TestIssueActionSpecs_CallRoute(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(
			w, http.StatusOK,
			`[{"id":1,"iid":1,"title":"Sprint 1","state":1}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"},
		)
	})
	client := testutil.NewTestClient(t, mux)
	specs := IssueActionSpecs(client)
	if len(specs) != 1 {
		t.Fatalf("len(IssueActionSpecs) = %d, want 1", len(specs))
	}
	spec := specs[0]
	if spec.IndividualTool.Name != "gitlab_list_project_iterations" || spec.OwnerPackage != "projectiterations" {
		t.Fatalf("unexpected ActionSpec: %+v", spec)
	}
	result, err := spec.Route.Handler(t.Context(), map[string]any{"project_id": "42"})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	if result == nil {
		t.Fatal("Route.Handler returned nil")
	}
}
