// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// seeds_test.go pins the variable name a consumer slot reads its seed from,
// which has to agree with what the Docker orchestrator writes.

package fixture

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// settingsEnv is a detached Env carrying the given settings, for the readers
// that answer from the run's configuration and never reach GitLab.
func settingsEnv(t *testing.T, settings map[string]string) *harness.Env {
	t.Helper()
	_, e := configuredStub(t, settings, false)
	return e
}

// skippedBy runs read in a subtest of its own and reports whether that
// subtest was skipped before read returned, which is how a reader says a run
// lacks what it needs.
func skippedBy(t *testing.T, settings map[string]string, read func(e *harness.Env)) bool {
	t.Helper()
	var inner *testing.T
	returned := false
	t.Run("reader", func(t *testing.T) {
		inner = t
		read(settingsEnv(t, settings))
		returned = true
	})
	return inner.Skipped() && !returned
}

// TestSeedReaders_Provisioned_AnswerTheSlotOfThisPackageAndSurface checks the
// seed readers over a run whose orchestrator wrote the slots: each answers
// the value of the detached package's slot on the surface asked for.
func TestSeedReaders_Provisioned_AnswerTheSlotOfThisPackageAndSurface(t *testing.T) {
	surface := harness.SurfaceMeta
	slot := func(seed Seed) string { return seedKey(seed, "detached", surface) }
	e := settingsEnv(t, map[string]string{
		slot(SeedRegistryProject):      "group/registry",
		slot(SeedPendingApproveUserID): "41",
		slot(SeedPendingRejectUserID):  "42",
		SettingDBMigrationVersion:      "20261101000000",
		SettingBatchedMigrationID:      "7",
		SettingZoektNodeID:             "3",
		SettingRootToken:               "glpat-root",
	})

	if value, ok := SeedValue(e, SeedRegistryProject, surface); value != "group/registry" || !ok {
		t.Errorf("SeedValue() = %q, %t; want the registry project slot", value, ok)
	}
	if got := RegistryProject(e, surface); got != "group/registry" {
		t.Errorf("RegistryProject() = %q, want group/registry", got)
	}
	if approve, reject := PendingApprovalUsers(e, surface); approve != 41 || reject != 42 {
		t.Errorf("PendingApprovalUsers() = %d, %d; want 41 and 42", approve, reject)
	}
	if got := DBMigrationVersion(e); got != "20261101000000" {
		t.Errorf("DBMigrationVersion() = %q, want the seeded version", got)
	}
	if got := BatchedMigrationID(e); got != 7 {
		t.Errorf("BatchedMigrationID() = %d, want the seeded ID", got)
	}
	if got := ZoektNodeID(e); got != 3 {
		t.Errorf("ZoektNodeID() = %d, want the seeded ID", got)
	}
	if got := RootToken(e); got != "glpat-root" {
		t.Errorf("RootToken() = %q, want the recorded token", got)
	}
}

// TestSeedReaders_Unprovisioned_SkipTheTestThatAsked checks that each reader
// skips its test on a run whose orchestrator wrote nothing, rather than
// handing back an empty value a case would act on.
func TestSeedReaders_Unprovisioned_SkipTheTestThatAsked(t *testing.T) {
	cases := []struct {
		name string
		read func(e *harness.Env)
	}{
		{name: "seed", read: func(e *harness.Env) { RequireSeed(e, SeedRegistryProject, harness.SurfaceDynamic) }},
		{name: "pending users", read: func(e *harness.Env) { PendingApprovalUsers(e, harness.SurfaceDynamic) }},
		{name: "migration", read: func(e *harness.Env) { DBMigrationVersion(e) }},
		{name: "batched migration", read: func(e *harness.Env) { BatchedMigrationID(e) }},
		{name: "zoekt node", read: func(e *harness.Env) { ZoektNodeID(e) }},
		{name: "root token", read: func(e *harness.Env) { RootToken(e) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !skippedBy(t, nil, tc.read) {
				t.Errorf("the %s reader did not skip its test on a run with nothing seeded", tc.name)
			}
		})
	}
}

// TestSeedKey_Slots_SpellTheShellSuffix checks that the key for a package
// and surface is what the orchestrator's seedSlotSuffix produces for the slot
// "package:surface": upper case, separators to underscores.
func TestSeedKey_Slots_SpellTheShellSuffix(t *testing.T) {
	cases := []struct {
		name    string
		seed    Seed
		pkg     string
		surface harness.Surface
		want    string
	}{
		{name: "registry on common individual", seed: SeedRegistryProject, pkg: "common", surface: harness.SurfaceIndividual, want: "E2E_REGISTRY_PROJECT_COMMON_INDIVIDUAL"},
		{name: "approve on common meta", seed: SeedPendingApproveUserID, pkg: "common", surface: harness.SurfaceMeta, want: "E2E_PENDING_APPROVE_USER_ID_COMMON_META"},
		{name: "reject on common dynamic", seed: SeedPendingRejectUserID, pkg: "common", surface: harness.SurfaceDynamic, want: "E2E_PENDING_REJECT_USER_ID_COMMON_DYNAMIC"},
		{name: "a package with a dash", seed: SeedRegistryProject, pkg: "ee-extra", surface: harness.SurfaceMeta, want: "E2E_REGISTRY_PROJECT_EE_EXTRA_META"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := seedKey(testCase.seed, testCase.pkg, testCase.surface); got != testCase.want {
				t.Errorf("seedKey() = %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestSlotSuffix_Separators_BecomeUnderscores checks the shell's tr on its
// own: colons and dashes both become underscores, and the case is upper.
func TestSlotSuffix_Separators_BecomeUnderscores(t *testing.T) {
	if got, want := slotSuffix("common:individual"), "COMMON_INDIVIDUAL"; got != want {
		t.Errorf("slotSuffix(common:individual) = %q, want %q", got, want)
	}
	if got, want := slotSuffix("read-only"), "READ_ONLY"; got != want {
		t.Errorf("slotSuffix(read-only) = %q, want %q", got, want)
	}
}
