// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"slices"
	"testing"
)

// TestTokenScopes_ReturnTheSetOfTheirTokenKind verifies the two sets differ by
// exactly the scopes GitLab keeps for a personal access token, name no scope
// twice, and are handed out as copies, so a caller that edits one changes no
// schema built from it afterwards.
func TestTokenScopes_ReturnTheSetOfTheirTokenKind(t *testing.T) {
	personal, resource := PersonalAccessTokenScopes(), ResourceAccessTokenScopes()
	for name, scopes := range map[string][]string{"personal": personal, "resource": resource} {
		t.Run(name, func(t *testing.T) {
			sorted := slices.Sorted(slices.Values(scopes))
			if unique := slices.Compact(slices.Clone(sorted)); len(unique) != len(scopes) {
				t.Errorf("scopes = %v, which names one twice", scopes)
			}
			for _, scope := range []string{"api", "read_registry", "write_registry", "read_virtual_registry", "mcp_orbit"} {
				if !slices.Contains(scopes, scope) {
					t.Errorf("scopes = %v, want %s among them", scopes, scope)
				}
			}
		})
	}
	var personalOnly []string
	for _, scope := range personal {
		if !slices.Contains(resource, scope) {
			personalOnly = append(personalOnly, scope)
		}
	}
	if want := []string{"read_user", "sudo", "admin_mode", "read_service_ping"}; !slices.Equal(personalOnly, want) {
		t.Errorf("scopes of a personal access token alone = %v, want %v", personalOnly, want)
	}
	resource[0] = "edited"
	if got := ResourceAccessTokenScopes()[0]; got == "edited" {
		t.Error("ResourceAccessTokenScopes() returned the shared slice, want a copy")
	}
}
