// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// serverPackage is the program the identity proof builds on both sides.
const serverPackage = "./cmd/server"

// identityBuildFlags are the flags both sides are built with: nothing that
// names the directory, the commit or the build may differ between two builds
// of the same code.
var identityBuildFlags = []string{"-trimpath", "-buildvcs=false", "-ldflags=-buildid= -s -w"}

// runIdentity is -compare-base and -compare-base-tree: it builds the server
// at the base, a commit exported with git archive or a tree exported already,
// and in the working tree at dir, both for linux/amd64 without cgo whatever
// the host, since the comparison reads ELF, and compares the two with
// [runCompare]. It returns 1 when either could not be built or the base could
// not be exported, and what the comparison decides otherwise.
func runIdentity(ctx context.Context, dir, base, baseTree string, stdout, stderr io.Writer) int {
	work, err := os.MkdirTemp("", toolName+"-identity-")
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", toolName, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(work) }()
	name := baseTree
	if baseTree == "" {
		name = base
		baseTree = filepath.Join(work, "base")
		if err = exportCommit(ctx, dir, base, baseTree); err != nil {
			fmt.Fprintf(stderr, "%s: exporting %s: %v\n", toolName, base, err)
			return 1
		}
	}
	fmt.Fprintf(stderr, "building %s at %s and in the working tree\n", serverPackage, name)
	baseBin, headBin := filepath.Join(work, "base.bin"), filepath.Join(work, "head.bin")
	for _, side := range []struct{ dir, out string }{{baseTree, baseBin}, {dir, headBin}} {
		if err = buildServer(ctx, side.dir, side.out, stderr); err != nil {
			fmt.Fprintf(stderr, "%s: building %s in %s: %v\n", toolName, serverPackage, side.dir, err)
			return 1
		}
	}
	return runCompare([]string{baseBin, headBin}, stdout, stderr)
}

// buildServer builds the server in dir into out, for the system the
// comparison reads.
func buildServer(ctx context.Context, dir, out string, stderr io.Writer) error {
	bin, err := exec.LookPath("go")
	if err != nil {
		return err
	}
	args := append(append([]string{"build"}, identityBuildFlags...), "-o", out, serverPackage)
	cmd := exec.CommandContext(ctx, bin, args...) //#nosec G204 -- go from PATH, with arguments this file builds
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, stderr, stderr
	cmd.Env = append(os.Environ(), "GOOS="+judgedGOOS, "GOARCH="+judgedGOARCH, "CGO_ENABLED=0")
	return cmd.Run()
}

// exportCommit writes the tree of commit ref of the repository at dir into
// dest with git archive, as a checkout would hold it and with no worktree.
func exportCommit(ctx context.Context, dir, ref, dest string) error {
	bin, err := exec.LookPath("git")
	if err != nil {
		return err
	}
	var archive, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, "archive", "--format=tar", ref) //#nosec G204 -- git from PATH, archiving the ref the caller named
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, &archive, &stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("git archive: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return extractTar(&archive, dest)
}

// extractTar writes the directories and files of the tar stream r below
// dest, refusing an entry whose name would land outside it. A symbolic link
// is left out: the repository tracks some (the agent and skill links under
// .claude), building ./cmd/server reads none of them, and os.Symlink fails on
// a Windows machine without Developer Mode or elevation, which would stop
// the proof at the first one. Every write goes through an [os.Root] opened on
// dest, so a link already there cannot lead one outside either.
func extractTar(r io.Reader, dest string) error {
	if err := os.MkdirAll(dest, 0o750); err != nil {
		return err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	reader := tar.NewReader(r)
	for {
		var header *tar.Header
		header, err = reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.FromSlash(header.Name)
		if !filepath.IsLocal(name) {
			return fmt.Errorf("the archive names %q, which is outside the tree", header.Name)
		}
		switch header.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o750)
		case tar.TypeReg:
			err = writeEntry(root, name, reader, header.FileInfo().Mode().Perm())
		}
		if err != nil {
			return err
		}
	}
}

// writeEntry writes the file of the archive called name below root.
func writeEntry(root *os.Root, name string, r io.Reader, mode os.FileMode) error {
	if err := root.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		return err
	}
	file, err := root.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode|0o600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(file, r); err != nil { //#nosec G110 -- the archive is git's own export of the caller's repository
		_ = file.Close()
		return err
	}
	return file.Close()
}
