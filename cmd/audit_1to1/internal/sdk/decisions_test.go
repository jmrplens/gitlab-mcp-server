// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Tests for the two human-maintained adjudication tables. They check the shape
// an entry must have, not the judgement it records: a category from the agreed
// vocabulary, a reason long enough to be evidence rather than a shrug, and keys
// that name something real. A table nobody can check is how an audit turns into
// a list of assertions.

package sdk

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/shared"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/graphqlschema"
)

// minReasonLength is the shortest a reason can be and still say why. It is a
// smell test, not a measurement: "n/a" and "see above" fall under it, every
// real entry clears it comfortably.
const minReasonLength = 40

// TestDeclaredServices_Entries_CarryAKnownCategoryAndEvidence verifies every
// service declaration is well formed: a category from the agreed set, a
// substantial reason, and a key that is a bare service name rather than a
// Client struct field or an interface name. COVERED_RAW is not in the set: a
// service a raw request stands in for is declared by the waits entry that
// holds the request to the pinned SDK, and only from there.
func TestDeclaredServices_Entries_CarryAKnownCategoryAndEvidence(t *testing.T) {
	known := map[string]bool{
		coveredGraphQL: true, supersededUpstream: true, unwrappedTracked: true, awaitingSchemaPin: true,
	}
	for service, declared := range declaredServices {
		t.Run(service, func(t *testing.T) {
			if !known[declared.Category] {
				t.Errorf("category %q is not one of the declared categories", declared.Category)
			}
			if len(declared.Reason) < minReasonLength {
				t.Errorf("reason %q is too short to be evidence", declared.Reason)
			}
			if strings.HasSuffix(service, "ServiceInterface") {
				t.Error("key is an interface name; the table is keyed on bare service names")
			}
			if strings.TrimSpace(service) != service || service == "" {
				t.Errorf("key %q is not a bare service name", service)
			}
		})
	}
}

// TestDeclaredServices_TheAccessor_ReturnsEveryDeclarationAsACopy verifies
// the accessor R-ROUTE reads hands out every declaration with its category
// and reason, and that a caller writing into what it was handed changes
// nothing a later caller reads.
func TestDeclaredServices_TheAccessor_ReturnsEveryDeclarationAsACopy(t *testing.T) {
	got := DeclaredServices()
	if len(got) != len(declaredServices) {
		t.Fatalf("DeclaredServices holds %d services, the table %d", len(got), len(declaredServices))
	}
	for service, declared := range declaredServices {
		if got[service] != ServiceDeclaration(declared) {
			t.Errorf("DeclaredServices()[%s] = %+v, want %+v", service, got[service], declared)
		}
	}
	got["GeoNodes"] = ServiceDeclaration{Category: "written by a caller"}
	if again := DeclaredServices(); again["GeoNodes"].Category != supersededUpstream {
		t.Errorf("a caller's write reached the table: GeoNodes = %+v", again["GeoNodes"])
	}
}

// TestStaleAwaitingPinDeclarations_Cases_NameEveryWayTheWaitStopsHolding
// verifies an AWAITING_SCHEMA_PIN declaration goes stale when the pin serves
// its field, that one with no field and a field with no such declaration are
// both reported, and that a declaration still waiting is not.
func TestStaleAwaitingPinDeclarations_Cases_NameEveryWayTheWaitStopsHolding(t *testing.T) {
	declaredBy := map[string]declaration{
		"Waiting":   {awaitingSchemaPin, "the pin lacks its field"},
		"Arrived":   {awaitingSchemaPin, "the pin serves its field now"},
		"Fieldless": {awaitingSchemaPin, "names no field"},
		"Other":     {supersededUpstream, "another category entirely"},
	}
	fields := map[string]string{
		"Waiting": "Organization.notYet",
		"Arrived": "Organization.here",
		"Other":   "Query.something",
	}
	served := func(field string) bool { return field == "Organization.here" }
	want := []string{
		"service Arrived (the pinned gitlab.com schema now serves Organization.here)",
		"service Fieldless (declared AWAITING_SCHEMA_PIN with no field to wait for)",
		"service Other (waits for a field and is not declared AWAITING_SCHEMA_PIN)",
	}
	if got := staleAwaitingPinDeclarations(declaredBy, fields, served); !slices.Equal(got, want) {
		t.Errorf("staleAwaitingPinDeclarations = %v, want %v", got, want)
	}
}

// TestAwaitingPinDeclarations_TheTable_WaitsOnTheCommittedPin verifies the
// committed table holds against the committed gitlab.com pin: every
// AWAITING_SCHEMA_PIN declaration names a field the pin does not serve yet.
func TestAwaitingPinDeclarations_TheTable_WaitsOnTheCommittedPin(t *testing.T) {
	schema, err := graphqlschema.Schema()
	if err != nil {
		t.Fatalf("load the pinned schema: %v", err)
	}
	if stale := staleAwaitingPinDeclarations(declaredServices, awaitingPinFields, schemaServes(schema)); len(stale) != 0 {
		t.Errorf("stale AWAITING_SCHEMA_PIN declarations: %v", stale)
	}
}

// TestSchemaServes_Fields_AreReadOffTheTypeTheyName verifies the predicate
// finds a field the pin declares, and answers false for a field its type
// lacks, a type the schema lacks and a name without a type.
func TestSchemaServes_Fields_AreReadOffTheTypeTheyName(t *testing.T) {
	schema, err := graphqlschema.Schema()
	if err != nil {
		t.Fatalf("load the pinned schema: %v", err)
	}
	served := schemaServes(schema)
	for field, want := range map[string]bool{
		"Query.project":           true,
		"Query.noSuchField":       false,
		"NoSuchType.project":      false,
		"projectWithoutTypeOrDot": false,
	} {
		t.Run(field, func(t *testing.T) {
			if got := served(field); got != want {
				t.Errorf("schemaServes(%q) = %t, want %t", field, got, want)
			}
		})
	}
}

// TestGraphQLDecisions_Entries_CarryAKnownVerdictAndEvidence verifies every
// GraphQL decision is well formed and keyed "<package>.<function>".
func TestGraphQLDecisions_Entries_CarryAKnownVerdictAndEvidence(t *testing.T) {
	for key, adjudged := range graphqlDecisions {
		t.Run(key, func(t *testing.T) {
			if adjudged.Decision != decisionKeep && adjudged.Decision != decisionMigrate {
				t.Errorf("decision %q is neither %s nor %s", adjudged.Decision, decisionKeep, decisionMigrate)
			}
			if len(adjudged.Reason) < minReasonLength {
				t.Errorf("reason %q is too short to be evidence", adjudged.Reason)
			}
			pkg, function, ok := strings.Cut(key, ".")
			if !ok || pkg == "" || function == "" {
				t.Errorf("key %q is not <package>.<function>", key)
			}
			if strings.ToLower(pkg) != pkg {
				t.Errorf("key %q does not start with a package name", key)
			}
		})
	}
}

// TestGraphQLDecisions_Migrations_NameWhereTheyAreTracked verifies a MIGRATE
// verdict points somewhere, so the audit cannot be left green by writing
// "should move" and never moving it.
func TestGraphQLDecisions_Migrations_NameWhereTheyAreTracked(t *testing.T) {
	for key, adjudged := range graphqlDecisions {
		if adjudged.Decision != decisionMigrate {
			continue
		}
		t.Run(key, func(t *testing.T) {
			if !strings.Contains(adjudged.Reason, "://") {
				t.Errorf("MIGRATE reason %q names no tracking link", adjudged.Reason)
			}
		})
	}
}

// TestGraphQLServiceAliases_Targets_NameARealSDKService verifies every alias
// resolves against the SDK this project compiles with. An alias whose target
// does not exist silently disables the rule for that package, which is exactly
// the class of blind spot this scope was added to remove.
func TestGraphQLServiceAliases_Targets_NameARealSDKService(t *testing.T) {
	root, err := cmdutil.RepositoryRoot(".")
	if err != nil {
		t.Fatalf("repository root: %v", err)
	}
	pkgs, err := shared.LoadToolPackages(root)
	if err != nil {
		t.Fatalf("load packages: %v", err)
	}
	clientGo, err := shared.ClientGoTypes(pkgs)
	if err != nil {
		t.Fatalf("client-go types: %v", err)
	}
	services, err := collectSDKServices(clientGo)
	if err != nil {
		t.Fatalf("collectSDKServices: %v", err)
	}
	index := serviceIndex(services)
	for pkg, target := range graphqlServiceAliases {
		t.Run(pkg+"_to_"+target, func(t *testing.T) {
			if _, ok := index[target]; !ok {
				t.Errorf("alias target %q is not a client-go service", target)
			}
			if _, sameName := index[strings.ToUpper(pkg[:1])+pkg[1:]]; sameName {
				t.Errorf("package %q already matches a service by name; the alias is redundant", pkg)
			}
		})
	}
}
