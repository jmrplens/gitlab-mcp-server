// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// measuredReleases is each figure of [releases] written out again: the other
// tests compare the texts with that map, so a wrong edit of it would pass them.
var measuredReleases = map[string]string{
	opFrameworkList:        "Needs GitLab 18.3 or later, and 18.6 for the total count.",
	opFrameworkListProject: "Needs GitLab 18.3 or later, and 18.6 for the total count.",
	opFrameworkGet:         "Needs GitLab 18.5 or later, and 19.0 for the security policies.",
	opFrameworkCreate:      "Needs GitLab 18.3 or later.",
	opFrameworkUpdate:      "Needs GitLab 18.3 or later.",
	opTemplateList:         "Needs GitLab 19.1 or later.",
	opCreateFromTemplate:   "Needs GitLab 19.1 or later.",
	opRequirementCreate:    "Needs GitLab 18.5 or later.",
	opRequirementUpdate:    "Needs GitLab 18.5 or later.",
	opControlCreate:        "Needs GitLab 18.5 or later.",
	opControlUpdate:        "Needs GitLab 18.5 or later.",
	opViolationList:        "Needs GitLab 18.2 or later, and 18.7 to filter.",
	opViolationGet:         "Needs GitLab 18.2 or later.",
	opViolationUpdate:      "Needs GitLab 18.2 or later.",
	opIssueLink:            "Needs GitLab 18.3 or later.",
	opIssueUnlink:          "Needs GitLab 18.3 or later.",
	opStatusListProject:    "Needs GitLab 18.0 or later, and 18.1 to filter or order.",
	opControlStatusList:    "Needs GitLab 18.2 or later.",
	opCoverageGet:          "Needs GitLab 18.2 or later.",
}

// TestReleases_EveryFigure_IsTheOneMeasured verifies each release against what
// was measured on GitLab's GraphQL reference and feature flags, so a figure
// changes here only when it was measured again.
func TestReleases_EveryFigure_IsTheOneMeasured(t *testing.T) {
	if len(releases) != len(measuredReleases) {
		t.Errorf("releases holds %d operations, want %d", len(releases), len(measuredReleases))
	}
	for op, want := range measuredReleases {
		t.Run(op, func(t *testing.T) {
			if got := releases[op]; got != want {
				t.Errorf("releases[%s] = %q, want %q", op, got, want)
			}
		})
	}
}

// TestActionSpecs_ViolationListUsage_SaysWhatGitLab182Records verifies that the
// usage says why the list is empty on GitLab 18.2, which has the field and
// records nothing for it while a feature flag is off.
func TestActionSpecs_ViolationListUsage_SaysWhatGitLab182Records(t *testing.T) {
	const want = "GitLab 18.2 records no violation unless its enable_project_compliance_violations feature flag is on."
	for _, spec := range ActionSpecs(nil) {
		t.Run(spec.Name, func(t *testing.T) {
			if got := strings.Contains(spec.Usage, want); got != (spec.Name == "violation_list") {
				t.Errorf("usage = %q, says what 18.2 records: %t", spec.Usage, got)
			}
		})
	}
}

// checksOfARefusal are words of the hints about a role, a path or an ID, none
// of which explains a field the release does not have.
var checksOfARefusal = []string{"role", "verify", "license", "membership", "take the name"}

// wantReleaseHint fails unless err names the release the operation needs and
// leaves out the checks of an ordinary refusal.
func wantReleaseHint(t *testing.T, err error, op string) {
	t.Helper()
	needs, later := releases[op]
	if !later {
		needs = oldestRelease
	}
	wantError(t, err, op, "this GitLab release does not have everything the request names", strings.TrimSuffix(needs, ".")+": ")
	_, suggestion, _ := strings.Cut(err.Error(), "Suggestion")
	suggestion = strings.Replace(suggestion, "whatever the role and the IDs are", "", 1)
	for _, check := range checksOfARefusal {
		if strings.Contains(suggestion, check) {
			t.Errorf("hint = %q, want no advice about %q", suggestion, check)
		}
	}
}

// TestEveryAction_FieldTheReleaseLacks_NamesTheReleaseItNeeds verifies that a
// document GitLab refuses for a field it does not have is explained by the
// release, on every action, and never by the role or the ID.
func TestEveryAction_FieldTheReleaseLacks_NamesTheReleaseItNeeds(t *testing.T) {
	confirmed(t)
	for _, action := range domainCalls() {
		t.Run(action.name, func(t *testing.T) {
			// An action that gives a field up asks again, and gets the same.
			replies := []reply{{field: action.field, body: undefined("newer")}}
			switch action.name {
			case "framework_list", "framework_list_project", "framework_template_list of one",
				"compliance_status_list", "compliance_status_list_project", "framework_coverage_get":
				replies = append(replies, replies[0])
			case "framework_get":
				replies = append(replies, replies[0], replies[0])
			}
			client, _ := serve(t, replies...)
			wantReleaseHint(t, action.call(t.Context(), client), action.op)
		})
	}
}

// TestRefusalHint_EveryCodeOfAnUnknownName_IsTheRelease verifies which codes of
// GitLab's validation are read as an older release, and that a refusal with
// another code, or with none, keeps the hint of the action.
func TestRefusalHint_EveryCodeOfAnUnknownName_IsTheRelease(t *testing.T) {
	const own = "verify the path"
	tests := []struct {
		name    string
		codes   []string
		release bool
	}{
		{"nothing said", nil, false},
		{"no code", []string{""}, false},
		{"another code", []string{"missingRequiredArguments"}, false},
		{"field", []string{"undefinedField"}, true},
		{"argument", []string{"argumentNotAccepted"}, true},
		{"type", []string{"undefinedType"}, true},
		{"type of a variable", []string{"variableRequiresValidType"}, true},
		{"after another", []string{"", "undefinedType"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			said := make([]toolutil.GraphQLError, 0, len(tt.codes))
			for _, code := range tt.codes {
				said = append(said, toolutil.GraphQLError{Message: "no", Extensions: toolutil.GraphQLErrorExtensions{Code: code}})
			}
			got := refusalHint(opViolationList, own, said)
			if tt.release != strings.Contains(got, "Needs GitLab 18.2 or later, and 18.7 to filter") || tt.release == (got == own) {
				t.Errorf("refusalHint() = %q, want the release: %t", got, tt.release)
			}
		})
	}
}

// TestActionSpecs_Usage_SaysTheReleaseTheActionNeeds verifies that an action
// needing a release after 18.0 says so in its usage, in the words the hint of
// a refusal uses, and that no other action says one.
func TestActionSpecs_Usage_SaysTheReleaseTheActionNeeds(t *testing.T) {
	ops := map[string]string{}
	for _, action := range domainCalls() {
		name, _, _ := strings.Cut(action.name, " ")
		ops[name] = action.op
	}
	for _, spec := range ActionSpecs(nil) {
		t.Run(spec.Name, func(t *testing.T) {
			op, known := ops[spec.Name]
			if !known {
				t.Fatalf("no call of %s in domainCalls", spec.Name)
			}
			needs, later := releases[op]
			if later && !strings.Contains(spec.Usage, needs) {
				t.Errorf("usage = %q, want %q in it", spec.Usage, needs)
			}
			if !later && strings.Contains(spec.Usage, "Needs GitLab") {
				t.Errorf("usage = %q, want no release for an action GitLab 18.0 serves", spec.Usage)
			}
		})
	}
}

// TestActionSpecs_InternalControlTexts_SayBefore194TheExpressionIsNeeded
// verifies that each text saying GitLab writes the expression of an internal
// control says from which release: before 19.4 it refuses one without it.
func TestActionSpecs_InternalControlTexts_SayBefore194TheExpressionIsNeeded(t *testing.T) {
	usages := map[string]string{}
	for _, spec := range ActionSpecs(nil) {
		usages[spec.Name] = spec.Usage
	}
	field, _ := reflect.TypeFor[ControlInput]().FieldByName("Expression")
	texts := map[string]string{
		"requirement_create": usages["requirement_create"],
		"control_create":     usages["control_create"],
		"control_update":     usages["control_update"],
		"expression":         field.Tag.Get("jsonschema"),
	}
	for name, text := range texts {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(text, "GitLab 19.4") {
				t.Errorf("text = %q, want the release that writes the expression of a name", text)
			}
		})
	}
}
