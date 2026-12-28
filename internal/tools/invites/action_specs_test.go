// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go holds the invitations' input schemas to what GitLab
// takes as an invitation's email: one address or several separated by
// commas, which no single-address format describes.
package invites

import (
	"strings"
	"testing"
)

// TestActionSpecs_ListQuery_AsksForTheExactAddress verifies that both
// invitation lists describe query as the whole address an invitation was sent
// to. GitLab compares it with invite_email for equality
// (retrieve_member_invitations in lib/api/helpers/members_helpers.rb), so a
// name or a part of an address finds nothing.
func TestActionSpecs_ListQuery_AsksForTheExactAddress(t *testing.T) {
	for _, spec := range ActionSpecs(nil) {
		if spec.Name != "invite_list_project" && spec.Name != "invite_list_group" {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
			query, _ := properties["query"].(map[string]any)
			description, _ := query["description"].(string)
			guidance := spec.ParameterGuidance["query"]
			if !strings.Contains(description, "Exact email address") || !strings.Contains(guidance.ValueSource, "Exact email address") {
				t.Errorf("query description = %q, value source = %q, want both to ask for the exact email address", description, guidance.ValueSource)
			}
			if local, _, found := strings.Cut(guidance.ExampleBinding, "@"); !found || strings.HasSuffix(local, `"`) {
				t.Errorf("query example = %s, want a whole address", guidance.ExampleBinding)
			}
		})
	}
}

// TestActionSpecs_InviteEmail_PublishesNoSingleAddressFormat verifies that
// the two invitations publish email with no format and a description naming
// the comma-separated form. GitLab's invitations API declares the email
// email_or_email_list and splits it on commas before it checks each address,
// so the email format every other endpoint's email carries, which names one
// address, would misdescribe it (issue 1272). The two listings take no email,
// and the update and the delete of one pending invitation take the one address
// it was sent to, which the email format describes.
func TestActionSpecs_InviteEmail_PublishesNoSingleAddressFormat(t *testing.T) {
	sendsAList := map[string]bool{"invite_project": true, "invite_group": true}
	namesOne := map[string]bool{
		"invite_update_project": true, "invite_update_group": true,
		"invite_delete_project": true, "invite_delete_group": true,
	}
	for _, spec := range ActionSpecs(nil) {
		t.Run(spec.Name, func(t *testing.T) {
			properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
			email, has := properties["email"].(map[string]any)
			if want := sendsAList[spec.Name] || namesOne[spec.Name]; has != want {
				t.Fatalf("%s has an email property: %t, want %t", spec.Name, has, want)
			}
			if !has {
				return
			}
			if namesOne[spec.Name] {
				if format, _ := email["format"].(string); format != "email" {
					t.Errorf("%s email format = %q, want email: it names the one address an invitation was sent to", spec.Name, format)
				}
				return
			}
			if format, set := email["format"]; set {
				t.Errorf("%s email carries format %v, want none", spec.Name, format)
			}
			if description, _ := email["description"].(string); !strings.Contains(description, "separated by commas") {
				t.Errorf("%s email description = %q, want it to name the comma-separated form", spec.Name, description)
			}
		})
	}
}
