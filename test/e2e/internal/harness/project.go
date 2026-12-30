// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// project.go turns one canonical action ID into the call each surface spells
// for it.
//
// A test names an action once, as the catalog names it, and the harness works
// out what to send: gitlab_execute_action with the ID on the dynamic surface,
// the domain tool with the operation in its action argument on meta, and the
// declared tool name on individual. That last one is why this file reads the
// catalog rather than a formula: an individual tool name is declared per
// ActionSpec, a large legacy set is verb-first, and no string transformation
// recovers one from an ID.
//
// The standalone utilities, project discovery and the guided interactive
// flows, are the exception on meta: that surface registers each of them as a
// tool of its own, under the declared individual name and with flat arguments,
// so a standalone action is spelled there exactly as on individual. The
// catalog read is the one the dynamic surface serves, because it is the only
// assembly that carries them at all.
//
// It also answers which actions a surface cannot reach at all, which matters
// more than it sounds. Several actions declare one individual tool name, and
// registration binds that name to the first of them; the others are then
// unservable on that surface, and a test that called the name anyway would
// exercise a different action and pass. The same goes for an action declaring
// no individual tool at all.

package harness

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabtools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	dynamictools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamic"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamiccatalog"
)

// ActionID is a canonical catalog action identifier, such as issue.list.
//
// It is a named type rather than a string so that the push-time static gate
// can find every ID a test names, follow it through helper parameters, and
// check it against the catalog. A bare string literal would be invisible to
// that gate, which is the whole reason a test never writes a tool name.
type ActionID string

// String returns the identifier as the catalog spells it.
func (id ActionID) String() string { return string(id) }

// Surface is one of the three tool surfaces the binary can serve.
type Surface string

// The three surfaces, spelled as the binary's own GITLAB_MCP_TOOL_SURFACE
// values so that a session's configuration is the variable it sets.
const (
	// SurfaceDynamic is the default two-tool find and execute surface.
	SurfaceDynamic Surface = config.ToolSurfaceDynamic
	// SurfaceMeta is the domain dispatcher surface.
	SurfaceMeta Surface = config.ToolSurfaceMeta
	// SurfaceIndividual is one registered tool per action.
	SurfaceIndividual Surface = config.ToolSurfaceIndividual
)

// String returns the surface as the environment variable spells it.
func (s Surface) String() string { return string(s) }

// AllSurfaces lists the three surfaces in the order a subtest runs them:
// dynamic first, because it is what a client gets by default and so the one a
// failure matters most on.
func AllSurfaces() []Surface {
	return []Surface{SurfaceDynamic, SurfaceMeta, SurfaceIndividual}
}

// projectedAction is everything the harness needs to call one catalog action
// on any surface, plus what it needs to refuse the call before sending it.
type projectedAction struct {
	// id is the canonical catalog identifier.
	id ActionID
	// domain is the catalog domain, the half of the ID before the dot.
	domain string
	// standalone says the action is a standalone utility, which the meta and
	// individual surfaces register as a tool of its own rather than as a route
	// of a domain tool. It changes how meta spells the call, and it is what
	// the served set reads to account for tools no catalog of those two
	// surfaces carries.
	standalone bool
	// metaTool is the tool the meta surface registers the action under: the
	// domain tool, or for a standalone action its own declared name.
	metaTool string
	// metaAction is the operation name that tool's action argument takes,
	// empty for a standalone action, whose tool takes no action argument.
	metaAction string
	// individualTool is the declared individual tool name, empty when this
	// action cannot be reached on that surface.
	individualTool string
	// individualOwner names the action the declared name is bound to when it
	// is bound to another one, so a refusal can say who took it.
	individualOwner string
	// destructive says the action asks for a confirmation before it runs.
	destructive bool
	// readOnly is the action's own classification, before the individual
	// surface's narrowing overrides.
	readOnly bool
	// minimumTier is the licensing tier the action needs, read from the
	// catalog's Edition annotation.
	minimumTier edition.Tier
	// registrationFeature says a self-managed Enterprise Edition is served the
	// action below that tier too, since an administrator can open it there by
	// turning registration features on.
	registrationFeature bool
}

// projection is one instance's reading of the catalog: every action it serves,
// projected onto the three surfaces.
type projection struct {
	tier    edition.Tier
	actions map[ActionID]projectedAction
}

// projectionKey names one built projection. The tier decides which actions
// exist and how their schemas are pruned; the instance class decides whether
// the GitLab.com-only actions are among them.
type projectionKey struct {
	tier   edition.Tier
	dotcom bool
}

// projections holds one projection per key. Building it walks the whole
// catalog, which is the expensive part of a session start, and every session
// of one run asks for the same one.
var projections sync.Map // projectionKey -> *projectionEntry

// projectionEntry is one cached projection, built by the first caller while
// every concurrent caller for the same key waits.
type projectionEntry struct {
	once sync.Once
	made *projection
	err  error
}

// newProjection returns the projection for a tier and instance class, building
// it on first use from the same catalog assembly the binary serves the dynamic
// surface from.
func newProjection(tier edition.Tier, dotcom bool) (*projection, error) {
	loaded, _ := projections.LoadOrStore(projectionKey{tier: tier, dotcom: dotcom}, &projectionEntry{})
	entry, _ := loaded.(*projectionEntry)
	entry.once.Do(func() {
		entry.made, entry.err = buildProjection(tier, dotcom)
	})
	return entry.made, entry.err
}

// buildServedCatalog is the assembly the projection reads. It is a variable so
// a test can make it fail, which no tier the binary accepts does.
var buildServedCatalog = dynamiccatalog.Build

// buildProjection reads the catalog once and records what each surface calls
// every action.
//
// The catalog is the one [dynamiccatalog.Build] assembles, which cmd/server
// and the coverage command both read, for the one thing it carries that the
// shared base catalog does not: the standalone utilities. Read from the base
// catalog, as this did until issue 903, the harness could not name
// discover_project.resolve or a guided flow on any surface, and the only way
// left to call one was a raw tool call the coverage record credits to nothing.
// A configuration with nothing but the tier applies no filter, so every other
// action the base catalog holds is here too, the gitlab_server diagnostics
// group included, since the assembly asks for it exactly as the binary does.
//
// It is built for an Enterprise Edition build whatever the instance runs, so
// that an action only that build has can still be spelled on a Community
// Edition one, where [Withheld] asserts the answer. What a session serves is
// [expectedSurface]'s to say, and that is built for the instance's own build.
func buildProjection(tier edition.Tier, dotcom bool) (*projection, error) {
	catalog, _, err := buildServedCatalog(gitlabtools.UnboundClient(dotcom), &config.ServerConfig{Tier: tier, Build: edition.BuildEnterprise})
	if err != nil {
		return nil, fmt.Errorf("build the served catalog at tier %s: %w", tier, err)
	}

	// The identifier is the one reader that knows which action a declared
	// individual tool name is registered for. Asking it, rather than trusting
	// the name on each action, is what makes a shadowed sibling unservable
	// here instead of silently calling somebody else's handler.
	identify := gitlabtools.NewCallIdentifier(catalog, config.ToolSurfaceIndividual)

	made := &projection{tier: tier, actions: make(map[ActionID]projectedAction, catalog.CountActions())}
	for _, group := range catalog.Groups() {
		standalone := standaloneGroup(group)
		for _, action := range group.ActionsInOrder() {
			name := strings.TrimSpace(action.IndividualTool.Name)
			projected := projectedAction{
				id:          ActionID(action.ID),
				domain:      action.Domain,
				standalone:  standalone,
				metaTool:    action.ToolName,
				metaAction:  action.Name,
				destructive: action.Destructive,
				readOnly:    action.ReadOnly,
				minimumTier: edition.TierFromEdition(action.Edition),

				registrationFeature: action.RegistrationFeatures,
			}
			if standalone {
				// The meta surface registers it under its own declared name,
				// not as a route of the group tool the dynamic catalog files
				// it under, which is registered nowhere.
				projected.metaTool = name
				projected.metaAction = ""
			}
			if name != "" {
				if identity, known := identify.Identify(name, nil); known && identity.ActionID == string(action.ID) {
					projected.individualTool = name
				} else if known {
					projected.individualOwner = identity.ActionID
				}
			}
			made.actions[projected.id] = projected
		}
	}
	return made, nil
}

// standaloneGroup reports whether a catalog group holds standalone utilities:
// project discovery, a runtime utility, and the guided flows, an interactive
// one. Every domain group, the gitlab_server diagnostics included, is a meta
// group, and the dynamic controller never reaches a catalog.
func standaloneGroup(group actioncatalog.Group) bool {
	return group.SurfaceKind == actioncatalog.SurfaceKindRuntimeUtility ||
		group.SurfaceKind == actioncatalog.SurfaceKindInteractiveUtility
}

// lookup returns the projection of one action, and whether the catalog this
// run serves has it at all.
func (p *projection) lookup(id ActionID) (projectedAction, bool) {
	action, found := p.actions[id]
	return action, found
}

// ActionTier returns the licensing tier a catalog action needs, and whether
// the catalog has the action at all.
//
// It reads the whole catalog rather than the one this instance serves, so a
// test on a Free runtime can ask about an action only a licensed one has and
// assert that it is not served. A GitLab.com-only action is still absent on a
// self-managed instance, since no tier adds it there. The standalone utilities
// are in the catalog it reads, at Free, so every action the dynamic surface
// lists has an answer here.
//
// The tier is the one a license gives the action at, and
// [Env.ServedByRegistrationFeatures] says whether the instance has it without.
func (e *Env) ActionTier(id ActionID) (edition.Tier, bool) {
	e.T.Helper()

	action, known := e.wholeCatalogAction(id)
	return action.minimumTier, known
}

// ServedByRegistrationFeatures reports whether this instance is served the
// action whatever its tier, because it is a self-managed Enterprise Edition,
// whose administrator can open the action by turning registration features on.
func (e *Env) ServedByRegistrationFeatures(id ActionID) bool {
	e.T.Helper()

	action, _ := e.wholeCatalogAction(id)
	return action.registrationFeature && e.Runtime().Build == edition.BuildEnterprise
}

// wholeCatalogAction reads one action's projection at the highest tier, and
// whether the catalog has the action at all.
func (e *Env) wholeCatalogAction(id ActionID) (projectedAction, bool) {
	e.T.Helper()

	projected, err := newProjection(edition.Ultimate, e.inst.client.IsGitLabDotCom())
	if err != nil {
		e.T.Fatalf("building the catalog projection: %v", err)
		return projectedAction{}, false
	}
	return projected.lookup(id)
}

// toolCall is one tools/call: the tool to name and the arguments to send.
type toolCall struct {
	// tool is the registered tool name.
	tool string
	// arguments is the argument object, as the surface's own tool takes it.
	arguments map[string]any
	// argumentNames are the top-level argument names, for the record. The
	// values are deliberately left out of it: a value is a fixture, a name is
	// part of the call.
	argumentNames []string
}

// confirmArgument is the field every surface reads an explicit approval of a
// destructive action from. On dynamic it is top level, beside the action and
// its params; on the other two it travels with the action's own parameters.
const confirmArgument = "confirm"

// callOn spells the call this action takes on one surface.
//
// A destructive action always carries the confirmation, because the harness is
// not a person and the server fails closed without one: the alternative is
// GITLAB_MCP_YOLO_MODE in the child, which the launcher refuses to pass for
// the reason stated there. A test that wants to see the refusal asks for it
// explicitly instead, through Refused.
func (a projectedAction) callOn(surface Surface, params map[string]any, confirm bool) (toolCall, error) {
	arguments := make(map[string]any, len(params)+1)
	maps.Copy(arguments, params)
	if confirm && a.destructive {
		arguments[confirmArgument] = true
	}

	switch surface {
	case SurfaceDynamic:
		call := map[string]any{"action": string(a.id), "params": paramsObject(params)}
		if confirm && a.destructive {
			// Top level here, and only here: the execute tool's own schema
			// says so, and a confirm inside params is read as a parameter of
			// the action rather than as an approval.
			call[confirmArgument] = true
		}
		return toolCall{tool: dynamictools.ExecuteActionToolName, arguments: call, argumentNames: argumentNames(call)}, nil
	case SurfaceMeta:
		if a.standalone {
			// A tool of its own here, with the parameters at the top level: the
			// call the individual surface takes, and the one this tool's locked
			// schema admits. It declares no destructive action, and were one
			// to, the confirmation would travel with the parameters, as it
			// does on individual.
			return toolCall{tool: a.metaTool, arguments: arguments, argumentNames: argumentNames(arguments)}, nil
		}
		if a.metaTool == "" || a.metaAction == "" {
			return toolCall{}, fmt.Errorf("action %s declares no meta tool and action pair", a.id)
		}
		call := map[string]any{"action": a.metaAction}
		if len(arguments) > 0 {
			call["params"] = arguments
		}
		return toolCall{tool: a.metaTool, arguments: call, argumentNames: argumentNames(call)}, nil
	case SurfaceIndividual:
		if a.individualTool == "" {
			return toolCall{}, a.unservableOnIndividual()
		}
		return toolCall{tool: a.individualTool, arguments: arguments, argumentNames: argumentNames(arguments)}, nil
	default:
		return toolCall{}, fmt.Errorf("unknown surface %q", surface)
	}
}

// nextStepCallOn spells how a next step the server serves names this action on
// one surface, the words after "Use" once the server has resolved it (issue
// 1325): the call HintAction writes on dynamic, whose execute tool takes the
// canonical ID, the domain tool with the action's name within it on meta, and
// the declared tool on individual. A standalone action has no name within a
// domain tool, and the server leaves a step naming one as written on meta, so
// it is refused here rather than spelled.
func (a projectedAction) nextStepCallOn(surface Surface) (string, error) {
	switch surface {
	case SurfaceDynamic:
		return "action '" + string(a.id) + "'", nil
	case SurfaceMeta:
		if a.standalone || a.metaTool == "" || a.metaAction == "" {
			return "", fmt.Errorf("action %s has no name within a meta domain tool for a next step to resolve to", a.id)
		}
		return a.metaTool + " with action '" + a.metaAction + "'", nil
	case SurfaceIndividual:
		if a.individualTool == "" {
			return "", a.unservableOnIndividual()
		}
		return a.individualTool, nil
	default:
		return "", fmt.Errorf("unknown surface %q", surface)
	}
}

// nextStepMentionOn spells how a next step reads where it names this action
// by its bare canonical ID inside a sentence, as a not-found card's hint does
// ("verify the id with group.application_list"), once the server has resolved
// it: the ID as written on dynamic, where the server leaves the steps alone,
// and on meta and individual the call nextStepCallOn spells, which the server
// writes in the ID's place.
func (a projectedAction) nextStepMentionOn(surface Surface) (string, error) {
	if surface == SurfaceDynamic {
		return string(a.id), nil
	}
	return a.nextStepCallOn(surface)
}

// unservableOnIndividual says why this action cannot be called on the
// individual surface, naming the sibling that took its tool name when one did.
func (a projectedAction) unservableOnIndividual() error {
	if a.individualOwner != "" {
		return fmt.Errorf("action %s is not servable on the individual surface: the tool name it declares is "+
			"registered for %s, which is the first action to declare it", a.id, a.individualOwner)
	}
	return fmt.Errorf("action %s is not servable on the individual surface: it declares no individual tool", a.id)
}

// paramsObject returns the params object the dynamic execute tool takes, which
// is required and must be an object even when the action needs nothing.
func paramsObject(params map[string]any) map[string]any {
	if params == nil {
		return map[string]any{}
	}
	return params
}

// argumentNames returns the sorted top-level argument names of a call.
func argumentNames(arguments map[string]any) []string {
	return slices.Sorted(maps.Keys(arguments))
}
