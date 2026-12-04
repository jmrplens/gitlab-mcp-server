// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// mergeRefPathFormat is GET /projects/:id/merge_requests/:merge_request_iid/
// merge_ref, which client-go has no method for, so the request is built here.
const mergeRefPathFormat = "projects/%s/merge_requests/%d/merge_ref"

// opMergeRef names the operation in every error the handler returns.
const opMergeRef = "mrMergeRef"

// hintMergeRefRefused is what GitLab's 400 means here: merge_requests.md lists
// a merge request with conflicts ("Merge request is not mergeable"), a ref it
// could not update, and an instance in read-only mode.
const hintMergeRefRefused = "GitLab could not merge the source into refs/merge-requests/:iid/merge: the merge request has conflicts (rebase it or resolve them, and merge_request.get shows has_conflicts), the ref could not be updated, or the instance is read-only"

// MergeRefInput names the merge request whose merge ref is brought up to date.
type MergeRefInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid" jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
}

// MergeRefOutput is the HEAD commit of refs/merge-requests/:iid/merge after
// GitLab merged the source branch into it: the state the target branch would
// have if the merge request were merged now.
type MergeRefOutput struct {
	toolutil.HintableOutput
	MergeRequestIID int64  `json:"merge_request_iid"`
	CommitID        string `json:"commit_id"`
}

// MergeRef merges a merge request's source branch into its merge ref,
// refs/merge-requests/:iid/merge of the target project, and answers the ref's
// HEAD. The target branch is not touched, so it tells whether the merge
// request merges cleanly and what the merge would produce.
func MergeRef(ctx context.Context, client *gitlabclient.Client, input MergeRefInput) (MergeRefOutput, error) {
	if err := checkMergeRequestRef(ctx, opMergeRef, input.ProjectID, input.MRIID); err != nil {
		return MergeRefOutput{}, err
	}
	path := fmt.Sprintf(mergeRefPathFormat, gl.PathEscape(string(input.ProjectID)), input.MRIID)
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return MergeRefOutput{}, toolutil.WrapErr(opMergeRef, err)
	}
	var answer struct {
		CommitID string `json:"commit_id"`
	}
	if _, err = client.GL().Do(req, &answer); err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			return MergeRefOutput{}, toolutil.WrapErrWithHint(opMergeRef, err, hintMergeRefRefused)
		case toolutil.IsHTTPStatus(err, http.StatusNotFound):
			return MergeRefOutput{}, toolutil.WrapErrWithHint(opMergeRef, err, hintVerifyMR)
		default:
			return MergeRefOutput{}, toolutil.WrapErr(opMergeRef, err)
		}
	}
	return MergeRefOutput{MergeRequestIID: input.MRIID, CommitID: answer.CommitID}, nil
}
