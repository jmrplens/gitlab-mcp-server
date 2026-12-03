// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package issues

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// userAgentDetailPathFormat is the route that reads the user agent detail
// GitLab recorded when an issue was created, with the project's escaped ID or
// path and the issue's IID in its segments. client-go does not model it, so
// the request is built here.
const userAgentDetailPathFormat = "projects/%s/issues/%d/user_agent_detail"

// The hints a refusal of the read carries: GitLab answers it to an
// administrator only, and answers 404 for an issue it recorded no user agent
// for as well as for one that does not exist.
const (
	userAgentDetailPermissionHint = "reading the user agent an issue was created with requires an administrator's token"
	userAgentDetailNotFoundHint   = "verify issue_iid with issue.get; GitLab also answers 404 for an issue it recorded no user agent detail for, which it records only when it ran a spam check on the issue's creation"
)

// UserAgentDetailInput identifies the issue whose user agent detail is read.
type UserAgentDetailInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Issue internal ID,required"`
}

// UserAgentDetailOutput is what GitLab's API::Entities::UserAgentDetail
// exposes for an issue: the user agent and IP address it was created from,
// and whether it was submitted to Akismet as spam or ham. It answers an
// administrator reviewing spam.
type UserAgentDetailOutput struct {
	toolutil.HintableOutput
	IssueIID         int64  `json:"issue_iid"`
	UserAgent        string `json:"user_agent"`
	IPAddress        string `json:"ip_address"`
	AkismetSubmitted bool   `json:"akismet_submitted"`
}

// userAgentDetailResponse decodes the entity the route answers.
type userAgentDetailResponse struct {
	UserAgent        string `json:"user_agent"`
	IPAddress        string `json:"ip_address"`
	AkismetSubmitted bool   `json:"akismet_submitted"`
}

// UserAgentDetail reads the user agent detail of an issue, through GET
// /projects/:id/issues/:issue_iid/user_agent_detail.
func UserAgentDetail(ctx context.Context, client *gitlabclient.Client, input UserAgentDetailInput) (UserAgentDetailOutput, error) {
	const op = "issue_user_agent_detail"
	if err := toolutil.RequireProjectItem(ctx, op, input.ProjectID, "issue_iid", input.IssueIID); err != nil {
		return UserAgentDetailOutput{}, err
	}
	path := fmt.Sprintf(userAgentDetailPathFormat, gl.PathEscape(string(input.ProjectID)), input.IssueIID)
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return UserAgentDetailOutput{}, toolutil.WrapErr(op, err)
	}
	var detail userAgentDetailResponse
	if _, err = client.GL().Do(req, &detail); err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return UserAgentDetailOutput{}, toolutil.WrapErrWithHint(op, err, userAgentDetailPermissionHint)
		}
		return UserAgentDetailOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, userAgentDetailNotFoundHint)
	}
	return UserAgentDetailOutput{
		IssueIID:         input.IssueIID,
		UserAgent:        detail.UserAgent,
		IPAddress:        detail.IPAddress,
		AkismetSubmitted: detail.AkismetSubmitted,
	}, nil
}
