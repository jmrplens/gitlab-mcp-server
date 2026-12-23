// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/requestinventory"
)

// TestClassifySentFindings_ADeclaration_AnswersItsFindingsAtEitherGrain
// verifies the table's contract: a declaration naming a component covers
// every field read on it, or one field when it names one, at both grains
// with one use counted for both; a finding nothing covers is left as it is;
// a declaration that covers nothing is named stale, once, and one about a
// nested object names its property in that name; a declaration about a
// response's own keys answers no key of an object inside it, and one about
// the object answers it; and an empty list of findings stays nil rather than
// becoming a list of none.
func TestClassifySentFindings_ADeclaration_AnswersItsFindingsAtEitherGrain(t *testing.T) {
	declarations := []sentDeclaration{
		{Package: "internal/tools/keys", Entity: "APIEntitiesUserWithAdmin", Field: declaredSegment, Category: categoryDocumentedNotSent, Reason: "the lookup presents a key"},
		{Package: "internal/tools/keys", Entity: "APIEntitiesSSHKeyWithUser", Field: "usage_type", Category: categoryDocumentedNotSent, Reason: "one field"},
		{Package: "internal/tools/keys", Entity: "APIEntitiesNobody", Field: declaredSegment, Category: categoryDocumentedNotSent, Reason: "stale"},
		{Package: "internal/tools/keys", Type: "UserOutput", Under: "user", Entity: "APIEntitiesUserBasic", Field: "locked", Category: categoryCompactRow, Reason: "nested"},
		{Package: "internal/tools/keys", Type: "UserOutput", Under: "owner", Entity: "APIEntitiesUserBasic", Field: "locked", Category: categoryCompactRow, Reason: "stale too"},
	}
	nested := []UnsurfacedField{
		{Grain: grainType, Package: "internal/tools/keys", Type: "UserOutput", Under: "user", Field: "locked", Entity: "APIEntitiesUserBasic", Sent: sentAlways},
		{Grain: grainType, Package: "internal/tools/keys", Type: "UserOutput", Under: "user", Field: "bio", Entity: "APIEntitiesUserWithAdmin", Sent: sentAlways},
	}
	byPackage := []UnsurfacedField{
		{Grain: grainPackage, Package: "internal/tools/keys", Field: "bio", Entity: "APIEntitiesUserWithAdmin", Sent: sentAlways},
		{Grain: grainPackage, Package: "internal/tools/keys", Field: "expires_at", Entity: "APIEntitiesSSHKeyWithUser", Sent: sentAlways},
	}
	byType := []UnsurfacedField{
		{Grain: grainType, Package: "internal/tools/keys", Type: "Output", Field: "bio", Entity: "APIEntitiesUserWithAdmin", Sent: sentAlways},
		{Grain: grainType, Package: "internal/tools/keys", Type: "Output", Field: "usage_type", Entity: "APIEntitiesSSHKeyWithUser", Sent: sentAlways},
		{Grain: grainType, Package: "internal/tools/other", Type: "Output", Field: "bio", Entity: "APIEntitiesUserWithAdmin", Sent: sentAlways},
	}

	classifiedPackage, classifiedType, classifiedNested, unused := classifySentFindings(declarations, byPackage, byType, nested)

	wantPackage := []UnsurfacedField{
		{Grain: grainPackage, Package: "internal/tools/keys", Field: "bio", Entity: "APIEntitiesUserWithAdmin", Sent: sentAlways, Category: categoryDocumentedNotSent, Reason: "the lookup presents a key"},
		{Grain: grainPackage, Package: "internal/tools/keys", Field: "expires_at", Entity: "APIEntitiesSSHKeyWithUser", Sent: sentAlways},
	}
	wantType := []UnsurfacedField{
		{Grain: grainType, Package: "internal/tools/keys", Type: "Output", Field: "bio", Entity: "APIEntitiesUserWithAdmin", Sent: sentAlways, Category: categoryDocumentedNotSent, Reason: "the lookup presents a key"},
		{Grain: grainType, Package: "internal/tools/keys", Type: "Output", Field: "usage_type", Entity: "APIEntitiesSSHKeyWithUser", Sent: sentAlways, Category: categoryDocumentedNotSent, Reason: "one field"},
		{Grain: grainType, Package: "internal/tools/other", Type: "Output", Field: "bio", Entity: "APIEntitiesUserWithAdmin", Sent: sentAlways},
	}
	if !reflect.DeepEqual(classifiedPackage, wantPackage) {
		t.Errorf("package grain = %+v, want %+v", classifiedPackage, wantPackage)
	}
	if !reflect.DeepEqual(classifiedType, wantType) {
		t.Errorf("type grain = %+v, want %+v", classifiedType, wantType)
	}
	wantNested := []UnsurfacedField{
		{Grain: grainType, Package: "internal/tools/keys", Type: "UserOutput", Under: "user", Field: "locked", Entity: "APIEntitiesUserBasic", Sent: sentAlways, Category: categoryCompactRow, Reason: "nested"},
		{Grain: grainType, Package: "internal/tools/keys", Type: "UserOutput", Under: "user", Field: "bio", Entity: "APIEntitiesUserWithAdmin", Sent: sentAlways},
	}
	if !reflect.DeepEqual(classifiedNested, wantNested) {
		t.Errorf("nested level = %+v, want %+v", classifiedNested, wantNested)
	}
	wantUnused := []string{"internal/tools/keys.APIEntitiesNobody.*", "internal/tools/keys.UserOutput.APIEntitiesUserBasic.locked under owner"}
	if !reflect.DeepEqual(unused, wantUnused) {
		t.Errorf("unused = %v, want %v", unused, wantUnused)
	}
	if always, when, declared := unsurfacedCounts(classifiedType); always != 3 || when != 0 || declared != 2 {
		t.Errorf("unsurfacedCounts() = %d always, %d when, %d declared; want 3, 0 and 2", always, when, declared)
	}

	nothingPackage, nothingType, nothingNested, none := classifySentFindings(declarations, nil, nil, nil)
	if nothingPackage != nil || nothingType != nil || nothingNested != nil || len(none) != len(declarations) {
		t.Errorf("classifying nothing = %v, %v, %v, %v; want nil three times and every declaration unused", nothingPackage, nothingType, nothingNested, none)
	}
}

// TestSentDeclarationCovers_ATypedDeclaration_ReachesThePackageGrainOnlyForOneField
// verifies what a declaration naming a type answers. At the type grain it
// answers that type's findings and no other type's. At the package grain,
// which names no type, one naming a field answers the package's finding on
// that field, since no type of the package publishes it and the named type's
// reason is the package's reason as far as that type goes; one naming a whole
// entity does not, since what one type does with an entity says nothing about
// the rest of the package. A declaration naming no type answers both grains.
func TestSentDeclarationCovers_ATypedDeclaration_ReachesThePackageGrainOnlyForOneField(t *testing.T) {
	const pkg, entity = "internal/tools/groups", "API::Entities::Project"
	field := sentDeclaration{Package: pkg, Type: "ProjectItem", Entity: entity, Field: "namespace"}
	splat := sentDeclaration{Package: pkg, Type: "ProjectItem", Entity: entity, Field: declaredSegment}
	untyped := sentDeclaration{Package: pkg, Entity: entity, Field: "namespace"}
	nested := sentDeclaration{Package: pkg, Type: "ProjectItem", Under: "project", Entity: entity, Field: "namespace"}
	onType := func(typ, name string) UnsurfacedField {
		return UnsurfacedField{Grain: grainType, Package: pkg, Type: typ, Entity: entity, Field: name}
	}
	nestedOn := func(under, name string) UnsurfacedField {
		return UnsurfacedField{Grain: grainType, Package: pkg, Type: "ProjectItem", Under: under, Entity: entity, Field: name}
	}
	onPackage := func(name string) UnsurfacedField {
		return UnsurfacedField{Grain: grainPackage, Package: pkg, Entity: entity, Field: name}
	}
	cases := []struct {
		name        string
		declaration sentDeclaration
		finding     UnsurfacedField
		want        bool
	}{
		{name: "a field on its own type", declaration: field, finding: onType("ProjectItem", "namespace"), want: true},
		{name: "a field on another type", declaration: field, finding: onType("Output", "namespace")},
		{name: "a field on its package", declaration: field, finding: onPackage("namespace"), want: true},
		{name: "another field on its package", declaration: field, finding: onPackage("owner")},
		{name: "a splat on its own type", declaration: splat, finding: onType("ProjectItem", "owner"), want: true},
		{name: "a splat on its package", declaration: splat, finding: onPackage("owner")},
		{name: "an untyped field on any type", declaration: untyped, finding: onType("Output", "namespace"), want: true},
		{name: "an untyped field on its package", declaration: untyped, finding: onPackage("namespace"), want: true},
		{name: "another package", declaration: field, finding: UnsurfacedField{Grain: grainPackage, Package: "internal/tools/projects", Entity: entity, Field: "namespace"}},
		{name: "another entity", declaration: field, finding: UnsurfacedField{Grain: grainPackage, Package: pkg, Entity: "API::Entities::Group", Field: "namespace"}},
		{name: "a top-level field on the same key of a nested object", declaration: field, finding: nestedOn("project", "namespace")},
		{name: "a nested field under its property", declaration: nested, finding: nestedOn("project", "namespace"), want: true},
		{name: "a nested field under another property", declaration: nested, finding: nestedOn("forked_from", "namespace")},
		{name: "a nested field on the type's own key", declaration: nested, finding: onType("ProjectItem", "namespace")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.declaration.covers(tc.finding); got != tc.want {
				t.Errorf("covers(%+v) = %t, want %t", tc.finding, got, tc.want)
			}
		})
	}
}

// TestCompactRow_EveryKey_IsItsOwnDeclarationNamingTheRest verifies how a
// compact row's decision is written down: one declaration per key, each
// naming the type so it reaches no other type of the package, in the
// compact-row category, with a reason that is the row's own followed by every
// key the row leaves out, so any single finding shows the whole decision.
func TestCompactRow_EveryKey_IsItsOwnDeclarationNamingTheRest(t *testing.T) {
	got := compactRow("internal/tools/groups", "ProjectItem", "API::Entities::Project", "The row keeps the names.", "namespace", "owner")

	const reason = "The row keeps the names. The keys it leaves out: namespace, owner."
	want := []sentDeclaration{
		{Package: "internal/tools/groups", Type: "ProjectItem", Entity: "API::Entities::Project", Field: "namespace", Category: categoryCompactRow, Reason: reason},
		{Package: "internal/tools/groups", Type: "ProjectItem", Entity: "API::Entities::Project", Field: "owner", Category: categoryCompactRow, Reason: reason},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("compactRow() = %+v, want %+v", got, want)
	}
}

// TestConfirmation_EveryKey_IsItsOwnDeclarationInTheConfirmationCategory
// verifies that a write's confirmation is written down the way a compact row
// is, one type-named declaration per key with the whole list in each reason,
// and in the category that says the keys belong to a write's answer rather
// than to a list row.
func TestConfirmation_EveryKey_IsItsOwnDeclarationInTheConfirmationCategory(t *testing.T) {
	got := confirmation("internal/tools/groupmembers", "ShareOutput", "API::Entities::GroupDetail", "The confirmation keeps the names.", "archived", "parent_id")

	const reason = "The confirmation keeps the names. The keys it leaves out: archived, parent_id."
	want := []sentDeclaration{
		{Package: "internal/tools/groupmembers", Type: "ShareOutput", Entity: "API::Entities::GroupDetail", Field: "archived", Category: categoryConfirmationOnly, Reason: reason},
		{Package: "internal/tools/groupmembers", Type: "ShareOutput", Entity: "API::Entities::GroupDetail", Field: "parent_id", Category: categoryConfirmationOnly, Reason: reason},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("confirmation() = %+v, want %+v", got, want)
	}
}

// TestDeclaredConfirmations_ShareOutput_EveryKeyNamesTheTypeAndOneField holds
// the share's declarations to the same rule the compact rows keep: each names
// ShareOutput and one key, so none of them answers another type of the package
// or a key GitLab adds to the group later, and each of the seven presenter
// options the route never passes is declared in that category rather than as
// a confirmation, since no answer to a share can carry it.
func TestDeclaredConfirmations_ShareOutput_EveryKeyNamesTheTypeAndOneField(t *testing.T) {
	neverPassed := 0
	for _, declaration := range declaredConfirmations() {
		t.Run(declaration.key(), func(t *testing.T) {
			if declaration.Type != "ShareOutput" || declaration.Field == declaredSegment {
				t.Errorf("declaration %+v names no single key of ShareOutput", declaration)
			}
		})
		if declaration.Category == categoryOptionNeverPassed {
			neverPassed++
		}
	}
	if neverPassed != 7 {
		t.Errorf("never-passed option declarations = %d, want 7", neverPassed)
	}
}

// TestDeclaredCompactRows_NoRow_IsASplat verifies the rule the compact-row
// category rests on across the whole table: every declaration of it names one
// type and one key, so a key GitLab adds to the entity surfaces as a finding
// instead of being answered by a decision nobody made about it.
func TestDeclaredCompactRows_NoRow_IsASplat(t *testing.T) {
	for _, declaration := range declaredUnsurfaced {
		if declaration.Category != categoryCompactRow {
			continue
		}
		t.Run(declaration.key(), func(t *testing.T) {
			if declaration.Type == "" || declaration.Field == declaredSegment {
				t.Errorf("compact-row declaration %s names no type or every key", declaration.key())
			}
			if !strings.Contains(declaration.Reason, declaration.Field) {
				t.Errorf("compact-row declaration %s has a reason that does not name its key", declaration.key())
			}
		})
	}
}

// TestSentCheck_StaleDeclarations_AreSilentUntilTheCheckRuns verifies that a
// check which did not run reports no stale declaration, since every one of
// them would be unused then, and that one which ran names each unused one
// with what a reader should look for.
func TestSentCheck_StaleDeclarations_AreSilentUntilTheCheckRuns(t *testing.T) {
	unused := []string{"internal/tools/keys.APIEntitiesUserWithAdmin.*"}
	contradicted := []string{"internal/tools/keys.APIEntitiesUser.license is declared as " + categoryOptionNeverRequested + ", and it is not true"}
	if stale := (SentCheck{Ran: false, UnusedDeclarations: unused, ContradictedDeclarations: contradicted}).staleDeclarations(); stale != nil {
		t.Errorf("staleDeclarations() = %v before the check ran, want nothing", stale)
	}
	stale := (SentCheck{Ran: true, UnusedDeclarations: unused, ContradictedDeclarations: contradicted}).staleDeclarations()
	if len(stale) != 2 || stale[0][:len(unused[0])] != unused[0] || stale[1] != contradicted[0] {
		t.Errorf("staleDeclarations() = %v, want the unused key with its explanation, then the contradicted one as written", stale)
	}
}

// The spellings the option evidence fixture shares.
const (
	evidenceEntity    = "API::Entities::Proj"
	evidenceReader    = "internal/tools/reader"
	evidenceAsker     = "internal/tools/asker"
	evidenceProject   = "GET /projects/:project_id"
	evidenceLanguages = "GET /projects/:project_id/languages"
)

// optionEvidenceFixture is a record and an inventory in which every way the
// two option categories can be refuted is planted beside a case where the
// evidence holds.
//
// GET /projects/:id declares license and with_custom_attributes, the languages
// route declares nothing, reader calls the project route with no query at all,
// and asker calls it with statistics in its query and license in its body, so
// a name in either half of a request counts as sent. license_url shares
// license's option, which is how two findings come to fail one declaration in
// the same words.
func optionEvidenceFixture() optionEvidence {
	symbol := func(option string, inverse bool) []apilive.Condition {
		return []apilive.Condition{{Kind: "SymbolCondition", Symbol: option, Inverse: inverse}}
	}
	record := apilive.Document{
		SchemaVersion: apilive.SchemaVersion,
		Entities: map[string]apilive.Entity{
			evidenceEntity: {Fields: []apilive.Field{
				{Name: "license", Conditions: symbol("license", false)},
				{Name: "license_url", Conditions: symbol("license", false)},
				{Name: "custom_attributes", Conditions: symbol("with_custom_attributes", false)},
				{Name: "stats", Conditions: symbol("include_stats", false)},
				{Name: "archived_only", Conditions: symbol("archived", true)},
				{Name: "reference", Conditions: []apilive.Condition{{Kind: "HashCondition", Hash: "{:with_reference=>true}"}}},
				{Name: "name"},
			}},
		},
		Routes: []apilive.Route{
			{Method: "GET", Path: apilive.EndpointPrefix + "/projects/:id", Params: map[string]apilive.Param{"id": {Required: true}, "license": {}, "with_custom_attributes": {}}},
			{Method: "GET", Path: apilive.EndpointPrefix + "/projects/:id/languages"},
		},
	}
	requests := []requestinventory.Row{
		{Package: evidenceReader, Kind: "rest", Method: "GET", Path: "/projects/:project_id"},
		{Package: evidenceAsker, Kind: "rest", Method: "GET", Path: "/projects/:project_id", Query: []string{"statistics"}, Body: []string{"license"}},
		{Package: evidenceAsker, Kind: "rest", Method: "GET", Path: "/projects/:project_id/languages"},
	}
	return newOptionEvidence(newConditionIndex(record), newOperationIndex(record), requests)
}

// TestOptionEvidence_AnOptionDeclaration_IsHeldToTheRouteAndTheInventory
// verifies that the two presenter-option categories are judged against their
// own evidence and not only against whether a finding still matches them.
//
// Each crossing is planted once: a package that sends the option it is
// declared never to request, a never-requested option no route declares, a
// field gated by no symbol condition at all or by an inverse one, and an
// option declared never passed that a route does declare. Beside them sit a
// never-requested option whose evidence holds with the declaring route listed
// before one that declares nothing, a never-passed option no route declares,
// a hash condition passed over, and a finding of another category left alone.
// Two findings failing one declaration in the same words are one entry, and a
// never-requested declaration that answers only type-grain findings is refused
// once, while one that is judged at package grain is not refused for also
// answering a type.
func TestOptionEvidence_AnOptionDeclaration_IsHeldToTheRouteAndTheInventory(t *testing.T) {
	declare := func(pkg, field, category string) sentDeclaration {
		return sentDeclaration{Package: pkg, Entity: evidenceEntity, Field: field, Category: category, Reason: "planted"}
	}
	declarations := []sentDeclaration{
		declare(evidenceReader, "license", categoryOptionNeverRequested),
		declare(evidenceReader, "custom_attributes", categoryOptionNeverRequested),
		declare(evidenceAsker, "license", categoryOptionNeverRequested),
		declare(evidenceReader, "stats", categoryOptionNeverRequested),
		declare(evidenceReader, "reference", categoryOptionNeverRequested),
		declare(evidenceReader, "archived_only", categoryOptionNeverRequested),
		declare(evidenceAsker, "custom_attributes", categoryOptionNeverPassed),
		declare(evidenceAsker, "stats", categoryOptionNeverPassed),
		declare(evidenceAsker, "reference", categoryOptionNeverPassed),
		declare("internal/tools/twice", declaredSegment, categoryOptionNeverPassed),
		declare("internal/tools/typeonly", "license", categoryOptionNeverRequested),
		declare(evidenceAsker, declaredSegment, categoryDocumentedNotSent),
	}
	finding := func(pkg, field string, operations ...string) UnsurfacedField {
		return UnsurfacedField{Grain: grainPackage, Package: pkg, Field: field, Entity: evidenceEntity, Operations: operations}
	}
	byPackage := []UnsurfacedField{
		finding(evidenceReader, "license", evidenceProject, evidenceLanguages),
		finding(evidenceReader, "custom_attributes", evidenceProject),
		finding(evidenceAsker, "license", evidenceProject),
		finding(evidenceReader, "stats", evidenceProject, evidenceLanguages),
		finding(evidenceReader, "reference", evidenceProject),
		finding(evidenceReader, "archived_only", evidenceProject),
		finding(evidenceAsker, "custom_attributes", evidenceProject),
		finding(evidenceAsker, "stats", evidenceProject, evidenceLanguages),
		finding(evidenceAsker, "reference", evidenceProject),
		finding("internal/tools/twice", "license", evidenceProject),
		finding("internal/tools/twice", "license_url", evidenceProject),
		finding(evidenceAsker, "name", evidenceProject),
		finding(evidenceReader, "name", evidenceProject),
	}
	typed := func(pkg, typeName, field string) UnsurfacedField {
		return UnsurfacedField{Grain: grainType, Package: pkg, Type: typeName, Field: field, Entity: evidenceEntity, Operations: []string{"GET /projects/:"}}
	}
	byType := []UnsurfacedField{
		typed("internal/tools/typeonly", "Output", "license"),
		typed("internal/tools/typeonly", "DetailOutput", "license"),
		typed(evidenceReader, "Output", "custom_attributes"),
		typed(evidenceAsker, "Output", "custom_attributes"),
		typed("internal/tools/nobody", "Output", "license"),
	}

	got := optionEvidenceFixture().contradictions(declarations, byPackage, byType)

	passedAs := " is declared as " + categoryOptionNeverPassed + ", and "
	requestedAs := " is declared as " + categoryOptionNeverRequested + ", and "
	noSymbol := " by no symbol condition naming an option a request could send"
	want := []string{
		evidenceAsker + "." + evidenceEntity + ".license" + requestedAs +
			"the package sends license on GET /projects/:project_id, so the key is on a response it reads: publish the field and drop the declaration",
		evidenceReader + "." + evidenceEntity + ".stats" + requestedAs +
			"no route the finding names declares include_stats as a parameter, so no request can ask for the key: the category is " + categoryOptionNeverPassed,
		evidenceReader + "." + evidenceEntity + ".reference" + requestedAs + "the record gates " + evidenceEntity + ".reference" + noSymbol,
		evidenceReader + "." + evidenceEntity + ".archived_only" + requestedAs + "the record gates " + evidenceEntity + ".archived_only" + noSymbol,
		evidenceAsker + "." + evidenceEntity + ".custom_attributes" + passedAs +
			"GET /projects/:project_id declares with_custom_attributes as a parameter, so a request can ask for the key: if this package never sends it " +
			"the category is " + categoryOptionNeverRequested + ", and if it does the field belongs on the surface",
		"internal/tools/twice." + evidenceEntity + ".*" + passedAs +
			"GET /projects/:project_id declares license as a parameter, so a request can ask for the key: if this package never sends it " +
			"the category is " + categoryOptionNeverRequested + ", and if it does the field belongs on the surface",
		"internal/tools/typeonly." + evidenceEntity + ".license" + requestedAs +
			"it answers type-grain findings alone: their operations are not rows of the request inventory, which is the evidence the category rests on, " +
			"so nothing can hold it to it",
	}
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Errorf("contradictions() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	if none := optionEvidenceFixture().contradictions(declarations, nil, nil); none != nil {
		t.Errorf("contradictions() over no finding = %q, want nil", none)
	}
}

// TestOptionEvidence_TheRealTable_HoldsUntilThePackageAsksForTheOption
// verifies the crossing issue 973's review was about against the committed
// record and inventory rather than a fixture: attestations reads a project to
// probe it, never asks GET /projects/:id for its license, and so is declared
// never to receive the license pair. Planting one recorded request that asks
// for it has to turn both declarations from answers into refusals, since the
// finding they answer would stay exactly where it is.
func TestOptionEvidence_TheRealTable_HoldsUntilThePackageAsksForTheOption(t *testing.T) {
	root := repoRoot(t)
	record, err := apilive.Read(filepath.Join(root, apilive.DefaultDir))
	if err != nil {
		t.Fatalf("read the live record: %v", err)
	}
	inventory, err := requestinventory.Read(root)
	if err != nil {
		t.Fatalf("read the request inventory: %v", err)
	}
	attestations := toolsDir + "/attestations"
	findings := []UnsurfacedField{
		{Grain: grainPackage, Package: attestations, Field: "license", Entity: projectWithAccessEntity, Operations: []string{evidenceProject}},
		{Grain: grainPackage, Package: attestations, Field: "license_url", Entity: projectWithAccessEntity, Operations: []string{evidenceProject}},
	}
	evidence := func(requests []requestinventory.Row) optionEvidence {
		return newOptionEvidence(newConditionIndex(record), newOperationIndex(record), requests)
	}

	if got := evidence(inventory.Requests).contradictions(declaredUnsurfaced, findings, nil); got != nil {
		t.Fatalf("contradictions() = %q on the committed inventory, want the declarations to hold", got)
	}

	planted := append(slices.Clone(inventory.Requests), requestinventory.Row{
		Package: attestations, Kind: "rest", Method: "GET", Path: "/projects/:project_id", Query: []string{"license"},
	})
	got := evidence(planted).contradictions(declaredUnsurfaced, findings, nil)
	refusal := " is declared as " + categoryOptionNeverRequested + ", and the package sends license on " + evidenceProject +
		", so the key is on a response it reads: publish the field and drop the declaration"
	want := []string{
		attestations + "." + projectWithAccessEntity + ".license" + refusal,
		attestations + "." + projectWithAccessEntity + ".license_url" + refusal,
	}
	if !slices.Equal(got, want) {
		t.Errorf("contradictions() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestDeclaredUnsurfaced_NamesWhatTheTreeHolds verifies the real table against
// the real tree, since an entry is a claim about it: each names a package
// under internal/tools, a type that package declares when it narrows to one,
// an entity the committed live record holds, a known category and a reason.
// What the reason claims about GitLab's source is not checked here; that is
// what the reason is written down for.
func TestDeclaredUnsurfaced_NamesWhatTheTreeHolds(t *testing.T) {
	root := repoRoot(t)
	doc, err := apilive.Read(filepath.Join(root, apilive.DefaultDir))
	if err != nil {
		t.Fatalf("read the live record: %v", err)
	}
	knownCategories := map[string]bool{
		categoryDocumentedNotSent:         true,
		categoryOptionNeverPassed:         true,
		categoryOptionTurnedOff:           true,
		categoryOptionNeverRequested:      true,
		categoryEntityPublishedElsewhere:  true,
		categorySDKRouteNeverCalled:       true,
		categorySDKRouteFillsAnotherType:  true,
		categorySubclassCannotSatisfy:     true,
		categoryAbilityNoRoleGrants:       true,
		categoryConstantEmpty:             true,
		categoryCompactRow:                true,
		categoryAssociationNullOnScope:    true,
		categoryConfirmationOnly:          true,
		categoryReadForItsOwnUse:          true,
		categoryMintedForViewer:           true,
		categoryAssociationNeverPreloaded: true,
		categoryRESTRouteOfAGraphQLShape:  true,
	}
	for _, declaration := range declaredUnsurfaced {
		t.Run(declaration.key(), func(t *testing.T) {
			dir, name := declaredTypeLocation(declaration.Package, declaration.Type)
			if _, statErr := os.Stat(filepath.Join(root, declaration.Package)); statErr != nil {
				t.Errorf("package %s: %v", declaration.Package, statErr)
			} else if declaration.Type != "" && !packageTypeNames(t, filepath.Join(root, dir))[name] {
				t.Errorf("package %s declares no type %s", dir, name)
			}
			if _, held := doc.Entities[declaration.Entity]; !held {
				t.Errorf("entity %s is not in the live record", declaration.Entity)
			}
			if !knownCategories[declaration.Category] || declaration.Reason == "" || declaration.Field == "" {
				t.Errorf("declaration %+v is missing its category, reason or field", declaration)
			}
		})
	}
}

// TestDeclaredUnsurfaced_AccessRequestTypes_AnswerOnlyTheOtherEntitysOwnKeys
// crosses the two Type-scoped access-request declarations against the
// committed record, through the same join the audit makes: the six routes
// client-go reads AccessRequest from, absorbed in the order readSDKRoutes
// sorts them.
//
// Both entities merge UserBasic, so the case that matters is a key both carry
// (locked). It has to be credited to AccessRequester, since that is what keeps
// the splat over Member on Output from answering it; and on either type it has
// to stay a finding, since the lists send it to Output and the approve routes
// send it to MemberOutput. Beside it, the one key only AccessRequester carries
// is answered on MemberOutput and a key only Member carries on Output.
func TestDeclaredUnsurfaced_AccessRequestTypes_AnswerOnlyTheOtherEntitysOwnKeys(t *testing.T) {
	doc, err := apilive.Read(filepath.Join(repoRoot(t), apilive.DefaultDir))
	if err != nil {
		t.Fatalf("read the live record: %v", err)
	}
	found := map[string]map[sdkRoute]bool{"AccessRequest": {}}
	for _, scope := range []string{"/groups/:", "/projects/:"} {
		found["AccessRequest"][sdkRoute{Method: "GET", Path: scope + "/access_requests", Many: true}] = true
		found["AccessRequest"][sdkRoute{Method: "POST", Path: scope + "/access_requests"}] = true
		found["AccessRequest"][sdkRoute{Method: "PUT", Path: scope + "/access_requests/:/approve"}] = true
	}
	described := describedRoutes([]string{"AccessRequest"}, sortedRoutes(found), newOperationIndex(doc))
	if len(described.Operations) != 6 {
		t.Fatalf("describedRoutes() read %d operations, want the six access-request routes: %v", len(described.Operations), described.Operations)
	}
	for key, want := range map[string]string{"locked": accessRequesterEntity, "requested_at": accessRequesterEntity, "access_level": memberEntity} {
		t.Run("credited "+key, func(t *testing.T) {
			if got := described.EntityOf[key]; got != want {
				t.Errorf("EntityOf[%q] = %q, want %q", key, got, want)
			}
		})
	}

	finding := func(typeName, field string) UnsurfacedField {
		return UnsurfacedField{Grain: grainType, Package: accessRequestsPkg, Type: typeName, Field: field, Entity: described.EntityOf[field], Sent: sentAlways}
	}
	cases := []struct {
		name         string
		finding      UnsurfacedField
		wantCategory string
	}{
		{name: "a shared key MemberOutput drops stays a finding", finding: finding("MemberOutput", "locked")},
		{name: "a shared key Output drops stays a finding", finding: finding("Output", "locked")},
		{name: "the requester's own key is answered on MemberOutput", finding: finding("MemberOutput", "requested_at"), wantCategory: categorySDKRouteFillsAnotherType},
		{name: "a member's own key is answered on Output", finding: finding("Output", "access_level"), wantCategory: categorySDKRouteFillsAnotherType},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, classified, _, _ := classifySentFindings(declaredUnsurfaced, nil, []UnsurfacedField{tc.finding}, nil)
			if len(classified) != 1 || classified[0].Category != tc.wantCategory {
				t.Errorf("classifySentFindings(%+v) = %+v, want category %q", tc.finding, classified, tc.wantCategory)
			}
		})
	}
}
