// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package ciyamltemplates

import (
	"context"
	"errors"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ---------------------------------------------------------------------------
// List
// ---------------------------------------------------------------------------.

// ListInput is the input for listing CI YAML templates. It mirrors
// gl.ListCIYMLTemplatesOptions, whose only field is the embedded gl.ListOptions.
// The offset (page/per_page) parameters map onto the embedded gl.ListOptions
// via toolutil.ApplyListOptions; its keyset fields are not offered, since
// GitLab pages this list by offset alone, and neither are order_by and sort,
// which the route does not declare (issue 1670).
type ListInput struct {
	toolutil.PaginationInput
}

// TemplateListItem represents a CI YAML template in a list.
type TemplateListItem = toolutil.TemplateMarkdown

// ListOutput is the output for listing CI YAML templates.
type ListOutput struct {
	toolutil.HintableOutput
	Templates  []TemplateListItem        `json:"templates"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// List lists all available CI YAML templates.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	opts := &gl.ListCIYMLTemplatesOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	items, resp, err := client.GL().CIYMLTemplate.ListAllTemplates(opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("list_ci_yml_templates", err, http.StatusForbidden, "verify your token has read_api scope")
	}
	templates := make([]TemplateListItem, 0, len(items))
	for _, t := range items {
		templates = append(templates, TemplateListItem{Key: t.Key, Name: t.Name})
	}
	return ListOutput{
		Templates:  templates,
		Pagination: toolutil.PaginationFromResponse(resp),
	}, nil
}

// ---------------------------------------------------------------------------
// Get
// ---------------------------------------------------------------------------.

// GetInput is the input for getting a CI YAML template.
type GetInput struct {
	Key string `json:"key" jsonschema:"Template key (e.g. Go, Python),required"`
}

// GetOutput is the output for getting a CI YAML template.
type GetOutput struct {
	toolutil.HintableOutput
	Name    string `json:"name"`
	Content string `json:"content"`
}

// Get gets a single CI YAML template by key.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (GetOutput, error) {
	if input.Key == "" {
		return GetOutput{}, errors.New("get_ci_yml_template: key is required. Use list action to see available template keys")
	}
	t, _, err := client.GL().CIYMLTemplate.GetTemplate(input.Key, gl.WithContext(ctx))
	if err != nil {
		return GetOutput{}, toolutil.WrapErrWithStatusHint("get_ci_yml_template", err, http.StatusNotFound, "verify name with template.ci_yml_list")
	}
	return GetOutput{Name: t.Name, Content: t.Content}, nil
}

// ---------------------------------------------------------------------------
// Formatters
// ---------------------------------------------------------------------------.
