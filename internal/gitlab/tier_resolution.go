// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package gitlab

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
)

// The steps of the tier probe, as [TierResolution.Unresolved] names them.
const (
	tierStepPlan       = "plan"
	tierStepLicense    = "license"
	tierStepNamespaces = "namespaces"
	tierStepMembership = "membership"
)

// TierResolution is what one run of the tier probe concluded.
//
// A step of the probe either answered, which GitLab did whenever it said
// anything about the question, a refusal or an empty page included, or it was
// not read: GitLab did not answer it ([tierReadUnresolved]). The two must not
// be told apart by the tier alone, because both leave it Free, and only the
// first is evidence that Free is the caller's tier (issue 1782).
type TierResolution struct {
	// Tier is the highest tier a step answered for, or Free when none did.
	Tier edition.Tier
	// Answered reports whether any step answered for a tier: the license's
	// plan, a namespace's plan or a top-level group's. False is the Free
	// fallback an enterprise build warns about.
	Answered bool
	// Provisional reports that a step which could have raised Tier was not
	// read. Tier is then the best known so far, a floor rather than GitLab's
	// answer, and asking again may raise it. Ultimate is never provisional,
	// since nothing can raise it.
	Provisional bool
	// Unresolved names the steps that were not read, in the order the probe
	// asks them, for the line that reports the result: "plan", "license",
	// "namespaces" and "membership".
	Unresolved []string
	// Build is the build of the instance, [edition.BuildUnknown] when nothing
	// said which it is. A detected Premium or Ultimate names Enterprise
	// Edition, since no other build takes the license it was read from.
	Build edition.Build
}

// AskAgain reports whether asking the instance again could change what a
// session is served: a step that could raise the tier was not read, or nothing
// said which build the instance runs, which decides what is served at Free and
// whether a pinned Premium or Ultimate can hold.
func (r TierResolution) AskAgain() bool {
	return r.Provisional || r.Build == edition.BuildUnknown
}

// UnresolvedBuild names the build among what [TierResolution.Unread] lists, and
// UnresolvedTier the tier, in [TierResolution.Unresolved], of an instance that
// was asked none of the probe's steps.
const (
	UnresolvedBuild = "build"
	UnresolvedTier  = "tier"
)

// Unread names what asking the instance again is for, for the lines that say
// it will be: the steps of the tier probe GitLab did not answer, and the build
// when nothing said it. It is nil when there is neither.
func (r TierResolution) Unread() []string {
	unread := slices.Clone(r.Unresolved)
	if r.Build == edition.BuildUnknown {
		unread = append(unread, UnresolvedBuild)
	}
	return unread
}

// Over returns what a session served as served is served once r has been
// read, on ADR-0018's asymmetry: a tier too low withholds actions without a
// word, while one too high is corrected by GitLab's own refusal. A higher tier
// is taken, provisional or not, and a different one read whole as well, a
// lower one included; a provisional tier no higher than the one served proves
// nothing lower. A build that was read is taken, and Community Edition is
// served as Free whatever the tier was.
func (r TierResolution) Over(served edition.Served) edition.Served {
	if r.Tier > served.Tier || (!r.Provisional && r.Tier != served.Tier) {
		served.Tier = r.Tier
	}
	if r.Build != edition.BuildUnknown {
		served.Build = r.Build
	}
	served.Tier = served.Build.TierOn(served.Tier)
	return served
}

// membershipContext is the context the membership step runs under: its own
// clock, membershipTimeout, measured from base, which ends the step when it
// ends.
func membershipContext(base context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(base, membershipTimeout)
}

// tierStep is one step's outcome.
type tierStep struct {
	// tier is the highest tier the step answered for, Free when none.
	tier edition.Tier
	// answered reports whether the step answered for a tier.
	answered bool
	// unresolved reports that the step, or a page of it, was not read.
	unresolved bool
}

// merge returns the resolution with one step's outcome folded in: the highest
// tier answered wins, on ADR-0018's asymmetry, and a step not read is named.
func (r TierResolution) merge(name string, step tierStep) TierResolution {
	if step.answered {
		r.Tier, r.Answered = max(r.Tier, step.tier), true
	}
	if step.unresolved {
		r.Unresolved = append(r.Unresolved, name)
	}
	return r
}

// ResolveTier asks the tier probe's questions and returns what they
// concluded. It stores nothing on the client and warns about nothing, so it
// can be asked of a client whose catalog is already registered without moving
// what that client's handlers read; [Client.DetectTier] is the call that
// adopts the answer.
//
// From GitLab 19.6 it asks the instance first ([Client.tierFromInstancePlan],
// issue 1491): the version answer carries the plan the instance is licensed
// for, told to every caller that may read the metadata. A recognized plan,
// free included, is the instance's own answer and nothing else is asked, so a
// non-administrator on a licensed instance resolves the license's tier and an
// unlicensed enterprise build resolves Free without the warning. A null plan
// is GitLab saying subscriptions are held per namespace, where the license
// answers nobody, so the license is not asked and the namespace and membership
// steps answer. An absent key, a value outside the four plans, an instance
// before 19.6 and a version the token was refused answer nothing, and the
// questions below are asked as they always were. So does a version read GitLab
// did not answer, which also names the plan step among the unresolved ones,
// since the plan it would have carried could raise the tier.
//
// It then asks up to three questions, because no one of them answers for
// every deployment:
//
//   - GET /license, which carries the instance's own plan and is **admin-only
//     on self-managed**. It is the authoritative answer where it is available,
//     and nothing is asked after a plan it names.
//   - GET /namespaces, which carries a plan per namespace and is readable by
//     any token, for the namespaces the caller administers. On GitLab.com that
//     plan is the subscription; on self-managed it is "default" whatever the
//     instance is licensed for, since a subscription is a GitLab.com concept.
//   - On GitLab.com alone, the top-level groups the caller is a member of, each
//     with whether its plan carries a Premium and an Ultimate feature
//     ([Client.tierFromMembership]), asked unless the namespaces already
//     answered Ultimate.
//
// Measured on 2026-09-22 against a licensed EE 19.3.1 and against GitLab.com:
// a non-admin token is refused /license with 403 on both, /namespaces reports
// "default" for admin and non-admin alike on self-managed, and reports the real
// plan on GitLab.com for each namespace the caller administers. So the second
// question rescues the GitLab.com caller who owns a paid group, and rescues
// nobody on self-managed. It does not rescue a member: GitLab.com shows a
// namespace's plan only to a caller who may administer it, while it serves a
// licensed feature to every member of a group whose top-level group's plan
// carries it, which is most of the people working in a paid group (issue
// 1224). The third question is that check, and GitLab.com answered it for the
// maintainer's account, a Developer of a subgroup of a licensed group, on
// 2026-10-08.
//
// The highest answer of the second and third wins, on ADR-0018's asymmetry,
// and a step that was not read lowers nothing: it is no evidence that the
// caller holds less than it was already shown to hold. It makes the answer
// provisional instead, unless the answer is already Ultimate.
//
// ctx bounds the license and namespace steps. The membership step runs on a
// clock of its own measured from membershipBase, so a slow license or
// namespace step cannot spend it: ctx does not bound the step, and
// membershipBase ends it when it ends. The pool passes its lifetime and stdio
// its process context, both of which end at shutdown. A caller with no base of
// its own passes ctx, which then bounds the step as well.
//
// The build is resolved with the tier ([Client.ResolveBuild]), from the
// answers to the questions above wherever one says it. An instance that says
// it is Community Edition is Free whatever a step left unread, since that
// build takes no license, so its answer is never provisional.
func (c *Client) ResolveTier(ctx, membershipBase context.Context) TierResolution {
	resolution, licenseAsked := c.resolveTier(ctx, membershipBase)
	resolution.Build = c.Build().Serving(resolution.Tier, false)
	if !resolution.Tier.IsEnterprise() {
		// What a step just asked is not asked again for the build: an answer
		// told it already, and the next round asks both again.
		resolution.Build = c.resolveBuild(ctx, slices.Contains(resolution.Unresolved, tierStepPlan), licenseAsked)
	}
	if resolution.Build == edition.BuildCommunity {
		resolution.Tier, resolution.Provisional, resolution.Unresolved = edition.Free, false, nil
	}
	return resolution
}

// ResolvePinnedTier is [Client.ResolveTier] for a tier the operator named: no
// license is asked about, and the build alone is read. The tier is the one
// named, except on an instance that says it is Community Edition, where it is
// Free ([edition.Build.TierOn]). Like it, it stores no tier and warns about
// nothing.
func (c *Client) ResolvePinnedTier(ctx context.Context, pinned edition.Tier) TierResolution {
	build := c.ResolveBuild(ctx)
	return TierResolution{Tier: build.TierOn(pinned), Answered: true, Build: build}
}

// resolveTier asks the questions of [Client.ResolveTier] about the tier, and
// reports whether the license was one of them.
func (c *Client) resolveTier(ctx, membershipBase context.Context) (resolution TierResolution, licenseAsked bool) {
	plan := c.tierFromInstancePlan(ctx)
	if plan.kind == instancePlanRecognized {
		return TierResolution{Tier: plan.tier, Answered: true}, false
	}
	resolution = resolution.merge(tierStepPlan, tierStep{unresolved: plan.kind == instancePlanUnread})
	licenseAsked = plan.kind != instancePlanPerNamespace
	if licenseAsked {
		license := c.tierFromLicense(ctx)
		if license.answered {
			return TierResolution{Tier: license.tier, Answered: true}, true
		}
		resolution = resolution.merge(tierStepLicense, license)
	}
	resolution = resolution.merge(tierStepNamespaces, c.tierFromNamespaces(ctx))
	if resolution.Tier < edition.Ultimate && c.membershipStepApplies(ctx, plan) {
		memberCtx, cancel := membershipContext(membershipBase)
		resolution = resolution.merge(tierStepMembership, c.tierFromMembership(memberCtx))
		cancel()
	}
	resolution.Provisional = len(resolution.Unresolved) > 0 && resolution.Tier < edition.Ultimate
	return resolution, licenseAsked
}

// DetectTier is [Client.ResolveTier] and what a build does with its answer:
// it stores the tier on the client, warns when the answer is provisional, and
// warns as it always has when no step answered.
//
// Where none answers, the tier is [edition.Free] as before. That is right on a
// CE instance and wrong on a licensed one the caller cannot read the license
// of, and the two are told apart by the edition rather than guessed at: an
// enterprise build that could not be resolved gets a warning naming the flag
// that settles it, and a CE build stays silent because Free is the truth there.
//
// A provisional answer is warned about in its own words and asks no edition:
// a step went unanswered, which is the reason the tier may be wrong whatever
// the build is, and the budget that left it unanswered would be spent again
// on /version, which is how an instance whose edition could not be read came
// to be called CE (issue 1782).
//
// ctx and membershipBase bound the steps as they bound those of
// [Client.ResolveTier].
func (c *Client) DetectTier(ctx, membershipBase context.Context) TierResolution {
	resolution := c.ResolveTier(ctx, membershipBase)
	switch {
	case resolution.Provisional:
		slog.WarnContext(ctx, "could not finish detecting the licensing tier: a step GitLab did not answer could raise it, "+
			"so the tier detected so far is served; GITLAB_MCP_TIER (or --tier in HTTP mode) pins it",
			"tier", resolution.Tier.String(), "unresolved", resolution.Unresolved)
	case !resolution.Answered:
		c.warnUnresolvedTier(ctx)
	}
	if resolution.Build == edition.BuildUnknown {
		WarnUnreadBuild(ctx, resolution.Tier)
	}
	c.SetTier(resolution.Tier)
	return resolution
}

// DetectPinnedTier is [Client.ResolvePinnedTier] and what a build does with
// its answer: it stores the tier served on the client as the operator's
// ([Client.PinTier]), and says in the log what the build makes of the name the
// operator gave.
//
// A Premium or Ultimate pinned on a Community Edition instance is served as
// Free and warned about, since serving the name would offer what that GitLab
// answers with 404. On an instance that did not say which build it is, the pin
// is served as given and corrected once it does. A tier named "ce"
// (spelledCE) is free by its older spelling and names no build, which is said
// once where the instance is Enterprise Edition and is served what that build
// has ([NoteTierSpelledCE]), here or, where the build is read later, by
// whoever asked again.
func (c *Client) DetectPinnedTier(ctx context.Context, pinned edition.Tier, spelledCE bool) TierResolution {
	resolution := c.ResolvePinnedTier(ctx, pinned)
	switch {
	case resolution.Build == edition.BuildCommunity && pinned.IsEnterprise():
		WarnPinOnCommunityEdition(ctx, pinned)
	case resolution.Build.IsEnterprise() && spelledCE:
		NoteTierSpelledCE(ctx)
	case resolution.Build == edition.BuildUnknown:
		WarnUnreadBuild(ctx, pinned)
	}
	c.PinTier(resolution.Tier)
	return resolution
}

// WarnPinOnCommunityEdition says that the tier the operator pinned is one the
// instance cannot have, and what is served instead.
func WarnPinOnCommunityEdition(ctx context.Context, pinned edition.Tier) {
	slog.WarnContext(ctx, "the pinned licensing tier is one this instance cannot have: it is GitLab Community Edition, which takes no license, "+
		"so it is served as Free; unset GITLAB_MCP_TIER (or --tier in HTTP mode), or set it to free",
		"pinned", pinned.String(), "tier", edition.Free.String())
}

// WarnUnreadBuild says what a session at tier is served while the instance has
// not said which build it is: at Free it goes without what only an Enterprise
// Edition build has, and a paid tier, which only a pin can name there, is
// served as given.
func WarnUnreadBuild(ctx context.Context, tier edition.Tier) {
	if tier.IsEnterprise() {
		slog.WarnContext(ctx, "could not read whether this GitLab is Community or Enterprise Edition: "+
			"the pinned tier is served as given until the instance says, and as Free if it is Community Edition", "tier", tier.String())
		return
	}
	slog.WarnContext(ctx, "could not read whether this GitLab is Community or Enterprise Edition: the actions and params only an "+
		"Enterprise Edition build has are withheld until the instance says; a token that may read its version settles it")
}

// NoteTierSpelledCE says that a tier written "ce" named no build, on an
// instance that turned out to run Enterprise Edition.
func NoteTierSpelledCE(ctx context.Context) {
	slog.InfoContext(ctx, "the tier was set as \"ce\", the older spelling of free: it names the licensing tier and not the build, "+
		"and this instance runs GitLab Enterprise Edition, so what that build has without a license is served")
}

// tierReadUnresolved reports whether err leaves a step of the tier probe
// unread, as opposed to GitLab answering it.
//
// GitLab answered when it sent a status that says something about the
// question: 401 and 403 refuse the caller, 404 says there is no such thing
// (a CE instance's license), and every other 4xx refuses the request, which
// asking again does not change. It did not answer when no status came back,
// for a deadline, a cancellation, a network or TLS failure or a body that did
// not decode, nor when the status is its own moment: 408, 429, a redirect the
// client did not follow, or a 5xx, which reaches here after the retries.
func tierReadUnresolved(err error) bool {
	if errors.Is(err, gl.ErrNotFound) {
		return false
	}
	status, answered := gitLabStatus(err)
	if !answered {
		return true
	}
	return statusLeavesStepUnread(status)
}

// statusLeavesStepUnread reports whether a status GitLab sent leaves a step of
// the tier probe unread: a 5xx, 408, 429 or a redirect the client did not
// follow, each its own moment rather than an answer to the question.
func statusLeavesStepUnread(status int) bool {
	return status >= http.StatusInternalServerError ||
		status == http.StatusTooManyRequests ||
		status == http.StatusRequestTimeout ||
		(status >= http.StatusMultipleChoices && status < http.StatusBadRequest)
}

// gitLabStatus is the HTTP status GitLab answered err with, and false when no
// status came back. A GraphQL answer carries it as a REST one does: GraphQL.Do
// wraps the *gl.ErrorResponse of a JSON body in a *gl.GraphQLResponseError,
// which unwraps to it.
func gitLabStatus(err error) (int, bool) {
	if answer, ok := errors.AsType[*gl.ErrorResponse](err); ok {
		return answer.StatusCode, true
	}
	return 0, false
}
