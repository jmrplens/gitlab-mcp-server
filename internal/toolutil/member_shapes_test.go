// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestNewMemberUserOutput pins the created_by conversion: nil SDK input maps
// to nil, and a populated gl.MemberCreatedBy maps every field onto the shared
// output shape.
func TestNewMemberUserOutput(t *testing.T) {
	if got := NewMemberUserOutput(nil); got != nil {
		t.Fatalf("NewMemberUserOutput(nil) = %+v, want nil", got)
	}

	in := &gl.MemberCreatedBy{
		ID:        7,
		Username:  "jdoe",
		Name:      "John Doe",
		State:     "active",
		AvatarURL: "https://example.com/avatar.png",
		WebURL:    "https://example.com/jdoe",
	}
	got := NewMemberUserOutput(in)
	if got == nil {
		t.Fatal("NewMemberUserOutput returned nil for non-nil input")
	}
	if got.ID != 7 || got.Username != "jdoe" || got.Name != "John Doe" ||
		got.State != "active" || got.AvatarURL != in.AvatarURL || got.WebURL != in.WebURL {
		t.Errorf("NewMemberUserOutput = %+v, want mirror of %+v", got, in)
	}
}

// TestNewSAMLIdentityOutput pins the group_saml_identity conversion:
// nil-on-nil plus a full field mirror for populated input.
func TestNewSAMLIdentityOutput(t *testing.T) {
	if got := NewSAMLIdentityOutput(nil); got != nil {
		t.Fatalf("NewSAMLIdentityOutput(nil) = %+v, want nil", got)
	}

	in := &gl.GroupMemberSAMLIdentity{
		ExternUID:      "uid-1",
		Provider:       "group_saml",
		SAMLProviderID: 12,
	}
	got := NewSAMLIdentityOutput(in)
	if got == nil {
		t.Fatal("NewSAMLIdentityOutput returned nil for non-nil input")
	}
	if got.ExternUID != "uid-1" || got.Provider != "group_saml" || got.SAMLProviderID != 12 {
		t.Errorf("NewSAMLIdentityOutput = %+v, want mirror of %+v", got, in)
	}
}

// TestNewMemberRoleOutput pins the member_role conversion: nil-on-nil plus a
// full mirror of the identifying fields and a sample of permission flags
// (all flags are copied by the same one-line assignments; the sample guards
// against dropped wiring).
func TestNewMemberRoleOutput(t *testing.T) {
	if got := NewMemberRoleOutput(nil, nil); got != nil {
		t.Fatalf("NewMemberRoleOutput(nil, nil) = %+v, want nil", got)
	}
	if got := NewMemberRoleOutput(nil, &MemberRoleExtra{AdminRunners: new(true)}); got != nil {
		t.Fatalf("NewMemberRoleOutput(nil, extra) = %+v, want nil: a member the SDK decoded without a role has none", got)
	}

	in := &gl.MemberRole{
		ID:                        3,
		Name:                      "custom-dev",
		Description:               "custom role",
		GroupID:                   42,
		BaseAccessLevel:           gl.DeveloperPermissions,
		AdminCICDVariables:        true,
		AdminMergeRequests:        true,
		ManageProjectAccessTokens: true,
		ReadCode:                  true,
		RemoveProject:             true,
	}
	got := NewMemberRoleOutput(in, nil)
	if got == nil {
		t.Fatal("NewMemberRoleOutput returned nil for non-nil input")
	}
	if got.ID != 3 || got.Name != "custom-dev" || got.Description != "custom role" ||
		got.GroupID != 42 || got.BaseAccessLevel != int(gl.DeveloperPermissions) {
		t.Errorf("NewMemberRoleOutput identity fields = %+v, want mirror of %+v", got, in)
	}
	granted := func(p *bool) bool { return p != nil && *p }
	denied := func(p *bool) bool { return p != nil && !*p }
	if !granted(got.AdminCICDVariables) || !granted(got.AdminMergeRequests) ||
		!granted(got.ManageProjectAccessTokens) || !granted(got.ReadCode) || !granted(got.RemoveProject) {
		t.Errorf("NewMemberRoleOutput permission flags = %+v, want true flags mirrored from %+v", got, in)
	}
	// A permission the SDK models and the role denies is set to false, so it
	// is published as false beside a denied one from the capture, never left
	// out.
	if !denied(got.AdminPushRules) || !denied(got.RemoveGroup) {
		t.Errorf("NewMemberRoleOutput unset flags = %+v, want false flags preserved", got)
	}
	if got.MemberRoleExtra != (MemberRoleExtra{}) {
		t.Errorf("NewMemberRoleOutput with no extra = %+v, want every captured permission unset", got.MemberRoleExtra)
	}
}

// TestMemberRoleOutput_PublishesEveryKeyTheEntitySends holds the member_role
// a membership nests to API::Entities::MemberRole as the pinned live record
// lists its exposures (issue 1603): a role GitLab rendered with every key it
// sends reaches the output with every one of them, the ones gl.MemberRole
// models and the ones the capture reads beside it. It runs once with every
// permission granted and once with every one denied, because the entity sends
// a denied permission as false, and a key left out when false passes the
// first run alone.
//
// The record is the oracle because the entity assembles its permission list
// at run time from MemberRole.all_customizable_permissions, so no scan of the
// Ruby can name them, and GitLab adds some most releases: a re-pin that brings
// one fails this test until [MemberRoleExtra] carries it.
func TestMemberRoleOutput_PublishesEveryKeyTheEntitySends(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "development", "gitlab-api-live.json"))
	if err != nil {
		t.Fatalf("read the live record: %v", err)
	}
	var record struct {
		Entities map[string]struct {
			Fields []struct {
				Name string `json:"name"`
			} `json:"fields"`
		} `json:"entities"`
	}
	if err = json.Unmarshal(raw, &record); err != nil {
		t.Fatalf("decode the live record: %v", err)
	}
	entity, ok := record.Entities["API::Entities::MemberRole"]
	if !ok || len(entity.Fields) < 40 {
		t.Fatalf("the live record lists %d exposures of API::Entities::MemberRole, want the forty and more GitLab sends", len(entity.Fields))
	}

	fields := make([]string, 0, len(entity.Fields))
	for _, field := range entity.Fields {
		fields = append(fields, field.Name)
	}
	for _, granted := range []bool{true, false} {
		t.Run(fmt.Sprintf("every permission %t", granted), func(t *testing.T) {
			assertMemberRoleRoundTrip(t, fields, granted)
		})
	}
}

// assertMemberRoleRoundTrip renders a role with every key in fields, each
// permission set to granted, decodes it as a handler does, into the SDK's
// struct and the capture beside it, and checks that the output publishes every
// key with the value GitLab sent.
func assertMemberRoleRoundTrip(t *testing.T, fields []string, granted bool) {
	t.Helper()
	scalars := map[string]any{"id": 7, "group_id": 42, "name": "Auditor", "description": "audits", "base_access_level": 30}
	sent := make(map[string]any, len(fields))
	for _, name := range fields {
		if value, isScalar := scalars[name]; isScalar {
			sent[name] = value
			continue
		}
		sent[name] = granted
	}
	body, err := json.Marshal(sent)
	if err != nil {
		t.Fatalf("encode the role: %v", err)
	}

	// The two halves are decoded off the same bytes, as a handler decodes the
	// SDK's struct and the capture beside it.
	var role gl.MemberRole
	var extra MemberRoleExtra
	if err = json.Unmarshal(body, &role); err != nil {
		t.Fatalf("decode the SDK half: %v", err)
	}
	if err = json.Unmarshal(body, &extra); err != nil {
		t.Fatalf("decode the captured half: %v", err)
	}
	encoded, err := json.Marshal(NewMemberRoleOutput(&role, &extra))
	if err != nil {
		t.Fatalf("encode the output: %v", err)
	}
	// Both sides are read back off their bytes, so a number is a float64 on
	// each and the values compare as they were written.
	var published, wanted map[string]any
	if err = json.Unmarshal(encoded, &published); err != nil {
		t.Fatalf("decode the output: %v", err)
	}
	if err = json.Unmarshal(body, &wanted); err != nil {
		t.Fatalf("decode the role: %v", err)
	}

	var missing, misplaced []string
	for key, want := range wanted {
		got, present := published[key]
		switch {
		case !present:
			missing = append(missing, key)
		case got != want:
			misplaced = append(misplaced, fmt.Sprintf("%s = %v, want %v", key, got, want))
		}
	}
	slices.Sort(missing)
	slices.Sort(misplaced)
	if len(missing) > 0 {
		t.Errorf("member_role publishes no %v, which API::Entities::MemberRole sends", missing)
	}
	if len(misplaced) > 0 {
		t.Errorf("member_role carries the wrong value for %v", misplaced)
	}
}
