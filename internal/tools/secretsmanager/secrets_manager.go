// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package secretsmanager

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FeatureFlag gates the Secrets Manager API; while it is off GitLab answers
// 404 for every project.
const FeatureFlag = "secrets_manager_api_access"

// The route, the operation its errors are wrapped with and the hint a
// refusal carries.
const (
	//nolint:gosec // A route GitLab mounts; no secret material.
	projectAccessTokenPath = "projects/%s/secrets_manager/access_token"
	opProjectAccessToken   = "secrets_manager_token_create"
	hintProjectAccessToken = "the Secrets Manager is a beta served behind the " + FeatureFlag + " feature flag on Premium and Ultimate, " +
		"for a project whose secrets manager is provisioned (OpenBao); a 404 means one of those is missing or the project is not visible to the caller"
)

// ProjectAccessTokenInput names the project whose Secrets Manager token is
// created.
type ProjectAccessTokenInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// AccessTokenOutput is a Secrets Manager access token, as GitLab's
// API::Entities::SecretsManagement::AccessToken shapes it for an
// external-secrets.io Vault provider: where the secrets are, and the JWT that
// opens them until ExpiresAt.
type AccessTokenOutput struct {
	toolutil.HintableOutput
	ExpiresAt   string `json:"expires_at,omitempty"`
	Server      string `json:"server"`
	Namespace   string `json:"namespace"`
	Path        string `json:"path"`
	Version     string `json:"version,omitempty"`
	SecretsPath string `json:"secrets_path,omitempty"`
	AuthPath    string `json:"auth_path"`
	AuthRole    string `json:"auth_role"`
	Token       string `json:"token"`
}

// accessTokenAPI decodes the entity.
type accessTokenAPI struct {
	ExpiresAt string `json:"expires_at"`
	Provider  struct {
		Vault struct {
			Server      string `json:"server"`
			Namespace   string `json:"namespace"`
			Path        string `json:"path"`
			Version     string `json:"version"`
			SecretsPath string `json:"secrets_path"`
			Auth        struct {
				JWT struct {
					Path  string `json:"path"`
					Role  string `json:"role"`
					Token string `json:"token"`
				} `json:"jwt"`
			} `json:"auth"`
		} `json:"vault"`
	} `json:"provider"`
}

// CreateProjectAccessToken creates a short-lived access token for a
// project's Secrets Manager, through POST
// /projects/:id/secrets_manager/access_token.
func CreateProjectAccessToken(ctx context.Context, client *gitlabclient.Client, input ProjectAccessTokenInput) (AccessTokenOutput, error) {
	if err := ctx.Err(); err != nil {
		return AccessTokenOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return AccessTokenOutput{}, toolutil.ErrRequiredString(opProjectAccessToken, "project_id")
	}
	req, err := client.GL().NewRequest(http.MethodPost, fmt.Sprintf(projectAccessTokenPath, gl.PathEscape(string(input.ProjectID))), nil,
		[]gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return AccessTokenOutput{}, toolutil.WrapErr(opProjectAccessToken, err)
	}
	var answer accessTokenAPI
	if _, err = client.GL().Do(req, &answer); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return AccessTokenOutput{}, toolutil.WrapErrWithHint(opProjectAccessToken, err, hintProjectAccessToken)
		}
		return AccessTokenOutput{}, toolutil.WrapErrWithMessage(opProjectAccessToken, err)
	}
	vault := answer.Provider.Vault
	return AccessTokenOutput{
		ExpiresAt: answer.ExpiresAt, Server: vault.Server, Namespace: vault.Namespace, Path: vault.Path, Version: vault.Version,
		SecretsPath: vault.SecretsPath, AuthPath: vault.Auth.JWT.Path, AuthRole: vault.Auth.JWT.Role, Token: vault.Auth.JWT.Token,
	}, nil
}
