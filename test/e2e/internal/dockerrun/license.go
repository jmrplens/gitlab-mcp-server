// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// license.go is where a licensed run finds what activates GitLab EE: the
// license a previous run cached, an activation code, or a legacy license key,
// looked for in the environment and then in the repository .env.
//
// The cached license wins: while it is there the activation code is not
// handed to the container at all, and provisioning installs the cached key.
// An activation code is what a fresh EE container takes at installation
// (GITLAB_ACTIVATION_CODE in the compose file); once GitLab applied it,
// provisioning exports the license it now holds and caches it, so the next
// run reuses the key instead of spending another activation.

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// activationCodePattern is what an activation code looks like, and what tells
// one apart from a legacy license key, which is far longer.
var activationCodePattern = regexp.MustCompile(`^[A-Za-z0-9]{24}$`)

// defaultLicenseCache is where the cached license lives, under the
// repository root.
const defaultLicenseCache = "test/e2e/.enterprise-license"

// licenseCacheFile is the cached license's path, E2E_ENTERPRISE_LICENSE_FILE
// resolved against the repository root when it is relative.
func (o *orchestrator) licenseCacheFile() string {
	path := o.getOr("E2E_ENTERPRISE_LICENSE_FILE", defaultLicenseCache)
	if !filepath.IsAbs(path) {
		path = filepath.Join(o.root, path)
	}
	return path
}

// licenseCacheDisplay is how the cached license is named in what the run
// prints: as the caller named it, or by its path in the repository.
func (o *orchestrator) licenseCacheDisplay() string {
	return o.getOr("E2E_ENTERPRISE_LICENSE_FILE", defaultLicenseCache)
}

// cachedLicense returns the cached license with the whitespace around it
// removed, and the empty string when there is none.
func (o *orchestrator) cachedLicense() string {
	content, err := os.ReadFile(o.licenseCacheFile()) // #nosec G304 -- the path the run was configured with.
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(content))
}

// cleanValue strips what a dotenv value is often wrapped in: the whitespace
// around it and its quotes.
func cleanValue(value string) string {
	return strings.Trim(strings.TrimSpace(value), `"'`)
}

// repositoryDotenv returns the repository .env, read the way the harness
// reads it, or nothing when there is none.
func (o *orchestrator) repositoryDotenv() map[string]string {
	return readDotenv(filepath.Join(o.root, ".env"))
}

// envOrDotenv returns a setting from the environment, or from the repository
// .env when the environment does not give one.
func (o *orchestrator) envOrDotenv(key string) string {
	if value := o.get(key); value != "" {
		return value
	}
	return o.repositoryDotenv()[key]
}

// activationCode returns the activation code a licensed run hands the GitLab
// EE container, and the empty string when there is none to hand or a cached
// license makes one unnecessary. It is looked for in GITLAB_ACTIVATION_CODE
// and then ENTERPRISE_LICENSE, in the environment first and the repository
// .env after, and a value counts only when it looks like an activation code,
// since ENTERPRISE_LICENSE may hold a legacy key instead.
func (o *orchestrator) activationCode() string {
	if o.cachedLicense() != "" {
		return ""
	}
	candidates := []string{cleanValue(o.get("GITLAB_ACTIVATION_CODE")), cleanValue(o.get("ENTERPRISE_LICENSE"))}
	dotenv := o.repositoryDotenv()
	candidates = append(candidates, cleanValue(dotenv["GITLAB_ACTIVATION_CODE"]), cleanValue(dotenv["ENTERPRISE_LICENSE"]))
	for _, candidate := range candidates {
		if activationCodePattern.MatchString(candidate) {
			return candidate
		}
	}
	return ""
}

// enterpriseLicense is what provisioning activates a licensed instance with:
// a legacy license key and where it came from, or an activation code GitLab
// should already have applied at installation.
type enterpriseLicense struct {
	key, source    string
	activationCode string
}

// resolveEnterpriseLicense decides how provisioning activates a licensed
// instance. A legacy key in ENTERPRISE_LICENSE wins, then the cached license,
// then an activation code: GITLAB_ACTIVATION_CODE, or ENTERPRISE_LICENSE when
// it holds one.
func (o *orchestrator) resolveEnterpriseLicense() enterpriseLicense {
	raw := o.envOrDotenv("ENTERPRISE_LICENSE")
	resolved := enterpriseLicense{activationCode: o.envOrDotenv("GITLAB_ACTIVATION_CODE")}
	cached := o.cachedLicense()
	switch {
	case raw != "" && !activationCodePattern.MatchString(raw):
		resolved.key, resolved.source = raw, "ENTERPRISE_LICENSE"
	case cached != "":
		resolved.key, resolved.source = cached, o.licenseCacheDisplay()
	case resolved.activationCode == "" && activationCodePattern.MatchString(raw):
		resolved.activationCode = raw
	}
	return resolved
}

// cacheLicense writes the license GitLab exported into the cache, readable by
// its owner alone, through a file beside it so a reader never sees half a key.
func (o *orchestrator) cacheLicense(key string) error {
	path := o.licenseCacheFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp.")
	if err != nil {
		return err
	}
	defer removeFile(tmp.Name())
	_, err = tmp.WriteString(key)
	if err == nil {
		err = tmp.Chmod(0o600)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
