// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !windows

package toolutil

import (
	"errors"
	"testing"
)

// TestDescriptorOnRootVolume_WhereTheNamingNeverFails_TellsNoVolume verifies
// the half of descriptorOnRootVolume for the platforms whose descriptorPath
// never answers with an error tells no volume, so a file that ever reached it
// would be refused rather than taken to lie on the root's volume.
func TestDescriptorOnRootVolume_WhereTheNamingNeverFails_TellsNoVolume(t *testing.T) {
	same, err := descriptorOnRootVolume(nil, t.TempDir())
	if same || !errors.Is(err, errVolumeUntold) {
		t.Errorf("descriptorOnRootVolume() = %v, %v; want no volume told", same, err)
	}
}
