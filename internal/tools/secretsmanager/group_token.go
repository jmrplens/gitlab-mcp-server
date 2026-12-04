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

// The group twin's route, the operation its errors are wrapped with and the
// hint a refusal carries, worded as the project action's.
const (
	//nolint:gosec // A route GitLab mounts; no secret material.
	groupAccessTokenPath = "groups/%s/secrets_manager/access_token"
	opGroupToken         = "group_secrets_manager_token_create"
	hintGroupToken       = "the Secrets Manager is a beta served behind the " + FeatureFlag + " feature flag on Premium and Ultimate, " +
		"for a group whose secrets manager is provisioned (OpenBao); a 404 means one of those is missing or the group is not visible to the caller"
)

// GroupTokenInput names the group whose Secrets Manager token is created.
type GroupTokenInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
}

// CreateGroupToken creates a short-lived access token for a group's Secrets
// Manager, through POST /groups/:id/secrets_manager/access_token, and
// publishes it in the shape of the project action's AccessTokenOutput.
func CreateGroupToken(ctx context.Context, client *gitlabclient.Client, input GroupTokenInput) (AccessTokenOutput, error) {
	if err := ctx.Err(); err != nil {
		return AccessTokenOutput{}, err
	}
	if strings.TrimSpace(string(input.GroupID)) == "" {
		return AccessTokenOutput{}, toolutil.ErrRequiredString(opGroupToken, "group_id")
	}
	req, err := client.GL().NewRequest(http.MethodPost, fmt.Sprintf(groupAccessTokenPath, gl.PathEscape(string(input.GroupID))), nil,
		[]gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return AccessTokenOutput{}, toolutil.WrapErr(opGroupToken, err)
	}
	var answer accessTokenAPI
	if _, err = client.GL().Do(req, &answer); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return AccessTokenOutput{}, toolutil.WrapErrWithHint(opGroupToken, err, hintGroupToken)
		}
		return AccessTokenOutput{}, toolutil.WrapErrWithMessage(opGroupToken, err)
	}
	vault := answer.Provider.Vault
	return AccessTokenOutput{
		ExpiresAt: answer.ExpiresAt, Server: vault.Server, Namespace: vault.Namespace, Path: vault.Path, Version: vault.Version,
		SecretsPath: vault.SecretsPath, AuthPath: vault.Auth.JWT.Path, AuthRole: vault.Auth.JWT.Role, Token: vault.Auth.JWT.Token,
	}, nil
}
