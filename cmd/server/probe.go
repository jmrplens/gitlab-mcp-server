// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// probe.go answers the container HEALTHCHECK from inside the binary.
//
// The image used to probe http://localhost:8080/health with wget, which is
// right for the default command and wrong for every other listener a
// deployment can choose: another port, a unix socket, or TLS terminated by the
// server itself all reported unhealthy while serving perfectly, and an
// orchestrator then restarted a container whose restart changed nothing.
//
// --probe reads the listener off the running server's own command line instead.
// It finds the other instances of this binary, takes --http-addr, --tls-cert,
// --transport and --http from their arguments, derives where /health is served,
// and asks. A target may also be given outright, for a probe run from outside
// the container or for a deployment whose process list cannot be read.
//
// A relative path on a peer's command line, a socket or a certificate, is
// resolved against the peer's working directory, where the peer resolved it,
// and never against the probe's. Every HTTP listener discovered is asked
// before a stdio instance is taken for healthy, since a server reading a pipe
// has nothing to say about a listener beside it.
//
// One listener it cannot discover is one bound to port 0: the command line then
// says 0 and the port that was actually bound is known only to the kernel and
// to the server's own log. A deployment that asks the kernel for a port has to
// give --probe the target, which it knows from that log.

package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

// probeTimeout bounds one probe attempt. The image's HEALTHCHECK allows five
// seconds, and an attempt that has not answered in three is not going to.
const probeTimeout = 3 * time.Second

// probeBudget bounds the whole run, however many instances discovery finds.
// Attempts are sequential, so two unreachable listeners at probeTimeout each
// would already exceed the image's five-second HEALTHCHECK and be killed
// without a verdict; under this deadline the run answers instead, and a
// caller that imposed a shorter one of its own keeps it.
const probeBudget = 4 * time.Second

// Probe exit codes.
const (
	probeHealthy   = 0
	probeUnhealthy = 1
	probeUsage     = 2
)

// probeHealthPath is what a probe asks for unless a given target named a path.
const probeHealthPath = "/health"

// probeTarget is where a probe connects.
type probeTarget struct {
	// scheme is "http", "https" or "unix".
	scheme string
	// addr is host:port, or the socket path for a unix target.
	addr string
	// path is the request path, /health unless a given target named one.
	path string
	// certFile is the PEM certificate an https listener is verified against,
	// as the only trusted root: the server's own --tls-cert. Empty means the
	// system roots.
	certFile string
}

// String names the target as the probe's output may carry it, which a container
// runtime keeps: a socket by what it is, an address as [config.ShownAddress]
// shows one, and the path only where it is the one the probe chose.
func (t probeTarget) String() string {
	if t.scheme == "unix" {
		return shownListenAddr(t.addr)
	}
	path := t.path
	if path != probeHealthPath {
		path = ""
	}
	return t.scheme + "://" + shownListenAddr(t.addr) + path
}

// listenerFlags are the flags the probe reads off a peer's command line. They
// are the ones that decide where, and whether, HTTP is served.
type listenerFlags struct {
	addr      string
	tlsCert   string
	transport string
	http      bool
	httpSet   bool
	// utility is set when the command line is a probe, a shutdown, a check, a
	// version or a help invocation rather than a server.
	utility bool
}

// parseListenerFlags reads the listener flags out of a command line, argv[0]
// excluded. It accepts the spellings the flag package accepts, -name=value and
// -name value with one or two dashes, and ignores every other flag and every
// positional argument rather than refusing them: the command line belongs to a
// process that already parsed it successfully.
//
// A bare -- ends the scan, because it ended the peer's own: everything after
// it was a positional argument to that process, so reading `-- --http` as an
// HTTP listener would send the probe to a port a stdio server never opened.
func parseListenerFlags(args []string) listenerFlags {
	f := listenerFlags{addr: ":8080"}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return f
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		// takeValue reads a string flag's argument, from the same token or the
		// next one.
		takeValue := func() string {
			if hasValue {
				return value
			}
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch name {
		case "http-addr":
			f.addr = takeValue()
		case "tls-cert":
			f.tlsCert = takeValue()
		case "transport":
			f.transport = takeValue()
		case "http":
			f.httpSet = true
			f.http = boolFlagOn(hasValue, value)
		case "probe", "shutdown", "check", "version", "h", "help":
			// Each is a boolean the peer's parser read, so a peer started
			// with --check=false is serving like any other start.
			f.utility = f.utility || boolFlagOn(hasValue, value)
		}
	}
	return f
}

// boolFlagOn reads a boolean flag as the flag package does: bare is on, and a
// value is whatever strconv.ParseBool reads it as, so --http=0 and --check=F
// are off. A value it cannot read is answered on, since the flag package
// refuses that command line and no process started with it is running.
func boolFlagOn(hasValue bool, value string) bool {
	if !hasValue {
		return true
	}
	on, err := strconv.ParseBool(value)
	return err != nil || on
}

// peerServesHTTP decides whether a peer with these flags has an HTTP listener,
// the way resolveTransport decides it for this process. stdinIsNull answers
// what the peer's --transport auto observed: whether its file descriptor 0 is
// the null device. When that cannot be read, HTTP is assumed and the probe
// itself settles it, which errs toward reporting a stdio instance unhealthy
// rather than an HTTP instance healthy unprobed.
func peerServesHTTP(f listenerFlags, stdinIsNull func() (bool, error)) (serves bool, reason string) {
	switch strings.TrimSpace(strings.ToLower(f.transport)) {
	case transportStdio:
		return false, "--transport=stdio"
	case transportHTTP:
		return true, "--transport=http"
	case transportAuto:
		isNull, err := stdinIsNull()
		if err != nil {
			return true, "--transport=auto and stdin could not be examined (" + err.Error() + "), so HTTP is assumed"
		}
		if isNull {
			return true, "--transport=auto and stdin is " + os.DevNull
		}
		return false, "--transport=auto and stdin is not " + os.DevNull
	}
	if f.http {
		return true, "--http"
	}
	if f.httpSet {
		return false, "--http=false"
	}
	return false, "no transport flag, so stdio"
}

// probeTargetFor derives where a listener with these flags serves /health.
// An unspecified host, which is what :8080 and 0.0.0.0:8080 mean, is reached
// on loopback.
func probeTargetFor(addr, tlsCert string) probeTarget {
	if isUnixSocketAddr(addr) {
		return probeTarget{scheme: "unix", addr: addr, path: probeHealthPath}
	}
	scheme := "http"
	if tlsCert != "" {
		scheme = "https"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return probeTarget{scheme: scheme, addr: addr, path: probeHealthPath, certFile: tlsCert}
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return probeTarget{scheme: scheme, addr: net.JoinHostPort(host, port), path: probeHealthPath, certFile: tlsCert}
}

// parseProbeTarget reads a target given on the command line: an http or https
// URL, unix:<path> or a bare path for a socket, or host:port for plain HTTP.
//
// A URL's path is asked as it is written, unless it ends in a slash or names
// nothing: then it names the directory the health endpoint is under, so
// http://host:9090/ asks /health and https://host/gitlab/ asks /gitlab/health.
// A target written with its trailing slash, the way a browser shows a base
// URL, used to ask / and report a healthy server unhealthy with its 404
// (finding D4 of issue 529). A target naming any other scheme is no target.
//
// Written as a chain of returns rather than a tagless switch, whose case
// expressions carry no statement counter for the mutation gate to see.
func parseProbeTarget(s string) (probeTarget, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return probeTarget{}, errors.New("empty target")
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return probeTarget{}, fmt.Errorf("the target is not a URL with a host %s", config.NotShown)
		}
		path := u.Path
		if path == "" || strings.HasSuffix(path, "/") {
			path = strings.TrimRight(path, "/") + probeHealthPath
		}
		return probeTarget{scheme: u.Scheme, addr: u.Host, path: path}, nil
	}
	if path, ok := strings.CutPrefix(s, "unix:"); ok {
		return parseProbeTarget(path)
	}
	// A URL of a scheme the probe does not speak is refused as no target,
	// before its slashes read it as a socket path and the probe dials a file
	// that is not there and reports the server unhealthy.
	if strings.Contains(s, "://") {
		return probeTarget{}, errors.New("the target names a scheme the probe does not speak: give an http:// or https:// URL")
	}
	if isUnixSocketAddr(s) {
		return probeTarget{scheme: "unix", addr: s, path: probeHealthPath}, nil
	}
	if _, _, err := net.SplitHostPort(s); err != nil {
		return probeTarget{}, fmt.Errorf("the target is not a URL, a socket path or host:port %s", config.NotShown)
	}
	return probeTargetFor(s, ""), nil
}

// probe asks the target for /health and returns nil when it answers 200 within
// attempt. ctx carries the run's overall deadline, and whichever of the two is
// nearer ends the attempt.
func probe(ctx context.Context, target probeTarget, attempt time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, attempt)
	defer cancel()

	tlsConfig, err := probeTLSConfig(target)
	if err != nil {
		return err
	}
	transport := &http.Transport{
		// The proxy environment must not redirect a loopback probe.
		Proxy:           nil,
		TLSClientConfig: tlsConfig,
	}
	requestURL := target.scheme + "://" + target.addr + target.path
	if target.scheme == "unix" {
		socketPath := target.addr
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
		}
		requestURL = "http://unix" + target.path
	}
	client := &http.Client{Transport: transport}
	defer client.CloseIdleConnections()

	// Both errors quote the URL, whose path is the caller's.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, http.NoBody)
	if err != nil {
		return config.CauseOf(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return config.CauseOf(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", target, resp.Status)
	}
	return nil
}

// probeTLSConfig decides how an https listener is verified.
//
// A listener the probe derived from the server's flags is verified against
// the certificate --tls-cert names, read from the same file the server read:
// it is the only root the probe trusts, and the name the probe expects is one
// the certificate itself carries. So a self-signed certificate on a loopback
// address verifies the standard way, with no chain it never had and no host
// name it was never issued for, and nothing else is trusted. Without a
// certificate file, a given https target gets the system roots and the host
// it named.
func probeTLSConfig(target probeTarget) (*tls.Config, error) {
	if target.scheme != "https" || target.certFile == "" {
		return &tls.Config{MinVersion: tls.VersionTLS12}, nil
	}
	cert, err := loadServerCertificate(target.certFile)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    roots,
		ServerName: certificateName(cert),
	}, nil
}

// certificateName is a name the certificate was issued for, which is what the
// probe asks the listener to answer to: a DNS name, else an IP address, else
// the common name.
func certificateName(cert *x509.Certificate) string {
	if len(cert.DNSNames) > 0 {
		return cert.DNSNames[0]
	}
	if len(cert.IPAddresses) > 0 {
		return cert.IPAddresses[0].String()
	}
	return cert.Subject.CommonName
}

// loadServerCertificate reads the first certificate of a PEM file.
func loadServerCertificate(path string) (*x509.Certificate, error) {
	rest, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading the certificate to trust, which --tls-cert names: %w", config.CauseOf(err))
	}
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return nil, errors.New("the file --tls-cert names holds no CERTIFICATE block")
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, parseErr := x509.ParseCertificate(block.Bytes)
		if parseErr != nil {
			return nil, fmt.Errorf("parsing the certificate --tls-cert names: %w", config.CauseOf(parseErr))
		}
		return cert, nil
	}
}

// probePeer is a running instance of this binary as the probe sees it.
type probePeer struct {
	pid  int32
	args []string
}

// probeDeps are the things about the machine a discovery probe reads, plus the
// two limits the run is held to, injectable so the decision logic is testable
// without live processes, without spending the real limits to watch them run
// out, and without a verdict that depends on how fast the machine is.
type probeDeps struct {
	// peers lists the other instances of this binary, with their command
	// lines.
	peers func() ([]probePeer, error)
	// stdinIsNull reports whether a peer's file descriptor 0 is the null
	// device.
	stdinIsNull func(pid int32) (bool, error)
	// workingDir reports a peer's working directory, which a relative path on
	// its command line was resolved against when it started. It is asked only
	// for a peer whose command line holds one.
	workingDir func(pid int32) (string, error)
	// budget bounds the whole run. Zero, which is what the binary passes,
	// means probeBudget.
	budget time.Duration
	// attempt bounds each listener asked. Zero, which is what the binary
	// passes, means probeTimeout.
	attempt time.Duration
}

// limits are the bound on the whole run and the bound on each attempt: what
// was stated, and what the binary ships where nothing was.
func (d probeDeps) limits() (budget, attempt time.Duration) {
	return cmp.Or(d.budget, probeBudget), cmp.Or(d.attempt, probeTimeout)
}

// runProbe implements --probe and returns the process exit code: 0 when a
// listener answered (or the only instance serves stdio, which has nothing to
// probe and is alive), 1 when none did, 2 for a target that does not parse.
// certFile is the probe's own --tls-cert, the pin for a given https target.
func runProbe(ctx context.Context, args []string, certFile string, deps probeDeps, stderr io.Writer) int {
	// One deadline for the whole run, so a peer that never answers cannot
	// spend the next peer's time. A caller with an earlier deadline of its
	// own keeps it, which context.WithTimeout already does: a deadline later
	// than the parent's leaves the parent's in force.
	budget, attempt := deps.limits()
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	if len(args) > 0 {
		target, err := parseProbeTarget(args[0])
		if err != nil {
			fmt.Fprintf(stderr, "probe: %v\n", err)
			return probeUsage
		}
		target.certFile = certFile
		if probeErr := probe(ctx, target, attempt); probeErr != nil {
			fmt.Fprintf(stderr, "probe: %s: %v\n", target, probeErr)
			return probeUnhealthy
		}
		fmt.Fprintf(stderr, "probe: %s answered\n", target)
		return probeHealthy
	}

	peers, err := deps.peers()
	if err != nil {
		fmt.Fprintf(stderr, "probe: listing processes: %v\n", err)
		return probeUnhealthy
	}
	slices.SortFunc(peers, func(a, b probePeer) int { return cmp.Compare(a.pid, b.pid) })

	// Every HTTP server the loop reaches either answers, which ends the run, or
	// leaves a failure. A stdio server has nothing to probe and is only
	// remembered: it answers for itself when it is all there is, and never for
	// an HTTP listener beside it, which it used to do whenever its pid was the
	// lower one, ending the run as healthy before the listener was asked.
	var failures []string
	stdioPeer := ""
	for _, peer := range peers {
		if len(peer.args) == 0 {
			continue
		}
		flags := parseListenerFlags(peer.args[1:])
		if flags.utility {
			continue
		}
		serves, why := peerServesHTTP(flags, func() (bool, error) { return deps.stdinIsNull(peer.pid) })
		if !serves {
			if stdioPeer == "" {
				stdioPeer = fmt.Sprintf("pid %d serves stdio (%s) and is running", peer.pid, why)
			}
			continue
		}
		target, resolveErr := discoveredTarget(peer.pid, flags, deps.workingDir)
		if resolveErr != nil {
			failures = append(failures, fmt.Sprintf("pid %d: %v", peer.pid, resolveErr))
			continue
		}
		if probeErr := probe(ctx, target, attempt); probeErr != nil {
			failures = append(failures, fmt.Sprintf("pid %d at %s: %v", peer.pid, target, probeErr))
			continue
		}
		fmt.Fprintf(stderr, "probe: pid %d at %s answered\n", peer.pid, target)
		return probeHealthy
	}
	if len(failures) > 0 {
		fmt.Fprintf(stderr, "probe: %s\n", strings.Join(failures, "; "))
		return probeUnhealthy
	}
	if stdioPeer != "" {
		fmt.Fprintf(stderr, "probe: %s\n", stdioPeer)
		return probeHealthy
	}
	fmt.Fprintf(stderr, "probe: no running instance of %s\n", canonicalBinaryName(filepath.Base(os.Args[0])))
	return probeUnhealthy
}

// livePeers lists the other instances of this binary with their command lines,
// through the same lookup --shutdown uses.
func livePeers() ([]probePeer, error) {
	found, err := findPeers()
	if err != nil {
		return nil, err
	}
	return peersOf(found, processCommandLine), nil
}

// processCommandLine is a listed process's pid and the command line it was
// started with.
func processCommandLine(p *process.Process) (pid int32, args []string, err error) {
	args, err = p.CmdlineSlice()
	return p.Pid, args, err
}

// peersOf keeps the listed processes whose command line could be read, with
// it. It takes the reading as a function so a test can hand it processes that
// vanished or hide their command line on any platform: a real one the test
// can make on Windows or macOS always answers, so the branch that skips the
// others was never evaluated there (issue 1212).
func peersOf[P any](found []P, commandLine func(P) (int32, []string, error)) []probePeer {
	peers := make([]probePeer, 0, len(found))
	for _, p := range found {
		pid, args, err := commandLine(p)
		if err != nil || len(args) == 0 {
			// A process that vanished between the listing and the read, or
			// one whose command line this user may not see.
			continue
		}
		peers = append(peers, probePeer{pid: pid, args: args})
	}
	return peers
}

// peerWorkingDir is a running process's working directory, read through the
// same process library --shutdown lists peers with: the target of
// /proc/<pid>/cwd on Linux, and what the operating system reports elsewhere.
// Reading another user's process takes the privilege its operating system
// asks for, and the error then names what was refused.
func peerWorkingDir(pid int32) (string, error) {
	p, err := process.NewProcess(pid)
	if err != nil {
		return "", err
	}
	return p.Cwd()
}

// discoveredTarget is where a discovered peer serves /health. A relative
// socket path in --http-addr, or a relative --tls-cert, was resolved by the
// peer against its own working directory when it started, so it is resolved
// there here too; read against the probe's, it named a file or socket that is
// not there whenever the probe ran from elsewhere, which a health check run by
// hand, by systemd or by an orchestrator commonly does. A unix listener is
// probed in plain HTTP, so its --tls-cert is never read.
//
// The joined path of a socket can exceed the length the operating system
// allows a socket address (108 bytes on Linux) where the relative one the peer
// bound did not; the dial then fails and says so, and --probe takes the target
// outright for that deployment.
func discoveredTarget(pid int32, flags listenerFlags, workingDir func(int32) (string, error)) (probeTarget, error) {
	if isUnixSocketAddr(flags.addr) {
		socket, err := peerPath(pid, "--http-addr", flags.addr, workingDir)
		if err != nil {
			return probeTarget{}, err
		}
		return probeTargetFor(socket, ""), nil
	}
	cert, err := peerPath(pid, "--tls-cert", flags.tlsCert, workingDir)
	if err != nil {
		return probeTarget{}, err
	}
	return probeTargetFor(flags.addr, cert), nil
}

// peerPath resolves a path read off a peer's command line against the peer's
// working directory. An empty or absolute path is returned as it is, without
// asking for the directory.
func peerPath(pid int32, flagName, path string, workingDir func(int32) (string, error)) (string, error) {
	if path == "" || filepath.IsAbs(path) {
		return path, nil
	}
	dir, err := workingDir(pid)
	if err != nil {
		return "", fmt.Errorf("the path %s names is relative to the working directory of pid %d, which could not be read (%w); give --probe the target", flagName, pid, err)
	}
	return filepath.Join(dir, path), nil
}
