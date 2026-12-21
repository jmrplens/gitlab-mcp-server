// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// shown_address.go is how a listen address, and what a probe connects to, may
// be named by a log line or an error: both come from the command line, where
// whatever was pasted in their place is read as a path as soon as it holds a
// slash, which a login, a token's neighbor or a private key does.

package main

import (
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

// shownListenAddr names the address a listener was asked for: a socket by what
// it is and not by its path, and a TCP address as [config.ShownAddress] does.
func shownListenAddr(addr string) string {
	if isUnixSocketAddr(addr) {
		return "(a socket path, not shown)"
	}
	return config.ShownAddress(addr)
}

// shownProxies returns the deployment's trusted proxies as a log line may
// carry them: the ranges they were read as, and unix.
func shownProxies(entries []string) []string {
	proxies := trustedProxiesOf(entries)
	shown := make([]string, 0, len(proxies.prefixes)+1)
	for _, prefix := range proxies.prefixes {
		shown = append(shown, prefix.String())
	}
	if proxies.unix {
		shown = append(shown, unixPeer)
	}
	return shown
}

// proxyHeaders are the headers a proxy is known to write the client's address
// in. A deployment may name another, which is not shown.
var proxyHeaders = []string{
	"", "X-Real-IP", "X-Forwarded-For", "CF-Connecting-IP", "True-Client-IP", "Fly-Client-IP", "X-Client-IP",
}

// shownProxyHeader names the trusted proxy header when it is one of
// [proxyHeaders], in this server's spelling.
func shownProxyHeader(header string) string {
	for _, known := range proxyHeaders {
		if strings.EqualFold(header, known) {
			return known
		}
	}
	return config.NotShown
}
