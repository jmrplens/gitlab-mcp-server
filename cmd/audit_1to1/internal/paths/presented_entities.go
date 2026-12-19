// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"fmt"
	"slices"
	"sort"
)

// GitLab's live record names a route's entity from the `success` annotation of
// its `desc` block, and a handler can present an entity without declaring one:
// POST /groups/:id/restore presents API::Entities::GroupDetail and its desc
// block names no model. The type grain dropped such a route, since the record
// gives it no response to search, and a type filled from it was then held
// against only some of its routes, which left every field none of the others
// sends unjudged rather than not sent (issue 2021): only the dropped route
// could have been the one to send it.
//
// presentedEntities says, route by route, what such a handler answers with,
// read from GitLab's source at the release the record was taken from. The type
// grain searches the route as that entity, the way it searches a search route
// as the entity its scope selects ([scopedEntities]), and reads it after every
// response the record annotates, since the record is GitLab's word for a route
// and this table is ours. A handler that presents no entity at all, a status
// hash or an empty body, is declared with no entity: the route is searched and
// sends none of a struct's keys, which is what the handler says.
//
// [presentedDeclarationProblems] holds each row to the record and to the
// routes client-go reaches, so a row the record starts annotating, or that no
// client-go method reaches any more, is a stale declaration.

// presentedEntity is what one route the record annotates with no entity
// answers with.
type presentedEntity struct {
	// Method is the HTTP verb, uppercase, and Path the route as the record
	// mounts it, without the /api/:version prefix and with the optional groups
	// a client-go method leaves out left out.
	Method string
	Path   string
	// Entity is the entity the handler presents, as the record names it, or
	// empty for a handler that presents none.
	Entity string
	// Reason says where GitLab's handler presents it, at the record's release.
	Reason string
}

// presentedEntities is every route a client-go method reaches that the record
// annotates with no entity and whose handler the type grain needs read.
var presentedEntities = []presentedEntity{
	{
		Method: "POST", Path: "/groups/:id/restore", Entity: "API::Entities::GroupDetail",
		Reason: "lib/api/groups.rb at v19.6.1-ee presents the restored group with ::API::Entities::GroupDetail (line 521)",
	},
	{
		Method: "POST", Path: "/groups/:id/transfer", Entity: "API::Entities::GroupDetail",
		Reason: "lib/api/groups.rb at v19.6.1-ee answers through enqueue_async_transfer, which presents the group with Entities::GroupDetail (line 296)",
	},
	{
		Method: "POST", Path: "/projects/:id/merge_requests/:merge_request_iid/cancel_merge_when_pipeline_succeeds",
		Reason: "lib/api/merge_requests.rb at v19.6.1-ee answers with what AutoMergeService#cancel returns (line 1003), a status hash and not the merge request, as the route's own description says",
	},
	{
		Method: "GET", Path: "/projects/:id/merge_requests/:merge_request_iid/related_issues", Entity: "API::Entities::IssueBasic",
		Reason: "lib/api/merge_requests.rb at v19.6.1-ee presents the issues with Entities::IssueBasic, an external tracker's with Entities::ExternalIssue, whose title and id IssueBasic sends too (lines 1116 and 1117)",
	},
	{
		Method: "GET", Path: "/projects/:id/releases/permalink/latest", Entity: "API::Entities::Release",
		Reason: "lib/api/releases.rb at v19.6.1-ee redirects to GET /projects/:id/releases/:tag_name for the latest release's tag (line 240), which the record annotates with API::Entities::Release and client-go follows",
	},
}

// presentedFor returns the declaration of the route a client-go route is, by
// method and by the path with every placeholder collapsed, which is how a
// client-go route spells it.
func presentedFor(method, shape string) (presentedEntity, bool) {
	for _, declaration := range presentedEntities {
		if declaration.Method == method && pathShape(declaration.Path) == shape {
			return declaration, true
		}
	}
	return presentedEntity{}, false
}

// presentedRoute returns a client-go route with the entity its handler
// presents, when a declaration reads one and no scope declaration already
// names one, and reports whether the declaration says the handler presents
// none. A route no declaration names is returned as it is.
func presentedRoute(route sdkRoute) (sdkRoute, bool) {
	if route.Entity != "" {
		return route, false
	}
	declaration, ok := presentedFor(route.Method, route.Path)
	if !ok {
		return route, false
	}
	route.Entity = declaration.Entity
	return route, declaration.Entity == ""
}

// presentedDeclarationProblems is what no longer holds of the declarations: a
// route the record must mount, annotate with no entity of its own and that a
// client-go method reaches, and an entity the record holds. Each problem is a
// sentence, and the list is sorted.
func presentedDeclarationProblems(declarations []presentedEntity, methodRoutes map[string][]sdkRoute, index *operationIndex) []string {
	reached := map[string]bool{}
	for _, routes := range methodRoutes {
		for _, route := range routes {
			reached[route.Method+" "+route.Path] = true
		}
	}
	var problems []string
	for _, declaration := range declarations {
		prefix := "presented entity declaration " + declaration.Method + " " + declaration.Path
		shape := pathShape(declaration.Path)
		if !reached[declaration.Method+" "+shape] {
			problems = append(problems, prefix+" names a route no client-go method reaches")
		}
		found, quality, _ := index.lookup(declaration.Method, shape)
		if quality != matchExact {
			problems = append(problems, prefix+" names a route the record does not mount")
			continue
		}
		if found.Entity != "" {
			problems = append(problems, fmt.Sprintf("%s names a route the record now annotates with %s", prefix, found.Entity))
		}
		if declaration.Entity == "" {
			continue
		}
		if _, ok := index.record.Fields(declaration.Entity); !ok {
			problems = append(problems, fmt.Sprintf("%s names %s, which the record holds no entity for", prefix, declaration.Entity))
		}
	}
	sort.Strings(problems)
	return slices.Compact(problems)
}
