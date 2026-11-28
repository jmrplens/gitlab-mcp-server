// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/mcpotel"
)

// reregisterTestTimeout bounds the waits for a re-registration to reach or leave
// its window. A re-registration rebuilds the whole individual catalog, which is a
// few seconds normally but far longer under the race detector on a loaded host,
// so the bound is generous: it is only ever reached when something is genuinely
// stuck, and a healthy run leaves it in a fraction of the time.
const reregisterTestTimeout = 4 * time.Minute

// writeRecordingClient is a mock GitLab whose backend records every mutating
// request, so a test can tell whether a write handler ran. A create that reaches
// it is answered 201 with a minimal issue, so the handler runs to the end and the
// record proves the write was actually sent, not merely attempted.
type writeRecordingClient struct {
	writes atomic.Int64
	wrote  chan struct{}
}

// newWriteRecordingClient builds a GitLab client pointed at a backend that records
// mutating requests, and returns the client and the recorder.
func newWriteRecordingClient(t *testing.T) (*gitlabclient.Client, *writeRecordingClient) {
	t.Helper()
	rec := &writeRecordingClient{wrote: make(chan struct{}, 64)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/version" {
			w.Header().Set(hdrContentType, mimeJSON)
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "16.0.0", "revision": "test"})
			return
		}
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			rec.writes.Add(1)
			select {
			case rec.wrote <- struct{}{}:
			default:
			}
			w.Header().Set(hdrContentType, mimeJSON)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 1, "iid": 1, "title": "x", "web_url": srvURL(r)})
			return
		}
		w.Header().Set(hdrContentType, mimeJSON)
		_ = json.NewEncoder(w).Encode([]any{})
	}))
	t.Cleanup(srv.Close)

	client, err := gitlabclient.NewClient(&config.Config{GitLabURL: srv.URL, GitLabToken: testToken})
	if err != nil {
		t.Fatalf("new recording client: %v", err)
	}
	return client, rec
}

// srvURL echoes the request's own URL back as a web_url, so the answer is a
// plausible issue without the test having to know the backend's address.
func srvURL(r *http.Request) string { return "http://example.invalid" + r.URL.Path }

// newModeShell builds a ready individual-surface shell at tier with the recording
// client, under the read-only or safe-mode switch the caller sets through mutate.
func newModeShell(t *testing.T, tier edition.Tier, mutate func(*config.ServerConfig)) (*writeRecordingClient, *config.ServerConfig, *serverShell) {
	t.Helper()
	client, rec := newWriteRecordingClient(t)
	client.SetTier(tier)
	serverCfg := &config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual, Tier: tier}
	if mutate != nil {
		mutate(serverCfg)
	}
	shell, err := newServerShell(t.Context(), client, serverCfg, withTransport(mcpotel.TransportPipe))
	if err != nil {
		t.Fatalf("newServerShell: %v", err)
	}
	if regErr := shell.register(t.Context()); regErr != nil {
		t.Fatalf("register: %v", regErr)
	}
	shell.gate.markReady()
	return rec, serverCfg, shell
}

// connectGatedSession connects an in-memory client whose requests are subject to
// the readiness gate, as a real stdio client's are ([withReadinessGate]). The
// swap guard applies only to such a connection, so a test proving it must use one.
func connectGatedSession(t *testing.T, server *mcp.Server) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(withReadinessGate(ctx), st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "gated-client", Version: "1"}, nil)
	session, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// swapBeforeApply installs a barrier at the raw-surface window of registerToolSurface
// (after the write handlers are registered raw, before toolvisibility.Apply removes
// or wraps them). It returns a channel closed when the window opens and a function
// to release it, and restores the seam on cleanup.
func swapBeforeApply(t *testing.T) (opened <-chan struct{}, release func()) {
	t.Helper()
	open := make(chan struct{})
	rel := make(chan struct{})
	var once atomic.Bool
	previous := beforeToolVisibilityApply
	beforeToolVisibilityApply = func() {
		// Only the first (re-registration) pass is held; any later pass runs free.
		if once.CompareAndSwap(false, true) {
			close(open)
			<-rel
		}
	}
	t.Cleanup(func() { beforeToolVisibilityApply = previous })
	return open, func() { close(rel) }
}

// TestReregister_WriteBypass_IsImpossibleDuringTheSwapWindow is test (1) of issue
// 1822's P1: while a tier re-registration has the individual surface rebuilt raw
// (the write handlers added but not yet removed by read-only or wrapped by safe
// mode), a concurrent tools/call to a write action must never execute an
// unfiltered handler, so no write ever reaches GitLab.
//
// Without the swap lock a go-sdk tools/call resolves the raw gitlab_issue_create
// handler and runs it ([mcp.Server.callTool] runs the handler without the lock it
// resolved under), and the recorded write count is non-zero; with it, the call is
// held until the surface is whole and resolves the filtered handler, so the count
// stays zero.
func TestReregister_WriteBypass_IsImpossibleDuringTheSwapWindow(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*config.ServerConfig)
	}{
		{"read-only", func(c *config.ServerConfig) { c.ReadOnly = true }},
		{"safe-mode", func(c *config.ServerConfig) { c.SafeMode = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, serverCfg, shell := newModeShell(t, edition.Free, tc.mutate)
			session := connectGatedSession(t, shell.server)

			opened, release := swapBeforeApply(t)

			// Run the re-registration; it will block at the raw-surface window.
			serverCfg.Tier = edition.Ultimate
			reregisterDone := make(chan error, 1)
			go func() { reregisterDone <- shell.reregister(context.Background()) }()

			select {
			case <-opened:
			case <-time.After(reregisterTestTimeout):
				release()
				t.Fatal("the re-registration never reached the raw-surface window")
			}

			// Fire the write while the raw handler is present. On a bug it runs
			// and records a write; with the fix it is held at the swap lock.
			callDone := make(chan struct{})
			go func() {
				defer close(callDone)
				_, _ = session.CallTool(context.Background(), &mcp.CallToolParams{
					Name:      "gitlab_issue_create",
					Arguments: map[string]any{"project_id": "123", "title": "should-never-be-created"},
				})
			}()

			// A raw handler would reach the backend near-instantly; the fix holds
			// the call, so nothing reaches the backend in this window.
			select {
			case <-rec.wrote:
				release()
				t.Fatal("a write reached GitLab during the re-registration window: an unfiltered handler executed")
			case <-callDone:
				release()
				t.Fatal("the write call completed during the swap window; it must be held until the surface is whole")
			case <-time.After(500 * time.Millisecond):
			}

			// Let the re-registration finish; the held call then resolves the
			// finished, filtered surface.
			release()
			if err := <-reregisterDone; err != nil {
				t.Fatalf("reregister: %v", err)
			}
			select {
			case <-callDone:
			case <-time.After(reregisterTestTimeout):
				t.Fatal("the held write call never resolved after the swap")
			}

			if n := rec.writes.Load(); n != 0 {
				t.Errorf("%d write(s) reached GitLab; want 0 (no unfiltered write handler may run during a re-registration)", n)
			}
		})
	}
}

// TestReregister_ReAddedTool_CarriesTheFinalizedSchema is test (2): a tool the
// tier move re-adds carries the same finalized input schema a startup-finalized
// tool does: additionalProperties:false and the page/per_page bounds, byte for
// byte.
//
// The finalization is baked at build time by the catalog projection (every
// action's served input schema is locked down and its pagination bounded when
// the catalog is assembled, not only by the first-tools/list middlewares), so a
// tier re-registration, which rebuilds the surface from that same catalog,
// re-adds finalized schemas by construction. This guards that invariant against a
// regression that moved finalization to the runtime middleware alone, where the
// sync.Once spent at startup would leave a re-added tool raw; and, with the swap
// lock, that a tools/list never reads a tool before its schema is in place.
func TestReregister_ReAddedTool_CarriesTheFinalizedSchema(t *testing.T) {
	const toolName = "gitlab_issue_list"

	// A server started directly at Ultimate: its gitlab_issue_list is finalized
	// at startup.
	_, _, startupShell := newReadyTierShell(t, edition.Ultimate)
	startup := toolSchema(t, startupShell, toolName)

	// A server started at Free and re-registered to Ultimate: its gitlab_issue_list
	// is re-added by the move.
	_, serverCfg, movedShell := newReadyTierShell(t, edition.Free)
	serverCfg.Tier = edition.Ultimate
	if err := movedShell.reregister(t.Context()); err != nil {
		t.Fatalf("reregister: %v", err)
	}
	moved := toolSchema(t, movedShell, toolName)

	assertFinalizedSchema(t, "re-added", moved)
	assertFinalizedSchema(t, "startup", startup)
	if !reflect.DeepEqual(startup, moved) {
		t.Errorf("the re-added %s input schema differs from the startup-finalized one\nstartup: %#v\nmoved:   %#v", toolName, startup, moved)
	}
}

// toolSchema returns the input schema shell's server serves for toolName, rendered
// as a map the way a client reads it.
func toolSchema(t *testing.T, shell *serverShell, toolName string) map[string]any {
	t.Helper()
	tools, err := listRegisteredToolsForInspection(shell.server, "schema-test")
	if err != nil {
		t.Fatalf("list registered tools: %v", err)
	}
	for _, tool := range tools {
		if tool.Name != toolName {
			continue
		}
		raw, marshalErr := json.Marshal(tool.InputSchema)
		if marshalErr != nil {
			t.Fatalf("marshal %s schema: %v", toolName, marshalErr)
		}
		var m map[string]any
		if unmarshalErr := json.Unmarshal(raw, &m); unmarshalErr != nil {
			t.Fatalf("unmarshal %s schema: %v", toolName, unmarshalErr)
		}
		return m
	}
	t.Fatalf("tool %q is not registered", toolName)
	return nil
}

// assertFinalizedSchema checks that schema carries the lockdown and pagination
// finalization: additionalProperties:false at the root and the per_page/page
// numeric bounds.
func assertFinalizedSchema(t *testing.T, label string, schema map[string]any) {
	t.Helper()
	if ap, ok := schema["additionalProperties"]; !ok || ap != false {
		t.Errorf("%s schema: additionalProperties = %v (ok=%v); want false", label, schema["additionalProperties"], ok)
	}
	props, _ := schema["properties"].(map[string]any)
	if props == nil {
		t.Fatalf("%s schema carries no properties: %#v", label, schema)
	}
	perPage, _ := props["per_page"].(map[string]any)
	if perPage == nil {
		t.Fatalf("%s schema carries no per_page property: %#v", label, props)
	}
	if perPage["maximum"] != float64(100) {
		t.Errorf("%s schema: per_page.maximum = %v; want 100", label, perPage["maximum"])
	}
	if perPage["minimum"] != float64(1) {
		t.Errorf("%s schema: per_page.minimum = %v; want 1", label, perPage["minimum"])
	}
	if page, ok := props["page"].(map[string]any); ok {
		if page["minimum"] != float64(1) {
			t.Errorf("%s schema: page.minimum = %v; want 1", label, page["minimum"])
		}
	}
}

// TestReregister_ToolsList_NeverObservesAHalfBuiltSurface is test (3): a
// tools/list that arrives while a re-registration has the surface half-replaced
// must never return it. Under read-only the raw window carries the write tools
// the finished surface does not, so a list that observed the window would show
// gitlab_issue_create; with the swap lock the list is held and returns the
// finished, filtered surface, never empty and never carrying a write.
func TestReregister_ToolsList_NeverObservesAHalfBuiltSurface(t *testing.T) {
	_, serverCfg, shell := newModeShell(t, edition.Free, func(c *config.ServerConfig) { c.ReadOnly = true })
	session := connectGatedSession(t, shell.server)

	opened, release := swapBeforeApply(t)

	serverCfg.Tier = edition.Ultimate
	reregisterDone := make(chan error, 1)
	go func() { reregisterDone <- shell.reregister(context.Background()) }()

	select {
	case <-opened:
	case <-time.After(reregisterTestTimeout):
		release()
		t.Fatal("the re-registration never reached the raw-surface window")
	}

	type listResult struct {
		names map[string]bool
		err   error
	}
	listDone := make(chan listResult, 1)
	go func() {
		res, err := session.ListTools(context.Background(), nil)
		names := map[string]bool{}
		if res != nil {
			for _, tool := range res.Tools {
				names[tool.Name] = true
			}
		}
		listDone <- listResult{names: names, err: err}
	}()

	// A list that returns while the window is open observed the half-built
	// surface; the fix holds it.
	select {
	case r := <-listDone:
		release()
		t.Fatalf("tools/list returned during the swap window with %d tools (err=%v); it observed the half-built surface", len(r.names), r.err)
	case <-time.After(500 * time.Millisecond):
	}

	release()
	if err := <-reregisterDone; err != nil {
		t.Fatalf("reregister: %v", err)
	}

	var got listResult
	select {
	case got = <-listDone:
	case <-time.After(reregisterTestTimeout):
		t.Fatal("the held tools/list never returned after the swap")
	}
	if got.err != nil {
		t.Fatalf("tools/list after the swap: %v", got.err)
	}
	if len(got.names) == 0 {
		t.Fatal("tools/list returned an empty surface after the swap")
	}
	if got.names["gitlab_issue_create"] {
		t.Error("tools/list returned a write tool under read-only; it observed the raw surface, not the filtered one")
	}
	if !got.names["gitlab_issue_list"] {
		t.Error("tools/list is missing a read tool the finished surface carries")
	}
}

// TestReadinessGate_SwapGuard_DecidesPerMethod drives the gate's middleware
// directly to pin which methods it holds against a swap: a surface-dependent one
// (tools/call) takes the swap read-lock, a long-lived or non-surface one
// (subscriptions/listen) does not, an exempt one (ping) and a request off an
// ungated connection skip the gate entirely. Driving the middleware rather than a
// server keeps the decision observable and both sides of the swap-guard branch
// covered.
func TestReadinessGate_SwapGuard_DecidesPerMethod(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		gated   bool
		guarded bool // whether the method is one a swap holds back
	}{
		{"surface call is guarded", "tools/call", true, true},
		{"surface list is guarded", "tools/list", true, true},
		{"listen is not guarded", "subscriptions/listen", true, false},
		{"exempt ping skips the gate", "ping", true, false},
		{"ungated connection skips the gate", "tools/call", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gate := newReadinessGate(t.Context())
			gate.markReady()

			var called atomic.Bool
			handler := gate.middleware()(func(context.Context, string, mcp.Request) (mcp.Result, error) {
				called.Store(true)
				return &mcp.CallToolResult{}, nil
			})

			ctx := t.Context()
			if tc.gated {
				ctx = withReadinessGate(ctx)
			}

			// Hold the swap. A guarded method's read-lock would block on it, so
			// the call runs on its own goroutine and we assert whether it got
			// through while the swap is held.
			endSwap := gate.beginSwap()
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = handler(ctx, tc.method, nil)
			}()

			if tc.guarded {
				select {
				case <-done:
					endSwap()
					t.Fatal("a swap-guarded method returned while a swap was held; it was not gated")
				case <-time.After(200 * time.Millisecond):
				}
				endSwap()
				<-done
				if !called.Load() {
					t.Error("the guarded method never reached the handler after the swap ended")
				}
				return
			}

			select {
			case <-done:
			case <-time.After(5 * time.Second):
				endSwap()
				t.Fatal("a non-guarded method was blocked by a held swap")
			}
			endSwap()
			if !called.Load() {
				t.Error("the non-guarded method never reached the handler")
			}
		})
	}
}

// TestBeginSwap_DoesNotBlockInternalInspection pins that the server's own
// inspection listings are never held by a swap in progress: they travel
// connections the readiness gate was not marked for, so the re-registration can
// list its own tools while it holds the swap lock without deadlocking.
func TestBeginSwap_DoesNotBlockInternalInspection(t *testing.T) {
	_, _, shell := newReadyTierShell(t, edition.Free)

	endSwap := shell.gate.beginSwap()
	defer endSwap()

	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := listRegisteredToolsForInspection(shell.server, "inspection-under-swap"); err != nil {
			t.Errorf("internal inspection under a held swap failed: %v", err)
		}
	}()
	select {
	case <-done:
	case <-time.After(reregisterTestTimeout):
		t.Fatal("an internal inspection listing was blocked by a held swap; the rebuild would deadlock on its own listings")
	}
}
