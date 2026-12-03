// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package commits

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opSequence labels the errors of [GetSequence].
const opSequence = "commitSequence"

// sequencePathFormat is GET /projects/:id/repository/commits/:sha/sequence,
// with the project's escaped ID or path and the escaped SHA in its segments.
const sequencePathFormat = "projects/%s/repository/commits/%s/sequence"

// SequenceInput defines the parameters of a commit's sequence number,
// GET /projects/:id/repository/commits/:sha/sequence.
type SequenceInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"             jsonschema:"Project ID or URL-encoded path,required"`
	SHA         string               `json:"sha"                    jsonschema:"Commit SHA, or a branch or tag name naming the commit,required"`
	FirstParent bool                 `json:"first_parent,omitempty" jsonschema:"Count along the first parent of each merge commit only (default false: every parent)"`
}

// SequenceOutput is a commit's sequence number: how many commits its history
// holds, the commit itself included, counted along its parent links.
type SequenceOutput struct {
	toolutil.HintableOutput
	ProjectID   string `json:"project_id"`
	SHA         string `json:"sha"`
	FirstParent bool   `json:"first_parent"`
	Count       int64  `json:"count"`
}

// sequenceQuery is the query of the route, which NewRequest encodes for a
// GET. first_parent is sent only when the caller asked for it, GitLab's
// default being false.
type sequenceQuery struct {
	FirstParent *bool `url:"first_parent,omitempty" json:"first_parent,omitempty"`
}

// sequenceBody is the API::Entities::CommitSequence entity, its one field.
type sequenceBody struct {
	Count int64 `json:"count"`
}

// GetSequence reads a commit's sequence number. client-go has no method for
// the route, so the GET is built here.
func GetSequence(ctx context.Context, client *gitlabclient.Client, input SequenceInput) (SequenceOutput, error) {
	if err := ctx.Err(); err != nil {
		return SequenceOutput{}, err
	}
	if input.ProjectID == "" {
		return SequenceOutput{}, errors.New(opSequence + ": project_id is required")
	}
	if input.SHA == "" {
		return SequenceOutput{}, errors.New(opSequence + ": sha is required")
	}
	query := sequenceQuery{}
	if input.FirstParent {
		query.FirstParent = new(true)
	}
	path := fmt.Sprintf(sequencePathFormat, gl.PathEscape(string(input.ProjectID)), gl.PathEscape(input.SHA))
	req, err := client.GL().NewRequest(http.MethodGet, path, &query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return SequenceOutput{}, toolutil.WrapErr(opSequence, err)
	}
	var body sequenceBody
	if _, err = client.GL().Do(req, &body); err != nil {
		return SequenceOutput{}, toolutil.WrapErrWithStatusHint(opSequence, err, http.StatusNotFound,
			"verify sha with "+actionCommitList+" or "+actionCommitGet+"; GitLab answers 404 for a commit the repository does not hold")
	}
	return SequenceOutput{
		ProjectID:   string(input.ProjectID),
		SHA:         input.SHA,
		FirstParent: input.FirstParent,
		Count:       body.Count,
	}, nil
}
