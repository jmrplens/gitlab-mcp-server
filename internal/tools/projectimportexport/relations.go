// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projectimportexport

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a project's relations export and import, which client-go
// does not model, so every request is built here with the project's escaped
// ID or path in its segment (lib/api/project_export.rb and
// lib/api/project_import.rb).
const (
	relationsExportPath         = "projects/%s/export_relations"
	relationsExportStatusPath   = "projects/%s/export_relations/status"
	relationsExportDownloadPath = "projects/%s/export_relations/download"
	relationImportPath          = "projects/import-relation"
	relationImportsPath         = "projects/%s/relation-imports"
)

// The hints a refused relations request carries.
const (
	hintRelationsExport   = "a relations export needs the Owner role on the project and the instance's bulk_import setting (Admin > Settings > General > Import and export) on; read its progress with project.relations_export_status"
	hintRelationsStatus   = "GitLab answers 404 for a relation that was never exported by the caller; schedule the export with project.relations_export_schedule first"
	hintRelationsDownload = "the relation's export must be finished, which project.relations_export_status reports; a batched export is downloaded one batch_number at a time with batched=true"
	hintRelationImport    = "the archive must be a project export (.tar.gz from project.export_download), the relation one of issues, merge_requests, milestones or ci_pipelines, the project at path must exist, and the caller needs the Maintainer role on it"
	hintRelationsTooLarge = "the archive is too large to return in one MCP response; download it from GitLab directly (GET /projects/:id/export_relations/download)"
)

// hintRelationImportStatus is what a refused relation import read carries.
// GitLab answers a caller without admin_project with forbidden!('Project')
// (lib/api/project_import.rb), a 403, and an unknown project with a 404.
const hintRelationImportStatus = "verify project_id with project.get; reading relation imports needs the Maintainer role"

// fieldProjectID is the input every project-scoped action names its project
// with.
const fieldProjectID = "project_id"

// pathSegment is a value checked and escaped for its one segment of a route:
// what the caller gave, never literal route text. It is a type of its own so
// that R-GRANT's walk reads a path formatted from it as the route's literals
// with an identifier in its place.
type pathSegment struct{ escaped string }

// String returns the escaped text a route's format verb writes.
func (s pathSegment) String() string { return s.escaped }

// projectSegment escapes the project an action names for its one segment,
// refusing an empty value and one that would name another route.
func projectSegment(op string, id toolutil.StringOrInt) (pathSegment, error) {
	value := strings.TrimSpace(string(id))
	if value == "" {
		return pathSegment{}, toolutil.ErrRequiredString(op, fieldProjectID)
	}
	if err := toolutil.RejectTraversalArg(op, fieldProjectID, value); err != nil {
		return pathSegment{}, err
	}
	return pathSegment{gl.PathEscape(value)}, nil
}

// sendJSON sends a request built from path and body under the caller's
// context and decodes the answer into out, which may be nil.
func sendJSON(ctx context.Context, client *gitlabclient.Client, method, path string, body, out any) error {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return err
	}
	_, err = client.GL().Do(req, out)
	return err
}

// RelationsExportScheduleInput names the project whose relations are
// exported.
type RelationsExportScheduleInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	Batched   *bool                `json:"batched,omitempty" jsonschema:"Export each relation in batches, which a large project needs. Each batch is then downloaded on its own"`
}

// MessageOutput is the message GitLab answered an asynchronous request with.
type MessageOutput struct {
	toolutil.HintableOutput
	Message string `json:"message"`
}

// messageBody decodes GitLab's {"message": ...} answer.
type messageBody struct {
	Message string `json:"message"`
}

// RelationsExportSchedule schedules the export of every top-level relation
// of a project, through POST /projects/:id/export_relations, the export
// GitLab's direct transfer reads. GitLab answers 202 and exports in the
// background.
func RelationsExportSchedule(ctx context.Context, client *gitlabclient.Client, input RelationsExportScheduleInput) (MessageOutput, error) {
	const op = "project_relations_export_schedule"
	project, err := projectSegment(op, input.ProjectID)
	if err != nil {
		return MessageOutput{}, err
	}
	body := struct {
		Batched *bool `json:"batched,omitempty"`
	}{Batched: input.Batched}
	var answer messageBody
	if err = sendJSON(ctx, client, http.MethodPost, fmt.Sprintf(relationsExportPath, project), body, &answer); err != nil {
		if toolutil.IsPermissionRefusal(err) || toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return MessageOutput{}, toolutil.WrapErrWithHint(op, err, hintRelationsExport)
		}
		return MessageOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	if answer.Message == "" {
		answer.Message = "Relations export scheduled"
	}
	return MessageOutput{Message: answer.Message}, nil
}

// RelationsExportStatusInput names the project and, optionally, the one
// relation whose export status is read.
type RelationsExportStatusInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"         jsonschema:"Project ID or URL-encoded path,required"`
	Relation  string               `json:"relation,omitempty" jsonschema:"Name of one top-level relation, such as issues, labels or merge_requests. Every relation's status when omitted"`
}

// RelationBatchOutput is one batch of a batched relation export.
type RelationBatchOutput struct {
	Status       string `json:"status"`
	BatchNumber  int64  `json:"batch_number"`
	ObjectsCount int64  `json:"objects_count"`
	Error        string `json:"error,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

// RelationExportOutput is the export status of one relation, as GitLab's
// API::Entities::BulkImports::ExportStatus exposes it.
type RelationExportOutput struct {
	Relation          string                `json:"relation"`
	Status            string                `json:"status"`
	Error             string                `json:"error,omitempty"`
	UpdatedAt         string                `json:"updated_at,omitempty"`
	Batched           bool                  `json:"batched"`
	BatchesCount      int64                 `json:"batches_count"`
	TotalObjectsCount int64                 `json:"total_objects_count"`
	Batches           []RelationBatchOutput `json:"batches,omitempty"`
}

// RelationsExportStatusOutput is the export status of the relations asked
// about. GitLab answers them in one list it does not page.
type RelationsExportStatusOutput struct {
	toolutil.HintableOutput
	Relations []RelationExportOutput `json:"relations"`
}

// RelationsExportStatus reads the export status of a project's relations,
// through GET /projects/:id/export_relations/status, which answers one
// status for a relation named and a list of them otherwise.
func RelationsExportStatus(ctx context.Context, client *gitlabclient.Client, input RelationsExportStatusInput) (RelationsExportStatusOutput, error) {
	const op = "project_relations_export_status"
	project, err := projectSegment(op, input.ProjectID)
	if err != nil {
		return RelationsExportStatusOutput{}, err
	}
	query := struct {
		Relation string `url:"relation,omitempty"`
	}{Relation: input.Relation}
	var raw json.RawMessage
	if err = sendJSON(ctx, client, http.MethodGet, fmt.Sprintf(relationsExportStatusPath, project), query, &raw); err != nil {
		return RelationsExportStatusOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, hintRelationsStatus)
	}
	var wires []relationExportWire
	if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 && trimmed[0] == '{' {
		var one relationExportWire
		if err = json.Unmarshal(trimmed, &one); err != nil {
			return RelationsExportStatusOutput{}, toolutil.WrapErr(op, fmt.Errorf("decode the export status: %w", err))
		}
		wires = []relationExportWire{one}
	} else if err = json.Unmarshal(trimmed, &wires); err != nil {
		return RelationsExportStatusOutput{}, toolutil.WrapErr(op, fmt.Errorf("decode the export statuses: %w", err))
	}
	statuses := make([]RelationExportOutput, 0, len(wires))
	for _, wire := range wires {
		status, convErr := wire.output()
		if convErr != nil {
			return RelationsExportStatusOutput{}, toolutil.WrapErr(op, fmt.Errorf("decode the export status of %q: %w", wire.Relation, convErr))
		}
		statuses = append(statuses, status)
	}
	return RelationsExportStatusOutput{Relations: statuses}, nil
}

// GitLab's API::Entities::BulkImports::ExportStatus and ExportBatchStatus
// expose the status column as stored, an integer, although their
// documentation calls it a string of the state's name. These are the names of
// the stored values, BulkImports::Export's PENDING, STARTED, FINISHED and
// FAILED and BulkImports::ExportBatch's STATE_VALUES, which the output
// publishes.
var (
	relationExportStatusNames = map[int64]string{-2: "pending", 0: "started", 1: "finished", -1: "failed"}
	relationBatchStatusNames  = map[int64]string{0: "created", 1: "finished", 2: "started", -1: "failed"}
)

// relationExportWire is a relation's export status as GitLab sends it: the
// status, and each batch's, as the integer GitLab stores, or as a name should
// a release send one. Its own Status and Batches shadow the embedded output's,
// so the decoder fills these and leaves those empty.
type relationExportWire struct {
	RelationExportOutput
	Status  json.RawMessage     `json:"status"`
	Batches []relationBatchWire `json:"batches,omitempty"`
}

// relationBatchWire is one batch of [relationExportWire].
type relationBatchWire struct {
	RelationBatchOutput
	Status json.RawMessage `json:"status"`
}

// output names the export's status and its batches' by the states they hold.
func (w relationExportWire) output() (RelationExportOutput, error) {
	out := w.RelationExportOutput
	var err error
	if out.Status, err = statusName(w.Status, relationExportStatusNames); err != nil {
		return RelationExportOutput{}, err
	}
	for _, batch := range w.Batches {
		named := batch.RelationBatchOutput
		if named.Status, err = statusName(batch.Status, relationBatchStatusNames); err != nil {
			return RelationExportOutput{}, fmt.Errorf("batch %d: %w", named.BatchNumber, err)
		}
		out.Batches = append(out.Batches, named)
	}
	return out, nil
}

// statusName returns the name of the state a status value holds: a name as
// sent, the name of a stored integer names knows, the integer itself as text
// for one it does not, and "" for a status that is absent or null.
func statusName(raw json.RawMessage, names map[int64]string) (string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", nil
	}
	if raw[0] == '"' {
		var name string
		err := json.Unmarshal(raw, &name)
		return name, err
	}
	var value int64
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("status %s is neither a name nor a stored value: %w", raw, err)
	}
	if name, ok := names[value]; ok {
		return name, nil
	}
	return strconv.FormatInt(value, 10), nil
}

// RelationsExportDownloadInput names the relation export, or the batch of
// one, to download.
type RelationsExportDownloadInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"             jsonschema:"Project ID or URL-encoded path,required"`
	Relation    string               `json:"relation"               jsonschema:"Name of the top-level relation to download, such as issues or merge_requests,required"`
	Batched     *bool                `json:"batched,omitempty"      jsonschema:"Download one batch of a batched export, the one batch_number names. Set it only for a batched export"`
	BatchNumber *int64               `json:"batch_number,omitempty" jsonschema:"Number of the batch to download, with batched=true"`
}

// RelationsExportDownload downloads a relation's export archive, through
// GET /projects/:id/export_relations/download, read under the shared
// download ceiling.
func RelationsExportDownload(ctx context.Context, client *gitlabclient.Client, input RelationsExportDownloadInput) (ExportDownloadOutput, error) {
	const op = "project_relations_export_download"
	project, err := projectSegment(op, input.ProjectID)
	if err != nil {
		return ExportDownloadOutput{}, err
	}
	if strings.TrimSpace(input.Relation) == "" {
		return ExportDownloadOutput{}, toolutil.ErrRequiredString(op, "relation")
	}
	query := struct {
		Relation    string `url:"relation"`
		Batched     *bool  `url:"batched,omitempty"`
		BatchNumber *int64 `url:"batch_number,omitempty"`
	}{Relation: input.Relation, Batched: input.Batched, BatchNumber: input.BatchNumber}
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(relationsExportDownloadPath, project), query, []gl.RequestOptionFunc{gl.WithContext(limited)})
	if err != nil {
		return ExportDownloadOutput{}, toolutil.WrapErr(op, err)
	}
	var body bytes.Buffer
	if _, err = client.GL().Do(req, &body); err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return ExportDownloadOutput{}, toolutil.WrapErrWithHint(op, err, hintRelationsTooLarge)
		}
		return ExportDownloadOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, hintRelationsDownload)
	}
	data, err := toolutil.ReadDownload(op, &body, hintRelationsTooLarge)
	if err != nil {
		return ExportDownloadOutput{}, err
	}
	return ExportDownloadOutput{ContentBase64: base64.StdEncoding.EncodeToString(data), SizeBytes: len(data)}, nil
}

// RelationImportInput is one relation of an export archive to import into
// an existing project.
type RelationImportInput struct {
	Path          string `json:"path"                     jsonschema:"Full path of the existing project the relation is imported into, such as my-group/my-project,required"`
	Relation      string `json:"relation"                 jsonschema:"The relation to import: issues, merge_requests, milestones or ci_pipelines,required"`
	FilePath      string `json:"file_path,omitempty"      jsonschema:"Canonical path to a local project export archive (.tar.gz) under the current working directory, OS temp directory, or GITLAB_MCP_ALLOWED_IMPORT_DIRS. Only one of file_path or content_base64 should be provided."`
	ContentBase64 string `json:"content_base64,omitempty" jsonschema:"Base64-encoded project export archive. Only one of file_path or content_base64 should be provided."`
}

// RelationImportItem is one relation import, as GitLab's
// API::Entities::RelationImportTracker exposes it.
type RelationImportItem struct {
	ID          int64  `json:"id"`
	ProjectPath string `json:"project_path"`
	Relation    string `json:"relation"`
	Status      string `json:"status"`
	CreatedAt   string `json:"created_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

// RelationImportOutput is the relation import a request started.
type RelationImportOutput struct {
	toolutil.HintableOutput
	RelationImportItem
}

// relationImportFields are the form fields of a relation import beside the
// archive.
type relationImportFields struct {
	Path     string `url:"path"`
	Relation string `url:"relation"`
}

// archiveContent reads the archive an import names, by path or inline.
func archiveContent(op, filePath, content string) (io.Reader, func(), error) {
	hasFilePath, hasBase64 := filePath != "", content != ""
	if hasFilePath == hasBase64 {
		return nil, nil, toolutil.WrapErrWithMessage(op, errors.New("provide exactly one of file_path or content_base64"))
	}
	if hasBase64 {
		// The upload ceiling holds for an inline archive as it does for a
		// file: the size is checked before the payload is decoded and again
		// after.
		decoded, err := toolutil.DecodeBase64Upload(op, content)
		if err != nil {
			return nil, nil, err
		}
		return bytes.NewReader(decoded), func() {
			// The decoded archive is held in memory, so there is nothing to release.
		}, nil
	}
	archivePath, err := toolutil.CanonicalImportArchivePath(filePath)
	if err != nil {
		return nil, nil, toolutil.WrapErrWithMessage(op, err)
	}
	file, err := openArchive(archivePath) // canonicalized and constrained to the allowed import directories above
	if err != nil {
		return nil, nil, toolutil.WrapErrWithMessage(op, fmt.Errorf("open archive: %w", err))
	}
	// The upload ceiling holds for a file as it does for an inline archive.
	// client-go copies the reader into the multipart body it buffers before
	// sending anything, so the file is handed over behind a reader that fails
	// the copy one byte past the ceiling, which a size the file system reports
	// could not prove for a file that grows after the check, and the archive
	// is never held twice.
	return cappedArchive(file, toolutil.GetUploadConfig().MaxFileSize), func() { _ = file.Close() }, nil
}

// archiveTooLargeError is the refusal of an archive past the upload ceiling,
// returned by the read that crosses it.
type archiveTooLargeError struct {
	maxSize int64
}

// Error names the ceiling the archive crossed.
func (e archiveTooLargeError) Error() string {
	return fmt.Sprintf("file exceeds maximum allowed size of %d bytes", e.maxSize)
}

// cappedReader yields what its source holds and fails the read that takes it
// past maxSize bytes.
type cappedReader struct {
	r       io.Reader
	left    int64
	maxSize int64
}

// Read reads at most one byte more than the ceiling leaves, so the byte that
// crosses it is seen and refused.
func (c *cappedReader) Read(p []byte) (int, error) {
	if int64(len(p)) > c.left+1 {
		p = p[:c.left+1]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	if c.left < 0 {
		return n, archiveTooLargeError{maxSize: c.maxSize}
	}
	return n, err
}

// cappedArchive holds an import archive to maxSize bytes; a maxSize of zero
// or less sets no ceiling.
func cappedArchive(r io.Reader, maxSize int64) io.Reader {
	if maxSize <= 0 {
		return r
	}
	return &cappedReader{r: r, left: maxSize, maxSize: maxSize}
}

// RelationImport imports one relation of a project export archive into an
// existing project, through POST /projects/import-relation, a multipart
// upload of the archive. GitLab imports in the background; read its
// progress with project.relation_import_status.
func RelationImport(ctx context.Context, client *gitlabclient.Client, input RelationImportInput) (RelationImportOutput, error) {
	const op = "project_relation_import"
	if err := ctx.Err(); err != nil {
		return RelationImportOutput{}, err
	}
	if strings.TrimSpace(input.Path) == "" {
		return RelationImportOutput{}, toolutil.ErrRequiredString(op, "path")
	}
	if strings.TrimSpace(input.Relation) == "" {
		return RelationImportOutput{}, toolutil.ErrRequiredString(op, "relation")
	}
	archive, closeArchive, err := archiveContent(op, input.FilePath, input.ContentBase64)
	if err != nil {
		return RelationImportOutput{}, err
	}
	defer closeArchive()
	req, err := client.GL().UploadRequest(http.MethodPost, relationImportPath, archive, "export.tar.gz", gl.UploadFile,
		&relationImportFields{Path: input.Path, Relation: input.Relation}, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if tooLarge := (archiveTooLargeError{}); errors.As(err, &tooLarge) {
		return RelationImportOutput{}, fmt.Errorf("%s: %w", op, err)
	}
	if err != nil {
		return RelationImportOutput{}, toolutil.WrapErr(op, err)
	}
	var out RelationImportOutput
	if _, err = client.GL().Do(req, &out); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return RelationImportOutput{}, toolutil.WrapErrWithHint(op, err, hintRelationImport)
		}
		return RelationImportOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	return out, nil
}

// RelationImportStatusInput names the project whose relation imports are
// read.
type RelationImportStatusInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// RelationImportListOutput is every relation import of a project. GitLab
// answers them in one list it does not page.
type RelationImportListOutput struct {
	toolutil.HintableOutput
	Imports []RelationImportItem `json:"imports"`
}

// RelationImportStatus reads the relation imports of a project, through GET
// /projects/:id/relation-imports.
func RelationImportStatus(ctx context.Context, client *gitlabclient.Client, input RelationImportStatusInput) (RelationImportListOutput, error) {
	const op = "project_relation_import_status"
	project, err := projectSegment(op, input.ProjectID)
	if err != nil {
		return RelationImportListOutput{}, err
	}
	imports := []RelationImportItem{}
	if err = sendJSON(ctx, client, http.MethodGet, fmt.Sprintf(relationImportsPath, project), nil, &imports); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return RelationImportListOutput{}, toolutil.WrapErrWithHint(op, err, hintRelationImportStatus)
		}
		return RelationImportListOutput{}, toolutil.WrapErr(op, err)
	}
	return RelationImportListOutput{Imports: imports}, nil
}
