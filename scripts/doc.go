// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package scripts holds the tests of the shell and Node programs this
// repository keeps in their own language, because they run where no binary
// of ours exists yet or are the entry point a distribution hands its own
// runtime (cmd/audit_supply_chain declares each one with the reason it
// stays). The package has no code of its own: its tests run the real
// programs through os/exec, over stand-ins for the tools they call placed
// first on PATH and, for the installer, a release served by net/http/httptest,
// and read what those stand-ins recorded.
//
// They are the suites the scripts/*_test.py files held, moved into Go by
// item 15 of issue 1114, case for case:
//
//   - install_sh_test.go: scripts/install.sh, the curl | sh installer;
//   - install_ps1_test.go: scripts/install.ps1, the Windows installer, which
//     had no behavioral test before issue 2040;
//   - fetch_release_assets_sh_test.go: scripts/fetch-release-assets.sh;
//   - publish_npm_sh_test.go, publish_nuget_sh_test.go and
//     publish_pypi_sh_test.go: the three registry wrappers;
//   - smoke_test_image_sh_test.go: scripts/smoke-test-image.sh;
//   - ensure_playwright_chromium_sh_test.go:
//     scripts/ensure-playwright-chromium.sh and the two workflow steps that
//     run it;
//   - mcpb_launch_sh_test.go: mcpb/linux/launch.sh, the Linux entry point of
//     the Claude Desktop bundle;
//   - npm_launcher_test.go: npm/gitlab-mcp-server/cli.js, the npm launcher,
//     whose suite cannot be named after the file as the others are, since
//     Go reads a name ending in _js_test.go as built for GOOS=js alone.
//
// Each test file is built on the operating systems its program runs on, and
// harness_test.go declares them: the installer and the npm launcher on every
// system they ship for, the bash scripts on Linux and macOS (bash 3.2 and
// the BSD tools there), and the bundle's Linux launcher and the Playwright
// script on Linux alone. TestHarness_EveryTestFile_IsBuiltOnTheSystemsItDeclares
// holds every file's build constraint and name to its declaration, on each
// system and architecture, and TestHarness_SuitesThisSystemLeavesOut_SayWhy
// skips once for each suite the running system does not build, with the
// reason, so go test ./scripts/ never reports "no test files" in silence.
// CI runs the package on Linux in the supply-chain job and on macOS and
// Windows in the contributor tooling job. A tool a case needs that the
// machine lacks skips the case, except where CI is set, as GitHub sets it on
// every step, where it fails it instead, so a runner image that drops one
// turns the job red rather than leaving those cases unrun.
//
// make coverage-conditions PKG=./scripts has nothing to measure and fails:
// gobco counts the conditions of a package's own code, which this one has
// none of, and runs the tests in a copy of the module that cannot pass them.
// gobco copies a file without its execute bit, so the scripts a test runs
// directly do not start, and the recipe leaves out of its copy the test
// files this system does not build, which TestHarness_EveryTestFile_IsBuiltOnTheSystemsItDeclares
// then reports as declared and missing. That test is right to: a declaration
// whose file is gone is the mistake it is there to catch, on any system.
//
// bash32_test.go reads the text of every shell script of the repository
// instead of running one, for the two spellings bash 3.2 stops at and a later
// bash accepts, so a script that breaks on macOS fails on Linux as well.
//
// Where a stand-in has to record what it was handed (its arguments, its
// environment, what it read on its standard input) or keep state between
// calls, it is this package's test binary itself: TestMain runs the role a
// small /bin/sh wrapper names instead of the tests, so no stand-in needs an
// interpreter the machine may not have. On Windows, where nothing runs that
// wrapper, the stand-in is a copy of the test binary under the tool's own
// name with a file beside it naming the role.
package scripts
