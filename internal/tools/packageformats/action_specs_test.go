// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go covers what the package format specs publish beyond
// their routes, the numeric project ID the NuGet project actions offer as
// their example among it, and what every one of them does alike before it
// sends anything: it refuses each input its schema requires when that one is
// missing, and it ends with a context that has ended.
package packageformats

import (
	"context"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// requiredInputs are the inputs an action's schema requires.
func requiredInputs(spec toolutil.ActionSpec) []string {
	required, _ := spec.Route.InputSchema["required"].([]string)
	return required
}

// takesNumber reports whether an action's schema takes field as a number and
// nothing else, as it does an ID that names no path.
func takesNumber(spec toolutil.ActionSpec, field string) bool {
	properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
	property, _ := properties[field].(map[string]any)
	return property["type"] == "integer"
}

// missingForms are the arguments of a call that gives an action every input
// its schema requires but field, for each way field can be missing: left out,
// the zero of its type and, for a text, a space.
func missingForms(spec toolutil.ActionSpec, field string) map[string]map[string]any {
	given := map[string]any{}
	for _, name := range requiredInputs(spec) {
		given[name] = "1"
		if takesNumber(spec, name) {
			given[name] = 1
		}
	}
	delete(given, field)
	with := func(value any) map[string]any {
		params := maps.Clone(given)
		params[field] = value
		return params
	}
	if takesNumber(spec, field) {
		return map[string]map[string]any{"left out": given, "zero": with(0)}
	}
	return map[string]map[string]any{"left out": given, "empty": with(""), "a space": with(" ")}
}

// TestActionSpecs_ARequiredInputMissing_IsRefusedByName holds every action to
// its own schema: with every other input given, each input the schema
// requires is refused by its name, and before any request, in every form
// missingForms names. The refusal is the handler's, which is what a surface
// that does not validate arguments against the schema relies on.
func TestActionSpecs_ARequiredInputMissing_IsRefusedByName(t *testing.T) {
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		t.Run(spec.Name, func(t *testing.T) {
			required := requiredInputs(spec)
			if len(required) == 0 && spec.Name != nameInstanceConanPing {
				t.Error("the schema requires no input, and only the instance's ping takes none")
			}
			for _, field := range required {
				for form, params := range missingForms(spec, field) {
					t.Run(field+"/"+form, func(t *testing.T) {
						_, err := spec.Route.Handler(t.Context(), params)
						if err == nil || !strings.Contains(err.Error(), ": "+field+" is required") {
							t.Fatalf("error = %v, want one saying that %s is required", err, field)
						}
					})
				}
			}
		})
	}
}

// TestActionSpecs_AnEndedContext_StopsBeforeTheInputIsRead holds every action
// to the end of its context: called with no input at all, it answers with the
// context's own error and not with a refusal of the input or of a request.
func TestActionSpecs_AnEndedContext_StopsBeforeTheInputIsRead(t *testing.T) {
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		t.Run(spec.Name, func(t *testing.T) {
			_, err := spec.Route.Handler(ended, map[string]any{})
			if err == nil || err.Error() != context.Canceled.Error() {
				t.Fatalf("error = %v, want %v and nothing around it", err, context.Canceled)
			}
		})
	}
}

// TestActionSpecs_ConanFileName_PublishesTheFilesGitLabServes holds the six
// Conan downloads to the file names their routes take, the recipe's and the
// package's on each.
func TestActionSpecs_ConanFileName_PublishesTheFilesGitLabServes(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	want := map[string][]string{}
	for _, action := range []string{nameConanRecipe, nameConanPackage, nameInstanceConanRecipe, nameInstanceConanPackage, nameConanV2Recipe, nameConanV2Package} {
		want[action+".file_name"] = []string{
			"conanfile.py", "conanmanifest.txt", "conan_sources.tgz", "conan_export.tgz", "conaninfo.txt", "conan_package.tgz",
		}
	}
	testutil.AssertInputEnums(t, schemas, want)
}

// TestActionSpecs_NugetProjectID_OffersANumericExample holds every project
// NuGet action's project_id to a numeric example, which numericProject
// accepts, and every other action that takes a project_id to none: the type
// alone made find's example a path, which the NuGet routes refuse before any
// request.
func TestActionSpecs_NugetProjectID_OffersANumericExample(t *testing.T) {
	specs := ActionSpecs(testutil.NewTestClient(t, http.NotFoundHandler()))
	offered := 0
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
			projectID, takesProject := properties[fieldProjectID].(map[string]any)
			examples, hasExamples := projectID["examples"]
			switch {
			case numericProjectActions[spec.Name]:
				if !reflect.DeepEqual(examples, []any{numericProjectExample}) {
					t.Errorf("project_id examples = %v, want [%d]", examples, numericProjectExample)
				}
			case takesProject && hasExamples:
				t.Errorf("project_id examples = %v, want none on an action that takes a path", examples)
			}
		})
		if numericProjectActions[spec.Name] {
			offered++
		}
	}
	if offered != len(numericProjectActions) {
		t.Errorf("%d specs offer the numeric example, want the %d declared", offered, len(numericProjectActions))
	}
}
