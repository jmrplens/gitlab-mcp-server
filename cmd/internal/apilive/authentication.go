// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package apilive

import "slices"

// This file is the authentication half of the record, added in schema version
// 7 for issue 1891: where each route's code refuses an anonymous request
// before it serves.
//
// From GitLab 19.6 a request the public access rule alone admits, a
// fine-grained token's on a public project or group whose grant lacks the
// permission, is served as an anonymous one (API::Helpers#current_user), so a
// route that refuses an anonymous request refuses it too, with the permission
// the grant lacks. The public set ([PublicAnonymous]) says what GitLab's
// anonymous policy allows on a public project, which no route consults until
// its code has asked for a signed-in user, so a reader holding the set alone
// counts as public a read GitLab refuses: the issue links of a public project,
// whose class opens with `before { authenticate! }`, among them.
//
// The introspection walks each route's code the way it walks it for keyset
// pagination, and records the first call that refuses an anonymous request on
// every path: in a filter Grape runs before the route's block, or in the
// block. What it leaves out errs toward recording nothing, which leaves a read
// to GitLab as a reader did before version 7: a call that only some requests
// reach, behind a branch or after a return, and one inside a block handed to
// another call.

// The places a route's code can refuse an anonymous request, as introspect.rb
// names them, in the order Grape runs them (Grape::Endpoint#run).
const (
	// AuthenticatedBefore is a `before` filter of the route, its namespaces
	// or its API classes, the shape `before { authenticate! }` writes.
	AuthenticatedBefore = "before"
	// AuthenticatedBeforeValidation is a `before_validation` filter.
	AuthenticatedBeforeValidation = "before_validation"
	// AuthenticatedAfterValidation is an `after_validation` filter, which
	// runs after the params are validated and before the block.
	AuthenticatedAfterValidation = "after_validation"
	// AuthenticatedEndpoint is the route's own block.
	AuthenticatedEndpoint = "endpoint"
)

// The helpers a chain of calls ends at, as GitLab names them
// (lib/api/helpers.rb).
const (
	// HelperAuthenticate refuses a request without a signed-in user, which
	// every helper that refuses an anonymous request calls.
	HelperAuthenticate = "authenticate!"
	// HelperAuthenticateNonGet calls authenticate! unless the request's
	// method is GET or HEAD, so it authenticates every route mounted for
	// another method and no GET or HEAD.
	HelperAuthenticateNonGet = "authenticate_non_get!"
)

// AuthenticatedAt lists every place an [Authentication] may name, in the
// order Grape runs them.
func AuthenticatedAt() []string {
	return []string{AuthenticatedBefore, AuthenticatedBeforeValidation, AuthenticatedAfterValidation, AuthenticatedEndpoint}
}

// Authentication is where a route's code refuses an anonymous request on every
// path before it serves: the first call that does, in a filter or in the
// route's block.
type Authentication struct {
	// At is where the call is, one of [AuthenticatedAt].
	At string `json:"at"`
	// Calls is the chain from the call the filter or the block makes down to
	// the helper that refuses, outermost first, and ends at
	// [HelperAuthenticate] or [HelperAuthenticateNonGet]:
	// ["authenticated_as_admin!", "authenticate!"] for a route whose block
	// calls authenticated_as_admin!, ["authenticate!"] for one whose class
	// opens with `before { authenticate! }`.
	Calls []string `json:"calls"`
	// File and Line locate the outermost call, repository relative, and Text
	// is that line read back from the image.
	File string `json:"file"`
	Line int    `json:"line"`
	Text string `json:"text,omitempty"`
}

// Terminal is the helper the chain ends at, "" for a chain that names none.
func (a Authentication) Terminal() string {
	if len(a.Calls) == 0 {
		return ""
	}
	return a.Calls[len(a.Calls)-1]
}

// EndsAtARefusal reports whether the chain ends at a helper that refuses an
// anonymous request, which is what makes it an authentication.
func (a Authentication) EndsAtARefusal() bool {
	return slices.Contains([]string{HelperAuthenticate, HelperAuthenticateNonGet}, a.Terminal())
}

// Authenticates reports whether the route's code refuses an anonymous request
// on every path before it serves. In version 7 a route that does not is one
// whose code serves an anonymous request as far as the walk can say, so
// GitLab's public bypass can serve it to a fine-grained token whose grant
// lacks the permission; one that does refuses that token from 19.6 on, public
// project or not.
func (r Route) Authenticates() bool { return r.Authentication != nil }

// AuthenticatingRoutes counts the routes whose code refuses an anonymous
// request on every path, the figure the source block carries and a floor is
// set against.
func (d Document) AuthenticatingRoutes() int {
	count := 0
	for _, route := range d.Routes {
		if route.Authenticates() {
			count++
		}
	}
	return count
}
