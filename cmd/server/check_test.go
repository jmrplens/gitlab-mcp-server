// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/netfixture"
)

// checkGitLab is a stand-in instance for --check: it answers the requests a
// stdio start sends, and each field turns one of them into the answer a case
// needs.
type checkGitLab struct {
	// userStatus, when set, is the status GET /api/v4/user answers with, and
	// userBody its body; unset answers the user.
	userStatus int
	userBody   string
	// versionStatus, when set, is the status GET /api/v4/version answers
	// with instead of the version, and versionBody its body, a generic
	// message when unset.
	versionStatus int
	versionBody   string
	// version, when set, is the version answer in place of one that names no
	// build.
	version string
	// scopes, when set, is what the token's self description reports; unset
	// leaves it unanswered, which a start reads as detection unavailable.
	scopes []string
}

// start serves the stand-in and returns its base URL.
func (g *checkGitLab) start(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(hdrContentType, mimeJSON)
		switch r.URL.Path {
		case "/api/v4/user":
			if g.userStatus != 0 {
				w.WriteHeader(g.userStatus)
				_, _ = w.Write([]byte(g.userBody))
				return
			}
			_, _ = w.Write([]byte(`{"id":7,"username":"someone","name":"Some One"}`))
		case "/api/v4/version":
			if g.versionStatus != 0 {
				w.WriteHeader(g.versionStatus)
				body := g.versionBody
				if body == "" {
					body = `{"message":"unavailable"}`
				}
				_, _ = w.Write([]byte(body))
				return
			}
			if g.version != "" {
				_, _ = w.Write([]byte(g.version))
				return
			}
			_, _ = w.Write([]byte(`{"version":"17.0.0","revision":"abcdef"}`))
		case "/api/v4/personal_access_tokens/self":
			if g.scopes == nil {
				http.NotFound(w, r)
				return
			}
			scopes, err := json.Marshal(g.scopes)
			if err != nil {
				t.Errorf("encoding the token's scopes: %v", err)
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"id":1,"name":"check","active":true,"scopes":` + string(scopes) + `}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// checkEnv points the stdio configuration at instance, with nothing a
// developer's own environment or dotenv file could add to it.
//
// Blanking the variables is not enough on its own: config.Load reads
// ~/.gitlab-mcp-server.env whatever GITLAB_MCP_ENV_FILE says, and that file
// sets every variable it names that the process has not, so the home
// directory is a fresh one as well (USERPROFILE is where os.UserHomeDir looks
// on Windows). Every variable of the settings table is set to empty rather
// than a list written here, so a setting added to the table is isolated too.
func checkEnv(t *testing.T, instance string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, setting := range config.Settings() {
		if setting.Variable != "" {
			t.Setenv(setting.Variable, "")
		}
	}
	t.Setenv(config.EnvFileVar, "")
	t.Setenv("OTEL_SDK_DISABLED", "")
	t.Setenv("GITLAB_URL", instance)
	t.Setenv("GITLAB_TOKEN", testToken)
}

// grantRefusal is the body GitLab answers a fine-grained token with when its
// grant does not carry the permission the route takes, naming that permission.
func grantRefusal(permission string) string {
	return `{"error":"insufficient_granular_scope","error_description":"Access denied: This operation requires a ` +
		`fine-grained personal access token with the following instance permissions: [` + permission + `]."}`
}

// deadInstance is an instance address nothing answers, in the shape the
// failure table's instance column takes.
func deadInstance(t *testing.T) string {
	t.Helper()
	return netfixture.DeadEndpoint(t)
}

// keepDefaultLogger restores the default logger and the base handler that
// --check replaces, so a case does not leave its stderr buffer installed for
// the next test.
func keepDefaultLogger(t *testing.T) {
	t.Helper()
	originalLogger, originalBase := slog.Default(), baseLogHandler
	t.Cleanup(func() {
		slog.SetDefault(originalLogger)
		baseLogHandler = originalBase
	})
}

// TestRunCheck_AWorkingConfiguration_ReportsWhatAClientIsServed runs the check
// against an instance that accepts the token, and asserts the report names the
// instance, the version and user it answered, the tier and its source, the
// surface, and the number of tools a client's tools/list is answered with.
func TestRunCheck_AWorkingConfiguration_ReportsWhatAClientIsServed(t *testing.T) {
	cases := []struct {
		name    string
		version string
		env     map[string]string
		want    []string
	}{
		{
			name:    "a paid tier pinned on Community Edition",
			version: `{"version":"19.7.0","enterprise":false}`,
			env:     map[string]string{"GITLAB_MCP_TIER": "ultimate"},
			want: []string{
				"  build     Community Edition\n",
				"  tier      free, since GitLab Community Edition takes no license; GITLAB_MCP_TIER named ultimate\n",
			},
		},
		{
			name:    "a tier pinned on Enterprise Edition",
			version: `{"version":"19.7.0-ee","enterprise":true}`,
			env:     map[string]string{"GITLAB_MCP_TIER": "free"},
			want:    []string{"  build     Enterprise Edition\n", "  tier      free, pinned by GITLAB_MCP_TIER\n"},
		},
		{
			name: "the default surface and a detected tier",
			want: []string{
				"  version   17.0.0\n", "  user      someone (id 7)\n", "  tier      free, detected from the instance\n",
				"  surface   dynamic\n", "  tools     2\n",
			},
		},
		{
			name: "a tier the operator pinned",
			env:  map[string]string{"GITLAB_MCP_TIER": "premium"},
			want: []string{"  tier      premium, pinned by GITLAB_MCP_TIER\n"},
		},
		{
			name: "the meta surface",
			env:  map[string]string{"GITLAB_MCP_TOOL_SURFACE": "meta"},
			want: []string{"  surface   meta\n"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			instance := (&checkGitLab{version: tc.version}).start(t)
			checkEnv(t, instance)
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			keepDefaultLogger(t)

			report, err := runCheck(context.Background())
			if err != nil {
				t.Fatalf("runCheck() error = %v, want a report", err)
			}
			var out bytes.Buffer
			report.write(&out)
			printed := out.String()
			for _, want := range append([]string{"  instance  " + instance + "\n"}, tc.want...) {
				if !strings.Contains(printed, want) {
					t.Errorf("report does not carry %q:\n%s", want, printed)
				}
			}
		})
	}
}

// TestCheckBuildLine_EachBuild_IsNamed holds the build line of the report to
// one wording per build, GitLab.com among them, which no stand-in on the
// loopback interface can be taken for.
func TestCheckBuildLine_EachBuild_IsNamed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		build edition.Build
		want  string
	}{
		{"unknown", edition.BuildUnknown, "not readable with this token, so what only Enterprise Edition has is withheld at Free"},
		{"Community Edition", edition.BuildCommunity, "Community Edition"},
		{"Enterprise Edition", edition.BuildEnterprise, "Enterprise Edition"},
		{"GitLab.com", edition.BuildGitLabDotCom, "GitLab.com, which runs Enterprise Edition"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := checkBuildLine(tc.build); got != tc.want {
				t.Errorf("checkBuildLine() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRunCheck_TheMetaSurface_CountsWhatTheGateServes holds the tool count to
// the listing itself: the meta surface serves many more tools than the two the
// dynamic one does, so a count that read a constant, or the dynamic surface
// whatever was configured, fails here.
func TestRunCheck_TheMetaSurface_CountsWhatTheGateServes(t *testing.T) {
	instance := (&checkGitLab{}).start(t)
	checkEnv(t, instance)
	t.Setenv("GITLAB_MCP_TOOL_SURFACE", "meta")
	keepDefaultLogger(t)

	report, err := runCheck(context.Background())
	if err != nil {
		t.Fatalf("runCheck() error = %v", err)
	}
	if report.tools <= 2 {
		t.Errorf("tools = %d on the meta surface, want the meta tools the listing serves", report.tools)
	}
}

// TestRunCheck_AFailingFirstCall_NamesTheCause runs the check against each way
// the first call of a stdio client fails, and asserts it returns an error
// naming that cause rather than the degraded start a stdio server would make.
func TestRunCheck_AFailingFirstCall_NamesTheCause(t *testing.T) {
	cases := []struct {
		name     string
		instance func(t *testing.T) string
		env      map[string]string
		want     string
	}{
		{
			name:     "a token the instance refuses",
			instance: (&checkGitLab{userStatus: http.StatusUnauthorized, userBody: `{"message":"401 Unauthorized"}`}).start,
			want:     "refused GITLAB_TOKEN with HTTP 401",
		},
		{
			name: "a token below the read_api minimum",
			instance: (&checkGitLab{
				userStatus: http.StatusForbidden,
				userBody:   `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token."}`,
			}).start,
			want: "carries none of the api, read_api and read_user scopes",
		},
		{
			name:     "a token carrying read_user alone, which the start refuses",
			instance: (&checkGitLab{scopes: []string{"read_user"}}).start,
			want:     "the server refuses to list its tools",
		},
		{
			name:     "an address that answers something other than GitLab's API",
			instance: (&checkGitLab{userStatus: http.StatusNotFound, userBody: "not here"}).start,
			want:     "answered GET /api/v4/user with HTTP 404",
		},
		{
			name:     "an instance that accepts the token and does not answer its version",
			instance: (&checkGitLab{versionStatus: http.StatusServiceUnavailable}).start,
			want:     "did not answer GET /api/v4/version",
		},
		{
			name:     "an instance that is gone",
			instance: deadInstance,
			want:     "could not be reached",
		},
		{
			name:     "a configuration without a token",
			instance: (&checkGitLab{}).start,
			env:      map[string]string{"GITLAB_TOKEN": ""},
			want:     "the configuration does not load",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			instance := tc.instance(t)
			checkEnv(t, instance)
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			keepDefaultLogger(t)

			report, err := runCheck(context.Background())
			if err == nil {
				t.Fatalf("runCheck() = %+v, want an error naming %q", report, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("runCheck() error = %q, want it to name %q", err, tc.want)
			}
		})
	}
}

// TestRunCheck_AnInstanceThatNeverAnswers_EndsWithinTheDetectionBound points
// the check at an instance that accepts the connection and never answers,
// and asserts the check ends naming it as unreachable rather than holding the
// person who ran it for as long as the SDK's retries would.
func TestRunCheck_AnInstanceThatNeverAnswers_EndsWithinTheDetectionBound(t *testing.T) {
	checkEnv(t, netfixture.SilentEndpoint(t))
	keepDefaultLogger(t)

	started := time.Now()
	_, err := runCheck(context.Background())
	if err == nil || !strings.Contains(err.Error(), "could not be reached") {
		t.Fatalf("runCheck() error = %v, want the instance named as unreachable", err)
	}
	if elapsed := time.Since(started); elapsed > stdioDetectTimeout+5*time.Second {
		t.Errorf("the check took %s, want it ended by the %s detection bound", elapsed, stdioDetectTimeout)
	}
}

// TestRunCheckCommand_ExitStatus covers what the command line gets back: 0
// and the report on stdout for a working configuration, 1 and the cause on
// stderr for one that does not work, and 2 for a command line that resolves
// to HTTP mode, which has no configured credential to check, with advice that
// names what made it HTTP: a flag, or --transport=auto reading stdin.
func TestRunCheckCommand_ExitStatus(t *testing.T) {
	const nullStdin = "stdin is /dev/null, so no client is speaking to this process"
	cases := []struct {
		name       string
		choice     transportDecision
		gitlab     *checkGitLab
		wantExit   int
		wantStdout string
		wantStderr string
	}{
		{name: "a working configuration", gitlab: &checkGitLab{}, wantExit: checkExitPassed, wantStdout: "the stdio configuration reaches GitLab and serves tools"},
		{
			name: "a refused token", gitlab: &checkGitLab{userStatus: http.StatusUnauthorized},
			wantExit: checkExitFailed, wantStderr: "refused GITLAB_TOKEN with HTTP 401",
		},
		{
			name: "HTTP mode a flag asked for", choice: transportDecision{HTTP: true}, gitlab: &checkGitLab{},
			wantExit: checkExitMisusage, wantStderr: "run --check without --http or --transport=http, and use --probe",
		},
		{
			name: "HTTP mode --transport=auto inferred", choice: transportDecision{HTTP: true, Inference: nullStdin}, gitlab: &checkGitLab{},
			wantExit:   checkExitMisusage,
			wantStderr: "--transport=auto chose HTTP because " + nullStdin + ", so run --check with --transport=stdio or with a stdin, and use --probe",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkEnv(t, tc.gitlab.start(t))
			keepDefaultLogger(t)

			var stdout, stderr bytes.Buffer
			got := runCheckCommand(tc.choice, &httpConfig{}, &stdout, &stderr)
			if got != tc.wantExit {
				t.Errorf("exit = %d, want %d\nstderr: %s", got, tc.wantExit, stderr.String())
			}
			if !strings.Contains(stdout.String(), tc.wantStdout) {
				t.Errorf("stdout = %q, want it to carry %q", stdout.String(), tc.wantStdout)
			}
			if !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Errorf("stderr = %q, want it to carry %q", stderr.String(), tc.wantStderr)
			}
			if tc.wantExit == checkExitFailed && !strings.HasPrefix(stderr.String(), checkFailedPrefix) {
				t.Errorf("stderr = %q, want a failed check to open with %q", stderr.String(), checkFailedPrefix)
			}
			if tc.wantExit != checkExitPassed && stdout.Len() != 0 {
				t.Errorf("a check that did not pass printed a report: %q", stdout.String())
			}
		})
	}
}

// TestRunCheckCommand_LogsAtWarnUnlessALevelIsSet asserts the startup's
// progress lines stay off stderr by default, where the report replaces them,
// and come back when GITLAB_MCP_LOG_LEVEL asks for them.
func TestRunCheckCommand_LogsAtWarnUnlessALevelIsSet(t *testing.T) {
	cases := []struct {
		name     string
		level    string
		wantInfo bool
	}{
		{name: "unset", level: "", wantInfo: false},
		{name: "info", level: "info", wantInfo: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkEnv(t, (&checkGitLab{}).start(t))
			t.Setenv("GITLAB_MCP_LOG_LEVEL", tc.level)
			keepDefaultLogger(t)

			var stdout, stderr bytes.Buffer
			if got := runCheckCommand(transportDecision{}, &httpConfig{}, &stdout, &stderr); got != checkExitPassed {
				t.Fatalf("exit = %d, want 0\nstderr: %s", got, stderr.String())
			}
			if logged := strings.Contains(stderr.String(), `"level":"INFO"`); logged != tc.wantInfo {
				t.Errorf("INFO lines on stderr = %v, want %v:\n%s", logged, tc.wantInfo, stderr.String())
			}
		})
	}
}

// TestMain_Check_ReportsTheStartupLinesAndTheirRefusals drives main with
// --check beside flags only HTTP mode reads: one whose value is a setting is
// named at WARN and the check still runs, and one that withholds part of what
// the server serves refuses the check as it refuses a stdio start (issue
// 1045), so --check never passes a command line the server would not run. A
// refusal of the start's names the flag or variable in its ERROR line and the
// cause after the prefix every exit 1 carries, which a script matches.
func TestMain_Check_ReportsTheStartupLinesAndTheirRefusals(t *testing.T) {
	const startRefusal = checkFailedPrefix + checkStartupRefusal
	cases := []struct {
		name       string
		args       []string
		env        map[string]string
		wantExits  []int
		wantStderr []string
	}{
		{name: "a setting stdio does not read", args: []string{"-check", "-rate-limit-rps", "5"}, wantExits: []int{0}, wantStderr: []string{"--rate-limit-rps"}},
		{name: "a flag withholding tools", args: []string{"-check", "-read-only"}, wantExits: []int{1}, wantStderr: []string{`"flag":"--read-only"`, startRefusal}},
		{
			name: "a retired variable withholding tools", args: []string{"-check"}, env: map[string]string{"GITLAB_READ_ONLY": "true"},
			wantExits: []int{1}, wantStderr: []string{"GITLAB_READ_ONLY", startRefusal},
		},
		{name: "HTTP mode", args: []string{"-check", "-http"}, wantExits: []int{2}, wantStderr: []string{"--check verifies the configuration a stdio server runs with"}},
		{
			name: "a profile listener on every interface", args: []string{"-check", "-pprof-addr", "0.0.0.0:6060"},
			wantExits: []int{1}, wantStderr: []string{"0.0.0.0 is not a loopback address"},
		},
		{
			name: "a telemetry identity policy the server does not know", args: []string{"-check", "-telemetry", "-telemetry-identity", "bogus"},
			wantExits: []int{1}, wantStderr: []string{"a stdio start refuses this configuration"},
		},
		{
			name: "a telemetry identity rotation that does not parse", args: []string{"-check", "-telemetry", "-telemetry-identity-rotation", "often"},
			wantExits: []int{1}, wantStderr: []string{"a stdio start refuses this configuration"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withFreshFlagSet(t)
			checkEnv(t, (&checkGitLab{}).start(t))
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			keepDefaultLogger(t)

			var exits []int
			originalArgs, originalExit := os.Args, exitProcess
			os.Args = append([]string{"gitlab-mcp-server"}, tc.args...)
			exitProcess = func(code int) { exits = append(exits, code) }
			t.Cleanup(func() { os.Args, exitProcess = originalArgs, originalExit })
			stdout := captureStdout(t)
			stderr := captureStderr(t)

			main()

			logged, printed := stderr(), stdout()
			if !slices.Equal(exits, tc.wantExits) {
				t.Fatalf("exit codes = %v, want %v\nstderr: %s", exits, tc.wantExits, logged)
			}
			for _, want := range tc.wantStderr {
				if !strings.Contains(logged, want) {
					t.Errorf("stderr does not carry %s:\n%s", want, logged)
				}
			}
			if passed := strings.Contains(printed, "serves tools"); passed != slices.Equal(tc.wantExits, []int{0}) {
				t.Errorf("report printed = %v for exits %v:\n%s", passed, tc.wantExits, printed)
			}
		})
	}
}

// TestRefuseProcessSettings_RefusesWhatAStartRefuses holds the refusals
// --check makes before it loads the configuration to the ones a start makes:
// each setting runWithContext refuses is refused here with the same error, and
// a value telemetry would never judge, because it is off or vetoed by
// OTEL_SDK_DISABLED, is refused by neither.
func TestRefuseProcessSettings_RefusesWhatAStartRefuses(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		refused bool
	}{
		{name: "a profile listener on every interface", env: map[string]string{"GITLAB_MCP_PPROF_ADDR": ":6060"}, refused: true},
		{name: "a profile listener on a public address", env: map[string]string{"GITLAB_MCP_PPROF_ADDR": "0.0.0.0:6060"}, refused: true},
		{
			name:    "an identity policy telemetry does not know",
			env:     map[string]string{"GITLAB_MCP_TELEMETRY": "true", "GITLAB_MCP_TELEMETRY_IDENTITY": "bogus"},
			refused: true,
		},
		{
			name:    "an identity rotation that does not parse",
			env:     map[string]string{"GITLAB_MCP_TELEMETRY": "true", "GITLAB_MCP_TELEMETRY_IDENTITY_ROTATION": "often"},
			refused: true,
		},
		{name: "a loopback profile listener", env: map[string]string{"GITLAB_MCP_PPROF_ADDR": "127.0.0.1:6060"}},
		{name: "an unknown identity policy beside telemetry that is off", env: map[string]string{"GITLAB_MCP_TELEMETRY_IDENTITY": "bogus"}},
		{
			name: "an unknown identity policy beside telemetry the SDK switch vetoes",
			env:  map[string]string{"GITLAB_MCP_TELEMETRY": "true", "OTEL_SDK_DISABLED": "true", "GITLAB_MCP_TELEMETRY_IDENTITY": "bogus"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withFreshFlagSet(t)
			checkEnv(t, deadInstance(t))
			for key, value := range tc.env {
				t.Setenv(key, value)
			}

			got := refuseProcessSettings()
			if !tc.refused {
				if got != nil {
					t.Fatalf("refuseProcessSettings() = %v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("refuseProcessSettings() = nil, want the start's refusal")
			}
			// Asked only for a refused setting: runWithContext returns it
			// before it starts either transport.
			if started := runWithContext(context.Background(), nil); started == nil || started.Error() != got.Error() {
				t.Errorf("runWithContext() = %v, refuseProcessSettings() = %v, want the same refusal", started, got)
			}
		})
	}
}

// TestRunCheck_AFineGrainedGrant_ReportsWhatItCannotRead runs the check with
// a fine-grained token whose grant reads neither its own user nor the
// instance version, which GitLab refuses each with the permission it lacks,
// and asserts the check passes and says of both that this token cannot read
// them, rather than failing or printing an empty line.
func TestRunCheck_AFineGrainedGrant_ReportsWhatItCannotRead(t *testing.T) {
	instance := (&checkGitLab{
		userStatus:    http.StatusForbidden,
		userBody:      grantRefusal("User: Read"),
		versionStatus: http.StatusForbidden,
		versionBody:   grantRefusal("Metadata: Read"),
	}).start(t)
	checkEnv(t, instance)
	keepDefaultLogger(t)

	report, err := runCheck(context.Background())
	if err != nil {
		t.Fatalf("runCheck() error = %v, want a report", err)
	}
	var out bytes.Buffer
	report.write(&out)
	const unreadable = "  version   not readable with this token\n" +
		"  build     not readable with this token, so what only Enterprise Edition has is withheld at Free\n" +
		"  user      not readable with this token\n"
	if !strings.Contains(out.String(), unreadable) {
		t.Errorf("report does not carry %q:\n%s", unreadable, out.String())
	}
}

// TestRunCheck_AnInstanceSignedByAnUnknownAuthority_SaysHowToTrustIt points
// the check at an instance whose certificate no trusted authority signed,
// and asserts the error carries the hint the degraded-mode warning gives for
// it, which the stdio page's cause table documents.
func TestRunCheck_AnInstanceSignedByAnUnknownAuthority_SaysHowToTrustIt(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	checkEnv(t, srv.URL)
	keepDefaultLogger(t)

	_, err := runCheck(context.Background())
	if err == nil || !strings.Contains(err.Error(), untrustedAuthorityHint) {
		t.Fatalf("runCheck() error = %v, want it to carry %q", err, untrustedAuthorityHint)
	}
}

// refusedTransport is a transport whose connection is refused, standing in
// for an in-memory session failing, which it does not on its own.
type refusedTransport struct{}

// Connect refuses the connection.
func (refusedTransport) Connect(context.Context) (mcp.Connection, error) {
	return nil, errors.New("transport refused")
}

// TestRunCheck_AStepThatFails_NamesTheStep makes each step of the check that
// GitLab cannot make fail fail through its hook, and asserts the error names
// the step: building the client, the server, the catalog, and connecting
// either end of the session the tools are listed over.
func TestRunCheck_AStepThatFails_NamesTheStep(t *testing.T) {
	forced := errors.New("forced failure")
	cases := []struct {
		name    string
		arrange func(t *testing.T)
		want    string
	}{
		{
			name: "the GitLab client",
			arrange: func(t *testing.T) {
				t.Helper()
				replaceRegistrationHook(t, &newGitLabClient, func(*config.Config) (*gitlabclient.Client, error) { return nil, forced })
			},
			want: "the GitLab client could not be built: forced failure",
		},
		{
			name: "the MCP server",
			arrange: func(t *testing.T) {
				t.Helper()
				replaceRegistrationHook(t, &newCheckShell, func(context.Context, *gitlabclient.Client, *config.ServerConfig, ...serverOption) (*serverShell, error) {
					return nil, forced
				})
			},
			want: "the MCP server could not be built: forced failure",
		},
		{
			name: "the tool catalog",
			arrange: func(t *testing.T) {
				t.Helper()
				_ = failDynamicCatalog(t, nil)
			},
			want: "the tool catalog could not be built",
		},
		{
			name: "the server end of the session",
			arrange: func(t *testing.T) {
				t.Helper()
				replaceRegistrationHook(t, &newCheckTransports, func() (server, client mcp.Transport) {
					return refusedTransport{}, refusedTransport{}
				})
			},
			want: "server connect: transport refused",
		},
		{
			name: "the client end of the session",
			arrange: func(t *testing.T) {
				t.Helper()
				replaceRegistrationHook(t, &newCheckTransports, func() (server, client mcp.Transport) {
					serverEnd, _ := mcp.NewInMemoryTransports()
					return serverEnd, refusedTransport{}
				})
			},
			want: "client connect: transport refused",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkEnv(t, (&checkGitLab{}).start(t))
			keepDefaultLogger(t)
			tc.arrange(t)

			_, err := runCheck(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("runCheck() error = %v, want it to carry %q", err, tc.want)
			}
		})
	}
}
