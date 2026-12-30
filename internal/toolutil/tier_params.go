// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
)

// TierPrunedFields returns the input fields of rt an instance at tier, running
// build, does not serve ([FieldsAbove]), each with what it needs: the tier its
// `tier:` struct tag asks for ("premium" or "ultimate"), or
// [NeedsEnterpriseBuild] for one its `build:` tag gives to the Enterprise
// Edition build. It is nil when there are none. A field is named by its path
// in JSON names: weight at the root, filters.not.weight below two objects,
// allowed_to_push[].member_role_id in the entries of a list. Nothing below a
// field that is named is named again.
//
// They are what the catalog prunes from the action's served input schema at
// that tier, computed once when the catalog is built and carried on the route
// ([ActionRoute.TierPruned]), so a call sending one is refused with the tier
// it needs rather than sent, or refused as unknown (issue 1239).
func TierPrunedFields(rt reflect.Type, tier edition.Tier, build edition.Build) map[string]string {
	pruned := map[string]string{}
	collectTierPruned(rt, tier, build, "", nil, pruned)
	if len(pruned) == 0 {
		return nil
	}
	return pruned
}

// collectTierPruned adds to pruned the fields of rt, a struct or a pointer to
// one, that tier and build do not serve, and those of the structs and lists
// below it, each under prefix. within are the structs rt is a field of, which
// a type that holds itself would otherwise be walked through for ever.
func collectTierPruned(rt reflect.Type, tier edition.Tier, build edition.Build, prefix string, within []reflect.Type, pruned map[string]string) {
	if slices.Contains(within, rt) {
		return
	}
	within = append(slices.Clone(within), rt)
	above := FieldsAbove(rt, tier, build)
	for name, field := range jsonFieldTypes(rt) {
		if needs, isAbove := above[name]; isAbove {
			pruned[prefix+name] = needs
			continue
		}
		lists := 0
		for field.Kind() == reflect.Pointer || field.Kind() == reflect.Slice {
			if field.Kind() == reflect.Slice {
				lists++
			}
			field = field.Elem()
		}
		collectTierPruned(field, tier, build, prefix+name+strings.Repeat(listEntries, lists)+".", within, pruned)
	}
}

// TierPrunedInput returns everything the catalog prunes from the input schema
// of route for an instance at tier, running build: the fields the tags of its
// input type give to a higher tier or to the Enterprise Edition build
// ([TierPrunedFields]), and the members [ActionRoute.MemberNeeds] does. It is
// nil when there is nothing.
func TierPrunedInput(route ActionRoute, tier edition.Tier, build edition.Build) map[string]string {
	pruned := TierPrunedFields(route.InputType, tier, build)
	for path, needs := range route.MemberNeeds {
		if ServesNeed(needs, tier, build) {
			continue
		}
		if pruned == nil {
			pruned = map[string]string{}
		}
		pruned[path] = needs
	}
	return pruned
}

// ServesNeed reports whether an instance at tier, running build, serves what
// asks for needs, spelled as in [ActionRoute.TierPruned]: a tier, or
// [NeedsEnterpriseBuild].
func ServesNeed(needs string, tier edition.Tier, build edition.Build) bool {
	if needs == NeedsEnterpriseBuild {
		return build.Serving(tier, false) == edition.BuildEnterprise
	}
	return edition.TierFromEdition(needs) <= tier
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
// left out. A member [ActionRoute.MemberNeeds] names is refused whatever it
// holds, since the handler sends the null of one, which clears it, and a param
// or a list it names one value of only where it holds that value. A field of
// a list's entries is returned for the first [nestedParamsNamed] entries that
// give it.
//
// Every key and every entry of the params is met once, however many paths the
// route has, as in [MissingNestedParamsRefusal]: the instance settings have
// over two hundred, and a request body has room for hundreds of thousands of
// keys.
func TierPrunedParams(route ActionRoute, params map[string]any) []string {
	if len(route.TierPruned) == 0 {
		return nil
	}
	given, decodes := decodedParams(route, params)
	if !decodes {
		given = normalizeParamAliases(stripReservedKeys(params), route.InputType)
	}
	var reading prunedReading
	reading.object(newPrunedParams(route), given)
	slices.Sort(reading.given)
	return slices.Compact(reading.given)
}

// valueMark separates, in a path of [ActionRoute.TierPruned], a param of the
// input from the one value of it the path is about. No name of a param holds
// one, so the first is where the value starts, whatever the value holds.
const valueMark = "="

// ValuePath is the path of value among the ones param takes, for an instance
// that has the param and not that value of it: "sort=WEIGHT_ASC", or
// "linked_items.link_type=BLOCKS" below an object. A number is spelled in
// digits, "access_level=5" ([ActionRoute.MemberNeeds]).
func ValuePath(param, value string) string {
	return param + valueMark + value
}

// ListValuePath is [ValuePath] for one value of the list param is:
// "returned_fields[]=weight".
func ListValuePath(param, value string) string {
	return ValuePath(param+listEntries, value)
}

// CutValuePath splits a path of [ActionRoute.TierPruned] into the param and the
// value of it the path is about, and reports whether it is about one: a path
// that names a param whole comes back as it is.
func CutValuePath(path string) (param, value string, isValue bool) {
	return strings.Cut(path, valueMark)
}

// ValueNeeds spells needs, what each value of param asks for, by the path of
// each value ([ValuePath]), for [ActionRoute.WithMemberNeeds]. A list param is
// given with its entries, "types[]".
func ValueNeeds(param string, needs map[string]string) map[string]string {
	byPath := make(map[string]string, len(needs))
	for value, needed := range needs {
		byPath[ValuePath(param, value)] = needed
	}
	return byPath
}

// SpelledValue spells a value of a closed list the way a [ValuePath] does: a
// text as it is and a number in digits, whether a schema built in Go holds it
// as an integer or JSON decoded it into a float64.
func SpelledValue(value any) string {
	switch held := value.(type) {
	case string:
		return held
	case float64:
		return strconv.FormatFloat(held, 'f', -1, 64)
	default:
		return fmt.Sprint(value)
	}
}

// prunedParams are the paths of [ActionRoute.TierPruned] as a tree, one level
// for each object they go through: what they name in one object, by the
// [foldedParamName] of each name, since a key is matched to a field without
// regard to case, as encoding/json fills the handler's input. A name has more
// than one entry when some paths go through it as a list and others do not.
type prunedParams map[string][]*prunedParam

// prunedParam is one name of one object in the paths of
// [ActionRoute.TierPruned].
type prunedParam struct {
	// name is the param as the paths spell it, and isList reports that they go
	// through the entries of it.
	name   string
	isList bool
	// whole reports that a path ends here, and whateverItHolds that it is one
	// [ActionRoute.MemberNeeds] names, given by a value that says nothing too.
	whole, whateverItHolds bool
	// below is what the paths name in the object, or in each entry of the
	// list, that the param is.
	below prunedParams
	// values are the values of the param, or of an entry of the list, the paths
	// name ([ValuePath]), by the [foldedParamName] of each: one is found in any
	// case, since a handler may write it in GitLab's before it sends it.
	values map[string][]*prunedValue
	// numbers reports that one of values is a number, which is what a number a
	// call gives is worth spelling for.
	numbers bool
	// places counts the places of the param the reading has named, no more than
	// [nestedParamsNamed] of them.
	places int
}

// prunedValue is one value of a param in the paths of [ActionRoute.TierPruned]:
// how a place of it ends, and how many of them the reading has named, as in
// [prunedParam].
type prunedValue struct {
	suffix string
	places int
}

// newPrunedParams returns the tree of the paths route's instance does not
// serve.
func newPrunedParams(route ActionRoute) prunedParams {
	params := prunedParams{}
	for path := range route.TierPruned {
		name, value, isValue := CutValuePath(path)
		fields := strings.Split(name, ".")
		object := params
		for _, field := range fields[:len(fields)-1] {
			object = object.named(field).below
		}
		param := object.named(fields[len(fields)-1])
		if isValue {
			folded := foldedParamName(value)
			param.values[folded] = append(param.values[folded], &prunedValue{suffix: valueMark + value})
			_, notNumber := strconv.ParseFloat(value, 64)
			param.numbers = param.numbers || notNumber == nil
			continue
		}
		_, param.whateverItHolds = route.MemberNeeds[path]
		param.whole = true
	}
	return params
}

// named returns the param a segment of a path names, added when no path named
// it before.
func (params prunedParams) named(field string) *prunedParam {
	name, isList := strings.CutSuffix(field, listEntries)
	folded := foldedParamName(name)
	for _, param := range params[folded] {
		if param.name == name && param.isList == isList {
			return param
		}
	}
	param := &prunedParam{name: name, isList: isList, below: prunedParams{}, values: map[string][]*prunedValue{}}
	params[folded] = append(params[folded], param)
	return param
}

// prunedReading is one reading of a call's params against the [prunedParams]
// of its route.
type prunedReading struct {
	// at is where the object being read is, one step for each object and list
	// it is in, and empty for the params themselves.
	at []prunedStep
	// given are the places the call gives a pruned param at.
	given []string
}

// prunedStep is one step of a place: a param, and the entry of it when the
// path goes through its entries.
type prunedStep struct {
	param *prunedParam
	entry int
}

// object reads the members of object, each key once, against what the paths
// name in it.
func (r *prunedReading) object(params prunedParams, object map[string]any) {
	for key, value := range object {
		for _, param := range params[foldedParamName(key)] {
			r.param(param, value)
		}
	}
}

// param reads the value a call gives param. An object or a value sent for a
// list is its one entry, and a value below the root that says nothing gives the
// param only when a path names it whatever it holds. A path about one value is
// judged on each entry where it goes through them, and on the param itself
// where it does not.
func (r *prunedReading) param(param *prunedParam, value any) {
	if param.whole && (len(r.at) == 0 || param.whateverItHolds || !saysNothing(value)) {
		r.give(&param.places, prunedStep{param: param}, "")
	}
	if !param.isList {
		r.value(prunedStep{param: param}, value)
	}
	if len(param.below) == 0 && !param.isList {
		return
	}
	entries := []any{value}
	if list, ok := listValues(value); ok {
		entries = list
	}
	for index, entry := range entries {
		step := prunedStep{param: param, entry: index}
		if param.isList {
			r.value(step, entry)
		}
		member, isObject := entry.(map[string]any)
		if !isObject {
			continue
		}
		r.at = append(r.at, step)
		r.object(param.below, member)
		r.at = r.at[:len(r.at)-1]
	}
}

// value reads the value the last step holds against the ones the paths name of
// its param. Only a text or a number can be one of them, so nothing is spelled
// for an object, a list or a null, nor for a number where the paths name texts
// alone, since a request body has room for two million of them.
func (r *prunedReading) value(last prunedStep, value any) {
	if len(last.param.values) == 0 {
		return
	}
	switch value.(type) {
	case nil, map[string]any, []any:
		return
	case float64:
		if !last.param.numbers {
			return
		}
	}
	for _, named := range last.param.values[foldedParamName(SpelledValue(value))] {
		r.give(&named.places, last, named.suffix)
	}
}

// give adds the place at which the last step gives what the paths name, ended
// with suffix, for the first [nestedParamsNamed] of them, which places counts.
func (r *prunedReading) give(places *int, last prunedStep, suffix string) {
	if *places == nestedParamsNamed {
		return
	}
	*places++
	var place string
	for _, step := range append(slices.Clone(r.at), last) {
		place = joinParamPath(place, step.param.name)
		if step.param.isList {
			place += "[" + strconv.Itoa(step.entry) + "]"
		}
	}
	r.given = append(r.given, place+suffix)
}

// DropEmptyTierPruned removes from params, the params of a call to route as a
// client sent them, the members below their root that the served input schema
// left out, for a higher tier or for the Enterprise Edition build, and that say
// nothing, which are the ones [TierPrunedParams] lets through, and reports
// whether there was one. The schema refuses every member it does not hold,
// whatever its value, and the decoder an empty text or list where the member is
// of another type, so a caller that runs the call drops them before either
// reads the params. A member [ActionRoute.MemberNeeds] names is never one of
// them: its null is a value the handler sends, which the check refuses, and
// taking it out would answer a call that ran without it.
func DropEmptyTierPruned(route ActionRoute, params map[string]any) bool {
	if len(route.TierPruned) == 0 {
		return false
	}
	return newPrunedParams(route).dropEmpty(params, true)
}

// dropEmpty removes from object, and from the objects and the entries of the
// lists below it, what the paths name there and says nothing, and reports
// whether it removed one. Nothing is removed at the root, where a param is
// refused whatever it holds.
func (params prunedParams) dropEmpty(object map[string]any, atRoot bool) bool {
	dropped := false
	for key, value := range object {
		for _, param := range params[foldedParamName(key)] {
			if param.whole && !param.whateverItHolds && !atRoot && saysNothing(value) {
				delete(object, key)
				dropped = true
				continue
			}
			if len(param.below) == 0 {
				continue
			}
			entries, isList := value.([]any)
			if !isList {
				entries = []any{value}
			}
			for _, entry := range entries {
				member, _ := entry.(map[string]any)
				if param.below.dropEmpty(member, false) {
					dropped = true
				}
			}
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
		roots = append(roots, prunedRoot(path))
	}
	slices.Sort(roots)
	return slices.Compact(roots)
}

// DroppableRoots returns, sorted, the names of the root params a member
// [DropEmptyTierPruned] takes out of a call to route sits in. A call that
// names none of them is sent as it came, so its params are not worth decoding
// again: a param the route lacks one value of has no such member.
func DroppableRoots(route ActionRoute) []string {
	var roots []string
	for path := range route.TierPruned {
		_, _, isValue := CutValuePath(path)
		_, whateverItHolds := route.MemberNeeds[path]
		if root := prunedRoot(path); !isValue && !whateverItHolds && root != path {
			roots = append(roots, root)
		}
	}
	slices.Sort(roots)
	return slices.Compact(roots)
}

// prunedRoot returns the name of the root param a path of
// [ActionRoute.TierPruned] is or sits in.
func prunedRoot(path string) string {
	if end := strings.IndexAny(path, ".["+valueMark); end >= 0 {
		return path[:end]
	}
	return path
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
//
// A param only an Enterprise Edition build has is worded with the build
// instead ([SessionBuildClause], [BuildWayOut]), since no tier serves it and
// no license is needed for it; a call sending both kinds is told both.
//
// It ends with the call sent without the params, or with another value where
// the call gives a param a value it cannot have here ([ValuePath]), which a
// param the action requires cannot go without, or with what the route says to
// do instead where that call would do something else than was asked
// ([ActionRoute.InsteadOfPruned]).
func TierPrunedParamsRefusal(callName string, route ActionRoute, pruned []string, served edition.Served, known bool) *mcp.CallToolResult {
	if len(pruned) == 0 {
		return nil
	}
	needs := make([]string, 0, len(pruned))
	byTier, byBuild := false, false
	for _, name := range pruned {
		needed := route.TierPruned[paramPathPattern(name)]
		needs = append(needs, fmt.Sprintf("param %q needs %s", name, TierRequired(needed)))
		byBuild = byBuild || needed == NeedsEnterpriseBuild
		byTier = byTier || needed != NeedsEnterpriseBuild
	}
	pronoun := "it"
	if len(pruned) > 1 {
		pronoun = "them"
	}
	var clauses, waysOut []string
	if byTier {
		clause, wayOut := "this session's tier does not serve "+pronoun, "If the instance is licensed for "+pronoun+", ask the operator to configure the tier it has with GITLAB_MCP_TIER or --tier."
		if known {
			clause, wayOut = SessionTierClause(served), TierWayOut(served)
		}
		clauses, waysOut = append(clauses, clause), append(waysOut, wayOut)
	}
	if byBuild && (!byTier || served.Build != edition.BuildCommunity) {
		clauses, waysOut = append(clauses, SessionBuildClause(served.Build)), append(waysOut, BuildWayOut(served.Build))
	}
	schema, run := "the action's schema at this tier leaves", "run the action at this tier"
	if byBuild || served.Build == edition.BuildCommunity {
		schema, run = "the action's schema leaves", "run the action on this instance"
	}
	instead := insteadOfPruned(route, pruned)
	if len(instead) == 0 {
		instead = []string{fmt.Sprintf("%s to %s.", insteadOfNothing(pruned, pronoun), run)}
	}
	return ErrorResult(fmt.Sprintf("%s: %s, and %s, so %s %s out and nothing was sent. %s %s",
		callName, strings.Join(needs, " and "), strings.Join(clauses, " and "), schema, pronoun, strings.Join(waysOut, " "), strings.Join(instead, " ")))
}

// insteadOfNothing is what a refusal says to send where the route says nothing
// of it: the call without the params pruned names, which pronoun stands for, or
// another value where each is one value of a param that takes one.
func insteadOfNothing(pruned []string, pronoun string) string {
	if slices.ContainsFunc(pruned, func(path string) bool {
		param, _, isValue := CutValuePath(path)
		return !isValue || strings.HasSuffix(param, "]")
	}) {
		return "Send the call without " + pronoun
	}
	return "Send a value the action's schema lists"
}

// insteadOfPruned returns what the route says to do without the pruned params
// a call gave, once for each param and in their order
// ([ActionRoute.InsteadOfPruned]). It is nil when the route says nothing.
func insteadOfPruned(route ActionRoute, pruned []string) []string {
	var instead []string
	for _, path := range pruned {
		if way := route.InsteadOfPruned[prunedRoot(paramPathPattern(path))]; way != "" && !slices.Contains(instead, way) {
			instead = append(instead, way)
		}
	}
	return instead
}

// TierRequired names what an action or a field needs, as its spec or tag
// spells it ("premium", "ultimate" or [NeedsEnterpriseBuild]), the way every
// refusal names it: "GitLab Premium or Ultimate", "GitLab Ultimate", or
// "GitLab Enterprise Edition".
func TierRequired(needs string) string {
	switch {
	case needs == NeedsEnterpriseBuild:
		return "GitLab Enterprise Edition"
	case edition.TierFromEdition(needs) == edition.Ultimate:
		return "GitLab Ultimate"
	default:
		return "GitLab Premium or Ultimate"
	}
}

// SessionTierClause says which tier the session was built for and how it was
// chosen: "this deployment is configured for GitLab Free" when an operator
// pinned it, "this instance's tier was detected as GitLab Free" when the
// server detected it, which is what lets the answer allow that the detection
// may be wrong (issue 956). On a Community Edition instance it says that
// instead, since that is why the tier is Free whatever was pinned and nothing
// a license could change.
func SessionTierClause(served edition.Served) string {
	if served.Build == edition.BuildCommunity {
		return "this GitLab is Community Edition, which takes no license"
	}
	if served.Pinned {
		return "this deployment is configured for GitLab " + TierName(served.Tier)
	}
	return "this instance's tier was detected as GitLab " + TierName(served.Tier)
}

// TierWayOut is the way out every tier refusal ends with: only the operator
// can change the tier, so it asks the operator, to configure the tier the
// instance has where it was pinned, and to pin it where the detection was
// wrong. A Community Edition instance has no tier to configure, so there it
// says which GitLab has what was asked for.
func TierWayOut(served edition.Served) string {
	if served.Build == edition.BuildCommunity {
		return "GitLab Enterprise Edition has it with a license for that tier."
	}
	if served.Pinned {
		return "If the instance is licensed for it, ask the operator to configure the tier it has with GITLAB_MCP_TIER or --tier."
	}
	return "If the instance is licensed for it, the detection was wrong: ask the operator to pin the tier with GITLAB_MCP_TIER or --tier."
}

// SessionBuildClause says why a session is not served what only an Enterprise
// Edition build has: the instance is Community Edition, or nothing has said
// which of the two it is.
func SessionBuildClause(build edition.Build) string {
	if build == edition.BuildCommunity {
		return "this GitLab is Community Edition, which does not have it"
	}
	return "this server could not read whether this GitLab is Community or Enterprise Edition"
}

// BuildWayOut is the way out a refusal over the build ends with. An instance
// that is Community Edition has none but another GitLab, so it says that no
// license is needed there, which keeps the reader from asking for one. One
// that did not say which it is may answer later, and answers a token that may
// read its version.
func BuildWayOut(build edition.Build) string {
	if build == edition.BuildCommunity {
		return "GitLab Enterprise Edition has it, without a license as well."
	}
	return "The server asks the instance again while it runs; if this answer stays, ask the operator for a token that may read the instance's version."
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

// WithSessionTier returns ctx carrying what the session was built for, the
// tier, whether an operator pinned it and the build, which the meta dispatcher
// words a refusal of a pruned param with. The call middleware installs it on
// every call it passes, since the dispatcher is registered from a catalog
// shared by servers whose tier was pinned and servers whose tier was detected.
func WithSessionTier(ctx context.Context, served edition.Served) context.Context {
	return context.WithValue(ctx, sessionTierKey{}, served)
}

// sessionTierFrom is what ctx says the session was built for, and false when
// it says nothing.
func sessionTierFrom(ctx context.Context) (served edition.Served, known bool) {
	served, known = ctx.Value(sessionTierKey{}).(edition.Served)
	return served, known
}
