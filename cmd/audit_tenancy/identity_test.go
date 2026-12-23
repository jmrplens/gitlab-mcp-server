// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// identity_test.go covers -compare-base and -compare-base-tree over a module
// of a few lines, built for real: the base exported from git, both sides
// built for linux/amd64 whatever the host, and the comparison's verdict.
package main

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// serverSource is the cmd/server of the stand-in module, printing message.
func serverSource(message string) string {
	return "package main\n\nimport \"os\"\n\nfunc main() { _, _ = os.Stdout.WriteString(\"" + message + "\\n\") }\n"
}

// writeModule writes the stand-in module into dir with a server printing
// message.
func writeModule(t *testing.T, dir, message string) {
	t.Helper()
	files := map[string]string{
		"go.mod":              "module example.com/identity\n\ngo 1.24\n",
		"cmd/server/main.go":  serverSource(message),
		"cmd/server/notes.md": "not Go\n",
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// gitRepo makes dir a repository holding the stand-in module as one commit,
// skipping the test where git or go is not installed. The commit also tracks
// a symbolic link, as the repository does under .claude, written into the
// index directly so that the host needs no right to create one.
func gitRepo(t *testing.T, dir string) {
	t.Helper()
	for _, tool := range []string{"git", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed here: %v", tool, err)
		}
	}
	writeModule(t, dir, "one")
	env := append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+filepath.Join(dir, "absent"), "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid")
	git := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		var stdout, stderr bytes.Buffer
		cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = dir, env, strings.NewReader(stdin), &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("git %s: %v\n%s", args[0], err, stderr.String())
		}
		return strings.TrimSpace(stdout.String())
	}
	git("", "init", "-q")
	git("", "add", ".")
	link := git("../cmd/server/notes.md", "hash-object", "-w", "--stdin")
	git("", "update-index", "--add", "--cacheinfo", "120000,"+link+",docs/notes.md")
	git("", "commit", "-q", "-m", "base")
}

// TestRunMain_CompareBase_SaysWhetherTheCodeMoved runs the proof against the
// commit the working tree started from: unchanged, the two builds hold the
// same code; with a string of the program changed, they do not.
func TestRunMain_CompareBase_SaysWhetherTheCodeMoved(t *testing.T) {
	dir := t.TempDir()
	gitRepo(t, dir)
	for _, tc := range []struct {
		name    string
		message string
		want    int
		says    string
	}{
		{name: "unchanged", message: "one", want: 0, says: "are identical in every allocated section"},
		{name: "changed", message: "two, which is longer", want: 1, says: "differ in"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeModule(t, dir, tc.message)
			var stdout, stderr bytes.Buffer
			if code := runMain([]string{"-dir", dir, "-compare-base", "HEAD"}, &stdout, &stderr); code != tc.want || !strings.Contains(stdout.String(), tc.says) {
				t.Errorf("runMain = %d with %q on stdout, want %d and %q; stderr:\n%s", code, stdout.String(), tc.want, tc.says, stderr.String())
			}
		})
	}
}

// TestRunMain_CompareBaseTree_BuildsTheTreeGiven runs the proof against a
// tree exported already, and checks that a base that cannot be exported or
// built fails with the reason.
func TestRunMain_CompareBaseTree_BuildsTheTreeGiven(t *testing.T) {
	dir := t.TempDir()
	gitRepo(t, dir)
	base := t.TempDir()
	writeModule(t, base, "one")
	var stdout, stderr bytes.Buffer
	if code := runMain([]string{"-dir", dir, "-compare-base-tree", base}, &stdout, &stderr); code != 0 {
		t.Errorf("runMain against the same tree exported = %d, want 0; stderr:\n%s", code, stderr.String())
	}
	for _, tc := range []struct {
		name string
		args []string
		says string
	}{
		{name: "a commit that does not exist", args: []string{"-compare-base", "no-such-ref"}, says: "exporting no-such-ref"},
		{name: "a tree with no server", args: []string{"-compare-base-tree", t.TempDir()}, says: "building ./cmd/server in"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var caseStderr bytes.Buffer
			if code := runMain(append([]string{"-dir", dir}, tc.args...), io.Discard, &caseStderr); code != 1 || !strings.Contains(caseStderr.String(), tc.says) {
				t.Errorf("runMain(%q) = %d with %q on stderr, want 1 and %q", tc.args, code, caseStderr.String(), tc.says)
			}
		})
	}
}

// TestRunMain_CompareBase_NothingToWorkWith_FailsWithTheReason checks that a
// proof that cannot start says what it lacks and passes nothing: a temporary
// directory, git to export the base with, and go to build either side.
func TestRunMain_CompareBase_NothingToWorkWith_FailsWithTheReason(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent")
	for _, tc := range []struct {
		name      string
		variables []string
		value     string
		args      []string
		says      []string
	}{
		{name: "no temporary directory", variables: []string{"TMPDIR", "TMP", "TEMP"}, value: absent, args: []string{"-compare-base", "HEAD"}, says: []string{absent}},
		{name: "no git", variables: []string{"PATH"}, args: []string{"-compare-base", "HEAD"}, says: []string{"exporting HEAD: ", `"git"`, "not found"}},
		{name: "no go", variables: []string{"PATH"}, args: []string{"-compare-base-tree", t.TempDir()}, says: []string{"building ./cmd/server in ", `"go"`, "not found"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, name := range tc.variables {
				t.Setenv(name, tc.value)
			}
			var stdout, stderr bytes.Buffer
			if code := runMain(append([]string{"-dir", "."}, tc.args...), &stdout, &stderr); code != 1 || stdout.Len() != 0 {
				t.Errorf("runMain(%q) = %d with %q on stdout, want 1 and no verdict", tc.args, code, stdout.String())
			}
			for _, part := range tc.says {
				if !strings.Contains(stderr.String(), part) {
					t.Errorf("stderr = %q, want it to say %q", stderr.String(), part)
				}
			}
		})
	}
}

// TestExtractTar_WhatCannotBeWritten_IsAnError checks that an export that does
// not land whole is an error rather than a tree missing a file, which would
// build to other code, or to none, and be read as a verdict: a destination
// that is no directory, a stream that is no archive, one cut short inside a
// file, and a file whose name a directory of the archive already holds.
func TestExtractTar_WhatCannotBeWritten_IsAnError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	whole := tarOf(t, &tar.Header{Name: "a.txt", Typeflag: tar.TypeReg, Mode: 0o644, Size: 4}).Bytes()
	const headerAndTwoBytes = 512 + 2
	for _, tc := range []struct {
		name    string
		archive io.Reader
		dest    string
		want    error
	}{
		{name: "the destination is a file", archive: bytes.NewReader(whole), dest: file},
		{name: "no archive", archive: strings.NewReader(strings.Repeat("x", 1024)), dest: t.TempDir(), want: tar.ErrHeader},
		{name: "cut short inside a file", archive: bytes.NewReader(whole[:headerAndTwoBytes]), dest: t.TempDir(), want: io.ErrUnexpectedEOF},
		{
			name: "a directory holds the file's name",
			archive: tarOf(t,
				&tar.Header{Name: "a/", Typeflag: tar.TypeDir, Mode: 0o755},
				&tar.Header{Name: "a", Typeflag: tar.TypeReg, Mode: 0o644, Size: 4}),
			dest: t.TempDir(),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := extractTar(tc.archive, tc.dest)
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Errorf("extractTar = %v, want an error wrapping %v", err, tc.want)
			}
		})
	}
}

// TestExtractTar_ADestinationThatCannotBeOpened_IsAnError checks that a
// directory that is there and may not be read is an error, not a base with
// nothing in it.
func TestExtractTar_ADestinationThatCannotBeOpened_IsAnError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a system and a user file permissions bind")
	}
	dest := filepath.Join(t.TempDir(), "closed")
	if err := os.Mkdir(dest, 0); err != nil {
		t.Fatal(err)
	}
	if err := extractTar(tarOf(t), dest); !errors.Is(err, os.ErrPermission) {
		t.Errorf("extractTar into a directory nobody may read = %v, want a permission error", err)
	}
}

// tarOf builds a tar stream of entries, each regular file holding "data".
func tarOf(t *testing.T, entries ...*tar.Header) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, h := range entries {
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := w.Write([]byte("data")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

// TestExtractTar_ALinkAlreadyInTheTree_LeadsNoWriteOutside checks that an
// entry below a symbolic link the destination already holds is refused when
// the link points outside it, for a file and for a directory, and that
// nothing is written on the other side.
func TestExtractTar_ALinkAlreadyInTheTree_LeadsNoWriteOutside(t *testing.T) {
	for _, tc := range []struct {
		name  string
		entry *tar.Header
	}{
		{name: "a file", entry: &tar.Header{Name: "out/file.txt", Typeflag: tar.TypeReg, Mode: 0o644, Size: 4}},
		{name: "a directory", entry: &tar.Header{Name: "out/dir/", Typeflag: tar.TypeDir, Mode: 0o755}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dest, outside := t.TempDir(), t.TempDir()
			if err := os.Symlink(outside, filepath.Join(dest, "out")); err != nil {
				t.Skipf("this system does not let the test create a symbolic link: %v", err)
			}
			if err := extractTar(tarOf(t, tc.entry), dest); err == nil {
				t.Errorf("extractTar of %s through a link that leaves the tree = nil, want it refused", tc.entry.Name)
			}
			written, err := os.ReadDir(outside)
			if err != nil {
				t.Fatal(err)
			}
			if len(written) != 0 {
				t.Errorf("the directory outside the tree holds %v, want nothing", written)
			}
		})
	}
}

// TestExtractTar_AnEntryOutsideTheTree_IsRefused checks that a name that
// climbs out of the destination is refused rather than written, that
// directories and files inside it are written, and that a symbolic link is
// left out rather than created.
func TestExtractTar_AnEntryOutsideTheTree_IsRefused(t *testing.T) {
	dest := t.TempDir()
	good := tarOf(
		t,
		&tar.Header{Name: "a/", Typeflag: tar.TypeDir, Mode: 0o755},
		&tar.Header{Name: "a/b.txt", Typeflag: tar.TypeReg, Mode: 0o644, Size: 4},
		&tar.Header{Name: "a/link.txt", Typeflag: tar.TypeSymlink, Linkname: "b.txt", Mode: 0o777},
	)
	if err := extractTar(good, dest); err != nil {
		t.Fatalf("extractTar = %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "a", "b.txt")); err != nil || string(data) != "data" {
		t.Errorf("a/b.txt = %q (%v), want %q", data, err, "data")
	}
	if _, err := os.Lstat(filepath.Join(dest, "a", "link.txt")); !os.IsNotExist(err) {
		t.Errorf("the symbolic link a/link.txt was written (Lstat: %v), want it left out", err)
	}
	bad := tarOf(t, &tar.Header{Name: "../escape.txt", Typeflag: tar.TypeReg, Mode: 0o644, Size: 4})
	if err := extractTar(bad, dest); err == nil || !strings.Contains(err.Error(), "outside the tree") {
		t.Errorf("extractTar of ../escape.txt = %v, want it refused", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dest), "escape.txt")); err == nil {
		t.Error("the entry outside the tree was written")
	}
}
