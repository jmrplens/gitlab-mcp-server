// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// runProfileSuffix ends the name of every profile a complete run writes
// under its report directory, <stem>-coverprofile.out.
const runProfileSuffix = "-coverprofile.out"

// offlineEmptied are the variables the offline tests run with set empty.
// The model evaluation's two switches, because an empty value in the
// environment outranks every dotenv file the harness reads, so a .env that
// names a model or asks for the provider probe cannot turn the offline half
// into a paid run. The on-demand sweep's two settings, because
// TestSweepOrphans_Leftovers_OnDemand is one of the fixture package's tests,
// and with either exported it would delete what it matches on the instance
// GITLAB_URL names and add what that reaches to the offline half, which CI's
// never reaches.
var offlineEmptied = []string{"MODELEVAL_MODELS", "MODELEVAL_PROBE", "E2E_SWEEP_MIN_AGE", "E2E_SWEEP_PREFIX"}

// runGo runs the go command found on PATH with args and env, its output on
// stdout and stderr, behind a seam so a test can stand in for it.
var runGo = func(ctx context.Context, env []string, stdout, stderr io.Writer, args ...string) error {
	bin, err := exec.LookPath("go")
	if err != nil {
		return fmt.Errorf("the go command is not on PATH: %w", err)
	}
	cmd := exec.CommandContext(ctx, bin, args...) //#nosec G204 -- go from PATH, with arguments this file builds
	cmd.Env, cmd.Stdout, cmd.Stderr = env, stdout, stderr
	return cmd.Run()
}

// runProfiles lists the profiles a complete run wrote into dir, the files
// named <stem>-coverprofile.out, and refuses a directory that holds none,
// since a merge with no run half has nothing to say about what the runs
// reached.
func runProfiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var profiles []string
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), runProfileSuffix) {
			profiles = append(profiles, filepath.Join(dir, entry.Name()))
		}
	}
	if len(profiles) == 0 {
		return nil, fmt.Errorf("no run profile under %s: run make test-e2e-ce or make test-e2e-ee first, which write <stem>%s there", dir, runProfileSuffix)
	}
	slices.Sort(profiles)
	return profiles, nil
}

// runOfflineTests runs the packages' own tests with the e2e tag, which need
// no GitLab, writing their profile to profile with every package measured,
// and with offlineEmptied set empty in their environment.
func runOfflineTests(ctx context.Context, packages []string, profile string, stdout, stderr io.Writer) error {
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(offlineEmptied, name)
	})
	for _, name := range offlineEmptied {
		env = append(env, name+"=")
	}
	args := append([]string{"test", "-tags", "e2e", "-count=1", "-coverpkg=" + strings.Join(packages, ","), "-coverprofile=" + profile}, packages...)
	if err := runGo(ctx, env, stdout, stderr, args...); err != nil {
		return fmt.Errorf("the offline tests of %s: %w", strings.Join(packages, ", "), err)
	}
	return nil
}
