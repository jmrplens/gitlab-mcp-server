// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/mcpsurface"
)

// skipPackages are the packages a complete run tests, which a declaration's
// Package must name.
var skipPackages = map[string]bool{"common": true, "ce": true, "ee": true}

// TestSkipDeclarations_EveryEntry_WellFormed verifies that every skip
// declaration names a run, a package and a test the gate can match, carries a
// fragment of the reason so it cannot excuse the test for another one, and
// says which kind of skip it is and why it stands.
//
// An empty Because would be the dangerous one: every reason contains the empty
// string, so the declaration would excuse the test whatever it skipped for.
func TestSkipDeclarations_EveryEntry_WellFormed(t *testing.T) {
	for index, declaration := range declaredSkips {
		switch {
		case !skipRuntimes[declaration.Runtime]:
			t.Errorf("declaration %d names the run %q, want ce, ee or ee-free", index, declaration.Runtime)
		case !skipPackages[declaration.Package]:
			t.Errorf("declaration %d names the package %q, want common, ce, eebuild or ee", index, declaration.Package)
		case !strings.HasPrefix(declaration.Test, "Test") || strings.HasSuffix(declaration.Test, "/"):
			t.Errorf("declaration %d names the test %q, want a Test function or a subtest of one", index, declaration.Test)
		case strings.TrimSpace(declaration.Because) == "":
			t.Errorf("declaration %d of %s carries no fragment of the reason, so it would excuse any skip of that test", index, declaration.Test)
		case !declaredSkipCategories[declaration.Category]:
			t.Errorf("declaration %d of %s has the category %q, which is not a declared one", index, declaration.Test, declaration.Category)
		case strings.TrimSpace(declaration.Reason) == "":
			t.Errorf("declaration %d of %s says nothing about why it stands", index, declaration.Test)
		}
	}
}

// TestSkipDeclarations_RunsLast_AreWhatTheFinalPassRuns verifies that the
// scenarios a complete run's final pass runs, the finalPasses literal of the
// e2e orchestrator (test/e2e/internal/dockerrun/settings.go), are exactly the
// runs-last declarations of the table, by runtime, package and test. A
// declaration the final pass does not run would fail every complete run of
// its runtime once the main pass was over, and a scenario the final pass runs
// that nothing declares would have its main pass skip fail the run as
// undeclared.
func TestSkipDeclarations_RunsLast_AreWhatTheFinalPassRuns(t *testing.T) {
	root, err := mcpsurface.ProjectRoot()
	if err != nil {
		t.Fatalf("ProjectRoot() error = %v", err)
	}
	printed := finalPassScenarios(t, filepath.Join(root, "test", "e2e", "internal", "dockerrun", "settings.go"))
	var declared []string
	for _, declaration := range declaredSkips {
		if declaration.Category == skipCategoryRunsLast {
			declared = append(declared, declaration.Runtime+" "+declaration.Package+" "+declaration.Test)
		}
	}
	slices.Sort(printed)
	slices.Sort(declared)
	if !slices.Equal(printed, declared) {
		t.Errorf("finalPasses runs %v, want the runs-last declarations %v", printed, declared)
	}
}

// finalPassScenarios reads the finalPasses literal out of the orchestrator's
// source and returns each entry as "runtime package test". It reads the
// source rather than importing the package, which is a main package behind
// the e2e build tag, and fails the test on an entry it cannot read, so an
// entry written any other way than a string key and string Package and Test
// fields is a failure rather than a silence.
func finalPassScenarios(t *testing.T, path string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	var literal *ast.CompositeLit
	ast.Inspect(file, func(node ast.Node) bool {
		spec, ok := node.(*ast.ValueSpec)
		if ok && len(spec.Names) == 1 && spec.Names[0].Name == "finalPasses" && len(spec.Values) == 1 {
			literal, _ = spec.Values[0].(*ast.CompositeLit)
		}
		return literal == nil
	})
	if literal == nil {
		t.Fatalf("%s defines no finalPasses literal", path)
	}
	var scenarios []string
	for _, element := range literal.Elts {
		entry, ok := element.(*ast.KeyValueExpr)
		if !ok {
			t.Fatalf("finalPasses holds an element this test cannot read: %T", element)
		}
		value, ok := entry.Value.(*ast.CompositeLit)
		if !ok {
			t.Fatalf("finalPasses holds a value this test cannot read: %T", entry.Value)
		}
		fields := map[string]string{"runtime": stringLiteral(t, entry.Key)}
		for _, field := range value.Elts {
			keyed, isKeyed := field.(*ast.KeyValueExpr)
			if !isKeyed {
				t.Fatalf("finalPasses holds a field this test cannot read: %T", field)
			}
			name, isIdent := keyed.Key.(*ast.Ident)
			if !isIdent {
				t.Fatalf("finalPasses holds a field name this test cannot read: %T", keyed.Key)
			}
			if name.Name == "Package" || name.Name == "Test" {
				fields[name.Name] = stringLiteral(t, keyed.Value)
			}
		}
		scenarios = append(scenarios, fields["runtime"]+" "+fields["Package"]+" "+fields["Test"])
	}
	return scenarios
}

// stringLiteral returns the value of a string literal, failing the test on
// any other expression.
func stringLiteral(t *testing.T, expr ast.Expr) string {
	t.Helper()
	literal, ok := expr.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		t.Fatalf("finalPasses holds %T where a string literal belongs", expr)
	}
	value, err := strconv.Unquote(literal.Value)
	if err != nil {
		t.Fatalf("unquote %s: %v", literal.Value, err)
	}
	return value
}

// TestSkipDeclarations_NoTwoCoverOneSkip verifies that no two declarations of
// one run name the same test for the same reason, which the gate would report
// only on a run that has that skip: the second declaration covers nothing.
func TestSkipDeclarations_NoTwoCoverOneSkip(t *testing.T) {
	seen := map[skipDeclaration]bool{}
	for _, declaration := range declaredSkips {
		key := skipDeclaration{Runtime: declaration.Runtime, Package: declaration.Package, Test: declaration.Test, Because: declaration.Because}
		if seen[key] {
			t.Errorf("%s %s %s is declared twice for %q", declaration.Runtime, declaration.Package, declaration.Test, declaration.Because)
		}
		seen[key] = true
	}
}
