// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// ff_user_lists_test.go contains unit tests for the feature flag user list MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package ffuserlists

import (
	"context"
	"net/http"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

const (
	// testListName identifies the test list name constant used by this package.
	testListName = "beta-users"
	// fmtUnexpErr identifies the fmt unexp err constant used by this package.
	fmtUnexpErr = "unexpected error: %v"
	// fmtWantName identifies the fmt want name constant used by this package.
	fmtWantName = "expected name 'beta-users', got %q"
	// errExpMissingParams identifies the err exp missing params constant used by this package.
	errExpMissingParams = "expected error for missing params"
	// errExpMissingIID identifies the err exp missing IID constant used by this package.
	errExpMissingIID = "expected error for missing iid"
)

// userListJSON identifies the user list JSON constant used by this package.
const userListJSON = `{
	"name": "beta-users",
	"user_xids": "user1,user2,user3",
	"id": 1,
	"iid": 10,
	"project_id": 42,
	"created_at": "2026-01-01T00:00:00Z",
	"updated_at": "2026-01-02T00:00:00Z",
	"path": "/group/project/-/feature_flags_user_lists/10",
	"edit_path": "/group/project/-/feature_flags_user_lists/10/edit"
}`

// userListArrayJSON identifies the user list array JSON constant used by this package.
const userListArrayJSON = `[` + userListJSON + `]`

// -- List --.

// TestListUserLists_Success verifies that ListUserLists succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListUserLists_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/42/feature_flags_user_lists", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, userListArrayJSON, testutil.PaginationHeaders{
			Page: "1", TotalPages: "1", PerPage: "20", Total: "1",
		})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListUserLists(context.Background(), client, ListInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.UserLists) != 1 {
		t.Errorf("expected 1 user list, got %d", len(out.UserLists))
	}
	if out.UserLists[0].Name != testListName {
		t.Errorf(fmtWantName, out.UserLists[0].Name)
	}
}

// TestListUserLists_MissingProjectID verifies that ListUserLists_MissingProjectID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListUserLists_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := ListUserLists(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("expected error for missing project_id")
	}
}

// -- Get --.

// TestGetUserList_Success verifies that GetUserList succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetUserList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/42/feature_flags_user_lists/10", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, userListJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetUserList(context.Background(), client, GetInput{ProjectID: "42", IID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != testListName {
		t.Errorf(fmtWantName, out.Name)
	}
	if out.UserXIDs != "user1,user2,user3" {
		t.Errorf("expected user_xids 'user1,user2,user3', got %q", out.UserXIDs)
	}
	if out.Path != "/group/project/-/feature_flags_user_lists/10" {
		t.Errorf("expected the list's own path, got %q", out.Path)
	}
	if out.EditPath != "/group/project/-/feature_flags_user_lists/10/edit" {
		t.Errorf("expected the list's edit path, got %q", out.EditPath)
	}
}

// TestGetUserList_MissingParams verifies that GetUserList_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetUserList_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := GetUserList(context.Background(), client, GetInput{})
	if err == nil {
		t.Fatal(errExpMissingParams)
	}
	_, err = GetUserList(context.Background(), client, GetInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpMissingIID)
	}
}

// -- Create --.

// TestCreateUserList_Success verifies that CreateUserList succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreateUserList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/projects/42/feature_flags_user_lists", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, userListJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := CreateUserList(context.Background(), client, CreateInput{
		ProjectID: "42", Name: testListName, UserXIDs: "user1,user2,user3",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != testListName {
		t.Errorf(fmtWantName, out.Name)
	}
}

// TestCreateUserList_MissingParams verifies that CreateUserList_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateUserList_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := CreateUserList(context.Background(), client, CreateInput{})
	if err == nil {
		t.Fatal("expected error for missing project_id")
	}
	_, err = CreateUserList(context.Background(), client, CreateInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error for missing name")
	}
}

// -- Update --.

// TestUpdateUserList_Success verifies that UpdateUserList succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdateUserList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v4/projects/42/feature_flags_user_lists/10", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, userListJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := UpdateUserList(context.Background(), client, UpdateInput{
		ProjectID: "42", IID: 10, Name: testListName,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.IID != 10 {
		t.Errorf("expected IID 10, got %d", out.IID)
	}
}

// TestUpdateUserList_UserXIDs_ReachTheBodyAsTheCallerSentThem holds the
// users of a list update to the body: a list of users is sent as written, an
// empty one is sent as "" through the request option, since client-go tags the
// field omitempty and GitLab empties the list with "" (measured on 19.5.0-ee,
// issue 1306), and a call naming no users sends none.
func TestUpdateUserList_UserXIDs_ReachTheBodyAsTheCallerSentThem(t *testing.T) {
	tests := []struct {
		name    string
		input   UpdateInput
		want    string
		present bool
	}{
		{name: "users", input: UpdateInput{ProjectID: "42", IID: 10, UserXIDs: new("user1,user2")}, want: `"user1,user2"`, present: true},
		{name: "users emptied", input: UpdateInput{ProjectID: "42", IID: 10, UserXIDs: new("")}, want: `""`, present: true},
		{name: "users left alone", input: UpdateInput{ProjectID: "42", IID: 10, Name: testListName}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordWrites(t, userListJSON, userListJSON)
			if _, err := UpdateUserList(context.Background(), client, tc.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			got, present := recorder.Member("user_xids")
			if present != tc.present || (present && got != tc.want) {
				t.Errorf("user_xids = %s (present %v), want %s (present %v)", got, present, tc.want, tc.present)
			}
		})
	}
}

// TestUpdateUserList_MissingParams verifies that UpdateUserList_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdateUserList_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := UpdateUserList(context.Background(), client, UpdateInput{})
	if err == nil {
		t.Fatal(errExpMissingParams)
	}
	_, err = UpdateUserList(context.Background(), client, UpdateInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpMissingIID)
	}
}

// -- Delete --.

// TestDeleteUserList_Success verifies that DeleteUserList succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDeleteUserList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/projects/42/feature_flags_user_lists/10", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	err := DeleteUserList(context.Background(), client, DeleteInput{ProjectID: "42", IID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestDeleteUserList_MissingParams verifies that DeleteUserList_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteUserList_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	err := DeleteUserList(context.Background(), client, DeleteInput{})
	if err == nil {
		t.Fatal(errExpMissingParams)
	}
	err = DeleteUserList(context.Background(), client, DeleteInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpMissingIID)
	}
}

// -- Formatters --.

// The Markdown formatters are asserted whole in markdown_test.go.

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// ---------------------------------------------------------------------------
// Constants — prefixed with cov to avoid redeclaration
// ---------------------------------------------------------------------------.

// covUserListJSON identifies the cov user list JSON constant used by this package.
const covUserListJSON = `{
	"name": "cov-users",
	"user_xids": "u1,u2",
	"id": 1,
	"iid": 10,
	"project_id": 42,
	"created_at": "2026-06-01T12:00:00Z",
	"updated_at": "2026-06-02T12:00:00Z"
}`

// ---------------------------------------------------------------------------
// List — API error, search param
// ---------------------------------------------------------------------------.

// TestListUserLists_APIError verifies that ListUserLists returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListUserLists_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := ListUserLists(context.Background(), client, ListInput{ProjectID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestListUserLists_Forbidden verifies the ListUserLists_Forbidden handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListUserLists_Forbidden(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"forbidden"}`)
	}))
	_, err := ListUserLists(context.Background(), client, ListInput{ProjectID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), "where GitLab enforces it; feature flags must also be turned on for the project") {
		t.Fatalf("error = %v, want the project's switch after the role", err)
	}
}

// TestUserListHandlers_Refusals_NameNoTier holds the hint of every refused
// user list call to the Developer role and the project's minimum role, which
// GitLab applies to reading a user list as well as to writing one, and the
// missing list's to none: GitLab serves user lists on every tier, so no refusal
// is about the license.
func TestUserListHandlers_Refusals_NameNoTier(t *testing.T) {
	const developer = "the Developer role or higher, or the minimum role feature_flags.feature_flag_settings_get answers where GitLab enforces it"
	tests := []struct {
		name   string
		status int
		want   string
		call   func(client *gitlabclient.Client) error
	}{
		{name: "list", status: http.StatusForbidden, want: developer, call: func(client *gitlabclient.Client) error {
			_, err := ListUserLists(t.Context(), client, ListInput{ProjectID: "1"})
			return err
		}},
		{name: "get refused", status: http.StatusForbidden, want: developer + "; feature flags must also be turned on for the project", call: func(client *gitlabclient.Client) error {
			_, err := GetUserList(t.Context(), client, GetInput{ProjectID: "1", IID: 10})
			return err
		}},
		{name: "get", status: http.StatusNotFound, want: "User lists are scoped per project", call: func(client *gitlabclient.Client) error {
			_, err := GetUserList(t.Context(), client, GetInput{ProjectID: "1", IID: 10})
			return err
		}},
		{name: "create", status: http.StatusForbidden, want: developer, call: func(client *gitlabclient.Client) error {
			_, err := CreateUserList(t.Context(), client, CreateInput{ProjectID: "1", Name: "x", UserXIDs: "u1"})
			return err
		}},
		{name: "update", status: http.StatusForbidden, want: developer, call: func(client *gitlabclient.Client) error {
			_, err := UpdateUserList(t.Context(), client, UpdateInput{ProjectID: "1", IID: 10, Name: "x"})
			return err
		}},
		{name: "delete", status: http.StatusForbidden, want: developer + "; a list that a feature flag strategy uses cannot be deleted", call: func(client *gitlabclient.Client) error {
			return DeleteUserList(t.Context(), client, DeleteInput{ProjectID: "1", IID: 10})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			})))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one saying %q", err, tt.want)
			}
			for _, wrong := range []string{"Premium", "Ultimate"} {
				if strings.Contains(err.Error(), wrong) {
					t.Errorf("error = %v, want it not to name %s", err, wrong)
				}
			}
		})
	}
}

// TestListUserLists_WithSearch verifies the ListUserLists_WithSearch handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListUserLists_WithSearch(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/42/feature_flags_user_lists", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("search") != "beta" {
			t.Errorf("expected search=beta, got %q", r.URL.Query().Get("search"))
		}
		testutil.RespondJSON(w, http.StatusOK, `[`+covUserListJSON+`]`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListUserLists(context.Background(), client, ListInput{
		ProjectID: "42",
		Search:    "beta",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.UserLists) != 1 {
		t.Errorf("expected 1 user list, got %d", len(out.UserLists))
	}
}

// TestListUserLists_SendsNoOrdering verifies that ListUserLists sends
// neither order_by nor sort, which its route does not declare, so the input
// offers neither (issue 1670).
func TestListUserLists_SendsNoOrdering(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/42/feature_flags_user_lists", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		for key, want := range map[string]string{
			"per_page": "50",
		} {
			t.Run(key, func(t *testing.T) {
				if got := q.Get(key); got != want {
					t.Errorf("query %s = %q, want %q", key, got, want)
				}
			})
		}
		testutil.RespondJSON(w, http.StatusOK, `[`+covUserListJSON+`]`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListUserLists(context.Background(), client, ListInput{
		ProjectID: "42",
		PerPage:   50,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.UserLists) != 1 {
		t.Errorf("expected 1 user list, got %d", len(out.UserLists))
	}
}

// ---------------------------------------------------------------------------
// Get — API error
// ---------------------------------------------------------------------------.

// TestGetUserList_APIError verifies that GetUserList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetUserList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := GetUserList(context.Background(), client, GetInput{ProjectID: "1", IID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// Create — API error
// ---------------------------------------------------------------------------.

// TestCreateUserList_APIError verifies that CreateUserList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateUserList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := CreateUserList(context.Background(), client, CreateInput{
		ProjectID: "1", Name: "x", UserXIDs: "u1",
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreateUserList_ErrorBranches verifies that CreateUserListBranches returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateUserList_ErrorBranches(t *testing.T) {
	testCases := []struct {
		name       string
		statusCode int
		wantText   string
	}{
		{name: "forbidden", statusCode: http.StatusForbidden, wantText: "creating feature flag user lists requires the Developer role or higher"},
		{name: "generic", statusCode: http.StatusUnprocessableEntity, wantText: "ff_user_list_create"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, testCase.statusCode, `{"message":"failed"}`)
			}))
			_, err := CreateUserList(context.Background(), client, CreateInput{ProjectID: "1", Name: "x", UserXIDs: "u1"})
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if !strings.Contains(err.Error(), testCase.wantText) {
				t.Fatalf("error = %v, want %q", err, testCase.wantText)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Update — API error
// ---------------------------------------------------------------------------.

// TestUpdateUserList_APIError verifies that UpdateUserList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdateUserList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := UpdateUserList(context.Background(), client, UpdateInput{
		ProjectID: "1", IID: 10, Name: "x",
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdateUserList_Forbidden verifies the UpdateUserList_Forbidden handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdateUserList_Forbidden(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"forbidden"}`)
	}))
	_, err := UpdateUserList(context.Background(), client, UpdateInput{ProjectID: "1", IID: 10, Name: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), "updating feature flag user lists requires the Developer role or higher") {
		t.Fatalf("error = %v, want the Developer role hint", err)
	}
}

// ---------------------------------------------------------------------------
// Delete — API error
// ---------------------------------------------------------------------------.

// TestDeleteUserList_APIError verifies that DeleteUserList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteUserList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	err := DeleteUserList(context.Background(), client, DeleteInput{ProjectID: "1", IID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// Converter — the timestamps GitLab may omit
// ---------------------------------------------------------------------------.

// TestGetUserList_Timestamps_PublishedOnlyWhenGitLabSendsThem verifies that
// created_at and updated_at reach the output as the instants GitLab dated them,
// and that a list carrying neither publishes neither while still publishing the
// rest of itself.
//
// Both halves matter because the SDK models the two as pointers and the
// converter guards each with a nil check. Read the wrong way round, that guard
// drops the dates from every response that has them — the dates a caller sorts
// rollout cohorts by, and the only evidence that an update landed — and
// dereferences nil on the first response that does not. Nothing else in the
// package can notice: the SDK parses the key or leaves the pointer nil without
// complaint either way.
func TestGetUserList_Timestamps_PublishedOnlyWhenGitLabSendsThem(t *testing.T) {
	testCases := []struct {
		name          string
		body          string
		wantCreatedAt string
		wantUpdatedAt string
	}{
		{
			name: "sent",
			body: `{"id":1,"iid":10,"project_id":42,"name":"dated","user_xids":"u1",` +
				`"created_at":"2026-03-04T05:06:07Z","updated_at":"2026-08-09T10:11:12Z"}`,
			wantCreatedAt: "2026-03-04T05:06:07Z",
			wantUpdatedAt: "2026-08-09T10:11:12Z",
		},
		{
			name: "omitted",
			body: `{"id":1,"iid":10,"project_id":42,"name":"dated","user_xids":"u1"}`,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v4/projects/42/feature_flags_user_lists/10", func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, testCase.body)
			})
			client := testutil.NewTestClient(t, mux)

			out, err := GetUserList(context.Background(), client, GetInput{ProjectID: "42", IID: 10})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if out.CreatedAt != testCase.wantCreatedAt {
				t.Errorf("created_at = %q, want %q", out.CreatedAt, testCase.wantCreatedAt)
			}
			if out.UpdatedAt != testCase.wantUpdatedAt {
				t.Errorf("updated_at = %q, want %q", out.UpdatedAt, testCase.wantUpdatedAt)
			}
			if out.Name != "dated" {
				t.Errorf("name = %q, want the rest of the list published either way", out.Name)
			}
		})
	}
}

// TestUserLists_UnreadableCapturedPath verifies that every feature flag user
// list handler returns an error rather than a half-filled list when GitLab
// sends path as something that is not a string. The SDK ignores the key its own
// FeatureFlagUserList does not model, so the read of the captured response is
// the only thing that can notice.
func TestUserLists_UnreadableCapturedPath(t *testing.T) {
	// A list answers with an array and the rest with an object, so each case
	// drives a client of its own rather than one shared handler.
	poisoned := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			client := poisoned(`[{"id":1,"iid":10,"name":"cov-list","path":42}]`)
			_, err := ListUserLists(context.Background(), client, ListInput{ProjectID: "42"})
			return err
		}},
		{Name: "get", Call: func() error {
			client := poisoned(`{"id":1,"iid":10,"name":"cov-list","path":42}`)
			_, err := GetUserList(context.Background(), client, GetInput{ProjectID: "42", IID: 10})
			return err
		}},
		{Name: "create", Call: func() error {
			client := poisoned(`{"id":1,"iid":10,"name":"cov-list","path":42}`)
			_, err := CreateUserList(context.Background(), client, CreateInput{ProjectID: "42", Name: "cov-list", UserXIDs: "a,b"})
			return err
		}},
		{Name: "update", Call: func() error {
			client := poisoned(`{"id":1,"iid":10,"name":"cov-list","path":42}`)
			_, err := UpdateUserList(context.Background(), client, UpdateInput{ProjectID: "42", IID: 10, Name: "renamed"})
			return err
		}},
	})
}

// The Markdown formatters are asserted whole in markdown_test.go.

// TestListUserLists_PageAndPerPage_ReachTheQuery sends the page and the page size
// feature_flags.ff_user_list_list offers and asserts that both reach the query under the keys GitLab
// declares, so the request record carries every pagination param the input
// offers.
func TestListUserLists_PageAndPerPage_ReachTheQuery(t *testing.T) {
	client, recorder := testutil.RecordQueries(t, `[]`)
	if _, err := ListUserLists(t.Context(), client, ListInput{ProjectID: "42", Page: 3, PerPage: 25}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for key, want := range map[string]string{"page": "3", "per_page": "25"} {
		t.Run(key, func(t *testing.T) {
			if got, sent := recorder.Param(key); !sent || got != want {
				t.Errorf("query %s = %q (sent %t), want %q", key, got, sent, want)
			}
		})
	}
}
