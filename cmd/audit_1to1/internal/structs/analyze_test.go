// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package structs

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/packages"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/shared"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
	_ "github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/serialtypecheck" // serial type-checking under -race, golang/go#81122
)

// TestRun_MarshalFailure_IsReported reaches the encoding branch through the
// seam, since a report of strings and ints never fails to encode on its own.
func TestRun_MarshalFailure_IsReported(t *testing.T) {
	original := marshalIndent
	t.Cleanup(func() { marshalIndent = original })
	marshalIndent = func(any, string, string) ([]byte, error) { return nil, errors.New("boom") }

	root, err := cmdutil.RepositoryRoot(".")
	if err != nil {
		t.Fatalf("repository root: %v", err)
	}
	if _, err = Run(root, true, nil); err == nil || !strings.Contains(err.Error(), "marshal report: boom") {
		t.Fatalf("Run = %v, want the marshal failure", err)
	}
}

// TestHandlerShapes_WithoutBodyOrParams_AreSkipped verifies the two guards on
// a handler declaration: one with no body records no input pair, and one
// whose parameter list is absent (a shape the parser never produces, since it
// always attaches an empty list) has no input struct.
func TestHandlerShapes_WithoutBodyOrParams_AreSkipped(t *testing.T) {
	pkg := &packages.Package{PkgPath: "example.com/x/internal/tools/p"}
	bodyless := &ast.FuncDecl{Name: ast.NewIdent("Handle"), Type: &ast.FuncType{Params: &ast.FieldList{}}}
	pairs := map[[2]string]structPair{}
	collectHandlerInputs(pkg, bodyless, nil, pairs)
	if len(pairs) != 0 {
		t.Errorf("a bodyless handler recorded %d pairs, want none", len(pairs))
	}

	noParams := &ast.FuncDecl{Name: ast.NewIdent("Handle"), Type: &ast.FuncType{}}
	if _, _, ok := handlerInputStruct(pkg, noParams); ok {
		t.Error("a declaration without a parameter list reported an input struct")
	}
}

// TestLocalOrAliasNamedStruct_AliasOfNonStruct_IsNotAPair verifies a
// converter whose result is a local alias of a non-struct type (a slice,
// say) is not paired: the alias is followed, finds no struct, and the
// converter is dropped rather than mis-paired.
func TestLocalOrAliasNamedStruct_AliasOfNonStruct_IsNotAPair(t *testing.T) {
	const pkgPath = "example.com/x/internal/tools/p"
	localPkg := types.NewPackage(pkgPath, "p")
	aliasObj := types.NewTypeName(0, localPkg, "Output", nil)
	alias := types.NewAlias(aliasObj, types.NewSlice(types.Typ[types.String]))
	ident := ast.NewIdent("Output")
	pkg := &packages.Package{
		PkgPath:   pkgPath,
		TypesInfo: &types.Info{Uses: map[*ast.Ident]types.Object{ident: aliasObj}},
	}
	if named, _, name, ok := localOrAliasNamedStruct(pkg, ident, alias); ok || name != "" || named != nil {
		t.Errorf("localOrAliasNamedStruct = %v/%q/%v, want no pair for an alias of a slice", named, name, ok)
	}
}

// structField is a synthetic (json-tag, Go scalar type) field used to build the
// minimal *types.Struct values the union/disjoint helpers operate on, without
// loading real packages.
type structField struct {
	name    string // exported Go field name
	jsonTag string
	goType  types.Type
}

// makeStruct builds a *types.Struct with the given json-tagged fields. Field Go
// types are basic scalars so flattenFields records "string"/"int"/etc.
func makeStruct(fields ...structField) *types.Struct {
	vars := make([]*types.Var, 0, len(fields))
	tags := make([]string, 0, len(fields))
	for _, f := range fields {
		vars = append(vars, types.NewField(token.NoPos, nil, f.name, f.goType, false))
		tags = append(tags, `json:"`+f.jsonTag+`"`)
	}
	return types.NewStruct(vars, tags)
}

var (
	tString = types.Typ[types.String]
	tInt    = types.Typ[types.Int]
)

// TestNormalizeType_StripsPointerAndCase verifies normalizeType lowercases and
// removes a single leading pointer marker so pointer-vs-value comparisons match.
func TestNormalizeType_StripsPointerAndCase(t *testing.T) {
	cases := map[string]string{
		"*string":          "string",
		"String":           "string",
		" *Int64 ":         "int64",
		"v2.AccessLevel":   "v2.accesslevel",
		"*v2.AccessLevelV": "v2.accesslevelv",
	}
	for input, want := range cases {
		t.Run(input, func(t *testing.T) {
			if got := normalizeType(input); got != want {
				t.Errorf("normalizeType(%q) = %q, want %q", input, got, want)
			}
		})
	}
}

// TestScalarLike_ClassifiesGoScalars verifies the scalar allowlist used to treat
// pointer/value scalar projections as compatible.
func TestScalarLike_ClassifiesGoScalars(t *testing.T) {
	for _, ok := range []string{"int", "int64", "int32", "float64", "float32", "bool", "string"} {
		t.Run(ok, func(t *testing.T) {
			if !scalarLike(ok) {
				t.Errorf("scalarLike(%q) = false, want true", ok)
			}
		})
	}
	for _, no := range []string{"v2.commit", "[]string", "map[string]int", ""} {
		t.Run(no, func(t *testing.T) {
			if scalarLike(no) {
				t.Errorf("scalarLike(%q) = true, want false", no)
			}
		})
	}
}

// TestTypesCompatible_AcceptsKnownProjections verifies the compatibility rules:
// pointer-ness ignored, scalar↔scalar accepted, SDK Value enums projected onto
// int/string, and SDK time types projected onto string. Genuinely divergent
// struct types are reported as incompatible.
func TestTypesCompatible_AcceptsKnownProjections(t *testing.T) {
	compatible := []struct {
		name, mcpType, sdkType string
	}{
		{"string_to_pointer", "string", "*string"},
		{"int_to_int64", "int", "int64"},
		{"int_to_access_level_pointer", "int", "*v2.AccessLevelValue"},
		{"string_to_visibility", "string", "v2.VisibilityValue"},
		{"string_to_isotime_pointer", "string", "*v2.ISOTime"},
		{"string_to_time", "string", "time.Time"},
		{"bool_to_pointer", "bool", "*bool"},
		// The three projections each accept a second MCP type beside the one
		// above, and the label collections are two SDK spellings of one thing.
		{"int64_to_access_level", "int64", "v2.AccessLevelValue"},
		{"int64_to_isotime", "int64", "v2.ISOTime"},
		{"string_to_bare_time", "string", "time"},
		{"string_slice_to_label_options", "[]string", "v2.LabelOptions"},
		{"string_slice_to_labels", "[]string", "v2.Labels"},
	}
	for _, tc := range compatible {
		t.Run(tc.name, func(t *testing.T) {
			if !typesCompatible(tc.mcpType, tc.sdkType) {
				t.Errorf("typesCompatible(%q, %q) = false, want true", tc.mcpType, tc.sdkType)
			}
		})
	}
	incompatible := []struct {
		name, mcpType, sdkType string
	}{
		{"string_vs_struct_pointer", "string", "*v2.Commit"},
		{"int_vs_string_slice", "int", "[]string"},
		{"distinct_structs", "v2.Foo", "v2.Bar"},
		// Each projection accepts a named set of MCP types and no other: a
		// value enum, a time and a label collection are each rendered as the
		// scalars listed above, so a bool or a lone string against them is a
		// divergence the report must keep.
		{"bool_vs_access_level", "bool", "v2.AccessLevelValue"},
		{"bool_vs_isotime", "bool", "v2.ISOTime"},
		{"string_vs_labels", "string", "v2.Labels"},
		{"string_slice_vs_struct", "[]string", "v2.Commit"},
	}
	for _, tc := range incompatible {
		t.Run(tc.name, func(t *testing.T) {
			if typesCompatible(tc.mcpType, tc.sdkType) {
				t.Errorf("typesCompatible(%q, %q) = true, want false", tc.mcpType, tc.sdkType)
			}
		})
	}
}

// TestPathHelpers verifies the package-name extraction helpers.
func TestPathHelpers(t *testing.T) {
	if got := lastPathSegment("gitlab.com/gitlab-org/api/client-go/v3"); got != "v3" {
		t.Errorf("lastPathSegment = %q, want v3", got)
	}
	if got := lastPathSegment("flat"); got != "flat" {
		t.Errorf("lastPathSegment(flat) = %q, want flat", got)
	}
	// A separator at the very front is still a separator: the segment after it
	// is the name, and keeping the slash would qualify every type reported
	// from such a path with a leading one.
	if got := lastPathSegment("/leading"); got != "leading" {
		t.Errorf("lastPathSegment(/leading) = %q, want leading", got)
	}
	full := "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/branches"
	if got := shortPackage(full); got != "branches" {
		t.Errorf("shortPackage = %q, want branches", got)
	}
	if got := shortPackage("nope"); got != "nope" {
		t.Errorf("shortPackage(nope) = %q, want nope", got)
	}
}

// cachedBuildReport runs the full struct analysis once per gapsOnly mode and
// shares the result across this package's tests: buildReport is a pure
// (~3-5s) analysis over the working tree, so per-test re-runs only multiplied
// CPU time. Tests must treat the returned report as read-only.
// TestBuildReport_Deterministic still performs one fresh run and compares it
// against the cached one, preserving the two-independent-runs property.
var (
	cachedReportOnce [2]sync.Once
	cachedReports    [2]report
	cachedReportErrs [2]error
)

func cachedBuildReport(t *testing.T, gapsOnly bool) report {
	t.Helper()
	idx := 0
	if gapsOnly {
		idx = 1
	}
	cachedReportOnce[idx].Do(func() {
		root, err := cmdutil.RepositoryRoot(".")
		if err != nil {
			cachedReportErrs[idx] = err
			return
		}
		cachedReports[idx], cachedReportErrs[idx] = buildReport(root, gapsOnly, nil)
	})
	if cachedReportErrs[idx] != nil {
		t.Fatalf("buildReport: %v", cachedReportErrs[idx])
	}
	return cachedReports[idx]
}

// TestBuildReport_DetectsKnownBranchGaps runs the auditor against the real
// repository as a methodology regression guard: it verifies the resolver still
// attributes a healthy number of SDK↔MCP input/output pairs across the tools tree
// (a broken resolver would collapse these toward zero).
func TestBuildReport_DetectsKnownBranchGaps(t *testing.T) {
	rep := cachedBuildReport(t, false)
	if rep.Summary.Packages == 0 || rep.Summary.InputPairs == 0 || rep.Summary.OutputPairs == 0 {
		t.Fatalf("summary looks empty: %+v", rep.Summary)
	}

	branches := findPackage(t, rep, "branches")
	if branches.InputPairs == 0 || branches.OutputPairs == 0 {
		t.Fatalf("branches has no resolved pairs: %+v", branches)
	}
	// Methodology regression guard: the resolver must keep attributing many
	// input/output pairs across the tools tree. A broken resolver (e.g. the
	// converter/handler detection stops matching SDK structs to MCP structs) would
	// collapse these counts toward zero. The original "known branches gaps"
	// assertions were removed because branches was migrated to 1:1 in the audit
	// (ProtectInput.allowed_to_push added, Output.commit migrated to an object), so
	// those specific gaps no longer exist.
	if rep.Summary.InputPairs < 50 || rep.Summary.OutputPairs < 50 {
		t.Fatalf("resolver attributed too few pairs (resolver regression?): %+v", rep.Summary)
	}
}

// TestBuildReport_Deterministic verifies two runs produce identical output and
// that the packages come back in name order, both prerequisites for using the
// report as a committed backlog.
//
// Repeating a run catches an order that varies and not one that is stable and
// reversed: map iteration is where the first would come from, and the sort
// below it is what makes both runs agree, so the two runs agree just as well
// on an order nobody can diff against the previous commit.
func TestBuildReport_Deterministic(t *testing.T) {
	root, err := cmdutil.RepositoryRoot(".")
	if err != nil {
		t.Fatalf("repository root: %v", err)
	}
	first := cachedBuildReport(t, true)
	second, err := buildReport(root, true, nil)
	if err != nil {
		t.Fatalf("second buildReport: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatal("buildReport is not deterministic across runs")
	}
	if !slices.IsSortedFunc(first.Packages, func(a, b packageReport) int { return strings.Compare(a.Package, b.Package) }) {
		t.Error("the report's packages are not in name order, so a diff against the previous commit reads as churn")
	}
}

// TestPackageReport_HasFindings_ReadsEachClassOnItsOwn verifies the -gaps-only
// filter keeps a package with a finding of any one class and drops one with
// none. Each class is set alone, so a filter that stopped reading one of them
// drops a package whose only findings are of that class: the missing inputs
// are the case the repository can no longer show, since every one of its
// input rows is answered.
func TestPackageReport_HasFindings_ReadsEachClassOnItsOwn(t *testing.T) {
	cases := []struct {
		name string
		pr   packageReport
		want bool
	}{
		{name: "no finding", pr: packageReport{InputPairs: 3, OutputPairs: 2}},
		{name: "a missing input", pr: packageReport{MissingInputCount: 1}, want: true},
		{name: "a missing output", pr: packageReport{MissingOutputCount: 2}, want: true},
		{name: "an extra output", pr: packageReport{ExtraOutputCount: 3}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.pr.hasFindings(); got != tc.want {
				t.Errorf("hasFindings(%+v) = %v, want %v", tc.pr, got, tc.want)
			}
		})
	}
}

// TestBuildReport_TheCounters_AgreeWithTheGapsTheyCount verifies each
// package's three totals are the findings under it, counted by class.
//
// The totals are what the summary sums, what -gaps-only filters on and what
// every floor in this file reads, and nothing else compares them with the
// gaps beside them: a count added to the wrong class keeps the report's total
// and moves a backlog from one column to another, which is invisible to every
// assertion that reads one number.
func TestBuildReport_TheCounters_AgreeWithTheGapsTheyCount(t *testing.T) {
	rep := cachedBuildReport(t, false)

	for _, pr := range rep.Packages {
		var missingInput, missingOutput, extraOutput int
		for _, g := range pr.Gaps {
			if g.Kind == "input" {
				missingInput += len(g.MissingFields)
			} else {
				missingOutput += len(g.MissingFields)
			}
			extraOutput += len(g.ExtraFields)
		}
		if pr.MissingInputCount != missingInput || pr.MissingOutputCount != missingOutput || pr.ExtraOutputCount != extraOutput {
			t.Errorf("%s counts %d/%d/%d (input, output, extra), want %d/%d/%d from its own gaps",
				pr.Package, pr.MissingInputCount, pr.MissingOutputCount, pr.ExtraOutputCount,
				missingInput, missingOutput, extraOutput)
		}
	}
}

// TestCollectPairs_Repository_ListsThePairsTheDiffRunsOver verifies the
// exported pair listing the enum rule builds on: for every package it yields
// exactly the input pairs analyzePackage keeps (phantoms dropped) followed by
// its output pairs, each carrying its kind, both struct sides and the SDK
// tag preference, in a deterministic order.
func TestCollectPairs_Repository_ListsThePairsTheDiffRunsOver(t *testing.T) {
	root, err := cmdutil.RepositoryRoot(".")
	if err != nil {
		t.Fatalf("repository root: %v", err)
	}
	pkgs, err := shared.LoadToolPackages(root)
	if err != nil {
		t.Fatalf("load packages: %v", err)
	}
	// Determinism is judged on the pairs' identities: a Pair carries go/types
	// values, which are not what two runs have to agree on and which the
	// deepequalerrors vet check refuses to compare.
	identities := func(pairs []Pair) []string {
		out := make([]string, 0, len(pairs))
		for _, pair := range pairs {
			out = append(out, pair.Kind+" "+pair.MCPName+" "+pair.SDKName)
		}
		return out
	}
	checked := 0
	for _, pkg := range pkgs {
		pr, ok := newDiffRun().analyzePackage(pkg)
		if !ok {
			continue
		}
		checked++
		pairs := CollectPairs(pkg)
		inputs, outputs := countPairKinds(t, pr.Package, pairs)
		if inputs != pr.InputPairs || outputs != pr.OutputPairs {
			t.Errorf("%s: CollectPairs = %d inputs / %d outputs, analyzePackage = %d / %d", pr.Package, inputs, outputs, pr.InputPairs, pr.OutputPairs)
		}
		if again := CollectPairs(pkg); !reflect.DeepEqual(identities(pairs), identities(again)) {
			t.Errorf("%s: CollectPairs is not deterministic", pr.Package)
		}
	}
	if checked < 50 {
		t.Fatalf("checked %d packages, want the resolver to attribute pairs across the tree", checked)
	}
}

// countPairKinds checks each pair's shape and returns how many inputs and
// outputs a package's listing carries, reporting an output that precedes an
// input, a pair of the wrong tag preference, or an incomplete pair.
func countPairKinds(t *testing.T, pkgName string, pairs []Pair) (inputs, outputs int) {
	t.Helper()
	for i, pair := range pairs {
		switch {
		case pair.Kind == "input" && outputs > 0:
			t.Errorf("%s: input pair %s after an output pair", pkgName, pair.MCPName)
		case pair.Kind == "input" && !pair.SDKURLTags:
			t.Errorf("%s: input pair %s does not prefer url tags", pkgName, pair.MCPName)
		case pair.Kind == "output" && pair.SDKURLTags:
			t.Errorf("%s: output pair %s prefers url tags", pkgName, pair.MCPName)
		case pair.Kind != "input" && pair.Kind != "output":
			t.Errorf("%s: pair %d has kind %q", pkgName, i, pair.Kind)
		}
		if pair.Kind == "input" {
			inputs++
		} else {
			outputs++
		}
		if pair.MCPType == nil || pair.SDKType == nil || pair.MCPName == "" || pair.SDKName == "" {
			t.Errorf("%s: pair %d is incomplete: %+v", pkgName, i, pair)
		}
		// The SDK name is qualified by its module segment and the MCP name is
		// this package's bare type name, which is what tells the two sides of
		// a pair apart once they are both strings: a crossed pair is complete,
		// deterministic and about two types that were never paired.
		if !strings.Contains(pair.SDKName, ".") || strings.Contains(pair.MCPName, ".") {
			t.Errorf("%s: pair %d names %q on the MCP side and %q on the SDK side, want the qualified name on the SDK side", pkgName, i, pair.MCPName, pair.SDKName)
		}
	}
	return inputs, outputs
}

// TestExtraOutputFields_FlagsInventedScalars verifies R-OUTPUT-EXTRA detection:
// an MCP output json tag with no SDK result counterpart is flagged as extra,
// while SDK-backed tags, the MCP-envelope carve-out, and the "-" sentinel are
// not. This is the mechanical guard for the 1:1 "no invented output" rule.
func TestExtraOutputFields_FlagsInventedScalars(t *testing.T) {
	sdkFields := map[string]string{
		"id":        "int",
		"author_id": "int",
		"iids[]":    "[]int", // url-style SDK tag; normalizes to "iids"
		"milestone": "*v2.Milestone",
		"web_url":   "string",
	}
	mcpFields := map[string]string{
		"id":              "int",      // SDK-backed → not extra
		"iids":            "[]int",    // matches normalizeSDKTag("iids[]") → not extra
		"author_username": "string",   // invented scalar → extra
		"milestone_title": "string",   // invented scalar → extra
		"pagination":      "v2.Page",  // envelope carve-out → not extra
		"next_steps":      "[]string", // envelope carve-out → not extra
		"-":               "string",   // sentinel → not extra
	}

	extras := newDiffRun().extraOutputFields("testpkg", "SomeOutput", mcpFields, sdkFields)

	gotTags := map[string]bool{}
	for _, e := range extras {
		gotTags[e.Tag] = true
	}
	wantExtra := []string{"author_username", "milestone_title"}
	for _, tag := range wantExtra {
		t.Run(tag, func(t *testing.T) {
			if !gotTags[tag] {
				t.Errorf("expected %q reported as extra output field, got %v", tag, extras)
			}
		})
	}
	wantNotExtra := []string{"id", "iids", "pagination", "next_steps", "-"}
	for _, tag := range wantNotExtra {
		t.Run(tag, func(t *testing.T) {
			if gotTags[tag] {
				t.Errorf("did not expect %q reported as extra output field, got %v", tag, extras)
			}
		})
	}
	if len(extras) != len(wantExtra) {
		t.Errorf("extra count = %d (%v), want %d", len(extras), extras, len(wantExtra))
	}
}

// TestExtraOutputFields_DiffPairKindGating verifies no input gap in the
// repository report carries extra fields: the extra-field rule belongs to the
// output diff alone, because an MCP input legitimately carries path ids the SDK
// Options never name. diffPair, which diffs the inputs, attaches no extras at
// all; the output side's extras are exercised by the unit tests of
// extraOutputFields and diffOutputGroup.
func TestExtraOutputFields_DiffPairKindGating(t *testing.T) {
	rep := cachedBuildReport(t, true)
	for _, pr := range rep.Packages {
		for _, g := range pr.Gaps {
			if g.Kind == "input" && len(g.ExtraFields) > 0 {
				t.Errorf("input gap %s/%s carries extra fields %v, want none", pr.Package, g.MCPType, g.ExtraFields)
			}
		}
	}
}

// TestNonResultStructName_ExcludesWrapperOptionsAndTime verifies the name-based
// non-result classifier that prevents the three R-OUTPUT-EXTRA false-positive
// classes: the pagination Response wrapper, *Options request structs, and the
// ISOTime/Time value types.
func TestNonResultStructName_ExcludesWrapperOptionsAndTime(t *testing.T) {
	nonResult := []string{
		"Response",                       // list pagination wrapper
		"ListIssuesOptions",              // request options struct
		"UpdateSecurityAttributeOptions", // request options struct
		"ISOTime",                        // client-go date value type
		"Time",                           // time.Time value type
	}
	for _, name := range nonResult {
		t.Run(name, func(t *testing.T) {
			if !nonResultStructName(name) {
				t.Errorf("nonResultStructName(%q) = false, want true", name)
			}
		})
	}
	result := []string{"Issue", "MergeRequest", "Branch", "PersonalAccessToken", "Response2", "OptionsList"}
	for _, name := range result {
		t.Run(name, func(t *testing.T) {
			if nonResultStructName(name) {
				t.Errorf("nonResultStructName(%q) = true, want false", name)
			}
		})
	}
}

// declare adds one entry to a declaration table for the length of a test, so
// the key forms a table accepts can be exercised without depending on which
// entries the tree carries today. A fixture key that already exists is refused
// rather than overwritten, since removing it afterwards would delete a real
// declaration for every test that runs later.
func declare(t *testing.T, table *declarationTable, key, reason string) {
	t.Helper()
	if _, exists := table.entries[key]; exists {
		t.Fatalf("fixture declaration %q already exists in %s", key, table.name)
	}
	table.entries[key] = reason
	t.Cleanup(func() { delete(table.entries, key) })
}

// TestIsAcceptedRename_AKey_AnswersOnlyItsOwnPackageAndType verifies the one
// key form the accepted-rename table takes: package, type and tag together,
// so a rename answers that tag on that type in that package and nowhere else,
// and a genuinely invented scalar is still reported.
//
// There used to be a second form naming no package, and the table's one entry
// took the type-only form, which excused its tag on every package's type of
// that name. Both are gone, and each case below is one of the ways a key
// missing a part used to answer for somebody else.
//
// The entry is the fixture's own, since the real table is empty: a test
// reading a real entry fails the day it is deleted, for a reason that has
// nothing to do with the rule.
func TestIsAcceptedRename_AKey_AnswersOnlyItsOwnPackageAndType(t *testing.T) {
	declare(t, acceptedOutputRenames, "fixturepkg.FixtureOutput.fixture_rename", "rename fixture")
	// The form the table used to accept for its one entry, declared here to
	// show it no longer answers anything, in fixturepkg or elsewhere.
	declare(t, acceptedOutputRenames, "FixtureOutput.typeonly_rename", "type-only fixture")

	cases := []struct {
		name, pkg, mcpType, tag string
		want                    bool
	}{
		{name: "the declared tag of the declared type", pkg: "fixturepkg", mcpType: "FixtureOutput", tag: "fixture_rename", want: true},
		{name: "the same tag on another type", pkg: "fixturepkg", mcpType: "OtherOutput", tag: "fixture_rename"},
		{name: "the same type and tag in another package", pkg: "otherpkg", mcpType: "FixtureOutput", tag: "fixture_rename"},
		{name: "an invented scalar on the declared type", pkg: "fixturepkg", mcpType: "FixtureOutput", tag: "invented_field"},
		{name: "a key naming no package", pkg: "fixturepkg", mcpType: "FixtureOutput", tag: "typeonly_rename"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := newDiffRun().isAcceptedRename(tc.pkg, tc.mcpType, tc.tag); got != tc.want {
				t.Errorf("isAcceptedRename(%q, %q, %q) = %v, want %v", tc.pkg, tc.mcpType, tc.tag, got, tc.want)
			}
		})
	}
}

// TestExtraOutputFields_SuppressesAllowlistedRename verifies extraOutputFields
// honors the accepted-rename allowlist: an allowlisted rename is not reported as
// extra, while a genuinely invented scalar in the same struct still is.
//
// The rename is the fixture's own declaration, for the reason
// TestIsAcceptedRename_AKey_AnswersOnlyItsOwnPackageAndType gives.
func TestExtraOutputFields_SuppressesAllowlistedRename(t *testing.T) {
	declare(t, acceptedOutputRenames, "fixturepkg.FixtureOutput.renamed_name", "rename fixture")
	sdkFields := map[string]string{
		"name": "string", // SDK scalar that the MCP renames to renamed_name
		"id":   "int",
	}
	mcpFields := map[string]string{
		"renamed_name":   "string", // allowlisted rename of SDK `name` → not extra
		"id":             "int",    // SDK-backed → not extra
		"invented_field": "string", // genuine invented scalar → extra
	}

	// Scoped to "FixtureOutput": renamed_name is suppressed.
	extras := newDiffRun().extraOutputFields("fixturepkg", "FixtureOutput", mcpFields, sdkFields)
	gotTags := map[string]bool{}
	for _, e := range extras {
		gotTags[e.Tag] = true
	}
	if gotTags["renamed_name"] {
		t.Errorf("allowlisted rename renamed_name reported as extra: %v", extras)
	}
	if !gotTags["invented_field"] {
		t.Errorf("genuine invented scalar invented_field not reported as extra: %v", extras)
	}
	if len(extras) != 1 {
		t.Errorf("extra count = %d (%v), want 1 (only invented_field)", len(extras), extras)
	}

	// On a non-allowlisted MCP type, renamed_name IS reported (proves it is the
	// allowlist, not a generic suppression, that hides it above).
	other := newDiffRun().extraOutputFields("fixturepkg", "UnlistedOutput", mcpFields, sdkFields)
	otherTags := map[string]bool{}
	for _, e := range other {
		otherTags[e.Tag] = true
	}
	if !otherTags["renamed_name"] {
		t.Errorf("renamed_name should be extra on UnlistedOutput (not allowlisted): %v", other)
	}
}

// TestBuildReport_NoFalsePositiveExtras is the real-repo regression guard for the
// three R-OUTPUT-EXTRA false-positive classes. It asserts that:
//
//   - list converters taking the v2.Response pagination wrapper no longer report
//     their element slice (merge_requests, discussions, events, award_emoji,
//     runners) as extra;
//   - converters whose only client-go arg is an *Options struct or a time value
//     type no longer mis-pair (securityattributes/securitycategories show no
//     Options-sourced extras; accesstokens no longer pairs against ISOTime);
//   - the issue family (issues, issuenotes, issuediscussions) reports ZERO
//     extras after the cleanup.
func TestBuildReport_NoFalsePositiveExtras(t *testing.T) {
	rep := cachedBuildReport(t, false)

	// No output pair may be formed against a non-result SDK struct.
	for _, pr := range rep.Packages {
		for _, g := range pr.Gaps {
			if g.Kind != "output" {
				continue
			}
			sdk := g.SDKType
			if sdkLeaf(sdk) == "Response" ||
				strings.HasSuffix(sdk, "Options") ||
				strings.HasSuffix(sdk, "ISOTime") ||
				sdkLeaf(sdk) == "Time" {
				t.Errorf("%s: output pair %s mis-paired against non-result SDK struct %q (extras: %v)",
					pr.Package, g.MCPType, sdk, g.ExtraFields)
			}
		}
	}

	// The issue family must report zero extras after the family cleanup.
	for _, name := range []string{"issues", "issuenotes", "issuediscussions"} {
		t.Run(name, func(t *testing.T) {
			pr := findPackage(t, rep, name)
			if pr.ExtraOutputCount != 0 {
				var tags []string
				for _, g := range pr.Gaps {
					for _, e := range g.ExtraFields {
						tags = append(tags, e.Tag)
					}
				}
				t.Errorf("package %q has %d extra output fields, want 0 (tags: %v)", name, pr.ExtraOutputCount, tags)
			}
		})
	}
}

// TestDiffOutputGroup_UnionMultiConverter verifies FIX A: an MCP output type
// produced by two converters paired to a lean and a full SDK struct is diffed
// against the UNION of their fields. A field present only on the full struct is
// neither EXTRA (vs the lean struct) nor MISSING (vs the full struct), and a
// field genuinely absent from BOTH SDK structs is still reported.
func TestDiffOutputGroup_UnionMultiConverter(t *testing.T) {
	// MCP output mirrors the FULL SDK struct plus one invented scalar.
	mcp := makeStruct(
		structField{"ID", "id", tInt},
		structField{"Title", "title", tString},
		structField{"Pipeline", "pipeline", tString}, // only on the full SDK struct
		structField{"Invented", "invented_scalar", tString},
	)
	lean := makeStruct(
		structField{"ID", "id", tInt},
		structField{"Title", "title", tString},
	)
	full := makeStruct(
		structField{"ID", "id", tInt},
		structField{"Title", "title", tString},
		structField{"Pipeline", "pipeline", tString},
		structField{"Author", "author", tString}, // absent from MCP → genuine MISSING
	)

	group := outputGroup{
		mcpName: "Output",
		mcpType: mcp,
		pairs: []structPair{
			{mcpName: "Output", mcpType: mcp, sdkName: "v2.Lean", sdkType: lean},
			{mcpName: "Output", mcpType: mcp, sdkName: "v2.Full", sdkType: full},
		},
	}
	g := newDiffRun().diffOutputGroup("testpkg", group)

	if g.SDKType != "v2.Full|v2.Lean" {
		t.Errorf("group SDKType = %q, want joined union %q", g.SDKType, "v2.Full|v2.Lean")
	}

	// "pipeline" is present on the full struct, so it must NOT be extra even though
	// the lean struct lacks it.
	for _, e := range g.ExtraFields {
		if e.Tag == "pipeline" {
			t.Errorf("pipeline reported EXTRA despite being in the union: %v", g.ExtraFields)
		}
	}
	// The only genuine invented scalar must be reported.
	wantExtra := map[string]bool{"invented_scalar": true}
	gotExtra := map[string]bool{}
	for _, e := range g.ExtraFields {
		gotExtra[e.Tag] = true
	}
	if !reflect.DeepEqual(gotExtra, wantExtra) {
		t.Errorf("extra fields = %v, want only invented_scalar", g.ExtraFields)
	}

	// "pipeline" must NOT be missing (present on MCP and in the union); "author"
	// (in the union but absent from MCP) is the only genuine missing field.
	wantMissing := map[string]bool{"author": true}
	gotMissing := map[string]bool{}
	for _, m := range g.MissingFields {
		gotMissing[m.Tag] = true
	}
	if !reflect.DeepEqual(gotMissing, wantMissing) {
		t.Errorf("missing fields = %v, want only author", g.MissingFields)
	}
}

// TestOutputGroups_BucketsByMCPType verifies output pairs sharing one MCP type
// name collapse into a single group whose pairs carry both SDK structs.
func TestOutputGroups_BucketsByMCPType(t *testing.T) {
	a := makeStruct(structField{"ID", "id", tInt})
	b := makeStruct(structField{"ID", "id", tInt})
	mcp := makeStruct(structField{"ID", "id", tInt})
	pairs := map[[2]string]structPair{
		{"Output", "A"}:    {mcpName: "Output", mcpType: mcp, sdkName: "v2.A", sdkType: a},
		{"Output", "B"}:    {mcpName: "Output", mcpType: mcp, sdkName: "v2.B", sdkType: b},
		{"Listed", "List"}: {mcpName: "Listed", mcpType: mcp, sdkName: "v2.List", sdkType: a},
	}
	groups := outputGroups(pairs)
	if len(groups) != 2 {
		t.Fatalf("got %d groups, want 2 (Listed, Output)", len(groups))
	}
	// Deterministic order: Listed before Output.
	if groups[0].mcpName != "Listed" || groups[1].mcpName != "Output" {
		t.Fatalf("group order = [%s,%s], want [Listed,Output]", groups[0].mcpName, groups[1].mcpName)
	}
	if len(groups[1].pairs) != 2 {
		t.Errorf("Output group has %d pairs, want 2", len(groups[1].pairs))
	}
}

// TestAllIncompatible_RequiresEveryPairing verifies a tag is flagged as a
// mismatch only when the MCP type is incompatible with EVERY SDK type carrying
// that tag; a single compatible pairing suppresses the flag.
func TestAllIncompatible_RequiresEveryPairing(t *testing.T) {
	// Compatible in at least one pairing (string↔string) → not flagged.
	if _, ok := allIncompatible("string", []string{"v2.Commit", "string"}); ok {
		t.Errorf("allIncompatible flagged a tag compatible in one pairing")
	}
	// Incompatible in every pairing → flagged, representative SDK returned.
	sdk, ok := allIncompatible("string", []string{"v2.Commit", "v2.Pipeline"})
	if !ok || sdk != "v2.Commit" {
		t.Errorf("allIncompatible = (%q,%v), want (v2.Commit,true)", sdk, ok)
	}
	// Empty pairing list → not flagged.
	if _, emptyOK := allIncompatible("string", nil); emptyOK {
		t.Errorf("allIncompatible flagged with no SDK types")
	}
}

// TestDisjointPhantomInput_SkipsDisjointHelperOptions verifies FIX B: an input
// struct paired against an Options struct with ZERO field overlap is skipped as
// a phantom ONLY when the same input struct also has a genuinely-overlapping
// Options pairing (the DiffPosition↔PositionOptions case). A disjoint pairing
// that is the input struct's SOLE pairing (path-id-only input vs all-query
// options) is kept as a genuine candidate gap.
func TestDisjointPhantomInput_SkipsDisjointHelperOptions(t *testing.T) {
	// DiffPosition mirrors PositionOptions (full overlap) but a helper also builds
	// ListMergeRequestDiffsOptions (disjoint list options) inside the same func.
	diffPosition := makeStruct(
		structField{"BaseSHA", "base_sha", tString},
		structField{"NewPath", "new_path", tString},
		structField{"NewLine", "new_line", tInt},
	)
	positionOpts := makeStruct(
		structField{"BaseSHA", "base_sha", tString}, // overlaps DiffPosition
		structField{"NewPath", "new_path", tString},
		structField{"NewLine", "new_line", tInt},
	)
	listDiffsOpts := makeStruct(
		structField{"Page", "page", tInt}, // disjoint from DiffPosition
		structField{"PerPage", "per_page", tInt},
		structField{"Sort", "sort", tString},
	)

	genuinePair := structPair{mcpName: "DiffPosition", mcpType: diffPosition, sdkName: "v2.PositionOptions", sdkType: positionOpts, sdkURLTags: true}
	phantomPair := structPair{mcpName: "DiffPosition", mcpType: diffPosition, sdkName: "v2.ListMergeRequestDiffsOptions", sdkType: listDiffsOpts, sdkURLTags: true}

	all := map[[2]string]structPair{
		{"DiffPosition", "PositionOptions"}:              genuinePair,
		{"DiffPosition", "ListMergeRequestDiffsOptions"}: phantomPair,
	}

	if disjointPhantomInput(genuinePair, all) {
		t.Errorf("genuine overlapping pairing (PositionOptions) wrongly flagged as phantom")
	}
	if !disjointPhantomInput(phantomPair, all) {
		t.Errorf("disjoint helper pairing (ListMergeRequestDiffsOptions) not flagged as phantom")
	}

	// A path-id-only input whose ONLY pairing is disjoint must be KEPT (no other
	// overlapping pairing exists), preserving genuine candidate gaps like
	// groups GetInput vs GetGroupOptions.
	getInput := makeStruct(structField{"GroupID", "group_id", tString})
	getGroupOpts := makeStruct(
		structField{"WithProjects", "with_projects", tString},
		structField{"WithCustomAttributes", "with_custom_attributes", tString},
	)
	solePair := structPair{mcpName: "GetInput", mcpType: getInput, sdkName: "v2.GetGroupOptions", sdkType: getGroupOpts, sdkURLTags: true}
	soleAll := map[[2]string]structPair{
		{"GetInput", "GetGroupOptions"}: solePair,
	}
	if disjointPhantomInput(solePair, soleAll) {
		t.Errorf("sole disjoint pairing (GetInput vs GetGroupOptions) wrongly flagged as phantom; genuine candidate gap lost")
	}
}

// TestBuildReport_NoDiffPositionPhantomInput is the real-repo regression guard
// for FIX B: the mrdiscussions/mrdraftnotes DiffPosition input struct must pair
// only against gl.PositionOptions, never the list/diff options a helper builds.
func TestBuildReport_NoDiffPositionPhantomInput(t *testing.T) {
	rep := cachedBuildReport(t, false)
	for _, name := range []string{"mrdiscussions", "mrdraftnotes"} {
		t.Run(name, func(t *testing.T) {
			pr := findPackage(t, rep, name)
			for _, g := range pr.Gaps {
				if g.Kind != "input" || g.MCPType != "DiffPosition" {
					continue
				}
				if g.SDKType != "v3.PositionOptions" {
					t.Errorf("%s: DiffPosition paired against %q, want only v3.PositionOptions (phantom not suppressed): missing=%v",
						name, g.SDKType, g.MissingFields)
				}
			}
		})
	}
}

// TestBuildReport_UnionsMultiConverterOutput is the real-repo regression guard
// for FIX A: the mergerequests Output (produced from both BasicMergeRequest and
// MergeRequest) must report a single joined-SDK output gap with no extras and
// none of the MergeRequest-only fields reported as missing.
func TestBuildReport_UnionsMultiConverterOutput(t *testing.T) {
	rep := cachedBuildReport(t, false)
	mr := findPackage(t, rep, "mergerequests")
	var outputs []gap
	for _, g := range mr.Gaps {
		if g.Kind == "output" && g.MCPType == "Output" {
			outputs = append(outputs, g)
		}
	}
	if len(outputs) != 1 {
		t.Fatalf("mergerequests Output produced %d output gaps, want 1 unioned gap: %+v", len(outputs), outputs)
	}
	g := outputs[0]
	if !strings.Contains(g.SDKType, "|") {
		t.Errorf("unioned Output SDKType = %q, want joined names (A|B)", g.SDKType)
	}
	if len(g.ExtraFields) != 0 {
		t.Errorf("mergerequests Output has %d extra fields after union, want 0: %v", len(g.ExtraFields), g.ExtraFields)
	}
	// MergeRequest-only fields must not surface as missing on the union.
	for _, m := range g.MissingFields {
		switch m.Tag {
		case "head_pipeline", "pipeline", "user", "work_in_progress":
			t.Errorf("MergeRequest-only field %q wrongly reported missing on union", m.Tag)
		}
	}
}

// sdkLeaf returns the type name after the last "." in an SDK type string
// (e.g. "v2.Response" → "Response").
func sdkLeaf(sdk string) string {
	if _, leaf, found := strings.CutLast(sdk, "."); found {
		return leaf
	}
	return sdk
}

func findPackage(t *testing.T, rep report, name string) packageReport {
	t.Helper()
	for _, pr := range rep.Packages {
		if pr.Package == name {
			return pr
		}
	}
	t.Fatalf("package %q not found in report", name)
	return packageReport{}
}

// TestWithSharedShapes_TheSharedPackage_IsAddedOnlyWithItsSource verifies which
// imported package the field diff reads beside the tool packages: the shared
// shapes package, once, and only when the load handed it over with its syntax
// and type information, since a converter is found by walking a body. A tree
// whose packages import no such package is diffed as it was.
func TestWithSharedShapes_TheSharedPackage_IsAddedOnlyWithItsSource(t *testing.T) {
	const sharedPath = "example.com/x" + sharedShapesPathSuffix
	withSource := &packages.Package{PkgPath: sharedPath, Syntax: []*ast.File{{}}, TypesInfo: &types.Info{}}
	cases := []struct {
		name     string
		imported *packages.Package
		path     string
		want     bool
	}{
		{name: "the shared package with its source", imported: withSource, path: sharedPath, want: true},
		{name: "the shared package without syntax", imported: &packages.Package{PkgPath: sharedPath, TypesInfo: &types.Info{}}, path: sharedPath},
		{name: "the shared package without type information", imported: &packages.Package{PkgPath: sharedPath, Syntax: []*ast.File{{}}}, path: sharedPath},
		{name: "another package with its source", imported: &packages.Package{PkgPath: "example.com/x/internal/gitlab", Syntax: []*ast.File{{}}, TypesInfo: &types.Info{}}, path: "example.com/x/internal/gitlab"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tools := []*packages.Package{
				{PkgPath: "example.com/x/internal/tools/one", Imports: map[string]*packages.Package{tc.path: tc.imported}},
				{PkgPath: "example.com/x/internal/tools/two", Imports: map[string]*packages.Package{tc.path: tc.imported}},
			}

			got := withSharedShapes(tools)

			want := slices.Clone(tools)
			if tc.want {
				want = append(want, tc.imported)
			}
			if !slices.Equal(got, want) {
				t.Errorf("withSharedShapes() = %v, want %v", got, want)
			}
		})
	}
}

// TestBuildReport_Repository_ReportsTheConvertersOfTheSharedShapes is the
// witness of the field diff reading internal/toolutil, against the pinned
// client-go, written against nothing the parent of the change that added it
// lacked so that it failed there on the report rather than on the build.
//
// A merge request's head_pipeline is filled by toolutil.NewPipelineOutput,
// which no domain package declares, so gl.Pipeline was paired with nothing and
// a key client-go adds to it reached no R-OUTPUT finding. The report now
// carries a toolutil entry, and PipelineOutput publishes every key gl.Pipeline
// deserializes and no other, three of them with a type of its own (the
// detailed status and the user as the shared shapes, the source as a string).
// The bump to v3.38.1, whose gl.Pipeline carries archived (v3.36.0), turned
// this pair into the missing field it predicted, which PipelineOutput now
// publishes. The one key it leaves out on purpose is name: gl.Pipeline
// decodes it, and only API::Entities::Ci::PipelineWithMetadata sends it,
// which no key PipelineOutput is published under is rendered with (issue
// 1603), so the pair reports it missing and nothing else.
func TestBuildReport_Repository_ReportsTheConvertersOfTheSharedShapes(t *testing.T) {
	toolutil := findPackage(t, cachedBuildReport(t, false), "toolutil")
	if toolutil.OutputPairs == 0 {
		t.Fatalf("toolutil = %+v, want its converters paired", toolutil)
	}

	index := slices.IndexFunc(toolutil.Gaps, func(g gap) bool { return g.MCPType == "PipelineOutput" })
	if index < 0 {
		t.Fatal("no gap for toolutil.PipelineOutput, want its pair with gl.Pipeline reported with the keys whose types differ")
	}
	pipeline := toolutil.Gaps[index]
	missing := make([]string, 0, len(pipeline.MissingFields))
	for _, field := range pipeline.MissingFields {
		missing = append(missing, field.Tag)
	}
	if !slices.Equal(missing, []string{"name"}) || len(pipeline.ExtraFields) > 0 {
		t.Errorf("PipelineOutput against gl.Pipeline = missing %+v, extra %+v; want name alone missing in v3.56.1", pipeline.MissingFields, pipeline.ExtraFields)
	}
	mismatched := make([]string, 0, len(pipeline.TypeMismatches))
	for _, mismatch := range pipeline.TypeMismatches {
		mismatched = append(mismatched, mismatch.Tag)
	}
	if want := []string{"detailed_status", "source", "user"}; !slices.Equal(mismatched, want) {
		t.Errorf("PipelineOutput type mismatches = %v, want %v", mismatched, want)
	}
}

// TestBuildReport_Repository_PairsTheConvertersTheSharedShapesDeclare verifies
// the pair that witness reads is the one the shared package declares: the
// load hands the field diff toolutil after the tool packages, and its
// converters pair PipelineOutput with gl.Pipeline.
func TestBuildReport_Repository_PairsTheConvertersTheSharedShapesDeclare(t *testing.T) {
	root, err := cmdutil.RepositoryRoot(".")
	if err != nil {
		t.Fatalf("repository root: %v", err)
	}
	pkgs, err := shared.LoadToolPackages(root)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	all := withSharedShapes(pkgs)
	if !slices.ContainsFunc(CollectPairs(all[len(all)-1]), func(pair Pair) bool {
		return pair.Kind == "output" && pair.MCPName == "PipelineOutput" && pair.SDKNamed.Obj().Name() == "Pipeline"
	}) {
		t.Fatal("no output pair of toolutil.PipelineOutput with gl.Pipeline")
	}
}

// sharedShapeSDK is the part of client-go the shared shapes fixture reads: a
// widget and the part it carries. A tilde stands for a backtick.
const sharedShapeSDK = `package gitlab

type Part struct {
	ID   int64  ~json:"id"~
	Name string ~json:"name"~
}

type Widget struct {
	ID   int64 ~json:"id"~
	Part *Part ~json:"part"~
}

type Client struct{}
`

// sharedShapeSources are the shared shapes package of the fixture, whose
// converter alone reads gl.Part, and a domain package handing it the part.
var sharedShapeSources = []toolSource{
	{path: "example.com/x/internal/toolutil", source: `package toolutil

import gl "` + fixtureSDKPath + `"

type PartOutput struct {
	ID   int64  ~json:"id"~
	Name string ~json:"name"~
}

func NewPartOutput(p *gl.Part) PartOutput { return PartOutput{ID: p.ID, Name: p.Name} }
`},
	{path: "example.com/x/internal/tools/widgets", source: `package widgets

import (
	gl "` + fixtureSDKPath + `"
	"example.com/x/internal/toolutil"
)

type Output struct {
	ID   int64               ~json:"id"~
	Part toolutil.PartOutput ~json:"part"~
}

func NewOutput(w *gl.Widget) Output { return Output{ID: w.ID, Part: toolutil.NewPartOutput(w.Part)} }
`},
}

// TestWithSharedShapes_AKeyClientGoAddsUnderASharedShape_IsReportedOnTheSharedPackage
// verifies, from a stand-in tree to the report, what reading the shared
// shapes package buys. The domain package converts its widget and hands the
// part to toolutil.NewPartOutput, so no pair of its own names gl.Part. Read
// with the shared package, the field diff pairs PartOutput with gl.Part: with
// the SDK as it stands the pair has no gap, and with an SDK whose Part gains
// archived, which is what a client-go bump does to gl.Pipeline, the pair
// reports archived missing on the shared package.
func TestWithSharedShapes_AKeyClientGoAddsUnderASharedShape_IsReportedOnTheSharedPackage(t *testing.T) {
	cases := []struct {
		name string
		sdk  string
		want []string
	}{
		{name: "the SDK as it stands", sdk: sharedShapeSDK},
		{
			name: "an SDK whose part gains a key",
			sdk:  strings.NewReplacer("\tName string ~json:\"name\"~\n", "\tName string ~json:\"name\"~\n\tArchived bool ~json:\"archived\"~\n").Replace(sharedShapeSDK),
			want: []string{"PartOutput.archived"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The domain package alone, as the load hands the tool packages
			// over: the shared one is what withSharedShapes adds.
			shapes := sharedShapeReports(checkedTree(t, tc.sdk, sharedShapeSources...)[1:])

			if len(shapes) != 1 || shapes[0].OutputPairs != 1 {
				t.Fatalf("toolutil reports = %+v, want one entry pairing its converter", shapes)
			}
			var missing []string
			for _, g := range shapes[0].Gaps {
				for _, field := range g.MissingFields {
					missing = append(missing, g.MCPType+"."+field.Tag)
				}
			}
			if !slices.Equal(missing, tc.want) {
				t.Errorf("missing fields = %v, want %v", missing, tc.want)
			}
		})
	}
}

// sharedShapeReports runs the field diff over the tool packages of a tree the
// way buildReport does, the shared shapes package included, and keeps the
// shared package's entries.
func sharedShapeReports(tools []*packages.Package) []packageReport {
	run := newDiffRun()
	var out []packageReport
	for _, pkg := range withSharedShapes(tools) {
		if pr, ok := run.analyzePackage(pkg); ok && pr.Package == "toolutil" {
			out = append(out, pr)
		}
	}
	return out
}

// TestDocGroundedSuppression verifies the doc-grounded carve-outs: a curated
// reference subset suppresses missing-field reporting for the whole nested type,
// and a doc-omitted field suppresses a single top-level SDK field — both keyed by
// "<package>.<type>" / "<package>.<type>.<tag>" so they never leak across packages.
//
// Both entries are the fixture's own. The table entries this test used to read,
// environments.DeployableOutput and environments.Output.project, answer no
// finding of today's tree, and a rule test resting on them would fail the day
// they are deleted rather than the day the rule breaks.
func TestDocGroundedSuppression(t *testing.T) {
	declare(t, curatedRefSubsets, "fixturepkg.CuratedOutput", "curated subset fixture")
	declare(t, docOmittedFields, "fixturepkg.Output.omitted_field", "doc-omitted fixture")
	run := newDiffRun()

	if !run.isCuratedRefSubset("fixturepkg", "CuratedOutput") {
		t.Error("CuratedOutput should be a curated ref subset in fixturepkg")
	}
	if run.isCuratedRefSubset("otherpkg", "CuratedOutput") {
		t.Error("curated ref subset must be package-scoped, not global")
	}
	if !run.isDocOmittedField("fixturepkg", "Output", "omitted_field") {
		t.Error("fixturepkg.Output.omitted_field should be a doc-omitted field")
	}
	if run.isDocOmittedField("fixturepkg", "Output", "name") {
		t.Error("name is documented and must not be treated as doc-omitted")
	}
	if run.isDocOmittedField("otherpkg", "Output", "omitted_field") {
		t.Error("a doc-omitted field must be package-scoped, not global")
	}
	if run.isDocOmittedField("fixturepkg", "OtherOutput", "omitted_field") {
		t.Error("a doc-omitted field must be scoped to its own type")
	}
}

// TestBuildReport_AuditedPairFloors pins the number of SDK↔MCP struct pairs
// the R-OUTPUT/R-INPUT resolver attributes, globally and for every package
// whose output shapes are shared through internal/toolutil. The pairing is
// converter-driven: each domain must keep a thin package-local converter
// (possibly a one-line delegate to the toolutil constructor, returning the
// local alias type) or its shapes silently fall out of 1:1 audit coverage —
// exactly the regression this guard exists to catch (output pairs once
// dropped 323→300 when the dedup pass deleted local converters in favor of
// direct toolutil.New* calls, and no audit or test noticed).
//
// If a floor fails after adding or intentionally removing tools, first check
// that every shared-shape package still declares its local converter
// wrappers; only lower a floor when the pair genuinely no longer exists (a
// removed action/shape), and raise it when new pairs are added so the guard
// stays tight.
func TestBuildReport_AuditedPairFloors(t *testing.T) {
	rep := cachedBuildReport(t, false)

	// Floor history: 554 → 545 with Go 1.27's promoted-field composite
	// literals (modernize/embedlit rewrote `Opts{ListOptions: gl.ListOptions{…}}`
	// to promoted fields, removing the inner literal). The dropped pairs were
	// the redundant `input × gl.ListOptions` keys those inner literals minted;
	// each survives as the outer `input × gl.List*Options` pair, whose
	// flattenFields already audits the embedded ListOptions fields.
	//
	// Output floor 324 → 320 with the phantom removal in `events`: GitLab's
	// Event entity exposes no `data`, so `ProjectEventDataOutput` went with the
	// field and took the whole tree it was the only reader of with it
	// (`RepositoryOutput`, `CommitOutput`, `CommitStatsOutput`,
	// `PipelineInfoOutput`), and their pairings with it. Nothing about
	// converter detection changed, which is what this floor is watching for.
	const minInputPairs, minOutputPairs = 545, 320
	if rep.Summary.InputPairs < minInputPairs {
		t.Errorf("summary input_pairs = %d, want >= %d (resolver or handler-detection regression)", rep.Summary.InputPairs, minInputPairs)
	}
	if rep.Summary.OutputPairs < minOutputPairs {
		t.Errorf("summary output_pairs = %d, want >= %d (converter-detection regression: a shared toolutil shape may have lost its package-local converter wrapper)", rep.Summary.OutputPairs, minOutputPairs)
	}

	// Output-pair floors for the packages whose shapes are toolutil-shared:
	// these are the ones that go blind first when a local converter is removed.
	//
	// issuelinks 14 → 10 when a link's two issues became the IssueBasic shape
	// lib/api/entities/issue_link.rb renders: the epic, epic author, _links,
	// label_details and iteration mirrors went with the keys only they filled,
	// and their converters with them. Converter detection did not change.
	//
	// branches 4 → 3 when a branch's commit became the keys
	// ::API::Entities::Commit renders (issue 1603): its last_pipeline mirror
	// went with the CommitDetail keys only it filled, and its converter with
	// it.
	outputFloors := map[string]int{
		"boards":              8,
		"branches":            3,
		"commits":             6,
		"enterpriseusers":     2,
		"groupboards":         7,
		"groupmembers":        6,
		"groups":              11,
		"impersonationtokens": 2,
		"issuelinks":          10,
		"members":             3,
		"mergerequests":       5,
		"resourceevents":      9,
		"users":               5,
	}
	for name, floor := range outputFloors {
		t.Run(name, func(t *testing.T) {
			pr := findPackage(t, rep, name)
			if pr.OutputPairs < floor {
				t.Errorf("%s output_pairs = %d, want >= %d (lost audited pair; check the package-local converter wrappers for its toolutil-shared shapes)", name, pr.OutputPairs, floor)
			}
		})
	}
}

// taggedField is a synthetic struct field carrying a raw struct tag, for the
// helpers that read url tags rather than json ones.
type taggedField struct {
	name   string
	tag    string
	goType types.Type
}

// makeStructWithTags builds a *types.Struct whose fields carry raw tags.
func makeStructWithTags(fields ...taggedField) *types.Struct {
	vars := make([]*types.Var, 0, len(fields))
	tags := make([]string, 0, len(fields))
	for _, f := range fields {
		vars = append(vars, types.NewField(token.NoPos, nil, f.name, f.goType, false))
		tags = append(tags, f.tag)
	}
	return types.NewStruct(vars, tags)
}

// namedStruct declares a named struct type in pkg, for the type-shape helpers
// that read go/types values directly instead of loading a package.
func namedStruct(pkg *types.Package, name string, st *types.Struct) *types.Named {
	return types.NewNamed(types.NewTypeName(token.NoPos, pkg, name, nil), st, nil)
}

// TestDerefNamedStruct_Types_UnwrapsOnePointer verifies the resolver accepts a
// named struct directly or behind one pointer and rejects everything else: a
// nil type, a basic type, and a named type whose underlying is not a struct.
func TestDerefNamedStruct_Types_UnwrapsOnePointer(t *testing.T) {
	pkg := types.NewPackage("example.com/sdk", "sdk")
	branch := namedStruct(pkg, "Branch", makeStruct(structField{name: "Name", jsonTag: "name", goType: tString}))
	alias := types.NewNamed(types.NewTypeName(token.NoPos, pkg, "ISOTime", nil), tString, nil)

	cases := []struct {
		name string
		typ  types.Type
		want bool
	}{
		{name: "nil_type", typ: nil, want: false},
		{name: "basic_type", typ: tString, want: false},
		{name: "named_non_struct", typ: alias, want: false},
		{name: "pointer_to_named_non_struct", typ: types.NewPointer(alias), want: false},
		{name: "named_struct", typ: branch, want: true},
		{name: "pointer_to_named_struct", typ: types.NewPointer(branch), want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			named, st, ok := derefNamedStruct(tc.typ)
			if ok != tc.want {
				t.Fatalf("derefNamedStruct = %v, want %v", ok, tc.want)
			}
			if ok && (named != branch || st == nil) {
				t.Errorf("derefNamedStruct returned %v/%v, want the Branch struct", named, st)
			}
		})
	}
}

// TestStructUnder_Types_ReachesTheStructThroughPointerAndName verifies the
// embedded-field walk reaches a struct given inline, named, or behind a
// pointer, and reports nothing for a non-struct.
func TestStructUnder_Types_ReachesTheStructThroughPointerAndName(t *testing.T) {
	pkg := types.NewPackage("example.com/sdk", "sdk")
	inline := makeStruct(structField{name: "ID", jsonTag: "id", goType: tInt})
	named := namedStruct(pkg, "ListOptions", inline)

	cases := []struct {
		name string
		typ  types.Type
		want bool
	}{
		{name: "inline_struct", typ: inline, want: true},
		{name: "named_struct", typ: named, want: true},
		{name: "pointer_to_named_struct", typ: types.NewPointer(named), want: true},
		{name: "pointer_to_inline_struct", typ: types.NewPointer(inline), want: true},
		{name: "basic_type", typ: tString, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, ok := structUnder(tc.typ)
			if ok != tc.want {
				t.Fatalf("structUnder = %v, want %v", ok, tc.want)
			}
			if ok && st != inline {
				t.Error("structUnder returned a different struct than the one declared")
			}
		})
	}
}

// TestSDKTypeName_Packages_QualifyWithTheLastSegment verifies the SDK type
// name reported in a gap is qualified by the package's last path segment, and
// that a type with no package (a synthetic or universe type) keeps its bare
// name instead of gaining an empty qualifier.
func TestSDKTypeName_Packages_QualifyWithTheLastSegment(t *testing.T) {
	cases := []struct {
		name string
		pkg  *types.Package
		want string
	}{
		{name: "versioned_sdk_path", pkg: types.NewPackage("example.com/api/client-go/v2", "sdk"), want: "v2.Branch"},
		{name: "single_segment_path", pkg: types.NewPackage("sdk", "sdk"), want: "sdk.Branch"},
		{name: "no_package", pkg: nil, want: "Branch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			named := namedStruct(tc.pkg, "Branch", makeStruct())
			if got := sdkTypeName(named); got != tc.want {
				t.Errorf("sdkTypeName = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestNonResultSDKStruct_Types_ExcludeWrappersAndTimeValues verifies the
// name-based rule and the package-based one together: an SDK result struct is
// audited, while the pagination wrapper, an *Options request struct and any
// struct from the standard time package are not.
func TestNonResultSDKStruct_Types_ExcludeWrappersAndTimeValues(t *testing.T) {
	sdk := types.NewPackage("example.com/api/client-go/v2", "sdk")
	timePkg := types.NewPackage("time", "time")

	cases := []struct {
		name string
		typ  *types.Named
		want bool
	}{
		{name: "result_struct", typ: namedStruct(sdk, "Branch", makeStruct()), want: false},
		{name: "pagination_wrapper", typ: namedStruct(sdk, "Response", makeStruct()), want: true},
		{name: "options_struct", typ: namedStruct(sdk, "ListBranchesOptions", makeStruct()), want: true},
		{name: "time_package_struct", typ: namedStruct(timePkg, "Duration", makeStruct()), want: true},
		// A named type belonging to no package is judged by its name alone:
		// the package rule has nothing to read and must not be asked.
		{name: "struct_with_no_package", typ: namedStruct(nil, "Branch", makeStruct()), want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := nonResultSDKStruct(tc.typ); got != tc.want {
				t.Errorf("nonResultSDKStruct(%s) = %v, want %v", tc.typ.Obj().Name(), got, tc.want)
			}
		})
	}
}

// embedChain wraps st in levels untagged embedded structs, so the caller can
// put the flattener's recursion limit exactly where it wants it.
func embedChain(st *types.Struct, levels int) *types.Struct {
	for range levels {
		embedded := types.NewField(token.NoPos, nil, "Embedded", st, true)
		st = types.NewStruct([]*types.Var{embedded}, []string{""})
	}
	return st
}

// TestFlattenInto_Nesting_StopsAtNilAndDepth verifies the field flattener's
// two guards: a nil struct contributes nothing, and embedding deeper than the
// recursion limit stops rather than descending forever.
//
// The limit is asserted on both sides of where it falls, because a limit only
// tested well past it is satisfied by any smaller one: six levels of embedding
// is the deepest a field is still read from, and seven is the first it is not.
func TestFlattenInto_Nesting_StopsAtNilAndDepth(t *testing.T) {
	var met []fieldCandidate
	if tagged := flattenInto(nil, []string{tagKeyJSON}, &met, 0); tagged || len(met) != 0 {
		t.Errorf("flattenInto(nil) = %v and met %v, want nothing", tagged, met)
	}

	// The tag is deliberately not the snake_case of the field name. A walk that
	// stops one level too early leaves nothing tagged behind it, which sends
	// flattenFields to its name-keyed fallback, and that fallback would reach
	// the very same field under the name "deep", so a fixture whose tag and
	// field name agree reports the field found either way.
	deepest := makeStruct(structField{name: "Deep", jsonTag: "deep_field", goType: tString})
	cases := []struct {
		name    string
		levels  int
		reached bool
	}{
		{name: "no_embedding", levels: 0, reached: true},
		{name: "one_level", levels: 1, reached: true},
		{name: "the_deepest_level_read", levels: 6, reached: true},
		{name: "one_level_past_the_limit", levels: 7, reached: false},
		{name: "far_past_the_limit", levels: 8, reached: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := flattenFields(embedChain(deepest, tc.levels), []string{tagKeyJSON})
			want := map[string]string{"deep_field": typNameString}
			if !tc.reached {
				want = map[string]string{}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("flattenFields at %d level(s) = %v, want %v", tc.levels, got, want)
			}
		})
	}
}

// TestFlattenInto_EmbeddedFields_AreDescendedIntoOnlyWhenTheyCarryNoTag
// verifies which field the flattener steps through and which it records.
//
// Both halves have been wrong in a way no whole-tree run would show. An
// embedded field that carries a tag is a key of its own in the document
// encoding/json writes, so descending into it would publish its members under
// the parent and lose the key; and a named field carrying no tag is not
// serialized at all, so descending into that one would invent members the SDK
// never sends under names nothing reads.
func TestFlattenInto_EmbeddedFields_AreDescendedIntoOnlyWhenTheyCarryNoTag(t *testing.T) {
	inner := makeStruct(structField{name: "Inner", jsonTag: "inner", goType: tString})

	t.Run("an embedded field with a tag is a key, not a path", func(t *testing.T) {
		st := types.NewStruct(
			[]*types.Var{types.NewField(token.NoPos, nil, "Embedded", inner, true)},
			[]string{`json:"embedded"`},
		)

		got := flattenFields(st, []string{tagKeyJSON})

		if _, descended := got["inner"]; descended || len(got) != 1 || got["embedded"] == "" {
			t.Errorf("flattenFields = %v, want the embedded tag alone", got)
		}
	})

	t.Run("a named field with no tag is neither a key nor a path", func(t *testing.T) {
		st := types.NewStruct([]*types.Var{
			types.NewField(token.NoPos, nil, "Named", inner, false),
			types.NewField(token.NoPos, nil, "Kept", tString, false),
		}, []string{"", `json:"kept"`})

		got := flattenFields(st, []string{tagKeyJSON})

		if _, descended := got["inner"]; descended || len(got) != 1 || got["kept"] != typNameString {
			t.Errorf("flattenFields = %v, want the tagged field alone", got)
		}
	})

	t.Run("an embedded non-struct with no tag contributes nothing", func(t *testing.T) {
		st := types.NewStruct([]*types.Var{
			types.NewField(token.NoPos, nil, "Duration", tInt, true),
			types.NewField(token.NoPos, nil, "Kept", tString, false),
		}, []string{"", `json:"kept"`})

		got := flattenFields(st, []string{tagKeyJSON})

		if len(got) != 1 || got["kept"] != typNameString {
			t.Errorf("flattenFields = %v, want the tagged field alone", got)
		}
	})
}

// TestFlattenFields_NeitherKeying_EmitsTheSentinelOrTheUnnamedTag is what
// holds the property the tag-set builder relies on instead of re-checking it.
// A field tagged "-" is serialized under no name and an empty tag names
// nothing, so neither may become a key: a consumer comparing two of these maps
// would otherwise count the sentinel as a field both sides share.
func TestFlattenFields_NeitherKeying_EmitsTheSentinelOrTheUnnamedTag(t *testing.T) {
	tagged := types.NewStruct([]*types.Var{
		types.NewField(token.NoPos, nil, "Hidden", tString, false),
		types.NewField(token.NoPos, nil, "Unnamed", tString, false),
		types.NewField(token.NoPos, nil, "Kept", tString, false),
	}, []string{`json:"-"`, `json:""`, `json:"kept"`})

	got := flattenFields(tagged, []string{tagKeyJSON})

	if len(got) != 1 || got["kept"] != typNameString {
		t.Errorf("flattenFields = %v, want the named field alone", got)
	}
}

// TestFlattenNamesInto_UntaggedStructs_AreWalkedUnderTheSameRules verifies the
// name-keyed fallback answers a nil struct, the recursion limit and a repeated
// name the way the tag-keyed walk answers them. It is a second implementation
// of one walk, so each guard it carries is one that can drift away from the
// walk beside it rather than one inherited from it.
func TestFlattenNamesInto_UntaggedStructs_AreWalkedUnderTheSameRules(t *testing.T) {
	t.Run("a nil struct contributes nothing", func(t *testing.T) {
		var met []fieldCandidate
		flattenNamesInto(nil, &met, 0)
		if len(met) != 0 {
			t.Errorf("flattenNamesInto(nil) met %v, want nothing", met)
		}
	})

	untagged := types.NewStruct([]*types.Var{types.NewField(token.NoPos, nil, "WebURL", tString, false)}, []string{""})
	depths := []struct {
		name    string
		levels  int
		reached bool
	}{
		{name: "the_deepest_level_read", levels: 6, reached: true},
		{name: "one_level_past_the_limit", levels: 7, reached: false},
	}
	for _, tc := range depths {
		t.Run(tc.name, func(t *testing.T) {
			got := flattenFields(embedChain(untagged, tc.levels), []string{tagKeyJSON})
			if tc.reached != (got["web_url"] == typNameString) {
				t.Errorf("flattenFields at %d level(s) = %v, reached = %v", tc.levels, got, tc.reached)
			}
		})
	}

	t.Run("an embedded non-struct is keyed by its own name", func(t *testing.T) {
		st := types.NewStruct([]*types.Var{types.NewField(token.NoPos, nil, "NamespaceID", tInt, true)}, []string{""})

		got := flattenFields(st, []string{tagKeyJSON})

		if len(got) != 1 || got["namespace_id"] != "int" {
			t.Errorf("flattenFields = %v, want the embedded scalar under its own name", got)
		}
	})

	t.Run("the shallower field wins a repeated name", func(t *testing.T) {
		// encoding/json promotes the outer field over the embedded one of the
		// same name, so the type recorded must be the outer field's in either
		// declaration order. Both walks used to keep the first field they met,
		// which held only while the outer field was declared first. A tie at
		// one depth is ambiguous to encoding/json, which writes neither, while
		// go-querystring writes both and the first declared labels the name.
		embed := func(name string, typ types.Type) *types.Var {
			inner := types.NewStruct([]*types.Var{types.NewField(token.NoPos, nil, "ID", typ, false)}, []string{""})
			return types.NewField(token.NoPos, nil, name, inner, true)
		}
		outer := types.NewField(token.NoPos, nil, "ID", tInt, false)
		cases := []struct {
			name   string
			fields []*types.Var
			keys   []string
			want   map[string]string
		}{
			{name: "outer field declared first", fields: []*types.Var{outer, embed("Embedded", tString)}, keys: []string{tagKeyJSON}, want: map[string]string{"id": "int"}},
			{name: "embed declared first", fields: []*types.Var{embed("Embedded", tString), outer}, keys: []string{tagKeyJSON}, want: map[string]string{"id": "int"}},
			{name: "a tie at one depth under json", fields: []*types.Var{embed("First", tString), embed("Second", tInt)}, keys: []string{tagKeyJSON}, want: map[string]string{}},
			{name: "a tie at one depth under a query", fields: []*types.Var{embed("First", tString), embed("Second", tInt)}, keys: []string{tagKeyURL, tagKeyJSON}, want: map[string]string{"id": typNameString}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				st := types.NewStruct(tc.fields, make([]string, len(tc.fields)))
				if got := flattenFields(st, tc.keys); !reflect.DeepEqual(got, tc.want) {
					t.Errorf("flattenFields = %v, want %v", got, tc.want)
				}
			})
		}
	})
}

// TestFlattenFields_ARepeatedName_IsLabeledWithTheFieldTheEncoderWrites holds
// the tag-keyed walk to the field each encoder writes where several fields
// meet under one name, which is the type the diff compares.
//
// The first case is the shape issue 976 found in 69 client-go Options
// structs: ListOptions, whose sort is a plain string, embedded ahead of the
// struct's own sort. Keeping the first field met labeled the key with the
// embedded string, which hid the one comparison typesCompatible does not
// accept, a string input against the named AccessTokenSort a handler sets.
//
// The rest are encoding/json's rules one at a time, each in the declaration
// order that a walk keeping its first field would get wrong, since the other
// order agrees with the rule by accident. Under a query the rules are
// go-querystring's, which writes every field and lets none hide another.
func TestFlattenFields_ARepeatedName_IsLabeledWithTheFieldTheEncoderWrites(t *testing.T) {
	sdkPkg := types.NewPackage("example.com/api/client-go/v3", "v3")
	sortType := types.NewPointer(types.NewNamed(types.NewTypeName(token.NoPos, sdkPkg, "AccessTokenSort", nil), tString, nil))
	listOptions := makeStructWithTags(taggedField{name: "Sort", tag: `url:"sort,omitempty" json:"sort,omitempty"`, goType: tString})
	jsonID := makeStructWithTags(taggedField{name: "Name", tag: `json:"ID"`, goType: tString})
	untaggedID := makeStructWithTags(taggedField{name: "ID", tag: "", goType: tInt})
	jsonIDInt := makeStructWithTags(taggedField{name: "Other", tag: `json:"ID"`, goType: tInt})
	field := func(name string, typ types.Type, embedded bool) *types.Var {
		return types.NewField(token.NoPos, nil, name, typ, embedded)
	}
	query := []string{tagKeyURL, tagKeyJSON}
	cases := []struct {
		name   string
		fields []*types.Var
		tags   []string
		keys   []string
		want   map[string]string
	}{
		{
			name:   "an embed declared ahead of the struct's own field loses to it",
			fields: []*types.Var{field("ListOptions", listOptions, true), field("Sort", sortType, false)},
			tags:   []string{"", `url:"sort,omitempty" json:"sort,omitempty"`},
			keys:   query,
			want:   map[string]string{"sort": "*v3.AccessTokenSort"},
		},
		{
			name:   "the same shape read by json tags",
			fields: []*types.Var{field("ListOptions", listOptions, true), field("Sort", sortType, false)},
			tags:   []string{"", `url:"sort,omitempty" json:"sort,omitempty"`},
			keys:   []string{tagKeyJSON},
			want:   map[string]string{"sort": "*v3.AccessTokenSort"},
		},
		{
			name:   "a tagged field beats an untagged one at one depth, declared after it",
			fields: []*types.Var{field("Untagged", untaggedID, true), field("Tagged", jsonID, true)},
			tags:   []string{"", ""},
			keys:   []string{tagKeyJSON},
			want:   map[string]string{"ID": typNameString},
		},
		{
			name:   "a tagged field beats an untagged one at one depth, declared before it",
			fields: []*types.Var{field("Tagged", jsonID, true), field("Untagged", untaggedID, true)},
			tags:   []string{"", ""},
			keys:   []string{tagKeyJSON},
			want:   map[string]string{"ID": typNameString},
		},
		{
			name:   "two tagged fields at one depth write neither",
			fields: []*types.Var{field("First", jsonID, true), field("Second", jsonIDInt, true)},
			tags:   []string{"", ""},
			keys:   []string{tagKeyJSON},
			want:   map[string]string{},
		},
		{
			name:   "a shallower untagged field hides a deeper tagged one",
			fields: []*types.Var{field("Tagged", jsonID, true), field("ID", tInt, false), field("Kept", tString, false)},
			tags:   []string{"", "", `json:"kept"`},
			keys:   []string{tagKeyJSON},
			want:   map[string]string{"kept": typNameString},
		},
		{
			name:   "an untagged field hides nothing from a query",
			fields: []*types.Var{field("Tagged", jsonID, true), field("ID", tInt, false)},
			tags:   []string{"", ""},
			keys:   query,
			want:   map[string]string{"ID": typNameString},
		},
		{
			name: "an unexported tagged field is written by no encoder",
			fields: []*types.Var{
				types.NewField(token.NoPos, sdkPkg, "hidden", tInt, false),
				field("Kept", tString, false),
			},
			tags: []string{`json:"hidden"`, `json:"kept"`},
			keys: []string{tagKeyJSON},
			want: map[string]string{"kept": typNameString},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := flattenFields(types.NewStruct(tc.fields, tc.tags), tc.keys); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("flattenFields = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestFlattenNamesInto_AnUnexportedEmbed_IsDescendedInto verifies the
// name-keyed walk reads the exported fields of an embedded struct whose own
// field is unexported, which encoding/json promotes, and nothing else of it.
// It used to skip every unexported field before asking whether it was an
// embed, so such a struct's promoted fields went missing from the comparison.
func TestFlattenNamesInto_AnUnexportedEmbed_IsDescendedInto(t *testing.T) {
	local := types.NewPackage("example.com/api/client-go/v3", "v3")
	inner := types.NewStruct([]*types.Var{
		types.NewField(token.NoPos, local, "WebURL", tString, false),
		types.NewField(token.NoPos, local, "cursor", tString, false),
	}, []string{"", ""})
	st := types.NewStruct([]*types.Var{
		types.NewField(token.NoPos, local, "base", inner, true),
		types.NewField(token.NoPos, local, "Weight", tInt, false),
	}, []string{"", ""})

	got := flattenFields(st, []string{tagKeyJSON})

	if want := map[string]string{"web_url": typNameString, "weight": "int"}; !reflect.DeepEqual(got, want) {
		t.Errorf("flattenFields = %v, want %v", got, want)
	}
}

// TestEncoderFor_TagPreferences_NameTheEncoder verifies which encoder a tag
// preference stands for: url first is an Options struct read the way its query
// is built, and every other preference, the empty one included, is json.
func TestEncoderFor_TagPreferences_NameTheEncoder(t *testing.T) {
	cases := []struct {
		name string
		keys []string
		want encoder
	}{
		{name: "url first", keys: []string{tagKeyURL, tagKeyJSON}, want: encodingQuery},
		{name: "url alone", keys: []string{tagKeyURL}, want: encodingQuery},
		{name: "json alone", keys: []string{tagKeyJSON}, want: encodingJSON},
		{name: "json first", keys: []string{tagKeyJSON, tagKeyURL}, want: encodingJSON},
		{name: "no preference", keys: nil, want: encodingJSON},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := encoderFor(tc.keys); got != tc.want {
				t.Errorf("encoderFor(%v) = %v, want %v", tc.keys, got, tc.want)
			}
		})
	}
}

// TestFlattenFields_AStructThatTagsNothing_IsKeyedByFieldName verifies the
// fallback client-go's Achievement types are the reason for, and the one thing
// it must not pick up on the way. A struct with no tag of the kind we index by
// is compared by the names encoding/json would serialize it under, and an
// unexported field is serialized under none of them, so surfacing one would
// report a gap against a field no client can ever see.
func TestFlattenFields_AStructThatTagsNothing_IsKeyedByFieldName(t *testing.T) {
	untagged := types.NewStruct([]*types.Var{
		types.NewField(token.NoPos, nil, "Name", tString, false),
		types.NewField(token.NoPos, types.NewPackage("gitlab.com/x", "gitlab"), "secret", tString, false),
	}, []string{"", ""})

	got := flattenFields(untagged, []string{tagKeyJSON})

	if len(got) != 1 || got["name"] != typNameString {
		t.Errorf("flattenFields = %v, want the exported field alone", got)
	}
}

// TestFlattenFields_UntaggedStruct_SkipsUnexportedFields verifies the
// name-keyed fallback used for a struct that tags nothing reports only the
// fields a caller can see. An unexported field is not serialized and has no
// counterpart to pair with, so counting it would invent a gap in every
// comparison against such a struct.
func TestFlattenFields_UntaggedStruct_SkipsUnexportedFields(t *testing.T) {
	untagged := types.NewStruct([]*types.Var{
		types.NewField(token.NoPos, nil, "Weight", tInt, false),
		types.NewField(token.NoPos, nil, "cursor", tString, false),
	}, []string{"", ""})

	got := flattenFields(untagged, []string{tagKeyJSON})
	if len(got) != 1 || got["weight"] == "" {
		t.Errorf("flattenFields = %v, want only the exported Weight field", got)
	}
}

// TestDiffPair_URLTagNotation_MatchesTheSnakeCaseMCPName verifies the input
// diff's fallback tag match: an SDK url tag written in array or negation
// notation (iids[], not[author_id]) is matched to the snake_case MCP json name
// rather than reported missing, while a tag with no counterpart still is.
func TestDiffPair_URLTagNotation_MatchesTheSnakeCaseMCPName(t *testing.T) {
	mcp := makeStruct(
		structField{name: "IIDs", jsonTag: "iids", goType: types.NewSlice(tInt)},
		structField{name: "NotAuthorID", jsonTag: "not_author_id", goType: tInt},
	)
	sdk := makeStructWithTags(
		taggedField{name: "IIDs", tag: `url:"iids[]"`, goType: types.NewSlice(tInt)},
		taggedField{name: "NotAuthorID", tag: `url:"not[author_id]"`, goType: tInt},
		taggedField{name: "Scope", tag: `url:"scope"`, goType: tString},
	)

	g := newDiffRun().diffPair("issues", "input", structPair{
		mcpName: "ListInput", mcpType: mcp,
		sdkName: "v2.ListIssuesOptions", sdkType: sdk, sdkURLTags: true,
	})
	if len(g.MissingFields) != 1 || g.MissingFields[0].Tag != "scope" {
		t.Errorf("missing fields = %+v, want only the unmatched scope tag", g.MissingFields)
	}
	if len(g.TypeMismatches) != 0 {
		t.Errorf("type mismatches = %+v, want none (the notation match keeps the types)", g.TypeMismatches)
	}
}

// TestSummarize_Reports_CountPackagesWithGaps verifies the report summary
// counts a package as gapped when any of the three gap classes is non-zero,
// sums the per-class totals, and tallies the advisory type mismatches.
// Two clean packages sit in the fixture rather than one, because with a single
// clean package the gapped count and the count a negated class test produces
// coincide: three of four packages carry a gap, and inverting any one class
// swaps exactly which three, leaving the total at three. A second clean package
// is what makes the mutant's total four and the assertion able to see it.
//
// The eight totals are also eight different numbers. Two accumulations that
// happen to agree can be written into each other's field and the summary still
// reads right, which is how a package count stood in for a field count here:
// with three gapped packages and three missing input fields, and two missing
// output fields beside two type mismatches, either pair could be crossed.
func TestSummarize_Reports_CountPackagesWithGaps(t *testing.T) {
	s := summarize([]packageReport{
		{Package: "clean", InputPairs: 4, OutputPairs: 2},
		{Package: "also_clean", InputPairs: 6, OutputPairs: 3},
		{Package: "missing_input", InputPairs: 1, MissingInputCount: 4},
		{Package: "missing_output", OutputPairs: 1, MissingOutputCount: 6, Gaps: []gap{
			{Kind: "output", MissingFields: []missingField{{Tag: "color", Unjudged: true}, {Tag: "size", Entity: "API::Entities::Widget"}}},
		}},
		{Package: "extra_output", OutputPairs: 1, ExtraOutputCount: 1, Gaps: []gap{
			{Kind: "output", TypeMismatches: []typeMismatch{{Tag: "id"}, {Tag: "iid"}}},
		}},
	})
	want := reportSummary{
		Packages: 5, PackagesWithGaps: 3, InputPairs: 11, OutputPairs: 7,
		MissingInputFields: 4, MissingOutputFields: 6, MissingOutputUnjudged: 1, ExtraOutputFields: 1, TypeMismatches: 2,
	}
	if s != want {
		t.Errorf("summarize = %+v, want %+v", s, want)
	}
}

// TestRun_Roots_EmitsJSONOrLoadError verifies the command-facing entry point:
// a root the loader cannot enter fails the run, and the repository root yields
// the report as indented JSON naming the SDK path, with gaps-only keeping only
// the packages that carry a finding.
func TestRun_Roots_EmitsJSONOrLoadError(t *testing.T) {
	if _, err := Run(filepath.Join(t.TempDir(), "absent"), true, nil); err == nil || !strings.Contains(err.Error(), "load packages") {
		t.Fatalf("Run on a missing root = %v, want a load error", err)
	}

	root, err := cmdutil.RepositoryRoot(".")
	if err != nil {
		t.Fatalf("repository root: %v", err)
	}
	content, err := Run(root, true, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.HasSuffix(string(content), "}\n") {
		t.Error("report lacks the trailing newline")
	}
	var rep report
	if unmarshalErr := json.Unmarshal(content, &rep); unmarshalErr != nil {
		t.Fatalf("report is not JSON: %v", unmarshalErr)
	}
	if rep.SchemaVersion != shared.SchemaVersion || rep.ClientGoPath != shared.ClientGoPkgPath {
		t.Errorf("report header = %d/%q, want %d/%q", rep.SchemaVersion, rep.ClientGoPath, shared.SchemaVersion, shared.ClientGoPkgPath)
	}
	for _, pr := range rep.Packages {
		if pr.MissingInputCount == 0 && pr.MissingOutputCount == 0 && pr.ExtraOutputCount == 0 {
			t.Errorf("gaps-only report kept %s, which has no gap", pr.Package)
		}
	}
}

// sdkNamedStruct and mcpNamedStruct give the two sides of a pairing type names
// that print under different qualifiers, so a value that ends up on the wrong
// side of a record is visible rather than a string equal to the one it
// replaced.
func sdkNamedStruct(t *testing.T, name string) *types.Named {
	t.Helper()
	return namedStruct(types.NewPackage("example.com/api/client-go/v2", "sdk"), name, makeStruct())
}

func mcpNamedStruct(t *testing.T, name string) *types.Named {
	t.Helper()
	return namedStruct(types.NewPackage("example.com/x/internal/tools/environments", "environments"), name, makeStruct())
}

// TestAppendGapIfAny_OnlyAPairCarryingAFinding_IsRecorded verifies the one
// filter between a diffed pair and the report: a pair whose three finding
// lists are all empty is 1:1 and is left out, and a pair carrying any one of
// them is kept whole.
//
// The fixture holds two clean pairs rather than one, because with a single
// clean pair a rule that dropped a gapped pair and kept the clean one produces
// the same count, which is how the report-wide guards stayed green over it.
func TestAppendGapIfAny_OnlyAPairCarryingAFinding_IsRecorded(t *testing.T) {
	clean := gap{Kind: "output", MCPType: "CleanOutput", SDKType: "v2.Clean"}
	alsoClean := gap{Kind: "input", MCPType: "CleanInput", SDKType: "v2.CleanOptions"}
	missing := gap{Kind: "output", MCPType: "MissingOutput", SDKType: "v2.Missing", MissingFields: []missingField{{Tag: "author", SDKType: "*v2.User"}}}
	mismatched := gap{Kind: "output", MCPType: "MismatchOutput", SDKType: "v2.Mismatch", TypeMismatches: []typeMismatch{{Tag: "weight", MCPType: typNameString, SDKType: "int"}}}
	extra := gap{Kind: "output", MCPType: "ExtraOutput", SDKType: "v2.Extra", ExtraFields: []extraField{{Tag: "invented", MCPType: "bool"}}}

	var pr packageReport
	for _, g := range []gap{clean, missing, alsoClean, mismatched, extra} {
		appendGapIfAny(&pr, g)
	}

	if !reflect.DeepEqual(pr.Gaps, []gap{missing, mismatched, extra}) {
		t.Errorf("recorded gaps = %+v, want the three carrying a finding, in order", pr.Gaps)
	}
}

// TestSortedPairs_Ordering_IsByMCPNameThenSDKName verifies the order the
// report's pairs and its output groups are both built from, which is what the
// committed backlog's determinism rests on. It is stated as the whole expected
// sequence rather than as a first and a last element, since a reversed
// comparison and a correct one agree on those wherever the set is symmetric.
func TestSortedPairs_Ordering_IsByMCPNameThenSDKName(t *testing.T) {
	st := makeStruct(structField{"ID", "id", tInt})
	pair := func(mcp, sdk string) structPair {
		return structPair{mcpName: mcp, mcpType: st, sdkName: sdk, sdkType: st}
	}
	pairs := map[[2]string]structPair{
		{"Output", "Zebra"}:    pair("Output", "v2.Zebra"),
		{"Output", "Alpha"}:    pair("Output", "v2.Alpha"),
		{"Detail", "Middle"}:   pair("Detail", "v2.Middle"),
		{"Listed", "Anything"}: pair("Listed", "v2.Anything"),
	}

	var got []string
	for _, p := range sortedPairs(pairs) {
		got = append(got, p.mcpName+"/"+p.sdkName)
	}

	want := []string{"Detail/v2.Middle", "Listed/v2.Anything", "Output/v2.Alpha", "Output/v2.Zebra"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sortedPairs = %v, want %v", got, want)
	}
}

// TestStructPairExported_EachSide_KeepsItsOwnFields verifies the exported form
// of a pair hands every value to the side it came from. Nothing downstream can
// tell a crossed pair from a correct one: both halves are a name and a struct,
// so a swap reads as a real pairing of two types that were never paired, and
// the enum rule keyed on the exported form would look up the wrong type.
func TestStructPairExported_EachSide_KeepsItsOwnFields(t *testing.T) {
	mcpNamed := mcpNamedStruct(t, "Output")
	mcpStruct := makeStruct(structField{"ID", "id", tInt})
	sdkStruct := makeStruct(structField{"Name", "name", tString})

	got := structPair{
		mcpName: "Output", mcpType: mcpStruct, mcpNamed: mcpNamed,
		sdkName: "v2.Environment", sdkType: sdkStruct, sdkURLTags: true,
	}.exported("input")

	want := Pair{
		Kind: "input", MCPName: "Output", MCPType: mcpStruct, MCPNamed: mcpNamed,
		SDKName: "v2.Environment", SDKType: sdkStruct, SDKURLTags: true,
	}
	if got != want {
		t.Errorf("exported = %+v, want %+v", got, want)
	}
}

// TestDiffOutputGroup_DocGroundedCarveOuts_SuppressOnlyTheirOwnScope verifies
// the two suppressions the output diff applies together, and the whole record
// each finding carries.
//
// They are two rules and not one: a curated reference subset silences every
// missing field of a nested type the endpoint documents as an identity subset,
// while a doc-omitted field silences exactly one field of a primary type. Read
// as alternatives rather than as conditions that must both hold, either one
// would report the other's suppressed fields, and the predicates' own tests
// cannot see it because they never run the diff.
//
// Both carve-outs are the fixture's own declarations, since the table entries
// this test used to read (environments.Output.project and
// environments.DeployableOutput) answer no finding of today's tree.
func TestDiffOutputGroup_DocGroundedCarveOuts_SuppressOnlyTheirOwnScope(t *testing.T) {
	declare(t, docOmittedFields, "fixturepkg.Output.project", "doc-omitted fixture")
	declare(t, curatedRefSubsets, "fixturepkg.CuratedOutput", "curated subset fixture")

	t.Run("a doc-omitted field is silenced and its siblings are not", func(t *testing.T) {
		mcp := makeStruct(
			structField{"ID", "id", tInt},
			structField{"Weight", "weight", mcpNamedStruct(t, "Weight")},
			structField{"Invented", "invented_scalar", mcpNamedStruct(t, "Invented")},
		)
		sdk := makeStruct(
			structField{"ID", "id", tInt},
			structField{"Project", "project", sdkNamedStruct(t, "Project")},
			structField{"Name", "name", tString},
			structField{"Weight", "weight", sdkNamedStruct(t, "Weight")},
		)

		g := newDiffRun().diffOutputGroup("fixturepkg", outputGroup{
			mcpName: "Output", mcpType: mcp,
			pairs: []structPair{{mcpName: "Output", mcpType: mcp, sdkName: "v2.Environment", sdkType: sdk}},
		})

		want := gap{
			Kind: "output", MCPType: "Output", SDKType: "v2.Environment",
			MissingFields:  []missingField{{Tag: "name", SDKType: typNameString}},
			TypeMismatches: []typeMismatch{{Tag: "weight", MCPType: "environments.Weight", SDKType: "v2.Weight"}},
			ExtraFields:    []extraField{{Tag: "invented_scalar", MCPType: "environments.Invented"}},
		}
		if !reflect.DeepEqual(g, want) {
			t.Errorf("diffOutputGroup = %+v, want %+v", g, want)
		}
	})

	t.Run("a curated reference subset silences the whole type", func(t *testing.T) {
		mcp := makeStruct(structField{"ID", "id", tInt})
		sdk := makeStruct(
			structField{"ID", "id", tInt},
			structField{"Ref", "ref", tString},
			structField{"Project", "project", sdkNamedStruct(t, "Project")},
		)

		g := newDiffRun().diffOutputGroup("fixturepkg", outputGroup{
			mcpName: "CuratedOutput", mcpType: mcp,
			pairs: []structPair{{mcpName: "CuratedOutput", mcpType: mcp, sdkName: "v2.Deployable", sdkType: sdk}},
		})

		want := gap{Kind: "output", MCPType: "CuratedOutput", SDKType: "v2.Deployable"}
		if !reflect.DeepEqual(g, want) {
			t.Errorf("diffOutputGroup = %+v, want no finding on a curated subset", g)
		}
	})

	t.Run("neither carve-out reaches another package", func(t *testing.T) {
		mcp := makeStruct(structField{"ID", "id", tInt})
		sdk := makeStruct(
			structField{"ID", "id", tInt},
			structField{"Project", "project", sdkNamedStruct(t, "Project")},
		)
		want := []missingField{{Tag: "project", SDKType: "v2.Project"}}

		for _, mcpName := range []string{"Output", "CuratedOutput"} {
			t.Run(mcpName, func(t *testing.T) {
				g := newDiffRun().diffOutputGroup("otherpkg", outputGroup{
					mcpName: mcpName, mcpType: mcp,
					pairs: []structPair{{mcpName: mcpName, mcpType: mcp, sdkName: "v2.Deployment", sdkType: sdk}},
				})

				if !reflect.DeepEqual(g.MissingFields, want) {
					t.Errorf("missing fields = %+v, want the project field reported outside fixturepkg", g.MissingFields)
				}
			})
		}
	})
}

// TestDiffPair_Kind_DecidesWhetherTheInputAllowlistApplies verifies the two
// arguments of the input diff that the production callers never vary, and the
// whole record the diff returns.
//
// The adjudicated-omission allowlist is input-scoped: an entry says an SDK
// request field is exposed under another key, which is a claim about a request
// and says nothing about a response. And the tag preference decides which side
// of client-go's dual tagging is read, so a result-struct pairing compared by
// url tags would match none and report every field of it missing.
func TestDiffPair_Kind_DecidesWhetherTheInputAllowlistApplies(t *testing.T) {
	// branches.CreateInput.branch is an adjudicated omission: the SDK's
	// `branch` param is exposed as `branch_name`.
	mcp := makeStruct(structField{"BranchName", "branch_name", tString})
	sdk := makeStructWithTags(
		taggedField{name: "Branch", tag: `url:"branch" json:"branch"`, goType: tString},
		taggedField{name: "Ref", tag: `url:"ref" json:"ref"`, goType: tString},
	)

	t.Run("an input pair honors the allowlist", func(t *testing.T) {
		g := newDiffRun().diffPair("branches", "input", structPair{
			mcpName: "CreateInput", mcpType: mcp,
			sdkName: "v2.CreateBranchOptions", sdkType: sdk, sdkURLTags: true,
		})

		want := gap{
			Kind: "input", MCPType: "CreateInput", SDKType: "v2.CreateBranchOptions",
			MissingFields: []missingField{{Tag: "ref", SDKType: typNameString}},
		}
		if !reflect.DeepEqual(g, want) {
			t.Errorf("diffPair = %+v, want %+v", g, want)
		}
	})

	t.Run("any other kind reports the same field", func(t *testing.T) {
		g := newDiffRun().diffPair("branches", "output", structPair{
			mcpName: "CreateInput", mcpType: mcp,
			sdkName: "v2.CreateBranchOptions", sdkType: sdk, sdkURLTags: true,
		})

		want := []missingField{{Tag: "branch", SDKType: typNameString}, {Tag: "ref", SDKType: typNameString}}
		if !reflect.DeepEqual(g.MissingFields, want) {
			t.Errorf("missing fields = %+v, want the allowlist not applied outside an input pair", g.MissingFields)
		}
	})

	t.Run("a pairing that prefers json tags reads the json side", func(t *testing.T) {
		jsonOnly := makeStructWithTags(
			taggedField{name: "Ref", tag: `json:"ref"`, goType: tString},
			taggedField{name: "Branch", tag: `url:"branch"`, goType: tString},
		)

		g := newDiffRun().diffPair("branches", "input", structPair{
			mcpName: "CreateInput", mcpType: mcp,
			sdkName: "v2.Branch", sdkType: jsonOnly, sdkURLTags: false,
		})

		want := []missingField{{Tag: "ref", SDKType: typNameString}}
		if !reflect.DeepEqual(g.MissingFields, want) {
			t.Errorf("missing fields = %+v, want the json-tagged field alone", g.MissingFields)
		}
	})
}

// TestDiffPair_TheKeysetFieldsOfListOptions_AreLeftToRPAGE verifies that
// R-INPUT asks nothing about gl.ListOptions' pagination and page_token (issue
// 1165). Whether an action offers them is decided by the route it sends,
// which the keyset half of R-PAGE reads from the live record at the action's
// grain, in both directions: page_token offered where no route pages by
// keyset, and not offered where one does. An input pair that leaves both out
// raises no R-INPUT finding for them, every other field it leaves out is
// still reported, and a per-field declaration of either is answered by
// nothing and reported stale.
func TestDiffPair_TheKeysetFieldsOfListOptions_AreLeftToRPAGE(t *testing.T) {
	offsetInput := makeStruct(structField{"Page", "page", tInt}, structField{"PerPage", "per_page", tInt})
	listOptions := makeStructWithTags(
		taggedField{name: "Pagination", tag: `url:"pagination,omitempty" json:"pagination,omitempty"`, goType: tString},
		taggedField{name: "PerPage", tag: `url:"per_page,omitempty" json:"per_page,omitempty"`, goType: tInt},
		taggedField{name: "Page", tag: `url:"page,omitempty" json:"page,omitempty"`, goType: tInt},
		taggedField{name: "PageToken", tag: `url:"page_token,omitempty" json:"page_token,omitempty"`, goType: tString},
		taggedField{name: "OrderBy", tag: `url:"order_by,omitempty" json:"order_by,omitempty"`, goType: tString},
		taggedField{name: "Sort", tag: `url:"sort,omitempty" json:"sort,omitempty"`, goType: tString},
	)
	pair := structPair{
		mcpName: "ListInput", mcpType: offsetInput,
		sdkName: "v2.ListThingsOptions", sdkType: listOptions, sdkURLTags: true,
	}

	t.Run("an input pair reports the ordering and not the keyset fields", func(t *testing.T) {
		g := newDiffRun().diffPair("fixturepkg", "input", pair)

		want := []missingField{{Tag: "order_by", SDKType: typNameString}, {Tag: "sort", SDKType: typNameString}}
		if !reflect.DeepEqual(g.MissingFields, want) {
			t.Errorf("missing fields = %+v, want %+v", g.MissingFields, want)
		}
	})

	t.Run("a per-field declaration of either is stale", func(t *testing.T) {
		declare(t, acceptedMissingInputs, "fixturepkg.ListInput.pagination", "keyset fixture")
		declare(t, acceptedMissingInputs, "fixturepkg.ListInput.page_token", "keyset fixture")
		declare(t, acceptedMissingInputs, "fixturepkg.ListInput.order_by", "ordering fixture")
		run := newDiffRun()
		run.diffPair("fixturepkg", "input", pair)

		stale := map[string]bool{}
		for _, entry := range run.staleDeclarations([]*declarationTable{acceptedMissingInputs}) {
			stale[entry.Key] = true
		}
		for key, wantStale := range map[string]bool{
			"fixturepkg.ListInput.pagination": true,
			"fixturepkg.ListInput.page_token": true,
			"fixturepkg.ListInput.order_by":   false,
		} {
			t.Run(key, func(t *testing.T) {
				if stale[key] != wantStale {
					t.Errorf("%s reported stale = %t, want %t", key, stale[key], wantStale)
				}
			})
		}
	})

	t.Run("an output pair is not an R-INPUT question", func(t *testing.T) {
		g := newDiffRun().diffPair("fixturepkg", "output", pair)

		tags := make([]string, 0, len(g.MissingFields))
		for _, field := range g.MissingFields {
			tags = append(tags, field.Tag)
		}
		if want := []string{"order_by", "page_token", "pagination", "sort"}; !reflect.DeepEqual(tags, want) {
			t.Errorf("missing fields = %v, want %v", tags, want)
		}
	})
}

// TestDiffPair_TheOrderingFieldsOfListOptions_AreLeftToTheRouteScopes
// verifies that R-INPUT asks nothing about the order_by and sort an SDK
// struct reaches only through an embedded gl.ListOptions (issue 1670).
// client-go embeds ListOptions in every list option struct, whether or not
// the route declares either field, so whether an action offers them is
// decided by the routes it sends: the required scope reports one offered that
// no route declares, and R-PARAM one a route declares that is not offered.
// A struct of client-go's that declares the field itself keeps it an R-INPUT
// question, as does an embed of a ListOptions that is not client-go's, and a
// per-field declaration the rule answers is reported stale.
func TestDiffPair_TheOrderingFieldsOfListOptions_AreLeftToTheRouteScopes(t *testing.T) {
	clientGo := types.NewPackage(shared.ClientGoPkgPath+"/v3", "v3")
	other := types.NewPackage("example.com/other", "other")
	listFields := makeStructWithTags(
		taggedField{name: "Page", tag: `url:"page,omitempty" json:"page,omitempty"`, goType: tInt},
		taggedField{name: "OrderBy", tag: `url:"order_by,omitempty" json:"order_by,omitempty"`, goType: tString},
		taggedField{name: "Sort", tag: `url:"sort,omitempty" json:"sort,omitempty"`, goType: tString},
	)
	clientGoListOptions := namedStruct(clientGo, "ListOptions", listFields)
	otherListOptions := namedStruct(other, "ListOptions", listFields)
	embedding := func(embed *types.Named, own ...taggedField) *types.Struct {
		vars := []*types.Var{types.NewField(token.NoPos, nil, "ListOptions", embed, true)}
		tags := []string{`url:"" json:"-"`}
		for _, f := range own {
			vars = append(vars, types.NewField(token.NoPos, nil, f.name, f.goType, false))
			tags = append(tags, f.tag)
		}
		return types.NewStruct(vars, tags)
	}
	// besideAnother embeds a second struct after ListOptions, which has no
	// ordering field of its own.
	besideAnother := types.NewStruct([]*types.Var{
		types.NewField(token.NoPos, nil, "ListOptions", clientGoListOptions, true),
		types.NewField(token.NoPos, nil, "Window", namedStruct(clientGo, "Window", makeStruct()), true),
	}, []string{`url:"" json:"-"`, `url:"" json:"-"`})
	ownOrderBy := taggedField{name: "OrderBy", tag: `url:"order_by,omitempty" json:"order_by,omitempty"`, goType: types.NewPointer(tString)}
	input := makeStruct(structField{"Page", "page", tInt})
	cases := []struct {
		name     string
		sdkType  *types.Struct
		sdkNamed *types.Named
		want     []string
	}{
		{name: "an embedded client-go ListOptions leaves both out", sdkType: embedding(clientGoListOptions), want: nil},
		{name: "another struct embedded after it takes nothing back", sdkType: besideAnother, want: nil},
		{name: "the struct's own order_by stays an R-INPUT question", sdkType: embedding(clientGoListOptions, ownOrderBy), want: []string{"order_by"}},
		{name: "a ListOptions of another package is not client-go's", sdkType: embedding(otherListOptions), want: []string{"order_by", "sort"}},
		{name: "a pair with ListOptions itself leaves both out", sdkType: listFields, sdkNamed: clientGoListOptions, want: nil},
		{name: "a flat struct with the fields keeps them", sdkType: listFields, want: []string{"order_by", "sort"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := newDiffRun().diffPair("fixturepkg", "input", structPair{
				mcpName: "ListInput", mcpType: input,
				sdkName: "v3.ListThingsOptions", sdkType: tc.sdkType, sdkNamed: tc.sdkNamed, sdkURLTags: true,
			})
			var tags []string
			for _, field := range g.MissingFields {
				tags = append(tags, field.Tag)
			}
			if !reflect.DeepEqual(tags, tc.want) {
				t.Errorf("missing fields = %v, want %v", tags, tc.want)
			}
		})
	}

	t.Run("a per-field declaration the rule answers is stale", func(t *testing.T) {
		declare(t, acceptedMissingInputs, "fixturepkg.ListInput.order_by", "ordering fixture")
		run := newDiffRun()
		run.diffPair("fixturepkg", "input", structPair{
			mcpName: "ListInput", mcpType: input,
			sdkName: "v3.ListThingsOptions", sdkType: embedding(clientGoListOptions), sdkURLTags: true,
		})
		stale := false
		for _, entry := range run.staleDeclarations([]*declarationTable{acceptedMissingInputs}) {
			stale = stale || entry.Key == "fixturepkg.ListInput.order_by"
		}
		if !stale {
			t.Error("fixturepkg.ListInput.order_by not reported stale, want stale")
		}
	})

	t.Run("an output pair is not an R-INPUT question", func(t *testing.T) {
		g := newDiffRun().diffPair("fixturepkg", "output", structPair{
			mcpName: "Output", mcpType: input,
			sdkName: "v3.ListThingsOptions", sdkType: embedding(clientGoListOptions), sdkURLTags: true,
		})
		var tags []string
		for _, field := range g.MissingFields {
			tags = append(tags, field.Tag)
		}
		if want := []string{"order_by", "sort"}; !reflect.DeepEqual(tags, want) {
			t.Errorf("missing fields = %v, want %v", tags, want)
		}
	})
}

// TestDisjointPhantomInput_TheOverlapEvidence_ComesFromTheSameInputStruct
// verifies what the phantom rule accepts as evidence. A disjoint pairing is
// dropped only because the SAME MCP input struct has another pairing that does
// overlap; an overlap belonging to a different input struct is another
// struct's business, and reading it as evidence would silence every genuine
// single-pairing gap in any package that also holds one healthy pair.
func TestDisjointPhantomInput_TheOverlapEvidence_ComesFromTheSameInputStruct(t *testing.T) {
	getInput := makeStruct(structField{"GroupID", "group_id", tString})
	getGroupOpts := makeStruct(structField{"WithProjects", "with_projects", tString})
	solePair := structPair{mcpName: "GetInput", mcpType: getInput, sdkName: "v2.GetGroupOptions", sdkType: getGroupOpts, sdkURLTags: true}

	// A different input struct, paired against options it fully overlaps.
	listInput := makeStruct(structField{"Search", "search", tString})
	listOpts := makeStruct(structField{"Search", "search", tString})
	neighbor := structPair{mcpName: "ListInput", mcpType: listInput, sdkName: "v2.ListGroupsOptions", sdkType: listOpts, sdkURLTags: true}

	all := map[[2]string]structPair{
		{"GetInput", "GetGroupOptions"}:    solePair,
		{"ListInput", "ListGroupsOptions"}: neighbor,
	}
	if disjointPhantomInput(solePair, all) {
		t.Error("a sole disjoint pairing was dropped on another input struct's overlap; a genuine candidate gap is lost")
	}

	// Two disjoint pairings of one input struct are still both genuine: the
	// rule needs an overlapping sibling, not merely a second pairing.
	otherOpts := makeStruct(structField{"Sort", "sort", tString})
	secondDisjoint := structPair{mcpName: "GetInput", mcpType: getInput, sdkName: "v2.ListGroupsOptions", sdkType: otherOpts, sdkURLTags: true}
	bothDisjoint := map[[2]string]structPair{
		{"GetInput", "GetGroupOptions"}:   solePair,
		{"GetInput", "ListGroupsOptions"}: secondDisjoint,
	}
	if disjointPhantomInput(solePair, bothDisjoint) {
		t.Error("a disjoint pairing was dropped on a sibling that does not overlap either")
	}

	// The overlap is measured on the same side of client-go's dual tagging the
	// diff reads. A request options struct tags with url alone, so a pairing
	// that says its SDK side is read by json tags finds no field there; an
	// overlap rule reaching for the url tag regardless would keep a pairing
	// the diff compares against nothing.
	urlOnly := makeStructWithTags(taggedField{name: "Query", tag: `url:"search"`, goType: tString})
	urlPair := structPair{mcpName: "ListInput", mcpType: listInput, sdkName: "v2.ListOptions", sdkType: urlOnly, sdkURLTags: true}
	jsonPair := structPair{mcpName: "ListInput", mcpType: listInput, sdkName: "v2.OtherOptions", sdkType: urlOnly}
	byTagPreference := map[[2]string]structPair{
		{"ListInput", "ListOptions"}:  urlPair,
		{"ListInput", "OtherOptions"}: jsonPair,
	}
	if disjointPhantomInput(urlPair, byTagPreference) {
		t.Error("a pairing overlapping on the url tags it is compared by was called a phantom")
	}
	if !disjointPhantomInput(jsonPair, byTagPreference) {
		t.Error("a pairing compared by json tags found its overlap in url tags the diff would never match")
	}

	// Where a field carries both tags under different names, the url one is
	// the name the diff compares, so it is the one the overlap is measured on:
	// a json spelling the pairing is never compared by is no evidence that it
	// describes this input's request.
	dualTagged := makeStructWithTags(taggedField{name: "Query", tag: `url:"search" json:"query"`, goType: tString})
	queryInput := makeStruct(structField{"Query", "query", tString})
	queryOpts := makeStructWithTags(taggedField{name: "Query", tag: `url:"query"`, goType: tString})
	dualPair := structPair{mcpName: "QueryInput", mcpType: queryInput, sdkName: "v2.SearchOptions", sdkType: dualTagged, sdkURLTags: true}
	queryPair := structPair{mcpName: "QueryInput", mcpType: queryInput, sdkName: "v2.QueryOptions", sdkType: queryOpts, sdkURLTags: true}
	byURLName := map[[2]string]structPair{
		{"QueryInput", "SearchOptions"}: dualPair,
		{"QueryInput", "QueryOptions"}:  queryPair,
	}
	if !disjointPhantomInput(dualPair, byURLName) {
		t.Error("a pairing whose only shared name is a json tag the diff never reads was kept as genuine")
	}
}

// TestLocalNamedStruct_OnlyTheHandlersOwnPackage_IsTheMCPSide verifies the
// rule that decides which parameter of a handler is its typed MCP input. The
// package is half of it and is easy to lose: without it every client-go struct
// a handler takes would read as the input struct, and the diff would then
// compare the SDK against itself and report a perfect 1:1 on a handler nothing
// checked.
func TestLocalNamedStruct_OnlyTheHandlersOwnPackage_IsTheMCPSide(t *testing.T) {
	const local = "example.com/x/internal/tools/environments"
	pkg := &packages.Package{PkgPath: local}
	st := makeStruct(structField{"ID", "id", tInt})

	cases := []struct {
		name string
		typ  types.Type
		want bool
	}{
		{name: "declared_here", typ: namedStruct(types.NewPackage(local, "environments"), "Input", st), want: true},
		{name: "declared_elsewhere", typ: namedStruct(types.NewPackage("example.com/api/client-go/v2", "sdk"), "Input", st), want: false},
		{name: "declared_in_no_package", typ: namedStruct(nil, "Input", st), want: false},
		{name: "not_a_struct", typ: tString, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			named, got, ok := localNamedStruct(pkg, tc.typ)
			if ok != tc.want {
				t.Fatalf("localNamedStruct = %v, want %v", ok, tc.want)
			}
			if ok && (named == nil || got != st) {
				t.Errorf("localNamedStruct returned %v/%v, want the declared struct", named, got)
			}
		})
	}
}

// TestClientGoNamedStruct_OnlyTheSDKModule_IsTheSDKSide is the mirror of the
// rule above, on the side that decides what a converter is filling from. A
// struct from anywhere else read as an SDK result would pair an output type
// against one of this repository's own shapes, which mirrors itself and
// reports nothing.
func TestClientGoNamedStruct_OnlyTheSDKModule_IsTheSDKSide(t *testing.T) {
	st := makeStruct(structField{"Name", "name", tString})

	cases := []struct {
		name string
		typ  types.Type
		want bool
	}{
		{name: "sdk_module", typ: namedStruct(types.NewPackage(shared.ClientGoPkgPath+"/v2", "gitlab"), "Branch", st), want: true},
		{name: "sdk_subpackage", typ: namedStruct(types.NewPackage(shared.ClientGoPkgPath+"/v2/testing", "testing"), "Branch", st), want: true},
		{name: "our_own_package", typ: namedStruct(types.NewPackage("example.com/x/internal/tools/branches", "branches"), "Branch", st), want: false},
		{name: "no_package", typ: namedStruct(nil, "Branch", st), want: false},
		{name: "not_a_struct", typ: tString, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			named, got, ok := clientGoNamedStruct(tc.typ)
			if ok != tc.want {
				t.Fatalf("clientGoNamedStruct = %v, want %v", ok, tc.want)
			}
			if ok && (named == nil || got != st) {
				t.Errorf("clientGoNamedStruct returned %v/%v, want the declared struct", named, got)
			}
		})
	}
}

// TestLocalOrAliasNamedStruct_TheAlias_IsFollowedOnlyWhenItIsOneOfOurs
// verifies the checks the alias path makes before following a result type. An
// identifier naming a value rather than a type, and an alias declared in
// another package, are both shapes the resolver must decline: following the
// second would attribute a shared toolutil shape to whichever domain happened
// to name it, and the per-package accept-list keys are what that would move.
func TestLocalOrAliasNamedStruct_TheAlias_IsFollowedOnlyWhenItIsOneOfOurs(t *testing.T) {
	const pkgPath = "example.com/x/internal/tools/p"
	target := namedStruct(types.NewPackage("example.com/x/internal/toolutil", "toolutil"), "SharedOutput", makeStruct(structField{"ID", "id", tInt}))

	t.Run("an identifier that names no type", func(t *testing.T) {
		ident := ast.NewIdent("output")
		variable := types.NewVar(token.NoPos, types.NewPackage(pkgPath, "p"), "output", target)
		pkg := &packages.Package{PkgPath: pkgPath, TypesInfo: &types.Info{Uses: map[*ast.Ident]types.Object{ident: variable}}}

		if _, _, name, ok := localOrAliasNamedStruct(pkg, ident, target); ok || name != "" {
			t.Errorf("localOrAliasNamedStruct = %q/%v, want no pair for a value identifier", name, ok)
		}
	})

	t.Run("an alias declared in another package", func(t *testing.T) {
		ident := ast.NewIdent("Output")
		foreign := types.NewTypeName(token.NoPos, types.NewPackage("example.com/x/internal/tools/other", "other"), "Output", nil)
		alias := types.NewAlias(foreign, target)
		pkg := &packages.Package{PkgPath: pkgPath, TypesInfo: &types.Info{Uses: map[*ast.Ident]types.Object{ident: foreign}}}

		if _, _, name, ok := localOrAliasNamedStruct(pkg, ident, alias); ok || name != "" {
			t.Errorf("localOrAliasNamedStruct = %q/%v, want no pair for another package's alias", name, ok)
		}
	})

	t.Run("a local alias of a shared shape", func(t *testing.T) {
		ident := ast.NewIdent("Output")
		localObj := types.NewTypeName(token.NoPos, types.NewPackage(pkgPath, "p"), "Output", nil)
		alias := types.NewAlias(localObj, target)
		pkg := &packages.Package{PkgPath: pkgPath, TypesInfo: &types.Info{Uses: map[*ast.Ident]types.Object{ident: localObj}}}

		named, st, name, ok := localOrAliasNamedStruct(pkg, ident, types.NewPointer(alias))
		if !ok || name != "Output" || named != target || st == nil {
			t.Errorf("localOrAliasNamedStruct = %v/%q/%v, want the shared target under the local name", named, name, ok)
		}
	})
}

// TestCollectConverter_DeclarationsWithNothingToPair_RecordNoPair verifies the
// shapes the converter scan steps over before it can read a result type: a
// declaration returning nothing, one declaring an empty result list, and one
// whose result this package does not declare. Each records no pair, which is
// the only way a function that is not a converter stays out of the audit.
func TestCollectConverter_DeclarationsWithNothingToPair_RecordNoPair(t *testing.T) {
	pkg := &packages.Package{PkgPath: "example.com/x/internal/tools/p", TypesInfo: &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Uses:  map[*ast.Ident]types.Object{},
	}}

	cases := []struct {
		name string
		fn   *ast.FuncDecl
	}{
		{name: "no result list at all", fn: &ast.FuncDecl{Name: ast.NewIdent("Do"), Type: &ast.FuncType{}}},
		{
			name: "an empty result list",
			fn:   &ast.FuncDecl{Name: ast.NewIdent("Do"), Type: &ast.FuncType{Results: &ast.FieldList{}}},
		},
		{
			name: "a result this package does not declare",
			fn: &ast.FuncDecl{Name: ast.NewIdent("Do"), Type: &ast.FuncType{
				Results: &ast.FieldList{List: []*ast.Field{{Type: ast.NewIdent("Output")}}},
			}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pairs := map[[2]string]structPair{}
			collectConverter(pkg, tc.fn, pairs)
			if len(pairs) != 0 {
				t.Errorf("collectConverter recorded %d pair(s), want none", len(pairs))
			}
		})
	}
}

// TestCollectConverter_TheResultName_DecidesWhetherThePairIsRecorded verifies
// which converter results become audited pairs, and that a recorded pair keeps
// each name on its own side.
//
// An unexported result is a mapping intermediate whose fields carry no json
// tag, so pairing it would report every field of the SDK struct as missing on
// a type no client ever sees. A converter taking no parameter has no SDK side
// to pair against at all.
func TestCollectConverter_TheResultName_DecidesWhetherThePairIsRecorded(t *testing.T) {
	const pkgPath = "example.com/x/internal/tools/p"
	local := types.NewPackage(pkgPath, "p")
	// The two sides carry different fields so that a pair holding one struct
	// twice, or holding each on the other's side, is visible: both are
	// *types.Struct and nothing downstream could tell them apart.
	sdkStruct := makeStruct(structField{"Name", "name", tString})
	mcpStruct := makeStruct(structField{"BranchName", "branch_name", tString})
	sdkNamed := namedStruct(types.NewPackage(shared.ClientGoPkgPath+"/v2", "gitlab"), "Branch", sdkStruct)

	converter := func(resultName string, withParam bool) (*packages.Package, *ast.FuncDecl) {
		resultIdent := ast.NewIdent(resultName)
		paramIdent := ast.NewIdent("src")
		result := namedStruct(local, resultName, mcpStruct)
		pkg := &packages.Package{PkgPath: pkgPath, TypesInfo: &types.Info{
			Types: map[ast.Expr]types.TypeAndValue{
				resultIdent: {Type: result},
				paramIdent:  {Type: types.NewPointer(sdkNamed)},
			},
			Uses: map[*ast.Ident]types.Object{resultIdent: result.Obj()},
		}}
		fnType := &ast.FuncType{Results: &ast.FieldList{List: []*ast.Field{{Type: resultIdent}}}}
		if withParam {
			fnType.Params = &ast.FieldList{List: []*ast.Field{{Type: paramIdent}}}
		}
		return pkg, &ast.FuncDecl{Name: ast.NewIdent("newOutput"), Type: fnType}
	}

	cases := []struct {
		name       string
		resultName string
		withParam  bool
		wantPairs  int
	}{
		{name: "an exported result with an SDK argument is paired", resultName: "Output", withParam: true, wantPairs: 1},
		{name: "an unexported result is not", resultName: "commitFields", withParam: true, wantPairs: 0},
		{name: "a declaration with no parameter list is not", resultName: "Output", wantPairs: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pkg, fn := converter(tc.resultName, tc.withParam)
			pairs := map[[2]string]structPair{}

			collectConverter(pkg, fn, pairs)

			if len(pairs) != tc.wantPairs {
				t.Fatalf("collectConverter recorded %d pair(s), want %d", len(pairs), tc.wantPairs)
			}
			if tc.wantPairs == 0 {
				return
			}
			got := pairs[[2]string{tc.resultName, "Branch"}]
			if got.mcpName != tc.resultName || got.mcpType != mcpStruct || got.mcpNamed.Obj().Name() != tc.resultName ||
				got.sdkName != "v2.Branch" || got.sdkType != sdkStruct || got.sdkURLTags {
				t.Errorf("pair = %+v, want the local name and struct on the MCP side and the qualified SDK ones on the other", got)
			}
		})
	}
}

// TestCollectInstantiatedConverters_AGenericConverterOfALocalType_IsPaired
// verifies the instantiations read as converters: a generic function a
// package instantiates with its own output type, taking one client-go result
// struct, pairs the two as a converter the package declared would, which is
// how a discussion package keeps its pairing once it calls
// toolutil.CapturedThread[Output] rather than declaring a wrapper. An
// instantiated generic type, a signature with no result, one whose result is
// another package's type and one taking no client-go struct record nothing.
func TestCollectInstantiatedConverters_AGenericConverterOfALocalType_IsPaired(t *testing.T) {
	const pkgPath = "example.com/x/internal/tools/p"
	local := types.NewPackage(pkgPath, "p")
	toolutilPkg := types.NewPackage("example.com/x/internal/toolutil", "toolutil")
	sdkStruct := makeStruct(structField{"Name", "name", tString})
	mcpStruct := makeStruct(structField{"BranchName", "branch_name", tString})
	sdk := types.NewPointer(namedStruct(types.NewPackage(shared.ClientGoPkgPath+"/v2", "gitlab"), "Branch", sdkStruct))
	output := namedStruct(local, "Output", mcpStruct)
	errorType := types.Universe.Lookup("error").Type()

	signature := func(result types.Type, params ...types.Type) *types.Signature {
		vars := make([]*types.Var, 0, len(params))
		for _, param := range params {
			vars = append(vars, types.NewParam(token.NoPos, toolutilPkg, "arg", param))
		}
		var results *types.Tuple
		if result != nil {
			results = types.NewTuple(types.NewParam(token.NoPos, toolutilPkg, "", result), types.NewParam(token.NoPos, toolutilPkg, "", errorType))
		}
		return types.NewSignatureType(nil, nil, nil, types.NewTuple(vars...), results, false)
	}

	cases := []struct {
		name      string
		instance  types.Type
		wantPairs int
	}{
		{name: "a converter of a local output type is paired", instance: signature(output, tString, sdk), wantPairs: 1},
		{name: "an instantiated generic type is not", instance: output, wantPairs: 0},
		{name: "a signature with no result is not", instance: signature(nil, sdk), wantPairs: 0},
		{name: "a result another package declares is not", instance: signature(namedStruct(toolutilPkg, "Output", mcpStruct), sdk), wantPairs: 0},
		{name: "a converter taking no client-go struct is not", instance: signature(output, tString), wantPairs: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pkg := &packages.Package{PkgPath: pkgPath, TypesInfo: &types.Info{
				Instances: map[*ast.Ident]types.Instance{ast.NewIdent("CapturedThread"): {Type: tc.instance}},
			}}
			pairs := map[[2]string]structPair{}

			collectInstantiatedConverters(pkg, pairs)

			if len(pairs) != tc.wantPairs {
				t.Fatalf("collectInstantiatedConverters recorded %d pair(s), want %d", len(pairs), tc.wantPairs)
			}
			if tc.wantPairs == 0 {
				return
			}
			got := pairs[[2]string{"Output", "Branch"}]
			if got.mcpName != "Output" || got.mcpType != mcpStruct || got.mcpNamed != output ||
				got.sdkName != "v2.Branch" || got.sdkType != sdkStruct || got.sdkURLTags {
				t.Errorf("pair = %+v, want the local output against the qualified SDK struct", got)
			}
		})
	}
}

// TestDiffPair_ATypeMismatch_KeepsEachTypeOnItsOwnSide verifies the input
// diff's advisory record and the direction its compatibility rule is asked in.
//
// The rule is not symmetric: an SDK value enum is accepted as the int or
// string an input projects it to, and the reverse is a divergence. Asked the
// other way round, every enum an input projects would be reported, and a
// record with its two types crossed names the SDK's type as ours, which no
// reader of the report could tell from a real finding.
func TestDiffPair_ATypeMismatch_KeepsEachTypeOnItsOwnSide(t *testing.T) {
	sdkPkg := types.NewPackage("example.com/api/client-go/v2", "sdk")
	accessLevel := types.NewNamed(types.NewTypeName(token.NoPos, sdkPkg, "AccessLevelValue", nil), tInt, nil)
	mcp := makeStruct(
		structField{"AccessLevel", "access_level", tInt},
		structField{"ExpiresAt", "expires_at", types.Typ[types.Bool]},
	)
	sdk := makeStructWithTags(
		taggedField{name: "AccessLevel", tag: `url:"access_level"`, goType: types.NewPointer(accessLevel)},
		taggedField{name: "ExpiresAt", tag: `url:"expires_at"`, goType: types.NewPointer(namedStruct(sdkPkg, "ISOTime", makeStruct()))},
	)

	g := newDiffRun().diffPair("members", "input", structPair{
		mcpName: "AddInput", mcpType: mcp,
		sdkName: "v2.AddGroupMemberOptions", sdkType: sdk, sdkURLTags: true,
	})

	want := gap{
		Kind: "input", MCPType: "AddInput", SDKType: "v2.AddGroupMemberOptions",
		TypeMismatches: []typeMismatch{{Tag: "expires_at", MCPType: "bool", SDKType: "*v2.ISOTime"}},
	}
	if !reflect.DeepEqual(g, want) {
		t.Errorf("diffPair = %+v, want %+v", g, want)
	}
}

// TestDiffPair_AnOptionsField_IsNamedByItsURLTagFirst verifies which of
// client-go's two tags names a request field in the input diff.
//
// Where the two spell a field differently, the url one decides. client-go
// sends a query and every multipart form field from its url tags, and keeps
// the avatar of four update structs (group, project, topic, user) out of them
// with url:"-", since UploadRequest sends the image as a file part of its own;
// the json tag beside it still says avatar. Read json first, the diff would
// hold each such input to a parameter under a name its request is not built
// from.
func TestDiffPair_AnOptionsField_IsNamedByItsURLTagFirst(t *testing.T) {
	mcp := makeStruct(structField{"Search", "search", tString})
	sdk := makeStructWithTags(
		taggedField{name: "Search", tag: `url:"search" json:"query"`, goType: tString},
		taggedField{name: "Avatar", tag: `url:"-" json:"avatar"`, goType: tString},
	)

	g := newDiffRun().diffPair("groups", "input", structPair{
		mcpName: "ListInput", mcpType: mcp,
		sdkName: "v2.ListGroupsOptions", sdkType: sdk, sdkURLTags: true,
	})

	want := gap{Kind: "input", MCPType: "ListInput", SDKType: "v2.ListGroupsOptions"}
	if !reflect.DeepEqual(g, want) {
		t.Errorf("diffPair = %+v, want no finding: search is the url name and avatar is kept out of the url encoding", g)
	}
}

// TestDiffPair_ACuratedInput_AnswersEveryFieldOfItsOwnTypeOnly verifies the
// whole-type form of the adjudicated-omission table: one entry answers every
// SDK field an input deliberately leaves out, and answers nothing for a
// sibling type or for a type of the same name in another package.
//
// The key is joined from two names and only the diff reads it, so a key built
// in the other order answers nothing and the curated subset reopens as dozens
// of findings; the fixture declares its own entry so the rule is held whatever
// the table carries.
func TestDiffPair_ACuratedInput_AnswersEveryFieldOfItsOwnTypeOnly(t *testing.T) {
	declare(t, acceptedMissingInputs, "fixturepkg.CuratedInput", "curated subset fixture")
	mcp := makeStruct(structField{"Name", "name", tString})
	sdk := makeStructWithTags(
		taggedField{name: "Name", tag: `url:"name"`, goType: tString},
		taggedField{name: "Path", tag: `url:"path"`, goType: tString},
		taggedField{name: "Visibility", tag: `url:"visibility"`, goType: tInt},
	)
	missing := []missingField{{Tag: "path", SDKType: typNameString}, {Tag: "visibility", SDKType: "int"}}

	cases := []struct {
		name, pkg, mcpType string
		want               []missingField
	}{
		{name: "the declared type", pkg: "fixturepkg", mcpType: "CuratedInput"},
		{name: "a sibling type", pkg: "fixturepkg", mcpType: "OtherInput", want: missing},
		{name: "the same type name elsewhere", pkg: "otherpkg", mcpType: "CuratedInput", want: missing},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := newDiffRun().diffPair(tc.pkg, "input", structPair{
				mcpName: tc.mcpType, mcpType: mcp,
				sdkName: "v2.ImportOptions", sdkType: sdk, sdkURLTags: true,
			})

			if !reflect.DeepEqual(g.MissingFields, tc.want) {
				t.Errorf("%s.%s missing fields = %+v, want %+v", tc.pkg, tc.mcpType, g.MissingFields, tc.want)
			}
		})
	}
}

// TestExtraOutputFields_AnAdjudicatedExtra_AnswersOnlyItsOwnKey verifies the
// two key forms of the accepted-extra table and the order each is joined in.
//
// A per-field entry answers one field of one type and a whole-type entry every
// field of that type, both scoped by package, since two packages may name an
// output type alike and an adjudication is about one of them. Nothing but this
// pass reads the keys, so a key joined in another order, or asked with the
// package and the type crossed, answers nothing and every adjudicated extra
// reopens as a finding. The fixture declares its own entries so the rule is
// held whatever the table carries.
func TestExtraOutputFields_AnAdjudicatedExtra_AnswersOnlyItsOwnKey(t *testing.T) {
	declare(t, acceptedExtraOutputs, "fixturepkg.ComposedOutput.target_url", "server-composed fixture field")
	declare(t, acceptedExtraOutputs, "fixturepkg.GraphQLOutput", "GraphQL-sourced fixture type")
	mcp := map[string]string{"target_url": typNameString, "iid": "int"}
	both := []extraField{{Tag: "iid", MCPType: "int"}, {Tag: "target_url", MCPType: typNameString}}

	cases := []struct {
		name, pkg, mcpType string
		want               []extraField
	}{
		{name: "the declared field of the declared type", pkg: "fixturepkg", mcpType: "ComposedOutput", want: []extraField{{Tag: "iid", MCPType: "int"}}},
		{name: "the declared field on a sibling type", pkg: "fixturepkg", mcpType: "OtherOutput", want: both},
		{name: "every field of the declared type", pkg: "fixturepkg", mcpType: "GraphQLOutput"},
		{name: "the declared type name elsewhere", pkg: "otherpkg", mcpType: "GraphQLOutput", want: both},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := newDiffRun().extraOutputFields(tc.pkg, tc.mcpType, mcp, map[string]string{})

			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("extraOutputFields(%s, %s) = %+v, want %+v", tc.pkg, tc.mcpType, got, tc.want)
			}
		})
	}
}

// TestDiffOutputGroup_ASpelledDifferentSDKTag_IsComparedUnderOurName verifies
// the output diff's fallback for an SDK tag that is not the snake_case our
// output writes: a camelCase json tag is looked up under its snake_case form,
// so the field is found rather than reported missing, and its type is still
// compared once found.
//
// The extra-field pass already normalizes the SDK side before comparing, so
// without this lookup the same field would be missing in one direction and
// present in the other: the report would ask for web_url while our output
// carries it.
func TestDiffOutputGroup_ASpelledDifferentSDKTag_IsComparedUnderOurName(t *testing.T) {
	mcp := makeStruct(
		structField{"WebURL", "web_url", tString},
		structField{"AuthorID", "author_id", types.Typ[types.Bool]},
	)
	sdk := makeStruct(
		structField{"WebURL", "webUrl", tString},
		structField{"AuthorID", "authorId", types.NewPointer(sdkNamedStruct(t, "Author"))},
	)

	g := newDiffRun().diffOutputGroup("workitems", outputGroup{
		mcpName: "Output", mcpType: mcp,
		pairs: []structPair{{mcpName: "Output", mcpType: mcp, sdkName: "v2.WorkItem", sdkType: sdk}},
	})

	want := gap{
		Kind: "output", MCPType: "Output", SDKType: "v2.WorkItem",
		TypeMismatches: []typeMismatch{{Tag: "authorId", MCPType: "bool", SDKType: "*v2.Author"}},
	}
	if !reflect.DeepEqual(g, want) {
		t.Errorf("diffOutputGroup = %+v, want %+v", g, want)
	}
}

// TestDiffOutputGroup_PairingsThatDisagreeOnAType_AreNamedByTheFirst verifies
// which type a finding names when the pairings of one output type declare a
// field differently: the first pairing's, in the group's order, for a missing
// field and for a mismatch alike.
//
// Either rule alone would be deterministic, which is why a report compared
// with itself cannot see a change between them. What they must share is the
// pairing they name, or one output type's findings point at two SDK structs
// and a reader following the mismatch lands on a struct the missing field was
// never read from.
func TestDiffOutputGroup_PairingsThatDisagreeOnAType_AreNamedByTheFirst(t *testing.T) {
	mcp := makeStruct(structField{"Weight", "weight", mcpNamedStruct(t, "Weight")})
	alpha := makeStruct(
		structField{"Author", "author", sdkNamedStruct(t, "Author")},
		structField{"Weight", "weight", sdkNamedStruct(t, "AlphaWeight")},
	)
	zeta := makeStruct(
		structField{"Author", "author", sdkNamedStruct(t, "BasicUser")},
		structField{"Weight", "weight", sdkNamedStruct(t, "ZetaWeight")},
	)

	g := newDiffRun().diffOutputGroup("environments", outputGroup{
		mcpName: "Output", mcpType: mcp,
		pairs: []structPair{
			{mcpName: "Output", mcpType: mcp, sdkName: "v2.Alpha", sdkType: alpha},
			{mcpName: "Output", mcpType: mcp, sdkName: "v2.Zeta", sdkType: zeta},
		},
	})

	want := gap{
		Kind: "output", MCPType: "Output", SDKType: "v2.Alpha|v2.Zeta",
		MissingFields:  []missingField{{Tag: "author", SDKType: "v2.Author"}},
		TypeMismatches: []typeMismatch{{Tag: "weight", MCPType: "environments.Weight", SDKType: "v2.AlphaWeight"}},
	}
	if !reflect.DeepEqual(g, want) {
		t.Errorf("diffOutputGroup = %+v, want %+v", g, want)
	}
}

// TestCollectHandlerInputs_AnOptionsLiteral_IsPairedWithTheHandlersInput
// verifies the record the handler scan writes for each client-go Options
// literal in a handler's body, and the literals it passes over.
//
// Every side of the record is read by someone: the diff compares the two
// structs, the tag preference decides which of client-go's tags names a
// field, and the enum rule keys on the MCP named type, so a record naming the
// SDK struct there would send that rule to look the enum up on client-go's
// type rather than ours. Only an Options struct is a request; a result struct
// built in a handler, or one of this package's own, is not.
func TestCollectHandlerInputs_AnOptionsLiteral_IsPairedWithTheHandlersInput(t *testing.T) {
	const pkgPath = "example.com/x/internal/tools/branches"
	local := types.NewPackage(pkgPath, "branches")
	sdkPkg := types.NewPackage(shared.ClientGoPkgPath+"/v2", "gitlab")
	mcpStruct := makeStruct(structField{"Search", "search", tString})
	optionsStruct := makeStructWithTags(taggedField{name: "Search", tag: `url:"search"`, goType: tString})
	mcpNamed := namedStruct(local, "ListInput", mcpStruct)
	optionsNamed := namedStruct(sdkPkg, "ListBranchesOptions", optionsStruct)
	resultNamed := namedStruct(sdkPkg, "Branch", makeStruct(structField{"Name", "name", tString}))
	// The local struct carries the Options suffix on purpose, so the suffix
	// cannot turn it away and only the package half of the rule does.
	localNamed := namedStruct(local, "ScratchOptions", makeStruct(structField{"ID", "id", tInt}))

	// The handler answers with an output and an error, the shape whose
	// literals are paired with its input whatever they read, since the
	// parameter it takes the input in has no name to read it under.
	handler := func(literalTypes ...types.Type) (*packages.Package, *ast.FuncDecl) {
		param, output, failure := ast.NewIdent("in"), ast.NewIdent("Output"), ast.NewIdent("error")
		info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{
			param:   {Type: mcpNamed},
			output:  {Type: resultNamed},
			failure: {Type: types.Universe.Lookup("error").Type()},
		}}
		body := &ast.BlockStmt{}
		for _, typ := range literalTypes {
			lit := &ast.CompositeLit{Type: ast.NewIdent("T")}
			info.Types[lit] = types.TypeAndValue{Type: typ}
			body.List = append(body.List, &ast.ExprStmt{X: &ast.UnaryExpr{Op: token.AND, X: lit}})
		}
		fn := &ast.FuncDecl{
			Name: ast.NewIdent("list"),
			Type: &ast.FuncType{
				Params:  &ast.FieldList{List: []*ast.Field{{Type: param}}},
				Results: &ast.FieldList{List: []*ast.Field{{Type: output}, {Type: failure}}},
			},
			Body: body,
		}
		return &packages.Package{PkgPath: pkgPath, TypesInfo: info}, fn
	}

	t.Run("an Options literal is recorded whole", func(t *testing.T) {
		pkg, fn := handler(optionsNamed)
		pairs := map[[2]string]structPair{}

		collectHandlerInputs(pkg, fn, nil, pairs)

		// The pair is compared side by side with ==, which holds each
		// go/types value to the very object declared above rather than to one
		// that merely prints alike, and goes through nothing on the way.
		sides := func(p structPair) [8]any {
			return [8]any{p.mcpName, p.mcpType, p.mcpNamed, p.sdkName, p.sdkType, p.sdkNamed, p.sdkURLTags, p.via}
		}
		want := structPair{
			mcpName: "ListInput", mcpType: mcpStruct, mcpNamed: mcpNamed,
			sdkName: "v2.ListBranchesOptions", sdkType: optionsStruct, sdkNamed: optionsNamed, sdkURLTags: true,
		}
		got, recorded := pairs[[2]string{"ListInput", "ListBranchesOptions"}]
		if len(pairs) != 1 || !recorded || sides(got) != sides(want) || got.through != nil {
			t.Errorf("collectHandlerInputs = %+v, want the one pair %+v", pairs, want)
		}
	})

	t.Run("a client-go result struct is not a request", func(t *testing.T) {
		pkg, fn := handler(resultNamed)
		pairs := map[[2]string]structPair{}

		collectHandlerInputs(pkg, fn, nil, pairs)

		if len(pairs) != 0 {
			t.Errorf("collectHandlerInputs recorded %+v, want no pair for a result literal", pairs)
		}
	})

	t.Run("an Options struct of the handler's own package is not a request", func(t *testing.T) {
		pkg, fn := handler(localNamed)
		pairs := map[[2]string]structPair{}

		collectHandlerInputs(pkg, fn, nil, pairs)

		if len(pairs) != 0 {
			t.Errorf("collectHandlerInputs recorded %+v, want no pair for a local Options literal", pairs)
		}
	})
}

// handlerShapesSource is a tool package whose functions take a struct of the
// package and build a request literal, in the shapes that decide whether
// the struct is an input a model sends and the literal is built for it.
const handlerShapesSource = `package shapes

import gl "` + fixtureSDKPath + `"

type Output struct {
	ID int64 ~json:"id"~
}

// Target names what a lookup reads, the way waitpoll.TransferTarget does: no
// field carries a json tag, so no model sends it.
type Target struct {
	ID    int64
	Group bool
}

// Lookup builds the options out of the target it is handed.
func Lookup(c *gl.Client, target Target) (Output, bool, error) {
	opts := &gl.ListWidgetsOptions{}
	opts.Page = target.ID
	_, err := c.Widgets.ListWidgets(opts)
	return Output{}, false, err
}

type LocateInput struct {
	Search string ~json:"search"~
}

// Locate takes a target before the input a model sends.
func Locate(c *gl.Client, at Target, in LocateInput) (Output, error) {
	_, err := c.Widgets.ListWidgets(&gl.ListWidgetsOptions{Search: &in.Search})
	return Output{ID: at.ID}, err
}

type WaitInput struct {
	ID int64 ~json:"id"~
}

// failure answers with an error alone and lists with constants, the way
// pipelines.pipelineFailure reads a failed pipeline's jobs.
func failure(c *gl.Client, in WaitInput) error {
	search := "failed"
	_, err := c.Widgets.ListWidgets(&gl.ListWidgetsOptions{Search: &search})
	return err
}

type ProtectInput struct {
	Name string ~json:"name"~
}

// Protect answers with an output and an error and sends a protection of
// constants.
func Protect(c *gl.Client, in ProtectInput) (Output, error) {
	return Output{}, c.Widgets.Protect(1, &gl.ProtectOptions{})
}

type DeleteInput struct {
	ID int64 ~json:"id"~
}

// Delete is a handler answering with an error alone, as a delete does.
func Delete(c *gl.Client, in DeleteInput) error {
	return c.Widgets.Protect(in.ID, &gl.ProtectOptions{})
}

type GuardInput struct {
	ID int64 ~json:"id"~
}

// guard is a handler the package registers itself, answering with an output
// and an error.
func guard(c *gl.Client, in GuardInput) (Output, error) {
	return Output{ID: in.ID}, c.Widgets.Protect(1, &gl.ProtectOptions{})
}

type ProbeInput struct {
	ID int64 ~json:"id"~
}

// probe answers with an output and a flag, and protects with constants.
func probe(c *gl.Client, in ProbeInput) (Output, bool) {
	err := c.Widgets.Protect(1, &gl.ProtectOptions{})
	return Output{ID: in.ID}, err == nil
}

type BuildInput struct {
	Search string ~json:"search"~
}

// fill copies a search into the options it is handed.
func fill(opts *gl.ListWidgetsOptions, search string) { opts.Search = &search }

// optionsFor builds the options and has a helper fill them, sending nothing.
func optionsFor(in BuildInput) *gl.ListWidgetsOptions {
	opts := &gl.ListWidgetsOptions{}
	fill(opts, in.Search)
	return opts
}

type FilterInput struct {
	Search string ~json:"search"~
}

// filtered answers with an error alone and fills the options it builds from
// its input after building them.
func filtered(c *gl.Client, in FilterInput) error {
	opts := &gl.ListWidgetsOptions{}
	opts.Search = &in.Search
	_, err := c.Widgets.ListWidgets(opts)
	return err
}

type DeclaredInput struct {
	Search string ~json:"search"~
}

// declared does the same through a declaration.
func declared(c *gl.Client, in DeclaredInput) error {
	var opts = &gl.ListWidgetsOptions{}
	opts.Search = &in.Search
	_, err := c.Widgets.ListWidgets(opts)
	return err
}

type SearchedInput struct {
	Search string ~json:"search"~
}

// searched answers with an error alone and lists with its input in place.
func searched(c *gl.Client, in SearchedInput) error {
	_, err := c.Widgets.ListWidgets(&gl.ListWidgetsOptions{Search: &in.Search})
	return err
}

type LookupInput struct {
	Search string ~json:"search"~
}

// lookup answers with an error alone and lists with constants it assigns
// a variable first, beside a search it copies from its input.
func lookup(c *gl.Client, in LookupInput) error {
	search := in.Search
	opts := &gl.ListWidgetsOptions{}
	_, err := c.Widgets.ListWidgets(opts)
	if search == "" {
		return nil
	}
	return err
}

type UnnamedInput struct {
	Search string ~json:"search"~
}

// shared is a client no function here takes as a parameter.
var shared *gl.Client

// unnamed takes an input it gives no name to, so it can read nothing of it.
func unnamed(UnnamedInput) error {
	return shared.Widgets.Protect(1, &gl.ProtectOptions{})
}

type HelperFillInput struct {
	Search string ~json:"search"~
}

// helperFilled answers with an error alone and has a helper fill, from its
// input, the options it sends.
func helperFilled(c *gl.Client, in HelperFillInput) error {
	opts := &gl.ListWidgetsOptions{}
	fill(opts, in.Search)
	_, err := c.Widgets.ListWidgets(opts)
	return err
}

type PointerFillInput struct {
	Search string ~json:"search"~
	Page   int64  ~json:"page"~
}

// pointerFilled fills the options it sends through the last of a chain of
// pointers to them, each taken from the one before, one in a declaration.
func pointerFilled(c *gl.Client, in PointerFillInput) error {
	opts := gl.ListWidgetsOptions{}
	p := &opts
	var q = p
	r := q
	r.Search = &in.Search
	r.Page = -in.Page
	_, err := c.Widgets.ListWidgets(&opts)
	return err
}

type AliasFillInput struct {
	Search string ~json:"search"~
}

// aliasFilled has a helper fill a pointer to the options it sends.
func aliasFilled(c *gl.Client, in AliasFillInput) error {
	opts := gl.ListWidgetsOptions{}
	p := &opts
	fill(p, in.Search)
	_, err := c.Widgets.ListWidgets(&opts)
	return err
}

// wrapped carries the options a method fills.
type wrapped struct {
	gl.ListWidgetsOptions
}

// search fills the options of its receiver.
func (w *wrapped) search(s string) { w.Search = &s }

// searched fills a copy of its receiver and hands the copy back.
func (w wrapped) searched(s string) wrapped {
	w.Search = &s
	return w
}

// fresh hands back options of its own.
func fresh() *wrapped { return &wrapped{} }

type MethodFillInput struct {
	Search string ~json:"search"~
}

// methodFilled has a method of a pointer receiver fill, through a pointer
// declared before it is assigned, the options it sends.
func methodFilled(c *gl.Client, in MethodFillInput) error {
	w := wrapped{}
	var p *wrapped
	p = &w
	p.search(in.Search)
	_, err := c.Widgets.ListWidgets(&w.ListWidgetsOptions)
	return err
}

type ApplyInput struct {
	Search string ~json:"search"~
}

// apply fills the options it is handed from the input it is called on.
func (in ApplyInput) apply(opts *gl.ListWidgetsOptions) { opts.Search = &in.Search }

// applied has a method of its input fill the options it sends.
func applied(c *gl.Client, in ApplyInput) error {
	opts := &gl.ListWidgetsOptions{}
	in.apply(opts)
	_, err := c.Widgets.ListWidgets(opts)
	return err
}

type SentBesideInput struct {
	ID int64 ~json:"id"~
}

// sentBeside answers with an error alone and sends a protection of
// constants it assigns a variable, beside its input's id: the send fills
// nothing.
func sentBeside(c *gl.Client, in SentBesideInput) error {
	opts := &gl.ProtectOptions{}
	return c.Widgets.Protect(in.ID, opts)
}

type CopyInput struct {
	Search string ~json:"search"~
}

// record reads the options it is handed a copy of.
func record(opts gl.ListWidgetsOptions, search string) bool { return opts.Search == nil && search != "" }

// copied hands its input beside a copy of the options it sends, a method of
// a value receiver and a method called on what a function hands back: none
// of them fills the options.
func copied(c *gl.Client, in CopyInput) error {
	opts := gl.ListWidgetsOptions{}
	record(opts, in.Search)
	w := wrapped{}
	w.searched(in.Search)
	fresh().search(in.Search)
	if _, err := c.Widgets.ListWidgets(&w.ListWidgetsOptions); err != nil {
		return err
	}
	_, err := c.Widgets.ListWidgets(&opts)
	return err
}

type CheckInput struct {
	Search string ~json:"search"~
}

// check reads the options it is handed and writes none of them.
func check(opts *gl.ListWidgetsOptions, search string) bool {
	return opts.Search == nil && search != ""
}

// checked hands the options it sends, beside its input, to a helper that
// only reads them.
func checked(c *gl.Client, in CheckInput) error {
	opts := &gl.ListWidgetsOptions{}
	check(opts, in.Search)
	_, err := c.Widgets.ListWidgets(opts)
	return err
}

type IgnoreInput struct {
	Search string ~json:"search"~
}

// ignore takes the options under no name.
func ignore(*gl.ListWidgetsOptions, string) {}

// ignored hands the options it sends, beside its input, to a helper that
// gives them no name.
func ignored(c *gl.Client, in IgnoreInput) error {
	opts := &gl.ListWidgetsOptions{}
	ignore(opts, in.Search)
	_, err := c.Widgets.ListWidgets(opts)
	return err
}

type AnyInput struct {
	Search string ~json:"search"~
}

// fillAny fills the options it is handed as a value of any type.
func fillAny(v any, search string) { v.(*gl.ListWidgetsOptions).Search = &search }

// anyFilled has a helper that takes any value fill the options it sends.
func anyFilled(c *gl.Client, in AnyInput) error {
	opts := &gl.ListWidgetsOptions{}
	fillAny(opts, in.Search)
	_, err := c.Widgets.ListWidgets(opts)
	return err
}

type MapFillInput struct {
	Name string ~json:"name"~
}

// revoke deletes the name it is handed from the map the options it is
// handed hold, a write through them that no assignment spells.
func revoke(opts *gl.ProtectOptions, name string) { delete(opts.ByUser, name) }

// mapFilled has a helper write, from its input, into the map of the
// protection it sends.
func mapFilled(c *gl.Client, in MapFillInput) error {
	opts := &gl.ProtectOptions{ByUser: map[string]*gl.PermissionOptions{}}
	revoke(opts, in.Name)
	return c.Widgets.Protect(1, opts)
}

type ValueInput struct {
	Search string ~json:"search"~
}

// filler is fill held in a variable, whose body no call reads.
var filler = fill

// valueFilled has the helper fill the options it sends through a variable.
func valueFilled(c *gl.Client, in ValueInput) error {
	opts := &gl.ListWidgetsOptions{}
	filler(opts, in.Search)
	_, err := c.Widgets.ListWidgets(opts)
	return err
}

// peek reads the options of its receiver.
func (w *wrapped) peek(s string) bool { return w.Search == nil && s != "" }

// skip takes its receiver under no name.
func (*wrapped) skip(string) {}

type PeekInput struct {
	Search string ~json:"search"~
}

// peeked calls, on the options it sends, a method of a pointer receiver
// that reads them and one that gives them no name.
func peeked(c *gl.Client, in PeekInput) error {
	w := wrapped{}
	w.peek(in.Search)
	w.skip(in.Search)
	_, err := c.Widgets.ListWidgets(&w.ListWidgetsOptions)
	return err
}

type ListedInput struct {
	ID int64 ~json:"id"~
}

// listWith sends the options it is handed.
func listWith(c *gl.Client, opts *gl.ListWidgetsOptions) error {
	_, err := c.Widgets.ListWidgets(opts)
	return err
}

// sendVia hands the options on to the helper that sends them.
func sendVia(c *gl.Client, opts *gl.ListWidgetsOptions) error { return listWith(c, opts) }

// again calls itself.
func again(c *gl.Client, n int64) error {
	if n <= 0 {
		return nil
	}
	return again(c, n-1)
}

// listed answers with an error alone and has a helper of the package, two
// calls down, list with constants, the way pipelineFailure would if it
// listed through a helper.
func listed(c *gl.Client, in ListedInput) error {
	search := "failed"
	if err := again(c, in.ID); err != nil {
		return err
	}
	return sendVia(c, &gl.ListWidgetsOptions{Search: &search})
}

type ExistsInput struct {
	ID int64 ~json:"id"~
}

// Exists is exported and answers with a flag, a shape no route takes, and
// protects with constants.
func Exists(c *gl.Client, in ExistsInput) bool {
	return c.Widgets.Protect(in.ID, &gl.ProtectOptions{}) == nil
}

type TwiceInput struct {
	ID int64 ~json:"id"~
}

// twice answers with two outputs and an error, three results in two
// fields, and protects with constants.
func twice(c *gl.Client, in TwiceInput) (first, second Output, err error) {
	err = c.Widgets.Protect(in.ID, &gl.ProtectOptions{})
	return first, second, err
}

// NamelessInput names no key in its tag, so encoding/json keys its field by
// the field's own name.
type NamelessInput struct {
	Search string ~json:",omitempty"~
}

// Nameless lists with its input's search.
func Nameless(c *gl.Client, in NamelessInput) (Output, error) {
	_, err := c.Widgets.ListWidgets(&gl.ListWidgetsOptions{Search: &in.Search})
	return Output{}, err
}

// Hidden tags its one field "-", which no encoder writes.
type Hidden struct {
	Search string ~json:"-"~
}

// Conceal lists with what it is handed.
func Conceal(c *gl.Client, h Hidden) (Output, error) {
	_, err := c.Widgets.ListWidgets(&gl.ListWidgetsOptions{Search: &h.Search})
	return Output{}, err
}
`

// TestDiscoverPairs_TheFunctionAndItsStruct_DecideWhetherALiteralIsPairedWithIt
// verifies what makes a function's struct an input and its literal a request
// built for it. A struct no field of which carries a json tag is no input a
// model sends, so a function taking one pairs nothing with it, and one
// taking it before such an input pairs with the input; a tag that names no
// key is one encoding/json keys by the field's name, and a tag of "-" is
// none. A literal a function sends, itself or through a helper of its
// package however many calls down, and that reads nothing of the input
// pairs with it only in a handler, in one of the two shapes a route takes:
// answering with an output and an error, or exported and answering with an
// error alone. One that is neither, answering with an error alone, with a
// flag (exported or not) or with three results two of which one field
// declares, lists or protects with constants for a lookup of its own,
// whether it hands the literal on in place or assigns it a variable nothing
// of the input reaches, and one that gives its input no name reads nothing
// of it. A literal that reads the input, in its values or through the
// variable it is assigned to and filled from afterwards, pairs wherever it
// is built, and so does one a builder that sends nothing hands a helper to
// fill. The variable is filled field by field, through a chain of pointers
// to it however many passes the chain takes, by a helper handed a pointer to
// it beside the input that writes through it, a delete from a map it holds
// included, or that is out of sight (a function held in a variable) or takes
// it as any value, by a method of a pointer receiver called on it, and by a
// method of the input it is handed to. A send that takes the input beside it
// fills none of it, and neither does a function handed a copy of it, a
// helper that only reads it or gives it no name, a method of a pointer
// receiver that only reads it or gives it no name, a method of a value
// receiver called on it, nor a method called on what another function hands
// back.
func TestDiscoverPairs_TheFunctionAndItsStruct_DecideWhetherALiteralIsPairedWithIt(t *testing.T) {
	pkg := checkedTree(t, pairingSDK, toolSource{path: "example.com/x/internal/tools/shapes", source: handlerShapesSource})[0]

	inputs, _ := discoverPairs(pkg)

	got := make([]string, 0, len(inputs))
	for _, pair := range sortedPairs(inputs) {
		got = append(got, pair.mcpName+" "+sdkLeaf(pair.sdkName)+" "+pair.via)
	}
	want := []string{
		"AliasFillInput ListWidgetsOptions ",
		"AnyInput ListWidgetsOptions ",
		"ApplyInput ListWidgetsOptions ",
		"BuildInput ListWidgetsOptions ",
		"DeclaredInput ListWidgetsOptions ",
		"DeleteInput ProtectOptions ",
		"FilterInput ListWidgetsOptions ",
		"GuardInput ProtectOptions ",
		"HelperFillInput ListWidgetsOptions ",
		"LocateInput ListWidgetsOptions ",
		"MapFillInput ProtectOptions ",
		"MethodFillInput ListWidgetsOptions ",
		"NamelessInput ListWidgetsOptions ",
		"PointerFillInput ListWidgetsOptions ",
		"ProtectInput ProtectOptions ",
		"SearchedInput ListWidgetsOptions ",
		"ValueInput ListWidgetsOptions ",
	}
	if !slices.Equal(got, want) {
		t.Errorf("discoverPairs = %q, want %q", got, want)
	}
}

// TestBuildReport_GapsOnly_KeepsTheSummaryOfTheWholeRun verifies the summary
// counts every package the diff ran over whatever -gaps-only says: the flag
// drops the clean packages from the list and nothing from the counts, so the
// pairs and the type mismatches of a package with no missing or extra field
// are counted in both modes.
func TestBuildReport_GapsOnly_KeepsTheSummaryOfTheWholeRun(t *testing.T) {
	full, gapsOnly := cachedBuildReport(t, false), cachedBuildReport(t, true)

	if gapsOnly.Summary != full.Summary {
		t.Errorf("summary with -gaps-only = %+v, want the full run's %+v", gapsOnly.Summary, full.Summary)
	}
	if len(gapsOnly.Packages) >= len(full.Packages) {
		t.Errorf("-gaps-only lists %d packages of %d, want the clean ones dropped", len(gapsOnly.Packages), len(full.Packages))
	}
}

// TestBuildReport_Repository_AnswersTheCallerPairsAndPairsNoInternalStruct is
// the witness of both on the tree as it stands. The five project lists reach
// their options through projects.userProjectFilter and a project's
// notification update through notifications.eventFields, and the
// declarations written on those structs answer them. waitpoll.TransferTarget,
// whose fields carry no json tag, and pipelines.WaitInput, which
// pipelineFailure lists failed jobs beside with constants and answers an
// error alone, are paired with nothing.
func TestBuildReport_Repository_AnswersTheCallerPairsAndPairsNoInternalStruct(t *testing.T) {
	rep := cachedBuildReport(t, false)
	answered := map[string][]string{
		"projects": {
			"ListForksInput", "ListInput", "ListUserContributedProjectsInput",
			"ListUserProjectsInput", "ListUserStarredProjectsInput",
		},
		"notifications": {"UpdateProjectInput"},
	}
	for name, inputs := range answered {
		t.Run(name, func(t *testing.T) {
			for _, g := range findPackage(t, rep, name).Gaps {
				if g.Kind == "input" && slices.Contains(inputs, g.MCPType) && len(g.MissingFields) > 0 {
					t.Errorf("%s %s still reports %+v", g.MCPType, g.SDKType, g.MissingFields)
				}
			}
		})
	}
	for name, pair := range map[string][2]string{
		"waitpoll":  {"TransferTarget", "ListTodosOptions"},
		"pipelines": {"WaitInput", "ListJobsOptions"},
	} {
		t.Run(name+" "+pair[0], func(t *testing.T) {
			for _, g := range findPackageOrEmpty(rep, name).Gaps {
				if g.Kind == "input" && g.MCPType == pair[0] && sdkLeaf(g.SDKType) == pair[1] {
					t.Errorf("%s is paired with %s, want no pair", pair[0], g.SDKType)
				}
			}
		})
	}
}

// findPackageOrEmpty returns the report of the package named name, or an
// empty one when the report lists none, which is how a package all of whose
// pairs are gone reads.
func findPackageOrEmpty(rep report, name string) packageReport {
	for _, pr := range rep.Packages {
		if pr.Package == name {
			return pr
		}
	}
	return packageReport{}
}

// TestCarriesJSONTag_TheTagsOfAStruct_SayWhetherAModelSendsIt verifies what
// makes a struct one a model fills from the JSON it sends: an exported field
// that carries a json tag, one that names no key included, since
// encoding/json keys that field by its own name, found on the struct or
// through an embed whose tag names no key, down to the depth the flattener
// reads. A tag of "-" alone, a tag of another key, no tag, an unexported
// field, an embed with nothing tagged under it and a named field of a struct
// that tags its own fields make no input, while an embed that carries a json
// tag of its own is a field that does.
func TestCarriesJSONTag_TheTagsOfAStruct_SayWhetherAModelSendsIt(t *testing.T) {
	field := func(name, tag string) *types.Struct {
		return makeStructWithTags(taggedField{name: name, tag: tag, goType: tString})
	}
	embed := func(st types.Type, tag string) *types.Struct {
		return types.NewStruct([]*types.Var{types.NewField(token.NoPos, nil, "Embedded", st, true)}, []string{tag})
	}
	nameless := field("Search", `json:",omitempty"`)
	untagged := field("Search", "")
	label := types.NewNamed(types.NewTypeName(token.NoPos, nil, "Label", nil), tString, nil)
	cases := []struct {
		name string
		st   *types.Struct
		want bool
	}{
		{name: "a tag naming a key", st: field("Search", `json:"search"`), want: true},
		{name: "a tag naming no key", st: nameless, want: true},
		{name: "a tag of a dash", st: field("Search", `json:"-"`), want: false},
		{name: "a dash and a comma, which name the key -", st: field("Search", `json:"-,"`), want: true},
		{name: "no tag", st: untagged, want: false},
		{name: "a tag of another key", st: field("Search", `url:"search"`), want: false},
		{name: "an unexported field", st: field("search", `json:"search"`), want: false},
		{name: "an untagged embed over a tag naming no key", st: embed(nameless, ""), want: true},
		{name: "an untagged embed over nothing tagged", st: embed(untagged, ""), want: false},
		{name: "an embed tagged with no key over nothing tagged", st: embed(untagged, `json:",omitempty"`), want: true},
		{name: "an embed naming a key over nothing tagged", st: embed(untagged, `json:"inner"`), want: true},
		{name: "an embed of a dash over a tag", st: embed(nameless, `json:"-"`), want: false},
		{name: "an embed of no struct", st: embed(label, `json:",omitempty"`), want: true},
		{name: "a named struct field over a tag, which is no embed", st: types.NewStruct([]*types.Var{types.NewField(token.NoPos, nil, "Inner", nameless, false)}, []string{""}), want: false},
		{name: "the deepest embed read", st: embedChain(nameless, 6), want: true},
		{name: "one embed past the limit", st: embedChain(nameless, 7), want: false},
		{name: "no struct", st: nil, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := carriesJSONTag(tc.st); got != tc.want {
				t.Errorf("carriesJSONTag = %t, want %t", got, tc.want)
			}
		})
	}
}

// writesSource is a tool package of functions each handed a pointer to a box
// and doing one thing with it, named for the thing.
const writesSource = `package writes

import (
	"maps"
	"slices"
	"sort"
)

type box struct {
	N     int
	Items []string
	M     map[string]string
	Next  *box
	V     any
}

var scratch = map[string]string{}

func (b *box) grow()    { b.N++ }
func (b box) size() int { return b.N }

func keep(*box)  {}
func use(int)    {}
func useAny(any) {}

func field(b *box)        { b.N = 1 }
func rebound(b *box)      { b = nil }
func indexed(b *box)      { b.Items[0] = "x" }
func star(b *box)         { *b = box{} }
func incremented(b *box)  { b.N++ }
func addressed(b *box)    { p := &b.N; *p = 1 }
func aliasWritten(b *box) { p := &b; (*p).N = 1 }
func ownAddress(b *box)   { _ = &b }
func negated(b *box)      { use(-b.N) }
func pointerMethod(b *box) { b.grow() }
func valueMethod(b *box)  { use(b.size()) }
func handed(b *box)       { keep(b) }
func handedField(b *box)  { use(b.N) }
func handedAny(b *box)    { useAny(b.V) }
func declared(b *box)     { var c = b; keep(c) }
func declaredField(b *box) { var n = b.N; use(n) }
func literal(b *box)      { keep([]*box{b}[0]) }
func literalField(b *box) { use([]int{b.N}[0]) }
func returned(b *box) *box { return b }
func returnedField(b *box) int { return b.N }
func sent(b *box, ch chan *box) { ch <- b }
func sentField(b *box, ch chan int) { ch <- b.N }
func assigned(b *box)     { c := b; keep(c) }
func assignedField(b *box) { n := b.N; use(n) }
func compared(b *box) bool { return b == nil || b.Next == nil }
func copied(b *box)       { c := *b; use(c.N) }
func later(b *box)        { b.N = 1; use(b.N) }
func closure(b *box)      { func() { b.N = 1 }() }
func indexedSlice(b *box) { b.Items[1:][0] = "x" }
func copiedInto(b *box)   { copy(b.Items, []string{"x"}) }
func copiedIntoTail(b *box) { copy(b.Items[1:], []string{"x"}) }
func copiedFrom(b *box)   { copy(make([]string, 1), b.Items) }
func cleared(b *box)      { clear(b.M) }
func deleted(b *box)      { delete(b.M, "k") }
func deletedKey(b *box)   { delete(scratch, b.Items[0]) }
func mapsCopied(b *box)   { maps.Copy(b.M, map[string]string{"k": "v"}) }
func mapsCopiedFrom(b *box) { maps.Copy(scratch, b.M) }
func mapsDeleted(b *box)  { maps.DeleteFunc(b.M, func(string, string) bool { return true }) }
func mapsInserted(b *box) { maps.Insert(b.M, maps.All(scratch)) }
func sorted(b *box)       { slices.Sort(b.Items) }
func sortedInstance(b *box) { slices.Sort[[]string](b.Items) }
func sortedClone(b *box)  { slices.Sort(slices.Clone(b.Items)) }
func sortedOld(b *box)    { sort.Strings(b.Items) }
func compacted(b *box)    { use(len(slices.Compact(b.Items))) }
func contained(b *box) bool { return slices.Contains(b.Items, "x") }
func measured(b *box)     { use(len(b.Items)) }
func appended(b *box)     { use(len(append(b.Items, "x"))) }
`

// TestWritesThrough_ACalleeBody_WritesWhatItAssignsOrHandsOn verifies what a
// body handed a pointer can write through it: an assignment, an increment or
// an address taken of something rooted at it, through a field, an index or a
// dereference, a method of a pointer receiver called on it, a closure that
// assigns it, and the pointer handed on whole, or a pointer or an interface
// read off it, in a call, a declaration, a literal, a return, a send or an
// assignment. The variable's own address counts whether or not anything is
// written through it afterwards: the write through the alias it yields
// (aliasWritten) is rooted at the alias, which the walk does not follow, so
// the address alone (ownAddress) is what stands for it. Rebinding the
// variable, reading a field, negating one, calling a method of a value
// receiver, comparing it, copying what it points to and handing on a value
// that reaches nothing it points to write nothing, and a write stays found
// whatever the body reads after it.
//
// A slice or a map read off it is written in place by a builtin or a
// function of the standard library that writes what its first argument
// holds: copy into it, clear it, delete from it, maps.Copy, DeleteFunc or
// Insert into it, and slices.Sort or Compact it, an explicit instantiation
// and sort.Strings included, whole or as a slice of it, as an index assigned
// on such a slice is. The same functions handed it anywhere else, as copy's
// source, delete's key or maps.Copy's source, or handed a value of their own
// that only reads it, write nothing through it, and neither do slices.Contains,
// len and append, which writes past the length the box holds.
func TestWritesThrough_ACalleeBody_WritesWhatItAssignsOrHandsOn(t *testing.T) {
	pkg := checkedTree(t, pairingSDK, toolSource{path: "example.com/x/internal/tools/writes", source: writesSource})[0]
	writes := map[string]bool{
		"field": true, "rebound": false, "indexed": true, "star": true, "incremented": true,
		"addressed": true, "aliasWritten": true, "ownAddress": true, "negated": false,
		"pointerMethod": true, "valueMethod": false,
		"handed": true, "handedField": false, "handedAny": true, "declared": true,
		"declaredField": false, "literal": true, "literalField": false, "returned": true,
		"returnedField": false, "sent": true, "sentField": false, "assigned": true,
		"assignedField": false, "compared": false, "copied": false, "later": true, "closure": true,
		"indexedSlice": true, "copiedInto": true, "copiedIntoTail": true, "copiedFrom": false,
		"cleared": true, "deleted": true, "deletedKey": false, "mapsCopied": true,
		"mapsCopiedFrom": false, "mapsDeleted": true, "mapsInserted": true, "sorted": true,
		"sortedInstance": true, "sortedClone": false, "sortedOld": true, "compacted": true,
		"contained": false, "measured": false, "appended": false,
	}
	ran := 0
	for fn, decl := range funcDecls(pkg) {
		want, listed := writes[fn.Name()]
		if !listed {
			continue
		}
		ran++
		t.Run(fn.Name(), func(t *testing.T) {
			param := fieldVars(pkg.TypesInfo, decl.Type.Params)[0]
			if got := writesThrough(pkg.TypesInfo, decl.Body, param); got != want {
				t.Errorf("writesThrough(%s) = %t, want %t", fn.Name(), got, want)
			}
		})
	}
	if ran != len(writes) {
		t.Errorf("ran %d of the %d cases, want every one the fixture declares", ran, len(writes))
	}
}

// TestCalleeHelpers_NoDeclaration_NamesNoEntry verifies the guards of the
// callee reads: a function that is no function, or that the package declares
// no body for, has no declaration, and one with no declaration has no
// parameter or receiver to name.
func TestCalleeHelpers_NoDeclaration_NamesNoEntry(t *testing.T) {
	info := &types.Info{}
	if decl := calleeDecl(nil, map[*types.Func]*ast.FuncDecl{}); decl != nil {
		t.Errorf("calleeDecl(nil) = %v, want nil", decl)
	}
	if entry := paramEntry(info, nil, 0); entry != nil {
		t.Errorf("paramEntry(nil declaration) = %v, want nil", entry)
	}
	if entry := receiverVar(info, nil); entry != nil {
		t.Errorf("receiverVar(nil declaration) = %v, want nil", entry)
	}
}
