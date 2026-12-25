// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package pipelines

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opListWithUser is the operation the list of a project's pipelines with the
// user of each wraps its errors with.
const opListWithUser = "pipelineListWithUser"

// listWithUserNotFoundHint is what a caller can check when GitLab answers a
// null project, which is one it does not find or does not show the caller.
const listWithUserNotFoundHint = "verify project_path with project.get; it is the full path, group/project, and never a numeric ID"

// ListWithUserInput defines the filters of Project.pipelines, the GraphQL
// field client-go's ListProjectPipelinesWithUser reads. It has no date of
// creation, YAML error or ordering filter: the REST list [ListInput] describes
// has them, and GitLab's field does not. GitLab 19.7 gave the field a name
// filter as an experiment, which it drops without a word while its flag is
// off, so a caller filtering by name is sent to that list too.
type ListWithUserInput struct {
	ProjectPath   string `json:"project_path"             jsonschema:"Full path of the project (e.g. my-group/my-project). GitLab takes no numeric ID here,required"`
	Scope         string `json:"scope,omitempty"          jsonschema:"Filter by scope (running, pending, finished, branches, tags)"`
	Status        string `json:"status,omitempty"         jsonschema:"Filter by status (created, waiting_for_resource, preparing, waiting_for_callback, pending, running, success, failed, canceling, canceled, skipped, manual, scheduled)"`
	Source        string `json:"source,omitempty"         jsonschema:"Filter by pipeline source (api, chat, container_registry_push, dependency_management_security_update, duo_workflow, external, external_pull_request_event, merge_request_event, ondemand_dast_scan, ondemand_dast_validation, parent_pipeline, pipeline, pipeline_execution_policy_schedule, push, schedule, security_orchestration_policy, trigger, unknown, web, webide). Child pipelines are left out unless source is parent_pipeline"`
	Ref           string `json:"ref,omitempty"            jsonschema:"Filter by branch or tag name"`
	SHA           string `json:"sha,omitempty"            jsonschema:"Filter by commit SHA"`
	Username      string `json:"username,omitempty"       jsonschema:"Filter by username that triggered the pipeline"`
	UpdatedAfter  string `json:"updated_after,omitempty"  jsonschema:"Return pipelines updated after date (ISO 8601 format, e.g. 2026-01-01T00:00:00Z)"`
	UpdatedBefore string `json:"updated_before,omitempty" jsonschema:"Return pipelines updated before date (ISO 8601 format, e.g. 2026-12-31T23:59:59Z)"`
	toolutil.GraphQLCursorPaginationInput
}

// WithUserOutput is one pipeline of a project with the user who triggered it,
// every field of gl.PipelineWithUser. GitLab's Pipeline type has no absolute
// URL, so there is none here: pipeline.get answers it. User is omitted for a
// pipeline GitLab reports no user of, which is one nobody triggered or whose
// user the caller may not see.
type WithUserOutput struct {
	ID         int64                    `json:"id"`
	IID        int64                    `json:"iid"`
	Status     string                   `json:"status"`
	Source     string                   `json:"source"`
	Ref        string                   `json:"ref"`
	SHA        string                   `json:"sha"`
	Name       string                   `json:"name,omitempty"`
	User       *toolutil.UserCoreOutput `json:"user,omitempty"`
	CreatedAt  string                   `json:"created_at"`
	UpdatedAt  string                   `json:"updated_at"`
	StartedAt  string                   `json:"started_at,omitempty"`
	FinishedAt string                   `json:"finished_at,omitempty"`
}

// ListWithUserOutput holds one page of a project's pipelines with their
// users, and the cursors of the pages beside it.
type ListWithUserOutput struct {
	toolutil.HintableOutput
	Pipelines  []WithUserOutput                 `json:"pipelines"`
	Pagination toolutil.GraphQLPaginationOutput `json:"pagination"`
}

// buildListWithUserOpts maps the input onto client-go's options, setting only
// what the caller gave.
//
// A source outside GitLab's vocabulary is refused here because GitLab's field
// takes source as a free string and drops one it does not know: the page it
// then answers is the unfiltered one, which a caller would read as the
// pipelines of that source. GitLab refuses a scope or a status it does not
// know itself, since both are enums of its schema.
func buildListWithUserOpts(input ListWithUserInput) (*gl.ListProjectPipelinesWithUserOptions, error) {
	opts := &gl.ListProjectPipelinesWithUserOptions{}
	if input.Scope != "" {
		opts.Scope = new(input.Scope)
	}
	if input.Status != "" {
		opts.Status = new(gl.BuildStateValue(input.Status))
	}
	if input.Source != "" {
		if !slices.Contains(pipelineSourceValues, input.Source) {
			return nil, toolutil.ErrInvalidEnum("source", input.Source, pipelineSourceValues)
		}
		opts.Source = new(gl.PipelineSource(input.Source))
	}
	if input.Ref != "" {
		opts.Ref = new(input.Ref)
	}
	if input.SHA != "" {
		opts.SHA = new(input.SHA)
	}
	if input.Username != "" {
		opts.Username = new(input.Username)
	}
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "updated_after", Value: input.UpdatedAfter, Dest: &opts.UpdatedAfter},
		toolutil.TimeInput{Field: "updated_before", Value: input.UpdatedBefore, Dest: &opts.UpdatedBefore},
	); err != nil {
		return nil, err
	}
	cursor, err := input.Resolve()
	if err != nil {
		return nil, err
	}
	if cursor.After != "" {
		opts.After = new(cursor.After)
	}
	if cursor.Before != "" {
		opts.Before = new(cursor.Before)
	}
	if cursor.First != nil {
		opts.First = new(int64(*cursor.First))
	}
	if cursor.Last != nil {
		opts.Last = new(int64(*cursor.Last))
	}
	return opts, nil
}

// ListWithUser lists a project's pipelines with the user who triggered each
// one, newest first, in one GraphQL request. The REST list behind [List]
// answers no user, so telling who ran each of its rows takes one
// [Get] per pipeline.
func ListWithUser(ctx context.Context, client *gitlabclient.Client, input ListWithUserInput) (ListWithUserOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListWithUserOutput{}, err
	}
	path := strings.TrimSpace(input.ProjectPath)
	if path == "" {
		return ListWithUserOutput{}, toolutil.ErrRequiredString(opListWithUser, "project_path")
	}
	// Every project sits in a namespace, so a value without a slash names
	// none: it is the numeric ID the REST actions take, which GitLab's
	// GraphQL API answers as a project that does not exist.
	if !strings.Contains(path, "/") {
		return ListWithUserOutput{}, fmt.Errorf("%s: project_path %q is not a full path. Pass group/project, the path_with_namespace project.get answers, and not a numeric ID", opListWithUser, path)
	}
	opts, err := buildListWithUserOpts(input)
	if err != nil {
		return ListWithUserOutput{}, fmt.Errorf("%s: %w", opListWithUser, err)
	}
	pipelines, resp, err := client.GL().Pipelines.ListProjectPipelinesWithUser(path, opts, gl.WithContext(ctx))
	if err != nil {
		return ListWithUserOutput{}, toolutil.WrapErrWithStatusHint(opListWithUser, err, http.StatusNotFound, listWithUserNotFoundHint)
	}
	out := ListWithUserOutput{
		Pipelines: make([]WithUserOutput, len(pipelines)),
		// The SDK sets PageInfo on every answer it returns without an error.
		Pagination: toolutil.GraphQLPaginationOutput{
			HasNextPage:     resp.PageInfo.HasNextPage,
			HasPreviousPage: resp.PageInfo.HasPreviousPage,
			EndCursor:       resp.PageInfo.EndCursor,
			StartCursor:     resp.PageInfo.StartCursor,
		},
	}
	for i, p := range pipelines {
		out.Pipelines[i] = withUserOutput(p)
	}
	return out, nil
}

// withUserOutput converts one gl.PipelineWithUser to its output shape.
func withUserOutput(p *gl.PipelineWithUser) WithUserOutput {
	return WithUserOutput{
		ID:         p.ID,
		IID:        p.IID,
		Status:     string(p.Status),
		Source:     string(p.Source),
		Ref:        p.Ref,
		SHA:        p.SHA,
		Name:       p.Name,
		User:       toolutil.NewUserCoreOutput(p.User),
		CreatedAt:  toolutil.FormatTimePtr(p.CreatedAt),
		UpdatedAt:  toolutil.FormatTimePtr(p.UpdatedAt),
		StartedAt:  toolutil.FormatTimePtr(p.StartedAt),
		FinishedAt: toolutil.FormatTimePtr(p.FinishedAt),
	}
}

// FormatListWithUserMarkdown renders a page of a project's pipelines as a
// Markdown table, each row naming the user who triggered it. The ID is not
// linked, since GitLab's field answers no absolute URL of a pipeline.
func FormatListWithUserMarkdown(out ListWithUserOutput) string {
	if len(out.Pipelines) == 0 {
		return toolutil.EmptyMessage("pipelines")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Pipelines", len(out.Pipelines), toolutil.PaginationOutput{HasMore: out.Pagination.HasNextPage})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Triggered By", "Status", "Source", "Ref", "SHA", "Created"))
	linked := false
	for _, p := range out.Pipelines {
		user := ""
		if p.User != nil {
			user = toolutil.MdUserLink(p.User.Username, p.User.WebURL)
			linked = linked || p.User.WebURL != ""
		}
		b.WriteString(toolutil.MarkdownTableRow(
			fmt.Sprintf("#%d", p.ID),
			user,
			pipelineStatusCell(p.Status),
			toolutil.EscapeMdTableCell(p.Source),
			toolutil.EscapeMdTableCell(p.Ref),
			toolutil.EscapeMdTableCell(shortSHA(p.SHA)),
			toolutil.EscapeMdTableCell(toolutil.FormatTime(p.CreatedAt)),
		))
	}
	toolutil.WriteGraphQLPagination(&b, out.Pagination, len(out.Pipelines))
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, linked,
		toolutil.HintAction(actionPipelineGet, "see one pipeline in full, its URL included"),
		toolutil.HintAction(actionJobList, "see the jobs of a pipeline"),
	)
	return b.String()
}
