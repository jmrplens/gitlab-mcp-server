// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

// tier_reask_test.go holds, on the real binary, that a stdio process whose tier
// probe met a step GitLab did not answer serves the tier detected so far and
// asks it again rather than telling the operator to restart the client (issue
// 1822). The move itself, which re-registers the catalog in place and sends the
// client a tools list-changed notification, runs on the pool's minute schedule
// and is held by the in-process cmd/server tests; here the real binary's wiring
// and the operator-facing warning are what is held.
package stdioe2e

import (
	"strings"
	"testing"
	"time"
)

// TestTierReask_AProvisionalStart_AsksAgainWithoutTellingTheClientToRestart
// starts the real binary against an instance whose license read answers 502, a
// step the tier probe did not read, so the detected tier is provisional. The
// start must serve the catalog, warn that it asks the tier again, name
// GITLAB_MCP_TIER as the lever, and no longer tell the operator to restart the
// client; and the re-ask loop must announce itself.
func TestTierReask_AProvisionalStart_AsksAgainWithoutTellingTheClientToRestart(t *testing.T) {
	fake := startFakeGitLab(t)
	// A license the probe could not read leaves the tier provisional, which is
	// what starts the re-ask loop. Set before the server starts.
	fake.licenseUnread.Store(true)
	s := startSession(t, baseEnv(fake.URL))

	// Drive the handshake and a listing so the startup goroutine has run.
	if _, listed := s.call(t, request(1, "tools/list", ""))["result"]; !listed {
		t.Fatal("tools/list was not answered with the catalog")
	}

	warning := s.waitForStderr(t, "the stdio process serves this provisional licensing tier and asks it again", 20*time.Second)
	if !strings.Contains(warning, "GITLAB_MCP_TIER") {
		t.Errorf("the provisional-tier warning does not name GITLAB_MCP_TIER\nstderr: %s", warning)
	}
	if strings.Contains(warning, "restart") {
		t.Errorf("the provisional-tier warning still tells the operator to restart the client\nstderr: %s", warning)
	}

	// The re-ask loop announces that it will ask the tier again, which is the
	// wiring issue 1822 adds to the real binary.
	s.waitForStderr(t, "the licensing tier and the build of the instance will be asked again until both are read", 20*time.Second)
}
