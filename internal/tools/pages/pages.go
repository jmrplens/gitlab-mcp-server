// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package pages

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strconv"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ---------------------------------------------------------------------------
// Input types
// ---------------------------------------------------------------------------.

// GetPagesInput defines parameters for getting Pages settings.
type GetPagesInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// UpdatePagesInput defines parameters for updating Pages settings.
type UpdatePagesInput struct {
	ProjectID                toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	PagesUniqueDomainEnabled *bool                `json:"pages_unique_domain_enabled,omitempty" jsonschema:"Enable unique domain for Pages"`
	PagesHTTPSOnly           *bool                `json:"pages_https_only,omitempty" jsonschema:"Enforce HTTPS for Pages"`
	PagesPrimaryDomain       *string              `json:"pages_primary_domain,omitempty" jsonschema:"Primary domain for Pages, as the URL of one of the project's Pages domains, scheme included, such as https://docs.example.com. Pass an empty string to remove it. Omit the field to leave it untouched"`
}

// UnpublishPagesInput defines parameters for unpublishing Pages.
type UnpublishPagesInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// ListAllDomainsInput defines the page of the instance's Pages domains to
// list. GitLab pages GET /pages/domains, and client-go's ListAllPagesDomains
// takes no options struct, so the page travels as a request option.
type ListAllDomainsInput struct {
	Domain string `json:"domain,omitempty" jsonschema:"Return only this Pages domain, matched whole and in any case, such as docs.example.com. GitLab answers 404 when no project holds it. GitLab reads it from 18.6, and an older instance ignores it and lists every domain"`
	toolutil.PaginationInput
}

// ListDomainsInput defines parameters for listing Pages domains for a project.
// It supports the offset pagination of [gl.ListPagesDomainsOptions]; its
// order_by and sort are not offered, since the route declares neither (issue
// 1670), nor are its keyset fields, since GitLab pages this list by offset
// alone.
type ListDomainsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	toolutil.PaginationInput
}

// GetDomainInput defines parameters for getting a single Pages domain.
type GetDomainInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Domain    string               `json:"domain" jsonschema:"The Pages domain name,required"`
}

// CreateDomainInput defines parameters for creating a Pages domain.
type CreateDomainInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Domain         string               `json:"domain" jsonschema:"Custom domain name (e.g. example.com),required"`
	AutoSslEnabled *bool                `json:"auto_ssl_enabled,omitempty" jsonschema:"Enable automatic SSL certificate provisioning"`
	Certificate    string               `json:"certificate,omitempty" jsonschema:"PEM-encoded SSL certificate"`
	Key            string               `json:"key,omitempty" jsonschema:"PEM-encoded private key for the certificate" secret:"true"`
}

// UpdateDomainInput defines parameters for updating a Pages domain.
type UpdateDomainInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Domain         string               `json:"domain" jsonschema:"The Pages domain name to update,required"`
	AutoSslEnabled *bool                `json:"auto_ssl_enabled,omitempty" jsonschema:"Enable automatic SSL certificate provisioning"`
	// The certificate and the key are pointers so the empty strings that
	// remove them reach GitLab. GitLab removes them only together: either
	// emptied alone is answered "key doesn't match the certificate"
	// (measured on 19.5.0-ee, issue 1306).
	Certificate *string `json:"certificate,omitempty" jsonschema:"PEM-encoded SSL certificate. Pass an empty string, together with key as an empty string, to remove the custom certificate. Omit the field to leave it untouched"`
	Key         *string `json:"key,omitempty" jsonschema:"PEM-encoded private key for the certificate. Pass an empty string, together with certificate as an empty string, to remove the custom certificate. Omit the field to leave it untouched" secret:"true"`
}

// DeleteDomainInput defines parameters for deleting a Pages domain.
type DeleteDomainInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Domain    string               `json:"domain" jsonschema:"The Pages domain name to delete,required"`
}

// ---------------------------------------------------------------------------
// Output types
// ---------------------------------------------------------------------------.

// DeploymentOutput represents a Pages deployment.
type DeploymentOutput struct {
	CreatedAt     string `json:"created_at"`
	URL           string `json:"url"`
	PathPrefix    string `json:"path_prefix"`
	RootDirectory string `json:"root_directory"`
}

// Output represents Pages settings for a project. GitLab answers the primary
// domain as pages_primary_domain and documents it as primary_domain, so it is
// published under both names.
type Output struct {
	toolutil.HintableOutput
	URL                   string             `json:"url"`
	IsUniqueDomainEnabled bool               `json:"is_unique_domain_enabled"`
	ForceHTTPS            bool               `json:"force_https"`
	Deployments           []DeploymentOutput `json:"deployments,omitempty"`
	PrimaryDomain         string             `json:"primary_domain"`
	PagesPrimaryDomain    string             `json:"pages_primary_domain"`
}

// CertificateOutput represents a Pages domain certificate, the four keys
// lib/api/entities/pages_domain_certificate.rb renders. Its expiry time is not
// one of them, so gl.PagesDomainCertificate's Expiration is left out rather
// than published empty. GitLab sends an expiry only as the
// certificate_expiration object of lib/api/entities/pages_domain_basic.rb,
// the instance-wide listing, which sends no certificate; the project routes
// render lib/api/entities/pages_domain.rb, which sends the certificate and no
// expiry.
type CertificateOutput struct {
	Subject         string `json:"subject"`
	Expired         bool   `json:"expired"`
	Certificate     string `json:"certificate,omitempty"`
	CertificateText string `json:"certificate_text,omitempty"`
}

// DomainOutput represents a Pages domain.
type DomainOutput struct {
	toolutil.HintableOutput
	Domain           string            `json:"domain"`
	AutoSslEnabled   bool              `json:"auto_ssl_enabled"`
	URL              string            `json:"url"`
	ProjectID        int64             `json:"project_id"`
	Verified         bool              `json:"verified"`
	VerificationCode string            `json:"verification_code"`
	EnabledUntil     string            `json:"enabled_until,omitempty"`
	Certificate      CertificateOutput `json:"certificate"`
	// CertificateExpiration is the top-level object GitLab sends on a domain
	// that has a certificate, beside the certificate itself.
	CertificateExpiration *toolutil.PagesCertificateExpirationOutput `json:"certificate_expiration,omitempty"`
}

// ListDomainsOutput wraps a list of Pages domains with pagination.
type ListDomainsOutput struct {
	toolutil.HintableOutput
	Domains    []DomainOutput            `json:"domains"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListAllDomainsOutput wraps one page of the instance's Pages domains and the
// pagination GitLab sent with it.
type ListAllDomainsOutput struct {
	toolutil.HintableOutput
	Domains    []DomainOutput            `json:"domains"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ---------------------------------------------------------------------------
// Handlers — PagesService
// ---------------------------------------------------------------------------.

// GetPages retrieves the Pages settings (URL, unique domain, force
// HTTPS, deployments) for a project via the GitLab Pages API
// (GET /projects/:id/pages).
func GetPages(ctx context.Context, client *gitlabclient.Client, input GetPagesInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}

	ctx, capture := gitlabclient.WithResponseCapture(ctx)
	pages, _, err := client.GL().Pages.GetPages(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("gitlab_pages_get", err, http.StatusNotFound,
			"verify project_id with project.get; Pages may not be configured for this project")
	}
	extra, err := toolutil.CapturedPagesSettings(capture)
	if err != nil {
		return Output{}, toolutil.WrapErr("gitlab_pages_get", err)
	}

	return toPagesOutput(pages, extra), nil
}

// UpdatePages updates the Pages settings for a project via the GitLab
// Pages API (PATCH /projects/:id/pages). Only the fields the caller sent are
// applied; pages_primary_domain must reference a domain previously added via
// [CreateDomain], and an empty one removes it.
//
// GitLab removes the primary domain only on null: it refuses "" as a domain
// the project does not have. client-go's option cannot carry null, so an empty
// value is written into the body through a request option (issue 1306).
func UpdatePages(ctx context.Context, client *gitlabclient.Client, input UpdatePagesInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}

	opts := gl.UpdatePagesOptions{}
	if input.PagesUniqueDomainEnabled != nil {
		opts.PagesUniqueDomainEnabled = input.PagesUniqueDomainEnabled
	}
	if input.PagesHTTPSOnly != nil {
		opts.PagesHTTPSOnly = input.PagesHTTPSOnly
	}
	var nulls toolutil.BodyEdit
	opts.PagesPrimaryDomain = toolutil.NullWhenZero(input.PagesPrimaryDomain, "pages_primary_domain", &nulls)

	ctx, capture := gitlabclient.WithResponseCapture(ctx)
	pages, _, err := client.GL().Pages.UpdatePages(string(input.ProjectID), opts, gl.WithContext(ctx), toolutil.EditJSONBody(nulls))
	if err != nil && toolutil.IsHTTPStatus(err, http.StatusBadRequest) && input.PagesPrimaryDomain != nil {
		return Output{}, toolutil.WrapErrWithHint("gitlab_pages_update", err,
			"pages_primary_domain takes the URL of one of the project's Pages domains, scheme included, as the url field of project.pages_domain_list gives it; add a domain with project.pages_domain_create first")
	}
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("gitlab_pages_update", err, http.StatusForbidden,
			"updating Pages settings requires Maintainer role")
	}
	extra, err := toolutil.CapturedPagesSettings(capture)
	if err != nil {
		return Output{}, toolutil.WrapErr("gitlab_pages_update", err)
	}

	return toPagesOutput(pages, extra), nil
}

// UnpublishPages removes the published Pages site for a project via
// the GitLab Pages API (DELETE /projects/:id/pages). Requires
// Maintainer or Owner role.
func UnpublishPages(ctx context.Context, client *gitlabclient.Client, input UnpublishPagesInput) error {
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}

	_, err := client.GL().Pages.UnpublishPages(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("gitlab_pages_unpublish", err, http.StatusForbidden,
			"unpublishing Pages requires Maintainer role; verify project_id")
	}

	return nil
}

// ---------------------------------------------------------------------------
// Handlers — PagesDomainsService
// ---------------------------------------------------------------------------.

// ListAllDomains returns one page of the Pages domains across the entire
// instance via the GitLab Pages domains admin API
// (GET /pages/domains). Requires administrator access.
func ListAllDomains(ctx context.Context, client *gitlabclient.Client, input ListAllDomainsInput) (ListAllDomainsOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	domains, resp, err := client.GL().PagesDomains.ListAllPagesDomains(gl.WithContext(ctx), toolutil.PaginationRequestOption(input.PaginationInput),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"domain": input.Domain}))
	if err != nil {
		if input.Domain != "" && toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return ListAllDomainsOutput{}, toolutil.WrapErrWithHint("gitlab_pages_domain_list_all", err,
				"no project of the instance holds this Pages domain: check its spelling, a subdomain included, or leave domain out to list every one")
		}
		return ListAllDomainsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_pages_domain_list_all", err, http.StatusForbidden,
			"listing all Pages domains requires admin token")
	}
	extras, err := toolutil.CapturedPagesDomains(captured, len(domains))
	if err != nil {
		return ListAllDomainsOutput{}, toolutil.WrapErr("gitlab_pages_domain_list_all", err)
	}

	out := ListAllDomainsOutput{
		Domains:    make([]DomainOutput, 0, len(domains)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, d := range domains {
		out.Domains = append(out.Domains, toDomainOutput(d, extras[i]))
	}

	return out, nil
}

// ListDomains returns the custom Pages domains configured for a
// project via the GitLab Pages domains API
// (GET /projects/:id/pages/domains). Supports pagination.
func ListDomains(ctx context.Context, client *gitlabclient.Client, input ListDomainsInput) (ListDomainsOutput, error) {
	if input.ProjectID == "" {
		return ListDomainsOutput{}, toolutil.ErrFieldRequired("project_id")
	}

	opts := &gl.ListPagesDomainsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	domains, resp, err := client.GL().PagesDomains.ListPagesDomains(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListDomainsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_pages_domain_list", err, http.StatusNotFound,
			"verify project_id with project.get; the project may have no Pages domains configured")
	}

	extras, err := toolutil.CapturedPagesDomains(captured, len(domains))
	if err != nil {
		return ListDomainsOutput{}, toolutil.WrapErr("gitlab_pages_domain_list", err)
	}
	out := ListDomainsOutput{
		Domains:    make([]DomainOutput, 0, len(domains)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, d := range domains {
		out.Domains = append(out.Domains, toDomainOutput(d, extras[i]))
	}

	return out, nil
}

// GetDomain retrieves a single Pages domain by name via the GitLab
// Pages domains API (GET /projects/:id/pages/domains/:domain).
func GetDomain(ctx context.Context, client *gitlabclient.Client, input GetDomainInput) (DomainOutput, error) {
	if input.ProjectID == "" {
		return DomainOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.Domain == "" {
		return DomainOutput{}, toolutil.ErrFieldRequired("domain")
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	domain, _, err := client.GL().PagesDomains.GetPagesDomain(string(input.ProjectID), input.Domain, gl.WithContext(ctx))
	if err != nil {
		return DomainOutput{}, toolutil.WrapErrWithStatusHint("gitlab_pages_domain_get", err, http.StatusNotFound,
			"verify domain with project.pages_domain_list; the domain may have been removed")
	}
	extra, err := toolutil.CapturedPagesDomain(captured)
	if err != nil {
		return DomainOutput{}, toolutil.WrapErr("gitlab_pages_domain_get", err)
	}

	return toDomainOutput(domain, extra), nil
}

// CreateDomain adds a new custom domain to a project's Pages
// configuration via the GitLab Pages domains API
// (POST /projects/:id/pages/domains). Optional AutoSslEnabled,
// Certificate, and Key fields are forwarded to the API.
func CreateDomain(ctx context.Context, client *gitlabclient.Client, input CreateDomainInput) (DomainOutput, error) {
	if input.ProjectID == "" {
		return DomainOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.Domain == "" {
		return DomainOutput{}, toolutil.ErrFieldRequired("domain")
	}

	opts := &gl.CreatePagesDomainOptions{
		Domain: new(input.Domain),
	}
	if input.AutoSslEnabled != nil {
		opts.AutoSslEnabled = input.AutoSslEnabled
	}
	if input.Certificate != "" {
		opts.Certificate = new(input.Certificate)
	}
	if input.Key != "" {
		opts.Key = new(input.Key)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	domain, _, err := client.GL().PagesDomains.CreatePagesDomain(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return DomainOutput{}, toolutil.WrapErrWithStatusHint("gitlab_pages_domain_create", err, http.StatusBadRequest,
			"domain must be a valid FQDN and not in use by another project; certificate and key must be PEM-encoded matching pair when provided; auto_ssl_enabled requires DNS A/AAAA record pointing to GitLab Pages; requires Maintainer role")
	}
	extra, err := toolutil.CapturedPagesDomain(captured)
	if err != nil {
		return DomainOutput{}, toolutil.WrapErr("gitlab_pages_domain_create", err)
	}

	return toDomainOutput(domain, extra), nil
}

// checkCredentialsRemovedTogether refuses an update that empties one of the
// certificate and the key without emptying the other: GitLab validates the
// key against the certificate and answers either removed alone with 400 "key
// doesn't match the certificate", and removes both when both are sent empty
// (measured on 19.5.0-ee). The refusal names the other field before any
// request.
func checkCredentialsRemovedTogether(input UpdateDomainInput) error {
	certificateEmptied := input.Certificate != nil && *input.Certificate == ""
	keyEmptied := input.Key != nil && *input.Key == ""
	if certificateEmptied && !keyEmptied {
		return errors.New("pagesDomainUpdate: an empty certificate removes the custom certificate only with an empty key; send key as an empty string too")
	}
	if keyEmptied && !certificateEmptied {
		return errors.New("pagesDomainUpdate: an empty key removes the custom certificate only with an empty certificate; send certificate as an empty string too")
	}
	return nil
}

// UpdateDomain updates the auto-SSL flag and/or custom certificate
// of an existing Pages domain via the GitLab Pages domains API
// (PUT /projects/:id/pages/domains/:domain).
func UpdateDomain(ctx context.Context, client *gitlabclient.Client, input UpdateDomainInput) (DomainOutput, error) {
	if input.ProjectID == "" {
		return DomainOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.Domain == "" {
		return DomainOutput{}, toolutil.ErrFieldRequired("domain")
	}

	if err := checkCredentialsRemovedTogether(input); err != nil {
		return DomainOutput{}, err
	}
	opts := &gl.UpdatePagesDomainOptions{Certificate: input.Certificate, Key: input.Key}
	if input.AutoSslEnabled != nil {
		opts.AutoSslEnabled = input.AutoSslEnabled
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	domain, _, err := client.GL().PagesDomains.UpdatePagesDomain(string(input.ProjectID), input.Domain, opts, gl.WithContext(ctx))
	if err != nil {
		return DomainOutput{}, toolutil.WrapErrWithStatusHint("gitlab_pages_domain_update", err, http.StatusBadRequest,
			"certificate and key must be PEM-encoded matching pair when provided; cannot set both auto_ssl_enabled and a custom certificate; requires Maintainer role")
	}
	extra, err := toolutil.CapturedPagesDomain(captured)
	if err != nil {
		return DomainOutput{}, toolutil.WrapErr("gitlab_pages_domain_update", err)
	}

	return toDomainOutput(domain, extra), nil
}

// DeleteDomain removes a custom Pages domain from a project via the
// GitLab Pages domains API
// (DELETE /projects/:id/pages/domains/:domain). Requires Maintainer
// or Owner role.
func DeleteDomain(ctx context.Context, client *gitlabclient.Client, input DeleteDomainInput) error {
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if input.Domain == "" {
		return toolutil.ErrFieldRequired("domain")
	}

	_, err := client.GL().PagesDomains.DeletePagesDomain(string(input.ProjectID), input.Domain, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("gitlab_pages_domain_delete", err, http.StatusForbidden,
			"deleting Pages domains requires Maintainer role; verify domain with project.pages_domain_list")
	}

	return nil
}

// ---------------------------------------------------------------------------
// Converters
// ---------------------------------------------------------------------------.

// toPagesOutput converts a [gl.Pages] response into the package's
// [Output], writing each deployment timestamp in the wire form.
//
// The primary domain comes off the captured answer, since client-go reads a
// key GitLab documents and does not send. What the SDK decoded is kept for an
// instance that would send the documented one.
func toPagesOutput(p *gl.Pages, extra toolutil.PagesSettingsExtra) Output {
	if p == nil {
		return Output{}
	}
	out := Output{
		URL:                   p.URL,
		IsUniqueDomainEnabled: p.IsUniqueDomainEnabled,
		ForceHTTPS:            p.ForceHTTPS,
		PrimaryDomain:         cmp.Or(extra.PagesPrimaryDomain, p.PrimaryDomain),
		PagesPrimaryDomain:    cmp.Or(extra.PagesPrimaryDomain, p.PrimaryDomain),
	}
	for _, d := range p.Deployments {
		out.Deployments = append(out.Deployments, DeploymentOutput{
			CreatedAt:     toolutil.RFC3339(d.CreatedAt),
			URL:           d.URL,
			PathPrefix:    d.PathPrefix,
			RootDirectory: d.RootDirectory,
		})
	}
	return out
}

// toDomainOutput converts a [gl.PagesDomain] response into the
// package's [DomainOutput], writing the optional EnabledUntil and
// certificate expiration timestamps in the wire form.
func toDomainOutput(d *gl.PagesDomain, extra toolutil.PagesDomainExtra) DomainOutput {
	if d == nil {
		return DomainOutput{}
	}
	out := DomainOutput{
		Domain:                d.Domain,
		AutoSslEnabled:        d.AutoSslEnabled,
		URL:                   d.URL,
		ProjectID:             d.ProjectID,
		Verified:              d.Verified,
		VerificationCode:      d.VerificationCode,
		CertificateExpiration: extra.CertificateExpiration,
		Certificate: CertificateOutput{
			Subject:         d.Certificate.Subject,
			Expired:         d.Certificate.Expired,
			Certificate:     d.Certificate.Certificate,
			CertificateText: d.Certificate.CertificateText,
		},
	}
	out.EnabledUntil = toolutil.RFC3339Ptr(d.EnabledUntil)
	return out
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------.

// projectDisplay renders the numeric project ID the GitLab Pages domains API
// reports, or nothing when it sent none.
//
// It used to render "#42", which reads as an issue or merge request reference
// and is the wrong shape for a project; and on every project-scoped call —
// where GitLab returns the domain without a project object at all — it printed
// "#0", a project that does not exist. A row with no value is not written.
func projectDisplay(id int64) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}

// ---------------------------------------------------------------------------
// Markdown formatters
// ---------------------------------------------------------------------------.
