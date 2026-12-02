// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// evidence_test.go covers the release evidence collection: the POST it
// sends, the confirmation it answers GitLab's 202 with, the arguments it
// refuses before any request, and the hints its refusals carry.
package releases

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

// pathEvidenceV120 is the evidence route of the release v1.2.0 as it reaches
// GitLab.
const pathEvidenceV120 = "/api/v4/projects/42/releases/v1.2.0/evidence"

// TestCreateEvidence_Accepted_ConfirmsTheQueuedCollection asserts the action
// sends one bodiless POST of the evidence route and answers GitLab's 202,
// whose body is the status code alone, with a confirmation naming the
// release.
func TestCreateEvidence_Accepted_ConfirmsTheQueuedCollection(t *testing.T) {
	var requests atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodPost || r.URL.EscapedPath() != pathEvidenceV120 {
			t.Errorf("request = %s %s, want POST %s", r.Method, r.URL.EscapedPath(), pathEvidenceV120)
		}
		if body, _ := io.ReadAll(r.Body); len(body) != 0 {
			t.Errorf("request body = %q, want none", body)
		}
		testutil.RespondJSON(w, http.StatusAccepted, `202`)
	}))

	out, err := CreateEvidence(t.Context(), client, EvidenceCreateInput{ProjectID: "42", TagName: testTagV120})
	if err != nil {
		t.Fatalf("CreateEvidence() error: %v", err)
	}
	if requests.Load() != 1 {
		t.Errorf("requests = %d, want 1", requests.Load())
	}
	if out.Status != "success" || !strings.Contains(out.Message, testTagV120) || !strings.Contains(out.Message, "project 42") {
		t.Errorf("output = %+v, want a success naming %s of project 42", out, testTagV120)
	}
}

// TestCreateEvidence_InvalidArguments_AreRefusedBeforeAnyRequest asserts a
// missing project or tag is refused, naming the parameter, without a request
// reaching GitLab.
func TestCreateEvidence_InvalidArguments_AreRefusedBeforeAnyRequest(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input EvidenceCreateInput
		want  string
	}{
		{"no project", EvidenceCreateInput{TagName: "v1"}, "project_id"},
		{"no tag", EvidenceCreateInput{ProjectID: "42"}, "tag_name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := CreateEvidence(t.Context(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("CreateEvidence() error = %v, want one naming %s", err, tc.want)
			}
		})
	}
}

// TestCreateEvidence_CancelledContext_SendsNothing asserts a call whose
// context has already ended returns at once.
func TestCreateEvidence_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := CreateEvidence(ctx, client, EvidenceCreateInput{ProjectID: "42", TagName: "v1"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("CreateEvidence() error = %v, want context.Canceled", err)
	}
}

// TestCreateEvidence_RequestCarriesTheCallersContext asserts the one request
// the action sends carries the caller's context, so ending the call abandons
// it.
func TestCreateEvidence_RequestCarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusAccepted, `202`)
	})
	_, err := CreateEvidence(ctx, client, EvidenceCreateInput{ProjectID: "42", TagName: "v1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("CreateEvidence() error = %v, want context.Canceled", err)
	}
}

// TestCreateEvidence_Refusals_CarryTheirHint asserts a permission refusal,
// whether GitLab answers it with 403 or 401, names the role, a 404 names the
// tag listing and the editions that mount the route, and any other refusal
// carries neither hint.
func TestCreateEvidence_Refusals_CarryTheirHint(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body       string
		want, deny string
	}{
		{"forbidden", http.StatusForbidden, `{"message":"403 Forbidden"}`, "Developer role", "Premium"},
		{"unauthorized without a token error", http.StatusUnauthorized, `{"message":"401 Unauthorized"}`, "Developer role", "Premium"},
		{"not found", http.StatusNotFound, `{"message":"404 Not found"}`, "release.list", "Developer role"},
		{"server error", http.StatusInternalServerError, `{"message":"boom"}`, "releaseEvidenceCreate", "Developer role"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, tc.body)
			}))
			_, err := CreateEvidence(t.Context(), client, EvidenceCreateInput{ProjectID: "42", TagName: "v1"})
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), tc.deny) {
				t.Errorf("CreateEvidence() error = %v, want it to carry %q and not %q", err, tc.want, tc.deny)
			}
		})
	}
}

// TestRawEvidenceCreate_UnbuildableRequest_IsReturned drives the one way
// NewRequest refuses a request, a path it cannot unescape, which no input
// reaches since the handler escapes every value.
func TestRawEvidenceCreate_UnbuildableRequest_IsReturned(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if err := rawEvidenceCreate(t.Context(), client, "projects/%zz/releases/v1/evidence"); err == nil {
		t.Fatal("rawEvidenceCreate() error = nil, want the refusal of an unescapable path")
	}
}
