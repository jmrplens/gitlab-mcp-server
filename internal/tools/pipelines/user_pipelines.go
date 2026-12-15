// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package pipelines

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opListMine is the operation the list of the caller's pipelines wraps its
// errors with.
const opListMine = "pipelineListMine"

// ListMineInput defines the filters of GET /pipelines, the pipelines the
// authenticated user triggered across every project (lib/api/ci/
// user_pipelines.rb). GitLab pages it by cursor alone and writes the next
// cursor into the Link header, so the input offers a page_token and a
// per_page and no page number.
type ListMineInput struct {
	Source        string `json:"source,omitempty"         jsonschema:"Filter by pipeline source (api, chat, container_registry_push, dependency_management_security_update, duo_workflow, external, external_pull_request_event, merge_request_event, ondemand_dast_scan, ondemand_dast_validation, parent_pipeline, pipeline, pipeline_execution_policy_schedule, push, schedule, security_orchestration_policy, trigger, unknown, web, webide). Child pipelines are left out unless source is parent_pipeline"`
	CreatedAfter  string `json:"created_after,omitempty"  jsonschema:"Return pipelines created after this time (ISO 8601 format, e.g. 2026-01-01T00:00:00Z)"`
	CreatedBefore string `json:"created_before,omitempty" jsonschema:"Return pipelines created before this time (ISO 8601 format, e.g. 2026-12-31T23:59:59Z)"`
	OrderBy       string `json:"order_by,omitempty"       jsonschema:"Order by field: created_at, the only order GitLab accepts here and its default"`
	Sort          string `json:"sort,omitempty"           jsonschema:"Sort direction: desc, the only direction GitLab accepts here and its default"`
	PerPage       int    `json:"per_page,omitempty"       jsonschema:"Items per page. Defaults to 20, minimum 1, maximum 100"`
	PageToken     string `json:"page_token,omitempty"     jsonschema:"Next page of the listing: the next_page_token of the previous response of this action, passed back unchanged. Leave it empty for the first page. GitLab pages this list by cursor only, so it has no page number"`
}

// MineProjectOutput mirrors gl.BasicProject, the API::Entities::
// ProjectIdentity GitLab presents as the project of each pipeline.
type MineProjectOutput struct {
	ID                int64  `json:"id"`
	Description       string `json:"description,omitempty"`
	Name              string `json:"name"`
	NameWithNamespace string `json:"name_with_namespace"`
	Path              string `json:"path"`
	PathWithNamespace string `json:"path_with_namespace"`
	CreatedAt         string `json:"created_at,omitempty"`
}

// MineMergeRequestOutput mirrors gl.UserPipelineMergeRequest: the merge
// request of a merge request pipeline, which GitLab sends only when the
// caller may read it.
type MineMergeRequestOutput struct {
	IID    int64  `json:"iid"`
	Title  string `json:"title"`
	WebURL string `json:"web_url"`
}

// MineOutput is one pipeline the caller triggered: every key
// API::Entities::Ci::UserPipeline sends, as gl.UserPipeline decodes it.
type MineOutput struct {
	ID             int64                   `json:"id"`
	IID            int64                   `json:"iid"`
	ProjectID      int64                   `json:"project_id"`
	Status         string                  `json:"status"`
	Source         string                  `json:"source"`
	Ref            string                  `json:"ref"`
	SHA            string                  `json:"sha"`
	Name           string                  `json:"name,omitempty"`
	WebURL         string                  `json:"web_url"`
	CreatedAt      string                  `json:"created_at,omitempty"`
	UpdatedAt      string                  `json:"updated_at,omitempty"`
	StartedAt      string                  `json:"started_at,omitempty"`
	FinishedAt     string                  `json:"finished_at,omitempty"`
	Duration       *int64                  `json:"duration,omitempty"`
	QueuedDuration *int64                  `json:"queued_duration,omitempty"`
	DetailedStatus *StatusOutput           `json:"detailed_status,omitempty"`
	MergeRequest   *MineMergeRequestOutput `json:"merge_request,omitempty"`
	Project        *MineProjectOutput      `json:"project,omitempty"`
}

// ListMineOutput holds one page of the caller's pipelines. Its pagination
// block names the next page by next_page_token only, since GitLab sends no
// page number for this list.
type ListMineOutput struct {
	toolutil.HintableOutput
	Pipelines  []MineOutput              `json:"pipelines"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// buildListMineOpts maps the input onto client-go's options, setting only
// what the caller gave and refusing a date that does not parse. A page_token
// that is a next link a previous response published is applied whole by
// [toolutil.KeysetContinuation]; any other is a bare cursor, sent as one.
func buildListMineOpts(input ListMineInput) (*gl.ListUserPipelinesOptions, error) {
	opts := &gl.ListUserPipelinesOptions{}
	if input.Source != "" {
		opts.Source = new(gl.PipelineSource(input.Source))
	}
	if input.OrderBy != "" {
		opts.OrderBy = new(input.OrderBy)
	}
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}
	if input.PerPage > 0 {
		opts.PerPage = new(int64(input.PerPage))
	}
	if input.PageToken != "" && !strings.Contains(input.PageToken, "?") {
		opts.Cursor = new(input.PageToken)
	}
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: input.CreatedAfter, Dest: &opts.CreatedAfter},
		toolutil.TimeInput{Field: "created_before", Value: input.CreatedBefore, Dest: &opts.CreatedBefore},
	); err != nil {
		return nil, err
	}
	return opts, nil
}

// ListMine lists the pipelines the authenticated user triggered across every
// project it can still read (GET /pipelines), newest first.
func ListMine(ctx context.Context, client *gitlabclient.Client, input ListMineInput) (ListMineOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListMineOutput{}, err
	}
	opts, err := buildListMineOpts(input)
	if err != nil {
		return ListMineOutput{}, fmt.Errorf("%s: %w", opListMine, err)
	}
	continuation := toolutil.KeysetContinuation(toolutil.KeysetPaginationInput{PageToken: input.PageToken})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	pipelines, resp, err := client.GL().Pipelines.ListUserPipelines(opts, gl.WithContext(ctx), continuation)
	if err != nil {
		return ListMineOutput{}, toolutil.WrapErrWithStatusHint(opListMine, err, http.StatusBadRequest,
			"source must be one of the documented pipeline sources, order_by only created_at and sort only desc; pass page_token back exactly as next_page_token published it")
	}
	extras, err := readCapturedMine(captured, len(pipelines))
	if err != nil {
		return ListMineOutput{}, fmt.Errorf("%s: %w", opListMine, err)
	}
	out := make([]MineOutput, len(pipelines))
	for i, p := range pipelines {
		out[i] = mineOutput(p, extras[i])
	}
	return ListMineOutput{Pipelines: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// mineOutput converts one gl.UserPipeline to its output shape, its two
// durations taken from the captured answer so a null stays apart from 0.
func mineOutput(p *gl.UserPipeline, extra mineExtra) MineOutput {
	out := MineOutput{
		ID:             p.ID,
		IID:            p.IID,
		ProjectID:      p.ProjectID,
		Status:         p.Status,
		Source:         string(p.Source),
		Ref:            p.Ref,
		SHA:            p.SHA,
		Name:           p.Name,
		WebURL:         p.WebURL,
		CreatedAt:      toolutil.FormatTimePtr(p.CreatedAt),
		UpdatedAt:      toolutil.FormatTimePtr(p.UpdatedAt),
		StartedAt:      toolutil.FormatTimePtr(p.StartedAt),
		FinishedAt:     toolutil.FormatTimePtr(p.FinishedAt),
		Duration:       extra.Duration,
		QueuedDuration: extra.QueuedDuration,
		DetailedStatus: detailedStatusOutput(p.DetailedStatus),
	}
	if p.MergeRequest != nil {
		out.MergeRequest = &MineMergeRequestOutput{IID: p.MergeRequest.IID, Title: p.MergeRequest.Title, WebURL: p.MergeRequest.WebURL}
	}
	if p.Project != nil {
		out.Project = &MineProjectOutput{
			ID:                p.Project.ID,
			Description:       p.Project.Description,
			Name:              p.Project.Name,
			NameWithNamespace: p.Project.NameWithNamespace,
			Path:              p.Project.Path,
			PathWithNamespace: p.Project.PathWithNamespace,
			CreatedAt:         toolutil.FormatTimePtr(p.Project.CreatedAt),
		}
	}
	return out
}

// FormatListMineMarkdown renders a page of the caller's pipelines as a
// Markdown table, each row naming the project it ran in.
func FormatListMineMarkdown(out ListMineOutput) string {
	if len(out.Pipelines) == 0 {
		return toolutil.EmptyMessage("pipelines triggered by you")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Your Pipelines", len(out.Pipelines), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Project", "Status", "Source", "Ref", "SHA", "Created"))
	for _, p := range out.Pipelines {
		project := ""
		if p.Project != nil {
			project = toolutil.EscapeMdTableCell(p.Project.PathWithNamespace)
		}
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink(fmt.Sprintf("#%d", p.ID), p.WebURL),
			project,
			pipelineStatusCell(p.Status),
			toolutil.EscapeMdTableCell(p.Source),
			toolutil.EscapeMdTableCell(p.Ref),
			toolutil.EscapeMdTableCell(shortSHA(p.SHA)),
			toolutil.EscapeMdTableCell(toolutil.FormatTime(p.CreatedAt)),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionPipelineGet, "see one pipeline in full with its project_id"),
		toolutil.HintAction(actionJobList, "see the jobs of a pipeline"),
	)
	return b.String()
}
