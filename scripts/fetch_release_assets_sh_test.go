// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build unix

// fetch_release_assets_sh_test.go tests how scripts/fetch-release-assets.sh
// fetches and verifies the release's assets, the Claude Desktop bundles
// above all. The release jobs run it on ubuntu and a contributor runs it
// through make check-reproducible, on Linux or macOS, so it runs on both
// here: with bash 3.2 and BSD tools on macOS, and shasum where sha256sum is
// missing.
//
// A release publishes one bundle per operating system
// (gitlab-mcp-server-darwin.mcpb, -windows.mcpb and -linux.mcpb) beside the
// universal gitlab-mcp-server.mcpb. The bundles are built outside
// GoReleaser, so they are not in the signed checksums.txt and each is held to
// its build-provenance attestation instead. Two things follow, and both are
// tested here. The default patterns, which the npm, PyPI and NuGet jobs use
// to fetch the binaries, must not match the per-OS bundles, which a plain
// gitlab-mcp-server-* glob would. And every bundle that lands in the
// destination is verified, whichever pattern brought it; one that fails
// verification stops the job.
//
// Every release after 3.4.0 publishes its SLSA provenance as
// gitlab-mcp-server.intoto.jsonl, which every fetch but --checksums-only
// takes, and the bundles are verified against it with gh attestation verify
// --bundle. A later release without it stops a fetch that brings a bundle;
// one up to 3.4.0 has its bundles looked up in GitHub's attestation store, as
// before. A rehearsal unpacks its own build, whose provenance is the
// release's statements unsigned, and holds each bundle to being one of their
// subjects at its SHA-256 without calling gh.
//
// Each case runs the real script with stand-ins for gh and cosign first on
// PATH: gh's release download copies the files of a scratch release that
// match the patterns it is given and logs every call, its attestation verify
// refuses the files named in FAIL_ATTEST, and cosign accepts every signature.

package scripts

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fetchVersion is the release every case fetches but the old ones.
const fetchVersion = "9.8.7"

// fetchLastWithoutProvenance is the last release that published no
// provenance, whose bundles the script still looks up in GitHub's
// attestation store.
const fetchLastWithoutProvenance = "3.4.0"

// The assets of a release.
const (
	fetchNotices    = "THIRD_PARTY_NOTICES"
	fetchUniversal  = "gitlab-mcp-server.mcpb"
	fetchProvenance = "gitlab-mcp-server.intoto.jsonl"
	fetchChecksums  = "checksums.txt"
	fetchSignature  = "checksums.txt.sigstore.json"
)

// fetchBinaries are the release binaries checksums.txt lists.
var fetchBinaries = []string{
	"gitlab-mcp-server-darwin-all",
	"gitlab-mcp-server-darwin-arm64",
	"gitlab-mcp-server-linux-amd64",
	"gitlab-mcp-server-linux-arm64",
	"gitlab-mcp-server-windows-amd64.exe",
}

// fetchPerOSBundles are the three bundles of one operating system each.
var fetchPerOSBundles = []string{
	"gitlab-mcp-server-darwin.mcpb",
	"gitlab-mcp-server-windows.mcpb",
	"gitlab-mcp-server-linux.mcpb",
}

// fetchSBOMs are the SBOM of each binary.
func fetchSBOMs() []string {
	var out []string
	for _, name := range fetchBinaries {
		out = append(out, name+".sbom.json")
	}
	return out
}

// fetchSigner is the signer every attestation of a release is held to: the
// release workflow at the release's tag, which is also what the cosign check
// over checksums.txt demands. The stand-in gh refuses an attestation verify
// that does not name it.
func fetchSigner(version string) string {
	return "https://github.com/example/gitlab-mcp-server/.github/workflows/release.yml@refs/tags/v" + version
}

// fetchGH stands in for gh's release download and attestation verify.
const fetchGH = `#!/usr/bin/env bash
echo "$*" >> "$GH_LOG"
if [ "$1 $2" = "release download" ]; then
  shift 3
  dest="" patterns=()
  while [ $# -gt 0 ]; do
    case "$1" in
      --dir) dest="$2"; shift 2 ;;
      --pattern) patterns+=("$2"); shift 2 ;;
      --repo) shift 2 ;;
      *) shift ;;
    esac
  done
  for file in "$RELEASE_DIR"/*; do
    name=${file##*/}
    for pattern in "${patterns[@]}"; do
      # shellcheck disable=SC2254
      case "$name" in
        $pattern) cp "$file" "$dest/$name"; break ;;
      esac
    done
  done
  exit 0
fi
if [ "$1 $2" = "attestation verify" ]; then
  case " $* " in
    *" --cert-identity $EXPECT_IDENTITY "*) ;;
    *) echo "attestation verify names no release workflow signer: $*" >&2; exit 3 ;;
  esac
  name=${3##*/}
  for refused in $FAIL_ATTEST; do
    if [ "$name" = "$refused" ]; then
      echo "no attestation matches $name" >&2
      exit 1
    fi
  done
  exit 0
fi
echo "unexpected gh call: $*" >&2
exit 2
`

// fetchTree is one scratch release behind the stand-in gh.
type fetchTree struct {
	work, release, bin, log, dest string
}

// fetchSum is one "<sha256>  <name>" line of checksums.txt.
func fetchSum(body, name string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:]) + "  " + name
}

// newFetchTree writes a release whose every asset verifies.
func newFetchTree(t *testing.T) *fetchTree {
	t.Helper()
	for _, tool := range []string{"bash", "tar", "jq"} {
		requireTool(t, tool)
	}
	requireSHA256(t)
	work := t.TempDir()
	tree := &fetchTree{
		work:    work,
		release: filepath.Join(work, "release"),
		bin:     filepath.Join(work, "bin"),
		log:     filepath.Join(work, "gh.log"),
		dest:    filepath.Join(work, "dist"),
	}
	var sums, bundleSums []string
	for _, name := range slices.Concat(fetchBinaries, fetchSBOMs(), []string{fetchNotices}) {
		body := "stand-in for " + name
		tree.write(t, name, body)
		if slices.Contains(fetchBinaries, name) || name == fetchNotices {
			sums = append(sums, fetchSum(body, name))
		}
	}
	for _, name := range append(slices.Clone(fetchPerOSBundles), fetchUniversal) {
		body := "bundle " + name
		tree.write(t, name, body)
		bundleSums = append(bundleSums, fetchSum(body, name))
	}
	tree.write(t, fetchChecksums, strings.Join(sums, "\n")+"\n")
	tree.write(t, fetchSignature, "{}")
	// The stand-in gh verifies no signature, so the provenance here is the
	// unsigned form a rehearsal writes, one statement per attestation of the
	// release job: the files of checksums.txt, then the bundles.
	tree.write(t, fetchProvenance, fetchStatements(t, sums, bundleSums))
	writeFile(t, filepath.Join(tree.bin, "gh"), fetchGH, 0o755)
	writeFile(t, filepath.Join(tree.bin, "cosign"), "#!/bin/sh\nexit 0\n", 0o755)
	return tree
}

// write writes one asset of the scratch release.
func (f *fetchTree) write(t *testing.T, name, body string) {
	t.Helper()
	writeFile(t, filepath.Join(f.release, name), body, 0o644)
}

// remove removes one asset of the scratch release.
func (f *fetchTree) remove(t *testing.T, name string) {
	t.Helper()
	if err := os.Remove(filepath.Join(f.release, name)); err != nil {
		t.Fatalf("removing %s: %v", name, err)
	}
}

// fetchStatements is one in-toto statement per group of "<sha256>  <name>"
// lines, as JSON lines.
func fetchStatements(t *testing.T, groups ...[]string) string {
	t.Helper()
	type subject struct {
		Name   string            `json:"name"`
		Digest map[string]string `json:"digest"`
	}
	type statement struct {
		Type          string    `json:"_type"`
		Subject       []subject `json:"subject"`
		PredicateType string    `json:"predicateType"`
		Predicate     struct{}  `json:"predicate"`
	}
	var lines []string
	for _, group := range groups {
		s := statement{Type: "https://in-toto.io/Statement/v1", PredicateType: "https://slsa.dev/provenance/v1"}
		for _, entry := range group {
			digest, name, _ := strings.Cut(entry, "  ")
			s.Subject = append(s.Subject, subject{Name: name, Digest: map[string]string{"sha256": digest}})
		}
		line, err := json.Marshal(s)
		if err != nil {
			t.Fatalf("encoding a statement: %v", err)
		}
		lines = append(lines, string(line))
	}
	return strings.Join(lines, "\n") + "\n"
}

// archive writes a rehearsal's archive holding the named assets of the
// scratch release, and returns its path.
func (f *fetchTree) archive(t *testing.T, names ...string) string {
	t.Helper()
	path := filepath.Join(f.work, "rehearsal-assets.tar")
	out, err := os.Create(path)
	if err != nil {
		t.Fatalf("creating the archive: %v", err)
	}
	archive := tar.NewWriter(out)
	for _, name := range names {
		body, readErr := os.ReadFile(filepath.Join(f.release, name))
		if readErr != nil {
			t.Fatalf("reading %s: %v", name, readErr)
		}
		if err = archive.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err == nil {
			_, err = archive.Write(body)
		}
		if err != nil {
			t.Fatalf("archiving %s: %v", name, err)
		}
	}
	if err = archive.Close(); err == nil {
		err = out.Close()
	}
	if err != nil {
		t.Fatalf("closing the archive: %v", err)
	}
	return path
}

// fetchRun is how one case runs the script.
type fetchRun struct {
	patterns      []string
	failAttest    []string
	archive       string
	version       string
	checksumsOnly bool
}

// fetch runs the script.
func (f *fetchTree) fetch(t *testing.T, opts fetchRun) result {
	t.Helper()
	version := opts.version
	if version == "" {
		version = fetchVersion
	}
	set := map[string]string{
		"PATH":            f.bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GH_LOG":          f.log,
		"RELEASE_DIR":     f.release,
		"FAIL_ATTEST":     strings.Join(opts.failAttest, " "),
		"REPO":            "example/gitlab-mcp-server",
		"EXPECT_IDENTITY": fetchSigner(version),
	}
	if opts.archive != "" {
		set["REHEARSAL_ARCHIVE"] = opts.archive
	}
	argv := []string{"bash", rootPath(t, "scripts", "fetch-release-assets.sh")}
	if opts.checksumsOnly {
		argv = append(argv, "--checksums-only")
	}
	argv = append(append(argv, version, f.dest), opts.patterns...)
	env := environ(set, func(name string) bool { return name == "REHEARSAL_ARCHIVE" && opts.archive == "" })
	return run(t, invocation{argv: argv, env: env, dir: f.work, timeout: time.Minute})
}

// calls returns the gh calls the stand-in logged.
func (f *fetchTree) calls(t *testing.T) []string {
	t.Helper()
	text := strings.TrimSuffix(readFile(t, f.log), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// callsStarting returns the logged gh calls that start with prefix.
func (f *fetchTree) callsStarting(t *testing.T, prefix string) []string {
	t.Helper()
	return slices.DeleteFunc(f.calls(t), func(call string) bool { return !strings.HasPrefix(call, prefix) })
}

// fetched returns the names in the destination, sorted.
func (f *fetchTree) fetched(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(f.dest)
	if err != nil {
		t.Fatalf("reading %s: %v", f.dest, err)
	}
	var out []string
	for _, entry := range entries {
		out = append(out, entry.Name())
	}
	return out
}

// verifiedName returns the file an attestation verify call names.
func verifiedName(call string) string {
	return filepath.Base(strings.Fields(call)[2])
}

// expectSuccess fails the test unless res ended with status 0.
func expectSuccess(t *testing.T, res result) {
	t.Helper()
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.output())
	}
}

// expectFailure fails the test unless res ended with a non-zero status and
// stderr says said.
func expectFailure(t *testing.T, res result, said string) {
	t.Helper()
	if res.code == 0 {
		t.Errorf("exit 0: %s", res.output())
	}
	if !strings.Contains(res.stderr, said) {
		t.Errorf("stderr does not say %q: %s", said, res.stderr)
	}
}

// TestFetchReleaseAssets_DefaultPatterns_FetchTheBinariesAndNoticesAndNoBundle
// verifies the default fetch of the npm, PyPI and NuGet jobs.
func TestFetchReleaseAssets_DefaultPatterns_FetchTheBinariesAndNoticesAndNoBundle(t *testing.T) {
	tree := newFetchTree(t)
	res := tree.fetch(t, fetchRun{})
	expectSuccess(t, res)
	want := slices.Sorted(slices.Values(slices.Concat(fetchBinaries, fetchSBOMs(), []string{fetchNotices, fetchChecksums, fetchSignature, fetchProvenance})))
	if got := tree.fetched(t); !slices.Equal(got, want) {
		t.Errorf("fetched %q, want %q", got, want)
	}
	if got := tree.callsStarting(t, "attestation"); len(got) != 0 {
		t.Errorf("attestations were verified: %q", got)
	}
	if said := "Verified " + strconv.Itoa(len(fetchBinaries)+1) + " asset(s) against checksums.txt"; !strings.Contains(res.stdout, said) {
		t.Errorf("stdout does not say %q: %s", said, res.stdout)
	}
}

// TestFetchReleaseAssets_ChecksumsOnly_FetchesNeitherTheAssetsNorTheProvenance
// verifies --checksums-only.
func TestFetchReleaseAssets_ChecksumsOnly_FetchesNeitherTheAssetsNorTheProvenance(t *testing.T) {
	tree := newFetchTree(t)
	expectSuccess(t, tree.fetch(t, fetchRun{checksumsOnly: true}))
	if got := tree.fetched(t); !slices.Equal(got, []string{fetchChecksums, fetchSignature}) {
		t.Errorf("fetched %q", got)
	}
	downloads := tree.callsStarting(t, "release download")
	if len(downloads) != 1 || strings.Contains(downloads[0], fetchProvenance) {
		t.Errorf("downloads = %q, want one that asks for no provenance", downloads)
	}
}

// TestFetchReleaseAssets_Notices_AreRequiredByTheDefaultPatternsAlone
// verifies the notices: gh says nothing about a pattern that matched
// nothing, so the default fetch requires them by name, while the registry
// and manifest jobs, which fetch the bundles alone, do not.
func TestFetchReleaseAssets_Notices_AreRequiredByTheDefaultPatternsAlone(t *testing.T) {
	t.Run("the default patterns refuse a release without the notices", func(t *testing.T) {
		tree := newFetchTree(t)
		tree.remove(t, fetchNotices)
		expectFailure(t, tree.fetch(t, fetchRun{}), "has no "+fetchNotices+" listed in checksums.txt")
	})
	t.Run("the default patterns refuse notices checksums.txt does not list", func(t *testing.T) {
		tree := newFetchTree(t)
		lines := strings.Split(strings.TrimSuffix(readFile(t, filepath.Join(tree.release, fetchChecksums)), "\n"), "\n")
		lines = slices.DeleteFunc(lines, func(line string) bool { return strings.HasSuffix(line, "  "+fetchNotices) })
		tree.write(t, fetchChecksums, strings.Join(lines, "\n")+"\n")
		expectFailure(t, tree.fetch(t, fetchRun{}), "has no "+fetchNotices+" listed in checksums.txt")
	})
	t.Run("the default patterns refuse altered notices", func(t *testing.T) {
		tree := newFetchTree(t)
		tree.write(t, fetchNotices, "something else")
		expectFailure(t, tree.fetch(t, fetchRun{}), "an asset does not match checksums.txt")
	})
	t.Run("named patterns do not require the notices", func(t *testing.T) {
		tree := newFetchTree(t)
		tree.remove(t, fetchNotices)
		expectSuccess(t, tree.fetch(t, fetchRun{patterns: fetchPerOSBundles}))
	})
	t.Run("a rehearsal takes the notices from its own build", func(t *testing.T) {
		tree := newFetchTree(t)
		archive := tree.archive(t, append([]string{fetchChecksums, fetchNotices}, fetchBinaries...)...)
		res := tree.fetch(t, fetchRun{archive: archive})
		expectSuccess(t, res)
		if !slices.Contains(tree.fetched(t), fetchNotices) {
			t.Error("the notices were not fetched")
		}
		if said := "Verified " + strconv.Itoa(len(fetchBinaries)+1) + " asset(s) against checksums.txt"; !strings.Contains(res.stdout, said) {
			t.Errorf("stdout does not say %q: %s", said, res.stdout)
		}
	})
	t.Run("a rehearsal without the notices stops the default fetch", func(t *testing.T) {
		tree := newFetchTree(t)
		archive := tree.archive(t, append([]string{fetchChecksums}, fetchBinaries...)...)
		expectFailure(t, tree.fetch(t, fetchRun{archive: archive}), "has no "+fetchNotices+" listed in checksums.txt")
	})
}

// TestFetchReleaseAssets_FetchedBundle_IsHeldToTheReleaseProvenance verifies
// that every bundle is verified against the provenance, under the release
// workflow's signer.
func TestFetchReleaseAssets_FetchedBundle_IsHeldToTheReleaseProvenance(t *testing.T) {
	tree := newFetchTree(t)
	res := tree.fetch(t, fetchRun{patterns: fetchPerOSBundles})
	expectSuccess(t, res)
	want := slices.Sorted(slices.Values(append(slices.Clone(fetchPerOSBundles), fetchChecksums, fetchSignature, fetchProvenance)))
	if got := tree.fetched(t); !slices.Equal(got, want) {
		t.Errorf("fetched %q, want %q", got, want)
	}
	verifies := tree.callsStarting(t, "attestation verify")
	var attested []string
	for _, call := range verifies {
		attested = append(attested, verifiedName(call))
	}
	slices.Sort(attested)
	if bundles := slices.Sorted(slices.Values(fetchPerOSBundles)); !slices.Equal(attested, bundles) {
		t.Errorf("attested %q, want %q", attested, bundles)
	}
	for _, name := range fetchPerOSBundles {
		if said := "Verifying " + name + " against " + fetchProvenance; !strings.Contains(res.stdout, said) {
			t.Errorf("stdout does not say %q", said)
		}
	}
	for _, call := range verifies {
		t.Run(verifiedName(call), func(t *testing.T) {
			for _, want := range []string{"--cert-identity " + fetchSigner(fetchVersion), "--bundle " + filepath.Join(tree.dest, fetchProvenance)} {
				if !strings.Contains(call, want) {
					t.Errorf("%q carries no %q", call, want)
				}
			}
		})
	}
}

// TestFetchReleaseAssets_ReleaseWithoutProvenance_IsJudgedByItsVersion
// verifies a release with no provenance: after 3.4.0 it stops a bundle fetch
// and still serves the binaries, which checksums.txt covers; up to 3.4.0 its
// bundles are looked up in GitHub's attestation store.
func TestFetchReleaseAssets_ReleaseWithoutProvenance_IsJudgedByItsVersion(t *testing.T) {
	t.Run("after 3.4.0 it stops a bundle fetch", func(t *testing.T) {
		// Every release after 3.4.0 attaches it while it is a draft, so its
		// absence is a release the bundles cannot be verified against.
		tree := newFetchTree(t)
		tree.remove(t, fetchProvenance)
		expectFailure(t, tree.fetch(t, fetchRun{patterns: fetchPerOSBundles}),
			"carries no "+fetchProvenance+", which every release after "+fetchLastWithoutProvenance)
		if got := tree.callsStarting(t, "attestation"); len(got) != 0 {
			t.Errorf("attestations were verified: %q", got)
		}
	})
	t.Run("after 3.4.0 it still serves the binaries", func(t *testing.T) {
		tree := newFetchTree(t)
		tree.remove(t, fetchProvenance)
		expectSuccess(t, tree.fetch(t, fetchRun{}))
	})
	t.Run("up to 3.4.0 its bundles are looked up in the attestation store", func(t *testing.T) {
		tree := newFetchTree(t)
		tree.remove(t, fetchProvenance)
		res := tree.fetch(t, fetchRun{patterns: fetchPerOSBundles, version: fetchLastWithoutProvenance})
		expectSuccess(t, res)
		verifies := tree.callsStarting(t, "attestation verify")
		if len(verifies) != len(fetchPerOSBundles) {
			t.Errorf("%d verifies, want %d", len(verifies), len(fetchPerOSBundles))
		}
		for _, call := range verifies {
			if strings.Contains(call, "--bundle") || !strings.Contains(call, "--cert-identity "+fetchSigner(fetchLastWithoutProvenance)) {
				t.Errorf("%q is not a lookup in the store under the release's signer", call)
			}
		}
		for _, name := range fetchPerOSBundles {
			if said := name + " in GitHub's attestation store"; !strings.Contains(res.stdout, said) {
				t.Errorf("stdout does not say %q", said)
			}
		}
	})
}

// TestFetchReleaseAssets_BundleWhoseAttestationFails_StopsTheJob verifies
// that a refused attestation stops the job, whichever pattern brought the
// bundle: here the universal one, through a broad glob.
func TestFetchReleaseAssets_BundleWhoseAttestationFails_StopsTheJob(t *testing.T) {
	for _, tc := range []struct {
		name     string
		patterns []string
		refused  string
	}{
		{name: "a bundle asked for", patterns: fetchPerOSBundles, refused: "gitlab-mcp-server-windows.mcpb"},
		{name: "a bundle no pattern asked for by name", patterns: []string{"*.mcpb"}, refused: fetchUniversal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newFetchTree(t)
			expectFailure(t, tree.fetch(t, fetchRun{patterns: tc.patterns, failAttest: []string{tc.refused}}), "no attestation matches "+tc.refused)
		})
	}
}

// TestFetchReleaseAssets_Rehearsal_HoldsEachBundleToItsOwnProvenanceWithoutGH
// verifies a rehearsal's bundles, which no gh call may verify.
func TestFetchReleaseAssets_Rehearsal_HoldsEachBundleToItsOwnProvenanceWithoutGH(t *testing.T) {
	everyBundle := append(slices.Clone(fetchPerOSBundles), fetchUniversal)
	t.Run("each bundle is a subject of the unsigned provenance", func(t *testing.T) {
		tree := newFetchTree(t)
		archive := tree.archive(t, slices.Concat([]string{fetchChecksums, fetchProvenance}, fetchBinaries, everyBundle)...)
		res := tree.fetch(t, fetchRun{patterns: fetchPerOSBundles, archive: archive})
		expectSuccess(t, res)
		if got := tree.calls(t); len(got) != 0 {
			t.Errorf("a rehearsal called gh: %q", got)
		}
		for _, name := range everyBundle {
			if said := "Rehearsal: " + name + " is a subject of this run's " + fetchProvenance; !strings.Contains(res.stdout, said) {
				t.Errorf("stdout does not say %q", said)
			}
		}
	})
	t.Run("a bundle the provenance does not name at its digest is refused", func(t *testing.T) {
		tree := newFetchTree(t)
		tree.write(t, fetchUniversal, "a bundle built after the statement")
		archive := tree.archive(t, slices.Concat([]string{fetchChecksums, fetchProvenance}, everyBundle)...)
		expectFailure(t, tree.fetch(t, fetchRun{patterns: fetchPerOSBundles, archive: archive}),
			fetchUniversal+" is not a subject of the rehearsal's "+fetchProvenance)
	})
	t.Run("after 3.4.0 an archive without the provenance stops a bundle fetch", func(t *testing.T) {
		// The release job of the same run writes it into the archive, so an
		// archive without it is a release job that would publish none.
		tree := newFetchTree(t)
		archive := tree.archive(t, append([]string{fetchChecksums}, everyBundle...)...)
		expectFailure(t, tree.fetch(t, fetchRun{patterns: fetchPerOSBundles, archive: archive}), "carries no "+fetchProvenance)
	})
	t.Run("a rehearsal of 3.4.0 without provenance counts each bundle and verifies none", func(t *testing.T) {
		tree := newFetchTree(t)
		archive := tree.archive(t, slices.Concat([]string{fetchChecksums}, fetchBinaries, everyBundle)...)
		res := tree.fetch(t, fetchRun{patterns: fetchPerOSBundles, archive: archive, version: fetchLastWithoutProvenance})
		expectSuccess(t, res)
		if got := tree.calls(t); len(got) != 0 {
			t.Errorf("a rehearsal called gh: %q", got)
		}
		for _, name := range everyBundle {
			if said := "Rehearsal: " + name + " came from this run's own build"; !strings.Contains(res.stdout, said) {
				t.Errorf("stdout does not say %q", said)
			}
		}
	})
}
