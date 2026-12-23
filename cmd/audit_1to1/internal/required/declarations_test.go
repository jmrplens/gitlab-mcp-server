// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package required

import (
	"strings"
	"testing"
)

// TestDeclaredRequiredness_EveryEntryNamesADirectionACategoryAndAReason
// verifies every declaration answers one of the three directions, under one
// of the categories this file defines, with a reason a reviewer can check. A
// declaration with no reason would excuse a disagreement nobody can judge.
func TestDeclaredRequiredness_EveryEntryNamesADirectionACategoryAndAReason(t *testing.T) {
	directions := map[string]bool{DirectionGitLabRequires: true, DirectionGitLabOptional: true, DirectionNoRouteDeclares: true}
	categories := map[string]bool{
		categoryConditional: true, categoryHandlerDefault: true, categoryOneAlternative: true,
		categorySoleAttribute: true, categorySDKSendsNull: true, categoryUnusableWithout: true,
		categoryGraphQLArgument: true, categoryReadUndeclared: true,
	}
	declared := declaredRequiredness()
	if len(declared) == 0 {
		t.Fatal("the declaration table is empty")
	}
	for key, answer := range declared {
		t.Run(key.action+"/"+key.field, func(t *testing.T) {
			if !directions[answer.Direction] || !categories[answer.Category] || strings.TrimSpace(answer.Reason) == "" {
				t.Errorf("declaration = %+v, want a known direction and category and a reason", answer)
			}
		})
	}
}

// TestDeclaredRequiredness_OrderingDeclarations_AnswerAnOrderingFieldWithACitation
// verifies the pairing the ordering rule depends on: a declaration answers a
// field no route declares only for an ordering field, the one kind the rule
// holds, only as a GraphQL argument or as a param the route reads without
// declaring it, and with the file and line of GitLab's source that reads it,
// under the directory of its kind, which is what issue 1670 asks a kept field
// to cite.
func TestDeclaredRequiredness_OrderingDeclarations_AnswerAnOrderingFieldWithACitation(t *testing.T) {
	sources := map[string]string{categoryGraphQLArgument: "ee/app/graphql/", categoryReadUndeclared: "lib/api/"}
	for key, answer := range declaredRequiredness() {
		ordering := answer.Direction == DirectionNoRouteDeclares
		source, known := sources[answer.Category]
		if !ordering && !known {
			continue
		}
		t.Run(key.action+"/"+key.field, func(t *testing.T) {
			if !ordering || !known || !orderingFields[key.field] {
				t.Errorf("declaration %+v of %s, want direction %s, a category of %v and an ordering field", answer, key.field, DirectionNoRouteDeclares, sources)
			}
			if !strings.Contains(answer.Reason, source) || !strings.Contains(answer.Reason, ".rb:") {
				t.Errorf("reason = %q, want a file and line of GitLab's source under %s", answer.Reason, source)
			}
		})
	}
}

// TestDeclaredRequiredness_SearchOrder_IsDeclaredForEveryScopeThatOffersIt
// verifies the pair the three search routes read without declaring is
// declared for the four search actions that offer it, so neither the live
// record, which does not name the two params, nor this rule reads as GitLab
// dropping them.
func TestDeclaredRequiredness_SearchOrder_IsDeclaredForEveryScopeThatOffersIt(t *testing.T) {
	declared := declaredRequiredness()
	for _, action := range []string{"search.issues", "search.merge_requests", "search.projects", "search.users"} {
		for field := range orderingFields {
			t.Run(action+"/"+field, func(t *testing.T) {
				if answer := declared[declarationKey{action: action, field: field}]; answer.Category != categoryReadUndeclared {
					t.Errorf("declaration = %+v, want category %s", answer, categoryReadUndeclared)
				}
			})
		}
	}
}

// TestDeclaredWorkhorseBodies_EveryEntryCitesTheReleaseAndRequiresSomething
// verifies every Workhorse body names a route the request record could
// spell, says where lib/api at the live record's release reads its params,
// and holds at least one param GitLab refuses a request without, since a
// body of optional params alone would place nothing the gate could fail on.
// The table holds no entry on the pinned record, so there is none to check
// until a route leaves its body to the file again.
func TestDeclaredWorkhorseBodies_EveryEntryCitesTheReleaseAndRequiresSomething(t *testing.T) {
	for route, body := range declaredWorkhorseBodies() {
		t.Run(route, func(t *testing.T) {
			requires := false
			for _, required := range body.Params {
				requires = requires || required
			}
			if !strings.HasPrefix(route, "POST /") && !strings.HasPrefix(route, "PUT /") {
				t.Errorf("route %q is not a POST or PUT the record spells", route)
			}
			if !requires || !strings.HasPrefix(body.Source, "lib/api/") || !strings.Contains(body.Source, " at v") {
				t.Errorf("body = %+v, want a required param and a lib/api citation at a release", body)
			}
		})
	}
}

// TestFieldAliases_EveryDeclaredAlias_IsHandedOutByActionAndParam verifies
// the accessor another rule reads the aliases through: every declaration,
// filed under its action and its GitLab parameter, naming the field it
// fills the parameter from.
func TestFieldAliases_EveryDeclaredAlias_IsHandedOutByActionAndParam(t *testing.T) {
	declared := declaredAliases()
	byAction := FieldAliases()
	count := 0
	for _, params := range byAction {
		count += len(params)
	}
	if count != len(declared) {
		t.Errorf("FieldAliases holds %d aliases, want the %d declared", count, len(declared))
	}
	for key, alias := range declared {
		t.Run(key.action+"/"+key.param, func(t *testing.T) {
			if got := byAction[key.action][key.param]; got != alias.Field {
				t.Errorf("FieldAliases()[%q][%q] = %q, want %q", key.action, key.param, got, alias.Field)
			}
		})
	}
}

// TestDeclaredAliases_EveryEntryNamesAFieldAndAReason verifies every alias
// names the field it moves a parameter to and why the placement rules cannot
// find it.
func TestDeclaredAliases_EveryEntryNamesAFieldAndAReason(t *testing.T) {
	aliased := declaredAliases()
	if len(aliased) == 0 {
		t.Fatal("the alias table is empty")
	}
	for key, alias := range aliased {
		t.Run(key.action+"/"+key.param, func(t *testing.T) {
			if alias.Field == "" || alias.Field == key.param || strings.TrimSpace(alias.Reason) == "" {
				t.Errorf("alias = %+v, want a field other than the param and a reason", alias)
			}
		})
	}
}
