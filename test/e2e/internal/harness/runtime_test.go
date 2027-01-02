// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// runtime_test.go covers the guard: which instances each requirement accepts,
// and what a refusal tells the person reading it.

package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/e2erelease"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
)

// releasesAroundTheTable spells the releases the release rule is asked about
// from the table this build carries, so the tests follow a re-record: the
// table's own release, the prerelease right after it, a release one major
// newer, and one one major older.
func releasesAroundTheTable(t *testing.T) (recorded, listingOnly, newer, older string) {
	t.Helper()
	table := actiongrants.Table()
	majorText, _, _ := strings.Cut(table.Bucket, ".")
	major, err := strconv.Atoi(majorText)
	if err != nil {
		t.Fatalf("the table's bucket %q does not start with a major", table.Bucket)
	}
	listingOnly = e2erelease.NextPrerelease(table.Bucket)
	if listingOnly == "" {
		t.Fatalf("the table's bucket %q is no major.minor", table.Bucket)
	}
	return table.Version, listingOnly, fmt.Sprintf("%d.0.0-ee", major+1), fmt.Sprintf("%d.0.0", major-1)
}

// TestCheckRelease_EachVerdict_RefusesOnlyWhatTheRunStopsOn holds the
// harness's half of issue 1155 to the release rule: a release newer than the
// table and a version that does not parse are refused with the rule's own
// text, while the table's release, the prerelease right after it and an
// older release go ahead, each logging the one line that says which state the
// run's fine-grained sessions are in.
func TestCheckRelease_EachVerdict_RefusesOnlyWhatTheRunStopsOn(t *testing.T) {
	recorded, listingOnly, newer, older := releasesAroundTheTable(t)
	cases := []struct {
		name, version string
		refused       []string
		logged        string
	}{
		{name: "the table's release", version: recorded, logged: "the listing and the calls (phase B)"},
		{name: "the prerelease right after", version: listingOnly, logged: "the listing alone"},
		{name: "an older release", version: older, logged: "phase A"},
		{name: "a newer release", version: newer, refused: []string{"GitLab " + newer + " is newer", "make gen-api-live", "make gen-action-grants"}},
		{name: "a version that does not parse", version: "unknown", refused: []string{`"unknown"`, "does not start with a major.minor"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLog(t)
			refusal := checkRelease(tc.version)
			if tc.refused == nil {
				if refusal != "" {
					t.Fatalf("checkRelease(%q) refused the run:\n%s", tc.version, refusal)
				}
				if got := logs.String(); !strings.Contains(got, "e2e: GitLab "+tc.version) || !strings.Contains(got, tc.logged) {
					t.Errorf("checkRelease(%q) logged %q, want one line naming the release and %q", tc.version, got, tc.logged)
				}
				return
			}
			for _, want := range tc.refused {
				if !strings.Contains(refusal, want) {
					t.Errorf("checkRelease(%q) refused with a text that does not mention %q:\n%s", tc.version, want, refusal)
				}
			}
			if got := logs.String(); got != "" {
				t.Errorf("checkRelease(%q) logged %q besides refusing; the refusal is logged once, by the refusal itself", tc.version, got)
			}
		})
	}
}

// TestGuardMessage_EveryRuntime_RefusesOnlyTheWrongOnes is the table the guard
// exists for: four requirements against the three runtimes this suite runs
// on.
//
// The unlicensed EE image is the row worth having. It reports Enterprise
// Edition on its version endpoint and has no license, so a rule written on the
// edition flag would send the licensed package at it and the Free package away
// from it, both wrong. The tier is what decides, and this pins that. Only the
// package of the Free actions Community Edition does not have goes by the flag.
func TestGuardMessage_EveryRuntime_RefusesOnlyTheWrongOnes(t *testing.T) {
	ce := runtimeFacts{URL: "http://gitlab.test", Version: "18.0.0", Tier: edition.Free}
	eeUnlicensed := runtimeFacts{URL: "http://gitlab.test", Version: "18.0.0-ee", Enterprise: true, Tier: edition.Free}
	eeLicensed := runtimeFacts{
		URL: "http://gitlab.test", Version: "18.0.0-ee", Enterprise: true,
		Tier: edition.Ultimate, TierConfirmed: true,
	}

	cases := []struct {
		name    string
		facts   runtimeFacts
		req     Requirement
		refused bool
	}{
		{name: "any on a CE image", facts: ce, req: Any},
		{name: "any on an unlicensed EE image", facts: eeUnlicensed, req: Any},
		{name: "any on a licensed instance", facts: eeLicensed, req: Any},
		{name: "free on a CE image", facts: ce, req: Free},
		{name: "free on an unlicensed EE image", facts: eeUnlicensed, req: Free},
		{name: "free on a licensed instance", facts: eeLicensed, req: Free, refused: true},
		{name: "licensed on a CE image", facts: ce, req: Licensed, refused: true},
		{name: "licensed on an unlicensed EE image", facts: eeUnlicensed, req: Licensed, refused: true},
		{name: "licensed on a licensed instance", facts: eeLicensed, req: Licensed},
		{name: "an enterprise build on a CE image", facts: ce, req: EnterpriseBuild, refused: true},
		{name: "an enterprise build on an unlicensed EE image", facts: eeUnlicensed, req: EnterpriseBuild},
		{name: "an enterprise build on a licensed instance", facts: eeLicensed, req: EnterpriseBuild},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			message := guardMessage(testCase.facts, testCase.req, "common")
			if testCase.refused && message == "" {
				t.Fatalf("%s was accepted, want a refusal", testCase.name)
			}
			if !testCase.refused && message != "" {
				t.Fatalf("%s was refused:\n%s", testCase.name, message)
			}
		})
	}
}

// TestGuardMessage_Refusal_NamesWhatToDoAboutIt checks the content of the
// block, which is the whole value of the guard.
//
// A refusal that only said "wrong runtime" would be no better than the wall of
// 404s it replaces. It names the instance, its version and edition, the tier
// it found, what the package needs, the target that provides it and the escape
// hatch, so the reader can act on the message alone.
func TestGuardMessage_Refusal_NamesWhatToDoAboutIt(t *testing.T) {
	facts := runtimeFacts{URL: "http://gitlab.test:8929", Version: "18.0.0", Tier: edition.Free}

	message := guardMessage(facts, Licensed, "ee")

	for _, fragment := range []string{
		"ee package",
		"http://gitlab.test:8929",
		"18.0.0",
		"Community Edition",
		"free (nothing answered)",
		"licensed (Premium or Ultimate)",
		"make test-e2e-ee",
		envRuntimeMismatch + "=skip",
	} {
		t.Run(fragment, func(t *testing.T) {
			if !strings.Contains(message, fragment) {
				t.Fatalf("the refusal does not name %q:\n%s", fragment, message)
			}
		})
	}
}

// TestGuardMessage_FreeRefusal_PointsAtTheUnlicensedTarget checks the other
// direction, where the reader is holding a licensed instance and the package
// needs one without a license.
func TestGuardMessage_FreeRefusal_PointsAtTheUnlicensedTarget(t *testing.T) {
	facts := runtimeFacts{URL: "http://gitlab.test", Version: "18.0.0-ee", Enterprise: true, Tier: edition.Premium, TierConfirmed: true}

	message := guardMessage(facts, Free, "ce")

	if !strings.Contains(message, "      make test-e2e-ce\n") {
		t.Fatalf("the refusal should point at the unlicensed target:\n%s", message)
	}
	if !strings.Contains(message, "premium (answered)") {
		t.Fatalf("the refusal should say GitLab answered for the tier:\n%s", message)
	}
}

// TestGuardMessage_EnterpriseBuildRefusal_PointsAtTheTargetWithoutALicense
// checks that a Community Edition instance handed the package of the Free
// actions it does not have is told the target that needs no license for them.
func TestGuardMessage_EnterpriseBuildRefusal_PointsAtTheTargetWithoutALicense(t *testing.T) {
	message := guardMessage(runtimeFacts{URL: "http://gitlab.test", Version: "19.7.0", Tier: edition.Free}, EnterpriseBuild, "eebuild")
	for _, want := range []string{"      make test-e2e-ee-free\n", "an Enterprise Edition build, licensed or not", "Community Edition"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(message, want) {
				t.Errorf("the refusal does not say %q:\n%s", want, message)
			}
		})
	}
}

// TestRequirementString_EveryValue_NamesItself checks that a requirement reads
// as itself in the refusal block and in a record, including the value nothing
// should produce.
func TestRequirementString_EveryValue_NamesItself(t *testing.T) {
	cases := []struct {
		req         Requirement
		says, token string
	}{
		{Any, "any runtime", "any"},
		{Free, "free", "free"},
		{Licensed, "licensed", "licensed"},
		{EnterpriseBuild, "an Enterprise Edition build", "enterprise-build"},
		{Requirement(99), "unknown", "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.token, func(t *testing.T) {
			if got := tc.req.String(); !strings.Contains(got, tc.says) {
				t.Errorf("Requirement(%d).String() = %q, want it to contain %q", tc.req, got, tc.says)
			}
			if got := tc.req.token(); got != tc.token {
				t.Errorf("Requirement(%d).token() = %q, want %q", tc.req, got, tc.token)
			}
		})
	}
}

// TestRequirementSatisfies_UnknownValue_AcceptsNothing checks that a
// requirement nothing produces refuses rather than admits.
//
// The default of a switch over a small enum is the branch a future value lands
// in, and admitting by default would run a package against a runtime nobody
// had checked.
func TestRequirementSatisfies_UnknownValue_AcceptsNothing(t *testing.T) {
	if Requirement(99).satisfies(runtimeFacts{Tier: edition.Ultimate}) {
		t.Fatal("an unknown requirement accepted an instance")
	}
}

// TestMissingCredentialsMessage_NoInstance_NamesEveryConfigurationSource
// checks what a run with nothing configured is told.
//
// This is the first thing a new contributor sees, so it lists the four places
// the configuration can come from and their order rather than naming one.
func TestMissingCredentialsMessage_NoInstance_NamesEveryConfigurationSource(t *testing.T) {
	message := missingCredentialsMessage("common")

	for _, fragment := range []string{"common package", envGitLabURL, envGitLabToken, envEnvFile, ".env.docker", ".env"} {
		t.Run(fragment, func(t *testing.T) {
			if !strings.Contains(message, fragment) {
				t.Fatalf("the message does not name %q:\n%s", fragment, message)
			}
		})
	}
}

// TestUnreachableMessage_FailedProbe_NamesTheInstanceAndNotTheToken checks
// that a connection failure says which instance would not answer and never
// quotes the credential.
func TestUnreachableMessage_FailedProbe_NamesTheInstanceAndNotTheToken(t *testing.T) {
	message := unreachableMessage("ce", "http://gitlab.test", errors.New("connection refused"))

	if !strings.Contains(message, "http://gitlab.test") || !strings.Contains(message, "connection refused") {
		t.Fatalf("the message should name the instance and the error:\n%s", message)
	}
	if strings.Contains(strings.ToLower(message), "token") {
		t.Fatalf("the message should not mention the credential:\n%s", message)
	}
}

// TestSnapshotDifferences_MissingAndRenamed_ReportsBoth checks the guard that
// protects an instance the run does not own.
//
// A deleted resource and a renamed one are different failures and both are
// worth the words: a rename is usually a test that took a name it should have
// scoped to its run.
func TestSnapshotDifferences_MissingAndRenamed_ReportsBoth(t *testing.T) {
	before := &resourceSnapshot{
		groups:   map[int64]string{1: "team", 2: "kept"},
		projects: map[int64]string{10: "team/app", 11: "team/kept"},
	}
	current := &resourceSnapshot{
		groups:   map[int64]string{2: "kept-renamed"},
		projects: map[int64]string{10: "team/app", 11: "team/kept"},
	}

	changes := snapshotDifferences(before, current)

	if len(changes) != 2 {
		t.Fatalf("changes = %v, want the missing group and the renamed one", changes)
	}
	joined := strings.Join(changes, "\n")
	if !strings.Contains(joined, `group "team" (ID=1): missing`) {
		t.Fatalf("the missing group is not reported:\n%s", joined)
	}
	if !strings.Contains(joined, `group ID=2 renamed: "kept" to "kept-renamed"`) {
		t.Fatalf("the renamed group is not reported:\n%s", joined)
	}
}

// TestSnapshotDifferences_ProjectChanges_ReportsThem checks the same two
// classes for projects, which is what a run creates most of.
func TestSnapshotDifferences_ProjectChanges_ReportsThem(t *testing.T) {
	before := &resourceSnapshot{
		groups:   map[int64]string{},
		projects: map[int64]string{10: "team/app", 11: "team/lib"},
	}
	current := &resourceSnapshot{
		groups:   map[int64]string{},
		projects: map[int64]string{11: "team/lib-renamed"},
	}

	changes := strings.Join(snapshotDifferences(before, current), "\n")

	if !strings.Contains(changes, `project "team/app" (ID=10): missing`) {
		t.Fatalf("the missing project is not reported:\n%s", changes)
	}
	if !strings.Contains(changes, `project ID=11 renamed: "team/lib" to "team/lib-renamed"`) {
		t.Fatalf("the renamed project is not reported:\n%s", changes)
	}
}

// TestSnapshotDifferences_AnotherRunsObjectsGone_ReportsOnlyTheOwners checks
// that a self-hosted run is not failed for what happened to another run's
// objects while it went.
//
// Every object below that carries a minted run identifier was already on the
// instance when this run took its snapshot, so another run made it, and make
// e2e-clean-orphans, that run's exit sweep or its own cleanup may take it
// while this run goes: missing, or renamed the way a group marked for
// deletion is. A project inside such a run's group carries the identifier
// through its namespace. The owner's group and project are still reported,
// and so is an object whose identifier an E2E_RUN_ID override made
// undatable, since nothing says whose it is.
func TestSnapshotDifferences_AnotherRunsObjectsGone_ReportsOnlyTheOwners(t *testing.T) {
	const olderRun = "20260912t101500z-0123456789-common"
	runGroup := "grp-" + olderRun + "-abc-1"
	before := &resourceSnapshot{
		groups: map[int64]string{
			1: "team",
			2: runGroup,
			3: "e2e-world-group-" + olderRun + "-def-2",
			4: "grp-x" + olderRun + "-abc-3",
		},
		projects: map[int64]string{
			10: "team/app",
			11: runGroup + "/app",
			12: "root/proj-" + olderRun + "-abc-4",
		},
	}
	current := &resourceSnapshot{
		groups:   map[int64]string{3: "e2e-world-group-" + olderRun + "-def-2-deletion_scheduled-3"},
		projects: map[int64]string{},
	}

	changes := snapshotDifferences(before, current)

	slices.Sort(changes)
	want := []string{
		`group "grp-x` + olderRun + `-abc-3" (ID=4): missing`,
		`group "team" (ID=1): missing`,
		`project "team/app" (ID=10): missing`,
	}
	if !slices.Equal(changes, want) {
		t.Errorf("changes = %q, want only the owner's objects and the undatable one: %q", changes, want)
	}
}

// TestSnapshotDifferences_NothingChanged_ReportsNothing checks the passing
// case, which is what every run against somebody's own instance should
// produce.
func TestSnapshotDifferences_NothingChanged_ReportsNothing(t *testing.T) {
	snapshot := &resourceSnapshot{groups: map[int64]string{1: "team"}, projects: map[int64]string{10: "team/app"}}

	if changes := snapshotDifferences(snapshot, snapshot); len(changes) != 0 {
		t.Fatalf("changes = %v, want none", changes)
	}
}

// TestInstanceCleanupBudget_LicensedInstance_GetsLonger checks the budget a
// test's undo work runs under.
//
// A licensed instance deletes projects and groups measurably more slowly, and
// a cleanup cut short leaves resources the next run trips over.
func TestInstanceCleanupBudget_LicensedInstance_GetsLonger(t *testing.T) {
	free := &instance{facts: runtimeFacts{Tier: edition.Free}}
	licensed := &instance{facts: runtimeFacts{Tier: edition.Ultimate}}

	if free.cleanupBudget() != cleanupBudget {
		t.Fatalf("free budget = %s, want %s", free.cleanupBudget(), cleanupBudget)
	}
	if licensed.cleanupBudget() != enterpriseCleanupBudget {
		t.Fatalf("licensed budget = %s, want %s", licensed.cleanupBudget(), enterpriseCleanupBudget)
	}
}

// TestInstanceDockerMode_ModeSetting_DecidesIt checks the one switch that
// turns the snapshot guard off and the API warm-up on.
func TestInstanceDockerMode_ModeSetting_DecidesIt(t *testing.T) {
	cases := map[string]bool{"docker": true, "Docker": true, "": false, "self-hosted": false}
	for value, want := range cases {
		t.Run("mode "+value, func(t *testing.T) {
			inst := testInstance(runtimeFacts{}, map[string]string{envMode: value})
			if got := inst.dockerMode(); got != want {
				t.Fatalf("dockerMode() with %s=%q = %t, want %t", envMode, value, got, want)
			}
		})
	}
}

// TestSlicesContainError_OneFailedProbe_IsEnough checks the warm-up's own
// verdict: a round with any dropped connection is not a stable round.
func TestSlicesContainError_OneFailedProbe_IsEnough(t *testing.T) {
	if slicesContainError([]error{nil, nil, nil}) {
		t.Fatal("a round with no failures was reported as failed")
	}
	if !slicesContainError([]error{nil, errors.New("connection reset"), nil}) {
		t.Fatal("a round with one dropped connection was reported as clean")
	}
}

// TestDisableRateLimiting_SearchLimits_AreTurnedOff checks that the run turns
// off the limits GitLab counts searches under beside its throttles, with the 0
// GitLab reads as no limit rather than by leaving them out.
func TestDisableRateLimiting_SearchLimits_AreTurnedOff(t *testing.T) {
	var sent map[string]any
	stub := startStubGitLab(t, stubRoute{pattern: "PUT /api/v4/application/settings", handler: func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("the settings sent do not decode: %v", err)
		}
		writeStubJSON(w, map[string]any{})
	}})
	client, err := gitlabclient.NewClientWithTokenRetries(stub.URL, stubToken, false, true)
	if err != nil {
		t.Fatalf("building a client for the stub: %v", err)
	}

	inst := testInstance(runtimeFacts{}, map[string]string{envMode: "docker"})
	inst.client = client
	disableRateLimiting(inst)

	for _, name := range []string{"search_rate_limit", "search_rate_limit_unauthenticated"} {
		t.Run(name, func(t *testing.T) {
			if got, present := sent[name]; !present || got != float64(0) {
				t.Errorf("%s was sent as %v (present: %t), want 0", name, got, present)
			}
		})
	}
	// The stack is torn down after the run, so nothing is read from it and
	// nothing is put back.
	if inst.rateLimits != nil {
		t.Errorf("a Docker run keeps limits to put back: %+v", inst.rateLimits)
	}
}

// rateLimitsStub is a GitLab that stores the application settings a run sends
// it, with what the instance's owner had set.
type rateLimitsStub struct {
	mu       sync.Mutex
	settings map[string]any
	writes   int
	// refuseRead and refuseWrite answer 403 instead.
	refuseRead, refuseWrite bool
	// beforeWrite, when a test sets it, runs as each write arrives, before the
	// stub stores it.
	beforeWrite func()
}

// ownersRateLimits is what the owner of the stub instance had set: every
// throttle the run turns off on, but one the owner keeps off, and the two
// search limits at two figures.
func ownersRateLimits() map[string]any {
	return map[string]any{
		"throttle_authenticated_api_enabled": true, "throttle_authenticated_web_enabled": true,
		"throttle_unauthenticated_api_enabled": true, "throttle_unauthenticated_web_enabled": true,
		"throttle_authenticated_packages_api_enabled": true, "throttle_authenticated_git_lfs_enabled": false,
		"throttle_authenticated_files_api_enabled": true, "throttle_unauthenticated_files_api_enabled": true,
		"throttle_authenticated_deprecated_api_enabled": true, "throttle_unauthenticated_deprecated_api_enabled": true,
		"search_rate_limit": float64(300), "search_rate_limit_unauthenticated": float64(10),
	}
}

// instance returns a self-hosted run's instance pointed at the stub.
func (s *rateLimitsStub) instance(t *testing.T) *instance {
	t.Helper()
	s.settings = ownersRateLimits()
	stub := startStubGitLab(t, stubRoute{pattern: "/api/v4/application/settings", handler: func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && s.beforeWrite != nil {
			s.beforeWrite()
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if refused := (r.Method == http.MethodGet && s.refuseRead) || (r.Method == http.MethodPut && s.refuseWrite); refused {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPut {
			s.writes++
			if err := json.NewDecoder(r.Body).Decode(&s.settings); err != nil {
				t.Errorf("the settings sent do not decode: %v", err)
			}
		}
		writeStubJSON(w, s.settings)
	}})
	client, err := gitlabclient.NewClientWithTokenRetries(stub.URL, stubToken, false, true)
	if err != nil {
		t.Fatalf("building a client for the stub: %v", err)
	}
	// The interrupt handler a self-hosted run installs is this process's own.
	t.Cleanup(func() { signal.Reset(os.Interrupt, syscall.SIGTERM) })
	inst := testInstance(runtimeFacts{}, nil)
	inst.client = client
	return inst
}

// stored returns the settings as they are and how many writes changed them.
func (s *rateLimitsStub) stored() (settings map[string]any, writes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.settings), s.writes
}

// TestRateLimits_SelfHostedRun_ArePutBackWhenItEnds holds a run against an
// instance somebody else owns to leaving its throttles and search limits as
// they were, whether its tests passed or failed, and to keeping their verdict.
func TestRateLimits_SelfHostedRun_ArePutBackWhenItEnds(t *testing.T) {
	for name, code := range map[string]int{"a run that passed": 0, "a run that failed": 1} {
		t.Run(name, func(t *testing.T) {
			captureLog(t)
			var gitlab rateLimitsStub
			run := &runState{inst: gitlab.instance(t)}

			disableRateLimiting(run.inst)
			during, _ := gitlab.stored()
			for setting, value := range during {
				if value != false && value != float64(0) {
					t.Errorf("%s is %v while the run goes, want it off", setting, value)
				}
			}
			if got := run.finish(code); got != code {
				t.Errorf("finish(%d) = %d, want the tests' own verdict", code, got)
			}
			if after, _ := gitlab.stored(); !maps.Equal(after, ownersRateLimits()) {
				t.Errorf("the run left %v, want what the owner had set: %v", after, ownersRateLimits())
			}
		})
	}
}

// TestRateLimits_AnInstanceTheRunMayNotRead_IsNotChanged holds a run that
// cannot read what it would have to put back to changing nothing and to
// saying so.
func TestRateLimits_AnInstanceTheRunMayNotRead_IsNotChanged(t *testing.T) {
	logged := captureLog(t)
	gitlab := rateLimitsStub{refuseRead: true}
	run := &runState{inst: gitlab.instance(t)}

	disableRateLimiting(run.inst)

	if got := run.finish(0); got != 0 {
		t.Errorf("finish(0) = %d, want 0: the run changed nothing", got)
	}
	if _, writes := gitlab.stored(); writes != 0 {
		t.Errorf("the run wrote the settings %d time(s), want none", writes)
	}
	if !strings.Contains(logged.String(), "rate limiting stays as it is") {
		t.Errorf("the log does not say the limits stay:\n%s", logged.String())
	}
}

// TestRateLimits_AWriteGitLabRefuses_LeavesNothingToPutBack checks that a run
// whose change GitLab refused does not write the settings at its end, which
// GitLab would refuse as well and would fail a run that changed nothing.
func TestRateLimits_AWriteGitLabRefuses_LeavesNothingToPutBack(t *testing.T) {
	logged := captureLog(t)
	gitlab := rateLimitsStub{refuseWrite: true}
	run := &runState{inst: gitlab.instance(t)}

	disableRateLimiting(run.inst)

	if got := run.finish(0); got != 0 {
		t.Errorf("finish(0) = %d, want 0: GitLab refused the change, so there is nothing to put back:\n%s", got, logged.String())
	}
}

// TestRateLimits_ThatCannotBePutBack_FailTheRunAndAreNamed holds a run that
// leaves the instance without its limits to failing and to printing the body
// that puts them back by hand.
func TestRateLimits_ThatCannotBePutBack_FailTheRunAndAreNamed(t *testing.T) {
	refusals := map[string]func(*rateLimitsStub){
		"the write refused": func(s *rateLimitsStub) { s.refuseWrite = true },
		"the read refused":  func(s *rateLimitsStub) { s.refuseRead = true },
	}
	for name, refuse := range refusals {
		t.Run(name, func(t *testing.T) {
			var gitlab rateLimitsStub
			run := &runState{inst: gitlab.instance(t)}
			captureLog(t)
			disableRateLimiting(run.inst)
			logged := captureLog(t)
			gitlab.mu.Lock()
			refuse(&gitlab)
			gitlab.mu.Unlock()

			if got := run.finish(0); got != 1 {
				t.Errorf("finish(0) = %d, want 1 for an instance left without its limits", got)
			}
			for _, want := range []string{`"search_rate_limit":300`, `"throttle_authenticated_git_lfs_enabled":false`, "PUT /api/v4/application/settings"} {
				if !strings.Contains(logged.String(), want) {
					t.Errorf("the log does not carry %s:\n%s", want, logged.String())
				}
			}
		})
	}
}

// TestRateLimits_AnInterruptedRun_ArePutBackBeforeItExits checks what a
// Ctrl-C does: the limits go back first and the process ends after, with the
// code a shell gives an interrupt.
func TestRateLimits_AnInterruptedRun_ArePutBackBeforeItExits(t *testing.T) {
	captureLog(t)
	var gitlab rateLimitsStub
	inst := gitlab.instance(t)
	disableRateLimiting(inst)
	previous := exitProcess
	t.Cleanup(func() { exitProcess = previous })
	var exits []int
	exitProcess = func(code int) { exits = append(exits, code) }
	signals := make(chan os.Signal, 1)
	signals <- os.Interrupt
	written := make(chan struct{})
	close(written)

	restoreOnSignal(inst, signals, written)

	if after, _ := gitlab.stored(); !maps.Equal(after, ownersRateLimits()) {
		t.Errorf("an interrupted run left %v, want what the owner had set: %v", after, ownersRateLimits())
	}
	if !slices.Equal(exits, []int{interruptedExitCode}) {
		t.Errorf("the process exited with %v, want %d once", exits, interruptedExitCode)
	}
}

// TestRateLimits_AnInterruptWhileTheyAreTurnedOff_StillPutsThemBack sends this
// process the interrupt as GitLab receives the write that turns the limits
// off, and has GitLab store it a moment later: a run that read the settings in
// between would find the owner's own, put nothing back and exit, and the
// write would land after it.
func TestRateLimits_AnInterruptWhileTheyAreTurnedOff_StillPutsThemBack(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a process cannot send itself an interrupt on Windows")
	}
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatalf("finding this process: %v", err)
	}
	captureLog(t)
	previous := exitProcess
	t.Cleanup(func() { exitProcess = previous })
	exited := make(chan int, 1)
	exitProcess = func(code int) { exited <- code }
	var gitlab rateLimitsStub
	var interrupt sync.Once
	gitlab.beforeWrite = func() {
		interrupt.Do(func() {
			if signalErr := self.Signal(os.Interrupt); signalErr != nil {
				t.Errorf("interrupting this process: %v", signalErr)
			}
			select {
			case code := <-exited:
				t.Errorf("the run exited with %d before GitLab stored the limits it was turning off", code)
				exited <- code
			case <-time.After(300 * time.Millisecond):
			}
		})
	}

	disableRateLimiting(gitlab.instance(t))

	select {
	case code := <-exited:
		if code != interruptedExitCode {
			t.Errorf("the run exited with %d, want %d", code, interruptedExitCode)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the interrupted run never exited")
	}
	if after, _ := gitlab.stored(); !maps.Equal(after, ownersRateLimits()) {
		t.Errorf("the interrupted run left %v, want what the owner had set: %v", after, ownersRateLimits())
	}
}

// TestProbe_ATierLeftUnanswered_FailsTheBootstrap checks that the bootstrap's
// probe stops on a tier GitLab leaves unanswered, naming the step, instead of
// recording the instance as Free.
func TestProbe_ATierLeftUnanswered_FailsTheBootstrap(t *testing.T) {
	stub := startStubGitLab(t, stubRoute{pattern: "/api/v4/license", handler: func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}})
	client, err := gitlabclient.NewClientWithTokenRetries(stub.URL, stubToken, false, true)
	if err != nil {
		t.Fatalf("building a client for the stub: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()

	_, err = probe(ctx, client, stub.URL)

	if err == nil || !strings.Contains(err.Error(), "left license") || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("probe() error = %v, want the unanswered license named and the deadline wrapped", err)
	}
}

// shortTierRetryPause makes the pause between two asks of a provisional tier
// a millisecond for the rest of the test.
func shortTierRetryPause(t *testing.T) {
	t.Helper()
	previous := tierRetryPause
	tierRetryPause = time.Millisecond
	t.Cleanup(func() { tierRetryPause = previous })
}

// TestSettledTier_AStepLeftUnanswered_IsAskedAgainOrRefused checks how the
// harness reads the tier it builds its expectations on: a tier every step
// answered is taken at once, a license that answers on a later ask is asked
// again until it does, and one GitLab keeps leaving unanswered, or a run whose
// time ran out, is refused with the step named rather than taken as the
// instance's Free. A run whose time ran out could not read the version the
// instance plan comes with either, so it names the plan step before the
// license.
func TestSettledTier_AStepLeftUnanswered_IsAskedAgainOrRefused(t *testing.T) {
	shortTierRetryPause(t)

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	cases := []struct {
		name      string
		ctx       context.Context
		failures  int64
		want      edition.Tier
		wantErr   error
		wantNamed string
		wantReads int64
	}{
		{name: "every step answered", ctx: t.Context(), want: edition.Premium, wantReads: 1},
		{name: "the license answered on the third ask", ctx: t.Context(), failures: tierAttempts - 1, want: edition.Premium, wantReads: tierAttempts},
		{name: "the license never answered", ctx: t.Context(), failures: tierAttempts, want: edition.Free, wantNamed: "left license", wantReads: tierAttempts},
		{name: "the time to ask again ran out", ctx: cancelled, want: edition.Free, wantErr: context.Canceled, wantNamed: "left plan, license"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var reads atomic.Int64
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v4/license", func(w http.ResponseWriter, _ *http.Request) {
				if reads.Add(1) <= tc.failures {
					w.WriteHeader(http.StatusBadGateway)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"plan":"premium"}`))
			})
			stub := httptest.NewServer(mux)
			t.Cleanup(stub.Close)
			client, err := gitlabclient.NewClientWithTokenRetries(stub.URL, stubToken, false, true)
			if err != nil {
				t.Fatalf("building a client for the stub: %v", err)
			}

			got, err := settledTier(tc.ctx, client)

			if got != tc.want {
				t.Errorf("settledTier() = %s, want %s", got, tc.want)
			}
			wantRefused := tc.wantNamed != ""
			if (err != nil) != wantRefused || (err != nil && !strings.Contains(err.Error(), tc.wantNamed)) {
				t.Errorf("settledTier() error = %v, want refused %t naming %q", err, wantRefused, tc.wantNamed)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("settledTier() error = %v, want it to wrap %v", err, tc.wantErr)
			}
			if reads.Load() != tc.wantReads {
				t.Errorf("license reads = %d, want %d", reads.Load(), tc.wantReads)
			}
		})
	}
}

// TestProbe_AnInstancePlan_ConfirmsTheTierFreeIncluded holds what the probe
// records from GitLab 19.6 on (issue 1491): the instance plan is an answer for
// any token that may read the metadata, so a free plan is a reading rather
// than the fallback, and TierConfirmed says so. Before, only a paid license
// confirmed a tier, and a Community Edition image's Free was recorded as
// nothing found.
//
// The edition a package of an Enterprise Edition build is let in by is the
// build the same probe read, so an instance that leaves the flag out of its
// version and is told by its license route is let in too.
func TestProbe_AnInstancePlan_ConfirmsTheTierFreeIncluded(t *testing.T) {
	cases := []struct {
		name    string
		version string
		// license is what GET /license refuses with; an instance without one
		// here answers that the route does not exist.
		license   string
		want      edition.Tier
		build     edition.Build
		confirmed bool
	}{
		{name: "an Enterprise Edition its license route tells", version: `{"version":"18.11.0"}`, license: `{"message":"403 Forbidden"}`, want: edition.Free, build: edition.BuildEnterprise},
		{name: "a free plan", version: `{"version":"19.6.1","enterprise":false,"plan":"free"}`, want: edition.Free, build: edition.BuildCommunity, confirmed: true},
		{name: "a free plan without a license", version: `{"version":"19.6.1-ee","enterprise":true,"plan":"free"}`, want: edition.Free, build: edition.BuildEnterprise, confirmed: true},
		{name: "an ultimate plan", version: `{"version":"19.6.1-ee","enterprise":true,"plan":"ultimate"}`, want: edition.Ultimate, build: edition.BuildEnterprise, confirmed: true},
		{name: "a release before the plan", version: `{"version":"19.5.5","enterprise":false}`, want: edition.Free, build: edition.BuildCommunity},
		{name: "a build nothing told", version: `{"version":"18.11.0"}`, license: `<html>refused by a proxy</html>`, want: edition.Free, build: edition.BuildUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.version))
			})
			mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":1,"username":"probe"}`))
			})
			if tc.license != "" {
				mux.HandleFunc("GET /api/v4/license", func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusForbidden)
					_, _ = w.Write([]byte(tc.license))
				})
			}
			stub := httptest.NewServer(mux)
			t.Cleanup(stub.Close)
			client, err := gitlabclient.NewClientWithTokenRetries(stub.URL, stubToken, false, true)
			if err != nil {
				t.Fatalf("building a client for the stub: %v", err)
			}

			facts, err := probe(t.Context(), client, stub.URL)
			if err != nil {
				t.Fatalf("probe() error = %v", err)
			}
			if facts.Tier != tc.want || facts.TierConfirmed != tc.confirmed {
				t.Errorf("probe() tier = %s (confirmed=%t), want %s (confirmed=%t)", facts.Tier, facts.TierConfirmed, tc.want, tc.confirmed)
			}
			if facts.Build != tc.build {
				t.Errorf("probe() build = %s, want %s", facts.Build, tc.build)
			}
			if want := tc.build == edition.BuildEnterprise; EnterpriseBuild.satisfies(facts) != want {
				t.Errorf("the package of an Enterprise Edition build is let in = %t, want %t", !want, want)
			}
		})
	}
}
