// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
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

// newReadyTierShell builds a ready individual-surface shell registered for tier,
// with the client's tier set to match, as a stdio start leaves it.
func newReadyTierShell(t *testing.T, tier edition.Tier) (*gitlabclient.Client, *config.ServerConfig, *serverShell) {
	t.Helper()
	client := newMockGitLabClient(t)
	client.SetTier(tier)
	serverCfg := &config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual, Tier: tier}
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

	got := gitlabclient.TierResolution{Tier: edition.Free, Answered: true}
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

	got := gitlabclient.TierResolution{Tier: edition.Free, Provisional: true, Unresolved: []string{"license"}}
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
		return gitlabclient.TierResolution{Tier: edition.Ultimate, Answered: true}
	}))
	t.Cleanup(swapStdioTierRetry(5 * time.Millisecond))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		refreshStdioTier(ctx, client, shell, serverCfg, []string{"license"})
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
	if n := notifications.Load(); n == 0 {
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
		return gitlabclient.TierResolution{Tier: edition.Free, Provisional: true, Unresolved: []string{"license"}}
	}))
	t.Cleanup(swapStdioTierRetry(5 * time.Millisecond))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		refreshStdioTier(ctx, client, shell, serverCfg, []string{"license"})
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
		return gitlabclient.TierResolution{Tier: edition.Free, Answered: true}
	}))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	refreshStdioTier(ctx, client, shell, serverCfg, []string{"license"})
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

	got := gitlabclient.TierResolution{Tier: edition.Free, Answered: true}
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

	got := gitlabclient.TierResolution{Tier: edition.Ultimate, Provisional: true, Unresolved: []string{"license"}}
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

	got := gitlabclient.TierResolution{Tier: edition.Ultimate, Answered: true}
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
