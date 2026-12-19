// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// host_addresses_test.go holds the derivation of the host-facing fixture
// addresses to the URLs a Docker run has to handle: a loopback in every
// spelling, a LAN address, a name that only looks like a loopback, a name
// resolving to loopbacks alone, and a URL no host can be read out of.

package fixture

import (
	"errors"
	"strings"
	"testing"
)

// standInResolver makes lookupHost answer addresses for any name for the
// length of the test, an error when addresses is nil, so a case says what a
// name resolves to rather than inheriting what this machine resolves.
func standInResolver(t *testing.T, addresses []string) {
	t.Helper()
	previous := lookupHost
	t.Cleanup(func() { lookupHost = previous })
	lookupHost = func(string) ([]string, error) {
		if addresses == nil {
			return nil, errors.New("no such host")
		}
		return addresses, nil
	}
}

// TestDeriveHostAddresses_GitLabURLs_DeriveTheSideServicesOnItsHost drives
// the derivation with every URL shape the Docker runs meet and holds each to
// the Bitbucket URL, the registry URL and the bind it gives.
func TestDeriveHostAddresses_GitLabURLs_DeriveTheSideServicesOnItsHost(t *testing.T) {
	cases := []struct {
		name      string
		gitlab    string
		given     HostAddresses
		resolved  []string
		bitbucket string
		registry  string
		bind      string
	}{
		{
			name: "localhost is published on the IPv4 loopback", gitlab: "http://localhost:8929",
			bitbucket: "http://localhost:7990", registry: "http://localhost:5050", bind: "127.0.0.1",
		},
		{
			name: "localhost in capitals is loopback too", gitlab: "http://LOCALHOST:8929",
			bitbucket: "http://LOCALHOST:7990", registry: "http://LOCALHOST:5050", bind: "127.0.0.1",
		},
		{
			name: "the IPv4 loopback address", gitlab: "http://127.0.0.1:8929",
			bitbucket: "http://127.0.0.1:7990", registry: "http://127.0.0.1:5050", bind: "127.0.0.1",
		},
		{
			name: "another IPv4 loopback address is published on itself", gitlab: "http://127.0.0.2:8929",
			bitbucket: "http://127.0.0.2:7990", registry: "http://127.0.0.2:5050", bind: "127.0.0.2",
		},
		{
			name: "a name beginning like a loopback address", gitlab: "http://127.example.org:8929",
			bitbucket: "http://127.example.org:7990", registry: "http://127.example.org:5050", bind: "0.0.0.0",
		},
		{
			name: "a loopback address followed by a domain", gitlab: "http://127.0.0.1.nip.io:8929",
			bitbucket: "http://127.0.0.1.nip.io:7990", registry: "http://127.0.0.1.nip.io:5050", bind: "0.0.0.0",
		},
		{
			name: "a last part too long to be an octet", gitlab: "http://127.0.0.1000:8929",
			bitbucket: "http://127.0.0.1000:7990", registry: "http://127.0.0.1000:5050", bind: "0.0.0.0",
		},
		{
			name: "the IPv6 loopback is published on itself", gitlab: "http://[::1]:8929",
			bitbucket: "http://[::1]:7990", registry: "http://[::1]:5050", bind: "[::1]",
		},
		{
			name: "a LAN address is published on every interface", gitlab: "http://192.168.0.40:8929/",
			bitbucket: "http://192.168.0.40:7990", registry: "http://192.168.0.40:5050", bind: "0.0.0.0",
		},
		{
			name: "a name beginning like localhost", gitlab: "https://localhost.example:8443",
			bitbucket: "http://localhost.example:7990", registry: "http://localhost.example:5050", bind: "0.0.0.0",
		},
		{
			name: "a name resolving to 127.0.1.1", gitlab: "http://gitlab.test:8929", resolved: []string{"127.0.1.1"},
			bitbucket: "http://gitlab.test:7990", registry: "http://gitlab.test:5050", bind: "127.0.1.1",
		},
		{
			name: "a name resolving to ::1 alone", gitlab: "http://gitlab.test:8929", resolved: []string{"::1"},
			bitbucket: "http://gitlab.test:7990", registry: "http://gitlab.test:5050", bind: "[::1]",
		},
		{
			name: "a name resolving to both loopbacks", gitlab: "http://gitlab.test:8929", resolved: []string{"::1", "127.0.0.1", "127.0.0.2"},
			bitbucket: "http://gitlab.test:7990", registry: "http://gitlab.test:5050", bind: "127.0.0.1",
		},
		{
			name: "a name resolving to a LAN address", gitlab: "http://truenas:8929", resolved: []string{"192.168.0.40"},
			bitbucket: "http://truenas:7990", registry: "http://truenas:5050", bind: "0.0.0.0",
		},
		{
			name: "a name resolving to a loopback and a LAN address", gitlab: "http://truenas:8929", resolved: []string{"127.0.0.1", "192.168.0.40"},
			bitbucket: "http://truenas:7990", registry: "http://truenas:5050", bind: "0.0.0.0",
		},
		{
			name: "a name resolving to no address", gitlab: "http://truenas:8929", resolved: []string{},
			bitbucket: "http://truenas:7990", registry: "http://truenas:5050", bind: "0.0.0.0",
		},
		{
			name: "a name nothing resolves", gitlab: "http://truenas:8929",
			bitbucket: "http://truenas:7990", registry: "http://truenas:5050", bind: "0.0.0.0",
		},
		{
			name: "a Bitbucket URL set by hand moves the bind with it", gitlab: "http://192.168.0.40:8929",
			given:     HostAddresses{BitbucketURL: "http://[::1]:7990"},
			bitbucket: "http://[::1]:7990", registry: "http://192.168.0.40:5050", bind: "[::1]",
		},
		{
			name: "values set by hand are kept", gitlab: "http://localhost:8929",
			given:     HostAddresses{BitbucketURL: "http://bitbucket.example:7990", RegistryURL: "http://registry.example:5050", BitbucketBind: "10.0.0.5"},
			bitbucket: "http://bitbucket.example:7990", registry: "http://registry.example:5050", bind: "10.0.0.5",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			standInResolver(t, tc.resolved)
			got := DeriveHostAddresses(tc.gitlab, tc.given)
			if got.BitbucketURL != tc.bitbucket || got.RegistryURL != tc.registry || got.BitbucketBind != tc.bind {
				t.Errorf("DeriveHostAddresses(%q) = %+v, want Bitbucket %q, registry %q, bind %q", tc.gitlab, got, tc.bitbucket, tc.registry, tc.bind)
			}
			if got.Warning != "" {
				t.Errorf("a derived address carried the warning %q", got.Warning)
			}
		})
	}
}

// TestDeriveHostAddresses_NoHost_KeepsTheLoopbackDefaultsAndSaysSo checks
// that a URL no host can be read out of, a bare word or a port that is not a
// number, leaves Bitbucket on the loopback with a warning naming the URL and
// the registry to the compose file.
func TestDeriveHostAddresses_NoHost_KeepsTheLoopbackDefaultsAndSaysSo(t *testing.T) {
	for _, gitlab := range []string{"gitlab", "http://gitlab.example:89x29"} {
		t.Run(gitlab, func(t *testing.T) {
			got := DeriveHostAddresses(gitlab, HostAddresses{})
			if got.BitbucketURL != "http://localhost:7990" || got.RegistryURL != "" || got.BitbucketBind != "127.0.0.1" {
				t.Errorf("DeriveHostAddresses(%q) = %+v, want the loopback defaults and no registry", gitlab, got)
			}
			if !strings.Contains(got.Warning, "no host can be read out of E2E_DOCKER_GITLAB_URL="+gitlab) {
				t.Errorf("the warning %q does not name the URL", got.Warning)
			}
		})
	}
}

// TestBitbucketBind_NoHost_IsEveryInterface checks the one bind no host
// decides: a URL nothing can be read out of is published on 0.0.0.0.
func TestBitbucketBind_NoHost_IsEveryInterface(t *testing.T) {
	if got := BitbucketBind("not a url"); got != "0.0.0.0" {
		t.Errorf("BitbucketBind(not a url) = %q, want 0.0.0.0", got)
	}
}

// TestLookupHost_Localhost_AnswersLoopbacksAlone asks this machine's own
// resolver, through the one name every resolver answers, and holds it to
// answering loopbacks, each once, which is what makes a localhost-like name
// published on a loopback rather than on every interface.
func TestLookupHost_Localhost_AnswersLoopbacksAlone(t *testing.T) {
	addresses, err := lookupHost("localhost")
	if err != nil || len(addresses) == 0 {
		t.Skipf("this machine resolves localhost to nothing (%v)", err)
	}
	seen := map[string]bool{}
	for _, address := range addresses {
		if address != "::1" && !strings.HasPrefix(address, "127.") {
			t.Errorf("localhost resolved to %q, which is no loopback", address)
		}
		if seen[address] {
			t.Errorf("localhost resolved to %q twice", address)
		}
		seen[address] = true
	}
	if got := resolvedLoopbackBind("localhost"); got == "0.0.0.0" {
		t.Errorf("resolvedLoopbackBind(localhost) = %q, want a loopback", got)
	}
}
