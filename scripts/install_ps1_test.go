// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build windows

// install_ps1_test.go tests scripts/install.ps1, the Windows installer, under
// pwsh against the same fixture release the install.sh suite serves.
//
// The installer makes the decisions install.sh makes, in PowerShell: the
// checksum is mandatory, a cosign signature or a gh attestation is checked
// when either tool is present, an absent signature bundle is told from one
// the server did not answer for, and REQUIRE_SIGNATURE=1 turns every
// "nothing could be checked" into a refusal. These cases hold it to each of
// them, with stand-ins for cosign and gh copied onto a PATH that holds
// nothing else of the machine's, so a runner's own gh cannot answer for
// them.
//
// The script is run through a small wrapper that prints an exception's
// message alone: pwsh renders an uncaught error with the source line and
// wraps it at the console's width, which is not what a person reads from
// the installer and not something a case can match a sentence in.

package scripts

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// ps1Wrapper runs the installer it is given and turns an exception it throws
// into its message on stderr and exit status 1.
const ps1Wrapper = `$ErrorActionPreference = 'Stop'
if (Get-Variable -Name PSStyle -ErrorAction SilentlyContinue) { $PSStyle.OutputRendering = 'PlainText' }
try {
    & $args[0]
}
catch {
    [Console]::Error.WriteLine($_.Exception.Message)
    exit 1
}
exit 0
`

// ps1Variables are the variables install.ps1 reads, which a case sets or
// leaves out and the machine's environment never supplies.
var ps1Variables = []string{
	"VERSION", "INSTALL_DIR", "REPO", "REQUIRE_SIGNATURE", "ALLOW_UNVERIFIED",
	"FETCH_ATTEMPTS", "FETCH_RETRY_DELAY", "RELEASE_BASE_URL", "RELEASE_LATEST_URL", "NO_MODIFY_PATH",
	"PROCESSOR_ARCHITECTURE", "PROCESSOR_ARCHITEW6432",
}

// ansiEscape matches the color sequences a host may still write.
var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;]*m")

func init() {
	standins["ps1-tool"] = ps1Tool
	standins["ps1-gh"] = ps1GH
}

// ps1Tool reports its call on stderr and exits with the code its
// configuration names after the tool's name.
func ps1Tool(config string, args []string) int {
	name, codeText, _ := strings.Cut(config, "\t")
	fmt.Fprintf(os.Stderr, "%s fixture invoked: %s\n", name, strings.Join(args, " "))
	code, err := strconv.Atoi(codeText)
	if err != nil {
		return 2
	}
	return code
}

// ps1GH stands in for gh, whose two subcommands answer independently: the
// installer asks gh auth status before it trusts gh attestation verify, so a
// stand-in that returns one code for everything cannot express a gh that can
// reach GitHub and says no.
func ps1GH(config string, args []string) int {
	authText, verifyText, _ := strings.Cut(config, "\t")
	fmt.Fprintf(os.Stderr, "gh fixture invoked: %s\n", strings.Join(args, " "))
	answer := "0"
	switch {
	case len(args) > 0 && args[0] == "auth":
		answer = authText
	case len(args) > 0 && args[0] == "attestation":
		answer = verifyText
	}
	code, err := strconv.Atoi(answer)
	if err != nil {
		return 2
	}
	return code
}

// ps1Tree is one scratch machine for install.ps1: the release, the PATH the
// stand-ins go on, the target directory, and the architecture the release
// holds a binary for, which is the one the installer is told the processor
// has.
type ps1Tree struct {
	work, releaseDir, bin, installDir, arch, asset, wrapper string
	payload                                                 string
	release                                                 *fixtureRelease
}

// newPS1Tree is newPS1TreeFor for the architecture the tests are built for.
func newPS1Tree(t *testing.T) *ps1Tree {
	t.Helper()
	return newPS1TreeFor(t, releaseArch(runtime.GOARCH))
}

// newPS1TreeFor writes the release binary for arch and the wrapper.
func newPS1TreeFor(t *testing.T, arch string) *ps1Tree {
	t.Helper()
	requireTool(t, "pwsh")
	work := t.TempDir()
	tree := &ps1Tree{
		work:       work,
		releaseDir: filepath.Join(work, "release"),
		bin:        filepath.Join(work, "bin"),
		installDir: filepath.Join(work, "target"),
		arch:       arch,
		asset:      "gitlab-mcp-server-windows-" + arch + ".exe",
		wrapper:    filepath.Join(work, "run.ps1"),
		payload:    "MZ" + strings.Repeat("fixture windows binary", 32),
	}
	writeFile(t, filepath.Join(tree.releaseDir, tree.asset), tree.payload, 0o644)
	writeFile(t, tree.wrapper, ps1Wrapper, 0o644)
	if err := os.MkdirAll(tree.bin, 0o750); err != nil {
		t.Fatalf("creating %s: %v", tree.bin, err)
	}
	tree.release = newFixtureRelease(t, tree.releaseDir)
	return tree
}

// writeChecksums writes a checksums.txt listing the binary with digest, or
// with its own digest when digest is empty.
func (p *ps1Tree) writeChecksums(t *testing.T, digest string) {
	t.Helper()
	if digest == "" {
		digest = sha256Hex(p.payload)
	}
	writeFile(t, filepath.Join(p.releaseDir, "checksums.txt"), digest+"  "+p.asset+"\n", 0o644)
}

// writeBundle publishes the signature bundle.
func (p *ps1Tree) writeBundle(t *testing.T) {
	t.Helper()
	writeFile(t, filepath.Join(p.releaseDir, "checksums.txt.sigstore.json"), "{\"fixture\": true}\n", 0o644)
}

// fakeTool puts on PATH a tool that reports its call and exits with code.
func (p *ps1Tree) fakeTool(t *testing.T, name string, code int) {
	t.Helper()
	copyStandin(t, filepath.Join(p.bin, name+".exe"), "ps1-tool", name+"\t"+strconv.Itoa(code))
}

// fakeGH puts on PATH a gh whose two subcommands answer independently.
func (p *ps1Tree) fakeGH(t *testing.T, authExit, verifyExit int) {
	t.Helper()
	copyStandin(t, filepath.Join(p.bin, "gh.exe"), "ps1-gh", strconv.Itoa(authExit)+"\t"+strconv.Itoa(verifyExit))
}

// env is the environment install.ps1 runs with: this process's, with the
// installer's own variables taken out, env laid over it, a value of
// installUnset leaving the variable out, and a PATH that holds the
// stand-ins and the system directory alone. The processor is the tree's
// rather than the machine's: an amd64 toolchain on ARM64 Windows would
// otherwise write the amd64 asset for an installer that asks for the arm64
// one.
func (p *ps1Tree) env(env map[string]string) []string {
	set := map[string]string{
		"PATH":                   p.bin + string(os.PathListSeparator) + filepath.Join(os.Getenv("SystemRoot"), "System32"),
		"INSTALL_DIR":            p.installDir,
		"RELEASE_BASE_URL":       p.release.server.URL,
		"FETCH_RETRY_DELAY":      "0",
		"NO_MODIFY_PATH":         "1",
		"NO_COLOR":               "1",
		"PROCESSOR_ARCHITECTURE": strings.ToUpper(p.arch),
	}
	for name, value := range env {
		if value == installUnset {
			delete(set, name)
			continue
		}
		set[name] = value
	}
	return environ(set, func(name string) bool {
		for _, variable := range ps1Variables {
			if strings.EqualFold(name, variable) {
				return true
			}
		}
		return false
	})
}

// run runs install.ps1 through the wrapper.
func (p *ps1Tree) run(t *testing.T, env map[string]string) result {
	t.Helper()
	pwsh := requireTool(t, "pwsh")
	argv := []string{pwsh, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", p.wrapper, rootPath(t, "scripts", "install.ps1")}
	res := run(t, invocation{argv: argv, env: p.env(env), dir: p.work})
	res.stdout = ansiEscape.ReplaceAllString(strings.ReplaceAll(res.stdout, "\r\n", "\n"), "")
	res.stderr = ansiEscape.ReplaceAllString(strings.ReplaceAll(res.stderr, "\r\n", "\n"), "")
	return res
}

// installed is the path of the installed binary.
func (p *ps1Tree) installed() string {
	return filepath.Join(p.installDir, "gitlab-mcp-server.exe")
}

// assertInstalled fails the test unless the fixture binary is installed,
// byte for byte.
func (p *ps1Tree) assertInstalled(t *testing.T) {
	t.Helper()
	if got := readFile(t, p.installed()); got != p.payload {
		t.Errorf("%s is not the release binary", p.installed())
	}
}

// assertNotInstalled fails the test if anything was installed.
func (p *ps1Tree) assertNotInstalled(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(p.installed()); err == nil {
		t.Error("the binary was installed")
	}
}

// assertPS1Ends fails the test unless res ended with code (any non-zero
// status when code is -1) and what the installer printed says every one of
// said. The installer reports progress with Write-Host, on stdout, and a
// refusal as an exception, on stderr, so both are read.
func assertPS1Ends(t *testing.T, res result, code int, said ...string) {
	t.Helper()
	switch {
	case code == -1 && res.code == 0:
		t.Errorf("exit 0, want a failure: %s", res.output())
	case code != -1 && res.code != code:
		t.Errorf("exit %d, want %d: %s", res.code, code, res.output())
	}
	for _, s := range said {
		if !strings.Contains(res.output(), s) {
			t.Errorf("the installer does not say %q: %s", s, res.output())
		}
	}
}

// assertPS1NotSaid fails the test if the installer says s.
func assertPS1NotSaid(t *testing.T, res result, s string) {
	t.Helper()
	if strings.Contains(res.output(), s) {
		t.Errorf("the installer says %q: %s", s, res.output())
	}
}

// TestInstallPS1_Processor_DecidesTheAsset verifies which binary the
// installer asks for: the one PROCESSOR_ARCHITECTURE names, unless
// PROCESSOR_ARCHITEW6432 names the system's own, as it does for a 32-bit
// PowerShell. The release of each case holds that one binary alone, so an
// installer that asked for the other would find it missing.
func TestInstallPS1_Processor_DecidesTheAsset(t *testing.T) {
	for _, tc := range []struct {
		name, arch string
		env        map[string]string
	}{
		{name: "AMD64", arch: "amd64", env: map[string]string{"PROCESSOR_ARCHITECTURE": "AMD64"}},
		{name: "ARM64", arch: "arm64", env: map[string]string{"PROCESSOR_ARCHITECTURE": "ARM64"}},
		{name: "a 32-bit PowerShell on AMD64", arch: "amd64", env: map[string]string{"PROCESSOR_ARCHITECTURE": "x86", "PROCESSOR_ARCHITEW6432": "AMD64"}},
		{name: "a 32-bit PowerShell on ARM64", arch: "arm64", env: map[string]string{"PROCESSOR_ARCHITECTURE": "x86", "PROCESSOR_ARCHITEW6432": "ARM64"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newPS1TreeFor(t, tc.arch)
			tree.writeChecksums(t, "")
			assertPS1Ends(t, tree.run(t, tc.env), 0)
			tree.assertInstalled(t)
		})
	}
}

// TestInstallPS1_ProcessorWithoutABuild_IsRefused verifies that a processor
// no binary is published for is named before anything is downloaded.
func TestInstallPS1_ProcessorWithoutABuild_IsRefused(t *testing.T) {
	for _, tc := range []struct {
		name, processor, said string
	}{
		{name: "32-bit Windows", processor: "x86", said: "no 32-bit build is published"},
		{name: "one the installer does not know", processor: "IA64", said: "unsupported architecture 'IA64'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newPS1Tree(t)
			tree.writeChecksums(t, "")
			assertPS1Ends(t, tree.run(t, map[string]string{"PROCESSOR_ARCHITECTURE": tc.processor}), -1, tc.said)
			if got := tree.release.count("/" + tree.asset); got != 0 {
				t.Errorf("the binary was asked for %d times, want none", got)
			}
			tree.assertNotInstalled(t)
		})
	}
}

// TestInstallPS1_ChecksumFailure_Aborts verifies the checksum comparison.
func TestInstallPS1_ChecksumFailure_Aborts(t *testing.T) {
	t.Run("hash does not match", func(t *testing.T) {
		tree := newPS1Tree(t)
		tree.writeChecksums(t, strings.Repeat("0", 64))
		assertPS1Ends(t, tree.run(t, nil), -1, "checksum mismatch")
		tree.assertNotInstalled(t)
	})
	t.Run("asset absent from the manifest", func(t *testing.T) {
		tree := newPS1Tree(t)
		writeFile(t, filepath.Join(tree.releaseDir, "checksums.txt"), "deadbeef  some-other-asset\n", 0o644)
		assertPS1Ends(t, tree.run(t, nil), -1, "is not listed in checksums.txt")
		tree.assertNotInstalled(t)
	})
}

// TestInstallPS1_NoSignatureTool_WarnsAndCanBeMadeFatal verifies that
// without cosign or gh the install proceeds, loudly, unless asked not to.
func TestInstallPS1_NoSignatureTool_WarnsAndCanBeMadeFatal(t *testing.T) {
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
			tree := newPS1Tree(t)
			tree.writeChecksums(t, "")
			assertPS1Ends(t, tree.run(t, tc.env), tc.code, tc.said)
		})
	}
}

// TestInstallPS1_Cosign_VerifiesTheSigstoreBundle verifies that a bundle is
// fetched and cosign's verdict decides the install.
func TestInstallPS1_Cosign_VerifiesTheSigstoreBundle(t *testing.T) {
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
			tree := newPS1Tree(t)
			tree.writeChecksums(t, "")
			tree.writeBundle(t)
			tree.fakeTool(t, "cosign", tc.cosignExit)
			assertPS1Ends(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1"}), tc.code, tc.said, "cosign fixture invoked")
		})
	}
}

// TestInstallPS1_MissingBundleWithAVerifierPresent_Aborts verifies that
// deleting one asset is not a way past the signature check: on a machine
// that has cosign, the bundle's absence is the tamper signal.
func TestInstallPS1_MissingBundleWithAVerifierPresent_Aborts(t *testing.T) {
	tree := newPS1Tree(t)
	tree.writeChecksums(t, "")
	tree.fakeTool(t, "cosign", 0)
	assertPS1Ends(t, tree.run(t, nil), -1, "publishes no checksums.txt.sigstore.json", "refusing to install unverified bytes")
	tree.assertNotInstalled(t)
}

// TestInstallPS1_BundleFetch_TellsAnAbsentBundleFromAnUnansweredOne verifies
// the retry: a 404 is the server answering, a 503 is retried and reported as
// a signature that could not be checked, and a blip that clears is an
// ordinary verified install.
func TestInstallPS1_BundleFetch_TellsAnAbsentBundleFromAnUnansweredOne(t *testing.T) {
	t.Run("a 404 on the bundle is not retried", func(t *testing.T) {
		tree := newPS1Tree(t)
		tree.writeChecksums(t, "")
		tree.fakeTool(t, "cosign", 0)
		assertPS1Ends(t, tree.run(t, map[string]string{"FETCH_ATTEMPTS": "4"}), -1)
		if got := tree.release.count(installBundlePath); got != 1 {
			t.Errorf("the bundle was asked for %d times, want 1", got)
		}
	})
	t.Run("an unanswered bundle is retried and does not abort", func(t *testing.T) {
		tree := newPS1Tree(t)
		tree.writeChecksums(t, "")
		tree.writeBundle(t)
		tree.fakeTool(t, "cosign", 0)
		tree.release.fail(installBundlePath, http.StatusServiceUnavailable, -1)
		res := tree.run(t, map[string]string{"FETCH_ATTEMPTS": "3"})
		assertPS1Ends(t, res, 0, "could not be fetched after 3 attempts", "whether this release is signed is unknown")
		assertPS1NotSaid(t, res, "publishes no checksums.txt.sigstore.json")
		if got := tree.release.count(installBundlePath); got != 3 {
			t.Errorf("the bundle was asked for %d times, want every attempt spent", got)
		}
		tree.assertInstalled(t)
	})
	t.Run("an unanswered bundle is fatal when a signature is required", func(t *testing.T) {
		tree := newPS1Tree(t)
		tree.writeChecksums(t, "")
		tree.writeBundle(t)
		tree.fakeTool(t, "cosign", 0)
		tree.release.fail(installBundlePath, http.StatusServiceUnavailable, -1)
		assertPS1Ends(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1", "FETCH_ATTEMPTS": "2"}), -1,
			"the signature could not be fetched", "REQUIRE_SIGNATURE=1")
	})
	t.Run("a blip that clears still verifies the signature", func(t *testing.T) {
		tree := newPS1Tree(t)
		tree.writeChecksums(t, "")
		tree.writeBundle(t)
		tree.fakeTool(t, "cosign", 0)
		tree.release.fail(installBundlePath, http.StatusBadGateway, 2)
		assertPS1Ends(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1", "FETCH_ATTEMPTS": "3"}), 0, "signature OK")
		if got := tree.release.count(installBundlePath); got != 3 {
			t.Errorf("the bundle was asked for %d times, want 3", got)
		}
	})
}

// TestInstallPS1_BinaryFetch_RetriesABlipAndNotAnAbsentAsset verifies that a
// 404 on the binary is a fact about the release and a 503 is retried.
func TestInstallPS1_BinaryFetch_RetriesABlipAndNotAnAbsentAsset(t *testing.T) {
	t.Run("a transient binary download is retried", func(t *testing.T) {
		tree := newPS1Tree(t)
		tree.writeChecksums(t, "")
		tree.writeBundle(t)
		tree.fakeTool(t, "cosign", 0)
		tree.release.fail("/"+tree.asset, http.StatusServiceUnavailable, 1)
		assertPS1Ends(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1", "FETCH_ATTEMPTS": "3"}), 0)
		if got := tree.release.count("/" + tree.asset); got != 2 {
			t.Errorf("the binary was asked for %d times, want 2", got)
		}
	})
	t.Run("an asset the release does not have fails at once", func(t *testing.T) {
		tree := newPS1Tree(t)
		if err := os.Remove(filepath.Join(tree.releaseDir, tree.asset)); err != nil {
			t.Fatalf("removing the binary: %v", err)
		}
		tree.writeChecksums(t, "")
		assertPS1Ends(t, tree.run(t, map[string]string{"FETCH_ATTEMPTS": "5"}), -1, "publishes no "+tree.asset)
		if got := tree.release.count("/" + tree.asset); got != 1 {
			t.Errorf("the binary was asked for %d times, want 1", got)
		}
	})
}

// TestInstallPS1_GHAttestation_DecidesByWhatGHCouldAsk verifies the gh
// branch: a gh that reached GitHub and said no aborts, an unauthenticated gh
// only warns, and gh is asked when the bundle is the asset that went
// missing.
func TestInstallPS1_GHAttestation_DecidesByWhatGHCouldAsk(t *testing.T) {
	t.Run("a failed attestation is fatal", func(t *testing.T) {
		tree := newPS1Tree(t)
		tree.writeChecksums(t, "")
		tree.writeBundle(t)
		tree.fakeGH(t, 0, 1)
		assertPS1Ends(t, tree.run(t, nil), -1, "found no valid build-provenance attestation")
		tree.assertNotInstalled(t)
	})
	t.Run("a gh that cannot reach GitHub only warns", func(t *testing.T) {
		tree := newPS1Tree(t)
		tree.writeChecksums(t, "")
		tree.writeBundle(t)
		tree.fakeGH(t, 1, 1)
		res := tree.run(t, nil)
		assertPS1Ends(t, res, 0, "cannot reach GitHub")
		assertPS1NotSaid(t, res, "gh fixture invoked: attestation")
		assertPS1Ends(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1"}), -1, "REQUIRE_SIGNATURE=1")
	})
	t.Run("a missing bundle falls back to gh attestation", func(t *testing.T) {
		tree := newPS1Tree(t)
		tree.writeChecksums(t, "")
		tree.fakeTool(t, "cosign", 0)
		tree.fakeGH(t, 0, 0)
		assertPS1Ends(t, tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1"}), 0, "attestation OK")
	})
}

// TestInstallPS1_ContradictorySwitches_AreRefused verifies that
// ALLOW_UNVERIFIED=1 does not win over REQUIRE_SIGNATURE=1 in silence.
func TestInstallPS1_ContradictorySwitches_AreRefused(t *testing.T) {
	tree := newPS1Tree(t)
	tree.writeChecksums(t, "")
	assertPS1Ends(t, tree.run(t, map[string]string{"ALLOW_UNVERIFIED": "1", "REQUIRE_SIGNATURE": "1"}), -1, "contradict each other")
	tree.assertNotInstalled(t)
}

// TestInstallPS1_SignatureIdentity_NamesTheReleaseBeingInstalled verifies
// the identity cosign checks: /releases/latest resolved to its tag, an
// explicit version pinned to itself, and the regexp only when latest cannot
// be resolved.
func TestInstallPS1_SignatureIdentity_NamesTheReleaseBeingInstalled(t *testing.T) {
	const workflow = "https://github.com/jmrplens/gitlab-mcp-server/.github/workflows/release.yml"
	for _, tc := range []struct {
		name   string
		env    func(tree *ps1Tree) map[string]string
		wanted string
	}{
		{
			name: "latest resolves to a tag",
			env: func(tree *ps1Tree) map[string]string {
				return map[string]string{"RELEASE_LATEST_URL": tree.release.server.URL + "/releases/latest"}
			},
			wanted: "--certificate-identity " + workflow + "@refs/tags/" + installLatestTag,
		},
		{
			name:   "an explicit version pins itself",
			env:    func(*ps1Tree) map[string]string { return map[string]string{"VERSION": "v9.9.9"} },
			wanted: "--certificate-identity " + workflow + "@refs/tags/v9.9.9",
		},
		{
			name:   "an unresolvable latest keeps the regexp",
			env:    func(*ps1Tree) map[string]string { return map[string]string{} },
			wanted: "--certificate-identity-regexp",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newPS1Tree(t)
			tree.writeChecksums(t, "")
			tree.writeBundle(t)
			tree.fakeTool(t, "cosign", 0)
			env := tc.env(tree)
			env["REQUIRE_SIGNATURE"] = "1"
			assertPS1Ends(t, tree.run(t, env), 0, tc.wanted)
		})
	}
}

// TestInstallPS1_VerifiedInstall_LandsTheBinaryAndLeavesThePathWhenAsked
// verifies the happy path, with NO_MODIFY_PATH=1, which every case here
// sets so a run never writes the user PATH of the machine running it.
func TestInstallPS1_VerifiedInstall_LandsTheBinaryAndLeavesThePathWhenAsked(t *testing.T) {
	tree := newPS1Tree(t)
	tree.writeChecksums(t, "")
	tree.writeBundle(t)
	tree.fakeTool(t, "cosign", 0)
	res := tree.run(t, map[string]string{"REQUIRE_SIGNATURE": "1"})
	assertPS1Ends(t, res, 0, "installed "+tree.installed(), "NO_MODIFY_PATH=1")
	assertPS1NotSaid(t, res, "to your user PATH (restart")
	tree.assertInstalled(t)
}

// TestInstallPS1_UserPath_GainsTheInstallDirectory verifies the PATH update
// install.ps1 makes by default: the install directory is appended to the
// user PATH once. The case writes the user PATH in the registry, so it runs
// only on CI, where the runner is thrown away, and puts the value back when
// it ends.
func TestInstallPS1_UserPath_GainsTheInstallDirectory(t *testing.T) {
	if os.Getenv("CI") == "" {
		t.Skip("it writes the user PATH in the registry, so it runs only on a CI runner")
	}
	tree := newPS1Tree(t)
	pwsh := requireTool(t, "pwsh")
	userPath := func() string {
		t.Helper()
		res := run(t, invocation{argv: []string{pwsh, "-NoProfile", "-NonInteractive", "-Command", "[Environment]::GetEnvironmentVariable('Path', 'User')"}, env: os.Environ()})
		if res.code != 0 {
			t.Fatalf("reading the user PATH: %s", res.output())
		}
		return strings.TrimRight(res.stdout, "\r\n")
	}
	before := userPath()
	t.Cleanup(func() {
		restore := "[Environment]::SetEnvironmentVariable('Path', $env:SCRIPTS_RESTORE_PATH, 'User')"
		if before == "" {
			restore = "[Environment]::SetEnvironmentVariable('Path', $null, 'User')"
		}
		res := run(t, invocation{argv: []string{pwsh, "-NoProfile", "-NonInteractive", "-Command", restore}, env: environ(map[string]string{"SCRIPTS_RESTORE_PATH": before}, nil)})
		if res.code != 0 {
			t.Errorf("restoring the user PATH: %s", res.output())
		}
	})
	tree.writeChecksums(t, "")
	for range 2 {
		res := tree.run(t, map[string]string{"NO_MODIFY_PATH": installUnset})
		assertPS1Ends(t, res, 0)
	}
	after := userPath()
	if got := strings.Count(";"+after+";", ";"+tree.installDir+";"); got != 1 {
		t.Errorf("the user PATH holds %s %d times after two installs, want once: %q", tree.installDir, got, after)
	}
}
