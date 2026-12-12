// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
)

// minValuedParams is the floor of params declaring a `values:`. GitLab
// 19.6.1-ee declares 1070 (955 sets and 115 rules), so an introspection that
// read none of them, or wrote the key under another name, falls far below it,
// while a release that adds or drops a few never trips it.
const minValuedParams = 500

// valuesSummary is the line a regeneration and the gate print about the values
// half: how many params declare a finite set, and how many a rule the record
// cannot list.
func valuesSummary(doc apilive.Document) string {
	sets, rules := 0, 0
	for _, route := range doc.Routes {
		for _, param := range route.Params {
			if len(param.Values) > 0 {
				sets++
			}
			if param.ValuesRule != "" {
				rules++
			}
		}
	}
	return fmt.Sprintf("%d params declare a values: set and %d a values: rule (a range or a lambda)", sets, rules)
}

// valuesProblems reports the ways the values half of a version 8 record
// cannot be rested on: too few params declaring a `values:`, which is an
// introspection that does not read them, and a param carrying both a set and
// a rule, which a reader would take for the set alone.
func valuesProblems(doc apilive.Document) []string {
	var problems []string
	if got := doc.ValuedParams(); got < minValuedParams {
		problems = append(problems, fmt.Sprintf(
			"it holds %d params declaring a values: set or rule and a GitLab has at least %d: the introspection does not "+
				"read them, and every published enum would be held to nothing",
			got, minValuedParams,
		))
	}
	var both []string
	for _, route := range doc.Routes {
		for name, param := range route.Params {
			if len(param.Values) > 0 && param.ValuesRule != "" {
				both = append(both, apilive.RouteName(&route)+" "+name)
			}
		}
	}
	if len(both) > 0 {
		sort.Strings(both)
		problems = append(problems, fmt.Sprintf(
			"%d params carry both a values set and a values rule (%s): Grape declares one values: per param, so the "+
				"introspection wrote one shape twice, and a reader would hold an enum to the set alone",
			len(both), strings.Join(both, ", "),
		))
	}
	return problems
}
