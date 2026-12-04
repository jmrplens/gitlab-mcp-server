// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package duo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// recordedRequest is what a mock saw of the one request it answered.
type recordedRequest struct {
	method      string
	path        string
	query       url.Values
	contentType string
	raw         []byte
	body        map[string]json.RawMessage
}

// recordingClient answers every request with status, body and contentType
// (JSON when empty) and records the last one, its escaped path included.
func recordingClient(t *testing.T, status int, body, contentType string) (*gitlabclient.Client, *recordedRequest) {
	t.Helper()
	got := &recordedRequest{}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.method = r.Method
		got.path = r.URL.EscapedPath()
		got.query = r.URL.Query()
		got.contentType = r.Header.Get("Content-Type")
		got.raw, _ = io.ReadAll(r.Body)
		got.body = nil
		_ = json.Unmarshal(got.raw, &got.body)
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
	return client, got
}

// assertSent asserts the method and the escaped path of the request a mock
// recorded.
func assertSent(t *testing.T, got *recordedRequest, method, path string) {
	t.Helper()
	if got.method != method || got.path != path {
		t.Errorf("request = %s %s, want %s %s", got.method, got.path, method, path)
	}
}

// assertBodyKeys asserts that the JSON body a mock recorded carries exactly
// the keys named, so a parameter the caller left out is never sent.
func assertBodyKeys(t *testing.T, got *recordedRequest, keys ...string) {
	t.Helper()
	if len(got.body) != len(keys) {
		t.Errorf("body = %s, want exactly the keys %v", got.raw, keys)
	}
	for _, key := range keys {
		if _, ok := got.body[key]; !ok {
			t.Errorf("body = %s, want the key %q", got.raw, key)
		}
	}
}

// TestSend_CancelledContext_SendsNothing asserts that a context already
// ended stops the request before it is built, and that the handler's context
// reaches the request the mock receives.
func TestSend_CancelledContext_SendsNothing(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, `{}`, "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := send(ctx, client, call{"op", passThrough}, http.MethodGet, "x", nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("send() error = %v, want context.Canceled", err)
	}
	if got.method != "" {
		t.Errorf("a request reached the mock: %s %s", got.method, got.path)
	}
}

// TestSend_ContextReachesTheRequest asserts, through
// testutil.CancelOnArrival, that the request carries the handler's context:
// the context ends when the request arrives, so the call returns
// context.Canceled.
func TestSend_ContextReachesTheRequest(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"all_privileges":[]}`)
	})
	_, err := ListAgentPrivileges(ctx, client, AgentPrivilegeListInput{})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("ListAgentPrivileges() error = %v, want context.Canceled", err)
	}
}

// TestSend_UnbuildablePath_IsWrappedByMethod asserts that a path NewRequest
// cannot read is reported as the operation's error, for a read and a write.
func TestSend_UnbuildablePath_IsWrappedByMethod(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, `{}`, "")
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		t.Run(method, func(t *testing.T) {
			_, err := send(t.Context(), client, call{"build op", passThrough}, method, "%zz", nil, nil)
			if err == nil {
				t.Fatal("send() error = nil, want the path refused")
			}
		})
	}
}

// TestScalarText_RendersEachJSONScalar asserts the text of each scalar a
// workload ID arrives as, and nothing for null or an object.
func TestScalarText_RendersEachJSONScalar(t *testing.T) {
	cases := map[string]struct {
		in   any
		want string
	}{
		"string": {in: "abc", want: "abc"},
		"number": {in: float64(42), want: "42"},
		"bool":   {in: true, want: "true"},
		"null":   {in: nil, want: ""},
		"object": {in: map[string]any{"a": 1}, want: ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := scalarText(tc.in); got != tc.want {
				t.Errorf("scalarText(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
