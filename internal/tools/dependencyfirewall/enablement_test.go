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
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// enablementPathWant is where the enablement read is sent for project g/p.
const enablementPathWant = "/api/v4/projects/g%2Fp/dependency_firewall/enablement"

// enablementAnswering returns a client whose mock answers the status and
// body given, and the path the read was sent to.
func enablementAnswering(t *testing.T, status int, body string) (*gitlab.Client, *atomic.Value) {
	t.Helper()
	var path atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.URL.EscapedPath())
		testutil.RespondJSON(w, status, body)
	}))
	return client, &path
}

// TestGetEnablement_Refusals_NameTheFlagOnlyForTheRoutesOwn404 holds what a
// refused read says. Of the 404s, only the route's own, which carries its
// entity, names the feature flag; a project GitLab does not find and a route
// it does not mount answer a 404 without it, and name the project instead.
func TestGetEnablement_Refusals_NameTheFlagOnlyForTheRoutesOwn404(t *testing.T) {
	tests := []struct {
		name          string
		status        int
		body          string
		want, notWant string
	}{
		{name: "flag off", status: http.StatusNotFound, body: `{"enabled":false}`, want: FeatureFlag},
		{name: "flag off says the entity", status: http.StatusNotFound, body: `{"enabled":false}`, want: EnablementEntityAnswer},
		{name: "project not found", status: http.StatusNotFound, body: `{"message":"404 Project Not Found"}`, want: "project.get", notWant: FeatureFlag},
		{name: "route not mounted", status: http.StatusNotFound, body: `{"error":"404 Not Found"}`, want: "does not serve the route", notWant: FeatureFlag},
		{name: "empty 404", status: http.StatusNotFound, body: ``, want: "project.get", notWant: FeatureFlag},
		{name: "server error", status: http.StatusInternalServerError, body: `{"message":"boom"}`, want: "boom", notWant: FeatureFlag},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, path := enablementAnswering(t, tt.status, tt.body)
			_, err := GetEnablement(t.Context(), client, EnablementInput{ProjectID: "g/p"})
			if path.Load() != enablementPathWant {
				t.Errorf("path = %v, want the enablement route", path.Load())
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
			if tt.notWant != "" && strings.Contains(err.Error(), tt.notWant) {
				t.Errorf("error = %v, want it not to name %q", err, tt.notWant)
			}
		})
	}
}

// TestGetEnablement_ReadsEachAnswer holds the read to its route and to what
// each answer means.
func TestGetEnablement_ReadsEachAnswer(t *testing.T) {
	tests := []struct {
		name string
		body string
		want EnablementOutput
		card string
	}{
		{name: "on before 19.7", body: `{"enabled":true}`, want: EnablementOutput{ProjectID: "g/p", Enabled: true}, card: "Enabled"},
		{
			name: "on with its fallback", body: `{"enabled":true,"unreachable_fallback":"warn","expires_at":"2026-12-20T10:00:00Z"}`,
			want: EnablementOutput{ProjectID: "g/p", Enabled: true, UnreachableFallback: "warn", ExpiresAt: "2026-12-20T10:00:00Z"}, card: "warn",
		},
		{name: "off", body: `{"enabled":false}`, want: EnablementOutput{ProjectID: "g/p"}, card: "Enabled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, path := enablementAnswering(t, http.StatusOK, tt.body)
			out, err := GetEnablement(t.Context(), client, EnablementInput{ProjectID: "g/p"})
			if path.Load() != enablementPathWant {
				t.Errorf("path = %v, want the enablement route", path.Load())
			}
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if !reflect.DeepEqual(out, tt.want) {
				t.Errorf("output = %+v, want %+v", out, tt.want)
			}
			if md := FormatEnablementMarkdown(out); !strings.Contains(md, ActionEvaluate) || !strings.Contains(md, tt.card) {
				t.Errorf("markdown = %s, want %q and the evaluation hinted", md, tt.card)
			}
		})
	}
}

// TestGetEnablement_RequestThatCannotBeBuilt_ReturnsTheError holds the read
// to the failure that refuses its request before it is sent.
func TestGetEnablement_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := GetEnablement(t.Context(), client, EnablementInput{ProjectID: "5"})
	refused.AssertOnly(t, err, http.MethodGet, "/api/v4/projects/5/dependency_firewall/enablement")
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
