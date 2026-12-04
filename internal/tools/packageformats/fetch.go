// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package packageformats

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// basicAuthUser is the username the Basic routes that read any username are
// sent: Conan, Helm and RubyGems resolve the personal access token from the
// password alone.
const basicAuthUser = "gitlab-mcp-server"

// The hints a refusal carries whatever the format: a body too large for one
// response, a 401 in a session whose token is an OAuth access token, which
// the Basic routes cannot read, and the ownership GitLab holds the Basic
// username to.
const (
	hintTooLarge     = "the file is too large to return in one MCP response; download it with the package manager's own client, or from GitLab directly"
	hintBasicOAuth   = "this registry route authenticates a personal access token sent through HTTP Basic, which an OAuth session cannot send; connect with a personal access token"
	hintUnauthorized = "the registry refused the token: it needs read access to the package registry (read_api or read_registry), and the routes read through HTTP Basic accept only a personal access token"
)

// fetchOptions is how one request is sent: the operation its errors are
// wrapped with, the query, whether that query carries a credential, the
// request options that authenticate it the way the route reads (or add the
// header it requires), whether those send the token through HTTP Basic, the
// hint a refused credential carries when the route's own differs from
// [hintUnauthorized], and the hint a 404 carries. The path is passed beside
// it, so what the request is sent to is read off the call that names it.
type fetchOptions struct {
	op           string
	query        any
	secretQuery  bool
	options      []gl.RequestOptionFunc
	basic        bool
	unauthorized string
	notFound     string
}

// DownloadOutput is one file a registry route served, its bytes
// base64-encoded and bounded by [toolutil.MaxDownloadBytes]. Location is the
// address GitLab named instead of serving the file, which a Terraform module
// download answers when terraform_get is set.
type DownloadOutput struct {
	toolutil.HintableOutput
	FileName      string `json:"file_name"`
	ContentType   string `json:"content_type,omitempty"`
	Location      string `json:"location,omitempty"`
	SizeBytes     int    `json:"size_bytes"`
	ContentBase64 string `json:"content_base64,omitempty"`
}

// DocumentOutput is one text document a registry serves its client, a JSON
// service index or an XML feed, returned as GitLab wrote it.
type DocumentOutput struct {
	toolutil.HintableOutput
	Document    string `json:"document"`
	ContentType string `json:"content_type,omitempty"`
	SizeBytes   int    `json:"size_bytes"`
	Content     string `json:"content"`
}

// fetch sends the GET of path with the options given and returns the body,
// read under the shared download ceiling, and the response it came with.
func fetch(ctx context.Context, client *gitlabclient.Client, path string, how fetchOptions) ([]byte, *gl.Response, error) {
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	options := append([]gl.RequestOptionFunc{gl.WithContext(limited)}, how.options...)
	req, err := client.GL().NewRequest(http.MethodGet, path, how.query, options)
	if err != nil {
		return nil, nil, toolutil.WrapErr(how.op, err)
	}
	var body bytes.Buffer
	resp, err := client.GL().Do(req, &body)
	if err != nil {
		return nil, resp, refusal(client, how, err)
	}
	data, err := toolutil.ReadDownload(how.op, &body, hintTooLarge)
	if err != nil {
		return nil, resp, err
	}
	return data, resp, nil
}

// download sends the GET of a file and returns it.
func download(ctx context.Context, client *gitlabclient.Client, path, fileName string, how fetchOptions) (DownloadOutput, error) {
	data, resp, err := fetch(ctx, client, path, how)
	if err != nil {
		return DownloadOutput{}, err
	}
	out := DownloadOutput{
		FileName:    fileName,
		ContentType: header(resp, "Content-Type"),
		Location:    header(resp, "X-Terraform-Get"),
		SizeBytes:   len(data),
	}
	if len(data) > 0 {
		out.ContentBase64 = base64.StdEncoding.EncodeToString(data)
	}
	return out, nil
}

// document sends the GET of a text document and returns it.
func document(ctx context.Context, client *gitlabclient.Client, path, name string, how fetchOptions) (DocumentOutput, error) {
	data, resp, err := fetch(ctx, client, path, how)
	if err != nil {
		return DocumentOutput{}, err
	}
	return DocumentOutput{Document: name, ContentType: header(resp, "Content-Type"), SizeBytes: len(data), Content: string(data)}, nil
}

// header reads one header of a response, empty when there is none.
func header(resp *gl.Response, name string) string {
	if resp == nil || resp.Response == nil {
		return ""
	}
	return resp.Header.Get(name)
}

// refusal wraps what a request failed with, with the way out its cause
// names: a body over a ceiling, a 401 in a session sending its token as
// Bearer to a route that reads Basic, any other 401 or 403, and a 404. A
// query that carries a credential is taken off a transport error's URL
// first, because the wrapping renders the error's text once and for good.
func refusal(client *gitlabclient.Client, how fetchOptions, err error) error {
	if how.secretQuery {
		err = withoutQuery(err)
	}
	if toolutil.IsDownloadTooLarge(err) {
		return toolutil.WrapErrWithHint(how.op, err, hintTooLarge)
	}
	if how.basic && client.SendsBearer() && toolutil.IsHTTPStatus(err, http.StatusUnauthorized) {
		return toolutil.WrapErrWithHint(how.op, err, hintBasicOAuth)
	}
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(how.op, err, cmp.Or(how.unauthorized, hintUnauthorized))
	}
	return toolutil.WrapErrWithStatusHint(how.op, err, http.StatusNotFound, how.notFound)
}

// ownerBasicAuth returns the request option that sends the token through
// HTTP Basic under its owner's username, which the Debian, NuGet, RPM and
// Terraform module routes hold the username to. The owner is read first.
func ownerBasicAuth(ctx context.Context, client *gitlabclient.Client, op string) ([]gl.RequestOptionFunc, error) {
	//gitlab:request mandatory: these routes hold the Basic username to the token's owner, so the owner is read before the file on every call
	owner, err := client.CurrentUser(ctx)
	if err != nil {
		return nil, toolutil.WrapErr(op, err)
	}
	return []gl.RequestOptionFunc{client.BasicAuth(owner.Username)}, nil
}

// anyBasicAuth returns the request option that sends the token through HTTP
// Basic under a username the route does not read.
func anyBasicAuth(client *gitlabclient.Client) []gl.RequestOptionFunc {
	return []gl.RequestOptionFunc{client.BasicAuth(basicAuthUser)}
}

// bearerAuth returns the request option that sends the token as a Bearer,
// for a route that reads that header alone.
func bearerAuth(client *gitlabclient.Client) []gl.RequestOptionFunc {
	return []gl.RequestOptionFunc{client.BearerToken()}
}

// piece is a value checked and escaped for its place in a route: what the
// caller gave, never literal route text. It is a type of its own so that an
// unchecked string cannot pass for one where a helper returns one, and so
// that R-GRANT's walk reads a path formatted from pieces as the route's
// literals with an identifier in each place.
type piece struct{ escaped string }

// String returns the escaped text a route's format verb writes.
func (p piece) String() string { return p.escaped }

// segments escapes a value a route takes across several segments, after
// refusing a "." or ".." segment that would name another route, and refuses
// an empty one.
func segments(op, field, value string) (piece, error) {
	value = strings.Trim(value, "/")
	if strings.TrimSpace(value) == "" {
		return piece{}, toolutil.ErrRequiredString(op, field)
	}
	if err := toolutil.RejectTraversalArg(op, field, value); err != nil {
		return piece{}, err
	}
	return piece{toolutil.EscapePathSegments(value)}, nil
}

// segment escapes a value a route takes as one segment, refusing an empty
// one and a "." or "..".
func segment(op, field, value string) (piece, error) {
	if strings.TrimSpace(value) == "" {
		return piece{}, toolutil.ErrRequiredString(op, field)
	}
	if err := toolutil.RejectTraversalArg(op, field, value); err != nil {
		return piece{}, err
	}
	return piece{toolutil.EscapePathSegment(value)}, nil
}
