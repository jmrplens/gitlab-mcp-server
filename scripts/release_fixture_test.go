// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// release_fixture_test.go holds the release both installers are driven
// against, scripts/install.sh on Linux and macOS and scripts/install.ps1 on
// Windows: a directory of assets served over HTTP on localhost, with the
// redirect GitHub answers /releases/latest with, and faults a case can
// script for one path.

package scripts

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// installLatestTag is the tag /releases/latest redirects to.
const installLatestTag = "v1.2.3"

// installBundlePath is the one asset whose absence an attacker needs, so the
// one whose "missing" and "unreachable" cases must not be confused.
const installBundlePath = "/checksums.txt.sigstore.json"

// installUnset is a value a case gives for a variable it leaves out
// entirely, which is how it reaches the installer's own default for it.
const installUnset = "\x00unset"

// fixtureRelease is a directory of release assets served over HTTP on
// localhost. It also answers /releases/latest with the redirect GitHub
// sends, so the installer's tag resolution can be driven without reaching
// the network.
//
// A fault answers a path with a status instead of the file for its next
// times requests, or for every request when times is negative. That is how
// "the server did not answer" is made to differ from "this asset is not
// published", which is the whole distinction the installer has to draw.
type fixtureRelease struct {
	server   *httptest.Server
	mu       sync.Mutex
	faults   map[string]installFault
	requests map[string]int
}

// installFault is a scripted failure of one path.
type installFault struct {
	status, times int
}

// newFixtureRelease serves dir until the test ends.
func newFixtureRelease(t *testing.T, dir string) *fixtureRelease {
	t.Helper()
	release := &fixtureRelease{faults: map[string]installFault{}, requests: map[string]int{}}
	files := http.FileServer(http.Dir(dir))
	release.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/releases/latest":
			w.Header().Set("Location", "/releases/tag/"+installLatestTag)
			w.WriteHeader(http.StatusFound)
			return
		case strings.HasPrefix(r.URL.Path, "/releases/tag/"):
			w.WriteHeader(http.StatusOK)
			return
		}
		if status, ok := release.fault(r.URL.Path); ok {
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(status)
			return
		}
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(release.server.Close)
	return release
}

// fault counts a request for path and returns the status a fault answers it
// with, if one applies.
func (f *fixtureRelease) fault(path string) (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests[path]++
	entry, ok := f.faults[path]
	if !ok || entry.times == 0 {
		return 0, false
	}
	if entry.times > 0 {
		entry.times--
		f.faults[path] = entry
	}
	return entry.status, true
}

// fail answers path with status for the next times requests, or for every
// request when times is negative.
func (f *fixtureRelease) fail(path string, status, times int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.faults[path] = installFault{status: status, times: times}
}

// count returns how many requests the fixture has seen for path.
func (f *fixtureRelease) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[path]
}

// sha256Hex is the lowercase hex SHA-256 of body, as checksums.txt lists it.
func sha256Hex(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

// releaseArch is the architecture an installer names the asset of this
// machine by.
func releaseArch(goarch string) string {
	if goarch == "amd64" {
		return "amd64"
	}
	return "arm64"
}
