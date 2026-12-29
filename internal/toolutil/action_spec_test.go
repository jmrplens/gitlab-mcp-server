// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestNewActionSpec_ClonesItsOwnMetadataAndSharesRouteGuidance verifies where
// the line falls between the metadata NewActionSpec copies and the metadata it
// leaves shared with the route it was given.
//
// Copied, so an edit to the caller's slice or map after the call cannot reach
// the spec: the aliases, tags, related actions, compatibility policy,
// validation notes, individual-tool overrides, and the spec's own parameter
// guidance. The input schema is not copied but derived, which has the same
// effect here: the spec carries the schema with the canonical enums and the
// overrides applied, not the caller's map.
//
// Shared with the route: the route's own parameter guidance map. It is frozen
// metadata, reachable from a catalog every server in the process is bound to,
// so nothing may write into it; the source guard in internal/tools refuses an
// indexed write into a route's guidance or schemas for that reason.
func TestNewActionSpec_ClonesItsOwnMetadataAndSharesRouteGuidance(t *testing.T) {
	inputSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"project_id": map[string]any{"type": "string"},
		},
	}
	routeGuidance := ParameterGuidance{SemanticRole: "scope_project", CommonConfusions: []string{"route confusion"}}
	specGuidance := ParameterGuidance{ValueSource: "prompt", CommonConfusions: []string{"spec confusion"}}
	route := ActionRoute{
		Destructive:       true,
		InputSchema:       inputSchema,
		ParameterGuidance: map[string]ParameterGuidance{"project_id": routeGuidance},
	}
	aliases := []string{" Project.Delete ", "project.delete"}
	tags := []string{" Admin ", "ADMIN"}
	relatedActions := []string{"Project.Get"}
	compatibility := CompatibilityPolicy{
		ActionAliases:    []ActionAliasSpec{{Alias: " Project.Remove ", Target: " Delete ", Source: "dynamic", Searchable: true, Reason: "Historical dynamic alias."}},
		ParameterAliases: []ParameterAliasSpec{{Alias: " Project ", Target: "project_id", Source: "dynamic", Reason: "Historical dynamic parameter alias."}},
	}
	schemaNotes := []string{"Schema cannot express file source exclusivity."}
	runtimeNotes := []string{"Validate project ownership."}
	individualIdempotent := false
	spec := NewActionSpec(" delete ", route, ActionSpecOptions{
		Aliases:                aliases,
		Tags:                   tags,
		RelatedActions:         relatedActions,
		Compatibility:          compatibility,
		ParameterGuidance:      map[string]ParameterGuidance{"project_id": specGuidance},
		ReadOnly:               false,
		OwnerPackage:           "projects",
		IndividualTool:         IndividualToolSpec{Name: "gitlab_delete_project", Title: "Delete project", Description: "Delete a GitLab project.", AnnotationOverrides: IndividualToolAnnotationOverrides{Idempotent: &individualIdempotent}},
		ContentKind:            ActionSpecContentMutate,
		NotFoundPolicy:         ActionSpecNotFoundResult,
		EmbeddedResourcePolicy: ActionSpecEmbeddedNone,
		RichResultPolicy:       ActionSpecRichStandard,
		SchemaValidationNotes:  schemaNotes,
		RuntimeValidationNotes: runtimeNotes,
	})

	inputSchema["properties"].(map[string]any)["project_id"] = map[string]any{"type": "integer"}
	routeGuidance.CommonConfusions[0] = "changed route"
	specGuidance.CommonConfusions[0] = "changed spec"
	aliases[0] = "changed"
	tags[0] = "changed"
	relatedActions[0] = "changed"
	compatibility.ActionAliases[0].Alias = "changed"
	compatibility.ParameterAliases[0].Alias = "changed"
	schemaNotes[0] = "changed"
	runtimeNotes[0] = "changed"
	individualIdempotent = true

	if spec.Name != "delete" || !spec.Destructive {
		t.Fatalf("spec = %+v, want trimmed destructive action", spec)
	}
	if got := spec.Route.InputSchema["properties"].(map[string]any)["project_id"].(map[string]any)["type"]; got != "string" {
		t.Fatalf("spec input schema type = %v, want string", got)
	}
	// The route's guidance is frozen metadata shared with the spec, like the
	// route's schemas: an edit through the original shows in the spec. The
	// spec's own guidance is its own copy.
	if got := spec.Route.ParameterGuidance["project_id"].CommonConfusions[0]; got != "changed route" {
		t.Fatalf("route guidance confusion = %q, want the route's guidance shared with the spec", got)
	}
	if got := spec.ParameterGuidance["project_id"].CommonConfusions[0]; got != "spec confusion" {
		t.Fatalf("spec guidance confusion = %q, want original value", got)
	}
	if len(spec.Aliases) != 1 || spec.Aliases[0] != "project.delete" {
		t.Fatalf("aliases = %+v, want normalized unique alias", spec.Aliases)
	}
	if len(spec.Tags) != 1 || spec.Tags[0] != "admin" {
		t.Fatalf("tags = %+v, want normalized unique tag", spec.Tags)
	}
	if spec.RelatedActions[0] != "project.get" || spec.SchemaValidationNotes[0] != "Schema cannot express file source exclusivity." || spec.RuntimeValidationNotes[0] != "Validate project ownership." {
		t.Fatalf("related/actions notes = %+v / %+v / %+v, want cloned normalized values", spec.RelatedActions, spec.SchemaValidationNotes, spec.RuntimeValidationNotes)
	}
	if spec.Compatibility.ActionAliases[0].Alias != "project.remove" || spec.Compatibility.ActionAliases[0].Target != "delete" {
		t.Fatalf("action compatibility aliases = %+v, want cloned normalized action alias", spec.Compatibility.ActionAliases)
	}
	if spec.Compatibility.ParameterAliases[0].Alias != "project" || spec.Compatibility.ParameterAliases[0].Target != "project_id" {
		t.Fatalf("parameter compatibility aliases = %+v, want cloned normalized parameter alias", spec.Compatibility.ParameterAliases)
	}
	if spec.IndividualTool.AnnotationOverrides.Idempotent == nil || *spec.IndividualTool.AnnotationOverrides.Idempotent {
		t.Fatalf("individual idempotent override = %v, want cloned false", spec.IndividualTool.AnnotationOverrides.Idempotent)
	}
}

// TestActionSpecStringAndNoteNormalization verifies internal slice helpers
// trim, normalize, deduplicate, and preserve note casing as intended.
func TestActionSpecStringAndNoteNormalization(t *testing.T) {
	if got := normalizeActionSpecStrings(nil); got != nil {
		t.Fatalf("normalizeActionSpecStrings(nil) = %#v, want nil", got)
	}
	stringsOut := normalizeActionSpecStrings([]string{" Project.List ", "", "project.list", "Group.Get"})
	if len(stringsOut) != 2 || stringsOut[0] != "project.list" || stringsOut[1] != "group.get" {
		t.Fatalf("normalizeActionSpecStrings() = %#v", stringsOut)
	}

	if got := mergeActionSpecNotes(nil, nil); got != nil {
		t.Fatalf("mergeActionSpecNotes(nil, nil) = %#v, want nil", got)
	}
	notes := mergeActionSpecNotes([]string{" Preserve casing ", ""}, []string{"Preserve casing", "Second note"})
	if len(notes) != 2 || notes[0] != "Preserve casing" || notes[1] != "Second note" {
		t.Fatalf("mergeActionSpecNotes() = %#v", notes)
	}
}

// TestNewActionSpec_ValidationNotesNormalizeFromTheDeclaredListAlone verifies
// the note path every domain package actually takes: the options carry the
// notes and there is nothing to merge them with, so the merge runs with an
// empty left-hand side. Notes are trimmed, blanks dropped and duplicates
// removed, while the casing survives because a model reads these sentences.
func TestNewActionSpec_ValidationNotesNormalizeFromTheDeclaredListAlone(t *testing.T) {
	spec := NewActionSpec("list", ActionRoute{}, ActionSpecOptions{
		SchemaValidationNotes:  []string{"  Scope is required  ", "", "Scope is required"},
		RuntimeValidationNotes: []string{"GitLab refuses an unknown state", "The iteration must belong to the group"},
	})

	if len(spec.SchemaValidationNotes) != 1 || spec.SchemaValidationNotes[0] != "Scope is required" {
		t.Errorf("SchemaValidationNotes = %#v, want the single trimmed note", spec.SchemaValidationNotes)
	}
	if len(spec.RuntimeValidationNotes) != 2 ||
		spec.RuntimeValidationNotes[0] != "GitLab refuses an unknown state" ||
		spec.RuntimeValidationNotes[1] != "The iteration must belong to the group" {
		t.Errorf("RuntimeValidationNotes = %#v, want both notes in order", spec.RuntimeValidationNotes)
	}
}

// TestCloneActionSpecs_DefensiveCopiesMetadata verifies CloneActionSpec and
// CloneActionSpecs preserve normalized metadata without sharing mutable state.
func TestCloneActionSpecs_DefensiveCopiesMetadata(t *testing.T) {
	if got := CloneActionSpecs(nil); got != nil {
		t.Fatalf("CloneActionSpecs(nil) = %#v, want nil", got)
	}

	spec := NewActionSpec(" get ", ActionRoute{
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"project_id": map[string]any{"type": "string"}},
		},
	}, ActionSpecOptions{
		Aliases:        []string{" Show "},
		Tags:           []string{" Projects "},
		RelatedActions: []string{"Project.List"},
		Compatibility: CompatibilityPolicy{
			ActionAliases:    []ActionAliasSpec{{Alias: "Show", Target: "get", Source: "dynamic", Reason: "legacy wording"}},
			ParameterAliases: []ParameterAliasSpec{{Alias: "project", Target: "project_id", Source: "dynamic", Reason: "legacy parameter"}},
		},
		ParameterGuidance: map[string]ParameterGuidance{"project_id": {CommonConfusions: []string{"namespace_id"}}},
		ReadOnly:          true,
		Idempotent:        true,
		OwnerPackage:      "projects",
		IndividualTool:    IndividualToolSpec{Name: "gitlab_project_get", Description: "Get a GitLab project."},
	})

	clone := CloneActionSpec(spec)
	clones := CloneActionSpecs([]ActionSpec{spec})
	if len(clones) != 1 {
		t.Fatalf("CloneActionSpecs() length = %d, want 1", len(clones))
	}

	spec.Route.InputSchema["properties"].(map[string]any)["project_id"].(map[string]any)["type"] = "integer"
	spec.Aliases[0] = "changed"
	spec.Tags[0] = "changed"
	spec.RelatedActions[0] = "changed"
	spec.Compatibility.ActionAliases[0].Alias = "changed"
	spec.Compatibility.ParameterAliases[0].Alias = "changed"
	spec.ParameterGuidance["project_id"] = ParameterGuidance{CommonConfusions: []string{"changed"}}

	assertClonedSpec := func(t *testing.T, got ActionSpec) {
		t.Helper()
		if got.Name != "get" || !got.ReadOnly || !got.Idempotent {
			t.Fatalf("clone metadata = %+v, want normalized read-only get action", got)
		}
		if got.Route.InputSchema["properties"].(map[string]any)["project_id"].(map[string]any)["type"] != "string" {
			t.Fatalf("clone shares input schema with source: %#v", got.Route.InputSchema)
		}
		if got.Aliases[0] != "show" || got.Tags[0] != "projects" || got.RelatedActions[0] != "project.list" {
			t.Fatalf("clone normalized slices = aliases:%v tags:%v related:%v", got.Aliases, got.Tags, got.RelatedActions)
		}
		if got.Compatibility.ActionAliases[0].Alias != "show" || got.Compatibility.ParameterAliases[0].Alias != "project" {
			t.Fatalf("clone compatibility = %+v", got.Compatibility)
		}
		if got.ParameterGuidance["project_id"].CommonConfusions[0] != "namespace_id" {
			t.Fatalf("clone parameter guidance = %+v", got.ParameterGuidance)
		}
	}

	assertClonedSpec(t, clone)
	assertClonedSpec(t, clones[0])
}

// TestActionSpecValidate_CompatibilityPolicy verifies ActionSpecValidate when compatibility policy.
func TestActionSpecValidate_CompatibilityPolicy(t *testing.T) {
	spec := NewActionSpec("delete", ActionRoute{InputSchema: testActionSpecSchema("project_id")}, ActionSpecOptions{
		Compatibility: CompatibilityPolicy{
			ActionAliases:    []ActionAliasSpec{{Alias: "remove", Target: "delete", Source: "dynamic", Searchable: true, Deprecated: true, RemovalVersion: "v3.0.0", Reason: "Preserve old Dynamic phrasing."}},
			ParameterAliases: []ParameterAliasSpec{{Alias: "project", Target: "project_id", Source: "dynamic", Reason: "Map shorthand prompts to the canonical parameter."}},
		},
	})

	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
}

// TestActionSpecValidate_CompatibilityPolicyAcceptsNestedParameterAlias verifies nested schema paths can be used in parameter alias metadata.
func TestActionSpecValidate_CompatibilityPolicyAcceptsNestedParameterAlias(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"files": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"file_path": map[string]any{"type": "string"},
					},
				},
			},
		},
	}
	spec := NewActionSpec("project_create", ActionRoute{InputSchema: schema}, ActionSpecOptions{
		Compatibility: CompatibilityPolicy{
			ParameterAliases: []ParameterAliasSpec{{Alias: "files.file_name", Target: "files.file_path", Source: "dynamic", Reason: "Map legacy file names to file paths."}},
		},
	})

	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
}

// TestNewActionSpec_AppliesInputSchemaOverrides verifies ActionSpec schema
// overrides patch root, property, and nested array-item schemas defensively.
func TestNewActionSpec_AppliesInputSchemaOverrides(t *testing.T) {
	inputSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"mode": map[string]any{"type": "string"},
			"items": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"color": map[string]any{"type": "string"},
					},
				},
			},
		},
	}
	overrides := []InputSchemaOverride{
		SchemaAnyOfRequired("mode", "items"),
		SchemaPropertyOverride("mode", map[string]any{"enum": []string{"ADD", "REMOVE"}}),
		SchemaPropertyOverride("items", map[string]any{"minItems": 1}),
		SchemaPropertyOverride("items.color", map[string]any{"pattern": "^#[0-9A-Fa-f]{6}$"}),
	}

	spec := NewActionSpec("bulk_update", ActionRoute{InputSchema: inputSchema}, ActionSpecOptions{InputSchemaOverrides: overrides})
	overrides[1].Values["enum"] = []string{"changed"}

	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
	if got := spec.Route.InputSchema["anyOf"].([]any); len(got) != 2 {
		t.Fatalf("anyOf = %#v, want two branches", got)
	}
	mode := spec.Route.InputSchema["properties"].(map[string]any)["mode"].(map[string]any)
	modeEnum, ok := mode["enum"].([]string)
	if !ok {
		t.Fatalf("mode enum = %#v, want []string", mode["enum"])
	}
	if wantModeEnum := []string{"ADD", "REMOVE"}; !reflect.DeepEqual(modeEnum, wantModeEnum) {
		t.Fatalf("mode enum = %#v, want %#v", modeEnum, wantModeEnum)
	}
	items := spec.Route.InputSchema["properties"].(map[string]any)["items"].(map[string]any)
	if got := items["minItems"]; got != 1 {
		t.Fatalf("items minItems = %v, want 1", got)
	}
	color := items["items"].(map[string]any)["properties"].(map[string]any)["color"].(map[string]any)
	if got := color["pattern"]; got != "^#[0-9A-Fa-f]{6}$" {
		t.Fatalf("color pattern = %v, want hex pattern", got)
	}

	clone := CloneActionSpec(spec)
	spec.InputSchemaOverrides[1].Values["enum"] = []string{"mutated"}
	cloneEnum, ok := clone.InputSchemaOverrides[1].Values["enum"].([]string)
	if !ok {
		t.Fatalf("CloneActionSpec enum type = %T, want []string", clone.InputSchemaOverrides[1].Values["enum"])
	}
	if cloneEnum[0] != "ADD" {
		t.Fatalf("clone schema overrides share metadata, got %q", cloneEnum[0])
	}
}

// TestActionSpecValidate_RejectsInvalidInputSchemaOverride verifies schema
// overrides must target existing input properties.
func TestActionSpecValidate_RejectsInvalidInputSchemaOverride(t *testing.T) {
	spec := NewActionSpec("get", ActionRoute{InputSchema: testActionSpecSchema("project_id")}, ActionSpecOptions{
		InputSchemaOverrides: []InputSchemaOverride{SchemaPropertyOverride("missing", map[string]any{"type": "string"})},
	})

	if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), "unknown property path") {
		t.Fatalf("Validate() error = %v, want unknown property path", err)
	}
}

// TestSchemaAnyOfRequired_RejectsEmptyPropertyNames verifies anyOf schema
// requirements cannot be created from blank property names.
//
// The test builds an update action with an empty SchemaAnyOfRequired override and
// expects validation to reject it. This prevents generated input schemas from
// containing impossible required-property alternatives.
func TestSchemaAnyOfRequired_RejectsEmptyPropertyNames(t *testing.T) {
	spec := NewActionSpec("update", ActionRoute{InputSchema: testActionSpecSchema("name")}, ActionSpecOptions{
		InputSchemaOverrides: []InputSchemaOverride{SchemaAnyOfRequired(" ", "")},
	})

	if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), "empty input schema override") {
		t.Fatalf("Validate() error = %v, want empty override", err)
	}
}

// TestActionSpecValidate_RejectsInvalidCompatibilityPolicy covers ActionSpecValidate with table-driven subtests for rejects invalid compatibility policy.
func TestActionSpecValidate_RejectsInvalidCompatibilityPolicy(t *testing.T) {
	testCases := []struct {
		name string
		opts ActionSpecOptions
		want string
	}{
		{
			name: "action alias target mismatch",
			opts: ActionSpecOptions{Compatibility: CompatibilityPolicy{ActionAliases: []ActionAliasSpec{{Alias: "remove", Target: "archive", Source: "dynamic", Reason: "wrong action"}}}},
			want: "targets \"archive\"",
		},
		{
			name: "missing source",
			opts: ActionSpecOptions{Compatibility: CompatibilityPolicy{ActionAliases: []ActionAliasSpec{{Alias: "remove", Target: "delete", Reason: "missing source"}}}},
			want: "has no source",
		},
		{
			name: "deprecated alias without removal version",
			opts: ActionSpecOptions{Compatibility: CompatibilityPolicy{ActionAliases: []ActionAliasSpec{{Alias: "remove", Target: "delete", Source: "dynamic", Deprecated: true, Reason: "missing version"}}}},
			want: "has no removal version",
		},
		{
			name: "unknown parameter target",
			opts: ActionSpecOptions{Compatibility: CompatibilityPolicy{ParameterAliases: []ParameterAliasSpec{{Alias: "project", Target: "project", Source: "dynamic", Reason: "wrong parameter"}}}},
			want: "targets unknown parameter \"project\"",
		},
		{
			name: "parameter alias conflicting target",
			opts: ActionSpecOptions{Compatibility: CompatibilityPolicy{ParameterAliases: []ParameterAliasSpec{
				{Alias: "project", Target: "project_id", Source: "dynamic", Reason: "first target"},
				{Alias: "project", Target: "namespace_id", Source: "dynamic", Reason: "second target"},
			}}},
			want: "targets both \"project_id\" and \"namespace_id\"",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			spec := NewActionSpec("delete", ActionRoute{InputSchema: testActionSpecSchema("project_id", "namespace_id")}, tc.opts)
			err := spec.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() error = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestActionSpecValidate_RejectsMalformedCompatibilityAliases covers malformed
// action and parameter alias metadata that would otherwise produce ambiguous
// dynamic-tool compatibility mappings.
func TestActionSpecValidate_RejectsMalformedCompatibilityAliases(t *testing.T) {
	testCases := []struct {
		name string
		opts ActionSpecOptions
		want string
	}{
		{
			name: "action alias missing alias",
			opts: ActionSpecOptions{Compatibility: CompatibilityPolicy{ActionAliases: []ActionAliasSpec{{Target: "get", Source: "dynamic", Reason: "missing alias"}}}},
			want: "without alias",
		},
		{
			name: "action alias missing target",
			opts: ActionSpecOptions{Compatibility: CompatibilityPolicy{ActionAliases: []ActionAliasSpec{{Alias: "show", Source: "dynamic", Reason: "missing target"}}}},
			want: "has no target",
		},
		{
			name: "action alias missing reason",
			opts: ActionSpecOptions{Compatibility: CompatibilityPolicy{ActionAliases: []ActionAliasSpec{{Alias: "show", Target: "get", Source: "dynamic"}}}},
			want: "has no reason",
		},
		{
			name: "parameter alias missing alias",
			opts: ActionSpecOptions{Compatibility: CompatibilityPolicy{ParameterAliases: []ParameterAliasSpec{{Target: "project_id", Source: "dynamic", Reason: "missing alias"}}}},
			want: "without alias",
		},
		{
			name: "parameter alias missing target",
			opts: ActionSpecOptions{Compatibility: CompatibilityPolicy{ParameterAliases: []ParameterAliasSpec{{Alias: "project", Source: "dynamic", Reason: "missing target"}}}},
			want: "has no target",
		},
		{
			name: "parameter alias missing reason",
			opts: ActionSpecOptions{Compatibility: CompatibilityPolicy{ParameterAliases: []ParameterAliasSpec{{Alias: "project", Target: "project_id", Source: "dynamic"}}}},
			want: "has no reason",
		},
		{
			name: "deprecated parameter alias without removal version",
			opts: ActionSpecOptions{Compatibility: CompatibilityPolicy{ParameterAliases: []ParameterAliasSpec{{Alias: "project", Target: "project_id", Source: "dynamic", Deprecated: true, Reason: "missing version"}}}},
			want: "has no removal version",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			spec := NewActionSpec("get", ActionRoute{InputSchema: testActionSpecSchema("project_id")}, tc.opts)
			err := spec.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() error = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestActionSpecValidate_RejectsUnsupportedIndividualPolicies covers ActionSpecValidate with table-driven subtests for rejects unsupported individual policies.
func TestActionSpecValidate_RejectsUnsupportedIndividualPolicies(t *testing.T) {
	testCases := []struct {
		name string
		opts ActionSpecOptions
		want string
	}{
		{
			name: "content kind",
			opts: ActionSpecOptions{ContentKind: "summary"},
			want: "unsupported content kind",
		},
		{
			// The two kinds that only ever named the assistant default, which
			// no catalog action is served since the catalog derives a kind
			// for every one (issue 1168).
			name: "assistant content kind",
			opts: ActionSpecOptions{ContentKind: "assistant"},
			want: "unsupported content kind",
		},
		{
			name: "image content kind",
			opts: ActionSpecOptions{ContentKind: "image"},
			want: "unsupported content kind",
		},
		{
			name: "not found policy",
			opts: ActionSpecOptions{NotFoundPolicy: "custom_404"},
			want: "unsupported not-found policy",
		},
		{
			name: "embedded resource policy",
			opts: ActionSpecOptions{EmbeddedResourcePolicy: "sometimes"},
			want: "unsupported embedded resource policy",
		},
		{
			name: "an embedding policy with nothing to embed",
			opts: ActionSpecOptions{EmbeddedResourcePolicy: ActionSpecEmbeddedAlways},
			want: "but no embedded resource template",
		},
		{
			name: "rich result policy",
			opts: ActionSpecOptions{RichResultPolicy: "binary"},
			want: "unsupported rich result policy",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			spec := NewActionSpec("get", ActionRoute{}, tc.opts)
			err := spec.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() error = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestActionSpecValidate_AcceptsKnownIndividualPolicies verifies ActionSpecValidate accepts known individual policies.
func TestActionSpecValidate_AcceptsKnownIndividualPolicies(t *testing.T) {
	spec := NewActionSpec("get", ActionRoute{}, ActionSpecOptions{
		ContentKind:            ActionSpecContentDetail,
		NotFoundPolicy:         ActionSpecNotFoundPropagate,
		EmbeddedResourcePolicy: ActionSpecEmbeddedOptional,
		RichResultPolicy:       ActionSpecRichImage,
	})

	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
}

// TestNewActionSpec_SyncsOptionDestructiveToRoute verifies NewActionSpec syncs option destructive to route.
func TestNewActionSpec_SyncsOptionDestructiveToRoute(t *testing.T) {
	spec := NewActionSpec("delete", ActionRoute{}, ActionSpecOptions{Destructive: true})

	if !spec.Destructive || !spec.Route.Destructive {
		t.Fatalf("destructive flags = spec:%t route:%t, want both true", spec.Destructive, spec.Route.Destructive)
	}
	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

// TestStandardActionSpecConstructors verifies the convenience constructors set
// canonical read/create/update/delete behavior flags without dropping options.
func TestStandardActionSpecConstructors(t *testing.T) {
	tests := []struct {
		name            string
		spec            ActionSpec
		wantReadOnly    bool
		wantDestructive bool
		wantIdempotent  bool
	}{
		{name: "read", spec: NewReadActionSpec("list", ActionRoute{}, ActionSpecOptions{OwnerPackage: "example"}), wantReadOnly: true, wantIdempotent: true},
		{name: "create", spec: NewCreateActionSpec("create", ActionRoute{}, ActionSpecOptions{OwnerPackage: "example"})},
		{name: "update", spec: NewUpdateActionSpec("update", ActionRoute{}, ActionSpecOptions{OwnerPackage: "example"}), wantIdempotent: true},
		{name: "delete", spec: NewDeleteActionSpec("delete", ActionRoute{}, ActionSpecOptions{OwnerPackage: "example"}), wantDestructive: true, wantIdempotent: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.spec.ReadOnly != tt.wantReadOnly || tt.spec.Destructive != tt.wantDestructive || tt.spec.Route.Destructive != tt.wantDestructive || tt.spec.Idempotent != tt.wantIdempotent {
				t.Fatalf("flags = read:%t destructive:%t routeDestructive:%t idempotent:%t, want read:%t destructive:%t idempotent:%t", tt.spec.ReadOnly, tt.spec.Destructive, tt.spec.Route.Destructive, tt.spec.Idempotent, tt.wantReadOnly, tt.wantDestructive, tt.wantIdempotent)
			}
			if tt.spec.OwnerPackage != "example" {
				t.Fatalf("OwnerPackage = %q, want example", tt.spec.OwnerPackage)
			}
		})
	}
}

// TestActionSpecsToMapWithError_RejectsDuplicateNames verifies ActionSpecsToMapWithError rejects duplicate names.
func TestActionSpecsToMapWithError_RejectsDuplicateNames(t *testing.T) {
	route := ActionRoute{}
	specs := []ActionSpec{
		NewActionSpec("get", route, ActionSpecOptions{}),
		NewActionSpec("get", route, ActionSpecOptions{}),
	}

	_, err := ActionSpecsToMapWithError(specs)
	if err == nil || !strings.Contains(err.Error(), "duplicate action spec") {
		t.Fatalf("ActionSpecsToMapWithError() error = %v, want duplicate rejection", err)
	}
}

// TestActionSpecsToMapWithError_CollectsInvalidSpecError verifies map
// projection reports validation failures from otherwise named specs.
func TestActionSpecsToMapWithError_CollectsInvalidSpecError(t *testing.T) {
	spec := NewActionSpec("get", ActionRoute{}, ActionSpecOptions{ContentKind: "invalid"})
	_, err := ActionSpecsToMapWithError([]ActionSpec{spec})
	if err == nil || !strings.Contains(err.Error(), "unsupported content kind") {
		t.Fatalf("ActionSpecsToMapWithError() error = %v, want validation error", err)
	}
}

// TestActionSpecsToMap_ProjectsValidSpecsAndPanicsOnInvalid verifies ActionSpecsToMap projects valid specs and panics on invalid.
func TestActionSpecsToMap_ProjectsValidSpecsAndPanicsOnInvalid(t *testing.T) {
	valid := NewActionSpec("get", ActionRoute{InputSchema: testActionSpecSchema("project_id")}, ActionSpecOptions{ReadOnly: true})
	routes := ActionSpecsToMap([]ActionSpec{valid})
	if _, ok := routes["get"]; !ok {
		t.Fatal("ActionSpecsToMap() missing get route")
	}

	defer func() {
		if recover() == nil {
			t.Fatal("ActionSpecsToMap() did not panic for invalid spec")
		}
	}()
	_ = ActionSpecsToMap([]ActionSpec{{Name: ""}})
}

// TestActionSpecsToMapWithError_RejectsAliasMatchingCanonicalActionName verifies ActionSpecsToMapWithError rejects alias matching canonical action name.
func TestActionSpecsToMapWithError_RejectsAliasMatchingCanonicalActionName(t *testing.T) {
	specs := []ActionSpec{
		NewActionSpec("list", ActionRoute{}, ActionSpecOptions{Aliases: []string{"show"}}),
		NewActionSpec("show", ActionRoute{}, ActionSpecOptions{}),
	}

	_, err := ActionSpecsToMapWithError(specs)
	if err == nil || !strings.Contains(err.Error(), "duplicates canonical action name") {
		t.Fatalf("ActionSpecsToMapWithError() error = %v, want alias/canonical action collision", err)
	}
}

// TestActionRouteFluentMetadata_FlowsToActionSpec verifies ActionRouteFluentMetadata flows to action spec.
func TestActionRouteFluentMetadata_FlowsToActionSpec(t *testing.T) {
	guidance := map[string]ParameterGuidance{
		"project_id": {SemanticRole: "scope_project", CommonConfusions: []string{"route confusion"}},
	}
	route := ActionRoute{InputSchema: map[string]any{
		"type":       "object",
		"properties": map[string]any{"project_id": map[string]any{"type": "string"}},
	}}.
		WithParameterGuidance(guidance).
		WithAliases(" Project Search ", "project search").
		WithTags(" Project ", "project").
		WithUsage(" Use when searching projects. ").
		WithRelatedActions(" Project.Get ")

	guidance["project_id"] = ParameterGuidance{SemanticRole: "changed"}
	spec := NewActionSpec("list", route, ActionSpecOptions{})
	route.Aliases[0] = "changed"
	route.Tags[0] = "changed"
	route.RelatedActions[0] = "changed"
	route.ParameterGuidance["project_id"] = ParameterGuidance{SemanticRole: "changed"}

	if len(spec.Aliases) != 1 || spec.Aliases[0] != "project search" {
		t.Fatalf("aliases = %+v, want route aliases", spec.Aliases)
	}
	if len(spec.Tags) != 1 || spec.Tags[0] != "project" {
		t.Fatalf("tags = %+v, want route tags", spec.Tags)
	}
	if spec.Usage != "Use when searching projects." {
		t.Fatalf("Usage = %q, want trimmed route usage", spec.Usage)
	}
	if len(spec.RelatedActions) != 1 || spec.RelatedActions[0] != "project.get" {
		t.Fatalf("RelatedActions = %+v, want route related action", spec.RelatedActions)
	}
	// WithParameterGuidance copies the map it is given, so the edit to the
	// caller's map after the fact does not reach the route; the route's own
	// map is then shared with the spec, so the edit through the route does.
	if got := spec.Route.ParameterGuidance["project_id"].SemanticRole; got != "changed" {
		t.Fatalf("route guidance semantic role = %q, want the route's guidance shared with the spec", got)
	}
}

// TestActionSpecsToMapWithError_MergesGuidanceWithoutOverwritingRouteFields verifies ActionSpecsToMapWithError when merges guidance without overwriting route fields.
func TestActionSpecsToMapWithError_MergesGuidanceWithoutOverwritingRouteFields(t *testing.T) {
	route := ActionRoute{
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"project_id": map[string]any{"type": "string"},
			},
		},
		ParameterGuidance: map[string]ParameterGuidance{
			"project_id": {SemanticRole: "route_scope", CommonConfusions: []string{"route confusion"}},
		},
	}
	spec := NewActionSpec("remove", route, ActionSpecOptions{
		ParameterGuidance: map[string]ParameterGuidance{
			"project_id": {SemanticRole: "spec_scope", ValueSource: "prompt", ExampleBinding: "project `my/project`", CommonConfusions: []string{"spec confusion"}},
		},
	})

	routes, err := ActionSpecsToMapWithError([]ActionSpec{spec})
	if err != nil {
		t.Fatalf("ActionSpecsToMapWithError() error = %v", err)
	}
	guidance := routes["remove"].ParameterGuidance["project_id"]
	if guidance.SemanticRole != "route_scope" || guidance.ValueSource != "prompt" || guidance.ExampleBinding != "project `my/project`" {
		t.Fatalf("guidance = %+v, want route precedence plus spec fill-ins", guidance)
	}
	if len(guidance.CommonConfusions) != 2 || guidance.CommonConfusions[0] != "route confusion" || guidance.CommonConfusions[1] != "spec confusion" {
		t.Fatalf("CommonConfusions = %+v, want route then spec", guidance.CommonConfusions)
	}
}

// TestActionSpecsToMapWithError_ProjectsActionMetadata verifies non-guidance
// catalog metadata remains available to meta-tool routes.
func TestActionSpecsToMapWithError_ProjectsActionMetadata(t *testing.T) {
	route := ActionRoute{
		Aliases:        []string{"route alias"},
		Tags:           []string{"route"},
		Usage:          "route usage",
		RelatedActions: []string{"route.get"},
	}
	spec := NewActionSpec("settings_get", route, ActionSpecOptions{
		Aliases:        []string{"instance settings"},
		Tags:           []string{"settings"},
		Usage:          "Read current GitLab application settings.",
		RelatedActions: []string{"metadata.get"},
	})

	routes, err := ActionSpecsToMapWithError([]ActionSpec{spec})
	if err != nil {
		t.Fatalf("ActionSpecsToMapWithError() error = %v", err)
	}
	got := routes["settings_get"]
	if got.Usage != "Read current GitLab application settings." {
		t.Fatalf("Usage = %q, want spec usage", got.Usage)
	}
	if len(got.Aliases) != 2 || got.Aliases[0] != "route alias" || got.Aliases[1] != "instance settings" {
		t.Fatalf("Aliases = %+v, want merged route and spec aliases", got.Aliases)
	}
	if len(got.Tags) != 2 || got.Tags[0] != "route" || got.Tags[1] != "settings" {
		t.Fatalf("Tags = %+v, want merged route and spec tags", got.Tags)
	}
	if len(got.RelatedActions) != 2 || got.RelatedActions[0] != "route.get" || got.RelatedActions[1] != "metadata.get" {
		t.Fatalf("RelatedActions = %+v, want merged route and spec related actions", got.RelatedActions)
	}
}

// TestActionSpecsToMapWithError_DeduplicatesCommonConfusions verifies ActionSpecsToMapWithError deduplicates common confusions.
func TestActionSpecsToMapWithError_DeduplicatesCommonConfusions(t *testing.T) {
	route := ActionRoute{
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"project_id": map[string]any{"type": "string"}},
		},
		ParameterGuidance: map[string]ParameterGuidance{
			"project_id": {CommonConfusions: []string{"do not use target_project_id", "do not use target_project_id"}},
		},
	}
	spec := NewActionSpec("remove", route, ActionSpecOptions{
		ParameterGuidance: map[string]ParameterGuidance{
			"project_id": {CommonConfusions: []string{"do not use target_project_id", "do not use source_project_id"}},
		},
	})

	routes, err := ActionSpecsToMapWithError([]ActionSpec{spec})
	if err != nil {
		t.Fatalf("ActionSpecsToMapWithError() error = %v", err)
	}
	confusions := routes["remove"].ParameterGuidance["project_id"].CommonConfusions
	if len(confusions) != 2 || confusions[0] != "do not use target_project_id" || confusions[1] != "do not use source_project_id" {
		t.Fatalf("CommonConfusions = %+v, want deduplicated route then spec values", confusions)
	}
}

// TestActionSpecsToMapWithError_AllowsNilRouteSchemasWithoutGuidance verifies ActionSpecsToMapWithError allows nil route schemas without guidance.
func TestActionSpecsToMapWithError_AllowsNilRouteSchemasWithoutGuidance(t *testing.T) {
	spec := NewActionSpec("current", ActionRoute{}, ActionSpecOptions{Tags: []string{"Read"}})

	routes, err := ActionSpecsToMapWithError([]ActionSpec{spec})
	if err != nil {
		t.Fatalf("ActionSpecsToMapWithError() error = %v", err)
	}
	if routes["current"].InputSchema != nil || routes["current"].OutputSchema != nil {
		t.Fatalf("route schemas = %+v / %+v, want nil schemas", routes["current"].InputSchema, routes["current"].OutputSchema)
	}
}

// TestActionSpecValidate_RejectsUnknownGuidanceParameter verifies ActionSpecValidate rejects unknown guidance parameter.
func TestActionSpecValidate_RejectsUnknownGuidanceParameter(t *testing.T) {
	route := ActionRoute{InputSchema: map[string]any{
		"type":       "object",
		"properties": map[string]any{"project_id": map[string]any{"type": "string"}},
	}}
	spec := NewActionSpec("get", route, ActionSpecOptions{
		ParameterGuidance: map[string]ParameterGuidance{"missing": {SemanticRole: "missing_param"}},
	})

	if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), "unknown parameter") {
		t.Fatalf("Validate() error = %v, want unknown parameter rejection", err)
	}
}

// TestActionSpecValidate_RejectsGuidanceWithoutInputSchema verifies ActionSpecValidate rejects guidance without input schema.
func TestActionSpecValidate_RejectsGuidanceWithoutInputSchema(t *testing.T) {
	spec := NewActionSpec("get", ActionRoute{}, ActionSpecOptions{
		ParameterGuidance: map[string]ParameterGuidance{"project_id": {SemanticRole: "scope_project"}},
	})

	if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), "without an input schema") {
		t.Fatalf("Validate() error = %v, want missing schema rejection", err)
	}
}

// TestActionSpecValidate_RejectsEmptyName verifies ActionSpecValidate rejects empty name.
func TestActionSpecValidate_RejectsEmptyName(t *testing.T) {
	if err := (ActionSpec{}).Validate(); err == nil || !strings.Contains(err.Error(), "name is required") {
		t.Fatalf("Validate() error = %v, want missing name rejection", err)
	}
}

// TestActionSpecValidate_RejectsReadOnlyDestructive verifies ActionSpecValidate rejects read only destructive.
func TestActionSpecValidate_RejectsReadOnlyDestructive(t *testing.T) {
	spec := NewActionSpec("delete", ActionRoute{Destructive: true}, ActionSpecOptions{ReadOnly: true, Destructive: true})

	if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), "read-only and destructive") {
		t.Fatalf("Validate() error = %v, want read-only destructive rejection", err)
	}
}

// TestActionSpecValidate_EnterpriseBuildOnly_NamesNoTier verifies that a spec
// of the Enterprise Edition build alone names no tier and no GitLab.com beside
// it, which both imply that build already, and that NewActionSpec and the options a spec is
// rebuilt from carry the mark.
func TestActionSpecValidate_EnterpriseBuildOnly_NamesNoTier(t *testing.T) {
	paid := NewActionSpec("collect", ActionRoute{}, ActionSpecOptions{EnterpriseBuildOnly: true, Edition: "premium"})
	if err := paid.Validate(); err == nil || !strings.Contains(err.Error(), "cannot be Enterprise-build-only and need the premium tier") {
		t.Errorf("Validate() error = %v, want the mark refused beside a paid tier", err)
	}
	dotcom := NewActionSpec("collect", ActionRoute{}, ActionSpecOptions{EnterpriseBuildOnly: true, GitLabDotComOnly: true})
	if err := dotcom.Validate(); err == nil || !strings.Contains(err.Error(), "cannot be Enterprise-build-only and GitLab.com-only") {
		t.Errorf("Validate() error = %v, want the mark refused beside GitLab.com's", err)
	}
	marked := NewActionSpec("collect", ActionRoute{}, ActionSpecOptions{EnterpriseBuildOnly: true})
	if err := marked.Validate(); err != nil {
		t.Errorf("Validate() of a marked Free spec = %v, want nil", err)
	}
	if !marked.EnterpriseBuildOnly || !actionSpecOptionsFromSpec(marked).EnterpriseBuildOnly {
		t.Error("the mark is lost where a spec is built or rebuilt")
	}
}

// TestActionSpecValidate_RejectsBothInstanceClasses verifies that a spec
// declaring itself both GitLab.com-only and self-managed-only, which no
// catalog would ever serve, is refused, and that NewActionSpec and the
// options a spec is rebuilt from carry SelfManagedOnly alone. A spec of
// one class only, GitLab.com's, still validates.
func TestActionSpecValidate_RejectsBothInstanceClasses(t *testing.T) {
	both := NewActionSpec("exclude", ActionRoute{}, ActionSpecOptions{GitLabDotComOnly: true, SelfManagedOnly: true})
	if err := both.Validate(); err == nil || !strings.Contains(err.Error(), "cannot be GitLab.com-only and self-managed-only") {
		t.Fatalf("Validate() error = %v, want the two instance classes refused", err)
	}

	dotCom := NewActionSpec("exclude", ActionRoute{}, ActionSpecOptions{GitLabDotComOnly: true})
	if err := dotCom.Validate(); err != nil {
		t.Errorf("Validate() of a GitLab.com-only spec = %v, want nil", err)
	}

	selfManaged := NewActionSpec("exclude", ActionRoute{}, ActionSpecOptions{SelfManagedOnly: true})
	if !selfManaged.SelfManagedOnly || selfManaged.GitLabDotComOnly {
		t.Fatalf("NewActionSpec() = SelfManagedOnly %v, GitLabDotComOnly %v, want true, false", selfManaged.SelfManagedOnly, selfManaged.GitLabDotComOnly)
	}
	if opts := actionSpecOptionsFromSpec(selfManaged); !opts.SelfManagedOnly || opts.GitLabDotComOnly {
		t.Errorf("actionSpecOptionsFromSpec() = SelfManagedOnly %v, GitLabDotComOnly %v, want true, false", opts.SelfManagedOnly, opts.GitLabDotComOnly)
	}
}

// TestActionSpecValidate_RejectsConflictingAliases covers ActionSpecValidate with table-driven subtests for rejects conflicting aliases.
func TestActionSpecValidate_RejectsConflictingAliases(t *testing.T) {
	testCases := []struct {
		name string
		spec ActionSpec
		want string
	}{
		{
			name: "alias duplicates action name",
			spec: NewActionSpec("list", ActionRoute{}, ActionSpecOptions{Aliases: []string{"list"}}),
			want: "duplicates its action name",
		},
		{
			name: "alias also related action",
			spec: NewActionSpec("list", ActionRoute{}, ActionSpecOptions{Aliases: []string{"project.get"}, RelatedActions: []string{"project.get"}}),
			want: "also appears in related actions",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.spec.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

// TestActionSpecValidate_RejectsDestructiveMismatch verifies ActionSpecValidate rejects destructive mismatch.
func TestActionSpecValidate_RejectsDestructiveMismatch(t *testing.T) {
	spec := ActionSpec{Name: "delete", Route: ActionRoute{Destructive: true}}

	if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), "destructive flag") {
		t.Fatalf("Validate() error = %v, want destructive mismatch rejection", err)
	}
}

// TestActionSpecValidate_RejectsNonNormalizedTags verifies ActionSpecValidate rejects non normalized tags.
func TestActionSpecValidate_RejectsNonNormalizedTags(t *testing.T) {
	spec := ActionSpec{Name: "list", Tags: []string{"Needs Cleanup"}}

	if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), "non-normalized tag") {
		t.Fatalf("Validate() error = %v, want non-normalized tag rejection", err)
	}
}

// TestActionSpecValidate_RejectsATagWrongOnEitherCount verifies that each half
// of the tag rule refuses on its own: a tag that is not the lowercase trimmed
// form of itself, and a tag carrying whitespace.
//
// "Needs Cleanup" above is wrong on both counts at once, so it cannot tell the
// two halves apart. Each case here is wrong on exactly one. Both shapes matter
// because the dynamic surface matches a tag literally against a normalized
// query, so either would be a tag no search can reach.
func TestActionSpecValidate_RejectsATagWrongOnEitherCount(t *testing.T) {
	for _, tc := range []struct {
		name string
		tag  string
	}{
		{name: "uppercase but no whitespace", tag: "Projects"},
		{name: "whitespace but already lowercase", tag: "needs cleanup"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := ActionSpec{Name: "list", Tags: []string{tc.tag}}

			err := spec.Validate()
			if err == nil || !strings.Contains(err.Error(), "non-normalized tag") {
				t.Fatalf("Validate() with tag %q error = %v, want it rejected as non-normalized", tc.tag, err)
			}
		})
	}
}

// TestValidateActionSpecAliasesAgainstNames_AliasEqualsCanonical verifies the
// early-continue branch when an alias matches the spec's own canonical name
// (after normalization). The function must not flag self-referential aliases,
// but must still surface collisions with canonical names of other specs.
func TestValidateActionSpecAliasesAgainstNames_AliasEqualsCanonical(t *testing.T) {
	spec := ActionSpec{Name: "LIST", Aliases: []string{"list", "show"}}
	canonicalNames := map[string]struct{}{"show": {}}

	// "list" alias matches canonicalName → skipped; "show" alias is in
	// canonicalNames → error returned for the second alias.
	if err := validateActionSpecAliasesAgainstNames(spec, canonicalNames); err == nil ||
		!strings.Contains(err.Error(), "duplicates canonical action name") {
		t.Fatalf("validateActionSpecAliasesAgainstNames() = %v, want canonical-name collision for 'show'", err)
	}
}

// TestValidateActionSpecAliasesAgainstNames_NoCollision verifies the function
// returns nil when none of the aliases collide with known canonical names.
func TestValidateActionSpecAliasesAgainstNames_NoCollision(t *testing.T) {
	spec := ActionSpec{Name: "list", Aliases: []string{"show", "fetch"}}
	canonicalNames := map[string]struct{}{"get": {}}

	if err := validateActionSpecAliasesAgainstNames(spec, canonicalNames); err != nil {
		t.Fatalf("validateActionSpecAliasesAgainstNames() = %v, want nil", err)
	}
}

// TestValidateActionAliasSpecs_DuplicateAliasSameTarget verifies the
// duplicate-alias-with-same-target branch of validateActionAliasSpecs is
// silently accepted (the seen map is keyed on alias name, target is canonical).
func TestValidateActionAliasSpecs_DuplicateAliasSameTarget(t *testing.T) {
	aliases := []ActionAliasSpec{
		{Alias: "old", Target: "delete", Source: "dynamic", Reason: "first target"},
		{Alias: "old", Target: "delete", Source: "dynamic", Reason: "second same target"},
	}
	if err := validateActionAliasSpecs("delete", aliases); err != nil {
		t.Fatalf("validateActionAliasSpecs(same targets) error = %v, want nil", err)
	}
}

// TestValidateActionAliasSpecs_NoSourceAndNoReason covers the empty Source
// and empty Reason validation branches for action aliases.
func TestValidateActionAliasSpecs_NoSourceAndNoReason(t *testing.T) {
	tests := []struct {
		name    string
		aliases []ActionAliasSpec
		want    string
	}{
		{
			name:    "no source",
			aliases: []ActionAliasSpec{{Alias: "old", Target: "delete", Reason: "r"}},
			want:    "has no source",
		},
		{
			name:    "no reason",
			aliases: []ActionAliasSpec{{Alias: "old", Target: "delete", Source: "dynamic"}},
			want:    "has no reason",
		},
		{
			name:    "deprecated without removal version",
			aliases: []ActionAliasSpec{{Alias: "old", Target: "delete", Source: "dynamic", Deprecated: true, Reason: "r"}},
			want:    "has no removal version",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := validateActionAliasSpecs("delete", tt.aliases); err == nil ||
				!strings.Contains(err.Error(), tt.want) {
				t.Fatalf("validateActionAliasSpecs() = %v, want %q", err, tt.want)
			}
		})
	}
}

// TestValidateParameterAliasSpecs_DuplicateAliasSameTarget verifies the
// duplicate-alias-with-same-target branch is accepted, and that the conflicting
// target branch returns the expected error.
func TestValidateParameterAliasSpecs_DuplicateAliasSameTarget(t *testing.T) {
	schema := testActionSpecSchema("project_id", "namespace_id")
	sameTarget := []ParameterAliasSpec{
		{Alias: "p", Target: "project_id", Source: "dynamic", Reason: "first"},
		{Alias: "p", Target: "project_id", Source: "dynamic", Reason: "second"},
	}
	if err := validateParameterAliasSpecs("get", schema, sameTarget); err != nil {
		t.Fatalf("validateParameterAliasSpecs(same targets) error = %v, want nil", err)
	}
	conflicting := []ParameterAliasSpec{
		{Alias: "p", Target: "project_id", Source: "dynamic", Reason: "first"},
		{Alias: "p", Target: "namespace_id", Source: "dynamic", Reason: "second"},
	}
	if err := validateParameterAliasSpecs("get", schema, conflicting); err == nil ||
		!strings.Contains(err.Error(), "targets both") {
		t.Fatalf("validateParameterAliasSpecs(conflicting) = %v, want both-targets error", err)
	}
}

// TestValidateParameterAliasSpecs_NoSource covers the "no source" branch of
// validateParameterAliasSpecs that the public API tests do not exercise.
func TestValidateParameterAliasSpecs_NoSource(t *testing.T) {
	schema := testActionSpecSchema("project_id")
	aliases := []ParameterAliasSpec{{Alias: "p", Target: "project_id", Reason: "r"}}
	if err := validateParameterAliasSpecs("get", schema, aliases); err == nil ||
		!strings.Contains(err.Error(), "has no source") {
		t.Fatalf("validateParameterAliasSpecs() = %v, want 'has no source' error", err)
	}
}

// TestValidateParameterAliasSpecs_DeprecatedWithRemovalVersion_IsAccepted
// verifies a deprecated parameter alias that names the version it goes away
// in passes, the other half of the refusal of one that names none.
func TestValidateParameterAliasSpecs_DeprecatedWithRemovalVersion_IsAccepted(t *testing.T) {
	schema := testActionSpecSchema("project_id")
	aliases := []ParameterAliasSpec{{
		Alias: "p", Target: "project_id", Source: "dynamic", Reason: "r",
		Deprecated: true, RemovalVersion: "4.0.0",
	}}
	if err := validateParameterAliasSpecs("get", schema, aliases); err != nil {
		t.Fatalf("validateParameterAliasSpecs() = %v, want nil", err)
	}
}

// TestIsScopeSuggestiveParameterName_EveryName verifies every name the scope
// heuristic lists is recognized, the six generic ones in any case and the
// seven identifier ones as spelled, and that another name is not.
func TestIsScopeSuggestiveParameterName_EveryName(t *testing.T) {
	for _, name := range []string{
		"ref", "branch", "tag", "sha", "path", "iid", "BRANCH",
		"project_id", "group_id", "user_id", "instance_id", "namespace_id", "milestone_id", "epic_id",
	} {
		t.Run(name, func(t *testing.T) {
			if !isScopeSuggestiveParameterName(name) {
				t.Errorf("isScopeSuggestiveParameterName(%q) = false, want true", name)
			}
		})
	}
	for _, name := range []string{"title", "PROJECT_ID"} {
		t.Run(name, func(t *testing.T) {
			if isScopeSuggestiveParameterName(name) {
				t.Errorf("isScopeSuggestiveParameterName(%q) = true, want false", name)
			}
		})
	}
}

// TestMergeActionSpecGuidance_KeepsWhatTheRouteAlreadySays verifies the spec's
// guidance fills only what the route's own guidance leaves empty: a role, a
// value source and an example binding the route states are kept, and the
// confusions of both are merged.
func TestMergeActionSpecGuidance_KeepsWhatTheRouteAlreadySays(t *testing.T) {
	route := map[string]ParameterGuidance{"p": {
		SemanticRole: "route role", ValueSource: "route source", ExampleBinding: "route example",
		CommonConfusions: []string{"a"},
	}}
	spec := map[string]ParameterGuidance{"p": {
		SemanticRole: "spec role", ValueSource: "spec source", ExampleBinding: "spec example",
		CommonConfusions: []string{"b"},
	}}
	got := mergeActionSpecGuidance(route, spec)["p"]
	if got.SemanticRole != "route role" || got.ValueSource != "route source" || got.ExampleBinding != "route example" {
		t.Errorf("merged = %+v, want the route's role, source and example kept", got)
	}
	if !reflect.DeepEqual(got.CommonConfusions, []string{"a", "b"}) {
		t.Errorf("CommonConfusions = %#v, want both merged", got.CommonConfusions)
	}
}

// TestSchemaHasPropertyPath covers the direct helper: empty path, top-level
// match, missing top-level, and nested match.
func TestSchemaHasPropertyPath(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"project_id": map[string]any{"type": "string"},
			"items": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"file_path": map[string]any{"type": "string"},
					},
				},
			},
			"owner": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{"type": "string"},
				},
			},
		},
	}

	tests := []struct {
		name string
		path string
		want bool
	}{
		{"empty path", "", false},
		{"whitespace path", "  ", false},
		{"top level match", "project_id", true},
		{"nested match", "items.file_path", true},
		{"nested object match", "owner.name", true},
		{"missing top level", "missing", false},
		{"missing nested", "items.missing", false},
		{"no properties", "x", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := schemaHasPropertyPath(schema, tt.path); got != tt.want {
				t.Errorf("schemaHasPropertyPath(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

// TestSchemaHasPropertyPathFrom_NoProperties exercises the "no properties key"
// defensive branch in the recursive resolver.
func TestSchemaHasPropertyPathFrom_NoProperties(t *testing.T) {
	schema := map[string]any{"type": "object"} // no "properties"
	if schemaHasPropertyPathFrom(schema, schema, []string{"x"}) {
		t.Error("schemaHasPropertyPathFrom(no properties) = true, want false")
	}
}

// TestResolveSchemaRef covers all branches of the $ref resolver: missing ref,
// unsupported prefix, missing $defs, missing definition, and successful
// resolution.
func TestResolveSchemaRef(t *testing.T) {
	tests := []struct {
		name string
		root map[string]any
		sch  map[string]any
		want map[string]any
	}{
		{
			name: "no ref returns schema unchanged",
			root: map[string]any{},
			sch:  map[string]any{"type": "string"},
			want: map[string]any{"type": "string"},
		},
		{
			name: "unsupported ref prefix returns schema unchanged",
			root: map[string]any{},
			sch:  map[string]any{"$ref": "#/components/schemas/Foo"},
			want: map[string]any{"$ref": "#/components/schemas/Foo"},
		},
		{
			// A $ref that is not a string reads as the empty string, which
			// carries no "#/$defs/" prefix, so the resolver hands the schema
			// back rather than looking a definition up under a key it invented.
			name: "non-string ref returns schema unchanged",
			root: map[string]any{"$defs": map[string]any{"Foo": map[string]any{"type": "integer"}}},
			sch:  map[string]any{"$ref": 42},
			want: map[string]any{"$ref": 42},
		},
		{
			name: "missing $defs returns schema unchanged",
			root: map[string]any{},
			sch:  map[string]any{"$ref": "#/$defs/Foo"},
			want: map[string]any{"$ref": "#/$defs/Foo"},
		},
		{
			name: "missing definition returns schema unchanged",
			root: map[string]any{"$defs": map[string]any{}},
			sch:  map[string]any{"$ref": "#/$defs/Foo"},
			want: map[string]any{"$ref": "#/$defs/Foo"},
		},
		{
			name: "successful $ref resolution",
			root: map[string]any{
				"$defs": map[string]any{
					"Foo": map[string]any{"type": "integer"},
				},
			},
			sch:  map[string]any{"$ref": "#/$defs/Foo"},
			want: map[string]any{"type": "integer"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveSchemaRef(tt.root, tt.sch)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("resolveSchemaRef() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestValidateInputSchemaOverrides_NoInputSchema covers the branch in
// validateInputSchemaOverrides that rejects overrides when the spec has no
// input schema at all.
func TestValidateInputSchemaOverrides_NoInputSchema(t *testing.T) {
	spec := ActionSpec{
		Name: "no-schema",
		InputSchemaOverrides: []InputSchemaOverride{
			SchemaPropertyOverride("foo", map[string]any{"type": "string"}),
		},
	}
	if err := validateInputSchemaOverrides(spec); err == nil ||
		!strings.Contains(err.Error(), "without an input schema") {
		t.Fatalf("validateInputSchemaOverrides() = %v, want missing-schema error", err)
	}
}

// TestSchemaOverrideTargetFrom_NoProperties covers the "no properties" branch
// of the recursive schema resolver used by input schema overrides.
func TestSchemaOverrideTargetFrom_NoProperties(t *testing.T) {
	root := map[string]any{"type": "object"} // no "properties"
	if got := schemaOverrideTargetFrom(root, root, []string{"foo"}); got != nil {
		t.Errorf("schemaOverrideTargetFrom(no properties) = %v, want nil", got)
	}
}

// TestSchemaOverrideTargetFrom_EmptyParts covers the defensive early-return
// when the recursive resolver is invoked with an empty parts slice.
func TestSchemaOverrideTargetFrom_EmptyParts(t *testing.T) {
	root := map[string]any{"type": "object"}
	if got := schemaOverrideTargetFrom(root, root, nil); got != nil {
		t.Errorf("schemaOverrideTargetFrom(nil parts) = %v, want nil", got)
	}
	if got := schemaOverrideTargetFrom(root, root, []string{}); got != nil {
		t.Errorf("schemaOverrideTargetFrom(empty parts) = %v, want nil", got)
	}
}

// TestSchemaOverrideTargetFrom_NilChildProperty covers the defensive guard
// when the resolved child map is nil but the parts slice still has more
// entries. This is exercised by storing a typed-nil map under the property
// name so the type assertion succeeds but the resulting value is nil.
func TestSchemaOverrideTargetFrom_NilChildProperty(t *testing.T) {
	var nilMap map[string]any
	root := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"child": nilMap, // typed-nil map
		},
	}
	if got := schemaOverrideTargetFrom(root, root, []string{"child", "nested"}); got != nil {
		t.Errorf("schemaOverrideTargetFrom(nil child) = %v, want nil", got)
	}
}

// TestSchemaHasPropertyPathFrom_EmptyParts covers the defensive early-return
// when the recursive resolver is invoked with an empty parts slice.
func TestSchemaHasPropertyPathFrom_EmptyParts(t *testing.T) {
	root := map[string]any{"type": "object"}
	if schemaHasPropertyPathFrom(root, root, nil) {
		t.Error("schemaHasPropertyPathFrom(nil parts) = true, want false")
	}
	if schemaHasPropertyPathFrom(root, root, []string{}) {
		t.Error("schemaHasPropertyPathFrom(empty parts) = true, want false")
	}
}

// TestSchemaHasPropertyPathFrom_NilChildProperty covers the defensive guard
// when the resolved child map is nil but the parts slice still has more
// entries.
func TestSchemaHasPropertyPathFrom_NilChildProperty(t *testing.T) {
	var nilMap map[string]any
	root := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"child": nilMap, // typed-nil map
		},
	}
	if schemaHasPropertyPathFrom(root, root, []string{"child", "nested"}) {
		t.Error("schemaHasPropertyPathFrom(nil child) = true, want false")
	}
}

// TestFillScopeParameterGuidanceSingle_AddsDefaultsForScopeParams pins the
// helper used by the central tier filter: every scope-suggestive parameter
// present in the schema gets a default guidance entry, and any pre-existing
// guidance whose key was removed from the schema (e.g. by tier pruning) is
// dropped so validation cannot fail with "guidance for unknown parameter".
func TestFillScopeParameterGuidanceSingle_AddsDefaultsForScopeParams(t *testing.T) {
	cases := []struct {
		name        string
		schemaProps map[string]any
		existing    map[string]ParameterGuidance
		wantRoles   map[string]string
		mustDrop    []string
	}{
		{
			name: "adds scope_project for project_id",
			schemaProps: map[string]any{
				"project_id": map[string]any{"type": "string"},
				"title":      map[string]any{"type": "string"},
			},
			existing:  nil,
			wantRoles: map[string]string{"project_id": "scope_project"},
		},
		{
			name: "preserves explicit guidance and adds missing scope entries",
			schemaProps: map[string]any{
				"project_id": map[string]any{"type": "string"},
				"group_id":   map[string]any{"type": "string"},
				"ref":        map[string]any{"type": "string"},
			},
			existing: map[string]ParameterGuidance{
				"project_id": {SemanticRole: "custom_role"},
			},
			wantRoles: map[string]string{
				"project_id": "custom_role",
				"group_id":   "scope_group",
				"ref":        "branch_or_tag",
			},
		},
		{
			name: "drops stale guidance for params missing from schema",
			schemaProps: map[string]any{
				"project_id": map[string]any{"type": "string"},
			},
			existing: map[string]ParameterGuidance{
				"epic_id": {SemanticRole: "stale"},
			},
			wantRoles: map[string]string{"project_id": "scope_project"},
			mustDrop:  []string{"epic_id"},
		},
		{
			name: "ignores non-scope-suggestive parameters",
			schemaProps: map[string]any{
				"name":  map[string]any{"type": "string"},
				"color": map[string]any{"type": "string"},
			},
			existing:  nil,
			wantRoles: map[string]string{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := ActionSpec{
				Route: ActionRoute{
					InputSchema: map[string]any{
						"type":       "object",
						"properties": tc.schemaProps,
					},
				},
				ParameterGuidance: tc.existing,
			}
			out := FillScopeParameterGuidanceSingle(spec)
			for _, key := range tc.mustDrop {
				if _, ok := out.ParameterGuidance[key]; ok {
					t.Errorf("guidance entry %q should have been dropped", key)
				}
			}
			for key, role := range tc.wantRoles {
				got, ok := out.ParameterGuidance[key]
				if !ok {
					t.Errorf("missing guidance for %q", key)
					continue
				}
				if got.SemanticRole != role {
					t.Errorf("guidance[%q].SemanticRole = %q, want %q", key, got.SemanticRole, role)
				}
			}
		})
	}
}

// TestFillScopeParameterGuidance_AcceptsEmptyInput makes sure the slice
// form short-circuits on nil/empty input instead of panicking.
func TestFillScopeParameterGuidance_AcceptsEmptyInput(t *testing.T) {
	if got := FillScopeParameterGuidance(nil); got != nil {
		t.Errorf("FillScopeParameterGuidance(nil) = %v, want nil", got)
	}
	if got := FillScopeParameterGuidance([]ActionSpec{}); len(got) != 0 {
		t.Errorf("FillScopeParameterGuidance([]) = %v, want empty", got)
	}
}

// TestApplyCanonicalParamEnums verifies the central injection of GitLab-universal
// input enums: a string "sort"/"visibility" property without an enum receives the
// canonical value set; a property that already declares an enum is left untouched
// (per-action overrides win); non-string and unrelated properties are ignored.
func TestApplyCanonicalParamEnums(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{
		"sort":         map[string]any{"type": "string", "description": "Sort direction (asc, desc)"},
		"visibility":   map[string]any{"type": "string", "description": "Project visibility"},
		"order_by":     map[string]any{"type": "string", "description": "Column to order by"},
		"sort_already": map[string]any{"type": "string"},
	}}
	// Pre-set an explicit enum on a "sort"-typed prop to confirm it is preserved.
	props := schema["properties"].(map[string]any)
	props["sort_custom"] = map[string]any{"type": "string", "enum": []any{"x", "y"}}

	applyCanonicalParamEnums(schema)

	sortEnum, _ := props["sort"].(map[string]any)["enum"].([]any)
	if len(sortEnum) != 2 || sortEnum[0] != "asc" || sortEnum[1] != "desc" {
		t.Errorf("sort enum = %v, want [asc desc]", props["sort"].(map[string]any)["enum"])
	}
	visEnum, _ := props["visibility"].(map[string]any)["enum"].([]any)
	if len(visEnum) != 3 {
		t.Errorf("visibility enum = %v, want 3 values", props["visibility"].(map[string]any)["enum"])
	}
	if _, has := props["order_by"].(map[string]any)["enum"]; has {
		t.Error("order_by must NOT receive a canonical enum (resource-specific)")
	}
	if got := props["sort_custom"].(map[string]any)["enum"].([]any); len(got) != 2 || got[0] != "x" {
		t.Errorf("pre-existing enum must be preserved, got %v", got)
	}
}

// TestApplyCanonicalParamFormats verifies the central injection of GitLab date
// formats: a string created_after/due_date without a format receives date-time /
// date respectively; a property that already declares a format is left untouched;
// non-string and unrelated properties are ignored.
func TestApplyCanonicalParamFormats(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{
		"created_after": map[string]any{"type": "string", "description": "ISO 8601"},
		"due_date":      map[string]any{"type": "string"},
		"title":         map[string]any{"type": "string"},
		"expires_at":    map[string]any{"type": "string", "format": "date"}, // pre-set, must be kept
	}}
	props := schema["properties"].(map[string]any)
	applyCanonicalParamFormats(schema)
	if props["created_after"].(map[string]any)["format"] != "date-time" {
		t.Errorf("created_after format = %v, want date-time", props["created_after"].(map[string]any)["format"])
	}
	if props["due_date"].(map[string]any)["format"] != "date" {
		t.Errorf("due_date format = %v, want date", props["due_date"].(map[string]any)["format"])
	}
	if _, has := props["title"].(map[string]any)["format"]; has {
		t.Error("title must not receive a format")
	}
	if props["expires_at"].(map[string]any)["format"] != "date" {
		t.Error("pre-existing expires_at format must be preserved")
	}
}

// TestFilterOverridesForSchema verifies that overrides whose property path no
// longer resolves against the (tier-pruned) schema are dropped, while overrides
// for present properties and root-level (empty path) overrides are kept — so a
// tier-pruned ultimate-only field's override does not fail catalog validation.
func TestFilterOverridesForSchema(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{
		"state": map[string]any{"type": "string"},
	}}
	overrides := []InputSchemaOverride{
		{PropertyPath: "state", Values: map[string]any{"enum": []any{"opened", "closed"}}},
		{PropertyPath: "health_status", Values: map[string]any{"enum": []any{"onTrack"}}}, // pruned
		{PropertyPath: "", Values: map[string]any{"anyOf": []any{}}},                      // root, always kept
	}
	got := FilterOverridesForSchema(schema, overrides)
	if len(got) != 2 {
		t.Fatalf("FilterOverridesForSchema kept %d overrides, want 2 (state + root)", len(got))
	}
	for _, ov := range got {
		if ov.PropertyPath == "health_status" {
			t.Error("override for tier-pruned health_status must be dropped")
		}
	}
}

// TestApplyCanonicalParamEnums_NilAndMalformed verifies the injector is a no-op
// for a nil schema, a schema without a properties map, and non-map property
// entries, never panicking.
func TestApplyCanonicalParamEnums_NilAndMalformed(t *testing.T) {
	applyCanonicalParamEnums(nil)
	applyCanonicalParamEnums(map[string]any{})
	applyCanonicalParamEnums(map[string]any{"properties": "not-a-map"})
	applyCanonicalParamEnums(map[string]any{"properties": map[string]any{"sort": "not-a-map"}})
}

// TestSchemaEnumOverride verifies the enum-only override helper builds an
// override targeting the given property path with an []any enum of the supplied
// string values.
func TestSchemaEnumOverride(t *testing.T) {
	ov := SchemaEnumOverride("scope", "created_by_me", "assigned_to_me", "all")
	if ov.PropertyPath != "scope" {
		t.Fatalf("PropertyPath = %q, want scope", ov.PropertyPath)
	}
	enum, ok := ov.Values["enum"].([]any)
	if !ok {
		t.Fatalf("enum not []any: %T", ov.Values["enum"])
	}
	want := []any{"created_by_me", "assigned_to_me", "all"}
	if !reflect.DeepEqual(enum, want) {
		t.Errorf("enum = %v, want %v", enum, want)
	}
}

// TestSchemaFormatOverride verifies the format helper sets the JSON Schema
// format key for the targeted property path.
func TestSchemaFormatOverride(t *testing.T) {
	ov := SchemaFormatOverride("expires_at", "date")
	if ov.PropertyPath != "expires_at" {
		t.Fatalf("PropertyPath = %q, want expires_at", ov.PropertyPath)
	}
	if ov.Values["format"] != "date" {
		t.Errorf("format = %v, want date", ov.Values["format"])
	}
}

// TestApplyCanonicalParamRanges verifies per_page gets [1,100] bounds and page
// gets a minimum of 1, that existing bounds and non-integer/absent props are
// left untouched, and that nil/malformed schemas do not panic.
func TestApplyCanonicalParamRanges(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{
		"per_page": map[string]any{"type": "integer"},
		"page":     map[string]any{"type": "integer", "minimum": 5},
		"name":     map[string]any{"type": "string"},
	}}
	applyCanonicalParamRanges(schema)
	props := schema["properties"].(map[string]any)
	pp := props["per_page"].(map[string]any)
	if pp["minimum"] != 1 || pp["maximum"] != 100 {
		t.Errorf("per_page bounds = min %v max %v, want 1/100", pp["minimum"], pp["maximum"])
	}
	if got := props["page"].(map[string]any)["minimum"]; got != 5 {
		t.Errorf("existing page minimum overwritten: %v", got)
	}
	if _, has := props["name"].(map[string]any)["minimum"]; has {
		t.Errorf("minimum added to string prop")
	}
	applyCanonicalParamRanges(nil)
	applyCanonicalParamRanges(map[string]any{"properties": "nope"})
}

// TestFillScopeParameterGuidance_NonEmptySpecs_AddsDefaults verifies that
// [FillScopeParameterGuidance] iterates a non-empty spec slice and adds the
// default guidance entry for a scope-suggestive input schema parameter that
// lacks explicit guidance.
func TestFillScopeParameterGuidance_NonEmptySpecs_AddsDefaults(t *testing.T) {
	specs := []ActionSpec{{
		Name: "list",
		Route: ActionRoute{
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id": map[string]any{"type": "string"},
				},
			},
		},
	}}

	out := FillScopeParameterGuidance(specs)
	if len(out) != 1 {
		t.Fatalf("FillScopeParameterGuidance() returned %d specs, want 1", len(out))
	}
	guidance, ok := out[0].ParameterGuidance["project_id"]
	if !ok {
		t.Fatal("FillScopeParameterGuidance() did not add project_id guidance")
	}
	if guidance.SemanticRole != "scope_project" {
		t.Errorf("project_id SemanticRole = %q, want %q", guidance.SemanticRole, "scope_project")
	}
}

// TestDefaultScopeParameterGuidance_KnownNames_ReturnsGuidance verifies that
// defaultScopeParameterGuidance returns a populated entry (semantic role and
// value source) for every scope-suggestive parameter name, so the discovery
// auditor's missing_parameter_guidance check is satisfied for all of them.
func TestDefaultScopeParameterGuidance_KnownNames_ReturnsGuidance(t *testing.T) {
	tests := []struct {
		name string
		role string
	}{
		{name: "project_id", role: "scope_project"},
		{name: "group_id", role: "scope_group"},
		{name: "user_id", role: "scope_user"},
		{name: "instance_id", role: "scope_instance"},
		{name: "namespace_id", role: "scope_namespace"},
		{name: "milestone_id", role: "milestone_id"},
		{name: "epic_id", role: "epic_id"},
		{name: "ref", role: "branch_or_tag"},
		{name: "branch", role: "branch_name"},
		{name: "tag", role: "tag_name"},
		{name: "sha", role: "commit_sha"},
		{name: "path", role: "path_component"},
		{name: "iid", role: "scope_iid"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := defaultScopeParameterGuidance(tc.name, nil)
			if got.SemanticRole != tc.role {
				t.Errorf("defaultScopeParameterGuidance(%q).SemanticRole = %q, want %q", tc.name, got.SemanticRole, tc.role)
			}
			if got.ValueSource == "" {
				t.Errorf("defaultScopeParameterGuidance(%q).ValueSource is empty", tc.name)
			}
		})
	}
}

// TestDefaultScopeParameterGuidance_SHA_AsksForTheFullCommitSHA verifies
// that the default guidance of a sha param asks for the full commit SHA and
// never offers an abbreviated one. GitLab compares the value as stored: the
// pipeline filters query where(sha:) (Ci::Pipeline.for_sha at v19.7.0-ee)
// and the merge request checks compare it with the head SHA, so a short SHA
// answers an empty page or a 409 where the guidance used to promise a match.
func TestDefaultScopeParameterGuidance_SHA_AsksForTheFullCommitSHA(t *testing.T) {
	got := defaultScopeParameterGuidance("sha", nil).ValueSource
	for _, want := range []string{"Full commit SHA", "40 hex characters", "64 in a SHA-256 repository", "short SHA can match nothing"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("sha ValueSource = %q, want it to contain %q", got, want)
			}
		})
	}
	if strings.Contains(got, "or short") {
		t.Errorf("sha ValueSource = %q offers a short SHA, which GitLab's exact match never finds", got)
	}
}

// TestDefaultScopeParameterGuidance_IntegerScope_AsksForTheNumericID verifies
// that a project_id or group_id the schema declares as an integer, alone or
// beside null, is guided to its numeric ID and never offered a URL-encoded
// path it cannot decode, while one that also takes a string, as StringOrInt
// does, or declares no type keeps the path guidance.
func TestDefaultScopeParameterGuidance_IntegerScope_AsksForTheNumericID(t *testing.T) {
	cases := []struct {
		name, param string
		kind        any
		numeric     bool
	}{
		{name: "project integer", param: "project_id", kind: "integer", numeric: true},
		{name: "project integer or null", param: "project_id", kind: []any{"integer", "null"}, numeric: true},
		{name: "project integer as string list", param: "project_id", kind: []string{"integer"}, numeric: true},
		{name: "group integer", param: "group_id", kind: "integer", numeric: true},
		{name: "project string or integer", param: "project_id", kind: []any{"string", "integer"}},
		{name: "group string or integer", param: "group_id", kind: []string{"string", "integer"}},
		{name: "project string", param: "project_id", kind: "string"},
		{name: "project null only", param: "project_id", kind: []any{"null"}},
		{name: "project no type", param: "project_id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prop := map[string]any{}
			if tc.kind != nil {
				prop["type"] = tc.kind
			}
			got := defaultScopeParameterGuidance(tc.param, map[string]any{tc.param: prop})
			takesPath := strings.Contains(got.ValueSource, "or URL-encoded path")
			asksNumeric := strings.HasPrefix(got.ValueSource, "Numeric ") && strings.Contains(got.ValueSource, "does not take a URL-encoded path") && !strings.Contains(got.ValueSource, ";")
			if tc.numeric && (!asksNumeric || takesPath || !strings.HasSuffix(got.ExampleBinding, ":42")) {
				t.Errorf("guidance = %+v, want the numeric ID asked for and no path offered", got)
			}
			if !tc.numeric && (!takesPath || asksNumeric) {
				t.Errorf("guidance = %+v, want the ID or path guidance", got)
			}
		})
	}
}

// TestDefaultScopeParameterGuidance_UnknownName_ReturnsZero verifies the
// fall-through branch: names outside the scope-suggestive set yield the zero
// ParameterGuidance so callers never attach fabricated guidance.
func TestDefaultScopeParameterGuidance_UnknownName_ReturnsZero(t *testing.T) {
	got := defaultScopeParameterGuidance("definitely_not_a_scope_param", nil)
	if !reflect.DeepEqual(got, ParameterGuidance{}) {
		t.Errorf("defaultScopeParameterGuidance(unknown) = %+v, want zero value", got)
	}
}

// TestFillScopeParameterGuidanceSingle_Ref_NamesShaOnlyWhereTheActionTakesIt
// verifies the confusion the default ref guidance warns of: it sends the
// caller to sha, so it is given to an action that takes sha beside ref and
// left out of one that does not, which would refuse sha as an unknown field.
func TestFillScopeParameterGuidanceSingle_Ref_NamesShaOnlyWhereTheActionTakesIt(t *testing.T) {
	cases := []struct {
		name  string
		props map[string]any
		want  []string
	}{
		{name: "ref beside sha", props: map[string]any{"ref": map[string]any{}, "sha": map[string]any{}}, want: []string{"Use \"sha\" for an exact commit hash, not \"ref\"."}},
		{name: "ref alone", props: map[string]any{"ref": map[string]any{}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := ActionSpec{Route: ActionRoute{InputSchema: map[string]any{"type": "object", "properties": tc.props}}}
			got := FillScopeParameterGuidanceSingle(spec).ParameterGuidance["ref"]
			if got.SemanticRole != "branch_or_tag" || !slices.Equal(got.CommonConfusions, tc.want) {
				t.Errorf("ref guidance = %+v, want role branch_or_tag and confusions %q", got, tc.want)
			}
		})
	}
}

// TestInputSchemaOverridesKey_NamesTheOverrides verifies the part of the
// spec transform name that comes from the overrides: none is empty, a set is
// its JSON, an items override says so in its name and no other does, and a
// set the encoder refuses has no name at all.
func TestInputSchemaOverridesKey_NamesTheOverrides(t *testing.T) {
	t.Parallel()

	if got, nameable := inputSchemaOverridesKey(nil); got != "" || !nameable {
		t.Errorf("inputSchemaOverridesKey(nil) = %q, %t; want an empty name", got, nameable)
	}
	overrides := []InputSchemaOverride{{PropertyPath: "state", Values: map[string]any{"enum": []any{"opened"}}}}
	if got, nameable := inputSchemaOverridesKey(overrides); got != `[{"PropertyPath":"state","Values":{"enum":["opened"]}}]` || !nameable {
		t.Errorf("inputSchemaOverridesKey(overrides) = %q, %t", got, nameable)
	}
	onItems := []InputSchemaOverride{SchemaItemsOverride("rules", map[string]any{"minProperties": 1})}
	if got, nameable := inputSchemaOverridesKey(onItems); got != `[{"PropertyPath":"rules","Items":true,"Values":{"minProperties":1}}]` || !nameable {
		t.Errorf("inputSchemaOverridesKey(items override) = %q, %t", got, nameable)
	}
	if got, nameable := inputSchemaOverridesKey(unencodableOverrides()); nameable || got != "" {
		t.Errorf("inputSchemaOverridesKey(unencodable) = %q, %t; want no name", got, nameable)
	}
}

// TestSpecInputSchema_UnencodableOverridesDerivePrivately verifies the one
// set of overrides that cannot be named: the schema is derived on every call
// and nothing is written into a memo that outlives the overrides it came
// from. Naming such a set by the address of its slice, which is what this
// replaced, would hand the next slice at that address this one's schema.
func TestSpecInputSchema_UnencodableOverridesDerivePrivately(t *testing.T) {
	t.Parallel()

	schema := map[string]any{
		"type":       "object",
		"properties": map[string]any{"state": map[string]any{"type": "string"}},
	}
	ShareSchema(schema)

	overrides := unencodableOverrides()
	first := specInputSchema(schema, overrides)
	second := specInputSchema(schema, overrides)
	if sameMap(first, second) {
		t.Fatal("unencodable overrides shared one derived schema, want a private one per call")
	}
	if SchemaShared(first) {
		t.Error("a schema derived under no name was registered as shared")
	}
	if _, ok := first["properties"].(map[string]any)["state"]; !ok {
		t.Errorf("derived schema = %#v, want the input's properties", first)
	}
}

// unencodableOverrides returns overrides the JSON encoder refuses, which is
// what makes them unnameable. Unreachable from a real action spec, whose
// override values are JSON Schema fragments.
func unencodableOverrides() []InputSchemaOverride {
	return []InputSchemaOverride{{Values: map[string]any{"fn": func() {}}}}
}

// TestNewActionSpec_SharedInputSchemaDerivesOnce verifies specs built over a
// shared schema share one derived schema, that cloning such a spec keeps it,
// and that the shared input itself is never changed.
func TestNewActionSpec_SharedInputSchemaDerivesOnce(t *testing.T) {
	t.Parallel()

	schema := map[string]any{
		"type":       "object",
		"properties": map[string]any{"project_id": map[string]any{"type": "string"}, "state": map[string]any{"type": "string"}},
	}
	ShareSchema(schema)
	first := NewReadActionSpec("list", ActionRoute{InputSchema: schema}, ActionSpecOptions{})
	second := NewReadActionSpec("list", ActionRoute{InputSchema: schema}, ActionSpecOptions{})
	if !sameMap(first.Route.InputSchema, second.Route.InputSchema) {
		t.Fatal("two specs over one shared schema derived two schemas, want one")
	}
	if sameMap(first.Route.InputSchema, schema) {
		t.Fatal("the derived schema is the shared input itself, want a derived copy")
	}
	if clone := CloneActionSpec(first); !sameMap(clone.Route.InputSchema, first.Route.InputSchema) {
		t.Fatal("cloning a spec over a shared schema derived again, want the same schema")
	}
	if _, enriched := schema["properties"].(map[string]any)["state"].(map[string]any)["enum"]; enriched {
		t.Fatal("the shared input schema was given the canonical enum in place")
	}
	overridden := NewReadActionSpec("list", ActionRoute{InputSchema: schema}, ActionSpecOptions{
		InputSchemaOverrides: []InputSchemaOverride{{PropertyPath: "state", Values: map[string]any{"description": "overridden"}}},
	})
	if sameMap(overridden.Route.InputSchema, first.Route.InputSchema) {
		t.Fatal("a spec with overrides shared the schema of one without")
	}
}

// kindTextOutput is a read whose result is one block of text, the shape of a
// job trace or a raw file.
type kindTextOutput struct {
	HintableOutput
	Content string `json:"content"`
}

// TestResolveContentKind_WhatTheActionDoes_DecidesTheKind verifies the rule
// every catalog action's annotation comes from: a declaration is kept as it
// is, a write is a mutation whatever it answers with, a read is a list when
// its output is a collection envelope or publishes a pagination block, and
// any other read is a detail, a text blob included (issue 1168).
func TestResolveContentKind_WhatTheActionDoes_DecidesTheKind(t *testing.T) {
	t.Parallel()

	route := func(outputType reflect.Type) ActionRoute { return ActionRoute{OutputType: outputType} }
	cases := []struct {
		name string
		spec ActionSpec
		want string
	}{
		{
			name: "a declaration wins over the derivation",
			spec: ActionSpec{ReadOnly: true, ContentKind: ActionSpecContentList, Route: route(reflect.TypeFor[shapeObjectOutput]())},
			want: ActionSpecContentList,
		},
		{
			name: "a declaration is read trimmed",
			spec: ActionSpec{ContentKind: "  detail ", Route: route(reflect.TypeFor[shapeListOutput]())},
			want: ActionSpecContentDetail,
		},
		{
			name: "a blank declaration is no declaration",
			spec: ActionSpec{ReadOnly: true, ContentKind: "   ", Route: route(reflect.TypeFor[shapeListOutput]())},
			want: ActionSpecContentList,
		},
		{
			name: "a write answering with a list is a mutation",
			spec: ActionSpec{Route: route(reflect.TypeFor[shapePaginatedListOutput]())},
			want: ActionSpecContentMutate,
		},
		{
			name: "a write answering with nothing typed is a mutation",
			spec: ActionSpec{Destructive: true},
			want: ActionSpecContentMutate,
		},
		{
			name: "a read answering with a collection envelope is a list",
			spec: ActionSpec{ReadOnly: true, Route: route(reflect.TypeFor[shapeListOutput]())},
			want: ActionSpecContentList,
		},
		{
			name: "a read answering with a page beside something of its own is a list",
			spec: ActionSpec{ReadOnly: true, Route: route(reflect.TypeFor[*shapePagedObjectOutput]())},
			want: ActionSpecContentList,
		},
		{
			name: "a read answering with one object is a detail",
			spec: ActionSpec{ReadOnly: true, Route: route(reflect.TypeFor[shapeObjectOutput]())},
			want: ActionSpecContentDetail,
		},
		{
			name: "a read answering with a text blob is a detail",
			spec: ActionSpec{ReadOnly: true, Route: route(reflect.TypeFor[kindTextOutput]())},
			want: ActionSpecContentDetail,
		},
		{
			name: "a read with no output type is a detail",
			spec: ActionSpec{ReadOnly: true},
			want: ActionSpecContentDetail,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			if got := ResolveContentKind(testCase.spec); got != testCase.want {
				t.Errorf("ResolveContentKind() = %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestNewAdditiveActionSpec_IsNotIdempotent verifies the additive constructor
// leaves idempotentHint false whatever the caller passed.
func TestNewAdditiveActionSpec_IsNotIdempotent(t *testing.T) {
	t.Parallel()

	spec := NewAdditiveActionSpec("add_spent_time", ActionRoute{InputSchema: testActionSpecSchema("project_id")}, ActionSpecOptions{Idempotent: true})
	if spec.Idempotent || spec.ReadOnly || spec.Destructive {
		t.Errorf("NewAdditiveActionSpec() = idempotent %t, read-only %t, destructive %t; want none", spec.Idempotent, spec.ReadOnly, spec.Destructive)
	}
}
