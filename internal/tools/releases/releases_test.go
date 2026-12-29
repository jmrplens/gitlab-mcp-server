// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// releases_test.go contains unit tests for GitLab release operations
// (create, update, delete, get, list). Tests use httptest to mock the
// GitLab Releases API and verify both success and error paths.
package releases

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestReleaseWrites_ParamsClientGoLacks_AreSentOnlyWhenGiven verifies the
// milestones named by ID and the catalog switch reach the body, that [] on an
// update is sent, which is what detaches every milestone, and that a call
// naming none of them sends none.
func TestReleaseWrites_ParamsClientGoLacks_AreSentOnlyWhenGiven(t *testing.T) {
	const answer = `{"tag_name":"v1"}`
	for _, tc := range []struct {
		name         string
		write        func(context.Context, *gitlabclient.Client) error
		ids, catalog string
	}{
		{"create with each", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Create(ctx, client, CreateInput{ProjectID: "42", TagName: "v1", MilestoneIDs: []int64{7, 8}, LegacyCatalogPublish: true})
			return err
		}, `[7,8]`, "true"},
		{"create with none", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Create(ctx, client, CreateInput{ProjectID: "42", TagName: "v1"})
			return err
		}, "", ""},
		{"update", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Update(ctx, client, UpdateInput{ProjectID: "42", TagName: "v1", MilestoneIDs: []int64{7}})
			return err
		}, `[7]`, ""},
		{"update detaching all", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Update(ctx, client, UpdateInput{ProjectID: "42", TagName: "v1", MilestoneIDs: []int64{}})
			return err
		}, `[]`, ""},
		{"update with none", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Update(ctx, client, UpdateInput{ProjectID: "42", TagName: "v1"})
			return err
		}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordWrites(t, answer, answer)
			if err := tc.write(t.Context(), client); err != nil {
				t.Fatalf("write error: %v", err)
			}
			for name, want := range map[string]string{"milestone_ids": tc.ids, "legacy_catalog_publish": tc.catalog} {
				if got, sent := recorder.Member(name); got != want || sent != (want != "") {
					t.Errorf("%s = %s (sent %v), want %q", name, got, sent, want)
				}
			}
		})
	}
}

// TestReleaseWrites_MilestonesNamedTwice_AreRefusedBeforeAnyRequest verifies
// titles beside IDs send nothing, since GitLab takes one or the other.
func TestReleaseWrites_MilestonesNamedTwice_AreRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, createErr := Create(t.Context(), client, CreateInput{ProjectID: "42", TagName: "v1", Milestones: []string{"m"}, MilestoneIDs: []int64{7}})
	_, updateErr := Update(t.Context(), client, UpdateInput{ProjectID: "42", TagName: "v1", Milestones: []string{}, MilestoneIDs: []int64{7}})
	for name, err := range map[string]error{"releaseCreate": createErr, "releaseUpdate": updateErr} {
		t.Run(name, func(t *testing.T) {
			if err == nil || !strings.Contains(err.Error(), name+": milestones and milestone_ids both name") {
				t.Errorf("error = %v, want both parameters named", err)
			}
		})
	}
}

// TestReleaseReads_ParamsClientGoLacks_AreSentOnlyWhenGiven verifies the
// update range of the list and the rendered notes of the get reach the query,
// that a plain read sends neither, and that a bound that is no date is refused.
func TestReleaseReads_ParamsClientGoLacks_AreSentOnlyWhenGiven(t *testing.T) {
	client, recorder := testutil.RecordQueries(t, `[]`)
	assertParam := func(name, want string) {
		t.Helper()
		if got, sent := recorder.Param(name); got != want || sent != (want != "") {
			t.Errorf("%s = %q (sent %v), want %q", name, got, sent, want)
		}
	}
	if _, err := List(t.Context(), client, ListInput{ProjectID: "42", UpdatedAfter: "2026-01-01", UpdatedBefore: "2026-02-01T18:00:00+02:00"}); err != nil {
		t.Fatalf("List() error: %v", err)
	}
	assertParam("updated_after", "2026-01-01T00:00:00Z")
	assertParam("updated_before", "2026-02-01T18:00:00+02:00")
	if _, err := List(t.Context(), client, ListInput{ProjectID: "42"}); err != nil {
		t.Fatalf("List() error: %v", err)
	}
	assertParam("updated_after", "")
	assertParam("updated_before", "")
	if _, err := List(t.Context(), client, ListInput{ProjectID: "42", UpdatedAfter: "soon"}); err == nil || !strings.Contains(err.Error(), "updated_after") || recorder.Requests() != 2 {
		t.Errorf("List() error = %v after %d requests, want updated_after refused before one", err, recorder.Requests())
	}

	client, recorder = testutil.RecordQueries(t, `{"tag_name":"v1","description_html":"<p>n</p>"}`)
	out, err := Get(t.Context(), client, GetInput{ProjectID: "42", TagName: "v1", IncludeHTMLDescription: true})
	if err != nil || out.DescriptionHTML != "<p>n</p>" {
		t.Fatalf("Get() = %+v, %v, want the rendered notes", out, err)
	}
	assertParam("include_html_description", "true")
	if _, err = Get(t.Context(), client, GetInput{ProjectID: "42", TagName: "v1"}); err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	assertParam("include_html_description", "")
}

// TestUpdate_EmptyMilestones_ReachTheBody holds a release's milestones to []
// detaching every one. The handler used to drop an empty list and answer with
// the milestones still attached (issue 1306).
func TestUpdate_EmptyMilestones_ReachTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{"project_id": "42", "tag_name": "v1", "milestones": []any{}})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{}`, `{"tag_name":"v1","name":"v1"}`)
	if _, err = Update(t.Context(), client, input); err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"milestones": `[]`})
}

// Test constants for release API endpoint paths and expected values.
const (
	pathProjectReleases = "/api/v4/projects/42/releases"
	testTagV120         = "v1.2.0"
	testReleaseName     = "Release v1.2.0"
	fmtOutTagNameWant   = "out.TagName = %q, want %q"
	pathReleaseV120     = "/api/v4/projects/42/releases/v1.2.0"
	testUpdatedNotes    = "Updated notes"
	testTagV200         = "v2.0.0"
)

// TestReleaseCreate_Success verifies that Create correctly creates a
// release with a tag name, title, and description. The mock returns a 201
// response and the test asserts the output fields match the expected values.
func TestReleaseCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathProjectReleases {
			testutil.RespondJSON(w, http.StatusCreated, `{"tag_name":"v1.2.0","name":"Release v1.2.0","description":"## Changelog\n- Feature A","created_at":"2026-03-02T10:00:00Z","released_at":"2026-03-02T10:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:   "42",
		TagName:     testTagV120,
		Name:        new(testReleaseName),
		Description: "## Changelog\n- Feature A",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.TagName != testTagV120 {
		t.Errorf(fmtOutTagNameWant, out.TagName, testTagV120)
	}
	if out.Name != testReleaseName {
		t.Errorf("out.Name = %q, want %q", out.Name, testReleaseName)
	}
}

// TestReleaseCreate_EvidenceWarnings_ArePublished verifies the warnings 19.6
// adds to a create answer, which client-go's Release does not model, are read
// off the captured response, and that an answer without them publishes none.
func TestReleaseCreate_EvidenceWarnings_ArePublished(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want []string
	}{
		{
			name: "with warnings",
			body: `{"tag_name":"v1.2.0","warnings":["No evidence was collected for this release."]}`,
			want: []string{"No evidence was collected for this release."},
		},
		{name: "without", body: `{"tag_name":"v1.2.0"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusCreated, tc.body)
			}))
			out, err := Create(t.Context(), client, CreateInput{ProjectID: "42", TagName: testTagV120})
			if err != nil {
				t.Fatalf("Create() unexpected error: %v", err)
			}
			if !reflect.DeepEqual(out.Warnings, tc.want) {
				t.Errorf("warnings = %q, want %q", out.Warnings, tc.want)
			}
		})
	}
}

// TestReleaseCreate_AWarningTheTypeCannotHold_IsReported verifies the create
// reports captured warnings in a shape the extra cannot hold.
func TestReleaseCreate_AWarningTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"tag_name":"v1.2.0","warnings":"one"}`)
	}))
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "create", Call: func() error {
			_, err := Create(t.Context(), client, CreateInput{ProjectID: "42", TagName: testTagV120})
			return err
		}},
	})
}

// TestReleaseCreate_MissingTag verifies that Create returns an error
// when the specified tag does not exist. The mock returns a 404 response.
func TestReleaseCreate_MissingTag(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Tag Not Found"}`)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42",
		TagName:   "nonexistent-tag",
	})
	if err == nil {
		t.Fatal("Create() expected error for missing tag, got nil")
	}
}

// TestReleaseUpdate_Success verifies that Update correctly updates a
// release description. The mock returns the updated release and the test
// confirms the description field reflects the new value.
func TestReleaseUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathReleaseV120 {
			testutil.RespondJSON(w, http.StatusOK, `{"tag_name":"v1.2.0","name":"Release v1.2.0 Updated","description":"Updated notes","created_at":"2026-03-02T10:00:00Z","released_at":"2026-03-02T10:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID:   "42",
		TagName:     testTagV120,
		Description: new(testUpdatedNotes),
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if out.Description != testUpdatedNotes {
		t.Errorf("out.Description = %q, want %q", out.Description, testUpdatedNotes)
	}
}

// TestReleaseDelete_Success verifies that Delete removes a release
// and returns its details. The mock handles the DELETE request and the
// test confirms the deleted release's tag name is preserved in the output.
func TestReleaseDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathReleaseV120 {
			testutil.RespondJSON(w, http.StatusOK, `{"tag_name":"v1.2.0","name":"Release v1.2.0","description":"","created_at":"2026-03-02T10:00:00Z","released_at":"2026-03-02T10:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", TagName: testTagV120})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
	if out.TagName != testTagV120 {
		t.Errorf(fmtOutTagNameWant, out.TagName, testTagV120)
	}
}

// TestReleaseGet_Success verifies that Get retrieves a single release
// by tag name. The mock returns the release JSON and the test asserts the
// tag name matches.
func TestReleaseGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathReleaseV120 {
			testutil.RespondJSON(w, http.StatusOK, `{"tag_name":"v1.2.0","name":"Release v1.2.0","description":"Some notes","created_at":"2026-03-02T10:00:00Z","released_at":"2026-03-02T10:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", TagName: testTagV120})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.TagName != testTagV120 {
		t.Errorf(fmtOutTagNameWant, out.TagName, testTagV120)
	}
}

// TestReleaseList_Success verifies that List returns all releases for
// a project. The mock returns two releases and the test asserts the output
// slice length and first element's tag name.
func TestReleaseList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectReleases {
			testutil.RespondJSON(w, http.StatusOK, `[{"tag_name":"v1.2.0","name":"Release v1.2.0","description":"","created_at":"2026-03-02T10:00:00Z","released_at":"2026-03-02T10:00:00Z"},{"tag_name":"v1.1.0","name":"Release v1.1.0","description":"","created_at":"2026-01-01T10:00:00Z","released_at":"2026-01-01T10:00:00Z"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Releases) != 2 {
		t.Errorf("len(out.Releases) = %d, want 2", len(out.Releases))
	}
	if out.Releases[0].TagName != testTagV120 {
		t.Errorf("out.Releases[0].TagName = %q, want %q", out.Releases[0].TagName, testTagV120)
	}
}

// TestReleaseGet_SuccessEnrichedFields verifies that Get maps enriched
// fields: Author, CommitSHA, UpcomingRelease, Milestones.
func TestReleaseGet_SuccessEnrichedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathReleaseV120 {
			testutil.RespondJSON(w, http.StatusOK, `{
				"tag_name":"v1.2.0","name":"Release v1.2.0","description":"Notes",
				"created_at":"2026-03-02T10:00:00Z","released_at":"2026-03-02T10:00:00Z",
				"author":{"username":"releaser"},
				"commit":{"id":"abc123def456","web_url":"https://gl.example/p/-/commit/abc123def456",
					"trailers":{"Signed-off-by":"r <r@x>"},"extended_trailers":{"Signed-off-by":["r <r@x>"]}},
				"upcoming_release":true,
				"milestones":[
					{"id":5,"iid":1,"project_id":42,"title":"v1.0","expired":true},
					{"id":6,"iid":2,"group_id":7,"title":"v1.1","expired":false}
				]
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", TagName: testTagV120})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.Author == nil || out.Author.Username != "releaser" {
		t.Errorf("out.Author = %+v, want username %q", out.Author, "releaser")
	}
	if out.Commit == nil || out.Commit.ID != "abc123def456" {
		t.Errorf("out.Commit = %+v, want id %q", out.Commit, "abc123def456")
	}
	if !out.UpcomingRelease {
		t.Error("out.UpcomingRelease = false, want true")
	}
	if len(out.Milestones) != 2 || out.Milestones[0].Title != "v1.0" || out.Milestones[1].Title != "v1.1" {
		t.Fatalf("out.Milestones = %+v, want titles [v1.0 v1.1]", out.Milestones)
	}
	// expired and group_id are keys client-go's ReleaseMilestone does not
	// model, read off the captured answer by milestone ID.
	if !out.Milestones[0].Expired || out.Milestones[1].Expired {
		t.Errorf("milestones expired = %v, %v, want true, false", out.Milestones[0].Expired, out.Milestones[1].Expired)
	}
	if out.Milestones[0].GroupID != 0 || out.Milestones[1].GroupID != 7 {
		t.Errorf("milestones group_id = %d, %d, want 0, 7", out.Milestones[0].GroupID, out.Milestones[1].GroupID)
	}
	if out.Commit.WebURL != "https://gl.example/p/-/commit/abc123def456" ||
		out.Commit.Trailers["Signed-off-by"] != "r <r@x>" || len(out.Commit.ExtendedTrailers["Signed-off-by"]) != 1 {
		t.Errorf("out.Commit = %+v, want its web_url and trailers", out.Commit)
	}
}

// TestReleaseCreateInput_EnrichedFields verifies that a create carrying a ref
// and milestones round-trips: the call succeeds and the created release is
// read back. It asserts nothing about the request, which its own mock
// discards; that half is
// TestReleaseCreate_SendsEveryOptionalFieldItWasGiven.
func TestReleaseCreateInput_EnrichedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathProjectReleases {
			testutil.RespondJSON(w, http.StatusCreated, `{"tag_name":"v2.0.0","name":"v2","description":"","created_at":"2026-06-01T10:00:00Z","released_at":"2026-06-01T10:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:  "42",
		TagName:    testTagV200,
		Ref:        "main",
		Milestones: []string{"v2.0"},
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.TagName != testTagV200 {
		t.Errorf(fmtOutTagNameWant, out.TagName, testTagV200)
	}
}

// TestReleaseList_PaginationQueryParamsAndMetadata verifies ReleaseList when pagination query params and metadata.
func TestReleaseList_PaginationQueryParamsAndMetadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectReleases {
			if got := r.URL.Query().Get("page"); got != "1" {
				t.Errorf("query param page = %q, want %q", got, "1")
			}
			if got := r.URL.Query().Get("per_page"); got != "2" {
				t.Errorf("query param per_page = %q, want %q", got, "2")
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK,
				`[{"tag_name":"v1.0.0","name":"v1.0.0","description":"","created_at":"2026-01-01T10:00:00Z","released_at":"2026-01-01T10:00:00Z"}]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "2", Total: "5", TotalPages: "3", NextPage: "2"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: "42", Page: 1, PerPage: 2})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if out.Pagination.TotalItems != 5 {
		t.Errorf("Pagination.TotalItems = %d, want 5", out.Pagination.TotalItems)
	}
	if out.Pagination.TotalPages != 3 {
		t.Errorf("Pagination.TotalPages = %d, want 3", out.Pagination.TotalPages)
	}
	if out.Pagination.NextPage != 2 {
		t.Errorf("Pagination.NextPage = %d, want 2", out.Pagination.NextPage)
	}
}

// TestReleaseGet_SuccessAssetsAndEvidences verifies that Get maps
// assets (sources and links) and evidences from the API response.
func TestReleaseGet_SuccessAssetsAndEvidences(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathReleaseV120 {
			testutil.RespondJSON(w, http.StatusOK, `{
				"tag_name":"v1.2.0","name":"Release v1.2.0","description":"Notes",
				"created_at":"2026-03-02T10:00:00Z","released_at":"2026-03-02T10:00:00Z",
				"author":{"username":"releaser"},
				"commit":{"id":"deadbeef"},
				"assets":{"count":2,"sources":[{"format":"zip","url":"https://example.com/archive.zip"}],"links":[{"id":1,"name":"binary","url":"https://example.com/bin","direct_asset_url":"https://example.com/direct","external":true,"link_type":"other"}]},
				"evidences":[{"sha":"abc123","filepath":"/evidences/1","collected_at":"2026-03-01T10:00:00Z"}]
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", TagName: testTagV120})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.Assets == nil {
		t.Fatal("out.Assets = nil, want non-nil")
	}
	if out.Assets.Count != 2 {
		t.Errorf("out.Assets.Count = %d, want 2", out.Assets.Count)
	}
	if len(out.Assets.Sources) != 1 {
		t.Fatalf("len(out.Assets.Sources) = %d, want 1", len(out.Assets.Sources))
	}
	if out.Assets.Sources[0].Format != "zip" {
		t.Errorf("out.Assets.Sources[0].Format = %q, want %q", out.Assets.Sources[0].Format, "zip")
	}
	if len(out.Assets.Links) != 1 {
		t.Fatalf("len(out.Assets.Links) = %d, want 1", len(out.Assets.Links))
	}
	if out.Assets.Links[0].Name != "binary" {
		t.Errorf("out.Assets.Links[0].Name = %q, want %q", out.Assets.Links[0].Name, "binary")
	}
	if !out.Assets.Links[0].External {
		t.Error("out.Assets.Links[0].External = false, want true")
	}
	if out.Assets.Links[0].LinkType != "other" {
		t.Errorf("out.Assets.Links[0].LinkType = %q, want %q", out.Assets.Links[0].LinkType, "other")
	}
	if len(out.Evidences) != 1 {
		t.Fatalf("len(out.Evidences) = %d, want 1", len(out.Evidences))
	}
	if out.Evidences[0].SHA != "abc123" {
		t.Errorf("out.Evidences[0].SHA = %q, want %q", out.Evidences[0].SHA, "abc123")
	}
	if !strings.Contains(out.Evidences[0].CollectedAt, "2026") {
		t.Errorf("out.Evidences[0].CollectedAt = %q, want to contain '2026'", out.Evidences[0].CollectedAt)
	}
}

// TestReleaseGetLatest_Success verifies that GetLatest retrieves the
// latest release for a project without specifying a tag name.
func TestReleaseGetLatest_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/releases/permalink/latest" {
			testutil.RespondJSON(w, http.StatusOK, `{"tag_name":"v3.0.0","name":"Release v3.0.0","description":"Latest","created_at":"2026-06-15T10:00:00Z","released_at":"2026-06-15T10:00:00Z","author":{"username":"admin"}}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetLatest(context.Background(), client, GetLatestInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("GetLatest() unexpected error: %v", err)
	}
	if out.TagName != "v3.0.0" {
		t.Errorf("out.TagName = %q, want %q", out.TagName, "v3.0.0")
	}
	if out.Name != "Release v3.0.0" {
		t.Errorf("out.Name = %q, want %q", out.Name, "Release v3.0.0")
	}
}

// TestReleaseGetLatest_NotFound verifies that GetLatest returns an error
// when no releases exist for the project.
func TestReleaseGetLatest_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := GetLatest(context.Background(), client, GetLatestInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("GetLatest() expected error for no releases, got nil")
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpCancelledCtx identifies the err exp cancelled ctx constant used by this package.
const errExpCancelledCtx = "expected error for canceled context"

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// ---------------------------------------------------------------------------
// Create — API error, empty project_id, canceled context, tag_message field
// ---------------------------------------------------------------------------.

// TestCreate_APIError verifies Create when API error.
func TestCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42", TagName: "v1.0.0",
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreate_MissingProjectID verifies Create when missing project ID.
func TestCreate_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := Create(context.Background(), client, CreateInput{TagName: "v1.0.0"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestCreate_CancelledContext verifies Create when cancelled context.
func TestCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Create(ctx, client, CreateInput{ProjectID: "42", TagName: "v1.0.0"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestCreate_WithTagMessage verifies Create when with tag message.
func TestCreate_WithTagMessage(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/releases" {
			testutil.RespondJSON(w, http.StatusCreated, `{"tag_name":"v1.0.0","name":"v1","description":"","created_at":"2026-03-02T10:00:00Z","released_at":"2026-03-02T10:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:  "42",
		TagName:    "v1.0.0",
		Name:       new("v1"),
		TagMessage: "Annotated tag for v1.0.0",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.TagName != "v1.0.0" {
		t.Errorf("out.TagName = %q, want %q", out.TagName, "v1.0.0")
	}
}

// ---------------------------------------------------------------------------
// Update — API error, empty project_id, canceled context
// ---------------------------------------------------------------------------.

// TestUpdate_APIError verifies Update when API error.
func TestUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "42", TagName: "v1.0.0", Name: new("updated"),
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdate_MissingProjectID verifies Update when missing project ID.
func TestUpdate_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := Update(context.Background(), client, UpdateInput{TagName: "v1.0.0"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestUpdate_CancelledContext verifies Update when cancelled context.
func TestUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Update(ctx, client, UpdateInput{ProjectID: "42", TagName: "v1.0.0"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Delete — API error, empty project_id, canceled context
// ---------------------------------------------------------------------------.

// TestDelete_APIError verifies Delete when API error.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", TagName: "v1.0.0"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestDelete_MissingProjectID verifies Delete when missing project ID.
func TestDelete_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := Delete(context.Background(), client, DeleteInput{TagName: "v1.0.0"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestDelete_CancelledContext verifies Delete when cancelled context.
func TestDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Delete(ctx, client, DeleteInput{ProjectID: "42", TagName: "v1.0.0"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Get — API error, empty project_id, canceled context
// ---------------------------------------------------------------------------.

// TestGet_APIError verifies Get when API error.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Get(context.Background(), client, GetInput{ProjectID: "42", TagName: "v1.0.0"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGet_MissingProjectID verifies Get when missing project ID.
func TestGet_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := Get(context.Background(), client, GetInput{TagName: "v1.0.0"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestGet_CancelledContext verifies Get when cancelled context.
func TestGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Get(ctx, client, GetInput{ProjectID: "42", TagName: "v1.0.0"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// GetLatest — API error, empty project_id, canceled context
// ---------------------------------------------------------------------------.

// TestGetLatest_APIError verifies GetLatest when API error.
func TestGetLatest_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := GetLatest(context.Background(), client, GetLatestInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetLatest_MissingProjectID verifies GetLatest when missing project ID.
func TestGetLatest_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := GetLatest(context.Background(), client, GetLatestInput{})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestGetLatest_CancelledContext verifies GetLatest when cancelled context.
func TestGetLatest_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetLatest(ctx, client, GetLatestInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// List — API error, empty project_id, canceled context, sort/order_by params
// ---------------------------------------------------------------------------.

// TestList_APIError verifies List when API error.
func TestList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := List(context.Background(), client, ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestList_MissingProjectID verifies List when missing project ID.
func TestList_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestList_CancelledContext verifies List when cancelled context.
func TestList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := List(ctx, client, ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestList_WithOrderByAndSort verifies List when with order by and sort.
func TestList_WithOrderByAndSort(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/releases" {
			if got := r.URL.Query().Get("order_by"); got != "released_at" {
				t.Errorf("query param order_by = %q, want %q", got, "released_at")
			}
			if got := r.URL.Query().Get("sort"); got != "desc" {
				t.Errorf("query param sort = %q, want %q", got, "desc")
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK,
				`[{"tag_name":"v3.0.0","name":"v3","description":"","created_at":"2026-06-01T10:00:00Z","released_at":"2026-06-01T10:00:00Z"}]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))
	out, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
		OrderBy:   "released_at",
		Sort:      "desc",
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Releases) != 1 {
		t.Fatalf("len(Releases) = %d, want 1", len(out.Releases))
	}
	if out.Releases[0].TagName != "v3.0.0" {
		t.Errorf("TagName = %q, want %q", out.Releases[0].TagName, "v3.0.0")
	}
}

// TestList_EmptyResult verifies List when empty result.
func TestList_EmptyResult(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/releases" {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := List(context.Background(), client, ListInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Releases) != 0 {
		t.Errorf("len(Releases) = %d, want 0", len(out.Releases))
	}
}

// ---------------------------------------------------------------------------
// FormatMarkdown — all fields, minimal fields, upcoming release
// ---------------------------------------------------------------------------.

// cardHints is the guidance section every release card closes with.
const cardHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
	"- Use action 'release.link_list' to see the assets linked to this release\n" +
	"- Use action 'release.link_create' to add a single asset link\n" +
	"- Use action 'release.link_create_batch' to add several asset links in one call\n" +
	"- Use action 'package.publish_and_link' to upload a binary and link it to this release\n" +
	"- Use action 'release.update' to edit the release notes\n"

// listHints is the guidance section the listing closes with, the preserve-links
// instruction first because the Tag column carries links.
const listHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
	"- " + toolutil.HintPreserveLinks + "\n" +
	"- Use action 'release.get' to see one release in full, with its notes and assets\n" +
	"- Use action 'release.create' to create a new release\n" +
	"- Use action 'tag.list' to see the tags a release can be cut from\n"

// TestFormatMarkdown_AllFields pins the whole card of a release with
// everything GitLab sends: the author as a handle, the commit as a code span,
// the milestones escaped one title at a time, and the notes as quoted prose
// under their label, which no heading of the response can be forged from.
func TestFormatMarkdown_AllFields(t *testing.T) {
	got := FormatMarkdown(Output{
		TagName:         "v2.0.0",
		Name:            "Release v2.0.0",
		Description:     "## Changes\n- Feature X",
		Author:          &toolutil.AuthorOutput{Username: "admin", WebURL: "https://gitlab.example.com/admin"},
		CreatedAt:       "2026-03-02T10:00:00Z",
		ReleasedAt:      "2026-03-02T10:00:00Z",
		Commit:          &toolutil.CommitOutput{ID: "abc123", ShortID: "abc123", Title: "Fix login"},
		UpcomingRelease: true,
		Milestones:      []*toolutil.MilestoneOutput{{Title: "m1"}, {Title: "m2"}},
		Assets:          &toolutil.AssetsOutput{Count: 3},
	})

	want := "## Release: Release v2.0.0\n\n" +
		"- **Tag**: v2.0.0\n" +
		"- **Author**: [@admin](https://gitlab.example.com/admin)\n" +
		"- **Created**: 2 Mar 2026 10:00 UTC\n" +
		"- **Released**: \U0001F4C5 2 Mar 2026 10:00 UTC\n" +
		"- \U0001F4C5 **Upcoming release**\n" +
		"- **Commit**: `abc123`\n" +
		"- **Commit Title**: Fix login\n" +
		"- **Milestones**: m1, m2\n" +
		"- **Assets**: 3\n" +
		"- **Description**:\n" +
		"  > ## Changes\n" +
		"  > - Feature X\n" +
		cardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdown_MilestoneTitlesAreEscapedOneAtATime pins the defect the
// join hid: a milestone title carrying a pipe used to be escaped after the
// join, which cannot tell the separator this formatter wrote from one the
// title holds.
func TestFormatMarkdown_MilestoneTitlesAreEscapedOneAtATime(t *testing.T) {
	got := FormatMarkdown(Output{
		TagName:    "v3.0.0",
		Name:       "Escaping",
		Milestones: []*toolutil.MilestoneOutput{{Title: "a|b"}, {Title: ""}, {Title: "[c](http://attacker.invalid/)"}},
	})

	want := "## Release: Escaping\n\n" +
		"- **Tag**: v3.0.0\n" +
		"- **Milestones**: a&#124;b, &#91;c](http\\://attacker.invalid/)\n" +
		cardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatReleaseNotFound verifies the special not-found formatter emits content.
func TestFormatReleaseNotFound(t *testing.T) {
	result := formatReleaseNotFound(releaseNotFoundOutput{Identifier: "v99.0.0 in project 42"})
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if len(result.Content) == 0 {
		t.Fatal("expected content in not-found result")
	}
}

// TestFormatMarkdown_MinimalFields pins the whole card of a release GitLab
// answered with nothing optional: three rows and no label with an empty value
// under it.
func TestFormatMarkdown_MinimalFields(t *testing.T) {
	got := FormatMarkdown(Output{
		TagName:   "v0.1.0",
		Name:      "Beta",
		CreatedAt: "2026-01-01T00:00:00Z",
	})

	want := "## Release: Beta\n\n" +
		"- **Tag**: v0.1.0\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		cardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdown_EvidenceWarnings_AreShownInTheText pins the warnings
// GitLab 19.6 adds to a create answer in the card, one row each and escaped,
// so a client that reads only the text is told the release's evidence was
// not collected as well as one that reads structuredContent.
func TestFormatMarkdown_EvidenceWarnings_AreShownInTheText(t *testing.T) {
	got := FormatMarkdown(Output{
		TagName:  "v1.2.0",
		Name:     "Warned",
		Warnings: []string{"No evidence was collected for this release.", "a | b"},
	})

	want := "## Release: Warned\n\n" +
		"- **Tag**: v1.2.0\n" +
		"\n### Warnings\n\n" +
		"| Message |\n| --- |\n" +
		"| No evidence was collected for this release. |\n" +
		"| a &#124; b |\n" +
		cardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%q\nwant:\n%q", got, want)
	}
}

// TestFormatMarkdown_UntitledRelease pins the heading of a release GitLab has
// no title for: the tag names it, rather than a heading trailing a colon.
func TestFormatMarkdown_UntitledRelease(t *testing.T) {
	got := FormatMarkdown(Output{TagName: "v0.2.0"})

	want := "## Release: v0.2.0\n\n" +
		"- **Tag**: v0.2.0\n" +
		cardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdown_WithReleasedAt pins the release date of a release already
// out: the display form, and no calendar marker, which belongs to an upcoming
// one.
func TestFormatMarkdown_WithReleasedAt(t *testing.T) {
	got := FormatMarkdown(Output{
		TagName:    "v1.5.0",
		Name:       "Patch",
		CreatedAt:  "2026-02-01T00:00:00Z",
		ReleasedAt: "2026-02-15T00:00:00Z",
	})

	want := "## Release: Patch\n\n" +
		"- **Tag**: v1.5.0\n" +
		"- **Created**: 1 Feb 2026 00:00 UTC\n" +
		"- **Released**: 15 Feb 2026 00:00 UTC\n" +
		cardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown — with data, empty, pagination
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_WithData pins the whole listing: the heading counting
// what GitLab reported, the author as a handle, the pagination line and one
// guidance section.
func TestFormatListMarkdown_WithData(t *testing.T) {
	got := FormatListMarkdown(ListOutput{
		Releases: []Output{
			{TagName: "v2.0.0", Name: "Major", Author: &toolutil.AuthorOutput{Username: "admin"}, ReleasedAt: "2026-06-01T10:00:00Z"},
			{TagName: "v1.0.0", Name: "First", Author: &toolutil.AuthorOutput{Username: "dev"}, CreatedAt: "2026-01-01T10:00:00Z"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	})

	want := "## Releases (2)\n\n" +
		"| Tag | Name | Author | Released |\n| --- | --- | --- | --- |\n" +
		"| v2.0.0 | Major | @admin | 1 Jun 2026 10:00 UTC |\n" +
		"| v1.0.0 | First | @dev | 1 Jan 2026 10:00 UTC |\n" +
		"\nPage 1 of 1 | 2 items total | 20 per page\n" +
		listHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_UpcomingIsMarked pins what the Released column was
// missing: a release GitLab flagged as upcoming carries the calendar glyph, so
// a date in the future no longer reads as one already past.
func TestFormatListMarkdown_UpcomingIsMarked(t *testing.T) {
	got := FormatListMarkdown(ListOutput{
		Releases: []Output{
			{TagName: "v9.0.0", Name: "Planned", ReleasedAt: "2027-01-01T00:00:00Z", UpcomingRelease: true},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 1, TotalPages: 1},
	})

	want := "## Releases (1)\n\n" +
		"| Tag | Name | Author | Released |\n| --- | --- | --- | --- |\n" +
		"| v9.0.0 | Planned |  | \U0001F4C5 1 Jan 2027 00:00 UTC |\n" +
		"\n1 items total\n" +
		listHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_Empty pins that a project with no releases renders the
// one sentence and nothing else: no heading counting zero above it.
func TestFormatListMarkdown_Empty(t *testing.T) {
	got := FormatListMarkdown(ListOutput{
		Releases:   []Output{},
		Pagination: toolutil.PaginationOutput{TotalItems: 0},
	})

	if want := "No releases found.\n"; got != want {
		t.Errorf("empty list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_FallbackToCreatedAt pins the Released column of a
// release GitLab sent no release date for: it falls back to when the release
// was created rather than leaving the cell empty.
func TestFormatListMarkdown_FallbackToCreatedAt(t *testing.T) {
	got := FormatListMarkdown(ListOutput{
		Releases:   []Output{{TagName: "v0.1.0", Name: "Alpha", CreatedAt: "2026-01-01T00:00:00Z"}},
		Pagination: toolutil.PaginationOutput{TotalItems: 1, Page: 1, PerPage: 20, TotalPages: 1},
	})

	want := "## Releases (1)\n\n" +
		"| Tag | Name | Author | Released |\n| --- | --- | --- | --- |\n" +
		"| v0.1.0 | Alpha |  | 1 Jan 2026 00:00 UTC |\n" +
		"\nPage 1 of 1 | 1 items total | 20 per page\n" +
		listHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------------------------------------------------------------------------
// ToOutput — edge cases
// ---------------------------------------------------------------------------.

// TestToOutput_NilTimestamps verifies ToOutput when nil timestamps.
func TestToOutput_NilTimestamps(t *testing.T) {
	out := ToOutput(&gl.Release{})
	if out.CreatedAt != "" {
		t.Errorf("out.CreatedAt = %q, want empty", out.CreatedAt)
	}
	if out.ReleasedAt != "" {
		t.Errorf("out.ReleasedAt = %q, want empty", out.ReleasedAt)
	}
}

// TestToOutput_NoAssetsSources verifies ToOutput omits the nested assets
// object entirely when the release carries no assets (sources, links, or
// evidence file path). toolutil.NewAssetsOutput returns nil for a fully
// empty gl.ReleaseAssets so the JSON omits the assets key.
func TestToOutput_NoAssetsSources(t *testing.T) {
	out := ToOutput(&gl.Release{})
	if out.Assets != nil {
		if out.Assets.Sources != nil {
			t.Errorf("out.Assets.Sources should be nil, got %v", out.Assets.Sources)
		}
		if out.Assets.Links != nil {
			t.Errorf("out.Assets.Links should be nil, got %v", out.Assets.Links)
		}
	}
}

// TestToOutput_NoEvidences verifies ToOutput when no evidences.
func TestToOutput_NoEvidences(t *testing.T) {
	out := ToOutput(&gl.Release{})
	if out.Evidences != nil {
		t.Errorf("out.Evidences should be nil, got %v", out.Evidences)
	}
}

// TestToOutput_NoMilestones verifies ToOutput when no milestones.
func TestToOutput_NoMilestones(t *testing.T) {
	out := ToOutput(&gl.Release{})
	if out.Milestones != nil {
		t.Errorf("out.Milestones should be nil, got %v", out.Milestones)
	}
}

// TestToOutput_EmptyCommitID verifies ToOutput leaves Commit nil when the
// release carries an empty (zero-value) commit.
func TestToOutput_EmptyCommitID(t *testing.T) {
	out := ToOutput(&gl.Release{})
	if out.Commit != nil {
		t.Errorf("out.Commit = %+v, want nil", out.Commit)
	}
}

// TestToOutput_WebURL_DerivedFromEditURL verifies that the detail Markdown
// derives the release page URL by stripping the /edit suffix from
// _links.edit_url.
func TestToOutput_WebURL_DerivedFromEditURL(t *testing.T) {
	r := &gl.Release{
		Links: gl.ReleaseLinks{
			EditURL: "https://gitlab.example.com/group/project/-/releases/v1.0.0/edit",
		},
	}
	out := ToOutput(r)
	if out.Links == nil || out.Links.EditURL == "" {
		t.Fatalf("out.Links = %+v, want populated _links", out.Links)
	}
	want := "https://gitlab.example.com/group/project/-/releases/v1.0.0"
	if got := releaseWebURL(out); got != want {
		t.Errorf("releaseWebURL = %q, want %q", got, want)
	}
}

// TestToOutput_WebURL_EmptyEditURL verifies that the derived web URL is empty
// and _links is nil when no link fields are provided.
func TestToOutput_WebURL_EmptyEditURL(t *testing.T) {
	out := ToOutput(&gl.Release{})
	if out.Links != nil {
		t.Errorf("out.Links = %+v, want nil", out.Links)
	}
	if got := releaseWebURL(out); got != "" {
		t.Errorf("releaseWebURL = %q, want empty", got)
	}
}

// TestFormatMarkdown_WithWebURL pins the whole card of a release whose page
// GitLab names through its self link: the card's address is its URL row, and a
// release whose links carry only the edit form is linked to the page that form
// edits.
func TestFormatMarkdown_WithWebURL(t *testing.T) {
	selfCard := FormatMarkdown(Output{
		TagName:   "v1.0.0",
		Name:      "Release v1.0.0",
		CreatedAt: "2026-03-01T10:00:00Z",
		Links: &toolutil.LinksOutput{
			Self:    "https://gitlab.example.com/-/releases/v1.0.0",
			EditURL: "https://gitlab.example.com/-/releases/v1.0.0/edit",
		},
	})

	want := "## Release: Release v1.0.0\n\n" +
		"- **Tag**: v1.0.0\n" +
		"- **Created**: 1 Mar 2026 10:00 UTC\n" +
		"- **URL**: <https://gitlab.example.com/-/releases/v1.0.0>\n" +
		cardHints

	if selfCard != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", selfCard, want)
	}

	editCard := FormatMarkdown(Output{
		TagName:   "v1.0.0",
		Name:      "Release v1.0.0",
		CreatedAt: "2026-03-01T10:00:00Z",
		Links:     &toolutil.LinksOutput{EditURL: "https://gitlab.example.com/-/releases/v1.0.0/edit"},
	})

	if editCard != want {
		t.Errorf("edit-url fallback mismatch:\ngot:\n%s\nwant:\n%s", editCard, want)
	}
}

// TestFormatMarkdown_WithoutWebURL pins that a release GitLab sent no links
// for carries no URL row at all, rather than a label with nothing after it.
func TestFormatMarkdown_WithoutWebURL(t *testing.T) {
	got := FormatMarkdown(Output{
		TagName:   "v0.1.0",
		Name:      "Alpha",
		CreatedAt: "2026-01-01T00:00:00Z",
	})

	want := "## Release: Alpha\n\n" +
		"- **Tag**: v0.1.0\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		cardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_ClickableTagLink pins that the Tag column links to the
// release page derived from the edit URL, and renders plain text when GitLab
// sent no links at all.
func TestFormatListMarkdown_ClickableTagLink(t *testing.T) {
	got := FormatListMarkdown(ListOutput{
		Releases: []Output{
			{TagName: "v2.0.0", Name: "Major", Author: &toolutil.AuthorOutput{Username: "admin"}, ReleasedAt: "2026-06-01T10:00:00Z", Links: &toolutil.LinksOutput{EditURL: "https://gitlab.example.com/-/releases/v2.0.0/edit"}},
			{TagName: "v1.0.0", Name: "First", CreatedAt: "2026-01-01T10:00:00Z"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	})

	want := "## Releases (2)\n\n" +
		"| Tag | Name | Author | Released |\n| --- | --- | --- | --- |\n" +
		"| [v2.0.0](https://gitlab.example.com/-/releases/v2.0.0) | Major | @admin | 1 Jun 2026 10:00 UTC |\n" +
		"| v1.0.0 | First |  | 1 Jan 2026 10:00 UTC |\n" +
		"\nPage 1 of 1 | 2 items total | 20 per page\n" +
		listHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------------------------------------------------------------------------
// ActionSpecs metadata
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata verifies canonical metadata for release actions.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	specs := ActionSpecs(client)
	byTool := releaseSpecsByTool(t, specs)

	if len(specs) != 8 {
		t.Fatalf("len(ActionSpecs) = %d, want 8", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "releases" {
			t.Fatalf("OwnerPackage for %s = %q, want releases", spec.Name, spec.OwnerPackage)
		}
	}

	list := byTool["gitlab_release_list"]
	if list.Usage == "" || len(list.Aliases) == 0 || len(list.ParameterGuidance) == 0 {
		t.Fatalf("gitlab_release_list metadata incomplete: usage=%q aliases=%d guidance=%d", list.Usage, len(list.Aliases), len(list.ParameterGuidance))
	}
	if list.IndividualTool.Description == "" {
		t.Fatal("gitlab_release_list description is empty")
	}

	get := byTool["gitlab_release_get"]
	if get.Usage == "" || len(get.Aliases) == 0 || get.ParameterGuidance["tag_name"].SemanticRole == "" {
		t.Fatalf("gitlab_release_get metadata incomplete: usage=%q aliases=%d guidance(tag_name)=%q", get.Usage, len(get.Aliases), get.ParameterGuidance["tag_name"].SemanticRole)
	}

	create := byTool["gitlab_release_create"]
	if create.Usage == "" || len(create.Aliases) == 0 {
		t.Fatalf("gitlab_release_create metadata incomplete: usage=%q aliases=%d", create.Usage, len(create.Aliases))
	}
}

// TestActionSpecs_AssetDownloadAndEvidence_Metadata asserts the asset
// download is a read every tier serves, with guidance for its asset path,
// and the evidence collection a write of the Enterprise Edition build, which
// answers it with no license, each with an individual tool description.
func TestActionSpecs_AssetDownloadAndEvidence_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	byTool := releaseSpecsByTool(t, ActionSpecs(client))

	download := byTool["gitlab_release_asset_download"]
	if download.Name != "asset_download" || !download.ReadOnly || download.Edition != "" ||
		download.ParameterGuidance["direct_asset_path"].SemanticRole == "" || download.IndividualTool.Description == "" {
		t.Errorf("gitlab_release_asset_download = %+v, want a Free read with direct_asset_path guidance and a description", download)
	}
	evidence := byTool["gitlab_release_evidence_create"]
	if evidence.Name != "evidence_create" || evidence.ReadOnly || evidence.Edition != "" || !evidence.EnterpriseBuildOnly || evidence.IndividualTool.Description == "" {
		t.Errorf("gitlab_release_evidence_create = %+v, want a Free write of the Enterprise Edition build with a description", evidence)
	}
}

// ---------------------------------------------------------------------------
// ActionSpecs route coverage for all 6 tools
// ---------------------------------------------------------------------------.

// TestActionSpecs_CallAllRoutes validates release routes across multiple scenarios.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := newReleaseSpecsByTool(t)

	tools := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"create", "gitlab_release_create", map[string]any{"project_id": "42", "tag_name": "v1.0.0", "name": "v1"}},
		{"update", "gitlab_release_update", map[string]any{"project_id": "42", "tag_name": "v1.0.0", "name": "updated"}},
		{"delete", "gitlab_release_delete", map[string]any{"project_id": "42", "tag_name": "v1.0.0"}},
		{"get", "gitlab_release_get", map[string]any{"project_id": "42", "tag_name": "v1.0.0"}},
		{"list", "gitlab_release_list", map[string]any{"project_id": "42"}},
		{"latest", "gitlab_release_latest", map[string]any{"project_id": "42"}},
		{"asset download", "gitlab_release_asset_download", map[string]any{"project_id": "42", "tag_name": "v1.0.0", "direct_asset_path": "/bin/app.zip"}},
		{"evidence create", "gitlab_release_evidence_create", map[string]any{"project_id": "42", "tag_name": "v1.0.0"}},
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

// TestCatalogSurface_DeleteConfirmDeclined covers generic destructive
// confirmation for release delete when the user declines.
func TestCatalogSurface_DeleteConfirmDeclined(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	for _, spec := range ActionSpecs(client) {
		if spec.IndividualTool.Name == "gitlab_release_delete" {
			toolutil.RegisterSurfaceToolFromSpec(server, spec, toolutil.SurfaceToolRegisterOptions{Description: "Test release destructive confirmation.", Icons: toolutil.IconRelease})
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
		Name:      "gitlab_release_delete",
		Arguments: map[string]any{"project_id": "42", "tag_name": "v1.0.0"},
	})
	if err != nil {
		t.Fatalf("CallTool error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result for declined confirmation")
	}
}

// TestActionSpecs_GetNotFound covers the not-found route output when the release does not exist.
func TestActionSpecs_GetNotFound(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Release Not Found"}`)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := releaseSpecsByTool(t, ActionSpecs(client))

	// The project is a JSON number of eight digits, which reaches the route as
	// a float64: %v named it 1.2345678e+07.
	result, err := byTool["gitlab_release_get"].Route.Handler(t.Context(), map[string]any{"project_id": float64(12345678), "tag_name": "v99.0.0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if notFound, ok := result.(releaseNotFoundOutput); !ok || notFound.Identifier != `tag "v99.0.0" in project 12345678` {
		t.Fatalf("result = %#v, want releaseNotFoundOutput naming tag \"v99.0.0\" in project 12345678", result)
	}
}

// TestUpdate_InvalidReleasedAt covers the released_at parse error branch.
func TestUpdate_InvalidReleasedAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID:  "42",
		TagName:    "v1.0.0",
		ReleasedAt: "not-a-date",
	})
	if err == nil {
		t.Fatal("expected error for invalid released_at format")
	}
	if !strings.Contains(err.Error(), "released_at must be") {
		t.Fatalf("error should mention released_at: %v", err)
	}
}

// TestCreate_RefusedAsExisting_CarriesTheHint covers both statuses GitLab uses
// to say the tag already carries a release, and pins the hint with them. Only
// the 409 was driven and only "an error came back" was asserted, so the 422
// side of the `||` was never true and narrowing the pair to a single status
// answered a real conflict with the generic message, dropping the one sentence
// that tells a model what to do instead.
func TestCreate_RefusedAsExisting_CarriesTheHint(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"conflict", http.StatusConflict},
		{"unprocessable entity", http.StatusUnprocessableEntity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"Release already exists"}`)
			}))
			_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", TagName: "v1.0.0"})
			if err == nil {
				t.Fatalf("expected an error for %d", tc.status)
			}
			if !strings.Contains(err.Error(), "release.update") {
				t.Errorf("error should hint at updating the existing release: %v", err)
			}
		})
	}
}

// TestCreate_RefWanted_SaysTheTagDoesNotExist holds GitLab's 422 "Ref is not
// specified" to a hint about the missing tag rather than about a release that
// already exists. GitLab answers so when the tag names no existing tag and the
// caller gave no ref to create it from; the hint used to say a release for the
// tag might already exist, which sent the caller to release.update for a
// release that was never there (issue 1333, part 6).
func TestCreate_RefWanted_SaysTheTagDoesNotExist(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnprocessableEntity, `{"message":"Ref is not specified"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", TagName: "v9.9.9"})
	if err == nil {
		t.Fatal("expected an error for a 422")
	}
	for _, want := range []string{"does not exist", "ref", "tag.create"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to mention %q", err, want)
			}
		})
	}
	if strings.Contains(err.Error(), "may already exist") {
		t.Errorf("error = %q, which still says the release may already exist", err)
	}
}

// TestUpdateAndDelete_PermissionRefusal_NamesTheRole holds the refusal of the
// two writes over an existing release to what GitLab asks for: the Developer
// role (update_release and delete_release in config/authz/roles/developer.yml
// at v19.7.0-ee) and, for a protected tag, the right to create it
// (app/policies/release_policy.rb). The delete used to ask for Maintainer, and
// the update spoke of the role on a 404 alone. Both routes authorize the
// release before they look at it, so a tag that carries none is refused with
// the same 403, which is why the tag is named beside the role.
func TestUpdateAndDelete_PermissionRefusal_NamesTheRole(t *testing.T) {
	writes := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{"update", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Update(ctx, client, UpdateInput{ProjectID: "42", TagName: "v1.0.0", Name: new("v1")})
			return err
		}},
		{"delete", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Delete(ctx, client, DeleteInput{ProjectID: "42", TagName: "v1.0.0"})
			return err
		}},
	}
	refusals := []struct {
		name     string
		status   int
		body     string
		wantHint bool
	}{
		{"401 with no token error", http.StatusUnauthorized, `{"message":"401 Unauthorized"}`, true},
		{"403 with no token error", http.StatusForbidden, `{"message":"403 Forbidden"}`, true},
		{"401 for a revoked token", http.StatusUnauthorized, `{"error":"invalid_token","error_description":"Token was revoked. You have to re-authorize from the user."}`, false},
		{"404 for a project out of reach", http.StatusNotFound, `{"message":"404 Project Not Found"}`, false},
	}
	for _, write := range writes {
		for _, tc := range refusals {
			t.Run(write.name+"/"+tc.name, func(t *testing.T) {
				client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, tc.status, tc.body)
				}))
				err := write.call(t.Context(), client)
				if err == nil {
					t.Fatalf("%s error = nil, want the %d reported", write.name, tc.status)
				}
				for _, part := range []string{"Developer role or higher", "protected tag", "a tag that has no release", "release.list"} {
					if got := strings.Contains(err.Error(), part); got != tc.wantHint {
						t.Errorf("%s error = %q, carries %q = %t, want %t", write.name, err, part, got, tc.wantHint)
					}
				}
				if strings.Contains(err.Error(), "requires Maintainer role") {
					t.Errorf("%s error = %q, want no Maintainer role asked for", write.name, err)
				}
			})
		}
	}
}

// TestNotFound_HintsSayWhatA404Means holds the hint of a 404 to the causes
// GitLab has for one. A tag with no release is a 403 on an update, so a 404
// there is a project out of reach or a release whose Git tag is gone
// (Releases::UpdateService#validate at v19.7.0-ee); a project with no releases
// lists as an empty 200, and asking such a project for its latest release is a
// 404 that a project out of reach answers as well.
func TestNotFound_HintsSayWhatA404Means(t *testing.T) {
	cases := []struct {
		name   string
		call   func(context.Context, *gitlabclient.Client) error
		want   []string
		absent []string
	}{
		{"update", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Update(ctx, client, UpdateInput{ProjectID: "42", TagName: "v1.0.0", Name: new("v1")})
			return err
		}, []string{"project.get", "tag.get"}, []string{"role", "release.list"}},
		{"list", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := List(ctx, client, ListInput{ProjectID: "42"})
			return err
		}, []string{"project.get"}, []string{"no releases"}},
		{"get latest", func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := GetLatest(ctx, client, GetLatestInput{ProjectID: "42"})
			return err
		}, []string{"release.create", "project.get"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
			}))
			err := tc.call(t.Context(), client)
			if err == nil {
				t.Fatal("error = nil, want the 404 reported")
			}
			for _, part := range tc.want {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want %q in it", err, part)
				}
			}
			for _, part := range tc.absent {
				if strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want no %q in it", err, part)
				}
			}
		})
	}
}

// TestCreate_PermissionRefusal_NamesTheRole holds a refusal of a missing
// permission to the hint naming the role a release needs and the right to
// create a protected tag, at 401 as well as 403: GitLab answers a missing
// permission with 401 at some routes, so a hint keyed on 403 alone was never
// shown there. A refusal of the token itself names no role.
func TestCreate_PermissionRefusal_NamesTheRole(t *testing.T) {
	const roleHint = "requires Developer role or higher, and for a protected tag the right to create it"
	for _, tc := range []struct {
		name     string
		status   int
		body     string
		wantHint bool
	}{
		{"401 with no token error", http.StatusUnauthorized, `{"message":"401 Unauthorized"}`, true},
		{"403 with no token error", http.StatusForbidden, `{"message":"403 Forbidden"}`, true},
		{"401 for a revoked token", http.StatusUnauthorized, `{"error":"invalid_token","error_description":"Token was revoked. You have to re-authorize from the user."}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, tc.body)
			}))
			_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", TagName: "v1.0.0"})
			if err == nil {
				t.Fatalf("Create() error = nil, want the %d reported", tc.status)
			}
			if got := strings.Contains(err.Error(), roleHint); got != tc.wantHint {
				t.Errorf("Create() error = %q, carries the role hint = %t, want %t", err, got, tc.wantHint)
			}
		})
	}
}

// TestCreate_ForbiddenError covers the 403 error branch in Create.
func TestCreate_ForbiddenError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", TagName: "v1.0.0"})
	if err == nil {
		t.Fatal("expected error for 403")
	}
}

// ---------------------------------------------------------------------------
// Helper: ActionSpec route factory
// ---------------------------------------------------------------------------.

// newReleaseSpecsByTool constructs release specs by tool test fixtures.
func newReleaseSpecsByTool(t *testing.T) map[string]toolutil.ActionSpec {
	t.Helper()

	releaseJSON := `{"tag_name":"v1.0.0","name":"v1","description":"notes","created_at":"2026-03-02T10:00:00Z","released_at":"2026-03-02T10:00:00Z","author":{"username":"admin"}}`

	handler := http.NewServeMux()

	// Create release
	handler.HandleFunc("POST /api/v4/projects/42/releases", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, releaseJSON)
	})

	// Update release
	handler.HandleFunc("PUT /api/v4/projects/42/releases/v1.0.0", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, releaseJSON)
	})

	// Delete release
	handler.HandleFunc("DELETE /api/v4/projects/42/releases/v1.0.0", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, releaseJSON)
	})

	// Get release
	handler.HandleFunc("GET /api/v4/projects/42/releases/v1.0.0", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, releaseJSON)
	})

	// List releases
	handler.HandleFunc("GET /api/v4/projects/42/releases", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+releaseJSON+`]`)
	})

	// Get latest release
	handler.HandleFunc("GET /api/v4/projects/42/releases/permalink/latest", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, releaseJSON)
	})

	// Download a release asset
	handler.HandleFunc("GET /api/v4/projects/42/releases/v1.0.0/downloads/bin/app.zip", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write([]byte("archive"))
	})

	// Collect release evidence
	handler.HandleFunc("POST /api/v4/projects/42/releases/v1.0.0/evidence", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusAccepted, `202`)
	})

	client := testutil.NewTestClient(t, handler)
	return releaseSpecsByTool(t, ActionSpecs(client))
}

// TestUpdate_WithMilestonesAndReleasedAt verifies that Update forwards both
// milestones and a valid released_at timestamp to the GitLab API. This
// targets the success branch of the released_at parser (assigning the
// parsed time to opts.ReleasedAt) and the milestones-non-empty branch
// (copying the slice into opts.Milestones).
func TestUpdate_WithMilestonesAndReleasedAt(t *testing.T) {
	var capturedBody []byte
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathReleaseV120 {
			b, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
				http.Error(w, "read body failed", http.StatusInternalServerError)
				return
			}
			capturedBody = b
			testutil.RespondJSON(w, http.StatusOK, `{"tag_name":"v1.2.0","name":"r","description":"d"}`)
			return
		}
		http.NotFound(w, r)
	}))
	if _, err := Update(context.Background(), client, UpdateInput{
		ProjectID:  "42",
		TagName:    testTagV120,
		Milestones: []string{"M1", "M2"},
		ReleasedAt: "2026-01-15T10:00:00Z",
	}); err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	var payload struct {
		Milestones []string `json:"milestones"`
		ReleasedAt string   `json:"released_at"`
	}
	if err := json.Unmarshal(capturedBody, &payload); err != nil {
		t.Fatalf("unmarshal request body: %v; body=%q", err, string(capturedBody))
	}
	wantMilestones := []string{"M1", "M2"}
	if !reflect.DeepEqual(payload.Milestones, wantMilestones) {
		t.Errorf("milestones = %v, want %v", payload.Milestones, wantMilestones)
	}
	if payload.ReleasedAt != "2026-01-15T10:00:00Z" {
		t.Errorf("released_at = %q, want %q", payload.ReleasedAt, "2026-01-15T10:00:00Z")
	}
}

// TestActionSpecs_ReleaseGetRoute verifies the canonical release get route output.
func TestActionSpecs_ReleaseGetRoute(t *testing.T) {
	const respJSON = `{"tag_name":"v1.0.0","name":"R","description":"","created_at":"2026-01-01T00:00:00Z","released_at":"2026-01-02T00:00:00Z","author":{"username":"alice"}}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v4/projects/42/releases/v1.0.0") {
			testutil.RespondJSON(w, http.StatusOK, respJSON)
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := releaseSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_release_get"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "tag_name": "v1.0.0"})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(Output)
	if !ok {
		t.Fatalf("result type = %T, want Output", result)
	}
	if out.TagName != "v1.0.0" || out.Name != "R" {
		t.Fatalf("release output = %#v, want tag v1.0.0 name R", out)
	}
}

// releaseSpecsByTool supports release specs by tool assertions in releases tests.
func releaseSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}

// ---------------------------------------------------------------------------
// 1:1 audit coverage: assets input wiring, list options, nested converters
// ---------------------------------------------------------------------------.

// TestReleaseCreate_AssetsLinks verifies that Create marshals the nested
// assets.links input (name, url, filepath, direct_asset_path, link_type) into
// the request body sent to the GitLab API.
func TestReleaseCreate_AssetsLinks(t *testing.T) {
	var capturedBody []byte
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathProjectReleases {
			capturedBody, _ = io.ReadAll(r.Body)
			testutil.RespondJSON(w, http.StatusCreated, `{"tag_name":"v3.0.0","name":"v3","description":"","created_at":"2026-06-01T10:00:00Z","released_at":"2026-06-01T10:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	if _, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42",
		TagName:   "v3.0.0",
		Assets: &AssetsInput{Links: []AssetLinkInput{{
			Name:            "binary",
			URL:             "https://example.com/bin",
			FilePath:        "/old/path",
			DirectAssetPath: "/binaries/app.zip",
			LinkType:        "package",
		}}},
	}); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}

	var payload struct {
		Assets struct {
			Links []struct {
				Name            string `json:"name"`
				URL             string `json:"url"`
				FilePath        string `json:"filepath"`
				DirectAssetPath string `json:"direct_asset_path"`
				LinkType        string `json:"link_type"`
			} `json:"links"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(capturedBody, &payload); err != nil {
		t.Fatalf("unmarshal request body: %v; body=%q", err, string(capturedBody))
	}
	if len(payload.Assets.Links) != 1 {
		t.Fatalf("assets.links len = %d, want 1; body=%q", len(payload.Assets.Links), string(capturedBody))
	}
	got := payload.Assets.Links[0]
	if got.Name != "binary" || got.URL != "https://example.com/bin" ||
		got.FilePath != "/old/path" || got.DirectAssetPath != "/binaries/app.zip" || got.LinkType != "package" {
		t.Errorf("assets.links[0] = %+v, want all fields populated", got)
	}
}

// TestReleaseCreate_EmptyAssetsLinks verifies that Create omits the assets
// object when an assets value with no links is provided.
func TestReleaseCreate_EmptyAssetsLinks(t *testing.T) {
	var capturedBody []byte
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathProjectReleases {
			capturedBody, _ = io.ReadAll(r.Body)
			testutil.RespondJSON(w, http.StatusCreated, `{"tag_name":"v3.1.0","name":"v3.1","description":"","created_at":"2026-06-01T10:00:00Z","released_at":"2026-06-01T10:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	if _, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42",
		TagName:   "v3.1.0",
		Assets:    &AssetsInput{},
	}); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if strings.Contains(string(capturedBody), "\"assets\"") {
		t.Errorf("request body should omit assets when no links, got %q", string(capturedBody))
	}
}

// TestReleaseList_IncludeHTMLDescription verifies that List forwards
// include_html_description and the other list query parameters to the GitLab
// API.
func TestReleaseList_IncludeHTMLDescription(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectReleases {
			q := r.URL.Query()
			for k, want := range map[string]string{
				"include_html_description": "true",
				"order_by":                 "created_at",
				"sort":                     "asc",
			} {
				t.Run(k, func(t *testing.T) {
					if got := q.Get(k); got != want {
						t.Errorf("query param %s = %q, want %q", k, got, want)
					}
				})
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	if _, err := List(context.Background(), client, ListInput{
		ProjectID:              "42",
		OrderBy:                "created_at",
		Sort:                   "asc",
		IncludeHTMLDescription: true,
	}); err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
}

// TestToOutput_FullNestedObjects verifies that ToOutput mirrors the documented
// nested sub-object reference subsets: commit, assets (sources + links),
// _links, milestones (with issue_stats and dates), and evidences. SDK-only
// commit fields (stats, status) are intentionally not surfaced per the
// documented release commit subset in doc/api/releases/_index.md.
func TestToOutput_FullNestedObjects(t *testing.T) {
	zip := "zip"
	r := &gl.Release{
		TagName: "v1.0.0",
		Author:  gl.BasicUser{ID: 7, Username: "alice", Name: "Alice", State: "active"},
		Commit: gl.Commit{
			ID: "abc", ShortID: "abc1", Title: "t", AuthorName: "Bob",
		},
		Assets: gl.ReleaseAssets{
			Count:            1,
			EvidenceFilePath: "/ev/file",
			Sources:          []gl.ReleaseAssetsSource{{Format: zip, URL: "u"}},
			Links: []*gl.ReleaseLink{
				nil,
				{ID: 5, Name: "n", URL: "u2", LinkType: gl.PackageLinkType},
			},
		},
		Links: gl.ReleaseLinks{Self: "self-url", EditURL: "edit-url"},
		Milestones: []*gl.ReleaseMilestone{
			nil,
			{
				ID: 1, Title: "M", State: "active", WebURL: "w",
				IssueStats: &gl.ReleaseMilestoneIssueStats{Total: 10, Closed: 4},
			},
		},
		Evidences: []*gl.ReleaseEvidence{nil, {SHA: "s", Filepath: "/f"}},
	}
	out := ToOutput(r)

	if out.Author == nil || out.Author.ID != 7 {
		t.Fatalf("author = %+v", out.Author)
	}
	if out.Commit == nil || out.Commit.ID != "abc" || out.Commit.ShortID != "abc1" {
		t.Fatalf("commit = %+v", out.Commit)
	}
	if out.Assets == nil || out.Assets.EvidenceFilePath != "/ev/file" {
		t.Fatalf("assets = %+v", out.Assets)
	}
	if len(out.Assets.Links) != 1 || out.Assets.Links[0].LinkType != "package" {
		t.Fatalf("assets links = %+v (nil should be skipped)", out.Assets.Links)
	}
	if out.Links == nil || out.Links.Self != "self-url" {
		t.Fatalf("_links = %+v", out.Links)
	}
	if len(out.Milestones) != 1 || out.Milestones[0].IssueStats == nil || out.Milestones[0].IssueStats.Closed != 4 {
		t.Fatalf("milestones = %+v (nil should be skipped)", out.Milestones)
	}
	if len(out.Evidences) != 1 || out.Evidences[0].SHA != "s" {
		t.Fatalf("evidences = %+v (nil should be skipped)", out.Evidences)
	}
}

// TestToOutput_MilestoneISODates verifies that release milestone ISO dates
// (start_date, due_date) are rendered as YYYY-MM-DD.
func TestToOutput_MilestoneISODates(t *testing.T) {
	start := gl.ISOTime(mustParseDay(t, "2026-01-02"))
	due := gl.ISOTime(mustParseDay(t, "2026-02-03"))
	r := &gl.Release{Milestones: []*gl.ReleaseMilestone{
		{ID: 1, Title: "M", StartDate: &start, DueDate: &due},
	}}
	out := ToOutput(r)
	if len(out.Milestones) != 1 {
		t.Fatalf("milestones len = %d, want 1", len(out.Milestones))
	}
	if out.Milestones[0].StartDate != "2026-01-02" || out.Milestones[0].DueDate != "2026-02-03" {
		t.Errorf("milestone dates = %q/%q, want 2026-01-02/2026-02-03",
			out.Milestones[0].StartDate, out.Milestones[0].DueDate)
	}
}

// mustParseDay parses a YYYY-MM-DD string into a time.Time for ISOTime tests.
func mustParseDay(t *testing.T, s string) time.Time {
	t.Helper()
	parsed, err := time.Parse("2006-01-02", s)
	if err != nil {
		t.Fatalf("parse day %q: %v", s, err)
	}
	return parsed
}

// TestToOutput_DocumentedSubset_OmitsUndocumentedCommitAndAuthorFields verifies
// that the trimmed nested reference subsets stay aligned with
// doc/api/releases/_index.md across SDK version drift: even when client-go
// populates commit fields (stats, status, project_id) and an author created_at
// that ::API::Entities::Commit and the release author do not send, the
// serialized MCP output must not surface those keys, while the commit's
// web_url, which the entity sends, is kept. This is the version-tolerance
// guard for the doc-grounded output reconcile.
func TestToOutput_DocumentedSubset_OmitsUndocumentedCommitAndAuthorFields(t *testing.T) {
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	status := gl.BuildStateValue("success")
	r := &gl.Release{
		TagName: "v9.9.9",
		Author: gl.BasicUser{
			ID: 7, Username: "alice", Name: "Alice", State: "active",
			AvatarURL: "https://a", WebURL: "https://u", CreatedAt: &created,
		},
		Commit: gl.Commit{
			ID: "abc", ShortID: "abc1", Title: "t", AuthorName: "Bob",
			Stats:     &gl.CommitStats{Additions: 3, Deletions: 1, Total: 4},
			Status:    &status,
			ProjectID: 123,
			WebURL:    "https://commit",
		},
	}

	out := ToOutput(r)

	// Marshal the commit sub-object in isolation so undocumented commit keys can
	// be asserted without colliding with the documented author.web_url field.
	commitData, err := json.Marshal(out.Commit)
	if err != nil {
		t.Fatalf("marshal commit: %v", err)
	}
	commitJSON := string(commitData)
	for _, undocumented := range []string{`"stats"`, `"status"`, `"project_id"`} {
		t.Run(undocumented, func(t *testing.T) {
			if strings.Contains(commitJSON, undocumented) {
				t.Errorf("serialized commit must omit undocumented field %s; got %s", undocumented, commitJSON)
			}
		})
	}
	for _, documented := range []string{`"id"`, `"short_id"`, `"title"`, `"web_url"`} {
		t.Run(documented, func(t *testing.T) {
			if !strings.Contains(commitJSON, documented) {
				t.Errorf("serialized commit must keep documented field %s; got %s", documented, commitJSON)
			}
		})
	}

	// The author created_at is not part of the documented author subset.
	authorData, err := json.Marshal(out.Author)
	if err != nil {
		t.Fatalf("marshal author: %v", err)
	}
	authorJSON := string(authorData)
	if strings.Contains(authorJSON, `"created_at"`) {
		t.Errorf("serialized author must omit undocumented created_at; got %s", authorJSON)
	}
	for _, documented := range []string{`"avatar_url"`, `"web_url"`, `"state"`} {
		t.Run(documented, func(t *testing.T) {
			if !strings.Contains(authorJSON, documented) {
				t.Errorf("serialized author must keep documented field %s; got %s", documented, authorJSON)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// The request a handler builds
// ---------------------------------------------------------------------------.

// capturedRequest answers one method and path with respJSON and hands back the
// body that request carried, so an assertion can be about what GitLab received
// rather than about what the mock chose to answer. Any other request is a 404,
// which fails the calling test through the error the handler returns.
func capturedRequest(t *testing.T, method, path string, status int, respJSON string) (*gitlabclient.Client, *[]byte) {
	t.Helper()
	captured := new([]byte)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "read body failed", http.StatusInternalServerError)
			return
		}
		*captured = body
		testutil.RespondJSON(w, status, respJSON)
	}))
	return client, captured
}

// TestReleaseCreate_SendsEveryOptionalFieldItWasGiven pins the request a
// creation builds for a caller who supplied all of them, each value distinct
// from the others. Six guards decide those fields one at a time and nothing
// read the body, so inverting any of them left the caller's value at home and
// published an empty release instead; released_at was worse than unguarded,
// being offered in the input schema and read by no line of the handler.
func TestReleaseCreate_SendsEveryOptionalFieldItWasGiven(t *testing.T) {
	client, body := capturedRequest(t, http.MethodPost, pathProjectReleases, http.StatusCreated,
		`{"tag_name":"v4.0.0","name":"Quartz","description":"the notes","created_at":"2026-03-02T10:00:00Z","released_at":"2026-04-05T06:07:08Z"}`)

	if _, err := Create(context.Background(), client, CreateInput{
		ProjectID:   "42",
		TagName:     "v4.0.0",
		Name:        new("Quartz"),
		Description: "the notes",
		ReleasedAt:  "2026-04-05T06:07:08Z",
		Ref:         "release/4.x",
		Milestones:  []string{"M-one", "M-two"},
		TagMessage:  "annotated for v4",
		Assets:      &AssetsInput{Links: []AssetLinkInput{{Name: "the binary", URL: "https://example.com/bin"}}},
	}); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}

	var sent struct {
		TagName     string   `json:"tag_name"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		ReleasedAt  string   `json:"released_at"`
		Ref         string   `json:"ref"`
		TagMessage  string   `json:"tag_message"`
		Milestones  []string `json:"milestones"`
		Assets      struct {
			Links []struct {
				Name string `json:"name"`
			} `json:"links"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(*body, &sent); err != nil {
		t.Fatalf("unmarshal request body: %v; body=%q", err, string(*body))
	}

	for _, field := range []struct{ name, got, want string }{
		{"tag_name", sent.TagName, "v4.0.0"},
		{"name", sent.Name, "Quartz"},
		{"description", sent.Description, "the notes"},
		{"released_at", sent.ReleasedAt, "2026-04-05T06:07:08Z"},
		{"ref", sent.Ref, "release/4.x"},
		{"tag_message", sent.TagMessage, "annotated for v4"},
	} {
		t.Run(field.name, func(t *testing.T) {
			if field.got != field.want {
				t.Errorf("%s = %q, want %q", field.name, field.got, field.want)
			}
		})
	}
	if want := []string{"M-one", "M-two"}; !reflect.DeepEqual(sent.Milestones, want) {
		t.Errorf("milestones = %v, want %v", sent.Milestones, want)
	}
	if len(sent.Assets.Links) != 1 || sent.Assets.Links[0].Name != "the binary" {
		t.Errorf("assets.links = %+v, want the one link the caller gave", sent.Assets.Links)
	}
}

// TestReleaseCreate_Name_TellsEmptyFromLeftOut holds the title of a new release
// to the three things a caller can say. GitLab names a release created without
// one after its tag, and keeps an empty one, which a handler that dropped it
// turned into the tag name.
func TestReleaseCreate_Name_TellsEmptyFromLeftOut(t *testing.T) {
	testutil.AssertPresence(t, map[string]any{"project_id": "42", "tag_name": testTagV120}, []testutil.PresenceCase{
		{Name: "left out", Want: map[string]string{"name": ""}},
		{Name: "empty", Params: map[string]any{"name": ""}, Want: map[string]string{"name": `""`}},
		{Name: "given", Params: map[string]any{"name": "Quartz"}, Want: map[string]string{"name": `"Quartz"`}},
	}, func(t *testing.T, params map[string]any) testutil.Carried {
		t.Helper()
		input, err := toolutil.UnmarshalParams[CreateInput](params)
		if err != nil {
			t.Fatalf("UnmarshalParams() error: %v", err)
		}
		client, recorder := testutil.RecordWrites(t, `{}`, `{"tag_name":"v1.2.0"}`)
		if _, err = Create(t.Context(), client, input); err != nil {
			t.Fatalf("Create() error: %v", err)
		}
		return recorder.Member
	})
}

// TestReleaseCreate_OmitsTheOptionalFieldsItWasNotGiven pins the other half: a
// creation given nothing but the tag sends nothing but the tag. The milestones
// guard is a length comparison, and relaxing it to `>= 0` attaches a pointer
// to an empty slice, which puts an explicit null on the wire that GitLab and a
// reader of the request alike cannot tell from a deliberate one.
func TestReleaseCreate_OmitsTheOptionalFieldsItWasNotGiven(t *testing.T) {
	client, body := capturedRequest(t, http.MethodPost, pathProjectReleases, http.StatusCreated,
		`{"tag_name":"v4.1.0","name":"","description":"","created_at":"2026-03-02T10:00:00Z","released_at":"2026-03-02T10:00:00Z"}`)

	if _, err := Create(context.Background(), client, CreateInput{ProjectID: "42", TagName: "v4.1.0"}); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}

	for _, key := range []string{"name", "description", "released_at", "ref", "milestones", "tag_message", "assets"} {
		t.Run(key, func(t *testing.T) {
			if strings.Contains(string(*body), `"`+key+`"`) {
				t.Errorf("request carries %q although the caller gave none: %s", key, string(*body))
			}
		})
	}
	if !strings.Contains(string(*body), `"tag_name":"v4.1.0"`) {
		t.Errorf("request should still carry the tag: %s", string(*body))
	}
}

// TestReleaseCreate_InvalidReleasedAt_RefusedBeforeGitLab asserts that a
// released_at the handler cannot parse is refused where the update already
// refuses it, and refused before anything is sent: the mock fails the test if
// a request arrives at all.
func TestReleaseCreate_InvalidReleasedAt_RefusedBeforeGitLab(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42", TagName: "v1.0.0", ReleasedAt: "yesterday",
	})
	if err == nil {
		t.Fatal("expected an error for an unparseable released_at")
	}
	if !strings.Contains(err.Error(), "released_at must be") {
		t.Fatalf("error should name released_at: %v", err)
	}
}

// TestReleaseCreate_AssetLinkOmitsTheFieldsItWasNotGiven pins that an asset
// link carries only what the caller filled in. Every existing fixture set all
// five fields at once, so each guard was decided one way only and a link given
// no direct path would have sent an empty one rather than none.
func TestReleaseCreate_AssetLinkOmitsTheFieldsItWasNotGiven(t *testing.T) {
	client, body := capturedRequest(t, http.MethodPost, pathProjectReleases, http.StatusCreated,
		`{"tag_name":"v4.2.0","name":"","description":"","created_at":"2026-03-02T10:00:00Z","released_at":"2026-03-02T10:00:00Z"}`)

	if _, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42",
		TagName:   "v4.2.0",
		Assets:    &AssetsInput{Links: []AssetLinkInput{{}}},
	}); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}

	var sent struct {
		Assets struct {
			Links []map[string]any `json:"links"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(*body, &sent); err != nil {
		t.Fatalf("unmarshal request body: %v; body=%q", err, string(*body))
	}
	if len(sent.Assets.Links) != 1 {
		t.Fatalf("assets.links = %+v, want the one empty link", sent.Assets.Links)
	}
	if len(sent.Assets.Links[0]) != 0 {
		t.Errorf("assets.links[0] = %v, want no key at all", sent.Assets.Links[0])
	}
}

// TestReleaseUpdate_SendsTheTitleAndNotesItWasGiven pins the request an update
// builds. Both guards survived the mutation gate because the one test reading
// an update body asked only about milestones and the release date, so a
// caller's new title could have been dropped and its absence read as success.
func TestReleaseUpdate_SendsTheTitleAndNotesItWasGiven(t *testing.T) {
	client, body := capturedRequest(t, http.MethodPut, pathReleaseV120, http.StatusOK,
		`{"tag_name":"v1.2.0","name":"Renamed","description":"rewritten"}`)

	if _, err := Update(context.Background(), client, UpdateInput{
		ProjectID:   "42",
		TagName:     testTagV120,
		Name:        new("Renamed"),
		Description: new("rewritten"),
	}); err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}

	var sent struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
	}
	if err := json.Unmarshal(*body, &sent); err != nil {
		t.Fatalf("unmarshal request body: %v; body=%q", err, string(*body))
	}
	if sent.Name == nil || *sent.Name != "Renamed" {
		t.Errorf("name = %v, want %q", sent.Name, "Renamed")
	}
	if sent.Description == nil || *sent.Description != "rewritten" {
		t.Errorf("description = %v, want %q", sent.Description, "rewritten")
	}
}

// TestReleaseUpdate_PartialUpdate_SendsOnlyWhatTheCallerSet holds the body of
// an update to the keys the caller set and no other.
//
// client-go's UpdateReleaseOptions spells the title and the notes without
// `omitempty`, so an update that left them out sent both as null, and GitLab
// stores what it is sent: the notes were erased and the title fell back to
// the tag on every update of the release date or the milestones (issue
// 1305). The milestones key stays absent too, since
// GitLab documents an empty milestones value as "remove every milestone".
func TestReleaseUpdate_PartialUpdate_SendsOnlyWhatTheCallerSet(t *testing.T) {
	tests := []struct {
		name  string
		input UpdateInput
		want  []string
	}{
		{"released_at alone", UpdateInput{ReleasedAt: "2026-01-15T10:00:00Z"}, []string{"released_at"}},
		{"milestones alone", UpdateInput{Milestones: []string{"m1"}}, []string{"milestones"}},
		{"name alone", UpdateInput{Name: new("Renamed")}, []string{"name"}},
		{"description alone", UpdateInput{Description: new("rewritten")}, []string{"description"}},
		// An empty title or empty notes are the caller removing them, which
		// Release allows (length validations only), so each is sent as given
		// rather than dropped as a field left out (issue 1306).
		{"name emptied", UpdateInput{Name: new("")}, []string{"name"}},
		{"description emptied", UpdateInput{Description: new("")}, []string{"description"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, body := capturedRequest(t, http.MethodPut, pathReleaseV120, http.StatusOK,
				`{"tag_name":"v1.2.0","name":"Untouched","description":"untouched"}`)
			tt.input.ProjectID, tt.input.TagName = "42", testTagV120
			if _, err := Update(context.Background(), client, tt.input); err != nil {
				t.Fatalf("Update() unexpected error: %v", err)
			}
			var sent map[string]json.RawMessage
			if err := json.Unmarshal(*body, &sent); err != nil {
				t.Fatalf("unmarshal request body: %v; body=%q", err, string(*body))
			}
			if got := slices.Sorted(maps.Keys(sent)); !slices.Equal(got, tt.want) {
				t.Errorf("update body keys = %v, want %v; body=%s", got, tt.want, string(*body))
			}
		})
	}
}

// ---------------------------------------------------------------------------
// The answer a route gives, and the card a formatter writes
// ---------------------------------------------------------------------------.

// TestActionSpecs_GetRoute_ForbiddenStaysAnError pins that only a 404 becomes
// the not-found card. The route's guard is "an error, and a 404 at that", and
// with its two halves joined the other way every failure (a 403, a 500)
// would be answered as "release not found", telling a model the release does
// not exist when the truth is that it could not look.
func TestActionSpecs_GetRoute_ForbiddenStaysAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	byTool := releaseSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_release_get"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "tag_name": "v1.0.0"})
	if err == nil {
		t.Fatalf("expected an error for a 403, got result %#v", result)
	}
	if _, ok := result.(releaseNotFoundOutput); ok {
		t.Error("a 403 was answered as a release that does not exist")
	}
}

// TestFormatMarkdown_CommitIsTheShortSHAGitLabSent pins which of the two SHAs
// the card shows. Every fixture gave the same string as the short and the full
// id, so reading the wrong one changed nothing; a real response differs, and
// the full one is what the card falls back to when GitLab sent no short form.
func TestFormatMarkdown_CommitIsTheShortSHAGitLabSent(t *testing.T) {
	head := "## Release: Cut\n\n- **Tag**: v5.0.0\n"
	tail := "- **Commit Title**: Tidy\n" + cardHints

	short := FormatMarkdown(Output{
		TagName: "v5.0.0", Name: "Cut",
		Commit: &toolutil.CommitOutput{ID: "0123456789abcdef0123", ShortID: "0123456", Title: "Tidy"},
	})
	if want := head + "- **Commit**: `0123456`\n" + tail; short != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", short, want)
	}

	full := FormatMarkdown(Output{
		TagName: "v5.0.0", Name: "Cut",
		Commit: &toolutil.CommitOutput{ID: "0123456789abcdef0123", Title: "Tidy"},
	})
	if want := head + "- **Commit**: `0123456789abcdef0123`\n" + tail; full != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", full, want)
	}
}

// TestFormatMarkdown_LinksWithNeitherFormCarryNoURLRow pins the third way a
// release can name its page: GitLab sent a links object holding neither the
// self link nor the edit one, and the card writes no URL row rather than a
// label with nothing after it.
func TestFormatMarkdown_LinksWithNeitherFormCarryNoURLRow(t *testing.T) {
	got := FormatMarkdown(Output{TagName: "v0.3.0", Name: "Linkless", Links: &toolutil.LinksOutput{}})

	want := "## Release: Linkless\n\n" +
		"- **Tag**: v0.3.0\n" +
		cardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdown_NilMilestoneIsSkipped pins that a null entry in the
// milestone list is passed over rather than dereferenced. The converter drops
// the nulls GitLab sends, so only a formatter called with a hand-built list
// reaches this, which is exactly what a sibling package's card does.
func TestFormatMarkdown_NilMilestoneIsSkipped(t *testing.T) {
	got := FormatMarkdown(Output{
		TagName:    "v0.4.0",
		Name:       "Partial",
		Milestones: []*toolutil.MilestoneOutput{nil, {Title: "kept"}},
	})

	want := "## Release: Partial\n\n" +
		"- **Tag**: v0.4.0\n" +
		"- **Milestones**: kept\n" +
		cardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdown_UpcomingWithNoDateCarriesNoMarker pins that the calendar
// glyph marks a date and never stands on its own: a release GitLab flagged as
// upcoming but gave no dates for keeps its flag row and grows no empty
// Released row beside it.
func TestFormatMarkdown_UpcomingWithNoDateCarriesNoMarker(t *testing.T) {
	got := FormatMarkdown(Output{TagName: "v0.5.0", Name: "Planned", UpcomingRelease: true})

	want := "## Release: Planned\n\n" +
		"- **Tag**: v0.5.0\n" +
		"- \U0001F4C5 **Upcoming release**\n" +
		cardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestReleaseGet_EveryFieldIsReadFromItsOwnKey asserts the whole top level of
// one release against a response in which no two values agree. Three of these
// keys had no assertion anywhere (description_html, commit_path and tag_path),
// so the converter could have crossed the two paths, or filled the HTML notes
// from the Markdown ones, and every gate would still have been green: an
// assignment carries no branch for either of them to read.
func TestReleaseGet_EveryFieldIsReadFromItsOwnKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/releases/v6.7.8" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{
			"tag_name":"v6.7.8",
			"name":"Topaz",
			"description":"the notes body",
			"description_html":"<p>the notes rendered</p>",
			"created_at":"2026-01-02T03:04:05Z",
			"released_at":"2026-07-08T09:10:11Z",
			"upcoming_release":true,
			"commit_path":"/group/project/-/commit/facefeed",
			"tag_path":"/group/project/-/tags/v6.7.8"
		}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", TagName: "v6.7.8"})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}

	for _, field := range []struct{ name, got, want string }{
		{"tag_name", out.TagName, "v6.7.8"},
		{"name", out.Name, "Topaz"},
		{"description", out.Description, "the notes body"},
		{"description_html", out.DescriptionHTML, "<p>the notes rendered</p>"},
		{"created_at", out.CreatedAt, "2026-01-02T03:04:05Z"},
		{"released_at", out.ReleasedAt, "2026-07-08T09:10:11Z"},
		{"commit_path", out.CommitPath, "/group/project/-/commit/facefeed"},
		{"tag_path", out.TagPath, "/group/project/-/tags/v6.7.8"},
	} {
		t.Run(field.name, func(t *testing.T) {
			if field.got != field.want {
				t.Errorf("%s = %q, want %q", field.name, field.got, field.want)
			}
		})
	}
	if !out.UpcomingRelease {
		t.Error("upcoming_release = false, want true")
	}
}

// TestReleaseOptionsForAction_UnknownNameKeepsTheSharedDefaults pins what the
// metadata switch falls through to. Every action this package declares matches
// a case, so the last comparison was never decided the other way, and a name
// that matches none has to arrive with the shared owner, tags and individual
// tool rather than with nothing at all.
func TestReleaseOptionsForAction_UnknownNameKeepsTheSharedDefaults(t *testing.T) {
	options := releaseOptionsForAction("not_an_action", "gitlab_release_invented")

	if options.OwnerPackage != "releases" {
		t.Errorf("OwnerPackage = %q, want %q", options.OwnerPackage, "releases")
	}
	if options.IndividualTool.Name != "gitlab_release_invented" {
		t.Errorf("IndividualTool.Name = %q, want %q", options.IndividualTool.Name, "gitlab_release_invented")
	}
	if options.Usage == "" || len(options.Aliases) == 0 || len(options.Tags) == 0 {
		t.Errorf("fallback metadata incomplete: usage=%q aliases=%v tags=%v", options.Usage, options.Aliases, options.Tags)
	}
}

// TestReleaseHandlers_EmbeddedAuthor_IsPublishedWhole pins that a release's
// author, which GitLab renders with UserBasic, carries the public_email and
// locked client-go's BasicUser does not model, on every handler that answers
// with a release.
func TestReleaseHandlers_EmbeddedAuthor_IsPublishedWhole(t *testing.T) {
	release := `{"tag_name":"v1.0.0","name":"v1.0.0","author":` + testutil.EmbeddedUserJSON + `}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/releases") {
			testutil.RespondJSON(w, http.StatusOK, "["+release+"]")
			return
		}
		testutil.RespondJSON(w, http.StatusOK, release)
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "list", Users: 1, Call: func() (any, error) { return List(t.Context(), client, ListInput{ProjectID: "10"}) }},
		{Name: "get", Users: 1, Call: func() (any, error) { return Get(t.Context(), client, GetInput{ProjectID: "10", TagName: "v1.0.0"}) }},
		{Name: "get latest", Users: 1, Call: func() (any, error) { return GetLatest(t.Context(), client, GetLatestInput{ProjectID: "10"}) }},
		{Name: "create", Users: 1, Call: func() (any, error) {
			return Create(t.Context(), client, CreateInput{ProjectID: "10", TagName: "v1.0.0"})
		}},
		{Name: "update", Users: 1, Call: func() (any, error) {
			return Update(t.Context(), client, UpdateInput{ProjectID: "10", TagName: "v1.0.0", Name: new("renamed")})
		}},
		{Name: "delete", Users: 1, Call: func() (any, error) {
			return Delete(t.Context(), client, DeleteInput{ProjectID: "10", TagName: "v1.0.0"})
		}},
	})
}
