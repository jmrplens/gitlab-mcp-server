// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// host_addresses.go answers where the Docker fixture's side services are
// reached from the machine that drives the run, read off the address GitLab
// is reached at. network.go beside it answers the other question, where
// things are inside the compose network.
//
// Bitbucket and the registry run beside GitLab, so they are reached on the
// same host. A fixed localhost default sent a remote run's provisioning to
// this machine, where nothing listens, and the import test then skipped: the
// run passed and the coverage record came out one action short with nothing
// saying why.

package fixture

import (
	"net"
	"regexp"
	"strings"
)

// The ports the compose file publishes the two side services on, whatever
// port GitLab's own URL names.
const (
	bitbucketHostPort = "7990"
	registryHostPort  = "5050"
)

// HostAddresses are where the orchestrator of a Docker run reaches the
// Bitbucket fixture and the registry, and the address the compose file
// publishes Bitbucket's port on.
type HostAddresses struct {
	// BitbucketURL is the Bitbucket fixture's address from this machine.
	BitbucketURL string
	// RegistryURL is the registry's external address, empty when no host
	// can be read out of the GitLab URL, which leaves the compose file's own
	// default in force.
	RegistryURL string
	// BitbucketBind is the address the Bitbucket port is published on.
	BitbucketBind string
	// Warning says why Bitbucket is looked for on the loopback when the
	// GitLab URL names no host, and is empty otherwise.
	Warning string
}

// lookupHost resolves a name on this machine, the system resolver and
// /etc/hosts included. It is a variable so a test can say what a name
// resolves to rather than inherit what the machine running it resolves.
var lookupHost = net.LookupHost

// DeriveHostAddresses fills in each address of given that is empty from the
// GitLab URL, and keeps the ones the caller set.
//
// The host is read off the GitLab URL whatever else it carries. The compose
// file publishes GitLab on port 8929 and on no other, so a URL naming another
// port, or none, is a proxy or a tunnel in front of that host, and a trailing
// slash or a path names the same host too. The scheme is not carried over:
// Bitbucket answers plain HTTP on 7990 and the registry on 5050 whatever
// terminates TLS in front of GitLab. A URL no host can be read out of keeps
// the loopback default for Bitbucket and says so in Warning, rather than stop
// a run that may not start it at all, and leaves the registry's to the
// compose file.
//
// The bind is chosen from the Bitbucket URL, the derived one or one set by
// hand, by [BitbucketBind].
func DeriveHostAddresses(gitlabURL string, given HostAddresses) HostAddresses {
	derived := given
	host := URLHost(gitlabURL)
	if derived.BitbucketURL == "" {
		if host != "" {
			derived.BitbucketURL = "http://" + host + ":" + bitbucketHostPort
		} else {
			derived.BitbucketURL = "http://localhost:" + bitbucketHostPort
			derived.Warning = "no host can be read out of E2E_DOCKER_GITLAB_URL=" + gitlabURL + "; Bitbucket is looked for at " +
				derived.BitbucketURL + ", so set E2E_DOCKER_BITBUCKET_URL if it runs elsewhere"
		}
	}
	if derived.RegistryURL == "" && host != "" {
		derived.RegistryURL = "http://" + host + ":" + registryHostPort
	}
	if derived.BitbucketBind == "" {
		derived.BitbucketBind = BitbucketBind(derived.BitbucketURL)
	}
	return derived
}

// urlHostPattern reads the host out of a URL, an IPv6 literal with its
// brackets, whatever port, path, query or fragment follows it. A port that is
// not a number leaves no host to read.
var urlHostPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://([^\]/?#:\[]+|\[[^\]/?#]*\])(:[0-9]*)?([/?#].*)?$`)

// ipv4LoopbackPattern is a dotted IPv4 literal in 127.0.0.0/8. A name that
// merely begins with 127. is a name like any other.
var ipv4LoopbackPattern = regexp.MustCompile(`^127\.\d{1,3}\.\d{1,3}\.\d{1,3}$`)

// URLHost returns the host a URL names, an IPv6 literal with its brackets,
// and the empty string for a string no host can be read out of.
func URLHost(raw string) string {
	match := urlHostPattern.FindStringSubmatch(raw)
	if match == nil {
		return ""
	}
	return match[1]
}

// BitbucketBind returns the address the Bitbucket port is published on for a
// Bitbucket URL: the loopback the URL names when it names one, and 0.0.0.0
// otherwise, since the provisioning on this machine has to reach a remote
// container's port and a remote loopback is out of its reach. A URL naming
// this machine by its LAN address is published on 0.0.0.0 too.
//
// The loopback is the one the URL names because provisioning dials that
// address and no other, and a port published on one loopback address refuses
// a connection to another: a 127.x.y.z address is published on itself, so
// 127.0.0.2 is not published on 127.0.0.1, and [::1] is published on [::1].
// localhost names no address and is published on 127.0.0.1, which a localhost
// URL reaches whichever address the name resolves to first. A host name is
// matched without regard to case, as a resolver matches it.
//
// Any other name is resolved on this machine, since that is where it is
// dialed from: a name every address of which is a loopback, a hostname the
// resolver maps to 127.0.1.1 or an /etc/hosts alias of 127.0.0.1, is
// published on that loopback, its first IPv4 one when it has one and [::1]
// otherwise, rather than on every interface of a machine that nothing else
// needs to reach it from. A name that also resolves to another address, to
// none, or that cannot be looked up here is published on 0.0.0.0.
func BitbucketBind(bitbucketURL string) string {
	host := URLHost(bitbucketURL)
	switch {
	case strings.EqualFold(host, "localhost"):
		return "127.0.0.1"
	case host == "[::1]":
		return host
	case ipv4LoopbackPattern.MatchString(host):
		return host
	case host != "":
		return resolvedLoopbackBind(host)
	default:
		return "0.0.0.0"
	}
}

// resolvedLoopbackBind returns the loopback a host name is published on when
// every address it resolves to here is a loopback, and 0.0.0.0 otherwise.
func resolvedLoopbackBind(host string) string {
	addresses, err := lookupHost(host)
	if err != nil {
		return "0.0.0.0"
	}
	ipv4, ipv6 := "", false
	for _, address := range addresses {
		switch {
		case ipv4LoopbackPattern.MatchString(address):
			if ipv4 == "" {
				ipv4 = address
			}
		case address == "::1":
			ipv6 = true
		default:
			return "0.0.0.0"
		}
	}
	switch {
	case ipv4 != "":
		return ipv4
	case ipv6:
		return "[::1]"
	default:
		return "0.0.0.0"
	}
}
