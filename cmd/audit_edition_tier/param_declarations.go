// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The answers to the parameter findings: a row GitLab's API pages mark for a
// paid tier whose parameter a lower tier's schema offers, read against
// GitLab's source and answered by something other than a tier tag.

package main

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
)

// paramDeclaration answers the findings of one action's parameter that a tier
// tag does not. A tagged parameter needs none: the tier filter prunes it from
// the lower tiers' schemas and its finding goes away by itself (issue 1240).
type paramDeclaration struct {
	// Documented is the tier the row names. A declaration answers a finding
	// only of that tier, since a row that starts naming another one is a lead
	// its reason was not written for.
	Documented tier
	// Category says what kind of answer this is, so a reader can tell the
	// kinds apart without reading every reason, and decides what the schema
	// is held to.
	Category string
	// Values are the values of the parameter the row's tier gates. A
	// [categoryGatedValueNotOffered] declaration holds the enum to leaving
	// them out, and a [categoryValueLevelGate] one the description to naming
	// the tier beside each of them, which it has to name whenever the
	// parameter enumerates its values. [categoryNotGated] does not read them.
	Values []int
	// Reason says why, with the GitLab source that settles it, in the words a
	// reviewer needs to judge whether it still holds.
	Reason string
}

// Parameter declaration categories.
const (
	// categoryValueLevelGate is a row that marks the whole parameter for a
	// tier that gates only some of its values, so the parameter stays on the
	// lower tier's schema and its description says which values need the
	// tier. On a parameter that enumerates its values, in an enum or in its
	// description, the declaration names the gated ones, the enum has to
	// offer each, and the description the lowest tier offering the parameter
	// is served has to name the row's tier beside each one; a gate on
	// something other than a value, such as how many assignees an issue
	// takes, is held to a description naming the tier.
	categoryValueLevelGate = "value-level-gate"
	// categoryGatedValueNotOffered is a row whose tier gates a value this
	// action does not offer below it: because the catalog withholds the value
	// from an instance without the tier ([toolutil.ActionRoute.MemberNeeds]),
	// or because the page documents a project and a group route in one table
	// and only the group takes the value. The parameter has to publish an
	// enum, and the one the lowest tier is served has to leave out every value
	// the declaration names.
	categoryGatedValueNotOffered = "gated-value-not-offered"
	// categoryNotGated is a row GitLab's source contradicts: the lower tier is
	// served the parameter and honors it, on every build or on the Enterprise
	// Edition one alone, which the field's `build:"ee"` tag then says and the
	// schemas are read at. The reason cites the source line,
	// and the row is a documentation fix to offer GitLab.
	categoryNotGated = "not-gated"
)

// Reasons. Each is one literal, as every declaration table here writes its
// reasons, since a constant expression is code no test runs.
const (
	// reasonMinimalAccessOnAGroup answers a group membership row whose tier is
	// the one of Minimal access.
	reasonMinimalAccessOnAGroup = "The row's tier is the one of 5 (Minimal access), which GitLab grants a member only on a top-level group whose license includes the role (EE::GroupMember#access_level_inclusion, ee/app/models/ee/group_member.rb:85-96 at v19.5.0-ee), and every other level on every tier. The catalog withholds the 5 below Premium (issue 1280)."
	// reasonMinimalAccessOnAShare answers the group share's row, which a
	// group link rather than a member validates.
	reasonMinimalAccessOnAShare = "The row's tier is the one of 5 (Minimal access), which a group share takes only from a top-level group whose license includes the role (EE::GroupGroupLink#minimal_access_role_allowed, ee/app/models/ee/group_group_link.rb:20 and 32-36 at v19.5.0-ee), and every other level on every tier. The catalog withholds the 5 below Premium (issue 1280)."
	// reasonMinimalAccessNeverOnAProject answers the project half of a page
	// that documents a project and a group membership route in one table.
	reasonMinimalAccessNeverOnAProject = "The page documents the project and the group route in one table, and the value the row's tier gates, 5 (Minimal access), is one a project grants on no tier: ProjectMember#access_level_inclusion takes Gitlab::Access.all_values, Guest to Owner (app/models/members/project_member.rb:65-70 and lib/gitlab/access.rb:54-56 at v19.5.0-ee). The schema offers no 5 (issue 1280)."
	// reasonMembershipLockOnEveryTier answers the membership lock of a group
	// create and update.
	reasonMembershipLockOnEveryTier = "Enterprise Edition declares membership_lock on every tier (ee/lib/ee/api/helpers/groups_helpers.rb:25-26 at v19.5.0-ee), assigns it without a license check and enforces it on every tier (EE::Project#membership_locked?, ee/app/models/ee/project.rb:1168-1173, and EE::Members::CreateService#check_membership_lock!, ee/app/services/ee/members/create_service.rb:58-63). Only the settings page checks the member_lock license (ee/app/views/groups/_member_lock_setting.html.haml:1). Community Edition does not declare it (lib/api/helpers/groups_helpers.rb:54-55) and drops it, so the field carries the build tag and a Community Edition instance is not offered it (issue 1240)."
	// reasonComputeMinutesOnEveryTier answers the two compute minute limits of
	// a group create and update.
	reasonComputeMinutesOnEveryTier = "An administrator sets it on every tier: Enterprise Edition declares it (ee/lib/ee/api/helpers/groups_helpers.rb:29-30 at v19.5.0-ee), the services drop it only for a caller who is not an administrator (ee/app/services/ee/groups/create_service.rb:64-68 and ee/app/services/ee/groups/update_service.rb:80-86), and the quota applies to a top-level group on every tier (Ci::Minutes::Quota#enabled?, ee/app/models/ci/minutes/quota.rb:14-16). Community Edition does not declare it (lib/api/helpers/groups_helpers.rb:54-55), so the field carries the build tag (issue 1240)."
	// reasonCustomRoleRemovedOnEveryTier answers the custom role of a project
	// and a group member edit.
	reasonCustomRoleRemovedOnEveryTier = "A role ID needs Ultimate: GitLab deletes a member_role_id that is not null where the top-level group's custom_roles feature is not available (EE::Members::UpdateService#handle_member_role_assignment and #member_role_param_allowed?, ee/app/services/ee/members/update_service.rb:88-115 at v19.5.0-ee, and EE::Namespace#custom_roles_enabled?, ee/app/models/ee/namespace.rb:839-841). Null passes on every tier and is assigned with the rest of the params (app/services/members/update_service.rb:51), removing a custom role a member kept from a licensed time, and this server sends 0 as that null. The description says a role ID needs Ultimate and 0 removes one on every tier, and the build tag keeps it from Community Edition, which does not declare it (issue 1240)."
	// reasonVariableFilterOnEveryTier answers the filter of a group variable
	// get, update and delete.
	reasonVariableFilterOnEveryTier = "GitLab reads filter[environment_scope] on every tier and edition, though no route declares it: find_variable hands the raw params to Ci::VariablesFinder (lib/api/helpers/variables_helpers.rb:16-22 at v19.5.0-ee), which narrows the variables by it (app/finders/ci/variables_finder.rb:26-29), and the get, update and delete routes call it (lib/api/group_variables.rb:48, 135-136 and 172). A Free group can hold one key in several scopes, created on Community Edition, which keeps any scope, or in a licensed time, and the filter is what picks one of them (issue 1240)."
	// reasonUpdateScopeIsTheFilter answers the environment scope of a group
	// variable update, which this server sends as the filter.
	reasonUpdateScopeIsTheFilter = "This action's environment_scope is the shorthand of filter.environment_scope and goes out as filter[environment_scope] (resolveScope in internal/tools/groupvariables), never as the body parameter the row describes, which moves a variable to another scope. The filter is read on every tier and edition (lib/api/group_variables.rb:135-136 and app/finders/ci/variables_finder.rb:26-29 at v19.5.0-ee) (issue 1240)."
	// reasonVariableScopeOnCreate answers the environment scope of a group
	// variable create.
	reasonVariableScopeOnCreate = "A scope other than * needs Premium on Enterprise Edition, which deletes environment_scope where the group's group_scoped_ci_variables feature is not available (EE::API::Helpers::VariablesHelpers#filter_variable_parameters, ee/lib/ee/api/helpers/variables_helpers.rb:16-23 at v19.5.0-ee, and EE::Group#scoped_variables_available?, ee/app/models/ee/group.rb:631-633), so the variable applies to every environment. Community Edition declares the parameter and keeps it (lib/api/group_variables.rb:74 and lib/api/helpers/variables_helpers.rb:12-14), so a tag would take it from an instance that honors it; the description says which scopes need the tier (issue 1240)."
	// reasonDuoNeedsAPaidTierOrAnAddOn answers the two Duo settings of a group
	// update.
	reasonDuoNeedsAPaidTierOrAnAddOn = "GitLab stores the setting on every Enterprise Edition tier (ee/lib/ee/api/helpers/groups_helpers.rb:102-107 at v19.5.0-ee), and GitLab Duo, which it switches, answers where the group's licensed AI features are available: Premium carries ai_chat, Ultimate ai_features, and a Free namespace has them only with a GitLab Credits add-on (EE::Group#licensed_ai_features_available?, ee/app/models/ee/group.rb:368-372, and EE::Namespace#has_active_gitlab_credits_add_on? on the root ancestor, ee/app/models/ee/namespace.rb:336-348). The response carries the setting only there (ee/lib/ee/api/entities/group.rb:47-56). A tag would take it from a Free namespace with credits, so the description says so instead (issue 1240)."
	// reasonMirrorRegexOnEveryTier answers the branch regex of a push mirror
	// create and update.
	reasonMirrorRegexOnEveryTier = "Enterprise Edition declares mirror_branch_regex on the push mirror create and update with no license check (EE::API::Helpers::RemoteMirrorsHelpers, ee/lib/ee/api/helpers/remote_mirrors_helpers.rb:11-14 at v19.5.0-ee), lets the services save it (EE::RemoteMirrors::Attributes, ee/app/models/ee/remote_mirrors/attributes.rb:8-24) and pushes only the branches it matches on every tier (EE::RemoteMirror#options_for_update and #branches_to_sync, ee/app/models/ee/remote_mirror.rb:22-35). Community Edition does not declare it (lib/api/helpers/remote_mirrors_helpers.rb:13-14) and drops it, so the field carries the build tag and a Community Edition instance is not offered it (issue 1240)."
	// reasonHiddenProjectsOnEveryTier answers the hidden project filter of the
	// project list.
	reasonHiddenProjectsOnEveryTier = "Enterprise Edition applies include_hidden for an administrator on every tier, with no license check: the list keeps it only for a caller who can administer all resources (EE::API::Projects#verify_project_filters!, ee/lib/ee/api/projects.rb:116-121 at v19.5.0-ee), hands it to the finder (EE::API::Helpers#project_finder_params_ee, ee/lib/ee/api/helpers.rb:119-127), and EE::ProjectsFinder#by_hidden returns the hidden projects only when it is set (ee/app/finders/ee/projects_finder.rb:49-51). Community Edition does not declare it and its finder hides no project, so the field carries the build tag (issue 1240)."
	// reasonDuoCodeReviewWhereAvailable answers the automatic Duo code review
	// of a project update.
	reasonDuoCodeReviewWhereAvailable = "GitLab keeps the setting only where Duo code review is available to the project, which the row's Ultimate does not describe: the update deletes it unless the instance's license carries review_merge_request, a Premium feature (EE::API::Helpers::ProjectsHelpers#filter_attributes_using_license!, ee/lib/ee/api/helpers/projects_helpers.rb:144-149 at v19.5.0-ee, and ee/app/models/gitlab_subscriptions/features.rb:221), and the project has Duo code review, through the Duo Agent Platform's code review flow or a Duo Enterprise add-on (EE::Project#auto_duo_code_review_settings_available? and #duo_code_review_available?, ee/app/models/ee/project.rb:741-743 and 761-777). The platform is open to a Free group with a GitLab Credits add-on (Gitlab::Llm::StageCheck.available?, ee/lib/gitlab/llm/stage_check.rb:19-32), which on GitLab.com, whose license carries every feature, keeps the setting below Premium. A tag would take it from that group, so the description says where it applies (issue 1240)."
	// reasonDuoDecisionsWhereAvailable answers the Duo code review decisions of
	// a project update.
	reasonDuoDecisionsWhereAvailable = "GitLab keeps the setting only where Duo code review and beta flows are available to the project, which the row's Ultimate does not describe: the update deletes it unless the instance's license carries review_merge_request, a Premium feature (EE::API::Helpers::ProjectsHelpers#filter_duo_code_review_decision_attributes!, ee/lib/ee/api/helpers/projects_helpers.rb:188-194 at v19.7.0-ee, and ee/app/models/gitlab_subscriptions/features.rb:221), and the project has Duo code review, through the Duo Agent Platform's code review flow or a Duo Enterprise add-on, with beta flows on in its top-level group (Gitlab::Duo::CodeReview::Availability::Project#decisions_settings_available? and #available?, ee/lib/gitlab/duo/code_review/availability/project.rb:10-31). The platform is open to a Free group with a GitLab Credits add-on (Gitlab::Llm::StageCheck.available?, ee/lib/gitlab/llm/stage_check.rb:20-33), which on GitLab.com, whose license carries every feature, keeps the setting below Premium. A tag would take it from that group, so the description says where it applies."
	// reasonProjectDeletionDateFilterInCE answers the deletion date filter of
	// the project list.
	reasonProjectDeletionDateFilterInCE = "Community Edition declares the filter (lib/api/projects.rb:258 at v19.7.0-ee, whose own description still says Premium and Ultimate), hands it to the finder with no license check (lib/api/helpers.rb:1054-1056) and ProjectsFinder applies it on every tier (app/finders/projects_finder.rb:130 and 260-264, Project.marked_for_deletion_on in app/models/project.rb:765-767)."
	// reasonSkipLDAPOnEveryTier answers the LDAP filter of the user list.
	reasonSkipLDAPOnEveryTier = "Enterprise Edition declares skip_ldap (ee/lib/ee/api/helpers/users_helpers.rb:18 at v19.7.0-ee) and EE::UsersFinder#execute applies it with no license check, where the line below asks the license for the auditors filter (ee/app/finders/ee/users_finder.rb:9-10), so an Enterprise Edition instance without a license leaves the LDAP users out. Community Edition does not declare the parameter, so the field carries the build tag."
	// reasonUserComputeMinutesOnEveryTier answers the two compute minute limits
	// of a user update.
	reasonUserComputeMinutesOnEveryTier = "An administrator sets it on every tier: Enterprise Edition declares it (ee/lib/ee/api/helpers/users_helpers.rb:11-12 at v19.7.0-ee) and Users::UpdateService assigns it with no license check, through the user's delegation to its personal namespace (ee/app/models/ee/user.rb:55-57), where the quota applies on every tier (Ci::Minutes::Quota#enabled?, ee/app/models/ci/minutes/quota.rb:14-16). Community Edition does not declare it, so the field carries the build tag."
	// reasonGroupMilestoneOfARelease answers the milestone IDs of a release
	// create and update.
	reasonGroupMilestoneOfARelease = "Every tier takes the parameter, and what needs Premium is a group milestone: EE::MilestoneRelease#same_project_between_project_milestone_and_group refuses one unless the project has group_milestone_project_releases (ee/app/models/ee/milestone_release.rb:11-21 at v19.7.0-ee), a PREMIUM_FEATURES entry. A project milestone is taken on every tier. The description says so."
	// reasonOneAssigneeBelowPremium answers the assignees of an issue create.
	reasonOneAssigneeBelowPremium = "Every tier takes the parameter, and what needs Premium is a second assignee: IssuableBaseService#filter_assignees_using_checks keeps only the first ID unless the issue allows multiple assignees (app/services/issuable_base_service.rb:117-122 at v19.5.0-ee), which Community Edition never does (Issuable#allows_multiple_assignees?, app/models/concerns/issuable.rb:189-191) and Enterprise Edition does where multiple_issue_assignees is licensed (EE::Issue#allows_multiple_assignees?, ee/app/models/ee/issue.rb:195-197), a feature of the starter list every Premium license carries (ee/app/models/gitlab_subscriptions/features.rb:67 and 363). On GitLab.com, whose license carries every feature, the namespace's plan decides (EE::Project#load_licensed_feature_available, ee/app/models/ee/project.rb:1876-1886), so a Free namespace keeps the first as an unlicensed instance does, and the description says both (issue 1240)."
)

// declaredParamAnswers holds the answer to every parameter finding that is
// not a tier tag, keyed by "action param".
//
// Each entry is held twice. [TestDeclaredParamAnswers_TheRealTable_HoldsAgainstTheServedSchemas]
// holds it to the schemas offline, so an entry a tag or a schema change has
// overtaken fails the unit suite; and a report that read all of the action's
// pages lists an entry that answered no finding as stale, which is the half that
// needs GitLab's pages and therefore gates nothing.
//
// The first seven entries are the Minimal access rows GitLab's pages gained
// after the 19.5 release ("On Premium and Ultimate, 5 (Minimal access) is also
// valid when id is a top-level group"), which the access level work of issue
// 1280 settled in the schemas: a group's enum offers the 5 from Premium on, and
// a project's never. The others are
// the rows of issue 1240 that GitLab's source at v19.5.0-ee answers with
// something other than a tier tag, one block per page. The last three blocks
// are younger: the filter and the setting the project actions took when
// client-go v3.73.0 modeled them, the milestone IDs of a release, whose rows
// GitLab's pages gained after the 19.7 release, and the filter user.list took
// with the params client-go does not model.
var declaredParamAnswers = map[string]paramDeclaration{
	"access.approve_group access_level":    {Documented: tierPremium, Category: categoryGatedValueNotOffered, Values: []int{5}, Reason: reasonMinimalAccessOnAGroup},
	"access.invite_group access_level":     {Documented: tierPremium, Category: categoryGatedValueNotOffered, Values: []int{5}, Reason: reasonMinimalAccessOnAGroup},
	"group.group_member_add access_level":  {Documented: tierPremium, Category: categoryGatedValueNotOffered, Values: []int{5}, Reason: reasonMinimalAccessOnAGroup},
	"group.group_member_edit access_level": {Documented: tierPremium, Category: categoryGatedValueNotOffered, Values: []int{5}, Reason: reasonMinimalAccessOnAGroup},
	"group.share_with_group group_access":  {Documented: tierPremium, Category: categoryGatedValueNotOffered, Values: []int{5}, Reason: reasonMinimalAccessOnAShare},
	"access.approve_project access_level":  {Documented: tierPremium, Category: categoryGatedValueNotOffered, Values: []int{5}, Reason: reasonMinimalAccessNeverOnAProject},
	"access.invite_project access_level":   {Documented: tierPremium, Category: categoryGatedValueNotOffered, Values: []int{5}, Reason: reasonMinimalAccessNeverOnAProject},

	"group.create membership_lock":                    {Documented: tierPremium, Category: categoryNotGated, Reason: reasonMembershipLockOnEveryTier},
	"group.update membership_lock":                    {Documented: tierPremium, Category: categoryNotGated, Reason: reasonMembershipLockOnEveryTier},
	"group.create shared_runners_minutes_limit":       {Documented: tierPremium, Category: categoryNotGated, Reason: reasonComputeMinutesOnEveryTier},
	"group.create extra_shared_runners_minutes_limit": {Documented: tierPremium, Category: categoryNotGated, Reason: reasonComputeMinutesOnEveryTier},
	"group.update shared_runners_minutes_limit":       {Documented: tierPremium, Category: categoryNotGated, Reason: reasonComputeMinutesOnEveryTier},
	"group.update extra_shared_runners_minutes_limit": {Documented: tierPremium, Category: categoryNotGated, Reason: reasonComputeMinutesOnEveryTier},
	"group.update duo_features_enabled":               {Documented: tierPremium, Category: categoryValueLevelGate, Reason: reasonDuoNeedsAPaidTierOrAnAddOn},
	"group.update lock_duo_features_enabled":          {Documented: tierPremium, Category: categoryValueLevelGate, Reason: reasonDuoNeedsAPaidTierOrAnAddOn},

	"group.group_member_edit member_role_id": {Documented: tierUltimate, Category: categoryValueLevelGate, Reason: reasonCustomRoleRemovedOnEveryTier},
	"project.member_edit member_role_id":     {Documented: tierUltimate, Category: categoryValueLevelGate, Reason: reasonCustomRoleRemovedOnEveryTier},

	"ci_variable.group_get filter":               {Documented: tierPremium, Category: categoryNotGated, Reason: reasonVariableFilterOnEveryTier},
	"ci_variable.group_update filter":            {Documented: tierPremium, Category: categoryNotGated, Reason: reasonVariableFilterOnEveryTier},
	"ci_variable.group_delete filter":            {Documented: tierPremium, Category: categoryNotGated, Reason: reasonVariableFilterOnEveryTier},
	"ci_variable.group_update environment_scope": {Documented: tierPremium, Category: categoryNotGated, Reason: reasonUpdateScopeIsTheFilter},
	"ci_variable.group_create environment_scope": {Documented: tierPremium, Category: categoryValueLevelGate, Reason: reasonVariableScopeOnCreate},

	"issue.create assignee_ids": {Documented: tierPremium, Category: categoryValueLevelGate, Reason: reasonOneAssigneeBelowPremium},

	"project.mirror_add mirror_branch_regex":  {Documented: tierPremium, Category: categoryNotGated, Reason: reasonMirrorRegexOnEveryTier},
	"project.mirror_edit mirror_branch_regex": {Documented: tierPremium, Category: categoryNotGated, Reason: reasonMirrorRegexOnEveryTier},

	"project.list include_hidden":                 {Documented: tierPremium, Category: categoryNotGated, Reason: reasonHiddenProjectsOnEveryTier},
	"project.update auto_duo_code_review_enabled": {Documented: tierUltimate, Category: categoryValueLevelGate, Reason: reasonDuoCodeReviewWhereAvailable},

	"project.list marked_for_deletion_on":              {Documented: tierPremium, Category: categoryNotGated, Reason: reasonProjectDeletionDateFilterInCE},
	"project.update duo_code_review_decisions_enabled": {Documented: tierUltimate, Category: categoryValueLevelGate, Reason: reasonDuoDecisionsWhereAvailable},

	"release.create milestone_ids": {Documented: tierPremium, Category: categoryValueLevelGate, Reason: reasonGroupMilestoneOfARelease},
	"release.update milestone_ids": {Documented: tierPremium, Category: categoryValueLevelGate, Reason: reasonGroupMilestoneOfARelease},

	"user.list skip_ldap": {Documented: tierPremium, Category: categoryNotGated, Reason: reasonSkipLDAPOnEveryTier},

	"user.modify shared_runners_minutes_limit":       {Documented: tierPremium, Category: categoryNotGated, Reason: reasonUserComputeMinutesOnEveryTier},
	"user.modify extra_shared_runners_minutes_limit": {Documented: tierPremium, Category: categoryNotGated, Reason: reasonUserComputeMinutesOnEveryTier},
}

// answeredParamFinding is a finding a declaration answers, with the answer.
type answeredParamFinding struct {
	paramFinding
	Category string `json:"category"`
	Reason   string `json:"reason"`
}

// staleParamDeclaration is a declaration that answers nothing, and why.
type staleParamDeclaration struct {
	Declaration string `json:"declaration"`
	Reason      string `json:"reason"`
}

// tierCatalogs holds the catalog each tier is served, indexed by tier.
type tierCatalogs [3]*actioncatalog.Catalog

// property returns the input schema property param of action id in the
// catalog of tier at, or nil when that schema does not carry it.
func (c tierCatalogs) property(at tier, id, param string) map[string]any {
	action, _ := c[at].Action(actioncatalog.ActionID(id))
	properties, _ := action.Route.InputSchema["properties"].(map[string]any)
	property, _ := properties[param].(map[string]any)
	return property
}

// checkParamDeclarations splits declared into the declarations that hold
// against the schemas, which answer findings, and the stale ones, with why,
// which answer none. The stale ones come in no particular order; the report
// sorts them with the rest.
func checkParamDeclarations(declared map[string]paramDeclaration, offered map[string]map[string]tier, catalogs tierCatalogs) (answers map[string]paramDeclaration, stale []staleParamDeclaration) {
	answers = map[string]paramDeclaration{}
	for key, declaration := range declared {
		if problem := declaration.problem(key, offered, catalogs); problem != "" {
			stale = append(stale, staleParamDeclaration{Declaration: key, Reason: problem})
			continue
		}
		answers[key] = declaration
	}
	return answers, stale
}

// problem says why the declaration keyed "action param" answers nothing, read
// from the schemas alone, or returns "" when it holds. It needs no page, which
// is what lets the unit suite hold the table: a declaration gives a reason, its
// action offers the parameter at a tier below the one its row names (a tag
// that prunes it there answers the row instead), and it holds for its category
// against the schema the lowest tier offering the parameter is served.
func (d paramDeclaration) problem(key string, offered map[string]map[string]tier, catalogs tierCatalogs) string {
	if strings.TrimSpace(d.Reason) == "" {
		return "it gives no reason"
	}
	id, param, _ := strings.Cut(key, " ")
	at, ok := offered[id][param]
	if !ok {
		return "no tier's schema of " + id + " offers " + param
	}
	if at >= d.Documented {
		return at.String() + " is the lowest tier offering it, which the row's " + d.Documented.String() +
			" does not exceed, so the schema answers the row"
	}
	property := catalogs.property(at, id, param)
	switch d.Category {
	case categoryValueLevelGate:
		return valueLevelGateProblem(d, at, property)
	case categoryGatedValueNotOffered:
		return gatedValueProblem(d, at, property)
	case categoryNotGated:
		return ""
	default:
		return fmt.Sprintf("its category %q is none of %s, %s or %s", d.Category,
			categoryValueLevelGate, categoryGatedValueNotOffered, categoryNotGated)
	}
}

// valueLevelGateProblem holds a value-level gate to the schema of the
// parameter served at tier at. A parameter that enumerates its values, in an
// enum or in a description writing them as "5=Minimal access", has the gated
// ones named by the declaration, and each has to be one the enum offers and
// have the row's tier named beside it, from its "5=" to the next value the
// description writes: a tier named beside another value says nothing of this
// one. A gate on something other than a value has nothing to be named beside,
// and its description has to name the tier.
func valueLevelGateProblem(d paramDeclaration, at tier, property map[string]any) string {
	description, _ := property["description"].(string)
	enum, isEnum := property["enum"].([]any)
	if len(d.Values) == 0 {
		if isEnum || writtenValue.MatchString(description) {
			return fmt.Sprintf("its parameter enumerates its values at %s, and it names none of them as the ones the row's tier gates", at)
		}
		if strings.Contains(strings.ToLower(description), d.Documented.String()) {
			return ""
		}
		return fmt.Sprintf("its description at %s, %q, does not name %s, so it does not say which values need it", at, description, d.Documented)
	}
	for _, value := range d.Values {
		if isEnum && !enumOffers(enum, value) {
			return fmt.Sprintf("its enum at %s does not offer %d, so the row's tier gates a value the action never offers", at, value)
		}
		if !strings.Contains(strings.ToLower(valueSegment(description, value)), d.Documented.String()) {
			return fmt.Sprintf("its description at %s, %q, does not name %s beside %d=, so it does not say that %d needs it",
				at, description, d.Documented, value, value)
		}
	}
	return ""
}

// writtenValue matches a value a description writes the way the membership
// levels are written, "5=Minimal access". The digits are read whole, so the
// 15 of "15=Planner" is never read as a 5.
var writtenValue = regexp.MustCompile(`(\d+)=`)

// valueSegment returns the part of description that writes value, from its
// "<value>=" to the next value the description writes or to its end, or ""
// when it writes no such value. A value written twice is read where it is
// written first.
func valueSegment(description string, value int) string {
	written := writtenValue.FindAllStringSubmatchIndex(description, -1)
	for i, match := range written {
		if description[match[2]:match[3]] != strconv.Itoa(value) {
			continue
		}
		end := len(description)
		if i+1 < len(written) {
			end = written[i+1][0]
		}
		return description[match[0]:end]
	}
	return ""
}

// enumOffers reports whether enum holds value. An enum built in Go holds ints
// and one decoded from JSON float64s, and both print as the integer.
func enumOffers(enum []any, value int) bool {
	return slices.ContainsFunc(enum, func(v any) bool { return fmt.Sprint(v) == strconv.Itoa(value) })
}

// gatedValueProblem holds a gated value the action does not offer to an enum,
// served at tier at, that leaves out every value the declaration names.
func gatedValueProblem(d paramDeclaration, at tier, property map[string]any) string {
	enum, isEnum := property["enum"].([]any)
	if !isEnum {
		return fmt.Sprintf("it publishes no enum at %s, so nothing holds the gated values out of it", at)
	}
	if len(d.Values) == 0 {
		return "it names no gated value for the enum to leave out"
	}
	for _, value := range d.Values {
		if enumOffers(enum, value) {
			return fmt.Sprintf("its enum at %s offers %d, the value the declaration says it leaves out", at, value)
		}
	}
	return ""
}

// answerParams splits findings into the ones no declaration answers and the
// ones the declaration of their action and parameter answers, for the tier
// the row names, keeping the order they came in.
func answerParams(findings []paramFinding, answers map[string]paramDeclaration) (open []paramFinding, answered []answeredParamFinding) {
	for _, finding := range findings {
		declaration, declared := answers[finding.Action+" "+finding.Param]
		if declared && declaration.Documented.String() == finding.Documented {
			answered = append(answered, answeredParamFinding{paramFinding: finding, Category: declaration.Category, Reason: declaration.Reason})
			continue
		}
		open = append(open, finding)
	}
	return open, answered
}

// unansweredDeclarations returns each declaration that answered no finding
// although every page its action is graded against was read, which is the
// half of the stale rule that needs GitLab's pages. An action with a page
// that could not be read, its owner page or the override page beside it, may
// have the row the declaration answers on that page, and is not judged.
func unansweredDeclarations(answers map[string]paramDeclaration, graded, answered map[string]bool) []staleParamDeclaration {
	var stale []staleParamDeclaration
	for key, declaration := range answers {
		id, _, _ := strings.Cut(key, " ")
		if graded[id] && !answered[key] {
			stale = append(stale, staleParamDeclaration{
				Declaration: key,
				Reason:      "it answers no finding: no page read marks it " + declaration.Documented.String() + " on a route the action sends",
			})
		}
	}
	return stale
}
