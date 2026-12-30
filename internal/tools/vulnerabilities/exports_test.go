// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// exports_test.go covers the vulnerability exports and archive exports: the
// eight routes, the bodies the creates send, the exports they publish, the
// downloads read whole and bounded, the refusals before any request, the
// hints GitLab's refusals carry, the caller's context, and the cards.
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

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// exportJSON is one VulnerabilityExport as GitLab answers it.
const exportJSON = `{"id":5,"created_at":"2026-01-02T03:04:05Z","project_id":42,"group_id":null,"format":"csv","status":"finished",` +
	`"started_at":"2026-01-02T03:04:06Z","finished_at":"2026-01-02T03:04:07Z","send_email":false,"expires_at":"2026-01-09T03:04:05Z",` +
	`"_links":{"self":"https://gitlab.example.com/api/v4/security/vulnerability_exports/5","download":"https://gitlab.example.com/api/v4/security/vulnerability_exports/5/download"}}`

// archiveExportJSON is one VulnerabilityArchiveExport as GitLab answers it.
const archiveExportJSON = `{"id":6,"created_at":"2026-01-02T03:04:05Z","project_id":42,"format":"csv","status":"created",` +
	`"started_at":null,"finished_at":null,"_links":{"self":"s","download":"d"}}`

// exportsMux answers every export route, storing the body each create sends
// under its name in bodies.
func exportsMux(bodies map[string]*atomic.Value) *http.ServeMux {
	store := func(key string, status int, answer string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			bodies[key].Store(string(raw))
			testutil.RespondJSON(w, status, answer)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/security/projects/42/vulnerability_exports", store("project", http.StatusCreated, exportJSON))
	mux.HandleFunc("POST /api/v4/security/groups/7/vulnerability_exports", store("group", http.StatusCreated, exportJSON))
	mux.HandleFunc("POST /api/v4/security/vulnerability_exports", store("instance", http.StatusCreated, exportJSON))
	mux.HandleFunc("POST /api/v4/security/projects/42/vulnerability_archive_exports", store("archive", http.StatusCreated, archiveExportJSON))
	mux.HandleFunc("GET /api/v4/security/vulnerability_exports/5", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusAccepted, exportJSON)
	})
	mux.HandleFunc("GET /api/v4/security/vulnerability_archive_exports/6", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, archiveExportJSON)
	})
	mux.HandleFunc("GET /api/v4/security/vulnerability_exports/5/download", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		_, _ = w.Write([]byte("Tool,Name\nsast,SQLi\n"))
	})
	mux.HandleFunc("GET /api/v4/security/vulnerability_archive_exports/6/download", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("%PDF-1.7"))
	})
	return mux
}

// newExportBodies is an empty store for [exportsMux].
func newExportBodies() map[string]*atomic.Value {
	return map[string]*atomic.Value{"project": {}, "group": {}, "instance": {}, "archive": {}}
}

// TestExports_Create covers the three export creates, the bodies they send
// and the export they publish.
func TestExports_Create(t *testing.T) {
	bodies := newExportBodies()
	client := testutil.NewTestClient(t, exportsMux(bodies))
	yes, no := true, false

	project, err := CreateProjectExport(t.Context(), client, ProjectExportCreateInput{
		ProjectID: "42", ExportFormat: "pdf", SendEmail: &no,
		Filters:    &ExportFiltersInput{Severity: []string{"critical"}, HasIssues: &yes},
		ReportData: map[string]any{"dashboard_type": "project"},
	})
	if err != nil {
		t.Fatalf("CreateProjectExport() error: %v", err)
	}
	if project.ID != 5 || project.ProjectID == nil || *project.ProjectID != 42 || project.GroupID != nil || project.Status != "finished" ||
		project.Download == "" || project.ExpiresAt != "2026-01-09T03:04:05Z" {
		t.Errorf("CreateProjectExport() = %+v, want the decoded export", project)
	}
	var sent map[string]any
	if err = json.Unmarshal([]byte(bodies["project"].Load().(string)), &sent); err != nil {
		t.Fatalf("project body: %v", err)
	}
	filters, _ := sent["filters"].(map[string]any)
	if sent["export_format"] != "pdf" || sent["send_email"] != false || filters["has_issues"] != true || sent["report_data"] == nil {
		t.Errorf("project body = %v, want the format, send_email, filters and report data", sent)
	}
	if _, err = CreateGroupExport(t.Context(), client, GroupExportCreateInput{GroupID: "7"}); err != nil {
		t.Fatalf("CreateGroupExport() error: %v", err)
	}
	if got := bodies["group"].Load().(string); got != `{}` {
		t.Errorf("group body = %s, want nothing GitLab defaults", got)
	}
	if _, err = CreateInstanceExport(t.Context(), client, InstanceExportCreateInput{ExportFormat: "csv", SendEmail: &yes}); err != nil {
		t.Fatalf("CreateInstanceExport() error: %v", err)
	}
	if got := bodies["instance"].Load().(string); got != `{"export_format":"csv","send_email":true}` {
		t.Errorf("instance body = %s", got)
	}
}

// TestExports_Create_EveryField_ReachesTheBody covers each field the project
// and group export creates offer, under the name ee/lib/api/vulnerability_exports.rb
// declares: a project's csv export with every one of the twelve filters,
// which VulnerabilityExports::CreateService keeps for a project's csv export
// alone, and a pdf export of each scope with send_email and the report_data
// map, which is sent as the caller wrote it.
func TestExports_Create_EveryField_ReachesTheBody(t *testing.T) {
	bodies := newExportBodies()
	client := testutil.NewTestClient(t, exportsMux(bodies))
	yes, no := true, false
	filters := &ExportFiltersInput{
		Severity: []string{"critical"}, State: []string{"detected"}, ReportType: []string{"sast"},
		ScannerID: []string{"3"}, ProjectID: []int64{42}, HasResolution: &no, HasIssues: &yes,
		HasMergeRequest: &no, HasRemediations: &yes, Scanner: []string{"semgrep"},
		Image: []string{"registry.example.com/app:1"}, ClusterAgentID: []string{"9"},
	}
	reportData := everyReportDataMember("project", "group/app")
	sentBody := func(t *testing.T, key string) map[string]any {
		t.Helper()
		var sent map[string]any
		if err := json.Unmarshal([]byte(bodies[key].Load().(string)), &sent); err != nil {
			t.Fatalf("%s body: %v", key, err)
		}
		return sent
	}
	t.Run("project csv with every filter", func(t *testing.T) {
		if _, err := CreateProjectExport(t.Context(), client, ProjectExportCreateInput{
			ProjectID: "42", ExportFormat: "csv", SendEmail: &yes, Filters: filters,
		}); err != nil {
			t.Fatalf("CreateProjectExport() error: %v", err)
		}
		sent := sentBody(t, "project")
		if sent["export_format"] != "csv" || sent["send_email"] != true {
			t.Errorf("project body = %v, want the format and send_email", sent)
		}
		got, _ := sent["filters"].(map[string]any)
		for _, key := range []string{
			"severity", "state", "report_type", "scanner_id", "project_id", "has_resolution", "has_issues",
			"has_merge_request", "has_remediations", "scanner", "image", "cluster_agent_id",
		} {
			t.Run(key, func(t *testing.T) {
				if _, present := got[key]; !present {
					t.Errorf("filters = %v, want %s", got, key)
				}
			})
		}
	})
	t.Run("project pdf with report data", func(t *testing.T) {
		if _, err := CreateProjectExport(t.Context(), client, ProjectExportCreateInput{
			ProjectID: "42", ExportFormat: "pdf", SendEmail: &no, ReportData: reportData,
		}); err != nil {
			t.Fatalf("CreateProjectExport() error: %v", err)
		}
		sent := sentBody(t, "project")
		got, _ := sent["report_data"].(map[string]any)
		if sent["export_format"] != "pdf" || sent["send_email"] != false || got["full_path"] != "group/app" || got["total_risk_score"] == nil {
			t.Errorf("project body = %v, want the format, send_email and the report data as written", sent)
		}
	})
	t.Run("group pdf with report data", func(t *testing.T) {
		if _, err := CreateGroupExport(t.Context(), client, GroupExportCreateInput{
			GroupID: "7", ExportFormat: "pdf", SendEmail: &yes,
			ReportData: everyReportDataMember("group", "group"),
		}); err != nil {
			t.Fatalf("CreateGroupExport() error: %v", err)
		}
		sent := sentBody(t, "group")
		got, _ := sent["report_data"].(map[string]any)
		if sent["export_format"] != "pdf" || sent["send_email"] != true || got["dashboard_type"] != "group" {
			t.Errorf("group body = %v, want the format, send_email and the report data as written", sent)
		}
	})
}

// everyReportDataMember builds a report_data map naming every member
// ee/lib/api/vulnerability_exports.rb declares in params :report_data, down to
// the color, count and median age of each severity, so the request a pdf
// export sends shows the map carries each of them as the caller wrote it.
func everyReportDataMember(dashboardType, fullPath string) map[string]any {
	severities := map[string]any{}
	for _, severity := range []string{"critical", "high", "medium", "low", "info", "unknown"} {
		severities[severity] = map[string]any{"color": "#ff0000", "count": 1, "medianAge": 3}
	}
	return map[string]any{
		"dashboard_type":                    dashboardType,
		"full_path":                         fullPath,
		"group_vulnerabilities_over_time":   "<svg/>",
		"open_vulnerabilities_over_time":    "<svg/>",
		"project_security_status":           "<svg/>",
		"project_vulnerabilities_history":   "<svg/>",
		"total_risk_score":                  "<svg/>",
		"vulnerabilities_by_age":            "<svg/>",
		"vulnerabilities_by_severity_count": severities,
	}
}

// TestExports_ReadArchiveAndDownload covers the read of an export (off a
// 202), the archive export's create, body and read, and both downloads.
func TestExports_ReadArchiveAndDownload(t *testing.T) {
	bodies := newExportBodies()
	client := testutil.NewTestClient(t, exportsMux(bodies))
	got, err := GetExport(t.Context(), client, ExportGetInput{ExportID: 5})
	if err != nil || got.ID != 5 {
		t.Fatalf("GetExport() = %+v, %v; want export 5 read off a 202", got, err)
	}
	archive, err := CreateArchiveExport(t.Context(), client, ArchiveExportCreateInput{ProjectID: "42", StartDate: "2025-01-01", EndDate: "2025-12-31", ExportFormat: "csv"})
	if err != nil || archive.ID != 6 || archive.StartedAt != "" {
		t.Fatalf("CreateArchiveExport() = %+v, %v", archive, err)
	}
	if got := bodies["archive"].Load().(string); got != `{"start_date":"2025-01-01","end_date":"2025-12-31","export_format":"csv"}` {
		t.Errorf("archive body = %s", got)
	}
	if readArchive, readErr := GetArchiveExport(t.Context(), client, ExportGetInput{ExportID: 6}); readErr != nil || readArchive.Status != "created" {
		t.Fatalf("GetArchiveExport() = %+v, %v", readArchive, readErr)
	}
	csv, err := DownloadExport(t.Context(), client, ExportGetInput{ExportID: 5})
	if err != nil || csv.Content != "Tool,Name\nsast,SQLi\n" || csv.ContentBase64 != "" || csv.ContentType != "text/csv" || csv.SizeBytes != 20 {
		t.Fatalf("DownloadExport() = %+v, %v; want the CSV as text", csv, err)
	}
	pdf, err := DownloadArchiveExport(t.Context(), client, ExportGetInput{ExportID: 6})
	if err != nil || pdf.Content != "" || pdf.ContentBase64 != "JVBERi0xLjc=" {
		t.Fatalf("DownloadArchiveExport() = %+v, %v; want a PDF base64-encoded", pdf, err)
	}
}

// TestDownloadExport_Binary_IsBase64Encoded holds a body that is not UTF-8
// to its bytes, base64-encoded, whatever its media type says.
func TestDownloadExport_Binary_IsBase64Encoded(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte{0xff, 0xfe})
	}))
	out, err := DownloadExport(t.Context(), client, ExportGetInput{ExportID: 5})
	if err != nil || out.ContentBase64 != "//4=" || out.Content != "" {
		t.Fatalf("DownloadExport() = %+v, %v", out, err)
	}
}

// TestDownloadExport_AtTheCeiling_ComesBackWhole holds a body of exactly the
// download ceiling to coming back with every byte.
func TestDownloadExport_AtTheCeiling_ComesBackWhole(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, toolutil.MaxDownloadBytes))
	}))
	out, err := DownloadExport(t.Context(), client, ExportGetInput{ExportID: 5})
	if err != nil || out.SizeBytes != toolutil.MaxDownloadBytes {
		t.Fatalf("DownloadExport() = %d bytes, %v, want the whole export", out.SizeBytes, err)
	}
}

// TestDownloadExport_TooLarge_IsRefusedWithTheWayOut holds a body one byte
// over the download ceiling to a refusal naming the download link, never a
// prefix.
func TestDownloadExport_TooLarge_IsRefusedWithTheWayOut(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, toolutil.MaxDownloadBytes+1))
	}))
	_, err := DownloadExport(t.Context(), client, ExportGetInput{ExportID: 5})
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("DownloadExport() error = %v, want the too-large refusal", err)
	}
}

// TestExports_Errors covers the refusals of the eight actions.
func TestExports_Errors(t *testing.T) {
	tests := []struct {
		name   string
		call   func(context.Context, *gitlabclient.Client) error
		status int
		want   string
	}{
		{name: "project without project", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateProjectExport(ctx, c, ProjectExportCreateInput{})
			return err
		}, want: "project_id"},
		{name: "project bad format", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateProjectExport(ctx, c, ProjectExportCreateInput{ProjectID: "42", ExportFormat: "xlsx"})
			return err
		}, want: "csv, pdf"},
		{name: "project forbidden", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateProjectExport(ctx, c, ProjectExportCreateInput{ProjectID: "42"})
			return err
		}, status: http.StatusForbidden, want: "vulnerability.export_get"},
		{name: "project server error", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateProjectExport(ctx, c, ProjectExportCreateInput{ProjectID: "42"})
			return err
		}, status: http.StatusInternalServerError, want: "vulnerability_export_project_create"},
		{name: "group without group", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateGroupExport(ctx, c, GroupExportCreateInput{})
			return err
		}, want: "group_id"},
		{name: "group bad format", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateGroupExport(ctx, c, GroupExportCreateInput{GroupID: "7", ExportFormat: "json"})
			return err
		}, want: "export_format"},
		{name: "group not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateGroupExport(ctx, c, GroupExportCreateInput{GroupID: "7"})
			return err
		}, status: http.StatusNotFound, want: "Developer role"},
		{name: "instance bad format", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateInstanceExport(ctx, c, InstanceExportCreateInput{ExportFormat: "json"})
			return err
		}, want: "export_format"},
		{name: "instance invalid", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateInstanceExport(ctx, c, InstanceExportCreateInput{})
			return err
		}, status: http.StatusUnprocessableEntity, want: "Ultimate"},
		{name: "get without export", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetExport(ctx, c, ExportGetInput{})
			return err
		}, want: "export_id"},
		{name: "get not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetExport(ctx, c, ExportGetInput{ExportID: 5})
			return err
		}, status: http.StatusNotFound, want: "expires_at"},
		{name: "download without export", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DownloadExport(ctx, c, ExportGetInput{})
			return err
		}, want: "export_id"},
		{name: "download unfinished", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DownloadExport(ctx, c, ExportGetInput{ExportID: 5})
			return err
		}, status: http.StatusNotFound, want: "only a finished export"},
		{name: "archive without project", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateArchiveExport(ctx, c, ArchiveExportCreateInput{StartDate: "2025-01-01", EndDate: "2025-01-02"})
			return err
		}, want: "project_id"},
		{name: "archive without start", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateArchiveExport(ctx, c, ArchiveExportCreateInput{ProjectID: "42", EndDate: "2025-01-02"})
			return err
		}, want: "start_date"},
		{name: "archive bad end", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateArchiveExport(ctx, c, ArchiveExportCreateInput{ProjectID: "42", StartDate: "2025-01-01", EndDate: "next week"})
			return err
		}, want: "end_date"},
		{name: "archive bad format", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateArchiveExport(ctx, c, ArchiveExportCreateInput{ProjectID: "42", StartDate: "2025-01-01", EndDate: "2025-01-02", ExportFormat: "pdf"})
			return err
		}, want: "export_format"},
		{name: "archive refused", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateArchiveExport(ctx, c, ArchiveExportCreateInput{ProjectID: "42", StartDate: "2025-01-01", EndDate: "2025-01-02"})
			return err
		}, status: http.StatusBadRequest, want: "YYYY-MM-DD"},
		{name: "archive get without export", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetArchiveExport(ctx, c, ExportGetInput{})
			return err
		}, want: "export_id"},
		{name: "archive get not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetArchiveExport(ctx, c, ExportGetInput{ExportID: 6})
			return err
		}, status: http.StatusNotFound, want: "vulnerability.archive_export_create"},
		{name: "archive download without export", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DownloadArchiveExport(ctx, c, ExportGetInput{})
			return err
		}, want: "export_id"},
		{name: "archive download unfinished", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DownloadArchiveExport(ctx, c, ExportGetInput{ExportID: 6})
			return err
		}, status: http.StatusNotFound, want: "only a finished archive export"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, requests := countingClient(t, tt.status, `{"message":"refused"}`)
			assertRefused(t, tt.call(t.Context(), client), tt.want, tt.status, requests)
		})
	}
}

// exportCalls are the eight export actions, each with an input it sends.
var exportCalls = map[string]func(context.Context, *gitlabclient.Client) error{
	"project": func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := CreateProjectExport(ctx, c, ProjectExportCreateInput{ProjectID: "42"})
		return err
	},
	"group": func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := CreateGroupExport(ctx, c, GroupExportCreateInput{GroupID: "7"})
		return err
	},
	"instance": func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := CreateInstanceExport(ctx, c, InstanceExportCreateInput{})
		return err
	},
	"get": func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := GetExport(ctx, c, ExportGetInput{ExportID: 5})
		return err
	},
	"download": func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := DownloadExport(ctx, c, ExportGetInput{ExportID: 5})
		return err
	},
	"archive": func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := CreateArchiveExport(ctx, c, ArchiveExportCreateInput{ProjectID: "42", StartDate: "2025-01-01", EndDate: "2025-01-02"})
		return err
	},
	"archive get": func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := GetArchiveExport(ctx, c, ExportGetInput{ExportID: 6})
		return err
	},
	"archive download": func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := DownloadArchiveExport(ctx, c, ExportGetInput{ExportID: 6})
		return err
	},
}

// TestExports_CarryTheCallersContext holds each request to the handler's
// context.
func TestExports_CarryTheCallersContext(t *testing.T) {
	for name, call := range exportCalls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestExports_EndedContext_SendsNothing holds each action to sending nothing
// under a context that already ended.
func TestExports_EndedContext_SendsNothing(t *testing.T) {
	for name, call := range exportCalls {
		t.Run(name, func(t *testing.T) {
			client, requests := countingClient(t, http.StatusOK, `{}`)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := call(ctx, client); !errors.Is(err, context.Canceled) || requests.Load() != 0 {
				t.Errorf("error = %v after %d requests, want context.Canceled and none", err, requests.Load())
			}
		})
	}
}

// TestFormatExportMarkdown covers the export cards with the next step each
// status leaves, and the downloaded file's card.
func TestFormatExportMarkdown(t *testing.T) {
	group := int64(7)
	tests := []struct {
		name, got, want string
	}{
		{"finished", FormatExportMarkdown(ExportOutput{ID: 5, Status: "finished", GroupID: &group, Download: "d"}), actionVulnExportDownload},
		{"group", FormatExportMarkdown(ExportOutput{ID: 5, Status: "finished", GroupID: &group}), "Group ID"},
		{"project", FormatExportMarkdown(ExportOutput{ID: 5, Status: "finished", ProjectID: new(int64(42))}), "**Project ID**: 42"},
		{"running", FormatExportMarkdown(ExportOutput{ID: 5, Status: "running"}), actionVulnExportGet},
		{"failed", FormatExportMarkdown(ExportOutput{ID: 5, Status: "failed"}), "create another one"},
		{"archive", FormatArchiveExportMarkdown(ArchiveExportOutput{ID: 6, Status: "created", ProjectID: 42}), actionVulnArchiveExportGet},
		{"archive finished", FormatArchiveExportMarkdown(ArchiveExportOutput{ID: 6, Status: "finished"}), actionVulnArchiveExportDownload},
		{"text file", FormatExportDownloadMarkdown(ExportDownloadOutput{ExportID: 5, Content: "a,b", SizeBytes: 3}), "a,b"},
		{"binary file", FormatExportDownloadMarkdown(ExportDownloadOutput{ExportID: 5, ContentBase64: "AA==", SizeBytes: 1}), "content_base64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(tt.got, tt.want) {
				t.Errorf("Markdown lacks %q:\n%s", tt.want, tt.got)
			}
		})
	}
}
