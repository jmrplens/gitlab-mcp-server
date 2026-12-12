// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of vulnerability exports and archive exports. GitLab's
// Enterprise Edition mounts them (ee/lib/api/vulnerability_exports.rb and
// ee/lib/api/vulnerability_archive_exports.rb) and client-go models none of
// them, so every request is built here. A project or a group is named by its
// escaped ID or path, an export by its numeric ID.
const (
	projectExportsPathFormat        = "security/projects/%s/vulnerability_exports"
	groupExportsPathFormat          = "security/groups/%s/vulnerability_exports"
	instanceExportsPath             = "security/vulnerability_exports"
	exportPathFormat                = "security/vulnerability_exports/%d"
	exportDownloadPathFormat        = "security/vulnerability_exports/%d/download"
	projectArchiveExportsPathFormat = "security/projects/%s/vulnerability_archive_exports"
	archiveExportPathFormat         = "security/vulnerability_archive_exports/%d"
	archiveExportDownloadPathFormat = "security/vulnerability_archive_exports/%d/download"
)

// exportFormats are the formats Vulnerabilities::Export takes, csv first as
// GitLab's default; archiveExportFormats the one Vulnerabilities::ArchiveExport
// takes.
var (
	exportFormats        = []string{"csv", "pdf"}
	archiveExportFormats = []string{"csv"}
)

// archiveDateLayout is the form GitLab reads an archive export's dates in.
const archiveDateLayout = "2006-01-02"

// The hints a refused export request carries.
const (
	exportCreateHint   = "creating a vulnerability export needs the Developer role on the project or group (or, for the instance export, a security dashboard of one's own) and an Ultimate license; export_format takes csv or pdf. Creation is asynchronous: poll vulnerability.export_get until status is finished, then download it"
	exportGetHint      = "verify export_id with the answer of the create action that made it (vulnerability.export_project_create, vulnerability.export_group_create or vulnerability.export_instance_create); GitLab answers 404 for an export of someone else's and removes an instance export at its expires_at"
	exportDownloadHint = "only a finished export can be downloaded: poll vulnerability.export_get until status is finished; verify export_id with the create action's answer"
	archiveCreateHint  = "creating an archive export needs the Developer role on the project and an Ultimate license; start_date and end_date are YYYY-MM-DD and export_format takes csv. Creation is asynchronous: poll vulnerability.archive_export_get until status is finished, then download it"
	archiveGetHint     = "verify export_id with the answer of vulnerability.archive_export_create"
	archiveDownHint    = "only a finished archive export can be downloaded: poll vulnerability.archive_export_get until status is finished"
	exportTooLargeHint = "the export is too large to return in one MCP response; download it from GitLab directly through the download link the export's answer carries"
)

// ExportFiltersInput narrows the vulnerabilities a project export holds, as
// GitLab's filters param declares them. A field left out filters nothing.
type ExportFiltersInput struct {
	Severity        []string `json:"severity,omitempty"          jsonschema:"Severities to include: critical, high, medium, low, info, unknown"`
	State           []string `json:"state,omitempty"             jsonschema:"States to include: detected, confirmed, dismissed, resolved"`
	ReportType      []string `json:"report_type,omitempty"       jsonschema:"Report types to include, such as sast, dependency_scanning, container_scanning, dast, secret_detection"`
	ScannerID       []string `json:"scanner_id,omitempty"        jsonschema:"Scanner IDs to include"`
	ProjectID       []int64  `json:"project_id,omitempty"        jsonschema:"Project IDs to include"`
	HasResolution   *bool    `json:"has_resolution,omitempty"    jsonschema:"true for vulnerabilities resolved on the default branch, false for those that are not"`
	HasIssues       *bool    `json:"has_issues,omitempty"        jsonschema:"true for vulnerabilities with linked issues, false for those without"`
	HasMergeRequest *bool    `json:"has_merge_request,omitempty" jsonschema:"true for vulnerabilities with linked merge requests, false for those without"`
	HasRemediations *bool    `json:"has_remediations,omitempty"  jsonschema:"true for vulnerabilities with available remediations, false for those without"`
	Scanner         []string `json:"scanner,omitempty"           jsonschema:"Scanner external IDs to include"`
	Image           []string `json:"image,omitempty"             jsonschema:"Container images to include"`
	ClusterAgentID  []string `json:"cluster_agent_id,omitempty"  jsonschema:"Cluster agent IDs to include"`
}

// ProjectExportCreateInput describes an export of a project's
// vulnerabilities.
type ProjectExportCreateInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"              jsonschema:"ID or URL-encoded path of the project,required"`
	ExportFormat string               `json:"export_format,omitempty" jsonschema:"Format of the report: csv (GitLab's default) or pdf"`
	SendEmail    *bool                `json:"send_email,omitempty"    jsonschema:"Email the requesting user when the export completes (GitLab's default: true for pdf, false for csv)"`
	Filters      *ExportFiltersInput  `json:"filters,omitempty"       jsonschema:"Filters the vulnerabilities the export holds. GitLab applies them to a csv export alone and drops them from a pdf one"`
	ReportData   map[string]any       `json:"report_data,omitempty"   jsonschema:"Report components a PDF embeds, keyed by component (project_vulnerabilities_history, group_vulnerabilities_over_time, project_security_status, total_risk_score, open_vulnerabilities_over_time, vulnerabilities_by_age, vulnerabilities_by_severity_count, dashboard_type, full_path). GitLab discards an unsupported key"`
}

// GroupExportCreateInput describes an export of a group's vulnerabilities.
type GroupExportCreateInput struct {
	GroupID      toolutil.StringOrInt `json:"group_id"                jsonschema:"ID or URL-encoded path of the group,required"`
	ExportFormat string               `json:"export_format,omitempty" jsonschema:"Format of the report: csv (GitLab's default) or pdf"`
	SendEmail    *bool                `json:"send_email,omitempty"    jsonschema:"Email the requesting user when the export completes (GitLab's default: true for pdf, false for csv)"`
	ReportData   map[string]any       `json:"report_data,omitempty"   jsonschema:"Report components a PDF embeds, keyed by component (project_vulnerabilities_history, group_vulnerabilities_over_time, project_security_status, total_risk_score, open_vulnerabilities_over_time, vulnerabilities_by_age, vulnerabilities_by_severity_count, dashboard_type, full_path). GitLab discards an unsupported key"`
}

// InstanceExportCreateInput describes an export of the projects the caller
// selected in their own instance Security Dashboard.
type InstanceExportCreateInput struct {
	ExportFormat string `json:"export_format,omitempty" jsonschema:"Format of the report: csv (GitLab's default) or pdf"`
	SendEmail    *bool  `json:"send_email,omitempty"    jsonschema:"Email the requesting user when the export completes (GitLab's default: true for pdf, false for csv)"`
}

// ExportGetInput names a vulnerability export or archive export.
type ExportGetInput struct {
	ExportID int64 `json:"export_id" jsonschema:"ID of the export, from the answer of the action that created it,required"`
}

// ArchiveExportCreateInput describes an export of a project's archived
// vulnerabilities.
type ArchiveExportCreateInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"              jsonschema:"ID or URL-encoded path of the project,required"`
	StartDate    string               `json:"start_date"              jsonschema:"Start of the date range, YYYY-MM-DD,required"`
	EndDate      string               `json:"end_date"                jsonschema:"End of the date range, YYYY-MM-DD,required"`
	ExportFormat string               `json:"export_format,omitempty" jsonschema:"Format of the export: csv, the only one GitLab offers and its default"`
}

// ExportOutput is a vulnerability export, as GitLab's
// API::Entities::VulnerabilityExport exposes it. Status is created, running,
// finished or failed; only a finished export can be downloaded, and GitLab
// removes it at ExpiresAt.
type ExportOutput struct {
	toolutil.HintableOutput
	ID         int64  `json:"id"`
	ProjectID  *int64 `json:"project_id,omitempty"`
	GroupID    *int64 `json:"group_id,omitempty"`
	Format     string `json:"format"`
	Status     string `json:"status"`
	SendEmail  bool   `json:"send_email"`
	CreatedAt  string `json:"created_at,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
	ExpiresAt  string `json:"expires_at,omitempty"`
	Self       string `json:"self,omitempty"`
	Download   string `json:"download,omitempty"`
}

// ArchiveExportOutput is an export of archived vulnerabilities, as GitLab's
// API::Entities::VulnerabilityArchiveExport exposes it.
type ArchiveExportOutput struct {
	toolutil.HintableOutput
	ID         int64  `json:"id"`
	ProjectID  int64  `json:"project_id"`
	Format     string `json:"format"`
	Status     string `json:"status"`
	CreatedAt  string `json:"created_at,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
	Self       string `json:"self,omitempty"`
	Download   string `json:"download,omitempty"`
}

// ExportDownloadOutput is the file of a finished export: its text when it is
// text (a CSV), and its bytes base64-encoded otherwise (a PDF).
type ExportDownloadOutput struct {
	toolutil.HintableOutput
	ExportID      int64  `json:"export_id"`
	ContentType   string `json:"content_type,omitempty"`
	SizeBytes     int    `json:"size_bytes"`
	Content       string `json:"content,omitempty"`
	ContentBase64 string `json:"content_base64,omitempty"`
}

// exportLinks decodes the _links both export entities carry.
type exportLinks struct {
	Self     string `json:"self"`
	Download string `json:"download"`
}

// exportAPI decodes the VulnerabilityExport entity.
type exportAPI struct {
	ID         int64       `json:"id"`
	ProjectID  *int64      `json:"project_id"`
	GroupID    *int64      `json:"group_id"`
	Format     string      `json:"format"`
	Status     string      `json:"status"`
	SendEmail  bool        `json:"send_email"`
	CreatedAt  *time.Time  `json:"created_at"`
	StartedAt  *time.Time  `json:"started_at"`
	FinishedAt *time.Time  `json:"finished_at"`
	ExpiresAt  *time.Time  `json:"expires_at"`
	Links      exportLinks `json:"_links"`
}

// archiveExportAPI decodes the VulnerabilityArchiveExport entity.
type archiveExportAPI struct {
	ID         int64       `json:"id"`
	ProjectID  int64       `json:"project_id"`
	Format     string      `json:"format"`
	Status     string      `json:"status"`
	CreatedAt  *time.Time  `json:"created_at"`
	StartedAt  *time.Time  `json:"started_at"`
	FinishedAt *time.Time  `json:"finished_at"`
	Links      exportLinks `json:"_links"`
}

// exportCreateBody is the POST body of an export: each param only when the
// caller set it, so GitLab applies its own default otherwise.
type exportCreateBody struct {
	ExportFormat string              `json:"export_format,omitempty"`
	SendEmail    *bool               `json:"send_email,omitempty"`
	Filters      *ExportFiltersInput `json:"filters,omitempty"`
	ReportData   map[string]any      `json:"report_data,omitempty"`
}

// archiveExportCreateBody is the POST body of an archive export.
type archiveExportCreateBody struct {
	StartDate    string `json:"start_date"`
	EndDate      string `json:"end_date"`
	ExportFormat string `json:"export_format,omitempty"`
}

// exportOutput maps the decoded entity onto the output.
func exportOutput(e *exportAPI) ExportOutput {
	return ExportOutput{
		ID:         e.ID,
		ProjectID:  e.ProjectID,
		GroupID:    e.GroupID,
		Format:     e.Format,
		Status:     e.Status,
		SendEmail:  e.SendEmail,
		CreatedAt:  formatRESTTime(e.CreatedAt),
		StartedAt:  formatRESTTime(e.StartedAt),
		FinishedAt: formatRESTTime(e.FinishedAt),
		ExpiresAt:  formatRESTTime(e.ExpiresAt),
		Self:       e.Links.Self,
		Download:   e.Links.Download,
	}
}

// archiveExportOutput maps the decoded entity onto the output.
func archiveExportOutput(e *archiveExportAPI) ArchiveExportOutput {
	return ArchiveExportOutput{
		ID:         e.ID,
		ProjectID:  e.ProjectID,
		Format:     e.Format,
		Status:     e.Status,
		CreatedAt:  formatRESTTime(e.CreatedAt),
		StartedAt:  formatRESTTime(e.StartedAt),
		FinishedAt: formatRESTTime(e.FinishedAt),
		Self:       e.Links.Self,
		Download:   e.Links.Download,
	}
}

// requireFormat refuses a format GitLab does not offer, naming the ones it
// does, before anything is sent. An empty format leaves GitLab its default.
func requireFormat(op, format string, allowed []string) error {
	if format == "" || slices.Contains(allowed, format) {
		return nil
	}
	return fmt.Errorf("%s: %w", op, toolutil.ErrInvalidEnum("export_format", format, allowed))
}

// doExport sends a request answered with a VulnerabilityExport. GitLab
// answers the read of an export that has not completed with 202 and the
// export, which decodes like any other answer.
func doExport(ctx context.Context, client *gitlabclient.Client, method, path string, body any) (ExportOutput, error) {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ExportOutput{}, err
	}
	export := new(exportAPI)
	if _, err = client.GL().Do(req, export); err != nil {
		return ExportOutput{}, err
	}
	return exportOutput(export), nil
}

// doArchiveExport sends a request answered with a VulnerabilityArchiveExport.
func doArchiveExport(ctx context.Context, client *gitlabclient.Client, method, path string, body any) (ArchiveExportOutput, error) {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ArchiveExportOutput{}, err
	}
	export := new(archiveExportAPI)
	if _, err = client.GL().Do(req, export); err != nil {
		return ArchiveExportOutput{}, err
	}
	return archiveExportOutput(export), nil
}

// exportCreateError words a refused export creation: a missing scope or
// permission, or a format or filter GitLab rejected.
func exportCreateError(op string, err error, hint string) error {
	if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) ||
		toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
		return toolutil.WrapErrWithHint(op, err, hint)
	}
	return toolutil.WrapErrWithMessage(op, err)
}

// CreateProjectExport creates an export of a project's vulnerabilities,
// through POST /security/projects/:id/vulnerability_exports.
func CreateProjectExport(ctx context.Context, client *gitlabclient.Client, input ProjectExportCreateInput) (ExportOutput, error) {
	const op = "vulnerability_export_project_create"
	if err := ctx.Err(); err != nil {
		return ExportOutput{}, err
	}
	if input.ProjectID == "" {
		return ExportOutput{}, toolutil.ErrRequiredString(op, "project_id")
	}
	if err := requireFormat(op, input.ExportFormat, exportFormats); err != nil {
		return ExportOutput{}, err
	}
	body := &exportCreateBody{ExportFormat: input.ExportFormat, SendEmail: input.SendEmail, Filters: input.Filters, ReportData: input.ReportData}
	out, err := doExport(ctx, client, http.MethodPost, fmt.Sprintf(projectExportsPathFormat, gl.PathEscape(string(input.ProjectID))), body)
	if err != nil {
		return ExportOutput{}, exportCreateError(op, err, exportCreateHint)
	}
	return out, nil
}

// CreateGroupExport creates an export of a group's vulnerabilities, through
// POST /security/groups/:id/vulnerability_exports.
func CreateGroupExport(ctx context.Context, client *gitlabclient.Client, input GroupExportCreateInput) (ExportOutput, error) {
	const op = "vulnerability_export_group_create"
	if err := ctx.Err(); err != nil {
		return ExportOutput{}, err
	}
	if input.GroupID == "" {
		return ExportOutput{}, toolutil.ErrRequiredString(op, "group_id")
	}
	if err := requireFormat(op, input.ExportFormat, exportFormats); err != nil {
		return ExportOutput{}, err
	}
	body := &exportCreateBody{ExportFormat: input.ExportFormat, SendEmail: input.SendEmail, ReportData: input.ReportData}
	out, err := doExport(ctx, client, http.MethodPost, fmt.Sprintf(groupExportsPathFormat, gl.PathEscape(string(input.GroupID))), body)
	if err != nil {
		return ExportOutput{}, exportCreateError(op, err, exportCreateHint)
	}
	return out, nil
}

// CreateInstanceExport creates an export of the projects the caller selected
// in their instance Security Dashboard, through POST
// /security/vulnerability_exports. GitLab removes it at its expires_at.
func CreateInstanceExport(ctx context.Context, client *gitlabclient.Client, input InstanceExportCreateInput) (ExportOutput, error) {
	const op = "vulnerability_export_instance_create"
	if err := ctx.Err(); err != nil {
		return ExportOutput{}, err
	}
	if err := requireFormat(op, input.ExportFormat, exportFormats); err != nil {
		return ExportOutput{}, err
	}
	body := &exportCreateBody{ExportFormat: input.ExportFormat, SendEmail: input.SendEmail}
	out, err := doExport(ctx, client, http.MethodPost, instanceExportsPath, body)
	if err != nil {
		return ExportOutput{}, exportCreateError(op, err, exportCreateHint)
	}
	return out, nil
}

// GetExport reads a vulnerability export, through GET
// /security/vulnerability_exports/:id.
func GetExport(ctx context.Context, client *gitlabclient.Client, input ExportGetInput) (ExportOutput, error) {
	const op = "vulnerability_export_get"
	if err := ctx.Err(); err != nil {
		return ExportOutput{}, err
	}
	if input.ExportID <= 0 {
		return ExportOutput{}, toolutil.ErrRequiredInt64(op, "export_id")
	}
	out, err := doExport(ctx, client, http.MethodGet, fmt.Sprintf(exportPathFormat, input.ExportID), nil)
	if err != nil {
		return ExportOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, exportGetHint)
	}
	return out, nil
}

// DownloadExport downloads the file of a finished vulnerability export,
// through GET /security/vulnerability_exports/:id/download.
func DownloadExport(ctx context.Context, client *gitlabclient.Client, input ExportGetInput) (ExportDownloadOutput, error) {
	const op = "vulnerability_export_download"
	if err := ctx.Err(); err != nil {
		return ExportDownloadOutput{}, err
	}
	if input.ExportID <= 0 {
		return ExportDownloadOutput{}, toolutil.ErrRequiredInt64(op, "export_id")
	}
	return downloadExportFile(ctx, client, op, input.ExportID, fmt.Sprintf(exportDownloadPathFormat, input.ExportID), exportDownloadHint)
}

// CreateArchiveExport creates an export of a project's archived
// vulnerabilities over a date range, through POST
// /security/projects/:id/vulnerability_archive_exports.
func CreateArchiveExport(ctx context.Context, client *gitlabclient.Client, input ArchiveExportCreateInput) (ArchiveExportOutput, error) {
	const op = "vulnerability_archive_export_create"
	if err := ctx.Err(); err != nil {
		return ArchiveExportOutput{}, err
	}
	if input.ProjectID == "" {
		return ArchiveExportOutput{}, toolutil.ErrRequiredString(op, "project_id")
	}
	if err := requireDate(op, "start_date", input.StartDate); err != nil {
		return ArchiveExportOutput{}, err
	}
	if err := requireDate(op, "end_date", input.EndDate); err != nil {
		return ArchiveExportOutput{}, err
	}
	if err := requireFormat(op, input.ExportFormat, archiveExportFormats); err != nil {
		return ArchiveExportOutput{}, err
	}
	body := &archiveExportCreateBody{StartDate: input.StartDate, EndDate: input.EndDate, ExportFormat: input.ExportFormat}
	out, err := doArchiveExport(ctx, client, http.MethodPost, fmt.Sprintf(projectArchiveExportsPathFormat, gl.PathEscape(string(input.ProjectID))), body)
	if err != nil {
		return ArchiveExportOutput{}, exportCreateError(op, err, archiveCreateHint)
	}
	return out, nil
}

// GetArchiveExport reads an archive export, through GET
// /security/vulnerability_archive_exports/:id.
func GetArchiveExport(ctx context.Context, client *gitlabclient.Client, input ExportGetInput) (ArchiveExportOutput, error) {
	const op = "vulnerability_archive_export_get"
	if err := ctx.Err(); err != nil {
		return ArchiveExportOutput{}, err
	}
	if input.ExportID <= 0 {
		return ArchiveExportOutput{}, toolutil.ErrRequiredInt64(op, "export_id")
	}
	out, err := doArchiveExport(ctx, client, http.MethodGet, fmt.Sprintf(archiveExportPathFormat, input.ExportID), nil)
	if err != nil {
		return ArchiveExportOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, archiveGetHint)
	}
	return out, nil
}

// DownloadArchiveExport downloads the file of a finished archive export,
// through GET /security/vulnerability_archive_exports/:id/download.
func DownloadArchiveExport(ctx context.Context, client *gitlabclient.Client, input ExportGetInput) (ExportDownloadOutput, error) {
	const op = "vulnerability_archive_export_download"
	if err := ctx.Err(); err != nil {
		return ExportDownloadOutput{}, err
	}
	if input.ExportID <= 0 {
		return ExportDownloadOutput{}, toolutil.ErrRequiredInt64(op, "export_id")
	}
	return downloadExportFile(ctx, client, op, input.ExportID, fmt.Sprintf(archiveExportDownloadPathFormat, input.ExportID), archiveDownHint)
}

// requireDate refuses a date GitLab would not read, naming the parameter.
func requireDate(op, field, value string) error {
	if value == "" {
		return toolutil.ErrRequiredString(op, field)
	}
	if _, err := time.Parse(archiveDateLayout, value); err != nil {
		return fmt.Errorf("%s: %s %q is not a YYYY-MM-DD date", op, field, value)
	}
	return nil
}

// downloadExportFile reads the file of a finished export, whole or refused:
// the read is bounded by toolutil.MaxDownloadBytes, and a prefix of a CSV or a
// PDF answers the request wrongly rather than partially. A body that is valid
// UTF-8 is returned as text, any other base64-encoded.
func downloadExportFile(ctx context.Context, client *gitlabclient.Client, op string, exportID int64, path, notFoundHint string) (ExportDownloadOutput, error) {
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(limited)})
	if err != nil {
		return ExportDownloadOutput{}, toolutil.WrapErr(op, err)
	}
	var body bytes.Buffer
	resp, err := client.GL().Do(req, &body)
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return ExportDownloadOutput{}, toolutil.WrapErrWithHint(op, err, exportTooLargeHint)
		}
		return ExportDownloadOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, notFoundHint)
	}
	data := body.Bytes()
	out := ExportDownloadOutput{ExportID: exportID, SizeBytes: len(data)}
	if resp != nil {
		out.ContentType = resp.Header.Get("Content-Type")
	}
	if utf8.Valid(data) && !strings.Contains(strings.ToLower(out.ContentType), "pdf") {
		out.Content = string(data)
	} else {
		out.ContentBase64 = base64.StdEncoding.EncodeToString(data)
	}
	return out, nil
}
