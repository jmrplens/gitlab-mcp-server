// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The hints a refused creation carries. GitLab answers 400 for a finding it
// does not find among the project's findings without a vulnerability, which
// on a current GitLab is every finding: report ingestion stores each one
// with its vulnerability.
const (
	createFromFindingInvalidHint    = "GitLab creates a vulnerability only from a finding of the project that has none, and report ingestion stores every finding with its vulnerability, so an ID vulnerability.list or security_finding.list shows belongs to one already; read that vulnerability with vulnerability.get"
	createFromFindingPermissionHint = "creating a vulnerability needs the Maintainer or Security Manager role on the project (admin_vulnerability) and an Ultimate license"
)

// CreateFromFindingInput names the project and the finding a vulnerability
// is created from.
type CreateFromFindingInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"ID or URL-encoded path of the project the finding belongs to,required"`
	FindingID int64                `json:"finding_id" jsonschema:"Numeric ID of a finding of the project that has no vulnerability yet,required"`
}

// CreatedFindingOutput is the finding a vulnerability was created from, the
// fields of GitLab's finding that identify it.
type CreatedFindingOutput struct {
	ID         int64  `json:"id"`
	UUID       string `json:"uuid,omitempty"`
	Name       string `json:"name,omitempty"`
	ReportType string `json:"report_type,omitempty"`
	Severity   string `json:"severity,omitempty"`
}

// CreateFromFindingOutput is the vulnerability created, as GitLab's
// API::Entities::Vulnerability exposes it. The fields GitLab answers null on
// every vulnerability since it retired them (start_date, due_date,
// last_edited_at and the editor and updater IDs) are left out, and so is the
// confidence client-go's ProjectVulnerability still models, which the entity
// does not expose at all. The confirmation's author and instant are read from
// the captured response (ADR-0021), since client-go's ProjectVulnerability
// models neither.
type CreateFromFindingOutput struct {
	toolutil.HintableOutput
	ID                      int64                 `json:"id"`
	Title                   string                `json:"title"`
	Description             string                `json:"description,omitempty"`
	State                   string                `json:"state"`
	Severity                string                `json:"severity,omitempty"`
	ReportType              string                `json:"report_type,omitempty"`
	ProjectID               int64                 `json:"project_id,omitempty"`
	ProjectPath             string                `json:"project_path,omitempty"`
	ProjectDefaultBranch    string                `json:"project_default_branch,omitempty"`
	ResolvedOnDefaultBranch bool                  `json:"resolved_on_default_branch"`
	AuthorID                int64                 `json:"author_id,omitempty"`
	ResolvedByID            int64                 `json:"resolved_by_id,omitempty"`
	DismissedByID           int64                 `json:"dismissed_by_id,omitempty"`
	ConfirmedByID           int64                 `json:"confirmed_by_id,omitempty"`
	CreatedAt               string                `json:"created_at,omitempty"`
	UpdatedAt               string                `json:"updated_at,omitempty"`
	ResolvedAt              string                `json:"resolved_at,omitempty"`
	DismissedAt             string                `json:"dismissed_at,omitempty"`
	ConfirmedAt             string                `json:"confirmed_at,omitempty"`
	WebURL                  string                `json:"web_url,omitempty"`
	Finding                 *CreatedFindingOutput `json:"finding,omitempty"`
}

// CreateFromFinding creates a vulnerability from a finding of a project that
// has none, through POST /projects/:id/vulnerabilities, which client-go
// models as ProjectVulnerabilities.CreateVulnerability. GitLab documents the
// REST vulnerability API as being deprecated for GraphQL, whose
// vulnerabilityCreate makes a manual vulnerability from a name and a scanner
// instead, another operation.
func CreateFromFinding(ctx context.Context, client *gitlabclient.Client, input CreateFromFindingInput) (CreateFromFindingOutput, error) {
	const op = "vulnerability_create_from_finding"
	if err := ctx.Err(); err != nil {
		return CreateFromFindingOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return CreateFromFindingOutput{}, toolutil.ErrRequiredString(op, "project_id")
	}
	if input.FindingID <= 0 {
		return CreateFromFindingOutput{}, toolutil.ErrRequiredInt64(op, "finding_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	//nolint:staticcheck // SA1019: the REST route this action reaches has no GraphQL twin; client-go deprecates the method with the API
	vuln, _, err := client.GL().ProjectVulnerabilities.CreateVulnerability(string(input.ProjectID),
		&gl.CreateVulnerabilityOptions{FindingID: new(input.FindingID)}, gl.WithContext(ctx))
	if err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			return CreateFromFindingOutput{}, toolutil.WrapErrWithHint(op, err, createFromFindingInvalidHint)
		case toolutil.IsPermissionRefusal(err):
			return CreateFromFindingOutput{}, toolutil.WrapErrWithHint(op, err, createFromFindingPermissionHint)
		}
		return CreateFromFindingOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	var confirmation createdConfirmation
	if err = captured.Decode(&confirmation); err != nil {
		return CreateFromFindingOutput{}, toolutil.WrapErr(op, err)
	}
	out := createdVulnerabilityOutput(vuln)
	out.ConfirmedByID = confirmation.ConfirmedByID
	out.ConfirmedAt = formatRESTTime(confirmation.ConfirmedAt)
	return out, nil
}

// createdConfirmation is what the creation's answer carries beside
// client-go's decode: who confirmed the vulnerability and when.
type createdConfirmation struct {
	ConfirmedByID int64      `json:"confirmed_by_id"`
	ConfirmedAt   *time.Time `json:"confirmed_at"`
}

// createdVulnerabilityOutput maps client-go's vulnerability onto the output,
// with the vulnerability's page built from its project's web URL.
func createdVulnerabilityOutput(v *gl.ProjectVulnerability) CreateFromFindingOutput {
	if v == nil {
		return CreateFromFindingOutput{}
	}
	out := CreateFromFindingOutput{
		ID:                      v.ID,
		Title:                   v.Title,
		Description:             v.Description,
		State:                   v.State,
		Severity:                v.Severity,
		ReportType:              v.ReportType,
		ProjectDefaultBranch:    v.ProjectDefaultBranch,
		ResolvedOnDefaultBranch: v.ResolvedOnDefaultBranch,
		AuthorID:                v.AuthorID,
		ResolvedByID:            v.ResolvedByID,
		DismissedByID:           v.DismissedByID,
		CreatedAt:               formatRESTTime(v.CreatedAt),
		UpdatedAt:               formatRESTTime(v.UpdatedAt),
		ResolvedAt:              formatRESTTime(v.ResolvedAt),
		DismissedAt:             formatRESTTime(v.DismissedAt),
	}
	if p := v.Project; p != nil {
		out.ProjectID = p.ID
		out.ProjectPath = p.PathWithNamespace
		if p.WebURL != "" && v.ID > 0 {
			out.WebURL = strings.TrimRight(p.WebURL, "/") + "/-/security/vulnerabilities/" + strconv.FormatInt(v.ID, 10)
		}
	}
	if f := v.Finding; f != nil {
		out.Finding = &CreatedFindingOutput{ID: f.ID, UUID: f.UUID, Name: f.Name, ReportType: f.ReportType, Severity: f.Severity}
	}
	return out
}
