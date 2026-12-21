// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

// secret_output_test.go holds the process to never writing a credential of
// its own configuration where a client can read it. A client keeps what a
// stdio server writes on stderr in a log file, so a token printed there once
// is a token on disk. What each package decides to print is its own tests'
// question; only the real binary answers what reaches the two pipes.
package stdioe2e

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/netfixture"
)

// secretOutputToken is the credential these tests hand the server and look
// for afterwards. The tail is searched for rather than the whole, so a
// message that cuts or escapes the front of it is still caught.
const (
	secretOutputToken = "glpat-stdio-e2e-" + secretOutputTail
	secretOutputTail  = "SECRETTAIL0001"
)

// valueNotShown is what stands where a refused value would be quoted, spelled
// here because this module cannot import internal/config.
const valueNotShown = "(value not shown, since it may hold a credential)"

// secretOutputExit bounds the wait for a start that refuses its configuration.
const secretOutputExit = 30 * time.Second

// TestEnvFile_ThatDoesNotParse_NeverPrintsTheToken starts the binary with a
// dotenv file it cannot use, named by the variable, by the flag and left in
// the home directory, and asserts stderr says which file and line is wrong
// and holds no part of the token.
//
// The parser's own error quotes the file from the faulty line on, and a value
// that took in the next setting is quoted by the parser of that value, so
// each case is one a person writes by accident: a missing equals sign, a
// quote left open, two settings on one line and the byte order mark Windows
// editors save.
func TestEnvFile_ThatDoesNotParse_NeverPrintsTheToken(t *testing.T) {
	gitlab := startFakeGitLab(t)
	urlLine := "GITLAB_URL=" + gitlab.URL + "\n"

	contents := []struct {
		name string
		body string
		line string
	}{
		{name: "no equals sign", body: urlLine + "GITLAB_TOKEN " + secretOutputToken + "\n", line: "line 2"},
		{name: "a faulty line above the token", body: "not a setting\nGITLAB_TOKEN=" + secretOutputToken + "\n", line: "line 1"},
		{name: "a quote left open", body: urlLine + `GITLAB_TOKEN="` + secretOutputToken + "\n", line: "line 2"},
		{name: "a byte order mark", body: "\ufeff" + urlLine + "GITLAB_TOKEN=" + secretOutputToken + "\n", line: "line 1"},
		{name: "a quote closed after the token", body: `GITLAB_MCP_TOOL_SURFACE="meta` + "\nGITLAB_TOKEN=" + secretOutputToken + "\"\n" + urlLine, line: "line 1"},
		{name: "two settings on one line", body: urlLine + "GITLAB_MCP_TOOL_SURFACE=meta GITLAB_TOKEN=" + secretOutputToken + "\n", line: "line 2"},
		{name: "a semicolon for the line end", body: urlLine + "GITLAB_MCP_TOOL_SURFACE=meta;GITLAB_TOKEN=" + secretOutputToken + "\n", line: "line 2"},
		{name: "a comma for the line end", body: urlLine + "GITLAB_MCP_TOOL_SURFACE=meta,GITLAB_TOKEN=" + secretOutputToken + "\n", line: "line 2"},
		{name: "a comma after the address", body: "GITLAB_URL=" + gitlab.URL + ",GITLAB_TOKEN=" + secretOutputToken + "\n", line: "line 1"},
		{name: "no line end at all", body: urlLine + "GITLAB_MCP_TIER=freeGITLAB_TOKEN=" + secretOutputToken + "\n", line: "line 2"},
		{name: "colons for equals signs", body: urlLine + "GITLAB_MCP_TOOL_SURFACE: meta GITLAB_TOKEN: " + secretOutputToken + "\n", line: "line 2"},
		{name: "a quote closed after the token, with a colon", body: `GITLAB_MCP_TOOL_SURFACE="meta` + "\nGITLAB_TOKEN: " + secretOutputToken + "\"\n" + urlLine, line: "line 1"},
		{name: "a quote closed after the token, with no equals sign", body: `GITLAB_MCP_TOOL_SURFACE="meta` + "\nGITLAB_TOKEN " + secretOutputToken + "\"\n" + urlLine, line: "line 1"},
		{name: "a quote closed after the token, in lower case", body: `GITLAB_MCP_TOOL_SURFACE="meta` + "\ngitlab_token=" + secretOutputToken + "\"\n" + urlLine, line: "line 1"},
	}
	ways := []struct {
		name  string
		file  string
		start func(t *testing.T, home, path string) *session
	}{
		{name: "variable", file: "named.env", start: func(t *testing.T, home, path string) *session {
			t.Helper()
			return startSession(t, map[string]string{"HOME": home, "GITLAB_MCP_ENV_FILE": path})
		}},
		{name: "flag", file: "named.env", start: func(t *testing.T, home, path string) *session {
			t.Helper()
			return startSessionWithArgs(t, map[string]string{"HOME": home}, "--env-file="+path)
		}},
		{name: "home", file: envFileHomeName, start: func(t *testing.T, home, _ string) *session {
			t.Helper()
			return startSession(t, map[string]string{"HOME": home})
		}},
	}

	for _, content := range contents {
		for _, way := range ways {
			t.Run(content.name+"/"+way.name, func(t *testing.T) {
				home := t.TempDir()
				path := filepath.Join(home, way.file)
				if err := os.WriteFile(path, []byte(content.body), 0o600); err != nil {
					t.Fatalf("writing the env file: %v", err)
				}

				s := way.start(t, home, path)
				code, exited := s.waitExit(t, secretOutputExit)
				logs := s.stderrText()
				if !exited || code == 0 {
					t.Errorf("exited = %v with status %d, want a refused start: the file holds the only token\nstderr: %s", exited, code, logs)
				}
				for _, want := range []string{"could not be parsed at " + content.line, way.file} {
					if !strings.Contains(logs, want) {
						t.Errorf("stderr does not carry %q:\n%s", want, logs)
					}
				}
				if strings.Contains(logs, secretOutputTail) {
					t.Errorf("stderr holds the token:\n%s", logs)
				}
			})
		}
	}
}

// TestEnvironment_SettingHoldingAnother_NeverPrintsTheToken passes the two
// settings run together in the client's own environment, where no file is
// judged first, and asserts the start names the setting it refuses and leaves
// its value out. GITLAB_URL is the one whose value a tool's error names, so a
// start that accepted it would hand the token to the client.
func TestEnvironment_SettingHoldingAnother_NeverPrintsTheToken(t *testing.T) {
	gitlab := startFakeGitLab(t)

	for _, tt := range []struct{ name, setting, value, says string }{
		{name: "a fixed vocabulary", setting: "GITLAB_MCP_TOOL_SURFACE", value: "meta", says: "TOOL_SURFACE"},
		{name: "a tier", setting: "GITLAB_MCP_TIER", value: "free", says: "GITLAB_MCP_TIER"},
		{name: "a duration", setting: "GITLAB_MCP_ACTION_TIMEOUT", value: "5m", says: "ACTION_TIMEOUT"},
		{name: "a boolean", setting: "GITLAB_MCP_READ_ONLY", value: "true", says: "GITLAB_MCP_READ_ONLY"},
		{name: "the address", setting: "GITLAB_URL", value: "https://gitlab.invalid", says: "GITLAB_URL must be one URL"},
		{name: "the address with its slash", setting: "GITLAB_URL", value: gitlab.URL + "/", says: "GITLAB_URL must be one URL"},
		{name: "the address with a query", setting: "GITLAB_URL", value: gitlab.URL + "/?private_token=x", says: "GITLAB_URL must not carry a query"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := baseEnv(gitlab.URL)
			env[tt.setting] = tt.value + ",GITLAB_TOKEN=" + secretOutputToken
			s := startSession(t, env)
			if code, exited := s.waitExit(t, secretOutputExit); !exited || code == 0 {
				t.Errorf("exited = %v with status %d, want a refused start", exited, code)
			}
			logs := s.stderrText()
			if !strings.Contains(logs, tt.says) || !strings.Contains(logs, "value not shown") {
				t.Errorf("stderr does not name %s and say its value is left out:\n%s", tt.setting, logs)
			}
			if strings.Contains(logs, secretOutputTail) {
				t.Errorf("stderr holds the token:\n%s", logs)
			}
		})
	}
}

// TestDescriptionSubstitutions_LabelingASecret_RefuseTheStart gives a listed
// text a replacement that holds a key after its name, by each way of setting
// it, and asserts the start is refused by the position of the pair: what
// replaces a text is served to whoever lists the tools.
func TestDescriptionSubstitutions_LabelingASecret_RefuseTheStart(t *testing.T) {
	const variable = "GITLAB_MCP_DESCRIPTION_SUBSTITUTIONS"
	gitlab := startFakeGitLab(t)

	for _, shape := range []struct{ name, value string }{
		{"a key after the sign of an assignment", "e.g.=for example password := " + secretOutputTail},
		{"a key after two colons", "e.g.=for example password:: " + secretOutputTail},
		{"a key whose name is between underscores", "e.g.=for example _password_: " + secretOutputTail},
	} {
		for _, way := range []string{"variable", "flag", "file"} {
			t.Run(shape.name+"/"+way, func(t *testing.T) {
				env, args := baseEnv(gitlab.URL), []string(nil)
				switch way {
				case "variable":
					env[variable] = shape.value
				case "flag":
					args = []string{"--description-substitutions=" + shape.value}
				case "file":
					file := filepath.Join(t.TempDir(), "server.env")
					if err := os.WriteFile(file, []byte(variable+`="`+shape.value+`"`+"\n"), 0o600); err != nil {
						t.Fatalf("writing the env file: %v", err)
					}
					args = []string{"--env-file=" + file}
				}
				s := startSessionWithArgs(t, env, args...)
				if code, exited := s.waitExit(t, secretOutputExit); !exited || code == 0 {
					t.Errorf("exited = %v with status %d, want a refused start", exited, code)
				}
				logs := s.stderrText()
				if !strings.Contains(logs, "substitution 1 holds a credential") {
					t.Errorf("stderr does not say which pair it refuses:\n%s", logs)
				}
				if strings.Contains(logs, secretOutputTail) {
					t.Errorf("stderr holds the key:\n%s", logs)
				}
			})
		}
	}
}

// TestEnvironment_ReportedSettingHoldingACredential_NeverPrintsTheToken covers
// the settings a start only reports on rather than refusing: the server serves,
// and the line about the setting leaves the value out, whether another setting
// ran into it or a token was pasted for it. That token is routable, the format
// GitLab issues today, whose dots an address and a file name hold too.
func TestEnvironment_ReportedSettingHoldingACredential_NeverPrintsTheToken(t *testing.T) {
	const (
		joined = ";GITLAB_TOKEN=" + secretOutputToken
		pasted = secretOutputToken + "FA.01.0z1abcdef"
		named  = "could not be read"
	)
	gitlab := startFakeGitLab(t)

	for _, tt := range []struct {
		name, setting, value, says string
		args                       []string
	}{
		{name: "the exclusion list", setting: "GITLAB_MCP_EXCLUDE_TOOLS", value: "gitlab_absent" + joined, says: "exclude-tools entries matched no"},
		{name: "the exclusion list, pasted", setting: "GITLAB_MCP_EXCLUDE_TOOLS", value: pasted, says: "exclude-tools entries matched no"},
		{name: "the collector's address", setting: "OTEL_EXPORTER_OTLP_ENDPOINT", value: "http://127.0.0.1:1" + joined, says: "OTEL_EXPORTER_OTLP_ENDPOINT holds a token or another setting"},
		{name: "the collector's address, pasted", setting: "OTEL_EXPORTER_OTLP_ENDPOINT", value: pasted, says: "OTEL_EXPORTER_OTLP_ENDPOINT holds a token or another setting"},
		{name: "the collector's certificate", setting: "OTEL_EXPORTER_OTLP_CERTIFICATE", value: "/ca.pem" + joined, says: "the file OTEL_EXPORTER_OTLP_CERTIFICATE names could not be read"},
		{name: "the collector's certificate, pasted", setting: "OTEL_EXPORTER_OTLP_CERTIFICATE", value: pasted, says: "the file OTEL_EXPORTER_OTLP_CERTIFICATE names could not be read"},
		{name: "the dotenv file", setting: "GITLAB_MCP_ENV_FILE", value: "/x/n.env" + joined, says: named},
		{name: "the dotenv file, pasted", setting: "GITLAB_MCP_ENV_FILE", value: pasted, says: named},
		{name: "the dotenv file's flag", args: []string{"--env-file=/x/n.env GITLAB_TOKEN=" + secretOutputToken}, says: named},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := baseEnv(gitlab.URL)
			env["GITLAB_MCP_TELEMETRY"] = "true"
			env["OTEL_EXPORTER_OTLP_ENDPOINT"] = "http://127.0.0.1:1"
			if tt.setting != "" {
				env[tt.setting] = tt.value
			}
			s := startSessionWithArgs(t, env, tt.args...)
			if got := s.call(t, currentUserCall(1)); !served(got) {
				t.Fatalf("the call was not served: %v", got)
			}
			logs := s.waitForStderr(t, tt.says, 5*time.Second)
			if !strings.Contains(logs, "value not shown") {
				t.Errorf("stderr does not say the value is left out:\n%s", logs)
			}
			if strings.Contains(logs, secretOutputTail) {
				t.Errorf("stderr holds the token:\n%s", logs)
			}
		})
	}
}

// TestTelemetry_CredentialInAnyVariable_IsNeverPrinted gives the variables the
// OpenTelemetry SDK reads for itself what a credential looks like when it is
// pasted in the wrong one, with a collector that does not answer, and asserts
// nothing the process writes holds its end. The SDK's own messages quote what
// they refuse, some of them while its packages are initialized and some as an
// export fails, so only the process can answer. What no package of the SDK
// reads together is given apart.
//
// cmd/server's own sweep covers the settings that are this server's.
func TestTelemetry_CredentialInAnyVariable_IsNeverPrinted(t *testing.T) {
	t.Parallel()
	gitlab := startFakeGitLab(t)
	dead := strings.TrimPrefix(netfixture.DeadEndpoint(t), "http://")
	const key = "MIGHAgEAMBMGByqGSM49AgEG/AQQg" + secretOutputTail

	shapes := []struct{ name, value string }{
		{"a token", secretOutputToken},
		{"a key on its lines", "-----BEGIN PRIVATE KEY-----\n" + key + "\n-----END PRIVATE KEY-----\n"},
		{"a key on one line", `-----BEGIN PRIVATE KEY-----\n` + key + `\n-----END PRIVATE KEY-----\n`},
		{"a key without its header", key},
		{"a login", "http://user:" + secretOutputTail + "@" + dead},
		{"a login whose key holds a slash", "http://user:1234/" + secretOutputTail + "@" + dead},
		{"a login without a scheme", "user:" + secretOutputTail + "@" + dead},
		{"a key in the path", "http://" + dead + "/" + secretOutputTail + "/v1"},
		{"a key in the query", "http://" + dead + "/?key=" + secretOutputTail},
		{"a header", "Bearer " + secretOutputTail},
		{"another setting run into the host", "http://127.0.0.1,API_KEY=" + secretOutputTail},
		{"another setting run into the path", "http://" + dead + "/v1;API_KEY=" + secretOutputTail},
	}
	ways := []struct {
		name      string
		variables []string
		beside    map[string]string
	}{
		{name: "what changes no collector", variables: []string{
			"OTEL_ATTRIBUTE_COUNT_LIMIT", "OTEL_ATTRIBUTE_VALUE_LENGTH_LIMIT", "OTEL_BSP_EXPORT_TIMEOUT",
			"OTEL_BSP_MAX_EXPORT_BATCH_SIZE", "OTEL_BSP_MAX_QUEUE_SIZE", "OTEL_BSP_SCHEDULE_DELAY",
			"OTEL_EVENT_ATTRIBUTE_COUNT_LIMIT", "OTEL_EXPORTER_OTLP_COMPRESSION", "OTEL_EXPORTER_OTLP_HEADERS",
			"OTEL_EXPORTER_OTLP_INSECURE", "OTEL_EXPORTER_OTLP_METRICS_DEFAULT_HISTOGRAM_AGGREGATION",
			"OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE", "OTEL_EXPORTER_OTLP_TIMEOUT",
			"OTEL_LINK_ATTRIBUTE_COUNT_LIMIT", "OTEL_METRIC_EXPORT_INTERVAL", "OTEL_RESOURCE_ATTRIBUTES",
			"OTEL_SDK_DISABLED", "OTEL_SERVICE_NAME", "OTEL_SPAN_ATTRIBUTE_COUNT_LIMIT",
			"OTEL_SPAN_ATTRIBUTE_VALUE_LENGTH_LIMIT", "OTEL_SPAN_EVENT_COUNT_LIMIT", "OTEL_SPAN_LINK_COUNT_LIMIT",
			"OTEL_TRACES_SAMPLER", "OTEL_TRACES_SAMPLER_ARG",
		}},
		{name: "the exporters", variables: []string{"OTEL_TRACES_EXPORTER", "OTEL_METRICS_EXPORTER", "OTEL_LOGS_EXPORTER"}},
		{name: "the protocol", variables: []string{"OTEL_EXPORTER_OTLP_PROTOCOL"}},
		{name: "the collector over HTTP", variables: []string{"OTEL_EXPORTER_OTLP_ENDPOINT"}},
		{
			name: "the collector over gRPC", variables: []string{"OTEL_EXPORTER_OTLP_ENDPOINT"},
			beside: map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "grpc", "OTEL_EXPORTER_OTLP_INSECURE": "true"},
		},
		{name: "the authority's certificate", variables: []string{"OTEL_EXPORTER_OTLP_CERTIFICATE"}},
		{
			name: "the client's key", variables: []string{"OTEL_EXPORTER_OTLP_CLIENT_KEY"},
			beside: map[string]string{"OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE": "/nonexistent/client.pem"},
		},
		{
			name: "the client's certificate", variables: []string{"OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE"},
			beside: map[string]string{"OTEL_EXPORTER_OTLP_CLIENT_KEY": "/nonexistent/client.key"},
		},
	}

	for _, way := range ways {
		for _, shape := range shapes {
			t.Run(way.name+"/"+shape.name, func(t *testing.T) {
				t.Parallel()
				env := baseEnv(gitlab.URL)
				env["GITLAB_MCP_TELEMETRY"] = "true"
				env["OTEL_EXPORTER_OTLP_ENDPOINT"] = "http://" + dead
				env["OTEL_EXPORTER_OTLP_TIMEOUT"] = "200"
				maps.Copy(env, way.beside)
				for _, variable := range way.variables {
					env[variable] = shape.value
				}
				s := startSession(t, env)
				line, got := s.callRaw(t, currentUserCall(1))
				if !served(got) {
					t.Errorf("the call was not served: %v", got)
				}
				// The exit flushes, so every exporter has failed by then.
				if _, exited := s.closeStdinAndWait(t, secretOutputExit); !exited {
					t.Error("the server did not exit")
				}
				logs := s.stderrText()
				if !strings.Contains(logs, "telemetry") {
					t.Errorf("stderr says nothing of telemetry:\n%s", logs)
				}
				if strings.Contains(line+logs, secretOutputTail) {
					t.Errorf("the credential was printed:\n%s\n%s", line, logs)
				}
			})
		}
	}
}

// TestRuntimeVariables_HoldingACredential_AreNeverPrinted covers the variables
// the Go libraries read and quote on their own: the host of a proxy, in the
// error of each request it could not be asked to carry, and the file of root
// certificates, when there is none at all. The instance is one the proxy is
// used for, and one whose certificate has to be judged.
func TestRuntimeVariables_HoldingACredential_AreNeverPrinted(t *testing.T) {
	t.Parallel()
	judged := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(judged.Close)
	const (
		proxied = "https://gitlab.example.test"
		key     = "MIGHAgEAMBMGByqGSM49AgEG"
	)

	for _, tt := range []struct {
		name, instance, variable, value string
	}{
		{name: "another setting after a proxy", instance: proxied, variable: "HTTPS_PROXY", value: "http://proxy.invalid;PROXY_PASSWORD=" + secretOutputTail},
		{name: "a token after a proxy in lower case", instance: proxied, variable: "https_proxy", value: "http://proxy.invalid,GITLAB_TOKEN=" + secretOutputToken},
		{name: "a login for a proxy whose key holds a slash", instance: proxied, variable: "HTTPS_PROXY", value: "http://" + secretOutputTail + "/x@proxy.invalid"},
		{
			name: "a key for the root certificates", instance: judged.URL, variable: "SSL_CERT_FILE",
			value: "-----BEGIN PRIVATE KEY-----" + strings.Repeat(key, 12) + secretOutputTail + "-----END PRIVATE KEY-----",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := baseEnv(tt.instance)
			env["SSL_CERT_DIR"] = "/nonexistent"
			env[tt.variable] = tt.value
			// Windows holds one variable under both cases, and the server
			// names it by the first spelling it looks up, the upper one.
			named := tt.variable
			if runtime.GOOS == "windows" {
				named = strings.ToUpper(named)
			}
			s := startSession(t, env)
			line, _ := s.callRaw(t, currentUserCall(1))
			logs := s.waitForStderr(t, "variable="+named, 5*time.Second)
			if !strings.Contains(logs, "value not shown") {
				t.Errorf("stderr does not say the value is left out:\n%s", logs)
			}
			if strings.Contains(line+logs, secretOutputTail) {
				t.Errorf("the credential was printed:\n%s\n%s", line, logs)
			}
		})
	}
}

// TestEnvFile_HoldingOtherProgramsSettings_IsLoaded starts the binary with a
// home file it shares with other programs, whose variables carry GitLab's
// prefix and hold what a swallowed setting looks like: a key, a fragment of
// configuration and a sentence naming the token. Refusing the file for one of
// them would leave a working deployment without a server.
func TestEnvFile_HoldingOtherProgramsSettings_IsLoaded(t *testing.T) {
	gitlab := startFakeGitLab(t)

	for _, tt := range []struct{ name, line string }{
		{name: "a key", line: "GITLAB_DEPLOY_KEY=\"-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXk\nQUFBQUJCQkI=\n-----END OPENSSH PRIVATE KEY-----\""},
		{name: "a fragment of configuration", line: "GITLAB_OMNIBUS_CONFIG=\"external_url 'https://x'\nregistry_enabled = true\""},
		{name: "a sentence", line: `GITLAB_NOTE="rotate GITLAB_TOKEN monthly"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			body := "GITLAB_URL=" + gitlab.URL + "\nGITLAB_TOKEN=" + secretOutputToken + "\n" + tt.line + "\n"
			if err := os.WriteFile(filepath.Join(home, envFileHomeName), []byte(body), 0o600); err != nil {
				t.Fatalf("writing the home file: %v", err)
			}
			s := startSession(t, map[string]string{"HOME": home})
			if got := s.call(t, currentUserCall(1)); !served(got) {
				t.Errorf("the call was not served: %v\nstderr: %s", got, s.stderrText())
			}
		})
	}
}

// TestGitLabURL_CarryingACredential_IsNeverPrinted gives GITLAB_URL a login
// for a proxy in front of the instance, which the server sends and must not
// print: stderr, a tool's error and the --check report all name the instance
// without it, and a URL that does not parse is refused without being quoted.
func TestGitLabURL_CarryingACredential_IsNeverPrinted(t *testing.T) {
	gitlab := startFakeGitLab(t)
	host := strings.TrimPrefix(gitlab.URL, "http://")

	t.Run("a start that serves", func(t *testing.T) {
		s := startSession(t, baseEnv("http://proxy:"+secretOutputToken+"@"+host))
		if got := s.call(t, currentUserCall(1)); !served(got) {
			t.Fatalf("the call was not served: %v", got)
		}
		logs := s.waitForStderr(t, "gitlab connection verified", 5*time.Second)
		if strings.Contains(logs, secretOutputTail) {
			t.Errorf("stderr holds the credential of GITLAB_URL:\n%s", logs)
		}
	})

	t.Run("an instance that does not answer", func(t *testing.T) {
		// A login that is a user name alone, the half net/http does not mask
		// in its errors.
		dead := strings.TrimPrefix(netfixture.DeadEndpoint(t), "http://")
		s := startSession(t, baseEnv("http://"+secretOutputToken+"@"+dead))
		raw, _ := s.callRaw(t, currentUserCall(1))
		if strings.Contains(raw, secretOutputTail) {
			t.Errorf("the tool error holds the credential of GITLAB_URL:\n%s", raw)
		}
		if logs := s.stderrText(); strings.Contains(logs, secretOutputTail) {
			t.Errorf("stderr holds the credential of GITLAB_URL:\n%s", logs)
		}
	})

	t.Run("the check", func(t *testing.T) {
		run := runCheck(t, baseEnv("http://proxy:"+secretOutputToken+"@"+host))
		if run.code != 0 {
			t.Errorf("--check exited %d, want 0\nstderr: %s", run.code, run.stderr)
		}
		if strings.Contains(run.stdout+run.stderr, secretOutputTail) {
			t.Errorf("--check printed the credential of GITLAB_URL:\n%s%s", run.stdout, run.stderr)
		}
	})

	t.Run("a URL that does not parse", func(t *testing.T) {
		s := startSession(t, baseEnv("http://proxy:"+secretOutputToken+"@host:not a port"))
		if code, exited := s.waitExit(t, secretOutputExit); !exited || code == 0 {
			t.Errorf("exited = %v with status %d, want a refused start", exited, code)
		}
		logs := s.stderrText()
		if !strings.Contains(logs, "GITLAB_URL is not a valid URL") {
			t.Errorf("stderr does not name the setting:\n%s", logs)
		}
		if strings.Contains(logs, secretOutputTail) {
			t.Errorf("stderr holds the credential of GITLAB_URL:\n%s", logs)
		}
	})
}
