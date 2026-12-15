// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command measure_conditions plans, runs and reports the condition coverage
// measurement that .github/workflows/conditions.yml runs on demand (issue
// 1210), and takes the same measurement of the whole tree on the machine at
// hand.
//
// The condition gate is gobco, run through cmd/internal/conditions,
// which is the recipe behind `make coverage-conditions`. It runs on Linux
// before a commit, and on the Windows and macOS legs of CI over every
// condition of cmd/server and internal/toolutil, the two packages whose files
// split by platform (until issue 1212 the legs held only the files those
// systems alone build). Before this command, a figure for a whole package on
// Windows or macOS had no way to be taken except by hand on a machine of that
// system, so the figures quoted for internal/toolutil in pull request 1206
// came from a Windows virtual machine and nobody could repeat them on macOS at
// all. Nor was there a figure for the tree as a whole, which is what the
// OpenSSF Best Practices criterion test_branch_coverage80 asks for. The
// workflow runs the same recipe on each runner a dispatch names, and this
// command is everything around that recipe:
//
//	measure_conditions plan -packages <list> -systems <list> -gate <gate> [-mode <mode>] [-tree]
//	measure_conditions measure -packages <list> -system <runner> -records <dir>
//	measure_conditions summarize -plan <json> -records <dir> -gate <gate> [-mode <mode>] -commit <sha>
//	measure_conditions tree -records <dir> [-commit <sha>] [-gate <gate>] [-mode <mode>] [-parallel <n>] [-summary <file>]
//
// The mode is the GOBCO_MODE the recipe runs gobco in, condition when it is
// not given: condition is gobco's default, which counts every atomic
// condition, each operand of && and || and each comparison wherever it is
// written, and branch is gobco's -branch, which counts the whole controlling
// condition of each if and for and each case of a switch, the branches
// test_branch_coverage80 asks about. measure takes none, since the recipe
// reads the mode from the environment the job gives it.
//
// plan validates what the dispatch asked for and prints the matrix the
// workflow fans out over, as one `matrix=<json>` line for $GITHUB_OUTPUT: a
// job per package and runner, each named after its package. An empty package
// list means every package carrying a GOOS- or GOARCH-constrained file, found
// the way cmd/audit_dead_consts finds them: the files the go command builds for
// each package are listed under every platform the release builds
// (.goreleaser.yml's goos crossed with its goarch), and a package whose files
// differ between two of them is one. A file behind a tag alone, such as the
// race detector's or the e2e suite's, builds on no release target without
// that tag and so differs on none of them, which keeps it out: the recipe is
// run without tags here, and could not measure such a package anyway. With
// -tree the plan is every package below cmd/ and internal/ instead, dealt
// round twenty shards so the slow packages of one directory land in
// different jobs, each shard a job on each runner.
//
// measure is what each job runs: the recipe over each of its packages, one
// after another, with the output streamed to the log and kept, for each
// package, in a directory of the records named after it, beside the record of
// what ran where and how it ended. A package the recipe could not measure
// fails the job once its other packages are measured. Before a package is
// handed to the recipe, its conditions are counted in the mode the recipe
// will run in, by the rule of the gobco release the recipe pins, in the
// non-test files the go command builds of it: a package with none is not
// handed to the recipe, whose gobco would report 0/0 for it, the figure the
// recipe refuses because a package gobco did not instrument reports it too,
// and is recorded as measured with nothing to measure, 0 of 0, the line that
// says so in place of the recipe's output (issue 1667). A package whose
// conditions cannot be counted is handed to the recipe as any other, and so
// is every package when the job's GOBCO_MODE or GOBCO_GATE is one the recipe
// refuses, so that the recipe says why it will not measure them.
//
// summarize reads the records the jobs left, joins them to the plan, and
// writes the job summary: one row per package and runner with the figure
// gobco printed, the total of each runner over the packages it measured, and
// one row per condition gobco names as not evaluated both ways, with its file
// and line. Every figure is the one the recipe printed on that runner, but
// the nothing to measure (0 of 0) of a package measure did not hand to the
// recipe, which stands for the line measure wrote in its place. Nothing is
// inferred from another platform, and nothing is computed that the recipe
// did not count but the totals, which add up its counts and round their
// share down.
//
// tree is the whole of a -tree dispatch on the machine at hand, which is how
// the figure docs/development/testing/README.md records is taken again
// without a dispatch (`make coverage-conditions-tree`): it lists the tree,
// measures every package, -parallel at a time, into -records, and writes the
// summary to stdout, its system named local, and to the file -summary names.
// The summary names -commit, or, when it is not given, the commit git says
// HEAD is in -dir.
//
// It is a measurement, not a gate, and no figure fails it. The recipe's exit
// status is read for one thing only, whether a measurement was taken: 0 when
// it was and the gate held nothing, 3 when it was and the gate (GOBCO_GATE)
// held at least one condition, and anything else when the recipe could not
// measure at all. A run in the third case is reported as not measured with the
// lines of its output that say why, the recipe's and those gobco or its go
// test printed before them, and fails the job that ran it. summarize and
// tree exit 1 only when a record cannot be read or disagrees with itself, or
// the packages cannot be listed or measured into the records, since then the
// table would be a guess, and every subcommand exits 2 on a usage error.
package main
