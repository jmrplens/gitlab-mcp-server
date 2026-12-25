// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupcredentials

import (
	"context"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The hints a refusal carries. GitLab serves the group credential inventory,
// every route under /groups/:id/manage, on GitLab.com only
// (ee/lib/api/manage/groups.rb), and the catalog withholds these actions from
// a self-managed instance, so a 404 a session sees comes from GitLab.com and
// means the group, token or key is not there. The license and the role are
// added by wrapInventoryErr only where GitLab's answer leaves a missing
// permission open, as for the resource token actions, and the revocation of
// a token names first, through wrapTokenErr, the token GitLab refuses to
// touch even for the group's owner.
const (
	groupCredentialInventoryHint = "verify group_id with group.get; GitLab serves the group credential inventory (/groups/:id/manage) on GitLab.com only; it lists the credentials of the group's enterprise users and service accounts"
	groupCredentialTokenHint     = "verify token_id with group.credential_list_pats; GitLab serves the group credential inventory on GitLab.com only"
	//nolint:gosec // Error hint text only; no secret material.
	groupCredentialSSHKeyHint = "verify key_id with group.credential_list_ssh_keys; GitLab serves the group credential inventory on GitLab.com only"
)

// ListPATsInput holds parameters for listing group personal access tokens.
type ListPATsInput struct {
	GroupID        toolutil.StringOrInt `json:"group_id"                  jsonschema:"Group ID or URL-encoded path,required"`
	Search         string               `json:"search,omitempty"          jsonschema:"Filter tokens by name"`
	State          string               `json:"state,omitempty"           jsonschema:"Filter by token state: all, active or inactive. Omitted, GitLab lists every state"`
	Revoked        *bool                `json:"revoked,omitempty"         jsonschema:"Filter by revoked status"`
	CreatedAfter   string               `json:"created_after,omitempty"   jsonschema:"Return tokens created at or after this ISO 8601 time, such as 2026-01-01T08:30:00Z. A plain date is read as midnight UTC"`
	CreatedBefore  string               `json:"created_before,omitempty"  jsonschema:"Return tokens created at or before this ISO 8601 time, such as 2026-02-01T18:00:00Z. A plain date is read as midnight UTC"`
	LastUsedAfter  string               `json:"last_used_after,omitempty" jsonschema:"Return tokens last used at or after this ISO 8601 time, such as 2026-01-01T08:30:00Z. A plain date is read as midnight UTC"`
	LastUsedBefore string               `json:"last_used_before,omitempty" jsonschema:"Return tokens last used at or before this ISO 8601 time, such as 2026-02-01T18:00:00Z. A plain date is read as midnight UTC"`
	ExpiresAfter   string               `json:"expires_after,omitempty"   jsonschema:"Return tokens that expire on or after this date (YYYY-MM-DD)"`
	ExpiresBefore  string               `json:"expires_before,omitempty"  jsonschema:"Return tokens that expire before this date (YYYY-MM-DD)"`
	Sort           string               `json:"sort,omitempty"            jsonschema:"Order of the tokens: created_asc, created_desc, expires_asc, expires_desc, last_used_asc, last_used_desc, name_asc or name_desc"`
	toolutil.PaginationInput
}

// ListSSHKeysInput holds parameters for listing group SSH keys.
type ListSSHKeysInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id"                 jsonschema:"Group ID or URL-encoded path,required"`
	CreatedAfter  string               `json:"created_after,omitempty"  jsonschema:"Return keys created at or after this ISO 8601 time, such as 2026-01-01T08:30:00Z. A plain date is read as midnight UTC"`
	CreatedBefore string               `json:"created_before,omitempty" jsonschema:"Return keys created at or before this ISO 8601 time, such as 2026-02-01T18:00:00Z. A plain date is read as midnight UTC"`
	ExpiresAfter  string               `json:"expires_after,omitempty"  jsonschema:"Return keys that expire at or after this ISO 8601 time, such as 2026-01-01T08:30:00Z. A plain date is read as midnight UTC"`
	ExpiresBefore string               `json:"expires_before,omitempty" jsonschema:"Return keys that expire at or before this ISO 8601 time, such as 2026-02-01T18:00:00Z. A plain date is read as midnight UTC"`
	toolutil.PaginationInput
}

// RevokePATInput holds parameters for revoking a group personal access token.
type RevokePATInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	TokenID int64                `json:"token_id" jsonschema:"Personal access token ID,required"`
}

// DeleteSSHKeyInput holds parameters for deleting a group SSH key.
type DeleteSSHKeyInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	KeyID   int64                `json:"key_id"   jsonschema:"SSH key ID,required"`
}

// PATOutput represents a group personal access token.
type PATOutput struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Revoked     bool     `json:"revoked"`
	CreatedAt   string   `json:"created_at,omitempty"`
	Description string   `json:"description,omitempty"`
	Scopes      []string `json:"scopes,omitempty"`
	UserID      int64    `json:"user_id"`
	LastUsedAt  string   `json:"last_used_at,omitempty"`
	LastUsedIPs []string `json:"last_used_ips,omitempty"`
	Active      bool     `json:"active"`
	// Granular and GranularScopes are keys client-go's
	// GroupPersonalAccessToken does not model, read off the captured response
	// (ADR-0021). GitLab sends the scopes for a fine-grained token alone.
	Granular       bool                                `json:"granular"`
	GranularScopes []toolutil.TokenGranularScopeOutput `json:"granular_scopes,omitempty"`
	ExpiresAt      string                              `json:"expires_at,omitempty"`
}

// SSHKeyOutput represents a group SSH key.
type SSHKeyOutput struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	CreatedAt  string `json:"created_at,omitempty"`
	ExpiresAt  string `json:"expires_at,omitempty"`
	LastUsedAt string `json:"last_used_at,omitempty"`
	UsageType  string `json:"usage_type,omitempty"`
	UserID     int64  `json:"user_id"`
}

// PATListOutput holds the list response for PATs.
type PATListOutput struct {
	toolutil.HintableOutput
	Tokens     []PATOutput               `json:"tokens"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// SSHKeyListOutput holds the list response for SSH keys.
type SSHKeyListOutput struct {
	toolutil.HintableOutput
	Keys       []SSHKeyOutput            `json:"keys"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

func toPATOutput(t *gl.GroupPersonalAccessToken, extra toolutil.GroupTokenExtra) PATOutput {
	if t == nil {
		return PATOutput{}
	}
	o := PATOutput{
		ID:             t.ID,
		Name:           t.Name,
		Revoked:        t.Revoked,
		Description:    t.Description,
		Scopes:         t.Scopes,
		UserID:         t.UserID,
		Active:         t.Active,
		LastUsedIPs:    t.LastUsedIPs,
		Granular:       extra.Granular,
		GranularScopes: extra.GranularScopes,
	}
	o.CreatedAt = toolutil.RFC3339Ptr(t.CreatedAt)
	o.LastUsedAt = toolutil.RFC3339Ptr(t.LastUsedAt)
	if t.ExpiresAt != nil {
		o.ExpiresAt = t.ExpiresAt.String()
	}
	return o
}

func toSSHKeyOutput(k *gl.GroupSSHKey) SSHKeyOutput {
	if k == nil {
		return SSHKeyOutput{}
	}
	o := SSHKeyOutput{
		ID:        k.ID,
		Title:     k.Title,
		UsageType: k.UsageType,
		UserID:    k.UserID,
	}
	o.CreatedAt = toolutil.RFC3339Ptr(k.CreatedAt)
	o.ExpiresAt = toolutil.RFC3339Ptr(k.ExpiresAt)
	o.LastUsedAt = toolutil.RFC3339Ptr(k.LastUsedAt)
	return o
}

// ListPATs returns all personal access tokens for a group.
func ListPATs(ctx context.Context, client *gitlabclient.Client, in ListPATsInput) (PATListOutput, error) {
	if err := ctx.Err(); err != nil {
		return PATListOutput{}, err
	}
	if in.GroupID.String() == "" {
		return PATListOutput{}, toolutil.ErrFieldRequired("group_id")
	}
	opts := &gl.ListGroupPersonalAccessTokensOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, in.PaginationInput, toolutil.KeysetPaginationInput{})
	if in.Sort != "" {
		opts.Sort = in.Sort
	}
	if in.Search != "" {
		opts.Search = new(in.Search)
	}
	if in.State != "" {
		opts.State = new(in.State)
	}
	if in.Revoked != nil {
		opts.Revoked = in.Revoked
	}
	// A filter that does not parse refuses the call: the parser before this
	// dropped it and the inventory answered unfiltered (issue 1308). GitLab
	// declares the creation and last use filters DateTime, which client-go's
	// options carry as dates, so the four go beside the options as the
	// instants given.
	var createdAfter, createdBefore, lastUsedAfter, lastUsedBefore *time.Time
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: in.CreatedAfter, Dest: &createdAfter},
		toolutil.TimeInput{Field: "created_before", Value: in.CreatedBefore, Dest: &createdBefore},
		toolutil.TimeInput{Field: "last_used_after", Value: in.LastUsedAfter, Dest: &lastUsedAfter},
		toolutil.TimeInput{Field: "last_used_before", Value: in.LastUsedBefore, Dest: &lastUsedBefore},
	); err != nil {
		return PATListOutput{}, err
	}
	// The two on the expiry are dates, and client-go's options hold neither.
	var expiresAfter, expiresBefore *gl.ISOTime
	if err := toolutil.ParseDateInputs(
		toolutil.DateInput{Field: "expires_after", Value: in.ExpiresAfter, Dest: &expiresAfter},
		toolutil.DateInput{Field: "expires_before", Value: in.ExpiresBefore, Dest: &expiresBefore},
	); err != nil {
		return PATListOutput{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	tokens, resp, err := client.GL().GroupCredentials.ListGroupPersonalAccessTokens(in.GroupID.String(), opts, gl.WithContext(ctx),
		toolutil.TimestampParam("created_after", createdAfter), toolutil.TimestampParam("created_before", createdBefore),
		toolutil.TimestampParam("last_used_after", lastUsedAfter), toolutil.TimestampParam("last_used_before", lastUsedBefore),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"expires_after": expiresAfter, "expires_before": expiresBefore}))
	if err != nil {
		return PATListOutput{}, wrapInventoryErr("list group PATs", err, groupCredentialInventoryHint)
	}
	extras, err := toolutil.CapturedGroupTokens(captured, len(tokens))
	if err != nil {
		return PATListOutput{}, toolutil.WrapErr("list group PATs", err)
	}
	out := PATListOutput{Tokens: make([]PATOutput, 0, len(tokens))}
	for i, t := range tokens {
		out.Tokens = append(out.Tokens, toPATOutput(t, extras[i]))
	}
	out.Pagination = toolutil.PaginationFromResponse(resp)
	return out, nil
}

// ListSSHKeys returns all SSH keys for a group.
func ListSSHKeys(ctx context.Context, client *gitlabclient.Client, in ListSSHKeysInput) (SSHKeyListOutput, error) {
	if err := ctx.Err(); err != nil {
		return SSHKeyListOutput{}, err
	}
	if in.GroupID.String() == "" {
		return SSHKeyListOutput{}, toolutil.ErrFieldRequired("group_id")
	}
	opts := &gl.ListGroupSSHKeysOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, in.PaginationInput, toolutil.KeysetPaginationInput{})
	// GitLab declares all four DateTime, the expiry ones included, since an SSH
	// key expires at an instant, and client-go's options carry them as dates.
	var createdAfter, createdBefore, expiresAfter, expiresBefore *time.Time
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: in.CreatedAfter, Dest: &createdAfter},
		toolutil.TimeInput{Field: "created_before", Value: in.CreatedBefore, Dest: &createdBefore},
		toolutil.TimeInput{Field: "expires_after", Value: in.ExpiresAfter, Dest: &expiresAfter},
		toolutil.TimeInput{Field: "expires_before", Value: in.ExpiresBefore, Dest: &expiresBefore},
	); err != nil {
		return SSHKeyListOutput{}, err
	}
	keys, resp, err := client.GL().GroupCredentials.ListGroupSSHKeys(in.GroupID.String(), opts, gl.WithContext(ctx),
		toolutil.TimestampParam("created_after", createdAfter), toolutil.TimestampParam("created_before", createdBefore),
		toolutil.TimestampParam("expires_after", expiresAfter), toolutil.TimestampParam("expires_before", expiresBefore))
	if err != nil {
		return SSHKeyListOutput{}, wrapInventoryErr("list group SSH keys", err, groupCredentialInventoryHint)
	}
	out := SSHKeyListOutput{Keys: make([]SSHKeyOutput, 0, len(keys))}
	for _, k := range keys {
		out.Keys = append(out.Keys, toSSHKeyOutput(k))
	}
	out.Pagination = toolutil.PaginationFromResponse(resp)
	return out, nil
}

// RevokePAT revokes a personal access token for a group.
func RevokePAT(ctx context.Context, client *gitlabclient.Client, in RevokePATInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if in.GroupID.String() == "" {
		return toolutil.ErrFieldRequired("group_id")
	}
	if in.TokenID == 0 {
		return toolutil.ErrFieldRequired("token_id")
	}
	_, err := client.GL().GroupCredentials.RevokeGroupPersonalAccessToken(in.GroupID.String(), in.TokenID, gl.WithContext(ctx))
	if err != nil {
		return wrapTokenErr("revoke group PAT", err, groupCredentialTokenHint, personalTokenOwnerHint)
	}
	return nil
}

// DeleteSSHKey deletes an SSH key from a group.
func DeleteSSHKey(ctx context.Context, client *gitlabclient.Client, in DeleteSSHKeyInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if in.GroupID.String() == "" {
		return toolutil.ErrFieldRequired("group_id")
	}
	if in.KeyID == 0 {
		return toolutil.ErrFieldRequired("key_id")
	}
	_, err := client.GL().GroupCredentials.DeleteGroupSSHKey(in.GroupID.String(), in.KeyID, gl.WithContext(ctx))
	if err != nil {
		return wrapInventoryErr("delete group SSH key", err, groupCredentialSSHKeyHint)
	}
	return nil
}
