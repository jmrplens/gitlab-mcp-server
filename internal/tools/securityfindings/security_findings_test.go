// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// security_findings_test.go contains unit tests for GitLab security finding
// operations. Tests use httptest to mock the GitLab Security Findings API.
package securityfindings

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/graphqlschema"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Sample GraphQL response payloads.

// sampleFindingNode gives every field a value no other field of the node
// carries: the end line differs from the start line, the vulnerability's state
// differs from the finding's, and the blob path differs from the file. A
// converter that reads a neighbour's key is invisible against a fixture where
// two fields agree, which is what this one is shaped to prevent.
const sampleFindingNode = `{
  "uuid": "550e8400-e29b-41d4-a716-446655440001",
  "title": "Potential XSS in template",
  "severity": "HIGH",
  "reportType": "SAST",
  "scanner": {
    "id": "gid://gitlab/Vulnerabilities::Scanner/9",
    "name": "Semgrep",
    "vendor": "GitLab",
    "externalId": "semgrep-sast"
  },
  "description": "User input is rendered without escaping.",
  "solution": "Use textContent instead of innerHTML.",
  "identifiers": [
    {"name": "CWE-79", "externalType": "CWE", "externalId": "79", "url": "https://cwe.mitre.org/data/definitions/79.html"},
    {"name": "OWASP A7:2017", "externalType": "OWASP", "externalId": "A7-2017", "url": ""}
  ],
  "location": {
    "file": "src/app.js",
    "startLine": "42",
    "endLine": "57",
    "blobPath": "/-/blob/main/src/app.js"
  },
  "state": "DETECTED",
  "evidence": {
    "summary": "element.innerHTML = userInput;",
    "source": {"name": "Semgrep rule js.xss", "url": "https://semgrep.dev/r/js.xss"}
  },
  "vulnerability": {
    "id": "gid://gitlab/Vulnerability/12345",
    "state": "CONFIRMED"
  }
}`

// graphqlMux wraps testutil.GraphQLHandler and registers it on /api/graphql.
func graphqlMux(handlers map[string]http.HandlerFunc) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/api/graphql", testutil.GraphQLHandler(handlers))
	return mux
}

// List tests.

// TestList_Success verifies that listing security findings returns the
// expected items when the GraphQL API responds with valid finding data.
func TestList_Success(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": {
						"securityReportFindings": {
							"nodes": [`+sampleFindingNode+`],
							"pageInfo": {
								"hasNextPage": true,
								"hasPreviousPage": false,
								"endCursor": "cursor-end",
								"startCursor": "cursor-start"
							}
						}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := List(context.Background(), client, ListInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "123",
	})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	if len(out.Findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(out.Findings))
	}
	assertSampleSecurityFinding(t, out.Findings[0])
	assertSecurityFindingPagination(t, out)
}

// assertSampleSecurityFinding compares the whole converted finding rather than
// the few fields a caller is most likely to read. Description and solution,
// the two line numbers, the scanner's vendor, the blob path, an identifier's
// type and id, and the vulnerability's state were all unasserted, and each one
// could be swapped for its neighbor with the suite still green.
func assertSampleSecurityFinding(t *testing.T, finding FindingItem) {
	t.Helper()
	want := FindingItem{
		UUID:        "550e8400-e29b-41d4-a716-446655440001",
		Title:       "Potential XSS in template",
		Severity:    "HIGH",
		ReportType:  "SAST",
		Scanner:     &ScannerItem{ID: "gid://gitlab/Vulnerabilities::Scanner/9", Name: "Semgrep", Vendor: "GitLab", ExternalID: "semgrep-sast"},
		Description: "User input is rendered without escaping.",
		Solution:    "Use textContent instead of innerHTML.",
		Identifiers: []IdentifierItem{
			{Name: "CWE-79", ExternalType: "CWE", ExternalID: "79", URL: "https://cwe.mitre.org/data/definitions/79.html"},
			{Name: "OWASP A7:2017", ExternalType: "OWASP", ExternalID: "A7-2017"},
		},
		Location:  &LocationItem{File: "src/app.js", StartLine: 42, EndLine: 57, BlobPath: "/-/blob/main/src/app.js"},
		State:     "DETECTED",
		Evidence:  &EvidenceItem{Summary: "element.innerHTML = userInput;", Source: "Semgrep rule js.xss", SourceURL: "https://semgrep.dev/r/js.xss"},
		VulnID:    "gid://gitlab/Vulnerability/12345",
		VulnState: "CONFIRMED",
	}
	if !reflect.DeepEqual(finding, want) {
		t.Errorf("finding = %s\nwant: %s", formatFinding(finding), formatFinding(want))
	}
}

// formatFinding spells a finding out with its pointer members followed, since
// %+v on the struct prints the addresses of the scanner, location and evidence
// rather than what a failing comparison needs to show.
func formatFinding(f FindingItem) string {
	return fmt.Sprintf("%+v scanner=%+v location=%+v evidence=%+v", f, f.Scanner, f.Location, f.Evidence)
}

// assertSecurityFindingPagination compares the whole pageInfo block. The
// fixture gives its two flags opposite values and its two cursors different
// text, so a block filled from the wrong half of the response is a failure
// rather than a pair of assertions that happen to agree.
func assertSecurityFindingPagination(t *testing.T, out ListOutput) {
	t.Helper()
	want := toolutil.GraphQLPaginationOutput{
		HasNextPage: true,
		EndCursor:   "cursor-end",
		StartCursor: "cursor-start",
	}
	if out.Pagination != want {
		t.Errorf("Pagination = %+v, want %+v", out.Pagination, want)
	}
}

// TestList_EmptyProjectPath verifies that listing security findings returns
// a validation error when the required project_path parameter is missing.
func TestList_EmptyProjectPath(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := List(context.Background(), client, ListInput{
		PipelineIID: "123",
	})
	if err == nil {
		t.Fatal("expected error for empty project_path, got nil")
	}
}

// TestList_EmptyPipelineIID verifies that listing security findings returns
// a validation error when the required pipeline_iid parameter is missing.
func TestList_EmptyPipelineIID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := List(context.Background(), client, ListInput{
		ProjectPath: "my-group/my-project",
	})
	if err == nil {
		t.Fatal("expected error for empty pipeline_iid, got nil")
	}
}

// TestList_WithFilters verifies that the severity, scanner, report_type,
// state and sort filters are correctly forwarded to the GraphQL API when
// listing security findings.
func TestList_WithFilters(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, r *http.Request) {
			vars, err := testutil.ParseGraphQLVariables(r)
			if err != nil {
				t.Fatalf("ParseGraphQLVariables error: %v", err)
			}
			if vars["projectPath"] != "my-group/my-project" {
				t.Errorf("projectPath = %v, want my-group/my-project", vars["projectPath"])
			}
			if vars["pipelineIID"] != "456" {
				t.Errorf("pipelineIID = %v, want 456", vars["pipelineIID"])
			}
			for _, key := range []string{"severity", "scanner", "reportType", "state", "sort"} {
				t.Run(key, func(t *testing.T) {
					if _, ok := vars[key]; !ok {
						t.Errorf("GraphQL variables missing %q", key)
					}
				})
			}
			assertLowercasedOnTheWire(t, vars)
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": {
						"securityReportFindings": {
							"nodes": [],
							"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""}
						}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := List(context.Background(), client, ListInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "456",
		Severity:    []string{"HIGH", "CRITICAL"},
		Scanner:     []string{"semgrep-sast"},
		ReportType:  []string{"SAST"},
		State:       []string{"DETECTED"},
		Sort:        "severity_desc",
	})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(out.Findings) != 0 {
		t.Errorf("expected 0 findings, got %d", len(out.Findings))
	}
}

// TestList_UnsetFiltersAreLeftOffTheWire verifies that a filter the caller did
// not name is absent from the GraphQL variables rather than sent empty.
//
// Each of these is a list GitLab matches a finding against, so an empty one is
// not the same request as none at all: it asks for findings whose severity,
// scanner, report type or state is a member of nothing. Only the presence of
// the key distinguishes the two, and the guard that decides it is one
// character away from always sending it.
func TestList_UnsetFiltersAreLeftOffTheWire(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, r *http.Request) {
			vars, err := testutil.ParseGraphQLVariables(r)
			if err != nil {
				t.Errorf("ParseGraphQLVariables error: %v", err)
				return
			}
			var sent []string
			for _, key := range []string{"severity", "scanner", "reportType", "state", "sort"} {
				if value, ok := vars[key]; ok {
					sent = append(sent, fmt.Sprintf("%s=%#v", key, value))
				}
			}
			if len(sent) > 0 {
				t.Errorf("variables carry %v, want no filter sent when the caller named none", sent)
			}
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": {
						"securityReportFindings": {
							"nodes": [],
							"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""}
						}
					}
				}
			}`)
		},
	})

	if _, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "321",
	}); err != nil {
		t.Fatalf("List() error = %v", err)
	}
}

// assertLowercasedOnTheWire pins that severity and reportType reach GitLab in
// lowercase: they are String arguments GitLab looks up in its own lowercase
// enums, and the licensed run met a 500 for CRITICAL and SAST. It runs on the
// mock's goroutine, so it reports and never aborts.
func assertLowercasedOnTheWire(t *testing.T, vars map[string]any) {
	t.Helper()
	for _, tc := range []struct {
		key  string
		want []string
	}{
		{key: "severity", want: []string{"high", "critical"}},
		{key: "reportType", want: []string{"sast"}},
	} {
		t.Run(tc.key+" is lowercased on the wire", func(t *testing.T) {
			got, _ := vars[tc.key].([]any)
			if len(got) != len(tc.want) {
				t.Errorf("%s = %v, want %v", tc.key, vars[tc.key], tc.want)
				return
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("%s[%d] = %v, want %q", tc.key, i, got[i], tc.want[i])
				}
			}
		})
	}
}

// TestList_GraphQLErrorsAreReported verifies that a document GitLab refused is
// answered with its errors rather than with an empty page of findings.
//
// This is the worst place in the server for a swallowed error: when the project
// resolves over REST, the branch below answers a null project with an empty
// list, so a query the instance rejected reads as a pipeline that found no
// security issues.
func TestList_GraphQLErrorsAreReported(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQLError(w, http.StatusOK, "Field 'securityReportFindings' doesn't accept argument 'confidence'")
		},
	})

	out, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "1",
	})
	if err == nil {
		t.Fatalf("List() = %+v, want the GraphQL errors reported", out)
	}
	if !strings.Contains(err.Error(), "doesn't accept argument") {
		t.Errorf("List() error = %v, want it to carry the GitLab message", err)
	}
}

// TestList_BackwardPagination verifies that a caller following start_cursor
// backwards is sent before and last, and no first.
//
// securityReportFindings derives its direction from the cursor and its limit
// from first or last, so sending both would leave the page size decided by
// whichever argument the resolver happened to read first. One at a time is what
// makes the request unambiguous.
func TestList_BackwardPagination(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, r *http.Request) {
			vars, err := testutil.ParseGraphQLVariables(r)
			if err != nil {
				t.Errorf("ParseGraphQLVariables error: %v", err)
				return
			}
			if last, ok := vars["last"].(float64); !ok || int(last) != 5 {
				t.Errorf("last = %v, want 5", vars["last"])
			}
			if vars["before"] != "cursor1" {
				t.Errorf("before = %v, want cursor1", vars["before"])
			}
			if first, ok := vars["first"]; ok {
				t.Errorf("first = %v, want it unset when the caller paged backwards", first)
			}
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": {
						"securityReportFindings": {
							"nodes": [],
							"pageInfo": {"hasNextPage": true, "hasPreviousPage": false, "endCursor": "cursor2", "startCursor": "cursor1"}
						}
					}
				}
			}`)
		},
	})

	out, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "456",
		Last:        new(5),
		Before:      "cursor1",
	})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(out.Findings) != 0 {
		t.Errorf("got %d findings, want 0", len(out.Findings))
	}
}

// TestList_ContradictoryPageSizes verifies that naming both first and last is
// refused before a request is made. The findings resolver reads its limit from
// whichever of the two it sees, so sending both would leave the page size to an
// implementation detail rather than to the caller.
func TestList_ContradictoryPageSizes(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
			t.Error("List() reached GitLab with a contradictory page request")
			testutil.RespondGraphQL(w, http.StatusOK, `{"project": {"pipeline": {"securityReportFindings": {"nodes": []}}}}`)
		},
	})

	_, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "456",
		First:       new(10),
		Last:        new(5),
	})
	if err == nil {
		t.Fatal("List() error = nil, want a refusal naming the conflict")
	}
	if !strings.Contains(err.Error(), "first and last cannot be combined") {
		t.Errorf("List() error = %v, want it to name the conflict", err)
	}
}

// TestList_ProjectNilExistingProjectReturnsEmpty verifies unavailable findings are not mistaken for missing projects.
func TestList_ProjectNilExistingProjectReturnsEmpty(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle("/api/graphql", testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"project": null}`)
		},
	}))
	mux.HandleFunc("/api/v4/projects/my-group%2Fmy-project", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"path_with_namespace":"my-group/my-project"}`)
	})

	client := testutil.NewTestClient(t, mux)
	out, err := List(context.Background(), client, ListInput{ProjectPath: "my-group/my-project", PipelineIID: "456"})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(out.Findings) != 0 {
		t.Fatalf("expected empty findings, got %d", len(out.Findings))
	}
}

// TestList_ProjectNilMissingProjectErrors verifies a null GraphQL project still checks the REST project identity.
func TestList_ProjectNilMissingProjectErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle("/api/graphql", testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"project": null}`)
		},
	}))
	mux.HandleFunc("/api/v4/projects/my-group%2Fmy-project", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	})

	client := testutil.NewTestClient(t, mux)
	_, err := List(context.Background(), client, ListInput{ProjectPath: "my-group/my-project", PipelineIID: "456"})
	if err == nil {
		t.Fatal("expected missing project error")
	}
	if !strings.Contains(err.Error(), "project \"my-group/my-project\" not found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestList_EmptyResults verifies that listing security findings returns
// an empty result set when no findings match the query.
func TestList_EmptyResults(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": {
						"securityReportFindings": {
							"nodes": [],
							"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""}
						}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := List(context.Background(), client, ListInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "789",
	})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(out.Findings) != 0 {
		t.Errorf("expected 0 findings, got %d", len(out.Findings))
	}
	if out.Pagination.HasNextPage {
		t.Error("expected HasNextPage=false")
	}
}

// TestList_PipelineNotFound verifies that a null GraphQL pipeline is reported
// as an actionable pipeline_iid error instead of a false empty findings list.
func TestList_PipelineNotFound(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": null
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	_, err := List(context.Background(), client, ListInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "999",
	})
	if err == nil {
		t.Fatal("expected error for missing pipeline_iid")
	}
	errText := err.Error()
	for _, want := range []string{"pipeline_iid", "pipeline.list", "security scan report artifacts"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(errText, want) {
				t.Fatalf("error missing %q: %v", want, err)
			}
		})
	}
}

// TestList_ServerError verifies that listing security findings propagates
// errors when the GraphQL API returns a server error.
func TestList_ServerError(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "bad request", http.StatusBadRequest)
		},
	})

	client := testutil.NewTestClient(t, handler)
	_, err := List(context.Background(), client, ListInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "123",
	})
	if err == nil {
		t.Fatal("expected error from HTTP 500 response, got nil")
	}
}

// TestList_DastLocation verifies that DAST-type findings with hostname and
// path location fields are correctly mapped to the output struct.
func TestList_DastLocation(t *testing.T) {
	dastNode := `{
		"uuid": "dast-uuid-001",
		"title": "Server Information Leak",
		"severity": "LOW",
		"reportType": "DAST",
		"scanner": {"name": "OWASP ZAP", "vendor": "owasp", "externalId": "zap-dast"},
		"description": "Server version exposed in headers.",
		"solution": "",
		"identifiers": [],
		"location": {"path": "/api/v1/health"},
		"state": "DETECTED",
		"evidence": null,
		"vulnerability": null
	}`

	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": {
						"securityReportFindings": {
							"nodes": [`+dastNode+`],
							"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""}
						}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := List(context.Background(), client, ListInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "100",
	})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(out.Findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(out.Findings))
	}
	f := out.Findings[0]
	if f.Location == nil || f.Location.File != "/api/v1/health" {
		t.Errorf("DAST Location.File = %v, want /api/v1/health (from path)", f.Location)
	}
	if f.VulnID != "" {
		t.Errorf("VulnID = %q, want empty (no linked vulnerability)", f.VulnID)
	}
	if f.Evidence != nil {
		t.Errorf("Evidence = %v, want nil", f.Evidence)
	}
}

// TestList_ContainerScanningLocation verifies that container scanning findings
// with image and operating_system location fields are correctly mapped.
func TestList_ContainerScanningLocation(t *testing.T) {
	containerNode := `{
		"uuid": "container-uuid-001",
		"title": "Critical flaw in base image",
		"severity": "CRITICAL",
		"reportType": "CONTAINER_SCANNING",
		"scanner": {"name": "Trivy", "vendor": "aquasecurity", "externalId": "trivy"},
		"description": "",
		"solution": "Upgrade base image.",
		"identifiers": [{"name": "CVE-2026-9999", "externalType": "CVE", "externalId": "CVE-2026-9999", "url": ""}],
		"location": {"image": "registry.example.com/myapp:latest"},
		"state": "DETECTED",
		"evidence": null,
		"vulnerability": null
	}`

	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": {
						"securityReportFindings": {
							"nodes": [`+containerNode+`],
							"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""}
						}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := List(context.Background(), client, ListInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "200",
	})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	f := out.Findings[0]
	if f.Location == nil || f.Location.File != "registry.example.com/myapp:latest" {
		t.Errorf("Container Location.File = %v, want registry.example.com/myapp:latest", f.Location)
	}
}

// Markdown formatter tests.

// findingsHints is the guidance section every populated list closes with.
const findingsHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'vulnerability.list' to read the project's vulnerabilities, which is what a confirmed finding becomes\n" +
	"- Use action 'vulnerability.pipeline_security_summary' to see how many findings each scanner reported in this pipeline\n"

// TestFormatListMarkdown_Empty verifies that an empty findings list renders
// the one empty-list sentence and nothing else: no heading counting zero above
// a sentence that says the same thing.
func TestFormatListMarkdown_Empty(t *testing.T) {
	if got, want := FormatListMarkdown(ListOutput{}), "No security findings found.\n"; got != want {
		t.Errorf("FormatListMarkdown() = %q, want %q", got, want)
	}
}

// TestFormatListMarkdown_WithItems verifies that security findings render as
// one table with the shared severity badge, the scanner and the location. The
// whole render is compared: a substring assertion passes on a row that landed
// outside the table it was meant for, which is the defect class this
// migration closes.
func TestFormatListMarkdown_WithItems(t *testing.T) {
	out := ListOutput{
		Findings: []FindingItem{
			{
				UUID:       "uuid-1",
				Title:      "XSS Vulnerability",
				Severity:   "HIGH",
				ReportType: "SAST",
				Scanner:    &ScannerItem{Name: "Semgrep"},
				Location:   &LocationItem{File: "app.js", StartLine: 10},
				State:      "DETECTED",
			},
		},
	}

	want := "## Security Report Findings (1)\n\n" +
		"| Severity | Title | Report Type | Scanner | Location | State |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 🟠 HIGH | XSS Vulnerability | SAST | Semgrep | app.js:10 | DETECTED |\n\n" +
		"Showing 1 items | no more pages\n" +
		findingsHints

	if got := FormatListMarkdown(out); got != want {
		t.Errorf("FormatListMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_UnknownSeverity verifies that the shared badge covers
// GitLab's UNKNOWN level, which the package's own severity table used to fall
// through to the raw word, and that a level nobody has heard of is escaped
// rather than trusted.
func TestFormatListMarkdown_UnknownSeverity(t *testing.T) {
	md := FormatListMarkdown(ListOutput{Findings: []FindingItem{
		{Title: "a", Severity: "UNKNOWN", State: "DETECTED"},
		{Title: "b", Severity: "NEW|LEVEL", State: "DETECTED"},
	}})

	want := "## Security Report Findings (2)\n\n" +
		"| Severity | Title | Report Type | Scanner | Location | State |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| ❓ UNKNOWN | a |  |  |  | DETECTED |\n" +
		"| NEW&#124;LEVEL | b |  |  |  | DETECTED |\n\n" +
		"Showing 2 items | no more pages\n" +
		findingsHints

	if md != want {
		t.Errorf("FormatListMarkdown() =\n%s\nwant:\n%s", md, want)
	}
}

// TestList_EvidenceShapes verifies how the VulnerabilityEvidence object maps
// onto EvidenceItem: a full object carries summary and source, a null source
// leaves only the summary, the HTTP exchange a DAST scan recorded arrives with
// its headers in order at the evidence and at each supporting message, any one
// part alone is still evidence, and an object with nothing in it produces no
// evidence at all rather than an empty one.
func TestList_EvidenceShapes(t *testing.T) {
	tests := []struct {
		name         string
		evidenceJSON string
		want         *EvidenceItem
	}{
		{
			name:         "summary and source",
			evidenceJSON: `{"summary": "GET /admin returned 200", "source": {"identifier": "assert:Response Body Analysis", "name": "ZAP rule 10202", "url": "https://zap.example/10202"}}`,
			want:         &EvidenceItem{Summary: "GET /admin returned 200", Source: "ZAP rule 10202", SourceID: "assert:Response Body Analysis", SourceURL: "https://zap.example/10202"},
		},
		{
			name:         "summary without source",
			evidenceJSON: `{"summary": "GET /admin returned 200", "source": null}`,
			want:         &EvidenceItem{Summary: "GET /admin returned 200"},
		},
		{
			name: "the recorded exchange and a supporting message",
			evidenceJSON: `{"summary": "", "source": null,
				"request": {"method": "GET", "url": "https://app.example/admin", "body": "", "headers": [{"name": "Accept", "value": "text/html"}, {"name": "Cookie", "value": "s=1"}]},
				"response": {"statusCode": 200, "reasonPhrase": "OK", "body": "<h1>Admin</h1>", "headers": []},
				"supportingMessages": [{"name": "Recorded", "request": {"method": "GET", "url": "https://app.example/", "body": null, "headers": []}, "response": null}]}`,
			want: &EvidenceItem{
				Request: &HTTPRequestItem{
					Method: "GET", URL: "https://app.example/admin",
					Headers: []HTTPHeaderItem{{Name: "Accept", Value: "text/html"}, {Name: "Cookie", Value: "s=1"}},
				},
				Response: &HTTPResponseItem{StatusCode: 200, ReasonPhrase: "OK", Body: "<h1>Admin</h1>"},
				SupportingMessages: []SupportingMessageItem{
					{Name: "Recorded", Request: &HTTPRequestItem{Method: "GET", URL: "https://app.example/"}},
				},
			},
		},
		{
			name:         "a response alone is still evidence",
			evidenceJSON: `{"summary": "", "source": null, "response": {"statusCode": 500, "reasonPhrase": "", "body": "", "headers": []}}`,
			want:         &EvidenceItem{Response: &HTTPResponseItem{StatusCode: 500}},
		},
		{
			name:         "a source identifier alone is still evidence",
			evidenceJSON: `{"summary": "", "source": {"identifier": "rule-1", "name": "", "url": null}}`,
			want:         &EvidenceItem{SourceID: "rule-1"},
		},
		{
			name:         "object with nothing in it",
			evidenceJSON: `{"summary": "", "source": null, "request": null, "response": null, "supportingMessages": []}`,
			want:         nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			node := `{"uuid": "evidence-uuid", "title": "Finding", "severity": "LOW", "reportType": "DAST", "state": "DETECTED", "evidence": ` + tc.evidenceJSON + `}`
			handler := graphqlMux(map[string]http.HandlerFunc{
				"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, `{
						"project": {
							"pipeline": {
								"securityReportFindings": {
									"nodes": [`+node+`],
									"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""}
								}
							}
						}
					}`)
				},
			})

			client := testutil.NewTestClient(t, handler)
			out, err := List(context.Background(), client, ListInput{ProjectPath: "g/p", PipelineIID: "1"})
			if err != nil {
				t.Fatalf("List() error = %v", err)
			}
			if len(out.Findings) != 1 {
				t.Fatalf("expected 1 finding, got %d", len(out.Findings))
			}
			if got := out.Findings[0].Evidence; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Evidence = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// dockerfilePatch is a remediation's patch as git apply takes it, and
// dockerfilePatchBase64 the same patch as a security report carries it and
// GitLab's GraphQL API passes it on.
const (
	dockerfilePatch       = "--- a/Dockerfile\n+++ b/Dockerfile\n@@ -1 +1 @@\n-FROM debian:12.1\n+FROM debian:12.2\n"
	dockerfilePatchBase64 = "LS0tIGEvRG9ja2VyZmlsZQorKysgYi9Eb2NrZXJmaWxlCkBAIC0xICsxIEBACi1GUk9NIGRlYmlhbjoxMi4xCitGUk9NIGRlYmlhbjoxMi4yCg=="
)

// TestRemediationToItem_DecodesThePatchAndPassesAnythingElseThrough verifies
// that a remediation's diff is published as the patch it encodes: the report
// format carries it in base64 and GitLab does not decode it. A value that is
// not base64, such as a patch a report wrote unencoded, and one that decodes
// to bytes that are not text, are both published exactly as GitLab sent them.
func TestRemediationToItem_DecodesThePatchAndPassesAnythingElseThrough(t *testing.T) {
	for _, tc := range []struct {
		name string
		diff string
		want string
	}{
		{name: "a base64 patch is decoded", diff: dockerfilePatchBase64, want: dockerfilePatch},
		{name: "a patch the report wrote unencoded is kept", diff: dockerfilePatch, want: dockerfilePatch},
		{name: "base64 of bytes that are not text is kept as sent", diff: "//4=", want: "//4="},
		{name: "no diff stays empty", diff: "", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := remediationToItem(gqlRemediation{Summary: "Upgrade", Diff: tc.diff})
			if want := (RemediationItem{Summary: "Upgrade", Diff: tc.want}); got != want {
				t.Errorf("remediationToItem() = %+v, want %+v", got, want)
			}
		})
	}
}

// TestList_TriageFields_ReachTheOutputWhole verifies that every field the
// triage of issue 967 surfaced on a finding travels from GitLab's answer to
// the output, compared as one value through a document the mock validated
// against the pinned schema: the dismissal GitLab recorded, the severity
// before an override, the remediation and its patch, the report's links and
// assets, a leaked token's status, and a container location's package.
//
// A false-positive verdict GitLab gave as false stays false, since only a
// project licensed for the detection gets a verdict at all and null means it
// was never assessed.
func TestList_TriageFields_ReachTheOutputWhole(t *testing.T) {
	const node = `{
  "uuid": "a1b2", "title": "OpenSSL overflow", "severity": "CRITICAL", "originalSeverity": "HIGH",
  "reportType": "CONTAINER_SCANNING",
  "scanner": {"name": "Trivy", "vendor": "GitLab", "externalId": "trivy"},
  "description": "d", "solution": "s", "identifiers": [],
  "location": {"image": "app:1", "operatingSystem": "debian:12", "containerRepositoryUrl": "registry.example/app",
    "dependency": {"version": "3.0.2", "package": {"name": "openssl", "path": null}}},
  "state": "DISMISSED", "stateComment": "base image is replaced next sprint",
  "dismissedAt": "2026-02-02T12:00:00Z",
  "dismissedBy": {"username": "carol", "name": "Carol", "webUrl": "https://gitlab.example/carol"},
  "dismissalReason": "ACCEPTABLE_RISK",
  "falsePositive": false,
  "evidence": null,
  "remediations": [{"summary": "Upgrade openssl to 3.0.3", "diff": "` + dockerfilePatchBase64 + `"}],
  "links": [{"name": "Advisory", "url": "https://openssl.org/news/secadv"}],
  "assets": [{"name": "scan log", "type": "http_session", "url": "https://gitlab.example/asset/1"}],
  "findingTokenStatus": {"status": "INACTIVE", "lastVerifiedAt": "2026-02-01T00:00:00Z", "createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-02-01T00:00:01Z"},
  "vulnerability": {"id": "gid://gitlab/Vulnerability/7", "state": "DISMISSED"}
}`
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"project": {"pipeline": {"securityReportFindings": {
				"nodes": [`+node+`],
				"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""}}}}}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := List(context.Background(), client, ListInput{ProjectPath: "g/p", PipelineIID: "1"})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(out.Findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(out.Findings))
	}

	notFalsePositive := false
	want := FindingItem{
		UUID: "a1b2", Title: "OpenSSL overflow", Severity: "CRITICAL", OriginalSeverity: "HIGH", ReportType: "CONTAINER_SCANNING",
		Scanner:     &ScannerItem{Name: "Trivy", Vendor: "GitLab", ExternalID: "trivy"},
		Description: "d", Solution: "s",
		Location: &LocationItem{
			File: "app:1", OperatingSystem: "debian:12", ContainerRepositoryURL: "registry.example/app",
			Dependency: &toolutil.VulnerableDependencyOutput{PackageName: "openssl", Version: "3.0.2"},
		},
		State: "DISMISSED", StateComment: "base image is replaced next sprint",
		DismissedAt:     "2026-02-02T12:00:00Z",
		DismissedBy:     &toolutil.UserCoreRefOutput{Username: "carol", Name: "Carol", WebURL: "https://gitlab.example/carol"},
		DismissalReason: "ACCEPTABLE_RISK",
		FalsePositive:   &notFalsePositive,
		Remediations:    []RemediationItem{{Summary: "Upgrade openssl to 3.0.3", Diff: dockerfilePatch}},
		Links:           []toolutil.VulnerabilityLinkOutput{{Name: "Advisory", URL: "https://openssl.org/news/secadv"}},
		Assets:          []AssetItem{{Name: "scan log", Type: "http_session", URL: "https://gitlab.example/asset/1"}},
		TokenStatus: &toolutil.VulnerabilityTokenStatusOutput{
			Status: "INACTIVE", LastVerifiedAt: "2026-02-01T00:00:00Z", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-02-01T00:00:01Z",
		},
		VulnID:    "gid://gitlab/Vulnerability/7",
		VulnState: "DISMISSED",
	}
	if !reflect.DeepEqual(out.Findings[0], want) {
		t.Errorf("Finding =\n%+v\nwant\n%+v", out.Findings[0], want)
	}
}

// TestFormatLocation verifies that formatLocation renders file locations
// in the expected file:line-line format for various input combinations.
func TestFormatLocation(t *testing.T) {
	tests := []struct {
		name  string
		input *LocationItem
		want  string
	}{
		{"nil", nil, ""},
		{"file only", &LocationItem{File: "main.go"}, "main.go"},
		{"file with line", &LocationItem{File: "main.go", StartLine: 5}, "main.go:5"},
		{"file with range", &LocationItem{File: "main.go", StartLine: 5, EndLine: 10}, "main.go:5-10"},
		{"same line range", &LocationItem{File: "main.go", StartLine: 5, EndLine: 5}, "main.go:5"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := formatLocation(tc.input)
			if got != tc.want {
				t.Errorf("formatLocation() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestList_UnknownFilterValue_RefusedBeforeTheRequest verifies that a severity
// or report type GitLab's finder does not have is refused here, naming the
// values it does have, and that nothing is sent.
//
// Both filters are plain String arguments, so the schema lets anything
// through and GitLab decides: an unknown severity is a KeyError answered with
// a 500 that names nothing, and an unknown report type is dropped without a
// word, which filters out every finding and reads as a pipeline that found
// nothing. SAST_IAC is the case that makes the second one easy to hit, since
// the vulnerability report enums elsewhere in GitLab have it and Security::Scan
// does not. A bad value after a good one is refused too, so the check reads
// the whole list rather than its head.
func TestList_UnknownFilterValue_RefusedBeforeTheRequest(t *testing.T) {
	cases := []struct {
		name  string
		input ListInput
		want  string
	}{
		{
			name:  "severity",
			input: ListInput{Severity: []string{"HIGH", "SEVERE"}},
			want:  `invalid severity "SEVERE", must be one of: ` + strings.Join(findingSeverities, ", "),
		},
		{
			name:  "report_type",
			input: ListInput{ReportType: []string{"SAST", "SAST_IAC"}},
			want:  `invalid report_type "SAST_IAC", must be one of: ` + strings.Join(findingReportTypes, ", "),
		},
		{
			name:  "report_type_the_vulnerability_enum_has_and_scans_do_not",
			input: ListInput{ReportType: []string{"container_scanning_for_registry"}},
			want:  `invalid report_type "container_scanning_for_registry"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondGraphQLError(w, http.StatusOK, "not reached")
			}))
			tc.input.ProjectPath, tc.input.PipelineIID = "my-group/my-project", "7"
			_, err := List(context.Background(), client, tc.input)
			if err == nil {
				t.Fatal("List() error = nil, want the value refused")
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.HasPrefix(err.Error(), "list_security_findings: ") {
				t.Errorf("List() error = %q, want list_security_findings: ... %q", err.Error(), tc.want)
			}
			if n := requests.Load(); n != 0 {
				t.Errorf("List() sent %d request(s), want none for a refused value", n)
			}
		})
	}
}

// TestList_KnownFilterValues_InAnyCase_ReachGitLabLowercased verifies the
// other half of the check: a value the finder has is taken however the caller
// spelled its case and whatever space surrounds it, since the handler trims
// and lowercases what it sends, and SARIF, the one report type the
// description did not list before the schema held it, is among them.
func TestList_KnownFilterValues_InAnyCase_ReachGitLabLowercased(t *testing.T) {
	var sent map[string]any
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, r *http.Request) {
			vars, err := testutil.ParseGraphQLVariables(r)
			if err != nil {
				t.Errorf("ParseGraphQLVariables error: %v", err)
			}
			sent = vars
			testutil.RespondGraphQL(w, http.StatusOK, `{"project":{"pipeline":{"securityReportFindings":{"nodes":[],"pageInfo":{"hasNextPage":false,"hasPreviousPage":false,"endCursor":"","startCursor":""}}}}}`)
		},
	})
	_, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "7",
		Severity:    []string{"critical", " High "},
		ReportType:  []string{"Sarif", "cluster_image_scanning"},
	})
	if err != nil {
		t.Fatalf("List() error = %v, want known values taken in any case", err)
	}
	for key, want := range map[string][]any{
		"severity":   {"critical", "high"},
		"reportType": {"sarif", "cluster_image_scanning"},
	} {
		t.Run(key, func(t *testing.T) {
			if got, _ := sent[key].([]any); !reflect.DeepEqual(got, want) {
				t.Errorf("%s = %#v, want %#v", key, sent[key], want)
			}
		})
	}
}

// reportTypesScansDoNotHave are the VulnerabilityReportType values
// Security::Scan has no scan type for at the pinned 19.6.0-pre (6d76e28bfe7),
// as at 19.5.0-pre (5041f73d695), so the finder drops them and
// [findingReportTypes] leaves them out. Each is a
// declaration the test below holds to the schema, so it fails once the enum no
// longer has the value or once the list offers it.
var reportTypesScansDoNotHave = map[string]string{
	"CONTAINER_SCANNING_FOR_REGISTRY": "a vulnerability's report type for registry scans; Security::Scan's scan_type enum has no such value",
	"GENERIC":                         "a vulnerability's report type for generic reports; Security::Scan's scan_type enum has no such value",
}

// describedValues reads the values a filter's description lists after its
// colon, "Filter by state: A, B" or "Sort order: a (default) or b", sorted,
// up to the sentence that may follow the list.
func describedValues(description string) []string {
	_, list, _ := strings.Cut(description, ": ")
	list, _, _ = strings.Cut(list, ". ")
	list = strings.ReplaceAll(list, " (default)", "")
	list = strings.ReplaceAll(list, ", or ", ", ")
	list = strings.ReplaceAll(list, " or ", ", ")
	values := strings.Split(list, ", ")
	slices.Sort(values)
	return values
}

// sortedEnum returns the values the pinned schema declares for the enum named
// typeName, sorted.
func sortedEnum(t *testing.T, schema *ast.Schema, typeName string) []string {
	t.Helper()
	definition, ok := schema.Types[typeName]
	if !ok || definition.Kind != ast.Enum {
		t.Fatalf("the pinned schema declares no enum %s", typeName)
	}
	values := make([]string, 0, len(definition.EnumValues))
	for _, value := range definition.EnumValues {
		values = append(values, value.Name)
	}
	slices.Sort(values)
	return values
}

// servedProperty returns one property of the input schema the list action
// serves, overrides applied.
func servedProperty(t *testing.T, name string) map[string]any {
	t.Helper()
	specs := ActionSpecs(testutil.NewTestClient(t, http.NewServeMux()))
	properties, _ := specs[0].Route.InputSchema["properties"].(map[string]any)
	property, ok := properties[name].(map[string]any)
	if !ok {
		t.Fatalf("the served input schema has no %q property", name)
	}
	return property
}

// enumStrings returns the string values of an enum a schema publishes, sorted.
func enumStrings(enum any) []string {
	list, _ := enum.([]any)
	values := make([]string, 0, len(list))
	for _, value := range list {
		s, _ := value.(string)
		values = append(values, s)
	}
	slices.Sort(values)
	return values
}

// TestFilters_HeldToThePinnedSchema holds every value list the list action
// publishes, in its descriptions and in its schema enums, to the enum the
// pinned GitLab schema declares for it, so a value GitLab adds or one never
// listed is a failure here rather than a reading of two lists by hand at each
// re-pin, which is what issue 1022 found missed. State and sort are typed by
// the document, so their enum is the one the document declares its variable
// with. Severity and report type are String arguments GitLab resolves through
// Ruby enums the schema does not publish, so they are held to the enum the
// finding's own field of that name is typed with, less the declared values
// the scans do not have.
func TestFilters_HeldToThePinnedSchema(t *testing.T) {
	schema, err := graphqlschema.Schema()
	if err != nil {
		t.Fatalf("graphqlschema.Schema() error: %v", err)
	}
	document, err := graphqlschema.ParseAgainst(schema, queryListFindings)
	if err != nil {
		t.Fatalf("the pinned schema refuses queryListFindings: %v", err)
	}
	variables := document.Operations[0].VariableDefinitions
	finding := schema.Types["PipelineSecurityReportFinding"]
	fieldEnum := func(field string) []string { return sortedEnum(t, schema, finding.Fields.ForName(field).Type.Name()) }

	reportTypes := fieldEnum("reportType")
	var scannable []string
	for _, value := range reportTypes {
		if _, dropped := reportTypesScansDoNotHave[value]; !dropped {
			scannable = append(scannable, value)
		}
	}
	for value := range reportTypesScansDoNotHave {
		t.Run("declared "+value, func(t *testing.T) {
			if !slices.Contains(reportTypes, value) {
				t.Errorf("%s is declared, but the pinned %v no longer has it", value, reportTypes)
			}
		})
	}

	sortedCopy := func(values []string) []string {
		out := slices.Clone(values)
		slices.Sort(out)
		return out
	}
	stateEnum := sortedEnum(t, schema, variables.ForName("state").Type.Name())
	sortEnum := sortedEnum(t, schema, variables.ForName("sort").Type.Name())
	stateItems, _ := servedProperty(t, "state")["items"].(map[string]any)
	cases := []struct {
		name string
		got  []string
		want []string
	}{
		{"severity values", sortedCopy(findingSeverities), fieldEnum("severity")},
		{"severity description", describedValues(servedProperty(t, "severity")["description"].(string)), fieldEnum("severity")},
		{"report type values", sortedCopy(findingReportTypes), scannable},
		{"report type description", describedValues(servedProperty(t, "report_type")["description"].(string)), scannable},
		{"state description", describedValues(servedProperty(t, "state")["description"].(string)), stateEnum},
		{"state enum", enumStrings(stateItems["enum"]), stateEnum},
		{"sort description", describedValues(servedProperty(t, "sort")["description"].(string)), sortEnum},
		{"sort enum", enumStrings(servedProperty(t, "sort")["enum"]), sortEnum},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !slices.Equal(tc.got, tc.want) {
				t.Errorf("%s = %v, want %v", tc.name, tc.got, tc.want)
			}
		})
	}
	// SARIF joined Security::Scan's scan types at 18.11 and the list needs
	// 18.5, so an older instance drops it as it drops any value it has no scan
	// type for; the description is where a caller learns that.
	if description, _ := servedProperty(t, "report_type")["description"].(string); !strings.Contains(description, "SARIF needs GitLab 18.11") {
		t.Errorf("report_type description = %q, want it to give SARIF its release", description)
	}
}

// TestActionSpecs_CallRoute verifies that the security findings canonical route
// executes successfully through ActionSpecs.
func TestActionSpecs_CallRoute(t *testing.T) {
	handler := http.NewServeMux()
	handler.HandleFunc("/api/graphql", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"data":{"project":{"pipeline":{"securityReportFindings":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}}`)
	})
	client := testutil.NewTestClient(t, handler)
	specs := ActionSpecs(client)
	if len(specs) != 1 {
		t.Fatalf("len(ActionSpecs) = %d, want 1", len(specs))
	}
	spec := specs[0]
	if spec.IndividualTool.Name != "gitlab_list_security_findings" || spec.OwnerPackage != "securityfindings" {
		t.Fatalf("unexpected ActionSpec: %+v", spec)
	}
	result, err := spec.Route.Handler(t.Context(), map[string]any{
		"project_path": "group/project",
		"pipeline_iid": "42",
	})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	if result == nil {
		t.Fatal("Route.Handler returned nil")
	}
}

// TestList_APIError verifies that List reports an HTTP failure without blaming
// it on a license or on the arguments, of which a failed request says nothing.
func TestList_APIError(t *testing.T) {
	tests := []struct {
		name, body string
		status     int
	}{
		{"an account GitLab does not serve", `{"errors":[{"message":"API not accessible for user"}]}`, http.StatusForbidden},
		{"an outage", `{"message":"500 Internal Server Error"}`, http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := List(t.Context(), client, ListInput{ProjectPath: "g/p", PipelineIID: "1"})
			if err == nil {
				t.Fatal("error = nil, want the failure reported")
			}
			for _, blamed := range []string{"Ultimate", "pipeline_iid"} {
				if strings.Contains(err.Error(), blamed) {
					t.Errorf("error = %v, which blames %q for it", err, blamed)
				}
			}
		})
	}
}

// TestList_WithStateAndScanner verifies that state and scanner filters are
// correctly forwarded to the GraphQL API as query variables. This targets the
// two optional-filter branches that copy non-empty arrays into the variables
// map.
func TestList_WithStateAndScanner(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, r *http.Request) {
			vars, err := testutil.ParseGraphQLVariables(r)
			if err != nil {
				t.Fatalf("ParseGraphQLVariables error: %v", err)
			}
			if got, ok := vars["state"].([]any); !ok || len(got) != 1 || got[0] != "CONFIRMED" {
				t.Errorf("state = %v, want [CONFIRMED]", vars["state"])
			}
			if got, ok := vars["scanner"].([]any); !ok || len(got) != 1 || got[0] != "semgrep-sast" {
				t.Errorf("scanner = %v, want [semgrep-sast]", vars["scanner"])
			}
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": {
						"securityReportFindings": {
							"nodes": [],
							"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""}
						}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := List(context.Background(), client, ListInput{
		ProjectPath: "g/p",
		PipelineIID: "1",
		State:       []string{"CONFIRMED"},
		Scanner:     []string{"semgrep-sast"},
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Findings) != 0 {
		t.Errorf("expected 0 findings, got %d", len(out.Findings))
	}
}

// TestList_NullProject verifies that List returns a not-found error when
// the GraphQL API responds with a null project (project does not exist
// or user has no access). This targets the resp.Data.Project == nil
// branch that produces a domain-specific error message.
func TestList_NullProject(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"project": null}`)
		},
	})
	client := testutil.NewTestClient(t, handler)
	_, err := List(context.Background(), client, ListInput{
		ProjectPath: "missing/proj",
		PipelineIID: "1",
	})
	if err == nil {
		t.Fatal("expected error for null project, got nil")
	}
	if !strings.Contains(err.Error(), "missing/proj") {
		t.Errorf("error = %q, want contains project path", err.Error())
	}
}

// TestList_FieldNulledByGitLab_IsAnErrorNotAnEmptyPage verifies that a
// findings connection, or a pipeline, GitLab answered null under a project that
// resolved is reported as an error, never as a pipeline with no findings
// (issue 1298).
//
// securityReportFindings and pipeline are both nullable in the pinned schema,
// and GitLab nulls a field whose resolver raised (a KeyError on a filter value
// it does not know, a timeout) and explains why in errors[] with that field's
// path. Read as a value, the null connection decoded as an empty page, so a
// failed security query read as a clean pipeline: the false all-clear the
// issue names. A null pipeline that carries errors used to be blamed on
// pipeline_iid, which the caller then rechecked for nothing.
func TestList_FieldNulledByGitLab_IsAnErrorNotAnEmptyPage(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		want    []string
		mustNot []string
	}{
		{
			name: "connection nulled with an error",
			body: `{"data":{"project":{"pipeline":{"securityReportFindings":null}}},"errors":[{"message":"Internal server error","path":["project","pipeline","securityReportFindings"]}]}`,
			want: []string{"list_security_findings", "Internal server error"},
		},
		{
			name: "connection nulled without an error",
			body: `{"data":{"project":{"pipeline":{"securityReportFindings":null}}}}`,
			want: []string{"list_security_findings", "securityReportFindings", "null"},
		},
		{
			name:    "pipeline nulled with an error",
			body:    `{"data":{"project":{"pipeline":null}},"errors":[{"message":"Timeout on Project.pipeline","path":["project","pipeline"]}]}`,
			want:    []string{"list_security_findings", "Timeout on Project.pipeline"},
			mustNot: []string{"not found", "verify pipeline_iid"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := graphqlMux(map[string]http.HandlerFunc{
				"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, http.StatusOK, tc.body)
				},
			})
			out, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{
				ProjectPath: "my-group/my-project",
				PipelineIID: "7",
			})
			if err == nil {
				t.Fatalf("List() = %+v, want an error rather than an empty page", out)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("List() error = %q, want it to contain %q", err, want)
				}
			}
			for _, unwanted := range tc.mustNot {
				if strings.Contains(err.Error(), unwanted) {
					t.Errorf("List() error = %q, want it not to contain %q", err, unwanted)
				}
			}
		})
	}
}

// TestList_PageAnsweredInPart_SaysSoAndLeavesNullItemsOut verifies that a
// page GitLab answered beside errors[] is read as a page answered in part
// (issue 1298). GitLab nulls a node or a field it could not resolve where it
// sits and explains it in errors[], so a nulled finding decoded as a row of
// zero values and the page read as complete. The nulled node is left out,
// the card says GitLab answered the page in part and names its errors, and a
// page left with no node at all is reported as the error it is rather than
// as a pipeline with no findings.
func TestList_PageAnsweredInPart_SaysSoAndLeavesNullItemsOut(t *testing.T) {
	const timeout = `[{"message":"Timeout on PipelineSecurityReportFinding.location","path":["project","pipeline","securityReportFindings","nodes",1,"location"]}]`
	cases := []partialPageCase{
		{name: "a node nulled with an error", nodes: sampleFindingNode + `, null`, errors: timeout, wantItems: 1, wantHint: "Timeout on PipelineSecurityReportFinding.location"},
		{name: "a field nulled with an error", nodes: sampleFindingNode, errors: timeout, wantItems: 1, wantHint: "Timeout on PipelineSecurityReportFinding.location"},
		{name: "a node nulled with no error", nodes: sampleFindingNode + `, null`, wantItems: 1, wantHint: "GitLab answered 1 of the page's items null with no error"},
		{name: "every node nulled with an error", nodes: `null`, errors: timeout, wantErr: "list_security_findings GraphQL errors: Timeout on PipelineSecurityReportFinding.location"},
		{name: "every node nulled with no error", nodes: `null, null`, wantErr: "list_security_findings: GitLab answered 2 of the page's items null with no error"},
		{name: "a page answered whole", nodes: sampleFindingNode, wantItems: 1},
		{
			name:      "entries nested in a finding nulled with no error",
			nodes:     `{"uuid": "u", "severityOverrides": {"nodes": [null]}, "issueLinks": {"nodes": [null, {"linkType": "CREATED"}]}}`,
			wantItems: 1,
			wantHint:  "GitLab answered 2 of the severity changes and issue links of the findings it lists null with no error",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"data":{"project":{"pipeline":{"securityReportFindings":{"nodes":[` + tc.nodes + `],"pageInfo":{"hasNextPage":false,"hasPreviousPage":false,"endCursor":"","startCursor":""}}}}}` + tc.errorsMember() + `}`
			handler := graphqlMux(map[string]http.HandlerFunc{
				"securityReportFindings": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, http.StatusOK, body)
				},
			})
			out, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{ProjectPath: "my-group/my-project", PipelineIID: "7"})
			assertPartialPage(t, tc, len(out.Findings), func() string { return FormatListMarkdown(out) }, err)
		})
	}
}

// partialPageCase is one way GitLab answers a page of a connection beside
// errors[] or with nodes nulled: the nodes it sends, its errors member, and
// either the error List must return or the items it keeps and the account
// the card names (an empty one for a page answered whole).
type partialPageCase struct {
	name      string
	nodes     string
	errors    string
	wantItems int
	wantErr   string
	wantHint  string
}

// errorsMember is the case's errors member of the response, empty for none.
func (tc partialPageCase) errorsMember() string {
	if tc.errors == "" {
		return ""
	}
	return `,"errors":` + tc.errors
}

// assertPartialPage holds what List answered to tc: the error it wants, or
// the items it keeps and a card that says it was answered in part, naming
// tc.wantHint, exactly when tc wants a hint.
func assertPartialPage(t *testing.T, tc partialPageCase, items int, card func() string, err error) {
	t.Helper()
	if tc.wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("List() answered %d items and the error %v, want the error %q rather than a page", items, err, tc.wantErr)
		}
		return
	}
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if items != tc.wantItems {
		t.Fatalf("List() answered %d items, want %d", items, tc.wantItems)
	}
	text := card()
	partial := strings.Contains(text, "GitLab answered this page in part")
	if partial != (tc.wantHint != "") || !strings.Contains(text, tc.wantHint) {
		t.Errorf("the card says it was answered in part: %t, want %t naming %q:\n%s", partial, tc.wantHint != "", tc.wantHint, text)
	}
}

// TestQueryListFindings_LargestPage_StaysWithinWhatGitLabAllows holds the
// findings list to the 250 GitLab refuses an authenticated query beyond, at
// the largest page this server asks for. The figure is pinned rather than
// bounded: GitLab.com measured the document at 201 and scanner.id adds one to
// each node and so two to the page, so a selection that moves the figure has
// to be measured again.
func TestQueryListFindings_LargestPage_StaysWithinWhatGitLabAllows(t *testing.T) {
	const want = 203
	variables := map[string]any{"projectPath": "g/p", "pipelineIID": "1", "first": 100}
	got, err := testutil.GitLabQueryComplexity(toolutil.TrimGraphQLDocument(queryListFindings, variables), variables)
	if err != nil {
		t.Fatalf("GitLabQueryComplexity() error = %v", err)
	}
	if got != want || got > testutil.GitLabAuthenticatedMaxComplexity {
		t.Errorf("a page of 100 costs %d, want the %d measured, within the %d GitLab allows", got, want, testutil.GitLabAuthenticatedMaxComplexity)
	}
}

// TestQueryListFindings_ReleasePin_AcceptsTheDocument holds the findings list
// to the schema of the GitLab release the REST record is taken from, beside the
// gitlab.com pin the test transport judges it by. The location selection it
// splices in selected crashState, which only the pin's pre-release has, and
// GitLab 19.5 refused the whole document with "Field 'crashState' doesn't exist
// on type 'VulnerabilityLocationCoverageFuzzing'".
func TestQueryListFindings_ReleasePin_AcceptsTheDocument(t *testing.T) {
	release, err := graphqlschema.ReleaseSchema()
	if err != nil {
		t.Fatalf("graphqlschema.ReleaseSchema() error: %v", err)
	}
	source, err := graphqlschema.ReleaseSourceInfo()
	if err != nil {
		t.Fatalf("graphqlschema.ReleaseSourceInfo() error: %v", err)
	}
	if err = graphqlschema.ValidateDocumentAgainst(release, queryListFindings); err != nil {
		t.Errorf("GitLab %s refuses queryListFindings: %v", source.GitLabVersion, err)
	}
}
