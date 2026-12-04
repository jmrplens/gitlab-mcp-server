// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

// keep_alive_test.go holds what the binary puts on the wire while a tool call
// waits on GitLab and has nothing to report. Up to go-sdk v1.8.0 that was not
// a byte, its response headers included, until the result; go-sdk v1.9.0
// keeps a streamed POST alive itself
// (https://github.com/modelcontextprotocol/go-sdk/pull/1477), and the server
// hands it the interval of its own heartbeat.
package httpe2e

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// silentCallHold is how long the stand-in GitLab holds the read: longer than
// the server's 25-second keep-alive interval, so the stream has to carry a
// keep-alive before its result, and shorter than the sixty seconds of nginx's
// default proxy_read_timeout that the keep-alive is for.
const silentCallHold = 35 * time.Second

// sdkKeepAliveLine is the first line of the comment go-sdk writes to keep a
// streamed POST alive, ":\n\n"; the server's own heartbeat, which keeps the
// other streams alive, writes ": keep-alive" instead.
const sdkKeepAliveLine = ":\n"

// TestSSE_ASilentToolCall_IsKeptAliveBeforeItsResult measures, against the
// binary, a streamed POST whose tool call waits on GitLab with no progress
// token and so sends nothing before its result.
//
// Behind nginx's default proxy_read_timeout of sixty seconds a call silent for
// longer is cut, and before go-sdk v1.9.0 the client waited for headers rather
// than for an event. The response now commits with go-sdk's keep-alive comment
// after the server's interval of silence, while GitLab still holds the read,
// and carries the result after it; it carries no heartbeat of the server's
// own, since the POST stream is the SDK's to keep alive. Both revisions a
// client can send a tool call in are asked, since the stream is the SDK's
// either way.
func TestSSE_ASilentToolCall_IsKeptAliveBeforeItsResult(t *testing.T) {
	t.Parallel()

	for _, revision := range []struct {
		name   string
		body   string
		header map[string]string
	}{
		{
			name: "2026-07-28",
			body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"gitlab_execute_action",` +
				`"arguments":{"action":"project.get","params":{"project_id":"1"}},` +
				`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`,
			header: map[string]string{
				"Mcp-Protocol-Version": protocolVersion,
				"Mcp-Method":           "tools/call",
				"Mcp-Name":             "gitlab_execute_action",
				"Mcp-Param-Action":     "project.get",
			},
		},
		{
			name: "2025-06-18",
			body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"gitlab_execute_action",` +
				`"arguments":{"action":"project.get","params":{"project_id":"1"}}}}`,
			header: map[string]string{"Mcp-Protocol-Version": "2025-06-18"},
		},
	} {
		t.Run(revision.name, func(t *testing.T) {
			t.Parallel()
			assertSilentCallKeptAlive(t, revision.body, revision.header)
		})
	}
}

// assertSilentCallKeptAlive sends body with header as a tool call GitLab holds
// for silentCallHold, and fails unless the response's headers arrived while it
// was held, its stream opened with go-sdk's keep-alive comment, and it then
// carried the result and no heartbeat of the server's own.
func assertSilentCallKeptAlive(t *testing.T, body string, header map[string]string) {
	t.Helper()
	gitlab := startHoldingProjectsGitLab(t)
	srv := startServer(t, nil, "--gitlab-url="+gitlab.url)

	ctx, cancel := context.WithTimeout(t.Context(), silentCallHold+time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.baseURL+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", acceptHeader)
	req.Header.Set("PRIVATE-TOKEN", "glpat-silent")
	for name, value := range header {
		req.Header.Set(name, value)
	}

	sent := time.Now()
	release := time.AfterFunc(silentCallHold, gitlab.release)
	defer release.Stop()
	resp, err := srv.httpClient().Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()
	headersAfter := time.Since(sent)
	t.Logf("headers after %v, GitLab held for %v", headersAfter.Round(time.Millisecond), silentCallHold)
	if headersAfter >= silentCallHold {
		t.Errorf("the response headers arrived after %v, once GitLab let the call go at %v: nothing kept the silent call's stream alive",
			headersAfter.Round(time.Millisecond), silentCallHold)
	}

	reader := bufio.NewReader(resp.Body)
	first, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("reading the stream: %v", err)
	}
	if first != sdkKeepAliveLine {
		t.Errorf("the stream's first line is %q, want go-sdk's keep-alive comment %q", first, sdkKeepAliveLine)
	}
	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("reading the stream: %v", err)
	}
	if !strings.Contains(string(rest), "event: message\n") {
		t.Errorf("the stream after the keep-alive is %q, want the result's event", rest)
	}
	if strings.Contains(string(rest), ": keep-alive") {
		t.Errorf("the stream after the keep-alive is %q, which carries the server's own heartbeat beside go-sdk's", rest)
	}
}
