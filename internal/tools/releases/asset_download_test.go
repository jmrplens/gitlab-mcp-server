// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// asset_download_test.go covers the release asset download: the route it
// sends with every segment escaped, the bytes and media type it answers
// with, the arguments it refuses before any request, the download ceiling,
// and the hints its refusals carry.
package releases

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

// pathAssetDownload is the route of the asset /bin/app.zip of the release
// v1.2.0 as it reaches GitLab.
const pathAssetDownload = "/api/v4/projects/42/releases/v1.2.0/downloads/bin/app.zip"

// TestDownloadAsset_Success_ReturnsTheBytesAndTheirMediaType asserts the
// download sends one GET of the downloads route and answers with the body
// base64-encoded, its size, the media type the answer declared and the
// direct asset path the way GitLab stores it, with its leading slash, whether
// the caller wrote one or not.
//
// The mock answers the file itself where GitLab answers a redirect to the
// link's URL: following it is the HTTP client's, and what this action adds
// is what it does with the body at the end of it.
func TestDownloadAsset_Success_ReturnsTheBytesAndTheirMediaType(t *testing.T) {
	for _, assetPath := range []string{"/bin/app.zip", "bin/app.zip", "//bin/app.zip"} {
		t.Run(assetPath, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != http.MethodGet || r.URL.EscapedPath() != pathAssetDownload {
					t.Errorf("request = %s %s, want GET %s", r.Method, r.URL.EscapedPath(), pathAssetDownload)
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/zip")
				_, _ = w.Write([]byte("PK\x03\x04 the archive"))
			}))

			out, err := DownloadAsset(t.Context(), client, AssetDownloadInput{ProjectID: "42", TagName: testTagV120, DirectAssetPath: assetPath})
			if err != nil {
				t.Fatalf("DownloadAsset() error: %v", err)
			}
			if requests.Load() != 1 {
				t.Errorf("requests = %d, want 1", requests.Load())
			}
			decoded, err := base64.StdEncoding.DecodeString(out.ContentBase64)
			if err != nil || string(decoded) != "PK\x03\x04 the archive" {
				t.Errorf("content = %q (%v), want the archive's bytes", decoded, err)
			}
			if out.SizeBytes != len("PK\x03\x04 the archive") || out.ContentType != "application/zip" {
				t.Errorf("size = %d, content type = %q, want %d and application/zip", out.SizeBytes, out.ContentType, len("PK\x03\x04 the archive"))
			}
			if out.ProjectID != "42" || out.TagName != testTagV120 || out.DirectAssetPath != "/bin/app.zip" {
				t.Errorf("output = %+v, want project 42, tag %s and /bin/app.zip", out, testTagV120)
			}
		})
	}
}

// TestDownloadAsset_EscapesEverySegmentOnItsOwn asserts the asset path keeps
// its slashes while each segment is escaped, so a "?", a "#", a "%" or a
// space stays part of the file name GitLab's wildcard reads, and that a tag
// holding a slash stays one segment.
func TestDownloadAsset_EscapesEverySegmentOnItsOwn(t *testing.T) {
	for _, tc := range []struct {
		name, tag, asset, want string
	}{
		{"query and fragment characters", "v1", "/dist/app?v=1#x.zip", "/api/v4/projects/42/releases/v1/downloads/dist/app%3Fv=1%23x.zip"},
		{"percent and space", "v1", "/dist/50% off.txt", "/api/v4/projects/42/releases/v1/downloads/dist/50%25%20off.txt"},
		{"tag with a slash", "release/1", "/app.bin", "/api/v4/projects/42/releases/release%2F1/downloads/app.bin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got.Store(r.URL.EscapedPath())
				_, _ = w.Write([]byte("x"))
			}))
			if _, err := DownloadAsset(t.Context(), client, AssetDownloadInput{ProjectID: "42", TagName: tc.tag, DirectAssetPath: tc.asset}); err != nil {
				t.Fatalf("DownloadAsset() error: %v", err)
			}
			if path, _ := got.Load().(string); path != tc.want {
				t.Errorf("path = %s, want %s", path, tc.want)
			}
		})
	}
}

// TestDownloadAsset_InvalidArguments_AreRefusedBeforeAnyRequest asserts a
// missing project, tag or asset path, an asset path that is only slashes and
// one with a dot segment are each refused, naming the parameter, without a
// request reaching GitLab.
func TestDownloadAsset_InvalidArguments_AreRefusedBeforeAnyRequest(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input AssetDownloadInput
		want  string
	}{
		{"no project", AssetDownloadInput{TagName: "v1", DirectAssetPath: "/a"}, "project_id"},
		{"no tag", AssetDownloadInput{ProjectID: "42", DirectAssetPath: "/a"}, "tag_name"},
		{"no asset path", AssetDownloadInput{ProjectID: "42", TagName: "v1"}, "direct_asset_path"},
		{"slashes only", AssetDownloadInput{ProjectID: "42", TagName: "v1", DirectAssetPath: "//"}, "direct_asset_path"},
		{"dot dot segment", AssetDownloadInput{ProjectID: "42", TagName: "v1", DirectAssetPath: "/bin/../../secret"}, "direct_asset_path"},
		{"encoded dot dot segment", AssetDownloadInput{ProjectID: "42", TagName: "v1", DirectAssetPath: "/bin/%2e%2e/secret"}, "direct_asset_path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := DownloadAsset(t.Context(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("DownloadAsset() error = %v, want one naming %s", err, tc.want)
			}
		})
	}
}

// TestDownloadAsset_CancelledContext_SendsNothing asserts a call whose
// context has already ended returns at once.
func TestDownloadAsset_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := DownloadAsset(ctx, client, AssetDownloadInput{ProjectID: "42", TagName: "v1", DirectAssetPath: "/a"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("DownloadAsset() error = %v, want context.Canceled", err)
	}
}

// TestDownloadAsset_RequestCarriesTheCallersContext asserts the one request
// the download sends carries the caller's context, so ending the call
// abandons it.
func TestDownloadAsset_RequestCarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("x"))
	})
	_, err := DownloadAsset(ctx, client, AssetDownloadInput{ProjectID: "42", TagName: "v1", DirectAssetPath: "/a"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("DownloadAsset() error = %v, want context.Canceled", err)
	}
}

// TestDownloadAsset_AssetOverTheCeiling_IsRefusedNotTruncated asserts an
// asset exactly at the shared download ceiling comes back whole and one byte
// over it is refused with the route to download it from directly.
func TestDownloadAsset_AssetOverTheCeiling_IsRefusedNotTruncated(t *testing.T) {
	for _, tc := range []struct {
		name    string
		size    int
		wantErr bool
	}{
		{"exactly at the ceiling", toolutil.MaxDownloadBytes, false},
		{"one byte over the ceiling", toolutil.MaxDownloadBytes + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(make([]byte, tc.size))
			}))
			out, err := DownloadAsset(t.Context(), client, AssetDownloadInput{ProjectID: "42", TagName: "v1", DirectAssetPath: "/big.bin"})
			if !tc.wantErr {
				if err != nil || out.SizeBytes != tc.size {
					t.Fatalf("DownloadAsset() = %d bytes, %v, want the whole asset", out.SizeBytes, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "/downloads/:direct_asset_path") {
				t.Fatalf("DownloadAsset() = %d bytes, %v, want a refusal naming the direct route", out.SizeBytes, err)
			}
		})
	}
}

// TestDownloadAsset_ResponseOverTheClientCeiling_NamesTheWayOut asserts an
// asset the client-wide response ceiling stops is reported with the same
// way out as one the download ceiling refuses.
func TestDownloadAsset_ResponseOverTheClientCeiling_NamesTheWayOut(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, 4096))
	}))
	client.SetMaxResponseBytes(1024)
	_, err := DownloadAsset(t.Context(), client, AssetDownloadInput{ProjectID: "42", TagName: "v1", DirectAssetPath: "/big.bin"})
	if err == nil || !strings.Contains(err.Error(), "download it from GitLab directly") {
		t.Fatalf("DownloadAsset() error = %v, want it to name the way out", err)
	}
}

// TestDownloadAsset_NotFound_NamesBothIdentifiers asserts a 404, which GitLab
// answers for a tag with no release and for a path no link carries alike,
// points at both listings.
func TestDownloadAsset_NotFound_NamesBothIdentifiers(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))
	_, err := DownloadAsset(t.Context(), client, AssetDownloadInput{ProjectID: "42", TagName: "v1", DirectAssetPath: "/missing.zip"})
	if err == nil {
		t.Fatal("DownloadAsset() error = nil, want the 404")
	}
	if missing := missingSubstrings(err.Error(), "release.list", "release.link_list", "direct_asset_path"); len(missing) > 0 {
		t.Errorf("DownloadAsset() error = %v, want it to name %q", err, missing)
	}
}

// TestDownloadAsset_ServerError_IsReported asserts a refusal other than a
// 404 is reported without the 404's hint.
func TestDownloadAsset_ServerError_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusInternalServerError, `{"message":"boom"}`)
	}))
	_, err := DownloadAsset(t.Context(), client, AssetDownloadInput{ProjectID: "42", TagName: "v1", DirectAssetPath: "/a.zip"})
	if err == nil || strings.Contains(err.Error(), "release.link_list") {
		t.Fatalf("DownloadAsset() error = %v, want a refusal without the 404 hint", err)
	}
}

// TestRawAssetDownload_UnbuildableRequest_IsReturned drives the one way
// NewRequest refuses a GET, a path it cannot unescape, which no input reaches
// since the handler escapes every value.
func TestRawAssetDownload_UnbuildableRequest_IsReturned(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, _, err := rawAssetDownload(t.Context(), client, "projects/%zz/releases/v1/downloads/a"); err == nil {
		t.Fatal("rawAssetDownload() error = nil, want the refusal of an unescapable path")
	}
}

// TestFormatAssetDownloadMarkdown asserts the card names the release and the
// asset, the media type and the size, escapes what it echoes, and points at
// the structured output for the bytes.
func TestFormatAssetDownloadMarkdown(t *testing.T) {
	md := FormatAssetDownloadMarkdown(AssetDownloadOutput{
		ProjectID: "group/project", TagName: "v1.2.0", DirectAssetPath: "/bin/a|b.zip",
		ContentType: "application/zip", ContentBase64: "eA==", SizeBytes: 1,
	})
	if missing := missingSubstrings(md,
		"## Release Asset: /bin/a|b.zip", "**Direct Asset Path**: /bin/a&#124;b.zip", "group/project", "v1.2.0", "application/zip", "1 bytes",
		"base64-encoded in the structured JSON output", "release.link_list",
	); len(missing) > 0 {
		t.Errorf("markdown lacks %q:\n%s", missing, md)
	}
	if strings.Contains(md, "eA==") {
		t.Errorf("markdown carries the content itself:\n%s", md)
	}
}

// missingSubstrings returns the wants text does not contain, in order.
func missingSubstrings(text string, wants ...string) []string {
	var missing []string
	for _, want := range wants {
		if !strings.Contains(text, want) {
			missing = append(missing, want)
		}
	}
	return missing
}
