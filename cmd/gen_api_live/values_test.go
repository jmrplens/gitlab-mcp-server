// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
)

// valuedDocument is a document whose first count routes each declare one
// finite set, which is the shape the floor counts.
func valuedDocument(count int) apilive.Document {
	doc := apilive.Document{}
	for i := range count {
		doc.Routes = append(doc.Routes, apilive.Route{
			Method: "GET", Path: routePath(i),
			Params: map[string]apilive.Param{"order_by": {Type: "String", Values: []string{"id", "name"}}},
		})
	}
	return doc
}

// TestValuesSummary_CountsSetsAndRulesApart verifies the line a regeneration
// prints: a set and a rule are counted on their own, and a param with neither
// is not counted at all.
func TestValuesSummary_CountsSetsAndRulesApart(t *testing.T) {
	doc := apilive.Document{Routes: []apilive.Route{{Params: map[string]apilive.Param{
		"order_by": {Values: []string{"id"}},
		"sort":     {Values: []string{"asc", "desc"}},
		"per_page": {ValuesRule: "1..100"},
		"search":   {Type: "String"},
	}}}}

	want := "2 params declare a values: set and 1 a values: rule (a range or a lambda)"
	if got := valuesSummary(doc); got != want {
		t.Errorf("valuesSummary = %q, want %q", got, want)
	}
}

// TestValuesProblems_EachRule_NamesWhatItRefuses walks the two values rules
// from a document that passes both, one edit at a time, and holds the whole
// sentence each produces.
func TestValuesProblems_EachRule_NamesWhatItRefuses(t *testing.T) {
	floor := func(got int) string {
		return fmt.Sprintf("it holds %d params declaring a values: set or rule and a GitLab has at least %d: the "+
			"introspection does not read them, and every published enum would be held to nothing", got, minValuedParams)
	}
	for _, testCase := range []struct {
		name string
		edit func(*apilive.Document)
		want []string
	}{
		{name: "a record at the floor passes", edit: func(*apilive.Document) {}},
		{
			name: "a record one below the floor is refused",
			edit: func(d *apilive.Document) { d.Routes = d.Routes[:minValuedParams-1] },
			want: []string{floor(minValuedParams - 1)},
		},
		{
			name: "a record whose introspection read no values is refused",
			edit: func(d *apilive.Document) {
				for index := range d.Routes {
					d.Routes[index].Params = nil
				}
			},
			want: []string{floor(0)},
		},
		{
			name: "a param carrying both a set and a rule is named with its route",
			edit: func(d *apilive.Document) {
				d.Routes[3].Params = map[string]apilive.Param{"order_by": {Values: []string{"id"}, ValuesRule: "1..100"}}
				d.Routes[1].Params = map[string]apilive.Param{"sort": {Values: []string{"asc"}, ValuesRule: "(Proc)"}}
			},
			want: []string{"2 params carry both a values set and a values rule (GET /fixture/1 sort, GET /fixture/3 " +
				"order_by): Grape declares one values: per param, so the introspection wrote one shape twice, and a " +
				"reader would hold an enum to the set alone"},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			doc := valuedDocument(minValuedParams)
			testCase.edit(&doc)
			assertProblems(t, valuesProblems(doc), testCase.want)
		})
	}
}

// TestRunGenerate_ADumpWithoutValues_IsRefused verifies the generator
// refuses what the gate would, and writes nothing: a dump from an
// introspection that does not read `values:` would hold every published enum
// to nothing, which reads as every one agreeing with GitLab.
func TestRunGenerate_ADumpWithoutValues_IsRefused(t *testing.T) {
	payload := wholeEnough()
	for index := range payload.Routes {
		payload.Routes[index].Params = nil
	}
	dumpPath := filepath.Join(t.TempDir(), "introspect.json")
	writeJSONFile(t, dumpPath, asJSON(t, payload))
	dir := t.TempDir()

	err := runGenerate(dir, dumpFrom{path: dumpPath}, "gitlab/gitlab-ee:19.6.1-ee.0", false)

	want := fmt.Sprintf("refusing to write a record whose param values cannot be read:\n  it holds 0 params declaring a "+
		"values: set or rule and a GitLab has at least %d: the introspection does not read them, and every published "+
		"enum would be held to nothing", minValuedParams)
	if err == nil || err.Error() != want {
		t.Errorf("runGenerate = %v, want %q", err, want)
	}
	if _, statErr := os.Stat(apilive.Path(dir)); statErr == nil {
		t.Error("a refused record was written anyway")
	}
}
