// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// recordedRequest is what a mock saw of the last request it answered, and how
// many it answered.
type recordedRequest struct {
	method string
	path   string
	query  url.Values
	body   map[string]any
	calls  atomic.Int32
}

// recordingClient answers every request with status and body and records the
// last one, its escaped path included. A 204 is answered without a body.
func recordingClient(t *testing.T, status int, body string) (*gitlabclient.Client, *recordedRequest) {
	t.Helper()
	got := &recordedRequest{}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.calls.Add(1)
		got.method = r.Method
		got.path = r.URL.EscapedPath()
		got.query = r.URL.Query()
		raw, _ := io.ReadAll(r.Body)
		got.body = nil
		_ = json.Unmarshal(raw, &got.body)
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSONWithPagination(w, status, body, testutil.PaginationHeaders{Page: "2", PerPage: "5", NextPage: "3", PrevPage: "1"})
	}))
	return client, got
}

// routeCase is one action's request: what calling it sends and what the mock
// answers.
type routeCase struct {
	name   string
	call   func(context.Context, *gitlabclient.Client) (any, error)
	status int
	answer string
	method string
	path   string
	body   map[string]any
	query  map[string]string
}

// runRouteCases calls every case against a recording mock and asserts the
// method, the escaped path, the JSON body (none when the case names none)
// and the query parameters the case names.
func runRouteCases(t *testing.T, cases []routeCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status := tc.status
			if status == 0 {
				status = http.StatusOK
			}
			client, got := recordingClient(t, status, tc.answer)
			if _, err := tc.call(t.Context(), client); err != nil {
				t.Fatalf("call error: %v", err)
			}
			assertSent(t, got, tc)
		})
	}
}

// assertSent holds the request a mock recorded to the case's method, path,
// body and query parameters.
func assertSent(t *testing.T, got *recordedRequest, tc routeCase) {
	t.Helper()
	if got.method != tc.method || got.path != tc.path {
		t.Errorf("sent %s %s, want %s %s", got.method, got.path, tc.method, tc.path)
	}
	if tc.body == nil && len(got.body) != 0 {
		t.Errorf("body = %v, want none", got.body)
	}
	if tc.body != nil && !reflect.DeepEqual(got.body, tc.body) {
		t.Errorf("body = %v, want %v", got.body, tc.body)
	}
	for key, want := range tc.query {
		if value := got.query.Get(key); value != want {
			t.Errorf("query %s = %q, want %q", key, value, want)
		}
	}
}

// refusalCase is a call the handler refuses before it sends anything.
type refusalCase struct {
	name string
	call func(context.Context, *gitlabclient.Client) error
	want string
}

// runRefusalCases asserts that every case is refused with an error naming
// want and that no request reached the mock.
func runRefusalCases(t *testing.T, cases []refusalCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, got := recordingClient(t, http.StatusOK, `{}`)
			err := tc.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
			if calls := got.calls.Load(); calls != 0 {
				t.Errorf("%d requests sent, want none", calls)
			}
		})
	}
}

// ignore drops a handler's output, for a refusal case.
func ignore[T any](_ T, err error) error { return err }

// TestRefusal_StatusAndKind_NamesWhatTheCallerCanDo asserts that each GitLab
// refusal is wrapped with the hint that fits it, and that any other error
// keeps GitLab's words, a read's classified and a write's with its message.
func TestRefusal_StatusAndKind_NamesWhatTheCallerCanDo(t *testing.T) {
	cases := []struct {
		name   string
		status int
		write  bool
		want   string
	}{
		{name: "not found", status: http.StatusNotFound, want: "dependency proxy"},
		{name: "unauthorized", status: http.StatusUnauthorized, want: "feature flag"},
		{name: "forbidden", status: http.StatusForbidden, want: "Maintainer or Owner"},
		{name: "bad request", status: http.StatusBadRequest, want: "top-level groups only"},
		{name: "server error read", status: http.StatusInternalServerError, want: "list"},
		{name: "server error write", status: http.StatusInternalServerError, write: true, want: "boom"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := recordingClient(t, tc.status, `{"message":"boom"}`)
			_, err := send(t.Context(), client, http.MethodGet, "groups/g/-/virtual_registries/container/registries", nil, nil)
			if err == nil {
				t.Fatal("send() error = nil, want the refusal")
			}
			wrapped := refusal("list", err, tc.write)
			if !strings.Contains(wrapped.Error(), tc.want) {
				t.Errorf("refusal() = %v, want one naming %q", wrapped, tc.want)
			}
		})
	}
}

// TestRefusal_Cancellation_IsReturnedAsItIs asserts that a cancelled or
// expired context reaches the caller unwrapped, so errors.Is holds.
func TestRefusal_Cancellation_IsReturnedAsItIs(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			if got := refusal("op", cause, true); !errors.Is(got, cause) || got.Error() != cause.Error() {
				t.Errorf("refusal(%v) = %v, want it unwrapped", cause, got)
			}
		})
	}
}

// TestSend_CancelledContext_SendsNothing asserts that a context cancelled
// before the call stops it before any request is built.
func TestSend_CancelledContext_SendsNothing(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, `{}`)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := send(ctx, client, http.MethodGet, "groups/g/-/virtual_registries/cleanup/policy", nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("send() error = %v, want context.Canceled", err)
	}
	if calls := got.calls.Load(); calls != 0 {
		t.Errorf("%d requests sent, want none", calls)
	}
}

// TestSend_UnbuildableRequest_IsAnError asserts that a request client-go
// cannot build, here a body it cannot encode, is an error before anything
// is sent.
func TestSend_UnbuildableRequest_IsAnError(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, `{}`)
	if _, err := send(t.Context(), client, http.MethodPost, "groups/g/-/virtual_registries/cleanup/policy", map[string]any{"x": make(chan int)}, nil); err == nil {
		t.Error("send() error = nil, want the encoding failure")
	}
	if calls := got.calls.Load(); calls != 0 {
		t.Errorf("%d requests sent, want none", calls)
	}
}

// TestSend_EveryAction_CarriesTheCallersContext calls one action of each
// helper shape under testutil.CancelOnArrival, whose context ends when the
// first request reaches the mock, and asserts each returns the cancellation:
// the request it sent carried the caller's context.
func TestSend_EveryAction_CarriesTheCallersContext(t *testing.T) {
	cases := map[string]func(context.Context, *gitlabclient.Client) error{
		"read": func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(GetContainerRegistry(ctx, c, RegistryInput{RegistryID: 1}))
		},
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(ListMavenUpstreams(ctx, c, UpstreamListInput{GroupID: "g"}))
		},
		"write": func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(CreateNpmRegistry(ctx, c, RegistryCreateInput{GroupID: "g", Name: "n"}))
		},
		"delete": func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteMavenCacheEntry(ctx, c, CacheEntryInput{CacheEntryID: "MSAy"})
		},
		"download": func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(DownloadMavenFile(ctx, c, MavenDownloadInput{RegistryID: 1, Path: "a/b.pom"}))
		},
	}
	for name, call := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestCheckCredentials_OneWithoutTheOther_IsRefused asserts the pairing
// GitLab's all_or_none_of demands of a username and a password.
func TestCheckCredentials_OneWithoutTheOther_IsRefused(t *testing.T) {
	cases := []struct {
		name, username, password string
		refused                  bool
	}{
		{name: "neither"},
		{name: "both", username: "u", password: "p"},
		{name: "username alone", username: "u", refused: true},
		{name: "password alone", password: "p", refused: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkCredentials("op", tc.username, tc.password); (err != nil) != tc.refused {
				t.Errorf("checkCredentials() = %v, want refused %t", err, tc.refused)
			}
		})
	}
}

// TestGroupScope_PathWithSlash_IsOneSegment asserts that a group path is
// escaped as the one segment the route takes.
func TestGroupScope_PathWithSlash_IsOneSegment(t *testing.T) {
	if got := groupScope(toolutil.StringOrInt("top/sub")); got != "top%2Fsub" {
		t.Errorf("groupScope() = %q, want top%%2Fsub", got)
	}
}
