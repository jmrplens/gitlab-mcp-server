// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command run_analysis runs the steps of `make analyze` one after another and
// says of each whether it passed, and writes the report `make analyze-report`
// asks for (issue 2040, item 6).
//
// The steps were a shell function in the recipe, which needed bash: a
// contributor on Windows without Git Bash or WSL could not run the suite the
// pull request template asks for. The list now lives in steps.go, numbered as
// the recipe numbered it, so "step 23 of make analyze" still names the tenant
// policy gate, and the Makefile hands this command what only make knows: the
// make it runs as, the build tags and packages the Go steps read, the
// arguments of the Markdown escaping gate and the Go version go.mod names.
//
// Every step runs whatever an earlier one answered. A step that passes prints
// OK; one that fails prints what it wrote, stdout and stderr together, and
// FAIL with its exit status, and the run exits 1 once every step has run. A
// step whose program is not on PATH fails the same way, naming the program.
//
// -report FILE writes each step chosen with -steps (every step when it is not
// given) as a section of FILE, its output in a text block whatever it
// answered, and exits 0 when the file was written: the report is for reading,
// and `make analyze` is the gate.
//
// Usage:
//
//	go run ./cmd/run_analysis/ -tags e2e -packages ./...
//	go run ./cmd/run_analysis/ -tags e2e -steps 1,3 -report dist/analysis/report.txt
//
// It exits 0 when every step passed or the report was written, 1 when a step
// failed or the report could not be written, and 2 for a command line it
// cannot read.
package main
