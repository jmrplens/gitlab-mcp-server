// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// create_from_finding_test.go covers the creation of a vulnerability from a
// finding: the POST it sends, the vulnerability it maps, the hints its
// refusals carry, the refusals before any request and its Markdown.
package vulnerabilities

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// createdVulnerabilityJSON is GitLab's answer to a creation, the
// API::Entities::Vulnerability of a vulnerability made from finding 3.
const createdVulnerabilityJSON = `{
  "id": 42, "title": "SQL injection", "description": "Unsanitized input", "state": "detected",
  "severity": "high", "report_type": "sast",
  "project": {"id": 5, "path_with_namespace": "g/p", "web_url": "https://gitlab.example.com/g/p"},
  "project_default_branch": "main", "resolved_on_default_branch": false, "author_id": 1,
  "created_at": "2026-12-01T10:00:00Z", "updated_at": "2026-12-01T10:00:00Z",
  "finding": {"id": 3, "uuid": "5f2c0b1e-0000-4000-8000-000000000003", "name": "SQL injection", "report_type": "sast", "severity": "high"}
}`

// TestCreateFromFinding_SendsTheFindingAndMapsTheVulnerability holds the
// action to the POST of the project's vulnerabilities with the finding's ID
// in the body, and to the vulnerability GitLab answers.
func TestCreateFromFinding_SendsTheFindingAndMapsTheVulnerability(t *testing.T) {
	var path, method string
	var body map[string]any
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, method = r.URL.EscapedPath(), r.Method
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		testutil.RespondJSON(w, http.StatusCreated, createdVulnerabilityJSON)
	}))
	out, err := CreateFromFinding(t.Context(), client, CreateFromFindingInput{ProjectID: "g/p", FindingID: 3})
	if err != nil {
		t.Fatalf("CreateFromFinding() error = %v", err)
	}
	if method != http.MethodPost || path != "/api/v4/projects/g%2Fp/vulnerabilities" || body["finding_id"] != float64(3) {
		t.Errorf("request = %s %s %v, want the POST of finding_id 3", method, path, body)
	}
	if out.ID != 42 || out.State != "detected" || out.ProjectPath != "g/p" || out.Finding == nil || out.Finding.ID != 3 ||
		out.WebURL != "https://gitlab.example.com/g/p/-/security/vulnerabilities/42" || out.CreatedAt == "" {
		t.Errorf("output = %+v, want vulnerability 42 of g/p made from finding 3", out)
	}
}

// TestCreateFromFinding_Refusals_CarryTheirHint covers what each refusal
// says: the 400 of a finding that has a vulnerability, a permission refusal,
// and any other answer.
func TestCreateFromFinding_Refusals_CarryTheirHint(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{name: "finding attached", status: http.StatusBadRequest, body: `{"message":"finding is not found or is already attached to a vulnerability"}`, want: "report ingestion stores every finding"},
		{name: "forbidden", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, want: "Security Manager"},
		{name: "server error", status: http.StatusInternalServerError, body: `{"message":"boom"}`, want: "vulnerability_create_from_finding"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := CreateFromFinding(t.Context(), client, CreateFromFindingInput{ProjectID: "5", FindingID: 3})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to say %q", err, tt.want)
			}
		})
	}
}

// TestCreateFromFinding_RefusesBeforeAnyRequest covers the inputs refused
// before anything is sent.
func TestCreateFromFinding_RefusesBeforeAnyRequest(t *testing.T) {
	var hits atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		testutil.RespondJSON(w, http.StatusCreated, createdVulnerabilityJSON)
	}))
	tests := []struct {
		name  string
		input CreateFromFindingInput
	}{
		{name: "no project", input: CreateFromFindingInput{FindingID: 3}},
		{name: "no finding", input: CreateFromFindingInput{ProjectID: "5"}},
		{name: "negative finding", input: CreateFromFindingInput{ProjectID: "5", FindingID: -1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := CreateFromFinding(t.Context(), client, tt.input); err == nil {
				t.Fatal("error = nil, want a refusal")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := CreateFromFinding(ctx, client, CreateFromFindingInput{ProjectID: "5", FindingID: 3}); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests sent, want none", hits.Load())
	}
}

// TestCreateFromFinding_CarriesTheCallersContext holds the request to the
// handler's context.
func TestCreateFromFinding_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, createdVulnerabilityJSON)
	})
	if _, err := CreateFromFinding(ctx, client, CreateFromFindingInput{ProjectID: "5", FindingID: 3}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestCreatedVulnerabilityOutput_WithoutProjectOrFinding maps a vulnerability
// GitLab sent without its project or finding, and no vulnerability at all.
func TestCreatedVulnerabilityOutput_WithoutProjectOrFinding(t *testing.T) {
	if out := createdVulnerabilityOutput(nil); out.ID != 0 {
		t.Errorf("createdVulnerabilityOutput(nil) = %+v, want the zero output", out)
	}
}

// TestCreatedVulnerabilityOutput_WebURL_NeedsTheProjectAndTheID verifies that
// the page of a vulnerability is built only from an answer holding both halves
// of it: without the project's page or without an ID, the address would name a
// page that does not exist.
func TestCreatedVulnerabilityOutput_WebURL_NeedsTheProjectAndTheID(t *testing.T) {
	const page = "https://gitlab.example.com/g/p"
	for _, tt := range []struct {
		name, projectURL string
		id               int64
		want             string
	}{
		{"both", page + "/", 42, page + "/-/security/vulnerabilities/42"},
		{"no project page", "", 42, ""},
		{"no ID", page, 0, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out := createdVulnerabilityOutput(&gl.ProjectVulnerability{ID: tt.id, Project: &gl.Project{WebURL: tt.projectURL}})
			if out.WebURL != tt.want {
				t.Errorf("WebURL = %q, want %q", out.WebURL, tt.want)
			}
		})
	}
}

// TestFormatCreateFromFindingMarkdown renders the vulnerability with its link
// and finding, and escapes what GitLab authored; one GitLab answered without
// its finding has no Finding section.
func TestFormatCreateFromFindingMarkdown(t *testing.T) {
	t.Run("no finding", func(t *testing.T) {
		got := FormatCreateFromFindingMarkdown(CreateFromFindingOutput{ID: 42, Title: "XSS", State: "detected"})
		if strings.Contains(got, "Finding") || !strings.Contains(got, "## Vulnerability 42 Created") {
			t.Errorf("markdown of a vulnerability with no finding, want its card alone:\n%s", got)
		}
	})
	out := CreateFromFindingOutput{
		ID: 42, Title: "SQL | injection", State: "detected", Severity: "high", ReportType: "sast", ProjectPath: "g/p",
		WebURL: "https://gitlab.example.com/g/p/-/security/vulnerabilities/42", Description: "line one\nline two",
		Finding: &CreatedFindingOutput{ID: 3, UUID: "u-3", Name: "SQL injection", ReportType: "sast"},
	}
	md := FormatCreateFromFindingMarkdown(out)
	for _, want := range []string{"## Vulnerability 42 Created", "vulnerabilities/42", "SQL &#124; injection", "### Finding", "u-3", "vulnerability.list"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown lacks %q:\n%s", want, md)
			}
		})
	}
}
