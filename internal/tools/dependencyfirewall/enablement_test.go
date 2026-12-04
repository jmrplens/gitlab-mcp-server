// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// enablement_test.go covers the Dependency Firewall enablement read: its
// route, the answer it maps, the 404 GitLab answers while the feature flag
// is off, the refusals before any request, its context and its Markdown.
package dependencyfirewall

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestGetEnablement_ReadsEachAnswer holds the read to its route and to what
// each answer means.
func TestGetEnablement_ReadsEachAnswer(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		wantEnabled bool
		wantErr     string
	}{
		{name: "on", status: http.StatusOK, body: `{"enabled":true}`, wantEnabled: true},
		{name: "off", status: http.StatusOK, body: `{"enabled":false}`},
		{name: "flag off", status: http.StatusNotFound, body: `{"enabled":false}`, wantErr: EnablementFeatureFlag},
		{name: "server error", status: http.StatusInternalServerError, body: `{"message":"boom"}`, wantErr: "boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var path atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path.Store(r.URL.EscapedPath())
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			out, err := GetEnablement(t.Context(), client, EnablementInput{ProjectID: "g/p"})
			if path.Load() != "/api/v4/projects/g%2Fp/dependency_firewall/enablement" {
				t.Errorf("path = %v, want the enablement route", path.Load())
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want one naming %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if out.ProjectID != "g/p" || out.Enabled != tt.wantEnabled {
				t.Errorf("output = %+v, want enabled %v", out, tt.wantEnabled)
			}
			if md := FormatEnablementMarkdown(out); !strings.Contains(md, ActionEvaluate) {
				t.Errorf("markdown = %s, want the evaluation hinted", md)
			}
		})
	}
}

// TestGetEnablement_RefusesBeforeAnyRequestAndCarriesTheContext covers a
// missing project, a cancelled context and the context the request carries.
func TestGetEnablement_RefusesBeforeAnyRequestAndCarriesTheContext(t *testing.T) {
	var hits atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
	}))
	if _, err := GetEnablement(t.Context(), client, EnablementInput{}); err == nil {
		t.Error("error = nil without project_id, want a refusal")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := GetEnablement(ctx, client, EnablementInput{ProjectID: "5"}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled error = %v, want context.Canceled", err)
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests sent, want none", hits.Load())
	}
	arrivalCtx, arrivalClient := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"enabled":true}`)
	})
	if _, err := GetEnablement(arrivalCtx, arrivalClient, EnablementInput{ProjectID: "5"}); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}
