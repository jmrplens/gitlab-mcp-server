// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// data_management_test.go covers the four data management actions: the
// route, query and body each sends, the records they publish with the
// identifier as a string whatever GitLab sent, the pagination of the list,
// the refusals before any request, the hints of GitLab's refusals and the
// context each request carries.
package datamanagement

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// recordBody is one API::Entities::Admin::Model of a model Geo verifies.
const recordBody = `{"record_identifier":1,"model_class":"Project","created_at":"2026-12-04T10:07:08.882Z","file_size":null,` +
	`"checksum_information":{"checksum":"abc","last_checksum":"2026-12-04T11:00:00Z","checksum_state":"succeeded","checksum_retry_count":0,"checksum_retry_at":null,"checksum_failure":null}}`

// request is what one request carried.
type request struct {
	method, path, query, body string
}

// recordingClient answers every request with status, body and the headers
// given, and stores what the request carried.
func recordingClient(t *testing.T, status int, body string, headers map[string]string, got *atomic.Value) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		got.Store(request{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: strings.TrimSpace(string(payload))})
		for name, value := range headers {
			w.Header().Set(name, value)
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// TestList_SendsTheFiltersAndPublishesThePage holds the list to its route,
// to the filters, sort and page it was given, and to the page it publishes.
func TestList_SendsTheFiltersAndPublishesThePage(t *testing.T) {
	var got atomic.Value
	client := recordingClient(t, http.StatusOK, "["+recordBody+"]", map[string]string{"X-Page": "2", "X-Per-Page": "1", "X-Next-Page": "3"}, &got)
	out, err := List(t.Context(), client, ListInput{
		ModelName: "projects", Identifiers: []string{"1", "2"}, ChecksumState: "succeeded", Sort: "desc", Page: 2, PerPage: 1,
	})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	req := got.Load().(request)
	if req.method != http.MethodGet || req.path != "/api/v4/admin/data_management/projects" ||
		req.query != "checksum_state=succeeded&identifiers%5B%5D=1&identifiers%5B%5D=2&page=2&per_page=1&sort=desc" {
		t.Errorf("request = %+v", req)
	}
	if len(out.Records) != 1 || out.Records[0].RecordIdentifier != "1" || out.Records[0].ChecksumInformation == nil ||
		out.Records[0].ChecksumInformation.ChecksumState != "succeeded" || out.Pagination.NextPage != 3 {
		t.Errorf("output = %+v", out)
	}
}

// TestList_ANullAnswer_IsPublishedEmpty holds the list to publishing an empty
// one, never null, when GitLab answers null.
func TestList_ANullAnswer_IsPublishedEmpty(t *testing.T) {
	var got atomic.Value
	out, err := List(t.Context(), recordingClient(t, http.StatusOK, "null", nil, &got), ListInput{ModelName: "projects"})
	if err != nil || out.Records == nil || len(out.Records) != 0 {
		t.Errorf("records = %#v, %v, want an empty list", out.Records, err)
	}
}

// TestList_Keyset_SendsThePaginationMode holds a keyset list to sending the
// mode GitLab pages by keyset with.
func TestList_Keyset_SendsThePaginationMode(t *testing.T) {
	var got atomic.Value
	out, err := List(t.Context(), recordingClient(t, http.StatusOK, "[]", nil, &got), ListInput{
		ModelName: "lfs_objects", Pagination: "keyset",
	})
	if err != nil || out.Records == nil {
		t.Fatalf("output = %+v, error = %v, want an empty page", out, err)
	}
	if req := got.Load().(request); req.query != "pagination=keyset" {
		t.Errorf("query = %q", req.query)
	}
}

// TestList_Keyset_FollowsTheNextLink holds a keyset list to asking for the
// next page with the query of the next link the previous page published,
// cursor included, and to publishing the next link of the page it gets.
func TestList_Keyset_FollowsTheNextLink(t *testing.T) {
	const (
		next  = "http://gitlab.example.com/api/v4/admin/data_management/lfs_objects?cursor=eyJpZCI6Mn0&pagination=keyset&per_page=1"
		after = "http://gitlab.example.com/api/v4/admin/data_management/lfs_objects?cursor=eyJpZCI6M30&pagination=keyset&per_page=1"
	)
	var got atomic.Value
	client := recordingClient(t, http.StatusOK, "["+recordBody+"]", map[string]string{"Link": "<" + after + `>; rel="next"`}, &got)
	out, err := List(t.Context(), client, ListInput{ModelName: "lfs_objects", PageToken: next})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(request); req.path != "/api/v4/admin/data_management/lfs_objects" ||
		req.query != "cursor=eyJpZCI6Mn0&pagination=keyset&per_page=1" {
		t.Errorf("request = %+v, want the next link's route and query", req)
	}
	if len(out.Records) != 1 || out.Pagination.NextPageToken != after {
		t.Errorf("page = %+v, want one record and the next link %q", out, after)
	}
}

// TestRecordActions_SendTheirRequest holds the read and the two checksum
// writes to their method, route and body.
func TestRecordActions_SendTheirRequest(t *testing.T) {
	tests := []struct {
		name   string
		answer string
		call   func(context.Context, *gitlabclient.Client) error
		want   request
	}{
		{name: "get by integer", answer: recordBody, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := Get(ctx, c, GetInput{ModelName: "projects", RecordIdentifier: "1"})
			if err == nil && out.ModelClass != "Project" {
				return errors.New("record not published")
			}
			return err
		}, want: request{method: http.MethodGet, path: "/api/v4/admin/data_management/projects/1"}},
		{name: "get with its links", answer: `{"record_identifier":1,"model_class":"Project","links":[{"type":"view_model","text":"View project","link":"https://gitlab.example.com/g/p"}]}`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := Get(ctx, c, GetInput{ModelName: "projects", RecordIdentifier: "1"})
			if err == nil && !slices.Equal(out.Links, []RecordLink{{Type: "view_model", Text: "View project", Link: "https://gitlab.example.com/g/p"}}) {
				return fmt.Errorf("links = %+v, want the one sent", out.Links)
			}
			return err
		}, want: request{method: http.MethodGet, path: "/api/v4/admin/data_management/projects/1"}},
		{name: "get by composite key", answer: `{"record_identifier":"MSAy","model_class":"Upload"}`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := Get(ctx, c, GetInput{ModelName: "uploads", RecordIdentifier: "MSAy"})
			if err == nil && out.RecordIdentifier != "MSAy" {
				return errors.New("identifier not published")
			}
			return err
		}, want: request{method: http.MethodGet, path: "/api/v4/admin/data_management/uploads/MSAy"}},
		{name: "record checksum", answer: recordBody, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := RecordChecksum(ctx, c, RecordChecksumInput{ModelName: "projects", RecordIdentifier: 1})
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/data_management/projects/1/checksum"}},
		{name: "model checksum", answer: `{"status":"success","message":"Batch verification enqueued"}`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			out, err := ModelChecksum(ctx, c, ModelChecksumInput{ModelName: "projects", ChecksumState: "failed"})
			if err == nil && out.Status != "success" {
				return errors.New("status not published")
			}
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/data_management/projects/checksum", body: `{"checksum_state":"failed"}`}},
		{name: "model checksum of named records", answer: `{"status":"success","message":"Batch verification enqueued"}`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ModelChecksum(ctx, c, ModelChecksumInput{ModelName: "projects", Identifiers: []string{"1", "MSAy"}, ChecksumState: "failed"})
			return err
		}, want: request{method: http.MethodPut, path: "/api/v4/admin/data_management/projects/checksum", body: `{"identifiers":["1","MSAy"],"checksum_state":"failed"}`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			if err := tt.call(t.Context(), recordingClient(t, http.StatusOK, tt.answer, nil, &got)); err != nil {
				t.Fatalf("error: %v", err)
			}
			if req := got.Load().(request); req.method != tt.want.method || req.path != tt.want.path || req.body != tt.want.body {
				t.Errorf("request = %+v, want %+v", req, tt.want)
			}
		})
	}
}

// TestRefusals_CarryTheirHints holds GitLab's 400, 404 and 403 to the way out
// each names.
func TestRefusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{status: http.StatusBadRequest, want: "plural"},
		{status: http.StatusNotFound, want: "does not serve the data management API"},
		{status: http.StatusForbidden, want: "Premium"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			var got atomic.Value
			_, err := ModelChecksum(t.Context(), recordingClient(t, tt.status, `{"message":"refused"}`, nil, &got), ModelChecksumInput{ModelName: "projects"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
	var got atomic.Value
	if _, err := ModelChecksum(t.Context(), recordingClient(t, http.StatusForbidden, `{"message":"403 Forbidden - Your account has been blocked."}`, nil, &got), ModelChecksumInput{ModelName: "projects"}); err == nil || strings.Contains(err.Error(), "Premium") {
		t.Errorf("blocked account refusal = %v, want one without the Premium hint", err)
	}
	if _, err := List(t.Context(), recordingClient(t, http.StatusBadRequest, `{"error":"model_name does not have a valid value"}`, nil, &got), ListInput{ModelName: "project"}); err == nil || !strings.Contains(err.Error(), "plural") {
		t.Errorf("list refusal = %v", err)
	}
}

// TestRefusals_NotFound_NamesARecordOnlyWhereTheRouteNamesOne holds a 404 to
// what it means on each route: a record GitLab did not find on the two that
// name one, and an API nothing mounts on the list and the model-wide
// recalculation, which send no record identifier to point at.
func TestRefusals_NotFound_NamesARecordOnlyWhereTheRouteNamesOne(t *testing.T) {
	tests := []struct {
		name       string
		call       func(context.Context, *gitlabclient.Client) error
		wantRecord bool
	}{
		{name: "list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := List(ctx, c, ListInput{ModelName: "projects"})
			return err
		}},
		{name: "get", wantRecord: true, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Get(ctx, c, GetInput{ModelName: "projects", RecordIdentifier: "7"})
			return err
		}},
		{name: "record checksum", wantRecord: true, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := RecordChecksum(ctx, c, RecordChecksumInput{ModelName: "projects", RecordIdentifier: 7})
			return err
		}},
		{name: "model checksum", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ModelChecksum(ctx, c, ModelChecksumInput{ModelName: "projects"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			err := tt.call(t.Context(), recordingClient(t, http.StatusNotFound, `{"message":"404 Not Found"}`, nil, &got))
			if err == nil {
				t.Fatal("error = nil, want the 404")
			}
			want, unwanted := hintNotMounted, hintNotFound
			if tt.wantRecord {
				want, unwanted = hintNotFound, hintNotMounted
			}
			if msg := err.Error(); !strings.Contains(msg, want) || strings.Contains(msg, unwanted) {
				t.Errorf("error = %v, want one carrying %q and not %q", err, want, unwanted)
			}
		})
	}
}

// TestRefusals_SendNothing holds every missing parameter to a refusal before
// any request.
func TestRefusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	tests := []struct {
		name, want string
		call       func(context.Context) error
	}{
		{name: "list without model", want: "model_name", call: func(ctx context.Context) error {
			_, err := List(ctx, client, ListInput{ModelName: " "})
			return err
		}},
		{name: "get without identifier", want: "record_identifier", call: func(ctx context.Context) error {
			_, err := Get(ctx, client, GetInput{ModelName: "projects"})
			return err
		}},
		{name: "checksum without model", want: "model_name", call: func(ctx context.Context) error {
			_, err := RecordChecksum(ctx, client, RecordChecksumInput{RecordIdentifier: 1})
			return err
		}},
		{name: "checksum without identifier", want: "record_identifier", call: func(ctx context.Context) error {
			_, err := RecordChecksum(ctx, client, RecordChecksumInput{ModelName: "projects"})
			return err
		}},
		{name: "model checksum without model", want: "model_name", call: func(ctx context.Context) error {
			_, err := ModelChecksum(ctx, client, ModelChecksumInput{})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(t.Context()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %s", err, tt.want)
			}
		})
	}
}

// managementAction is one action called with everything it requires, the
// operation its errors are under and the one request it sends.
type managementAction struct {
	name, op, method, path string
	call                   func(context.Context, *gitlabclient.Client) error
}

// managementActions are the four actions, each on the model projects.
func managementActions() []managementAction {
	const model = "/api/v4/admin/data_management/projects"
	return []managementAction{
		{name: "list", op: opList, method: http.MethodGet, path: model, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := List(ctx, c, ListInput{ModelName: "projects"})
			return err
		}},
		{name: "get", op: opGet, method: http.MethodGet, path: model + "/1", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Get(ctx, c, GetInput{ModelName: "projects", RecordIdentifier: "1"})
			return err
		}},
		{name: "record checksum", op: opRecordChecksum, method: http.MethodPut, path: model + "/1/checksum", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := RecordChecksum(ctx, c, RecordChecksumInput{ModelName: "projects", RecordIdentifier: 1})
			return err
		}},
		{name: "model checksum", op: opModelChecksum, method: http.MethodPut, path: model + "/checksum", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ModelChecksum(ctx, c, ModelChecksumInput{ModelName: "projects"})
			return err
		}},
	}
}

// TestRequests_NotBuilt_EndTheAction holds each action to a request that
// could not be built: it ends in that failure under its own operation, having
// asked for that one request.
func TestRequests_NotBuilt_EndTheAction(t *testing.T) {
	for _, tt := range managementActions() {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want one under %s", err, tt.op)
			}
		})
	}
}

// TestActions_OnAnEndedContext_AnswerItsErrorAlone holds each action to
// stopping before it builds a request when its context has already ended:
// the error is the context's own, with no operation around it.
func TestActions_OnAnEndedContext_AnswerItsErrorAlone(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	for _, tt := range managementActions() {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(testutil.CancelledCtx(t), client); err == nil || err.Error() != context.Canceled.Error() {
				t.Errorf("error = %v, want %v and nothing around it", err, context.Canceled)
			}
		})
	}
}

// TestRequests_CarryTheCallersContext proves each action hands its context
// to the request it sends.
func TestRequests_CarryTheCallersContext(t *testing.T) {
	for _, tt := range managementActions() {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}
