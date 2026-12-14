// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// orbit_test.go pins what of Orbit a self-managed instance is served: the
// three administrator writes GitLab offers there and refuses on GitLab.com,
// and nothing else, since this server keeps the reads and the group and user
// writes on GitLab.com (issues 1225 and 2083). Every name is a string rather
// than a typed action ID on purpose: the reads are absent from the catalog a
// self-managed instance builds, so a constant naming one would be refused by
// the static gate as not a catalog action, and a constant naming one of the
// three writes would read to that gate as a scenario running it, which this
// one does not do (cmd/audit_e2e_coverage/exemptions.go says why).

package ee

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The two spellings the Orbit group has: the tool names on the meta and
// individual surfaces, and the action IDs on the dynamic one.
const (
	orbitToolPrefix   = "gitlab_orbit"
	orbitActionPrefix = "orbit."
)

// selfManagedOrbitTools holds every Orbit tool a self-managed session may
// list: the meta-tool and the individual tools of the three administrator
// writes.
var selfManagedOrbitTools = map[string]bool{
	"gitlab_orbit":                      true,
	"gitlab_orbit_instance_start_trial": true,
	"gitlab_orbit_exclude_group":        true,
	"gitlab_orbit_unexclude_group":      true,
}

// selfManagedOrbitActions holds every Orbit action a self-managed session may
// list: the three administrator writes.
var selfManagedOrbitActions = map[string]bool{
	"orbit.instance_start_trial": true,
	"orbit.exclude_group":        true,
	"orbit.unexclude_group":      true,
}

// TestOrbit_SelfManaged_ServesOnlyTheAdministratorWrites lists what every
// surface serves and checks that no Orbit tool or action but the three
// administrator writes is among them on a self-managed instance, whatever
// its tier.
//
// Replaces: TestEnterpriseOrbit_NotRegisteredOnSelfManaged
func TestOrbit_SelfManaged_ServesOnlyTheAdministratorWrites(t *testing.T) {
	e := harness.New(t)
	if e.Client().IsGitLabDotCom() {
		e.Skipf("GitLab.com is served the Orbit reads, and this scenario asserts their absence elsewhere")
	}

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)

		for _, tool := range s.Tools() {
			if strings.HasPrefix(tool, orbitToolPrefix) && !selfManagedOrbitTools[tool] {
				e.T.Errorf("the %s session serves the tool %s on a self-managed instance", surface, tool)
			}
		}
		for _, action := range s.Actions() {
			if strings.HasPrefix(string(action), orbitActionPrefix) && !selfManagedOrbitActions[string(action)] {
				e.T.Errorf("the %s session serves the action %s on a self-managed instance", surface, action)
			}
		}
	})
}
