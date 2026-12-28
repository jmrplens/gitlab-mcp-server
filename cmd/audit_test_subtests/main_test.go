// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package main tests the case-loop subtest auditor and its rewriter against
// fixture files covering every table shape, the escape hatch, and the
// control-flow blockers.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixtureSource exercises: a []string table (fixable, named after the
// element), a struct table with a name field (fixable), a map[string] table
// (fixable, named after the key), a struct table without a name field
// (needs-name), a loop with a bare break (break), a declared-sequential
// loop, a compliant loop already under t.Run, a setup loop that never
// asserts, a single-element literal that is not a table, and a loop inside
// a synctest bubble, where t.Run is not allowed.
const fixtureSource = `package fixture

import (
	"strings"
	"testing"
	"testing/synctest"
)

type step struct {
	label string
	in    string
}

func TestFixture(t *testing.T) {
	out := "alpha beta"
	for _, want := range []string{"alpha", "beta"} { // element
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}

	for _, tc := range []struct {
		name string
		in   string
	}{{"one", "a"}, {"two", "b"}} { // field:name
		if tc.in == "" {
			continue
		}
		if !strings.Contains(out, tc.in) {
			t.Fatalf("%s: missing", tc.name)
		}
	}

	for key, want := range map[string]string{"k1": "alpha", "k2": "beta"} { // key
		if !strings.Contains(out, want) {
			t.Errorf("%s: missing %q", key, want)
		}
	}

	for _, tc := range []struct {
		in   string
		want bool
	}{{"a", true}, {"b", true}} { // needs-name
		if strings.Contains(out, tc.in) != tc.want {
			t.Errorf("%q", tc.in)
		}
	}

	for _, want := range []string{"alpha", "gamma"} { // break
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
			break
		}
	}

	// sequential: every step reads what the previous one wrote
	for _, s := range []step{{"a", "1"}, {"b", "2"}} {
		if s.in == "" {
			t.Fatal("empty")
		}
	}

	for _, want := range []string{"alpha", "beta"} { // compliant
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(out, want) {
				t.Errorf("missing %q", want)
			}
		})
	}

	seen := map[string]bool{}
	for _, name := range []string{"x", "y"} { // setup only
		seen[name] = true
	}

	for _, want := range []string{"alpha"} { // one element: not a table
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}

	synctest.Test(t, func(t *testing.T) { // synctest bubble: t.Run would panic
		for _, want := range []string{"alpha", "beta"} {
			if !strings.Contains(out, want) {
				t.Errorf("missing %q", want)
			}
		}
	})
}
`

// writeFixture writes the fixture into a temporary directory and returns
// the file path.
func writeFixture(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "fixture_test.go")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

// TestScan_ClassifiesEveryTableShape verifies that scan reports each
// asserting case loop with the rewrite it qualifies for, records the
// declared-sequential and synctest-bubble loops separately, counts the
// compliant loop, and skips the setup loop and the single-element literal.
func TestScan_ClassifiesEveryTableShape(t *testing.T) {
	path := writeFixture(t, fixtureSource)
	report, err := scan([]string{filepath.Dir(path)})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}

	byLine := map[int]Finding{}
	for _, f := range report.Findings {
		byLine[f.Line] = f
	}
	for _, tc := range []struct {
		name string
		line int
		fix  string
	}{
		{"string_slice", 16, "element"},
		{"struct_with_name", 22, "field:name"},
		{"string_map", 34, "key"},
		{"struct_without_name", 40, "needs-name"},
		{"bare_break", 49, "break"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := byLine[tc.line]
			if !ok {
				t.Fatalf("no finding at line %d; findings: %+v", tc.line, report.Findings)
			}
			if got.Fix != tc.fix {
				t.Errorf("finding at line %d: Fix = %q, want %q", tc.line, got.Fix, tc.fix)
			}
			if got.Test != "TestFixture" {
				t.Errorf("finding at line %d: Test = %q, want TestFixture", tc.line, got.Test)
			}
		})
	}

	for _, tc := range []struct {
		name string
		got  int
		want int
	}{
		{"sites", report.Summary.Sites, 5},
		{"fixable", report.Summary.Fixable, 3},
		{"sequential", report.Summary.Sequential, 1},
		{"synctest", report.Summary.Synctest, 1},
		{"compliant", report.Summary.Compliant, 1},
		{"files", report.Summary.Files, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("summary %s = %d, want %d", tc.name, tc.got, tc.want)
			}
		})
	}
}

// TestFixFile_RewritesFixableSitesOnly verifies that -fix wraps the three
// unambiguous loops in t.Run with the derived name, turns the bare continue
// into a return, leaves the needs-name and break loops untouched, and yields
// a file that parses and that a second scan reports as only those two.
func TestFixFile_RewritesFixableSitesOnly(t *testing.T) {
	path := writeFixture(t, fixtureSource)
	n, err := fixFile(path)
	if err != nil {
		t.Fatalf("fixFile: %v", err)
	}
	if n != 3 {
		t.Fatalf("fixFile rewrote %d site(s), want 3", n)
	}

	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read rewritten fixture: %v", err)
	}
	got := string(src)
	if _, parseErr := parser.ParseFile(token.NewFileSet(), path, src, parser.ParseComments); parseErr != nil {
		t.Fatalf("rewritten fixture does not parse: %v\n%s", parseErr, got)
	}

	for _, tc := range []struct {
		name string
		want string
	}{
		{"element_name", "t.Run(want, func(t *testing.T) {"},
		{"field_name", "t.Run(tc.name, func(t *testing.T) {"},
		{"key_name", "t.Run(key, func(t *testing.T) {"},
		{"continue_becomes_return", "if tc.in == \"\" {\n\t\t\t\treturn\n\t\t\t}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(got, tc.want) {
				t.Errorf("rewritten fixture lacks %q:\n%s", tc.want, got)
			}
		})
	}
	if strings.Contains(got, "continue") {
		t.Errorf("a bare continue survived the rewrite:\n%s", got)
	}

	report, err := scan([]string{filepath.Dir(path)})
	if err != nil {
		t.Fatalf("rescan: %v", err)
	}
	remaining := map[string]int{}
	for _, f := range report.Findings {
		remaining[f.Fix]++
	}
	for _, tc := range []struct {
		name string
		want int
	}{{"needs-name", 1}, {"break", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			if remaining[tc.name] != tc.want {
				t.Errorf("after fix, %s sites = %d, want %d (findings %+v)", tc.name, remaining[tc.name], tc.want, report.Findings)
			}
		})
	}
	if report.Summary.Fixable != 0 {
		t.Errorf("after fix, fixable = %d, want 0", report.Summary.Fixable)
	}
	if report.Summary.Compliant != 4 {
		t.Errorf("after fix, compliant = %d, want 4 (one original plus three rewritten)", report.Summary.Compliant)
	}
	if report.Summary.Synctest != 1 {
		t.Errorf("after fix, synctest = %d, want 1 (the bubble loop must stay untouched)", report.Summary.Synctest)
	}
}

// TestFixFile_LeavesCleanFilesAlone verifies that a file with nothing to
// rewrite is neither touched nor counted.
func TestFixFile_LeavesCleanFilesAlone(t *testing.T) {
	const clean = `package fixture

import "testing"

func TestClean(t *testing.T) {
	for _, want := range []string{"a", "b"} {
		t.Run(want, func(t *testing.T) {
			if want == "" {
				t.Fatal("empty")
			}
		})
	}
}
`
	path := writeFixture(t, clean)
	n, err := fixFile(path)
	if err != nil {
		t.Fatalf("fixFile: %v", err)
	}
	if n != 0 {
		t.Fatalf("fixFile rewrote %d site(s) in a clean file, want 0", n)
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(src) != clean {
		t.Errorf("clean file was modified:\n%s", src)
	}
}

// TestBodyControlFlow_ClassifiesBranches verifies the control-flow gate:
// a break aimed at the loop blocks the rewrite, a goto or label blocks it,
// a continue inside a nested loop is that loop's business, and a bare
// continue is collected for conversion.
//
// A labeled break or continue is the case that decides the shape of the first
// clause: it names a loop the closure would no longer be inside, so it blocks
// the rewrite as a goto does, and reading that clause as a conjunction instead
// would classify it as an ordinary break and rewrite the site anyway. The
// nested break, the classic for, the type switch and the select each reach a
// statement kind the walk treats apart from the one beside it.
func TestBodyControlFlow_ClassifiesBranches(t *testing.T) {
	for _, tc := range []struct {
		name      string
		body      string
		reason    string
		continues int
	}{
		{"bare_continue", "for _, x := range xs { if x == 0 { continue }; t.Error(x) }", "", 1},
		{"continue_in_switch", "for _, x := range xs { switch x { case 0: continue }; t.Error(x) }", "", 1},
		{"nested_loop_continue", "for _, x := range xs { for range 2 { continue }; t.Error(x) }", "", 0},
		{"bare_break", "for _, x := range xs { if x == 0 { break }; t.Error(x) }", "break", 0},
		{"break_in_switch_is_fine", "for _, x := range xs { switch x { case 0: break }; t.Error(x) }", "", 0},
		{"goto", "for _, x := range xs { if x == 0 { goto done }; t.Error(x); done: }", "goto", 0},
		{"closure_is_opaque", "for _, x := range xs { f := func() { for { break } }; f(); t.Error(x) }", "", 0},
		{"labeled_break", "outer: for _, x := range xs { if x == 0 { break outer }; t.Error(x) }", "goto", 0},
		{"labeled_continue", "outer: for _, x := range xs { if x == 0 { continue outer }; t.Error(x) }", "goto", 0},
		{"nested_loop_break", "for _, x := range xs { for range 2 { break }; t.Error(x) }", "", 0},
		{"nested_classic_for", "for _, x := range xs { for i := 0; i < 2; i++ { continue }; t.Error(x) }", "", 0},
		{"continue_in_type_switch", "for _, x := range xs { switch any(x).(type) { default: continue }; t.Error(x) }", "", 1},
		{"continue_in_select", "for _, x := range xs { select { default: continue }; t.Error(x) }", "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "package p\nimport \"testing\"\nfunc TestX(t *testing.T) { xs := []int{1, 2}; " + tc.body + " }\n"
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "x_test.go", src, 0)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			var loop *ast.RangeStmt
			ast.Inspect(file, func(n ast.Node) bool {
				if rs, ok := n.(*ast.RangeStmt); ok && loop == nil {
					loop = rs
				}
				return loop == nil
			})
			reason, continues := bodyControlFlow(loop.Body)
			if reason != tc.reason {
				t.Errorf("reason = %q, want %q", reason, tc.reason)
			}
			if len(continues) != tc.continues {
				t.Errorf("continues = %d, want %d", len(continues), tc.continues)
			}
		})
	}
}

// fixtureShapes exercises the table shapes the first fixture leaves out: a
// table bound to a local variable, a struct type declared in the file (named
// after its label field), a declared non-struct element type, an undeclared
// element type, a map with a non-string key, a blank map key, a blank slice
// element, a blank struct value, a helper that receives t, a label in the
// body, and a ranged expression that is not a table literal at all.
const fixtureShapes = `package fixture

import "testing"

type step struct {
	label string
	in    string
}

type name string

func check(t *testing.T, s string) {
	if s == "" {
		t.Fatal("empty")
	}
}

func TestShapes(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{{"one", "a"}, {"two", "b"}}
	for _, tc := range cases { // named table: field:name
		if tc.in == "" {
			t.Errorf("%s", tc.name)
		}
	}

	for _, s := range []step{{"a", "1"}, {"b", "2"}} { // declared struct: field:label
		if s.in == "" {
			t.Error(s.label)
		}
	}

	for _, n := range []name{"a", "b"} { // declared non-struct type: needs-name
		if n == "" {
			t.Error(n)
		}
	}

	for _, u := range []undeclared{{}, {}} { // undeclared type: needs-name
		t.Error(u)
	}

	for k := range map[int]string{1: "a", 2: "b"} { // non-string key: needs-name
		t.Error(k)
	}

	for _, v := range map[string]string{"a": "1", "b": "2"} { // blank key: blank-var
		t.Error(v)
	}

	for range []string{"a", "b"} { // blank element: blank-var
		t.Error("x")
	}

	for range []struct{ name string }{{"a"}, {"b"}} { // blank struct value: blank-var
		t.Error("x")
	}

	for _, s := range []string{"a", "b"} { // helper receives t: element
		check(t, s)
	}

	for _, s := range []string{"a", "b"} { // label: goto
	again:
		t.Error(s)
	}

	var holder struct{ cases []string }
	holder.cases = []string{"a", "b"}
	p := struct{ x, y int }{1, 2}
	_ = p
	for _, s := range holder.cases { // unresolved table: not a site
		t.Error(s)
	}
}
`

// cleanSource is a test file whose only case loop already runs under t.Run.
const cleanSource = `package fixture

import "testing"

func TestClean(t *testing.T) {
	for _, want := range []string{"a", "b"} {
		t.Run(want, func(t *testing.T) {
			if want == "" {
				t.Fatal("empty")
			}
		})
	}
}
`

// fixtureCorners exercises the shapes the two fixtures above leave out: a
// declaration with no body, a Run call on something that is not a package
// identifier, a pointer element type, a body whose three calls are the ones
// the assertion rule has to tell apart, a map loop with no key variable, a
// slice loop whose element variable is blank, a struct whose name field is not
// a string, a struct where a name outranks the desc beside it, and a loop that
// follows a synctest bubble instead of sitting inside it.
//
// The `loose` assignment gives more values than it has variables, which no
// compiler accepts and go/parser does, because the sweep parses the files it
// walks and never type-checks them: it is the only way a table literal reaches
// the walk at a position no variable is bound to, and the walk has to leave
// such a literal alone rather than index past the left-hand side.
const fixtureCorners = `package fixture

import (
	"testing"
	"testing/synctest"
)

type step struct {
	label string
	in    string
}

func TestBodyless(t *testing.T)

func TestCorners(t *testing.T) {
	suite.runner.Run("a Run that is not a bubble")

	for _, p := range []*step{{"a", "1"}, {"b", "2"}} { // pointer element
		t.Error(p)
	}

	loose := 1, []string{"x", "y"}
	for _, s := range loose { // more values than variables: binds nothing
		t.Error(s)
	}

	for _, s := range []string{"a", "b"} { // three calls, one assertion
		holder.sink.Printf(s)
		t.Logf("%s", s)
		tb.Errorf("%s", s)
	}

	for range map[string]string{"a": "1", "b": "2"} { // no key variable
		t.Error("x")
	}

	for i, _ := range []string{"a", "b"} { // blank element variable
		t.Error(i)
	}

	for _, c := range []struct {
		name int
		in   string
	}{{1, "a"}, {2, "b"}} { // name is not a string
		t.Error(c.in)
	}

	for _, c := range []struct {
		desc string
		name string
		in   string
	}{{"d1", "n1", "a"}, {"d2", "n2", "b"}} { // name outranks desc
		t.Error(c.in)
	}

	synctest.Test(t, func(t *testing.T) {
		for _, s := range []string{"a", "b"} {
			t.Error(s)
		}
	})

	for _, s := range []string{"c", "d"} { // after the bubble, not inside it
		t.Error(s)
	}
}
`

// fixtureDeclared is a file that passes the gate and still fills both of the
// lists a finding can be filed under, with two declared-sequential loops
// against one synctest loop: the counts differ on purpose, because equal ones
// cannot tell the two lists apart.
const fixtureDeclared = `package fixture

import (
	"testing"
	"testing/synctest"
)

func TestDeclared(t *testing.T) {
	// sequential: the second step reads what the first wrote
	for _, s := range []string{"a", "b"} {
		if s == "" {
			t.Fatal("empty")
		}
	}

	for _, s := range []string{"c", "d"} { // sequential: likewise
		if s == "" {
			t.Fatal("empty")
		}
	}

	synctest.Test(t, func(t *testing.T) {
		for _, s := range []string{"e", "f"} {
			if s == "" {
				t.Fatal("empty")
			}
		}
	})
}
`

// writeFile writes src under dir at rel, creating parents, and returns the path.
func writeFile(t *testing.T, dir, rel, src string) string {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
	return path
}

// TestScan_TableShapes_ClassifiesEachRewrite verifies the shape fixture: the
// named table and the declared struct are fixable through their name fields,
// the helper call that receives t is a fixable element site, a label blocks
// the rewrite, and the non-string key, blank variables, undeclared and
// non-struct element types are reported as sites that need a hand-written
// name; the ranged field expression is not a table and is not a site.
func TestScan_TableShapes_ClassifiesEachRewrite(t *testing.T) {
	path := writeFixture(t, fixtureShapes)
	report, err := scan([]string{filepath.Dir(path)})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	byFix := map[string]int{}
	tables := map[string]int{}
	for _, f := range report.Findings {
		byFix[f.Fix]++
		tables[f.Table]++
		if f.Test != "TestShapes" {
			t.Errorf("finding at line %d attributed to %q, want TestShapes", f.Line, f.Test)
		}
	}
	cases := []struct {
		name string
		got  int
		want int
	}{
		{"field_name", byFix["field:name"], 1},
		{"field_label", byFix["field:label"], 1},
		{"element", byFix["element"], 1},
		{"goto", byFix["goto"], 1},
		{"needs_name", byFix["needs-name"], 3},
		{"blank_var", byFix["blank-var"], 3},
		{"named_tables", tables["named"], 1},
		{"inline_tables", tables["inline"], 9},
		{"sites", report.Summary.Sites, 10},
		{"fixable", report.Summary.Fixable, 3},
		{"compliant", report.Summary.Compliant, 0},
		{"files", report.Summary.Files, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("%s = %d, want %d (findings %+v)", tc.name, tc.got, tc.want, report.Findings)
			}
		})
	}
}

// TestScan_TwoFiles_OrdersFindingsByFileThenLine verifies the work list is
// sorted by file and then by line, so a diff of two runs is stable.
func TestScan_TwoFiles_OrdersFindingsByFileThenLine(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "b_test.go", fixtureShapes)
	writeFile(t, dir, "a_test.go", fixtureSource)
	report, err := scan([]string{dir})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(report.Findings) != 15 || report.Summary.Files != 2 {
		t.Fatalf("findings = %d across %d files, want 15 across 2", len(report.Findings), report.Summary.Files)
	}
	for i := 1; i < len(report.Findings); i++ {
		prev, cur := report.Findings[i-1], report.Findings[i]
		if prev.File > cur.File || (prev.File == cur.File && prev.Line >= cur.Line) {
			t.Errorf("findings out of order: %s:%d before %s:%d", prev.File, prev.Line, cur.File, cur.Line)
		}
	}
	if !strings.HasSuffix(report.Findings[0].File, "a_test.go") || !strings.HasSuffix(report.Findings[14].File, "b_test.go") {
		t.Errorf("findings span %s .. %s, want a_test.go first and b_test.go last", report.Findings[0].File, report.Findings[14].File)
	}
}

// TestScan_Failures_ReturnErrors verifies a directory that cannot be walked
// and a test file that does not parse both abort the scan with an error
// rather than a partial report.
func TestScan_Failures_ReturnErrors(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(t *testing.T) string
		wantErr string
	}{
		{
			name: "missing_directory",
			setup: func(t *testing.T) string {
				t.Helper()
				return filepath.Join(t.TempDir(), "absent")
			},
			wantErr: "absent",
		},
		{
			name: "unparsable_test_file",
			setup: func(t *testing.T) string {
				t.Helper()
				dir := t.TempDir()
				writeFile(t, dir, "broken_test.go", "package fixture\n\nfunc TestBroken(t *testing.T) {\n")
				return dir
			},
			wantErr: "parse",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := scan([]string{tc.setup(t)})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("scan error = %v, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

// TestScan_SkippedDirectories_AreNeverEntered verifies node_modules, dist and
// dot-directories are pruned from the walk and non-test Go files are
// ignored, so vendored or generated trees cannot add sites.
func TestScan_SkippedDirectories_AreNeverEntered(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "node_modules/pkg/x_test.go", fixtureSource)
	writeFile(t, dir, "dist/y_test.go", fixtureSource)
	writeFile(t, dir, ".hidden/z_test.go", fixtureSource)
	writeFile(t, dir, "helper.go", fixtureSource)
	writeFile(t, dir, "sub/real_test.go", cleanSource)
	report, err := scan([]string{dir})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if report.Summary.Sites != 0 || report.Summary.Compliant != 1 || report.Summary.Files != 1 {
		t.Errorf("summary = %+v, want only the compliant loop of sub/real_test.go", report.Summary)
	}
}

// TestScan_PrunedTrees_AreNotAudited verifies that the shared walk keeps this
// auditor out of the trees nobody holds to the convention: a vendored one, a
// build output, a tool's own fixtures and a dot directory each carry a
// non-compliant loop and none of them is reported.
func TestScan_PrunedTrees_AreNotAudited(t *testing.T) {
	dir := t.TempDir()
	// sequential: setup steps building one tree, asserted by the scan below
	for _, rel := range []string{
		"node_modules/vendored_test.go",
		"dist/built_test.go",
		"testdata/fixture_test.go",
		".cache/hidden_test.go",
	} {
		writeFile(t, dir, rel, fixtureSource)
	}
	writeFile(t, dir, "real_test.go", fixtureSource)

	report, err := scan([]string{dir})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if report.Summary.Files != 1 {
		t.Fatalf("summary.Files = %d, want only real_test.go: %+v", report.Summary.Files, report.Findings)
	}
	for _, f := range report.Findings {
		if filepath.Base(f.File) != "real_test.go" {
			t.Errorf("finding in %q, want only real_test.go", f.File)
		}
	}
}

// TestFixFile_TableShapes_RewritesOnlyTheNamedSites verifies -fix on the
// shape fixture wraps the three unambiguous loops and nothing else: the
// named table gets its name field, the declared struct its label, the helper
// site its element, and the result parses and rescans as three compliant
// loops beside the seven remaining sites.
func TestFixFile_TableShapes_RewritesOnlyTheNamedSites(t *testing.T) {
	path := writeFixture(t, fixtureShapes)
	n, err := fixFile(path)
	if err != nil {
		t.Fatalf("fixFile: %v", err)
	}
	if n != 3 {
		t.Fatalf("fixFile rewrote %d site(s), want 3", n)
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	got := string(src)
	for _, want := range []string{
		"t.Run(tc.name, func(t *testing.T) {",
		"t.Run(s.label, func(t *testing.T) {",
		"t.Run(s, func(t *testing.T) { // helper receives t: element\n\t\t\tcheck(t, s)",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("rewritten fixture lacks %q:\n%s", want, got)
			}
		})
	}
	report, err := scan([]string{filepath.Dir(path)})
	if err != nil {
		t.Fatalf("rescan: %v", err)
	}
	if report.Summary.Sites != 7 || report.Summary.Fixable != 0 || report.Summary.Compliant != 3 {
		t.Errorf("after fix, summary = %+v, want 7 sites, none fixable, 3 compliant", report.Summary)
	}
}

// TestFixFile_Failures_ReturnErrors verifies a missing file and a file that
// does not parse are reported instead of being rewritten.
func TestFixFile_Failures_ReturnErrors(t *testing.T) {
	cases := []struct {
		name    string
		path    func(t *testing.T) string
		wantErr string
	}{
		{
			name: "missing_file",
			path: func(t *testing.T) string {
				t.Helper()
				return filepath.Join(t.TempDir(), "absent_test.go")
			},
			wantErr: "absent_test.go",
		},
		{
			name: "unparsable_file",
			path: func(t *testing.T) string {
				t.Helper()
				return writeFile(t, t.TempDir(), "broken_test.go", "package fixture\n\nfunc TestBroken(t *testing.T) {\n")
			},
			wantErr: "parse",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n, err := fixFile(tc.path(t))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("fixFile error = %v, want it to mention %q", err, tc.wantErr)
			}
			if n != 0 {
				t.Errorf("fixFile counted %d rewrite(s) on failure, want 0", n)
			}
		})
	}
}

// TestFixFile_UnprovokableFailures_ReturnErrors verifies the two failures no
// input can produce, since a rewrite only wraps a loop body in a call and the
// file written back is the one just read: a formatter that rejects the
// rewritten source, and a write that is refused. Both leave the rewrite
// uncounted so -fix reports nothing it did not do.
func TestFixFile_UnprovokableFailures_ReturnErrors(t *testing.T) {
	cases := []struct {
		name    string
		install func(t *testing.T)
		wantErr string
	}{
		{
			name: "rewritten source does not parse",
			install: func(t *testing.T) {
				t.Helper()
				original := formatSource
				formatSource = func([]byte) ([]byte, error) { return nil, errSeam }
				t.Cleanup(func() { formatSource = original })
			},
			wantErr: "rewritten source does not parse",
		},
		{
			name: "write is refused",
			install: func(t *testing.T) {
				t.Helper()
				original := writeSource
				writeSource = func(string, []byte, os.FileMode) error { return errSeam }
				t.Cleanup(func() { writeSource = original })
			},
			wantErr: errSeam.Error(),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeFixture(t, fixtureSource)
			tc.install(t)

			n, err := fixFile(path)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("fixFile error = %v, want it to mention %q", err, tc.wantErr)
			}
			if n != 0 {
				t.Errorf("fixFile counted %d rewrite(s) on failure, want 0", n)
			}
		})
	}
}

// TestRun_UnencodableReport_ExitsTwo verifies the exit code for an encoder
// that refuses the work list, and that no half-written file is left behind. A
// Report is strings and counts, so the seam stands in for the encoder.
func TestRun_UnencodableReport_ExitsTwo(t *testing.T) {
	dir := filepath.Dir(writeFixture(t, cleanSource))
	path := filepath.Join(dir, "work.json")
	original := marshalReport
	marshalReport = func(any, string, string) ([]byte, error) { return nil, errSeam }
	t.Cleanup(func() { marshalReport = original })

	var stdout, stderr strings.Builder
	if got := run([]string{"-json", path, dir}, &stdout, &stderr); got != 2 {
		t.Errorf("run = %d, want 2", got)
	}
	if !strings.Contains(stderr.String(), "marshal: "+errSeam.Error()) {
		t.Errorf("stderr = %q, want the marshal failure", stderr.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("os.Stat(%s) error = %v, want the file not to exist", path, err)
	}
}

// errSeam is the failure the marshal, format and write seams report.
var errSeam = errors.New("seam refused")

// TestSubtestName_UnadmittedTableType_NeedsAName verifies the answer for a
// literal that is neither a map nor an array. tableLiteral admits only those
// two today, so no source reaches this; the call is made directly, because a
// third shape admitted later must report that it has no name to derive rather
// than name a case after nothing.
func TestSubtestName_UnadmittedTableType_NeedsAName(t *testing.T) {
	lit := &ast.CompositeLit{Type: ast.NewIdent("cases")}

	expr, fix := subtestName(&ast.RangeStmt{}, lit, &ast.File{})
	if expr != "" || fix != fixNeedsName {
		t.Errorf("subtestName() = (%q, %q), want (%q, %q)", expr, fix, "", fixNeedsName)
	}
}

// TestFixAll_Trees_RewritesTestFilesOutsideSkippedDirs verifies the fix walk
// rewrites every test file it reaches, leaves non-test files and the pruned
// directories untouched, and fails on a directory it cannot walk.
func TestFixAll_Trees_RewritesTestFilesOutsideSkippedDirs(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "dist/skipped_test.go", fixtureSource)
	writeFile(t, dir, "helper.go", fixtureSource)
	writeFile(t, dir, "sub/real_test.go", fixtureSource)
	writeFile(t, dir, "sub/clean_test.go", cleanSource)

	n, err := fixAll([]string{dir})
	if err != nil {
		t.Fatalf("fixAll: %v", err)
	}
	if n != 3 {
		t.Errorf("fixAll rewrote %d site(s), want the 3 of sub/real_test.go", n)
	}
	for _, untouched := range []string{"dist/skipped_test.go", "helper.go"} {
		t.Run(untouched, func(t *testing.T) {
			src, readErr := os.ReadFile(filepath.Join(dir, filepath.FromSlash(untouched)))
			if readErr != nil {
				t.Fatalf("read: %v", readErr)
			}
			if string(src) != fixtureSource {
				t.Errorf("%s was rewritten; the fix walk must not enter it", untouched)
			}
		})
	}

	if _, missingErr := fixAll([]string{filepath.Join(dir, "absent")}); missingErr == nil {
		t.Error("fixAll on a missing directory returned nil error")
	}
}

// TestBodyControlFlow_Label_BlocksTheRewrite verifies a labeled statement
// in the body, even without a goto, is reported as a blocker: the closure
// cannot carry a label the loop's other statements may target.
func TestBodyControlFlow_Label_BlocksTheRewrite(t *testing.T) {
	src := "package p\nimport \"testing\"\nfunc TestX(t *testing.T) { xs := []int{1, 2}; for _, x := range xs {\nagain:\n t.Error(x) } }\n"
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "x_test.go", src, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var loop *ast.RangeStmt
	ast.Inspect(file, func(n ast.Node) bool {
		if rs, ok := n.(*ast.RangeStmt); ok && loop == nil {
			loop = rs
		}
		return loop == nil
	})
	reason, continues := bodyControlFlow(loop.Body)
	if reason != "goto" || len(continues) != 0 {
		t.Errorf("bodyControlFlow = (%q, %d continues), want (goto, 0)", reason, len(continues))
	}
}

// TestPrintHuman_Findings_ListsFilesThenSummary verifies the human report
// prints one padded row per file, sorted, with its site and fixable counts,
// followed by the summary line.
//
// No two of the six summary counters share a value, because the line prints
// them positionally: with two of them equal, the report reads the same whether
// or not those two are the ones it names.
func TestPrintHuman_Findings_ListsFilesThenSummary(t *testing.T) {
	report := &Report{
		Findings: []Finding{
			{File: "z_test.go", Line: 3, Fix: "needs-name"},
			{File: "a_test.go", Line: 9, Fix: "element"},
			{File: "a_test.go", Line: 4, Fix: "break"},
		},
		Summary: Summary{Sites: 3, Fixable: 1, Sequential: 5, Synctest: 6, Compliant: 4, Files: 2},
	}
	var out strings.Builder
	printHuman(&out, report)
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	want := []string{
		"a_test.go" + strings.Repeat(" ", 63) + " sites=2   fixable=1",
		"z_test.go" + strings.Repeat(" ", 63) + " sites=1   fixable=0",
		"",
		"summary: 3 case loop(s) assert without a subtest (1 fixable by -fix), 5 declared sequential, 6 inside synctest bubbles, 4 compliant, across 2 file(s)",
	}
	if len(lines) != len(want) {
		t.Fatalf("printHuman wrote %d lines, want %d:\n%s", len(lines), len(want), out.String())
	}
	for i, line := range want {
		t.Run(fmt.Sprintf("line_%d", i), func(t *testing.T) {
			if lines[i] != line {
				t.Errorf("line %d = %q, want %q", i, lines[i], line)
			}
		})
	}
}

// TestRun_Flags_DriveExitCodesAndOutput verifies the command's contract from
// the flags in: -check exits 1 with the failure line while sites remain and 0
// with the pass line otherwise, -json writes the work list and names it,
// -fix rewrites before reporting, and a bad flag, an unwalkable directory, an
// unparsable file, a failed rewrite and an unwritable work list exit 2 with
// the cause on stderr; -h prints usage and exits 0.
func TestRun_Flags_DriveExitCodesAndOutput(t *testing.T) {
	cases := []struct {
		name     string
		args     func(t *testing.T) []string
		wantCode int
		wantOut  []string
		wantErr  string
	}{
		{
			name: "check_fails_on_sites",
			args: func(t *testing.T) []string {
				t.Helper()
				return []string{"-check", filepath.Dir(writeFixture(t, fixtureSource))}
			},
			wantCode: 1,
			wantOut:  []string{"sites=5   fixable=3", "check: FAIL. 5 case loop(s) assert without a subtest (1 declared sequential)\n"},
		},
		{
			name: "check_pass_counts_the_declared_loops_only",
			args: func(t *testing.T) []string {
				t.Helper()
				return []string{"-check", filepath.Dir(writeFixture(t, fixtureDeclared))}
			},
			wantCode: 0,
			wantOut: []string{
				"summary: 0 case loop(s) assert without a subtest (0 fixable by -fix), 2 declared sequential, 1 inside synctest bubbles",
				"check: PASS. Every case loop runs its cases under t.Run (2 declared sequential)\n",
			},
		},
		{
			name: "check_passes_on_clean_tree",
			args: func(t *testing.T) []string {
				t.Helper()
				return []string{"-check", filepath.Dir(writeFixture(t, cleanSource))}
			},
			wantCode: 0,
			wantOut:  []string{"summary: 0 case loop(s)", "check: PASS. Every case loop runs its cases under t.Run (0 declared sequential)\n"},
		},
		{
			name: "json_writes_the_work_list",
			args: func(t *testing.T) []string {
				t.Helper()
				dir := filepath.Dir(writeFixture(t, fixtureSource))
				return []string{"-json", filepath.Join(dir, "work.json"), dir}
			},
			wantCode: 0,
			wantOut:  []string{"work list written to "},
		},
		{
			name: "json_to_a_directory_fails",
			args: func(t *testing.T) []string {
				t.Helper()
				dir := filepath.Dir(writeFixture(t, cleanSource))
				return []string{"-json", dir, dir}
			},
			wantCode: 2,
			wantErr:  "audit_test_subtests: write ",
		},
		{
			name: "fix_then_check_reports_the_rest",
			args: func(t *testing.T) []string {
				t.Helper()
				return []string{"-fix", "-check", filepath.Dir(writeFixture(t, fixtureSource))}
			},
			wantCode: 1,
			wantOut:  []string{"fix: rewrote 3 site(s)\n", "check: FAIL. 2 case loop(s) assert without a subtest (1 declared sequential)\n"},
		},
		{
			name: "fix_on_missing_directory_fails",
			args: func(t *testing.T) []string {
				t.Helper()
				return []string{"-fix", filepath.Join(t.TempDir(), "absent")}
			},
			wantCode: 2,
			wantErr:  "audit_test_subtests: fix: ",
		},
		{
			name: "scan_of_missing_directory_fails",
			args: func(t *testing.T) []string {
				t.Helper()
				return []string{filepath.Join(t.TempDir(), "absent")}
			},
			wantCode: 2,
			wantErr:  "audit_test_subtests: ",
		},
		{
			name: "unparsable_file_fails",
			args: func(t *testing.T) []string {
				t.Helper()
				return []string{filepath.Dir(writeFile(t, t.TempDir(), "broken_test.go", "package fixture\n\nfunc TestBroken(t *testing.T) {\n"))}
			},
			wantCode: 2,
			wantErr:  "parse",
		},
		{
			name:     "unknown_flag_fails",
			args:     func(_ *testing.T) []string { return []string{"-bogus"} },
			wantCode: 2,
			wantErr:  "flag provided but not defined: -bogus",
		},
		{
			name:     "help_exits_zero",
			args:     func(_ *testing.T) []string { return []string{"-h"} },
			wantCode: 0,
			wantErr:  "Usage of audit_test_subtests",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := tc.args(t)
			var out, errOut strings.Builder
			got := run(args, &out, &errOut)
			if got != tc.wantCode {
				t.Errorf("run(%v) = %d, want %d\nstdout:\n%s\nstderr:\n%s", args, got, tc.wantCode, out.String(), errOut.String())
			}
			for _, want := range tc.wantOut {
				if !strings.Contains(out.String(), want) {
					t.Errorf("stdout lacks %q:\n%s", want, out.String())
				}
			}
			if !strings.Contains(errOut.String(), tc.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", errOut.String(), tc.wantErr)
			}
			if tc.wantErr == "" && errOut.Len() != 0 {
				t.Errorf("stderr should stay empty, got %q", errOut.String())
			}
		})
	}
}

// TestRun_JSONWorkList_DecodesToTheReport verifies the -json file is the
// report itself: it decodes back into the same findings and summary the
// scan produced, terminated by a newline.
func TestRun_JSONWorkList_DecodesToTheReport(t *testing.T) {
	dir := filepath.Dir(writeFixture(t, fixtureSource))
	path := filepath.Join(dir, "work.json")
	if got := run([]string{"-json", path, dir}, &strings.Builder{}, &strings.Builder{}); got != 0 {
		t.Fatalf("run = %d, want 0", got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read work list: %v", err)
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Error("work list lacks the trailing newline")
	}
	var report Report
	if unmarshalErr := json.Unmarshal(data, &report); unmarshalErr != nil {
		t.Fatalf("work list is not JSON: %v", unmarshalErr)
	}
	if report.Summary.Sites != 5 || len(report.Findings) != 5 || len(report.Sequential) != 1 || len(report.Synctest) != 1 {
		t.Errorf("decoded report = %+v, want the fixture's 5 sites, 1 sequential, 1 synctest", report.Summary)
	}
}

// writeDefaultTrees seeds one compliant test file in each of the three trees
// the sweep scans by default. It lives outside the Test function so the
// fixture loop is setup rather than a case table.
func writeDefaultTrees(t *testing.T, root string) {
	t.Helper()
	for _, sub := range []string{"cmd/x", "internal/y", "test/z"} {
		writeFile(t, root, sub+"/clean_test.go", cleanSource)
	}
}

// TestMain_ExitsWithTheCodeRunDecides verifies that main hands run the command
// line and the process its verdict, which is all make and CI read of it.
func TestMain_ExitsWithTheCodeRunDecides(t *testing.T) {
	previousExit, previousArgs := osExit, os.Args
	t.Cleanup(func() { osExit, os.Args = previousExit, previousArgs })
	root := t.TempDir()
	writeFile(t, root, "a_test.go", fixtureSource)
	for name, tc := range map[string]struct {
		args []string
		want int
	}{
		"a site and no check": {args: []string{root}, want: 0},
		"a site checked":      {args: []string{"-check", root}, want: 1},
	} {
		t.Run(name, func(t *testing.T) {
			got := -1
			osExit = func(code int) { got = code }
			os.Args = append([]string{"audit_test_subtests"}, tc.args...)
			main()
			if got != tc.want {
				t.Errorf("main() exited %d, want %d", got, tc.want)
			}
		})
	}
}

// TestRun_NoDirectories_ScansTheModuleDefaults verifies that with no
// directory argument the sweep covers ./cmd, ./internal and ./test relative
// to the working directory, which is how the Makefile invokes it.
func TestRun_NoDirectories_ScansTheModuleDefaults(t *testing.T) {
	root := t.TempDir()
	writeDefaultTrees(t, root)
	writeFile(t, root, "docs/ignored_test.go", fixtureSource)
	t.Chdir(root)

	var out, errOut strings.Builder
	if got := run([]string{"-check"}, &out, &errOut); got != 0 {
		t.Fatalf("run(-check) = %d, want 0\nstdout:\n%s\nstderr:\n%s", got, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "3 compliant, across 3 file(s)") {
		t.Errorf("stdout = %q, want the three default trees scanned and docs/ left alone", out.String())
	}
}

// TestScan_Corners_ClassifiesTheRemainingShapes verifies the shapes the two
// earlier fixtures leave out. A pointer element type and a struct whose name
// field is not a string both leave the name to be written by hand; a name
// field outranks the desc declared before it; a map loop with no key variable
// and a slice loop with a blank element variable are blank-var; a table
// literal no assignment binds is not a site at all; and a loop that follows a
// synctest bubble is a site of its own rather than part of the bubble, which
// only a loop positioned after one can show.
func TestScan_Corners_ClassifiesTheRemainingShapes(t *testing.T) {
	path := writeFixture(t, fixtureCorners)
	report, err := scan([]string{filepath.Dir(path)})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	byLine := map[int]string{}
	for _, f := range report.Findings {
		byLine[f.Line] = f.Fix
	}
	for _, tc := range []struct {
		name string
		line int
		fix  string
	}{
		{"pointer_element", 18, fixNeedsName},
		{"three_call_body", 27, fixElement},
		{"map_without_a_key_variable", 33, fixBlankVar},
		{"blank_element_variable", 37, fixBlankVar},
		{"name_field_is_not_a_string", 41, fixNeedsName},
		{"name_outranks_desc", 48, fixFieldPrefix + "name"},
		{"loop_after_the_bubble", 62, fixElement},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if byLine[tc.line] != tc.fix {
				t.Errorf("finding at line %d: Fix = %q, want %q (findings %+v)", tc.line, byLine[tc.line], tc.fix, report.Findings)
			}
		})
	}
	for _, tc := range []struct {
		name string
		got  int
		want int
	}{
		{"sites", report.Summary.Sites, 7},
		{"fixable", report.Summary.Fixable, 3},
		{"sequential", report.Summary.Sequential, 0},
		{"synctest", report.Summary.Synctest, 1},
		{"compliant", report.Summary.Compliant, 0},
		{"files", report.Summary.Files, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("summary %s = %d, want %d (findings %+v)", tc.name, tc.got, tc.want, report.Findings)
			}
		})
	}
	if len(report.Synctest) != 1 || report.Synctest[0].Line != 57 {
		t.Errorf("synctest list = %+v, want only the loop at line 57", report.Synctest)
	}
}

// TestScan_DeclaredAndBubbled_KeepsTheTwoListsApart verifies that a declared
// sequential loop and a loop inside a synctest bubble are filed under the list
// each one names, and counted under the counter of that list.
//
// The fixture holds two of the first and one of the second on purpose: with
// one of each, the two lists hold the same number of the same kind of record,
// so a run that filed every loop under the other list would report exactly
// what a correct one does.
func TestScan_DeclaredAndBubbled_KeepsTheTwoListsApart(t *testing.T) {
	path := writeFixture(t, fixtureDeclared)
	report, err := scan([]string{filepath.Dir(path)})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(report.Findings) != 0 {
		t.Fatalf("findings = %+v, want none: every loop is declared or bubbled", report.Findings)
	}
	if len(report.Sequential) != 2 || report.Sequential[0].Line != 10 || report.Sequential[1].Line != 16 {
		t.Errorf("sequential list = %+v, want the loops at lines 10 and 16", report.Sequential)
	}
	if len(report.Synctest) != 1 || report.Synctest[0].Line != 23 {
		t.Errorf("synctest list = %+v, want only the loop at line 23", report.Synctest)
	}
	if report.Summary.Sequential != 2 || report.Summary.Synctest != 1 {
		t.Errorf("summary = %+v, want 2 sequential and 1 synctest", report.Summary)
	}
}

// TestFixFile_DeclaredAndBubbled_AreLeftAsWritten verifies that -fix rewrites
// neither a loop declared sequential nor one inside a synctest bubble, though
// each has the shape it rewrites: a subtest would let the steps be run apart,
// and panics in the bubble.
func TestFixFile_DeclaredAndBubbled_AreLeftAsWritten(t *testing.T) {
	path := writeFixture(t, fixtureDeclared)
	if n, err := fixFile(path); n != 0 || err != nil {
		t.Errorf("fixFile() = %d, %v, want nothing rewritten", n, err)
	}
	if src, err := os.ReadFile(path); err != nil || string(src) != fixtureDeclared {
		t.Errorf("the file reads (%v):\n%s\nwant it as it was", err, src)
	}
}

// TestScan_SynctestRun_IsABubbleToo verifies that a loop inside synctest.Run,
// the older spelling of synctest.Test, is filed as a bubble's, and that one
// inside another function of the package is not.
func TestScan_SynctestRun_IsABubbleToo(t *testing.T) {
	path := writeFixture(t, `package fixture

import (
	"testing"
	"testing/synctest"
)

func TestBubble(t *testing.T) {
	synctest.Run(func() {
		for _, s := range []string{"a", "b"} {
			t.Error(s)
		}
	})
	synctest.Other(func() {
		for _, s := range []string{"c", "d"} {
			t.Error(s)
		}
	})
}
`)
	report, err := scan([]string{filepath.Dir(path)})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(report.Synctest) != 1 || report.Synctest[0].Line != 10 || len(report.Findings) != 1 || report.Findings[0].Line != 15 {
		t.Errorf("synctest = %+v, findings = %+v, want the loops at lines 10 and 15", report.Synctest, report.Findings)
	}
}

// TestSortFindings_UnsortedInput_OrdersByFileThenLine verifies the work list's
// two sort keys and their order: the file decides, and the line decides only
// between findings of one file. A run whose findings already arrive in order
// asks the comparator nothing it can get wrong, so the input here is one no
// walk produces.
func TestSortFindings_UnsortedInput_OrdersByFileThenLine(t *testing.T) {
	findings := []Finding{
		{File: "b_test.go", Line: 2},
		{File: "b_test.go", Line: 1},
		{File: "a_test.go", Line: 9},
	}
	sortFindings(findings)
	for i, want := range []Finding{
		{File: "a_test.go", Line: 9},
		{File: "b_test.go", Line: 1},
		{File: "b_test.go", Line: 2},
	} {
		t.Run(fmt.Sprintf("position_%d", i), func(t *testing.T) {
			if findings[i] != want {
				t.Errorf("findings[%d] = %+v, want %+v (whole list %+v)", i, findings[i], want, findings)
			}
		})
	}
}

// fixtureEnv holds the loops of an e2e scenario, which fail through an Env of
// the harness rather than through t: the Env harness.New answers and the one a
// literal is handed, under names of their own, and three that are no site.
const fixtureEnv = `package fixture

func TestScenario(t *testing.T) {
	e, other := harness.New(t), 1
	holder.env = harness.New(t); seen := other.New(t)
	seen = pkg.harness.New(t); spare := harness.Named(t)
	for _, want := range []string{"a", "b"} { // through the Env's T
		e.T.Errorf("missing %q", want)
	}
	harness.SurfacesWith(e, func(inner *harness.Env, on *harness.Session, n *int, name string) {
		for _, want := range []string{"a", "b"} { // the literal's Env handed on
			require(inner, want)
		}
		for _, want := range []string{"a", "b"} { // its T handed on
			require(want, inner.T)
		}
		for _, want := range []string{"a", "b"} { // compliant
			inner.Run(want, func(e *harness.Env) { require(e, want) })
		}
	})
	for _, want := range []string{"a", "b"} { // records nothing
		e.T.Logf("%s of %d", want, other)
		record(want, e.Ctx, other, seen.T, spare, holder.env.T)
	}
	for _, e := range []string{"a", "b"} { // a case under the Env's own name
		fmt.Println(e)
	}
	for _, want := range []string{"a", "b"} { // a local under it, then the Env
		if e := strings.ToUpper(want); e == want {
			fmt.Println(e)
		}
	}
	for _, want := range []string{"a", "b"} { // the Env, then a local under it
		require(e, want)
		e := strings.ToUpper(want)
		fmt.Println(e)
	}
	// sequential: each step builds on the last
	for _, step := range []string{"a", "b"} {
		require(e, step)
	}
}
`

// TestScan_LoopsFailingThroughAnEnv_AreFindings verifies that a case loop of
// an e2e scenario is a site when it fails through a harness Env, by whatever
// name the function gives it, that another variable under that name is not
// taken for the Env, and that -fix leaves such a site to a hand rewrite, since
// its subtest is the Env's own Run.
func TestScan_LoopsFailingThroughAnEnv_AreFindings(t *testing.T) {
	path := writeFixture(t, fixtureEnv)
	if rewritten, err := fixFile(path); err != nil || rewritten != 0 {
		t.Errorf("fixFile() = %d, %v, want nothing rewritten", rewritten, err)
	}
	report, err := scan([]string{filepath.Dir(path)})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	var got []string
	for _, f := range report.Findings {
		got = append(got, fmt.Sprintf("%d %s", f.Line, f.Fix))
	}
	if want := "7 env, 11 env, 14 env, 33 env"; strings.Join(got, ", ") != want {
		t.Errorf("findings = %q, want %q", got, want)
	}
	if report.Summary.Compliant != 1 || report.Summary.Sequential != 1 || report.Summary.Fixable != 0 {
		t.Errorf("summary = %+v, want one compliant loop, one declared and none fixable", report.Summary)
	}
}

// TestScan_EnvDeclaredInASiblingFile_IsAFinding verifies that a case loop
// failing through an Env whose variable another file of the package declares is
// a site, and that a local variable under that name is still told apart.
func TestScan_EnvDeclaredInASiblingFile_IsAFinding(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "setup_test.go", "package fixture\n\nvar e *harness.Env\n")
	writeFile(t, dir, "scenario_test.go", `package fixture

func TestScenario(t *testing.T) {
	e = harness.New(t)
	for _, want := range []string{"a", "b"} { // the package's Env
		require(e, want)
	}
	for _, want := range []string{"a", "b"} { // a local under its name
		e := strings.ToUpper(want)
		fmt.Println(e)
	}
}
`)
	report, err := scan([]string{dir})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(report.Findings) != 1 || report.Findings[0].Line != 5 || report.Findings[0].Fix != fixEnv {
		t.Errorf("findings = %+v, want only the loop at line 5, as %s", report.Findings, fixEnv)
	}
}

// assertingBody parses stmt as the body of a case loop and returns what
// asserts makes of it.
func assertingBody(t *testing.T, stmt string) bool {
	t.Helper()
	src := "package p\nimport \"testing\"\nfunc TestX(t *testing.T) { for _, x := range []int{1, 2} { " + stmt + " } }\n"
	file, err := parser.ParseFile(token.NewFileSet(), "x_test.go", src, 0)
	if err != nil {
		t.Fatalf("parse %q: %v", stmt, err)
	}
	var loop *ast.RangeStmt
	ast.Inspect(file, func(n ast.Node) bool {
		if rs, ok := n.(*ast.RangeStmt); ok && loop == nil {
			loop = rs
		}
		return loop == nil
	})
	return asserts(loop.Body)
}

// TestAsserts_LoopBodies_RecogniseEveryFailingCall verifies which bodies make a
// loop a site: every method that records a failure counts, a call that hands t
// to a helper counts because the helper may fail the test, and a t method that
// records nothing does not. A name missing from the table would make every
// loop that fails only through it invisible to the gate, which no other test
// here would notice.
func TestAsserts_LoopBodies_RecogniseEveryFailingCall(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{
		{"Error", "t.Error(x)", true},
		{"Errorf", `t.Errorf("%v", x)`, true},
		{"Fatal", "t.Fatal(x)", true},
		{"Fatalf", `t.Fatalf("%v", x)`, true},
		{"Fail", "t.Fail()", true},
		{"FailNow", "t.FailNow()", true},
		{"helper_handed_t", "check(t, x)", true},
		{"tb_receiver", `tb.Errorf("%v", x)`, true},
		{"log_records_nothing", `t.Logf("%v", x)`, false},
		{"selector_on_a_selector", "holder.sink.Printf(x)", false},
		{"no_call_at_all", "_ = x", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := assertingBody(t, tc.body); got != tc.want {
				t.Errorf("asserts(%q) = %v, want %v", tc.body, got, tc.want)
			}
		})
	}
}
