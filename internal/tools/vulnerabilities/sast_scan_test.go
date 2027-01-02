// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// sast_scan_test.go covers the SAST scan of one file: the route, the
// endpoint it defaults to and escapes, the body, the scanner's answer passed
// through, the refusals, the caller's context, and the card.
package vulnerabilities

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestScanSAST_Success holds the scan to its route with the default
// endpoint, the body it sends and the answer it relays.
func TestScanSAST_Success(t *testing.T) {
	var path, body atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.Method + " " + r.URL.EscapedPath())
		raw, _ := io.ReadAll(r.Body)
		body.Store(string(raw))
		testutil.RespondJSON(w, http.StatusOK, `{"vulnerabilities":[]}`)
	}))
	out, err := ScanSAST(t.Context(), client, SASTScanInput{ProjectID: "g/p", FilePath: "app.py", Content: "eval(x)"})
	if err != nil {
		t.Fatalf("ScanSAST() error: %v", err)
	}
	if want := "POST /api/v4/projects/g%2Fp/security_scans/sast/scan"; path.Load() != want {
		t.Errorf("request = %v, want %q", path.Load(), want)
	}
	if got := body.Load().(string); got != `{"file_path":"app.py","content":"eval(x)"}` {
		t.Errorf("body = %s", got)
	}
	if out.Result != `{"vulnerabilities":[]}` || out.ContentType != "application/json" || out.FilePath != "app.py" {
		t.Errorf("ScanSAST() = %+v, want the scanner's answer", out)
	}
}

// TestScanSAST_NamedEndpoint_IsSent holds an endpoint the caller named to the
// last segment of the route.
func TestScanSAST_NamedEndpoint_IsSent(t *testing.T) {
	var path atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.URL.EscapedPath())
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	if _, err := ScanSAST(t.Context(), client, SASTScanInput{ProjectID: "42", FilePath: "a", Content: "b", SASTEndpoint: "scan_v2"}); err != nil {
		t.Fatalf("ScanSAST() error: %v", err)
	}
	if want := "/api/v4/projects/42/security_scans/sast/scan_v2"; path.Load() != want {
		t.Errorf("path = %v, want %q", path.Load(), want)
	}
}

// TestScanSAST_Errors covers the refusals before any request and GitLab's.
func TestScanSAST_Errors(t *testing.T) {
	valid := SASTScanInput{ProjectID: "42", FilePath: "a", Content: "b"}
	tests := []struct {
		name   string
		input  SASTScanInput
		status int
		want   string
	}{
		{name: "no project", input: SASTScanInput{FilePath: "a", Content: "b"}, want: "project_id"},
		{name: "no file path", input: SASTScanInput{ProjectID: "42", Content: "b"}, want: "file_path"},
		{name: "no content", input: SASTScanInput{ProjectID: "42", FilePath: "a"}, want: "content"},
		{name: "bad endpoint", input: SASTScanInput{ProjectID: "42", FilePath: "a", Content: "b", SASTEndpoint: "lint"}, want: "must contain"},
		{name: "unauthorized", input: valid, status: http.StatusUnauthorized, want: "Cloud Connector"},
		{name: "forbidden", input: valid, status: http.StatusForbidden, want: "Cloud Connector"},
		{name: "not found", input: valid, status: http.StatusNotFound, want: "Cloud Connector"},
		{name: "server error", input: valid, status: http.StatusInternalServerError, want: "vulnerability_sast_scan"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, requests := countingClient(t, tt.status, `{"message":"refused"}`)
			_, err := ScanSAST(t.Context(), client, tt.input)
			assertRefused(t, err, tt.want, tt.status, requests)
		})
	}
}

// TestScanSAST_TokenRefused_CarriesNoScannerHint verifies that a 401 GitLab
// says is about the token is reported as that alone: what the scanner service
// needs is no remedy for an expired token, and naming it after that verdict
// sends the caller to the wrong place.
func TestScanSAST_TokenRefused_CarriesNoScannerHint(t *testing.T) {
	client, _ := countingClient(t, http.StatusUnauthorized, `{"error":"invalid_token","error_description":"Token is expired. You can either do re-authorization or token refresh."}`)
	_, err := ScanSAST(t.Context(), client, SASTScanInput{ProjectID: "42", FilePath: "a", Content: "b"})
	if err == nil || strings.Contains(err.Error(), "Cloud Connector") {
		t.Errorf("ScanSAST() error = %v, want the refused token and no hint about the scanner", err)
	}
}

// TestScanSAST_Context covers the caller's context.
func TestScanSAST_Context(t *testing.T) {
	input := SASTScanInput{ProjectID: "42", FilePath: "a", Content: "b"}
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	if _, err := ScanSAST(ctx, client, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	counting, requests := countingClient(t, http.StatusOK, `{}`)
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ScanSAST(ended, counting, input); !errors.Is(err, context.Canceled) || requests.Load() != 0 {
		t.Errorf("error = %v after %d requests under an ended context", err, requests.Load())
	}
}

// TestFormatSASTScanMarkdown covers the card, fenced as JSON when the
// scanner answered JSON.
func TestFormatSASTScanMarkdown(t *testing.T) {
	jsonCard := FormatSASTScanMarkdown(SASTScanOutput{FilePath: "app.py", ContentType: "application/json", Result: `{"a":1}`})
	textCard := FormatSASTScanMarkdown(SASTScanOutput{FilePath: "app.py", Result: "ok"})
	for name, check := range map[string]struct{ got, want string }{
		"heading": {jsonCard, "SAST Scan of app.py"},
		"json":    {jsonCard, "```json"},
		"text":    {textCard, "ok"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(check.got, check.want) {
				t.Errorf("card lacks %q:\n%s", check.want, check.got)
			}
		})
	}
}
