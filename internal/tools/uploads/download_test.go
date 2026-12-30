// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// download_test.go covers the two upload downloads: the route each sends,
// the content it encodes, the hints a missing or oversized upload carries,
// the refusals before any request and the context each request carries.
package uploads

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

// uploadContent is the content the mock serves.
const uploadContent = "\x89PNG fake image"

// downloadCalls are the two downloads, each with an input that reaches
// GitLab.
var downloadCalls = map[string]func(context.Context, *gitlab.Client) (DownloadOutput, error){
	"by id": func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
		return Download(ctx, c, DownloadInput{ProjectID: "g/p", UploadID: 7})
	},
	"by secret": func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
		return DownloadBySecret(ctx, c, DownloadBySecretInput{ProjectID: "g/p", Secret: "0123456789abcdef0123456789abcdef", Filename: "shot.png"})
	},
}

// TestDownload_ReadsTheUpload holds each download to its route and to the
// content, type and size it read.
func TestDownload_ReadsTheUpload(t *testing.T) {
	wantPath := map[string]string{
		"by id":     "/api/v4/projects/g%2Fp/uploads/7",
		"by secret": "/api/v4/projects/g%2Fp/uploads/0123456789abcdef0123456789abcdef/shot.png",
	}
	for name, call := range downloadCalls {
		t.Run(name, func(t *testing.T) {
			var path atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path.Store(r.URL.EscapedPath())
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write([]byte(uploadContent))
			}))
			out, err := call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if path.Load() != wantPath[name] {
				t.Errorf("path = %v, want %s", path.Load(), wantPath[name])
			}
			decoded, _ := base64.StdEncoding.DecodeString(out.ContentBase64)
			if string(decoded) != uploadContent || out.SizeBytes != len(uploadContent) || out.ContentType != "image/png" || out.ProjectID != "g/p" {
				t.Errorf("output = %+v, want the upload", out)
			}
			if md := FormatDownloadMarkdown(out); !strings.Contains(md, "image/png") || strings.Contains(md, out.ContentBase64) {
				t.Errorf("markdown = %s, want the card without the content", md)
			}
		})
	}
}

// TestDownload_Ceiling_IsTheLargestUploadReturned holds both downloads to
// returning an upload of exactly [toolutil.MaxDownloadBytes] whole and to
// refusing one a byte longer with the hint that names the way out.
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
			_, err := call(t.Context(), serve(t, toolutil.MaxDownloadBytes+1))
			if err == nil || !strings.Contains(err.Error(), hintDownloadTooLarge) {
				t.Fatalf("error = %v, want the ceiling's hint", err)
			}
		})
	}
}

// TestDownload_Refusals covers a missing upload, the context each request
// carries and the inputs refused before any request.
func TestDownload_Refusals(t *testing.T) {
	for name, call := range downloadCalls {
		t.Run(name+" not found", func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
			}))
			if _, err := call(t.Context(), client); err == nil || !strings.Contains(err.Error(), "project.upload_list") {
				t.Fatalf("error = %v, want the hint naming project.upload_list", err)
			}
		})
		t.Run(name+" context", func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(uploadContent))
			})
			if _, err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
	refused := map[string]func(context.Context, *gitlab.Client) error{
		"id without project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := Download(ctx, c, DownloadInput{UploadID: 7})
			return err
		},
		"id without upload": func(ctx context.Context, c *gitlab.Client) error {
			_, err := Download(ctx, c, DownloadInput{ProjectID: "5"})
			return err
		},
		"secret without project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := DownloadBySecret(ctx, c, DownloadBySecretInput{Secret: "s", Filename: "f"})
			return err
		},
		"secret without secret": func(ctx context.Context, c *gitlab.Client) error {
			_, err := DownloadBySecret(ctx, c, DownloadBySecretInput{ProjectID: "5", Filename: "f"})
			return err
		},
		"secret without filename": func(ctx context.Context, c *gitlab.Client) error {
			_, err := DownloadBySecret(ctx, c, DownloadBySecretInput{ProjectID: "5", Secret: "s"})
			return err
		},
	}
	for name, call := range refused {
		t.Run(name, func(t *testing.T) {
			var hits atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
			}))
			if err := call(t.Context(), client); err == nil {
				t.Fatal("error = nil, want a refusal")
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Errorf("cancelled error = %v, want context.Canceled", err)
			}
			if hits.Load() != 0 {
				t.Errorf("%d requests sent, want none", hits.Load())
			}
		})
	}
}
