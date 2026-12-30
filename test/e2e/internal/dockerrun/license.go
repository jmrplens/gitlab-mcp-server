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
	"errors"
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

// activationCode returns the activation code a run hands the GitLab container
// when compose starts it, and the empty string when the run is not a licensed
// one, when there is none to hand, or when a cached license makes one
// unnecessary. Provisioning asks here too, so it waits for an activation only
// when the container was given a code to activate with. The code is looked for
// in GITLAB_ACTIVATION_CODE and then ENTERPRISE_LICENSE, in the environment
// first and the repository .env after, and a value counts only when it looks
// like an activation code, since ENTERPRISE_LICENSE may hold a legacy key
// instead.
func (o *orchestrator) activationCode(runtime string) string {
	if runtime != runtimeEE || o.cachedLicense() != "" {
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

// licenseVariable returns one of the two license variables with what wraps it
// removed, from the environment or, when that gives none, from the repository
// .env.
func (o *orchestrator) licenseVariable(key string) string {
	if value := cleanValue(o.get(key)); value != "" {
		return value
	}
	return cleanValue(o.repositoryDotenv()[key])
}

// enterpriseLicense is what provisioning activates a licensed instance with:
// a legacy license key and where it came from, or the activation code GitLab
// was handed at installation. It is the zero value when there is neither.
type enterpriseLicense struct {
	key, source    string
	activationCode string
}

// resolveEnterpriseLicense decides how provisioning activates a licensed
// instance. A legacy key in ENTERPRISE_LICENSE wins, then the cached license,
// then the activation code the container was started with. A container started
// with a code beside a legacy key may have activated with it already, which
// provisioning reads off the plan before it installs the key.
func (o *orchestrator) resolveEnterpriseLicense(runtime string) enterpriseLicense {
	if value := o.licenseVariable("ENTERPRISE_LICENSE"); value != "" && !activationCodePattern.MatchString(value) {
		return enterpriseLicense{key: value, source: "ENTERPRISE_LICENSE"}
	}
	if cached := o.cachedLicense(); cached != "" {
		return enterpriseLicense{key: cached, source: o.licenseCacheDisplay()}
	}
	return enterpriseLicense{activationCode: o.activationCode(runtime)}
}

// missingLicense says why a licensed instance has nothing to be activated
// with: what it needs, and what the settings gave instead when they gave a
// code no container was handed. It never quotes the value.
func (o *orchestrator) missingLicense(runtime string) error {
	message := "GITLAB_ENTERPRISE=true requires ENTERPRISE_LICENSE, GITLAB_ACTIVATION_CODE, or " + o.licenseCacheDisplay()
	switch {
	case runtime != runtimeEE && o.activationCode(runtimeEE) != "":
		message += "; an activation code is set, and only a run started as ee hands it to GitLab"
	case o.licenseVariable("GITLAB_ACTIVATION_CODE") != "":
		message += "; GITLAB_ACTIVATION_CODE is set and is not an activation code, which is 24 letters and digits"
	}
	return errors.New(message)
}

// cacheLicense writes the license GitLab exported into the cache, readable by
// its owner alone.
func (o *orchestrator) cacheLicense(key string) error {
	return writePrivateFile(o.licenseCacheFile(), key)
}
