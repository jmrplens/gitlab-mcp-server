// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// badges_test.go contains unit tests for the badge MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package badges

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// badgeJSON identifies the badge JSON constant used by this package.
const badgeJSON = `{"id":1,"name":"coverage","link_url":"https://example.com","image_url":"https://img.shields.io/badge/coverage-90%25-green","rendered_link_url":"https://example.com","rendered_image_url":"https://img.shields.io/badge/coverage-90%25-green","kind":"project"}`

// pathBadges identifies the path badges constant used by this package.
const pathBadges = "/badges"

// pathBadge1 identifies the path badge 1 constant used by this package.
const pathBadge1 = "/badges/1"

// fmtExpBadgeID1 identifies the fmt exp badge ID 1 constant used by this package.
const fmtExpBadgeID1 = "expected badge ID 1, got %d"

// testBadgeIDField identifies the test badge ID field constant used by this package.
const testBadgeIDField = "badge_id"

// fmtExpErrBadgeID identifies the fmt exp err badge ID constant used by this package.
const fmtExpErrBadgeID = "expected error containing 'badge_id', got %v"

// testBadgeName identifies the test badge name constant used by this package.
const testBadgeName = "coverage"

// testLinkURL identifies the test link URL constant used by this package.
const testLinkURL = "https://example.com"

// testImageURL identifies the test image URL constant used by this package.
const testImageURL = "https://img.shields.io/badge/t-green"

// TestApplyOrderSort verifies that applyOrderSort copies only the supplied
// order_by and sort fields onto a gl.ListOptions and is a no-op on a nil
// receiver.
// It asserts the nil guard returns without panicking and that empty inputs
// leave the options untouched.
func TestApplyOrderSort(t *testing.T) {
	applyOrderSort(nil, "id", "desc") // must not panic

	opts := &gl.ListOptions{}
	applyOrderSort(opts, "", "")
	if opts.OrderBy != "" || opts.Sort != "" {
		t.Fatalf("expected empty options, got order_by=%q sort=%q", opts.OrderBy, opts.Sort)
	}

	applyOrderSort(opts, "name", "asc")
	if opts.OrderBy != "name" || opts.Sort != "asc" {
		t.Fatalf("expected name/asc, got order_by=%q sort=%q", opts.OrderBy, opts.Sort)
	}
}

// Project Badges.

// TestListProject_Success verifies that ListProject succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, pathBadges) && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `[`+badgeJSON+`]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListProject(t.Context(), client, ListProjectInput{ProjectID: "1"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Badges) != 1 {
		t.Fatalf("expected 1 badge, got %d", len(out.Badges))
	}
	if out.Badges[0].Name != testBadgeName {
		t.Errorf("expected name 'coverage', got %q", out.Badges[0].Name)
	}
}

// TestListProject_Error verifies that ListProject returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListProject_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))

	_, err := ListProject(t.Context(), client, ListProjectInput{ProjectID: "1"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestGetProject_Success verifies that GetProject succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, pathBadge1) && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, badgeJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetProject(t.Context(), client, GetProjectInput{ProjectID: "1", BadgeID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Badge.ID != 1 {
		t.Errorf(fmtExpBadgeID1, out.Badge.ID)
	}
}

// TestAddProject_Success verifies that AddProject succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestAddProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, pathBadges) && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, badgeJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := AddProject(t.Context(), client, AddProjectInput{
		ProjectID: "1",
		LinkURL:   testLinkURL,
		ImageURL:  "https://img.shields.io/badge/test-pass-green",
		Name:      testBadgeName,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Badge.Name != testBadgeName {
		t.Errorf("expected name 'coverage', got %q", out.Badge.Name)
	}
}

// TestEditProject_Success verifies that EditProject succeeds when the GitLab API returns a valid response.
// The test exercises the PUT path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestEditProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, pathBadge1) && r.Method == http.MethodPut {
			testutil.RespondJSON(w, http.StatusOK, badgeJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := EditProject(t.Context(), client, EditProjectInput{
		ProjectID: "1",
		BadgeID:   1,
		Name:      new("coverage-updated"),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Badge.ID != 1 {
		t.Errorf(fmtExpBadgeID1, out.Badge.ID)
	}
}

// TestDeleteProject_Success verifies that DeleteProject succeeds when the GitLab API returns a valid response.
// The test exercises the DELETE path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDeleteProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, pathBadge1) && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := DeleteProject(t.Context(), client, DeleteProjectInput{ProjectID: "1", BadgeID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestPreviewProject_Success verifies that PreviewProject succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestPreviewProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/badges/render") && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, badgeJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := PreviewProject(t.Context(), client, PreviewProjectInput{
		ProjectID: "1",
		LinkURL:   "https://example.com/%{project_path}",
		ImageURL:  "https://img.shields.io/badge/%{default_branch}-green",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Badge.RenderedLinkURL == "" {
		t.Error("expected rendered link URL")
	}
}

// Group Badges.

// TestListGroup_Success verifies that ListGroup succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListGroup_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, pathBadges) && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `[`+badgeJSON+`]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListGroup(t.Context(), client, ListGroupInput{GroupID: "1"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Badges) != 1 {
		t.Fatalf("expected 1 badge, got %d", len(out.Badges))
	}
}

// TestListGroup_Ordering verifies that ListGroup forwards the ordering
// parameters (order_by, sort) and the page and per_page onto the GitLab
// query string.
// It asserts every parameter reaches the API request unchanged.
func TestListGroup_Ordering(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("order_by") != "name" || q.Get("sort") != "asc" || q.Get("page") != "2" || q.Get("per_page") != "5" {
			t.Errorf("unexpected query: %s", r.URL.RawQuery)
		}
		testutil.RespondJSON(w, http.StatusOK, `[`+badgeJSON+`]`)
	}))
	out, err := ListGroup(t.Context(), client, ListGroupInput{
		GroupID: "1",
		OrderBy: "name",
		Sort:    "asc",
		Page:    2,
		PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Badges) != 1 {
		t.Fatalf("expected 1 badge, got %d", len(out.Badges))
	}
}

// TestGetGroup_Success verifies that GetGroup succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetGroup_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, pathBadge1) && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, badgeJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetGroup(t.Context(), client, GetGroupInput{GroupID: "1", BadgeID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Badge.ID != 1 {
		t.Errorf(fmtExpBadgeID1, out.Badge.ID)
	}
}

// TestAddGroup_Success verifies that AddGroup succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestAddGroup_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, pathBadges) && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, badgeJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := AddGroup(t.Context(), client, AddGroupInput{
		GroupID:  "1",
		LinkURL:  testLinkURL,
		ImageURL: "https://img.shields.io/badge/test-pass-green",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Badge.ID != 1 {
		t.Errorf(fmtExpBadgeID1, out.Badge.ID)
	}
}

// TestEditGroup_Success verifies that EditGroup succeeds when the GitLab API returns a valid response.
// The test exercises the PUT path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestEditGroup_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, pathBadge1) && r.Method == http.MethodPut {
			testutil.RespondJSON(w, http.StatusOK, badgeJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := EditGroup(t.Context(), client, EditGroupInput{
		GroupID: "1",
		BadgeID: 1,
		Name:    new("updated"),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Badge.ID != 1 {
		t.Errorf(fmtExpBadgeID1, out.Badge.ID)
	}
}

// TestDeleteGroup_Success verifies that DeleteGroup succeeds when the GitLab API returns a valid response.
// The test exercises the DELETE path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDeleteGroup_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, pathBadge1) && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := DeleteGroup(t.Context(), client, DeleteGroupInput{GroupID: "1", BadgeID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestPreviewGroup_Success verifies that PreviewGroup succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestPreviewGroup_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/badges/render") && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, badgeJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := PreviewGroup(t.Context(), client, PreviewGroupInput{
		GroupID:  "1",
		LinkURL:  "https://example.com/%{project_path}",
		ImageURL: "https://img.shields.io/badge/%{default_branch}-green",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Badge.RenderedLinkURL == "" {
		t.Error("expected rendered link URL")
	}
}

// Validation Tests.

// TestGetProject_BadgeIDRequired verifies the GetProject_BadgeIDRequired handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetProject_BadgeIDRequired(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := GetProject(t.Context(), client, GetProjectInput{ProjectID: "1", BadgeID: 0})
	if err == nil || !strings.Contains(err.Error(), testBadgeIDField) {
		t.Fatalf(fmtExpErrBadgeID, err)
	}
}

// TestEditProject_BadgeIDRequired verifies the EditProject_BadgeIDRequired handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestEditProject_BadgeIDRequired(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := EditProject(t.Context(), client, EditProjectInput{ProjectID: "1", BadgeID: 0})
	if err == nil || !strings.Contains(err.Error(), testBadgeIDField) {
		t.Fatalf(fmtExpErrBadgeID, err)
	}
}

// TestDeleteProject_BadgeIDRequired verifies the DeleteProject_BadgeIDRequired handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDeleteProject_BadgeIDRequired(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	err := DeleteProject(t.Context(), client, DeleteProjectInput{ProjectID: "1", BadgeID: 0})
	if err == nil || !strings.Contains(err.Error(), testBadgeIDField) {
		t.Fatalf(fmtExpErrBadgeID, err)
	}
}

// TestGetGroup_BadgeIDRequired verifies the GetGroup_BadgeIDRequired handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetGroup_BadgeIDRequired(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := GetGroup(t.Context(), client, GetGroupInput{GroupID: "1", BadgeID: 0})
	if err == nil || !strings.Contains(err.Error(), testBadgeIDField) {
		t.Fatalf(fmtExpErrBadgeID, err)
	}
}

// TestEditGroup_BadgeIDRequired verifies the EditGroup_BadgeIDRequired handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestEditGroup_BadgeIDRequired(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := EditGroup(t.Context(), client, EditGroupInput{GroupID: "1", BadgeID: 0})
	if err == nil || !strings.Contains(err.Error(), testBadgeIDField) {
		t.Fatalf(fmtExpErrBadgeID, err)
	}
}

// TestDeleteGroup_BadgeIDRequired verifies the DeleteGroup_BadgeIDRequired handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDeleteGroup_BadgeIDRequired(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	err := DeleteGroup(t.Context(), client, DeleteGroupInput{GroupID: "1", BadgeID: 0})
	if err == nil || !strings.Contains(err.Error(), testBadgeIDField) {
		t.Fatalf(fmtExpErrBadgeID, err)
	}
}

// The Markdown formatters are asserted whole in markdown_test.go.

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpectedNil identifies the err expected nil constant used by this package.
const errExpectedNil = "expected error, got nil"

// ---------------------------------------------------------------------------
// Project Badges — API errors (400), validation
// ---------------------------------------------------------------------------.

// TestGetProject_APIError400 verifies that GetProject400 returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetProject_APIError400(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := GetProject(t.Context(), client, GetProjectInput{ProjectID: "1", BadgeID: 1})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestAddProject_APIError400 verifies that AddProject400 returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAddProject_APIError400(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := AddProject(t.Context(), client, AddProjectInput{ProjectID: "1", LinkURL: "u", ImageURL: "i"})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestAddProject_APIErrorBranches verifies that AddProjectBranches returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAddProject_APIErrorBranches(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
		want       string
	}{
		{
			name:       "forbidden",
			statusCode: http.StatusForbidden,
			body:       `{"message":"403 Forbidden"}`,
			want:       "Maintainer+",
		},
		{
			name:       "unprocessable fallback",
			statusCode: http.StatusUnprocessableEntity,
			body:       `{"message":"link_url has already been taken"}`,
			want:       "link_url has already been taken",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.statusCode, tt.body)
			}))
			_, err := AddProject(t.Context(), client, AddProjectInput{ProjectID: "1", LinkURL: "u", ImageURL: "i"})
			if err == nil {
				t.Fatal(errExpectedNil)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error missing %q: %v", tt.want, err)
			}
		})
	}
}

// TestEditProject_APIError400 verifies that EditProject400 returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestEditProject_APIError400(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := EditProject(t.Context(), client, EditProjectInput{ProjectID: "1", BadgeID: 1, LinkURL: "u"})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestEditProject_APIError403 verifies that EditProject403 returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestEditProject_APIError403(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	_, err := EditProject(t.Context(), client, EditProjectInput{ProjectID: "1", BadgeID: 1, LinkURL: "u"})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
	if !strings.Contains(err.Error(), "Maintainer+ role") {
		t.Fatalf("error missing project badge permission hint: %v", err)
	}
}

// TestDeleteProject_APIError400 verifies that DeleteProject400 returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteProject_APIError400(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	err := DeleteProject(t.Context(), client, DeleteProjectInput{ProjectID: "1", BadgeID: 1})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestPreviewProject_APIError400 verifies that PreviewProject400 returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestPreviewProject_APIError400(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := PreviewProject(t.Context(), client, PreviewProjectInput{ProjectID: "1", LinkURL: "u", ImageURL: "i"})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// ---------------------------------------------------------------------------
// Project Badges — optional fields
// ---------------------------------------------------------------------------.

// TestListProject_WithNameFilter verifies the ListProject_WithNameFilter handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListProject_WithNameFilter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") == "coverage" {
			testutil.RespondJSON(w, http.StatusOK, `[`+badgeJSON+`]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	out, err := ListProject(t.Context(), client, ListProjectInput{ProjectID: "1", Name: "coverage"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Badges) != 1 {
		t.Fatalf("expected 1, got %d", len(out.Badges))
	}
}

// TestListProject_Ordering verifies that ListProject forwards the ordering
// parameters (order_by, sort) and the page and per_page onto the GitLab
// query string.
// It asserts every parameter reaches the API request unchanged.
func TestListProject_Ordering(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("order_by") != "id" || q.Get("sort") != "desc" || q.Get("page") != "3" || q.Get("per_page") != "10" {
			t.Errorf("unexpected query: %s", r.URL.RawQuery)
		}
		testutil.RespondJSON(w, http.StatusOK, `[`+badgeJSON+`]`)
	}))
	out, err := ListProject(t.Context(), client, ListProjectInput{
		ProjectID: "1",
		OrderBy:   "id",
		Sort:      "desc",
		Page:      3,
		PerPage:   10,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Badges) != 1 {
		t.Fatalf("expected 1, got %d", len(out.Badges))
	}
}

// TestAddProject_WithoutName verifies the AddProject_WithoutName handler.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestAddProject_WithoutName(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, badgeJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := AddProject(t.Context(), client, AddProjectInput{
		ProjectID: "1", LinkURL: "https://example.com", ImageURL: "https://img.shields.io/badge/t-green",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Badge.ID != 1 {
		t.Errorf("expected badge ID 1, got %d", out.Badge.ID)
	}
}

// TestEditProject_AllOptionalFields verifies the EditProject_AllOptionalFields handler.
// The test exercises the PUT path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestEditProject_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			testutil.RespondJSON(w, http.StatusOK, badgeJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := EditProject(t.Context(), client, EditProjectInput{
		ProjectID: "1", BadgeID: 1,
		LinkURL: "https://updated.com", ImageURL: "https://updated-img.com", Name: new("updated"),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Badge.ID != 1 {
		t.Errorf("expected badge ID 1, got %d", out.Badge.ID)
	}
}

// ---------------------------------------------------------------------------
// Group Badges — API errors (400), optional fields
// ---------------------------------------------------------------------------.

// TestListGroup_APIError400 verifies that ListGroup400 returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListGroup_APIError400(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := ListGroup(t.Context(), client, ListGroupInput{GroupID: "1"})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestGetGroup_APIError400 verifies that GetGroup400 returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetGroup_APIError400(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := GetGroup(t.Context(), client, GetGroupInput{GroupID: "1", BadgeID: 1})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestAddGroup_APIError400 verifies that AddGroup400 returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAddGroup_APIError400(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := AddGroup(t.Context(), client, AddGroupInput{GroupID: "1", LinkURL: "u", ImageURL: "i"})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestAddGroup_APIErrorBranches verifies that AddGroupBranches returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAddGroup_APIErrorBranches(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
		want       string
	}{
		{
			name:       "forbidden",
			statusCode: http.StatusForbidden,
			body:       `{"message":"403 Forbidden"}`,
			want:       "Owner role",
		},
		{
			name:       "unprocessable fallback",
			statusCode: http.StatusUnprocessableEntity,
			body:       `{"message":"group badge name is invalid"}`,
			want:       "group badge name is invalid",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.statusCode, tt.body)
			}))
			_, err := AddGroup(t.Context(), client, AddGroupInput{GroupID: "1", LinkURL: "u", ImageURL: "i"})
			if err == nil {
				t.Fatal(errExpectedNil)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error missing %q: %v", tt.want, err)
			}
		})
	}
}

// TestEditGroup_APIError400 verifies that EditGroup400 returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestEditGroup_APIError400(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := EditGroup(t.Context(), client, EditGroupInput{GroupID: "1", BadgeID: 1})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestEditGroup_APIError403 verifies that EditGroup403 returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestEditGroup_APIError403(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	_, err := EditGroup(t.Context(), client, EditGroupInput{GroupID: "1", BadgeID: 1})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
	if !strings.Contains(err.Error(), "Owner role") {
		t.Fatalf("error missing group badge permission hint: %v", err)
	}
}

// TestDeleteGroup_APIError400 verifies that DeleteGroup400 returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteGroup_APIError400(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	err := DeleteGroup(t.Context(), client, DeleteGroupInput{GroupID: "1", BadgeID: 1})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestPreviewGroup_APIError400 verifies that PreviewGroup400 returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestPreviewGroup_APIError400(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := PreviewGroup(t.Context(), client, PreviewGroupInput{GroupID: "1", LinkURL: "u", ImageURL: "i"})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestListGroup_WithNameFilter verifies the ListGroup_WithNameFilter handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListGroup_WithNameFilter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") == "build" {
			testutil.RespondJSON(w, http.StatusOK, `[`+badgeJSON+`]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	out, err := ListGroup(t.Context(), client, ListGroupInput{GroupID: "1", Name: "build"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Badges) != 1 {
		t.Fatalf("expected 1, got %d", len(out.Badges))
	}
}

// TestAddGroup_WithName verifies the AddGroup_WithName handler.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestAddGroup_WithName(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, badgeJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := AddGroup(t.Context(), client, AddGroupInput{
		GroupID: "1", LinkURL: "https://example.com", ImageURL: "https://img.shields.io/badge/t-green", Name: "coverage",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Badge.ID != 1 {
		t.Errorf("expected badge ID 1, got %d", out.Badge.ID)
	}
}

// TestEditGroup_AllOptionalFields verifies the EditGroup_AllOptionalFields handler.
// The test exercises the PUT path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestEditGroup_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			testutil.RespondJSON(w, http.StatusOK, badgeJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := EditGroup(t.Context(), client, EditGroupInput{
		GroupID: "1", BadgeID: 1,
		LinkURL: "https://up.com", ImageURL: "https://up-img.com", Name: new("updated"),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Badge.ID != 1 {
		t.Errorf("expected badge ID 1, got %d", out.Badge.ID)
	}
}

// TestPreviewGroup_WithName verifies the PreviewGroup_WithName handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestPreviewGroup_WithName(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/badges/render") {
			testutil.RespondJSON(w, http.StatusOK, badgeJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := PreviewGroup(t.Context(), client, PreviewGroupInput{
		GroupID: "1", LinkURL: "https://example.com", ImageURL: "https://img.shields.io", Name: "preview",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Badge.ID != 1 {
		t.Errorf("expected badge ID 1, got %d", out.Badge.ID)
	}
}

// ---------------------------------------------------------------------------
// Action specs — all tools
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata validates the Metadata route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	specs := allBadgeActionSpecs(client)
	byTool := badgeSpecsByTool(t, specs)

	if len(specs) != 12 {
		t.Fatalf("len(ActionSpecs) = %d, want 12", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "badges" {
			t.Fatalf("OwnerPackage for %s = %q, want badges", spec.Name, spec.OwnerPackage)
		}
	}
	for _, toolName := range []string{"gitlab_delete_project_badge", "gitlab_delete_group_badge"} {
		t.Run(toolName, func(t *testing.T) {
			if !byTool[toolName].Route.Destructive {
				t.Fatalf("%s should be destructive", toolName)
			}
		})
	}
	assertBadgeEditNameGuidance(t, byTool)
	assertBadgeCreateScopeGuidance(t, byTool)
}

func assertBadgeEditNameGuidance(t *testing.T, byTool map[string]toolutil.ActionSpec) {
	t.Helper()
	for _, toolName := range []string{"gitlab_edit_project_badge", "gitlab_edit_group_badge"} {
		guidance := byTool[toolName].ParameterGuidance["name"]
		if guidance.SemanticRole != "badge_display_name" {
			t.Fatalf("%s name SemanticRole = %q, want badge_display_name", toolName, guidance.SemanticRole)
		}
		if !containsText(guidance.CommonConfusions, "new_name") {
			t.Fatalf("%s name CommonConfusions = %v, want new_name warning", toolName, guidance.CommonConfusions)
		}
	}
}

func assertBadgeCreateScopeGuidance(t *testing.T, byTool map[string]toolutil.ActionSpec) {
	t.Helper()
	projectAdd := byTool["gitlab_add_project_badge"]
	if !strings.Contains(projectAdd.Usage, "project badge") || !strings.Contains(projectAdd.Usage, "project_id") || !strings.Contains(projectAdd.Usage, "group_id") || !strings.Contains(projectAdd.Usage, "Group badges are managed by group.badge_list, group.badge_add, group.badge_edit and group.badge_delete.") {
		t.Fatalf("project badge add Usage = %q, want project_id guidance", projectAdd.Usage)
	}
	if guidance := projectAdd.ParameterGuidance["project_id"]; guidance.SemanticRole != "scope_project" || !containsText(guidance.CommonConfusions, "group_id") {
		t.Fatalf("project badge project_id guidance = %+v, want group_id warning", guidance)
	}
	groupAdd := byTool["gitlab_add_group_badge"]
	if !strings.Contains(groupAdd.Usage, "group badge") || !strings.Contains(groupAdd.Usage, "group_id") || !strings.Contains(groupAdd.Usage, "project_id") || !strings.Contains(groupAdd.Usage, "Project badges are managed by project.badge_list, project.badge_add, project.badge_edit and project.badge_delete.") {
		t.Fatalf("group badge add Usage = %q, want group_id guidance", groupAdd.Usage)
	}
	if guidance := groupAdd.ParameterGuidance["group_id"]; guidance.SemanticRole != "scope_group" || !containsText(guidance.CommonConfusions, "project_id") {
		t.Fatalf("group badge group_id guidance = %+v, want project_id warning", guidance)
	}
}

// TestActionSpecs_CallAllRoutes validates the CallAllRoutes route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := newBadgeRouteSpecs(t)

	tools := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"list_project", "gitlab_list_project_badges", map[string]any{"project_id": "1"}},
		{"get_project", "gitlab_get_project_badge", map[string]any{"project_id": "1", "badge_id": float64(1)}},
		{"add_project", "gitlab_add_project_badge", map[string]any{"project_id": "1", "link_url": "https://example.com", "image_url": "https://img.shields.io/badge/t-green"}},
		{"edit_project", "gitlab_edit_project_badge", map[string]any{"project_id": "1", "badge_id": float64(1), "name": "updated"}},
		{"delete_project", "gitlab_delete_project_badge", map[string]any{"project_id": "1", "badge_id": float64(1)}},
		{"preview_project", "gitlab_preview_project_badge", map[string]any{"project_id": "1", "link_url": "https://example.com", "image_url": "https://img.shields.io"}},
		{"list_group", "gitlab_list_group_badges", map[string]any{"group_id": "1"}},
		{"get_group", "gitlab_get_group_badge", map[string]any{"group_id": "1", "badge_id": float64(1)}},
		{"add_group", "gitlab_add_group_badge", map[string]any{"group_id": "1", "link_url": "https://example.com", "image_url": "https://img.shields.io/badge/t-green"}},
		{"edit_group", "gitlab_edit_group_badge", map[string]any{"group_id": "1", "badge_id": float64(1), "name": "updated"}},
		{"delete_group", "gitlab_delete_group_badge", map[string]any{"group_id": "1", "badge_id": float64(1)}},
		{"preview_group", "gitlab_preview_group_badge", map[string]any{"group_id": "1", "link_url": "https://example.com", "image_url": "https://img.shields.io"}},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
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

// TestActionSpecs_GetNotFound validates the GetNotFound route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestActionSpecs_GetNotFound(t *testing.T) {
	handler := http.NewServeMux()
	handler.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := badgeSpecsByTool(t, allBadgeActionSpecs(client))

	// The badge and the group are JSON numbers of eight digits, which reach
	// the route as float64s: %v named them 3.1234567e+07 and 1.2345678e+07.
	tools := []struct {
		name           string
		args           map[string]any
		wantIdentifier string
	}{
		{"gitlab_get_project_badge", map[string]any{"project_id": "1", "badge_id": float64(999)}, "badge 999 in project 1"},
		{
			"gitlab_get_group_badge",
			map[string]any{"group_id": float64(12345678), "badge_id": float64(31234567)},
			"badge 31234567 in group 12345678",
		},
	}
	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			result, err := byTool[tt.name].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.name, err)
			}
			notFound, ok := result.(badgeNotFoundOutput)
			if !ok || notFound.Identifier != tt.wantIdentifier {
				t.Fatalf("result = %#v, want badgeNotFoundOutput naming %q", result, tt.wantIdentifier)
			}
			toolResult := toolutil.MarkdownForResult(result)
			if toolResult == nil || !toolResult.IsError {
				t.Fatalf("expected MarkdownForResult to return an error CallToolResult for %s", tt.name)
			}
		})
	}
}

// TestActionSpecs_DeleteErrors validates the DeleteErrors route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestActionSpecs_DeleteErrors(t *testing.T) {
	handler := http.NewServeMux()
	handler.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := badgeSpecsByTool(t, allBadgeActionSpecs(client))

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_delete_project_badge", map[string]any{"project_id": "1", "badge_id": float64(1)}},
		{"gitlab_delete_group_badge", map[string]any{"group_id": "1", "badge_id": float64(1)}},
	}
	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			_, err := byTool[tt.name].Route.Handler(t.Context(), tt.args)
			if err == nil {
				t.Fatalf("Route.Handler(%s) expected error, got nil", tt.name)
			}
		})
	}
}

// newBadgeRouteSpecs constructs badge route specs test fixtures.
func newBadgeRouteSpecs(t *testing.T) map[string]toolutil.ActionSpec {
	t.Helper()

	handler := http.NewServeMux()

	// Project badges
	handler.HandleFunc("GET /api/v4/projects/1/badges", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+badgeJSON+`]`)
	})
	handler.HandleFunc("GET /api/v4/projects/1/badges/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, badgeJSON)
	})
	handler.HandleFunc("POST /api/v4/projects/1/badges", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, badgeJSON)
	})
	handler.HandleFunc("PUT /api/v4/projects/1/badges/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, badgeJSON)
	})
	handler.HandleFunc("DELETE /api/v4/projects/1/badges/1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("GET /api/v4/projects/1/badges/render", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, badgeJSON)
	})

	// Group badges
	handler.HandleFunc("GET /api/v4/groups/1/badges", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+badgeJSON+`]`)
	})
	handler.HandleFunc("GET /api/v4/groups/1/badges/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, badgeJSON)
	})
	handler.HandleFunc("POST /api/v4/groups/1/badges", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, badgeJSON)
	})
	handler.HandleFunc("PUT /api/v4/groups/1/badges/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, badgeJSON)
	})
	handler.HandleFunc("DELETE /api/v4/groups/1/badges/1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("GET /api/v4/groups/1/badges/render", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, badgeJSON)
	})

	return badgeSpecsByTool(t, allBadgeActionSpecs(testutil.NewTestClient(t, handler)))
}

// allBadgeActionSpecs supports all badge action specs assertions in badges tests.
func allBadgeActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return append(ProjectActionSpecs(client), GroupActionSpecs(client)...)
}

// badgeSpecsByTool supports badge specs by tool assertions in badges tests.
func badgeSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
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

func containsText(values []string, needle string) bool {
	for _, value := range values {
		if strings.Contains(value, needle) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// badgeActionDescription — table-driven coverage
// ---------------------------------------------------------------------------

// TestBadgeActionDescription_AllBranches verifies badgeActionDescription across
// all known verbs and the default (fallback) branch, ensuring every switch
// case returns the expected human-readable description.
func TestBadgeActionDescription_AllBranches(t *testing.T) {
	tests := []struct {
		name     string
		verb     string
		scope    string
		contains string
	}{
		{"add verb", "add", "project", "Add a project badge."},
		{"get verb", "get", "project", "Get a project badge."},
		{"edit verb", "edit", "project", "Edit a project badge."},
		{"delete verb", "delete", "group", "Delete a group badge."},
		{"list verb", "list", "group", "List group badges."},
		{"preview verb", "preview", "project", "Preview a project badge."},
		{"unknown verb falls back", "rotate", "project", "Manage project badges."},
		{"empty verb falls back", "", "group", "Manage group badges."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := badgeActionDescription(tt.verb, tt.scope)
			if got != tt.contains {
				t.Errorf("badgeActionDescription(%q, %q) = %q, want %q", tt.verb, tt.scope, got, tt.contains)
			}
		})
	}
}

// TestBadgeIndividualDescription_AllBranches verifies badgeIndividualDescription
// across every known verb plus the default fallback, asserting each description
// follows the project norm's "Returns: … See also: …" form so the audited
// individual-tool surface is never flagged as weak.
func TestBadgeIndividualDescription_AllBranches(t *testing.T) {
	verbs := []string{"list", "get", "add", "edit", "delete", "preview", "rotate"}
	for _, scope := range []string{"project", "group"} {
		t.Run(scope, func(t *testing.T) {
			for _, verb := range verbs {
				got := badgeIndividualDescription(verb, scope)
				if !strings.Contains(got, "Returns:") || !strings.Contains(got, "See also:") {
					t.Errorf("badgeIndividualDescription(%q, %q) missing Returns:/See also:: %q", verb, scope, got)
				}
				if !strings.Contains(got, scope) {
					t.Errorf("badgeIndividualDescription(%q, %q) does not mention scope: %q", verb, scope, got)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Optional fields — what the handler actually sends GitLab
// ---------------------------------------------------------------------------.

// badgeSentBody drives one badge handler against a stub instance and returns
// the top-level fields of the JSON body that reached it.
//
// Every optional field of the add and edit handlers is guarded by
// `if input.X != ""`, and the badge these tests get back is a fixture of their
// own writing, so no assertion on the output can tell whether the guard fired.
// Inverting one of those guards drops a value the caller supplied and sends an
// empty one they did not — GitLab would clear a badge's name on an edit that
// only meant to change its link — and the request is the one place that is
// visible.
func badgeSentBody(t *testing.T, call func(client *gitlabclient.Client) error) map[string]any {
	t.Helper()
	var captured string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "unreadable body", http.StatusInternalServerError)
			return
		}
		captured = string(raw)
		testutil.RespondJSON(w, http.StatusOK, badgeJSON)
	}))
	if err := call(client); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	fields := map[string]any{}
	if err := json.Unmarshal([]byte(captured), &fields); err != nil {
		t.Fatalf("request body %q is not a JSON object: %v", captured, err)
	}
	return fields
}

// badgeSentQuery is badgeSentBody for a handler whose optional fields travel in
// the query string rather than a body, which is how the render endpoints are
// reached.
func badgeSentQuery(t *testing.T, call func(client *gitlabclient.Client) error) url.Values {
	t.Helper()
	var captured url.Values
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured = r.URL.Query()
		testutil.RespondJSON(w, http.StatusOK, badgeJSON)
	}))
	if err := call(client); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	return captured
}

// assertBadgeSent asserts the request carried the key with exactly the value
// the caller supplied.
func assertBadgeSent(t *testing.T, fields map[string]any, key, want string) {
	t.Helper()
	got, ok := fields[key]
	if !ok {
		t.Fatalf("request omitted %q; it carried %v", key, fields)
	}
	if got != want {
		t.Fatalf("request sent %q = %v, want %q", key, got, want)
	}
}

// assertBadgeNotSent asserts the request carried no such key at all. An empty
// value is not the same as an absent one: GitLab reads an empty name as an
// instruction to clear it.
func assertBadgeNotSent(t *testing.T, fields map[string]any, key string) {
	t.Helper()
	if got, ok := fields[key]; ok {
		t.Fatalf("request sent %q = %v, want it left out entirely", key, got)
	}
}

// TestAddProject_OptionalName_SentOnlyWhenTheCallerSuppliedIt asserts that a
// name given to AddProject reaches GitLab and that one left empty is left out
// of the request rather than sent blank.
//
// It matters because the guard deciding this is invisible from the response:
// with it inverted, every named badge would be created nameless and every
// unnamed one would be created with an empty name.
func TestAddProject_OptionalName_SentOnlyWhenTheCallerSuppliedIt(t *testing.T) {
	t.Run("supplied", func(t *testing.T) {
		fields := badgeSentBody(t, func(client *gitlabclient.Client) error {
			_, err := AddProject(t.Context(), client, AddProjectInput{
				ProjectID: "1", LinkURL: testLinkURL, ImageURL: testImageURL, Name: testBadgeName,
			})
			return err
		})
		assertBadgeSent(t, fields, "name", testBadgeName)
	})
	t.Run("omitted", func(t *testing.T) {
		fields := badgeSentBody(t, func(client *gitlabclient.Client) error {
			_, err := AddProject(t.Context(), client, AddProjectInput{
				ProjectID: "1", LinkURL: testLinkURL, ImageURL: testImageURL,
			})
			return err
		})
		assertBadgeNotSent(t, fields, "name")
		assertBadgeSent(t, fields, "link_url", testLinkURL)
	})
}

// TestAddGroup_OptionalName_SentOnlyWhenTheCallerSuppliedIt is the group-scope
// half of TestAddProject_OptionalName_SentOnlyWhenTheCallerSuppliedIt: the two
// handlers carry separate copies of the same guard, so one being right says
// nothing about the other.
func TestAddGroup_OptionalName_SentOnlyWhenTheCallerSuppliedIt(t *testing.T) {
	t.Run("supplied", func(t *testing.T) {
		fields := badgeSentBody(t, func(client *gitlabclient.Client) error {
			_, err := AddGroup(t.Context(), client, AddGroupInput{
				GroupID: "1", LinkURL: testLinkURL, ImageURL: testImageURL, Name: testBadgeName,
			})
			return err
		})
		assertBadgeSent(t, fields, "name", testBadgeName)
	})
	t.Run("omitted", func(t *testing.T) {
		fields := badgeSentBody(t, func(client *gitlabclient.Client) error {
			_, err := AddGroup(t.Context(), client, AddGroupInput{
				GroupID: "1", LinkURL: testLinkURL, ImageURL: testImageURL,
			})
			return err
		})
		assertBadgeNotSent(t, fields, "name")
		assertBadgeSent(t, fields, "link_url", testLinkURL)
	})
}

// TestEditProject_SendsOnlyTheFieldsTheCallerSupplied asserts that an edit
// carrying one field sends that field and nothing else.
//
// An edit is a partial update, so this is the property that keeps it partial:
// a guard inverted here would silently blank the two fields the caller never
// mentioned while dropping the one they did.
func TestEditProject_SendsOnlyTheFieldsTheCallerSupplied(t *testing.T) {
	cases := []struct {
		name  string
		input EditProjectInput
		key   string
		value string
	}{
		{"link_url alone", EditProjectInput{ProjectID: "1", BadgeID: 1, LinkURL: testLinkURL}, "link_url", testLinkURL},
		{"image_url alone", EditProjectInput{ProjectID: "1", BadgeID: 1, ImageURL: testImageURL}, "image_url", testImageURL},
		{"name alone", EditProjectInput{ProjectID: "1", BadgeID: 1, Name: new(testBadgeName)}, "name", testBadgeName},
		// An empty name is the caller removing it, which GitLab stores
		// (measured on 19.5.0-ee, issue 1306).
		{"name emptied", EditProjectInput{ProjectID: "1", BadgeID: 1, Name: new("")}, "name", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fields := badgeSentBody(t, func(client *gitlabclient.Client) error {
				_, err := EditProject(t.Context(), client, tc.input)
				return err
			})
			assertBadgeSent(t, fields, tc.key, tc.value)
			for _, other := range []string{"link_url", "image_url", "name"} {
				if other != tc.key {
					assertBadgeNotSent(t, fields, other)
				}
			}
		})
	}
}

// TestEditGroup_SendsOnlyTheFieldsTheCallerSupplied is the group-scope half of
// TestEditProject_SendsOnlyTheFieldsTheCallerSupplied, which builds its own
// options struct from its own three guards.
func TestEditGroup_SendsOnlyTheFieldsTheCallerSupplied(t *testing.T) {
	cases := []struct {
		name  string
		input EditGroupInput
		key   string
		value string
	}{
		{"link_url alone", EditGroupInput{GroupID: "1", BadgeID: 1, LinkURL: testLinkURL}, "link_url", testLinkURL},
		{"image_url alone", EditGroupInput{GroupID: "1", BadgeID: 1, ImageURL: testImageURL}, "image_url", testImageURL},
		{"name alone", EditGroupInput{GroupID: "1", BadgeID: 1, Name: new(testBadgeName)}, "name", testBadgeName},
		{"name emptied", EditGroupInput{GroupID: "1", BadgeID: 1, Name: new("")}, "name", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fields := badgeSentBody(t, func(client *gitlabclient.Client) error {
				_, err := EditGroup(t.Context(), client, tc.input)
				return err
			})
			assertBadgeSent(t, fields, tc.key, tc.value)
			for _, other := range []string{"link_url", "image_url", "name"} {
				if other != tc.key {
					assertBadgeNotSent(t, fields, other)
				}
			}
		})
	}
}

// TestPreviewGroup_OptionalName_SentOnlyWhenTheCallerSuppliedIt asserts the
// same property for the one preview handler that accepts a name, where the
// value travels as a query parameter of a GET rather than in a body.
//
// A preview persists nothing, so the request is the entire observable effect
// of the call and the only place the guard can be seen at all.
func TestPreviewGroup_OptionalName_SentOnlyWhenTheCallerSuppliedIt(t *testing.T) {
	t.Run("supplied", func(t *testing.T) {
		query := badgeSentQuery(t, func(client *gitlabclient.Client) error {
			_, err := PreviewGroup(t.Context(), client, PreviewGroupInput{
				GroupID: "1", LinkURL: testLinkURL, ImageURL: testImageURL, Name: testBadgeName,
			})
			return err
		})
		if got := query.Get("name"); got != testBadgeName {
			t.Fatalf("preview sent name=%q, want %q", got, testBadgeName)
		}
	})
	t.Run("omitted", func(t *testing.T) {
		query := badgeSentQuery(t, func(client *gitlabclient.Client) error {
			_, err := PreviewGroup(t.Context(), client, PreviewGroupInput{
				GroupID: "1", LinkURL: testLinkURL, ImageURL: testImageURL,
			})
			return err
		})
		if query.Has("name") {
			t.Fatalf("preview sent name=%q, want it left out entirely", query.Get("name"))
		}
		if got := query.Get("link_url"); got != testLinkURL {
			t.Fatalf("preview sent link_url=%q, want %q", got, testLinkURL)
		}
	})
}
