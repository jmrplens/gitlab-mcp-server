// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

// runUndecided runs the audit over twiceFixture, whose document names a
// pipeline and leaves startedAt out, with undecided.
func runUndecided(t *testing.T, undecided []string, declarations []sentDeclaration) (status int, out, errOut string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	status = run(auditRun{
		dir:          fixtureModule(t, map[string]string{"sent": twiceFixture}),
		patterns:     []string{"./..."},
		schemaPath:   schemaFile(t, sentSchema),
		declarations: declarations,
		undecided:    undecided,
	}, &stdout, &stderr)
	return status, stdout.String(), stderr.String()
}

// TestRun_FieldNobodyDeclared_FailsUnlessThePackageIsUndecided verifies which
// packages the gate holds: every one the undecided list does not name, whether
// or not -report asked for the list, and none when there is no such list.
func TestRun_FieldNobodyDeclared_FailsUnlessThePackageIsUndecided(t *testing.T) {
	const field = "sent_declarations.go: fixture/sent.Pipeline.startedAt (Time) is offered to first at sent/sent.go:"
	for _, tt := range []struct {
		name      string
		undecided []string
		status    int
		wantErr   []string
	}{
		{"no list", nil, 0, nil},
		{"a package the list names", []string{"fixture/sent"}, 0, nil},
		{"an empty list", []string{}, 1, []string{field, "neither read nor declared ("}},
		{"a list naming another package", []string{"fixture/other"}, 1, []string{
			field, "neither read nor declared (",
			"sent_declarations.go: fixture/other is listed as holding fields nobody has decided about",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			status, out, errOut := runUndecided(t, tt.undecided, nil)
			if status != tt.status {
				t.Fatalf("run() = %d, want %d; stdout:\n%s\nstderr:\n%s", status, tt.status, out, errOut)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(errOut, want) {
					t.Errorf("stderr lacks %q:\n%s", want, errOut)
				}
			}
			if tt.status == 0 && errOut != "" {
				t.Errorf("a run that passes wrote to stderr:\n%s", errOut)
			}
		})
	}
}

// TestRun_EveryFieldDeclared_LeavesTheUndecidedLineSpent verifies the way out
// of the list: once declarations answer the package's fields its line fails
// the run, and without the line it passes.
func TestRun_EveryFieldDeclared_LeavesTheUndecidedLineSpent(t *testing.T) {
	declarations := []sentDeclaration{{
		Package: "fixture/sent", SchemaType: "Pipeline", Field: declaredSegment, Category: categoryNotThisResponse,
		Reason: "the pipelines domain publishes a pipeline, and this document names one to say which",
	}}

	status, _, errOut := runUndecided(t, []string{"fixture/sent"}, declarations)
	if want := "fixture/sent is listed as holding fields nobody has decided about"; status != 1 || !strings.Contains(errOut, want) {
		t.Errorf("run() = %d, want 1 and stderr with %q:\n%s", status, want, errOut)
	}
	if strings.Contains(errOut, "neither read nor declared") {
		t.Errorf("a run with every field declared counts one that is not:\n%s", errOut)
	}
	settled, out, passed := runUndecided(t, []string{}, declarations)
	if settled != 0 {
		t.Errorf("run() without the line = %d, want 0; stdout:\n%s\nstderr:\n%s", settled, out, passed)
	}
}

// TestUndecidedSent_NamesNoPackageTwiceAndNoneOfTheSettled holds the committed
// list to the order a reader looks a package up in, and out of the packages
// whose fields are all decided.
func TestUndecidedSent_NamesNoPackageTwiceAndNoneOfTheSettled(t *testing.T) {
	if !slices.IsSorted(undecidedSent) || len(slices.Compact(slices.Clone(undecidedSent))) != len(undecidedSent) {
		t.Errorf("undecidedSent = %v, want it sorted with no package twice", undecidedSent)
	}
	for _, settled := range []string{vulnerabilitiesPackage, securityFindingsPackage, toolutilDir} {
		t.Run(settled, func(t *testing.T) {
			if slices.Contains(undecidedSent, settled) {
				t.Errorf("undecidedSent names %s, which answers every field it is offered", settled)
			}
		})
	}
}
