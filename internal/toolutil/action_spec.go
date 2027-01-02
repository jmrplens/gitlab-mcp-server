// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
)

// ActionSpec is the canonical metadata contract for one GitLab action.
type ActionSpec struct {
	Name                 string
	Route                ActionRoute
	Aliases              []string
	Tags                 []string
	Usage                string
	RelatedActions       []string
	Compatibility        CompatibilityPolicy
	ParameterGuidance    map[string]ParameterGuidance
	InputSchemaOverrides []InputSchemaOverride
	ReadOnly             bool
	Destructive          bool
	Idempotent           bool
	OpenWorld            bool
	Edition              string
	GitLabDotComOnly     bool
	// SelfManagedOnly marks an action GitLab serves on a self-managed or
	// Dedicated instance and refuses on GitLab.com, the converse of
	// GitLabDotComOnly: a catalog built for GitLab.com leaves it out. The two
	// are never both set.
	SelfManagedOnly bool
	// EnterpriseBuildOnly marks an action only an Enterprise Edition build of
	// GitLab has and no license is needed for: GitLab mounts its route or
	// declares its mutation from the ee/ tree and checks no licensed feature,
	// so an unlicensed Enterprise Edition instance answers it and a Community
	// Edition one does not have it. It is not a tier, since both are served at
	// Free, so Edition is empty on such an action; one that needs Premium or
	// Ultimate needs the build already. A catalog built for an instance that
	// is Community Edition, or that has not said which it is, leaves it out
	// (ADR-0028).
	EnterpriseBuildOnly bool
	// RegistrationFeatures marks a paid action GitLab also gives a self-managed
	// Enterprise Edition without a license, once an administrator turns
	// registration features on ([NeedsRegistrationFeatures]). Edition names the
	// tier that serves it otherwise, on GitLab.com the only way to it. A
	// catalog built for such an instance holds the action at Free, and its
	// Usage states the condition, which nothing the server reads settles.
	RegistrationFeatures   bool
	OwnerPackage           string
	IndividualTool         IndividualToolSpec
	ContentKind            string
	NotFoundPolicy         string
	EmbeddedResourcePolicy string
	// EmbeddedResource is the canonical gitlab:// URI template of the entity a
	// get-style action returns, expanded from the call's parameters and
	// embedded in the result under the embedded-resource policy.
	EmbeddedResource       string
	RichResultPolicy       string
	SchemaValidationNotes  []string
	RuntimeValidationNotes []string
}

// ActionAliasSpec describes a compatibility alias that resolves to a canonical
// action owned by an ActionSpec.
type ActionAliasSpec struct {
	Alias          string
	Target         string
	Source         string
	Searchable     bool
	Deprecated     bool
	RemovalVersion string
	Reason         string
}

// ParameterAliasSpec describes a compatibility alias for one action parameter.
type ParameterAliasSpec struct {
	Alias          string
	Target         string
	Source         string
	Searchable     bool
	Deprecated     bool
	RemovalVersion string
	Reason         string
}

// CompatibilityPolicy carries compatibility aliases and their ownership policy.
type CompatibilityPolicy struct {
	ActionAliases    []ActionAliasSpec
	ParameterAliases []ParameterAliasSpec
}

// InputSchemaOverride describes a deterministic JSON Schema patch for an
// action input schema. PropertyPath is a dot-separated input property path; an
// empty path applies Values at the schema root. Array properties automatically
// traverse through their items schema for nested paths.
//
// Items applies Values to the item schema of the list at PropertyPath rather
// than to the list itself: what each element must be, such as the grantee an
// entry of a protected environment's deploy_access_levels names. A path
// reaching no list is no target, the root included. The overrides are encoded
// into the name their derived schema is memoized under (see
// [inputSchemaOverridesKey]), and Items is left out of a name when it is
// false, so every override that does not target items keeps the name it had.
type InputSchemaOverride struct {
	PropertyPath string
	Items        bool `json:",omitempty"`
	Values       map[string]any
}

// IndividualToolSpec carries compatibility metadata for the individual-tool surface.
type IndividualToolSpec struct {
	Name                string
	Title               string
	Description         string
	AnnotationOverrides IndividualToolAnnotationOverrides
}

// IndividualToolAnnotationOverrides carries compatibility overrides for
// historical individual-tool annotations that intentionally differ from the
// canonical action semantics.
type IndividualToolAnnotationOverrides struct {
	ReadOnly    *bool
	Destructive *bool
	Idempotent  *bool
	OpenWorld   *bool
}

// The values an ActionSpec's ContentKind, NotFoundPolicy, EmbeddedResourcePolicy
// and RichResultPolicy accept, one block per field; validation refuses any other.
const (
	ActionSpecContentList   = "list"
	ActionSpecContentDetail = "detail"
	ActionSpecContentMutate = "mutate"

	ActionSpecNotFoundNone      = "none"
	ActionSpecNotFoundResult    = "not_found_result"
	ActionSpecNotFoundPropagate = "propagate_error"

	ActionSpecEmbeddedNone     = "none"
	ActionSpecEmbeddedOptional = "optional"
	ActionSpecEmbeddedAlways   = "always"

	ActionSpecRichStandard     = "standard"
	ActionSpecRichImage        = "image"
	ActionSpecRichResourceLink = "resource_link"
	ActionSpecRichMixed        = "mixed"
)

// ActionSpecOptions contains optional metadata for NewActionSpec.
type ActionSpecOptions struct {
	Aliases                []string
	Tags                   []string
	Usage                  string
	RelatedActions         []string
	Compatibility          CompatibilityPolicy
	ParameterGuidance      map[string]ParameterGuidance
	InputSchemaOverrides   []InputSchemaOverride
	ReadOnly               bool
	Destructive            bool
	Idempotent             bool
	OpenWorld              bool
	Edition                string
	GitLabDotComOnly       bool
	SelfManagedOnly        bool
	EnterpriseBuildOnly    bool
	RegistrationFeatures   bool
	OwnerPackage           string
	IndividualTool         IndividualToolSpec
	ContentKind            string
	NotFoundPolicy         string
	EmbeddedResourcePolicy string
	EmbeddedResource       string
	RichResultPolicy       string
	SchemaValidationNotes  []string
	RuntimeValidationNotes []string
}

// NewActionSpec creates a defensive canonical action specification.
//
// The route's input schema is not changed in place: the overrides and the
// canonical enums, formats and ranges are applied to a derived schema, built
// once per process for a shared input (see [DeriveSchema]) and privately
// otherwise. The transform is idempotent, so a spec cloned through this
// constructor keeps the schema it already had.
func NewActionSpec(name string, route ActionRoute, opts ActionSpecOptions) ActionSpec {
	route = CloneActionRoute(route)
	if opts.Destructive {
		route.Destructive = true
	}
	inputSchemaOverrides := cloneInputSchemaOverrides(opts.InputSchemaOverrides)
	route.InputSchema = specInputSchema(route.InputSchema, inputSchemaOverrides)
	route = guardUnservableEnums(route)
	return ActionSpec{
		Name:                   strings.TrimSpace(name),
		Route:                  route,
		Aliases:                mergeActionSpecStrings(route.Aliases, opts.Aliases),
		Tags:                   mergeActionSpecStrings(route.Tags, opts.Tags),
		Usage:                  firstNonEmptyString(opts.Usage, route.Usage),
		RelatedActions:         mergeActionSpecStrings(route.RelatedActions, opts.RelatedActions),
		Compatibility:          CloneCompatibilityPolicy(opts.Compatibility),
		ParameterGuidance:      cloneParameterGuidanceMap(opts.ParameterGuidance),
		InputSchemaOverrides:   inputSchemaOverrides,
		ReadOnly:               opts.ReadOnly,
		Destructive:            route.Destructive,
		Idempotent:             opts.Idempotent,
		OpenWorld:              opts.OpenWorld,
		Edition:                strings.TrimSpace(opts.Edition),
		GitLabDotComOnly:       opts.GitLabDotComOnly,
		SelfManagedOnly:        opts.SelfManagedOnly,
		EnterpriseBuildOnly:    opts.EnterpriseBuildOnly,
		RegistrationFeatures:   opts.RegistrationFeatures,
		OwnerPackage:           strings.TrimSpace(opts.OwnerPackage),
		IndividualTool:         CloneIndividualToolSpec(opts.IndividualTool),
		ContentKind:            strings.TrimSpace(opts.ContentKind),
		NotFoundPolicy:         strings.TrimSpace(opts.NotFoundPolicy),
		EmbeddedResourcePolicy: strings.TrimSpace(opts.EmbeddedResourcePolicy),
		EmbeddedResource:       strings.TrimSpace(opts.EmbeddedResource),
		RichResultPolicy:       strings.TrimSpace(opts.RichResultPolicy),
		SchemaValidationNotes:  normalizeActionSpecNotes(opts.SchemaValidationNotes),
		RuntimeValidationNotes: normalizeActionSpecNotes(opts.RuntimeValidationNotes),
	}
}

// specInputSchema returns schema with overrides and the canonical parameter
// enums, formats and ranges applied, and the keywords an override unsets
// removed. The overrides are part of the transform
// name because they are part of the result: two specs over one type with
// different overrides must not share a schema.
func specInputSchema(schema map[string]any, overrides []InputSchemaOverride) map[string]any {
	build := func() any {
		out := schema
		if out != nil {
			out = cloneSchemaMap(out)
		}
		applyInputSchemaOverrides(out, overrides)
		applyCanonicalParamEnums(out)
		applyCanonicalAccessLevelEnums(out)
		applyCanonicalParamFormats(out)
		applyCanonicalParamRanges(out)
		removeUnsetSchemaKeywords(out, overrides)
		return out
	}
	key, nameable := inputSchemaOverridesKey(overrides)
	if !nameable {
		// Overrides the encoder refuses have no name, and the memo they
		// would go into lives for the process, so any name invented for them
		// would outlive whatever it was invented from. Derive privately
		// instead, which is what every schema nobody registered gets.
		out, _ := build().(map[string]any)
		return out
	}
	derived := DeriveSchema(schema, "spec|"+key, build)
	out, _ := derived.(map[string]any)
	return out
}

// inputSchemaOverridesKey renders overrides deterministically for a transform
// name, reporting false for a set the encoder refuses. JSON is deterministic
// here because map keys are sorted by the encoder, and the values are plain
// JSON Schema fragments, which is also why the refusal is unreachable in
// practice.
//
// It used to name a refused set by the address of the slice, which is exactly
// the hazard [ParameterGuidanceIdentity] was rewritten to avoid: the slice is
// collectable, the memo entry written under its address is not, and the next
// slice the allocator puts at that address would be served this one's schema.
func inputSchemaOverridesKey(overrides []InputSchemaOverride) (string, bool) {
	if len(overrides) == 0 {
		return "", true
	}
	data, err := json.Marshal(overrides)
	if err != nil {
		return "", false
	}
	return string(data), true
}

// NewReadActionSpec creates a read-only, idempotent action specification.
func NewReadActionSpec(name string, route ActionRoute, opts ActionSpecOptions) ActionSpec {
	opts.ReadOnly = true
	opts.Idempotent = true
	return NewActionSpec(name, route, opts)
}

// NewCreateActionSpec creates a mutating, non-idempotent action specification.
func NewCreateActionSpec(name string, route ActionRoute, opts ActionSpecOptions) ActionSpec {
	return NewActionSpec(name, route, opts)
}

// NewUpdateActionSpec creates a mutating, idempotent action specification.
func NewUpdateActionSpec(name string, route ActionRoute, opts ActionSpecOptions) ActionSpec {
	opts.Idempotent = true
	return NewActionSpec(name, route, opts)
}

// NewAdditiveActionSpec creates a mutating action whose repetition changes the
// result, so idempotentHint stays false.
//
// It exists because "update" is the wrong shape for some endpoints that look
// like one. Logging spent time is the example: GitLab's add_spent_time is
// additive, so two calls of "1h" leave two hours logged, and an
// idempotentHint of true would invite a model to retry a call whose outcome it
// could not observe — leaving the user's timesheet wrong in a way nobody
// notices for a while.
//
// The hint is advisory, which is exactly why it has to be accurate: nothing
// enforces it, so its only effect is on what a model decides to do.
func NewAdditiveActionSpec(name string, route ActionRoute, opts ActionSpecOptions) ActionSpec {
	opts.Idempotent = false
	return NewActionSpec(name, route, opts)
}

// NewDeleteActionSpec creates a destructive, idempotent action specification.
func NewDeleteActionSpec(name string, route ActionRoute, opts ActionSpecOptions) ActionSpec {
	opts.Destructive = true
	opts.Idempotent = true
	return NewActionSpec(name, route, opts)
}

// CloneActionSpec returns a defensive copy of spec and all mutable metadata it owns.
func CloneActionSpec(spec ActionSpec) ActionSpec {
	return NewActionSpec(spec.Name, spec.Route, actionSpecOptionsFromSpec(spec))
}

// CloneActionSpecs returns defensive copies of specs in their original order.
func CloneActionSpecs(specs []ActionSpec) []ActionSpec {
	if len(specs) == 0 {
		return nil
	}
	out := make([]ActionSpec, 0, len(specs))
	for _, spec := range specs {
		out = append(out, CloneActionSpec(spec))
	}
	return out
}

func actionSpecOptionsFromSpec(spec ActionSpec) ActionSpecOptions {
	return ActionSpecOptions{
		Aliases:                spec.Aliases,
		Tags:                   spec.Tags,
		Usage:                  spec.Usage,
		RelatedActions:         spec.RelatedActions,
		Compatibility:          spec.Compatibility,
		ParameterGuidance:      spec.ParameterGuidance,
		InputSchemaOverrides:   spec.InputSchemaOverrides,
		ReadOnly:               spec.ReadOnly,
		Destructive:            spec.Destructive,
		Idempotent:             spec.Idempotent,
		OpenWorld:              spec.OpenWorld,
		Edition:                spec.Edition,
		GitLabDotComOnly:       spec.GitLabDotComOnly,
		SelfManagedOnly:        spec.SelfManagedOnly,
		EnterpriseBuildOnly:    spec.EnterpriseBuildOnly,
		RegistrationFeatures:   spec.RegistrationFeatures,
		OwnerPackage:           spec.OwnerPackage,
		IndividualTool:         spec.IndividualTool,
		ContentKind:            spec.ContentKind,
		NotFoundPolicy:         spec.NotFoundPolicy,
		EmbeddedResourcePolicy: spec.EmbeddedResourcePolicy,
		EmbeddedResource:       spec.EmbeddedResource,
		RichResultPolicy:       spec.RichResultPolicy,
		SchemaValidationNotes:  spec.SchemaValidationNotes,
		RuntimeValidationNotes: spec.RuntimeValidationNotes,
	}
}

// CloneCompatibilityPolicy returns a defensive copy of compatibility metadata.
func CloneCompatibilityPolicy(policy CompatibilityPolicy) CompatibilityPolicy {
	policy.ActionAliases = cloneActionAliasSpecs(policy.ActionAliases)
	policy.ParameterAliases = cloneParameterAliasSpecs(policy.ParameterAliases)
	return policy
}

func cloneActionAliasSpecs(aliases []ActionAliasSpec) []ActionAliasSpec {
	if len(aliases) == 0 {
		return nil
	}
	out := make([]ActionAliasSpec, 0, len(aliases))
	for _, alias := range aliases {
		alias.Alias = strings.TrimSpace(strings.ToLower(alias.Alias))
		alias.Target = strings.TrimSpace(strings.ToLower(alias.Target))
		alias.Source = strings.TrimSpace(alias.Source)
		alias.RemovalVersion = strings.TrimSpace(alias.RemovalVersion)
		alias.Reason = strings.TrimSpace(alias.Reason)
		out = append(out, alias)
	}
	return out
}

func cloneParameterAliasSpecs(aliases []ParameterAliasSpec) []ParameterAliasSpec {
	if len(aliases) == 0 {
		return nil
	}
	out := make([]ParameterAliasSpec, 0, len(aliases))
	for _, alias := range aliases {
		alias.Alias = strings.TrimSpace(strings.ToLower(alias.Alias))
		alias.Target = strings.TrimSpace(alias.Target)
		alias.Source = strings.TrimSpace(alias.Source)
		alias.RemovalVersion = strings.TrimSpace(alias.RemovalVersion)
		alias.Reason = strings.TrimSpace(alias.Reason)
		out = append(out, alias)
	}
	return out
}

// CloneIndividualToolSpec returns a defensive copy of individual-tool metadata.
func CloneIndividualToolSpec(spec IndividualToolSpec) IndividualToolSpec {
	spec.AnnotationOverrides.ReadOnly = cloneBoolPointer(spec.AnnotationOverrides.ReadOnly)
	spec.AnnotationOverrides.Destructive = cloneBoolPointer(spec.AnnotationOverrides.Destructive)
	spec.AnnotationOverrides.Idempotent = cloneBoolPointer(spec.AnnotationOverrides.Idempotent)
	spec.AnnotationOverrides.OpenWorld = cloneBoolPointer(spec.AnnotationOverrides.OpenWorld)
	return spec
}

func cloneBoolPointer(value *bool) *bool {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

// Validate verifies invariants that must hold before projecting a spec.
func (spec ActionSpec) Validate() error {
	if strings.TrimSpace(spec.Name) == "" {
		return errors.New("action spec name is required")
	}
	if spec.Route.Destructive != spec.Destructive {
		return fmt.Errorf("action spec %q destructive flag %t does not match route %t", spec.Name, spec.Destructive, spec.Route.Destructive)
	}
	if spec.ReadOnly && spec.Destructive {
		return fmt.Errorf("action spec %q cannot be read-only and destructive", spec.Name)
	}
	if err := validateActionSpecInstance(spec); err != nil {
		return err
	}
	if err := validateActionSpecPolicies(spec); err != nil {
		return err
	}
	if err := validateInputSchemaOverrides(spec); err != nil {
		return err
	}
	if err := validateActionSpecGuidance(spec); err != nil {
		return err
	}
	if err := validateActionSpecAliases(spec); err != nil {
		return err
	}
	if err := validateActionSpecCompatibility(spec); err != nil {
		return err
	}
	for _, tag := range spec.Tags {
		if tag != strings.ToLower(strings.TrimSpace(tag)) || strings.ContainsAny(tag, " \t\n\r") {
			return fmt.Errorf("action spec %q has non-normalized tag %q", spec.Name, tag)
		}
	}
	return nil
}

// validateActionSpecInstance refuses the marks of the instances an action is
// served on that no instance could answer together.
func validateActionSpecInstance(spec ActionSpec) error {
	if spec.GitLabDotComOnly && spec.SelfManagedOnly {
		return fmt.Errorf("action spec %q cannot be GitLab.com-only and self-managed-only", spec.Name)
	}
	if spec.EnterpriseBuildOnly && spec.GitLabDotComOnly {
		return fmt.Errorf("action spec %q cannot be Enterprise-build-only and GitLab.com-only: GitLab.com runs that build and no other instance serves the action", spec.Name)
	}
	if spec.EnterpriseBuildOnly && edition.TierFromEdition(spec.Edition) > edition.Free {
		return fmt.Errorf("action spec %q cannot be Enterprise-build-only and need the %s tier, which needs that build already", spec.Name, spec.Edition)
	}
	if spec.RegistrationFeatures && (spec.GitLabDotComOnly || edition.TierFromEdition(spec.Edition) == edition.Free) {
		return fmt.Errorf("action spec %q cannot be marked as a registration feature: that is a paid action a self-managed instance may have without a license", spec.Name)
	}
	return nil
}

// ActionSpecsToMap converts canonical action specs to a legacy ActionMap.
func ActionSpecsToMap(specs []ActionSpec) ActionMap {
	routes, err := ActionSpecsToMapWithError(specs)
	if err != nil {
		panic(fmt.Errorf("ActionSpecsToMap: %w", err))
	}
	return routes
}

// FillScopeParameterGuidance returns a copy of specs with default
// ParameterGuidance entries added for every scope-suggestive parameter
// (project_id, group_id, user_id, instance_id, namespace_id, milestone_id,
// epic_id, ref, branch, tag, sha, path, iid) present in each spec's input
// schema that lacks an explicit guidance entry. The defaults use the
// canonical SemanticRole for each scope name and the standard
// "Project ID or URL-encoded path…" / "Branch or tag name…" ValueSource text.
//
// Packages call this from their ActionSpecs() function before returning so
// that the discovery auditor's missing_parameter_guidance check is satisfied
// without each action having to hand-write guidance for every common scope
// parameter. Explicit guidance entries on a spec are preserved unchanged
// (they take precedence over the defaults).
func FillScopeParameterGuidance(specs []ActionSpec) []ActionSpec {
	if len(specs) == 0 {
		return specs
	}
	out := make([]ActionSpec, len(specs))
	for i, spec := range specs {
		out[i] = FillScopeParameterGuidanceSingle(spec)
	}
	return out
}

// FillScopeParameterGuidanceSingle is the single-spec form of
// [FillScopeParameterGuidance]. The central tier filter calls this after
// pruning tier-restricted fields from the input schema so that the default
// guidance set never references a field the filter has stripped. Existing
// guidance entries whose parameter has been removed from the schema are
// dropped, while guidance for scope-suggestive parameters still present in
// the schema is added when missing. Explicit guidance entries written by
// package authors are preserved unchanged.
func FillScopeParameterGuidanceSingle(spec ActionSpec) ActionSpec {
	props, _ := spec.Route.InputSchema["properties"].(map[string]any)
	guidance := spec.ParameterGuidance
	changed := false

	// Drop guidance entries that no longer correspond to a schema property
	// (e.g. after tier pruning removed the parameter). Ranging an empty or nil
	// map visits nothing, so the loop is its own emptiness guard.
	for key := range guidance {
		if _, ok := props[key]; !ok {
			delete(guidance, key)
			changed = true
		}
	}

	// Add guidance for scope-suggestive parameters that lack an entry.
	for name := range props {
		if !isScopeSuggestiveParameterName(name) {
			continue
		}
		if _, ok := guidance[name]; ok {
			continue
		}
		if guidance == nil {
			guidance = map[string]ParameterGuidance{}
		}
		guidance[name] = defaultScopeParameterGuidance(name, props)
		changed = true
	}

	if !changed {
		return spec
	}
	spec.ParameterGuidance = guidance
	return spec
}

// integerProperty reports whether props declares name with the schema type
// integer, alone or beside null, which is what an int64 input field projects
// to. A list that also names string, as [StringOrInt] declares, is an input
// that takes a path too, and is not one.
func integerProperty(props map[string]any, name string) bool {
	prop, _ := props[name].(map[string]any)
	var kinds []string
	switch kind := prop["type"].(type) {
	case string:
		kinds = []string{kind}
	case []string:
		kinds = kind
	case []any:
		for _, each := range kind {
			text, _ := each.(string)
			kinds = append(kinds, text)
		}
	}
	integer := false
	for _, kind := range kinds {
		switch kind {
		case "integer":
			integer = true
		case "null":
		default:
			return false
		}
	}
	return integer
}

// isScopeSuggestiveParameterName mirrors the audit heuristic for parameter
// names that commonly confuse models because the same parameter type means
// different scopes across GitLab APIs.
func isScopeSuggestiveParameterName(name string) bool {
	switch strings.ToLower(name) {
	case "ref", "branch", "tag", "sha", "path", "iid":
		return true
	}
	switch name {
	case "project_id", "group_id", "user_id", "instance_id",
		"namespace_id", "milestone_id", "epic_id":
		return true
	}
	return false
}

// defaultScopeParameterGuidance returns the guidance a scope-suggestive
// parameter gets when its action declares none, props being the action's
// input properties, and the zero value for any other name. A project_id or
// group_id the schema declares as an integer is an input that cannot decode a
// path, so its guidance asks for the numeric ID rather than offering one.
func defaultScopeParameterGuidance(name string, props map[string]any) ParameterGuidance {
	switch name {
	case "project_id":
		if integerProperty(props, name) {
			return ParameterGuidance{
				SemanticRole:   "scope_project",
				ValueSource:    "Numeric project ID. This action does not take a URL-encoded path, so read the ID with project.get first.",
				ExampleBinding: `params.project_id:42`,
			}
		}
		return ParameterGuidance{
			SemanticRole:   "scope_project",
			ValueSource:    "Project ID or URL-encoded path (e.g. \"group/project\").",
			ExampleBinding: `params.project_id:"group/project"`,
		}
	case "group_id":
		if integerProperty(props, name) {
			return ParameterGuidance{
				SemanticRole:   "scope_group",
				ValueSource:    "Numeric group ID. This action does not take a URL-encoded path, so read the ID with group.get first.",
				ExampleBinding: `params.group_id:42`,
			}
		}
		return ParameterGuidance{
			SemanticRole:   "scope_group",
			ValueSource:    "Group ID or URL-encoded path (e.g. \"my-group\" or \"my-group/sub\").",
			ExampleBinding: `params.group_id:"my-group"`,
		}
	case "user_id":
		return ParameterGuidance{
			SemanticRole: "scope_user",
			ValueSource:  "Numeric user ID (the global GitLab user ID, not a username).",
		}
	case "instance_id":
		return ParameterGuidance{
			SemanticRole: "scope_instance",
			ValueSource:  "Instance-level identifier (admin endpoint; not project- or group-scoped).",
		}
	case "namespace_id":
		return ParameterGuidance{
			SemanticRole:   "scope_namespace",
			ValueSource:    "Namespace ID (numeric) of the target group or user namespace.",
			ExampleBinding: `params.namespace_id:42`,
		}
	case "milestone_id":
		return ParameterGuidance{
			SemanticRole:   "milestone_id",
			ValueSource:    "Milestone ID (project- or group-scoped, depending on the endpoint).",
			ExampleBinding: `params.milestone_id:1`,
		}
	case "epic_id":
		return ParameterGuidance{
			SemanticRole: "epic_id",
			ValueSource:  "Group-scoped epic IID (integer) within the parent group.",
		}
	case "ref":
		guidance := ParameterGuidance{
			SemanticRole: "branch_or_tag",
			ValueSource:  "Branch or tag name (without the \"refs/heads/\" or \"refs/tags/\" prefix).",
		}
		// The confusion sends the caller to sha, which only some of the
		// actions taking ref take beside it; any other refuses it as an
		// unknown field.
		if _, takesSHA := props["sha"]; takesSHA {
			guidance.CommonConfusions = []string{"Use \"sha\" for an exact commit hash, not \"ref\"."}
		}
		return guidance
	case "branch":
		return ParameterGuidance{
			SemanticRole: "branch_name",
			ValueSource:  "Branch name (without the \"refs/heads/\" prefix).",
		}
	case "tag":
		return ParameterGuidance{
			SemanticRole: "tag_name",
			ValueSource:  "Tag name (without the \"refs/tags/\" prefix).",
		}
	case "sha":
		// The pipeline filters query where(sha:) and the merge request
		// checks compare a sha with the head SHA, so an abbreviated one
		// answers an empty page or a 409 there. Other routes resolve it
		// or store it as given, and a full SHA is right on all of them.
		// An action whose sha also takes a ref or names a blob declares
		// its own guidance.
		return ParameterGuidance{
			SemanticRole: "commit_sha",
			ValueSource:  "Full commit SHA, 40 hex characters (64 in a SHA-256 repository). Pipeline filters and merge request checks compare it exactly, so a short SHA can match nothing.",
		}
	case "path":
		return ParameterGuidance{
			SemanticRole: "path_component",
			ValueSource:  "Path component relative to the project or repository root (no leading slash).",
		}
	case "iid":
		return ParameterGuidance{
			SemanticRole: "scope_iid",
			ValueSource:  "Project- or group-scoped internal ID (IID), not the global ID.",
		}
	}
	return ParameterGuidance{}
}

// ActionSpecsToMapWithError converts canonical action specs to a legacy ActionMap.
func ActionSpecsToMapWithError(specs []ActionSpec) (ActionMap, error) {
	routes := make(ActionMap, len(specs))
	var errs []error
	canonicalNames := actionSpecCanonicalNames(specs)
	for _, spec := range specs {
		name := strings.TrimSpace(spec.Name)
		if name == "" {
			errs = append(errs, errors.New("action spec name is required"))
			continue
		}
		if _, exists := routes[name]; exists {
			errs = append(errs, fmt.Errorf("duplicate action spec %q", name))
			continue
		}
		if err := spec.Validate(); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := validateActionSpecAliasesAgainstNames(spec, canonicalNames); err != nil {
			errs = append(errs, err)
			continue
		}
		route := CloneActionRoute(spec.Route)
		route.Aliases = mergeActionSpecStrings(route.Aliases, spec.Aliases)
		route.Tags = mergeActionSpecStrings(route.Tags, spec.Tags)
		route.Usage = firstNonEmptyString(spec.Usage, route.Usage)
		route.RelatedActions = mergeActionSpecStrings(route.RelatedActions, spec.RelatedActions)
		route.ParameterGuidance = mergeActionSpecGuidance(route.ParameterGuidance, spec.ParameterGuidance)
		routes[name] = route
	}
	return routes, errors.Join(errs...)
}

func actionSpecCanonicalNames(specs []ActionSpec) map[string]struct{} {
	names := make(map[string]struct{}, len(specs))
	for _, spec := range specs {
		if name := strings.ToLower(strings.TrimSpace(spec.Name)); name != "" {
			names[name] = struct{}{}
		}
	}
	return names
}

func mergeActionSpecGuidance(routeGuidance, specGuidance map[string]ParameterGuidance) map[string]ParameterGuidance {
	merged := cloneParameterGuidanceMap(routeGuidance)
	if len(specGuidance) == 0 {
		return merged
	}
	if merged == nil {
		merged = make(map[string]ParameterGuidance, len(specGuidance))
	}
	keys := make([]string, 0, len(specGuidance))
	for key := range specGuidance {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		item := cloneParameterGuidance(specGuidance[key])
		if existing, ok := merged[key]; ok {
			if existing.SemanticRole == "" {
				existing.SemanticRole = item.SemanticRole
			}
			if existing.ValueSource == "" {
				existing.ValueSource = item.ValueSource
			}
			if existing.ExampleBinding == "" {
				existing.ExampleBinding = item.ExampleBinding
			}
			existing.CommonConfusions = mergeActionSpecNotes(existing.CommonConfusions, item.CommonConfusions)
			merged[key] = existing
			continue
		}
		merged[key] = item
	}
	return merged
}

func cloneParameterGuidance(item ParameterGuidance) ParameterGuidance {
	item.CommonConfusions = append([]string(nil), item.CommonConfusions...)
	return item
}

func normalizeActionSpecStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(strings.ToLower(value))
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func normalizeActionSpecNotes(values []string) []string {
	return mergeActionSpecNotes(nil, values)
}

func mergeActionSpecNotes(left, right []string) []string {
	// Concatenated first so that the capacity the map and the slice are built
	// with is the length of what is about to be walked rather than a sum
	// computed beside it. A map's size hint absorbs a wrong number silently,
	// which is a hole nothing downstream can be made to notice.
	values := slices.Concat(left, right)
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func mergeActionSpecStrings(left, right []string) []string {
	return normalizeActionSpecStrings(append(cloneRouteStrings(left), right...))
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func validateActionSpecPolicies(spec ActionSpec) error {
	if err := validateOptionalActionSpecPolicy(spec.Name, "content kind", spec.ContentKind, actionSpecContentKinds()); err != nil {
		return err
	}
	if err := validateOptionalActionSpecPolicy(spec.Name, "not-found policy", spec.NotFoundPolicy, actionSpecNotFoundPolicies()); err != nil {
		return err
	}
	if err := validateOptionalActionSpecPolicy(spec.Name, "embedded resource policy", spec.EmbeddedResourcePolicy, actionSpecEmbeddedResourcePolicies()); err != nil {
		return err
	}
	if err := validateEmbeddedResource(spec); err != nil {
		return err
	}
	if err := validateOptionalActionSpecPolicy(spec.Name, "rich result policy", spec.RichResultPolicy, actionSpecRichResultPolicies()); err != nil {
		return err
	}
	return nil
}

func validateOptionalActionSpecPolicy(actionName, fieldName, value string, allowed map[string]struct{}) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	if _, ok := allowed[value]; ok {
		return nil
	}
	return fmt.Errorf("action spec %q has unsupported %s %q", actionName, fieldName, value)
}

// ResolveContentKind returns the content kind an action's result is annotated
// with ([AnnotationsForContentKind]): the kind its spec declares, or else the
// one derived from what the action does.
//
//   - A write, any action that is not read-only, is [ActionSpecContentMutate],
//     whatever it answers with: creating a merge train entry answers with the
//     train, and the result a client should rank is still the confirmation of a
//     write.
//   - A read whose output is a list is [ActionSpecContentList]. That is a
//     collection envelope, the shape R-PAGE recognizes ([CollectionShapeOf]),
//     or an output publishing a pagination block, which says by itself that it
//     is one page of a longer list. The second half is the difference between
//     the two readers: R-PAGE asks who owes a caller a pagination block, and
//     an output already carrying one owes nothing whatever sits beside its
//     list, while here the block is the evidence. Without it the project list,
//     which carries its projects in two alternative lists, would be a detail.
//   - Any other read is [ActionSpecContentDetail], a text blob such as a job
//     trace or a raw file included: what a client ranks is a read of one
//     thing.
//
// A declaration is the override, and an override that agrees with the
// derivation answers nothing, which the catalog's tests refuse. It is the way
// to call a list what the shape cannot see is one: a list published beside an
// echo of the scope it was asked for, or a count, or two lists side by side,
// with no pagination block. Validation admits only the three kinds above, so a
// declaration cannot name the assistant default either.
func ResolveContentKind(spec ActionSpec) string {
	if kind := strings.TrimSpace(spec.ContentKind); kind != "" {
		return kind
	}
	if !spec.ReadOnly {
		return ActionSpecContentMutate
	}
	if shape := CollectionShapeOf(spec.Route.OutputType); shape.IsCollection() || shape.Pagination != "" {
		return ActionSpecContentList
	}
	return ActionSpecContentDetail
}

func actionSpecContentKinds() map[string]struct{} {
	return map[string]struct{}{
		ActionSpecContentList:   {},
		ActionSpecContentDetail: {},
		ActionSpecContentMutate: {},
	}
}

func actionSpecNotFoundPolicies() map[string]struct{} {
	return map[string]struct{}{
		ActionSpecNotFoundNone:      {},
		ActionSpecNotFoundResult:    {},
		ActionSpecNotFoundPropagate: {},
	}
}

func actionSpecEmbeddedResourcePolicies() map[string]struct{} {
	return map[string]struct{}{
		ActionSpecEmbeddedNone:     {},
		ActionSpecEmbeddedOptional: {},
		ActionSpecEmbeddedAlways:   {},
	}
}

func actionSpecRichResultPolicies() map[string]struct{} {
	return map[string]struct{}{
		ActionSpecRichStandard:     {},
		ActionSpecRichImage:        {},
		ActionSpecRichResourceLink: {},
		ActionSpecRichMixed:        {},
	}
}

func validateActionSpecGuidance(spec ActionSpec) error {
	guidance := mergeActionSpecGuidance(spec.Route.ParameterGuidance, spec.ParameterGuidance)
	if len(guidance) == 0 {
		return nil
	}
	fields := schemaPropertyNames(spec.Route.InputSchema)
	if len(fields) == 0 {
		return fmt.Errorf("action spec %q has parameter guidance without an input schema", spec.Name)
	}
	for key := range guidance {
		if _, ok := fields[key]; !ok {
			return fmt.Errorf("action spec %q has guidance for unknown parameter %q", spec.Name, key)
		}
	}
	return nil
}

func validateActionSpecAliases(spec ActionSpec) error {
	canonicalName := strings.ToLower(strings.TrimSpace(spec.Name))
	for _, alias := range spec.Aliases {
		if alias == canonicalName {
			return fmt.Errorf("action spec %q alias duplicates its action name", spec.Name)
		}
		if slices.Contains(spec.RelatedActions, alias) {
			return fmt.Errorf("action spec %q alias %q also appears in related actions", spec.Name, alias)
		}
	}
	return nil
}

func validateActionSpecAliasesAgainstNames(spec ActionSpec, canonicalNames map[string]struct{}) error {
	canonicalName := strings.ToLower(strings.TrimSpace(spec.Name))
	for _, alias := range spec.Aliases {
		if alias == canonicalName {
			continue
		}
		if _, ok := canonicalNames[alias]; ok {
			return fmt.Errorf("action spec %q alias %q duplicates canonical action name", spec.Name, alias)
		}
	}
	return nil
}

func validateActionSpecCompatibility(spec ActionSpec) error {
	if err := validateActionAliasSpecs(spec.Name, spec.Compatibility.ActionAliases); err != nil {
		return err
	}
	return validateParameterAliasSpecs(spec.Name, spec.Route.InputSchema, spec.Compatibility.ParameterAliases)
}

// validateActionAliasSpecs checks the compatibility aliases declared for one
// action.
//
// Unlike [validateParameterAliasSpecs], it keeps no map of aliases already
// seen. It cannot need one: every alias here must target the action's own
// canonical name — the check below rejects anything else outright — so two
// aliases sharing a name necessarily share a target too, and there is no
// conflict left to detect. A duplicate declaration is therefore accepted as
// the no-op it is. Parameter aliases have no such constraint (each may point
// at a different parameter), which is why the sibling does track them.
func validateActionAliasSpecs(actionName string, aliases []ActionAliasSpec) error {
	canonicalName := strings.ToLower(strings.TrimSpace(actionName))
	for _, alias := range aliases {
		aliasName := strings.TrimSpace(strings.ToLower(alias.Alias))
		target := strings.TrimSpace(strings.ToLower(alias.Target))
		if aliasName == "" {
			return fmt.Errorf("action spec %q has compatibility action alias without alias", actionName)
		}
		if target == "" {
			return fmt.Errorf("action spec %q compatibility action alias %q has no target", actionName, aliasName)
		}
		if target != canonicalName {
			return fmt.Errorf("action spec %q compatibility action alias %q targets %q", actionName, aliasName, target)
		}
		if strings.TrimSpace(alias.Source) == "" {
			return fmt.Errorf("action spec %q compatibility action alias %q has no source", actionName, aliasName)
		}
		if strings.TrimSpace(alias.Reason) == "" {
			return fmt.Errorf("action spec %q compatibility action alias %q has no reason", actionName, aliasName)
		}
		if alias.Deprecated && strings.TrimSpace(alias.RemovalVersion) == "" {
			return fmt.Errorf("action spec %q deprecated compatibility action alias %q has no removal version", actionName, aliasName)
		}
	}
	return nil
}

func validateParameterAliasSpecs(actionName string, inputSchema map[string]any, aliases []ParameterAliasSpec) error {
	seen := make(map[string]string, len(aliases))
	for _, alias := range aliases {
		aliasName := strings.TrimSpace(strings.ToLower(alias.Alias))
		target := strings.TrimSpace(alias.Target)
		if aliasName == "" {
			return fmt.Errorf("action spec %q has compatibility parameter alias without alias", actionName)
		}
		if target == "" {
			return fmt.Errorf("action spec %q compatibility parameter alias %q has no target", actionName, aliasName)
		}
		if !schemaHasPropertyPath(inputSchema, target) {
			return fmt.Errorf("action spec %q compatibility parameter alias %q targets unknown parameter %q", actionName, aliasName, target)
		}
		if strings.TrimSpace(alias.Source) == "" {
			return fmt.Errorf("action spec %q compatibility parameter alias %q has no source", actionName, aliasName)
		}
		if strings.TrimSpace(alias.Reason) == "" {
			return fmt.Errorf("action spec %q compatibility parameter alias %q has no reason", actionName, aliasName)
		}
		if alias.Deprecated && strings.TrimSpace(alias.RemovalVersion) == "" {
			return fmt.Errorf("action spec %q deprecated compatibility parameter alias %q has no removal version", actionName, aliasName)
		}
		if existingTarget, ok := seen[aliasName]; ok && existingTarget != target {
			return fmt.Errorf("action spec %q compatibility parameter alias %q targets both %q and %q", actionName, aliasName, existingTarget, target)
		}
		seen[aliasName] = target
	}
	return nil
}

func schemaHasPropertyPath(schema map[string]any, target string) bool {
	// strings.Split always yields at least one element, so an empty target
	// arrives as a single empty segment rather than as an empty slice.
	parts := strings.Split(strings.TrimSpace(target), ".")
	if parts[0] == "" {
		return false
	}
	return schemaHasPropertyPathFrom(schema, schema, parts)
}

func schemaHasPropertyPathFrom(root, schema map[string]any, parts []string) bool {
	if len(parts) == 0 {
		return false
	}
	schema = resolveSchemaRef(root, schema)
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		return false
	}
	// gosec 2.30 reports G602 on both indexes below although the guard above
	// returns on an empty path (https://github.com/securego/gosec/issues/1877).
	child, ok := properties[parts[0]].(map[string]any) //nolint:gosec // see above
	if !ok {
		return false
	}
	if len(parts) == 1 {
		return true
	}
	child = resolveSchemaRef(root, child)
	if child == nil {
		return false
	}
	if items, hasItems := child["items"].(map[string]any); hasItems {
		child = resolveSchemaRef(root, items)
	}
	return schemaHasPropertyPathFrom(root, child, parts[1:]) //nolint:gosec // see above
}

func resolveSchemaRef(root, schema map[string]any) map[string]any {
	// A missing or non-string $ref reads as the empty string, which carries no
	// prefix, so the cut answers both "there is no reference" and "the
	// reference is not one of ours" on its own.
	ref, _ := schema["$ref"].(string)
	name, ok := strings.CutPrefix(ref, "#/$defs/")
	if !ok {
		return schema
	}
	defs, ok := root["$defs"].(map[string]any)
	if !ok {
		return schema
	}
	definition, ok := defs[name].(map[string]any)
	if !ok {
		return schema
	}
	return definition
}
