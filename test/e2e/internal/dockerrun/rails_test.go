// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestPrintedValue_Output_GivesTheLastMatchingValue holds the reader of what
// a snippet printed to the last KEY=value line whose value has the shape
// asked for, whatever else Rails wrote around it.
func TestPrintedValue_Output_GivesTheLastMatchingValue(t *testing.T) {
	cases := []struct {
		name, output, want string
	}{
		{name: "alone", output: "E2E_ID=42\n", want: "42"},
		{name: "among warnings", output: "W, [2026] deprecation\nE2E_ID=42\nbye\n", want: "42"},
		{name: "last wins", output: "E2E_ID=1\nE2E_ID=2\n", want: "2"},
		{name: "wrong shape", output: "E2E_ID=abc\n", want: ""},
		{name: "another key", output: "E2E_OTHER=4\n", want: ""},
		{name: "prefix of another key", output: "E2E_ID_X=4\n", want: ""},
		{name: "nothing", output: "", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := printedValue(tc.output, "E2E_ID", digits); got != tc.want {
				t.Fatalf("printedValue = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestNumericVersion_Values_OnlyDigitsReachSQL holds the guard on what is put
// into the schema_migrations statement.
func TestNumericVersion_Values_OnlyDigitsReachSQL(t *testing.T) {
	for value, want := range map[string]bool{"20261201000000": true, "": false, "1'; DROP TABLE x; --": false, "12a": false} {
		t.Run(value, func(t *testing.T) {
			if got := numericVersion.MatchString(value); got != want {
				t.Fatalf("numericVersion(%q) = %v, want %v", value, got, want)
			}
		})
	}
}

// TestComposeExec_Output_KeepsStdoutApartFromEverything holds the result of
// a command run in the gitlab service to its standard output alone, which is
// where a snippet prints its value, and everything it wrote, which is what a
// warning quotes.
func TestComposeExec_Output_KeepsStdoutApartFromEverything(t *testing.T) {
	to := newTestOrchestrator(t, func(command) fakeAnswer {
		return fakeAnswer{stdout: "E2E_ID=1\n", stderr: "a warning\n"}
	})
	cfg := to.testConfig(t)
	result := to.railsRunner(context.Background(), cfg, "puts 1")
	if result.stdout != "E2E_ID=1\n" || !strings.Contains(result.all, "a warning") || !result.ok {
		t.Fatalf("railsRunner = %+v", result)
	}
	want := "docker " + strings.Join(cfg.compose, " ") + " exec -T gitlab gitlab-rails runner puts 1"
	if got := to.runner.lines()[0]; got != want {
		t.Fatalf("command = %q, want %q", got, want)
	}
}

// TestBootstrapRootToken_NoDocker_MintsNothing holds the Rails fallback to
// minting nothing on a host without docker or a stack without the gitlab
// service.
func TestBootstrapRootToken_NoDocker_MintsNothing(t *testing.T) {
	to := newTestOrchestrator(t, func(command) fakeAnswer { return fakeAnswer{status: 1} })
	cfg := to.testConfig(t)
	if got := to.bootstrapRootToken(context.Background(), cfg, "x"); got != "" {
		t.Fatalf("bootstrapRootToken without the service = %q", got)
	}
	to.lookPath = func(string) (string, error) { return "", errors.New("no docker") }
	if got := to.bootstrapRootToken(context.Background(), cfg, "x"); got != "" || len(to.runner.calls) != 1 {
		t.Fatalf("bootstrapRootToken without docker = %q after %d calls", got, len(to.runner.calls))
	}
}
