// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// fetch_test.go covers fetchRelease with gh and cosign stood in for: what
// each is asked, and which release it refuses to hand the comparison.
package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/releaseassets"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/standin"
)

// fetchStub records every program fetchRelease runs and, for gh, writes into
// the --dir it names the files a case publishes; refuse makes the program it
// names fail, and link names a file written as a symbolic link to itself.
type fetchStub struct {
	published map[string]string
	refuse    string
	link      string
	calls     [][]string
}

// run is the stand-in for runTool.
func (s *fetchStub) run(_ context.Context, _ io.Writer, name string, args ...string) error {
	s.calls = append(s.calls, append([]string{name}, args...))
	if name == s.refuse {
		return errors.New(name + " refused")
	}
	if name == "gh" {
		dir := args[slices.Index(args, "--dir")+1]
		for file, content := range s.published {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
				return err
			}
		}
		if s.link != "" {
			return os.Symlink(s.link, filepath.Join(dir, s.link))
		}
	}
	return nil
}

// stubRunTool puts stub in place of runTool for the test.
func stubRunTool(t *testing.T, stub *fetchStub) {
	t.Helper()
	previous := runTool
	t.Cleanup(func() { runTool = previous })
	runTool = stub.run
}

// releaseFiles is a release whose checksum file lists its notices, with
// notices as the notices it publishes.
func releaseFiles(notices string) map[string]string {
	return map[string]string{
		checksumsName:   releaseassets.Digest([]byte("the notices")) + "  " + noticesName + "\n",
		checksumsBundle: "{}",
		noticesName:     notices,
	}
}

// TestFetchRelease_AVerifiedRelease_IsDownloadedAndItsSignatureChecked checks
// that gh downloads the binaries, the notices and the checksum file with its
// bundle from the repository REPO names, into a directory emptied first, and
// that cosign is asked to hold checksums.txt to the release workflow at the
// tag.
func TestFetchRelease_AVerifiedRelease_IsDownloadedAndItsSignatureChecked(t *testing.T) {
	stub := &fetchStub{published: releaseFiles("the notices")}
	stubRunTool(t, stub)
	dest := filepath.Join(t.TempDir(), "v1.2.3")
	if err := os.MkdirAll(dest, 0o750); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dest, "gitlab-mcp-server-linux-amd64")
	// sequential: setup steps building one directory, which the fetch below empties
	for _, path := range []string{stale, filepath.Join(dest, checksumsName)} {
		if err := os.WriteFile(path, []byte("an earlier run's"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"REPO": "owner/fork", "GITHUB_REPOSITORY": "owner/other"}
	var log bytes.Buffer
	if err := fetchRelease(t.Context(), "v1.2.3", dest, func(name string) string { return env[name] }, &log); err != nil {
		t.Fatalf("fetchRelease: %v\n%s", err, log.String())
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file an earlier run left in the directory is still there: %v", err)
	}
	if len(stub.calls) != 2 {
		t.Fatalf("ran %q, want gh and then cosign", stub.calls)
	}
	gh := strings.Join(stub.calls[0], " ")
	if missing := lacking(gh, "gh release download v1.2.3 --repo owner/fork --dir "+dest, "--pattern gitlab-mcp-server-windows-*", "--pattern "+noticesName, "--pattern "+checksumsBundle); len(missing) > 0 {
		t.Errorf("gh was run as %q, which does not hold %q", gh, missing)
	}
	if strings.Contains(gh, ".mcpb") || slices.Contains(stub.calls[0], "gitlab-mcp-server-*") {
		t.Errorf("gh was asked for the bundles as well: %q", gh)
	}
	cosign := strings.Join(stub.calls[1], " ")
	if missing := lacking(cosign, "cosign verify-blob", "--certificate-identity https://github.com/owner/fork/.github/workflows/release.yml@refs/tags/v1.2.3", "--certificate-oidc-issuer "+oidcIssuer, filepath.Join(dest, checksumsName)); len(missing) > 0 {
		t.Errorf("cosign was run as %q, which does not hold %q", cosign, missing)
	}
}

// lacking returns the parts command does not hold, in the order given.
func lacking(command string, parts ...string) []string {
	var missing []string
	for _, part := range parts {
		if !strings.Contains(command, part) {
			missing = append(missing, part)
		}
	}
	return missing
}

// TestFetchRelease_WhatCannotBeVerified_IsRefused covers each release
// fetchRelease refuses to hand on, and the repository it falls back to.
func TestFetchRelease_WhatCannotBeVerified_IsRefused(t *testing.T) {
	withoutBundle := releaseFiles("the notices")
	delete(withoutBundle, checksumsBundle)
	withoutNotices := releaseFiles("the notices")
	delete(withoutNotices, noticesName)
	for _, tc := range []struct {
		name   string
		stub   fetchStub
		env    map[string]string
		repo   string
		refuse string
	}{
		{name: "gh fails", stub: fetchStub{refuse: "gh"}, repo: defaultRepository, refuse: "gh refused"},
		{name: "no signature", stub: fetchStub{published: withoutBundle}, env: map[string]string{"GITHUB_REPOSITORY": "owner/ci"}, repo: "owner/ci", refuse: "published no " + checksumsBundle},
		{name: "a signature cosign refuses", stub: fetchStub{published: releaseFiles("the notices"), refuse: "cosign"}, repo: defaultRepository, refuse: "cosign refused"},
		{name: "no notices", stub: fetchStub{published: withoutNotices}, repo: defaultRepository, refuse: "a release before 3.2.0"},
		{name: "notices that are not the listed file", stub: fetchStub{published: releaseFiles("other notices")}, repo: defaultRepository, refuse: "is not the file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := tc.stub
			stubRunTool(t, &stub)
			err := fetchRelease(t.Context(), "v1.2.3", filepath.Join(t.TempDir(), "v1.2.3"), func(name string) string { return tc.env[name] }, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.refuse) {
				t.Errorf("fetchRelease = %v, want an error saying %q", err, tc.refuse)
			}
			if len(stub.calls) == 0 || !slices.Contains(stub.calls[0], tc.repo) {
				t.Errorf("gh was run as %q, want the repository %s", stub.calls, tc.repo)
			}
		})
	}
}

// TestFetchRelease_ADirectoryNoFetchWrote_IsLeftAlone checks that a -fetch
// naming a directory that holds files and no checksums.txt, such as the
// repository itself, is refused before anything in it is removed or gh runs.
func TestFetchRelease_ADirectoryNoFetchWrote_IsLeftAlone(t *testing.T) {
	stub := &fetchStub{published: releaseFiles("the notices")}
	stubRunTool(t, stub)
	dest := t.TempDir()
	kept := filepath.Join(dest, "go.mod")
	if err := os.WriteFile(kept, []byte("module example.com/kept\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := fetchRelease(t.Context(), "v1.2.3", dest, func(string) string { return "" }, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "not a directory an earlier fetch wrote") {
		t.Errorf("fetchRelease = %v, want the directory refused", err)
	}
	if _, statErr := os.Stat(kept); statErr != nil {
		t.Errorf("a file of the directory was removed: %v", statErr)
	}
	if len(stub.calls) != 0 {
		t.Errorf("ran %q, want nothing run", stub.calls)
	}
}

// TestFetchRelease_ADirectoryItCannotFill_IsRefusedBeforeGHRuns checks that a
// destination that cannot be listed, and one that cannot be created, end the
// fetch with the system's reason and nothing downloaded. A link to itself is
// refused both ways and for two reasons, so the reason says which refused it:
// listing it never resolves, and creating it finds the name taken.
func TestFetchRelease_ADirectoryItCannotFill_IsRefusedBeforeGHRuns(t *testing.T) {
	loop := filepath.Join(t.TempDir(), "loop")
	loopErr := os.Symlink(loop, loop)
	_, unlisted := os.ReadDir(loop)
	dangling := filepath.Join(t.TempDir(), "dangling")
	linkErr := os.Symlink(filepath.Join(t.TempDir(), "absent"), dangling)
	for _, tc := range []struct {
		name string
		dest string
		skip error
		want error
	}{
		{name: "a link to itself resolves to nothing", dest: loop, skip: loopErr, want: errors.Unwrap(unlisted)},
		{name: "a link to nothing holds its name", dest: dangling, skip: linkErr, want: fs.ErrExist},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skip != nil {
				t.Skipf("this system does not let the test create a symbolic link: %v", tc.skip)
			}
			stub := &fetchStub{published: releaseFiles("the notices")}
			stubRunTool(t, stub)
			if err := fetchRelease(t.Context(), "v1.2.3", tc.dest, func(string) string { return "" }, io.Discard); !errors.Is(err, tc.want) {
				t.Errorf("fetchRelease into %q = %v, want %v", tc.dest, err, tc.want)
			}
			if len(stub.calls) != 0 {
				t.Errorf("ran %q, want nothing run", stub.calls)
			}
		})
	}
}

// TestFetchRelease_AnEmptyDirectory_IsFilled checks that a directory that is
// there and empty needs no checksums.txt to be taken for one a fetch may fill.
func TestFetchRelease_AnEmptyDirectory_IsFilled(t *testing.T) {
	stub := &fetchStub{published: releaseFiles("the notices")}
	stubRunTool(t, stub)
	dest := t.TempDir()
	if err := fetchRelease(t.Context(), "v1.2.3", dest, func(string) string { return "" }, io.Discard); err != nil {
		t.Fatalf("fetchRelease = %v, want the empty directory filled", err)
	}
	if _, err := os.Stat(filepath.Join(dest, noticesName)); err != nil {
		t.Errorf("the notices were not downloaded into it: %v", err)
	}
}

// TestFetchRelease_ChecksumsThatCannotBeRead_AreRefused checks that a checksum
// file that is there and cannot be looked at is reported as that, not as one
// the release left out, and that one cosign vouches for and that is no
// checksum list is refused with its line.
func TestFetchRelease_ChecksumsThatCannotBeRead_AreRefused(t *testing.T) {
	malformed := releaseFiles("the notices")
	malformed[checksumsName] = "not a checksum\n"
	for _, tc := range []struct {
		name  string
		stub  fetchStub
		loop  bool
		says  string
		tools int
	}{
		{name: "a link to itself", loop: true, says: checksumsName, tools: 1},
		{name: "no checksum list", stub: fetchStub{published: malformed}, says: checksumsName + `:1: "not a checksum" is not a SHA-256`, tools: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := tc.stub
			stubRunTool(t, &stub)
			dest := filepath.Join(t.TempDir(), "v1.2.3")
			if tc.loop {
				if err := os.Symlink(checksumsName, filepath.Join(t.TempDir(), checksumsName)); err != nil {
					t.Skipf("this system does not let the test create a symbolic link: %v", err)
				}
				stub.link = checksumsName
			}
			err := fetchRelease(t.Context(), "v1.2.3", dest, func(string) string { return "" }, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.says) || strings.Contains(err.Error(), "published no") {
				t.Errorf("fetchRelease = %v, want an error saying %q and not that the release published none", err, tc.says)
			}
			if len(stub.calls) != tc.tools {
				t.Errorf("ran %q, want %d programs", stub.calls, tc.tools)
			}
		})
	}
}

// TestRunMain_Fetch_ComparesWhatItDownloaded checks that -fetch hands the
// directory it filled to the comparison, which here stops at its first step
// since -dir is no repository, and that a fetch that fails stops the run.
func TestRunMain_Fetch_ComparesWhatItDownloaded(t *testing.T) {
	empty := t.TempDir()
	for _, tc := range []struct {
		name string
		stub fetchStub
		want string
	}{
		{name: "fetched", stub: fetchStub{published: releaseFiles("the notices")}, want: "HEAD names no commit"},
		{name: "not fetched", stub: fetchStub{refuse: "gh"}, want: "gh refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := tc.stub
			stubRunTool(t, &stub)
			var stdout, stderr bytes.Buffer
			args := []string{"-dir", empty, "-fetch", filepath.Join(t.TempDir(), "v1.2.3"), "-tag", "v1.2.3"}
			if code := runMain(t.Context(), args, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), tc.want) {
				t.Errorf("runMain(%q) = %d with %q on stderr, want 1 and %q", args, code, stderr.String(), tc.want)
			}
		})
	}
}

// TestRunTool_AProgramNotOnPATH_IsNamed checks the real runTool on a program
// no PATH holds.
func TestRunTool_AProgramNotOnPATH_IsNamed(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := runTool(t.Context(), io.Discard, "gh", "release"); err == nil || !strings.Contains(err.Error(), "gh is not on PATH") {
		t.Errorf("runTool = %v, want gh named as missing", err)
	}
}

// TestRunTool_AProgramOnPATH_SpeaksOnStderrAndItsFailureNamesTheCommand runs
// the real runTool on a stand-in: what the program prints on either stream
// reaches the writer it was given, since standard output is the report's, and
// one that fails is named with the subcommand it was running.
func TestRunTool_AProgramOnPATH_SpeaksOnStderrAndItsFailureNamesTheCommand(t *testing.T) {
	for _, tc := range []struct {
		name string
		exit int
		want string
	}{
		{name: "succeeds"},
		{name: "fails", exit: 4, want: "gh release: exit status 4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, record := t.TempDir(), t.TempDir()
			standin.Write(t, dir, "gh", standin.Spec{Stdout: "downloaded\n", Stderr: "warned\n", Exit: tc.exit, Record: record})
			t.Setenv("PATH", dir)
			var stderr bytes.Buffer
			got := ""
			if err := runTool(t.Context(), &stderr, "gh", "release", "download"); err != nil {
				got = err.Error()
			}
			if got != tc.want {
				t.Errorf("runTool = %q, want %q", got, tc.want)
			}
			if stderr.String() != "downloaded\nwarned\n" {
				t.Errorf("stderr = %q, want both streams of the program", stderr.String())
			}
			if args, err := os.ReadFile(filepath.Join(record, "gh.args")); err != nil || string(args) != "release\ndownload\n" {
				t.Errorf("gh was given %q (%v), want release and download", args, err)
			}
		})
	}
}

// TestMain plays gh when runTool started this binary as its stand-in, and runs
// the tests otherwise.
func TestMain(m *testing.M) {
	standin.Main()
	os.Exit(m.Run())
}
