// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package datamanagement

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the data management API, with the escaped model name, and
// the record's identifier where one is named, in their segments.
const (
	modelPath          = "admin/data_management/%s"
	recordPath         = "admin/data_management/%s/%s"
	recordChecksumPath = "admin/data_management/%s/%d/checksum"
	modelChecksumPath  = "admin/data_management/%s/checksum"
)

// The operations the data management actions wrap their errors with.
const (
	opList           = "gitlab_admin_data_management_list"
	opGet            = "gitlab_admin_data_management_get"
	opRecordChecksum = "gitlab_admin_data_management_checksum"
	opModelChecksum  = "gitlab_admin_data_management_checksum_all"
)

// The parameters that name a model and one of its records.
const (
	paramModelName        = "model_name"
	paramRecordIdentifier = "record_identifier"
)

// The hints of a refused data management request. GitLab answers 400 for a
// model name it does not map, which must be plural, for a model Geo does not
// verify when checksums are asked about, and on any site but a Geo primary
// for a checksum recalculation; 404 for a record it does not find. A route
// that names no record answers 404 only when nothing mounts it: the CE
// codebase, or a release that predates the API.
const (
	hintBadRequest = "model_name is the plural GitLab maps to a data model, such as projects, lfs_objects, uploads or job_artifacts; a checksum filter or recalculation needs a model Geo verifies, and a recalculation runs only on a Geo primary site"
	hintNotFound   = "GitLab has no record with that identifier; read the identifiers with admin.data_management_list"
	hintNotMounted = "the instance does not serve the data management API: only the EE codebase mounts it, and only from the release that added it"
	hintPremium    = "the data management API is a GitLab Premium experiment for administrators"
)

// ListInput selects the records of a model, by offset or by keyset.
type ListInput struct {
	ModelName     string   `json:"model_name"               jsonschema:"Plural name of the data model, such as projects, lfs_objects, uploads or job_artifacts,required"`
	Identifiers   []string `json:"identifiers,omitempty"    jsonschema:"Return only the records with these identifiers: integers, or the base64 strings GitLab answers for a composite key"`
	ChecksumState string   `json:"checksum_state,omitempty" jsonschema:"Return only the records in this checksum state: pending, started, succeeded, failed or disabled. Needs a model Geo verifies"`
	Sort          string   `json:"sort,omitempty"           jsonschema:"Order of the records by their identifier with pagination keyset: asc (the default) or desc. GitLab reads it only on a keyset listing, and answers pages by offset in ascending order whatever it says"`
	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// listQuery is the query of the list.
type listQuery struct {
	gl.ListOptions
	Identifiers   []string `url:"identifiers[],omitempty"`
	ChecksumState string   `url:"checksum_state,omitempty"`
}

// GetInput names one record of a model.
type GetInput struct {
	ModelName        string               `json:"model_name"        jsonschema:"Plural name of the data model, such as projects or uploads,required"`
	RecordIdentifier toolutil.StringOrInt `json:"record_identifier" jsonschema:"The record's identifier as admin.data_management_list returns it: an integer, or a base64 string for a composite key,required"`
}

// RecordChecksumInput names the record whose checksum is recalculated.
type RecordChecksumInput struct {
	ModelName        string `json:"model_name"        jsonschema:"Plural name of the data model, such as projects or uploads,required"`
	RecordIdentifier int64  `json:"record_identifier" jsonschema:"The record's integer identifier, as admin.data_management_list returns it,required"`
}

// ModelChecksumInput selects the records of a model whose checksums are
// recalculated: every one, or those the filters name.
type ModelChecksumInput struct {
	ModelName     string   `json:"model_name"               jsonschema:"Plural name of the data model, such as projects or uploads,required"`
	Identifiers   []string `json:"identifiers,omitempty"    jsonschema:"Recalculate only the records with these identifiers: integers, or base64 strings for a composite key"`
	ChecksumState string   `json:"checksum_state,omitempty" jsonschema:"Recalculate only the records in this checksum state: started, succeeded, failed or disabled"`
}

// modelChecksumBody is the body of the recalculation of a model's checksums.
type modelChecksumBody struct {
	Identifiers   []string `json:"identifiers,omitempty"`
	ChecksumState string   `json:"checksum_state,omitempty"`
}

// ChecksumInformation is a record's Geo verification state, which GitLab
// answers only while Geo is on and verifies the model.
type ChecksumInformation struct {
	Checksum           string `json:"checksum,omitempty"`
	LastChecksum       string `json:"last_checksum,omitempty"`
	ChecksumState      string `json:"checksum_state,omitempty"`
	ChecksumRetryCount int64  `json:"checksum_retry_count,omitempty"`
	ChecksumRetryAt    string `json:"checksum_retry_at,omitempty"`
	ChecksumFailure    string `json:"checksum_failure,omitempty"`
}

// Record is one record of a data model as API::Entities::Admin::Model
// renders it. The identifier is published as a string: an integer for a
// single-column key, base64 for a composite one. Links are sent on the routes
// that answer one record, from GitLab 19.7.
type Record struct {
	toolutil.HintableOutput
	RecordIdentifier    toolutil.StringOrInt `json:"record_identifier"`
	ModelClass          string               `json:"model_class"`
	CreatedAt           string               `json:"created_at,omitempty"`
	FileSize            *int64               `json:"file_size,omitempty"`
	ChecksumInformation *ChecksumInformation `json:"checksum_information,omitempty"`
	Links               []RecordLink         `json:"links,omitempty"`
}

// RecordLink is one page about a record, as API::Entities::Admin::ModelLink
// renders it: the page of the resource that owns it (view_model), the
// documentation of its feature (model_docs) or, with Geo on, the Geo
// troubleshooting page (troubleshooting).
type RecordLink struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Link string `json:"link"`
}

// ListOutput is one page of a model's records.
type ListOutput struct {
	toolutil.HintableOutput
	Records    []Record                  `json:"records"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ChecksumOutput is GitLab's answer to the recalculation of a model's
// checksums, which it queues as a background job.
type ChecksumOutput struct {
	toolutil.HintableOutput
	Status  string `json:"status"`
	Message string `json:"message"`
}

// List reads one page of a model's records, through GET
// /admin/data_management/:model_name, by offset or, with pagination keyset,
// by keyset on the model's primary key. GitLab orders by sort only on the
// keyset branch; the offset branch orders by the primary key ascending.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := requireModel(ctx, opList, input.ModelName); err != nil {
		return ListOutput{}, err
	}
	query := listQuery{Identifiers: input.Identifiers, ChecksumState: input.ChecksumState}
	toolutil.ApplyListOptions(&query.ListOptions, input.PaginationInput, input.KeysetPaginationInput)
	query.Sort = input.Sort
	path := fmt.Sprintf(modelPath, url.PathEscape(input.ModelName))
	req, err := client.GL().NewRequest(http.MethodGet, path, query, []gl.RequestOptionFunc{gl.WithContext(ctx), toolutil.KeysetContinuation(input.KeysetPaginationInput)})
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(opList, err)
	}
	var records []Record
	resp, err := client.GL().Do(req, &records)
	if err != nil {
		return ListOutput{}, refusal(opList, err, hintNotMounted)
	}
	if records == nil {
		records = []Record{}
	}
	return ListOutput{Records: records, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// Get reads one record of a model, through GET
// /admin/data_management/:model_name/:record_identifier.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Record, error) {
	if err := requireModel(ctx, opGet, input.ModelName); err != nil {
		return Record{}, err
	}
	if strings.TrimSpace(input.RecordIdentifier.String()) == "" {
		return Record{}, toolutil.ErrRequiredString(opGet, paramRecordIdentifier)
	}
	path := fmt.Sprintf(recordPath, url.PathEscape(input.ModelName), gl.PathEscape(input.RecordIdentifier.String()))
	return send[Record](ctx, client, opGet, http.MethodGet, path, nil, hintNotFound)
}

// RecordChecksum recalculates the checksum of one record, through PUT
// /admin/data_management/:model_name/:record_identifier/checksum, which
// GitLab serves only on a Geo primary site.
func RecordChecksum(ctx context.Context, client *gitlabclient.Client, input RecordChecksumInput) (Record, error) {
	if err := requireModel(ctx, opRecordChecksum, input.ModelName); err != nil {
		return Record{}, err
	}
	if input.RecordIdentifier <= 0 {
		return Record{}, toolutil.ErrRequiredInt64(opRecordChecksum, paramRecordIdentifier)
	}
	path := fmt.Sprintf(recordChecksumPath, url.PathEscape(input.ModelName), input.RecordIdentifier)
	return send[Record](ctx, client, opRecordChecksum, http.MethodPut, path, nil, hintNotFound)
}

// ModelChecksum queues the recalculation of the checksums of a model's
// records, every one or those the filters name, through PUT
// /admin/data_management/:model_name/checksum, which GitLab serves only on a
// Geo primary site.
func ModelChecksum(ctx context.Context, client *gitlabclient.Client, input ModelChecksumInput) (ChecksumOutput, error) {
	if err := requireModel(ctx, opModelChecksum, input.ModelName); err != nil {
		return ChecksumOutput{}, err
	}
	path := fmt.Sprintf(modelChecksumPath, url.PathEscape(input.ModelName))
	body := modelChecksumBody{Identifiers: input.Identifiers, ChecksumState: input.ChecksumState}
	return send[ChecksumOutput](ctx, client, opModelChecksum, http.MethodPut, path, body, hintNotMounted)
}

// requireModel refuses, before any request, a call that has ended or names
// no model.
func requireModel(ctx context.Context, op, modelName string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(modelName) == "" {
		return toolutil.ErrRequiredString(op, paramModelName)
	}
	return nil
}

// send sends one data management request and returns its answer decoded as
// T. notFoundHint is what a 404 of this route means.
func send[T any](ctx context.Context, client *gitlabclient.Client, op, method, path string, body any, notFoundHint string) (T, error) {
	var out T
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return out, toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, &out); err != nil {
		return out, refusal(op, err, notFoundHint)
	}
	return out, nil
}

// refusal wraps what GitLab refused a request with, adding the way out its
// status names. A 404 means a missing record only on a route that names one,
// so the caller passes the hint its route's 404 calls for. The Premium hint,
// which names a license and administrators, follows a refusal of the caller's
// permission, never a blocked account's.
func refusal(op string, err error, notFoundHint string) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(op, err, hintBadRequest)
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, notFoundHint)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintPremium)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}
