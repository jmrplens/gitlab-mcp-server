// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package keys

import (
	"context"
	"net/http"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Input types.

// GetByIDInput is the input for getting a key by its ID.
type GetByIDInput struct {
	KeyID int64 `json:"key_id" jsonschema:"SSH key ID,required"`
}

// GetByFingerprintInput is the input for getting a key by fingerprint.
type GetByFingerprintInput struct {
	Fingerprint string `json:"fingerprint" jsonschema:"SSH key fingerprint: SHA256: and the 43 base64 characters ssh-keygen -l prints, or the MD5 form of 16 colon-separated hex pairs, with or without the MD5: prefix ssh-keygen -l -E md5 prints,required"`
}

// md5Prefix is the label ssh-keygen -l -E md5 writes before an MD5
// fingerprint. GitLab reads an MD5 fingerprint as the bare hex pairs alone
// (KeysFinder#valid_fingerprint_param? matches them from the first
// character), so a fingerprint copied with the label is refused there.
const md5Prefix = "MD5:"

// The two labels GitLab tells a SHA256 fingerprint by: KeysFinder matches
// sha256: or SHA256: and reads every other value as MD5.
const (
	sha256Prefix      = "SHA256:"
	sha256PrefixLower = "sha256:"
)

// storedFingerprint returns a fingerprint in the form GitLab finds a key by,
// so that every form the schema takes finds the key it names. An MD5
// fingerprint loses its MD5: label and is lowered: GitLab compares it with
// the stored hex pairs as written, and writes them in lower case, so an
// upper-case one used to answer 404 for a key that exists. A SHA256 one is
// sent as written: GitLab decodes its base64 into the digest it stores
// before comparing (Gitlab::Database::Sha256Attribute), so the padding is
// read alike, and the case of the base64 is part of the digest.
func storedFingerprint(fingerprint string) string {
	if strings.HasPrefix(fingerprint, sha256Prefix) || strings.HasPrefix(fingerprint, sha256PrefixLower) {
		return fingerprint
	}
	return strings.ToLower(strings.TrimPrefix(fingerprint, md5Prefix))
}

// fingerprintHint is what a lookup GitLab answered 400 or 404 is told: the
// two forms GitLab reads a fingerprint in, since it refuses any other with
// 400, and that a fingerprint in either form that names no key answers 404.
const fingerprintHint = "GitLab reads a fingerprint as SHA256: and the 43 base64 characters ssh-keygen -l prints, or as the 16 colon-separated hex pairs of the MD5 form. It answers 400 to any other form and 404 when no SSH key or deploy key has the fingerprint"

// Output types.

// UserOutput is the user behind a key, published whole: GET /keys/:id and
// GET /keys present SSHKeyWithUser or DeployKeyWithUser, both of which render
// the user with API::Entities::UserPublic, and the shape carries every key
// that entity sends. avatar_path and custom_attributes, which it sends only
// under presenter options neither route passes, are not published.
//
// client-go's User decodes most of it. What it does not model, or reads in a
// way that loses what GitLab sent, is read from the captured response
// (ADR-0021): the three counts, sent only to a caller who may read the
// profile, and the two compute minute limits, the user's namespace's and null
// unless an administrator set one, which User types int64 and so reads as 0.
// Each is a pointer, so absent or null is not zero.
type UserOutput struct {
	ID                             int64                `json:"id"`
	Username                       string               `json:"username"`
	Name                           string               `json:"name"`
	State                          string               `json:"state"`
	Locked                         bool                 `json:"locked"`
	Bot                            bool                 `json:"bot"`
	AvatarURL                      string               `json:"avatar_url,omitempty"`
	WebURL                         string               `json:"web_url"`
	Email                          string               `json:"email,omitempty"`
	PublicEmail                    string               `json:"public_email,omitempty"`
	CommitEmail                    string               `json:"commit_email,omitempty"`
	CreatedAt                      string               `json:"created_at,omitempty"`
	Bio                            string               `json:"bio,omitempty"`
	Location                       string               `json:"location,omitempty"`
	Linkedin                       string               `json:"linkedin,omitempty"`
	Twitter                        string               `json:"twitter,omitempty"`
	Discord                        string               `json:"discord,omitempty"`
	WebsiteURL                     string               `json:"website_url,omitempty"`
	GitHub                         string               `json:"github,omitempty"`
	JobTitle                       string               `json:"job_title,omitempty"`
	Pronouns                       string               `json:"pronouns,omitempty"`
	Organization                   string               `json:"organization,omitempty"`
	WorkInformation                string               `json:"work_information,omitempty"`
	LocalTime                      string               `json:"local_time,omitempty"`
	PreferredLanguage              string               `json:"preferred_language,omitempty"`
	LastSignInAt                   string               `json:"last_sign_in_at,omitempty"`
	CurrentSignInAt                string               `json:"current_sign_in_at,omitempty"`
	ConfirmedAt                    string               `json:"confirmed_at,omitempty"`
	LastActivityOn                 string               `json:"last_activity_on,omitempty"`
	ThemeID                        int64                `json:"theme_id,omitempty"`
	ColorSchemeID                  int64                `json:"color_scheme_id,omitempty"`
	ProjectsLimit                  int64                `json:"projects_limit"`
	CanCreateGroup                 bool                 `json:"can_create_group"`
	CanCreateProject               bool                 `json:"can_create_project"`
	TwoFactorEnabled               bool                 `json:"two_factor_enabled"`
	External                       bool                 `json:"external"`
	PrivateProfile                 bool                 `json:"private_profile"`
	Identities                     []IdentityOutput     `json:"identities,omitempty"`
	SCIMIdentities                 []SCIMIdentityOutput `json:"scim_identities,omitempty" tier:"premium"`
	SharedRunnersMinutesLimit      *int64               `json:"shared_runners_minutes_limit,omitempty" tier:"premium"`
	ExtraSharedRunnersMinutesLimit *int64               `json:"extra_shared_runners_minutes_limit,omitempty" tier:"premium"`
	Followers                      *int64               `json:"followers,omitempty"`
	Following                      *int64               `json:"following,omitempty"`
	IsFollowed                     *bool                `json:"is_followed,omitempty"`
}

// IdentityOutput is one external identity of the user behind a key, as
// API::Entities::Identity renders it: the provider, the user's ID there, and,
// with a license, the SAML provider the identity belongs to, which
// client-go's UserIdentity does not model and is read from the captured
// response.
type IdentityOutput struct {
	Provider       string `json:"provider"`
	ExternUID      string `json:"extern_uid"`
	SAMLProviderID *int64 `json:"saml_provider_id,omitempty" tier:"premium"`
}

// SCIMIdentityOutput is one SCIM identity of the user behind a key. GitLab
// renders a user's instance-level SCIM identities, whose group is null, and
// client-go's SCIMIdentity types group_id int64, which reads that null as
// group 0, so the group is read from the captured response.
type SCIMIdentityOutput struct {
	ExternUID string `json:"extern_uid"`
	GroupID   *int64 `json:"group_id,omitempty"`
	Active    bool   `json:"active"`
}

// keyExtra is what the captured answer to a key read carries on its user
// that client-go's User does not model or reads as 0 when GitLab sent null.
type keyExtra struct {
	User keyUserExtra `json:"user"`
}

// keyUserExtra is the user's part of [keyExtra]: the three counts, the two
// compute minute limits, and, identity by identity in the order GitLab sent
// them, each identity's SAML provider and each SCIM identity's group.
type keyUserExtra struct {
	toolutil.UserExtra
	SharedRunnersMinutesLimit      *int64              `json:"shared_runners_minutes_limit"`
	ExtraSharedRunnersMinutesLimit *int64              `json:"extra_shared_runners_minutes_limit"`
	Identities                     []identityExtra     `json:"identities"`
	SCIMIdentities                 []scimIdentityExtra `json:"scim_identities"`
}

// identityExtra is the key of one identity client-go's UserIdentity does
// not model.
type identityExtra struct {
	SAMLProviderID *int64 `json:"saml_provider_id"`
}

// scimIdentityExtra is the group of one SCIM identity as GitLab sent it.
type scimIdentityExtra struct {
	GroupID *int64 `json:"group_id"`
}

// Output represents an SSH key with its associated user, as [gl.Key] decodes
// it, the expiry, last use and usage type lib/api/entities/ssh_key.rb sends on
// every key included.
type Output struct {
	toolutil.HintableOutput
	ID         int64      `json:"id"`
	Title      string     `json:"title"`
	Key        string     `json:"key"`
	CreatedAt  string     `json:"created_at,omitempty"`
	ExpiresAt  string     `json:"expires_at,omitempty"`
	LastUsedAt string     `json:"last_used_at,omitempty"`
	UsageType  string     `json:"usage_type,omitempty"`
	User       UserOutput `json:"user"`
}

// Handlers.

// GetKeyWithUser retrieves an SSH key and its owning user via the
// GitLab admin Keys API (GET /keys/:key_id). Requires administrator
// access on self-managed GitLab instances.
func GetKeyWithUser(ctx context.Context, client *gitlabclient.Client, input GetByIDInput) (Output, error) {
	if input.KeyID == 0 {
		return Output{}, toolutil.WrapErrWithMessage("key_get", toolutil.ErrFieldRequired("key_id"))
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	key, _, err := client.GL().Keys.GetKeyWithUser(input.KeyID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("key_get", err, http.StatusNotFound,
			"verify key_id with user.ssh_keys_for_user. This admin endpoint requires administrator access on self-managed instances")
	}
	var extra keyExtra
	if err = captured.Decode(&extra); err != nil {
		return Output{}, toolutil.WrapErr("key_get", err)
	}
	return toOutput(key, extra), nil
}

// GetKeyByFingerprint retrieves an SSH key by its fingerprint via the
// GitLab admin Keys API (GET /keys). The fingerprint may be in the
// modern SHA256:base64 form or the legacy MD5 hex-pairs form, and is sent
// in the form GitLab finds a key by ([storedFingerprint]).
func GetKeyByFingerprint(ctx context.Context, client *gitlabclient.Client, input GetByFingerprintInput) (Output, error) {
	if input.Fingerprint == "" {
		return Output{}, toolutil.WrapErrWithMessage("key_get_by_fingerprint", toolutil.ErrFieldRequired("fingerprint"))
	}
	opts := &gl.GetKeyByFingerprintOptions{Fingerprint: storedFingerprint(input.Fingerprint)}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	key, _, err := client.GL().Keys.GetKeyByFingerprint(opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return Output{}, toolutil.WrapErrWithHint("key_get_by_fingerprint", err, fingerprintHint)
		}
		return Output{}, toolutil.WrapErrWithMessage("key_get_by_fingerprint", err)
	}
	var extra keyExtra
	if err = captured.Decode(&extra); err != nil {
		return Output{}, toolutil.WrapErr("key_get_by_fingerprint", err)
	}
	return toOutput(key, extra), nil
}

// Converters.

// toOutput converts a [gl.Key] (with embedded user) into the package's
// [Output], formatting the timestamps as RFC 3339, with what extra read off
// the captured answer filled in on the user. The user is built here rather
// than by a converter of its own: one taking client-go's User would pair
// [UserOutput] with every key that struct models, most of which
// UserPublic never sends.
func toOutput(k *gl.Key, extra keyExtra) Output {
	u := k.User
	out := Output{
		ID:         k.ID,
		Title:      k.Title,
		Key:        k.Key,
		ExpiresAt:  toolutil.FormatTimePtr(k.ExpiresAt),
		LastUsedAt: toolutil.FormatTimePtr(k.LastUsedAt),
		UsageType:  k.UsageType,
		User: UserOutput{
			ID:                             u.ID,
			Username:                       u.Username,
			Name:                           u.Name,
			State:                          u.State,
			Locked:                         u.Locked,
			Bot:                            u.Bot,
			AvatarURL:                      u.AvatarURL,
			WebURL:                         u.WebURL,
			Email:                          u.Email,
			PublicEmail:                    u.PublicEmail,
			CommitEmail:                    u.CommitEmail,
			CreatedAt:                      toolutil.FormatTimePtr(u.CreatedAt),
			Bio:                            u.Bio,
			Location:                       u.Location,
			Linkedin:                       u.Linkedin,
			Twitter:                        u.Twitter,
			Discord:                        u.Discord,
			WebsiteURL:                     u.WebsiteURL,
			GitHub:                         u.Github,
			JobTitle:                       u.JobTitle,
			Pronouns:                       u.Pronouns,
			Organization:                   u.Organization,
			WorkInformation:                u.WorkInformation,
			LocalTime:                      u.LocalTime,
			PreferredLanguage:              u.PreferredLanguage,
			LastSignInAt:                   toolutil.FormatTimePtr(u.LastSignInAt),
			CurrentSignInAt:                toolutil.FormatTimePtr(u.CurrentSignInAt),
			ConfirmedAt:                    toolutil.FormatTimePtr(u.ConfirmedAt),
			ThemeID:                        u.ThemeID,
			ColorSchemeID:                  u.ColorSchemeID,
			ProjectsLimit:                  u.ProjectsLimit,
			CanCreateGroup:                 u.CanCreateGroup,
			CanCreateProject:               u.CanCreateProject,
			TwoFactorEnabled:               u.TwoFactorEnabled,
			External:                       u.External,
			PrivateProfile:                 u.PrivateProfile,
			Identities:                     identityOutputs(u.Identities, extra.User.Identities),
			SCIMIdentities:                 scimIdentityOutputs(u.SCIMIdentities, extra.User.SCIMIdentities),
			SharedRunnersMinutesLimit:      extra.User.SharedRunnersMinutesLimit,
			ExtraSharedRunnersMinutesLimit: extra.User.ExtraSharedRunnersMinutesLimit,
			Followers:                      extra.User.Followers,
			Following:                      extra.User.Following,
			IsFollowed:                     extra.User.IsFollowed,
		},
	}
	if u.LastActivityOn != nil {
		out.User.LastActivityOn = time.Time(*u.LastActivityOn).Format(toolutil.DateFormatISO)
	}
	if k.CreatedAt != nil {
		out.CreatedAt = k.CreatedAt.Format(time.RFC3339)
	}
	return out
}

// identityOutputs converts the user's identities, each with the SAML
// provider the capture read at the same position, or nil when there are
// none.
func identityOutputs(identities []*gl.UserIdentity, extras []identityExtra) []IdentityOutput {
	out := make([]IdentityOutput, 0, len(identities))
	for i, id := range identities {
		if id == nil {
			continue
		}
		o := IdentityOutput{Provider: id.Provider, ExternUID: id.ExternUID}
		if i < len(extras) {
			o.SAMLProviderID = extras[i].SAMLProviderID
		}
		out = append(out, o)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// scimIdentityOutputs converts the user's SCIM identities, each with the
// group the capture read at the same position, or nil when there are none.
func scimIdentityOutputs(identities []*gl.SCIMIdentity, extras []scimIdentityExtra) []SCIMIdentityOutput {
	out := make([]SCIMIdentityOutput, 0, len(identities))
	for i, id := range identities {
		if id == nil {
			continue
		}
		o := SCIMIdentityOutput{ExternUID: id.ExternUID, Active: id.Active}
		if i < len(extras) {
			o.GroupID = extras[i].GroupID
		}
		out = append(out, o)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Formatters.

// truncateKey shortens long public keys for readable Markdown tables.
func truncateKey(key string) string {
	if len(key) > 60 {
		return key[:57] + "..."
	}
	return key
}
