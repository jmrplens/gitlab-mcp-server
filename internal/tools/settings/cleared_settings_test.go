// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package settings

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestUpdate_NullOfASettingClientGoModels_ReachesGitLabOrIsRefused verifies,
// for every setting client-go's options struct holds in a pointer tagged
// omitempty, that a null is either in the body GitLab is sent or refused by
// name before anything is. Alone, a null left out would make the body {},
// which GitLab refuses without a word about the setting; beside another key,
// it would answer 200 with the setting as it was.
func TestUpdate_NullOfASettingClientGoModels_ReachesGitLabOrIsRefused(t *testing.T) {
	clearable := clearableSettings().Set
	for name := range clearable {
		if _, modeled := modeledSettingKeys()[name]; !modeled {
			t.Errorf("client-go does not model %s: send it with unmodeledSettingParams and mark it orNull in describedSettings", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(modeledSettingKeys())) {
		if _, undeclared := undeclaredSettingKeys[name]; undeclared {
			continue
		}
		t.Run(name, func(t *testing.T) {
			_, clears := clearable[name]
			refused := unsendableSettings(map[string]any{name: nil})
			if !clears {
				want := name + " takes no null"
				if spec, described := describedSettings[name]; described {
					want = spec.misfit(name)
				}
				if len(refused.misfits) != 1 || !strings.HasPrefix(refused.misfits[0], want) {
					t.Errorf("a null that is not sent is refused with %q, want it named", refused.misfits)
				}
				return
			}
			if refused.count() != 0 {
				t.Fatalf("a null that is sent is refused: %+v", refused)
			}
			if body, want := updateBody(t, map[string]any{name: nil}), map[string]any{name: nil}; !reflect.DeepEqual(body, want) {
				t.Errorf("alone, the body is %v, want %v", body, want)
			}
		})
	}
}

// TestUpdate_NullsBesideOtherSettings_AreAllInTheBody verifies that the nulls
// go with the rest of the patch: every setting null clears, one client-go
// models with a value and one it does not, in one request that carries those
// and nothing else.
func TestUpdate_NullsBesideOtherSettings_AreAllInTheBody(t *testing.T) {
	patch := clearableSettings().Set
	patch["signup_enabled"] = false
	patch["allow_possible_spam"] = true
	if body := updateBody(t, patch); !reflect.DeepEqual(body, patch) {
		t.Errorf("the body is %v, want %v", body, patch)
	}
}

// TestUpdate_NullUnderAnotherCase_IsSentUnderTheNameGitLabReads verifies that
// a null keeps to the rule a value follows: client-go reads a name in any
// case, and of two spellings the one encoded last decides.
func TestUpdate_NullUnderAnotherCase_IsSentUnderTheNameGitLabReads(t *testing.T) {
	const address = "https://kroki.example.com"
	tests := []struct {
		name  string
		patch map[string]any
		want  any
	}{
		{name: "one spelling", patch: map[string]any{"Kroki_URL": nil}},
		{name: "the null is last", patch: map[string]any{"KROKI_URL": address, "kroki_url": nil}},
		{name: "the value is last", patch: map[string]any{"KROKI_URL": nil, "kroki_url": address}, want: address},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if body, want := updateBody(t, tt.patch), map[string]any{"kroki_url": tt.want}; !reflect.DeepEqual(body, want) {
				t.Errorf("the body is %v, want %v", body, want)
			}
		})
	}
}
