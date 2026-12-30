// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// download_test.go covers the two downloads of a group's Markdown upload:
// the route each sends, the bytes it publishes, the refusals before any
// request, the hints GitLab's refusals carry, the ceiling a body above the
// shared download limit meets, the context each request carries, and the
// card.
package groupmarkdownuploads

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestDownload_Routes_SendThePathAndPublishTheBytes holds both downloads to
// their route and to the bytes GitLab answered.
func TestDownload_Routes_SendThePathAndPublishTheBytes(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) (DownloadOutput, error)
		path string
	}{
		{name: "by id", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return DownloadByID(ctx, c, DownloadByIDInput{GroupID: "acme/sub", UploadID: 5})
		}, path: "/api/v4/groups/acme%2Fsub/uploads/5"},
		{name: "by secret", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return DownloadBySecret(ctx, c, DownloadBySecretInput{GroupID: "7", Secret: "0123456789abcdef0123456789abcdef", Filename: "logo.png"})
		}, path: "/api/v4/groups/7/uploads/0123456789abcdef0123456789abcdef/logo.png"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var path atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path.Store(r.URL.EscapedPath())
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write([]byte("png-bytes"))
			}))
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if path.Load() != tt.path {
				t.Errorf("path = %v, want %s", path.Load(), tt.path)
			}
			if decoded, _ := base64.StdEncoding.DecodeString(out.ContentBase64); string(decoded) != "png-bytes" || out.SizeBytes != len("png-bytes") {
				t.Errorf("output = %+v", out)
			}
		})
	}
}

// TestDownload_InvalidInput_IsRefusedBeforeAnyRequest holds every refusal
// the handlers make themselves to sending nothing.
func TestDownload_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
		want string
	}{
		{name: "by id without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := DownloadByID(ctx, c, DownloadByIDInput{UploadID: 5})
			return err
		}, want: "group_id"},
		{name: "by id without an upload", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := DownloadByID(ctx, c, DownloadByIDInput{GroupID: "7"})
			return err
		}, want: "upload_id"},
		{name: "by secret without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := DownloadBySecret(ctx, c, DownloadBySecretInput{Secret: "abc", Filename: "a.png"})
			return err
		}, want: "group_id"},
		{name: "by secret without a secret", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := DownloadBySecret(ctx, c, DownloadBySecretInput{GroupID: "7", Filename: "a.png"})
			return err
		}, want: "secret"},
		{name: "by secret without a file name", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := DownloadBySecret(ctx, c, DownloadBySecretInput{GroupID: "7", Secret: "abc"})
			return err
		}, want: "filename"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
			if requests.Load() != 0 {
				t.Errorf("sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// downloadCalls is each download called with valid input.
var downloadCalls = map[string]func(context.Context, *gitlab.Client) (DownloadOutput, error){
	"by id": func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
		return DownloadByID(ctx, c, DownloadByIDInput{GroupID: "7", UploadID: 5})
	},
	"by secret": func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
		return DownloadBySecret(ctx, c, DownloadBySecretInput{GroupID: "7", Secret: "abc", Filename: "a.png"})
	},
}

// TestDownload_NotFound_CarriesTheHint holds a missing upload of either
// download to the hint naming the listing.
func TestDownload_NotFound_CarriesTheHint(t *testing.T) {
	for name, call := range downloadCalls {
		t.Run(name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
			}))
			if _, err := call(t.Context(), client); err == nil || !strings.Contains(err.Error(), "group.group_upload_list") {
				t.Errorf("error = %v, want the listing named", err)
			}
		})
	}
}

// TestDownload_Ceiling_IsTheLargestUploadReturned holds both downloads to the
// shared ceiling from both sides: an upload of exactly that many bytes is
// returned whole, and one byte more is refused with the way out named.
func TestDownload_Ceiling_IsTheLargestUploadReturned(t *testing.T) {
	serve := func(t *testing.T, size int) *gitlab.Client {
		t.Helper()
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(make([]byte, size))
		}))
	}
	for name, call := range downloadCalls {
		t.Run(name+" at the ceiling", func(t *testing.T) {
			out, err := call(t.Context(), serve(t, toolutil.MaxDownloadBytes))
			if err != nil || out.SizeBytes != toolutil.MaxDownloadBytes {
				t.Fatalf("got %d bytes, %v, want the %d of the whole upload", out.SizeBytes, err, toolutil.MaxDownloadBytes)
			}
		})
		t.Run(name+" one byte over", func(t *testing.T) {
			if _, err := call(t.Context(), serve(t, toolutil.MaxDownloadBytes+1)); err == nil || !strings.Contains(err.Error(), hintDownloadTooLarge) {
				t.Fatalf("error = %v, want the ceiling's hint", err)
			}
		})
	}
}

// TestDownload_CarriesTheCallersContext holds both requests to the
// handler's context, and a call made after it ended to its error alone,
// sending nothing.
func TestDownload_CarriesTheCallersContext(t *testing.T) {
	for name, call := range downloadCalls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("x"))
			})
			if _, err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
		t.Run(name+" after the context ended", func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if _, err := call(testutil.CancelledCtx(t), client); err == nil || err.Error() != context.Canceled.Error() {
				t.Errorf("error = %v, want %q alone", err, context.Canceled)
			}
		})
	}
}

// TestFormatDownloadMarkdown covers the card, which names the upload and its
// size and leaves the bytes to the structured output.
func TestFormatDownloadMarkdown(t *testing.T) {
	got := FormatDownloadMarkdown(DownloadOutput{GroupID: "7", UploadID: 5, SizeBytes: 9, ContentBase64: "cG5nLWJ5dGVz"})
	for _, want := range []string{"Group Upload 5", "9 bytes", "base64-encoded", idGroupUploadList} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
	if strings.Contains(got, "cG5nLWJ5dGVz") {
		t.Errorf("the card carries the bytes:\n%s", got)
	}
	// An upload named by its secret has no ID to put in the heading.
	if bySecret := FormatDownloadMarkdown(DownloadOutput{GroupID: "7", Filename: "a.png"}); !strings.Contains(bySecret, "## Group Upload\n") || !strings.Contains(bySecret, "a.png") {
		t.Errorf("card of an upload without an ID = %s, want the bare heading and the file name", bySecret)
	}
}
