// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// evaluate_cache_test.go covers the evaluation of cached packages: the body
// it sends, the answer it maps, the refusals before any request, the hints of
// GitLab's refusals, the flags its 404 names, its context and its Markdown.
package dependencyfirewall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// evaluateCacheRouteWant is where the evaluation is sent for project g/p.
const evaluateCacheRouteWant = "/api/v4/projects/g%2Fp/dependency_firewall/evaluate_cache"

// lodash is the one package most cases evaluate.
var lodash = CachedPackage{Ecosystem: "npm", Name: "lodash", Version: "4.17.21"}

// TestCacheFeatureFlag_NamesTheFlagGitLabChecks pins the flag to the literal
// GitLab checks, for the reason its twin on [FeatureFlag] gives.
func TestCacheFeatureFlag_NamesTheFlagGitLabChecks(t *testing.T) {
	if CacheFeatureFlag != "dependency_firewall_cache_evaluation" {
		t.Errorf("CacheFeatureFlag = %q, want dependency_firewall_cache_evaluation", CacheFeatureFlag)
	}
}

// TestEvaluateCache_SendsEachPackageOnceAndReadsTheVerdict holds the request
// to its route and body, the repeated and untidy coordinates folded into one,
// and the answer to its three fields, an absent findings list as an empty one.
func TestEvaluateCache_SendsEachPackageOnceAndReadsTheVerdict(t *testing.T) {
	finding := CachedPackageFinding{Ecosystem: "npm", Name: "lodash", Version: "4.17.21", Outcome: "blocked", Reason: "Package 'lodash' violates 'deny-mit' policy"}
	tests := []struct {
		name, answer string
		want         EvaluateCacheOutput
	}{
		{
			name:   "a blocked package",
			answer: `{"outcome":"blocked","evaluated":2,"findings":[{"ecosystem":"npm","name":"lodash","version":"4.17.21","outcome":"blocked","reason":"Package 'lodash' violates 'deny-mit' policy"}]}`,
			want:   EvaluateCacheOutput{Outcome: "blocked", Evaluated: 2, Findings: []CachedPackageFinding{finding}},
		},
		{
			name:   "nothing matched",
			answer: `{"outcome":"allowed","evaluated":2}`,
			want:   EvaluateCacheOutput{Outcome: "allowed", Evaluated: 2, Findings: []CachedPackageFinding{}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var method, path string
			var sent map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				method, path = r.Method, r.URL.EscapedPath()
				if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
					t.Errorf("decoding the body: %v", err)
				}
				testutil.RespondJSON(w, http.StatusOK, tt.answer)
			}))
			out, err := EvaluateCache(t.Context(), client, EvaluateCacheInput{ProjectID: "g/p", Packages: []CachedPackage{
				{Ecosystem: " NPM ", Name: " lodash ", Version: "4.17.21"},
				lodash,
				{Ecosystem: "maven", Name: "com.example:lib", Version: "1.0"},
			}})
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if method != http.MethodPost || path != evaluateCacheRouteWant {
				t.Errorf("sent %s %s, want POST %s", method, path, evaluateCacheRouteWant)
			}
			want := map[string]any{"packages": []any{
				map[string]any{"ecosystem": "npm", "name": "lodash", "version": "4.17.21"},
				map[string]any{"ecosystem": "maven", "name": "com.example:lib", "version": "1.0"},
			}}
			if !reflect.DeepEqual(sent, want) {
				t.Errorf("body = %v, want %v", sent, want)
			}
			if !reflect.DeepEqual(out, tt.want) {
				t.Errorf("answer = %+v, want %+v", out, tt.want)
			}
		})
	}
}

// cachedPackageRange returns n distinct packages.
func cachedPackageRange(n int) []CachedPackage {
	packages := make([]CachedPackage, n)
	for i := range packages {
		packages[i] = CachedPackage{Ecosystem: "npm", Name: "p", Version: fmt.Sprintf("1.0.%d", i)}
	}
	return packages
}

// TestEvaluateCache_InvalidInput_SendsNothing holds each call GitLab would
// refuse to a refusal that names the entry, sent nowhere.
func TestEvaluateCache_InvalidInput_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	tests := []struct {
		name  string
		input EvaluateCacheInput
		want  string
	}{
		{"no project", EvaluateCacheInput{Packages: []CachedPackage{lodash}}, "project_id"},
		{"no package", EvaluateCacheInput{ProjectID: "g/p"}, "packages"},
		{"unknown ecosystem", EvaluateCacheInput{ProjectID: "g/p", Packages: []CachedPackage{lodash, {Ecosystem: "apt", Name: "x", Version: "1"}}}, "packages[1].ecosystem"},
		{"blank name", EvaluateCacheInput{ProjectID: "g/p", Packages: []CachedPackage{{Ecosystem: "npm", Version: "1"}}}, "packages[0].name"},
		{"blank version", EvaluateCacheInput{ProjectID: "g/p", Packages: []CachedPackage{{Ecosystem: "npm", Name: "x"}}}, "packages[0].version"},
		{"a thousand and one", EvaluateCacheInput{ProjectID: "g/p", Packages: cachedPackageRange(maxCachedPackages + 1)}, "at most 1000 distinct packages, got 1001"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := EvaluateCache(t.Context(), client, tt.input); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to name %q", err, tt.want)
			}
		})
	}
	t.Run("an ended context", func(t *testing.T) {
		_, err := EvaluateCache(testutil.CancelledCtx(t), client, EvaluateCacheInput{ProjectID: "g/p", Packages: []CachedPackage{lodash}})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	})
}

// TestEvaluateCache_AThousandPackages_AreSent holds the limit to the last
// count GitLab accepts.
func TestEvaluateCache_AThousandPackages_AreSent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"outcome":"allowed","evaluated":1000,"findings":[]}`)
	}))
	out, err := EvaluateCache(t.Context(), client, EvaluateCacheInput{ProjectID: "g/p", Packages: cachedPackageRange(maxCachedPackages)})
	if err != nil || out.Evaluated != maxCachedPackages {
		t.Errorf("EvaluateCache = %+v, %v, want the verdict on 1000 packages", out, err)
	}
}

// TestEvaluateCache_Refusals_CarryTheHintsOfTheEvaluation holds GitLab's
// refusals to the hints the evaluation of one package gives them.
func TestEvaluateCache_Refusals_CarryTheHintsOfTheEvaluation(t *testing.T) {
	for status, want := range map[int]string{
		http.StatusUnprocessableEntity: notEnforcedHint,
		http.StatusServiceUnavailable:  evaluationFailedHint,
		http.StatusForbidden:           forbiddenHint,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, status, `{"message":"refused"}`)
			}))
			_, err := EvaluateCache(t.Context(), client, EvaluateCacheInput{ProjectID: "g/p", Packages: []CachedPackage{lodash}})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want the hint %q", err, want)
			}
		})
	}
}

// TestEvaluateCache_RequestThatCannotBeBuilt_ReturnsTheError holds the
// evaluation to the failure that refuses its request before it is sent.
func TestEvaluateCache_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := EvaluateCache(t.Context(), client, EvaluateCacheInput{ProjectID: "5", Packages: []CachedPackage{lodash}})
	refused.AssertOnly(t, err, http.MethodPost, "/api/v4/projects/5/dependency_firewall/evaluate_cache")
}

// TestEvaluateCache_CarriesTheHandlersContext proves the request carries the
// caller's context.
func TestEvaluateCache_CarriesTheHandlersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	if _, err := EvaluateCache(ctx, client, EvaluateCacheInput{ProjectID: "g/p", Packages: []CachedPackage{lodash}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestActionSpecs_EvaluateCache_NotFoundNamesBothFlags runs the action
// through its route against a 404 and holds the card to the project and the
// two flags, then the spec to a read of a Premium instance whose ecosystem
// takes the documented values alone.
func TestActionSpecs_EvaluateCache_NotFoundNamesBothFlags(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	spec := ActionSpecs(client)[2]
	if "project."+spec.Name != ActionEvaluateCache || !spec.ReadOnly || spec.Edition != "premium" {
		t.Errorf("spec = %s, read-only %t, edition %s, want a Premium read named %s", spec.Name, spec.ReadOnly, spec.Edition, ActionEvaluateCache)
	}
	result, err := spec.Route.Handler(t.Context(), map[string]any{
		"project_id": "g/p", "packages": []any{map[string]any{"ecosystem": "npm", "name": "lodash", "version": "1"}},
	})
	if err != nil {
		t.Fatalf("error = %v, want the not-found card", err)
	}
	card := toolutil.MarkdownForResult(result)
	if card == nil || !card.IsError {
		t.Fatalf("MarkdownForResult = %#v, want an error result", card)
	}
	text := resultText(t, card.Content)
	for _, want := range []string{"project g/p", FeatureFlag, CacheFeatureFlag, "19.7"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(text, want) {
				t.Errorf("card lacks %q:\n%s", want, text)
			}
		})
	}
	schema, err := json.Marshal(spec.Route.InputSchema)
	if err != nil || !strings.Contains(string(schema), `"enum":["cargo"`) {
		t.Errorf("schema = %s, %v, want the ecosystem enum on each package", schema, err)
	}
}

// TestFormatEvaluateCacheMarkdown_ListsEachFinding holds the card to the
// verdict, the count and one escaped row per finding, and to no table without
// one.
func TestFormatEvaluateCacheMarkdown_ListsEachFinding(t *testing.T) {
	blocked := FormatEvaluateCacheMarkdown(EvaluateCacheOutput{Outcome: "blocked", Evaluated: 2, Findings: []CachedPackageFinding{
		{Ecosystem: "npm", Name: "lodash", Version: "4.17.21", Outcome: "blocked", Reason: "a|b"},
	}})
	for _, want := range []string{"**blocked**", "**Packages evaluated**: 2", "| lodash | 4.17.21 | npm | blocked | a&#124;b |", ActionEvaluate} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(blocked, want) {
				t.Errorf("card lacks %q:\n%s", want, blocked)
			}
		})
	}
	if allowed := FormatEvaluateCacheMarkdown(EvaluateCacheOutput{Outcome: "allowed", Evaluated: 2}); strings.Contains(allowed, "Findings") {
		t.Errorf("card lists findings where there are none:\n%s", allowed)
	}
}
