// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the three renderings of the package format
// actions: the card of a downloaded file, a registry document in a fence no
// backtick in it can close, and a Conan remote's availability.
package packageformats

import (
	"strings"
	"testing"
)

// TestFormatDownloadMarkdown covers the card of a file and of a location.
func TestFormatDownloadMarkdown(t *testing.T) {
	file := FormatDownloadMarkdown(DownloadOutput{FileName: "app.jar", ContentType: "application/java-archive", SizeBytes: 9, ContentBase64: "eA=="})
	for _, want := range []string{"Package File: app.jar", "application/java-archive", "9 bytes", "base64", "package.file_download"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(file, want) {
				t.Errorf("file card lacks %q:\n%s", want, file)
			}
		})
	}
	location := FormatDownloadMarkdown(DownloadOutput{Location: "/api/v4/x?archive=tgz"})
	if !strings.Contains(location, "## Package File\n") || !strings.Contains(location, "archive=tgz") || strings.Contains(location, "base64") {
		t.Errorf("location card = %s", location)
	}
}

// TestFormatDocumentMarkdown covers the fence language each content type
// gets and the fence's length.
func TestFormatDocumentMarkdown(t *testing.T) {
	tests := []struct {
		contentType, lang string
	}{
		{"application/json", "json"}, {"application/xml; charset=utf-8", "xml"}, {"", "text"},
	}
	for _, tt := range tests {
		t.Run(tt.lang, func(t *testing.T) {
			got := FormatDocumentMarkdown(DocumentOutput{Document: "NuGet V2 service index", ContentType: tt.contentType, SizeBytes: 5, Content: "a ``` b"})
			if !strings.Contains(got, "````"+tt.lang) || !strings.Contains(got, "NuGet V2 service index") {
				t.Errorf("document = %s", got)
			}
		})
	}
}

// TestFormatPingMarkdown covers the card of a remote's availability.
func TestFormatPingMarkdown(t *testing.T) {
	got := FormatPingMarkdown(PingOutput{Available: true, Capabilities: "revisions"})
	for _, want := range []string{"Conan Remote", "Available", "revisions", "package.conan_ping"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("ping card lacks %q:\n%s", want, got)
			}
		})
	}
}
