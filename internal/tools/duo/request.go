// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package duo

import (
	"bytes"
	"context"
	"net/http"
	"strconv"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// refusal turns an error GitLab answered into the one the caller reads,
// naming what the caller can do about it.
type refusal func(op string, err error) error

// call is the operation a request is made for, which its errors are wrapped
// with, and the refusal that turns what GitLab refused into the caller's
// error.
type call struct {
	op     string
	refuse refusal
}

// send builds the request of method and path with opt as its query (GET) or
// JSON body (any other method), carrying the handler's context, and decodes
// the answer into out unless out is nil. A request that cannot be built is
// wrapped as a read or a write by method; an answer GitLab refused goes
// through the call's refusal.
func send(ctx context.Context, client *gitlabclient.Client, how call, method, path string, opt, out any) (*gl.Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	req, err := client.GL().NewRequest(method, path, opt, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		if method == http.MethodGet {
			return nil, toolutil.WrapErr(how.op, err)
		}
		return nil, toolutil.WrapErrWithMessage(how.op, err)
	}
	resp, err := client.GL().Do(req, out)
	if err != nil {
		return resp, how.refuse(how.op, err)
	}
	return resp, nil
}

// sendRaw is send for an answer that is not one JSON document (a JSON Lines
// trace, a file, a stream): it returns the body as GitLab sent it, read under
// the shared download ceiling, and the media type the answer declared.
func sendRaw(ctx context.Context, client *gitlabclient.Client, how call, method, path string, opt any) (data []byte, contentType string, err error) {
	var body bytes.Buffer
	resp, err := send(gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes), client, how, method, path, opt, &body)
	if err != nil {
		return nil, "", err
	}
	return body.Bytes(), resp.Header.Get("Content-Type"), nil
}

// projectSegment spells a project's ID or path as the one path segment it
// is.
func projectSegment(project toolutil.StringOrInt) string {
	return gl.PathEscape(string(project))
}

// scalarText renders a JSON scalar GitLab sends as a string or a number (a
// workload's ID) as text, and nothing for null.
func scalarText(v any) string {
	switch value := v.(type) {
	case string:
		return value
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(value)
	default:
		return ""
	}
}
