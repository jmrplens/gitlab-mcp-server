// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"path/filepath"
	"slices"
	"testing"
)

// envFiles writes dotenv files into a directory and returns their paths, in
// the order given.
func envFiles(t *testing.T, contents ...string) []string {
	t.Helper()
	dir := t.TempDir()
	paths := make([]string, 0, len(contents))
	for i, content := range contents {
		path := filepath.Join(dir, string(rune('a'+i))+".env")
		writeFile(t, path, content)
		paths = append(paths, path)
	}
	return paths
}

// TestCompleteRunValue_Sources_AreAskedInTheHarnessOrder holds the lookup to
// the harness's order, the environment first and each file after it, to an
// empty value giving none, and to reading the key asked for alone.
func TestCompleteRunValue_Sources_AreAskedInTheHarnessOrder(t *testing.T) {
	const key = throttleProbeSwitch
	cases := []struct {
		name  string
		env   map[string]string
		files []string
		want  string
	}{
		{name: "nowhere", files: []string{"GH_TOKEN=x\n"}, want: ""},
		{name: "no files", want: ""},
		{name: "environment wins", env: map[string]string{key: "true"}, files: []string{key + "=false\n"}, want: "true"},
		{name: "first file wins", files: []string{key + "=TRUE\n", key + "=false\n"}, want: "TRUE"},
		{name: "quoted value in .env", files: []string{"GH_TOKEN=x\n" + key + "=\"true\"\n"}, want: "true"},
		{name: "empty values give none", env: map[string]string{key: ""}, files: []string{key + "=\n", key + "=true\n"}, want: "true"},
		{name: "another key is not read", env: map[string]string{"E2E_EXTERNAL_NETWORK": "false"}, files: []string{"E2E_EXTERNAL_NETWORK=false\n"}, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, nil)
			for k, v := range tc.env {
				to.set(k, v)
			}
			files := append(envFiles(t, tc.files...), filepath.Join(t.TempDir(), "missing.env"))
			if got := to.completeRunValue(key, files); got != tc.want {
				t.Fatalf("completeRunValue = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestCompleteRunExternalNetwork_NoValue_IsTrue holds the network a complete
// run is started with to the caller's value wherever the harness would read
// it, a false written in .env included, and to true when there is none.
func TestCompleteRunExternalNetwork_NoValue_IsTrue(t *testing.T) {
	cases := []struct {
		name  string
		env   string
		files []string
		want  string
	}{
		{name: "nowhere", files: []string{"GH_TOKEN=x\n"}, want: "true"},
		{name: "environment wins", env: "false", files: []string{"E2E_EXTERNAL_NETWORK=true\n"}, want: "false"},
		{name: "false in .env is honored", files: []string{"GH_TOKEN=x\nE2E_EXTERNAL_NETWORK=\"false\"\n"}, want: "false"},
		{name: "named file before .env", files: []string{"E2E_EXTERNAL_NETWORK=no\n", "E2E_EXTERNAL_NETWORK=true\n"}, want: "no"},
		{name: "empty gives none", files: []string{"E2E_EXTERNAL_NETWORK=\n"}, want: "true"},
		// The shell stopped reading a file at a reference to a variable nobody
		// set; godotenv, which the harness reads with, reads on, so the value
		// after it counts.
		{name: "value after an unset reference", files: []string{"A=$NOT_SET_ANYWHERE_E2E\nE2E_EXTERNAL_NETWORK=false\n"}, want: "false"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, nil)
			if tc.env != "" {
				to.set("E2E_EXTERNAL_NETWORK", tc.env)
			}
			if got := to.completeRunExternalNetwork(envFiles(t, tc.files...)); got != tc.want {
				t.Fatalf("completeRunExternalNetwork = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestCompleteRunFiles_NamedFile_ComesBeforeTheRepositoryEnv holds the files
// a complete run's settings are looked for in to E2E_ENV_FILE, when set, then
// the repository .env.
func TestCompleteRunFiles_NamedFile_ComesBeforeTheRepositoryEnv(t *testing.T) {
	to := newTestOrchestrator(t, nil)
	if got := to.completeRunFiles(); !slices.Equal(got, []string{filepath.Join(to.root, ".env")}) {
		t.Fatalf("completeRunFiles = %q", got)
	}
	to.set("E2E_ENV_FILE", "/x/named.env")
	if got := to.completeRunFiles(); !slices.Equal(got, []string{"/x/named.env", filepath.Join(to.root, ".env")}) {
		t.Fatalf("completeRunFiles = %q", got)
	}
}

// TestCompleteRunRefusal_Settings_GiveOneReasonEach holds the refusal to one
// reason for each setting that keeps a run from being complete, read the way
// the harness and the run read each.
func TestCompleteRunRefusal_Settings_GiveOneReasonEach(t *testing.T) {
	probe := func(value string) string {
		return "E2E_AUTH_THROTTLE_PROBE is '" + value + "', so the main pass would run the throttle probe beside the other packages, " +
			"where a probe cut short would leave GitLab's unauthenticated API throttle on for the ones after it; " +
			"a complete run turns the switch on for its final pass alone, so leave it unset"
	}
	network := func(value string) string {
		return "E2E_EXTERNAL_NETWORK is '" + value + "', so the GitHub, Gists and Bitbucket Cloud importers, which call a public URL, would skip"
	}
	bitbucket := func(value string) string {
		return "E2E_BITBUCKET is '" + value + "', so the Bitbucket fixture would not start and the Bitbucket Server import would skip"
	}
	cases := []struct {
		name                        string
		network, bitbucket, switch_ string
		want                        []string
	}{
		{name: "complete", network: "true", bitbucket: "true"},
		{name: "network in capitals", network: "TRUE", bitbucket: "true"},
		{name: "network capitalized", network: "True", bitbucket: "true"},
		{name: "probe true", network: "true", bitbucket: "true", switch_: "true", want: []string{probe("true")}},
		{name: "probe TRUE", network: "true", bitbucket: "true", switch_: "TRUE", want: []string{probe("TRUE")}},
		{name: "probe True", network: "true", bitbucket: "true", switch_: "True", want: []string{probe("True")}},
		{name: "probe false", network: "true", bitbucket: "true", switch_: "false"},
		{name: "probe 1", network: "true", bitbucket: "true", switch_: "1"},
		{name: "probe yes", network: "true", bitbucket: "true", switch_: "yes"},
		{name: "network false", network: "false", bitbucket: "true", want: []string{network("false")}},
		{name: "network yes", network: "yes", bitbucket: "true", want: []string{network("yes")}},
		{name: "network 1", network: "1", bitbucket: "true", want: []string{network("1")}},
		{name: "network empty", network: "", bitbucket: "true", want: []string{network("")}},
		{name: "bitbucket false", network: "true", bitbucket: "false", want: []string{bitbucket("false")}},
		{name: "bitbucket TRUE", network: "true", bitbucket: "TRUE", want: []string{bitbucket("TRUE")}},
		{name: "two reasons", network: "false", bitbucket: "false", want: []string{network("false"), bitbucket("false")}},
		{name: "three reasons", network: "false", bitbucket: "false", switch_: "true", want: []string{network("false"), bitbucket("false"), probe("true")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := completeRunRefusal(tc.network, tc.bitbucket, tc.switch_); !slices.Equal(got, tc.want) {
				t.Fatalf("completeRunRefusal =\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

// TestRunStatus_FailedEarlierStep_Wins holds the two folds of a run's status:
// the main pass's over the final pass's, and the tests' over the gate's, each
// only when the earlier one failed.
func TestRunStatus_FailedEarlierStep_Wins(t *testing.T) {
	cases := []struct{ first, second, want int }{
		{0, 0, 0}, {0, 1, 1}, {0, 2, 2}, {1, 0, 1}, {1, 1, 1}, {2, 1, 2},
	}
	for _, tc := range cases {
		t.Run("", func(t *testing.T) {
			if got := runStatusAfterFinalPass(tc.first, tc.second); got != tc.want {
				t.Fatalf("runStatusAfterFinalPass(%d, %d) = %d, want %d", tc.first, tc.second, got, tc.want)
			}
			if got := runStatusAfterGate(tc.first, tc.second); got != tc.want {
				t.Fatalf("runStatusAfterGate(%d, %d) = %d, want %d", tc.first, tc.second, got, tc.want)
			}
		})
	}
}

// TestFinalPasses_Runtimes_RunTheThrottleProbeLastWithoutALicense holds the
// final pass table: ce and ee-free, which run the ce package, run the throttle
// probe last with its switch, and ee runs nothing last.
func TestFinalPasses_Runtimes_RunTheThrottleProbeLastWithoutALicense(t *testing.T) {
	want := finalPass{Package: "ce", Test: "TestAuthThrottle_InvalidTokens_SpendTheAddressUnauthenticatedAllowance", Switch: "E2E_AUTH_THROTTLE_PROBE"}
	for _, runtime := range []string{"ce", "ee-free"} {
		t.Run(runtime, func(t *testing.T) {
			if got := finalPasses[runtime]; got != want {
				t.Fatalf("finalPasses[%s] = %+v, want %+v", runtime, got, want)
			}
		})
	}
	if _, ok := finalPasses["ee"]; ok {
		t.Fatal("ee runs a scenario last")
	}
}
