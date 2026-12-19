// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// seeds.go reads the state the Docker orchestrator provisioned before the
// run: the objects a test consumes and cannot make for itself.
//
// A seed is provisioned per consumer, one copy for each package and surface
// that eats it, because a destructive scenario consumes its seed: a registry
// tag deleted on the individual surface is not there for the meta run, and
// whichever ran second would have to skip. The consumer slot is therefore
// part of the variable name, and a test reads its own copy by naming the
// surface it runs on. The one seed that cannot be multiplied, the pending
// schema migration, has no slot and is used on one surface only.

package fixture

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// Seed names a per-consumer seed, as the variable name it is provisioned
// under before the consumer suffix.
type Seed string

// The per-consumer seeds the Docker orchestrator provisions.
const (
	// SeedRegistryProject is the path of a project whose container registry
	// holds the tags seed-a and seed-b.
	SeedRegistryProject Seed = "E2E_REGISTRY_PROJECT"
	// SeedPendingApproveUserID is the ID of a user in the
	// blocked_pending_approval state, for the approve scenario to approve.
	SeedPendingApproveUserID Seed = "E2E_PENDING_APPROVE_USER_ID"
	// SeedPendingRejectUserID is its sibling, for the reject scenario.
	SeedPendingRejectUserID Seed = "E2E_PENDING_REJECT_USER_ID"
)

// The seeds provisioned once per instance rather than per consumer.
const (
	// SettingDBMigrationVersion is the version of a schema migration the
	// orchestrator made pending, for the db_migration_mark happy path. An
	// instance has one schema_migrations table, so there is one of these,
	// and its scenario runs on one surface with OnSurfaces and this reason.
	SettingDBMigrationVersion = "E2E_DB_MIGRATION_VERSION"
	// SettingBatchedMigrationID is the ID of a finished batched background
	// migration the orchestrator wrote, for the routes that name one. No
	// scenario changes it (GitLab refuses to pause or resume a finished
	// one), so every surface reads the one row.
	SettingBatchedMigrationID = "E2E_BATCHED_MIGRATION_ID"
	// SettingZoektNodeID is the ID of an offline Zoekt node the orchestrator
	// wrote on an EE instance, for the routes that name a node. Zoekt never
	// schedules work on an offline node, so every surface can assign a
	// namespace of its own to it and remove it again.
	SettingZoektNodeID = "E2E_ZOEKT_NODE_ID"
	// SettingRootToken is the root user's token the orchestrator created,
	// for a scenario that needs an administrator other than the run's own.
	SettingRootToken = "E2E_ROOT_TOKEN" //nolint:gosec // G101: the name of the setting that holds a token, not a token
)

// SeedValue returns the value provisioned for seed, for this package on the
// given surface, and whether it was provisioned at all.
func SeedValue(e *harness.Env, seed Seed, surface harness.Surface) (string, bool) {
	value := e.Setting(seedKey(seed, e.Package(), surface))
	return value, value != ""
}

// RequireSeed returns the value provisioned for seed on the given surface,
// skipping the test with the variable's name when there is none: a seed the
// orchestrator could not create is reported as absent rather than as a
// failure of the action that would have consumed it.
func RequireSeed(e *harness.Env, seed Seed, surface harness.Surface) string {
	e.T.Helper()

	value, provisioned := SeedValue(e, seed, surface)
	if !provisioned {
		e.Skipf("seed %s is not provisioned for this run; the Docker orchestrator writes it into test/e2e/.env.docker", seedKey(seed, e.Package(), surface))
	}
	return value
}

// seedKey builds the variable name one consumer slot reads a seed from:
// the seed, the package and the surface, uppercased and joined with
// underscores, which is what the Docker orchestrator's seedSlotSuffix
// produces for a "package:surface" slot.
func seedKey(seed Seed, pkg string, surface harness.Surface) string {
	return string(seed) + "_" + slotSuffix(pkg) + "_" + slotSuffix(surface.String())
}

// slotSuffix spells one half of a consumer slot the way the orchestrator
// does: in upper case, with every separator turned into an underscore.
func slotSuffix(part string) string {
	replacer := strings.NewReplacer(":", "_", "-", "_")
	return strings.ToUpper(replacer.Replace(part))
}

// RegistryProject returns the path of the registry seed project provisioned
// for this package on surface, skipping the test when there is none.
func RegistryProject(e *harness.Env, surface harness.Surface) string {
	e.T.Helper()
	return RequireSeed(e, SeedRegistryProject, surface)
}

// PendingApprovalUsers returns the IDs of the two users seeded in the
// pending-approval state for this package on surface: one to approve, one to
// reject. The test is skipped when either is missing, since the pair is
// provisioned together.
func PendingApprovalUsers(e *harness.Env, surface harness.Surface) (approveID, rejectID int64) {
	e.T.Helper()

	approveID = seedID(e, SeedPendingApproveUserID, surface)
	rejectID = seedID(e, SeedPendingRejectUserID, surface)
	return approveID, rejectID
}

// seedID reads a seed that must be a numeric identifier.
func seedID(e *harness.Env, seed Seed, surface harness.Surface) int64 {
	e.T.Helper()

	value := RequireSeed(e, seed, surface)
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		e.T.Fatalf("seed %s is %q, and the Docker orchestrator writes a numeric user ID there", seedKey(seed, e.Package(), surface), value)
	}
	return id
}

// DBMigrationVersion returns the version of the schema migration the
// orchestrator made pending, skipping the test when it could not.
func DBMigrationVersion(e *harness.Env) string {
	e.T.Helper()

	version := e.Setting(SettingDBMigrationVersion)
	if version == "" {
		e.Skipf("%s is not set: the Docker orchestrator could not seed a pending schema migration", SettingDBMigrationVersion)
	}
	return version
}

// BatchedMigrationID returns the ID of the finished batched background
// migration the orchestrator wrote, skipping the test when there is none or
// what was recorded is not an ID.
func BatchedMigrationID(e *harness.Env) int64 {
	e.T.Helper()

	id, err := strconv.ParseInt(e.Setting(SettingBatchedMigrationID), 10, 64)
	if err != nil {
		e.Skipf("%s is not a batched background migration ID: the Docker orchestrator could not seed one", SettingBatchedMigrationID)
	}
	return id
}

// ZoektNodeID returns the ID of the offline Zoekt node the orchestrator
// wrote, skipping the test when there is none or what was recorded is not
// an ID.
func ZoektNodeID(e *harness.Env) int64 {
	e.T.Helper()

	id, err := strconv.ParseInt(e.Setting(SettingZoektNodeID), 10, 64)
	if err != nil {
		e.Skipf("%s is not a Zoekt node ID: the Docker orchestrator seeds one only on an EE instance", SettingZoektNodeID)
	}
	return id
}

// RootToken returns the root user's token the orchestrator recorded,
// skipping the test when the run has none.
func RootToken(e *harness.Env) string {
	e.T.Helper()

	token := e.Setting(SettingRootToken)
	if token == "" {
		e.Skipf("%s is not set: only the Docker orchestrator records one", SettingRootToken)
	}
	return token
}
