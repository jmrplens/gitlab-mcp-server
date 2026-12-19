// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// activation is a value shaped like an activation code, and legacyKey one
// shaped like a legacy license key, which is far longer.
var (
	activation = "Ab3" + strings.Repeat("x", 21)
	legacyKey  = "eyJkYXRhIjoi" + strings.Repeat("Q", 200) + "=="
)

// TestActivationCode_Sources_AreAskedInOrderAndHeldToTheShape holds the code
// a licensed run hands the container to the first value shaped like one, in
// GITLAB_ACTIVATION_CODE then ENTERPRISE_LICENSE, the environment before the
// repository .env, and to none when a cached license makes it unnecessary or
// the run is not a licensed one.
func TestActivationCode_Sources_AreAskedInOrderAndHeldToTheShape(t *testing.T) {
	other := "Zz9" + strings.Repeat("y", 21)
	cases := []struct {
		name   string
		env    map[string]string
		dotenv string
		cached string
		want   string
	}{
		{name: "nothing", want: ""},
		{name: "environment code", env: map[string]string{"GITLAB_ACTIVATION_CODE": activation}, want: activation},
		{name: "quoted environment code", env: map[string]string{"GITLAB_ACTIVATION_CODE": " '" + activation + "' "}, want: activation},
		{name: "code in ENTERPRISE_LICENSE", env: map[string]string{"ENTERPRISE_LICENSE": activation}, want: activation},
		{name: "legacy key is not a code", env: map[string]string{"ENTERPRISE_LICENSE": legacyKey}, want: ""},
		{name: "environment before .env", env: map[string]string{"GITLAB_ACTIVATION_CODE": activation}, dotenv: "GITLAB_ACTIVATION_CODE=" + other + "\n", want: activation},
		{name: "code in .env", dotenv: "export GITLAB_ACTIVATION_CODE=\"" + other + "\"\n", want: other},
		{name: "license in .env", dotenv: "ENTERPRISE_LICENSE=" + other + "\n", want: other},
		{name: "malformed code", env: map[string]string{"GITLAB_ACTIVATION_CODE": "short"}, want: ""},
		{name: "cached license", env: map[string]string{"GITLAB_ACTIVATION_CODE": activation}, cached: legacyKey + "\n", want: ""},
		{name: "blank cache", env: map[string]string{"GITLAB_ACTIVATION_CODE": activation}, cached: " \n", want: activation},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, nil)
			for k, v := range tc.env {
				to.set(k, v)
			}
			if tc.dotenv != "" {
				writeFile(t, filepath.Join(to.root, ".env"), tc.dotenv)
			}
			if tc.cached != "" {
				writeFile(t, filepath.Join(to.root, defaultLicenseCache), tc.cached)
			}
			if got := to.activationCode("ee"); got != tc.want {
				t.Fatalf("activationCode = %q, want %q", got, tc.want)
			}
			if got := to.activationCode("ce"); got != "" {
				t.Fatalf("activationCode of a ce run = %q, want none", got)
			}
		})
	}
}

// TestResolveEnterpriseLicense_Sources_PreferALegacyKeyThenTheCache holds
// how provisioning activates a licensed instance: a legacy key in
// ENTERPRISE_LICENSE, then the cached license, then the activation code the
// container was started with, so that a code no container was handed is never
// waited for and one read through its quotes is never installed as a key.
func TestResolveEnterpriseLicense_Sources_PreferALegacyKeyThenTheCache(t *testing.T) {
	cases := []struct {
		name    string
		runtime string
		env     map[string]string
		dotenv  string
		cached  string
		want    enterpriseLicense
	}{
		{name: "nothing"},
		{name: "legacy key", env: map[string]string{"ENTERPRISE_LICENSE": legacyKey}, cached: "cached", want: enterpriseLicense{key: legacyKey, source: "ENTERPRISE_LICENSE"}},
		{name: "cache", cached: "cached\n", want: enterpriseLicense{key: "cached", source: defaultLicenseCache}},
		{name: "cache beside a code", env: map[string]string{"GITLAB_ACTIVATION_CODE": activation}, cached: "cached", want: enterpriseLicense{key: "cached", source: defaultLicenseCache}},
		{name: "code", env: map[string]string{"GITLAB_ACTIVATION_CODE": activation}, want: enterpriseLicense{activationCode: activation}},
		{name: "code in ENTERPRISE_LICENSE", env: map[string]string{"ENTERPRISE_LICENSE": activation}, want: enterpriseLicense{activationCode: activation}},
		{name: "quoted code", env: map[string]string{"GITLAB_ACTIVATION_CODE": ` "` + activation + `" `}, want: enterpriseLicense{activationCode: activation}},
		{name: "quoted code in ENTERPRISE_LICENSE", env: map[string]string{"ENTERPRISE_LICENSE": " '" + activation + "' "}, want: enterpriseLicense{activationCode: activation}},
		{name: "quoted legacy key", env: map[string]string{"ENTERPRISE_LICENSE": "'" + legacyKey + "'"}, want: enterpriseLicense{key: legacyKey, source: "ENTERPRISE_LICENSE"}},
		{name: "legacy key in .env", dotenv: "ENTERPRISE_LICENSE=" + legacyKey + "\n", want: enterpriseLicense{key: legacyKey, source: "ENTERPRISE_LICENSE"}},
		{name: "malformed code", env: map[string]string{"GITLAB_ACTIVATION_CODE": "short"}},
		{name: "code on a run started as ce", runtime: "ce", env: map[string]string{"GITLAB_ACTIVATION_CODE": activation}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, nil)
			for k, v := range tc.env {
				to.set(k, v)
			}
			if tc.cached != "" {
				writeFile(t, filepath.Join(to.root, defaultLicenseCache), tc.cached)
			}
			if tc.dotenv != "" {
				writeFile(t, filepath.Join(to.root, ".env"), tc.dotenv)
			}
			if tc.runtime == "" {
				tc.runtime = "ee"
			}
			if got := to.resolveEnterpriseLicense(tc.runtime); got != tc.want {
				t.Fatalf("resolveEnterpriseLicense = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestMissingLicense_Settings_SayWhyTheyGaveNone holds the refusal of a
// licensed instance nothing can activate to what it needs and, when a code is
// set and was never handed to GitLab, to why, without quoting the code.
func TestMissingLicense_Settings_SayWhyTheyGaveNone(t *testing.T) {
	const needs = "GITLAB_ENTERPRISE=true requires ENTERPRISE_LICENSE, GITLAB_ACTIVATION_CODE, or " + defaultLicenseCache
	cases := []struct {
		name, runtime, code, want string
	}{
		{name: "nothing set", runtime: "ee", want: needs},
		{name: "malformed code", runtime: "ee", code: "mistyped", want: needs + "; GITLAB_ACTIVATION_CODE is set and is not an activation code, which is 24 letters and digits"},
		{name: "run started as ce", runtime: "ce", code: activation, want: needs + "; an activation code is set, and only a run started as ee hands it to GitLab"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, nil)
			to.set("GITLAB_ACTIVATION_CODE", tc.code)
			if got := to.missingLicense(tc.runtime).Error(); got != tc.want {
				t.Fatalf("missingLicense = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestLicenseCacheFile_RelativePath_IsResolvedFromTheRoot holds the cache's
// path to E2E_ENTERPRISE_LICENSE_FILE, resolved against the repository root
// when relative, and its display to the name the caller gave.
func TestLicenseCacheFile_RelativePath_IsResolvedFromTheRoot(t *testing.T) {
	to := newTestOrchestrator(t, nil)
	if got := to.licenseCacheFile(); got != filepath.Join(to.root, defaultLicenseCache) {
		t.Fatalf("default = %q", got)
	}
	to.set("E2E_ENTERPRISE_LICENSE_FILE", "elsewhere/license")
	if got := to.licenseCacheFile(); got != filepath.Join(to.root, "elsewhere", "license") {
		t.Fatalf("relative = %q", got)
	}
	if got := to.licenseCacheDisplay(); got != "elsewhere/license" {
		t.Fatalf("display = %q", got)
	}
	absolute := filepath.Join(t.TempDir(), "license")
	to.set("E2E_ENTERPRISE_LICENSE_FILE", absolute)
	if got := to.licenseCacheFile(); got != absolute {
		t.Fatalf("absolute = %q", got)
	}
}

// TestCacheLicense_Key_IsWrittenForItsOwnerAlone holds the cache to the key
// as given, readable by its owner alone, and to no temporary file left.
func TestCacheLicense_Key_IsWrittenForItsOwnerAlone(t *testing.T) {
	to := newTestOrchestrator(t, nil)
	to.set("E2E_ENTERPRISE_LICENSE_FILE", filepath.Join(t.TempDir(), "nested", "license"))
	if err := to.cacheLicense("the key"); err != nil {
		t.Fatal(err)
	}
	path := to.licenseCacheFile()
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "the key" {
		t.Fatalf("cache = (%q, %v)", content, err)
	}
	info, _ := os.Stat(path)
	if mode := info.Mode().Perm(); mode&0o077 != 0 && filepath.Separator == '/' {
		t.Fatalf("mode = %v, want the owner alone", mode)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("the directory holds %d entries, want the cache alone", len(entries))
	}

	blocker := filepath.Join(t.TempDir(), "file")
	writeFile(t, blocker, "x")
	to.set("E2E_ENTERPRISE_LICENSE_FILE", filepath.Join(blocker, "license"))
	if to.cacheLicense("the key") == nil {
		t.Fatal("cacheLicense under a file succeeded")
	}
}
