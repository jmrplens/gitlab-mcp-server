// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// probe_test.go covers --probe: how a peer's command line is read, where the
// probe connects for each listener a deployment can choose, and what exit code
// each outcome earns.
package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/process"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/netfixture"
)

// TestParseListenerFlags_ReadsEverySpelling covers the flag spellings the flag
// package accepts, interleaved with flags the probe does not care about, which
// must be skipped rather than refused: the command line belongs to a process
// that already parsed it.
func TestParseListenerFlags_ReadsEverySpelling(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		args []string
		want listenerFlags
	}{
		{name: "nothing", args: nil, want: listenerFlags{addr: ":8080"}},
		{name: "the image's command", args: []string{"--transport", "auto", "--http-addr", "0.0.0.0:8080"}, want: listenerFlags{addr: "0.0.0.0:8080", transport: "auto"}},
		{name: "equals spellings", args: []string{"--http-addr=:9090", "--tls-cert=/c.pem", "--transport=http"}, want: listenerFlags{addr: ":9090", tlsCert: "/c.pem", transport: "http"}},
		{name: "single dash", args: []string{"-http", "-http-addr", "/run/mcp.sock"}, want: listenerFlags{addr: "/run/mcp.sock", http: true, httpSet: true}},
		{name: "http=false", args: []string{"--http=false"}, want: listenerFlags{addr: ":8080", httpSet: true}},
		{name: "http=true", args: []string{"--http=true"}, want: listenerFlags{addr: ":8080", http: true, httpSet: true}},
		// A positional is a value, even when it spells a flag's name: the
		// peer's own parser read "http" here as what --tool-search searches
		// for, and reading it as --http would send the probe to a port a stdio
		// server never opened.
		{name: "positionals that spell a flag's name", args: []string{"--tool-search", "http", "probe"}, want: listenerFlags{addr: ":8080"}},
		{name: "a version query is not a server", args: []string{"--version"}, want: listenerFlags{addr: ":8080", utility: true}},
		{name: "help is not a server", args: []string{"-h"}, want: listenerFlags{addr: ":8080", utility: true}},
		{name: "long help is not a server", args: []string{"--help"}, want: listenerFlags{addr: ":8080", utility: true}},
		{name: "unknown flags and positionals between", args: []string{"--gitlab-url", "https://gitlab.example.com", "extra", "--read-only", "--http-addr=:1234", "--"}, want: listenerFlags{addr: ":1234"}},
		{name: "a value missing at the end", args: []string{"--http", "--http-addr"}, want: listenerFlags{addr: "", http: true, httpSet: true}},
		{name: "a bare -- ends the scan", args: []string{"--http-addr=:9090", "--", "--http", "--http-addr=:1234"}, want: listenerFlags{addr: ":9090"}},
		{name: "everything after -- is positional", args: []string{"--", "--http"}, want: listenerFlags{addr: ":8080"}},
		// A lone dash is a positional by convention (standard input), not a
		// flag with an empty name, so it takes no value and sets nothing.
		{name: "a lone dash is positional", args: []string{"-", "--http-addr=:7070"}, want: listenerFlags{addr: ":7070"}},
		{name: "a probe is not a server", args: []string{"--probe"}, want: listenerFlags{addr: ":8080", utility: true}},
		{name: "a shutdown is not a server", args: []string{"-shutdown"}, want: listenerFlags{addr: ":8080", utility: true}},
		{name: "a first-call check is not a server", args: []string{"--check"}, want: listenerFlags{addr: ":8080", utility: true}},
		// A one-shot switch written off is a server: the peer's flag package
		// read the value, so it went on to serve.
		{name: "a check switched off is a server", args: []string{"--http", "--check=false"}, want: listenerFlags{addr: ":8080", http: true, httpSet: true}},
		{name: "a probe switched off is a server", args: []string{"--http", "-probe=0"}, want: listenerFlags{addr: ":8080", http: true, httpSet: true}},
		{name: "a check switched on is not a server", args: []string{"--check=true"}, want: listenerFlags{addr: ":8080", utility: true}},
		{name: "a switched-off one beside an asked one", args: []string{"--version=false", "--shutdown"}, want: listenerFlags{addr: ":8080", utility: true}},
		// A switch written off after one asked for does not undo it: the
		// peer still ran the one asked for and exited.
		{name: "an asked one before a switched-off one", args: []string{"--check", "--probe=false"}, want: listenerFlags{addr: ":8080", utility: true}},
		// A value ParseBool cannot read is a command line the flag package
		// refused, so no server is running with it.
		{name: "an unreadable switch value is not a server", args: []string{"--http", "--check=maybe"}, want: listenerFlags{addr: ":8080", http: true, httpSet: true, utility: true}},
		{name: "http=0 is off as the flag package reads it", args: []string{"--http=0"}, want: listenerFlags{addr: ":8080", httpSet: true}},
		{name: "http=F is off as the flag package reads it", args: []string{"--http=F"}, want: listenerFlags{addr: ":8080", httpSet: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := parseListenerFlags(tc.args); got != tc.want {
				t.Errorf("parseListenerFlags(%q) = %+v, want %+v", tc.args, got, tc.want)
			}
		})
	}
}

// TestPeerServesHTTP_DecidesLikeResolveTransport pins the decision to the one
// the server itself makes, including what --transport auto rests on.
func TestPeerServesHTTP_DecidesLikeResolveTransport(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		flags      listenerFlags
		stdinNull  bool
		stdinErr   error
		wantHTTP   bool
		wantReason string
	}{
		{name: "no flag means stdio", flags: listenerFlags{}, wantHTTP: false, wantReason: "no transport flag"},
		{name: "--http", flags: listenerFlags{http: true, httpSet: true}, wantHTTP: true, wantReason: "--http"},
		{name: "--http=false", flags: listenerFlags{httpSet: true}, wantHTTP: false, wantReason: "--http=false"},
		{name: "--transport=http", flags: listenerFlags{transport: "http"}, wantHTTP: true, wantReason: "--transport=http"},
		{name: "--transport=stdio wins over --http", flags: listenerFlags{transport: "stdio", http: true, httpSet: true}, wantHTTP: false, wantReason: "--transport=stdio"},
		{name: "auto with stdin on the null device", flags: listenerFlags{transport: "auto"}, stdinNull: true, wantHTTP: true, wantReason: os.DevNull},
		{name: "auto with a pipe on stdin", flags: listenerFlags{transport: "auto"}, stdinNull: false, wantHTTP: false, wantReason: "is not " + os.DevNull},
		{name: "auto with an unreadable stdin assumes HTTP", flags: listenerFlags{transport: "auto"}, stdinErr: errors.New("no procfs"), wantHTTP: true, wantReason: "HTTP is assumed"},
		{name: "auto spelled loudly", flags: listenerFlags{transport: " AUTO "}, stdinNull: true, wantHTTP: true, wantReason: os.DevNull},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, why := peerServesHTTP(tc.flags, func() (bool, error) { return tc.stdinNull, tc.stdinErr })
			if got != tc.wantHTTP {
				t.Errorf("peerServesHTTP(%+v) = %v, want %v (%s)", tc.flags, got, tc.wantHTTP, why)
			}
			if !strings.Contains(why, tc.wantReason) {
				t.Errorf("reason %q does not mention %q", why, tc.wantReason)
			}
		})
	}
}

// asked spells out what a target asks, which its String leaves parts of out.
func asked(target probeTarget) string {
	separator := "://"
	if target.scheme == "unix" {
		separator = ":"
	}
	return target.scheme + separator + target.addr + target.path
}

// TestProbeTarget_String_NamesOnlyWhatNobodyPastes verifies what the probe's
// own output, which a container runtime keeps, says it asked: an address, and
// neither a host name, a path nor a socket's, any of which is text a token can
// stand in place of.
func TestProbeTarget_String_NamesOnlyWhatNobodyPastes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, target, want string }{
		{"an address", "127.0.0.1:9090", "http://127.0.0.1:9090/health"},
		{"a host name", "https://mcp.internal:8443", "https://" + config.NotShown + "/health"},
		{"a path", "http://127.0.0.1:9090/glpat-FAKE", "http://127.0.0.1:9090"},
		{"a socket", "unix:/run/mcp.sock", "(a socket path, not shown)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			target, err := parseProbeTarget(tc.target)
			if err != nil {
				t.Fatalf("parseProbeTarget(%q): %v", tc.target, err)
			}
			if got := target.String(); got != tc.want {
				t.Errorf("String() = %s, want %s", got, tc.want)
			}
		})
	}
}

// TestProbeTargetFor_FollowsTheListener covers the three listeners a
// deployment can choose and the loopback substitution for an unspecified host.
func TestProbeTargetFor_FollowsTheListener(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		addr    string
		tlsCert string
		want    string
	}{
		{name: "the default", addr: ":8080", want: "http://127.0.0.1:8080/health"},
		{name: "the image's command", addr: "0.0.0.0:8080", want: "http://127.0.0.1:8080/health"},
		{name: "IPv6 unspecified", addr: "[::]:9090", want: "http://127.0.0.1:9090/health"},
		{name: "another port on a named host", addr: "127.0.0.1:9090", want: "http://127.0.0.1:9090/health"},
		{name: "a loopback IPv6 host", addr: "[::1]:9090", want: "http://[::1]:9090/health"},
		{name: "TLS", addr: ":8443", tlsCert: "/etc/ssl/mcp.crt", want: "https://127.0.0.1:8443/health"},
		{name: "a unix socket", addr: "/run/gitlab-mcp/server.sock", want: "unix:/run/gitlab-mcp/server.sock/health"},
		{name: "a unix socket ignores TLS", addr: "/run/gitlab-mcp/server.sock", tlsCert: "/c.pem", want: "unix:/run/gitlab-mcp/server.sock/health"},
		{name: "an address without a port is passed through", addr: "localhost", want: "http://localhost/health"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := asked(probeTargetFor(tc.addr, tc.tlsCert)); got != tc.want {
				t.Errorf("probeTargetFor(%q, %q) = %s, want %s", tc.addr, tc.tlsCert, got, tc.want)
			}
		})
	}
}

// TestParseProbeTarget_AcceptsTheDocumentedForms covers the explicit target:
// URLs with and without a path, unix sockets in both spellings, host:port,
// and the refusals. A URL whose path ends in a slash names the directory the
// health endpoint is under (finding D4 of issue 529): the base URL written
// with its trailing slash asks /health rather than /, which a healthy server
// answers 404, and a prefix with one asks the health endpoint under it.
func TestParseProbeTarget_AcceptsTheDocumentedForms(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "http URL", in: "http://127.0.0.1:9090", want: "http://127.0.0.1:9090/health"},
		{name: "http URL with a trailing slash", in: "http://127.0.0.1:9090/", want: "http://127.0.0.1:9090/health"},
		{name: "http URL with doubled slashes", in: "http://127.0.0.1:9090//", want: "http://127.0.0.1:9090/health"},
		{name: "https URL with its own path", in: "https://mcp.internal:8443/gitlab/health", want: "https://mcp.internal:8443/gitlab/health"},
		{name: "https URL with a prefix ending in a slash", in: "https://mcp.internal:8443/gitlab/", want: "https://mcp.internal:8443/gitlab/health"},
		{name: "unix prefix", in: "unix:/run/mcp.sock", want: "unix:/run/mcp.sock/health"},
		{name: "bare socket path", in: "/run/mcp.sock", want: "unix:/run/mcp.sock/health"},
		{name: "host:port", in: "0.0.0.0:9090", want: "http://127.0.0.1:9090/health"},
		{name: "surrounding whitespace", in: "  :9090 ", want: "http://127.0.0.1:9090/health"},
		{name: "empty", in: "", wantErr: true},
		{name: "a URL without a host", in: "http://", wantErr: true},
		{name: "a URL that does not parse", in: "http://[::1", wantErr: true},
		{name: "a bare word", in: "localhost", wantErr: true},
		{name: "a scheme the probe does not speak", in: "ht!tp://x", wantErr: true},
		{name: "a socket path behind an unknown scheme", in: "unix:ftp://host/health", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseProbeTarget(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseProbeTarget(%q) = %s, want an error", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseProbeTarget(%q): %v", tc.in, err)
			}
			if asked(got) != tc.want {
				t.Errorf("parseProbeTarget(%q) = %s, want %s", tc.in, asked(got), tc.want)
			}
		})
	}
}

// listedProcess is a process as peersOf sees it, its command line scripted.
type listedProcess struct {
	pid  int32
	args []string
	err  error
}

// TestPeersOf_KeepsOnlyTheProcessesWhoseCommandLineCanBeRead covers the
// listing behind discovery on every platform (issue 1212): a process whose
// command line reads is kept with it, and one that vanished between the
// listing and the read, or whose command line is empty because this user may
// not see it, is skipped rather than failing the probe.
func TestPeersOf_KeepsOnlyTheProcessesWhoseCommandLineCanBeRead(t *testing.T) {
	t.Parallel()
	found := []listedProcess{
		{pid: 10, args: []string{"gitlab-mcp-server", "--http", "--http-addr=:9090"}},
		{pid: 11, err: errors.New("process vanished")},
		{pid: 12},
		{pid: 13, args: []string{}},
		{pid: 14, args: []string{"gitlab-mcp-server"}},
	}
	got := peersOf(found, func(p listedProcess) (int32, []string, error) { return p.pid, p.args, p.err })
	want := []probePeer{
		{pid: 10, args: []string{"gitlab-mcp-server", "--http", "--http-addr=:9090"}},
		{pid: 14, args: []string{"gitlab-mcp-server"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("peersOf() = %+v, want %+v", got, want)
	}
}

// probePatience is the limit a test gives a probe whose answer it is waiting
// for, in place of the three seconds an attempt and the four a run are bounded
// to. Those are measured on the wall clock, and a runner testing the whole
// tree can keep this process off its processors for longer: the Windows leg
// did it for most of five seconds, and the probe of a listener in the same
// process ended in `context deadline exceeded` a moment after the cases beside
// it had been answered in milliseconds. A test about what the probe does with
// an answer states this instead, and the shipped limits are held by the tests
// about limits.
const probePatience = time.Minute

// patient returns deps with both limits set to [probePatience].
func patient(deps probeDeps) probeDeps {
	deps.budget, deps.attempt = probePatience, probePatience
	return deps
}

// healthMux serves /health with the given status, which is all a probe reads.
func healthMux(status int) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	return mux
}

// serveOnUnixSocket serves the handler on a socket under the test's temp dir
// and returns the path.
//
// Windows binds AF_UNIX sockets too, as the listener tests do there, so the
// probe's socket targets are driven on every platform (issue 1212).
func serveOnUnixSocket(t *testing.T, handler http.Handler) string {
	t.Helper()
	path := filepath.Join(socketDir(t), "s.sock")
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", path)
	if err != nil {
		t.Fatalf("listening on %s: %v", path, err)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: probePatience}
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() { _ = srv.Close() })
	return path
}

// TestRunProbe_ExplicitTarget covers a target given on the command line
// against each kind of listener, plus the answers a probe must not take for
// healthy and the exit code a malformed target earns.
//
// The target that never answers is a [netfixture.DeadEndpoint], which accepts
// the connection and hangs up before any response, so what the probe says
// there is an EOF or a reset rather than "connection refused". The case holds
// what the probe is for: it is unhealthy, and it names the target it could
// not get an answer from. It used to close an httptest server and assert
// "refused", which the freed port did not guarantee, since the next listener
// given it could answer.
func TestRunProbe_ExplicitTarget(t *testing.T) {
	t.Parallel()

	healthy := httptest.NewServer(healthMux(http.StatusOK))
	t.Cleanup(healthy.Close)
	unhealthy := httptest.NewServer(healthMux(http.StatusServiceUnavailable))
	t.Cleanup(unhealthy.Close)
	tlsServer := httptest.NewTLSServer(healthMux(http.StatusOK))
	t.Cleanup(tlsServer.Close)
	dead := netfixture.DeadEndpoint(t)

	cases := []struct {
		name     string
		target   string
		wantCode int
		wantSaid string
	}{
		{name: "plain HTTP", target: healthy.URL, wantCode: probeHealthy, wantSaid: "answered"},
		{name: "host:port", target: strings.TrimPrefix(healthy.URL, "http://"), wantCode: probeHealthy, wantSaid: "answered"},
		{name: "TLS without a pin gets the standard verification, which a self-signed listener fails", target: tlsServer.URL, wantCode: probeUnhealthy, wantSaid: "x509"},
		{name: "a 503 is not healthy", target: unhealthy.URL, wantCode: probeUnhealthy, wantSaid: "503"},
		{name: "a target that hangs up without answering is not healthy and is named", target: dead, wantCode: probeUnhealthy, wantSaid: "probe: " + dead + "/health: "},
		{name: "a target that does not parse", target: "not a target", wantCode: probeUsage, wantSaid: "not a URL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var said bytes.Buffer
			code := runProbe(t.Context(), []string{tc.target}, "", patient(probeDeps{}), &said)
			if code != tc.wantCode {
				t.Errorf("runProbe(%q) = %d, want %d: %s", tc.target, code, tc.wantCode, said.String())
			}
			if !strings.Contains(said.String(), tc.wantSaid) {
				t.Errorf("runProbe(%q) said %q, want it to mention %q", tc.target, said.String(), tc.wantSaid)
			}
		})
	}
}

// writeCertPEM writes a certificate as a PEM file the way --tls-cert expects
// one, and returns the path.
func writeCertPEM(t *testing.T, cert *x509.Certificate) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cert.pem")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	if err := os.WriteFile(path, pemBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// freshSelfSignedCert mints a certificate nobody serves.
func freshSelfSignedCert(t *testing.T) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "somebody else"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

// TestRunProbe_TLSPinnedToTheCertificate covers how an https listener is
// verified: against the certificate --tls-cert names as the only trusted
// root, under a name that certificate carries, which is what makes a
// self-signed certificate on a loopback address probeable without trusting
// whatever answers there.
func TestRunProbe_TLSPinnedToTheCertificate(t *testing.T) {
	t.Parallel()

	tlsServer := httptest.NewTLSServer(healthMux(http.StatusOK))
	t.Cleanup(tlsServer.Close)
	pin := writeCertPEM(t, tlsServer.Certificate())
	// Every httptest TLS server presents the same built-in certificate, so a
	// certificate that is genuinely somebody else's has to be minted.
	wrongPin := writeCertPEM(t, freshSelfSignedCert(t))
	noCert := filepath.Join(t.TempDir(), "empty.pem")
	if err := os.WriteFile(noCert, []byte("-----BEGIN PRIVATE KEY-----\nAA==\n-----END PRIVATE KEY-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	garbage := filepath.Join(t.TempDir(), "garbage.pem")
	if err := os.WriteFile(garbage, []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	addr := strings.TrimPrefix(tlsServer.URL, "https://")

	cases := []struct {
		name     string
		args     []string
		certFile string
		peers    []probePeer
		wantCode int
		wantSaid string
	}{
		{name: "a given target with the listener's certificate", args: []string{tlsServer.URL}, certFile: pin, wantCode: probeHealthy, wantSaid: "answered"},
		{name: "a given target with somebody else's certificate", args: []string{tlsServer.URL}, certFile: wrongPin, wantCode: probeUnhealthy, wantSaid: "x509"},
		{name: "a file holding no certificate", args: []string{tlsServer.URL}, certFile: noCert, wantCode: probeUnhealthy, wantSaid: "no CERTIFICATE"},
		{name: "a file holding something that is not a certificate", args: []string{tlsServer.URL}, certFile: garbage, wantCode: probeUnhealthy, wantSaid: "parsing the certificate"},
		{name: "a file that is not there", args: []string{tlsServer.URL}, certFile: filepath.Join(t.TempDir(), "missing.pem"), wantCode: probeUnhealthy, wantSaid: "reading the certificate"},
		{name: "a plain http target ignores the pin", args: []string{"http://" + addr}, certFile: pin, wantCode: probeUnhealthy, wantSaid: "http://" + addr},
		{
			name:     "a discovered TLS instance is pinned to its own --tls-cert",
			peers:    []probePeer{{pid: 20, args: []string{"gitlab-mcp-server", "--http", "--http-addr=" + addr, "--tls-cert=" + pin, "--tls-key=/k.pem"}}},
			wantCode: probeHealthy, wantSaid: "https://" + addr,
		},
		{
			name:     "a discovered TLS instance whose file does not match is refused",
			peers:    []probePeer{{pid: 20, args: []string{"gitlab-mcp-server", "--http", "--http-addr=" + addr, "--tls-cert=" + wrongPin}}},
			wantCode: probeUnhealthy, wantSaid: "x509",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			deps := patient(probeDeps{
				peers:       func() ([]probePeer, error) { return tc.peers, nil },
				stdinIsNull: func(int32) (bool, error) { return false, errors.New("not in this test") },
			})
			var said bytes.Buffer
			code := runProbe(t.Context(), tc.args, tc.certFile, deps, &said)
			if code != tc.wantCode {
				t.Errorf("runProbe(%q) = %d, want %d: %s", tc.args, code, tc.wantCode, said.String())
			}
			if !strings.Contains(said.String(), tc.wantSaid) {
				t.Errorf("runProbe(%q) said %q, want it to mention %q", tc.args, said.String(), tc.wantSaid)
			}
		})
	}
}

// TestRunProbe_UnixSocketTarget verifies a socket path is dialed as one, in
// both spellings.
func TestRunProbe_UnixSocketTarget(t *testing.T) {
	t.Parallel()
	path := serveOnUnixSocket(t, healthMux(http.StatusOK))
	for _, target := range []string{path, "unix:" + path} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			var said bytes.Buffer
			if code := runProbe(t.Context(), []string{target}, "", patient(probeDeps{}), &said); code != probeHealthy {
				t.Errorf("runProbe(%q) = %d, want %d: %s", target, code, probeHealthy, said.String())
			}
		})
	}
}

// TestRunProbe_Discovery covers the bare --probe, with the process list and
// the stdin reads injected: which peer is chosen, what a stdio peer means,
// what an unreachable listener means, and what no peer at all means.
func TestRunProbe_Discovery(t *testing.T) {
	t.Parallel()

	healthy := httptest.NewServer(healthMux(http.StatusOK))
	t.Cleanup(healthy.Close)
	healthyAddr := strings.TrimPrefix(healthy.URL, "http://")
	closedAddr := strings.TrimPrefix(netfixture.DeadEndpoint(t), "http://")

	server := func(pid int32, args ...string) probePeer {
		return probePeer{pid: pid, args: append([]string{"gitlab-mcp-server"}, args...)}
	}
	cases := []struct {
		name      string
		peers     []probePeer
		peersErr  error
		stdinNull map[int32]bool
		wantCode  int
		wantSaid  string
	}{
		{name: "no instance", wantCode: probeUnhealthy, wantSaid: "no running instance"},
		{name: "the process list cannot be read", peersErr: errors.New("permission denied"), wantCode: probeUnhealthy, wantSaid: "listing processes"},
		{name: "an HTTP instance that answers", peers: []probePeer{server(20, "--http", "--http-addr="+healthyAddr)}, wantCode: probeHealthy, wantSaid: "pid 20"},
		{name: "the image's command with stdin on the null device", peers: []probePeer{server(20, "--transport", "auto", "--http-addr", healthyAddr)}, stdinNull: map[int32]bool{20: true}, wantCode: probeHealthy, wantSaid: "answered"},
		{name: "the image's command run by a client over stdio", peers: []probePeer{server(20, "--transport", "auto", "--http-addr", "0.0.0.0:8080")}, stdinNull: map[int32]bool{20: false}, wantCode: probeHealthy, wantSaid: "serves stdio"},
		{name: "an HTTP instance nobody answers for", peers: []probePeer{server(20, "--http", "--http-addr="+closedAddr)}, wantCode: probeUnhealthy, wantSaid: "pid 20"},
		{name: "the lowest pid is tried first and a later one rescues", peers: []probePeer{server(30, "--http", "--http-addr="+healthyAddr), server(20, "--http", "--http-addr="+closedAddr)}, wantCode: probeHealthy, wantSaid: "pid 30"},
		// Both answer, so only the order decides which one is reported.
		{name: "the lowest pid answers when both would", peers: []probePeer{server(30, "--http", "--http-addr="+healthyAddr), server(20, "--http", "--http-addr="+healthyAddr)}, wantCode: probeHealthy, wantSaid: "pid 20"},
		// A stdio instance has nothing to probe, so it says nothing about an
		// HTTP listener beside it. With the lowest pid it used to end the run as
		// healthy before the listener was asked at all.
		{name: "a stdio instance does not stand in for an HTTP one that answers", peers: []probePeer{server(20, "--transport", "stdio"), server(30, "--http", "--http-addr="+healthyAddr)}, wantCode: probeHealthy, wantSaid: "pid 30 at"},
		{name: "a stdio instance does not vouch for an HTTP one nobody answers for", peers: []probePeer{server(20, "--transport", "stdio"), server(30, "--http", "--http-addr="+closedAddr)}, wantCode: probeUnhealthy, wantSaid: "pid 30 at"},
		{name: "of several stdio instances the lowest pid is the one reported", peers: []probePeer{server(30, "--transport", "stdio"), server(20, "--transport", "stdio")}, wantCode: probeHealthy, wantSaid: "pid 20 serves stdio"},
		{name: "other probes and shutdowns are not instances", peers: []probePeer{server(40, "--probe"), server(41, "--shutdown")}, wantCode: probeUnhealthy, wantSaid: "no running instance"},
		{name: "a peer with an empty command line is skipped", peers: []probePeer{{pid: 50}}, wantCode: probeUnhealthy, wantSaid: "no running instance"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			deps := patient(probeDeps{
				peers: func() ([]probePeer, error) { return tc.peers, tc.peersErr },
				stdinIsNull: func(pid int32) (bool, error) {
					isNull, known := tc.stdinNull[pid]
					if !known {
						return false, errors.New("not in this test")
					}
					return isNull, nil
				},
			})
			var said bytes.Buffer
			code := runProbe(t.Context(), nil, "", deps, &said)
			if code != tc.wantCode {
				t.Errorf("runProbe() = %d, want %d: %s", code, tc.wantCode, said.String())
			}
			if !strings.Contains(said.String(), tc.wantSaid) {
				t.Errorf("runProbe() said %q, want it to mention %q", said.String(), tc.wantSaid)
			}
		})
	}
}

// probeOnePeer runs a bare --probe against one discovered peer whose working
// directory the given function reports, and returns the exit code and what
// the probe said.
func probeOnePeer(t *testing.T, peer probePeer, workingDir func(int32) (string, error)) (int, string) {
	t.Helper()
	deps := patient(probeDeps{
		peers:       func() ([]probePeer, error) { return []probePeer{peer}, nil },
		stdinIsNull: func(int32) (bool, error) { return false, errors.New("not in this test") },
		workingDir:  workingDir,
	})
	var said bytes.Buffer
	code := runProbe(t.Context(), nil, "", deps, &said)
	return code, said.String()
}

// peerStartedIn reports dir as the working directory of pid 20, the peer the
// relative-path tests discover, and refuses any other pid.
func peerStartedIn(dir string) func(int32) (string, error) {
	return func(pid int32) (string, error) {
		if pid != 20 {
			return "", fmt.Errorf("asked for the working directory of pid %d, want 20", pid)
		}
		return dir, nil
	}
}

// TestRunProbe_DiscoveredRelativeCertificate_IsReadFromThePeersDirectory
// covers a relative --tls-cert on a discovered peer's command line. The peer
// read it from its own working directory when it started, so the probe reads
// it there too: read against the probe's own, an HTTPS instance started as
// `--tls-cert c.pem` from /srv/a was reported unhealthy by any probe run from
// elsewhere, with `open c.pem: no such file or directory`.
func TestRunProbe_DiscoveredRelativeCertificate_IsReadFromThePeersDirectory(t *testing.T) {
	t.Parallel()
	tlsServer := httptest.NewTLSServer(healthMux(http.StatusOK))
	t.Cleanup(tlsServer.Close)
	peerDir := filepath.Dir(writeCertPEM(t, tlsServer.Certificate()))
	addr := strings.TrimPrefix(tlsServer.URL, "https://")
	peer := probePeer{pid: 20, args: []string{"gitlab-mcp-server", "--http", "--http-addr=" + addr, "--tls-cert=cert.pem", "--tls-key=key.pem"}}

	code, said := probeOnePeer(t, peer, peerStartedIn(peerDir))
	if code != probeHealthy {
		t.Errorf("runProbe() = %d, want %d: %s", code, probeHealthy, said)
	}
	if !strings.Contains(said, "https://"+addr) {
		t.Errorf("runProbe() said %q, want it to name https://%s", said, addr)
	}
}

// TestRunProbe_DiscoveredRelativeSocket_IsDialedInThePeersDirectory covers a
// relative unix socket in a discovered peer's --http-addr, which the peer
// bound in its own working directory.
func TestRunProbe_DiscoveredRelativeSocket_IsDialedInThePeersDirectory(t *testing.T) {
	t.Parallel()
	socket := serveOnUnixSocket(t, healthMux(http.StatusOK))
	relative := "." + string(filepath.Separator) + filepath.Base(socket)
	peer := probePeer{pid: 20, args: []string{"gitlab-mcp-server", "--http", "--http-addr", relative}}

	code, said := probeOnePeer(t, peer, peerStartedIn(filepath.Dir(socket)))
	if code != probeHealthy {
		t.Errorf("runProbe() = %d, want %d: %s", code, probeHealthy, said)
	}
	if !strings.Contains(said, "a socket path, not shown") || strings.Contains(said, socket) {
		t.Errorf("runProbe() said %q, want it to say it asked a socket and not which", said)
	}
}

// TestRunProbe_UnreadablePeerDirectory_IsNamedRatherThanReplaced covers a
// relative path on a peer whose working directory cannot be read, which is
// another user's process to a probe without the privilege to look: the probe
// reports that, naming the flag, the pid and the refusal, rather than reading
// the path against its own directory and reporting a missing file.
func TestRunProbe_UnreadablePeerDirectory_IsNamedRatherThanReplaced(t *testing.T) {
	t.Parallel()
	unreadable := func(int32) (string, error) {
		return "", errors.New("readlink /proc/20/cwd: permission denied")
	}
	socket := "run" + string(filepath.Separator) + "mcp.sock"
	cases := []struct {
		name string
		args []string
		flag string
	}{
		{name: "a relative certificate", args: []string{"--http-addr=127.0.0.1:1", "--tls-cert=cert.pem"}, flag: "the path --tls-cert names"},
		{name: "a relative socket", args: []string{"--http-addr=" + socket}, flag: "the path --http-addr names"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			peer := probePeer{pid: 20, args: append([]string{"gitlab-mcp-server", "--http"}, tc.args...)}

			code, said := probeOnePeer(t, peer, unreadable)
			if code != probeUnhealthy {
				t.Errorf("runProbe() = %d, want %d: %s", code, probeUnhealthy, said)
			}
			for _, want := range []string{tc.flag, "working directory of pid 20", "readlink /proc/20/cwd: permission denied"} {
				if !strings.Contains(said, want) {
					t.Errorf("runProbe() said %q, want it to mention %q", said, want)
				}
			}
		})
	}
}

// TestRunProbe_AbsolutePeerPaths_NeverAskForTheWorkingDirectory covers the
// command line every existing deployment writes: with no relative path on it,
// the peer's working directory is never read, so a probe that could not read
// it loses nothing it had before.
func TestRunProbe_AbsolutePeerPaths_NeverAskForTheWorkingDirectory(t *testing.T) {
	t.Parallel()
	socket := serveOnUnixSocket(t, healthMux(http.StatusOK))
	peer := probePeer{pid: 20, args: []string{"gitlab-mcp-server", "--http", "--http-addr=" + socket}}
	never := func(pid int32) (string, error) {
		t.Errorf("the working directory of pid %d was read for a command line holding no relative path", pid)
		return "", errors.New("not wanted")
	}

	if code, said := probeOnePeer(t, peer, never); code != probeHealthy {
		t.Errorf("runProbe() = %d, want %d: %s", code, probeHealthy, said)
	}
}

// TestPeerWorkingDir_ReadsARunningProcess covers the read behind the
// resolutions above against real children: one started in a directory of the
// test's own reports that directory, and one that has exited and been reaped
// has none to report.
func TestPeerWorkingDir_ReadsARunningProcess(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the child is /bin/sleep")
	}

	dir := t.TempDir()
	child := exec.CommandContext(t.Context(), "/bin/sleep", "30")
	child.Dir = dir
	if err := child.Start(); err != nil {
		t.Skipf("cannot start a child process: %v", err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	})

	got, err := peerWorkingDir(pid32(t, child.Process.Pid))
	if err != nil {
		t.Fatalf("peerWorkingDir: %v", err)
	}
	// macOS reports the resolved path of a temporary directory reached
	// through a symbolic link, so both sides are compared resolved.
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if resolved, resolveErr := filepath.EvalSymlinks(got); resolveErr != nil || resolved != want {
		t.Errorf("peerWorkingDir = %q, want %q", got, dir)
	}

	gone := exec.CommandContext(t.Context(), "/bin/sleep", "0")
	if runErr := gone.Run(); runErr != nil {
		t.Skipf("cannot run a child process: %v", runErr)
	}
	if goneDir, goneErr := peerWorkingDir(pid32(t, gone.Process.Pid)); goneErr == nil {
		t.Errorf("peerWorkingDir of a reaped process = %q, want an error", goneDir)
	}
}

// TestPeerWorkingDir_ThisProcessAndAPidNoProcessCanHave covers the same read
// on every platform (issue 1212). The test above starts /bin/sleep, which
// Windows does not have, so there the read was never made at all. This
// process is running on every system, and its working directory is the one
// os.Getwd reports; a negative pid names no process anywhere, and the lookup
// refuses it before reading anything. The two directories are compared as
// files, since a platform may spell the same one differently (a trailing
// separator on Windows, a resolved symbolic link on macOS).
func TestPeerWorkingDir_ThisProcessAndAPidNoProcessCanHave(t *testing.T) {
	t.Parallel()
	want, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}

	got, err := peerWorkingDir(pid32(t, os.Getpid()))
	if err != nil {
		t.Fatalf("peerWorkingDir of this process: %v", err)
	}
	gotInfo, gotErr := os.Stat(got)
	wantInfo, wantErr := os.Stat(want)
	if gotErr != nil || wantErr != nil || !os.SameFile(gotInfo, wantInfo) {
		t.Errorf("peerWorkingDir of this process = %q, want %q (stat errors: %v, %v)", got, want, gotErr, wantErr)
	}

	if dir, impossibleErr := peerWorkingDir(-1); impossibleErr == nil {
		t.Errorf("peerWorkingDir(-1) = %q, want an error", dir)
	}
}

// TestRunProbe_UnansweredPeers_StayInsideTheHealthCheckBudget pins the bound
// on a whole run.
//
// Attempts are sequential and each has its own three-second ceiling, so two
// listeners that accept and never answer would spend six seconds between
// them: past the image's five-second HEALTHCHECK, which kills the probe and
// reports the container unhealthy without any verdict of its own. The run
// carries one deadline, so it answers instead.
//
// Both halves of that are checked, and neither of them costs the shipped
// budget to check. The arithmetic is a comparison of the constants the binary
// ships: a budget under the HEALTHCHECK, and under what two sequential
// attempts would spend. That one run really is bounded by a single deadline
// rather than by each attempt's own ceiling is what the stated limits show:
// the budget is a fifth of a second and an attempt is allowed [probePatience],
// so the first of two peers that answer only after ten seconds spends the
// whole run, which ends unhealthy without asking the second. Watching the real
// four seconds run out would add nothing to either, and that the budget is the
// stated one is also held, without a clock, by
// TestRunProbe_ALimitAlreadySpent_EndsARunAHealthyListenerWouldAnswer.
func TestRunProbe_UnansweredPeers_StayInsideTheHealthCheckBudget(t *testing.T) {
	t.Parallel()

	// healthcheckTimeout is what the image gives the probe; a run that spends
	// longer is killed without a verdict.
	const healthcheckTimeout = 5 * time.Second
	if probeBudget >= healthcheckTimeout {
		t.Errorf("probeBudget is %s, which the image's %s HEALTHCHECK would kill", probeBudget, healthcheckTimeout)
	}
	if probeBudget >= 2*probeTimeout {
		t.Errorf("probeBudget is %s, which two sequential attempts at %s each reach on their own: the run bounds nothing",
			probeBudget, probeTimeout)
	}
	// The other side of the same bound: an attempt allowed the whole budget
	// leaves a later peer no time at all, so the rescue by a second instance
	// the discovery table relies on could never happen in the image.
	if probeTimeout <= 0 || probeTimeout >= probeBudget {
		t.Errorf("probeTimeout is %s against a %s budget; one unanswered attempt must leave the run time to try another",
			probeTimeout, probeBudget)
	}

	// A stated budget stands in for the shipped one, and an attempt is allowed
	// far longer than the run. The peers answer long after that budget and well
	// before an attempt gives up, so a run with no deadline of its own is
	// answered, and fails here in ten seconds rather than in probePatience.
	const (
		budget     = 200 * time.Millisecond
		lateAnswer = 10 * time.Second
	)
	far, cancel := context.WithTimeout(t.Context(), time.Hour)
	t.Cleanup(cancel)
	for _, tc := range []struct {
		name   string
		caller context.Context
	}{
		{name: "a caller with no deadline", caller: t.Context()},
		// Whichever is nearer ends the run, so a probe handed a generous
		// context still answers inside the HEALTHCHECK waiting for it.
		{name: "a caller's deadline beyond the budget", caller: far},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var asked atomic.Int32
			late := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				asked.Add(1)
				select {
				case <-r.Context().Done():
				case <-time.After(lateAnswer):
				}
			}))
			t.Cleanup(late.Close)
			peer := func(pid int32) probePeer {
				return probePeer{pid: pid, args: []string{"gitlab-mcp-server", "--http", "--http-addr=" + strings.TrimPrefix(late.URL, "http://")}}
			}
			deps := patient(probeDeps{
				peers:       func() ([]probePeer, error) { return []probePeer{peer(20), peer(21)}, nil },
				stdinIsNull: func(int32) (bool, error) { return false, errors.New("not in this test") },
			})
			deps.budget = budget

			var said bytes.Buffer
			if code := runProbe(tc.caller, nil, "", deps, &said); code != probeUnhealthy {
				t.Errorf("runProbe() = %d, want %d, the %s budget spent before the %s a peer takes to answer: %s",
					code, probeUnhealthy, budget, lateAnswer, said.String())
			}
			if got := asked.Load(); got > 1 {
				t.Errorf("%d peers were asked, want the first to spend the budget of the whole run: %s", got, said.String())
			}
		})
	}
}

// TestProbeDeps_Limits_AreTheShippedOnesUnlessStated pins which limits a run
// is held to: the constants the binary ships for deps that state none, which
// is what main passes, and each stated one in its own place. The other tests
// here state their own, so this is what ties the shipped figures to a run.
func TestProbeDeps_Limits_AreTheShippedOnesUnlessStated(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		deps        probeDeps
		wantBudget  time.Duration
		wantAttempt time.Duration
	}{
		{name: "none stated", wantBudget: probeBudget, wantAttempt: probeTimeout},
		{name: "a stated budget", deps: probeDeps{budget: time.Hour}, wantBudget: time.Hour, wantAttempt: probeTimeout},
		{name: "a stated attempt", deps: probeDeps{attempt: time.Hour}, wantBudget: probeBudget, wantAttempt: time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if budget, attempt := tc.deps.limits(); budget != tc.wantBudget || attempt != tc.wantAttempt {
				t.Errorf("limits() = %s, %s, want %s, %s", budget, attempt, tc.wantBudget, tc.wantAttempt)
			}
		})
	}
}

// TestRunProbe_ALimitAlreadySpent_EndsARunAHealthyListenerWouldAnswer verifies
// that a run is held to the budget and to the attempt its deps state, each
// with the other left generous. The listener is healthy, so only the limit can
// make the verdict, and a limit already in the past is spent whatever the
// machine is doing: nothing here is compared with a clock. A run that dropped
// either limit, or read another one in its place, would be answered.
func TestRunProbe_ALimitAlreadySpent_EndsARunAHealthyListenerWouldAnswer(t *testing.T) {
	t.Parallel()
	healthy := httptest.NewServer(healthMux(http.StatusOK))
	t.Cleanup(healthy.Close)

	const spent = -time.Nanosecond
	for _, tc := range []struct {
		name string
		deps probeDeps
	}{
		{name: "the run's budget", deps: probeDeps{budget: spent, attempt: probePatience}},
		{name: "the attempt's ceiling", deps: probeDeps{budget: probePatience, attempt: spent}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var said bytes.Buffer
			code := runProbe(t.Context(), []string{healthy.URL}, "", tc.deps, &said)
			if code != probeUnhealthy || !strings.Contains(said.String(), context.DeadlineExceeded.Error()) {
				t.Errorf("runProbe() = %d and said %q, want %d and %q", code, said.String(), probeUnhealthy, context.DeadlineExceeded)
			}
		})
	}
}

// TestRunProbe_CallersDeadlineIsKept verifies a caller that imposed a tighter
// deadline than the run's own budget keeps it: the run and its one attempt are
// allowed [probePatience] each, so a run that ends before that ended on the
// caller's deadline.
func TestRunProbe_CallersDeadlineIsKept(t *testing.T) {
	t.Parallel()

	blocked := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(blocked.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	var said bytes.Buffer
	start := time.Now()
	code := runProbe(ctx, []string{blocked.URL}, "", patient(probeDeps{}), &said)
	elapsed := time.Since(start)

	if code != probeUnhealthy {
		t.Errorf("runProbe() = %d, want %d: %s", code, probeUnhealthy, said.String())
	}
	if elapsed >= probePatience {
		t.Errorf("the run took %s, want the caller's 300ms deadline to end it rather than the %s budget", elapsed, probePatience)
	}
}

// TestRunProbe_CancelledContext verifies the probe honors its context rather
// than waiting out the timeout, and says which of the two ended it.
func TestRunProbe_CancelledContext(t *testing.T) {
	t.Parallel()
	blocked := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(blocked.Close)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var said bytes.Buffer
	code := runProbe(ctx, []string{blocked.URL}, "", patient(probeDeps{}), &said)
	if code != probeUnhealthy || !strings.Contains(said.String(), context.Canceled.Error()) {
		t.Errorf("runProbe() = %d and said %q with a cancelled context, want %d and %q", code, said.String(), probeUnhealthy, context.Canceled)
	}
}

// TestLivePeers_ExcludesThisProcess verifies the process listing the probe
// uses never returns the probe itself, whatever else is running.
func TestLivePeers_ExcludesThisProcess(t *testing.T) {
	t.Parallel()
	peers, err := livePeers()
	if err != nil {
		t.Skipf("the process list is not readable here: %v", err)
	}
	self := pid32(t, os.Getpid())
	for _, p := range peers {
		if p.pid == self {
			t.Errorf("livePeers listed this process (pid %d)", self)
		}
		if len(p.args) == 0 {
			t.Errorf("livePeers returned pid %d with no command line", p.pid)
		}
	}
}

// TestLivePeers_ListsRunningPeersAndSkipsOnesWithoutACommandLine covers what
// the probe reads off the process table: a running instance with its command
// line, and nothing for a process that has no command line to read.
//
// The second is a real shape rather than a defensive one. A process that has
// exited but not yet been reaped is still listed under its name, so
// discovery finds it, and its command line is empty, so there is no listener
// to derive from it. Listing it would send the probe to the default port on
// behalf of a process that serves nothing.
func TestLivePeers_ListsRunningPeersAndSkipsOnesWithoutACommandLine(t *testing.T) {
	binary := buildPeer(t, filepath.Join(t.TempDir(), peerName(t)))
	withArgv0(t, binary)
	running := startPeer(t, binary, nil)

	// Started and killed but deliberately not reaped until the test ends, so
	// it stays in the table as a zombie for the duration of the assertions.
	zombie := exec.CommandContext(t.Context(), binary)
	if err := zombie.Start(); err != nil {
		t.Fatalf("starting the peer that will become a zombie: %v", err)
	}
	t.Cleanup(func() { _ = zombie.Wait() })
	if err := zombie.Process.Kill(); err != nil {
		t.Fatalf("killing the peer: %v", err)
	}

	runningPID := pid32(t, running.cmd.Process.Pid)
	zombiePID := pid32(t, zombie.Process.Pid)
	deadline := time.Now().Add(probePatience)
	for {
		peers, err := livePeers()
		if err != nil {
			t.Fatalf("livePeers: %v", err)
		}
		var sawRunning, sawZombie bool
		for _, p := range peers {
			switch p.pid {
			case runningPID:
				sawRunning = true
				if len(p.args) == 0 || p.args[0] != binary {
					t.Errorf("pid %d listed with args %q, want its command line starting with %q", p.pid, p.args, binary)
				}
			case zombiePID:
				sawZombie = true
			}
		}
		if sawRunning && !sawZombie {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after %s: running peer listed=%v, zombie listed=%v; want the running one and not the zombie", probePatience, sawRunning, sawZombie)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestLivePeers_APeerThatVanishedAfterItsNameWasRead_IsSkipped covers the
// gap between the listing that matched a peer by name and the read of its
// command line: a process that exited and was reaped in between has no command
// line left to read, and is passed over rather than failing the whole lookup
// or being probed on the default port.
//
// The gap is a race against the machine's own process churn, so it is made
// deterministic through the listing's seam: the peer's name is read, and
// cached by gopsutil, while it runs, and it is ended and reaped before the
// listing hands it over. Where gopsutil does not cache the name, discovery
// passes it over one step earlier, and the answer is the same.
func TestLivePeers_APeerThatVanishedAfterItsNameWasRead_IsSkipped(t *testing.T) {
	sleeper := exec.CommandContext(t.Context(), "/bin/sleep", "60")
	if err := sleeper.Start(); err != nil {
		t.Skipf("cannot start a child process: %v", err)
	}
	peer := &process.Process{Pid: pid32(t, sleeper.Process.Pid)}
	name, err := peer.Name()
	if err != nil {
		_ = sleeper.Process.Kill()
		_ = sleeper.Wait()
		t.Skipf("the child's name cannot be read here: %v", err)
	}
	if killErr := sleeper.Process.Kill(); killErr != nil {
		t.Fatalf("ending the child: %v", killErr)
	}
	_ = sleeper.Wait()

	withArgv0(t, filepath.Join(t.TempDir(), name))
	original := listProcesses
	t.Cleanup(func() { listProcesses = original })
	listProcesses = func() ([]*process.Process, error) {
		return []*process.Process{peer}, nil
	}

	peers, err := livePeers()
	if err != nil {
		t.Fatalf("livePeers() error = %v, want nil: a vanished peer is not a failure", err)
	}
	if len(peers) != 0 {
		t.Errorf("livePeers() = %v, want none: the only peer is gone and has no command line", peers)
	}
}

// TestLivePeers_ProcessListingFails_ReturnsTheError pins that discovery
// reports an unreadable process table rather than answering "no instances",
// which --probe would turn into an unhealthy verdict with the wrong cause.
func TestLivePeers_ProcessListingFails_ReturnsTheError(t *testing.T) {
	original := listProcesses
	t.Cleanup(func() { listProcesses = original })
	listProcesses = func() ([]*process.Process, error) {
		return nil, errors.New("procfs is not mounted")
	}

	peers, err := livePeers()
	if err == nil || !strings.Contains(err.Error(), "procfs is not mounted") {
		t.Fatalf("livePeers() = %v, %v; want the listing's error", peers, err)
	}
}

// TestRunProbe_ATargetThatCannotBecomeARequest_IsUnhealthy covers a host:port
// that splits cleanly and still cannot be asked: net.SplitHostPort accepts any
// host text, and the URL built from it is what refuses the space.
func TestRunProbe_ATargetThatCannotBecomeARequest_IsUnhealthy(t *testing.T) {
	t.Parallel()
	var said bytes.Buffer
	code := runProbe(t.Context(), []string{"a b:80"}, "", probeDeps{}, &said)
	if code != probeUnhealthy {
		t.Errorf("runProbe(%q) = %d, want %d: %s", "a b:80", code, probeUnhealthy, said.String())
	}
	// The parser's complaint quotes the host, so it is not repeated.
	if !strings.Contains(said.String(), "the error is not shown") || strings.Contains(said.String(), "a b") {
		t.Errorf("runProbe said %q, want it to report the failure without the host", said.String())
	}
}

// TestCertificateName_PrefersDNSThenIPThenCommonName pins the name the probe
// asks a pinned listener to answer to, in the order the certificate's own
// contents decide it.
func TestCertificateName_PrefersDNSThenIPThenCommonName(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		cert *x509.Certificate
		want string
	}{
		{name: "a DNS name wins", cert: &x509.Certificate{DNSNames: []string{"mcp.example"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, Subject: pkix.Name{CommonName: "cn"}}, want: "mcp.example"},
		{name: "an IP address without DNS names", cert: &x509.Certificate{IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, Subject: pkix.Name{CommonName: "cn"}}, want: "127.0.0.1"},
		{name: "the common name is the last resort", cert: &x509.Certificate{Subject: pkix.Name{CommonName: "cn"}}, want: "cn"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := certificateName(tc.cert); got != tc.want {
				t.Errorf("certificateName() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestProbeExitCodes_AreTheNumbersTheirReadersExpect pins the numbers --probe
// exits with, which every other test here compares with the same constants
// that produced them. The image's HEALTHCHECK reads 0 as healthy and 1 as
// unhealthy and nothing else, and the reference documents 2 for a target that
// does not parse, which must be told apart from both verdicts.
func TestProbeExitCodes_AreTheNumbersTheirReadersExpect(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		got  int
		want int
	}{
		{name: "healthy", got: probeHealthy, want: 0},
		{name: "unhealthy", got: probeUnhealthy, want: 1},
		{name: "usage", got: probeUsage, want: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.got != tc.want {
				t.Errorf("the %s exit code is %d, want %d", tc.name, tc.got, tc.want)
			}
		})
	}
}

// TestProbeTLSConfig_HoldsTheServersFloor covers the client half of TLS: the
// probe refuses anything below TLS 1.2, the floor tlsConfigFor states for the
// listener, whether it verifies against the pinned certificate or against the
// system roots. A probe accepting less would report healthy a listener no
// real client could negotiate with at the floor the operator was promised.
func TestProbeTLSConfig_HoldsTheServersFloor(t *testing.T) {
	t.Parallel()

	pin := writeCertPEM(t, freshSelfSignedCert(t))
	for _, tc := range []struct {
		name   string
		target probeTarget
	}{
		{name: "a pinned https listener", target: probeTarget{scheme: "https", addr: "127.0.0.1:8443", certFile: pin}},
		{name: "an https target without a pin", target: probeTarget{scheme: "https", addr: "mcp.example:443"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := probeTLSConfig(tc.target)
			if err != nil {
				t.Fatalf("probeTLSConfig: %v", err)
			}
			if cfg.MinVersion != tls.VersionTLS12 {
				t.Errorf("MinVersion = %#x, want TLS 1.2 (%#x)", cfg.MinVersion, tls.VersionTLS12)
			}
		})
	}
}
