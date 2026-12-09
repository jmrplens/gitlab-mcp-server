// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

// install_sh_test.go tests scripts/install.sh against a local fixture
// release.
//
// The installer downloads a binary and a checksums.txt from the same GitHub
// release and compares hashes. That is fail-closed and correct against
// corruption, and worth nothing against a principal who can replace release
// assets: releases are mutable, so both files get replaced together and the
// comparison still passes. Every release publishes a keyless cosign
// signature over checksums.txt, which the installer used to ignore entirely.
//
// These cases drive the real script over HTTP against a directory of fixture
// files served by net/http/httptest, with a curated PATH so the presence or
// absence of cosign and gh is part of the case rather than a property of the
// machine.

package scripts

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// installBaseTools are everything install.sh reaches for, minus the
// signature tools, which each case decides about. A curated PATH is the
// point: otherwise "no cosign installed" means "no cosign on this developer's
// machine today".
var installBaseTools = []string{
	"sh", "uname", "tr", "curl", "wget", "sha256sum", "shasum", "mktemp",
	"grep", "cut", "rm", "mkdir", "install", "cp", "chmod", "cat", "printf",
	"sed", "tail", "sleep",
}

// installLatestTag is the tag /releases/latest redirects to.
const installLatestTag = "v1.2.3"

// installBundlePath is the one asset whose absence an attacker needs, so the
// one whose "missing" and "unreachable" cases must not be confused.
const installBundlePath = "/checksums.txt.sigstore.json"

// installUnset is a value run gives for a variable it leaves out entirely,
// which is how a case reaches the script's own default for it.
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

// installTree is one scratch machine: the release, the curated PATH and the
// target directory.
type installTree struct {
	work, releaseDir, bin, installDir, asset string
	payload                                  string
	release                                  *fixtureRelease
}

// newInstallTree writes the release binary and links the base tools.
func newInstallTree(t *testing.T) *installTree {
	t.Helper()
	requireTool(t, "sh")
	work := t.TempDir()
	arch := "arm64"
	if runtime.GOARCH == "amd64" {
		arch = "amd64"
	}
	tree := &installTree{
		work:       work,
		releaseDir: filepath.Join(work, "release"),
		bin:        filepath.Join(work, "bin"),
		installDir: filepath.Join(work, "target"),
		asset:      "gitlab-mcp-server-linux-" + arch,
		payload:    "\x7fELF" + strings.Repeat("fixture binary", 32),
	}
	writeFile(t, filepath.Join(tree.releaseDir, tree.asset), tree.payload, 0o644)
	if err := os.MkdirAll(tree.bin, 0o750); err != nil {
		t.Fatalf("creating %s: %v", tree.bin, err)
	}
	for _, tool := range installBaseTools {
		if found, err := exec.LookPath(tool); err == nil {
			if err = os.Symlink(found, filepath.Join(tree.bin, tool)); err != nil {
				t.Fatalf("linking %s: %v", tool, err)
			}
		}
	}
	tree.release = newFixtureRelease(t, tree.releaseDir)
	return tree
}

// writeChecksums writes a checksums.txt listing the binary with digest, or
// with its own digest when digest is empty.
func (i *installTree) writeChecksums(t *testing.T, digest string) {
	t.Helper()
	if digest == "" {
		sum := sha256.Sum256([]byte(i.payload))
		digest = hex.EncodeToString(sum[:])
	}
	writeFile(t, filepath.Join(i.releaseDir, "checksums.txt"), digest+"  "+i.asset+"\n", 0o644)
}

// writeBundle publishes the signature bundle.
func (i *installTree) writeBundle(t *testing.T) {
	t.Helper()
	writeFile(t, filepath.Join(i.releaseDir, "checksums.txt.sigstore.json"), "{\"fixture\": true}\n", 0o644)
}

// fakeTool puts on PATH a tool that reports its call and exits with code.
func (i *installTree) fakeTool(t *testing.T, name string, code int) {
	t.Helper()
	writeFile(t, filepath.Join(i.bin, name), fmt.Sprintf("#!/bin/sh\necho \"%s fixture invoked: $*\" >&2\nexit %d\n", name, code), 0o755)
}

// fakeGH puts on PATH a gh whose two subcommands answer independently. The
// installer asks `gh auth status` before it trusts `gh attestation verify`'s
// verdict, so a stand-in that returns one code for everything cannot express
// the case that matters: a gh that can reach GitHub and says no.
func (i *installTree) fakeGH(t *testing.T, authExit, verifyExit int) {
	t.Helper()
	writeFile(t, filepath.Join(i.bin, "gh"), fmt.Sprintf("#!/bin/sh\n"+
		"echo \"gh fixture invoked: $*\" >&2\n"+
		"case \"$1\" in\n"+
		"auth) exit %d ;;\n"+
		"attestation) exit %d ;;\n"+
		"esac\n"+
		"exit 0\n", authExit, verifyExit), 0o755)
}

// dropTool removes one tool from the curated PATH, to take a different
// branch.
func (i *installTree) dropTool(t *testing.T, name string) {
	t.Helper()
	if err := os.Remove(filepath.Join(i.bin, name)); err != nil && !os.IsNotExist(err) {
		t.Fatalf("removing %s: %v", name, err)
	}
}

// run runs install.sh with env laid over the fixture's environment, a value
// of installUnset leaving the variable out.
func (i *installTree) run(t *testing.T, env map[string]string) result {
	t.Helper()
	set := map[string]string{
		"PATH":             i.bin,
		"HOME":             i.work,
		"INSTALL_DIR":      i.installDir,
		"RELEASE_BASE_URL": i.release.server.URL,
		// The retry behavior under test is about how many attempts are
		// made, not how long they wait, and a real pause would only make
		// the suite slower.
		"FETCH_RETRY_DELAY": "0",
	}
	for name, value := range env {
		if value == installUnset {
			delete(set, name)
			continue
		}
		set[name] = value
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatalf("finding sh: %v", err)
	}
	return run(t, invocation{argv: []string{sh, rootPath(t, "scripts", "install.sh")}, env: pairs(set), dir: i.work})
}

// installed is the path of the installed binary.
func (i *installTree) installed() string {
	return filepath.Join(i.installDir, "gitlab-mcp-server")
}

// assertInstalledAt fails the test unless the fixture binary is at path,
// executable and byte for byte.
func (i *installTree) assertInstalledAt(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("nothing was installed at %s: %v", path, err)
	}
	if info.Mode()&0o100 == 0 {
		t.Errorf("%s is not executable", path)
	}
	if got := readFile(t, path); got != i.payload {
		t.Errorf("%s is not the release binary", path)
	}
}

// assertNotInstalled fails the test if anything was installed.
func (i *installTree) assertNotInstalled(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(i.installed()); err == nil {
		t.Error("the binary was installed")
	}
}

// assertEnds fails the test unless res ended with code (any non-zero status
// when code is -1) and stderr says every one of said.
func assertEnds(t *testing.T, res result, code int, said ...string) {
	t.Helper()
	switch {
	case code == -1 && res.code == 0:
		t.Errorf("exit 0, want a failure: %s", res.stderr)
	case code != -1 && res.code != code:
		t.Errorf("exit %d, want %d: %s", res.code, code, res.stderr)
	}
	for _, s := range said {
		if !strings.Contains(res.stderr, s) {
			t.Errorf("stderr does not say %q: %s", s, res.stderr)
		}
	}
}

// assertNotSaid fails the test if stderr says s.
func assertNotSaid(t *testing.T, res result, s string) {
	t.Helper()
	if strings.Contains(res.stderr, s) {
		t.Errorf("stderr says %q: %s", s, res.stderr)
	}
}

// TestInstall_ChecksumFailure_StillAborts verifies the checksum comparison.
func TestInstall_ChecksumFailure_StillAborts(t *testing.T) {
	t.Run("hash does not match", func(t *testing.T) {
		tree := newInstallTree(t)
		tree.writeChecksums(t, strings.Repeat("0", 64))
		assertEnds(t, tree.run(t, nil), -1, "checksum mismatch")
	})
	t.Run("asset absent from the manifest", func(t *testing.T) {
		tree := newInstallTree(t)
		writeFile(t, filepath.Join(tree.releaseDir, "checksums.txt"), "deadbeef  some-other-asset\n", 0o644)
		assertEnds(t, tree.run(t, nil), -1)
	})
}

// TestInstall_NoSignatureTool_WarnsAndCanBeMadeFatal verifies that without
// cosign or gh the install proceeds, loudly, unless asked not to.
func TestInstall_NoSignatureTool_WarnsAndCanBeMadeFatal(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		code int
		said string
	}{
		{name: "default: warn and install", code: 0, said: "no signature was verified"},
		{name: "REQUIRE_SIGNATURE=1: abort", env: map[string]string{"REQUIRE_SIGNATURE": "1"}, code: 1, said: "REQUIRE_SIGNATURE=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newInstallTree(t)
			tree.writeChecksums(t, "")
			assertEnds(t, tree.run(t, tc.env), tc.code, tc.said)
		})
	}
}

// TestInstall_Cosign_VerifiesTheSigstoreBundle verifies that a bundle is
// fetched and cosign's verdict decides the install.
func TestInstall_Cosign_VerifiesTheSigstoreBundle(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cosignExit int
		code       int
		said       string
	}{
		{name: "cosign accepts", cosignExit: 0, code: 0, said: "signature OK"},
		{name: "cosign rejects", cosignExit: 1, code: 1, said: "failed cosign verification"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newInstallTree(t)
			tree.writeChecksums(t, "")
			tree.writeBundle(t)
			tree.fakeTool(t, "cosign", tc.cosignExit)
			assertEnds(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1"}), tc.code, tc.said, "cosign fixture invoked")
		})
	}
}

// TestInstall_MissingBundleWithAVerifierPresent_Aborts verifies that
// deleting one asset is not a way past the signature check. Every release
// since signing began publishes the bundle, so on a machine that has cosign
// its absence is the tamper signal, not an old release: the principal who
// replaced the binary and checksums.txt together also has to remove the one
// file that would expose them.
func TestInstall_MissingBundleWithAVerifierPresent_Aborts(t *testing.T) {
	tree := newInstallTree(t)
	tree.writeChecksums(t, "")
	tree.fakeTool(t, "cosign", 0)
	assertEnds(t, tree.run(t, nil), -1, "publishes no checksums.txt.sigstore.json", "refusing to install unverified bytes")
	tree.assertNotInstalled(t)
}

// TestInstall_BundleFetch_TellsAnAbsentBundleFromAnUnansweredOne verifies the
// retry: a 404 is the server answering the question, so asking again only
// stalls; a proxy 503 is not "this release has no signature", and is retried
// and reported as a signature that could not be checked, loud by default and
// fatal on request; and a blip that clears is an ordinary verified install.
// Before the distinction existed, any failed bundle download set
// bundle_missing and a machine with cosign aborted unconditionally, saying
// the release was unsigned while doing it.
func TestInstall_BundleFetch_TellsAnAbsentBundleFromAnUnansweredOne(t *testing.T) {
	t.Run("a 404 on the bundle is not retried", func(t *testing.T) {
		tree := newInstallTree(t)
		tree.writeChecksums(t, "")
		tree.fakeTool(t, "cosign", 0)
		assertEnds(t, tree.run(t, map[string]string{"FETCH_ATTEMPTS": "4"}), -1)
		if got := tree.release.count(installBundlePath); got != 1 {
			t.Errorf("the bundle was asked for %d times, want 1", got)
		}
	})
	t.Run("an unanswered bundle is retried and does not abort", func(t *testing.T) {
		tree := newInstallTree(t)
		tree.writeChecksums(t, "")
		tree.writeBundle(t)
		tree.fakeTool(t, "cosign", 0)
		tree.release.fail(installBundlePath, http.StatusServiceUnavailable, -1)
		res := tree.run(t, map[string]string{"FETCH_ATTEMPTS": "3"})
		assertEnds(t, res, 0, "could not be fetched after 3 attempts", "whether this release is signed is unknown")
		assertNotSaid(t, res, "publishes no checksums.txt.sigstore.json")
		if got := tree.release.count(installBundlePath); got != 3 {
			t.Errorf("the bundle was asked for %d times, want every attempt spent", got)
		}
		tree.assertInstalledAt(t, tree.installed())
	})
	t.Run("an unanswered bundle is fatal when a signature is required", func(t *testing.T) {
		tree := newInstallTree(t)
		tree.writeChecksums(t, "")
		tree.writeBundle(t)
		tree.fakeTool(t, "cosign", 0)
		tree.release.fail(installBundlePath, http.StatusServiceUnavailable, -1)
		assertEnds(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1", "FETCH_ATTEMPTS": "2"}), -1,
			"the signature could not be fetched", "REQUIRE_SIGNATURE=1")
	})
	t.Run("a blip that clears still verifies the signature", func(t *testing.T) {
		tree := newInstallTree(t)
		tree.writeChecksums(t, "")
		tree.writeBundle(t)
		tree.fakeTool(t, "cosign", 0)
		tree.release.fail(installBundlePath, http.StatusBadGateway, 2)
		assertEnds(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1", "FETCH_ATTEMPTS": "3"}), 0, "signature OK")
		if got := tree.release.count(installBundlePath); got != 3 {
			t.Errorf("the bundle was asked for %d times, want 3", got)
		}
	})
}

// TestInstall_BinaryFetch_RetriesABlipAndNotAnAbsentAsset verifies that
// nothing about the retry is specific to the bundle, and that a 404 on the
// binary is a fact about the release, not the network.
func TestInstall_BinaryFetch_RetriesABlipAndNotAnAbsentAsset(t *testing.T) {
	t.Run("a transient binary download is retried", func(t *testing.T) {
		tree := newInstallTree(t)
		tree.writeChecksums(t, "")
		tree.writeBundle(t)
		tree.fakeTool(t, "cosign", 0)
		tree.release.fail("/"+tree.asset, http.StatusServiceUnavailable, 1)
		assertEnds(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1", "FETCH_ATTEMPTS": "3"}), 0)
		if got := tree.release.count("/" + tree.asset); got != 2 {
			t.Errorf("the binary was asked for %d times, want 2", got)
		}
	})
	t.Run("an asset the release does not have fails at once", func(t *testing.T) {
		tree := newInstallTree(t)
		if err := os.Remove(filepath.Join(tree.releaseDir, tree.asset)); err != nil {
			t.Fatalf("removing the binary: %v", err)
		}
		tree.writeChecksums(t, "")
		assertEnds(t, tree.run(t, map[string]string{"FETCH_ATTEMPTS": "5"}), -1, "publishes no "+tree.asset)
		if got := tree.release.count("/" + tree.asset); got != 1 {
			t.Errorf("the binary was asked for %d times, want 1", got)
		}
	})
}

// TestInstall_Wget_DrawsTheSameDistinctionAsCurl verifies the wget branch.
// curl reports a status with -w; wget has to be read out of its output. Two
// separate parsers mean two chances to get "the server said 404" wrong, and
// the wget one is the branch a developer's machine never takes, so it is
// exercised here rather than assumed.
func TestInstall_Wget_DrawsTheSameDistinctionAsCurl(t *testing.T) {
	requireTool(t, "wget")
	t.Run("a 404 on the bundle is read as absent", func(t *testing.T) {
		tree := newInstallTree(t)
		tree.dropTool(t, "curl")
		tree.writeChecksums(t, "")
		tree.fakeTool(t, "cosign", 0)
		assertEnds(t, tree.run(t, map[string]string{"FETCH_ATTEMPTS": "4"}), -1, "publishes no checksums.txt.sigstore.json")
		if got := tree.release.count(installBundlePath); got != 1 {
			t.Errorf("a 404 was retried: %d requests", got)
		}
	})
	t.Run("a 503 on the bundle is read as unanswered", func(t *testing.T) {
		tree := newInstallTree(t)
		tree.dropTool(t, "curl")
		tree.writeChecksums(t, "")
		tree.fakeTool(t, "cosign", 0)
		tree.writeBundle(t)
		tree.release.fail(installBundlePath, http.StatusServiceUnavailable, -1)
		assertEnds(t, tree.run(t, map[string]string{"FETCH_ATTEMPTS": "2"}), 0, "could not be fetched after 2 attempts")
	})
}

// TestInstall_GHAttestation_DecidesByWhatGHCouldAsk verifies the gh branch.
// A failed attestation is the stronger tamper signal, so it cannot be the
// weaker outcome: a missing bundle already aborts the install, and a gh that
// reached GitHub and found no valid attestation for these bytes says more
// than the absence of an asset. An unauthenticated gh produced no verdict, so
// it gets no weight: it warns, and fails only where a signature is required.
func TestInstall_GHAttestation_DecidesByWhatGHCouldAsk(t *testing.T) {
	t.Run("a failed attestation is fatal", func(t *testing.T) {
		tree := newInstallTree(t)
		tree.writeChecksums(t, "")
		tree.writeBundle(t)
		tree.fakeGH(t, 0, 1)
		assertEnds(t, tree.run(t, nil), -1, "found no valid build-provenance attestation")
		tree.assertNotInstalled(t)
	})
	t.Run("a gh that cannot reach GitHub only warns", func(t *testing.T) {
		tree := newInstallTree(t)
		tree.writeChecksums(t, "")
		tree.writeBundle(t)
		tree.fakeGH(t, 1, 1)
		res := tree.run(t, nil)
		assertEnds(t, res, 0, "cannot reach GitHub")
		assertNotSaid(t, res, "gh fixture invoked: attestation")
		assertEnds(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1"}), -1, "REQUIRE_SIGNATURE=1")
	})
	t.Run("a missing bundle falls back to gh attestation", func(t *testing.T) {
		// gh is tried even when cosign is installed, because the attestation
		// lives in GitHub's store rather than among the release assets, so it
		// is still verifiable when the bundle is the asset that went missing.
		tree := newInstallTree(t)
		tree.writeChecksums(t, "")
		tree.fakeTool(t, "cosign", 0)
		tree.fakeTool(t, "gh", 0)
		assertEnds(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1"}), 0, "attestation OK")
	})
	// With no cosign but a gh CLI, the build-provenance attestation counts.
	// The three outcomes are deliberately not two: gh's exit status alone
	// cannot separate "these bytes are wrong" from "I could not ask GitHub",
	// and only the first deserves to stop an install on its own.
	for _, tc := range []struct {
		name                 string
		authExit, verifyExit int
		code                 int
		said                 string
	}{
		{name: "gh verifies", code: 0, said: "attestation OK"},
		{name: "gh reached GitHub and said no", verifyExit: 1, code: 1, said: "found no valid build-provenance attestation"},
		{name: "gh could not ask", authExit: 1, code: 1, said: "REQUIRE_SIGNATURE=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newInstallTree(t)
			tree.writeChecksums(t, "")
			tree.fakeGH(t, tc.authExit, tc.verifyExit)
			assertEnds(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1"}), tc.code, tc.said)
		})
	}
}

// TestInstall_ContradictorySwitches_AreRefused verifies that
// ALLOW_UNVERIFIED=1 no longer wins over REQUIRE_SIGNATURE=1 in silence.
func TestInstall_ContradictorySwitches_AreRefused(t *testing.T) {
	tree := newInstallTree(t)
	tree.writeChecksums(t, "")
	assertEnds(t, tree.run(t, map[string]string{"ALLOW_UNVERIFIED": "1", "REQUIRE_SIGNATURE": "1"}), -1, "contradict each other")
}

// TestInstall_SignatureIdentity_NamesTheReleaseBeingInstalled verifies the
// identity cosign checks. The asset names carry no version, so an unpinned
// identity accepts a rollback: an older release's consistent binary,
// checksums and bundle satisfy the `latest` regexp. Resolving
// /releases/latest to its tag first is what makes cosign check the version
// actually being installed.
func TestInstall_SignatureIdentity_NamesTheReleaseBeingInstalled(t *testing.T) {
	const workflow = "https://github.com/jmrplens/gitlab-mcp-server/.github/workflows/release.yml"
	for _, tc := range []struct {
		name   string
		env    func(tree *installTree) map[string]string
		wanted string
	}{
		{
			name: "latest resolves to a tag",
			env: func(tree *installTree) map[string]string {
				return map[string]string{"RELEASE_LATEST_URL": tree.release.server.URL + "/releases/latest"}
			},
			wanted: "--certificate-identity " + workflow + "@refs/tags/" + installLatestTag,
		},
		{
			name:   "an explicit version pins itself",
			env:    func(*installTree) map[string]string { return map[string]string{"VERSION": "v9.9.9"} },
			wanted: "--certificate-identity " + workflow + "@refs/tags/v9.9.9",
		},
		{
			name:   "an unresolvable latest keeps the regexp",
			env:    func(*installTree) map[string]string { return map[string]string{} },
			wanted: "--certificate-identity-regexp",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newInstallTree(t)
			tree.writeChecksums(t, "")
			tree.writeBundle(t)
			tree.fakeTool(t, "cosign", 0)
			env := tc.env(tree)
			env["REQUIRE_SIGNATURE"] = "1"
			assertEnds(t, tree.run(t, env), 0, tc.wanted)
		})
	}
}

// TestInstall_VerifiedInstall_LandsTheBinary verifies the happy path: the
// binary, executable, at INSTALL_DIR.
func TestInstall_VerifiedInstall_LandsTheBinary(t *testing.T) {
	tree := newInstallTree(t)
	tree.writeChecksums(t, "")
	tree.writeBundle(t)
	tree.fakeTool(t, "cosign", 0)
	assertEnds(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1"}), 0)
	tree.assertInstalledAt(t, tree.installed())
}

// TestInstall_DestDir_StagesTheInstallUnderIt verifies DESTDIR, which is
// prepended to the target directory with nothing landing outside it. That is
// the convention GNU make and every package build follow: a packager stages
// the files under a scratch root and copies the tree into place later, so the
// install must not touch INSTALL_DIR itself, and whether INSTALL_DIR is on
// this machine's PATH says nothing about the system the tree is copied to.
func TestInstall_DestDir_StagesTheInstallUnderIt(t *testing.T) {
	for _, tc := range []struct {
		name, suffix string
	}{
		{name: "plain"},
		{name: "with a trailing slash", suffix: "/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newInstallTree(t)
			tree.writeChecksums(t, "")
			stage := filepath.Join(tree.work, "stage")
			staged := stage + tree.installDir + "/gitlab-mcp-server"
			res := tree.run(t, map[string]string{"DESTDIR": stage + tc.suffix})
			assertEnds(t, res, 0, "installed "+staged, "staged under DESTDIR for "+tree.installDir+"/gitlab-mcp-server")
			assertNotSaid(t, res, "is not on your PATH")
			tree.assertInstalledAt(t, staged)
			if _, err := os.Stat(tree.installDir); err == nil {
				t.Error("the install wrote outside DESTDIR")
			}
		})
	}
	t.Run("the default install dir is prefixed too", func(t *testing.T) {
		// With INSTALL_DIR left alone, the staged path is
		// DESTDIR$HOME/.local/bin.
		tree := newInstallTree(t)
		tree.writeChecksums(t, "")
		stage := filepath.Join(tree.work, "stage")
		assertEnds(t, tree.run(t, map[string]string{"DESTDIR": stage, "INSTALL_DIR": installUnset}), 0)
		tree.assertInstalledAt(t, stage+tree.work+"/.local/bin/gitlab-mcp-server")
		if _, err := os.Stat(filepath.Join(tree.work, ".local")); err == nil {
			t.Error("the install wrote outside DESTDIR")
		}
	})
	t.Run("DESTDIR of the root installs in INSTALL_DIR itself", func(t *testing.T) {
		// DESTDIR=/ is the root, not a second slash in front of
		// INSTALL_DIR. The script drops one trailing slash, so the file lands
		// at INSTALL_DIR and is reported there. DESTDIR is still set, so the
		// install is a staged one and prints no PATH advice.
		tree := newInstallTree(t)
		tree.writeChecksums(t, "")
		res := tree.run(t, map[string]string{"DESTDIR": "/"})
		assertEnds(t, res, 0, "installed "+tree.installed()+"\n", "staged under DESTDIR for "+tree.installed())
		assertNotSaid(t, res, "is not on your PATH")
		tree.assertInstalledAt(t, tree.installed())
	})
	t.Run("a relative INSTALL_DIR is refused before anything is downloaded", func(t *testing.T) {
		// DESTDIR prefixes an absolute path; joined to a relative one it
		// names neither. A packaging mistake costs no request and leaves no
		// file behind.
		tree := newInstallTree(t)
		tree.writeChecksums(t, "")
		stage := filepath.Join(tree.work, "stage")
		assertEnds(t, tree.run(t, map[string]string{"DESTDIR": stage, "INSTALL_DIR": "relative/bin"}), -1,
			"INSTALL_DIR must be an absolute path when DESTDIR is set")
		if _, err := os.Stat(stage); err == nil {
			t.Error("a refused install created the staging root")
		}
		if got := tree.release.count("/" + tree.asset); got != 0 {
			t.Error("the refused install still downloaded the binary")
		}
	})
}

// TestInstall_WithoutDestDir_InstallsInInstallDirAndNamesThePath verifies
// that an unset or empty DESTDIR is the ordinary install, PATH advice
// included.
func TestInstall_WithoutDestDir_InstallsInInstallDirAndNamesThePath(t *testing.T) {
	for _, tc := range []struct {
		name, destdir string
	}{
		{name: "unset", destdir: installUnset},
		{name: "empty", destdir: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newInstallTree(t)
			tree.writeChecksums(t, "")
			res := tree.run(t, map[string]string{"DESTDIR": tc.destdir})
			assertEnds(t, res, 0, "installed "+tree.installDir+"/gitlab-mcp-server", "NOTE: "+tree.installDir+" is not on your PATH")
			assertNotSaid(t, res, "staged under DESTDIR")
			tree.assertInstalledAt(t, tree.installed())
		})
	}
}
