// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package releases

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opEvidenceCreate labels the errors of [CreateEvidence].
const opEvidenceCreate = "releaseEvidenceCreate"

// EvidenceCreateInput defines the parameters of a release evidence
// collection, POST /projects/:id/releases/:tag_name/evidence.
type EvidenceCreateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	TagName   string               `json:"tag_name"   jsonschema:"Tag name of the release to collect evidence for,required"`
}

// CreateEvidence asks GitLab to collect a new evidence for an existing
// release.
//
// GitLab queues the collection (Releases::CreateEvidenceWorker) and answers
// 202 with the status code as its whole body, not the release its route
// annotation names, so the action answers with a confirmation and the
// evidence appears among the release's evidences once the worker has run.
// client-go has no method for the route, so the POST is sent through
// NewRequest and its body is not read.
func CreateEvidence(ctx context.Context, client *gitlabclient.Client, input EvidenceCreateInput) (toolutil.VoidOutput, error) {
	if err := ctx.Err(); err != nil {
		return toolutil.VoidOutput{}, err
	}
	if input.ProjectID == "" {
		return toolutil.VoidOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.TagName == "" {
		return toolutil.VoidOutput{}, toolutil.ErrFieldRequired(paramTagName)
	}
	path := fmt.Sprintf("projects/%s/releases/%s/evidence", gl.PathEscape(string(input.ProjectID)), gl.PathEscape(input.TagName))
	if err := rawEvidenceCreate(ctx, client, path); err != nil {
		return toolutil.VoidOutput{}, evidenceCreateError(err)
	}
	return toolutil.VoidOutput{
		Status: "success",
		Message: fmt.Sprintf("Evidence collection queued for release %s of project %s. GitLab collects it in the background; "+
			"it appears among the release's evidences once it finishes.", input.TagName, input.ProjectID),
	}, nil
}

// rawEvidenceCreate sends the POST of path. It takes the path rather than the
// identifiers, as the raw helpers of the other packages do, so the one way
// NewRequest refuses a request, a path url.PathUnescape cannot read, can be
// driven by a test: [CreateEvidence] escapes every value, so no real input
// reaches it.
func rawEvidenceCreate(ctx context.Context, client *gitlabclient.Client, path string) error {
	req, err := client.GL().NewRequest(http.MethodPost, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return err
	}
	_, err = client.GL().Do(req, nil)
	return err
}

// evidenceCreateError names the way out of each refusal. The role hint
// follows a permission refusal rather than a status, since GitLab answers a
// missing permission with 401 at some routes. A 404 is a tag with no release,
// a project the caller cannot see, or an instance without the route: GitLab
// mounts it only in its Enterprise Edition.
func evidenceCreateError(err error) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(opEvidenceCreate, err,
			"collecting release evidence needs the right to create releases, the Developer role or higher")
	}
	return toolutil.WrapErrWithStatusHint(opEvidenceCreate, err, http.StatusNotFound,
		"verify tag_name with release.list; the route exists only on GitLab Premium and Ultimate")
}
