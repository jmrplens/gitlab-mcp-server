// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// setting_members.go holds the members of an object setting to the ones it
// has. GitLab's route declares them one by one and drops any other without a
// word, so a misspelled member of a patch was answered 200 as if it had been
// applied, and one that narrows its rule, such as through_namespace, left the
// rule wider than it was asked to be.

package settings

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// holding declares the members of an object setting, or of each object of a
// list, and has a patch refused over any other.
func (s settingSpec) holding(members map[string]settingSpec) settingSpec {
	s.members = members
	return s
}

// listing declares the members of an object setting for the schema to show,
// and leaves an unknown one to GitLab, whose route takes the object whole and
// whose model refuses it by name.
func (s settingSpec) listing(members map[string]settingSpec) settingSpec {
	s.members, s.membersCheckedByGitLab = members, true
	return s
}

// movedTo names the setting to send in place of a member GitLab stores in the
// object and its route does not declare there.
func (s settingSpec) movedTo(settings map[string]string) settingSpec {
	s.moved = settings
	return s
}

// The members of the object settings, each read in GitLab 19.7.0-ee where
// lib/api/settings.rb, or its half under ee, declares the setting.
// TestSettingMembers_AreTheOnesTheUpdateRouteDeclares holds them to the pinned
// live record, but for two the route declares as a bare object: the agents'
// statuses, whose members are the ones GitLab answers with, so that a list
// read back is sent as it is, and the sign-in restrictions, whose members are
// in the JSON schema GitLab holds them to
// (application_setting_sign_in_restrictions.json).
var (
	codeMenuClientMembers = map[string]settingSpec{
		"http_url_template": text(""), "name": text(""), "ssh_url_template": text(""),
	}
	dependencyManagementMembers = map[string]settingSpec{
		"security_update_scheduler_max_concurrency":           whole(""),
		"security_update_scheduler_project_period_in_seconds": whole(""),
	}
	duoAccessRuleMembers = map[string]settingSpec{
		"features":          texts(""),
		"through_namespace": object("").holding(map[string]settingSpec{"full_path": text(""), "id": whole(""), "name": text("")}),
	}
	extensionMarketplaceMembers = map[string]settingSpec{
		"custom_values": object(""), "enabled": flag(""), "preset": text(""),
	}
	extensionMarketplaceSettings = map[string]string{
		"extension_host_domain":          "vscode_extension_marketplace_extension_host_domain",
		"single_origin_fallback_enabled": "vscode_extension_marketplace_single_origin_fallback_enabled",
	}
	foundationalAgentMembers = map[string]settingSpec{
		"description": text(""), "enabled": flag(""), "name": text(""), "reference": text(""),
	}
	signInRestrictionMembers = map[string]settingSpec{
		"disable_password_authentication_for_users_with_sso_identities": flag(""),
		"email_otp_enabled": flag(""),
		"require_minimum_email_based_otp_for_users_with_passwords": flag(""),
		"root_moved_permanently_redirection":                       flag(""),
		"session_expire_from_init":                                 flag(""),
	}
)

// modeledObjects are the object settings client-go models. Its options struct
// drops a member it does not know, as GitLab's route does.
var modeledObjects = map[string]settingSpec{
	"default_branch_protection_defaults": object("").holding(map[string]settingSpec{
		"allow_force_push":             flag(""),
		"allowed_to_merge":             objects("").holding(map[string]settingSpec{"access_level": whole("")}),
		"allowed_to_push":              objects("").holding(map[string]settingSpec{"access_level": whole("")}),
		"code_owner_approval_required": flag(""),
		"developer_can_initial_push":   flag(""),
	}),
}

// lostMembers names, by its path from path, every member of value the request
// would lose without an error, and says what to send instead. The value of a
// member it knows is left to GitLab.
//
// modeled says client-go's options struct carries the setting: it reads a name
// in any case, and leaves a null out of the request.
func (s settingSpec) lostMembers(path string, value any, modeled bool) []string {
	if len(s.members) == 0 || s.membersCheckedByGitLab {
		return nil
	}
	elements, isList := value.([]any)
	if !isList {
		elements = []any{value}
	}
	var lost []string
	for i, element := range elements {
		at := path
		if isList {
			at = fmt.Sprintf("%s[%d]", path, i)
		}
		held, _ := element.(map[string]any)
		for _, key := range slices.Sorted(maps.Keys(held)) {
			name := key
			if modeled {
				name = strings.ToLower(key)
			}
			member, known := s.members[name]
			switch {
			case !known:
				lost = append(lost, at+" has no member "+key+s.insteadOf(key))
			case modeled && held[key] == nil:
				lost = append(lost, at+"."+key+" takes no null, so send the value it has to hold or leave it out")
			default:
				lost = append(lost, member.lostMembers(at+"."+key, held[key], modeled)...)
			}
		}
	}
	return lost
}

// insteadOf is what to send in place of a member the setting does not have.
func (s settingSpec) insteadOf(key string) string {
	if setting, moved := s.moved[key]; moved {
		return ": send the setting " + setting
	}
	return " (it takes " + strings.Join(slices.Sorted(maps.Keys(s.members)), ", ") + ")"
}

// schema is the setting, or the member of one, in JSON Schema.
func (s settingSpec) schema() map[string]any {
	property := map[string]any{"type": schemaTypes[s.kind]}
	if s.about != "" {
		property["description"] = s.does()
	}
	if s.nullable {
		property["type"] = []any{"null", schemaTypes[s.kind]}
	}
	if element, isList := elementTypes[s.kind]; isList {
		property["items"] = map[string]any{"type": element}
	}
	if len(s.values) > 0 {
		enum := make([]any, 0, len(s.values))
		for _, value := range s.values {
			enum = append(enum, value)
		}
		property["enum"] = enum
	}
	if s.kind == kindObject && len(s.members) > 0 {
		members := make(map[string]any, len(s.members))
		for name, member := range s.members {
			members[name] = member.schema()
		}
		property["properties"] = members
	}
	return property
}
