// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"log/slog"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

// removedFlagUsage is the help text a removed setting's flag is registered
// with. No help page lists it, since -h prints a curated text rather than the
// flag package's dump; the text is there for whatever does read it.
const removedFlagUsage = "Removed; accepted and ignored so that a command line still passing it starts"

// registerRemovedFlags declares the flag of every setting this server removed
// ([config.RemovedSettings]). Call before flag.Parse.
//
// A removed flag stays registered because the flag package stops the process
// on a flag it does not know: a deployment whose command line still carries
// --client-compat=off would fail to start on an upgrade that took away a
// behavior it had switched off. Registered, the flag parses, writes nothing
// and is reported at startup by [reportRemovedFlags], the way a removed
// variable is reported by [config.RetiredEnvUses].
func registerRemovedFlags() {
	for _, removed := range config.RemovedSettings() {
		flag.String(removed.Flag, "", removedFlagUsage)
	}
}

// removedFlagUses returns the warning for each removed setting's flag passed
// on this command line, in the order [config.RemovedSettings] lists them.
func removedFlagUses() []string {
	var lines []string
	for _, removed := range config.RemovedSettings() {
		if flagWasSet(removed.Flag) {
			lines = append(lines, removed.FlagLine())
		}
	}
	return lines
}

// reportRemovedFlags logs a warning for each removed setting's flag passed on
// this command line. A removed flag never refuses: it withholds nothing the
// deployment serves, so ignoring it serves what the operator asked for.
func reportRemovedFlags() {
	for _, line := range removedFlagUses() {
		slog.Warn(line) //#nosec G706 -- the text is built by config from its own compile-time list
	}
}
