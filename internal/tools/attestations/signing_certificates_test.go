// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// signing_certificates_test.go covers the signing certificate listing: its
// route and pagination, the certificates it maps, the hint a refusal
// carries, the refusals before any request, its context and its Markdown.
package attestations

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// signingCertificatesJSON is one certificate GitLab serves, and a null entry
// the listing skips.
const signingCertificatesJSON = `[{"id":3,"certificate":"-----BEGIN CERTIFICATE-----\nMII\n-----END CERTIFICATE-----","active":true,` +
	`"expires_at":"2027-01-01T00:00:00Z","created_at":"2026-12-01T00:00:00Z"},null]`

// TestListSigningCertificates_MapsThePage holds the listing to its route and
// page, and to the certificate it maps.
func TestListSigningCertificates_MapsThePage(t *testing.T) {
	var path, query atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.URL.EscapedPath())
		query.Store(r.URL.RawQuery)
		testutil.RespondJSON(w, http.StatusOK, signingCertificatesJSON)
	}))
	out, err := ListSigningCertificates(t.Context(), client, SigningCertificateListInput{ProjectID: "g/p", Page: 2, PerPage: 5})
	if err != nil {
		t.Fatalf("ListSigningCertificates() error: %v", err)
	}
	if path.Load() != "/api/v4/projects/g%2Fp/attestations/signing_certificates" || query.Load() != "page=2&per_page=5" {
		t.Errorf("request = %v?%v, want the signing certificates route on page 2", path.Load(), query.Load())
	}
	if len(out.Certificates) != 1 || out.Certificates[0].ID != 3 || !out.Certificates[0].Active || out.Certificates[0].ExpiresAt != "2027-01-01T00:00:00Z" ||
		!strings.Contains(out.Certificates[0].Certificate, "BEGIN CERTIFICATE") {
		t.Errorf("certificates = %+v, want certificate 3", out.Certificates)
	}
	md := FormatSigningCertificateListMarkdown(out)
	if !strings.Contains(md, "Signing Certificates") || strings.Contains(md, "BEGIN CERTIFICATE") {
		t.Errorf("markdown = %s, want the table without the PEM body", md)
	}
	if empty := FormatSigningCertificateListMarkdown(SigningCertificateListOutput{}); !strings.Contains(empty, "signing certificates") {
		t.Errorf("empty markdown = %s", empty)
	}
}

// TestListSigningCertificates_Refusals covers the hint a refusal carries, an
// error that is not one, the inputs refused before any request and the
// context the request carries.
func TestListSigningCertificates_Refusals(t *testing.T) {
	if !strings.Contains(hintSigningCertificates, FeatureFlag) || !strings.Contains(hintSigningCertificates, "admin.feature_set") || strings.Contains(hintSigningCertificates, "Ultimate") {
		t.Errorf("hint = %q, want it to name %s and admin.feature_set and no license", hintSigningCertificates, FeatureFlag)
	}
	for status, wantHint := range map[int]bool{http.StatusNotFound: true, http.StatusForbidden: true, http.StatusInternalServerError: false} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, status, `{"message":"refused"}`)
			}))
			_, err := ListSigningCertificates(t.Context(), client, SigningCertificateListInput{ProjectID: "5"})
			if err == nil {
				t.Fatalf("status %d: error = nil", status)
			}
			if got := strings.Contains(err.Error(), FeatureFlag); got != wantHint {
				t.Errorf("status %d: error = %v, hint present %v, want %v", status, err, got, wantHint)
			}
		})
	}
	var hits atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
	}))
	if _, err := ListSigningCertificates(t.Context(), client, SigningCertificateListInput{}); err == nil {
		t.Error("error = nil without project_id, want a refusal")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ListSigningCertificates(ctx, client, SigningCertificateListInput{ProjectID: "5"}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled error = %v, want context.Canceled", err)
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests sent, want none", hits.Load())
	}
	arrivalCtx, arrivalClient := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	if _, err := ListSigningCertificates(arrivalCtx, arrivalClient, SigningCertificateListInput{ProjectID: "5"}); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}
