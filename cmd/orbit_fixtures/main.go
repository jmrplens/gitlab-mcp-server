// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/dotenv"
)

// toolName is how the messages and the usage name the command.
const toolName = "orbit_fixtures"

// usage is the command line of every subcommand.
const usage = `usage: orbit_fixtures setup [-mirror-cli] [-skip-mirror] [-allow-refused] [-root dir]
       orbit_fixtures wait-indexer
       orbit_fixtures check-token
       orbit_fixtures exec [-gitlab-com] [--] command [argument ...]

-root is the repository root that holds test/fixtures/orbit (default ".").
setup goes on past a step GitLab refuses the token for lack of permission,
lists every step left undone, and exits 3 when there is one (0 with
-allow-refused). wait-indexer and check-token take no flag or argument.
check-token says whether GITLAB_COM_TOKEN is set. exec runs the command with
GITLAB_COM_TOKEN and ORBIT_FIXTURES_NAMESPACE in its environment, and with
-gitlab-com also GITLAB_URL=https://gitlab.com and GITLAB_TOKEN set to the
token, and exits with the command's status.

Settings come from the environment and then from .env in the working
directory: GITLAB_COM_TOKEN (required), ORBIT_FIXTURES_NAMESPACE (default
gitlab-community/community-projects/jmrp), ORBIT_FIXTURES_GITLAB_URL (default
https://gitlab.com), ORBIT_FIXTURES_VISIBILITY (setup, default public),
ORBIT_FIXTURES_MIRROR (setup, true for -mirror-cli),
ORBIT_FIXTURES_MERGE_POLL_SECONDS (setup, seconds between two reads of the
fixture merge request while GitLab checks it, default 2) and
ORBIT_FIXTURES_INDEXER_TIMEOUT (wait-indexer, seconds, default 600).
`

const (
	// defaultNamespace is the canonical fixture group: the subgroup of
	// gitlab-community that holds the two fixture projects alone, so the
	// path-bounded queries of the live suite count no other project.
	defaultNamespace = "gitlab-community/community-projects/jmrp"
	// defaultGitLabURL is the one instance that serves Orbit.
	defaultGitLabURL = "https://gitlab.com"
	// fixturesDir holds the fixture projects, relative to the repository root
	// the make targets run in.
	fixturesDir = "test/fixtures/orbit"
)

// Seams over what main does that a test cannot follow it into: ending the
// process, and the transport every request to GitLab goes through, nil in a
// real run, which is net/http's default.
var (
	exitProcess       = os.Exit
	upstreamTransport http.RoundTripper
)

// dotenvFile is the .env the settings fall back on, in the working directory,
// which is the repository root the make targets run in.
const dotenvFile = ".env"

func main() {
	getenv, err := dotenv.LayerFile(os.Getenv, dotenvFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", toolName, err)
		exitProcess(2)
		return
	}
	exitProcess(runMain(context.Background(), os.Args[1:], getenv, os.Stdout, os.Stderr))
}

// runMain runs the subcommand its first argument names and returns the
// process exit code: 2 for no subcommand, an unknown one or a usage error, and
// otherwise what the subcommand decides.
func runMain(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "setup":
		cfg, code, ok := setupFromArgs(args[1:], getenv, stderr)
		if !ok {
			return code
		}
		return runSetup(ctx, cfg, stdout, stderr)
	case "wait-indexer":
		if code, wait := waitArgs(args[1:], stderr); !wait {
			return code
		}
		cfg, err := waitFromEnv(getenv)
		if err != nil {
			fmt.Fprintf(stderr, "%s wait-indexer: %v\n", toolName, err)
			return 2
		}
		return runWait(ctx, cfg, stdout, stderr)
	case "check-token":
		return runCheckToken(args[1:], getenv, stdout, stderr)
	case "exec":
		return runExec(ctx, args[1:], getenv, stderr)
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "%s: unknown subcommand %q\n%s", toolName, args[0], usage)
	return 2
}

// httpClient is the client every request to GitLab is made with. Each request
// has a deadline of its own, so a connection GitLab accepts and never answers
// ends the run instead of blocking it. A redirect is the answer, as it was to
// the script's curl, and is never followed: net/http would send the token
// header to any host it named, and turn a write into a GET.
func httpClient() *http.Client {
	return &http.Client{
		Timeout:   2 * time.Minute,
		Transport: upstreamTransport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// sleepContext waits for d or until ctx ends, whichever comes first.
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

// firstNonEmpty is the first of values that is not empty.
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
