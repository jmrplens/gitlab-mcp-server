// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package eebuild

import (
	"testing"

	"example.com/e2efake/test/e2e/internal/harness"
)

// TestPlanted_BuildAction_Clean names an action only an Enterprise Edition
// build has, which this package can run.
func TestPlanted_BuildAction_Clean(t *testing.T) {
	harness.DoVoid(harness.New(t).Session(), "release.evidence_create", nil)
}

// TestPlanted_PremiumInEEBuild_Reported names a Premium action where no
// license is.
func TestPlanted_PremiumInEEBuild_Reported(t *testing.T) {
	harness.DoVoid(harness.New(t).Session(), "merge_train.list", nil)
}
