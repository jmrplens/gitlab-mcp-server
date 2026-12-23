// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// runtime_env_test.go holds what is done with the variables the Go libraries
// read for themselves: one that holds more than it should is replaced, and one
// that works is left as it was written.

package config

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// runtimeEnvKey is the end of every credential of these tests, and what is
// searched for.
const runtimeEnvKey = "FAKEfake0001"

// TestProxyHoldsMore_JudgesWhatTheErrorNames verifies which proxies are taken
// for more than an address: net/http names the host of one, as it parses it,
// in the error of each request it could not send.
func TestProxyHoldsMore_JudgesWhatTheErrorNames(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, value string
		want        bool
	}{
		{"none", "", false},
		{"a proxy", "http://proxy.example.com:3128", false},
		{"a proxy without its scheme", "proxy.example.com:3128", false},
		{"a SOCKS proxy", "socks5://127.0.0.1:1080", false},
		{"a proxy with a slash", "http://proxy.example.com:3128/", false},
		{"a proxy with a login", "http://u:" + runtimeEnvKey + "@proxy.example.com", false},
		{"a proxy with a login without its scheme", "u:" + runtimeEnvKey + "@proxy.example.com:3128", false},
		{"a proxy named as a token starts", "http://gldt-production-cluster-01:3128", false},
		{"what is no address", "http://proxy.example.com: x", false},
		{"what is no address with a scheme either", "proxy.example.com:%zz", false},
		{"another setting after a semicolon", "http://proxy.example.com;PROXY_PASSWORD=" + runtimeEnvKey, true},
		{"another setting after a comma", "proxy.example.com,API_KEY=" + runtimeEnvKey, true},
		{"a token for the host", "http://glpat-FAKEfake" + runtimeEnvKey, true},
		{"a login whose key holds a slash", "http://" + runtimeEnvKey + "/x@proxy.example.com", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := proxyHoldsMore(tt.value); got != tt.want {
				t.Errorf("proxyHoldsMore(%q) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

// TestReplaceQuotedVariables_LeavesNoCredentialToBeNamed verifies that a
// variable whose value the Go runtime would quote is replaced by one that
// reaches nothing and names it, that the log line names it without its value,
// and that a variable that works is not touched.
func TestReplaceQuotedVariables_LeavesNoCredentialToBeNamed(t *testing.T) {
	roots := t.TempDir()
	file := filepath.Join(roots, "ca.pem")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// crypto/x509 reports the path of a file it cannot read, so one it reads,
	// or passes over because it is not there, is left as written.
	namedAsToken := filepath.Join(roots, "glpat-FAKEfake"+runtimeEnvKey)
	if err := os.WriteFile(namedAsToken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// One line of base64 is longer than any name a file may have.
	key := "-----BEGIN PRIVATE KEY-----" + strings.Repeat("A", 300) + runtimeEnvKey
	list := string(filepath.ListSeparator)
	// A path that goes on below a regular file is ENOTDIR on Unix, which
	// crypto/x509 reports with the path. Windows answers it as a path that is
	// not there (ERROR_PATH_NOT_FOUND), which crypto/x509 passes over without
	// a word, as it does every root file that is not there, so nothing quotes
	// it and it is left as written.
	underFile := filepath.Join(file, "glpat-FAKEfake"+runtimeEnvKey)
	underFileWant := "/SSL_CERT_FILE-is-not-a-path"
	if runtime.GOOS == "windows" {
		underFileWant = underFile
	}

	for _, tt := range []struct{ name, variable, value, want string }{
		{"a proxy", "HTTPS_PROXY", "http://proxy.example.com:3128", "http://proxy.example.com:3128"},
		{"a proxy with a setting after it", "HTTPS_PROXY", "http://proxy.example.com;API_KEY=" + runtimeEnvKey, "http://https-proxy-is-not-one-url.invalid"},
		{"the other proxy", "http_proxy", "http://proxy.example.com;API_KEY=" + runtimeEnvKey, "http://http-proxy-is-not-one-url.invalid"},
		{"a bundle", rootFileVariable, file, file},
		{"a bundle that is not there", rootFileVariable, "/nonexistent/ca.pem", "/nonexistent/ca.pem"},
		{"a key for the bundle", rootFileVariable, key, "/SSL_CERT_FILE-is-not-a-path"},
		{"a path under a file", rootFileVariable, underFile, underFileWant},
		{"a path under a file that holds no credential", rootFileVariable, filepath.Join(file, "ca.pem"), filepath.Join(file, "ca.pem")},
		{"a bundle whose name holds a credential", rootFileVariable, namedAsToken, namedAsToken},
		{"a bundle that is not there, whose name holds a credential", rootFileVariable, namedAsToken + ".old", namedAsToken + ".old"},
		{"directories", rootDirsVariable, roots + list + "/nonexistent", roots + list + "/nonexistent"},
		{"a key among the directories", rootDirsVariable, roots + list + key, roots + list + "/SSL_CERT_DIR-is-not-a-path"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, name := range append([]string{rootFileVariable, rootDirsVariable}, proxyVariables...) {
				t.Setenv(name, "")
			}
			t.Setenv(tt.variable, tt.value)
			previous := slog.Default()
			t.Cleanup(func() { slog.SetDefault(previous) })
			var logs bytes.Buffer
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))

			replaceQuotedVariables()

			if got := os.Getenv(tt.variable); got != tt.want {
				t.Errorf("%s = %q, want %q", tt.variable, got, tt.want)
			}
			// Windows has one variable for both spellings of a proxy's name,
			// and the replacement names it by the spelling it reaches first.
			logged := "variable=" + tt.variable
			if runtime.GOOS == "windows" {
				logged = "variable=" + strings.ToUpper(tt.variable)
			}
			if said := strings.Contains(logs.String(), logged); said != (tt.value != tt.want) {
				t.Errorf("the log names the variable: %v, want %v:\n%s", said, !said, logs.String())
			}
			if strings.Contains(logs.String(), runtimeEnvKey) {
				t.Errorf("the log holds the credential:\n%s", logs.String())
			}
		})
	}
}
