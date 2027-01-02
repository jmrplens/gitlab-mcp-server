// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epics

import (
	"context"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of an epic's related (linked) epics, which
// ee/lib/api/related_epic_links.rb mounts. They are not the parent-child
// hierarchy group.epic_get_links reads, and client-go models none of them,
// so every request is built here.
const (
	relatedEpicsPathFormat     = "groups/%s/epics/%d/related_epics"
	relatedEpicPathFormat      = "groups/%s/epics/%d/related_epics/%d"
	relatedEpicLinksPathFormat = "groups/%s/related_epic_links"
)

// The hints a refused related epic request carries.
const (
	relatedEpicsNotFoundHint = "verify full_path and epic_iid with group.epic_list; related epics need GitLab Premium or Ultimate, and GitLab answers 404 for an epic the caller cannot read"
	relatedEpicCreateHint    = "linking needs at least the Guest role in both groups; verify target_group_id and target_epic_iid with group.epic_list, and GitLab answers 409 or 422 for a link that already exists or would link an epic to itself"
	relatedEpicDeleteHint    = "verify related_epic_link_id with group.epic_related_list (each epic's related_epic_link_id); removing a link needs at least the Guest role in both groups"
	relatedEpicLinksHint     = "verify full_path with group.get; related epics need GitLab Premium or Ultimate"
)

// RelatedListInput names the epic whose related epics are listed.
type RelatedListInput struct {
	FullPath toolutil.StringOrInt `json:"full_path" jsonschema:"Full path or numeric ID of the group the epic belongs to,required"`
	IID      int64                `json:"epic_iid" jsonschema:"Epic IID within the group,required"`
}

// RelatedCreateInput names the two epics to relate and how.
type RelatedCreateInput struct {
	FullPath      toolutil.StringOrInt `json:"full_path" jsonschema:"Full path or numeric ID of the group the source epic belongs to,required"`
	IID           int64                `json:"epic_iid" jsonschema:"IID of the source epic within its group,required"`
	TargetGroupID toolutil.StringOrInt `json:"target_group_id" jsonschema:"Full path or numeric ID of the group the target epic belongs to,required"`
	TargetEpicIID int64                `json:"target_epic_iid" jsonschema:"IID of the target epic within its group,required"`
	LinkType      string               `json:"link_type,omitempty" jsonschema:"Kind of relation: relates_to (GitLab's default), blocks (the source epic blocks the target) or is_blocked_by"`
}

// RelatedDeleteInput names the related epic link to remove.
type RelatedDeleteInput struct {
	FullPath          toolutil.StringOrInt `json:"full_path" jsonschema:"Full path or numeric ID of the group the epic belongs to,required"`
	IID               int64                `json:"epic_iid" jsonschema:"Epic IID within the group,required"`
	RelatedEpicLinkID int64                `json:"related_epic_link_id" jsonschema:"ID of the link, the related_epic_link_id group.epic_related_list answers for each related epic,required"`
}

// RelatedLinkListInput filters the related epic links of a group.
type RelatedLinkListInput struct {
	FullPath      toolutil.StringOrInt `json:"full_path" jsonschema:"Full path or numeric ID of the group whose related epic links are listed (its subgroups' links included),required"`
	CreatedAfter  string               `json:"created_after,omitempty" jsonschema:"Only links created after this time (ISO 8601)"`
	CreatedBefore string               `json:"created_before,omitempty" jsonschema:"Only links created before this time (ISO 8601)"`
	UpdatedAfter  string               `json:"updated_after,omitempty" jsonschema:"Only links updated after this time (ISO 8601)"`
	UpdatedBefore string               `json:"updated_before,omitempty" jsonschema:"Only links updated before this time (ISO 8601)"`
	toolutil.PaginationInput
}

// RelatedEpicOutput is one epic related to another, as GitLab's
// API::Entities::RelatedEpic exposes it: the epic whole, and the link that
// relates it.
type RelatedEpicOutput struct {
	LinksItem
	RelatedEpicLinkID int64  `json:"related_epic_link_id"`
	LinkType          string `json:"link_type"`
	LinkCreatedAt     string `json:"link_created_at,omitempty"`
	LinkUpdatedAt     string `json:"link_updated_at,omitempty"`
}

// RelatedListOutput is every epic related to one epic. GitLab answers them in
// one array and pages none of them, so the output carries no pagination.
type RelatedListOutput struct {
	toolutil.HintableOutput
	FullPath string              `json:"full_path"`
	EpicIID  int64               `json:"epic_iid"`
	Epics    []RelatedEpicOutput `json:"related_epics"`
}

// RelatedEpicLinkItem is one link between two epics, as GitLab's
// API::Entities::RelatedEpicLink exposes it.
type RelatedEpicLinkItem struct {
	ID         int64      `json:"id"`
	SourceEpic *LinksItem `json:"source_epic,omitempty"`
	TargetEpic *LinksItem `json:"target_epic,omitempty"`
	LinkType   string     `json:"link_type"`
	CreatedAt  string     `json:"created_at,omitempty"`
	UpdatedAt  string     `json:"updated_at,omitempty"`
}

// RelatedEpicLinkOutput is the link a create made or a delete removed.
type RelatedEpicLinkOutput struct {
	toolutil.HintableOutput
	RelatedEpicLinkItem
}

// RelatedLinkListOutput is a page of a group's related epic links.
type RelatedLinkListOutput struct {
	toolutil.HintableOutput
	Links      []RelatedEpicLinkItem     `json:"related_epic_links"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// relatedEpicAPI decodes the RelatedEpic entity: the epic whole, as
// [epicAPI] reads it, and the four keys of the link.
type relatedEpicAPI struct {
	epicAPI
	RelatedEpicLinkID int64      `json:"related_epic_link_id"`
	LinkType          string     `json:"link_type"`
	LinkCreatedAt     *time.Time `json:"link_created_at"`
	LinkUpdatedAt     *time.Time `json:"link_updated_at"`
}

// relatedEpicLinkAPI decodes the RelatedEpicLink entity.
type relatedEpicLinkAPI struct {
	ID         int64      `json:"id"`
	SourceEpic *epicAPI   `json:"source_epic"`
	TargetEpic *epicAPI   `json:"target_epic"`
	LinkType   string     `json:"link_type"`
	CreatedAt  *time.Time `json:"created_at"`
	UpdatedAt  *time.Time `json:"updated_at"`
}

// relatedEpicCreateBody is the POST body of a related epic link.
type relatedEpicCreateBody struct {
	TargetGroupID string `json:"target_group_id"`
	TargetEpicIID int64  `json:"target_epic_iid"`
	LinkType      string `json:"link_type,omitempty"`
}

// relatedEpicLinksQuery is the query of a group's related epic links: the
// four time bounds beside the page.
type relatedEpicLinksQuery struct {
	gl.ListOptions
	CreatedAfter  *time.Time `url:"created_after,omitempty"`
	CreatedBefore *time.Time `url:"created_before,omitempty"`
	UpdatedAfter  *time.Time `url:"updated_after,omitempty"`
	UpdatedBefore *time.Time `url:"updated_before,omitempty"`
}

// requireRelatedEpic checks the group and epic a related epic action names.
func requireRelatedEpic(ctx context.Context, op string, fullPath toolutil.StringOrInt, iid int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if fullPath == "" {
		return toolutil.ErrRequiredString(op, "full_path")
	}
	if iid <= 0 {
		return toolutil.ErrRequiredInt64(op, "epic_iid")
	}
	return nil
}

// linksItemPtr maps an epic end of a link, and nothing for one GitLab did
// not send.
func linksItemPtr(e *epicAPI) *LinksItem {
	if e == nil {
		return nil
	}
	item := toLinkItem(e)
	return &item
}

// relatedEpicLinkItem maps the decoded link onto the output.
func relatedEpicLinkItem(link *relatedEpicLinkAPI) RelatedEpicLinkItem {
	return RelatedEpicLinkItem{
		ID:         link.ID,
		SourceEpic: linksItemPtr(link.SourceEpic),
		TargetEpic: linksItemPtr(link.TargetEpic),
		LinkType:   link.LinkType,
		CreatedAt:  toolutil.FormatTimePtr(link.CreatedAt),
		UpdatedAt:  toolutil.FormatTimePtr(link.UpdatedAt),
	}
}

// doRelatedEpicLink sends a request answered with one related epic link.
func doRelatedEpicLink(ctx context.Context, client *gitlabclient.Client, method, path string, body any) (RelatedEpicLinkOutput, error) {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return RelatedEpicLinkOutput{}, err
	}
	link := new(relatedEpicLinkAPI)
	if _, err = client.GL().Do(req, link); err != nil {
		return RelatedEpicLinkOutput{}, err
	}
	return RelatedEpicLinkOutput{RelatedEpicLinkItem: relatedEpicLinkItem(link)}, nil
}

// ListRelated lists the epics related to an epic, through GET
// /groups/:id/epics/:epic_iid/related_epics. GitLab leaves out an epic the
// caller cannot read.
func ListRelated(ctx context.Context, client *gitlabclient.Client, input RelatedListInput) (RelatedListOutput, error) {
	const op = "epic_related_list"
	if err := requireRelatedEpic(ctx, op, input.FullPath, input.IID); err != nil {
		return RelatedListOutput{}, err
	}
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(relatedEpicsPathFormat, gl.PathEscape(string(input.FullPath)), input.IID), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return RelatedListOutput{}, toolutil.WrapErr(op, err)
	}
	var related []*relatedEpicAPI
	if _, err = client.GL().Do(req, &related); err != nil {
		return RelatedListOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, relatedEpicsNotFoundHint)
	}
	out := RelatedListOutput{FullPath: string(input.FullPath), EpicIID: input.IID, Epics: make([]RelatedEpicOutput, 0, len(related))}
	for _, epic := range related {
		if epic == nil {
			continue
		}
		out.Epics = append(out.Epics, RelatedEpicOutput{
			LinksItem:         toLinkItem(&epic.epicAPI),
			RelatedEpicLinkID: epic.RelatedEpicLinkID,
			LinkType:          epic.LinkType,
			LinkCreatedAt:     toolutil.FormatTimePtr(epic.LinkCreatedAt),
			LinkUpdatedAt:     toolutil.FormatTimePtr(epic.LinkUpdatedAt),
		})
	}
	return out, nil
}

// CreateRelated relates two epics, through POST
// /groups/:id/epics/:epic_iid/related_epics. GitLab answers the link with
// both of its epics.
func CreateRelated(ctx context.Context, client *gitlabclient.Client, input RelatedCreateInput) (RelatedEpicLinkOutput, error) {
	const op = "epic_related_create"
	if err := requireRelatedEpic(ctx, op, input.FullPath, input.IID); err != nil {
		return RelatedEpicLinkOutput{}, err
	}
	if input.TargetGroupID == "" {
		return RelatedEpicLinkOutput{}, toolutil.ErrRequiredString(op, "target_group_id")
	}
	if input.TargetEpicIID <= 0 {
		return RelatedEpicLinkOutput{}, toolutil.ErrRequiredInt64(op, "target_epic_iid")
	}
	body := &relatedEpicCreateBody{TargetGroupID: string(input.TargetGroupID), TargetEpicIID: input.TargetEpicIID, LinkType: input.LinkType}
	out, err := doRelatedEpicLink(ctx, client, http.MethodPost, fmt.Sprintf(relatedEpicsPathFormat, gl.PathEscape(string(input.FullPath)), input.IID), body)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) ||
			toolutil.IsHTTPStatus(err, http.StatusConflict) || toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
			return RelatedEpicLinkOutput{}, toolutil.WrapErrWithHint(op, err, relatedEpicCreateHint)
		}
		return RelatedEpicLinkOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	return out, nil
}

// DeleteRelated removes the link between two epics, through DELETE
// /groups/:id/epics/:epic_iid/related_epics/:related_epic_link_id. GitLab
// answers the link it removed, and both epics stay as they were.
func DeleteRelated(ctx context.Context, client *gitlabclient.Client, input RelatedDeleteInput) (RelatedEpicLinkOutput, error) {
	const op = "epic_related_delete"
	if err := requireRelatedEpic(ctx, op, input.FullPath, input.IID); err != nil {
		return RelatedEpicLinkOutput{}, err
	}
	if input.RelatedEpicLinkID <= 0 {
		return RelatedEpicLinkOutput{}, toolutil.ErrRequiredInt64(op, "related_epic_link_id")
	}
	out, err := doRelatedEpicLink(ctx, client, http.MethodDelete, fmt.Sprintf(relatedEpicPathFormat, gl.PathEscape(string(input.FullPath)), input.IID, input.RelatedEpicLinkID), nil)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return RelatedEpicLinkOutput{}, toolutil.WrapErrWithHint(op, err, relatedEpicDeleteHint)
		}
		return RelatedEpicLinkOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	return out, nil
}

// ListRelatedLinks lists a page of the related epic links of a group and its
// subgroups, through GET /groups/:id/related_epic_links. GitLab leaves out a
// link whose two epics the caller cannot both read.
func ListRelatedLinks(ctx context.Context, client *gitlabclient.Client, input RelatedLinkListInput) (RelatedLinkListOutput, error) {
	const op = "epic_related_link_list"
	if err := ctx.Err(); err != nil {
		return RelatedLinkListOutput{}, err
	}
	if input.FullPath == "" {
		return RelatedLinkListOutput{}, toolutil.ErrRequiredString(op, "full_path")
	}
	query := &relatedEpicLinksQuery{}
	toolutil.ApplyListOptions(&query.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: input.CreatedAfter, Dest: &query.CreatedAfter},
		toolutil.TimeInput{Field: "created_before", Value: input.CreatedBefore, Dest: &query.CreatedBefore},
		toolutil.TimeInput{Field: "updated_after", Value: input.UpdatedAfter, Dest: &query.UpdatedAfter},
		toolutil.TimeInput{Field: "updated_before", Value: input.UpdatedBefore, Dest: &query.UpdatedBefore},
	); err != nil {
		return RelatedLinkListOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(relatedEpicLinksPathFormat, gl.PathEscape(string(input.FullPath))), query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return RelatedLinkListOutput{}, toolutil.WrapErr(op, err)
	}
	var links []*relatedEpicLinkAPI
	resp, err := client.GL().Do(req, &links)
	if err != nil {
		return RelatedLinkListOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, relatedEpicLinksHint)
	}
	out := RelatedLinkListOutput{Links: make([]RelatedEpicLinkItem, 0, len(links)), Pagination: toolutil.PaginationFromResponse(resp)}
	for _, link := range links {
		if link != nil {
			out.Links = append(out.Links, relatedEpicLinkItem(link))
		}
	}
	return out, nil
}
