// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestDownloadMavenFile_File_IsReturnedAsBase64 asserts the route the
// download sends, its path's slashes kept and each segment escaped, and the
// file it answers as base64 with its content type.
func TestDownloadMavenFile_File_IsReturnedAsBase64(t *testing.T) {
	var path string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.EscapedPath()
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte("<project/>"))
	}))
	out, err := DownloadMavenFile(t.Context(), client, MavenDownloadInput{RegistryID: 4, Path: "/com/example/my app/1.0/app-1.0.pom"})
	if err != nil {
		t.Fatalf("DownloadMavenFile() error: %v", err)
	}
	if path != "/api/v4/virtual_registries/packages/maven/4/com/example/my%20app/1.0/app-1.0.pom" {
		t.Errorf("path = %q, want the registry and the file's segments", path)
	}
	content, _ := base64.StdEncoding.DecodeString(out.ContentBase64)
	if string(content) != "<project/>" || out.SizeBytes != 10 || out.ContentType != "application/xml" ||
		out.Path != "com/example/my app/1.0/app-1.0.pom" || out.RegistryID != 4 {
		t.Errorf("download = %+v, want the file", out)
	}
}

// TestDownloadMavenFile_InvalidInput_IsRefusedBeforeAnyRequest asserts the
// checks the download makes before it sends anything, a path that could
// climb out of the registry's layout among them.
func TestDownloadMavenFile_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name string
		in   MavenDownloadInput
		want string
	}{
		{name: "no registry", in: MavenDownloadInput{Path: "a.pom"}, want: "registry_id"},
		{name: "no path", in: MavenDownloadInput{RegistryID: 4, Path: " / "}, want: "path"},
		{name: "parent segment", in: MavenDownloadInput{RegistryID: 4, Path: "com/../secret"}, want: "'..'"},
		{name: "empty segment", in: MavenDownloadInput{RegistryID: 4, Path: "com//x.jar"}, want: "empty"},
		{name: "dot segment", in: MavenDownloadInput{RegistryID: 4, Path: "./x.jar"}, want: "'.'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, got := recordingClient(t, http.StatusOK, `{}`)
			_, err := DownloadMavenFile(t.Context(), client, tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
			if calls := got.calls.Load(); calls != 0 {
				t.Errorf("%d requests sent, want none", calls)
			}
		})
	}
}

// TestDownloadMavenFile_AtTheCeiling_ComesBackWhole asserts that a file of
// exactly the size one response carries comes back with every byte.
func TestDownloadMavenFile_AtTheCeiling_ComesBackWhole(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, toolutil.MaxDownloadBytes))
	}))
	out, err := DownloadMavenFile(t.Context(), client, MavenDownloadInput{RegistryID: 4, Path: "a.jar"})
	if err != nil || out.SizeBytes != toolutil.MaxDownloadBytes {
		t.Fatalf("DownloadMavenFile() = %d bytes, %v, want the whole file", out.SizeBytes, err)
	}
}

// TestDownloadMavenFile_Refusals_NameTheWayOut asserts that a file GitLab
// does not find is refused with the feature's hint and one over the ceiling
// with the way to download it instead.
func TestDownloadMavenFile_Refusals_NameTheWayOut(t *testing.T) {
	t.Run("not found", func(t *testing.T) {
		client, _ := recordingClient(t, http.StatusNotFound, `{"message":"404 Not found"}`)
		if _, err := DownloadMavenFile(t.Context(), client, MavenDownloadInput{RegistryID: 4, Path: "a.pom"}); err == nil || !strings.Contains(err.Error(), "dependency proxy") {
			t.Errorf("error = %v, want the not found hint", err)
		}
	})
	t.Run("too large", func(t *testing.T) {
		big := bytes.Repeat([]byte("x"), toolutil.MaxDownloadBytes+1)
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(big)
		}))
		if _, err := DownloadMavenFile(t.Context(), client, MavenDownloadInput{RegistryID: 4, Path: "a.jar"}); err == nil || !strings.Contains(err.Error(), "Maven client") {
			t.Errorf("error = %v, want the size hint", err)
		}
	})
}
