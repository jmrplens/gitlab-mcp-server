// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// offline_transfers.go drives GitLab's offline transfer (lib/api/offline_transfers.rb),
// the migration of groups and projects to an instance that cannot reach the
// source: an export writes them to an object storage bucket, and an import on
// the destination reads them back. GitLab serves both while the feature flags
// offline_transfer_exports and offline_transfer_imports are on and the
// matching application settings allow it, and answers 404 otherwise.
//
// client-go models none of these routes, so every request is built here
// through NewRequest. The bucket's credentials are sent in the body and never
// published: GitLab's answer carries none, and neither does an output here.

package bulkimports

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the offline transfer.
const (
	offlineExportsPath = "offline_exports"
	offlineExportPath  = "offline_exports/%d"
	offlineImportsPath = "offline_imports"
)

// The operations the offline transfer actions wrap their errors with.
const (
	opOfflineExportList   = "offline_export_list"
	opOfflineExportGet    = "offline_export_get"
	opOfflineExportCreate = "offline_export_create"
	opOfflineImportCreate = "offline_import_create"
)

// The hints of a refused offline transfer request. GitLab answers 404 while
// the feature flag or the application setting is off, and for an export it
// does not find, 400 or 422 for parameters or a bucket it cannot use, and 429
// past its rate limit.
const (
	hintOfflineNotFound    = "GitLab serves offline transfer only while the offline_transfer_exports or offline_transfer_imports feature flag is on and the matching application setting is enabled. An export ID it does not find answers the same, so read the IDs with admin.offline_export_list"
	hintOfflineRefused     = "GitLab refused the transfer, and the message says why. It reaches the bucket with the credentials given, so check them, the region and the bucket's name"
	hintOfflineRateLimited = "GitLab limits how many offline transfers a user starts in a period. Wait before starting another"
)

// errOneStorage is the refusal of a call that names no object storage
// configuration, or more than one.
var errOneStorage = errors.New("pass exactly one of aws_s3_configuration, s3_compatible_configuration, gcs_configuration, gcs_hmac_configuration or gcs_adc_configuration")

// errOneImportScope is the refusal of an import that names neither entities
// nor import_all, or both.
var errOneImportScope = errors.New("pass exactly one of entities or import_all")

// AWSS3Configuration reaches an AWS S3 bucket.
type AWSS3Configuration struct {
	AccessKeyID     string `json:"aws_access_key_id"     jsonschema:"AWS access key ID,required"`
	SecretAccessKey string `json:"aws_secret_access_key" jsonschema:"AWS secret access key. Sent to GitLab and never shown back,required" secret:"true"`
	Region          string `json:"region"                jsonschema:"AWS region of the bucket,required"`
	PathStyle       *bool  `json:"path_style,omitempty"  jsonschema:"Use path-style URLs instead of virtual-hosted-style ones. GitLab defaults to false"`
}

// S3CompatibleConfiguration reaches a bucket of MinIO or another
// S3-compatible store.
type S3CompatibleConfiguration struct {
	AccessKeyID     string `json:"aws_access_key_id"     jsonschema:"Access key ID,required"`
	SecretAccessKey string `json:"aws_secret_access_key" jsonschema:"Secret access key. Sent to GitLab and never shown back,required" secret:"true"`
	Region          string `json:"region"                jsonschema:"Region of the bucket,required"`
	Endpoint        string `json:"endpoint"              jsonschema:"Endpoint URL of the object storage,required"`
	PathStyle       *bool  `json:"path_style,omitempty"  jsonschema:"Use path-style URLs instead of virtual-hosted-style ones. GitLab defaults to true"`
}

// GCSConfiguration reaches a Google Cloud Storage bucket with a service
// account key.
type GCSConfiguration struct {
	GoogleProject       string `json:"google_project"          jsonschema:"Google Cloud project ID,required"`
	GoogleJSONKeyString string `json:"google_json_key_string" jsonschema:"Contents of the service account JSON key. Sent to GitLab and never shown back,required" secret:"true"`
}

// GCSHMACConfiguration reaches a Google Cloud Storage bucket with
// S3-interoperability HMAC keys.
type GCSHMACConfiguration struct {
	AccessKeyID     string `json:"google_storage_access_key_id"     jsonschema:"HMAC access key ID,required"`
	SecretAccessKey string `json:"google_storage_secret_access_key" jsonschema:"HMAC secret. Sent to GitLab and never shown back,required" secret:"true"`
	Region          string `json:"region"                           jsonschema:"Region of the bucket,required"`
	PathStyle       *bool  `json:"path_style,omitempty"             jsonschema:"Use path-style URLs instead of virtual-hosted-style ones. GitLab defaults to true"`
}

// GCSADCConfiguration reaches a Google Cloud Storage bucket with the
// instance's Application Default Credentials, which only an administrator
// may use, on a bucket whose name starts with gitlab-offline-transfer-.
type GCSADCConfiguration struct {
	GoogleProject string `json:"google_project" jsonschema:"Google Cloud project ID,required"`
}

// ObjectStorageInput is the bucket an offline transfer reads or writes and
// the one configuration GitLab reaches it with.
type ObjectStorageInput struct {
	Bucket       string                     `json:"bucket"                                jsonschema:"Name of the object storage bucket,required"`
	AWSS3        *AWSS3Configuration        `json:"aws_s3_configuration,omitempty"        jsonschema:"AWS S3 credentials. Pass exactly one of the five configurations"`
	S3Compatible *S3CompatibleConfiguration `json:"s3_compatible_configuration,omitempty" jsonschema:"MinIO or other S3-compatible credentials. Pass exactly one of the five configurations"`
	GCS          *GCSConfiguration          `json:"gcs_configuration,omitempty"           jsonschema:"Google Cloud Storage service account credentials. Pass exactly one of the five configurations"`
	GCSHMAC      *GCSHMACConfiguration      `json:"gcs_hmac_configuration,omitempty"      jsonschema:"Google Cloud Storage HMAC credentials. Pass exactly one of the five configurations"`
	GCSADC       *GCSADCConfiguration       `json:"gcs_adc_configuration,omitempty"       jsonschema:"Google Cloud Storage with the instance's Application Default Credentials, administrators only. Pass exactly one of the five configurations"`
}

// configurations counts the object storage configurations the call names.
func (s ObjectStorageInput) configurations() int {
	n := 0
	for _, set := range []bool{s.AWSS3 != nil, s.S3Compatible != nil, s.GCS != nil, s.GCSHMAC != nil, s.GCSADC != nil} {
		if set {
			n++
		}
	}
	return n
}

// OfflineExportEntity is one group or project an export writes.
type OfflineExportEntity struct {
	FullPath string `json:"full_path" jsonschema:"Full path of the group or project to export, such as my-group/my-project, not its URL,required"`
}

// OfflineExportCreateInput starts an export.
type OfflineExportCreateInput struct {
	ObjectStorageInput
	Entities []OfflineExportEntity `json:"entities" jsonschema:"The groups and projects to export,required"`
}

// OfflineImportEntity is one group or project an import reads.
type OfflineImportEntity struct {
	SourceType           string `json:"source_type"                jsonschema:"Type of the entity: group_entity or project_entity,required"`
	SourceFullPath       string `json:"source_full_path"           jsonschema:"Full path of the entity on the source instance,required"`
	DestinationNamespace string `json:"destination_namespace"      jsonschema:"Full path of the namespace to import into,required"`
	DestinationSlug      string `json:"destination_slug,omitempty" jsonschema:"Slug of the imported entity in its new namespace"`
}

// OfflineImportAll imports every top-level group of an export. GitLab reads
// an empty destination_namespace as the instance root, so the handler refuses
// one left out or empty rather than send it: a field the caller forgot would
// otherwise recreate the whole export at the root.
type OfflineImportAll struct {
	DestinationNamespace string `json:"destination_namespace" jsonschema:"Full path of the existing namespace the source structure is recreated under, such as my-group. Required and not empty,required"`
}

// OfflineImportCreateInput starts an import of an export another instance
// wrote.
type OfflineImportCreateInput struct {
	ObjectStorageInput
	ExportPrefix string                `json:"export_prefix"        jsonschema:"Prefix of the export within the bucket, as the source's export reported it,required"`
	Entities     []OfflineImportEntity `json:"entities,omitempty"   jsonschema:"The groups and projects to import. Pass this or import_all"`
	ImportAll    *OfflineImportAll     `json:"import_all,omitempty" jsonschema:"Import every top-level group of the export. Pass this or entities"`
}

// OfflineExportListInput selects one page of the caller's exports.
type OfflineExportListInput struct {
	Status string `json:"status,omitempty" jsonschema:"Return only the exports in this status: created, started, finished or failed"`
	Sort   string `json:"sort,omitempty"   jsonschema:"Order of the exports by creation date: desc (the default) or asc"`
	toolutil.PaginationInput
}

// offlineExportQuery is the query of the export list.
type offlineExportQuery struct {
	gl.ListOptions
	Status string `url:"status,omitempty"`
}

// OfflineExportGetInput names one export.
type OfflineExportGetInput struct {
	ID int64 `json:"id" jsonschema:"ID of the offline transfer export, from admin.offline_export_list,required"`
}

// OfflineExport is one offline transfer export as
// API::Entities::Import::Offline::Export renders it.
type OfflineExport struct {
	toolutil.HintableOutput
	ID             int64  `json:"id"`
	Status         string `json:"status"`
	SourceHostname string `json:"source_hostname,omitempty"`
	Bucket         string `json:"bucket,omitempty"`
	ExportPrefix   string `json:"export_prefix,omitempty"`
	HasFailures    bool   `json:"has_failures"`
	CreatedAt      string `json:"created_at,omitempty"`
	UpdatedAt      string `json:"updated_at,omitempty"`
}

// OfflineExportListOutput is one page of the caller's exports.
type OfflineExportListOutput struct {
	toolutil.HintableOutput
	Exports    []OfflineExport           `json:"exports"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// OfflineExportList reads one page of the caller's offline transfer exports,
// through GET /offline_exports.
func OfflineExportList(ctx context.Context, client *gitlabclient.Client, input OfflineExportListInput) (OfflineExportListOutput, error) {
	if err := ctx.Err(); err != nil {
		return OfflineExportListOutput{}, err
	}
	query := offlineExportQuery{Status: input.Status}
	toolutil.ApplyListOptions(&query.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	query.Sort = input.Sort
	req, err := client.GL().NewRequest(http.MethodGet, offlineExportsPath, query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return OfflineExportListOutput{}, toolutil.WrapErr(opOfflineExportList, err)
	}
	var exports []OfflineExport
	resp, err := client.GL().Do(req, &exports)
	if err != nil {
		return OfflineExportListOutput{}, offlineRefusal(opOfflineExportList, err)
	}
	if exports == nil {
		exports = []OfflineExport{}
	}
	return OfflineExportListOutput{Exports: exports, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// OfflineExportGet reads one offline transfer export, through GET
// /offline_exports/:id.
func OfflineExportGet(ctx context.Context, client *gitlabclient.Client, input OfflineExportGetInput) (OfflineExport, error) {
	if err := ctx.Err(); err != nil {
		return OfflineExport{}, err
	}
	if input.ID <= 0 {
		return OfflineExport{}, toolutil.ErrRequiredInt64(opOfflineExportGet, "id")
	}
	var out OfflineExport
	err := sendOffline(ctx, client, opOfflineExportGet, http.MethodGet, fmt.Sprintf(offlineExportPath, input.ID), nil, &out)
	return out, err
}

// OfflineExportCreate starts an export of the groups and projects named to a
// bucket, through POST /offline_exports.
func OfflineExportCreate(ctx context.Context, client *gitlabclient.Client, input OfflineExportCreateInput) (OfflineExport, error) {
	if err := requireStorage(ctx, opOfflineExportCreate, input.ObjectStorageInput); err != nil {
		return OfflineExport{}, err
	}
	if len(input.Entities) == 0 {
		return OfflineExport{}, toolutil.ErrFieldRequired("entities")
	}
	for _, entity := range input.Entities {
		if strings.TrimSpace(entity.FullPath) == "" {
			return OfflineExport{}, toolutil.ErrFieldRequired("entities.full_path")
		}
	}
	var out OfflineExport
	err := sendOffline(ctx, client, opOfflineExportCreate, http.MethodPost, offlineExportsPath, input, &out)
	return out, err
}

// OfflineImportCreate starts an import of an export another instance wrote
// to a bucket, through POST /offline_imports, and publishes the bulk import
// GitLab runs it as, which admin.bulk_import_get follows.
func OfflineImportCreate(ctx context.Context, client *gitlabclient.Client, input OfflineImportCreateInput) (MigrationSummary, error) {
	if err := requireStorage(ctx, opOfflineImportCreate, input.ObjectStorageInput); err != nil {
		return MigrationSummary{}, err
	}
	if strings.TrimSpace(input.ExportPrefix) == "" {
		return MigrationSummary{}, toolutil.ErrRequiredString(opOfflineImportCreate, "export_prefix")
	}
	if (len(input.Entities) == 0) == (input.ImportAll == nil) {
		return MigrationSummary{}, fmt.Errorf("%s: %w", opOfflineImportCreate, errOneImportScope)
	}
	if input.ImportAll != nil && strings.TrimSpace(input.ImportAll.DestinationNamespace) == "" {
		return MigrationSummary{}, toolutil.ErrRequiredString(opOfflineImportCreate, "import_all.destination_namespace")
	}
	var imported gl.BulkImport
	if err := sendOffline(ctx, client, opOfflineImportCreate, http.MethodPost, offlineImportsPath, input, &imported); err != nil {
		return MigrationSummary{}, err
	}
	return toSummary(&imported), nil
}

// requireStorage refuses, before any request, a call that has ended, names
// no bucket, or names other than one object storage configuration.
func requireStorage(ctx context.Context, op string, storage ObjectStorageInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(storage.Bucket) == "" {
		return toolutil.ErrRequiredString(op, "bucket")
	}
	if storage.configurations() != 1 {
		return fmt.Errorf("%s: %w", op, errOneStorage)
	}
	return nil
}

// sendOffline sends one offline transfer request and decodes its answer into
// out.
func sendOffline(ctx context.Context, client *gitlabclient.Client, op, method, path string, body, out any) error {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, out); err != nil {
		return offlineRefusal(op, err)
	}
	return nil
}

// offlineRefusal wraps what GitLab refused an offline transfer request with,
// adding the way out its status names.
func offlineRefusal(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, hintOfflineNotFound)
	case toolutil.IsHTTPStatus(err, http.StatusTooManyRequests):
		return toolutil.WrapErrWithHint(op, err, hintOfflineRateLimited)
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest), toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity):
		return toolutil.WrapErrWithHint(op, err, hintOfflineRefused)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}
