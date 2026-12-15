// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command merge_coverage merges the Go statement coverage profiles of two
// measurements of the same packages, their offline tests and the runs against
// a real GitLab, and reports how much of each package the two reach together.
// It also writes the committed record of what the runs reached, and holds the
// offline half of a later tree to that record, which is the gate CI runs; and
// it stamps the sources a complete run measures, which the record asks of
// every run profile it takes.
//
//	merge_coverage -packages <list> [-run-offline] -offline <profile> [-offline <profile>]...
//	               -online <profile> [-online <profile>]... [-online-dir <dir>]
//	               [-o <merged profile>] [-write-record <record>] [-summary <markdown file>]
//	merge_coverage -packages <list> [-run-offline] -offline <profile> [-offline <profile>]...
//	               -check-record <record> [-freshness checked|deferred]
//	               [-summary <markdown file>]
//	merge_coverage -packages <list> -stamp <file>
//
// It exists for the support packages of the end-to-end suite,
// test/e2e/internal/fixture and test/e2e/modeleval (issue 1461), whose code
// is mostly the part that only runs against a GitLab: the fixture builders
// and the sessions that start the real binary. Their offline tests reach the
// rest, so neither measurement alone says what the package's tests reach, and
// the two together do.
//
// # The two halves
//
// An -offline profile is one the packages' own tests wrote with no GitLab,
// `go test -tags e2e -coverpkg=<list> -coverprofile=<file> <packages>`. An
// -online profile is one a run against GitLab wrote, the test binaries of the
// rebuilt suite built with the same -coverpkg (the e2e orchestrator,
// test/e2e/internal/dockerrun, writes <stem>-coverprofile.out when
// E2E_COVERPKG names the packages). Each
// flag takes one file and may be given again, so a CE run, its final pass and
// a licensed run fold into one figure, which is the honest one: a statement
// only the licensed run reaches was still reached. A test binary writes its
// profile when its last test ends, inside m.Run, so what the harness runs
// after that, its AtExit hooks, is in no run profile.
//
// -packages is the list the profiles were written for, comma-separated as
// go test's -coverpkg takes it: a directory below the module root spelled
// ./dir, or an import path. It names packages, not patterns.
//
// # The merge
//
// Every profile is read with golang.org/x/tools/cover, which folds the
// blocks one profile repeats (go test writes a block once per test binary
// that measured it). Across profiles a block is the same block when it has
// the same file and the same extent, and it counts once, however many
// profiles carry it: a statement is reached when any profile reached it.
//
// Two profiles written from the same source agree on every block, so a
// disagreement is refused rather than merged: the same extent counting a
// different number of statements, two blocks of one file that overlap
// without being the same block, or a block one profile carries of a package
// that another carries without it. go test writes every block of a package a
// test binary measures, reached or not, so a profile carries a package whole
// or not at all, and a block only some of them have is a function or a file
// only one version has, such as a function deleted after the unchanged ones,
// which overlaps nothing. Each means the profiles describe two versions of
// the package, and a figure folded from both would be about neither.
//
// The merged profile keeps the mode of its inputs when they share one, with
// the counts of a counting mode added; inputs of different modes merge in set
// mode.
//
// # The report
//
// One row per package of -packages: what the offline tests reached, what the
// runs reached, what the two reach together, and how many statements only
// the runs reached. A half none of whose profiles carries a block of the
// package reads absent: no test binary of that half imports it, or the half
// did not name it. A package no profile carries at all is refused, since
// there is nothing to measure it by. A percentage is truncated rather than
// rounded, so a package short of its last statement never reads 100.0%.
//
// The report is printed, and with -summary appended to the file named, which
// is how a workflow puts it on its run ($GITHUB_STEP_SUMMARY). -o writes the
// merged profile, which go tool cover reads like any other.
//
// # The record
//
// The complete runs need a GitLab, so CI cannot take their half; the record
// is that half, committed (docs/development/e2e-support-coverage.json).
// -write-record writes it beside the report: the day it was taken in UTC,
// the run profiles it was folded from, each package with its statements,
// whether any run profile carried it, and how many of its statements neither
// half reached, and every top-level declaration the runs reached into, keyed
// by kind and name (func (*Builder) Project, var b), with the SHA-256 of its
// text and each block they reached, its lines counted from the
// declaration's first line. The doc comment is outside the hashed text and
// the lines are relative, so its doc comment reworded, or a comment or code
// changed elsewhere in the file, leaves a declaration standing, and an edit
// of its own text, a comment inside it included, drops it: the runs ran the
// old code, and what they reached in it says nothing about the new. A
// package no offline profile carries is refused, since the gate holds the
// offline half alone to the record and could never measure it. A record
// refused for what it would hold leaves neither the record nor the merged
// profile -o names.
//
// The record is taken only of complete runs of the packages' sources as the
// tree it is written on holds them; the scenarios, the harness and the server
// that drive the packages are not stamped. -stamp writes the stamp of the
// packages' sources, the SHA-256 of every Go file of each package that is
// not a test, in sha256sum's format; the e2e orchestrator stamps each pass of a
// complete run right before the pass builds, and keeps the stamp beside the
// pass's profile, <stem>.complete for <stem>.out, only once the run ended
// with status 0: its main pass passed, and on CE its final pass, which an EE
// run does not make, and every skip was declared. -write-record refuses a
// run profile with no stamp, or with the stamp of other sources than the
// tree holds, before it reads a profile: profiles of an edit that moved no
// block merge, so without the stamp the record would credit what a run
// reached in the old code to the new code's hash, and a run that failed or
// skipped scenarios would raise the ceiling.
//
// # The gate
//
// -check-record reads the runs' half from a record instead of from -online
// profiles. Each recorded declaration whose text is still what the runs ran
// is credited with the blocks they reached in it; one whose text changed,
// that its file no longer declares, whose file the offline half no longer
// measures, or whose recorded blocks are not the ones go test instruments in
// it today (another toolchain's instrumentation), is dropped whole and named;
// a recorded block that lies outside its declaration, which the writer never
// records, refuses the record.
// Each package is then held to the record: more statements reached by
// neither half than the record says fails, naming the two ways out, a test
// that reaches them or a complete run recorded again. With -freshness
// deferred, which ci.yml passes below a stack's top, such an excess is a
// note instead when the record predates the package, because a declaration
// of it was dropped or it counts other statements than the record did, since
// the stack's top records a complete run of its own tree; an excess with the
// record still describing the package, which is an offline test lost, fails
// either way. Fewer statements than the record allows is a note that the
// next record lowers it. A record that does not exist yet is the state
// before the first complete run is recorded, and is reported as such, holding
// nothing; one that cannot be read, has text after it, is another schema,
// counts what no package can (fewer than no statements or none allowed, or
// more allowed than it has), or was taken of other packages, is refused.
//
// It exits 0 when it reported, the gate passed or the stamp was written, 1
// when a profile or the record could not be read or merged, a run profile a
// record was asked of is not stamped by a complete run of the packages'
// sources the tree holds, a package could not be measured or stamped, the
// report could not be printed, a file could not be written or the gate
// failed, and 2 for a command line it cannot use.
//
// # The Make targets
//
// -run-offline runs the packages' own tests first, writing the one -offline
// profile, with the model evaluation's switches and the on-demand sweep's
// settings set empty so that neither a paid run nor a sweep joins the
// offline half; a failing test fails the command. -online-dir takes every
// <stem>-coverprofile.out a directory holds as an -online profile, and
// refuses a directory with none. With both, each target is one command
// line any shell runs: make e2e-support-coverage merges the offline half with
// the profiles the complete runs left in the report directory, make
// e2e-support-coverage-record does the same and writes the record, and make
// check-e2e-support-coverage is the gate.
package main
