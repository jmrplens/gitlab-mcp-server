// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opReRequestReview is the operation the re-request handler names in its
// errors.
const opReRequestReview = "mrReRequestReview"

// hintReRequestRefused is what a refusal of the re-request is told: GitLab's
// RequestReviewService runs only for a caller who may update the merge
// request, which the Developer role is the first to grant.
const hintReRequestRefused = "re-requesting a review takes permission to update the merge request, which the Developer role is the first to grant; " + hintVerifyMR

// hintNotAReviewer is what GitLab's "Reviewer not found" is told: the user
// must already be one of the merge request's reviewers.
const hintNotAReviewer = "user_id is not a reviewer of this merge request; list its reviewers with merge_request.reviewers, or add the user first with merge_request.update and reviewer_ids"

// hintNoSuchUser is what GitLab's refusal of a user_id that names nobody is
// told.
const hintNoSuchUser = "no user has this user_id; find the reviewer's ID with merge_request.reviewers"

// hintMayHaveRun is what a gateway's failure of the re-request is told. A
// gateway can fail after GitLab ran the mutation, and running it again
// notifies the reviewer and records a system note again, so the caller is
// sent to read the reviewer's state rather than to repeat the call.
const hintMayHaveRun = "do not send the re-request again yet, since GitLab may have made it before the gateway failed; " +
	"list the reviewers with merge_request.reviewers, and send it again only if the user's state is not unreviewed"

// ReRequestReviewInput defines parameters for asking a reviewer of a merge
// request to review it again.
type ReRequestReviewInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid" jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	UserID    int64                `json:"user_id"           jsonschema:"ID of the user to ask for a new review, who must already be a reviewer of the merge request,required"`
}

// ReRequestReview asks a user who is already a reviewer of a merge request to
// review it again, the "Re-request review" of the reviewers list. GitLab sets
// the reviewer's state back to unreviewed, removes the approval the user gave
// unless the merge request is merged, notifies the user, adds a review to-do
// unless one is pending already, and records a system note. Every call does
// that again.
//
// client-go's MergeRequests.ReRequestMergeRequestReview sends GitLab's
// mergeRequestReviewerRereview mutation, which takes the project's full path,
// so a numeric project_id is read into its path first.
func ReRequestReview(ctx context.Context, client *gitlabclient.Client, input ReRequestReviewInput) error {
	if err := toolutil.RequireProjectItem(ctx, opReRequestReview, input.ProjectID, "merge_request_iid", input.MRIID); err != nil {
		return err
	}
	if input.UserID <= 0 {
		return toolutil.ErrRequiredInt64(opReRequestReview, "user_id")
	}
	path, err := reviewProjectPath(ctx, client, input.ProjectID)
	if err != nil {
		return err
	}
	if _, err = client.GL().MergeRequests.ReRequestMergeRequestReview(path, input.MRIID, input.UserID, gl.WithContext(ctx)); err != nil {
		return reRequestError(err)
	}
	return nil
}

// reRequestError words what GitLab answered a re-request it refused.
// client-go returns both a refusal among GraphQL's top-level errors and an
// error the payload carries as a plain error holding GitLab's message, so the
// cause is told by that message, and by the status of a request a gateway
// failed. A 401 or a 403 of the GraphQL endpoint refuses the token and never
// the role ([toolutil.IsPermissionRefusal]), so it gets no role hint.
func reRequestError(err error) error {
	switch {
	case toolutil.ContainsAny(err, "Reviewer not found"):
		return toolutil.WrapErrWithHint(opReRequestReview, err, hintNotAReviewer)
	case toolutil.ContainsAny(err, "No object found for `userId"):
		return toolutil.WrapErrWithHint(opReRequestReview, err, hintNoSuchUser)
	case toolutil.ContainsAny(err, "Invalid permissions", "don't have permission"):
		return toolutil.WrapErrWithHint(opReRequestReview, err, hintReRequestRefused)
	case toolutil.IsHTTPStatus(err, http.StatusBadGateway), toolutil.IsHTTPStatus(err, http.StatusServiceUnavailable),
		toolutil.IsHTTPStatus(err, http.StatusGatewayTimeout):
		return toolutil.WrapErrWithHint(opReRequestReview, err, hintMayHaveRun)
	default:
		return toolutil.WrapErrWithMessage(opReRequestReview, err)
	}
}

// reviewProjectPath answers the full path the mutation takes for project_id:
// the path itself, URL-encoded or not, or for a numeric ID the path GitLab
// answers the project with.
func reviewProjectPath(ctx context.Context, client *gitlabclient.Client, projectID toolutil.StringOrInt) (string, error) {
	id, err := projectID.Int64()
	if err != nil {
		path, unescapeErr := url.PathUnescape(string(projectID))
		if unescapeErr != nil {
			return "", fmt.Errorf("%s: project_id %q is neither an ID nor a path: %w", opReRequestReview, projectID, unescapeErr)
		}
		return path, nil
	}
	if id <= 0 {
		return "", fmt.Errorf("%s: project_id is required", opReRequestReview)
	}
	//gitlab:request optional: a numeric project_id is read into its path only when the caller names the project by its ID, since the mutation takes the full path
	project, _, err := client.GL().Projects.GetProject(string(projectID), nil, gl.WithContext(ctx))
	if err != nil {
		return "", toolutil.WrapErrWithStatusHint(opReRequestReview, err, http.StatusNotFound,
			"no project with this ID is visible to the token; check project_id, or pass the project's full path")
	}
	return project.PathWithNamespace, nil
}

// ReRequestReviewOutput re-requests the review and returns a success message
// naming the reviewer and the merge request, since client-go answers the
// mutation with nothing but its response.
func ReRequestReviewOutput(ctx context.Context, client *gitlabclient.Client, input ReRequestReviewInput) (toolutil.VoidOutput, error) {
	if err := ReRequestReview(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{
		Status:  "success",
		Message: fmt.Sprintf("Review re-requested from user %d on merge request !%d in project %s", input.UserID, input.MRIID, input.ProjectID),
	}, nil
}
