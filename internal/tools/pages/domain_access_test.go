// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// domain_access_test.go covers the Pages domain verification and the Pages
// access check: the route each sends, the answer it maps, a 403 read as the
// answer, the hints, the refusals before any request and the context each
// request carries.
package pages

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestVerifyDomain_PutsTheVerificationAndMapsTheDomain holds the
// verification to its route and to the domain GitLab answered.
func TestVerifyDomain_PutsTheVerificationAndMapsTheDomain(t *testing.T) {
	var method, path atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method.Store(r.Method)
		path.Store(r.URL.EscapedPath())
		testutil.RespondJSON(w, http.StatusOK, pagesActionDomainJSON)
	}))
	out, err := VerifyDomain(t.Context(), client, DomainVerifyInput{ProjectID: "g/p", Domain: "example.com"})
	if err != nil {
		t.Fatalf("VerifyDomain() error: %v", err)
	}
	if method.Load() != http.MethodPut || path.Load() != "/api/v4/projects/g%2Fp/pages/domains/example.com/verify" {
		t.Errorf("request = %v %v, want the domain's verify route", method.Load(), path.Load())
	}
	if out.Domain != "example.com" || !out.Verified || out.VerificationCode != "abc" {
		t.Errorf("output = %+v, want the verified domain", out)
	}
}

// TestCheckAccess_ReadsTheAnswer holds the check to its route, a 200 to
// allowed, a permission 403 to not allowed, and every other refusal to an
// error.
func TestCheckAccess_ReadsTheAnswer(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{name: "allowed", status: http.StatusOK},
		{name: "forbidden", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`},
		{name: "token refused with 403", status: http.StatusForbidden, body: `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token.","scope":"api"}`, wantErr: opPagesAccess},
		{name: "refused with a plain 401", status: http.StatusUnauthorized, body: `{"message":"401 Unauthorized"}`, wantErr: opPagesAccess},
		{name: "not found", status: http.StatusNotFound, body: `{"message":"404 Project Not Found"}`, wantErr: "project.get"},
		{name: "server error", status: http.StatusInternalServerError, body: `{"message":"boom"}`, wantErr: "boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var path atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path.Store(r.URL.EscapedPath())
				if tt.body == "" {
					w.WriteHeader(tt.status)
					return
				}
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			out, err := CheckAccess(t.Context(), client, AccessInput{ProjectID: "g/p"})
			if path.Load() != "/api/v4/projects/g%2Fp/pages_access" {
				t.Errorf("path = %v, want the pages_access route", path.Load())
			}
			assertAccessAnswer(t, out, err, tt.wantErr, tt.status == http.StatusOK)
		})
	}
}

// assertAccessAnswer holds an access check to the error it should name, or
// to the answer and its Markdown.
func assertAccessAnswer(t *testing.T, out AccessOutput, err error, wantErr string, wantAllowed bool) {
	t.Helper()
	if wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("error = %v, want one naming %q", err, wantErr)
		}
		return
	}
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if out.Allowed != wantAllowed || out.ProjectID != "g/p" {
		t.Errorf("output = %+v, want allowed %v", out, wantAllowed)
	}
	if md := FormatAccessMarkdown(out); !strings.Contains(md, "Pages Access") {
		t.Errorf("markdown = %s", md)
	}
}

// TestDomainAccess_Refusals covers the verification's hints and the inputs
// both refuse before any request.
func TestDomainAccess_Refusals(t *testing.T) {
	for status, wantHint := range map[int]bool{
		http.StatusNotFound:            true,
		http.StatusForbidden:           true,
		http.StatusUnprocessableEntity: true,
		http.StatusInternalServerError: false,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, status, `{"message":"refused"}`)
			}))
			_, err := VerifyDomain(t.Context(), client, DomainVerifyInput{ProjectID: "5", Domain: "example.com"})
			if err == nil {
				t.Fatalf("status %d: error = nil", status)
			}
			if got := strings.Contains(err.Error(), "TXT record"); got != wantHint {
				t.Errorf("status %d: error = %v, hint present %v, want %v", status, err, got, wantHint)
			}
		})
	}
	refused := map[string]func(context.Context) error{}
	var hits atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
	}))
	refused["verify without project"] = func(ctx context.Context) error {
		_, err := VerifyDomain(ctx, client, DomainVerifyInput{Domain: "example.com"})
		return err
	}
	refused["verify without domain"] = func(ctx context.Context) error {
		_, err := VerifyDomain(ctx, client, DomainVerifyInput{ProjectID: "5"})
		return err
	}
	refused["access without project"] = func(ctx context.Context) error {
		_, err := CheckAccess(ctx, client, AccessInput{})
		return err
	}
	for name, call := range refused {
		t.Run(name, func(t *testing.T) {
			if err := call(t.Context()); err == nil {
				t.Fatal("error = nil, want a refusal")
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := call(ctx); !errors.Is(err, context.Canceled) {
				t.Errorf("cancelled error = %v, want context.Canceled", err)
			}
		})
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests sent, want none", hits.Load())
	}
}

// TestDomainAccess_RequestThatCannotBeBuilt_ReturnsTheError holds both
// requests to the failure that refuses them before they are sent.
func TestDomainAccess_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	t.Run("verify", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := VerifyDomain(t.Context(), client, DomainVerifyInput{ProjectID: "5", Domain: "example.com"})
		refused.AssertOnly(t, err, http.MethodPut, "/api/v4/projects/5/pages/domains/example%2Ecom/verify")
	})
	t.Run("access", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := CheckAccess(t.Context(), client, AccessInput{ProjectID: "5"})
		refused.AssertOnly(t, err, http.MethodGet, "/api/v4/projects/5/pages_access")
	})
}

// TestVerifyDomain_UndecodableCapture_IsReported holds the verification to
// reporting a domain the captured body cannot hold rather than publishing it
// without what client-go leaves out.
func TestVerifyDomain_UndecodableCapture_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"domain":"example.com","certificate_expiration":"soon"}`)
	}))
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "verify", Call: func() error {
			_, err := VerifyDomain(t.Context(), client, DomainVerifyInput{ProjectID: "5", Domain: "example.com"})
			return err
		}},
	})
}

// TestDomainAccess_CarryTheCallersContext holds both requests to the
// handler's context.
func TestDomainAccess_CarryTheCallersContext(t *testing.T) {
	calls := map[string]func(*testing.T) error{
		"verify": func(t *testing.T) error {
			t.Helper()
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, pagesActionDomainJSON)
			})
			_, err := VerifyDomain(ctx, client, DomainVerifyInput{ProjectID: "5", Domain: "example.com"})
			return err
		},
		"access": func(t *testing.T) error {
			t.Helper()
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			})
			_, err := CheckAccess(ctx, client, AccessInput{ProjectID: "5"})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			if err := call(t); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}
