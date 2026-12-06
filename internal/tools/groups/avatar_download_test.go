// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// avatar_download_test.go covers the download of a group's avatar: the route
// it sends, the bytes and media type it answers, the image a client is shown
// and the one it is not, the refusals, the caller's context and the result
// it renders.
package groups

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// pngHeader is the start of a PNG file, enough for an avatar a test serves.
var pngHeader = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// TestAvatarDownload_Success_AnswersTheImage holds the download to its route
// and to the bytes and media type GitLab served, and its result to carrying
// the image.
func TestAvatarDownload_Success_AnswersTheImage(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/api/v4/groups/my%2Fgroup/avatar" {
			t.Errorf("path = %s, want the group's avatar", r.URL.EscapedPath())
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngHeader)
	}))
	out, err := AvatarDownload(t.Context(), client, AvatarDownloadInput{GroupID: "my/group"})
	if err != nil {
		t.Fatalf("AvatarDownload() error: %v", err)
	}
	if out.SizeBytes != len(pngHeader) || out.ContentType != "image/png" || out.ContentBase64 != base64.StdEncoding.EncodeToString(pngHeader) {
		t.Fatalf("AvatarDownload() = %+v, want the PNG bytes", out)
	}
	result := FormatAvatarDownloadMarkdown(out)
	if len(result.Content) != 2 {
		t.Fatalf("result carries %d blocks, want the card and the image", len(result.Content))
	}
	if image, ok := result.Content[1].(*mcp.ImageContent); !ok || image.MIMEType != "image/png" {
		t.Errorf("second block = %#v, want the PNG image", result.Content[1])
	}
}

// TestAvatarDownload_ServedAsOctetStream_PublishesTheSniffedType holds the
// download to the media type the bytes are, when GitLab names only
// application/octet-stream as it does for an avatar in local storage or names
// none, and to what GitLab said when nothing recognizes the bytes.
func TestAvatarDownload_ServedAsOctetStream_PublishesTheSniffedType(t *testing.T) {
	unknown := []byte{0x00, 0x01, 0x02, 0x03}
	tests := []struct {
		name   string
		served string
		body   []byte
		want   string
	}{
		{name: "png as octet-stream", served: "application/octet-stream", body: pngHeader, want: "image/png"},
		{name: "png with no type", served: "", body: pngHeader, want: "image/png"},
		{name: "png as octet-stream with a parameter", served: "Application/Octet-Stream; charset=binary", body: pngHeader, want: "image/png"},
		{name: "unrecognized bytes", served: "application/octet-stream", body: unknown, want: "application/octet-stream"},
		{name: "a named type is kept", served: "image/jpeg", body: pngHeader, want: "image/jpeg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header()["Content-Type"] = []string{tt.served}
				_, _ = w.Write(tt.body)
			}))
			out, err := AvatarDownload(t.Context(), client, AvatarDownloadInput{GroupID: "7"})
			if err != nil {
				t.Fatalf("AvatarDownload() error: %v", err)
			}
			if out.ContentType != tt.want {
				t.Errorf("ContentType = %q, want %q", out.ContentType, tt.want)
			}
		})
	}
}

// TestFormatAvatarDownloadMarkdown_NotARasterImage_IsTextAlone holds an SVG,
// a body that is not an image and one that does not decode to a result of
// the card alone.
func TestFormatAvatarDownloadMarkdown_NotARasterImage_IsTextAlone(t *testing.T) {
	tests := []struct {
		name string
		out  AvatarDownloadOutput
	}{
		{name: "svg", out: AvatarDownloadOutput{GroupID: "7", ContentType: "image/svg+xml", ContentBase64: "PHN2Zy8+"}},
		{name: "not an image", out: AvatarDownloadOutput{GroupID: "7", ContentType: "text/plain", ContentBase64: "aGk="}},
		{name: "undecodable", out: AvatarDownloadOutput{GroupID: "7", ContentType: "image/png; charset=binary", ContentBase64: "!!"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := FormatAvatarDownloadMarkdown(tt.out)
			if len(result.Content) != 1 {
				t.Fatalf("result carries %d blocks, want the card alone", len(result.Content))
			}
			if text, ok := result.Content[0].(*mcp.TextContent); !ok || !strings.Contains(text.Text, "Avatar of group 7") {
				t.Errorf("block = %#v, want the avatar card", result.Content[0])
			}
		})
	}
}

// TestAvatarDownload_Refusals holds the download to refusing a missing group
// before any request, and to the hint naming the group read on a 404.
func TestAvatarDownload_Refusals(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := AvatarDownload(t.Context(), client, AvatarDownloadInput{}); err == nil || !strings.Contains(err.Error(), "group_id") {
		t.Fatalf("error = %v, want one naming group_id", err)
	}
	missing := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))
	if _, err := AvatarDownload(t.Context(), missing, AvatarDownloadInput{GroupID: "7"}); err == nil || !strings.Contains(err.Error(), "no avatar") {
		t.Fatalf("error = %v, want the hint naming a group without an avatar", err)
	}
}

// TestAvatarDownload_OverTheCeiling_IsRefusedWithTheWayOut holds an avatar
// exactly at the download ceiling to coming back whole, and one byte over it,
// or over a stricter client-wide response ceiling, to a refusal that names
// the route to download it from directly rather than a truncated image.
func TestAvatarDownload_OverTheCeiling_IsRefusedWithTheWayOut(t *testing.T) {
	tests := []struct {
		name        string
		size        int
		clientLimit int64
		wantErr     bool
	}{
		{name: "exactly at the ceiling", size: toolutil.MaxDownloadBytes},
		{name: "one byte over the ceiling", size: toolutil.MaxDownloadBytes + 1, wantErr: true},
		{name: "over a stricter client ceiling", size: 4096, clientLimit: 1024, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(make([]byte, tt.size))
			}))
			if tt.clientLimit > 0 {
				client.SetMaxResponseBytes(tt.clientLimit)
			}
			out, err := AvatarDownload(t.Context(), client, AvatarDownloadInput{GroupID: "7"})
			if !tt.wantErr {
				if err != nil || out.SizeBytes != tt.size {
					t.Fatalf("AvatarDownload() = %d bytes, %v; want the whole avatar", out.SizeBytes, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "GET /groups/:id/avatar") {
				t.Fatalf("AvatarDownload() = %d bytes, %v; want a refusal naming the direct route", out.SizeBytes, err)
			}
		})
	}
}

// TestAvatarDownload_CarriesTheCallersContext holds the download to sending
// its request with the caller's context.
func TestAvatarDownload_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(pngHeader)
	})
	if _, err := AvatarDownload(ctx, client, AvatarDownloadInput{GroupID: "7"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	ended := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := AvatarDownload(testutil.CancelledCtx(t), ended, AvatarDownloadInput{GroupID: "7"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
