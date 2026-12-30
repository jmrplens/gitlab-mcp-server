// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// milestones_test.go contains unit tests for GitLab milestone listing operations.
// Tests use httptest to mock the GitLab Milestones API.
package milestones

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestDelete_RoleText_NamesThePlannerRole holds the usage of the delete and
// the hint of a refused one to the lowest role GitLab lets delete a project
// milestone, which is Planner and not Maintainer.
func TestDelete_RoleText_NamesThePlannerRole(t *testing.T) {
	const want = "the Planner role or higher"
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":7,"iid":1}]`)
	}))
	err := Delete(t.Context(), client, DeleteInput{ProjectID: "42", MilestoneIID: 1})
	if err == nil || !strings.Contains(err.Error(), "deleting milestones requires "+want) {
		t.Errorf("Delete() error = %v, want one saying %q", err, want)
	}
	usage := milestoneSpecsByTool(t, ActionSpecs(client))["gitlab_milestone_delete"].Usage
	if !strings.Contains(usage, "Requires "+want) {
		t.Errorf("Usage = %q, want it to say %q", usage, want)
	}
}

// TestUpdate_EmptyValues_ReachTheBody holds a milestone's description and
// dates to an empty value emptying them: the description goes as "" and each
// date as null, which is how GitLab removes one. The handler used to drop all
// three, so an update that only cleared them was refused as sending nothing
// (issue 1306).
func TestUpdate_EmptyValues_ReachTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{
		"project_id": "42", "milestone_iid": 1, "description": "", "start_date": "", "due_date": "",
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

const (
	// errExpectedNil identifies the err expected nil constant used by this package.
	errExpectedNil = "expected error, got nil"
	// pathProjectMilestones identifies the path project milestones constant used by this package.
	pathProjectMilestones = "/api/v4/projects/42/milestones"
	// fmtMilestoneListErr identifies the fmt milestone list err constant used by this package.
	fmtMilestoneListErr = "milestoneList() unexpected error: %v"
)

// TestMilestoneList_Success verifies MilestoneList when success.
func TestMilestoneList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{
					"id":1,
					"iid":1,
					"project_id":42,
					"title":"v1.0",
					"description":"First release",
					"state":"active",
					"start_date":"2026-01-01",
					"due_date":"2026-03-31",
					"web_url":"https://gitlab.example.com/mygroup/api/-/milestones/1",
					"created_at":"2026-01-01T00:00:00Z",
					"updated_at":"2026-01-15T10:00:00Z",
					"expired":false
				},
				{
					"id":2,
					"iid":2,
					"project_id":42,
					"title":"v2.0",
					"description":"Second release",
					"state":"closed",
					"web_url":"https://gitlab.example.com/mygroup/api/-/milestones/2",
					"created_at":"2026-02-01T00:00:00Z",
					"updated_at":"2026-02-28T10:00:00Z",
					"expired":true
				}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
	})
	if err != nil {
		t.Fatalf(fmtMilestoneListErr, err)
	}
	if len(out.Milestones) != 2 {
		t.Fatalf("len(Milestones) = %d, want 2", len(out.Milestones))
	}
	if out.Milestones[0].Title != "v1.0" {
		t.Errorf("Milestones[0].Title = %q, want %q", out.Milestones[0].Title, "v1.0")
	}
	if out.Milestones[0].State != "active" {
		t.Errorf("Milestones[0].State = %q, want %q", out.Milestones[0].State, "active")
	}
	if out.Milestones[1].Expired != true {
		t.Errorf("Milestones[1].Expired = %v, want true", out.Milestones[1].Expired)
	}
	if out.Milestones[0].WebURL == "" {
		t.Error("Milestones[0].WebURL is empty")
	}
}

// TestMilestoneList_WithStateFilter verifies MilestoneList when with state filter.
func TestMilestoneList_WithStateFilter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones {
			q := r.URL.Query()
			if q.Get("state") != "active" {
				t.Errorf("expected state=active, got %q", q.Get("state"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0","state":"active","web_url":"https://gitlab.example.com/-/milestones/1"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
		State:     "active",
	})
	if err != nil {
		t.Fatalf(fmtMilestoneListErr, err)
	}
	if len(out.Milestones) != 1 {
		t.Fatalf("len(Milestones) = %d, want 1", len(out.Milestones))
	}
}

// TestMilestoneList_WithSearch verifies MilestoneList when with search.
func TestMilestoneList_WithSearch(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones {
			q := r.URL.Query()
			if q.Get("search") != "v1" {
				t.Errorf("expected search=v1, got %q", q.Get("search"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0","state":"active","web_url":"https://gitlab.example.com/-/milestones/1"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
		Search:    "v1",
	})
	if err != nil {
		t.Fatalf(fmtMilestoneListErr, err)
	}
	if len(out.Milestones) != 1 {
		t.Fatalf("len(Milestones) = %d, want 1", len(out.Milestones))
	}
}

// TestMilestoneList_EmptyProjectID verifies MilestoneList when empty project ID.
func TestMilestoneList_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("milestoneList() expected error for empty project_id, got nil")
	}
}

// TestMilestoneListServer_Error verifies MilestoneListServer when error.
func TestMilestoneListServer_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Internal Server Error"}`)
	}))

	_, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
	})
	if err == nil {
		t.Fatal("milestoneList() expected error, got nil")
	}
}

// ---------- Get ----------.

// TestMilestoneGet_Success verifies MilestoneGet when success.
func TestMilestoneGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones+"/1" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":1,"iid":1,"project_id":42,"title":"v1.0",
				"description":"First release","state":"active",
				"start_date":"2026-01-01","due_date":"2026-03-31",
				"web_url":"https://gitlab.example.com/-/milestones/1",
				"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-15T10:00:00Z",
				"expired":false
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", MilestoneIID: 1})
	if err != nil {
		t.Fatalf("milestoneGet() unexpected error: %v", err)
	}
	if out.Title != "v1.0" {
		t.Errorf("Title = %q, want %q", out.Title, "v1.0")
	}
	if out.State != "active" {
		t.Errorf("State = %q, want %q", out.State, "active")
	}
}

// TestMilestoneGet_MissingParams verifies MilestoneGet when missing params.
func TestMilestoneGet_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	if _, err := Get(context.Background(), client, GetInput{}); err == nil {
		t.Fatal("expected error for empty project_id")
	}
	if _, err := Get(context.Background(), client, GetInput{ProjectID: "42"}); err == nil {
		t.Fatal("expected error for zero milestone_id")
	}
}

// TestMilestoneGetServer_Error verifies MilestoneGetServer when error.
func TestMilestoneGetServer_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{ProjectID: "42", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// ---------- Create ----------.

// TestMilestoneCreate_Success verifies MilestoneCreate when success.
func TestMilestoneCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathProjectMilestones {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":3,"iid":3,"project_id":42,"title":"v3.0",
				"description":"Third release","state":"active",
				"start_date":"2026-06-01","due_date":"2026-09-30",
				"web_url":"https://gitlab.example.com/-/milestones/3",
				"created_at":"2026-06-01T00:00:00Z"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:   "42",
		Title:       "v3.0",
		Description: "Third release",
		StartDate:   "2026-06-01",
		DueDate:     "2026-09-30",
	})
	if err != nil {
		t.Fatalf("milestoneCreate() unexpected error: %v", err)
	}
	if out.Title != "v3.0" {
		t.Errorf("Title = %q, want %q", out.Title, "v3.0")
	}
	if out.StartDate != "2026-06-01" {
		t.Errorf("StartDate = %q, want %q", out.StartDate, "2026-06-01")
	}
}

// TestMilestoneCreate_MissingParams verifies MilestoneCreate when missing params.
func TestMilestoneCreate_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	if _, err := Create(context.Background(), client, CreateInput{}); err == nil {
		t.Fatal("expected error for empty project_id")
	}
	if _, err := Create(context.Background(), client, CreateInput{ProjectID: "42"}); err == nil {
		t.Fatal("expected error for empty title")
	}
}

// TestMilestoneCreate_InvalidDate verifies MilestoneCreate when invalid date.
func TestMilestoneCreate_InvalidDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Title: "v1.0", StartDate: "bad-date"})
	if err == nil {
		t.Fatal("expected error for invalid start_date")
	}
	_, err = Create(context.Background(), client, CreateInput{ProjectID: "42", Title: "v1.0", DueDate: "bad-date"})
	if err == nil {
		t.Fatal("expected error for invalid due_date")
	}
}

// TestMilestoneCreate_Description_ReachesGitLabOnlyWhenGiven reads the body
// GitLab receives rather than the milestone it answers with. The guard around
// an optional field decides both directions at once: a caller's description
// must arrive, and an unset one must not be sent as an empty string, which
// would clear a field the caller never named.
func TestMilestoneCreate_Description_ReachesGitLabOnlyWhenGiven(t *testing.T) {
	cases := []struct {
		name        string
		description string
		wantSent    bool
	}{
		{"description given", "Third release", true},
		{"description omitted", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != pathProjectMilestones {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				assertBodyField(t, r, "description", tc.description, tc.wantSent)
				testutil.RespondJSON(w, http.StatusCreated, covMilestoneJSON)
			}))

			if _, err := Create(t.Context(), client, CreateInput{
				ProjectID: "42", Title: "v3.0", Description: tc.description,
			}); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// ---------- Update ----------.

// TestMilestoneUpdate_Success verifies MilestoneUpdate when success.
func TestMilestoneUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		if r.Method == http.MethodPut && r.URL.Path == pathProjectMilestones+"/1" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":1,"iid":1,"project_id":42,"title":"v1.1",
				"description":"Updated","state":"active",
				"web_url":"https://gitlab.example.com/-/milestones/1",
				"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-05-01T10:00:00Z"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID:    "42",
		MilestoneIID: 1,
		Title:        "v1.1",
		Description:  new("Updated"),
	})
	if err != nil {
		t.Fatalf("milestoneUpdate() unexpected error: %v", err)
	}
	if out.Title != "v1.1" {
		t.Errorf("Title = %q, want %q", out.Title, "v1.1")
	}
}

// TestMilestoneUpdate_MissingParams verifies MilestoneUpdate when missing params.
func TestMilestoneUpdate_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	if _, err := Update(context.Background(), client, UpdateInput{}); err == nil {
		t.Fatal("expected error for empty project_id")
	}
	if _, err := Update(context.Background(), client, UpdateInput{ProjectID: "42"}); err == nil {
		t.Fatal("expected error for zero milestone_id")
	}
}

// TestMilestoneUpdate_InvalidDate verifies MilestoneUpdate when invalid date.
func TestMilestoneUpdate_InvalidDate(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathProjectMilestones, func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
	})
	client := testutil.NewTestClient(t, mux)

	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", MilestoneIID: 1, StartDate: new("bad")})
	if err == nil {
		t.Fatal("expected error for invalid start_date")
	}
	_, err = Update(context.Background(), client, UpdateInput{ProjectID: "42", MilestoneIID: 1, DueDate: new("bad")})
	if err == nil {
		t.Fatal("expected error for invalid due_date")
	}
}

// TestMilestoneUpdate_APIError verifies that Update wraps API errors.
func TestMilestoneUpdate_APIError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathProjectMilestones, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1}]`)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	})
	mux.HandleFunc(pathProjectMilestones+"/1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	client := testutil.NewTestClient(t, mux)

	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", MilestoneIID: 1, Title: "new"})
	if err == nil {
		t.Fatal("expected error for API failure")
	}
}

// TestMilestoneUpdate_WithDates verifies valid date options are sent on update.
func TestMilestoneUpdate_WithDates(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathProjectMilestones, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1}]`)
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc(pathProjectMilestones+"/1", func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestMethod(t, r, http.MethodPut)
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"iid":1,"project_id":42,"title":"v1.0"}`)
	})
	client := testutil.NewTestClient(t, mux)

	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "42", MilestoneIID: 1, StartDate: new("2026-01-01"), DueDate: new("2026-02-01"),
	})
	if err != nil {
		t.Fatalf("milestoneUpdate() unexpected error: %v", err)
	}
}

// TestMilestoneUpdate_OptionalFields_ReachGitLabOnlyWhenGiven holds each of
// update's three optional strings to both directions of its guard, read off
// the body GitLab receives. An update sends only what the caller named, so a
// field omitted here must stay out of the request: sent as an empty string it
// would wipe the milestone's title or description, and an empty state_event is
// a transition GitLab does not define.
func TestMilestoneUpdate_OptionalFields_ReachGitLabOnlyWhenGiven(t *testing.T) {
	cases := []struct {
		name     string
		input    UpdateInput
		field    string
		value    string
		wantSent bool
	}{
		{"title given", UpdateInput{Title: "v1.1"}, "title", "v1.1", true},
		{"title omitted", UpdateInput{}, "title", "", false},
		{"description given", UpdateInput{Description: new("Second release")}, "description", "Second release", true},
		{"description omitted", UpdateInput{}, "description", "", false},
		{"state_event given", UpdateInput{StateEvent: "close"}, "state_event", "close", true},
		{"state_event omitted", UpdateInput{}, "state_event", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc(pathProjectMilestones, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, covMilestoneListJSON)
			})
			mux.HandleFunc(pathProjectMilestones+"/1", func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertRequestMethod(t, r, http.MethodPut)
				assertBodyField(t, r, tc.field, tc.value, tc.wantSent)
				testutil.RespondJSON(w, http.StatusOK, covMilestoneJSON)
			})
			client := testutil.NewTestClient(t, mux)

			input := tc.input
			input.ProjectID, input.MilestoneIID = "42", 1
			if _, err := Update(t.Context(), client, input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// assertBodyField reports whether one optional field of a request body was
// sent, and with which value. Presence is the half a decoded struct cannot
// state: an absent key and a key holding "" decode alike.
func assertBodyField(t *testing.T, r *http.Request, field, value string, wantSent bool) {
	t.Helper()
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Errorf("decoding the request body: %v", err)
		return
	}
	got, sent := body[field]
	switch {
	case sent != wantSent:
		t.Errorf("%s present in the request = %t, want %t (body %v)", field, sent, wantSent, body)
	case sent && got != value:
		t.Errorf("%s sent as %v, want %q", field, got, value)
	}
}

// TestMilestoneUpdate_ResolveError verifies that Update handles resolveIID failure.
func TestMilestoneUpdate_ResolveError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", MilestoneIID: 99})
	if err == nil {
		t.Fatal("expected error when resolveIID fails")
	}
}

// TestMilestoneCreate_BadRequest verifies that Create returns a hint on 400 errors.
func TestMilestoneCreate_BadRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"Title has already been taken"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Title: "v1.0"})
	if err == nil {
		t.Fatal("expected error for 400")
	}
	if !strings.Contains(err.Error(), "check that the title is unique") {
		t.Errorf("expected hint in error, got: %v", err)
	}
}

// TestMilestoneGet_ResolveNotFound verifies Get returns an error when the milestone IID doesn't exist.
func TestMilestoneGet_ResolveNotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	_, err := Get(context.Background(), client, GetInput{ProjectID: "42", MilestoneIID: 999})
	if err == nil {
		t.Fatal("expected error for not-found IID")
	}
}

// TestMilestoneDelete_ResolveError verifies Delete returns error when resolve fails.
func TestMilestoneDelete_ResolveError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", MilestoneIID: 999})
	if err == nil {
		t.Fatal("expected error for not-found IID")
	}
}

// TestMilestoneGetIssues_ResolveError verifies GetIssues returns error when resolve fails.
func TestMilestoneGetIssues_ResolveError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	_, err := GetIssues(context.Background(), client, GetIssuesInput{ProjectID: "42", MilestoneIID: 999})
	if err == nil {
		t.Fatal("expected error for not-found IID")
	}
}

// TestMilestoneGetMergeRequests_ResolveError verifies GetMergeRequests returns error when resolve fails.
func TestMilestoneGetMergeRequests_ResolveError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	_, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{ProjectID: "42", MilestoneIID: 999})
	if err == nil {
		t.Fatal("expected error for not-found IID")
	}
}

// TestMilestoneResolvedAPIErrors covers API errors after resolving milestone IID to global ID.
func TestMilestoneResolvedAPIErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathProjectMilestones, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1}]`)
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc(pathProjectMilestones+"/1", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404"}`)
		case http.MethodDelete:
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc(pathProjectMilestones+"/1/issues", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404"}`)
	})
	mux.HandleFunc(pathProjectMilestones+"/1/merge_requests", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404"}`)
	})
	client := testutil.NewTestClient(t, mux)

	tests := []struct {
		name string
		call func(context.Context) error
	}{
		{"Get", func(ctx context.Context) error {
			_, err := Get(ctx, client, GetInput{ProjectID: "42", MilestoneIID: 1})
			return err
		}},
		{"Delete", func(ctx context.Context) error {
			return Delete(ctx, client, DeleteInput{ProjectID: "42", MilestoneIID: 1})
		}},
		{"GetIssues", func(ctx context.Context) error {
			_, err := GetIssues(ctx, client, GetIssuesInput{ProjectID: "42", MilestoneIID: 1})
			return err
		}},
		{"GetMergeRequests", func(ctx context.Context) error {
			_, err := GetMergeRequests(ctx, client, GetMergeRequestsInput{ProjectID: "42", MilestoneIID: 1})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(t.Context()); err == nil {
				t.Fatal("expected API error")
			}
		})
	}
}

// ---------- Delete ----------.

// TestMilestoneDelete_Success verifies MilestoneDelete when success.
func TestMilestoneDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		if r.Method == http.MethodDelete && r.URL.Path == pathProjectMilestones+"/1" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", MilestoneIID: 1})
	if err != nil {
		t.Fatalf("milestoneDelete() unexpected error: %v", err)
	}
}

// TestMilestoneDelete_MissingParams verifies MilestoneDelete when missing params.
func TestMilestoneDelete_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	if err := Delete(context.Background(), client, DeleteInput{}); err == nil {
		t.Fatal("expected error for empty project_id")
	}
	if err := Delete(context.Background(), client, DeleteInput{ProjectID: "42"}); err == nil {
		t.Fatal("expected error for zero milestone_id")
	}
}

// TestMilestoneDeleteServer_Error verifies MilestoneDeleteServer when error.
func TestMilestoneDeleteServer_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))

	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestDelete_RefusalThatIsNoPermission_NamesNoRole verifies that a delete
// GitLab refuses for another reason than a permission, once the milestone was
// resolved, carries GitLab's message without the role that may delete it.
func TestDelete_RefusalThatIsNoPermission_NamesNoRole(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			testutil.RespondJSON(w, http.StatusConflict, `{"message":"refused by the test"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":7,"iid":1}]`)
	}))
	err := Delete(t.Context(), client, DeleteInput{ProjectID: "42", MilestoneIID: 1})
	if err == nil || !strings.HasPrefix(err.Error(), "milestoneDelete:") || !strings.Contains(err.Error(), "refused by the test") {
		t.Fatalf("Delete() error = %v, want GitLab's message under milestoneDelete", err)
	}
	if strings.Contains(err.Error(), "Planner role") {
		t.Errorf("Delete() error = %v, want no role named", err)
	}
}

// ---------- GetIssues ----------.

// TestMilestoneGetIssues_Success verifies MilestoneGetIssues when success.
func TestMilestoneGetIssues_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones+"/1/issues" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":10,"iid":1,"title":"Bug fix","state":"opened","web_url":"https://gitlab.example.com/-/issues/1","created_at":"2026-01-05T00:00:00Z"},
				{"id":11,"iid":2,"title":"Feature","state":"closed","web_url":"https://gitlab.example.com/-/issues/2","created_at":"2026-01-06T00:00:00Z"}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetIssues(context.Background(), client, GetIssuesInput{ProjectID: "42", MilestoneIID: 1})
	if err != nil {
		t.Fatalf("milestoneGetIssues() unexpected error: %v", err)
	}
	if len(out.Issues) != 2 {
		t.Fatalf("len(Issues) = %d, want 2", len(out.Issues))
	}
	if out.Issues[0].Title != "Bug fix" {
		t.Errorf("Issues[0].Title = %q, want %q", out.Issues[0].Title, "Bug fix")
	}
	if out.Issues[1].State != "closed" {
		t.Errorf("Issues[1].State = %q, want %q", out.Issues[1].State, "closed")
	}
}

// TestMilestoneGetIssues_MissingParams verifies MilestoneGetIssues when missing params.
func TestMilestoneGetIssues_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	if _, err := GetIssues(context.Background(), client, GetIssuesInput{}); err == nil {
		t.Fatal("expected error for empty project_id")
	}
	if _, err := GetIssues(context.Background(), client, GetIssuesInput{ProjectID: "42"}); err == nil {
		t.Fatal("expected error for zero milestone_id")
	}
}

// TestMilestoneGetIssuesServer_Error verifies MilestoneGetIssuesServer when error.
func TestMilestoneGetIssuesServer_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))

	_, err := GetIssues(context.Background(), client, GetIssuesInput{ProjectID: "42", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// ---------- GetMergeRequests ----------.

// TestMilestoneGetMergeRequests_Success verifies MilestoneGetMergeRequests when success.
func TestMilestoneGetMergeRequests_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones+"/1/merge_requests" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":20,"iid":1,"title":"Add feature X","state":"merged","source_branch":"feature-x","target_branch":"main","web_url":"https://gitlab.example.com/-/merge_requests/1","created_at":"2026-02-01T00:00:00Z"},
				{"id":21,"iid":2,"title":"Fix bug Y","state":"opened","source_branch":"fix-y","target_branch":"main","web_url":"https://gitlab.example.com/-/merge_requests/2","created_at":"2026-02-02T00:00:00Z"}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{ProjectID: "42", MilestoneIID: 1})
	if err != nil {
		t.Fatalf("milestoneGetMergeRequests() unexpected error: %v", err)
	}
	if len(out.MergeRequests) != 2 {
		t.Fatalf("len(MergeRequests) = %d, want 2", len(out.MergeRequests))
	}
	if out.MergeRequests[0].Title != "Add feature X" {
		t.Errorf("MergeRequests[0].Title = %q, want %q", out.MergeRequests[0].Title, "Add feature X")
	}
	if out.MergeRequests[0].SourceBranch != "feature-x" {
		t.Errorf("MergeRequests[0].SourceBranch = %q, want %q", out.MergeRequests[0].SourceBranch, "feature-x")
	}
	if out.MergeRequests[1].State != "opened" {
		t.Errorf("MergeRequests[1].State = %q, want %q", out.MergeRequests[1].State, "opened")
	}
}

// milestoneIssueRowJSON is one issue as GitLab's milestone issue list sends it
// (IssueBasic), carrying every key the compact row keeps and several it
// leaves to issue.get.
const milestoneIssueRowJSON = `[{
	"id":10,"iid":1,"project_id":42,"title":"Bug fix","state":"closed",
	"description":"left to issue.get","labels":["bug","backend"],
	"author":{"id":3,"username":"alice","name":"Alice","state":"active","avatar_url":"https://a/3.png","web_url":"https://gitlab.example.com/alice"},
	"assignees":[{"id":4,"username":"bob","name":"Bob","state":"active","avatar_url":"https://a/4.png","web_url":"https://gitlab.example.com/bob"}],
	"confidential":true,"weight":3,"due_date":"2026-02-01","user_notes_count":9,
	"web_url":"https://gitlab.example.com/-/issues/1",
	"created_at":"2026-01-05T00:00:00Z","updated_at":"2026-01-06T00:00:00Z","closed_at":"2026-01-07T00:00:00Z"
}]`

// TestGetIssues_ARow_CarriesWhatTheCompactRowKeeps pins the whole row a
// milestone's issue list publishes: the identifiers and the project, the
// people and labels, confidentiality and weight, the due date as a date and
// the three instants as RFC 3339. The keys GitLab sends beside them, the
// description and the counters, are issue.get's and do not reach the row.
func TestGetIssues_ARow_CarriesWhatTheCompactRowKeeps(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectMilestones {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, milestoneIssueRowJSON)
	}))

	out, err := GetIssues(context.Background(), client, GetIssuesInput{ProjectID: "42", MilestoneIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}

	want := []IssueItem{{
		ID: 10, IID: 1, ProjectID: 42, Title: "Bug fix", State: "closed",
		Labels:       []string{"bug", "backend"},
		Author:       &toolutil.IssueUserOutput{ID: 3, Username: "alice", Name: "Alice", State: "active", AvatarURL: "https://a/3.png", WebURL: "https://gitlab.example.com/alice"},
		Assignees:    []*toolutil.IssueUserOutput{{ID: 4, Username: "bob", Name: "Bob", State: "active", AvatarURL: "https://a/4.png", WebURL: "https://gitlab.example.com/bob"}},
		Confidential: true, Weight: new(int64(3)), DueDate: "2026-02-01",
		WebURL:    "https://gitlab.example.com/-/issues/1",
		CreatedAt: "2026-01-05T00:00:00Z", UpdatedAt: "2026-01-06T00:00:00Z", ClosedAt: "2026-01-07T00:00:00Z",
	}}
	if !reflect.DeepEqual(out.Issues, want) {
		t.Errorf("Issues = %s, want %s", toJSON(t, out.Issues), toJSON(t, want))
	}
}

// TestGetIssues_Weight_IsPublishedAsGitLabSendsIt holds each row's weight to
// what GitLab sent: 0 is a weight and is published as 0, null is an issue
// without one and publishes no key. client-go reads both as the weight 0, and
// the row tagged it omitempty, so a weight of 0 vanished (issue 1390).
func TestGetIssues_Weight_IsPublishedAsGitLabSendsIt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectMilestones {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":10,"iid":1,"weight":0},{"id":11,"iid":2,"weight":null},{"id":12,"iid":3,"weight":5}]`)
	}))
	out, err := GetIssues(context.Background(), client, GetIssuesInput{ProjectID: "42", MilestoneIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	var published struct {
		Issues []map[string]any `json:"issues"`
	}
	if err = json.Unmarshal([]byte(toJSON(t, out)), &published); err != nil {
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
		if r.URL.Path == pathProjectMilestones {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":10,"iid":1,"start_date":7}]`)
	}))
	_, err := GetIssues(context.Background(), client, GetIssuesInput{ProjectID: "42", MilestoneIID: 1})
	if err == nil || !strings.Contains(err.Error(), "milestoneGetIssues") {
		t.Fatalf("GetIssues() error = %v, want the operation's error", err)
	}
}

// milestoneMergeRequestRowJSON is one merge request as GitLab's milestone
// merge request list sends it (MergeRequestBasic), carrying every key the
// compact row keeps and several it leaves to merge_request.get.
const milestoneMergeRequestRowJSON = `[{
	"id":20,"iid":1,"project_id":42,"title":"Add feature X","state":"merged",
	"description":"left to merge_request.get","sha":"abc123",
	"draft":true,"detailed_merge_status":"mergeable",
	"source_branch":"feature-x","target_branch":"main","labels":["feature"],
	"author":{"id":3,"username":"alice","name":"Alice","state":"active","avatar_url":"https://a/3.png","web_url":"https://gitlab.example.com/alice"},
	"assignees":[{"id":4,"username":"bob","name":"Bob","state":"active","avatar_url":"https://a/4.png","web_url":"https://gitlab.example.com/bob"}],
	"reviewers":[{"id":5,"username":"carol","name":"Carol","state":"active","avatar_url":"https://a/5.png","web_url":"https://gitlab.example.com/carol"}],
	"web_url":"https://gitlab.example.com/-/merge_requests/1",
	"created_at":"2026-02-01T00:00:00Z","updated_at":"2026-02-02T00:00:00Z","merged_at":"2026-02-03T00:00:00Z","closed_at":"2026-02-04T00:00:00Z"
}]`

// TestGetMergeRequests_ARow_CarriesWhatTheCompactRowKeeps pins the whole row
// a milestone's merge request list publishes: the identifiers and the
// project, whether it can merge, the branches, the people and labels, and the
// four instants. The description and the SHAs GitLab sends beside them are
// merge_request.get's.
func TestGetMergeRequests_ARow_CarriesWhatTheCompactRowKeeps(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectMilestones {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, milestoneMergeRequestRowJSON)
	}))

	out, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{ProjectID: "42", MilestoneIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}

	user := func(id int64, name string) *toolutil.BasicUserOutput {
		return &toolutil.BasicUserOutput{
			ID: id, Username: strings.ToLower(name), Name: name, State: "active",
			AvatarURL: "https://a/" + strconv.FormatInt(id, 10) + ".png", WebURL: "https://gitlab.example.com/" + strings.ToLower(name),
		}
	}
	want := []MergeRequestItem{{
		ID: 20, IID: 1, ProjectID: 42, Title: "Add feature X", State: "merged",
		Draft: true, DetailedMergeStatus: "mergeable",
		SourceBranch: "feature-x", TargetBranch: "main", Labels: []string{"feature"},
		Author: &toolutil.MergeRequestAuthorOutput{
			ID: 3, Username: "alice", Name: "Alice", State: "active",
			AvatarURL: "https://a/3.png", WebURL: "https://gitlab.example.com/alice",
		},
		Assignees: []*toolutil.BasicUserOutput{user(4, "Bob")},
		Reviewers: []*toolutil.BasicUserOutput{user(5, "Carol")},
		WebURL:    "https://gitlab.example.com/-/merge_requests/1",
		CreatedAt: "2026-02-01T00:00:00Z", UpdatedAt: "2026-02-02T00:00:00Z", MergedAt: "2026-02-03T00:00:00Z", ClosedAt: "2026-02-04T00:00:00Z",
	}}
	if !reflect.DeepEqual(out.MergeRequests, want) {
		t.Errorf("MergeRequests = %s, want %s", toJSON(t, out.MergeRequests), toJSON(t, want))
	}
}

// toJSON renders a value for a failure message, where %+v would print the
// addresses of the nested users rather than who they are.
func toJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %T: %v", value, err)
	}
	return string(encoded)
}

// TestMilestoneGetMergeRequests_MissingParams verifies MilestoneGetMergeRequests when missing params.
func TestMilestoneGetMergeRequests_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	if _, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{}); err == nil {
		t.Fatal("expected error for empty project_id")
	}
	if _, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{ProjectID: "42"}); err == nil {
		t.Fatal("expected error for zero milestone_id")
	}
}

// TestMilestoneGetMergeRequestsServer_Error verifies MilestoneGetMergeRequestsServer when error.
func TestMilestoneGetMergeRequestsServer_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))

	_, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{ProjectID: "42", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpectedNil)
	}
}

// TestMilestoneList_CancelledContext verifies MilestoneList when cancelled context.
func TestMilestoneList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := List(ctx, client, ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("milestoneList() expected error for canceled context, got nil")
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// ---------------------------------------------------------------------------
// JSON fixtures
// ---------------------------------------------------------------------------.

const (
	// errExpCancelledCtx identifies the err exp cancelled ctx constant used by this package.
	errExpCancelledCtx = "expected error for canceled context"
	// fmtUnexpErr identifies the fmt unexp err constant used by this package.
	fmtUnexpErr = "unexpected error: %v"
	// covMilestoneJSON identifies the cov milestone JSON constant used by this package.
	covMilestoneJSON = `{"id":1,"iid":1,"project_id":42,"title":"v1.0","description":"First release","state":"active","start_date":"2026-01-01","due_date":"2026-03-31","web_url":"https://gitlab.example.com/-/milestones/1","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-15T10:00:00Z","expired":false}`
	// covMilestoneListJSON identifies the cov milestone list JSON constant used by this package.
	covMilestoneListJSON = `[` + covMilestoneJSON + `]`
	// covIssueJSON identifies the cov issue JSON constant used by this package.
	covIssueJSON = `[{"id":10,"iid":1,"title":"Bug","state":"opened","web_url":"https://example.com/issues/1","created_at":"2026-01-05T00:00:00Z"}]`
	// covIssueNoDateJSON identifies the cov issue no date JSON constant used by this package.
	covIssueNoDateJSON = `[{"id":11,"iid":2,"title":"Feature","state":"closed"}]`
	// covMRJSON identifies the cov mrjson constant used by this package.
	covMRJSON = `[{"id":20,"iid":1,"title":"Feature X","state":"merged","source_branch":"feat-x","target_branch":"main","web_url":"https://example.com/mr/1","created_at":"2026-02-01T00:00:00Z"}]`
	// covMRNoDateJSON identifies the cov MR no date JSON constant used by this package.
	covMRNoDateJSON = `[{"id":21,"iid":2,"title":"Fix Y","state":"opened","source_branch":"fix-y","target_branch":"main"}]`
)

// ---------------------------------------------------------------------------
// List — additional coverage
// ---------------------------------------------------------------------------.

// TestList_IncludeAncestors verifies List when include ancestors.
func TestList_IncludeAncestors(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("include_ancestors") != "true" {
			t.Errorf("expected include_ancestors=true, got %q", r.URL.Query().Get("include_ancestors"))
		}
		testutil.RespondJSON(w, http.StatusOK, covMilestoneListJSON)
	}))
	_, err := List(context.Background(), client, ListInput{ProjectID: "42", IncludeAncestors: true})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestList_WithIIDs verifies List when with ii ds.
func TestList_WithIIDs(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestMethod(t, r, http.MethodGet)
		q := r.URL.Query()
		iids := q["iids[]"]
		if len(iids) != 2 || iids[0] != "1" || iids[1] != "2" {
			t.Errorf("expected iids[]=[1,2], got %v", iids)
		}
		testutil.RespondJSON(w, http.StatusOK, covMilestoneListJSON)
	}))
	_, err := List(context.Background(), client, ListInput{ProjectID: "42", IIDs: []int64{1, 2}})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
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
		testutil.RespondJSON(w, http.StatusOK, covMilestoneListJSON)
	}))
	if _, err := List(context.Background(), client, ListInput{ProjectID: "42"}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestList_WithTitleFilter verifies List when with title filter.
func TestList_WithTitleFilter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("title") != "v1.0" {
			t.Errorf("expected title=v1.0, got %q", r.URL.Query().Get("title"))
		}
		testutil.RespondJSON(w, http.StatusOK, covMilestoneListJSON)
	}))
	_, err := List(context.Background(), client, ListInput{ProjectID: "42", Title: "v1.0"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestList_FiltersTheSDKDoesNotModel_ReachTheQuery verifies the six filters
// GitLab declares on the list of a project's milestones that
// ListMilestonesOptions does not model reach the query beside the ones it
// does: an update bound as the instant given, a plain date being midnight UTC,
// and the other three as the day.
func TestList_FiltersTheSDKDoesNotModel_ReachTheQuery(t *testing.T) {
	want := map[string]string{
		"search_title": "v1", "updated_before": "2026-12-31T15:00:00+02:00", "updated_after": "2026-01-01T00:00:00Z",
		"containing_date": "2026-06-15", "start_date": "2026-03-01", "end_date": "2026-09-30",
		"state": "active",
	}
	client, recorder := testutil.RecordQueries(t, covMilestoneListJSON)
	_, err := List(context.Background(), client, ListInput{
		ProjectID: "42", State: "active", SearchTitle: "v1",
		UpdatedBefore: "2026-12-31T15:00:00+02:00", UpdatedAfter: "2026-01-01", ContainingDate: "2026-06-15",
		StartDate: "2026-03-01", EndDate: "2026-09-30T23:00:00Z",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	for key, value := range want {
		t.Run(key, func(t *testing.T) {
			if got, sent := recorder.Param(key); !sent || got != value {
				t.Errorf("query %s = %q (sent %t), want %q", key, got, sent, value)
			}
		})
	}
}

// TestList_FilterDateThatDoesNotParse_IsRefusedBeforeAnyRequest verifies a
// time or date filter the SDK does not model is read before the request, so
// one that does not parse is refused naming its field and the form it takes
// rather than sent.
func TestList_FilterDateThatDoesNotParse_IsRefusedBeforeAnyRequest(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input ListInput
		want  string
	}{
		{"a day", ListInput{ProjectID: "42", StartDate: "not-a-date"}, "start_date must be a date"},
		{"an update bound", ListInput{ProjectID: "42", UpdatedAfter: "not-a-time"}, "updated_after must be an ISO 8601 timestamp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := List(t.Context(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("List() error = %v, want it to say %q", err, tc.want)
			}
		})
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
		testutil.RespondJSONWithPagination(w, http.StatusOK, covMilestoneListJSON,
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
// Get — canceled context
// ---------------------------------------------------------------------------.

// TestGet_CancelledContext verifies Get when cancelled context.
func TestGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Get(ctx, client, GetInput{ProjectID: "42", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Create — server error, canceled context
// ---------------------------------------------------------------------------.

// TestCreate_ServerError verifies Create when server error.
func TestCreate_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Title: "v1"})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestCreate_CancelledContext verifies Create when cancelled context.
func TestCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Create(ctx, client, CreateInput{ProjectID: "42", Title: "v1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Update — state_event, server error, canceled context
// ---------------------------------------------------------------------------.

// TestUpdate_WithStateEvent verifies Update when with state event.
func TestUpdate_WithStateEvent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, covMilestoneJSON)
	}))
	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "42", MilestoneIID: 1, StateEvent: "close",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestUpdate_ServerError verifies Update when server error.
func TestUpdate_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", MilestoneIID: 1, Title: "x"})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestUpdate_CancelledContext verifies Update when cancelled context.
func TestUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Update(ctx, client, UpdateInput{ProjectID: "42", MilestoneIID: 1, Title: "x"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Delete — canceled context
// ---------------------------------------------------------------------------.

// TestDelete_CancelledContext verifies Delete when cancelled context.
func TestDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	err := Delete(ctx, client, DeleteInput{ProjectID: "42", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// GetIssues — canceled context, pagination, no created_at
// ---------------------------------------------------------------------------.

// TestGetIssues_CancelledContext verifies GetIssues when cancelled context.
func TestGetIssues_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetIssues(ctx, client, GetIssuesInput{ProjectID: "42", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestGetIssues_WithPagination verifies GetIssues when with pagination.
func TestGetIssues_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		if r.URL.Query().Get("page") != "2" {
			t.Errorf("expected page=2, got %q", r.URL.Query().Get("page"))
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, covIssueJSON,
			testutil.PaginationHeaders{Page: "2", PerPage: "10", Total: "1", TotalPages: "1"})
	}))
	out, err := GetIssues(context.Background(), client, GetIssuesInput{
		ProjectID:    "42",
		MilestoneIID: 1,
		Page:         2, PerPage: 10,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.Page != 2 {
		t.Errorf("expected page 2, got %d", out.Pagination.Page)
	}
}

// TestGetIssues_NoCreatedAt verifies GetIssues when no created at.
func TestGetIssues_NoCreatedAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, covIssueNoDateJSON)
	}))
	out, err := GetIssues(context.Background(), client, GetIssuesInput{ProjectID: "42", MilestoneIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Issues[0].CreatedAt != "" {
		t.Errorf("expected empty CreatedAt, got %q", out.Issues[0].CreatedAt)
	}
}

// ---------------------------------------------------------------------------
// GetMergeRequests — canceled context, pagination, no created_at
// ---------------------------------------------------------------------------.

// TestGetMergeRequests_CancelledContext verifies GetMergeRequests when cancelled context.
func TestGetMergeRequests_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetMergeRequests(ctx, client, GetMergeRequestsInput{ProjectID: "42", MilestoneIID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestGetMergeRequests_WithPagination verifies GetMergeRequests when with pagination.
func TestGetMergeRequests_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		if r.URL.Query().Get("page") != "3" {
			t.Errorf("expected page=3, got %q", r.URL.Query().Get("page"))
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, covMRJSON,
			testutil.PaginationHeaders{Page: "3", PerPage: "5", Total: "1", TotalPages: "1"})
	}))
	out, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{
		ProjectID:    "42",
		MilestoneIID: 1,
		Page:         3, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.Page != 3 {
		t.Errorf("expected page 3, got %d", out.Pagination.Page)
	}
}

// TestGetMergeRequests_NoCreatedAt verifies GetMergeRequests when no created at.
func TestGetMergeRequests_NoCreatedAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, covMRNoDateJSON)
	}))
	out, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{ProjectID: "42", MilestoneIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.MergeRequests[0].CreatedAt != "" {
		t.Errorf("expected empty CreatedAt, got %q", out.MergeRequests[0].CreatedAt)
	}
}

// ---------------------------------------------------------------------------
// Formatters — additional coverage
// ---------------------------------------------------------------------------.

// TestFormatMarkdown_AllFields pins the whole milestone card: the heading
// carrying the milestone's reference, one list item per field GitLab sent, the
// description as the card's text, and the hints last.
func TestFormatMarkdown_AllFields(t *testing.T) {
	o := Output{
		ID: 1, IID: 1, ProjectID: 42, Title: "v1.0", Description: "First release",
		State: "active", StartDate: "2026-01-01", DueDate: "2026-03-31",
		WebURL: "https://example.com/-/milestones/1", CreatedAt: "2026-01-01T00:00:00Z",
		UpdatedAt: "2026-01-15T10:00:00Z", Expired: false,
	}

	md := FormatMarkdown(o)

	want := "## Milestone #1: v1.0\n\n" +
		"- **ID**: 1\n" +
		"- **IID**: 1\n" +
		"- **Project ID**: 42\n" +
		"- **State**: active\n" +
		"- **Start Date**: 1 Jan 2026\n" +
		"- **Due Date**: 31 Mar 2026\n" +
		"- **URL**: <https://example.com/-/milestones/1>\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **Updated**: 15 Jan 2026 10:00 UTC\n" +
		"- **Description**: First release\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'project.milestone_issues' to list the issues in this milestone\n" +
		"- Use action 'project.milestone_merge_requests' to list the merge requests in this milestone\n" +
		"- Use action 'project.milestone_update' to change this milestone's dates or state\n"
	if md != want {
		t.Errorf("FormatMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatMarkdown_ExpiredIsWarned pins the whole card of an expired
// milestone: the expiry is a warning line rather than the word "true", which
// read as a value GitLab stored.
func TestFormatMarkdown_ExpiredIsWarned(t *testing.T) {
	md := FormatMarkdown(Output{ID: 3, IID: 3, GroupID: 7, Title: "v0.9", State: "closed", Expired: true})

	want := "## Milestone #3: v0.9\n\n" +
		"- **ID**: 3\n" +
		"- **IID**: 3\n" +
		"- **Group ID**: 7\n" +
		"- **State**: closed\n" +
		"- " + toolutil.EmojiWarning + " **Expired**\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'project.milestone_issues' to list the issues in this milestone\n" +
		"- Use action 'project.milestone_merge_requests' to list the merge requests in this milestone\n" +
		"- Use action 'project.milestone_update' to change this milestone's dates or state\n"
	if md != want {
		t.Errorf("FormatMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatMarkdown_Minimal pins the whole card of a milestone GitLab sent
// nothing optional for: no date, description, URL or expiry row is written.
func TestFormatMarkdown_Minimal(t *testing.T) {
	md := FormatMarkdown(Output{ID: 2, IID: 2, Title: "v2.0", State: "closed"})

	want := "## Milestone #2: v2.0\n\n" +
		"- **ID**: 2\n" +
		"- **IID**: 2\n" +
		"- **State**: closed\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'project.milestone_issues' to list the issues in this milestone\n" +
		"- Use action 'project.milestone_merge_requests' to list the merge requests in this milestone\n" +
		"- Use action 'project.milestone_update' to change this milestone's dates or state\n"
	if md != want {
		t.Errorf("FormatMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListMarkdownString_Empty pins the whole render of a project with
// no milestones: one sentence and nothing else.
func TestFormatListMarkdownString_Empty(t *testing.T) {
	if got, want := FormatListMarkdownString(ListOutput{}), "No milestones found.\n"; got != want {
		t.Errorf("FormatListMarkdownString() = %q, want %q", got, want)
	}
}

// TestFormatListMarkdownString_WithExpired pins the whole milestone table: the
// counted heading, the IID linked to the milestone, the expiry as a glyph
// rather than the words Yes and No, a dash where GitLab sent no due date, and
// the guidance section last.
func TestFormatListMarkdownString_WithExpired(t *testing.T) {
	out := ListOutput{
		Milestones: []Output{
			{IID: 1, Title: "v1.0", State: "active", DueDate: "2026-03-31", Expired: true, WebURL: "https://gitlab.example.com/-/milestones/1"},
			{IID: 2, Title: "v2.0", State: "active"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2},
	}

	md := FormatListMarkdownString(out)

	want := "## Milestones (2)\n\n" +
		"| IID | Title | State | Due Date | Expired |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| [1](https://gitlab.example.com/-/milestones/1) | v1.0 | active | 31 Mar 2026 | " + toolutil.EmojiSuccess + " |\n" +
		"| 2 | v2.0 | active | - | " + toolutil.EmojiCross + " |\n\n" +
		"2 items total\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'project.milestone_get' to read one milestone by its IID\n" +
		"- Use action 'project.milestone_create' to add a new milestone to the project\n"
	if md != want {
		t.Errorf("FormatListMarkdownString()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListMarkdown verifies FormatListMarkdown.
func TestFormatListMarkdown(t *testing.T) {
	out := ListOutput{
		Milestones: []Output{{IID: 1, Title: "v1.0", State: "active"}},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	}
	result := FormatListMarkdown(out)
	if result == nil {
		t.Fatal("result is nil")
	}
}

// TestFormatIssuesMarkdownString_Empty pins the whole render of a milestone
// with no issues: one sentence and nothing else.
func TestFormatIssuesMarkdownString_Empty(t *testing.T) {
	if got, want := FormatIssuesMarkdownString(MilestoneIssuesOutput{}), "No milestone issues found.\n"; got != want {
		t.Errorf("FormatIssuesMarkdownString() = %q, want %q", got, want)
	}
}

// TestFormatIssuesMarkdownString_WithIssues pins the whole issue table: the
// counted heading, the IID linked to the issue, the state with the glyph its
// domain gives it, the assignees as handles, the labels and the due date
// escaped for a cell, and the creation instant in the display form rather than
// as the RFC 3339 string GitLab sent. An assignee whose username is empty adds
// no stray "@".
func TestFormatIssuesMarkdownString_WithIssues(t *testing.T) {
	out := MilestoneIssuesOutput{
		Issues: []IssueItem{
			{
				IID: 1, Title: "Bug fix", State: "opened", CreatedAt: "2026-01-05T00:00:00Z", WebURL: "https://gitlab.example.com/-/issues/1",
				Assignees: []*toolutil.IssueUserOutput{{Username: "alice"}, {Username: ""}, {Username: "b|ob"}},
				Labels:    []string{"bug", "p|1"}, DueDate: "2026-02-01",
			},
			{IID: 2, Title: "Feature", State: "closed"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2},
	}

	md := FormatIssuesMarkdownString(out)

	want := "## Milestone Issues (2)\n\n" +
		"| IID | Title | State | Assignees | Labels | Due | Created |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		"| [#1](https://gitlab.example.com/-/issues/1) | Bug fix | " + toolutil.EmojiGreen + " opened | @alice, @b&#124;ob | bug, p&#124;1 | 1 Feb 2026 | 5 Jan 2026 00:00 UTC |\n" +
		"| #2 | Feature | " + toolutil.EmojiRed + " closed |  |  |  |  |\n\n" +
		"2 items total\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'issue.get' to read one of these issues in full\n" +
		"- Use action 'project.milestone_merge_requests' to see the merge requests in this milestone instead\n"
	if md != want {
		t.Errorf("FormatIssuesMarkdownString()\n got %q\nwant %q", md, want)
	}
}

// TestFormatIssuesMarkdown verifies FormatIssuesMarkdown.
func TestFormatIssuesMarkdown(t *testing.T) {
	out := MilestoneIssuesOutput{
		Issues:     []IssueItem{{IID: 1, Title: "x", State: "opened"}},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	}
	result := FormatIssuesMarkdown(out)
	if result == nil {
		t.Fatal("result is nil")
	}
}

// TestFormatMergeRequestsMarkdownString_Empty pins the whole render of a
// milestone with no merge requests: one sentence and nothing else.
func TestFormatMergeRequestsMarkdownString_Empty(t *testing.T) {
	if got, want := FormatMergeRequestsMarkdownString(MilestoneMergeRequestsOutput{}), "No milestone merge requests found.\n"; got != want {
		t.Errorf("FormatMergeRequestsMarkdownString() = %q, want %q", got, want)
	}
}

// TestFormatMergeRequestsMarkdownString_WithMRs pins the whole merge request
// table: the counted heading, the reference linked to the merge request, the
// state with its glyph, the author as a handle, both branches escaped, and the
// creation instant in the display form. A row whose author GitLab did not send
// leaves the cell empty.
func TestFormatMergeRequestsMarkdownString_WithMRs(t *testing.T) {
	out := MilestoneMergeRequestsOutput{
		MergeRequests: []MergeRequestItem{
			{
				IID: 1, Title: "Feature X", State: "merged", SourceBranch: "feat-x", TargetBranch: "main", CreatedAt: "2026-02-01T00:00:00Z",
				WebURL: "https://gitlab.example.com/-/merge_requests/1", Author: &toolutil.MergeRequestAuthorOutput{Username: "carol"},
			},
			{IID: 2, Title: "Fix Y", State: "opened", SourceBranch: "fix-y", TargetBranch: "main"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2},
	}

	md := FormatMergeRequestsMarkdownString(out)

	want := "## Milestone Merge Requests (2)\n\n" +
		"| IID | Title | State | Author | Source | Target | Created |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		"| [!1](https://gitlab.example.com/-/merge_requests/1) | Feature X | " + toolutil.EmojiPurple + " merged | @carol | feat-x | main | 1 Feb 2026 00:00 UTC |\n" +
		"| !2 | Fix Y | " + toolutil.EmojiGreen + " opened |  | fix-y | main |  |\n\n" +
		"2 items total\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'merge_request.get' to read one of these merge requests in full\n" +
		"- Use action 'project.milestone_issues' to see the issues in this milestone instead\n"
	if md != want {
		t.Errorf("FormatMergeRequestsMarkdownString()\n got %q\nwant %q", md, want)
	}
}

// TestFormatMarkdownStrings_MissingState_LeaveTheStateCellEmpty pins what both
// tables print where GitLab sent no state. The glyph helpers answer an unknown
// state with a question mark, so writing one unconditionally would put "state
// unknown" in a row about an object whose state was never in question; an
// empty cell says the value is absent, which is what happened.
func TestFormatMarkdownStrings_MissingState_LeaveTheStateCellEmpty(t *testing.T) {
	t.Run("issues", func(t *testing.T) {
		md := FormatIssuesMarkdownString(MilestoneIssuesOutput{
			Issues: []IssueItem{{IID: 7, Title: "Stateless"}},
		})
		if !strings.Contains(md, "| #7 | Stateless |  |  |  |  |  |\n") {
			t.Errorf("issue row did not leave the state cell empty:\n%s", md)
		}
		if strings.Contains(md, toolutil.EmojiQuestion) {
			t.Errorf("issue row marked an absent state as unknown:\n%s", md)
		}
	})

	t.Run("merge requests", func(t *testing.T) {
		md := FormatMergeRequestsMarkdownString(MilestoneMergeRequestsOutput{
			MergeRequests: []MergeRequestItem{{IID: 7, Title: "Stateless", SourceBranch: "a", TargetBranch: "b"}},
		})
		if !strings.Contains(md, "| !7 | Stateless |  |  | a | b |  |\n") {
			t.Errorf("merge request row did not leave the state cell empty:\n%s", md)
		}
		if strings.Contains(md, toolutil.EmojiQuestion) {
			t.Errorf("merge request row marked an absent state as unknown:\n%s", md)
		}
	})
}

// TestFormatMergeRequestsMarkdown verifies FormatMergeRequestsMarkdown.
func TestFormatMergeRequestsMarkdown(t *testing.T) {
	out := MilestoneMergeRequestsOutput{
		MergeRequests: []MergeRequestItem{{IID: 1, Title: "x", State: "merged", SourceBranch: "a", TargetBranch: "main"}},
		Pagination:    toolutil.PaginationOutput{TotalItems: 1},
	}
	result := FormatMergeRequestsMarkdown(out)
	if result == nil {
		t.Fatal("result is nil")
	}
}

// TestFormatMilestoneNotFound verifies not-found result formatting for milestones.
func TestFormatMilestoneNotFound(t *testing.T) {
	result := formatMilestoneNotFound(milestoneNotFoundOutput{Identifier: "IID 9 in project 42"})
	if result == nil || !result.IsError {
		t.Fatalf("formatMilestoneNotFound() = %+v, want error result", result)
	}
}

// ---------------------------------------------------------------------------
// ActionSpecs route coverage
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata verifies canonical metadata for milestone actions.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	specs := ActionSpecs(client)
	byTool := milestoneSpecsByTool(t, specs)

	if len(specs) != 9 {
		t.Fatalf("len(ActionSpecs) = %d, want 9", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "milestones" {
			t.Fatalf("OwnerPackage for %s = %q, want milestones", spec.Name, spec.OwnerPackage)
		}
	}

	list := byTool["gitlab_milestone_list"]
	if list.Usage == "" || len(list.Aliases) == 0 {
		t.Fatalf("gitlab_milestone_list metadata incomplete: usage=%q aliases=%d", list.Usage, len(list.Aliases))
	}

	get := byTool["gitlab_milestone_get"]
	if get.Usage == "" || len(get.Aliases) == 0 || get.ParameterGuidance["milestone_iid"].SemanticRole == "" {
		t.Fatalf("gitlab_milestone_get metadata incomplete: usage=%q aliases=%d guidance(milestone_iid)=%q", get.Usage, len(get.Aliases), get.ParameterGuidance["milestone_iid"].SemanticRole)
	}

	create := byTool["gitlab_milestone_create"]
	if create.Usage == "" || len(create.Aliases) == 0 {
		t.Fatalf("gitlab_milestone_create metadata incomplete: usage=%q aliases=%d", create.Usage, len(create.Aliases))
	}
}

// TestActionSpecs_PromoteAndBurndown_Classification holds the two actions
// client-go v3.18.0 added to what each does to GitLab. A promotion deletes
// the project milestone and every milestone of its title in the group's
// projects, which no route undoes, so it asks for confirmation; a second call
// finds nothing left to promote, so it is idempotent. The burndown is a read
// GitLab serves from Premium.
func TestActionSpecs_PromoteAndBurndown_Classification(t *testing.T) {
	byTool := milestoneSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())))

	promote := byTool["gitlab_milestone_promote"]
	if promote.Name != "milestone_promote" || !promote.Destructive || promote.ReadOnly || !promote.Idempotent || promote.Edition != "" {
		t.Errorf("gitlab_milestone_promote = name %q destructive %v read-only %v idempotent %v edition %q, want milestone_promote, destructive, idempotent, Free",
			promote.Name, promote.Destructive, promote.ReadOnly, promote.Idempotent, promote.Edition)
	}
	burndown := byTool["gitlab_milestone_burndown_events"]
	if burndown.Name != "milestone_burndown" || burndown.Destructive || !burndown.ReadOnly || burndown.Edition != "premium" {
		t.Errorf("gitlab_milestone_burndown_events = name %q destructive %v read-only %v edition %q, want milestone_burndown, a read, premium",
			burndown.Name, burndown.Destructive, burndown.ReadOnly, burndown.Edition)
	}
	for _, spec := range []toolutil.ActionSpec{promote, burndown} {
		t.Run(spec.IndividualTool.Name, func(t *testing.T) {
			if !strings.Contains(spec.IndividualTool.Description, "Returns:") || !strings.Contains(spec.IndividualTool.Description, "See also:") {
				t.Errorf("description = %q, want the Returns: and See also: form", spec.IndividualTool.Description)
			}
		})
	}
}

// TestActionSpecs_CallAllRoutes validates milestone routes across multiple scenarios.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	const milestonePath = "/api/v4/projects/42/milestones"

	mux := http.NewServeMux()
	mux.HandleFunc(milestonePath, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			testutil.RespondJSONWithPagination(w, http.StatusOK, covMilestoneListJSON,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
		case http.MethodPost:
			testutil.RespondJSON(w, http.StatusCreated, covMilestoneJSON)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc(milestonePath+"/1", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			testutil.RespondJSON(w, http.StatusOK, covMilestoneJSON)
		case http.MethodPut:
			testutil.RespondJSON(w, http.StatusOK, covMilestoneJSON)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc(milestonePath+"/1/issues", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, covIssueJSON,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	})
	mux.HandleFunc(milestonePath+"/1/merge_requests", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, covMRJSON,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	})
	mux.HandleFunc("POST "+milestonePath+"/1/promote", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `200`)
	})
	mux.HandleFunc("GET "+milestonePath+"/1/burndown_events", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"created_at":"2026-03-01T10:00:00Z","weight":1,"action":"created"}]`)
	})

	client := testutil.NewTestClient(t, mux)
	byTool := milestoneSpecsByTool(t, ActionSpecs(client))

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_milestone_list", map[string]any{"project_id": "42"}},
		{"gitlab_milestone_get", map[string]any{"project_id": "42", "milestone_iid": float64(1)}},
		{"gitlab_milestone_create", map[string]any{"project_id": "42", "title": "v1.0"}},
		{"gitlab_milestone_update", map[string]any{"project_id": "42", "milestone_iid": float64(1), "title": "v1.1"}},
		{"gitlab_milestone_delete", map[string]any{"project_id": "42", "milestone_iid": float64(1)}},
		{"gitlab_milestone_issues", map[string]any{"project_id": "42", "milestone_iid": float64(1)}},
		{"gitlab_milestone_merge_requests", map[string]any{"project_id": "42", "milestone_iid": float64(1)}},
		{"gitlab_milestone_promote", map[string]any{"project_id": "42", "milestone_iid": float64(1)}},
		{"gitlab_milestone_burndown_events", map[string]any{"project_id": "42", "milestone_iid": float64(1)}},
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

// TestActionSpecs_MilestoneGetRoute verifies the canonical milestone get route output.
func TestActionSpecs_MilestoneGetRoute(t *testing.T) {
	const listJSON = `[{"id":99,"iid":3,"project_id":42,"title":"M3","description":"","state":"active"}]`
	const getJSON = `{"id":99,"iid":3,"project_id":42,"title":"M3","description":"","state":"active"}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v4/projects/42/milestones/99"):
			testutil.RespondJSON(w, http.StatusOK, getJSON)
		case strings.HasPrefix(r.URL.Path, "/api/v4/projects/42/milestones"):
			testutil.RespondJSON(w, http.StatusOK, listJSON)
		default:
			http.NotFound(w, r)
		}
	})
	client := testutil.NewTestClient(t, handler)
	byTool := milestoneSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_milestone_get"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "milestone_iid": 3})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(Output)
	if !ok {
		t.Fatalf("result type = %T, want Output", result)
	}
	if out.IID != 3 || out.ID != 99 {
		t.Fatalf("milestone output = %#v, want IID 3 ID 99", out)
	}
}

// TestActionSpecs_MilestoneGetRouteNotFound verifies get route converts 404 into a not-found result.
func TestActionSpecs_MilestoneGetRouteNotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	byTool := milestoneSpecsByTool(t, ActionSpecs(client))

	for _, tt := range []struct {
		name  string
		input map[string]any
		want  string
	}{
		{
			// JSON numbers of eight digits, which reach the route as float64s.
			// The milestone used to be named 3.1234567e+07, and the project,
			// read as a string, not at all.
			name:  "JSON numbers",
			input: map[string]any{"project_id": float64(12345678), "milestone_iid": float64(31234567)},
			want:  "IID 31234567 in project 12345678",
		},
		{
			// Both under their documented aliases, which the meta surface
			// hands the route as written: read from the map as it arrived
			// they named IID <nil> in project <nil>.
			name:  "documented aliases",
			input: map[string]any{"project_path": "group/project", "iid": float64(31234567)},
			want:  "IID 31234567 in project group/project",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result, err := byTool["gitlab_milestone_get"].Route.Handler(t.Context(), tt.input)
			if err != nil {
				t.Fatalf("Route.Handler error: %v", err)
			}
			if notFound, ok := result.(milestoneNotFoundOutput); !ok || notFound.Identifier != tt.want {
				t.Fatalf("result = %#v, want milestoneNotFoundOutput naming %s", result, tt.want)
			}
		})
	}
}

// TestActionSpecs_MilestoneGetRoute_InstanceFailureStaysAnError pins the other
// side of the get route's 404 conversion: only a 404 becomes the not-found
// card. An instance that failed reported as "milestone does not exist" tells a
// model the wrong thing to do next, since it would stop retrying and start
// creating.
func TestActionSpecs_MilestoneGetRoute_InstanceFailureStaysAnError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/42/milestones", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covMilestoneListJSON)
	})
	mux.HandleFunc("/api/v4/projects/42/milestones/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusInternalServerError, `{"message":"500 Internal Server Error"}`)
	})
	client := testutil.NewTestClient(t, mux)
	byTool := milestoneSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_milestone_get"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "milestone_iid": 1})
	if err == nil {
		t.Fatalf("Route.Handler() error = nil, want the instance failure; result = %#v", result)
	}
	if _, ok := result.(milestoneNotFoundOutput); ok {
		t.Errorf("a 500 was reported as a missing milestone: %#v", result)
	}
}

// TestMilestoneOptionsForAction_UnknownName_KeepsTheBaseMetadata holds the
// switch to being a customization layer over usable defaults: every name
// ActionSpecs registers is customized, and one it does not name still carries
// the owner package, tags and individual tool a surface needs to project it.
func TestMilestoneOptionsForAction_UnknownName_KeepsTheBaseMetadata(t *testing.T) {
	const baseUsage = "Use to execute milestones domain action."

	fallback := milestoneOptionsForAction("milestone_unmapped", "gitlab_milestone_unmapped")
	if fallback.Usage != baseUsage {
		t.Errorf("Usage for an unmapped action = %q, want the base %q", fallback.Usage, baseUsage)
	}
	if fallback.OwnerPackage != "milestones" || len(fallback.Tags) == 0 || len(fallback.RelatedActions) == 0 {
		t.Errorf("unmapped action lost its base metadata: %#v", fallback)
	}
	if fallback.IndividualTool.Name != "gitlab_milestone_unmapped" || fallback.IndividualTool.Title == "" {
		t.Errorf("IndividualTool for an unmapped action = %#v, want the name it was given and a title", fallback.IndividualTool)
	}

	client := testutil.NewTestClient(t, http.NewServeMux())
	for _, spec := range ActionSpecs(client) {
		t.Run(spec.IndividualTool.Name, func(t *testing.T) {
			if spec.Usage == baseUsage {
				t.Errorf("%s fell through to the base usage: no case names it", spec.Name)
			}
		})
	}
}

// milestoneSpecsByTool supports milestone specs by tool assertions in milestones tests.
func milestoneSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}

// TestList_IncludeParentMilestones verifies List forwards the deprecated
// include_parent_milestones flag (1:1 SDK field coverage).
func TestList_IncludeParentMilestones(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("include_parent_milestones") != "true" {
			t.Errorf("expected include_parent_milestones=true, got %q", r.URL.Query().Get("include_parent_milestones"))
		}
		testutil.RespondJSON(w, http.StatusOK, covMilestoneListJSON)
	}))
	_, err := List(context.Background(), client, ListInput{ProjectID: "42", IncludeParentMilestones: true})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestList_Sort_SendsNoOrderBy verifies List forwards a named sort order and
// the all state, and no order_by, which GET /projects/:id/milestones does not
// declare (issue 1670).
func TestList_Sort_SendsNoOrderBy(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if got := q.Get("order_by"); got != "" {
			t.Errorf("order_by = %q, want none: the route declares no order_by", got)
		}
		if got := q.Get("sort"); got != "start_date_desc" {
			t.Errorf("sort = %q, want start_date_desc", got)
		}
		if got := q.Get("state"); got != "all" {
			t.Errorf("state = %q, want all", got)
		}
		testutil.RespondJSON(w, http.StatusOK, covMilestoneListJSON)
	}))
	_, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
		State:     "all",
		Sort:      "start_date_desc",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestGetIssues_SendsNoOrdering verifies GetIssues sends no order_by or sort,
// which the milestone issues route does not declare (issue 1670).
func TestGetIssues_SendsNoOrdering(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones+"/1/issues" {
			q := r.URL.Query()
			if got := q.Get("order_by"); got != "" {
				t.Errorf("order_by = %q, want none: the route declares no order_by", got)
			}
			if got := q.Get("sort"); got != "" {
				t.Errorf("sort = %q, want none: the route declares no sort", got)
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))
	_, err := GetIssues(context.Background(), client, GetIssuesInput{
		ProjectID:    "42",
		MilestoneIID: 1,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestGetMergeRequests_SendsNoOrdering verifies GetMergeRequests sends no
// order_by or sort, which the milestone merge requests route does not declare
// (issue 1670).
func TestGetMergeRequests_SendsNoOrdering(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones && r.URL.Query().Get("iids[]") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"project_id":42,"title":"v1.0"}]`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones+"/1/merge_requests" {
			q := r.URL.Query()
			if got := q.Get("order_by"); got != "" {
				t.Errorf("order_by = %q, want none: the route declares no order_by", got)
			}
			if got := q.Get("sort"); got != "" {
				t.Errorf("sort = %q, want none: the route declares no sort", got)
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))
	_, err := GetMergeRequests(context.Background(), client, GetMergeRequestsInput{
		ProjectID:    "42",
		MilestoneIID: 1,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// ---------- Promote ----------.

// promoteListJSON is the IID lookup's answer for milestone 3 of project 42,
// whose global ID (77) differs from its IID so that a promotion addressed by
// the IID would reach no route of the mock.
const promoteListJSON = `[{"id":77,"iid":3,"project_id":42,"title":"Sprint 9","state":"active"}]`

// TestPromote_PromotesTheResolvedMilestone_AndNamesItsTitle verifies that the
// promotion is sent for the global ID the IID resolves to, as a POST with no
// body, and that the confirmation carries the title the lookup read, since
// GitLab answers the promotion with no milestone.
func TestPromote_PromotesTheResolvedMilestone_AndNamesItsTitle(t *testing.T) {
	var promoted bool
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones:
			if got := r.URL.Query()["iids[]"]; !reflect.DeepEqual(got, []string{"3"}) {
				t.Errorf("lookup iids[] = %v, want [3]", got)
			}
			testutil.RespondJSON(w, http.StatusOK, promoteListJSON)
		case r.Method == http.MethodPost && r.URL.Path == pathProjectMilestones+"/77/promote":
			promoted = true
			// GitLab's route sets the status and presents nothing.
			testutil.RespondJSON(w, http.StatusOK, `200`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))

	out, err := Promote(t.Context(), client, PromoteInput{ProjectID: "42", MilestoneIID: 3})
	if err != nil {
		t.Fatalf("Promote() error: %v", err)
	}
	if !promoted {
		t.Fatal("Promote() returned without sending the promotion")
	}
	want := PromoteOutput{
		Status: "success",
		Title:  "Sprint 9",
		Message: "Project milestone 3 (Sprint 9) is now a milestone of the project's group. GitLab moved its issues and " +
			"merge requests to the group milestone and deleted every milestone of that title in the projects directly under the group.",
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("Promote() = %#v, want %#v", out, want)
	}
}

// TestPromote_MissingParams verifies both required inputs are refused before
// any request is sent.
func TestPromote_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	tests := []struct {
		name  string
		input PromoteInput
		want  string
	}{
		{name: "project_id", input: PromoteInput{MilestoneIID: 3}, want: "project_id is required"},
		{name: "milestone_iid", input: PromoteInput{ProjectID: "42"}, want: "milestone_iid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Promote(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Promote(%+v) error = %v, want one naming %q", tt.input, err, tt.want)
			}
		})
	}
}

// TestPromote_UnknownIID_IsRefusedBeforeThePromotion verifies an IID the
// project does not hold stops the action at the lookup, naming the IID.
func TestPromote_UnknownIID_IsRefusedBeforeThePromotion(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	_, err := Promote(t.Context(), client, PromoteInput{ProjectID: "42", MilestoneIID: 3})
	if err == nil || !strings.Contains(err.Error(), "milestonePromote: milestone with IID 3 not found") {
		t.Errorf("Promote() error = %v, want the lookup's not-found", err)
	}
}

// TestPromote_Refusals verifies what each refusal tells a model: a permission
// refusal names the group the project has to belong to and the role it takes
// there, whatever status GitLab chose for it, and any other refusal carries
// GitLab's own message without that hint.
func TestPromote_Refusals(t *testing.T) {
	const roleHint = "the project to belong to a group and the Planner role or higher in that group"
	tests := []struct {
		name     string
		status   int
		body     string
		want     string
		wantHint bool
	}{
		{name: "a personal project or a missing role", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, want: "403", wantHint: true},
		{name: "a refused promotion", status: http.StatusBadRequest, body: `{"message":"Promotion failed - Title has already been taken"}`, want: "Promotion failed - Title has already been taken"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					testutil.RespondJSON(w, http.StatusOK, promoteListJSON)
					return
				}
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := Promote(t.Context(), client, PromoteInput{ProjectID: "42", MilestoneIID: 3})
			if err == nil {
				t.Fatal(errExpectedNil)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Promote() error = %q, want it to carry %q", err, tt.want)
			}
			if got := strings.Contains(err.Error(), roleHint); got != tt.wantHint {
				t.Errorf("Promote() error = %q, carries the role hint = %v, want %v", err, got, tt.wantHint)
			}
		})
	}
}

// TestPromote_CarriesTheContext verifies the first request, the IID lookup,
// carries the caller's context, so an abandoned call stops there rather than
// going on to promote.
func TestPromote_CarriesTheContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, promoteListJSON)
	})
	if _, err := Promote(ctx, client, PromoteInput{ProjectID: "42", MilestoneIID: 3}); !errors.Is(err, context.Canceled) {
		t.Errorf("Promote() error = %v, want context.Canceled", err)
	}
}

// TestFormatPromoteMarkdown verifies the confirmation says what GitLab did and
// sends a model to the group milestone list for the milestone GitLab did not
// return, with the title escaped like any value GitLab authored, in the
// message that names it as well.
func TestFormatPromoteMarkdown(t *testing.T) {
	md := FormatPromoteMarkdown(PromoteOutput{
		Status:  "success",
		Title:   "Sprint | 9",
		Message: "Project milestone 3 (Sprint | 9) is now a milestone of the project's group.",
	})
	// A heading is escaped for a heading, where a pipe is no cell boundary.
	want := "## Milestone promoted: Sprint | 9\n\n" +
		"- **Title**: Sprint &#124; 9\n\n" +
		"Project milestone 3 (Sprint &#124; 9) is now a milestone of the project's group.\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'group.group_milestone_list' to find the group milestone by its title\n"
	if md != want {
		t.Errorf("FormatPromoteMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatPromoteMarkdown_HostileTitle_IsTextInTheMessage verifies the
// message a promotion is confirmed with, which names the milestone by its
// title: a title holding a tag and an address reaches the note as the text it
// is, where it used to reach it raw, a live anchor and a link GFM opens.
func TestFormatPromoteMarkdown_HostileTitle_IsTextInTheMessage(t *testing.T) {
	md := FormatPromoteMarkdown(promotedOutput(3, `<a href="http://attacker.invalid">x</a> www.attacker.invalid`))
	if want := "\nProject milestone 3 (" + `&lt;a href="http\://attacker.invalid">x&lt;/a> www\.attacker.invalid` + ") is now"; !strings.Contains(md, want) {
		t.Errorf("FormatPromoteMarkdown() = %q, want the message to hold %q", md, want)
	}
}

// ---------- Burndown chart events ----------.

// TestGetBurndownChartEvents_ReadsEveryEvent verifies the events are read
// from the global ID the IID resolves to with no paging parameter, since
// GitLab presents the whole burndown and pages nothing, and that each event
// keeps what GitLab sent: a null weight stays absent and a weight of 0 stays
// 0.
func TestGetBurndownChartEvents_ReadsEveryEvent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones:
			testutil.RespondJSON(w, http.StatusOK, promoteListJSON)
		case r.Method == http.MethodGet && r.URL.Path == pathProjectMilestones+"/77/burndown_events":
			if r.URL.RawQuery != "" {
				t.Errorf("burndown query = %q, want none", r.URL.RawQuery)
			}
			testutil.RespondJSON(w, http.StatusOK, `[
				{"created_at":"2026-03-01T10:00:00Z","weight":3,"action":"created"},
				{"created_at":"2026-03-02T11:00:00Z","weight":null,"action":"closed"},
				{"created_at":"2026-03-03T12:00:00Z","weight":0,"action":"reopened"}
			]`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))

	out, err := GetBurndownChartEvents(t.Context(), client, GetBurndownChartEventsInput{ProjectID: "42", MilestoneIID: 3})
	if err != nil {
		t.Fatalf("GetBurndownChartEvents() error: %v", err)
	}
	three, zero := int64(3), int64(0)
	want := []BurndownChartEventItem{
		{CreatedAt: "2026-03-01T10:00:00Z", Weight: &three, Action: "created"},
		{CreatedAt: "2026-03-02T11:00:00Z", Action: "closed"},
		{CreatedAt: "2026-03-03T12:00:00Z", Weight: &zero, Action: "reopened"},
	}
	if !reflect.DeepEqual(out.Events, want) {
		t.Errorf("GetBurndownChartEvents() events = %+v, want %+v", out.Events, want)
	}
}

// TestGetBurndownChartEvents_MissingFields verifies an event GitLab sent
// without a time or an action converts to empty strings rather than failing.
func TestGetBurndownChartEvents_MissingFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectMilestones {
			testutil.RespondJSON(w, http.StatusOK, promoteListJSON)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"weight":2}]`)
	}))
	out, err := GetBurndownChartEvents(t.Context(), client, GetBurndownChartEventsInput{ProjectID: "42", MilestoneIID: 3})
	if err != nil {
		t.Fatalf("GetBurndownChartEvents() error: %v", err)
	}
	two := int64(2)
	if want := []BurndownChartEventItem{{Weight: &two}}; !reflect.DeepEqual(out.Events, want) {
		t.Errorf("GetBurndownChartEvents() events = %+v, want %+v", out.Events, want)
	}
}

// TestGetBurndownChartEvents_MissingParams verifies both required inputs are
// refused before any request is sent.
func TestGetBurndownChartEvents_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	tests := []struct {
		name  string
		input GetBurndownChartEventsInput
		want  string
	}{
		{name: "project_id", input: GetBurndownChartEventsInput{MilestoneIID: 3}, want: "project_id is required"},
		{name: "milestone_iid", input: GetBurndownChartEventsInput{ProjectID: "42"}, want: "milestone_iid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := GetBurndownChartEvents(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("GetBurndownChartEvents(%+v) error = %v, want one naming %q", tt.input, err, tt.want)
			}
		})
	}
}

// TestGetBurndownChartEvents_UnknownIID_IsRefusedAtTheLookup verifies an IID
// the project does not hold stops the action before the burndown route.
func TestGetBurndownChartEvents_UnknownIID_IsRefusedAtTheLookup(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectMilestones {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	_, err := GetBurndownChartEvents(t.Context(), client, GetBurndownChartEventsInput{ProjectID: "42", MilestoneIID: 3})
	if err == nil || !strings.Contains(err.Error(), "milestoneBurndownEvents: milestone with IID 3 not found") {
		t.Errorf("GetBurndownChartEvents() error = %v, want the lookup's not-found", err)
	}
}

// TestGetBurndownChartEvents_Refusals verifies the hint each refusal carries:
// GitLab answers 405 where the license draws no burndown chart, a Free
// instance has no such route and answers 404, and any other failure carries
// neither hint.
func TestGetBurndownChartEvents_Refusals(t *testing.T) {
	const licenseHint = "GitLab draws a burndown chart only where the license includes milestone charts and issue weights"
	const routeHint = "a Free instance has no burndown route and answers 404"
	tests := []struct {
		name   string
		status int
		hint   string
	}{
		{name: "license without milestone charts", status: http.StatusMethodNotAllowed, hint: licenseHint},
		{name: "a Free instance", status: http.StatusNotFound, hint: routeHint},
		{name: "an instance failure", status: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == pathProjectMilestones {
					testutil.RespondJSON(w, http.StatusOK, promoteListJSON)
					return
				}
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := GetBurndownChartEvents(t.Context(), client, GetBurndownChartEventsInput{ProjectID: "42", MilestoneIID: 3})
			if err == nil {
				t.Fatal(errExpectedNil)
			}
			if got, want := strings.Contains(err.Error(), licenseHint), tt.hint == licenseHint; got != want {
				t.Errorf("GetBurndownChartEvents() error = %q, carries the license hint = %v, want %v", err, got, want)
			}
			if got, want := strings.Contains(err.Error(), routeHint), tt.hint == routeHint; got != want {
				t.Errorf("GetBurndownChartEvents() error = %q, carries the Free instance hint = %v, want %v", err, got, want)
			}
		})
	}
}

// TestGetBurndownChartEvents_CarriesTheContext verifies the first request
// carries the caller's context.
func TestGetBurndownChartEvents_CarriesTheContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, promoteListJSON)
	})
	if _, err := GetBurndownChartEvents(ctx, client, GetBurndownChartEventsInput{ProjectID: "42", MilestoneIID: 3}); !errors.Is(err, context.Canceled) {
		t.Errorf("GetBurndownChartEvents() error = %v, want context.Canceled", err)
	}
}

// TestFormatBurndownChartEventsMarkdownString verifies the events table: the
// time formatted, a weight GitLab sent as null shown as a dash rather than as
// a weight of 0, a weight of 0 shown as 0, and the action escaped for a cell.
func TestFormatBurndownChartEventsMarkdownString(t *testing.T) {
	zero := int64(0)
	md := FormatBurndownChartEventsMarkdownString(BurndownChartEventsOutput{Events: []BurndownChartEventItem{
		{CreatedAt: "2026-03-01T10:00:00Z", Weight: &zero, Action: "created"},
		{CreatedAt: "2026-03-02T11:00:00Z", Action: "closed|x"},
	}})
	want := "## Burndown Chart Events (2)\n\n" +
		"| Created At | Weight | Action |\n" +
		"| --- | --- | --- |\n" +
		"| 1 Mar 2026 10:00 UTC | 0 | created |\n" +
		"| 2 Mar 2026 11:00 UTC | - | closed&#124;x |\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'project.milestone_issues' to see the issues whose weight these events moved\n"
	if md != want {
		t.Errorf("FormatBurndownChartEventsMarkdownString()\n got %q\nwant %q", md, want)
	}
	const wantEmpty = "No burndown chart events found.\n"
	if got := FormatBurndownChartEventsMarkdownString(BurndownChartEventsOutput{}); got != wantEmpty {
		t.Errorf("FormatBurndownChartEventsMarkdownString(empty) = %q, want %q", got, wantEmpty)
	}
}

// TestMilestoneItems_EmbeddedUsers_ArePublishedWhole pins that the author,
// assignees and reviewers of a milestone's issues and merge requests, which
// GitLab renders with UserBasic, carry the public_email and locked
// client-go's BasicUser does not model.
func TestMilestoneItems_EmbeddedUsers_ArePublishedWhole(t *testing.T) {
	item := `{"id":1,"iid":1,"project_id":42,"title":"t","state":"opened","author":` + testutil.EmbeddedUserJSON +
		`,"assignees":[` + testutil.EmbeddedUserJSON + `],"reviewers":[` + testutil.EmbeddedUserJSON + `]}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/42/milestones":
			testutil.RespondJSON(w, http.StatusOK, `[{"id":10,"iid":1}]`)
		case "/api/v4/projects/42/milestones/10/issues", "/api/v4/projects/42/milestones/10/merge_requests":
			testutil.RespondJSON(w, http.StatusOK, "["+item+"]")
		default:
			http.NotFound(w, r)
		}
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "issues", Users: 2, Call: func() (any, error) {
			return GetIssues(t.Context(), client, GetIssuesInput{ProjectID: "42", MilestoneIID: 1})
		}},
		{Name: "merge requests", Users: 3, Bots: 1, Call: func() (any, error) {
			return GetMergeRequests(t.Context(), client, GetMergeRequestsInput{ProjectID: "42", MilestoneIID: 1})
		}},
	})
}
