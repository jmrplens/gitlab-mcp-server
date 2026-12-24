// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliancepolicy

import (
	"maps"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionSpecs returns canonical specs for compliance policy setting actions
// and the policy store's.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		compliancePolicyReadSpec("get", toolutil.RouteAction(client, Get), "gitlab_get_compliance_policy_settings"),
		compliancePolicyUpdateSpec("update", toolutil.RouteAction(client, Update), "gitlab_update_compliance_policy_settings"),
		policyStoreReadSpec("store_trigger_list", toolutil.RouteAction(client, ListTriggers), toolStoreTriggerList),
		policyStoreReadSpec("store_action_list", toolutil.RouteAction(client, ListActionKinds), toolStoreActionList),
		policyStoreReadSpec("store_rule_list", toolutil.RouteAction(client, ListRuleKinds), toolStoreRuleList),
		policyStoreReadSpec("store_tool_call_snapshot", toolutil.RouteAction(client, GetToolCallSnapshot), toolStoreToolCallSnapshot),
		policyStoreListSpec("store_group_list", toolutil.RouteAction(client, ListGroupPolicies), toolStoreGroupList),
		policyStoreReadSpec("store_group_get", toolutil.RouteAction(client, GetGroupPolicy), toolStoreGroupGet),
		policyStoreCreateSpec("store_group_create", toolutil.RouteAction(client, CreateGroupPolicy), toolStoreGroupCreate),
		policyStoreUpdateSpec("store_group_update", toolutil.RouteAction(client, UpdateGroupPolicy), toolStoreGroupUpdate),
		policyStoreDeleteSpec("store_group_delete", toolutil.DestructiveVoidAction(client, DeleteGroupPolicy), toolStoreGroupDelete),
		policyStoreListSpec("store_organization_list", toolutil.RouteAction(client, ListOrganizationPolicies), toolStoreOrganizationList),
		policyStoreReadSpec("store_organization_get", toolutil.RouteAction(client, GetOrganizationPolicy), toolStoreOrganizationGet),
		policyStoreCreateSpec("store_organization_create", toolutil.RouteAction(client, CreateOrganizationPolicy), toolStoreOrganizationCreate),
		policyStoreUpdateSpec("store_organization_update", toolutil.RouteAction(client, UpdateOrganizationPolicy), toolStoreOrganizationUpdate),
		policyStoreDeleteSpec("store_organization_delete", toolutil.DestructiveVoidAction(client, DeleteOrganizationPolicy), toolStoreOrganizationDelete),
	}
}

func compliancePolicyReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, compliancePolicyOptions(name, individualTool))
}

func compliancePolicyUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, compliancePolicyOptions(name, individualTool))
}

func compliancePolicyOptions(actionName, individualTool string) toolutil.ActionSpecOptions {
	usage := "Read the instance-level compliance policy settings to discover which namespace hosts the centralized compliance security policy (CSP) project. Use this before updating to confirm the current CSP namespace binding."
	aliases := []string{
		individualTool,
		"get compliance policy settings",
		"show compliance framework settings",
		"view csp namespace",
		"read security policy settings",
		"compliance policy configuration",
	}
	guidance := map[string]toolutil.ParameterGuidance{}
	description := "Get the instance compliance policy settings. Returns: the centralized compliance security policy (CSP) namespace ID, or unset when no namespace hosts the compliance policy project. See also: gitlab_update_compliance_policy_settings, gitlab_group_get."
	related := []string{"compliance_policy.update", "group.get"}

	if actionName == "update" {
		usage = "Bind the centralized compliance security policy (CSP) project to a top-level group namespace so its compliance frameworks and security policies apply instance-wide, or pass 0 to remove the binding. Requires an administrator and an Ultimate license. Every change locks the setting for ten minutes, and GitLab refuses a second change inside that time."
		aliases = []string{
			individualTool,
			"set csp namespace",
			"update compliance framework settings",
			"bind compliance security policy project",
			"change compliance policy namespace",
			"configure security policy namespace",
		}
		guidance["csp_namespace_id"] = toolutil.ParameterGuidance{
			SemanticRole:     "compliance_namespace_id",
			ValueSource:      "ID of an existing top-level group namespace that should host the compliance security policy (CSP) project.",
			ExampleBinding:   "params.csp_namespace_id:200",
			CommonConfusions: []string{"Use a top-level group namespace ID, not a project ID or a subgroup. Pass 0 to remove the binding: GitLab requires the field on every update, so leaving it out is refused rather than read as a removal."},
		}
		description = "Update the instance compliance policy settings. Returns: the compliance policy settings with the newly bound centralized compliance security policy (CSP) namespace ID. See also: gitlab_get_compliance_policy_settings, gitlab_group_get."
		related = []string{"compliance_policy.get", "group.get"}
	}

	return toolutil.ActionSpecOptions{
		Aliases:           aliases,
		Tags:              []string{"compliance", "policy"},
		Usage:             usage,
		RelatedActions:    related,
		ParameterGuidance: guidance,
		OpenWorld:         true,
		Edition:           "premium",
		OwnerPackage:      "compliancepolicy",
		IndividualTool: toolutil.IndividualToolSpec{
			Name:        individualTool,
			Title:       toolutil.TitleFromName(individualTool),
			Description: description,
		},
	}
}

// The individual tools of the policy store, domain-first.
const (
	toolStoreTriggerList        = "gitlab_compliance_policy_store_trigger_list"
	toolStoreActionList         = "gitlab_compliance_policy_store_action_list"
	toolStoreRuleList           = "gitlab_compliance_policy_store_rule_list"
	toolStoreToolCallSnapshot   = "gitlab_compliance_policy_store_tool_call_snapshot"
	toolStoreGroupList          = "gitlab_compliance_policy_store_group_list"
	toolStoreGroupGet           = "gitlab_compliance_policy_store_group_get"
	toolStoreGroupCreate        = "gitlab_compliance_policy_store_group_create"
	toolStoreGroupUpdate        = "gitlab_compliance_policy_store_group_update"
	toolStoreGroupDelete        = "gitlab_compliance_policy_store_group_delete"
	toolStoreOrganizationList   = "gitlab_compliance_policy_store_organization_list"
	toolStoreOrganizationGet    = "gitlab_compliance_policy_store_organization_get"
	toolStoreOrganizationCreate = "gitlab_compliance_policy_store_organization_create"
	toolStoreOrganizationUpdate = "gitlab_compliance_policy_store_organization_update"
	toolStoreOrganizationDelete = "gitlab_compliance_policy_store_organization_delete"
)

// The values GitLab's params accept (ee/lib/api/govern/policies.rb): the
// lifecycle states a policy is in, the one more a listing filters by, and
// the enforcement modes.
var (
	policyLifecycleStates     = []string{"active", "disabled"}
	policyListLifecycleStates = []string{"active", "disabled", "all"}
	policyModes               = []string{"audit", "warn", "enforce"}
)

// The kinds a rule and an action of a policy may be, which the four writes
// declare at GitLab 19.7.0-ee, with calendar and environment for an older
// instance: the writes of 19.3 to 19.6 take both, and those of 19.7 refuse
// them although the rule catalog still lists them (UNEVALUATED_RULE_TYPES in
// the policy store's base_service.rb).
var (
	policyRuleKinds   = []string{"custom", "setting_validation", "ai_tool_call_control", "calendar", "environment"}
	policyActionKinds = []string{"block", "require_approval", "set_setting", "log_audit_trail", "ask_user"}
)

// policyTriggers are the triggers a policy responds to, Triggers::ALL of the
// gitlab-policy-store gem at GitLab 19.7.0-ee. The last three carry no group,
// and GitLab refuses a group policy written with one from 19.6 on
// (NAMESPACE_SCOPED_TYPES in the gem). The group writes publish them all the
// same, because 19.5, the first release with those routes, has no other
// trigger.
var policyTriggers = []string{
	"project.before_settings_update", "project.after_create", "project.after_transfer", "ai_agent.before_tool_call",
	"deployment_requested", "environment_advanced", "deployment_promoted",
}

// policyWriteOverrides returns the closed values a create and an update
// share.
func policyWriteOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaEnumOverride("mode", policyModes...),
		toolutil.SchemaEnumOverride("lifecycle_state", policyLifecycleStates...),
		toolutil.SchemaEnumOverride("trigger_type", policyTriggers...),
		toolutil.SchemaEnumOverride("rules.type", policyRuleKinds...),
		toolutil.SchemaEnumOverride("actions.type", policyActionKinds...),
	}
}

// policyStoreReadSpec builds a read of the policy store: a catalog or one
// policy.
func policyStoreReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, policyStoreOptions(individualTool))
}

// policyStoreListSpec builds a policy listing, whose lifecycle_state takes
// the two states a policy is in and all.
func policyStoreListSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := policyStoreOptions(individualTool)
	options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		toolutil.SchemaEnumOverride("lifecycle_state", policyListLifecycleStates...),
		toolutil.SchemaEnumOverride("trigger_type", policyTriggers...),
	}
	return toolutil.NewReadActionSpec(name, route, options)
}

// policyStoreCreateSpec builds the creation of a policy.
func policyStoreCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := policyStoreOptions(individualTool)
	options.InputSchemaOverrides = policyWriteOverrides()
	return toolutil.NewCreateActionSpec(name, route, options)
}

// policyStoreUpdateSpec builds the change of a policy, which names at least
// one thing to change: GitLab answers a body naming none with 400
// (at_least_one_of), so the handler refuses it before sending anything.
func policyStoreUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := policyStoreOptions(individualTool)
	options.InputSchemaOverrides = append(policyWriteOverrides(),
		toolutil.SchemaAnyOfRequired("name", "description", "trigger_type", "rules", "actions", "mode", "lifecycle_state", "policy_scope", "scope_rego"))
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// policyStoreDeleteSpec builds the deletion of a policy, destructive because
// no call brings a deleted policy back.
func policyStoreDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, policyStoreOptions(individualTool))
}

// policyStoreOptions fills the metadata of one policy store action from
// policyStoreMeta. Every action is Ultimate (doc/api/policy_store.md), which
// the catalog group's tier states as well.
func policyStoreOptions(individualTool string) toolutil.ActionSpecOptions {
	meta := policyStoreMeta[individualTool]
	return toolutil.ActionSpecOptions{
		Aliases:           append([]string{individualTool}, meta.aliases...),
		Tags:              []string{"compliance", "policy", "policy_store"},
		Usage:             meta.usage,
		RelatedActions:    meta.related,
		ParameterGuidance: meta.guidance,
		OpenWorld:         true,
		Edition:           "ultimate",
		OwnerPackage:      "compliancepolicy",
		IndividualTool: toolutil.IndividualToolSpec{
			Name:        individualTool,
			Title:       toolutil.TitleFromName(individualTool),
			Description: meta.description,
		},
	}
}

// policyStoreActionMeta is the discovery metadata of one policy store action.
type policyStoreActionMeta struct {
	usage       string
	aliases     []string
	related     []string
	description string
	guidance    map[string]toolutil.ParameterGuidance
}

// The canonical IDs of the policy store actions, as hints and related lists
// name them.
const (
	actionStoreTriggerList        = "compliance_policy.store_trigger_list"
	actionStoreActionList         = "compliance_policy.store_action_list"
	actionStoreRuleList           = "compliance_policy.store_rule_list"
	actionStoreGroupList          = "compliance_policy.store_group_list"
	actionStoreGroupGet           = "compliance_policy.store_group_get"
	actionStoreGroupCreate        = "compliance_policy.store_group_create"
	actionStoreGroupUpdate        = "compliance_policy.store_group_update"
	actionStoreGroupDelete        = "compliance_policy.store_group_delete"
	actionStoreOrganizationList   = "compliance_policy.store_organization_list"
	actionStoreOrganizationGet    = "compliance_policy.store_organization_get"
	actionStoreOrganizationCreate = "compliance_policy.store_organization_create"
	actionStoreOrganizationUpdate = "compliance_policy.store_organization_update"
	actionStoreOrganizationDelete = "compliance_policy.store_organization_delete"
)

// policyStoreExperiment is what every policy store usage says about the
// switches it depends on.
const policyStoreExperiment = " The policy store is an Ultimate experiment: GitLab answers 404 unless the security_policies_v2 feature flag and the instance's policy store setting are on and the organization (or the group's top-level group) has opted in."

// The guidance of the parameters that name a scope or a policy.
var (
	storeGroupGuidance = toolutil.ParameterGuidance{
		SemanticRole:     "group_id",
		ValueSource:      "Numeric ID or full path of the group whose policy store is read or changed. A subgroup follows its top-level group's opt-in.",
		ExampleBinding:   `params.group_id:"my-group"`,
		CommonConfusions: []string{"A group policy belongs to the group's organization too: an organization listing with namespace_ids shows it beside the organization-wide ones."},
	}
	storeOrganizationGuidance = toolutil.ParameterGuidance{
		SemanticRole:     "organization_id",
		ValueSource:      "Numeric ID of the organization. A self-managed instance's default organization is 1.",
		ExampleBinding:   "params.organization_id:1",
		CommonConfusions: []string{"An organization is not a group: pass the organization's ID, not a group or namespace ID."},
	}
	storePolicyGuidance = toolutil.ParameterGuidance{
		SemanticRole:   "policy_id",
		ValueSource:    "The id of a policy from the scope's policy listing.",
		ExampleBinding: "params.policy_id:1",
		CommonConfusions: []string{
			"A policy is found within its scope: an organization policy's ID is not found under a group, and a group policy's is found under its own group.",
		},
	}
	storeTriggerGuidance = toolutil.ParameterGuidance{
		SemanticRole:   "policy_trigger",
		ValueSource:    "An id compliance_policy.store_trigger_list returns.",
		ExampleBinding: `params.trigger_type:"project.after_create"`,
		CommonConfusions: []string{
			"From GitLab 19.6 a group policy takes only the triggers that carry the group hierarchy: the three project ones and, from 19.7, the AI agent tool call one. GitLab 19.5 has only the deployment and environment triggers, and takes them on a group policy.",
			"The AI agent tool call trigger is listed only where the ai_agent_tool_call_policies feature flag is on for the whole instance, and its policies take mode enforce alone.",
		},
	}
	storeRulesGuidance = toolutil.ParameterGuidance{
		SemanticRole:   "policy_rules",
		ValueSource:    "Entries of {type, value}: type an id compliance_policy.store_rule_list returns, value Rego source as a string for a custom rule and an object for any other kind.",
		ExampleBinding: `params.rules:[{"type":"custom","value":"package governance"}]`,
		CommonConfusions: []string{
			"At most 5 entries of 4096 bytes each. A custom rule whose Rego does not parse is refused with its position.",
			"Releases before GitLab 19.7 take the calendar and environment kinds. GitLab 19.7 still lists both and refuses a policy written with either, so an update there of a policy that already has one leaves rules out to keep it.",
			"From GitLab 19.7 an update refuses an empty rules list, which 19.6 stored.",
		},
	}
	storeActionsGuidance = toolutil.ParameterGuidance{
		SemanticRole:   "policy_actions",
		ValueSource:    "Entries of {type, value}: type an id compliance_policy.store_action_list returns, value an object.",
		ExampleBinding: `params.actions:[{"type":"block"}]`,
		CommonConfusions: []string{
			"These are the actions the policy takes, not MCP actions, and at most 5 entries.",
			"ask_user, from GitLab 19.7, goes only with the AI agent tool call trigger, which takes no other action than it and block.",
		},
	}
)

// storeGroupPolicyGuidance and storeOrganizationPolicyGuidance name one
// policy of each scope.
var (
	storeGroupPolicyGuidance        = map[string]toolutil.ParameterGuidance{"group_id": storeGroupGuidance, "policy_id": storePolicyGuidance}
	storeOrganizationPolicyGuidance = map[string]toolutil.ParameterGuidance{"organization_id": storeOrganizationGuidance, "policy_id": storePolicyGuidance}
)

// storeWriteGuidance adds the guidance of a policy's trigger, rules and
// actions to the guidance of its scope.
func storeWriteGuidance(scope map[string]toolutil.ParameterGuidance) map[string]toolutil.ParameterGuidance {
	out := map[string]toolutil.ParameterGuidance{
		"trigger_type": storeTriggerGuidance,
		"rules":        storeRulesGuidance,
		"actions":      storeActionsGuidance,
	}
	maps.Copy(out, scope)
	return out
}

// policyStoreMeta holds the discovery metadata of every policy store action,
// keyed by its individual tool.
var policyStoreMeta = map[string]policyStoreActionMeta{
	toolStoreTriggerList: {
		usage:       "List the triggers a security policy of the policy store can respond to, each with its id, name and kind (a gate is evaluated before the change and can stop it, an event after it). Use the id as trigger_type when creating a policy." + policyStoreExperiment,
		aliases:     []string{"list policy store triggers", "security policy triggers", "what can a policy respond to"},
		related:     []string{actionStoreActionList, actionStoreRuleList, actionStoreGroupCreate, actionStoreOrganizationCreate},
		description: "List the triggers a policy store security policy can respond to. Returns: each trigger's id, name and kind (gate or event). See also: gitlab_compliance_policy_store_action_list, gitlab_compliance_policy_store_rule_list.",
	},
	toolStoreActionList: {
		usage:       "List the actions a security policy of the policy store can take, each with its id and name. Use the id as the type of an entry of actions when creating or updating a policy." + policyStoreExperiment,
		aliases:     []string{"list policy store actions", "security policy action kinds", "what can a policy do"},
		related:     []string{actionStoreTriggerList, actionStoreRuleList, actionStoreGroupCreate, actionStoreOrganizationCreate},
		description: "List the actions a policy store security policy can take. Returns: each action's id and name. See also: gitlab_compliance_policy_store_trigger_list, gitlab_compliance_policy_store_rule_list.",
	},
	toolStoreRuleList: {
		usage:       "List the rule kinds a security policy of the policy store can be built from, each with its id and name. Use the id as the type of an entry of rules when creating or updating a policy." + policyStoreExperiment,
		aliases:     []string{"list policy store rules", "security policy rule kinds", "what rules can a policy use"},
		related:     []string{actionStoreTriggerList, actionStoreActionList, actionStoreGroupCreate, actionStoreOrganizationCreate},
		description: "List the rule kinds a policy store security policy can be built from. Returns: each rule kind's id and name. See also: gitlab_compliance_policy_store_trigger_list, gitlab_compliance_policy_store_action_list.",
	},
	toolStoreToolCallSnapshot: {
		usage:       "Read the AI agent tool call policies GitLab enforces on a project, compiled into regular expressions a coding agent can match its own commands, file operations and MCP calls against, with the action each takes (block or ask_user) and the rules only GitLab can evaluate. Requires at least the Developer role, GitLab 19.7 and later, the policy store experiment of the project's top-level group and the ai_tool_call_policy_snapshot feature flag.",
		aliases:     []string{"ai tool call policies of a project", "agent tool call policy snapshot", "which commands does policy block for agents"},
		related:     []string{actionStoreGroupList, actionStoreOrganizationList, actionStoreRuleList},
		description: "Read the AI agent tool call policies enforced on a project as patterns (Ultimate, experiment). Returns: each policy with its action, message and rules, and the rules only GitLab evaluates. See also: gitlab_compliance_policy_store_group_list, gitlab_compliance_policy_store_rule_list.",
	},
	toolStoreGroupList: {
		usage:       "List the security policies a group stores in the policy store, filtered by trigger_type and lifecycle_state (active by default, disabled or all), with pagination that says whether another page follows and never a total: GitLab 19.7 and later name the next page in next_page_token, passed back as page_token, and refuse page. Requires the Owner role, an auditor or an administrator." + policyStoreExperiment,
		aliases:     []string{"list group security policies", "group policy store", "show policies of a group"},
		related:     []string{actionStoreGroupGet, actionStoreGroupCreate, actionStoreOrganizationList, actionStoreTriggerList},
		description: "List the policy store security policies of a group. Returns: each policy's id, name, trigger, mode, lifecycle state and version, with pagination. See also: gitlab_compliance_policy_store_group_get, gitlab_compliance_policy_store_group_create.",
		guidance:    map[string]toolutil.ParameterGuidance{"group_id": storeGroupGuidance, "trigger_type": storeTriggerGuidance},
	},
	toolStoreGroupGet: {
		usage:       "Read one security policy of a group's policy store by policy_id: its trigger, rules, actions, scope, the Rego GitLab compiled and its version." + policyStoreExperiment,
		aliases:     []string{"get group security policy", "show group policy", "read policy store policy of a group"},
		related:     []string{actionStoreGroupList, actionStoreGroupUpdate, actionStoreGroupDelete},
		description: "Get one policy store security policy of a group. Returns: the policy with its trigger, rules, actions, scope, compiled Rego, mode, lifecycle state and version. See also: gitlab_compliance_policy_store_group_list, gitlab_compliance_policy_store_group_update.",
		guidance:    storeGroupPolicyGuidance,
	},
	toolStoreGroupCreate: {
		usage:       "Create a security policy in a group's policy store: a name, a trigger_type that carries the group hierarchy (Project settings change requested, Project created, Project transferred or, from GitLab 19.7, AI agent tool call requested) or, on GitLab 19.5 alone, a deployment or environment one, at least one rule, and optionally actions, mode (warn by default), lifecycle_state and policy_scope or scope_rego. Requires the Owner role or an administrator. Read the catalogs first for the ids." + policyStoreExperiment,
		aliases:     []string{"create group security policy", "add policy to group policy store", "new group policy"},
		related:     []string{actionStoreTriggerList, actionStoreRuleList, actionStoreActionList, actionStoreGroupList, actionStoreGroupUpdate},
		description: "Create a policy store security policy in a group. Returns: the created policy with its compiled Rego and version 1. See also: gitlab_compliance_policy_store_trigger_list, gitlab_compliance_policy_store_group_list.",
		guidance:    storeWriteGuidance(map[string]toolutil.ParameterGuidance{"group_id": storeGroupGuidance}),
	},
	toolStoreGroupUpdate: {
		usage:       "Change a security policy of a group's policy store by policy_id. Name at least one of name, description, trigger_type, rules, actions, mode, lifecycle_state, policy_scope or scope_rego. What is left out stays, rules and actions replace the stored lists, and a change raises the version by one. Requires the Owner role or an administrator." + policyStoreExperiment,
		aliases:     []string{"update group security policy", "change group policy", "disable group policy"},
		related:     []string{actionStoreGroupGet, actionStoreGroupList, actionStoreGroupDelete},
		description: "Update a policy store security policy of a group. Returns: the policy as stored after the change, with its version. See also: gitlab_compliance_policy_store_group_get, gitlab_compliance_policy_store_group_delete.",
		guidance:    storeWriteGuidance(storeGroupPolicyGuidance),
	},
	toolStoreGroupDelete: {
		usage:       "Delete a security policy from a group's policy store by policy_id. Destructive: confirm with the user first. Setting lifecycle_state to disabled through compliance_policy.store_group_update keeps the policy instead. Requires the Owner role or an administrator." + policyStoreExperiment,
		aliases:     []string{"delete group security policy", "remove group policy", "drop policy from group policy store"},
		related:     []string{actionStoreGroupList, actionStoreGroupUpdate},
		description: "Delete a policy store security policy of a group. Requires confirmation. Returns: a success confirmation. See also: gitlab_compliance_policy_store_group_list, gitlab_compliance_policy_store_group_update.",
		guidance:    storeGroupPolicyGuidance,
	},
	toolStoreOrganizationList: {
		usage:       "List the security policies an organization stores in the policy store, filtered by trigger_type, lifecycle_state (active by default, disabled or all) and namespace_ids (a group and its ancestors, which adds their group policies to the organization-wide ones), with pagination that says whether another page follows and never a total: GitLab 19.7 and later name the next page in next_page_token, passed back as page_token, and refuse page. Requires owning the organization or an administrator." + policyStoreExperiment,
		aliases:     []string{"list organization security policies", "organization policy store", "show policies of an organization"},
		related:     []string{actionStoreOrganizationGet, actionStoreOrganizationCreate, actionStoreGroupList, actionStoreTriggerList},
		description: "List the policy store security policies of an organization. Returns: each policy's id, name, trigger, mode, lifecycle state and version, with pagination. See also: gitlab_compliance_policy_store_organization_get, gitlab_compliance_policy_store_organization_create.",
		guidance: map[string]toolutil.ParameterGuidance{
			"organization_id": storeOrganizationGuidance,
			"trigger_type":    storeTriggerGuidance,
			"namespace_ids": {
				SemanticRole:     "namespace_ids",
				ValueSource:      "IDs of a group and its ancestors, up to 21.",
				ExampleBinding:   "params.namespace_ids:[7,12]",
				CommonConfusions: []string{"These narrow the group policies listed beside the organization-wide ones. They do not list another organization's policies."},
			},
		},
	},
	toolStoreOrganizationGet: {
		usage:       "Read one security policy of an organization's policy store by policy_id: its trigger, rules, actions, scope, the Rego GitLab compiled and its version." + policyStoreExperiment,
		aliases:     []string{"get organization security policy", "show organization policy", "read policy store policy of an organization"},
		related:     []string{actionStoreOrganizationList, actionStoreOrganizationUpdate, actionStoreOrganizationDelete},
		description: "Get one policy store security policy of an organization. Returns: the policy with its trigger, rules, actions, scope, compiled Rego, mode, lifecycle state and version. See also: gitlab_compliance_policy_store_organization_list, gitlab_compliance_policy_store_organization_update.",
		guidance:    storeOrganizationPolicyGuidance,
	},
	toolStoreOrganizationCreate: {
		usage:       "Create an organization-wide security policy in the policy store: a name unique in the organization, a trigger_type, at least one rule, and optionally actions, mode (warn by default), lifecycle_state and policy_scope or scope_rego. Requires owning the organization or an administrator, and GitLab.com refuses one in its default organization. Read the catalogs first for the ids." + policyStoreExperiment,
		aliases:     []string{"create organization security policy", "add organization-wide policy", "new organization policy"},
		related:     []string{actionStoreTriggerList, actionStoreRuleList, actionStoreActionList, actionStoreOrganizationList, actionStoreOrganizationUpdate},
		description: "Create a policy store security policy in an organization. Returns: the created policy with its compiled Rego and version 1. See also: gitlab_compliance_policy_store_trigger_list, gitlab_compliance_policy_store_organization_list.",
		guidance:    storeWriteGuidance(map[string]toolutil.ParameterGuidance{"organization_id": storeOrganizationGuidance}),
	},
	toolStoreOrganizationUpdate: {
		usage:       "Change a security policy of an organization's policy store by policy_id. Name at least one of name, description, trigger_type, rules, actions, mode, lifecycle_state, policy_scope or scope_rego. What is left out stays, rules and actions replace the stored lists, and a change raises the version by one. Requires owning the organization or an administrator." + policyStoreExperiment,
		aliases:     []string{"update organization security policy", "change organization policy", "disable organization policy"},
		related:     []string{actionStoreOrganizationGet, actionStoreOrganizationList, actionStoreOrganizationDelete},
		description: "Update a policy store security policy of an organization. Returns: the policy as stored after the change, with its version. See also: gitlab_compliance_policy_store_organization_get, gitlab_compliance_policy_store_organization_delete.",
		guidance:    storeWriteGuidance(storeOrganizationPolicyGuidance),
	},
	toolStoreOrganizationDelete: {
		usage:       "Delete a security policy from an organization's policy store by policy_id. Destructive: confirm with the user first. Setting lifecycle_state to disabled through compliance_policy.store_organization_update keeps the policy instead. Requires owning the organization or an administrator." + policyStoreExperiment,
		aliases:     []string{"delete organization security policy", "remove organization policy", "drop policy from organization policy store"},
		related:     []string{actionStoreOrganizationList, actionStoreOrganizationUpdate},
		description: "Delete a policy store security policy of an organization. Requires confirmation. Returns: a success confirmation. See also: gitlab_compliance_policy_store_organization_list, gitlab_compliance_policy_store_organization_update.",
		guidance:    storeOrganizationPolicyGuidance,
	},
}
