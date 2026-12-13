// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !unix

// download_dir_other_test.go covers the half of the directory a download is
// held in for the platforms that hold it through os.Root: that every call on
// a released directory is refused, and that the directory sync, which these
// platforms cannot perform, reports nothing.
package toolutil

import (
	"errors"
	"os"
	"testing"
)

// unusableDownloadDir is a held directory named dir whose handle has been
// released, which os.Root refuses every later call on with os.ErrClosed.
func unusableDownloadDir(t *testing.T, dir string) *downloadDir {
	t.Helper()
	held, err := openDownloadDir(dir)
	if err != nil {
		t.Fatalf("openDownloadDir(%q) error = %v", dir, err)
	}
	if err = held.close(); err != nil {
		t.Fatalf("close() error = %v", err)
	}
	return held
}

// TestDownloadDir_ReleasedHandle_EveryCallReportsIt verifies that each call on
// a held directory whose handle is gone returns an error instead of carrying
// on as if it had been done, and that the sync, which has nothing to flush
// here, answers nil whatever the handle.
func TestDownloadDir_ReleasedHandle_EveryCallReportsIt(t *testing.T) {
	held := unusableDownloadDir(t, t.TempDir())
	tests := []struct {
		name string
		call func() error
	}{
		{name: "create", call: func() error { _, err := held.create("new.txt"); return err }},
		{name: "rename", call: func() error { return held.rename("a.txt", "b.txt") }},
		{name: "remove", call: func() error { return held.remove("a.txt") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); !errors.Is(err, os.ErrClosed) {
				t.Errorf("%s on a released directory error = %v, want os.ErrClosed", tt.name, err)
			}
		})
	}
	if err := held.sync(); err != nil {
		t.Errorf("sync() error = %v, want nil", err)
	}
}
