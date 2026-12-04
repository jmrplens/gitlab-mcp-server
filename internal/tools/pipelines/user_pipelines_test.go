// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// user_pipelines_test.go covers the list of the pipelines the caller
// triggered (GET /pipelines): the filters it sends, the keyset continuation
// it follows and the bare cursor it accepts, the conversion of every key the
// entity sends, the durations read off the captured answer so a null stays
// apart from 0, the refusals before and after a request, the context the
// request carries, and the Markdown of a page.
package pipelines

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// userPipelineJSON is one pipeline as API::Entities::Ci::UserPipeline sends
// it, a merge request pipeline the caller may read.
const userPipelineJSON = `{
	"id": 7, "iid": 3, "project_id": 42, "sha": "0123456789abcdef", "ref": "refs/merge-requests/5/head",
	"status": "success", "source": "merge_request_event",
	"created_at": "2026-11-01T10:00:00Z", "updated_at": "2026-11-01T10:05:00Z",
	"web_url": "https://gitlab.example.com/g/p/-/pipelines/7", "name": "MR pipeline",
	"project": {"id": 42, "description": "demo", "name": "p", "name_with_namespace": "g / p", "path": "p", "path_with_namespace": "g/p", "created_at": "2026-01-01T00:00:00Z"},
	"started_at": "2026-11-01T10:01:00Z", "finished_at": "2026-11-01T10:04:00Z",
	"duration": 180, "queued_duration": 60,
	"detailed_status": {"icon": "status_success", "text": "Passed", "label": "passed", "group": "success", "tooltip": "passed", "has_details": true, "details_path": "/g/p/-/pipelines/7"},
	"merge_request": {"iid": 5, "title": "Add a feature", "web_url": "https://gitlab.example.com/g/p/-/merge_requests/5"}
}`

// TestListMine_Filters_ReachTheQueryAndEveryKeyIsKept sends every filter the
// route declares and holds the query to them, then holds the output to every
// key of the entity, the project and the merge request included.
func TestListMine_Filters_ReachTheQueryAndEveryKeyIsKept(t *testing.T) {
	var got url.Values
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/pipelines", func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		testutil.RespondJSON(w, http.StatusOK, `[`+userPipelineJSON+`]`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListMine(t.Context(), client, ListMineInput{
		Source: "merge_request_event", CreatedAfter: "2026-10-01T00:00:00Z", CreatedBefore: "2026-12-01T00:00:00Z",
		OrderBy: "created_at", Sort: "desc", PerPage: 5,
	})
	if err != nil {
		t.Fatalf("ListMine() error: %v", err)
	}
	want := url.Values{
		"source": {"merge_request_event"}, "created_after": {"2026-10-01T00:00:00Z"}, "created_before": {"2026-12-01T00:00:00Z"},
		"order_by": {"created_at"}, "sort": {"desc"}, "per_page": {"5"},
	}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("query = %v, want %v", got, want)
	}
	wantPipeline := MineOutput{
		ID: 7, IID: 3, ProjectID: 42, Status: "success", Source: "merge_request_event",
		Ref: "refs/merge-requests/5/head", SHA: "0123456789abcdef", Name: "MR pipeline",
		WebURL:    "https://gitlab.example.com/g/p/-/pipelines/7",
		CreatedAt: "2026-11-01T10:00:00Z", UpdatedAt: "2026-11-01T10:05:00Z",
		StartedAt: "2026-11-01T10:01:00Z", FinishedAt: "2026-11-01T10:04:00Z",
		Duration: new(int64(180)), QueuedDuration: new(int64(60)),
		DetailedStatus: &StatusOutput{
			Icon: "status_success", Text: "Passed", Label: "passed", Group: "success", Tooltip: "passed",
			HasDetails: true, DetailsPath: "/g/p/-/pipelines/7",
		},
		MergeRequest: &MineMergeRequestOutput{IID: 5, Title: "Add a feature", WebURL: "https://gitlab.example.com/g/p/-/merge_requests/5"},
		Project: &MineProjectOutput{
			ID: 42, Description: "demo", Name: "p", NameWithNamespace: "g / p", Path: "p", PathWithNamespace: "g/p",
			CreatedAt: "2026-01-01T00:00:00Z",
		},
	}
	if len(out.Pipelines) != 1 || !reflect.DeepEqual(out.Pipelines[0], wantPipeline) {
		t.Errorf("pipelines = %+v, want exactly %+v", out.Pipelines, wantPipeline)
	}
}

// TestListMine_NoProjectNorMergeRequest_LeavesThemOut verifies a pipeline
// GitLab sends without a merge request, which it omits when the caller may
// not read it, converts with neither object.
func TestListMine_NoProjectNorMergeRequest_LeavesThemOut(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"status":"running","source":"push","ref":"main","sha":"abc"}]`)
	}))
	out, err := ListMine(t.Context(), client, ListMineInput{})
	if err != nil {
		t.Fatalf("ListMine() error: %v", err)
	}
	if len(out.Pipelines) != 1 || out.Pipelines[0].MergeRequest != nil || out.Pipelines[0].Project != nil || out.Pipelines[0].DetailedStatus != nil {
		t.Errorf("pipelines = %+v, want one with no merge request, project or detailed status", out.Pipelines)
	}
}

// TestListMine_Durations_KeepZeroApartFromNull verifies the two durations are
// read off the captured answer: a pipeline that ran in 0 seconds keeps its 0,
// and one GitLab sends null for, a pipeline that has not run, carries none,
// where client-go's int64 would read both as 0.
func TestListMine_Durations_KeepZeroApartFromNull(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[
			{"id":1,"status":"success","source":"push","ref":"main","sha":"abc","duration":0,"queued_duration":3},
			{"id":2,"status":"created","source":"push","ref":"main","sha":"def","duration":null,"queued_duration":null}
		]`)
	}))
	out, err := ListMine(t.Context(), client, ListMineInput{})
	if err != nil {
		t.Fatalf("ListMine() error: %v", err)
	}
	if len(out.Pipelines) != 2 {
		t.Fatalf("pipelines = %+v, want two", out.Pipelines)
	}
	ran := out.Pipelines[0]
	if ran.Duration == nil || *ran.Duration != 0 || ran.QueuedDuration == nil || *ran.QueuedDuration != 3 {
		t.Errorf("the pipeline that ran reads duration %v and queued_duration %v, want 0 and 3", ran.Duration, ran.QueuedDuration)
	}
	if created := out.Pipelines[1]; created.Duration != nil || created.QueuedDuration != nil {
		t.Errorf("the pipeline that has not run reads duration %v and queued_duration %v, want neither", created.Duration, created.QueuedDuration)
	}
}

// TestCapturedMine_Refusals_NameTheFault verifies the reader of the captured
// list refuses a body that is not a list and a count that differs from the
// SDK's.
func TestCapturedMine_Refusals_NameTheFault(t *testing.T) {
	if _, err := capturedMine(gitlabclient.CapturedBody([]byte(`{"not":"a list"}`)), 0); err == nil {
		t.Error("capturedMine(an object) error = nil, want a decode failure")
	}
	_, err := capturedMine(gitlabclient.CapturedBody([]byte(`[{"id":1},{"id":2}]`)), 1)
	if err == nil || !strings.Contains(err.Error(), "holds 2 pipelines and the SDK decoded 1") {
		t.Errorf("capturedMine(two for one) error = %v, want the count mismatch", err)
	}
}

// TestListMine_CaptureRefused_ReturnsTheOperationError verifies a captured
// answer the reader refuses fails the list under its operation, through the
// seam no answer the SDK decodes can reach.
func TestListMine_CaptureRefused_ReturnsTheOperationError(t *testing.T) {
	refusal := errors.New("refused capture")
	original := readCapturedMine
	readCapturedMine = func(*gitlabclient.ResponseCapture, int) ([]mineExtra, error) { return nil, refusal }
	t.Cleanup(func() { readCapturedMine = original })

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+userPipelineJSON+`]`)
	}))
	_, err := ListMine(t.Context(), client, ListMineInput{})
	if !errors.Is(err, refusal) || !strings.Contains(err.Error(), opListMine) {
		t.Errorf("ListMine() error = %v, want the refusal under %s", err, opListMine)
	}
}

// TestListMine_KeysetPage_FollowsTheNextPageToken reads the list past its
// first page through the next_page_token it publishes: the second request
// carries exactly the query of GitLab's next link, its cursor included, and
// the last page publishes no token.
func TestListMine_KeysetPage_FollowsTheNextPageToken(t *testing.T) {
	listing := &testutil.KeysetListing{
		Path: "/api/v4/pipelines", Param: "cursor", Value: "eyJpZCI6IjIifQ",
		First:  `[{"id":3,"status":"success"},{"id":2,"status":"failed"}]`,
		Second: `[{"id":1,"status":"success"}]`,
	}
	client := testutil.NewTestClient(t, listing)

	first, err := ListMine(t.Context(), client, ListMineInput{Source: "push", PerPage: 2})
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if len(first.Pipelines) != 2 || !first.Pagination.HasMore || first.Pagination.NextPageToken != listing.NextLink() {
		t.Fatalf("first page = %d pipelines, pagination %+v; want 2 and the next link %s", len(first.Pipelines), first.Pagination, listing.NextLink())
	}
	second, err := ListMine(t.Context(), client, ListMineInput{PageToken: first.Pagination.NextPageToken})
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if len(second.Pipelines) != 1 || second.Pagination.HasMore || second.Pagination.NextPageToken != "" {
		t.Errorf("second page = %d pipelines, pagination %+v; want 1 and no successor", len(second.Pipelines), second.Pagination)
	}
	queries := listing.Queries()
	if len(queries) != 2 {
		t.Fatalf("requests = %v, want two", queries)
	}
	wantSecond := url.Values{"source": {"push"}, "per_page": {"2"}, "cursor": {"eyJpZCI6IjIifQ"}}
	if !maps.EqualFunc(queries[1], wantSecond, slices.Equal) {
		t.Errorf("second request query = %v, want exactly the next link's %v", queries[1], wantSecond)
	}
	if queries[0].Has("cursor") || queries[0].Has("pagination") {
		t.Errorf("first request query = %v, want no cursor and no pagination parameter, which the route does not declare", queries[0])
	}
}

// TestListMine_BareCursor_IsSentAsTheCursor verifies a page_token that is not
// a link, the cursor a caller copied out of GitLab's Link header, is sent as
// the cursor parameter beside the filters.
func TestListMine_BareCursor_IsSentAsTheCursor(t *testing.T) {
	var got url.Values
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	out, err := ListMine(t.Context(), client, ListMineInput{PageToken: "eyJpZCI6IjkifQ", Source: "web"})
	if err != nil {
		t.Fatalf("ListMine() error: %v", err)
	}
	if got.Get("cursor") != "eyJpZCI6IjkifQ" || got.Get("source") != "web" {
		t.Errorf("query = %v, want the cursor and the source", got)
	}
	if out.Pipelines == nil || len(out.Pipelines) != 0 {
		t.Errorf("pipelines = %#v, want an empty, non-nil page", out.Pipelines)
	}
}

// TestListMine_Refusals_SendNothingOrCarryTheHint covers the date the input
// refuses before any request, the 400 GitLab answers an invalid filter with,
// and an error any other status carries.
func TestListMine_Refusals_SendNothingOrCarryTheHint(t *testing.T) {
	t.Run("unparseable date", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		_, err := ListMine(t.Context(), client, ListMineInput{CreatedAfter: "yesterday"})
		if err == nil || !strings.Contains(err.Error(), "created_after") || !strings.Contains(err.Error(), opListMine) {
			t.Errorf("error = %v, want one naming created_after under %s", err, opListMine)
		}
	})
	tests := []struct {
		name   string
		status int
		want   string
	}{
		{name: "invalid filter", status: http.StatusBadRequest, want: "order_by only created_at"},
		{name: "server error", status: http.StatusInternalServerError, want: opListMine},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"error":"refused"}`)
			}))
			_, err := ListMine(t.Context(), client, ListMineInput{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to say %q", err, tt.want)
			}
		})
	}
}

// TestListMine_Request_CarriesTheHandlersContext proves the list sends its
// request with the caller's context, and that a context already cancelled
// sends nothing.
func TestListMine_Request_CarriesTheHandlersContext(t *testing.T) {
	t.Run("cancelled in flight", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
		})
		if _, err := ListMine(ctx, client, ListMineInput{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
		}
	})
	t.Run("cancelled before", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		if _, err := ListMine(testutil.CancelledCtx(t), client, ListMineInput{}); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	})
}

// TestFormatListMineMarkdown_RendersEachPipelineWithItsProject verifies the
// table links each pipeline, names its project, escapes what GitLab authored,
// and says so when the page is empty.
func TestFormatListMineMarkdown_RendersEachPipelineWithItsProject(t *testing.T) {
	empty := FormatListMineMarkdown(ListMineOutput{})
	if empty != "No pipelines triggered by you found.\n" {
		t.Errorf("empty page rendered %q, want the empty message", empty)
	}
	md := FormatListMineMarkdown(ListMineOutput{
		Pipelines: []MineOutput{{
			ID: 7, Status: "success", Source: "push", Ref: "fix|pipe", SHA: "0123456789abcdef",
			WebURL: "https://gitlab.example.com/g/p/-/pipelines/7", CreatedAt: "2026-11-01T10:00:00Z",
			Project: &MineProjectOutput{PathWithNamespace: "g/p"},
		}, {ID: 8, Status: "failed"}},
		Pagination: toolutil.PaginationOutput{HasMore: true, NextPageToken: "https://gitlab.example.com/api/v4/pipelines?cursor=x"},
	})
	for _, want := range []string{"Your Pipelines", "[#7](https://gitlab.example.com/g/p/-/pipelines/7)", "g/p", "fix&#124;pipe", "01234567", "1 Nov 2026 10:00 UTC", actionPipelineGet} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown lacks %q:\n%s", want, md)
			}
		})
	}
	if strings.Contains(md, "0123456789abcdef") {
		t.Errorf("markdown shows the whole SHA, want its first eight characters:\n%s", md)
	}
}
