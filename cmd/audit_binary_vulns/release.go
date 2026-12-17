// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/mod/semver"
)

// versionFile is the file, at the root the binaries are built from, that names
// the version the release built from this tree is tagged with.
const versionFile = "VERSION"

// osvRange is one range of an advisory's affected entry: a type and the
// events that open and close the versions it covers.
type osvRange struct {
	Type   string     `json:"type"`
	Events []osvEvent `json:"events"`
}

// osvEvent is one event of a range: the version a vulnerability was introduced
// in, "0" for every version before the first fix, or the version that fixed it.
type osvEvent struct {
	Introduced string `json:"introduced,omitempty"`
	Fixed      string `json:"fixed,omitempty"`
}

// mainModule returns the module the binary was built from: the entry of the
// module list whose path is the scan's only root, which govulncheck sets to
// the main module's path for a binary. It returns the zero value when the scan
// names no single root or no module carries it, and then nothing is judged
// again, so every finding stands as govulncheck reported it.
func mainModule(roots []string, modules []module) module {
	if len(roots) != 1 {
		return module{}
	}
	for _, m := range modules {
		if m.Path == roots[0] {
			return m
		}
	}
	return module{}
}

// rangesByModule groups an advisory's ranges by the module each affected
// entry names, keeping every entry of a module, since an advisory may list one
// module more than once.
func rangesByModule(affected []osvAffected) map[string][]osvRange {
	byModule := map[string][]osvRange{}
	for _, a := range affected {
		byModule[a.Package.Name] = append(byModule[a.Package.Name], a.Ranges...)
	}
	return byModule
}

// readReleaseVersion reads the version the release built from dir is tagged
// with, as the go command stamps it on the main module: VERSION's content
// with a "v" in front. A file that does not hold a semantic version is an
// error, since the main module could not be judged at it.
func readReleaseVersion(dir string) (string, error) {
	path := filepath.Join(dir, versionFile)
	data, err := os.ReadFile(path) // #nosec G304 -- the file is VERSION at the root this repository's own release is built from
	if err != nil {
		return "", fmt.Errorf("reading the release version: %w", err)
	}
	version := "v" + strings.TrimSpace(string(data))
	if !semver.IsValid(version) {
		return "", fmt.Errorf("%s holds %q, which is not a semantic version", path, strings.TrimSpace(string(data)))
	}
	return version, nil
}

// affects reports whether version lies in any of the SEMVER ranges, the way
// govulncheck decides it (golang.org/x/vuln/internal/semver.Affects): no
// range at all, or no SEMVER range among them, affects every version; a range
// with no events affects every version; and otherwise each range is read as
// left-closed, right-open intervals between its introduced and fixed events,
// in version order, an introduction at "0" standing for every version before
// the first fix.
func affects(ranges []osvRange, version string) bool {
	sawSemver := false
	for _, r := range ranges {
		if r.Type != "SEMVER" {
			continue
		}
		sawSemver = true
		if containsVersion(r.Events, version) {
			return true
		}
	}
	return !sawSemver
}

// containsVersion reports whether version lies in the intervals the events of
// one SEMVER range describe.
func containsVersion(events []osvEvent, version string) bool {
	if len(events) == 0 {
		return true
	}
	sorted := append([]osvEvent(nil), events...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return eventBefore(sorted[i], sorted[j])
	})
	affected := false
	for _, e := range sorted {
		switch {
		case !affected && e.Introduced != "":
			affected = e.Introduced == "0" || semver.Compare(version, canonical(e.Introduced)) >= 0
		case affected && e.Fixed != "":
			affected = semver.Compare(version, canonical(e.Fixed)) < 0
		}
	}
	return affected
}

// eventBefore orders two events by the version each names, an introduction
// at "0" before everything else.
func eventBefore(a, b osvEvent) bool {
	if a.Introduced == "0" {
		return b.Introduced != "0"
	}
	if b.Introduced == "0" {
		return false
	}
	return semver.Compare(canonical(eventVersion(a)), canonical(eventVersion(b))) < 0
}

// eventVersion is the version an event names, whichever kind it is.
func eventVersion(e osvEvent) string {
	if e.Fixed != "" {
		return e.Fixed
	}
	return e.Introduced
}

// canonical writes an advisory's version, which the Go vulnerability database
// gives without a prefix, the way golang.org/x/mod/semver reads it.
func canonical(version string) string {
	return "v" + strings.TrimPrefix(version, "v")
}
