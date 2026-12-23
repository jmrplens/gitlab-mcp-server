// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// web_commit_key_test.go covers the read of the web commit signing key, GET
// /web_commits/public_key: the route it sends, the key it answers with, the
// hints its two documented refusals carry, the context the request carries,
// and the card it renders.
package commits

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestGetWebCommitPublicKey_Success_AnswersTheKey holds the read to the route
// GitLab mounts and to the key it answers.
func TestGetWebCommitPublicKey_Success_AnswersTheKey(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/web_commits/public_key", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"public_key":"ssh-ed25519 AAAAC3Nz key"}`)
	})
	client := testutil.NewTestClient(t, mux)
	out, err := GetWebCommitPublicKey(t.Context(), client, WebCommitPublicKeyInput{})
	if err != nil {
		t.Fatalf("GetWebCommitPublicKey() error: %v", err)
	}
	if out.PublicKey != "ssh-ed25519 AAAAC3Nz key" {
		t.Errorf("PublicKey = %q, want the key GitLab answered", out.PublicKey)
	}
}

// TestGetWebCommitPublicKey_Refusals_NameTheCause holds each refusal to the
// hint that explains it: no signing key configured (404), Gitaly unreachable
// (503), and any other refusal without either.
func TestGetWebCommitPublicKey_Refusals_NameTheCause(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		wantText string
		notText  []string
	}{
		{"no signing key", http.StatusNotFound, "signing key", nil},
		{"gitaly unavailable", http.StatusServiceUnavailable, "Gitaly", nil},
		{"other refusal", http.StatusInternalServerError, opWebCommitPublicKey, []string{"signing key for Gitaly", "could not reach Gitaly"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
			}))
			_, err := GetWebCommitPublicKey(t.Context(), client, WebCommitPublicKeyInput{})
			if err == nil || !strings.Contains(err.Error(), tc.wantText) {
				t.Fatalf("GetWebCommitPublicKey() error = %v, want one naming %q", err, tc.wantText)
			}
			for _, not := range tc.notText {
				if strings.Contains(err.Error(), not) {
					t.Errorf("GetWebCommitPublicKey() error = %v, want no %q", err, not)
				}
			}
		})
	}
}

// TestGetWebCommitPublicKey_CancelledContext_SendsNothing holds a call whose
// context has already ended to returning at once.
func TestGetWebCommitPublicKey_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := GetWebCommitPublicKey(ctx, client, WebCommitPublicKeyInput{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("GetWebCommitPublicKey() error = %v, want context.Canceled", err)
	}
}

// TestGetWebCommitPublicKey_CarriesTheCallersContext holds the request to the
// handler's context.
func TestGetWebCommitPublicKey_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"public_key":"k"}`)
	})
	if _, err := GetWebCommitPublicKey(ctx, client, WebCommitPublicKeyInput{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("GetWebCommitPublicKey() error = %v, want context.Canceled", err)
	}
}

// TestGetWebCommitPublicKey_RequestNotBuilt_ReturnsTheErrorAndSendsNothing
// holds the read to the error client-go reports when it cannot build the
// request, under its own operation, rather than answering an empty key.
func TestGetWebCommitPublicKey_RequestNotBuilt_ReturnsTheErrorAndSendsNothing(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := GetWebCommitPublicKey(t.Context(), client, WebCommitPublicKeyInput{})
	refused.AssertOnly(t, err, http.MethodGet, "/api/v4/web_commits/public_key")
	if err != nil && !strings.HasPrefix(err.Error(), opWebCommitPublicKey+": ") {
		t.Errorf("error = %v, want it reported under %s", err, opWebCommitPublicKey)
	}
}

// TestFormatWebCommitPublicKeyMarkdown asserts the card carries the key as a
// code span and points at the commit signature read.
func TestFormatWebCommitPublicKeyMarkdown(t *testing.T) {
	md := FormatWebCommitPublicKeyMarkdown(WebCommitPublicKeyOutput{PublicKey: "ssh-ed25519 AAAA`x"})
	for _, want := range []string{"## Web Commit Signing Key", "ssh-ed25519 AAAA`x", actionCommitSignature} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown lacks %q:\n%s", want, md)
			}
		})
	}
}
