// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// namespaces_test.go contains unit tests for the namespace MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package namespaces

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// errExpectedNil identifies the err expected nil constant used by this package.
const errExpectedNil = "expected error, got nil"

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// TestList_Success verifies List when success.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/namespaces" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":1,"name":"root","path":"root","kind":"user","full_path":"root","web_url":"https://gitlab.example.com/root"},
			{"id":2,"name":"group1","path":"group1","kind":"group","full_path":"group1","web_url":"https://gitlab.example.com/groups/group1"}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
	}))

	out, err := List(context.Background(), client, ListInput{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Namespaces) != 2 {
		t.Fatalf("got %d namespaces, want 2", len(out.Namespaces))
	}
	if out.Namespaces[0].Name != "root" {
		t.Errorf("got name %q, want %q", out.Namespaces[0].Name, "root")
	}
	if out.Namespaces[1].Kind != "group" {
		t.Errorf("got kind %q, want %q", out.Namespaces[1].Kind, "group")
	}
}

// TestList_WithSearch verifies List when with search.
func TestList_WithSearch(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("search") != "test" {
			t.Errorf("expected search=test, got %q", r.URL.Query().Get("search"))
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":3,"name":"test-ns","path":"test-ns","kind":"group","full_path":"test-ns"}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := List(context.Background(), client, ListInput{Search: "test"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Namespaces) != 1 {
		t.Fatalf("got %d namespaces, want 1", len(out.Namespaces))
	}
}

// TestList_Error verifies List when error.
func TestList_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))

	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestGet_Success verifies Get when success.
func TestGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/namespaces/42" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":42,"name":"myns","path":"myns","kind":"group","full_path":"mygroup/myns","web_url":"https://gitlab.example.com/groups/mygroup/myns","parent_id":10}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 42 {
		t.Errorf("got ID %d, want 42", out.ID)
	}
	if out.FullPath != "mygroup/myns" {
		t.Errorf("got full_path %q, want %q", out.FullPath, "mygroup/myns")
	}
	if out.ParentID != 10 {
		t.Errorf("got parent_id %d, want 10", out.ParentID)
	}
}

// TestGet_Error verifies Get when error.
func TestGet_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))

	_, err := Get(context.Background(), client, GetInput{ID: "999"})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestExists_Available verifies Exists when available.
func TestExists_Available(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/namespaces/new-path/exists" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"exists":false,"suggests":["new-path1","new-path2"]}`)
	}))

	out, err := Exists(context.Background(), client, ExistsInput{ID: "new-path"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Exists {
		t.Error("expected Exists=false, got true")
	}
	if len(out.Suggests) != 2 {
		t.Errorf("got %d suggestions, want 2", len(out.Suggests))
	}
}

// TestExists_Taken verifies Exists when taken.
func TestExists_Taken(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/namespaces/taken-path/exists" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"exists":true,"suggests":[]}`)
	}))

	out, err := Exists(context.Background(), client, ExistsInput{ID: "taken-path"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if !out.Exists {
		t.Error("expected Exists=true, got false")
	}
}

// TestExists_WithParentID verifies Exists when with parent ID.
func TestExists_WithParentID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("parent_id") != "5" {
			t.Errorf("expected parent_id=5, got %q", r.URL.Query().Get("parent_id"))
		}
		testutil.RespondJSON(w, http.StatusOK, `{"exists":false,"suggests":[]}`)
	}))

	out, err := Exists(context.Background(), client, ExistsInput{ID: "sub-path", ParentID: 5})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Exists {
		t.Error("expected Exists=false, got true")
	}
}

// TestExists_Error verifies Exists when error.
func TestExists_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))

	_, err := Exists(context.Background(), client, ExistsInput{ID: "bad"})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestSearch_Success verifies Search when success.
func TestSearch_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":10,"name":"myquery-ns","path":"myquery-ns","kind":"group","full_path":"myquery-ns"}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := Search(context.Background(), client, SearchInput{Query: "myquery"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Namespaces) != 1 {
		t.Fatalf("got %d namespaces, want 1", len(out.Namespaces))
	}
	if out.Namespaces[0].Name != "myquery-ns" {
		t.Errorf("got name %q, want %q", out.Namespaces[0].Name, "myquery-ns")
	}
}

// TestSearch_Error verifies Search when error.
func TestSearch_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))

	_, err := Search(context.Background(), client, SearchInput{Query: "fail"})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestFormatListMarkdownString_Empty verifies FormatListMarkdownString when empty.
func TestFormatListMarkdownString_Empty(t *testing.T) {
	s := FormatListMarkdownString(ListOutput{})
	if s != "No namespaces found.\n" {
		t.Errorf("unexpected output: %s", s)
	}
}

// namespaceCardHint is the guidance section every namespace card ends with.
const namespaceCardHint = "---\n💡 **Next steps:**\n" +
	"- Use action 'group.projects' to list the projects in this namespace when its kind is group\n"

// TestFormatMarkdownString verifies the whole card of a namespace carrying
// nothing but the fields GitLab always sends.
func TestFormatMarkdownString(t *testing.T) {
	s := FormatMarkdownString(Output{
		ID: 1, Name: "test", Path: "test", FullPath: "test", Kind: "user",
	})
	want := "## Namespace: test\n\n" +
		"- **ID**: 1\n" +
		"- **Name**: test\n" +
		"- **Path**: `test`\n" +
		"- **Full Path**: `test`\n" +
		"- **Kind**: user\n\n" +
		namespaceCardHint
	if s != want {
		t.Errorf("FormatMarkdownString()\n got: %q\nwant: %q", s, want)
	}
}

// TestFormatExistsMarkdownString verifies the whole availability card, the
// suggestions the collection they are.
func TestFormatExistsMarkdownString(t *testing.T) {
	s := FormatExistsMarkdownString(ExistsOutput{Exists: true, Suggests: []string{"a", "b"}})
	want := "## Namespace Availability\n\n" +
		"- **Exists**: ✅\n" +
		"- **Path**: taken\n\n" +
		"### Suggested Paths\n\n" +
		"| Path |\n| --- |\n" +
		"| `a` |\n| `b` |\n\n" +
		"---\n💡 **Next steps:**\n" +
		"- Try one of the suggested paths: the one asked about is taken\n"
	if s != want {
		t.Errorf("FormatExistsMarkdownString()\n got: %q\nwant: %q", s, want)
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

const (
	// errExpNonNilResult identifies the err exp non nil result constant used by this package.
	errExpNonNilResult = "expected non-nil result"
	// errExpNonNil identifies the err exp non nil constant used by this package.
	errExpNonNil = "expected non-nil"
)

// Pre-built fixtures for toOutput tests.
var (
	avatarURL    = "https://avatar.url"
	nsWithAvatar = gl.Namespace{ID: 1, Name: "a", Path: "a", Kind: "group", FullPath: "a", AvatarURL: &avatarURL}
	nsNoAvatar   = gl.Namespace{ID: 2, Name: "b", Path: "b", Kind: "user", FullPath: "b", AvatarURL: nil}
)

// ---------------------------------------------------------------------------
// List with OwnedOnly and TopLevelOnly
// ---------------------------------------------------------------------------.

// TestList_OwnedAndTopLevel verifies List when owned and top level.
func TestList_OwnedAndTopLevel(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("owned_only") != "true" {
			t.Errorf("expected owned_only=true, got %q", q.Get("owned_only"))
		}
		if q.Get("top_level_only") != "true" {
			t.Errorf("expected top_level_only=true, got %q", q.Get("top_level_only"))
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"name":"mine","path":"mine","kind":"user","full_path":"mine"}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := List(context.Background(), client, ListInput{OwnedOnly: true, TopLevelOnly: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Namespaces) != 1 {
		t.Fatalf("got %d, want 1", len(out.Namespaces))
	}
}

// TestList_SendsNoOrdering verifies List sends no order_by or sort, which the
// namespaces route does not declare (issue 1670).
func TestList_SendsNoOrdering(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Has("order_by") || q.Has("sort") {
			t.Errorf("query = %q, want neither order_by nor sort", r.URL.RawQuery)
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"name":"n","path":"n","kind":"group","full_path":"n"}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := List(context.Background(), client, ListInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Namespaces) != 1 {
		t.Fatalf("got %d, want 1", len(out.Namespaces))
	}
}

// ---------------------------------------------------------------------------
// toOutput with AvatarURL
// ---------------------------------------------------------------------------.

// TestToOutput_WithAvatarURL verifies ToOutput when with avatar URL.
func TestToOutput_WithAvatarURL(t *testing.T) {
	ns := &nsWithAvatar
	o := toOutput(ns, toolutil.NamespaceExtra{})
	if o.AvatarURL != "https://avatar.url" {
		t.Errorf("expected avatar URL, got %q", o.AvatarURL)
	}
}

// TestToOutput_NilAvatarURL verifies ToOutput when nil avatar URL.
func TestToOutput_NilAvatarURL(t *testing.T) {
	ns := &nsNoAvatar
	o := toOutput(ns, toolutil.NamespaceExtra{})
	if o.AvatarURL != "" {
		t.Errorf("expected empty avatar URL, got %q", o.AvatarURL)
	}
}

// TestToOutput_SeatAndTrialFields verifies ToOutput maps trial_ends_on,
// max_seats_used, and seats_in_use from the GitLab namespace.
func TestToOutput_SeatAndTrialFields(t *testing.T) {
	trial := gl.ISOTime(time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC))
	maxSeats := int64(50)
	inUse := int64(42)
	ns := &gl.Namespace{
		ID: 1, Name: "n", Path: "n", Kind: "group", FullPath: "n",
		TrialEndsOn: &trial, MaxSeatsUsed: &maxSeats, SeatsInUse: &inUse,
	}
	o := toOutput(ns, toolutil.NamespaceExtra{})
	if o.TrialEndsOn != "2026-12-31" {
		t.Errorf("got trial_ends_on %q, want 2026-12-31", o.TrialEndsOn)
	}
	if o.MaxSeatsUsed == nil || *o.MaxSeatsUsed != 50 {
		t.Errorf("got max_seats_used %v, want 50", o.MaxSeatsUsed)
	}
	if o.SeatsInUse == nil || *o.SeatsInUse != 42 {
		t.Errorf("got seats_in_use %v, want 42", o.SeatsInUse)
	}
}

// ---------------------------------------------------------------------------
// Formatter tests
// ---------------------------------------------------------------------------.

// TestFormatListMarkdownString_WithItems verifies the whole table a page of
// namespaces renders as, and the footer that follows it.
func TestFormatListMarkdownString_WithItems(t *testing.T) {
	s := FormatListMarkdownString(ListOutput{
		Namespaces: []Output{
			{ID: 1, Name: "ns1", Kind: "group", FullPath: "ns1"},
			{ID: 2, Name: "ns2", Kind: "user", FullPath: "users/ns2"},
		},
	})
	want := "## Namespaces (2)\n\n" +
		"| ID | Name | Kind | Full Path |\n| --- | --- | --- | --- |\n" +
		"| 1 | ns1 | group | `ns1` |\n" +
		"| 2 | ns2 | user | `users/ns2` |\n\n" +
		"---\n💡 **Next steps:**\n" +
		"- Use action 'user.namespace_get' to view details of one namespace\n"
	if s != want {
		t.Errorf("FormatListMarkdownString()\n got: %q\nwant: %q", s, want)
	}
}

// TestFormatListMarkdownString_CountsTheTotalGitLabSent verifies that a page of
// a larger result is headed with the total rather than with the page length.
func TestFormatListMarkdownString_CountsTheTotalGitLabSent(t *testing.T) {
	s := FormatListMarkdownString(ListOutput{
		Namespaces: []Output{{ID: 1, Name: "ns1", Kind: "group", FullPath: "ns1"}},
		Pagination: toolutil.PaginationOutput{Page: 1, TotalPages: 45, TotalItems: 45, PerPage: 1},
	})
	want := "## Namespaces (45)\n\n" +
		"Showing 1 of 45 results (page 1 of 45)\n\n" +
		"| ID | Name | Kind | Full Path |\n| --- | --- | --- | --- |\n" +
		"| 1 | ns1 | group | `ns1` |\n\n" +
		"Page 1 of 45 | 45 items total | 1 per page\n\n" +
		"---\n💡 **Next steps:**\n" +
		"- Use action 'user.namespace_get' to view details of one namespace\n"
	if s != want {
		t.Errorf("FormatListMarkdownString()\n got: %q\nwant: %q", s, want)
	}
}

// TestFormatListMarkdown_NonNil verifies FormatListMarkdown when non nil.
func TestFormatListMarkdown_NonNil(t *testing.T) {
	r := FormatListMarkdown(ListOutput{})
	if r == nil {
		t.Error(errExpNonNilResult)
	}
}

// TestFormatMarkdownString_AllFields verifies the whole card of a subgroup with
// a subscription: the parent, the web URL linked to itself, the plan, the trial
// end read through the display helper, and the seat figures.
func TestFormatMarkdownString_AllFields(t *testing.T) {
	maxSeats := int64(50)
	inUse := int64(42)
	s := FormatMarkdownString(Output{
		ID: 1, Name: "test", Path: "test", FullPath: "grp/test", Kind: "group",
		ParentID: 5, WebURL: "https://x", Plan: "gold", Trial: true,
		TrialEndsOn: "2026-12-31", MaxSeatsUsed: &maxSeats, SeatsInUse: &inUse,
	})
	want := "## Namespace: test\n\n" +
		"- **ID**: 1\n" +
		"- **Name**: test\n" +
		"- **Path**: `test`\n" +
		"- **Full Path**: `grp/test`\n" +
		"- **Kind**: group\n" +
		"- **Parent ID**: 5\n" +
		"- **URL**: <https://x>\n" +
		"- **Plan**: gold\n" +
		"- ℹ️ **Trial**\n" +
		"- **Trial Ends On**: 31 Dec 2026\n" +
		"- **Max Seats Used**: 50\n" +
		"- **Seats In Use**: 42\n\n" +
		namespaceCardHint
	if s != want {
		t.Errorf("FormatMarkdownString()\n got: %q\nwant: %q", s, want)
	}
}

// TestFormatMarkdownString_Minimal verifies that a namespace with no parent, no
// plan and no subscription writes none of those rows.
func TestFormatMarkdownString_Minimal(t *testing.T) {
	s := FormatMarkdownString(Output{ID: 1, Name: "n", Path: "n", Kind: "user"})
	want := "## Namespace: n\n\n" +
		"- **ID**: 1\n" +
		"- **Name**: n\n" +
		"- **Path**: `n`\n" +
		"- **Kind**: user\n\n" +
		namespaceCardHint
	if s != want {
		t.Errorf("FormatMarkdownString()\n got: %q\nwant: %q", s, want)
	}
}

// TestFormatMarkdown_NonNil verifies FormatMarkdown when non nil.
func TestFormatMarkdown_NonNil(t *testing.T) {
	r := FormatMarkdown(Output{ID: 1, Name: "n"})
	if r == nil {
		t.Error(errExpNonNilResult)
	}
}

// TestFormatExistsMarkdownString_NotExists verifies the whole card of an
// available path: no suggestions table, and no hint about suggestions GitLab
// did not send.
func TestFormatExistsMarkdownString_NotExists(t *testing.T) {
	s := FormatExistsMarkdownString(ExistsOutput{Exists: false})
	want := "## Namespace Availability\n\n" +
		"- **Exists**: ❌\n" +
		"- **Path**: available\n"
	if s != want {
		t.Errorf("FormatExistsMarkdownString()\n got: %q\nwant: %q", s, want)
	}
}

// TestFormatExistsMarkdownString_ExistsWithSuggestions verifies the whole card
// of a taken path, each suggestion a code span of its own row.
func TestFormatExistsMarkdownString_ExistsWithSuggestions(t *testing.T) {
	s := FormatExistsMarkdownString(ExistsOutput{Exists: true, Suggests: []string{"alt1", "alt2"}})
	want := "## Namespace Availability\n\n" +
		"- **Exists**: ✅\n" +
		"- **Path**: taken\n\n" +
		"### Suggested Paths\n\n" +
		"| Path |\n| --- |\n" +
		"| `alt1` |\n| `alt2` |\n\n" +
		"---\n💡 **Next steps:**\n" +
		"- Try one of the suggested paths: the one asked about is taken\n"
	if s != want {
		t.Errorf("FormatExistsMarkdownString()\n got: %q\nwant: %q", s, want)
	}
}

// TestFormatExistsMarkdownString_HostileSuggestion verifies that a suggestion
// carrying Markdown of its own adds no row, heading or link: the whole value
// stays inside the code span of its cell.
func TestFormatExistsMarkdownString_HostileSuggestion(t *testing.T) {
	s := FormatExistsMarkdownString(ExistsOutput{Exists: true, Suggests: []string{"a|b", "x](http://attacker.invalid/)"}})
	want := "## Namespace Availability\n\n" +
		"- **Exists**: ✅\n" +
		"- **Path**: taken\n\n" +
		"### Suggested Paths\n\n" +
		"| Path |\n| --- |\n" +
		"| `a\\|b` |\n| `x](http://attacker.invalid/)` |\n\n" +
		"---\n💡 **Next steps:**\n" +
		"- Try one of the suggested paths: the one asked about is taken\n"
	if s != want {
		t.Errorf("FormatExistsMarkdownString()\n got: %q\nwant: %q", s, want)
	}
}

// TestFormatExistsMarkdown_NonNil verifies FormatExistsMarkdown when non nil.
func TestFormatExistsMarkdown_NonNil(t *testing.T) {
	r := FormatExistsMarkdown(ExistsOutput{})
	if r == nil {
		t.Error(errExpNonNilResult)
	}
}

// TestActionSpecs_Metadata verifies namespace action spec metadata.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client)
	specByTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		specByTool[spec.IndividualTool.Name] = spec
	}
	if len(specs) != 4 {
		t.Fatalf("len(ActionSpecs) = %d, want 4", len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "namespaces" || spec.IndividualTool.Name == "" {
			t.Fatalf("unexpected ActionSpec metadata: %+v", spec)
		}
		if spec.Usage == "" {
			t.Fatalf("Usage for %s should not be empty", spec.Name)
		}
		if len(spec.Aliases) == 0 {
			t.Fatalf("Aliases for %s should not be empty", spec.Name)
		}
	}
	if specByTool["gitlab_namespace_get"].ParameterGuidance["id"].SemanticRole == "" {
		t.Fatal("gitlab_namespace_get should define id parameter guidance")
	}
	if specByTool["gitlab_namespace_search"].ParameterGuidance["query"].SemanticRole == "" {
		t.Fatal("gitlab_namespace_search should define query parameter guidance")
	}
	// Only the two actions that take an id describe one, and the two that do
	// not take one describe nothing under that name.
	for tool, wantsID := range map[string]bool{
		"gitlab_namespace_get":    true,
		"gitlab_namespace_exists": true,
		"gitlab_namespace_list":   false,
		"gitlab_namespace_search": false,
	} {
		t.Run(tool, func(t *testing.T) {
			_, hasID := specByTool[tool].ParameterGuidance["id"]
			if hasID != wantsID {
				t.Errorf("id parameter guidance on %s = %v, want %v", tool, hasID, wantsID)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Markdown registry dispatch
// ---------------------------------------------------------------------------.

// TestMarkdownRegistry_ListOutput verifies namespace list output markdown registration.
func TestMarkdownRegistry_ListOutput(t *testing.T) {
	r := toolutil.MarkdownForResult(ListOutput{})
	if r == nil {
		t.Error(errExpNonNil)
	}
}

// TestMarkdownRegistry_Output verifies namespace detail output markdown registration.
func TestMarkdownRegistry_Output(t *testing.T) {
	r := toolutil.MarkdownForResult(Output{ID: 1, Name: "n"})
	if r == nil {
		t.Error(errExpNonNil)
	}
}

// TestMarkdownRegistry_ExistsOutput verifies namespace existence output markdown registration.
func TestMarkdownRegistry_ExistsOutput(t *testing.T) {
	r := toolutil.MarkdownForResult(ExistsOutput{})
	if r == nil {
		t.Error(errExpNonNil)
	}
}

// TestMarkdownRegistry_Unknown verifies unknown output types do not have namespace markdown.
func TestMarkdownRegistry_Unknown(t *testing.T) {
	r := toolutil.MarkdownForResult("unknown")
	if r != nil {
		t.Error("expected nil for unknown type")
	}
}

// ---------------------------------------------------------------------------
// ActionSpec route execution
// ---------------------------------------------------------------------------.

// TestActionSpecs_CallRoutes validates all namespace canonical routes.
func TestActionSpecs_CallRoutes(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v4/namespaces" && r.Method == http.MethodGet:
			if r.URL.Query().Get("search") != "" {
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"name":"s","path":"s","kind":"group","full_path":"s"}]`,
					testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			} else {
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"name":"ns","path":"ns","kind":"user","full_path":"ns"}]`,
					testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			}
		case r.URL.Path == "/api/v4/namespaces/42":
			testutil.RespondJSON(w, http.StatusOK, `{"id":42,"name":"myns","path":"myns","kind":"group","full_path":"myns"}`)
		case strings.HasSuffix(r.URL.Path, "/exists"):
			testutil.RespondJSON(w, http.StatusOK, `{"exists":false,"suggests":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	specs := ActionSpecs(client)
	specByTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		specByTool[spec.IndividualTool.Name] = spec
	}

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_namespace_list", map[string]any{}},
		{"gitlab_namespace_get", map[string]any{"id": "42"}},
		{"gitlab_namespace_exists", map[string]any{"id": "test-path"}},
		{"gitlab_namespace_search", map[string]any{"query": "test"}},
	}

	for _, tc := range tools {
		t.Run(tc.name, func(t *testing.T) {
			spec, ok := specByTool[tc.name]
			if !ok {
				t.Fatalf("missing ActionSpec for %s", tc.name)
			}
			result, err := spec.Route.Handler(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s): %v", tc.name, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tc.name)
			}
		})
	}
}

// TestGet_BlankID_IsRefusedBeforeAnyRequest verifies Get refuses an id that
// is empty or only whitespace with the required-parameter error, and sends
// GitLab nothing. The schema's required does not refuse an empty string, and
// an empty id turns the request path into namespaces/, which GitLab answers
// with the caller's list of namespaces: the lookup this refusal replaced read
// that list and answered with its first element as though it had been asked
// for.
func TestGet_BlankID_IsRefusedBeforeAnyRequest(t *testing.T) {
	for _, blank := range blankValues {
		t.Run(blank.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, "["+namespaceDistinctJSON+"]")
			}))

			out, err := Get(t.Context(), client, GetInput{ID: toolutil.StringOrInt(blank.value)})
			if err == nil || err.Error() != "id is required" {
				t.Fatalf("Get(%q) error = %v, want %q", blank.value, err, "id is required")
			}
			if !reflect.DeepEqual(out, Output{}) {
				t.Errorf("Get(%q) answered %+v, want no namespace", blank.value, out)
			}
			if got := requests.Load(); got != 0 {
				t.Errorf("Get(%q) sent %d requests, want none", blank.value, got)
			}
		})
	}
}

// blankValues are the identifiers and queries a handler must refuse as
// missing: the empty string the schema's required lets through, and strings
// holding nothing but whitespace, which name nothing either.
var blankValues = []struct {
	name  string
	value string
}{
	{name: "empty", value: ""},
	{name: "spaces", value: "   "},
	{name: "tab and newline", value: "\t\n"},
}

// TestExistsAndSearch_BlankInput_IsRefusedBeforeAnyRequest verifies the
// existence check refuses a blank id and the search a blank query, each with
// the required-parameter error naming its field, and that neither sends
// GitLab anything. An empty id leaves an empty segment where the path belongs
// in namespaces/:id/exists and a path of whitespace is one no namespace can
// take, so the answer that nothing holds it would read as the path being free;
// and a search with no query is the unfiltered listing, whose every namespace
// would read as a match.
func TestExistsAndSearch_BlankInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	handlers := []struct {
		name  string
		field string
		call  func(ctx context.Context, client *gitlabclient.Client, value string) (any, error)
	}{
		{name: "exists", field: "id", call: func(ctx context.Context, client *gitlabclient.Client, value string) (any, error) {
			return Exists(ctx, client, ExistsInput{ID: value, ParentID: 9})
		}},
		{name: "search", field: "query", call: func(ctx context.Context, client *gitlabclient.Client, value string) (any, error) {
			return Search(ctx, client, SearchInput{Query: value})
		}},
	}
	for _, handler := range handlers {
		for _, blank := range blankValues {
			t.Run(handler.name+"/"+blank.name, func(t *testing.T) {
				var requests atomic.Int32
				client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					requests.Add(1)
					testutil.RespondJSON(w, http.StatusOK, "["+namespaceDistinctJSON+"]")
				}))

				out, err := handler.call(t.Context(), client, blank.value)
				want := handler.field + " is required"
				if err == nil || err.Error() != want {
					t.Fatalf("%s(%q) error = %v, want %q", handler.name, blank.value, err, want)
				}
				if !reflect.ValueOf(out).IsZero() {
					t.Errorf("%s(%q) answered %+v, want nothing", handler.name, blank.value, out)
				}
				if got := requests.Load(); got != 0 {
					t.Errorf("%s(%q) sent %d requests, want none", handler.name, blank.value, got)
				}
			})
		}
	}
}

// TestGet_ArrayAnswer_IsAnErrorNotItsFirstElement verifies that an answer
// holding a list of namespaces is reported rather than read. GitLab answers
// GET /namespaces/:id with one Namespace entity for a numeric id and a full
// path alike, so a list reaching this handler is not the namespace asked for,
// and the one request it takes is the only one sent: nothing asks again to
// read the list and pick an element out of it.
func TestGet_ArrayAnswer_IsAnErrorNotItsFirstElement(t *testing.T) {
	var requests atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusOK, "["+namespaceDistinctJSON+"]")
	}))

	out, err := Get(t.Context(), client, GetInput{ID: "acme"})
	if err == nil || !strings.Contains(err.Error(), "namespace_get") {
		t.Fatalf("Get() error = %v, want the undecodable answer reported under namespace_get", err)
	}
	if !reflect.DeepEqual(out, Output{}) {
		t.Errorf("Get() answered %+v, want no namespace", out)
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("requests = %d, want the one lookup", got)
	}
}

// TestGet_APIError verifies that Get wraps standard API errors.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Namespace Not Found"}`)
	}))
	_, err := Get(context.Background(), client, GetInput{ID: "nonexistent"})
	if err == nil {
		t.Fatal("expected error for 404")
	}
}

// TestNamespaceReadSpec_WithoutMetadataKeepsTheSharedUsage verifies the spec
// builder falls back to the shared usage and to the tool name alone when the
// metadata table names no entry for the tool. No action reaches that fallback
// today, so the builder is called directly rather than through ActionSpecs.
func TestNamespaceReadSpec_WithoutMetadataKeepsTheSharedUsage(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	spec := namespaceReadSpec("namespace_list", toolutil.RouteAction(client, List), "gitlab_namespace_unlisted")
	if spec.Usage != "Use to execute namespaces domain action." {
		t.Errorf("Usage = %q, want the shared one", spec.Usage)
	}
	if len(spec.Aliases) != 1 || spec.Aliases[0] != "gitlab_namespace_unlisted" {
		t.Errorf("Aliases = %v, want the tool name alone", spec.Aliases)
	}
	if spec.IndividualTool.Description != "" {
		t.Errorf("Description = %q, want none", spec.IndividualTool.Description)
	}
}

// TestExists_ParentIDReachesTheRequestOnlyWhenGiven verifies the existence
// check scopes to a parent namespace when it was given one and asks about the
// whole instance when it was not.
func TestExists_ParentIDReachesTheRequestOnlyWhenGiven(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		parentID int64
		want     bool
	}{
		{name: "with a parent", parentID: 9, want: true},
		{name: "without a parent", parentID: 0, want: false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var query string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query = r.URL.RawQuery
				testutil.RespondJSON(w, http.StatusOK, `{"exists":false,"suggests":[]}`)
			}))
			if _, err := Exists(t.Context(), client, ExistsInput{ID: "group1", ParentID: testCase.parentID}); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if got := strings.Contains(query, "parent_id"); got != testCase.want {
				t.Errorf("query %q carries parent_id = %v, want %v", query, got, testCase.want)
			}
			if testCase.want && !strings.Contains(query, "parent_id=9") {
				t.Errorf("query %q carries a parent other than the one given", query)
			}
		})
	}
}

// TestFormatExistsMarkdownString_SuggestionsOnlyWhenGitLabSentThem verifies
// the existence result lists the alternative paths GitLab offered and says
// nothing about suggestions when it offered none.
func TestFormatExistsMarkdownString_SuggestionsOnlyWhenGitLabSentThem(t *testing.T) {
	with := FormatExistsMarkdownString(ExistsOutput{Exists: true, Suggests: []string{"group2"}})
	wantWith := "## Namespace Availability\n\n" +
		"- **Exists**: ✅\n" +
		"- **Path**: taken\n\n" +
		"### Suggested Paths\n\n" +
		"| Path |\n| --- |\n" +
		"| `group2` |\n\n" +
		"---\n💡 **Next steps:**\n" +
		"- Try one of the suggested paths: the one asked about is taken\n"
	if with != wantWith {
		t.Errorf("FormatExistsMarkdownString() with suggestions\n got: %q\nwant: %q", with, wantWith)
	}
	without := FormatExistsMarkdownString(ExistsOutput{Exists: false})
	wantWithout := "## Namespace Availability\n\n" +
		"- **Exists**: ❌\n" +
		"- **Path**: available\n"
	if without != wantWithout {
		t.Errorf("FormatExistsMarkdownString() without suggestions\n got: %q\nwant: %q", without, wantWithout)
	}
}

// ---------------------------------------------------------------------------
// Fields GitLab sends beside the ones the SDK's own Namespace models
// ---------------------------------------------------------------------------.

// namespaceSentJSON is one namespace as GitLab renders it for a caller allowed
// to see everything: the administrator's project and repository figures, the
// compute-minute and purchased-storage limits a caller who may change them is
// shown, the compute-minute usage an owner is shown, and the two subscription
// dates.
const namespaceSentJSON = `{"id":1,"name":"group1","path":"group1","kind":"group","full_path":"group1",` +
	`"projects_count":12,"root_repository_size":34567,` +
	`"shared_runners_minutes_limit":400,"extra_shared_runners_minutes_limit":50,` +
	`"ci_minutes_usage":{"total_minutes_used":130,"monthly_minutes_used":110,"purchased_minutes_used":20},` +
	`"additional_purchased_storage_size":10240,"additional_purchased_storage_ends_on":"2027-03-31",` +
	`"max_seats_used_changed_at":"2026-05-06T07:08:09Z","end_date":"2027-01-31"}`

// namespaceWithoutConditionalJSON is the same namespace as a caller who may
// neither administer it nor change its limits sees it, and with no
// subscription behind it.
const namespaceWithoutConditionalJSON = `{"id":1,"name":"group1","path":"group1","kind":"group",` +
	`"full_path":"group1"}`

// namespaceClient answers every namespace endpoint with body, which the caller
// writes as an array for a list handler and as an object for a get.
func namespaceClient(t *testing.T, body string) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
}

// namespaceCalls are the handlers that answer with a namespace.
var namespaceCalls = []struct {
	name string
	list bool
	call func(client *gitlabclient.Client) (Output, error)
}{
	{name: "list", list: true, call: func(client *gitlabclient.Client) (Output, error) {
		out, err := List(context.Background(), client, ListInput{})
		if err != nil {
			return Output{}, err
		}
		if len(out.Namespaces) != 1 {
			return Output{}, errNoNamespace
		}
		return out.Namespaces[0], nil
	}},
	{name: "search", list: true, call: func(client *gitlabclient.Client) (Output, error) {
		out, err := Search(context.Background(), client, SearchInput{Query: "group1"})
		if err != nil {
			return Output{}, err
		}
		if len(out.Namespaces) != 1 {
			return Output{}, errNoNamespace
		}
		return out.Namespaces[0], nil
	}},
	{name: "get", call: func(client *gitlabclient.Client) (Output, error) {
		return Get(context.Background(), client, GetInput{ID: "group1"})
	}},
}

// errNoNamespace reports a list handler that answered with no namespace.
var errNoNamespace = errors.New("the handler published no namespace")

// namespaceBodyFor wraps the object body in an array for a list endpoint.
func namespaceBodyFor(list bool, body string) string {
	if list {
		return "[" + body + "]"
	}
	return body
}

// TestNamespaces_PublishTheFieldsGitLabSendsBesideTheSDKs verifies every
// handler answering with a namespace publishes the keys it reads beside the
// SDK's own Namespace, the three limits and the compute-minute usage off the
// captured response among them.
func TestNamespaces_PublishTheFieldsGitLabSendsBesideTheSDKs(t *testing.T) {
	for _, namespaceCall := range namespaceCalls {
		t.Run(namespaceCall.name, func(t *testing.T) {
			out, err := namespaceCall.call(namespaceClient(t, namespaceBodyFor(namespaceCall.list, namespaceSentJSON)))
			if err != nil {
				t.Fatalf("%s: %v", namespaceCall.name, err)
			}
			if out.ProjectsCount != 12 {
				t.Errorf("projects_count = %d, want 12", out.ProjectsCount)
			}
			if out.RootRepositorySize != 34567 {
				t.Errorf("root_repository_size = %d, want 34567", out.RootRepositorySize)
			}
			assertInt64Ptr(t, "shared_runners_minutes_limit", out.SharedRunnersMinutesLimit, 400)
			assertInt64Ptr(t, "extra_shared_runners_minutes_limit", out.ExtraSharedRunnersMinutesLimit, 50)
			assertInt64Ptr(t, "additional_purchased_storage_size", out.AdditionalPurchasedStorageSize, 10240)
			wantUsage := toolutil.CIMinutesUsageOutput{TotalMinutesUsed: 130, MonthlyMinutesUsed: 110, PurchasedMinutesUsed: 20}
			if out.CIMinutesUsage == nil || *out.CIMinutesUsage != wantUsage {
				t.Errorf("ci_minutes_usage = %+v, want %+v", out.CIMinutesUsage, wantUsage)
			}
			if out.AdditionalPurchasedStorageEndsOn != "2027-03-31" {
				t.Errorf("additional_purchased_storage_ends_on = %q, want 2027-03-31", out.AdditionalPurchasedStorageEndsOn)
			}
			if out.MaxSeatsUsedChangedAt != "2026-05-06T07:08:09Z" {
				t.Errorf("max_seats_used_changed_at = %q, want 2026-05-06T07:08:09Z", out.MaxSeatsUsedChangedAt)
			}
			if out.EndDate != "2027-01-31" {
				t.Errorf("end_date = %q, want 2027-01-31", out.EndDate)
			}
		})
	}
}

// assertInt64Ptr reports a nullable integer that is missing or not the wanted
// value, which is how every limit GitLab sends only to a privileged caller is
// checked.
func assertInt64Ptr(t *testing.T, field string, got *int64, want int64) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("%s = %v, want %d", field, got, want)
	}
}

// TestNamespaces_OmitTheFieldsGitLabDidNotSend verifies a namespace answered
// without the administrator figures, the limits and the subscription dates
// publishes none of them rather than publishing zeroes.
func TestNamespaces_OmitTheFieldsGitLabDidNotSend(t *testing.T) {
	for _, namespaceCall := range namespaceCalls {
		t.Run(namespaceCall.name, func(t *testing.T) {
			out, err := namespaceCall.call(namespaceClient(t, namespaceBodyFor(namespaceCall.list, namespaceWithoutConditionalJSON)))
			if err != nil {
				t.Fatalf("%s: %v", namespaceCall.name, err)
			}
			if out.ProjectsCount != 0 || out.RootRepositorySize != 0 {
				t.Errorf("administrator figures = %d / %d, want none", out.ProjectsCount, out.RootRepositorySize)
			}
			if out.SharedRunnersMinutesLimit != nil || out.ExtraSharedRunnersMinutesLimit != nil ||
				out.AdditionalPurchasedStorageSize != nil {
				t.Error("the limits should be absent for a caller who may not change them")
			}
			if out.CIMinutesUsage != nil {
				t.Errorf("ci_minutes_usage = %+v, want none for a caller who may not read it", out.CIMinutesUsage)
			}
			if out.AdditionalPurchasedStorageEndsOn != "" || out.MaxSeatsUsedChangedAt != "" || out.EndDate != "" {
				t.Errorf("dates = %q / %q / %q, want none", out.AdditionalPurchasedStorageEndsOn,
					out.MaxSeatsUsedChangedAt, out.EndDate)
			}
		})
	}
}

// TestNamespaces_UnreadableFields verifies every handler answering with a
// namespace reports a decode failure rather than a namespace missing what
// GitLab sent. client-go models projects_count on its own Namespace as of
// v3.12.0, so the SDK's decoder is what refuses the string GitLab sent there;
// the capture that survives in this package reads the three limits, whose
// null the SDK's plain int64 cannot tell from a limit of zero, and the
// compute-minute usage, which the SDK does not model.
func TestNamespaces_UnreadableFields(t *testing.T) {
	const poisoned = `{"id":1,"name":"group1","path":"group1","kind":"group","full_path":"group1",` +
		`"projects_count":"many"}`
	cases := make([]testutil.CapturedCase, 0, len(namespaceCalls))
	for _, namespaceCall := range namespaceCalls {
		cases = append(cases, testutil.CapturedCase{Name: namespaceCall.name, Call: func() error {
			_, err := namespaceCall.call(namespaceClient(t, namespaceBodyFor(namespaceCall.list, poisoned)))
			return err
		}})
	}
	testutil.AssertUnreadableBodyRefused(t, cases)
}

// TestNamespaces_ACapturedFieldTheTypeCannotHold_IsReported verifies the one
// failure the capture adds on its own: GitLab's answer decodes for the SDK,
// which models no compute-minute usage, and not for the usage object read
// beside it. Every handler answering with a namespace reports it rather than
// returning a namespace without the usage. Until the usage was read, no body
// could fail the capture alone, since client-go models the three limits too
// and refuses a poisoned one first.
func TestNamespaces_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	const poisoned = `{"id":1,"name":"group1","path":"group1","kind":"group","full_path":"group1",` +
		`"ci_minutes_usage":"lots"}`
	cases := make([]testutil.CapturedCase, 0, len(namespaceCalls))
	for _, namespaceCall := range namespaceCalls {
		cases = append(cases, testutil.CapturedCase{Name: namespaceCall.name, Call: func() error {
			_, err := namespaceCall.call(namespaceClient(t, namespaceBodyFor(namespaceCall.list, poisoned)))
			return err
		}})
	}
	testutil.AssertCapturedDecodeFailures(t, cases)
}

// TestFormatMarkdownString_SentFields verifies the namespace Markdown names
// every field read off the captured answer, and leaves each of them out of a
// namespace that carries none.
func TestFormatMarkdownString_SentFields(t *testing.T) {
	limit, extra, storage := int64(400), int64(50), int64(10240)
	full := FormatMarkdownString(Output{
		ID: 1, Name: "group1", Path: "group1", Kind: "group", FullPath: "group1",
		ProjectsCount: 12, RootRepositorySize: 34567,
		SharedRunnersMinutesLimit: &limit, ExtraSharedRunnersMinutesLimit: &extra,
		CIMinutesUsage:                 &toolutil.CIMinutesUsageOutput{TotalMinutesUsed: 130, MonthlyMinutesUsed: 110, PurchasedMinutesUsed: 20},
		AdditionalPurchasedStorageSize: &storage, AdditionalPurchasedStorageEndsOn: "2027-03-31",
		MaxSeatsUsedChangedAt: "2026-05-06T07:08:09Z", EndDate: "2027-01-31",
	})
	wantFull := "## Namespace: group1\n\n" +
		"- **ID**: 1\n" +
		"- **Name**: group1\n" +
		"- **Path**: `group1`\n" +
		"- **Full Path**: `group1`\n" +
		"- **Kind**: group\n" +
		"- **Projects Count**: 12\n" +
		"- **Root Repository Size**: 34567\n" +
		"- **Subscription End Date**: 31 Jan 2027\n" +
		"- **Max Seats Used Changed At**: 6 May 2026 07:08 UTC\n" +
		"- **Shared Runners Minutes Limit**: 400\n" +
		"- **Extra Shared Runners Minutes Limit**: 50\n" +
		"- **Compute Minutes Used**: 130\n" +
		"- **Monthly Compute Minutes Used**: 110\n" +
		"- **Purchased Compute Minutes Used**: 20\n" +
		"- **Additional Purchased Storage Size**: 10240\n" +
		"- **Additional Purchased Storage Ends On**: 31 Mar 2027\n\n" +
		namespaceCardHint
	if full != wantFull {
		t.Errorf("FormatMarkdownString() with every sent field\n got: %q\nwant: %q", full, wantFull)
	}

	bare := FormatMarkdownString(Output{ID: 1, Name: "group1", Path: "group1", Kind: "group", FullPath: "group1"})
	wantBare := "## Namespace: group1\n\n" +
		"- **ID**: 1\n" +
		"- **Name**: group1\n" +
		"- **Path**: `group1`\n" +
		"- **Full Path**: `group1`\n" +
		"- **Kind**: group\n\n" +
		namespaceCardHint
	if bare != wantBare {
		t.Errorf("FormatMarkdownString() for a namespace GitLab sent none of them for\n got: %q\nwant: %q", bare, wantBare)
	}
}

// ---------------------------------------------------------------------------
// The fields the SDK's own Namespace does model
// ---------------------------------------------------------------------------.

// namespaceDistinctJSON is one namespace whose every value differs from every
// other, which is what lets a swapped assignment in the converter be seen: the
// other fixtures here spell name, path and full_path the same, so a converter
// reading the path into the name published the right string by accident.
const namespaceDistinctJSON = `{"id":77,"name":"Platform Team","path":"platform","kind":"group",` +
	`"full_path":"acme/platform","parent_id":12,` +
	`"avatar_url":"https://gitlab.example.com/uploads/avatar.png",` +
	`"web_url":"https://gitlab.example.com/groups/acme/platform",` +
	`"members_count_with_descendants":34,"billable_members_count":21,` +
	`"plan":"ultimate","trial":true,"trial_ends_on":"2027-02-28",` +
	`"max_seats_used":19,"seats_in_use":17}`

// TestNamespaces_PublishEveryFieldTheSDKDecodes verifies every handler
// answering with a namespace carries each field of the SDK's own Namespace to
// the field of the output that names it. Neither the mutation nor the
// condition gate can see a straight-line assignment, so the whole converted
// value is compared rather than the handful of fields a scenario happens to
// read: with it, dropping the web URL, the seat counts, the plan or the trial
// flag, or reading the path into the name, fails here.
func TestNamespaces_PublishEveryFieldTheSDKDecodes(t *testing.T) {
	maxSeats, inUse := int64(19), int64(17)
	want := Output{
		ID: 77, Name: "Platform Team", Path: "platform", Kind: "group",
		FullPath: "acme/platform", ParentID: 12,
		AvatarURL:                   "https://gitlab.example.com/uploads/avatar.png",
		WebURL:                      "https://gitlab.example.com/groups/acme/platform",
		MembersCountWithDescendants: 34, BillableMembersCount: 21,
		Plan: "ultimate", Trial: true, TrialEndsOn: "2027-02-28",
		MaxSeatsUsed: &maxSeats, SeatsInUse: &inUse,
	}
	for _, namespaceCall := range namespaceCalls {
		t.Run(namespaceCall.name, func(t *testing.T) {
			got, err := namespaceCall.call(namespaceClient(t, namespaceBodyFor(namespaceCall.list, namespaceDistinctJSON)))
			if err != nil {
				t.Fatalf("%s: %v", namespaceCall.name, err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s published\n got: %+v\nwant: %+v", namespaceCall.name, got, want)
			}
		})
	}
}

// TestNamespaces_PageBlockComesFromTheResponseHeaders verifies the two
// handlers that answer with a page fill it from the response GitLab sent
// rather than leaving it empty. A caller reading a zeroed block cannot tell a
// single page from the first of several, and no assertion here looked at it.
func TestNamespaces_PageBlockComesFromTheResponseHeaders(t *testing.T) {
	want := toolutil.PaginationOutput{
		Page: 3, PerPage: 5, TotalItems: 37, TotalPages: 8,
		NextPage: 4, PrevPage: 2, HasMore: true,
	}
	for _, testCase := range []struct {
		name string
		call func(client *gitlabclient.Client) (ListOutput, error)
	}{
		{name: "list", call: func(client *gitlabclient.Client) (ListOutput, error) {
			return List(context.Background(), client, ListInput{})
		}},
		{name: "search", call: func(client *gitlabclient.Client) (ListOutput, error) {
			return Search(context.Background(), client, SearchInput{Query: "platform"})
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSONWithPagination(w, http.StatusOK, "["+namespaceDistinctJSON+"]",
					testutil.PaginationHeaders{
						Page: "3", PerPage: "5", Total: "37", TotalPages: "8",
						NextPage: "4", PrevPage: "2",
					})
			}))
			out, err := testCase.call(client)
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if out.Pagination != want {
				t.Errorf("Pagination = %+v, want %+v", out.Pagination, want)
			}
		})
	}
}

// TestSearch_SendsTheQueryAsTheSearchParameter verifies the search handler
// puts the caller's query on the request. A handler that sent none would ask
// GitLab for every namespace and answer with a page of results that look
// plausible and match nothing the caller asked about.
func TestSearch_SendsTheQueryAsTheSearchParameter(t *testing.T) {
	var sent string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = r.URL.Query().Get("search")
		testutil.RespondJSON(w, http.StatusOK, "["+namespaceDistinctJSON+"]")
	}))
	if _, err := Search(t.Context(), client, SearchInput{Query: "platform"}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if sent != "platform" {
		t.Errorf("search = %q, want the query the caller gave", sent)
	}
}

// TestGet_FullPath_ReachesGitLabAsOneSegment verifies a full path is looked up
// through the one route GitLab answers a numeric id and a path alike on,
// GET /namespaces/:id, with the path escaped into a single segment: the slash
// between the group and its subgroup, a percent sign and a space all arrive
// encoded, and the object GitLab answers with is the namespace published.
func TestGet_FullPath_ReachesGitLabAsOneSegment(t *testing.T) {
	const fullPath = "acme/%zz sub"
	var paths []string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.EscapedPath())
		testutil.RespondJSON(w, http.StatusOK, namespaceDistinctJSON)
	}))

	out, err := Get(t.Context(), client, GetInput{ID: fullPath})
	if err != nil {
		t.Fatalf("Get(%q): %v", fullPath, err)
	}
	if out.ID != 77 || out.FullPath != "acme/platform" {
		t.Errorf("Get(%q) = id %d full_path %q, want the namespace GitLab answered with", fullPath, out.ID, out.FullPath)
	}
	wantPaths := []string{"/api/v4/namespaces/acme%2F%25zz%20sub"}
	if !reflect.DeepEqual(paths, wantPaths) {
		t.Errorf("requests = %v, want %v", paths, wantPaths)
	}
}

// TestNamespaceReads_ParamsClientGoLacks_AreSentOnlyWhenGiven verifies that
// the list and the search match full paths when asked to and that the list
// names the plan the billable members are counted for, and that a plain read
// sends neither.
func TestNamespaceReads_ParamsClientGoLacks_AreSentOnlyWhenGiven(t *testing.T) {
	for _, tc := range []struct {
		name           string
		read           func(context.Context, *gitlabclient.Client) error
		fullPath, plan string
	}{
		{"list", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := List(ctx, client, ListInput{Search: "group/sub", FullPathSearch: true, RequestedHostedPlan: "ultimate"})
			return err
		}, "true", "ultimate"},
		{"search", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Search(ctx, client, SearchInput{Query: "group/sub", FullPathSearch: true})
			return err
		}, "true", ""},
		{"plain list", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := List(ctx, client, ListInput{Search: "sub"})
			return err
		}, "", ""},
		{"plain search", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Search(ctx, client, SearchInput{Query: "sub"})
			return err
		}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, queries := testutil.RecordQueries(t, `[]`)
			if err := tc.read(t.Context(), client); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			for name, want := range map[string]string{"full_path_search": tc.fullPath, "requested_hosted_plan": tc.plan} {
				if got, sent := queries.Param(name); got != want || sent != (want != "") {
					t.Errorf("%s = %q (sent %v), want %q", name, got, sent, want)
				}
			}
		})
	}
}

// TestList_FullPathWithoutSearch_IsRefusedBeforeAnyRequest verifies that
// full_path_search alone sends nothing: GitLab reads it for a search only, so
// the answer would be every namespace.
func TestList_FullPathWithoutSearch_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := List(t.Context(), client, ListInput{Search: " ", FullPathSearch: true})
	if err == nil || !strings.Contains(err.Error(), "full_path_search goes with search") {
		t.Errorf("List() error = %v, want full_path_search refused without search", err)
	}
}
