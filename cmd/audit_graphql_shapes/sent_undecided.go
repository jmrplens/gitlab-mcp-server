// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"slices"
)

// undecidedSent names the packages holding a field the schema offers that
// nobody has read or declared yet. Such a field is reported for them and fails
// the run anywhere else, so a package that has answered every one cannot fall
// behind again: a re-pin that adds a field to an object it decodes, or a new
// document, has to publish the field or say in the declarations why not.
//
// The list only shrinks. A package here with nothing left undeclared fails the
// run until its line is deleted, and no package is added to it: a new one
// answers its findings in the change that brings it.
var undecidedSent = []string{
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/prompts",
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/branchrules",
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/epicdiscussions",
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/epicissues",
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/epicnotes",
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/orbit",
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitems",
}

// unansweredSent returns the findings that fail the run: the ones no
// declaration answers in a package undecided does not name, and the lines of
// undecided no finding needs.
//
// A nil undecided fails none. It is what a run over a fixture is given, whose
// packages have decided nothing; an empty list is a different statement, that
// every package has.
func unansweredSent(undecided []string, found []sentField) (unanswered, spent []string) {
	if undecided == nil {
		return nil, nil
	}
	open := map[string]bool{}
	for _, field := range found {
		switch {
		case field.declared():
		case slices.Contains(undecided, field.Package):
			open[field.Package] = true
		default:
			unanswered = append(unanswered, fmt.Sprintf(
				"%s (%s) is offered to %s at %s and no document of the package selects it: publish it, or declare why not",
				field.key(), field.FieldType, field.Document, field.Position,
			))
		}
	}
	for _, pkg := range undecided {
		if !open[pkg] {
			spent = append(spent, pkg+" is listed as holding fields nobody has decided about, and every field it leaves out is declared: delete its line from sent_undecided.go")
		}
	}
	return unanswered, spent
}

// unansweredClause says how many fields failed the run, and nothing when none
// did.
func unansweredClause(unanswered []string) string {
	if len(unanswered) == 0 {
		return ""
	}
	return fmt.Sprintf(", %d field(s) neither read nor declared", len(unanswered))
}
