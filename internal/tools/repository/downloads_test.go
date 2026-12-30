// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// downloads_test.go covers the two repository downloads: the archive through
// client-go's StreamArchive with the parameters its options do not model,
// and the snapshot through a GET of the handler's own. Each is held to the
// route and query it sends, the bytes and media type it answers with, the
// refusals before any request, the download ceiling, the hints its refusals
// carry, and the context the request carries; the cards they render are
// checked too.
package repository

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestDownloadArchive_Success_SendsTheQueryAndReturnsTheBytes holds the
// archive to the route with its format suffix, to every parameter in the
// query only when set, and to the body it answers with.
func TestDownloadArchive_Success_SendsTheQueryAndReturnsTheBytes(t *testing.T) {
	off := false
	for _, tc := range []struct {
		name      string
		input     ArchiveDownloadInput
		wantPath  string
		wantQuery string
	}{
		{
			name:     "defaults",
			input:    ArchiveDownloadInput{ProjectID: "42"},
			wantPath: "/api/v4/projects/42/repository/archive.tar.gz",
		},
		{
			name: "every parameter",
			input: ArchiveDownloadInput{
				ProjectID: "group/project", SHA: "v1", RefType: "tags", Format: "zip", Path: "docs",
				ExcludePaths: []string{"docs/a", " ", "docs/b "}, IncludeLFSBlobs: &off,
			},
			wantPath:  "/api/v4/projects/group%2Fproject/repository/archive.zip",
			wantQuery: "exclude_paths=docs%2Fa%2Cdocs%2Fb&include_lfs_blobs=false&path=docs&ref_type=tags&sha=v1",
		},
		{
			name:      "the ref type alone",
			input:     ArchiveDownloadInput{ProjectID: "42", RefType: "heads"},
			wantPath:  "/api/v4/projects/42/repository/archive.tar.gz",
			wantQuery: "ref_type=heads",
		},
		{
			name:      "the excluded paths alone",
			input:     ArchiveDownloadInput{ProjectID: "42", ExcludePaths: []string{"docs"}},
			wantPath:  "/api/v4/projects/42/repository/archive.tar.gz",
			wantQuery: "exclude_paths=docs",
		},
		{
			name:      "the LFS choice alone",
			input:     ArchiveDownloadInput{ProjectID: "42", IncludeLFSBlobs: &off},
			wantPath:  "/api/v4/projects/42/repository/archive.tar.gz",
			wantQuery: "include_lfs_blobs=false",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != http.MethodGet || r.URL.EscapedPath() != tc.wantPath {
					t.Errorf("request = %s %s, want GET %s", r.Method, r.URL.EscapedPath(), tc.wantPath)
				}
				if r.URL.Query().Encode() != tc.wantQuery {
					t.Errorf("query = %q, want %q", r.URL.Query().Encode(), tc.wantQuery)
				}
				w.Header().Set("Content-Type", "application/zip")
				_, _ = w.Write([]byte("PK\x03\x04 archive"))
			}))
			out, err := DownloadArchive(t.Context(), client, tc.input)
			if err != nil {
				t.Fatalf("DownloadArchive() error: %v", err)
			}
			if requests.Load() != 1 {
				t.Errorf("requests = %d, want 1", requests.Load())
			}
			decoded, err := base64.StdEncoding.DecodeString(out.ContentBase64)
			if err != nil || string(decoded) != "PK\x03\x04 archive" || out.SizeBytes != len(decoded) || out.ContentType != "application/zip" {
				t.Errorf("output = %+v (%q, %v), want the archive's bytes and media type", out, decoded, err)
			}
			if tc.input.Format == "" && out.Format != "tar.gz" {
				t.Errorf("Format = %q, want the tar.gz default", out.Format)
			}
		})
	}
}

// TestDownloadArchive_InvalidArguments_AreRefusedBeforeAnyRequest holds a
// missing project, a format GitLab does not archive in and a ref type it does
// not take to a refusal naming the parameter.
func TestDownloadArchive_InvalidArguments_AreRefusedBeforeAnyRequest(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input ArchiveDownloadInput
		want  string
	}{
		{"no project", ArchiveDownloadInput{}, "project_id"},
		{"unknown format", ArchiveDownloadInput{ProjectID: "42", Format: "rar"}, "format"},
		{"unknown ref type", ArchiveDownloadInput{ProjectID: "42", RefType: "branches"}, "ref_type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if _, err := DownloadArchive(t.Context(), client, tc.input); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("DownloadArchive() error = %v, want one naming %s", err, tc.want)
			}
		})
	}
}

// TestDownloadArchive_Ceilings_RefuseRatherThanTruncate holds an archive at
// the download ceiling to coming back whole, one byte over it and one over
// the client-wide ceiling to a refusal naming the way to narrow it.
func TestDownloadArchive_Ceilings_RefuseRatherThanTruncate(t *testing.T) {
	for _, tc := range []struct {
		name      string
		size      int
		clientMax int64
		wantErr   bool
	}{
		{"exactly at the ceiling", toolutil.MaxDownloadBytes, 0, false},
		{"one byte over the ceiling", toolutil.MaxDownloadBytes + 1, 0, true},
		{"over the client ceiling", 4096, 1024, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(make([]byte, tc.size))
			}))
			if tc.clientMax > 0 {
				client.SetMaxResponseBytes(tc.clientMax)
			}
			out, err := DownloadArchive(t.Context(), client, ArchiveDownloadInput{ProjectID: "42"})
			if !tc.wantErr {
				if err != nil || out.SizeBytes != tc.size {
					t.Fatalf("DownloadArchive() = %d bytes, %v, want the whole archive", out.SizeBytes, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "exclude_paths") {
				t.Fatalf("DownloadArchive() = %d bytes, %v, want a refusal naming how to narrow it", out.SizeBytes, err)
			}
		})
	}
}

// TestDownloadArchive_Refusals covers a 404, with the hint naming the ref
// listings, another refusal without it, a cancelled context and the context
// the request carries.
func TestDownloadArchive_Refusals(t *testing.T) {
	t.Run("not found", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
		}))
		if _, err := DownloadArchive(t.Context(), client, ArchiveDownloadInput{ProjectID: "42"}); err == nil || !strings.Contains(err.Error(), "branch.list") {
			t.Fatalf("DownloadArchive() error = %v, want the hint naming branch.list", err)
		}
	})
	t.Run("server error", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusInternalServerError, `{"message":"boom"}`)
		}))
		if _, err := DownloadArchive(t.Context(), client, ArchiveDownloadInput{ProjectID: "42"}); err == nil || strings.Contains(err.Error(), "branch.list") {
			t.Fatalf("DownloadArchive() error = %v, want a refusal without the 404 hint", err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := DownloadArchive(ctx, client, ArchiveDownloadInput{ProjectID: "42"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("DownloadArchive() error = %v, want context.Canceled", err)
		}
	})
	t.Run("carries the context", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("x"))
		})
		if _, err := DownloadArchive(ctx, client, ArchiveDownloadInput{ProjectID: "42"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("DownloadArchive() error = %v, want context.Canceled", err)
		}
	})
}

// TestDownloadSnapshot_Success_SendsTheRouteAndReturnsTheTar holds the
// snapshot to its route, to wiki sent only when asked for, and to the body.
func TestDownloadSnapshot_Success_SendsTheRouteAndReturnsTheTar(t *testing.T) {
	for _, tc := range []struct {
		name      string
		wiki      bool
		wantQuery string
	}{
		{"code repository", false, ""},
		{"wiki repository", true, "wiki=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.EscapedPath() != "/api/v4/projects/group%2Fproject/snapshot" || r.URL.RawQuery != tc.wantQuery {
					t.Errorf("request = %s %s?%s, want GET the snapshot route with %q", r.Method, r.URL.EscapedPath(), r.URL.RawQuery, tc.wantQuery)
				}
				w.Header().Set("Content-Type", "application/x-tar")
				_, _ = w.Write([]byte("tar bytes"))
			}))
			out, err := DownloadSnapshot(t.Context(), client, SnapshotDownloadInput{ProjectID: "group/project", Wiki: tc.wiki})
			if err != nil {
				t.Fatalf("DownloadSnapshot() error: %v", err)
			}
			decoded, _ := base64.StdEncoding.DecodeString(out.ContentBase64)
			if string(decoded) != "tar bytes" || out.SizeBytes != 9 || out.ContentType != "application/x-tar" || out.Wiki != tc.wiki {
				t.Errorf("DownloadSnapshot() = %+v, want the tar's bytes", out)
			}
		})
	}
}

// TestDownloadSnapshot_Refusals covers the refusals: a missing project before
// any request, the download ceiling, a caller who is not an administrator, a
// 404, a cancelled context and the context the request carries.
func TestDownloadSnapshot_Refusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		size   int
		want   string
	}{
		{"over the ceiling", http.StatusOK, toolutil.MaxDownloadBytes + 1, "/projects/:id/snapshot"},
		{"not an administrator", http.StatusForbidden, 0, "administrators only"},
		{"not found", http.StatusNotFound, 0, "project.get"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.status != http.StatusOK {
					testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
					return
				}
				_, _ = w.Write(make([]byte, tc.size))
			}))
			if _, err := DownloadSnapshot(t.Context(), client, SnapshotDownloadInput{ProjectID: "42"}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("DownloadSnapshot() error = %v, want one naming %q", err, tc.want)
			}
		})
	}
	t.Run("exactly at the ceiling is no refusal", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(make([]byte, toolutil.MaxDownloadBytes))
		}))
		if out, err := DownloadSnapshot(t.Context(), client, SnapshotDownloadInput{ProjectID: "42"}); err != nil || out.SizeBytes != toolutil.MaxDownloadBytes {
			t.Fatalf("DownloadSnapshot() = %d bytes, %v, want the whole snapshot", out.SizeBytes, err)
		}
	})
	t.Run("request not built", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := DownloadSnapshot(t.Context(), client, SnapshotDownloadInput{ProjectID: "42"})
		refused.AssertOnly(t, err, http.MethodGet, "/api/v4/projects/42/snapshot")
		if err == nil || !strings.HasPrefix(err.Error(), opSnapshotDownload+":") {
			t.Errorf("DownloadSnapshot() error = %v, want it under %q", err, opSnapshotDownload)
		}
	})
	t.Run("no project", func(t *testing.T) {
		client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
		if _, err := DownloadSnapshot(t.Context(), client, SnapshotDownloadInput{}); err == nil || !strings.Contains(err.Error(), "project_id") {
			t.Fatalf("DownloadSnapshot() error = %v, want one naming project_id", err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := DownloadSnapshot(ctx, client, SnapshotDownloadInput{ProjectID: "42"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("DownloadSnapshot() error = %v, want context.Canceled", err)
		}
	})
	t.Run("carries the context", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("x"))
		})
		if _, err := DownloadSnapshot(ctx, client, SnapshotDownloadInput{ProjectID: "42"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("DownloadSnapshot() error = %v, want context.Canceled", err)
		}
	})
}

// TestFormatDownloadMarkdown asserts both cards name what was downloaded,
// escape what they echo, and point at the structured output for the bytes
// rather than carrying them.
func TestFormatDownloadMarkdown(t *testing.T) {
	archive := FormatArchiveDownloadMarkdown(ArchiveDownloadOutput{
		ProjectID: "group/project", SHA: "v1", Format: "zip", Path: "docs", ExcludePaths: []string{"docs/a"},
		ContentType: "application/zip", ContentBase64: "eA==", SizeBytes: 1,
	})
	snapshot := FormatSnapshotDownloadMarkdown(SnapshotDownloadOutput{ProjectID: "42", Wiki: true, ContentType: "application/x-tar", ContentBase64: "eA==", SizeBytes: 1})
	for _, tc := range []struct {
		name, md string
		wants    []string
	}{
		{"archive", archive, []string{"## Repository Archive: group/project", "`v1`", "zip", "`docs/a`", "1 bytes", "content_base64", actionArchive}},
		{"snapshot", snapshot, []string{"## Repository Snapshot: 42", "Wiki Repository", "application/x-tar", "content_base64", actionArchiveDownload}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, want := range tc.wants {
				if !strings.Contains(tc.md, want) {
					t.Errorf("markdown lacks %q:\n%s", want, tc.md)
				}
			}
			if strings.Contains(tc.md, "eA==") {
				t.Errorf("markdown carries the content itself:\n%s", tc.md)
			}
		})
	}
}
