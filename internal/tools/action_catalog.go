// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionCatalogOptions controls which action groups are included in the
// canonical catalog.
//
// Tier is the effective instance licensing tier; an action is included only
// when its per-action minimum tier (derived from [toolutil.ActionSpec.Edition]
// via [edition.TierFromEdition]) is at most Tier. Enterprise is a deprecated
// back-compat selector retained for callers and tests that predate the 3-tier
// model: when Tier is the zero value ([edition.Free]) and Enterprise is true,
// the effective tier is [edition.Ultimate] (all tools), preserving the historical
// "enterprise = show everything" behavior. Build is the build the instance was
// read to run; at the Free tier of a self-managed instance it decides whether
// what only an Enterprise Edition build has is included, and everywhere else
// the build is Enterprise Edition ([edition.Build.Serving]). Its zero value is
// a build nobody read, for which none of it is. IncludeMCP adds the
// gitlab_server maintenance group; SpecGroups injects additional
// [ActionSpecGroup] overrides that merge on top of the collected domain specs.
type ActionCatalogOptions struct {
	Tier       edition.Tier
	Build      edition.Build
	Enterprise bool
	IncludeMCP bool
	SpecGroups []ActionSpecGroup
}

// effectiveTier resolves the licensing tier used to gate catalog actions.
// An explicit Tier wins; otherwise the deprecated Enterprise flag maps true to
// [edition.Ultimate] and false to [edition.Free].
func (opts ActionCatalogOptions) effectiveTier() edition.Tier {
	if opts.Tier != edition.Free {
		return opts.Tier
	}
	if opts.Enterprise {
		return edition.Ultimate
	}
	return edition.Free
}

// BuildActionCatalog builds the canonical action catalog for catalog-backed
// GitLab action surfaces without constructing an MCP server.
//
// It collects domain-local [ActionSpecGroup]s via [CollectActionSpecs],
// merges any opts.SpecGroups overrides into them, materializes each group
// through [actioncatalog.GroupFromSpecs], adds the MCP maintenance group
// when opts.IncludeMCP is set, and finally calls
// [actioncatalog.Catalog.Validate] to surface ownership, schema, and
// surface classification errors before any runtime surface registers
// from the result.
//
// The returned catalog is the source of truth for [RegisterMetaCatalog],
// [RegisterIndividualCatalogTools], and the dynamic find/execute registry.
// Returns a wrapped error for any group construction, addition, or
// validation failure so callers can present a clear "build catalog
// group" / "add catalog group" / "validate action catalog" message.
//
// The catalog is built once per tier, build and instance class for the process
// and shared (see [SharedBaseCatalog]); what this returns is that shared catalog
// bound to client, so its handlers run under client's credential and its
// metadata is the same the next caller gets. Only a call carrying
// opts.SpecGroups, which is a test override with no cheap identity, builds a
// private catalog bound as it is built.
func BuildActionCatalog(client *gitlabclient.Client, opts ActionCatalogOptions) (*actioncatalog.Catalog, error) {
	if len(opts.SpecGroups) > 0 {
		return buildActionCatalog(client, opts)
	}
	shared, err := sharedBaseCatalog(client.IsGitLabDotCom(), opts)
	if err != nil {
		return nil, err
	}
	return shared.BindTo(client), nil
}

// buildActionCatalog builds a catalog from scratch with its handlers bound to
// client. It is the whole cost of a catalog, around 1.5 seconds and tens of
// megabytes, which is why [BuildActionCatalog] pays it once per configuration.
func buildActionCatalog(client *gitlabclient.Client, opts ActionCatalogOptions) (*actioncatalog.Catalog, error) {
	tier := opts.effectiveTier()
	specGroups := mergeActionSpecGroupOverrides(CollectActionSpecs(client), opts.SpecGroups)
	specGroups = forInstanceClass(specGroups, client.IsGitLabDotCom())
	specGroups = filterActionSpecGroupsByTier(specGroups, tier, opts.Build.Serving(tier, client.IsGitLabDotCom()))
	catalog := actioncatalog.NewCatalog()
	for _, specGroup := range specGroups {
		group, groupErr := groupFromActionSpecGroup(specGroup)
		if groupErr != nil {
			return nil, fmt.Errorf("build catalog group %q: %w", specGroup.ToolName, groupErr)
		}
		if addErr := catalog.AddGroup(group); addErr != nil {
			return nil, fmt.Errorf("add catalog group %q: %w", group.ToolName, addErr)
		}
	}
	if opts.IncludeMCP {
		if addErr := catalog.AddGroup(BuildMCPActionGroup(client)); addErr != nil {
			return nil, fmt.Errorf("add MCP action group: %w", addErr)
		}
	}
	if validateErr := catalog.Validate(); validateErr != nil {
		return nil, fmt.Errorf("validate action catalog: %w", validateErr)
	}
	return catalog, nil
}

// filterActionSpecGroupsByTier drops every action whose minimum required tier
// (from [toolutil.ActionSpec.Edition] via [edition.TierFromEdition]) exceeds the
// instance tier, and drops any group left with no actions. This is the single
// central tier gate: an instance at a given tier sees exactly the actions
// available at that tier or below (Free ⊂ Premium ⊂ Ultimate), and at Free only
// an Enterprise Edition build sees the ones that build alone has
// ([toolutil.ActionSpec.EnterpriseBuildOnly]). Input groups are cloned so the
// shared spec slices returned by [CollectActionSpecs] are not mutated.
func filterActionSpecGroupsByTier(groups []ActionSpecGroup, tier edition.Tier, build edition.Build) []ActionSpecGroup {
	out := make([]ActionSpecGroup, 0, len(groups))
	for _, group := range groups {
		// Pass through groups that were already empty so catalog validation can
		// still report them (e.g. malformed explicit-group overrides); only the
		// tier filter is allowed to remove a group here.
		if len(group.Actions) == 0 {
			out = append(out, group)
			continue
		}
		kept := make([]toolutil.ActionSpec, 0, len(group.Actions))
		for _, spec := range group.Actions {
			if tierServes(tier, build, spec) {
				pruned := pruneSpecFieldsByTier(spec, tier, build)
				// Apply the default scope-parameter guidance after tier pruning
				// so the guidance set never references a field that the tier
				// filter has stripped from the input schema.
				pruned = toolutil.FillScopeParameterGuidanceSingle(pruned)
				kept = append(kept, pruned)
			}
		}
		if len(kept) == 0 {
			continue
		}
		group = actioncatalog.CloneCatalogGroupSpec(group)
		group.Actions = kept
		out = append(out, group)
	}
	return out
}

// forInstanceClass drops every action the instance class does not serve, and
// drops a group left with no actions. For a self-managed instance (dotcom
// false) that is every action offered on GitLab.com only
// ([toolutil.ActionSpec.GitLabDotComOnly]), because GitLab serves it there
// alone or because this server has verified it there alone, as with the Orbit
// reads; for GitLab.com it is every action GitLab serves only on a
// self-managed or Dedicated instance ([toolutil.ActionSpec.SelfManagedOnly]),
// which GitLab.com refuses to every caller. The gitlab_orbit group is
// contributed already narrowed to the class (see buildOrbitActionSpecs), so
// this changes nothing there. Input groups are cloned, as the tier filter
// clones them.
func forInstanceClass(groups []ActionSpecGroup, dotcom bool) []ActionSpecGroup {
	out := make([]ActionSpecGroup, 0, len(groups))
	for _, group := range groups {
		kept := make([]toolutil.ActionSpec, 0, len(group.Actions))
		for _, spec := range group.Actions {
			if servedOnInstanceClass(spec, dotcom) {
				kept = append(kept, spec)
			}
		}
		if len(kept) == len(group.Actions) {
			out = append(out, group)
			continue
		}
		if len(kept) == 0 {
			continue
		}
		group = actioncatalog.CloneCatalogGroupSpec(group)
		group.Actions = kept
		out = append(out, group)
	}
	return out
}

// servedOnInstanceClass reports whether GitLab serves the action spec
// declares on GitLab.com (dotcom true) or on a self-managed or Dedicated
// instance (dotcom false). It is the one rule [forInstanceClass] and the
// gitlab_orbit builder share, so the two cannot disagree about an action.
func servedOnInstanceClass(spec toolutil.ActionSpec, dotcom bool) bool {
	if dotcom {
		return !spec.SelfManagedOnly
	}
	return !spec.GitLabDotComOnly
}

// tierServes reports whether an instance at tier, running build, serves the
// action spec declares: its minimum tier, from [toolutil.ActionSpec.Edition]
// via [edition.TierFromEdition], is at most tier, an action only an Enterprise
// Edition build has is served by that build alone, and one of the registration
// features is served by a self-managed one whatever the tier. It is the one
// rule the tier filter and the record of what it removed share, so the two
// cannot disagree about an action.
func tierServes(tier edition.Tier, build edition.Build, spec toolutil.ActionSpec) bool {
	switch {
	case spec.EnterpriseBuildOnly:
		return toolutil.ServesNeed(toolutil.NeedsEnterpriseBuild, tier, build)
	case spec.RegistrationFeatures && toolutil.ServesNeed(toolutil.NeedsRegistrationFeatures, edition.Free, build):
		return true
	default:
		return toolutil.ServesNeed(spec.Edition, tier, build)
	}
}

// tierRemovedSpecGroups returns, group by group, the actions
// [filterActionSpecGroupsByTier] drops at tier and build, unpruned, and leaves
// out a group that loses none. It is the other half of that filter: what a
// session at tier is not served, which issue 956 records so a call for one of
// them is answered with what it needs (see [TierWithheld]). Input groups are
// cloned for the filter's reason.
func tierRemovedSpecGroups(groups []ActionSpecGroup, tier edition.Tier, build edition.Build) []ActionSpecGroup {
	var out []ActionSpecGroup
	for _, group := range groups {
		var removed []toolutil.ActionSpec
		for _, spec := range group.Actions {
			if !tierServes(tier, build, spec) {
				removed = append(removed, spec)
			}
		}
		if len(removed) == 0 {
			continue
		}
		group = actioncatalog.CloneCatalogGroupSpec(group)
		group.Actions = removed
		out = append(out, group)
	}
	return out
}

// pruneSpecFieldsByTier returns spec with input- and output-schema properties
// that require a higher tier than the instance tier, or an Enterprise Edition
// build the instance is not known to run, removed. What a field needs comes
// from the input/output type's `tier:"premium|ultimate"` and `build:"ee"`
// struct tags via [toolutil.TierPrunedFields], and for a member of a free-form
// object from what its route declares ([toolutil.ActionRoute.MemberNeeds]). The
// cached shared schemas are never mutated: a clone is produced only when at
// least one field must be dropped, so a Free instance never advertises
// Premium/Ultimate-only parameters or result fields, nor a Community Edition
// one the parameters or the result fields its build does not have.
func pruneSpecFieldsByTier(spec toolutil.ActionSpec, tier edition.Tier, build edition.Build) toolutil.ActionSpec {
	spec.Route = pruneRouteFieldsByTier(spec.Route, tier, build)
	spec.ParameterGuidance = guidanceWithoutValues(spec.ParameterGuidance, spec.Route.TierPruned)
	// Tier pruning may have removed properties that carried an input-schema
	// override (e.g. an ultimate-only parameter on a Free instance). Drop those
	// now-dangling overrides so catalog assembly does not reject them; the
	// override's enum/patch was already baked into the property before pruning.
	// One that stays is applied again when the catalog is assembled, so the
	// members it describes and the instance does not have leave it too.
	spec.InputSchemaOverrides = toolutil.FilterOverridesForSchema(spec.Route.InputSchema, spec.InputSchemaOverrides)
	for i, override := range spec.InputSchemaOverrides {
		spec.InputSchemaOverrides[i].Values = pruneOverrideValues(override, spec.Route.TierPruned)
	}
	return spec
}

// pruneRouteFieldsByTier is the part of [pruneSpecFieldsByTier] that is about
// the schemas of the route. The standalone tools, which no catalog of a tier
// holds, are pruned by it alone ([StandaloneSurfaceToolSpecsFor]).
func pruneRouteFieldsByTier(route toolutil.ActionRoute, tier edition.Tier, build edition.Build) toolutil.ActionRoute {
	// Input pruning stays strict (lenientExtra=false): a lower-tier client must
	// not send Premium/Ultimate parameters. Output pruning is lenient
	// (lenientExtra=true): the model-facing output schema omits the higher-tier
	// fields, but the GitLab instance may still return them (some CE/Free
	// responses include Premium/Ultimate keys with default values), and the MCP
	// server must not reject its own tool output over those extra properties.
	// Where the build says GitLab never sends one, the answer does not state its
	// zero either ([toolutil.ActionRoute.UnsentOutput]).
	//
	// Both are pruned at every depth, the entries of their lists included.
	//
	// What was pruned from the input travels on the route, read once here, so
	// a dispatcher refuses a call sending one of those params with the tier
	// it needs instead of decoding it into the input type, where the field
	// still exists, and sending it (issue 1239).
	route.TierPruned = toolutil.TierPrunedInput(route, tier, build)
	route.InputSchema = pruneSchemaFieldsByTier(route.InputSchema, route.TierPruned, false)
	above := toolutil.TierPrunedFields(route.OutputType, tier, build)
	route.OutputSchema = pruneSchemaFieldsByTier(route.OutputSchema, above, true)
	route.UnsentOutput = toolutil.UnsentOutputFields(route.OutputType, build)
	return route
}

// pruneOverrideValues returns what override writes over its property without
// the members and the values of it pruned names, and the very map when it names
// none.
func pruneOverrideValues(override toolutil.InputSchemaOverride, pruned map[string]string) map[string]any {
	drop := make(map[string]bool, len(pruned))
	for path := range pruned {
		drop[path] = true
	}
	written := override.Values
	if override.Items {
		written = map[string]any{"items": override.Values}
	}
	values, _ := pruneBelowProperty(written, override.PropertyPath, drop, false).(map[string]any)
	if override.Items {
		values, _ = values["items"].(map[string]any)
	}
	return values
}

// schemaLevel names what a schema is pruned by: the tier, whether the instance
// is GitLab.com, and at Free whether it is another Enterprise Edition build. A
// Community Edition build and one nobody read lose the same fields, so they
// share one name and the schemas compiled under it
// ([IndividualSchemaCacheKey]). Two catalogs whose schemas differ never share
// one.
func schemaLevel(tier edition.Tier, build edition.Build) string {
	if build == edition.BuildGitLabDotCom || tier == edition.Free && build == edition.BuildEnterprise {
		return tier.String() + "+" + build.String()
	}
	return tier.String()
}

// pruneSchemaFieldsByTier removes from schema the properties above names, which
// the instance's tier or build does not serve, each by its path as
// [toolutil.TierPrunedFields] spells it. The schema is returned unchanged when
// nothing must be dropped, avoiding an allocation and preserving the cached
// shared map; otherwise the pruned form is derived from it, once per process
// for a shared schema (see [toolutil.DeriveSchema]), with the dropped paths and
// the leniency in the transform name since the two decide the result. The tier
// and the type would not name it: two routes of one type share a schema, and
// each may declare members of its own ([toolutil.ActionRoute.MemberNeeds]).
func pruneSchemaFieldsByTier(schema map[string]any, above map[string]string, lenientExtra bool) map[string]any {
	if schema == nil || len(above) == 0 {
		return schema
	}
	drop := make(map[string]bool, len(above))
	for path := range above {
		drop[path] = true
	}
	transform := "prune|lenient=" + strconv.FormatBool(lenientExtra) + "|drop=" + fmt.Sprintf("%q", slices.Sorted(maps.Keys(above)))
	derived := toolutil.DeriveSchema(schema, transform, func() any {
		return pruneSchemaProperties(schema, drop, lenientExtra)
	})
	pruned, _ := derived.(map[string]any)
	return pruned
}

// pruneSchemaProperties returns a shallow clone of a JSON Schema object with the
// named properties removed from "properties" and "required", and, for a path
// that goes on below a property ("filters.weight", or "rows[].weight" for the
// entries of a list), from a clone of the object it leads to. The input map is
// not mutated. When lenientExtra is true the clone sets additionalProperties to
// true so a payload that still contains the removed (higher-tier) keys validates
// — used for output schemas, where the instance may return those keys.
func pruneSchemaProperties(schema map[string]any, drop map[string]bool, lenientExtra bool) map[string]any {
	cloned := make(map[string]any, len(schema))
	maps.Copy(cloned, schema)
	if lenientExtra {
		cloned["additionalProperties"] = true
	}
	if props, ok := schema["properties"].(map[string]any); ok {
		newProps := make(map[string]any, len(props))
		for name, value := range props {
			if !drop[name] {
				newProps[name] = pruneBelowProperty(value, name, drop, lenientExtra)
			}
		}
		cloned["properties"] = newProps
	}
	switch req := schema["required"].(type) {
	case []any:
		newReq := make([]any, 0, len(req))
		for _, item := range req {
			if name, _ := item.(string); !drop[name] {
				newReq = append(newReq, item)
			}
		}
		cloned["required"] = newReq
	case []string:
		newReq := make([]string, 0, len(req))
		for _, name := range req {
			if !drop[name] {
				newReq = append(newReq, name)
			}
		}
		cloned["required"] = newReq
	}
	return cloned
}

// pruneBelowProperty returns the property called name without what drop names
// below it, in the object it is or in the entries of the list it is, and
// without the values drop names of the closed list it, or each of its entries,
// is taken from ([toolutil.ValuePath], [toolutil.ListValuePath]). The property
// comes back as it came when drop names nothing there.
func pruneBelowProperty(value any, name string, drop map[string]bool, lenientExtra bool) any {
	own, listed := map[string]bool{}, map[string]bool{}
	object, entry := map[string]bool{}, map[string]bool{}
	for path := range drop {
		for prefix, below := range map[string]map[string]bool{
			toolutil.ValuePath(name, ""): own, toolutil.ListValuePath(name, ""): listed,
			name + ".": object, name + "[].": entry,
		} {
			if rest, isBelow := strings.CutPrefix(path, prefix); isBelow {
				below[rest] = true
			}
		}
	}
	if len(own)+len(listed)+len(object)+len(entry) == 0 {
		return value
	}
	property, _ := value.(map[string]any)
	if len(object) > 0 {
		property = pruneSchemaProperties(property, object, lenientExtra)
	}
	property = pruneEnum(property, own)
	if len(listed)+len(entry) > 0 {
		items, _ := property["items"].(map[string]any)
		if len(entry) > 0 {
			items = pruneSchemaProperties(items, entry, lenientExtra)
		}
		property = maps.Clone(property)
		property["items"] = pruneEnum(items, listed)
	}
	return property
}

// pruneEnum returns schema with the values drop names, as
// [toolutil.SpelledValue] spells them, left out of its enum and of the choices
// its description writes, and schema itself when drop names none. The schema
// given is never written to.
func pruneEnum(schema map[string]any, drop map[string]bool) map[string]any {
	values, closed := schema["enum"].([]any)
	if len(drop) == 0 || !closed {
		return schema
	}
	schema = maps.Clone(schema)
	schema["enum"] = slices.DeleteFunc(slices.Clone(values), func(member any) bool { return drop[toolutil.SpelledValue(member)] })
	if description, described := schema["description"].(string); described {
		schema["description"] = toolutil.WithoutChoices(description, drop)
	}
	return schema
}

// guidanceWithoutValues returns guidance without the choices its entries write
// for the values of a param pruned names ([toolutil.WithoutChoices]), and the
// very map when it names none of a param guided here.
func guidanceWithoutValues(guidance map[string]toolutil.ParameterGuidance, pruned map[string]string) map[string]toolutil.ParameterGuidance {
	drop := map[string]map[string]bool{}
	for path := range pruned {
		param, value, isValue := toolutil.CutValuePath(path)
		if _, guided := guidance[param]; !isValue || !guided {
			continue
		}
		if drop[param] == nil {
			drop[param] = map[string]bool{}
		}
		drop[param][value] = true
	}
	if len(drop) == 0 {
		return guidance
	}
	guidance = maps.Clone(guidance)
	for param, values := range drop {
		entry := guidance[param]
		entry.ValueSource = toolutil.WithoutChoices(entry.ValueSource, values)
		guidance[param] = entry
	}
	return guidance
}

// mergeActionSpecGroupOverrides folds overrideGroups into baseGroups by tool
// name. Groups with a blank ToolName on either side are passed through (and
// later rejected by catalog validation) so the merge order stays stable and
// validation errors keep their original group context.
func mergeActionSpecGroupOverrides(baseGroups, overrideGroups []ActionSpecGroup) []ActionSpecGroup {
	if len(overrideGroups) == 0 {
		return baseGroups
	}
	// Sized for the base alone, which is the whole collected catalog; the few
	// overrides a caller passes fit its slack. A map's size is a hint no caller
	// can observe, so a sum here was arithmetic whose mutants no test can kill.
	mergedByTool := make(map[string]ActionSpecGroup, len(baseGroups))
	invalidGroups := make([]ActionSpecGroup, 0)
	for _, group := range baseGroups {
		toolName := strings.TrimSpace(group.ToolName)
		if toolName == "" {
			invalidGroups = append(invalidGroups, group)
			continue
		}
		mergedByTool[toolName] = actioncatalog.CloneCatalogGroupSpec(group)
	}
	for _, override := range overrideGroups {
		toolName := strings.TrimSpace(override.ToolName)
		if toolName == "" {
			invalidGroups = append(invalidGroups, override)
			continue
		}
		base := mergedByTool[toolName]
		mergedByTool[toolName] = mergeActionSpecGroup(base, override)
	}
	toolNames := make([]string, 0, len(mergedByTool))
	for toolName := range mergedByTool {
		toolNames = append(toolNames, toolName)
	}
	sort.Strings(toolNames)
	merged := make([]ActionSpecGroup, 0, len(invalidGroups)+len(toolNames))
	merged = append(merged, invalidGroups...)
	for _, toolName := range toolNames {
		merged = append(merged, mergedByTool[toolName])
	}
	return merged
}

// mergeActionSpecGroup returns a clone of base with non-empty fields from
// override applied on top. Override actions fully replace base actions
// that share an action name; remaining base actions are preserved so
// overrides can add new actions without re-declaring the whole group.
func mergeActionSpecGroup(base, override ActionSpecGroup) ActionSpecGroup {
	merged := actioncatalog.CloneCatalogGroupSpec(base)
	override = actioncatalog.CloneCatalogGroupSpec(override)
	if merged.ToolName == "" {
		merged.ToolName = strings.TrimSpace(override.ToolName)
	}
	if strings.TrimSpace(override.Title) != "" {
		merged.Title = override.Title
	}
	if strings.TrimSpace(override.Description) != "" {
		merged.Description = override.Description
	}
	if len(override.Icons) > 0 {
		merged.Icons = override.Icons
	}
	if override.ReadOnly {
		merged.ReadOnly = true
	}
	if strings.TrimSpace(override.BaseDomain) != "" {
		merged.BaseDomain = override.BaseDomain
	}
	if override.EnterpriseOnly {
		merged.EnterpriseOnly = true
	}
	if override.GitLabDotComOnly {
		merged.GitLabDotComOnly = true
	}
	if len(override.CapabilityRequirements) > 0 {
		merged.CapabilityRequirements = override.CapabilityRequirements
	}
	if override.FormatResult != nil {
		merged.FormatResult = override.FormatResult
	}
	if strings.TrimSpace(override.OwnerPackage) != "" {
		merged.OwnerPackage = override.OwnerPackage
	}
	// Unconditional, unlike every other field above: the clone at the top of
	// this function defaults an empty SurfaceKind to the meta-group kind, so an
	// override always carries one by the time it is read here and a check for
	// the empty string could only ever be dead code pretending to be a guard.
	// The same reasoning removed the second SurfaceKind default in
	// groupFromActionSpecGroup.
	merged.SurfaceKind = override.SurfaceKind
	merged.Actions = mergeActionSpecOverrides(merged.Actions, override.Actions)
	return merged
}

// mergeActionSpecOverrides combines baseSpecs and overrideSpecs by name.
// Override actions with a non-blank Name replace any base spec of the same
// name; blank-named overrides are preserved as-is so the catalog validator
// can report them with the originating source.
func mergeActionSpecOverrides(baseSpecs, overrideSpecs []toolutil.ActionSpec) []toolutil.ActionSpec {
	if len(overrideSpecs) == 0 {
		return baseSpecs
	}
	overrideNames := make(map[string]struct{}, len(overrideSpecs))
	for _, spec := range overrideSpecs {
		name := strings.TrimSpace(spec.Name)
		if name != "" {
			overrideNames[name] = struct{}{}
		}
	}
	merged := make([]toolutil.ActionSpec, 0, len(baseSpecs)+len(overrideSpecs))
	for _, spec := range baseSpecs {
		if _, overridden := overrideNames[strings.TrimSpace(spec.Name)]; overridden {
			continue
		}
		merged = append(merged, spec)
	}
	merged = append(merged, overrideSpecs...)
	return merged
}

// groupFromActionSpecGroup materializes one [ActionSpecGroup] into the
// canonical [actioncatalog.Group] consumed by every catalog-backed surface.
// It fills in default OwnerPackage, SurfaceKind, icons, formatter, ReadOnly,
// and description when the caller left them empty, then validates the group
// before returning it.
func groupFromActionSpecGroup(specGroup ActionSpecGroup) (actioncatalog.Group, error) {
	specGroup = actioncatalog.CloneCatalogGroupSpec(specGroup)
	if specGroup.OwnerPackage == "" {
		specGroup.OwnerPackage = "tools"
	}
	specGroup.Actions = ensureActionSpecOwners(specGroup.Actions, specGroup.OwnerPackage)
	// SurfaceKind is not defaulted here: the clone above already did it, so a
	// second check could only ever be dead code pretending to be a guard.
	if len(specGroup.Icons) == 0 {
		specGroup.Icons = catalogGroupIcons(specGroup.ToolName)
	}
	if specGroup.FormatResult == nil {
		specGroup.FormatResult = catalogGroupFormatResult(specGroup.ToolName)
	}
	if !specGroup.ReadOnly {
		specGroup.ReadOnly = catalogGroupReadOnly(specGroup.Actions)
	}
	if specGroup.Description == "" {
		specGroup.Description = catalogGroupDescription(specGroup.ToolName)
	}
	specGroup.Description = servedGroupDescription(specGroup)
	if err := specGroup.Validate(); err != nil {
		return actioncatalog.Group{}, err
	}
	return actioncatalog.GroupFromSpecs(specGroup.GroupOptions(), specGroup.Actions)
}

// ensureActionSpecOwners returns clones of specs with OwnerPackage filled
// in for any spec that did not declare one. The clones are defensive:
// callers may freely mutate the returned slice and individual specs
// without affecting the input. Returns nil when specs is empty.
func ensureActionSpecOwners(specs []toolutil.ActionSpec, ownerPackage string) []toolutil.ActionSpec {
	if len(specs) == 0 {
		return nil
	}
	out := toolutil.CloneActionSpecs(specs)
	for index := range out {
		if out[index].OwnerPackage == "" {
			out[index].OwnerPackage = ownerPackage
		}
	}
	return out
}
