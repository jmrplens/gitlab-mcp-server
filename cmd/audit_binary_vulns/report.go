// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
)

// scanned is one built binary and what govulncheck said about it.
type scanned struct {
	binary binary
	result scanResult
}

// judged is one advisory against one module, merged across every binary that
// carries it, and the declaration that accepts it, if one does.
type judged struct {
	osv, module, version, fixed, summary string
	targets                              []string
	declaration                          *declaration
}

// report is the verdict of one run.
type report struct {
	scanned  []scanned
	findings []judged
	// release is the version the release built from the tree is tagged with,
	// and cleared the advisories against the main module that the scan
	// matched at the version the build stamped and that do not affect release.
	release string
	cleared []judged
	stale   []string
	invalid []string
}

// merged is a set of findings merged across the binaries by advisory and
// module, in the order they were first seen.
type merged struct {
	byKey map[string]*judged
	order []string
}

// add merges one finding of one binary into the set.
func (m *merged) add(s scanned, f finding) {
	if m.byKey == nil {
		m.byKey = map[string]*judged{}
	}
	key := declarationKey(f.osv, f.module)
	j := m.byKey[key]
	if j == nil {
		j = &judged{osv: f.osv, module: f.module, version: f.version, fixed: f.fixed, summary: s.result.summaries[f.osv]}
		m.byKey[key] = j
		m.order = append(m.order, key)
	}
	if name := s.binary.target.String(); !slices.Contains(j.targets, name) {
		j.targets = append(j.targets, name)
	}
}

// sorted returns the merged findings ordered by key.
func (m *merged) sorted() []*judged {
	sort.Strings(m.order)
	out := make([]*judged, 0, len(m.order))
	for _, key := range m.order {
		out = append(out, m.byKey[key])
	}
	return out
}

// judge merges the findings of every binary and holds them to the table.
//
// A finding against the module the binary was built from is judged at
// release, the version the release built from this tree is tagged with, rather
// than at the version the build stamped: a build of an untagged commit, as on
// every pull request and every push to main, is stamped with a pseudo-version
// such as v3.0.0-20261217002124-39023c64553a, which sorts below every release
// of the major version, so every advisory this project ever published against
// itself matches it. The release's binaries are built from the tag and carry
// release, which is the version every scanner judges them at. An advisory
// whose ranges affect release stays a finding; one that does not is cleared and
// printed, and passes. A finding against any other module is judged as
// govulncheck reported it.
//
// Every declaration is judged for staleness against the whole run, because a
// run always scans every target the release builds: a declaration no binary
// needed is one that has outlived what it excused.
func judge(scans []scanned, declared map[string]declaration, release string) report {
	var findings, cleared merged
	for _, s := range scans {
		for _, f := range s.result.findings {
			if fixedAtRelease(s.result, f, release) {
				cleared.add(s, f)
				continue
			}
			findings.add(s, f)
		}
	}

	rep := report{scanned: scans, release: release, invalid: invalidDeclarations(declared)}
	for _, j := range cleared.sorted() {
		rep.cleared = append(rep.cleared, *j)
	}
	for _, j := range findings.sorted() {
		if entry, ok := declared[declarationKey(j.osv, j.module)]; ok {
			j.declaration = &entry
		}
		rep.findings = append(rep.findings, *j)
	}
	for key := range declared {
		if findings.byKey[key] == nil {
			rep.stale = append(rep.stale, key)
		}
	}
	sort.Strings(rep.stale)
	return rep
}

// fixedAtRelease reports whether f is an advisory against the module the
// binary was built from whose ranges for that module leave out release. An
// advisory the scan printed no ranges for is read as affecting every version,
// as govulncheck reads it, so it stays a finding.
func fixedAtRelease(result scanResult, f finding, release string) bool {
	if result.main.Path == "" || f.module != result.main.Path {
		return false
	}
	return !affects(result.ranges[f.osv][f.module], release)
}

// subject names a finding the way every line of the report does: the
// advisory, the module at the version the binaries carry, its fix and the
// targets.
func (j judged) subject() string {
	fixed := "no fixed version"
	if j.fixed != "" {
		fixed = "fixed in " + j.fixed
	}
	return fmt.Sprintf("%s %s@%s (%s) in %s", j.osv, j.module, j.version, fixed, strings.Join(j.targets, ", "))
}

// undeclared counts the findings no declaration accepts.
func (r report) undeclared() int {
	n := 0
	for _, f := range r.findings {
		if f.declaration == nil {
			n++
		}
	}
	return n
}

// ok reports whether the run passes: nothing undeclared, nothing stale, and
// every declaration readable.
func (r report) ok() bool {
	return r.undeclared() == 0 && len(r.stale) == 0 && len(r.invalid) == 0
}

// write prints what was scanned, every finding, and the verdict.
func (r report) write(w io.Writer) {
	for _, s := range r.scanned {
		fmt.Fprintf(w, "%s: %s %s built with %s, %d modules, checked against %s (modified %s)\n",
			toolName, s.binary.build, s.binary.target, s.result.goVersion, s.result.modules,
			s.result.db, s.result.dbModified)
	}
	for _, f := range r.cleared {
		fmt.Fprintf(w, "cleared %s: the module this tree builds, which its release stamps %s, a version the advisory does not affect\n", f.subject(), r.release)
	}
	for _, f := range r.findings {
		subject := f.subject()
		if f.declaration != nil {
			fmt.Fprintf(w, "accepted %s [%s]: %s\n", subject, f.declaration.category, f.declaration.reason)
			continue
		}
		fmt.Fprintf(w, "FINDING %s: %s\n", subject, f.summary)
	}
	for _, key := range r.stale {
		fmt.Fprintf(w, "STALE declaration %q: no binary of this run carries the finding it accepts\n", key)
	}
	for _, problem := range r.invalid {
		fmt.Fprintf(w, "INVALID declaration %s\n", problem)
	}
	if r.ok() {
		if len(r.findings) == 0 {
			fmt.Fprintf(w, "%s: no advisory affects a module the %d binaries link\n", toolName, len(r.scanned))
			return
		}
		fmt.Fprintf(w, "%s: %d findings in the %d binaries, each accepted by a declaration\n", toolName, len(r.findings), len(r.scanned))
		return
	}
	fmt.Fprintf(w, "%s: FAILED: %d undeclared findings, %d stale and %d invalid declarations\n",
		toolName, r.undeclared(), len(r.stale), len(r.invalid))
}
