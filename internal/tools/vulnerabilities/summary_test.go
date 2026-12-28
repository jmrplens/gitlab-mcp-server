// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// summary_test.go contains unit tests for GitLab vulnerability summary
// retrieval operations. Tests use httptest to mock the GitLab Vulnerabilities API.
package vulnerabilities

import (
	"context"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// Severity count tests.

// TestSeverityCount_Success verifies that counting vulnerability severities
// returns the expected breakdown by severity level.
func TestSeverityCount_Success(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"vulnerabilitySeveritiesCount": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"vulnerabilitySeveritiesCount": {
						"critical": 5,
						"high": 12,
						"medium": 23,
						"low": 8,
						"info": 3,
						"unknown": 1
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := SeverityCount(context.Background(), client, SeverityCountInput{
		ProjectPath: "my-group/my-project",
	})
	if err != nil {
		t.Fatalf("SeverityCount() error = %v", err)
	}

	if out.Critical != 5 {
		t.Errorf("Critical = %d, want 5", out.Critical)
	}
	if out.High != 12 {
		t.Errorf("High = %d, want 12", out.High)
	}
	if out.Medium != 23 {
		t.Errorf("Medium = %d, want 23", out.Medium)
	}
	if out.Low != 8 {
		t.Errorf("Low = %d, want 8", out.Low)
	}
	if out.Info != 3 {
		t.Errorf("Info = %d, want 3", out.Info)
	}
	if out.Unknown != 1 {
		t.Errorf("Unknown = %d, want 1", out.Unknown)
	}
	if out.Total != 52 {
		t.Errorf("Total = %d, want 52", out.Total)
	}
}

// TestSeverityCount_ZeroCounts verifies that a project with nothing detected
// answers with every severity level at zero, and not only with a zero total.
//
// "No criticals" is the answer a reader came for, so each level is checked
// rather than inferred from the sum, which any six numbers adding to zero would
// satisfy.
func TestSeverityCount_ZeroCounts(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"vulnerabilitySeveritiesCount": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"vulnerabilitySeveritiesCount": {
						"critical": 0,
						"high": 0,
						"medium": 0,
						"low": 0,
						"info": 0,
						"unknown": 0
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := SeverityCount(context.Background(), client, SeverityCountInput{
		ProjectPath: "clean-project",
	})
	if err != nil {
		t.Fatalf("SeverityCount() error = %v", err)
	}

	levels := map[string]int{
		"critical": out.Critical, "high": out.High, "medium": out.Medium,
		"low": out.Low, "info": out.Info, "unknown": out.Unknown, "total": out.Total,
	}
	for name, got := range levels {
		t.Run(name, func(t *testing.T) {
			if got != 0 {
				t.Errorf("%s = %d, want 0", name, got)
			}
		})
	}
}

// TestSeverityCount_MissingProjectPath verifies that counting severities
// returns a validation error when the required project_path is missing.
func TestSeverityCount_MissingProjectPath(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := SeverityCount(context.Background(), client, SeverityCountInput{})
	if err == nil {
		t.Fatal("expected error for empty project_path, got nil")
	}
}

// TestSeverityCount_ServerError verifies that counting severities propagates
// errors when the GraphQL API returns a server error.
func TestSeverityCount_ServerError(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"vulnerabilitySeveritiesCount": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "bad request", http.StatusBadRequest)
		},
	})

	client := testutil.NewTestClient(t, handler)
	_, err := SeverityCount(context.Background(), client, SeverityCountInput{
		ProjectPath: "my-group/my-project",
	})
	if err == nil {
		t.Fatal("expected error on server error, got nil")
	}
}

// TestSeverityCount_ProjectNotFound verifies a nil project node returns a
// project-specific not-found error.
func TestSeverityCount_ProjectNotFound(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"vulnerabilitySeveritiesCount": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"project": null}`)
		},
	})
	client := testutil.NewTestClient(t, handler)

	_, err := SeverityCount(context.Background(), client, SeverityCountInput{ProjectPath: "g/missing"})
	if err == nil {
		t.Fatal("expected project not found error")
	}
	if !strings.Contains(err.Error(), "project \"g/missing\" not found") {
		t.Fatalf("error = %q, want project not found message", err.Error())
	}
}

// Pipeline security summary tests.

// TestPipelineSecuritySummary_Success verifies that the pipeline security
// summary returns scanner results with vulnerability counts.
func TestPipelineSecuritySummary_Success(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportSummary": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": {
						"securityReportSummary": {
							"sast": {
								"vulnerabilitiesCount": 10,
								"scannedResourcesCount": 150,
								"scannedResourcesCsvPath": "/downloads/sast.csv",
								"scans": {"nodes": [
									{"name": "semgrep-sast", "status": "SUCCEEDED", "errors": [], "warnings": ["2 files skipped"]},
									{"name": "kics-sast", "status": "REPORT_ERROR", "errors": ["report schema version 13.0 is unsupported"], "warnings": []}
								]},
								"scannedResources": {"nodes": []}
							},
							"dast": {
								"vulnerabilitiesCount": 3,
								"scannedResourcesCount": 50,
								"scannedResourcesCsvPath": "",
								"scans": {"nodes": [{"name": "dast", "status": "SUCCEEDED", "errors": [], "warnings": []}]},
								"scannedResources": {"nodes": [{"requestMethod": "GET", "url": "https://app.example/login"}]}
							},
							"dependencyScanning": {
								"vulnerabilitiesCount": 7,
								"scannedResourcesCount": 200,
								"scannedResourcesCsvPath": ""
							},
							"containerScanning": null,
							"secretDetection": {
								"vulnerabilitiesCount": 1,
								"scannedResourcesCount": 300,
								"scannedResourcesCsvPath": ""
							},
							"coverageFuzzing": null,
							"apiFuzzing": null,
							"clusterImageScanning": null
						}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := PipelineSecuritySummary(context.Background(), client, PipelineSecuritySummaryInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "42",
	})
	if err != nil {
		t.Fatalf("PipelineSecuritySummary() error = %v", err)
	}

	if out.Sast == nil {
		t.Fatal("expected SAST summary, got nil")
	}
	// Every scan reaches the output in GitLab's order with its own messages,
	// and a connection with no nodes is published as no list at all.
	wantSast := ScannerSummaryItem{
		VulnerabilitiesCount:    10,
		ScannedResourcesCount:   150,
		ScannedResourcesCsvPath: "/downloads/sast.csv",
		Scans: []ScanItem{
			{Name: "semgrep-sast", Status: "SUCCEEDED", Errors: []string{}, Warnings: []string{"2 files skipped"}},
			{Name: "kics-sast", Status: "REPORT_ERROR", Errors: []string{"report schema version 13.0 is unsupported"}, Warnings: []string{}},
		},
	}
	if !reflect.DeepEqual(*out.Sast, wantSast) {
		t.Errorf("SAST = %+v, want %+v", *out.Sast, wantSast)
	}

	if out.Dast == nil {
		t.Fatal("expected DAST summary, got nil")
	}
	if out.Dast.VulnerabilitiesCount != 3 {
		t.Errorf("DAST vulnerabilities = %d, want 3", out.Dast.VulnerabilitiesCount)
	}
	wantResources := []ScannedResourceItem{{RequestMethod: "GET", URL: "https://app.example/login"}}
	if !reflect.DeepEqual(out.Dast.ScannedResources, wantResources) {
		t.Errorf("DAST scanned resources = %+v, want %+v", out.Dast.ScannedResources, wantResources)
	}

	if out.DependencyScanning == nil {
		t.Fatal("expected DependencyScanning summary, got nil")
	}
	if out.DependencyScanning.VulnerabilitiesCount != 7 {
		t.Errorf("DependencyScanning vulnerabilities = %d, want 7", out.DependencyScanning.VulnerabilitiesCount)
	}

	if out.ContainerScanning != nil {
		t.Errorf("expected nil ContainerScanning, got %+v", out.ContainerScanning)
	}

	if out.SecretDetection == nil {
		t.Fatal("expected SecretDetection summary, got nil")
	}
	if out.SecretDetection.VulnerabilitiesCount != 1 {
		t.Errorf("SecretDetection vulnerabilities = %d, want 1", out.SecretDetection.VulnerabilitiesCount)
	}

	if out.TotalVulnerabilities != 21 {
		t.Errorf("TotalVulnerabilities = %d, want 21", out.TotalVulnerabilities)
	}
}

// TestPipelineSecuritySummary_AllScanners verifies that each of the eight
// scanners lands in its own field, carrying its own counts.
//
// Asserting only that all eight are non-nil leaves the eight assignments
// interchangeable: a summary reading the API fuzzing counts into the coverage
// fuzzing field has no branch to flip and neither coverage gate can see it, so
// every scanner is compared against the whole item GitLab sent for it.
func TestPipelineSecuritySummary_AllScanners(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportSummary": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": {
						"securityReportSummary": {
							"sast": {"vulnerabilitiesCount": 2, "scannedResourcesCount": 10, "scannedResourcesCsvPath": ""},
							"dast": {"vulnerabilitiesCount": 3, "scannedResourcesCount": 20, "scannedResourcesCsvPath": ""},
							"dependencyScanning": {"vulnerabilitiesCount": 4, "scannedResourcesCount": 30, "scannedResourcesCsvPath": ""},
							"containerScanning": {"vulnerabilitiesCount": 1, "scannedResourcesCount": 5, "scannedResourcesCsvPath": ""},
							"secretDetection": {"vulnerabilitiesCount": 0, "scannedResourcesCount": 100, "scannedResourcesCsvPath": ""},
							"coverageFuzzing": {"vulnerabilitiesCount": 5, "scannedResourcesCount": 50, "scannedResourcesCsvPath": ""},
							"apiFuzzing": {"vulnerabilitiesCount": 2, "scannedResourcesCount": 15, "scannedResourcesCsvPath": ""},
							"clusterImageScanning": {"vulnerabilitiesCount": 1, "scannedResourcesCount": 8, "scannedResourcesCsvPath": ""}
						}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := PipelineSecuritySummary(context.Background(), client, PipelineSecuritySummaryInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "99",
	})
	if err != nil {
		t.Fatalf("PipelineSecuritySummary() error = %v", err)
	}

	scanners := []struct {
		name string
		got  *ScannerSummaryItem
		want ScannerSummaryItem
	}{
		{"sast", out.Sast, ScannerSummaryItem{VulnerabilitiesCount: 2, ScannedResourcesCount: 10}},
		{"dast", out.Dast, ScannerSummaryItem{VulnerabilitiesCount: 3, ScannedResourcesCount: 20}},
		{"dependency scanning", out.DependencyScanning, ScannerSummaryItem{VulnerabilitiesCount: 4, ScannedResourcesCount: 30}},
		{"container scanning", out.ContainerScanning, ScannerSummaryItem{VulnerabilitiesCount: 1, ScannedResourcesCount: 5}},
		{"secret detection", out.SecretDetection, ScannerSummaryItem{VulnerabilitiesCount: 0, ScannedResourcesCount: 100}},
		{"coverage fuzzing", out.CoverageFuzzing, ScannerSummaryItem{VulnerabilitiesCount: 5, ScannedResourcesCount: 50}},
		{"api fuzzing", out.APIFuzzing, ScannerSummaryItem{VulnerabilitiesCount: 2, ScannedResourcesCount: 15}},
		{"cluster image scanning", out.ClusterImageScanning, ScannerSummaryItem{VulnerabilitiesCount: 1, ScannedResourcesCount: 8}},
	}
	for _, s := range scanners {
		t.Run(s.name, func(t *testing.T) {
			if s.got == nil {
				t.Fatalf("%s summary = nil, want %+v", s.name, s.want)
			}
			if !reflect.DeepEqual(*s.got, s.want) {
				t.Errorf("%s summary = %+v, want %+v", s.name, *s.got, s.want)
			}
		})
	}

	if out.TotalVulnerabilities != 18 {
		t.Errorf("TotalVulnerabilities = %d, want 18", out.TotalVulnerabilities)
	}
}

// TestPipelineSecuritySummary_OnlyOneScannerRan verifies that a pipeline whose
// report names one scanner answers with that scanner and leaves the other seven
// fields unset.
//
// Every other fixture in the package sends SAST and DAST, so nothing until now
// took the absent side of those two guards: a pipeline that runs only cluster
// image scanning is the ordinary shape for a project that builds an image and
// nothing else, and it must not be reported as having run a SAST scan.
func TestPipelineSecuritySummary_OnlyOneScannerRan(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportSummary": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": {
						"securityReportSummary": {
							"sast": null,
							"dast": null,
							"dependencyScanning": null,
							"containerScanning": null,
							"secretDetection": null,
							"coverageFuzzing": null,
							"apiFuzzing": null,
							"clusterImageScanning": {"vulnerabilitiesCount": 6, "scannedResourcesCount": 2, "scannedResourcesCsvPath": ""}
						}
					}
				}
			}`)
		},
	})

	out, err := PipelineSecuritySummary(context.Background(), testutil.NewTestClient(t, handler),
		PipelineSecuritySummaryInput{ProjectPath: "my-group/my-project", PipelineIID: "7"})
	if err != nil {
		t.Fatalf("PipelineSecuritySummary() error = %v", err)
	}

	want := PipelineSecuritySummaryOutput{
		ClusterImageScanning: &ScannerSummaryItem{VulnerabilitiesCount: 6, ScannedResourcesCount: 2},
		TotalVulnerabilities: 6,
	}
	if !reflect.DeepEqual(out.ClusterImageScanning, want.ClusterImageScanning) {
		t.Errorf("ClusterImageScanning = %+v, want %+v", out.ClusterImageScanning, want.ClusterImageScanning)
	}
	if out.TotalVulnerabilities != want.TotalVulnerabilities {
		t.Errorf("TotalVulnerabilities = %d, want %d", out.TotalVulnerabilities, want.TotalVulnerabilities)
	}
	absent := map[string]*ScannerSummaryItem{
		"sast": out.Sast, "dast": out.Dast, "dependency scanning": out.DependencyScanning,
		"container scanning": out.ContainerScanning, "secret detection": out.SecretDetection,
		"coverage fuzzing": out.CoverageFuzzing, "api fuzzing": out.APIFuzzing,
	}
	for name, got := range absent {
		t.Run(name+" did not run", func(t *testing.T) {
			if got != nil {
				t.Errorf("%s summary = %+v, want nil", name, got)
			}
		})
	}
}

// TestPipelineSecuritySummary_NullScannedResources_AreLeftOut verifies that a
// scanned resource GitLab answered as null is left out of the list rather
// than published as a request with no method and no address. GitLab nulls an
// item the credential may not read, with no error, and ScannedResource
// declares no fine-grained permission at 19.4.1, so a fine-grained token reads
// every scanned resource as null; the count GitLab sent beside the list still
// says how many there were (issue 1103).
func TestPipelineSecuritySummary_NullScannedResources_AreLeftOut(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportSummary": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"project": {"pipeline": {"securityReportSummary": {
				"dast": {"vulnerabilitiesCount": 0, "scannedResourcesCount": 3, "scannedResourcesCsvPath": "",
					"scannedResources": {"nodes": [null, {"requestMethod": "GET", "url": "https://app.example/login"}, null]}}
			}}}}`)
		},
	})

	out, err := PipelineSecuritySummary(context.Background(), testutil.NewTestClient(t, handler),
		PipelineSecuritySummaryInput{ProjectPath: "my-group/my-project", PipelineIID: "7"})
	if err != nil {
		t.Fatalf("PipelineSecuritySummary() error = %v", err)
	}
	want := &ScannerSummaryItem{
		ScannedResourcesCount: 3,
		ScannedResources:      []ScannedResourceItem{{RequestMethod: "GET", URL: "https://app.example/login"}},
	}
	if !reflect.DeepEqual(out.Dast, want) {
		t.Errorf("DAST = %+v, want %+v", out.Dast, want)
	}
}

// TestPipelineSecuritySummary_NullScans_AreLeftOut verifies the same of a
// scan, which GitLab authorizes on its own: a null one is no scan with an
// empty name and status.
func TestPipelineSecuritySummary_NullScans_AreLeftOut(t *testing.T) {
	out, err := PipelineSecuritySummary(t.Context(), answering(t, http.StatusOK, `{"data": {"project": {"pipeline": {"securityReportSummary": {
		"sast": {"vulnerabilitiesCount": 2, "scans": {"nodes": [null, {"name": "semgrep-sast", "status": "SUCCEEDED", "errors": [], "warnings": []}]}}
	}}}}}`), PipelineSecuritySummaryInput{ProjectPath: "g/p", PipelineIID: "7"})
	if err != nil {
		t.Fatalf("PipelineSecuritySummary() error = %v", err)
	}
	if out.Sast == nil || len(out.Sast.Scans) != 1 || out.Sast.Scans[0].Name != "semgrep-sast" {
		t.Errorf("SAST = %+v, want the one scan GitLab answered", out.Sast)
	}
}

// TestPipelineSecuritySummary_NullLists_AreCounted verifies that a list of
// scans or of scanned resources GitLab answered null, or the connection that
// holds it, is told on the card as one it left out, and that an empty one is
// not.
func TestPipelineSecuritySummary_NullLists_AreCounted(t *testing.T) {
	const (
		empty    = `{"nodes": []}`
		nullList = `{"nodes": null}`
	)
	for _, tt := range []struct{ name, scans, resources, want string }{
		{"the scans", nullList, empty, "answered 1 of the report's scans and scanned resources null"},
		{"the scanned resources", empty, nullList, "answered 1 of the report's scans and scanned resources null"},
		{"both", nullList, nullList, "answered 2 of the report's scans and scanned resources null"},
		{"the connection of the scanned resources", empty, `null`, "answered 1 of the report's scans and scanned resources null"},
		{"neither", empty, empty, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := PipelineSecuritySummary(t.Context(), answering(t, http.StatusOK, `{"data": {"project": {"pipeline": {"securityReportSummary": {
				"dast": {"vulnerabilitiesCount": 2, "scans": `+tt.scans+`, "scannedResources": `+tt.resources+`}
			}}}}}`), PipelineSecuritySummaryInput{ProjectPath: "g/p", PipelineIID: "7"})
			if err != nil {
				t.Fatalf("PipelineSecuritySummary() error = %v", err)
			}
			card := FormatPipelineSecuritySummaryMarkdown(out)
			if named := strings.Contains(card, "null with no error"); named != (tt.want != "") || !strings.Contains(card, tt.want) {
				t.Errorf("card = %s\nwant it to say %q", card, tt.want)
			}
		})
	}
}

// TestSeverityCounts_Capped_SayWhichCountsStopped counts with and without
// capped at every scope. GitLab stops each severity at 1001 and says nothing
// of it, so the count that stopped, and the total it is part of, have to be
// told from exact ones. A count above the cap was counted whole: GitLab
// ignores capped beside a filter that needs advanced search.
func TestSeverityCounts_Capped_SayWhichCountsStopped(t *testing.T) {
	const stopped = `{"critical": 1001, "high": 1000, "medium": 1002, "low": 1001, "info": 0, "unknown": 3}`
	cases := []struct {
		name, counts string
		params       map[string]any
		want         []string
		rows         string
	}{
		{"stopped", stopped, map[string]any{"capped": true}, []string{"critical", "low"}, "- **🔴 CRITICAL**: 1001 or more\n- **🟠 HIGH**: 1000\n- **🟡 MEDIUM**: 1002\n- **🔵 LOW**: 1001 or more\n- **ℹ️ INFO**: 0\n- **❓ UNKNOWN**: 3\n- **Total**: 4007 or more\n"},
		{"below the cap", countsAnswer, map[string]any{"capped": true}, nil, "- **Total**: 21\n"},
		{"capped false", stopped, map[string]any{"capped": false}, nil, "- **🔴 CRITICAL**: 1001\n"},
		{"not capped", stopped, nil, nil, "- **Total**: 4007\n"},
	}
	for _, scope := range filterScopes() {
		if scope.list {
			continue
		}
		for _, tc := range cases {
			t.Run(scope.action+", "+tc.name, func(t *testing.T) {
				counting := scope
				counting.answer = strings.Replace(scope.answer, countsAnswer, tc.counts, 1)
				params := maps.Clone(scope.base)
				maps.Copy(params, tc.params)
				answered, _, err := runScope(t, counting, params)
				if err != nil {
					t.Fatalf("error = %v", err)
				}
				out := answered.(SeverityCountOutput)
				if !slices.Equal(out.CappedSeverities, tc.want) {
					t.Errorf("capped_severities = %v, want %v", out.CappedSeverities, tc.want)
				}
				if card := FormatSeverityCountMarkdown(out); !strings.Contains(card, tc.rows) {
					t.Errorf("the card lacks %q:\n%s", tc.rows, card)
				}
			})
		}
	}
}

// TestPipelineSecuritySummary_PipelineNotFound verifies that the pipeline
// security summary returns an error when the specified pipeline does not exist.
func TestPipelineSecuritySummary_PipelineNotFound(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportSummary": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": null
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	_, err := PipelineSecuritySummary(context.Background(), client, PipelineSecuritySummaryInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "999",
	})
	if err == nil {
		t.Fatal("expected error for pipeline not found, got nil")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error = %q, want to contain 'not found'", err.Error())
	}
}

// TestPipelineSecuritySummary_ProjectNotFound verifies a nil project node
// returns a project-specific not-found error before pipeline processing.
func TestPipelineSecuritySummary_ProjectNotFound(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportSummary": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"project": null}`)
		},
	})
	client := testutil.NewTestClient(t, handler)

	_, err := PipelineSecuritySummary(context.Background(), client, PipelineSecuritySummaryInput{
		ProjectPath: "g/missing",
		PipelineIID: "42",
	})
	if err == nil {
		t.Fatal("expected project not found error")
	}
	if !strings.Contains(err.Error(), "project \"g/missing\" not found") {
		t.Fatalf("error = %q, want project not found message", err.Error())
	}
}

// TestPipelineSecuritySummary_NothingAnswered_SaysWhy verifies that a report
// GitLab gave no scan type of is an error naming its reason, or what a report
// withheld with none means, and never a pipeline no scan ran in or a project
// or pipeline that does not exist.
func TestPipelineSecuritySummary_NothingAnswered_SaysWhy(t *testing.T) {
	const reason = `, "errors": [{"message": "Query is too complex"}]`
	for _, tc := range []struct{ name, project, errs, want string }{
		{"the project, with a reason", `null`, reason, "GraphQL errors: Query is too complex"},
		{"the pipeline, with a reason", `{"pipeline": null}`, reason, "GraphQL errors: Query is too complex"},
		{"the report, with a reason", `{"pipeline": {"securityReportSummary": null}}`, reason, "GraphQL errors: Query is too complex"},
		{"every scan type, with a reason", `{"pipeline": {"securityReportSummary": {"sast": null, "dast": null}}}`, reason, "GraphQL errors: Query is too complex"},
		{"the report, with none", `{"pipeline": {"securityReportSummary": null}}`, "", `the security report of pipeline "7" in project "g/p" as null with no error, so what its scans found is unknown` + projectCountRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := PipelineSecuritySummary(t.Context(), answering(t, http.StatusOK, `{"data": {"project": `+tc.project+`}`+tc.errs+`}`),
				PipelineSecuritySummaryInput{ProjectPath: "g/p", PipelineIID: "7"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("PipelineSecuritySummary() = %+v, %v, want an error saying %q", out, err, tc.want)
			}
		})
	}
}

// TestPipelineSecuritySummary_NoSecurityScans verifies that a pipeline
// without security scans, which GitLab answers with every scan type null,
// returns zero scanner entries.
func TestPipelineSecuritySummary_NoSecurityScans(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportSummary": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{
				"project": {
					"pipeline": {
						"securityReportSummary": {"sast": null, "dast": null}
					}
				}
			}`)
		},
	})

	client := testutil.NewTestClient(t, handler)
	out, err := PipelineSecuritySummary(context.Background(), client, PipelineSecuritySummaryInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "10",
	})
	if err != nil {
		t.Fatalf("PipelineSecuritySummary() error = %v", err)
	}
	if out.TotalVulnerabilities != 0 {
		t.Errorf("TotalVulnerabilities = %d, want 0", out.TotalVulnerabilities)
	}
	if out.Sast != nil {
		t.Errorf("expected nil SAST, got %+v", out.Sast)
	}
}

// TestPipelineSecuritySummary_MissingProjectPath verifies that the pipeline
// security summary returns a validation error when project_path is missing.
func TestPipelineSecuritySummary_MissingProjectPath(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := PipelineSecuritySummary(context.Background(), client, PipelineSecuritySummaryInput{
		PipelineIID: "42",
	})
	if err == nil {
		t.Fatal("expected error for empty project_path, got nil")
	}
}

// TestPipelineSecuritySummary_MissingPipelineIID verifies that the pipeline
// security summary returns a validation error when pipeline_iid is missing.
func TestPipelineSecuritySummary_MissingPipelineIID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := PipelineSecuritySummary(context.Background(), client, PipelineSecuritySummaryInput{
		ProjectPath: "my-group/my-project",
	})
	if err == nil {
		t.Fatal("expected error for empty pipeline_iid, got nil")
	}
}

// TestPipelineSecuritySummary_ServerError verifies that the pipeline security
// summary propagates errors when the GraphQL API returns a server error.
func TestPipelineSecuritySummary_ServerError(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"securityReportSummary": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "bad request", http.StatusBadRequest)
		},
	})

	client := testutil.NewTestClient(t, handler)
	_, err := PipelineSecuritySummary(context.Background(), client, PipelineSecuritySummaryInput{
		ProjectPath: "my-group/my-project",
		PipelineIID: "42",
	})
	if err == nil {
		t.Fatal("expected error on server error, got nil")
	}
}

// Markdown formatter tests.

// severityCountHints is the guidance section every severity-count card closes
// with.
const severityCountHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'vulnerability.list' to read the vulnerabilities behind these counts\n" +
	"- Use action 'vulnerability.pipeline_security_summary' to see what one pipeline's scanners reported\n"

// TestFormatSeverityCountMarkdown_WithCounts verifies that the severity counts
// render as the card of one object, each row labeled with the badge the
// security domains share — the UNKNOWN level included, which the package's own
// severity table had no answer for.
func TestFormatSeverityCountMarkdown_WithCounts(t *testing.T) {
	out := SeverityCountOutput{
		Critical: 5, High: 12, Medium: 23, Low: 8, Info: 3, Unknown: 1, Total: 52,
	}

	want := "## Vulnerability Severity Counts\n\n" +
		"- **🔴 CRITICAL**: 5\n" +
		"- **🟠 HIGH**: 12\n" +
		"- **🟡 MEDIUM**: 23\n" +
		"- **🔵 LOW**: 8\n" +
		"- **ℹ️ INFO**: 3\n" +
		"- **❓ UNKNOWN**: 1\n" +
		"- **Total**: 52\n" +
		severityCountHints

	if got := FormatSeverityCountMarkdown(out); got != want {
		t.Errorf("FormatSeverityCountMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatSeverityCountMarkdown_AllZero verifies that a clean project still
// renders every row: zero is the answer a reader came for, so it is written
// rather than left out as an absent value would be.
func TestFormatSeverityCountMarkdown_AllZero(t *testing.T) {
	want := "## Vulnerability Severity Counts\n\n" +
		"- **🔴 CRITICAL**: 0\n" +
		"- **🟠 HIGH**: 0\n" +
		"- **🟡 MEDIUM**: 0\n" +
		"- **🔵 LOW**: 0\n" +
		"- **ℹ️ INFO**: 0\n" +
		"- **❓ UNKNOWN**: 0\n" +
		"- **Total**: 0\n" +
		severityCountHints

	if got := FormatSeverityCountMarkdown(SeverityCountOutput{}); got != want {
		t.Errorf("FormatSeverityCountMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatPipelineSecuritySummaryMarkdown_WithScanners verifies that the
// scanners that ran render as one table — a collection of objects that share
// columns — with the total below it and the hints last.
func TestFormatPipelineSecuritySummaryMarkdown_WithScanners(t *testing.T) {
	out := PipelineSecuritySummaryOutput{
		Sast:                 &ScannerSummaryItem{VulnerabilitiesCount: 10, ScannedResourcesCount: 150},
		Dast:                 &ScannerSummaryItem{VulnerabilitiesCount: 3, ScannedResourcesCount: 50},
		TotalVulnerabilities: 13,
	}

	want := "## Pipeline Security Report Summary\n\n" +
		"| Scanner | Vulnerabilities | Scanned Resources | Scans |\n" +
		"| --- | --- | --- | --- |\n" +
		"| SAST | 10 | 150 |  |\n" +
		"| DAST | 3 | 50 |  |\n\n" +
		"**Total Vulnerabilities: 13**\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'security_finding.list' to read the findings these scanners reported\n" +
		"- Use action 'vulnerability.severity_count' to see the project's counts by severity\n"

	if got := FormatPipelineSecuritySummaryMarkdown(out); got != want {
		t.Errorf("FormatPipelineSecuritySummaryMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatPipelineSecuritySummaryMarkdown_Empty verifies that a pipeline
// with no security scan renders the sentence saying so rather than an empty
// table.
func TestFormatPipelineSecuritySummaryMarkdown_Empty(t *testing.T) {
	want := "## Pipeline Security Report Summary\n\nNo security scans ran in this pipeline.\n"
	if got := FormatPipelineSecuritySummaryMarkdown(PipelineSecuritySummaryOutput{}); got != want {
		t.Errorf("FormatPipelineSecuritySummaryMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatPipelineSecuritySummaryMarkdown_CleanScanIsNotNoScan verifies that
// a scanner which ran and found nothing renders its row, rather than the
// sentence reserved for a pipeline that ran no scan at all.
//
// Both conditions on that sentence have to hold together: read as "or", the
// commonest good result a project can have, a scan that came back clean,
// would be reported to the model as a pipeline with no security scanning, which
// is the opposite claim.
func TestFormatPipelineSecuritySummaryMarkdown_CleanScanIsNotNoScan(t *testing.T) {
	out := PipelineSecuritySummaryOutput{
		Sast:                 &ScannerSummaryItem{VulnerabilitiesCount: 0, ScannedResourcesCount: 150},
		TotalVulnerabilities: 0,
	}

	want := "## Pipeline Security Report Summary\n\n" +
		"| Scanner | Vulnerabilities | Scanned Resources | Scans |\n" +
		"| --- | --- | --- | --- |\n" +
		"| SAST | 0 | 150 |  |\n\n" +
		"**Total Vulnerabilities: 0**\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'security_finding.list' to read the findings these scanners reported\n" +
		"- Use action 'vulnerability.severity_count' to see the project's counts by severity\n"

	if got := FormatPipelineSecuritySummaryMarkdown(out); got != want {
		t.Errorf("FormatPipelineSecuritySummaryMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatPipelineSecuritySummaryMarkdown_ScansTheirMessagesAndResources
// verifies the whole summary a pipeline with failing and requesting scans
// renders: each scan named with how it ended in its scanner's row, every error
// and warning an analyzer wrote as a row of its own under its scanner and scan,
// and the resources a DAST scan requested, with GitLab's text escaped wherever
// it lands in a cell.
//
// It is the half of the summary that tells a clean result from a scan that
// failed: a scanner reporting no vulnerabilities because its report was
// refused reads, without it, exactly like one that found nothing.
func TestFormatPipelineSecuritySummaryMarkdown_ScansTheirMessagesAndResources(t *testing.T) {
	out := PipelineSecuritySummaryOutput{
		Sast: &ScannerSummaryItem{
			VulnerabilitiesCount: 0,
			Scans: []ScanItem{
				{Name: "semgrep-sast", Status: "SUCCEEDED", Warnings: []string{"2 files | skipped"}},
				{Name: "kics-sast", Status: "REPORT_ERROR", Errors: []string{"schema 13.0 unsupported"}},
			},
		},
		Dast: &ScannerSummaryItem{
			VulnerabilitiesCount:  1,
			ScannedResourcesCount: 2,
			Scans:                 []ScanItem{{Name: "dast", Status: "SUCCEEDED"}},
			ScannedResources: []ScannedResourceItem{
				{RequestMethod: "GET", URL: "https://app.example/login"},
				{RequestMethod: "POST", URL: "https://app.example/session"},
			},
		},
		TotalVulnerabilities: 1,
	}

	want := "## Pipeline Security Report Summary\n\n" +
		"| Scanner | Vulnerabilities | Scanned Resources | Scans |\n" +
		"| --- | --- | --- | --- |\n" +
		"| SAST | 0 | 0 | semgrep-sast (SUCCEEDED), kics-sast (REPORT_ERROR) |\n" +
		"| DAST | 1 | 2 | dast (SUCCEEDED) |\n\n" +
		"**Total Vulnerabilities: 1**\n\n" +
		"### Scan Errors and Warnings\n\n" +
		"| Scanner | Scan | Kind | Message |\n" +
		"| --- | --- | --- | --- |\n" +
		"| SAST | semgrep-sast | warning | 2 files &#124; skipped |\n" +
		"| SAST | kics-sast | error | schema 13.0 unsupported |\n\n" +
		"### Scanned Resources\n\n" +
		"| Scanner | Method | URL |\n" +
		"| --- | --- | --- |\n" +
		"| DAST | GET | https\\://app.example/login |\n" +
		"| DAST | POST | https\\://app.example/session |\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'security_finding.list' to read the findings these scanners reported\n" +
		"- Use action 'vulnerability.severity_count' to see the project's counts by severity\n"

	if got := FormatPipelineSecuritySummaryMarkdown(out); got != want {
		t.Errorf("FormatPipelineSecuritySummaryMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}
