// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// Command dockerrun is the Docker lifecycle of one end-to-end run, in one
// place.
//
// Usage:
//
//	go run -tags e2e ./test/e2e/internal/dockerrun <ce|ee|ee-free> [--] <go test arguments>
//
// ce starts gitlab/gitlab-ce with the CI runner, the fixture service and the
// Bitbucket import fixture, and runs the arguments as an unlicensed runtime.
// ee starts gitlab/gitlab-ee with the same, activates it with the cached
// license or the activation code the repository .env carries, and runs the
// arguments as a licensed runtime. ee-free starts gitlab/gitlab-ee as well and
// gives it no license, whatever the settings carry: the instance of a team that
// installed Enterprise Edition and never bought a plan, which has actions and
// params Community Edition has not (ADR-0028). The Bitbucket fixture starts on
// each: the import is a Free action the common package drives on every runtime,
// and a complete run of any of them leaves nothing out.
//
// Everything after the runtime, with an optional -- in front of it, is handed
// to go test through gotestsum: the packages, the -run filter, the timeout.
// The command adds the tag and the two flags every run needs, -p 1 because
// capability locks are process-local and -count=1 because a cached PASS
// records no calls.
//
// It replaced the shell scripts under test/e2e/scripts that did this
// (issue 1114, item 6): run-docker-e2e.sh and the libraries it sourced, the
// provisioning of GitLab, its runner and the Bitbucket fixture, and the
// python3 snippets those carried. The gitlab-rails runner snippets stay Ruby,
// embedded as the strings the provisioning hands the container (rails.go),
// since Ruby is what runs inside GitLab. wait-for-gitlab.sh stays a shell
// script for the one workflow that boots GitLab without this command, and the
// readiness wait here (readiness.go) is its port.
//
// The package comment lives here rather than in a doc.go: every file under
// test/e2e/internal carries the e2e constraint except doc.go, which carries
// none, and a doc.go of package main that a plain build sees would be a main
// package with no main function, which go build ./... refuses.
//
// The stack is torn down whatever happened, and the run's status is the exit
// status; a teardown that failed is reported only when the run passed, so a
// failing run is never mistaken for a failing teardown. An interrupt or a
// SIGTERM ends what is running and still tears the stack down.
//
// Docker follows DOCKER_HOST or the active context, so the stack can run on
// another machine: nothing here bind-mounts a local path or assumes the
// daemon shares this filesystem. Point E2E_DOCKER_GITLAB_URL at the address
// the fixture is reached from; the Bitbucket and registry addresses follow
// its host ([fixture.DeriveHostAddresses]).
//
// The GitLab and runner images are held to the registry without pulling on
// every run (images.go). A run asked to be complete (E2E_GATE_SKIPS=true) is
// started with the external network on unless the caller said otherwise, is
// refused before anything starts when it cannot be complete, holds its skips
// to the declared ones after the tests, and on ce and ee-free runs the throttle
// probe last in a final pass of its own on the same stack (settings.go and gates.go). A
// GitLab newer than the release the fine-grained action table records stops
// every run before the tests. A complete run is held to more on both counts
// (issue 2144): an image the registry could not confirm as the one its tag
// names today stops it before the stack starts, where any other run keeps the
// local image with a warning, and a GitLab other than the table's own release
// stops it before the tests, an older release and the prerelease right after
// the table's included. GitLab's exceptions log is copied into the reports
// before the teardown takes the volume it is on (exceptions.go).
//
// What it needs on the host is Docker with the compose and buildx plugins, Go
// and gotestsum; test/e2e/README.md lists them. It reads JSON, CSV and dotenv
// files itself, so the host needs no python3, and it calls no curl.
//
// Environment, all optional:
//
//	E2E_DOCKER_GITLAB_URL          http://localhost:8929
//	E2E_DOCKER_BITBUCKET_URL       http:// and the GitLab URL's host on port 7990
//	E2E_BITBUCKET                  true; false leaves the Bitbucket fixture out, which a
//	                               run asked to be complete refuses
//	E2E_EXTERNAL_NETWORK           read by the harness; a run asked to be complete sets
//	                               it to true unless the caller set it, and refuses false
//	E2E_AUTH_THROTTLE_PROBE        true lets the throttle probe of test/e2e/gitlab/ce run;
//	                               a run asked to be complete refuses it and sets it to
//	                               true for its final pass alone
//	E2E_KEEP_STACK                 true leaves the stack up after the run, for a look
//	E2E_REPORT_DIR                 dist/e2e-reports, resolved from the repository root
//	E2E_REPORT_NAME                stem of the junit, json and output files: e2e-<runtime>;
//	                               a final pass writes under <stem>-final
//	GITLAB_MCP_TEST_E2E_CALLS_DIR  where the suite records its calls; cleared first, must be absolute
//	E2E_COVER_DIR                  where the children write Go coverage data; cleared first, must be
//	                               absolute, and only useful when the binary was built with -cover
//	E2E_COVERPKG                   packages, comma-separated, whose statements the run's test
//	                               binaries measure into <stem>-coverprofile.out and, on a final
//	                               pass, <stem>-final-coverprofile.out; a complete run stamps
//	                               each beside it as <...>.complete
//	GITLAB_IMAGE                   the image for the runtime: gitlab/gitlab-ce:latest on ce and
//	                               gitlab/gitlab-ee:latest on ee and ee-free; a tag
//	                               is held to the registry, which a complete run stops on when it
//	                               cannot answer, and a digest is never asked
//	GITLAB_RUNNER_IMAGE            the CI runner's image, held the same way; gitlab/gitlab-runner:latest
//	E2E_GATE_SKIPS                 true asks for a complete run
//	GOTESTSUM                      the gotestsum binary; the one on PATH
//	E2E_SERVER_BINARY, E2E_COMMIT  forwarded to the run as they are
//	E2E_GITLAB_EXTERNAL_URL        what the compose file gives GitLab as external_url; the GitLab URL
//	E2E_REGISTRY_EXTERNAL_URL      the registry's: http:// and the GitLab URL's host on port 5050
//	E2E_BITBUCKET_BIND             the address Bitbucket is published on, read off the Bitbucket URL
//	E2E_ENV_FILE                   one more dotenv file a complete run's settings are looked for in
//	E2E_DOCKER_COMPOSE_FILE        the compose file: test/e2e/docker-compose.yml
//	E2E_ENTERPRISE_LICENSE_FILE    the cached Enterprise license: test/e2e/.enterprise-license
//	GITLAB_ACTIVATION_CODE, ENTERPRISE_LICENSE
//	                               an activation code or a legacy license key for ee, looked
//	                               for in the environment and then in the repository .env
//	E2E_ROOT_AUTH_ATTEMPTS, E2E_ROOT_AUTH_INTERVAL
//	                               how long provisioning waits for root's password grant (30, 10s)
//	E2E_RUNNER_INTERNAL_ATTEMPTS, E2E_RUNNER_INTERNAL_INTERVAL
//	                               how long the runner waits to reach GitLab inside the
//	                               compose network (60, 5s)
//	E2E_LDAP_ADMIN_PASSWORD        the LDAP bind password the ee integration is given: ldapadmin
//	REGISTRY_HOST                  where the registry seeds are pushed: localhost:5050
//	E2E_BITBUCKET_INTERNAL_URL     the Bitbucket address GitLab is handed: http://e2e-bitbucket:7990
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
)

// The runtimes a run is started as: a Community Edition image, a licensed
// Enterprise Edition one, and an Enterprise Edition one without a license.
const (
	runtimeCE     = "ce"
	runtimeEE     = "ee"
	runtimeEEFree = "ee-free"
)

// usageLine is how the command is called.
const usageLine = "usage: dockerrun <ce|ee|ee-free> [--] <go test arguments>"

// imageEdition is the edition of the GitLab image a runtime is, as the image
// repositories and tags spell it.
func imageEdition(runtime string) string {
	if runtime == runtimeCE {
		return "ce"
	}
	return "ee"
}

// usageStatus is what a run that was not asked for properly exits with, and
// what a run refused before it starts exits with.
const usageStatus = 2

// testPassGrace is how long a test pass that is asked to stop is given to run
// its exit hooks, which clean up what its packages created, before it is
// killed. The harness's own budgets for those hooks add up to eight minutes.
const testPassGrace = 10 * time.Minute

// orchestrator holds what every step of a run reads and starts things with.
type orchestrator struct {
	// root is the repository root.
	root string
	// stdout and stderr are where the run reports what it does.
	stdout io.Writer
	stderr io.Writer
	// vars is the environment the run started with and what its steps set
	// since, which every child is handed.
	vars map[string]string
	// exec starts programs.
	exec commandRunner
	// http asks GitLab and Bitbucket.
	http *http.Client
	// sleep waits between attempts, returning early when ctx ends.
	sleep func(ctx context.Context, d time.Duration) error
	// randomHex returns n random bytes in hexadecimal.
	randomHex func(n int) string
	// lookPath finds a program on PATH, as command -v does.
	lookPath func(name string) (string, error)
	// homeDir is the user's home, where the Docker CLI keeps its contexts.
	homeDir string
	// now is the current time, which names what a run creates and bounds
	// its waits.
	now func() time.Time
}

// main runs one Docker e2e run and exits with its status.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	status := run(ctx, os.Args[1:])
	stop()
	os.Exit(status)
}

// run builds the orchestrator from the process and runs it.
func run(ctx context.Context, args []string) int {
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "dockerrun: %v\n", err)
		return 1
	}
	home, _ := os.UserHomeDir()
	o := &orchestrator{
		root:      root,
		stdout:    os.Stdout,
		stderr:    os.Stderr,
		vars:      processEnvironment(),
		exec:      execRunner{},
		http:      newHTTPClient(),
		sleep:     sleepContext,
		randomHex: randomHex,
		lookPath:  exec.LookPath,
		homeDir:   home,
		now:       time.Now,
	}
	return o.run(ctx, args)
}

// processEnvironment is the environment this process was started with.
func processEnvironment() map[string]string {
	vars := map[string]string{}
	for _, entry := range os.Environ() {
		if key, value, found := strings.Cut(entry, "="); found {
			vars[key] = value
		}
	}
	return vars
}

// repoRoot walks up from the working directory to the one holding go.mod,
// which go run starts the command in or below.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("resolving the working directory: %w", err)
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("no go.mod above the working directory")
		}
		dir = parent
	}
}

// sleepContext waits d, or until ctx ends, which it reports.
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// randomHex returns n bytes from the system's random source in hexadecimal.
func randomHex(n int) string {
	buf := make([]byte, n)
	_, _ = rand.Read(buf) // crypto/rand.Read never returns an error.
	return hex.EncodeToString(buf)
}

// runConfig is what one run resolved before it starts anything.
type runConfig struct {
	runtime      string
	edition      string
	goTestArgs   []string
	gitlabURL    string
	addresses    fixture.HostAddresses
	complete     bool
	final        *finalPass
	reportDir    string
	reportName   string
	finalName    string
	gotestsum    string
	coverPkg     string
	bitbucket    bool
	keepStack    bool
	compose      []string
	gitlabImage  string
	runnerImage  string
	licenseCache string
	// stamps are the stamps of the passes the run has stamped so far, by the
	// name each takes once the run is known to be complete.
	stamps []string
}

// envDockerFile is the file provisioning writes the run's credentials and
// fixture addresses into, which the test passes read.
func (o *orchestrator) envDockerFile() string {
	return filepath.Join(o.root, "test", "e2e", ".env.docker")
}

// composeFile is the compose file the stack is started from.
func (o *orchestrator) composeFile() string {
	return o.getOr("E2E_DOCKER_COMPOSE_FILE", filepath.Join(o.root, "test", "e2e", "docker-compose.yml"))
}

// resolve reads the arguments and the environment into the run's
// configuration, or returns the status a run asked for wrongly ends with.
func (o *orchestrator) resolve(args []string) (resolved *runConfig, status int) {
	if len(args) == 0 || !slices.Contains([]string{runtimeCE, runtimeEE, runtimeEEFree}, args[0]) {
		fmt.Fprintln(o.stderr, usageLine)
		return nil, usageStatus
	}
	cfg := &runConfig{runtime: args[0], goTestArgs: args[1:]}
	if len(cfg.goTestArgs) > 0 && cfg.goTestArgs[0] == "--" {
		cfg.goTestArgs = cfg.goTestArgs[1:]
	}
	if len(cfg.goTestArgs) == 0 {
		fmt.Fprintln(o.stderr, "dockerrun: no go test arguments; name at least one package")
		fmt.Fprintln(o.stderr, usageLine)
		return nil, usageStatus
	}

	cfg.gitlabURL = o.getOr("E2E_DOCKER_GITLAB_URL", "http://localhost:8929")
	cfg.addresses = fixture.DeriveHostAddresses(cfg.gitlabURL, fixture.HostAddresses{
		BitbucketURL:  o.get("E2E_DOCKER_BITBUCKET_URL"),
		RegistryURL:   o.get("E2E_REGISTRY_EXTERNAL_URL"),
		BitbucketBind: o.get("E2E_BITBUCKET_BIND"),
	})
	if cfg.addresses.Warning != "" {
		fmt.Fprintf(o.stderr, "dockerrun: WARN %s\n", cfg.addresses.Warning)
	}
	cfg.complete = o.get("E2E_GATE_SKIPS") == "true"
	cfg.bitbucket = o.getOr("E2E_BITBUCKET", "true") == "true"
	cfg.keepStack = o.get("E2E_KEEP_STACK") == "true"
	if cfg.complete {
		if final, ok := finalPasses[cfg.runtime]; ok {
			cfg.final = &final
		}
	}

	cfg.reportDir = o.getOr("E2E_REPORT_DIR", "dist/e2e-reports")
	if !filepath.IsAbs(cfg.reportDir) {
		cfg.reportDir = filepath.Join(o.root, cfg.reportDir)
	}
	cfg.reportName = o.getOr("E2E_REPORT_NAME", "e2e-"+cfg.runtime)
	cfg.finalName = cfg.reportName + "-final"
	cfg.gotestsum = o.getOr("GOTESTSUM", "gotestsum")
	cfg.coverPkg = o.get("E2E_COVERPKG")
	cfg.compose = []string{"compose", "-f", o.composeFile()}
	cfg.edition = strings.ToUpper(imageEdition(cfg.runtime))
	if cfg.runtime == runtimeEEFree {
		cfg.edition += " without a license"
	}
	cfg.gitlabImage = o.getOr("GITLAB_IMAGE", "gitlab/gitlab-"+imageEdition(cfg.runtime)+":latest")
	cfg.runnerImage = o.getOr("GITLAB_RUNNER_IMAGE", "gitlab/gitlab-runner:latest")
	cfg.licenseCache = o.licenseCacheFile()
	return cfg, 0
}

// reportPath names one report of the run under the stem it is written with.
func (cfg *runConfig) reportPath(stem, suffix string) string {
	return filepath.Join(cfg.reportDir, stem+suffix)
}

// run is one Docker e2e run, from the settings it is asked for to the
// teardown, and returns the status it exits with.
func (o *orchestrator) run(ctx context.Context, args []string) (status int) {
	cfg, refused := o.resolve(args)
	if cfg == nil {
		return refused
	}
	if cfg.complete && !o.admitCompleteRun() {
		return usageStatus
	}

	// The statement profiles and their stamps go before anything starts,
	// whether or not this run writes them: make e2e-support-coverage merges
	// every profile the report directory holds, so one an earlier run left
	// under this run's names would be folded in as this run's, and a stamp it
	// left would vouch for this run's profile. The final pass's reports go
	// with them, whether or not this run makes one: a stream an earlier run
	// left under those names would read to the skip gate as this run's final
	// pass, and the gate reads a stream that is not there as a final pass that
	// never ran, which is the answer a run that made none must get. A run that
	// cannot remove one stops here, before it has started anything, rather
	// than after a boot that takes minutes.
	stale := []string{
		cfg.reportPath(cfg.finalName, "-junit.xml"),
		cfg.reportPath(cfg.finalName, "-log.json"),
		cfg.reportPath(cfg.finalName, "-output.txt"),
	}
	for _, stem := range []string{cfg.reportName, cfg.finalName} {
		for _, suffix := range []string{coverProfileSuffix, stampSuffix, stampSuffix + pendingSuffix} {
			stale = append(stale, cfg.reportPath(stem, suffix))
		}
	}
	if !o.removeStale(stale...) {
		return 1
	}

	o.set("E2E_GITLAB_EXTERNAL_URL", o.getOr("E2E_GITLAB_EXTERNAL_URL", cfg.gitlabURL))
	if cfg.addresses.RegistryURL != "" {
		o.set("E2E_REGISTRY_EXTERNAL_URL", cfg.addresses.RegistryURL)
	}
	o.set("E2E_BITBUCKET_BIND", cfg.addresses.BitbucketBind)
	o.set("E2E_COMMIT", o.getOr("E2E_COMMIT", o.headCommit(ctx)))
	o.set("GITLAB_IMAGE", cfg.gitlabImage)
	o.set("GITLAB_RUNNER_IMAGE", cfg.runnerImage)

	// runStatus is the status the tests ended with, unset until they have
	// run, so a failure during provisioning exits with its own.
	runStatus := -1
	defer func() {
		status = o.teardown(ctx, cfg, runStatus, status)
	}()

	// An interrupt ends this one, unlike the teardown's: the teardown follows
	// it, and takes down whatever it left, unless E2E_KEEP_STACK=true has the
	// teardown leave the stack as it finds it.
	fmt.Fprintln(o.stdout, "=== Cleaning up previous containers (if any) ===")
	o.composeDown(ctx, cfg, false)

	// After the cleanup, so a container of the previous stack no longer holds
	// the image a pull replaces, and before compose starts anything, so what
	// it starts is the image the tag names today.
	fmt.Fprintln(o.stdout, "=== Checking the GitLab and runner images against their registry ===")
	if failed := o.holdImages(ctx, cfg); failed != 0 {
		return failed
	}

	if failed := o.startStack(ctx, cfg); failed != 0 {
		return failed
	}

	fmt.Fprintln(o.stdout, "=== Waiting for GitLab readiness ===")
	if err := o.waitForGitLab(ctx, cfg.gitlabURL, bootTimeout); err != nil {
		fmt.Fprintf(o.stdout, "ERROR: %v\n", err)
		return 1
	}

	fmt.Fprintln(o.stdout, "=== Setting up test user and token ===")
	if err := o.provisionWithRetries(ctx, cfg); err != nil {
		fmt.Fprintf(o.stderr, "ERROR: %v\n", err)
		return 1
	}

	fmt.Fprintln(o.stdout, "=== Registering GitLab Runner ===")
	if err := o.registerRunner(ctx, cfg); err != nil {
		fmt.Fprintf(o.stdout, "ERROR: %v\n", err)
		return 1
	}

	if cfg.bitbucket {
		// The address is printed because it was derived: a guess that missed
		// leaves the import test skipping, and the log is where that shows.
		fmt.Fprintf(o.stdout, "=== Provisioning Bitbucket import fixture at %s (published on %s) ===\n",
			cfg.addresses.BitbucketURL, cfg.addresses.BitbucketBind)
		o.setupBitbucket(ctx, cfg.addresses.BitbucketURL, 420*time.Second)
	}

	// Read from the instance rather than off the tag, since a tag says what
	// was asked for and this says what answered.
	tested := o.testedGitLabVersion(ctx, cfg.gitlabURL)

	// On every run, before the tests: a GitLab newer than the release the
	// fine-grained action table was recorded from would run every
	// fine-grained session in phase A, and the suite would pass without
	// checking what a grant lists or may call.
	fmt.Fprintf(o.stdout, "=== Holding GitLab %s to the release the fine-grained action table records ===\n", tested)
	// A complete run is held to the table's own release alone.
	if gate := o.gateRelease(ctx, tested, cfg.complete); gate != 0 {
		return gate
	}

	fmt.Fprintf(o.stdout, "=== Running E2E tests (%s) ===\n", cfg.runtime)
	if failed := o.prepareReports(cfg); failed != 0 {
		return failed
	}

	if cfg.complete {
		o.stampPass(ctx, cfg, cfg.reportName)
	}
	runStatus = o.testPass(ctx, cfg, cfg.reportName, tested, nil, cfg.goTestArgs)
	if cfg.final != nil {
		runStatus = runStatusAfterFinalPass(runStatus, o.runFinalPass(ctx, cfg, tested))
	}

	// A complete run is held to the skips it may end with as well. It runs
	// whatever the tests did, so a failing run still names its undeclared
	// skips, and decides the status only of a run whose tests passed.
	if cfg.complete {
		fmt.Fprintf(o.stdout, "=== Holding the run's skips to the declared ones (%s) ===\n", cfg.runtime)
		finalStream := ""
		if cfg.final != nil {
			finalStream = cfg.reportPath(cfg.finalName, "-log.json")
		}
		gate := o.gateSkips(ctx, cfg.runtime, cfg.reportPath(cfg.reportName, "-log.json"),
			cfg.reportPath(cfg.reportName, "-output.txt"), finalStream)
		runStatus = runStatusAfterGate(runStatus, gate)
	}

	// The stamps of a complete run's profiles take their own names only now,
	// when the run's status says it was complete.
	o.keepCompleteRunStamps(runStatus, cfg.stamps...)
	return runStatus
}

// holdImages holds the GitLab and runner images to their registry, and
// returns the status the run ends with when it must stop there: 1 for a
// complete run with an image the registry could not confirm as the one its
// tag names today, since a complete run tests that image and a kept one may
// be a release weeks old (issue 2144), and 0 otherwise, a run that is not
// complete keeping such an image with a warning. An interrupt stops any run
// there with 1 and says so, without the refusal, since it says nothing about
// the registry.
func (o *orchestrator) holdImages(ctx context.Context, cfg *runConfig) int {
	var unconfirmed []string
	for _, image := range []string{cfg.gitlabImage, cfg.runnerImage} {
		if !o.refreshImage(ctx, image, cfg.complete) {
			unconfirmed = append(unconfirmed, image)
		}
		if err := ctx.Err(); err != nil {
			fmt.Fprintf(o.stderr, "ERROR: interrupted (%v) while checking the images against their registry; the run stops before the stack starts\n", err)
			return 1
		}
	}
	if cfg.complete && len(unconfirmed) > 0 {
		o.refuseUnconfirmedImages(cfg.runtime, unconfirmed)
		return 1
	}
	return 0
}

// stampPass stamps the sources one pass of a complete run measures, when the
// run measures any, and notes the stamp for the end of the run when it was
// written whole.
func (o *orchestrator) stampPass(ctx context.Context, cfg *runConfig, stem string) {
	if cfg.coverPkg == "" {
		return
	}
	if stamp := cfg.reportPath(stem, stampSuffix); o.stampCompleteRun(ctx, cfg.coverPkg, stamp) {
		cfg.stamps = append(cfg.stamps, stamp)
	}
}

// admitCompleteRun prepares a run asked to be complete, and refuses it,
// saying why, when it cannot be one. A complete run calls public URLs unless
// the caller said not to, wherever the harness would have read that, and is
// refused before anything starts when it cannot be complete: its gate would
// fail it for a skip nothing declares, after an hour of tests, and a throttle
// probe switch left on would have its main pass change an instance-wide
// setting beside the other packages, which only its final pass may do.
func (o *orchestrator) admitCompleteRun() bool {
	files := o.completeRunFiles()
	network := o.completeRunExternalNetwork(files)
	o.set("E2E_EXTERNAL_NETWORK", network)
	throttle := o.completeRunValue(throttleProbeSwitch, files)
	if reasons := completeRunRefusal(network, o.getOr("E2E_BITBUCKET", "true"), throttle); len(reasons) > 0 {
		fmt.Fprintln(o.stderr, "ERROR: this run was asked to be complete (E2E_GATE_SKIPS=true) and cannot be:")
		for _, reason := range reasons {
			fmt.Fprintf(o.stderr, "  %s\n", reason)
		}
		fmt.Fprintln(o.stderr, "  A host that cannot give it that runs with E2E_GATE_SKIPS=false, which is not a complete run:")
		fmt.Fprintln(o.stderr, "  its skips are held to nothing, and its record says nothing about what the suite covers.")
		return false
	}
	// Whatever the files say, the main pass of a complete run never runs the
	// throttle probe: the process environment outranks every file the harness
	// reads, so the probe skips there for the reason the skip table declares,
	// and the final pass turns the switch on in its own environment alone.
	o.set(throttleProbeSwitch, "false")
	return true
}

// runFinalPass runs the final pass of a complete run, and returns its status:
// the scenario that changes an instance-wide setting, alone, last, on the
// stack the main pass just ran on, with its switch on in its own environment
// and nowhere else. It runs whatever the main pass ended with, since it is
// last and takes minutes, unless GitLab no longer answers its readiness
// probe; it then leaves no stream, and the gate fails the run for the skip it
// leaves unproven. Its calls are not recorded: the coverage record is joined
// with the main pass's stream, where the probe is the declared skip.
func (o *orchestrator) runFinalPass(ctx context.Context, cfg *runConfig, tested string) int {
	fmt.Fprintf(o.stdout, "=== Final pass: %s alone, after every other test, on the same stack (%s) ===\n", cfg.final.Test, cfg.runtime)
	if err := o.waitForGitLab(ctx, cfg.gitlabURL, finalPassTimeout); err != nil {
		fmt.Fprintf(o.stderr, "ERROR: GitLab no longer answers its readiness probe, so the final pass does not run %s; the skip gate fails the run for the skip it leaves unproven\n", cfg.final.Test)
		return 0
	}
	o.stampPass(ctx, cfg, cfg.finalName)
	return o.testPass(ctx, cfg, cfg.finalName, tested,
		map[string]string{cfg.final.Switch: "true", callsDirVariable: ""},
		[]string{"-timeout", "1800s", "-run", "^" + cfg.final.Test + "$", "./test/e2e/gitlab/" + cfg.final.Package + "/"})
}

// headCommit is the revision the repository is checked out at, which the run
// line records, or unknown where git cannot say, as on a synced copy of the
// tree that carries no .git.
func (o *orchestrator) headCommit(ctx context.Context) string {
	out, status, err := o.output(ctx, command{name: "git", args: []string{"-C", o.root, "rev-parse", "HEAD"}})
	if err != nil || status != 0 || strings.TrimSpace(out) == "" {
		return "unknown"
	}
	return strings.TrimSpace(out)
}

// startStack starts the stack this run asked for, with the Bitbucket profile
// and the activation code where they apply, and returns compose's status.
func (o *orchestrator) startStack(ctx context.Context, cfg *runConfig) int {
	up := append([]string{}, cfg.compose...)
	starting := "ephemeral GitLab " + cfg.edition
	if cfg.bitbucket {
		o.set("E2E_BITBUCKET_ADMIN_PASSWORD", o.randomHex(16))
		up = append(up, "--profile", "bitbucket")
		starting += " and Bitbucket fixture"
	}
	up = append(up, "up", "-d")
	fmt.Fprintf(o.stdout, "=== Starting %s ===\n", starting)
	code := o.activationCode(cfg.runtime)
	if cfg.runtime == runtimeEE {
		switch {
		case code != "":
			fmt.Fprintln(o.stdout, "    Passing Enterprise activation code to GitLab EE container")
		case nonEmptyFile(cfg.licenseCache):
			fmt.Fprintln(o.stdout, "    Reusing cached Enterprise license during setup")
		}
	}
	// The compose file hands an empty activation code to every other runtime.
	env := environOf(withVar(o.vars, "GITLAB_ACTIVATION_CODE", code))
	status, err := o.exec.run(ctx, command{name: "docker", args: up, env: env, stdout: o.stdout, stderr: o.stderr})
	if err != nil {
		fmt.Fprintf(o.stderr, "ERROR: docker could not be started: %v\n", err)
		return 1
	}
	return status
}

// withVar returns a copy of vars with one more variable.
func withVar(vars map[string]string, key, value string) map[string]string {
	copied := make(map[string]string, len(vars)+1)
	maps.Copy(copied, vars)
	copied[key] = value
	return copied
}

// downTimeout bounds each removal of the stack.
const downTimeout = 10 * time.Minute

// composeDown takes the stack down with its volumes, giving it downTimeout of
// its own whatever ran before it. Every down names the Bitbucket profile,
// whatever this run starts: a container an earlier run started under the
// profile is not an orphan to a down that does not name it, and would be left
// running beside the new stack. It returns compose's status, and reports what
// compose writes only when asked to, and a down that ran out of its time
// always.
func (o *orchestrator) composeDown(ctx context.Context, cfg *runConfig, report bool) int {
	ctx, cancel := context.WithTimeout(ctx, downTimeout)
	defer cancel()
	args := append(append([]string{}, cfg.compose...), "--profile", "bitbucket", "down", "-v", "--remove-orphans")
	c := command{name: "docker", args: args, env: o.environ()}
	if report {
		c.stdout, c.stderr = o.stdout, o.stderr
	}
	status, err := o.exec.run(ctx, c)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		fmt.Fprintf(o.stderr, "WARN: docker compose down did not end within %s; containers or volumes of the stack may be left\n", downTimeout)
	}
	if err != nil {
		return 1
	}
	return status
}

// teardown saves GitLab's exceptions log and takes the stack down, unless the
// caller asked to keep it, and returns the status the run exits with: the
// tests' when they failed, the teardown's when they passed, and the status a
// run that never reached its tests ended with otherwise. It runs on a
// context the run's end does not cancel, since a run that was interrupted
// still tears down, and each of its two steps bounds itself, so a copy that
// hangs leaves the removal all of its time.
func (o *orchestrator) teardown(runCtx context.Context, cfg *runConfig, runStatus, exitStatus int) int {
	ctx := context.WithoutCancel(runCtx)
	// First, while the gitlab service still holds it: the down below deletes
	// the volume the exceptions log is on.
	fmt.Fprintln(o.stdout, "=== Saving GitLab's exceptions log ===")
	o.saveGitLabExceptions(ctx, cfg, cfg.reportPath(cfg.reportName, "-gitlab-exceptions.json"))
	if cfg.keepStack {
		fmt.Fprintln(o.stdout, "=== E2E_KEEP_STACK is set; the stack stays up ===")
		if runStatus >= 0 {
			return runStatus
		}
		return exitStatus
	}
	fmt.Fprintln(o.stdout, "=== Tearing down ===")
	teardownStatus := o.composeDown(ctx, cfg, true)
	fmt.Fprintf(o.stdout, "=== E2E reports saved to %s/ ===\n", cfg.reportDir)
	if runStatus >= 0 {
		if runStatus != 0 {
			return runStatus
		}
		return teardownStatus
	}
	return exitStatus
}

// callsDirVariable is where the suite records its calls.
const callsDirVariable = "GITLAB_MCP_TEST_E2E_CALLS_DIR"

// prepareReports makes the report directory and clears the calls and coverage
// directories, refusing a relative one. It returns the status a refusal ends
// the run with.
func (o *orchestrator) prepareReports(cfg *runConfig) int {
	if err := os.MkdirAll(cfg.reportDir, 0o750); err != nil { // #nosec G703 -- the report directory the caller named.
		fmt.Fprintf(o.stderr, "ERROR: creating %s: %v\n", cfg.reportDir, err)
		return 1
	}
	// Cleared here rather than in the Makefile because CI runs this command
	// directly, so a target that cleared them would leave the records of
	// every earlier run folded into the CI run's own.
	for _, key := range []string{callsDirVariable, "E2E_COVER_DIR"} {
		dir := o.get(key)
		if dir == "" {
			continue
		}
		if !filepath.IsAbs(dir) {
			fmt.Fprintf(o.stderr, "ERROR: %s must be absolute, and is %s\n", key, dir)
			return 1
		}
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(o.stderr, "ERROR: clearing %s: %v\n", dir, err)
			return 1
		}
		if err := os.MkdirAll(dir, 0o750); err != nil {
			fmt.Fprintf(o.stderr, "ERROR: creating %s: %v\n", dir, err)
			return 1
		}
	}
	return 0
}

// testPass runs one pass of go test through gotestsum, its output going to
// this run's output and to <stem>-output.txt, its verdicts to <stem>-junit.xml
// and <stem>-log.json, and returns gotestsum's status. The pass reads the
// credentials provisioning wrote, which outrank the environment as a sourced
// file did; a variable in override is set for this pass alone, and one given
// the empty string is left out.
func (o *orchestrator) testPass(ctx context.Context, cfg *runConfig, stem, tested string, override map[string]string, goTestArgs []string) int {
	output, err := os.Create(cfg.reportPath(stem, "-output.txt")) // #nosec G304,G703 -- a report under the run's own report directory.
	if err != nil {
		fmt.Fprintf(o.stderr, "ERROR: creating the pass's output: %v\n", err)
		return 1
	}
	defer output.Close()
	tee := io.MultiWriter(o.stdout, output)
	fmt.Fprintf(tee, "GitLab under test: %s, from %s\n", tested, cfg.gitlabImage)

	vars := withVar(o.vars, "E2E_MODE", "docker")
	maps.Copy(vars, readDotenv(o.envDockerFile()))
	vars["E2E_MODE"] = "docker"
	for key, value := range override {
		if value == "" {
			delete(vars, key)
			continue
		}
		vars[key] = value
	}

	args := []string{
		"--format", "testdox",
		"--junitfile", cfg.reportPath(stem, "-junit.xml"),
		"--jsonfile", cfg.reportPath(stem, "-log.json"),
		"--", "-tags", "e2e", "-p", "1", "-count=1",
	}
	if cfg.coverPkg != "" {
		args = append(args, "-coverpkg="+cfg.coverPkg, "-coverprofile="+cfg.reportPath(stem, coverProfileSuffix))
	}
	args = append(args, goTestArgs...)
	status, err := o.exec.run(ctx, command{
		name: cfg.gotestsum, args: args, dir: o.root, env: environOf(vars),
		stdout: tee, stderr: tee, grace: testPassGrace,
	})
	if err != nil {
		fmt.Fprintf(tee, "ERROR: %s could not be started: %v\n", cfg.gotestsum, err)
		return 1
	}
	return status
}

// provisionWithRetries provisions the instance, giving it three attempts five
// seconds apart, since a fresh GitLab can refuse the first requests after its
// readiness probe went green.
func (o *orchestrator) provisionWithRetries(ctx context.Context, cfg *runConfig) error {
	for attempt := 1; ; attempt++ {
		err := o.provisionGitLab(ctx, cfg)
		if err == nil {
			return nil
		}
		fmt.Fprintf(o.stdout, "ERROR: %v\n", err)
		if attempt == 3 || ctx.Err() != nil {
			return fmt.Errorf("provisioning GitLab failed after %d attempts", attempt)
		}
		fmt.Fprintf(o.stdout, "WARN: provisioning GitLab failed (attempt %d/3), retrying in 5s...\n", attempt)
		if waitErr := o.sleep(ctx, 5*time.Second); waitErr != nil {
			return waitErr
		}
	}
}
