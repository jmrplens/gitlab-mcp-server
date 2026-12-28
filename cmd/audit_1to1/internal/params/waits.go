// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/sdk"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/sdkoptions"
)

// The ways a param sent with toolutil.SendUnmodeledParams fails the gate,
// each worded as what to do about it.
const (
	problemModeled    = "client-go models it: set the field of the options, take it out of toolutil.SendUnmodeledParams and delete the wait"
	problemUndeclared = "GitLab declares no such param on the route, so nothing says it is read"
	problemNoWait     = "the server sends it and no awaiting-client-go row holds it"
	problemNoRoute    = "no route of the request record is reached through the method"
)

// Wait is one param of one route this server sends although client-go models
// no field for it.
type Wait struct {
	Route string `json:"route"`
	Param string `json:"param"`
	// Method is the client-go method whose request carries the param, and
	// Sites the functions that add it.
	Method string   `json:"method"`
	Sites  []string `json:"sites"`
	Reason string   `json:"reason"`
}

// awaiting builds the rows of params this server sends with
// toolutil.SendUnmodeledParams on one route because client-go models no field
// for them. It is the one way a lot declares a wait.
func awaiting(route, reason string, params ...string) []paramDeclaration {
	rows := make([]paramDeclaration, 0, len(params))
	for _, param := range params {
		rows = append(rows, paramDeclaration{Route: route, Param: param, Category: categoryAwaitingClientGo, Reason: reason})
	}
	return rows
}

// judgeWaits holds every param the handlers send with
// toolutil.SendUnmodeledParams to the rows that declare it and to the pinned
// client-go. It marks in used the rows a send matches, so a row no handler
// sends is stale, and returns the waits that hold with the problems of the
// ones that do not.
func judgeWaits(uses map[string]*routeUse, sends []sdk.UnmodeledSend, src sources, declared []paramDeclaration, used []bool) (held []Wait, broken []string) {
	problems := map[string]bool{}
	for _, send := range sends {
		if send.Problem != "" {
			problems[fmt.Sprintf("%s (toolutil.SendUnmodeledParams): %s", send.Site, send.Problem)] = true
			continue
		}
		routes := routesThrough(uses, send.Method)
		if len(routes) == 0 {
			problems[fmt.Sprintf("%s (toolutil.SendUnmodeledParams on %s): %s", send.Site, send.Method, problemNoRoute)] = true
		}
		for _, route := range routes {
			modeled := src.modeledBy(send.Method, uses[route].route.Method)
			for _, param := range send.Params {
				index := slices.IndexFunc(declared, func(d paramDeclaration) bool {
					return d.Category == categoryAwaitingClientGo && d.Param == param && routeMatches(d.Route, route)
				})
				if index >= 0 {
					used[index] = true
				}
				if problem := waitProblem(uses[route], modeled, param, index >= 0); problem != "" {
					problems[fmt.Sprintf("%s %s (%s): %s", route, param, categoryAwaitingClientGo, problem)] = true
					continue
				}
				held = addWait(held, Wait{Route: route, Param: param, Method: send.Method, Sites: []string{send.Site}, Reason: declared[index].Reason})
			}
		}
	}
	slices.SortStableFunc(held, func(a, b Wait) int {
		return strings.Compare(a.Route+" "+a.Param+" "+a.Method, b.Route+" "+b.Param+" "+b.Method)
	})
	return held, sortedKeys(problems)
}

// waitProblem says what is wrong with one param a request of the route is
// sent although client-go models no field for it, and is empty when nothing
// is.
func waitProblem(use *routeUse, modeled map[string]bool, param string, declared bool) string {
	if modeled[sdkoptions.Canonical(param)] {
		return problemModeled
	}
	if _, known := use.route.Params[param]; !known {
		return problemUndeclared
	}
	if !declared {
		return problemNoWait
	}
	return ""
}

// addWait adds a wait, or its site to the same wait of another handler.
func addWait(held []Wait, wait Wait) []Wait {
	for i := range held {
		if held[i].Route == wait.Route && held[i].Param == wait.Param && held[i].Method == wait.Method {
			held[i].Sites = append(held[i].Sites, wait.Sites...)
			return held
		}
	}
	return append(held, wait)
}

// routesThrough names, sorted, the routes a request of the record reaches
// through one client-go method.
func routesThrough(uses map[string]*routeUse, method string) []string {
	var routes []string
	for _, name := range sortedKeys(uses) {
		if uses[name].methods[method] {
			routes = append(routes, name)
		}
	}
	return routes
}

// modeledBy returns every param the options of one client-go method can carry
// on a request of verb. It reads that method alone: another method of the
// same route may model a param this one does not. A list the query repeats
// under its bare key is left out: GitLab reads the last item of one or refuses
// it, so the option carries no such list and the handler sends it itself,
// which the waits table of the sdk scope holds to the tag.
func (s sources) modeledBy(method, verb string) map[string]bool {
	own := &routeUse{sends: map[string]bool{}, types: map[string]bool{}}
	declared := s.sdk.Methods[method]
	encoders := sdkoptions.Encoders(declared.Constructors, verb)
	for _, name := range declared.Options {
		s.walk(own, name, encoders)
		if !slices.Contains(encoders, sdkoptions.EncoderQuery) {
			continue
		}
		sdkoptions.Walk(s.sdk.Types, name, sdkoptions.EncoderQuery, func(found sdkoptions.Param) {
			if found.Field.Repeated {
				delete(own.sends, sdkoptions.Canonical(found.Param))
			}
		})
	}
	for _, field := range declared.UploadFields {
		own.sends[field] = true
	}
	return own.sends
}
