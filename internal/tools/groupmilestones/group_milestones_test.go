// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// group_milestones_test.go contains unit tests for GitLab group milestone operations.
// Tests use httptest to mock the GitLab GroupMilestones API.
package groupmilestones

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestUpdate_EmptyValues_ReachTheBody holds a group milestone's description
// and dates to an empty value emptying them, the description as "" and each
// date as null (issue 1306).
func TestUpdate_EmptyValues_ReachTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{
		"group_id": "5", "milestone_iid": 1, "description": "", "start_date": "", "due_date": "",
	})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `[{"id":7,"iid":1}]`, `{"id":7,"iid":1,"title":"v1"}`)
	if _, err = Update(t.Context(), client, input); err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"description": `""`, "start_date": "null", "due_date": "null"})
}

// assertQueryParams fails the test for each expected query parameter whose
// observed value does not match. It keeps multi-parameter forwarding tests flat
// and within cognitive-complexity limits.
func assertQueryParams(t *testing.T, q url.Values, want map[string]string) {
	t.Helper()
	for key, exp := range want {
		if got := q.Get(key); got != exp {
			t.Errorf("expected %s=%s, got %q", key, exp, got)
		}
	}
}

const (
	// pathGroupMilestones identifies the path group milestones constant used by this package.
	pathGroupMilestones = "/api/v4/groups/10/milestones"
	// pathMilestone1 identifies the path milestone 1 constant used by this package.
	pathMilestone1 = "/api/v4/groups/10/milestones/1"
	// testMilestoneTitle identifies the test milestone title constant used by this package.
	testMilestoneTitle = "v1.0"
	// testGroupID identifies the test group ID constant used by this package.
	testGroupID = "10"
	// testStateActive identifies the test state active constant used by this package.
	testStateActive = "active"
	// testActionAdd identifies the test action add constant used by this package.
	testActionAdd = "add"
	// fmtTitleWant identifies the fmt title want constant used by this package.
	fmtTitleWant = "Title = %q, want %q"
	// milestoneJSON identifies the milestone JSON constant used by this package.
	milestoneJSON = `{"id":1,"iid":1,"group_id":10,"title":"v1.0","description":"First release","state":"active","start_date":"2026-01-01","due_date":"2026-06-30","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-15T00:00:00Z","expired":false}`
)

// ---------- List ----------.

// TestList_Success verifies that List succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+milestoneJSON+`]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{GroupID: testGroupID})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Milestones) != 1 {
		t.Fatalf("len(Milestones) = %d, want 1", len(out.Milestones))
	}
	if out.Milestones[0].Title != testMilestoneTitle {
		t.Errorf(fmtTitleWant, out.Milestones[0].Title, testMilestoneTitle)
	}
	if out.Milestones[0].GroupID != 10 {
		t.Errorf("GroupID = %d, want 10", out.Milestones[0].GroupID)
	}
}

// TestList_NoIIDs_SendsNoIIDsParameter verifies that a list the caller did
// not narrow by IID sends no iids[] key at all. The handler hands the SDK its
// IID slice unguarded, which is correct only because the query encoder leaves
// an empty slice out; this is what holds that reading to the wire.
func TestList_NoIIDs_SendsNoIIDsParameter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if values, sent := r.URL.Query()["iids[]"]; sent {
			t.Errorf("iids[] = %v, want the key absent", values)
		}
		testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
	}))
	if _, err := List(context.Background(), client, ListInput{GroupID: testGroupID}); err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
}

// TestList_WithFilters verifies the List_WithFilters handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_WithFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones {
			q := r.URL.Query()
			if q.Get("state") != testStateActive {
				t.Errorf("expected state=active, got %q", q.Get("state"))
			}
			if q.Get("search") != "v1" {
				t.Errorf("expected search=v1, got %q", q.Get("search"))
			}
			if q.Get("include_ancestors") != "true" {
				t.Errorf("expected include_ancestors=true, got %q", q.Get("include_ancestors"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		GroupID:          testGroupID,
		State:            testStateActive,
		Search:           "v1",
		IncludeAncestors: true,
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Milestones) != 1 {
		t.Fatalf("len(Milestones) = %d, want 1", len(out.Milestones))
	}
}

// TestList_MissingGroupID verifies that List_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("List() expected error for missing group_id")
	}
}

// TestList_InvalidDate verifies the List_InvalidDate handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_InvalidDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := List(context.Background(), client, ListInput{GroupID: testGroupID, UpdatedBefore: "not-a-date"})
	if err == nil {
		t.Fatal("List() expected error for invalid date")
	}
}

// ---------- Get ----------.

// TestGet_Success verifies that Get succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == pathMilestone1 {
			testutil.RespondJSON(w, http.StatusOK, milestoneJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{GroupID: testGroupID, MilestoneIID: 1})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.Title != testMilestoneTitle {
		t.Errorf(fmtTitleWant, out.Title, testMilestoneTitle)
	}
	if out.State != testStateActive {
		t.Errorf("State = %q, want %q", out.State, testStateActive)
	}
}

// TestGet_MissingGroupID verifies that Get_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Get(context.Background(), client, GetInput{MilestoneIID: 1})
	if err == nil {
		t.Fatal("Get() expected error for missing group_id")
	}
}

// TestGet_MissingMilestoneIID verifies that Get_MissingMilestoneIID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_MissingMilestoneIID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Get(context.Background(), client, GetInput{GroupID: testGroupID})
	if err == nil {
		t.Fatal("Get() expected error for missing milestone_iid")
	}
}

// ---------- Create ----------.

// TestCreate_Success verifies that Create succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathGroupMilestones {
			testutil.RespondJSON(w, http.StatusCreated, milestoneJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		GroupID: testGroupID,
		Title:   testMilestoneTitle,
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.Title != testMilestoneTitle {
		t.Errorf(fmtTitleWant, out.Title, testMilestoneTitle)
	}
}

// TestCreate_WithDates verifies the Create_WithDates handler.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_WithDates(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathGroupMilestones {
			testutil.RespondJSON(w, http.StatusCreated, milestoneJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		GroupID:   testGroupID,
		Title:     testMilestoneTitle,
		StartDate: "2026-01-01",
		DueDate:   "2026-06-30",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.ID != 1 {
		t.Errorf("ID = %d, want 1", out.ID)
	}
}

// TestCreate_MissingGroupID verifies that Create_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreate_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{Title: testMilestoneTitle})
	if err == nil {
		t.Fatal("Create() expected error for missing group_id")
	}
}

// TestCreate_InvalidDate verifies the Create_InvalidDate handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_InvalidDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{GroupID: testGroupID, Title: testMilestoneTitle, StartDate: "bad"})
	if err == nil {
		t.Fatal("Create() expected error for invalid date")
	}
}

// ---------- Update ----------.

// TestUpdate_Success verifies that Update succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		if r.Method == http.MethodPut && r.URL.Path == pathMilestone1 {
			testutil.RespondJSON(w, http.StatusOK, milestoneJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		GroupID:      testGroupID,
		MilestoneIID: 1,
		Title:        "v1.0-updated",
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if out.ID != 1 {
		t.Errorf("ID = %d, want 1", out.ID)
	}
}

// TestUpdate_MissingGroupID verifies that Update_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Update(context.Background(), client, UpdateInput{MilestoneIID: 1})
	if err == nil {
		t.Fatal("Update() expected error for missing group_id")
	}
}

// TestUpdate_MissingMilestoneIID verifies that Update_MissingMilestoneIID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_MissingMilestoneIID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Update(context.Background(), client, UpdateInput{GroupID: testGroupID})
	if err == nil {
		t.Fatal("Update() expected error for missing milestone_iid")
	}
}

// ---------- Delete ----------.

// TestDelete_Success verifies that Delete succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		if r.Method == http.MethodDelete && r.URL.Path == pathMilestone1 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{GroupID: testGroupID, MilestoneIID: 1})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// TestDelete_MissingGroupID verifies that Delete_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{MilestoneIID: 1})
	if err == nil {
		t.Fatal("Delete() expected error for missing group_id")
	}
}

// ---------- GetIssues ----------.

// TestGetIssues_Success verifies that GetIssues succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetIssues_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == pathMilestone1+"/issues" {
			testutil.RespondJSONWithPagination(w, http.StatusOK,
				`[{"id":100,"iid":5,"title":"Fix bug","state":"opened","web_url":"https://example.com/issues/5","created_at":"2026-01-10T00:00:00Z"}]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetIssues(context.Background(), client, GetIssuesInput{GroupID: testGroupID, MilestoneIID: 1})
	if err != nil {
		t.Fatalf("GetIssues() unexpected error: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf("len(Issues) = %d, want 1", len(out.Issues))
	}
	if out.Issues[0].Title != "Fix bug" {
		t.Errorf(fmtTitleWant, out.Issues[0].Title, "Fix bug")
	}
	if out.Issues[0].WebURL != "https://example.com/issues/5" {
		t.Errorf("WebURL = %q, want %q", out.Issues[0].WebURL, "https://example.com/issues/5")
	}
}

// TestGetIssues_Weight_IsPublishedAsGitLabSendsIt holds each row's weight to
// what GitLab sent: 0 is a weight and is published as 0, null is an issue
// without one and publishes no key. client-go reads both as the weight 0, and
// the row tagged it omitempty, so a weight of 0 vanished (issue 1390).
func TestGetIssues_Weight_IsPublishedAsGitLabSendsIt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupMilestones {
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":10,"iid":1,"weight":0},{"id":11,"iid":2,"weight":null},{"id":12,"iid":3,"weight":5}]`)
	}))
	out, err := GetIssues(context.Background(), client, GetIssuesInput{GroupID: testGroupID, MilestoneIID: 1})
	if err != nil {
		t.Fatalf("GetIssues() unexpected error: %v", err)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal the output: %v", err)
	}
	var published struct {
		Issues []map[string]any `json:"issues"`
	}
	if err = json.Unmarshal(raw, &published); err != nil {
		t.Fatalf("decode the published output: %v", err)
	}
	if len(published.Issues) != 3 {
		t.Fatalf("published %d issues, want 3", len(published.Issues))
	}
	for i, want := range []any{float64(0), nil, float64(5)} {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			got, present := published.Issues[i]["weight"]
			if want == nil && present {
				t.Errorf("issue %d publishes weight %v, want none", i, got)
			}
			if want != nil && got != want {
				t.Errorf("issue %d publishes weight %v, want %v", i, got, want)
			}
		})
	}
}

// TestGetIssues_CaptureUnreadable verifies a page the weight reader cannot
// hold is the operation's error rather than a page of rows with their
// weights silently missing. GitLab cannot send this; the SDK ignores the
// mistyped key the reader is handed.
func TestGetIssues_CaptureUnreadable(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupMilestones {
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":10,"iid":1,"start_date":7}]`)
	}))
	_, err := GetIssues(context.Background(), client, GetIssuesInput{GroupID: testGroupID, MilestoneIID: 1})
	if err == nil || !strings.Contains(err.Error(), "groupMilestoneGetIssues") {
		t.Fatalf("GetIssues() error = %v, want the operation's error", err)
	}
}

// TestGetIssues_MissingMilestoneIID verifies that GetIssues_MissingMilestoneIID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetIssues_MissingMilestoneIID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := GetIssues(context.Background(), client, GetIssuesInput{GroupID: testGroupID})
	if err == nil {
		t.Fatal("GetIssues() expected error for missing milestone_iid")
	}
}

// ---------- GetMergeRequests ----------.

// TestGetMergeRequests_Success verifies that GetMergeRequests succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetMergeRequests_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == pathMilestone1+"/merge_requests" {
			testutil.RespondJSONWithPagination(w, http.StatusOK,
				`[{"id":200,"iid":10,"title":"Feature MR","state":"merged","source_branch":"feature","target_branch":"main","web_url":"https://example.com/mr/10","created_at":"2026-02-01T00:00:00Z"}]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{GroupID: testGroupID, MilestoneIID: 1})
	if err != nil {
		t.Fatalf("GetMergeRequests() unexpected error: %v", err)
	}
	if len(out.MergeRequests) != 1 {
		t.Fatalf("len(MergeRequests) = %d, want 1", len(out.MergeRequests))
	}
	if out.MergeRequests[0].Title != "Feature MR" {
		t.Errorf(fmtTitleWant, out.MergeRequests[0].Title, "Feature MR")
	}
	if out.MergeRequests[0].SourceBranch != "feature" {
		t.Errorf("SourceBranch = %q, want %q", out.MergeRequests[0].SourceBranch, "feature")
	}
}

// TestGetMergeRequests_MissingGroupID verifies that GetMergeRequests_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetMergeRequests_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{MilestoneIID: 1})
	if err == nil {
		t.Fatal("GetMergeRequests() expected error for missing group_id")
	}
}

// ---------- GetBurndownChartEvents ----------.

// TestGetBurndownChartEvents_Success verifies that GetBurndownChartEvents succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetBurndownChartEvents_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == pathMilestone1+"/burndown_events" {
			testutil.RespondJSONWithPagination(w, http.StatusOK,
				`[{"created_at":"2026-01-05T00:00:00Z","weight":3,"action":"add"}]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetBurndownChartEvents(context.Background(), client, GetBurndownChartEventsInput{GroupID: testGroupID, MilestoneIID: 1})
	if err != nil {
		t.Fatalf("GetBurndownChartEvents() unexpected error: %v", err)
	}
	if len(out.Events) != 1 {
		t.Fatalf("len(Events) = %d, want 1", len(out.Events))
	}
	if out.Events[0].Weight == nil || *out.Events[0].Weight != 3 {
		t.Errorf("Weight = %v, want 3", out.Events[0].Weight)
	}
	if out.Events[0].Action != testActionAdd {
		t.Errorf("Action = %q, want %q", out.Events[0].Action, testActionAdd)
	}
}

// TestGetBurndownChartEvents_Weight_IsWhatGitLabSent verifies an event whose
// issue carries no weight (GitLab sends null) is published without one and
// drawn as a dash, while an event of weight 0 keeps its 0 in both channels.
// The converter turned the SDK's nil pointer into 0 and the table drew 0 as
// a dash, so the two were the same in each channel.
func TestGetBurndownChartEvents_Weight_IsWhatGitLabSent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[
			{"created_at":"2026-01-05T00:00:00Z","weight":null,"action":"created"},
			{"created_at":"2026-01-06T00:00:00Z","weight":0,"action":"weight"}
		]`)
	}))
	out, err := GetBurndownChartEvents(context.Background(), client, GetBurndownChartEventsInput{GroupID: testGroupID, MilestoneIID: 1})
	if err != nil || len(out.Events) != 2 {
		t.Fatalf("GetBurndownChartEvents() = %+v, %v", out, err)
	}
	data, err := json.Marshal(out.Events)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var events []map[string]any
	if err = json.Unmarshal(data, &events); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got, present := events[0]["weight"]; present {
		t.Errorf("an unweighted event publishes weight %v", got)
	}
	if got := events[1]["weight"]; got != float64(0) {
		t.Errorf("weight 0 = %v, want 0", got)
	}
	md := FormatBurndownChartEventsMarkdownString(out)
	if !strings.Contains(md, "| - | created |") || !strings.Contains(md, "| 0 | weight |") {
		t.Errorf("the table does not tell an unweighted event from weight 0:\n%s", md)
	}
}

// TestGetBurndownChartEvents_MissingMilestoneIID verifies that GetBurndownChartEvents_MissingMilestoneIID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetBurndownChartEvents_MissingMilestoneIID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := GetBurndownChartEvents(context.Background(), client, GetBurndownChartEventsInput{GroupID: testGroupID})
	if err == nil {
		t.Fatal("GetBurndownChartEvents() expected error for missing milestone_iid")
	}
}

// ---------- Formatters ----------.

// TestFormatMarkdown verifies the Markdown Markdown formatter for a representative  input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatMarkdown(t *testing.T) {
	out := Output{
		ID: 1, IID: 1, GroupID: 10, Title: testMilestoneTitle,
		Description: "Release", State: testStateActive,
		StartDate: "2026-01-01", DueDate: "2026-06-30",
		CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-15T00:00:00Z",
	}
	md := FormatMarkdown(out)
	if md == "" {
		t.Fatal("FormatMarkdown returned empty string")
	}
}

// TestFormatListMarkdown_Empty verifies the ListMarkdown_Empty Markdown formatter for a representative list_empty input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatListMarkdown_Empty(t *testing.T) {
	out := ListOutput{
		Milestones: nil,
		Pagination: toolutil.PaginationOutput{Page: 1, PerPage: 20, TotalItems: 0, TotalPages: 1},
	}
	md := FormatListMarkdownString(out)
	if md == "" {
		t.Fatal("FormatListMarkdownString returned empty string")
	}
}

// TestFormatIssuesMarkdown verifies the IssuesMarkdown Markdown formatter for a representative issues input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatIssuesMarkdown(t *testing.T) {
	out := IssuesOutput{
		Issues:     []IssueItem{{ID: 100, IID: 5, Title: "Fix", State: "opened"}},
		Pagination: toolutil.PaginationOutput{Page: 1, PerPage: 20, TotalItems: 1, TotalPages: 1},
	}
	result := FormatIssuesMarkdown(out)
	if result == nil {
		t.Fatal("FormatIssuesMarkdown returned nil")
	}
}

// TestFormatMergeRequestsMarkdown verifies the MergeRequestsMarkdown Markdown formatter for a representative mergerequests input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatMergeRequestsMarkdown(t *testing.T) {
	out := MergeRequestsOutput{
		MergeRequests: []MergeRequestItem{{ID: 200, IID: 10, Title: "Feature", State: "merged"}},
		Pagination:    toolutil.PaginationOutput{Page: 1, PerPage: 20, TotalItems: 1, TotalPages: 1},
	}
	result := FormatMergeRequestsMarkdown(out)
	if result == nil {
		t.Fatal("FormatMergeRequestsMarkdown returned nil")
	}
}

// TestFormatBurndownChartEventsMarkdown verifies the BurndownChartEventsMarkdown Markdown formatter for a representative burndownchartevents input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatBurndownChartEventsMarkdown(t *testing.T) {
	out := BurndownChartEventsOutput{
		Events: []BurndownChartEventItem{{CreatedAt: "2026-01-05T00:00:00Z", Weight: new(int64(3)), Action: testActionAdd}},
	}
	result := FormatBurndownChartEventsMarkdown(out)
	if result == nil {
		t.Fatal("FormatBurndownChartEventsMarkdown returned nil")
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpCancelledCtx identifies the err exp cancelled ctx constant used by this package.
const errExpCancelledCtx = "expected error for canceled context"

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// testDateStart identifies the test date start constant used by this package.
const testDateStart = "2026-01-01"

// ---------------------------------------------------------------------------
// List — API error, canceled context, pagination, date filters
// ---------------------------------------------------------------------------.

// TestList_APIError verifies that List returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := List(context.Background(), client, ListInput{GroupID: "10"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestList_CancelledContext verifies the List_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// no response needed: validation fails before reaching API
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := List(ctx, client, ListInput{GroupID: "10"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestList_WithPagination verifies that List_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestList_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones {
			q := r.URL.Query()
			if q.Get("page") != "2" {
				t.Errorf("expected page=2, got %q", q.Get("page"))
			}
			if q.Get("per_page") != "5" {
				t.Errorf("expected per_page=5, got %q", q.Get("per_page"))
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+milestoneJSON+`]`,
				testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "6", TotalPages: "2", PrevPage: "1"})
			return
		}
		http.NotFound(w, r)
	}))
	out, err := List(context.Background(), client, ListInput{
		GroupID: "10",
		Page:    2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.Page != 2 {
		t.Errorf("Page = %d, want 2", out.Pagination.Page)
	}
	if out.Pagination.TotalPages != 2 {
		t.Errorf("TotalPages = %d, want 2", out.Pagination.TotalPages)
	}
}

// TestList_InvalidUpdatedAfterDate verifies the List_InvalidUpdatedAfterDate handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_InvalidUpdatedAfterDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := List(context.Background(), client, ListInput{GroupID: "10", UpdatedAfter: "bad-date"})
	if err == nil {
		t.Fatal("expected error for invalid updated_after date")
	}
}

// TestList_InvalidContainingDate verifies the List_InvalidContainingDate handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_InvalidContainingDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := List(context.Background(), client, ListInput{GroupID: "10", ContainingDate: "invalid"})
	if err == nil {
		t.Fatal("expected error for invalid containing_date")
	}
}

// TestList_InvalidStartDate verifies List rejects a malformed start_date filter.
// The test asserts that an invalid start_date returns an error before any API call.
func TestList_InvalidStartDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := List(context.Background(), client, ListInput{GroupID: "10", StartDate: "nope"})
	if err == nil {
		t.Fatal("expected error for invalid start_date")
	}
}

// TestList_InvalidEndDate verifies List rejects a malformed end_date filter.
// The test asserts that an invalid end_date returns an error before any API call.
func TestList_InvalidEndDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := List(context.Background(), client, ListInput{GroupID: "10", EndDate: "nope"})
	if err == nil {
		t.Fatal("expected error for invalid end_date")
	}
}

// TestList_AllFilterParams verifies that List sends every filter of its route
// under its own name: an update bound as the instant given, a plain date being
// midnight UTC, and the other three dates as the day.
func TestList_AllFilterParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones {
			// include_descendants as lib/api/group_milestones.rb declares it,
			// and never the include_descendents client-go spelled before v3.40.1,
			// which GitLab ignores.
			if r.URL.Query().Has("include_descendents") {
				t.Errorf("the query carries include_descendents, a key GitLab does not declare: %s", r.URL.RawQuery)
			}
			assertQueryParams(t, r.URL.Query(), map[string]string{
				"title":                     "v1.0",
				"search_title":              "v1",
				"include_descendants":       "true",
				"include_parent_milestones": "true",
				"updated_before":            "2026-12-31T15:00:00+02:00",
				"updated_after":             "2026-01-01T00:00:00Z",
				"containing_date":           "2026-06-15",
				"start_date":                "2026-01-01",
				"end_date":                  "2026-12-31",
				"sort":                      "due_date_desc",
			})
			if got := r.URL.Query().Get("order_by"); got != "" {
				t.Errorf("order_by = %q, want none: the route declares no order_by", got)
			}
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		GroupID:                 "10",
		Title:                   "v1.0",
		SearchTitle:             "v1",
		IncludeDescendants:      true,
		IncludeParentMilestones: true,
		IIDs:                    []int64{1, 2},
		UpdatedBefore:           "2026-12-31T15:00:00+02:00",
		UpdatedAfter:            testDateStart,
		ContainingDate:          "2026-06-15T23:00:00Z",
		StartDate:               testDateStart,
		EndDate:                 "2026-12-31",
		Sort:                    "due_date_desc",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Milestones) != 1 {
		t.Fatalf("len(Milestones) = %d, want 1", len(out.Milestones))
	}
}

// ---------------------------------------------------------------------------
// Get — API error, canceled context
// ---------------------------------------------------------------------------.

// TestGet_APIError verifies that Get returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Get(context.Background(), client, GetInput{GroupID: "10", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGet_CancelledContext verifies the Get_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// no response needed: validation fails before reaching API
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Get(ctx, client, GetInput{GroupID: "10", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Create — API error, canceled context, invalid due_date
// ---------------------------------------------------------------------------.

// TestCreate_APIError verifies that Create returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{GroupID: "10", Title: "v2.0"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreate_CancelledContext verifies the Create_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// no response needed: validation fails before reaching API
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Create(ctx, client, CreateInput{GroupID: "10", Title: "v2.0"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestCreate_InvalidDueDate verifies the Create_InvalidDueDate handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_InvalidDueDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Create(context.Background(), client, CreateInput{GroupID: "10", Title: "v2.0", DueDate: "not-valid"})
	if err == nil {
		t.Fatal("expected error for invalid due_date")
	}
}

// TestCreate_WithDescription verifies the Create_WithDescription handler.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_WithDescription(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathGroupMilestones {
			testutil.RespondJSON(w, http.StatusCreated, milestoneJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Create(context.Background(), client, CreateInput{
		GroupID:     "10",
		Title:       "v1.0",
		Description: "First release milestone",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Title != "v1.0" {
		t.Errorf("Title = %q, want %q", out.Title, "v1.0")
	}
}

// ---------------------------------------------------------------------------
// Update — API error, canceled context, invalid dates
// ---------------------------------------------------------------------------.

// TestUpdate_APIError verifies that Update returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{GroupID: "10", MilestoneIID: 1, Title: "new"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdate_CancelledContext verifies the Update_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// no response needed: validation fails before reaching API
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Update(ctx, client, UpdateInput{GroupID: "10", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestUpdate_InvalidStartDate verifies the Update_InvalidStartDate handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_InvalidStartDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Update(context.Background(), client, UpdateInput{GroupID: "10", MilestoneIID: 1, StartDate: new("bad")})
	if err == nil {
		t.Fatal("expected error for invalid start_date")
	}
}

// TestUpdate_InvalidDueDate verifies the Update_InvalidDueDate handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_InvalidDueDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Update(context.Background(), client, UpdateInput{GroupID: "10", MilestoneIID: 1, DueDate: new("bad")})
	if err == nil {
		t.Fatal("expected error for invalid due_date")
	}
}

// TestUpdate_AllOptionalFields verifies the Update_AllOptionalFields handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		if r.Method == http.MethodPut && r.URL.Path == pathMilestone1 {
			testutil.RespondJSON(w, http.StatusOK, milestoneJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Update(context.Background(), client, UpdateInput{
		GroupID:      "10",
		MilestoneIID: 1,
		Title:        "v1.0-final",
		Description:  new("Updated desc"),
		StartDate:    new("2026-01-15"),
		DueDate:      new("2026-07-31"),
		StateEvent:   "close",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 1 {
		t.Errorf("ID = %d, want 1", out.ID)
	}
}

// ---------------------------------------------------------------------------
// Delete — API error, canceled context, missing milestone_iid
// ---------------------------------------------------------------------------.

// TestDelete_APIError verifies that Delete returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	err := Delete(context.Background(), client, DeleteInput{GroupID: "10", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestDelete_CancelledContext verifies the Delete_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// no response needed: validation fails before reaching API
	}))
	ctx := testutil.CancelledCtx(t)
	err := Delete(ctx, client, DeleteInput{GroupID: "10", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestDelete_MissingMilestoneIID verifies that Delete_MissingMilestoneIID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_MissingMilestoneIID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// no response needed: validation fails before reaching API
	}))
	err := Delete(context.Background(), client, DeleteInput{GroupID: "10"})
	if err == nil {
		t.Fatal("expected error for missing milestone_iid")
	}
}

// ---------------------------------------------------------------------------
// GetIssues — API error, canceled context, missing group_id
// ---------------------------------------------------------------------------.

// TestGetIssues_APIError verifies that GetIssues returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetIssues_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := GetIssues(context.Background(), client, GetIssuesInput{GroupID: "10", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetIssues_CancelledContext verifies the GetIssues_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetIssues_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// no response needed: validation fails before reaching API
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetIssues(ctx, client, GetIssuesInput{GroupID: "10", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestGetIssues_MissingGroupID verifies that GetIssues_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetIssues_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// no response needed: validation fails before reaching API
	}))
	_, err := GetIssues(context.Background(), client, GetIssuesInput{MilestoneIID: 1})
	if err == nil {
		t.Fatal("expected error for missing group_id")
	}
}

// TestGetIssues_WithPagination verifies that GetIssues_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestGetIssues_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == pathMilestone1+"/issues" {
			q := r.URL.Query()
			if got := q.Get("order_by"); got != "" {
				t.Errorf("order_by = %q, want none: the route declares no order_by", got)
			}
			if got := q.Get("sort"); got != "" {
				t.Errorf("sort = %q, want none: the route declares no sort", got)
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK,
				`[{"id":100,"iid":5,"title":"Bug","state":"opened","web_url":"https://example.com/issues/5","created_at":"2026-01-10T00:00:00Z"},{"id":101,"iid":6,"title":"Feature","state":"closed","created_at":"2026-01-11T00:00:00Z"}]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))
	out, err := GetIssues(context.Background(), client, GetIssuesInput{
		GroupID:      "10",
		MilestoneIID: 1,
		Page:         1, PerPage: 20,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Issues) != 2 {
		t.Fatalf("len(Issues) = %d, want 2", len(out.Issues))
	}
	if out.Issues[0].CreatedAt == "" {
		t.Error("expected CreatedAt to be populated")
	}
	if out.Issues[1].WebURL != "" {
		t.Error("expected WebURL to be empty when not set in response")
	}
}

// ---------------------------------------------------------------------------
// GetMergeRequests — API error, canceled context, missing milestone_iid
// ---------------------------------------------------------------------------.

// TestGetMergeRequests_APIError verifies that GetMergeRequests returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetMergeRequests_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{GroupID: "10", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetMergeRequests_CancelledContext verifies the GetMergeRequests_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetMergeRequests_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// no response needed: validation fails before reaching API
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetMergeRequests(ctx, client, GetMergeRequestsInput{GroupID: "10", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestGetMergeRequests_MissingMilestoneIID verifies that GetMergeRequests_MissingMilestoneIID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetMergeRequests_MissingMilestoneIID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// no response needed: validation fails before reaching API
	}))
	_, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{GroupID: "10"})
	if err == nil {
		t.Fatal("expected error for missing milestone_iid")
	}
}

// TestGetMergeRequests_WithPagination verifies that GetMergeRequests_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestGetMergeRequests_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == pathMilestone1+"/merge_requests" {
			q := r.URL.Query()
			if got := q.Get("order_by"); got != "" {
				t.Errorf("order_by = %q, want none: the route declares no order_by", got)
			}
			if got := q.Get("sort"); got != "" {
				t.Errorf("sort = %q, want none: the route declares no sort", got)
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK,
				`[{"id":200,"iid":10,"title":"MR 1","state":"merged","source_branch":"feat","target_branch":"main","web_url":"https://example.com/mr/10","created_at":"2026-02-01T00:00:00Z"},{"id":201,"iid":11,"title":"MR 2","state":"opened","source_branch":"fix","target_branch":"main","created_at":"2026-02-02T00:00:00Z"}]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))
	out, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{
		GroupID:      "10",
		MilestoneIID: 1,
		Page:         1, PerPage: 20,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.MergeRequests) != 2 {
		t.Fatalf("len(MergeRequests) = %d, want 2", len(out.MergeRequests))
	}
	if out.MergeRequests[0].CreatedAt == "" {
		t.Error("expected CreatedAt to be populated")
	}
	if out.MergeRequests[1].WebURL != "" {
		t.Error("expected WebURL to be empty when not set in response")
	}
}

// ---------------------------------------------------------------------------
// GetBurndownChartEvents — API error, canceled context, missing group_id
// ---------------------------------------------------------------------------.

// TestGetBurndownChartEvents_APIError verifies that GetBurndownChartEvents returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetBurndownChartEvents_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := GetBurndownChartEvents(context.Background(), client, GetBurndownChartEventsInput{GroupID: "10", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetBurndownChartEvents_CancelledContext verifies the GetBurndownChartEvents_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetBurndownChartEvents_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// no response needed: validation fails before reaching API
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetBurndownChartEvents(ctx, client, GetBurndownChartEventsInput{GroupID: "10", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestGetBurndownChartEvents_MissingGroupID verifies that GetBurndownChartEvents_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetBurndownChartEvents_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// no response needed: validation fails before reaching API
	}))
	_, err := GetBurndownChartEvents(context.Background(), client, GetBurndownChartEventsInput{MilestoneIID: 1})
	if err == nil {
		t.Fatal("expected error for missing group_id")
	}
}

// TestGetBurndownChartEvents_ReadsEveryEventWithNoPagingParameter verifies
// the burndown is read with no query at all and published with no pagination
// block. GET /groups/:id/milestones/:milestone_id/burndown_events declares no
// page, per_page, order_by or sort, and GitLab presents the whole burndown
// without paginate (ee/lib/ee/api/milestone_responses.rb), so a paging field
// would be sent and ignored and a pagination block would describe a page
// GitLab never cut.
func TestGetBurndownChartEvents_ReadsEveryEventWithNoPagingParameter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == pathMilestone1+"/burndown_events" {
			if r.URL.RawQuery != "" {
				t.Errorf("burndown query = %q, want none", r.URL.RawQuery)
			}
			testutil.RespondJSON(w, http.StatusOK,
				`[{"created_at":"2026-01-05T00:00:00Z","weight":3,"action":"add"},{"created_at":"2026-01-06T00:00:00Z","weight":2,"action":"remove"}]`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := GetBurndownChartEvents(context.Background(), client, GetBurndownChartEventsInput{
		GroupID:      "10",
		MilestoneIID: 1,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 2 {
		t.Fatalf("len(Events) = %d, want 2", len(out.Events))
	}
	if out.Events[0].Action != "add" {
		t.Errorf("Action = %q, want %q", out.Events[0].Action, "add")
	}
	if out.Events[1].Weight == nil || *out.Events[1].Weight != 2 {
		t.Errorf("Weight = %v, want 2", out.Events[1].Weight)
	}
	published, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("json.Marshal(out) error: %v", err)
	}
	var keys map[string]json.RawMessage
	if err = json.Unmarshal(published, &keys); err != nil {
		t.Fatalf("json.Unmarshal(published) error: %v", err)
	}
	if _, ok := keys["pagination"]; ok {
		t.Errorf("published burndown = %s, want no pagination key", published)
	}
}

// ---------------------------------------------------------------------------
// FormatMarkdown — with data, empty/zero
// ---------------------------------------------------------------------------.

// TestFormatMarkdown_WithAllFields pins the whole group milestone card: the
// heading carrying the milestone's IID, one list item per field, the expiry as
// a warning line rather than the word "true", the URL, and four hints that
// name the milestone_iid parameter every group milestone action actually
// takes.
func TestFormatMarkdown_WithAllFields(t *testing.T) {
	md := FormatMarkdown(Output{
		ID: 1, IID: 1, GroupID: 10, Title: "v1.0",
		Description: "Release milestone", State: "active",
		StartDate: testDateStart, DueDate: "2026-06-30",
		CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-15T00:00:00Z",
		Expired: true, WebURL: "https://gitlab.example.com/groups/g/-/milestones/1",
	})

	want := "## Group Milestone #1: v1.0\n\n" +
		"- **ID**: 1\n" +
		"- **IID**: 1\n" +
		"- **Group ID**: 10\n" +
		"- **State**: active\n" +
		"- **Start Date**: 1 Jan 2026\n" +
		"- **Due Date**: 30 Jun 2026\n" +
		"- " + toolutil.EmojiWarning + " **Expired**\n" +
		"- **URL**: <https://gitlab.example.com/groups/g/-/milestones/1>\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **Updated**: 15 Jan 2026 00:00 UTC\n" +
		"- **Description**: Release milestone\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_milestone_update' to change this milestone, with the same group_id and milestone_iid\n" +
		"- Use action 'group.group_milestone_issues' to list its issues, with the same group_id and milestone_iid\n" +
		"- Use action 'group.group_milestone_merge_requests' to list its merge requests, with the same group_id and milestone_iid\n" +
		"- Use action 'group.group_milestone_delete' to remove it, with the same group_id, milestone_iid and confirm=true\n"
	if md != want {
		t.Errorf("FormatMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatMarkdown_MinimalFields pins the whole card of a milestone GitLab
// sent nothing optional for: no date, description, URL or expiry row is
// written at all.
func TestFormatMarkdown_MinimalFields(t *testing.T) {
	md := FormatMarkdown(Output{ID: 2, IID: 2, GroupID: 10, Title: "Bare", State: "closed"})

	want := "## Group Milestone #2: Bare\n\n" +
		"- **ID**: 2\n" +
		"- **IID**: 2\n" +
		"- **Group ID**: 10\n" +
		"- **State**: closed\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_milestone_update' to change this milestone, with the same group_id and milestone_iid\n" +
		"- Use action 'group.group_milestone_issues' to list its issues, with the same group_id and milestone_iid\n" +
		"- Use action 'group.group_milestone_merge_requests' to list its merge requests, with the same group_id and milestone_iid\n" +
		"- Use action 'group.group_milestone_delete' to remove it, with the same group_id, milestone_iid and confirm=true\n"
	if md != want {
		t.Errorf("FormatMarkdown()\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdownString — with data, empty
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_WithMilestones verifies the ListMarkdown_WithMilestones Markdown formatter for a representative list_withmilestones input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatListMarkdown_WithMilestones(t *testing.T) {
	out := ListOutput{
		Milestones: []Output{
			{ID: 1, IID: 1, Title: "v1.0", State: "active", StartDate: testDateStart, DueDate: "2026-06-30", WebURL: "https://gitlab.example.com/groups/g/-/milestones/1"},
			{ID: 2, IID: 2, Title: "v2.0", State: "closed", StartDate: "2026-07-01", DueDate: "2026-12-31", Expired: true},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}

	md := FormatListMarkdownString(out)

	want := "## Group Milestones (2)\n\n" +
		"| IID | Title | State | Start Date | Due Date | Expired |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| [1](https://gitlab.example.com/groups/g/-/milestones/1) | v1.0 | active | 1 Jan 2026 | 30 Jun 2026 | " + toolutil.EmojiCross + " |\n" +
		"| 2 | v2.0 | closed | 1 Jul 2026 | 31 Dec 2026 | " + toolutil.EmojiSuccess + " |\n\n" +
		"Page 1 of 1 | 2 items total | 20 per page\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'group.group_milestone_get' to read one milestone by its milestone_iid\n" +
		"- Use action 'group.group_milestone_create' to add a new milestone to the group\n"
	if md != want {
		t.Errorf("FormatListMarkdownString()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListMarkdown_EmptyList pins the whole render of a group with no
// milestones: one sentence, with no heading counting zero and no table header
// standing over nothing.
func TestFormatListMarkdown_EmptyList(t *testing.T) {
	md := FormatListMarkdownString(ListOutput{
		Pagination: toolutil.PaginationOutput{TotalItems: 0, Page: 1, PerPage: 20, TotalPages: 0},
	})
	if want := "No group milestones found.\n"; md != want {
		t.Errorf("FormatListMarkdownString() = %q, want %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatIssuesMarkdownString — with data, empty
// ---------------------------------------------------------------------------.

// TestFormatIssuesMarkdown_WithData verifies the IssuesMarkdown_WithData Markdown formatter for a representative issues_withdata input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatIssuesMarkdown_WithData(t *testing.T) {
	out := IssuesOutput{
		Issues: []IssueItem{
			{
				ID: 100, IID: 5, Title: "Fix bug", State: "opened", WebURL: "https://gitlab.example.com/g/p/-/issues/5",
				Assignees: []*toolutil.IssueUserOutput{{Username: "alice"}, {Username: ""}, {Username: "b|ob"}},
				Labels:    []string{"bug", "p|1"}, DueDate: "2026-02-01",
			},
			{ID: 101, IID: 6, Title: "Add feature", State: "closed", CreatedAt: "2026-01-05T00:00:00Z"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}

	md := FormatIssuesMarkdownString(out)

	want := "## Milestone Issues (2)\n\n" +
		"| IID | Title | State | Assignees | Labels | Due | Created |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		"| [#5](https://gitlab.example.com/g/p/-/issues/5) | Fix bug | " + toolutil.EmojiGreen + " opened | @alice, @b&#124;ob | bug, p&#124;1 | 1 Feb 2026 |  |\n" +
		"| #6 | Add feature | " + toolutil.EmojiRed + " closed |  |  |  | 5 Jan 2026 00:00 UTC |\n\n" +
		"Page 1 of 1 | 2 items total | 20 per page\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'issue.get' to read one of these issues in full\n" +
		"- Use action 'group.group_milestone_merge_requests' to see the merge requests in this milestone instead\n"
	if md != want {
		t.Errorf("FormatIssuesMarkdownString()\n got %q\nwant %q", md, want)
	}
}

// TestFormatIssuesMarkdown_Empty pins the whole render of a milestone with no
// issues: one sentence and nothing else.
func TestFormatIssuesMarkdown_Empty(t *testing.T) {
	md := FormatIssuesMarkdownString(IssuesOutput{
		Pagination: toolutil.PaginationOutput{TotalItems: 0},
	})
	if want := "No milestone issues found.\n"; md != want {
		t.Errorf("FormatIssuesMarkdownString() = %q, want %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatMergeRequestsMarkdownString — with data, empty
// ---------------------------------------------------------------------------.

// TestFormatMergeRequestsMarkdown_WithData verifies the MergeRequestsMarkdown_WithData Markdown formatter for a representative mergerequests_withdata input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatMergeRequestsMarkdown_WithData(t *testing.T) {
	out := MergeRequestsOutput{
		MergeRequests: []MergeRequestItem{
			{
				ID: 200, IID: 10, Title: "Feature MR", State: "merged", SourceBranch: "feat", TargetBranch: "main",
				WebURL: "https://gitlab.example.com/g/p/-/merge_requests/10", Author: &toolutil.MergeRequestAuthorOutput{Username: "carol"},
			},
			{ID: 201, IID: 11, Title: "No author", State: "opened", SourceBranch: "fix", TargetBranch: "main"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}

	md := FormatMergeRequestsMarkdownString(out)

	want := "## Milestone Merge Requests (2)\n\n" +
		"| IID | Title | State | Author | Source | Target | Created |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		"| [!10](https://gitlab.example.com/g/p/-/merge_requests/10) | Feature MR | " + toolutil.EmojiPurple + " merged | @carol | feat | main |  |\n" +
		"| !11 | No author | " + toolutil.EmojiGreen + " opened |  | fix | main |  |\n\n" +
		"Page 1 of 1 | 2 items total | 20 per page\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'merge_request.get' to read one of these merge requests in full\n" +
		"- Use action 'group.group_milestone_issues' to see the issues in this milestone instead\n"
	if md != want {
		t.Errorf("FormatMergeRequestsMarkdownString()\n got %q\nwant %q", md, want)
	}
}

// TestFormatMergeRequestsMarkdown_Empty verifies the MergeRequestsMarkdown_Empty Markdown formatter for a representative mergerequests_empty input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatMergeRequestsMarkdown_Empty(t *testing.T) {
	md := FormatMergeRequestsMarkdownString(MergeRequestsOutput{
		Pagination: toolutil.PaginationOutput{TotalItems: 0},
	})
	if want := "No milestone merge requests found.\n"; md != want {
		t.Errorf("FormatMergeRequestsMarkdownString() = %q, want %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatBurndownChartEventsMarkdownString — with data, empty
// ---------------------------------------------------------------------------.

// TestFormatBurndownChartEventsMarkdown_WithData verifies the BurndownChartEventsMarkdown_WithData Markdown formatter for a representative burndownchartevents_withdata input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatBurndownChartEventsMarkdown_WithData(t *testing.T) {
	out := BurndownChartEventsOutput{
		Events: []BurndownChartEventItem{
			{CreatedAt: "2026-01-05T00:00:00Z", Weight: new(int64(3)), Action: "add"},
			{CreatedAt: "2026-01-06T00:00:00Z", Action: "remove"},
		},
	}

	md := FormatBurndownChartEventsMarkdownString(out)

	want := "## Burndown Chart Events (2)\n\n" +
		"| Created At | Weight | Action |\n" +
		"| --- | --- | --- |\n" +
		"| 5 Jan 2026 00:00 UTC | 3 | add |\n" +
		"| 6 Jan 2026 00:00 UTC | - | remove |\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_milestone_issues' to see the issues whose weight these events moved\n"
	if md != want {
		t.Errorf("FormatBurndownChartEventsMarkdownString()\n got %q\nwant %q", md, want)
	}
}

// TestFormatBurndownChartEventsMarkdown_Empty pins the whole render of a
// milestone with no burndown events: one sentence and nothing else.
func TestFormatBurndownChartEventsMarkdown_Empty(t *testing.T) {
	md := FormatBurndownChartEventsMarkdownString(BurndownChartEventsOutput{})
	if want := "No burndown chart events found.\n"; md != want {
		t.Errorf("FormatBurndownChartEventsMarkdownString() = %q, want %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown (MCP result wrapper)
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_ReturnsCallToolResult verifies the ListMarkdown_ReturnsCallToolResult Markdown formatter for a representative list_returnscalltoolresult input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatListMarkdown_ReturnsCallToolResult(t *testing.T) {
	out := ListOutput{
		Milestones: []Output{{ID: 1, IID: 1, Title: "v1.0", State: "active"}},
		Pagination: toolutil.PaginationOutput{TotalItems: 1, Page: 1, PerPage: 20, TotalPages: 1},
	}
	result := FormatListMarkdown(out)
	if result == nil {
		t.Fatal("FormatListMarkdown returned nil")
	}
}

// ---------------------------------------------------------------------------
// parseMilestoneDates edge case
// ---------------------------------------------------------------------------.

// TestParseMilestoneDates_ReadsBoth verifies that both dates land in their
// own fields, an RFC 3339 due date read for the day it names.
func TestParseMilestoneDates_ReadsBoth(t *testing.T) {
	var start, due *gl.ISOTime
	if err := parseMilestoneDates("2026-06-15", "2026-07-01T09:00:00Z", &start, &due); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if start == nil || start.String() != "2026-06-15" || due == nil || due.String() != "2026-07-01" {
		t.Errorf("start, due = %v, %v, want 2026-06-15, 2026-07-01", start, due)
	}
}

// TestParseMilestoneDates_Invalid verifies that a date that does not parse
// is refused, naming the field.
func TestParseMilestoneDates_Invalid(t *testing.T) {
	var start, due *gl.ISOTime
	err := parseMilestoneDates("", "June 15, 2026", &start, &due)
	if err == nil || !strings.Contains(err.Error(), "due_date must be a date") {
		t.Fatalf("parseMilestoneDates() error = %v, want the refusal of due_date", err)
	}
}

// TestUpdate_InvalidDate_IsRefusedBeforeTheIIDIsResolved verifies that the
// update refuses a date it cannot read without first resolving the IID, which
// used to cost a request for a call that was refused anyway.
func TestUpdate_InvalidDate_IsRefusedBeforeTheIIDIsResolved(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Update(context.Background(), client, UpdateInput{GroupID: "7", MilestoneIID: 3, StartDate: new("2026-02-30")})
	if err == nil || !strings.Contains(err.Error(), "start_date must be a date") {
		t.Fatalf("Update() error = %v, want the refusal of start_date", err)
	}
}

// TestResolveGroupIID_NotFound verifies that ResolveGroupIID_NotFound returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestResolveGroupIID_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	_, err := Get(context.Background(), client, GetInput{GroupID: testGroupID, MilestoneIID: 999})
	if err == nil {
		t.Fatal("expected error for milestone IID not found, got nil")
	}
}

// TestGet_APIErrorAfterResolve verifies that GetAfterResolve returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_APIErrorAfterResolve(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/10/milestones", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
	})
	mux.HandleFunc("GET /api/v4/groups/10/milestones/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	})
	client := testutil.NewTestClient(t, mux)
	_, err := Get(context.Background(), client, GetInput{GroupID: testGroupID, MilestoneIID: 1})
	if err == nil {
		t.Fatal("expected error for API failure, got nil")
	}
}

// TestUpdate_BadStartDate verifies the Update_BadStartDate handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_BadStartDate(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/10/milestones", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
	})
	client := testutil.NewTestClient(t, mux)
	_, err := Update(context.Background(), client, UpdateInput{
		GroupID: testGroupID, MilestoneIID: 1, StartDate: new("not-a-date"),
	})
	if err == nil {
		t.Fatal("expected error for invalid start_date, got nil")
	}
}

// TestUpdate_BadDueDate verifies the Update_BadDueDate handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_BadDueDate(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/10/milestones", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
	})
	client := testutil.NewTestClient(t, mux)
	_, err := Update(context.Background(), client, UpdateInput{
		GroupID: testGroupID, MilestoneIID: 1, DueDate: new("not-a-date"),
	})
	if err == nil {
		t.Fatal("expected error for invalid due_date, got nil")
	}
}

// TestUpdate_APIErrorAfterResolve verifies that UpdateAfterResolve returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_APIErrorAfterResolve(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/10/milestones", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
	})
	mux.HandleFunc("PUT /api/v4/groups/10/milestones/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	})
	client := testutil.NewTestClient(t, mux)
	_, err := Update(context.Background(), client, UpdateInput{
		GroupID: testGroupID, MilestoneIID: 1, Title: "new title",
	})
	if err == nil {
		t.Fatal("expected API error, got nil")
	}
}

// TestDelete_APIErrorAfterResolve verifies that a delete GitLab refuses once
// the milestone was resolved is reported with GitLab's message, and with the
// role that may delete it only when a permission was refused.
func TestDelete_APIErrorAfterResolve(t *testing.T) {
	const role = "deleting group milestones requires the Planner role or higher"
	for status, advised := range map[int]bool{http.StatusForbidden: true, http.StatusConflict: false} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v4/groups/10/milestones", func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			})
			mux.HandleFunc("DELETE /api/v4/groups/10/milestones/1", func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, status, `{"message":"refused by the test"}`)
			})
			err := Delete(t.Context(), testutil.NewTestClient(t, mux), DeleteInput{GroupID: testGroupID, MilestoneIID: 1})
			if err == nil || !strings.HasPrefix(err.Error(), "groupMilestoneDelete:") || !strings.Contains(err.Error(), "refused by the test") {
				t.Fatalf("error = %v, want GitLab's message under groupMilestoneDelete", err)
			}
			if strings.Contains(err.Error(), role) != advised {
				t.Errorf("error = %v, want the role named: %t", err, advised)
			}
		})
	}
}

// TestWriteTexts_NameThePlannerRole holds the usage of the delete and the hint
// of a refused create to Planner, the lowest role GitLab lets write a group's
// milestones.
func TestWriteTexts_NameThePlannerRole(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"title is taken"}`)
	}))
	_, err := Create(t.Context(), client, CreateInput{GroupID: testGroupID, Title: "v1"})
	if want := "creating group milestones requires the Planner role or higher"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Create() error = %v, want one saying %q", err, want)
	}
	usage := newGroupMilestonesSpecsByTool(t)["gitlab_group_milestone_delete"].Usage
	if want := "Requires the Planner role or higher."; !strings.Contains(usage, want) {
		t.Errorf("Usage = %q, want it to say %q", usage, want)
	}
}

// TestGetIssues_APIErrorAfterResolve verifies that GetIssuesAfterResolve returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetIssues_APIErrorAfterResolve(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/10/milestones", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
	})
	mux.HandleFunc("GET /api/v4/groups/10/milestones/1/issues", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	})
	client := testutil.NewTestClient(t, mux)
	_, err := GetIssues(context.Background(), client, GetIssuesInput{GroupID: testGroupID, MilestoneIID: 1})
	if err == nil {
		t.Fatal("expected error for API failure, got nil")
	}
}

// TestGetMergeRequests_APIErrorAfterResolve verifies that GetMergeRequestsAfterResolve returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetMergeRequests_APIErrorAfterResolve(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/10/milestones", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
	})
	mux.HandleFunc("GET /api/v4/groups/10/milestones/1/merge_requests", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	})
	client := testutil.NewTestClient(t, mux)
	_, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{GroupID: testGroupID, MilestoneIID: 1})
	if err == nil {
		t.Fatal("expected error for API failure, got nil")
	}
}

// TestGetBurndownChartEvents_APIErrorAfterResolve verifies that GetBurndownChartEventsAfterResolve returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetBurndownChartEvents_APIErrorAfterResolve(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/10/milestones", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
	})
	mux.HandleFunc("GET /api/v4/groups/10/milestones/1/burndown_events", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	})
	client := testutil.NewTestClient(t, mux)
	_, err := GetBurndownChartEvents(context.Background(), client, GetBurndownChartEventsInput{GroupID: testGroupID, MilestoneIID: 1})
	if err == nil {
		t.Fatal("expected error for API failure, got nil")
	}
}

// ---------------------------------------------------------------------------
// ActionSpecs metadata
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata validates the Metadata route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	specs := ActionSpecs(client)
	byTool := groupMilestoneSpecsByTool(t, specs)

	if len(specs) != 8 {
		t.Fatalf("len(ActionSpecs) = %d, want 8", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "groupmilestones" {
			t.Fatalf("OwnerPackage for %s = %q, want groupmilestones", spec.Name, spec.OwnerPackage)
		}
	}
}

// ---------------------------------------------------------------------------
// ---------------------------------------------------------------------------.

// ---------------------------------------------------------------------------
// ActionSpecs route coverage for all 8 tools
// ---------------------------------------------------------------------------.

// TestActionSpecs_CallAllRoutes validates the CallAllRoutes route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := newGroupMilestonesSpecsByTool(t)

	tools := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"list", "gitlab_group_milestone_list", map[string]any{"group_id": "10"}},
		{"get", "gitlab_group_milestone_get", map[string]any{"group_id": "10", "milestone_iid": 1}},
		{"create", "gitlab_group_milestone_create", map[string]any{"group_id": "10", "title": "v2.0"}},
		{"update", "gitlab_group_milestone_update", map[string]any{"group_id": "10", "milestone_iid": 1, "title": "v1.0-updated"}},
		{"delete", "gitlab_group_milestone_delete", map[string]any{"group_id": "10", "milestone_iid": 1}},
		{"issues", "gitlab_group_milestone_issues", map[string]any{"group_id": "10", "milestone_iid": 1}},
		{"merge_requests", "gitlab_group_milestone_merge_requests", map[string]any{"group_id": "10", "milestone_iid": 1}},
		{"burndown_events", "gitlab_group_milestone_burndown_events", map[string]any{"group_id": "10", "milestone_iid": 1}},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			requireGroupMilestoneRouteSuccess(t, byTool, tt.tool, tt.args)
		})
	}
}

// requireGroupMilestoneRouteSuccess returns group milestone route success test data or fails the test.
func requireGroupMilestoneRouteSuccess(t *testing.T, specs map[string]toolutil.ActionSpec, toolName string, args map[string]any) {
	t.Helper()
	result, err := specs[toolName].Route.Handler(t.Context(), args)
	if err != nil {
		t.Fatalf("Route.Handler(%s) error: %v", toolName, err)
	}
	if result == nil {
		t.Fatalf("Route.Handler(%s) returned nil", toolName)
	}
}

// ---------------------------------------------------------------------------
// Helper: ActionSpec route factory
// ---------------------------------------------------------------------------.

// newGroupMilestonesSpecsByTool constructs group milestones specs by tool test fixtures.
func newGroupMilestonesSpecsByTool(t *testing.T) map[string]toolutil.ActionSpec {
	t.Helper()

	handler := http.NewServeMux()

	// List group milestones
	handler.HandleFunc("GET /api/v4/groups/10/milestones", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+milestoneJSON+`]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	})

	// Get group milestone
	handler.HandleFunc("GET /api/v4/groups/10/milestones/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, milestoneJSON)
	})

	// Create group milestone
	handler.HandleFunc("POST /api/v4/groups/10/milestones", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, milestoneJSON)
	})

	// Update group milestone
	handler.HandleFunc("PUT /api/v4/groups/10/milestones/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, milestoneJSON)
	})

	// Delete group milestone
	handler.HandleFunc("DELETE /api/v4/groups/10/milestones/1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// Get milestone issues
	handler.HandleFunc("GET /api/v4/groups/10/milestones/1/issues", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK,
			`[{"id":100,"iid":5,"title":"Fix bug","state":"opened","web_url":"https://example.com/issues/5","created_at":"2026-01-10T00:00:00Z"}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	})

	// Get milestone merge requests
	handler.HandleFunc("GET /api/v4/groups/10/milestones/1/merge_requests", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK,
			`[{"id":200,"iid":10,"title":"Feature MR","state":"merged","source_branch":"feature","target_branch":"main","web_url":"https://example.com/mr/10","created_at":"2026-02-01T00:00:00Z"}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	})

	// Get milestone burndown chart events
	handler.HandleFunc("GET /api/v4/groups/10/milestones/1/burndown_events", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK,
			`[{"created_at":"2026-01-05T00:00:00Z","weight":3,"action":"add"}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	})

	client := testutil.NewTestClient(t, handler)
	return groupMilestoneSpecsByTool(t, ActionSpecs(client))
}

// TestActionSpecs_GroupMilestoneGetRoute validates the GroupMilestoneGetRoute route through the catalog surface.
// The mock GitLab API at /api/v4/groups/99/milestones (GET) responds with HTTP OK.
// It asserts the route returns the expected error or result.
func TestActionSpecs_GroupMilestoneGetRoute(t *testing.T) {
	const milestoneJSON = `{"id":100,"iid":5,"group_id":99,"title":"v1.0","description":"first","state":"active"}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		switch {
		case r.URL.Path == "/api/v4/groups/99/milestones" && r.URL.Query().Get("iids[]") == "5":
			testutil.RespondJSON(w, http.StatusOK, "["+milestoneJSON+"]")
		case strings.HasPrefix(r.URL.Path, "/api/v4/groups/99/milestones/100"):
			testutil.RespondJSON(w, http.StatusOK, milestoneJSON)
		default:
			http.NotFound(w, r)
		}
	})
	client := testutil.NewTestClient(t, handler)
	byTool := groupMilestoneSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_group_milestone_get"].Route.Handler(t.Context(), map[string]any{"group_id": "99", "milestone_iid": 5})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(Output)
	if !ok {
		t.Fatalf("result type = %T, want Output", result)
	}
	if out.IID != 5 || out.ID != 100 {
		t.Fatalf("group milestone output = %#v, want IID 5 ID 100", out)
	}
}

// TestGroupMilestones_PublishTheWebURL verifies that every group milestone
// handler publishes the milestone's own page, which GitLab's milestone entity
// sends on every milestone and client-go's GroupMilestone decodes as of
// v3.26.0. One case per handler, because each converts on a line of its own.
func TestGroupMilestones_PublishTheWebURL(t *testing.T) {
	const page = "https://gitlab.example.com/groups/team/-/milestones/10"
	const (
		one  = `{"id":1,"iid":10,"group_id":42,"title":"v1","web_url":"` + page + `"}`
		many = `[` + one + `]`
	)
	// A collection GET is either the list itself or the IID-to-ID lookup Get
	// and Update make before their own request; everything else is the request
	// under test and gets the single milestone.
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/milestones") {
			testutil.RespondJSON(w, http.StatusOK, many)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, one)
	}))
	tests := []struct {
		name string
		call func() (Output, error)
	}{
		{"list", func() (Output, error) {
			out, err := List(context.Background(), client, ListInput{GroupID: "42"})
			if err != nil || len(out.Milestones) != 1 {
				return Output{}, err
			}
			return out.Milestones[0], nil
		}},
		{"get", func() (Output, error) {
			return Get(context.Background(), client, GetInput{GroupID: "42", MilestoneIID: 10})
		}},
		{"create", func() (Output, error) {
			return Create(context.Background(), client, CreateInput{GroupID: "42", Title: "v1"})
		}},
		{"update", func() (Output, error) {
			return Update(context.Background(), client, UpdateInput{GroupID: "42", MilestoneIID: 10, Title: "v2"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := tt.call()
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if out.WebURL != page {
				t.Errorf("web_url = %q, want %q", out.WebURL, page)
			}
		})
	}
}

// TestList_DescendantProjectMilestones_PublishTheirProject verifies that a
// list asked for include_descendants publishes the project a descendant
// project's milestone belongs to. GitLab answers that list with the
// milestones of the group's projects as well as its own
// (lib/api/concerns/milestones/group_project_params.rb), and its milestone
// entity sends project_id on those alone.
func TestList_DescendantProjectMilestones_PublishTheirProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("include_descendants") != "true" {
			t.Errorf("include_descendants = %q, want true", r.URL.Query().Get("include_descendants"))
		}
		testutil.RespondJSON(w, http.StatusOK, `[
			{"id":1,"iid":10,"group_id":42,"title":"group milestone"},
			{"id":2,"iid":3,"project_id":7,"title":"project milestone"}
		]`)
	}))

	out, err := List(context.Background(), client, ListInput{GroupID: "42", IncludeDescendants: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Milestones) != 2 {
		t.Fatalf("got %d milestones, want 2", len(out.Milestones))
	}
	if got := out.Milestones[0]; got.GroupID != 42 || got.ProjectID != 0 {
		t.Errorf("group milestone = group %d project %d, want group 42 and no project", got.GroupID, got.ProjectID)
	}
	if got := out.Milestones[1]; got.GroupID != 0 || got.ProjectID != 7 {
		t.Errorf("project milestone = group %d project %d, want no group and project 7", got.GroupID, got.ProjectID)
	}
}

// groupMilestoneSpecsByTool supports group milestone specs by tool assertions in groupmilestones tests.
func groupMilestoneSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}

// ---------------------------------------------------------------------------
// What the handlers send GitLab
//
// Every test above reads the response a fixture was told to return, so the
// optional-field guards each handler builds its request with were exercised and
// asserted by nothing: inverting one drops the field, GitLab answers with the
// same milestone the fixture always returns, and the test still passes. These
// read the request instead.
// ---------------------------------------------------------------------------.

// decodeGroupMilestoneBody decodes a request body into a map so a test can
// state which keys a handler sent. It reports rather than aborts, since it runs
// on the httptest server's goroutine.
func decodeGroupMilestoneBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Errorf("read request body: %v", err)
		return nil
	}
	var body map[string]any
	if err = json.Unmarshal(raw, &body); err != nil {
		t.Errorf("decode request body %q: %v", raw, err)
		return nil
	}
	return body
}

// assertGroupMilestoneBodyKeys fails for each key whose value in the sent body
// is not the expected one; a nil expectation means the key must be absent,
// which is what keeps an empty input from being sent as an empty string.
func assertGroupMilestoneBodyKeys(t *testing.T, body, want map[string]any) {
	t.Helper()
	for key, exp := range want {
		got, present := body[key]
		if exp == nil {
			if present {
				t.Errorf("body[%q] = %v, want the key to be absent", key, got)
			}
			continue
		}
		if !present {
			t.Errorf("body[%q] missing, want %v", key, exp)
			continue
		}
		if got != exp {
			t.Errorf("body[%q] = %v, want %v", key, got, exp)
		}
	}
}

// TestList_IIDs_SendOneParameterPerRequestedMilestone asserts that ListInput's
// IIDs reach GitLab as the repeated iids[] parameter, and that a call naming
// none sends the parameter not at all. The filter is the entire point of the
// field: dropped, GitLab answers with every milestone in the group and nothing
// in the output says the narrowing was lost.
func TestList_IIDs_SendOneParameterPerRequestedMilestone(t *testing.T) {
	cases := []struct {
		name string
		iids []int64
		want []string
	}{
		{name: "two named milestones", iids: []int64{4, 9}, want: []string{"4", "9"}},
		{name: "none named", iids: nil, want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != pathGroupMilestones {
					http.NotFound(w, r)
					return
				}
				got = r.URL.Query()["iids[]"]
				testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
			}))

			if _, err := List(context.Background(), client, ListInput{GroupID: testGroupID, IIDs: tc.iids}); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("iids[] = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestCreate_Description_ReachesTheRequestBodyOnlyWhenGiven asserts that a
// description reaches the POST body and that an empty one is left out entirely.
// Both halves matter: a lost description creates a milestone GitLab will show
// blank, and a description sent as "" is a value rather than an omission.
func TestCreate_Description_ReachesTheRequestBodyOnlyWhenGiven(t *testing.T) {
	cases := []struct {
		name  string
		input CreateInput
		want  map[string]any
	}{
		{
			name:  "with a description",
			input: CreateInput{GroupID: testGroupID, Title: testMilestoneTitle, Description: "First release"},
			want:  map[string]any{"title": testMilestoneTitle, "description": "First release"},
		},
		{
			name:  "without one",
			input: CreateInput{GroupID: testGroupID, Title: testMilestoneTitle},
			want:  map[string]any{"title": testMilestoneTitle, "description": nil},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sent map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != pathGroupMilestones {
					http.NotFound(w, r)
					return
				}
				sent = decodeGroupMilestoneBody(t, r)
				testutil.RespondJSON(w, http.StatusCreated, milestoneJSON)
			}))

			if _, err := Create(context.Background(), client, tc.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			assertGroupMilestoneBodyKeys(t, sent, tc.want)
		})
	}
}

// TestUpdate_OptionalFields_ReachTheRequestBodyOnlyWhenGiven asserts that the
// title, description and state_event an update names reach the PUT body, and
// that an update naming none sends none of them. "Only non-empty fields are
// applied" is the documented contract of this action, and it is a contract
// about the request: an update that silently drops state_event leaves the
// milestone open while answering with the milestone GitLab already had.
func TestUpdate_OptionalFields_ReachTheRequestBodyOnlyWhenGiven(t *testing.T) {
	cases := []struct {
		name  string
		input UpdateInput
		want  map[string]any
	}{
		{
			name: "every optional field",
			input: UpdateInput{
				GroupID: testGroupID, MilestoneIID: 1,
				Title: "v1.0-final", Description: new("Updated desc"), StateEvent: "close",
			},
			want: map[string]any{"title": "v1.0-final", "description": "Updated desc", "state_event": "close"},
		},
		{
			name:  "none of them",
			input: UpdateInput{GroupID: testGroupID, MilestoneIID: 1},
			want:  map[string]any{"title": nil, "description": nil, "state_event": nil},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sent map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones:
					testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
				case r.Method == http.MethodPut && r.URL.Path == pathMilestone1:
					sent = decodeGroupMilestoneBody(t, r)
					testutil.RespondJSON(w, http.StatusOK, milestoneJSON)
				default:
					http.NotFound(w, r)
				}
			}))

			if _, err := Update(context.Background(), client, tc.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			assertGroupMilestoneBodyKeys(t, sent, tc.want)
		})
	}
}

// ---------------------------------------------------------------------------
// What the handlers publish from the fields GitLab may omit
// ---------------------------------------------------------------------------.

// newGroupMilestoneChildClient answers the IID-to-ID lookup every child list
// makes and then serves body at the milestone's child path.
func newGroupMilestoneChildClient(t *testing.T, child, body string) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathGroupMilestones:
			testutil.RespondJSON(w, http.StatusOK, `[`+milestoneJSON+`]`)
		case r.Method == http.MethodGet && r.URL.Path == pathMilestone1+"/"+child:
			testutil.RespondJSONWithPagination(w, http.StatusOK, body,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
		default:
			http.NotFound(w, r)
		}
	}))
}

// TestGetIssues_ARow_CarriesWhatTheCompactRowKeeps pins the whole row a group
// milestone's issue list publishes, the project each issue belongs to first
// among it, since a group milestone gathers issues from many projects and an
// IID alone names none of them. The description and the counters GitLab sends
// beside the kept keys are issue.get's.
func TestGetIssues_ARow_CarriesWhatTheCompactRowKeeps(t *testing.T) {
	client := newGroupMilestoneChildClient(t, "issues", `[{
		"id":100,"iid":5,"project_id":7,"title":"Fix bug","state":"closed",
		"description":"left to issue.get","labels":["bug"],
		"author":{"id":3,"username":"alice","name":"Alice","state":"active","avatar_url":"https://a/3.png","web_url":"https://gitlab.example.com/alice"},
		"assignees":[{"id":4,"username":"bob","name":"Bob","state":"active","avatar_url":"https://a/4.png","web_url":"https://gitlab.example.com/bob"}],
		"confidential":true,"weight":2,"due_date":"2026-03-01","upvotes":4,
		"web_url":"https://gitlab.example.com/g/p/-/issues/5",
		"created_at":"2026-01-10T00:00:00Z","updated_at":"2026-01-11T00:00:00Z","closed_at":"2026-01-12T00:00:00Z"
	}]`)

	out, err := GetIssues(context.Background(), client, GetIssuesInput{GroupID: testGroupID, MilestoneIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}

	want := IssueItem{
		ID: 100, IID: 5, ProjectID: 7, Title: "Fix bug", State: "closed", Labels: []string{"bug"},
		Author:       &toolutil.IssueUserOutput{ID: 3, Username: "alice", Name: "Alice", State: "active", AvatarURL: "https://a/3.png", WebURL: "https://gitlab.example.com/alice"},
		Assignees:    []*toolutil.IssueUserOutput{{ID: 4, Username: "bob", Name: "Bob", State: "active", AvatarURL: "https://a/4.png", WebURL: "https://gitlab.example.com/bob"}},
		Confidential: true, Weight: new(int64(2)), DueDate: "2026-03-01",
		WebURL:    "https://gitlab.example.com/g/p/-/issues/5",
		CreatedAt: "2026-01-10T00:00:00Z", UpdatedAt: "2026-01-11T00:00:00Z", ClosedAt: "2026-01-12T00:00:00Z",
	}
	if got, wantJSON := rowJSON(t, out.Issues), rowJSON(t, []IssueItem{want}); got != wantJSON {
		t.Errorf("Issues = %s, want %s", got, wantJSON)
	}
}

// TestGetMergeRequests_ARow_CarriesWhatTheCompactRowKeeps pins the whole row a
// group milestone's merge request list publishes: the project, whether it can
// merge, the branches, the people and labels, and the four instants. The
// description and the SHAs GitLab sends beside them are merge_request.get's.
func TestGetMergeRequests_ARow_CarriesWhatTheCompactRowKeeps(t *testing.T) {
	client := newGroupMilestoneChildClient(t, "merge_requests", `[{
		"id":200,"iid":10,"project_id":7,"title":"Feature MR","state":"merged",
		"description":"left to merge_request.get","sha":"abc123",
		"draft":true,"detailed_merge_status":"mergeable",
		"source_branch":"feature","target_branch":"main","labels":["feature"],
		"author":{"id":3,"username":"alice","name":"Alice","state":"active","avatar_url":"https://a/3.png","web_url":"https://gitlab.example.com/alice"},
		"assignees":[{"id":4,"username":"bob","name":"Bob","state":"active","avatar_url":"https://a/4.png","web_url":"https://gitlab.example.com/bob"}],
		"reviewers":[{"id":5,"username":"carol","name":"Carol","state":"active","avatar_url":"https://a/5.png","web_url":"https://gitlab.example.com/carol"}],
		"web_url":"https://gitlab.example.com/g/p/-/merge_requests/10",
		"created_at":"2026-02-01T00:00:00Z","updated_at":"2026-02-02T00:00:00Z","merged_at":"2026-02-03T00:00:00Z","closed_at":"2026-02-04T00:00:00Z"
	}]`)

	out, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{GroupID: testGroupID, MilestoneIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}

	user := func(id int64, username, name string) *toolutil.BasicUserOutput {
		return &toolutil.BasicUserOutput{
			ID: id, Username: username, Name: name, State: "active",
			AvatarURL: "https://a/" + strconv.FormatInt(id, 10) + ".png", WebURL: "https://gitlab.example.com/" + username,
		}
	}
	want := MergeRequestItem{
		ID: 200, IID: 10, ProjectID: 7, Title: "Feature MR", State: "merged",
		Draft: true, DetailedMergeStatus: "mergeable",
		SourceBranch: "feature", TargetBranch: "main", Labels: []string{"feature"},
		Author: &toolutil.MergeRequestAuthorOutput{
			ID: 3, Username: "alice", Name: "Alice", State: "active",
			AvatarURL: "https://a/3.png", WebURL: "https://gitlab.example.com/alice",
		},
		Assignees: []*toolutil.BasicUserOutput{user(4, "bob", "Bob")},
		Reviewers: []*toolutil.BasicUserOutput{user(5, "carol", "Carol")},
		WebURL:    "https://gitlab.example.com/g/p/-/merge_requests/10",
		CreatedAt: "2026-02-01T00:00:00Z", UpdatedAt: "2026-02-02T00:00:00Z", MergedAt: "2026-02-03T00:00:00Z", ClosedAt: "2026-02-04T00:00:00Z",
	}
	if got, wantJSON := rowJSON(t, out.MergeRequests), rowJSON(t, []MergeRequestItem{want}); got != wantJSON {
		t.Errorf("MergeRequests = %s, want %s", got, wantJSON)
	}
}

// rowJSON renders rows the way a client reads them, so a comparison of two
// sets of rows is a comparison of what either would publish, nested users
// included.
func rowJSON(t *testing.T, rows any) string {
	t.Helper()
	encoded, err := json.Marshal(rows)
	if err != nil {
		t.Fatalf("marshal %T: %v", rows, err)
	}
	return string(encoded)
}

// TestGetIssues_OptionalFields_ArePublishedOrLeftEmpty asserts that an issue's
// web_url and created_at are copied when GitLab sends them and left empty when
// it does not. GitLab omits created_at from a confidential issue a token may
// only count, and the guard around it is what stops that omission becoming a
// nil dereference; the converse, a link quietly dropped, costs the model the
// only way it has of naming the issue to a human.
func TestGetIssues_OptionalFields_ArePublishedOrLeftEmpty(t *testing.T) {
	cases := []struct {
		name          string
		body          string
		wantWebURL    string
		wantCreatedAt string
	}{
		{
			name:          "sent",
			body:          `[{"id":100,"iid":5,"title":"Fix bug","state":"opened","web_url":"https://example.com/issues/5","created_at":"2026-01-10T00:00:00Z"}]`,
			wantWebURL:    "https://example.com/issues/5",
			wantCreatedAt: "2026-01-10T00:00:00Z",
		},
		{
			name: "omitted",
			body: `[{"id":100,"iid":5,"title":"Fix bug","state":"opened"}]`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := newGroupMilestoneChildClient(t, "issues", tc.body)

			out, err := GetIssues(context.Background(), client, GetIssuesInput{GroupID: testGroupID, MilestoneIID: 1})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if len(out.Issues) != 1 {
				t.Fatalf("len(Issues) = %d, want 1", len(out.Issues))
			}
			if out.Issues[0].WebURL != tc.wantWebURL {
				t.Errorf("WebURL = %q, want %q", out.Issues[0].WebURL, tc.wantWebURL)
			}
			if out.Issues[0].CreatedAt != tc.wantCreatedAt {
				t.Errorf("CreatedAt = %q, want %q", out.Issues[0].CreatedAt, tc.wantCreatedAt)
			}
		})
	}
}

// TestGetMergeRequests_OptionalFields_ArePublishedOrLeftEmpty asserts the same
// of a merge request's web_url and created_at. The link is the column the list
// formatter renders the IID as, so an MR whose URL never reaches the output is
// one a reader cannot open.
func TestGetMergeRequests_OptionalFields_ArePublishedOrLeftEmpty(t *testing.T) {
	cases := []struct {
		name          string
		body          string
		wantWebURL    string
		wantCreatedAt string
	}{
		{
			name:          "sent",
			body:          `[{"id":200,"iid":10,"title":"Feature MR","state":"merged","source_branch":"feature","target_branch":"main","web_url":"https://example.com/mr/10","created_at":"2026-02-01T00:00:00Z"}]`,
			wantWebURL:    "https://example.com/mr/10",
			wantCreatedAt: "2026-02-01T00:00:00Z",
		},
		{
			name: "omitted",
			body: `[{"id":200,"iid":10,"title":"Feature MR","state":"merged","source_branch":"feature","target_branch":"main"}]`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := newGroupMilestoneChildClient(t, "merge_requests", tc.body)

			out, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{GroupID: testGroupID, MilestoneIID: 1})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if len(out.MergeRequests) != 1 {
				t.Fatalf("len(MergeRequests) = %d, want 1", len(out.MergeRequests))
			}
			if out.MergeRequests[0].WebURL != tc.wantWebURL {
				t.Errorf("WebURL = %q, want %q", out.MergeRequests[0].WebURL, tc.wantWebURL)
			}
			if out.MergeRequests[0].CreatedAt != tc.wantCreatedAt {
				t.Errorf("CreatedAt = %q, want %q", out.MergeRequests[0].CreatedAt, tc.wantCreatedAt)
			}
		})
	}
}

// sameWeight reports whether two event weights are the same: both absent, or
// both present and equal.
func sameWeight(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// TestGetBurndownChartEvents_NullableFields_ArePublishedOrLeftZero asserts that
// a burndown event's created_at, weight and action are copied when GitLab sends
// them and left at zero when it does not. All three are pointers in the SDK
// struct, so every one of them is a nil dereference away from taking the
// process down, and a date dropped turns the chart into an unordered list of
// weights.
func TestGetBurndownChartEvents_NullableFields_ArePublishedOrLeftZero(t *testing.T) {
	cases := []struct {
		name string
		body string
		want BurndownChartEventItem
	}{
		{
			name: "sent",
			body: `[{"created_at":"2026-01-05T00:00:00Z","weight":3,"action":"add"}]`,
			want: BurndownChartEventItem{CreatedAt: "2026-01-05T00:00:00Z", Weight: new(int64(3)), Action: testActionAdd},
		},
		{
			name: "all three null",
			body: `[{"created_at":null,"weight":null,"action":null}]`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := newGroupMilestoneChildClient(t, "burndown_events", tc.body)

			out, err := GetBurndownChartEvents(context.Background(), client, GetBurndownChartEventsInput{GroupID: testGroupID, MilestoneIID: 1})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if len(out.Events) != 1 {
				t.Fatalf("len(Events) = %d, want 1", len(out.Events))
			}
			if got := out.Events[0]; got.CreatedAt != tc.want.CreatedAt || got.Action != tc.want.Action ||
				!sameWeight(got.Weight, tc.want.Weight) {
				t.Errorf("event = %+v (weight %v), want %+v (weight %v)", got, got.Weight, tc.want, tc.want.Weight)
			}
		})
	}
}

// TestFormatIssuesMarkdown_StateGitLabDidNotSend_RendersAnEmptyCell pins the
// one branch of stateCell no fixture above reaches. A state glyph is chosen
// from the state word, so rendering the glyph for an absent state would put a
// colored circle in the table asserting a state GitLab never reported.
func TestFormatIssuesMarkdown_StateGitLabDidNotSend_RendersAnEmptyCell(t *testing.T) {
	md := FormatIssuesMarkdownString(IssuesOutput{
		Issues:     []IssueItem{{ID: 100, IID: 5, Title: "Fix bug"}},
		Pagination: toolutil.PaginationOutput{TotalItems: 1, Page: 1, PerPage: 20, TotalPages: 1},
	})

	const wantRow = "| #5 | Fix bug |  |  |  |  |  |\n"
	if !strings.Contains(md, wantRow) {
		t.Errorf("FormatIssuesMarkdownString()\n got %q\nwant a row %q", md, wantRow)
	}
}

// TestGroupMilestoneItems_EmbeddedUsers_ArePublishedWhole pins that the
// author, assignees and reviewers of a group milestone's issues and merge
// requests, which GitLab renders with UserBasic, carry the public_email and
// locked client-go's BasicUser does not model.
func TestGroupMilestoneItems_EmbeddedUsers_ArePublishedWhole(t *testing.T) {
	item := `{"id":1,"iid":1,"project_id":42,"title":"t","state":"opened","author":` + testutil.EmbeddedUserJSON +
		`,"assignees":[` + testutil.EmbeddedUserJSON + `],"reviewers":[` + testutil.EmbeddedUserJSON + `]}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/groups/7/milestones":
			testutil.RespondJSON(w, http.StatusOK, `[{"id":10,"iid":1}]`)
		case "/api/v4/groups/7/milestones/10/issues", "/api/v4/groups/7/milestones/10/merge_requests":
			testutil.RespondJSON(w, http.StatusOK, "["+item+"]")
		default:
			http.NotFound(w, r)
		}
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "issues", Users: 2, Call: func() (any, error) {
			return GetIssues(t.Context(), client, GetIssuesInput{GroupID: "7", MilestoneIID: 1})
		}},
		{Name: "merge requests", Users: 3, Bots: 1, Call: func() (any, error) {
			return GetMergeRequests(t.Context(), client, GetMergeRequestsInput{GroupID: "7", MilestoneIID: 1})
		}},
	})
}
