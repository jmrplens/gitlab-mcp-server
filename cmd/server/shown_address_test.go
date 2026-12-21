// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// shown_address_test.go holds this program to never printing what an operator
// wrote in a flag or a variable, whichever one it is: the settings table says
// which there are, and each is given what a credential looks like when it is
// pasted in the wrong place.

package main

import (
	"flag"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// sweepTail ends every credential of [sweepSecrets] but for what closes it,
// and is what is searched for: a message that cuts the front of a value, or
// escapes it, still holds its end.
const sweepTail = "fake000"

// sweepSecrets are the shapes a credential has when it is pasted into a
// setting that takes none. None of them is real. Only the first is one a
// pattern recognizes.
var sweepSecrets = []struct{ name, value string }{
	{"a token", "glpat-FAKEfakeFAKE" + sweepTail + "1"},
	{"a token cut by one character", "glpat-FAKEfakeFAKE" + sweepTail},
	{"a token without its prefix", "FAKEfakeFAKE" + sweepTail + "1"},
	{"a key on its lines", "-----BEGIN PRIVATE KEY-----\nMIGHAgEAMBMGByqGSM49AgEG\nAQQg" + sweepTail + "1\n-----END PRIVATE KEY-----\n"},
	{"a key on one line", `-----BEGIN PRIVATE KEY-----\nMIGHAgEAMBMGByqGSM49AgEG\nAQQg` + sweepTail + `1\n-----END PRIVATE KEY-----\n`},
	{"a key without its header", "MIGHAgEAMBMGByqGSM49AgEG/AQQg" + sweepTail + "1"},
	{"a login", "https://user:FAKEfakeFAKE" + sweepTail + "1@host.example.test"},
	{"a login whose key holds a slash", "https://user:1234/FAKE" + sweepTail + "1@host.example.test"},
	{"a login without a scheme", "user:FAKEfakeFAKE" + sweepTail + "1@host.example.test:4317"},
	{"another setting run into it", "x;GITLAB_TOKEN=FAKEfakeFAKE" + sweepTail + "1"},
	{"another program's setting run into an address", "https://host.example.test/x;PROXY_PASSWORD=FAKE" + sweepTail + "1"},
	{"another setting run into a pair", "e.g.=for example;PROXY_PASSWORD=FAKE" + sweepTail + "1"},
}

// sweepExempt is the one flag that repeats its value: a command a person runs
// in a terminal, whose answer says what it searched for.
const sweepExempt = "tool-search"

// sweepCompanions are the flags without which a value is refused before it is
// read, so that what reads it is reached too.
var sweepCompanions = map[string][]string{
	"tls-cert":             {"-tls-key=/nonexistent/key.pem"},
	"tls-key":              {"-tls-cert=/nonexistent/cert.pem"},
	"trusted-proxies":      {"-trusted-proxy-header=X-Real-IP"},
	"trusted-proxy-header": {"-trusted-proxies=127.0.0.1"},
	"public-url":           {"-auth-mode=oauth"},
}

// sweepRun runs main with env and args and returns everything it wrote, the
// flag package's usage included. Standard input is closed, so a stdio server
// that starts ends at once.
func sweepRun(t *testing.T, env map[string]string, args ...string) string {
	t.Helper()
	withFreshFlagSet(t)
	clearConfigurationEnv(t)
	t.Setenv("AUTOPILOT", "")
	for name, value := range env {
		t.Setenv(name, value)
	}
	closedStdin(t)

	originalExit, originalArgs := exitProcess, os.Args
	originalLogger, originalBase := slog.Default(), baseLogHandler
	exitProcess = func(int) {}
	os.Args = append([]string{"gitlab-mcp-server"}, args...)
	t.Cleanup(func() {
		exitProcess, os.Args = originalExit, originalArgs
		slog.SetDefault(originalLogger)
		baseLogHandler = originalBase
		toolutil.SetLocalFilesystemAccess(true)
	})
	stdout, stderr := captureStdout(t), captureStderr(t)
	flag.CommandLine.SetOutput(os.Stderr)

	main()

	return stdout() + stderr()
}

// TestMain_CredentialInAnySetting_IsNeverPrinted gives every flag and every
// variable of the settings table each of [sweepSecrets], on both transports,
// and looks for its end in everything the process writes. A setting added to
// the table is judged from then on.
//
// GITLAB_TOKEN is in the table, so the one setting that does hold a credential
// is swept as well. The HTTP runs end at a listen address another listener
// holds, as [runMainOverHTTPOnABusyAddress]'s do. The telemetry settings do
// nothing here, telemetry being off: test/e2e/stdio sweeps them against the
// real binary.
func TestMain_CredentialInAnySetting_IsNeverPrinted(t *testing.T) {
	gitlab := newMockGitLabServer(t)
	busy := newMockGitLabServer(t)
	withToolSettings(t, 0, 1, true)
	base := map[string]string{"GITLAB_URL": gitlab.URL, "GITLAB_TOKEN": testToken}
	modes := []struct {
		name string
		args []string
	}{
		{"stdio", nil},
		{"http", []string{"-http", "-gitlab-url=" + gitlab.URL, "-http-addr=" + strings.TrimPrefix(busy.URL, "http://")}},
	}

	for _, setting := range config.Settings() {
		if setting.Flag == sweepExempt {
			continue
		}
		for _, mode := range modes {
			for _, secret := range sweepSecrets {
				if setting.Flag != "" {
					t.Run("--"+setting.Flag+"/"+mode.name+"/"+secret.name, func(t *testing.T) {
						args := slices.Concat(mode.args, sweepCompanions[setting.Flag], []string{"-" + setting.Flag + "=" + secret.value})
						assertNoSecret(t, sweepRun(t, base, args...))
					})
				}
				if setting.Variable != "" {
					t.Run(setting.Variable+"/"+mode.name+"/"+secret.name, func(t *testing.T) {
						env := map[string]string{"GITLAB_URL": gitlab.URL, "GITLAB_TOKEN": testToken}
						env[setting.Variable] = secret.value
						assertNoSecret(t, sweepRun(t, env, mode.args...))
					})
				}
			}
		}
	}
}

// assertNoSecret fails when output holds the end of a [sweepSecrets] value.
func assertNoSecret(t *testing.T, output string) {
	t.Helper()
	if strings.Contains(strings.ToLower(output), sweepTail) {
		t.Errorf("the credential was printed:\n%s", output)
	}
}

// TestShownListenAddr_ASocketIsNotNamed verifies how a listen address is
// named: a socket's path is not shown, and a TCP address is.
func TestShownListenAddr_ASocketIsNotNamed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, addr, want string }{
		{"a TCP address", "0.0.0.0:8080", "0.0.0.0:8080"},
		{"a socket", "/run/mcp.sock", "(a socket path, not shown)"},
		{"a host name", "mcp.internal:8080", config.NotShown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := shownListenAddr(tc.addr); got != tc.want {
				t.Errorf("shownListenAddr(%q) = %q, want %q", tc.addr, got, tc.want)
			}
		})
	}
}

// TestShownProxies_AreTheRangesTheyWereReadAs verifies that the startup line
// names the proxies a deployment trusts by what they were parsed into.
func TestShownProxies_AreTheRangesTheyWereReadAs(t *testing.T) {
	t.Parallel()
	got := shownProxies([]string{"10.1.2.3/8", "::1", "unix"})
	if want := []string{"10.0.0.0/8", "::1/128", "unix"}; !slices.Equal(got, want) {
		t.Errorf("shownProxies() = %q, want %q", got, want)
	}
}

// TestShownProxyHeader_NamesOnlyAKnownHeader verifies that the header a
// deployment trusts is named when it is one a proxy is known to set, in this
// server's spelling, and left out otherwise.
func TestShownProxyHeader_NamesOnlyAKnownHeader(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, header, want string }{
		{"none", "", ""},
		{"a known one", "x-forwarded-for", "X-Forwarded-For"},
		{"another", "X-Corp-Client", config.NotShown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := shownProxyHeader(tc.header); got != tc.want {
				t.Errorf("shownProxyHeader(%q) = %q, want %q", tc.header, got, tc.want)
			}
		})
	}
}
