// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// flags_test.go covers the AI false positive detection result recorded on a
// vulnerability: the route and body, the created flag GitLab answers with
// 201, the bounds refused before any request, the hint GitLab's refusals
// carry, the caller's context, and the card.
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

// TestUpdateAIDetection_Success covers a new flag (201) and an updated one
// (200), and the body each sends.
func TestUpdateAIDetection_Success(t *testing.T) {
	for name, status := range map[string]int{"created": http.StatusCreated, "updated": http.StatusOK} {
		t.Run(name, func(t *testing.T) {
			var body atomic.Value
			mux := http.NewServeMux()
			mux.HandleFunc("POST /api/v4/vulnerabilities/42/flags/ai_detection", func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				body.Store(string(raw))
				testutil.RespondJSON(w, status, `{"message":"AI detection results updated successfully"}`)
			})
			client := testutil.NewTestClient(t, mux)
			score := int64(0)
			out, err := UpdateAIDetection(t.Context(), client, AIDetectionUpdateInput{VulnerabilityID: "42", ConfidenceScore: &score, Description: "not reachable", Origin: "e2e"})
			if err != nil {
				t.Fatalf("UpdateAIDetection() error: %v", err)
			}
			if got := body.Load().(string); got != `{"confidence_score":0,"description":"not reachable","origin":"e2e"}` {
				t.Errorf("body = %s, want the score (zero included), the description and the origin", got)
			}
			if out.VulnerabilityID != 42 || out.Message == "" || out.Created != (status == http.StatusCreated) {
				t.Errorf("UpdateAIDetection() = %+v, want created=%v", out, status == http.StatusCreated)
			}
		})
	}
}

// TestUpdateAIDetection_TheLargestValuesGitLabTakes_AreSent verifies that the
// two ceilings are themselves accepted and sent whole: a confidence of 100,
// and an origin of 255 characters, counted as characters and not as bytes.
func TestUpdateAIDetection_TheLargestValuesGitLabTakes_AreSent(t *testing.T) {
	var body atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body.Store(string(raw))
		testutil.RespondJSON(w, http.StatusOK, `{"message":"ok"}`)
	}))
	origin := strings.Repeat("ñ", 255)
	input := AIDetectionUpdateInput{VulnerabilityID: "42", ConfidenceScore: new(int64(100)), Description: "d", Origin: origin}
	if _, err := UpdateAIDetection(t.Context(), client, input); err != nil {
		t.Fatalf("UpdateAIDetection() error = %v, want the result sent", err)
	}
	if want := `{"confidence_score":100,"description":"d","origin":"` + origin + `"}`; body.Load() != want {
		t.Errorf("body = %v, want %s", body.Load(), want)
	}
}

// TestUpdateAIDetection_Errors covers the refusals before any request and
// GitLab's.
func TestUpdateAIDetection_Errors(t *testing.T) {
	score, high, low := int64(50), int64(101), int64(-1)
	valid := AIDetectionUpdateInput{VulnerabilityID: "42", ConfidenceScore: &score, Description: "d"}
	tests := []struct {
		name   string
		input  AIDetectionUpdateInput
		status int
		want   string
	}{
		{name: "no vulnerability", input: AIDetectionUpdateInput{ConfidenceScore: &score, Description: "d"}, want: "vulnerability_id"},
		{name: "no score", input: AIDetectionUpdateInput{VulnerabilityID: "42", Description: "d"}, want: "confidence_score"},
		{name: "score too high", input: AIDetectionUpdateInput{VulnerabilityID: "42", ConfidenceScore: &high, Description: "d"}, want: "outside 0 to 100"},
		{name: "score negative", input: AIDetectionUpdateInput{VulnerabilityID: "42", ConfidenceScore: &low, Description: "d"}, want: "outside 0 to 100"},
		{name: "no description", input: AIDetectionUpdateInput{VulnerabilityID: "42", ConfidenceScore: &score}, want: "description"},
		{name: "origin too long", input: AIDetectionUpdateInput{VulnerabilityID: "42", ConfidenceScore: &score, Description: "d", Origin: strings.Repeat("o", 256)}, want: "255"},
		{name: "forbidden", input: valid, status: http.StatusForbidden, want: "Maintainer"},
		{name: "not found", input: valid, status: http.StatusNotFound, want: aiDetectionHint},
		{name: "no finding", input: valid, status: http.StatusBadRequest, want: "no current finding"},
		{name: "server error", input: valid, status: http.StatusInternalServerError, want: "vulnerability_ai_detection_update"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, requests := countingClient(t, tt.status, `{"message":"refused"}`)
			_, err := UpdateAIDetection(t.Context(), client, tt.input)
			assertRefused(t, err, tt.want, tt.status, requests)
		})
	}
}

// TestUpdateAIDetection_Context covers the caller's context: carried by the
// request, and an ended one sending nothing.
func TestUpdateAIDetection_Context(t *testing.T) {
	score := int64(1)
	input := AIDetectionUpdateInput{VulnerabilityID: "42", ConfidenceScore: &score, Description: "d"}
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	if _, err := UpdateAIDetection(ctx, client, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("UpdateAIDetection() error = %v, want context.Canceled", err)
	}
	counting, requests := countingClient(t, http.StatusOK, `{}`)
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := UpdateAIDetection(ended, counting, input); !errors.Is(err, context.Canceled) || requests.Load() != 0 {
		t.Errorf("UpdateAIDetection() under an ended context = %v after %d requests", err, requests.Load())
	}
}

// TestFormatAIDetectionMarkdown covers the card.
func TestFormatAIDetectionMarkdown(t *testing.T) {
	got := FormatAIDetectionMarkdown(AIDetectionOutput{VulnerabilityID: 42, Message: "ok", Created: true})
	for _, want := range []string{"AI Detection Result on Vulnerability 42", "ok", "Created a new flag", actionVulnGet} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
}
