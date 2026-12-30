// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/mcpotel"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tenancy"
)

// newReadyTierShell builds a ready individual-surface shell registered for tier
// on an Enterprise Edition build, with the client's tier set to match, as a
// stdio start leaves it.
func newReadyTierShell(t *testing.T, tier edition.Tier) (*gitlabclient.Client, *config.ServerConfig, *serverShell) {
	t.Helper()
	client := newMockGitLabClient(t)
	client.SetTier(tier)
	serverCfg := &config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual, Tier: tier, Build: edition.BuildEnterprise}
	shell, err := newServerShell(t.Context(), client, serverCfg, withTransport(mcpotel.TransportPipe))
	if err != nil {
		t.Fatalf("newServerShell: %v", err)
	}
	if regErr := shell.register(t.Context()); regErr != nil {
		t.Fatalf("register: %v", regErr)
	}
	shell.gate.markReady()
	return client, serverCfg, shell
}

// registeredToolNames lists the tools the shell's server registers.
func registeredToolNames(t *testing.T, shell *serverShell) map[string]bool {
	t.Helper()
	tools, err := listRegisteredToolsForInspection(shell.server, "tier-test")
	if err != nil {
		t.Fatalf("list registered tools: %v", err)
	}
	names := make(map[string]bool, len(tools))
	for _, tool := range tools {
		names[tool.Name] = true
	}
	return names
}

// TestReregister_RaisesTheToolSurfaceInPlace verifies that re-registering after
// the configuration's tier is raised adds the higher tier's tools to the live
// server without rebuilding it (issue 1822).
func TestReregister_RaisesTheToolSurfaceInPlace(t *testing.T) {
	_, serverCfg, shell := newReadyTierShell(t, edition.Free)
	free := registeredToolNames(t, shell)

	serverCfg.Tier = edition.Ultimate
	if err := shell.reregister(t.Context()); err != nil {
		t.Fatalf("reregister: %v", err)
	}
	ultimate := registeredToolNames(t, shell)

	if len(ultimate) <= len(free) {
		t.Fatalf("Ultimate registered %d tools, Free %d; want more at Ultimate", len(ultimate), len(free))
	}
	// Every Free tool is still registered, and the move added at least one the
	// Free surface did not carry.
	for name := range free {
		if !ultimate[name] {
			t.Errorf("tool %q present at Free is missing after the move to Ultimate", name)
		}
	}
}

// TestReregister_LowersTheToolSurfaceInPlace verifies that a downgrade removes
// the tools the higher tier carried that the lower one does not, leaving no
// stale tool registered (issue 1822).
func TestReregister_LowersTheToolSurfaceInPlace(t *testing.T) {
	_, serverCfg, shell := newReadyTierShell(t, edition.Ultimate)
	ultimate := registeredToolNames(t, shell)

	serverCfg.Tier = edition.Free
	if err := shell.reregister(t.Context()); err != nil {
		t.Fatalf("reregister: %v", err)
	}
	free := registeredToolNames(t, shell)

	if len(free) >= len(ultimate) {
		t.Fatalf("Free registered %d tools, Ultimate %d; want fewer at Free", len(free), len(ultimate))
	}
	// No Free tool was dropped, and no tool survives that Free does not carry.
	for name := range free {
		if !ultimate[name] {
			t.Errorf("tool %q appeared at Free but not at Ultimate", name)
		}
	}
}

// TestSettleStdioTier_SameTierAnsweredWhole_ClearsAndStops verifies that a probe
// answering the served tier whole clears the provisional state and ends the
// loop, moving nothing (issue 1822).
func TestSettleStdioTier_SameTierAnsweredWhole_ClearsAndStops(t *testing.T) {
	client, serverCfg, shell := newReadyTierShell(t, edition.Free)

	got := gitlabclient.TierResolution{Tier: edition.Free, Answered: true, Build: edition.BuildEnterprise}
	done, _ := settleStdioTier(t.Context(), client, shell, serverCfg, got, stdioTierRetry)
	if !done {
		t.Error("a tier answered whole did not end the loop")
	}
	if serverCfg.Tier != edition.Free {
		t.Errorf("the served tier moved to %s on a whole answer that matched it", serverCfg.Tier)
	}
}

// TestSettleStdioTier_ProvisionalNoHigher_KeepsAndAsksAgain verifies that a
// provisional answer no higher than the served tier keeps it and schedules the
// next ask twice as far away (issue 1822).
func TestSettleStdioTier_ProvisionalNoHigher_KeepsAndAsksAgain(t *testing.T) {
	client, serverCfg, shell := newReadyTierShell(t, edition.Free)

	got := gitlabclient.TierResolution{Tier: edition.Free, Provisional: true, Unresolved: []string{"license"}, Build: edition.BuildEnterprise}
	wait := 2 * time.Minute
	done, next := settleStdioTier(t.Context(), client, shell, serverCfg, got, wait)
	if done {
		t.Error("a provisional answer no higher ended the loop; want it kept and asked again")
	}
	if serverCfg.Tier != edition.Free {
		t.Errorf("the served tier moved to %s on a provisional answer no higher", serverCfg.Tier)
	}
	if want := stdioTierRedetectDelay(wait); next != want {
		t.Errorf("next ask in %s, want %s (doubled from the last wait)", next, want)
	}
}

// TestStdioTierRedetectDelay_DoublesUntilTheCeiling pins the schedule the pool
// and stdio share: the wait doubles and is capped at TierProvisionalRetryMax
// (register row AUT-010).
func TestStdioTierRedetectDelay_DoublesUntilTheCeiling(t *testing.T) {
	if got := stdioTierRedetectDelay(tenancy.TierProvisionalRetry); got != 2*tenancy.TierProvisionalRetry {
		t.Errorf("one minute doubles to %s, want %s", got, 2*tenancy.TierProvisionalRetry)
	}
	if got := stdioTierRedetectDelay(tenancy.TierProvisionalRetryMax); got != tenancy.TierProvisionalRetryMax {
		t.Errorf("the ceiling doubles to %s, want it capped at %s", got, tenancy.TierProvisionalRetryMax)
	}
	if got := stdioTierRedetectDelay(10 * tenancy.TierProvisionalRetryMax); got != tenancy.TierProvisionalRetryMax {
		t.Errorf("a wait past the ceiling resolves to %s, want %s", got, tenancy.TierProvisionalRetryMax)
	}
}

// TestRefreshStdioTier_HigherTierResolved_MovesCatalogAndNotifies is the done
// criterion of issue 1822: a stdio process on a provisional tier, with GitLab
// answering a higher one, moves the client's tier and the catalog and tells the
// client through a tools list-changed notification.
func TestRefreshStdioTier_HigherTierResolved_MovesCatalogAndNotifies(t *testing.T) {
	client, serverCfg, shell := newReadyTierShell(t, edition.Free)
	free := registeredToolNames(t, shell)

	// Count the tools/list_changed notifications the client receives.
	var notifications atomic.Int64
	changed := make(chan struct{}, 8)
	connectToolChangeCounter(t, shell.server, &notifications, changed)

	// The probe resolves Ultimate whole, which is higher than the served Free.
	t.Cleanup(swapResolveStdioTier(func(*gitlabclient.Client, context.Context, context.Context) gitlabclient.TierResolution {
		return gitlabclient.TierResolution{Tier: edition.Ultimate, Answered: true, Build: edition.BuildEnterprise}
	}))
	t.Cleanup(swapStdioTierRetry(5 * time.Millisecond))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		refreshStdioTier(ctx, client, shell, serverCfg, []string{"license"}, false)
	}()

	// A tier answered whole ends the loop, after the move has set the client's
	// tier and re-registered the catalog.
	select {
	case <-done:
	case <-time.After(90 * time.Second):
		t.Fatal("the loop did not end after the tier was answered whole")
	}
	cancel()

	if serverCfg.Tier != edition.Ultimate {
		t.Errorf("the served tier is %s, want Ultimate", serverCfg.Tier)
	}
	if client.Tier() != edition.Ultimate {
		t.Errorf("the client's tier is %s, want Ultimate", client.Tier())
	}

	ultimate := registeredToolNames(t, shell)
	if len(ultimate) <= len(free) {
		t.Errorf("the catalog did not grow: %d tools at Ultimate, %d at Free", len(ultimate), len(free))
	}

	// The client was told, at least once, that the tool list changed.
	select {
	case <-changed:
	case <-time.After(2 * time.Second):
		t.Fatal("the client received no tools/list_changed notification")
	}
	if notifications.Load() == 0 {
		t.Error("no tools/list_changed notification reached the client")
	}
}

// TestRefreshStdioTier_StaysProvisional_KeepsAskingAndNeverLowers verifies that
// a tier that stays provisional and no higher keeps the loop asking without
// moving the served tier (issue 1822).
func TestRefreshStdioTier_StaysProvisional_KeepsAskingAndNeverLowers(t *testing.T) {
	client, serverCfg, shell := newReadyTierShell(t, edition.Premium)

	var asks atomic.Int64
	t.Cleanup(swapResolveStdioTier(func(*gitlabclient.Client, context.Context, context.Context) gitlabclient.TierResolution {
		asks.Add(1)
		// Free is lower than the served Premium and provisional, so it proves
		// nothing lower: the tier is kept and asked again.
		return gitlabclient.TierResolution{Tier: edition.Free, Provisional: true, Unresolved: []string{"license"}, Build: edition.BuildEnterprise}
	}))
	t.Cleanup(swapStdioTierRetry(5 * time.Millisecond))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		refreshStdioTier(ctx, client, shell, serverCfg, []string{"license"}, false)
	}()

	waitFor(t, func() bool { return asks.Load() >= 2 })
	if serverCfg.Tier != edition.Premium {
		t.Errorf("the served tier moved to %s; a provisional answer no higher must keep it", serverCfg.Tier)
	}
	if client.Tier() != edition.Premium {
		t.Errorf("the client's tier moved to %s; want it kept at Premium", client.Tier())
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop did not end with its context")
	}
}

// TestRefreshStdioTier_NonPositiveRetry_FallsBackToTheRegisterDefault verifies
// that a first-ask wait of zero or less resolves to the register's default, so
// nothing can shorten the schedule below the minute the register fixes (register
// row AUT-010). A context already ended returns the loop before the first ask is
// ever due, so the fallback is exercised without waiting the default out.
func TestRefreshStdioTier_NonPositiveRetry_FallsBackToTheRegisterDefault(t *testing.T) {
	client, serverCfg, shell := newReadyTierShell(t, edition.Free)
	t.Cleanup(swapStdioTierRetry(0))
	t.Cleanup(swapResolveStdioTier(func(*gitlabclient.Client, context.Context, context.Context) gitlabclient.TierResolution {
		t.Error("a probe ran though the context had ended before the first ask fell due")
		return gitlabclient.TierResolution{Tier: edition.Free, Answered: true, Build: edition.BuildEnterprise}
	}))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	refreshStdioTier(ctx, client, shell, serverCfg, []string{"license"}, false)
	if serverCfg.Tier != edition.Free {
		t.Errorf("the served tier moved to %s; an ended loop must move nothing", serverCfg.Tier)
	}
}

// TestSettleStdioTier_LowerTierAnsweredWhole_MovesDownAndStops verifies that a
// probe answering a tier lower than the one served, read whole, moves the
// catalog down and ends the loop: the plan was read and it is lower than the
// steps that answered at the start (issue 1822).
func TestSettleStdioTier_LowerTierAnsweredWhole_MovesDownAndStops(t *testing.T) {
	client, serverCfg, shell := newReadyTierShell(t, edition.Ultimate)

	got := gitlabclient.TierResolution{Tier: edition.Free, Answered: true, Build: edition.BuildEnterprise}
	done, _ := settleStdioTier(t.Context(), client, shell, serverCfg, got, stdioTierRetry)
	if !done {
		t.Error("a lower tier answered whole did not end the loop")
	}
	if serverCfg.Tier != edition.Free {
		t.Errorf("the served tier is %s, want Free after a lower tier was answered whole", serverCfg.Tier)
	}
	if client.Tier() != edition.Free {
		t.Errorf("the client's tier is %s, want Free", client.Tier())
	}
}

// TestSettleStdioTier_HigherTierStaysProvisional_MovesAndKeepsAsking verifies
// that a tier higher than the one served but still provisional moves the catalog
// to it and keeps the loop asking, since nothing read the tier whole (issue
// 1822).
func TestSettleStdioTier_HigherTierStaysProvisional_MovesAndKeepsAsking(t *testing.T) {
	client, serverCfg, shell := newReadyTierShell(t, edition.Free)

	got := gitlabclient.TierResolution{Tier: edition.Ultimate, Provisional: true, Unresolved: []string{"license"}, Build: edition.BuildEnterprise}
	wait := tenancy.TierProvisionalRetry
	done, next := settleStdioTier(t.Context(), client, shell, serverCfg, got, wait)
	if done {
		t.Error("a higher provisional tier ended the loop; want the catalog moved and the tier asked again")
	}
	if serverCfg.Tier != edition.Ultimate {
		t.Errorf("the served tier is %s, want Ultimate moved from the higher provisional answer", serverCfg.Tier)
	}
	if client.Tier() != edition.Ultimate {
		t.Errorf("the client's tier is %s, want Ultimate", client.Tier())
	}
	if want := stdioTierRedetectDelay(wait); next != want {
		t.Errorf("next ask in %s, want %s (doubled from the last wait)", next, want)
	}
}

// TestSettleStdioTier_ReRegistrationFails_KeepsTheTierAndAsksAgain verifies that
// when the re-registration for a resolved higher tier fails, the served tier is
// put back, the loop is not ended, and the next ask is scheduled: a catalog on
// the tier it has is better than none (issue 1822).
func TestSettleStdioTier_ReRegistrationFails_KeepsTheTierAndAsksAgain(t *testing.T) {
	client, serverCfg, shell := newReadyTierShell(t, edition.Free)

	// The first thing the re-registration does is list the tools it must
	// remove; a listing that fails leaves the move unmade.
	replaceRegistrationHook(t, &listRegisteredToolsForInspection, func(_ *mcp.Server, _ string) ([]*mcp.Tool, error) {
		return nil, errors.New("forced inspection failure")
	})

	got := gitlabclient.TierResolution{Tier: edition.Ultimate, Answered: true, Build: edition.BuildEnterprise}
	wait := tenancy.TierProvisionalRetry
	done, next := settleStdioTier(t.Context(), client, shell, serverCfg, got, wait)
	if done {
		t.Error("a failed re-registration ended the loop; want the tier kept and asked again")
	}
	if serverCfg.Tier != edition.Free {
		t.Errorf("the served tier is %s, want Free kept after the re-registration failed", serverCfg.Tier)
	}
	if client.Tier() != edition.Free {
		t.Errorf("the client's tier is %s, want Free kept", client.Tier())
	}
	if want := stdioTierRedetectDelay(wait); next != want {
		t.Errorf("next ask in %s, want %s", next, want)
	}
}

// connectToolChangeCounter connects a listening client whose tool list-changed
// handler counts each notification and signals changed.
func connectToolChangeCounter(t *testing.T, server *mcp.Server, count *atomic.Int64, changed chan<- struct{}) {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "tier-change-client", Version: "1"}, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {
			count.Add(1)
			select {
			case changed <- struct{}{}:
			default:
			}
		},
	})
	session, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
}

// swapResolveStdioTier replaces resolveStdioTier and returns a restore.
func swapResolveStdioTier(fn func(*gitlabclient.Client, context.Context, context.Context) gitlabclient.TierResolution) func() {
	previous := resolveStdioTier
	resolveStdioTier = fn
	return func() { resolveStdioTier = previous }
}

// swapStdioTierRetry replaces stdioTierRetry and returns a restore.
func swapStdioTierRetry(d time.Duration) func() {
	previous := stdioTierRetry
	stdioTierRetry = d
	return func() { stdioTierRetry = previous }
}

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
			writeJSON(t, w, map[string]string{"version": "16.0.0", "revision": "test"})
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
			writeJSON(t, w, map[string]any{"id": 1, "iid": 1, "title": "x", "web_url": srvURL(r)})
			return
		}
		w.Header().Set(hdrContentType, mimeJSON)
		writeJSON(t, w, []any{})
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

// licenseTool is the individual tool of an action only an Enterprise Edition
// build has, and no license is needed for.
const licenseTool = "gitlab_get_license"

// newUnreadBuildShell is [newReadyTierShell] as a start that could not read the
// build of its instance leaves it, on a tier the operator named or on the
// detected Free.
func newUnreadBuildShell(t *testing.T, tier edition.Tier, pinned bool) (*gitlabclient.Client, *config.ServerConfig, *serverShell) {
	t.Helper()
	client := newMockGitLabClient(t)
	client.SetTier(tier)
	serverCfg := &config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual, Tier: tier, TierExplicit: pinned}
	shell, err := newServerShell(t.Context(), client, serverCfg, withTransport(mcpotel.TransportPipe))
	if err != nil {
		t.Fatalf("newServerShell: %v", err)
	}
	if regErr := shell.register(t.Context()); regErr != nil {
		t.Fatalf("register: %v", regErr)
	}
	shell.gate.markReady()
	return client, serverCfg, shell
}

// TestSettleStdioTier_ABuildReadLater_ServesWhatTheInstanceHas verifies what the
// answer of an instance that had not said its build moves (ADR-0028): a Free
// catalog gains what an Enterprise Edition build has, a pinned Ultimate becomes
// Free on Community Edition and keeps being served on Enterprise Edition, each
// of which ends the loop, and an answer that still names no build moves nothing
// and is asked again. The pin that is lost is the only one the log speaks of,
// once and by the tier that was pinned.
func TestSettleStdioTier_ABuildReadLater_ServesWhatTheInstanceHas(t *testing.T) {
	const pinLost = "the pinned licensing tier is one this instance cannot have"
	cases := []struct {
		name     string
		tier     edition.Tier
		pinned   bool
		got      gitlabclient.TierResolution
		wantTier edition.Tier
		wantDone bool
		licensed bool
		warns    int
	}{
		{name: "a pinned Ultimate on Enterprise Edition asked with another step unread", tier: edition.Ultimate, pinned: true, got: gitlabclient.TierResolution{Tier: edition.Ultimate, Provisional: true, Build: edition.BuildEnterprise}, wantTier: edition.Ultimate, licensed: true},
		{name: "Free on Enterprise Edition", got: gitlabclient.TierResolution{Build: edition.BuildEnterprise}, wantDone: true, licensed: true},
		{name: "Free on Community Edition", got: gitlabclient.TierResolution{Build: edition.BuildCommunity}, wantDone: true},
		{name: "a pinned Ultimate on Community Edition", tier: edition.Ultimate, pinned: true, got: gitlabclient.TierResolution{Answered: true, Build: edition.BuildCommunity}, wantDone: true, warns: 1},
		{name: "a detected Ultimate on Community Edition", tier: edition.Ultimate, got: gitlabclient.TierResolution{Answered: true, Build: edition.BuildCommunity}, wantDone: true},
		{name: "a pinned Ultimate on Enterprise Edition", tier: edition.Ultimate, pinned: true, got: gitlabclient.TierResolution{Tier: edition.Ultimate, Answered: true, Build: edition.BuildEnterprise}, wantTier: edition.Ultimate, wantDone: true, licensed: true},
		{name: "a pinned Free on a build still unread", pinned: true, got: gitlabclient.TierResolution{Answered: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, serverCfg, shell := newUnreadBuildShell(t, tc.tier, tc.pinned)
			if before := registeredToolNames(t, shell)[licenseTool]; before != (tc.tier == edition.Ultimate) {
				t.Fatalf("%s served before the build was read = %t", licenseTool, before)
			}
			logged := captureJSONLog(t)
			done, _ := settleStdioTier(t.Context(), client, shell, serverCfg, tc.got, stdioTierRetry)
			if done != tc.wantDone {
				t.Errorf("done = %t, want %t", done, tc.wantDone)
			}
			if serverCfg.Tier != tc.wantTier || client.Tier() != tc.wantTier {
				t.Errorf("served on %s with the client on %s, want %s", serverCfg.Tier, client.Tier(), tc.wantTier)
			}
			if serverCfg.Build != tc.got.Build {
				t.Errorf("the build kept is %s, want the %s that was read", serverCfg.Build, tc.got.Build)
			}
			if after := registeredToolNames(t, shell)[licenseTool]; after != tc.licensed {
				t.Errorf("%s served after it = %t, want %t", licenseTool, after, tc.licensed)
			}
			if got := strings.Count(logged.String(), pinLost); got != tc.warns {
				t.Errorf("a lost pin was logged %d times, want %d: %s", got, tc.warns, logged)
			}
			if named := strings.Contains(logged.String(), `"pinned":"ultimate"`); named != (tc.warns > 0) {
				t.Errorf("the pinned tier is named = %t, want %t: %s", named, tc.warns > 0, logged)
			}
		})
	}
}

// TestRefreshStdioTier_APinnedTier_AsksForTheBuildAlone verifies that the loop
// of a pinned tier asks what [gitlabclient.Client.ResolvePinnedTier] asks, with
// the tier the operator named, and never for the license.
func TestRefreshStdioTier_APinnedTier_AsksForTheBuildAlone(t *testing.T) {
	client, serverCfg, shell := newUnreadBuildShell(t, edition.Ultimate, true)
	t.Cleanup(swapStdioTierRetry(time.Millisecond))
	t.Cleanup(swapResolveStdioTier(func(*gitlabclient.Client, context.Context, context.Context) gitlabclient.TierResolution {
		t.Error("the tier was detected under a pin")
		return gitlabclient.TierResolution{}
	}))
	previous := resolveStdioPinnedTier
	t.Cleanup(func() { resolveStdioPinnedTier = previous })
	var asked []edition.Tier
	resolveStdioPinnedTier = func(_ *gitlabclient.Client, _ context.Context, pinned edition.Tier) gitlabclient.TierResolution {
		asked = append(asked, pinned)
		if len(asked) == 1 {
			return gitlabclient.TierResolution{Tier: pinned, Answered: true}
		}
		return gitlabclient.TierResolution{Tier: edition.Free, Answered: true, Build: edition.BuildCommunity}
	}

	refreshStdioTier(t.Context(), client, shell, serverCfg, nil, false)

	if want := []edition.Tier{edition.Ultimate, edition.Ultimate}; !reflect.DeepEqual(asked, want) {
		t.Errorf("asked with %v, want %v", asked, want)
	}
	if got, want := serverCfg.Served(), (edition.Served{Pinned: true, Build: edition.BuildCommunity}); got != want {
		t.Errorf("served as %+v, want %+v", got, want)
	}
}

// TestRefreshStdioTier_ATierSpelledCE_IsToldItNamesNoBuildOnce verifies that
// the line a start writes about a tier written "ce" on an Enterprise Edition
// instance is written once by the loop where the start could not read the
// build, and neither for the word "free" nor on Community Edition.
func TestRefreshStdioTier_ATierSpelledCE_IsToldItNamesNoBuildOnce(t *testing.T) {
	const line = "the tier was set as \\\"ce\\\", the older spelling of free"
	for _, tc := range []struct {
		name      string
		spelledCE bool
		build     edition.Build
		want      int
	}{
		{name: "ce on Enterprise Edition", spelledCE: true, build: edition.BuildEnterprise, want: 1},
		{name: "free on Enterprise Edition", build: edition.BuildEnterprise},
		{name: "ce on Community Edition", spelledCE: true, build: edition.BuildCommunity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, serverCfg, shell := newUnreadBuildShell(t, edition.Free, true)
			t.Cleanup(swapStdioTierRetry(time.Millisecond))
			previous := resolveStdioPinnedTier
			t.Cleanup(func() { resolveStdioPinnedTier = previous })
			asked := 0
			resolveStdioPinnedTier = func(*gitlabclient.Client, context.Context, edition.Tier) gitlabclient.TierResolution {
				asked++
				switch asked {
				case 1:
					return gitlabclient.TierResolution{Answered: true}
				case 2:
					// Read, with something still to ask, so the loop goes on.
					return gitlabclient.TierResolution{Provisional: true, Build: tc.build}
				default:
					return gitlabclient.TierResolution{Answered: true, Build: tc.build}
				}
			}
			logged := captureJSONLog(t)

			refreshStdioTier(t.Context(), client, shell, serverCfg, []string{gitlabclient.UnresolvedBuild}, tc.spelledCE)

			if asked != 3 {
				t.Fatalf("the instance was asked %d times, want 3", asked)
			}
			if got := strings.Count(logged.String(), line); got != tc.want {
				t.Errorf("the line was written %d times, want %d: %s", got, tc.want, logged)
			}
		})
	}
}

// TestStdioStartTier_AnUnansweredStart_WarnsLikeAnAnsweredOne verifies that a
// start GitLab did not answer says what it goes without, in the words of one
// whose build was not read, and names what is still to be asked. A tier written
// "ce" is told that it names no build on GitLab.com, whose build is known
// without its answer and so never asked for again, and nowhere else, since the
// loop tells it where the build is read later.
func TestStdioStartTier_AnUnansweredStart_WarnsLikeAnAnsweredOne(t *testing.T) {
	const (
		noBuildNamed = "it names the licensing tier and not the build"

		withheld    = "the actions and params only an Enterprise Edition build has are withheld until the instance says"
		asGiven     = "the pinned tier is served as given until the instance says, and as Free if it is Community Edition"
		provisional = "the stdio process serves this provisional licensing tier and asks it again"
	)
	for _, tc := range []struct {
		name string
		cfg  config.Config
		says []string
		not  []string
	}{
		{name: "no tier named", says: []string{withheld, provisional, `"unresolved":["tier"]`}, not: []string{asGiven}},
		{name: "pinned to Free", cfg: config.Config{TierExplicit: true}, says: []string{withheld}, not: []string{asGiven, provisional}},
		{name: "pinned to Ultimate", cfg: config.Config{Tier: edition.Ultimate, TierExplicit: true}, says: []string{asGiven, `"tier":"ultimate"`}, not: []string{withheld, provisional}},
		{name: "pinned to Free on GitLab.com", cfg: config.Config{GitLabURL: "https://gitlab.com", TierExplicit: true}, not: []string{withheld, asGiven, provisional, noBuildNamed}},
		{name: "a tier written ce", cfg: config.Config{TierExplicit: true, TierSpelledCE: true}, says: []string{withheld}, not: []string{asGiven, provisional, noBuildNamed}},
		{name: "a tier written ce on GitLab.com", cfg: config.Config{GitLabURL: "https://gitlab.com", TierExplicit: true, TierSpelledCE: true}, says: []string{noBuildNamed}, not: []string{withheld, asGiven, provisional}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.cfg.GitLabURL, tc.cfg.GitLabToken = cmp.Or(tc.cfg.GitLabURL, "https://gitlab.example.com"), testToken
			client, err := gitlabclient.NewClient(&tc.cfg)
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			logged := captureJSONLog(t)
			stdioStartTier(t.Context(), t.Context(), client, &tc.cfg)
			for _, want := range tc.says {
				if !strings.Contains(logged.String(), want) {
					t.Errorf("logged %s, want it to say %q", logged, want)
				}
			}
			for _, unwanted := range tc.not {
				if strings.Contains(logged.String(), unwanted) {
					t.Errorf("logged %s, want it not to say %q", logged, unwanted)
				}
			}
		})
	}
}

// TestStdioStartTier_WhatAStartServes verifies the tier and the build a start
// resolves: with the instance answering, what it says, a pinned tier included;
// with none answering, the tier the configuration names and a build nobody
// read, which leaves something to ask again.
func TestStdioStartTier_WhatAStartServes(t *testing.T) {
	community := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(hdrContentType, mimeJSON)
		_, _ = w.Write([]byte(`{"version":"19.7.0","enterprise":false,"plan":"free"}`))
	}))
	t.Cleanup(community.Close)
	cases := []struct {
		name   string
		cfg    config.Config
		starts bool
		want   gitlabclient.TierResolution
	}{
		{name: "detected on an instance that answers", starts: true, want: gitlabclient.TierResolution{Answered: true, Build: edition.BuildCommunity}},
		{name: "pinned on an instance that answers", starts: true, cfg: config.Config{Tier: edition.Ultimate, TierExplicit: true}, want: gitlabclient.TierResolution{Answered: true, Build: edition.BuildCommunity}},
		{name: "detected on an instance that did not answer", want: gitlabclient.TierResolution{Provisional: true}},
		{name: "pinned on an instance that did not answer", cfg: config.Config{Tier: edition.Ultimate, TierExplicit: true}, want: gitlabclient.TierResolution{Tier: edition.Ultimate, Answered: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.cfg.GitLabURL, tc.cfg.GitLabToken = community.URL, testToken
			client, err := gitlabclient.NewClient(&tc.cfg)
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			if tc.starts {
				if _, initErr := client.Initialize(t.Context()); initErr != nil {
					t.Fatalf("Initialize: %v", initErr)
				}
			}
			got := stdioStartTier(t.Context(), t.Context(), client, &tc.cfg)
			if got.Tier != tc.want.Tier || got.Build != tc.want.Build || got.Answered != tc.want.Answered || got.Provisional != tc.want.Provisional {
				t.Errorf("stdioStartTier() = %+v, want %+v", got, tc.want)
			}
			if client.Tier() != tc.want.Tier {
				t.Errorf("the client's tier = %s, want %s", client.Tier(), tc.want.Tier)
			}
			if got.AskAgain() == tc.starts {
				t.Errorf("AskAgain() = %t with an instance that answered = %t", got.AskAgain(), tc.starts)
			}
		})
	}
}
