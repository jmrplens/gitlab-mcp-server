// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package routes

import (
	"errors"
	"reflect"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/actionrequests"
)

// TestGraphqlCovers_AnsweredRoutes_KeepsTheOnesActionsAnswerOverGraphQL
// verifies which answered routes are covers: a covered-by-graphql family row
// with its actions, and a route inherited from COVERED_GRAPHQL decisions with
// the actions of all of them, sorted and each once. A route inherited from a
// decision that names no action, one a row of another category answers and a
// reached-by-slug one whose rule names an action are not, since no GraphQL
// action does their operation.
func TestGraphqlCovers_AnsweredRoutes_KeepsTheOnesActionsAnswerOverGraphQL(t *testing.T) {
	got := graphqlCovers([]Route{
		{Route: "POST /family", Class: ClassDeclared, Category: categoryCoveredByGraphQL, Actions: []string{"b.two", "a.one"}},
		{Route: "GET /inherited", Class: ClassInherited, Adjudications: []Adjudication{
			{Category: adjudicationGraphQL, Actions: []string{"c.three", "a.one"}},
			{Category: adjudicationGraphQL, Actions: []string{"a.one"}},
		}},
		{Route: "GET /superseded", Class: ClassInherited, Adjudications: []Adjudication{{Category: adjudicationSuperseded}}},
		{Route: "GET /client", Class: ClassDeclared, Category: categoryClientProtocol},
		{Route: "PUT /slug", Class: ClassSlugFromInput, Actions: []string{"d.four"}},
		{Route: "GET /declared", Class: ClassDeclared, Category: categoryTracked, Adjudications: []Adjudication{
			{Category: adjudicationGraphQL, Actions: []string{"e.five"}},
		}},
	})
	want := []Cover{
		{Route: "POST /family", Actions: []string{"a.one", "b.two"}},
		{Route: "GET /inherited", Actions: []string{"a.one", "c.three"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("graphqlCovers = %+v, want %+v", got, want)
	}
}

// TestGraphQLCovers_TheStandInTree_NamesTheInheritedDelete runs the
// classification through its seams: the stand-in's delete, whose client-go
// method is decided COVERED_GRAPHQL, is the one route an action answers over
// GraphQL, and an input that cannot be read is the error.
func TestGraphQLCovers_TheStandInTree_NamesTheInheritedDelete(t *testing.T) {
	standInSeams(t)
	covers, err := GraphQLCovers(t.TempDir())
	if err != nil {
		t.Fatalf("GraphQLCovers: %v", err)
	}
	if len(covers) != 1 || covers[0].Route != deleteRoute || len(covers[0].Actions) == 0 {
		t.Errorf("GraphQLCovers = %+v, want %s with its actions", covers, deleteRoute)
	}
	boom := errors.New("boom")
	readRecord = func(string) (actionrequests.Record, error) { return actionrequests.Record{}, boom }
	if covers, err = GraphQLCovers(t.TempDir()); !errors.Is(err, boom) || covers != nil {
		t.Errorf("GraphQLCovers of an unreadable record = %v, %v; want the error", covers, err)
	}
}
