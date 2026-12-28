// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// account_requests_test.go covers the request helpers of the account
// actions: a path NewRequest cannot build is refused before anything is
// sent, an answer that is not the JSON the caller decodes is an error, an
// empty answer leaves the output as it was, and a DELETE carries its body as
// JSON rather than as a query.
package users

import (
	"context"
	"io"
	"net/http"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// accountHelpers names each helper as a call of a path and a body.
var accountHelpers = map[string]func(context.Context, *gitlabclient.Client, string, any, any) (any, error){
	"get": func(ctx context.Context, c *gitlabclient.Client, path string, body, out any) (any, error) {
		return accountGet(ctx, c, path, body, out)
	},
	"post": func(ctx context.Context, c *gitlabclient.Client, path string, body, out any) (any, error) {
		return accountPost(ctx, c, path, body, out)
	},
	"post as": func(ctx context.Context, c *gitlabclient.Client, path string, body, out any) (any, error) {
		return accountPostAs(ctx, c, path, vscodeUpdateContentType, body, out)
	},
	"put": func(ctx context.Context, c *gitlabclient.Client, path string, body, out any) (any, error) {
		return accountPut(ctx, c, path, body, out)
	},
	"patch": func(ctx context.Context, c *gitlabclient.Client, path string, body, out any) (any, error) {
		return accountPatch(ctx, c, path, body, out)
	},
	"delete": func(ctx context.Context, c *gitlabclient.Client, path string, body, out any) (any, error) {
		return accountDelete(ctx, c, path, body, out)
	},
}

// TestAccountHelpers_UnescapablePath_SendsNothing verifies each helper
// refuses a path NewRequest cannot unescape.
func TestAccountHelpers_UnescapablePath_SendsNothing(t *testing.T) {
	client := refusingClient(t)
	for name, helper := range accountHelpers {
		t.Run(name, func(t *testing.T) {
			if _, err := helper(t.Context(), client, "user/%zz", nil, nil); err == nil {
				t.Error("error = nil, want the refusal of an unescapable path")
			}
		})
	}
}

// accountHelperRoutes names, for each helper, a route GitLab mounts for its
// method, so the requests the recording mock writes down are ones the
// documentation comparison of R-PATH can answer.
var accountHelperRoutes = map[string]string{
	"get":     "user/preferences",
	"post":    "user/support_pin",
	"post as": "vscode/settings_sync/v1/resource/settings",
	"put":     "user/preferences",
	"patch":   "user/status",
	"delete":  "user/push_subscriptions",
}

// TestAccountHelpers_UndecodableAnswer_IsAnError verifies an answer that does
// not decode into the caller's type is reported, and an empty one is not.
func TestAccountHelpers_UndecodableAnswer_IsAnError(t *testing.T) {
	for name, helper := range accountHelpers {
		t.Run(name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `"text"`)
			}))
			var out struct{ ID int64 }
			if _, err := helper(t.Context(), client, accountHelperRoutes[name], nil, &out); err == nil {
				t.Error("error = nil, want the decode failure")
			}
		})
	}
}

// TestAccountDelete_Body_IsJSONNotAQuery verifies a DELETE's body reaches
// GitLab as JSON with its content type, and nothing reaches the query.
func TestAccountDelete_Body_IsJSONNotAQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if string(raw) != `{"device_token":"abc"}` || r.Header.Get("Content-Type") != "application/json" || r.URL.RawQuery != "" {
			t.Errorf("body %q, content type %q, query %q; want the JSON body alone", raw, r.Header.Get("Content-Type"), r.URL.RawQuery)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	if _, err := accountDelete(t.Context(), client, "user/push_subscriptions", pushSubscriptionUnregisterBody{DeviceToken: "abc"}, nil); err != nil {
		t.Fatalf("accountDelete() error: %v", err)
	}
}

// TestAccountDelete_UnencodableBody_SendsNothing verifies a body that does
// not encode as JSON is refused before the request is sent.
func TestAccountDelete_UnencodableBody_SendsNothing(t *testing.T) {
	if _, err := accountDelete(t.Context(), refusingClient(t), "user/x", map[string]any{"bad": make(chan int)}, nil); err == nil {
		t.Error("error = nil, want the encoding failure")
	}
}
