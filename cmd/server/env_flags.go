// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"os"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

// envBackedFlags are the settings whose only home used to be an environment
// variable, given a flag each so that one command can configure the whole
// server.
//
// # Why the flag writes the variable instead of being read directly
//
// Each of these is consumed somewhere that reads the process environment and
// nothing else: parseLogLevel takes config.Getenv("LOG_LEVEL"),
// clientcompat.Enabled reads CLIENT_COMPAT, toolutil.IsYOLOMode reads GITLAB_MCP_YOLO_MODE
// and AUTOPILOT, and the upload limit is read by config.UploadMaxFileSizeFromEnv,
// which stdio's config.Load and HTTP mode's overlay both call, so a malformed
// value is refused the same way from the flag and from the variable (issue
// 1170). The language is read the same way, by config.LanguageFromEnv.
// Threading a flag value to each of those would mean five new
// parameters through five unrelated call paths, and it would create a second
// source of truth in every one of them: a reader that consults the flag and a
// reader that consults the variable, disagreeing the first time somebody adds a
// caller.
//
// So the flag sets the variable, once, before anything reads either. There
// stays exactly one reader per setting, the precedence rule is the same one
// this server already documents (an explicitly passed flag beats the
// environment beats the default), and nothing downstream needs to know a flag
// exists.
//
// # Why GITLAB_TOKEN is not in this list
//
// It is the one setting deliberately left without a flag, and that is a
// security position rather than an oversight. A token on a command line is
// visible to every user on the machine through ps, is captured by process
// accounting, and lands in shell history. The environment is not perfect
// either, but it is not world-readable on any platform this server supports.
// A --gitlab-token flag would make the insecure path the convenient one.
//
// # Where the list comes from
//
// The flags are the rows the settings table in internal/config lists in the
// command-line reference's environment-backed section (issue 1108), each with
// the variable it writes and the help text it is registered with, so the list
// and the reference that documents it cannot disagree. Two of them carry a
// reason worth keeping beside the code: --max-listen-streams exists because
// INV-017 asks a flag of a limit in HTTP mode and the listen ceiling had none
// (issue 957), and it is read once per server built, on either transport, so
// writing the variable is the whole of it; --language is read by
// config.LanguageFromEnv, which stdio's config.Load and HTTP mode's overlay
// both call, so a language without a catalog is refused before either
// transport serves, as the variable is.
// TestEnvBackedFlags_NameTheVariablesTheirReadersRead holds the variables of
// the rows whose readers spell them as a constant to that constant.
var envBackedFlags = envBackedFlagsFromSettings()

// envBackedFlag is one flag that writes its variable.
type envBackedFlag struct {
	// flagName is what the operator types.
	flagName string
	// envName is the variable the rest of the process actually reads.
	envName string
	// value holds the parsed flag, filled by registerEnvBackedFlags.
	value *string
	// usage is the help text.
	usage string
}

// envBackedFlagsFromSettings reads the environment-backed flags out of the
// settings table, in the order the command-line reference lists them.
func envBackedFlagsFromSettings() []envBackedFlag {
	rows := config.SettingsInCLISection(config.CLIEnvBacked)
	flags := make([]envBackedFlag, 0, len(rows))
	for _, row := range rows {
		flags = append(flags, envBackedFlag{flagName: row.Flag, envName: row.Variable, usage: row.Usage})
	}
	return flags
}

// registerEnvBackedFlags declares the flags. Call before flag.Parse.
func registerEnvBackedFlags() {
	for i := range envBackedFlags {
		entry := &envBackedFlags[i]
		entry.value = flag.String(entry.flagName, "", entry.usage)
	}
}

// applyEnvBackedFlags copies each explicitly passed flag into its environment
// variable. Call after flag.Parse and before anything reads configuration.
//
// Only flags that were actually passed are copied, which is what preserves the
// precedence: a variable already exported keeps its value unless the operator
// typed the flag as well. An unset flag writes nothing, so it cannot clear a
// variable by accident, which a naive implementation writing the empty string
// would do to every deployment that configures through the environment.
//
// The prefixed spelling is what gets written, because that is the one
// [config.Getenv] prefers. Writing the deprecated name instead would put a
// flag the operator typed on the losing side of their own exported
// GITLAB_MCP_ variable, and would report the flag as a deprecated variable in
// the startup warnings.
func applyEnvBackedFlags() {
	for _, entry := range envBackedFlags {
		// A flag is passed only once registerEnvBackedFlags has registered
		// it, which is also what fills value, so a passed flag always has one.
		if !isFlagPassed(entry.flagName) {
			continue
		}
		// The error is ignored for the same reason os.Setenv's error exists at
		// all: it can only fail on a name containing NUL or "=", and these
		// names are compile-time constants.
		_ = os.Setenv(entry.envName, *entry.value)
	}
}
