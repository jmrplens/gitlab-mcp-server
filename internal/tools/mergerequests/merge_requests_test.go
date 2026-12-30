// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// merge_requests_test.go contains unit tests for GitLab merge request CRUD
// operations (create, get, list, update, merge, approve, unapprove). Tests use
// httptest to mock the GitLab API and verify both success and error paths.
package mergerequests

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/commits"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issues"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrapprovals"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/pipelines"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// listWithParams adapts a list handler to the params a meta or dynamic route
// hands it, decoded by toolutil.UnmarshalParams as those routes decode them.
func listWithParams[I any](list func(context.Context, *gitlabclient.Client, I) (ListOutput, error)) func(context.Context, *gitlabclient.Client, map[string]any) error {
	return func(ctx context.Context, client *gitlabclient.Client, params map[string]any) error {
		input, err := toolutil.UnmarshalParams[I](params)
		if err != nil {
			return err
		}
		_, err = list(ctx, client, input)
		return err
	}
}

// TestListFilters_AssigneeAndReviewerID_TakeAUserIDNoneOrAny holds
// assignee_id and reviewer_id on the three merge request lists to what
// GitLab's filters take: a user ID, None for merge requests with nobody in the
// role, and Any for those with somebody. Both used to be integers whose 0 was
// dropped, so None and Any were refused before a request and 0 listed every
// merge request whatever its assignee or reviewer (issue 1354).
func TestListFilters_AssigneeAndReviewerID_TakeAUserIDNoneOrAny(t *testing.T) {
	lists := []struct {
		name   string
		call   func(context.Context, *gitlabclient.Client, map[string]any) error
		params map[string]any
	}{
		{name: "merge_request.list", call: listWithParams(List), params: map[string]any{"project_id": "42"}},
		{name: "merge_request.list_global", call: listWithParams(ListGlobal)},
		{name: "merge_request.list_group", call: listWithParams(ListGroup), params: map[string]any{"group_id": "7"}},
	}
	for _, list := range lists {
		for _, filter := range []string{"assignee_id", "reviewer_id"} {
			for _, c := range testutil.UserIDFilterCases() {
				t.Run(list.name+"/"+filter+"/"+c.Name, func(t *testing.T) {
					client, recorder := testutil.RecordQueries(t, `[]`)
					err := list.call(t.Context(), client, c.Params(list.params, filter))
					recorder.AssertUserIDFilter(t, filter, c, err)
				})
			}
		}
	}
}

// TestUpdate_EmptyDescription_ReachesTheBody holds a merge request's
// description to an empty value removing it. The handler used to drop it and
// answer with the old description as an update (issue 1306).
func TestUpdate_EmptyDescription_ReachesTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{"project_id": "42", "merge_request_iid": 1, "description": ""})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{}`, `{"id":1,"iid":1,"title":"x"}`)
	if _, err = Update(t.Context(), client, input); err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"description": `""`})
}

// Test constants for merge request endpoint paths and reusable values.
const (
	pathMRs                = "/api/v4/projects/42/merge_requests"
	pathMR1                = pathMRs + "/1"
	testBranchFeatureLogin = "feature/login"
	fmtStateWant           = "out.State = %q, want %q"
	fmtMRGetErr            = "Get() unexpected error: %v"
	fmtMRListErr           = "List() unexpected error: %v"
	fmtAuthorWant          = "out.Author = %q, want %q"
	fmtIIDWant1            = "out.IID = %d, want 1"

	// mrJSONRich is a full MR JSON with all enriched fields populated.
	mrJSONRich = `{
		"id":100,"iid":1,
		"title":"feat: add login","description":"Implements login screen",
		"state":"opened",
		"source_branch":"feature/login","target_branch":"develop",
		"web_url":"https://gitlab.example.com/project/merge_requests/1",
		"detailed_merge_status":"can_be_merged",
		"draft":true,
		"has_conflicts":true,
		"blocking_discussions_resolved":false,
		"author":{"username":"alice"},
		"assignees":[{"username":"bob"},{"username":"carol"}],
		"reviewers":[{"username":"dave"}],
		"labels":["bug","enhancement"],
		"created_at":"2026-02-01T10:00:00Z",
		"updated_at":"2026-02-15T14:30:00Z",
		"merged_at":null,
		"user_notes_count":5,
		"sha":"abc123def456",
		"milestone":{"title":"v2.0"},
		"squash":true,
		"task_completion_status":{"count":4,"completed_count":2}
	}`

	// mrJSONMerged is a merged MR JSON with merged_at populated.
	mrJSONMerged = `{
		"id":200,"iid":2,
		"title":"fix: auth bug","description":"Fixes OAuth redirect",
		"state":"merged",
		"source_branch":"fix/auth","target_branch":"main",
		"web_url":"https://gitlab.example.com/project/merge_requests/2",
		"detailed_merge_status":"merged",
		"draft":false,
		"has_conflicts":false,
		"blocking_discussions_resolved":true,
		"author":{"username":"eve"},
		"assignees":[],
		"reviewers":[{"username":"frank"}],
		"labels":[],
		"created_at":"2026-01-10T09:00:00Z",
		"updated_at":"2026-01-12T16:00:00Z",
		"merged_at":"2026-01-12T16:00:00Z",
		"user_notes_count":12
	}`

	// mrJSONMinimalMR is a minimal MR JSON with no optional fields populated.
	mrJSONMinimalMR = `{
		"id":300,"iid":3,
		"title":"chore: cleanup","description":"",
		"state":"opened",
		"source_branch":"chore/cleanup","target_branch":"main",
		"web_url":"https://gitlab.example.com/project/merge_requests/3",
		"detailed_merge_status":"can_be_merged"
	}`
)

// TestMRCreate_Success verifies that Create correctly creates a merge request
// with the minimum required fields. The mock returns a 201 response and the
// test asserts IID, state, and source branch match expected values.
func TestMRCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMRs {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":100,"iid":1,"title":"feat: add login","description":"Implements login screen","state":"opened","source_branch":"feature/login","target_branch":"develop","web_url":"https://gitlab.example.com/project/merge_requests/1","merge_status":"can_be_merged"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:    testProjectID,
		SourceBranch: testBranchFeatureLogin,
		TargetBranch: "develop",
		Title:        "feat: add login",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.IID != 1 {
		t.Errorf(fmtIIDWant1, out.IID)
	}
	if out.State != "opened" {
		t.Errorf(fmtStateWant, out.State, "opened")
	}
	if out.SourceBranch != testBranchFeatureLogin {
		t.Errorf("out.SourceBranch = %q, want %q", out.SourceBranch, testBranchFeatureLogin)
	}
}

// TestMRCreateSourceBranch_NotFound verifies that Create returns an error
// when the GitLab API responds with 422 for an invalid source branch.
func TestMRCreateSourceBranch_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusUnprocessableEntity, `{"message":{"source_branch":["is invalid"]}}`)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		ProjectID:    testProjectID,
		SourceBranch: "nonexistent",
		TargetBranch: "develop",
		Title:        "test",
	})
	if err == nil {
		t.Fatal("Create() expected error for invalid source branch, got nil")
	}
}

// TestMRGet_Success verifies that Get retrieves a single merge request by
// its internal ID. The mock returns a 200 response and the test asserts the
// IID matches.
func TestMRGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathMR1 {
			testutil.RespondJSON(w, http.StatusOK, `{"id":100,"iid":1,"title":"feat: add login","description":"","state":"opened","source_branch":"feature/login","target_branch":"develop","web_url":"https://gitlab.example.com/project/merge_requests/1","merge_status":"can_be_merged"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf(fmtMRGetErr, err)
	}
	if out.IID != 1 {
		t.Errorf(fmtIIDWant1, out.IID)
	}
}

// TestMRGet_NotFound verifies that Get returns an error when the GitLab API
// responds with 404 for a non-existent merge request.
func TestMRGet_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, MRIID: 9999})
	if err == nil {
		t.Fatal("Get() expected error for non-existent MR, got nil")
	}
}

// TestMRList_ByState verifies that List returns merge requests filtered by
// state. The mock returns two opened merge requests and the test asserts the
// correct count.
func TestMRList_ByState(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathMRs {
			testutil.AssertRequestMethod(t, r, http.MethodGet)
			testutil.AssertQueryParam(t, r, "state", "opened")
			testutil.RespondJSON(w, http.StatusOK, `[{"id":100,"iid":1,"title":"MR 1","description":"","state":"opened","source_branch":"feature/a","target_branch":"main","web_url":"https://gitlab.example.com/mr/1","merge_status":"can_be_merged"},{"id":101,"iid":2,"title":"MR 2","description":"","state":"opened","source_branch":"feature/b","target_branch":"main","web_url":"https://gitlab.example.com/mr/2","merge_status":"cannot_be_merged"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, State: "opened"})
	if err != nil {
		t.Fatalf(fmtMRListErr, err)
	}
	if len(out.MergeRequests) != 2 {
		t.Errorf("len(out.MergeRequests) = %d, want 2", len(out.MergeRequests))
	}
}

// TestMRList_PaginationQueryParamsAndMetadata verifies that List forwards
// page and per_page query parameters to the GitLab API and correctly parses
// pagination metadata from response headers.
func TestMRList_PaginationQueryParamsAndMetadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathMRs {
			if got := r.URL.Query().Get("page"); got != "2" {
				t.Errorf("query param page = %q, want %q", got, "2")
			}
			if got := r.URL.Query().Get("per_page"); got != "10" {
				t.Errorf("query param per_page = %q, want %q", got, "10")
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK,
				`[{"id":200,"iid":11,"title":"MR 11","description":"","state":"opened","source_branch":"feat/x","target_branch":"main","web_url":"https://gitlab.example.com/mr/11","merge_status":"can_be_merged"}]`,
				testutil.PaginationHeaders{Page: "2", PerPage: "10", Total: "25", TotalPages: "3", NextPage: "3", PrevPage: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, Page: 2, PerPage: 10})
	if err != nil {
		t.Fatalf(fmtMRListErr, err)
	}
	if out.Pagination.Page != 2 {
		t.Errorf("Pagination.Page = %d, want 2", out.Pagination.Page)
	}
	if out.Pagination.TotalItems != 25 {
		t.Errorf("Pagination.TotalItems = %d, want 25", out.Pagination.TotalItems)
	}
	if out.Pagination.TotalPages != 3 {
		t.Errorf("Pagination.TotalPages = %d, want 3", out.Pagination.TotalPages)
	}
	if out.Pagination.NextPage != 3 {
		t.Errorf("Pagination.NextPage = %d, want 3", out.Pagination.NextPage)
	}
}

// TestMRUpdate_Close verifies that Update transitions a merge request to the
// closed state when StateEvent is set to "close". The mock returns a merge
// request with state "closed".
func TestMRUpdate_Close(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathMR1 {
			testutil.RespondJSON(w, http.StatusOK, `{"id":100,"iid":1,"title":"feat: add login","description":"","state":"closed","source_branch":"feature/login","target_branch":"develop","web_url":"https://gitlab.example.com/project/merge_requests/1","merge_status":"cannot_be_merged"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID:  testProjectID,
		MRIID:      1,
		StateEvent: "close",
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if out.State != "closed" {
		t.Errorf(fmtStateWant, out.State, "closed")
	}
}

// TestMRMerge_Success verifies that Merge successfully merges a merge request.
// The mock returns a 200 response with state "merged" and the test asserts the
// output state.
func TestMRMerge_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/42/merge_requests/1/merge" {
			testutil.RespondJSON(w, http.StatusOK, `{"id":100,"iid":1,"title":"feat: add login","description":"","state":"merged","source_branch":"feature/login","target_branch":"develop","web_url":"https://gitlab.example.com/project/merge_requests/1","merge_status":"merged"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Merge(context.Background(), client, MergeInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Merge() unexpected error: %v", err)
	}
	if out.State != "merged" {
		t.Errorf(fmtStateWant, out.State, "merged")
	}
}

// TestMRMerge_MethodNotAllowedEverywhere_IsAnError verifies that Merge reports
// a 405 as an error when the pre-fetch was answered 405 too, so there is no
// merge request to diagnose the refusal from. What the diagnosis says when
// there is one is held by TestMerge_MethodNotAllowed_DiagnosisNamesEachBlockerOnce.
func TestMRMerge_MethodNotAllowedEverywhere_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusMethodNotAllowed, `{"message":"405 Method Not Allowed"}`)
	}))

	_, err := Merge(context.Background(), client, MergeInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Merge() expected error for a 405, got nil")
	}
	if !strings.Contains(err.Error(), "405") {
		t.Errorf("Merge() error = %q, want the 405 reported", err)
	}
}

// TestMRApprove_Success verifies that Approve approves a merge request and
// returns the correct approval state. The mock returns approved=true with one
// approver.
func TestMRApprove_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/merge_requests/1/approve" {
			testutil.RespondJSON(w, http.StatusCreated, `{"approvals_required":1,"approved_by":[{"user":{"username":"jmrplens"}}],"approved":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Approve(context.Background(), client, ApproveInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Approve() unexpected error: %v", err)
	}
	if !out.Approved {
		t.Error("out.Approved = false, want true")
	}
}

// TestApprove_TheApproversAndTheCallersState_ReachTheOutput verifies the three
// keys the approve route sends beside the counts: who approved, each user
// whole with the time they approved, whether the caller has approved and
// whether the caller may. The approvers' locked and public_email are not in
// client-go's BasicUser and are read off the captured answer, each for the
// approver it belongs to.
func TestApprove_TheApproversAndTheCallersState_ReachTheOutput(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != pathMR1+"/approve" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusCreated, `{"approved":true,"approvals_required":2,
			"user_has_approved":true,"user_can_approve":false,
			"approved_by":[
				{"user":{"id":11,"username":"u12","public_email":"","name":"N13","state":"active","locked":false,
					"avatar_url":"https://gitlab.example.com/a/14","web_url":"https://gitlab.example.com/u/15"},
				 "approved_at":"2026-02-03T04:05:06Z"},
				{"user":{"id":21,"username":"u22","public_email":"p23@example.com","name":"N24","state":"blocked","locked":true,
					"avatar_url":"https://gitlab.example.com/a/25","web_url":"https://gitlab.example.com/u/26"},
				 "approved_at":"2026-03-04T05:06:07Z"}]}`)
	}))

	out, err := Approve(context.Background(), client, ApproveInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Approve() unexpected error: %v", err)
	}
	want := ApproveOutput{
		ApprovedBy: 2, Approved: true, UserHasApproved: true, ApprovalsRequired: new(int64(2)),
		ApprovedByUsers: []ApproverOutput{
			{User: &toolutil.UserBasicOutput{
				ID: 11, Username: "u12", Name: "N13", State: "active",
				AvatarURL: "https://gitlab.example.com/a/14", WebURL: "https://gitlab.example.com/u/15",
			}, ApprovedAt: "2026-02-03T04:05:06Z"},
			{User: &toolutil.UserBasicOutput{
				ID: 21, Username: "u22", PublicEmail: "p23@example.com", Name: "N24", State: "blocked", Locked: true,
				AvatarURL: "https://gitlab.example.com/a/25", WebURL: "https://gitlab.example.com/u/26",
			}, ApprovedAt: "2026-03-04T05:06:07Z"},
		},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("Approve() = %+v, want %+v", out, want)
	}
}

// TestApprove_AnAnswerTheCaptureCannotHold_IsAnError verifies that an approver
// whose locked flag is not a boolean fails the call rather than being read as
// unlocked: client-go's BasicUser has no field for it and decodes the answer,
// so only the captured read refuses.
func TestApprove_AnAnswerTheCaptureCannotHold_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"approved":true,"approved_by":[{"user":{"id":1,"locked":"yes"}}]}`)
	}))

	_, err := Approve(context.Background(), client, ApproveInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil || !strings.Contains(err.Error(), "mrApprove") {
		t.Fatalf("Approve() error = %v, want the operation's error for an undecodable answer", err)
	}
}

// unapproveCommunityBody is what a Community Edition instance answers an
// unapprove with: the four keys of Entities::MergeRequestApprovals, here for a
// merge request somebody else still approves.
const unapproveCommunityBody = `{"user_has_approved":false,"user_can_approve":true,"approved":true,
	"approved_by":[{"user":{"id":21,"username":"u22","name":"N24","state":"active","locked":false},
		"approved_at":"2026-03-04T05:06:07Z"}]}`

// unapproveEnterpriseBody is what an Enterprise Edition instance answers the
// same unapprove with: the whole approval state, in the order GitLab exposes
// it, for a merge request one rule still holds back.
const unapproveEnterpriseBody = `{"id":542,"iid":1,"project_id":42,"title":"T","description":"","state":"opened",
	"created_at":"2026-10-02T10:32:16.589Z","updated_at":"2026-10-05T04:28:05.548Z","merge_status":"can_be_merged",
	"approved":false,"approvals_required":1,"approvals_left":1,"require_password_to_approve":false,
	"approved_by":[],"suggested_approvers":[],"approvers":[],"approver_groups":[],
	"user_has_approved":false,"user_can_approve":true,
	"approval_rules_left":[{"id":3,"name":"Security","rule_type":"regular"}],"has_approval_rules":true,
	"merge_request_approvers_available":true,"multiple_approval_rules_available":true,"invalid_approvers_rules":[]}`

// unapproveAnswering returns a client whose unapprove route answers body with
// 201, which is what GitLab answers it with on every edition.
func unapproveAnswering(t *testing.T, body string) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/unapprove" {
			testutil.RespondJSON(w, http.StatusCreated, body)
			return
		}
		http.NotFound(w, r)
	}))
}

// TestMRUnapprove_ACommunityEditionAnswer_IsTheStateLeft verifies that the
// withdrawal publishes the approval state GitLab answered with, which the
// SDK discards: the approval somebody else still holds, and no Enterprise key,
// since a Community Edition answer sends none.
func TestMRUnapprove_ACommunityEditionAnswer_IsTheStateLeft(t *testing.T) {
	out, err := Unapprove(context.Background(), unapproveAnswering(t, unapproveCommunityBody), UnapproveInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Unapprove() unexpected error: %v", err)
	}
	want := ApproveOutput{
		ApprovedBy: 1, Approved: true, UserCanApprove: true,
		ApprovedByUsers: []ApproverOutput{{
			User:       &toolutil.UserBasicOutput{ID: 21, Username: "u22", Name: "N24", State: "active"},
			ApprovedAt: "2026-03-04T05:06:07Z",
		}},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("Unapprove() = %+v, want %+v", out, want)
	}
}

// TestMRUnapprove_AnEnterpriseEditionAnswer_KeepsEveryKeyItSent verifies the
// Enterprise half: the counts the withdrawal left, the rule still to satisfy,
// and the empty lists and the false flag kept as the answers they are.
func TestMRUnapprove_AnEnterpriseEditionAnswer_KeepsEveryKeyItSent(t *testing.T) {
	out, err := Unapprove(context.Background(), unapproveAnswering(t, unapproveEnterpriseBody), UnapproveInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Unapprove() unexpected error: %v", err)
	}
	s := out.EnterpriseApprovalState
	if s.ApprovalsLeft == nil || *s.ApprovalsLeft != 1 || s.ApprovalsRequired == nil || *s.ApprovalsRequired != 1 {
		t.Errorf("counts = %v/%v, want 1 required and 1 left", s.ApprovalsRequired, s.ApprovalsLeft)
	}
	if want := []mrapprovals.ApprovalRuleShortOutput{{ID: 3, Name: "Security", RuleType: "regular"}}; !slices.Equal(s.ApprovalRulesLeft, want) {
		t.Errorf("approval_rules_left = %+v, want %+v", s.ApprovalRulesLeft, want)
	}
	if s.RequirePasswordToApprove == nil || *s.RequirePasswordToApprove || s.InvalidApproversRules == nil || len(s.InvalidApproversRules) != 0 {
		t.Errorf("state = %+v, want the false flag and the empty list kept", s)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal the output: %v", err)
	}
	for _, key := range []string{`"approvals_left":1`, `"invalid_approvers_rules":[]`, `"has_approval_rules":true`, `"approved":false`} {
		t.Run(key, func(t *testing.T) {
			if !strings.Contains(string(encoded), key) {
				t.Errorf("output %s lacks %s", encoded, key)
			}
		})
	}
}

// TestMRUnapprove_AnAnswerWithNoBody_IsAnError verifies that a withdrawal
// answered with no approval state is reported rather than published as an
// empty one: GitLab answers an unapprove with the state on every edition, and
// an empty state would say the merge request is not approved whether or not
// it is.
func TestMRUnapprove_AnAnswerWithNoBody_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	_, err := Unapprove(context.Background(), client, UnapproveInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil || !strings.Contains(err.Error(), "mrUnapprove") {
		t.Fatalf("Unapprove() error = %v, want the operation's error for an answer with no state", err)
	}
}

// TestApprove_AnEnterpriseKeyTheCaptureCannotHold_IsAnError verifies that a
// key client-go does not model fails the call when it does not have the shape
// GitLab gives it, after the approvers were read: both reads of the captured
// answer are held to it, not only the first.
func TestApprove_AnEnterpriseKeyTheCaptureCannotHold_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"approved":true,"approved_by":[],"invalid_approvers_rules":"none"}`)
	}))
	_, err := Approve(context.Background(), client, ApproveInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil || !strings.Contains(err.Error(), "mrApprove") {
		t.Fatalf("Approve() error = %v, want the operation's error for an undecodable answer", err)
	}
}

// TestMRCommits_Success verifies that Commits returns a list of commits for a MR.
func TestMRCommits_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1/commits" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":"abc123","short_id":"abc123d","title":"feat: add feature","author_name":"Test","committed_date":"2026-03-01T10:00:00Z","web_url":"https://gitlab.example.com/-/commit/abc123"}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Commits(context.Background(), client, CommitsInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err != nil {
		t.Fatalf("Commits() unexpected error: %v", err)
	}
	if len(out.Commits) != 1 {
		t.Fatalf("len(Commits) = %d, want 1", len(out.Commits))
	}
	if out.Commits[0].Title != "feat: add feature" {
		t.Errorf("Commits[0].Title = %q, want %q", out.Commits[0].Title, "feat: add feature")
	}
}

// TestMRCommits_EmptyProjectID verifies Commits returns an error for empty project_id.
func TestMRCommits_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))

	_, err := Commits(context.Background(), client, CommitsInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// mrTrailedCommitJSON is a merge request commit as GitLab answers it once its
// trailers were parsed: trailers keeps the last value of each trailer, and
// extended_trailers maps each trailer to the list of all of its values.
const mrTrailedCommitJSON = `{"id":"a1b2c3","short_id":"a1b2c3","title":"feat: signed twice","web_url":"https://gitlab.example.com/-/commit/a1b2c3",` +
	`"trailers":{"Signed-off-by":"Bob <bob@example.com>","Reviewed-by":"Carol <carol@example.com>"},` +
	`"extended_trailers":{"Signed-off-by":["Alice <alice@example.com>","Bob <bob@example.com>"],"Reviewed-by":["Carol <carol@example.com>"]}}`

// TestMRCommits_TrailersOnAPage_ReadsEveryValueOfEachTrailer holds
// merge_request.commits to the reading issue 1026 gave the commit list: on a
// page carrying a commit whose extended_trailers are lists, the trailed commit
// keeps both of its Signed-off-by values, the commit beside it keeps its empty
// map, and the pagination headers reach the output.
func TestMRCommits_TrailersOnAPage_ReadsEveryValueOfEachTrailer(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != pathMR1+"/commits" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK,
			`[`+mrTrailedCommitJSON+`,{"id":"d4e5f6","short_id":"d4e5f6","title":"chore: plain","web_url":"u","trailers":{},"extended_trailers":{}}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "2", NextPage: "2"})
	}))

	out, err := Commits(context.Background(), client, CommitsInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Commits() unexpected error: %v", err)
	}
	if len(out.Commits) != 2 {
		t.Fatalf("len(Commits) = %d, want 2", len(out.Commits))
	}
	trailed, plain := out.Commits[0], out.Commits[1]
	want := map[string][]string{
		"Signed-off-by": {"Alice <alice@example.com>", "Bob <bob@example.com>"},
		"Reviewed-by":   {"Carol <carol@example.com>"},
	}
	if trailed.ID != "a1b2c3" || trailed.Title != "feat: signed twice" {
		t.Errorf("first commit = %+v, want a1b2c3 titled feat: signed twice", trailed)
	}
	if !reflect.DeepEqual(trailed.ExtendedTrailers, want) {
		t.Errorf("ExtendedTrailers = %v, want %v", trailed.ExtendedTrailers, want)
	}
	if trailed.Trailers["Signed-off-by"] != "Bob <bob@example.com>" {
		t.Errorf("Trailers = %v, want the last Signed-off-by value", trailed.Trailers)
	}
	if plain.ID != "d4e5f6" || len(plain.ExtendedTrailers) != 0 {
		t.Errorf("second commit = %+v, want d4e5f6 with no trailers", plain)
	}
	if out.Pagination.NextPage != 2 || out.Pagination.PerPage != 2 {
		t.Errorf("Pagination = %+v, want the headers of the answer", out.Pagination)
	}
}

// TestMRCommits_AnswerNoCommitTypeHolds_ReportsTheDecodeFailure pins that an
// answer client-go's Commit cannot hold (an id that is a number) is not
// published as an empty page.
func TestMRCommits_AnswerNoCommitTypeHolds_ReportsTheDecodeFailure(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":5}]`)
	}))

	_, err := Commits(context.Background(), client, CommitsInput{ProjectID: testProjectID, MRIID: 1})
	if _, ok := errors.AsType[*json.UnmarshalTypeError](err); !ok {
		t.Fatalf("error = %v, want client-go's decode failure", err)
	}
}

// TestMRCommits_Refused_ReportsTheRefusalWithItsHint holds the error client-go
// returns for a refusal: a 404 is reported as GitLab's refusal, with the hint
// that names the identifiers to check.
func TestMRCommits_Refused_ReportsTheRefusalWithItsHint(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))

	_, err := Commits(context.Background(), client, CommitsInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected the refusal, got nil")
	}
	if !toolutil.IsHTTPStatus(err, http.StatusNotFound) {
		t.Errorf("error = %v, want GitLab's 404", err)
	}
	if !strings.Contains(err.Error(), "merge_request.get") {
		t.Errorf("error = %v, want the hint naming merge_request.get", err)
	}
}

// TestMRPipelines_Success verifies that Pipelines returns pipelines for a MR.
func TestMRPipelines_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1/pipelines" {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"id":10,"iid":10,"project_id":42,"status":"success","ref":"feature","sha":"abc123","web_url":"https://gitlab.example.com/-/pipelines/10","created_at":"2026-03-01T10:00:00Z"}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Pipelines(context.Background(), client, PipelinesInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err != nil {
		t.Fatalf("Pipelines() unexpected error: %v", err)
	}
	if len(out.Pipelines) != 1 {
		t.Fatalf("len(Pipelines) = %d, want 1", len(out.Pipelines))
	}
	if out.Pipelines[0].Status != "success" {
		t.Errorf("Pipelines[0].Status = %q, want %q", out.Pipelines[0].Status, "success")
	}
}

// TestMRPipelines_EmptyProjectID verifies Pipelines returns an error for empty project_id.
func TestMRPipelines_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))

	_, err := Pipelines(context.Background(), client, PipelinesInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestMRDelete_Success verifies that Delete removes a merge request.
func TestMRDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathMR1 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// TestMRDelete_EmptyProjectID verifies Delete returns an error for empty project_id.
func TestMRDelete_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	err := Delete(context.Background(), client, DeleteInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestMRRebase_Success verifies that Rebase triggers a rebase and returns in-progress status.
func TestMRRebase_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/42/merge_requests/1/rebase" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Rebase(context.Background(), client, RebaseInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err != nil {
		t.Fatalf("Rebase() unexpected error: %v", err)
	}
	if !out.RebaseInProgress {
		t.Error("out.RebaseInProgress = false, want true")
	}
}

// TestMRRebase_EmptyProjectID verifies Rebase returns an error for empty project_id.
func TestMRRebase_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))

	_, err := Rebase(context.Background(), client, RebaseInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// mrGetEnrichedSetup creates a test client with a rich MR mock and calls Get,
// returning the output for assertion in individual sub-tests.
func mrGetEnrichedSetup(t *testing.T) Output {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathMR1 {
			testutil.RespondJSON(w, http.StatusOK, mrJSONRich)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf(fmtMRGetErr, err)
	}
	return out
}

// TestMRGetEnrichedDraftAnd_Conflicts verifies MRGetEnrichedDraftAnd when conflicts.
func TestMRGetEnrichedDraftAnd_Conflicts(t *testing.T) {
	out := mrGetEnrichedSetup(t)
	if !out.Draft {
		t.Error("out.Draft = false, want true")
	}
	if !out.HasConflicts {
		t.Error("out.HasConflicts = false, want true")
	}
	if out.BlockingDiscussionsResolved {
		t.Error("out.BlockingDiscussionsResolved = true, want false")
	}
}

// TestMRGet_EnrichedPeople verifies MRGet when enriched people.
func TestMRGet_EnrichedPeople(t *testing.T) {
	out := mrGetEnrichedSetup(t)
	if AuthorName(out) != "alice" {
		t.Errorf(fmtAuthorWant, AuthorName(out), "alice")
	}
	if len(out.Assignees) != 2 {
		t.Fatalf("len(out.Assignees) = %d, want 2", len(out.Assignees))
	}
	if out.Assignees[0].Username != "bob" || out.Assignees[1].Username != "carol" {
		t.Errorf("out.Assignees usernames = %v, want [bob carol]", userNames(out.Assignees))
	}
	if len(out.Reviewers) != 1 || out.Reviewers[0].Username != "dave" {
		t.Errorf("out.Reviewers usernames = %v, want [dave]", userNames(out.Reviewers))
	}
}

// TestMRGet_EnrichedLabels verifies MRGet when enriched labels.
func TestMRGet_EnrichedLabels(t *testing.T) {
	out := mrGetEnrichedSetup(t)
	if len(out.Labels) != 2 {
		t.Fatalf("len(out.Labels) = %d, want 2", len(out.Labels))
	}
	if out.Labels[0] != "bug" || out.Labels[1] != "enhancement" {
		t.Errorf("out.Labels = %v, want [bug enhancement]", out.Labels)
	}
}

// TestMRGet_EnrichedTimestamps verifies MRGet when enriched timestamps.
func TestMRGet_EnrichedTimestamps(t *testing.T) {
	out := mrGetEnrichedSetup(t)
	if out.CreatedAt == "" {
		t.Error("out.CreatedAt should not be empty")
	}
	if out.UpdatedAt == "" {
		t.Error("out.UpdatedAt should not be empty")
	}
	if out.MergedAt != "" {
		t.Errorf("out.MergedAt = %q, want empty for non-merged MR", out.MergedAt)
	}
}

// TestMRGet_EnrichedNotesCount verifies MRGet when enriched notes count.
func TestMRGet_EnrichedNotesCount(t *testing.T) {
	out := mrGetEnrichedSetup(t)
	if out.UserNotesCount != 5 {
		t.Errorf("out.UserNotesCount = %d, want 5", out.UserNotesCount)
	}
}

// TestMRGet_MergedTimestamps verifies that merged_at is populated for merged MRs.
func TestMRGet_MergedTimestamps(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/merge_requests/2" {
			testutil.RespondJSON(w, http.StatusOK, mrJSONMerged)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, MRIID: 2})
	if err != nil {
		t.Fatalf(fmtMRGetErr, err)
	}
	if out.State != "merged" {
		t.Errorf(fmtStateWant, out.State, "merged")
	}
	if out.MergedAt == "" {
		t.Error("out.MergedAt should not be empty for merged MR")
	}
	if !out.BlockingDiscussionsResolved {
		t.Error("out.BlockingDiscussionsResolved = false, want true")
	}
	if out.Draft {
		t.Error("out.Draft = true, want false")
	}
	if AuthorName(out) != "eve" {
		t.Errorf(fmtAuthorWant, AuthorName(out), "eve")
	}
	if out.UserNotesCount != 12 {
		t.Errorf("out.UserNotesCount = %d, want 12", out.UserNotesCount)
	}
}

// TestMRGet_MinimalFields verifies that enriched fields gracefully default to
// zero values when the API response omits them. This confirms omitempty safety.
func TestMRGet_MinimalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/merge_requests/3" {
			testutil.RespondJSON(w, http.StatusOK, mrJSONMinimalMR)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, MRIID: 3})
	if err != nil {
		t.Fatalf(fmtMRGetErr, err)
	}
	if out.Draft {
		t.Error("out.Draft should default to false")
	}
	if out.HasConflicts {
		t.Error("out.HasConflicts should default to false")
	}
	if out.Author != nil {
		t.Errorf("out.Author = %+v, want nil for minimal MR", out.Author)
	}
	if len(out.Assignees) != 0 {
		t.Errorf("len(out.Assignees) = %d, want 0", len(out.Assignees))
	}
	if len(out.Reviewers) != 0 {
		t.Errorf("len(out.Reviewers) = %d, want 0", len(out.Reviewers))
	}
	if out.CreatedAt != "" {
		t.Errorf("out.CreatedAt = %q, want empty for minimal MR", out.CreatedAt)
	}
	if out.UserNotesCount != 0 {
		t.Errorf("out.UserNotesCount = %d, want 0", out.UserNotesCount)
	}
}

// TestMRList_EnrichedFields verifies that List populates enriched fields from
// BasicMergeRequest including draft, author, labels, and timestamps.
func TestMRList_EnrichedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathMRs {
			testutil.RespondJSON(w, http.StatusOK, `[`+mrJSONRich+`,`+mrJSONMerged+`]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
	if err != nil {
		t.Fatalf(fmtMRListErr, err)
	}
	if len(out.MergeRequests) != 2 {
		t.Fatalf("len(out.MergeRequests) = %d, want 2", len(out.MergeRequests))
	}

	// First MR (draft with conflicts)
	mr1 := out.MergeRequests[0]
	if !mr1.Draft {
		t.Error("MR[0].Draft = false, want true")
	}
	if AuthorName(mr1) != "alice" {
		t.Errorf("MR[0].Author = %q, want %q", AuthorName(mr1), "alice")
	}
	if len(mr1.Labels) != 2 {
		t.Errorf("len(MR[0].Labels) = %d, want 2", len(mr1.Labels))
	}
	if mr1.CreatedAt == "" {
		t.Error("MR[0].CreatedAt should not be empty")
	}
	if mr1.HasConflicts != true {
		t.Error("MR[0].HasConflicts = false, want true")
	}
	if len(mr1.Assignees) != 2 {
		t.Errorf("len(MR[0].Assignees) = %d, want 2", len(mr1.Assignees))
	}
	if len(mr1.Reviewers) != 1 {
		t.Errorf("len(MR[0].Reviewers) = %d, want 1", len(mr1.Reviewers))
	}

	// Second MR (merged)
	mr2 := out.MergeRequests[1]
	if mr2.State != "merged" {
		t.Errorf(fmtStateWant, mr2.State, "merged")
	}
	if mr2.MergedAt == "" {
		t.Error("MR[1].MergedAt should not be empty for merged MR")
	}
	if AuthorName(mr2) != "eve" {
		t.Errorf("MR[1].Author = %q, want %q", AuthorName(mr2), "eve")
	}
}

// TestMRCreate_EnrichedFields verifies that Create returns all enriched fields
// when the API response includes them.
func TestMRCreate_EnrichedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMRs {
			testutil.RespondJSON(w, http.StatusCreated, mrJSONRich)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:    testProjectID,
		SourceBranch: testBranchFeatureLogin,
		TargetBranch: "develop",
		Title:        "feat: add login",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if AuthorName(out) != "alice" {
		t.Errorf(fmtAuthorWant, AuthorName(out), "alice")
	}
	if !out.Draft {
		t.Error("out.Draft = false, want true")
	}
	if len(out.Labels) != 2 {
		t.Errorf("len(out.Labels) = %d, want 2", len(out.Labels))
	}
	if out.UserNotesCount != 5 {
		t.Errorf("out.UserNotesCount = %d, want 5", out.UserNotesCount)
	}
}

// TestMRGet_SuccessPipelineFields verifies that Get maps the pipeline's id
// and web_url from the API response.
func TestMRGet_SuccessPipelineFields(t *testing.T) {
	mrWithPipeline := `{
		"id":400,"iid":4,
		"title":"feat: pipeline test","description":"",
		"state":"opened",
		"source_branch":"feature/pipe","target_branch":"main",
		"web_url":"https://gitlab.example.com/project/merge_requests/4",
		"detailed_merge_status":"can_be_merged",
		"pipeline":{"id":100,"web_url":"https://gitlab.example.com/pipelines/100"}
	}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/merge_requests/4" {
			testutil.RespondJSON(w, http.StatusOK, mrWithPipeline)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, MRIID: 4})
	if err != nil {
		t.Fatalf(fmtMRGetErr, err)
	}
	if out.Pipeline == nil {
		t.Fatal("out.Pipeline = nil, want populated pipeline object")
	}
	if out.Pipeline.ID != 100 {
		t.Errorf("out.Pipeline.ID = %d, want 100", out.Pipeline.ID)
	}
	if out.Pipeline.WebURL != "https://gitlab.example.com/pipelines/100" {
		t.Errorf("out.Pipeline.WebURL = %q, want %q", out.Pipeline.WebURL, "https://gitlab.example.com/pipelines/100")
	}
}

// TestHandleList verifies username @mention formatting: every name becomes an
// escaped handle, a blank one is dropped rather than rendered as a bare "@",
// and an empty list renders as nothing at all.
func TestHandleList(t *testing.T) {
	cases := []struct {
		name  string
		names []string
		want  string
	}{
		{name: "two names", names: []string{"alice", "bob"}, want: "@alice, @bob"},
		{name: "blank dropped", names: []string{"alice", "", "bob"}, want: "@alice, @bob"},
		{name: "none", names: nil, want: ""},
		{name: "escaped", names: []string{"a|b"}, want: "@a&#124;b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := handleList(tc.names); got != tc.want {
				t.Errorf("handleList(%v) = %q, want %q", tc.names, got, tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// ListGlobal tests
// ---------------------------------------------------------------------------.

// pathGlobalMRs identifies the path global MRs constant used by this package.
const pathGlobalMRs = "/api/v4/merge_requests"

// TestMRListGlobal_Success verifies MRListGlobal when success.
func TestMRListGlobal_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGlobalMRs {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":100,"iid":1,"title":"global mr","state":"opened","source_branch":"a","target_branch":"b","web_url":"http://x","project_id":10}]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListGlobal(context.Background(), client, ListGlobalInput{State: "opened"})
	if err != nil {
		t.Fatalf("ListGlobal() unexpected error: %v", err)
	}
	if len(out.MergeRequests) != 1 {
		t.Fatalf("ListGlobal() returned %d MRs, want 1", len(out.MergeRequests))
	}
	if out.MergeRequests[0].Title != "global mr" {
		t.Errorf("MR title = %q, want %q", out.MergeRequests[0].Title, "global mr")
	}
}

// TestMRListGlobal_Error verifies MRListGlobal when error.
func TestMRListGlobal_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"error":"server error"}`)
	}))

	_, err := ListGlobal(context.Background(), client, ListGlobalInput{})
	if err == nil {
		t.Fatal("ListGlobal() expected error, got nil")
	}
}

// ---------------------------------------------------------------------------
// ListGroup tests
// ---------------------------------------------------------------------------.

// pathGroupMRs identifies the path group MRs constant used by this package.
const pathGroupMRs = "/api/v4/groups/99/merge_requests"

// TestMRListGroup_Success verifies MRListGroup when success.
func TestMRListGroup_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupMRs {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":200,"iid":2,"title":"group mr","state":"merged","source_branch":"c","target_branch":"d","web_url":"http://y","project_id":20}]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListGroup(context.Background(), client, ListGroupInput{GroupID: "99", State: "merged"})
	if err != nil {
		t.Fatalf("ListGroup() unexpected error: %v", err)
	}
	if len(out.MergeRequests) != 1 {
		t.Fatalf("ListGroup() returned %d MRs, want 1", len(out.MergeRequests))
	}
	if out.MergeRequests[0].State != "merged" {
		t.Errorf(fmtStateWant, out.MergeRequests[0].State, "merged")
	}
}

// TestMRListGroup_MissingGroupID verifies MRListGroup when missing group ID.
func TestMRListGroup_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := ListGroup(context.Background(), client, ListGroupInput{})
	if err == nil {
		t.Fatal("ListGroup() expected error for missing group_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// Participants tests
// ---------------------------------------------------------------------------.

// TestMRParticipants_Success verifies MRParticipants when success.
func TestMRParticipants_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1+"/participants" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"username":"alice","name":"Alice","state":"active","web_url":"http://alice"},{"id":2,"username":"bob","name":"Bob","state":"active","web_url":"http://bob"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Participants(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Participants() unexpected error: %v", err)
	}
	if len(out.Participants) != 2 {
		t.Fatalf("Participants() returned %d, want 2", len(out.Participants))
	}
	if out.Participants[0].Username != "alice" {
		t.Errorf("participant[0].Username = %q, want %q", out.Participants[0].Username, "alice")
	}
}

// TestParticipants_EveryUserBasicKey_LandsOnItsOwnField verifies that a
// participant carries the whole of the UserBasic the route presents, and that
// locked and public_email, which client-go's BasicUser does not model, are read
// off the captured answer for the participant they belong to.
func TestParticipants_EveryUserBasicKey_LandsOnItsOwnField(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != pathMR1+"/participants" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[
			{"id":11,"username":"u12","public_email":"","name":"N13","state":"active","locked":false,
				"avatar_url":"https://gitlab.example.com/a/14","web_url":"https://gitlab.example.com/u/15"},
			{"id":21,"username":"u22","public_email":"p23@example.com","name":"N24","state":"blocked","locked":true,
				"avatar_url":"https://gitlab.example.com/a/25","web_url":"https://gitlab.example.com/u/26"}]`)
	}))

	out, err := Participants(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Participants() unexpected error: %v", err)
	}
	want := []ParticipantOutput{
		{ID: 11, Username: "u12", Name: "N13", State: "active", AvatarURL: "https://gitlab.example.com/a/14", WebURL: "https://gitlab.example.com/u/15"},
		{
			ID: 21, Username: "u22", Name: "N24", State: "blocked", Locked: true, PublicEmail: "p23@example.com",
			AvatarURL: "https://gitlab.example.com/a/25", WebURL: "https://gitlab.example.com/u/26",
		},
	}
	if !slices.Equal(out.Participants, want) {
		t.Errorf("Participants = %+v, want %+v", out.Participants, want)
	}
}

// TestParticipants_AnAnswerTheCaptureCannotHold_IsAnError verifies that a
// participant whose locked flag is not a boolean fails the call rather than
// being read as unlocked.
func TestParticipants_AnAnswerTheCaptureCannotHold_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"username":"alice","locked":"yes"}]`)
	}))

	_, err := Participants(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil || !strings.Contains(err.Error(), "mrParticipants") {
		t.Fatalf("Participants() error = %v, want the operation's error for an undecodable answer", err)
	}
}

// TestReviewers_TheReviewersLockAndEmail_AreReadOffTheCapture verifies the two
// UserBasic keys of a reviewer that client-go's BasicUser does not model: they
// are read off the captured answer, where the route nests the reviewer under
// user, for the reviewer they belong to.
func TestReviewers_TheReviewersLockAndEmail_AreReadOffTheCapture(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[
			{"user":{"id":1,"username":"a","locked":false,"public_email":""},"state":"unreviewed"},
			{"user":{"id":2,"username":"b","locked":true,"public_email":"b@example.com"},"state":"reviewed"}]`)
	}))

	out, err := Reviewers(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Reviewers() unexpected error: %v", err)
	}
	want := []ReviewerOutput{
		{ID: 1, Username: "a", Review: "unreviewed"},
		{ID: 2, Username: "b", Locked: true, PublicEmail: "b@example.com", Review: "reviewed"},
	}
	if !slices.Equal(out.Reviewers, want) {
		t.Errorf("Reviewers = %+v, want %+v", out.Reviewers, want)
	}
}

// TestReviewers_AnAnswerTheCaptureCannotHold_IsAnError verifies that a
// reviewer whose locked flag is not a boolean fails the call rather than being
// read as unlocked.
func TestReviewers_AnAnswerTheCaptureCannotHold_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"user":{"id":1,"locked":"yes"},"state":"reviewed"}]`)
	}))

	_, err := Reviewers(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil || !strings.Contains(err.Error(), "mrReviewers") {
		t.Fatalf("Reviewers() error = %v, want the operation's error for an undecodable answer", err)
	}
}

// mrSubList is one of the three lists under a merge request whose client-go
// method takes no options struct, and which GitLab pages although its route
// declares neither page nor per_page: the participants, the reviewers and the
// pipelines. read calls the action with a page and reports how many rows it
// published and the pagination block beside them.
type mrSubList struct {
	name   string
	suffix string
	row    string
	read   func(context.Context, *gitlabclient.Client, toolutil.PaginationInput) (int, toolutil.PaginationOutput, error)
}

// mrSubLists returns the three lists [mrSubList] describes.
func mrSubLists() []mrSubList {
	return []mrSubList{
		{
			name: "participants", suffix: "/participants",
			row: `[{"id":2,"username":"bob","locked":false,"public_email":""}]`,
			read: func(ctx context.Context, c *gitlabclient.Client, page toolutil.PaginationInput) (int, toolutil.PaginationOutput, error) {
				out, err := Participants(ctx, c, ParticipantsInput{ProjectID: testProjectID, MRIID: 1, PaginationInput: page})
				return len(out.Participants), out.Pagination, err
			},
		},
		{
			name: "reviewers", suffix: "/reviewers",
			row: `[{"user":{"id":2,"username":"bob","locked":false,"public_email":""},"state":"unreviewed"}]`,
			read: func(ctx context.Context, c *gitlabclient.Client, page toolutil.PaginationInput) (int, toolutil.PaginationOutput, error) {
				out, err := Reviewers(ctx, c, ParticipantsInput{ProjectID: testProjectID, MRIID: 1, PaginationInput: page})
				return len(out.Reviewers), out.Pagination, err
			},
		},
		{
			name: "pipelines", suffix: "/pipelines",
			row: `[{"id":20,"iid":20,"project_id":42,"status":"success","ref":"feature","sha":"abc123"}]`,
			read: func(ctx context.Context, c *gitlabclient.Client, page toolutil.PaginationInput) (int, toolutil.PaginationOutput, error) {
				out, err := Pipelines(ctx, c, PipelinesInput{ProjectID: testProjectID, MRIID: 1, PaginationInput: page})
				return len(out.Pipelines), out.Pagination, err
			},
		},
	}
}

// TestMergeRequestSubLists_PageAndPerPage_ReachTheRequest holds that the page
// a caller asks for is the page GitLab is asked for. GitLab pages each of the
// three lists, twenty rows unless asked otherwise, and until the input carried
// page and per_page these actions could only ever read the first page.
func TestMergeRequestSubLists_PageAndPerPage_ReachTheRequest(t *testing.T) {
	for _, list := range mrSubLists() {
		t.Run(list.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertRequestPath(t, r, pathMR1+list.suffix)
				testutil.AssertQueryParam(t, r, "page", "2")
				testutil.AssertQueryParam(t, r, "per_page", "1")
				testutil.RespondJSON(w, http.StatusOK, list.row)
			}))

			rows, _, err := list.read(context.Background(), client, toolutil.PaginationInput{Page: 2, PerPage: 1})
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", list.name, err)
			}
			if rows != 1 {
				t.Errorf("%s: rows = %d, want the one of page 2", list.name, rows)
			}
		})
	}
}

// TestMergeRequestSubLists_NoPageAsked_SendsNeither holds that a caller who
// asks for no page leaves the choice to GitLab rather than sending a zero.
func TestMergeRequestSubLists_NoPageAsked_SendsNeither(t *testing.T) {
	for _, list := range mrSubLists() {
		t.Run(list.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Has("page") || r.URL.Query().Has("per_page") {
					t.Errorf("%s: query = %q, want neither page nor per_page", list.name, r.URL.RawQuery)
				}
				testutil.RespondJSON(w, http.StatusOK, list.row)
			}))

			if _, _, err := list.read(context.Background(), client, toolutil.PaginationInput{}); err != nil {
				t.Fatalf("%s: unexpected error: %v", list.name, err)
			}
		})
	}
}

// TestMergeRequestSubLists_NextPageHeader_PublishesThePaginationBlock holds
// that the page GitLab answers is published as a page, so a caller holding
// the first twenty rows can tell more exist and which page to ask for.
func TestMergeRequestSubLists_NextPageHeader_PublishesThePaginationBlock(t *testing.T) {
	for _, list := range mrSubLists() {
		t.Run(list.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertRequestPath(t, r, pathMR1+list.suffix)
				testutil.RespondJSONWithPagination(w, http.StatusOK, list.row,
					testutil.PaginationHeaders{Page: "1", PerPage: "1", Total: "2", TotalPages: "2", NextPage: "2"})
			}))

			_, got, err := list.read(context.Background(), client, toolutil.PaginationInput{})
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", list.name, err)
			}
			if got != firstOfTwoPages {
				t.Errorf("%s: pagination = %+v, want %+v", list.name, got, firstOfTwoPages)
			}
		})
	}
}

// TestMRParticipants_MissingProject verifies MRParticipants when missing project.
func TestMRParticipants_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := Participants(context.Background(), client, ParticipantsInput{MRIID: 1})
	if err == nil {
		t.Fatal("Participants() expected error for missing project_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// Reviewers tests
// ---------------------------------------------------------------------------.

// TestMRReviewers_Success verifies MRReviewers when success.
func TestMRReviewers_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1+"/reviewers" {
			testutil.RespondJSON(w, http.StatusOK, `[{"user":{"id":10,"username":"carol","name":"Carol","state":"active","web_url":"http://carol"},"state":"reviewed","created_at":"2026-03-01T10:00:00Z"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Reviewers(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Reviewers() unexpected error: %v", err)
	}
	if len(out.Reviewers) != 1 {
		t.Fatalf("Reviewers() returned %d, want 1", len(out.Reviewers))
	}
	if out.Reviewers[0].Username != "carol" {
		t.Errorf("reviewer[0].Username = %q, want %q", out.Reviewers[0].Username, "carol")
	}
	if out.Reviewers[0].Review != "reviewed" {
		t.Errorf("reviewer[0].Review = %q, want %q", out.Reviewers[0].Review, "reviewed")
	}
}

// TestMRReviewers_Error verifies MRReviewers when error.
func TestMRReviewers_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"error":"forbidden"}`)
	}))

	_, err := Reviewers(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Reviewers() expected error, got nil")
	}
}

// ---------------------------------------------------------------------------
// CreatePipeline tests
// ---------------------------------------------------------------------------.

// TestMRCreatePipeline_Success verifies MRCreatePipeline when success.
func TestMRCreatePipeline_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/pipelines" {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":500,"iid":10,"project_id":42,"status":"pending","source":"merge_request_event","ref":"feature/login","sha":"abc123","web_url":"http://pipe/500","created_at":"2026-04-01T00:00:00Z","updated_at":"2026-04-01T00:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := CreatePipeline(context.Background(), client, CreatePipelineInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("CreatePipeline() unexpected error: %v", err)
	}
	if out.ID != 500 {
		t.Errorf("out.ID = %d, want 500", out.ID)
	}
	if out.Status != "pending" {
		t.Errorf("out.Status = %q, want %q", out.Status, "pending")
	}
}

// mrPipelineCaptureBody is what GitLab answers this POST with:
// API::Entities::Ci::Pipeline, which is the basic entity the two pipeline
// lists send plus the twelve keys client-go's PipelineInfo does not model.
const mrPipelineCaptureBody = `{"id":500,"iid":10,"project_id":42,"status":"pending","source":"merge_request_event",` +
	`"ref":"feature/login","sha":"abc123","web_url":"http://pipe/500",` +
	`"created_at":"2026-04-01T00:00:00Z","updated_at":"2026-04-01T00:00:00Z",` +
	`"before_sha":"0000000000000000000000000000000000000000","tag":true,"yaml_errors":"needs widgets:test",` +
	`"user":{"id":1,"username":"user1","public_email":"user1@e.com","name":"John","state":"active",` +
	`"locked":false,"avatar_url":"http://e.com/a.png","web_url":"http://e.com/user1"},` +
	`"started_at":"2026-04-01T00:01:00Z","finished_at":"2026-04-01T00:03:07Z","committed_at":"2026-04-01T00:00:30Z",` +
	`"duration":127,"queued_duration":63,"coverage":"98.29",` +
	`"detailed_status":{"icon":"status_pending","text":"pending","label":"pending","group":"pending",` +
	`"tooltip":"pending","has_details":true,"details_path":"/p/pipelines/500","favicon":"/f.png"},` +
	`"archived":true}`

// measuredSeconds is a measure GitLab sent, or nil for one it sent as null, so
// a comparison against the number it should be reads the value and not the
// pointer holding it.
func measuredSeconds(seconds *int64) any {
	if seconds == nil {
		return nil
	}
	return *seconds
}

// TestMRCreatePipeline_PublishesTheCapturedKeys verifies that the twelve keys
// the full pipeline entity adds reach the caller through this handler.
//
// It matters here rather than only in internal/tools/pipelines because this is
// the one route in the repository that fills that package's list output from
// the full entity: the reader lives beside the type and the capture is wrapped
// here, so a handler that dropped the wrap would publish nothing and no test
// of the reader alone would notice.
func TestMRCreatePipeline_PublishesTheCapturedKeys(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/pipelines" {
			testutil.RespondJSON(w, http.StatusCreated, mrPipelineCaptureBody)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := CreatePipeline(context.Background(), client, CreatePipelineInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("CreatePipeline() unexpected error: %v", err)
	}
	cases := map[string][2]any{
		"before_sha":      {out.BeforeSHA, "0000000000000000000000000000000000000000"},
		"tag":             {out.Tag, true},
		"yaml_errors":     {out.YamlErrors, "needs widgets:test"},
		"started_at":      {out.StartedAt, "2026-04-01T00:01:00Z"},
		"finished_at":     {out.FinishedAt, "2026-04-01T00:03:07Z"},
		"committed_at":    {out.CommittedAt, "2026-04-01T00:00:30Z"},
		"duration":        {measuredSeconds(out.Duration), int64(127)},
		"queued_duration": {measuredSeconds(out.QueuedDuration), int64(63)},
		"coverage":        {out.Coverage, "98.29"},
		"archived":        {out.Archived, true},
	}
	for name, pair := range cases {
		t.Run(name, func(t *testing.T) {
			if pair[0] != pair[1] {
				t.Errorf("CreatePipeline() published %s = %v, want %v", name, pair[0], pair[1])
			}
		})
	}
	t.Run("user", func(t *testing.T) {
		if out.User == nil || out.User.PublicEmail != "user1@e.com" {
			t.Errorf("user = %+v, want the UserBasic object", out.User)
		}
	})
	t.Run("detailed_status", func(t *testing.T) {
		if out.DetailedStatus == nil || out.DetailedStatus.Group != "pending" {
			t.Errorf("detailed_status = %+v, want the status object", out.DetailedStatus)
		}
	})
}

// TestMRCreatePipeline_Async_AnswersThatTheCreationIsQueued holds an
// asynchronous creation to sending async and to reading GitLab's 202, whose
// body is no pipeline whatever it holds, as the queued creation it is. A
// GitLab that ignores async answers with the pipeline, which is published as
// before.
func TestMRCreatePipeline_Async_AnswersThatTheCreationIsQueued(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   CreatePipelineOutput
	}{
		{"accepted with the status as its body", http.StatusAccepted, `202`, CreatePipelineOutput{CreationQueued: true}},
		{"accepted with an empty body", http.StatusAccepted, ``, CreatePipelineOutput{CreationQueued: true}},
		{"accepted with an empty object", http.StatusAccepted, `{}`, CreatePipelineOutput{CreationQueued: true}},
		{"created at once", http.StatusOK, `{"id":500,"status":"created"}`, CreatePipelineOutput{ID: 500, Status: "created"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body map[string]json.RawMessage
			client := testutil.NewTestClient(t, captureJSONBody(t, http.MethodPost, pathMR1+"/pipelines", tt.status, tt.body, &body))
			out, err := CreatePipeline(t.Context(), client, CreatePipelineInput{ProjectID: testProjectID, MRIID: 1, Async: new(true)})
			if err != nil {
				t.Fatalf("CreatePipeline() unexpected error: %v", err)
			}
			assertBodyKeys(t, body, map[string]string{"async": "true"})
			if !reflect.DeepEqual(out, tt.want) {
				t.Errorf("CreatePipeline() = %+v, want %+v", out, tt.want)
			}
		})
	}
}

// TestMRCreatePipeline_Async_NoAnswer_IsAnErrorAndNotAQueuedCreation ends the
// request before GitLab answers, which leaves client-go without a response to
// read a status from: the caller is told of the error, never that the creation
// was queued.
func TestMRCreatePipeline_Async_NoAnswer_IsAnErrorAndNotAQueuedCreation(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusAccepted, `202`)
	})
	out, err := CreatePipeline(ctx, client, CreatePipelineInput{ProjectID: testProjectID, MRIID: 1, Async: new(true)})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("CreatePipeline() error = %v, want context.Canceled", err)
	}
	if !reflect.DeepEqual(out, CreatePipelineOutput{}) {
		t.Errorf("CreatePipeline() = %+v, want an empty output beside the error", out)
	}
}

// TestMRCreatePipeline_AnswerCutShort_IsJudgedByItsStatus holds an answer
// whose body broke off to the status that did arrive: a 202 queued the
// creation, and reported as a failure it would have a caller ask for a second
// pipeline, while a 201 cut short leaves the created pipeline unknown and
// stays an error.
func TestMRCreatePipeline_AnswerCutShort_IsJudgedByItsStatus(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		want   CreatePipelineOutput
	}{
		{"accepted", http.StatusAccepted, CreatePipelineOutput{CreationQueued: true}},
		{"created", http.StatusCreated, CreatePipelineOutput{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondCutShort(w, tt.status)
			}))
			out, err := CreatePipeline(t.Context(), client, CreatePipelineInput{ProjectID: testProjectID, MRIID: 1, Async: new(true)})
			if (err == nil) != tt.want.CreationQueued {
				t.Errorf("CreatePipeline() error = %v, want an error only for an answer that queued nothing", err)
			}
			if !reflect.DeepEqual(out, tt.want) {
				t.Errorf("CreatePipeline() = %+v, want %+v", out, tt.want)
			}
		})
	}
}

// TestFormatCreatePipelineMarkdown_Queued verifies that a creation GitLab only
// accepted is rendered as one that can still fail, with the list that shows
// the pipeline once it exists.
func TestFormatCreatePipelineMarkdown_Queued(t *testing.T) {
	want := "## Pipeline Creation Queued\n\n" +
		"- **Result**: GitLab accepted the request and creates the pipeline in the background. The creation can still fail\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'merge_request.pipelines' to find the pipeline once GitLab has created it\n"
	if got := FormatCreatePipelineMarkdown(CreatePipelineOutput{CreationQueued: true}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestMRCreatePipeline_CaptureUnreadable verifies the handler reports a body
// the pipeline reader cannot hold rather than serving a pipeline with the
// twelve keys silently missing.
func TestMRCreatePipeline_CaptureUnreadable(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/pipelines" {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":500,"duration":"quick"}`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := CreatePipeline(context.Background(), client, CreatePipelineInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("CreatePipeline() accepted a captured body the pipeline reader cannot hold")
	}
	if !strings.Contains(err.Error(), "mrCreatePipeline") {
		t.Errorf("error = %v, want it to name the operation", err)
	}
}

// TestMRCreatePipeline_MissingProject verifies MRCreatePipeline when missing project.
func TestMRCreatePipeline_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := CreatePipeline(context.Background(), client, CreatePipelineInput{MRIID: 1})
	if err == nil {
		t.Fatal("CreatePipeline() expected error for missing project_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// IssuesClosed tests
// ---------------------------------------------------------------------------.

// TestMRIssuesClosed_Success verifies MRIssuesClosed when success.
func TestMRIssuesClosed_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1+"/closes_issues" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":10,"iid":5,"title":"Bug fix","state":"opened","author":{"username":"alice"},"labels":["bug"],"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-02T00:00:00Z","web_url":"http://issue/5","project_id":42}]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := IssuesClosed(context.Background(), client, IssuesClosedInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("IssuesClosed() unexpected error: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf("IssuesClosed() returned %d issues, want 1", len(out.Issues))
	}
	if out.Issues[0].IID != 5 {
		t.Errorf("issue IID = %d, want 5", out.Issues[0].IID)
	}
	if out.Issues[0].Title != "Bug fix" {
		t.Errorf("issue Title = %q, want %q", out.Issues[0].Title, "Bug fix")
	}
}

// externalIssueRows is a page of the two referenced-issue listings on a
// project that uses an external tracker: lib/api/merge_requests.rb renders an
// issue of this instance as IssueBasic and the tracker's issue as
// API::Entities::ExternalIssue, a title and an id holding the tracker's
// identifier as a string, both in one array.
const externalIssueRows = `[` +
	`{"id":10,"iid":5,"title":"Bug fix","state":"opened","web_url":"http://issue/5","project_id":42,"type":"ISSUE"},` +
	`{"title":"External Issue PROJ-7","id":"PROJ-7"}` +
	`]`

// referencedIssuesCall runs one of the two referenced-issue listings and
// returns its two lists and its published JSON, so a test holds both
// listings to the same assertions.
type referencedIssuesCall func(*gitlabclient.Client) (instance []issues.BasicOutput, external []ExternalIssueOutput, published []byte, err error)

// referencedIssuesCalls are the two listings that can return an external
// tracker's issue, with the path each one asks GitLab.
var referencedIssuesCalls = []struct {
	name string
	path string
	call referencedIssuesCall
}{
	{"issues closed", pathMR1 + "/closes_issues", func(client *gitlabclient.Client) ([]issues.BasicOutput, []ExternalIssueOutput, []byte, error) {
		out, err := IssuesClosed(context.Background(), client, IssuesClosedInput{ProjectID: testProjectID, MRIID: 1})
		raw, marshalErr := json.Marshal(out)
		return out.Issues, out.ExternalIssues, raw, errors.Join(err, marshalErr)
	}},
	{"related issues", pathMR1 + "/related_issues", func(client *gitlabclient.Client) ([]issues.BasicOutput, []ExternalIssueOutput, []byte, error) {
		out, err := RelatedIssues(context.Background(), client, RelatedIssuesInput{ProjectID: testProjectID, MRIID: 1})
		raw, marshalErr := json.Marshal(out)
		return out.Issues, out.ExternalIssues, raw, errors.Join(err, marshalErr)
	}},
}

// serveReferencedIssues answers the listing at path with body and refuses
// anything else.
func serveReferencedIssues(t *testing.T, path, body string) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == path {
			testutil.RespondJSON(w, http.StatusOK, body)
			return
		}
		http.NotFound(w, r)
	}))
}

// TestMRReferencedIssues_ExternalTrackerRowsListedApart drives both listings
// with a page carrying an issue of this instance and an issue of an external
// tracker, and checks that each lands in the list of its own entity: the
// basic issue with the keys the capture read, and the tracker's title and
// identifier with nothing of the basic issue's, since GitLab sends such a row
// a title and a string id and nothing else. client-go moves the string id
// into ExternalID, which is the only mark telling the two apart after the
// decode.
func TestMRReferencedIssues_ExternalTrackerRowsListedApart(t *testing.T) {
	for _, tc := range referencedIssuesCalls {
		t.Run(tc.name, func(t *testing.T) {
			instance, external, published, err := tc.call(serveReferencedIssues(t, tc.path, externalIssueRows))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(instance) != 1 || instance[0].IID != 5 || instance[0].Type != "ISSUE" {
				t.Errorf("issues = %+v, want the one issue of this instance, IID 5 and type ISSUE", instance)
			}
			wantExternal := []ExternalIssueOutput{{Title: "External Issue PROJ-7", ID: "PROJ-7"}}
			if !reflect.DeepEqual(external, wantExternal) {
				t.Errorf("external_issues = %+v, want %+v", external, wantExternal)
			}
			var answer struct {
				ExternalIssues []map[string]any `json:"external_issues"`
			}
			if err = json.Unmarshal(published, &answer); err != nil {
				t.Fatalf("decode the published answer: %v", err)
			}
			wantRow := map[string]any{"title": "External Issue PROJ-7", "id": "PROJ-7"}
			if len(answer.ExternalIssues) != 1 || !reflect.DeepEqual(answer.ExternalIssues[0], wantRow) {
				t.Errorf("published external_issues = %v, want exactly [%v]", answer.ExternalIssues, wantRow)
			}
		})
	}
}

// TestMRReferencedIssues_ListsKeepTheirShapeWhenOneIsEmpty checks the two
// edges of the split: a page of the tracker's issues alone still publishes an
// empty issues list rather than a null one, and a page with no tracker issue
// publishes no external_issues key at all, which is what every project that
// uses GitLab's own issues answers.
func TestMRReferencedIssues_ListsKeepTheirShapeWhenOneIsEmpty(t *testing.T) {
	pages := []struct {
		name         string
		body         string
		wantIssues   string
		wantExternal bool
	}{
		{"tracker issues only", `[{"title":"External Issue PROJ-7","id":"PROJ-7"}]`, `[]`, true},
		{"instance issues only", `[{"id":10,"iid":5,"title":"Bug fix","state":"opened"}]`, ``, false},
	}
	for _, tc := range referencedIssuesCalls {
		for _, page := range pages {
			t.Run(tc.name+"/"+page.name, func(t *testing.T) {
				_, _, published, err := tc.call(serveReferencedIssues(t, tc.path, page.body))
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				var answer map[string]json.RawMessage
				if err = json.Unmarshal(published, &answer); err != nil {
					t.Fatalf("decode the published answer: %v", err)
				}
				if page.wantIssues != "" && string(answer["issues"]) != page.wantIssues {
					t.Errorf("issues = %s, want %s", answer["issues"], page.wantIssues)
				}
				if _, ok := answer["external_issues"]; ok != page.wantExternal {
					t.Errorf("external_issues present = %t, want %t (%s)", ok, page.wantExternal, published)
				}
			})
		}
	}
}

// TestMRReferencedIssues_CaptureUnreadable verifies both referenced-issue
// listings report an answer the IssueBasic reader cannot hold rather than
// publishing rows with its keys silently missing.
func TestMRReferencedIssues_CaptureUnreadable(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":10,"iid":5,"start_date":7}]`)
	}))
	if _, err := IssuesClosed(context.Background(), client, IssuesClosedInput{ProjectID: testProjectID, MRIID: 1}); err == nil {
		t.Error("IssuesClosed() succeeded on a captured answer its reader cannot hold")
	}
	if _, err := RelatedIssues(context.Background(), client, RelatedIssuesInput{ProjectID: testProjectID, MRIID: 1}); err == nil {
		t.Error("RelatedIssues() succeeded on a captured answer its reader cannot hold")
	}
}

// TestMRIssuesClosed_Error verifies MRIssuesClosed when error.
func TestMRIssuesClosed_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"error":"not found"}`)
	}))

	_, err := IssuesClosed(context.Background(), client, IssuesClosedInput{ProjectID: testProjectID, MRIID: 999})
	if err == nil {
		t.Fatal("IssuesClosed() expected error, got nil")
	}
}

// ---------------------------------------------------------------------------
// CancelAutoMerge tests
// ---------------------------------------------------------------------------.

// TestMRCancelAutoMerge_Success verifies MRCancelAutoMerge when success.
func TestMRCancelAutoMerge_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/cancel_merge_when_pipeline_succeeds" {
			testutil.RespondJSON(w, http.StatusOK, `{"id":100,"iid":1,"title":"feat: add login","state":"opened","source_branch":"feature/login","target_branch":"develop","web_url":"https://gitlab.example.com/project/merge_requests/1","detailed_merge_status":"can_be_merged","merge_when_pipeline_succeeds":false}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := CancelAutoMerge(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("CancelAutoMerge() unexpected error: %v", err)
	}
	if out.IID != 1 {
		t.Errorf(fmtIIDWant1, out.IID)
	}
	if out.MergeWhenPipelineSucceeds {
		t.Error("out.MergeWhenPipelineSucceeds should be false after cancel")
	}
}

// TestMRCancelAutoMerge_StatusHashIsReadBack verifies that a cancel answered
// with the service's status hash rather than with a merge request is read back
// instead of handed to the caller empty.
//
// This is what a real instance sends. The route's Grape annotation names
// API::Entities::MergeRequest, so the API documentation and the live API
// record both say a merge request comes back, but the endpoint ends in
// AutoMergeService#cancel and renders that service's success hash. client-go
// decodes it into a zero-valued struct and reports no error, so without the
// fall-back read the model is handed an object with no IID, no state and no
// title, and cannot tell a cancelled auto-merge from a broken one.
func TestMRCancelAutoMerge_StatusHashIsReadBack(t *testing.T) {
	var reread bool
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == pathMR1+"/cancel_merge_when_pipeline_succeeds":
			testutil.RespondJSON(w, http.StatusOK, `{"status":"success"}`)
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			reread = true
			testutil.RespondJSON(w, http.StatusOK, `{"id":100,"iid":1,"title":"feat: add login","state":"opened","source_branch":"feature/login","target_branch":"develop","merge_when_pipeline_succeeds":false}`)
		default:
			http.NotFound(w, r)
		}
	}))

	out, err := CancelAutoMerge(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("CancelAutoMerge() unexpected error: %v", err)
	}
	if !reread {
		t.Error("the cancel answered no merge request and the handler did not read one back")
	}
	if out.IID != 1 {
		t.Errorf(fmtIIDWant1, out.IID)
	}
	if out.Title != "feat: add login" || out.State != "opened" {
		t.Errorf("CancelAutoMerge() answered %+v, want the merge request the read returned", out)
	}
}

// TestMR_CancelAutoMergeNotAutoMerging verifies MR when cancel auto merge not auto merging.
func TestMR_CancelAutoMergeNotAutoMerging(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusMethodNotAllowed, `{"message":"Method Not Allowed"}`)
	}))

	_, err := CancelAutoMerge(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("CancelAutoMerge() expected error for non-auto-merging MR, got nil")
	}
}

// TestMRCancelAutoMerge_MissingProject verifies MRCancelAutoMerge when missing project.
func TestMRCancelAutoMerge_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := CancelAutoMerge(context.Background(), client, MergeRequestInput{MRIID: 1})
	if err == nil {
		t.Fatal("CancelAutoMerge() expected error for missing project_id, got nil")
	}
}

// The routes an auto-merge cancel can reach, the merge request each answers
// with, and GitLab's refusal of the version endpoint to a fine-grained token
// without Metadata: Read.
const (
	pathVersion             = "/api/v4/version"
	pathCancelAutoMerge     = pathMR1 + "/cancel_auto_merge"
	pathCancelWhenSucceeds  = pathMR1 + "/cancel_merge_when_pipeline_succeeds"
	mrAfterCancelJSON       = `{"id":100,"iid":1,"title":"feat: add login","state":"opened","source_branch":"feature/login","target_branch":"develop","merge_when_pipeline_succeeds":false}`
	versionMetadataRefusal  = `{"error":"insufficient_granular_scope","error_description":"Access denied: This operation requires a fine-grained personal access token with the following instance permissions: [Metadata: Read]."}`
	cancelStatusHashSuccess = `{"status":"success"}`
)

// wantAutoMergeFieldHint is the part of the nothing-to-cancel hint that names
// the field merge_request.get publishes whether an auto-merge is set in.
// GitLab's merge request entity exposes merge_when_pipeline_succeeds, which
// GitLab's model aliases as auto_merge_enabled, and no auto_merge_enabled of
// its own, so a hint naming that sent the model looking for a field no answer
// carries. It is matched with the words around it because the deprecated
// route's path carries the field's name too, and so does every error of it.
const wantAutoMergeFieldHint = "check state and merge_when_pipeline_succeeds"

// autoMergeAnswer is one status and body a stand-in answers with. The zero
// answer is a route the test does not expect, answered not found.
type autoMergeAnswer struct {
	status int
	body   string
}

// write answers r with the answer, or not found when none was set.
func (a autoMergeAnswer) write(w http.ResponseWriter, r *http.Request) {
	if a.status == 0 {
		http.NotFound(w, r)
		return
	}
	testutil.RespondJSON(w, a.status, a.body)
}

// autoMergeStandIn answers every request an auto-merge cancel can send: the
// version endpoint, the route GitLab 19.5 added, the deprecated route and the
// read-back of the merge request, recording each request by method and path.
// It runs on the httptest server's goroutine, so it records under a lock and
// never stops the test.
type autoMergeStandIn struct {
	version, newRoute, oldRoute autoMergeAnswer

	mu   sync.Mutex
	seen []string
}

// ServeHTTP records the request and answers it.
func (s *autoMergeStandIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.seen = append(s.seen, r.Method+" "+r.URL.Path)
	s.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == pathVersion:
		s.version.write(w, r)
	case r.Method == http.MethodPost && r.URL.Path == pathCancelAutoMerge:
		s.newRoute.write(w, r)
	case r.Method == http.MethodPost && r.URL.Path == pathCancelWhenSucceeds:
		s.oldRoute.write(w, r)
	case r.Method == http.MethodGet && r.URL.Path == pathMR1:
		testutil.RespondJSON(w, http.StatusOK, mrAfterCancelJSON)
	default:
		http.NotFound(w, r)
	}
}

// requests returns the requests recorded so far.
func (s *autoMergeStandIn) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.seen)
}

// forget drops what was recorded, so a test can read what one call sent.
func (s *autoMergeStandIn) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = nil
}

// versionAnswer is the version endpoint's answer naming version.
func versionAnswer(version string) autoMergeAnswer {
	return autoMergeAnswer{status: http.StatusOK, body: `{"version":"` + version + `"}`}
}

// TestCancelAutoMerge_NineteenFiveOrLater_PostsToCancelAutoMergeOnly verifies
// the route an instance on 19.5 or later is sent: cancel_auto_merge, which
// answers with the merge request, and nothing else, so the merge request is
// not read back. 19.6.0-pre is what GitLab.com reports, and a prerelease
// counts as the minor it names.
func TestCancelAutoMerge_NineteenFiveOrLater_PostsToCancelAutoMergeOnly(t *testing.T) {
	for _, version := range []string{"19.5.0-ee", "19.6.0-pre"} {
		t.Run(version, func(t *testing.T) {
			standIn := &autoMergeStandIn{
				version:  versionAnswer(version),
				newRoute: autoMergeAnswer{status: http.StatusCreated, body: mrAfterCancelJSON},
			}
			client := testutil.NewTestClient(t, standIn)
			if _, answered := client.ReadVersion(t.Context()); !answered {
				t.Fatal("the stand-in's version was not read")
			}
			standIn.forget()

			out, err := CancelAutoMerge(t.Context(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
			if err != nil {
				t.Fatalf("CancelAutoMerge() error = %v", err)
			}
			if got, want := standIn.requests(), []string{http.MethodPost + " " + pathCancelAutoMerge}; !slices.Equal(got, want) {
				t.Errorf("CancelAutoMerge() sent %q, want %q", got, want)
			}
			if out.IID != 1 || out.Title != "feat: add login" || out.MergeWhenPipelineSucceeds {
				t.Errorf("CancelAutoMerge() answered %+v, want the merge request cancel_auto_merge answered with", out)
			}
		})
	}
}

// TestCancelAutoMerge_NineteenFiveOrLater_EscapesANamespacedProject verifies
// that the request of the handler's own carries a project named by its path
// as one escaped segment, the way client-go's methods send it: GitLab reads an
// unescaped group/project as two segments of the route and answers 404, which
// a numeric project ID, the only kind the other tests send, never shows. The
// escaped path is read off the raw request, since r.URL.Path decodes %2F.
func TestCancelAutoMerge_NineteenFiveOrLater_EscapesANamespacedProject(t *testing.T) {
	const want = "/api/v4/projects/my-group%2Fmy-project/merge_requests/1/cancel_auto_merge"
	var (
		mu   sync.Mutex
		sent []string
	)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathVersion {
			testutil.RespondJSON(w, http.StatusOK, `{"version":"19.5.0-ee"}`)
			return
		}
		mu.Lock()
		sent = append(sent, r.Method+" "+r.URL.EscapedPath())
		mu.Unlock()
		if r.URL.EscapedPath() != want {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusCreated, mrAfterCancelJSON)
	}))

	_, err := CancelAutoMerge(t.Context(), client, MergeRequestInput{ProjectID: "my-group/my-project", MRIID: 1})
	if err != nil {
		t.Fatalf("CancelAutoMerge() error = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if wantSent := []string{http.MethodPost + " " + want}; !slices.Equal(sent, wantSent) {
		t.Errorf("CancelAutoMerge() sent %q, want %q", sent, wantSent)
	}
}

// TestCancelAutoMerge_AClientThatHasNotAsked_ReadsTheVersionFirst verifies a
// client that holds no version, which is what an HTTP pool entry whose tier
// was pinned holds: it reads the version once and then sends the route that
// version names.
func TestCancelAutoMerge_AClientThatHasNotAsked_ReadsTheVersionFirst(t *testing.T) {
	standIn := &autoMergeStandIn{
		version:  versionAnswer("19.5.0-ee"),
		newRoute: autoMergeAnswer{status: http.StatusCreated, body: mrAfterCancelJSON},
	}
	client := testutil.NewTestClient(t, standIn)

	if _, err := CancelAutoMerge(t.Context(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1}); err != nil {
		t.Fatalf("CancelAutoMerge() error = %v", err)
	}
	want := []string{http.MethodGet + " " + pathVersion, http.MethodPost + " " + pathCancelAutoMerge}
	if got := standIn.requests(); !slices.Equal(got, want) {
		t.Errorf("CancelAutoMerge() sent %q, want %q", got, want)
	}
}

// TestCancelAutoMerge_OlderOrUnknownInstance_KeepsTheDeprecatedRoute
// verifies every instance the new route cannot be assumed on: one older than
// 19.5, one whose version endpoint did not answer, and one that refused the
// token the version. Each is sent the deprecated route exactly as before,
// with the read-back of the status hash it answers.
func TestCancelAutoMerge_OlderOrUnknownInstance_KeepsTheDeprecatedRoute(t *testing.T) {
	tests := []struct {
		name    string
		version autoMergeAnswer
	}{
		{name: "19.4.1-ee", version: versionAnswer("19.4.1-ee")},
		{name: "a version endpoint that did not answer", version: autoMergeAnswer{status: http.StatusBadGateway, body: `{"message":"502 Bad Gateway"}`}},
		{name: "a token refused Metadata: Read", version: autoMergeAnswer{status: http.StatusForbidden, body: versionMetadataRefusal}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			standIn := &autoMergeStandIn{
				version:  tt.version,
				oldRoute: autoMergeAnswer{status: http.StatusCreated, body: cancelStatusHashSuccess},
			}
			client := testutil.NewTestClient(t, standIn)

			out, err := CancelAutoMerge(t.Context(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
			if err != nil {
				t.Fatalf("CancelAutoMerge() error = %v", err)
			}
			want := []string{
				http.MethodGet + " " + pathVersion,
				http.MethodPost + " " + pathCancelWhenSucceeds,
				http.MethodGet + " " + pathMR1,
			}
			if got := standIn.requests(); !slices.Equal(got, want) {
				t.Errorf("CancelAutoMerge() sent %q, want %q", got, want)
			}
			if out.IID != 1 || out.Title != "feat: add login" {
				t.Errorf("CancelAutoMerge() answered %+v, want the merge request read back", out)
			}
		})
	}
}

// TestCancelAutoMerge_NewRouteNotFound_FallsBackToDeprecatedRoute verifies
// that a node still serving the old route during a rolling upgrade can cancel
// auto-merge, including the read-back when it returns only its status hash.
func TestCancelAutoMerge_NewRouteNotFound_FallsBackToDeprecatedRoute(t *testing.T) {
	tests := []struct {
		name, body string
		readBack   bool
	}{
		{name: "merge request", body: strings.TrimSuffix(mrAfterCancelJSON, "}") + `,"merge_status":"can_be_merged"}`},
		{name: "status hash", body: cancelStatusHashSuccess, readBack: true},
		{name: "null response", body: "null", readBack: true},
	}
	for _, version := range []string{"19.5.0-ee", "19.6.0-pre", "20.0.0-ee"} {
		for _, tt := range tests {
			t.Run(version+"/"+tt.name, func(t *testing.T) {
				standIn := &autoMergeStandIn{
					version:  versionAnswer(version),
					newRoute: autoMergeAnswer{status: http.StatusNotFound, body: `{"message":"new route unavailable"}`},
					oldRoute: autoMergeAnswer{status: http.StatusCreated, body: tt.body},
				}
				client := testutil.NewTestClient(t, standIn)

				out, err := CancelAutoMerge(t.Context(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
				if err != nil {
					t.Fatalf("CancelAutoMerge() error = %v", err)
				}
				want := []string{
					http.MethodGet + " " + pathVersion,
					http.MethodPost + " " + pathCancelAutoMerge,
					http.MethodPost + " " + pathCancelWhenSucceeds,
				}
				if tt.readBack {
					want = append(want, http.MethodGet+" "+pathMR1)
				}
				if got := standIn.requests(); !slices.Equal(got, want) {
					t.Errorf("CancelAutoMerge() sent %q, want %q", got, want)
				}
				if out.IID != 1 || out.Title != "feat: add login" || out.MergeWhenPipelineSucceeds {
					t.Errorf("CancelAutoMerge() answered %+v, want the canceled merge request", out)
				}
				if !tt.readBack && out.MergeStatus != "can_be_merged" {
					t.Errorf("MergeStatus = %q, want the field captured from the legacy response", out.MergeStatus)
				}
			})
		}
	}
}

// TestCancelAutoMerge_NewRouteRefusals_AreHintedByWhatTheyMean verifies the
// hints of the route 19.5 added, which refuses differently from the old one:
// 409 when the merge request has no auto-merge to cancel, where the old route
// answered a status hash, and 403 to a caller who may not cancel it. A 405 is
// not read as nothing to cancel there. None of these failures permits a retry
// through the deprecated route.
func TestCancelAutoMerge_NewRouteRefusals_AreHintedByWhatTheyMean(t *testing.T) {
	const gitLabSaid = `{"message":"as GitLab said"}`
	tests := []struct {
		name         string
		answer       autoMergeAnswer
		want, reject string
	}{
		{name: "nothing to cancel", answer: autoMergeAnswer{status: http.StatusConflict, body: `{"message":"409 Conflict: Can't cancel the automatic merge"}`}, want: wantAutoMergeFieldHint, reject: hintCancelAutoMergeRefused},
		{name: "a caller without the permission", answer: autoMergeAnswer{status: http.StatusForbidden, body: gitLabSaid}, want: hintCancelAutoMergeRefused, reject: hintNoAutoMergeToCancel},
		{name: "a 405 is not nothing to cancel", answer: autoMergeAnswer{status: http.StatusMethodNotAllowed, body: gitLabSaid}, want: "as GitLab said", reject: hintNoAutoMergeToCancel},
		{name: "unauthorized", answer: autoMergeAnswer{status: http.StatusUnauthorized, body: gitLabSaid}, want: hintCancelAutoMergeRefused, reject: hintNoAutoMergeToCancel},
		{name: "bad request", answer: autoMergeAnswer{status: http.StatusBadRequest, body: gitLabSaid}, want: "as GitLab said", reject: hintNoAutoMergeToCancel},
		{name: "rate limited", answer: autoMergeAnswer{status: http.StatusTooManyRequests, body: gitLabSaid}, want: "as GitLab said", reject: hintNoAutoMergeToCancel},
		{name: "server error", answer: autoMergeAnswer{status: http.StatusInternalServerError, body: gitLabSaid}, want: "as GitLab said", reject: hintNoAutoMergeToCancel},
		{name: "invalid response", answer: autoMergeAnswer{status: http.StatusCreated, body: `{"iid":`}, want: "unexpected EOF", reject: hintVerifyMR},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			standIn := &autoMergeStandIn{version: versionAnswer("19.5.0-ee"), newRoute: tt.answer}
			client := testutil.NewTestClient(t, standIn)

			_, err := CancelAutoMerge(t.Context(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
			if err == nil {
				t.Fatalf("CancelAutoMerge() error = nil, want the %d reported", tt.answer.status)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to carry %q", err, tt.want)
			}
			if strings.Contains(err.Error(), tt.reject) {
				t.Errorf("error = %q, must not carry %q", err, tt.reject)
			}
			want := []string{http.MethodGet + " " + pathVersion, http.MethodPost + " " + pathCancelAutoMerge}
			if got := standIn.requests(); !slices.Equal(got, want) {
				t.Errorf("CancelAutoMerge() sent %q, want %q", got, want)
			}
		})
	}
}

// TestCancelAutoMerge_FallbackRefused_ReportsTheDeprecatedRoutesError
// verifies that a fallback failure is final and retains the old route's
// status-specific hints, including the merge request hint when both are 404.
func TestCancelAutoMerge_FallbackRefused_ReportsTheDeprecatedRoutesError(t *testing.T) {
	tests := []struct {
		name         string
		status       int
		want, reject string
	}{
		{name: "both routes not found", status: http.StatusNotFound, want: hintVerifyMR, reject: hintCancelAutoMergeRefused},
		{name: "permission refused", status: http.StatusForbidden, want: hintCancelAutoMergeRefused, reject: hintNoAutoMergeToCancel},
		{name: "method not allowed", status: http.StatusMethodNotAllowed, want: wantAutoMergeFieldHint, reject: hintVerifyMR},
		{name: "not acceptable", status: http.StatusNotAcceptable, want: wantAutoMergeFieldHint, reject: hintVerifyMR},
		{name: "conflict is not nothing to cancel here", status: http.StatusConflict, want: "legacy route refused", reject: hintNoAutoMergeToCancel},
		{name: "server error", status: http.StatusInternalServerError, want: "legacy route refused", reject: hintVerifyMR},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			standIn := &autoMergeStandIn{
				version:  versionAnswer("19.5.0-ee"),
				newRoute: autoMergeAnswer{status: http.StatusNotFound, body: `{"message":"new route unavailable"}`},
				oldRoute: autoMergeAnswer{status: tt.status, body: `{"message":"legacy route refused"}`},
			}
			client := testutil.NewTestClient(t, standIn)

			_, err := CancelAutoMerge(t.Context(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
			if !toolutil.IsHTTPStatus(err, tt.status) {
				t.Fatalf("CancelAutoMerge() error = %v, want status %d", err, tt.status)
			}
			if !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), tt.reject) {
				t.Errorf("error = %q, want %q and not %q", err, tt.want, tt.reject)
			}
			want := []string{
				http.MethodGet + " " + pathVersion,
				http.MethodPost + " " + pathCancelAutoMerge,
				http.MethodPost + " " + pathCancelWhenSucceeds,
			}
			if got := standIn.requests(); !slices.Equal(got, want) {
				t.Errorf("CancelAutoMerge() sent %q, want %q", got, want)
			}
		})
	}
}

// TestCancelAutoMerge_FallbackReadBackFails_ReportsTheReadError verifies
// that a successful legacy cancel never hides a failure to read its result.
func TestCancelAutoMerge_FallbackReadBackFails_ReportsTheReadError(t *testing.T) {
	standIn := &autoMergeStandIn{
		version:  versionAnswer("19.5.0-ee"),
		newRoute: autoMergeAnswer{status: http.StatusNotFound, body: `{"message":"new route unavailable"}`},
		oldRoute: autoMergeAnswer{status: http.StatusCreated, body: cancelStatusHashSuccess},
	}
	var readBack atomic.Int64
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1 {
			readBack.Add(1)
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"read-back refused"}`)
			return
		}
		standIn.ServeHTTP(w, r)
	}))

	_, err := CancelAutoMerge(t.Context(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if !toolutil.IsHTTPStatus(err, http.StatusForbidden) || !strings.HasPrefix(err.Error(), "mrGet:") || !strings.Contains(err.Error(), "read-back refused") {
		t.Fatalf("CancelAutoMerge() error = %v, want the read-back error", err)
	}
	if got := readBack.Load(); got != 1 {
		t.Errorf("read-back called %d times, want 1", got)
	}
	if got, want := standIn.requests(), []string{http.MethodGet + " " + pathVersion, http.MethodPost + " " + pathCancelAutoMerge, http.MethodPost + " " + pathCancelWhenSucceeds}; !slices.Equal(got, want) {
		t.Errorf("CancelAutoMerge() sent %q before read-back, want %q", got, want)
	}
}

// TestCancelAutoMerge_Fallback_PreservesTheProjectAndIID verifies that neither
// retry nor read-back loses an escaped project or a non-default IID, and that
// the read-back asks for the merge request with no option.
func TestCancelAutoMerge_Fallback_PreservesTheProjectAndIID(t *testing.T) {
	const mrPath = "/api/v4/projects/parent%2Fteam%25name%2Fproject/merge_requests/42"
	var (
		mu   sync.Mutex
		sent []string
	)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sent = append(sent, r.Method+" "+r.URL.EscapedPath())
		mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathVersion:
			testutil.RespondJSON(w, http.StatusOK, `{"version":"19.5.0-ee"}`)
		case r.Method == http.MethodPost && r.URL.EscapedPath() == mrPath+"/cancel_auto_merge":
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"new route unavailable"}`)
		case r.Method == http.MethodPost && r.URL.EscapedPath() == mrPath+"/cancel_merge_when_pipeline_succeeds":
			testutil.RespondJSON(w, http.StatusCreated, cancelStatusHashSuccess)
		case r.Method == http.MethodGet && r.URL.EscapedPath() == mrPath:
			if r.URL.RawQuery != "" {
				t.Errorf("read-back query = %q, want none", r.URL.RawQuery)
			}
			testutil.RespondJSON(w, http.StatusOK, `{"iid":42,"title":"requested merge request","merge_when_pipeline_succeeds":false,"merge_status":"can_be_merged"}`)
		default:
			http.NotFound(w, r)
		}
	}))

	out, err := CancelAutoMerge(t.Context(), client, MergeRequestInput{
		ProjectID: "parent/team%name/project", MRIID: 42,
	})
	if err != nil {
		t.Fatalf("CancelAutoMerge() error = %v", err)
	}
	if out.IID != 42 || out.Title != "requested merge request" || out.MergeWhenPipelineSucceeds || out.MergeStatus != "can_be_merged" {
		t.Errorf("CancelAutoMerge() answered %+v, want the requested merge request", out)
	}
	want := []string{
		http.MethodGet + " " + pathVersion,
		http.MethodPost + " " + mrPath + "/cancel_auto_merge",
		http.MethodPost + " " + mrPath + "/cancel_merge_when_pipeline_succeeds",
		http.MethodGet + " " + mrPath,
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(sent, want) {
		t.Errorf("CancelAutoMerge() sent %q, want %q", sent, want)
	}
}

// TestCancelAutoMerge_Fallback_CarriesCancellationThroughEveryRequest verifies
// that abandoning either the fallback POST or its read-back stops that request
// rather than finishing a cancel after the caller has gone away.
func TestCancelAutoMerge_Fallback_CarriesCancellationThroughEveryRequest(t *testing.T) {
	for _, path := range []string{pathCancelWhenSucceeds, pathMR1} {
		t.Run(path, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			standIn := &autoMergeStandIn{
				version:  versionAnswer("19.5.0-ee"),
				newRoute: autoMergeAnswer{status: http.StatusNotFound, body: `{"message":"new route unavailable"}`},
				oldRoute: autoMergeAnswer{status: http.StatusCreated, body: cancelStatusHashSuccess},
			}
			var arrived, heldOut atomic.Bool
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != path {
					standIn.ServeHTTP(w, r)
					return
				}
				arrived.Store(true)
				_, _ = io.Copy(io.Discard, r.Body)
				cancel()
				timer := time.NewTimer(5 * time.Second)
				defer timer.Stop()
				select {
				case <-r.Context().Done():
				case <-timer.C:
					heldOut.Store(true)
					standIn.ServeHTTP(w, r)
				}
			}))
			t.Cleanup(func() {
				if heldOut.Load() {
					t.Error("request did not carry the caller's context")
				}
			})

			_, err := CancelAutoMerge(ctx, client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("CancelAutoMerge() error = %v, want context.Canceled", err)
			}
			if !arrived.Load() {
				t.Errorf("request to %s was never sent", path)
			}
		})
	}
}

// TestCancelAutoMerge_MovedProjectOldPath_IsNotNothingToCancel verifies that a
// cancel naming a moved project by its old path, which GitLab refuses with
// 405, is told to retry with the ID on both routes. The deprecated route's
// page documents 405 as nothing to cancel, so the handler hinted that the
// merge request was merged, closed or never set to auto-merge, none of which
// GitLab had looked at.
//
// The stand-in refuses the route the version names under the old path, the
// one request GitLab refuses this way, and answers anything else not found,
// so a cancel that named the project another way would not read as refused.
// The path is read escaped, since r.URL.Path decodes the %2F of the segment.
func TestCancelAutoMerge_MovedProjectOldPath_IsNotNothingToCancel(t *testing.T) {
	const oldPathMR = "/api/v4/projects/e2e-group%2Fold-name/merge_requests/1/"
	tests := []struct {
		name, version, route string
	}{
		{name: "the deprecated route", version: "19.4.1-ee", route: "cancel_merge_when_pipeline_succeeds"},
		{name: "cancel_auto_merge", version: "19.5.0-ee", route: "cancel_auto_merge"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var refused atomic.Bool
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == pathVersion:
					testutil.RespondJSON(w, http.StatusOK, `{"version":"`+tt.version+`"}`)
				case r.Method == http.MethodPost && r.URL.EscapedPath() == oldPathMR+tt.route:
					refused.Store(true)
					testutil.RespondJSON(w, http.StatusMethodNotAllowed, movedProjectBody)
				default:
					http.NotFound(w, r)
				}
			}))

			_, err := CancelAutoMerge(t.Context(), client, MergeRequestInput{ProjectID: "e2e-group/old-name", MRIID: 1})
			if err == nil {
				t.Fatal("CancelAutoMerge() error = nil, want the 405 reported")
			}
			if !refused.Load() {
				t.Fatalf("CancelAutoMerge() never sent POST %s%s, so GitLab's refusal was not what it read: %v", oldPathMR, tt.route, err)
			}
			if !strings.Contains(err.Error(), wantMovedProjectRetry) {
				t.Errorf("error = %q, want it to name the retry with the ID", err)
			}
			if strings.Contains(err.Error(), hintNoAutoMergeToCancel) {
				t.Errorf("error = %q, must not say there was nothing to cancel", err)
			}
		})
	}
}

// TestCancelAutoMerge_VersionUnknown_TheVersionReadCarriesTheCallersContext
// verifies that the read of the version, the first request a client holding
// none sends, carries the caller's context, so an abandoned call ends there:
// the read is abandoned with it, and the cancel after it is never sent.
func TestCancelAutoMerge_VersionUnknown_TheVersionReadCarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"version":"19.5.0-ee"}`)
	})

	_, err := CancelAutoMerge(ctx, client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("CancelAutoMerge() error = %v, want context.Canceled", err)
	}
}

// TestCancelAutoMergeRoute_CarriesTheCallersContext verifies the request
// cancel_auto_merge is sent as carries the caller's context. It is called
// directly because through the handler it is never the first request on a client
// that holds no version.
func TestCancelAutoMergeRoute_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, mrAfterCancelJSON)
	})

	_, err := cancelAutoMergeRoute(ctx, client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelAutoMergeRoute() error = %v, want context.Canceled", err)
	}
}

// ---------------------------------------------------------------------------
// Subscribe / Unsubscribe tests
// ---------------------------------------------------------------------------.

// TestMRSubscribe_Success verifies MRSubscribe when success.
func TestMRSubscribe_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/subscribe" {
			testutil.RespondJSON(w, http.StatusOK, `{"iid":1,"title":"Test MR","state":"opened","subscribed":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Subscribe(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Subscribe() unexpected error: %v", err)
	}
	if !out.Subscribed {
		t.Error("Subscribe() out.Subscribed = false, want true")
	}
}

// TestMRSubscribe_MissingProject verifies MRSubscribe when missing project.
func TestMRSubscribe_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Subscribe(context.Background(), client, MergeRequestInput{MRIID: 1})
	if err == nil {
		t.Fatal("Subscribe() expected error for missing project_id")
	}
}

// TestMRUnsubscribe_Success verifies MRUnsubscribe when success.
func TestMRUnsubscribe_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/unsubscribe" {
			testutil.RespondJSON(w, http.StatusOK, `{"iid":1,"title":"Test MR","state":"opened","subscribed":false}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Unsubscribe(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Unsubscribe() unexpected error: %v", err)
	}
	if out.Subscribed {
		t.Error("Unsubscribe() out.Subscribed = true, want false")
	}
}

// TestMRUnsubscribe_MissingProject verifies MRUnsubscribe when missing project.
func TestMRUnsubscribe_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Unsubscribe(context.Background(), client, MergeRequestInput{MRIID: 1})
	if err == nil {
		t.Fatal("Unsubscribe() expected error for missing project_id")
	}
}

// ---------------------------------------------------------------------------
// Time Tracking tests
// ---------------------------------------------------------------------------.

// timeStatsResponse identifies the time stats response constant used by this package.
const timeStatsResponse = `{"human_time_estimate":"3h","human_total_time_spent":"1h30m","time_estimate":10800,"total_time_spent":5400}`

// TestMRSetTimeEstimate_Success verifies MRSetTimeEstimate when success.
func TestMRSetTimeEstimate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/time_estimate" {
			testutil.RespondJSON(w, http.StatusOK, timeStatsResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := SetTimeEstimate(context.Background(), client, SetTimeEstimateInput{ProjectID: testProjectID, MRIID: 1, Duration: "3h"})
	if err != nil {
		t.Fatalf("SetTimeEstimate() unexpected error: %v", err)
	}
	if out.TimeEstimate != 10800 {
		t.Errorf("TimeEstimate = %d, want 10800", out.TimeEstimate)
	}
	if out.HumanTimeEstimate != "3h" {
		t.Errorf("HumanTimeEstimate = %q, want %q", out.HumanTimeEstimate, "3h")
	}
}

// TestMRSetTimeEstimate_MissingDuration verifies MRSetTimeEstimate when missing duration.
func TestMRSetTimeEstimate_MissingDuration(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := SetTimeEstimate(context.Background(), client, SetTimeEstimateInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("SetTimeEstimate() expected error for missing duration")
	}
}

// TestMRResetTimeEstimate_Success verifies MRResetTimeEstimate when success.
func TestMRResetTimeEstimate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/reset_time_estimate" {
			testutil.RespondJSON(w, http.StatusOK, `{"human_time_estimate":"","human_total_time_spent":"1h30m","time_estimate":0,"total_time_spent":5400}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ResetTimeEstimate(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("ResetTimeEstimate() unexpected error: %v", err)
	}
	if out.TimeEstimate != 0 {
		t.Errorf("TimeEstimate = %d, want 0", out.TimeEstimate)
	}
}

// TestMRAddSpentTime_Success verifies MRAddSpentTime when success.
func TestMRAddSpentTime_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/add_spent_time" {
			testutil.RespondJSON(w, http.StatusCreated, timeStatsResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := AddSpentTime(context.Background(), client, AddSpentTimeInput{ProjectID: testProjectID, MRIID: 1, Duration: "1h30m", Summary: "code review"})
	if err != nil {
		t.Fatalf("AddSpentTime() unexpected error: %v", err)
	}
	if out.TotalTimeSpent != 5400 {
		t.Errorf("TotalTimeSpent = %d, want 5400", out.TotalTimeSpent)
	}
}

// TestMRAddSpentTime_MissingDuration verifies MRAddSpentTime when missing duration.
func TestMRAddSpentTime_MissingDuration(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := AddSpentTime(context.Background(), client, AddSpentTimeInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("AddSpentTime() expected error for missing duration")
	}
}

// TestMRResetSpentTime_Success verifies MRResetSpentTime when success.
func TestMRResetSpentTime_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/reset_spent_time" {
			testutil.RespondJSON(w, http.StatusOK, `{"human_time_estimate":"3h","human_total_time_spent":"","time_estimate":10800,"total_time_spent":0}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ResetSpentTime(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("ResetSpentTime() unexpected error: %v", err)
	}
	if out.TotalTimeSpent != 0 {
		t.Errorf("TotalTimeSpent = %d, want 0", out.TotalTimeSpent)
	}
}

// TestMRGetTimeStats_Success verifies MRGetTimeStats when success.
func TestMRGetTimeStats_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1+"/time_stats" {
			testutil.RespondJSON(w, http.StatusOK, timeStatsResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetTimeStats(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("GetTimeStats() unexpected error: %v", err)
	}
	if out.TimeEstimate != 10800 {
		t.Errorf("TimeEstimate = %d, want 10800", out.TimeEstimate)
	}
	if out.TotalTimeSpent != 5400 {
		t.Errorf("TotalTimeSpent = %d, want 5400", out.TotalTimeSpent)
	}
}

// TestMRGetTimeStats_MissingProject verifies MRGetTimeStats when missing project.
func TestMRGetTimeStats_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetTimeStats(context.Background(), client, MergeRequestInput{MRIID: 1})
	if err == nil {
		t.Fatal("GetTimeStats() expected error for missing project_id")
	}
}

// ---------------------------------------------------------------------------
// MRIID validation tests — ensures all functions reject merge_request_iid <= 0
// ---------------------------------------------------------------------------.

// TestMRIIDRequired_Validation verifies that all functions requiring merge_request_iid
// return an error when MRIID is 0 (the zero value when the parameter is
// missing or has the wrong name in meta-tool dispatch).
func TestMRIIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("API should not be called when MRIID is 0")
		http.NotFound(w, nil)
	}))

	ctx := context.Background()
	pid := toolutil.StringOrInt(testProjectID)
	const wantSubstr = "merge_request_iid"

	t.Run("Get", func(t *testing.T) {
		_, err := Get(ctx, client, GetInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Update", func(t *testing.T) {
		_, err := Update(ctx, client, UpdateInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Merge", func(t *testing.T) {
		_, err := Merge(ctx, client, MergeInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Approve", func(t *testing.T) {
		_, err := Approve(ctx, client, ApproveInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Unapprove", func(t *testing.T) {
		_, err := Unapprove(ctx, client, UnapproveInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Commits", func(t *testing.T) {
		_, err := Commits(ctx, client, CommitsInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Pipelines", func(t *testing.T) {
		_, err := Pipelines(ctx, client, PipelinesInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Delete", func(t *testing.T) {
		err := Delete(ctx, client, DeleteInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Rebase", func(t *testing.T) {
		_, err := Rebase(ctx, client, RebaseInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Participants", func(t *testing.T) {
		_, err := Participants(ctx, client, ParticipantsInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Reviewers", func(t *testing.T) {
		_, err := Reviewers(ctx, client, ParticipantsInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("CreatePipeline", func(t *testing.T) {
		_, err := CreatePipeline(ctx, client, CreatePipelineInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("IssuesClosed", func(t *testing.T) {
		_, err := IssuesClosed(ctx, client, IssuesClosedInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("CancelAutoMerge", func(t *testing.T) {
		_, err := CancelAutoMerge(ctx, client, MergeRequestInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Subscribe", func(t *testing.T) {
		_, err := Subscribe(ctx, client, MergeRequestInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Unsubscribe", func(t *testing.T) {
		_, err := Unsubscribe(ctx, client, MergeRequestInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("SetTimeEstimate", func(t *testing.T) {
		_, err := SetTimeEstimate(ctx, client, SetTimeEstimateInput{ProjectID: pid, MRIID: 0, Duration: "1h"})
		assertContains(t, err, wantSubstr)
	})
	t.Run("ResetTimeEstimate", func(t *testing.T) {
		_, err := ResetTimeEstimate(ctx, client, MergeRequestInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("AddSpentTime", func(t *testing.T) {
		_, err := AddSpentTime(ctx, client, AddSpentTimeInput{ProjectID: pid, MRIID: 0, Duration: "1h"})
		assertContains(t, err, wantSubstr)
	})
	t.Run("ResetSpentTime", func(t *testing.T) {
		_, err := ResetSpentTime(ctx, client, MergeRequestInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("GetTimeStats", func(t *testing.T) {
		_, err := GetTimeStats(ctx, client, MergeRequestInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("RelatedIssues", func(t *testing.T) {
		_, err := RelatedIssues(ctx, client, RelatedIssuesInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("CreateTodo", func(t *testing.T) {
		_, err := CreateTodo(ctx, client, CreateTodoInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("CreateDependency", func(t *testing.T) {
		// A valid blocking ID, so only the merge_request_iid guard can
		// refuse: the refusal of a missing blocking merge request names
		// blocking_merge_request_iid, which carries the same substring.
		_, err := CreateDependency(ctx, client, DependencyInput{ProjectID: pid, MRIID: 0, BlockingMergeRequestID: 1})
		assertContains(t, err, "merge_request_iid is required")
	})
	t.Run("DeleteDependency", func(t *testing.T) {
		err := DeleteDependency(ctx, client, DeleteDependencyInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("GetDependencies", func(t *testing.T) {
		_, err := GetDependencies(ctx, client, GetDependenciesInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
}

// assertContains is a test helper that verifies err is non-nil and its
// message contains the expected substring.
func assertContains(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), substr) {
		t.Errorf("error %q should contain %q", err.Error(), substr)
	}
}

// TestMRCreate_LabelAndStatusBranches verifies Create forwards labels and
// returns status-specific hints for conflict and bad request responses.
func TestMRCreate_LabelAndStatusBranches(t *testing.T) {
	t.Run("labels", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != pathMRs {
				http.NotFound(w, r)
				return
			}
			testutil.RespondJSON(w, http.StatusCreated, mrJSONMinimalMR)
		}))
		_, err := Create(context.Background(), client, CreateInput{
			ProjectID:    testProjectID,
			SourceBranch: testBranchFeat,
			TargetBranch: testBranchMain,
			Title:        testMRTitle,
			Labels:       testLabels,
		})
		if err != nil {
			t.Fatalf("Create() unexpected error: %v", err)
		}
	})

	t.Run("conflict", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusConflict, `{"message":"branch already has a merge request"}`)
		}))
		_, err := Create(context.Background(), client, CreateInput{ProjectID: testProjectID, SourceBranch: testBranchFeat, TargetBranch: testBranchMain, Title: testMRTitle})
		assertContains(t, err, "source_branch filter")
	})

	t.Run("bad request", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"source branch is invalid"}`)
		}))
		_, err := Create(context.Background(), client, CreateInput{ProjectID: testProjectID, SourceBranch: testBranchFeat, TargetBranch: testBranchMain, Title: testMRTitle})
		assertContains(t, err, "branch.list")
	})
}

// TestMRGenericErrorBranches verifies non-specialized API errors use generic wrappers.
func TestMRGenericErrorBranches(t *testing.T) {
	tests := []struct {
		name string
		fn   func(*testing.T)
	}{
		{"get", func(t *testing.T) {
			t.Helper()
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusForbidden, `{"message":"forbidden"}`)
			}))
			_, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, MRIID: 1})
			assertContains(t, err, "forbidden")
		}},
		{"list", func(t *testing.T) {
			t.Helper()
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"project not found"}`)
			}))
			_, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
			assertContains(t, err, "project.get")
		}},
		{"delete", func(t *testing.T) {
			t.Helper()
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
			}))
			err := Delete(context.Background(), client, DeleteInput{ProjectID: testProjectID, MRIID: 1})
			assertContains(t, err, "404")
		}},
		{"rebase", func(t *testing.T) {
			t.Helper()
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
			}))
			_, err := Rebase(context.Background(), client, RebaseInput{ProjectID: testProjectID, MRIID: 1})
			assertContains(t, err, "404")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.fn)
	}
}

// TestBuildUpdateOpts_LabelBranches verifies label update options are populated.
func TestBuildUpdateOpts_LabelBranches(t *testing.T) {
	opts, _, err := buildUpdateOpts(UpdateInput{Labels: []string{testLabelBug, "critical"}, AddLabels: []string{"security"}})
	if err != nil {
		t.Fatalf("buildUpdateOpts() error = %v", err)
	}
	if opts.Labels == nil || len(*opts.Labels) != 2 {
		t.Fatalf("Labels = %#v, want two labels", opts.Labels)
	}
	if opts.AddLabels == nil || len(*opts.AddLabels) != 1 {
		t.Fatalf("AddLabels = %#v, want one label", opts.AddLabels)
	}
}

// TestMRStatusHintBranches verifies remaining status-specific handler hints.
func TestMRStatusHintBranches(t *testing.T) {
	t.Run("list group not found", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"group not found"}`)
		}))
		_, err := ListGroup(context.Background(), client, ListGroupInput{GroupID: "99"})
		assertContains(t, err, "group.get")
	})

	t.Run("reviewers missing project", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
		}))
		_, err := Reviewers(context.Background(), client, ParticipantsInput{MRIID: 1})
		assertContains(t, err, "project_id")
	})

	t.Run("unapprove not found", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
		}))
		_, err := Unapprove(context.Background(), client, UnapproveInput{ProjectID: testProjectID, MRIID: 1})
		assertContains(t, err, "merge_request.approve")
	})

	t.Run("create pipeline forbidden", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"forbidden"}`)
		}))
		_, err := CreatePipeline(context.Background(), client, CreatePipelineInput{ProjectID: testProjectID, MRIID: 1})
		assertContains(t, err, "Developer")
	})

	t.Run("create pipeline bad request", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"invalid pipeline"}`)
		}))
		_, err := CreatePipeline(context.Background(), client, CreatePipelineInput{ProjectID: testProjectID, MRIID: 1})
		assertContains(t, err, "template.lint")
	})

	t.Run("create pipeline not found", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
		}))
		_, err := CreatePipeline(context.Background(), client, CreatePipelineInput{ProjectID: testProjectID, MRIID: 1})
		assertContains(t, err, "merge_request.get")
	})

	t.Run("cancel auto merge not found", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
		}))
		_, err := CancelAutoMerge(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
		assertContains(t, err, "merge_request.get")
	})
}

// TestMRPaginationBranches verifies list-like MR helpers forward pagination.
func TestMRPaginationBranches(t *testing.T) {
	t.Run("commits", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == pathMR1+"/commits" {
				testutil.AssertQueryParam(t, r, "page", "3")
				testutil.AssertQueryParam(t, r, "per_page", "7")
				testutil.RespondJSON(w, http.StatusOK, `[]`)
				return
			}
			http.NotFound(w, r)
		}))
		_, err := Commits(context.Background(), client, CommitsInput{ProjectID: testProjectID, MRIID: 1, Page: 3, PerPage: 7})
		if err != nil {
			t.Fatalf("Commits() unexpected error: %v", err)
		}
	})

	t.Run("issues closed", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == pathMR1+"/closes_issues" {
				testutil.AssertQueryParam(t, r, "page", "2")
				testutil.AssertQueryParam(t, r, "per_page", "5")
				testutil.RespondJSON(w, http.StatusOK, `[]`)
				return
			}
			http.NotFound(w, r)
		}))
		_, err := IssuesClosed(context.Background(), client, IssuesClosedInput{ProjectID: testProjectID, MRIID: 1, Page: 2, PerPage: 5})
		if err != nil {
			t.Fatalf("IssuesClosed() unexpected error: %v", err)
		}
	})

	t.Run("related issues", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == pathMR1+"/related_issues" {
				testutil.AssertQueryParam(t, r, "page", "4")
				testutil.AssertQueryParam(t, r, "per_page", "9")
				testutil.RespondJSON(w, http.StatusOK, `[]`)
				return
			}
			http.NotFound(w, r)
		}))
		_, err := RelatedIssues(context.Background(), client, RelatedIssuesInput{ProjectID: testProjectID, MRIID: 1, Page: 4, PerPage: 9})
		if err != nil {
			t.Fatalf("RelatedIssues() unexpected error: %v", err)
		}
	})
}

// TestMRDependencyStatusBranches verifies dependency endpoint status-specific hints.
func TestMRDependencyStatusBranches(t *testing.T) {
	t.Run("create forbidden", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"forbidden"}`)
		}))
		_, err := CreateDependency(context.Background(), client, DependencyInput{ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestID: 100})
		assertContains(t, err, "Premium")
	})

	t.Run("create not found", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
		}))
		_, err := CreateDependency(context.Background(), client, DependencyInput{ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestID: 100})
		assertContains(t, err, "blocking_merge_request_id")
	})

	t.Run("get not found", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
		}))
		_, err := GetDependencies(context.Background(), client, GetDependenciesInput{ProjectID: testProjectID, MRIID: 1})
		assertContains(t, err, "merge_request.get")
	})
}

// TestDiagnoseMergeBlocker_Branches verifies merge blocker diagnostics for nil,
// field-derived, and generic merge request states.
func TestDiagnoseMergeBlocker_Branches(t *testing.T) {
	assertContains(t, diagnoseMergeBlocker(1, nil, io.EOF), "mrMerge")
	assertContains(t, diagnoseMergeBlocker(1, &gl.MergeRequest{
		Draft:                       true,
		HasConflicts:                true,
		BlockingDiscussionsResolved: false,
		State:                       "closed",
		MergeError:                  "pipeline failed",
	}, io.EOF), "pipeline failed")
	assertContains(t, diagnoseMergeBlocker(1, &gl.MergeRequest{
		DetailedMergeStatus:         "mergeable",
		BlockingDiscussionsResolved: true,
		State:                       "opened",
	}, io.EOF), "mrMerge")
}

// ---------------------------------------------------------------------------
// ProjectPath extraction tests
// ---------------------------------------------------------------------------.

// TestOutput_ProjectPathFromReferences verifies that ProjectPath is correctly
// extracted from the GitLab References.Full field (format: "group/project!IID").
func TestOutput_ProjectPathFromReferences(t *testing.T) {
	tests := []struct {
		name     string
		json     string
		wantPath string
	}{
		{
			name:     "full reference with group",
			json:     `{"id":1,"iid":1,"state":"opened","references":{"full":"mygroup/myproject!1"}}`,
			wantPath: "mygroup/myproject",
		},
		{
			name:     "full reference with nested groups",
			json:     `{"id":2,"iid":5,"state":"merged","references":{"full":"org/team/myproject!5"}}`,
			wantPath: "org/team/myproject",
		},
		{
			name:     "no references",
			json:     `{"id":3,"iid":10,"state":"opened"}`,
			wantPath: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.json)
			}))
			out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, MRIID: 1})
			if err != nil {
				t.Fatalf("Get() unexpected error: %v", err)
			}
			if got := ProjectPath(out); got != tt.wantPath {
				t.Errorf("ProjectPath = %q, want %q", got, tt.wantPath)
			}
		})
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

const (
	// testProjectID identifies the test project ID constant used by this package.
	testProjectID = "42"
	// testFeatureBranch identifies the test feature branch constant used by this package.
	testFeatureBranch = "feature/login"
	// testCreatedAt identifies the test created at constant used by this package.
	testCreatedAt = "2026-01-01T00:00:00Z"
	// testMRWebURL identifies the test MR web URL constant used by this package.
	testMRWebURL = "https://gitlab.example.com/mr/1"
	// testMRTitle identifies the test MR title constant used by this package.
	testMRTitle = "feat: login"
	// testBlockerTitle identifies the test blocker title constant used by this package.
	testBlockerTitle = "Blocker MR"
	// testStateOpened identifies the test state opened constant used by this package.
	testStateOpened = "opened"
	// testStateMerged identifies the test state merged constant used by this package.
	testStateMerged = "merged"
	// testStatePending identifies the test state pending constant used by this package.
	testStatePending = "pending"
	// testStateActive identifies the test state active constant used by this package.
	testStateActive = "active"
	// testLabelBug identifies the test label bug constant used by this package.
	testLabelBug = "bug"
	// testLabelWontfix identifies the test label wontfix constant used by this package.
	testLabelWontfix = "wontfix"
	// testBranchMain identifies the test branch main constant used by this package.
	testBranchMain = "main"
	// testBranchFeat identifies the test branch feat constant used by this package.
	testBranchFeat = "feat"
	// testBranchFeatA identifies the test branch feat a constant used by this package.
	testBranchFeatA = "feat/a"
	// testAuthorAlice identifies the test author alice constant used by this package.
	testAuthorAlice = "alice"
	// testAuthorBob identifies the test author bob constant used by this package.
	testAuthorBob = "bob"
	// testAuthorCarol identifies the test author carol constant used by this package.
	testAuthorCarol = "carol"
	// testActionMarked identifies the test action marked constant used by this package.
	testActionMarked = "marked"
	// testTargetTypeMR identifies the test target type MR constant used by this package.
	testTargetTypeMR = "MergeRequest"
	// testDepTitleA identifies the test dep title a constant used by this package.
	testDepTitleA = "Dep A"
	// testMilestoneV1 identifies the test milestone v 1 constant used by this package.
	testMilestoneV1 = "v1.0"
	// testVersion identifies the test version constant used by this package.
	testVersion = "0.0.1"
	// testSHAAbc identifies the test SHA abc constant used by this package.
	testSHAAbc = "abc123"
	// pathSuffixBlocks identifies the path suffix blocks constant used by this package.
	pathSuffixBlocks = "/blocks"
	// fmtIIDWant identifies the fmt IID want constant used by this package.
	fmtIIDWant = "IID = %d, want 1"
	// testDate20260101 identifies the test date 20260101 constant used by this package.
	testDate20260101 = "2026-01-01"
)

// testLabels is the label-name slice used by this package for label input fields.
var testLabels = []string{testLabelBug, "critical"}

// ---------------------------------------------------------------------------
// Format*Markdown tests
// ---------------------------------------------------------------------------.

// The guidance sections the merge request formatters close with, written once
// so the whole-output expectations below name them rather than repeating them.
const (
	cardHints = "\n---\n💡 **Next steps:**\n" +
		"- Use action 'mr_review.changes_get' to see the diff of this merge request\n" +
		"- Use action 'mr_review.discussion_list' to see its review threads\n" +
		"- Use action 'merge_request.pipelines' to check its CI status\n" +
		"- Use action 'merge_request.approve' to approve it\n" +
		"- Use action 'merge_request.merge' to merge it\n"
	listHints = "\n---\n💡 **Next steps:**\n" + preserveLinksHint +
		"- Use action 'merge_request.get' to see one merge request in full\n" +
		"- Use action 'merge_request.create' to open a new merge request\n" +
		"- Use action 'mr_review.changes_get' to review a merge request's diff\n"
	preserveLinksHint = "- When presenting these results, always include the clickable links from the table so the user can navigate to GitLab\n"
)

// TestFormatMarkdown_Populated verifies the whole rendering of a merge request
// card, including the four conditions it never used to show: a locked
// discussion refuses every comment, an auto-merge is already scheduled, a
// rebase is running, and a merge error is why the last attempt failed.
func TestFormatMarkdown_Populated(t *testing.T) {
	got := FormatMarkdown(Output{
		IID: 1, Title: "feat: new login", State: testStateOpened,
		SourceBranch: testFeatureBranch, TargetBranch: testBranchMain,
		DetailedMergeStatus: "can_be_merged", Draft: true, HasConflicts: true,
		Author:    &toolutil.MergeRequestAuthorOutput{Username: testAuthorAlice},
		Assignees: []*toolutil.BasicUserOutput{{Username: testAuthorBob}, {Username: testAuthorCarol}},
		Reviewers: []*toolutil.BasicUserOutput{{Username: "dave"}}, Labels: []string{testLabelBug, "enhancement"},
		CreatedAt: testCreatedAt, UserNotesCount: 5,
		Description: "Full description here", WebURL: testMRWebURL,
		References:                &toolutil.ReferencesOutput{Full: "group/proj!1"},
		Milestone:                 &toolutil.MRMilestoneOutput{Title: testMilestoneV1},
		Pipeline:                  &toolutil.PipelineInfoOutput{ID: 9, Status: "running", WebURL: "https://gitlab.example.com/p/9"},
		ChangesCount:              "3",
		DiscussionLocked:          true,
		MergeWhenPipelineSucceeds: true,
		RebaseInProgress:          true,
		MergeError:                "Merge conflict",
	})
	want := "## 🟢 📝 MR !1: feat: new login\n\n" +
		"- **Project**: group/proj\n" +
		"- **State**: 🟢 opened\n" +
		"- 📝 **Draft merge request**\n" +
		"- **Source**: feature/login\n" +
		"- **Target**: main\n" +
		"- **Merge Status**: can_be_merged\n" +
		"- ⚠️ **Has conflicts**\n" +
		"- **Author**: @alice\n" +
		"- **Assignees**: @bob, @carol\n" +
		"- **Reviewers**: @dave\n" +
		"- **Milestone**: v1.0\n" +
		"- **Labels**: bug, enhancement\n" +
		"- **Pipeline**: [#9](https://gitlab.example.com/p/9) 🔵 running\n" +
		"- **Changes**: 3 files\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **Comments**: 5\n" +
		"- ⚠️ **Discussion locked**\n" +
		"- 🔄 **Auto-merge set (merges when the pipeline succeeds)**\n" +
		"- 🔄 **Rebase in progress**\n" +
		"- **Merge Error**: Merge conflict\n" +
		"- **URL**: <" + testMRWebURL + ">\n" +
		"- **Description**: Full description here\n" + cardHints
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatMarkdown_Empty verifies that a zero merge request shows no label
// with nothing after it: the heading, and the guidance, and nothing else.
func TestFormatMarkdown_Empty(t *testing.T) {
	want := "## ❓ MR !0\n" + cardHints
	if got := FormatMarkdown(Output{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatMarkdown_Merged verifies that a merged merge request names who
// merged it and when, and a closed one who closed it, which is the one pair of
// rows the state decides.
func TestFormatMarkdown_Merged(t *testing.T) {
	got := FormatMarkdown(Output{
		IID: 2, Title: "done", State: testStateMerged,
		MergeUser: &toolutil.BasicUserOutput{Username: testAuthorBob}, MergedAt: "2026-02-03T04:05:06Z",
	})
	want := "## 🟣 MR !2: done\n\n" +
		"- **State**: 🟣 merged\n" +
		"- **Merged By**: @bob\n" +
		"- **Merged**: 3 Feb 2026 04:05 UTC\n" + cardHints
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatListMarkdown_Populated verifies the whole rendering of a merge
// request listing: the IID carries the link, the draft marker rides on the
// title, and the state carries its glyph.
func TestFormatListMarkdown_Populated(t *testing.T) {
	got := FormatListMarkdown(ListOutput{
		MergeRequests: []Output{
			{IID: 1, Title: "MR1", State: testStateOpened, Draft: true, Author: &toolutil.MergeRequestAuthorOutput{Username: testAuthorAlice}, SourceBranch: "a", TargetBranch: "b"},
			{IID: 2, Title: "MR2", State: testStateMerged, Author: &toolutil.MergeRequestAuthorOutput{Username: testAuthorBob}, SourceBranch: "c", TargetBranch: "d"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2},
	})
	want := "## Merge Requests (2)\n\n" +
		"| IID | Title | State | Author | Project | Source -> Target |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| !1 | MR1 📝 | 🟢 opened | @alice |  | a -> b |\n" +
		"| !2 | MR2 | 🟣 merged | @bob |  | c -> d |\n" +
		"\n2 items total\n" + listHints
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatListMarkdown_Empty verifies that a project with no merge request
// renders the one-sentence empty message and no heading counting zero.
func TestFormatListMarkdown_Empty(t *testing.T) {
	want := "No merge requests found.\n"
	if got := FormatListMarkdown(ListOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatApproveMarkdown_Populated verifies the whole rendering of the
// approval status as an Enterprise Edition instance answers it: the flag is a
// glyph rather than the bare "true" the %v this replaced printed, and the
// approvals required and left follow the rows every edition gets.
func TestFormatApproveMarkdown_Populated(t *testing.T) {
	want := "## MR Approval Status\n\n" +
		"- **Approved**: ✅\n" +
		"- **Approvals Given**: 1\n" +
		"- **You Approved**: ✅\n" +
		"- **You Can Approve**: ❌\n" +
		"- **Approved By**: [@alice](https://gitlab.example.com/alice) (1 Jan 2026 00:00 UTC), @bob\n" +
		"- **Approvals Required**: 2\n" +
		"- **Approvals Left**: 0\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'merge_request.merge' to merge this merge request\n" +
		"- Use action 'merge_request.get' to see its full details\n"
	got := FormatApproveMarkdown(ApproveOutput{
		Approved: true, ApprovedBy: 1, UserHasApproved: true,
		ApprovalsRequired: new(int64(2)), ApprovalsLeft: new(int64(0)),
		ApprovedByUsers: []ApproverOutput{
			{User: &toolutil.UserBasicOutput{Username: testAuthorAlice, WebURL: "https://gitlab.example.com/alice"}, ApprovedAt: "2026-01-01T00:00:00Z"},
			{},
			{User: &toolutil.UserBasicOutput{Username: testAuthorBob}},
		},
	})
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatApproveMarkdown_Empty verifies that an unapproved merge request
// renders the approvals given at zero, since zero is an answer there, and no
// approvals required, which a Community Edition answer does not send and
// the card once printed as a zero all the same.
func TestFormatApproveMarkdown_Empty(t *testing.T) {
	want := "## MR Approval Status\n\n" +
		"- **Approved**: ❌\n" +
		"- **Approvals Given**: 0\n" +
		"- **You Approved**: ❌\n" +
		"- **You Can Approve**: ❌\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'merge_request.approval_state' to see each approval rule and whether it is satisfied\n" +
		"- Use action 'merge_request.get' to see its full details\n"
	if got := FormatApproveMarkdown(ApproveOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatApproveMarkdown_NextSteps verifies that the next steps follow the
// approval state rather than the action that produced it, since one card
// answers both the approve and the unapprove: a merge is offered only while
// the merge request reads approved, the rules otherwise, and an approval only
// to a caller who may give one and has not.
func TestFormatApproveMarkdown_NextSteps(t *testing.T) {
	const (
		merge   = "- Use action 'merge_request.merge' to merge this merge request\n"
		rules   = "- Use action 'merge_request.approval_state' to see each approval rule and whether it is satisfied\n"
		approve = "- Use action 'merge_request.approve' to approve this merge request\n"
		details = "- Use action 'merge_request.get' to see its full details\n"
	)
	cases := []struct {
		name string
		in   ApproveOutput
		want string
	}{
		{
			name: "withdrawn and approved by nobody, offers the rules and the approval back",
			in:   ApproveOutput{UserCanApprove: true},
			want: rules + approve + details,
		},
		{
			name: "withdrawn while another approval still holds, offers the merge and the approval back",
			in:   ApproveOutput{Approved: true, ApprovedBy: 1, UserCanApprove: true},
			want: merge + approve + details,
		},
		{
			name: "given and still short of the rules, offers the rules and no second approval",
			in:   ApproveOutput{ApprovedBy: 1, UserHasApproved: true, UserCanApprove: true},
			want: rules + details,
		},
		{
			name: "given and enough, offers the merge and no second approval",
			in:   ApproveOutput{Approved: true, ApprovedBy: 1, UserHasApproved: true, UserCanApprove: true},
			want: merge + details,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatApproveMarkdown(tc.in)
			_, steps, found := strings.Cut(got, "💡 **Next steps:**\n")
			if !found {
				t.Fatalf("rendered %q carries no next steps", got)
			}
			if steps != tc.want {
				t.Errorf("next steps =\n%q\nwant\n%q", steps, tc.want)
			}
		})
	}
}

// TestFormatCommitsMarkdown_Populated verifies the whole rendering of the
// commits of a merge request.
//
// The two hint lines name their actions through the constants the formatter
// reads rather than spelling them out. Spelled out, this test pinned
// "commit.get", and since the formatter said the same thing it was green on an
// invention: there is no commit domain, a single commit being read through
// repository.commit_get. Whether those constants are real actions is a
// question this package cannot answer; action_specs_catalog_test.go puts every
// ID this package publishes to the catalog.
func TestFormatCommitsMarkdown_Populated(t *testing.T) {
	got := FormatCommitsMarkdown(CommitsOutput{
		Commits: []commits.Output{
			{ShortID: "abc1234", Title: "feat: add login", AuthorName: "Alice", CommittedDate: testDate20260101, WebURL: "https://gitlab.example.com/c/abc1234"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	})
	want := "## MR Commits (1)\n\n" +
		"| Short ID | Title | Author | Date |\n" +
		"| --- | --- | --- | --- |\n" +
		"| [abc1234](https://gitlab.example.com/c/abc1234) | feat: add login | Alice | 1 Jan 2026 |\n" +
		"\n1 items total\n" +
		"\n---\n💡 **Next steps:**\n" + preserveLinksHint +
		"- Use action '" + actionCommitGet + "' to view one of these commits\n" +
		"- Use action '" + actionChangesGet + "' to review the combined diff\n"
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatCommitsMarkdown_Empty verifies the empty-commits message.
func TestFormatCommitsMarkdown_Empty(t *testing.T) {
	want := "No commits found.\n"
	if got := FormatCommitsMarkdown(CommitsOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatPipelinesMarkdown_Populated verifies the whole rendering of a merge
// request's pipelines, each status carrying its glyph.
func TestFormatPipelinesMarkdown_Populated(t *testing.T) {
	got := FormatPipelinesMarkdown(PipelinesOutput{
		Pipelines: []pipelines.Output{{ID: 10, Status: "success", Source: "push", Ref: testBranchMain}},
	})
	want := "## MR Pipelines (1)\n\n" +
		"| ID | Status | Source | Ref |\n" +
		"| --- | --- | --- | --- |\n" +
		"| #10 | ✅ success | push | main |\n" +
		"\n---\n💡 **Next steps:**\n" + preserveLinksHint +
		"- Use action 'pipeline.get' to view one pipeline's details\n" +
		"- Use action 'job.list' to see its job statuses\n"
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// firstOfTwoPages is the pagination block of the first page of a two-row list
// read one row at a time, which is what a page that is not the whole list
// looks like to a formatter.
var firstOfTwoPages = toolutil.PaginationOutput{Page: 1, PerPage: 1, TotalItems: 2, TotalPages: 2, NextPage: 2, HasMore: true}

// TestFormatPipelinesMarkdown_APageOfALongerList verifies that a page which is
// not the whole list says so: the total in the heading, the page between the
// heading and the table, and the pagination line before the next steps.
func TestFormatPipelinesMarkdown_APageOfALongerList(t *testing.T) {
	got := FormatPipelinesMarkdown(PipelinesOutput{
		Pipelines:  []pipelines.Output{{ID: 10, Status: "success", Source: "push", Ref: testBranchMain}},
		Pagination: firstOfTwoPages,
	})
	want := "## MR Pipelines (2)\n\n" +
		"Showing 1 of 2 results (page 1 of 2)\n\n" +
		"| ID | Status | Source | Ref |\n" +
		"| --- | --- | --- | --- |\n" +
		"| #10 | ✅ success | push | main |\n" +
		"\nPage 1 of 2 | 2 items total | 1 per page\n" +
		"\n---\n💡 **Next steps:**\n" + preserveLinksHint +
		"- Use action 'pipeline.get' to view one pipeline's details\n" +
		"- Use action 'job.list' to see its job statuses\n"
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatPipelinesMarkdown_Empty verifies the empty-pipelines message.
func TestFormatPipelinesMarkdown_Empty(t *testing.T) {
	want := "No pipelines found.\n"
	if got := FormatPipelinesMarkdown(PipelinesOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// rebaseHints is the guidance section a rebase result closes with.
const rebaseHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'merge_request.get' to check whether the rebase has finished\n" +
	"- Use action 'merge_request.merge' to merge once it has\n"

// TestFormatRebaseMarkdown_InProgress verifies the whole rendering of a rebase
// that is still running.
func TestFormatRebaseMarkdown_InProgress(t *testing.T) {
	want := "## 🔄 Rebase in progress\n\n" +
		"- **Rebase in progress**: ✅\n\n" +
		"The rebase has been initiated and is currently running.\n" + rebaseHints
	if got := FormatRebaseMarkdown(RebaseOutput{RebaseInProgress: true}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatRebaseMarkdown_Completed verifies the whole rendering of a rebase
// that has finished.
func TestFormatRebaseMarkdown_Completed(t *testing.T) {
	want := "## ✅ Rebase completed\n\n" +
		"- **Rebase in progress**: ❌\n\n" +
		"The rebase has finished successfully.\n" + rebaseHints
	if got := FormatRebaseMarkdown(RebaseOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatParticipantsMarkdown_Populated verifies the whole rendering of the
// participants of a merge request, each username an "@handle".
func TestFormatParticipantsMarkdown_Populated(t *testing.T) {
	got := FormatParticipantsMarkdown(ParticipantsOutput{
		Participants: []ParticipantOutput{
			{ID: 1, Username: testAuthorAlice, Name: "Alice A", State: testStateActive},
			{ID: 2, Username: testAuthorBob, Name: "Bob B", State: "blocked", Locked: true},
		},
	})
	want := "## MR Participants (2)\n\n" +
		"| ID | Username | Name | State | Locked |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| 1 | @alice | Alice A | active | ❌ |\n" +
		"| 2 | @bob | Bob B | blocked | ✅ |\n" +
		"\n---\n💡 **Next steps:**\n" + preserveLinksHint +
		"- Use action 'merge_request.get' to view the merge request\n" +
		"- Use action 'mr_review.note_create' to notify these participants\n"
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatParticipantsMarkdown_APageOfALongerList verifies that a page of
// participants which is not the whole list says so, in the heading, above the
// table and before the next steps.
func TestFormatParticipantsMarkdown_APageOfALongerList(t *testing.T) {
	got := FormatParticipantsMarkdown(ParticipantsOutput{
		Participants: []ParticipantOutput{{ID: 1, Username: testAuthorAlice, Name: "Alice A", State: testStateActive}},
		Pagination:   firstOfTwoPages,
	})
	want := "## MR Participants (2)\n\n" +
		"Showing 1 of 2 results (page 1 of 2)\n\n" +
		"| ID | Username | Name | State | Locked |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| 1 | @alice | Alice A | active | ❌ |\n" +
		"\nPage 1 of 2 | 2 items total | 1 per page\n" +
		"\n---\n💡 **Next steps:**\n" + preserveLinksHint +
		"- Use action 'merge_request.get' to view the merge request\n" +
		"- Use action 'mr_review.note_create' to notify these participants\n"
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatParticipantsMarkdown_Empty verifies the empty-participants message.
func TestFormatParticipantsMarkdown_Empty(t *testing.T) {
	want := "No participants found.\n"
	if got := FormatParticipantsMarkdown(ParticipantsOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatReviewersMarkdown_Populated verifies the whole rendering of the
// reviewers of a merge request.
func TestFormatReviewersMarkdown_Populated(t *testing.T) {
	got := FormatReviewersMarkdown(ReviewersOutput{
		Reviewers: []ReviewerOutput{
			{ID: 10, Username: testAuthorCarol, Name: "Carol C", State: testStateActive, Review: "reviewed", CreatedAt: "2026-03-01T10:00:00Z"},
		},
	})
	want := "## MR Reviewers (1)\n\n" +
		"| ID | Username | Name | Review State | Assigned At |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| 10 | @carol | Carol C | reviewed | 1 Mar 2026 10:00 UTC |\n" +
		"\n---\n💡 **Next steps:**\n" + preserveLinksHint +
		"- Use action 'merge_request.update' to add or change reviewers\n" +
		"- Use action 'merge_request.approve' to approve the merge request\n"
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatReviewersMarkdown_APageOfALongerList verifies that a page of
// reviewers which is not the whole list says so, in the heading, above the
// table and before the next steps.
func TestFormatReviewersMarkdown_APageOfALongerList(t *testing.T) {
	got := FormatReviewersMarkdown(ReviewersOutput{
		Reviewers: []ReviewerOutput{
			{ID: 10, Username: testAuthorCarol, Name: "Carol C", State: testStateActive, Review: "reviewed", CreatedAt: "2026-03-01T10:00:00Z"},
		},
		Pagination: firstOfTwoPages,
	})
	want := "## MR Reviewers (2)\n\n" +
		"Showing 1 of 2 results (page 1 of 2)\n\n" +
		"| ID | Username | Name | Review State | Assigned At |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| 10 | @carol | Carol C | reviewed | 1 Mar 2026 10:00 UTC |\n" +
		"\nPage 1 of 2 | 2 items total | 1 per page\n" +
		"\n---\n💡 **Next steps:**\n" + preserveLinksHint +
		"- Use action 'merge_request.update' to add or change reviewers\n" +
		"- Use action 'merge_request.approve' to approve the merge request\n"
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatReviewersMarkdown_Empty verifies the empty-reviewers message.
func TestFormatReviewersMarkdown_Empty(t *testing.T) {
	want := "No reviewers found.\n"
	if got := FormatReviewersMarkdown(ReviewersOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatIssuesClosedMarkdown_Populated verifies the whole rendering of the
// issues a merge would close, through the issue table both issue listings share.
func TestFormatIssuesClosedMarkdown_Populated(t *testing.T) {
	got := FormatIssuesClosedMarkdown(IssuesClosedOutput{
		Issues: []issues.BasicOutput{
			{IID: 5, Title: "Bug fix", State: testStateOpened, Author: &toolutil.IssueUserOutput{Username: testAuthorAlice}, Labels: []string{testLabelBug}},
		},
		ExternalIssues: []ExternalIssueOutput{{Title: "External Issue PROJ-7", ID: "PROJ-7"}},
		Pagination:     toolutil.PaginationOutput{TotalItems: 2},
	})
	want := "## Issues Closed on Merge (2)\n\n" +
		"| IID | Title | State | Author | Labels |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| #5 | Bug fix | 🟢 opened | @alice | bug |\n" +
		"| PROJ-7 | External Issue PROJ-7 |  |  |  |\n" +
		"\n2 items total\n" +
		"\n---\n💡 **Next steps:**\n" + preserveLinksHint +
		"- Use action 'issue.get' to view one of these issues\n" +
		"- Use action 'merge_request.merge' to merge and close them\n"
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatIssuesClosedMarkdown_Empty verifies the empty message.
func TestFormatIssuesClosedMarkdown_Empty(t *testing.T) {
	want := "No issues that would be closed on merge found.\n"
	if got := FormatIssuesClosedMarkdown(IssuesClosedOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// createPipelineHints is the guidance section a created pipeline closes with.
const createPipelineHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'pipeline.get' to check the pipeline's progress\n" +
	"- Use action 'job.list' to monitor its job statuses\n"

// TestFormatCreatePipelineMarkdown verifies the whole rendering of the pipeline
// a merge request just created.
func TestFormatCreatePipelineMarkdown(t *testing.T) {
	got := FormatCreatePipelineMarkdown(CreatePipelineOutput{
		ID: 500, Status: testStatePending, Source: "merge_request_event", Ref: testFeatureBranch,
		SHA: testSHAAbc, WebURL: "https://gitlab.example.com/pipelines/500",
	})
	want := "## 🟡 Pipeline #500 Created\n\n" +
		"- **ID**: 500\n" +
		"- **Status**: 🟡 pending\n" +
		"- **Source**: merge_request_event\n" +
		"- **Ref**: feature/login\n" +
		"- **SHA**: `abc123`\n" +
		"- **URL**: <https://gitlab.example.com/pipelines/500>\n" +
		createPipelineHints
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatCreatePipelineMarkdown_Minimal verifies that a pipeline GitLab sent
// nothing optional for shows no label with nothing after it.
func TestFormatCreatePipelineMarkdown_Minimal(t *testing.T) {
	want := "## 🆕 Pipeline #1 Created\n\n" +
		"- **ID**: 1\n" +
		"- **Status**: 🆕 created\n" + createPipelineHints
	if got := FormatCreatePipelineMarkdown(CreatePipelineOutput{ID: 1, Status: "created"}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// timeStatsHints is the guidance section the time tracking card closes with.
const timeStatsHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'merge_request.time_estimate_set' to set the estimate\n" +
	"- Use action 'merge_request.spent_time_add' to log time spent\n"

// TestFormatTimeStatsMarkdown_Populated verifies the whole rendering of the
// time tracking card: the two durations GitLab renders for a reader and the two
// counts of seconds they are computed from.
func TestFormatTimeStatsMarkdown_Populated(t *testing.T) {
	got := FormatTimeStatsMarkdown(TimeStatsOutput{
		HumanTimeEstimate: "3h", HumanTotalTimeSpent: "1h30m",
		TimeEstimate: 10800, TotalTimeSpent: 5400,
	})
	want := "## Time Tracking Stats\n\n" +
		"- **Estimate**: 3h\n" +
		"- **Spent**: 1h30m\n" +
		"- **Estimate (seconds)**: 10800\n" +
		"- **Spent (seconds)**: 5400\n" + timeStatsHints
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatTimeStatsMarkdown_Empty verifies that a merge request nobody has
// tracked time on says so in words rather than leaving the rows blank.
func TestFormatTimeStatsMarkdown_Empty(t *testing.T) {
	want := "## Time Tracking Stats\n\n" +
		"- **Estimate**: not set\n" +
		"- **Spent**: none\n" +
		"- **Estimate (seconds)**: 0\n" +
		"- **Spent (seconds)**: 0\n" + timeStatsHints
	if got := FormatTimeStatsMarkdown(TimeStatsOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatRelatedIssuesMarkdown_Populated verifies the whole rendering of the
// issues a merge request references.
func TestFormatRelatedIssuesMarkdown_Populated(t *testing.T) {
	got := FormatRelatedIssuesMarkdown(RelatedIssuesOutput{
		Issues: []issues.BasicOutput{
			{IID: 10, Title: "Related bug", State: testStateOpened, Author: &toolutil.IssueUserOutput{Username: testAuthorAlice}, Labels: []string{testLabelBug, "critical"}},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	})
	want := "## Related Issues (1)\n\n" +
		"| IID | Title | State | Author | Labels |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| #10 | Related bug | 🟢 opened | @alice | bug, critical |\n" +
		"\n1 items total\n" +
		"\n---\n💡 **Next steps:**\n" + preserveLinksHint +
		"- Use action 'issue.get' to view one issue's details\n" +
		"- Use action 'merge_request.related_issues' to list them again after the merge request changes\n"
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatRelatedIssuesMarkdown_TrackerIssuesOnly verifies that a merge
// request whose only related issues are in an external tracker is rendered as
// a table of them rather than as an empty answer, each named by the tracker's
// identifier.
func TestFormatRelatedIssuesMarkdown_TrackerIssuesOnly(t *testing.T) {
	got := FormatRelatedIssuesMarkdown(RelatedIssuesOutput{
		ExternalIssues: []ExternalIssueOutput{{Title: "External Issue PROJ-7", ID: "PROJ-7"}},
	})
	want := "## Related Issues (1)\n\n" +
		"| IID | Title | State | Author | Labels |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| PROJ-7 | External Issue PROJ-7 |  |  |  |\n" +
		"\n---\n💡 **Next steps:**\n" + preserveLinksHint +
		"- Use action 'issue.get' to view one issue's details\n" +
		"- Use action 'merge_request.related_issues' to list them again after the merge request changes\n"
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatRelatedIssuesMarkdown_Empty verifies the empty message.
func TestFormatRelatedIssuesMarkdown_Empty(t *testing.T) {
	want := "No related issues found.\n"
	if got := FormatRelatedIssuesMarkdown(RelatedIssuesOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// todoHints is the guidance section a created to-do closes with.
const todoHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'merge_request.get' to view the merge request this is about\n" +
	"- Use action 'user.todo_mark_done' to mark this todo as completed\n"

// TestFormatCreateTodoMarkdown_Populated verifies the whole rendering of the
// to-do a merge request just created.
func TestFormatCreateTodoMarkdown_Populated(t *testing.T) {
	got := FormatCreateTodoMarkdown(CreateTodoOutput{
		ID: 42, ActionName: testActionMarked, TargetType: testTargetTypeMR,
		TargetTitle: testMRTitle, TargetURL: testMRWebURL,
		Author: &toolutil.UserBasicOutput{Username: testAuthorAlice, WebURL: "https://gitlab.example.com/alice"},
		Body:   "Review this", State: testStatePending, UpdatedAt: "2026-01-02T03:04:05Z",
	})
	want := "## Todo #42\n\n" +
		"- **ID**: 42\n" +
		"- **Action**: marked\n" +
		"- **Target Type**: MergeRequest\n" +
		"- **Target**: " + testMRTitle + "\n" +
		"- **Author**: [@alice](https://gitlab.example.com/alice)\n" +
		"- **Body**: Review this\n" +
		"- **State**: pending\n" +
		"- **Updated**: 2 Jan 2026 03:04 UTC\n" +
		"- **URL**: <" + testMRWebURL + ">\n" + todoHints
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatCreateTodoMarkdown_Empty verifies that a zero to-do shows only the
// one field whose zero is an answer.
func TestFormatCreateTodoMarkdown_Empty(t *testing.T) {
	want := "## Todo #0\n\n- **ID**: 0\n" + todoHints
	if got := FormatCreateTodoMarkdown(CreateTodoOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatListMarkdown_ClickableMRLinks verifies that the MR list
// renders IIDs as clickable Markdown links [!IID](weburl).
func TestFormatListMarkdown_ClickableMRLinks(t *testing.T) {
	md := FormatListMarkdown(ListOutput{
		MergeRequests: []Output{
			{
				IID: 7, Title: "MR7", State: testStateOpened, Author: &toolutil.MergeRequestAuthorOutput{Username: testAuthorAlice},
				WebURL: "https://gitlab.example.com/mr/7", SourceBranch: "a", TargetBranch: "b",
			},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	})
	if !strings.Contains(md, "[!7](https://gitlab.example.com/mr/7)") {
		t.Errorf("expected clickable MR link, got:\n%s", md)
	}
}

// TestFormatMarkdown_ClickableURL verifies that the MR detail view
// renders the URL as a clickable Markdown link [url](url).
func TestFormatMarkdown_ClickableURL(t *testing.T) {
	md := FormatMarkdown(Output{
		IID: 3, Title: "test", State: testStateOpened,
		WebURL: "https://gitlab.example.com/mr/3",
	})
	if !strings.Contains(md, "<https://gitlab.example.com/mr/3>") {
		t.Errorf("expected clickable URL in detail, got:\n%s", md)
	}
}

// TestFormatCreatePipelineMarkdown_ClickableURL verifies the created pipeline
// markdown renders the URL as a clickable link.
func TestFormatCreatePipelineMarkdown_ClickableURL(t *testing.T) {
	md := FormatCreatePipelineMarkdown(CreatePipelineOutput{
		ID: 500, Status: testStatePending,
		WebURL: "https://gitlab.example.com/pipelines/500",
	})
	if !strings.Contains(md, "<https://gitlab.example.com/pipelines/500>") {
		t.Errorf("expected clickable pipeline URL, got:\n%s", md)
	}
}

// TestFormatCreateTodoMarkdown_ClickableURL verifies the created todo
// markdown renders the TargetURL as a clickable link.
func TestFormatCreateTodoMarkdown_ClickableURL(t *testing.T) {
	md := FormatCreateTodoMarkdown(CreateTodoOutput{
		ID: 42, ActionName: testActionMarked, TargetType: testTargetTypeMR,
		TargetTitle: testMRTitle, TargetURL: "https://gitlab.example.com/todo/42",
		State: testStatePending,
	})
	if !strings.Contains(md, "<https://gitlab.example.com/todo/42>") {
		t.Errorf("expected clickable todo URL, got:\n%s", md)
	}
}

// dependencyHints is the guidance section a dependency card closes with.
const dependencyHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'merge_request.get' to view either merge request in full\n" +
	"- Use action 'merge_request.dependencies_list' to list the dependencies of this merge request\n"

// TestFormatDependencyMarkdown_Populated verifies the whole rendering of one
// dependency, with the blocking merge request as a nested object under its
// label rather than as rows of its own.
func TestFormatDependencyMarkdown_Populated(t *testing.T) {
	got := FormatDependencyMarkdown(DependencyOutput{
		ID: 1,
		BlockingMergeRequest: &BlockingMergeRequestOutput{
			ID: 100, IID: 10, Title: testBlockerTitle, State: testStateOpened,
			SourceBranch: testBranchFeatA, TargetBranch: testBranchMain,
			WebURL: "https://gitlab.example.com/mr/10",
		},
	})
	want := "## MR Dependency #1\n\n" +
		"- **ID**: 1\n" +
		"- **Blocking MR**:\n" +
		"  - **Reference**: [!10](https://gitlab.example.com/mr/10)\n" +
		"  - **ID**: 100\n" +
		"  - **Title**: " + testBlockerTitle + "\n" +
		"  - **State**: 🟢 opened\n" +
		"  - **Source**: " + testBranchFeatA + "\n" +
		"  - **Target**: main\n" + dependencyHints
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatDependencyMarkdown_Empty verifies that a dependency GitLab sent no
// merge request for opens no empty nested object.
func TestFormatDependencyMarkdown_Empty(t *testing.T) {
	want := "## MR Dependency #0\n\n- **ID**: 0\n" + dependencyHints
	if got := FormatDependencyMarkdown(DependencyOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatDependencyMarkdown_BlockedEnd verifies that the other end of a
// dependency — the merge request this one blocks, which client-go does not
// model and the capture reads (ADR-0021) — is rendered when GitLab sends it.
func TestFormatDependencyMarkdown_BlockedEnd(t *testing.T) {
	got := FormatDependencyMarkdown(DependencyOutput{
		ID: 2, ProjectID: 42,
		BlockedMergeRequest: &BlockingMergeRequestOutput{ID: 7, IID: 3, Title: "Waits on it", State: testStateOpened},
	})
	want := "## MR Dependency #2\n\n" +
		"- **ID**: 2\n" +
		"- **Project ID**: 42\n" +
		"- **Blocked MR**:\n" +
		"  - **Reference**: !3\n" +
		"  - **ID**: 7\n" +
		"  - **Title**: Waits on it\n" +
		"  - **State**: 🟢 opened\n" + dependencyHints
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatDependenciesMarkdown_Populated verifies the whole rendering of the
// dependency listing, each blocker linked by its reference.
func TestFormatDependenciesMarkdown_Populated(t *testing.T) {
	got := FormatDependenciesMarkdown(DependenciesOutput{
		Dependencies: []DependencyOutput{
			{ID: 1, BlockingMergeRequest: &BlockingMergeRequestOutput{IID: 10, Title: testDepTitleA, State: testStateOpened}},
			{ID: 2, BlockingMergeRequest: &BlockingMergeRequestOutput{IID: 20, Title: "Dep B", State: testStateMerged}},
		},
	})
	want := "## MR Dependencies (2)\n\n" +
		"| ID | Blocking MR | Title | State |\n" +
		"| --- | --- | --- | --- |\n" +
		"| 1 | !10 | Dep A | 🟢 opened |\n" +
		"| 2 | !20 | Dep B | 🟣 merged |\n" +
		"\n---\n💡 **Next steps:**\n" + preserveLinksHint +
		"- Use action 'merge_request.get' to view a blocking merge request\n" +
		"- Use action 'merge_request.merge' to merge a blocker to clear the dependency\n"
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatDependenciesMarkdown_APageOfALongerList verifies that a page
// which is not the whole list says so: the total in the heading, the page
// between the heading and the table, and the pagination line before the next
// steps.
func TestFormatDependenciesMarkdown_APageOfALongerList(t *testing.T) {
	got := FormatDependenciesMarkdown(DependenciesOutput{
		Dependencies: []DependencyOutput{
			{ID: 1, BlockingMergeRequest: &BlockingMergeRequestOutput{IID: 10, Title: testDepTitleA, State: testStateOpened}},
		},
		Pagination: toolutil.PaginationOutput{Page: 1, PerPage: 1, TotalItems: 2, TotalPages: 2, NextPage: 2, HasMore: true},
	})
	want := "## MR Dependencies (2)\n\n" +
		"Showing 1 of 2 results (page 1 of 2)\n\n" +
		"| ID | Blocking MR | Title | State |\n" +
		"| --- | --- | --- | --- |\n" +
		"| 1 | !10 | Dep A | 🟢 opened |\n" +
		"\nPage 1 of 2 | 2 items total | 1 per page\n" +
		"\n---\n💡 **Next steps:**\n" + preserveLinksHint +
		"- Use action 'merge_request.get' to view a blocking merge request\n" +
		"- Use action 'merge_request.merge' to merge a blocker to clear the dependency\n"
	if got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatDependenciesMarkdown_Empty verifies the empty message.
func TestFormatDependenciesMarkdown_Empty(t *testing.T) {
	want := "No dependencies found.\n"
	if got := FormatDependenciesMarkdown(DependenciesOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// ---------------------------------------------------------------------------
// RelatedIssues handler tests
// ---------------------------------------------------------------------------.

// TestRelatedIssues_Success verifies RelatedIssues when success.
func TestRelatedIssues_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1+"/related_issues" {
			testutil.RespondJSONWithPagination(w, http.StatusOK,
				`[{"id":10,"iid":5,"title":"Related issue","state":"opened","author":{"username":"alice"},"labels":["bug"],"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-02T00:00:00Z","web_url":"http://issue/5","project_id":42}]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := RelatedIssues(context.Background(), client, RelatedIssuesInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("RelatedIssues() unexpected error: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf("RelatedIssues() returned %d issues, want 1", len(out.Issues))
	}
	if out.Issues[0].Title != "Related issue" {
		t.Errorf("issue Title = %q, want %q", out.Issues[0].Title, "Related issue")
	}
	if out.Issues[0].IID != 5 {
		t.Errorf("issue IID = %d, want 5", out.Issues[0].IID)
	}
}

// TestRelatedIssues_MissingProject verifies RelatedIssues when missing project.
func TestRelatedIssues_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := RelatedIssues(context.Background(), client, RelatedIssuesInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestRelatedIssues_CancelledContext verifies RelatedIssues when cancelled context.
func TestRelatedIssues_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := RelatedIssues(ctx, client, RelatedIssuesInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("RelatedIssues() expected error for canceled context, got nil")
	}
}

// TestRelatedIssues_APIError verifies RelatedIssues when API error.
func TestRelatedIssues_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"error":"server error"}`)
	}))
	_, err := RelatedIssues(context.Background(), client, RelatedIssuesInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("RelatedIssues() expected error for API failure, got nil")
	}
}

// ---------------------------------------------------------------------------
// CreateTodo handler tests
// ---------------------------------------------------------------------------.

// TestCreateTodo_Success verifies CreateTodo when success.
func TestCreateTodo_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/todo" {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":42,"action_name":"marked","target_type":"MergeRequest",
				"target":{"title":"feat: login"},
				"target_url":"https://gitlab.example.com/mr/1",
				"state":"pending",
				"project":{"name":"my-project"},
				"created_at":"2026-03-01T10:00:00Z"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("CreateTodo() unexpected error: %v", err)
	}
	if out.ID != 42 {
		t.Errorf("out.ID = %d, want 42", out.ID)
	}
	if out.ActionName != testActionMarked {
		t.Errorf("out.ActionName = %q, want %q", out.ActionName, testActionMarked)
	}
	if out.TargetType != testTargetTypeMR {
		t.Errorf("out.TargetType = %q, want %q", out.TargetType, testTargetTypeMR)
	}
	if out.TargetTitle != testMRTitle {
		t.Errorf("out.TargetTitle = %q, want %q", out.TargetTitle, testMRTitle)
	}
	if out.State != testStatePending {
		t.Errorf("out.State = %q, want %q", out.State, testStatePending)
	}
	if out.ProjectName != "my-project" {
		t.Errorf("out.ProjectName = %q, want %q", out.ProjectName, "my-project")
	}
	if out.CreatedAt == "" {
		t.Error("out.CreatedAt should not be empty")
	}
}

// TestCreateTodo_TheAuthorBodyAndUpdateTime_ReachTheOutput verifies three
// keys of the to-do the route sends: its author, whole, with the two
// UserBasic keys BasicUser lacks read off the captured answer, its body, and
// the instant it last changed, which client-go's Todo decodes as of v3.20.0.
func TestCreateTodo_TheAuthorBodyAndUpdateTime_ReachTheOutput(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"action_name":"marked","target_type":"MergeRequest",
			"author":{"id":2,"username":"u3","public_email":"p4@example.com","name":"N5","state":"active","locked":true,
				"avatar_url":"https://gitlab.example.com/a/6","web_url":"https://gitlab.example.com/u/7"},
			"body":"Body 8","state":"pending","updated_at":"2026-09-10T11:12:13Z"}`)
	}))

	out, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("CreateTodo() unexpected error: %v", err)
	}
	want := CreateTodoOutput{
		ID: 1, ActionName: testActionMarked, TargetType: testTargetTypeMR,
		Author: &toolutil.UserBasicOutput{
			ID: 2, Username: "u3", PublicEmail: "p4@example.com", Name: "N5", State: "active", Locked: true,
			AvatarURL: "https://gitlab.example.com/a/6", WebURL: "https://gitlab.example.com/u/7",
		},
		Body: "Body 8", State: testStatePending, UpdatedAt: "2026-09-10T11:12:13Z",
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("CreateTodo() = %+v, want %+v", out, want)
	}
}

// TestCreateTodo_AnAnswerTheCaptureCannotHold_IsAnError verifies that a to-do
// whose author's locked flag is not a boolean fails the call rather than
// losing the key: client-go's BasicUser has no field for it, so only the
// captured read refuses.
func TestCreateTodo_AnAnswerTheCaptureCannotHold_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"author":{"id":2,"locked":"yes"}}`)
	}))

	_, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil || !strings.Contains(err.Error(), "mrCreateTodo") || !strings.Contains(err.Error(), "decode the captured response") {
		t.Fatalf("CreateTodo() error = %v, want the operation's error for the capture's decode failure", err)
	}
}

// TestCreateTodo_MissingProject verifies CreateTodo when missing project.
func TestCreateTodo_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := CreateTodo(context.Background(), client, CreateTodoInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestCreateTodo_CancelledContext verifies CreateTodo when cancelled context.
func TestCreateTodo_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := CreateTodo(ctx, client, CreateTodoInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("CreateTodo() expected error for canceled context, got nil")
	}
}

// TestCreateTodo_APIError verifies CreateTodo when API error.
func TestCreateTodo_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"error":"forbidden"}`)
	}))
	_, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("CreateTodo() expected error for API failure, got nil")
	}
}

// TestCreateTodo_AlreadyExists verifies CreateTodo when GitLab returns 304 for an existing todo.
func TestCreateTodo_AlreadyExists(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestMethod(t, r, http.MethodPost)
		if r.URL.Path != pathMR1+"/todo" {
			t.Errorf("path = %s, want %s", r.URL.Path, pathMR1+"/todo")
			http.Error(w, "path, want", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNotModified)
	}))

	_, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("CreateTodo() expected error for existing todo, got nil")
	}
	if !strings.Contains(err.Error(), "pending todo") {
		t.Fatalf("CreateTodo() error = %v, want pending todo hint", err)
	}
	if !strings.Contains(err.Error(), "HTTP 304") {
		t.Fatalf("CreateTodo() error = %v, want HTTP 304 context", err)
	}
}

// ---------------------------------------------------------------------------
// CreateDependency handler tests
// ---------------------------------------------------------------------------.

// TestCreateDependency_Success verifies CreateDependency when success.
func TestCreateDependency_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+pathSuffixBlocks {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":1,"project_id":42,
				"blocking_merge_request":{
					"id":100,"iid":10,"title":"Blocker MR","state":"opened",
					"project_id":42,"source_branch":"feat/a","target_branch":"main"
				}
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := CreateDependency(context.Background(), client, DependencyInput{
		ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestID: 100,
	})
	if err != nil {
		t.Fatalf("CreateDependency() unexpected error: %v", err)
	}
	if out.ID != 1 {
		t.Errorf("out.ID = %d, want 1", out.ID)
	}
	bmr := out.BlockingMergeRequest
	if bmr == nil {
		t.Fatal("out.BlockingMergeRequest = nil, want populated object")
	}
	if bmr.IID != 10 {
		t.Errorf("BlockingMergeRequest.IID = %d, want 10", bmr.IID)
	}
	if bmr.Title != testBlockerTitle {
		t.Errorf("BlockingMergeRequest.Title = %q, want %q", bmr.Title, testBlockerTitle)
	}
	if bmr.State != testStateOpened {
		t.Errorf("BlockingMergeRequest.State = %q, want %q", bmr.State, testStateOpened)
	}
	if bmr.SourceBranch != testBranchFeatA {
		t.Errorf("BlockingMergeRequest.SourceBranch = %q, want %q", bmr.SourceBranch, testBranchFeatA)
	}
	if bmr.TargetBranch != testBranchMain {
		t.Errorf("BlockingMergeRequest.TargetBranch = %q, want %q", bmr.TargetBranch, testBranchMain)
	}
}

// TestCreateDependency_MissingProject verifies CreateDependency when missing project.
func TestCreateDependency_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := CreateDependency(context.Background(), client, DependencyInput{MRIID: 1, BlockingMergeRequestID: 100})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestCreateDependency_TheBlockingMergeRequest_IsNamedExactlyOnce verifies the
// refusals ee/lib/api/merge_request_dependencies.rb would answer with 400,
// made before any request: GitLab takes exactly one of
// blocking_merge_request_id and blocking_merge_request_iid, and reads
// blocking_project_id only beside the IID, so a project beside the ID would be
// ignored rather than refused.
func TestCreateDependency_TheBlockingMergeRequest_IsNamedExactlyOnce(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	tests := []struct {
		name  string
		input DependencyInput
		want  string
	}{
		{"neither", DependencyInput{}, "one of blocking_merge_request_id and blocking_merge_request_iid is required"},
		{"both", DependencyInput{BlockingMergeRequestID: 100, BlockingMergeRequestIID: 7}, "blocking_merge_request_id and blocking_merge_request_iid are mutually exclusive"},
		{"project beside the ID", DependencyInput{BlockingMergeRequestID: 100, BlockingProjectID: "group/other"}, "blocking_project_id is read only beside blocking_merge_request_iid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.input.ProjectID, tt.input.MRIID = testProjectID, 1
			_, err := CreateDependency(context.Background(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.HasPrefix(err.Error(), "mrCreateDependency: ") {
				t.Errorf("CreateDependency() error = %v, want the mrCreateDependency refusal %q", err, tt.want)
			}
		})
	}
}

// TestCreateDependency_CancelledContext verifies CreateDependency when cancelled context.
func TestCreateDependency_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := CreateDependency(ctx, client, DependencyInput{ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestID: 100})
	if err == nil {
		t.Fatal("CreateDependency() expected error for canceled context, got nil")
	}
}

// TestCreateDependency_APIError verifies CreateDependency when API error.
func TestCreateDependency_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnprocessableEntity, `{"message":"already exists"}`)
	}))
	_, err := CreateDependency(context.Background(), client, DependencyInput{ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestID: 100})
	if err == nil {
		t.Fatal("CreateDependency() expected error for API failure, got nil")
	}
}

// ---------------------------------------------------------------------------
// DeleteDependency handler tests
// ---------------------------------------------------------------------------.

// TestDeleteDependency_Success verifies DeleteDependency when success.
func TestDeleteDependency_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, pathMR1+pathSuffixBlocks) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := DeleteDependency(context.Background(), client, DeleteDependencyInput{
		ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestID: 100,
	})
	if err != nil {
		t.Fatalf("DeleteDependency() unexpected error: %v", err)
	}
}

// TestDeleteDependency_MissingProject verifies DeleteDependency when missing project.
func TestDeleteDependency_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	err := DeleteDependency(context.Background(), client, DeleteDependencyInput{MRIID: 1, BlockingMergeRequestID: 100})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestDeleteDependency_CancelledContext verifies DeleteDependency when cancelled context.
func TestDeleteDependency_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	ctx := testutil.CancelledCtx(t)
	err := DeleteDependency(ctx, client, DeleteDependencyInput{ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestID: 100})
	if err == nil {
		t.Fatal("DeleteDependency() expected error for canceled context, got nil")
	}
}

// TestDeleteDependency_APIError verifies DeleteDependency when API error.
func TestDeleteDependency_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"error":"not found"}`)
	}))
	err := DeleteDependency(context.Background(), client, DeleteDependencyInput{ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestID: 999})
	if err == nil {
		t.Fatal("DeleteDependency() expected error for API failure, got nil")
	}
}

// ---------------------------------------------------------------------------
// GetDependencies handler tests
// ---------------------------------------------------------------------------.

// TestGetDependencies_Success verifies GetDependencies when success.
func TestGetDependencies_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1+pathSuffixBlocks {
			testutil.RespondJSON(w, http.StatusOK, `[{
				"id":1,"project_id":42,
				"blocking_merge_request":{
					"id":100,"iid":10,"title":"Dep A","state":"opened",
					"project_id":42,"source_branch":"feat/a","target_branch":"main"
				}
			},{
				"id":2,"project_id":42,
				"blocking_merge_request":{
					"id":200,"iid":20,"title":"Dep B","state":"merged",
					"project_id":42,"source_branch":"feat/b","target_branch":"main"
				}
			}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetDependencies(context.Background(), client, GetDependenciesInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("GetDependencies() unexpected error: %v", err)
	}
	if len(out.Dependencies) != 2 {
		t.Fatalf("GetDependencies() returned %d deps, want 2", len(out.Dependencies))
	}
	dep0 := out.Dependencies[0].BlockingMergeRequest
	if dep0 == nil || dep0.Title != testDepTitleA {
		t.Errorf("dep[0].BlockingMergeRequest = %+v, want title %q", dep0, testDepTitleA)
	}
	dep1 := out.Dependencies[1].BlockingMergeRequest
	if dep1 == nil || dep1.State != testStateMerged {
		t.Errorf("dep[1].BlockingMergeRequest = %+v, want state %q", dep1, testStateMerged)
	}
}

// TestGetDependencies_PageAndPerPage_ReachTheRequest holds that the page a
// caller asks for is the page GitLab is asked for. client-go's
// GetMergeRequestDependencies takes no options struct, so until the input
// carried page and per_page this action could only ever read GitLab's first
// page of blockers.
func TestGetDependencies_PageAndPerPage_ReachTheRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestPath(t, r, pathMR1+pathSuffixBlocks)
		testutil.AssertQueryParam(t, r, "page", "2")
		testutil.AssertQueryParam(t, r, "per_page", "1")
		testutil.RespondJSON(w, http.StatusOK, `[{"id":2,"project_id":42,"blocking_merge_request":{"id":200,"iid":20,"title":"Dep B","state":"merged"}}]`)
	}))

	out, err := GetDependencies(context.Background(), client, GetDependenciesInput{
		ProjectID: testProjectID, MRIID: 1,
		Page: 2, PerPage: 1,
	})
	if err != nil {
		t.Fatalf("GetDependencies() unexpected error: %v", err)
	}
	if len(out.Dependencies) != 1 || out.Dependencies[0].ID != 2 {
		t.Errorf("dependencies = %+v, want the one of page 2", out.Dependencies)
	}
}

// TestGetDependencies_NextPageHeader_PublishesThePaginationBlock holds that
// the page GitLab answers is published as a page, so a caller holding the
// first page of blockers can tell a second exists and which to ask for.
func TestGetDependencies_NextPageHeader_PublishesThePaginationBlock(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestPath(t, r, pathMR1+pathSuffixBlocks)
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"project_id":42,"blocking_merge_request":{"id":100,"iid":10,"title":"Dep A","state":"opened"}}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "1", Total: "2", TotalPages: "2", NextPage: "2"})
	}))

	out, err := GetDependencies(context.Background(), client, GetDependenciesInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("GetDependencies() unexpected error: %v", err)
	}
	want := toolutil.PaginationOutput{Page: 1, PerPage: 1, TotalItems: 2, TotalPages: 2, NextPage: 2, HasMore: true}
	if out.Pagination != want {
		t.Errorf("pagination = %+v, want %+v", out.Pagination, want)
	}
}

// TestGetDependencies_MissingProject verifies GetDependencies when missing project.
func TestGetDependencies_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetDependencies(context.Background(), client, GetDependenciesInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestGetDependencies_CancelledContext verifies GetDependencies when cancelled context.
func TestGetDependencies_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetDependencies(ctx, client, GetDependenciesInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("GetDependencies() expected error for canceled context, got nil")
	}
}

// TestGetDependencies_APIError verifies GetDependencies when API error.
func TestGetDependencies_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"error":"forbidden"}`)
	}))
	_, err := GetDependencies(context.Background(), client, GetDependenciesInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("GetDependencies() expected error for API failure, got nil")
	}
}

// ---------------------------------------------------------------------------
// Context-canceled tests for previously untested handlers
// ---------------------------------------------------------------------------.

// TestCreate_CancelledContext verifies Create when cancelled context.
func TestCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Create(ctx, client, CreateInput{ProjectID: testProjectID, SourceBranch: "a", TargetBranch: "b", Title: "t"})
	if err == nil {
		t.Fatal("Create() expected error for canceled context, got nil")
	}
}

// TestGet_CancelledContext verifies Get when cancelled context.
func TestGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Get(ctx, client, GetInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Get() expected error for canceled context, got nil")
	}
}

// TestList_CancelledContext verifies List when cancelled context.
func TestList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := List(ctx, client, ListInput{ProjectID: testProjectID})
	if err == nil {
		t.Fatal("List() expected error for canceled context, got nil")
	}
}

// TestUpdate_CancelledContext verifies Update when cancelled context.
func TestUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Update(ctx, client, UpdateInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Update() expected error for canceled context, got nil")
	}
}

// TestMerge_CancelledContext verifies Merge when cancelled context.
func TestMerge_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Merge(ctx, client, MergeInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Merge() expected error for canceled context, got nil")
	}
}

// TestApprove_CancelledContext verifies Approve when cancelled context.
func TestApprove_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Approve(ctx, client, ApproveInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Approve() expected error for canceled context, got nil")
	}
}

// TestUnapprove_CancelledContext verifies Unapprove when cancelled context.
func TestUnapprove_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Unapprove(ctx, client, UnapproveInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Unapprove() expected error for canceled context, got nil")
	}
}

// TestCommits_CancelledContext verifies Commits when cancelled context.
func TestCommits_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Commits(ctx, client, CommitsInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Commits() expected error for canceled context, got nil")
	}
}

// TestPipelines_CancelledContext verifies Pipelines when cancelled context.
func TestPipelines_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Pipelines(ctx, client, PipelinesInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Pipelines() expected error for canceled context, got nil")
	}
}

// TestDelete_CancelledContext verifies Delete when cancelled context.
func TestDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	ctx := testutil.CancelledCtx(t)
	err := Delete(ctx, client, DeleteInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Delete() expected error for canceled context, got nil")
	}
}

// TestRebase_CancelledContext verifies Rebase when cancelled context.
func TestRebase_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Rebase(ctx, client, RebaseInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Rebase() expected error for canceled context, got nil")
	}
}

// TestListGlobal_CancelledContext verifies ListGlobal when cancelled context.
func TestListGlobal_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListGlobal(ctx, client, ListGlobalInput{})
	if err == nil {
		t.Fatal("ListGlobal() expected error for canceled context, got nil")
	}
}

// TestListGroup_CancelledContext verifies ListGroup when cancelled context.
func TestListGroup_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListGroup(ctx, client, ListGroupInput{GroupID: "99"})
	if err == nil {
		t.Fatal("ListGroup() expected error for canceled context, got nil")
	}
}

// TestParticipants_CancelledContext verifies Participants when cancelled context.
func TestParticipants_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Participants(ctx, client, ParticipantsInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Participants() expected error for canceled context, got nil")
	}
}

// TestReviewers_CancelledContext verifies Reviewers when cancelled context.
func TestReviewers_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Reviewers(ctx, client, ParticipantsInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Reviewers() expected error for canceled context, got nil")
	}
}

// TestCreatePipeline_CancelledContext verifies CreatePipeline when cancelled context.
func TestCreatePipeline_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := CreatePipeline(ctx, client, CreatePipelineInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("CreatePipeline() expected error for canceled context, got nil")
	}
}

// TestIssuesClosed_CancelledContext verifies IssuesClosed when cancelled context.
func TestIssuesClosed_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := IssuesClosed(ctx, client, IssuesClosedInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("IssuesClosed() expected error for canceled context, got nil")
	}
}

// TestCancelAutoMerge_CancelledContext verifies CancelAutoMerge when cancelled context.
func TestCancelAutoMerge_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := CancelAutoMerge(ctx, client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("CancelAutoMerge() expected error for canceled context, got nil")
	}
}

// TestSubscribe_CancelledContext verifies Subscribe when cancelled context.
func TestSubscribe_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Subscribe(ctx, client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Subscribe() expected error for canceled context, got nil")
	}
}

// TestUnsubscribe_CancelledContext verifies Unsubscribe when cancelled context.
func TestUnsubscribe_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Unsubscribe(ctx, client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Unsubscribe() expected error for canceled context, got nil")
	}
}

// TestSetTimeEstimate_CancelledContext verifies SetTimeEstimate when cancelled context.
func TestSetTimeEstimate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := SetTimeEstimate(ctx, client, SetTimeEstimateInput{ProjectID: testProjectID, MRIID: 1, Duration: "3h"})
	if err == nil {
		t.Fatal("SetTimeEstimate() expected error for canceled context, got nil")
	}
}

// TestResetTimeEstimate_CancelledContext verifies ResetTimeEstimate when cancelled context.
func TestResetTimeEstimate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := ResetTimeEstimate(ctx, client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("ResetTimeEstimate() expected error for canceled context, got nil")
	}
}

// TestAddSpentTime_CancelledContext verifies AddSpentTime when cancelled context.
func TestAddSpentTime_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := AddSpentTime(ctx, client, AddSpentTimeInput{ProjectID: testProjectID, MRIID: 1, Duration: "1h"})
	if err == nil {
		t.Fatal("AddSpentTime() expected error for canceled context, got nil")
	}
}

// TestResetSpentTime_CancelledContext verifies ResetSpentTime when cancelled context.
func TestResetSpentTime_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := ResetSpentTime(ctx, client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("ResetSpentTime() expected error for canceled context, got nil")
	}
}

// TestGetTimeStats_CancelledContext verifies GetTimeStats when cancelled context.
func TestGetTimeStats_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetTimeStats(ctx, client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("GetTimeStats() expected error for canceled context, got nil")
	}
}

// ---------------------------------------------------------------------------
// Missing project_id tests for handlers not already tested
// ---------------------------------------------------------------------------.

// TestCreate_MissingProject verifies Create when missing project.
func TestCreate_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Create(context.Background(), client, CreateInput{SourceBranch: "a", TargetBranch: "b", Title: "t"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestGet_MissingProject verifies Get when missing project.
func TestGet_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Get(context.Background(), client, GetInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestList_MissingProject verifies List when missing project.
func TestList_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestUpdate_MissingProject verifies Update when missing project.
func TestUpdate_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Update(context.Background(), client, UpdateInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestMerge_MissingProject verifies Merge when missing project.
func TestMerge_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Merge(context.Background(), client, MergeInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestApprove_MissingProject verifies Approve when missing project.
func TestApprove_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Approve(context.Background(), client, ApproveInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestUnapprove_MissingProject verifies Unapprove when missing project.
func TestUnapprove_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	_, err := Unapprove(context.Background(), client, UnapproveInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestSubscribe_MissingProject verifies Subscribe when missing project.
func TestSubscribe_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Subscribe(context.Background(), client, MergeRequestInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestUnsubscribe_MissingProject verifies Unsubscribe when missing project.
func TestUnsubscribe_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Unsubscribe(context.Background(), client, MergeRequestInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestSetTimeEstimate_MissingProject verifies SetTimeEstimate when missing project.
func TestSetTimeEstimate_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := SetTimeEstimate(context.Background(), client, SetTimeEstimateInput{MRIID: 1, Duration: "3h"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestResetTimeEstimate_MissingProject verifies ResetTimeEstimate when missing project.
func TestResetTimeEstimate_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := ResetTimeEstimate(context.Background(), client, MergeRequestInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestAddSpentTime_MissingProject verifies AddSpentTime when missing project.
func TestAddSpentTime_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := AddSpentTime(context.Background(), client, AddSpentTimeInput{MRIID: 1, Duration: "1h"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestResetSpentTime_MissingProject verifies ResetSpentTime when missing project.
func TestResetSpentTime_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := ResetSpentTime(context.Background(), client, MergeRequestInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestIssuesClosed_MissingProject verifies IssuesClosed when missing project.
func TestIssuesClosed_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := IssuesClosed(context.Background(), client, IssuesClosedInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestCancelAutoMerge_MissingProject2 verifies CancelAutoMerge when missing project 2.
func TestCancelAutoMerge_MissingProject2(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := CancelAutoMerge(context.Background(), client, MergeRequestInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// ---------------------------------------------------------------------------
// RegisterTools MCP integration test
// ---------------------------------------------------------------------------.

const (
	// mrJSONCoverage identifies the MR JSON coverage constant used by this package.
	mrJSONCoverage = `{"id":100,"iid":1,"title":"Test MR","state":"opened","source_branch":"feat","target_branch":"main","web_url":"http://mr/1","detailed_merge_status":"can_be_merged"}`

	// dependencyJSONCoverage identifies the dependency JSON coverage constant used by this package.
	dependencyJSONCoverage = `{
		"id":1,"project_id":42,
		"blocking_merge_request":{"id":100,"iid":10,"title":"Dep","state":"opened","project_id":42,"source_branch":"a","target_branch":"b"}
	}`

	// todoJSONCoverage identifies the todo JSON coverage constant used by this package.
	todoJSONCoverage = `{"id":1,"action_name":"marked","target_type":"MergeRequest","target":{"title":"Test"},"target_url":"http://mr/1","state":"pending","created_at":"2026-01-01T00:00:00Z"}`
)

// mrMockResp holds a canned response for a mock MR endpoint.
type mrMockResp struct {
	status int
	body   string
	pgHdr  *testutil.PaginationHeaders
}

// defaultPgHdr returns the default single-page pagination header.
func defaultPgHdr() *testutil.PaginationHeaders {
	return &testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"}
}

// newMRRouteSpecs constructs MR route specs test fixtures.
func newMRRouteSpecs(t *testing.T) map[string]toolutil.ActionSpec {
	t.Helper()

	mrListBody := `[` + mrJSONCoverage + `]`
	routes := map[string]mrMockResp{
		// Create MR
		"POST " + pathMRs: {http.StatusCreated, mrJSONCoverage, nil},
		// Get MR
		"GET " + pathMR1: {http.StatusOK, mrJSONCoverage, nil},
		// Update MR
		"PUT " + pathMR1: {http.StatusOK, mrJSONCoverage, nil},
		// List MRs (project)
		"GET " + pathMRs: {http.StatusOK, mrListBody, defaultPgHdr()},
		// Merge
		"PUT " + pathMR1 + "/merge": {http.StatusOK, mrJSONCoverage, nil},
		// Approve
		"POST " + pathMR1 + "/approve": {http.StatusCreated, `{"approvals_required":1,"approved_by":[{"user":{"username":"test"}}],"approved":true}`, nil},
		// Unapprove
		"POST " + pathMR1 + "/unapprove": {http.StatusCreated, unapproveCommunityBody, nil},
		// Commits
		"GET " + pathMR1 + "/commits": {http.StatusOK, `[{"id":"abc","short_id":"abc","title":"commit","author_name":"test","committed_date":"2026-01-01T00:00:00Z","web_url":"http://c/1"}]`, defaultPgHdr()},
		// Pipelines
		"GET " + pathMR1 + "/pipelines": {http.StatusOK, `[{"id":10,"iid":10,"project_id":42,"status":"success","ref":"main","sha":"abc","web_url":"http://p/10","created_at":"2026-01-01T00:00:00Z"}]`, nil},
		// Delete MR
		"DELETE " + pathMR1: {http.StatusNoContent, "", nil},
		// Rebase
		"PUT " + pathMR1 + "/rebase": {http.StatusAccepted, "", nil},
		// List Global
		"GET /api/v4/merge_requests": {http.StatusOK, mrListBody, defaultPgHdr()},
		// List Group
		"GET /api/v4/groups/99/merge_requests": {http.StatusOK, mrListBody, defaultPgHdr()},
		// Participants
		"GET " + pathMR1 + "/participants": {http.StatusOK, `[{"id":1,"username":"alice","name":"Alice","state":"active"}]`, nil},
		// Reviewers
		"GET " + pathMR1 + "/reviewers": {http.StatusOK, `[{"user":{"id":1,"username":"bob","name":"Bob","state":"active"},"state":"reviewed","created_at":"2026-01-01T00:00:00Z"}]`, nil},
		// Create Pipeline
		"POST " + pathMR1 + "/pipelines": {http.StatusCreated, `{"id":500,"iid":10,"project_id":42,"status":"pending","ref":"feat","sha":"abc","web_url":"http://p/500","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}`, nil},
		// Issues Closed
		"GET " + pathMR1 + "/closes_issues": {http.StatusOK, `[{"id":10,"iid":5,"title":"Bug","state":"opened","author":{"username":"test"},"labels":[],"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z","web_url":"http://i/5","project_id":42}]`, defaultPgHdr()},
		// Cancel Auto Merge
		"POST " + pathMR1 + "/cancel_merge_when_pipeline_succeeds": {http.StatusOK, mrJSONCoverage, nil},
		// Subscribe / Unsubscribe
		"POST " + pathMR1 + "/subscribe":   {http.StatusOK, mrJSONCoverage, nil},
		"POST " + pathMR1 + "/unsubscribe": {http.StatusOK, mrJSONCoverage, nil},
		// Time tracking
		"POST " + pathMR1 + "/time_estimate":       {http.StatusOK, `{"human_time_estimate":"3h","human_total_time_spent":"","time_estimate":10800,"total_time_spent":0}`, nil},
		"POST " + pathMR1 + "/reset_time_estimate": {http.StatusOK, `{"human_time_estimate":"","human_total_time_spent":"","time_estimate":0,"total_time_spent":0}`, nil},
		"POST " + pathMR1 + "/add_spent_time":      {http.StatusCreated, `{"human_time_estimate":"","human_total_time_spent":"1h","time_estimate":0,"total_time_spent":3600}`, nil},
		"POST " + pathMR1 + "/reset_spent_time":    {http.StatusOK, `{"human_time_estimate":"","human_total_time_spent":"","time_estimate":0,"total_time_spent":0}`, nil},
		"GET " + pathMR1 + "/time_stats":           {http.StatusOK, `{"human_time_estimate":"3h","human_total_time_spent":"1h","time_estimate":10800,"total_time_spent":3600}`, nil},
		// Related Issues
		"GET " + pathMR1 + "/related_issues": {http.StatusOK, `[{"id":10,"iid":5,"title":"Related","state":"opened","author":{"username":"test"},"labels":[],"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z","web_url":"http://i/5","project_id":42}]`, defaultPgHdr()},
		// Todos & Dependencies
		"POST " + pathMR1 + "/todo":          {http.StatusCreated, todoJSONCoverage, nil},
		"POST " + pathMR1 + pathSuffixBlocks: {http.StatusCreated, dependencyJSONCoverage, nil},
		"GET " + pathMR1 + pathSuffixBlocks:  {http.StatusOK, `[` + dependencyJSONCoverage + `]`, nil},
		// The CI configuration merge request
		"POST /api/v4/projects/42/create_ci_config": {http.StatusCreated, mrJSONCoverage, nil},
	}

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Delete Dependency uses prefix match
		if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, pathMR1+pathSuffixBlocks) {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		key := r.Method + " " + r.URL.Path
		resp, ok := routes[key]
		if !ok {
			http.NotFound(w, r)
			return
		}

		if resp.pgHdr != nil {
			testutil.RespondJSONWithPagination(w, resp.status, resp.body, *resp.pgHdr)
		} else if resp.body != "" {
			testutil.RespondJSON(w, resp.status, resp.body)
		} else {
			w.WriteHeader(resp.status)
		}
	}))

	return mergeRequestSpecsByTool(t, ActionSpecs(client))
}

// callRouteAndVerify calls the named route and fails if it returns an error.
func callRouteAndVerify(t *testing.T, byTool map[string]toolutil.ActionSpec, name string, args map[string]any) {
	t.Helper()
	result, err := byTool[name].Route.Handler(t.Context(), args)
	if err != nil {
		t.Fatalf("Route.Handler(%s) error: %v", name, err)
	}
	if result == nil {
		t.Fatalf("Route.Handler(%s) returned nil", name)
	}
}

// TestActionSpecs_CallAllRoutes validates merge request routes across multiple scenarios.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := newMRRouteSpecs(t)

	pid := testProjectID
	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_mr_create", map[string]any{"project_id": pid, "source_branch": testBranchFeat, "target_branch": testBranchMain, "title": "Test"}},
		{"gitlab_mr_get", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_list", map[string]any{"project_id": pid}},
		{"gitlab_mr_update", map[string]any{"project_id": pid, "merge_request_iid": 1, "title": "Updated"}},
		{"gitlab_mr_merge", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_approve", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_unapprove", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_commits", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_pipelines", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_delete", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_rebase", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_list_global", map[string]any{}},
		{"gitlab_mr_list_group", map[string]any{"group_id": "99"}},
		{"gitlab_mr_participants", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_reviewers", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_create_pipeline", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_issues_closed", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_cancel_auto_merge", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_subscribe", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_unsubscribe", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_set_time_estimate", map[string]any{"project_id": pid, "merge_request_iid": 1, "duration": "3h"}},
		{"gitlab_mr_reset_time_estimate", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_add_spent_time", map[string]any{"project_id": pid, "merge_request_iid": 1, "duration": "1h"}},
		{"gitlab_mr_reset_spent_time", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_time_stats", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_related_issues", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_create_todo", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_dependency_create", map[string]any{"project_id": pid, "merge_request_iid": 1, "blocking_merge_request_id": 100}},
		{"gitlab_mr_dependency_delete", map[string]any{"project_id": pid, "merge_request_iid": 1, "blocking_merge_request_id": 100}},
		{"gitlab_mr_dependencies_list", map[string]any{"project_id": pid, "merge_request_iid": 1}},
		{"gitlab_mr_create_ci_config", map[string]any{"project_id": pid}},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			callRouteAndVerify(t, byTool, tt.name, tt.args)
		})
	}
}

// TestActionSpecs_Metadata verifies canonical metadata for merge request actions.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	specs := ActionSpecs(client)
	byTool := mergeRequestSpecsByTool(t, specs)

	// 37 = 30 + the six R-ROUTE added: create_ci_config (issue 1604), and
	// dependency_get, blockees_list, legacy_changes, merge_ref and
	// code_review_analytics (issue 1608), + rerequest_review (client-go
	// v3.62.0).
	if len(specs) != 37 {
		t.Fatalf("len(ActionSpecs) = %d, want 37", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "mergerequests" {
			t.Fatalf("OwnerPackage for %s = %q, want mergerequests", spec.Name, spec.OwnerPackage)
		}
	}
}

// ---------------------------------------------------------------------------
// Rich JSON responses to exercise ToOutput / populatePeople / populateTimestamps
// ---------------------------------------------------------------------------.

// mrJSONRichCoverage identifies the MR JSON rich coverage constant used by this package.
const mrJSONRichCoverage = `{
	"id":100,"iid":1,"project_id":42,"title":"Rich MR","state":"merged",
	"source_branch":"feat","target_branch":"main","web_url":"http://mr/1",
	"detailed_merge_status":"merged","draft":false,"has_conflicts":false,
	"sha":"abc123","merge_commit_sha":"def456","changes_count":"5",
	"rebase_in_progress":false,"user_notes_count":3,
	"description":"Full desc","merge_error":"",
	"blocking_discussions_resolved":true,"squash":true,
	"source_project_id":42,"target_project_id":42,
	"discussion_locked":true,"merge_when_pipeline_succeeds":true,
	"should_remove_source_branch":true,"force_remove_source_branch":true,
	"allow_collaboration":true,"squash_on_merge":true,"squash_commit_sha":"sq1",
	"upvotes":3,"downvotes":1,"subscribed":true,"first_contribution":true,
	"diverged_commits_count":2,
	"diff_refs":{"base_sha":"b1","head_sha":"h1","start_sha":"s1"},
	"pipeline":{"id":10,"web_url":"http://p/10","name":"pipeline1"},
	"head_pipeline":{"id":20},
	"latest_build_started_at":"2026-01-01T00:00:00Z",
	"latest_build_finished_at":"2026-01-02T00:00:00Z",
	"author":{"username":"alice"},
	"merged_by":{"username":"bob"},
	"merge_user":{"username":"bob"},
	"closed_by":{"username":"carol"},
	"assignees":[{"username":"dave"},{"username":"eve"}],
	"reviewers":[{"username":"frank"}],
	"labels":["bug","critical"],
	"milestone":{"title":"v1.0"},
	"task_completion_status":{"count":5,"completed_count":3},
	"time_stats":{"time_estimate":3600,"total_time_spent":1800},
	"merge_after":"2026-06-01T00:00:00Z",
	"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-02T00:00:00Z",
	"merged_at":"2026-01-03T00:00:00Z","closed_at":"2026-01-04T00:00:00Z",
	"prepared_at":"2026-01-05T00:00:00Z",
	"references":{"full":"group/project!1"}
}`

// TestGet_RichOutputFields verifies Get when rich output fields.
func TestGet_RichOutputFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1 {
			testutil.RespondJSON(w, http.StatusOK, mrJSONRichCoverage)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}

	assertRichMRPipeline(t, out)
	assertRichMRPeople(t, out)
	assertRichMRTimestamps(t, out)
}

// assertRichMRPipeline checks rich MR pipeline invariants for tests.
func assertRichMRPipeline(t *testing.T, out Output) {
	t.Helper()
	if out.DiffRefs == nil {
		t.Fatal("DiffRefs should not be nil for rich MR")
	}
	if out.DiffRefs.BaseSHA != "b1" {
		t.Errorf("DiffRefs.BaseSHA = %q, want %q", out.DiffRefs.BaseSHA, "b1")
	}
	if out.Pipeline == nil {
		t.Fatal("Pipeline should not be nil for rich MR")
	}
	if out.Pipeline.ID != 10 {
		t.Errorf("Pipeline.ID = %d, want 10", out.Pipeline.ID)
	}
	if out.Pipeline.WebURL != "http://p/10" {
		t.Errorf("Pipeline.WebURL = %q", out.Pipeline.WebURL)
	}
	if out.HeadPipeline == nil {
		t.Fatal("HeadPipeline should not be nil for rich MR")
	}
	if out.HeadPipeline.ID != 20 {
		t.Errorf("HeadPipeline.ID = %d, want 20", out.HeadPipeline.ID)
	}
	if out.LatestBuildStartedAt == "" {
		t.Error("LatestBuildStartedAt should not be empty")
	}
	if out.LatestBuildFinishedAt == "" {
		t.Error("LatestBuildFinishedAt should not be empty")
	}
}

// assertRichMRPeople checks rich MR people invariants for tests.
func assertRichMRPeople(t *testing.T, out Output) {
	t.Helper()
	if userName(out.MergeUser) != testAuthorBob {
		t.Errorf("MergeUser = %q, want %q", userName(out.MergeUser), testAuthorBob)
	}
	if userName(out.MergedBy) != testAuthorBob {
		t.Errorf("MergedBy = %q, want %q", userName(out.MergedBy), testAuthorBob)
	}
	if userName(out.ClosedBy) != testAuthorCarol {
		t.Errorf("ClosedBy = %q, want %q", userName(out.ClosedBy), testAuthorCarol)
	}
	if out.Milestone == nil || out.Milestone.Title != testMilestoneV1 {
		t.Errorf("Milestone = %+v, want title %q", out.Milestone, testMilestoneV1)
	}
	if out.TaskCompletionStatus == nil {
		t.Fatal("TaskCompletionStatus should not be nil for rich MR")
	}
	if out.TaskCompletionStatus.CompletedCount != 3 {
		t.Errorf("TaskCompletionStatus.CompletedCount = %d, want 3", out.TaskCompletionStatus.CompletedCount)
	}
	if out.TaskCompletionStatus.Count != 5 {
		t.Errorf("TaskCompletionStatus.Count = %d, want 5", out.TaskCompletionStatus.Count)
	}
	if out.TimeStats == nil {
		t.Fatal("TimeStats should not be nil for rich MR")
	}
	if out.TimeStats.TimeEstimate != 3600 {
		t.Errorf("TimeStats.TimeEstimate = %d, want 3600", out.TimeStats.TimeEstimate)
	}
	if out.TimeStats.TotalTimeSpent != 1800 {
		t.Errorf("TimeStats.TotalTimeSpent = %d, want 1800", out.TimeStats.TotalTimeSpent)
	}
}

// assertRichMRTimestamps checks rich MR timestamps invariants for tests.
func assertRichMRTimestamps(t *testing.T, out Output) {
	t.Helper()
	if out.MergeAfter == "" {
		t.Error("MergeAfter should not be empty")
	}
	if out.MergedAt == "" {
		t.Error("MergedAt should not be empty")
	}
	if out.ClosedAt == "" {
		t.Error("ClosedAt should not be empty")
	}
	if out.PreparedAt == "" {
		t.Error("PreparedAt should not be empty")
	}
	if out.References == nil || out.References.Full != "group/project!1" {
		t.Errorf("References = %+v, want full %q", out.References, "group/project!1")
	}
}

// TestCreate_AssigneeIDSingular verifies that assignee_id (singular) is sent
// in the HTTP request body when creating a merge request.
func TestCreate_AssigneeIDSingular(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMRs {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
				http.Error(w, "read request body", http.StatusInternalServerError)
				return
			}
			bodyStr := string(body)
			if !strings.Contains(bodyStr, `"assignee_id":28`) {
				t.Errorf("request body missing assignee_id: %s", bodyStr)
			}
			testutil.RespondJSON(w, http.StatusCreated, mrJSONCoverage)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:    testProjectID,
		SourceBranch: testBranchFeat,
		TargetBranch: testBranchMain,
		Title:        "MR with single assignee",
		AssigneeID:   28,
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.IID != 1 {
		t.Errorf(fmtIIDWant, out.IID)
	}
}

// TestUpdate_AssigneeIDSingular verifies that assignee_id (singular) is sent
// in the HTTP request body when updating a merge request.
func TestUpdate_AssigneeIDSingular(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathMR1 {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
				http.Error(w, "read request body", http.StatusInternalServerError)
				return
			}
			bodyStr := string(body)
			if !strings.Contains(bodyStr, `"assignee_id":28`) {
				t.Errorf("request body missing assignee_id: %s", bodyStr)
			}
			testutil.RespondJSON(w, http.StatusOK, mrJSONCoverage)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID:  testProjectID,
		MRIID:      1,
		AssigneeID: new(int64(28)),
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if out.IID != 1 {
		t.Errorf(fmtIIDWant, out.IID)
	}
}

// ---------------------------------------------------------------------------
// Tests for the string, date and paging filters of the three listings
// ---------------------------------------------------------------------------.

// listingFilterQuery is what every string, date and paging filter the three
// listings share encodes to when each is set to a value of its own. The
// filters are wired to their options one pointer at a time, so a fixture in
// which two of them agreed could not tell a crossed pair apart.
var listingFilterQuery = map[string]string{
	"state": testStateOpened, "milestone": testMilestoneV1, "scope": "created_by_me", "search": "login",
	"source_branch": testBranchFeat, "target_branch": testBranchMain,
	"author_username": testAuthorAlice, "not[author_username]": "mallory", "reviewer_username": testAuthorBob,
	"created_after": "2026-01-01T00:00:00Z", "created_before": "2026-01-02T00:00:00Z",
	"updated_after": "2026-01-03T00:00:00Z", "updated_before": "2026-01-04T00:00:00Z",
	"order_by": "updated_at", "sort": "asc", "page": "2", "per_page": "50",
}

// assertListingFilterQuery holds q to every pair of listingFilterQuery, one
// subtest per filter so a report names the filter that went astray.
func assertListingFilterQuery(t *testing.T, q url.Values) {
	t.Helper()
	for key, want := range listingFilterQuery {
		t.Run(key, func(t *testing.T) {
			assertQuery(t, q, key, want)
		})
	}
}

// TestList_StringDateAndPagingFilters_ReachTheQuery holds every string, date
// and paging filter of the project listing to the query GitLab receives.
func TestList_StringDateAndPagingFilters_ReachTheQuery(t *testing.T) {
	var q url.Values
	client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, pathMRs, &q))
	_, err := List(context.Background(), client, ListInput{
		ProjectID: testProjectID, State: testStateOpened, Milestone: testMilestoneV1, Scope: "created_by_me", Search: "login",
		SourceBranch: testBranchFeat, TargetBranch: testBranchMain,
		AuthorUsername: testAuthorAlice, NotAuthorUsername: "mallory", ReviewerUsername: testAuthorBob,
		CreatedAfter: "2026-01-01T00:00:00Z", CreatedBefore: "2026-01-02T00:00:00Z",
		UpdatedAfter: "2026-01-03T00:00:00Z", UpdatedBefore: "2026-01-04T00:00:00Z",
		OrderBy: "updated_at", Sort: "asc", Page: 2, PerPage: 50,
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	assertListingFilterQuery(t, q)
}

// TestListGlobal_StringDateAndPagingFilters_ReachTheQuery holds the same
// filters to the global listing's query.
func TestListGlobal_StringDateAndPagingFilters_ReachTheQuery(t *testing.T) {
	var q url.Values
	client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, pathGlobalMRs, &q))
	_, err := ListGlobal(context.Background(), client, ListGlobalInput{
		State: testStateOpened, Milestone: testMilestoneV1, Scope: "created_by_me", Search: "login",
		SourceBranch: testBranchFeat, TargetBranch: testBranchMain,
		AuthorUsername: testAuthorAlice, NotAuthorUsername: "mallory", ReviewerUsername: testAuthorBob,
		CreatedAfter: "2026-01-01T00:00:00Z", CreatedBefore: "2026-01-02T00:00:00Z",
		UpdatedAfter: "2026-01-03T00:00:00Z", UpdatedBefore: "2026-01-04T00:00:00Z",
		OrderBy: "updated_at", Sort: "asc", Page: 2, PerPage: 50,
	})
	if err != nil {
		t.Fatalf("ListGlobal() unexpected error: %v", err)
	}
	assertListingFilterQuery(t, q)
}

// TestListGroup_StringDateAndPagingFilters_ReachTheQuery holds the same
// filters to the group listing's query.
func TestListGroup_StringDateAndPagingFilters_ReachTheQuery(t *testing.T) {
	var q url.Values
	client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, pathGroupMRs, &q))
	_, err := ListGroup(context.Background(), client, ListGroupInput{
		GroupID: "99", State: testStateOpened, Milestone: testMilestoneV1, Scope: "created_by_me", Search: "login",
		SourceBranch: testBranchFeat, TargetBranch: testBranchMain,
		AuthorUsername: testAuthorAlice, NotAuthorUsername: "mallory", ReviewerUsername: testAuthorBob,
		CreatedAfter: "2026-01-01T00:00:00Z", CreatedBefore: "2026-01-02T00:00:00Z",
		UpdatedAfter: "2026-01-03T00:00:00Z", UpdatedBefore: "2026-01-04T00:00:00Z",
		OrderBy: "updated_at", Sort: "asc", Page: 2, PerPage: 50,
	})
	if err != nil {
		t.Fatalf("ListGroup() unexpected error: %v", err)
	}
	assertListingFilterQuery(t, q)
}

// ---------------------------------------------------------------------------
// timeStatsToOutput nil case
// ---------------------------------------------------------------------------.

// TestTimeStatsToOutput_NilReturnsZero verifies TimeStatsToOutput returns zero for nil.
func TestTimeStatsToOutput_NilReturnsZero(t *testing.T) {
	out := timeStatsToOutput(nil)
	if out.TimeEstimate != 0 || out.TotalTimeSpent != 0 {
		t.Error("timeStatsToOutput(nil) should return zero-value output")
	}
}

// ---------------------------------------------------------------------------
// Additional handler success tests (SetTimeEstimate, AddSpentTime with Summary)
// ---------------------------------------------------------------------------.

// TestSetTimeEstimate_EmptyDuration verifies SetTimeEstimate when empty duration.
func TestSetTimeEstimate_EmptyDuration(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := SetTimeEstimate(context.Background(), client, SetTimeEstimateInput{ProjectID: testProjectID, MRIID: 1, Duration: ""})
	if err == nil {
		t.Fatal("SetTimeEstimate() expected error for empty duration, got nil")
	}
}

// TestAddSpentTime_EmptyDuration verifies AddSpentTime when empty duration.
func TestAddSpentTime_EmptyDuration(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := AddSpentTime(context.Background(), client, AddSpentTimeInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("AddSpentTime() expected error for empty duration, got nil")
	}
}

// TestGetTimeStats_MissingProject verifies GetTimeStats when missing project.
func TestGetTimeStats_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetTimeStats(context.Background(), client, MergeRequestInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// ---------------------------------------------------------------------------
// Tests for Merge auto-detection of project merge requirements
// ---------------------------------------------------------------------------.

// TestMerge_AutoDetectsSquashOnMerge verifies that Merge automatically sets
// squash=true when the MR has squash_on_merge=true and the caller did not
// explicitly set the Squash field.
func TestMerge_AutoDetectsSquashOnMerge(t *testing.T) {
	mrWithSquashOnMerge := `{"id":100,"iid":1,"title":"Test MR","state":"opened","squash_on_merge":true,"force_remove_source_branch":false,"detailed_merge_status":"can_be_merged"}`

	var mergeRequestBody string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			testutil.RespondJSON(w, http.StatusOK, mrWithSquashOnMerge)
		case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
				http.Error(w, "read request body", http.StatusInternalServerError)
				return
			}
			mergeRequestBody = string(body)
			testutil.RespondJSON(w, http.StatusOK, mrJSONCoverage)
		default:
			http.NotFound(w, r)
		}
	}))

	out, err := Merge(context.Background(), client, MergeInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err != nil {
		t.Fatalf("Merge() unexpected error: %v", err)
	}
	if out.IID != 1 {
		t.Errorf(fmtIIDWant, out.IID)
	}
	if !strings.Contains(mergeRequestBody, `"squash":true`) {
		t.Errorf("expected merge body to contain squash=true, got %s", mergeRequestBody)
	}
}

// mrDeletingAndSquashing is a merge request whose own settings delete its
// source branch and squash on merge: the "Delete source branch" box the
// project ticks by default, and a squash option of default_on or always.
const mrDeletingAndSquashing = `{"id":100,"iid":1,"title":"Test MR","state":"opened","squash_on_merge":true,"force_remove_source_branch":true,"detailed_merge_status":"can_be_merged"}`

// mergeAgainst drives Merge on merge request 1 with the pre-fetch answered by
// prefetched, and returns the merge body the mock received (nil when no merge
// was sent) and Merge's error.
func mergeAgainst(t *testing.T, prefetched string, input MergeInput) (map[string]json.RawMessage, error) {
	t.Helper()
	var body map[string]json.RawMessage
	capture := captureJSONBody(t, http.MethodPut, pathMR1+"/merge", http.StatusOK, mrJSONCoverage, &body)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1 {
			testutil.RespondJSON(w, http.StatusOK, prefetched)
			return
		}
		capture(w, r)
	}))
	input.ProjectID, input.MRIID = testProjectID, 1
	_, err := Merge(context.Background(), client, input)
	return body, err
}

// TestMerge_ShouldRemoveSourceBranch_IsTheCallersOrTheMergeRequests holds the
// merge body to the caller's choice about the source branch, and to no key at
// all when the caller made none. GitLab applies the merge request's own
// force_remove_source_branch when the key is absent
// (MergeRequests::MergeService#delete_source_branch? fetches the param with
// that flag as its default) and keeps the branch on an explicit false. The
// handler used to overwrite every choice with the merge request's flag, so a
// branch the caller asked to keep was deleted (issue 1293).
func TestMerge_ShouldRemoveSourceBranch_IsTheCallersOrTheMergeRequests(t *testing.T) {
	tests := []struct {
		name  string
		input MergeInput
		want  map[string]string
	}{
		{"omitted leaves it to the merge request", MergeInput{}, map[string]string{"squash": "true"}},
		{"false keeps the branch", MergeInput{ShouldRemoveSourceBranch: new(false)}, map[string]string{"squash": "true", "should_remove_source_branch": "false"}},
		{"true deletes it", MergeInput{ShouldRemoveSourceBranch: new(true)}, map[string]string{"squash": "true", "should_remove_source_branch": "true"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := mergeAgainst(t, mrDeletingAndSquashing, tt.input)
			if err != nil {
				t.Fatalf("Merge() unexpected error: %v", err)
			}
			assertBodyKeys(t, body, tt.want)
		})
	}
}

// TestMerge_SquashFalseOnASquashingRequest_IsRefusedBeforeTheMerge holds a
// squash=false the merge request's own setting would overrule to a refusal
// that sends no merge. GitLab ignores squash=false on the merge route (it
// updates the merge request's squash only when the param is true) and
// squashes whenever the merge request does, so the merge would squash however
// the call was written; the handler used to send squash=true in its place and
// report the squashed merge as asked. The refusal names merge_request.update,
// which turns the merge request's squash off first.
func TestMerge_SquashFalseOnASquashingRequest_IsRefusedBeforeTheMerge(t *testing.T) {
	body, err := mergeAgainst(t, mrDeletingAndSquashing, MergeInput{Squash: new(false)})
	if err == nil {
		t.Fatal("Merge() succeeded, want a refusal of squash=false on a merge request that squashes on merge")
	}
	for _, want := range []string{"squash", "merge_request.update", "always"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Merge() error = %q, want it to mention %q", err, want)
			}
		})
	}
	if body != nil {
		t.Errorf("a merge was sent with body %v, want none", body)
	}
}

// TestMerge_SquashTrueOnASquashingRequest_IsSent holds a squash=true that
// agrees with the merge request's own setting to the merge it asks for: only
// a false the merge request would overrule is refused.
func TestMerge_SquashTrueOnASquashingRequest_IsSent(t *testing.T) {
	body, err := mergeAgainst(t, mrDeletingAndSquashing, MergeInput{Squash: new(true)})
	if err != nil {
		t.Fatalf("Merge() unexpected error: %v", err)
	}
	assertBodyKeys(t, body, map[string]string{"squash": "true"})
}

// TestMerge_SquashFalseOnARequestThatDoesNotSquash_IsSent holds an explicit
// false to the body when the merge request would not squash anyway, so the
// refusal above is reached only where GitLab would overrule the caller.
func TestMerge_SquashFalseOnARequestThatDoesNotSquash_IsSent(t *testing.T) {
	body, err := mergeAgainst(t, mrJSONCoverage, MergeInput{Squash: new(false)})
	if err != nil {
		t.Fatalf("Merge() unexpected error: %v", err)
	}
	assertBodyKeys(t, body, map[string]string{"squash": "false"})
}

// TestMerge_ExplicitSquashRespectedWhenNotEnforced verifies that when the MR
// has squash_on_merge=false, an explicit squash=true from the caller is
// preserved in the merge request.
func TestMerge_ExplicitSquashRespectedWhenNotEnforced(t *testing.T) {
	mrNoSquash := `{"id":100,"iid":1,"title":"Test MR","state":"opened","squash_on_merge":false,"force_remove_source_branch":false,"detailed_merge_status":"can_be_merged"}`

	var mergeRequestBody string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			testutil.RespondJSON(w, http.StatusOK, mrNoSquash)
		case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
				http.Error(w, "read request body", http.StatusInternalServerError)
				return
			}
			mergeRequestBody = string(body)
			testutil.RespondJSON(w, http.StatusOK, mrJSONCoverage)
		default:
			http.NotFound(w, r)
		}
	}))

	boolTrue := true
	out, err := Merge(context.Background(), client, MergeInput{
		ProjectID: testProjectID,
		MRIID:     1,
		Squash:    &boolTrue,
	})
	if err != nil {
		t.Fatalf("Merge() unexpected error: %v", err)
	}
	if out.IID != 1 {
		t.Errorf(fmtIIDWant, out.IID)
	}
	if !strings.Contains(mergeRequestBody, `"squash":true`) {
		t.Errorf("expected explicit squash=true to be preserved, got body: %s", mergeRequestBody)
	}
}

// TestMerge_AutoDetectGetFailsContinues verifies that if the pre-fetch GET
// fails, Merge still proceeds with the merge attempt without auto-detected values.
func TestMerge_AutoDetectGetFailsContinues(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
		case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
			testutil.RespondJSON(w, http.StatusOK, mrJSONCoverage)
		default:
			http.NotFound(w, r)
		}
	}))

	out, err := Merge(context.Background(), client, MergeInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err != nil {
		t.Fatalf("Merge() unexpected error: %v", err)
	}
	if out.IID != 1 {
		t.Errorf(fmtIIDWant, out.IID)
	}
}

// TestMerge_405PipelineRunning verifies that when merge returns 405 and the
// pre-fetched MR has detailed_merge_status=ci_still_running, the error message
// includes the pipeline blocker and suggests auto_merge.
func TestMerge_405PipelineRunning(t *testing.T) {
	mrRunning := `{"id":100,"iid":1,"title":"Test MR","state":"opened","detailed_merge_status":"ci_still_running","has_conflicts":false,"blocking_discussions_resolved":true,"draft":false}`

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			testutil.RespondJSON(w, http.StatusOK, mrRunning)
		case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
			testutil.RespondJSON(w, http.StatusMethodNotAllowed, `{"message":"405 Method Not Allowed"}`)
		default:
			http.NotFound(w, r)
		}
	}))

	_, err := Merge(context.Background(), client, MergeInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err == nil {
		t.Fatal("Merge() expected error, got nil")
	}
	if !strings.Contains(err.Error(), "ci_still_running") && !strings.Contains(err.Error(), "pipeline is still running") {
		t.Errorf("expected pipeline-related diagnostic, got: %v", err)
	}
	if !strings.Contains(err.Error(), "auto_merge") {
		t.Errorf("expected auto_merge suggestion, got: %v", err)
	}
}

// TestMerge_405Draft verifies that merging a draft MR returns a diagnostic
// error mentioning the draft status.
func TestMerge_405Draft(t *testing.T) {
	mrDraft := `{"id":100,"iid":1,"title":"Draft: Test MR","state":"opened","detailed_merge_status":"draft_status","has_conflicts":false,"blocking_discussions_resolved":true,"draft":true}`

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			testutil.RespondJSON(w, http.StatusOK, mrDraft)
		case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
			testutil.RespondJSON(w, http.StatusMethodNotAllowed, `{"message":"405 Method Not Allowed"}`)
		default:
			http.NotFound(w, r)
		}
	}))

	_, err := Merge(context.Background(), client, MergeInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err == nil {
		t.Fatal("Merge() expected error, got nil")
	}
	if !strings.Contains(err.Error(), "draft") {
		t.Errorf("expected draft diagnostic, got: %v", err)
	}
}

// TestMerge_405Conflicts verifies that merging an MR with conflicts returns
// a diagnostic error mentioning conflicts.
func TestMerge_405Conflicts(t *testing.T) {
	mrConflict := `{"id":100,"iid":1,"title":"Test MR","state":"opened","detailed_merge_status":"conflict","has_conflicts":true,"blocking_discussions_resolved":true,"draft":false}`

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			testutil.RespondJSON(w, http.StatusOK, mrConflict)
		case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
			testutil.RespondJSON(w, http.StatusMethodNotAllowed, `{"message":"405 Method Not Allowed"}`)
		default:
			http.NotFound(w, r)
		}
	}))

	_, err := Merge(context.Background(), client, MergeInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err == nil {
		t.Fatal("Merge() expected error, got nil")
	}
	if !strings.Contains(err.Error(), "conflict") {
		t.Errorf("expected conflict diagnostic, got: %v", err)
	}
}

// TestMerge_405UnresolvedDiscussions verifies that merging an MR with unresolved
// discussions returns a diagnostic error mentioning discussions.
func TestMerge_405UnresolvedDiscussions(t *testing.T) {
	mrDiscussions := `{"id":100,"iid":1,"title":"Test MR","state":"opened","detailed_merge_status":"discussions_not_resolved","has_conflicts":false,"blocking_discussions_resolved":false,"draft":false}`

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			testutil.RespondJSON(w, http.StatusOK, mrDiscussions)
		case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
			testutil.RespondJSON(w, http.StatusMethodNotAllowed, `{"message":"405 Method Not Allowed"}`)
		default:
			http.NotFound(w, r)
		}
	}))

	_, err := Merge(context.Background(), client, MergeInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err == nil {
		t.Fatal("Merge() expected error, got nil")
	}
	if !strings.Contains(err.Error(), "discussion") {
		t.Errorf("expected discussions diagnostic, got: %v", err)
	}
}

// TestMerge_405NotApproved verifies that merging an unapproved MR returns
// a diagnostic error about missing approvals.
func TestMerge_405NotApproved(t *testing.T) {
	mrNotApproved := `{"id":100,"iid":1,"title":"Test MR","state":"opened","detailed_merge_status":"not_approved","has_conflicts":false,"blocking_discussions_resolved":true,"draft":false}`

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			testutil.RespondJSON(w, http.StatusOK, mrNotApproved)
		case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
			testutil.RespondJSON(w, http.StatusMethodNotAllowed, `{"message":"405 Method Not Allowed"}`)
		default:
			http.NotFound(w, r)
		}
	}))

	_, err := Merge(context.Background(), client, MergeInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err == nil {
		t.Fatal("Merge() expected error, got nil")
	}
	if !strings.Contains(err.Error(), "approv") {
		t.Errorf("expected approval diagnostic, got: %v", err)
	}
}

// TestMerge_405FallbackWhenPrefetchFails verifies that when both the pre-fetch
// GET and merge PUT fail, the error falls back to the generic WrapErr message
// without diagnostics.
func TestMerge_405FallbackWhenPrefetchFails(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
		case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
			testutil.RespondJSON(w, http.StatusMethodNotAllowed, `{"message":"405 Method Not Allowed"}`)
		default:
			http.NotFound(w, r)
		}
	}))

	_, err := Merge(context.Background(), client, MergeInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err == nil {
		t.Fatal("Merge() expected error, got nil")
	}
	// Should fall back to generic WrapErr since pre-fetch failed
	if !strings.Contains(err.Error(), "mrMerge") {
		t.Errorf("expected mrMerge prefix, got: %v", err)
	}
}

// TestMerge_405MultipleBlockers verifies that when multiple blockers exist,
// they are all listed in the error message.
func TestMerge_405MultipleBlockers(t *testing.T) {
	mrMultiple := `{"id":100,"iid":1,"title":"Draft: Test","state":"opened","detailed_merge_status":"ci_still_running","has_conflicts":true,"blocking_discussions_resolved":false,"draft":true}`

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			testutil.RespondJSON(w, http.StatusOK, mrMultiple)
		case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
			testutil.RespondJSON(w, http.StatusMethodNotAllowed, `{"message":"405 Method Not Allowed"}`)
		default:
			http.NotFound(w, r)
		}
	}))

	_, err := Merge(context.Background(), client, MergeInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err == nil {
		t.Fatal("Merge() expected error, got nil")
	}
	errMsg := err.Error()
	if !strings.Contains(errMsg, "pipeline") {
		t.Errorf("expected pipeline blocker, got: %v", err)
	}
	if !strings.Contains(errMsg, "draft") {
		t.Errorf("expected draft blocker, got: %v", err)
	}
	if !strings.Contains(errMsg, "conflict") {
		t.Errorf("expected conflict blocker, got: %v", err)
	}
	if !strings.Contains(errMsg, "discussion") {
		t.Errorf("expected discussion blocker, got: %v", err)
	}
}

// movedProjectBody is GitLab's answer to a request other than a GET that names
// a moved project by its old path (find_project! in lib/api/helpers.rb at
// v19.4.1-ee), and wantMovedProjectRetry the part of the description
// toolutil gives it that names the way out.
const (
	movedProjectBody      = `{"message":"Non GET methods are not allowed for moved projects"}`
	wantMovedProjectRetry = "Retry with the numeric project ID or the current path, both of which project.get returns for the old path"
)

// TestMerge_MovedProjectOldPath_IsNotDiagnosedAsABlocker verifies that a merge
// naming a moved project by its old path is told to retry with the ID, rather
// than told what blocks the merge request.
//
// The pre-fetch is a GET, which GitLab follows to the project's new location,
// so it answers the merge request, here a draft with a pipeline running. The
// merge is a PUT, which GitLab refuses with 405 before it looks at the merge
// request at all, and the handler used to answer that 405 with the blockers
// it read, which are not why the merge was refused and which a model would
// try to clear.
func TestMerge_MovedProjectOldPath_IsNotDiagnosedAsABlocker(t *testing.T) {
	const oldPath = "e2e-group/old-name"
	mrBlocked := `{"id":100,"iid":1,"title":"Draft: Test","state":"opened","detailed_merge_status":"ci_still_running","has_conflicts":false,"blocking_discussions_resolved":true,"draft":true}`
	var fetched atomic.Bool
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/"+oldPath+"/merge_requests/1":
			http.Redirect(w, r, pathMR1, http.StatusMovedPermanently)
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			fetched.Store(true)
			testutil.RespondJSON(w, http.StatusOK, mrBlocked)
		case r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/"+oldPath+"/merge_requests/1/merge":
			testutil.RespondJSON(w, http.StatusMethodNotAllowed, movedProjectBody)
		default:
			http.NotFound(w, r)
		}
	}))

	_, err := Merge(t.Context(), client, MergeInput{ProjectID: oldPath, MRIID: 1})
	if err == nil {
		t.Fatal("Merge() error = nil, want the 405 reported")
	}
	if !fetched.Load() {
		t.Fatal("the pre-fetch did not follow the redirect to the project's new location, so the blockers were never read")
	}
	if !strings.Contains(err.Error(), wantMovedProjectRetry) {
		t.Errorf("Merge() error = %q, want it to name the retry with the ID", err)
	}
	if strings.Contains(err.Error(), "cannot be merged") {
		t.Errorf("Merge() error = %q, must not diagnose a blocker GitLab never reached", err)
	}
}

// TestFormatMarkdown_MergedState covers merged-by, closed-by, ProjectPath,
// Milestone, PipelineID with web URL, ChangesCount, and Description branches.
func TestFormatMarkdown_MergedState(t *testing.T) {
	md := FormatMarkdown(Output{
		IID: 5, Title: "merged MR", State: "merged",
		SourceBranch: "feat", TargetBranch: "main",
		DetailedMergeStatus: "merged",
		References:          &toolutil.ReferencesOutput{Full: "group/project!5"},
		Milestone:           &toolutil.MRMilestoneOutput{Title: "v1.0"},
		Pipeline:            &toolutil.PipelineInfoOutput{ID: 42, WebURL: "https://pipeline"},
		ChangesCount:        "3", MergeUser: &toolutil.BasicUserOutput{Username: "alice"}, MergedAt: testCreatedAt,
	})
	for _, want := range []string{"group/project", "v1.0", "[#42](https://pipeline)", "3 files", "@alice"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("missing %q in merged MR markdown", want)
			}
		})
	}
}

// TestFormatMarkdown_ClosedState verifies that FormatMarkdown renders the
// closed_by username and a bare pipeline ID (no URL) when the MR is in the
// closed state with no pipeline web URL.
func TestFormatMarkdown_ClosedState(t *testing.T) {
	md := FormatMarkdown(Output{
		IID: 6, Title: "closed MR", State: "closed",
		SourceBranch: "fix", TargetBranch: "main", DetailedMergeStatus: "cannot_be_merged",
		ClosedBy: &toolutil.BasicUserOutput{Username: "bob"}, ClosedAt: testCreatedAt,
		Pipeline: &toolutil.PipelineInfoOutput{ID: 99},
	})
	if !strings.Contains(md, "@bob") {
		t.Error("expected closed-by in output")
	}
	if !strings.Contains(md, "#99") {
		t.Error("expected pipeline ID without URL")
	}
}

// TestApprove_Forbidden covers the 403 auth/permissions hint branch.
func TestApprove_Forbidden(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Approve(context.Background(), client, ApproveInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "self-approval") {
		t.Errorf("expected self-approval hint, got: %v", err)
	}
}

// TestApprove_NotFound verifies that Approve surfaces a Premium-feature
// hint in the error message when the GitLab API responds with 404.
func TestApprove_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404"}`)
	}))
	_, err := Approve(context.Background(), client, ApproveInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "Premium") {
		t.Errorf("expected Premium hint, got: %v", err)
	}
}

// TestApprove_GenericError verifies that Approve returns an error for an
// unclassified 400 Bad Request response.
func TestApprove_GenericError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"bad"}`)
	}))
	_, err := Approve(context.Background(), client, ApproveInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestSubscribe_EOF covers the 304/EOF fallback to Get.
func TestSubscribe_EOF(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/subscribe") {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, mrJSONMinimalMR)
	})
	client := testutil.NewTestClient(t, mux)
	out, err := Subscribe(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 3})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.IID != 3 {
		t.Errorf("IID = %d, want 3", out.IID)
	}
}

// TestSubscribe_APIError verifies that Subscribe returns an error when
// the GitLab API responds with 403 Forbidden.
func TestSubscribe_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Subscribe(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestUnsubscribe_EOF verifies that Unsubscribe falls back to Get when
// the subscribe endpoint responds with 304 Not Modified (already
// unsubscribed), returning the current MR state.
func TestUnsubscribe_EOF(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/unsubscribe") {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, mrJSONMinimalMR)
	})
	client := testutil.NewTestClient(t, mux)
	out, err := Unsubscribe(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 3})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.IID != 3 {
		t.Errorf("IID = %d, want 3", out.IID)
	}
}

// TestUnsubscribe_APIError verifies that Unsubscribe returns an error
// when the GitLab API responds with 403 Forbidden.
func TestUnsubscribe_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Unsubscribe(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestUpdate_NotFound verifies that Update returns an error containing a
// merge_request.list hint when the GitLab API responds with 404.
func TestUpdate_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404"}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "merge_request.list") {
		t.Errorf("expected hint, got: %v", err)
	}
}

// TestUpdate_GenericError verifies that Update returns an error when the
// GitLab API responds with 403 Forbidden.
func TestUpdate_GenericError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestDelete_APIError verifies that Delete returns an error when the
// GitLab API responds with 403 Forbidden.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestRebase_APIError verifies that Rebase returns an error when the
// GitLab API responds with 403 Forbidden.
func TestRebase_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Rebase(context.Background(), client, RebaseInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestCommits_APIError verifies that Commits returns an error when the
// GitLab API responds with 403 Forbidden.
func TestCommits_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Commits(context.Background(), client, CommitsInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestPipelines_APIError verifies that Pipelines returns an error when
// the GitLab API responds with 403 Forbidden.
func TestPipelines_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Pipelines(context.Background(), client, PipelinesInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestUnapprove_APIError verifies that Unapprove returns an error when
// the GitLab API responds with 403 Forbidden.
func TestUnapprove_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Unapprove(context.Background(), client, UnapproveInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestCancelAutoMerge_MethodNotAllowed verifies that CancelAutoMerge
// surfaces the nothing-to-cancel hint, naming the field merge_request.get
// publishes, when the GitLab API responds with 405 Method Not Allowed.
func TestCancelAutoMerge_MethodNotAllowed(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusMethodNotAllowed, `{"message":"405"}`)
	}))
	_, err := CancelAutoMerge(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), wantAutoMergeFieldHint) {
		t.Errorf("expected the nothing-to-cancel hint naming %q, got: %v", wantAutoMergeFieldHint, err)
	}
}

// TestCreate_APIError verifies that Create returns an error when the
// GitLab API responds with 403 Forbidden.
func TestCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID, SourceBranch: "feat", TargetBranch: "main", Title: "test",
	})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestSetTimeEstimate_APIError verifies that SetTimeEstimate returns an
// error when the GitLab API responds with 403 Forbidden.
func TestSetTimeEstimate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := SetTimeEstimate(context.Background(), client, SetTimeEstimateInput{
		ProjectID: testProjectID, MRIID: 1, Duration: "1h",
	})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestResetTimeEstimate_APIError verifies that ResetTimeEstimate returns
// an error when the GitLab API responds with 403 Forbidden.
func TestResetTimeEstimate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := ResetTimeEstimate(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestAddSpentTime_APIError verifies that AddSpentTime returns an error
// when the GitLab API responds with 403 Forbidden.
func TestAddSpentTime_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := AddSpentTime(context.Background(), client, AddSpentTimeInput{
		ProjectID: testProjectID, MRIID: 1, Duration: "2h",
	})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestResetSpentTime_APIError verifies that ResetSpentTime returns an
// error when the GitLab API responds with 403 Forbidden.
func TestResetSpentTime_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := ResetSpentTime(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestGetTimeStats_APIError verifies that GetTimeStats returns an error
// when the GitLab API responds with 403 Forbidden.
func TestGetTimeStats_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := GetTimeStats(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestParticipants_APIError verifies that Participants returns an error
// when the GitLab API responds with 403 Forbidden.
func TestParticipants_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Participants(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestReviewers_APIError verifies that Reviewers returns an error when
// the GitLab API responds with 403 Forbidden.
func TestReviewers_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Reviewers(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestCreatePipeline_APIError verifies that CreatePipeline returns an
// error when the GitLab API responds with 403 Forbidden.
func TestCreatePipeline_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := CreatePipeline(context.Background(), client, CreatePipelineInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestIssuesClosed_APIError verifies that IssuesClosed returns an error
// when the GitLab API responds with 403 Forbidden.
func TestIssuesClosed_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := IssuesClosed(context.Background(), client, IssuesClosedInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestRelatedIssues_APIError_Forbidden verifies that RelatedIssues returns
// an error when the GitLab API responds with 403 Forbidden.
func TestRelatedIssues_APIError_Forbidden(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := RelatedIssues(context.Background(), client, RelatedIssuesInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestActionSpecs_MRGetRoute verifies the canonical MR get route output.
func TestActionSpecs_MRGetRoute(t *testing.T) {
	const respJSON = `{"id":100,"iid":5,"project_id":42,"title":"T","description":"","state":"opened","source_branch":"f","target_branch":"main","author":{"username":"a"}}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v4/projects/42/merge_requests/5") {
			testutil.RespondJSON(w, http.StatusOK, respJSON)
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := mergeRequestSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_mr_get"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "merge_request_iid": 5})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(Output)
	if !ok {
		t.Fatalf("result type = %T, want Output", result)
	}
	if out.IID != 5 || out.ProjectID != 42 {
		t.Fatalf("MR output = %#v, want IID 5 project 42", out)
	}
}

// TestActionSpecs_MRGetNotFound verifies the canonical get route preserves rich 404 output.
func TestActionSpecs_MRGetNotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	byTool := mergeRequestSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_mr_get"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "merge_request_iid": 5})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	if _, ok := result.(mergeRequestNotFoundOutput); !ok {
		t.Fatalf("result type = %T, want mergeRequestNotFoundOutput", result)
	}
}

// TestFormatMergeRequestNotFound verifies not-found result formatting for merge requests.
func TestFormatMergeRequestNotFound(t *testing.T) {
	result := formatMergeRequestNotFound(mergeRequestNotFoundOutput{Identifier: "!5 in project 42"})
	if result == nil || !result.IsError {
		t.Fatalf("formatMergeRequestNotFound() = %+v, want error result", result)
	}
}

// TestActionSpecs_DeleteOutputErrors verifies MR delete-style wrappers propagate backend failures.
func TestActionSpecs_DeleteOutputErrors(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	byTool := mergeRequestSpecsByTool(t, ActionSpecs(client))

	tests := []struct {
		tool string
		args map[string]any
	}{
		{"gitlab_mr_unapprove", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_delete", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_dependency_delete", map[string]any{"project_id": "42", "merge_request_iid": 1, "blocking_merge_request_id": 100}},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			_, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err == nil {
				t.Fatalf("expected route error for %s", tt.tool)
			}
		})
	}
}

// TestCatalogSurface_DestructiveConfirmDeclined verifies destructive MR tools return early when confirmation is declined.
func TestCatalogSurface_DestructiveConfirmDeclined(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	byTool := mergeRequestSpecsByTool(t, ActionSpecs(client))

	for _, tt := range []struct {
		toolName string
		args     map[string]any
	}{
		{toolName: "gitlab_mr_merge", args: map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{toolName: "gitlab_mr_delete", args: map[string]any{"project_id": "42", "merge_request_iid": 1}},
	} {
		t.Run(tt.toolName, func(t *testing.T) {
			server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: testVersion}, nil)
			toolutil.RegisterSurfaceToolFromSpec(server, byTool[tt.toolName], toolutil.SurfaceToolRegisterOptions{
				Description: "Test merge request destructive confirmation.",
				Icons:       toolutil.IconMR,
			})

			st, ct := mcp.NewInMemoryTransports()
			ctx := context.Background()
			serverSession, err := server.Connect(ctx, st, nil)
			if err != nil {
				t.Fatalf("server connect: %v", err)
			}
			mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: testVersion}, &mcp.ClientOptions{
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

			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tt.toolName, Arguments: tt.args})
			if err != nil {
				t.Fatalf("CallTool error: %v", err)
			}
			if result == nil {
				t.Fatal("expected non-nil result for declined confirmation")
			}
		})
	}
}

// mergeRequestSpecsByTool supports merge request specs by tool assertions in mergerequests tests.
func mergeRequestSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}

// TestShapeConverters_EdgeBranches exercises the nil/empty/zero branches of the
// local output-shape converters introduced by the 1:1 output migration so that
// every guard path (nil pointers, nil slice elements, all-nil slices, zero
// times) is covered.
func TestShapeConverters_EdgeBranches(t *testing.T) {
	if got := toolutil.FormatISOTimePtr(nil); got != "" {
		t.Errorf("toolutil.FormatISOTimePtr(nil) = %q, want empty", got)
	}
	iso := gl.ISOTime(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	if got := toolutil.FormatISOTimePtr(&iso); got != "2026-01-02" {
		t.Errorf("formatISOTimePtr = %q, want 2026-01-02", got)
	}
	if got := formatTimeValue(time.Time{}); got != "" {
		t.Errorf("formatTimeValue(zero) = %q, want empty", got)
	}
	nonZero := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if got := formatTimeValue(nonZero); got != "2026-01-02T03:04:05Z" {
		t.Errorf("formatTimeValue(non-zero) = %q, want RFC3339", got)
	}
	if got := derefString(nil); got != "" {
		t.Errorf("derefString(nil) = %q, want empty", got)
	}
	s := "v1.0"
	if got := derefString(&s); got != "v1.0" {
		t.Errorf("derefString = %q, want v1.0", got)
	}
	if got := labelOptionsToStrings(nil); len(got) != 0 {
		t.Errorf("labelOptionsToStrings(nil) = %v, want empty", got)
	}
	labels := gl.LabelOptions{"a", "b"}
	if got := labelOptionsToStrings(&labels); len(got) != 2 {
		t.Errorf("labelOptionsToStrings = %v, want 2", got)
	}
	// basicUserOutputs: nil-element skipped and all-nil collapses to nil.
	if got := toolutil.NewBasicUserOutputs([]*gl.BasicUser{nil}); got != nil {
		t.Errorf("toolutil.NewBasicUserOutputs(all-nil) = %v, want nil", got)
	}
	mixed := toolutil.NewBasicUserOutputs([]*gl.BasicUser{nil, {Username: "x"}})
	if len(mixed) != 1 || mixed[0].Username != "x" {
		t.Errorf("toolutil.NewBasicUserOutputs(mixed) = %v, want [x]", mixed)
	}
	// labelDetailsOutputs: empty -> nil, all-nil -> nil, populated path.
	if got := toolutil.NewLabelDetailsOutputs(nil); got != nil {
		t.Errorf("toolutil.NewLabelDetailsOutputs(nil) = %v, want nil", got)
	}
	if got := toolutil.NewLabelDetailsOutputs([]*gl.LabelDetails{nil}); got != nil {
		t.Errorf("toolutil.NewLabelDetailsOutputs(all-nil) = %v, want nil", got)
	}
	ld := toolutil.NewLabelDetailsOutputs([]*gl.LabelDetails{nil, {ID: 1, Name: "bug"}})
	if len(ld) != 1 || ld[0].Name != "bug" {
		t.Errorf("toolutil.NewLabelDetailsOutputs(mixed) = %v, want [bug]", ld)
	}
	if got := toolutil.NewPipelineDetailedStatusOutput(nil); got != nil {
		t.Errorf("toolutil.NewPipelineDetailedStatusOutput(nil) = %v, want nil", got)
	}
	if got := toolutil.NewPipelineDetailedStatusOutput(&gl.DetailedStatus{Text: "running"}); got == nil || got.Text != "running" {
		t.Errorf("pipelineDetailedStatusOutput = %v, want text running", got)
	}
}

// TestPipelineDetailedStatusOutput_Illustration verifies the detailed-status
// converter maps the SDK illustration object onto the canonical illustration
// key when an image is present and leaves it nil when the image is empty.
func TestPipelineDetailedStatusOutput_Illustration(t *testing.T) {
	if got := toolutil.NewPipelineDetailedStatusOutput(&gl.DetailedStatus{Text: "running"}); got == nil || got.Illustration != nil {
		t.Errorf("pipelineDetailedStatusOutput (no illustration) = %v, want nil illustration", got)
	}
	withIllustration := toolutil.NewPipelineDetailedStatusOutput(&gl.DetailedStatus{
		Text:         "failed",
		Illustration: gl.DetailedStatusIllustration{Image: "https://example.com/img.svg"},
	})
	if withIllustration == nil || withIllustration.Illustration == nil ||
		withIllustration.Illustration.Image != "https://example.com/img.svg" {
		t.Errorf("pipelineDetailedStatusOutput illustration = %v, want image set", withIllustration)
	}
}

// TestBuildListOptions_AnEmptyList_LeavesItsOptionUnset verifies that an
// empty list filter leaves its option nil rather than pointing it at an empty
// list, which is what keeps an unset filter out of the request: client-go
// encodes a non-nil pointer to a list however little it holds.
func TestBuildListOptions_AnEmptyList_LeavesItsOptionUnset(t *testing.T) {
	opts, err := buildListOptions(ListInput{ProjectID: testProjectID, IIDs: []int64{}})
	if err != nil {
		t.Fatalf("buildListOptions() unexpected error: %v", err)
	}
	if opts.IIDs != nil {
		t.Errorf("IIDs = %v, want nil for an empty list", *opts.IIDs)
	}
}

// TestMarkdownHelpers_EdgeBranches exercises the nil/empty branches of the
// markdown helper functions added for the output migration.
func TestMarkdownHelpers_EdgeBranches(t *testing.T) {
	if got := mrProjectPath(Output{References: &toolutil.ReferencesOutput{Full: "noseparator"}}); got != "" {
		t.Errorf("mrProjectPath(no-sep) = %q, want empty", got)
	}
	if got := mrProjectPath(Output{References: &toolutil.ReferencesOutput{Full: "!5"}}); got != "" {
		t.Errorf("mrProjectPath(!5) = %q, want empty", got)
	}
	if got := mrProjectPath(Output{References: &toolutil.ReferencesOutput{Full: "group/project!5"}}); got != "group/project" {
		t.Errorf("mrProjectPath(group/project!5) = %q, want group/project", got)
	}
	if got := userName(nil); got != "" {
		t.Errorf("userName(nil) = %q, want empty", got)
	}
	if got := userNames([]*toolutil.BasicUserOutput{nil, {Username: "x"}}); len(got) != 1 || got[0] != "x" {
		t.Errorf("userNames(mixed) = %v, want [x]", got)
	}
}

// captureQueryHandler is a tiny helper returning a handler that records the query
// values of the first matching request and replies with an empty paginated
// list. The captured url.Values are written through the provided pointer.
func captureQueryHandler(t *testing.T, method, path string, captured *url.Values) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == method && r.URL.Path == path {
			*captured = r.URL.Query()
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
			return
		}
		http.NotFound(w, r)
	}
}

// assertQuery fails the test when the captured query does not contain the
// expected key/value pair.
func assertQuery(t *testing.T, q url.Values, key, want string) {
	t.Helper()
	if got := q.Get(key); got != want {
		t.Errorf("query %q = %q, want %q (all=%v)", key, got, want, q)
	}
}

// assertUsernameList holds the approver usernames of a listing to the one
// spelling GitLab reads as a list, approved_by_usernames[]. Under the bare key
// it answers 400 to anything but None or Any, whatever the number of names.
func assertUsernameList(t *testing.T, q url.Values, want ...string) {
	t.Helper()
	if got := q["approved_by_usernames[]"]; !slices.Equal(got, want) {
		t.Errorf("approved_by_usernames[] = %v, want %v (all=%v)", got, want, q)
	}
	if q.Has("approved_by_usernames") {
		t.Errorf("approved_by_usernames was sent under the bare key GitLab refuses a name in (all=%v)", q)
	}
}

// assertNoOrdering fails when q carries order_by or sort, which the per-MR
// list routes do not declare (issue 1670).
func assertNoOrdering(t *testing.T, q url.Values) {
	t.Helper()
	for _, key := range []string{"order_by", "sort"} {
		if q.Has(key) {
			t.Errorf("query carries %q = %q, want it absent (all=%v)", key, q.Get(key), q)
		}
	}
}

// TestList_NewFilterFields_ReachQuery verifies that every newly added project
// list filter (author/assignee/reviewer IDs, approvals, environment, reaction,
// view, wip, deployment dates, label-detail/recheck toggles, not_author) is
// encoded onto the outgoing project merge requests request.
func TestList_NewFilterFields_ReachQuery(t *testing.T) {
	var q url.Values
	client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, pathMRs, &q))

	boolTrue := true
	_, err := List(context.Background(), client, ListInput{
		ProjectID:              testProjectID,
		NotAuthorUsername:      "mallory",
		ReviewerUsername:       "rita",
		Environment:            "production",
		MyReactionEmoji:        "thumbsup",
		View:                   "simple",
		WIP:                    "no",
		AuthorID:               7,
		AssigneeID:             "8",
		ReviewerID:             "9",
		ApproverIDs:            toolutil.ApproverIDsFilter{"11", "12"},
		ApprovedByIDs:          toolutil.ApproverIDsFilter{"13"},
		ApprovedByUsernames:    []string{"alice", "bob"},
		WithLabelsDetails:      &boolTrue,
		WithMergeStatusRecheck: &boolTrue,
		DeployedAfter:          "2025-01-01T00:00:00Z",
		DeployedBefore:         "2025-12-31T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if q.Has("non_archived") {
		t.Errorf("non_archived sent to a route that does not declare it (all=%v)", q)
	}
	assertQuery(t, q, "not[author_username]", "mallory")
	assertQuery(t, q, "reviewer_username", "rita")
	assertQuery(t, q, "environment", "production")
	assertQuery(t, q, "my_reaction_emoji", "thumbsup")
	assertQuery(t, q, "view", "simple")
	assertQuery(t, q, "wip", "no")
	assertQuery(t, q, "author_id", "7")
	assertQuery(t, q, "assignee_id", "8")
	assertQuery(t, q, "reviewer_id", "9")
	assertQuery(t, q, "with_labels_details", "true")
	assertQuery(t, q, "with_merge_status_recheck", "true")
	if got := q["approver_ids[]"]; !slices.Equal(got, []string{"11", "12"}) {
		t.Errorf("approver_ids[] = %v, want [11 12]", got)
	}
	if got := q["approved_by_ids[]"]; !slices.Equal(got, []string{"13"}) {
		t.Errorf("approved_by_ids[] = %v, want [13]", got)
	}
	assertUsernameList(t, q, "alice", "bob")
	if q.Get("deployed_after") == "" {
		t.Errorf("deployed_after missing (all=%v)", q)
	}
	if q.Get("deployed_before") == "" {
		t.Errorf("deployed_before missing (all=%v)", q)
	}
}

// TestList_ApproverLiteral_ReachesQuery verifies that the "None" / "Any"
// approver literals survive the whole path and reach GitLab as a bare value,
// not as an indexed ID list. Without this the filter is unreachable through
// the MCP, since the SDK only accepts them through ApproverIDsValue.
func TestList_ApproverLiteral_ReachesQuery(t *testing.T) {
	var q url.Values
	client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, pathMRs, &q))

	_, err := List(context.Background(), client, ListInput{
		ProjectID:     testProjectID,
		ApprovedByIDs: toolutil.ApproverIDsFilter{"None"},
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	assertQuery(t, q, "approved_by_ids", "None")
	if _, indexed := q["approved_by_ids[]"]; indexed {
		t.Errorf("approved_by_ids was sent as an indexed list, want a bare literal (all=%v)", q)
	}
}

// TestList_ApproverFilterInvalid_ReturnsError verifies that combining a
// literal with user IDs is rejected before any request is issued, rather than
// silently returning a differently-filtered result set.
func TestList_ApproverFilterInvalid_ReturnsError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		t.Error("request issued despite an invalid approver filter")
	}))

	_, err := List(context.Background(), client, ListInput{
		ProjectID:     testProjectID,
		ApprovedByIDs: toolutil.ApproverIDsFilter{"None", "7"},
	})
	if err == nil {
		t.Fatal("List() error = nil, want an invalid-filter error")
	}
	if !strings.Contains(err.Error(), "approved_by_ids") {
		t.Errorf("List() error = %q, want it to name approved_by_ids", err)
	}
}

// TestListGlobal_NewFilterFields_ReachQuery verifies the new global list
// filters (approved plus author/assignee/reviewer IDs, in, view, wip, reaction,
// not_author, label toggles, non_archived) reach the global request.
func TestListGlobal_NewFilterFields_ReachQuery(t *testing.T) {
	var q url.Values
	client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, "/api/v4/merge_requests", &q))

	boolTrue := true
	_, err := ListGlobal(context.Background(), client, ListGlobalInput{
		NotAuthorUsername:      "mallory",
		In:                     "title,description",
		MyReactionEmoji:        "rocket",
		View:                   "simple",
		WIP:                    "yes",
		AuthorID:               1,
		AssigneeID:             "2",
		ReviewerID:             "3",
		ApproverIDs:            toolutil.ApproverIDsFilter{"4"},
		ApprovedByIDs:          toolutil.ApproverIDsFilter{"5", "6"},
		ApprovedByUsernames:    []string{"alice", "bob"},
		WithLabelsDetails:      &boolTrue,
		WithMergeStatusRecheck: &boolTrue,
		NonArchived:            &boolTrue,
	})
	if err != nil {
		t.Fatalf("ListGlobal() unexpected error: %v", err)
	}
	assertQuery(t, q, "not[author_username]", "mallory")
	assertQuery(t, q, "in", "title,description")
	assertQuery(t, q, "my_reaction_emoji", "rocket")
	assertQuery(t, q, "view", "simple")
	assertQuery(t, q, "wip", "yes")
	assertQuery(t, q, "author_id", "1")
	assertQuery(t, q, "assignee_id", "2")
	assertQuery(t, q, "reviewer_id", "3")
	assertQuery(t, q, "with_labels_details", "true")
	assertQuery(t, q, "with_merge_status_recheck", "true")
	assertQuery(t, q, "non_archived", "true")
	if got := q["approver_ids[]"]; !slices.Equal(got, []string{"4"}) {
		t.Errorf("approver_ids[] = %v, want [4]", got)
	}
	if got := q["approved_by_ids[]"]; !slices.Equal(got, []string{"5", "6"}) {
		t.Errorf("approved_by_ids[] = %v, want [5 6]", got)
	}
	assertUsernameList(t, q, "alice", "bob")
}

// TestListGroup_NewFilterFields_ReachQuery verifies the new group list filters
// reach the group request, the approver filters among them (group listing has
// no environment/deployment filters).
func TestListGroup_NewFilterFields_ReachQuery(t *testing.T) {
	var q url.Values
	client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, "/api/v4/groups/99/merge_requests", &q))

	boolTrue := true
	_, err := ListGroup(context.Background(), client, ListGroupInput{
		GroupID:                "99",
		NotAuthorUsername:      "mallory",
		In:                     "title",
		MyReactionEmoji:        "eyes",
		View:                   "simple",
		WIP:                    "no",
		AuthorID:               10,
		AssigneeID:             "20",
		ReviewerID:             "30",
		ApproverIDs:            toolutil.ApproverIDsFilter{"40"},
		ApprovedByIDs:          toolutil.ApproverIDsFilter{"50"},
		ApprovedByUsernames:    []string{"carol"},
		WithLabelsDetails:      &boolTrue,
		WithMergeStatusRecheck: &boolTrue,
		NonArchived:            &boolTrue,
	})
	if err != nil {
		t.Fatalf("ListGroup() unexpected error: %v", err)
	}
	assertQuery(t, q, "not[author_username]", "mallory")
	assertQuery(t, q, "in", "title")
	assertQuery(t, q, "my_reaction_emoji", "eyes")
	assertQuery(t, q, "view", "simple")
	assertQuery(t, q, "wip", "no")
	assertQuery(t, q, "author_id", "10")
	assertQuery(t, q, "assignee_id", "20")
	assertQuery(t, q, "reviewer_id", "30")
	assertQuery(t, q, "with_labels_details", "true")
	assertQuery(t, q, "with_merge_status_recheck", "true")
	assertQuery(t, q, "non_archived", "true")
	if got := q["approver_ids[]"]; !slices.Equal(got, []string{"40"}) {
		t.Errorf("approver_ids[] = %v, want [40]", got)
	}
	if got := q["approved_by_ids[]"]; !slices.Equal(got, []string{"50"}) {
		t.Errorf("approved_by_ids[] = %v, want [50]", got)
	}
	assertUsernameList(t, q, "carol")
}

// TestCommits_SendsNoOrdering verifies that no order_by or sort reaches the MR
// commits list request.
func TestCommits_SendsNoOrdering(t *testing.T) {
	var q url.Values
	client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, pathMR1+"/commits", &q))

	_, err := Commits(context.Background(), client, CommitsInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err != nil {
		t.Fatalf("Commits() unexpected error: %v", err)
	}
	assertNoOrdering(t, q)
}

// TestIssuesClosed_SendsNoOrdering verifies that no order_by or sort reaches
// the issues-closed-on-merge request.
func TestIssuesClosed_SendsNoOrdering(t *testing.T) {
	var q url.Values
	client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, pathMR1+"/closes_issues", &q))

	_, err := IssuesClosed(context.Background(), client, IssuesClosedInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err != nil {
		t.Fatalf("IssuesClosed() unexpected error: %v", err)
	}
	assertNoOrdering(t, q)
}

// TestRelatedIssues_SendsNoOrdering verifies that no order_by or sort reaches
// the related-issues request.
func TestRelatedIssues_SendsNoOrdering(t *testing.T) {
	var q url.Values
	client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, pathMR1+"/related_issues", &q))

	_, err := RelatedIssues(context.Background(), client, RelatedIssuesInput{
		ProjectID: testProjectID,
		MRIID:     1,
	})
	if err != nil {
		t.Fatalf("RelatedIssues() unexpected error: %v", err)
	}
	assertNoOrdering(t, q)
}

// TestGet_OptionFields_ReachQuery verifies include_diverged_commits_count,
// include_rebase_in_progress, and render_html reach the MR get request.
func TestGet_OptionFields_ReachQuery(t *testing.T) {
	var q url.Values
	client := testutil.NewTestClient(t, func() http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == pathMR1 {
				q = r.URL.Query()
				testutil.RespondJSON(w, http.StatusOK, mrJSONCoverage)
				return
			}
			http.NotFound(w, r)
		}
	}())

	boolTrue := true
	_, err := Get(context.Background(), client, GetInput{
		ProjectID:                   testProjectID,
		MRIID:                       1,
		IncludeDivergedCommitsCount: &boolTrue,
		IncludeRebaseInProgress:     &boolTrue,
		RenderHTML:                  &boolTrue,
	})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	assertQuery(t, q, "include_diverged_commits_count", "true")
	assertQuery(t, q, "include_rebase_in_progress", "true")
	assertQuery(t, q, "render_html", "true")
}

// TestApprove_SHA_ReachRequest verifies the sha safety check reaches the
// approve request body.
func TestApprove_SHA_ReachRequest(t *testing.T) {
	var body string
	client := testutil.NewTestClient(t, func() http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/approve" {
				b, _ := io.ReadAll(r.Body)
				body = string(b)
				testutil.RespondJSON(w, http.StatusOK, `{"approvals_required":2,"approved":false,"approved_by":[]}`)
				return
			}
			http.NotFound(w, r)
		}
	}())

	_, err := Approve(context.Background(), client, ApproveInput{
		ProjectID: testProjectID,
		MRIID:     1,
		SHA:       testSHAAbc,
	})
	if err != nil {
		t.Fatalf("Approve() unexpected error: %v", err)
	}
	if !strings.Contains(body, `"sha":"`+testSHAAbc+`"`) {
		t.Errorf("approve body missing sha: %s", body)
	}
}

// TestApprove_ReviewAndPassword_ReachTheBody holds the approve body to the
// keys the caller set: the drafts published with the approval, false included,
// and the password a project that asks approvers to authenticate again needs.
func TestApprove_ReviewAndPassword_ReachTheBody(t *testing.T) {
	tests := []struct {
		name  string
		input ApproveInput
		want  map[string]string
	}{
		{"both", ApproveInput{PublishReview: new(true), ApprovalPassword: "s3cret pass"}, map[string]string{
			"publish_review": "true", "approval_password": `"s3cret pass"`,
		}},
		{"publish_review false", ApproveInput{PublishReview: new(false)}, map[string]string{"publish_review": "false"}},
		{"nothing set", ApproveInput{}, map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body map[string]json.RawMessage
			client := testutil.NewTestClient(t, captureJSONBody(t, http.MethodPost, pathMR1+"/approve", http.StatusCreated, `{"approved":true,"approved_by":[]}`, &body))
			tt.input.ProjectID, tt.input.MRIID = testProjectID, 1
			if _, err := Approve(t.Context(), client, tt.input); err != nil {
				t.Fatalf("Approve() unexpected error: %v", err)
			}
			assertBodyKeys(t, body, tt.want)
		})
	}
}

// TestApprove_Refused_NamesThePasswordAndNotItsValue holds the refusal of an
// approval to naming approval_password, since GitLab answers a wrong or
// missing password with the plain 401 it gives an author, and to keeping the
// password itself out of the error.
func TestApprove_Refused_NamesThePasswordAndNotItsValue(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnauthorized, `{"message":"401 Unauthorized"}`)
	}))
	_, err := Approve(t.Context(), client, ApproveInput{ProjectID: testProjectID, MRIID: 1, ApprovalPassword: "s3cret pass"})
	if err == nil || !strings.Contains(err.Error(), "approval_password") || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("Approve() error = %v, want it to name approval_password and not carry the value", err)
	}
}

// TestMerge_MergeWhenPipelineSucceeds_ReachRequest verifies the deprecated
// merge_when_pipeline_succeeds field reaches the merge request body.
func TestMerge_MergeWhenPipelineSucceeds_ReachRequest(t *testing.T) {
	var body string
	client := testutil.NewTestClient(t, func() http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge" {
				b, _ := io.ReadAll(r.Body)
				body = string(b)
				testutil.RespondJSON(w, http.StatusOK, mrJSONCoverage)
				return
			}
			http.NotFound(w, r)
		}
	}())

	boolTrue := true
	_, err := Merge(context.Background(), client, MergeInput{
		ProjectID:                 testProjectID,
		MRIID:                     1,
		MergeWhenPipelineSucceeds: &boolTrue,
	})
	if err != nil {
		t.Fatalf("Merge() unexpected error: %v", err)
	}
	if !strings.Contains(body, `"merge_when_pipeline_succeeds":true`) {
		t.Errorf("merge body missing merge_when_pipeline_succeeds: %s", body)
	}
}

// TestCreate_ApprovalsBeforeMerge_TellsZeroFromLeftOut holds
// approvals_before_merge to the three things a caller can say. Left out, the
// merge request takes the project's approval rules, and 0 sets its rule for any
// eligible user to no approval, which a dropped 0 left at the project's number.
// The named rules GitLab copies from the project are kept either way.
func TestCreate_ApprovalsBeforeMerge_TellsZeroFromLeftOut(t *testing.T) {
	testutil.AssertPresence(t, map[string]any{
		"project_id": testProjectID, "source_branch": testBranchFeat, "target_branch": testBranchMain, "title": "MR with approvals",
	}, []testutil.PresenceCase{
		{Name: "left out", Want: map[string]string{"approvals_before_merge": ""}},
		{Name: "none", Params: map[string]any{"approvals_before_merge": 0}, Want: map[string]string{"approvals_before_merge": "0"}},
		{Name: "three", Params: map[string]any{"approvals_before_merge": 3}, Want: map[string]string{"approvals_before_merge": "3"}},
	}, func(t *testing.T, params map[string]any) testutil.Carried {
		t.Helper()
		input, err := toolutil.UnmarshalParams[CreateInput](params)
		if err != nil {
			t.Fatalf("UnmarshalParams() error: %v", err)
		}
		client, recorder := testutil.RecordWrites(t, `{}`, mrJSONCoverage)
		if _, err = Create(t.Context(), client, input); err != nil {
			t.Fatalf("Create() error: %v", err)
		}
		return recorder.Member
	})
}

// TestListGlobalAndGroup_ApproverFilterInvalid_ReturnsError verifies that the
// global and group list surfaces reject a malformed approver filter before
// issuing a request, and that the error names the field the caller got wrong.
//
// The project-scoped List already has this guard covered by
// TestList_ApproverFilterInvalid_ReturnsError, but each surface builds its
// options through its own function, so the validation is a separate code path
// per surface rather than one shared check. Passing the bad filter through
// would not fail loudly: GitLab ignores a filter it cannot parse, so the call
// would return a confidently wrong, unfiltered result set.
func TestListGlobalAndGroup_ApproverFilterInvalid_ReturnsError(t *testing.T) {
	tests := []struct {
		name      string
		call      func(*gitlabclient.Client) error
		wantField string
	}{
		{"global/approver_ids", func(c *gitlabclient.Client) error {
			_, err := ListGlobal(context.Background(), c, ListGlobalInput{
				ApproverIDs: toolutil.ApproverIDsFilter{"Any", "7"},
			})
			return err
		}, "approver_ids"},
		{"global/approved_by_ids", func(c *gitlabclient.Client) error {
			_, err := ListGlobal(context.Background(), c, ListGlobalInput{
				ApprovedByIDs: toolutil.ApproverIDsFilter{"None", "7"},
			})
			return err
		}, "approved_by_ids"},
		{"group/approver_ids", func(c *gitlabclient.Client) error {
			_, err := ListGroup(context.Background(), c, ListGroupInput{
				GroupID:     "acme",
				ApproverIDs: toolutil.ApproverIDsFilter{"Any", "7"},
			})
			return err
		}, "approver_ids"},
		{"group/approved_by_ids", func(c *gitlabclient.Client) error {
			_, err := ListGroup(context.Background(), c, ListGroupInput{
				GroupID:       "acme",
				ApprovedByIDs: toolutil.ApproverIDsFilter{"None", "7"},
			})
			return err
		}, "approved_by_ids"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
				t.Error("request issued despite an invalid approver filter")
			}))
			err := tt.call(client)
			if err == nil {
				t.Fatal("error = nil, want an invalid-filter error")
			}
			if !strings.Contains(err.Error(), tt.wantField) {
				t.Errorf("error = %q, want it to name %s", err, tt.wantField)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Keys GitLab sends that client-go does not model (ADR-0021)
// ---------------------------------------------------------------------------.

const (
	// mrSentKeysJSON is a merge request carrying every key
	// lib/api/entities/merge_request_basic.rb sends that no client-go merge
	// request struct declares, beside detailed_merge_status, which the SDK does
	// decode: the assertions check that one too, so a capture that replaced the
	// decode rather than reading beside it would fail here.
	mrSentKeysJSON = `{
		"id":100,"iid":1,"project_id":42,"title":"Add login","state":"opened",
		"detailed_merge_status":"mergeable","draft":false,
		"approvals_before_merge":3,"merge_status":"can_be_merged","reference":"!1",
		"work_in_progress":true,
		"title_html":"<h1>Add login</h1>",
		"description_html":"<p>body</p>"
	}`
	// mrSentKeysListJSON is what a list route really answers with: the same
	// merge request without the rendered pair, since no list route declares
	// render_html and Grape leaves both keys off the response entirely.
	mrSentKeysListJSON = `{
		"id":100,"iid":1,"project_id":42,"title":"Add login","state":"opened",
		"detailed_merge_status":"mergeable","draft":false,
		"approvals_before_merge":3,"merge_status":"can_be_merged","reference":"!1",
		"work_in_progress":true
	}`
	// mrPhantomKeysJSON adds the keys of the two entities client-go's own
	// return types drag in front of this output type: the approval state that
	// POST /approvals answers with, and the changes the deprecated /changes
	// endpoint answers with. No handler here calls either, so neither set may
	// reach the surface.
	mrPhantomKeysJSON = `{
		"id":100,"iid":1,"project_id":42,"title":"Add login","state":"opened",
		"merge_status":"can_be_merged","reference":"!1",
		"approvals_required":2,"approvals_left":1,"approved":false,
		"approved_by":[],"approvers":[],"approver_groups":[],
		"suggested_approvers":[],"user_can_approve":true,"user_has_approved":false,
		"has_approval_rules":true,"approval_rules_left":[],
		"invalid_approvers_rules":[],"require_password_to_approve":false,
		"merge_request_approvers_available":true,"multiple_approval_rules_available":true,
		"changes":[{"old_path":"a.go","new_path":"a.go"}],"overflow":false
	}`
)

// assertMRSentKeys checks that the four keys GitLab sends on every merge
// request and the two it sends only under render_html all reached the output.
func assertMRSentKeys(t *testing.T, out Output, wantRendered bool) {
	t.Helper()
	if out.DetailedMergeStatus != "mergeable" {
		t.Errorf("DetailedMergeStatus = %q, want mergeable: the SDK's own decode must still fill it", out.DetailedMergeStatus)
	}
	if out.ApprovalsBeforeMerge == nil || *out.ApprovalsBeforeMerge != 3 {
		t.Errorf("ApprovalsBeforeMerge = %v, want 3", out.ApprovalsBeforeMerge)
	}
	if out.MergeStatus != "can_be_merged" {
		t.Errorf("MergeStatus = %q, want can_be_merged", out.MergeStatus)
	}
	if out.Reference != "!1" {
		t.Errorf("Reference = %q, want !1", out.Reference)
	}
	if !out.WorkInProgress {
		t.Errorf("WorkInProgress = false, want true")
	}
	wantTitle, wantDescription := "", ""
	if wantRendered {
		wantTitle, wantDescription = "<h1>Add login</h1>", "<p>body</p>"
	}
	if out.TitleHTML != wantTitle {
		t.Errorf("TitleHTML = %q, want %q", out.TitleHTML, wantTitle)
	}
	if out.DescriptionHTML != wantDescription {
		t.Errorf("DescriptionHTML = %q, want %q", out.DescriptionHTML, wantDescription)
	}
}

// TestGet_SentKeys_ReachTheOutput verifies that the single-merge-request GET,
// the one route in GitLab's whole record that declares render_html, surfaces
// every key client-go leaves behind, the rendered title and description
// included.
func TestGet_SentKeys_ReachTheOutput(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1 {
			testutil.RespondJSON(w, http.StatusOK, mrSentKeysJSON)
			return
		}
		http.NotFound(w, r)
	}))
	renderHTML := true
	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, MRIID: 1, RenderHTML: &renderHTML})
	if err != nil {
		t.Fatalf(fmtMRGetErr, err)
	}
	assertMRSentKeys(t, out, true)
}

// TestList_SentKeys_ReachEveryRow verifies the list path, which decodes into
// BasicMergeRequest and so had no work_in_progress at all before the capture,
// fills the same keys on each row.
func TestList_SentKeys_ReachEveryRow(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMRs {
			testutil.RespondJSON(w, http.StatusOK, "["+mrSentKeysListJSON+"]")
			return
		}
		http.NotFound(w, r)
	}))
	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
	if err != nil {
		t.Fatalf(fmtMRListErr, err)
	}
	if len(out.MergeRequests) != 1 {
		t.Fatalf("List() returned %d rows, want 1", len(out.MergeRequests))
	}
	assertMRSentKeys(t, out.MergeRequests[0], false)
}

// TestMergeRequestHandlers_SentKeys_ReachEveryOutput drives every handler that
// answers with a whole merge request, so a capture forgotten at one call site
// cannot hide behind the ones that have it.
func TestMergeRequestHandlers_SentKeys_ReachEveryOutput(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		call   func(*gitlabclient.Client) (Output, error)
	}{
		{"create", http.MethodPost, pathMRs, func(c *gitlabclient.Client) (Output, error) {
			return Create(context.Background(), c, CreateInput{
				ProjectID: testProjectID, SourceBranch: "a", TargetBranch: "b", Title: "t",
			})
		}},
		{"update", http.MethodPut, pathMR1, func(c *gitlabclient.Client) (Output, error) {
			return Update(context.Background(), c, UpdateInput{ProjectID: testProjectID, MRIID: 1, Title: "t"})
		}},
		{"cancel_auto_merge", http.MethodPost, pathMR1 + "/cancel_merge_when_pipeline_succeeds", func(c *gitlabclient.Client) (Output, error) {
			return CancelAutoMerge(context.Background(), c, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
		}},
		{"subscribe", http.MethodPost, pathMR1 + "/subscribe", func(c *gitlabclient.Client) (Output, error) {
			return Subscribe(context.Background(), c, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
		}},
		{"unsubscribe", http.MethodPost, pathMR1 + "/unsubscribe", func(c *gitlabclient.Client) (Output, error) {
			return Unsubscribe(context.Background(), c, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == tt.method && r.URL.Path == tt.path {
					testutil.RespondJSON(w, http.StatusOK, mrSentKeysJSON)
					return
				}
				http.NotFound(w, r)
			}))
			out, err := tt.call(client)
			if err != nil {
				t.Fatalf("%s() unexpected error: %v", tt.name, err)
			}
			assertMRSentKeys(t, out, true)
		})
	}
}

// TestMerge_SentKeys_ComeFromTheMergeAnswer verifies the merge handler reads
// its own answer rather than the pre-fetch it makes first: the pre-fetch is
// answered with a merge request carrying none of these keys.
func TestMerge_SentKeys_ComeFromTheMergeAnswer(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			testutil.RespondJSON(w, http.StatusOK, `{"id":100,"iid":1,"project_id":42,"state":"opened"}`)
		case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
			testutil.RespondJSON(w, http.StatusOK, mrSentKeysJSON)
		default:
			http.NotFound(w, r)
		}
	}))
	out, err := Merge(context.Background(), client, MergeInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Merge() unexpected error: %v", err)
	}
	assertMRSentKeys(t, out, true)
}

// TestListGlobalAndGroup_SentKeys_ReachEveryRow covers the two remaining list
// handlers, which build their page through the same shared converter.
func TestListGlobalAndGroup_SentKeys_ReachEveryRow(t *testing.T) {
	tests := []struct {
		name string
		path string
		call func(*gitlabclient.Client) (ListOutput, error)
	}{
		{"global", pathGlobalMRs, func(c *gitlabclient.Client) (ListOutput, error) {
			return ListGlobal(context.Background(), c, ListGlobalInput{})
		}},
		{"group", pathGroupMRs, func(c *gitlabclient.Client) (ListOutput, error) {
			return ListGroup(context.Background(), c, ListGroupInput{GroupID: "99"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == tt.path {
					testutil.RespondJSON(w, http.StatusOK, "["+mrSentKeysListJSON+"]")
					return
				}
				http.NotFound(w, r)
			}))
			out, err := tt.call(client)
			if err != nil {
				t.Fatalf("%s list unexpected error: %v", tt.name, err)
			}
			if len(out.MergeRequests) != 1 {
				t.Fatalf("%s list returned %d rows, want 1", tt.name, len(out.MergeRequests))
			}
			assertMRSentKeys(t, out.MergeRequests[0], false)
		})
	}
}

// TestGet_ApprovalStateAndChangesKeys_DoNotReachTheOutput guards the two
// declarations in cmd/audit_1to1/internal/paths/sent_declarations.go: the
// approval state and the changes array only reach this output type through
// client-go's own return types, so a response carrying them must still
// surface nothing of either.
func TestGet_ApprovalStateAndChangesKeys_DoNotReachTheOutput(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1 {
			testutil.RespondJSON(w, http.StatusOK, mrPhantomKeysJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf(fmtMRGetErr, err)
	}
	encoded, marshalErr := json.Marshal(out)
	if marshalErr != nil {
		t.Fatalf("marshal the output: %v", marshalErr)
	}
	rendered := string(encoded)
	for _, key := range []string{
		"approvals_required", "approvals_left", "approved_by", "approvers", "approver_groups",
		"suggested_approvers", "user_can_approve", "user_has_approved", "has_approval_rules",
		"approval_rules_left", "invalid_approvers_rules", "require_password_to_approve",
		"merge_request_approvers_available", "multiple_approval_rules_available",
		"changes", "overflow",
	} {
		t.Run(key, func(t *testing.T) {
			if strings.Contains(rendered, `"`+key+`"`) {
				t.Errorf("%q reached the merge request output; it belongs to an endpoint no handler here calls", key)
			}
		})
	}
	// The keys this type really does serve are still there, so the assertion
	// above cannot pass by the output being empty.
	if out.MergeStatus != "can_be_merged" || out.Reference != "!1" {
		t.Errorf("MergeStatus/Reference = %q/%q, want the response's own values", out.MergeStatus, out.Reference)
	}
}

// TestGetDependencies_BlockedMergeRequest_ReachesTheOutput verifies the other
// end of a dependency, which client-go's MergeRequestDependency does not model
// at all, reaches the surface on the same shape as the blocking one.
func TestGetDependencies_BlockedMergeRequest_ReachesTheOutput(t *testing.T) {
	body := `[{
		"id":1,"project_id":42,
		"blocking_merge_request":{"id":100,"iid":10,"title":"Dep A","state":"opened"},
		"blocked_merge_request":{"id":200,"iid":20,"title":"Blocked","state":"opened","merge_status":"can_be_merged"}
	},{
		"id":2,"project_id":42,
		"blocking_merge_request":{"id":300,"iid":30,"title":"Dep B","state":"merged"}
	}]`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1+pathSuffixBlocks {
			testutil.RespondJSON(w, http.StatusOK, body)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := GetDependencies(context.Background(), client, GetDependenciesInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("GetDependencies() unexpected error: %v", err)
	}
	if len(out.Dependencies) != 2 {
		t.Fatalf("GetDependencies() returned %d deps, want 2", len(out.Dependencies))
	}
	blocked := out.Dependencies[0].BlockedMergeRequest
	if blocked == nil || blocked.IID != 20 || blocked.Title != "Blocked" {
		t.Errorf("dep[0].BlockedMergeRequest = %+v, want the blocked MR whole", blocked)
	}
	// GitLab omits the key from a caller who may not read that merge request,
	// so the second row must carry nothing rather than an empty object.
	if out.Dependencies[1].BlockedMergeRequest != nil {
		t.Errorf("dep[1].BlockedMergeRequest = %+v, want nil when the response omitted it",
			out.Dependencies[1].BlockedMergeRequest)
	}
}

// TestCreateDependency_BlockedMergeRequest_ReachesTheOutput verifies the create
// path reads the same key: it answers with the same entity, and publishing an
// always-empty field on one of the two handlers would be the defect this whole
// review exists to prevent.
func TestCreateDependency_BlockedMergeRequest_ReachesTheOutput(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+pathSuffixBlocks {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":1,"project_id":42,
				"blocking_merge_request":{"id":100,"iid":10,"title":"Dep A","state":"opened"},
				"blocked_merge_request":{"id":200,"iid":20,"title":"Blocked","state":"opened"}
			}`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := CreateDependency(context.Background(), client, DependencyInput{
		ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestID: 100,
	})
	if err != nil {
		t.Fatalf("CreateDependency() unexpected error: %v", err)
	}
	if out.BlockedMergeRequest == nil || out.BlockedMergeRequest.IID != 20 {
		t.Errorf("BlockedMergeRequest = %+v, want the blocked MR", out.BlockedMergeRequest)
	}
}

// TestMergeRequestHandlers_UndecodableBody_IsTheOperationError verifies a
// captured body the extra shape cannot decode is returned as the handler's
// error rather than dropped, on the single, list and dependency paths alike.
func TestMergeRequestHandlers_UndecodableBody_IsTheOperationError(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		body   string
		status int
		call   func(*gitlabclient.Client) error
	}{
		{"get", http.MethodGet, pathMR1, `{"id":1,"merge_status":7}`, http.StatusOK, func(c *gitlabclient.Client) error {
			_, err := Get(context.Background(), c, GetInput{ProjectID: testProjectID, MRIID: 1})
			return err
		}},
		{"list", http.MethodGet, pathMRs, `[{"id":1,"merge_status":7}]`, http.StatusOK, func(c *gitlabclient.Client) error {
			_, err := List(context.Background(), c, ListInput{ProjectID: testProjectID})
			return err
		}},
		{"dependencies", http.MethodGet, pathMR1 + pathSuffixBlocks, `[{"id":1,"blocked_merge_request":7}]`, http.StatusOK, func(c *gitlabclient.Client) error {
			_, err := GetDependencies(context.Background(), c, GetDependenciesInput{ProjectID: testProjectID, MRIID: 1})
			return err
		}},
		{"create_dependency", http.MethodPost, pathMR1 + pathSuffixBlocks, `{"id":1,"blocked_merge_request":7}`, http.StatusCreated, func(c *gitlabclient.Client) error {
			_, err := CreateDependency(context.Background(), c, DependencyInput{ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestID: 2})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == tt.method && r.URL.Path == tt.path {
					testutil.RespondJSON(w, tt.status, tt.body)
					return
				}
				http.NotFound(w, r)
			}))
			if err := tt.call(client); err == nil {
				t.Fatal("error = nil, want the undecodable captured body reported")
			}
		})
	}
}

// TestCapturedDependencies_HoldsTheCountToTheSDKs verifies the dependency
// reader pairs extras by position and refuses a count other than the SDK's,
// naming both numbers. The two counts come from one body and so cannot differ
// through a handler, which is why the reader is exercised directly.
func TestCapturedDependencies_HoldsTheCountToTheSDKs(t *testing.T) {
	body := `[{"id":1,"blocked_merge_request":{"id":200,"iid":20}},{"id":2}]`
	extras, err := capturedDependencies(gitlabclient.CapturedBody([]byte(body)), 2)
	if err != nil {
		t.Fatalf("capturedDependencies() unexpected error: %v", err)
	}
	if len(extras) != 2 || extras[0].BlockedMergeRequest == nil || extras[1].BlockedMergeRequest != nil {
		t.Errorf("capturedDependencies() = %+v, want two extras in order", extras)
	}
	if _, err = capturedDependencies(gitlabclient.CapturedBody([]byte(body)), 3); err == nil ||
		!strings.Contains(err.Error(), "holds 2 dependencies and the SDK decoded 3") {
		t.Errorf("capturedDependencies() with another count = %v, want the two numbers", err)
	}
	if _, err = capturedDependencies(gitlabclient.CapturedBody([]byte(`{"not":"a list"}`)), 1); err == nil {
		t.Error("capturedDependencies() on a body that is not a list = nil, want an error")
	}
}

// TestToOutput_DiffRefs_EachShaAloneProducesTheObject verifies diff_refs is
// built whenever GitLab sends any one of the three SHAs and left off only when
// it sends none. Each SHA alone is a case because the guard is a three-way
// disjunction: a fixture setting all three cannot tell the operands apart.
func TestToOutput_DiffRefs_EachShaAloneProducesTheObject(t *testing.T) {
	tests := []struct {
		name     string
		diffRefs string
		want     *DiffRefsOutput
	}{
		{"base only", `{"base_sha":"aaa"}`, &DiffRefsOutput{BaseSHA: "aaa"}},
		{"head only", `{"head_sha":"bbb"}`, &DiffRefsOutput{HeadSHA: "bbb"}},
		{"start only", `{"start_sha":"ccc"}`, &DiffRefsOutput{StartSHA: "ccc"}},
		{"none", `{}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == pathMR1 {
					testutil.RespondJSON(w, http.StatusOK, `{"id":100,"iid":1,"diff_refs":`+tt.diffRefs+`}`)
					return
				}
				http.NotFound(w, r)
			}))
			out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, MRIID: 1})
			if err != nil {
				t.Fatalf(fmtMRGetErr, err)
			}
			switch {
			case tt.want == nil && out.DiffRefs != nil:
				t.Errorf("DiffRefs = %+v, want nil when GitLab sent no SHA", out.DiffRefs)
			case tt.want != nil && out.DiffRefs == nil:
				t.Errorf("DiffRefs = nil, want %+v", tt.want)
			case tt.want != nil && *out.DiffRefs != *tt.want:
				t.Errorf("DiffRefs = %+v, want %+v", out.DiffRefs, tt.want)
			}
		})
	}
}

// TestToggleSubscription_NotModifiedError_FallsBackToGet verifies the 304 half
// of the fall-back guard, which no response reaching this server can produce:
// client-go's CheckResponse returns nil for 304, so an already-subscribed
// answer arrives as the decoder's io.EOF on the empty body and the second
// operand is never evaluated true. The SDK call is stubbed because it is the
// only way to hand the guard the error it was written for, and a client-go
// release that starts reporting the status must keep working.
func TestToggleSubscription_NotModifiedError_FallsBackToGet(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1 {
			testutil.RespondJSON(w, http.StatusOK, mrSentKeysListJSON)
			return
		}
		http.NotFound(w, r)
	}))
	notModified := &gl.ErrorResponse{
		StatusCode: http.StatusNotModified,
		Response:   &http.Response{StatusCode: http.StatusNotModified},
	}
	out, err := toggleSubscription(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1}, "mrSubscribe",
		func(gl.MergeRequestsServiceInterface) func(any, int64, ...gl.RequestOptionFunc) (*gl.MergeRequest, *gl.Response, error) {
			return func(any, int64, ...gl.RequestOptionFunc) (*gl.MergeRequest, *gl.Response, error) {
				return nil, nil, notModified
			}
		})
	if err != nil {
		t.Fatalf("toggleSubscription() unexpected error: %v", err)
	}
	if out.IID != 1 {
		t.Errorf("IID = %d, want the merge request the fall-back Get fetched", out.IID)
	}
}

// stubbedMergeRequests is the SDK's merge request service with two methods
// replaced, so a test can hand a handler an answer client-go's own transport
// never produces: a nil merge request beside a nil error, or a response with
// no HTTP response inside it. Every other method reaches the real service.
type stubbedMergeRequests struct {
	gl.MergeRequestsServiceInterface
	cancelAutoMerge func() (*gl.MergeRequest, *gl.Response, error)
	createTodo      func() (*gl.Todo, *gl.Response, error)
}

func (s stubbedMergeRequests) CancelMergeWhenPipelineSucceeds(any, int64, ...gl.RequestOptionFunc) (*gl.MergeRequest, *gl.Response, error) {
	return s.cancelAutoMerge()
}

func (s stubbedMergeRequests) CreateTodo(any, int64, ...gl.RequestOptionFunc) (*gl.Todo, *gl.Response, error) {
	return s.createTodo()
}

// TestCancelAutoMerge_NilMergeRequest_FallsBackToGet verifies the nil half of
// the fall-back guard, which client-go cannot produce today because it
// allocates the struct it decodes into: a cancel that answers no merge request
// at all is read back the way the status hash is, with a Get. The SDK call is
// stubbed for the same reason the 304 test above stubs its own.
func TestCancelAutoMerge_NilMergeRequest_FallsBackToGet(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1 {
			testutil.RespondJSON(w, http.StatusOK, mrSentKeysListJSON)
			return
		}
		http.NotFound(w, r)
	}))
	client.GL().MergeRequests = stubbedMergeRequests{
		MergeRequestsServiceInterface: client.GL().MergeRequests,
		cancelAutoMerge: func() (*gl.MergeRequest, *gl.Response, error) {
			return nil, &gl.Response{Response: &http.Response{StatusCode: http.StatusOK}}, nil
		},
	}
	out, err := CancelAutoMerge(context.Background(), client, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("CancelAutoMerge() unexpected error: %v", err)
	}
	if out.IID != 1 {
		t.Errorf("IID = %d, want the merge request the fall-back Get fetched", out.IID)
	}
}

// TestCreateTodo_ResponseWithoutHTTPResponse_IsTheOperationError verifies the
// already-exists check survives a response with no HTTP response inside it,
// which client-go never builds but the guard is written for: the status is a
// field promoted through that pointer, so reading it first would crash, and
// the failure has to fall through to the operation's own error.
func TestCreateTodo_ResponseWithoutHTTPResponse_IsTheOperationError(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	client.GL().MergeRequests = stubbedMergeRequests{
		MergeRequestsServiceInterface: client.GL().MergeRequests,
		createTodo: func() (*gl.Todo, *gl.Response, error) {
			return nil, &gl.Response{}, errors.New("answered without an HTTP response")
		},
	}
	_, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("CreateTodo() error = nil, want the SDK's error reported")
	}
	if !strings.Contains(err.Error(), "answered without an HTTP response") || strings.Contains(err.Error(), "pending todo") {
		t.Errorf("CreateTodo() error = %q, want the SDK's error and no already-exists hint", err)
	}
}

// TestMergeRequestIssueLists_ReadTheBasicIssueKeysOffTheCapture verifies the
// two lists of issues a merge request carries answer with the basic issue
// entity, its keys client-go does not model read from the captured page, and
// that a page those keys do not decode from is an error.
func TestMergeRequestIssueLists_ReadTheBasicIssueKeysOffTheCapture(t *testing.T) {
	serve := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	closed, err := IssuesClosed(context.Background(), serve(`[{"id":1,"iid":2,"type":"ISSUE"}]`), IssuesClosedInput{ProjectID: "1", MRIID: 5})
	if err != nil || len(closed.Issues) != 1 || closed.Issues[0].Type != "ISSUE" {
		t.Errorf("IssuesClosed() = %+v, %v; want the captured type on the row", closed.Issues, err)
	}
	related, err := RelatedIssues(context.Background(), serve(`[{"id":1,"iid":2,"type":"TASK"}]`), RelatedIssuesInput{ProjectID: "1", MRIID: 5})
	if err != nil || len(related.Issues) != 1 || related.Issues[0].Type != "TASK" {
		t.Errorf("RelatedIssues() = %+v, %v; want the captured type on the row", related.Issues, err)
	}
	if _, err = IssuesClosed(context.Background(), serve(`[{"id":1,"iid":2,"type":3}]`), IssuesClosedInput{ProjectID: "1", MRIID: 5}); err == nil {
		t.Error("IssuesClosed() succeeded on a page whose type is not a string")
	}
}

// ---------------------------------------------------------------------------
// The request each mutating handler builds, held key for key
// ---------------------------------------------------------------------------.

// captureJSONBody answers method and path with status and reply, recording the
// request body's top-level members with each value as the raw JSON GitLab
// would parse, so a test can hold the body to an exact set of keys.
func captureJSONBody(t *testing.T, method, path string, status int, reply string, got *map[string]json.RawMessage) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(got); err != nil {
			t.Errorf("decode %s %s body: %v", method, path, err)
			http.Error(w, "undecodable body", http.StatusBadRequest)
			return
		}
		testutil.RespondJSON(w, status, reply)
	}
}

// assertBodyKeys fails unless got holds exactly the keys of want, each with the
// raw JSON want gives it. A key the caller never set has to be absent rather
// than null or zero, because GitLab reads either as a value to apply: a null
// assignee list clears the assignees, a zero milestone unassigns it.
func assertBodyKeys(t *testing.T, got map[string]json.RawMessage, want map[string]string) {
	t.Helper()
	for key, wantRaw := range want {
		gotRaw, ok := got[key]
		if !ok {
			t.Errorf("body lacks %q (want %s); keys sent: %v", key, wantRaw, slices.Sorted(maps.Keys(got)))
			continue
		}
		if string(gotRaw) != wantRaw {
			t.Errorf("body %q = %s, want %s", key, gotRaw, wantRaw)
		}
	}
	for key, raw := range got {
		if _, ok := want[key]; !ok {
			t.Errorf("body carries %q = %s, which the caller never set", key, raw)
		}
	}
}

// withRequired returns want with the keys every request of that handler
// carries added, so a case spells only what it is about.
func withRequired(required, want map[string]string) map[string]string {
	merged := maps.Clone(required)
	maps.Copy(merged, want)
	return merged
}

// createRequired is what every create body carries whatever else the caller
// set: the three fields the API requires.
var createRequired = map[string]string{"source_branch": `"feat"`, "target_branch": `"main"`, "title": `"Full MR"`}

// createBody drives Create with the required fields plus input's optional ones
// and returns the body the mock received.
func createBody(t *testing.T, input CreateInput) map[string]json.RawMessage {
	t.Helper()
	var body map[string]json.RawMessage
	client := testutil.NewTestClient(t, captureJSONBody(t, http.MethodPost, pathMRs, http.StatusCreated, mrJSONCoverage, &body))
	input.ProjectID, input.SourceBranch, input.TargetBranch, input.Title = testProjectID, testBranchFeat, testBranchMain, "Full MR"
	if _, err := Create(context.Background(), client, input); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	return body
}

// TestCreate_OptionalFields_ReachTheBody holds the create body to exactly the
// keys the caller set, each carrying a value no other field shares, and to the
// three required keys alone when the caller set nothing else. The
// response-only assertions this replaces could not tell a guard that dropped
// the caller's value from one that sent an unset field as null.
func TestCreate_OptionalFields_ReachTheBody(t *testing.T) {
	tests := []struct {
		name  string
		input CreateInput
		want  map[string]string
	}{
		{"every optional field", CreateInput{
			Description: "Full desc", AssigneeID: 7, AssigneeIDs: []int64{8, 9}, ReviewerIDs: []int64{10},
			Labels: []string{testLabelBug, "critical"}, MilestoneID: 11, TargetProjectID: 12, ApprovalsBeforeMerge: new(int64(13)),
			RemoveSourceBranch: new(true), Squash: new(false), AllowCollaboration: new(true),
		}, map[string]string{
			"description": `"Full desc"`, "assignee_id": "7", "assignee_ids": "[8,9]", "reviewer_ids": "[10]",
			"labels": `"bug,critical"`, "milestone_id": "11", "target_project_id": "12", "approvals_before_merge": "13",
			"remove_source_branch": "true", "squash": "false", "allow_collaboration": "true",
		}},
		{"milestone by title and a merge time", CreateInput{Milestone: "v1.0", MergeAfter: "2026-12-31T23:00:00Z"}, map[string]string{
			"milestone": `"v1.0"`, "merge_after": `"2026-12-31T23:00:00Z"`,
		}},
		{"labels added and removed", CreateInput{AddLabels: []string{"security", "api"}, RemoveLabels: []string{"stale"}}, map[string]string{
			"add_labels": `"security,api"`, "remove_labels": `"stale"`,
		}},
		{"merge_after as a date", CreateInput{MergeAfter: "2026-12-31"}, map[string]string{"merge_after": `"2026-12-31T00:00:00Z"`}},
		{"nothing optional", CreateInput{}, map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertBodyKeys(t, createBody(t, tt.input), withRequired(createRequired, tt.want))
		})
	}
}

// TestCreateAndUpdate_RefusedBeforeAnyRequest holds the two refusals the
// milestone title and merge_after brought: a milestone named both by title
// and by ID, which lib/api/merge_requests.rb declares mutually exclusive and
// answers 400 for, and a merge_after that is not a timestamp. Each is refused
// before any request, naming the fields.
func TestCreateAndUpdate_RefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	tests := []struct {
		name string
		call func() error
		want string
	}{
		{"create with both milestones", func() error {
			_, err := Create(context.Background(), client, CreateInput{
				ProjectID: testProjectID, SourceBranch: testBranchFeat, TargetBranch: testBranchMain, Title: "t",
				Milestone: "v1.0", MilestoneID: 11,
			})
			return err
		}, "milestone and milestone_id are mutually exclusive"},
		{"update with both milestones", func() error {
			_, err := Update(context.Background(), client, UpdateInput{
				ProjectID: testProjectID, MRIID: 1, Milestone: "v1.0", MilestoneID: new(int64(0)),
			})
			return err
		}, "milestone and milestone_id are mutually exclusive"},
		{"create with an unreadable merge_after", func() error {
			_, err := Create(context.Background(), client, CreateInput{
				ProjectID: testProjectID, SourceBranch: testBranchFeat, TargetBranch: testBranchMain, Title: "t",
				MergeAfter: "tomorrow",
			})
			return err
		}, "merge_after must be"},
		{"update with an unreadable merge_after", func() error {
			_, err := Update(context.Background(), client, UpdateInput{ProjectID: testProjectID, MRIID: 1, MergeAfter: new("tomorrow")})
			return err
		}, "merge_after must be"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one containing %q", err, tt.want)
			}
		})
	}
}

// TestCreate_EachFlagAlone_ReachesOnlyItsOwnKey drives the three boolean
// options of a create one at a time, since a fixture setting all of them
// cannot tell two flags apart, and holds the body to that one key beside the
// required three.
func TestCreate_EachFlagAlone_ReachesOnlyItsOwnKey(t *testing.T) {
	flags := map[string]CreateInput{
		"remove_source_branch": {RemoveSourceBranch: new(true)},
		"squash":               {Squash: new(true)},
		"allow_collaboration":  {AllowCollaboration: new(true)},
	}
	for key, input := range flags {
		t.Run(key, func(t *testing.T) {
			assertBodyKeys(t, createBody(t, input), withRequired(createRequired, map[string]string{key: "true"}))
		})
	}
}

// updateBody drives Update on merge request 1 with input's optional fields and
// returns the body the mock received.
func updateBody(t *testing.T, input UpdateInput) map[string]json.RawMessage {
	t.Helper()
	var body map[string]json.RawMessage
	client := testutil.NewTestClient(t, captureJSONBody(t, http.MethodPut, pathMR1, http.StatusOK, mrJSONCoverage, &body))
	input.ProjectID, input.MRIID = testProjectID, 1
	if _, err := Update(context.Background(), client, input); err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	return body
}

// TestList_TimestampFilterThatDoesNotParse_IsRefusedBeforeAnyRequest verifies
// the merge request list refuses a created or updated bound it cannot read,
// naming the field and quoting the value, before any request (issue 1308).
func TestList_TimestampFilterThatDoesNotParse_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := List(context.Background(), client, ListInput{ProjectID: "42", CreatedAfter: "not-a-date"})
	if err == nil || !strings.Contains(err.Error(), "created_after must be") || !strings.Contains(err.Error(), `"not-a-date"`) {
		t.Errorf("List() error = %v, want the created_after refusal quoting the value", err)
	}
}

// TestUpdate_OptionalFields_ReachTheBody holds the update body to exactly the
// keys the caller set, each with a value of its own, and to an empty object
// when the caller set none. milestone_id has a case of its own at zero: GitLab
// reads 0 as "unassign the milestone", the schema has promised that since the
// field existed, and until this test the handler dropped every zero.
func TestUpdate_OptionalFields_ReachTheBody(t *testing.T) {
	tests := []struct {
		name  string
		input UpdateInput
		want  map[string]string
	}{
		{"every optional field", UpdateInput{
			Title: "Updated", Description: new("New desc"), TargetBranch: "develop", StateEvent: "close",
			AssigneeID: new(int64(7)), AssigneeIDs: []int64{8, 9}, ReviewerIDs: []int64{10},
			Labels: []string{testLabelBug}, AddLabels: []string{"security"}, RemoveLabels: []string{"stale"},
			MilestoneID: new(int64(11)), RemoveSourceBranch: new(true), Squash: new(false),
			DiscussionLocked: new(true), AllowCollaboration: new(false),
		}, map[string]string{
			"title": `"Updated"`, "description": `"New desc"`, "target_branch": `"develop"`, "state_event": `"close"`,
			"assignee_id": "7", "assignee_ids": "[8,9]", "reviewer_ids": "[10]",
			"labels": `"bug"`, "add_labels": `"security"`, "remove_labels": `"stale"`,
			"milestone_id": "11", "remove_source_branch": "true", "squash": "false",
			"discussion_locked": "true", "allow_collaboration": "false",
		}},
		{"milestone_id zero unassigns", UpdateInput{MilestoneID: new(int64(0))}, map[string]string{"milestone_id": "0"}},
		{"milestone by title and a merge time", UpdateInput{Milestone: "v2.0", MergeAfter: new("2027-01-02T03:04:05Z")}, map[string]string{
			"milestone": `"v2.0"`, "merge_after": `"2027-01-02T03:04:05Z"`,
		}},
		// GitLab removes the merge schedule for a blank merge_after, which
		// client-go's *time.Time cannot send, so it goes out as null.
		{"merge_after empty removes the schedule", UpdateInput{MergeAfter: new("")}, map[string]string{"merge_after": "null"}},
		{"lock_version zero is a version", UpdateInput{LockVersion: new(int64(0))}, map[string]string{"lock_version": "0"}},
		{"nothing set", UpdateInput{}, map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertBodyKeys(t, updateBody(t, tt.input), tt.want)
		})
	}
}

// TestGet_LockVersion_IsPublishedAsSent verifies that the version GitLab 19.7
// answers a single merge request with is published, 0 included, and that a
// response without one publishes none.
func TestGet_LockVersion_IsPublishedAsSent(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		want       *int64
	}{
		{"version 0", `{"id":1,"iid":1,"lock_version":0}`, new(int64(0))},
		{"a later version", `{"id":1,"iid":1,"lock_version":3}`, new(int64(3))},
		{"not sent", `{"id":1,"iid":1}`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.body)
			}))
			out, err := Get(t.Context(), client, GetInput{ProjectID: testProjectID, MRIID: 1})
			if err != nil || !reflect.DeepEqual(out.LockVersion, tt.want) {
				t.Errorf("Get() lock_version = %v, %v; want %v", out.LockVersion, err, tt.want)
			}
		})
	}
}

// TestUpdate_StaleLockVersion_SaysHowToRetry verifies that the 409 GitLab
// answers a stale lock_version with tells the caller to read the merge request
// again, and that another refusal does not.
func TestUpdate_StaleLockVersion_SaysHowToRetry(t *testing.T) {
	for _, tt := range []struct {
		status int
		hinted bool
	}{{http.StatusConflict, true}, {http.StatusBadRequest, false}} {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := Update(t.Context(), client, UpdateInput{ProjectID: testProjectID, MRIID: 1, Title: "New", LockVersion: new(int64(1))})
			if err == nil || strings.Contains(err.Error(), "retry with the lock_version it returns") != tt.hinted {
				t.Errorf("Update() error = %v, want the retry hint: %t", err, tt.hinted)
			}
		})
	}
}

// TestUpdate_EmptyLists_ReplaceWithNothing holds an explicit empty list of
// assignees, reviewers or labels to the body: GitLab reads each as the list
// that replaces the current one, so [] removes every assignee or reviewer and
// labels "" removes every label. The handler used to forward a list only when
// it held something, so the one value that empties it never left, and the
// update reported success with the merge request unchanged (issue 1300).
// add_labels and remove_labels are changes rather than replacements, so an
// empty one still sends nothing. YOLO mode stands for the confirmation an
// empty assignee list asks for, which TestUpdate_ClearingAssignees_Asks holds.
func TestUpdate_EmptyLists_ReplaceWithNothing(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	tests := []struct {
		name  string
		input UpdateInput
		want  map[string]string
	}{
		{"assignee_ids", UpdateInput{AssigneeIDs: []int64{}}, map[string]string{"assignee_ids": "[]"}},
		{"reviewer_ids", UpdateInput{ReviewerIDs: []int64{}}, map[string]string{"reviewer_ids": "[]"}},
		{"labels", UpdateInput{Labels: []string{}}, map[string]string{"labels": `""`}},
		{
			"all three",
			UpdateInput{AssigneeIDs: []int64{}, ReviewerIDs: []int64{}, Labels: []string{}},
			map[string]string{"assignee_ids": "[]", "reviewer_ids": "[]", "labels": `""`},
		},
		{"add and remove labels empty", UpdateInput{AddLabels: []string{}, RemoveLabels: []string{}}, map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertBodyKeys(t, updateBody(t, tt.input), tt.want)
		})
	}
}

// TestUpdate_EmptyListsThroughTheMetaDecoder_ReachTheBody drives the same
// empty lists through toolutil.UnmarshalParams, the decoder the meta and
// dynamic routes hand their arguments to, so a [] a model writes is held to
// the request and not only one a Go caller builds.
func TestUpdate_EmptyListsThroughTheMetaDecoder_ReachTheBody(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{
		"assignee_ids": []any{}, "reviewer_ids": []any{}, "labels": []any{},
	})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	assertBodyKeys(t, updateBody(t, input), map[string]string{"assignee_ids": "[]", "reviewer_ids": "[]", "labels": `""`})
}

// TestUpdate_AssigneeIDZero_RemovesEveryAssignee holds assignee_id 0 to the
// body. GitLab documents 0 as the value of assignee_id that unassigns
// everybody, and the handler forwarded the field only when it was not 0, so
// the one value that removes the assignees never left and the update reported
// success with the merge request unchanged (issue 1306). The arguments go
// through toolutil.UnmarshalParams, as every surface's do, and YOLO mode
// stands for the confirmation the call asks for.
func TestUpdate_AssigneeIDZero_RemovesEveryAssignee(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{"assignee_id": 0})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	assertBodyKeys(t, updateBody(t, input), map[string]string{"assignee_id": "0"})
}

// TestUpdate_EachFlagAlone_ReachesOnlyItsOwnKey drives the four boolean options
// of an update one at a time and holds the body to that one key.
func TestUpdate_EachFlagAlone_ReachesOnlyItsOwnKey(t *testing.T) {
	flags := map[string]UpdateInput{
		"remove_source_branch": {RemoveSourceBranch: new(true)},
		"squash":               {Squash: new(true)},
		"discussion_locked":    {DiscussionLocked: new(true)},
		"allow_collaboration":  {AllowCollaboration: new(true)},
	}
	for key, input := range flags {
		t.Run(key, func(t *testing.T) {
			assertBodyKeys(t, updateBody(t, input), map[string]string{key: "true"})
		})
	}
}

// mergeBody drives Merge on merge request 1, answering the pre-fetch with a
// merge request that enforces nothing so the body carries only what the
// caller set, and returns the body the mock received.
func mergeBody(t *testing.T, input MergeInput) map[string]json.RawMessage {
	t.Helper()
	var body map[string]json.RawMessage
	capture := captureJSONBody(t, http.MethodPut, pathMR1+"/merge", http.StatusOK, mrJSONCoverage, &body)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1 {
			testutil.RespondJSON(w, http.StatusOK, mrJSONCoverage)
			return
		}
		capture(w, r)
	}))
	input.ProjectID, input.MRIID = testProjectID, 1
	if _, err := Merge(context.Background(), client, input); err != nil {
		t.Fatalf("Merge() unexpected error: %v", err)
	}
	return body
}

// TestMerge_OptionalFields_ReachTheBody holds the merge body to exactly the
// keys the caller set and to an empty object when the caller set none.
func TestMerge_OptionalFields_ReachTheBody(t *testing.T) {
	tests := []struct {
		name  string
		input MergeInput
		want  map[string]string
	}{
		{"every optional field", MergeInput{
			MergeCommitMessage: "Merge commit", SquashCommitMessage: "Squash msg", SHA: testSHAAbc,
			Squash: new(true), ShouldRemoveSourceBranch: new(false), AutoMerge: new(true), MergeWhenPipelineSucceeds: new(false),
		}, map[string]string{
			"merge_commit_message": `"Merge commit"`, "squash_commit_message": `"Squash msg"`, "sha": `"` + testSHAAbc + `"`,
			"squash": "true", "should_remove_source_branch": "false", "auto_merge": "true", "merge_when_pipeline_succeeds": "false",
		}},
		{"nothing set", MergeInput{}, map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertBodyKeys(t, mergeBody(t, tt.input), tt.want)
		})
	}
}

// TestMerge_EachFlagAlone_ReachesOnlyItsOwnKey drives the four boolean options
// of a merge one at a time and holds the body to that one key.
func TestMerge_EachFlagAlone_ReachesOnlyItsOwnKey(t *testing.T) {
	flags := map[string]MergeInput{
		"squash":                       {Squash: new(true)},
		"should_remove_source_branch":  {ShouldRemoveSourceBranch: new(true)},
		"auto_merge":                   {AutoMerge: new(true)},
		"merge_when_pipeline_succeeds": {MergeWhenPipelineSucceeds: new(true)},
		"skip_merge_train":             {SkipMergeTrain: new(true)},
	}
	for key, input := range flags {
		t.Run(key, func(t *testing.T) {
			assertBodyKeys(t, mergeBody(t, input), map[string]string{key: "true"})
		})
	}
}

// TestAddSpentTime_DurationAndSummary_ReachTheBody holds the add-spent-time
// body to the duration and, when given, the summary, and to the duration
// alone otherwise.
func TestAddSpentTime_DurationAndSummary_ReachTheBody(t *testing.T) {
	tests := []struct {
		name    string
		summary string
		want    map[string]string
	}{
		{"with summary", "code review", map[string]string{"duration": `"2h"`, "summary": `"code review"`}},
		{"without summary", "", map[string]string{"duration": `"2h"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body map[string]json.RawMessage
			client := testutil.NewTestClient(t, captureJSONBody(t, http.MethodPost, pathMR1+"/add_spent_time", http.StatusCreated,
				`{"human_time_estimate":"","human_total_time_spent":"2h","time_estimate":0,"total_time_spent":7200}`, &body))
			out, err := AddSpentTime(context.Background(), client, AddSpentTimeInput{ProjectID: testProjectID, MRIID: 1, Duration: "2h", Summary: tt.summary})
			if err != nil {
				t.Fatalf("AddSpentTime() unexpected error: %v", err)
			}
			if out.TotalTimeSpent != 7200 {
				t.Errorf("TotalTimeSpent = %d, want 7200", out.TotalTimeSpent)
			}
			assertBodyKeys(t, body, tt.want)
		})
	}
}

// TestDependencyHandlers_BlockingID_ReachesTheRequest holds the dependency the
// caller named to the request: the body of a create, and the last path segment
// of a delete, which GitLab reads as the dependency's own id. Neither is a
// branch, so no gate could have seen either dropped.
func TestDependencyHandlers_BlockingID_ReachesTheRequest(t *testing.T) {
	t.Run("create sends blocking_merge_request_id", func(t *testing.T) {
		var body map[string]json.RawMessage
		client := testutil.NewTestClient(t, captureJSONBody(t, http.MethodPost, pathMR1+pathSuffixBlocks, http.StatusCreated, dependencyJSONCoverage, &body))
		if _, err := CreateDependency(context.Background(), client, DependencyInput{ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestID: 100}); err != nil {
			t.Fatalf("CreateDependency() unexpected error: %v", err)
		}
		assertBodyKeys(t, body, map[string]string{"blocking_merge_request_id": "100"})
	})
	t.Run("create sends the blocking merge request's IID and project", func(t *testing.T) {
		var body map[string]json.RawMessage
		client := testutil.NewTestClient(t, captureJSONBody(t, http.MethodPost, pathMR1+pathSuffixBlocks, http.StatusCreated, dependencyJSONCoverage, &body))
		if _, err := CreateDependency(context.Background(), client, DependencyInput{
			ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestIID: 7, BlockingProjectID: "group/other",
		}); err != nil {
			t.Fatalf("CreateDependency() unexpected error: %v", err)
		}
		assertBodyKeys(t, body, map[string]string{"blocking_merge_request_iid": "7", "blocking_project_id": `"group/other"`})
	})
	t.Run("create sends the blocking IID alone in this project", func(t *testing.T) {
		var body map[string]json.RawMessage
		client := testutil.NewTestClient(t, captureJSONBody(t, http.MethodPost, pathMR1+pathSuffixBlocks, http.StatusCreated, dependencyJSONCoverage, &body))
		if _, err := CreateDependency(context.Background(), client, DependencyInput{ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestIID: 7}); err != nil {
			t.Fatalf("CreateDependency() unexpected error: %v", err)
		}
		assertBodyKeys(t, body, map[string]string{"blocking_merge_request_iid": "7"})
	})
	t.Run("delete addresses the dependency by id", func(t *testing.T) {
		var path string
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodDelete {
				http.NotFound(w, r)
				return
			}
			path = r.URL.Path
			w.WriteHeader(http.StatusNoContent)
		}))
		if err := DeleteDependency(context.Background(), client, DeleteDependencyInput{ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestID: 57}); err != nil {
			t.Fatalf("DeleteDependency() unexpected error: %v", err)
		}
		if want := pathMR1 + pathSuffixBlocks + "/57"; path != want {
			t.Errorf("DELETE path = %q, want %q", path, want)
		}
	})
}

// TestDependencyHandlers_NoBlockingID_AreRefusedWithoutReachingGitLab holds
// both dependency handlers to refusing a call that names no dependency before
// anything is sent: a zero would go out as POST {"blocking_merge_request_id":0}
// or DELETE .../blocks/0, both of which GitLab answers 404, which reads as a
// merge request that does not exist rather than a parameter left out.
func TestDependencyHandlers_NoBlockingID_AreRefusedWithoutReachingGitLab(t *testing.T) {
	var sent atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sent.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	_, createErr := CreateDependency(t.Context(), client, DependencyInput{ProjectID: testProjectID, MRIID: 1})
	deleteErr := DeleteDependency(t.Context(), client, DeleteDependencyInput{ProjectID: testProjectID, MRIID: 1})
	for name, tt := range map[string]struct {
		err  error
		want string
	}{
		"create": {createErr, "one of blocking_merge_request_id and blocking_merge_request_iid is required"},
		"delete": {deleteErr, "blocking_merge_request_id is required"},
	} {
		t.Run(name, func(t *testing.T) {
			if tt.err == nil || !strings.Contains(tt.err.Error(), tt.want) {
				t.Errorf("error = %v, want one containing %q", tt.err, tt.want)
			}
		})
	}
	if got := sent.Load(); got != 0 {
		t.Errorf("requests sent = %d, want 0", got)
	}
}

// TestActionSpecs_Dependencies_RequireTheBlockingIDWhereGitLabDoes asserts the
// delete publishes blocking_merge_request_id as required on the route schema
// all three surfaces read, since GitLab's delete route has it as its last path
// segment, and that the create requires neither of the two alternatives
// GitLab takes exactly one of, which the handler refuses itself.
func TestActionSpecs_Dependencies_RequireTheBlockingIDWhereGitLabDoes(t *testing.T) {
	byTool := mergeRequestSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))))
	tests := []struct {
		tool     string
		required bool
	}{
		{"gitlab_mr_dependency_create", false},
		{"gitlab_mr_dependency_delete", true},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			required, _ := byTool[tt.tool].Route.InputSchema["required"].([]string)
			if slices.Contains(required, "blocking_merge_request_id") != tt.required {
				t.Errorf("required = %v, want blocking_merge_request_id required: %v", required, tt.required)
			}
			if slices.Contains(required, "blocking_merge_request_iid") {
				t.Errorf("required = %v, want blocking_merge_request_iid optional", required)
			}
		})
	}
}

// mrListing is one of the three merge request listings, driven by the query
// tests below through the one filter function they share.
type mrListing struct {
	name string
	path string
	// call lists with labels, not_labels and draft set to the values given, or
	// with no filter at all when they are zero.
	call func(*gitlabclient.Client, []string, []string, *bool) error
	// callFlags lists with only the boolean toggles given, which is how one of
	// them is driven on its own.
	callFlags func(*gitlabclient.Client, mrListFlags) error
	// lacks names the toggle this listing does not take, empty for none.
	lacks string
	// callApprovers lists with only approved_by_usernames given.
	callApprovers func(*gitlabclient.Client, []string) error
}

// mrListFlags carries the boolean listing toggles, so a test can hand one
// listing the flags without naming its input type. The project listing takes
// no non_archived.
type mrListFlags struct {
	withLabelsDetails      *bool
	withMergeStatusRecheck *bool
	nonArchived            *bool
}

// mrListings names the three listings and how each is called.
var mrListings = []mrListing{
	{
		name: "project", path: pathMRs, lacks: "non_archived",
		call: func(c *gitlabclient.Client, labels, notLabels []string, draft *bool) error {
			_, err := List(context.Background(), c, ListInput{ProjectID: testProjectID, Labels: labels, NotLabels: notLabels, Draft: draft})
			return err
		},
		callFlags: func(c *gitlabclient.Client, flags mrListFlags) error {
			_, err := List(context.Background(), c, ListInput{
				ProjectID:         testProjectID,
				WithLabelsDetails: flags.withLabelsDetails, WithMergeStatusRecheck: flags.withMergeStatusRecheck,
			})
			return err
		},
		callApprovers: func(c *gitlabclient.Client, usernames []string) error {
			_, err := List(context.Background(), c, ListInput{ProjectID: testProjectID, ApprovedByUsernames: usernames})
			return err
		},
	},
	{
		name: "global", path: pathGlobalMRs,
		call: func(c *gitlabclient.Client, labels, notLabels []string, draft *bool) error {
			_, err := ListGlobal(context.Background(), c, ListGlobalInput{Labels: labels, NotLabels: notLabels, Draft: draft})
			return err
		},
		callFlags: func(c *gitlabclient.Client, flags mrListFlags) error {
			_, err := ListGlobal(context.Background(), c, ListGlobalInput{
				WithLabelsDetails: flags.withLabelsDetails, WithMergeStatusRecheck: flags.withMergeStatusRecheck,
				NonArchived: flags.nonArchived,
			})
			return err
		},
		callApprovers: func(c *gitlabclient.Client, usernames []string) error {
			_, err := ListGlobal(context.Background(), c, ListGlobalInput{ApprovedByUsernames: usernames})
			return err
		},
	},
	{
		name: "group", path: pathGroupMRs,
		call: func(c *gitlabclient.Client, labels, notLabels []string, draft *bool) error {
			_, err := ListGroup(context.Background(), c, ListGroupInput{GroupID: "99", Labels: labels, NotLabels: notLabels, Draft: draft})
			return err
		},
		callFlags: func(c *gitlabclient.Client, flags mrListFlags) error {
			_, err := ListGroup(context.Background(), c, ListGroupInput{
				GroupID:           "99",
				WithLabelsDetails: flags.withLabelsDetails, WithMergeStatusRecheck: flags.withMergeStatusRecheck,
				NonArchived: flags.nonArchived,
			})
			return err
		},
		callApprovers: func(c *gitlabclient.Client, usernames []string) error {
			_, err := ListGroup(context.Background(), c, ListGroupInput{GroupID: "99", ApprovedByUsernames: usernames})
			return err
		},
	},
}

// mrListFlagSetters names each boolean listing toggle by the query key it must
// reach, and sets that one alone.
var mrListFlagSetters = map[string]func(*bool) mrListFlags{
	"with_labels_details":       func(v *bool) mrListFlags { return mrListFlags{withLabelsDetails: v} },
	"with_merge_status_recheck": func(v *bool) mrListFlags { return mrListFlags{withMergeStatusRecheck: v} },
	"non_archived":              func(v *bool) mrListFlags { return mrListFlags{nonArchived: v} },
}

// TestMergeRequestListings_LabelAndDraftFilters_ReachTheQuery holds the three
// filters no listing test read off the wire, labels, not[labels] and draft, to
// the query each listing sends. The three listings share one filter function,
// and a guard inverted there would drop the caller's filter from all of them
// while every response-only assertion stayed green.
func TestMergeRequestListings_LabelAndDraftFilters_ReachTheQuery(t *testing.T) {
	for _, listing := range mrListings {
		t.Run(listing.name, func(t *testing.T) {
			var q url.Values
			client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, listing.path, &q))
			if err := listing.call(client, []string{testLabelBug, "critical"}, []string{testLabelWontfix}, new(false)); err != nil {
				t.Fatalf("%s listing unexpected error: %v", listing.name, err)
			}
			assertQuery(t, q, "labels", "bug,critical")
			assertQuery(t, q, "not[labels]", testLabelWontfix)
			assertQuery(t, q, "draft", "false")
		})
	}
}

// TestMergeRequestListings_NoFilter_SendsAnEmptyQuery holds an unfiltered
// listing to a query with nothing in it. It is the absence half of every
// filter assertion: an unset numeric filter sent as its zero asks GitLab for
// author, assignee or reviewer 0, and an unset flag sent as false narrows a
// listing nobody narrowed.
func TestMergeRequestListings_NoFilter_SendsAnEmptyQuery(t *testing.T) {
	for _, listing := range mrListings {
		t.Run(listing.name, func(t *testing.T) {
			var q url.Values
			client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, listing.path, &q))
			if err := listing.call(client, nil, nil, nil); err != nil {
				t.Fatalf("%s listing unexpected error: %v", listing.name, err)
			}
			if len(q) != 0 {
				t.Errorf("unfiltered %s listing sent query %v, want none", listing.name, q)
			}
		})
	}
}

// TestMergeRequestListings_EachFlagAlone_ReachesOnlyItsOwnKey drives the three
// boolean listing toggles one at a time. A fixture setting all three cannot
// tell them apart: the setter calls in applyMergeRequestListFilters can be
// crossed pairwise and every key still carries the one value they share.
// Driven alone, the guard of the flag that was set writes the caller's value
// under the other flag's key, and the other guard never fires at all, so the
// key the caller asked for is missing and a key nobody asked for is there. The
// query is held to that one key to catch the second half of it.
func TestMergeRequestListings_EachFlagAlone_ReachesOnlyItsOwnKey(t *testing.T) {
	for _, listing := range mrListings {
		t.Run(listing.name, func(t *testing.T) {
			for key, set := range mrListFlagSetters {
				if key == listing.lacks {
					continue
				}
				t.Run(key, func(t *testing.T) {
					var q url.Values
					client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, listing.path, &q))
					if err := listing.callFlags(client, set(new(true))); err != nil {
						t.Fatalf("%s listing unexpected error: %v", listing.name, err)
					}
					assertQuery(t, q, key, "true")
					if len(q) != 1 {
						t.Errorf("%s listing with %s alone sent query %v, want %s and nothing else", listing.name, key, q, key)
					}
				})
			}
		})
	}
}

// TestMergeRequestListings_ApprovedByUsernames_AreSentAsGitLabReadsThem drives
// the approver usernames of the three listings through what GitLab's
// array_none_any validator accepts: a list under approved_by_usernames[], or
// None or Any alone under the bare key. An empty list filters by nothing and
// sends nothing.
func TestMergeRequestListings_ApprovedByUsernames_AreSentAsGitLabReadsThem(t *testing.T) {
	cases := []struct {
		name      string
		usernames []string
		want      url.Values
	}{
		{"one name", []string{"alice"}, url.Values{"approved_by_usernames[]": {"alice"}}},
		{"several names", []string{"alice", "bob"}, url.Values{"approved_by_usernames[]": {"alice", "bob"}}},
		{"None alone", []string{"None"}, url.Values{"approved_by_usernames": {"None"}}},
		{"any in lower case", []string{" any "}, url.Values{"approved_by_usernames": {"Any"}}},
		{"an empty list", []string{}, url.Values{}},
	}
	for _, listing := range mrListings {
		for _, tc := range cases {
			t.Run(listing.name+"/"+tc.name, func(t *testing.T) {
				var q url.Values
				client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, listing.path, &q))
				if err := listing.callApprovers(client, tc.usernames); err != nil {
					t.Fatalf("%s listing unexpected error: %v", listing.name, err)
				}
				if !maps.EqualFunc(q, tc.want, slices.Equal[[]string]) {
					t.Errorf("%s listing sent query %v, want %v", listing.name, q, tc.want)
				}
			})
		}
	}
}

// TestMergeRequestListings_ApproverLiteralAmongNames_IsRefused holds None and
// Any beside a username to a refusal before any request. GitLab reads either
// one anywhere in the list as the whole filter and drops the names, so the
// caller would be answered a list it did not ask for.
func TestMergeRequestListings_ApproverLiteralAmongNames_IsRefused(t *testing.T) {
	for _, listing := range mrListings {
		for _, usernames := range [][]string{{"None", "alice"}, {"alice", "any"}} {
			t.Run(listing.name+"/"+strings.Join(usernames, " "), func(t *testing.T) {
				client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
				err := listing.callApprovers(client, usernames)
				if err == nil {
					t.Fatalf("%s listing accepted %q, want a refusal", listing.name, usernames)
				}
				if !strings.Contains(err.Error(), "approved_by_usernames") || !strings.Contains(err.Error(), "must be the only value") {
					t.Errorf("%s listing refused with %q, want it to name approved_by_usernames and the rule", listing.name, err)
				}
			})
		}
	}
}

// TestMergeRequestListings_MoreApproversThanGitLabReads_AreRefused holds six
// different approvers, by username and by ID, to a refusal before any request.
// GitLab keeps the first five and says nothing of the sixth, so the caller
// would be answered merge requests that user did not approve.
func TestMergeRequestListings_MoreApproversThanGitLabReads_AreRefused(t *testing.T) {
	names := []string{"a", "b", "c", "d", "e", "f"}
	ids := toolutil.ApproverIDsFilter{"1", "2", "3", "4", "5", "6"}
	cases := []struct {
		name, param string
		call        func(*gitlabclient.Client) error
	}{
		{"project ids", "approved_by_ids", func(c *gitlabclient.Client) error {
			_, err := List(context.Background(), c, ListInput{ProjectID: testProjectID, ApprovedByIDs: ids})
			return err
		}},
		{"global ids", "approved_by_ids", func(c *gitlabclient.Client) error {
			_, err := ListGlobal(context.Background(), c, ListGlobalInput{ApprovedByIDs: ids})
			return err
		}},
		{"group ids", "approved_by_ids", func(c *gitlabclient.Client) error {
			_, err := ListGroup(context.Background(), c, ListGroupInput{GroupID: "99", ApprovedByIDs: ids})
			return err
		}},
	}
	for _, listing := range mrListings {
		cases = append(cases, struct {
			name, param string
			call        func(*gitlabclient.Client) error
		}{listing.name + " usernames", "approved_by_usernames", func(c *gitlabclient.Client) error {
			return listing.callApprovers(c, names)
		}})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call(testutil.NewTestClient(t, testutil.ForbiddenHandler(t)))
			if err == nil {
				t.Fatal("six approvers were accepted, want a refusal")
			}
			want := tc.param + ": GitLab reads 5 users at most and drops the others, and 6 were given"
			if !strings.Contains(err.Error(), want) {
				t.Errorf("refused with %q, want it to contain %q", err, want)
			}
		})
	}
}

// TestList_FiveApproversAndARepeatedOne_AreSent holds the limit to different
// users, as GitLab counts them after it drops the repeated ones.
func TestList_FiveApproversAndARepeatedOne_AreSent(t *testing.T) {
	var q url.Values
	client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, pathMRs, &q))
	names := []string{"a", "b", "c", "d", "e", "a"}
	if _, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, ApprovedByUsernames: names}); err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if got := q["approved_by_usernames[]"]; !slices.Equal(got, names) {
		t.Errorf("approved_by_usernames[] = %v, want %v", got, names)
	}
}

// TestList_IIDs_ReachTheQuery holds the iids filter, which only the project
// listing offers, to the repeated iids[] keys GitLab reads.
func TestList_IIDs_ReachTheQuery(t *testing.T) {
	var q url.Values
	client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, pathMRs, &q))
	if _, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, IIDs: []int64{3, 5}}); err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if got := q["iids[]"]; !slices.Equal(got, []string{"3", "5"}) {
		t.Errorf("iids[] = %v, want [3 5] (all=%v)", got, q)
	}
}

// TestRebase_SkipCI_ReachesTheBody holds skip_ci to the rebase body when the
// caller set it and to an empty object when the caller did not, and reads the
// in-progress flag off the status: GitLab answers 202 while the rebase runs
// and 200 once it has nothing to do, and only the first is "in progress".
func TestRebase_SkipCI_ReachesTheBody(t *testing.T) {
	tests := []struct {
		name           string
		skipCI         bool
		status         int
		want           map[string]string
		wantInProgress bool
	}{
		{"skip_ci accepted", true, http.StatusAccepted, map[string]string{"skip_ci": "true"}, true},
		{"no skip_ci already up to date", false, http.StatusOK, map[string]string{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body map[string]json.RawMessage
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPut || r.URL.Path != pathMR1+"/rebase" {
					http.NotFound(w, r)
					return
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode rebase body: %v", err)
				}
				w.WriteHeader(tt.status)
			}))
			out, err := Rebase(context.Background(), client, RebaseInput{ProjectID: testProjectID, MRIID: 1, SkipCI: tt.skipCI})
			if err != nil {
				t.Fatalf("Rebase() unexpected error: %v", err)
			}
			assertBodyKeys(t, body, tt.want)
			if out.RebaseInProgress != tt.wantInProgress {
				t.Errorf("RebaseInProgress = %v, want %v for a %d", out.RebaseInProgress, tt.wantInProgress, tt.status)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// The hint each status earns, held to its text
// ---------------------------------------------------------------------------.

// statusHintCase is one GitLab status answered to one handler and the hint the
// error has to carry, or the fragment it must not carry.
type statusHintCase struct {
	name   string
	status int
	call   func(*gitlabclient.Client) error
	want   string
	reject string
}

// runStatusHintCases answers every request with the case's status and holds
// the error to its hint. Each status is its own case because a hint guarded by
// a disjunction of two statuses is held by neither status alone, which is
// how a rebase's 403 could lose its hint to a 409 without a test noticing.
func runStatusHintCases(t *testing.T, tests []statusHintCase) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"as GitLab said"}`)
			}))
			err := tt.call(client)
			if err == nil {
				t.Fatalf("error = nil, want a %d reported", tt.status)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to carry %q", err, tt.want)
			}
			if tt.reject != "" && strings.Contains(err.Error(), tt.reject) {
				t.Errorf("error = %q, must not carry %q", err, tt.reject)
			}
		})
	}
}

// TestStatusHints_EachStatusEarnsItsOwnHint holds the hints guarded by two
// statuses to each status on its own, and holds the fall-through of each
// handler to GitLab's own message rather than a hint written for another
// status.
func TestStatusHints_EachStatusEarnsItsOwnHint(t *testing.T) {
	rebase := func(c *gitlabclient.Client) error {
		_, err := Rebase(context.Background(), c, RebaseInput{ProjectID: testProjectID, MRIID: 1})
		return err
	}
	approve := func(c *gitlabclient.Client) error {
		_, err := Approve(context.Background(), c, ApproveInput{ProjectID: testProjectID, MRIID: 1})
		return err
	}
	createDependency := func(c *gitlabclient.Client) error {
		_, err := CreateDependency(context.Background(), c, DependencyInput{ProjectID: testProjectID, MRIID: 1, BlockingMergeRequestID: 100})
		return err
	}
	cancelAutoMerge := func(c *gitlabclient.Client) error {
		_, err := CancelAutoMerge(context.Background(), c, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
		return err
	}
	createTodo := func(c *gitlabclient.Client) error {
		_, err := CreateTodo(context.Background(), c, CreateTodoInput{ProjectID: testProjectID, MRIID: 1})
		return err
	}
	merge := func(c *gitlabclient.Client) error {
		_, err := Merge(context.Background(), c, MergeInput{ProjectID: testProjectID, MRIID: 1})
		return err
	}
	// The global listing's hint offered scope=created_by_me "to narrow
	// further", which is the scope GitLab already answers with when none is
	// sent (issue 1172), and no scope is a remedy for a 401 there: the route
	// demands a user only when scope is not all, and the API guard refuses a
	// token it cannot use whatever the scope. So the hint names the token and
	// offers neither a scope nor a narrowing.
	listGlobal := func(c *gitlabclient.Client) error {
		_, err := ListGlobal(context.Background(), c, ListGlobalInput{})
		return err
	}
	runStatusHintCases(t, []statusHintCase{
		{"list global 401 offers no scope", http.StatusUnauthorized, listGlobal, "has not been revoked", "scope="},
		{"list global 401 offers no narrowing", http.StatusUnauthorized, listGlobal, "has not been revoked", "narrow"},
		{"list global 403 keeps GitLab's message", http.StatusForbidden, listGlobal, "as GitLab said", "has not been revoked"},
		{"rebase 403", http.StatusForbidden, rebase, "rebase_in_progress", ""},
		{"rebase 409", http.StatusConflict, rebase, "rebase_in_progress", ""},
		{"rebase 422 keeps GitLab's message", http.StatusUnprocessableEntity, rebase, "as GitLab said", "rebase_in_progress"},
		{"approve 401", http.StatusUnauthorized, approve, "self-approval", ""},
		{"approve 403", http.StatusForbidden, approve, "self-approval", ""},
		{"create dependency 422", http.StatusUnprocessableEntity, createDependency, "cycle", ""},
		{"create dependency 400", http.StatusBadRequest, createDependency, "cycle", ""},
		{"create dependency 500 keeps GitLab's message", http.StatusInternalServerError, createDependency, "as GitLab said", "cycle"},
		{"cancel auto merge 405", http.StatusMethodNotAllowed, cancelAutoMerge, wantAutoMergeFieldHint, ""},
		{"cancel auto merge 406", http.StatusNotAcceptable, cancelAutoMerge, wantAutoMergeFieldHint, ""},
		{"cancel auto merge 401", http.StatusUnauthorized, cancelAutoMerge, hintCancelAutoMergeRefused, hintNoAutoMergeToCancel},
		{"cancel auto merge 404 is not a refusal", http.StatusNotFound, cancelAutoMerge, hintVerifyMR, hintCancelAutoMergeRefused},
		{"merge 401", http.StatusUnauthorized, merge, hintMergeRefused, ""},
		{"merge 403", http.StatusForbidden, merge, hintMergeRefused, ""},
		{"merge 409 keeps GitLab's message", http.StatusConflict, merge, "as GitLab said", hintMergeRefused},
		{"create todo 404 is not an existing todo", http.StatusNotFound, createTodo, hintVerifyMR, "pending todo"},
	})
}

// TestPermissionHints_CredentialRefused_CarryNoPermissionHint verifies that
// a refusal GitLab said was about the credential, rather than about a
// permission, gets none of the permission hints above.
//
// Approve used to hint on any 401, so an expired or revoked token was
// described as "GitLab rejected the token itself" and then told the author may
// not approve their own merge request. The same holds for the API guard's 403
// about a token scope, which is not a role either. Merge and the auto-merge
// cancel are held to it too, since they now hint on a refusal where they
// hinted on nothing.
func TestPermissionHints_CredentialRefused_CarryNoPermissionHint(t *testing.T) {
	const (
		revokedTokenBody = `{"error":"invalid_token","error_description":"Token was revoked. You have to re-authorize from the user."}`
		missingScopeBody = `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token.","scope":"api"}`
	)
	approve := func(c *gitlabclient.Client) error {
		_, err := Approve(context.Background(), c, ApproveInput{ProjectID: testProjectID, MRIID: 1})
		return err
	}
	merge := func(c *gitlabclient.Client) error {
		_, err := Merge(context.Background(), c, MergeInput{ProjectID: testProjectID, MRIID: 1})
		return err
	}
	cancelAutoMerge := func(c *gitlabclient.Client) error {
		_, err := CancelAutoMerge(context.Background(), c, MergeRequestInput{ProjectID: testProjectID, MRIID: 1})
		return err
	}
	tests := []struct {
		name   string
		status int
		body   string
		call   func(*gitlabclient.Client) error
		reject string
	}{
		{"approve with a revoked token", http.StatusUnauthorized, revokedTokenBody, approve, "self-approval"},
		{"approve without the api scope", http.StatusForbidden, missingScopeBody, approve, "self-approval"},
		{"merge with a revoked token", http.StatusUnauthorized, revokedTokenBody, merge, hintMergeRefused},
		{"merge without the api scope", http.StatusForbidden, missingScopeBody, merge, hintMergeRefused},
		{"cancel auto merge with a revoked token", http.StatusUnauthorized, revokedTokenBody, cancelAutoMerge, hintCancelAutoMergeRefused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			err := tt.call(client)
			if err == nil {
				t.Fatalf("error = nil, want the %d reported", tt.status)
			}
			if strings.Contains(err.Error(), tt.reject) || strings.Contains(err.Error(), "Suggestion") {
				t.Errorf("error = %q, must carry no permission hint after a refusal of the credential", err)
			}
		})
	}
}

// dropConnectionHandler hijacks the connection and closes it without writing
// a response, which reaches the client as a transport error carrying no
// response at all: the one shape of failure the status checks cannot read.
func dropConnectionHandler(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, _ *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("response writer does not support hijacking")
			http.Error(w, "response writer does not support hijacking", http.StatusInternalServerError)
			return
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		_ = conn.Close()
	}
}

// TestMerge_NonMethodNotAllowedFailures_KeepGitLabsMessage holds a merge that
// fails with anything but a 405 to GitLab's own message, even when the
// pre-fetched merge request has a blocker the 405 diagnosis would name: a 409
// is a SHA that moved, and telling the caller the request is a draft instead
// sends them to fix the wrong thing. The dropped connection is the failure
// with no response at all, which the same check has to survive.
func TestMerge_NonMethodNotAllowedFailures_KeepGitLabsMessage(t *testing.T) {
	const draftMR = `{"id":100,"iid":1,"state":"opened","draft":true,"detailed_merge_status":"draft_status","blocking_discussions_resolved":true}`
	tests := []struct {
		name   string
		merge  http.HandlerFunc
		want   string
		reject string
	}{
		{"409 sha mismatch", func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusConflict, `{"message":"SHA does not match HEAD of source branch"}`)
		}, "SHA does not match", "cannot be merged"},
		{"dropped connection", dropConnectionHandler(t), "mrMerge", "cannot be merged"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == pathMR1:
					testutil.RespondJSON(w, http.StatusOK, draftMR)
				case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
					tt.merge(w, r)
				default:
					http.NotFound(w, r)
				}
			}))
			_, err := Merge(context.Background(), client, MergeInput{ProjectID: testProjectID, MRIID: 1})
			if err == nil {
				t.Fatal("Merge() error = nil, want the failure reported")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Merge() error = %q, want it to carry %q", err, tt.want)
			}
			if strings.Contains(err.Error(), tt.reject) {
				t.Errorf("Merge() error = %q, must not diagnose a blocker on a failure that was not a 405", err)
			}
		})
	}
}

// TestCreateTodo_DroppedConnection_IsAnError holds a to-do creation whose
// connection dropped before any response to an error rather than a crash:
// the already-exists check reads the status off a response that this failure
// never produced, and has to notice that before it reads anything.
func TestCreateTodo_DroppedConnection_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, dropConnectionHandler(t))
	_, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("CreateTodo() error = nil, want the dropped connection reported")
	}
	if !strings.Contains(err.Error(), "mrCreateTodo") || strings.Contains(err.Error(), "pending todo") {
		t.Errorf("CreateTodo() error = %q, want the operation's own error and no already-exists hint", err)
	}
}

// TestMerge_MethodNotAllowed_DiagnosisNamesEachBlockerOnce holds the whole
// reason list of a 405 diagnosis to the merge request GitLab described, case
// by case: a status hint names its blocker once even when the field-level
// check would name it again, a clean field contributes nothing, a status the
// table has no hint for contributes nothing, and the state and merge error
// are named as GitLab sent them. The substring assertions this joins could
// see a blocker missing and never one invented.
func TestMerge_MethodNotAllowed_DiagnosisNamesEachBlockerOnce(t *testing.T) {
	tests := []struct {
		name string
		mr   string
		want string
	}{
		{
			"pipeline running and nothing else", `{"state":"opened","detailed_merge_status":"ci_still_running","blocking_discussions_resolved":true}`,
			mergeStatusHints["ci_still_running"],
		},
		{
			"draft named by status and field once", `{"state":"opened","detailed_merge_status":"draft_status","draft":true,"blocking_discussions_resolved":true}`,
			mergeStatusHints["draft_status"],
		},
		{
			"conflict named by status and field once", `{"state":"opened","detailed_merge_status":"conflict","has_conflicts":true,"blocking_discussions_resolved":true}`,
			mergeStatusHints["conflict"],
		},
		{
			"discussions named by status and field once", `{"state":"opened","detailed_merge_status":"discussions_not_resolved"}`,
			mergeStatusHints["discussions_not_resolved"],
		},
		{
			"not open named by status and state once", `{"state":"closed","detailed_merge_status":"not_open","blocking_discussions_resolved":true}`,
			mergeStatusHints["not_open"],
		},
		{
			"unknown status leaves the fields to speak", `{"state":"merged","detailed_merge_status":"mergeable","draft":true,"has_conflicts":true}`,
			"the merge request is a draft; there are merge conflicts; unresolved blocking discussions; " +
				`merge request state is "merged" (must be opened)`,
		},
		{
			"merge error is quoted after the rest", `{"state":"opened","detailed_merge_status":"unchecked","blocking_discussions_resolved":true,"merge_error":"hook declined"}`,
			mergeStatusHints["unchecked"] + "; GitLab merge error: hook declined",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == pathMR1:
					testutil.RespondJSON(w, http.StatusOK, `{"id":100,"iid":1,`+tt.mr[1:])
				case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
					testutil.RespondJSON(w, http.StatusMethodNotAllowed, `{"message":"405 Method Not Allowed"}`)
				default:
					http.NotFound(w, r)
				}
			}))
			_, err := Merge(context.Background(), client, MergeInput{ProjectID: testProjectID, MRIID: 1})
			if err == nil {
				t.Fatal("Merge() error = nil, want the 405 diagnosed")
			}
			if prefix := "mrMerge: merge request !1 cannot be merged (" + tt.want + "): "; !strings.HasPrefix(err.Error(), prefix) {
				t.Errorf("Merge() error =\n%q\nwant it to open with\n%q", err, prefix)
			}
		})
	}
}

// TestMerge_MethodNotAllowedOnACleanRequest_KeepsGitLabsMessage holds a 405
// on a merge request with nothing wrong with it to GitLab's message: a
// diagnosis with no reasons in it would be an empty pair of parentheses.
func TestMerge_MethodNotAllowedOnACleanRequest_KeepsGitLabsMessage(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathMR1:
			testutil.RespondJSON(w, http.StatusOK, `{"id":100,"iid":1,"state":"opened","detailed_merge_status":"mergeable","blocking_discussions_resolved":true}`)
		case r.Method == http.MethodPut && r.URL.Path == pathMR1+"/merge":
			testutil.RespondJSON(w, http.StatusMethodNotAllowed, `{"message":"as GitLab said"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	_, err := Merge(context.Background(), client, MergeInput{ProjectID: testProjectID, MRIID: 1})
	if err == nil {
		t.Fatal("Merge() error = nil, want the 405 reported")
	}
	if !strings.Contains(err.Error(), "as GitLab said") || strings.Contains(err.Error(), "cannot be merged") {
		t.Errorf("Merge() error = %q, want GitLab's message and no diagnosis", err)
	}
}

// ---------------------------------------------------------------------------
// Optional keys of the reviewer and to-do answers
// ---------------------------------------------------------------------------.

// TestReviewers_OptionalKeys_ReachTheOutputOrStayEmpty holds a reviewer's
// review state, assignment time and user to the output, and holds a reviewer
// GitLab sent without a time or a user to empty fields rather than a crash:
// the time is formatted through a pointer the guard has to check first.
func TestReviewers_OptionalKeys_ReachTheOutputOrStayEmpty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1+"/reviewers" {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"user":{"id":10,"username":"carol","name":"Carol","state":"active","avatar_url":"http://a/carol","web_url":"http://carol"},"state":"reviewed","created_at":"2026-03-01T10:00:00Z"},
				{"state":"unreviewed"}
			]`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Reviewers(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("Reviewers() unexpected error: %v", err)
	}
	want := []ReviewerOutput{
		{ID: 10, Username: "carol", Name: "Carol", State: "active", AvatarURL: "http://a/carol", WebURL: "http://carol", Review: "reviewed", CreatedAt: "2026-03-01T10:00:00Z"},
		{Review: "unreviewed"},
	}
	if !slices.Equal(out.Reviewers, want) {
		t.Errorf("Reviewers = %+v, want %+v", out.Reviewers, want)
	}
}

// TestCreateTodo_MissingTargetProjectAndTime_LeaveTheirFieldsEmpty holds a
// to-do GitLab sent without a target, a project or a creation time to empty
// fields on the output, with the rest filled: each is read through a pointer
// the handler guards.
func TestCreateTodo_MissingTargetProjectAndTime_LeaveTheirFieldsEmpty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1+"/todo" {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":7,"action_name":"marked","target_type":"MergeRequest","target_url":"http://mr/1","state":"pending"}`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("CreateTodo() unexpected error: %v", err)
	}
	want := CreateTodoOutput{ID: 7, ActionName: testActionMarked, TargetType: testTargetTypeMR, TargetURL: "http://mr/1", State: testStatePending}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("CreateTodo() = %+v, want %+v", out, want)
	}
}

// ---------------------------------------------------------------------------
// The converter, one field at a time
// ---------------------------------------------------------------------------.

// getOutputFor answers the merge request GET with body and returns what Get
// hands back.
func getOutputFor(t *testing.T, body string) Output {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1 {
			testutil.RespondJSON(w, http.StatusOK, body)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf(fmtMRGetErr, err)
	}
	return out
}

// TestToOutput_EachFlagAlone_SetsOnlyItsOwnField sends the merge request with
// one boolean key true at a time and holds the output to the baseline with
// that one field set, which is the only fixture that can tell two flags of a
// struct of sixteen apart: a converter reading a neighbour's key passes any
// fixture that sets them all. The expectation is built by decoding the same
// key into the output type, since the two spell every one of these the same
// way.
func TestToOutput_EachFlagAlone_SetsOnlyItsOwnField(t *testing.T) {
	baseline := getOutputFor(t, `{"id":100,"iid":1}`)
	flags := []string{
		"imported", "draft", "has_conflicts", "blocking_discussions_resolved", "squash", "squash_on_merge",
		"merge_when_pipeline_succeeds", "should_remove_source_branch", "force_remove_source_branch",
		"allow_collaboration", "allow_maintainer_to_push", "discussion_locked", "rebase_in_progress",
		"subscribed", "first_contribution", "work_in_progress",
	}
	for _, flag := range flags {
		t.Run(flag, func(t *testing.T) {
			got := getOutputFor(t, `{"id":100,"iid":1,"`+flag+`":true}`)
			want := baseline
			if err := json.Unmarshal([]byte(`{"`+flag+`":true}`), &want); err != nil {
				t.Fatalf("decode the flag into the output type: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("with %s true the output is\n%+v\nwant\n%+v", flag, got, want)
			}
		})
	}
}

// TestToOutput_EachScalarReadsItsOwnKey sends a merge request in which no two
// keys share a value and holds every non-boolean field the converter assigns
// to the key it is named after. A fixture where two fields agree, as the rich
// one does for merged_by and merge_user and for the two project ids, cannot
// tell a swapped assignment from a right one.
func TestToOutput_EachScalarReadsItsOwnKey(t *testing.T) {
	out := getOutputFor(t, `{
		"id":100,"iid":1,"project_id":42,"source_project_id":43,"target_project_id":44,
		"title":"the title","description":"the description","state":"locked",
		"imported_from":"github","source_branch":"src","target_branch":"tgt","web_url":"http://mr/1",
		"detailed_merge_status":"need_rebase","sha":"sha-head","merge_commit_sha":"sha-merge","squash_commit_sha":"sha-squash",
		"user_notes_count":5,"upvotes":6,"downvotes":7,"diverged_commits_count":8,"changes_count":"9","merge_error":"the error",
		"author":{"username":"u-author"},"assignee":{"username":"u-assignee"},"merge_user":{"username":"u-merge-user"},
		"merged_by":{"username":"u-merged-by"},"closed_by":{"username":"u-closed-by"},
		"assignees":[{"username":"u-assignee-1"},{"username":"u-assignee-2"}],"reviewers":[{"username":"u-reviewer"}],
		"labels":["l-one","l-two"],"label_details":[{"id":31,"name":"l-one"}],
		"milestone":{"id":32,"title":"m-title"},"references":{"short":"!1","full":"g/p!1"},
		"task_completion_status":{"count":33,"completed_count":34},"time_stats":{"time_estimate":35,"total_time_spent":36},
		"user":{"can_merge":true},"diff_refs":{"base_sha":"sha-base","head_sha":"sha-diff-head","start_sha":"sha-start"},
		"pipeline":{"id":37},"head_pipeline":{"id":38},
		"merge_after":"2026-01-01T00:00:01Z","created_at":"2026-01-01T00:00:02Z","updated_at":"2026-01-01T00:00:03Z",
		"merged_at":"2026-01-01T00:00:04Z","closed_at":"2026-01-01T00:00:05Z","prepared_at":"2026-01-01T00:00:06Z",
		"latest_build_started_at":"2026-01-01T00:00:07Z","latest_build_finished_at":"2026-01-01T00:00:08Z",
		"first_deployed_to_production_at":"2026-01-01T00:00:09Z"
	}`)
	checks := []struct {
		name string
		got  any
		want any
	}{
		{"id", out.ID, int64(100)},
		{"iid", out.IID, int64(1)},
		{"project_id", out.ProjectID, int64(42)},
		{"source_project_id", out.SourceProjectID, int64(43)},
		{"target_project_id", out.TargetProjectID, int64(44)},
		{"title", out.Title, "the title"},
		{"description", out.Description, "the description"},
		{"state", out.State, "locked"},
		{"imported_from", out.ImportedFrom, "github"},
		{"source_branch", out.SourceBranch, "src"},
		{"target_branch", out.TargetBranch, "tgt"},
		{"web_url", out.WebURL, "http://mr/1"},
		{"detailed_merge_status", out.DetailedMergeStatus, "need_rebase"},
		{"sha", out.SHA, "sha-head"},
		{"merge_commit_sha", out.MergeCommitSHA, "sha-merge"},
		{"squash_commit_sha", out.SquashCommitSHA, "sha-squash"},
		{"user_notes_count", out.UserNotesCount, int64(5)},
		{"upvotes", out.Upvotes, int64(6)},
		{"downvotes", out.Downvotes, int64(7)},
		{"diverged_commits_count", out.DivergedCommitsCount, int64(8)},
		{"changes_count", out.ChangesCount, "9"},
		{"merge_error", out.MergeError, "the error"},
		{"author", authorName(out.Author), "u-author"},
		{"assignee", userName(out.Assignee), "u-assignee"},
		{"merge_user", userName(out.MergeUser), "u-merge-user"},
		{"merged_by", userName(out.MergedBy), "u-merged-by"},
		{"closed_by", userName(out.ClosedBy), "u-closed-by"},
		{"assignees", userNames(out.Assignees), []string{"u-assignee-1", "u-assignee-2"}},
		{"reviewers", userNames(out.Reviewers), []string{"u-reviewer"}},
		{"labels", out.Labels, []string{"l-one", "l-two"}},
		{"label_details", func() any {
			if len(out.LabelDetails) != 1 || out.LabelDetails[0] == nil {
				return out.LabelDetails
			}
			return out.LabelDetails[0].ID
		}(), int64(31)},
		{"milestone", func() any {
			if out.Milestone == nil {
				return nil
			}
			return out.Milestone.Title
		}(), "m-title"},
		{"references", func() any {
			if out.References == nil {
				return nil
			}
			return out.References.Full
		}(), "g/p!1"},
		{"task_completion_status", func() any {
			if out.TaskCompletionStatus == nil {
				return nil
			}
			return []int64{out.TaskCompletionStatus.Count, out.TaskCompletionStatus.CompletedCount}
		}(), []int64{33, 34}},
		{"time_stats", func() any {
			if out.TimeStats == nil {
				return nil
			}
			return []int64{out.TimeStats.TimeEstimate, out.TimeStats.TotalTimeSpent}
		}(), []int64{35, 36}},
		{"user", func() any {
			if out.User == nil {
				return nil
			}
			return out.User.CanMerge
		}(), true},
		{"diff_refs", out.DiffRefs, &DiffRefsOutput{BaseSHA: "sha-base", HeadSHA: "sha-diff-head", StartSHA: "sha-start"}},
		{"pipeline", func() any {
			if out.Pipeline == nil {
				return nil
			}
			return out.Pipeline.ID
		}(), int64(37)},
		{"head_pipeline", func() any {
			if out.HeadPipeline == nil {
				return nil
			}
			return out.HeadPipeline.ID
		}(), int64(38)},
		{"merge_after", out.MergeAfter, "2026-01-01T00:00:01Z"},
		{"created_at", out.CreatedAt, "2026-01-01T00:00:02Z"},
		{"updated_at", out.UpdatedAt, "2026-01-01T00:00:03Z"},
		{"merged_at", out.MergedAt, "2026-01-01T00:00:04Z"},
		{"closed_at", out.ClosedAt, "2026-01-01T00:00:05Z"},
		{"prepared_at", out.PreparedAt, "2026-01-01T00:00:06Z"},
		{"latest_build_started_at", out.LatestBuildStartedAt, "2026-01-01T00:00:07Z"},
		{"latest_build_finished_at", out.LatestBuildFinishedAt, "2026-01-01T00:00:08Z"},
		{"first_deployed_to_production_at", out.FirstDeployedToProductionAt, "2026-01-01T00:00:09Z"},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			if !reflect.DeepEqual(c.got, c.want) {
				t.Errorf("%s = %#v, want %#v", c.name, c.got, c.want)
			}
		})
	}
}

// TestGet_HeadPipelineThatNeverRan_PublishesNoDuration verifies a merge
// request's head pipeline is published with the durations GitLab measured:
// none for a pipeline that has not run, where client-go's int64 used to make
// it one that ran for 0 seconds, and 0 for one GitLab measured at 0.
func TestGet_HeadPipelineThatNeverRan_PublishesNoDuration(t *testing.T) {
	for _, tc := range []struct {
		name, durations string
		want            any
	}{
		{"never ran", `"duration":null,"queued_duration":null`, nil},
		{"measured at zero", `"duration":0,"queued_duration":0`, float64(0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"id":1,"iid":1,"project_id":42,"head_pipeline":{"id":9,"status":"created",`+tc.durations+`}}`)
			}))
			out, err := Get(context.Background(), client, GetInput{ProjectID: "42", MRIID: 1})
			if err != nil {
				t.Fatalf("Get() error: %v", err)
			}
			data, err := json.Marshal(out.HeadPipeline)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var keys map[string]any
			if err = json.Unmarshal(data, &keys); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			for _, key := range []string{"duration", "queued_duration"} {
				if got, present := keys[key]; got != tc.want || present != (tc.want != nil) {
					t.Errorf("head_pipeline %s = %v (present %v), want %v", key, got, present, tc.want)
				}
			}
		})
	}
}

// modeledFilter is one filter of a merge request list as a caller writes it
// and as GitLab reads it: the input's name, the value the caller sends, the
// query key and the values the query carries under it.
type modeledFilter struct {
	param string
	value any
	key   string
	want  []string
}

// modeledFiltersOfEveryList are the filters client-go models on the list
// options of all four merge request lists at the v3.40.3 pin, which no input
// offered before: the merge user and merge time filters, the assignee usernames
// and the seven negated filters, all of which client-go models from v3.33.0.
// source_project_id stands beside them: client-go models it on the group
// list alone, and the other lists send it beside their options. Each carries
// a value of its own, so two filters written onto each other's option cannot
// pass.
var modeledFiltersOfEveryList = []modeledFilter{
	{"assignee_username", []any{"alice"}, "assignee_username[]", []string{"alice"}},
	{"merge_user_id", 7, "merge_user_id", []string{"7"}},
	{"merge_user_username", "mia", "merge_user_username", []string{"mia"}},
	{"merged_after", "2026-02-01T00:00:00Z", "merged_after", []string{"2026-02-01T00:00:00Z"}},
	{"merged_before", "2026-02-02T00:00:00Z", "merged_before", []string{"2026-02-02T00:00:00Z"}},
	{"not_assignee_id", 8, "not[assignee_id]", []string{"8"}},
	{"not_assignee_username", []any{"bob", "carol"}, "not[assignee_username][]", []string{"bob", "carol"}},
	{"not_author_id", 9, "not[author_id]", []string{"9"}},
	{"not_milestone", "v2", "not[milestone]", []string{"v2"}},
	{"not_my_reaction_emoji", "eyes", "not[my_reaction_emoji]", []string{"eyes"}},
	{"not_reviewer_id", 10, "not[reviewer_id]", []string{"10"}},
	{"not_reviewer_username", "rita", "not[reviewer_username]", []string{"rita"}},
	{"source_project_id", 11, "source_project_id", []string{"11"}},
}

// modeledDeploymentFilters are the deployment filters the global and group
// lists did not offer, which the project list already did.
var modeledDeploymentFilters = []modeledFilter{
	{"environment", "production", "environment", []string{"production"}},
	{"deployed_after", "2026-03-01T00:00:00Z", "deployed_after", []string{"2026-03-01T00:00:00Z"}},
	{"deployed_before", "2026-03-02T00:00:00Z", "deployed_before", []string{"2026-03-02T00:00:00Z"}},
}

// TestMergeRequestListings_FiltersClientGoModels_EachReachesOnlyItsOwnKey
// drives each filter the three lists gained at the v3.40.3 pin alone, through
// the parameters a tool call carries, and holds the query GitLab receives to
// that filter's key and value and nothing else. The project list gains in,
// which the other two already offered, and the global and group lists the
// deployment filters.
func TestMergeRequestListings_FiltersClientGoModels_EachReachesOnlyItsOwnKey(t *testing.T) {
	listings := []struct {
		name    string
		path    string
		call    func(context.Context, *gitlabclient.Client, map[string]any) error
		base    map[string]any
		filters []modeledFilter
	}{
		{
			name: "merge_request.list", path: pathMRs, call: listWithParams(List), base: map[string]any{"project_id": "42"},
			filters: slices.Concat(modeledFiltersOfEveryList, []modeledFilter{{"in", "title", "in", []string{"title"}}}),
		},
		{
			name: "merge_request.list_global", path: pathGlobalMRs, call: listWithParams(ListGlobal),
			filters: slices.Concat(modeledFiltersOfEveryList, modeledDeploymentFilters),
		},
		{
			name: "merge_request.list_group", path: pathGroupMRs, call: listWithParams(ListGroup), base: map[string]any{"group_id": "99"},
			filters: slices.Concat(modeledFiltersOfEveryList, modeledDeploymentFilters),
		},
	}
	for _, listing := range listings {
		for _, filter := range listing.filters {
			t.Run(listing.name+"/"+filter.param, func(t *testing.T) {
				var q url.Values
				client := testutil.NewTestClient(t, captureQueryHandler(t, http.MethodGet, listing.path, &q))
				params := maps.Clone(listing.base)
				if params == nil {
					params = map[string]any{}
				}
				params[filter.param] = filter.value
				if err := listing.call(t.Context(), client, params); err != nil {
					t.Fatalf("%s unexpected error: %v", listing.name, err)
				}
				if got := q[filter.key]; !slices.Equal(got, filter.want) {
					t.Errorf("query %s = %v, want %v (all=%v)", filter.key, got, filter.want, q)
				}
				if len(q) != 1 {
					t.Errorf("%s with %s alone sent query %v, want %s and nothing else", listing.name, filter.param, q, filter.key)
				}
			})
		}
	}
}

// TestMergeRequestListings_MergeTimeThatDoesNotParse_IsRefusedBeforeAnyRequest
// holds the two merge time bounds to the refusal the other time filters give
// a value that is not a timestamp: the field named, the value quoted, and no
// request sent.
func TestMergeRequestListings_MergeTimeThatDoesNotParse_IsRefusedBeforeAnyRequest(t *testing.T) {
	for _, field := range []string{"merged_after", "merged_before"} {
		t.Run(field, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			err := listWithParams(List)(t.Context(), client, map[string]any{"project_id": "42", field: "not-a-date"})
			if err == nil || !strings.Contains(err.Error(), field+" must be") || !strings.Contains(err.Error(), `"not-a-date"`) {
				t.Errorf("List() error = %v, want the %s refusal quoting the value", err, field)
			}
		})
	}
}

// TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest verifies
// that creating and updating a merge request refuse a description that
// carries a quick action the guard asks about, before any request, naming
// what the line does and how to proceed ([toolutil.ConfirmQuickActions]).
// GitLab runs such a line when it saves the description, so the edit would
// merge the merge request unasked, which merge_request.merge asks about.
func TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	text := "What this changes.\n/merge"
	writes := map[string]func() error{
		"create": func() error {
			_, err := Create(t.Context(), client, CreateInput{ProjectID: "42", SourceBranch: "feature", TargetBranch: "main", Title: "t", Description: text})
			return err
		},
		"update": func() error {
			_, err := Update(t.Context(), client, UpdateInput{ProjectID: "42", MRIID: 7, Description: &text})
			return err
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			err := write()
			if err == nil || !strings.Contains(err.Error(), "merges the merge request, at once or when its checks pass (`/merge`)") || !strings.Contains(err.Error(), "confirm=true") {
				t.Errorf("%s error = %v, want the refusal that asks about the quick action", name, err)
			}
		})
	}
}

// TestMergeRequest_EmbeddedUsers_ArePublishedWhole pins that the author,
// assignees, reviewers and merge user of a merge request, which GitLab renders
// with UserBasic and MergeRequestAuthor, carry the public_email and locked
// client-go's BasicUser does not model, on the get and the list alike.
func TestMergeRequest_EmbeddedUsers_ArePublishedWhole(t *testing.T) {
	mr := `{"id":1,"iid":1,"project_id":42,"author":` + testutil.EmbeddedUserJSON + `,"assignees":[` + testutil.EmbeddedUserJSON +
		`],"reviewers":[` + testutil.EmbeddedUserJSON + `],"merge_user":` + testutil.EmbeddedUserJSON + `}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/42/merge_requests/1":
			testutil.RespondJSON(w, http.StatusOK, mr)
		case "/api/v4/projects/42/merge_requests":
			testutil.RespondJSON(w, http.StatusOK, "["+mr+"]")
		default:
			http.NotFound(w, r)
		}
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "get", Users: 4, Bots: 1, Call: func() (any, error) { return Get(t.Context(), client, GetInput{ProjectID: "42", MRIID: 1}) }},
		{Name: "list", Users: 4, Bots: 1, Call: func() (any, error) { return List(t.Context(), client, ListInput{ProjectID: "42"}) }},
	})
}

// TestRequestsOfItsOwn_NotBuilt_AreReported verifies that each action whose
// request the package builds itself reports one that could not be built, and
// asks GitLab for nothing after it.
func TestRequestsOfItsOwn_NotBuilt_AreReported(t *testing.T) {
	for _, tt := range []struct {
		name, method, path string
		call               func(context.Context, *gitlabclient.Client) error
	}{
		{"blockees", http.MethodGet, blockeesPath, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListBlockees(ctx, c, BlockeesInput{ProjectID: "42", MRIID: 7})
			return err
		}},
		{"dependency", http.MethodGet, dependencyPath, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetDependency(ctx, c, GetDependencyInput{ProjectID: "42", MRIID: 7, BlockID: 5})
			return err
		}},
		{"CI configuration", http.MethodPost, "/api/v4/projects/42/create_ci_config", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateCIConfig(ctx, c, CreateCIConfigInput{ProjectID: "42"})
			return err
		}},
		{"code review analytics", http.MethodGet, "/api/v4/analytics/code_review", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CodeReviewAnalytics(ctx, c, CodeReviewAnalyticsInput{ProjectID: 42})
			return err
		}},
		{"merge ref", http.MethodGet, "/api/v4/projects/42/merge_requests/7/merge_ref", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := MergeRef(ctx, c, MergeRefInput{ProjectID: "42", MRIID: 7})
			return err
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			refused.AssertOnly(t, tt.call(t.Context(), client), tt.method, tt.path)
		})
	}
}

// TestReads_AnAnswerTheCaptureCannotHold_IsAnError verifies that a read whose
// answer client-go decodes and the package's own reading of it does not is
// refused, naming the key, rather than published without what that key says.
func TestReads_AnAnswerTheCaptureCannotHold_IsAnError(t *testing.T) {
	const blocked = `{"id":5,"blocking_merge_request":{"iid":7},"blocked_merge_request":"not a merge request"}`
	for _, tt := range []struct {
		name, answer, want string
		call               func(context.Context, *gitlabclient.Client) error
	}{
		{"blockees", `[` + blocked + `]`, "blocked_merge_request", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListBlockees(ctx, c, BlockeesInput{ProjectID: "42", MRIID: 7})
			return err
		}},
		{"dependency", blocked, "blocked_merge_request", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetDependency(ctx, c, GetDependencyInput{ProjectID: "42", MRIID: 7, BlockID: 5})
			return err
		}},
		{"legacy changes, the merge request", `{"iid":7,"title_html":5}`, "title_html", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := LegacyChanges(ctx, c, LegacyChangesInput{ProjectID: "42", MRIID: 7})
			return err
		}},
		{"legacy changes, the changes", `{"iid":7,"overflow":"some"}`, "overflow", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := LegacyChanges(ctx, c, LegacyChangesInput{ProjectID: "42", MRIID: 7})
			return err
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.answer)
			}))
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %s", err, tt.want)
			}
		})
	}
}

// TestMergeRequestIssues_EmbeddedUsers_ArePublishedWhole pins that the author
// and assignees of an issue a merge request closes or relates to, which
// GitLab renders with UserBasic, carry the public_email and locked
// client-go's IssueAuthor and IssueAssignee do not model.
func TestMergeRequestIssues_EmbeddedUsers_ArePublishedWhole(t *testing.T) {
	issues := `[{"id":1,"iid":1,"project_id":42,"author":` + testutil.EmbeddedUserJSON + `,"assignees":[` + testutil.EmbeddedUserJSON + `]}]`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/42/merge_requests/1/closes_issues", "/api/v4/projects/42/merge_requests/1/related_issues":
			testutil.RespondJSON(w, http.StatusOK, issues)
		default:
			http.NotFound(w, r)
		}
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "issues closed", Users: 2, Call: func() (any, error) {
			return IssuesClosed(t.Context(), client, IssuesClosedInput{ProjectID: "42", MRIID: 1})
		}},
		{Name: "related issues", Users: 2, Call: func() (any, error) {
			return RelatedIssues(t.Context(), client, RelatedIssuesInput{ProjectID: "42", MRIID: 1})
		}},
	})
}
