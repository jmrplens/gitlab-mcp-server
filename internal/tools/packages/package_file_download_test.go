// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// package_file_download_test.go covers the download of a package file by its
// ID: the route and the download_mode it sends, the bytes and the content
// type it publishes, the ceiling it reads under, the refusals before any
// request and the hints GitLab's refusals carry, the context the request
// carries, and the card it renders.
package packages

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

// TestFileDownload_Success_PublishesTheBytes holds the download to the route
// GitLab mounts, to the download_mode it was asked for, and to the bytes and
// the content type GitLab answered.
func TestFileDownload_Success_PublishesTheBytes(t *testing.T) {
	tests := []struct {
		name      string
		input     FileDownloadInput
		wantPath  string
		wantQuery string
	}{
		{name: "by project ID", input: FileDownloadInput{ProjectID: "42", PackageID: 9, PackageFileID: 77}, wantPath: "/api/v4/projects/42/packages/9/package_files/77/download"},
		{name: "by project path with a mode", input: FileDownloadInput{ProjectID: "group/project", PackageID: 3, PackageFileID: 5, DownloadMode: "proxy"}, wantPath: "/api/v4/projects/group%2Fproject/packages/3/package_files/5/download", wantQuery: "download_mode=proxy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotPath, gotQuery atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath.Store(r.URL.EscapedPath())
				gotQuery.Store(r.URL.RawQuery)
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write([]byte("crate bytes"))
			}))
			out, err := FileDownload(t.Context(), client, tt.input)
			if err != nil {
				t.Fatalf("FileDownload() error: %v", err)
			}
			if gotPath.Load() != tt.wantPath || gotQuery.Load() != tt.wantQuery {
				t.Errorf("request = %v?%v, want %s?%s", gotPath.Load(), gotQuery.Load(), tt.wantPath, tt.wantQuery)
			}
			decoded, _ := base64.StdEncoding.DecodeString(out.ContentBase64)
			if string(decoded) != "crate bytes" || out.SizeBytes != len("crate bytes") || out.ContentType != "application/octet-stream" ||
				out.PackageID != tt.input.PackageID || out.PackageFileID != tt.input.PackageFileID {
				t.Errorf("FileDownload() = %+v, want the file's bytes and content type", out)
			}
		})
	}
}

// TestFileDownload_Errors covers the refusals: each missing identifier before
// any request, the not-found hint, a body above the shared ceiling, and
// another refusal under the operation's name.
func TestFileDownload_Errors(t *testing.T) {
	valid := FileDownloadInput{ProjectID: "42", PackageID: 9, PackageFileID: 77}
	tests := []struct {
		name     string
		input    FileDownloadInput
		status   int
		body     []byte
		wantText string
	}{
		{name: "missing project_id", input: FileDownloadInput{PackageID: 9, PackageFileID: 77}, wantText: "project_id"},
		{name: "missing package_id", input: FileDownloadInput{ProjectID: "42", PackageFileID: 77}, wantText: "package_id"},
		{name: "missing package_file_id", input: FileDownloadInput{ProjectID: "42", PackageID: 9}, wantText: "package_file_id"},
		{name: "not found", input: valid, status: http.StatusNotFound, wantText: "package.file_list"},
		{name: "too large", input: valid, status: http.StatusOK, body: make([]byte, toolutil.MaxDownloadBytes+1), wantText: "too large"},
		{name: "server error", input: valid, status: http.StatusInternalServerError, wantText: opFileDownload},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				if tt.body != nil {
					w.WriteHeader(tt.status)
					_, _ = w.Write(tt.body)
					return
				}
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := FileDownload(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("FileDownload() error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("FileDownload() sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestFileDownload_BodyAtTheCeiling_IsReturnedWhole holds the ceiling to the
// largest body it lets through: one of exactly [toolutil.MaxDownloadBytes].
func TestFileDownload_BodyAtTheCeiling_IsReturnedWhole(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, toolutil.MaxDownloadBytes))
	}))
	out, err := FileDownload(t.Context(), client, FileDownloadInput{ProjectID: "42", PackageID: 9, PackageFileID: 77})
	if err != nil {
		t.Fatalf("FileDownload() error = %v, want the body returned", err)
	}
	if out.SizeBytes != toolutil.MaxDownloadBytes {
		t.Errorf("size_bytes = %d, want %d", out.SizeBytes, toolutil.MaxDownloadBytes)
	}
}

// TestFileDownload_RequestThatCannotBeBuilt_ReturnsTheError holds the
// download to the failure that refuses its request before it is sent.
func TestFileDownload_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := FileDownload(t.Context(), client, FileDownloadInput{ProjectID: "42", PackageID: 9, PackageFileID: 77})
	refused.AssertOnly(t, err, http.MethodGet, "/api/v4/projects/42/packages/9/package_files/77/download")
}

// TestFileDownload_CarriesTheCallersContext holds the request to the
// handler's context.
func TestFileDownload_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("x"))
	})
	if _, err := FileDownload(ctx, client, FileDownloadInput{ProjectID: "42", PackageID: 9, PackageFileID: 77}); !errors.Is(err, context.Canceled) {
		t.Fatalf("FileDownload() error = %v, want context.Canceled", err)
	}
}

// TestFormatFileDownloadMarkdown covers the card.
func TestFormatFileDownloadMarkdown(t *testing.T) {
	got := FormatFileDownloadMarkdown(FileDownloadOutput{ProjectID: "42", PackageID: 9, PackageFileID: 77, ContentType: "application/zip", SizeBytes: 12})
	for _, want := range []string{"Package File 77", "application/zip", "12 bytes", "base64", "package.file_list"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
}
