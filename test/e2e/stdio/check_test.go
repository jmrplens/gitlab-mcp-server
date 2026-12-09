// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

// check_test.go drives --check against the real binary: the first call a
// stdio client would make, made by the command a person runs before
// configuring a client (issue 1107). It loads the stdio configuration from the
// environment and the dotenv file the flag names, asks the instance about the
// token, builds the catalog and lists its tools, and either prints what a
// client would be served on stdout and exits 0, or exits 1 naming why the
// call would fail.
package stdioe2e

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// checkWithin bounds one --check run. The check is bounded by the start's own
// ten-second detection bound, so this is the backstop of a binary that hangs.
const checkWithin = 60 * time.Second

// checkRun is what one --check run left: what it printed on each stream and
// how it exited.
type checkRun struct {
	stdout, stderr string
	code           int
}

// runCheck runs the binary with --check and the given arguments, in an
// environment built from scratch as [startSessionIn] builds it, and waits for
// it to exit. stdin is the null device, which is not a pipe and not a
// terminal, so neither the transport inference nor the first-run screen is
// what the run answers.
func runCheck(t *testing.T, env map[string]string, args ...string) checkRun {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), checkWithin)
	defer cancel()
	bin := serverBinary(t)
	args = append([]string{"--check"}, args...)
	cmd := exec.CommandContext(ctx, bin, args...)
	environ := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	environ = append(environ, raceEnviron()...)
	environ = append(environ, coverEnviron(t)...)
	for k, v := range env {
		environ = append(environ, k+"="+v)
	}
	cmd.Env = withPlatformHome(environ)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("--check did not exit within %s\nstderr: %s", checkWithin, stderr.String())
	}
	code := 0
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("running --check: %v", err)
	}
	return checkRun{stdout: stdout.String(), stderr: stderr.String(), code: code}
}

// TestCheck_AWorkingConfiguration_PrintsWhatAClientIsServed runs --check
// against an instance that accepts the token, and asserts it exits 0 having
// printed the instance, the version and user it answered, the tier, the
// surface and the two tools the default surface lists, and nothing but that
// report on stdout.
func TestCheck_AWorkingConfiguration_PrintsWhatAClientIsServed(t *testing.T) {
	gitlab := startFakeGitLab(t)
	env := baseEnv(gitlab.URL)
	delete(env, "GITLAB_MCP_LOG_LEVEL")

	run := runCheck(t, env)

	if run.code != 0 {
		t.Fatalf("exit = %d, want 0\nstdout: %s\nstderr: %s", run.code, run.stdout, run.stderr)
	}
	for _, want := range []string{
		"the stdio configuration reaches GitLab and serves tools\n",
		"  instance  " + gitlab.URL + "\n",
		"  version   17.0.0\n",
		"  user      someone (id 7)\n",
		"  tier      free, detected from the instance\n",
		"  surface   dynamic\n",
		"  tools     2\n",
	} {
		t.Run(strings.TrimSpace(want), func(t *testing.T) {
			if !strings.Contains(run.stdout, want) {
				t.Errorf("stdout does not carry %q:\n%s", want, run.stdout)
			}
		})
	}
	if strings.Contains(run.stderr, `"level":"INFO"`) {
		t.Errorf("--check wrote the start's INFO lines with no log level set, which the report replaces:\n%s", run.stderr)
	}
}

// TestCheck_TheEnvFileFlag_ConfiguresTheCheck asserts --check reads the
// dotenv file --env-file names, which is where a deployment that keeps its
// token out of the client configuration puts it, so the check tests the
// configuration the server would run with rather than the shell's.
func TestCheck_TheEnvFileFlag_ConfiguresTheCheck(t *testing.T) {
	gitlab := startFakeGitLab(t)

	run := runCheck(t, nil, "--env-file="+envFileNaming(t, gitlab.URL))

	if run.code != 0 {
		t.Fatalf("exit = %d, want 0\nstderr: %s", run.code, run.stderr)
	}
	if want := "  instance  " + gitlab.URL + "\n"; !strings.Contains(run.stdout, want) {
		t.Errorf("stdout does not carry %q:\n%s", want, run.stdout)
	}
}

// TestCheck_AFailingFirstCall_ExitsOneNamingTheCause runs --check against each
// way the first call fails and asserts it exits 1, prints no report, and names
// the cause on stderr, where a stdio server would have started degraded and
// said so only in a log line nobody reads.
func TestCheck_AFailingFirstCall_ExitsOneNamingTheCause(t *testing.T) {
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"401 Unauthorized"}`))
	}))
	t.Cleanup(refusing.Close)

	// Every exit 1 names its cause after this prefix, which a script matches.
	const failed = "gitlab-mcp-server --check failed: "
	const startRefusal = failed + "a stdio start refuses this command line or environment"
	retired := baseEnv(startFakeGitLab(t).URL)
	retired["GITLAB_READ_ONLY"] = "true"
	cases := []struct {
		name string
		env  map[string]string
		args []string
		want []string
	}{
		{name: "a token the instance refuses", env: baseEnv(refusing.URL), want: []string{failed, "refused GITLAB_TOKEN with HTTP 401"}},
		{
			name: "no token at all",
			env:  map[string]string{"GITLAB_URL": refusing.URL},
			want: []string{failed + "the configuration does not load"},
		},
		{
			name: "a flag withholding tools, which a stdio start refuses",
			env:  baseEnv(startFakeGitLab(t).URL), args: []string{"--read-only"},
			want: []string{`"flag":"--read-only"`, startRefusal},
		},
		{
			name: "a retired variable withholding tools, which a stdio start refuses",
			env:  retired,
			want: []string{"GITLAB_READ_ONLY", startRefusal},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := runCheck(t, tc.env, tc.args...)
			if run.code != 1 {
				t.Fatalf("exit = %d, want 1\nstdout: %s\nstderr: %s", run.code, run.stdout, run.stderr)
			}
			for _, want := range tc.want {
				if !strings.Contains(run.stderr, want) {
					t.Errorf("stderr does not name %q:\n%s", want, run.stderr)
				}
			}
			if run.stdout != "" {
				t.Errorf("a check that failed printed on stdout:\n%s", run.stdout)
			}
		})
	}
}

// TestCheck_HTTPMode_IsRefusedAsAMisusage asserts --check given --http exits
// 2: an HTTP deployment takes each caller's token with the request, so there
// is no configured credential for it to check.
func TestCheck_HTTPMode_IsRefusedAsAMisusage(t *testing.T) {
	run := runCheck(t, baseEnv(startFakeGitLab(t).URL), "--http")

	if run.code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr: %s", run.code, run.stderr)
	}
	if want := "--check verifies the configuration a stdio server runs with"; !strings.Contains(run.stderr, want) {
		t.Errorf("stderr does not carry %q:\n%s", want, run.stderr)
	}
}
