// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package instancesshcerts

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the instance SSH certificates.
const (
	certificatesPath = "admin/ssh_certificates"
	certificatePath  = "admin/ssh_certificates/%d"
)

// The operations the actions wrap their errors with.
const (
	opList   = "gitlab_admin_ssh_cert_list"
	opCreate = "gitlab_admin_ssh_cert_create"
	opDelete = "gitlab_admin_ssh_cert_delete"
)

// The hints of a refused request. GitLab answers 404 for the whole API while
// the instance_ssh_certificates flag is off, and on GitLab.com, 400 or 422 for
// a key it does not accept or one already added, and 403 to a caller who is
// not an administrator.
const (
	hintNotFound = "GitLab serves instance SSH certificates only on a self-managed instance with the instance_ssh_certificates feature flag on, and a certificate that does not exist answers the same. Read the IDs with admin.ssh_cert_list"
	hintInvalid  = "the key must be the certificate authority's public key in OpenSSH format, at most 5000 characters, not already added to the instance, and the title at most 255 characters"
	hintAdmin    = "instance SSH certificates need an administrator token"
)

// ListInput selects one page of the instance's certificates.
type ListInput struct {
	toolutil.PaginationInput
}

// CreateInput is the certificate authority to add.
type CreateInput struct {
	Title string `json:"title" jsonschema:"Title of the certificate authority, at most 255 characters,required"`
	Key   string `json:"key"   jsonschema:"Public key of the certificate authority in OpenSSH format, at most 5000 characters,required"`
}

// DeleteInput names the certificate authority to delete.
type DeleteInput struct {
	ID int64 `json:"id" jsonschema:"ID of the instance SSH certificate, from admin.ssh_cert_list,required"`
}

// Output is one instance SSH certificate as API::Entities::SshCertificate
// renders it: the certificate authority's public key, which is not secret,
// and its SHA256 fingerprint.
type Output struct {
	toolutil.HintableOutput
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Key         string `json:"key"`
	Fingerprint string `json:"fingerprint,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// ListOutput is one page of the instance's certificates.
type ListOutput struct {
	toolutil.HintableOutput
	Certificates []Output                  `json:"certificates"`
	Pagination   toolutil.PaginationOutput `json:"pagination"`
}

// createBody is the body of the certificate's creation.
type createBody struct {
	Title string `json:"title"`
	Key   string `json:"key"`
}

// List reads one page of the instance's SSH certificates, newest first,
// through GET /admin/ssh_certificates.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	var query gl.ListOptions
	toolutil.ApplyListOptions(&query, input.PaginationInput, toolutil.KeysetPaginationInput{})
	req, err := client.GL().NewRequest(http.MethodGet, certificatesPath, query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(opList, err)
	}
	var certificates []Output
	resp, err := client.GL().Do(req, &certificates)
	if err != nil {
		return ListOutput{}, refusal(opList, err)
	}
	if certificates == nil {
		certificates = []Output{}
	}
	return ListOutput{Certificates: certificates, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// Create adds a certificate authority to the instance, through POST
// /admin/ssh_certificates. From then on GitLab accepts over SSH any user
// certificate the authority signs.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if strings.TrimSpace(input.Title) == "" {
		return Output{}, toolutil.ErrRequiredString(opCreate, "title")
	}
	if strings.TrimSpace(input.Key) == "" {
		return Output{}, toolutil.ErrRequiredString(opCreate, "key")
	}
	req, err := client.GL().NewRequest(http.MethodPost, certificatesPath, createBody(input), []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, toolutil.WrapErr(opCreate, err)
	}
	var out Output
	if _, err = client.GL().Do(req, &out); err != nil {
		return Output{}, refusal(opCreate, err)
	}
	return out, nil
}

// Delete removes a certificate authority from the instance, through DELETE
// /admin/ssh_certificates/:id. GitLab stops accepting the certificates it
// signed at once.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ID <= 0 {
		return toolutil.ErrRequiredInt64(opDelete, "id")
	}
	req, err := client.GL().NewRequest(http.MethodDelete, fmt.Sprintf(certificatePath, input.ID), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(opDelete, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return refusal(opDelete, err)
	}
	return nil
}

// refusal wraps what GitLab refused a request with, adding the way out its
// status names. The administrator hint follows a permission refusal rather
// than a 403, since GitLab refuses a missing permission with 401 at a family
// of REST routes.
func refusal(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, hintNotFound)
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest), toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity):
		return toolutil.WrapErrWithHint(op, err, hintInvalid)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintAdmin)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}
