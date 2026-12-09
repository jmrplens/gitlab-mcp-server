// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import "testing"

// TestDeclaredEmbeddedUserOptions_ExpandEachProperty verifies the expansion of
// the embedded-user table: each property is answered for avatar_path, and for
// custom_attributes unless its routes pass with_custom_attributes, both as a
// presenter option no route passes, under the property and on the entity the
// table names, and the custom_attributes row alone narrowed to a type.
func TestDeclaredEmbeddedUserOptions_ExpandEachProperty(t *testing.T) {
	cases := []struct {
		name     string
		property embeddedUserProperty
		want     []sentDeclaration
	}{
		{
			name:     "both keys",
			property: embeddedUserProperty{Package: "issues", Entity: userBasicEntity, Under: "author"},
			want: []sentDeclaration{
				{Package: toolsDir + "/issues", Entity: userBasicEntity, Under: "author", Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
				{Package: toolsDir + "/issues", Entity: userBasicEntity, Under: "author", Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},
			},
		},
		{
			name:     "custom attributes passed",
			property: embeddedUserProperty{Package: "users", Entity: userBasicEntity, Under: "created_by", CustomAttributesPassed: true},
			want: []sentDeclaration{
				{Package: toolsDir + "/users", Entity: userBasicEntity, Under: "created_by", Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
			},
		},
		{
			name:     "custom attributes narrowed to a type",
			property: embeddedUserProperty{Package: "groups", Entity: mergeRequestAuthorEntity, Under: "created_by", CustomAttributesType: "MemberUserOutput"},
			want: []sentDeclaration{
				{Package: toolsDir + "/groups", Entity: mergeRequestAuthorEntity, Under: "created_by", Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
				{Package: toolsDir + "/groups", Type: "MemberUserOutput", Entity: mergeRequestAuthorEntity, Under: "created_by", Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			saved := embeddedUserProperties
			t.Cleanup(func() { embeddedUserProperties = saved })
			embeddedUserProperties = []embeddedUserProperty{testCase.property}

			got := declaredEmbeddedUserOptions()

			if len(got) != len(testCase.want) {
				t.Fatalf("declarations = %+v, want %+v", got, testCase.want)
			}
			for i := range got {
				if got[i] != testCase.want[i] {
					t.Errorf("declaration %d = %+v, want %+v", i, got[i], testCase.want[i])
				}
			}
		})
	}
}

// TestEmbeddedUserProperties_EachPropertyOnce verifies the table names every
// package, entity and property once, so no two rows declare the same key and
// the stale-declaration check can name the one that stops matching.
func TestEmbeddedUserProperties_EachPropertyOnce(t *testing.T) {
	seen := map[[3]string]bool{}
	for _, property := range embeddedUserProperties {
		key := [3]string{property.Package, property.Entity, property.Under}
		if seen[key] {
			t.Errorf("property %v is declared twice", key)
		}
		seen[key] = true
	}
}
