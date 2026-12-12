// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"flag"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

// TestRemovedFlags_ParseAndWarn verifies that a removed setting's flag still
// parses, writes nothing, and is reported at startup as ignored.
//
// The flag package stops the process on a flag it does not know, so taking
// --client-compat out of the registrations with its setting (issue 1404)
// would have turned a deployment whose command line still says
// --client-compat=off into one that does not start, for a behavior that no
// longer exists either way. What the operator is owed instead is a line that
// says the flag does nothing now and what to do about it.
func TestRemovedFlags_ParseAndWarn(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{name: "not passed", args: nil, want: nil},
		{name: "passed off", args: []string{"-client-compat=off"}, want: []string{"--client-compat is no longer read (removed in 3.9.0)"}},
		{name: "passed auto with two dashes", args: []string{"--client-compat", "auto"}, want: []string{"--client-compat is no longer read (removed in 3.9.0)"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parseWithRemovedFlags(t, tc.args)
			logged := captureRemovedFlagReport(t)

			got := removedFlagUses()
			if len(got) != len(tc.want) {
				t.Fatalf("removedFlagUses() = %q, want %d line(s)", got, len(tc.want))
			}
			for i, prefix := range tc.want {
				if !strings.HasPrefix(got[i], prefix) {
					t.Errorf("removedFlagUses()[%d] = %q, want it to start %q", i, got[i], prefix)
				}
				if !strings.Contains(logged, prefix) || !strings.Contains(logged, `"level":"WARN"`) {
					t.Errorf("the startup report %q does not warn %q", logged, prefix)
				}
			}
			if len(tc.want) == 0 && logged != "" {
				t.Errorf("the startup report wrote %q with no removed flag passed", logged)
			}
		})
	}
}

// parseWithRemovedFlags parses args on a fresh flag set holding the removed
// flags, with the removed variable unset, and fails the test when parsing
// fails or writes that variable.
func parseWithRemovedFlags(t *testing.T, args []string) {
	t.Helper()
	withFreshFlagSet(t)
	t.Setenv(config.EnvPrefix+"CLIENT_COMPAT", "")
	if err := os.Unsetenv(config.EnvPrefix + "CLIENT_COMPAT"); err != nil {
		t.Fatalf("unsetting the removed variable: %v", err)
	}
	registerRemovedFlags()
	if err := flag.CommandLine.Parse(args); err != nil {
		t.Fatalf("parsing %v: %v; a removed flag must still parse", args, err)
	}
	if _, set := os.LookupEnv(config.EnvPrefix + "CLIENT_COMPAT"); set {
		t.Errorf("parsing %v set %sCLIENT_COMPAT; a removed flag writes nothing", args, config.EnvPrefix)
	}
}

// captureRemovedFlagReport runs reportRemovedFlags under a JSON logger and
// returns what it logged.
func captureRemovedFlagReport(t *testing.T) string {
	t.Helper()
	var logged bytes.Buffer
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))
	reportRemovedFlags()
	return logged.String()
}
