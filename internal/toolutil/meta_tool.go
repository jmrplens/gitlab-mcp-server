// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/mcpotel"
)

const (
	// minInt64AsFloat is math.MinInt64 exactly, and the bound is inclusive:
	// -2^63 is a power of two, so a float64 holds it without rounding and the
	// conversion back to int64 is exact. It is the constant converted rather
	// than a negation written here, which at package level sits in no block
	// Go's coverage counts.
	minInt64AsFloat = float64(math.MinInt64)
	// maxInt64AsFloatExclusive is 2^63, the smallest float64 an int64 cannot
	// hold. There is no representable float64 between math.MaxInt64 and it:
	// float64(math.MaxInt64) rounds *up* to 2^63, so a bound written as
	// float64(1<<63 - 1) and compared with > admits 2^63 itself and the
	// int64 conversion that follows overflows. Compare with >= instead.
	maxInt64AsFloatExclusive = float64(1 << 63)
	invalidActionParamsError = "invalid params for this action: %w"
)

// MetaToolInput is the common input for all meta-tools.
// The LLM sends an action name and a params object; the dispatcher
// routes to the underlying handler function and deserializes params
// into the action-specific input struct.
type MetaToolInput struct {
	Action string         `json:"action" jsonschema:"Action to perform. See the tool description for available actions and their parameters."`
	Params map[string]any `json:"params,omitempty" jsonschema:"Action-specific parameters as a JSON object. See the tool description for required/optional fields per action."`
}

// ActionFunc is a handler that receives raw params and returns a result or error.
type ActionFunc func(ctx context.Context, params map[string]any) (any, error)

// ActionRoute pairs an action handler with metadata about its behavior.
// Used by meta-tools to carry per-route destructive classification
// without string parsing. OutputSchema holds the JSON Schema for the
// action's typed output. InputSchema holds the JSON Schema for the action's
// typed params (nil for routes constructed via the untyped Route and
// DestructiveRoute constructors).
//
// A route is two things with different lifetimes. Its metadata (the schemas,
// the guidance, the aliases) depends on nothing but the action, and a catalog
// cached per configuration shares it between every server in the process; the
// schema maps are frozen, and a consumer that needs to change one copies it
// first (see [DeriveSchema]). Its Handler is bound to one GitLab client, and
// so to one credential. Bind is what joins the two: the RouteAction family
// sets it to rebuild the handler for any client, and [ActionRoute.BindTo]
// pairs the shared metadata with a handler for the client at hand. A route
// with no Bind has a handler that captured no client and is served as is.
//
// Replacing Handler directly breaks that pairing silently: the shared catalog
// would rebind to the constructor's plain handler and drop whatever the
// replacement added. [ActionRoute.WrapHandler] and
// [ActionRoute.WithBoundHandler] change the handler and its binder together,
// and [ValidateRouteBinding] refuses a route whose two halves disagree.
type ActionRoute struct {
	Handler ActionFunc
	// Bind builds the handler for a client. Nil means the handler depends on
	// no client and is shared as it is.
	Bind func(*gitlabclient.Client) ActionFunc
	// boundHandler is the handler the binder installed, kept so
	// [ValidateRouteBinding] can tell whether Handler is still that one. It
	// is set only by the constructors and the two rebinding helpers, which
	// is the point: a direct assignment to Handler cannot update it.
	boundHandler ActionFunc
	Destructive  bool
	// DestructiveEffect says what one call of a destructive action destroys
	// beyond what the action's name says, for the refusal of a call nobody
	// has confirmed. Nil for an action that declares none: its refusal then
	// names the action alone, even where an argument widens what is lost, as
	// hard_delete does on enterprise_user.delete. See
	// [ActionRoute.WithDestructiveEffect].
	DestructiveEffect DestructiveEffect
	InputType         reflect.Type
	OutputType        reflect.Type
	InputSchema       map[string]any
	OutputSchema      map[string]any
	ParameterGuidance map[string]ParameterGuidance
	Aliases           []string
	// CompatibilityAliases are the historical spellings that resolve to this
	// action, lowercased, taken from the action's compatibility policy by the
	// catalog. They travel on the route because the dispatcher sees the route
	// and not the spec: [NormalizeActionAlias] answers out of the group's own
	// route map, and a table kept beside that map cannot know which of its
	// entries the group owns. Aliases above is the search list, which is a
	// different question and is never resolved as a call.
	CompatibilityAliases []string
	Tags                 []string
	Usage                string
	RelatedActions       []string
	// EmbeddedResource is the canonical resource URI template the dispatchers
	// expand from the call's parameters and embed in a successful result. The
	// catalog sets it from the action's spec when the spec's policy embeds.
	EmbeddedResource string
	// ContentKind is the content kind of the action's result, which
	// [FinishToolResult] turns into the annotation every text block of the
	// result carries through [AnnotationsForContentKind]. The catalog sets it
	// to what [ResolveContentKind] answers for the spec, the declared kind or
	// the derived one, so the kind and the served annotation are one value.
	ContentKind string
	// ActionID is the canonical catalog ID of the action this route runs,
	// such as issue.list. The catalog sets it, and so does the projection of a
	// standalone utility, for the same reason the fields above travel here:
	// the dispatchers see the route and not the catalog, and what a
	// fine-grained session may run is decided by that ID ([FineGrainedRefusal],
	// [FineGrainedNotes]). Empty on a route no catalog projected, which
	// nothing decides.
	ActionID string
	// TierPruned are the input fields, by their path in JSON names
	// ("weight", "filters.not.weight", "allowed_to_push[].member_role_id"),
	// the catalog pruned from InputSchema because their `tier:` tag asks for a
	// tier above the one the catalog was built at, each with that tier, or
	// because their `build:` tag asks for something else of the instance, such
	// as [NeedsEnterpriseBuild] or [NeedsGitLabDotCom], each with that need
	// ([TierPrunedFields]). The catalog sets it once, when it prunes, so a
	// dispatcher refuses a call sending one with what it needs before
	// anything is sent, rather than decode it into InputType, where the field
	// still exists, and send it (issue 1239). It is frozen and shared like the
	// schemas.
	TierPruned map[string]string
	// UnsentOutput are the output fields, spelled as TierPruned spells the
	// input's, that the build of the instance never sends and OutputType writes
	// even when it holds nothing ([UnsentOutputFields]). The catalog sets it when
	// it prunes them from OutputSchema, and [FinishToolResult] leaves them out of
	// the answer, which would otherwise state false, 0 or null for a setting a
	// Community Edition does not have, or one only GitLab.com answers with. It
	// is frozen and shared like the schemas.
	UnsentOutput map[string]bool
	// MemberNeeds are the members of a free-form object the input takes that
	// not every instance has, by their path ("settings.maintenance_mode"),
	// each with what it needs as TierPruned spells it. A `tier:` or `build:`
	// tag says it of a field of the input type, and a key of a map has no
	// field to carry one. No tag reaches one value of a param closed by an enum
	// either, so one is named here too, by [ValuePath], or by [ListValuePath]
	// where the param is a list of them. The domain declares
	// them ([ActionRoute.WithMemberNeeds]) and the catalog adds to TierPruned the
	// ones its tier or build does not serve ([TierPrunedInput]). It is frozen and
	// shared like the schemas.
	MemberNeeds map[string]string
	// InsteadOfPruned says, by the name of a root param, what a caller does
	// where the instance does not serve it or something inside it: the param
	// that says the same there, or what the call would do without it. A
	// refusal of that param ends with it, in place of the advice to send the
	// call without the param ([TierPrunedParamsRefusal]), which is wrong of a
	// param that restricts something: the call then succeeds and restricts
	// less. The domain declares them ([ActionRoute.WithInsteadOfPruned]).
	InsteadOfPruned map[string]string
	// enumGuarded records that the handler already refuses a value outside
	// an enum no served schema carries ([guardUnservableEnums]), so a spec
	// rebuilt from this route does not wrap the handler a second time.
	enumGuarded bool
}

// ParameterGuidance carries compact model-facing hints for parameters that are
// easy to confuse across similar GitLab actions.
type ParameterGuidance struct {
	SemanticRole     string   `json:"semantic_role,omitempty"`
	ValueSource      string   `json:"value_source,omitempty"`
	CommonConfusions []string `json:"common_confusions,omitempty"`
	ExampleBinding   string   `json:"example_binding,omitempty"`
}

// WithParameterGuidance returns a copy of route with merged parameter guidance.
func (route ActionRoute) WithParameterGuidance(guidance map[string]ParameterGuidance) ActionRoute {
	route.ParameterGuidance = mergeActionSpecGuidance(route.ParameterGuidance, guidance)
	return route
}

// WithMemberNeeds returns a copy of route whose input takes the members needs
// names only where the instance has what each asks for ([ActionRoute.MemberNeeds]),
// beside the ones the route already named.
func (route ActionRoute) WithMemberNeeds(needs map[string]string) ActionRoute {
	merged := make(map[string]string, len(route.MemberNeeds)+len(needs))
	maps.Copy(merged, route.MemberNeeds)
	maps.Copy(merged, needs)
	route.MemberNeeds = merged
	return route
}

// WithInsteadOfPruned returns a copy of route whose refusal of a param the
// instance does not serve ends with what instead says of it
// ([ActionRoute.InsteadOfPruned]).
func (route ActionRoute) WithInsteadOfPruned(instead map[string]string) ActionRoute {
	route.InsteadOfPruned = instead
	return route
}

// WithAliases returns a copy of route with additional search aliases.
func (route ActionRoute) WithAliases(aliases ...string) ActionRoute {
	route.Aliases = appendNormalizedRouteStrings(route.Aliases, aliases...)
	return route
}

// WithTags returns a copy of route with additional search tags.
func (route ActionRoute) WithTags(tags ...string) ActionRoute {
	route.Tags = appendNormalizedRouteStrings(route.Tags, tags...)
	return route
}

// WithUsage returns a copy of route with a short model-facing usage hint.
func (route ActionRoute) WithUsage(usage string) ActionRoute {
	route.Usage = strings.TrimSpace(usage)
	return route
}

// WithRelatedActions returns a copy of route with related canonical action IDs.
//
// The parameter is named related because cmd/audit_action_ids follows a
// parameter out to its callers only under a name beginning with related, and
// so judges the IDs where each caller writes them.
func (route ActionRoute) WithRelatedActions(related ...string) ActionRoute {
	route.RelatedActions = appendNormalizedRouteStrings(route.RelatedActions, related...)
	return route
}

// ActionMap maps action names to their route definitions (handler + metadata).
type ActionMap map[string]ActionRoute

// NormalizeActionAlias returns the action a historical spelling stands for on
// the meta-tool the call was sent to, and the spelling itself when the tool
// claims none.
//
// The aliases are the ones the group's own routes carry
// ([ActionRoute.CompatibilityAliases]), projected by the catalog from each
// action's compatibility policy, which is `internal/tools/actioncompat` and so
// the one table the dynamic surface resolves against too. There used to be a
// second table in this file, keyed by legacy spelling and valued by canonical
// ID; a route map is keyed by bare action names, so every dotted value in it
// could never be found and about ninety of its ninety-three entries were
// unreachable. `milestone.get` was in that table and resolved on no surface.
//
// An action the tool routes is returned as it is. An alias is another spelling
// of one action, and a name the tool already routes is an action of its own:
// rewriting it runs a different handler than the one the caller named. That is
// what group_board_list did on a licensed instance, where epic_board_list also
// exists on gitlab_group and the alias turned a request for the group's issue
// boards into its epic boards.
//
// An alias two of the group's own actions claim is left alone rather than
// resolved to whichever the map iteration reached first. The catalog refuses
// such a group, so this only guards a route map assembled by hand.
func NormalizeActionAlias(action string, routes ActionMap) string {
	if action == "" {
		return action
	}
	if _, routed := routes[action]; routed {
		return action
	}
	alias := strings.ToLower(strings.TrimSpace(action))
	if alias == "" {
		return action
	}
	matched := ""
	for name, route := range routes {
		if !slices.Contains(route.CompatibilityAliases, alias) {
			continue
		}
		// A map visits each name once, so a second match is a second action.
		if matched != "" {
			return action
		}
		matched = name
	}
	if matched == "" {
		return action
	}
	return matched
}

// NormalizeActionAliasForParams returns the canonical action name for aliases
// that depend on the submitted parameter shape.
func NormalizeActionAliasForParams(toolName, action string, params map[string]any, routes ActionMap) string {
	return normalizeActionAliasForParams(toolName, action, params, routes)
}

func normalizeActionAliasForParams(toolName, action string, params map[string]any, routes ActionMap) string {
	if toolName != "gitlab_environment" || action != "get" {
		return action
	}
	if _, exists := routes["protected_get"]; !exists || !hasProtectedEnvironmentNameParam(params) {
		return action
	}
	return "protected_get"
}

func hasProtectedEnvironmentNameParam(params map[string]any) bool {
	if len(params) == 0 {
		return false
	}
	if _, ok := params["environment"]; ok {
		return true
	}
	value, ok := params["environment_id"].(string)
	if !ok {
		return false
	}
	_, err := integerFromString(strings.TrimSpace(value))
	return err != nil
}

// ParamValidationError marks parameter decoding failures that should be
// surfaced as recoverable tool errors instead of protocol errors.
type ParamValidationError struct {
	Err error
}

// Error returns the underlying validation error message.
func (e *ParamValidationError) Error() string {
	if e == nil || e.Err == nil {
		return "invalid params"
	}
	return e.Err.Error()
}

// Unwrap returns the underlying validation error.
func (e *ParamValidationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func cloneRouteStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	return append([]string(nil), values...)
}

func appendNormalizedRouteStrings(existing []string, values ...string) []string {
	// slices.Concat allocates a new slice, so the caller's existing slice is
	// never appended into, and its length is the exact upper bound for the two
	// collections below.
	all := slices.Concat(existing, values)
	merged := make([]string, 0, len(all))
	seen := make(map[string]struct{}, len(all))
	for _, value := range all {
		value = strings.TrimSpace(strings.ToLower(value))
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		merged = append(merged, value)
	}
	if len(merged) == 0 {
		return nil
	}
	return merged
}

func cloneParameterGuidanceMap(guidance map[string]ParameterGuidance) map[string]ParameterGuidance {
	if len(guidance) == 0 {
		return nil
	}
	out := make(map[string]ParameterGuidance, len(guidance))
	for name, item := range guidance {
		item.CommonConfusions = append([]string(nil), item.CommonConfusions...)
		out[name] = item
	}
	return out
}

// BindTo returns the route with its handler rebuilt for client. A route whose
// Bind is nil captured no client and is returned unchanged. The metadata is
// shared with the receiver, not copied: it is the same action.
func (route ActionRoute) BindTo(client *gitlabclient.Client) ActionRoute {
	if route.Bind == nil {
		return route
	}
	return route.withBoundHandler(route.Bind(client))
}

// WrapHandler returns the route with wrap applied to its handler, now and on
// every later rebinding. Use it where a domain decorates the constructor's
// handler, such as turning a 404 into a structured not-found result: wrap
// receives the handler to decorate and returns the decorated one.
func (route ActionRoute) WrapHandler(wrap func(next ActionFunc) ActionFunc) ActionRoute {
	if bind := route.Bind; bind != nil {
		route.Bind = func(client *gitlabclient.Client) ActionFunc {
			return wrap(bind(client))
		}
	}
	return route.withBoundHandler(wrap(route.Handler))
}

// WithBoundHandler returns the route with a handler that bind builds for
// client, and with bind recorded so a shared catalog can build the same
// handler for any other client. Use it where the replacement handler needs
// the client itself rather than only the handler it replaces.
func (route ActionRoute) WithBoundHandler(client *gitlabclient.Client, bind func(*gitlabclient.Client) ActionFunc) ActionRoute {
	route.Bind = bind
	return route.withBoundHandler(bind(client))
}

// withBoundHandler installs handler as the route's handler and records it
// as the one the binder produced.
func (route ActionRoute) withBoundHandler(handler ActionFunc) ActionRoute {
	route.Handler = handler
	route.boundHandler = handler
	return route
}

// ValidateRouteBinding reports a route whose handler was replaced without
// its binder being replaced with it. Such a route serves the replacement on
// the server it was built for and the constructor's plain handler on every
// server a shared catalog rebinds it to, which is a defect no test of the
// domain package can see, since the package tests the route as it built it.
// The check is exact: the handler in place must be the very closure the
// binder installed, compared by identity rather than by the code it runs,
// because the compiler gives an inlined copy of a function literal a closure
// of its own.
//
// A route with no binder at all passes here, because this compares the two
// halves against each other and there is nothing to compare. Whether a route
// is allowed to have no binder is a question about where the route lives, and
// is answered where that is known: the catalog requires one of every action
// but the dynamic controllers, which close over a registry rather than a
// client.
func ValidateRouteBinding(route ActionRoute) error {
	if route.Bind == nil || route.Handler == nil {
		return nil
	}
	if funcIdentity(route.Handler) != funcIdentity(route.boundHandler) {
		return errors.New("route handler was replaced without its binder: use ActionRoute.WrapHandler or ActionRoute.WithBoundHandler so a shared catalog can rebind it")
	}
	return nil
}

// funcIdentity returns the address of the closure object behind a handler
// value, which is unique to that closure instance. A func value is a pointer
// to its closure, so reading the value's first word yields it; reflect's
// Pointer method would dereference that once more and return the code
// pointer instead, which is what makes two instances of one literal look
// alike.
func funcIdentity(fn ActionFunc) uintptr {
	if fn == nil {
		return 0
	}
	return *(*uintptr)(unsafe.Pointer(&fn))
}

// Route creates a non-destructive ActionRoute without an output schema.
func Route(fn ActionFunc) ActionRoute {
	return ActionRoute{Handler: fn, Destructive: false}
}

// DestructiveRoute creates a destructive ActionRoute without an output schema.
func DestructiveRoute(fn ActionFunc) ActionRoute {
	return ActionRoute{Handler: fn, Destructive: true}
}

// RouteFunc wraps a typed function as a non-destructive ActionRoute without a
// GitLab client dependency and attaches input and output schemas.
func RouteFunc[T, R any](fn func(ctx context.Context, input T) (R, error)) ActionRoute {
	inputType := reflect.TypeFor[T]()
	return ActionRoute{
		Handler: func(ctx context.Context, params map[string]any) (any, error) {
			input, err := UnmarshalParams[T](params)
			if err != nil {
				var zero R
				return zero, err
			}
			return fn(ctx, input)
		},
		Destructive:  false,
		InputType:    inputType,
		InputSchema:  inputSchemaForType(inputType),
		OutputType:   reflect.TypeFor[R](),
		OutputSchema: schemaForType(reflect.TypeFor[R]()),
	}
}

// RouteRequestFunc wraps a typed request-aware function as a non-destructive
// ActionRoute without a GitLab client dependency and attaches schemas.
func RouteRequestFunc[T, R any](fn func(ctx context.Context, req *mcp.CallToolRequest, input T) (R, error)) ActionRoute {
	inputType := reflect.TypeFor[T]()
	return ActionRoute{
		Handler: func(ctx context.Context, params map[string]any) (any, error) {
			input, err := UnmarshalParams[T](params)
			if err != nil {
				var zero R
				return zero, err
			}
			return fn(ctx, RequestFromContext(ctx), input)
		},
		Destructive:  false,
		InputType:    inputType,
		InputSchema:  inputSchemaForType(inputType),
		OutputType:   reflect.TypeFor[R](),
		OutputSchema: schemaForType(reflect.TypeFor[R]()),
	}
}

// DestructiveFunc wraps a typed function as a destructive ActionRoute without a
// GitLab client dependency and attaches input and output schemas.
func DestructiveFunc[T, R any](fn func(ctx context.Context, input T) (R, error)) ActionRoute {
	route := RouteFunc(fn)
	route.Destructive = true
	return route
}

// outputSchemaCache stores reflected output schemas by Go type to avoid
// regenerating identical JSON Schemas for every route registration.
//
// Single-flight, and that matters here rather than being tidiness: the map a
// build produces is registered with [ShareSchema] and lives for the process,
// so two configurations reflecting one type at the same moment used to
// register two identical maps, both permanent, and the loser's copy was still
// returned and embedded in its catalog's routes. Every transform downstream
// then memoized twice, which is a silent partial loss of exactly the sharing
// these caches exist for.
var (
	outputSchemaCache OnceMap[reflect.Type, map[string]any]
	inputSchemaCache  OnceMap[reflect.Type, map[string]any]
)

// schemaForType generates a JSON Schema map for the given reflect.Type
// and caches the result. Returns nil on error (best-effort); the failure is
// memoized with everything else, since reflecting one type is deterministic
// and a retry would fail the same way.
func schemaForType(rt reflect.Type) map[string]any {
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	return outputSchemaCache.Load(rt, func() map[string]any { return buildSchemaForType(rt) })
}

// schemaToJSON and schemaFromJSON are the round trip a reflected schema takes
// into the map every surface publishes. A schema jsonschema-go reflected from
// a Go type always marshals, since its MarshalJSON writes nothing but JSON's
// own kinds, and what it writes is an object, which always decodes into a
// map; so the branches reading their errors guard against a library change
// no input can bring about. They are package variables so a test can take
// those branches.
var (
	schemaToJSON   = json.Marshal
	schemaFromJSON = json.Unmarshal
)

// buildSchemaForType reflects one type into a shared JSON Schema map.
func buildSchemaForType(rt reflect.Type) map[string]any {
	schema, err := jsonschema.ForType(rt, schemaForOptions())
	if err != nil {
		return nil
	}
	data, marshalErr := schemaToJSON(schema)
	if marshalErr != nil {
		return nil
	}
	var m map[string]any
	if schemaFromJSON(data, &m) != nil {
		return nil
	}
	normalizeSchemaDescriptions(m)
	// Cached for the process, so shared: every transform of it can be
	// memoized by its address (see ShareSchema).
	ShareSchema(m)
	return m
}

func normalizeSchemaDescriptions(node any) {
	switch typed := node.(type) {
	case map[string]any:
		if description, ok := typed["description"].(string); ok {
			typed["description"] = strings.TrimSuffix(description, ",required")
		}
		for _, value := range typed {
			normalizeSchemaDescriptions(value)
		}
	case []any:
		for _, value := range typed {
			normalizeSchemaDescriptions(value)
		}
	}
}

// inputSchemaForType returns the reflected input schema for a type: the
// output schema with the write-only secret fields marked and the required
// list replaced by the one the Go tags declare. Shared and single-flighted
// for the reason [outputSchemaCache] gives.
func inputSchemaForType(rt reflect.Type) map[string]any {
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	return inputSchemaCache.Load(rt, func() map[string]any { return buildInputSchemaForType(rt) })
}

// buildInputSchemaForType builds what [inputSchemaForType] memoizes.
func buildInputSchemaForType(rt reflect.Type) map[string]any {
	baseSchema := schemaForType(rt)
	if baseSchema == nil {
		return nil
	}
	schema := cloneSchemaMap(baseSchema)
	markWriteOnlySecretFields(schema, rt)
	if required := requiredJSONFieldNames(rt); len(required) > 0 {
		schema["required"] = required
	} else {
		delete(schema, "required")
	}
	ShareSchema(schema)
	return schema
}

// FieldTiers returns a map from top-level JSON field name to the minimum
// licensing tier declared via the `tier:"premium"` / `tier:"ultimate"` struct
// tag on the input/output type rt. Fields without a tier tag (the common case,
// Free) are omitted. Anonymous embedded structs are flattened, mirroring the
// JSON field promotion encoding/json applies. The result drives
// per-instance-tier schema pruning so Free/Premium instances never see fields
// that require a higher tier, at every depth ([TierPrunedFields]).
func FieldTiers(rt reflect.Type) map[string]string {
	return fieldTags(rt, "tier")
}

// FieldBuilds returns a map from top-level JSON field name to what the `build:`
// struct tag on the input/output type rt says the field needs of the instance,
// read as [FieldTiers] reads its own tag: [NeedsEnterpriseBuild] or one of the
// needs beside it. The tag marks a field no tier can express: a Community
// Edition instance and an Enterprise Edition one without a license are both
// served at Free, and only the second takes a field of that build, while
// GitLab.com alone takes some whatever the tier (ADR-0028).
func FieldBuilds(rt reflect.Type) map[string]string {
	return fieldTags(rt, "build")
}

// FieldsAbove returns the top-level JSON fields of rt an instance at tier,
// running build, does not serve, each with what it needs, as its `tier:` or its
// `build:` tag spells it ([ServesNeed]). It is empty when the instance serves
// them all.
func FieldsAbove(rt reflect.Type, tier edition.Tier, build edition.Build) map[string]string {
	above := map[string]string{}
	for _, tagged := range []map[string]string{FieldTiers(rt), FieldBuilds(rt)} {
		for name, needs := range tagged {
			if !ServesNeed(needs, tier, build) {
				above[name] = needs
			}
		}
	}
	return above
}

// fieldTags returns, lowercased, the struct tag called key of every top-level
// JSON field of rt that carries it, and nil when none does. Anonymous embedded
// structs are flattened, mirroring the field promotion encoding/json applies.
func fieldTags(rt reflect.Type, key string) map[string]string {
	if rt == nil {
		return nil
	}
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	if rt.Kind() != reflect.Struct {
		return nil
	}
	tags := map[string]string{}
	for field := range rt.Fields() {
		if field.PkgPath != "" && !field.Anonymous {
			continue
		}
		jsonName := jsonFieldName(field)
		if jsonName == "-" {
			continue
		}
		if field.Anonymous && jsonName == "" {
			maps.Copy(tags, fieldTags(field.Type, key))
			continue
		}
		if tag := strings.TrimSpace(field.Tag.Get(key)); tag != "" {
			tags[jsonName] = strings.ToLower(tag)
		}
	}
	if len(tags) == 0 {
		return nil
	}
	return tags
}

func requiredJSONFieldNames(rt reflect.Type) []string {
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	if rt.Kind() != reflect.Struct {
		return nil
	}
	var names []string
	for field := range rt.Fields() {
		if field.PkgPath != "" && !field.Anonymous {
			continue
		}
		jsonName := jsonFieldName(field)
		if jsonName == "-" {
			continue
		}
		if field.Anonymous && jsonName == "" {
			names = append(names, requiredJSONFieldNames(field.Type)...)
			continue
		}
		// jsonFieldName answers "" only for the untagged embed handled above,
		// so every field that reaches here has a name.
		if jsonSchemaTagHasRequired(field.Tag.Get("jsonschema")) {
			names = append(names, jsonName)
		}
	}
	sort.Strings(names)
	return names
}

func jsonFieldName(field reflect.StructField) string {
	name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
	if name != "" {
		return name
	}
	if field.Anonymous {
		return ""
	}
	return field.Name
}

func jsonSchemaTagHasRequired(tag string) bool {
	for part := range strings.SplitSeq(tag, ",") {
		if strings.TrimSpace(part) == "required" {
			return true
		}
	}
	return false
}

// SchemaForRoute returns the cached output schema for type R.
// Exported for use by gen_llms and audit tools.
func SchemaForRoute[R any]() map[string]any {
	return schemaForType(reflect.TypeFor[R]())
}

// requestContextKey is the context key for storing the MCP request in
// action handler contexts. Used by WrapActionWithRequest to pass the
// CallToolRequest to handlers that need it (e.g., for progress tracking).
type requestContextKey struct{}

// ContextWithRequest returns a derived context carrying the MCP request.
func ContextWithRequest(ctx context.Context, req *mcp.CallToolRequest) context.Context {
	return context.WithValue(ctx, requestContextKey{}, req)
}

// RequestFromContext extracts the MCP request from a context, or nil if absent.
func RequestFromContext(ctx context.Context) *mcp.CallToolRequest {
	req, _ := ctx.Value(requestContextKey{}).(*mcp.CallToolRequest)
	return req
}

// reservedParamKeys lists meta-protocol keys that callers may set on the
// params map but which never map to a field on the typed action input. They
// are stripped before strict unmarshalling so they do not trigger the
// "unknown field" rejection added by [strictUnmarshal].
var reservedParamKeys = map[string]struct{}{
	"confirm": {}, // bypass destructive-action elicitation prompt
}

// stripReservedKeys returns a shallow copy of params with all meta-protocol
// keys (see [reservedParamKeys]) removed. The original map is not mutated.
// Returns the input map unchanged when no reserved keys are present so the
// common path stays allocation-free.
func stripReservedKeys(params map[string]any) map[string]any {
	hasReserved := false
	for k := range params {
		if _, ok := reservedParamKeys[k]; ok {
			hasReserved = true
			break
		}
	}
	if !hasReserved {
		return params
	}
	out := make(map[string]any, len(params))
	for k, v := range params {
		if _, ok := reservedParamKeys[k]; ok {
			continue
		}
		out[k] = v
	}
	return out
}

var commonParamAliases = []struct {
	Alias     string
	Canonical string
}{
	{Alias: "search", Canonical: "query"},
	{Alias: "mr_iid", Canonical: "merge_request_iid"},
	{Alias: "merge_request_id", Canonical: "merge_request_iid"},
	{Alias: "pipeline_schedule_id", Canonical: "schedule_id"},
	{Alias: "emoji_id", Canonical: "award_id"},
	{Alias: "key_id", Canonical: "deploy_key_id"},
	{Alias: "token_id", Canonical: "deploy_token_id"},
	{Alias: "commit_id", Canonical: "commit_sha"},
	{Alias: "dependency_export_id", Canonical: "export_id"},
	{Alias: "url", Canonical: "external_url"},
	{Alias: "rule_id", Canonical: "check_id"},
	{Alias: "group_path", Canonical: "full_path"},
	{Alias: "group_id", Canonical: "full_path"},
	{Alias: "include_descendant_groups", Canonical: "include_descendants"},
	{Alias: "project_path", Canonical: "project_id"},
	{Alias: "project_id", Canonical: "project_path"},
	{Alias: "group_path", Canonical: "group_id"},
	{Alias: "group_id", Canonical: "group_path"},
	{Alias: "link", Canonical: "link_url"},
	{Alias: "image", Canonical: "image_url"},
	{Alias: "content", Canonical: "body"},
	{Alias: "description", Canonical: "body"},
	{Alias: "note", Canonical: "body"},
	{Alias: "body", Canonical: "note"},
	{Alias: "body", Canonical: "message"},
	{Alias: "content", Canonical: "message"},
	{Alias: "shard", Canonical: "destination_storage_name"},
	{Alias: "storage_shard", Canonical: "destination_storage_name"},
	{Alias: "scope", Canonical: "scopes"},
	{Alias: "scope", Canonical: "environment_scope"},
	{Alias: "environment", Canonical: "environment_scope"},
	{Alias: "expires", Canonical: "expires_at"},
	{Alias: "expiry", Canonical: "expires_at"},
	{Alias: "expiration", Canonical: "expires_at"},
	{Alias: "merge_when_pipeline_succeeds", Canonical: "auto_merge"},
	{Alias: "branch", Canonical: "branch_name"},
	{Alias: "branch", Canonical: "ref"},
	{Alias: "branch_name", Canonical: "ref"},
	{Alias: "ref", Canonical: "content_ref"},
	{Alias: "from_ref", Canonical: "from"},
	{Alias: "to_ref", Canonical: "to"},
	{Alias: "target_branch", Canonical: "to"},
	{Alias: "feature_flag_name", Canonical: "name"},
	{Alias: "emoji_name", Canonical: "name"},
	{Alias: "award_emoji", Canonical: "name"},
	{Alias: "award", Canonical: "name"},
	{Alias: "time_estimate", Canonical: "duration"},
	{Alias: "name", Canonical: "environment"},
}

// ParamAliasExplanation describes a compatibility parameter normalization.
// It intentionally records parameter names only, never parameter values.
type ParamAliasExplanation struct {
	Alias     string `json:"alias"`
	Canonical string `json:"canonical"`
	Source    string `json:"source"`
	Notes     string `json:"notes,omitempty"`
}

func normalizeIDAlias(params map[string]any, fields map[string]struct{}, accepts func(string) bool, clone func() map[string]any) {
	value, hasID := params["id"]
	if !hasID || accepts("id") {
		return
	}
	canonical := ""
	for name := range fields {
		if !strings.HasSuffix(name, "_id") {
			continue
		}
		if canonical != "" {
			return
		}
		canonical = name
	}
	if canonical == "" {
		return
	}
	updated := clone()
	if _, hasCanonical := params[canonical]; !hasCanonical {
		updated[canonical] = value
	}
	delete(updated, "id")
}

// normalizeParamAliases accepts common LLM-generated parameter aliases only
// when the target input type has the canonical field and not the alias field.
func normalizeParamAliases(params map[string]any, target reflect.Type) map[string]any {
	if len(params) == 0 {
		return params
	}
	fields := jsonFieldNames(target)
	if len(fields) == 0 {
		return params
	}
	return normalizeParamAliasesWithFields(params, fields)
}

// NormalizeParamAliasesForSchema applies the same compatibility aliases used
// by UnmarshalParams, driven by a JSON Schema properties map instead of a Go
// struct type. The dynamic surface normalises with it before dispatch, and
// FinishToolResult, through embedParams, expands the embedded resource URI from
// its output, so both see the parameters as the handler's UnmarshalParams saw
// them.
func NormalizeParamAliasesForSchema(params, schema map[string]any) map[string]any {
	if len(params) == 0 {
		return params
	}
	fields := schemaPropertyNames(schema)
	if len(fields) == 0 {
		return params
	}
	normalized := normalizeParamAliasesWithFields(params, fields)
	normalized = coerceSchemaParamTypes(normalized, schema)
	normalized = coerceSingleStringArraysForSchema(normalized, schema)
	return coerceStringListParamsForSchema(normalized, schema)
}

// NormalizeParamAliasesForSchemaWithExplanation returns the normalized params
// and name-only metadata describing compatibility aliases that were applied.
func NormalizeParamAliasesForSchemaWithExplanation(params, schema map[string]any) (map[string]any, []ParamAliasExplanation) {
	normalized := NormalizeParamAliasesForSchema(params, schema)
	return normalized, explainSchemaParamAliases(params, schema)
}

func explainSchemaParamAliases(params, schema map[string]any) []ParamAliasExplanation {
	fields := schemaPropertyNames(schema)
	if len(params) == 0 || len(fields) == 0 {
		return nil
	}
	accepts := func(name string) bool {
		_, ok := fields[name]
		return ok
	}
	explanations := make([]ParamAliasExplanation, 0)
	for _, pair := range commonParamAliases {
		_, hasAlias := params[pair.Alias]
		_, hasCanonical := params[pair.Canonical]
		if !hasAlias || hasCanonical || !accepts(pair.Canonical) || accepts(pair.Alias) {
			continue
		}
		explanations = append(explanations, ParamAliasExplanation{
			Alias:     pair.Alias,
			Canonical: pair.Canonical,
			Source:    "schema_common",
		})
	}
	if explanation, ok := explainIDParamAlias(params, fields, accepts); ok {
		explanations = append(explanations, explanation)
	}
	if explanation, ok := explainIIDParamAlias(params, fields, accepts); ok {
		explanations = append(explanations, explanation)
	}
	if explanation, ok := explainEnvironmentIDParamAlias(params, accepts); ok {
		explanations = append(explanations, explanation)
	}
	return explanations
}

func explainIDParamAlias(params map[string]any, fields map[string]struct{}, accepts func(string) bool) (ParamAliasExplanation, bool) {
	if _, hasID := params["id"]; !hasID || accepts("id") {
		return ParamAliasExplanation{}, false
	}
	canonical := ""
	for name := range fields {
		if !strings.HasSuffix(name, "_id") {
			continue
		}
		if canonical != "" {
			return ParamAliasExplanation{}, false
		}
		canonical = name
	}
	if canonical == "" {
		return ParamAliasExplanation{}, false
	}
	return ParamAliasExplanation{Alias: "id", Canonical: canonical, Source: "schema_common"}, true
}

func explainIIDParamAlias(params map[string]any, fields map[string]struct{}, accepts func(string) bool) (ParamAliasExplanation, bool) {
	if _, hasIID := params["iid"]; !hasIID || accepts("iid") {
		return ParamAliasExplanation{}, false
	}
	canonical := ""
	for name := range fields {
		if !strings.HasSuffix(name, "_iid") {
			continue
		}
		if canonical != "" {
			return ParamAliasExplanation{}, false
		}
		canonical = name
	}
	if canonical == "" {
		return ParamAliasExplanation{}, false
	}
	return ParamAliasExplanation{Alias: "iid", Canonical: canonical, Source: "schema_common"}, true
}

func explainEnvironmentIDParamAlias(params map[string]any, accepts func(string) bool) (ParamAliasExplanation, bool) {
	if _, hasEnvironmentID := params["environment_id"]; !hasEnvironmentID || !accepts("environment") || accepts("environment_id") {
		return ParamAliasExplanation{}, false
	}
	return ParamAliasExplanation{Alias: "environment_id", Canonical: "environment", Source: "schema_common"}, true
}

func normalizeParamAliasesWithFields(params map[string]any, fields map[string]struct{}) map[string]any {
	out := params
	cloned := false
	clone := func() map[string]any {
		if !cloned {
			out = maps.Clone(params)
			cloned = true
		}
		return out
	}
	accepts := func(name string) bool {
		_, ok := fields[name]
		return ok
	}
	for _, pair := range commonParamAliases {
		value, hasAlias := out[pair.Alias]
		_, hasCanonical := out[pair.Canonical]
		if !hasAlias || !accepts(pair.Canonical) || accepts(pair.Alias) {
			continue
		}
		updated := clone()
		if !hasCanonical {
			updated[pair.Canonical] = value
		}
		delete(updated, pair.Alias)
	}
	normalizeIDAlias(out, fields, accepts, clone)
	normalizeIIDAlias(out, fields, accepts, clone)
	normalizeActiveAlias(out, accepts, clone)
	normalizeFilePathAlias(out, accepts, clone)
	normalizeBranchAliases(out, accepts, clone)
	normalizeEnvironmentNameAlias(out, accepts, clone)
	normalizeEnvironmentIDAlias(out, accepts, clone)
	normalizeEncodedPathIdentifiers(out, accepts, clone)
	removeContextOnlyDiscussionID(out, accepts, clone)
	return out
}

func normalizeEnvironmentNameAlias(out map[string]any, accepts func(string) bool, clone func() map[string]any) {
	value, hasEnvironment := out["environment"]
	if !hasEnvironment || !accepts("name") || accepts("environment") || accepts("environment_scope") {
		return
	}
	if _, hasName := out["name"]; hasName {
		delete(clone(), "environment")
		return
	}
	updated := clone()
	updated["name"] = value
	delete(updated, "environment")
}

func normalizeEnvironmentIDAlias(out map[string]any, accepts func(string) bool, clone func() map[string]any) {
	value, hasEnvironmentID := out["environment_id"]
	if !hasEnvironmentID || !accepts("environment") || accepts("environment_id") {
		return
	}
	updated := clone()
	if _, hasEnvironment := out["environment"]; !hasEnvironment {
		updated["environment"] = value
	}
	delete(updated, "environment_id")
}

func normalizeEncodedPathIdentifiers(out map[string]any, accepts func(string) bool, clone func() map[string]any) {
	for _, name := range []string{"project_id", "project_path", "group_id", "group_path", "namespace_id", "full_path", "child_project_path"} {
		if !accepts(name) {
			continue
		}
		value, ok := out[name].(string)
		if !ok {
			continue
		}
		decoded, changed := DecodeEncodedPathIdentifier(value)
		if !changed {
			continue
		}
		clone()[name] = decoded
	}
}

// DecodeEncodedPathIdentifier reports the percent-decoding of a namespaced
// path an LLM sent URL-encoded ("group%2Fproject"), and false for anything
// else. Only a value carrying %2F is decoded, so a successful decode always
// differs from the input and always carries the "/" the caller is after:
// '%' is not a hex digit, so no earlier escape can absorb the '%' of a %2F,
// and PathUnescape either turns it into "/" or fails on the whole value.
//
// It is exported for the handlers whose path input is not one of the
// identifiers above: a repository file path, a wiki slug, a submodule path.
// Those are decoded in their own handlers rather than by name here, because
// "file_path" also names a local filesystem path on every upload action.
func DecodeEncodedPathIdentifier(value string) (string, bool) {
	if !strings.Contains(strings.ToLower(value), "%2f") {
		return "", false
	}
	decoded, err := url.PathUnescape(value)
	if err != nil {
		return "", false
	}
	return decoded, true
}

// PlainPath returns a repository path as GitLab names it: value decoded once
// when it carries a URL-encoded "/" ([DecodeEncodedPathIdentifier]), and value
// unchanged otherwise. client-go escapes a path segment itself, so a path the
// caller encoded and the handler passed through reached GitLab escaped twice.
func PlainPath(value string) string {
	if decoded, ok := DecodeEncodedPathIdentifier(value); ok {
		return decoded
	}
	return value
}

func normalizeIIDAlias(params map[string]any, fields map[string]struct{}, accepts func(string) bool, clone func() map[string]any) {
	value, hasIID := params["iid"]
	if !hasIID || accepts("iid") {
		return
	}
	canonical := ""
	for name := range fields {
		if !strings.HasSuffix(name, "_iid") {
			continue
		}
		if canonical != "" {
			return
		}
		canonical = name
	}
	if canonical == "" {
		return
	}
	updated := clone()
	if _, hasCanonical := params[canonical]; !hasCanonical {
		updated[canonical] = value
	}
	delete(updated, "iid")
}

func removeContextOnlyDiscussionID(params map[string]any, accepts func(string) bool, clone func() map[string]any) {
	if _, hasDiscussionID := params["discussion_id"]; !hasDiscussionID || accepts("discussion_id") || !accepts("note_id") {
		return
	}
	if _, hasNoteID := params["note_id"]; !hasNoteID {
		return
	}
	delete(clone(), "discussion_id")
}

func normalizeActiveAlias(out map[string]any, accepts func(string) bool, clone func() map[string]any) {
	value, hasActive := out["active"]
	if !hasActive || !accepts("paused") || accepts("active") {
		return
	}
	if _, hasPaused := out["paused"]; hasPaused {
		return
	}
	active, ok := value.(bool)
	if !ok {
		return
	}
	updated := clone()
	updated["paused"] = !active
	delete(updated, "active")
}

func normalizeFilePathAlias(out map[string]any, accepts func(string) bool, clone func() map[string]any) {
	value, hasFilePath := out["file_path"]
	if !hasFilePath || !accepts("path") || !accepts("filename") || accepts("file_path") {
		return
	}
	if _, hasPath := out["path"]; hasPath {
		return
	}
	if _, hasFilename := out["filename"]; hasFilename {
		return
	}
	filePath, ok := value.(string)
	if !ok || filePath == "" {
		return
	}
	path, filename := splitPackageFilePath(filePath)
	updated := clone()
	updated["path"] = path
	updated["filename"] = filename
	delete(updated, "file_path")
}

func normalizeBranchAliases(out map[string]any, accepts func(string) bool, clone func() map[string]any) {
	if !accepts("source_branch") || !accepts("target_branch") {
		return
	}
	if _, hasSource := out["source_branch"]; !hasSource {
		copyBranchAlias(out, accepts, clone, "source_branch", []string{"ref", "branch", "from"})
	}
	if _, hasTarget := out["target_branch"]; !hasTarget {
		copyBranchAlias(out, accepts, clone, "target_branch", []string{"to", "base"})
	}
}

func copyBranchAlias(out map[string]any, accepts func(string) bool, clone func() map[string]any, target string, aliases []string) {
	for _, key := range aliases {
		value, ok := out[key]
		if !ok || !nonEmptyStringValue(value) || accepts(key) {
			continue
		}
		updated := clone()
		updated[target] = value
		delete(updated, key)
		return
	}
}

func nonEmptyStringValue(value any) bool {
	text, ok := value.(string)
	return ok && strings.TrimSpace(text) != ""
}

func splitPackageFilePath(filePath string) (dir, filename string) {
	filePath = strings.Trim(filePath, "/")
	if filePath == "" {
		return ".", ""
	}
	// The trim above leaves no leading slash, so the index is -1 or past 0;
	// the test names the one value that means "none" rather than a bound.
	idx := strings.LastIndex(filePath, "/")
	if idx == -1 {
		return ".", filePath
	}
	return filePath[:idx], filePath[idx+1:]
}

func jsonFieldNames(target reflect.Type) map[string]struct{} {
	if target == nil {
		return nil
	}
	for target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	if target.Kind() != reflect.Struct {
		return nil
	}
	fields := make(map[string]struct{})
	collectJSONFieldNames(target, fields)
	return fields
}

func schemaPropertyNames(schema map[string]any) map[string]struct{} {
	// A schema with no properties map and a schema with an empty one are the
	// same answer here, and a failed assertion already yields a map of length
	// zero, so one length test covers both.
	properties, _ := schema["properties"].(map[string]any)
	if len(properties) == 0 {
		return nil
	}
	fields := make(map[string]struct{}, len(properties))
	for name := range properties {
		fields[name] = struct{}{}
	}
	return fields
}

func collectJSONFieldNames(target reflect.Type, fields map[string]struct{}) {
	for field := range target.Fields() {
		if field.PkgPath != "" && !field.Anonymous {
			continue
		}
		name := jsonFieldName(field)
		if name == "-" {
			continue
		}
		if field.Anonymous && name == "" {
			fieldType := field.Type
			for fieldType.Kind() == reflect.Pointer {
				fieldType = fieldType.Elem()
			}
			if fieldType.Kind() == reflect.Struct {
				collectJSONFieldNames(fieldType, fields)
				continue
			}
		}
		if name == "" {
			name = field.Name
		}
		fields[name] = struct{}{}
	}
}

// UnmarshalParams re-serializes params map to JSON and deserializes into T.
// LLMs frequently send numeric values as JSON strings (e.g. "17" instead of 17).
// When standard unmarshalling fails, this function retries after coercing
// string values that look like integers or floats into actual numbers.
//
// Unknown keys in params (i.e. fields that do not exist on T) are rejected
// with an actionable error so that LLMs receive a clear diagnostic when they
// mistype a parameter name (e.g. "iid" instead of "snippet_id"). This mirrors
// the JSON Schema lockdown applied to tools/list responses (see
// LockdownInputSchemas) and the MCP guidance to surface validation errors as
// recoverable tool results so the model can self-correct. Meta-protocol keys
// (see [reservedParamKeys]) are stripped before unmarshalling.
func UnmarshalParams[T any](params map[string]any) (T, error) {
	var input T
	cleaned, coerceErr := decodableParams(params, reflect.TypeFor[T]())
	if coerceErr != nil {
		return input, newParamValidationError(invalidActionParamsError, coerceErr)
	}
	data, err := json.Marshal(cleaned)
	if err != nil {
		return input, newParamValidationError("invalid params: %w", err)
	}
	if err = strictUnmarshal(data, &input); err != nil {
		// Retry with legacy broad numeric string coercion for routes whose
		// target type cannot be fully reflected, while preserving the original
		// error if the retry still fails.
		coerced := coerceNumericStrings(cleaned)
		data2, marshalErr := json.Marshal(coerced)
		if marshalErr != nil {
			return input, newParamValidationError(invalidActionParamsError, err)
		}
		if strictUnmarshal(data2, &input) != nil {
			// Return the original error for a clearer message.
			return input, newParamValidationError(invalidActionParamsError, explainUnknownField(input, err))
		}
		return input, nil
	}
	return input, nil
}

// UnknownFieldHinter is an input that knows what a caller meant by a field
// neither it nor an object of it has, and what to send instead.
type UnknownFieldHinter interface {
	// UnknownFieldHint is empty for a field the input knows nothing about.
	UnknownFieldHint(field string) string
}

// explainUnknownField adds the hint of input to a decoding error that names a
// field it does not have.
func explainUnknownField(input any, err error) error {
	hint := unknownFieldHint(input, err)
	if hint == "" {
		return err
	}
	return fmt.Errorf("%w. %s", err, hint)
}

// unknownFieldHint is what input says of the field a decoding error names, and
// empty when it says nothing or err names none. encoding/json gives that error
// no type, so the field is read from its text.
func unknownFieldHint(input any, err error) string {
	hinter, hints := input.(UnknownFieldHinter)
	_, quoted, unknown := strings.Cut(err.Error(), "unknown field ")
	if !hints || !unknown {
		return ""
	}
	return hinter.UnknownFieldHint(strings.Trim(quoted, `"`))
}

// ExplainsUnknownFields reports whether the input of route says of a field it
// does not have what the caller meant ([UnknownFieldHinter]).
func ExplainsUnknownFields(route ActionRoute) bool {
	return route.InputType != nil && route.InputType.Implements(reflect.TypeFor[UnknownFieldHinter]())
}

// UnknownFieldRefusal is the tool error, prefixed with callName, that the meta
// dispatcher answers a call to route with when params name a field the input
// explains ([ExplainsUnknownFields]). It is nil for any other params, those the
// handler refuses for another reason included.
//
// The surfaces whose schema the SDK holds a call to before any handler runs ask
// it first, since the SDK says of such a field that it is unexpected and no
// more.
func UnknownFieldRefusal(callName string, route ActionRoute, params map[string]any) *mcp.CallToolResult {
	if !ExplainsUnknownFields(route) {
		return nil
	}
	decoded, _ := decodedParams(route, params)
	data, err := json.Marshal(decoded)
	if err != nil {
		return nil
	}
	input := reflect.New(route.InputType)
	err = strictUnmarshal(data, input.Interface())
	if err == nil || unknownFieldHint(input.Elem().Interface(), err) == "" {
		return nil
	}
	return ErrorResult(callName + ": " + newParamValidationError(invalidActionParamsError, explainUnknownField(input.Elem().Interface(), err)).Error())
}

// decodableParams returns params as [UnmarshalParams] decodes them into a
// value of target: the reserved keys stripped, the documented aliases
// resolved, and the strings, lists and numbers coerced to what the fields of
// target take. The error is a number that does not fit its field. A check
// that judges a call's params before the handler decodes them, as
// [guardUnservableEnums] does, reads them through this, so it judges the
// values the handler would act on rather than the spelling the caller sent.
func decodableParams(params map[string]any, target reflect.Type) (map[string]any, error) {
	normalized := normalizeParamAliases(stripReservedKeys(params), target)
	cleaned := coerceStringIDNumbers(coerceStringListParams(coerceSingleStringSlices(coerceStructuredParams(normalized, target), target), target), target)
	return coerceNumericParams(cleaned, target)
}

func coerceStructuredParams(params map[string]any, target reflect.Type) map[string]any {
	if len(params) == 0 {
		return params
	}
	fields := jsonFieldTypes(target)
	if len(fields) == 0 {
		return params
	}
	var out map[string]any
	for name, value := range params {
		fieldType, ok := fields[name]
		if !ok {
			continue
		}
		coerced, changed := coerceStructuredValue(name, value, fieldType)
		if !changed {
			continue
		}
		if out == nil {
			out = maps.Clone(params)
		}
		out[name] = coerced
	}
	if out != nil {
		return out
	}
	return params
}

func coerceStructuredValue(name string, value any, target reflect.Type) (any, bool) {
	for target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	if coerced, ok := coercePaginationBoolean(name, value, target); ok {
		return coerced, true
	}
	if target.Kind() != reflect.Slice {
		return normalizeAccessLevelScalar(name, value, target)
	}
	elem := target.Elem()
	for elem.Kind() == reflect.Pointer {
		elem = elem.Elem()
	}
	if elem.Kind() != reflect.Struct {
		return value, false
	}
	if item, ok := value.(map[string]any); ok {
		return []any{normalizeStructuredObjectFields(item, elem)}, true
	}
	if accessLevel, ok := gitLabRoleAccessLevel(value); ok && structHasJSONField(elem, "access_level") {
		return []any{map[string]any{"access_level": accessLevel}}, true
	}
	items, ok := value.([]any)
	if !ok {
		return value, false
	}
	updatedItems := make([]any, len(items))
	changed := false
	for index, item := range items {
		switch typed := item.(type) {
		case map[string]any:
			updatedItem := normalizeStructuredObjectFields(typed, elem)
			updatedItems[index] = updatedItem
			changed = changed || !reflect.DeepEqual(typed, updatedItem)
		default:
			accessLevel, accessLevelOK := gitLabRoleAccessLevel(typed)
			if !accessLevelOK || !structHasJSONField(elem, "access_level") {
				updatedItems[index] = item
				continue
			}
			updatedItems[index] = map[string]any{"access_level": accessLevel}
			changed = true
		}
	}
	if !changed {
		return value, false
	}
	return updatedItems, true
}

func normalizeStructuredObjectFields(value map[string]any, target reflect.Type) map[string]any {
	fields := jsonFieldTypes(target)
	if len(fields) == 0 {
		return value
	}
	var out map[string]any
	clone := func() map[string]any {
		if out == nil {
			out = maps.Clone(value)
		}
		return out
	}
	if acceptsJSONField(fields, "required_approvals") {
		for _, alias := range []string{"required_approval_count", "approval_count", "approvals_required"} {
			aliasValue, ok := value[alias]
			if !ok {
				continue
			}
			updated := clone()
			if _, hasCanonical := updated["required_approvals"]; !hasCanonical {
				updated["required_approvals"] = aliasValue
			}
			delete(updated, alias)
		}
	}
	// An approval rule that names a count and no grantee is left as it is.
	// GitLab refuses it, and so do the protected environment handlers, before
	// it is sent; giving it the Maintainer role here, as this did, granted
	// approval to a role the caller never named, and on an update moved an
	// existing rule's grantee to it.
	if acceptsJSONField(fields, "access_level") {
		updated := cloneAccessLevelAliases(value, clone)
		if accessLevel, ok := gitLabRoleAccessLevel(updated["access_level"]); ok {
			clone()["access_level"] = accessLevel
		}
	}
	for fieldName, fieldType := range fields {
		fieldValue, ok := value[fieldName]
		if !ok {
			continue
		}
		coerced, changed := coerceStructuredValue(fieldName, fieldValue, fieldType)
		if changed {
			clone()[fieldName] = coerced
		}
	}
	if out != nil {
		return out
	}
	return value
}

func coercePaginationBoolean(name string, value any, target reflect.Type) (any, bool) {
	if !isPaginationLimitParam(name) || !isNumericKind(target.Kind()) {
		return value, false
	}
	boolValue, ok := value.(bool)
	if !ok || !boolValue {
		return value, false
	}
	if name == "page" {
		return 1, true
	}
	return 100, true
}

func isPaginationLimitParam(name string) bool {
	switch name {
	case "first", "last", "per_page", "page":
		return true
	default:
		return false
	}
}

func cloneAccessLevelAliases(value map[string]any, clone func() map[string]any) map[string]any {
	if _, hasAccessLevel := value["access_level"]; hasAccessLevel {
		return value
	}
	for _, alias := range []string{"deploy_access_level", "group_access_level", "project_access_level", "machine_user_access_level"} {
		aliasValue, ok := value[alias]
		if !ok {
			continue
		}
		updated := clone()
		updated["access_level"] = aliasValue
		delete(updated, alias)
		return updated
	}
	return value
}

func normalizeAccessLevelScalar(name string, value any, target reflect.Type) (any, bool) {
	if !isAccessLevelParamName(name) {
		return value, false
	}
	for target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	if !isNumericKind(target.Kind()) {
		return value, false
	}
	accessLevel, ok := gitLabRoleAccessLevel(value)
	if !ok {
		return value, false
	}
	return accessLevel, true
}

func acceptsJSONField(fields map[string]reflect.Type, name string) bool {
	_, ok := fields[name]
	return ok
}

func structHasJSONField(target reflect.Type, name string) bool {
	return acceptsJSONField(jsonFieldTypes(target), name)
}

func isAccessLevelParamName(name string) bool {
	return name == "access_level" || strings.HasSuffix(name, "_access_level")
}

func gitLabRoleAccessLevel(value any) (int, bool) {
	if text, ok := value.(string); ok {
		normalized := strings.ToLower(strings.TrimSpace(strings.NewReplacer("_", " ", "-", " ").Replace(text)))
		if integer, err := integerFromString(normalized); err == nil {
			return validGitLabRoleAccessLevelInt64(integer)
		}
		switch normalized {
		case "no access", "no one", "nobody", "none":
			return 0, true
		case "guest", "guests":
			return 10, true
		case "reporter", "reporters":
			return 20, true
		case "developer", "developers":
			return 30, true
		case "maintainer", "maintainers":
			return 40, true
		case "owner", "owners":
			return 50, true
		case "admin", "admins", "administrator", "administrators":
			return 60, true
		default:
			return 0, false
		}
	}
	integer, ok := numericRoleAccessLevel(value)
	if !ok {
		return 0, false
	}
	return validGitLabRoleAccessLevel(integer)
}

func numericRoleAccessLevel(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case int64:
		return validGitLabRoleAccessLevelInt64(typed)
	case float64:
		return validGitLabRoleAccessLevelFloat64(typed)
	default:
		return 0, false
	}
}

// gitLabRoleAccessLevels are the access levels GitLab accepts on a member, a
// protected branch or a protected environment. Nothing else is a role.
var gitLabRoleAccessLevels = [...]int{0, 10, 20, 30, 40, 50, 60}

// validGitLabRoleAccessLevelInt64 matches a JSON-decoded int64 against the
// access levels. It compares each level widened to int64 and returns the
// level itself rather than narrowing the argument, so an out-of-int-range
// value is simply not a role and no range guard has to make a conversion
// safe.
func validGitLabRoleAccessLevelInt64(value int64) (int, bool) {
	for _, level := range gitLabRoleAccessLevels {
		if int64(level) == value {
			return level, true
		}
	}
	return 0, false
}

// validGitLabRoleAccessLevelFloat64 matches a JSON-decoded float64 the same
// way: each level is widened to float64 and the level itself is returned, so
// no value read from a request is ever converted to int. A huge, fractional,
// infinite or NaN value equals no level and is not a role.
func validGitLabRoleAccessLevelFloat64(value float64) (int, bool) {
	for _, level := range gitLabRoleAccessLevels {
		if float64(level) == value {
			return level, true
		}
	}
	return 0, false
}

func validGitLabRoleAccessLevel(value int) (int, bool) {
	for _, level := range gitLabRoleAccessLevels {
		if level == value {
			return level, true
		}
	}
	return 0, false
}

func newParamValidationError(format string, args ...any) error {
	return &ParamValidationError{Err: fmt.Errorf(format, args...)}
}

func coerceSingleStringSlices(params map[string]any, target reflect.Type) map[string]any {
	if len(params) == 0 {
		return params
	}
	fields := jsonFieldTypes(target)
	if len(fields) == 0 {
		return params
	}
	var out map[string]any
	for name, value := range params {
		fieldType, ok := fields[name]
		if !ok || !isStringSliceType(fieldType) {
			continue
		}
		text, ok := value.(string)
		if !ok {
			continue
		}
		if out == nil {
			out = maps.Clone(params)
		}
		out[name] = []string{text}
	}
	if out != nil {
		return out
	}
	return params
}

func coerceStringListParams(params map[string]any, target reflect.Type) map[string]any {
	if len(params) == 0 {
		return params
	}
	fields := jsonFieldTypes(target)
	if len(fields) == 0 {
		return params
	}
	var out map[string]any
	for name, value := range params {
		if !isCommaStringParam(name) || !isStringType(fields[name]) {
			continue
		}
		if csv, ok := stringListToCSV(value); ok {
			if out == nil {
				out = maps.Clone(params)
			}
			out[name] = csv
		}
	}
	if out != nil {
		return out
	}
	return params
}

func coerceStringIDNumbers(params map[string]any, target reflect.Type) map[string]any {
	if len(params) == 0 {
		return params
	}
	fields := jsonFieldTypes(target)
	if len(fields) == 0 {
		return params
	}
	var out map[string]any
	for name, value := range params {
		fieldType, ok := fields[name]
		if !ok || !isStringIDParam(name) || !isStringType(fieldType) {
			continue
		}
		text, ok := numericIDString(value)
		if !ok {
			continue
		}
		if out == nil {
			out = maps.Clone(params)
		}
		out[name] = text
	}
	if out != nil {
		return out
	}
	return params
}

func isStringIDParam(name string) bool {
	return name == "id" || name == "iid" || name == "project_path" || name == "group_path" || name == "full_path" || strings.HasSuffix(name, "_id") || strings.HasSuffix(name, "_iid")
}

func numericIDString(value any) (string, bool) {
	switch n := value.(type) {
	case int:
		return strconv.Itoa(n), true
	case int8:
		return strconv.FormatInt(int64(n), 10), true
	case int16:
		return strconv.FormatInt(int64(n), 10), true
	case int32:
		return strconv.FormatInt(int64(n), 10), true
	case int64:
		return strconv.FormatInt(n, 10), true
	case uint:
		return strconv.FormatUint(uint64(n), 10), true
	case uint8:
		return strconv.FormatUint(uint64(n), 10), true
	case uint16:
		return strconv.FormatUint(uint64(n), 10), true
	case uint32:
		return strconv.FormatUint(uint64(n), 10), true
	case uint64:
		return strconv.FormatUint(n, 10), true
	case json.Number:
		if i, err := integerFromString(n.String()); err == nil {
			return strconv.FormatInt(i, 10), true
		}
		return "", false
	case float32:
		return integerFloatString(float64(n))
	case float64:
		return integerFloatString(n)
	default:
		return "", false
	}
}

func integerFloatString(value float64) (string, bool) {
	if math.Trunc(value) != value || value < minInt64AsFloat || value >= maxInt64AsFloatExclusive {
		return "", false
	}
	return strconv.FormatInt(int64(value), 10), true
}

func coerceNumericParams(params map[string]any, target reflect.Type) (map[string]any, error) {
	if len(params) == 0 {
		return params, nil
	}
	fields := jsonFieldTypes(target)
	if len(fields) == 0 {
		return params, nil
	}
	var out map[string]any
	for name, value := range params {
		fieldType, ok := fields[name]
		if !ok {
			continue
		}
		coerced, changed, err := coerceValueForTargetType(name, value, fieldType)
		if err != nil {
			return nil, err
		}
		if !changed {
			continue
		}
		if out == nil {
			out = maps.Clone(params)
		}
		out[name] = coerced
	}
	if out != nil {
		return out, nil
	}
	return params, nil
}

func coerceValueForTargetType(name string, value any, target reflect.Type) (coerced any, changed bool, err error) {
	for target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	// A Nullable is coerced as the type it holds, as a pointer to that type
	// is, so a weight a model sends as "3" still arrives as 3. A null is not
	// a string and passes through untouched, which is what keeps it a removal.
	switch nullableElemType(target).Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return coerceSignedIntegerValue(name, value)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return coerceUnsignedIntegerValue(name, value)
	case reflect.Float32, reflect.Float64:
		return coerceFloatValue(name, value)
	case reflect.Slice:
		return coerceSliceValueForTargetType(name, value, target.Elem())
	default:
		return value, false, nil
	}
}

func coerceSignedIntegerValue(name string, value any) (coerced any, changed bool, err error) {
	text, ok := value.(string)
	if !ok {
		return value, false, nil
	}
	integer, err := integerFromString(text)
	if err != nil {
		return nil, false, fmt.Errorf("parameter %q must be an integer, got %q", name, text)
	}
	return integer, true, nil
}

func coerceUnsignedIntegerValue(name string, value any) (coerced any, changed bool, err error) {
	text, ok := value.(string)
	if !ok {
		return value, false, nil
	}
	integer, err := integerFromString(text)
	if err != nil || integer < 0 {
		return nil, false, fmt.Errorf("parameter %q must be a non-negative integer, got %q", name, text)
	}
	return uint64(integer), true, nil
}

func coerceFloatValue(name string, value any) (coerced any, changed bool, err error) {
	text, ok := value.(string)
	if !ok {
		return value, false, nil
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil {
		return nil, false, fmt.Errorf("parameter %q must be a number, got %q", name, text)
	}
	return f, true, nil
}

func coerceSliceValueForTargetType(name string, value any, elem reflect.Type) (coerced any, changed bool, err error) {
	for elem.Kind() == reflect.Pointer {
		elem = elem.Elem()
	}
	if !isNumericKind(elem.Kind()) {
		return value, false, nil
	}
	items, ok := sliceItems(value)
	if !ok {
		return value, false, nil
	}
	out := make([]any, len(items))
	for i, item := range items {
		itemCoerced, itemChanged, itemErr := coerceValueForTargetType(fmt.Sprintf("%s[%d]", name, i), item, elem)
		if itemErr != nil {
			return nil, false, itemErr
		}
		out[i] = itemCoerced
		changed = changed || itemChanged
	}
	if !changed {
		return value, false, nil
	}
	return out, true, nil
}

func sliceItems(value any) ([]any, bool) {
	switch items := value.(type) {
	case []any:
		return items, true
	case []string:
		out := make([]any, len(items))
		for i, item := range items {
			out[i] = item
		}
		return out, true
	default:
		return nil, false
	}
}

func isNumericKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

func coerceSchemaParamTypes(params, schema map[string]any) map[string]any {
	properties, _ := schema["properties"].(map[string]any)
	if len(properties) == 0 {
		return params
	}
	var out map[string]any
	for name, value := range params {
		property := properties[name]
		coerced, changed := coerceSchemaParamValue(name, value, property)
		if !changed {
			continue
		}
		if out == nil {
			out = maps.Clone(params)
		}
		out[name] = coerced
	}
	if out != nil {
		return out
	}
	return params
}

func coerceSchemaParamValue(name string, value, property any) (any, bool) {
	// A value the schema already admits is left alone. Coercion is here to
	// repair a value that does not fit, never to rewrite one that does, and
	// the difference only became visible once a property could declare two
	// types: an ID declared as string and integer would otherwise be caught by
	// the integer branch below, so "42" came back as 42 and the safe mode
	// preview echoed a number the caller never sent.
	if valueMatchesDeclaredType(value, property) {
		return value, false
	}
	if schemaPropertyHasType(property, "integer") {
		if text, ok := value.(string); ok {
			if integer, err := integerFromString(text); err == nil {
				return integer, true
			}
		}
		return value, false
	}
	if schemaPropertyHasType(property, "number") {
		if text, ok := value.(string); ok {
			if f, err := strconv.ParseFloat(strings.TrimSpace(text), 64); err == nil {
				return f, true
			}
		}
		return value, false
	}
	if schemaPropertyHasType(property, "string") && isStringIDParam(name) {
		if text, ok := numericIDString(value); ok {
			return text, true
		}
	}
	if schemaPropertyHasType(property, "array") {
		return coerceSchemaArrayValue(value, property)
	}
	return value, false
}

func coerceSchemaArrayValue(value, property any) (any, bool) {
	// The caller reaches here only for a property schemaPropertyHasType found
	// to be an object declaring "array", so the assertion cannot fail.
	prop, _ := property.(map[string]any)
	items, ok := prop["items"].(map[string]any)
	if !ok {
		return value, false
	}
	if !schemaPropertyHasType(items, "integer") && !schemaPropertyHasType(items, "number") {
		return value, false
	}
	values, ok := sliceItems(value)
	if !ok {
		return value, false
	}
	changed := false
	out := make([]any, len(values))
	for i, item := range values {
		coerced, itemChanged := coerceSchemaParamValue("", item, items)
		out[i] = coerced
		changed = changed || itemChanged
	}
	return out, changed
}

// SchemaPropertyTakes reports whether a parameter whose schema is property
// takes value sent under name: the property declares no type, which leaves
// nothing to judge it by; or it declares the value's JSON type; or the
// dispatchers coerce the value into a type it declares, as they do a number
// written as text into an integer or a number and a whole number into the
// string of an ID parameter.
//
// The dynamic surface asks it before offering an unknown parameter's nearest
// valid name, so that following the advice never moves a value to where the
// schema refuses it: job_id is three edits from job, and job takes a job's
// name where job_id carried its number (issue 1333).
func SchemaPropertyTakes(name string, value, property any) bool {
	prop, isObject := property.(map[string]any)
	if !isObject || prop["type"] == nil {
		return true
	}
	if valueMatchesDeclaredType(value, property) || compositeMatchesDeclaredType(value, property) {
		return true
	}
	_, coerced := coerceSchemaParamValue(name, value, property)
	return coerced
}

// compositeMatchesDeclaredType is [valueMatchesDeclaredType] for the three
// JSON kinds that one leaves out, as encoding/json decodes them into an any:
// null, an array and an object.
func compositeMatchesDeclaredType(value, property any) bool {
	switch value.(type) {
	case nil:
		return schemaPropertyHasType(property, "null")
	case []any:
		return schemaPropertyHasType(property, "array")
	case map[string]any:
		return schemaPropertyHasType(property, "object")
	}
	return false
}

// valueMatchesDeclaredType reports whether the value is already one of the
// types the property declares.
//
// It answers only for the scalar kinds the coercion below rewrites. An array
// or an object is left to the branches that understand their contents, and a
// property that declares no type at all matches nothing, which keeps the old
// behavior for schemas that say nothing.
func valueMatchesDeclaredType(value, property any) bool {
	switch typed := value.(type) {
	case string:
		return schemaPropertyHasType(property, "string")
	case bool:
		return schemaPropertyHasType(property, "boolean")
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return schemaPropertyHasType(property, "integer") || schemaPropertyHasType(property, "number")
	case float32, float64:
		if schemaPropertyHasType(property, "number") {
			return true
		}
		// A JSON number with no fractional part satisfies an integer type,
		// which is how every whole number arrives after encoding/json.
		return isWholeFloat(typed) && schemaPropertyHasType(property, "integer")
	}
	return false
}

// isWholeFloat reports whether a float carries a whole number, which is the
// shape an integer takes once encoding/json has decoded it. It never converts
// to an integer type, whose result for a float beyond int64 the platform
// decides, and it counts no infinity or NaN as whole.
func isWholeFloat(value any) bool {
	switch typed := value.(type) {
	case float32:
		return isWholeFloat64(float64(typed))
	case float64:
		return isWholeFloat64(typed)
	}
	return false
}

// isWholeFloat64 reports whether v is finite and has no fractional part.
// math.Trunc(NaN) is NaN, which equals nothing, so NaN needs no case of its own.
func isWholeFloat64(v float64) bool {
	return !math.IsInf(v, 0) && math.Trunc(v) == v
}

func schemaPropertyHasType(property any, expected string) bool {
	prop, isObject := property.(map[string]any)
	if !isObject {
		return false
	}
	switch kind := prop["type"].(type) {
	case string:
		return kind == expected
	case []any:
		return slices.Contains(kind, any(expected))
	case []string:
		return slices.Contains(kind, expected)
	}
	return false
}

func integerFromString(text string) (int64, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return 0, errors.New("empty integer")
	}
	if integer, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return integer, nil
	}
	f, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.Trunc(f) != f || f < minInt64AsFloat || f >= maxInt64AsFloatExclusive {
		return 0, fmt.Errorf("invalid integer %q", text)
	}
	return int64(f), nil
}

func isCommaStringParam(name string) bool {
	switch name {
	case "labels", "add_labels", "remove_labels":
		return true
	default:
		return false
	}
}

func stringListToCSV(value any) (string, bool) {
	switch labels := value.(type) {
	case []string:
		return strings.Join(labels, ","), true
	case []any:
		parts := make([]string, 0, len(labels))
		for _, item := range labels {
			text, ok := item.(string)
			if !ok {
				return "", false
			}
			parts = append(parts, text)
		}
		return strings.Join(parts, ","), true
	default:
		return "", false
	}
}

func coerceSingleStringArraysForSchema(params, schema map[string]any) map[string]any {
	properties, _ := schema["properties"].(map[string]any)
	if len(properties) == 0 {
		return params
	}
	var out map[string]any
	for name, value := range params {
		if !schemaPropertyIsStringArray(properties[name]) {
			continue
		}
		text, ok := value.(string)
		if !ok {
			continue
		}
		if out == nil {
			out = maps.Clone(params)
		}
		out[name] = []string{text}
	}
	if out != nil {
		return out
	}
	return params
}

func coerceStringListParamsForSchema(params, schema map[string]any) map[string]any {
	properties, _ := schema["properties"].(map[string]any)
	if len(properties) == 0 {
		return params
	}
	var out map[string]any
	for name, value := range params {
		if !isCommaStringParam(name) || !schemaPropertyIsString(properties[name]) {
			continue
		}
		if csv, ok := stringListToCSV(value); ok {
			if out == nil {
				out = maps.Clone(params)
			}
			out[name] = csv
		}
	}
	if out != nil {
		return out
	}
	return params
}

func schemaPropertyIsStringArray(property any) bool {
	prop, isObject := property.(map[string]any)
	if !isObject {
		return false
	}
	if prop["type"] != "array" {
		return false
	}
	items, hasItems := prop["items"].(map[string]any)
	if !hasItems {
		return false
	}
	return items["type"] == "string"
}

func schemaPropertyIsString(property any) bool {
	prop, isObject := property.(map[string]any)
	if !isObject {
		return false
	}
	return prop["type"] == "string"
}

func jsonFieldTypes(target reflect.Type) map[string]reflect.Type {
	if target == nil {
		return nil
	}
	for target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	if target.Kind() != reflect.Struct {
		return nil
	}
	fields := make(map[string]reflect.Type)
	collectJSONFieldTypes(target, fields)
	return fields
}

func collectJSONFieldTypes(target reflect.Type, fields map[string]reflect.Type) {
	for field := range target.Fields() {
		if field.PkgPath != "" && !field.Anonymous {
			continue
		}
		name := jsonFieldName(field)
		if name == "-" {
			continue
		}
		fieldType := field.Type
		if field.Anonymous && name == "" {
			for fieldType.Kind() == reflect.Pointer {
				fieldType = fieldType.Elem()
			}
			if fieldType.Kind() == reflect.Struct {
				collectJSONFieldTypes(fieldType, fields)
				continue
			}
		}
		if name == "" {
			name = field.Name
		}
		fields[name] = field.Type
	}
}

func isStringSliceType(target reflect.Type) bool {
	for target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	return target.Kind() == reflect.Slice && target.Elem().Kind() == reflect.String
}

func isStringType(target reflect.Type) bool {
	for target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	return target.Kind() == reflect.String
}

// strictUnmarshal decodes JSON bytes into v while rejecting any keys that do
// not map to a field on the target type. This produces actionable errors of
// the form `json: unknown field "foo"` instead of silently dropping unknown
// keys, which is critical for LLM self-correction when mistyping argument
// names.
func strictUnmarshal(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// coerceNumericStrings returns a shallow copy of params where string values
// that parse as int64 or float64 are replaced with their numeric equivalents.
// This handles the common LLM behavior of sending numbers as JSON strings.
func coerceNumericStrings(params map[string]any) map[string]any {
	result := make(map[string]any, len(params))
	for k, v := range params {
		s, ok := v.(string)
		if !ok {
			result[k] = v
			continue
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			result[k] = n
			continue
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			result[k] = f
			continue
		}
		result[k] = v
	}
	return result
}

// WrapAction wraps a typed handler (input T -> output R) into a generic ActionFunc.
//
// The client the handler runs under is the one bound to the request context,
// falling back to the one this route was built for. That is the seam a server
// shared by several credentials needs: its routes are bound to the unbound
// client, which refuses every request, and the per-request binding is what
// makes a call reach the caller's own instance. On stdio, and everywhere a
// catalog is built for one real client, no context carries a binding and the
// captured client is returned unchanged.
func WrapAction[T, R any](client *gitlabclient.Client, fn func(ctx context.Context, client *gitlabclient.Client, input T) (R, error)) ActionFunc {
	return func(ctx context.Context, params map[string]any) (any, error) {
		input, err := UnmarshalParams[T](params)
		if err != nil {
			return nil, err
		}
		ctx, cancel := WithActionDeadline(ctx)
		defer cancel()
		return fn(ctx, client.For(ctx), input)
	}
}

// WrapVoidAction wraps a typed handler that returns only error.
//
// It carries the same deadline as [WrapAction], and for a stronger reason: an
// action that returns nothing is a delete, a cancel or a retry, which is
// exactly the call an operator wants bounded. The deadline was missing here
// while the setting's own documentation said every action passed through it.
func WrapVoidAction[T any](client *gitlabclient.Client, fn func(ctx context.Context, client *gitlabclient.Client, input T) error) ActionFunc {
	return func(ctx context.Context, params map[string]any) (any, error) {
		input, err := UnmarshalParams[T](params)
		if err != nil {
			return nil, err
		}
		ctx, cancel := WithActionDeadline(ctx)
		defer cancel()
		return nil, fn(ctx, client.For(ctx), input)
	}
}

// WrapActionWithRequest wraps a handler that also requires the MCP request
// (e.g., for progress tracking). The request is extracted from context via
// RequestFromContext; if absent, nil is passed.
func WrapActionWithRequest[T, R any](client *gitlabclient.Client, fn func(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client, input T) (R, error)) ActionFunc {
	return func(ctx context.Context, params map[string]any) (any, error) {
		input, err := UnmarshalParams[T](params)
		if err != nil {
			return nil, err
		}
		ctx, cancel := WithActionDeadline(ctx)
		defer cancel()
		return fn(ctx, RequestFromContext(ctx), client.For(ctx), input)
	}
}

// msgActionCompleted is the standard confirmation message returned by void
// and destructive void meta-tool routes on success.
const msgActionCompleted = "Action completed successfully."

// WrapVoidActionWithRequest wraps a void handler that also requires the MCP
// request. The request is extracted from context via RequestFromContext; if
// absent, nil is passed.
func WrapVoidActionWithRequest[T any](client *gitlabclient.Client, fn func(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client, input T) error) ActionFunc {
	return func(ctx context.Context, params map[string]any) (any, error) {
		input, err := UnmarshalParams[T](params)
		if err != nil {
			return nil, err
		}
		ctx, cancel := WithActionDeadline(ctx)
		defer cancel()
		return nil, fn(ctx, RequestFromContext(ctx), client.For(ctx), input)
	}
}

// withVoidOutput wraps inner so that a nil result is replaced by successOutput.
// Errors from inner are propagated unchanged. This lets void handlers (which
// return nil) emit a typed confirmation value without duplicating the
// UnmarshalParams + call + return pattern in every route constructor.
func withVoidOutput(inner ActionFunc, successOutput any) ActionFunc {
	return func(ctx context.Context, params map[string]any) (any, error) {
		result, err := inner(ctx, params)
		if err != nil {
			return nil, err
		}
		if result == nil {
			return successOutput, nil
		}
		return result, nil
	}
}

// typedRoute builds the route every typed constructor returns: the schemas
// of T and R, which come from the process-wide type caches and are shared,
// and a handler that bind builds for client, with bind kept so a shared
// catalog can build the same handler for another client.
func typedRoute[T, R any](client *gitlabclient.Client, bind func(*gitlabclient.Client) ActionFunc, destructive bool) ActionRoute {
	inputType := reflect.TypeFor[T]()
	return ActionRoute{
		Destructive:  destructive,
		InputType:    inputType,
		InputSchema:  inputSchemaForType(inputType),
		OutputType:   reflect.TypeFor[R](),
		OutputSchema: schemaForType(reflect.TypeFor[R]()),
	}.WithBoundHandler(client, bind)
}

// RouteAction wraps a typed function as a non-destructive ActionRoute
// and attaches the JSON Schema for the input type T and output type R.
func RouteAction[T, R any](client *gitlabclient.Client, fn func(ctx context.Context, client *gitlabclient.Client, input T) (R, error)) ActionRoute {
	return typedRoute[T, R](client, func(client *gitlabclient.Client) ActionFunc {
		return WrapAction(client, fn)
	}, false)
}

// RouteVoidAction wraps a typed void function as a non-destructive ActionRoute.
// The handler returns a typed VoidOutput confirmation so meta-tool routes
// expose structured output instead of nil content.
func RouteVoidAction[T any](client *gitlabclient.Client, fn func(ctx context.Context, client *gitlabclient.Client, input T) error) ActionRoute {
	return typedRoute[T, VoidOutput](client, func(client *gitlabclient.Client) ActionFunc {
		return withVoidOutput(WrapVoidAction(client, fn), VoidOutput{Status: "success", Message: msgActionCompleted})
	}, false)
}

// RouteActionWithRequest wraps a typed function that needs the MCP request
// as a non-destructive ActionRoute and attaches input/output schemas.
func RouteActionWithRequest[T, R any](client *gitlabclient.Client, fn func(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client, input T) (R, error)) ActionRoute {
	return typedRoute[T, R](client, func(client *gitlabclient.Client) ActionFunc {
		return WrapActionWithRequest(client, fn)
	}, false)
}

// DestructiveAction wraps a typed function as a destructive ActionRoute
// and attaches input/output schemas.
func DestructiveAction[T, R any](client *gitlabclient.Client, fn func(ctx context.Context, client *gitlabclient.Client, input T) (R, error)) ActionRoute {
	return typedRoute[T, R](client, func(client *gitlabclient.Client) ActionFunc {
		return WrapAction(client, fn)
	}, true)
}

// DestructiveVoidAction wraps a typed void function as a destructive ActionRoute.
// The handler returns a typed DeleteOutput confirmation so meta-tool routes
// expose structured output instead of nil content.
func DestructiveVoidAction[T any](client *gitlabclient.Client, fn func(ctx context.Context, client *gitlabclient.Client, input T) error) ActionRoute {
	return typedRoute[T, DeleteOutput](client, func(client *gitlabclient.Client) ActionFunc {
		return withVoidOutput(WrapVoidAction(client, fn), DeleteOutput{Status: "success", Message: msgActionCompleted})
	}, true)
}

// DestructiveActionWithRequest wraps a typed function that needs the MCP request
// as a destructive ActionRoute and attaches input/output schemas.
func DestructiveActionWithRequest[T, R any](client *gitlabclient.Client, fn func(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client, input T) (R, error)) ActionRoute {
	return typedRoute[T, R](client, func(client *gitlabclient.Client) ActionFunc {
		return WrapActionWithRequest(client, fn)
	}, true)
}

// DestructiveVoidActionWithRequest wraps a request-aware void function as a
// destructive ActionRoute with typed DeleteOutput confirmation, reusing
// WrapVoidActionWithRequest so the request-extraction logic is not duplicated.
func DestructiveVoidActionWithRequest[T any](client *gitlabclient.Client, fn func(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client, input T) error) ActionRoute {
	return typedRoute[T, DeleteOutput](client, func(client *gitlabclient.Client) ActionFunc {
		return withVoidOutput(WrapVoidActionWithRequest(client, fn), DeleteOutput{Status: "success", Message: msgActionCompleted})
	}, true)
}

// metaSchemaCompileKey returns a stable content key for compiling and
// caching a meta dispatcher's schemas across registrations, or "" (caching
// disabled) outside the default opaque mode.
//
// The opaque envelope depends only on the sorted action-name enum, so its key
// is the names. The compact and full envelopes are never compiled, and not
// for want of a key: compiling turns a map into a *jsonschema.Schema, and the
// two do not serialize alike (a boolean sub-schema comes back as an object),
// so the wire would change for those two modes. They are shared as maps
// instead, by [metaEnvelopeFor].
func metaSchemaCompileKey(name string, routes ActionMap) string {
	if currentMetaParamSchemaMode() != MetaParamSchemaOpaque {
		return ""
	}
	actions := make([]string, 0, len(routes))
	for actionName := range routes {
		actions = append(actions, actionName)
	}
	sort.Strings(actions)
	return "meta|opaque|" + name + "|" + strings.Join(actions, ",")
}

// metaEnvelopes holds one compact or full envelope per distinct routes map,
// keyed by [metaEnvelopeKey]. Single-flight, so a startup burst of servers
// for one configuration builds one envelope per key rather than one each.
var metaEnvelopes OnceMap[string, map[string]any]

// metaEnvelopeKey names a compact or full envelope by what it embeds: the
// mode, and every action with the identity of its params schema, whether it
// is destructive and the identity of its parameter guidance, the two things
// [MetaActionSchema] adds to that schema. A schema shared by a catalog cached
// per configuration has an address that is stable for the process, which is
// identity enough; a routes map carrying any schema nobody shared has no
// durable key, and reports false.
func metaEnvelopeKey(routes ActionMap, mode string) (string, bool) {
	actions := make([]string, 0, len(routes))
	for actionName := range routes {
		actions = append(actions, actionName)
	}
	sort.Strings(actions)
	var key strings.Builder
	key.WriteString("meta|" + mode)
	for _, actionName := range actions {
		route := routes[actionName]
		identity := "nil"
		if route.InputSchema != nil {
			schemaIdentity, shared := SharedSchemaIdentity(route.InputSchema)
			if !shared {
				return "", false
			}
			identity = schemaIdentity
		}
		key.WriteString("|" + actionName + "=" + identity + "|destructive=" + strconv.FormatBool(route.Destructive) + "|guidance=" + ParameterGuidanceIdentity(route.ParameterGuidance))
	}
	return key.String(), true
}

// metaEnvelopeFor returns the compact or full envelope for routes, built once
// per distinct routes map and registered as shared, so every server of one
// configuration lists one envelope and the tools/list middlewares derive
// their rewrites of it once. A routes map with no durable key gets a private
// envelope, as before.
func metaEnvelopeFor(routes ActionMap, mode string) map[string]any {
	key, ok := metaEnvelopeKey(routes, mode)
	if !ok {
		return BuildMetaToolSchema(routes, mode)
	}
	return metaEnvelopes.Load(key, func() map[string]any {
		built := BuildMetaToolSchema(routes, mode)
		ShareSchema(built)
		return built
	})
}

// FormatResultFunc converts an action result into an MCP call tool result.
type FormatResultFunc func(any) *mcp.CallToolResult

// AddMetaTool registers an action-dispatched meta-tool with route-derived
// annotations. Use it for meta-tools that may include mutating or destructive
// actions; if any route is destructive, the tool receives DestructiveHint=true.
func AddMetaTool(server *mcp.Server, name, desc string, routes ActionMap, icons []mcp.Icon, formatResult FormatResultFunc) {
	if server == nil {
		return
	}
	addMetaTool(server, name, MetaToolDescriptionPrefix(name, routes)+desc, DeriveAnnotations(routes), routes, icons, formatResult)
}

// addMetaTool registers one meta dispatcher with the envelope the active
// parameter-schema mode serves, and holds a call to that envelope's params
// definitions where the mode serves any, before the dispatcher runs. The
// mode is read once, so the envelope and the check always agree.
//
// The check is applied here rather than in [MakeMetaHandler], because the
// dynamic surface dispatches through MakeMetaHandler as well and serves no
// meta envelope: the setting changes nothing there.
func addMetaTool(server *mcp.Server, name, description string, annotations *mcp.ToolAnnotations, routes ActionMap, icons []mcp.Icon, formatResult FormatResultFunc) {
	mode := currentMetaParamSchemaMode()
	envelope := metaToolSchemaFor(routes, mode)
	tool := &mcp.Tool{
		Name:         name,
		Title:        TitleFromName(name),
		Description:  description,
		Annotations:  annotations,
		Icons:        icons,
		InputSchema:  envelope,
		OutputSchema: MetaToolOutputSchema(),
	}
	CompileToolSchemas(tool, metaSchemaCompileKey(name, routes))
	handler := MakeMetaHandler(name, routes, formatResult)
	if guard := metaParamsGuard(name, envelope, mode); guard != nil {
		dispatch := handler
		var blanks OnceMap[string, ClosedBlanks]
		handler = func(ctx context.Context, req *mcp.CallToolRequest, input MetaToolInput) (*mcp.CallToolResult, any, error) {
			// A param the action's tier left out is not in the definition
			// either, so it is answered with its tier before the definition
			// refuses it as unknown (issue 1239). An action no route serves
			// is refused by the envelope's action enum before the handler
			// runs, and the zero route it would read prunes nothing.
			if refusal := metaTierRefusal(ctx, name, routes[input.Action], &input); refusal != nil {
				LogToolRefusal(ctx, req, metaCallName(name, input.Action), RefusalInvalidParams)
				return refusal, nil, nil
			}
			input.Params = blanks.Load(input.Action, func() ClosedBlanks {
				return ClosedBlanksOf(routes[input.Action])
			}).LeaveOut(input.Params)
			if refusal := guard(input); refusal != nil {
				LogToolRefusal(ctx, req, metaCallName(name, input.Action), RefusalInvalidParams)
				return refusal, nil, nil
			}
			return dispatch(ctx, req, input)
		}
	}
	mcp.AddTool(server, tool, handler)
}

// AddReadOnlyMetaTool registers an action-dispatched meta-tool whose actions
// are all read-only list/get/search-style operations.
func AddReadOnlyMetaTool(server *mcp.Server, name, desc string, routes ActionMap, icons []mcp.Icon, formatResult FormatResultFunc) {
	if server == nil {
		return
	}
	addMetaTool(server, name, MetaToolDescriptionPrefix(name, routes)+desc, CopyReadOnlyMetaAnnotations(), routes, icons, formatResult)
}

// MakeMetaHandler creates a generic MCP tool handler that dispatches to action routes.
// The formatResult function converts the action result into an MCP response.
// If formatResult is nil, a default JSON formatter is used.
//
// Destructive actions (delete, remove, revoke, unprotect, etc.) are automatically
// intercepted with a user confirmation prompt via MCP elicitation before execution.
// Confirmation can be bypassed with GITLAB_MCP_YOLO_MODE/AUTOPILOT env vars or by passing
// "confirm": true in the action params.
func MakeMetaHandler(toolName string, routes ActionMap, formatResult FormatResultFunc) func(ctx context.Context, req *mcp.CallToolRequest, input MetaToolInput) (*mcp.CallToolResult, any, error) {
	if formatResult == nil {
		formatResult = defaultFormatResult
	}
	return func(ctx context.Context, req *mcp.CallToolRequest, input MetaToolInput) (*mcp.CallToolResult, any, error) {
		route, refusal, validationResult := validateMetaToolInput(ctx, toolName, routes, &input)
		if validationResult != nil {
			LogToolRefusal(ctx, req, metaCallName(toolName, input.Action), refusal)
			return validationResult, nil, nil
		}
		// Before the confirmation and the route's safe-mode preview, so a
		// write a fine-grained session may not run is refused rather than
		// offered for confirmation or previewed. See [FineGrainedRefusal].
		if withheld := FineGrainedRefusal(ctx, req, metaCallName(toolName, input.Action), route.ActionID, ""); withheld != nil {
			return withheld, nil, nil
		}
		// input.Action is the route now, after both alias rewrites, and it is
		// what telemetry should name rather than what the arguments said:
		// get with an environment name runs protected_get. The dynamic surface
		// enters this handler too, so this one call covers both surfaces.
		mcpotel.RecordDispatch(ctx, toolName, input.Action)

		// A member an object of the call leaves out, which the decoder would
		// fill with its zero and the handler send. See
		// [MissingNestedParamsRefusal].
		if refused := MissingNestedParamsRefusal(metaCallName(toolName, input.Action), route, input.Params); refused != nil {
			LogToolRefusal(ctx, req, metaCallName(toolName, input.Action), RefusalInvalidParams)
			return refused, nil, nil
		}
		// Before the confirmation and the route's safe-mode preview, which
		// answers in place of the handler and its enum guard, so a value
		// outside an enum no served schema carries is refused rather than
		// previewed or offered for confirmation. See [UnservableEnumRefusal].
		if refused := UnservableEnumRefusal(metaCallName(toolName, input.Action), route, input.Params); refused != nil {
			LogToolRefusal(ctx, req, metaCallName(toolName, input.Action), RefusalInvalidParams)
			return refused, nil, nil
		}

		// Confirm destructive actions before execution using route metadata.
		if route.Destructive {
			prompt := i18n.New(i18n.ConfirmDestructiveMeta, i18n.S("tool", toolName), i18n.S("action", input.Action))
			guard, guardErr := ConfirmDestructiveAction(ctx, req, route, input.Params, prompt)
			if guardErr != nil {
				// A protocol fault, not a tool outcome: it goes out as a
				// JSON-RPC error rather than as tool output the model is
				// invited to fix.
				return nil, nil, guardErr
			}
			if guard != nil {
				LogToolRefusal(ctx, req, metaCallName(toolName, input.Action), RefusalNeedsConfirmation)
				return guard, nil, nil
			}
		}

		// Store the request in context so WrapActionWithRequest handlers can access it.
		actionCtx := ContextWithRequest(ctx, req)

		start := time.Now()
		result, err := route.Handler(actionCtx, input.Params)
		// Not every handler goes through the wrapping helpers, and one that
		// wraps a client-go error with %w itself hands the whole upstream body
		// to the response text and to the log line. See [SanitizeError].
		err = SanitizeError(err)
		if inputResult, needsInput := InputRequiredResultFromError(err); needsInput {
			return inputResult, nil, nil
		}
		if err != nil {
			LogToolCallAll(ctx, req, metaCallName(toolName, input.Action), start, nil, err)
			if validationErr, matched := errors.AsType[*ParamValidationError](err); matched {
				return ErrorResult(cmp.Or(callNameFrom(ctx), metaCallName(toolName, input.Action)) + ": " + validationErr.Error()), nil, nil
			}
			return nil, nil, FineGrainedErrorNote(ctx, route.ActionID, err)
		}
		callResult, structured := FinishToolResult(FineGrainedNotes(ctx, route.ActionID, input.Params, formatResult(result), result), result, route, input.Params)
		LogToolCallAll(ctx, req, metaCallName(toolName, input.Action), start, callResult, nil)
		return callResult, structured, nil
	}
}

// It returns the refusal class alongside the result, so a rejection can be
// counted by kind rather than merely observed: a deployment whose clients keep
// naming actions that do not exist has a different problem from one whose
// clients keep omitting a required parameter, and neither used to appear in the
// log at all.
//
// An action the routes do not carry is answered with its cause when ctx
// carries one for it ([WithWithheldAnswer]): an action the session's
// configuration withheld from the group is not a typo, and listing the
// valid actions after it reads as if it were (issue 1282).
func validateMetaToolInput(ctx context.Context, toolName string, routes ActionMap, input *MetaToolInput) (ActionRoute, string, *mcp.CallToolResult) {
	if input.Action == "" {
		return ActionRoute{}, RefusalInvalidParams, ErrorResult(fmt.Sprintf("%s: 'action' is required. Valid actions: %s", toolName, ValidActionsString(routes)))
	}
	input.Action = NormalizeActionAlias(input.Action, routes)
	input.Action = normalizeActionAliasForParams(toolName, input.Action, input.Params, routes)
	route, ok := routes[input.Action]
	if !ok {
		if answer, withheld := withheldAnswerFor(ctx, toolName, input.Action); withheld {
			return ActionRoute{}, RefusalUnknownAction, ErrorResult(answer)
		}
		return ActionRoute{}, RefusalUnknownAction, ErrorResult(fmt.Sprintf("%s: unknown action %q. Valid actions: %s", toolName, input.Action, ValidActionsString(routes)))
	}
	if result := metaTierRefusal(ctx, toolName, route, input); result != nil {
		return ActionRoute{}, RefusalInvalidParams, result
	}
	if result := validateMetaToolParams(toolName, route, input); result != nil {
		return ActionRoute{}, RefusalInvalidParams, result
	}
	return route, "", nil
}

// metaTierRefusal refuses a meta call sending params its action's tier left
// out of the served schema ([TierPrunedParams]), with the tier each needs,
// before the params are decoded into the route's input type, where the field
// still exists and would be sent (issue 1239). The session's tier is the one
// the call middleware handed over ([WithSessionTier]). It is nil for every
// other call.
func metaTierRefusal(ctx context.Context, toolName string, route ActionRoute, input *MetaToolInput) *mcp.CallToolResult {
	pruned := TierPrunedParams(route, input.Params)
	if len(pruned) == 0 {
		return nil
	}
	served, known := sessionTierFrom(ctx)
	return TierPrunedParamsRefusal(metaCallName(toolName, input.Action), route, pruned, served, known)
}

// callNameKey keys the name a caller knows its call by.
type callNameKey struct{}

// WithCallName hands the meta handler the name of the call it answers, for the
// dynamic surface, which runs its actions through that handler: a refusal that
// named the meta-tool would send the caller to a tool its session does not
// serve.
func WithCallName(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, callNameKey{}, name)
}

// callNameFrom returns the name [WithCallName] gave, empty when there is none.
func callNameFrom(ctx context.Context) string {
	name, _ := ctx.Value(callNameKey{}).(string)
	return name
}

// metaCallName is how a meta-tool action is named in a log record.
func metaCallName(toolName, action string) string {
	if action == "" {
		return toolName
	}
	return fmt.Sprintf("%s/%s", toolName, action)
}

func validateMetaToolParams(toolName string, route ActionRoute, input *MetaToolInput) *mcp.CallToolResult {
	if input.Params == nil {
		required := requiredParamNames(route.InputSchema)
		if len(required) > 0 {
			return ErrorResult(fmt.Sprintf("%s/%s: 'params' is required for this action. Required params: %s.", toolName, input.Action, strings.Join(required, ", ")))
		}
	}
	if missing := missingRequiredParamNames(route.InputSchema, input.Params); len(missing) > 0 && !hasUnknownParamNames(route.InputSchema, input.Params) {
		return ErrorResult(fmt.Sprintf("%s/%s: missing required params: %s. Put action-specific fields under params.", toolName, input.Action, strings.Join(missing, ", ")))
	}
	return nil
}

func requiredParamNames(schema map[string]any) []string {
	if schema == nil {
		return nil
	}
	rawRequired, ok := schema["required"]
	if !ok {
		return nil
	}
	var names []string
	switch values := rawRequired.(type) {
	case []any:
		for _, value := range values {
			if name, isString := value.(string); isString && name != "" {
				names = append(names, name)
			}
		}
	case []string:
		for _, name := range values {
			if name != "" {
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	return names
}

func missingRequiredParamNames(schema, params map[string]any) []string {
	if len(params) == 0 {
		return requiredParamNames(schema)
	}
	var missing []string
	for _, name := range requiredParamNames(schema) {
		if _, ok := params[name]; !ok {
			missing = append(missing, name)
		}
	}
	return missing
}

func hasUnknownParamNames(schema, params map[string]any) bool {
	if len(params) == 0 {
		return false
	}
	properties, ok := schema["properties"].(map[string]any)
	if !ok || len(properties) == 0 {
		return false
	}
	for name := range params {
		if _, exists := properties[name]; !exists {
			return true
		}
	}
	return false
}

// defaultFormatResult serializes the action result as JSON text content.
func defaultFormatResult(result any) *mcp.CallToolResult {
	if result == nil {
		return SuccessResult("ok")
	}
	data, err := json.Marshal(result)
	if err != nil {
		return SuccessResult(fmt.Sprintf("%v", result))
	}
	return SuccessResult(string(data))
}

// ValidActionsString returns a sorted, comma-separated list of action names.
func ValidActionsString(routes ActionMap) string {
	actions := make([]string, 0, len(routes))
	for k := range routes {
		actions = append(actions, k)
	}
	sort.Strings(actions)
	return strings.Join(actions, ", ")
}

// MetaToolSchema builds a JSON Schema for a meta-tool with the action field
// constrained to an enum of valid action names extracted from the routes map.
// Setting this as Tool.InputSchema ensures the LLM sees the exact list of
// valid actions in the schema, enabling first-try action selection.
//
// The strategy used (opaque, compact, full) is read from the package-level
// mode set via [SetMetaParamSchemaMode]. Default is opaque. Callers that
// always want the opaque envelope regardless of global configuration should
// invoke [BuildMetaToolSchema] directly.
//
// The opaque envelope is small and is compiled and cached by name downstream
// (see [CompileToolSchemas]). The compact and full envelopes embed every
// action's params schema and are served as maps, so they are shared as maps,
// one per distinct routes map (see [metaEnvelopeFor]).
func MetaToolSchema(routes ActionMap) map[string]any {
	return metaToolSchemaFor(routes, currentMetaParamSchemaMode())
}

// metaToolSchemaFor is [MetaToolSchema] under the mode given rather than the
// active one, for a caller that reads the mode once for more than the schema.
func metaToolSchemaFor(routes ActionMap, mode string) map[string]any {
	if mode == MetaParamSchemaOpaque {
		return BuildMetaToolSchema(routes, mode)
	}
	return metaEnvelopeFor(routes, mode)
}

// Meta-tool param schema mode constants. Mirrors the values accepted by the
// META_PARAM_SCHEMA env var and --meta-param-schema CLI flag in package
// config. Duplicated here to avoid an import cycle (config → toolutil → mcp).
const (
	MetaParamSchemaOpaque  = "opaque"
	MetaParamSchemaCompact = "compact"
	MetaParamSchemaFull    = "full"
)

// metaParamSchemaMode is the package-level mode consulted by MetaToolSchema.
// It is intended to be set exactly once at startup (before any meta-tool is
// registered) via SetMetaParamSchemaMode. Reads/writes are guarded by a
// mutex purely to satisfy the race detector during concurrent test setups —
// the production lifecycle is single-writer-then-many-readers.
var (
	metaParamSchemaMu   sync.RWMutex
	metaParamSchemaMode = MetaParamSchemaOpaque
)

// MetaParamSchemaMode reports the meta-tool input schema strategy currently
// selected by [SetMetaParamSchemaMode]: "opaque", "compact" or "full".
// Callers that memoize a registered surface must key on it, because the
// same registration produces different input schemas under each mode.
func MetaParamSchemaMode() string {
	return currentMetaParamSchemaMode()
}

// SetMetaParamSchemaMode selects the meta-tool input schema strategy used by
// [MetaToolSchema]. Accepts "opaque" (default), "compact", or "full". Any
// other value is coerced to opaque so that misconfiguration cannot break the
// tools/list payload. Must be called before meta-tools are registered; later
// calls only affect schemas built after the call returns.
func SetMetaParamSchemaMode(mode string) {
	metaParamSchemaMu.Lock()
	defer metaParamSchemaMu.Unlock()
	setMetaParamSchemaModeLocked(mode)
}

// SetMetaParamSchemaModeScoped selects the meta-tool input schema strategy and
// returns a restore function for tests that temporarily override the global mode.
func SetMetaParamSchemaModeScoped(mode string) func() {
	metaParamSchemaMu.Lock()
	previous := metaParamSchemaMode
	setMetaParamSchemaModeLocked(mode)
	metaParamSchemaMu.Unlock()
	return func() {
		metaParamSchemaMu.Lock()
		defer metaParamSchemaMu.Unlock()
		metaParamSchemaMode = previous
	}
}

func setMetaParamSchemaModeLocked(mode string) {
	switch mode {
	case MetaParamSchemaOpaque, MetaParamSchemaCompact, MetaParamSchemaFull:
		metaParamSchemaMode = mode
	default:
		metaParamSchemaMode = MetaParamSchemaOpaque
	}
}

// currentMetaParamSchemaMode returns the active mode for MetaToolSchema.
func currentMetaParamSchemaMode() string {
	metaParamSchemaMu.RLock()
	defer metaParamSchemaMu.RUnlock()
	return metaParamSchemaMode
}

// metaToolParamsDescription is the canonical description for the params
// property generated in every meta-tool input schema, regardless of mode. Its
// last sentence points the LLM at the per-action detail available via the
// gitlab://tools resource. It is written out whole rather than joined from two
// constants, because a join at package level sits in no block Go's coverage
// counts.
const metaToolParamsDescription = "Action-specific parameters as a JSON object. Required and optional fields differ per action. This envelope schema stays broad. Runtime validation applies the chosen action's schema after reserved meta keys like `confirm` are stripped. For the JSON Schema of a specific action's `params`, read the MCP resource `gitlab://tools/{tool}.{action}` (replace placeholders with the tool name and the chosen action)."

// metaToolInlineParamsDescription is the description of the params property
// under the compact and full modes, which serve each action's params schema
// under $defs, named after the action, and hold a call to it. No keyword of
// the envelope refers to the definitions, and a client may drop definitions
// nothing refers to before its model reads the schema, so the description
// names the resource that serves the same schema as well.
const metaToolInlineParamsDescription = "Action-specific parameters as a JSON object, held to the schema under `$defs` named after the chosen action (`$defs.{action}`): a call that does not match it is refused before the action runs. Reserved meta keys like `confirm` go inside params. The MCP resource `gitlab://tools/{tool}.{action}` serves the same schema with its descriptions, and is where to read it if `$defs` is not shown."

// BuildMetaToolSchema returns the input schema for a meta-tool given the
// chosen mode. Unknown modes silently fall back to MetaParamSchemaOpaque so
// that callers cannot break the tools/list payload by passing a typo.
//
//   - opaque:  legacy {action, params:any} envelope (default).
//   - full:    the envelope with the full params schema [MetaActionSchema]
//     serves for each action under $defs, named after the action.
//   - compact: the same definitions, with descriptions and $defs stripped
//     from each.
//
// No mode puts a combinator or a conditional at the root (see
// [rootCombinatorKeywords]). The two inline modes used to hold params to the
// action's schema through a root allOf of if/then conditionals, one per
// action, which the Anthropic Messages API refuses for the whole tool list.
// What the conditional held a call to, the dispatcher holds it to now, against
// the same definition ([metaParamsGuard]), so the schema still says what is
// refused and a refusal is still the validator's, which names a field that is
// missing or of the wrong type. The alternatives a definition states at its
// root are left to the action's handler, which names the parameters.
func BuildMetaToolSchema(routes ActionMap, mode string) map[string]any {
	actions := make([]string, 0, len(routes))
	for name := range routes {
		actions = append(actions, name)
	}
	sort.Strings(actions)

	inline := mode == MetaParamSchemaFull || mode == MetaParamSchemaCompact
	paramsDescription := metaToolParamsDescription
	if inline {
		paramsDescription = metaToolInlineParamsDescription
	}
	base := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{
				"type":        "string",
				"enum":        actions,
				"description": "Action to perform. Pick exactly one of the values in `enum`. Each action expects its own `params` object. See the tool description for the per-action parameter list.",
			},
			"params": map[string]any{
				"type":                 "object",
				"description":          paramsDescription,
				"additionalProperties": true,
			},
		},
		"required":             []any{"action"},
		"additionalProperties": false,
	}
	// MetaParamSchemaOpaque, or an unknown mode, is the envelope alone.
	if inline {
		base["$defs"] = buildMetaActionDefinitions(routes, actions, mode == MetaParamSchemaCompact)
	}
	return base
}

// MetaToolDescriptionPrefix builds a fixed-format header that should be
// prepended to a meta-tool's user-supplied description. The header gives
// LLMs a literal JSON usage example based on a representative action and
// points at the gitlab://tools resource for per-action params schemas.
// Returns an empty string when routes is empty so callers degrade gracefully
// rather than emit a malformed header.
func MetaToolDescriptionPrefix(toolName string, routes ActionMap) string {
	if len(routes) == 0 {
		return ""
	}
	actions := make([]string, 0, len(routes))
	for name := range routes {
		actions = append(actions, name)
	}
	sort.Strings(actions)
	exampleAction := metaToolExampleAction(actions)
	guidance := metaToolActionGuidanceSummary(routes, actions) + metaToolParameterGuidanceSummary(routes, actions)
	idRule := ""
	if guidance != "" {
		idRule = metaToolGuidanceIDRule(toolName, exampleAction)
	}
	return fmt.Sprintf(
		"Use {\"action\":%q,\"params\":{...}}. The only top-level keys are action and params.\nAction params schema: gitlab://tools/%s.<action>.%s%s\n\n",
		exampleAction, toolName, idRule, guidance,
	)
}

// metaToolGuidanceIDRule says how the canonical IDs the guidance names are
// called on the meta surface (issue 1325). The guidance is each action's Usage
// line and parameter guidance, written once for every surface, and it names
// other actions by canonical ID, "Use issue.get for one of them", which the
// meta tool's action argument refuses. A catalog action is the action after
// the dot on the gitlab_<domain> meta tool, and the one standalone action any
// guidance names, discover_project.resolve in project.get's, is
// gitlab_discover_project itself, a tool that takes no action, so one sentence
// on the header resolves all of them, with an example drawn from this tool's
// own actions, and leaves the guidance as the one text every surface serves.
// A test in internal/tools holds that claim to the catalog.
func metaToolGuidanceIDRule(toolName, exampleAction string) string {
	return fmt.Sprintf(" A domain.action ID below is the action after the dot on the gitlab_<domain> tool, "+
		"or that tool itself where it takes no action, so %s.%s is {\"action\":%q} on this one.",
		strings.TrimPrefix(toolName, "gitlab_"), exampleAction, exampleAction)
}

func metaToolExampleAction(sortedActions []string) string {
	for _, candidate := range []string{"list", "get", "search", "create", "update"} {
		if slices.Contains(sortedActions, candidate) {
			return candidate
		}
	}
	return sortedActions[0]
}

//gitlab:allow-unescaped usage: the usage sentence an ActionSpec declares for its action, compiled in rather than read from GitLab, on a line of a served tool description.
func metaToolActionGuidanceSummary(routes ActionMap, actionNames []string) string {
	var lines []string
	for _, action := range actionNames {
		usage := strings.TrimSpace(routes[action].Usage)
		if usage == "" {
			continue
		}
		usage = strings.Join(strings.Fields(usage), " ")
		lines = append(lines, fmt.Sprintf("- %s: %s", action, usage))
	}
	if len(lines) == 0 {
		return ""
	}
	return "\nAction guidance:\n" + strings.Join(lines, "\n")
}

//gitlab:allow-unescaped name: a parameter name from an ActionSpec's parameter guidance, compiled in rather than read from GitLab, on a line of a served tool description.
func metaToolParameterGuidanceSummary(routes ActionMap, actionNames []string) string {
	var lines []string
	for _, action := range actionNames {
		guidance := routes[action].ParameterGuidance
		if len(guidance) == 0 {
			continue
		}
		params := make([]string, 0, len(guidance))
		for name := range guidance {
			params = append(params, name)
		}
		sort.Strings(params)
		for _, name := range params {
			item := guidance[name]
			if item.SemanticRole == "" && item.ValueSource == "" && len(item.CommonConfusions) == 0 {
				continue
			}
			line := fmt.Sprintf("- %s.%s", action, name)
			if item.SemanticRole != "" {
				line += ": " + item.SemanticRole
			}
			// Sentence-styled facets rather than semicolon joiners: some MCP
			// gateway validators reject any description carrying a semicolon,
			// and these joiners put one on thousands of served lines. The
			// TrimSuffix keeps a facet that already ends in a period from
			// producing ".." when the next facet appends its own.
			if item.ValueSource != "" {
				line = strings.TrimSuffix(line, ".") + ". Source: " + item.ValueSource
			}
			if len(item.CommonConfusions) > 0 {
				line = strings.TrimSuffix(line, ".") + ". Avoid: " + strings.Join(item.CommonConfusions, ", ")
			}
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "\nParameter guidance:\n" + strings.Join(lines, "\n")
}

// StripMetaToolDescriptionPrefix removes the generated meta-tool usage header
// added by MetaToolDescriptionPrefix while preserving standalone descriptions
// that happen to start with an example.
func StripMetaToolDescriptionPrefix(description string) string {
	// strings.Split answers at least one element, and a two-line header with
	// nothing after it is handed back whole by the last test below, so the
	// only length that must stop here is one.
	lines := strings.Split(description, "\n")
	if len(lines) == 1 {
		return description
	}

	firstLine := strings.TrimSpace(lines[0])
	secondLine := strings.TrimSpace(lines[1])
	hasUsageExample := strings.Contains(firstLine, `Use {"action":`) || strings.Contains(firstLine, `Example: {"action":`)
	hasSchemaHint := strings.HasPrefix(secondLine, "Action params schema:") || strings.HasPrefix(secondLine, "For the params schema of any action")
	if !hasUsageExample || !hasSchemaHint {
		return description
	}

	start := 2
	for start < len(lines) {
		section := strings.TrimSpace(lines[start])
		if section != "Action guidance:" && section != "Parameter guidance:" {
			break
		}
		start++
		for start < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[start]), "- ") {
			start++
		}
	}
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	if start >= len(lines) {
		return description
	}
	return strings.Join(lines[start:], "\n")
}

// buildMetaActionDefinitions constructs the $defs of the full and compact
// modes: each action's params schema, the one [MetaActionSchema] serves
// (compacted for compact), under the action's name.
//
// The params schema is MetaActionSchema's rather than the route's own because
// the route's is closed and carries no confirm property, and a destructive
// meta action is confirmed through params.confirm by a client that cannot
// answer an elicitation. Holding a call to the route's schema refused that
// call on every destructive action in full mode, which left such a client no
// way to run one (issue 1324).
//
// The definitions hold nothing by themselves, since no keyword refers to
// them: [metaParamsGuard] holds a call's params to the one its action names.
// They are not branches of a oneOf under params either, which would have the
// SDK refuse a call matching none of them as "did not validate against any of
// [<anonymous schema> ...]", naming neither the action nor the field.
//
// Each definition serves no enum that is not a list of non-empty strings:
// the full one states such an enum's values in the property's description
// ([withoutUnservableEnums]) and the compact one in a description of its own,
// as the individual surface does, while gitlab://tools and find keep reading
// MetaActionSchema's, enum included (issue 1508).
func buildMetaActionDefinitions(routes ActionMap, sortedActions []string, compact bool) map[string]any {
	definitions := make(map[string]any, len(sortedActions))
	for _, action := range sortedActions {
		params := MetaActionSchema(routes[action])
		if compact {
			params = compactParamsSchema(params)
		} else {
			params = withoutUnservableEnums(params)
		}
		definitions[action] = params
	}
	return definitions
}

// metaParamsGuard returns, for the full and compact modes, a check that holds
// a call's params to the definition the envelope serves for its action under
// $defs, and nil for every other mode, which holds params to nothing before
// the action runs. The check answers with the refusal a caller is shown, or
// nil when the call passes.
//
// It is the check the root allOf of if/then conditionals used to make through
// the SDK's validation of the arguments, and it runs where that did, before
// anything else of the dispatcher: the action named as the call sent it, its
// params against that action's definition. A call that leaves params out is
// held to it as an empty object, which asks it for the action's required
// fields as the conditional's then did, without also refusing, as that then
// did, an action needing nothing whose params were left out. An action the
// envelope defines no schema for, which the action enum refuses before a
// meta call reaches here, is left to the dispatcher.
//
// The definition is held without the combinators and conditionals at its
// root ([rootCombinatorKeywords]), as the individual surface serves the
// action's schema. A root oneOf or anyOf is how an action states
// alternatives, and its handler refuses a call completing none of them, or
// two that exclude each other, in words that name the parameters. Holding
// the call to them here refused it first, with the validator's "oneOf: did
// not validate against any of [<anonymous schema> ...]", which names none
// (issue 1884). The served definition keeps them, as the catalog does.
//
// Each definition is resolved once, the first time a call names its action.
// One that cannot be resolved holds nothing, as the SDK would have refused
// to register a tool whose schema it could not resolve.
func metaParamsGuard(toolName string, envelope map[string]any, mode string) func(MetaToolInput) *mcp.CallToolResult {
	if mode != MetaParamSchemaFull && mode != MetaParamSchemaCompact {
		return nil
	}
	definitions, _ := envelope["$defs"].(map[string]any)
	var resolved OnceMap[string, *jsonschema.Resolved]
	return func(input MetaToolInput) *mcp.CallToolResult {
		definition, defined := definitions[input.Action].(map[string]any)
		if !defined {
			return nil
		}
		schema := resolved.Load(input.Action, func() *jsonschema.Resolved {
			return resolveMetaDefinition(withoutRootCombinators(definition))
		})
		if schema == nil {
			return nil
		}
		params := input.Params
		if params == nil {
			params = map[string]any{}
		}
		if err := schema.Validate(params); err != nil {
			return ErrorResult(fmt.Sprintf("%s/%s: params do not match the schema of this action: %v", toolName, input.Action, err))
		}
		return nil
	}
}

// resolveMetaDefinition resolves one action's params definition for
// validation, through its JSON form, and nil when it cannot be.
func resolveMetaDefinition(definition map[string]any) *jsonschema.Resolved {
	data, err := json.Marshal(definition)
	if err != nil {
		return nil
	}
	schema := new(jsonschema.Schema)
	if json.Unmarshal(data, schema) != nil {
		return nil
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return nil
	}
	return resolved
}

// compactParamsSchema returns a reduced copy of a per-action params schema
// containing only property names with their declared type and (when present)
// enum values, those of a list on its items, an enum that is not a list of
// non-empty strings becoming a description that names its values
// ([ServableEnum]). Descriptions, required, and $defs are dropped otherwise.
// A top-level $ref is resolved against the schema's own $defs once, then
// $defs is discarded. Best-effort: shapes we don't recognize are replaced
// with an open object schema rather than panicking.
func compactParamsSchema(s map[string]any) map[string]any {
	if s == nil {
		return nil
	}
	resolved := resolveTopLevelRef(s)
	props, _ := resolved["properties"].(map[string]any)
	if props == nil {
		return map[string]any{
			"type":                 "object",
			"additionalProperties": true,
		}
	}
	compact := make(map[string]any, len(props))
	for k, v := range props {
		pm, ok := v.(map[string]any)
		if !ok {
			compact[k] = map[string]any{}
			continue
		}
		entry := compactProperty(pm)
		// The values of a list are its elements', so its enum sits on them.
		if items, _ := pm["items"].(map[string]any); items["enum"] != nil {
			entry["items"] = compactProperty(items)
		}
		if declaresObjectType(pm) {
			entry["additionalProperties"] = compactAdditionalProperties(pm)
		}
		compact[k] = entry
	}
	return map[string]any{
		"type":                 "object",
		"properties":           compact,
		"additionalProperties": true,
	}
}

// compactProperty is what the compact schema says of one property, or of the
// elements of a list: its type and the values its enum closes it to.
func compactProperty(property map[string]any) map[string]any {
	entry := map[string]any{}
	if t, has := property["type"]; has {
		entry["type"] = t
	}
	if e, has := property["enum"]; has {
		if ServableEnum(e) {
			entry["enum"] = e
		} else {
			// An enum no client may be served keeps its values in a
			// description of its own, which compact otherwise drops.
			values, _ := enumValues(e)
			entry["description"] = describeEnumValues("", values)
		}
	}
	return entry
}

// declaresObjectType reports whether a property schema's type is object, on
// its own or as one of a list of types such as ["object", "null"].
func declaresObjectType(pm map[string]any) bool {
	switch t := pm["type"].(type) {
	case string:
		return t == "object"
	case []any:
		for _, item := range t {
			if item == "object" {
				return true
			}
		}
	}
	return false
}

// compactAdditionalProperties is what the compact entry of an object-typed
// property says about the keys it accepts. The entry drops the property's
// own properties, and the schema lockdown closes every object that does not
// declare additionalProperties, so an entry that said nothing would refuse
// every key: a map such as a GraphQL document's variables, and a struct such
// as a bulk import's configuration, whose url and access_token the compact
// schema no longer lists. The entry is therefore open, keeping the value type
// of a map whose values declare one, and closed only for an object the full
// schema closes without naming a single key, which accepts none either way.
func compactAdditionalProperties(pm map[string]any) any {
	switch additional := pm["additionalProperties"].(type) {
	case bool:
		props, _ := pm["properties"].(map[string]any)
		return additional || len(props) > 0
	case map[string]any:
		if t, has := additional["type"]; has {
			return map[string]any{"type": t}
		}
	}
	return true
}

// resolveTopLevelRef returns the schema with a top-level "$ref" replaced by
// the referenced $defs entry. If no top-level $ref is present, returns s.
func resolveTopLevelRef(s map[string]any) map[string]any {
	ref, _ := s["$ref"].(string)
	if ref == "" {
		return s
	}
	defs, _ := s["$defs"].(map[string]any)
	if defs == nil {
		return s
	}
	const prefix = "#/$defs/"
	if !strings.HasPrefix(ref, prefix) {
		return s
	}
	target, _ := defs[ref[len(prefix):]].(map[string]any)
	if target == nil {
		return s
	}
	return target
}

// ActionDispatchOutputSchema returns a permissive JSON Schema for tools whose
// exact structured result depends on the selected catalog action.
//
// The pagination properties are the JSON names of [PaginationOutput], the
// block a list read over REST carries, and a test reads them off the struct.
// They are not marked required, and the object stays open, because a list read
// over GraphQL carries its cursor block ([GraphQLPaginationOutput]) under the
// same key, and the SDK validates every result against this schema.
func ActionDispatchOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"description":          "Result envelope. Top-level shape varies per action and matches the chosen action's typed output. Includes optional cross-cutting fields documented below.",
		"additionalProperties": true,
		"properties": map[string]any{
			"next_steps": map[string]any{
				"type":        "array",
				"description": "Optional. Suggested follow-up actions or tool calls for the LLM, contextual to the result.",
				"items":       map[string]any{"type": "string"},
			},
			"pagination": map[string]any{
				"type":                 "object",
				"description":          "Present on list actions. A REST list carries the fields below: while `has_more` is true, call again with `page` set to `next_page`, or on a keyset page with `page_token` set to `next_page_token`. A GraphQL list carries cursor fields instead: while `has_next_page` is true, pass `end_cursor` as `after`.",
				"additionalProperties": true,
				"properties": map[string]any{
					"page":        map[string]any{"type": "integer", "description": "Current 1-based page index."},
					"per_page":    map[string]any{"type": "integer", "description": "Items per page."},
					"total_items": map[string]any{"type": "integer", "description": "Items across all pages, 0 when GitLab sends no total."},
					"total_pages": map[string]any{"type": "integer", "description": "Pages in all, 0 when GitLab sends no total."},
					"next_page":   map[string]any{"type": "integer", "description": "Next page index on an offset page that has a successor. It is 0 on the last page and on every keyset page, whose successor is `next_page_token`."},
					"prev_page":   map[string]any{"type": "integer", "description": "Previous page index when applicable."},
					"has_more":    map[string]any{"type": "boolean", "description": "True when GitLab named a next page: `next_page` on an offset page, `next_page_token` on a keyset page. A keyset link can lead to one empty page after the last rows."},
					"next_page_token": map[string]any{
						"type":        "string",
						"description": "On a page GitLab served by keyset pagination, which names no next_page, the value to pass back unchanged as `page_token` for the next page. Absent otherwise.",
					},
				},
			},
		},
	}
}

// MetaToolOutputSchema returns the shared action-dispatch output schema used by
// meta-tools.
func MetaToolOutputSchema() map[string]any {
	return ActionDispatchOutputSchema()
}

// DeriveAnnotations computes tool-level MCP annotations from the route map.
// If any route is destructive, returns a copy of MetaAnnotations (DestructiveHint: true).
// If all routes are non-destructive, returns a copy of NonDestructiveMetaAnnotations.
// Each call returns a fresh copy to avoid aliasing the shared singletons.
func DeriveAnnotations(routes ActionMap) *mcp.ToolAnnotations {
	for _, r := range routes {
		if r.Destructive {
			cp := *MetaAnnotations
			return &cp
		}
	}
	cp := *NonDestructiveMetaAnnotations
	return &cp
}

// CopyReadOnlyMetaAnnotations returns a copy of ReadOnlyMetaAnnotations so
// callers never alias the shared singleton.
//
// Note on ToolAnnotations.Title: it is deliberately left unset here and in
// [DeriveAnnotations]. Since MCP 2025-06-18 a Tool carries its own top-level
// Title, and the display-name precedence is Title → Annotations.Title → Name,
// so setting both only duplicates the string in every tools/list response. The
// individual-tool projection has always relied on the top-level Title alone;
// the meta surface now matches it.
func CopyReadOnlyMetaAnnotations() *mcp.ToolAnnotations {
	a := *ReadOnlyMetaAnnotations
	return &a
}
