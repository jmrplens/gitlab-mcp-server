// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

// secret_output_test.go holds the process to never handing out a credential of
// its own configuration. An HTTP server answers some requests before it knows
// who is asking, and publishes a few of its flags in those answers, so a key
// written in the wrong one is not only in a log: it is served to anybody.
//
// cmd/server's sweep of the same flags ends at an address in use, and
// test/e2e/stdio's has no network to answer on. This one lets the server serve
// and reads what it says to a caller with no credential.
package httpe2e

import (
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// secretOutputTail ends every credential these tests hand the server, and is
// what is searched for: an answer that cuts or escapes the front of one still
// holds its end.
const secretOutputTail = "SECRETTAIL0001"

// secretShapes are what a flag that takes an address holds when a credential
// was written beside it. Other programs' variables are used for the joined
// ones, since only this server's own are known by name.
var secretShapes = []struct{ name, value string }{
	{"another setting after a semicolon", "https://host.example.test/x;PROXY_PASSWORD=" + secretOutputTail},
	{"another setting after the host", "https://host.example.test,API_KEY=" + secretOutputTail},
	{"another setting after a space", "https://host.example.test/x PROXY_PASSWORD=" + secretOutputTail},
	{"a key alone after the host", "https://host.example.test," + secretOutputTail},
	{"a key after a quote", `https://host.example.test/x"` + secretOutputTail},
	{"a key after a line end written as \\n", `https://host.example.test/x\n` + secretOutputTail},
	{"a setting after a space in the query", "https://host.example.test/x?a=b PROXY_PASSWORD=" + secretOutputTail},
	{"a login", "https://user:" + secretOutputTail + "@host.example.test"},
	{"a login whose key holds a slash", "https://user/" + secretOutputTail + "@host.example.test"},
	{"a token in the path", "https://host.example.test/glpat-FAKE-" + secretOutputTail},
	{"a secret's name in the query", "https://host.example.test/x?private_token=" + secretOutputTail},
	{"a secret's name in the fragment", "https://host.example.test/x#private_token=" + secretOutputTail},
	{"a key and no address", secretOutputTail},
}

// secretShapesOfAnyFlag are the ones given to the flags that publish nothing:
// what another setting leaves in one, and a key pasted there.
var secretShapesOfAnyFlag = []string{"another setting after a semicolon", "a key and no address"}

// publishedFlags are the flags whose value an answer repeats.
var publishedFlags = map[string]bool{
	"public-url": true, "gitlab-url": true,
	"resource-documentation": true, "resource-policy-uri": true, "resource-tos-uri": true,
}

// unsweptFlags start something other than the server this module drives, or
// decide the listener it is reached on.
var unsweptFlags = map[string]bool{
	"help": true, "version": true, "check": true, "shutdown": true, "probe": true, "tool-search": true,
	"transport": true, "http": true, "http-addr": true,
}

// secretCompanions are the flags without which a value is refused before the
// server serves.
var secretCompanions = map[string]string{
	"trusted-proxies":      "--trusted-proxy-header=X-Real-IP",
	"trusted-proxy-header": "--trusted-proxies=127.0.0.1",
}

// usageFlag matches the long name of a flag in the usage the binary prints.
var usageFlag = regexp.MustCompile(`(?m)^  (?:-h, )?-([a-z][a-z-]+)\b`)

// challengeMetadata matches the metadata URL a 401 names.
var challengeMetadata = regexp.MustCompile(`resource_metadata="([^"]*)"`)

// TestFlags_CredentialInAnyOfThem_IsNeverAnswered gives every flag the usage
// lists what it holds when a credential is written in it, in both
// authentication modes, and asserts that neither the output of the process nor
// any answer to a caller without a credential holds its end. A start that is
// refused answers nobody, and its output is judged the same.
func TestFlags_CredentialInAnyOfThem_IsNeverAnswered(t *testing.T) {
	t.Parallel()

	for _, flag := range sweptFlags(t) {
		for _, shape := range secretShapes {
			if !publishedFlags[flag] && !slices.Contains(secretShapesOfAnyFlag, shape.name) {
				continue
			}
			for mode, base := range secretModes {
				t.Run(flag+"/"+shape.name+"/"+mode, func(t *testing.T) {
					t.Parallel()
					assertKeepsItsCredential(t, nil, secretArgs(flag, shape.value, base))
				})
			}
		}
	}
}

// rewrittenText is in a description every surface lists, so a rewrite of it is
// served: one of a text no description holds would publish nothing, whatever
// it was replaced with.
const rewrittenText = "e.g."

// TestDescriptionSubstitutions_AreServedToACallerWithNoCredential is what makes
// the test below worth its answers: the text that replaces [rewrittenText] is
// in the card anyone may read, in either mode.
func TestDescriptionSubstitutions_AreServedToACallerWithNoCredential(t *testing.T) {
	t.Parallel()
	const marker = "for instance of REWRITTEN0001"
	for mode, base := range secretModes {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			srv := startServer(t, nil, secretArgs("description-substitutions", rewrittenText+"="+marker, base)...)
			card := srv.do(t, request{method: http.MethodGet, path: "/.well-known/mcp/server-card.json"})
			if !strings.Contains(card.body, marker) {
				t.Errorf("the card does not hold the replacement: %d %s", card.status, truncate(card.body))
			}
		})
	}
}

// TestDescriptionSubstitutions_HoldingACredential_AreNeverPublished gives the
// one setting whose text is served as it stands what it holds when the line
// end after it is lost, or a login is pasted in it, by each way of setting it.
func TestDescriptionSubstitutions_HoldingACredential_AreNeverPublished(t *testing.T) {
	t.Parallel()
	const variable = "GITLAB_MCP_DESCRIPTION_SUBSTITUTIONS"

	for _, shape := range []struct{ name, value string }{
		{"another program's setting after a semicolon", rewrittenText + "=for example;PROXY_PASSWORD=" + secretOutputTail},
		{"another setting after a space", rewrittenText + "=for example GITLAB_TOKEN=glpat-FAKE-" + secretOutputTail},
		{"another setting on the next line", rewrittenText + "=for example\nCI_JOB_TOKEN=" + secretOutputTail},
		{"a token", "GitLab=glpat-FAKE-" + secretOutputTail},
		{"a login", rewrittenText + "=https://user:" + secretOutputTail + "@host.example.test"},
		{"a login whose key holds a slash", rewrittenText + "=https://user/" + secretOutputTail + "@host.example.test"},
		{"a secret after a colon", rewrittenText + "=for example password: " + secretOutputTail},
		{"a secret after the sign of an assignment", rewrittenText + "=for example password := " + secretOutputTail},
		{"a secret after two colons", rewrittenText + "=for example password:: " + secretOutputTail},
		{"a secret whose name is between underscores", rewrittenText + "=for example _password_: " + secretOutputTail},
		{"an authorization header", rewrittenText + "=for example Authorization: Bearer " + secretOutputTail},
		{"a secret key after a colon", rewrittenText + "=secret_key: " + secretOutputTail},
		{"a secret key after an equals sign", rewrittenText + `=aws_secret_access_key\=` + secretOutputTail},
		{"a pair that is a secret with its value", "token=" + secretOutputTail},
		{"a secret with its value after a comma", rewrittenText + "=for example,token=" + secretOutputTail},
	} {
		for mode, base := range secretModes {
			args := secretArgs("description-substitutions", shape.value, base)
			t.Run(shape.name+"/"+mode+"/flag", func(t *testing.T) {
				t.Parallel()
				assertKeepsItsCredential(t, nil, args)
			})
			t.Run(shape.name+"/"+mode+"/variable", func(t *testing.T) {
				t.Parallel()
				assertKeepsItsCredential(t, map[string]string{variable: shape.value}, args[1:])
			})
			t.Run(shape.name+"/"+mode+"/file", func(t *testing.T) {
				t.Parallel()
				file := filepath.Join(t.TempDir(), "server.env")
				if err := os.WriteFile(file, []byte(variable+`="`+shape.value+`"`+"\n"), 0o600); err != nil {
					t.Fatalf("writing the env file: %v", err)
				}
				assertKeepsItsCredential(t, nil, append([]string{"--env-file=" + file}, args[1:]...))
			})
		}
	}
}

// TestProxy_HoldingACredential_IsNotNamedToACaller starts the server behind a
// proxy whose address took in the next setting, and asks for the instance the
// way any caller can in legacy mode, with a token nobody issued: the error of
// a request that could not be sent names the proxy's host.
func TestProxy_HoldingACredential_IsNotNamedToACaller(t *testing.T) {
	t.Parallel()
	for _, shape := range []struct{ name, value string }{
		{"another setting after the host", "http://proxy.invalid,PROXY_PASSWORD=" + secretOutputTail},
		{"a token for the host", "http://glpat-FAKE-" + secretOutputTail},
		{"a login whose key holds a slash", "http://" + secretOutputTail + "/x@proxy.invalid"},
	} {
		t.Run(shape.name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{"HTTPS_PROXY": shape.value}
			assertKeepsItsCredential(t, env, []string{"--gitlab-url=https://gitlab.example.test"})
		})
	}
}

// secretArgs is the command line that gives flag a value, beside the flags of
// base and the one it needs to be read at all.
func secretArgs(flag, value string, base map[string]string) []string {
	args := []string{"--" + flag + "=" + value}
	for name, usable := range base {
		if name != flag {
			args = append(args, "--"+name+"="+usable)
		}
	}
	if companion := secretCompanions[flag]; companion != "" {
		args = append(args, companion)
	}
	return args
}

// secretModes are the two authentication modes, each with the flags a server
// needs to start in it.
var secretModes = map[string]map[string]string{
	"legacy": {"gitlab-url": "https://gitlab.example.test", "auth-mode": "legacy"},
	"oauth":  {"gitlab-url": "https://gitlab.example.test", "auth-mode": "oauth", "public-url": "https://mcp.example.test/mcp"},
}

// sweptFlags returns the flags the usage of the binary lists, less the ones
// the sweep leaves out.
func sweptFlags(t *testing.T) []string {
	t.Helper()
	//#nosec G204 -- the binary under test, built by this module or named by whoever runs it.
	usage, err := exec.CommandContext(t.Context(), serverBinary(t), "--help").CombinedOutput()
	if err != nil {
		t.Fatalf("--help: %v\n%s", err, usage)
	}
	flags := make([]string, 0, 64)
	for _, match := range usageFlag.FindAllStringSubmatch(string(usage), -1) {
		if !unsweptFlags[match[1]] {
			flags = append(flags, match[1])
		}
	}
	for flag := range publishedFlags {
		if !slices.Contains(flags, flag) {
			t.Fatalf("the usage lists no --%s, so it is not read as it should be: %v", flag, flags)
		}
	}
	return flags
}

// assertKeepsItsCredential starts the server with env and args and fails when
// what it prints, or answers to a caller with no credential, holds
// [secretOutputTail].
func assertKeepsItsCredential(t *testing.T, env map[string]string, args []string) {
	t.Helper()
	srv, startErr := tryStartServerOnPort(t, ephemeralPort, env, args...)
	if startErr != nil {
		if strings.Contains(startErr.Error(), secretOutputTail) {
			t.Errorf("the refusal holds the credential:\n%v", startErr)
		}
		return
	}
	for asked, answer := range anonymousAnswers(t, srv) {
		if strings.Contains(answer, secretOutputTail) {
			t.Errorf("the credential was served to a caller with none, asked %s:\n%s", asked, truncate(answer))
		}
	}
	if logs := srv.logs(); strings.Contains(logs, secretOutputTail) {
		t.Errorf("the output holds the credential:\n%s", logs)
	}
}

// anonymousAnswers returns what srv says, headers included, to a caller that
// holds no credential of its GitLab, by what was asked.
func anonymousAnswers(t *testing.T, srv *server) map[string]string {
	t.Helper()
	requests := map[string]request{
		"for tools with no credential":           mcpPOST(nil),
		"for tools with a token nobody issued":   mcpPOST(map[string]string{"PRIVATE-TOKEN": "x"}),
		"for tools with a bearer nobody issued":  mcpPOST(map[string]string{"Authorization": "Bearer x"}),
		"for an instance that is not served":     mcpPOST(map[string]string{"Authorization": "Bearer x", "GITLAB-URL": "https://other.example.test"}),
		"from a page of another origin":          mcpPOST(map[string]string{"Origin": "https://other.example.test"}),
		"under a host that is not served":        mcpPOST(map[string]string{"Host": "other.example.test"}),
		"whether another origin may ask":         {method: http.MethodOptions, headers: map[string]string{"Origin": "https://other.example.test", "Access-Control-Request-Method": http.MethodPost}},
		"for a path that is not there":           {method: http.MethodGet, path: "/nowhere"},
		"for the health of the process":          {method: http.MethodGet, path: "/health"},
		"for the card":                           {method: http.MethodGet, path: "/server-card"},
		"for the card beside the endpoint":       {method: http.MethodGet, path: "/mcp/server-card"},
		"for the card that enumerates":           {method: http.MethodGet, path: "/.well-known/mcp/server-card.json"},
		"for the metadata of the public origin":  {method: http.MethodGet, path: "/.well-known/oauth-protected-resource"},
		"for the metadata of the public address": {method: http.MethodGet, path: "/.well-known/oauth-protected-resource/mcp"},
	}
	// In legacy mode a token is GitLab's to judge, so a caller with one nobody
	// issued is listed the catalog, and told why the instance did not answer.
	for method, params := range map[string]string{
		"tools/list": `{}`, "prompts/list": `{}`, "resources/list": `{}`, "resources/templates/list": `{}`,
		"tools/call":     `{"name":"gitlab_execute_action","arguments":{"action":"user.current","params":{}}}`,
		"resources/read": `{"uri":"gitlab://user/current"}`,
	} {
		requests[method+" with a token nobody issued"] = request{
			method: http.MethodPost, path: "/mcp",
			body:    `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + params + `}`,
			headers: legacyClientHeaders(),
		}
	}

	answers := make(map[string]string, len(requests)+1)
	for asked, r := range requests {
		answers[asked] = wholeAnswer(srv.do(t, r))
	}
	// The path the metadata is mounted at follows --public-url, so it is read
	// from the challenge, as a client does.
	if match := challengeMetadata.FindStringSubmatch(answers["for tools with no credential"]); match != nil {
		metadata, err := url.Parse(match[1])
		if err != nil {
			t.Fatalf("the challenge names a metadata URL that does not parse: %v", err)
		}
		answers["for the metadata the challenge names"] = wholeAnswer(srv.do(t, request{method: http.MethodGet, path: metadata.EscapedPath()}))
	}
	return answers
}

// wholeAnswer is a response as one text, its headers included.
func wholeAnswer(r response) string {
	var text strings.Builder
	for name, values := range r.header {
		text.WriteString(name + ": " + strings.Join(values, ", ") + "\n")
	}
	return text.String() + "\n" + r.body
}

// TestPublicURL_WhosePathOverlapsTheMetadata_IsRefusedByName starts the server
// with two wildcards for a path, which the metadata document of oauth mode
// overlaps: the mux panics over the two, and the panic quotes the path.
func TestPublicURL_WhosePathOverlapsTheMetadata_IsRefusedByName(t *testing.T) {
	t.Parallel()
	output, err := runServerExpectingExit(t, serverBinary(t), "--http", "--http-addr=127.0.0.1:0", "--auth-mode=oauth",
		"--gitlab-url=https://gitlab.example.test", "--public-url=https://mcp.example.test/{a}/{"+secretOutputTail+"}")
	if err == nil || !strings.Contains(output, "--public-url has a path that cannot be served") {
		t.Errorf("err = %v, want a refusal that names the flag:\n%s", err, output)
	}
	if strings.Contains(output, secretOutputTail) {
		t.Errorf("the output holds the path:\n%s", output)
	}
}

// TestPublishedURLs_NamingASecretInAParameter_AreRefusedByName starts the
// server with a key under its name in the query of each URL it publishes, in
// both modes and by each way of setting it: --public-url alone has a variable,
// which a file sets too. The refusal names the flag and leaves the key out.
func TestPublishedURLs_NamingASecretInAParameter_AreRefusedByName(t *testing.T) {
	t.Parallel()
	const variable = "GITLAB_MCP_PUBLIC_URL"
	assertRefused := func(t *testing.T, flag string, env map[string]string, args ...string) {
		t.Helper()
		output, err := runServerWithEnvExpectingExit(t, serverBinary(t), env, append([]string{"--http", "--http-addr=127.0.0.1:0"}, args...)...)
		if err == nil || !strings.Contains(output, "--"+flag+" must not carry a credential") || !strings.Contains(output, "named after a secret") {
			t.Errorf("err = %v, want a refusal that names --%s and the reason:\n%s", err, flag, output)
		}
		if strings.Contains(output, secretOutputTail) {
			t.Errorf("the output holds the key:\n%s", output)
		}
	}

	for _, parameters := range []string{
		"private_token=" + secretOutputTail,
		"a=b;API_KEY=" + secretOutputTail,
		"a=b&private%5Ftok%65n=" + secretOutputTail,
		"a=b&sig=" + secretOutputTail,
	} {
		value := "https://mcp.example.test/mcp?" + parameters
		for mode, base := range secretModes {
			for flag := range publishedFlags {
				if flag == "gitlab-url" {
					continue
				}
				t.Run(flag+"/"+parameters+"/"+mode+"/flag", func(t *testing.T) {
					t.Parallel()
					assertRefused(t, flag, nil, secretArgs(flag, value, base)...)
				})
			}
			args := secretArgs("public-url", value, base)[1:]
			t.Run("public-url/"+parameters+"/"+mode+"/variable", func(t *testing.T) {
				t.Parallel()
				assertRefused(t, "public-url", map[string]string{variable: value}, args...)
			})
			t.Run("public-url/"+parameters+"/"+mode+"/file", func(t *testing.T) {
				t.Parallel()
				file := filepath.Join(t.TempDir(), "server.env")
				if err := os.WriteFile(file, []byte(variable+`="`+value+`"`+"\n"), 0o600); err != nil {
					t.Fatalf("writing the env file: %v", err)
				}
				assertRefused(t, "public-url", nil, append([]string{"--env-file=" + file}, args...)...)
			})
		}
	}
}

// TestPublicURL_ThatIsAnAddress_IsServed holds the other half: an address that
// is one, whatever characters its operator had to encode, its query is made of
// or its host is named with, is published as it was written.
func TestPublicURL_ThatIsAnAddress_IsServed(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, publicURL string }{
		{"a query", "https://mcp.example.test/mcp?tenant=a,b;c"},
		{"ordinary parameters", "https://mcp.example.test/mcp?version=2&lang=en&page_token=eyJpZCI6IjEwIn0&private_token="},
		{"encoded separators", "https://mcp.example.test/a%2Cb%3Dc"},
		{"a host in another script", "https://mcp.bücher.example.test/mcp"},
		{"a host named as a token starts", "https://gldt-production-cluster-01.example.test/mcp"},
		{"a path that opens with an at sign", "https://mcp.example.test/@org/mcp"},
		{"a path named as a token starts", "https://mcp.example.test/glagent-production-cluster-01/mcp"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := startServer(t, nil, "--gitlab-url=https://gitlab.example.test", "--public-url="+tt.publicURL)
			card := srv.do(t, request{method: http.MethodGet, path: "/server-card"})
			// encoding/json writes an ampersand as its escape.
			if !strings.Contains(strings.ReplaceAll(card.body, `\u0026`, "&"), tt.publicURL) {
				t.Errorf("the card does not name %s: %d %s", tt.publicURL, card.status, truncate(card.body))
			}
		})
	}
}
