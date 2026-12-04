// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package adminspecs

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/clusteragents"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/errortracking"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/securefiles"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/terraformstates"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The licensing tier the agent URL configurations need: GitLab mounts them
// behind the cluster_receptive_agents licensed feature, an Ultimate one
// (ee/lib/api/clusters/agent_url_configurations.rb).
const editionUltimate = "ultimate"

// The actions of a project's infrastructure the specs below cross-link.
const (
	actionTerraformStateDownload  = "admin.terraform_state_download"
	actionTerraformStateVersionDl = "admin.terraform_state_version_download"
	actionTerraformStateWrite     = "admin.terraform_state_write"
	actionTerraformRuleList       = "admin.terraform_state_protection_rule_list"
	actionTerraformRuleCreate     = "admin.terraform_state_protection_rule_create"
	actionTerraformRuleUpdate     = "admin.terraform_state_protection_rule_update"
	actionTerraformRuleDelete     = "admin.terraform_state_protection_rule_delete"
	actionURLConfigList           = "admin.cluster_agent_url_config_list"
	actionURLConfigGet            = "admin.cluster_agent_url_config_get"
	actionURLConfigCreate         = "admin.cluster_agent_url_config_create"
	actionURLConfigDelete         = "admin.cluster_agent_url_config_delete"
)

// The individual tools of a project's infrastructure, which key the metadata
// below.
const (
	toolTerraformStateDownload  = "gitlab_admin_terraform_state_download"
	toolTerraformStateVersionDl = "gitlab_admin_terraform_state_version_download"
	toolTerraformStateWrite     = "gitlab_admin_terraform_state_write"
	toolTerraformRuleList       = "gitlab_admin_terraform_state_protection_rule_list"
	toolTerraformRuleCreate     = "gitlab_admin_terraform_state_protection_rule_create"
	toolTerraformRuleUpdate     = "gitlab_admin_terraform_state_protection_rule_update"
	toolTerraformRuleDelete     = "gitlab_admin_terraform_state_protection_rule_delete"
	toolSecureFileDownload      = "gitlab_admin_secure_file_download"
	toolErrTrackingCreate       = "gitlab_admin_error_tracking_create_settings"
	toolURLConfigList           = "gitlab_admin_cluster_agent_url_config_list"
	toolURLConfigGet            = "gitlab_admin_cluster_agent_url_config_get"
	toolURLConfigCreate         = "gitlab_admin_cluster_agent_url_config_create"
	toolURLConfigDelete         = "gitlab_admin_cluster_agent_url_config_delete"
)

// projectInfraSpecs returns the admin actions of a project's infrastructure
// issue 1954 reached: the Terraform state downloads, write and protection
// rules, the secure file download, the creation of error tracking settings
// and the URL configurations of an agent for Kubernetes.
func projectInfraSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		adminReadSpec("terraform_state_download", ownerTerraformStates, toolutil.RouteAction(client, terraformstates.Download), toolTerraformStateDownload),
		adminReadSpec("terraform_state_version_download", ownerTerraformStates, toolutil.RouteAction(client, terraformstates.DownloadVersion), toolTerraformStateVersionDl),
		terraformStateWriteSpec(client),
		adminReadSpec("terraform_state_protection_rule_list", ownerTerraformStates, toolutil.RouteAction(client, terraformstates.ListProtectionRules), toolTerraformRuleList),
		terraformRuleSpec(toolutil.NewCreateActionSpec, "terraform_state_protection_rule_create", toolutil.RouteAction(client, terraformstates.CreateProtectionRule), toolTerraformRuleCreate),
		terraformRuleSpec(toolutil.NewUpdateActionSpec, "terraform_state_protection_rule_update", toolutil.RouteAction(client, terraformstates.UpdateProtectionRule), toolTerraformRuleUpdate),
		adminDeleteSpec("terraform_state_protection_rule_delete", ownerTerraformStates, toolutil.DestructiveAction(client, terraformstates.DeleteProtectionRule), toolTerraformRuleDelete),
		adminReadSpec("secure_file_download", ownerSecureFiles, toolutil.RouteAction(client, securefiles.Download), toolSecureFileDownload),
		adminUpdateSpec("error_tracking_create_settings", ownerErrorTracking, toolutil.RouteAction(client, errortracking.CreateSettings), toolErrTrackingCreate),
		ultimateSpec(adminReadSpec("cluster_agent_url_config_list", ownerClusterAgents, toolutil.RouteAction(client, clusteragents.ListURLConfigs), toolURLConfigList)),
		ultimateSpec(adminReadSpec("cluster_agent_url_config_get", ownerClusterAgents, toolutil.RouteAction(client, clusteragents.GetURLConfig), toolURLConfigGet)),
		ultimateSpec(adminCreateSpec("cluster_agent_url_config_create", ownerClusterAgents, toolutil.RouteAction(client, clusteragents.CreateURLConfig), toolURLConfigCreate)),
		ultimateSpec(adminDeleteSpec("cluster_agent_url_config_delete", ownerClusterAgents, toolutil.DestructiveAction(client, clusteragents.DeleteURLConfig), toolURLConfigDelete)),
	}
}

// ultimateSpec marks spec as one GitLab serves on Ultimate only.
func ultimateSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.Edition = editionUltimate
	return spec
}

// terraformStateWriteSpec is the state write, an update that asks for
// confirmation: GitLab stores the document under its serial, so a serial the
// state already holds replaces that version, and the version terraform reads
// next is whatever the write held.
func terraformStateWriteSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := adminOptions(ownerTerraformStates, toolTerraformStateWrite)
	options.Destructive = true
	return toolutil.NewUpdateActionSpec("terraform_state_write", toolutil.RouteAction(client, terraformstates.Write), options)
}

// terraformRuleSpec builds a protection rule create or update, whose two
// value lists GitLab enforces (the minimum_access_level_for_writes and
// allowed_froms enums of Terraform::StateProtectionRule) and the schema
// publishes.
func terraformRuleSpec(build func(string, toolutil.ActionRoute, toolutil.ActionSpecOptions) toolutil.ActionSpec, name string, route toolutil.ActionRoute, tool string) toolutil.ActionSpec {
	options := adminOptions(ownerTerraformStates, tool)
	options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		toolutil.SchemaEnumOverride("minimum_access_level_for_write", "developer", "maintainer", "owner", "admin"),
		toolutil.SchemaEnumOverride("allowed_from", "anywhere", "ci_only", "ci_on_protected_branch_only"),
	}
	return build(name, route, options)
}

// Parameter guidance the Terraform state and URL configuration actions share.
var (
	guidanceTerraformStateName = toolutil.ParameterGuidance{
		SemanticRole:     "terraform_state_name",
		ValueSource:      "Terraform state name from the prompt or admin.terraform_state_list output.",
		CommonConfusions: []string{"Do not send the state name as project_id. Use params.name."},
	}
	guidanceTerraformRuleID = toolutil.ParameterGuidance{
		SemanticRole:   "terraform_state_protection_rule_id",
		ValueSource:    "Rule numeric ID from admin.terraform_state_protection_rule_list output.",
		ExampleBinding: "params.rule_id:1",
	}
	guidanceURLConfigID = toolutil.ParameterGuidance{
		SemanticRole:   "agent_url_configuration_id",
		ValueSource:    "URL configuration numeric ID from admin.cluster_agent_url_config_list output.",
		ExampleBinding: "params.url_configuration_id:3",
	}
)

// projectInfraMeta is the discovery metadata of the actions projectInfraSpecs
// returns, keyed by individual tool name as adminActionMeta is.
var projectInfraMeta = map[string]adminActionMetaEntry{
	toolTerraformStateDownload: {
		usage:       "Download the latest version of a project's Terraform state, the JSON document terraform reads. Provide project_id and the state name. The document can hold the secrets of the resources it manages.",
		aliases:     []string{"download terraform state", "read terraform state file", "terraform state json", "pull terraform state"},
		related:     []string{actionTerraformStateGet, actionTerraformStateVersionDl, actionTerraformStateWrite},
		description: "Download the latest version of a Terraform state. Returns: the state document as text with its size, empty for a state that holds no version yet. See also: gitlab_get_terraform_state, gitlab_admin_terraform_state_version_download.",
		guidance:    map[string]toolutil.ParameterGuidance{"name": guidanceTerraformStateName},
	},
	toolTerraformStateVersionDl: {
		usage:       "Download one version of a project's Terraform state by its serial, the version number terraform increments on every write.",
		aliases:     []string{"download terraform state version", "terraform state serial", "older terraform state", "terraform state history"},
		related:     []string{actionTerraformStateDownload, actionTerraformStateList, "admin.terraform_version_delete"},
		description: "Download a Terraform state version by serial. Returns: the state document of that version as text with its size. See also: gitlab_admin_terraform_state_download, gitlab_list_terraform_states.",
		guidance: map[string]toolutil.ParameterGuidance{
			"name": guidanceTerraformStateName,
			"serial": {
				SemanticRole:   "terraform_state_serial",
				ValueSource:    "Version serial; admin.terraform_state_list shows each state's latest one.",
				ExampleBinding: "params.serial:3",
			},
		},
	},
	toolTerraformStateWrite: {
		usage:       "Write a Terraform state document as the state's new version, as terraform's HTTP backend does on apply. Provide project_id, the state name and the state object with its serial; a serial already stored replaces that version, and a locked state needs its lock_id. Requires confirmation.",
		aliases:     []string{"write terraform state", "push terraform state", "upload terraform state", "update terraform state file"},
		related:     []string{actionTerraformStateDownload, actionTerraformStateLock, actionTerraformRuleList},
		description: "Write a Terraform state version. Requires confirmation. Returns: a success status naming the state. See also: gitlab_admin_terraform_state_download, gitlab_lock_terraform_state.",
		guidance: map[string]toolutil.ParameterGuidance{
			"name": guidanceTerraformStateName,
			"state": {
				SemanticRole:   "terraform_state_document",
				ValueSource:    "The complete state object terraform writes; GitLab reads the version number from its serial.",
				ExampleBinding: `params.state:{"version":4,"serial":1,"lineage":"6e2c...","resources":[]}`,
			},
		},
	},
	toolTerraformRuleList: {
		usage:       "List a project's Terraform state protection rules, which restrict who may write a state and from where. GitLab serves them only while the protected_terraform_states feature flag is on.",
		aliases:     []string{"list terraform state protection rules", "terraform protected states", "who can write terraform state"},
		related:     []string{actionTerraformRuleCreate, actionTerraformRuleUpdate, actionTerraformRuleDelete},
		description: "List Terraform state protection rules. Returns: every rule of the project with its state name, minimum access level for write and allowed source. See also: gitlab_admin_terraform_state_protection_rule_create, gitlab_list_terraform_states.",
	},
	toolTerraformRuleCreate: {
		usage:       "Protect a Terraform state by name: set the lowest role that may write it and whether writes must come from CI. Provide project_id, state_name and minimum_access_level_for_write.",
		aliases:     []string{"protect terraform state", "create terraform state protection rule", "restrict terraform state writes"},
		related:     []string{actionTerraformRuleList, actionTerraformRuleUpdate, actionTerraformRuleDelete},
		description: "Create a Terraform state protection rule. Returns: the created rule. See also: gitlab_admin_terraform_state_protection_rule_list, gitlab_admin_terraform_state_protection_rule_update.",
	},
	toolTerraformRuleUpdate: {
		usage:       "Change a Terraform state protection rule by rule_id. Send only the fields to change: state_name, minimum_access_level_for_write or allowed_from.",
		aliases:     []string{"update terraform state protection rule", "change terraform state protection", "edit protected terraform state"},
		related:     []string{actionTerraformRuleList, actionTerraformRuleCreate, actionTerraformRuleDelete},
		description: "Update a Terraform state protection rule. Returns: the updated rule. See also: gitlab_admin_terraform_state_protection_rule_list, gitlab_admin_terraform_state_protection_rule_delete.",
		guidance:    map[string]toolutil.ParameterGuidance{"rule_id": guidanceTerraformRuleID},
	},
	toolTerraformRuleDelete: {
		usage:       "Delete a Terraform state protection rule by rule_id, so anyone who may write Terraform states in the project may write that state again.",
		aliases:     []string{"delete terraform state protection rule", "unprotect terraform state", "remove terraform state protection"},
		related:     []string{actionTerraformRuleList, actionTerraformRuleCreate, actionTerraformRuleUpdate},
		description: "Delete a Terraform state protection rule. Returns: a success status. See also: gitlab_admin_terraform_state_protection_rule_list, gitlab_admin_terraform_state_protection_rule_create.",
		guidance:    map[string]toolutil.ParameterGuidance{"rule_id": guidanceTerraformRuleID},
	},
	toolSecureFileDownload: {
		usage:       "Download the content of a project's CI/CD secure file by project_id and file id. The content is a certificate, key or profile and is returned base64-encoded.",
		aliases:     []string{"download secure file", "get secure file content", "fetch ci secure file"},
		related:     []string{actionSecureFileGet, actionSecureFileList, actionSecureFileCreate},
		description: "Download a secure file. Returns: the file's content base64-encoded with its size. See also: gitlab_show_secure_file, gitlab_list_secure_files.",
	},
	toolErrTrackingCreate: {
		usage:       "Create a project's error tracking settings, which a project needs before its settings can be read or toggled. Provide project_id, active and integrated. GitLab serves it only while the integrated_error_tracking feature flag is on.",
		aliases:     []string{"create error tracking settings", "set up error tracking", "configure integrated error tracking"},
		related:     []string{actionErrTrackingGet, "admin.error_tracking_update_settings", actionErrTrackingList},
		description: "Create error tracking settings. Returns: the settings with the active and integrated flags. See also: gitlab_get_error_tracking_settings, gitlab_enable_disable_error_tracking.",
	},
	toolURLConfigList: {
		usage:       "List the URL configuration of a GitLab Agent for Kubernetes, which makes it a receptive agent GitLab connects to. Provide project_id and agent_id. Ultimate, with receptive agents enabled in the application settings.",
		aliases:     []string{"list agent url configurations", "receptive agent url", "kubernetes agent url configuration"},
		related:     []string{actionURLConfigGet, actionURLConfigCreate, "admin.cluster_agent_get"},
		description: "List an agent's URL configurations. Returns: the configuration the agent holds, if any, with its URL and authentication. See also: gitlab_admin_cluster_agent_url_config_get, gitlab_get_cluster_agent.",
		guidance:    map[string]toolutil.ParameterGuidance{"agent_id": guidanceClusterAgentID},
	},
	toolURLConfigGet: {
		usage:       "Get one URL configuration of a GitLab Agent for Kubernetes by project_id, agent_id and url_configuration_id.",
		aliases:     []string{"get agent url configuration", "show receptive agent url", "kubernetes agent url config details"},
		related:     []string{actionURLConfigList, actionURLConfigDelete, "admin.cluster_agent_get"},
		description: "Get an agent URL configuration. Returns: the configuration with its URL, TLS host, CA and client certificates and generated public key. See also: gitlab_admin_cluster_agent_url_config_list, gitlab_admin_cluster_agent_url_config_delete.",
		guidance:    map[string]toolutil.ParameterGuidance{"agent_id": guidanceClusterAgentID, "url_configuration_id": guidanceURLConfigID},
	},
	toolURLConfigCreate: {
		usage:       "Give a GitLab Agent for Kubernetes a URL configuration so GitLab connects to it: provide project_id, agent_id and url, and either client_cert with client_key for mTLS or neither for JWT. The agent must have no token.",
		aliases:     []string{"create agent url configuration", "make agent receptive", "add kubernetes agent url"},
		related:     []string{actionURLConfigList, actionURLConfigDelete, "admin.cluster_agent_token_list"},
		description: "Create an agent URL configuration. Returns: the configuration, with the public key GitLab generated for JWT; the client key is never returned. See also: gitlab_admin_cluster_agent_url_config_list, gitlab_list_cluster_agent_tokens.",
		guidance:    map[string]toolutil.ParameterGuidance{"agent_id": guidanceClusterAgentID},
	},
	toolURLConfigDelete: {
		usage:       "Delete the URL configuration of a GitLab Agent for Kubernetes by project_id, agent_id and url_configuration_id, so GitLab stops connecting to it.",
		aliases:     []string{"delete agent url configuration", "remove receptive agent url", "stop connecting to kubernetes agent"},
		related:     []string{actionURLConfigList, actionURLConfigCreate, "admin.cluster_agent_get"},
		description: "Delete an agent URL configuration. Returns: a success status. See also: gitlab_admin_cluster_agent_url_config_list, gitlab_get_cluster_agent.",
		guidance:    map[string]toolutil.ParameterGuidance{"agent_id": guidanceClusterAgentID, "url_configuration_id": guidanceURLConfigID},
	},
}
