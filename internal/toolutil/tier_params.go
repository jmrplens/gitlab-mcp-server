// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
)

// TierPrunedFields returns the input fields of rt whose `tier:` struct tag
// ([FieldTiers]) asks for a tier above tier, each with the tier it asks for
// ("premium" or "ultimate"), and nil when there are none. A field is named by
// its path in JSON names: weight at the root, filters.not.weight below two
// objects, allowed_to_push[].member_role_id in the entries of a list. Nothing
// below a field that is named is named again.
//
// They are what the catalog prunes from the action's served input schema at
// that tier, computed once when the catalog is built and carried on the route
// ([ActionRoute.TierPruned]), so a call sending one is refused with the tier
// it needs rather than sent, or refused as unknown (issue 1239).
func TierPrunedFields(rt reflect.Type, tier edition.Tier) map[string]string {
	pruned := map[string]string{}
	collectTierPruned(rt, tier, "", nil, pruned)
	if len(pruned) == 0 {
		return nil
	}
	return pruned
}

// collectTierPruned adds to pruned the fields of rt, a struct or a pointer to
// one, that ask for a tier above tier, and those of the structs and lists
// below it, each under prefix. above are the structs rt is a field of, which
// a type that holds itself would otherwise be walked through for ever.
func collectTierPruned(rt reflect.Type, tier edition.Tier, prefix string, above []reflect.Type, pruned map[string]string) {
	if slices.Contains(above, rt) {
		return
	}
	above = append(slices.Clone(above), rt)
	tiers := FieldTiers(rt)
	for name, field := range jsonFieldTypes(rt) {
		if edition.TierFromEdition(tiers[name]) > tier {
			pruned[prefix+name] = tiers[name]
			continue
		}
		lists := 0
		for field.Kind() == reflect.Pointer || field.Kind() == reflect.Slice {
			if field.Kind() == reflect.Slice {
				lists++
			}
			field = field.Elem()
		}
		collectTierPruned(field, tier, prefix+name+strings.Repeat(listEntries, lists)+".", above, pruned)
	}
}

// TierPrunedParams returns, sorted, the params of a call to route that the
// served input schema left out for a higher tier ([ActionRoute.TierPruned]),
// each by the path the call gives it at ("allowed_to_push[1].member_role_id").
// It is nil when the call sends none.
//
// The params are read as the handler decodes them ([decodedParams]), so an
// alias of a field the tier serves is never refused, and a field the decoder
// fills from another spelling is found: a role given alone for a list's entry,
// or as its group_access_level, is that entry's access_level. Params that do
// not decode are read with the aliases of their root resolved, so a call the
// handler would refuse over another param is still told the tier.
//
// A param of the root is refused whatever it holds. One below it is let
// through while it says nothing, as null, "" and an empty list do in an
// object a client fills whole: the handler sends no more for it than for one
// left out. A field of a list's entries is returned for the first
// [nestedParamsNamed] entries that give it.
func TierPrunedParams(route ActionRoute, params map[string]any) []string {
	if len(route.TierPruned) == 0 {
		return nil
	}
	given, decodes := decodedParams(route, params)
	if !decodes {
		given = normalizeParamAliases(stripReservedKeys(params), route.InputType)
	}
	var pruned []string
	for path := range route.TierPruned {
		places := givenAtPath(given, "", path)
		pruned = append(pruned, places[:min(len(places), nestedParamsNamed)]...)
	}
	slices.Sort(pruned)
	return slices.Compact(pruned)
}

// givenAtPath returns the places object, itself given at base, holds a value
// for the field at path, one for each entry of the lists on the way. A key is
// matched to a field without regard to case, as encoding/json fills the
// handler's input, and an object sent for a list is its one entry.
func givenAtPath(object map[string]any, base, path string) []string {
	field, below, nested := strings.Cut(path, ".")
	name, isList := strings.CutSuffix(field, listEntries)
	at := joinParamPath(base, name)
	var given []string
	for key, value := range object {
		if !strings.EqualFold(key, name) {
			continue
		}
		if !nested {
			if base == "" || !saysNothing(value) {
				given = append(given, at)
			}
			continue
		}
		entries := []any{value}
		if list, ok := listValues(value); ok {
			entries = list
		}
		for index, entry := range entries {
			member, _ := entry.(map[string]any)
			place := at
			if isList {
				place += "[" + strconv.Itoa(index) + "]"
			}
			given = append(given, givenAtPath(member, place, below)...)
		}
	}
	return given
}

// DropEmptyTierPruned removes from params, the params of a call to route as a
// client sent them, the members below their root that the served input schema
// left out for a higher tier and that say nothing, which are the ones
// [TierPrunedParams] lets through, and reports whether there was one. The
// schema refuses every member it does not hold, whatever its value, and the
// decoder an empty text or list where the member is of another type, so a
// caller that runs the call drops them before either reads the params.
func DropEmptyTierPruned(route ActionRoute, params map[string]any) bool {
	dropped := false
	for path := range route.TierPruned {
		root, below, nested := strings.Cut(path, ".")
		if nested && dropEmptyBelow(params, strings.TrimSuffix(root, listEntries), below) {
			dropped = true
		}
	}
	return dropped
}

// dropEmptyBelow removes the field at path from what object holds under name,
// in any case of either, an object or the entries of a list, wherever it says
// nothing, and reports whether it removed one.
func dropEmptyBelow(object map[string]any, name, path string) bool {
	field, below, nested := strings.Cut(path, ".")
	field = strings.TrimSuffix(field, listEntries)
	dropped := false
	for key, value := range object {
		if !strings.EqualFold(key, name) {
			continue
		}
		entries, isList := value.([]any)
		if !isList {
			entries = []any{value}
		}
		for _, entry := range entries {
			member, _ := entry.(map[string]any)
			if nested {
				if dropEmptyBelow(member, field, below) {
					dropped = true
				}
				continue
			}
			before := len(member)
			maps.DeleteFunc(member, func(given string, held any) bool {
				return strings.EqualFold(given, field) && saysNothing(held)
			})
			dropped = dropped || len(member) < before
		}
	}
	return dropped
}

// saysNothing reports whether a value is one a handler sends nothing for: a
// null, an empty text or an empty list.
func saysNothing(value any) bool {
	if value == nil || value == "" {
		return true
	}
	list, isList := listValues(value)
	return isList && len(list) == 0
}

// listIndex is the index of a list's entry in a parameter's path.
var listIndex = regexp.MustCompile(`\[\d+\]`)

// paramPathPattern returns the path of a parameter with the entries of its
// lists as one: allowed_to_push[2].member_role_id is
// allowed_to_push[].member_role_id.
func paramPathPattern(path string) string {
	return listIndex.ReplaceAllString(path, listEntries)
}

// TierPrunedRoots returns, sorted, the names of the root params a field of
// [ActionRoute.TierPruned] is or sits in, which is what a reader of a call's
// names has to find among them before its params are worth decoding.
func TierPrunedRoots(route ActionRoute) []string {
	var roots []string
	for path := range route.TierPruned {
		root, _, _ := strings.Cut(path, ".")
		roots = append(roots, strings.TrimSuffix(root, listEntries))
	}
	slices.Sort(roots)
	return slices.Compact(roots)
}

// TierPrunedParamsRefusal is the answer to a call sending params its action's
// tier left out of the served schema: what each needs, the tier the session
// was built for and how the operator corrects a tier, in the words every tier
// refusal uses ([TierRequired], [SessionTierClause], [TierWayOut]), worded for
// a detected tier as well as a pinned one. callName names the call as the
// surface's other refusals do ("gitlab_project/board_update",
// "gitlab_execute_action/project.board_update", or an individual tool's name).
// known is false when nothing told the caller the session's tier, which a
// handler driven without the call middleware in front of it is: the answer
// then says what each param needs and that this session's tier does not serve
// it, and asks the operator to set the tier the instance has. It is nil when
// pruned names none.
func TierPrunedParamsRefusal(callName string, route ActionRoute, pruned []string, session edition.Tier, pinned, known bool) *mcp.CallToolResult {
	if len(pruned) == 0 {
		return nil
	}
	needs := make([]string, 0, len(pruned))
	for _, name := range pruned {
		needs = append(needs, fmt.Sprintf("param %q needs %s", name, TierRequired(route.TierPruned[paramPathPattern(name)])))
	}
	pronoun := "it"
	if len(pruned) > 1 {
		pronoun = "them"
	}
	clause := "this session's tier does not serve " + pronoun
	wayOut := "If the instance is licensed for " + pronoun + ", ask the operator to configure the tier it has with GITLAB_MCP_TIER or --tier."
	if known {
		clause = SessionTierClause(session, pinned)
		wayOut = TierWayOut(pinned)
	}
	return ErrorResult(fmt.Sprintf("%s: %s, and %s, so the action's schema at this tier leaves %s out and nothing was sent. %s Send the call without %s to run the action at this tier.",
		callName, strings.Join(needs, " and "), clause, pronoun, wayOut, pronoun))
}

// TierRequired names the lowest tier an action or a field is served at, as
// its spec or tag spells it ("premium" or "ultimate"), the way every tier
// refusal names it: "GitLab Premium or Ultimate", or "GitLab Ultimate".
func TierRequired(needs string) string {
	if edition.TierFromEdition(needs) == edition.Ultimate {
		return "GitLab Ultimate"
	}
	return "GitLab Premium or Ultimate"
}

// SessionTierClause says which tier the session was built for and how it was
// chosen: "this deployment is configured for GitLab Free" when an operator
// pinned it, "this instance's tier was detected as GitLab Free" when the
// server detected it, which is what lets the answer allow that the detection
// may be wrong (issue 956).
func SessionTierClause(session edition.Tier, pinned bool) string {
	if pinned {
		return "this deployment is configured for GitLab " + TierName(session)
	}
	return "this instance's tier was detected as GitLab " + TierName(session)
}

// TierWayOut is the way out every tier refusal ends with: only the operator
// can change the tier, so it asks the operator, to configure the tier the
// instance has where it was pinned, and to pin it where the detection was
// wrong.
func TierWayOut(pinned bool) string {
	if pinned {
		return "If the instance is licensed for it, ask the operator to configure the tier it has with GITLAB_MCP_TIER or --tier."
	}
	return "If the instance is licensed for it, the detection was wrong: ask the operator to pin the tier with GITLAB_MCP_TIER or --tier."
}

// TierName spells a tier as GitLab names it in prose.
func TierName(tier edition.Tier) string {
	switch tier {
	case edition.Premium:
		return "Premium"
	case edition.Ultimate:
		return "Ultimate"
	default:
		return "Free"
	}
}

// sessionTierKey is the context key the session's tier travels under.
type sessionTierKey struct{}

// sessionTier is the tier a session was built for and whether an operator
// pinned it.
type sessionTier struct {
	tier   edition.Tier
	pinned bool
}

// WithSessionTier returns ctx carrying the tier the session was built for and
// whether an operator pinned it, which the meta dispatcher words a refusal of
// a tier-pruned param with. The call middleware installs it on every call it
// passes, since the dispatcher is registered from a catalog shared by servers
// whose tier was pinned and servers whose tier was detected.
func WithSessionTier(ctx context.Context, tier edition.Tier, pinned bool) context.Context {
	return context.WithValue(ctx, sessionTierKey{}, sessionTier{tier: tier, pinned: pinned})
}

// sessionTierFrom is the tier ctx carries, and false when it carries none.
func sessionTierFrom(ctx context.Context) (tier edition.Tier, pinned, known bool) {
	carried, known := ctx.Value(sessionTierKey{}).(sessionTier)
	return carried.tier, carried.pinned, known
}
