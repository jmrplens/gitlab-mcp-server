// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"strings"
	"testing"
)

// TestArgumentDeclaration_Covers_AnswersOnlyWhatItNames verifies the match a
// declaration makes: its own package always, then the object, the field and
// the argument, with a star for every argument of a place or for every place.
func TestArgumentDeclaration_Covers_AnswersOnlyWhatItNames(t *testing.T) {
	gap := argumentGap{Package: "p", SchemaType: "Project", Field: "issues", Argument: "search"}
	for _, testCase := range []struct {
		name        string
		declaration argumentDeclaration
		want        bool
	}{
		{"the argument by name", argumentDeclaration{Package: "p", SchemaType: "Project", Field: "issues", Argument: "search"}, true},
		{"every argument of the field", argumentDeclaration{Package: "p", SchemaType: "Project", Field: "issues", Argument: declaredSegment}, true},
		{"every argument of the package", argumentDeclaration{Package: "p", SchemaType: declaredSegment, Argument: declaredSegment}, true},
		{"another package", argumentDeclaration{Package: "q", SchemaType: declaredSegment, Argument: declaredSegment}, false},
		{"another object", argumentDeclaration{Package: "p", SchemaType: "Group", Field: "issues", Argument: "search"}, false},
		{"another field", argumentDeclaration{Package: "p", SchemaType: "Project", Field: "epics", Argument: "search"}, false},
		{"another argument", argumentDeclaration{Package: "p", SchemaType: "Project", Field: "issues", Argument: "state"}, false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := testCase.declaration.covers(gap); got != testCase.want {
				t.Errorf("covers() = %t, want %t", got, testCase.want)
			}
		})
	}
}

// assertArgumentDeclaration fails on an entry whose key has a hole in it,
// whose category is none of categories or whose reason says too little.
func assertArgumentDeclaration(t *testing.T, declaration argumentDeclaration, categories map[string]bool) {
	t.Helper()
	if declaration.SchemaType == "" || declaration.Argument == "" {
		t.Errorf("the declaration leaves part of its key empty: %+v", declaration)
	}
	if !categories[declaration.Category] {
		t.Errorf("category = %q, want one of the %d the tables use", declaration.Category, len(categories))
	}
	if len(declaration.Reason) < 80 {
		t.Errorf("reason = %q, which is too short to judge whether it still holds", declaration.Reason)
	}
}

// TestDeclaredArguments_EveryEntryMeetsTheBarTheTablesSet verifies the two
// committed tables: an entry names its place in full, a package that sends
// documents, a category the tables define and a reason a reviewer can judge,
// and no two share a key.
func TestDeclaredArguments_EveryEntryMeetsTheBarTheTablesSet(t *testing.T) {
	categories := map[string]bool{
		categoryNotThisResponse:    true,
		categoryLookup:             true,
		categoryExperiment:         true,
		categoryPublishedElsewhere: true,
		categoryAffordance:         true,
		categoryNeverSentHere:      true,
		categoryNarrowsNothing:     true,
		categoryOtherWrite:         true,
	}
	service := func(path string) bool {
		return strings.HasPrefix(path, sdkModule+".") && strings.HasSuffix(path, "Service")
	}
	seen := map[string]bool{}
	for _, table := range []struct {
		name    string
		entries []argumentDeclaration
		sender  func(string) bool
	}{
		{"our own documents", declaredArguments(), sendsDocuments},
		{"client-go", declaredSDKArguments(), service},
	} {
		for _, declaration := range table.entries {
			t.Run(table.name+" "+declaration.key(), func(t *testing.T) {
				assertArgumentDeclaration(t, declaration, categories)
				if !table.sender(declaration.Package) {
					t.Errorf("package = %q, which sends no document this table is about", declaration.Package)
				}
				if seen[declaration.key()] {
					t.Errorf("a second declaration carries the key %s, so one of them can only ever read stale", declaration.key())
				}
				seen[declaration.key()] = true
			})
		}
	}
	if len(seen) == 0 {
		t.Error("both tables are empty, so nothing holds them to this bar")
	}
}
