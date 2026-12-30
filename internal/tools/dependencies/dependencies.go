// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dependencies

import (
	"context"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ListInput defines parameters for listing project dependencies.
type ListInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"                jsonschema:"Project ID or URL-encoded path,required"`
	PackageManager string               `json:"package_manager,omitempty" jsonschema:"Filter by package manager (apk, bun, bundler, cargo, composer, conan, conda, go, gradle, maven, npm, nuget, pip, pipenv, pnpm, poetry, pub, sbt, setuptools, yarn)"`
	toolutil.PaginationInput
}

// CreateExportInput defines parameters for creating a dependency list export.
type CreateExportInput struct {
	PipelineID int64  `json:"pipeline_id" jsonschema:"Pipeline ID to export dependencies from,required"`
	ExportType string `json:"export_type,omitempty" jsonschema:"Export type. sbom, a CycloneDX SBOM, is the only one of a pipeline and the default"`

	SendEmail                     bool `json:"send_email,omitempty"                        jsonschema:"Email the requesting user when the export completes (GitLab's default: false)"`
	SeparateComponentGroupAndName bool `json:"separate_component_group_and_name,omitempty" jsonschema:"If true, the SBOM writes the group and the name of each component as separate fields instead of one name (GitLab's default: false). GitLab reads it from 19.7, and an older instance ignores it"`
}

// CreateProjectExportInput defines parameters for exporting a project's
// dependency list, which GitLab builds from the project's default branch
// rather than from one pipeline.
type CreateProjectExportInput struct {
	ProjectID                     toolutil.StringOrInt `json:"project_id"                                  jsonschema:"Project ID or URL-encoded path,required"`
	ExportType                    string               `json:"export_type,omitempty"                       jsonschema:"File format of the export: dependency_list (GitLab's default, a JSON object), csv or cyclonedx_1_6_json, which needs GitLab 17.11"`
	SendEmail                     bool                 `json:"send_email,omitempty"                        jsonschema:"Email the requesting user when the export completes (GitLab's default: false)"`
	SeparateComponentGroupAndName bool                 `json:"separate_component_group_and_name,omitempty" jsonschema:"If true, a cyclonedx_1_6_json export writes the group and the name of each component as separate fields instead of one name (GitLab's default: false). No other format reads it. GitLab 19.7 and later"`
}

// CreateGroupExportInput defines parameters for exporting a group's
// dependency list, which covers the projects of the group and its subgroups.
type CreateGroupExportInput struct {
	GroupID    toolutil.StringOrInt `json:"group_id"              jsonschema:"Group ID or URL-encoded path,required"`
	ExportType string               `json:"export_type,omitempty" jsonschema:"File format of the export: json_array (GitLab's default) or csv, which needs GitLab 17.10 (17.9 exports a JSON array whatever this says)"`
	SendEmail  bool                 `json:"send_email,omitempty"  jsonschema:"Email the requesting user when the export completes (GitLab's default: false)"`
}

// GetExportInput defines parameters for checking a dependency list export status.
type GetExportInput struct {
	ExportID int64 `json:"export_id" jsonschema:"Dependency list export ID,required"`
}

// DownloadExportInput defines parameters for downloading a dependency list export.
type DownloadExportInput struct {
	ExportID int64 `json:"export_id" jsonschema:"Dependency list export ID,required"`
}

// VulnerabilityOutput represents a vulnerability found in a dependency.
type VulnerabilityOutput struct {
	Name     string `json:"name"`
	Severity string `json:"severity"`
	ID       int64  `json:"id"`
	URL      string `json:"url,omitempty"`
}

// LicenseOutput represents a license of a dependency.
type LicenseOutput struct {
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

// Output represents a single project dependency.
type Output struct {
	Name               string                `json:"name"`
	Version            string                `json:"version"`
	PackageManager     string                `json:"package_manager"`
	DependencyFilePath string                `json:"dependency_file_path"`
	Vulnerabilities    []VulnerabilityOutput `json:"vulnerabilities,omitempty"`
	Licenses           []LicenseOutput       `json:"licenses,omitempty"`
	// Malware is sent to a caller allowed to read the project's
	// vulnerabilities; up to 19.4 only while the project had the malware
	// detection flag enabled, a condition 19.5 dropped. False means the scan
	// cleared the package, so it is published rather than folded into the
	// absence that means no scan ran.
	Malware *bool `json:"malware,omitempty"`
}

// ListOutput holds a paginated list of dependencies.
type ListOutput struct {
	toolutil.HintableOutput
	Dependencies []Output                  `json:"dependencies"`
	Pagination   toolutil.PaginationOutput `json:"pagination"`
}

// ExportOutput represents a dependency list export as GitLab's
// API::Entities::DependencyListExport renders it. Status is the export's
// state (created, running, finished or failed), the one the hints tell a
// caller to wait on; ExpiresAt is when GitLab removes the finished file.
type ExportOutput struct {
	toolutil.HintableOutput
	ID          int64  `json:"id"`
	Status      string `json:"status,omitempty"`
	HasFinished bool   `json:"has_finished"`
	ExportType  string `json:"export_type,omitempty"`
	SendEmail   bool   `json:"send_email"`
	ExpiresAt   string `json:"expires_at,omitempty"`
	Self        string `json:"self"`
	Download    string `json:"download"`
}

// DownloadOutput holds the raw content of a downloaded export, in the format
// the export was created in.
type DownloadOutput struct {
	toolutil.HintableOutput
	Content string `json:"content"`
}

// toOutput converts the GitLab API response to the tool output format, filling
// from the decoded dependency and from what the capture read beside it.
func toOutput(d *gl.Dependency, extra toolutil.DependencyExtra) Output {
	o := Output{
		Name:               d.Name,
		Version:            d.Version,
		PackageManager:     string(d.PackageManager),
		DependencyFilePath: d.DependencyFilePath,
		Malware:            extra.Malware,
	}
	for _, v := range d.Vulnerabilities {
		o.Vulnerabilities = append(o.Vulnerabilities, VulnerabilityOutput{
			Name:     v.Name,
			Severity: v.Severity,
			ID:       v.ID,
			URL:      v.URL,
		})
	}
	for _, l := range d.Licenses {
		o.Licenses = append(o.Licenses, LicenseOutput{
			Name: l.Name,
			URL:  l.URL,
		})
	}
	return o
}

// exportExtra is what API::Entities::DependencyListExport sends that
// client-go's DependencyListExport does not model: it carries four of the
// eight fields, and the four left out are the ones a
// caller waiting on an export needs, its status first.
type exportExtra struct {
	Status     string     `json:"status"`
	ExportType string     `json:"export_type"`
	SendEmail  bool       `json:"send_email"`
	ExpiresAt  *time.Time `json:"expires_at"`
}

// toExportOutput builds the export's output from the decoded export and from
// the fields the captured response carried beside it.
func toExportOutput(op string, e *gl.DependencyListExport, captured *gitlabclient.ResponseCapture) (ExportOutput, error) {
	var extra exportExtra
	if err := captured.Decode(&extra); err != nil {
		return ExportOutput{}, toolutil.WrapErr(op, err)
	}
	return exportOutputFrom(e, extra), nil
}

// exportOutputFrom joins the four fields client-go models and the four it
// does not into the export's output.
func exportOutputFrom(e *gl.DependencyListExport, extra exportExtra) ExportOutput {
	return ExportOutput{
		ID:          e.ID,
		Status:      extra.Status,
		HasFinished: e.HasFinished,
		ExportType:  extra.ExportType,
		SendEmail:   extra.SendEmail,
		ExpiresAt:   toolutil.RFC3339Ptr(extra.ExpiresAt),
		Self:        e.Self,
		Download:    e.Download,
	}
}

// exportRequest is the POST body of a project's or a group's export: the two
// parameters both routes declare and the one the project's alone does, each
// sent only when the caller gave it, so GitLab applies its own default
// otherwise.
type exportRequest struct {
	ExportType                    string `json:"export_type,omitempty"`
	SendEmail                     bool   `json:"send_email,omitempty"`
	SeparateComponentGroupAndName bool   `json:"separate_component_group_and_name,omitempty"`
}

// exportAPI is the whole of API::Entities::DependencyListExport, decoded in
// one pass from the answer of a request this package sends itself.
type exportAPI struct {
	gl.DependencyListExport
	exportExtra
}

// projectExportsPath and groupExportsPath spell the two export routes
// client-go has no method for.
func projectExportsPath(escapedID string) string {
	return fmt.Sprintf("projects/%s/dependency_list_exports", escapedID)
}

func groupExportsPath(escapedID string) string {
	return fmt.Sprintf("groups/%s/dependency_list_exports", escapedID)
}

// postNamespaceExport sends the export POST of a project or a group and
// decodes the export GitLab answers with. client-go models only the
// pipeline's export route, so the request is built here.
func postNamespaceExport(ctx context.Context, client *gitlabclient.Client, path string, body exportRequest) (ExportOutput, error) {
	req, err := client.GL().NewRequest(http.MethodPost, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ExportOutput{}, err
	}
	var e exportAPI
	if _, err = client.GL().Do(req, &e); err != nil {
		return ExportOutput{}, err
	}
	return exportOutputFrom(&e.DependencyListExport, e.exportExtra), nil
}

// namespaceExportArgs carries what tells the project export from the group
// export apart.
type namespaceExportArgs struct {
	scopeID       toolutil.StringOrInt
	operation     string
	requiredField string
	path          func(string) string
	body          exportRequest
	notFoundHint  string
	exportTypes   string
	readerRoles   string
}

// createNamespaceExport validates the scope, sends the export and words the
// refusals.
func createNamespaceExport(ctx context.Context, client *gitlabclient.Client, args namespaceExportArgs) (ExportOutput, error) {
	if err := ctx.Err(); err != nil {
		return ExportOutput{}, err
	}
	if args.scopeID == "" {
		return ExportOutput{}, toolutil.WrapErrWithMessage(args.operation, toolutil.ErrFieldRequired(args.requiredField))
	}
	out, err := postNamespaceExport(ctx, client, args.path(gl.PathEscape(string(args.scopeID))), args.body)
	if err == nil {
		return out, nil
	}
	if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
		return ExportOutput{}, toolutil.WrapErrWithHint(args.operation, err, args.notFoundHint)
	}
	if toolutil.IsPermissionRefusal(err) {
		return ExportOutput{}, toolutil.WrapErrWithHint(args.operation, err,
			"exporting a dependency list needs the read_dependency permission ("+args.readerRoles+") and an Ultimate license")
	}
	return ExportOutput{}, toolutil.WrapErrWithStatusHint(args.operation, err, http.StatusBadRequest,
		"export_type takes "+args.exportTypes+"; "+pollExportHint)
}

// CreateProjectExport creates a dependency list export of a project.
func CreateProjectExport(ctx context.Context, client *gitlabclient.Client, input CreateProjectExportInput) (ExportOutput, error) {
	return createNamespaceExport(ctx, client, namespaceExportArgs{
		scopeID:       input.ProjectID,
		operation:     "dependencyCreateProjectExport",
		requiredField: "project_id",
		path:          projectExportsPath,
		body: exportRequest{
			ExportType: input.ExportType, SendEmail: input.SendEmail, SeparateComponentGroupAndName: input.SeparateComponentGroupAndName,
		},
		notFoundHint: "verify project_id with project.list; dependency list exports need an Ultimate license",
		exportTypes:  "dependency_list, csv or cyclonedx_1_6_json, which needs GitLab 17.11",
		readerRoles:  "the Reporter role or higher",
	})
}

// pollExportHint is the polling advice every export creation's refusal ends
// with, the same words the export actions' usage carries.
const pollExportHint = "creation is async, so " + exportPollGuidance

// CreateGroupExport creates a dependency list export of a group.
func CreateGroupExport(ctx context.Context, client *gitlabclient.Client, input CreateGroupExportInput) (ExportOutput, error) {
	return createNamespaceExport(ctx, client, namespaceExportArgs{
		scopeID:       input.GroupID,
		operation:     "dependencyCreateGroupExport",
		requiredField: "group_id",
		path:          groupExportsPath,
		body:          exportRequest{ExportType: input.ExportType, SendEmail: input.SendEmail},
		notFoundHint:  "verify group_id with group.list; dependency list exports need an Ultimate license",
		exportTypes:   "json_array or csv",
		readerRoles:   "the Security Manager or Developer role, or higher",
	})
}

// ListDeps lists dependencies for a project.
func ListDeps(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	opts := &gl.ListProjectDependenciesOptions{}
	if input.PackageManager != "" {
		pm := gl.DependencyPackageManagerValue(input.PackageManager)
		opts.PackageManager = []*gl.DependencyPackageManagerValue{&pm}
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	deps, resp, err := client.GL().Dependencies.ListProjectDependencies(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return ListOutput{}, toolutil.WrapErrWithHint("dependencyList", err,
				"requires the Reporter role or higher and an Ultimate license (dependency scanning is Ultimate-only); verify project_id with project.list; package_manager filter values: bundler, yarn, npm, maven, composer, pip, etc.")
		}
		return ListOutput{}, toolutil.WrapErrWithMessage("dependencyList", err)
	}
	extras, err := toolutil.CapturedDependencies(captured, len(deps))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("dependencyList", err)
	}
	out := make([]Output, len(deps))
	for i, d := range deps {
		out[i] = toOutput(d, extras[i])
	}
	return ListOutput{Dependencies: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// CreateExport creates a dependency list export for a pipeline.
func CreateExport(ctx context.Context, client *gitlabclient.Client, input CreateExportInput) (ExportOutput, error) {
	if err := ctx.Err(); err != nil {
		return ExportOutput{}, err
	}
	if input.PipelineID <= 0 {
		return ExportOutput{}, toolutil.ErrRequiredInt64("dependencyCreateExport", "pipeline_id")
	}
	opts := &gl.CreateDependencyListExportOptions{}
	if input.ExportType != "" {
		opts.ExportType = new(input.ExportType)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	e, _, err := client.GL().DependencyListExport.CreateDependencyListExport(input.PipelineID, opts, gl.WithContext(ctx), toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
		"send_email":                        input.SendEmail,
		"separate_component_group_and_name": input.SeparateComponentGroupAndName,
	}))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return ExportOutput{}, toolutil.WrapErrWithHint("dependencyCreateExport", err,
				"verify pipeline_id with pipeline.latest or pipeline.list; dependency list exports require an existing pipeline with dependency scanning or SBOM data and an Ultimate license")
		}
		return ExportOutput{}, toolutil.WrapErrWithStatusHint("dependencyCreateExport", err, http.StatusBadRequest,
			"requires the Reporter role or higher and an Ultimate license; export_type defaults to sbom; the pipeline must contain dependency scanning or SBOM data; "+pollExportHint)
	}
	return toExportOutput("dependencyCreateExport", e, captured)
}

// GetExport checks the status of a dependency list export.
//
// GitLab 17.9 answers an export that has not finished with 202 and no export,
// a body client-go cannot decode, so that answer is read as what it means: the
// export named, not finished, with no status. 17.10 and later present the
// export with its status whatever its state, and decode as any other answer;
// one whose body broke off on the way is judged by its 202 just the same.
func GetExport(ctx context.Context, client *gitlabclient.Client, input GetExportInput) (ExportOutput, error) {
	if err := ctx.Err(); err != nil {
		return ExportOutput{}, err
	}
	if input.ExportID <= 0 {
		return ExportOutput{}, toolutil.ErrRequiredInt64("dependencyGetExport", "export_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	e, resp, err := client.GL().DependencyListExport.GetDependencyListExport(input.ExportID, gl.WithContext(ctx))
	if err != nil && toolutil.AnsweredStatus(resp, err) == http.StatusAccepted {
		return ExportOutput{ID: input.ExportID}, nil
	}
	if err != nil {
		return ExportOutput{}, toolutil.WrapErrWithStatusHint("dependencyGetExport", err, http.StatusNotFound,
			"verify export_id with the response from dependency.export_create; the status field reads created, running, finished or failed, and only a finished export can be downloaded")
	}
	return toExportOutput("dependencyGetExport", e, captured)
}

// DownloadExport downloads the content of a dependency list export: a
// CycloneDX SBOM, a JSON object or array, or CSV, as the export was created.
func DownloadExport(ctx context.Context, client *gitlabclient.Client, input DownloadExportInput) (DownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return DownloadOutput{}, err
	}
	if input.ExportID <= 0 {
		return DownloadOutput{}, toolutil.ErrRequiredInt64("dependencyDownloadExport", "export_id")
	}
	rc, _, err := client.GL().DependencyListExport.DownloadDependencyListExport(input.ExportID, gl.WithContext(ctx))
	if err != nil {
		return DownloadOutput{}, toolutil.WrapErrWithStatusHint("dependencyDownloadExport", err, http.StatusNotFound,
			"verify export_id; the export must have status finished (poll with dependency.export_get)")
	}
	defer rc.Close()

	// The export is read whole or refused: a prefix of a JSON document is not
	// valid JSON, nor a prefix of a CSV the whole list, and it used to be returned as the complete export,
	// missing every component past the first MiB. client-go hands the body
	// back unread, so the client-wide response ceiling, too, stops it here,
	// where ReadDownload answers it with the same way out.
	data, err := toolutil.ReadDownload("dependencyDownloadExport", rc, errExportTooLarge)
	if err != nil {
		return DownloadOutput{}, err
	}
	return DownloadOutput{Content: string(data)}, nil
}

// errExportTooLarge is the way out for an export this action will not carry,
// whichever ceiling stopped it.
const errExportTooLarge = "the export is too large to return in one MCP response; download it from GitLab directly (GET /dependency_list_exports/:id/download)"
