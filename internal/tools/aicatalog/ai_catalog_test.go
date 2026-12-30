// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// ai_catalog_test.go covers the seed of the AI catalog's external agents:
// the route it sends, the message it publishes, the hints of GitLab's
// refusals, a request that cannot be built, an ended context and the context
// the request carries.
package aicatalog

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestSeedExternalAgents_SendsThePostAndPublishesTheMessage holds the seed
// to its method and route and to the message GitLab answered.
func TestSeedExternalAgents_SendsThePostAndPublishesTheMessage(t *testing.T) {
	var method, path atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method.Store(r.Method)
		path.Store(r.URL.Path)
		testutil.RespondJSON(w, http.StatusCreated, `{"message":"External agents seeded successfully"}`)
	}))
	out, err := SeedExternalAgents(t.Context(), client, SeedInput{})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if method.Load() != http.MethodPost || path.Load() != "/api/v4/admin/ai_catalog/seed_external_agents" {
		t.Errorf("request = %v %v", method.Load(), path.Load())
	}
	if out.Message != "External agents seeded successfully" {
		t.Errorf("message = %q", out.Message)
	}
	if md := FormatSeedMarkdown(out); !strings.Contains(md, "External agents seeded successfully") {
		t.Errorf("markdown = %s", md)
	}
}

// TestSeedExternalAgents_Refusals_CarryTheirHints holds GitLab's 422, 404,
// 403 and 401 to the way out each names, and a status no hint is about to
// GitLab's message alone.
func TestSeedExternalAgents_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{status: http.StatusUnprocessableEntity, want: "could not seed"},
		{status: http.StatusNotFound, want: "Enterprise Edition"},
		{status: http.StatusForbidden, want: "administrator"},
		{status: http.StatusUnauthorized, want: "administrator"},
		{status: http.StatusConflict, want: "refused"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			if _, err := SeedExternalAgents(t.Context(), client, SeedInput{}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestSeedExternalAgents_RequestNotBuilt_EndsTheSeed holds the seed to a
// request that could not be built: it ends in that failure under its own
// operation, having asked for that one request.
func TestSeedExternalAgents_RequestNotBuilt_EndsTheSeed(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := SeedExternalAgents(t.Context(), client, SeedInput{})
	refused.AssertOnly(t, err, http.MethodPost, "/api/v4/admin/ai_catalog/seed_external_agents")
	if err == nil || !strings.HasPrefix(err.Error(), opSeed+":") {
		t.Errorf("error = %v, want one under %s", err, opSeed)
	}
}

// TestSeedExternalAgents_EndedContext_SendsNothing holds an ended context to
// its own error, with no operation around it, before any request.
func TestSeedExternalAgents_EndedContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := SeedExternalAgents(testutil.CancelledCtx(t), client, SeedInput{}); err == nil || err.Error() != context.Canceled.Error() {
		t.Errorf("error = %v, want %v and nothing around it", err, context.Canceled)
	}
}

// TestSeedExternalAgents_CarriesTheCallersContext proves the seed hands its
// context to the request it sends.
func TestSeedExternalAgents_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{}`)
	})
	if _, err := SeedExternalAgents(ctx, client, SeedInput{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
