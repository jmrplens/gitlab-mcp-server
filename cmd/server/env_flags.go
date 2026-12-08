// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"os"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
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
var envBackedFlags = []struct {
	// flagName is what the operator types.
	flagName string
	// envName is the variable the rest of the process actually reads.
	envName string
	// value holds the parsed flag, filled by registerEnvBackedFlags.
	value *string
	// usage is the help text.
	usage string
}{
	{
		flagName: "log-level",
		envName:  "GITLAB_MCP_LOG_LEVEL",
		usage:    "Logging verbosity: debug, info, warn or error",
	},
	{
		flagName: "client-compat",
		envName:  "GITLAB_MCP_CLIENT_COMPAT",
		usage:    "Per-client response compatibility: auto (default) or off",
	},
	{
		flagName: "upload-max-file-size",
		envName:  "GITLAB_MCP_UPLOAD_MAX_FILE_SIZE",
		usage:    "Largest local file the upload and file-read tools accept, an import archive included: a byte count, or one with a KB, MB or GB suffix (default 2GB, at most 1024GB)",
	},
	{
		flagName: "yolo-mode",
		envName:  "GITLAB_MCP_YOLO_MODE",
		usage:    "Skip the confirmation prompt on destructive actions: true or false",
	},
	{
		flagName: "description-substitutions",
		envName:  "GITLAB_MCP_DESCRIPTION_SUBSTITUTIONS",
		usage:    "Rewrite listed descriptions and titles for strict gateway validators: comma-separated old=new pairs (escape with backslash)",
	},
	{
		flagName: "allow-private-instances",
		envName:  gitlabclient.AllowPrivateInstancesEnv,
		usage:    "Permit a destination this server's operator did not choose (a GITLAB-URL header under --allow-any-gitlab-url, or a redirect hop that left the instance) to resolve to a private, loopback or CGNAT address: true or false. Cloud metadata addresses stay refused",
	},
	{
		flagName: "pprof-addr",
		envName:  "GITLAB_MCP_PPROF_ADDR",
		usage:    "Serve Go's profiling handlers (net/http/pprof) on this loopback address, e.g. 127.0.0.1:6060; empty serves nothing. Refused unless the host is loopback",
	},
	{
		// INV-017 asks a flag of a limit in HTTP mode, and the listen
		// ceiling had none (issue 957). It is read once per server built, on
		// either transport, so writing the variable is the whole of it.
		flagName: "max-listen-streams",
		envName:  maxListenStreamsEnv,
		usage:    "Concurrent subscriptions/listen streams one credential may hold open (default 64; 0 removes this ceiling, and the process-wide one of 512 stays). A value that is not a whole number of 0 or more warns and keeps the default",
	},
	{
		// Read by config.LanguageFromEnv, which stdio's config.Load and HTTP
		// mode's overlay both call, so a language without a catalog is refused
		// before either transport serves, as the variable is.
		flagName: "language",
		envName:  "GITLAB_MCP_LANGUAGE",
		usage:    "Language of the texts the client shows a person (elicitation questions, form field titles, progress messages): en|es (default en)",
	},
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
