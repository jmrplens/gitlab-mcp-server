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
//     Go reads a name ending in _js_test.go as built for GOOS=js alone
//     (TestHarness_EveryTestFile_IsBuiltOnLinux fails on any such name).
//
// Every test file is built on Linux alone: the shells, coreutils and tools
// the programs drive are what an ubuntu runner carries, and CI runs this
// package in the supply-chain job, which runs on one. A tool a case needs
// that the machine lacks skips the case, except where CI is set, as GitHub
// sets it on every step, where it fails it instead, so a runner image that
// drops one turns the job red rather than leaving those cases unrun.
//
// Where a stand-in has to record what it was handed (its arguments, its
// environment, what it read on its standard input) or keep state between
// calls, it is this package's test binary itself: TestMain runs the role a
// small /bin/sh wrapper names instead of the tests, so no stand-in needs an
// interpreter the machine may not have.
package scripts
