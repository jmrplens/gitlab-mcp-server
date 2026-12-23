// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// labels_test.go contains unit tests for GitLab label operations.
// Tests use httptest to mock the GitLab Labels API.
package labels

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestUpdate_EmptyDescription_ReachesTheBody holds a label's description to
// an empty value removing it. The handler used to drop it, and GitLab refused
// the update as naming no parameter (issue 1306).
func TestUpdate_EmptyDescription_ReachesTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{"project_id": "42", "label_id": "1", "description": ""})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{"id":1,"name":"bug"}`, `{"id":1,"name":"bug"}`)
	if _, err = Update(t.Context(), client, input); err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"description": `""`})
}

// TestCreate_Priority_TellsZeroFromLeftOut holds a new label's priority to the
// three things a caller can say. GitLab orders by it from 0 up, so 0 is the
// highest priority there is and a label with none is sorted after every label
// that has one, while the handler read 0 as none.
func TestCreate_Priority_TellsZeroFromLeftOut(t *testing.T) {
	testutil.AssertPresence(t, map[string]any{"project_id": "42", "name": "bug", "color": "#d9534f"}, []testutil.PresenceCase{
		{Name: "left out", Want: map[string]string{"priority": ""}},
		{Name: "the highest priority", Params: map[string]any{"priority": 0}, Want: map[string]string{"priority": "0"}},
		{Name: "another priority", Params: map[string]any{"priority": 3}, Want: map[string]string{"priority": "3"}},
	}, func(t *testing.T, params map[string]any) testutil.Carried {
		t.Helper()
		input, err := toolutil.UnmarshalParams[CreateInput](params)
		if err != nil {
			t.Fatalf("UnmarshalParams() error: %v", err)
		}
		client, recorder := testutil.RecordWrites(t, `{}`, `{"id":1,"name":"bug"}`)
		if _, err = Create(t.Context(), client, input); err != nil {
			t.Fatalf("Create() error: %v", err)
		}
		return recorder.Member
	})
}

// TestUpdate_Priority_TellsZeroFromNullAndLeftOut holds an update's priority
// to the four things a caller can say: null is what removes a priority, and 0
// is the highest one, which the handler used to send as the removal.
func TestUpdate_Priority_TellsZeroFromNullAndLeftOut(t *testing.T) {
	testutil.AssertPresence(t, map[string]any{"project_id": "42", "label_id": "1", "new_name": "defect"}, []testutil.PresenceCase{
		{Name: "left out", Want: map[string]string{"priority": ""}},
		{Name: "removed", Params: map[string]any{"priority": nil}, Want: map[string]string{"priority": "null"}},
		{Name: "the highest priority", Params: map[string]any{"priority": 0}, Want: map[string]string{"priority": "0"}},
		{Name: "another priority", Params: map[string]any{"priority": 3}, Want: map[string]string{"priority": "3"}},
	}, func(t *testing.T, params map[string]any) testutil.Carried {
		t.Helper()
		input, err := toolutil.UnmarshalParams[UpdateInput](params)
		if err != nil {
			t.Fatalf("UnmarshalParams() error: %v", err)
		}
		client, recorder := testutil.RecordWrites(t, `{}`, `{"id":1,"name":"defect"}`)
		if _, err = Update(t.Context(), client, input); err != nil {
			t.Fatalf("Update() error: %v", err)
		}
		return recorder.Member
	})
}

// TestList_IncludeAncestorGroups_TellsFalseFromLeftOut holds the ancestor
// filter to the three things a caller can say: GitLab includes the labels of
// the ancestor groups unless it is told false, so a false the handler dropped
// returned them all the same.
func TestList_IncludeAncestorGroups_TellsFalseFromLeftOut(t *testing.T) {
	testutil.AssertPresence(t, map[string]any{"project_id": "42"}, []testutil.PresenceCase{
		{Name: "left out", Want: map[string]string{"include_ancestor_groups": ""}},
		{Name: "the project's own", Params: map[string]any{"include_ancestor_groups": false}, Want: map[string]string{"include_ancestor_groups": "false"}},
		{Name: "with the ancestors", Params: map[string]any{"include_ancestor_groups": true}, Want: map[string]string{"include_ancestor_groups": "true"}},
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

const (
	// pathProjectLabels identifies the path project labels constant used by this package.
	pathProjectLabels = "/api/v4/projects/42/labels"
	// pathLabelBug identifies the path label bug constant used by this package.
	pathLabelBug = "/api/v4/projects/42/labels/bug"
	// labelJSON identifies the label JSON constant used by this package.
	labelJSON = `{"id":1,"name":"bug","color":"#d9534f","text_color":"#FFFFFF","description":"Bug report","open_issues_count":5,"closed_issues_count":2,"open_merge_requests_count":1,"priority":1,"is_project_label":true,"subscribed":false}`
)

// TestLabelGet_ReadsDescriptionHTML verifies a label carries, beside what
// client-go decoded, the rendered description lib/api/entities/label.rb
// sends on every label and gl.Label does not.
func TestLabelGet_ReadsDescriptionHTML(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"bug","color":"#d9534f","description":"Bug report","description_html":"<p>Bug report</p>"}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", LabelID: "bug"})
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
		if r.Method == http.MethodGet && r.URL.Path == pathProjectLabels {
			body = "[" + body + "]"
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error { _, err := List(context.Background(), client, ListInput{ProjectID: "42"}); return err }},
		{Name: "get", Call: func() error {
			_, err := Get(context.Background(), client, GetInput{ProjectID: "42", LabelID: "bug"})
			return err
		}},
		{Name: "create", Call: func() error {
			_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Name: "bug", Color: "#d9534f"})
			return err
		}},
		{Name: "update", Call: func() error {
			_, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", LabelID: "bug", NewName: "defect"})
			return err
		}},
		{Name: "subscribe", Call: func() error {
			_, err := Subscribe(context.Background(), client, SubscribeInput{ProjectID: "42", LabelID: "bug"})
			return err
		}},
	})
}

// labelListAsGitLabAnswers answers a project label listing the way GitLab
// does: two labels, with their usage counts only when the request asked for
// them with with_counts=true, since lib/api/entities/label.rb exposes the
// counts under options[:with_counts] alone.
func labelListAsGitLabAnswers(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != pathProjectLabels {
			t.Errorf("request = %s %s, want GET %s", r.Method, r.URL.Path, pathProjectLabels)
			http.NotFound(w, r)
			return
		}
		bug := `"id":1,"name":"bug","color":"#d9534f","text_color":"#FFFFFF","description":"Bug report","priority":1,"is_project_label":true`
		feature := `"id":2,"name":"feature","color":"#428bca","text_color":"#FFFFFF","description":"New feature request","priority":2,"is_project_label":true`
		if r.URL.Query().Get("with_counts") == "true" {
			bug += `,"open_issues_count":5,"closed_issues_count":2,"open_merge_requests_count":1`
			feature += `,"open_issues_count":3,"closed_issues_count":10,"open_merge_requests_count":4`
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[{`+bug+`},{`+feature+`}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
	})
}

// TestLabelList_Success verifies a listing that did not ask for counts
// publishes the labels GitLab sent and no usage count, which GitLab did not
// send: the SDK reads the absent counts as 0, and publishing those read as
// labels nothing uses (issue 1174).
func TestLabelList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, labelListAsGitLabAnswers(t))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Labels) != 2 {
		t.Fatalf("len(Labels) = %d, want 2", len(out.Labels))
	}
	if out.Labels[0].Name != "bug" {
		t.Errorf("Labels[0].Name = %q, want %q", out.Labels[0].Name, "bug")
	}
	if out.Labels[1].Name != "feature" {
		t.Errorf("Labels[1].Name = %q, want %q", out.Labels[1].Name, "feature")
	}
	for _, label := range out.Labels {
		if label.OpenIssuesCount != nil || label.ClosedIssuesCount != nil || label.OpenMergeRequestsCount != nil {
			t.Errorf("label %q carries counts %v, %v, %v, want none for a listing that did not ask", label.Name, label.OpenIssuesCount, label.ClosedIssuesCount, label.OpenMergeRequestsCount)
		}
	}
	if md := FormatListMarkdownString(out); strings.Contains(md, "Open Issues") {
		t.Errorf("FormatListMarkdownString() = %q, want no count column for a listing that did not ask", md)
	}
}

// TestLabelList_CountsAsked_PublishesTheCountsGitLabSent verifies a listing
// that asks for counts sends with_counts=true and publishes each label's three
// counts as GitLab sent them, each under its own key.
func TestLabelList_CountsAsked_PublishesTheCountsGitLabSent(t *testing.T) {
	client := testutil.NewTestClient(t, labelListAsGitLabAnswers(t))

	out, err := List(context.Background(), client, ListInput{ProjectID: "42", WithCounts: true})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	want := [][]string{{"5", "2", "1"}, {"3", "10", "4"}}
	if len(out.Labels) != len(want) {
		t.Fatalf("len(Labels) = %d, want %d", len(out.Labels), len(want))
	}
	for i, label := range out.Labels {
		if got := spellCounts(label); !slices.Equal(got, want[i]) {
			t.Errorf("label %q counts (open issues, closed issues, open MRs) = %v, want %v", label.Name, got, want[i])
		}
	}
}

// spellCounts spells a label's open issue, closed issue and open merge request
// counts in that order, "none" for one the label does not carry, which
// pointers printed with %v would not show.
func spellCounts(label Output) []string {
	counts := []*int64{label.OpenIssuesCount, label.ClosedIssuesCount, label.OpenMergeRequestsCount}
	spelled := make([]string, len(counts))
	for i, count := range counts {
		if count == nil {
			spelled[i] = "none"
			continue
		}
		spelled[i] = strconv.FormatInt(*count, 10)
	}
	return spelled
}

// TestLabelGet_PublishesNoUsageCount verifies a single label publishes none of
// the three usage counts. GET /projects/:id/labels/:name declares no
// with_counts, so GitLab never sends them there, and the label used to publish
// all three as 0 (issue 1174).
func TestLabelGet_PublishesNoUsageCount(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"bug","color":"#d9534f","description":"Bug report","is_project_label":true}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", LabelID: "bug"})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("json.Marshal(label) error = %v", err)
	}
	if strings.Contains(string(raw), "_count") {
		t.Errorf("label JSON = %s, want no usage count", raw)
	}
}

// TestLabelList_WithSearch verifies LabelList when with search.
func TestLabelList_WithSearch(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectLabels {
			q := r.URL.Query()
			if q.Get("search") != "bug" {
				t.Errorf("expected search=bug, got %q", q.Get("search"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"name":"bug","color":"#d9534f","is_project_label":true}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
		Search:    "bug",
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Labels) != 1 {
		t.Fatalf("len(Labels) = %d, want 1", len(out.Labels))
	}
}

// TestLabelList_SendsNoOrdering verifies that no order_by or sort reaches the
// GitLab Labels API, since GET /projects/:id/labels declares neither (issue
// 1670).
func TestLabelList_SendsNoOrdering(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectLabels {
			q := r.URL.Query()
			if got := q.Get("order_by"); got != "" {
				t.Errorf("order_by = %q, want none: the route declares no order_by", got)
			}
			if got := q.Get("sort"); got != "" {
				t.Errorf("sort = %q, want none: the route declares no sort", got)
			}
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"name":"bug","color":"#d9534f","is_project_label":true}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Labels) != 1 {
		t.Fatalf("len(Labels) = %d, want 1", len(out.Labels))
	}
}

// TestLabelList_Archived_FiltersByTheArchivedState verifies the archived
// filter GET /projects/:id/labels declares: true and false each reach the
// query as given, since false asks for the active labels alone, and an
// omitted filter sends no archived at all, so GitLab lists both.
func TestLabelList_Archived_FiltersByTheArchivedState(t *testing.T) {
	cases := []struct {
		name     string
		archived *bool
		want     string
		sent     bool
	}{
		{name: "archived only", archived: new(true), want: "true", sent: true},
		{name: "active only", archived: new(false), want: "false", sent: true},
		{name: "both", archived: nil, sent: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			var sent bool
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == pathProjectLabels {
					got, sent = r.URL.Query().Get("archived"), r.URL.Query().Has("archived")
					testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"name":"bug","color":"#d9534f","is_project_label":true,"archived":true}]`)
					return
				}
				http.NotFound(w, r)
			}))

			out, err := List(context.Background(), client, ListInput{ProjectID: "42", Archived: tc.archived})
			if err != nil {
				t.Fatalf("List() unexpected error: %v", err)
			}
			if sent != tc.sent || got != tc.want {
				t.Errorf("archived sent = %v as %q, want sent = %v as %q", sent, got, tc.sent, tc.want)
			}
			if len(out.Labels) != 1 {
				t.Errorf("len(Labels) = %d, want 1", len(out.Labels))
			}
		})
	}
}

// TestLabelList_EmptyProjectID verifies LabelList when empty project ID.
func TestLabelList_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("List() expected error for empty project_id, got nil")
	}
}

// TestLabelListServer_Error verifies LabelListServer when error.
func TestLabelListServer_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Internal Server Error"}`)
	}))

	_, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
	})
	if err == nil {
		t.Fatal("List() expected error, got nil")
	}
}

// TestLabelList_CancelledContext verifies LabelList when cancelled context.
func TestLabelList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := List(ctx, client, ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("List() expected error for canceled context, got nil")
	}
}

// TestLabelGet_Success verifies LabelGet when success.
func TestLabelGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathLabelBug {
			testutil.RespondJSON(w, http.StatusOK, labelJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", LabelID: "bug"})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.ID != 1 {
		t.Errorf("out.ID = %d, want 1", out.ID)
	}
	if out.Name != "bug" {
		t.Errorf("out.Name = %q, want %q", out.Name, "bug")
	}
}

// TestLabelGet_IncludeAncestorGroups_IsSentAsGiven verifies that both values
// reach the query, false above all since GitLab reads an absent one as true,
// and that nothing is sent when the caller leaves it out.
func TestLabelGet_IncludeAncestorGroups_IsSentAsGiven(t *testing.T) {
	cases := []struct {
		name  string
		value *bool
		want  string
	}{
		{name: "false", value: new(false), want: "false"},
		{name: "true", value: new(true), want: "true"},
		{name: "left out"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordQueries(t, labelJSON)

			if _, err := Get(t.Context(), client, GetInput{ProjectID: "42", LabelID: "bug", IncludeAncestorGroups: tc.value}); err != nil {
				t.Fatalf("Get() unexpected error: %v", err)
			}
			if got, sent := recorder.Param("include_ancestor_groups"); got != tc.want || sent != (tc.value != nil) {
				t.Errorf("include_ancestor_groups = %q (sent %v), want %q", got, sent, tc.want)
			}
		})
	}
}

// TestLabelGet_NotFound verifies LabelGet when not found.
func TestLabelGet_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{ProjectID: "42", LabelID: "nope"})
	if err == nil {
		t.Fatal("Get() expected error, got nil")
	}
}

// TestLabelCreate_Success verifies LabelCreate when success.
func TestLabelCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathProjectLabels {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":3,"name":"enhancement","color":"#00FF00","description":"Enhancement","is_project_label":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:   "42",
		Name:        "enhancement",
		Color:       "#00FF00",
		Description: "Enhancement",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.Name != "enhancement" {
		t.Errorf("out.Name = %q, want %q", out.Name, "enhancement")
	}
	if out.Color != "#00FF00" {
		t.Errorf("out.Color = %q, want %q", out.Color, "#00FF00")
	}
}

// TestLabelCreate_ArchivedFlag verifies the Archived flag is sent
// in the request body when set. The v2.38.0 client-go addition
// (client-go MR !2913) added Archived to CreateLabelOptions;
// the MCP tool must plumb the user-provided *bool through.
func TestLabelCreate_ArchivedFlag(t *testing.T) {
	var capturedBody string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathProjectLabels {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
				http.Error(w, "read request body", http.StatusInternalServerError)
				return
			}
			capturedBody = string(body)
			testutil.RespondJSON(w, http.StatusCreated, `{"id":3,"name":"enhancement","color":"#00FF00","archived":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	archived := true
	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42",
		Name:      "enhancement",
		Color:     "#00FF00",
		Archived:  &archived,
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if !out.Archived {
		t.Error("out.Archived = false, want true")
	}
	if !strings.Contains(capturedBody, "\"archived\":true") {
		t.Errorf("request body should contain \"archived\":true, got: %s", capturedBody)
	}
}

// TestLabelCreate_OptionalFields_ReachTheBodyOnlyWhenSupplied asserts that each
// optional input of a create is in the request body exactly when the caller
// supplied it. The guard in front of each one is the whole difference between
// "the caller said nothing" and "the caller asked for the zero value", and
// nothing in the response can show which happened: GitLab answers a create with
// the label it made, so a test reading only the answer passes whatever the
// handler sent. A priority of 0 sent for one the caller never named would pin
// the label above every prioritized one in the project.
func TestLabelCreate_OptionalFields_ReachTheBodyOnlyWhenSupplied(t *testing.T) {
	archived := true
	cases := []struct {
		name     string
		input    CreateInput
		contains []string
		omits    []string
	}{
		{
			name:     "every optional field supplied",
			input:    CreateInput{ProjectID: "42", Name: "bug", Color: "#d9534f", Description: "Bug report", Priority: new(int64(5)), Archived: &archived},
			contains: []string{`"description":"Bug report"`, `"priority":5`, `"archived":true`},
		},
		{
			name:  "no optional field supplied",
			input: CreateInput{ProjectID: "42", Name: "bug", Color: "#d9534f"},
			omits: []string{`"description"`, `"priority"`, `"archived"`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var captured string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != pathProjectLabels {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read request body: %v", err)
					http.Error(w, "read request body", http.StatusInternalServerError)
					return
				}
				captured = string(body)
				testutil.RespondJSON(w, http.StatusCreated, labelJSON)
			}))

			if _, err := Create(t.Context(), client, tc.input); err != nil {
				t.Fatalf("Create() unexpected error: %v", err)
			}
			assertRequestBodyFields(t, captured, tc.contains, tc.omits)
		})
	}
}

// TestLabelCreate_RequiredFields_ReachTheBodyUnderTheirOwnKeys asserts that a
// create sends the caller's name as "name" and their color as "color". Nothing
// else here can see the two exchanged: GitLab answers a create with the label it
// made, so every test reading the answer back is reading the mock's own fixture,
// and swapping the two assignments leaves the whole suite green while the label
// GitLab is asked for is named after its color.
func TestLabelCreate_RequiredFields_ReachTheBodyUnderTheirOwnKeys(t *testing.T) {
	var captured string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != pathProjectLabels {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "read request body", http.StatusInternalServerError)
			return
		}
		captured = string(body)
		testutil.RespondJSON(w, http.StatusCreated, labelJSON)
	}))

	if _, err := Create(t.Context(), client, CreateInput{ProjectID: "42", Name: "bug", Color: "#d9534f"}); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	assertRequestBodyFields(t, captured, []string{`"name":"bug"`, `"color":"#d9534f"`}, nil)
}

// TestLabelCreate_MissingProject verifies LabelCreate when missing project.
func TestLabelCreate_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{Name: "test", Color: "#000"})
	if err == nil {
		t.Fatal("Create() expected error for empty project_id, got nil")
	}
}

// TestLabelUpdate_Success verifies LabelUpdate when success.
func TestLabelUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathLabelBug {
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"critical-bug","color":"#FF0000","description":"Critical","is_project_label":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "42",
		LabelID:   "bug",
		NewName:   "critical-bug",
		Color:     "#FF0000",
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if out.Name != "critical-bug" {
		t.Errorf("out.Name = %q, want %q", out.Name, "critical-bug")
	}
}

// TestLabelUpdate_ArchivedFlag verifies the Archived flag is sent
// in the request body when set, and that the response's Archived
// field surfaces in the output (covers both the v2.38.0 read
// field and the v2.38.0 write field on UpdateLabelOptions).
func TestLabelUpdate_ArchivedFlag(t *testing.T) {
	var capturedBody string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathLabelBug {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
				http.Error(w, "read request body", http.StatusInternalServerError)
				return
			}
			capturedBody = string(body)
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"critical-bug","color":"#FF0000","archived":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	archived := true
	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "42",
		LabelID:   "bug",
		NewName:   "critical-bug",
		Archived:  &archived,
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if !out.Archived {
		t.Error("out.Archived = false, want true")
	}
	if !strings.Contains(capturedBody, "\"archived\":true") {
		t.Errorf("request body should contain \"archived\":true, got: %s", capturedBody)
	}
}

// TestLabelUpdate_NameBodyField verifies that the optional Name field is
// sent in the update request body when supplied (alternative label selector
// mirroring v2.UpdateLabelOptions.Name).
func TestLabelUpdate_NameBodyField(t *testing.T) {
	var capturedBody string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathLabelBug {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
				http.Error(w, "read request body", http.StatusInternalServerError)
				return
			}
			capturedBody = string(body)
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"bug","color":"#00FF00","is_project_label":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "42",
		LabelID:   "bug",
		Name:      "bug",
		Color:     "#00FF00",
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if !strings.Contains(capturedBody, "\"name\":\"bug\"") {
		t.Errorf("request body should contain \"name\":\"bug\", got: %s", capturedBody)
	}
}

// TestLabelUpdate_NegativePriority_IsRefusedWithoutReachingGitLab verifies that
// a priority below zero is a parameter error rather than a removal.
//
// Null is the removal the schema documents, and a negative is no priority
// GitLab accepts: the refusal says what a caller may pass instead. The request
// count is what the test asserts alongside the message, because a refusal that
// still reaches GitLab is not a refusal.
func TestLabelUpdate_NegativePriority_IsRefusedWithoutReachingGitLab(t *testing.T) {
	var requests int
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"bug"}`)
	}))

	_, err := Update(t.Context(), client, UpdateInput{ProjectID: "42", LabelID: "bug", Priority: toolutil.NullableOf(int64(-1))})

	if err == nil {
		t.Fatal("Update() error = nil, want a negative priority refused")
	}
	if !strings.Contains(err.Error(), "priority must be zero or greater") {
		t.Errorf("Update() error = %v, want it to say what a caller may pass", err)
	}
	if requests != 0 {
		t.Errorf("GitLab was asked %d time(s); a refused parameter must not reach it", requests)
	}
}

// TestLabelUpdate_OptionalFields_ReachTheBodyOnlyWhenSupplied asserts that an
// update carries exactly the fields the caller named. It matters more here than
// on a create, because GitLab applies what an update sends and leaves the rest
// alone: a guard that let an unsupplied field through would send the Go zero and
// blank the label's description or rename it to the empty string, and the answer
// a test reads back would still be a label. What null and 0 do to the priority
// is [TestUpdate_Priority_TellsZeroFromNullAndLeftOut].
func TestLabelUpdate_OptionalFields_ReachTheBodyOnlyWhenSupplied(t *testing.T) {
	archived := true
	cases := []struct {
		name     string
		input    UpdateInput
		contains []string
		omits    []string
	}{
		{
			name: "every optional field supplied",
			input: UpdateInput{
				ProjectID: "42", LabelID: "bug", Name: "bug", NewName: "defect",
				Color: "#00FF00", Description: new("Bug report"), Priority: toolutil.NullableOf(int64(5)), Archived: &archived,
			},
			contains: []string{
				`"name":"bug"`, `"new_name":"defect"`, `"color":"#00FF00"`,
				`"description":"Bug report"`, `"priority":5`, `"archived":true`,
			},
		},
		{
			name:     "only the new name supplied",
			input:    UpdateInput{ProjectID: "42", LabelID: "bug", NewName: "defect"},
			contains: []string{`"new_name":"defect"`},
			omits:    []string{`"name"`, `"color"`, `"description"`, `"priority"`, `"archived"`},
		},
		{
			name:     "priority unset leaves the label's own priority alone",
			input:    UpdateInput{ProjectID: "42", LabelID: "bug", NewName: "defect"},
			contains: []string{`"new_name":"defect"`},
			omits:    []string{`"priority"`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var captured string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPut || r.URL.Path != pathLabelBug {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read request body: %v", err)
					http.Error(w, "read request body", http.StatusInternalServerError)
					return
				}
				captured = string(body)
				testutil.RespondJSON(w, http.StatusOK, labelJSON)
			}))

			if _, err := Update(t.Context(), client, tc.input); err != nil {
				t.Fatalf("Update() unexpected error: %v", err)
			}
			assertRequestBodyFields(t, captured, tc.contains, tc.omits)
		})
	}
}

// assertRequestBodyFields holds one captured request body to the JSON fields it
// must carry and to the ones it must leave out, naming the whole body when it
// disagrees so the reader sees what was sent rather than which check failed.
func assertRequestBodyFields(t *testing.T, body string, contains, omits []string) {
	t.Helper()
	for _, want := range contains {
		if !strings.Contains(body, want) {
			t.Errorf("request body = %s, want it to carry %s", body, want)
		}
	}
	for _, unwanted := range omits {
		if strings.Contains(body, unwanted) {
			t.Errorf("request body = %s, want it to leave out %s", body, unwanted)
		}
	}
}

// TestLabelUpdate_NotFound verifies LabelUpdate when not found.
func TestLabelUpdate_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", LabelID: "nope", NewName: "x"})
	if err == nil {
		t.Fatal("Update() expected error, got nil")
	}
}

// TestLabelDelete_Success verifies LabelDelete when success.
func TestLabelDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathLabelBug {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", LabelID: "bug"})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// TestLabelDelete_NameBodyField verifies that the optional Name field is
// forwarded as the name query parameter when supplied (alternative label
// selector mirroring v2.DeleteLabelOptions.Name).
func TestLabelDelete_NameBodyField(t *testing.T) {
	var capturedQuery string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathLabelBug {
			capturedQuery = r.URL.RawQuery
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", LabelID: "bug", Name: "bug"})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
	if !strings.Contains(capturedQuery, "name=bug") {
		t.Errorf("request query should contain name=bug, got: %s", capturedQuery)
	}
}

// recordedLabelRequest is what a mock saw of the one request a label handler
// sent: its method, its path, its query and its body.
type recordedLabelRequest struct {
	method, path, query, body string
	count                     int
}

// labelRecorder answers every request with the label JSON given and records
// what it saw, so a test can assert which of GitLab's two label routes a
// handler chose.
func labelRecorder(t *testing.T, status int, response string) (*gitlabclient.Client, *recordedLabelRequest) {
	t.Helper()
	seen := &recordedLabelRequest{}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "read request body", http.StatusInternalServerError)
			return
		}
		seen.method, seen.path, seen.query, seen.body = r.Method, r.URL.Path, r.URL.RawQuery, string(raw)
		seen.count++
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, response)
	}))
	return client, seen
}

// TestLabelUpdate_ByNameAlone_TakesTheNamedRoute asserts that a label
// selected by name with no label_id is updated through PUT
// /projects/:id/labels/:name, the route GitLab documents and describes as
// taking the name or the id of the label. The collection route PUT
// /projects/:id/labels also takes a name, and is deprecated since GitLab 12.4
// (lib/api/labels.rb) and absent from doc/api/labels.md, so a caller who
// selects by name is sent where one selecting by ID already goes. The handler
// used to put an empty label_id in the path, which is a request for no label
// at all.
func TestLabelUpdate_ByNameAlone_TakesTheNamedRoute(t *testing.T) {
	client, seen := labelRecorder(t, http.StatusOK, `{"id":1,"name":"defect","color":"#00FF00","is_project_label":true}`)

	if _, err := Update(t.Context(), client, UpdateInput{ProjectID: "42", Name: "bug", NewName: "defect"}); err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if seen.method != http.MethodPut || seen.path != pathLabelBug {
		t.Errorf("request = %s %s, want PUT %s", seen.method, seen.path, pathLabelBug)
	}
}

// TestLabelDelete_ByNameAlone_TakesTheNamedRoute asserts the same of a
// delete: a label selected by name alone is deleted through DELETE
// /projects/:id/labels/:name rather than the deprecated collection route.
func TestLabelDelete_ByNameAlone_TakesTheNamedRoute(t *testing.T) {
	client, seen := labelRecorder(t, http.StatusNoContent, "")

	if err := Delete(t.Context(), client, DeleteInput{ProjectID: "42", Name: "bug"}); err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
	if seen.method != http.MethodDelete || seen.path != pathLabelBug {
		t.Errorf("request = %s %s, want DELETE %s", seen.method, seen.path, pathLabelBug)
	}
}

// TestLabelSelectors_LabelIDBesideName_AddressesTheLabelID asserts that a
// call naming both selectors addresses the label label_id names: the path is
// what GitLab reads on the named route, so label_id is the one the path
// carries, and the name goes where client-go's option puts it.
func TestLabelSelectors_LabelIDBesideName_AddressesTheLabelID(t *testing.T) {
	client, seen := labelRecorder(t, http.StatusNoContent, "")

	if err := Delete(t.Context(), client, DeleteInput{ProjectID: "42", LabelID: "7", Name: "bug"}); err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
	if want := "/api/v4/projects/42/labels/7"; seen.path != want {
		t.Errorf("request path = %s, want %s", seen.path, want)
	}
}

// TestLabelSelectors_NeitherGiven_AreRefusedWithoutReachingGitLab asserts
// that an update or a delete naming neither label_id nor name is refused
// before any request, with a message naming both, since GitLab requires
// exactly one of them and the call would otherwise go out naming no label.
func TestLabelSelectors_NeitherGiven_AreRefusedWithoutReachingGitLab(t *testing.T) {
	client, seen := labelRecorder(t, http.StatusOK, `{}`)

	_, updateErr := Update(t.Context(), client, UpdateInput{ProjectID: "42", Color: "#00FF00"})
	deleteErr := Delete(t.Context(), client, DeleteInput{ProjectID: "42"})
	for name, err := range map[string]error{"update": updateErr, "delete": deleteErr} {
		t.Run(name, func(t *testing.T) {
			if err == nil || !strings.Contains(err.Error(), "label_id or name") {
				t.Errorf("error = %v, want one naming label_id or name", err)
			}
		})
	}
	if seen.count != 0 {
		t.Errorf("requests sent = %d, want 0", seen.count)
	}
}

// TestActionSpecs_LabelSelectors_RequireLabelIDOrName asserts the schema of
// both actions says what the handlers need of the two selectors, one of which
// fills the path GitLab requires: neither is required on its own and one of
// them is (an anyOf), which a required list cannot express.
func TestActionSpecs_LabelSelectors_RequireLabelIDOrName(t *testing.T) {
	byTool := labelSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())))
	for _, tool := range []string{"gitlab_label_update", "gitlab_label_delete"} {
		t.Run(tool, func(t *testing.T) {
			schema := byTool[tool].Route.InputSchema
			if slices.Contains(schemaRequiredNames(schema), "label_id") {
				t.Errorf("required = %v, want label_id left to the anyOf", schemaRequiredNames(schema))
			}
			raw, err := json.Marshal(schema["anyOf"])
			if err != nil {
				t.Fatalf("marshal anyOf: %v", err)
			}
			if string(raw) != `[{"required":["label_id"]},{"required":["name"]}]` {
				t.Errorf("anyOf = %s, want label_id or name", raw)
			}
		})
	}
}

// schemaRequiredNames returns the names a schema's required list holds,
// whichever of the two slice types it is kept in.
func schemaRequiredNames(schema map[string]any) []string {
	switch required := schema["required"].(type) {
	case []string:
		return required
	case []any:
		names := make([]string, 0, len(required))
		for _, raw := range required {
			if name, ok := raw.(string); ok {
				names = append(names, name)
			}
		}
		return names
	}
	return nil
}

// TestLabelDelete_NotFound verifies LabelDelete when not found.
func TestLabelDelete_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", LabelID: "nope"})
	if err == nil {
		t.Fatal("Delete() expected error, got nil")
	}
}

// TestLabelSubscribe_Success verifies LabelSubscribe when success.
func TestLabelSubscribe_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/labels/1/subscribe" {
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"bug","color":"#d9534f","subscribed":true,"is_project_label":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Subscribe(context.Background(), client, SubscribeInput{ProjectID: "42", LabelID: "1"})
	if err != nil {
		t.Fatalf("Subscribe() unexpected error: %v", err)
	}
	if !out.Subscribed {
		t.Error("out.Subscribed = false, want true")
	}
}

// TestLabelSubscribe_Error verifies LabelSubscribe when error.
func TestLabelSubscribe_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := Subscribe(context.Background(), client, SubscribeInput{ProjectID: "42", LabelID: "999"})
	if err == nil {
		t.Fatal("Subscribe() expected error, got nil")
	}
}

// TestLabelUnsubscribe_Success verifies LabelUnsubscribe when success.
func TestLabelUnsubscribe_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/labels/1/unsubscribe" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Unsubscribe(context.Background(), client, SubscribeInput{ProjectID: "42", LabelID: "1"})
	if err != nil {
		t.Fatalf("Unsubscribe() unexpected error: %v", err)
	}
}

// TestLabelUnsubscribe_Error verifies LabelUnsubscribe when error.
func TestLabelUnsubscribe_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	err := Unsubscribe(context.Background(), client, SubscribeInput{ProjectID: "42", LabelID: "999"})
	if err == nil {
		t.Fatal("Unsubscribe() expected error, got nil")
	}
}

// TestLabelPromote_Success verifies LabelPromote when success.
func TestLabelPromote_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/42/labels/1/promote" {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))

	err := Promote(context.Background(), client, PromoteInput{ProjectID: "42", LabelID: "1"})
	if err != nil {
		t.Fatalf("Promote() unexpected error: %v", err)
	}
}

// TestLabelPromote_Error verifies LabelPromote when error.
func TestLabelPromote_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	err := Promote(context.Background(), client, PromoteInput{ProjectID: "42", LabelID: "999"})
	if err == nil {
		t.Fatal("Promote() expected error, got nil")
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// ---------------------------------------------------------------------------
// JSON fixtures
// ---------------------------------------------------------------------------.

const (
	// errProjectIDRequired identifies the err project ID required constant used by this package.
	errProjectIDRequired = "project_id is required"
	// errExpectedErr identifies the err expected err constant used by this package.
	errExpectedErr = "expected error"
	// errExpCancelledCtx identifies the err exp cancelled ctx constant used by this package.
	errExpCancelledCtx = "expected error for canceled context"
	// fmtUnexpErr identifies the fmt unexp err constant used by this package.
	fmtUnexpErr = "unexpected error: %v"
	// covLabelJSON identifies the cov label JSON constant used by this package.
	covLabelJSON = `{"id":1,"name":"bug","color":"#d9534f","text_color":"#FFFFFF","description":"Bug report","open_issues_count":5,"closed_issues_count":2,"open_merge_requests_count":1,"priority":1,"is_project_label":true,"subscribed":false}`
	// covLabelListJSON identifies the cov label list JSON constant used by this package.
	covLabelListJSON = `[` + covLabelJSON + `]`
	// covLabelWithPriJSON identifies the cov label with pri JSON constant used by this package.
	covLabelWithPriJSON = `{"id":3,"name":"critical","color":"#FF0000","text_color":"#000","description":"Critical","priority":5,"is_project_label":true}`
)

// ---------------------------------------------------------------------------
// List — additional coverage
// ---------------------------------------------------------------------------.

// TestList_WithCounts verifies List when with counts.
func TestList_WithCounts(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("with_counts") != "true" {
			t.Errorf("expected with_counts=true, got %q", r.URL.Query().Get("with_counts"))
		}
		testutil.RespondJSON(w, http.StatusOK, covLabelListJSON)
	}))
	_, err := List(context.Background(), client, ListInput{ProjectID: "42", WithCounts: true})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestList_IncludeAncestorGroups verifies List when include ancestor groups.
func TestList_IncludeAncestorGroups(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("include_ancestor_groups") != "true" {
			t.Errorf("expected include_ancestor_groups=true, got %q", r.URL.Query().Get("include_ancestor_groups"))
		}
		testutil.RespondJSON(w, http.StatusOK, covLabelListJSON)
	}))
	_, err := List(context.Background(), client, ListInput{ProjectID: "42", IncludeAncestorGroups: new(true)})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestList_WithPagination verifies List when with pagination.
func TestList_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "2" {
			t.Errorf("expected page=2, got %q", r.URL.Query().Get("page"))
		}
		if r.URL.Query().Get("per_page") != "5" {
			t.Errorf("expected per_page=5, got %q", r.URL.Query().Get("per_page"))
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, covLabelListJSON,
			testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "10", TotalPages: "2"})
	}))
	out, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
		Page:      2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.Page != 2 {
		t.Errorf("expected page 2, got %d", out.Pagination.Page)
	}
}

// ---------------------------------------------------------------------------
// Get — additional coverage
// ---------------------------------------------------------------------------.

// TestGet_CancelledContext verifies Get when cancelled context.
func TestGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Get(ctx, client, GetInput{ProjectID: "42", LabelID: "bug"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestGet_MissingProjectID verifies Get when missing project ID.
func TestGet_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	_, err := Get(context.Background(), client, GetInput{LabelID: "bug"})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf("expected project_id required error, got %v", err)
	}
}

// TestGet_ServerError verifies Get when server error.
func TestGet_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	_, err := Get(context.Background(), client, GetInput{ProjectID: "42", LabelID: "bug"})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// ---------------------------------------------------------------------------
// Create — additional coverage
// ---------------------------------------------------------------------------.

// TestCreate_WithPriority verifies Create when with priority.
func TestCreate_WithPriority(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, covLabelWithPriJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42", Name: "critical", Color: "#FF0000", Description: "Critical", Priority: new(int64(5)),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Priority == nil || *out.Priority != 5 {
		t.Errorf("priority = %v, want 5", out.Priority)
	}
}

// TestCreate_ServerError verifies Create when server error.
func TestCreate_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Name: "x", Color: "#000"})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestCreate_CancelledContext verifies Create when cancelled context.
func TestCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Create(ctx, client, CreateInput{ProjectID: "42", Name: "x", Color: "#000"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Update — additional coverage
// ---------------------------------------------------------------------------.

// TestUpdate_WithDescAndPriority verifies Update when with desc and priority.
func TestUpdate_WithDescAndPriority(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			testutil.RespondJSON(w, http.StatusOK, covLabelWithPriJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "42", LabelID: "bug", Description: new("Critical"), Priority: toolutil.NullableOf(int64(5)),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Priority == nil || *out.Priority != 5 {
		t.Errorf("priority = %v, want 5", out.Priority)
	}
}

// TestUpdate_MissingProjectID verifies Update when missing project ID.
func TestUpdate_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	_, err := Update(context.Background(), client, UpdateInput{LabelID: "bug", NewName: "x"})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf("expected project_id required, got %v", err)
	}
}

// TestUpdate_ServerError verifies Update when server error.
func TestUpdate_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", LabelID: "bug", NewName: "x"})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestUpdate_CancelledContext verifies Update when cancelled context.
func TestUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Update(ctx, client, UpdateInput{ProjectID: "42", LabelID: "bug", NewName: "x"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Delete — additional coverage
// ---------------------------------------------------------------------------.

// TestDelete_MissingProjectID verifies Delete when missing project ID.
func TestDelete_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	err := Delete(context.Background(), client, DeleteInput{LabelID: "bug"})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf("expected project_id required, got %v", err)
	}
}

// TestDelete_ServerError verifies Delete when server error.
func TestDelete_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", LabelID: "bug"})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestDelete_CancelledContext verifies Delete when cancelled context.
func TestDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	err := Delete(ctx, client, DeleteInput{ProjectID: "42", LabelID: "bug"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Subscribe — additional coverage
// ---------------------------------------------------------------------------.

// TestSubscribe_MissingProjectID verifies Subscribe when missing project ID.
func TestSubscribe_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	_, err := Subscribe(context.Background(), client, SubscribeInput{LabelID: "1"})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf("expected project_id required, got %v", err)
	}
}

// TestSubscribe_CancelledContext verifies Subscribe when cancelled context.
func TestSubscribe_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Subscribe(ctx, client, SubscribeInput{ProjectID: "42", LabelID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Unsubscribe — additional coverage
// ---------------------------------------------------------------------------.

// TestUnsubscribe_MissingProjectID verifies Unsubscribe when missing project ID.
func TestUnsubscribe_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	err := Unsubscribe(context.Background(), client, SubscribeInput{LabelID: "1"})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf("expected project_id required, got %v", err)
	}
}

// TestUnsubscribe_CancelledContext verifies Unsubscribe when cancelled context.
func TestUnsubscribe_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	err := Unsubscribe(ctx, client, SubscribeInput{ProjectID: "42", LabelID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Promote — additional coverage
// ---------------------------------------------------------------------------.

// TestPromote_MissingProjectID verifies Promote when missing project ID.
func TestPromote_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	err := Promote(context.Background(), client, PromoteInput{LabelID: "1"})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf("expected project_id required, got %v", err)
	}
}

// TestPromote_CancelledContext verifies Promote when cancelled context.
func TestPromote_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	err := Promote(ctx, client, PromoteInput{ProjectID: "42", LabelID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Formatters — additional coverage
// ---------------------------------------------------------------------------.

// TestFormatMarkdown_AllFields pins the whole project label card, the archive
// flag included: GitLab archives a label rather than deleting it, and the card
// used to show an archived label exactly as it shows a live one.
func TestFormatMarkdown_AllFields(t *testing.T) {
	o := Output{
		ID: 1, Name: "bug", Color: "#d9534f", Description: "Bug report",
		Priority: new(int64(3)), IsProjectLabel: new(true), Subscribed: true, Archived: true,
		OpenIssuesCount: new(int64(5)), ClosedIssuesCount: new(int64(2)), OpenMergeRequestsCount: new(int64(1)),
	}

	md := FormatMarkdown(o)

	want := "## Label: bug\n\n" +
		"- **ID**: 1\n" +
		"- **Color**: #d9534f\n" +
		"- **Description**: Bug report\n" +
		"- **Priority**: 3\n" +
		"- **Project label**: " + toolutil.EmojiSuccess + "\n" +
		"- **Subscribed**: " + toolutil.EmojiSuccess + "\n" +
		"- " + toolutil.EmojiArchived + " **Archived**\n" +
		"- **Issues**: 5 open, 2 closed\n" +
		"- **Open MRs**: 1\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'project.label_update' to change the label's name, color, or description\n" +
		"- Use action 'project.label_delete' to remove this label\n"
	if md != want {
		t.Errorf("FormatMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatMarkdown_Minimal pins the whole card of a label GitLab sent
// nothing optional for: no priority, counter or archive row is written.
func TestFormatMarkdown_Minimal(t *testing.T) {
	md := FormatMarkdown(Output{ID: 2, Name: "wontfix", Color: "#000", IsProjectLabel: new(true)})

	want := "## Label: wontfix\n\n" +
		"- **ID**: 2\n" +
		"- **Color**: #000\n" +
		"- **Project label**: " + toolutil.EmojiSuccess + "\n" +
		"- **Subscribed**: " + toolutil.EmojiCross + "\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'project.label_update' to change the label's name, color, or description\n" +
		"- Use action 'project.label_delete' to remove this label\n"
	if md != want {
		t.Errorf("FormatMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatMarkdown_InheritedGroupLabelKeepsItsScope pins the scope rule: a
// project's label list carries the group labels the project inherits, and a
// card for one of those must not name the project actions that cannot touch
// it. Both label packages register this same rendering for the one output type
// they share.
func TestFormatMarkdown_InheritedGroupLabelKeepsItsScope(t *testing.T) {
	md := FormatMarkdown(Output{ID: 9, Name: "inherited", Color: "#abcdef"})

	want := "## Group Label: inherited\n\n" +
		"- **ID**: 9\n" +
		"- **Color**: #abcdef\n" +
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

// TestFormatListMarkdownString_Empty pins the whole render of a project with
// no labels: one sentence and nothing else.
func TestFormatListMarkdownString_Empty(t *testing.T) {
	if got, want := FormatListMarkdownString(ListOutput{}), "No labels found.\n"; got != want {
		t.Errorf("FormatListMarkdownString() = %q, want %q", got, want)
	}
}

// TestFormatListMarkdownString_WithLabels pins the whole label table of a
// listing that asked for counts, an archived label's glyph included, the
// scope column that tells a project's own labels from the ones it inherits,
// and a label nothing uses, whose counts GitLab sent as zeros.
func TestFormatListMarkdownString_WithLabels(t *testing.T) {
	out := ListOutput{
		Labels: []Output{
			{ID: 1, Name: "bug", Color: "#d9534f", IsProjectLabel: new(true), OpenIssuesCount: new(int64(5)), ClosedIssuesCount: new(int64(2)), OpenMergeRequestsCount: new(int64(1))},
			{ID: 2, Name: "stale", Color: "#cccccc", Archived: true, OpenIssuesCount: new(int64(0)), ClosedIssuesCount: new(int64(0)), OpenMergeRequestsCount: new(int64(0))},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2},
	}

	md := FormatListMarkdownString(out)

	want := "## Labels (2)\n\n" +
		"| Name | Color | Scope | Open Issues | Closed Issues | Open MRs |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| bug | #d9534f | project | 5 | 2 | 1 |\n" +
		"| " + toolutil.EmojiArchived + " stale | #cccccc | group | 0 | 0 | 0 |\n" +
		"\n2 items total\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'project.label_get' to see a label's details, given its label_id\n" +
		"- Use action 'project.label_create' to create a new label\n"
	if md != want {
		t.Errorf("FormatListMarkdownString()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListMarkdown verifies FormatListMarkdown.
func TestFormatListMarkdown(t *testing.T) {
	out := ListOutput{
		Labels:     []Output{{ID: 1, Name: "test", Color: "#000"}},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	}
	result := FormatListMarkdown(out)
	if result == nil {
		t.Fatal("result is nil")
	}
}

// ---------------------------------------------------------------------------
// ActionSpecs and catalog-surface coverage
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata verifies canonical metadata for project label actions.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	specs := ActionSpecs(client)
	byTool := labelSpecsByTool(t, specs)

	if len(specs) != 8 {
		t.Fatalf("len(ActionSpecs) = %d, want 8", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "labels" {
			t.Fatalf("OwnerPackage for %s = %q, want labels", spec.Name, spec.OwnerPackage)
		}
	}

	list := byTool["gitlab_label_list"]
	if list.Usage == "" || len(list.Aliases) == 0 {
		t.Fatalf("gitlab_label_list metadata incomplete: usage=%q aliases=%d", list.Usage, len(list.Aliases))
	}

	get := byTool["gitlab_label_get"]
	if get.Usage == "" || len(get.Aliases) == 0 || get.ParameterGuidance["label_id"].SemanticRole == "" {
		t.Fatalf("gitlab_label_get metadata incomplete: usage=%q aliases=%d guidance(label_id)=%q", get.Usage, len(get.Aliases), get.ParameterGuidance["label_id"].SemanticRole)
	}

	create := byTool["gitlab_label_create"]
	if create.Usage == "" || len(create.Aliases) == 0 || create.ParameterGuidance["color"].SemanticRole == "" {
		t.Fatalf("gitlab_label_create metadata incomplete: usage=%q aliases=%d guidance(color)=%q", create.Usage, len(create.Aliases), create.ParameterGuidance["color"].SemanticRole)
	}
}

// TestActionSpecs_CallAllRoutes validates label routes across multiple scenarios.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	const labelPath = "/api/v4/projects/42/labels"

	mux := http.NewServeMux()
	mux.HandleFunc(labelPath, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+covLabelJSON+`]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
		case http.MethodPost:
			testutil.RespondJSON(w, http.StatusCreated, covLabelJSON)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc(labelPath+"/bug", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			testutil.RespondJSON(w, http.StatusOK, covLabelJSON)
		case http.MethodPut:
			testutil.RespondJSON(w, http.StatusOK, covLabelJSON)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc(labelPath+"/1/subscribe", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covLabelJSON)
	})
	mux.HandleFunc(labelPath+"/1/unsubscribe", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc(labelPath+"/1/promote", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	client := testutil.NewTestClient(t, mux)
	byTool := labelSpecsByTool(t, ActionSpecs(client))

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_label_list", map[string]any{"project_id": "42"}},
		{"gitlab_label_get", map[string]any{"project_id": "42", "label_id": "bug"}},
		{"gitlab_label_create", map[string]any{"project_id": "42", "name": "test", "color": "#000"}},
		{"gitlab_label_update", map[string]any{"project_id": "42", "label_id": "bug", "new_name": "updated"}},
		{"gitlab_label_delete", map[string]any{"project_id": "42", "label_id": "bug"}},
		{"gitlab_label_subscribe", map[string]any{"project_id": "42", "label_id": "1"}},
		{"gitlab_label_unsubscribe", map[string]any{"project_id": "42", "label_id": "1"}},
		{"gitlab_label_promote", map[string]any{"project_id": "42", "label_id": "1"}},
	}

	for _, tc := range tools {
		t.Run(tc.name, func(t *testing.T) {
			result, err := byTool[tc.name].Route.Handler(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s): %v", tc.name, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s): nil result", tc.name)
			}
		})
	}
}

// TestActionSpecs_GetNotFound covers the canonical 404 output for label get.
func TestActionSpecs_GetNotFound(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Label Not Found"}`)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := labelSpecsByTool(t, ActionSpecs(client))

	for _, tt := range []struct {
		name  string
		input map[string]any
		want  string
	}{
		{name: "by name", input: map[string]any{"project_id": "42", "label_id": "nonexist"}, want: "ID nonexist in project 42"},
		{
			// JSON numbers of eight digits, which reach the route as float64s:
			// read as strings they named no label and no project at all.
			name:  "by number",
			input: map[string]any{"project_id": float64(12345678), "label_id": float64(31234567)},
			want:  "ID 31234567 in project 12345678",
		},
		{
			// The project under its documented alias, which the meta surface
			// hands the route as written: read from the map as it arrived it
			// named project <nil>.
			name:  "project_path alias",
			input: map[string]any{"project_path": "group/project", "label_id": "bug"},
			want:  "ID bug in project group/project",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result, err := byTool["gitlab_label_get"].Route.Handler(t.Context(), tt.input)
			if err != nil {
				t.Fatalf("Route.Handler error: %v", err)
			}
			if notFound, ok := result.(labelNotFoundOutput); !ok || notFound.Identifier != tt.want {
				t.Fatalf("result = %#v, want labelNotFoundOutput naming %s", result, tt.want)
			}
			callResult := toolutil.MarkdownForResult(result)
			if callResult == nil || !callResult.IsError {
				t.Fatalf("MarkdownForResult() = %#v, want IsError result for 404", callResult)
			}
		})
	}
}

// TestCatalogSurface_DeleteConfirmDeclined covers generic destructive
// confirmation for label delete when the user declines.
func TestCatalogSurface_DeleteConfirmDeclined(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	for _, spec := range ActionSpecs(client) {
		if spec.IndividualTool.Name == "gitlab_label_delete" {
			toolutil.RegisterSurfaceToolFromSpec(server, spec, toolutil.SurfaceToolRegisterOptions{Description: "Test label destructive confirmation.", Icons: toolutil.IconLabel})
		}
	}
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

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "gitlab_label_delete",
		Arguments: map[string]any{"project_id": "42", "label_id": "bug"},
	})
	if err != nil {
		t.Fatalf("CallTool error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result for declined confirmation")
	}
}

// TestActionSpecs_DeleteError covers the label delete route error path.
func TestActionSpecs_DeleteError(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := labelSpecsByTool(t, ActionSpecs(client))

	_, err := byTool["gitlab_label_delete"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "label_id": "bug"})
	if err == nil {
		t.Fatal("expected error for forbidden backend")
	}
}

// TestCreate_ConflictError covers the 409 Conflict branch in Create.
func TestCreate_ConflictError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusConflict, `{"message":"Label already exists"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Name: "bug", Color: "#f00"})
	if err == nil {
		t.Fatal("expected error for 409")
	}
}

// TestCreate_BadRequestError covers the 400 BadRequest branch in Create.
func TestCreate_BadRequestError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"400 Bad Request"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Name: "bug", Color: "invalid"})
	if err == nil {
		t.Fatal("expected error for 400")
	}
}

// TestPromote_ForbiddenError covers the 403 Forbidden branch in Promote.
func TestPromote_ForbiddenError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	err := Promote(context.Background(), client, PromoteInput{ProjectID: "42", LabelID: "1"})
	if err == nil {
		t.Fatal("expected error for 403")
	}
}

// TestActionSpecs_LabelGetRoute verifies the canonical label get route output.
func TestActionSpecs_LabelGetRoute(t *testing.T) {
	const respJSON = `{"id":5,"name":"bug","color":"#d9534f","description":"Bug report","open_issues_count":5,"open_merge_requests_count":1}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v4/projects/42/labels/5") {
			testutil.RespondJSON(w, http.StatusOK, respJSON)
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := labelSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_label_get"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "label_id": "5"})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(Output)
	if !ok {
		t.Fatalf("result type = %T, want Output", result)
	}
	if out.ID != 5 || out.Name != "bug" {
		t.Fatalf("label output = %#v, want ID 5 name bug", out)
	}
}

// TestActionSpecs_LabelGetRoute_ARefusalThatIsNotA404_StaysAnError asserts that
// only a 404 becomes the structured not-found card and every other refusal is
// handed back as an error. The two halves of the guard are what separates "this
// label does not exist" from "you may not read it": a 403 dressed as a not-found
// card tells a model the label is gone, so it stops asking and reports a clean
// absence where the real answer is a missing permission or a broken instance.
func TestActionSpecs_LabelGetRoute_ARefusalThatIsNotA404_StaysAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	byTool := labelSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_label_get"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "label_id": "bug"})
	if err == nil {
		t.Fatalf("Route.Handler() error = nil, result = %#v, want the 403 reported as an error", result)
	}
	if _, isNotFound := result.(labelNotFoundOutput); isNotFound {
		t.Errorf("Route.Handler() result = %#v, want no not-found output for a 403", result)
	}
}

// TestLabelOptionsForAction_Metadata_IsPerActionWithASharedFallback asserts the
// two halves of the metadata switch: every action this package registers leaves
// it with wording of its own, and a name the switch does not know keeps the
// shared base. The first is what a model reads to choose an action, so an action
// added without a case would ship the generic sentence to every client and be
// invisible in a green suite; the second says what that fallback is, which is
// the only thing standing behind such an omission.
func TestLabelOptionsForAction_Metadata_IsPerActionWithASharedFallback(t *testing.T) {
	const baseUsage = "Use to execute labels domain action."

	t.Run("every registered action is described on its own", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.NewServeMux())
		for _, spec := range ActionSpecs(client) {
			if spec.Usage == baseUsage {
				t.Errorf("%s Usage = the shared base, want wording of its own", spec.Name)
			}
			if spec.IndividualTool.Description == "" {
				t.Errorf("%s IndividualTool.Description is empty, want its own description", spec.Name)
			}
		}
	})

	t.Run("an unknown action keeps the shared base", func(t *testing.T) {
		options := labelOptionsForAction("label_unheard_of", "gitlab_label_unheard_of")
		if options.Usage != baseUsage {
			t.Errorf("Usage = %q, want the shared base %q", options.Usage, baseUsage)
		}
		if len(options.Aliases) != 1 || options.Aliases[0] != "gitlab_label_unheard_of" {
			t.Errorf("Aliases = %v, want only the individual tool name", options.Aliases)
		}
		if options.IndividualTool.Description != "" {
			t.Errorf("IndividualTool.Description = %q, want none for an action the switch does not know", options.IndividualTool.Description)
		}
		if options.ParameterGuidance != nil {
			t.Errorf("ParameterGuidance = %v, want none for an action the switch does not know", options.ParameterGuidance)
		}
		if options.OwnerPackage != "labels" {
			t.Errorf("OwnerPackage = %q, want labels", options.OwnerPackage)
		}
	})
}

// labelSpecsByTool supports label specs by tool assertions in labels tests.
func labelSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}
