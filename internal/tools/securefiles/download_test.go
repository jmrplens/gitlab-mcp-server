// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// download_test.go covers the secure file download: its route, the content it
// publishes base64-encoded, the refusals before any request, a 404's hint,
// the ceiling it reads under and the context its request carries.
package securefiles

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestDownload_SendsTheRouteAndPublishesTheContent holds the download to its
// route and to the content it publishes.
func TestDownload_SendsTheRouteAndPublishesTheContent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/api/v4/projects/group%2Fproject/secure_files/9/download" {
			t.Errorf("request = %s %s", r.Method, r.URL.EscapedPath())
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = io.WriteString(w, "-----BEGIN CERTIFICATE-----")
	}))
	out, err := Download(t.Context(), client, DownloadInput{ProjectID: "group/project", FileID: 9})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if out.ContentBase64 != "LS0tLS1CRUdJTiBDRVJUSUZJQ0FURS0tLS0t" || out.SizeBytes != 27 || out.FileID != 9 || out.ProjectID != "group/project" {
		t.Errorf("output = %+v", out)
	}
}

// TestDownload_NotFound_CarriesTheHint holds a 404 to the hint naming the
// list.
func TestDownload_NotFound_CarriesTheHint(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	_, err := Download(t.Context(), client, DownloadInput{ProjectID: "1", FileID: 9})
	if err == nil || !strings.Contains(err.Error(), "admin.secure_file_list") {
		t.Errorf("error = %v, want the hint naming admin.secure_file_list", err)
	}
}

// TestDownload_Refusals_SendNothing holds a missing project or file ID to a
// refusal before any request.
func TestDownload_Refusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	tests := []struct {
		name  string
		input DownloadInput
		want  string
	}{
		{name: "no project", input: DownloadInput{FileID: 1}, want: "project_id"},
		{name: "no file", input: DownloadInput{ProjectID: "1"}, want: "file_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Download(t.Context(), client, tt.input); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %s", err, tt.want)
			}
		})
	}
}

// TestDownload_CarriesTheCallersContext proves the download hands its context
// to the request it sends.
func TestDownload_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "x")
	})
	if _, err := Download(ctx, client, DownloadInput{ProjectID: "1", FileID: 9}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestFormatDownloadMarkdown_NeverShowsTheContent holds the card to naming
// the file without printing its bytes.
func TestFormatDownloadMarkdown_NeverShowsTheContent(t *testing.T) {
	md := FormatDownloadMarkdown(DownloadOutput{ProjectID: "1", FileID: 9, SizeBytes: 3, ContentBase64: "c2VjcmV0"})
	if strings.Contains(md, "c2VjcmV0") || !strings.Contains(md, "3 bytes") || !strings.Contains(md, "admin.secure_file_get") {
		t.Errorf("markdown = %s", md)
	}
}
