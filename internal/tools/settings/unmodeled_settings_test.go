// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package settings

import (
	"encoding/json"
	"strings"
	"testing"
)

// decodedValue reads one JSON value the way a tool call's arguments are read.
func decodedValue(t *testing.T, document string) any {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(document), &value); err != nil {
		t.Fatalf("decode %s: %v", document, err)
	}
	return value
}

// TestSettingSpec_Accepts_HoldsAValueToItsKind verifies each kind of value
// against what it takes and what it refuses, closed lists and null included,
// in the JSON a caller would write.
func TestSettingSpec_Accepts_HoldsAValueToItsKind(t *testing.T) {
	tests := []struct {
		name    string
		spec    settingSpec
		takes   []string
		refuses []string
	}{
		{name: "flag", spec: flag(""), takes: []string{"true", "false"}, refuses: []string{`"true"`, "1", "null"}},
		{name: "whole", spec: whole(""), takes: []string{"0", "-3", "1073741824"}, refuses: []string{"1.5", `"5"`, "true", "null"}},
		{name: "whole on a closed list", spec: whole("").oneOf(0, 512, -1), takes: []string{"0", "512", "-1"}, refuses: []string{"1", "512.5"}},
		{name: "number", spec: number(""), takes: []string{"0", "0.25"}, refuses: []string{`"0.25"`, "[]"}},
		{name: "text", spec: text(""), takes: []string{`""`, `"1 month"`}, refuses: []string{"5", "null", "{}"}},
		{name: "text on a closed list", spec: text("", "lite", "standard"), takes: []string{`"lite"`}, refuses: []string{`"deep"`, `""`}},
		{name: "text or null", spec: text("").orNull(), takes: []string{"null", `"x"`}, refuses: []string{"5"}},
		{name: "texts", spec: texts(""), takes: []string{"[]", `["a","b"]`}, refuses: []string{`"a"`, `["a",1]`, "{}"}},
		{name: "object", spec: object(""), takes: []string{"{}", `{"enabled":true}`}, refuses: []string{"[]", `"{}"`}},
		{name: "objects", spec: objects(""), takes: []string{"[]", `[{"name":"x"}]`}, refuses: []string{"{}", `[{"name":"x"},"y"]`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, document := range tt.takes {
				if !tt.spec.accepts(decodedValue(t, document)) {
					t.Errorf("accepts(%s) = false, want true", document)
				}
			}
			for _, document := range tt.refuses {
				if tt.spec.accepts(decodedValue(t, document)) {
					t.Errorf("accepts(%s) = true, want false", document)
				}
			}
		})
	}
}

// TestAsNumber_EveryNumberADispatcherHands_IsRead verifies that a number is
// read whichever Go type it arrives in, and that a json.Number no float holds
// is not one.
func TestAsNumber_EveryNumberADispatcherHands_IsRead(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  float64
		ok    bool
	}{
		{name: "float64", value: 2.5, want: 2.5, ok: true},
		{name: "int", value: 7, want: 7, ok: true},
		{name: "json.Number", value: json.Number("12"), want: 12, ok: true},
		{name: "json.Number out of range", value: json.Number("1e999")},
		{name: "text", value: "12"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := asNumber(tt.value)
			if ok != tt.ok || (ok && got != tt.want) {
				t.Errorf("asNumber(%v) = %v, %t; want %v, %t", tt.value, got, ok, tt.want, tt.ok)
			}
		})
	}
}

// TestSettingSpec_Describe_SaysWhatItTakesAndNeeds verifies the line a
// description is written from: the values, null where it clears the setting,
// the ceiling with its default, the feature flag, the site and the license.
func TestSettingSpec_Describe_SaysWhatItTakesAndNeeds(t *testing.T) {
	tests := []struct {
		name string
		spec settingSpec
		want string
	}{
		{
			name: "a flag every instance takes", spec: flag("Turns it on."),
			want: "Takes true or false. Turns it on.",
		},
		{
			name: "a ceiling behind a feature flag of GitLab.com's", spec: limit("queries a minute per user", 60).behind("enforce_it").onGitLabCom(),
			want: "Takes a whole number. Maximum number of queries a minute per user. 0 turns the limit off; the default is 60. " +
				"It counts only while GitLab's enforce_it feature flag is on. GitLab.com only.",
		},
		{
			name: "a closed list with a license", spec: text("Depth.", "lite", "standard").premium(),
			want: "Takes one of lite, standard. Depth. Premium license.",
		},
		{
			name: "numbers and null", spec: whole("Bits.").oneOf(0, -1).orNull().ultimate(),
			want: "Takes one of 0, -1, or null to clear it. Bits. Ultimate license.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.spec.describe(); got != tt.want {
				t.Errorf("describe() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestUnmodeledSettings_EachSaysWhatItDoes verifies that every setting
// carries a sentence of its own, and that a credential says it is one, since
// that sentence is all a model reads before it writes the value.
func TestUnmodeledSettings_EachSaysWhatItDoes(t *testing.T) {
	for name, spec := range unmodeledSettings {
		t.Run(name, func(t *testing.T) {
			if !strings.HasSuffix(spec.about, ".") || strings.Contains(spec.about, "  ") {
				t.Errorf("%s is described as %q, want whole sentences", name, spec.about)
			}
		})
	}
	for _, name := range []string{"cube_api_key", "product_analytics_configurator_connection_string", "secret_detection_service_auth_token"} {
		t.Run(name+" is a credential", func(t *testing.T) {
			if !strings.Contains(unmodeledSettings[name].about, "A credential.") {
				t.Errorf("%s is described as %q, want it called a credential", name, unmodeledSettings[name].about)
			}
		})
	}
}
