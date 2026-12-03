// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package releases

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opAssetDownload labels the errors of [DownloadAsset].
const opAssetDownload = "releaseAssetDownload"

// errAssetTooLarge is the way out for an asset this action will not carry,
// whichever ceiling stopped it: the shared download ceiling, or the
// client-wide response ceiling.
const errAssetTooLarge = "the asset is too large to return in one MCP response; download it from GitLab directly (GET /projects/:id/releases/:tag_name/downloads/:direct_asset_path, following the redirect)"

// AssetDownloadInput defines the parameters of a release asset download,
// GET /projects/:id/releases/:tag_name/downloads/*direct_asset_path.
type AssetDownloadInput struct {
	ProjectID       toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	TagName         string               `json:"tag_name"          jsonschema:"Tag name of the release the asset belongs to,required"`
	DirectAssetPath string               `json:"direct_asset_path" jsonschema:"Direct asset path of the release link, the part of its direct_asset_url after /downloads (e.g. /binaries/app.zip). The leading slash is optional,required"`
}

// AssetDownloadOutput is a downloaded release asset: what it was asked by,
// the media type the answer declared, and its bytes base64-encoded.
type AssetDownloadOutput struct {
	toolutil.HintableOutput
	ProjectID       string `json:"project_id"`
	TagName         string `json:"tag_name"`
	DirectAssetPath string `json:"direct_asset_path"`
	ContentType     string `json:"content_type,omitempty"`
	ContentBase64   string `json:"content_base64"`
	SizeBytes       int    `json:"size_bytes"`
}

// DownloadAsset downloads the file a release link points at, addressed by
// the link's direct asset path.
//
// GitLab answers the route with a redirect to the link's URL, which the HTTP
// client follows: a link to another host is fetched without the token, since
// the client drops the credential headers once a hop leaves the configured
// instance. The body is read under the shared download ceiling
// ([toolutil.MaxDownloadBytes]), set as a response limit on this request, so
// an asset over it stops the read there and is answered with the way to fetch
// it directly rather than truncated.
//
// client-go has no method for the route, so the GET is sent through
// NewRequest. Each segment of the asset path is escaped on its own, so the
// path keeps its slashes and a segment cannot carry another one; a "." or
// ".." segment is refused before any request, naming the parameter.
func DownloadAsset(ctx context.Context, client *gitlabclient.Client, input AssetDownloadInput) (AssetDownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return AssetDownloadOutput{}, err
	}
	if input.ProjectID == "" {
		return AssetDownloadOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.TagName == "" {
		return AssetDownloadOutput{}, toolutil.ErrFieldRequired(paramTagName)
	}
	assetPath := strings.TrimLeft(input.DirectAssetPath, "/")
	if assetPath == "" {
		return AssetDownloadOutput{}, toolutil.ErrFieldRequired("direct_asset_path")
	}
	if err := toolutil.RejectTraversalArg(opAssetDownload, "direct_asset_path", assetPath); err != nil {
		return AssetDownloadOutput{}, err
	}
	path := fmt.Sprintf("projects/%s/releases/%s/downloads/%s",
		gl.PathEscape(string(input.ProjectID)), gl.PathEscape(input.TagName), escapeAssetPath(assetPath))
	data, contentType, err := rawAssetDownload(gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes), client, path)
	if err != nil {
		return AssetDownloadOutput{}, assetDownloadError(err)
	}
	return AssetDownloadOutput{
		ProjectID:       string(input.ProjectID),
		TagName:         input.TagName,
		DirectAssetPath: "/" + assetPath,
		ContentType:     contentType,
		ContentBase64:   base64.StdEncoding.EncodeToString(data),
		SizeBytes:       len(data),
	}, nil
}

// escapeAssetPath escapes every "/"-separated segment of an asset path on
// its own and joins them back, so GitLab's wildcard reads the path the caller
// passed: a "?" or a "#" in a file name stays part of the name instead of
// starting a query or a fragment, and a "%" opens no escape of its own.
func escapeAssetPath(assetPath string) string {
	segments := strings.Split(assetPath, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/")
}

// rawAssetDownload sends the GET of path and returns the body, read whole as
// client-go reads any body it is handed a writer for, with the media type the
// final answer declared. The response limit ctx carries stops a body over it
// during that read, which client-go returns as the error, so what comes back
// is never more than the limit. It takes the path rather than the
// identifiers, as the raw helpers of the other packages do, so the one way
// NewRequest refuses a GET, a path url.PathUnescape cannot read, can be
// driven by a test: [DownloadAsset] escapes every value, so no real input
// reaches it.
func rawAssetDownload(ctx context.Context, client *gitlabclient.Client, path string) (data []byte, contentType string, err error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, "", err
	}
	var body bytes.Buffer
	resp, err := client.GL().Do(req, &body)
	if err != nil {
		return nil, "", err
	}
	return body.Bytes(), resp.Header.Get("Content-Type"), nil
}

// assetDownloadError names the way out of each refusal: a body over a
// response ceiling with the route to fetch it from directly, and a 404 with
// the two identifiers it can be about. GitLab answers 404 both for a tag with
// no release and for a release with no link at that direct asset path.
func assetDownloadError(err error) error {
	if toolutil.IsDownloadTooLarge(err) {
		return toolutil.WrapErrWithHint(opAssetDownload, err, errAssetTooLarge)
	}
	return toolutil.WrapErrWithStatusHint(opAssetDownload, err, http.StatusNotFound,
		"verify tag_name with release.list and direct_asset_path with release.link_list: it is the part of a link's direct_asset_url after /downloads, not the link's name or url")
}
