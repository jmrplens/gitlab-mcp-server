// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// license_test.go covers the license cache reader's pure halves: where the
// file is looked for, and what an absent or empty one is reported as.

package fixture

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestCachedEnterpriseLicense_Configured_ReadsTheKeyOrSkips checks the reader
// over an Env: the key of the file the run names, trimmed, and a skip when
// that file is not there.
func TestCachedEnterpriseLicense_Configured_ReadsTheKeyOrSkips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "license")
	if err := os.WriteFile(path, []byte("  eyJsaWNlbnNl\n"), 0o600); err != nil {
		t.Fatalf("writing the license: %v", err)
	}

	if got := CachedEnterpriseLicense(settingsEnv(t, map[string]string{SettingEnterpriseLicenseFile: path})); got != "eyJsaWNlbnNl" {
		t.Errorf("CachedEnterpriseLicense() = %q, want the trimmed key", got)
	}
	missing := map[string]string{SettingEnterpriseLicenseFile: filepath.Join(t.TempDir(), "absent")}
	if !skippedBy(t, missing, func(e *harness.Env) { CachedEnterpriseLicense(e) }) {
		t.Error("CachedEnterpriseLicense() did not skip its test when no license is cached")
	}
}

// TestLicenseCachePath_Configured_ResolvesAgainstTheRoot checks the three
// spellings a cache path can have: none, which is the orchestrator's default
// under the root; a relative one, which the orchestrator also reads against
// the root; and an absolute one, which is taken as it is.
func TestLicenseCachePath_Configured_ResolvesAgainstTheRoot(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "repo")
	absolute := filepath.Join(string(filepath.Separator), "elsewhere", "key")
	cases := []struct {
		name       string
		configured string
		want       string
	}{
		{name: "default", configured: "", want: filepath.Join(root, "test", "e2e", ".enterprise-license")},
		{name: "relative", configured: filepath.Join("var", "key"), want: filepath.Join(root, "var", "key")},
		{name: "absolute", configured: absolute, want: absolute},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := licenseCachePath(testCase.configured, root); got != testCase.want {
				t.Errorf("licenseCachePath(%q) = %q, want %q", testCase.configured, got, testCase.want)
			}
		})
	}
}

// TestReadCachedLicense_Files_AreReadTrimmedOrRefused checks that a cached
// key comes back without the newline the orchestrator may have left, and that
// a missing or empty file is the same named refusal, since both mean there is
// nothing to install.
func TestReadCachedLicense_Files_AreReadTrimmedOrRefused(t *testing.T) {
	dir := t.TempDir()
	present := filepath.Join(dir, "present")
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(present, []byte("  dGVzdA==\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(empty, []byte(" \n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		path    string
		want    string
		refused bool
		broken  bool
	}{
		{name: "present", path: present, want: "dGVzdA=="},
		{name: "empty", path: empty, refused: true},
		{name: "missing", path: filepath.Join(dir, "missing"), refused: true},
		// A directory where the file should be opens and cannot be read: a
		// broken cache, which is reported as itself and never as absent, so
		// that the caller fails rather than skips.
		{name: "directory", path: dir, broken: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := readCachedLicense(testCase.path)
			switch {
			case testCase.refused:
				if !errors.Is(err, errNoLicenseCached) {
					t.Errorf("readCachedLicense(%s) error = %v, want %v", testCase.name, err, errNoLicenseCached)
				}
			case testCase.broken:
				if err == nil || errors.Is(err, errNoLicenseCached) {
					t.Errorf("readCachedLicense(%s) error = %v, want a read error that is not %v", testCase.name, err, errNoLicenseCached)
				}
			default:
				if err != nil || got != testCase.want {
					t.Errorf("readCachedLicense(%s) = (%q, %v), want (%q, nil)", testCase.name, got, err, testCase.want)
				}
			}
		})
	}
}
