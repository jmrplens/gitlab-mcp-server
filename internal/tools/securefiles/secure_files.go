// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securefiles

import (
	"context"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// List.

// ListInput contains parameters for listing secure files. It mirrors
// gl.ListProjectSecureFilesOptions (embedded gl.ListOptions), exposing its
// order_by and sort alongside offset pagination. Its keyset fields are not
// offered, since GitLab pages this list by offset alone.
type ListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	OrderBy   string               `json:"order_by,omitempty" jsonschema:"Column to order results by"`
	Sort      string               `json:"sort,omitempty"     jsonschema:"Sort direction (asc, desc)"`
	toolutil.PaginationInput
}

// SecureFileIssuer mirrors gl.SecureFileIssuer (the certificate issuer fields).
type SecureFileIssuer struct {
	C  string `json:"C"`
	O  string `json:"O"`
	CN string `json:"CN"`
	OU string `json:"OU"`
}

// SecureFileSubject mirrors gl.SecureFileSubject (the certificate subject fields).
type SecureFileSubject struct {
	C   string `json:"C"`
	O   string `json:"O"`
	CN  string `json:"CN"`
	OU  string `json:"OU"`
	UID string `json:"UID"`
}

// SecureFileMetadata mirrors gl.SecureFileMetadata, the parsed certificate
// metadata GitLab extracts from a secure file when it is a recognized
// certificate format.
type SecureFileMetadata struct {
	ID        string            `json:"id"`
	Issuer    SecureFileIssuer  `json:"issuer"`
	Subject   SecureFileSubject `json:"subject"`
	ExpiresAt *time.Time        `json:"expires_at"`
}

// SecureFileItem represents a single secure file. It mirrors gl.SecureFile.
type SecureFileItem struct {
	toolutil.HintableOutput
	ID                int64               `json:"id"`
	Name              string              `json:"name"`
	Checksum          string              `json:"checksum"`
	ChecksumAlgorithm string              `json:"checksum_algorithm"`
	CreatedAt         *time.Time          `json:"created_at"`
	ExpiresAt         *time.Time          `json:"expires_at"`
	FileExtension     string              `json:"file_extension,omitempty"`
	Metadata          *SecureFileMetadata `json:"metadata"`
}

// newSecureFileItem maps a gl.SecureFile into the output mirror, copying every
// SDK field including the nested certificate metadata.
func newSecureFileItem(f *gl.SecureFile) SecureFileItem {
	item := SecureFileItem{
		ID:                f.ID,
		Name:              f.Name,
		Checksum:          f.Checksum,
		ChecksumAlgorithm: f.ChecksumAlgorithm,
		CreatedAt:         f.CreatedAt,
		ExpiresAt:         f.ExpiresAt,
		FileExtension:     f.FileExtension,
	}
	if f.Metadata != nil {
		item.Metadata = &SecureFileMetadata{
			ID: f.Metadata.ID,
			Issuer: SecureFileIssuer{
				C:  f.Metadata.Issuer.C,
				O:  f.Metadata.Issuer.O,
				CN: f.Metadata.Issuer.CN,
				OU: f.Metadata.Issuer.OU,
			},
			Subject: SecureFileSubject{
				C:   f.Metadata.Subject.C,
				O:   f.Metadata.Subject.O,
				CN:  f.Metadata.Subject.CN,
				OU:  f.Metadata.Subject.OU,
				UID: f.Metadata.Subject.UID,
			},
			ExpiresAt: f.Metadata.ExpiresAt,
		}
	}
	return item
}

// ListOutput contains a list of secure files.
type ListOutput struct {
	toolutil.HintableOutput
	Files      []SecureFileItem          `json:"files"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// List retrieves secure files for a project.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	opts := &gl.ListProjectSecureFilesOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.OrderBy != "" {
		opts.OrderBy = input.OrderBy
	}
	if input.Sort != "" {
		opts.Sort = input.Sort
	}
	files, resp, err := client.GL().SecureFiles.ListProjectSecureFiles(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("gitlab_list_secure_files", err, http.StatusNotFound, "verify project_id with project.get")
	}
	items := make([]SecureFileItem, 0, len(files))
	for _, f := range files {
		items = append(items, newSecureFileItem(f))
	}
	return ListOutput{
		Files:      items,
		Pagination: toolutil.PaginationFromResponse(resp),
	}, nil
}

// Show.

// ShowInput contains parameters for showing a secure file.
type ShowInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	FileID    int64                `json:"file_id" jsonschema:"Secure file ID,required"`
}

// Show retrieves details for a specific secure file.
func Show(ctx context.Context, client *gitlabclient.Client, input ShowInput) (SecureFileItem, error) {
	if input.FileID <= 0 {
		return SecureFileItem{}, toolutil.ErrRequiredInt64("gitlab_show_secure_file", "file_id")
	}
	f, _, err := client.GL().SecureFiles.ShowSecureFileDetails(string(input.ProjectID), input.FileID, gl.WithContext(ctx))
	if err != nil {
		return SecureFileItem{}, toolutil.WrapErrWithStatusHint("gitlab_show_secure_file", err, http.StatusNotFound, "verify file_id with admin.secure_file_list")
	}
	return newSecureFileItem(f), nil
}

// Create.

// CreateInput contains parameters for creating a secure file.
// Exactly one of FilePath or ContentBase64 must be provided.
type CreateInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Name          string               `json:"name" jsonschema:"Name for the secure file,required"`
	FilePath      string               `json:"file_path,omitempty" jsonschema:"Absolute path to a local file on the MCP server filesystem. Alternative to content_base64. Only one of file_path or content_base64 should be provided."`
	ContentBase64 string               `json:"content_base64,omitempty" jsonschema:"Base64-encoded file content. Only one of file_path or content_base64 should be provided." secret:"true"`
}

// Create uploads a new secure file.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (SecureFileItem, error) {
	reader, err := toolutil.ReadFileOrBase64("gitlab_create_secure_file", input.FilePath, input.ContentBase64)
	if err != nil {
		return SecureFileItem{}, err
	}

	opts := &gl.CreateSecureFileOptions{
		Name: new(input.Name),
	}
	f, _, err := client.GL().SecureFiles.CreateSecureFile(string(input.ProjectID), reader, opts, gl.WithContext(ctx))
	if err != nil {
		return SecureFileItem{}, toolutil.WrapErrWithStatusHint("gitlab_create_secure_file", err, http.StatusBadRequest, "check file content is valid base64 and name is unique within the project")
	}
	return newSecureFileItem(f), nil
}

// Remove.

// RemoveInput contains parameters for removing a secure file.
type RemoveInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	FileID    int64                `json:"file_id" jsonschema:"Secure file ID,required"`
}

// Remove deletes a secure file.
func Remove(ctx context.Context, client *gitlabclient.Client, input RemoveInput) error {
	if input.FileID <= 0 {
		return toolutil.ErrRequiredInt64("gitlab_remove_secure_file", "file_id")
	}
	_, err := client.GL().SecureFiles.RemoveSecureFile(string(input.ProjectID), input.FileID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("gitlab_remove_secure_file", err, http.StatusNotFound, "verify file_id with admin.secure_file_list")
	}
	return nil
}

// formatters.
