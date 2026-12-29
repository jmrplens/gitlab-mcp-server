// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// main_test.go declares what this package needs of the instance it runs on: an
// Enterprise Edition build, licensed or not. Against Community Edition the
// harness refuses the whole package and names the target that provides one.

package eebuild

import (
	"os"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestMain hands the package to the harness with the EnterpriseBuild
// requirement.
func TestMain(m *testing.M) {
	os.Exit(harness.Main(m, harness.EnterpriseBuild))
}
