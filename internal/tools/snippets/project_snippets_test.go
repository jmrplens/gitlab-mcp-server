// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// project_snippets_test.go contains unit tests for the snippet MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package snippets

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestProjectUpdate_EmptyDescription_ReachesTheBody holds a project snippet's
// description to an empty value removing it (issue 1306).
func TestProjectUpdate_EmptyDescription_ReachesTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[ProjectUpdateInput](map[string]any{"project_id": "42", "snippet_id": 1, "description": ""})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{}`, `{"id":1,"title":"s"}`)
	if _, err = ProjectUpdate(t.Context(), client, input); err != nil {
		t.Fatalf("ProjectUpdate() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"description": `""`})
}

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// errSnippetIDRequired identifies the err snippet ID required constant used by this package.
const errSnippetIDRequired = "snippet_id is required"

// errProjectIDRequired identifies the err project ID required constant used by this package.
const errProjectIDRequired = "project_id is required"

const (
	// fmtExpProjIDReqErr identifies the fmt exp proj ID req err constant used by this package.
	fmtExpProjIDReqErr = "expected project_id required error, got %v"
	// fmtExpSnippetIDReqErr identifies the fmt exp snippet ID req err constant used by this package.
	fmtExpSnippetIDReqErr = "expected snippet_id required error, got %v"
	// pathSnippet42 identifies the path snippet 42 constant used by this package.
	pathSnippet42 = "/api/v4/projects/10/snippets/42"
	// msgMethodNotAllowed identifies the msg method not allowed constant used by this package.
	msgMethodNotAllowed = "method not allowed"
	// fmtExpID42 identifies the fmt exp ID 42 constant used by this package.
	fmtExpID42 = "expected ID 42, got %d"
)

// ---------------------------------------------------------------------------
// ProjectList
// ---------------------------------------------------------------------------.

// TestProjectList_Success verifies ProjectList when success.
func TestProjectList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/10/snippets", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, snippetListJSON,
			testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ProjectList(context.Background(), client, ProjectListInput{ProjectID: toolutil.StringOrInt("10")})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Snippets) != 1 {
		t.Fatalf("expected 1 snippet, got %d", len(out.Snippets))
	}
}

// TestProjectList_MissingProjectID verifies ProjectList when missing project ID.
func TestProjectList_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ProjectList(context.Background(), client, ProjectListInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpProjIDReqErr, err)
	}
}

// ---------------------------------------------------------------------------
// ProjectGet
// ---------------------------------------------------------------------------.

// TestProjectGet_Success verifies ProjectGet when success.
func TestProjectGet_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathSnippet42, func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, snippetJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ProjectGet(context.Background(), client, ProjectGetInput{
		ProjectID: toolutil.StringOrInt("10"), SnippetID: 42,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 42 {
		t.Errorf(fmtExpID42, out.ID)
	}
}

// TestProjectGet_MissingParams verifies ProjectGet when missing params.
func TestProjectGet_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ProjectGet(context.Background(), client, ProjectGetInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpProjIDReqErr, err)
	}

	_, err = ProjectGet(context.Background(), client, ProjectGetInput{ProjectID: toolutil.StringOrInt("10")})
	if err == nil || !strings.Contains(err.Error(), errSnippetIDRequired) {
		t.Fatalf(fmtExpSnippetIDReqErr, err)
	}
}

// ---------------------------------------------------------------------------
// ProjectContent
// ---------------------------------------------------------------------------.

// TestProjectContent_Success verifies ProjectContent when success.
func TestProjectContent_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/10/snippets/42/raw", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("project snippet content"))
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ProjectContent(context.Background(), client, ProjectContentInput{
		ProjectID: toolutil.StringOrInt("10"), SnippetID: 42,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Content != "project snippet content" {
		t.Errorf("unexpected content: %s", out.Content)
	}
}

// TestProjectContent_MissingParams verifies ProjectContent when missing params.
func TestProjectContent_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ProjectContent(context.Background(), client, ProjectContentInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpProjIDReqErr, err)
	}

	_, err = ProjectContent(context.Background(), client, ProjectContentInput{ProjectID: toolutil.StringOrInt("10")})
	if err == nil || !strings.Contains(err.Error(), errSnippetIDRequired) {
		t.Fatalf(fmtExpSnippetIDReqErr, err)
	}
}

// ---------------------------------------------------------------------------
// ProjectCreate
// ---------------------------------------------------------------------------.

// TestProjectCreate_Success verifies ProjectCreate when success.
func TestProjectCreate_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/10/snippets", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, msgMethodNotAllowed, http.StatusMethodNotAllowed)
			return
		}
		testutil.RespondJSON(w, http.StatusCreated, snippetJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ProjectCreate(context.Background(), client, ProjectCreateInput{
		ProjectID:   toolutil.StringOrInt("10"),
		Title:       "Test Snippet",
		FileName:    "test.go",
		ContentBody: "package main",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 42 {
		t.Errorf(fmtExpID42, out.ID)
	}
}

// TestProjectCreate_MissingParams verifies ProjectCreate when missing params.
func TestProjectCreate_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ProjectCreate(context.Background(), client, ProjectCreateInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpProjIDReqErr, err)
	}

	_, err = ProjectCreate(context.Background(), client, ProjectCreateInput{ProjectID: toolutil.StringOrInt("10")})
	if err == nil || !strings.Contains(err.Error(), "title is required") {
		t.Fatalf("expected title required error, got %v", err)
	}
}

// TestProjectCreate_MissingContent verifies that project create validates file
// content before calling GitLab.
func TestProjectCreate_MissingContent(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ProjectCreate(context.Background(), client, ProjectCreateInput{
		ProjectID: toolutil.StringOrInt("10"),
		Title:     "Test Snippet",
		FileName:  "test.go",
	})
	if err == nil || !strings.Contains(err.Error(), "content is required") {
		t.Fatalf("expected content required error, got %v", err)
	}
}

// TestProjectCreate_MissingFileName verifies that project create validates the
// single-file file name before calling GitLab.
func TestProjectCreate_MissingFileName(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ProjectCreate(context.Background(), client, ProjectCreateInput{
		ProjectID:   toolutil.StringOrInt("10"),
		Title:       "Test Snippet",
		ContentBody: "package main",
	})
	if err == nil || !strings.Contains(err.Error(), "file_name is required") {
		t.Fatalf("expected file name required error, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// ProjectUpdate
// ---------------------------------------------------------------------------.

// TestProjectUpdate_Success verifies ProjectUpdate when success.
func TestProjectUpdate_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathSnippet42, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			http.Error(w, msgMethodNotAllowed, http.StatusMethodNotAllowed)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, snippetJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ProjectUpdate(context.Background(), client, ProjectUpdateInput{
		ProjectID: toolutil.StringOrInt("10"),
		SnippetID: 42,
		Title:     "Updated",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 42 {
		t.Errorf(fmtExpID42, out.ID)
	}
}

// TestProjectUpdate_MissingParams verifies ProjectUpdate when missing params.
func TestProjectUpdate_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ProjectUpdate(context.Background(), client, ProjectUpdateInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpProjIDReqErr, err)
	}

	_, err = ProjectUpdate(context.Background(), client, ProjectUpdateInput{ProjectID: toolutil.StringOrInt("10")})
	if err == nil || !strings.Contains(err.Error(), errSnippetIDRequired) {
		t.Fatalf(fmtExpSnippetIDReqErr, err)
	}
}

// ---------------------------------------------------------------------------
// ProjectDelete
// ---------------------------------------------------------------------------.

// TestProjectDelete_Success verifies ProjectDelete when success.
func TestProjectDelete_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathSnippet42, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			http.Error(w, msgMethodNotAllowed, http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	err := ProjectDelete(context.Background(), client, ProjectDeleteInput{
		ProjectID: toolutil.StringOrInt("10"), SnippetID: 42,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestProjectDelete_MissingParams verifies ProjectDelete when missing params.
func TestProjectDelete_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	err := ProjectDelete(context.Background(), client, ProjectDeleteInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpProjIDReqErr, err)
	}

	err = ProjectDelete(context.Background(), client, ProjectDeleteInput{ProjectID: toolutil.StringOrInt("10")})
	if err == nil || !strings.Contains(err.Error(), "snippet_id is required") {
		t.Fatalf("expected snippet_id required error, got %v", err)
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// covSnippetJSON identifies the cov snippet JSON constant used by this package.
const covSnippetJSON = `{"id":1,"title":"Hello","file_name":"hello.rb","description":"test","visibility":"private","author":{"id":10,"username":"user","name":"User","email":"u@e.com","state":"active"},"web_url":"https://x","raw_url":"https://r","files":[{"path":"hello.rb","raw_url":"https://f"}],"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}`

// covListSnippetJSON identifies the cov list snippet JSON constant used by this package.
const covListSnippetJSON = `[` + covSnippetJSON + `]`

const (
	// errExpected identifies the err expected constant used by this package.
	errExpected = "expected error"
	// fmtUnexpectedErr identifies the fmt unexpected err constant used by this package.
	fmtUnexpectedErr = "unexpected error: %v"
	// fmtIDEquals identifies the fmt ID equals constant used by this package.
	fmtIDEquals = "ID = %d"
	// testWebURL identifies the test web URL constant used by this package.
	testWebURL = "https://x"
)

// snippetFixtureNoFiles stores the package-level snippet fixture no files state.
var snippetFixtureNoFiles = gl.Snippet{
	ID:         1,
	Title:      "Test",
	Visibility: "private",
	Author:     gl.SnippetAuthor{ID: 10, Username: "u", Name: "U"},
}

// ---------------------------------------------------------------------------
// API error paths
// ---------------------------------------------------------------------------.

// TestList_APIError verifies List when API error.
func TestList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestListAll_APIError verifies ListAll when API error.
func TestListAll_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := ListAll(context.Background(), client, ListAllInput{})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestListAll_Forbidden_AsksForNoAdministrator holds a refused list to no
// suggestion: GitLab answers this route to any signed-in user, so a refusal is
// about the token and never about the role, and the shared reading of a 403
// says all there is to say.
func TestListAll_Forbidden_AsksForNoAdministrator(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	_, err := ListAll(t.Context(), client, ListAllInput{})
	if err == nil {
		t.Fatal(errExpected)
	}
	if _, hint, found := strings.Cut(err.Error(), "Suggestion: "); found {
		t.Errorf("hint = %q, want none", hint)
	}
}

// TestProjectSnippetWrites_RoleTexts_NameTheReporterRole holds the refused
// create and delete of a project snippet to the Reporter role, which GitLab
// lets create one and delete its own.
func TestProjectSnippetWrites_RoleTexts_NameTheReporterRole(t *testing.T) {
	refusing := func(status int) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, status, `{"message":"refused"}`)
		}))
	}
	t.Run("create", func(t *testing.T) {
		_, err := ProjectCreate(t.Context(), refusing(http.StatusBadRequest), ProjectCreateInput{ProjectID: "42", Title: "t", FileName: "f.txt", ContentBody: "hello"})
		if want := "creating project snippets requires the Reporter role or higher"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want one saying %q", err, want)
		}
	})
	t.Run("delete", func(t *testing.T) {
		err := ProjectDelete(t.Context(), refusing(http.StatusForbidden), ProjectDeleteInput{ProjectID: "42", SnippetID: 1})
		if want := "requires being its author with the Reporter role or higher, or the Maintainer role"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want one saying %q", err, want)
		}
	})
}

// TestListAll_WithDateFilters verifies ListAll when with date filters.
func TestListAll_WithDateFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covListSnippetJSON)
	}))
	out, err := ListAll(context.Background(), client, ListAllInput{
		CreatedAfter:  "2026-01-01T00:00:00Z",
		CreatedBefore: "2026-01-01T00:00:00Z",
	})
	if err != nil {
		t.Fatalf(fmtUnexpectedErr, err)
	}
	if len(out.Snippets) != 1 {
		t.Fatalf("got %d snippets", len(out.Snippets))
	}
}

// TestListAll_InvalidDateFilters verifies that ListAll refuses a date filter
// it cannot read, naming it, before any request (issue 1308).
func TestListAll_InvalidDateFilters(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListAll(context.Background(), client, ListAllInput{
		CreatedBefore: "bad-date",
	})
	if err == nil || !strings.Contains(err.Error(), "created_before must be an ISO 8601 timestamp") {
		t.Fatalf("ListAll() error = %v, want the refusal of created_before", err)
	}
}

// TestGet_APIError verifies Get when API error.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := Get(context.Background(), client, GetInput{SnippetID: 1})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestContent_APIError verifies Content when API error.
func TestContent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := Content(context.Background(), client, ContentInput{SnippetID: 1})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestFileContent_APIError verifies FileContent when API error.
func TestFileContent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := FileContent(context.Background(), client, FileContentInput{SnippetID: 1, Ref: "main", FileName: "f"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestCreate_APIError verifies Create when API error.
func TestCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := Create(context.Background(), client, CreateInput{Title: "t", FileName: "f.txt", ContentBody: "hello"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestUpdate_APIError verifies Update when API error.
func TestUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := Update(context.Background(), client, UpdateInput{SnippetID: 1, Title: "t"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestDelete_APIError verifies Delete when API error.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	err := Delete(context.Background(), client, DeleteInput{SnippetID: 1})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestExplore_APIError verifies Explore when API error.
func TestExplore_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := Explore(context.Background(), client, ExploreInput{})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// ---------------------------------------------------------------------------
// Create/Update with full options
// ---------------------------------------------------------------------------.

// TestCreate_WithAllOptions verifies Create when with all options of a
// snippet created from files, which leaves out the single-file content
// GitLab refuses beside them.
func TestCreate_WithAllOptions(t *testing.T) {
	var capturedBody string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "read request body", http.StatusInternalServerError)
			return
		}
		capturedBody = string(body)
		testutil.RespondJSON(w, http.StatusCreated, covSnippetJSON)
	}))
	out, err := Create(context.Background(), client, CreateInput{
		Title:       "Test",
		FileName:    "test.rb",
		Description: "desc",
		Visibility:  "private",
		Files:       []CreateFileInput{{FilePath: "test.rb", Content: "puts 'hi'"}},
	})
	if err != nil {
		t.Fatalf(fmtUnexpectedErr, err)
	}
	if out.ID != 1 {
		t.Errorf(fmtIDEquals, out.ID)
	}
	for _, want := range []string{"title", "description", "visibility", "files"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(capturedBody, want) {
				t.Errorf("request body missing field %q", want)
			}
		})
	}
}

// TestUpdate_WithAllOptions verifies Update when with all options.
func TestUpdate_WithAllOptions(t *testing.T) {
	var capturedBody string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "read request body", http.StatusInternalServerError)
			return
		}
		capturedBody = string(body)
		testutil.RespondJSON(w, http.StatusOK, covSnippetJSON)
	}))
	out, err := Update(context.Background(), client, UpdateInput{
		SnippetID:   1,
		Title:       "New",
		FileName:    "new.rb",
		Description: new("new desc"),
		ContentBody: "puts 'new'",
		Visibility:  "public",
		Files:       []UpdateFileInput{{Action: "update", FilePath: "new.rb", Content: new("puts 'x'"), PreviousPath: "old.rb"}},
	})
	if err != nil {
		t.Fatalf(fmtUnexpectedErr, err)
	}
	if out.ID != 1 {
		t.Errorf(fmtIDEquals, out.ID)
	}
	for _, want := range []string{"title", "description", "visibility", "files"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(capturedBody, want) {
				t.Errorf("request body missing field %q", want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Project snippet errors
// ---------------------------------------------------------------------------.

// TestProjectList_APIError verifies ProjectList when API error.
func TestProjectList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := ProjectList(context.Background(), client, ProjectListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestProjectGet_APIError verifies ProjectGet when API error.
func TestProjectGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := ProjectGet(context.Background(), client, ProjectGetInput{ProjectID: "42", SnippetID: 1})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestProjectContent_APIError verifies ProjectContent when API error.
func TestProjectContent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := ProjectContent(context.Background(), client, ProjectContentInput{ProjectID: "42", SnippetID: 1})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestProjectCreate_AllOptions verifies ProjectCreate when all options of a
// snippet created from files, which leaves out the single-file content
// GitLab refuses beside them.
func TestProjectCreate_AllOptions(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, covSnippetJSON)
	}))
	out, err := ProjectCreate(context.Background(), client, ProjectCreateInput{
		ProjectID:   "42",
		Title:       "Test",
		Description: "desc",
		Visibility:  "internal",
		FileName:    "a.rb",
		Files:       []CreateFileInput{{FilePath: "a.rb", Content: "x"}},
	})
	if err != nil {
		t.Fatalf(fmtUnexpectedErr, err)
	}
	if out.ID != 1 {
		t.Errorf(fmtIDEquals, out.ID)
	}
}

// TestProjectCreate_APIError verifies ProjectCreate when API error.
func TestProjectCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := ProjectCreate(context.Background(), client, ProjectCreateInput{ProjectID: "42", Title: "t", FileName: "f.txt", ContentBody: "hello"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestProjectUpdate_AllOptions verifies ProjectUpdate when all options.
func TestProjectUpdate_AllOptions(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covSnippetJSON)
	}))
	out, err := ProjectUpdate(context.Background(), client, ProjectUpdateInput{
		ProjectID:   "42",
		SnippetID:   1,
		Title:       "New",
		Description: new("d"),
		Visibility:  "public",
		FileName:    "b.rb",
		ContentBody: "y",
		Files:       []UpdateFileInput{{Action: "update", FilePath: "b.rb", Content: new("y"), PreviousPath: "a.rb"}},
	})
	if err != nil {
		t.Fatalf(fmtUnexpectedErr, err)
	}
	if out.ID != 1 {
		t.Errorf(fmtIDEquals, out.ID)
	}
}

// TestProjectUpdate_APIError verifies ProjectUpdate when API error.
func TestProjectUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := ProjectUpdate(context.Background(), client, ProjectUpdateInput{ProjectID: "42", SnippetID: 1, Title: "t"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestProjectDelete_APIError verifies ProjectDelete when API error.
func TestProjectDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	err := ProjectDelete(context.Background(), client, ProjectDeleteInput{ProjectID: "42", SnippetID: 1})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// ---------------------------------------------------------------------------
// Formatter coverage
// ---------------------------------------------------------------------------.

// snippetCardHints is the guidance section a snippet card closes with: the
// project actions for a project snippet and the personal ones otherwise, led
// by the instruction to keep the links only when the card carries one.
func snippetCardHints(project, linked bool) string {
	out := "\n---\n\U0001F4A1 **Next steps:**\n"
	if linked {
		out += "- " + toolutil.HintPreserveLinks + "\n"
	}
	if project {
		return out +
			"- Use action 'snippet.project_get' to read it, given project_id and snippet_id; the personal snippet.get does not reach a project snippet\n" +
			"- Use action 'snippet.project_update' to modify its content with files[]: set files[].action to 'update' and use the Path value as files[].file_path\n" +
			"- Use action 'snippet.project_delete' to remove this project snippet\n"
	}
	return out +
		"- Use action 'snippet.content' to read the snippet's content\n" +
		"- Use action 'snippet.update' to modify a personal snippet; a project snippet is modified with snippet.project_update\n" +
		"- Use action 'snippet.delete' to remove this snippet\n"
}

// TestFormatMarkdown_AllFields verifies the whole card of a snippet GitLab
// answered every field for, the nested file table included.
func TestFormatMarkdown_AllFields(t *testing.T) {
	got := FormatMarkdown(Output{
		ID: 1, Title: "T", FileName: "f.rb", Description: "desc",
		Visibility: "private", ProjectID: 42, WebURL: testWebURL,
		Author: &SnippetAuthorOutput{Name: "User", Username: "user"},
		Files:  []FileOutput{{Path: "f.rb", RawURL: "https://r"}},
	})
	want := "## Snippet #1: T\n\n" +
		"- **ID**: 1\n" +
		"- **Title**: T\n" +
		"- **File Name**: f.rb\n" +
		"- **Description**: desc\n" +
		"- **Visibility**: private\n" +
		"- **Author**: User (@user)\n" +
		"- **Project ID**: 42\n" +
		"- **URL**: <" + testWebURL + ">\n" +
		"\n### Files\n\n| Path | Raw URL |\n| --- | --- |\n| f.rb | <https://r> |\n" +
		snippetCardHints(true, true)
	if got != want {
		t.Errorf("snippet card:\n got %q\nwant %q", got, want)
	}
}

// TestFormatMarkdown_Minimal verifies that a snippet GitLab answered little
// for renders no row for a value it did not send: no file name, no
// description, no project and no URL.
func TestFormatMarkdown_Minimal(t *testing.T) {
	got := FormatMarkdown(Output{ID: 1, Title: "T", Visibility: "private", Author: &SnippetAuthorOutput{Name: "U", Username: "u"}})
	want := "## Snippet #1: T\n\n" +
		"- **ID**: 1\n" +
		"- **Title**: T\n" +
		"- **Visibility**: private\n" +
		"- **Author**: U (@u)\n" +
		snippetCardHints(false, false)
	if got != want {
		t.Errorf("minimal snippet card:\n got %q\nwant %q", got, want)
	}
}

// TestFormatListMarkdown_Empty verifies that an empty page is the one sentence
// and nothing else.
func TestFormatListMarkdown_Empty(t *testing.T) {
	if got, want := FormatListMarkdown(ListOutput{}), "No snippets found.\n"; got != want {
		t.Errorf("empty snippet list:\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// extractProjectPath
// ---------------------------------------------------------------------------.

// TestExtractProjectPath covers ExtractProjectPath with table-driven subtests.
func TestExtractProjectPath(t *testing.T) {
	tests := []struct {
		name   string
		webURL string
		want   string
	}{
		{"project snippet", "https://gitlab.example.com/my-group/my-project/-/snippets/42", "my-group/my-project"},
		{"nested group", "https://gitlab.example.com/org/team/repo/-/snippets/1", "org/team/repo"},
		{"personal snippet dash prefix", "https://gitlab.example.com/-/snippets/42", ""},
		{"personal snippet no dash", "https://gitlab.example.com/snippets/42", ""},
		{"short URL", testWebURL, ""},
		{"empty string", "", ""},
		{"no scheme returns empty", "gitlab.example.com/group/project/-/snippets/1", ""},
		{"unparseable URL returns empty", "https://gitlab.example.com/\x7f/-/snippets/1", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractProjectPath(tt.webURL)
			if got != tt.want {
				t.Errorf("extractProjectPath(%q) = %q, want %q", tt.webURL, got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// FormatMarkdown with project path
// ---------------------------------------------------------------------------.

// TestFormatMarkdown_WithProjectPath verifies that a project snippet names its
// project by path, not by the numeric ID, when the web URL carries one.
func TestFormatMarkdown_WithProjectPath(t *testing.T) {
	const webURL = "https://gitlab.example.com/my-group/my-project/-/snippets/5"
	got := FormatMarkdown(Output{
		ID: 5, Title: "Project Snippet", Visibility: "internal",
		ProjectID: 42,
		WebURL:    webURL,
		Author:    &SnippetAuthorOutput{Name: "Dev", Username: "dev"},
	})
	want := "## Snippet #5: Project Snippet\n\n" +
		"- **ID**: 5\n" +
		"- **Title**: Project Snippet\n" +
		"- **Visibility**: internal\n" +
		"- **Author**: Dev (@dev)\n" +
		"- **Project**: my-group/my-project\n" +
		"- **URL**: <" + webURL + ">\n" +
		snippetCardHints(true, true)
	if got != want {
		t.Errorf("project snippet card:\n got %q\nwant %q", got, want)
	}
}

// TestFormatMarkdown_FallbackProjectID verifies that a project snippet whose
// web URL names no path falls back to the numeric project ID.
func TestFormatMarkdown_FallbackProjectID(t *testing.T) {
	got := FormatMarkdown(Output{
		ID: 5, Title: "Snippet", Visibility: "private",
		ProjectID: 99, WebURL: testWebURL,
		Author: &SnippetAuthorOutput{Name: "U", Username: "u"},
	})
	want := "## Snippet #5: Snippet\n\n" +
		"- **ID**: 5\n" +
		"- **Title**: Snippet\n" +
		"- **Visibility**: private\n" +
		"- **Author**: U (@u)\n" +
		"- **Project ID**: 99\n" +
		"- **URL**: <" + testWebURL + ">\n" +
		snippetCardHints(true, true)
	if got != want {
		t.Errorf("project snippet card without a path:\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown with project column
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_WithProjectColumn verifies the whole render of a page
// of project snippets: the project column, the path where the web URL carries
// one and the numeric ID where it does not, and the project actions rather
// than the personal ones, which answer 404 for every row on such a page.
func TestFormatListMarkdown_WithProjectColumn(t *testing.T) {
	const appURL = "https://gitlab.example.com/team/app/-/snippets/1"
	got := FormatListMarkdown(ListOutput{
		Snippets: []Output{
			{
				ID: 1, Title: "PS1", Visibility: "public",
				ProjectID: 10,
				WebURL:    appURL,
				Author:    &SnippetAuthorOutput{Username: "u1"},
			},
			{
				ID: 2, Title: "PS2", Visibility: "private",
				ProjectID: 20,
				WebURL:    "https://short-url",
				Author:    &SnippetAuthorOutput{Username: "u2"},
			},
		},
	})
	want := "## Snippets (2)\n\n" +
		"| ID | Title | Project | Visibility | Author | Files |\n| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | [PS1](" + appURL + ") | team/app | public | @u1 | 0 |\n" +
		"| 2 | [PS2](https://short-url) | 20 | private | @u2 | 0 |\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'snippet.project_get' to see a snippet's full details, given project_id and snippet_id\n" +
		"- Use action 'snippet.project_create' to add a new project snippet\n"
	if got != want {
		t.Errorf("project snippet list:\n got %q\nwant %q", got, want)
	}
}

// TestFormatListMarkdown_NoProjectColumn verifies that a page of personal
// snippets carries no project column and the personal actions.
func TestFormatListMarkdown_NoProjectColumn(t *testing.T) {
	got := FormatListMarkdown(ListOutput{
		Snippets: []Output{
			{ID: 1, Title: "Personal", Visibility: "private", Author: &SnippetAuthorOutput{Username: "u1"}},
		},
	})
	want := "## Snippets (1)\n\n" +
		"| ID | Title | Visibility | Author | Files |\n| --- | --- | --- | --- | --- |\n" +
		"| 1 | Personal | private | @u1 | 0 |\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'snippet.get' to see a snippet's full details, given its snippet_id\n" +
		"- Use action 'snippet.create' to add a new snippet\n"
	if got != want {
		t.Errorf("personal snippet list:\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// convertSnippet with nil files
// ---------------------------------------------------------------------------.

// TestConvertSnippet_NilFiles verifies ConvertSnippet when nil files.
func TestConvertSnippet_NilFiles(t *testing.T) {
	s := convertSnippet(&snippetFixtureNoFiles)
	if len(s.Files) != 0 {
		t.Errorf("expected no files, got %d", len(s.Files))
	}
}

// ---------------------------------------------------------------------------
// ActionSpecs route coverage
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata verifies canonical metadata for snippet actions.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client)
	byTool := snippetSpecsByTool(t, specs)

	if len(specs) != 18 {
		t.Fatalf("len(ActionSpecs) = %d, want 18", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "snippets" {
			t.Fatalf("OwnerPackage for %s = %q, want snippets", spec.Name, spec.OwnerPackage)
		}
	}
}

// TestActionSpecs_CallAllRoutes validates snippet routes across multiple scenarios.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost:
			testutil.RespondJSON(w, http.StatusCreated, covSnippetJSON)
		case r.Method == http.MethodPut:
			testutil.RespondJSON(w, http.StatusOK, covSnippetJSON)
		case strings.Contains(r.URL.Path, "/raw"):
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("raw content"))
		case strings.Contains(r.URL.Path, "/files/"):
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("file content"))
		case strings.HasSuffix(r.URL.Path, "/user_agent_detail"):
			testutil.RespondJSON(w, http.StatusOK, userAgentDetailJSON)
		case strings.HasSuffix(r.URL.Path, "/snippets/1"):
			testutil.RespondJSON(w, http.StatusOK, covSnippetJSON)
		default:
			testutil.RespondJSON(w, http.StatusOK, covListSnippetJSON)
		}
	}))
	byTool := snippetSpecsByTool(t, ActionSpecs(client))

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_snippet_list", map[string]any{}},
		{"gitlab_snippet_list_all", map[string]any{}},
		{"gitlab_snippet_get", map[string]any{"snippet_id": float64(1)}},
		{"gitlab_snippet_content", map[string]any{"snippet_id": float64(1)}},
		{"gitlab_snippet_file_content", map[string]any{"snippet_id": float64(1), "ref": "main", "file_name": "f"}},
		{"gitlab_snippet_create", map[string]any{"title": "t", "file_name": "f.txt", "content": "hello"}},
		{"gitlab_snippet_update", map[string]any{"snippet_id": float64(1), "title": "t"}},
		{"gitlab_snippet_delete", map[string]any{"snippet_id": float64(1)}},
		{"gitlab_snippet_explore", map[string]any{}},
		{"gitlab_project_snippet_list", map[string]any{"project_id": "42"}},
		{"gitlab_project_snippet_get", map[string]any{"project_id": "42", "snippet_id": float64(1)}},
		{"gitlab_project_snippet_content", map[string]any{"project_id": "42", "snippet_id": float64(1)}},
		{"gitlab_project_snippet_create", map[string]any{"project_id": "42", "title": "t", "file_name": "f.txt", "content": "hello"}},
		{"gitlab_project_snippet_update", map[string]any{"project_id": "42", "snippet_id": float64(1), "title": "t"}},
		{"gitlab_project_snippet_delete", map[string]any{"project_id": "42", "snippet_id": float64(1)}},
		{"gitlab_project_snippet_file_content", map[string]any{"project_id": "42", "snippet_id": float64(1), "ref": "main", "file_path": "f"}},
		{"gitlab_snippet_user_agent_detail", map[string]any{"snippet_id": float64(1)}},
		{"gitlab_project_snippet_user_agent_detail", map[string]any{"project_id": "42", "snippet_id": float64(1)}},
	}
	if len(tools) != len(byTool) {
		t.Fatalf("the table calls %d routes and the package registers %d", len(tools), len(byTool))
	}

	for _, tc := range tools {
		t.Run(tc.name, func(t *testing.T) {
			result, err := byTool[tc.name].Route.Handler(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tc.name, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tc.name)
			}
		})
	}
}

// TestProjectCreate_SingleFileFallback validates the single-file fallback path
// in ProjectCreate when len(input.Files)==0 but FileName/ContentBody are set.
func TestProjectCreate_SingleFileFallback(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, snippetJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ProjectCreate(context.Background(), client, ProjectCreateInput{
		ProjectID:   "42",
		Title:       "test",
		FileName:    "main.go",
		ContentBody: "package main",
		Visibility:  "public",
	})
	if err != nil {
		t.Fatalf("ProjectCreate: %v", err)
	}
	if out.ID == 0 {
		t.Error("expected non-zero ID")
	}
}

// TestProjectUpdate_SingleFileFallback validates the single-file fallback path
// in ProjectUpdate when len(input.Files)==0 but FileName/ContentBody are set.
func TestProjectUpdate_SingleFileFallback(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			testutil.RespondJSON(w, http.StatusOK, snippetJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ProjectUpdate(context.Background(), client, ProjectUpdateInput{
		ProjectID:   "42",
		SnippetID:   1,
		FileName:    "main.go",
		ContentBody: "package main\nfunc main() {}",
	})
	if err != nil {
		t.Fatalf("ProjectUpdate: %v", err)
	}
	if out.ID == 0 {
		t.Error("expected non-zero ID")
	}
}

// TestActionSpecs_ProjectSnippetGetRoute verifies the canonical project snippet get route output.
func TestActionSpecs_ProjectSnippetGetRoute(t *testing.T) {
	const respJSON = `{"id":7,"title":"hi","file_name":"f.txt","description":"","visibility":"private","author":{"id":1,"username":"u","name":"u"}}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v4/projects/42/snippets/7") {
			testutil.RespondJSON(w, http.StatusOK, respJSON)
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := snippetSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_project_snippet_get"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "snippet_id": 7})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(Output)
	if !ok {
		t.Fatalf("result type = %T, want Output", result)
	}
	if out.ID != 7 || out.Title != "hi" {
		t.Fatalf("project snippet output = %#v, want ID 7 title hi", out)
	}
}

// TestProjectList_SendsNoOrdering verifies ProjectList sends no order_by or
// sort, which the project snippets route does not declare (issue 1670).
func TestProjectList_SendsNoOrdering(t *testing.T) {
	var got url.Values
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/p/snippets", func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		testutil.RespondJSONWithPagination(w, http.StatusOK, snippetListJSON,
			testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
	})
	client := testutil.NewTestClient(t, mux)

	_, err := ProjectList(context.Background(), client, ProjectListInput{
		ProjectID: "p",
	})
	if err != nil {
		t.Fatalf("ProjectList returned error: %v", err)
	}
	assertNoOrdering(t, got)
}

// ---------------------------------------------------------------------------
// Project snippet option builders
// ---------------------------------------------------------------------------.

// TestBuildProjectUpdateOptions_SendsOnlyWhatTheCallerGave verifies the
// project snippet update sends every field the caller named and nothing else,
// and that the files array wins over the deprecated single-file pair.
func TestBuildProjectUpdateOptions_SendsOnlyWhatTheCallerGave(t *testing.T) {
	opts := buildProjectUpdateOptions(ProjectUpdateInput{
		ProjectID: "42", SnippetID: 7, Title: "Renamed", Description: new("desc"), Visibility: "public",
		Files:       []UpdateFileInput{{Action: "update", FilePath: "new.go", Content: new("x"), PreviousPath: "old.go"}},
		FileName:    "ignored.go",
		ContentBody: "ignored",
	})
	assertStringPtr(t, "title", opts.Title, "Renamed")
	assertStringPtr(t, "description", opts.Description, "desc")
	if opts.Visibility == nil || string(*opts.Visibility) != "public" {
		t.Errorf("Visibility = %v, want public", opts.Visibility)
	}
	if opts.Files == nil || len(*opts.Files) != 1 {
		t.Fatalf("Files = %v, want the one file operation", opts.Files)
	}
	file := (*opts.Files)[0]
	assertStringPtr(t, "files[0].file_path", file.FilePath, "new.go")
	assertStringPtr(t, "files[0].content", file.Content, "x")
	assertStringPtr(t, "files[0].previous_path", file.PreviousPath, "old.go")
}

// TestBuildProjectUpdateOptions_WithoutAnyFieldSendsNothing verifies an update
// naming no field sends none, so every value the snippet has keeps its place.
func TestBuildProjectUpdateOptions_WithoutAnyFieldSendsNothing(t *testing.T) {
	opts := buildProjectUpdateOptions(ProjectUpdateInput{ProjectID: "42", SnippetID: 7})
	if opts.Title != nil || opts.Description != nil || opts.Visibility != nil || opts.Files != nil {
		t.Errorf("update options = %+v, want every field left alone", opts)
	}
}

// TestProjectUpdate_DeprecatedSingleFilePair_IsSentUnderGitLabsNames verifies
// either half of the deprecated pair describes an update on its own, a rename
// with no new content and new content under the name the file already has,
// and that each half reaches GitLab as the file_name and content the route
// declares, from which Snippets::UpdateService builds the file operation with
// the file's current path as the previous one. The update operation the
// handler built itself before carried no previous path, and SnippetInputAction
// refuses an update with no content or no file_path.
func TestProjectUpdate_DeprecatedSingleFilePair_IsSentUnderGitLabsNames(t *testing.T) {
	for _, testCase := range []struct {
		name        string
		fileName    string
		contentBody string
		want        map[string]any
	}{
		{name: "both halves", fileName: "test.go", contentBody: "package main", want: map[string]any{"file_name": "test.go", "content": "package main"}},
		{name: "a rename with no new content", fileName: "test.go", want: map[string]any{"file_name": "test.go"}},
		{name: "new content under the current name", contentBody: "package main", want: map[string]any{"content": "package main"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var body map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request body: %v", err)
				}
				testutil.RespondJSON(w, http.StatusOK, snippetJSON)
			}))
			if _, err := ProjectUpdate(t.Context(), client, ProjectUpdateInput{
				ProjectID: "42", SnippetID: 7,
				FileName: testCase.fileName, ContentBody: testCase.contentBody,
			}); err != nil {
				t.Fatalf("ProjectUpdate: %v", err)
			}
			if !reflect.DeepEqual(body, testCase.want) {
				t.Errorf("update body = %v, want %v", body, testCase.want)
			}
		})
	}
}

// TestUpdateSnippetFileOptions_WithoutContentOrPreviousPath verifies a file
// operation that names neither sends neither.
func TestUpdateSnippetFileOptions_WithoutContentOrPreviousPath(t *testing.T) {
	files := updateSnippetFileOptions([]UpdateFileInput{{Action: "delete", FilePath: "gone.go"}})
	if len(files) != 1 {
		t.Fatalf("files = %v, want the one operation", files)
	}
	if files[0].Content != nil || files[0].PreviousPath != nil {
		t.Errorf("file operation = %+v, want neither content nor a previous path", files[0])
	}
}

// TestProjectCreate_SendsOnlyWhatTheCallerGave verifies the project snippet
// create sends the description and the single-file pair only when the caller
// named them, and prefers a files array over that pair.
func TestProjectCreate_SendsOnlyWhatTheCallerGave(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		input ProjectCreateInput
		want  []string
		omit  []string
	}{
		{
			name: "the single-file pair with a description",
			input: ProjectCreateInput{
				ProjectID: "42", Title: "Test Snippet", Description: "desc",
				FileName: "test.go", ContentBody: "package main", Visibility: "public",
			},
			want: []string{`"title":"Test Snippet"`, `"description":"desc"`, `"file_name":"test.go"`, `"content":"package main"`, `"visibility":"public"`},
			omit: []string{`"files"`},
		},
		{
			name: "the single-file pair with no description",
			input: ProjectCreateInput{
				ProjectID: "42", Title: "Test Snippet", FileName: "empty.go", ContentBody: "package empty",
			},
			want: []string{`"title":"Test Snippet"`, `"file_name":"empty.go"`, `"content":"package empty"`, `"visibility":"private"`},
			omit: []string{`"description"`, `"files"`},
		},
		{
			name: "a files array",
			input: ProjectCreateInput{
				ProjectID: "42", Title: "Test Snippet",
				Files: []CreateFileInput{{FilePath: "a.go", Content: "package a"}},
			},
			want: []string{`"title":"Test Snippet"`, `"file_path":"a.go"`, `"content":"package a"`},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var body string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, readErr := io.ReadAll(r.Body)
				if readErr != nil {
					t.Errorf("read request body: %v", readErr)
				}
				body = string(raw)
				testutil.RespondJSON(w, http.StatusCreated, snippetJSON)
			}))
			if _, err := ProjectCreate(context.Background(), client, testCase.input); err != nil {
				t.Fatalf("ProjectCreate: %v", err)
			}
			for _, want := range testCase.want {
				if !strings.Contains(body, want) {
					t.Errorf("create body %q missing %q", body, want)
				}
			}
			for _, omit := range testCase.omit {
				if strings.Contains(body, omit) {
					t.Errorf("create body %q carries %q it was not given", body, omit)
				}
			}
		})
	}
}

// TestProjectFileContent_Success_ReadsTheFileAtTheRef holds the read of one
// file of a project snippet to the route GitLab mounts, with the project, the
// ref and the file path each escaped into its one segment, and to the raw
// body it answers.
func TestProjectFileContent_Success_ReadsTheFileAtTheRef(t *testing.T) {
	var gotPath string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, msgMethodNotAllowed, http.StatusMethodNotAllowed)
			return
		}
		gotPath = r.URL.EscapedPath()
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "line one\nline two\n")
	}))

	out, err := ProjectFileContent(t.Context(), client, ProjectFileContentInput{
		ProjectID: "group/project", SnippetID: 42, Ref: "feature/x", FilePath: "dir/file.go",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if want := "/api/v4/projects/group%2Fproject/snippets/42/files/feature%2Fx/dir%2Ffile.go/raw"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	want := ProjectFileContentOutput{SnippetID: 42, Ref: "feature/x", FilePath: "dir/file.go", Content: "line one\nline two\n"}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("ProjectFileContent() = %+v, want %+v", out, want)
	}
}

// TestProjectFileContent_Errors covers the refusals of the read: each missing
// parameter before any request, and GitLab's refusals with the hint the 404
// carries.
func TestProjectFileContent_Errors(t *testing.T) {
	valid := ProjectFileContentInput{ProjectID: "10", SnippetID: 42, Ref: "main", FilePath: "a.txt"}
	tests := []struct {
		name     string
		input    ProjectFileContentInput
		status   int
		wantText string
	}{
		{name: "missing project_id", input: ProjectFileContentInput{SnippetID: 42, Ref: "main", FilePath: "a.txt"}, wantText: "project_id"},
		{name: "missing snippet_id", input: ProjectFileContentInput{ProjectID: "10", Ref: "main", FilePath: "a.txt"}, wantText: "snippet_id"},
		{name: "missing ref", input: ProjectFileContentInput{ProjectID: "10", SnippetID: 42, FilePath: "a.txt"}, wantText: "ref"},
		{name: "missing file_path", input: ProjectFileContentInput{ProjectID: "10", SnippetID: 42, Ref: "main"}, wantText: "file_path"},
		{name: "not found", input: valid, status: http.StatusNotFound, wantText: "snippet.project_get"},
		{name: "bad request", input: valid, status: http.StatusBadRequest, wantText: "project_snippet_file_content"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := ProjectFileContent(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("ProjectFileContent() error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("ProjectFileContent() sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestProjectFileContent_RequestNotBuilt_EndsTheRead verifies a request the
// client refuses to build ends the read with that error under its operation,
// the read's one request being the refused one.
func TestProjectFileContent_RequestNotBuilt_EndsTheRead(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := ProjectFileContent(t.Context(), client, ProjectFileContentInput{ProjectID: "10", SnippetID: 42, Ref: "main", FilePath: "a"})
	refused.AssertOnly(t, err, http.MethodGet, "/api/v4/projects/10/snippets/42/files/main/a/raw")
	if err == nil || !strings.HasPrefix(err.Error(), "project_snippet_file_content:") {
		t.Errorf("ProjectFileContent() error = %v, want it under project_snippet_file_content", err)
	}
}

// TestProjectFileContent_CarriesTheCallersContext holds the request to the
// handler's context: a context that ends when the request arrives ends the
// call.
func TestProjectFileContent_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "content")
	})
	_, err := ProjectFileContent(ctx, client, ProjectFileContentInput{ProjectID: "10", SnippetID: 42, Ref: "main", FilePath: "a.txt"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ProjectFileContent() error = %v, want context.Canceled", err)
	}
}

// TestFormatProjectFileContentMarkdown verifies the whole render of one
// project snippet file, whose next steps name the project snippet actions.
func TestFormatProjectFileContentMarkdown(t *testing.T) {
	got := FormatProjectFileContentMarkdown(ProjectFileContentOutput{SnippetID: 42, Ref: "main", FilePath: "test.go", Content: "package main"})
	want := "## Project Snippet #42 File: test.go (ref: main)\n\n" +
		"```\npackage main\n```\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'snippet.project_content' to get the whole snippet's content\n" +
		"- Use action 'snippet.project_update' to modify this file with files[]: set files[].action to 'update' and pass this file_path\n"
	if got != want {
		t.Errorf("project snippet file content:\n got %q\nwant %q", got, want)
	}
}
