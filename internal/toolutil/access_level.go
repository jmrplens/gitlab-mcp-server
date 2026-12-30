// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// accessLevelNames maps GitLab access level values to human-readable labels.
var accessLevelNames = map[gl.AccessLevelValue]string{
	gl.NoPermissions:              "No access",
	gl.MinimalAccessPermissions:   "Minimal access",
	gl.GuestPermissions:           "Guest",
	gl.PlannerPermissions:         "Planner",
	gl.ReporterPermissions:        "Reporter",
	gl.SecurityManagerPermissions: "Security Manager",
	gl.DeveloperPermissions:       "Developer",
	gl.MaintainerPermissions:      "Maintainer",
	gl.OwnerPermissions:           "Owner",
	gl.AdminPermissions:           "Admin",
}

// AccessLevelDescription maps a GitLab access level to its human-readable
// label. A level the table does not name is rendered with its number, "Level
// 35", because the number is what GitLab sent and the one thing a reader can
// act on; "Unknown" told them nothing, which is why two packages kept a copy
// of this table with the numeric fallback of their own.
func AccessLevelDescription(level gl.AccessLevelValue) string {
	if name, ok := accessLevelNames[level]; ok {
		return name
	}
	return fmt.Sprintf("Level %d", level)
}

// AccessLevelSet is the membership access levels one family of GitLab routes
// accepts, as GitLab declares them at the release this server is pinned to,
// and the one place a schema, a description or a refusal reads them from
// (issue 1280). The schemas used to be written by hand per field, and offered
// 0, which no route accepts, 5 on a project, where no edition accepts it, and
// 60 on filters, which refuse it.
//
// Planner (15) and Security Manager (25) are in every set that takes the
// whole range, on every tier: Gitlab::Access.options lists both on Community
// Edition, so the "(Premium/Ultimate)" the descriptions gave them was wrong.
type AccessLevelSet struct {
	levels []gl.AccessLevelValue
	// minimalOnTopLevelGroupOnly says that the set's Minimal access is
	// granted only on a top-level group whose license includes the role,
	// which EE's GroupMember#access_level_inclusion holds every group write
	// to; anywhere else GitLab refuses it or, on an approval, leaves the
	// request pending.
	minimalOnTopLevelGroupOnly bool
}

// everyRole is every membership role from Guest to Owner,
// Gitlab::Access.all_values, in GitLab's order.
var everyRole = []gl.AccessLevelValue{
	gl.GuestPermissions, gl.PlannerPermissions, gl.ReporterPermissions, gl.SecurityManagerPermissions,
	gl.DeveloperPermissions, gl.MaintainerPermissions, gl.OwnerPermissions,
}

// withMinimalAccess returns Minimal access followed by levels.
func withMinimalAccess(levels []gl.AccessLevelValue) []gl.AccessLevelValue {
	return slices.Concat([]gl.AccessLevelValue{gl.MinimalAccessPermissions}, levels)
}

// The sets, each named for the routes that accept it.
var (
	// FilterAccessLevels is what min_access_level and shared_min_access_level
	// take on every list that has them: each declares values:
	// Gitlab::Access.all_values, Guest to Owner in every edition.
	FilterAccessLevels = AccessLevelSet{levels: everyRole}
	// ProjectAccessLevels is what a project grants a member, an invitee, a
	// group it is shared with and an approved access request: Member's
	// access_level_inclusion and the share's values: both hold it to
	// Gitlab::Access.all_values, so Minimal access is refused on a project
	// in every edition.
	ProjectAccessLevels = AccessLevelSet{levels: everyRole}
	// GroupAccessLevels is what a group grants a member, an invitee, a group
	// it is shared with, a SAML group link and an approved access request:
	// Guest to Owner, and Minimal access on a top-level group whose license
	// includes it. 60 (Admin) is not a membership level, and the group member
	// update refuses it.
	GroupAccessLevels = AccessLevelSet{levels: withMinimalAccess(everyRole), minimalOnTopLevelGroupOnly: true}
	// LDAPGroupLinkAccessLevels is what an LDAP group link grants: the route
	// declares values_with_minimal_access and the link checks nothing
	// beside it, so Minimal access is taken on a subgroup as well.
	LDAPGroupLinkAccessLevels = AccessLevelSet{levels: withMinimalAccess(everyRole)}
	// AccessTokenAccessLevels is what a project or group access token can be
	// created with: values: options_with_owner. Owner is accepted on a
	// project token as on a group one, from a creator who holds it, which
	// GitLab's own service spec asserts; the description that called it
	// invalid on a project was wrong.
	AccessTokenAccessLevels = AccessLevelSet{levels: everyRole}
	// BroadcastTargetAccessLevels is what a broadcast message can target:
	// System::BroadcastMessage::ALLOWED_TARGET_ACCESS_LEVELS, which leaves
	// Security Manager out.
	BroadcastTargetAccessLevels = AccessLevelSet{levels: []gl.AccessLevelValue{
		gl.GuestPermissions, gl.PlannerPermissions, gl.ReporterPermissions,
		gl.DeveloperPermissions, gl.MaintainerPermissions, gl.OwnerPermissions,
	}}
	// CustomRoleBaseAccessLevels is what a custom role can extend: from 19.7
	// the route declares MemberRole::LEVELS, the options_for_custom_roles the
	// model validates against, which holds Minimal access and no Owner. The
	// route of an earlier GitLab declares Gitlab::Access.all_values instead,
	// which has no Minimal access, so 5 is refused there and the rest is what
	// both releases accept.
	CustomRoleBaseAccessLevels = AccessLevelSet{levels: withMinimalAccess([]gl.AccessLevelValue{
		gl.GuestPermissions, gl.PlannerPermissions, gl.ReporterPermissions, gl.SecurityManagerPermissions,
		gl.DeveloperPermissions, gl.MaintainerPermissions,
	})}
	// InvitationUpdateAccessLevels is what the update of a pending
	// invitation takes, to a project and to a group alike: the route declares
	// Gitlab::Access.all_values, without the Minimal access the group's
	// invitation itself adds, so a pending invitation cannot be lowered to it.
	InvitationUpdateAccessLevels = AccessLevelSet{levels: everyRole}
	// ProtectedRefAccessLevels is what a protected branch or tag takes for
	// who may push, merge or create: ProtectedRefAccess.allowed_access_levels,
	// which leaves Admin out on GitLab.com.
	ProtectedRefAccessLevels = AccessLevelSet{levels: []gl.AccessLevelValue{
		gl.NoPermissions, gl.DeveloperPermissions, gl.MaintainerPermissions, gl.AdminPermissions,
	}}
	// UnprotectAccessLevels is what a protected branch takes for who may
	// unprotect it: ProtectedRefAccessLevels without No access.
	UnprotectAccessLevels = AccessLevelSet{levels: []gl.AccessLevelValue{
		gl.DeveloperPermissions, gl.MaintainerPermissions, gl.AdminPermissions,
	}}
)

// Levels returns the set's levels in GitLab's order, as a slice of the
// caller's own.
func (s AccessLevelSet) Levels() []gl.AccessLevelValue {
	return slices.Clone(s.levels)
}

// Accepts reports whether level is one of the set's.
func (s AccessLevelSet) Accepts(level int) bool {
	return slices.Contains(s.levels, gl.AccessLevelValue(level))
}

// Choices renders the set as the descriptions and refusals offer it, each
// level as N=Role in GitLab's order, with where Minimal access is granted
// when that is only a top-level group, and with Admin marked as refused on
// GitLab.com. Admin is a level of protected refs alone, whose
// ProtectedRefAccess leaves it out there for every set that holds it, so the
// mark follows the level rather than the set.
func (s AccessLevelSet) Choices() string {
	choices := make([]string, 0, len(s.levels))
	for _, level := range s.levels {
		choice := strconv.Itoa(int(level)) + "=" + AccessLevelDescription(level)
		if level == gl.MinimalAccessPermissions && s.minimalOnTopLevelGroupOnly {
			choice += " (only on a top-level group with a Premium or Ultimate license)"
		}
		if level == gl.AdminPermissions {
			choice += " (not on GitLab.com)"
		}
		choices = append(choices, choice)
	}
	return strings.Join(choices, ", ")
}

// WithoutChoices returns text without the choices it writes for the values drop
// names, each spelled as [AccessLevelSet.Choices] spells one, "5=Minimal access
// (only on a top-level group with a Premium or Ultimate license), ". A client is
// served no enum of integers, so the text is where a level is offered, and one
// an instance does not have leaves it with the enum. A choice nothing follows
// stays, since no set ends with a level a license pays for.
func WithoutChoices(text string, drop map[string]bool) string {
	for value := range drop {
		choice := regexp.MustCompile(`\b` + regexp.QuoteMeta(value) + `=[^,(]*(?:\([^)]*\))?, `)
		text = choice.ReplaceAllString(text, "")
	}
	return text
}

// LevelNeeds returns what the levels of the set a license pays for need, by
// their path in param, for [ActionRoute.WithMemberNeeds]: Minimal access where
// only a top-level group grants it, which GitLab holds to the
// minimal_access_role feature of a Premium license
// (ee/app/models/ee/group_member.rb at v19.7.0-ee). It is empty for a set
// without it.
func (s AccessLevelSet) LevelNeeds(param string) map[string]string {
	needs := map[string]string{}
	if s.minimalOnTopLevelGroupOnly {
		needs[ValuePath(param, strconv.Itoa(int(gl.MinimalAccessPermissions)))] = "premium"
	}
	return needs
}

// enum returns the set as the values of a JSON Schema enum.
func (s AccessLevelSet) enum() []any {
	values := make([]any, 0, len(s.levels))
	for _, level := range s.levels {
		values = append(values, int(level))
	}
	return values
}

// SchemaOverride returns the input-schema override that publishes the
// parameter at propertyPath as an integer enum of the set. The type is set as
// well because a level a caller may leave out, to be given GitLab's default,
// is a pointer field, which reflects as an integer or null, and null is no
// level.
func (s AccessLevelSet) SchemaOverride(propertyPath string) InputSchemaOverride {
	return SchemaPropertyOverride(propertyPath, map[string]any{"type": "integer", "enum": s.enum()})
}

// DescribedSchemaOverride returns the override that publishes the parameter at
// propertyPath as an enum of the set and describes it as what it is, meaning,
// followed by the set's choices. A client is served no enum of integers, so
// the description is where it reads them. It leaves the type alone, so a level
// that reflects as an integer or null still takes the null a caller sends for
// a value it leaves out.
func (s AccessLevelSet) DescribedSchemaOverride(propertyPath, meaning string) InputSchemaOverride {
	return SchemaPropertyOverride(propertyPath, map[string]any{"enum": s.enum(), "description": meaning + ": " + s.Choices() + "."})
}

// BranchPermissionLevelOverrides returns the overrides of the access_level an
// entry of allowed_to_push, allowed_to_merge and allowed_to_unprotect may
// name, which the protect and the update of a project's protected branch and
// of a group's share. The three lists are of one Go type, so its description
// cannot say that nobody unprotects at No access.
func BranchPermissionLevelOverrides() []InputSchemaOverride {
	return []InputSchemaOverride{
		ProtectedRefAccessLevels.DescribedSchemaOverride("allowed_to_push.access_level", "Role allowed to push"),
		ProtectedRefAccessLevels.DescribedSchemaOverride("allowed_to_merge.access_level", "Role allowed to merge"),
		UnprotectAccessLevels.DescribedSchemaOverride("allowed_to_unprotect.access_level", "Role allowed to unprotect"),
	}
}

// SchemaItemsOverride returns the same override for the items of the list
// parameter at propertyPath, for a parameter that takes several levels.
func (s AccessLevelSet) SchemaItemsOverride(propertyPath string) InputSchemaOverride {
	return SchemaItemsOverride(propertyPath, map[string]any{"type": "integer", "enum": s.enum()})
}

// canonicalAccessLevelParams maps the access level parameters GitLab declares
// with one value set on every route that takes them to that set, which
// [applyCanonicalAccessLevelEnums] publishes centrally, as
// [canonicalParamEnums] does for strings.
var canonicalAccessLevelParams = map[string]AccessLevelSet{
	"min_access_level":        FilterAccessLevels,
	"shared_min_access_level": FilterAccessLevels,
}

// applyCanonicalAccessLevelEnums injects the [canonicalAccessLevelParams] sets
// into the top-level integer properties of schema that do not already declare
// an enum. Per-action InputSchemaOverrides are applied first (see
// [NewActionSpec]) and therefore win.
func applyCanonicalAccessLevelEnums(schema map[string]any) {
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		return
	}
	for name, set := range canonicalAccessLevelParams {
		prop, isMap := props[name].(map[string]any)
		if !isMap || prop["type"] != "integer" {
			continue
		}
		if _, has := prop["enum"]; has {
			continue
		}
		prop["enum"] = set.enum()
	}
}
