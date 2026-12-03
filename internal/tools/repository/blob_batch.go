// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package repository

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opBlobBatch labels the errors of [BlobBatch].
const opBlobBatch = "repositoryBlobBatch"

// blobBatchPathFormat is POST /projects/:id/repository/blobs/batch, with the
// project's escaped ID or path in its segment.
const blobBatchPathFormat = "projects/%s/repository/blobs/batch"

// maxBatchBlobFiles is how many files GitLab reads in one request
// (MAX_BATCH_BLOBS_FILES in lib/api/repositories.rb).
const maxBatchBlobFiles = 20

// BlobBatchFileInput names one file to read: its path, at a ref or at the
// default branch.
type BlobBatchFileInput struct {
	Path string `json:"path"          jsonschema:"Path of the file in the repository,required"`
	Ref  string `json:"ref,omitempty" jsonschema:"Branch, tag or commit to read the file at (default: the default branch)"`
}

// BlobBatchInput defines the parameters of a batch file read,
// POST /projects/:id/repository/blobs/batch.
type BlobBatchInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Files     []BlobBatchFileInput `json:"files"      jsonschema:"The files to read, from 1 to 20,required"`
}

// BlobBatchBlobOutput is one file GitLab found, the API::Entities::BatchBlob
// entity: its content is base64-encoded and holds the first megabyte at
// most, truncated saying when it was cut, and size is the whole blob's.
type BlobBatchBlobOutput struct {
	Path      string `json:"path"`
	Ref       string `json:"ref"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated"`
	Encoding  string `json:"encoding"`
	Content   string `json:"content"`
}

// BlobBatchOutput is what a batch read found. A file the ref does not hold
// is left out of GitLab's answer, so Missing names each file asked for that
// no blob answers.
type BlobBatchOutput struct {
	toolutil.HintableOutput
	ProjectID string                `json:"project_id"`
	Blobs     []BlobBatchBlobOutput `json:"blobs"`
	Missing   []string              `json:"missing,omitempty"`
}

// blobBatchBody is the JSON body of the route.
type blobBatchBody struct {
	Files []blobBatchFile `json:"files"`
}

// blobBatchFile is one file of the body; ref is left out when the caller
// gave none, which GitLab reads as the default branch.
type blobBatchFile struct {
	Path string `json:"path"`
	Ref  string `json:"ref,omitempty"`
}

// BlobBatch reads the contents of up to 20 files in one request. GitLab
// serves the route behind the repository_blobs_batch_api feature flag, off
// by default, and rate-limits it per user and project (5 a minute by
// default). client-go has no method for it, so the POST is built here.
func BlobBatch(ctx context.Context, client *gitlabclient.Client, input BlobBatchInput) (BlobBatchOutput, error) {
	if err := ctx.Err(); err != nil {
		return BlobBatchOutput{}, err
	}
	if input.ProjectID == "" {
		return BlobBatchOutput{}, errors.New(opBlobBatch + ": project_id is required")
	}
	if len(input.Files) == 0 {
		return BlobBatchOutput{}, errors.New(opBlobBatch + ": files is required: name at least one file by its path")
	}
	if len(input.Files) > maxBatchBlobFiles {
		return BlobBatchOutput{}, fmt.Errorf("%s: GitLab reads at most %d files in one request, got %d; split them across calls", opBlobBatch, maxBatchBlobFiles, len(input.Files))
	}
	body := blobBatchBody{Files: make([]blobBatchFile, 0, len(input.Files))}
	// A path and a ref are sent as given: Grape does not strip a JSON body
	// string, so " a.txt" names another file than "a.txt", and the path
	// sent is the one missingBlobs matches the answer against. Spaces only
	// decide whether a value is blank: a blank path is refused and a blank
	// ref left out, which GitLab reads as the default branch.
	for i, f := range input.Files {
		if strings.TrimSpace(f.Path) == "" {
			return BlobBatchOutput{}, fmt.Errorf("%s: files[%d].path is required", opBlobBatch, i)
		}
		file := blobBatchFile{Path: f.Path}
		if strings.TrimSpace(f.Ref) != "" {
			file.Ref = f.Ref
		}
		body.Files = append(body.Files, file)
	}
	req, err := client.GL().NewRequest(http.MethodPost, fmt.Sprintf(blobBatchPathFormat, gl.PathEscape(string(input.ProjectID))),
		&body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return BlobBatchOutput{}, toolutil.WrapErr(opBlobBatch, err)
	}
	blobs := []BlobBatchBlobOutput{}
	if _, err = client.GL().Do(req, &blobs); err != nil {
		return BlobBatchOutput{}, blobBatchError(err)
	}
	if blobs == nil {
		blobs = []BlobBatchBlobOutput{}
	}
	return BlobBatchOutput{ProjectID: string(input.ProjectID), Blobs: blobs, Missing: missingBlobs(body.Files, blobs)}, nil
}

// missingBlobs names, in the order asked, each file no returned blob carries
// the path of. A file asked twice at two refs is matched by its path alone,
// since GitLab answers the ref as the commit it resolved to.
func missingBlobs(asked []blobBatchFile, found []BlobBatchBlobOutput) []string {
	present := make(map[string]bool, len(found))
	for _, b := range found {
		present[b.Path] = true
	}
	var missing []string
	for _, f := range asked {
		if !present[f.Path] {
			missing = append(missing, f.Path)
			present[f.Path] = true
		}
	}
	return missing
}

// blobBatchError names the way out of each refusal: the feature flag a 404
// can mean, the rate limit, and a ref GitLab refused.
func blobBatchError(err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(opBlobBatch, err,
			"verify project_id with project.get; GitLab also answers 404 while the repository_blobs_batch_api feature flag is off, which an administrator enables with admin.feature_set; repository.file_get reads one file without it")
	case toolutil.IsHTTPStatus(err, http.StatusTooManyRequests):
		return toolutil.WrapErrWithHint(opBlobBatch, err,
			"GitLab rate-limits batch reads per user and project (5 a minute by default); wait a minute or read the files one at a time with repository.file_get")
	}
	return toolutil.WrapErrWithStatusHint(opBlobBatch, err, http.StatusBadRequest,
		"each ref must be a valid branch, tag or commit, and a file with no ref needs a repository with a default branch")
}
