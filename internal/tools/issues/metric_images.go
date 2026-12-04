// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package issues

import (
	"context"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two routes of an incident's metric images, with the project's escaped
// ID or path and the issue's IID in their segments, and the image ID in the
// second. GitLab's Enterprise Edition mounts them (ee/lib/ee/api/issues.rb)
// behind the incident_metric_upload licensed feature, Premium. client-go
// models the alert's metric images and not the incident's, so every request
// is built here.
const (
	metricImagesPathFormat = "projects/%s/issues/%d/metric_images"
	metricImagePathFormat  = "projects/%s/issues/%d/metric_images/%d"
)

// The hints a refused metric image request carries. GitLab answers 404 for an
// issue that is not an incident as for one that does not exist, since its
// policy withholds every metric image permission from any other issue type,
// and 403 to a caller who is not a member of the project for the writes.
const (
	metricImagesNotFoundHint = "metric images exist only on incidents (issue_type incident) of a Premium or Ultimate instance; verify issue_iid with issue.get, and GitLab also answers 404 for an issue that is not an incident"
	metricImageNotFoundHint  = "verify metric_image_id with issue.metric_image_list"
	metricImageUploadHint    = "uploading a metric image requires project membership on an incident of a Premium or Ultimate instance, and an image file GitLab accepts; verify issue_iid with issue.get"
)

// MetricImageOutput is one metric image of an incident, as GitLab's
// API::Entities::IssuableMetricImage exposes it: its ID, when it was
// uploaded, the uploaded file's name and path, and the link and caption shown
// above it in the incident's Metrics tab.
type MetricImageOutput struct {
	toolutil.HintableOutput
	ID        int64  `json:"id"`
	CreatedAt string `json:"created_at,omitempty"`
	Filename  string `json:"filename"`
	FilePath  string `json:"file_path"`
	URL       string `json:"url"`
	URLText   string `json:"url_text"`
}

// MetricImageListOutput is every metric image of one incident. GitLab answers
// them in one array, oldest first, and pages none of them, so the output
// carries no pagination.
type MetricImageListOutput struct {
	toolutil.HintableOutput
	IssueIID int64               `json:"issue_iid"`
	Images   []MetricImageOutput `json:"images"`
}

// MetricImageListInput identifies the incident whose metric images are listed.
type MetricImageListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Internal ID of the incident,required"`
}

// MetricImageUploadInput describes the image to upload to an incident.
// Exactly one of FilePath or ContentBase64 is given.
type MetricImageUploadInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id"               jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID      int64                `json:"issue_iid"                jsonschema:"Internal ID of the incident,required"`
	FilePathLocal string               `json:"file_path,omitempty"      jsonschema:"Absolute path to a local image file on the MCP server filesystem. Alternative to content_base64. Only one of file_path or content_base64 should be provided."`
	ContentBase64 string               `json:"content_base64,omitempty" jsonschema:"Base64-encoded image content. Only one of file_path or content_base64 should be provided."`
	Filename      string               `json:"filename"                 jsonschema:"Name the uploaded image file is stored under,required"`
	URL           *string              `json:"url,omitempty"            jsonschema:"URL to view more metric information, shown as the link above the image"`
	URLText       *string              `json:"url_text,omitempty"       jsonschema:"Description of the image or of the URL"`
}

// MetricImageUpdateInput names the metric image to update and the link and
// caption to set on it.
type MetricImageUpdateInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id"         jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID      int64                `json:"issue_iid"          jsonschema:"Internal ID of the incident,required"`
	MetricImageID int64                `json:"metric_image_id"    jsonschema:"ID of the metric image,required"`
	URL           *string              `json:"url,omitempty"      jsonschema:"URL to view more metric information, shown as the link above the image"`
	URLText       *string              `json:"url_text,omitempty" jsonschema:"Description of the image or of the URL"`
}

// MetricImageDeleteInput names the metric image to delete.
type MetricImageDeleteInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id"      jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID      int64                `json:"issue_iid"       jsonschema:"Internal ID of the incident,required"`
	MetricImageID int64                `json:"metric_image_id" jsonschema:"ID of the metric image to delete,required"`
}

// metricImageFields are the two optional fields the upload sends as form
// fields beside the file and the update sends as its JSON body, each only
// when the caller set it.
type metricImageFields struct {
	URL     *string `url:"url,omitempty"      json:"url,omitempty"`
	URLText *string `url:"url_text,omitempty" json:"url_text,omitempty"`
}

// metricImageOutput maps the IssuableMetricImage entity, decoded into
// client-go's MetricImage (the same six fields as the alert's MetricImage
// entity), onto the output.
func metricImageOutput(img *gl.MetricImage) MetricImageOutput {
	out := MetricImageOutput{
		ID:       img.ID,
		Filename: img.Filename,
		FilePath: img.FilePath,
		URL:      img.URL,
		URLText:  img.URLText,
	}
	if img.CreatedAt != nil {
		out.CreatedAt = img.CreatedAt.Format(time.RFC3339)
	}
	return out
}

// ListMetricImages lists the metric images of an incident, through GET
// /projects/:id/issues/:issue_iid/metric_images.
func ListMetricImages(ctx context.Context, client *gitlabclient.Client, input MetricImageListInput) (MetricImageListOutput, error) {
	const op = "issue_metric_image_list"
	if err := toolutil.RequireProjectItem(ctx, op, input.ProjectID, "issue_iid", input.IssueIID); err != nil {
		return MetricImageListOutput{}, err
	}
	path := fmt.Sprintf(metricImagesPathFormat, gl.PathEscape(string(input.ProjectID)), input.IssueIID)
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return MetricImageListOutput{}, toolutil.WrapErr(op, err)
	}
	var images []*gl.MetricImage
	if _, err = client.GL().Do(req, &images); err != nil {
		return MetricImageListOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, metricImagesNotFoundHint)
	}
	out := MetricImageListOutput{IssueIID: input.IssueIID, Images: make([]MetricImageOutput, 0, len(images))}
	for _, img := range images {
		if img != nil {
			out.Images = append(out.Images, metricImageOutput(img))
		}
	}
	return out, nil
}

// UploadMetricImage uploads a metric image to an incident, through POST
// /projects/:id/issues/:issue_iid/metric_images as a multipart form whose file
// field is the image.
func UploadMetricImage(ctx context.Context, client *gitlabclient.Client, input MetricImageUploadInput) (MetricImageOutput, error) {
	const op = "issue_metric_image_upload"
	if err := toolutil.RequireProjectItem(ctx, op, input.ProjectID, "issue_iid", input.IssueIID); err != nil {
		return MetricImageOutput{}, err
	}
	if input.Filename == "" {
		return MetricImageOutput{}, toolutil.ErrRequiredString(op, "filename")
	}
	reader, err := toolutil.ReadFileOrBase64(op, input.FilePathLocal, input.ContentBase64)
	if err != nil {
		return MetricImageOutput{}, err
	}
	path := fmt.Sprintf(metricImagesPathFormat, gl.PathEscape(string(input.ProjectID)), input.IssueIID)
	fields := &metricImageFields{URL: input.URL, URLText: input.URLText}
	req, err := client.GL().UploadRequest(http.MethodPost, path, reader, input.Filename, gl.UploadFile, fields, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return MetricImageOutput{}, toolutil.WrapErr(op, err)
	}
	img := new(gl.MetricImage)
	if _, err = client.GL().Do(req, img); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return MetricImageOutput{}, toolutil.WrapErrWithHint(op, err, metricImageUploadHint)
		}
		return MetricImageOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	return metricImageOutput(img), nil
}

// UpdateMetricImage sets the link and the caption of an incident's metric
// image, through PUT /projects/:id/issues/:issue_iid/metric_images/:metric_image_id.
// A field left out stays as it is, and GitLab answers the image unchanged
// when neither is sent.
func UpdateMetricImage(ctx context.Context, client *gitlabclient.Client, input MetricImageUpdateInput) (MetricImageOutput, error) {
	const op = "issue_metric_image_update"
	if err := requireMetricImage(ctx, op, input.ProjectID, input.IssueIID, input.MetricImageID); err != nil {
		return MetricImageOutput{}, err
	}
	path := fmt.Sprintf(metricImagePathFormat, gl.PathEscape(string(input.ProjectID)), input.IssueIID, input.MetricImageID)
	body := &metricImageFields{URL: input.URL, URLText: input.URLText}
	req, err := client.GL().NewRequest(http.MethodPut, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return MetricImageOutput{}, toolutil.WrapErr(op, err)
	}
	img := new(gl.MetricImage)
	if _, err = client.GL().Do(req, img); err != nil {
		return MetricImageOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, metricImageNotFoundHint)
	}
	return metricImageOutput(img), nil
}

// DeleteMetricImage deletes a metric image from an incident, through DELETE
// /projects/:id/issues/:issue_iid/metric_images/:metric_image_id.
func DeleteMetricImage(ctx context.Context, client *gitlabclient.Client, input MetricImageDeleteInput) error {
	const op = "issue_metric_image_delete"
	if err := requireMetricImage(ctx, op, input.ProjectID, input.IssueIID, input.MetricImageID); err != nil {
		return err
	}
	path := fmt.Sprintf(metricImagePathFormat, gl.PathEscape(string(input.ProjectID)), input.IssueIID, input.MetricImageID)
	req, err := client.GL().NewRequest(http.MethodDelete, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, metricImageNotFoundHint)
	}
	return nil
}

// requireMetricImage refuses, under op and before any request, an update or
// a delete that names no project, no incident or no metric image.
func requireMetricImage(ctx context.Context, op string, projectID toolutil.StringOrInt, issueIID, imageID int64) error {
	if err := toolutil.RequireProjectItem(ctx, op, projectID, "issue_iid", issueIID); err != nil {
		return err
	}
	if imageID <= 0 {
		return toolutil.ErrRequiredInt64(op, "metric_image_id")
	}
	return nil
}
