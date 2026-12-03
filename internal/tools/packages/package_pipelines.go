// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package packages

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opPipelineList names the list of a package's pipelines in every error it
// wraps.
const opPipelineList = "package_pipeline_list"

// packagePipelinesPathFormat is GET /projects/:id/packages/:package_id/
// pipelines, with the project's escaped ID or path and the package ID in its
// segments. client-go has no method for it, so the request is built here.
const packagePipelinesPathFormat = "projects/%s/packages/%d/pipelines"

// maxPipelinesPerPage is the largest per_page the route accepts: GitLab
// overrides the shared pagination params to restrict it to 1..20
// (lib/api/project_packages.rb).
const maxPipelinesPerPage = 20

// hintPipelineList is the way out of a refusal of the list: GitLab answers
// 404 for a package it holds no build information for as it does for one
// that does not exist, and 400 for a per_page above 20 or a cursor it did not
// write.
const hintPipelineList = "verify package_id with package.list (each version is a package of its own); GitLab answers 404 for a package type it records no build information for, accepts per_page from 1 to 20, and reads page_token only as next_page_token published it"

// PipelineListInput names the package whose pipelines are listed. GitLab
// pages the list by cursor alone (lib/api/project_packages.rb sets keyset as
// the only pagination), so the input offers a page_token and a per_page and
// no page number.
type PipelineListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"           jsonschema:"Project ID or URL-encoded path,required"`
	PackageID int64                `json:"package_id"           jsonschema:"Package ID, as package.list or package.group_list returns it,required"`
	PerPage   int                  `json:"per_page,omitempty"   jsonschema:"Items per page, from 1 to 20 (GitLab's own ceiling for this list). Defaults to 20"`
	PageToken string               `json:"page_token,omitempty" jsonschema:"Next page of the listing: the next_page_token of the previous response of this action, passed back unchanged. Leave it empty for the first page. GitLab pages this list by cursor only, so it has no page number"`
}

// PipelineListOutput holds one page of the pipelines that built a package,
// newest first, each in the shape lib/api/entities/package/pipeline.rb
// renders. The pagination block names the next page by next_page_token only.
type PipelineListOutput struct {
	toolutil.HintableOutput
	ProjectID  string                           `json:"project_id"`
	PackageID  int64                            `json:"package_id"`
	Pipelines  []toolutil.PackagePipelineOutput `json:"pipelines"`
	Pagination toolutil.PaginationOutput        `json:"pagination"`
}

// packagePipelineResponse decodes one API::Entities::Package::Pipeline: the
// keys of API::Entities::Ci::PipelineBasic and the UserBasic who ran it.
type packagePipelineResponse struct {
	ID        int64                     `json:"id"`
	IID       int64                     `json:"iid"`
	ProjectID int64                     `json:"project_id"`
	SHA       string                    `json:"sha"`
	Ref       string                    `json:"ref"`
	Status    string                    `json:"status"`
	Source    string                    `json:"source"`
	CreatedAt *time.Time                `json:"created_at"`
	UpdatedAt *time.Time                `json:"updated_at"`
	WebURL    string                    `json:"web_url"`
	User      *toolutil.UserBasicOutput `json:"user"`
}

// PipelineList lists the pipelines that built a package, through GET
// /projects/:id/packages/:package_id/pipelines. A page_token that is a next
// link a previous response published is applied whole by
// [toolutil.KeysetContinuation]; any other is a bare cursor, sent as one.
func PipelineList(ctx context.Context, client *gitlabclient.Client, input PipelineListInput) (PipelineListOutput, error) {
	if err := toolutil.RequireProjectItem(ctx, opPipelineList, input.ProjectID, paramPackageID, input.PackageID); err != nil {
		return PipelineListOutput{}, err
	}
	if input.PerPage < 0 || input.PerPage > maxPipelinesPerPage {
		return PipelineListOutput{}, fmt.Errorf("%s: per_page must be between 1 and %d, got %d", opPipelineList, maxPipelinesPerPage, input.PerPage)
	}
	path := fmt.Sprintf(packagePipelinesPathFormat, gl.PathEscape(input.ProjectID.String()), input.PackageID)
	options := []gl.RequestOptionFunc{
		gl.WithContext(ctx),
		toolutil.KeysetContinuation(toolutil.KeysetPaginationInput{PageToken: input.PageToken}),
	}
	req, err := client.GL().NewRequest(http.MethodGet, path, pipelineListQuery(input), options)
	if err != nil {
		return PipelineListOutput{}, toolutil.WrapErr(opPipelineList, err)
	}
	var pipelines []packagePipelineResponse
	resp, err := client.GL().Do(req, &pipelines)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return PipelineListOutput{}, toolutil.WrapErrWithHint(opPipelineList, err, hintPipelineList)
		}
		return PipelineListOutput{}, toolutil.WrapErrWithStatusHint(opPipelineList, err, http.StatusNotFound, hintPipelineList)
	}
	out := PipelineListOutput{
		ProjectID:  input.ProjectID.String(),
		PackageID:  input.PackageID,
		Pipelines:  make([]toolutil.PackagePipelineOutput, len(pipelines)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, p := range pipelines {
		out.Pipelines[i] = toolutil.PackagePipelineOutput{
			ID:        p.ID,
			IID:       p.IID,
			ProjectID: p.ProjectID,
			SHA:       p.SHA,
			Ref:       p.Ref,
			Status:    p.Status,
			Source:    p.Source,
			CreatedAt: toolutil.RFC3339Ptr(p.CreatedAt),
			UpdatedAt: toolutil.RFC3339Ptr(p.UpdatedAt),
			WebURL:    p.WebURL,
			User:      p.User,
		}
	}
	return out, nil
}

// pipelineListOptions is the query of the list: the per_page and the cursor
// the route declares, each left out when empty so GitLab applies its default.
type pipelineListOptions struct {
	PerPage int    `url:"per_page,omitempty"`
	Cursor  string `url:"cursor,omitempty"`
}

// pipelineListQuery maps the input onto the query: the caller's per_page, and
// a page_token that is a bare cursor rather than a published next link, which
// [toolutil.KeysetContinuation] applies whole instead.
func pipelineListQuery(input PipelineListInput) pipelineListOptions {
	opts := pipelineListOptions{PerPage: input.PerPage}
	if !strings.Contains(input.PageToken, "?") {
		opts.Cursor = input.PageToken
	}
	return opts
}

// FormatPipelineListMarkdown renders a page of a package's pipelines as a
// Markdown table, each pipeline linked to its page.
func FormatPipelineListMarkdown(out PipelineListOutput) string {
	if len(out.Pipelines) == 0 {
		return toolutil.EmptyMessage("pipelines that built this package")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, fmt.Sprintf("Package %d Pipelines", out.PackageID), len(out.Pipelines), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Status", "Ref", "SHA", "Source", "User", "Created"))
	linked := false
	for _, p := range out.Pipelines {
		linked = linked || p.WebURL != ""
		user := ""
		if p.User != nil {
			user = toolutil.EscapeMdTableCell(p.User.Username)
		}
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink("#"+strconv.FormatInt(p.ID, 10), p.WebURL),
			toolutil.EscapeMdTableCell(p.Status),
			toolutil.EscapeMdTableCell(p.Ref),
			toolutil.MdCodeSpanCell(shortDigest(p.SHA)),
			toolutil.EscapeMdTableCell(p.Source),
			user,
			toolutil.FormatTime(p.CreatedAt),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, linked,
		toolutil.HintAction(actionPackageGet, "read the package these pipelines built"),
		toolutil.HintAction("pipeline.get", "read one of these pipelines, given its id"),
	)
	return b.String()
}
