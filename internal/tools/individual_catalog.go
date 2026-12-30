// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// IndividualCatalogRegisterOptions controls how catalog actions are
// projected into the individual-tool MCP surface.
//
// ApplyEditionFilters enables CE/Enterprise/GitLab.com gating; Enterprise
// and GitLabDotCom flag the deployment type. ReadOnlyOnly restricts
// registration to read-only actions. SafeMode routes mutating actions
// through the safe-mode preview handler. IncludeHiddenActions keeps
// individual tools whose [toolutil.IndividualToolSpec.Hidden] flag is
// true. IncludeStandaloneUtilities allows runtime/interactive/server
// maintenance utility groups. AllowedToolNames and ExcludeToolNames are
// post-filter allow/exclude lists. DescriptionForTool computes a
// per-action description when the spec does not provide one.
//
// ExcludeToolNames is not how the server applies --exclude-tools, and no
// production path sets it. It matches a projected individual tool name
// exactly, while an operator's entry may also be a group name or a
// canonical action ID. The server narrows the catalog through
// [ExcludeFromCatalog] before this projection runs and narrows the
// standalone utilities through [ExcludedStandaloneTools], so both paths
// ask the catalog's one rule; setting this field for that purpose would add
// the kind of private matcher that rule replaced.
type IndividualCatalogRegisterOptions struct {
	ApplyEditionFilters        bool
	Enterprise                 bool
	GitLabDotCom               bool
	ReadOnlyOnly               bool
	SafeMode                   bool
	IncludeHiddenActions       bool
	IncludeStandaloneUtilities bool
	AllowedToolNames           []string
	ExcludeToolNames           []string
	DescriptionForTool         func(actioncatalog.Action) string
	// SchemaCacheKey, when non-empty, enables process-wide reuse of compiled
	// tool schemas across registrations (see toolutil.CompileToolSchemas).
	// It must uniquely identify the catalog's schema content — RegisterAll
	// passes the instance tier. Leave empty when the schemas may vary for
	// the same tier (none of the production surfaces do).
	SchemaCacheKey string
}

// individualCatalogRegisterState carries the gating sets and registered
// tool names for a single [RegisterIndividualCatalogTools] invocation.
// Tracking registrations in a map ensures duplicate individual tool names
// are registered at most once even when the catalog contains them.
type individualCatalogRegisterState struct {
	opts       IndividualCatalogRegisterOptions
	allowed    map[string]struct{}
	excluded   map[string]struct{}
	registered map[string]struct{}
	calls      toolutil.ActionCallResolver
	routes     map[string]toolutil.ActionRoute
}

// RegisterIndividualCatalogTools registers individual MCP tools by
// projecting eligible actions from the canonical action catalog onto the
// supplied server. Nil server or catalog inputs are accepted as no-ops
// so startup paths that pre-flight the catalog remain safe. The function
// applies the gating rules documented on
// [IndividualCatalogRegisterOptions] in order: edition → surface kind →
// allow/exclude → read-only filter.
func RegisterIndividualCatalogTools(server *mcp.Server, catalog *actioncatalog.Catalog, opts IndividualCatalogRegisterOptions) {
	if server == nil || catalog == nil {
		return
	}
	state := individualCatalogRegisterState{opts: opts, allowed: stringSet(opts.AllowedToolNames), excluded: stringSet(opts.ExcludeToolNames), registered: make(map[string]struct{}), routes: make(map[string]toolutil.ActionRoute)}
	// The handlers resolve their next steps only once every tool is
	// registered, so a step can name a tool registered after the one that
	// writes it, and one this registration left out is not answered.
	names := IndividualActionCalls(catalog)
	state.calls = func(actionID string) (string, bool) {
		name, ok := names(actionID)
		if !ok {
			return "", false
		}
		_, registered := state.registered[name]
		return name, registered
	}
	for _, group := range catalog.Groups() {
		registerIndividualCatalogGroup(server, group, state)
	}
	server.AddReceivingMiddleware(leaveOutClosedBlanks(state.routes))
}

// leaveOutClosedBlanks returns the middleware that drops from the call of an
// individual tool, by its name in routes, the parameters it leaves out by
// giving them blank although their schema closes them to a set of values
// ([toolutil.ClosedBlanks]). It has to run before the tool's handler because
// the SDK holds the arguments to the schema first; the meta-tools do the same
// in front of their own check.
func leaveOutClosedBlanks(routes map[string]toolutil.ActionRoute) mcp.Middleware {
	var blanks toolutil.OnceMap[string, toolutil.ClosedBlanks]
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			call, isCall := req.(*mcp.CallToolRequest)
			if !isCall {
				return next(ctx, method, req)
			}
			route, projected := routes[call.Params.Name]
			if !projected {
				return next(ctx, method, req)
			}
			rule := blanks.Load(call.Params.Name, func() toolutil.ClosedBlanks { return toolutil.ClosedBlanksOf(route) })
			params, given := *call.Params, *call
			params.Arguments = rule.LeaveOutOf(call.Params.Arguments)
			given.Params = &params
			return next(ctx, method, &given)
		}
	}
}

// IndividualActionCalls answers how the individual surface calls each action
// of catalog: by the individual tool name the action declares,
// gitlab_issue_update for issue.update (issue 1325). No rule derives that name
// from the ID, so a next step written as the ID named no tool the model could
// call. A name declared by more than one action belongs to the first in
// registration order, as registration binds it, and the others are not
// answered.
func IndividualActionCalls(catalog *actioncatalog.Catalog) toolutil.ActionCallResolver {
	calls := make(map[string]string)
	bound := make(map[string]struct{})
	for _, action := range individualRegistrationOrder(catalog) {
		name := strings.TrimSpace(action.IndividualTool.Name)
		if _, taken := bound[name]; name == "" || taken {
			continue
		}
		bound[name] = struct{}{}
		calls[string(action.ID)] = name
	}
	return func(actionID string) (string, bool) {
		name, ok := calls[actionID]
		return name, ok
	}
}

// individualRegistrationOrder lists the catalog's actions in the order
// [RegisterIndividualCatalogTools] visits them: groups by tool name, then each
// group's actions as declared, leaving out the groups no registration projects.
//
// The order decides which action an individual tool name belongs to. A name can
// be declared by more than one action on purpose: gitlab_issue_list_group is
// projected from issue.list_group and group.issues, gitlab_commit_list from
// repository.commit_list and repository.file_history, gitlab_user_current from
// user.current and user.me. Registration binds the name to the first of them in
// this order, so a reader that maps a tool name back to an action has to walk
// the same order and keep the first, or it names an action whose handler never
// ran under that name.
func individualRegistrationOrder(catalog *actioncatalog.Catalog) []actioncatalog.Action {
	projected := IndividualCatalogRegisterOptions{IncludeStandaloneUtilities: true}
	var actions []actioncatalog.Action
	for _, group := range catalog.Groups() {
		if individualCatalogGroupEligible(group, projected) {
			actions = append(actions, group.ActionsInOrder()...)
		}
	}
	return actions
}

// registerIndividualCatalogGroup projects every action in a single
// catalog group onto the server. Groups failing the surface or edition
// gate are silently skipped. The group's [actioncatalog.Group.FormatResult]
// is preferred; otherwise the dispatcher defaults to [markdownForResult].
func registerIndividualCatalogGroup(server *mcp.Server, group actioncatalog.Group, state individualCatalogRegisterState) {
	if !individualCatalogGroupEligible(group, state.opts) {
		return
	}
	formatResult := group.FormatResult
	if formatResult == nil {
		formatResult = markdownForResult
	}
	formatResult = toolutil.WithResolvedNextSteps(formatResult, state.calls)
	for _, action := range group.ActionsInOrder() {
		registerIndividualCatalogAction(server, group, action, formatResult, state)
	}
}

// registerIndividualCatalogAction projects one catalog action into an
// [mcp.Tool], validates eligibility, applies the read-only-only filter,
// and registers a handler that performs safe-mode and destructive
// confirmation before invoking the catalog route.
func registerIndividualCatalogAction(server *mcp.Server, group actioncatalog.Group, action actioncatalog.Action, formatResult toolutil.FormatResultFunc, state individualCatalogRegisterState) {
	toolName := strings.TrimSpace(action.IndividualTool.Name)
	if !individualCatalogToolEligible(toolName, action, state) {
		return
	}
	tool := mustIndividualToolFromCatalogAction(action, group.Icons, state.opts)
	// The annotations are read without a nil check because the tool was built
	// one line above by the one projection that makes it, and that projection
	// fills them for every action. A nil check here would guard a value this
	// function cannot be handed. RemoveNonReadOnlyTools keeps its own, because
	// the tools it reads come back from a server and were registered by anyone.
	if state.opts.ReadOnlyOnly && !tool.Annotations.ReadOnlyHint {
		return
	}
	if state.opts.SchemaCacheKey != "" {
		toolutil.CompileToolSchemas(tool, state.opts.SchemaCacheKey+"|"+toolName)
	}
	state.registered[toolName] = struct{}{}
	state.routes[toolName] = action.Route
	mcp.AddTool[map[string]any, any](server, tool, individualCatalogHandler(toolName, action, formatResult, state.opts))
}

// individualCatalogToolEligible reports whether the projected individual
// tool name should be registered. Applies the allow and exclude filters,
// then returns false if the name was already registered to keep
// duplicate individual tool names de-duplicated.
func individualCatalogToolEligible(toolName string, action actioncatalog.Action, state individualCatalogRegisterState) bool {
	if toolName == "" || !individualCatalogActionEligible(action, state.opts) {
		return false
	}
	if len(state.allowed) > 0 {
		if _, ok := state.allowed[toolName]; !ok {
			return false
		}
	}
	if _, ok := state.excluded[toolName]; ok {
		return false
	}
	_, exists := state.registered[toolName]
	return !exists
}

// individualCatalogActionEligible reports whether the action passes the
// edition filters. Returns true when filters are disabled so the same
// code path is reused for both gated and un-gated deployment shapes.
func individualCatalogActionEligible(action actioncatalog.Action, opts IndividualCatalogRegisterOptions) bool {
	if !opts.ApplyEditionFilters {
		return true
	}
	if action.GitLabDotComOnly && !opts.GitLabDotCom {
		return false
	}
	if action.SelfManagedOnly && opts.GitLabDotCom {
		return false
	}
	if action.EnterpriseBuildOnly && !opts.Enterprise && !opts.GitLabDotCom {
		return false
	}
	if action.Edition != "" && !opts.Enterprise {
		return false
	}
	return true
}

// individualCatalogGroupEligible reports whether the catalog group
// should contribute actions to the individual surface. The base meta
// groups are always eligible; runtime, interactive, and
// server maintenance groups require
// [IndividualCatalogRegisterOptions.IncludeStandaloneUtilities] to be
// opted in. Edition and GitLab.com filters apply when the gating flag
// is set.
func individualCatalogGroupEligible(group actioncatalog.Group, opts IndividualCatalogRegisterOptions) bool {
	switch group.SurfaceKind {
	case actioncatalog.SurfaceKindMetaGroup, actioncatalog.SurfaceKindGitLabAction:
		// Ordinary GitLab actions are part of the current individual surface.
	case actioncatalog.SurfaceKindRuntimeUtility, actioncatalog.SurfaceKindInteractiveUtility:
		if !opts.IncludeStandaloneUtilities {
			return false
		}
	default:
		return false
	}
	if opts.ApplyEditionFilters {
		if group.EnterpriseOnly && !opts.Enterprise {
			return false
		}
		if group.GitLabDotComOnly && !opts.GitLabDotCom {
			return false
		}
	}
	return true
}

// mustIndividualToolFromCatalogAction projects a catalog action into the
// [mcp.Tool] consumed by the individual surface. The description follows
// a fallback order: explicit spec description, curated snapshot
// description, custom DescriptionForTool callback, usage text, and
// finally a generic title. Panics on projection error so registration
// fails fast instead of exposing a malformed tool.
func mustIndividualToolFromCatalogAction(action actioncatalog.Action, icons []mcp.Icon, opts IndividualCatalogRegisterOptions) *mcp.Tool {
	spec := actionSpecFromCatalogAction(action)
	description := strings.TrimSpace(spec.IndividualTool.Description)
	if description == "" {
		description = strings.TrimSpace(catalogIndividualToolDescriptions[action.IndividualTool.Name])
	}
	if description == "" && opts.DescriptionForTool != nil {
		description = strings.TrimSpace(opts.DescriptionForTool(action))
	}
	if description == "" {
		description = strings.TrimSpace(action.Usage)
	}
	if description == "" {
		description = toolutil.TitleFromName(spec.IndividualTool.Name) + "."
	}
	tool, err := toolutil.IndividualToolFromActionSpec(spec, toolutil.IndividualToolProjectionOptions{
		Description: description,
		Icons:       icons,
	})
	if err != nil {
		panic(fmt.Sprintf("project catalog action %s to individual tool: %v", action.ID, err))
	}
	return tool
}

// actionSpecFromCatalogAction converts a canonical catalog action back
// into an [toolutil.ActionSpec] for re-projection. The reverse mapping
// is used when callers want to feed the projection pipeline with a
// catalog action that has already been validated against the canonical
// schema.
//
// The spec keeps the input schema the catalog holds, which is the one the
// action's own spec derived, its overrides included. The catalog action
// carries no overrides, and [toolutil.NewActionSpec] derives the schema it is
// given again: with none to stop them, the central enums, formats and ranges
// would return wherever an override had removed one. An invitation's email,
// which takes several addresses separated by commas and whose spec unsets
// the central email format, was served with that format on the individual
// surface alone while meta and dynamic served the catalog's schema.
func actionSpecFromCatalogAction(action actioncatalog.Action) toolutil.ActionSpec {
	spec := toolutil.NewActionSpec(action.Name, action.Route, toolutil.ActionSpecOptions{
		Aliases:                action.Aliases,
		Tags:                   action.Tags,
		Usage:                  action.Usage,
		RelatedActions:         action.RelatedActions,
		Compatibility:          action.Compatibility,
		ReadOnly:               action.ReadOnly,
		Destructive:            action.Destructive,
		Idempotent:             action.Idempotent,
		OpenWorld:              action.OpenWorld,
		Edition:                action.Edition,
		GitLabDotComOnly:       action.GitLabDotComOnly,
		SelfManagedOnly:        action.SelfManagedOnly,
		EnterpriseBuildOnly:    action.EnterpriseBuildOnly,
		RegistrationFeatures:   action.RegistrationFeatures,
		OwnerPackage:           action.OwnerPackage,
		IndividualTool:         action.IndividualTool,
		ContentKind:            action.ContentKind,
		NotFoundPolicy:         action.NotFoundPolicy,
		EmbeddedResourcePolicy: action.EmbeddedResourcePolicy,
		EmbeddedResource:       action.EmbeddedResource,
		RichResultPolicy:       action.RichResultPolicy,
		SchemaValidationNotes:  action.SchemaValidationNotes,
		RuntimeValidationNotes: action.RuntimeValidationNotes,
	})
	spec.Route.InputSchema = action.Route.InputSchema
	return spec
}

// individualCatalogHandler returns the handler bound to one individual
// tool. The handler enforces safe-mode previews for mutating actions,
// destructive-action confirmation via [toolutil.ConfirmDestructiveAction],
// before which it refuses a destructive call that completes none of its
// action's alternatives ([unmetAlternativesRefusal]), refuses before both a
// value outside an enum no served schema carries
// ([toolutil.UnservableEnumRefusal]), and finishes the
// result through [toolutil.FinishToolResult], the tail the meta and
// standalone dispatchers apply too. The catalog route's handler is invoked
// with the request context enhanced by [toolutil.ContextWithRequest] so
// logging and request metadata propagate.
func individualCatalogHandler(toolName string, action actioncatalog.Action, formatResult toolutil.FormatResultFunc, opts IndividualCatalogRegisterOptions) mcp.ToolHandlerFor[map[string]any, any] {
	return func(ctx context.Context, req *mcp.CallToolRequest, input map[string]any) (*mcp.CallToolResult, any, error) {
		// Before safe mode and the confirmation, as every dispatcher does: a
		// write a fine-grained session may not run is refused rather than
		// previewed or offered for confirmation.
		if withheld := toolutil.FineGrainedRefusal(ctx, req, toolName, string(action.ID), ""); withheld != nil {
			return withheld, nil, nil
		}
		// Before safe mode and the confirmation too, neither of which runs
		// the route's handler and its enum guard: a value outside an enum no
		// served schema carries is refused rather than previewed or offered
		// for confirmation. See [toolutil.UnservableEnumRefusal].
		if refused := toolutil.UnservableEnumRefusal(toolName, action.Route, input); refused != nil {
			toolutil.LogToolRefusal(ctx, req, toolName, toolutil.RefusalInvalidParams)
			return refused, nil, nil
		}
		if opts.SafeMode && !individualCatalogActionReadOnly(action) {
			// safeModeHandler records the safe_mode refusal itself, as it must
			// for the tools the server wraps after registration.
			result, err := safeModeHandler(toolName, action.Route)(ctx, req)
			return result, nil, err
		}
		if action.Route.Destructive {
			if refused := unmetAlternativesRefusal(toolName, action.Route.InputSchema, input); refused != nil {
				toolutil.LogToolRefusal(ctx, req, toolName, toolutil.RefusalInvalidParams)
				return refused, nil, nil
			}
			prompt := i18n.New(i18n.ConfirmDestructiveIndividual, i18n.S("tool", toolName))
			guard, guardErr := toolutil.ConfirmDestructiveAction(ctx, req, action.Route, input, prompt)
			if guardErr != nil {
				return nil, nil, guardErr
			}
			if guard != nil {
				toolutil.LogToolRefusal(ctx, req, toolName, toolutil.RefusalNeedsConfirmation)
				return guard, nil, nil
			}
		}
		actionCtx := toolutil.ContextWithRequest(ctx, req)
		start := time.Now()
		result, err := action.Route.Handler(actionCtx, input)
		// The containment the other two dispatchers apply, for the same reason:
		// a handler that wraps a client-go error with %w itself never reaches
		// the wrapping helpers, and its rendering carries the upstream response
		// body. See [toolutil.SanitizeError].
		err = toolutil.SanitizeError(err)
		if inputResult, needsInput := toolutil.InputRequiredResultFromError(err); needsInput {
			return inputResult, nil, nil
		}
		if err != nil {
			toolutil.LogToolCallAll(ctx, req, toolName, start, nil, err)
			return nil, nil, toolutil.FineGrainedErrorNote(ctx, string(action.ID), err)
		}
		callResult, structured := toolutil.FinishToolResult(toolutil.FineGrainedNotes(ctx, string(action.ID), input, formatResult(result), result), result, action.Route, input)
		toolutil.LogToolCallAll(ctx, req, toolName, start, callResult, nil)
		if callResult.IsError {
			return callResult, nil, nil
		}
		return callResult, structured, nil
	}
}

// unmetAlternativesRefusal answers a call that completes none of the
// alternative groups of its action's catalog schema, and nil for any other.
//
// The served schema of an individual tool carries no root anyOf or oneOf,
// which the Anthropic Messages API refuses, so the SDK no longer refuses such
// a call before the handler runs, and the handler refuses it. A destructive
// action asks for confirmation before that, so this answers first, in the
// words the dynamic execute refuses the call with, rather than asking a user
// to approve a call that cannot run. It reads the groups as
// [actioncatalog.UnmetAlternatives] does, by presence, and so leaves a call
// completing two groups of a oneOf to the handler, as the dynamic execute
// does.
func unmetAlternativesRefusal(toolName string, schema, input map[string]any) *mcp.CallToolResult {
	groups := actioncatalog.UnmetAlternatives(schema, input)
	if len(groups) == 0 {
		return nil
	}
	phrase := actioncatalog.AlternativesPhrase(groups, actioncatalog.RequiredParamAlternativesExclusive(schema), func(name string) string { return name })
	return toolutil.ErrorResult(fmt.Sprintf("%s: invalid params. Missing %s.", toolName, phrase))
}

// individualCatalogActionReadOnly reports whether the action is read-only for
// individual tool registration.
//
// It reads the same annotation overrides the projection does, through the same
// [toolutil.IndividualToolAnnotationOverrides.NarrowingOnly] rule, so the bit
// safe mode branches on and the readOnlyHint the client is served can never
// disagree. They did: an override could declare a mutating action read-only
// here and nowhere else, and --read-only then kept on this surface an action it
// removed on the other two.
func individualCatalogActionReadOnly(action actioncatalog.Action) bool {
	readOnly := action.ReadOnly
	overrides := action.IndividualTool.AnnotationOverrides.NarrowingOnly(action.ReadOnly, action.Destructive, action.Idempotent)
	if overrides.ReadOnly != nil {
		readOnly = *overrides.ReadOnly
	}
	return readOnly
}

// stringSet returns a set keyed by the trimmed, non-empty values in
// input. Returns nil for an empty or nil input so callers can do a
// single nil check to decide whether a filter is active.
func stringSet(values []string) map[string]struct{} {
	if len(values) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			set[value] = struct{}{}
		}
	}
	return set
}
