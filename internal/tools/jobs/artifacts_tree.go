// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package jobs

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// artifactsTreePathFormat is the route that lists the entries of a job's
// artifacts archive, GET /projects/:id/jobs/:job_id/artifacts/tree, which
// GitLab 18.8 added. GitLab reads the archive's metadata rather than the
// archive, so the listing costs the same whatever the archive weighs.
const artifactsTreePathFormat = "projects/%s/jobs/%d/artifacts/tree"

// hintArtifactsTreeNotFound is what a 404 from the listing names: GitLab
// answers 404 for a job with no artifacts left, for an archive uploaded
// without its metadata, which it cannot browse, and for a path that is no
// directory of the archive, and its message says which.
const hintArtifactsTreeNotFound = "verify job_id with job.list. The job may have no artifacts left (expire_in in .gitlab-ci.yml), " +
	"its archive may have been uploaded without the metadata GitLab browses it by, or path names no directory of the archive"

// ArtifactsTreeInput names the job whose artifacts archive is listed, the
// directory to list and whether to descend into it.
type ArtifactsTreeInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"          jsonschema:"Project ID or URL-encoded path,required"`
	JobID     int64                `json:"job_id"              jsonschema:"Job ID whose artifacts archive to list,required"`
	Path      string               `json:"path,omitempty"      jsonschema:"Directory of the archive to list, such as coverage/reports. Defaults to the root of the archive"`
	Recursive bool                 `json:"recursive,omitempty" jsonschema:"Ask GitLab for every entry under path at any depth instead of only its direct children. GitLab 19.6 still answers the direct children either way, so list a subdirectory by passing it as path"`
	toolutil.PaginationInput
}

// ArtifactEntryOutput is one entry of an artifacts archive as GitLab's
// JobArtifactEntry entity sends it. Size is present for a file alone, so it
// is a pointer: an empty file is 0 bytes, and a directory has no size.
type ArtifactEntryOutput struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Type string `json:"type"`
	Size *int64 `json:"size,omitempty"`
	Mode string `json:"mode,omitempty"`
}

// ArtifactsTreeOutput holds a page of the entries of a job's artifacts
// archive. JobID echoes the job the caller named, which the entries do not
// carry and the next step, a download of one of the files, needs.
type ArtifactsTreeOutput struct {
	toolutil.HintableOutput
	JobID      int64                     `json:"job_id"`
	Entries    []ArtifactEntryOutput     `json:"entries"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// artifactsTreeQuery is the query of the listing, which NewRequest encodes
// for a GET. recursive is sent only when the caller asks for it, since
// GitLab's default is the direct children. GitLab 19.6 answers the direct
// children with recursive=true as well: the route reads the metadata
// recursively, then lists Metadata::Entry#children, whose pattern matches one
// level below the directory. The page travels in
// [toolutil.PaginationRequestOption] rather than in an embedded
// gl.ListOptions, whose order_by and sort the route does not declare.
type artifactsTreeQuery struct {
	Path      string `url:"path,omitempty"      json:"path,omitempty"`
	Recursive *bool  `url:"recursive,omitempty" json:"recursive,omitempty"`
}

// ArtifactsTree lists the files and directories of a job's artifacts
// archive (GET /projects/:id/jobs/:job_id/artifacts/tree). client-go has no
// method for the route, so the request is built here, and the entries are
// decoded into a type naming the keys as GitLab spells them.
func ArtifactsTree(ctx context.Context, client *gitlabclient.Client, input ArtifactsTreeInput) (ArtifactsTreeOutput, error) {
	const op = "jobArtifactsTree"
	if err := ctx.Err(); err != nil {
		return ArtifactsTreeOutput{}, err
	}
	if input.ProjectID == "" {
		return ArtifactsTreeOutput{}, errors.New(op + ": project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.JobID <= 0 {
		return ArtifactsTreeOutput{}, toolutil.ErrRequiredInt64(op, "job_id")
	}

	query := artifactsTreeQuery{Path: input.Path}
	if input.Recursive {
		query.Recursive = new(true)
	}

	path := fmt.Sprintf(artifactsTreePathFormat, gl.PathEscape(string(input.ProjectID)), input.JobID)
	req, err := client.GL().NewRequest(http.MethodGet, path, &query, []gl.RequestOptionFunc{
		gl.WithContext(ctx), toolutil.PaginationRequestOption(input.PaginationInput),
	})
	if err != nil {
		return ArtifactsTreeOutput{}, toolutil.WrapErr(op, err)
	}
	var entries []ArtifactEntryOutput
	resp, err := client.GL().Do(req, &entries)
	if err != nil {
		return ArtifactsTreeOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, hintArtifactsTreeNotFound)
	}
	if entries == nil {
		entries = []ArtifactEntryOutput{}
	}
	return ArtifactsTreeOutput{JobID: input.JobID, Entries: entries, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}
