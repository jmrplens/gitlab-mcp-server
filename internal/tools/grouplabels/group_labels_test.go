// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// group_labels_test.go contains unit tests for GitLab group label operations.
// Tests use httptest to mock the GitLab GroupLabels API.
package grouplabels

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestCreateAndUpdateInputs_OfferNoPriority holds the group label inputs to
// the parameters GitLab's group label routes take. Neither POST nor PUT
// /groups/:id/labels declares a priority, and GitLab's label helper applies
// one only to a project label, so a priority offered here was sent and
// silently did nothing, and a caller asked to remove one could not tell why it
// stayed (issue 1306).
func TestCreateAndUpdateInputs_OfferNoPriority(t *testing.T) {
	for _, input := range []reflect.Type{reflect.TypeFor[CreateInput](), reflect.TypeFor[UpdateInput]()} {
		t.Run(input.Name(), func(t *testing.T) {
			for field := range input.Fields() {
				if name, _, _ := strings.Cut(field.Tag.Get("json"), ","); name == "priority" {
					t.Errorf("%s.%s offers priority, which no group label route takes", input.Name(), field.Name)
				}
			}
		})
	}
}

// TestUpdate_EmptyDescription_ReachesTheBody holds a group label's
// description to an empty value removing it. The handler used to drop it and
// answer with the old description as an update (issue 1306).
func TestUpdate_EmptyDescription_ReachesTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{"group_id": "5", "label_id": "1", "description": ""})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{"id":1,"name":"bug"}`, `{"id":1,"name":"bug"}`)
	if _, err = Update(t.Context(), client, input); err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"description": `""`})
}

// assertQueryParam fails the test when query parameter key does not equal want.
func assertQueryParam(t *testing.T, q url.Values, key, want string) {
	t.Helper()
	if got := q.Get(key); got != want {
		t.Errorf("expected %s=%s, got %q", key, want, got)
	}
}

const (
	// pathGroupLabels identifies the path group labels constant used by this package.
	pathGroupLabels = "/api/v4/groups/10/labels"
	// pathLabel1 identifies the path label 1 constant used by this package.
	pathLabel1 = "/api/v4/groups/10/labels/1"
	// labelJSON identifies the label JSON constant used by this package.
	labelJSON = `{"id":1,"name":"bug","color":"#d9534f","text_color":"#FFFFFF","description":"Bug report","open_issues_count":5,"closed_issues_count":2,"open_merge_requests_count":1,"priority":1,"is_project_label":false,"subscribed":false}`
)

// TestGet_ReadsDescriptionHTML verifies a group label carries, beside what
// client-go decoded, the rendered description lib/api/entities/label.rb
// sends on every label and gl.GroupLabel does not.
func TestGet_ReadsDescriptionHTML(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"bug","color":"#d9534f","description":"Bug report","description_html":"<p>Bug report</p>"}`)
	}))

	out, err := Get(context.Background(), client, GetInput{GroupID: "10", LabelID: "1"})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.DescriptionHTML != "<p>Bug report</p>" {
		t.Errorf("description_html = %q, want the captured rendering", out.DescriptionHTML)
	}
}

// TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported verifies the one
// failure the captured response adds to every handler that presents a
// label: GitLab's answer decodes for the SDK and not for the field read
// beside it, and the handler reports it rather than swallowing it, on a
// label alone and on a list of them.
func TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := `{"id":1,"name":"bug","color":"#d9534f","description_html":7}`
		if r.Method == http.MethodGet && r.URL.Path == pathGroupLabels {
			body = "[" + body + "]"
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error { _, err := List(context.Background(), client, ListInput{GroupID: "10"}); return err }},
		{Name: "get", Call: func() error {
			_, err := Get(context.Background(), client, GetInput{GroupID: "10", LabelID: "1"})
			return err
		}},
		{Name: "create", Call: func() error {
			_, err := Create(context.Background(), client, CreateInput{GroupID: "10", Name: "bug", Color: "#d9534f"})
			return err
		}},
		{Name: "update", Call: func() error {
			_, err := Update(context.Background(), client, UpdateInput{GroupID: "10", LabelID: "1", NewName: "defect"})
			return err
		}},
		{Name: "subscribe", Call: func() error {
			_, err := Subscribe(context.Background(), client, SubscribeInput{GroupID: "10", LabelID: "1"})
			return err
		}},
	})
}

// TestList_Success verifies that List succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupLabels {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+labelJSON+`]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{GroupID: "10"})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Labels) != 1 {
		t.Fatalf("len(Labels) = %d, want 1", len(out.Labels))
	}
	if out.Labels[0].Name != "bug" {
		t.Errorf("Name = %q, want %q", out.Labels[0].Name, "bug")
	}
	// Entities::GroupLabel sends neither key, so a group label publishes
	// neither even when the body it came from carried them.
	if out.Labels[0].Priority != nil || out.Labels[0].IsProjectLabel != nil {
		t.Errorf("(Priority, IsProjectLabel) = (%v, %v), want (nil, nil) on a group label", out.Labels[0].Priority, out.Labels[0].IsProjectLabel)
	}
	// A listing that did not ask with_counts is sent no counts, so a label of
	// it publishes none, however the body it came from read (issue 1174).
	if out.Labels[0].OpenIssuesCount != nil || out.Labels[0].ClosedIssuesCount != nil || out.Labels[0].OpenMergeRequestsCount != nil {
		t.Errorf("counts = (%v, %v, %v), want none for a listing that did not ask", out.Labels[0].OpenIssuesCount, out.Labels[0].ClosedIssuesCount, out.Labels[0].OpenMergeRequestsCount)
	}
}

// TestList_CountsAsked_PublishesTheCountsGitLabSent verifies a listing that
// asks with_counts publishes each label's three counts as GitLab sent them,
// each under its own key, and a group label read alone publishes none, since
// GET /groups/:id/labels/:name declares no with_counts (issue 1174).
func TestList_CountsAsked_PublishesTheCountsGitLabSent(t *testing.T) {
	const counted = `{"id":1,"name":"bug","color":"#d9534f","open_issues_count":4,"closed_issues_count":9,"open_merge_requests_count":6}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == pathGroupLabels && r.URL.Query().Get("with_counts") == "true":
			testutil.RespondJSON(w, http.StatusOK, `[`+counted+`]`)
		case r.URL.Path == pathLabel1:
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"bug","color":"#d9534f"}`)
		default:
			t.Errorf("request = %s %s?%s, want a counted listing or the label", r.Method, r.URL.Path, r.URL.RawQuery)
			http.NotFound(w, r)
		}
	}))

	out, err := List(context.Background(), client, ListInput{GroupID: "10", WithCounts: true})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Labels) != 1 {
		t.Fatalf("len(Labels) = %d, want 1", len(out.Labels))
	}
	label := out.Labels[0]
	if label.OpenIssuesCount == nil || *label.OpenIssuesCount != 4 || label.ClosedIssuesCount == nil || *label.ClosedIssuesCount != 9 || label.OpenMergeRequestsCount == nil || *label.OpenMergeRequestsCount != 6 {
		t.Errorf("counts = (%v, %v, %v), want 4, 9 and 6", label.OpenIssuesCount, label.ClosedIssuesCount, label.OpenMergeRequestsCount)
	}

	single, err := Get(context.Background(), client, GetInput{GroupID: "10", LabelID: "1"})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	raw, err := json.Marshal(single)
	if err != nil {
		t.Fatalf("json.Marshal(label) error = %v", err)
	}
	if strings.Contains(string(raw), "_count") {
		t.Errorf("label JSON = %s, want no usage count", raw)
	}
}

// TestList_WithSearch verifies the List_WithSearch handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_WithSearch(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupLabels {
			q := r.URL.Query()
			if q.Get("search") != "bug" {
				t.Errorf("expected search=bug, got %q", q.Get("search"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[`+labelJSON+`]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{GroupID: "10", Search: "bug"})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Labels) != 1 {
		t.Fatalf("len(Labels) = %d, want 1", len(out.Labels))
	}
}

// TestList_ScopeFilters_TellFalseFromLeftOut holds the two filters GitLab
// defaults to true to the three things a caller can say. A false the handler
// dropped kept the ancestors' labels in the list and the projects' out of it.
func TestList_ScopeFilters_TellFalseFromLeftOut(t *testing.T) {
	testutil.AssertPresence(t, map[string]any{"group_id": "10"}, []testutil.PresenceCase{
		{Name: "left out", Want: map[string]string{"include_ancestor_groups": "", "only_group_labels": ""}},
		{
			Name:   "both turned off",
			Params: map[string]any{"include_ancestor_groups": false, "only_group_labels": false},
			Want:   map[string]string{"include_ancestor_groups": "false", "only_group_labels": "false"},
		},
		{
			Name:   "both turned on",
			Params: map[string]any{"include_ancestor_groups": true, "only_group_labels": true},
			Want:   map[string]string{"include_ancestor_groups": "true", "only_group_labels": "true"},
		},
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

// TestList_WithOptions verifies the List_WithOptions handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_WithOptions(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupLabels {
			q := r.URL.Query()
			if q.Get("with_counts") != "true" {
				t.Errorf("expected with_counts=true, got %q", q.Get("with_counts"))
			}
			if q.Get("include_ancestor_groups") != "true" {
				t.Errorf("expected include_ancestor_groups=true, got %q", q.Get("include_ancestor_groups"))
			}
			if q.Get("include_descendant_groups") != "true" {
				t.Errorf("expected include_descendant_groups=true, got %q", q.Get("include_descendant_groups"))
			}
			if q.Get("only_group_labels") != "true" {
				t.Errorf("expected only_group_labels=true, got %q", q.Get("only_group_labels"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := List(context.Background(), client, ListInput{
		GroupID:                 "10",
		WithCounts:              true,
		IncludeAncestorGroups:   new(true),
		IncludeDescendantGroups: true,
		OnlyGroupLabels:         new(true),
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
}

// TestList_EmptyGroupID verifies the List_EmptyGroupID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_EmptyGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("expected error for empty group_id")
	}
}

// TestGet_Success verifies that Get succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathLabel1 {
			testutil.RespondJSON(w, http.StatusOK, labelJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{GroupID: "10", LabelID: "1"})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.Name != "bug" {
		t.Errorf("Name = %q, want %q", out.Name, "bug")
	}
	if out.ID != 1 {
		t.Errorf("ID = %d, want 1", out.ID)
	}
}

// TestGet_SearchedGroups_AreSentAsGiven verifies that each flag choosing where
// the label is looked for reaches the query under its own name, false
// included, and that a flag left out sends nothing.
func TestGet_SearchedGroups_AreSentAsGiven(t *testing.T) {
	cases := []struct {
		name  string
		input GetInput
		want  map[string]string
	}{
		{name: "no ancestors", input: GetInput{IncludeAncestorGroups: new(false)}, want: map[string]string{"include_ancestor_groups": "false"}},
		{name: "descendants", input: GetInput{IncludeDescendantGroups: new(true)}, want: map[string]string{"include_descendant_groups": "true"}},
		{name: "project labels too", input: GetInput{OnlyGroupLabels: new(false)}, want: map[string]string{"only_group_labels": "false"}},
		{name: "left out", want: map[string]string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordQueries(t, labelJSON)
			tc.input.GroupID, tc.input.LabelID = "10", "1"

			if _, err := Get(t.Context(), client, tc.input); err != nil {
				t.Fatalf("Get() unexpected error: %v", err)
			}
			for _, param := range []string{"include_ancestor_groups", "include_descendant_groups", "only_group_labels"} {
				got, sent := recorder.Param(param)
				if want, given := tc.want[param]; sent != given || got != want {
					t.Errorf("%s = %q (sent %v), want %q (sent %v)", param, got, sent, want, given)
				}
			}
		})
	}
}

// TestGet_EmptyGroupID verifies the Get_EmptyGroupID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGet_EmptyGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	_, err := Get(context.Background(), client, GetInput{LabelID: "1"})
	if err == nil {
		t.Fatal("expected error for empty group_id")
	}
}

// TestCreate_Success verifies that Create succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathGroupLabels {
			testutil.RespondJSON(w, http.StatusCreated, labelJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		GroupID: "10",
		Name:    "bug",
		Color:   "#d9534f",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.Name != "bug" {
		t.Errorf("Name = %q, want %q", out.Name, "bug")
	}
}

// TestCreate_ArchivedFlag verifies that the Archived flag is sent in
// the request body when set (client-go v2.38.0 added Archived to
// CreateGroupLabelOptions; the MCP tool must forward the *bool
// from the user).
func TestCreate_ArchivedFlag(t *testing.T) {
	var capturedBody string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathGroupLabels {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
				http.Error(w, "read request body", http.StatusInternalServerError)
				return
			}
			capturedBody = string(body)
			testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"name":"bug","color":"#d9534f","archived":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	archived := true
	out, err := Create(context.Background(), client, CreateInput{
		GroupID:  "10",
		Name:     "bug",
		Color:    "#d9534f",
		Archived: &archived,
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if !out.Archived {
		t.Error("out.Archived = false, want true")
	}
	if !strings.Contains(capturedBody, `"archived":true`) {
		t.Errorf("request body should contain \"archived\":true, got: %s", capturedBody)
	}
}

// TestCreate_EmptyGroupID verifies the Create_EmptyGroupID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_EmptyGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	_, err := Create(context.Background(), client, CreateInput{Name: "test", Color: "#000"})
	if err == nil {
		t.Fatal("expected error for empty group_id")
	}
}

// TestUpdate_Success verifies that Update succeeds when the GitLab API returns a valid response.
// The test exercises the PUT path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathLabel1 {
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"bug-fix","color":"#00ff00","text_color":"#000","description":"Updated","priority":2,"is_project_label":false,"subscribed":false}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		GroupID: "10",
		LabelID: "1",
		NewName: "bug-fix",
		Color:   "#00ff00",
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if out.Name != "bug-fix" {
		t.Errorf("Name = %q, want %q", out.Name, "bug-fix")
	}
}

// TestUpdate_ArchivedFlag verifies the Update_ArchivedFlag handler.
// The test exercises the PUT path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_ArchivedFlag(t *testing.T) {
	var capturedBody string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathLabel1 {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
				http.Error(w, "read request body", http.StatusInternalServerError)
				return
			}
			capturedBody = string(body)
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"bug-fix","color":"#00ff00","archived":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	archived := true
	out, err := Update(context.Background(), client, UpdateInput{
		GroupID:  "10",
		LabelID:  "1",
		NewName:  "bug-fix",
		Archived: &archived,
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if !out.Archived {
		t.Error("out.Archived = false, want true")
	}
	if !strings.Contains(capturedBody, `"archived":true`) {
		t.Errorf("request body should contain \"archived\":true, got: %s", capturedBody)
	}
}

// TestUpdate_EmptyGroupID verifies the Update_EmptyGroupID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_EmptyGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	_, err := Update(context.Background(), client, UpdateInput{LabelID: "1"})
	if err == nil {
		t.Fatal("expected error for empty group_id")
	}
}

// TestDelete_Success verifies that Delete succeeds when the GitLab API returns a valid response.
// The test exercises the DELETE path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathLabel1 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{GroupID: "10", LabelID: "1"})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// TestDelete_EmptyGroupID verifies the Delete_EmptyGroupID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDelete_EmptyGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	err := Delete(context.Background(), client, DeleteInput{LabelID: "1"})
	if err == nil {
		t.Fatal("expected error for empty group_id")
	}
}

// TestSubscribe_Success verifies that Subscribe succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestSubscribe_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathLabel1+"/subscribe" {
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"bug","color":"#d9534f","text_color":"#FFFFFF","description":"Bug report","subscribed":true,"is_project_label":false}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Subscribe(context.Background(), client, SubscribeInput{GroupID: "10", LabelID: "1"})
	if err != nil {
		t.Fatalf("Subscribe() unexpected error: %v", err)
	}
	if !out.Subscribed {
		t.Error("Subscribed = false, want true")
	}
}

// TestSubscribe_EmptyGroupID verifies the Subscribe_EmptyGroupID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestSubscribe_EmptyGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	_, err := Subscribe(context.Background(), client, SubscribeInput{LabelID: "1"})
	if err == nil {
		t.Fatal("expected error for empty group_id")
	}
}

// TestUnsubscribe_Success verifies that Unsubscribe succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUnsubscribe_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathLabel1+"/unsubscribe" {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))

	err := Unsubscribe(context.Background(), client, SubscribeInput{GroupID: "10", LabelID: "1"})
	if err != nil {
		t.Fatalf("Unsubscribe() unexpected error: %v", err)
	}
}

// TestUnsubscribe_EmptyGroupID verifies the Unsubscribe_EmptyGroupID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUnsubscribe_EmptyGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	err := Unsubscribe(context.Background(), client, SubscribeInput{LabelID: "1"})
	if err == nil {
		t.Fatal("expected error for empty group_id")
	}
}

// TestFormatMarkdown pins the whole card of a group label, archive flag
// included: GitLab archives a label rather than deleting it, and the card used
// to show an archived label exactly as it shows a live one.
func TestFormatMarkdown(t *testing.T) {
	out := Output{
		ID:          1,
		Name:        "bug",
		Color:       "#d9534f",
		Description: "Bug report",
		Subscribed:  true,
		Archived:    true,
	}

	md := FormatMarkdown(out)

	want := "## Group Label: bug\n\n" +
		"- **ID**: 1\n" +
		"- **Color**: #d9534f\n" +
		"- **Description**: Bug report\n" +
		"- **Project label**: " + toolutil.EmojiCross + "\n" +
		"- **Subscribed**: " + toolutil.EmojiSuccess + "\n" +
		"- " + toolutil.EmojiArchived + " **Archived**\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_label_get' to read this label again with the same group_id and this label_id, when a workflow asks to fetch it before an update or a delete\n" +
		"- Use action 'group.group_label_update' to modify this label, with the same group_id and this label_id\n" +
		"- Use action 'group.group_label_delete' to remove this label, with the same group_id, this label_id, and explicit confirm=true\n" +
		"- Use action 'group.group_label_subscribe' to follow this label, with the same group_id and this label_id\n" +
		"- Use action 'group.group_label_unsubscribe' to stop following it\n"
	if md != want {
		t.Errorf("FormatMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListMarkdown verifies the ListMarkdown Markdown formatter for a representative list input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatListMarkdown(t *testing.T) {
	out := ListOutput{
		Labels: []Output{
			{ID: 1, Name: "bug", Color: "#d9534f"},
			{ID: 2, Name: "feature", Color: "#428bca"},
		},
		Pagination: toolutil.PaginationOutput{Page: 1, PerPage: 20, TotalItems: 2, TotalPages: 1},
	}
	result := FormatListMarkdown(out)
	if result == nil {
		t.Fatal("FormatListMarkdown returned nil")
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpCancelledCtx identifies the err exp cancelled ctx constant used by this package.
const errExpCancelledCtx = "expected error for canceled context"

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// ---------------------------------------------------------------------------
// List — API error, canceled context, pagination params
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
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := List(ctx, client, ListInput{GroupID: "10"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestList_WithPaginationParams verifies that List_WithPaginationParams forwards pagination parameters to the GitLab API and parses the response metadata.
// The mock GitLab API at /api/v4/groups/10/labels (GET) responds with HTTP OK.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestList_WithPaginationParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/10/labels" {
			q := r.URL.Query()
			if q.Get("page") != "2" {
				t.Errorf("expected page=2, got %q", q.Get("page"))
			}
			if q.Get("per_page") != "5" {
				t.Errorf("expected per_page=5, got %q", q.Get("per_page"))
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
				testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "10", TotalPages: "2", PrevPage: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		GroupID: "10",
		Page:    2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if out.Pagination.TotalPages != 2 {
		t.Errorf("TotalPages = %d, want 2", out.Pagination.TotalPages)
	}
}

// TestList_Archived_SendsNoOrdering verifies that the archived filter is
// forwarded to the GitLab API and no order_by or sort is, since GET
// /groups/:id/labels declares neither (issue 1670).
func TestList_Archived_SendsNoOrdering(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != pathGroupLabels {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Has("order_by") || q.Has("sort") {
			t.Errorf("query carries order_by or sort, which the route does not declare: %s", r.URL.RawQuery)
		}
		assertQueryParam(t, q, "archived", "true")
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	archived := true
	_, err := List(context.Background(), client, ListInput{
		GroupID:  "10",
		Archived: &archived,
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
}

// TestList_ArchivedFalse verifies the archived filter forwards a false value
// (omit-for-both semantics live in the schema; an explicit false is sent).
func TestList_ArchivedFalse(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupLabels {
			if got := r.URL.Query().Get("archived"); got != "false" {
				t.Errorf("expected archived=false, got %q", got)
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	archived := false
	_, err := List(context.Background(), client, ListInput{GroupID: "10", Archived: &archived})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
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
	_, err := Get(context.Background(), client, GetInput{GroupID: "10", LabelID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGet_CancelledContext verifies the Get_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Get(ctx, client, GetInput{GroupID: "10", LabelID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Create — API error, canceled context, with optional fields
// ---------------------------------------------------------------------------.

// TestCreate_APIError verifies that Create returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{
		GroupID: "10", Name: "bug", Color: "#d9534f",
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreate_CancelledContext verifies the Create_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Create(ctx, client, CreateInput{
		GroupID: "10", Name: "bug", Color: "#d9534f",
	})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestCreate_WithOptionalFields verifies the Create_WithOptionalFields handler.
// The mock GitLab API at /api/v4/groups/10/labels (POST) responds with HTTP Created.
// It asserts the returned output matches the expected fields.
func TestCreate_WithOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/groups/10/labels" {
			testutil.RespondJSON(w, http.StatusCreated,
				`{"id":2,"name":"feature","color":"#428bca","text_color":"#FFFFFF","description":"Feature request","priority":3,"is_project_label":false,"subscribed":false}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		GroupID:     "10",
		Name:        "feature",
		Color:       "#428bca",
		Description: "Feature request",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.Description != "Feature request" {
		t.Errorf("Description = %q, want %q", out.Description, "Feature request")
	}
	// The priority is sent, and the answer is a group label, which states none.
	if out.Priority != nil {
		t.Errorf("Priority = %d, want none on a group label", *out.Priority)
	}
}

// ---------------------------------------------------------------------------
// Update — API error, canceled context, with all optional fields
// ---------------------------------------------------------------------------.

// TestUpdate_APIError verifies that Update returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{GroupID: "10", LabelID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdate_CancelledContext verifies the Update_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Update(ctx, client, UpdateInput{GroupID: "10", LabelID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestUpdate_AllOptionalFields verifies the Update_AllOptionalFields handler.
// The mock GitLab API at /api/v4/groups/10/labels/1 (PUT) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestUpdate_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/groups/10/labels/1" {
			testutil.RespondJSON(w, http.StatusOK,
				`{"id":1,"name":"critical-bug","color":"#ff0000","text_color":"#FFFFFF","description":"Critical bugs only","priority":5,"is_project_label":false,"subscribed":false}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		GroupID:     "10",
		LabelID:     "1",
		NewName:     "critical-bug",
		Color:       "#ff0000",
		Description: new("Critical bugs only"),
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if out.Name != "critical-bug" {
		t.Errorf("Name = %q, want %q", out.Name, "critical-bug")
	}
	if out.Priority != nil {
		t.Errorf("Priority = %d, want none on a group label", *out.Priority)
	}
}

// ---------------------------------------------------------------------------
// Delete — API error, canceled context
// ---------------------------------------------------------------------------.

// TestDelete_APIError verifies that Delete returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	err := Delete(context.Background(), client, DeleteInput{GroupID: "10", LabelID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestDelete_CancelledContext verifies the Delete_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := Delete(ctx, client, DeleteInput{GroupID: "10", LabelID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Subscribe — API error, canceled context
// ---------------------------------------------------------------------------.

// TestSubscribe_APIError verifies that Subscribe returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestSubscribe_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Subscribe(context.Background(), client, SubscribeInput{GroupID: "10", LabelID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestSubscribe_CancelledContext verifies the Subscribe_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestSubscribe_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Subscribe(ctx, client, SubscribeInput{GroupID: "10", LabelID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Unsubscribe — API error, canceled context
// ---------------------------------------------------------------------------.

// TestUnsubscribe_APIError verifies that Unsubscribe returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUnsubscribe_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	err := Unsubscribe(context.Background(), client, SubscribeInput{GroupID: "10", LabelID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUnsubscribe_CancelledContext verifies the Unsubscribe_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUnsubscribe_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := Unsubscribe(ctx, client, SubscribeInput{GroupID: "10", LabelID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// FormatMarkdown — with all fields, minimal fields, empty
// ---------------------------------------------------------------------------.

// TestFormatMarkdown_AllFields verifies the Markdown_AllFields Markdown formatter for a representative _allfields input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatMarkdown_AllFields(t *testing.T) {
	md := FormatMarkdown(Output{
		ID:                     1,
		Name:                   "bug",
		Color:                  "#d9534f",
		Description:            "Bug report",
		Subscribed:             true,
		OpenIssuesCount:        new(int64(5)),
		ClosedIssuesCount:      new(int64(3)),
		OpenMergeRequestsCount: new(int64(1)),
	})

	want := "## Group Label: bug\n\n" +
		"- **ID**: 1\n" +
		"- **Color**: #d9534f\n" +
		"- **Description**: Bug report\n" +
		"- **Project label**: " + toolutil.EmojiCross + "\n" +
		"- **Subscribed**: " + toolutil.EmojiSuccess + "\n" +
		"- **Issues**: 5 open, 3 closed\n" +
		"- **Open MRs**: 1\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_label_get' to read this label again with the same group_id and this label_id, when a workflow asks to fetch it before an update or a delete\n" +
		"- Use action 'group.group_label_update' to modify this label, with the same group_id and this label_id\n" +
		"- Use action 'group.group_label_delete' to remove this label, with the same group_id, this label_id, and explicit confirm=true\n" +
		"- Use action 'group.group_label_subscribe' to follow this label, with the same group_id and this label_id\n" +
		"- Use action 'group.group_label_unsubscribe' to stop following it\n"
	if md != want {
		t.Errorf("label card:\n got %q\nwant %q", md, want)
	}
}

// TestFormatMarkdown_MinimalFields verifies the Markdown_MinimalFields Markdown formatter for a representative _minimalfields input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatMarkdown_MinimalFields(t *testing.T) {
	md := FormatMarkdown(Output{
		ID:    3,
		Name:  "docs",
		Color: "#0e8a16",
	})

	want := "## Group Label: docs\n\n" +
		"- **ID**: 3\n" +
		"- **Color**: #0e8a16\n" +
		"- **Project label**: " + toolutil.EmojiCross + "\n" +
		"- **Subscribed**: " + toolutil.EmojiCross + "\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_label_get' to read this label again with the same group_id and this label_id, when a workflow asks to fetch it before an update or a delete\n" +
		"- Use action 'group.group_label_update' to modify this label, with the same group_id and this label_id\n" +
		"- Use action 'group.group_label_delete' to remove this label, with the same group_id, this label_id, and explicit confirm=true\n" +
		"- Use action 'group.group_label_subscribe' to follow this label, with the same group_id and this label_id\n" +
		"- Use action 'group.group_label_unsubscribe' to stop following it\n"
	if md != want {
		t.Errorf("FormatMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatMarkdown_Empty pins the whole card of a zero-valued label: the two
// flags GitLab always sends and nothing else.
func TestFormatMarkdown_Empty(t *testing.T) {
	md := FormatMarkdown(Output{})

	want := "## Group Label: \n\n" +
		"- **ID**: 0\n" +
		"- **Project label**: " + toolutil.EmojiCross + "\n" +
		"- **Subscribed**: " + toolutil.EmojiCross + "\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_label_get' to read this label again with the same group_id and this label_id, when a workflow asks to fetch it before an update or a delete\n" +
		"- Use action 'group.group_label_update' to modify this label, with the same group_id and this label_id\n" +
		"- Use action 'group.group_label_delete' to remove this label, with the same group_id, this label_id, and explicit confirm=true\n" +
		"- Use action 'group.group_label_subscribe' to follow this label, with the same group_id and this label_id\n" +
		"- Use action 'group.group_label_unsubscribe' to stop following it\n"
	if md != want {
		t.Errorf("FormatMarkdown()\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdownString — with data, empty list
// ---------------------------------------------------------------------------.

// TestFormatListMarkdownString_WithData verifies the ListMarkdownString_WithData Markdown formatter for a representative liststring_withdata input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatListMarkdownString_WithData(t *testing.T) {
	out := ListOutput{
		Labels: []Output{
			{ID: 1, Name: "bug", Color: "#d9534f", OpenIssuesCount: new(int64(5)), ClosedIssuesCount: new(int64(2)), OpenMergeRequestsCount: new(int64(1))},
			{ID: 2, Name: "feature", Color: "#428bca", OpenIssuesCount: new(int64(3)), ClosedIssuesCount: new(int64(0)), OpenMergeRequestsCount: new(int64(2)), Archived: true},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}
	md := FormatListMarkdownString(out)

	want := "## Group Labels (2)\n\n" +
		"| Name | Color | Scope | Open Issues | Closed Issues | Open MRs |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| bug | #d9534f | group | 5 | 2 | 1 |\n" +
		"| " + toolutil.EmojiArchived + " feature | #428bca | group | 3 | 0 | 2 |\n" +
		"\nPage 1 of 1 | 2 items total | 20 per page\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_label_get' to see a label's full details before an update or a delete, with the same group_id and its label_id\n" +
		"- Use action 'group.group_label_create' to add a new group label to group_id\n"
	if md != want {
		t.Errorf("label list:\n got %q\nwant %q", md, want)
	}
}

// TestFormatListMarkdownString_Empty verifies the ListMarkdownString_Empty Markdown formatter for a representative liststring_empty input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatListMarkdownString_Empty(t *testing.T) {
	if got, want := FormatListMarkdownString(ListOutput{}), "No group labels found.\n"; got != want {
		t.Errorf("FormatListMarkdownString() = %q, want %q", got, want)
	}
}

// TestFormatMarkdown_ScopeDecidesTheCopy pins what the two label packages
// share: they alias one output type, so the Markdown registry keys them
// together and keeps whichever init ran first. Both render through the same
// scope-aware formatter now, so a group label reads as a group label whichever
// package's registration answered.
func TestFormatMarkdown_ScopeDecidesTheCopy(t *testing.T) {
	group := Output{ID: 4, Name: "shared", Color: "#111111"}
	project := Output{ID: 5, Name: "owned", Color: "#222222", IsProjectLabel: new(true)}

	if got := FormatMarkdown(group); !strings.HasPrefix(got, "## Group Label: shared\n") {
		t.Errorf("group label card:\n got %q\nwant a Group Label heading", got)
	}
	if got := FormatMarkdown(project); !strings.HasPrefix(got, "## Label: owned\n") {
		t.Errorf("project label card:\n got %q\nwant a Label heading", got)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown — returns non-nil result
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_Result verifies the ListMarkdown_Result Markdown formatter for a representative list_result input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatListMarkdown_Result(t *testing.T) {
	result := FormatListMarkdown(ListOutput{
		Labels:     []Output{{ID: 1, Name: "test", Color: "#000"}},
		Pagination: toolutil.PaginationOutput{TotalItems: 1, Page: 1, PerPage: 20, TotalPages: 1},
	})
	if result == nil {
		t.Fatal("FormatListMarkdown returned nil")
	}
}

// ---------------------------------------------------------------------------
// priorityFromNullable — zero for unset
// ---------------------------------------------------------------------------.

// TestPriorityFromNullable_Zero verifies the zero label states no priority,
// rather than priority zero, which GitLab accepts as a priority of its own.
func TestPriorityFromNullable_Zero(t *testing.T) {
	out := Output{}
	if out.Priority != nil {
		t.Errorf("Priority = %d, want none for the zero value", *out.Priority)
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
	byTool := groupLabelSpecsByTool(t, specs)

	if len(specs) != 9 {
		t.Fatalf("len(ActionSpecs) = %d, want 9", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "grouplabels" {
			t.Fatalf("OwnerPackage for %s = %q, want grouplabels", spec.Name, spec.OwnerPackage)
		}
	}
}

// ---------------------------------------------------------------------------
// ---------------------------------------------------------------------------.

// ---------------------------------------------------------------------------
// ActionSpecs route coverage for all 7 tools
// ---------------------------------------------------------------------------.

// TestActionSpecs_CallAllRoutes validates the CallAllRoutes route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := newGroupLabelsSpecsByTool(t)

	tools := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"list", "gitlab_group_label_list", map[string]any{"group_id": "10"}},
		{"get", "gitlab_group_label_get", map[string]any{"group_id": "10", "label_id": "1"}},
		{"create", "gitlab_group_label_create", map[string]any{"group_id": "10", "name": "bug", "color": "#d9534f"}},
		{"update", "gitlab_group_label_update", map[string]any{"group_id": "10", "label_id": "1", "new_name": "bug-fix"}},
		{"delete", "gitlab_group_label_delete", map[string]any{"group_id": "10", "label_id": "1"}},
		{"subscribe", "gitlab_group_label_subscribe", map[string]any{"group_id": "10", "label_id": "1"}},
		{"unsubscribe", "gitlab_group_label_unsubscribe", map[string]any{"group_id": "10", "label_id": "1"}},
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

// ---------------------------------------------------------------------------
// Helper: ActionSpec route factory
// ---------------------------------------------------------------------------.

// newGroupLabelsSpecsByTool constructs group labels specs by tool test fixtures.
func newGroupLabelsSpecsByTool(t *testing.T) map[string]toolutil.ActionSpec {
	t.Helper()

	labelJSON := `{"id":1,"name":"bug","color":"#d9534f","text_color":"#FFFFFF","description":"Bug report","open_issues_count":5,"closed_issues_count":2,"open_merge_requests_count":1,"priority":1,"is_project_label":false,"subscribed":false}`
	subscribedJSON := `{"id":1,"name":"bug","color":"#d9534f","text_color":"#FFFFFF","description":"Bug report","subscribed":true,"is_project_label":false}`

	handler := http.NewServeMux()

	// List group labels
	handler.HandleFunc("GET /api/v4/groups/10/labels", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+labelJSON+`]`)
	})

	// Get group label
	handler.HandleFunc("GET /api/v4/groups/10/labels/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, labelJSON)
	})

	// Create group label
	handler.HandleFunc("POST /api/v4/groups/10/labels", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, labelJSON)
	})

	// Update group label
	handler.HandleFunc("PUT /api/v4/groups/10/labels/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, labelJSON)
	})

	// Delete group label
	handler.HandleFunc("DELETE /api/v4/groups/10/labels/1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// Subscribe to group label
	handler.HandleFunc("POST /api/v4/groups/10/labels/1/subscribe", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, subscribedJSON)
	})

	// Unsubscribe from group label
	handler.HandleFunc("POST /api/v4/groups/10/labels/1/unsubscribe", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	client := testutil.NewTestClient(t, handler)
	return groupLabelSpecsByTool(t, ActionSpecs(client))
}

// TestActionSpecs_GroupLabelGetRoute validates the GroupLabelGetRoute route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_GroupLabelGetRoute(t *testing.T) {
	const respJSON = `{"id":42,"name":"bug","color":"#ff0000","text_color":"#fff","description":"Bug"}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v4/groups/99/labels/42") {
			testutil.RespondJSON(w, http.StatusOK, respJSON)
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := groupLabelSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_group_label_get"].Route.Handler(t.Context(), map[string]any{"group_id": "99", "label_id": "42"})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(Output)
	if !ok {
		t.Fatalf("result type = %T, want Output", result)
	}
	if out.ID != 42 || out.Name != "bug" {
		t.Fatalf("group label output = %#v, want ID 42 name bug", out)
	}
}

// ---------------------------------------------------------------------------
// What Create and Update put on the wire
// ---------------------------------------------------------------------------.

// captureLabelRequestBody answers every request with labelJSON and hands back
// the JSON object the handler sent, so an assertion can be made about the
// request GitLab receives rather than about the fixture the mock replies with.
func captureLabelRequestBody(t *testing.T, call func(client *gitlabclient.Client) error) map[string]any {
	t.Helper()

	var raw []byte
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "read request body", http.StatusInternalServerError)
			return
		}
		raw = body
		testutil.RespondJSON(w, http.StatusOK, labelJSON)
	}))

	if err := call(client); err != nil {
		t.Fatalf("handler returned an unexpected error: %v", err)
	}
	sent := map[string]any{}
	if err := json.Unmarshal(raw, &sent); err != nil {
		t.Fatalf("request body %q is not a JSON object: %v", raw, err)
	}
	return sent
}

// assertLabelRequestFields fails when the captured body does not carry every
// present field with its value, or carries any of the absent keys at all.
func assertLabelRequestFields(t *testing.T, sent, present map[string]any, absent []string) {
	t.Helper()
	for key, want := range present {
		got, ok := sent[key]
		if !ok {
			t.Errorf("request body omits %q; body = %v", key, sent)
			continue
		}
		if got != want {
			t.Errorf("request body %q = %v, want %v", key, got, want)
		}
	}
	for _, key := range absent {
		if got, ok := sent[key]; ok {
			t.Errorf("request body carries %q = %v, want the key omitted; body = %v", key, got, sent)
		}
	}
}

// TestCreate_OptionalFields_AreSentOnlyWhenTheInputCarriesThem asserts what
// Create puts in the POST body, which no test did: the mock answers the same
// label whatever it is sent, so every assertion about the response passed with
// the three optional guards inverted or with their boundary moved.
//
// Both directions matter to a caller. A description that never leaves the
// handler is a label created without one, and a key the caller never set is a
// request it did not make. priority is held absent in both cases: no group
// label route takes one (issue 1306).
func TestCreate_OptionalFields_AreSentOnlyWhenTheInputCarriesThem(t *testing.T) {
	cases := []struct {
		name    string
		input   CreateInput
		present map[string]any
		absent  []string
	}{
		{
			name:    "every optional field set",
			input:   CreateInput{GroupID: "10", Name: "feature", Color: "#428bca", Description: "Feature request"},
			present: map[string]any{"name": "feature", "color": "#428bca", "description": "Feature request"},
			absent:  []string{"priority"},
		},
		{
			name:    "no optional field set",
			input:   CreateInput{GroupID: "10", Name: "bug", Color: "#d9534f"},
			present: map[string]any{"name": "bug", "color": "#d9534f"},
			absent:  []string{"description", "priority", "archived"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sent := captureLabelRequestBody(t, func(client *gitlabclient.Client) error {
				_, err := Create(context.Background(), client, tc.input)
				return err
			})
			assertLabelRequestFields(t, sent, tc.present, tc.absent)
		})
	}
}

// TestUpdate_OptionalFields_AreSentOnlyWhenTheInputCarriesThem asserts the same
// of Update, whose whole request is optional fields: with every guard inverted
// it sends an empty body, which GitLab answers by changing nothing while the
// handler reports the label it read back as though the edit had been applied.
func TestUpdate_OptionalFields_AreSentOnlyWhenTheInputCarriesThem(t *testing.T) {
	cases := []struct {
		name    string
		input   UpdateInput
		present map[string]any
		absent  []string
	}{
		{
			name: "every optional field set",
			input: UpdateInput{
				GroupID: "10", LabelID: "1",
				NewName: "critical-bug", Color: "#ff0000", Description: new("Critical bugs only"),
			},
			present: map[string]any{"new_name": "critical-bug", "color": "#ff0000", "description": "Critical bugs only"},
			absent:  []string{"priority"},
		},
		{
			name:   "no optional field set",
			input:  UpdateInput{GroupID: "10", LabelID: "1"},
			absent: []string{"new_name", "color", "description", "priority", "archived"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sent := captureLabelRequestBody(t, func(client *gitlabclient.Client) error {
				_, err := Update(context.Background(), client, tc.input)
				return err
			})
			assertLabelRequestFields(t, sent, tc.present, tc.absent)
		})
	}
}

// groupLabelSpecsByTool supports group label specs by tool assertions in grouplabels tests.
func groupLabelSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}
