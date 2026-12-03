// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package commits

import (
	"context"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opWebCommitPublicKey labels the errors of [GetWebCommitPublicKey].
const opWebCommitPublicKey = "webCommitPublicKey"

// webCommitPublicKeyPath is GET /web_commits/public_key, which GitLab serves
// with or without a token.
const webCommitPublicKeyPath = "web_commits/public_key"

// WebCommitPublicKeyInput takes nothing: GET /web_commits/public_key has no
// parameters and reads the one key the instance signs with.
type WebCommitPublicKeyInput struct{}

// WebCommitPublicKeyOutput is the public key GitLab signs the commits made in
// its web interface with, which a verifier trusts to show such a commit as
// verified.
type WebCommitPublicKeyOutput struct {
	toolutil.HintableOutput
	PublicKey string `json:"public_key"`
}

// GetWebCommitPublicKey reads the public key the instance signs web commits
// with. client-go has no method for the route, so the GET is built here.
//
// GitLab reads the key from Gitaly: it answers 404 when Gitaly has no signing
// key configured, which is the default of a self-managed instance, and 503
// when Gitaly cannot be reached; each refusal carries a hint saying so.
func GetWebCommitPublicKey(ctx context.Context, client *gitlabclient.Client, _ WebCommitPublicKeyInput) (WebCommitPublicKeyOutput, error) {
	if err := ctx.Err(); err != nil {
		return WebCommitPublicKeyOutput{}, err
	}
	req, err := client.GL().NewRequest(http.MethodGet, webCommitPublicKeyPath, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return WebCommitPublicKeyOutput{}, toolutil.WrapErr(opWebCommitPublicKey, err)
	}
	var out WebCommitPublicKeyOutput
	if _, err = client.GL().Do(req, &out); err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusNotFound):
			return WebCommitPublicKeyOutput{}, toolutil.WrapErrWithHint(opWebCommitPublicKey, err,
				"this instance signs no web commits: an administrator configures a signing key for Gitaly (the signing_key setting) before GitLab can publish its public half")
		case toolutil.IsHTTPStatus(err, http.StatusServiceUnavailable):
			return WebCommitPublicKeyOutput{}, toolutil.WrapErrWithHint(opWebCommitPublicKey, err,
				"GitLab could not reach Gitaly to read the key; retry later or ask an administrator to check Gitaly")
		}
		return WebCommitPublicKeyOutput{}, toolutil.WrapErr(opWebCommitPublicKey, err)
	}
	return out, nil
}
