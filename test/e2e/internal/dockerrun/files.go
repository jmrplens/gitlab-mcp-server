// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// files.go is how the orchestrator removes what an earlier run left and
// writes what only its owner may read. A file it could not remove is never
// passed over in silence: the stamps and reports of one run are read back by
// name, so one left standing would be read as the next run's.

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// removeFile removes a file that may not be there, and returns why one that
// is there could not be removed.
func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) { // #nosec G703 -- a report or stamp the run itself names.
		return err
	}
	return nil
}

// removeStale removes the files an earlier run may have left under this run's
// names and reports whether none is left, naming each one that is. A run that
// went on with one would have it read as its own: a stamp would vouch for a
// profile it was not written for, and a stream would be judged as a pass that
// was never made.
func (o *orchestrator) removeStale(paths ...string) bool {
	gone := true
	for _, path := range paths {
		if err := removeFile(path); err != nil {
			fmt.Fprintf(o.stderr, "ERROR: an earlier run's %s could not be removed, and would be read as this run's: %v\n", path, err)
			gone = false
		}
	}
	return gone
}

// nonEmptyFile reports whether a file holds anything but whitespace.
func nonEmptyFile(path string) bool {
	content, err := os.ReadFile(path) // #nosec G304,G703 -- a path the run was configured with.
	return err == nil && strings.TrimSpace(string(content)) != ""
}

// writePrivateFile writes a file only its owner can read, whatever mode a file
// already there has: it writes another beside it and renames it over, so a
// file an earlier run left readable by everyone does not lend its mode to the
// credentials written now, and a reader never sees half of one.
func writePrivateFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp.")
	if err != nil {
		return err
	}
	_, err = tmp.WriteString(content)
	if err == nil {
		err = tmp.Chmod(0o600)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return errors.Join(err, removeFile(tmp.Name()))
	}
	return nil
}
