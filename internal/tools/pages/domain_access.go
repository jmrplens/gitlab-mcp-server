// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package pages

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The Pages domain verification and the Pages access check
// (lib/api/pages_domains.rb and lib/api/pages.rb), which client-go does not
// model.
const (
	domainVerifyPath = "projects/%s/pages/domains/%s/verify"
	pagesAccessPath  = "projects/%s/pages_access"
	opDomainVerify   = "gitlab_pages_domain_verify"
	opPagesAccess    = "gitlab_pages_access"
)

// The hints a refused verification or access check carries.
const (
	hintDomainVerify = "verify domain with project.pages_domain_list and that the DNS TXT record GitLab asks for (its verification_code, from project.pages_domain_get) " +
		"is published; verifying needs the Maintainer role, and GitLab answers 422 while the record is missing"
	hintPagesAccess = "verify project_id with project.get; the check needs the project to be visible to the caller"
)

// DomainVerifyInput names the Pages domain to verify.
type DomainVerifyInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Domain    string               `json:"domain"     jsonschema:"The Pages domain to verify,required"`
}

// VerifyDomain asks GitLab to check a custom Pages domain's DNS verification
// record now, through PUT /projects/:id/pages/domains/:domain/verify, and
// returns the domain as it stands after the check.
func VerifyDomain(ctx context.Context, client *gitlabclient.Client, input DomainVerifyInput) (DomainOutput, error) {
	if err := ctx.Err(); err != nil {
		return DomainOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return DomainOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if strings.TrimSpace(input.Domain) == "" {
		return DomainOutput{}, toolutil.ErrFieldRequired("domain")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(domainVerifyPath, gl.PathEscape(string(input.ProjectID)), gl.PathEscape(input.Domain))
	req, err := client.GL().NewRequest(http.MethodPut, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return DomainOutput{}, toolutil.WrapErr(opDomainVerify, err)
	}
	domain := new(gl.PagesDomain)
	if _, err = client.GL().Do(req, domain); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsPermissionRefusal(err) {
			return DomainOutput{}, toolutil.WrapErrWithHint(opDomainVerify, err, hintDomainVerify)
		}
		return DomainOutput{}, toolutil.WrapErrWithMessage(opDomainVerify, err)
	}
	extra, err := toolutil.CapturedPagesDomain(captured)
	if err != nil {
		return DomainOutput{}, toolutil.WrapErr(opDomainVerify, err)
	}
	return toDomainOutput(domain, extra), nil
}

// AccessInput names the project whose Pages access is checked.
type AccessInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// AccessOutput is whether the caller may read the project's Pages site.
type AccessOutput struct {
	toolutil.HintableOutput
	ProjectID string `json:"project_id"`
	Allowed   bool   `json:"allowed"`
}

// CheckAccess asks whether the caller may read a project's Pages site,
// through GET /projects/:id/pages_access, the check the Pages daemon makes
// before it serves a private site. GitLab answers 200 when the caller may
// and 403 when it may not, so a 403 is the answer rather than an error;
// a refusal of the token itself is still returned as one.
func CheckAccess(ctx context.Context, client *gitlabclient.Client, input AccessInput) (AccessOutput, error) {
	if err := ctx.Err(); err != nil {
		return AccessOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return AccessOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(pagesAccessPath, gl.PathEscape(string(input.ProjectID))), nil,
		[]gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return AccessOutput{}, toolutil.WrapErr(opPagesAccess, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) && toolutil.IsPermissionRefusal(err) {
			return AccessOutput{ProjectID: string(input.ProjectID), Allowed: false}, nil
		}
		return AccessOutput{}, toolutil.WrapErrWithStatusHint(opPagesAccess, err, http.StatusNotFound, hintPagesAccess)
	}
	return AccessOutput{ProjectID: string(input.ProjectID), Allowed: true}, nil
}

// FormatAccessMarkdown renders the Pages access check.
func FormatAccessMarkdown(out AccessOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Pages Access")
	c.Field("Project", out.ProjectID)
	c.Bool("Allowed", out.Allowed)
	c.End(toolutil.HintAction(actionPagesGet, "read the project's Pages settings"))
	return b.String()
}
