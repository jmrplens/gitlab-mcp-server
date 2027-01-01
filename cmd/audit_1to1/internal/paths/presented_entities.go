// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"fmt"
	"slices"
	"sort"
)

// GitLab's live record names a route's entity from the `success` annotation of
// its `desc` block, and a handler can present an entity without declaring one,
// as POST /groups/:id/restore did up to GitLab 19.6: it presented
// API::Entities::GroupDetail and its desc block named no model. The type
// grain dropped such a route, since the record gives it no response to search,
// and a type filled from it was then held against only some of its routes,
// which left every field none of the others sends unjudged rather than not
// sent (issue 2021): only the dropped route could have been the one to send it.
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
		Method: "POST", Path: "/projects/:id/merge_requests/:merge_request_iid/cancel_merge_when_pipeline_succeeds",
		Reason: "lib/api/merge_requests.rb at v19.7.0-ee answers with what AutoMergeService#cancel returns (line 1082), a status hash and not the merge request, as the route's own description says",
	},
	{
		Method: "GET", Path: "/projects/:id/releases/permalink/latest", Entity: "API::Entities::Release",
		Reason: "lib/api/releases.rb at v19.7.0-ee redirects to GET /projects/:id/releases/:tag_name for the latest release's tag (line 248), which the record annotates with API::Entities::Release and client-go follows",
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

// besideEntity is a second entity a route presents to some of its callers,
// beside the one its desc block names.
type besideEntity struct {
	// Method and Path spell the route as [presentedEntity] does.
	Method string
	Path   string
	// Annotated is the entity the record names for the route.
	Annotated string
	// Entity is the one the handler presents to the callers Reason describes.
	Entity string
	// Reason says where GitLab's handler chooses between the two, at the
	// record's release, and which callers are sent Entity.
	Reason string
}

// besideEntities is every route of client-go's User whose handler presents one
// entity to an administrator, and on two of them to whoever else may read what
// one does, and the annotated one to everybody else. The
// record holds the annotation alone, so a key only the second entity has was
// held against no type at all: highest_role, sign_in_count, plan and trial of
// UserDetailsWithAdmin, which no route is annotated with, were published by no
// output and reported by nothing. A row makes the type grain read the route as
// both, the annotated entity first, since that one is GitLab's word for it.
var besideEntities = []besideEntity{
	{
		Method: "GET", Path: "/user", Annotated: userPublicEntity, Entity: userWithAdminEntity,
		Reason: "lib/api/users.rb at v19.7.0-ee presents UserWithAdmin when current_user.admin? (line 1436)",
	},
	{
		Method: "GET", Path: "/users", Annotated: userBasicEntity, Entity: userWithAdminEntity,
		Reason: "lib/api/users.rb at v19.7.0-ee presents UserWithAdmin when can_read_admin_user_data?, an administrator, an auditor or a holder of a custom admin role that reads users (line 261)",
	},
	{
		Method: "GET", Path: "/users/:id", Annotated: userProfileEntity, Entity: userDetailsWithAdminEntity,
		Reason: "lib/api/users.rb at v19.7.0-ee presents UserDetailsWithAdmin when can_read_admin_user_data?, an administrator, an auditor or a holder of a custom admin role that reads users (line 302)",
	},
}

// besideFor returns the declaration of the second entity a client-go route
// presents, by method and by the path with every placeholder collapsed.
func besideFor(method, shape string) (besideEntity, bool) {
	for _, declaration := range besideEntities {
		if declaration.Method == method && pathShape(declaration.Path) == shape {
			return declaration, true
		}
	}
	return besideEntity{}, false
}

// beside returns answer as the second entity route presents, and nothing for
// a route that presents one.
func (index *operationIndex) beside(route sdkRoute, answer operation) []operation {
	declaration, ok := besideFor(route.Method, route.Path)
	if !ok {
		return nil
	}
	return []operation{index.as(answer, declaration.Entity)}
}

// besideDeclarationProblems is what no longer holds of [besideEntities]: a
// route a client-go method reaches and the record mounts, still annotated with
// the entity the row says, and a second entity the record holds that sends a
// key the first does not. Each problem is a sentence, and the list is sorted.
func besideDeclarationProblems(declarations []besideEntity, methodRoutes map[string][]sdkRoute, index *operationIndex) []string {
	reached := map[string]bool{}
	for _, routes := range methodRoutes {
		for _, route := range routes {
			reached[route.Method+" "+route.Path] = true
		}
	}
	var problems []string
	for _, declaration := range declarations {
		prefix := "second entity declaration " + declaration.Method + " " + declaration.Path
		shape := pathShape(declaration.Path)
		if !reached[declaration.Method+" "+shape] {
			problems = append(problems, prefix+" names a route no client-go method reaches")
		}
		found, quality, _ := index.lookup(declaration.Method, shape)
		if quality != matchExact {
			problems = append(problems, prefix+" names a route the record does not mount")
			continue
		}
		if found.Entity != declaration.Annotated {
			problems = append(problems, fmt.Sprintf("%s says the record annotates it with %s, and it does with %q", prefix, declaration.Annotated, found.Entity))
		}
		adds := slices.ContainsFunc(index.record.FieldNames(declaration.Entity), func(key string) bool {
			return !slices.Contains(found.Response, key)
		})
		if !adds {
			problems = append(problems, fmt.Sprintf("%s names %s, which adds no key to the annotated entity", prefix, declaration.Entity))
		}
	}
	sort.Strings(problems)
	return slices.Compact(problems)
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
