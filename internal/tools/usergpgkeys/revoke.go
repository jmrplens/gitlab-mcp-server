// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package usergpgkeys

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two revoke routes (lib/api/users.rb). A revoke is not a delete: GitLab
// first marks every commit signature the key or one of its subkeys verified
// as made by an unknown key, and only then destroys the key, so the commits
// it signed stop showing as verified. client-go has a method for neither
// route, so each handler builds its POST through NewRequest with the
// caller's context.
const (
	revokePathFormat        = "user/gpg_keys/%d/revoke"
	revokeForUserPathFormat = "users/%d/gpg_keys/%d/revoke"
)

// The operation names the revoke handlers wrap their errors with.
const (
	opRevokeGPGKey        = "revoke_gpg_key"
	opRevokeGPGKeyForUser = "revoke_gpg_key_for_user"
)

// RevokeInput names one of the caller's GPG keys to revoke.
type RevokeInput struct {
	KeyID int64 `json:"key_id" jsonschema:"The ID of the GPG key to revoke,required"`
}

// RevokeForUserInput names a user's GPG key for an administrator to revoke.
type RevokeForUserInput struct {
	UserID int64 `json:"user_id" jsonschema:"The ID of the user who owns the key,required"`
	KeyID  int64 `json:"key_id"  jsonschema:"The ID of the GPG key to revoke,required"`
}

// RevokeOutput is the result of a revoke, which GitLab answers with 202 and
// no body: the key named and, for an administrator's revoke, its owner.
type RevokeOutput struct {
	toolutil.HintableOutput
	KeyID   int64 `json:"key_id"`
	UserID  int64 `json:"user_id,omitempty"`
	Revoked bool  `json:"revoked"`
}

// Revoke revokes one of the authenticated user's GPG keys (POST
// /user/gpg_keys/:key_id/revoke).
func Revoke(ctx context.Context, client *gitlabclient.Client, input RevokeInput) (RevokeOutput, error) {
	if err := ctx.Err(); err != nil {
		return RevokeOutput{}, err
	}
	if input.KeyID <= 0 {
		return RevokeOutput{}, toolutil.ErrRequiredInt64(opRevokeGPGKey, "key_id")
	}
	req, err := client.GL().NewRequest(http.MethodPost, fmt.Sprintf(revokePathFormat, input.KeyID), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return RevokeOutput{}, toolutil.WrapErrWithMessage(opRevokeGPGKey, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return RevokeOutput{}, toolutil.WrapErrWithStatusHint(opRevokeGPGKey, err, http.StatusNotFound,
			"verify key_id with user.gpg_keys; a key that was already revoked or deleted is gone")
	}
	return RevokeOutput{KeyID: input.KeyID, Revoked: true}, nil
}

// RevokeForUser revokes a user's GPG key as an administrator (POST
// /users/:id/gpg_keys/:key_id/revoke).
func RevokeForUser(ctx context.Context, client *gitlabclient.Client, input RevokeForUserInput) (RevokeOutput, error) {
	if err := ctx.Err(); err != nil {
		return RevokeOutput{}, err
	}
	if input.UserID <= 0 {
		return RevokeOutput{}, toolutil.ErrRequiredInt64(opRevokeGPGKeyForUser, "user_id")
	}
	if input.KeyID <= 0 {
		return RevokeOutput{}, toolutil.ErrRequiredInt64(opRevokeGPGKeyForUser, "key_id")
	}
	path := fmt.Sprintf(revokeForUserPathFormat, input.UserID, input.KeyID)
	req, err := client.GL().NewRequest(http.MethodPost, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return RevokeOutput{}, toolutil.WrapErrWithMessage(opRevokeGPGKeyForUser, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return RevokeOutput{}, toolutil.WrapErrWithHint(opRevokeGPGKeyForUser, err,
				"revoking another user's GPG key requires an administrator token")
		}
		return RevokeOutput{}, toolutil.WrapErrWithStatusHint(opRevokeGPGKeyForUser, err, http.StatusNotFound,
			"verify user_id and key_id with user.gpg_keys_for_user; a key that was already revoked or deleted is gone")
	}
	return RevokeOutput{KeyID: input.KeyID, UserID: input.UserID, Revoked: true}, nil
}

// FormatRevokeMarkdownString renders a GPG key revoke confirmation.
func FormatRevokeMarkdownString(o RevokeOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "GPG Key Revoked")
	card.Int("Key ID", o.KeyID)
	if o.UserID != 0 {
		card.Int("User ID", o.UserID)
	}
	card.Bool("Revoked", o.Revoked)
	card.Note("The commits this key signed no longer show as verified.")
	if o.UserID != 0 {
		card.End(toolutil.HintAction(actionUserGPGKeysForUser, "list the user's remaining GPG keys"))
	} else {
		card.End(toolutil.HintAction(actionUserGPGKeys, "list your remaining GPG keys"))
	}
	return b.String()
}
