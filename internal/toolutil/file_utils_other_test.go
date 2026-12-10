// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !unix

// file_utils_other_test.go covers the half of file_utils_other.go that has an
// answer to check, on the platforms that build it, and holds the helpers the
// shared tests need from them.
package toolutil

import (
	"fmt"
	"os/exec"
	"testing"
)

// TestRefuseWritableArchive_AnyMode_IsAccepted verifies an import archive is
// never refused for its permission bits where Go synthesizes them from the
// read-only attribute: 0666, which a Unix half refuses, is what every file
// Windows lets anybody write reports, and what one only its owner may write
// reports too.
func TestRefuseWritableArchive_AnyMode_IsAccepted(t *testing.T) {
	t.Parallel()
	const canonical = `C:\imports\project-export.tar.gz`
	if got, err := refuseWritableArchive(canonical, modeOnlyInfo{mode: 0o666}); got != canonical || err != nil {
		t.Errorf("refuseWritableArchive(0666) = %q, %v; want %q accepted", got, err, canonical)
	}
}

// linkDirectory makes link a junction to the directory target, which is the
// swap a local user able to write in an allowed root can make on Windows of a
// directory above a file being uploaded or imported: unlike a symlink, a
// junction needs no privilege, and Go has no call that makes one.
func linkDirectory(t *testing.T, target, link string) error {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		return fmt.Errorf("mklink /J: %w: %s", err, out)
	}
	return nil
}

// pointTempDirAt makes dir the OS temp directory for the rest of the test,
// which is one of the allowed roots, and the working directory the roots are
// read from, the other implicit one, so a directory beside it lies outside
// them all even when the test's temporary directories are made below the
// working directory. GetTempPath2 reads TMP first and TEMP after it.
func pointTempDirAt(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("TMP", dir)
	t.Setenv("TEMP", dir)
	replaceForTest(t, &workingDir, func() (string, error) { return dir, nil })
}
