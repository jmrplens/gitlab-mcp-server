// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// orphans_test.go is the one entry point of the on-demand sweep, which a
// person runs on purpose through make e2e-clean-orphans after a run that could
// not clean up after itself, such as one killed before its exit sweep.
//
// It is a test rather than a command because the fixture library is
// importable only from test/e2e, by Go's internal rule, and a test binary is
// what that tree already builds. It does nothing unless asked: a run of the
// fixture package's tests with neither E2E_SWEEP_MIN_AGE nor E2E_SWEEP_PREFIX
// set skips it, so nothing is deleted by accident, which is what the suite
// this replaces did at every start. Which sweep runs when one is set is
// resolveOrphanScope's to decide, where a test can reach it.

package fixture

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/joho/godotenv"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// The instance the on-demand sweep reads from the process environment, and
// what to say when it is asked for without one.
const (
	sweepURLEnv      = "GITLAB_URL"
	sweepTokenEnv    = "GITLAB_TOKEN"
	sweepSkipTLSEnv  = "GITLAB_MCP_SKIP_TLS_VERIFY"
	sweepDefaultHint = "set " + sweepMinAgeEnv + " to how long ago a run must have started, such as 2h, or " +
		sweepPrefixEnv + " to a prefix to sweep by, and " + sweepURLEnv + " and " + sweepTokenEnv + " to the instance"
)

// The two flags make e2e-clean-orphans hands the test binary, after -args.
// A bare go test of this package gives neither, so it reads the process
// environment alone, as it always has.
var (
	sweepDotenv = flag.String("sweep.dotenv", "",
		"a dotenv file whose settings apply under the environment's, every one but "+sweepPrefixEnv)
	sweepDefaultMinAge = flag.String("sweep.default-min-age", "",
		"the floor when neither the environment nor the dotenv file sets "+sweepMinAgeEnv)
)

// sweepSettings is what the on-demand sweep reads its settings through: the
// process environment, then the dotenv file named, when one is and it is
// there, and for the floor last of all defaultMinAge. This is the order the
// Makefile documents for E2E_SWEEP_MIN_AGE, since make hands a value given on
// its command line to the recipe in the environment and keeps its own default
// out of it. The prefix is never read from the file: one left in .env would
// turn every later clean into a sweep by name that reaches live runs. A file
// that is not there adds nothing, and one that does not parse is an error
// rather than a sweep under settings nobody meant. That error never carries
// the parser's text, which quotes the file from the bad line on, tokens
// included. It is the rule cmd/internal/dotenv holds for the commands, which
// Go's internal rule keeps out of this tree.
func sweepSettings(getenv func(string) string, dotenv, defaultMinAge string) (func(string) string, error) {
	file := map[string]string{}
	if dotenv != "" {
		read, err := godotenv.Read(dotenv)
		if unread, ok := errors.AsType[*fs.PathError](err); ok && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("reading %s: %w", dotenv, unread)
		}
		// The parser reads a name alone at the end of the file as a value that
		// has no name.
		_, nameless := read[""]
		if nameless || (err != nil && !errors.Is(err, fs.ErrNotExist)) {
			return nil, fmt.Errorf("reading %s: a line is not NAME=value or a quoted value does not end (the file is not shown, since it holds secrets)", dotenv)
		}
		file = read
	}
	return func(key string) string {
		if value := getenv(key); value != "" {
			return value
		}
		if value := file[key]; value != "" && key != sweepPrefixEnv {
			return value
		}
		if key == sweepMinAgeEnv {
			return defaultMinAge
		}
		return ""
	}, nil
}

// TestSweepOrphans_Leftovers_OnDemand permanently deletes what earlier runs
// left on the instance GITLAB_URL and GITLAB_TOKEN name: every owned project
// and group, every personal snippet of the token's user and, with an
// administrator's token, every user, whose name carries the identifier of a
// run that started more than E2E_SWEEP_MIN_AGE ago, or whose name opens with
// E2E_SWEEP_PREFIX when that is set instead. It fails on anything it could
// not remove, and skips unless one of the two is set.
//
// The token user's own snippets, projects and groups are reached like the
// suite's: on a self-hosted instance where the token is a person's account,
// an object of theirs that matches is deleted too.
func TestSweepOrphans_Leftovers_OnDemand(t *testing.T) {
	getenv, err := sweepSettings(os.Getenv, *sweepDotenv, *sweepDefaultMinAge)
	if err != nil {
		t.Fatalf("%v", err)
	}
	scope, asked, err := resolveOrphanScope(getenv, time.Now())
	if !asked {
		t.Skipf("nothing to sweep: %s", sweepDefaultHint)
	}
	if err != nil {
		t.Fatalf("%v", err)
	}
	url, token := getenv(sweepURLEnv), getenv(sweepTokenEnv)
	if url == "" || token == "" {
		t.Fatalf("a sweep is asked for and the instance is not: %s", sweepDefaultHint)
	}

	client, err := gitlabclient.NewClientWithToken(url, token, strings.EqualFold(getenv(sweepSkipTLSEnv), "true"))
	if err != nil {
		t.Fatalf("building a client for %s: %v", url, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), sweepBudget)
	defer cancel()

	user, _, err := client.GL().Users.CurrentUser(gl.WithContext(ctx))
	if err != nil {
		t.Fatalf("reading the authenticated user of %s: %v", url, err)
	}

	report := scope.run(ctx, client, user.IsAdmin)

	t.Logf("sweep of %s on %s as %s (admin=%t): %s", scope, url, user.Username, user.IsAdmin, report)
	for _, removed := range report.Removed() {
		t.Logf("removed %s", removed)
	}
	if sweepErr := report.Err(); sweepErr != nil {
		t.Fatalf("the sweep could not remove everything it found: %v", sweepErr)
	}
}
