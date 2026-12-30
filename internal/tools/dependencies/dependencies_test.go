// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// dependencies_test.go contains unit tests for GitLab project dependency
// listing operations. Tests use httptest to mock the GitLab Dependencies API.
package dependencies

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestListDeps validates the ListDeps handler across success, validation,
// context cancellation, API error, empty results, pagination, and filter paths.
func TestListDeps(t *testing.T) {
	tests := []struct {
		name     string
		input    ListInput
		handler  http.Handler
		wantErr  bool
		validate func(t *testing.T, out ListOutput)
	}{
		{
			name:  "returns dependencies with vulnerabilities and licenses",
			input: ListInput{ProjectID: "42"},
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertRequestMethod(t, r, http.MethodGet)
				testutil.AssertRequestPath(t, r, "/api/v4/projects/42/dependencies")
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[
					{"name":"rails","version":"7.0.4","package_manager":"bundler","dependency_file_path":"Gemfile.lock","vulnerabilities":[{"name":"CVE-2026-001","severity":"high","id":1,"url":"https://vuln.example.com/1"}],"licenses":[{"name":"MIT","url":"https://mit.example.com"}]}
				]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			}),
			validate: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Dependencies) != 1 {
					t.Fatalf("got %d deps, want 1", len(out.Dependencies))
				}
				assertRailsDependency(t, out.Dependencies[0])
				if out.Pagination.TotalItems != 1 {
					t.Errorf("total = %d, want 1", out.Pagination.TotalItems)
				}
			},
		},
		{
			name:  "sends package_manager filter to API",
			input: ListInput{ProjectID: "42", PackageManager: "npm"},
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertRequestPath(t, r, "/api/v4/projects/42/dependencies")
				pm := r.URL.Query().Get("package_manager")
				if pm != "npm" {
					t.Errorf("package_manager query = %q, want %q", pm, "npm")
				}
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
					testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
			}),
			validate: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Dependencies) != 0 {
					t.Errorf("got %d deps, want 0", len(out.Dependencies))
				}
			},
		},
		{
			name: "sends pagination parameters to API",
			input: ListInput{
				ProjectID:       "42",
				PaginationInput: paginationInput(2, 50),
			},
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertQueryParam(t, r, "page", "2")
				testutil.AssertQueryParam(t, r, "per_page", "50")
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
					testutil.PaginationHeaders{Page: "2", PerPage: "50", Total: "100", TotalPages: "2"})
			}),
			validate: func(t *testing.T, out ListOutput) {
				t.Helper()
				if out.Pagination.Page != 2 {
					t.Errorf("page = %d, want 2", out.Pagination.Page)
				}
			},
		},
		{
			name: "sends no order_by or sort, which the route does not declare",
			input: ListInput{
				ProjectID: "42",
			},
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertQueryParam(t, r, "order_by", "")
				testutil.AssertQueryParam(t, r, "sort", "")
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
					testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
			}),
			validate: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Dependencies) != 0 {
					t.Errorf("got %d deps, want 0", len(out.Dependencies))
				}
			},
		},
		{
			name:  "returns empty list when no dependencies found",
			input: ListInput{ProjectID: "42"},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
					testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
			}),
			validate: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Dependencies) != 0 {
					t.Errorf("got %d deps, want 0", len(out.Dependencies))
				}
			},
		},
		{
			name:    "returns error when project_id is empty",
			input:   ListInput{},
			wantErr: true,
		},
		{
			name:  "returns error on API failure",
			input: ListInput{ProjectID: "42"},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
			}),
			wantErr: true,
		},
		{
			name:  "returns error on 404 not found",
			input: ListInput{ProjectID: "999"},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Project Not Found"}`)
			}),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := tt.handler
			if handler == nil {
				handler = testutil.ForbiddenHandler(t)
			}
			client := testutil.NewTestClient(t, handler)
			out, err := ListDeps(context.Background(), client, tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.validate != nil {
				tt.validate(t, out)
			}
		})
	}
}

func assertRailsDependency(t *testing.T, d Output) {
	t.Helper()
	if d.Name != "rails" {
		t.Errorf("name = %q, want %q", d.Name, "rails")
	}
	if d.PackageManager != "bundler" {
		t.Errorf("pm = %q, want %q", d.PackageManager, "bundler")
	}
	if d.Version != "7.0.4" {
		t.Errorf("version = %q, want %q", d.Version, "7.0.4")
	}
	if d.DependencyFilePath != "Gemfile.lock" {
		t.Errorf("path = %q, want %q", d.DependencyFilePath, "Gemfile.lock")
	}
	assertRailsDependencyVulnerability(t, d)
	assertRailsDependencyLicense(t, d)
}

func assertRailsDependencyVulnerability(t *testing.T, d Output) {
	t.Helper()
	if len(d.Vulnerabilities) != 1 {
		t.Fatalf("got %d vulns, want 1", len(d.Vulnerabilities))
	}
	if d.Vulnerabilities[0].Name != "CVE-2026-001" {
		t.Errorf("vuln name = %q, want %q", d.Vulnerabilities[0].Name, "CVE-2026-001")
	}
	if d.Vulnerabilities[0].Severity != "high" {
		t.Errorf("vuln severity = %q, want %q", d.Vulnerabilities[0].Severity, "high")
	}
	if d.Vulnerabilities[0].URL != "https://vuln.example.com/1" {
		t.Errorf("vuln url = %q", d.Vulnerabilities[0].URL)
	}
}

func assertRailsDependencyLicense(t *testing.T, d Output) {
	t.Helper()
	if len(d.Licenses) != 1 {
		t.Fatalf("got %d licenses, want 1", len(d.Licenses))
	}
	if d.Licenses[0].Name != "MIT" {
		t.Errorf("license = %q, want %q", d.Licenses[0].Name, "MIT")
	}
}

// TestListDeps_CancelledContext verifies the ListDeps_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestListDeps_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := ListDeps(ctx, client, ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestCreateExport verifies the CreateExport handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreateExport(t *testing.T) {
	tests := []struct {
		name     string
		input    CreateExportInput
		handler  http.Handler
		wantErr  bool
		validate func(t *testing.T, out ExportOutput)
	}{
		{
			name:  "creates export successfully",
			input: CreateExportInput{PipelineID: 100},
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertRequestMethod(t, r, http.MethodPost)
				testutil.AssertRequestPath(t, r, "/api/v4/pipelines/100/dependency_list_exports")
				testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"has_finished":false,"self":"https://gitlab.example.com/api/v4/dependency_list_exports/1","download":""}`)
			}),
			validate: func(t *testing.T, out ExportOutput) {
				t.Helper()
				if out.ID != 1 {
					t.Errorf("ID = %d, want 1", out.ID)
				}
				if out.HasFinished {
					t.Error("expected has_finished to be false")
				}
				if out.Self == "" {
					t.Error("expected self URL to be set")
				}
			},
		},
		{
			name:  "creates export with explicit export_type",
			input: CreateExportInput{PipelineID: 200, ExportType: "sbom"},
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertRequestMethod(t, r, http.MethodPost)
				testutil.RespondJSON(w, http.StatusCreated, `{"id":2,"has_finished":false,"self":"https://gitlab.example.com/api/v4/dependency_list_exports/2","download":""}`)
			}),
			validate: func(t *testing.T, out ExportOutput) {
				t.Helper()
				if out.ID != 2 {
					t.Errorf("ID = %d, want 2", out.ID)
				}
			},
		},
		{
			name:    "returns error when pipeline_id is zero",
			input:   CreateExportInput{PipelineID: 0},
			wantErr: true,
		},
		{
			name:    "returns error when pipeline_id is negative",
			input:   CreateExportInput{PipelineID: -1},
			wantErr: true,
		},
		{
			name:  "returns error on API failure",
			input: CreateExportInput{PipelineID: 100},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
			}),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := tt.handler
			if handler == nil {
				handler = testutil.ForbiddenHandler(t)
			}
			client := testutil.NewTestClient(t, handler)
			out, err := CreateExport(context.Background(), client, tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.validate != nil {
				tt.validate(t, out)
			}
		})
	}
}

// TestCreateExport_ExportType_ReachesGitLabAsTheCallerSetIt checks which value
// the export_type input ends up carrying on the wire.
//
// client-go fills export_type with "sbom" whenever the option is left nil, so
// the handler's whole job here is to set the option exactly when the caller
// named a type and to leave it alone exactly when they did not. Getting that
// the wrong way round is invisible in the response — GitLab answers with an
// export either way — and costs the caller either the format they asked for or
// an empty export_type nobody chose. The assertion is on the request rather
// than on the output for that reason: the output cannot tell the two apart.
func TestCreateExport_ExportType_ReachesGitLabAsTheCallerSetIt(t *testing.T) {
	tests := []struct {
		name  string
		input CreateExportInput
		want  string
	}{
		{
			name:  "the type the caller named is the type sent",
			input: CreateExportInput{PipelineID: 100, ExportType: "dependency_list"},
			want:  "dependency_list",
		},
		{
			name:  "naming no type leaves the SDK default in place",
			input: CreateExportInput{PipelineID: 100},
			want:  "sbom",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request body: %v", err)
					testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"undecodable body"}`)
					return
				}
				got, ok := body["export_type"]
				if !ok {
					t.Errorf("request carries no export_type at all, want %q; body: %v", tt.want, body)
				} else if s, isString := got.(string); !isString || s != tt.want {
					t.Errorf("export_type = %v, want %q", got, tt.want)
				}
				testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"has_finished":false,"self":"https://gitlab.example.com/api/v4/dependency_list_exports/1","download":""}`)
			}))

			if _, err := CreateExport(context.Background(), client, tt.input); err != nil {
				t.Fatalf("CreateExport() error: %v", err)
			}
		})
	}
}

// TestCreateExport_CancelledContext verifies the CreateExport_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestCreateExport_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := CreateExport(ctx, client, CreateExportInput{PipelineID: 100})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestCreateExport_NotFoundHint verifies that missing pipeline IDs return
// actionable guidance for finding a valid pipeline before retrying the export.
func TestCreateExport_NotFoundHint(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Pipeline Not Found"}`)
	}))

	_, err := CreateExport(context.Background(), client, CreateExportInput{PipelineID: 999})
	if err == nil {
		t.Fatal("expected error for missing pipeline")
	}
	errText := err.Error()
	// The capability the hint sends a reader to is named by its canonical
	// action ID, which every surface resolves, rather than by the meta tool
	// and an action argument, which only one of the three registers.
	for _, want := range []string{"pipeline_id", "pipeline.latest", "dependency scanning", "SBOM"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(errText, want) {
				t.Fatalf("error missing %q: %v", want, err)
			}
		})
	}
}

// TestGetExport verifies the GetExport handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetExport(t *testing.T) {
	tests := []struct {
		name     string
		input    GetExportInput
		handler  http.Handler
		wantErr  bool
		validate func(t *testing.T, out ExportOutput)
	}{
		{
			name:  "returns finished export with download URL",
			input: GetExportInput{ExportID: 1},
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertRequestMethod(t, r, http.MethodGet)
				testutil.AssertRequestPath(t, r, "/api/v4/dependency_list_exports/1")
				testutil.RespondJSON(w, http.StatusOK, `{"id":1,"has_finished":true,"self":"https://gitlab.example.com/api/v4/dependency_list_exports/1","download":"https://gitlab.example.com/api/v4/dependency_list_exports/1/download"}`)
			}),
			validate: func(t *testing.T, out ExportOutput) {
				t.Helper()
				if out.ID != 1 {
					t.Errorf("ID = %d, want 1", out.ID)
				}
				if !out.HasFinished {
					t.Error("expected has_finished to be true")
				}
				if out.Download == "" {
					t.Error("expected download URL to be set")
				}
			},
		},
		{
			name:  "returns unfinished export",
			input: GetExportInput{ExportID: 2},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"id":2,"has_finished":false,"self":"https://gitlab.example.com/api/v4/dependency_list_exports/2","download":""}`)
			}),
			validate: func(t *testing.T, out ExportOutput) {
				t.Helper()
				if out.HasFinished {
					t.Error("expected has_finished to be false")
				}
			},
		},
		{
			name:  "reads GitLab 17.9's 202 without a body as an unfinished export",
			input: GetExportInput{ExportID: 2},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusAccepted)
			}),
			validate: func(t *testing.T, out ExportOutput) {
				t.Helper()
				if !reflect.DeepEqual(out, ExportOutput{ID: 2}) {
					t.Errorf("out = %+v, want export 2 unfinished with no status", out)
				}
			},
		},
		{
			name:  "reads a 202 whose body is the status code as an unfinished export",
			input: GetExportInput{ExportID: 2},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusAccepted, `202`)
			}),
			validate: func(t *testing.T, out ExportOutput) {
				t.Helper()
				if !reflect.DeepEqual(out, ExportOutput{ID: 2}) {
					t.Errorf("out = %+v, want export 2 unfinished with no status", out)
				}
			},
		},
		{
			name:  "reads a 202 cut short as an unfinished export",
			input: GetExportInput{ExportID: 2},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondCutShort(w, http.StatusAccepted)
			}),
			validate: func(t *testing.T, out ExportOutput) {
				t.Helper()
				if !reflect.DeepEqual(out, ExportOutput{ID: 2}) {
					t.Errorf("out = %+v, want export 2 unfinished with no status", out)
				}
			},
		},
		{
			name:  "returns error for a finished export cut short",
			input: GetExportInput{ExportID: 2},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondCutShort(w, http.StatusOK)
			}),
			wantErr: true,
		},
		{
			name:    "returns error when export_id is zero",
			input:   GetExportInput{ExportID: 0},
			wantErr: true,
		},
		{
			name:    "returns error when export_id is negative",
			input:   GetExportInput{ExportID: -5},
			wantErr: true,
		},
		{
			name:  "returns error on API 404",
			input: GetExportInput{ExportID: 999},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
			}),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := tt.handler
			if handler == nil {
				handler = testutil.ForbiddenHandler(t)
			}
			client := testutil.NewTestClient(t, handler)
			out, err := GetExport(context.Background(), client, tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.validate != nil {
				tt.validate(t, out)
			}
		})
	}
}

// exportJSON is a dependency list export as API::Entities::DependencyListExport
// renders it, with every one of its eight fields and no two values alike.
const exportJSON = `{"id":7,"status":"running","has_finished":false,"export_type":"cyclonedx","send_email":true,` +
	`"expires_at":"2026-10-19T10:00:00.000Z","self":"https://gitlab.example.com/api/v4/dependency_list_exports/7",` +
	`"download":"https://gitlab.example.com/api/v4/dependency_list_exports/7/download"}`

// TestExport_CreateAndGet_PublishWhatGitLabSends verifies that the create
// and the status read publish the export's status, type, mail flag and
// expiry, which client-go's DependencyListExport does not model and the
// handlers read off the captured response. The hints tell a caller to wait
// for status finished, and the output used to carry only has_finished.
func TestExport_CreateAndGet_PublishWhatGitLabSends(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, exportJSON)
	}))
	created, err := CreateExport(t.Context(), client, CreateExportInput{PipelineID: 3})
	if err != nil {
		t.Fatalf("CreateExport: %v", err)
	}
	got, err := GetExport(t.Context(), client, GetExportInput{ExportID: 7})
	if err != nil {
		t.Fatalf("GetExport: %v", err)
	}
	want := ExportOutput{
		ID: 7, Status: "running", HasFinished: false, ExportType: "cyclonedx", SendEmail: true,
		ExpiresAt: "2026-10-19T10:00:00Z",
		Self:      "https://gitlab.example.com/api/v4/dependency_list_exports/7",
		Download:  "https://gitlab.example.com/api/v4/dependency_list_exports/7/download",
	}
	for name, out := range map[string]ExportOutput{"create": created, "get": got} {
		t.Run(name, func(t *testing.T) {
			if !reflect.DeepEqual(out, want) {
				t.Errorf("%s = %+v, want %+v", name, out, want)
			}
		})
	}
}

// TestExport_UndecodableCapture_IsAnError verifies that an answer whose
// fields beyond client-go's do not decode is reported, not dropped.
func TestExport_UndecodableCapture_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":7,"status":5}`)
	}))
	if _, err := GetExport(t.Context(), client, GetExportInput{ExportID: 7}); err == nil {
		t.Error("GetExport with an undecodable status succeeded, want an error")
	}
	if _, err := CreateExport(t.Context(), client, CreateExportInput{PipelineID: 3}); err == nil {
		t.Error("CreateExport with an undecodable status succeeded, want an error")
	}
}

// TestDownloadExport_BodyOverTheCeiling_IsRefusedNotTruncated verifies that
// an SBOM larger than the shared download ceiling is refused with the way
// out, and that one past the old 1 MiB cut comes back whole and parses. The
// download used to keep the first MiB and return it as a complete export, a
// CycloneDX document cut mid-string that json could not parse.
func TestDownloadExport_BodyOverTheCeiling_IsRefusedNotTruncated(t *testing.T) {
	big := `{"bomFormat":"CycloneDX","components":["` + strings.Repeat("x", 1<<20) + `"]}`
	for _, tc := range []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"past the old 1 MiB cut", big, false},
		{"at the ceiling", `"` + strings.Repeat("x", toolutil.MaxDownloadBytes-2) + `"`, false},
		{"one byte over the ceiling", strings.Repeat("x", toolutil.MaxDownloadBytes+1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, tc.body)
			}))
			out, err := DownloadExport(t.Context(), client, DownloadExportInput{ExportID: 7})
			if !tc.wantErr {
				if err != nil || out.Content != tc.body || !json.Valid([]byte(out.Content)) {
					t.Fatalf("DownloadExport() = %d bytes, %v, want the whole document", len(out.Content), err)
				}
				return
			}
			if err == nil {
				t.Fatalf("DownloadExport() returned %d bytes, want a refusal", len(out.Content))
			}
			if !strings.Contains(err.Error(), "GET /dependency_list_exports/:id/download") {
				t.Errorf("DownloadExport() error = %v, want it to name the way out", err)
			}
		})
	}
}

// TestDownloadExport_ResponseOverTheClientCeiling_NamesTheWayOut verifies
// that a body the client-wide response ceiling stopped is answered with the
// same way out.
func TestDownloadExport_ResponseOverTheClientCeiling_NamesTheWayOut(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, 4096))
	}))
	client.SetMaxResponseBytes(1024)
	_, err := DownloadExport(t.Context(), client, DownloadExportInput{ExportID: 7})
	if err == nil || !strings.Contains(err.Error(), "download it from GitLab directly") {
		t.Fatalf("DownloadExport() error = %v, want it to name the way out", err)
	}
}

// TestGetExport_CancelledContext verifies the GetExport_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetExport_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := GetExport(ctx, client, GetExportInput{ExportID: 1})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestDownloadExport verifies the DownloadExport handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDownloadExport(t *testing.T) {
	tests := []struct {
		name     string
		input    DownloadExportInput
		handler  http.Handler
		wantErr  bool
		validate func(t *testing.T, out DownloadOutput)
	}{
		{
			name:  "downloads SBOM content successfully",
			input: DownloadExportInput{ExportID: 1},
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertRequestMethod(t, r, http.MethodGet)
				testutil.AssertRequestPath(t, r, "/api/v4/dependency_list_exports/1/download")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"bomFormat":"CycloneDX","specVersion":"1.4","components":[]}`)
			}),
			validate: func(t *testing.T, out DownloadOutput) {
				t.Helper()
				if !strings.Contains(out.Content, "CycloneDX") {
					t.Errorf("content missing CycloneDX, got %q", out.Content)
				}
			},
		},
		{
			name:  "downloads empty content",
			input: DownloadExportInput{ExportID: 2},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}),
			validate: func(t *testing.T, out DownloadOutput) {
				t.Helper()
				if out.Content != "" {
					t.Errorf("content = %q, want empty", out.Content)
				}
			},
		},
		{
			name:    "returns error when export_id is zero",
			input:   DownloadExportInput{ExportID: 0},
			wantErr: true,
		},
		{
			name:    "returns error when export_id is negative",
			input:   DownloadExportInput{ExportID: -1},
			wantErr: true,
		},
		{
			name:  "returns error on API 404",
			input: DownloadExportInput{ExportID: 999},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
			}),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := tt.handler
			if handler == nil {
				handler = testutil.ForbiddenHandler(t)
			}
			client := testutil.NewTestClient(t, handler)
			out, err := DownloadExport(context.Background(), client, tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.validate != nil {
				tt.validate(t, out)
			}
		})
	}
}

// TestDownloadExport_CancelledContext verifies the DownloadExport_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDownloadExport_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := DownloadExport(ctx, client, DownloadExportInput{ExportID: 1})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestDownloadExport_ReadError covers the io.ReadAll error path in DownloadExport
// by sending a chunked response that abruptly closes the connection mid-stream.
func TestDownloadExport_ReadError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "999999")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		if hj, ok := w.(http.Hijacker); ok {
			conn, _, _ := hj.Hijack()
			conn.Close()
		}
	}))
	_, err := DownloadExport(context.Background(), client, DownloadExportInput{ExportID: 1})
	if err == nil {
		t.Fatal("expected error from io.ReadAll on broken body, got nil")
	}
}

// paginationInput is a helper that builds a toolutil.PaginationInput with page and perPage.
func paginationInput(page, perPage int) toolutil.PaginationInput {
	return toolutil.PaginationInput{Page: page, PerPage: perPage}
}

// --- Markdown Formatter Tests ---

// depListHeader is the dependency table's header and delimiter rows, and
// depListHints the guidance the list closes with.
const (
	depListHeader = "| Name | Version | Package Manager | Vulns | Licenses | Malware |\n" +
		"| --- | --- | --- | --- | --- | --- |\n"
	depListHints = "\n---\n💡 **Next steps:**\n" +
		"- Use `dependency.export_create` to export the whole list as a CycloneDX SBOM\n"
)

// TestFormatListMarkdown validates Markdown rendering for dependency lists,
// covering empty lists, single items, multiple items with
// vulnerabilities/licenses, and the three answers the malware column carries.
//
// Every case pins the whole response: the heading, the table, the pagination
// footer and the guidance are one document, and a substring assertion cannot
// see a row that landed outside the table it belongs to.
func TestFormatListMarkdown(t *testing.T) {
	tests := []struct {
		name  string
		input ListOutput
		want  string
	}{
		{
			name:  "renders empty list",
			input: ListOutput{},
			want:  "No dependencies found.\n",
		},
		{
			name: "renders single dependency without vulns or licenses",
			input: ListOutput{
				Dependencies: []Output{
					{Name: "lodash", Version: "4.17.21", PackageManager: "npm", DependencyFilePath: "package-lock.json"},
				},
			},
			want: "## Project Dependencies (1)\n\n" + depListHeader +
				"| lodash | 4.17.21 | npm | 0 | 0 | - |\n" + depListHints,
		},
		{
			name: "renders dependency with vulnerabilities and licenses",
			input: ListOutput{
				Dependencies: []Output{
					{
						Name: "rails", Version: "7.0.4", PackageManager: "bundler",
						DependencyFilePath: "Gemfile.lock",
						Vulnerabilities:    []VulnerabilityOutput{{Name: "CVE-1", Severity: "high", ID: 1}},
						Licenses:           []LicenseOutput{{Name: "MIT", URL: "https://mit.example.com"}},
						Malware:            new(false),
					},
				},
			},
			want: "## Project Dependencies (1)\n\n" + depListHeader +
				"| rails | 7.0.4 | bundler | 1 | 1 | " + toolutil.EmojiSuccess + " clear |\n" + depListHints,
		},
		{
			name: "renders a malware detection with the warning sign, never a tick",
			input: ListOutput{
				Dependencies: []Output{
					{Name: "evil", Version: "1.0.0", PackageManager: "npm", Malware: new(true)},
				},
			},
			want: "## Project Dependencies (1)\n\n" + depListHeader +
				"| evil | 1.0.0 | npm | 0 | 0 | " + toolutil.EmojiWarning + " detected |\n" + depListHints,
		},
		{
			name: "renders multiple dependencies with the total GitLab sent",
			input: ListOutput{
				Dependencies: []Output{
					{Name: "react", Version: "18.2.0", PackageManager: "npm"},
					{Name: "vue", Version: "3.3.0", PackageManager: "npm"},
				},
				Pagination: toolutil.PaginationOutput{Page: 1, PerPage: 2, TotalItems: 45, TotalPages: 23, HasMore: true, NextPage: 2},
			},
			want: "## Project Dependencies (45)\n\n" +
				"Showing 2 of 45 results (page 1 of 23)\n\n" + depListHeader +
				"| react | 18.2.0 | npm | 0 | 0 | - |\n" +
				"| vue | 3.3.0 | npm | 0 | 0 | - |\n" +
				"\nPage 1 of 23 | 45 items total | 2 per page\n" + depListHints,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatListMarkdown(tt.input); got != tt.want {
				t.Errorf("FormatListMarkdown() =\n%q\nwant:\n%q", got, tt.want)
			}
		})
	}
}

// TestFormatExportMarkdown verifies the ExportMarkdown Markdown formatter for a representative export input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatExportMarkdown(t *testing.T) {
	const (
		heading = "## Dependency List Export\n\n"
		hints   = "\n---\n💡 **Next steps:**\n" +
			"- Use `dependency.export_download` once it has finished. A failed export has nothing to download\n"
	)
	tests := []struct {
		name  string
		input ExportOutput
		want  string
	}{
		{
			name:  "renders the status, type and expiry GitLab sent",
			input: ExportOutput{ID: 7, Status: "running", ExportType: "cyclonedx", ExpiresAt: "2026-10-19T10:00:00Z"},
			want: heading +
				"- **ID**: 7\n" +
				"- **Status**: running\n" +
				"- **Finished**: " + toolutil.BoolEmoji(false) + "\n" +
				"- **Export Type**: cyclonedx\n" +
				"- **Expires**: " + toolutil.FormatTime("2026-10-19T10:00:00Z") + "\n" + hints,
		},
		{
			name:  "renders finished export with download URL",
			input: ExportOutput{ID: 1, HasFinished: true, Self: "https://example.com/self", Download: "https://example.com/download"},
			want: heading +
				"- **ID**: 1\n" +
				"- **Finished**: " + toolutil.BoolEmoji(true) + "\n" +
				"- **Self**: https\\://example.com/self\n" +
				"- **Download**: https\\://example.com/download\n" + hints,
		},
		{
			name:  "renders unfinished export without download URL",
			input: ExportOutput{ID: 2, HasFinished: false, Self: "https://example.com/self"},
			want: heading +
				"- **ID**: 2\n" +
				"- **Finished**: " + toolutil.BoolEmoji(false) + "\n" +
				"- **Self**: https\\://example.com/self\n" + hints,
		},
		{
			name:  "renders export without self or download URLs",
			input: ExportOutput{ID: 3, HasFinished: false},
			want: heading +
				"- **ID**: 3\n" +
				"- **Finished**: " + toolutil.BoolEmoji(false) + "\n" + hints,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatExportMarkdown(tt.input); got != tt.want {
				t.Errorf("FormatExportMarkdown() =\n%q\nwant:\n%q", got, tt.want)
			}
		})
	}
}

// TestFormatDownloadMarkdown verifies the DownloadMarkdown Markdown formatter for a representative download input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatDownloadMarkdown(t *testing.T) {
	tests := []struct {
		name  string
		input DownloadOutput
		want  string
	}{
		{
			name:  "a CycloneDX SBOM in a JSON code block",
			input: DownloadOutput{Content: `{"bomFormat":"CycloneDX"}`},
			want: "## Dependency List Export\n\n" +
				"```json\n" + `{"bomFormat":"CycloneDX"}` + "\n```\n",
		},
		{
			name:  "a group's json_array in a JSON code block, leading whitespace and all",
			input: DownloadOutput{Content: "\n" + `[{"name":"rails"}]`},
			want: "## Dependency List Export\n\n" +
				"```json\n\n" + `[{"name":"rails"}]` + "\n```\n",
		},
		{
			name:  "a CSV export in a CSV code block",
			input: DownloadOutput{Content: "Name,Version\nrails,7.1.0\n"},
			want: "## Dependency List Export\n\n" +
				"```csv\nName,Version\nrails,7.1.0\n```\n",
		},
		{
			name:  "an export with no content says so rather than opening an empty fence",
			input: DownloadOutput{Content: ""},
			want: "## Dependency List Export\n\n" +
				"GitLab returned no content for this export.\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatDownloadMarkdown(tt.input); got != tt.want {
				t.Errorf("FormatDownloadMarkdown() =\n%q\nwant:\n%q", got, tt.want)
			}
		})
	}
}

// TestListDeps_MalwareIsThreeStated verifies the malware flag survives every
// answer GitLab gives: true is a detection, false is a package the scan
// cleared, and an absent key is a scan that did not run. The false case is
// asserted on the marshaled JSON as well, since a non-pointer field under
// omitempty would drop it and read as the absent case.
func TestListDeps_MalwareIsThreeStated(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantJSON string
		want     *bool
	}{
		{
			name:     "a detection is published as true",
			body:     `[{"name":"evil","version":"1.0.0","package_manager":"npm","dependency_file_path":"package-lock.json","malware":true}]`,
			want:     new(true),
			wantJSON: `"malware":true`,
		},
		{
			name:     "a cleared package is published as false",
			body:     `[{"name":"rails","version":"7.0.4","package_manager":"bundler","dependency_file_path":"Gemfile.lock","malware":false}]`,
			want:     new(false),
			wantJSON: `"malware":false`,
		},
		{
			name: "no scan leaves the flag out",
			body: `[{"name":"rails","version":"7.0.4","package_manager":"bundler","dependency_file_path":"Gemfile.lock"}]`,
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSONWithPagination(w, http.StatusOK, tt.body,
					testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			}))
			out, err := ListDeps(context.Background(), client, ListInput{ProjectID: "42"})
			if err != nil {
				t.Fatalf("ListDeps() error: %v", err)
			}
			if len(out.Dependencies) != 1 {
				t.Fatalf("got %d dependencies, want 1", len(out.Dependencies))
			}
			got := out.Dependencies[0].Malware
			switch {
			case tt.want == nil && got != nil:
				t.Fatalf("Malware = %v, want nil", *got)
			case tt.want != nil && got == nil:
				t.Fatalf("Malware = nil, want %v", *tt.want)
			case tt.want != nil && *got != *tt.want:
				t.Fatalf("Malware = %v, want %v", *got, *tt.want)
			}

			encoded, err := json.Marshal(out.Dependencies[0])
			if err != nil {
				t.Fatalf("marshal output: %v", err)
			}
			if tt.wantJSON != "" && !strings.Contains(string(encoded), tt.wantJSON) {
				t.Errorf("marshaled output missing %q:\n%s", tt.wantJSON, encoded)
			}
			if tt.wantJSON == "" && strings.Contains(string(encoded), `"malware"`) {
				t.Errorf("marshaled output carries a malware key it was never sent:\n%s", encoded)
			}
		})
	}
}

// TestListDeps_UnreadableCapturedMalware verifies the handler returns an error
// rather than a half-filled list when GitLab sends the malware flag as
// something that is not a boolean: the SDK ignores the key it does not model,
// so the captured read is the only thing that can notice.
func TestListDeps_UnreadableCapturedMalware(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK,
			`[{"name":"rails","version":"7.0.4","package_manager":"bundler","dependency_file_path":"Gemfile.lock","malware":"maybe"}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			_, err := ListDeps(context.Background(), client, ListInput{ProjectID: "42"})
			return err
		}},
	})
}

// namespaceExportJSON is a project export as API::Entities::DependencyListExport
// renders it, all eight fields present.
const namespaceExportJSON = `{"id":7,"status":"created","has_finished":false,"export_type":"csv","send_email":true,"expires_at":"2026-12-09T10:00:00Z","self":"https://gitlab.example.com/api/v4/dependency_list_exports/7","download":"https://gitlab.example.com/api/v4/dependency_list_exports/7/download"}`

// requestBodyMap decodes a JSON request body into a map, an absent body into
// an empty one. It reports a failure with t.Errorf, since it runs on the mock
// server's goroutine.
func requestBodyMap(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	body := map[string]any{}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Errorf("read request body: %v", err)
		return body
	}
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &body); err != nil {
			t.Errorf("decode request body %q: %v", raw, err)
		}
	}
	return body
}

// TestCreateNamespaceExport_SendsTheRouteAndBodyItWasAsked covers the project
// and the group export: each posts to its own route with the scope escaped,
// carries export_type and send_email exactly when the caller gave them, so
// GitLab's own default applies otherwise, and publishes all eight fields of
// the answer, the four client-go does not model included.
func TestCreateNamespaceExport_SendsTheRouteAndBodyItWasAsked(t *testing.T) {
	tests := []struct {
		name     string
		wantPath string
		wantBody map[string]any
		call     func(context.Context, *gitlabclient.Client) (ExportOutput, error)
	}{
		{
			name:     "project with both parameters",
			wantPath: "/api/v4/projects/group%2Fapp/dependency_list_exports",
			wantBody: map[string]any{"export_type": "csv", "send_email": true, "separate_component_group_and_name": true},
			call: func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
				return CreateProjectExport(ctx, c, CreateProjectExportInput{ProjectID: "group/app", ExportType: "csv", SendEmail: true, SeparateComponentGroupAndName: true})
			},
		},
		{
			name:     "project with neither leaves GitLab's defaults",
			wantPath: "/api/v4/projects/42/dependency_list_exports",
			wantBody: map[string]any{},
			call: func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
				return CreateProjectExport(ctx, c, CreateProjectExportInput{ProjectID: "42"})
			},
		},
		{
			name:     "group with an export type",
			wantPath: "/api/v4/groups/my-group/dependency_list_exports",
			wantBody: map[string]any{"export_type": "json_array"},
			call: func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
				return CreateGroupExport(ctx, c, CreateGroupExportInput{GroupID: "my-group", ExportType: "json_array"})
			},
		},
		{
			name:     "group with an email only",
			wantPath: "/api/v4/groups/9/dependency_list_exports",
			wantBody: map[string]any{"send_email": true},
			call: func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
				return CreateGroupExport(ctx, c, CreateGroupExportInput{GroupID: "9", SendEmail: true})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertRequestMethod(t, r, http.MethodPost)
				if r.URL.EscapedPath() != tt.wantPath {
					t.Errorf("path = %q, want %q", r.URL.EscapedPath(), tt.wantPath)
				}
				if body := requestBodyMap(t, r); !reflect.DeepEqual(body, tt.wantBody) {
					t.Errorf("body = %v, want %v", body, tt.wantBody)
				}
				testutil.RespondJSON(w, http.StatusCreated, namespaceExportJSON)
			}))
			out, err := tt.call(context.Background(), client)
			if err != nil {
				t.Fatalf("export error: %v", err)
			}
			want := ExportOutput{
				ID: 7, Status: "created", HasFinished: false, ExportType: "csv", SendEmail: true,
				ExpiresAt: "2026-12-09T10:00:00Z",
				Self:      "https://gitlab.example.com/api/v4/dependency_list_exports/7",
				Download:  "https://gitlab.example.com/api/v4/dependency_list_exports/7/download",
			}
			if !reflect.DeepEqual(out, want) {
				t.Errorf("output = %+v, want %+v", out, want)
			}
		})
	}
}

// TestProjectDependencyReads_Refusals_NameTheReporterRole holds the refused
// list and pipeline export to the Reporter role, the lowest one GitLab grants
// read_dependency to in a project.
func TestProjectDependencyReads_Refusals_NameTheReporterRole(t *testing.T) {
	tests := []struct {
		name   string
		status int
		call   func(*gitlabclient.Client) error
	}{
		{name: "list", status: http.StatusForbidden, call: func(c *gitlabclient.Client) error {
			_, err := ListDeps(t.Context(), c, ListInput{ProjectID: "42"})
			return err
		}},
		{name: "pipeline export", status: http.StatusBadRequest, call: func(c *gitlabclient.Client) error {
			_, err := CreateExport(t.Context(), c, CreateExportInput{PipelineID: 7})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			})))
			if want := "requires the Reporter role or higher and an Ultimate license"; err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want one saying %q", err, want)
			}
		})
	}
}

// TestCreateNamespaceExport_Refusals holds each refusal to the words that tell
// the caller what to change: the missing scope by its parameter before any
// request, a missing project or group by the action that lists them, a
// permission refusal by the role and license, a 400 by the export types the
// route accepts, and a 422 by GitLab's own message.
func TestCreateNamespaceExport_Refusals(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		call   func(context.Context, *gitlabclient.Client) (ExportOutput, error)
		want   []string
	}{
		{
			name: "project without project_id",
			call: func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
				return CreateProjectExport(ctx, c, CreateProjectExportInput{})
			},
			want: []string{"project_id"},
		},
		{
			name: "group without group_id",
			call: func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
				return CreateGroupExport(ctx, c, CreateGroupExportInput{})
			},
			want: []string{"group_id"},
		},
		{
			name: "missing project", status: http.StatusNotFound, body: `{"message":"404 Project Not Found"}`,
			call: func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
				return CreateProjectExport(ctx, c, CreateProjectExportInput{ProjectID: "42"})
			},
			want: []string{"project_id", "project.list", "Ultimate"},
		},
		{
			name: "missing group", status: http.StatusNotFound, body: `{"message":"404 Group Not Found"}`,
			call: func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
				return CreateGroupExport(ctx, c, CreateGroupExportInput{GroupID: "7"})
			},
			want: []string{"group_id", "group.list", "Ultimate"},
		},
		{
			name: "forbidden group", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`,
			call: func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
				return CreateGroupExport(ctx, c, CreateGroupExportInput{GroupID: "7"})
			},
			want: []string{"read_dependency", "(the Security Manager or Developer role, or higher)", "Ultimate"},
		},
		{
			name: "forbidden project", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`,
			call: func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
				return CreateProjectExport(ctx, c, CreateProjectExportInput{ProjectID: "42"})
			},
			want: []string{"read_dependency", "(the Reporter role or higher)", "Ultimate"},
		},
		{
			name: "project export type refused", status: http.StatusBadRequest, body: `{"error":"export_type does not have a valid value"}`,
			call: func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
				return CreateProjectExport(ctx, c, CreateProjectExportInput{ProjectID: "42", ExportType: "sbom"})
			},
			want: []string{"dependency_list, csv or cyclonedx_1_6_json", "dependency.export_get"},
		},
		{
			name: "group export type refused", status: http.StatusBadRequest, body: `{"error":"export_type does not have a valid value"}`,
			call: func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
				return CreateGroupExport(ctx, c, CreateGroupExportInput{GroupID: "7", ExportType: "sbom"})
			},
			want: []string{"json_array or csv"},
		},
		{
			name: "unprocessable", status: http.StatusUnprocessableEntity, body: `{"message":"Export type is invalid"}`,
			call: func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
				return CreateProjectExport(ctx, c, CreateProjectExportInput{ProjectID: "42"})
			},
			want: []string{"Export type is invalid"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := testutil.ForbiddenHandler(t)
			if tt.status != 0 {
				handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, tt.status, tt.body)
				})
			}
			_, err := tt.call(context.Background(), testutil.NewTestClient(t, handler))
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not mention %q", err, want)
				}
			}
		})
	}
}

// TestCreateNamespaceExport_UndecodableAnswer_IsAnError verifies a body GitLab
// sends that does not decode into the export is reported rather than
// published as an empty export.
func TestCreateNamespaceExport_UndecodableAnswer_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":"seven"}`)
	}))
	if _, err := CreateProjectExport(context.Background(), client, CreateProjectExportInput{ProjectID: "42"}); err == nil {
		t.Fatal("expected an error for an export whose id is not a number")
	}
}

// TestCreateNamespaceExport_RequestNotBuilt_EndsTheExport verifies a request
// the client refuses to build ends each export with that error under its own
// operation, the export's one request being the refused one.
func TestCreateNamespaceExport_RequestNotBuilt_EndsTheExport(t *testing.T) {
	tests := []struct {
		op, path string
		call     func(context.Context, *gitlabclient.Client) (ExportOutput, error)
	}{
		{"dependencyCreateProjectExport", "/api/v4/projects/42/dependency_list_exports", func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
			return CreateProjectExport(ctx, c, CreateProjectExportInput{ProjectID: "42"})
		}},
		{"dependencyCreateGroupExport", "/api/v4/groups/7/dependency_list_exports", func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
			return CreateGroupExport(ctx, c, CreateGroupExportInput{GroupID: "7"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			_, err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, http.MethodPost, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want it under %q", err, tt.op)
			}
		})
	}
}

// TestCreateNamespaceExport_PassesTheContext proves both exports send their
// request with the handler's context: a cancelled caller ends the call as
// context.Canceled, and one already cancelled sends nothing.
func TestCreateNamespaceExport_PassesTheContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) (ExportOutput, error)
	}{
		{"project", func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
			return CreateProjectExport(ctx, c, CreateProjectExportInput{ProjectID: "42"})
		}},
		{"group", func(ctx context.Context, c *gitlabclient.Client) (ExportOutput, error) {
			return CreateGroupExport(ctx, c, CreateGroupExportInput{GroupID: "7"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name+" mid-flight", func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusCreated, namespaceExportJSON)
			})
			if _, err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
			}
		})
		t.Run(tt.name+" already cancelled", func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if _, err := tt.call(testutil.CancelledCtx(t), client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v for a cancelled context, want context.Canceled", err)
			}
		})
	}
}

// TestCreateExport_ParamsClientGoLacks_AreSentOnlyWhenGiven verifies that a
// pipeline's export asks for the email and for the split component names when
// told to, and for neither otherwise.
func TestCreateExport_ParamsClientGoLacks_AreSentOnlyWhenGiven(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input CreateExportInput
		want  string
	}{
		{"both", CreateExportInput{PipelineID: 7, SendEmail: true, SeparateComponentGroupAndName: true}, "true"},
		{"neither", CreateExportInput{PipelineID: 7}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, writes := testutil.RecordWrites(t, `{}`, `{"id":1}`)
			if _, err := CreateExport(t.Context(), client, tc.input); err != nil {
				t.Fatalf("CreateExport() error: %v", err)
			}
			for _, name := range []string{"send_email", "separate_component_group_and_name"} {
				if got, sent := writes.Member(name); got != tc.want || sent != (tc.want != "") {
					t.Errorf("%s = %s (sent %v), want %q", name, got, sent, tc.want)
				}
			}
		})
	}
}
