// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

// smoke_test_image_sh_test.go tests scripts/smoke-test-image.sh against a
// stand-in docker.
//
// The smoke test starts the image on each platform it claims and checks four
// things: the binary starts and reports the release's version, its build
// information records that version through -X main.version (which -trimpath
// would leave out while --version still answered right), the image carries
// this repository's LICENSE, and it carries the THIRD_PARTY_NOTICES the
// image's builder generated for its own binary, which name the platform the
// image was built for. Each refusal is exercised with a stand-in for docker
// first on PATH: `--version` prints the version FAKE_VERSION names, and
// `--entrypoint /bin/cat` prints the file FAKE_BINARY, FAKE_LICENSE or
// FAKE_NOTICES names, or fails the way cat does when the variable is empty.

package scripts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The release, image and platform every case smoke-tests.
const (
	smokeVersion  = "9.8.7"
	smokeImage    = "gitlab-mcp-server:smoke-amd64"
	smokePlatform = "linux/amd64"
)

// smokeDocker stands in for docker run, in the two ways the script runs the
// image.
const smokeDocker = `#!/usr/bin/env bash
entrypoint="" last=""
for arg; do
  last="$arg"
done
while [ $# -gt 0 ]; do
  case "$1" in
    --entrypoint) entrypoint="$2"; shift 2 ;;
    *) shift ;;
  esac
done
if [ -z "$entrypoint" ]; then
  [ "$last" = "--version" ] || { echo "unexpected docker call" >&2; exit 2; }
  echo "gitlab-mcp-server $FAKE_VERSION (commit 0123456)"
  exit 0
fi
case "$last" in
  */bin/gitlab-mcp-server) file="$FAKE_BINARY" ;;
  */LICENSE) file="$FAKE_LICENSE" ;;
  */THIRD_PARTY_NOTICES) file="$FAKE_NOTICES" ;;
  *) echo "unexpected path $last" >&2; exit 2 ;;
esac
if [ -z "$file" ]; then
  echo "cat: can't open '$last': No such file or directory" >&2
  exit 1
fi
cat "$file"
`

// smokeNotices is what cmd/gen_third_party_notices writes for one build: its
// header, and a body as long as the real one's (some 400 KB), which is what
// made a piped check die of SIGPIPE against the first image built with them.
func smokeNotices(platform string) string {
	return "Third-party notices for gitlab-mcp-server\n\n" +
		"Module:    github.com/jmrplens/gitlab-mcp-server/v3\n" +
		"Toolchain: go1.27.1\n" +
		"Builds:    " + platform + "\n\n" + strings.Repeat("license text of a linked module\n", 13000)
}

// smokeBinary stands in for the image's binary: machine code around the
// build information block Go writes into every binary, one setting per line,
// the way `go version -m` prints it. A build with -trimpath records
// `-trimpath=true` and no -ldflags line at all.
func smokeBinary(settings ...string) string {
	var ascending, descending strings.Builder
	for range 64 {
		for b := range 256 {
			ascending.WriteByte(byte(b))
			descending.WriteByte(byte(255 - b))
		}
	}
	var block strings.Builder
	for _, line := range settings {
		block.WriteString("build\t" + line + "\n")
	}
	return "\x7fELF\x02\x01\x01\x00" + ascending.String() +
		"\npath\tgithub.com/jmrplens/gitlab-mcp-server/v3/cmd/server\n" +
		block.String() + descending.String()
}

// smokeLdflags is the -ldflags setting of the Dockerfile's build of one
// version.
func smokeLdflags(version string) string {
	return `-ldflags="-s -w -X main.version=` + version + ` -X main.commit=0123456 -I /lib/ld-musl-x86_64.so.1"`
}

// smokeTree is one scratch directory with the stand-in docker and the files
// it prints.
type smokeTree struct {
	work, bin, license, notices, binary string
}

// newSmokeTree writes the stand-in and an image's files that pass.
func newSmokeTree(t *testing.T) *smokeTree {
	t.Helper()
	requireTool(t, "bash")
	work := t.TempDir()
	tree := &smokeTree{work: work, bin: filepath.Join(work, "bin"), license: rootPath(t, "LICENSE")}
	writeFile(t, filepath.Join(tree.bin, "docker"), smokeDocker, 0o755)
	tree.notices = tree.write(t, "notices", smokeNotices(smokePlatform))
	tree.binary = tree.write(t, "binary", smokeBinary("-buildmode=pie", "-compiler=gc", smokeLdflags(smokeVersion), "CGO_ENABLED=0"))
	return tree
}

// write writes a file of the scratch directory and returns its path.
func (s *smokeTree) write(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(s.work, name)
	writeFile(t, path, content, 0o644)
	return path
}

// smokeImageFiles are what the stand-in image answers with; a field left nil
// keeps the passing file of the tree, and an empty string is a file the
// image does not carry.
type smokeImageFiles struct {
	version                  string
	binary, license, notices *string
}

// run smoke-tests the stand-in image.
func (s *smokeTree) run(t *testing.T, files smokeImageFiles) result {
	t.Helper()
	pick := func(override *string, fallback string) string {
		if override != nil {
			return *override
		}
		return fallback
	}
	version := files.version
	if version == "" {
		version = smokeVersion
	}
	env := environ(map[string]string{
		"PATH":         s.bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"FAKE_VERSION": version,
		"FAKE_BINARY":  pick(files.binary, s.binary),
		"FAKE_LICENSE": pick(files.license, s.license),
		"FAKE_NOTICES": pick(files.notices, s.notices),
	}, nil)
	argv := []string{"bash", rootPath(t, "scripts", "smoke-test-image.sh"), smokeVersion, smokeImage + "=" + smokePlatform}
	return run(t, invocation{argv: argv, env: env})
}

// TestSmokeTestImage_ImageWithItsVersionLicenseAndNotices_Passes verifies
// the passing run and what it reports.
func TestSmokeTestImage_ImageWithItsVersionLicenseAndNotices_Passes(t *testing.T) {
	tree := newSmokeTree(t)
	res := tree.run(t, smokeImageFiles{})
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.output())
	}
	for _, said := range []string{
		"build information records -X main.version=9.8.7",
		// The script's own words, in its own spelling.
		"licence and third-party notices for linux/amd64 present", //nolint:misspell // what scripts/smoke-test-image.sh prints
		"carry their licence and notices",                         //nolint:misspell // what scripts/smoke-test-image.sh prints
	} {
		if !strings.Contains(res.stdout, said) {
			t.Errorf("stdout does not say %q: %s", said, res.stdout)
		}
	}
}

// TestSmokeTestImage_Departure_IsRefused verifies each refusal: another
// version, a binary whose build information does not record the release, a
// missing or foreign license, and notices that are missing or not the
// generator's for this image's platform.
func TestSmokeTestImage_Departure_IsRefused(t *testing.T) {
	const notRecorded = "has a binary whose build information does not record -X main.version=9.8.7"
	const notTheGenerators = "THIRD_PARTY_NOTICES that are not the generator's for linux/amd64"
	none := ""
	for _, tc := range []struct {
		name  string
		files func(t *testing.T, tree *smokeTree) smokeImageFiles
		said  string
	}{
		{name: "another version", files: func(*testing.T, *smokeTree) smokeImageFiles { return smokeImageFiles{version: "1.0.0"} }, said: "started but printed"},
		{name: "no binary to read", files: func(*testing.T, *smokeTree) smokeImageFiles { return smokeImageFiles{binary: &none} }, said: "carries no /usr/local/bin/gitlab-mcp-server to read"},
		{name: "a binary built with -trimpath", said: notRecorded, files: func(t *testing.T, tree *smokeTree) smokeImageFiles {
			t.Helper()
			path := tree.write(t, "trimpath", smokeBinary("-buildmode=pie", "-compiler=gc", "-trimpath=true", "CGO_ENABLED=0"))
			return smokeImageFiles{binary: &path}
		}},
		{name: "a binary recording another version", said: notRecorded, files: func(t *testing.T, tree *smokeTree) smokeImageFiles {
			t.Helper()
			path := tree.write(t, "other", smokeBinary(smokeLdflags("1.0.0")))
			return smokeImageFiles{binary: &path}
		}},
		{name: "a binary recording a version that only begins with it", said: notRecorded, files: func(t *testing.T, tree *smokeTree) smokeImageFiles {
			t.Helper()
			path := tree.write(t, "longer", smokeBinary(smokeLdflags("9.8.70")))
			return smokeImageFiles{binary: &path}
		}},
		{name: "no license", files: func(*testing.T, *smokeTree) smokeImageFiles { return smokeImageFiles{license: &none} }, said: "carries no /usr/share/licenses/gitlab-mcp-server/LICENSE"},
		{name: "another license", said: "LICENSE that is not this repository's", files: func(t *testing.T, tree *smokeTree) smokeImageFiles {
			t.Helper()
			path := tree.write(t, "other-license", "Not the MIT License\n")
			return smokeImageFiles{license: &path}
		}},
		{name: "no notices", files: func(*testing.T, *smokeTree) smokeImageFiles { return smokeImageFiles{notices: &none} }, said: "carries no /usr/share/licenses/gitlab-mcp-server/THIRD_PARTY_NOTICES"},
		{name: "notices without the generator's header", said: notTheGenerators, files: func(t *testing.T, tree *smokeTree) smokeImageFiles {
			t.Helper()
			path := tree.write(t, "headless", "Builds:    linux/amd64\n")
			return smokeImageFiles{notices: &path}
		}},
		{name: "notices of another build", said: notTheGenerators, files: func(t *testing.T, tree *smokeTree) smokeImageFiles {
			t.Helper()
			path := tree.write(t, "arm64", smokeNotices("linux/arm64"))
			return smokeImageFiles{notices: &path}
		}},
		{name: "notices of a build covering more than the image", said: notTheGenerators, files: func(t *testing.T, tree *smokeTree) smokeImageFiles {
			t.Helper()
			path := tree.write(t, "release", smokeNotices("linux/amd64, linux/arm64"))
			return smokeImageFiles{notices: &path}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newSmokeTree(t)
			res := tree.run(t, tc.files(t, tree))
			if res.code != 1 {
				t.Errorf("exit %d, want 1: %s", res.code, res.output())
			}
			for _, said := range []string{tc.said, "1 platform(s) failed the smoke test"} {
				if !strings.Contains(res.stderr, said) {
					t.Errorf("stderr does not say %q: %s", said, res.stderr)
				}
			}
		})
	}
}
