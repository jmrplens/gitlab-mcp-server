// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tenancy"
)

// stdioTierRetry is how long the stdio start serves a provisional licensing tier
// before [refreshStdioTier] first asks it again; the wait then doubles up to
// [tenancy.TierProvisionalRetryMax], the same schedule the HTTP pool runs
// (register row AUT-010).
//
// A var so a test can shorten it below the minute the register fixes; no
// operator reaches it, since the operator's lever is the tier itself,
// GITLAB_MCP_TIER. A value of zero or less keeps the register's default.
var stdioTierRetry = tenancy.TierProvisionalRetry

// resolveStdioTier asks the licensing tier again without storing it on the
// client, [gitlabclient.Client.ResolveTier]. It is a var so a test can drive the
// answer a probe returns instead of standing up an instance that serves each
// tier's probe endpoints.
var resolveStdioTier = (*gitlabclient.Client).ResolveTier

// resolveStdioPinnedTier is [resolveStdioTier] for a tier GITLAB_MCP_TIER
// named, [gitlabclient.Client.ResolvePinnedTier], which asks for the build
// alone. It is a var for the same reason.
var resolveStdioPinnedTier = (*gitlabclient.Client).ResolvePinnedTier

// stdioTierRedetectDelay is how long [refreshStdioTier] waits before asking a
// still-provisional tier again, given how long it waited before the ask that
// left it provisional: twice that, never past [tenancy.TierProvisionalRetryMax]
// (register row AUT-010). It is the pool's [tierRedetectDelay] for stdio.
func stdioTierRedetectDelay(previous time.Duration) time.Duration {
	return min(2*previous, tenancy.TierProvisionalRetryMax)
}

// refreshStdioTier asks the stdio process's provisional licensing tier, and the
// build of an instance that did not say it, again on the pool's schedule and
// acts on each answer the way the pool's sweep does ([ServerPool.settleTier]),
// moving the catalog in place when an answer changes what is served (issue
// 1822, register row AUT-010).
//
// It is started only when the start left something an answer could change
// ([gitlabclient.TierResolution.AskAgain]): a step of the detection GitLab did
// not answer, a build nobody read, or both, which is every start the instance
// did not answer. Under GITLAB_MCP_TIER no license is asked about, and the
// build alone is. The first ask
// is after [stdioTierRetry], then twice as far away each time up to
// [tenancy.TierProvisionalRetryMax], so a provisional tier costs GitLab at most
// one probe per wait.
//
// It keeps ctx, the process context, for the membership step's own clock (register
// row AUT-003), measured from it as the start's was, and bounds the license and
// namespace steps by [stdioDetectTimeout], as the start and a pool entry's build
// bound theirs (issue 1592). The loop ends when a probe answers the tier whole,
// with its build, or when ctx ends.
//
// unread names what the start left unread ([gitlabclient.TierResolution.Unread]),
// and spelledCE says the tier was written "ce", which is said to name no build
// once the instance turns out to run Enterprise Edition, as a start that read
// the build says it.
func refreshStdioTier(ctx context.Context, client *gitlabclient.Client, shell *serverShell, serverCfg *config.ServerConfig, unread []string, spelledCE bool) {
	retry := stdioTierRetry
	if retry <= 0 {
		retry = tenancy.TierProvisionalRetry
	}
	slog.InfoContext(ctx, "the licensing tier and the build of the instance will be asked again until both are read",
		"tier", serverCfg.Tier.String(), "gitlab_build", serverCfg.Build.String(), "unresolved", unread, "first_ask_in", retry)

	wait := retry
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		askCtx, cancel := context.WithTimeout(ctx, stdioDetectTimeout)
		var got gitlabclient.TierResolution
		if serverCfg.TierExplicit {
			// What is served is still the pinned tier: the loop ends with the
			// answer that could have moved it.
			got = resolveStdioPinnedTier(client, askCtx, serverCfg.Tier)
		} else {
			got = resolveStdioTier(client, askCtx, ctx)
		}
		cancel()
		before := serverCfg.Build
		done, next := settleStdioTier(ctx, client, shell, serverCfg, got, wait)
		if spelledCE && before == edition.BuildUnknown && serverCfg.Build == edition.BuildEnterprise {
			gitlabclient.NoteTierSpelledCE(ctx)
		}
		if done {
			return
		}
		wait = next
		timer.Reset(wait)
	}
}

// settleStdioTier acts on what one re-ask of the tier and the build concluded
// ([gitlabclient.TierResolution.Over]), exactly as the pool's
// [ServerPool.settleTier] does:
//
//   - A tier higher than the one served, provisional or not, moves the catalog to
//     it. A different tier read whole moves it too, a lower one included: the plan
//     was read, and it is lower than the steps that answered at the start, or the
//     instance is Community Edition, which no pinned tier holds on.
//   - A build read where none was moves it when it changes what is served, which
//     it does at Free alone.
//   - The same answers read whole end the loop, and nothing is asked again (done).
//   - Anything else proves nothing new: a step that fails again is no evidence
//     the caller holds less. The tier is kept and asked again later.
//
// A provisional answer never lowers the tier, there are three tiers, and a build
// is read once, so the catalog moves at most three times. It returns whether the
// loop is done and, when it is not, how long to wait before the next ask.
func settleStdioTier(ctx context.Context, client *gitlabclient.Client, shell *serverShell, serverCfg *config.ServerConfig, got gitlabclient.TierResolution, wait time.Duration) (done bool, next time.Duration) {
	// An if chain rather than a tagless switch, whose case expressions carry no
	// statement counter for the mutation gate to see, as the pool's settleTier
	// is written for the same reason.
	current := serverCfg.Served()
	served := got.Over(current)
	if served.Tier != current.Tier || served.Build.Serving(served.Tier, false) != current.Build.Serving(current.Tier, false) {
		if moveStdioTier(ctx, client, shell, serverCfg, served, got.Provisional) && !got.AskAgain() {
			return true, 0
		}
		// Either the answer is a higher tier still provisional, or the move
		// could not be made and the old tier is kept: ask again later.
		return false, stdioTierRedetectDelay(wait)
	}
	// A build that changes nothing served is kept all the same, so what is
	// logged from here on names it.
	serverCfg.SetServed(served)
	if !got.AskAgain() {
		slog.InfoContext(ctx, "the licensing tier and the build of the instance were answered whole and what is served is kept",
			"tier", served.Tier.String(), "gitlab_build", served.Build.String())
		return true, 0
	}
	next = stdioTierRedetectDelay(wait)
	slog.DebugContext(ctx, "the licensing tier or the build of the instance is still unread; asking again later",
		"tier", current.Tier.String(), "gitlab_build", served.Build.String(), "next_ask_in", next)
	return false, next
}

// moveStdioTier moves the catalog to the tier and the build a re-ask resolved: it
// sets them on the client and the configuration and re-registers the surface in place
// ([serverShell.reregister]), which tells the client what changed through the
// list-changed notifications the server already declares (register row AUT-010).
//
// The client's tier is moved only once the re-registration succeeds, so a
// handler never reads a tier the served catalog is not built for; on a failure
// the configuration is put back and the old catalog is kept, since a
// catalog on the tier it has is better than none, and the loop asks again. It
// returns whether the move was made.
func moveStdioTier(ctx context.Context, client *gitlabclient.Client, shell *serverShell, serverCfg *config.ServerConfig, to edition.Served, provisional bool) bool {
	from := serverCfg.Served()
	serverCfg.SetServed(to)
	if err := shell.reregister(ctx); err != nil {
		serverCfg.SetServed(from)
		slog.ErrorContext(ctx, "could not re-register the tool catalog for the re-detected licensing tier; keeping the tier and asking again",
			"tier_from", from.Tier.String(), "tier_to", to.Tier.String(), "gitlab_build", to.Build.String(), "error", err)
		return false
	}
	client.SetTier(to.Tier)
	if to.Pinned && to.Tier != from.Tier {
		gitlabclient.WarnPinOnCommunityEdition(ctx, from.Tier)
	}
	slog.InfoContext(ctx, "moved the stdio tool catalog to the tier its re-detection resolved",
		"tier_from", from.Tier.String(), "tier_to", to.Tier.String(),
		"gitlab_build_from", from.Build.String(), "gitlab_build_to", to.Build.String(), "provisional", provisional)
	return true
}

// reregister re-registers the tier-dependent surface in place, for a tier a
// stdio re-ask resolved (register row AUT-010). It removes every tool the
// previous tier registered and then runs [serverShell.registerToolSurface]
// again, which re-adds the new tier's tools, rebuilds the gitlab://tools
// manifest and the fine-grained tool-actions record, and points the call
// identifier at the new catalog. The tier-independent capabilities (resources,
// prompts, completions, subscriptions) are left untouched, since none of them
// varies with the tier.
//
// Removing the old tools before re-adding is what keeps the manifest and the
// tool-actions record free of a tool a lower tier carried that the new one does
// not: the re-registration's own listing then sees only the new surface. The
// SDK coalesces the adds and removals into one tools/list_changed and one
// resources/list_changed (the manifest's), each sent to the client, which is how
// it learns to list the surface again.
//
// The whole rebuild runs under the readiness gate's swap lock
// ([readinessGate.beginSwap]): a concurrent tools/call must not resolve a handler,
// and a tools/list or a gitlab://tools read must not observe a surface, that this
// has half-replaced. go-sdk resolves a tool handler under its own lock and then
// runs it unlocked (its callTool) and adds each tool in its own critical
// section, so without this an individual-surface re-registration could expose a
// write handler raw, before [toolvisibility.Apply] removed it under read-only or
// wrapped it under safe mode, and a listing could read the half-built surface.
// Holding the lock across the rebuild makes the swap atomic to those methods. The
// re-added tools carry finalized input schemas by construction: the catalog
// projection locks each schema down and bounds its pagination when it is
// assembled, so a rebuild from that catalog never serves a raw schema, and the
// swap lock means no listing reads a tool before its schema is in place (register
// row AUT-010, issue 1822).
func (sh *serverShell) reregister(ctx context.Context) error {
	endSwap := sh.gate.beginSwap()
	defer endSwap()
	previous, err := listRegisteredToolsForInspection(sh.server, "tier re-registration")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(previous))
	for _, t := range previous {
		names = append(names, t.Name)
	}
	sh.server.RemoveTools(names...)
	_, err = sh.registerToolSurface(ctx)
	return err
}
