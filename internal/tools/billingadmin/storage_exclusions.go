// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package billingadmin

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the storage limit exclusions, which GitLab serves on
// GitLab.com only.
const (
	exclusionsPath = "namespaces/storage/limit_exclusions"
	exclusionPath  = "namespaces/%s/storage/limit_exclusion"
)

// The operations the storage limit exclusion actions wrap their errors with.
const (
	opExclusionList   = "storage_limit_exclusion_list"
	opExclusionCreate = "storage_limit_exclusion_create"
	opExclusionDelete = "storage_limit_exclusion_delete"
)

// ExclusionListInput selects one page of the exclusions.
type ExclusionListInput struct {
	toolutil.PaginationInput
}

// ExclusionCreateInput excludes a namespace from the storage limit.
type ExclusionCreateInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id" jsonschema:"Namespace ID or full path, not URL-encoded, of a top-level namespace,required"`
	Reason      string               `json:"reason"       jsonschema:"Why the namespace is excluded,required"`
}

// exclusionBody is the body of an exclusion's creation.
type exclusionBody struct {
	Reason string `json:"reason"`
}

// ExclusionDeleteInput names the namespace whose exclusion is removed.
type ExclusionDeleteInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id" jsonschema:"Namespace ID or full path, not URL-encoded,required"`
}

// Exclusion is one storage limit exclusion as
// API::Entities::Namespaces::Storage::LimitExclusion renders it.
type Exclusion struct {
	toolutil.HintableOutput
	ID            int64  `json:"id"`
	NamespaceID   int64  `json:"namespace_id"`
	NamespaceName string `json:"namespace_name"`
	Reason        string `json:"reason"`
}

// ExclusionListOutput is one page of the exclusions.
type ExclusionListOutput struct {
	toolutil.HintableOutput
	Exclusions []Exclusion               `json:"exclusions"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ExclusionList reads one page of the namespaces excluded from the storage
// limit, through GET /namespaces/storage/limit_exclusions.
func ExclusionList(ctx context.Context, client *gitlabclient.Client, input ExclusionListInput) (ExclusionListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ExclusionListOutput{}, err
	}
	var query gl.ListOptions
	toolutil.ApplyListOptions(&query, input.PaginationInput, toolutil.KeysetPaginationInput{})
	req, err := client.GL().NewRequest(http.MethodGet, exclusionsPath, query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ExclusionListOutput{}, toolutil.WrapErr(opExclusionList, err)
	}
	var exclusions []Exclusion
	resp, err := client.GL().Do(req, &exclusions)
	if err != nil {
		return ExclusionListOutput{}, refusal(opExclusionList, err)
	}
	if exclusions == nil {
		exclusions = []Exclusion{}
	}
	return ExclusionListOutput{Exclusions: exclusions, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ExclusionCreate excludes a namespace from the storage limit, through POST
// /namespaces/:id/storage/limit_exclusion.
func ExclusionCreate(ctx context.Context, client *gitlabclient.Client, input ExclusionCreateInput) (Exclusion, error) {
	if err := requireNamespace(ctx, opExclusionCreate, input.NamespaceID); err != nil {
		return Exclusion{}, err
	}
	if err := requireStrings(opExclusionCreate, [2]string{"reason", input.Reason}); err != nil {
		return Exclusion{}, err
	}
	var out Exclusion
	path := fmt.Sprintf(exclusionPath, toolutil.EscapePathSegment(input.NamespaceID.String()))
	err := send(ctx, client, opExclusionCreate, http.MethodPost, path, exclusionBody{Reason: input.Reason}, &out)
	return out, err
}

// ExclusionDelete removes a namespace's storage limit exclusion, through
// DELETE /namespaces/:id/storage/limit_exclusion.
func ExclusionDelete(ctx context.Context, client *gitlabclient.Client, input ExclusionDeleteInput) error {
	if err := requireNamespace(ctx, opExclusionDelete, input.NamespaceID); err != nil {
		return err
	}
	path := fmt.Sprintf(exclusionPath, toolutil.EscapePathSegment(input.NamespaceID.String()))
	return send(ctx, client, opExclusionDelete, http.MethodDelete, path, nil, nil)
}
