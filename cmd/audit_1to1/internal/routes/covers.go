// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package routes

import "slices"

// Cover is a route no action sends whose operation an action does over
// GraphQL, by a covered-by-graphql family row or by a client-go method
// decided COVERED_GRAPHQL.
type Cover struct {
	// Route is the route as the request record would name it.
	Route string
	// Actions are the actions that do its operation, sorted and each once.
	Actions []string
}

// GraphQLCovers returns every route of the repository at root that this scope
// answers with GraphQL actions, in the order of the answered routes. R-PARAM
// holds the params of each to the inputs of its actions, since no request of
// the route exists for it to read.
func GraphQLCovers(root string) ([]Cover, error) {
	report, err := buildReport(root, Options{})
	if err != nil {
		return nil, err
	}
	return graphqlCovers(report.Answered), nil
}

// graphqlCovers picks the routes GraphQL actions answer out of the answered
// ones.
func graphqlCovers(answered []Route) []Cover {
	var covers []Cover
	for _, route := range answered {
		var names []string
		if route.Category == categoryCoveredByGraphQL {
			names = append(names, route.Actions...)
		}
		if route.Class == ClassInherited {
			for _, decision := range route.Adjudications {
				names = append(names, decision.Actions...)
			}
		}
		if len(names) > 0 {
			slices.Sort(names)
			covers = append(covers, Cover{Route: route.Route, Actions: slices.Compact(names)})
		}
	}
	return covers
}
