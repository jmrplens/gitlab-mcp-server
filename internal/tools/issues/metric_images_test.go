// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// metric_images_test.go covers the metric images of an incident: the list,
// the multipart upload, the update of the link and caption, and the delete;
// the routes and bodies they send, the fields they publish, the refusals
// before any request and the hints GitLab's refusals carry, the context each
// request carries, and the Markdown they render.
package issues

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes the metric image actions send for incident 10 of project 42 and
// its metric image 23.
const (
	metricImagesRoute = "/api/v4/projects/42/issues/10/metric_images"
	metricImageRoute  = "/api/v4/projects/42/issues/10/metric_images/23"
)

// metricImageJSON is one IssuableMetricImage entity as GitLab answers it.
const metricImageJSON = `{"id":23,"created_at":"2020-11-13T00:06:18.084Z","filename":"file.png","file_path":"/uploads/-/system/issuable_metric_image/file/23/file.png","url":"https://example.com/metric","url_text":"Example website"}`

// pngBase64 is the eight-byte PNG signature, enough content for an upload the
// mock accepts.
const pngBase64 = "iVBORw0KGgo="

// TestListMetricImages_Success_PublishesEveryImage holds the list to the route
// GitLab mounts and to every image it answers.
func TestListMetricImages_Success_PublishesEveryImage(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+metricImagesRoute, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+metricImageJSON+`,{"id":24,"filename":"b.png","file_path":"/b.png"}]`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListMetricImages(t.Context(), client, MetricImageListInput{ProjectID: "42", IssueIID: 10})
	if err != nil {
		t.Fatalf("ListMetricImages() error: %v", err)
	}
	if out.IssueIID != 10 || len(out.Images) != 2 {
		t.Fatalf("ListMetricImages() = %+v, want two images of incident 10", out)
	}
	first := out.Images[0]
	if first.ID != 23 || first.Filename != "file.png" || first.URL != "https://example.com/metric" || first.URLText != "Example website" || first.CreatedAt == "" {
		t.Errorf("Images[0] = %+v, want image 23 with its link, caption and upload time", first)
	}
	if out.Images[1].ID != 24 || out.Images[1].CreatedAt != "" {
		t.Errorf("Images[1] = %+v, want image 24 with no upload time", out.Images[1])
	}
}

// TestListMetricImages_Empty_IsAnEmptyList holds an incident with no image
// to an empty list rather than a null one.
func TestListMetricImages_Empty_IsAnEmptyList(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	out, err := ListMetricImages(t.Context(), client, MetricImageListInput{ProjectID: "group/project", IssueIID: 10})
	if err != nil {
		t.Fatalf("ListMetricImages() error: %v", err)
	}
	if out.Images == nil || len(out.Images) != 0 {
		t.Errorf("Images = %#v, want an empty list", out.Images)
	}
}

// TestListMetricImages_NullImage_IsLeftOut holds a null among the images to
// being left out rather than published as an image without a name.
func TestListMetricImages_NullImage_IsLeftOut(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[null,`+metricImageJSON+`]`)
	}))
	out, err := ListMetricImages(t.Context(), client, MetricImageListInput{ProjectID: "42", IssueIID: 10})
	if err != nil {
		t.Fatalf("ListMetricImages() error: %v", err)
	}
	if len(out.Images) != 1 || out.Images[0].ID != 23 {
		t.Errorf("Images = %+v, want image 23 alone", out.Images)
	}
}

// TestMetricImages_RequestNotBuilt_EndsTheAction verifies a request the client
// refuses to build ends each of the four actions with that error under its own
// operation, the action's one request being the refused one.
func TestMetricImages_RequestNotBuilt_EndsTheAction(t *testing.T) {
	tests := []struct {
		op, method, path string
		call             func(context.Context, *gitlabclient.Client) error
	}{
		{op: "issue_metric_image_list", method: http.MethodGet, path: metricImagesRoute, call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ListMetricImages(ctx, client, MetricImageListInput{ProjectID: "42", IssueIID: 10})
			return err
		}},
		{op: "issue_metric_image_upload", method: http.MethodPost, path: metricImagesRoute, call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := UploadMetricImage(ctx, client, MetricImageUploadInput{ProjectID: "42", IssueIID: 10, Filename: "a.png", ContentBase64: pngBase64})
			return err
		}},
		{op: "issue_metric_image_update", method: http.MethodPut, path: metricImageRoute, call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := UpdateMetricImage(ctx, client, MetricImageUpdateInput{ProjectID: "42", IssueIID: 10, MetricImageID: 23, URL: new("https://example.com/m")})
			return err
		}},
		{op: "issue_metric_image_delete", method: http.MethodDelete, path: metricImageRoute, call: func(ctx context.Context, client *gitlabclient.Client) error {
			return DeleteMetricImage(ctx, client, MetricImageDeleteInput{ProjectID: "42", IssueIID: 10, MetricImageID: 23})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want it under %q", err, tt.op)
			}
		})
	}
}

// TestUploadMetricImage_Success_SendsAMultipartForm holds the upload to a
// multipart POST whose file field carries the image under its name and whose
// url and url_text fields carry what the caller set.
func TestUploadMetricImage_Success_SendsAMultipartForm(t *testing.T) {
	type sentForm struct {
		filename, url, urlText string
		size                   int
	}
	var sent atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+metricImagesRoute, func(w http.ResponseWriter, r *http.Request) {
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			t.Errorf("parsing the content type: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		form := sentForm{}
		reader := multipart.NewReader(r.Body, params["boundary"])
		for {
			part, perr := reader.NextPart()
			if perr != nil {
				break
			}
			value, _ := io.ReadAll(part)
			switch part.FormName() {
			case "file":
				form.filename, form.size = part.FileName(), len(value)
			case "url":
				form.url = string(value)
			case "url_text":
				form.urlText = string(value)
			}
		}
		sent.Store(form)
		testutil.RespondJSON(w, http.StatusCreated, metricImageJSON)
	})
	client := testutil.NewTestClient(t, mux)

	url, text := "https://example.com/metric", "Example website"
	out, err := UploadMetricImage(t.Context(), client, MetricImageUploadInput{
		ProjectID: "42", IssueIID: 10, Filename: "file.png", ContentBase64: pngBase64, URL: &url, URLText: &text,
	})
	if err != nil {
		t.Fatalf("UploadMetricImage() error: %v", err)
	}
	if out.ID != 23 || out.Filename != "file.png" {
		t.Errorf("UploadMetricImage() = %+v, want image 23", out)
	}
	form, _ := sent.Load().(sentForm)
	if form.filename != "file.png" || form.size != 8 || form.url != url || form.urlText != text {
		t.Errorf("form = %+v, want file.png of 8 bytes with the link and caption", form)
	}
}

// TestUploadMetricImage_Errors covers the refusals of the upload: each
// missing identifier, a missing filename and a missing or doubled source
// before any request, GitLab's refusals with the hint naming incidents and
// membership, and another refusal with GitLab's message.
func TestUploadMetricImage_Errors(t *testing.T) {
	valid := MetricImageUploadInput{ProjectID: "42", IssueIID: 10, Filename: "file.png", ContentBase64: pngBase64}
	tests := []struct {
		name     string
		input    MetricImageUploadInput
		status   int
		wantText string
	}{
		{name: "missing project_id", input: MetricImageUploadInput{IssueIID: 10, Filename: "f.png", ContentBase64: pngBase64}, wantText: "project_id"},
		{name: "missing issue_iid", input: MetricImageUploadInput{ProjectID: "42", Filename: "f.png", ContentBase64: pngBase64}, wantText: "issue_iid"},
		{name: "missing filename", input: MetricImageUploadInput{ProjectID: "42", IssueIID: 10, ContentBase64: pngBase64}, wantText: "filename"},
		{name: "no source", input: MetricImageUploadInput{ProjectID: "42", IssueIID: 10, Filename: "f.png"}, wantText: "issue_metric_image_upload"},
		{name: "forbidden", input: valid, status: http.StatusForbidden, wantText: "membership"},
		{name: "not found", input: valid, status: http.StatusNotFound, wantText: "incident"},
		{name: "bad request", input: valid, status: http.StatusBadRequest, wantText: "issue.get"},
		{name: "server error", input: valid, status: http.StatusInternalServerError, wantText: "issue_metric_image_upload"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := UploadMetricImage(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("UploadMetricImage() error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("UploadMetricImage() sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestUpdateMetricImage_Success_SendsOnlyWhatWasSet holds the update to a PUT
// whose JSON body carries the caption the caller set and leaves out the link
// the caller left out.
func TestUpdateMetricImage_Success_SendsOnlyWhatWasSet(t *testing.T) {
	var body atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("PUT "+metricImageRoute, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body.Store(string(raw))
		testutil.RespondJSON(w, http.StatusOK, metricImageJSON)
	})
	client := testutil.NewTestClient(t, mux)

	text := "Example website"
	out, err := UpdateMetricImage(t.Context(), client, MetricImageUpdateInput{ProjectID: "42", IssueIID: 10, MetricImageID: 23, URLText: &text})
	if err != nil {
		t.Fatalf("UpdateMetricImage() error: %v", err)
	}
	if out.ID != 23 || out.URLText != text {
		t.Errorf("UpdateMetricImage() = %+v, want image 23 with the caption", out)
	}
	var sent map[string]any
	if err = json.Unmarshal([]byte(body.Load().(string)), &sent); err != nil {
		t.Fatalf("decoding the body sent: %v", err)
	}
	if _, hasURL := sent["url"]; hasURL || sent["url_text"] != text {
		t.Errorf("body = %v, want url_text alone", sent)
	}
}

// TestUpdateMetricImage_LinkAndCaption_ReachTheBody holds the update to a
// PUT whose JSON body carries both the link and the caption the caller set.
func TestUpdateMetricImage_LinkAndCaption_ReachTheBody(t *testing.T) {
	var body atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("PUT "+metricImageRoute, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body.Store(string(raw))
		testutil.RespondJSON(w, http.StatusOK, metricImageJSON)
	})
	client := testutil.NewTestClient(t, mux)

	link, text := "https://example.com/dashboard", "Example website"
	if _, err := UpdateMetricImage(t.Context(), client, MetricImageUpdateInput{ProjectID: "42", IssueIID: 10, MetricImageID: 23, URL: &link, URLText: &text}); err != nil {
		t.Fatalf("UpdateMetricImage() error: %v", err)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(body.Load().(string)), &sent); err != nil {
		t.Fatalf("decoding the body sent: %v", err)
	}
	if sent["url"] != link || sent["url_text"] != text {
		t.Errorf("body = %v, want url %q and url_text %q", sent, link, text)
	}
}

// TestDeleteMetricImage_Success_SendsTheDelete holds the delete to the route
// GitLab mounts and to the 204 it answers.
func TestDeleteMetricImage_Success_SendsTheDelete(t *testing.T) {
	var deleted atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE "+metricImageRoute, func(w http.ResponseWriter, _ *http.Request) {
		deleted.Store(true)
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	if err := DeleteMetricImage(t.Context(), client, MetricImageDeleteInput{ProjectID: "42", IssueIID: 10, MetricImageID: 23}); err != nil {
		t.Fatalf("DeleteMetricImage() error: %v", err)
	}
	if !deleted.Load() {
		t.Error("DeleteMetricImage() sent no DELETE to the image's route")
	}
}

// TestMetricImage_ListUpdateDeleteErrors covers the refusals the list, the
// update and the delete share: each missing identifier before any request
// and the 404 GitLab answers, with the hint each carries.
func TestMetricImage_ListUpdateDeleteErrors(t *testing.T) {
	list := func(in MetricImageDeleteInput) error {
		_, err := ListMetricImages(t.Context(), testutil.NewTestClient(t, notFoundHandler()), MetricImageListInput{ProjectID: in.ProjectID, IssueIID: in.IssueIID})
		return err
	}
	update := func(in MetricImageDeleteInput) error {
		_, err := UpdateMetricImage(t.Context(), testutil.NewTestClient(t, notFoundHandler()), MetricImageUpdateInput{ProjectID: in.ProjectID, IssueIID: in.IssueIID, MetricImageID: in.MetricImageID})
		return err
	}
	remove := func(in MetricImageDeleteInput) error {
		return DeleteMetricImage(t.Context(), testutil.NewTestClient(t, notFoundHandler()), in)
	}
	tests := []struct {
		name     string
		call     func(MetricImageDeleteInput) error
		input    MetricImageDeleteInput
		wantText string
	}{
		{name: "list without project_id", call: list, input: MetricImageDeleteInput{IssueIID: 10}, wantText: "project_id"},
		{name: "list without issue_iid", call: list, input: MetricImageDeleteInput{ProjectID: "42"}, wantText: "issue_iid"},
		{name: "list not found", call: list, input: MetricImageDeleteInput{ProjectID: "42", IssueIID: 10}, wantText: "incident"},
		{name: "update without metric_image_id", call: update, input: MetricImageDeleteInput{ProjectID: "42", IssueIID: 10}, wantText: "metric_image_id"},
		{name: "update not found", call: update, input: MetricImageDeleteInput{ProjectID: "42", IssueIID: 10, MetricImageID: 23}, wantText: "issue.metric_image_list"},
		{name: "delete without issue_iid", call: remove, input: MetricImageDeleteInput{ProjectID: "42", MetricImageID: 23}, wantText: "issue_iid"},
		{name: "delete without metric_image_id", call: remove, input: MetricImageDeleteInput{ProjectID: "42", IssueIID: 10}, wantText: "metric_image_id"},
		{name: "delete not found", call: remove, input: MetricImageDeleteInput{ProjectID: "42", IssueIID: 10, MetricImageID: 23}, wantText: "issue.metric_image_list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("error = %v, want one naming %q", err, tt.wantText)
			}
		})
	}
}

// notFoundHandler answers every request with GitLab's 404.
func notFoundHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	})
}

// TestMetricImage_CarriesTheCallersContext holds each of the four requests to
// the handler's context: a context that ends when the request arrives ends
// the call.
func TestMetricImage_CarriesTheCallersContext(t *testing.T) {
	calls := map[string]func(*testing.T) error{
		"list": func(t *testing.T) error {
			t.Helper()
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) { testutil.RespondJSON(w, http.StatusOK, `[]`) })
			_, err := ListMetricImages(ctx, client, MetricImageListInput{ProjectID: "42", IssueIID: 10})
			return err
		},
		"upload": func(t *testing.T) error {
			t.Helper()
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusCreated, metricImageJSON)
			})
			_, err := UploadMetricImage(ctx, client, MetricImageUploadInput{ProjectID: "42", IssueIID: 10, Filename: "f.png", ContentBase64: pngBase64})
			return err
		},
		"update": func(t *testing.T) error {
			t.Helper()
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) { testutil.RespondJSON(w, http.StatusOK, metricImageJSON) })
			_, err := UpdateMetricImage(ctx, client, MetricImageUpdateInput{ProjectID: "42", IssueIID: 10, MetricImageID: 23})
			return err
		},
		"delete": func(t *testing.T) error {
			t.Helper()
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
			return DeleteMetricImage(ctx, client, MetricImageDeleteInput{ProjectID: "42", IssueIID: 10, MetricImageID: 23})
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			if err := call(t); !errors.Is(err, context.Canceled) {
				t.Fatalf("%s error = %v, want context.Canceled", name, err)
			}
		})
	}
}

// TestFormatMetricImageListMarkdown covers the rendered list: the empty
// incident, and an incident whose file name is escaped in its table cell,
// whose link is labeled with its caption, and whose next steps name the
// canonical action IDs.
func TestFormatMetricImageListMarkdown(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		if got := FormatMetricImageListMarkdown(MetricImageListOutput{IssueIID: 10}); !strings.Contains(got, "No metric images found") {
			t.Errorf("empty list rendered %q", got)
		}
	})
	t.Run("images", func(t *testing.T) {
		got := FormatMetricImageListMarkdown(MetricImageListOutput{IssueIID: 10, Images: []MetricImageOutput{
			{ID: 23, Filename: "a|b.png", FilePath: "/a.png", URL: "https://example.com/m", URLText: "dashboard"},
			{ID: 24, Filename: "c.png", URL: "https://example.com/n"},
			{ID: 25, Filename: "d.png"},
		}})
		for _, want := range []string{"Incident #10 Metric Images", "| 23 |", "a&#124;b.png", "[dashboard](https://example.com/m)", "https://example.com/n", "issue.metric_image_upload", "issue.metric_image_update"} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(got, want) {
					t.Errorf("rendered list lacks %q:\n%s", want, got)
				}
			})
		}
		if !strings.Contains(got, toolutil.HintPreserveLinks) {
			t.Errorf("a list with links does not ask to preserve them:\n%s", got)
		}
	})
	t.Run("images without a link", func(t *testing.T) {
		got := FormatMetricImageListMarkdown(MetricImageListOutput{IssueIID: 10, Images: []MetricImageOutput{{ID: 25, Filename: "d.png"}}})
		if !strings.Contains(got, "d.png") || strings.Contains(got, toolutil.HintPreserveLinks) {
			t.Errorf("a list without a link lacks its image or asks to preserve links:\n%s", got)
		}
	})
}

// TestFormatMetricImageMarkdown covers the card of one image: its fields,
// its link labeled with its caption, and the next steps naming the canonical
// action IDs.
func TestFormatMetricImageMarkdown(t *testing.T) {
	got := FormatMetricImageMarkdown(MetricImageOutput{ID: 23, Filename: "file.png", FilePath: "/f.png", URL: "https://example.com/m", URLText: "dashboard", CreatedAt: "2020-11-13T00:06:18Z"})
	for _, want := range []string{"Metric Image #23", "file.png", "[dashboard](https://example.com/m)", "issue.metric_image_list", "issue.metric_image_update"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
}
