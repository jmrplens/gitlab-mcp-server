// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// runtime.go answers one question before any test writes anything: is this the
// GitLab the package in front of us needs.
//
// A package declares what it needs once, in its Main, and the probe reads what
// the instance actually is. When the two disagree the run stops with a block
// that names both and the target to run instead, rather than with the hundreds
// of 403s and 404s that a licensed package produces against a Free instance.
// The probe runs before the first write for the same reason: the old suite
// disabled rate limiting and warmed the API up before it had established what
// it was talking to.

package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/e2erelease"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
)

// Requirement is what a package's tests need of the instance they run on.
type Requirement int

const (
	// Any runs on every runtime: the actions it covers are Free ones, and a
	// license changes how they are served rather than whether they exist.
	Any Requirement = iota
	// Free needs an instance with no license, for the handful of facts that
	// are only true there.
	Free
	// Licensed needs a Premium or Ultimate instance.
	Licensed
	// EnterpriseBuild needs an Enterprise Edition build, licensed or not, for
	// the Free actions Community Edition does not have.
	EnterpriseBuild
)

// String names the requirement in a message.
func (r Requirement) String() string {
	switch r {
	case Free:
		return "free (no license)"
	case Licensed:
		return "licensed (Premium or Ultimate)"
	case Any:
		return "any runtime"
	case EnterpriseBuild:
		return "an Enterprise Edition build, licensed or not"
	default:
		return "unknown"
	}
}

// token names the requirement in a record: one word, which is what a report
// groups by. String is the sentence a refusal prints and would be a poor key.
func (r Requirement) token() string {
	switch r {
	case Free:
		return "free"
	case Licensed:
		return "licensed"
	case Any:
		return "any"
	case EnterpriseBuild:
		return "enterprise-build"
	default:
		return "unknown"
	}
}

// target names the Makefile target that provides this requirement, which is
// what a refusal tells the reader to run instead: the Docker targets that run
// the rebuilt packages on the runtime each needs. An Enterprise Edition build
// is named by the one that needs no license.
func (r Requirement) target() string {
	switch r {
	case Licensed:
		return "make test-e2e-ee"
	case EnterpriseBuild:
		return "make test-e2e-ee-free"
	default:
		return "make test-e2e-ce"
	}
}

// runtimeFacts is what the probe learned about the instance under test.
type runtimeFacts struct {
	// URL is the instance the run is pointed at.
	URL string
	// Version is what GET /api/v4/version reported.
	Version string
	// Enterprise says Build is an Enterprise Edition one, whether or not a
	// license is installed, which is why it is kept apart from Tier. A build
	// nothing told is not taken for one.
	Enterprise bool
	// Build is the build the tier probe read, the one the binary narrows its
	// catalog by: [edition.BuildUnknown] when nothing said which it is.
	Build edition.Build
	// Tier is what the tier probe resolved, Free when nothing answered.
	Tier edition.Tier
	// TierConfirmed says a step of the probe answered for the tier (the
	// instance plan from GitLab 19.6, the license, a namespace or a group)
	// rather than the tier being the fallback, so a report can tell "Free"
	// from "we could not ask".
	TierConfirmed bool
	// Admin says the token's user is an instance administrator.
	Admin bool
	// Username and UserID identify that user.
	Username string
	UserID   int64
	// Scopes are the token's own, nil when the instance would not say.
	Scopes []string
}

// editionName names the image's edition in a message. It is not called
// edition, though that is what it returns, because the package that defines
// the tier beside it is.
func (f runtimeFacts) editionName() string {
	if f.Enterprise {
		return "Enterprise Edition"
	}
	return "Community Edition"
}

// editionToken names the image's edition in a record: one word, beside the
// sentence editionName prints for a person.
func (f runtimeFacts) editionToken() string {
	if f.Enterprise {
		return "enterprise"
	}
	return "community"
}

// tierDescription says what the tier is and whether GitLab answered for it.
func (f runtimeFacts) tierDescription() string {
	if f.TierConfirmed {
		return f.Tier.String() + " (answered)"
	}
	return f.Tier.String() + " (nothing answered)"
}

// instance is everything the bootstrap resolved: what the run was configured
// with, what the instance turned out to be, and the client the harness uses
// for its own questions.
type instance struct {
	settings    settings
	requirement Requirement
	pkg         string
	runID       string
	facts       runtimeFacts
	client      *gitlabclient.Client
	// withoutTelemetry starts every session child without the telemetry
	// variables. Only a detached Env sets it, for a stand-in that exports no
	// spans; see [Detached.WithoutTelemetry].
	withoutTelemetry bool

	runnerOnce sync.Once
	runner     bool

	snapshot *resourceSnapshot

	// rateLimits is what the instance's owner had set of the limits the run
	// turns off, nil when there is nothing to put back.
	rateLimits *gl.UpdateSettingsOptions
}

// dockerMode reports whether the run is against the ephemeral Docker stack,
// which is disposable and therefore needs no snapshot guard and nothing put
// back.
func (inst *instance) dockerMode() bool {
	return strings.EqualFold(inst.settings.get(envMode), "docker")
}

// cleanupBudget is how long one test's undo work may take.
func (inst *instance) cleanupBudget() time.Duration {
	if inst.facts.Tier.IsEnterprise() {
		return enterpriseCleanupBudget
	}
	return cleanupBudget
}

// probeTimeout bounds each question the probe asks.
const probeTimeout = 30 * time.Second

// tierAttempts is how many times the harness asks the tier before it takes a
// step GitLab keeps leaving unanswered as a failure of the run.
const tierAttempts = 3

// tierRetryPause is how long the harness waits between two asks of a tier
// left provisional. A variable so the harness's own tests can shorten it.
var tierRetryPause = 2 * time.Second

// settledTier asks the licensing tier the way the binary does, again while a
// step of the probe went unanswered, and refuses a tier still provisional
// after tierAttempts with the steps GitLab left unread.
//
// A provisional tier is only the best known so far: an enterprise container
// that has just started can answer its license 502, and taking the Free that
// leaves as the instance's tier would turn every licensed test into a skip,
// which a complete run reports as undeclared skips rather than as the probe
// that caused them.
func settledTier(ctx context.Context, client *gitlabclient.Client) (edition.Tier, error) {
	got, err := settledResolution(ctx, client)
	return got.Tier, err
}

// settledResolution is [settledTier] with the whole resolution, for the probe,
// which records whether a step answered for the tier.
func settledResolution(ctx context.Context, client *gitlabclient.Client) (gitlabclient.TierResolution, error) {
	for attempt := 1; ; attempt++ {
		got := client.DetectTier(ctx, ctx)
		if !got.Provisional {
			return got, nil
		}
		if attempt == tierAttempts {
			return got, fmt.Errorf("the tier probe left %s unanswered %d times in a row, and would read %s",
				strings.Join(got.Unresolved, ", "), tierAttempts, got.Tier)
		}
		select {
		case <-ctx.Done():
			return got, fmt.Errorf("the tier probe left %s unanswered and the time to ask again ran out: %w",
				strings.Join(got.Unresolved, ", "), ctx.Err())
		case <-time.After(tierRetryPause):
		}
	}
}

// probe asks the instance what it is, without changing anything.
func probe(ctx context.Context, client *gitlabclient.Client, url string) (runtimeFacts, error) {
	version, err := client.Ping(ctx)
	if err != nil {
		return runtimeFacts{}, err
	}
	facts := runtimeFacts{URL: url, Version: version}

	// The edition is the build the tier resolution read, asked once: a second
	// request of the harness's own could fail where that one did not, and send
	// an Enterprise Edition instance away from the packages it serves.
	resolution, err := settledResolution(ctx, client)
	facts.Tier, facts.Build = resolution.Tier, resolution.Build
	facts.Enterprise = facts.Build != edition.BuildUnknown && facts.Build != edition.BuildCommunity
	if err != nil {
		return facts, err
	}
	client.SetTier(facts.Tier)
	// A tier a step answered for is a reading, Free included: from GitLab
	// 19.6 the instance plan answers every token that may read the metadata
	// (issue 1491), so a Community Edition image's free and an unlicensed
	// Enterprise image's are confirmed, where before only a paid license was.
	facts.TierConfirmed = resolution.Answered

	user, _, err := client.GL().Users.CurrentUser(gl.WithContext(ctx))
	if err != nil {
		return facts, fmt.Errorf("reading the authenticated user: %w", err)
	}
	facts.Admin = user.IsAdmin
	facts.Username = user.Username
	facts.UserID = user.ID

	facts.Scopes = gitlabclient.DetectToken(ctx, client.GL()).Scopes
	return facts, nil
}

// credentialAuthority is what the binary attaches to a credential's client:
// for a fine-grained token, the authority judged from its grant and the
// instance version, read with the same two requests the binary makes; nil
// for any other token.
func credentialAuthority(ctx context.Context, client *gitlabclient.Client, token gitlabclient.TokenFacts) *finegrained.Authority {
	if !token.FineGrained {
		return nil
	}
	return actiongrants.Build(true, client.ReadFineGrained(ctx, token))
}

// satisfies reports whether facts meet req.
func (r Requirement) satisfies(facts runtimeFacts) bool {
	switch r {
	case Free:
		return !facts.Tier.IsEnterprise()
	case Licensed:
		return facts.Tier.IsEnterprise()
	case Any:
		return true
	case EnterpriseBuild:
		return facts.Enterprise
	default:
		return false
	}
}

// guardMessage returns the block a refused runtime prints, and the empty
// string when the instance satisfies the requirement.
//
// It is a plain function of the two facts so that the message itself can be
// tested: the text is the whole value of the guard, and a refusal that named
// neither what it found nor what to run instead would be no better than the
// failures it replaces.
func guardMessage(facts runtimeFacts, req Requirement, pkg string) string {
	if req.satisfies(facts) {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "this GitLab does not provide what the %s package needs.\n\n", pkg)
	fmt.Fprintf(&b, "  instance     %s\n", facts.URL)
	fmt.Fprintf(&b, "  version      %s (%s)\n", facts.Version, facts.editionName())
	fmt.Fprintf(&b, "  tier         %s\n", facts.tierDescription())
	fmt.Fprintf(&b, "  requirement  %s\n\n", req)
	fmt.Fprintf(&b, "  run this package against a runtime that provides it:\n      %s\n", req.target())
	fmt.Fprintf(&b, "  or set %s=skip to skip the package instead of failing it.", envRuntimeMismatch)
	return b.String()
}

// checkRelease holds the release an instance reported to the one the
// fine-grained action table was recorded from (issue 1155), and returns the
// refusal when the run stops on it: a release newer than both states a grant
// is judged in, or a version that does not parse. A release the run goes
// ahead on, the table's own, the prerelease right after it or an older one,
// is logged in one line saying which state the run's fine-grained sessions
// are in, and "" is returned.
//
// The rule is internal/testutil/e2erelease's, the one cmd/audit_e2e_coverage
// -check-release answers the Docker orchestrator with before go test starts,
// so a Docker run stops before the suite and a self-hosted run stops here, both
// with the same words. It runs before the runtime guard and before anything
// is prepared, since a run that stops should change nothing on the instance.
func checkRelease(version string) string {
	decision := e2erelease.Decide(version, actiongrants.Table())
	if !decision.Runs() {
		return decision.Text()
	}
	log.Printf("e2e: %s", decision.Text())
	return ""
}

// missingCredentialsMessage is what a run configured with no instance is told.
func missingCredentialsMessage(pkg string) string {
	return fmt.Sprintf("the %s package has no GitLab to run against: %s and %s are both required.\n\n"+
		"  they come from the process environment, from %s, from test/e2e/.env.docker in Docker mode,\n"+
		"  or from the repository .env, in that order of precedence.",
		pkg, envGitLabURL, envGitLabToken, envEnvFile)
}

// unreachableMessage is what a run whose instance did not answer is told. The
// instance is named and the token is not.
func unreachableMessage(pkg, url string, err error) string {
	return fmt.Sprintf("the %s package could not reach the GitLab it was pointed at.\n\n"+
		"  instance     %s\n  error        %v", pkg, url, err)
}

// prepareInstance does everything that has to happen once, after the guard and
// before the first test, and changes GitLab in the process.
//
// Every item here was learned the hard way by the suite this replaces, and the
// comments say which failure each one answers.
func prepareInstance(inst *instance) {
	disableRateLimiting(inst)
	if inst.dockerMode() {
		log.Println("e2e: warming up the GitLab API for concurrent load")
		if err := waitForAPIStable(inst.client, apiWarmupTimeout); err != nil {
			log.Printf("e2e: %v; tests may see dropped connections", err)
		}
	}
	materializeGlobalNotificationSetting(inst.client)
	if !inst.dockerMode() {
		captureSnapshot(inst)
	}
}

// disableRateLimiting turns GitLab's throttles and its limits on searches off
// for the run, so a suite making thousands of calls is not answered 429 for
// doing what it was asked to do. The search limits are counted apart from the
// throttles, thirty a minute for a signed-in user, and 0 is how GitLab spells
// no limit there. It needs an administrator; a refusal is logged and is not
// fatal.
//
// Only the Docker stack is thrown away after the run. On any other instance
// what its owner had set is read first and kept on inst, for [runState.finish]
// and for an interrupt to put back, and an instance that does not let the run
// read it is left as it is.
func disableRateLimiting(inst *instance) {
	if !inst.dockerMode() {
		before, err := readRateLimits(inst.client)
		if err != nil {
			log.Printf("e2e: rate limiting stays as it is, since what to put back after the run could not be read (it needs an administrator): %v", err)
			return
		}
		inst.rateLimits = before
		log.Printf("e2e: this run turns these limits off and puts them back at its end: %s", rateLimitsBody(before))
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
		written := make(chan struct{})
		defer close(written)
		go restoreOnSignal(inst, signals, written)
	}
	off := false
	noLimit := int64(0)
	_, _, err := inst.client.GL().Settings.UpdateSettings(&gl.UpdateSettingsOptions{
		ThrottleAuthenticatedAPIEnabled:             &off,
		ThrottleAuthenticatedWebEnabled:             &off,
		ThrottleUnauthenticatedAPIEnabled:           &off,
		ThrottleUnauthenticatedWebEnabled:           &off,
		ThrottleAuthenticatedPackagesAPIEnabled:     &off,
		ThrottleAuthenticatedGitLFSEnabled:          &off,
		ThrottleAuthenticatedFilesAPIEnabled:        &off,
		ThrottleUnauthenticatedFilesAPIEnabled:      &off,
		ThrottleAuthenticatedDeprecatedAPIEnabled:   &off,
		ThrottleUnauthenticatedDeprecatedAPIEnabled: &off,
		SearchRateLimit:                             &noLimit,
		SearchRateLimitUnauthenticated:              &noLimit,
	})
	if err != nil {
		log.Printf("e2e: could not disable rate limiting (it needs an administrator): %v", err)
		return
	}
	log.Println("e2e: rate limiting disabled for this run")
}

// readRateLimits reads the settings [disableRateLimiting] changes, as the
// body that sets each to the value it holds.
func readRateLimits(client *gitlabclient.Client) (*gl.UpdateSettingsOptions, error) {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	now, _, err := client.GL().Settings.GetSettings(gl.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("reading the application settings: %w", err)
	}
	return &gl.UpdateSettingsOptions{
		ThrottleAuthenticatedAPIEnabled:             &now.ThrottleAuthenticatedAPIEnabled,
		ThrottleAuthenticatedWebEnabled:             &now.ThrottleAuthenticatedWebEnabled,
		ThrottleUnauthenticatedAPIEnabled:           &now.ThrottleUnauthenticatedAPIEnabled,
		ThrottleUnauthenticatedWebEnabled:           &now.ThrottleUnauthenticatedWebEnabled,
		ThrottleAuthenticatedPackagesAPIEnabled:     &now.ThrottleAuthenticatedPackagesAPIEnabled,
		ThrottleAuthenticatedGitLFSEnabled:          &now.ThrottleAuthenticatedGitLFSEnabled,
		ThrottleAuthenticatedFilesAPIEnabled:        &now.ThrottleAuthenticatedFilesAPIEnabled,
		ThrottleUnauthenticatedFilesAPIEnabled:      &now.ThrottleUnauthenticatedFilesAPIEnabled,
		ThrottleAuthenticatedDeprecatedAPIEnabled:   &now.ThrottleAuthenticatedDeprecatedAPIEnabled,
		ThrottleUnauthenticatedDeprecatedAPIEnabled: &now.ThrottleUnauthenticatedDeprecatedAPIEnabled,
		SearchRateLimit:                             &now.SearchRateLimit,
		SearchRateLimitUnauthenticated:              &now.SearchRateLimitUnauthenticated,
	}, nil
}

// restoreRateLimits puts back what [disableRateLimiting] read, and does
// nothing when it kept nothing or the instance already holds it, as it does
// when GitLab refused the change.
func restoreRateLimits(inst *instance) error {
	if inst.rateLimits == nil {
		return nil
	}
	now, err := readRateLimits(inst.client)
	if err != nil {
		return err
	}
	if reflect.DeepEqual(now, inst.rateLimits) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	if _, _, err = inst.client.GL().Settings.UpdateSettings(inst.rateLimits, gl.WithContext(ctx)); err != nil {
		return fmt.Errorf("writing the application settings: %w", err)
	}
	log.Println("e2e: the instance's own rate limits are back")
	return nil
}

// reportRateLimits restores the rate limits and says whether that worked. A
// failure prints the request that puts them back by hand, since the instance
// is left without them.
func reportRateLimits(inst *instance) bool {
	err := restoreRateLimits(inst)
	if err != nil {
		log.Printf("e2e: RATE LIMITS LEFT OFF: %v\n  put them back with PUT /api/v4/application/settings and this body: %s",
			err, rateLimitsBody(inst.rateLimits))
	}
	return err == nil
}

// rateLimitsBody renders limits as the JSON body GitLab takes them in.
func rateLimitsBody(limits *gl.UpdateSettingsOptions) string {
	// It fails on a date alone, and [readRateLimits] sets booleans and
	// integers.
	body, _ := json.Marshal(limits) //nolint:errchkjson // see above
	return string(body)
}

// interruptedExitCode is what a shell gives a process a Ctrl-C ended.
const interruptedExitCode = 130

// exitProcess is os.Exit, a variable so the harness's own tests can see the
// process end.
var exitProcess = os.Exit

// restoreOnSignal waits for one signal, puts the rate limits back and ends
// the process. Without it a Ctrl-C would end the binary on the spot, before
// [runState.finish]. Another signal while it works ends the process at once.
//
// It reads nothing before written is closed, which [disableRateLimiting] does
// once its own write was answered: until then the instance can still hold what
// its owner had set, which reads as nothing to put back, and lose it after.
func restoreOnSignal(inst *instance, signals chan os.Signal, written <-chan struct{}) {
	received := <-signals
	signal.Stop(signals)
	log.Printf("e2e: %v: putting the instance's rate limits back before this run exits", received)
	<-written
	reportRateLimits(inst)
	exitProcess(interruptedExitCode)
}

// The bounds the Docker warm-up runs under.
const (
	apiWarmupTimeout      = 60 * time.Second
	apiWarmupConcurrency  = 10
	apiWarmupSuccessRuns  = 3
	apiWarmupProbeTimeout = 5 * time.Second
)

// waitForAPIStable holds the run back until GitLab answers a burst of parallel
// requests without dropping any, three rounds running.
//
// A Docker GitLab reports ready while its nginx and puma workers are still
// warming up, and the first thing this suite does is exactly the burst they
// are not ready for. Waiting here turns a scatter of connection resets across
// unrelated tests into one wait with a name.
func waitForAPIStable(client *gitlabclient.Client, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	successRuns := 0
	for time.Now().Before(deadline) {
		var wg sync.WaitGroup
		errs := make([]error, apiWarmupConcurrency)
		for i := range apiWarmupConcurrency {
			wg.Go(func() {
				ctx, cancel := context.WithTimeout(context.Background(), apiWarmupProbeTimeout)
				defer cancel()
				_, errs[i] = client.Ping(ctx)
			})
		}
		wg.Wait()

		if slicesContainError(errs) {
			successRuns = 0
			log.Println("e2e: API warm-up: some connections were dropped, retrying")
			time.Sleep(2 * time.Second)
			continue
		}
		successRuns++
		if successRuns >= apiWarmupSuccessRuns {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("the GitLab API was not stable after %v of concurrent probing", timeout)
}

// slicesContainError reports whether any probe of one warm-up round failed.
func slicesContainError(errs []error) bool {
	for _, err := range errs {
		if err != nil {
			return true
		}
	}
	return false
}

// materializeNotificationAttempts bounds the retries the notification row gets.
const materializeNotificationAttempts = 3

// materializeGlobalNotificationSetting forces the authenticated user's global
// notification row to exist before any test runs.
//
// GitLab creates that row lazily, inside the read: the model does a
// find_or_initialize_by and saves an unpersisted record, so even a plain GET
// writes. Two concurrent readers therefore both insert and the loser is
// refused with a uniqueness error on a request that only read. Reading it once
// here, alone, closes that window for the whole run.
//
// It is defense in depth rather than the mechanism: the tests that change the
// setting hold LockCurrentUserState. A failure is therefore logged and never
// fatal.
func materializeGlobalNotificationSetting(client *gitlabclient.Client) {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()

	var err error
	for attempt := 1; attempt <= materializeNotificationAttempts; attempt++ {
		if _, _, err = client.GL().NotificationSettings.GetGlobalSettings(gl.WithContext(ctx)); err == nil {
			return
		}
		if attempt < materializeNotificationAttempts {
			time.Sleep(time.Duration(attempt) * time.Second)
		}
	}
	log.Printf("e2e: could not materialize the global notification setting after %d attempts: %v; "+
		"the lock still serializes the tests that use it", materializeNotificationAttempts, err)
}

// resourceSnapshot is what the instance held before the run, so a run against
// an instance somebody else owns can prove it left everything alone.
type resourceSnapshot struct {
	groups   map[int64]string
	projects map[int64]string
}

// snapshotPageSize is how many objects each listing page carries.
const snapshotPageSize = 100

// captureSnapshot records the instance's groups and projects, and refuses the
// run when it cannot: a guard that silently did not run would be worse than no
// guard, because the run would be believed.
func captureSnapshot(inst *instance) {
	snapshot, err := snapshotState(inst.client)
	if err != nil {
		log.Printf("e2e: could not snapshot the instance's existing resources: %v", err)
		return
	}
	inst.snapshot = snapshot
	log.Printf("e2e: snapshot captured: %d groups, %d projects", len(snapshot.groups), len(snapshot.projects))
}

// snapshotState lists every group and project the token can see.
func snapshotState(client *gitlabclient.Client) (*resourceSnapshot, error) {
	snapshot := &resourceSnapshot{groups: map[int64]string{}, projects: map[int64]string{}}

	var page int64 = 1
	for page != 0 {
		opts := &gl.ListGroupsOptions{}
		opts.Page = page
		opts.PerPage = snapshotPageSize
		groups, resp, err := client.GL().Groups.ListGroups(opts)
		if err != nil {
			return nil, fmt.Errorf("listing groups (page %d): %w", page, err)
		}
		for _, group := range groups {
			snapshot.groups[group.ID] = group.FullPath
		}
		page = resp.NextPage
	}

	page = 1
	for page != 0 {
		opts := &gl.ListProjectsOptions{}
		opts.Page = page
		opts.PerPage = snapshotPageSize
		projects, resp, err := client.GL().Projects.ListProjects(opts)
		if err != nil {
			return nil, fmt.Errorf("listing projects (page %d): %w", page, err)
		}
		for _, project := range projects {
			snapshot.projects[project.ID] = project.PathWithNamespace
		}
		page = resp.NextPage
	}

	return snapshot, nil
}

// verifySnapshot re-reads the instance and reports what the run changed about
// resources it did not create.
func verifySnapshot(client *gitlabclient.Client, before *resourceSnapshot) error {
	current, err := snapshotState(client)
	if err != nil {
		return fmt.Errorf("re-reading the instance: %w", err)
	}
	if changes := snapshotDifferences(before, current); len(changes) > 0 {
		return fmt.Errorf("%d resources this run did not create were changed or deleted:\n  %s",
			len(changes), strings.Join(changes, "\n  "))
	}
	return nil
}

// snapshotDifferences names every group and project that disappeared or was
// renamed between the two readings, leaving out every one whose name carries
// a run identifier the harness minted. An object named by an E2E_RUN_ID
// override is not recognized by [namedAfterARun] and is counted like any other.
//
// Such an object is another run's, never the instance owner's: the snapshot
// is taken before this run creates anything, so whatever carries a run
// identifier the harness minted at that point was made by a run that had
// already started. That run's own cleanup, its exit sweep or a make
// e2e-clean-orphans run beside this one may remove it while this run goes,
// and none of those is this run changing a resource it does not own. Counted,
// it would fail a self-hosted run whenever the orphan sweep, which is dated to
// leave a run still going alone, took an older run's leftover while this one
// went. No date is compared, since every such object predates this run's
// snapshot by construction.
func snapshotDifferences(before, current *resourceSnapshot) []string {
	changes := kindDifferences("group", before.groups, current.groups)
	return append(changes, kindDifferences("project", before.projects, current.projects)...)
}

// kindDifferences is snapshotDifferences for one kind of object, named kind
// in what it reports.
//
// The comparisons are if statements rather than switch cases on purpose: a
// case expression lies outside every block the coverage profile counts, so a
// mutation of it is reported as covered by nothing however many tests reach
// it.
func kindDifferences(kind string, before, current map[int64]string) []string {
	var changes []string
	for id, path := range before {
		if namedAfterARun(path) {
			continue
		}
		now, found := current[id]
		if !found {
			changes = append(changes, fmt.Sprintf("%s %q (ID=%d): missing", kind, path, id))
			continue
		}
		if now != path {
			changes = append(changes, fmt.Sprintf("%s ID=%d renamed: %q to %q", kind, id, path, now))
		}
	}
	return changes
}

// namedAfterARun reports whether a path carries a run identifier the harness
// minted, which a project inside a run's group does through its namespace.
func namedAfterARun(path string) bool {
	_, minted := MintedRunStart(path)
	return minted
}
