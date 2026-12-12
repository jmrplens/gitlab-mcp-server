// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !windows

package toolutil

import (
	"errors"
	"path/filepath"
	"testing"
)

// TestDescriptorOnRootVolume_WhereTheNamingNeverFails_TellsNoVolume verifies
// the half of descriptorOnRootVolume for the platforms whose descriptorPath
// never answers with an error tells no volume, so a file that ever reached it
// would be refused rather than taken to lie on the root's volume.
func TestDescriptorOnRootVolume_WhereTheNamingNeverFails_TellsNoVolume(t *testing.T) {
	same, err := descriptorOnRootVolume(nil, 1)
	if same || !errors.Is(err, errVolumeUntold) {
		t.Errorf("descriptorOnRootVolume() = %v, %v; want no volume told", same, err)
	}
}

// TestHoldRoot_OffWindows_TellsNoVolume verifies an allowed directory held
// off Windows carries no volume serial number, with the reason, so a file no
// descriptor can name is refused before its own volume is asked. The root is
// held as it resolves, as the allowed directories are: macOS's temp directory
// lies under /var, a symlink to /private/var, which the walk of the root's
// names refuses to follow.
func TestHoldRoot_OffWindows_TellsNoVolume(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	held := holdRoot(root)
	if held.serial != 0 || !errors.Is(held.serialErr, errVolumeUntold) {
		t.Errorf("holdRoot() = %+v; want no volume told", held)
	}
}
