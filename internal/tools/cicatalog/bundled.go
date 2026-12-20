// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// bundled.go reads the bundled components of the GitLab-maintained catalog
// resources (lib/api/ci/catalog.rb), which GitLab 19.7 added so that another
// instance can copy them. client-go models none of the three routes, so every
// request is built here through NewRequest.

package cicatalog

import (
	"context"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the bundled components.
const (
	bundledComponentsPath = "ci/catalog/bundled_components"
	bundledComponentPath  = "ci/catalog/bundled_components/component"
	bundledVersionPath    = "ci/catalog/bundled_components/version"
)

// The operations the bundled component actions wrap their errors with.
const (
	opBundledComponentList = "ci_catalog_bundled_component_list"
	opBundledComponentGet  = "ci_catalog_bundled_component_get"
	opBundledVersionGet    = "ci_catalog_bundled_version_get"
)

// keysetPagination is the one pagination the bundled component list serves.
const keysetPagination = "keyset"

// The hints of a refused bundled component request.
const (
	hintBundledNotFound    = "GitLab found no bundled component or version under that server_fqdn, full_path, semver and name, or it is older than 19.7 and has no such route. List what the instance bundles with ci_catalog.bundled_component_list and copy the four values from a row"
	hintBundledListing     = "GitLab has served the bundled components since 19.7, so an older instance answers 404"
	hintBundledRateLimited = "GitLab limits how often one address reads the bundled components. Wait before asking again"
)

// BundledComponentListInput selects one page of the bundled components.
type BundledComponentListInput struct {
	OrderBy   string `json:"order_by,omitempty"   jsonschema:"Field to order the components by: id, the default and the one GitLab takes"`
	Sort      string `json:"sort,omitempty"       jsonschema:"Sort direction: asc, the default and the one GitLab takes"`
	PerPage   int    `json:"per_page,omitempty"   jsonschema:"Components per page, 1 to 100 (default 20)"`
	PageToken string `json:"page_token,omitempty" jsonschema:"Next page of the listing: the next_page_token of the previous response, passed back unchanged. Leave it empty for the first page"`
}

// bundledListQuery is the query of the list. GitLab pages it by keyset alone,
// so the pagination is not offered.
type bundledListQuery struct {
	Pagination string `url:"pagination"`
	Cursor     string `url:"cursor,omitempty"`
	OrderBy    string `url:"order_by,omitempty"`
	Sort       string `url:"sort,omitempty"`
	PerPage    int    `url:"per_page,omitempty"`
}

// BundledVersionGetInput names one version of a GitLab-maintained catalog
// resource.
type BundledVersionGetInput struct {
	ServerFQDN string `json:"server_fqdn" url:"server_fqdn" jsonschema:"Host name of the server that published the version, such as gitlab.com,required"`
	FullPath   string `json:"full_path"   url:"full_path"   jsonschema:"Full path of the catalog resource project, such as components/sast,required"`
	Semver     string `json:"semver"      url:"semver"      jsonschema:"Semantic version, such as 1.2.0,required"`
}

// BundledComponentGetInput names one component of such a version.
type BundledComponentGetInput struct {
	BundledVersionGetInput
	Name string `json:"name" url:"name" jsonschema:"Name of the component, such as sast,required"`
}

// BundledComponent is one bundled component, as
// API::Entities::Ci::Catalog::BundledComponent renders it.
type BundledComponent struct {
	ServerFQDN string `json:"server_fqdn"`
	FullPath   string `json:"full_path"`
	Semver     string `json:"semver"`
	Name       string `json:"name"`
	FileSHA256 string `json:"file_sha256"`
}

// BundledComponentListOutput is one page of the bundled components.
type BundledComponentListOutput struct {
	toolutil.HintableOutput
	Components []BundledComponent        `json:"components"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// BundledComponentOutput is one bundled component with its content.
type BundledComponentOutput struct {
	toolutil.HintableOutput
	BundledComponent
	// Spec is the component's spec header, whose inputs entry names what an
	// include can set.
	Spec map[string]any `json:"spec,omitzero"`
	// Content is the bundled file as GitLab stores it.
	Content string `json:"content"`
}

// BundledVersionOutput is one version of a GitLab-maintained catalog
// resource, as API::Entities::Ci::Catalog::BundledVersion renders it.
type BundledVersionOutput struct {
	toolutil.HintableOutput
	ServerFQDN  string `json:"server_fqdn"`
	FullPath    string `json:"full_path"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Semver      string `json:"semver"`
	ReleasedAt  string `json:"released_at"`
	Readme      string `json:"readme"`
}

// BundledComponentList lists the bundled components of the GitLab-maintained
// catalog resources, through GET /ci/catalog/bundled_components. A page_token
// that is a next link a previous response published is applied whole by
// [toolutil.KeysetContinuation], and any other is a bare cursor, sent as one.
func BundledComponentList(ctx context.Context, client *gitlabclient.Client, input BundledComponentListInput) (BundledComponentListOutput, error) {
	query := bundledListQuery{Pagination: keysetPagination, OrderBy: input.OrderBy, Sort: input.Sort, PerPage: input.PerPage}
	if !strings.Contains(input.PageToken, "?") {
		query.Cursor = input.PageToken
	}
	var components []BundledComponent
	resp, err := getBundled(client, bundledComponentsPath, &query, &components, gl.WithContext(ctx),
		toolutil.KeysetContinuation(toolutil.KeysetPaginationInput{PageToken: input.PageToken}))
	if err != nil {
		return BundledComponentListOutput{}, bundledRefusal(opBundledComponentList, err, hintBundledListing)
	}
	if components == nil {
		components = []BundledComponent{}
	}
	return BundledComponentListOutput{Components: components, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// BundledComponentGet reads one bundled component with its content, through
// GET /ci/catalog/bundled_components/component.
func BundledComponentGet(ctx context.Context, client *gitlabclient.Client, input BundledComponentGetInput) (BundledComponentOutput, error) {
	if err := requireBundledVersion(opBundledComponentGet, input.BundledVersionGetInput); err != nil {
		return BundledComponentOutput{}, err
	}
	if strings.TrimSpace(input.Name) == "" {
		return BundledComponentOutput{}, toolutil.ErrRequiredString(opBundledComponentGet, "name")
	}
	var out BundledComponentOutput
	if _, err := getBundled(client, bundledComponentPath, &input, &out, gl.WithContext(ctx)); err != nil {
		return BundledComponentOutput{}, bundledRefusal(opBundledComponentGet, err, hintBundledNotFound)
	}
	return out, nil
}

// BundledVersionGet reads the metadata and README of one version, through GET
// /ci/catalog/bundled_components/version.
func BundledVersionGet(ctx context.Context, client *gitlabclient.Client, input BundledVersionGetInput) (BundledVersionOutput, error) {
	if err := requireBundledVersion(opBundledVersionGet, input); err != nil {
		return BundledVersionOutput{}, err
	}
	var out BundledVersionOutput
	if _, err := getBundled(client, bundledVersionPath, &input, &out, gl.WithContext(ctx)); err != nil {
		return BundledVersionOutput{}, bundledRefusal(opBundledVersionGet, err, hintBundledNotFound)
	}
	return out, nil
}

// requireBundledVersion refuses, before any request, a version named by less
// than the three values GitLab requires.
func requireBundledVersion(op string, input BundledVersionGetInput) error {
	for _, required := range []struct{ name, value string }{
		{"server_fqdn", input.ServerFQDN},
		{"full_path", input.FullPath},
		{"semver", input.Semver},
	} {
		if strings.TrimSpace(required.value) == "" {
			return toolutil.ErrRequiredString(op, required.name)
		}
	}
	return nil
}

// getBundled sends one read of the bundled components and decodes its answer
// into out, its options carrying the caller's context.
func getBundled(client *gitlabclient.Client, path string, query, out any, options ...gl.RequestOptionFunc) (*gl.Response, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, query, options)
	if err != nil {
		return nil, err
	}
	return client.GL().Do(req, out)
}

// bundledRefusal wraps what GitLab refused a bundled component request with,
// notFound saying what a 404 of this route means.
func bundledRefusal(op string, err error, notFound string) error {
	if toolutil.IsHTTPStatus(err, http.StatusTooManyRequests) {
		return toolutil.WrapErrWithHint(op, err, hintBundledRateLimited)
	}
	return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, notFound)
}

// FormatBundledComponentListMarkdown renders a page of bundled components as
// a table.
func FormatBundledComponentListMarkdown(out BundledComponentListOutput) string {
	if len(out.Components) == 0 {
		return toolutil.EmptyMessage("bundled catalog components")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Bundled Catalog Components", len(out.Components), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Name", "Project", "Version", "Server", "SHA-256"))
	for _, c := range out.Components {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(c.Name),
			toolutil.EscapeMdTableCell(c.FullPath),
			toolutil.EscapeMdTableCell(c.Semver),
			toolutil.EscapeMdTableCell(c.ServerFQDN),
			toolutil.MdCodeSpanCell(c.FileSHA256),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionBundledComponentGet, "read one component with its content"),
		toolutil.HintAction(actionBundledVersionGet, "read the README of its version"))
	return b.String()
}

// FormatBundledComponentMarkdown renders one bundled component as a card,
// its content in a fenced block.
func FormatBundledComponentMarkdown(out BundledComponentOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Bundled Catalog Component: "+out.Name)
	c.Field("Project", out.FullPath)
	c.Field("Version", out.Semver)
	c.Field("Server", out.ServerFQDN)
	c.Code("SHA-256", out.FileSHA256)
	c.Fence("Content", "", out.Content)
	c.End(toolutil.HintAction(actionBundledVersionGet, "read the README of its version"),
		toolutil.HintAction(actionBundledComponentList, "see the other bundled components"))
	return b.String()
}

// FormatBundledVersionMarkdown renders one version of a GitLab-maintained
// catalog resource as a card, its README quoted.
func FormatBundledVersionMarkdown(out BundledVersionOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Bundled Catalog Version: "+out.Name+" "+out.Semver)
	c.Field("Project", out.FullPath)
	c.Field("Server", out.ServerFQDN)
	c.Time("Released", out.ReleasedAt)
	c.Text("Description", out.Description)
	c.Text("README", out.Readme)
	c.End(toolutil.HintAction(actionBundledComponentList, "see the components of the version"))
	return b.String()
}
