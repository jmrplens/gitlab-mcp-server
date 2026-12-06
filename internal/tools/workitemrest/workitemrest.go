// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemrest

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The parameters the work item REST actions name their scope and their work
// item by. A project's actions take project_id, a namespace's namespace_id
// and a group's group_id, each the ID or the full path the route's :id reads.
const (
	ParamProjectID   = "project_id"
	ParamNamespaceID = "namespace_id"
	ParamGroupID     = "group_id"
	ParamWorkItemIID = "work_item_iid"
)

// MaxPerPage is the largest per_page a list of the API accepts: GitLab
// declares it with values 1..100 (lib/api/helpers/work_items/cursor_pagination.rb).
const MaxPerPage = 100

// FlagHint is the sentence every 404 hint of the API carries. GitLab answers
// 404, not 403, for every route while the work_item_rest_api flag is off for
// the caller (lib/api/helpers/work_items/authorization.rb), which is
// indistinguishable from a work item, a note or a discussion that does not
// exist or that the caller cannot read.
const FlagHint = "GitLab serves the work item REST API only while the work_item_rest_api feature flag is on for the caller, which it is not by default, and answers 404 while it is off as it does for a work item the caller cannot read"

// NotFoundHint joins what to verify with [FlagHint], the hint a 404 of any
// route of the API carries.
func NotFoundHint(verify string) string {
	return verify + "; " + FlagHint
}

// NotFoundOutput is what a read of the API answers in place of GitLab's 404:
// the object, named by the parameters the caller sent, as an informational
// result rather than an error, so an ordinary missing read is not logged as a
// failure of the server.
type NotFoundOutput struct {
	Resource   string
	Identifier string
}

// WrapNotFound turns the 404 of a read into a [NotFoundOutput] naming
// resource by the parameters given, in order, as the caller wrote them. The
// result carries [FlagHint], since the flag being off answers the same 404.
func WrapNotFound(route toolutil.ActionRoute, resource string, params ...string) toolutil.ActionRoute {
	return route.WrapNotFound(func(values map[string]any) any {
		parts := make([]string, 0, len(params))
		for _, name := range params {
			parts = append(parts, name+" "+toolutil.ParamText(values[name]))
		}
		return NotFoundOutput{Resource: resource, Identifier: strings.Join(parts, ", ")}
	})
}

// formatNotFound renders a [NotFoundOutput] as the not-found result, with the
// flag and the work item to verify.
func formatNotFound(out NotFoundOutput) *mcp.CallToolResult {
	return toolutil.NotFoundResult(out.Resource, out.Identifier,
		FlagHint,
		"Verify the work item with issue.work_item_get, and list what it holds before naming one by its ID",
	)
}

func init() {
	toolutil.RegisterMarkdownResult(formatNotFound)
}

// RequireTarget refuses, under op and before any request, a call whose
// context has already ended, that names no scope under scopeParam, or no
// positive work_item_iid.
func RequireTarget(ctx context.Context, op, scopeParam string, scope toolutil.StringOrInt, workItemIID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(scope.String()) == "" {
		return toolutil.ErrRequiredString(op, scopeParam)
	}
	if workItemIID <= 0 {
		return toolutil.ErrRequiredInt64(op, ParamWorkItemIID)
	}
	return nil
}

// RequireDiscussion refuses, under op, a discussion_id left empty.
func RequireDiscussion(op, discussionID string) error {
	if strings.TrimSpace(discussionID) == "" {
		return toolutil.ErrRequiredString(op, "discussion_id")
	}
	return nil
}

// RequireNote refuses, under op, a note_id that is not positive.
func RequireNote(op string, noteID int64) error {
	if noteID <= 0 {
		return toolutil.ErrRequiredInt64(op, "note_id")
	}
	return nil
}

// RequireThread refuses, under op and before any request, what
// [RequireTarget] refuses and an empty discussion_id.
func RequireThread(ctx context.Context, op, scopeParam string, scope toolutil.StringOrInt, workItemIID int64, discussionID string) error {
	if err := RequireTarget(ctx, op, scopeParam, scope, workItemIID); err != nil {
		return err
	}
	return RequireDiscussion(op, discussionID)
}

// RequireThreadNote refuses, under op and before any request, what
// [RequireThread] refuses and a note_id that is not positive.
func RequireThreadNote(ctx context.Context, op, scopeParam string, scope toolutil.StringOrInt, workItemIID int64, discussionID string, noteID int64) error {
	if err := RequireThread(ctx, op, scopeParam, scope, workItemIID, discussionID); err != nil {
		return err
	}
	return RequireNote(op, noteID)
}

// CursorPage is the page every list of the API takes: per_page and the
// page_token a previous page published. GitLab pages these lists by cursor
// alone, so there is no page number to offer.
type CursorPage struct {
	PerPage   int    `json:"per_page,omitempty"   jsonschema:"Items per page, from 1 to 100. Defaults to 20"`
	PageToken string `json:"page_token,omitempty" jsonschema:"Next page of the listing: the next_page_token of the previous response of this action, passed back unchanged. Leave it empty for the first page. GitLab pages this list by cursor only, so it has no page number"`
}

// Check refuses, under op, a per_page GitLab would refuse with 400.
func (p CursorPage) Check(op string) error {
	if p.PerPage < 0 || p.PerPage > MaxPerPage {
		return fmt.Errorf("%s: per_page must be between 1 and %d, got %d", op, MaxPerPage, p.PerPage)
	}
	return nil
}

// Cursor is the bare cursor of a page_token that is not a next link a
// previous response published, which [Continuation] applies whole instead;
// "" for the first page and for a next link.
//
// It decides what a link is by the test [toolutil.KeysetContinuation]
// applies, so a token is always either sent as the cursor or applied as the
// link: one that holds a '?' but does not parse as a link with a query
// ("abc?", a bad escape before the '?') goes to GitLab as the cursor it then
// refuses, rather than quietly asking for the first page.
func (p CursorPage) Cursor() string {
	var opts gl.ListOptions
	toolutil.ApplyListOptions(&opts, toolutil.PaginationInput{}, toolutil.KeysetPaginationInput{PageToken: p.PageToken})
	return opts.PageToken
}

// Continuation is the request option a list passes last: a next link a
// previous page published becomes the whole query of the request, so the
// cursor and every filter go back as GitLab wrote them. A per_page the call
// names is set over the link's, since the page size is the caller's to
// choose page by page and is no filter of the listing.
func (p CursorPage) Continuation() gl.RequestOptionFunc {
	link := toolutil.KeysetContinuation(toolutil.KeysetPaginationInput{PageToken: p.PageToken})
	if p.PerPage <= 0 {
		return link
	}
	return func(req *retryablehttp.Request) error {
		if err := link(req); err != nil {
			return err
		}
		query := req.URL.Query()
		query.Set("per_page", strconv.Itoa(p.PerPage))
		req.URL.RawQuery = query.Encode()
		return nil
	}
}
