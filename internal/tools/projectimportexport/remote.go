// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projectimportexport

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes that import a project from an archive GitLab fetches itself,
// and the one that imports a repository into an existing project, none of
// which client-go models (lib/api/project_import.rb, lib/api/projects.rb).
const (
	remoteImportPath   = "projects/remote-import"
	remoteImportS3Path = "projects/remote-import-s3"
	importGitPath      = "projects/%s/import/git"
)

// The hints a refused import carries.
const (
	hintRemoteImport = "GitLab fetches the archive itself, so the URL must be reachable from the GitLab server without authentication and hold a project export (.tar.gz); the namespace must exist and the caller needs create-project permission there; path must be unique unless overwrite=true"
	hintS3Import     = "GitLab fetches the archive from AWS S3 itself with the credentials given, so the bucket, region, file key and keys must be valid for it; the namespace must exist and the caller needs create-project permission there"
	hintImportGit    = "GitLab imports a repository only into an empty project the caller maintains, and clones the URL itself, so it must be reachable from the GitLab server with the credentials given; read the progress with project.import_status"
)

// RemoteImportTarget is where an archive GitLab fetches is imported: the new
// project's path and name, and the namespace, named one of three ways.
type RemoteImportTarget struct {
	Path           string                     `json:"path"                      jsonschema:"URL path for the imported project,required"`
	Name           string                     `json:"name,omitempty"            jsonschema:"Name for the imported project, the path when omitted"`
	NamespaceID    *int64                     `json:"namespace_id,omitempty"    jsonschema:"ID of the namespace to import into, the caller's own namespace when none is named"`
	NamespacePath  string                     `json:"namespace_path,omitempty"  jsonschema:"Full path of the namespace to import into"`
	Namespace      toolutil.StringOrInt       `json:"namespace,omitempty"      jsonschema:"Deprecated: use namespace_id or namespace_path. ID or path of the namespace to import into"`
	Overwrite      *bool                      `json:"overwrite,omitempty"       jsonschema:"If true, overwrite an existing project with the same path, which replaces it whole. Needs the user's approval: confirm=true once they approve, or an elicitation prompt"`
	OverrideParams *ImportOverrideParamsInput `json:"override_params,omitempty" jsonschema:"Optional project attributes to override on the imported project. GitLab restores the archive's own feature and Auto DevOps settings after applying these, so an access level, an issues, merge requests, wiki, snippets or container registry toggle, auto_devops_enabled or auto_devops_deploy_strategy given here does not stick where the archive carries its own value: set those with project.update once project.import_status says finished"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms overwriting the project that is already at the path, which no call brings back. Pass true only after the user approves that. Only required when overwrite is true. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// target names where an import is aimed, for the confirmation.
func (t RemoteImportTarget) target() string {
	namespace := t.NamespacePath
	if namespace == "" {
		namespace = string(t.Namespace)
	}
	if namespace == "" && t.NamespaceID != nil {
		namespace = fmt.Sprintf("namespace %d", *t.NamespaceID)
	}
	if namespace == "" {
		return t.Path
	}
	return namespace + "/" + t.Path
}

// remoteTargetBody is the part of a remote import's body that places the
// project, as GitLab reads it. lib/api/project_import.rb declares the same
// params on both remote imports as on the import of an uploaded file (path,
// name, namespace_params, overwrite and override_params, which takes
// optional_project_params), so the body is client-go's ImportFileOptions,
// encoded as JSON, with the two namespace_params it does not model beside it.
type remoteTargetBody struct {
	gl.ImportFileOptions
	NamespaceID   *int64 `json:"namespace_id,omitempty"`
	NamespacePath string `json:"namespace_path,omitempty"`
}

// urlImportBody is the body of an import from a URL.
type urlImportBody struct {
	URL string `json:"url"`
	remoteTargetBody
}

// s3ImportBody is the body of an import from an AWS S3 bucket.
type s3ImportBody struct {
	Region          string `json:"region"`
	BucketName      string `json:"bucket_name"`
	FileKey         string `json:"file_key"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
	remoteTargetBody
}

// body maps the target onto its share of the request body.
func (t RemoteImportTarget) body() remoteTargetBody {
	target := remoteTargetBody{
		Path: new(t.Path), Overwrite: t.Overwrite, OverrideParams: buildOverrideParams(t.OverrideParams),
		NamespaceID: t.NamespaceID, NamespacePath: t.NamespacePath,
	}
	if t.Name != "" {
		target.Name = new(t.Name)
	}
	if t.Namespace != "" {
		target.Namespace = new(string(t.Namespace))
	}
	return target
}

// confirmTarget refuses a target without a path and confirms an overwrite.
func confirmTarget(ctx context.Context, op string, t RemoteImportTarget) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(t.Path) == "" {
		return toolutil.ErrRequiredString(op, "path")
	}
	overwrite := t.Overwrite != nil && *t.Overwrite
	return toolutil.ConfirmImportOverwrite(ctx, op, overwrite, t.target())
}

// ImportFromURLInput is an export archive at a URL GitLab fetches, and where
// it is imported.
type ImportFromURLInput struct {
	URL string `json:"url" jsonschema:"URL of the project export archive (.tar.gz), which the GitLab server fetches without authentication,required" secret:"url"`
	RemoteImportTarget
}

// ImportFromURL imports a project from an export archive at a URL, through
// POST /projects/remote-import. GitLab fetches the archive and imports in
// the background; read its progress with project.import_status.
func ImportFromURL(ctx context.Context, client *gitlabclient.Client, input ImportFromURLInput) (ImportStatusOutput, error) {
	const op = "project_import_from_url"
	if strings.TrimSpace(input.URL) == "" {
		return ImportStatusOutput{}, toolutil.ErrRequiredString(op, "url")
	}
	if err := confirmTarget(ctx, op, input.RemoteImportTarget); err != nil {
		return ImportStatusOutput{}, err
	}
	body := urlImportBody{URL: input.URL, remoteTargetBody: input.body()}
	status := new(gl.ImportStatus)
	if err := sendJSON(ctx, client, http.MethodPost, remoteImportPath, body, status); err != nil {
		return ImportStatusOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusBadRequest, hintRemoteImport)
	}
	return importStatusToOutput(status), nil
}

// ImportFromS3Input is an export archive in an AWS S3 bucket GitLab fetches
// with the credentials given, and where it is imported.
type ImportFromS3Input struct {
	Region          string `json:"region"            jsonschema:"AWS region of the bucket,required"`
	BucketName      string `json:"bucket_name"       jsonschema:"Name of the S3 bucket that holds the archive,required"`
	FileKey         string `json:"file_key"          jsonschema:"Key of the project export archive in the bucket,required"`
	AccessKeyID     string `json:"access_key_id"     jsonschema:"AWS access key ID GitLab reads the bucket with,required"`
	SecretAccessKey string `json:"secret_access_key" jsonschema:"AWS secret access key GitLab reads the bucket with. It is sent to GitLab and never returned,required" secret:"true"`
	RemoteImportTarget
}

// ImportFromS3 imports a project from an export archive in an AWS S3
// bucket, through POST /projects/remote-import-s3. GitLab fetches the
// archive with the credentials given and imports in the background; the
// secret access key is sent to GitLab alone and never returned.
func ImportFromS3(ctx context.Context, client *gitlabclient.Client, input ImportFromS3Input) (ImportStatusOutput, error) {
	const op = "project_import_from_s3"
	for _, field := range []struct{ name, value string }{
		{"region", input.Region},
		{"bucket_name", input.BucketName},
		{"file_key", input.FileKey},
		{"access_key_id", input.AccessKeyID},
		{"secret_access_key", input.SecretAccessKey},
	} {
		if strings.TrimSpace(field.value) == "" {
			return ImportStatusOutput{}, toolutil.ErrRequiredString(op, field.name)
		}
	}
	if err := confirmTarget(ctx, op, input.RemoteImportTarget); err != nil {
		return ImportStatusOutput{}, err
	}
	body := s3ImportBody{
		Region: input.Region, BucketName: input.BucketName, FileKey: input.FileKey,
		AccessKeyID: input.AccessKeyID, SecretAccessKey: input.SecretAccessKey, remoteTargetBody: input.body(),
	}
	status := new(gl.ImportStatus)
	if err := sendJSON(ctx, client, http.MethodPost, remoteImportS3Path, body, status); err != nil {
		return ImportStatusOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusBadRequest, hintS3Import)
	}
	return importStatusToOutput(status), nil
}

// ImportGitInput is the Git repository imported into an existing project.
type ImportGitInput struct {
	ProjectID         toolutil.StringOrInt `json:"project_id"                    jsonschema:"ID or URL-encoded path of the empty project the repository is imported into,required"`
	ImportURL         string               `json:"import_url"                    jsonschema:"URL of the Git repository to import, which the GitLab server clones,required" secret:"url"`
	ImportURLUser     string               `json:"import_url_user,omitempty"     jsonschema:"Username GitLab authenticates to the import URL with"`
	ImportURLPassword string               `json:"import_url_password,omitempty" jsonschema:"Password or token GitLab authenticates to the import URL with. It is sent to GitLab and never returned" secret:"true"`
}

// importGitBody is the body of a Git import.
type importGitBody struct {
	ImportURL         string `json:"import_url"`
	ImportURLUser     string `json:"import_url_user,omitempty"`
	ImportURLPassword string `json:"import_url_password,omitempty"`
}

// ImportGit imports a Git repository into an existing, empty project,
// through POST /projects/:id/import/git. GitLab clones in the background;
// read the progress with project.import_status.
func ImportGit(ctx context.Context, client *gitlabclient.Client, input ImportGitInput) (ImportStatusOutput, error) {
	const op = "project_import_git"
	project, err := projectSegment(op, input.ProjectID)
	if err != nil {
		return ImportStatusOutput{}, err
	}
	if strings.TrimSpace(input.ImportURL) == "" {
		return ImportStatusOutput{}, toolutil.ErrRequiredString(op, "import_url")
	}
	body := &importGitBody{ImportURL: input.ImportURL, ImportURLUser: input.ImportURLUser, ImportURLPassword: input.ImportURLPassword}
	status := new(gl.ImportStatus)
	if err = sendJSON(ctx, client, http.MethodPost, fmt.Sprintf(importGitPath, project), body, status); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsPermissionRefusal(err) {
			return ImportStatusOutput{}, toolutil.WrapErrWithHint(op, err, hintImportGit)
		}
		return ImportStatusOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	return importStatusToOutput(status), nil
}
