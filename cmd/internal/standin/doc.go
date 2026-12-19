// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package standin makes a test binary stand in for an external tool the
// code under test runs, on Linux, macOS and Windows alike.
//
// A command that drives rsvg-convert, sysctl, python, dotnet or a server
// binary is tested against a stand-in of that tool. Those stand-ins used to
// be #!/bin/sh scripts, which Windows does not start as programs, so every
// such test skipped on the Windows leg of CI and the way those commands call
// their tools was never checked there (issue 2040). The stand-in here is the
// test binary itself, copied under the tool's name (with .exe on Windows),
// with a file beside it that says what to do: what to print, what to record,
// what to exit with and which variables to set. TestMain, or an init
// function, calls Main or Load first, so the copy plays its part instead of
// running the tests.
//
// The package is test support. Only test files import it, and nothing the
// server binary links reaches it.
package standin
