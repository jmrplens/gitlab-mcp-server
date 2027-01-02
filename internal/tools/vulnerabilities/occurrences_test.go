// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// occurrences_test.go covers the vulnerabilities of a dependency occurrence:
// the route and the id it sends, the list it publishes, the refusals, the
// caller's context, and the table.
package vulnerabilities

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestListOccurrenceVulnerabilities_Success holds the listing to its route,
// the occurrence it names and the vulnerabilities it publishes.
func TestListOccurrenceVulnerabilities_Success(t *testing.T) {
	var id atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/occurrences/vulnerabilities", func(w http.ResponseWriter, r *http.Request) {
		id.Store(r.URL.Query().Get("id"))
		testutil.RespondJSON(w, http.StatusOK, `[{"occurrence_id":12,"id":42,"name":"CVE-2026-1","url":"https://gitlab.example.com/g/p/-/security/vulnerabilities/42","severity":"high"}]`)
	})
	client := testutil.NewTestClient(t, mux)
	out, err := ListOccurrenceVulnerabilities(t.Context(), client, OccurrenceVulnerabilityListInput{OccurrenceID: 12})
	if err != nil {
		t.Fatalf("ListOccurrenceVulnerabilities() error: %v", err)
	}
	if id.Load() != "12" || out.OccurrenceID != 12 || len(out.Vulnerabilities) != 1 || out.Vulnerabilities[0].Severity != "high" {
		t.Errorf("ListOccurrenceVulnerabilities() = %+v (id %v), want vulnerability 42 of occurrence 12", out, id.Load())
	}
}

// TestListOccurrenceVulnerabilities_None_IsAnEmptyList holds an occurrence
// GitLab answers nothing for to an empty list rather than a null.
func TestListOccurrenceVulnerabilities_None_IsAnEmptyList(t *testing.T) {
	client, _ := countingClient(t, http.StatusOK, `null`)
	out, err := ListOccurrenceVulnerabilities(t.Context(), client, OccurrenceVulnerabilityListInput{OccurrenceID: 12})
	if err != nil || out.Vulnerabilities == nil || len(out.Vulnerabilities) != 0 {
		t.Fatalf("ListOccurrenceVulnerabilities() = %+v, %v; want an empty list", out, err)
	}
}

// TestListOccurrenceVulnerabilities_Errors covers the refusals.
func TestListOccurrenceVulnerabilities_Errors(t *testing.T) {
	tests := []struct {
		name   string
		input  OccurrenceVulnerabilityListInput
		status int
		want   string
	}{
		{name: "no occurrence", want: "occurrence_id"},
		{name: "not found", input: OccurrenceVulnerabilityListInput{OccurrenceID: 12}, status: http.StatusNotFound, want: "dependency occurrence"},
		{name: "forbidden", input: OccurrenceVulnerabilityListInput{OccurrenceID: 12}, status: http.StatusForbidden, want: occurrenceNotFoundHint},
		{name: "server error", input: OccurrenceVulnerabilityListInput{OccurrenceID: 12}, status: http.StatusInternalServerError, want: "vulnerability_occurrence_list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, requests := countingClient(t, tt.status, `{"message":"refused"}`)
			_, err := ListOccurrenceVulnerabilities(t.Context(), client, tt.input)
			assertRefused(t, err, tt.want, tt.status, requests)
		})
	}
}

// TestListOccurrenceVulnerabilities_Context covers the caller's context.
func TestListOccurrenceVulnerabilities_Context(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	if _, err := ListOccurrenceVulnerabilities(ctx, client, OccurrenceVulnerabilityListInput{OccurrenceID: 12}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	counting, requests := countingClient(t, http.StatusOK, `[]`)
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ListOccurrenceVulnerabilities(ended, counting, OccurrenceVulnerabilityListInput{OccurrenceID: 12}); !errors.Is(err, context.Canceled) || requests.Load() != 0 {
		t.Errorf("error = %v after %d requests under an ended context", err, requests.Load())
	}
}

// TestFormatOccurrenceVulnerabilityListMarkdown covers the table and the
// empty answer.
func TestFormatOccurrenceVulnerabilityListMarkdown(t *testing.T) {
	list := FormatOccurrenceVulnerabilityListMarkdown(OccurrenceVulnerabilityListOutput{OccurrenceID: 12, Vulnerabilities: []OccurrenceVulnerabilityOutput{
		{ID: 42, Name: "CVE-2026-1", Severity: "high", URL: "https://gitlab.example.com/v/42"},
		{ID: 43, Name: "CVE-2026-2", Severity: "low"},
	}})
	empty := FormatOccurrenceVulnerabilityListMarkdown(OccurrenceVulnerabilityListOutput{OccurrenceID: 12})
	t.Run("no link", func(t *testing.T) {
		plain := FormatOccurrenceVulnerabilityListMarkdown(OccurrenceVulnerabilityListOutput{OccurrenceID: 12, Vulnerabilities: []OccurrenceVulnerabilityOutput{
			{ID: 43, Name: "CVE-2026-2", Severity: "low"},
		}})
		if strings.Contains(plain, toolutil.HintPreserveLinks) || !strings.Contains(plain, "| 43 | CVE-2026-2 |") {
			t.Errorf("Markdown of a row with no address, want its name and no instruction to keep links:\n%s", plain)
		}
	})
	for name, check := range map[string]struct{ got, want string }{
		"link":  {list, "[CVE-2026-1](https://gitlab.example.com/v/42)"},
		"keeps": {list, toolutil.HintPreserveLinks},
		"hint":  {list, actionVulnGet},
		"empty": {empty, "No vulnerabilities for dependency occurrence 12"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(check.got, check.want) {
				t.Errorf("Markdown lacks %q:\n%s", check.want, check.got)
			}
		})
	}
}
