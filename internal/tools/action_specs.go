// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/accessrequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/accesstokens"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/achievements"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncompat"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/adminspecs"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/attestations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/auditevents"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/avatar"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/awardemoji"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/badges"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/boards"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/branches"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/branchrules"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/cicatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/cilint"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/civariables"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/ciyamltemplates"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/commitdiscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/commits"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/compliance"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/compliancepolicy"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/containerregistry"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/customemoji"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/debiandistributions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dependencies"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dependencyfirewall"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/deploykeys"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/deploymentmergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/deployments"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/deploytokens"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dockerfiletemplates"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dorametrics"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/duo"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/enterpriseusers"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/environments"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/epicdiscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/epicissues"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/epicnotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/epics"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/events"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/externalstatuschecks"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/featureflags"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/ffuserlists"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/files"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/freezeperiods"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/geo"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/gitignoretemplates"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupanalytics"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupapplications"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupapprovalrules"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupboards"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupcredentials"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupepicboards"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupimportexport"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupiterations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/grouplabels"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupldap"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupmarkdownuploads"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupmembers"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupmilestones"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupprotectedbranches"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupprotectedenvs"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/grouprelationsexport"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupreleases"
	grouptools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groups"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupsaml"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupscim"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupserviceaccounts"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupsshcerts"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupstoragemoves"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupvariables"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupwikis"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/impersonationtokens"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/instancevariables"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/integrations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/invites"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issuediscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issuelinks"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issuenotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issues"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issuestatistics"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/jobs"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/jobtokenscope"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/keys"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/labels"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/licensetemplates"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/markdown"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/memberroles"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/members"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergetrains"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/milestones"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/modelregistry"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrapprovals"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrapprovalsettings"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrchanges"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrcontextcommits"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrdiscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrdraftnotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrnotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/namespaces"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/notifications"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/orbit"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/organizations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/packageformats"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/packages"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/pages"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/pipelines"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/pipelineschedules"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/pipelinetriggers"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/placeholderreassignments"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projectaliases"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projectimportexport"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projectiterations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projectmirrors"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projects"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projectserviceaccounts"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projectstatistics"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projectstoragemoves"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projecttemplates"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/protectedenvs"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/protectedpackages"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/releaselinks"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/releases"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/repository"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/repositorysubmodules"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/resourceevents"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/resourcegroups"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/runners"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/search"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/secretsmanager"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/securityattributes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/securitycategories"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/securityfindings"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/securityscanprofiles"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/securitysettings"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/snippetdiscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/snippetnotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/snippets"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/snippetstoragemoves"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/tags"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/todos"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/uploads"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/useremails"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/usergpgkeys"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/users"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/virtualregistry"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/vulnerabilities"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/wikis"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemchildren"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemdiscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemnotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemrelations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitems"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemsavedviews"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionSpecGroup contains specs owned by one catalog group.
//
// It is an alias for [actioncatalog.CatalogGroupSpec]; the alias keeps
// the domain builders free of cross-package dependencies while preserving
// a single canonical type for catalog projection.
type ActionSpecGroup = actioncatalog.CatalogGroupSpec

// actionSpecGroupBuilder produces the [ActionSpecGroup]s contributed by one
// domain to the canonical catalog. The client is the GitLab API client (or
// nil for spec-only builders).
//
// A builder contributes its whole domain whatever the instance tier: each spec
// carries its minimum tier in its Edition, and [filterActionSpecGroupsByTier]
// removes what a tier cannot serve when [buildActionCatalog] assembles the
// catalog. The builders used to take an enterprise flag as well, which every
// one of them ignored, so it read as a gate that selected nothing.
type actionSpecGroupBuilder func(*gitlabclient.Client) []ActionSpecGroup

//go:generate go run ../../cmd/gen_action_catalog_manifest/

// Edition tier markers for per-action gating. An empty Edition means Free.
// These are the canonical minimum-tier values mapped by
// [edition.TierFromEdition] and applied by the central catalog tier filter.
const (
	editionPremium  = "premium"
	editionUltimate = "ultimate"
)

// editionTaggedSpecs returns copies of specs with Edition set to tier for the
// whole set, so the central tier filter gates the group at that minimum tier.
// It overrides any existing Edition because these domains are uniform-tier and
// were historically self-tagged "premium" before the 3-tier model could
// distinguish Premium from Ultimate; the caller asserts the correct tier here.
func editionTaggedSpecs(specs []toolutil.ActionSpec, tier string) []toolutil.ActionSpec {
	out := toolutil.CloneActionSpecs(specs)
	for i := range out {
		out[i].Edition = tier
	}
	return out
}

// CollectActionSpecs gathers canonical specs from domain-local builders
// and returns them in deterministic, sorted order. client is forwarded to
// every builder so GitLab.com detection and edition-sensitive specs can be
// assembled correctly. The result is every tier's specs, each tagged with
// its minimum tier: it is the input to [BuildActionCatalog], whose tier
// filter decides which of them an instance is served.
func CollectActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	groups := make([]ActionSpecGroup, 0)
	for _, build := range actionSpecGroupBuilders() {
		groups = append(groups, build(client)...)
	}
	return fillScopeGuidanceInGroups(sortedActionSpecGroups(actioncompat.ApplyToGroupSpecs(groups)))
}

// buildAdminActionSpecs contributes the gitlab_admin catalog group: the
// instance-administration specs adminspecs declares, and the two
// organization actions only an administrator can make, which the
// organizations package declares beside the six any caller can.
func buildAdminActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := adminspecs.ActionSpecs(client)
	specs = append(specs, organizations.AdminActionSpecs(client)...)
	return actionSpecGroup("gitlab_admin", specs)
}

// buildAccessActionSpecs contributes the gitlab_access catalog group by
// merging specs from access tokens, deploy tokens, deploy keys, access
// requests, and invites sub-packages.
func buildAccessActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 48)
	specs = append(specs, accesstokens.ActionSpecs(client)...)
	specs = append(specs, deploytokens.ActionSpecs(client)...)
	specs = append(specs, deploykeys.ActionSpecs(client)...)
	specs = append(specs, accessrequests.ActionSpecs(client)...)
	specs = append(specs, invites.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_access", specs)
}

// buildAchievementActionSpecs contributes the gitlab_achievement catalog
// group. Achievements are Free on every offering, so the group carries no
// edition tag and reaches Community Edition catalogs unchanged.
func buildAchievementActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_achievement", achievements.ActionSpecs(client))
}

// buildOrbitActionSpecs contributes the gitlab_orbit catalog group with the
// Orbit actions the client's instance class is served (issue 2083): for a
// GitLab.com client the Knowledge Graph reads and the group and user writes,
// which this server offers on GitLab.com only (see [orbit.ActionSpecs]), and
// for any other client, a nil one
// included, the three administrator writes GitLab serves only on a
// self-managed or Dedicated instance. The selection reads each spec's
// GitLabDotComOnly and SelfManagedOnly through [servedOnInstanceClass], the
// rule the catalog applies to every group, so a collection for a self-managed
// instance carries none of GitLab.com's Orbit. It sees no tier: the Premium
// tag it applies, Orbit being a Premium feature on every offering, is what
// lets the central tier filter drop the group from a Free catalog.
func buildOrbitActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	dotcom := client.IsGitLabDotCom()
	specs := orbit.ActionSpecs(client)
	served := make([]toolutil.ActionSpec, 0, len(specs))
	for _, spec := range specs {
		if servedOnInstanceClass(spec, dotcom) {
			served = append(served, spec)
		}
	}
	return actionSpecGroup("gitlab_orbit", editionTaggedSpecs(served, editionPremium))
}

// buildAttestationActionSpecs contributes the gitlab_attestation
// Enterprise catalog group.
func buildAttestationActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_attestation", editionTaggedSpecs(attestations.ActionSpecs(client), editionUltimate))
}

// buildAuditEventActionSpecs contributes the gitlab_audit_event
// Enterprise catalog group. The package tags each action itself: the audit
// trail is Premium and its streaming is Ultimate.
func buildAuditEventActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_audit_event", auditevents.ActionSpecs(client))
}

// buildBranchActionSpecs contributes the gitlab_branch catalog group by
// merging branch and branch rule specs.
func buildBranchActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := append(branches.ActionSpecs(client), branchrules.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_branch", specs)
}

// buildCICatalogActionSpecs contributes the gitlab_ci_catalog catalog group.
func buildCICatalogActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_ci_catalog", cicatalog.ActionSpecs(client))
}

// buildCIVariableActionSpecs contributes the gitlab_ci_variable catalog
// group by merging project, group, and instance CI variable specs.
func buildCIVariableActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 15)
	specs = append(specs, civariables.ActionSpecs(client)...)
	specs = append(specs, groupvariables.ActionSpecs(client)...)
	specs = append(specs, instancevariables.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_ci_variable", specs)
}

// buildComplianceActionSpecs contributes the gitlab_compliance Enterprise
// catalog group. Its specs carry their own tiers: the frameworks are Premium
// and what they are made of is Ultimate. The custom group description names
// the parameters of each action for the schema resource.
func buildComplianceActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroupWithDescription("gitlab_compliance",
		"Manage GitLab compliance frameworks via GraphQL (frameworks are Premium, the rest is Ultimate). A framework belongs to a top-level group and labels the projects held to a standard. It holds requirements, and each requirement up to 5 controls that check it. GitLab reports how each project meets them and records a violation when a change breaks one of a few controls.\nReturns: JSON with the frameworks, what they are made of and the projects that carry them, or the statuses, violations and overview of a group or a project. A write also returns warnings for what GitLab left undone without an error, so read them. Deletes, taking a framework off a project, replacing the controls of a requirement and an external control that has GitLab send projects to a host require confirmation.\n\nParam conventions: framework_id, requirement_id, control_id, violation_id and project_id are numeric. namespace_path and group_path are a group's full path and project_path is namespace/project. template_id is a short name such as soc2. A control is {name*, control_type, expression, external_control_name, external_url, secret_token, ping_enabled}, and the name of an internal one is an id of control_library_list.\n\n- framework_list: namespace_path*, search, framework_ids, sort, first, after, last, before\n- framework_list_project: project_path*, sort, first, after, last, before\n- framework_get: namespace_path*, framework_id*, first, after, last, before\n- framework_create: namespace_path*, name*, description*, color*, default, project_ids\n- framework_update: framework_id*, name, description, color, default, add_project_ids, remove_project_ids\n- framework_delete: framework_id*\n- project_framework_set: project_id*, framework_ids, clear_frameworks\n- framework_template_list: template_id\n- framework_create_from_template: namespace_path*, template_id*, name, description, color, default\n- requirement_create: framework_id*, name*, description*, controls\n- requirement_update: requirement_id*, name, description, controls\n- requirement_delete: requirement_id*\n- control_library_list: (no params)\n- control_create: requirement_id*, name*, control_type, expression, external_control_name, external_url, secret_token, ping_enabled\n- control_update: control_id*, name*, control_type, expression, external_control_name, external_url, secret_token, ping_enabled\n- control_delete: control_id*\n- violation_list: group_path*, project_id, control_id, status, created_after, created_before, first, after, last, before\n- violation_get: violation_id*, notes_filter, first, after, last, before\n- violation_update: violation_id*, status*\n- violation_issue_link_create: violation_id*, project_path*, issue_iid*\n- violation_issue_link_delete: violation_id*, project_path*, issue_iid*\n- compliance_status_list: group_path*, framework_id, requirement_id, project_id, order_by, first, after, last, before\n- compliance_status_list_project: project_path*, framework_id, requirement_id, order_by, first, after, last, before\n- control_status_list_project: project_path*, requirement_id, first, after, last, before\n- framework_coverage_get: group_path*\n\nSee also: gitlab_compliance_policy, gitlab_audit_event, gitlab_project, gitlab_group",
		compliance.ActionSpecs(client))
}

// buildCompliancePolicyActionSpecs contributes the gitlab_compliance_policy
// Enterprise catalog group.
func buildCompliancePolicyActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_compliance_policy", editionTaggedSpecs(compliancepolicy.ActionSpecs(client), editionUltimate))
}

// buildCustomEmojiActionSpecs contributes the gitlab_custom_emoji catalog
// group.
func buildCustomEmojiActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_custom_emoji", customemoji.ActionSpecs(client))
}

// buildDependencyActionSpecs contributes the gitlab_dependency Enterprise
// catalog group.
func buildDependencyActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_dependency", editionTaggedSpecs(dependencies.ActionSpecs(client), editionUltimate))
}

// buildDORAMetricsActionSpecs contributes the gitlab_dora_metrics
// Enterprise catalog group.
func buildDORAMetricsActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_dora_metrics", editionTaggedSpecs(dorametrics.ActionSpecs(client), editionUltimate))
}

// buildDuoActionSpecs contributes the gitlab_duo Enterprise catalog group:
// the flows of the GitLab Duo Agent Platform, Duo Chat, Code Suggestions,
// the Git command helper and external agent sessions, all Premium.
func buildDuoActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_duo", editionTaggedSpecs(duo.ActionSpecs(client), editionPremium))
}

// buildEnvironmentActionSpecs contributes the gitlab_environment catalog
// group by merging environment, protected environment, freeze period,
// deployment, and deployment merge request specs.
func buildEnvironmentActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 23)
	specs = append(specs, environments.ActionSpecs(client)...)
	specs = append(specs, protectedenvs.ActionSpecs(client)...)
	specs = append(specs, freezeperiods.ActionSpecs(client)...)
	specs = append(specs, deployments.ActionSpecs(client)...)
	specs = append(specs, deploymentmergerequests.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_environment", specs)
}

// buildEnterpriseUserActionSpecs contributes the gitlab_enterprise_user
// Enterprise catalog group.
func buildEnterpriseUserActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_enterprise_user", editionTaggedSpecs(enterpriseusers.ActionSpecs(client), editionPremium))
}

// buildExternalStatusCheckActionSpecs contributes the
// gitlab_external_status_check Enterprise catalog group.
func buildExternalStatusCheckActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_external_status_check", editionTaggedSpecs(externalstatuschecks.ActionSpecs(client), editionUltimate))
}

// buildFeatureFlagsActionSpecs contributes the gitlab_feature_flags
// catalog group by merging feature flag and flag user list specs.
func buildFeatureFlagsActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 10)
	specs = append(specs, featureflags.ActionSpecs(client)...)
	specs = append(specs, ffuserlists.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_feature_flags", specs)
}

// buildGeoActionSpecs contributes the gitlab_geo Enterprise catalog group.
func buildGeoActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_geo", editionTaggedSpecs(geo.ActionSpecs(client), editionPremium))
}

// buildGroupActionSpecs contributes the gitlab_group catalog group. It emits
// the full set of group sub-domains unconditionally; the central tier filter
// (driven by each action's Edition) decides which are visible at the instance
// tier. The Premium/Ultimate sub-domains (epics, SAML, LDAP, wikis,
// credentials, security settings, etc.) carry their own Edition tags. Group
// iterations are not among them: buildIssueActionSpecs contributes them to
// gitlab_issue.
func buildGroupActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 96)
	specs = append(specs, grouptools.ActionSpecs(client)...)
	specs = append(specs, badges.GroupActionSpecs(client)...)
	specs = append(specs, groupmembers.ActionSpecs(client)...)
	specs = append(specs, grouplabels.ActionSpecs(client)...)
	specs = append(specs, groupmilestones.ActionSpecs(client)...)
	specs = append(specs, groupboards.ActionSpecs(client)...)
	specs = append(specs, groupmarkdownuploads.ActionSpecs(client)...)
	specs = append(specs, groupimportexport.ActionSpecs(client)...)
	specs = append(specs, grouprelationsexport.ActionSpecs(client)...)
	specs = append(specs, groupreleases.ActionSpecs(client)...)
	specs = append(specs, issues.GroupActionSpecs(client)...)
	specs = append(specs, groupserviceaccounts.ActionSpecs(client)...)
	specs = append(specs, epicdiscussions.ActionSpecs(client)...)
	specs = append(specs, epics.ActionSpecs(client)...)
	specs = append(specs, resourceevents.EpicActionSpecs(client)...)
	specs = append(specs, awardemoji.EpicActionSpecs(client)...)
	specs = append(specs, epicissues.ActionSpecs(client)...)
	specs = append(specs, epicnotes.ActionSpecs(client)...)
	specs = append(specs, groupepicboards.ActionSpecs(client)...)
	specs = append(specs, groupwikis.ActionSpecs(client)...)
	specs = append(specs, groupprotectedbranches.ActionSpecs(client)...)
	specs = append(specs, groupprotectedenvs.ActionSpecs(client)...)
	specs = append(specs, groupldap.ActionSpecs(client)...)
	specs = append(specs, groupsaml.ActionSpecs(client)...)
	specs = append(specs, groupanalytics.ActionSpecs(client)...)
	specs = append(specs, editionTaggedSpecs(groupcredentials.ActionSpecs(client), editionUltimate)...)
	specs = append(specs, groupsshcerts.ActionSpecs(client)...)
	specs = append(specs, editionTaggedSpecs(securitysettings.GroupActionSpecs(client), editionUltimate)...)
	specs = append(specs, organizations.ActionSpecs(client)...)
	specs = append(specs, secretsmanager.GroupActionSpecs(client)...)
	specs = append(specs, groupapprovalrules.ActionSpecs(client)...)
	specs = append(specs, groupapplications.ActionSpecs(client)...)
	specs = append(specs, placeholderreassignments.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_group", specs)
}

// buildGroupSCIMActionSpecs contributes the gitlab_group_scim Enterprise
// catalog group.
func buildGroupSCIMActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_group_scim", editionTaggedSpecs(groupscim.ActionSpecs(client), editionPremium))
}

// buildIssueActionSpecs contributes the gitlab_issue catalog group by
// merging issue, issue note, issue link, issue discussion, issue
// statistics, work item, work item REST note and discussion, work item saved
// view, issue award emoji, and issue resource event specs. Project and group
// iteration specs (Premium, self-tagged) are always included; the central
// tier filter gates them by the instance tier, as it does the group work item
// discussion resolve, which tags itself Premium.
func buildIssueActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 100)
	specs = append(specs, issues.ActionSpecs(client)...)
	specs = append(specs, issuenotes.ActionSpecs(client)...)
	specs = append(specs, issuelinks.ActionSpecs(client)...)
	specs = append(specs, issuediscussions.ActionSpecs(client)...)
	specs = append(specs, issuestatistics.ActionSpecs(client)...)
	specs = append(specs, workitems.ActionSpecs(client)...)
	specs = append(specs, workitemnotes.ActionSpecs(client)...)
	specs = append(specs, workitemdiscussions.ActionSpecs(client)...)
	specs = append(specs, workitemsavedviews.ActionSpecs(client)...)
	specs = append(specs, workitemchildren.ActionSpecs(client)...)
	specs = append(specs, workitemrelations.ActionSpecs(client)...)
	specs = append(specs, awardemoji.IssueActionSpecs(client)...)
	specs = append(specs, resourceevents.IssueActionSpecs(client)...)
	specs = append(specs, projectiterations.IssueActionSpecs(client)...)
	specs = append(specs, groupiterations.IssueActionSpecs(client)...)
	return actionSpecGroup("gitlab_issue", specs)
}

// buildJobActionSpecs contributes the gitlab_job catalog group by
// merging job and job token scope specs.
func buildJobActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 25)
	specs = append(specs, jobs.ActionSpecs(client)...)
	specs = append(specs, jobtokenscope.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_job", specs)
}

// buildMergeRequestActionSpecs contributes the gitlab_merge_request
// catalog group by merging MR, MR approval, MR approval settings, MR
// context commits, MR award emoji, and MR resource event specs.
func buildMergeRequestActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 58)
	specs = append(specs, mergerequests.ActionSpecs(client)...)
	specs = append(specs, mrapprovals.ActionSpecs(client)...)
	specs = append(specs, mrapprovalsettings.ActionSpecs(client)...)
	specs = append(specs, mrcontextcommits.ActionSpecs(client)...)
	specs = append(specs, awardemoji.MergeRequestActionSpecs(client)...)
	specs = append(specs, resourceevents.MergeRequestActionSpecs(client)...)
	return actionSpecGroup("gitlab_merge_request", specs)
}

// buildMergeTrainActionSpecs contributes the gitlab_merge_train Enterprise
// catalog group.
func buildMergeTrainActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_merge_train", editionTaggedSpecs(mergetrains.ActionSpecs(client), editionPremium))
}

// buildMemberRoleActionSpecs contributes the gitlab_member_role Enterprise
// catalog group.
func buildMemberRoleActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_member_role", editionTaggedSpecs(memberroles.ActionSpecs(client), editionUltimate))
}

// buildModelRegistryActionSpecs contributes the gitlab_model_registry
// catalog group.
func buildModelRegistryActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_model_registry", modelregistry.ActionSpecs(client))
}

// buildMRReviewActionSpecs contributes the gitlab_mr_review catalog
// group by merging MR note, MR discussion, MR change, and MR draft note
// specs.
func buildMRReviewActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 23)
	specs = append(specs, mrnotes.ActionSpecs(client)...)
	specs = append(specs, mrdiscussions.ActionSpecs(client)...)
	specs = append(specs, mrchanges.ActionSpecs(client)...)
	specs = append(specs, mrdraftnotes.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_mr_review", specs)
}

// buildPackageActionSpecs contributes the gitlab_package catalog group by
// merging package, container registry, protected package and Debian
// distribution specs.
func buildPackageActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 48)
	specs = append(specs, packages.ActionSpecs(client)...)
	specs = append(specs, containerregistry.ActionSpecs(client)...)
	specs = append(specs, protectedpackages.ActionSpecs(client)...)
	specs = append(specs, debiandistributions.ActionSpecs(client)...)
	specs = append(specs, packageformats.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_package", specs)
}

// buildPipelineActionSpecs contributes the gitlab_pipeline catalog group
// by merging pipeline, pipeline trigger, resource group, and pipeline
// schedule specs.
func buildPipelineActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 33)
	specs = append(specs, pipelines.ActionSpecs(client)...)
	specs = append(specs, pipelinetriggers.ActionSpecs(client)...)
	specs = append(specs, resourcegroups.ActionSpecs(client)...)
	specs = append(specs, pipelineschedules.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_pipeline", specs)
}

// buildProjectAliasActionSpecs contributes the gitlab_project_alias
// Enterprise catalog group.
func buildProjectAliasActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_project_alias", editionTaggedSpecs(projectaliases.ActionSpecs(client), editionPremium))
}

// buildProjectActionSpecs contributes the gitlab_project catalog group: the
// base CE project surface together with its paid specs (approval
// configuration and rules, pull mirroring, push rules, target branch rules,
// security settings, the Dependency Firewall evaluation), each tagged with
// its minimum tier so the central tier filter decides which of them an
// instance is served.
func buildProjectActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 130)
	specs = append(specs, uploads.ActionSpecs(client)...)
	specs = append(specs, projectstatistics.ActionSpecs(client)...)
	specs = append(specs, projectimportexport.ActionSpecs(client)...)
	specs = append(specs, members.ActionSpecs(client)...)
	specs = append(specs, labels.ActionSpecs(client)...)
	specs = append(specs, milestones.ActionSpecs(client)...)
	specs = append(specs, badges.ProjectActionSpecs(client)...)
	specs = append(specs, boards.ActionSpecs(client)...)
	specs = append(specs, integrations.ActionSpecs(client)...)
	specs = append(specs, pages.ActionSpecs(client)...)
	specs = append(specs, projectmirrors.ActionSpecs(client)...)
	specs = append(specs, projectserviceaccounts.ActionSpecs(client)...)
	// Security settings (Ultimate), the Dependency Firewall evaluation
	// (Premium) and the paid specs inside projects.ActionSpecs all carry their
	// minimum tier; the central tier filter gates them, so they are always
	// collected here. The true passed to projects.ActionSpecs asks for its
	// push-rule and target-branch-rule specs, which it leaves out otherwise.
	specs = append(specs, editionTaggedSpecs(securitysettings.ProjectActionSpecs(client), editionUltimate)...)
	specs = append(specs, editionTaggedSpecs(dependencyfirewall.ActionSpecs(client), editionPremium)...)
	specs = append(specs, editionTaggedSpecs(secretsmanager.ActionSpecs(client), editionPremium)...)
	specs = append(specs, projects.ActionSpecs(client, true)...)
	return actionSpecGroup("gitlab_project", specs)
}

// buildReleaseActionSpecs contributes the gitlab_release catalog group by
// merging release and release link specs.
func buildReleaseActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 12)
	specs = append(specs, releases.ActionSpecs(client)...)
	specs = append(specs, releaselinks.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_release", specs)
}

// buildRepositoryActionSpecs contributes the gitlab_repository catalog
// group by merging repository tree/compare, commit, file, submodule,
// markdown, and commit discussion specs.
func buildRepositoryActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 41)
	specs = append(specs, repository.ActionSpecs(client)...)
	specs = append(specs, commits.ActionSpecs(client)...)
	specs = append(specs, files.ActionSpecs(client)...)
	specs = append(specs, repositorysubmodules.ActionSpecs(client)...)
	specs = append(specs, markdown.ActionSpecs(client)...)
	specs = append(specs, commitdiscussions.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_repository", specs)
}

// buildRunnerActionSpecs contributes the gitlab_runner catalog group.
func buildRunnerActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_runner", runners.ActionSpecs(client))
}

// buildSearchActionSpecs contributes the gitlab_search catalog group.
func buildSearchActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_search", search.ActionSpecs(client))
}

// buildSecurityAttributeActionSpecs contributes the gitlab_security_attribute
// Enterprise catalog group. The custom group description documents the
// supported actions in human-readable form for the schema resource.
func buildSecurityAttributeActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroupWithDescription("gitlab_security_attribute",
		"Manage GitLab security attributes via GraphQL (Premium/Ultimate). Security attributes classify groups and projects under namespace-level security categories.\nReturns: JSON with created or updated attribute data, project update counts, or destructive confirmation messages. Destructive actions require confirmation.\n\nParam conventions: IDs are numeric GitLab IDs. Mode is one of ADD, REMOVE, or REPLACE.\n\n- create: namespace_id*, category_id*, attributes* (array of {name, description, color})\n- update: attribute_id*, name, description, color\n- delete: attribute_id*\n- project_update: project_id*, add_attribute_ids, remove_attribute_ids\n- bulk_update: group_ids or project_ids*, attribute_ids*, mode*\n\nSee also: gitlab_security_category, gitlab_project, gitlab_group",
		editionTaggedSpecs(securityattributes.ActionSpecs(client), editionUltimate))
}

// buildSecurityCategoryActionSpecs contributes the gitlab_security_category
// Enterprise catalog group. The custom group description documents the
// supported actions in human-readable form for the schema resource.
func buildSecurityCategoryActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroupWithDescription("gitlab_security_category",
		"Manage GitLab security categories via GraphQL (Premium/Ultimate). Categories group namespace-level security attributes and control whether multiple attributes can be selected.\nReturns: JSON with category metadata and nested attribute summaries. Delete is destructive and requires confirmation because associated attributes are also deleted.\n\nParam conventions: IDs are numeric GitLab IDs.\n\n- create: namespace_id*, name*, description, multiple_selection\n- update: category_id*, namespace_id*, name, description\n- delete: category_id*\n\nSee also: gitlab_security_attribute, gitlab_group, gitlab_project",
		editionTaggedSpecs(securitycategories.ActionSpecs(client), editionUltimate))
}

// buildSecurityFindingActionSpecs contributes the gitlab_security_finding
// Enterprise catalog group. The custom group description documents the
// supported actions in human-readable form for the schema resource.
func buildSecurityFindingActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroupWithDescription("gitlab_security_finding",
		"Read and triage the security findings of a pipeline via GraphQL (Ultimate), those of a branch or a merge request included, which have no vulnerability yet.\nReturns: JSON with one page of findings, or with the finding a read or a change answered. Errors: 404 not found, 403 forbidden, each with actionable hints.\n\nParam conventions: project_path is namespace/project, and project_id is the project's ID, not its path. uuid is the finding's, as list answers it. state_confirm, state_dismiss, state_resolve, detected_severity_replace, issue_create, merge_request_create and external_issue_create create the finding's vulnerability when it has none, and the last three set a finding already confirmed, dismissed or resolved back to detected.\n\n- list: project_path*, pipeline_iid*, severity, scanner, report_type, state (arrays), sort (severity_desc/severity_asc), include, first, after\n- get: project_path*, pipeline_iid*, uuid*, include\n- state_confirm: project_path*, uuid*, comment\n- state_dismiss: project_path*, uuid*, dismissal_reason, comment\n- state_resolve: project_path*, uuid*, comment\n- state_revert: project_path*, uuid*, comment (back to detected)\n- detected_severity_replace: project_path*, uuid*, severity*\n- issue_create: project_id*, uuid*\n- merge_request_create: project_path*, uuid*\n- external_issue_create: project_id*, uuid* (Jira)\n- secret_validity_check: project_path*, uuid* (secret detection: whether the leaked token still works)\n- remediation_schedule: project_path*, updates* (sets due dates: array of finding_uuid* with due_date or clear_due_date)\n\nSee also: gitlab_vulnerability, gitlab_pipeline",
		editionTaggedSpecs(securityfindings.ActionSpecs(client), editionUltimate))
}

// buildSecurityScanProfileActionSpecs contributes the
// gitlab_security_scan_profile Enterprise catalog group. The custom group
// description documents the supported actions in human-readable form for the
// schema resource.
func buildSecurityScanProfileActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroupWithDescription("gitlab_security_scan_profile",
		"Attach, detach, and inspect GitLab security scan profiles via GraphQL (Ultimate). Scan profiles bundle a security scanning configuration that applies to projects and groups.\nReturns: JSON with attach/detach confirmations and resolved targets, or per-scan-type profile statuses. Detach is destructive and requires confirmation.\n\nParam conventions: for attach, security_scan_profile_id is the name of a GitLab default profile ("+securityscanprofiles.DefaultProfileNames+"), which creates the namespace's default profile on the fly, or a persisted profile's numeric ID. "+securityscanprofiles.DefaultProfileFloors+". "+securityscanprofiles.RefusedByName+". For detach, it is the persisted profile's numeric ID (from list_project_statuses). Targets must belong to a group namespace, not a personal namespace, and share one root namespace. project/group IDs are numeric. project_full_path is namespace/project.\n\n- attach: security_scan_profile_id*, project_ids or group_ids*\n- detach: security_scan_profile_id*, project_ids or group_ids*\n- list_project_statuses: project_full_path*\n\nSee also: gitlab_vulnerability, gitlab_project, gitlab_group",
		editionTaggedSpecs(securityscanprofiles.ActionSpecs(client), editionUltimate))
}

// buildSnippetActionSpecs contributes the gitlab_snippet catalog group by
// merging snippet, snippet discussion, snippet note, and snippet award
// emoji specs.
func buildSnippetActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 34)
	specs = append(specs, snippets.ActionSpecs(client)...)
	specs = append(specs, snippetdiscussions.ActionSpecs(client)...)
	specs = append(specs, snippetnotes.ActionSpecs(client)...)
	specs = append(specs, awardemoji.SnippetActionSpecs(client)...)
	return actionSpecGroup("gitlab_snippet", specs)
}

// buildStorageMoveActionSpecs contributes the gitlab_storage_move catalog
// group. Project and snippet storage moves are on every instance; group storage
// moves are marked for an Enterprise Edition build by their own package. All
// are collected here and gated by the central filter.
func buildStorageMoveActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 18)
	specs = append(specs, projectstoragemoves.ActionSpecs(client)...)
	specs = append(specs, snippetstoragemoves.ActionSpecs(client)...)
	specs = append(specs, groupstoragemoves.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_storage_move", specs)
}

// buildTagActionSpecs contributes the gitlab_tag catalog group.
func buildTagActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_tag", tags.ActionSpecs(client))
}

// buildTemplateActionSpecs contributes the gitlab_template catalog group
// by merging CI lint, CI YAML, Dockerfile, gitignore, license, and
// project template specs.
func buildTemplateActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 12)
	specs = append(specs, cilint.ActionSpecs(client)...)
	specs = append(specs, ciyamltemplates.ActionSpecs(client)...)
	specs = append(specs, dockerfiletemplates.ActionSpecs(client)...)
	specs = append(specs, gitignoretemplates.ActionSpecs(client)...)
	specs = append(specs, licensetemplates.ActionSpecs(client)...)
	specs = append(specs, projecttemplates.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_template", specs)
}

// buildUserActionSpecs contributes the gitlab_user catalog group. All user
// sub-resources are collected unconditionally; the central tier filter gates
// any paid ones by their Edition.
func buildUserActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	specs := make([]toolutil.ActionSpec, 0, 75)
	specs = append(specs, users.ActionSpecs(client)...)
	specs = append(specs, todos.ActionSpecs(client)...)
	specs = append(specs, events.UserActionSpecs(client)...)
	specs = append(specs, notifications.ActionSpecs(client)...)
	specs = append(specs, keys.ActionSpecs(client)...)
	specs = append(specs, namespaces.ActionSpecs(client)...)
	specs = append(specs, avatar.ActionSpecs(client)...)
	specs = append(specs, usergpgkeys.ActionSpecs(client)...)
	specs = append(specs, useremails.ActionSpecs(client)...)
	specs = append(specs, impersonationtokens.ActionSpecs(client)...)
	return actionSpecGroup("gitlab_user", specs)
}

// buildVirtualRegistryActionSpecs contributes the gitlab_virtual_registry
// Enterprise catalog group: the container, Maven and npm virtual registries
// of a top-level group, which GitLab sells from Premium.
func buildVirtualRegistryActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_virtual_registry", editionTaggedSpecs(virtualregistry.ActionSpecs(client), editionPremium))
}

// buildVulnerabilityActionSpecs contributes the gitlab_vulnerability
// Enterprise catalog group.
func buildVulnerabilityActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_vulnerability", editionTaggedSpecs(vulnerabilities.ActionSpecs(client), editionUltimate))
}

// buildWikiActionSpecs contributes the gitlab_wiki catalog group.
func buildWikiActionSpecs(client *gitlabclient.Client) []ActionSpecGroup {
	return actionSpecGroup("gitlab_wiki", wikis.ActionSpecs(client))
}

// actionSpecGroup wraps specs into a single [ActionSpecGroup] with the
// catalog group metadata derived from the tool name. Returns nil when
// specs is empty so the catalog builder treats the group as absent.
func actionSpecGroup(toolName string, specs []toolutil.ActionSpec) []ActionSpecGroup {
	return actionSpecGroupWithDescription(toolName, "", specs)
}

// actionSpecGroupWithDescription is [actionSpecGroup] for the groups that
// document their own actions instead of taking the curated snapshot text. An
// empty description leaves the field unset, which is what makes
// [groupFromActionSpecGroup] fall back to [catalogGroupDescription].
//
// The description is a parameter rather than an assignment to the returned
// slice because that slice is nil for an empty spec set: each caller that
// wrote to groups[0] had to guard against that first, and no input reaches the
// guard, since every domain's ActionSpecs is compiled in and non-empty. One
// emptiness check, here, decides both.
func actionSpecGroupWithDescription(toolName, description string, specs []toolutil.ActionSpec) []ActionSpecGroup {
	if len(specs) == 0 {
		return nil
	}
	return []ActionSpecGroup{{
		ToolName:               toolName,
		Description:            description,
		ReadOnly:               catalogGroupReadOnly(specs),
		Icons:                  catalogGroupIcons(toolName),
		CapabilityRequirements: catalogGroupCapabilityRequirements(toolName),
		FormatResult:           catalogGroupFormatResult(toolName),
		Actions:                specs,
		OwnerPackage:           "tools",
		SurfaceKind:            catalogGroupSurfaceKind(toolName),
	}}
}

// actionSpecGroupsByTool groups specs by tool name, validates that each
// group has a non-blank tool name, and that every spec has a non-blank
// and non-duplicate action name. Returns a copy of the specs sorted by
// action name per tool, joined with errors.Join so callers can surface
// every validation issue in a single round-trip.
func actionSpecGroupsByTool(groups []ActionSpecGroup) (map[string][]toolutil.ActionSpec, error) {
	byTool := make(map[string][]toolutil.ActionSpec, len(groups))
	var errs []error
	for _, group := range groups {
		toolName := strings.TrimSpace(group.ToolName)
		if toolName == "" {
			errs = append(errs, errors.New("action spec group tool name is required"))
			continue
		}
		byTool[toolName] = append(byTool[toolName], toolutil.CloneActionSpecs(group.Actions)...)
	}
	for toolName, specs := range byTool {
		seen := make(map[string]struct{}, len(specs))
		for _, spec := range specs {
			name := strings.TrimSpace(spec.Name)
			if name == "" {
				errs = append(errs, fmt.Errorf("%s: action spec name is required", toolName))
				continue
			}
			if _, exists := seen[name]; exists {
				errs = append(errs, fmt.Errorf("%s: duplicate action spec %q", toolName, name))
				continue
			}
			seen[name] = struct{}{}
		}
		sort.SliceStable(specs, func(left, right int) bool {
			return specs[left].Name < specs[right].Name
		})
		byTool[toolName] = specs
	}
	return byTool, errors.Join(errs...)
}

// sortedActionSpecGroups returns a defensive copy of groups sorted by
// ToolName. Returns nil for an empty or nil input so callers can use
// the result as a drop-in replacement for the original.
func sortedActionSpecGroups(groups []ActionSpecGroup) []ActionSpecGroup {
	if len(groups) == 0 {
		return nil
	}
	out := append([]ActionSpecGroup(nil), groups...)
	sort.SliceStable(out, func(left, right int) bool {
		return out[left].ToolName < out[right].ToolName
	})
	return out
}

// fillScopeGuidanceInGroups walks every spec in every group and applies
// [toolutil.FillScopeParameterGuidanceSingle]. Callers that bypass the
// tier filter (e.g. the discovery auditor and the unit-test suites that
// inspect raw action specs) rely on this so the
// missing_parameter_guidance check sees the canonical defaults. The catalog
// path re-applies FillScopeParameterGuidanceSingle after tier pruning
// inside [filterActionSpecGroupsByTier], which is idempotent.
func fillScopeGuidanceInGroups(groups []ActionSpecGroup) []ActionSpecGroup {
	for gi := range groups {
		for si := range groups[gi].Actions {
			groups[gi].Actions[si] = toolutil.FillScopeParameterGuidanceSingle(groups[gi].Actions[si])
		}
	}
	return groups
}
