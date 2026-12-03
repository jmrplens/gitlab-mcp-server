// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package files

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opBlameMetadata labels the errors of [GetBlameMetaData].
const opBlameMetadata = "fileGetBlameMetaData"

// blameMetadataPathFormat is HEAD /projects/:id/repository/files/:file_path/blame,
// with the project's escaped ID or path and the file path escaped as one
// segment, the way client-go addresses the blame GET of the same route.
const blameMetadataPathFormat = "projects/%s/repository/files/%s/blame"

// BlameMetaDataInput defines the parameters of a file's blame metadata,
// HEAD /projects/:id/repository/files/:file_path/blame.
type BlameMetaDataInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	FilePath  string               `json:"file_path"  jsonschema:"Full path of the file in the repository, as written (e.g. src/main.go),required"`
	Ref       string               `json:"ref"        jsonschema:"Branch, tag, or commit SHA to read the file at,required"`
}

// blameMetadataQuery is the query of the route, which NewRequest encodes for
// a HEAD as it does for a GET.
type blameMetadataQuery struct {
	Ref string `url:"ref" json:"ref"`
}

// GetBlameMetaData reads the metadata the blame of a file is computed over,
// without the blame itself: GitLab answers the HEAD of the blame route with
// the X-Gitlab-* headers of the file at the ref (name, path, size, blob,
// commit and last commit IDs, content SHA-256, execute bit), the headers its
// GET carries before the blame ranges. client-go has no method for the HEAD,
// so the request is built here and its headers read the way client-go reads
// those of a file's metadata.
func GetBlameMetaData(ctx context.Context, client *gitlabclient.Client, input BlameMetaDataInput) (MetaDataOutput, error) {
	if err := ctx.Err(); err != nil {
		return MetaDataOutput{}, err
	}
	if input.ProjectID == "" {
		return MetaDataOutput{}, toolutil.WrapErrWithMessage(opBlameMetadata, toolutil.ErrFieldRequired("project_id"))
	}
	filePath := toolutil.PlainPath(input.FilePath)
	if filePath == "" {
		return MetaDataOutput{}, toolutil.WrapErrWithMessage(opBlameMetadata, toolutil.ErrFieldRequired("file_path"))
	}
	if input.Ref == "" {
		return MetaDataOutput{}, toolutil.WrapErrWithMessage(opBlameMetadata, toolutil.ErrFieldRequired("ref"))
	}
	path := fmt.Sprintf(blameMetadataPathFormat, gl.PathEscape(string(input.ProjectID)), gl.PathEscape(filePath))
	req, err := client.GL().NewRequest(http.MethodHead, path, &blameMetadataQuery{Ref: input.Ref}, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return MetaDataOutput{}, toolutil.WrapErr(opBlameMetadata, err)
	}
	resp, err := client.GL().Do(req, nil)
	if err != nil {
		return MetaDataOutput{}, toolutil.WrapErrWithStatusHint(opBlameMetadata, err, http.StatusNotFound, hintVerifyFilePathRef)
	}
	return blameMetadataFromHeaders(resp.Header)
}

// blameMetadataFromHeaders reads the X-Gitlab-* headers GitLab sets from the
// file's blob data (lib/api/files.rb, blob_data), the ones client-go's
// GetFileMetaData reads from the HEAD of the file itself.
func blameMetadataFromHeaders(h http.Header) (MetaDataOutput, error) {
	out := MetaDataOutput{
		BlobID:          h.Get("X-Gitlab-Blob-Id"),
		CommitID:        h.Get("X-Gitlab-Commit-Id"),
		Encoding:        h.Get("X-Gitlab-Encoding"),
		FileName:        h.Get("X-Gitlab-File-Name"),
		FilePath:        h.Get("X-Gitlab-File-Path"),
		ExecuteFilemode: h.Get("X-Gitlab-Execute-Filemode") == "true",
		Ref:             h.Get("X-Gitlab-Ref"),
		SHA256:          h.Get("X-Gitlab-Content-Sha256"),
		LastCommitID:    h.Get("X-Gitlab-Last-Commit-Id"),
	}
	if size := h.Get("X-Gitlab-Size"); size != "" {
		n, err := strconv.ParseInt(size, 10, 64)
		if err != nil {
			return MetaDataOutput{}, toolutil.WrapErr(opBlameMetadata, fmt.Errorf("X-Gitlab-Size %q is not a size: %w", size, err))
		}
		out.Size = n
	}
	return out, nil
}
