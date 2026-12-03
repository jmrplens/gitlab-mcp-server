// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package users

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// The requests of the account routes client-go has no method for: the
// caller's preferences, the PATCH of its status, its counts and its Support
// PIN, an administrator's read and revoke of another user's PIN, following
// and the follow lists, the caller's OAuth applications, its mobile push
// subscriptions and its VS Code Settings Sync. Each helper sends one verb
// with the caller's context and decodes the answer into out, which may be
// nil when the route answers no body. A GET encodes params as the query and
// any other verb as the JSON body, which is how NewRequest treats them for
// POST, PUT and PATCH; a DELETE is given its body here, since NewRequest
// would turn it into a query.

// accountGet sends a GET of path with query, which may be nil.
func accountGet(ctx context.Context, client *gitlabclient.Client, path string, query, out any) (*gl.Response, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	return doAccount(client, req, out)
}

// accountPost sends a POST of path with body, which may be nil.
func accountPost(ctx context.Context, client *gitlabclient.Client, path string, body, out any) (*gl.Response, error) {
	req, err := client.GL().NewRequest(http.MethodPost, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	return doAccount(client, req, out)
}

// accountPostAs sends a POST of path with body encoded as JSON, like
// accountPost, under the Content-Type given in place of the application/json
// NewRequest sets, for a route that accepts another.
func accountPostAs(ctx context.Context, client *gitlabclient.Client, path, contentType string, body, out any) (*gl.Response, error) {
	req, err := client.GL().NewRequest(http.MethodPost, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	return doAccount(client, req, out)
}

// accountPut sends a PUT of path with body.
func accountPut(ctx context.Context, client *gitlabclient.Client, path string, body, out any) (*gl.Response, error) {
	req, err := client.GL().NewRequest(http.MethodPut, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	return doAccount(client, req, out)
}

// accountPatch sends a PATCH of path with body.
func accountPatch(ctx context.Context, client *gitlabclient.Client, path string, body, out any) (*gl.Response, error) {
	req, err := client.GL().NewRequest(http.MethodPatch, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	return doAccount(client, req, out)
}

// accountDelete sends a DELETE of path with body, which may be nil, as JSON:
// the unregister of a push subscription carries its device token in the
// body, where GitLab reads it so the token stays out of URLs and access logs.
func accountDelete(ctx context.Context, client *gitlabclient.Client, path string, body, out any) (*gl.Response, error) {
	req, err := client.GL().NewRequest(http.MethodDelete, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	if body != nil {
		if bodyErr := setJSONBody(req, body); bodyErr != nil {
			return nil, bodyErr
		}
	}
	return doAccount(client, req, out)
}

// setJSONBody gives a request body as JSON.
func setJSONBody(req *retryablehttp.Request, body any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if setErr := req.SetBody(encoded); setErr != nil {
		return setErr
	}
	req.Header.Set("Content-Type", "application/json")
	return nil
}

// doAccount sends req and decodes the answer into out. An answer with no
// body, the 204 of a delete, the 304 of a follow that changed nothing or the
// 204 of a VS Code resource never stored, leaves out as it was, where
// client-go's own decode would report the empty body as an error.
func doAccount(client *gitlabclient.Client, req *retryablehttp.Request, out any) (*gl.Response, error) {
	if out == nil {
		return client.GL().Do(req, nil)
	}
	var raw bytes.Buffer
	resp, err := client.GL().Do(req, &raw)
	if err != nil || len(bytes.TrimSpace(raw.Bytes())) == 0 {
		return resp, err
	}
	return resp, json.Unmarshal(raw.Bytes(), out)
}
