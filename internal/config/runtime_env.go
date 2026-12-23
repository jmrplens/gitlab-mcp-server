// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// runtime_env.go judges the variables the Go libraries read for themselves and
// quote when what they name cannot be reached.
//
// net/http names the host of a proxy in the error of every request it could
// not send, which is a log line, a tool's result and, in HTTP mode, an answer
// to whoever asked. crypto/x509 names the path in SSL_CERT_FILE when it could
// not open it and found no root certificate anywhere else. Both read their
// variables once, at the first request, and neither gives its error apart from
// the value, so a value that holds more than it should is replaced before
// anything reads it.

package config

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// proxyVariables are the ones net/http, and the gRPC exporters through it,
// take a proxy from, in the two cases each is read in.
var proxyVariables = []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"}

// The variables crypto/x509 takes root certificates from: one file, and a list
// of directories.
const (
	rootFileVariable = "SSL_CERT_FILE"
	rootDirsVariable = "SSL_CERT_DIR"
)

// replaceQuotedVariables puts, in place of a proxy or a certificate path that
// holds a credential or another setting, one meant to reach nothing and whose
// name says which variable to look at. What a request does is unchanged: no
// host is spelled as the proxy that is replaced, so the request still fails
// rather than leaving the deployment's proxy aside, and no file could be
// opened at the path, so it is still passed over.
//
// The trailing NOSONAR suppresses go:S5332, the cleartext protocol heuristic.
// Nothing here opens a connection, and RFC 6761 reserves .invalid, so the DNS
// has no answer for the name and nothing travels to the address. A hosts file,
// or a resolver of the deployment's own, can still map the name, and a request
// then goes over HTTP to the machine somebody chose there: the address holds
// nothing of the value it replaces, only the variable's name.
func replaceQuotedVariables() {
	for _, name := range proxyVariables {
		if proxyHoldsMore(os.Getenv(name)) {
			replaceVariable(name, "http://"+strings.ToLower(strings.ReplaceAll(name, "_", "-"))+"-is-not-one-url.invalid") // NOSONAR
		}
	}
	if pathIsQuotedSecret(os.Getenv(rootFileVariable)) {
		replaceVariable(rootFileVariable, "/"+rootFileVariable+"-is-not-a-path")
	}
	directories := filepath.SplitList(os.Getenv(rootDirsVariable))
	if !slices.ContainsFunc(directories, pathIsQuotedSecret) {
		return
	}
	for i, directory := range directories {
		if pathIsQuotedSecret(directory) {
			directories[i] = "/" + rootDirsVariable + "-is-not-a-path"
		}
	}
	replaceVariable(rootDirsVariable, strings.Join(directories, string(filepath.ListSeparator)))
}

// replaceVariable sets name to value, and says so by the name alone.
func replaceVariable(name, value string) {
	slog.Warn("a variable the Go runtime reads holds more than the address or the path it is for, and is not used",
		"variable", name, "value", NotShown)
	_ = os.Setenv(name, value)
}

// proxyHoldsMore reports whether a proxy's address, read as net/http reads it,
// has a host that is none, holds a token, or stands before an at sign: the
// beginning of a login whose key holds a slash. The login itself is not judged,
// since net/http does not print it, and a value net/http cannot read either
// way is one it leaves out without a word.
func proxyHoldsMore(value string) bool {
	proxy, err := url.Parse(value)
	if err != nil || proxy.Scheme == "" || proxy.Host == "" {
		// net/http reads a proxy with no scheme as an http one, so its reading
		// is only reproduced with that scheme; nothing is asked here. The
		// trailing NOSONAR suppresses go:S5332, as above.
		if proxy, err = url.Parse("http://" + value); err != nil { // NOSONAR
			return false
		}
	}
	return !IsURLHost(proxy.Host) || hostHoldsCredential(proxy.Host) || hasMisplacedLogin(proxy)
}

// pathIsQuotedSecret reports whether crypto/x509 would quote what stands where
// a path does and it is no path: a key pasted on the spot, which the system
// finds too long for a name, or what holds a token or another setting. It says
// nothing of one that is not there.
func pathIsQuotedSecret(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path) //#nosec G703 -- the file the operator named, asked whether it is there
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return errors.Is(err, syscall.ENAMETOOLONG) || HoldsCredential(path)
}
