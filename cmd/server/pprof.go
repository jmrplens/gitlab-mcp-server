// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// pprof.go serves Go's profiling handlers on a loopback listener of their
// own, for the benchmark driver and for anybody asking where a running
// server's memory and processor time go.
//
// A listener of its own rather than a path on the MCP one, for two reasons.
// The MCP listener is reachable from wherever the deployment is, and a heap
// profile is a copy of the process's memory: the catalogs, the credentials in
// flight, whatever a handler held when the profile was taken. And the MCP
// listener carries the authentication chain, the CORS policy and the rate
// limiter, none of which a profile request should have to pass or be counted
// by. So the flag names an address, that address has to be loopback, and the
// handlers are mounted on a mux nothing else registers on. It is not on
// /health either: that endpoint answers without a credential on purpose, and
// what it answers is chosen to give nothing away.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

// pprofReadHeaderTimeout bounds a request's headers. There is deliberately
// no write timeout: a CPU profile blocks for as many seconds as it was asked
// for, and cutting it short would hand back a truncated profile.
const pprofReadHeaderTimeout = 5 * time.Second

// pprofServe runs the accept loop. A variable so a test can make the loop
// fail, which no network condition does on demand.
var pprofServe = func(srv *http.Server, ln net.Listener) error { return srv.Serve(ln) }

// pprofListenAddr is the address the profiling handlers are served on, empty
// when nothing was asked for. Read through config so the deprecated bare
// spelling is honored like every other setting's; the --pprof-addr flag
// writes the prefixed variable before this is read (see env_flags.go).
func pprofListenAddr() string { return config.TrimmedGetenv("PPROF_ADDR") }

// programName answers what go tool pprof asks of the command line, the name of
// the program. [pprof.Cmdline] answers all of it, flags and their values, and
// any process on the host can ask this listener for it.
func programName(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set(hdrContentType, "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, os.Args[0]) //#nosec G705 -- plain text, and the name the operator started the program by
}

// validatePprofAddr refuses every address that is not loopback.
//
// "localhost" is accepted by name because it is what a person types; every
// other name is refused rather than resolved, since a name can resolve to any
// interface and the check would then depend on the resolver rather than on
// the flag. An empty host is refused too: ":6060" binds every interface,
// which is the one thing this listener must never do.
func validatePprofAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("--pprof-addr %s: want host:port on a loopback address such as 127.0.0.1:6060: %w", config.NotShown, config.CauseOf(err))
	}
	if host == "" {
		return errors.New("--pprof-addr names no host, which binds every interface; a profile listener reachable from the network hands out copies of the process's memory, so it must name a loopback address such as 127.0.0.1:6060")
	}
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("--pprof-addr names a host that is not an address %s; only localhost or a loopback IP is accepted, because a name can resolve to any interface", config.NotShown)
	}
	if !ip.IsLoopback() {
		return fmt.Errorf("--pprof-addr: %s is not a loopback address; a profile listener reachable from the network hands out copies of the process's memory", ip)
	}
	return nil
}

// pprofListener is a running profile listener. A nil one is a listener that
// was never asked for, and stopping it is a no-op, so the caller can defer
// stop unconditionally.
type pprofListener struct {
	addr string
	srv  *http.Server
	done chan struct{}
}

// startPprofListener binds addr and serves the profiling handlers on it
// until stop is called. An empty addr starts nothing and returns nil.
//
// Started before telemetry and before either transport, so a CPU profile of
// startup itself can be taken: the driver asks for one while the catalog is
// still being built.
func startPprofListener(ctx context.Context, addr string) (*pprofListener, error) {
	if addr == "" {
		return nil, nil //nolint:nilnil // nothing asked for is nothing running, and the nil listener stops safely
	}
	if err := validatePprofAddr(addr); err != nil {
		return nil, err
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("--pprof-addr %s: %w", config.ShownAddress(addr), config.CauseOf(err))
	}

	// The handlers are registered on a mux of their own rather than imported
	// for their side effect on http.DefaultServeMux, so no other listener in
	// this process can serve them by accident.
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", programName)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)

	l := &pprofListener{
		addr: ln.Addr().String(),
		srv:  &http.Server{Handler: mux, ReadHeaderTimeout: pprofReadHeaderTimeout},
		done: make(chan struct{}),
	}
	slog.InfoContext(ctx, "pprof listener started", "component", "pprof", "addr", l.addr)
	go func() {
		defer close(l.done)
		// Serve always returns an error, so a stop is either the close this
		// listener asked for or a failure worth a line.
		if serveErr := pprofServe(l.srv, ln); !errors.Is(serveErr, http.ErrServerClosed) {
			slog.ErrorContext(ctx, "pprof listener stopped", "component", "pprof", "error", serveErr)
		}
	}()
	return l, nil
}

// stop closes the listener and every connection on it, and waits for the
// accept loop to return. Close rather than Shutdown: this runs when the
// process is exiting, and a profile still being collected has nobody left to
// read it.
func (l *pprofListener) stop() {
	if l == nil {
		return
	}
	_ = l.srv.Close()
	<-l.done
}
