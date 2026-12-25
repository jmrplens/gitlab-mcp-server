// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groups

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// errAvatarTooLarge is the hint for an avatar this action will not carry,
// whichever ceiling stopped it: the shared download ceiling
// ([toolutil.MaxDownloadBytes]), or the client-wide response ceiling that
// stops the read before it reaches here. An avatar is refused rather than
// truncated, since a prefix of an image is no image.
const errAvatarTooLarge = "the avatar is too large to return in one MCP response; download it from GitLab directly (GET /groups/:id/avatar)"

// AvatarDownloadInput names the group whose avatar is downloaded.
type AvatarDownloadInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
}

// AvatarDownloadOutput is a group's avatar, base64-encoded, with its media
// type: the one GitLab served it as, or the one its bytes are sniffed as when
// GitLab named only application/octet-stream ([avatarContentType]).
type AvatarDownloadOutput struct {
	toolutil.HintableOutput
	GroupID       string `json:"group_id"`
	ContentType   string `json:"content_type,omitempty"`
	SizeBytes     int    `json:"size_bytes"`
	ContentBase64 string `json:"content_base64"`
}

// AvatarDownload downloads a group's avatar, through Groups.DownloadAvatar
// (GET /groups/:id/avatar). client-go buffers the body before it hands it
// back, so the shared ceiling is also set as a response limit on this one
// request, which stops the read of an image over it where it happens.
func AvatarDownload(ctx context.Context, client *gitlabclient.Client, input AvatarDownloadInput) (AvatarDownloadOutput, error) {
	const op = "group_avatar_download"
	if err := ctx.Err(); err != nil {
		return AvatarDownloadOutput{}, err
	}
	if input.GroupID == "" {
		return AvatarDownloadOutput{}, toolutil.ErrRequiredString(op, paramGroupID)
	}
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	reader, resp, err := client.GL().Groups.DownloadAvatar(string(input.GroupID), gl.WithContext(limited))
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return AvatarDownloadOutput{}, toolutil.WrapErrWithHint(op, err, errAvatarTooLarge)
		}
		return AvatarDownloadOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify group_id with group.get; GitLab answers 404 for a group that has no avatar and for one the caller cannot read")
	}
	// client-go read the whole body under the ceiling the request carried, so
	// what is left is a copy out of memory, which neither fails nor exceeds it.
	data := make([]byte, reader.Len())
	_, _ = reader.Read(data)
	out := AvatarDownloadOutput{GroupID: string(input.GroupID), SizeBytes: len(data), ContentBase64: base64.StdEncoding.EncodeToString(data)}
	served := ""
	if resp != nil && resp.Response != nil {
		served = resp.Header.Get("Content-Type")
	}
	out.ContentType = avatarContentType(served, data)
	return out, nil
}

// avatarContentType is the media type an avatar is published under: the one
// GitLab served, unless GitLab named none or application/octet-stream, which
// is what it names for every avatar it serves from local storage
// (present_disk_file! in lib/api/helpers.rb). Then it is the type the bytes
// are sniffed as, so a PNG is published as image/png and shown as the image
// it is, and bytes nothing recognizes keep what GitLab said.
func avatarContentType(served string, data []byte) string {
	mediaType, _, _ := strings.Cut(served, ";")
	mediaType = strings.TrimSpace(strings.ToLower(mediaType))
	if mediaType != "" && mediaType != octetStream {
		return served
	}
	if sniffed := http.DetectContentType(data); sniffed != octetStream {
		return sniffed
	}
	return served
}

// octetStream is the media type that says nothing about what the bytes are.
const octetStream = "application/octet-stream"

// avatarImageType is the media type an avatar is shown as an image under, or
// "" for one that is not an image a client renders.
func avatarImageType(contentType string) string {
	mediaType, _, _ := strings.Cut(contentType, ";")
	mediaType = strings.TrimSpace(strings.ToLower(mediaType))
	if strings.HasPrefix(mediaType, "image/") && mediaType != "image/svg+xml" {
		return mediaType
	}
	return ""
}
