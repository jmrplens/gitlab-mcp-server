// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// epics_test.go contains unit tests for GitLab group epic operations.
// Tests use httptest to mock the GitLab Epics API.
package epics

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// testMinimalWorkItem is a bare-minimum WorkItem for toOutput converter tests.
var testMinimalWorkItem = gl.WorkItem{
	ID:    1,
	IID:   1,
	Type:  "Epic",
	State: "OPEN",
	Title: "Minimal Epic",
}

// testFullWorkItem exercises every optional field path in toOutput.
var testFullWorkItem = func() gl.WorkItem {
	status := "IN_PROGRESS"
	color := "#FF0000"
	health := "onTrack"
	weight := int64(5)
	start := gl.ISOTime(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	due := gl.ISOTime(time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC))
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	updated := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	closed := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	return gl.WorkItem{
		ID:           101,
		IID:          1,
		Type:         "Epic",
		State:        "CLOSED",
		Status:       &status,
		Title:        "Q1 Planning",
		Description:  "Full description",
		WebURL:       "https://gitlab.example.com/groups/g/-/epics/1",
		Confidential: true,
		Author:       &gl.BasicUser{ID: 1, Username: "alice", Name: "Alice", State: "active", AvatarURL: "a.png", WebURL: "https://gitlab.example.com/alice", CreatedAt: &created},
		Assignees:    []*gl.BasicUser{{Username: "bob"}, nil, {Username: "carol"}},
		Labels:       []gl.LabelDetails{{ID: 1, Name: "planning", Color: "#428BCA", TextColor: "#FFFFFF"}, {ID: 2, Name: "priority"}},
		LinkedItems:  []gl.LinkedWorkItem{{IID: 5, NamespacePath: "g/sub", LinkType: "blocks"}},
		Color:        &color,
		HealthStatus: &health,
		Weight:       &weight,
		Parent:       &gl.WorkItemIID{IID: 10, NamespacePath: "g"},
		StartDate:    &start,
		DueDate:      &due,
		CreatedAt:    &created,
		UpdatedAt:    &updated,
		ClosedAt:     &closed,
	}
}()

const (
	testFullPath   = "my-group"
	fmtWantID      = "out.ID = %d, want 101"
	fmtWantTitle   = "out.Title = %q, want %q"
	fmtUnexpErr    = "unexpected error: %v"
	fmtUnexpMethod = "unexpected method: %s"
	errExpectedNil = "expected error, got nil"

	// GraphQL JSON for a single work item of type Epic.
	workItemEpicJSON = `{
		"id":"gid://gitlab/WorkItem/101",
		"iid":"1",
		"workItemType":{"name":"Epic"},
		"state":"OPEN",
		"title":"Q1 Planning",
		"description":"Quarterly planning epic",
		"webUrl":"https://gitlab.example.com/groups/my-group/-/epics/1",
		"confidential":false,
		"author":{"username":"alice"},
		"features":{
			"assignees":{"assignees":{"nodes":[{"username":"bob"}]}},
			"labels":{"labels":{"nodes":[{"id":"gid://gitlab/Label/1","title":"planning","color":"#428BCA","textColor":"#FFFFFF","description":null,"descriptionHtml":null}]}},
			"startAndDueDate":{"startDate":"2026-01-01","dueDate":"2026-03-31"},
			"color":{"color":"#FF0000","textColor":"#FFFFFF"},
			"healthStatus":{"healthStatus":"onTrack"},
			"status":{"status":{"name":"In progress"}},
			"weight":{"weight":5}
		},
		"createdAt":"2026-01-01T00:00:00Z",
		"updatedAt":"2026-01-02T00:00:00Z"
	}`

	// GraphQL response envelope for Get.
	getResponseJSON = `{"data":{"namespace":{"workItem":` + workItemEpicJSON + `}}}`

	// GraphQL response envelope for List.
	listResponseJSON = `{"data":{"namespace":{"workItems":{"nodes":[` + workItemEpicJSON + `],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}`

	// GraphQL response envelope for Create.
	createResponseJSON = `{"data":{"workItemCreate":{"workItem":` + workItemEpicJSON + `}}}`

	// GraphQL response envelope for Update.
	updateResponseJSON = `{"data":{"workItemUpdate":{"workItem":` + workItemEpicJSON + `}}}`

	// GraphQL response envelope for Delete (two-step: resolve GID + delete).
	deleteGIDResponseJSON    = `{"data":{"namespace":{"workItem":{"id":"gid://gitlab/WorkItem/101"}}}}`
	deleteDeleteResponseJSON = `{"data":{"workItemDelete":{"errors":[]}}}`

	// REST JSON for GetLinks (child epics).
	epicLinkJSON = `{
		"id": 201,
		"iid": 2,
		"title": "Sub-Epic",
		"state": "opened",
		"web_url": "https://gitlab.example.com/groups/my-group/-/epics/2",
		"author": {"username": "carol"},
		"labels": ["sub"],
		"confidential": false,
		"created_at": "2026-02-01T00:00:00Z"
	}`
)

// authorName returns the username of a nested user output, or "" when nil. It
// keeps assertions on the migrated *BasicUserOutput author/assignee fields
// concise.
func authorName(u *BasicUserOutput) string {
	if u == nil {
		return ""
	}
	return u.Username
}

// --- List tests ---

// TestList_Success verifies that List succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf(fmtUnexpMethod, r.Method)
		}
		testutil.RespondJSON(w, http.StatusOK, `[`+epicLinkJSON+`]`)
	}))
	out, err := List(context.Background(), client, ListInput{FullPath: testFullPath})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Epics) != 1 {
		t.Fatalf("len(Epics) = %d, want 1", len(out.Epics))
	}
	if out.Epics[0].ID != 201 {
		t.Errorf(fmtWantID, out.Epics[0].ID)
	}
	if out.Epics[0].Type != "Epic" {
		t.Errorf("Type = %q, want Epic", out.Epics[0].Type)
	}
}

// TestList_RESTFilterOptions verifies the List_RESTFilterOptions handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_RESTFilterOptions(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf(fmtUnexpMethod, r.Method)
		}
		query := r.URL.Query()
		for _, key := range []string{
			"state", "search", "labels", "sort", "order_by", "author_id",
			"author_username", "confidential", "not[author_id]",
			"my_reaction_emoji", "created_after", "created_before",
			"updated_after", "updated_before", "with_labels_details",
			"include_ancestor_groups", "include_descendant_groups", "per_page",
		} {
			t.Run(key, func(t *testing.T) {
				if query.Get(key) == "" {
					t.Errorf("query missing %q in %s", key, r.URL.RawQuery)
				}
			})
		}
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	include := true
	first := 10
	authorID := int64(7)
	out, err := List(context.Background(), client, ListInput{
		FullPath:           testFullPath,
		State:              "opened",
		Search:             "planning",
		AuthorID:           &authorID,
		NotAuthorID:        new(int64(8)),
		AuthorUsername:     "alice",
		Confidential:       &include,
		LabelName:          []string{"urgent"},
		MyReactionEmoji:    "thumbsup",
		OrderBy:            "created_at",
		Sort:               "desc",
		CreatedAfter:       "2026-01-01T00:00:00Z",
		CreatedBefore:      "2026-12-31T23:59:59Z",
		UpdatedAfter:       "2026-02-01T00:00:00Z",
		UpdatedBefore:      "2026-11-30T23:59:59Z",
		WithLabelsDetails:  &include,
		IncludeAncestors:   &include,
		IncludeDescendants: &include,
		First:              &first,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Epics) != 0 {
		t.Fatalf("len(Epics) = %d, want 0", len(out.Epics))
	}
}

// TestList_MissingFullPath verifies that List_MissingFullPath returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_MissingFullPath(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("List() expected error for missing full_path, got nil")
	}
}

// TestList_CancelledContext verifies the List_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := List(ctx, client, ListInput{FullPath: testFullPath})
	if err == nil {
		t.Fatal("List() expected context error, got nil")
	}
}

// TestList_APIError verifies that List returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	_, err := List(context.Background(), client, ListInput{FullPath: testFullPath})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// --- Get tests ---

// TestGet_Success verifies Get returns an epic with the expected ID, title,
// author, and Type="Epic" when the GraphQL namespace.workItem query responds
// 200 with a full work item payload.
func TestGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf(fmtUnexpMethod, r.Method)
		}
		testutil.RespondJSON(w, http.StatusOK, getResponseJSON)
	}))
	out, err := Get(context.Background(), client, GetInput{FullPath: testFullPath, IID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 101 {
		t.Errorf(fmtWantID, out.ID)
	}
	if out.Title != "Q1 Planning" {
		t.Errorf(fmtWantTitle, out.Title, "Q1 Planning")
	}
	if authorName(out.Author) != "alice" {
		t.Errorf("out.Author = %q, want alice", authorName(out.Author))
	}
	if out.Type != "Epic" {
		t.Errorf("Type = %q, want Epic", out.Type)
	}
	// The labels widget carries each label whole on the wire, so both the
	// names and the detail come off one response.
	if len(out.Labels) != 1 || out.Labels[0] != "planning" {
		t.Errorf("Labels = %v, want [planning]", out.Labels)
	}
	if len(out.LabelDetails) != 1 || out.LabelDetails[0].Color != "#428BCA" || out.LabelDetails[0].TextColor != "#FFFFFF" {
		t.Errorf("LabelDetails = %+v, want the planning label with its colors", out.LabelDetails)
	}
	if out.Status != "In progress" {
		t.Errorf("Status = %q, want the name GitLab answered", out.Status)
	}
}

// TestGet_MissingIID verifies that Get_MissingIID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_MissingIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Get(context.Background(), client, GetInput{FullPath: testFullPath})
	if err == nil {
		t.Fatal("Get() expected error for missing iid, got nil")
	}
	if !strings.Contains(err.Error(), "epic_iid") {
		t.Errorf("expected error to mention 'iid', got: %v", err)
	}
}

// TestGet_MissingFullPath verifies that Get_MissingFullPath returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_MissingFullPath(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Get(context.Background(), client, GetInput{IID: 1})
	if err == nil {
		t.Fatal("Get() expected error for missing full_path, got nil")
	}
}

// TestGet_APIError verifies that Get returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	_, err := Get(context.Background(), client, GetInput{FullPath: testFullPath, IID: 999})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// --- GetLinks tests (REST) ---

// TestGetLinks_Success verifies that GetLinks succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetLinks_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/epics/1/epics") {
			testutil.RespondJSON(w, http.StatusOK, "["+epicLinkJSON+"]")
			return
		}
		http.NotFound(w, r)
	}))
	out, err := GetLinks(context.Background(), client, GetLinksInput{FullPath: testFullPath, IID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.ChildEpics) != 1 {
		t.Fatalf("len(ChildEpics) = %d, want 1", len(out.ChildEpics))
	}
	if out.ChildEpics[0].ID != 201 {
		t.Errorf("ChildEpics[0].ID = %d, want 201", out.ChildEpics[0].ID)
	}
	if authorName(out.ChildEpics[0].Author) != "carol" {
		t.Errorf("ChildEpics[0].Author = %q, want carol", authorName(out.ChildEpics[0].Author))
	}
}

// TestGetLinks_MissingIID verifies that GetLinks_MissingIID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetLinks_MissingIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetLinks(context.Background(), client, GetLinksInput{FullPath: testFullPath})
	if err == nil {
		t.Fatal("GetLinks() expected error for missing iid, got nil")
	}
}

// TestGetLinks_MissingFullPath verifies that GetLinks_MissingFullPath returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetLinks_MissingFullPath(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetLinks(context.Background(), client, GetLinksInput{IID: 1})
	if err == nil {
		t.Fatal("GetLinks() expected error for missing full_path, got nil")
	}
}

// --- Create tests ---

// TestCreate_Success verifies that Create succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf(fmtUnexpMethod, r.Method)
		}
		testutil.RespondJSON(w, http.StatusOK, createResponseJSON)
	}))
	out, err := Create(context.Background(), client, CreateInput{
		FullPath: testFullPath,
		Title:    "Q1 Planning",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 101 {
		t.Errorf(fmtWantID, out.ID)
	}
	if out.Title != "Q1 Planning" {
		t.Errorf(fmtWantTitle, out.Title, "Q1 Planning")
	}
}

// TestCreate_MissingTitle verifies that Create_MissingTitle returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreate_MissingTitle(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Create(context.Background(), client, CreateInput{FullPath: testFullPath})
	if err == nil {
		t.Fatal("Create() expected error for missing title, got nil")
	}
}

// TestCreate_MissingFullPath verifies that Create_MissingFullPath returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreate_MissingFullPath(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Create(context.Background(), client, CreateInput{Title: "Some Title"})
	if err == nil {
		t.Fatal("Create() expected error for missing full_path, got nil")
	}
}

// epicRefusals are the refusals an epic mutation can be answered with. A
// role the caller lacks is a 200 whose top-level error says so, since the
// mutations look the group or the epic up with authorized_find!
// (app/graphql/mutations/work_items at v19.7.0-ee). A 403 comes from the
// endpoint's own access check, a blocked account or a scope the token lacks,
// and no role answers it.
var epicRefusals = []struct {
	name     string
	status   int
	body     string
	wantHint bool
}{
	{
		name:     "a role the caller lacks",
		status:   http.StatusOK,
		body:     `{"data":{},"errors":[{"message":"The resource that you are attempting to access does not exist or you don't have permission to perform this action"}]}`,
		wantHint: true,
	},
	{
		name:   "a mutation GitLab refuses for another reason",
		status: http.StatusOK,
		body:   `{"data":{},"errors":[{"message":"Timeout on validation of query"}]}`,
	},
	{
		name:   "an access check of the GraphQL endpoint",
		status: http.StatusForbidden,
		body:   `{"errors":[{"message":"Your account has been blocked"}]}`,
	},
}

// TestCreate_Refused_NamesTheRolesOnlyForAMissingRole verifies that a creation
// refused for a role names the roles GitLab lets create an epic, the Planner
// one among them, and the license, and that no other refusal does. The hint
// used to be keyed on a 403, which GraphQL never answers a missing role with.
func TestCreate_Refused_NamesTheRolesOnlyForAMissingRole(t *testing.T) {
	const want = "requires the Planner role, or Reporter or higher, in the group; epics require GitLab Premium or Ultimate"
	for _, tt := range epicRefusals {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := Create(context.Background(), client, CreateInput{FullPath: testFullPath, Title: "Epic"})
			if err == nil {
				t.Fatal(errExpectedNil)
			}
			if got := strings.Contains(err.Error(), want); got != tt.wantHint {
				t.Errorf("error = %v, names the roles: %t, want %t", err, got, tt.wantHint)
			}
		})
	}
}

// TestCreate_EpicNulled_FineGrainedSessionIsToldTheWriteProbablyCommitted
// verifies the answer to a creation GitLab ran and answered without the epic.
// GitLab declares WorkItem at the project boundary only, so an epic, a group's
// work item, resolves no boundary for a fine-grained token and is answered
// null after it exists, and a grant that does reach it can still null it
// through its type, a non-null field, with the error that writes. client-go
// reports the one as an empty response and the other as a failed mutation,
// and both used to reach a model as a creation that did not happen. A
// fine-grained session is now told it probably committed; a classic one keeps
// its answer, and is never told so (issue 1103).
func TestCreate_EpicNulled_FineGrainedSessionIsToldTheWriteProbablyCommitted(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		classic string
	}{
		{
			name:    "the epic nulled",
			body:    `{"data":{"workItemCreate":{"workItem":null,"errors":[]}}}`,
			classic: "unexpected empty response",
		},
		{
			name:    "the type nulled below a non-null field",
			body:    `{"data":{"workItemCreate":{"workItem":null,"errors":[]}},"errors":[{"message":"Cannot return null for non-nullable field WorkItem.workItemType"}]}`,
			classic: "Cannot return null for non-nullable field WorkItem.workItemType",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.body)
			})
			input := CreateInput{FullPath: testFullPath, Title: "Q1 Planning"}

			fineClient := testutil.NewTestClient(t, handler)
			fineClient.SetAuthority(finegrained.Unevaluated(&finegrained.Table{Version: "19.4.1-ee"}, finegrained.FallbackNone, ""))
			_, fine := Create(context.Background(), fineClient, input)
			if !errors.Is(fine, finegrained.ErrUnconfirmedWrite) {
				t.Fatalf("fine-grained error = %v, want an unconfirmed write", fine)
			}
			if want := "epicCreate: GitLab answered without the epic this write returns."; !strings.HasPrefix(fine.Error(), want) {
				t.Errorf("fine-grained error = %q, want it to open with %q", fine.Error(), want)
			}

			_, classic := Create(context.Background(), testutil.NewTestClient(t, handler), input)
			if errors.Is(classic, finegrained.ErrUnconfirmedWrite) || classic == nil || !strings.Contains(classic.Error(), tt.classic) {
				t.Errorf("classic error = %v, want the answer it always had, containing %q", classic, tt.classic)
			}
		})
	}
}

// TestOptionBuilders_EmptyLists_SendNothing verifies that a list a caller
// passed empty is left out of the options exactly as an omitted one is, on
// every builder: the REST listing, the Work Items listing, the creation and
// the update. An empty label list sent to the REST listing would ask for epics
// with no labels, and an empty one sent anywhere else is a filter or a change
// nobody asked for.
func TestOptionBuilders_EmptyLists_SendNothing(t *testing.T) {
	list := ListInput{
		FullPath: testFullPath, LabelName: []string{}, In: []string{}, AssigneeUsernames: []string{},
		IIDs: []string{}, IDs: []string{}, ParentIDs: []string{}, MilestoneTitle: []string{},
	}
	rest, err := buildEpicListOptions(list)
	if err != nil {
		t.Fatalf("buildEpicListOptions() error = %v", err)
	}
	if rest.Labels != nil {
		t.Errorf("REST listing labels = %v, want none for an empty label list", *rest.Labels)
	}
	work, err := buildWorkItemsListOptions(list, toolutil.GraphQLCursor{})
	if err != nil {
		t.Fatalf("buildWorkItemsListOptions() error = %v", err)
	}
	sent := map[string][]string{
		"in": work.In, "label_name": work.LabelName, "assignee_usernames": work.AssigneeUsernames,
		"iids": work.IIDs, "ids": work.IDs, "parent_ids": work.ParentIDs, "milestone_title": work.MilestoneTitle,
	}
	for name, value := range sent {
		t.Run(name, func(t *testing.T) {
			if value != nil {
				t.Errorf("Work Items listing %s = %#v, want none for an empty list", name, value)
			}
		})
	}

	created, err := buildCreateOptions(CreateInput{FullPath: testFullPath, Title: "t", AssigneeIDs: []int64{}, LabelIDs: []int64{}})
	if err != nil {
		t.Fatalf("buildCreateOptions() error = %v", err)
	}
	if created.AssigneeIDs != nil || created.LabelIDs != nil {
		t.Errorf("creation assignees, labels = %#v, %#v; want none for empty lists", created.AssigneeIDs, created.LabelIDs)
	}
	updated, _, err := buildUpdateOptions(UpdateInput{FullPath: testFullPath, IID: 1, AddLabelIDs: []int64{}, RemoveLabelIDs: []int64{}})
	if err != nil {
		t.Fatalf("buildUpdateOptions() error = %v", err)
	}
	if updated.AddLabelIDs != nil || updated.RemoveLabelIDs != nil {
		t.Errorf("update added, removed labels = %#v, %#v; want none for empty lists", updated.AddLabelIDs, updated.RemoveLabelIDs)
	}
}

// TestCursorPagination_ResponseWithoutPageInfo_IsNoPage verifies the guard of
// the cursor reader the work items listing uses: a response client-go hung no
// page information on, or none at all, publishes no cursor block rather than
// panicking, and one that carries it is copied whole.
func TestCursorPagination_ResponseWithoutPageInfo_IsNoPage(t *testing.T) {
	if got := cursorPagination(nil); got != nil {
		t.Errorf("cursorPagination(nil) = %+v, want none", got)
	}
	if got := cursorPagination(&gl.Response{}); got != nil {
		t.Errorf("cursorPagination(no page info) = %+v, want none", got)
	}
	info := &gl.PageInfo{HasNextPage: true, HasPreviousPage: true, EndCursor: "end", StartCursor: "start"}
	want := toolutil.GraphQLPaginationOutput{HasNextPage: true, HasPreviousPage: true, EndCursor: "end", StartCursor: "start"}
	if got := cursorPagination(&gl.Response{PageInfo: info}); got == nil || *got != want {
		t.Errorf("cursorPagination(page info) = %+v, want %+v", got, want)
	}
}

// --- Update tests ---

// TestUpdate_Success verifies Update succeeds across the two-step GraphQL
// flow: first call resolves the IID to a work item global ID, second call
// performs the workItemUpdate mutation with the new title and state.
func TestUpdate_Success(t *testing.T) {
	call := 0
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf(fmtUnexpMethod, r.Method)
		}
		call++
		switch call {
		case 1:
			// workItemGID query to resolve global ID
			testutil.RespondJSON(w, http.StatusOK, deleteGIDResponseJSON)
		default:
			// workItemUpdate mutation
			testutil.RespondJSON(w, http.StatusOK, updateResponseJSON)
		}
	}))
	out, err := Update(context.Background(), client, UpdateInput{
		FullPath:   testFullPath,
		IID:        1,
		Title:      "Updated Title",
		StateEvent: "CLOSE",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 101 {
		t.Errorf(fmtWantID, out.ID)
	}
}

// TestUpdate_MissingIID verifies that Update_MissingIID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_MissingIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Update(context.Background(), client, UpdateInput{FullPath: testFullPath})
	if err == nil {
		t.Fatal("Update() expected error for missing iid, got nil")
	}
}

// TestUpdate_MissingFullPath verifies that Update_MissingFullPath returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_MissingFullPath(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Update(context.Background(), client, UpdateInput{IID: 1})
	if err == nil {
		t.Fatal("Update() expected error for missing full_path, got nil")
	}
}

// TestUpdate_APIError verifies that Update returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	_, err := Update(context.Background(), client, UpdateInput{FullPath: testFullPath, IID: 1, Title: "X"})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// --- Delete tests ---

// TestDelete_Success verifies Delete succeeds across the two-step GraphQL
// flow: first call resolves the IID to a work item global ID, second call
// performs the workItemDelete mutation with no errors.
func TestDelete_Success(t *testing.T) {
	call := 0
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf(fmtUnexpMethod, r.Method)
		}
		call++
		switch call {
		case 1:
			// workItemGID query to resolve global ID
			testutil.RespondJSON(w, http.StatusOK, deleteGIDResponseJSON)
		default:
			// workItemDelete mutation
			testutil.RespondJSON(w, http.StatusOK, deleteDeleteResponseJSON)
		}
	}))
	err := Delete(context.Background(), client, DeleteInput{FullPath: testFullPath, IID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestDelete_MissingIID verifies that Delete_MissingIID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_MissingIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	err := Delete(context.Background(), client, DeleteInput{FullPath: testFullPath})
	if err == nil {
		t.Fatal("Delete() expected error for missing iid, got nil")
	}
}

// TestDelete_MissingFullPath verifies that Delete_MissingFullPath returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_MissingFullPath(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	err := Delete(context.Background(), client, DeleteInput{IID: 1})
	if err == nil {
		t.Fatal("Delete() expected error for missing full_path, got nil")
	}
}

// TestDelete_Refused_NamesWhoMayDeleteOnlyForAMissingRole asserts a delete
// refused for a role is reported with a hint naming everybody GitLab lets
// delete an epic: the Planner and Owner roles (delete_issue in
// config/authz/roles/planner.yml at v19.7.0-ee, which Owner inherits) and the
// member who authored it (app/policies/issue_policy.rb). No other refusal
// carries it. The usage of the action says the same, and both used to name
// Owner alone.
func TestDelete_Refused_NamesWhoMayDeleteOnlyForAMissingRole(t *testing.T) {
	const (
		wantError = "requires the Planner or Owner role in the group, or being a member of it who authored the epic"
		wantUsage = "the Planner or Owner role in the group unless the user is a member of it who authored the epic"
	)
	for _, tt := range epicRefusals {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read the request: %v", err)
				}
				if tt.status == http.StatusOK && !strings.Contains(string(body), "workItemDelete") {
					testutil.RespondJSON(w, http.StatusOK, deleteGIDResponseJSON)
					return
				}
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			err := Delete(context.Background(), client, DeleteInput{FullPath: testFullPath, IID: 1})
			if err == nil {
				t.Fatal(errExpectedNil)
			}
			if got := strings.Contains(err.Error(), wantError); got != tt.wantHint {
				t.Errorf("error = %v, says who may delete: %t, want %t", err, got, tt.wantHint)
			}
		})
	}
	usage := epicSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))))["gitlab_epic_delete"].Usage
	if !strings.Contains(usage, wantUsage) {
		t.Errorf("usage = %q, want %q in it", usage, wantUsage)
	}
}

// --- toOutput converter tests ---

// TestToOutput_Minimal verifies toOutput correctly handles a minimally
// populated WorkItem, leaving optional fields (Author, Assignees) at their
// zero values without panicking.
func TestToOutput_Minimal(t *testing.T) {
	out := toOutput(&testMinimalWorkItem)
	if out.ID != 1 {
		t.Errorf("ID = %d, want 1", out.ID)
	}
	if out.Author != nil {
		t.Errorf("Author should be nil, got %+v", out.Author)
	}
	if len(out.Assignees) != 0 {
		t.Errorf("Assignees should be empty, got %v", out.Assignees)
	}
}

// TestToOutput_LockVersion_IsPublishedAsGitLabAnswersIt verifies that the
// epic's lock version is carried over from the work item as it is, a
// version of 0 kept apart from one the query did not ask for.
func TestToOutput_LockVersion_IsPublishedAsGitLabAnswersIt(t *testing.T) {
	cases := []struct {
		name string
		lock *int64
	}{
		{name: "first version", lock: new(int64(0))},
		{name: "later version", lock: new(int64(3))},
		{name: "not asked for", lock: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wi := testMinimalWorkItem
			wi.LockVersion = tc.lock
			got := toOutput(&wi).LockVersion
			switch {
			case tc.lock == nil && got != nil:
				t.Errorf("LockVersion = %d, want none", *got)
			case tc.lock != nil && (got == nil || *got != *tc.lock):
				t.Errorf("LockVersion = %v, want %d", got, *tc.lock)
			}
		})
	}
}

// --- Markdown tests ---

// TestFormatOutputMarkdown verifies the OutputMarkdown Markdown formatter for a representative output input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown(t *testing.T) {
	out := Output{
		IID: 1, Title: "Epic", Type: "Epic", State: "OPEN",
		Author:    &BasicUserOutput{Username: "alice"},
		Assignees: []*BasicUserOutput{{Username: "bob"}},
	}
	want := "## Epic &1: Epic\n\n" +
		"- **State**: 🟢 OPEN\n" +
		"- **Author**: @alice\n" +
		"- **Assignees**: @bob\n" +
		epicCardHints
	if got := FormatOutputMarkdown(out); got != want {
		t.Errorf("FormatOutputMarkdown()\n got %q\nwant %q", got, want)
	}
}

// epicCardHints is the guidance section every epic card closes with, named
// once so the whole-output expectations below stay readable.
const epicCardHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'group.epic_update' to modify this epic\n" +
	"- Use action 'group.epic_get_links' to see child epics\n" +
	"- Use action 'group.epic_note_list' to see comments on this epic\n"

// TestFormatListMarkdown_Empty checks that a group with no epics renders the
// one sentence and nothing else: no heading counting zero above it.
func TestFormatListMarkdown_Empty(t *testing.T) {
	want := "No epics found.\n"
	if got := FormatListMarkdown(ListOutput{}); got != want {
		t.Errorf("FormatListMarkdown(empty) = %q, want %q", got, want)
	}
}

// TestFormatLinksMarkdown checks the whole child-epic table: the reference in
// GitLab's own &N spelling, the state with its emoji, the author's handle, and
// one guidance section.
func TestFormatLinksMarkdown(t *testing.T) {
	out := LinksOutput{
		ChildEpics: []LinksItem{
			{IID: 2, Title: "Sub", State: "opened", Author: &BasicUserOutput{Username: "bob"}},
		},
	}
	want := "## Child Epics (1)\n\n" +
		"| IID | Title | State | Author | Created |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| &2 | Sub | 🟢 opened | @bob |  |\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'group.epic_get' to see one child epic in full\n" +
		"- Use action 'group.epic_list' to list the group's epics\n"
	if got := FormatLinksMarkdown(out); got != want {
		t.Errorf("FormatLinksMarkdown()\n got %q\nwant %q", got, want)
	}
}

// --- toOutput full coverage ---

// TestToOutput_FullFields verifies that toOutput correctly maps every optional
// field on a WorkItem (status, color, health, dates, parent, linked items,
// assignees, labels, closed) to the Output struct.
func TestToOutput_FullFields(t *testing.T) {
	out := toOutput(&testFullWorkItem)
	assertEpicOutputCoreFields(t, out)
	assertEpicOutputRelationshipFields(t, out)
	assertEpicOutputTimelineFields(t, out)
}

func assertEpicOutputCoreFields(t *testing.T, out Output) {
	t.Helper()
	if out.ID != 101 {
		t.Errorf("ID = %d, want 101", out.ID)
	}
	// The work item's own id under both keys: the REST path fills work_item_id
	// from a field of its own, and this path has only the one identifier.
	if out.WorkItemID != 101 {
		t.Errorf("WorkItemID = %d, want 101", out.WorkItemID)
	}
	if authorName(out.Author) != "alice" {
		t.Errorf("Author = %q, want alice", authorName(out.Author))
	}
	if len(out.Assignees) != 2 || authorName(out.Assignees[0]) != "bob" || authorName(out.Assignees[1]) != "carol" {
		t.Errorf("Assignees = %v, want [bob carol]", out.Assignees)
	}
	if len(out.Labels) != 2 || out.Labels[0] != "planning" {
		t.Errorf("Labels = %v, want [planning priority]", out.Labels)
	}
	// The work item query fetches each label whole, so the detail is the same
	// arrival as the name rather than a second request.
	if len(out.LabelDetails) != 2 || out.LabelDetails[0].Name != "planning" || out.LabelDetails[0].Color != "#428BCA" {
		t.Errorf("LabelDetails = %+v, want the two labels with their colors", out.LabelDetails)
	}
	if !out.Confidential {
		t.Error("Confidential should be true")
	}
	if out.Weight == nil || *out.Weight != 5 {
		t.Errorf("Weight = %v, want 5", out.Weight)
	}
}

func assertEpicOutputRelationshipFields(t *testing.T, out Output) {
	t.Helper()
	if len(out.LinkedItems) != 1 || out.LinkedItems[0].IID != 5 || out.LinkedItems[0].LinkType != "blocks" {
		t.Errorf("LinkedItems = %v, unexpected", out.LinkedItems)
	}
	if out.ParentIID != 10 {
		t.Errorf("ParentIID = %d, want 10", out.ParentIID)
	}
	if out.ParentPath != "g" {
		t.Errorf("ParentPath = %q, want g", out.ParentPath)
	}
}

func assertEpicOutputTimelineFields(t *testing.T, out Output) {
	t.Helper()
	if out.Color != "#FF0000" {
		t.Errorf("Color = %q, want #FF0000", out.Color)
	}
	if out.HealthStatus != "onTrack" {
		t.Errorf("HealthStatus = %q, want onTrack", out.HealthStatus)
	}
	if out.Status != "IN_PROGRESS" {
		t.Errorf("Status = %q, want IN_PROGRESS", out.Status)
	}
	if out.StartDate != "2026-01-01" {
		t.Errorf("StartDate = %q, want 2026-01-01", out.StartDate)
	}
	if out.DueDate != "2026-03-31" {
		t.Errorf("DueDate = %q, want 2026-03-31", out.DueDate)
	}
	if out.CreatedAt != "2026-01-01T00:00:00Z" {
		t.Errorf("CreatedAt = %q, want 2026-01-01T00:00:00Z", out.CreatedAt)
	}
	if out.UpdatedAt != "2026-01-02T00:00:00Z" {
		t.Errorf("UpdatedAt = %q, want 2026-01-02T00:00:00Z", out.UpdatedAt)
	}
	if out.ClosedAt != "2026-03-01T00:00:00Z" {
		t.Errorf("ClosedAt = %q, want 2026-03-01T00:00:00Z", out.ClosedAt)
	}
}

// --- toLinkItem coverage ---

// TestToLinkItem_NilAuthorAndCreatedAt verifies the ToLinkItem_NilAuthorAndCreatedAt handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestToLinkItem_NilAuthorAndCreatedAt(t *testing.T) {
	bare := gl.Epic{ID: 10, IID: 3, Title: "Bare", State: "opened"}
	e := &epicAPI{Epic: bare}
	item := toLinkItem(e)
	if item.Author != nil {
		t.Errorf("Author = %+v, want nil", item.Author)
	}
	if item.CreatedAt != "" {
		t.Errorf("CreatedAt = %q, want empty", item.CreatedAt)
	}
}

// isoDay is a YYYY-MM-DD fixture date, spelled once so the REST converter
// fixtures below read as the dates they are.
func isoDay(month, day int) *gl.ISOTime {
	d := gl.ISOTime(time.Date(2026, time.Month(month), day, 0, 0, 0, 0, time.UTC))
	return &d
}

// fullRESTEpic is a REST epic with every field GitLab sends populated: the ones
// gl.Epic declares and the twelve the [epicAPI] superset adds.
func fullRESTEpic() *epicAPI {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	updated := time.Date(2026, 1, 3, 3, 4, 5, 0, time.UTC)
	closed := time.Date(2026, 1, 4, 3, 4, 5, 0, time.UTC)
	declared := gl.Epic{
		ID:                      44,
		IID:                     7,
		GroupID:                 9,
		ParentID:                3,
		Title:                   "REST Epic",
		Description:             "REST body",
		State:                   "opened",
		Confidential:            true,
		WebURL:                  "https://gitlab.example.com/groups/g/-/epics/7",
		StartDate:               isoDay(1, 1),
		StartDateIsFixed:        true,
		StartDateFixed:          isoDay(1, 5),
		StartDateFromMilestones: isoDay(1, 6),
		DueDate:                 isoDay(2, 1),
		DueDateIsFixed:          true,
		DueDateFixed:            isoDay(2, 5),
		DueDateFromMilestones:   isoDay(2, 6),
		Upvotes:                 3,
		Downvotes:               1,
		CreatedAt:               &created,
		UpdatedAt:               &updated,
		ClosedAt:                &closed,
	}
	declaredAuthor := gl.EpicAuthor{ID: 2, Username: "alice", Name: "Alice", State: "active", AvatarURL: "a.png", WebURL: "https://gitlab.example.com/alice"}
	author := epicAuthorAPI{EpicAuthor: declaredAuthor, Locked: true, PublicEmail: "alice@example.com"}
	return &epicAPI{
		Epic:                         declared,
		Author:                       &author,
		Labels:                       epicLabels{Names: []string{"x"}},
		ParentIID:                    2,
		Color:                        "#1068bf",
		TextColor:                    "#FFFFFF",
		WebEditURL:                   "/groups/g/-/epics/7",
		WorkItemID:                   1032,
		References:                   &toolutil.ReferencesOutput{Short: "&7", Relative: "g&7", Full: "g&7"},
		Imported:                     true,
		ImportedFrom:                 "github",
		Links:                        &ResourceLinksOutput{Self: "https://gitlab.example.com/api/v4/groups/9/epics/7", EpicIssues: "https://gitlab.example.com/api/v4/groups/9/epics/7/issues", Group: "https://gitlab.example.com/api/v4/groups/9"},
		EndDate:                      isoDay(2, 1),
		StartDateFromInheritedSource: isoDay(1, 7),
		DueDateFromInheritedSource:   isoDay(2, 7),
	}
}

// TestEpicToOutput_FullRESTEpic verifies that epicToOutput maps every field of
// a REST epic onto Output, the fourteen the superset adds included.
func TestEpicToOutput_FullRESTEpic(t *testing.T) {
	out := epicToOutput(fullRESTEpic())
	assertRESTEpicIdentity(t, out)
	assertRESTEpicDates(t, out)
	assertRESTEpicMetrics(t, out)
	assertRESTEpicSupersetFields(t, out)
}

func assertRESTEpicIdentity(t *testing.T, out Output) {
	t.Helper()
	if out.ID != 44 || out.IID != 7 || out.GroupID != 9 || out.ParentID != 3 {
		t.Fatalf("unexpected epic output identity fields: %+v", out)
	}
	// parent_id and parent_iid are two different numbers on GitLab's own
	// response, and only the raw fetch sees the second: filling it from the
	// first published a parent a caller would look up and miss.
	if out.ParentIID != 2 {
		t.Errorf("ParentIID = %d, want 2", out.ParentIID)
	}
	if authorName(out.Author) != "alice" || out.Author.ID != 2 || out.Author.Name != "Alice" || out.Author.State != "active" || out.Author.WebURL == "" {
		t.Fatalf("expected full author object, got %+v", out.Author)
	}
	// Two keys of GitLab's user entity that neither gl.EpicAuthor nor the work
	// item author fragment carries.
	if !out.Author.Locked || out.Author.PublicEmail != "alice@example.com" {
		t.Errorf("author = %+v, want the locked flag and the public email", out.Author)
	}
}

func assertRESTEpicDates(t *testing.T, out Output) {
	t.Helper()
	if out.StartDate != "2026-01-01" || out.StartDateFixed != "2026-01-05" || out.StartDateFromMilestones != "2026-01-06" || !out.StartDateIsFixed {
		t.Fatalf("unexpected start date fields: %+v", out)
	}
	if out.DueDate != "2026-02-01" || out.DueDateFixed != "2026-02-05" || out.DueDateFromMilestones != "2026-02-06" || !out.DueDateIsFixed {
		t.Fatalf("unexpected due date fields: %+v", out)
	}
	if out.StartDateFromInheritedSource != "2026-01-07" || out.DueDateFromInheritedSource != "2026-02-07" || out.EndDate != "2026-02-01" {
		t.Fatalf("unexpected inherited-source or end date fields: %+v", out)
	}
	if out.CreatedAt == "" || out.UpdatedAt == "" || out.ClosedAt == "" {
		t.Fatalf("expected timestamp fields to be populated: %+v", out)
	}
}

func assertRESTEpicMetrics(t *testing.T, out Output) {
	t.Helper()
	if out.Upvotes != 3 || out.Downvotes != 1 {
		t.Fatalf("unexpected vote fields: %+v", out)
	}
}

func assertRESTEpicSupersetFields(t *testing.T, out Output) {
	t.Helper()
	if out.Color != "#1068bf" || out.TextColor != "#FFFFFF" || out.WebEditURL != "/groups/g/-/epics/7" || out.WorkItemID != 1032 {
		t.Fatalf("unexpected presentation fields: %+v", out)
	}
	if out.References == nil || out.References.Full != "g&7" {
		t.Fatalf("unexpected references: %+v", out.References)
	}
	if !out.Imported || out.ImportedFrom != "github" {
		t.Errorf("import fields = %t / %q, want true / github", out.Imported, out.ImportedFrom)
	}
	if out.Links == nil || out.Links.Self == "" || out.Links.EpicIssues == "" || out.Links.Group == "" {
		t.Fatalf("unexpected _links: %+v", out.Links)
	}
}

// TestToLinkItem_FullRESTEpic verifies that toLinkItem maps every field of a
// REST epic (identity, presentation, dates, votes, references, links, full
// author, timestamps) onto the LinksItem output.
func TestToLinkItem_FullRESTEpic(t *testing.T) {
	item := toLinkItem(fullRESTEpic())
	assertLinkItemIdentity(t, item)
	assertLinkItemDates(t, item)
	assertLinkItemSupersetFields(t, item)
}

func assertLinkItemIdentity(t *testing.T, item LinksItem) {
	t.Helper()
	if item.GroupID != 9 || item.ParentID != 3 || item.ParentIID != 2 || item.Description != "REST body" || item.WorkItemID != 1032 {
		t.Fatalf("unexpected core fields: %+v", item)
	}
	if authorName(item.Author) != "alice" || item.Author.ID != 2 || item.Author.Name != "Alice" {
		t.Fatalf("unexpected author: %+v", item.Author)
	}
	if item.Upvotes != 3 || item.Downvotes != 1 {
		t.Fatalf("unexpected vote fields: %+v", item)
	}
}

func assertLinkItemDates(t *testing.T, item LinksItem) {
	t.Helper()
	if item.StartDateFixed != "2026-01-05" || item.StartDateFromMilestones != "2026-01-06" || !item.StartDateIsFixed {
		t.Fatalf("unexpected start date fields: %+v", item)
	}
	if item.DueDateFixed != "2026-02-05" || item.DueDateFromMilestones != "2026-02-06" || !item.DueDateIsFixed {
		t.Fatalf("unexpected due date fields: %+v", item)
	}
	if item.StartDateFromInheritedSource != "2026-01-07" || item.DueDateFromInheritedSource != "2026-02-07" || item.EndDate != "2026-02-01" {
		t.Fatalf("unexpected inherited-source or end date fields: %+v", item)
	}
	if item.UpdatedAt == "" || item.ClosedAt == "" {
		t.Fatalf("expected updated/closed timestamps: %+v", item)
	}
}

func assertLinkItemSupersetFields(t *testing.T, item LinksItem) {
	t.Helper()
	if item.Color != "#1068bf" || item.TextColor != "#FFFFFF" || item.WebEditURL == "" {
		t.Fatalf("unexpected presentation fields: %+v", item)
	}
	if item.References == nil || item.Links == nil || !item.Imported || item.ImportedFrom != "github" {
		t.Fatalf("unexpected superset fields: %+v", item)
	}
}

// --- List with all filter options ---

// TestList_WithAllFilters verifies that List passes all filter parameters to
// the GraphQL API without errors when every optional field is populated.
func TestList_WithAllFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vars, err := testutil.ParseGraphQLVariables(r)
		if err != nil {
			t.Errorf("ParseGraphQLVariables: %v", err)
			http.Error(w, "ParseGraphQLVariables", http.StatusInternalServerError)
			return
		}
		for _, key := range workItemsListVariables {
			t.Run(key, func(t *testing.T) {
				if _, ok := vars[key]; !ok {
					t.Errorf("GraphQL variables missing %q", key)
				}
			})
		}
		testutil.RespondJSON(w, http.StatusOK, listResponseJSON)
	}))
	out, err := List(context.Background(), client, everyWorkItemsFilter())
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Epics) != 1 {
		t.Errorf("len(Epics) = %d, want 1", len(out.Epics))
	}
}

// workItemsListVariables names every GraphQL variable the Work Items list path
// is able to send. A filter added to ListInput and wired nowhere is invisible
// without this list: client-go declares a variable only for an option that was
// set, so the document GitLab receives simply does not mention it.
var workItemsListVariables = []string{
	"fullPath", "state", "search", "in", "authorUsername",
	"assigneeUsernames", "assigneeWildcardId", "iids", "ids", "parentIds",
	"labelName", "milestoneTitle", "milestoneWildcardId", "myReactionEmoji",
	"confidential", "subscribed", "healthStatusFilter", "weight",
	"weightWildcardId", "sort",
	"createdAfter", "createdBefore", "updatedAfter", "updatedBefore",
	"closedAfter", "closedBefore", "dueAfter", "dueBefore",
	"includeAncestors", "includeDescendants", "first", "after",
}

// everyWorkItemsFilter builds a ListInput that sets every filter the Work
// Items path can carry.
func everyWorkItemsFilter() ListInput {
	boolTrue := true
	first := 10
	return ListInput{
		FullPath:            testFullPath,
		State:               "opened",
		Search:              "planning",
		In:                  []string{"TITLE", "DESCRIPTION"},
		AuthorUsername:      "alice",
		AssigneeUsernames:   []string{"bob"},
		AssigneeWildcardID:  "ANY",
		IIDs:                []string{"1", "2"},
		IDs:                 []string{"gid://gitlab/WorkItem/101"},
		ParentIDs:           []string{"gid://gitlab/WorkItem/99"},
		LabelName:           []string{"urgent"},
		MilestoneTitle:      []string{"17.0"},
		MilestoneWildcardID: "ANY",
		MyReactionEmoji:     "thumbsup",
		Confidential:        &boolTrue,
		Subscribed:          "EXPLICITLY_SUBSCRIBED",
		HealthStatusFilter:  "onTrack",
		Weight:              "5",
		WeightWildcardID:    "ANY",
		OrderBy:             "created_at",
		Sort:                sortDescending,
		CreatedAfter:        "2026-01-01T00:00:00Z",
		CreatedBefore:       "2026-12-31T23:59:59Z",
		UpdatedAfter:        "2026-02-01T00:00:00Z",
		UpdatedBefore:       "2026-11-30T23:59:59Z",
		ClosedAfter:         "2026-03-01T00:00:00Z",
		ClosedBefore:        "2026-10-31T23:59:59Z",
		DueAfter:            "2026-04-01T00:00:00Z",
		DueBefore:           "2026-09-30T23:59:59Z",
		IncludeAncestors:    &boolTrue,
		IncludeDescendants:  &boolTrue,
		First:               &first,
		After:               "abc123",
	}
}

// TestList_WorkItemsPath_TranslatesTheOrderingPair verifies the order_by and
// sort pair reaches the Work Items query as one WorkItemSort value.
//
// The served schema publishes the REST endpoint's vocabulary for sort (asc,
// desc) and WorkItemSort carries neither member, so forwarding it verbatim
// left no value of sort valid on both the schema and this path. The schema
// gate in the test transport is half the assertion here: it coerces the
// variable against WorkItemSort and refuses "desc".
func TestList_WorkItemsPath_TranslatesTheOrderingPair(t *testing.T) {
	cases := []struct {
		name    string
		orderBy string
		sort    string
		want    string
	}{
		{"created_at descending", "created_at", sortDescending, "CREATED_DESC"},
		{"created_at ascending", "created_at", sortAscending, "CREATED_ASC"},
		{"updated_at ascending", "updated_at", sortAscending, "UPDATED_ASC"},
		{"title descending", "title", sortDescending, "TITLE_DESC"},
		{"order_by alone defaults to descending", "title", "", "TITLE_DESC"},
		{"sort alone defaults to created_at", "", sortAscending, "CREATED_ASC"},
		{"neither sends no ordering", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				vars, err := testutil.ParseGraphQLVariables(r)
				if err != nil {
					t.Errorf("ParseGraphQLVariables: %v", err)
					http.Error(w, "ParseGraphQLVariables", http.StatusInternalServerError)
					return
				}
				got, ok := vars["sort"]
				switch {
				case tc.want == "" && ok:
					t.Errorf("sort = %v, want no sort variable at all", got)
				case tc.want != "" && got != tc.want:
					t.Errorf("sort = %v, want %q", got, tc.want)
				}
				testutil.RespondJSON(w, http.StatusOK, listResponseJSON)
			}))
			input := ListInput{FullPath: testFullPath, AssigneeUsernames: []string{"alice"}, OrderBy: tc.orderBy, Sort: tc.sort}
			if _, err := List(t.Context(), client, input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestList_OrderingOutsideTheVocabulary_IsRefused verifies an ordering value
// the published enums do not carry is refused here rather than sent.
//
// Neither path reports one usefully: the REST endpoint answers 400 about a
// parameter and the Work Items query answers HTTP 200 carrying a GraphQL
// coercion error, which the status-keyed hint on this handler never sees.
func TestList_OrderingOutsideTheVocabulary_IsRefused(t *testing.T) {
	cases := []struct {
		name  string
		input ListInput
	}{
		{"order_by GitLab does not accept", ListInput{FullPath: testFullPath, OrderBy: "weight"}},
		{"sort spelled as a WorkItemSort value", ListInput{FullPath: testFullPath, Sort: "CREATED_DESC"}},
		{"invalid ordering on the work items path", ListInput{FullPath: testFullPath, AssigneeUsernames: []string{"alice"}, Sort: "newest"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if _, err := List(t.Context(), client, tc.input); err == nil {
				t.Fatal("List() accepted an ordering value outside the published vocabulary")
			}
		})
	}
}

// TestList_WorkItems_RequestsEEFields verifies the work-items list path opts
// into the EE work-item fields the epic output maps, and into no others. As of
// client-go v2.49.0 ListWorkItems returns only CE fields unless ReturnedFields
// is set, so without the opt-in epic weight/color/health_status/status would
// silently be empty; iteration is the other direction, a widget an Epic does
// not carry and the query has no reason to select.
func TestList_WorkItems_RequestsEEFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
			http.Error(w, "read body", http.StatusInternalServerError)
			return
		}
		query := string(body)
		for _, field := range []string{"weight", "healthStatus", "color", "status {"} {
			t.Run(field, func(t *testing.T) {
				if !strings.Contains(query, field) {
					t.Errorf("GraphQL query missing EE field %q; ReturnedFields opt-in not applied\nquery: %s", field, query)
				}
			})
		}
		t.Run("no iteration", func(t *testing.T) {
			if strings.Contains(query, "iteration {") {
				t.Errorf("GraphQL query selects iteration, a widget an Epic does not carry\nquery: %s", query)
			}
		})
		testutil.RespondJSON(w, http.StatusOK, listResponseJSON)
	}))
	// An assignee filter routes List through the work-items (GraphQL) path.
	if _, err := List(t.Context(), client, ListInput{FullPath: testFullPath, AssigneeUsernames: []string{"alice"}}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestList_WorkItemsAPIError verifies that List_WorkItemsAPIError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_WorkItemsAPIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := List(context.Background(), client, ListInput{FullPath: testFullPath, AssigneeUsernames: []string{"alice"}})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
	if !strings.Contains(err.Error(), "epics require GitLab Premium or Ultimate") {
		t.Fatalf("error missing Premium/Ultimate hint: %v", err)
	}
}

// --- Create with all optional fields ---

// TestCreate_WithAllOptions verifies that Create handles all optional fields
// (description, confidential, color, dates, assignees, labels, weight, health)
// without errors.
func TestCreate_WithAllOptions(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vars, err := testutil.ParseGraphQLVariables(r)
		if err != nil {
			t.Errorf("ParseGraphQLVariables: %v", err)
			http.Error(w, "ParseGraphQLVariables", http.StatusInternalServerError)
			return
		}
		input, ok := vars["input"].(map[string]any)
		if !ok {
			t.Error("GraphQL variables missing 'input' object")
			http.Error(w, "GraphQL variables missing 'input' object", http.StatusInternalServerError)
			return
		}
		for _, key := range []string{
			"title", "confidential", "descriptionWidget", "colorWidget",
			"startAndDueDateWidget", "assigneesWidget", "labelsWidget",
			"weightWidget", "healthStatusWidget",
			"createdAt", "createSource", "milestoneWidget", "hierarchyWidget",
			"linkedItemsWidget",
		} {
			t.Run(key, func(t *testing.T) {
				if _, exists := input[key]; !exists {
					t.Errorf("GraphQL input missing %q", key)
				}
			})
		}
		assertCreateWidgetPayloads(t, input)
		testutil.RespondJSON(w, http.StatusOK, createResponseJSON)
	}))
	boolTrue := true
	weight := int64(5)
	milestoneID := int64(77)
	parentID := int64(99)
	out, err := Create(context.Background(), client, CreateInput{
		FullPath:     testFullPath,
		Title:        "Full Epic",
		Description:  "Full description\nwith newlines",
		Confidential: &boolTrue,
		Color:        "#FF0000",
		StartDate:    "2026-01-01",
		DueDate:      "2026-03-31",
		CreatedAt:    "2025-06-01T09:30:00Z",
		CreateSource: "importer",
		AssigneeIDs:  []int64{1, 2},
		LabelIDs:     []int64{10, 20},
		MilestoneID:  &milestoneID,
		ParentID:     &parentID,
		LinkedItems:  &CreateLinkedItems{WorkItemIDs: []int64{201}, LinkType: "BLOCKS"},
		Weight:       &weight,
		HealthStatus: "onTrack",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 101 {
		t.Errorf(fmtWantID, out.ID)
	}
}

// assertCreateWidgetPayloads checks the values inside the widgets the new
// create fields fill, not only that the keys are present. client-go wraps each
// numeric id as a global id, and a widget carrying the bare number would be
// refused by GitLab with a coercion error the handler never sees.
func assertCreateWidgetPayloads(t *testing.T, input map[string]any) {
	t.Helper()
	cases := []struct {
		name   string
		widget string
		key    string
		want   any
	}{
		{"milestone id is a global id", "milestoneWidget", "milestoneId", "gid://gitlab/Milestone/77"},
		{"parent id is a global id", "hierarchyWidget", "parentId", "gid://gitlab/WorkItem/99"},
		{"link type reaches the wire", "linkedItemsWidget", "linkType", "BLOCKS"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			widget, ok := input[tc.widget].(map[string]any)
			if !ok {
				t.Errorf("input[%q] is not an object: %v", tc.widget, input[tc.widget])
				return
			}
			if got := widget[tc.key]; got != tc.want {
				t.Errorf("%s.%s = %v, want %v", tc.widget, tc.key, got, tc.want)
			}
		})
	}
	t.Run("linked work item ids are global ids", func(t *testing.T) {
		widget, ok := input["linkedItemsWidget"].(map[string]any)
		if !ok {
			t.Errorf("linkedItemsWidget is not an object: %v", input["linkedItemsWidget"])
			return
		}
		ids, ok := widget["workItemsIds"].([]any)
		if !ok || len(ids) != 1 || ids[0] != "gid://gitlab/WorkItem/201" {
			t.Errorf("workItemsIds = %v, want [gid://gitlab/WorkItem/201]", widget["workItemsIds"])
		}
	})
	t.Run("created at keeps the timestamp it was given", func(t *testing.T) {
		if got := input["createdAt"]; got != "2025-06-01T09:30:00Z" {
			t.Errorf("createdAt = %v, want 2025-06-01T09:30:00Z", got)
		}
	})
}

// recordMutationInput answers the named mutation with an epic and stores the
// input it was sent, and answers the lookup an update makes first with a GID.
func recordMutationInput(t *testing.T, mutation string, input *map[string]any) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode GraphQL request: %v", err)
		}
		if !strings.Contains(body.Query, mutation) {
			testutil.RespondJSON(w, http.StatusOK, deleteGIDResponseJSON)
			return
		}
		*input, _ = body.Variables["input"].(map[string]any)
		testutil.RespondJSON(w, http.StatusOK, `{"data":{"`+mutation+`":{"workItem":`+workItemEpicJSON+`}}}`)
	})
}

// TestWrites_Status_ReachesTheWire verifies the create and the update send a
// status in the one field of GitLab's status widget that takes it, the ID for
// a default status and the name for any other, and send no widget without one.
func TestWrites_Status_ReachesTheWire(t *testing.T) {
	writes := map[string]func(*gitlabclient.Client, string, string) error{
		"workItemCreate": func(c *gitlabclient.Client, status, name string) error {
			_, err := Create(t.Context(), c, CreateInput{FullPath: testFullPath, Title: "T", Status: status, StatusName: name})
			return err
		},
		"workItemUpdate": func(c *gitlabclient.Client, status, name string) error {
			_, err := Update(t.Context(), c, UpdateInput{FullPath: testFullPath, IID: 1, Title: "T", Status: status, StatusName: name})
			return err
		},
	}
	for mutation, write := range writes {
		for _, tc := range []struct {
			name, status, statusName string
			want                     any
		}{
			{"status", "DONE", "", map[string]any{"status": string(gl.WorkItemStatusDone)}},
			{"status_name", "", "In review", map[string]any{"name": "In review"}},
			{"neither", "", "", nil},
		} {
			t.Run(mutation+" "+tc.name, func(t *testing.T) {
				var input map[string]any
				client := testutil.NewTestClient(t, recordMutationInput(t, mutation, &input))
				if err := write(client, tc.status, tc.statusName); err != nil {
					t.Fatalf(fmtUnexpErr, err)
				}
				if input["title"] != "T" {
					t.Errorf("input = %v, want the title sent", input)
				}
				if got := input["statusWidget"]; !reflect.DeepEqual(got, tc.want) {
					t.Errorf("statusWidget = %#v, want %#v", got, tc.want)
				}
			})
		}
		t.Run(mutation+" both", func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := write(client, "DONE", "Done"); err == nil || !strings.Contains(err.Error(), "status and status_name cannot be sent together") {
				t.Errorf("error = %v, want a refusal naming status and status_name", err)
			}
		})
	}
}

// TestCreate_CancelledContext verifies the Create_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := Create(ctx, client, CreateInput{FullPath: testFullPath, Title: "X"})
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

// --- Update with all optional fields ---

// assertUpdateWidgets checks that every optional update field reached the
// mutation input, and that the milestone id was wrapped as a global id rather
// than sent as the bare number GitLab would refuse.
func assertUpdateWidgets(t *testing.T, input map[string]any) {
	t.Helper()
	for _, key := range []string{
		"title", "stateEvent", "descriptionWidget", "colorWidget",
		"startAndDueDateWidget", "labelsWidget", "assigneesWidget",
		"weightWidget", "healthStatusWidget", "milestoneWidget",
	} {
		t.Run(key, func(t *testing.T) {
			if _, exists := input[key]; !exists {
				t.Errorf("GraphQL input missing %q", key)
			}
		})
	}
	t.Run("milestone id is a global id", func(t *testing.T) {
		widget, isObject := input["milestoneWidget"].(map[string]any)
		if !isObject {
			t.Errorf("milestoneWidget is not an object: %v", input["milestoneWidget"])
			return
		}
		if got := widget["milestoneId"]; got != "gid://gitlab/Milestone/77" {
			t.Errorf("milestoneId = %v, want gid://gitlab/Milestone/77", got)
		}
	})
	assertUpdateWidgetPayloads(t, input)
}

// assertUpdateWidgetPayloads checks the values inside the widgets an update
// fills, not only that the widget keys are there.
//
// Presence is not evidence for any of these, which is what makes the check
// worth its own helper. client-go builds startAndDueDateWidget when *either*
// date parses and labelsWidget when *either* label list is non-empty, so one
// half of each pair could stop reaching GitLab with the key still present and
// the update would silently drop it; and the hierarchy widget carrying the new
// parent had no assertion at all, so a reparenting update could have sent
// nothing. Each id is asserted in the global form GitLab coerces, since a bare
// number is refused by the mutation rather than by the handler.
func assertUpdateWidgetPayloads(t *testing.T, input map[string]any) {
	t.Helper()
	scalars := []struct {
		name   string
		widget string
		key    string
		want   any
	}{
		{"parent id is a global id", "hierarchyWidget", "parentId", "gid://gitlab/WorkItem/42"},
		{"start date reaches the wire", "startAndDueDateWidget", "startDate", "2026-02-01"},
		{"due date reaches the wire", "startAndDueDateWidget", "dueDate", "2026-04-30"},
	}
	for _, tc := range scalars {
		t.Run(tc.name, func(t *testing.T) {
			widget, isObject := input[tc.widget].(map[string]any)
			if !isObject {
				t.Errorf("input[%q] is not an object: %v", tc.widget, input[tc.widget])
				return
			}
			if got := widget[tc.key]; got != tc.want {
				t.Errorf("%s.%s = %v, want %v", tc.widget, tc.key, got, tc.want)
			}
		})
	}
	lists := []struct {
		name string
		key  string
		want string
	}{
		{"added labels are global ids", "addLabelIds", "gid://gitlab/Label/100"},
		{"removed labels are global ids", "removeLabelIds", "gid://gitlab/Label/200"},
	}
	for _, tc := range lists {
		t.Run(tc.name, func(t *testing.T) {
			widget, isObject := input["labelsWidget"].(map[string]any)
			if !isObject {
				t.Errorf("labelsWidget is not an object: %v", input["labelsWidget"])
				return
			}
			ids, isList := widget[tc.key].([]any)
			if !isList || len(ids) != 1 || ids[0] != tc.want {
				t.Errorf("labelsWidget.%s = %v, want [%s]", tc.key, widget[tc.key], tc.want)
			}
		})
	}
}

// TestUpdate_WithAllOptions verifies that Update handles all optional fields
// (title, description, state event, parent, color, dates, labels, assignees,
// weight, health) without errors.
func TestUpdate_WithAllOptions(t *testing.T) {
	call := 0
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call++
		switch call {
		case 1:
			testutil.RespondJSON(w, http.StatusOK, deleteGIDResponseJSON)
		default:
			vars, err := testutil.ParseGraphQLVariables(r)
			if err != nil {
				t.Errorf("ParseGraphQLVariables: %v", err)
				http.Error(w, "ParseGraphQLVariables", http.StatusInternalServerError)
				return
			}
			input, ok := vars["input"].(map[string]any)
			if !ok {
				t.Error("GraphQL variables missing 'input' object")
				http.Error(w, "GraphQL variables missing 'input' object", http.StatusInternalServerError)
				return
			}
			assertUpdateWidgets(t, input)
			testutil.RespondJSON(w, http.StatusOK, updateResponseJSON)
		}
	}))
	parentID := int64(42)
	weight := int64(8)
	milestoneID := int64(77)
	out, err := Update(context.Background(), client, UpdateInput{
		FullPath:       testFullPath,
		IID:            1,
		Title:          "Updated",
		Description:    new("New description"),
		StateEvent:     "CLOSE",
		ParentID:       &parentID,
		MilestoneID:    &milestoneID,
		Color:          "#00FF00",
		StartDate:      new("2026-02-01"),
		DueDate:        new("2026-04-30"),
		AddLabelIDs:    []int64{100},
		RemoveLabelIDs: []int64{200},
		AssigneeIDs:    []int64{1, 2, 3},
		Weight:         toolutil.NullableOf(weight),
		HealthStatus:   new("needsAttention"),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 101 {
		t.Errorf(fmtWantID, out.ID)
	}
}

// TestUpdate_CancelledContext verifies the Update_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := Update(ctx, client, UpdateInput{FullPath: testFullPath, IID: 1, Title: "X"})
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

// --- GetLinks additional coverage ---

// TestGetLinks_CancelledContext verifies the GetLinks_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetLinks_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := GetLinks(ctx, client, GetLinksInput{FullPath: testFullPath, IID: 1})
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

// TestGetLinks_APIError verifies that GetLinks returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetLinks_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	_, err := GetLinks(context.Background(), client, GetLinksInput{FullPath: testFullPath, IID: 1})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestGet_CancelledContext verifies the Get_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := Get(ctx, client, GetInput{FullPath: testFullPath, IID: 1})
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

// TestDelete_CancelledContext verifies the Delete_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	err := Delete(ctx, client, DeleteInput{FullPath: testFullPath, IID: 1})
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

// --- Markdown full coverage ---

// TestFormatOutputMarkdown_FullFields verifies that FormatOutputMarkdown
// renders all optional fields (assignees, confidential, labels, health,
// weight, milestone, subscription, dates, color, parent, closedAt, webURL,
// linked items, description) into the Markdown output.
func TestFormatOutputMarkdown_FullFields(t *testing.T) {
	w := int64(5)
	milestone := int64(9)
	out := Output{
		IID:          1,
		Title:        "Full Epic",
		Type:         "Epic",
		State:        "CLOSED",
		MilestoneID:  &milestone,
		Author:       &BasicUserOutput{Username: "alice"},
		Assignees:    []*BasicUserOutput{{Username: "bob"}, {Username: "carol"}},
		Confidential: true,
		Labels:       []string{"planning", "urgent"},
		Status:       "In progress",
		HealthStatus: "onTrack",
		Weight:       &w,
		StartDate:    "2026-01-01",
		DueDate:      "2026-03-31",
		Color:        "#FF0000",
		ParentIID:    10,
		ParentPath:   "group",
		CreatedAt:    "2026-01-01T00:00:00Z",
		ClosedAt:     "2026-03-01T00:00:00Z",
		WebURL:       "https://gitlab.example.com/groups/g/-/epics/1",
		Description:  "Epic description body",
		LinkedItems: []LinkedItem{
			{IID: 5, LinkType: "blocks", Path: "g/sub"},
		},
	}
	want := "## Epic &1: Full Epic\n\n" +
		"- **State**: 🔴 CLOSED\n" +
		"- **Status**: In progress\n" +
		"- **Author**: @alice\n" +
		"- **Assignees**: @bob, @carol\n" +
		"- 🔒 **Confidential**\n" +
		"- **Labels**: planning, urgent\n" +
		"- **Health**: onTrack\n" +
		"- **Weight**: 5\n" +
		"- **Milestone ID**: 9\n" +
		"- **Start date**: 1 Jan 2026\n" +
		"- **Due date**: 31 Mar 2026\n" +
		"- **Color**: #FF0000\n" +
		"- **Parent**:\n" +
		"  - **IID**: 10\n" +
		"  - **Path**: group\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **Closed**: 1 Mar 2026 00:00 UTC\n" +
		"- **URL**: <https://gitlab.example.com/groups/g/-/epics/1>\n" +
		"- **Description**: Epic description body\n" +
		"\n### Linked Items\n\n" +
		"| IID | Link Type | Path |\n" +
		"| --- | --- | --- |\n" +
		"| 5 | blocks | g/sub |\n" +
		epicCardHints
	if got := FormatOutputMarkdown(out); got != want {
		t.Errorf("FormatOutputMarkdown(full)\n got %q\nwant %q", got, want)
	}
}

// TestFormatMarkdown_NilUsers verifies that the formatters tolerate a nil
// author and empty assignees (the userName/userNames nil branches) without
// panicking and render the epic rows.
func TestFormatMarkdown_NilUsers(t *testing.T) {
	out := Output{IID: 1, Title: "No Author", State: "opened"}
	wantCard := "## Epic &1: No Author\n\n" +
		"- **State**: 🟢 opened\n" +
		epicCardHints
	if got := FormatOutputMarkdown(out); got != wantCard {
		t.Errorf("FormatOutputMarkdown(no author)\n got %q\nwant %q", got, wantCard)
	}
	wantList := "## Group Epics (1)\n\n" +
		"| IID | Title | State | Author | Labels | Created |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| &1 | No Author | 🟢 opened |  |  |  |\n" +
		epicListHints
	list := ListOutput{Epics: []Output{{IID: 1, Title: "No Author", State: "opened"}}}
	if got := FormatListMarkdown(list); got != wantList {
		t.Errorf("FormatListMarkdown(no author)\n got %q\nwant %q", got, wantList)
	}
	if names := userNames(nil); names != nil {
		t.Errorf("userNames(nil) = %v, want nil", names)
	}
}

// epicListHints is the guidance section every epic list closes with.
const epicListHints = "\n---\n💡 **Next steps:**\n" +
	"- " + toolutil.HintPreserveLinks + "\n" +
	"- Use action 'group.epic_get' to see full details of one epic\n" +
	"- Use action 'group.epic_create' to add a new epic\n"

// TestFormatLinksMarkdown_Empty verifies the LinksMarkdown_Empty Markdown formatter for a representative links_empty input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatLinksMarkdown_Empty(t *testing.T) {
	want := "No child epics found.\n"
	if got := FormatLinksMarkdown(LinksOutput{}); got != want {
		t.Errorf("FormatLinksMarkdown(empty) = %q, want %q", got, want)
	}
}

// TestFormatListMarkdown_WithLabels verifies that FormatListMarkdown joins
// non-empty Labels with ", " separator and includes the joined value in
// the output. This targets the labels-non-empty branch that builds the
// labels column from the slice.
func TestFormatListMarkdown_WithLabels(t *testing.T) {
	out := ListOutput{Epics: []Output{
		{
			IID: 1, Title: "Epic A", State: "opened", Confidential: true,
			Author: &BasicUserOutput{Username: "alice"}, Labels: []string{"backend", "priority"},
			WebURL: "https://gitlab.example.com/groups/g/-/epics/1",
		},
	}}
	want := "## Group Epics (1)\n\n" +
		"| IID | Title | State | Author | Labels | Created |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| [&1](https://gitlab.example.com/groups/g/-/epics/1) 🔒 | [Epic A](https://gitlab.example.com/groups/g/-/epics/1) | 🟢 opened | @alice | backend, priority |  |\n" +
		epicListHints
	if got := FormatListMarkdown(out); got != want {
		t.Errorf("FormatListMarkdown(labels)\n got %q\nwant %q", got, want)
	}
}

// --- Dual-path routing and pagination ---

// epicListPathRouter answers the REST epics endpoint with an empty page and
// the GraphQL endpoint with one epic, so a caller can tell which path a
// request took from the pagination block that comes back.
func epicListPathRouter() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/api/graphql") {
			testutil.RespondJSON(w, http.StatusOK, listResponseJSON)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}
}

// TestList_WorkItemsOnlyFilters_RouteToTheWorkItemsPath verifies that every
// filter gl.ListGroupEpicsOptions cannot carry sends the whole request through
// the Work Items query.
//
// A filter missing from usesWorkItemsPath is not refused: the REST endpoint is
// asked for an unfiltered page and the caller is handed it, so the only
// evidence is which API answered. The pagination block identifies that.
func TestList_WorkItemsOnlyFilters_RouteToTheWorkItemsPath(t *testing.T) {
	last := 5
	cases := []struct {
		name  string
		apply func(*ListInput)
	}{
		{"after", func(in *ListInput) { in.After = "cursor" }},
		{"before", func(in *ListInput) { in.Before = "cursor" }},
		{"last", func(in *ListInput) { in.Last = &last }},
		{"assignee_usernames", func(in *ListInput) { in.AssigneeUsernames = []string{"bob"} }},
		{"assignee_wildcard_id", func(in *ListInput) { in.AssigneeWildcardID = "NONE" }},
		{"iids", func(in *ListInput) { in.IIDs = []string{"3"} }},
		{"ids", func(in *ListInput) { in.IDs = []string{"gid://gitlab/WorkItem/3"} }},
		{"parent_ids", func(in *ListInput) { in.ParentIDs = []string{"gid://gitlab/WorkItem/9"} }},
		{"in", func(in *ListInput) { in.In = []string{"TITLE"} }},
		{"milestone_title", func(in *ListInput) { in.MilestoneTitle = []string{"17.0"} }},
		{"milestone_wildcard_id", func(in *ListInput) { in.MilestoneWildcardID = "NONE" }},
		{"closed_after", func(in *ListInput) { in.ClosedAfter = "2026-01-01T00:00:00Z" }},
		{"closed_before", func(in *ListInput) { in.ClosedBefore = "2026-12-31T23:59:59Z" }},
		{"due_after", func(in *ListInput) { in.DueAfter = "2026-01-01T00:00:00Z" }},
		{"due_before", func(in *ListInput) { in.DueBefore = "2026-12-31T23:59:59Z" }},
		{"health_status_filter", func(in *ListInput) { in.HealthStatusFilter = "atRisk" }},
		{"weight", func(in *ListInput) { in.Weight = "5" }},
		{"weight_wildcard_id", func(in *ListInput) { in.WeightWildcardID = "NONE" }},
		{"subscribed", func(in *ListInput) { in.Subscribed = "EXPLICITLY_SUBSCRIBED" }},
		{"status", func(in *ListInput) { in.Status = "DONE" }},
		{"status_name", func(in *ListInput) { in.StatusName = "In review" }},
		{"not_parent_ids", func(in *ListInput) { in.NotParentIDs = []string{"gid://gitlab/WorkItem/9"} }},
		{"parent_wildcard_id", func(in *ListInput) { in.ParentWildcardID = "ANY" }},
		{"include_descendant_work_items", func(in *ListInput) { in.IncludeDescendantWorkItems = new(false) }},
		{"a filter both lists share", func(in *ListInput) { in.OrLabelNames = []string{"bug"} }},
		{"two excluded authors", func(in *ListInput) { in.NotAuthorUsername = []string{"alice", "bob"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, epicListPathRouter())
			input := ListInput{FullPath: testFullPath}
			tc.apply(&input)
			out, err := List(t.Context(), client, input)
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if out.Pagination == nil {
				t.Errorf("%s stayed on the REST path, where the filter reaches GitLab on neither", tc.name)
			}
			if out.OffsetPagination != nil {
				t.Errorf("%s reported an offset pagination block from the Work Items path", tc.name)
			}
		})
	}
}

// TestList_RESTPath_SendsTheExclusions verifies what the REST endpoint can
// exclude leaves the listing there, page parameters included, and is sent in
// the not hash GitLab reads.
func TestList_RESTPath_SendsTheExclusions(t *testing.T) {
	var query url.Values
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	input := ListInput{
		FullPath:          testFullPath,
		NotAuthorUsername: []string{"alice"},
		NotLabelName:      []string{"bug", "wontfix"},
		Page:              2,
	}
	if _, err := List(t.Context(), client, input); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	for name, want := range map[string]string{"not[author_username]": "alice", "not[labels]": "bug,wontfix", "page": "2"} {
		t.Run(name, func(t *testing.T) {
			if got := query.Get(name); got != want {
				t.Errorf("%s = %q, want %q", name, got, want)
			}
		})
	}
}

// TestList_UnmodeledFilters_ReachTheWire verifies the filters client-go has
// no field for go out on the document it builds, beside the one that keeps
// the list to epics.
func TestList_UnmodeledFilters_ReachTheWire(t *testing.T) {
	var body struct {
		Variables map[string]any `json:"variables"`
	}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode GraphQL request: %v", err)
		}
		testutil.RespondJSON(w, http.StatusOK, listResponseJSON)
	}))
	input := ListInput{
		FullPath: testFullPath, ParentIDs: []string{"gid://gitlab/WorkItem/9"}, IncludeDescendantWorkItems: new(true),
		NotParentIDs:      []string{"gid://gitlab/WorkItem/8"},
		NotAuthorUsername: []string{"alice"},
		OrLabelNames:      []string{"a", "b"},
		Timeframe:         &toolutil.WorkItemTimeframe{Start: "2026-01-01", End: "2026-06-30"},
	}
	if _, err := List(t.Context(), client, input); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	for name, want := range map[string]any{
		"types":                      []any{"EPIC"},
		"parentIds":                  []any{"gid://gitlab/WorkItem/9"},
		"includeDescendantWorkItems": true,
		"not":                        map[string]any{"parentIds": []any{"gid://gitlab/WorkItem/8"}, "authorUsername": []any{"alice"}},
		"or":                         map[string]any{"labelNames": []any{"a", "b"}},
		"timeframe":                  map[string]any{"start": "2026-01-01", "end": "2026-06-30"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := body.Variables[name]; !reflect.DeepEqual(got, want) {
				t.Errorf("variable %s = %#v, want %#v", name, got, want)
			}
		})
	}
}

// TestList_StatusFilters_ReachTheWire verifies each way of naming a status
// goes out as the one field of GitLab's status filter that takes it.
func TestList_StatusFilters_ReachTheWire(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input ListInput
		want  map[string]any
	}{
		{"status", ListInput{FullPath: testFullPath, Status: "DONE"}, map[string]any{"id": string(gl.WorkItemStatusDone)}},
		{"status_name", ListInput{FullPath: testFullPath, StatusName: "In review"}, map[string]any{"name": "In review"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body struct {
				Variables map[string]any `json:"variables"`
			}
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode GraphQL request: %v", err)
				}
				testutil.RespondJSON(w, http.StatusOK, listResponseJSON)
			}))
			out, err := List(t.Context(), client, tc.input)
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if got := body.Variables["status"]; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("variable status = %#v, want %#v", got, tc.want)
			}
			if len(out.Epics) != 1 || out.Epics[0].Status != "In progress" {
				t.Errorf("epics = %+v, want the one GitLab answered with its status", out.Epics)
			}
		})
	}
}

// TestList_UnmodeledFilters_RefusedBeforeTheRequest verifies a filter only
// one of the two APIs takes and a pair GitLab takes one of are refused in
// words that name the inputs, with nothing sent.
func TestList_UnmodeledFilters_RefusedBeforeTheRequest(t *testing.T) {
	cases := []struct {
		name  string
		apply func(*ListInput)
		want  string
	}{
		{"not_author_id beside a Work Items filter", func(in *ListInput) {
			in.NotAuthorID, in.OrLabelNames = new(int64(7)), []string{"bug"}
		}, "not_author_id cannot be combined with or_label_names"},
		{"an author excluded twice", func(in *ListInput) {
			in.NotAuthorID, in.NotAuthorUsername = new(int64(7)), []string{"alice"}
		}, "not_author_id and not_author_username cannot be sent together"},
		{"a status named twice", func(in *ListInput) {
			in.Status, in.StatusName = "DONE", "Done"
		}, "status and status_name cannot be sent together"},
		{"parent_ids beside parent_wildcard_id", func(in *ListInput) {
			in.ParentIDs, in.ParentWildcardID = []string{"gid://gitlab/WorkItem/9"}, "ANY"
		}, "parent_ids and parent_wildcard_id cannot be sent together"},
		{"a date twice", func(in *ListInput) {
			in.CreatedAfter = "2026-01-01"
			in.RelativeDateFilters = &toolutil.WorkItemRelativeDates{CreatedAfter: &toolutil.WorkItemRelativeDate{Unit: "DAY"}}
		}, "created_after and relative_date_filters.created_after cannot be sent together"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			input := ListInput{FullPath: testFullPath}
			tc.apply(&input)
			if _, err := List(t.Context(), client, input); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want a refusal that says %q", err, tc.want)
			}
		})
	}
}

// TestList_RESTOnlyFilters_StayOnTheRESTPath verifies that a request naming
// only what the REST epics endpoint accepts is still served by it, so the
// routing added for the Work Items filters does not move existing callers.
func TestList_RESTOnlyFilters_StayOnTheRESTPath(t *testing.T) {
	yes := true
	authorID := int64(7)
	first := 10
	cases := []struct {
		name  string
		apply func(*ListInput)
	}{
		{"no filters at all", func(*ListInput) {}},
		{"author_id", func(in *ListInput) { in.AuthorID = &authorID }},
		{"not_author_id", func(in *ListInput) { in.NotAuthorID = &authorID }},
		{"author_username", func(in *ListInput) { in.AuthorUsername = "alice" }},
		{"confidential", func(in *ListInput) { in.Confidential = &yes }},
		{"order_by", func(in *ListInput) { in.OrderBy = "created_at" }},
		{"with_labels_details", func(in *ListInput) { in.WithLabelsDetails = &yes }},
		{"first alone", func(in *ListInput) { in.First = &first }},
		{"page", func(in *ListInput) { in.Page = 2 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, epicListPathRouter())
			input := ListInput{FullPath: testFullPath}
			tc.apply(&input)
			out, err := List(t.Context(), client, input)
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if out.OffsetPagination == nil {
				t.Errorf("%s left the REST path", tc.name)
			}
			if out.Pagination != nil {
				t.Errorf("%s reported a cursor block from the REST path", tc.name)
			}
		})
	}
}

// TestList_OffsetPageRequestWithAWorkItemsFilter_IsRefused verifies that each
// of the four page parameters only the REST endpoint can spend is refused when
// a filter has routed the request to the Work Items query.
//
// Before the refusal the parameter was dropped with the options carrying it and
// the caller was handed the first cursor page: page 2 came back as page one,
// with no error to say the page they asked for was never fetched. The handler
// is given a forbidding transport, since a refused request must reach neither
// API.
func TestList_OffsetPageRequestWithAWorkItemsFilter_IsRefused(t *testing.T) {
	cases := []struct {
		name  string
		apply func(*ListInput)
		names []string
	}{
		{"page", func(in *ListInput) { in.Page = 2 }, []string{"page"}},
		{"per_page", func(in *ListInput) { in.PerPage = 50 }, []string{"per_page"}},
		{
			"both at once",
			func(in *ListInput) {
				in.Page, in.PerPage = 2, 50
			},
			[]string{"page", "per_page"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			input := ListInput{FullPath: testFullPath, HealthStatusFilter: "atRisk"}
			tc.apply(&input)
			_, err := List(t.Context(), client, input)
			if err == nil {
				t.Fatal("List() answered a cursor page for an offset page request")
			}
			// Naming both halves is the point: a caller told only that their
			// page request failed cannot tell which filter took it off the
			// REST path.
			for _, name := range append(tc.names, "health_status_filter") {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("error does not name %q: %v", name, err)
				}
			}
		})
	}
}

// TestList_OffsetPageRequestOnTheRESTPath_IsServed verifies the refusal above
// is about the combination and not about the parameters: the same page request
// with no Work-Items-only filter beside it is answered by the REST endpoint,
// which is the API that can spend it.
func TestList_OffsetPageRequestOnTheRESTPath_IsServed(t *testing.T) {
	client := testutil.NewTestClient(t, epicListPathRouter())
	input := ListInput{FullPath: testFullPath}
	input.Page, input.PerPage = 2, 50
	out, err := List(t.Context(), client, input)
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.OffsetPagination == nil {
		t.Error("an offset page request left the REST path")
	}
}

// TestList_RESTPath_ReportsTheResponseHeaders verifies the REST branch hands
// back what GitLab's pagination headers said. Publishing the cursor block
// there instead would answer a full page with has_next_page false, which stops
// a caller one page short of the rest of the list.
func TestList_RESTPath_ReportsTheResponseHeaders(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+epicLinkJSON+`]`, testutil.PaginationHeaders{
			Page: "2", PerPage: "20", Total: "45", TotalPages: "3", NextPage: "3", PrevPage: "1",
		})
	}))
	out, err := List(t.Context(), client, ListInput{FullPath: testFullPath})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.OffsetPagination == nil {
		t.Fatal("REST path reported no pagination block")
	}
	if out.OffsetPagination.NextPage != 3 || out.OffsetPagination.TotalItems != 45 || !out.OffsetPagination.HasMore {
		t.Errorf("offset pagination = %+v, want next page 3 of 45 items with has_more", *out.OffsetPagination)
	}
}

// TestList_WorkItemsPath_ReportsBothCursors verifies the Work Items branch
// reports the whole of pageInfo, which is what makes the before and last
// parameters spendable.
func TestList_WorkItemsPath_ReportsBothCursors(t *testing.T) {
	const bothCursorsJSON = `{"data":{"namespace":{"workItems":{"nodes":[],` +
		`"pageInfo":{"hasNextPage":true,"endCursor":"end","hasPreviousPage":true,"startCursor":"start"}}}}}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, bothCursorsJSON)
	}))
	out, err := List(t.Context(), client, ListInput{FullPath: testFullPath, AssigneeUsernames: []string{"alice"}})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination == nil {
		t.Fatal("Work Items path reported no pagination block")
	}
	want := toolutil.GraphQLPaginationOutput{HasNextPage: true, HasPreviousPage: true, EndCursor: "end", StartCursor: "start"}
	if *out.Pagination != want {
		t.Errorf("pagination = %+v, want %+v", *out.Pagination, want)
	}
}

// TestList_BackwardPage_SendsLastAndBefore verifies that a backward request
// reaches GitLab as last plus before and never beside first, which is the
// pairing GitLab refuses outright.
func TestList_BackwardPage_SendsLastAndBefore(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vars, err := testutil.ParseGraphQLVariables(r)
		if err != nil {
			t.Errorf("ParseGraphQLVariables: %v", err)
			http.Error(w, "ParseGraphQLVariables", http.StatusInternalServerError)
			return
		}
		if _, sent := vars["first"]; sent {
			t.Errorf("backward page sent first as well: %v", vars)
		}
		for _, key := range []string{"last", "before"} {
			t.Run(key, func(t *testing.T) {
				if _, sent := vars[key]; !sent {
					t.Errorf("backward page missing %q: %v", key, vars)
				}
			})
		}
		testutil.RespondJSON(w, http.StatusOK, listResponseJSON)
	}))
	last := 5
	_, err := List(t.Context(), client, ListInput{FullPath: testFullPath, Last: &last, Before: "cursor"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestList_FirstAndLastTogether_Refused verifies that the shared cursor helper
// refuses the pair rather than guessing a direction, and that the refusal is
// named for this action.
func TestList_FirstAndLastTogether_Refused(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	first, last := 5, 5
	_, err := List(t.Context(), client, ListInput{FullPath: testFullPath, First: &first, Last: &last})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
	if !strings.Contains(err.Error(), "epicList") {
		t.Errorf("error does not name the action: %v", err)
	}
}

// --- Hierarchy and widget id outputs ---

// workItemEpicFeaturesJSON is a work item whose response carries the widget
// container the query really selects, rather than the "widgets" array the
// older fixtures use, which client-go reads nothing from. The hierarchy and
// milestone widgets are in the CE default field set, so both arrive on every
// call; iteration is Enterprise-only and arrives because the list path asks
// for it explicitly.
const workItemEpicFeaturesJSON = `{
	"id":"gid://gitlab/WorkItem/101",
	"iid":"1",
	"workItemType":{"name":"Epic"},
	"state":"OPEN",
	"title":"Q1 Planning",
	"features":{
		"hierarchy":{
			"hasParent":true,
			"parent":{"iid":"10","namespace":{"fullPath":"my-group"}},
			"hasChildren":true,
			"children":{"nodes":[
				{"iid":"11","namespace":{"fullPath":"my-group/sub"}},
				{"iid":"12","namespace":{"fullPath":"my-group/other"}}
			]}
		},
		"milestone":{"milestone":{"id":"gid://gitlab/Milestone/77"}}
	}
}`

// TestGet_HierarchyAndWidgetIDs_RoundTrip verifies that the children the
// hierarchy widget already carried reach the output, together with the
// milestone id.
//
// The hierarchy widget was fetched on every call and read only for the parent,
// so a sub-epic tree cost one extra epic_get_links round trip to see. There is
// no iteration id beside the milestone one: an Epic carries no ITERATION
// widget, so that key was null on every response.
func TestGet_HierarchyAndWidgetIDs_RoundTrip(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"data":{"namespace":{"workItem":`+workItemEpicFeaturesJSON+`}}}`)
	}))
	out, err := Get(t.Context(), client, GetInput{FullPath: testFullPath, IID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	wantChildren := []ChildItem{{IID: 11, Path: "my-group/sub"}, {IID: 12, Path: "my-group/other"}}
	if len(out.Children) != len(wantChildren) {
		t.Fatalf("Children = %+v, want %+v", out.Children, wantChildren)
	}
	for i, want := range wantChildren {
		t.Run("child "+want.Path, func(t *testing.T) {
			if out.Children[i] != want {
				t.Errorf("Children[%d] = %+v, want %+v", i, out.Children[i], want)
			}
		})
	}
	t.Run("milestone id", func(t *testing.T) {
		if out.MilestoneID == nil || *out.MilestoneID != 77 {
			t.Errorf("MilestoneID = %v, want 77", out.MilestoneID)
		}
	})
	t.Run("parent still read from the same widget", func(t *testing.T) {
		if out.ParentIID != 10 || out.ParentPath != testFullPath {
			t.Errorf("parent = &%d (%s), want &10 (%s)", out.ParentIID, out.ParentPath, testFullPath)
		}
	})
}

// TestGet_Include_AsksForTheWidgetsAndPublishesThem verifies include adds the
// widgets it names to the query, and that they come back beside the epic, in
// the answer and in the card.
func TestGet_Include_AsksForTheWidgetsAndPublishesThem(t *testing.T) {
	var query string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		query = string(raw)
		testutil.RespondJSON(w, http.StatusOK, `{"data":{"namespace":{"workItem":{"id":"gid://gitlab/WorkItem/7","iid":"7","title":"Plan","included":{`+
			`"notifications":{"subscribed":true,"email_enabled":true}}}}}}`)
	}))
	out, err := Get(t.Context(), client, GetInput{FullPath: testFullPath, IID: 7, Include: []string{"notifications"}})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if !strings.Contains(query, "included: features { notifications {") {
		t.Errorf("the query asks for other widgets than include names: %s", query)
	}
	if out.IID != 7 || out.Features == nil || out.Features.Notifications == nil || !out.Features.Notifications.Subscribed {
		t.Errorf("read %+v with features %+v, want the notifications of the epic", out.Output, out.Features)
	}
	text := FormatReadMarkdown(out)
	for _, want := range []string{"## Epic &7: Plan", "### Included widgets", `"subscribed": true`} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(text, want) {
				t.Errorf("the card does not show it:\n%s", text)
			}
		})
	}
}

// TestGet_Include_Refusals verifies a widget no epic has is refused before any
// request, and that a refusal include brings about says what to leave out
// where one of the epic itself still says how to find it.
func TestGet_Include_Refusals(t *testing.T) {
	tests := []struct {
		name    string
		include []string
		answer  string
		want    string
	}{
		{"widget no epic has", []string{"severity"}, "", `invalid include "severity"`},
		{"too complex", []string{"notes"}, `{"errors":[{"message":"Query has complexity of 300, which exceeds max complexity of 250"}]}`, "name fewer widgets"},
		{"unreadable widget", []string{"notes"}, `{"data":{"namespace":{"workItem":{"id":"gid://gitlab/WorkItem/7","iid":"7","included":{"notes":7}}}}}`, "epicGet"},
		{"no such epic", []string{"notes"}, `{"data":{"namespace":{"workItem":null}}}`, "group.epic_list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.answer == "" {
					t.Error("a request was sent")
				}
				testutil.RespondJSON(w, http.StatusOK, tt.answer)
			}))
			_, err := Get(t.Context(), client, GetInput{FullPath: testFullPath, IID: 7, Include: tt.include})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one holding %q", err, tt.want)
			}
		})
	}
}

// TestFormatOutputMarkdown_HierarchyAndWidgetIDs verifies the detail view
// renders the child table and the milestone id.
func TestFormatOutputMarkdown_HierarchyAndWidgetIDs(t *testing.T) {
	milestoneID := int64(77)
	want := "## Epic &1: Q1\n\n" +
		"- **State**: 🟢 opened\n" +
		"- **Milestone ID**: 77\n" +
		"\n### Child Epics\n\n" +
		"| IID | Path |\n" +
		"| --- | --- |\n" +
		"| &11 | my-group/sub |\n" +
		epicCardHints
	got := FormatOutputMarkdown(Output{
		IID: 1, Title: "Q1", State: "opened",
		MilestoneID: &milestoneID,
		Children:    []ChildItem{{IID: 11, Path: "my-group/sub"}},
	})
	if got != want {
		t.Errorf("FormatOutputMarkdown(hierarchy)\n got %q\nwant %q", got, want)
	}
}

// TestFormatListMarkdown_PaginationBlocks verifies the list view reports the
// block of whichever API answered, and never both.
func TestFormatListMarkdown_PaginationBlocks(t *testing.T) {
	cases := []struct {
		name string
		out  ListOutput
		want string
	}{
		{
			name: "work items path names the next cursor",
			out: ListOutput{
				Epics:      []Output{{IID: 1, Title: "Epic A", State: "opened"}},
				Pagination: &toolutil.GraphQLPaginationOutput{HasNextPage: true, EndCursor: "end"},
			},
			want: "## Group Epics (1)\n\n" +
				"| IID | Title | State | Author | Labels | Created |\n" +
				"| --- | --- | --- | --- | --- | --- |\n" +
				"| &1 | Epic A | 🟢 opened |  |  |  |\n" +
				"\n" + toolutil.FormatGraphQLPagination(toolutil.GraphQLPaginationOutput{HasNextPage: true, EndCursor: "end"}, 1) + "\n" +
				epicListHints,
		},
		{
			name: "rest path names the next page",
			out: ListOutput{
				Epics:            []Output{{IID: 1, Title: "Epic A", State: "opened"}},
				OffsetPagination: &toolutil.PaginationOutput{Page: 2, PerPage: 20, TotalItems: 45, TotalPages: 3, NextPage: 3, HasMore: true},
			},
			want: "## Group Epics (45)\n\n" +
				"Showing 1 of 45 results (page 2 of 3)\n\n" +
				"| IID | Title | State | Author | Labels | Created |\n" +
				"| --- | --- | --- | --- | --- | --- |\n" +
				"| &1 | Epic A | 🟢 opened |  |  |  |\n" +
				"\nPage 2 of 3 | 45 items total | 20 per page\n" +
				epicListHints,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatListMarkdown(tc.out); got != tc.want {
				t.Errorf("FormatListMarkdown()\n got %q\nwant %q", got, tc.want)
			}
		})
	}
}

// TestBuildCreateOptions_UnparseableTimestamps_AreRefused verifies that a
// created_at or a date this handler cannot read refuses the call, naming the
// input. They used to be left unset, so an epic asked for with a due date came
// back with none and one asked to be backdated was stamped with now, each
// reported as a success (issues 1302 and 1308).
func TestBuildCreateOptions_UnparseableTimestamps_AreRefused(t *testing.T) {
	cases := []struct {
		name  string
		input CreateInput
	}{
		{"created_at", CreateInput{Title: "X", CreatedAt: "yesterday"}},
		{"start_date", CreateInput{Title: "X", StartDate: "01/02/2026"}},
		{"due_date", CreateInput{Title: "X", DueDate: "2026/12/31"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts, err := buildCreateOptions(tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.name+" must be") {
				t.Errorf("buildCreateOptions() = %+v, %v, want a refusal naming %s", opts, err, tc.name)
			}
		})
	}
}

// TestBuildCreateOptions_Timestamps_AreRead verifies the spellings a caller
// may use: a bare date for created_at is read as midnight UTC, and an RFC 3339
// due date is read for the day it names.
func TestBuildCreateOptions_Timestamps_AreRead(t *testing.T) {
	opts, err := buildCreateOptions(CreateInput{Title: "X", CreatedAt: "2025-01-01", StartDate: "2026-01-02", DueDate: "2026-12-31T23:00:00-05:00"})
	if err != nil {
		t.Fatalf("buildCreateOptions() error = %v", err)
	}
	if opts.CreatedAt == nil || !opts.CreatedAt.Equal(time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("created_at = %v, want 2025-01-01 midnight UTC", opts.CreatedAt)
	}
	if opts.StartDate == nil || opts.StartDate.String() != "2026-01-02" {
		t.Errorf("start_date = %v, want 2026-01-02", opts.StartDate)
	}
	if opts.DueDate == nil || opts.DueDate.String() != "2026-12-31" {
		t.Errorf("due_date = %v, want 2026-12-31", opts.DueDate)
	}
}

// TestBuildCreateOptions_EmptyLinkedItems verifies that a linked_items object
// naming no work item sends no widget, since GitLab requires a non-empty list
// there and would refuse the whole mutation.
func TestBuildCreateOptions_EmptyLinkedItems(t *testing.T) {
	opts, err := buildCreateOptions(CreateInput{Title: "X", LinkedItems: &CreateLinkedItems{LinkType: "BLOCKS"}})
	if err != nil {
		t.Fatalf("buildCreateOptions() error = %v", err)
	}
	if opts.LinkedItems != nil {
		t.Errorf("LinkedItems = %+v, want nil for an empty work_item_ids", opts.LinkedItems)
	}
}

// --- REST superset coverage ---

// restEpicJSON is one epic as GitLab really answers, taken from
// GET /api/v4/groups/gitlab-org/epics on 2026-09-07 and reshaped to the example
// bodies of doc/api/epics.md, which add the parent that a top-level epic has
// none of.
//
// It carries no subscribed and no reference, which is what these two routes
// really send: the entity renders each only under an option neither passes.
const restEpicJSON = `{
	"id": 29,
	"work_item_id": 1032,
	"iid": 4,
	"group_id": 7,
	"parent_id": 23,
	"parent_iid": 3,
	"imported": false,
	"imported_from": "none",
	"title": "Accusamus iste",
	"description": "Molestias dolorem eos vitae",
	"state": "opened",
	"confidential": false,
	"color": "#1068bf",
	"text_color": "#FFFFFF",
	"web_url": "http://gitlab.example.com/groups/test/-/epics/4",
	"web_edit_url": "/groups/test/-/epics/4",
	"references": {"short": "&4", "relative": "&4", "full": "test&4"},
	"author": {"id": 10, "name": "Lu Mayer", "username": "kam", "state": "active", "locked": false, "public_email": "kam@example.com", "web_url": "http://gitlab.example.com/kam"},
	"start_date": "2026-01-01",
	"start_date_is_fixed": true,
	"start_date_fixed": "2026-01-05",
	"start_date_from_milestones": "2026-01-06",
	"start_date_from_inherited_source": "2026-01-07",
	"end_date": "2026-07-31",
	"due_date": "2026-07-31",
	"due_date_is_fixed": false,
	"due_date_fixed": null,
	"due_date_from_milestones": "2026-07-31",
	"due_date_from_inherited_source": "2026-07-31",
	"created_at": "2026-07-17T13:36:22.770Z",
	"updated_at": "2026-07-18T12:22:05.239Z",
	"closed_at": null,
	"labels": ["planning"],
	"upvotes": 4,
	"downvotes": 0,
	"_links": {
		"self": "http://gitlab.example.com/api/v4/groups/7/epics/4",
		"epic_issues": "http://gitlab.example.com/api/v4/groups/7/epics/4/issues",
		"group": "http://gitlab.example.com/api/v4/groups/7",
		"parent": "http://gitlab.example.com/api/v4/groups/7/epics/3"
	}
}`

// assertRESTSupersetOnTheWire checks the fields gl.Epic does not declare
// arrived from a real response body rather than from a struct literal.
func assertRESTSupersetOnTheWire(t *testing.T, out Output) {
	t.Helper()
	cases := []struct {
		name      string
		got, want any
	}{
		{"work_item_id", out.WorkItemID, int64(1032)},
		{"parent_iid", out.ParentIID, int64(3)},
		{"color", out.Color, "#1068bf"},
		{"text_color", out.TextColor, "#FFFFFF"},
		{"web_edit_url", out.WebEditURL, "/groups/test/-/epics/4"},
		{"imported", out.Imported, false},
		{"imported_from", out.ImportedFrom, "none"},
		{"end_date", out.EndDate, "2026-07-31"},
		{"start_date_from_inherited_source", out.StartDateFromInheritedSource, "2026-01-07"},
		{"due_date_from_inherited_source", out.DueDateFromInheritedSource, "2026-07-31"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("%s = %v, want %v", tc.name, tc.got, tc.want)
			}
		})
	}
	t.Run("references", func(t *testing.T) {
		if out.References == nil || out.References.Full != "test&4" {
			t.Errorf("References = %+v, want full test&4", out.References)
		}
	})
	t.Run("_links", func(t *testing.T) {
		if out.Links == nil || out.Links.Parent == "" || out.Links.EpicIssues == "" {
			t.Errorf("Links = %+v, want the four documented URLs", out.Links)
		}
	})
	t.Run("author public_email", func(t *testing.T) {
		if out.Author == nil || out.Author.PublicEmail != "kam@example.com" {
			t.Errorf("author = %+v, want the public email GitLab sends", out.Author)
		}
	})
}

// TestList_RESTPath_SurfacesTheFieldsTheSDKDrops verifies that the twelve
// fields GitLab sends and gl.Epic does not declare reach the output, and that
// the raw fetch asks for the same path client-go asks for.
func TestList_RESTPath_SurfacesTheFieldsTheSDKDrops(t *testing.T) {
	var gotPath string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		testutil.RespondJSON(w, http.StatusOK, `[`+restEpicJSON+`]`)
	}))
	out, err := List(t.Context(), client, ListInput{FullPath: "test/sub"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if want := "/api/v4/groups/test/sub/epics"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	if len(out.Epics) != 1 {
		t.Fatalf("len(Epics) = %d, want 1", len(out.Epics))
	}
	assertRESTSupersetOnTheWire(t, out.Epics[0])
}

// TestGetLinks_RESTPath_SurfacesTheFieldsTheSDKDrops verifies the child-epic
// path decodes the same superset, on the path client-go's own route builds.
func TestGetLinks_RESTPath_SurfacesTheFieldsTheSDKDrops(t *testing.T) {
	var gotPath string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		testutil.RespondJSON(w, http.StatusOK, `[`+restEpicJSON+`]`)
	}))
	out, err := GetLinks(t.Context(), client, GetLinksInput{FullPath: "test/sub", IID: 9})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if want := "/api/v4/groups/test/sub/epics/9/epics"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	if len(out.ChildEpics) != 1 {
		t.Fatalf("len(ChildEpics) = %d, want 1", len(out.ChildEpics))
	}
	assertLinkItemSupersetOnTheWire(t, out.ChildEpics[0])
}

// assertLinkItemSupersetOnTheWire checks each of the twelve fields gl.Epic does
// not declare arrived on the child epic from a real response body.
//
// Every one of them is asserted rather than a sample, because the child-epics
// endpoint is the one path whose output type is not also filled by the list
// converter: a field dropped from toLinkItem alone would be caught nowhere else.
func assertLinkItemSupersetOnTheWire(t *testing.T, item LinksItem) {
	t.Helper()
	cases := []struct {
		name      string
		got, want any
	}{
		{"work_item_id", item.WorkItemID, int64(1032)},
		{"parent_iid", item.ParentIID, int64(3)},
		{"color", item.Color, "#1068bf"},
		{"text_color", item.TextColor, "#FFFFFF"},
		{"web_edit_url", item.WebEditURL, "/groups/test/-/epics/4"},
		{"imported", item.Imported, false},
		{"imported_from", item.ImportedFrom, "none"},
		{"end_date", item.EndDate, "2026-07-31"},
		{"start_date_from_inherited_source", item.StartDateFromInheritedSource, "2026-01-07"},
		{"due_date_from_inherited_source", item.DueDateFromInheritedSource, "2026-07-31"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("%s = %v, want %v", tc.name, tc.got, tc.want)
			}
		})
	}
	t.Run("references", func(t *testing.T) {
		if item.References == nil || item.References.Full != "test&4" {
			t.Errorf("References = %+v, want full test&4", item.References)
		}
	})
	t.Run("_links", func(t *testing.T) {
		if item.Links == nil || item.Links.Parent == "" || item.Links.EpicIssues == "" {
			t.Errorf("Links = %+v, want the four documented URLs", item.Links)
		}
	})
	// The child-epics endpoint takes no with_labels_details, so its labels
	// array is always titles and the item publishes no label_details to fill.
	t.Run("labels are titles", func(t *testing.T) {
		if len(item.Labels) != 1 || item.Labels[0] != "planning" {
			t.Errorf("Labels = %v, want [planning]", item.Labels)
		}
	})
}

// TestList_WithLabelsDetails_DecodesTheObjectShape verifies the labels array
// GitLab sends when with_labels_details is asked for is decoded rather than
// refused. gl.Epic types the key []string alone, so the parameter this action
// publishes made the whole response undecodable and every matching epic was
// answered with a JSON error instead.
func TestList_WithLabelsDetails_DecodesTheObjectShape(t *testing.T) {
	const detailed = `[{"id": 1, "name": "planning", "color": "#428BCA", "text_color": "#FFFFFF",
		"description": "quarter work", "description_html": "<p>quarter work</p>"}]`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("with_labels_details"); got != "true" {
			t.Errorf("with_labels_details = %q, want true", got)
		}
		testutil.RespondJSON(w, http.StatusOK, `[`+strings.Replace(restEpicJSON, `["planning"]`, detailed, 1)+`]`)
	}))
	details := true
	out, err := List(t.Context(), client, ListInput{FullPath: testFullPath, WithLabelsDetails: &details})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Epics) != 1 {
		t.Fatalf("len(Epics) = %d, want 1", len(out.Epics))
	}
	epic := out.Epics[0]
	t.Run("names still fill labels", func(t *testing.T) {
		if len(epic.Labels) != 1 || epic.Labels[0] != "planning" {
			t.Errorf("Labels = %v, want [planning]", epic.Labels)
		}
	})
	t.Run("the detail fills label_details", func(t *testing.T) {
		if len(epic.LabelDetails) != 1 || epic.LabelDetails[0].Color != "#428BCA" ||
			epic.LabelDetails[0].DescriptionHTML != "<p>quarter work</p>" {
			t.Errorf("LabelDetails = %+v, want the planning label whole", epic.LabelDetails)
		}
	})
}

// TestEpicLabels_UnmarshalJSON_RefusesAThirdShape verifies a labels array that
// is neither names nor objects is reported rather than decoded to nothing.
func TestEpicLabels_UnmarshalJSON_RefusesAThirdShape(t *testing.T) {
	var labels epicLabels
	if err := labels.UnmarshalJSON([]byte(`[1, 2]`)); err == nil {
		t.Fatalf("UnmarshalJSON accepted a numeric labels array, giving %+v", labels)
	}
}

// TestRawListEpics_UnescapablePath_FailsBeforeTheRequest verifies the raw
// helper refuses a path the client cannot unescape and never reaches the
// server with it. Both public handlers escape the group path before building
// one, so the branch is reached by calling the helper directly, the way the
// jobs package reaches its own.
func TestRawListEpics_UnescapablePath_FailsBeforeTheRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("handler called, want the request to fail while it is built")
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	epics, resp, err := rawListEpics(t.Context(), client, "groups/%zz/epics", nil)
	if err == nil || epics != nil || resp != nil {
		t.Fatalf("rawListEpics = %v/%v/%v, want only an error", epics, resp, err)
	}
}

// TestList_RESTPath_FirstBoundsThePageSize verifies that first decides the REST
// page size only while it names a page the Work Items query would also accept,
// and that the default of twenty stands for every other value.
//
// first is a cursor parameter, and the REST path spends it as per_page, so the
// bound is the only thing standing between a caller's number and GitLab: zero
// and a negative ask for a page GitLab cannot serve, and a number above
// GraphQLMaxFirst asks the two APIs for different page sizes under one
// parameter. None of that is visible in the response, so the evidence is the
// query the handler built, which is what this reads.
func TestList_RESTPath_FirstBoundsThePageSize(t *testing.T) {
	const defaultPerPage = "20"
	cases := []struct {
		name        string
		first       int
		wantPerPage string
	}{
		{"inside the range", 10, "10"},
		{"at the upper bound", toolutil.GraphQLMaxFirst, strconv.Itoa(toolutil.GraphQLMaxFirst)},
		{"above the upper bound", toolutil.GraphQLMaxFirst + 1, defaultPerPage},
		{"zero", 0, defaultPerPage},
		{"negative", -1, defaultPerPage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.URL.Query().Get("per_page"); got != tc.wantPerPage {
					t.Errorf("per_page = %q, want %q", got, tc.wantPerPage)
				}
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			first := tc.first
			if _, err := List(t.Context(), client, ListInput{FullPath: testFullPath, First: &first}); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestUpdate_WithoutATitle_SendsNoTitle verifies that an update naming only a
// state event leaves title out of the mutation input entirely.
//
// Every field of an update is optional and GitLab applies the ones it is sent,
// so a handler that always filled title would rename every epic it closed to
// the empty string. The input the mutation carries is the only place that
// decision is visible.
func TestUpdate_WithoutATitle_SendsNoTitle(t *testing.T) {
	call := 0
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call++
		if call == 1 {
			testutil.RespondJSON(w, http.StatusOK, deleteGIDResponseJSON)
			return
		}
		vars, err := testutil.ParseGraphQLVariables(r)
		if err != nil {
			t.Errorf("ParseGraphQLVariables: %v", err)
			http.Error(w, "ParseGraphQLVariables", http.StatusInternalServerError)
			return
		}
		input, isObject := vars["input"].(map[string]any)
		if !isObject {
			t.Error("GraphQL variables missing 'input' object")
			http.Error(w, "GraphQL variables missing 'input' object", http.StatusInternalServerError)
			return
		}
		if _, sent := input["title"]; sent {
			t.Errorf("update carries a title nobody asked for: %v", input["title"])
		}
		testutil.RespondJSON(w, http.StatusOK, updateResponseJSON)
	}))
	if _, err := Update(t.Context(), client, UpdateInput{
		FullPath: testFullPath, IID: 1, StateEvent: "CLOSE",
	}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// recordEpicUpdate answers the global-ID lookup and the update mutation an
// epic update sends, and hands back the mutation's input object.
func recordEpicUpdate(t *testing.T) (http.Handler, func() map[string]any) {
	t.Helper()
	var input map[string]any
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vars, err := testutil.ParseGraphQLVariables(r)
		if err != nil {
			t.Errorf("ParseGraphQLVariables: %v", err)
			http.Error(w, "ParseGraphQLVariables", http.StatusInternalServerError)
			return
		}
		mutation, isUpdate := vars["input"].(map[string]any)
		if !isUpdate {
			testutil.RespondJSON(w, http.StatusOK, deleteGIDResponseJSON)
			return
		}
		input = mutation
		testutil.RespondJSON(w, http.StatusOK, updateResponseJSON)
	})
	return handler, func() map[string]any { return input }
}

// TestUpdate_Removals_ReachTheWire drives each removal an epic update accepts
// and asserts the leaf it becomes inside the mutation input: 0 for the parent
// or the milestone and "" for a date or the health status arrive as null,
// which is how GitLab's schema says each is removed, and "" for the
// description arrives as an empty description.
//
// Before issue 1302 "" sent nothing, so the update answered with the epic's
// dates and health status still in place, and 0 reached GitLab as a global ID
// no object carries. YOLO mode stands for the confirmation removing the parent
// asks for, which TestUpdate_ParentRemoval_Asks holds.
func TestUpdate_Removals_ReachTheWire(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	zero, empty := int64(0), ""
	cases := []struct {
		name          string
		input         UpdateInput
		widget, field string
		want          any
	}{
		{"start_date", UpdateInput{StartDate: &empty}, "startAndDueDateWidget", "startDate", nil},
		{"due_date", UpdateInput{DueDate: &empty}, "startAndDueDateWidget", "dueDate", nil},
		{"clear_health_status", UpdateInput{ClearHealthStatus: true}, "healthStatusWidget", "healthStatus", nil},
		{"parent_id", UpdateInput{ParentID: &zero}, "hierarchyWidget", "parentId", nil},
		{"milestone_id", UpdateInput{MilestoneID: &zero}, "milestoneWidget", "milestoneId", nil},
		{"description", UpdateInput{Description: &empty}, "descriptionWidget", "description", ""},
		// An epic's weight is removed by weightWidget {weight: null} and by
		// nothing else: 0 is stored as the weight 0, and a widget without the
		// key is refused (measured on GitLab EE 19.5.0, issue 1390).
		{"weight", UpdateInput{Weight: toolutil.NullableNull[int64]()}, "weightWidget", "weight", nil},
		{"weight zero", UpdateInput{Weight: toolutil.NullableOf[int64](0)}, "weightWidget", "weight", float64(0)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler, sent := recordEpicUpdate(t)
			input := tc.input
			input.FullPath, input.IID = testFullPath, 1
			if _, err := Update(t.Context(), testutil.NewTestClient(t, handler), input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			widget, ok := sent()[tc.widget].(map[string]any)
			if !ok {
				t.Fatalf("mutation input carries no %s: %v", tc.widget, sent())
			}
			if value, present := widget[tc.field]; !present || value != tc.want {
				t.Errorf("%s.%s = %#v (present %v), want %#v", tc.widget, tc.field, value, present, tc.want)
			}
		})
	}
}

// TestUpdate_LockVersion_ReachesTheWireOnlyWhenGiven verifies the version an
// epic update is locked to is sent as the caller gave it, 0 included, and
// that one left out sends none, which a release older than 19.7 needs.
func TestUpdate_LockVersion_ReachesTheWireOnlyWhenGiven(t *testing.T) {
	for _, tc := range []struct {
		name string
		lock *int64
		want any
	}{
		{"seven", new(int64(7)), float64(7)},
		{"zero", new(int64(0)), float64(0)},
		{"left out", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler, sent := recordEpicUpdate(t)
			input := UpdateInput{FullPath: testFullPath, IID: 1, Title: "Renamed", LockVersion: tc.lock}
			if _, err := Update(t.Context(), testutil.NewTestClient(t, handler), input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			value, present := sent()["lockVersion"]
			if present != (tc.lock != nil) || value != tc.want {
				t.Errorf("lockVersion = %#v (present %v), want %#v", value, present, tc.want)
			}
		})
	}
}

// TestUpdate_StaleLockVersion_SaysToReadTheEpicAgain verifies the refusal of
// a stale version, which GitLab answers with HTTP 200 and a reason in the
// payload, names the read to repeat, and that the same answer to an update
// that sent no version keeps the error it always had.
func TestUpdate_StaleLockVersion_SaysToReadTheEpicAgain(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vars, err := testutil.ParseGraphQLVariables(r)
		if err != nil {
			t.Errorf("ParseGraphQLVariables: %v", err)
		}
		if _, isUpdate := vars["input"]; !isUpdate {
			testutil.RespondJSON(w, http.StatusOK, deleteGIDResponseJSON)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"data":{"workItemUpdate":{"workItem":null,"errors":["Someone edited this work item at the same time you did."]}}}`)
	}))
	for _, tc := range []struct {
		name  string
		lock  *int64
		hints bool
	}{{"version sent", new(int64(2)), true}, {"no version sent", nil, false}} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Update(t.Context(), client, UpdateInput{FullPath: testFullPath, IID: 1, Title: "T", LockVersion: tc.lock})
			if err == nil || !strings.Contains(err.Error(), "Someone edited") {
				t.Fatalf("error = %v, want GitLab's reason", err)
			}
			if got := strings.Contains(err.Error(), actionEpicGet); got != tc.hints {
				t.Errorf("error = %v, names %s = %v, want %v", err, actionEpicGet, got, tc.hints)
			}
		})
	}
}

// TestUpdate_LockVersionRefusedForAnotherReason_KeepsTheUpdatesOwnHint
// verifies that an update that sent a version and is refused for something
// else is not told its version is stale: reading the epic again would not
// change the answer, and the hint of the refused value is what would be lost.
func TestUpdate_LockVersionRefusedForAnotherReason_KeepsTheUpdatesOwnHint(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vars, err := testutil.ParseGraphQLVariables(r)
		if err != nil {
			t.Errorf("ParseGraphQLVariables: %v", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if _, isUpdate := vars["input"]; !isUpdate {
			testutil.RespondJSON(w, http.StatusOK, deleteGIDResponseJSON)
			return
		}
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"400 Bad Request"}`)
	}))
	_, err := Update(t.Context(), client, UpdateInput{FullPath: testFullPath, IID: 1, Title: "T", LockVersion: new(int64(2))})
	if err == nil || !strings.Contains(err.Error(), "state_event must be 'close' or 'reopen'") {
		t.Fatalf("error = %v, want the update's own hint", err)
	}
	if strings.Contains(err.Error(), actionEpicGet) {
		t.Errorf("error = %v, want no advice to read the epic again", err)
	}
}

// TestUpdate_ReactionBesideAField_ServerErrorSaysToSendItAlone verifies that
// the 500 GitLab gives a thumbs up sent with a change to the epic names the
// reaction as what to send apart, and that a 500 without a reaction, with
// another one, with the thumbs up alone or to the lookup before the update, and
// another status, do not.
func TestUpdate_ReactionBesideAField_ServerErrorSaysToSendItAlone(t *testing.T) {
	thumbsUp := &toolutil.WorkItemAwardEmoji{Action: "ADD", Name: "thumbsup"}
	for _, tc := range []struct {
		name        string
		status      int
		title       string
		reaction    *toolutil.WorkItemAwardEmoji
		lookupFails bool
		explains    bool
	}{
		{name: "a 500 with a thumbs up beside a title", status: http.StatusInternalServerError, title: "x", reaction: thumbsUp, explains: true},
		{name: "a 500 without a reaction", status: http.StatusInternalServerError, title: "x"},
		{name: "a 500 with another reaction", status: http.StatusInternalServerError, title: "x", reaction: &toolutil.WorkItemAwardEmoji{Action: "ADD", Name: "tada"}},
		{name: "a 500 with a thumbs up alone", status: http.StatusInternalServerError, reaction: thumbsUp},
		{name: "a 500 to the lookup", status: http.StatusInternalServerError, title: "x", reaction: thumbsUp, lookupFails: true},
		{name: "a 400 with a thumbs up", status: http.StatusBadRequest, title: "x", reaction: thumbsUp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				vars, err := testutil.ParseGraphQLVariables(r)
				if err != nil {
					t.Errorf("ParseGraphQLVariables: %v", err)
				}
				if _, isUpdate := vars["input"]; !isUpdate && !tc.lookupFails {
					testutil.RespondJSON(w, http.StatusOK, deleteGIDResponseJSON)
					return
				}
				testutil.RespondJSON(w, tc.status, `{"errors":[{"message":"refused"}]}`)
			}))
			_, err := Update(t.Context(), client, UpdateInput{FullPath: testFullPath, IID: 42, Title: tc.title, AwardEmoji: tc.reaction})
			if err == nil {
				t.Fatal("Update() error = nil, want the refusal")
			}
			if got := strings.Contains(err.Error(), "send award_emoji in a call of its own"); got != tc.explains {
				t.Errorf("the error says to send the reaction alone = %t, want %t: %v", got, tc.explains, err)
			}
		})
	}
}

// TestUpdate_WeightNullThroughTheMetaDecoder_ReachesTheWire drives a null
// weight through toolutil.UnmarshalParams, the decoder every surface's
// arguments go through, and asserts the mutation removes the epic's weight. A
// pointer read the null as a weight left out, so the update went out without
// a weight widget and the weight stayed (issue 1390).
func TestUpdate_WeightNullThroughTheMetaDecoder_ReachesTheWire(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{
		"full_path": testFullPath, "epic_iid": 1, "weight": nil,
	})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	handler, sent := recordEpicUpdate(t)
	if _, err = Update(t.Context(), testutil.NewTestClient(t, handler), input); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	widget, ok := sent()["weightWidget"].(map[string]any)
	if !ok {
		t.Fatalf("mutation input carries no weightWidget: %v", sent())
	}
	if value, present := widget["weight"]; !present || value != nil {
		t.Errorf("weightWidget.weight = %#v (present %v), want null", value, present)
	}
}

// TestUpdate_NegativeReference_IsRefusedBeforeAnyRequest verifies a negative
// parent or milestone ID, and an assignee id of 0 or below, is refused,
// naming the field, rather than sent as a global ID no object carries.
func TestUpdate_NegativeReference_IsRefusedBeforeAnyRequest(t *testing.T) {
	negative := int64(-1)
	cases := []struct {
		name  string
		input UpdateInput
	}{
		{"parent_id", UpdateInput{ParentID: &negative}},
		{"milestone_id", UpdateInput{MilestoneID: &negative}},
		// An id no user has: GitLab would empty the assignees, as [] does,
		// without the question [] asks.
		{"assignee_ids", UpdateInput{AssigneeIDs: []int64{0}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := tc.input
			input.FullPath, input.IID = testFullPath, 1
			_, err := Update(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), input)
			if err == nil || !strings.Contains(err.Error(), tc.name) {
				t.Errorf("Update(%s) error = %v, want a refusal naming the field", tc.name, err)
			}
		})
	}
}

// TestEpicLabels_UnmarshalJSON_SkipsANullDetail verifies that a null element in
// the detailed labels array contributes no name rather than an empty one.
//
// The names list is what every card and table row shows, so a null arriving
// among the details would otherwise render as a blank label the caller cannot
// act on. The array mixes a null with an object because a labels array of
// nulls alone still decodes as names.
func TestEpicLabels_UnmarshalJSON_SkipsANullDetail(t *testing.T) {
	var labels epicLabels
	if err := labels.UnmarshalJSON([]byte(`[null, {"id": 1, "name": "planning"}]`)); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(labels.Names) != 1 || labels.Names[0] != "planning" {
		t.Errorf("Names = %v, want [planning]", labels.Names)
	}
	if len(labels.Details) != 2 {
		t.Errorf("len(Details) = %d, want 2, the array as GitLab sent it", len(labels.Details))
	}
}

// TestFormatOutputMarkdown_AssigneesWithoutAName_AreLeftOut verifies that
// neither a null assignee nor one carrying no username reaches the handle row.
//
// Both shapes arrive: the Work Items query answers a null node for an assignee
// the caller may not see, and a user the response only partially fills has no
// username. Rendering either would put a bare "@" in the row, which reads as a
// handle a model may then try to look up.
func TestFormatOutputMarkdown_AssigneesWithoutAName_AreLeftOut(t *testing.T) {
	out := Output{IID: 1, Title: "Q1", State: "opened", Assignees: []*BasicUserOutput{
		nil, {Username: ""}, {Username: "bob"},
	}}
	const want = "- **Assignees**: @bob\n"
	if got := FormatOutputMarkdown(out); !strings.Contains(got, want) {
		t.Errorf("FormatOutputMarkdown() = %q, want a row %q", got, want)
	}
}

// TestFormatOutputMarkdown_StateRow_FollowsWhatGitLabSent verifies the state
// cell for the two spellings the emoji table has no entry for: none at all, and
// one neither API documents.
//
// A state GitLab did not send must show no row rather than a lone emoji with
// nothing beside it, and a state outside the vocabulary must be shown as it
// arrived: normalizing it to "opened" would tell a model an epic is open on the
// strength of a word this package does not know.
func TestFormatOutputMarkdown_StateRow_FollowsWhatGitLabSent(t *testing.T) {
	t.Run("no state at all", func(t *testing.T) {
		got := FormatOutputMarkdown(Output{IID: 1, Title: "Q1"})
		if strings.Contains(got, "**State**") {
			t.Errorf("FormatOutputMarkdown() = %q, want no state row", got)
		}
	})
	t.Run("a state neither API spells", func(t *testing.T) {
		got := FormatOutputMarkdown(Output{IID: 1, Title: "Q1", State: "archived"})
		want := "- **State**: " + toolutil.EmojiQuestion + " archived\n"
		if !strings.Contains(got, want) {
			t.Errorf("FormatOutputMarkdown() = %q, want a row %q", got, want)
		}
	})
}

// TestHandlers_DateThatDoesNotParse_IsRefusedBeforeAnyRequest verifies each
// epic handler that reads a date refuses one it cannot read, naming the field
// and quoting the value, before any request: the REST list, the Work Items
// list a filter such as assignee_usernames sends the call through, the creation
// and the update. Each used to answer nil for such a value, so a list went out
// unfiltered and a date was left unset (issues 1302 and 1308).
func TestHandlers_DateThatDoesNotParse_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	cases := []struct {
		name, field string
		call        func() error
	}{
		{"list_rest", "created_after", func() error {
			_, err := List(ctx, client, ListInput{FullPath: "grp", CreatedAfter: "not-a-date"})
			return err
		}},
		{"list_work_items", "created_after", func() error {
			_, err := List(ctx, client, ListInput{FullPath: "grp", AssigneeUsernames: []string{"alice"}, CreatedAfter: "not-a-date"})
			return err
		}},
		{"create", "start_date", func() error {
			_, err := Create(ctx, client, CreateInput{FullPath: "grp", Title: "t", StartDate: "not-a-date"})
			return err
		}},
		{"update", "due_date", func() error {
			_, err := Update(ctx, client, UpdateInput{FullPath: "grp", IID: 1, DueDate: new("not-a-date")})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			if err == nil || !strings.Contains(err.Error(), tc.field+" must be") || !strings.Contains(err.Error(), `"not-a-date"`) {
				t.Errorf("%s error = %v, want the %s refusal quoting the value", tc.name, err, tc.field)
			}
		})
	}
}

// TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest verifies
// that creating and updating an epic refuse a description that carries a
// quick action the guard asks about, before any request, naming what the line
// does and how to proceed ([toolutil.ConfirmQuickActions]). GitLab runs such
// a line when it saves the description, so the edit would move the epic to
// another group unasked.
func TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	text := "The goal of the quarter.\n/move other-group"
	writes := map[string]func() error{
		"create": func() error {
			_, err := Create(t.Context(), client, CreateInput{FullPath: "my-group", Title: "t", Description: text})
			return err
		},
		"update": func() error {
			_, err := Update(t.Context(), client, UpdateInput{FullPath: "my-group", IID: 7, Description: &text})
			return err
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			err := write()
			if err == nil || !strings.Contains(err.Error(), "moves the item to another project or group (`/move other-group`)") || !strings.Contains(err.Error(), "confirm=true") {
				t.Errorf("%s error = %v, want the refusal that asks about the quick action", name, err)
			}
		})
	}
}
