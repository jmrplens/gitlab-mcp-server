// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package attestations

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opSigningCertificateList is the operation the listing wraps its errors
// with.
const opSigningCertificateList = "attestation_signing_certificate_list"

// hintSigningCertificates is what a refused listing carries. The route is
// mounted beside the other two (lib/api/supply_chain/attestations.rb), behind
// the same before block that answers 404 while [FeatureFlag] is off for the
// project, and reading it needs read_attestation, which is read_project. It
// spells the flag rather than concatenating [FeatureFlag], for the reason
// featureOffHint gives; the tests hold the two to each other.
const hintSigningCertificates = "GitLab serves the signing certificates, from 19.6, only where the slsa_provenance_statement feature flag is enabled for the project, and the flag ships disabled: " +
	"a 404 for a project project.get reads back is the flag, which an administrator enables, for instance with admin.feature_set. Otherwise verify project_id with project.get; the caller needs read access to the project"

// SigningCertificateListInput names the project whose signing certificates
// are listed.
type SigningCertificateListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	toolutil.PaginationInput
}

// SigningCertificateOutput is one certificate authority certificate a
// project's attestations are signed with.
type SigningCertificateOutput struct {
	ID          int64  `json:"id"`
	Certificate string `json:"certificate"`
	Active      bool   `json:"active"`
	ExpiresAt   string `json:"expires_at,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// SigningCertificateListOutput is one page of a project's signing
// certificates.
type SigningCertificateListOutput struct {
	toolutil.HintableOutput
	Certificates []SigningCertificateOutput `json:"certificates"`
	Pagination   toolutil.PaginationOutput  `json:"pagination"`
}

// ListSigningCertificates lists the unexpired certificates a project's
// attestations are signed with, through Attestations.ListSigningCertificates
// (GET /projects/:id/attestations/signing_certificates).
func ListSigningCertificates(ctx context.Context, client *gitlabclient.Client, input SigningCertificateListInput) (SigningCertificateListOutput, error) {
	if err := ctx.Err(); err != nil {
		return SigningCertificateListOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return SigningCertificateListOutput{}, toolutil.ErrRequiredString(opSigningCertificateList, "project_id")
	}
	opts := &gl.ListSigningCertificatesOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	certificates, resp, err := client.GL().Attestations.ListSigningCertificates(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return SigningCertificateListOutput{}, toolutil.WrapErrWithHint(opSigningCertificateList, err, hintSigningCertificates)
		}
		return SigningCertificateListOutput{}, toolutil.WrapErr(opSigningCertificateList, err)
	}
	out := SigningCertificateListOutput{Certificates: make([]SigningCertificateOutput, 0, len(certificates)), Pagination: toolutil.PaginationFromResponse(resp)}
	for _, certificate := range certificates {
		if certificate == nil {
			continue
		}
		out.Certificates = append(out.Certificates, SigningCertificateOutput{
			ID: certificate.ID, Certificate: certificate.Certificate, Active: certificate.Active,
			ExpiresAt: toolutil.RFC3339Ptr(certificate.ExpiresAt), CreatedAt: toolutil.RFC3339Ptr(certificate.CreatedAt),
		})
	}
	return out, nil
}

// FormatSigningCertificateListMarkdown renders one page of signing
// certificates; the PEM bodies travel in the structured output.
func FormatSigningCertificateListMarkdown(out SigningCertificateListOutput) string {
	if len(out.Certificates) == 0 {
		return toolutil.EmptyMessage("signing certificates")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Signing Certificates", len(out.Certificates), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Active", "Expires", "Created"))
	for _, certificate := range out.Certificates {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(certificate.ID, 10),
			toolutil.BoolEmoji(certificate.Active),
			toolutil.FormatTime(certificate.ExpiresAt),
			toolutil.FormatTime(certificate.CreatedAt),
		))
	}
	toolutil.WriteHints(&b, "The PEM certificates are in the certificates field of the structured output")
	return b.String()
}
