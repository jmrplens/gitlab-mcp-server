// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// holdPath puts a directory with a file in it where a file would be, which
// is what makes a removal fail for root and for anyone else alike.
func holdPath(t *testing.T, path string) {
	t.Helper()
	writeFile(t, filepath.Join(path, "held"), "x")
}

// TestRemoveStale_Files_AreGoneOrNamed holds the removal of what an earlier
// run left to passing over a file that is not there, removing the others, and
// naming the one it could not remove rather than going on in silence.
func TestRemoveStale_Files_AreGoneOrNamed(t *testing.T) {
	to := newTestOrchestrator(t, nil)
	missing, stale, held := filepath.Join(to.root, "missing"), filepath.Join(to.root, "stale"), filepath.Join(to.root, "held")
	writeFile(t, stale, "an earlier run's\n")
	if !to.removeStale(missing, stale) || to.errOut.Len() != 0 {
		t.Fatalf("removeStale failed over files it could remove: %q", to.errOut)
	}
	assertPaths(t, false, stale)

	holdPath(t, held)
	writeFile(t, stale, "an earlier run's\n")
	if to.removeStale(held, stale) {
		t.Fatal("removeStale passed over a file that is still there")
	}
	assertPaths(t, false, stale)
	assertLines(t, to.errOut.String(), []string{"ERROR: an earlier run's " + held + " could not be removed, and would be read as this run's: "}, []string{stale})
}

// TestWritePrivateFile_FileAlreadyThere_LosesItsMode holds what is written to
// being readable by its owner alone, also over a file everyone could read,
// with no temporary file left, and a path that cannot be written to the error.
func TestWritePrivateFile_FileAlreadyThere_LosesItsMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "file")
	writeFile(t, path, "an earlier run's\n")
	if err := os.Chmod(path, 0o644); err != nil { // #nosec G302 -- the readable file is the case.
		t.Fatal(err)
	}
	if err := writePrivateFile(path, "this run's\n"); err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(path)
	if string(content) != "this run's\n" {
		t.Fatalf("content = %q", content)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 && filepath.Separator == '/' {
		t.Fatalf("mode = %v, want the owner alone", mode)
	}

	held := filepath.Join(dir, "nested", "held")
	holdPath(t, held)
	if writePrivateFile(held, "x") == nil {
		t.Fatal("writePrivateFile over a directory succeeded")
	}
	if writePrivateFile(filepath.Join(path, "below"), "x") == nil {
		t.Fatal("writePrivateFile below a file succeeded")
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp.") {
			t.Fatalf("%s was left", entry.Name())
		}
	}
}
