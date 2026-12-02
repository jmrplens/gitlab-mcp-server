// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package snippets

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two routes that read the user agent detail GitLab recorded when a
// snippet was created, the personal snippet's and the project snippet's.
// client-go models neither, so both are built here.
const (
	userAgentDetailPathFormat        = "snippets/%d/user_agent_detail"
	projectUserAgentDetailPathFormat = "projects/%s/snippets/%d/user_agent_detail"
)

// The hints a refusal of either read carries: GitLab answers both to an
// administrator only, and answers 404 for a snippet it recorded no user agent
// for as well as for one that does not exist.
const (
	userAgentDetailPermissionHint = "reading the user agent a snippet was created with requires an administrator's token"
	userAgentDetailNotFoundHint   = "verify snippet_id; GitLab also answers 404 for a snippet it recorded no user agent detail for, which it records only when it ran a spam check on the snippet's creation"
)

// UserAgentDetailInput identifies a personal snippet.
type UserAgentDetailInput struct {
	SnippetID int64 `json:"snippet_id" jsonschema:"Snippet ID,required"`
}

// ProjectUserAgentDetailInput identifies a snippet within its project.
type ProjectUserAgentDetailInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	SnippetID int64                `json:"snippet_id" jsonschema:"Snippet ID,required"`
}

// UserAgentDetailOutput is what GitLab's API::Entities::UserAgentDetail
// exposes for a snippet: the user agent and IP address it was created from,
// and whether it was submitted to Akismet as spam or ham. It answers for an
// administrator reviewing spam.
type UserAgentDetailOutput struct {
	toolutil.HintableOutput
	SnippetID        int64  `json:"snippet_id"`
	UserAgent        string `json:"user_agent"`
	IPAddress        string `json:"ip_address"`
	AkismetSubmitted bool   `json:"akismet_submitted"`
}

// userAgentDetailResponse decodes the entity both routes answer.
type userAgentDetailResponse struct {
	UserAgent        string `json:"user_agent"`
	IPAddress        string `json:"ip_address"`
	AkismetSubmitted bool   `json:"akismet_submitted"`
}

// UserAgentDetail reads the user agent detail of a personal snippet, through
// GET /snippets/:id/user_agent_detail.
func UserAgentDetail(ctx context.Context, client *gitlabclient.Client, input UserAgentDetailInput) (UserAgentDetailOutput, error) {
	if input.SnippetID == 0 {
		return UserAgentDetailOutput{}, toolutil.ErrFieldRequired("snippet_id")
	}
	const op = "snippet_user_agent_detail"
	path := fmt.Sprintf(userAgentDetailPathFormat, input.SnippetID)
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return UserAgentDetailOutput{}, toolutil.WrapErr(op, err)
	}
	return sendUserAgentDetail(client, op, req, input.SnippetID)
}

// ProjectUserAgentDetail reads the user agent detail of a project snippet,
// through GET /projects/:id/snippets/:snippet_id/user_agent_detail.
func ProjectUserAgentDetail(ctx context.Context, client *gitlabclient.Client, input ProjectUserAgentDetailInput) (UserAgentDetailOutput, error) {
	if input.ProjectID == "" {
		return UserAgentDetailOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.SnippetID == 0 {
		return UserAgentDetailOutput{}, toolutil.ErrFieldRequired("snippet_id")
	}
	const op = "project_snippet_user_agent_detail"
	path := fmt.Sprintf(projectUserAgentDetailPathFormat, gl.PathEscape(string(input.ProjectID)), input.SnippetID)
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return UserAgentDetailOutput{}, toolutil.WrapErr(op, err)
	}
	return sendUserAgentDetail(client, op, req, input.SnippetID)
}

// sendUserAgentDetail sends the request either read built, which carries the
// caller's context, and decodes the entity it answers, naming a refusal under
// op.
func sendUserAgentDetail(client *gitlabclient.Client, op string, req *retryablehttp.Request, snippetID int64) (UserAgentDetailOutput, error) {
	var detail userAgentDetailResponse
	if _, err := client.GL().Do(req, &detail); err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return UserAgentDetailOutput{}, toolutil.WrapErrWithHint(op, err, userAgentDetailPermissionHint)
		}
		return UserAgentDetailOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, userAgentDetailNotFoundHint)
	}
	return UserAgentDetailOutput{
		SnippetID:        snippetID,
		UserAgent:        detail.UserAgent,
		IPAddress:        detail.IPAddress,
		AkismetSubmitted: detail.AkismetSubmitted,
	}, nil
}
