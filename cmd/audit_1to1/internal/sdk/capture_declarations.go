// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package sdk

import (
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/waits"
)

// The reasons a key both a captured struct and the client-go struct beside
// it read is kept in the capture. Each names what has to stay true of the
// SDK for the reason to hold, which a predicate of its declaration says, and
// the predicate it requires is what [captureCategories] checks.
const (
	// keptForNull: the SDK decodes the key into a number or a string that is
	// not a pointer, so a null GitLab sends reads as zero, which the capture,
	// a pointer, tells apart.
	keptForNull = "kept-for-null"
	// keptForPresence: the SDK decodes the key into a value that is not a
	// pointer, so a key GitLab leaves out reads as zero, which the capture,
	// a pointer, tells apart.
	keptForPresence = "kept-for-presence"
	// keptForValue: the SDK decodes the key into a field whose value the
	// converters are not to read: a type that cannot hold what GitLab sends,
	// or a field client-go marks deprecated, which decodes the same value
	// but would need a lint exemption at each converter that read it.
	keptForValue = "kept-for-value"
	// keptForSiblingPairing: the captured struct is paired with another
	// client-go struct that does not model the key, so the capture is where
	// that pairing reads it from.
	keptForSiblingPairing = "kept-for-sibling-pairing"
	// keptWithItsObject: the key is read inside an object the capture reads
	// whole, beside a key of the same object the SDK's struct does not
	// model, so reading it off the SDK would split one object between two
	// decodes. It is written on the object's key and answers every key
	// below it.
	keptWithItsObject = "kept-with-its-object"
)

// captureDeclaration answers a key a captured struct reads that a client-go
// struct it is paired with models too.
type captureDeclaration struct {
	// Type is the captured struct, spelled with its package's name, and
	// Key the key, dotted below each key both read as an object. A
	// declaration of a category that answers an object is written on the
	// object's key and answers every key below it.
	Type, Key string
	// Category is one of the kept-for categories.
	Category string
	// Predicates are what is true of the pinned client-go while the key is
	// read twice for the declared reason. The category says which one has
	// to be among them. Some of them failing leaves a predicate to edit,
	// since the key is still read twice for the rest; none of them holding
	// is the SDK now reading the key the way the capture does, so the
	// capture is to retire.
	Predicates []waits.Predicate
	Reason     string
}

// id names the key a declaration is written on.
func (d captureDeclaration) id() string { return d.Type + "." + d.Key }

// captureJudging is what holding the declarations to the shared keys needs.
type captureJudging struct {
	sdk waits.SDK
	// keys indexes every shared key by its type and key.
	keys map[string]*capturedKey
	// pairs are the client-go structs each captured type is paired with,
	// and lacks the keys it reads that the client-go struct at their depth
	// does not model, both by the type's spelling.
	pairs map[string][]string
	lacks map[string][]waits.Lack
}

// captureCategory is what a category requires of a declaration: whether it
// answers an object, and the predicate it has to carry, checked against the
// keys it answers.
type captureCategory struct {
	object  bool
	require func(in captureJudging, declaration captureDeclaration, answered []*capturedKey) bool
	// lacks says what the declaration needs when require is false.
	lacks string
}

// captureCategories are the categories a capture declaration takes.
var captureCategories = map[string]captureCategory{
	keptForNull: {
		require: func(_ captureJudging, declaration captureDeclaration, answered []*capturedKey) bool {
			return answered[0].pointer() && hasFieldKind(declaration.Predicates, answered[0], isNumberOrString)
		},
		lacks: "a capture read as a pointer and a FieldKind holding the field that models the key to a number or a string that is not a pointer",
	},
	keptForPresence: {
		require: func(_ captureJudging, declaration captureDeclaration, answered []*capturedKey) bool {
			return answered[0].pointer() && hasFieldKind(declaration.Predicates, answered[0], isNotPointer)
		},
		lacks: "a capture read as a pointer and a FieldKind holding the field that models the key to a type that is not a pointer",
	},
	keptForValue: {
		require: func(_ captureJudging, declaration captureDeclaration, answered []*capturedKey) bool {
			return hasFieldKind(declaration.Predicates, answered[0], func(string) bool { return true })
		},
		lacks: "a FieldKind holding the field that models the key to its type",
	},
	keptForSiblingPairing: {
		object:  true,
		require: hasSiblingLack,
		lacks:   "a LacksKey, on the key or an object above it, on a client-go struct the type is paired with that does not model the key",
	},
	keptWithItsObject: {
		object:  true,
		require: hasObjectLack,
		lacks:   "to be written on an object above the keys it answers, and a LacksKey on a client-go struct below it naming a key the captured object reads there",
	},
}

// captureDeclarations answers every key the captures share with the
// client-go struct beside them on the pinned SDK.
var captureDeclarations = slices.Concat(nullCaptures, presenceCaptures, memberRoleCaptures, valueCaptures, siblingCaptures, objectCaptures)

// The captured types several declarations are written on, spelled with their
// package's name as a declaration's Type is.
const (
	capturedMergeTrainMeasures = "mergetrains.trainMeasures"
	capturedBridgeExtra        = "toolutil.BridgeExtra"
	capturedGroupDetailExtra   = "toolutil.GroupDetailExtra"
	capturedJobExtra           = "toolutil.JobExtra"
	capturedKeyExtra           = "keys.keyExtra"
	capturedMemberExtra        = "toolutil.MemberExtra"
	capturedMergeRequestExtra  = "toolutil.MergeRequestExtra"
	capturedNamespaceExtra     = "toolutil.NamespaceExtra"
	capturedEnterpriseApproval = "mrapprovals.enterpriseApprovalCapture"
)

// measureReason is why a measure GitLab sends as null is read off the
// capture.
const measureReason = "GitLab sends null for a measure that was never taken, which client-go decodes as 0, a measure of zero"

// issueWeightReason is why an issue's weight is read off the capture.
const issueWeightReason = "GitLab sends null for an issue without a weight, which client-go decodes as the weight 0, a weight of its own (issue 1390)"

// nullCapture declares a key kept for its null, with a FieldKind per field
// client-go models it with.
func nullCapture(typeName, key, reason string, kinds ...waits.FieldKind) captureDeclaration {
	predicates := make([]waits.Predicate, 0, len(kinds))
	for _, kind := range kinds {
		predicates = append(predicates, kind)
	}
	return captureDeclaration{Type: typeName, Key: key, Category: keptForNull, Predicates: predicates, Reason: reason}
}

// nullCaptures are the keys GitLab sends as null where client-go decodes a
// number that is not a pointer.
var nullCaptures = []captureDeclaration{
	nullCapture("dorametrics.capturedMetric", "value", "GitLab sends null for a data point with no rows, which client-go decodes as 0, the best score a lead time can have",
		waits.FieldKind{Type: "DORAMetric", Field: "Value", Kind: "float64"}),
	nullCapture(capturedMergeTrainMeasures, "duration", measureReason, waits.FieldKind{Type: "MergeTrain", Field: "Duration", Kind: "int64"}),
	nullCapture("resourceevents.capturedWeight", "weight", "GitLab sends null for an event that took the weight away, which client-go decodes as a weight of 0",
		waits.FieldKind{Type: "WeightEvent", Field: "Weight", Kind: "int64"}),
	nullCapture("toolutil.BoardExtra", "weight", "GitLab sends null for a board with no weight scope, which client-go decodes as a board scoped to weight 0",
		waits.FieldKind{Type: "IssueBoard", Field: "Weight", Kind: "int64"}),
	nullCapture("toolutil.GroupBoardExtra", "weight", "GitLab sends null for a group board with no weight scope, which client-go decodes as a board scoped to weight 0",
		waits.FieldKind{Type: "GroupIssueBoard", Field: "Weight", Kind: "int64"}),
	nullCapture("toolutil.IssueBasicExtra", "weight", issueWeightReason, waits.FieldKind{Type: "Issue", Field: "Weight", Kind: "int64"}),
	nullCapture("toolutil.IssueExtra", "weight", issueWeightReason, waits.FieldKind{Type: "Issue", Field: "Weight", Kind: "int64"}),
	nullCapture("issuelinks.linkExtra", "source_issue.weight", issueWeightReason, waits.FieldKind{Type: "Issue", Field: "Weight", Kind: "int64"}),
	nullCapture("issuelinks.linkExtra", "target_issue.weight", issueWeightReason, waits.FieldKind{Type: "Issue", Field: "Weight", Kind: "int64"}),
	nullCapture("issuelinks.relationExtra", "weight", issueWeightReason, waits.FieldKind{Type: "IssueRelation", Field: "Weight", Kind: "int64"}),
	nullCapture("todos.todoExtra", "target.weight", issueWeightReason, waits.FieldKind{Type: "TodoTarget", Field: "Weight", Kind: "int64"}),
	nullCapture(capturedBridgeExtra, "coverage", measureReason,
		waits.FieldKind{Type: "Bridge", Field: "Coverage", Kind: "float64"}, waits.FieldKind{Type: "TriggerJob", Field: "Coverage", Kind: "float64"}),
	nullCapture(capturedBridgeExtra, "duration", measureReason,
		waits.FieldKind{Type: "Bridge", Field: "Duration", Kind: "float64"}, waits.FieldKind{Type: "TriggerJob", Field: "Duration", Kind: "float64"}),
	nullCapture(capturedBridgeExtra, "queued_duration", measureReason,
		waits.FieldKind{Type: "Bridge", Field: "QueuedDuration", Kind: "float64"}, waits.FieldKind{Type: "TriggerJob", Field: "QueuedDuration", Kind: "float64"}),
	nullCapture(capturedJobExtra, "coverage", measureReason, waits.FieldKind{Type: "Job", Field: "Coverage", Kind: "float64"}),
	nullCapture(capturedJobExtra, "duration", measureReason, waits.FieldKind{Type: "Job", Field: "Duration", Kind: "float64"}),
	nullCapture(capturedJobExtra, "queued_duration", measureReason, waits.FieldKind{Type: "Job", Field: "QueuedDuration", Kind: "float64"}),
	nullCapture(capturedMergeRequestExtra, "head_pipeline.duration", measureReason, waits.FieldKind{Type: "Pipeline", Field: "Duration", Kind: "int64"}),
	nullCapture(capturedMergeRequestExtra, "head_pipeline.queued_duration", measureReason, waits.FieldKind{Type: "Pipeline", Field: "QueuedDuration", Kind: "int64"}),
	nullCapture(capturedNamespaceExtra, "additional_purchased_storage_size", namespaceLimitReason,
		waits.FieldKind{Type: "Namespace", Field: "AdditionalPurchasedStorageSize", Kind: "int64"}),
	nullCapture(capturedNamespaceExtra, "extra_shared_runners_minutes_limit", namespaceLimitReason,
		waits.FieldKind{Type: "Namespace", Field: "ExtraSharedRunnersMinutesLimit", Kind: "int64"}),
	nullCapture(capturedNamespaceExtra, "shared_runners_minutes_limit", namespaceLimitReason,
		waits.FieldKind{Type: "Namespace", Field: "SharedRunnersMinutesLimit", Kind: "int64"}),
	// The user behind a key carries its namespace's two limits
	// (ee/app/models/ee/user.rb delegates them), null alike when unset.
	nullCapture(capturedKeyExtra, "user.extra_shared_runners_minutes_limit", namespaceLimitReason,
		waits.FieldKind{Type: "User", Field: "ExtraSharedRunnersMinutesLimit", Kind: "int64"}),
	nullCapture(capturedKeyExtra, "user.shared_runners_minutes_limit", namespaceLimitReason,
		waits.FieldKind{Type: "User", Field: "SharedRunnersMinutesLimit", Kind: "int64"}),
	nullCapture(capturedKeyExtra, "user.scim_identities.group_id", "GitLab sends a user's instance-level SCIM identities, "+
		"which ee/app/models/ee/user.rb takes where group_id is nil, with a null group, which client-go decodes as group 0",
		waits.FieldKind{Type: "SCIMIdentity", Field: "GroupID", Kind: "int64"}),
	nullCapture("pipelines.mineExtra", "duration", measureReason, waits.FieldKind{Type: "UserPipeline", Field: "Duration", Kind: "int64"}),
	nullCapture("pipelines.mineExtra", "queued_duration", measureReason, waits.FieldKind{Type: "UserPipeline", Field: "QueuedDuration", Kind: "int64"}),
	nullCapture("toolutil.PipelineExtra", "duration", measureReason, waits.FieldKind{Type: "Pipeline", Field: "Duration", Kind: "int64"}),
	nullCapture("toolutil.PipelineExtra", "queued_duration", measureReason, waits.FieldKind{Type: "Pipeline", Field: "QueuedDuration", Kind: "int64"}),
}

// namespaceLimitReason is why a namespace's limits are read off the capture.
const namespaceLimitReason = "GitLab sends null for a limit that is not set, which client-go decodes as a limit of 0, so no limit would read as limited to zero"

// approvalStateReason is why a scalar of the Enterprise Edition approval
// state is read off the capture.
const approvalStateReason = "only an Enterprise Edition instance sends the approval state, and client-go decodes the key a Community Edition answer leaves out as zero, a value an Enterprise answer also carries"

// presenceCapture declares a key of the Enterprise Edition approval state
// kept for its presence.
func presenceCapture(key, field, kind string) captureDeclaration {
	return captureDeclaration{
		Type: capturedEnterpriseApproval, Key: key, Category: keptForPresence,
		Predicates: []waits.Predicate{waits.FieldKind{Type: "MergeRequestApprovals", Field: field, Kind: kind}},
		Reason:     approvalStateReason,
	}
}

// duoFlagReason is why three of a project's Duo flags are read off the
// capture.
const duoFlagReason = "ee/lib/ee/api/entities/project.rb sends the flag only on a project whose license carries ai_features, the secret detection one only while the duo_secret_detection_false_positive feature flag is on too, and client-go's Project, which models it from v3.36.0, decodes the key an answer leaves out as false, a value a licensed answer also carries"

// statusChecksFlagReason is why a project's external status checks flag is
// read off the capture.
const statusChecksFlagReason = "ee/lib/ee/api/entities/project.rb sends the flag only on a project whose license carries external_status_checks, and client-go's Project, which models it from v3.40.1, decodes the key an answer leaves out as false, a value a licensed answer also carries"

// projectLicensedFlag opens the condition of a project flag a license decides
// alone. The name of the licensed feature follows it.
const projectLicensedFlag = "ee/lib/ee/api/entities/project.rb sends the flag only on a project whose license carries "

// The conditions the project settings client-go's Project models from v3.73.0
// are sent under, each the reason the key is read off the capture once
// [projectSettingReason] says what the SDK makes of its absence.
const (
	projectUngatedSetting = "lib/api/entities/project.rb sends the setting to everyone on the full project from GitLab 16.11, " +
		"and neither the simple form of a list, which renders BasicProjectDetails, nor an older instance's answer carries it"
	projectAdminSetting = "lib/api/entities/project.rb sends the setting from GitLab 19.4 and only to a caller holding " +
		"admin_project on the project"
	projectMergeTrainSetting = "ee/lib/ee/api/entities/project.rb sends the limit only on a project whose license carries merge_trains"
	projectFlowsSetting      = projectLicensedFlag + "ai_workflows"
	projectPolicySetting     = projectLicensedFlag + "security_orchestration_policies"
	projectSaasSetting       = "ee/lib/ee/api/entities/project.rb sends the flag only on GitLab.com and to a caller holding " +
		"admin_project on the project"
)

// projectSettingReason is why a project setting client-go models from v3.73.0
// is read off the capture: condition is when GitLab sends it.
func projectSettingReason(condition string) string {
	return condition + ", while client-go's Project, which models it from v3.73.0, decodes the key an answer leaves out as " +
		"the zero of its type, which would read as a setting GitLab answered"
}

// The conditions the project flags client-go's Project has modeled all along
// are sent under, each the reason the key is read off the capture once
// [projectGatedReason] says what the SDK makes of its absence.
const (
	projectMergePipelinesFlag = "ee/lib/ee/api/entities/project.rb sends the flag only on a project that has merge_pipelines, " +
		"with a license or with registration features on"
	projectMirrorFlag = "ee/lib/ee/api/entities/project.rb sends the flag only on a project that has repository_mirrors, " +
		"with a license or with registration features on"
	projectMirroredFlag    = "ee/lib/ee/api/entities/project.rb sends the flag only on a project that is a pull mirror"
	projectEnvironmentFlag = projectLicensedFlag + "protected_environments"
	projectJiraFlag        = projectLicensedFlag + "jira_issue_association_enforcement"
	projectEditionFlag     = "ee/lib/ee/api/entities/project.rb sends the flag on every Enterprise Edition and the Community " +
		"Edition's entity has no such key"
	projectSecretFlag = "ee/lib/ee/api/entities/project.rb sends the flag only to a caller holding " +
		"read_secret_push_protection_info on the project"
	projectDuoReviewFlag = "ee/lib/ee/api/entities/project.rb sends the flag only on a project whose merge requests GitLab Duo " +
		"can review on its own"
	projectAdminFlag   = "lib/api/entities/project.rb sends the flag only to a caller holding admin_project on the project"
	projectForkFlag    = "lib/api/entities/project.rb sends the flag only on a project that is a fork"
	projectCatalogFlag = "lib/api/entities/projects/catalog_setting.rb sends the flag from GitLab 19.3 where one project is " +
		"read, created or updated, and no list of projects carries it"
	projectRebaseFlag = "lib/api/entities/project.rb sends the flag on every full project from GitLab 19.4 and an older " +
		"instance's answer leaves it out"
)

// projectGatedReason is why a flag client-go's Project has modeled all along
// is read off the capture: condition is when GitLab sends it.
func projectGatedReason(condition string) string {
	return condition + ", while client-go's Project decodes the key an answer leaves out as false, which would read as a " +
		"setting the project has switched off"
}

// projectFlagCapture declares a flag of the project entity kept for its
// presence.
func projectFlagCapture(key, field, reason string) captureDeclaration {
	return projectPresenceCapture(key, field, "bool", reason)
}

// projectPresenceCapture declares a key of the project entity kept for its
// presence, decoded by client-go into kind.
func projectPresenceCapture(key, field, kind, reason string) captureDeclaration {
	return captureDeclaration{
		Type: "toolutil.ProjectExtra", Key: key, Category: keptForPresence,
		Predicates: []waits.Predicate{waits.FieldKind{Type: "Project", Field: field, Kind: kind}},
		Reason:     reason,
	}
}

// serviceAccountExternalReason is why an instance service account's external
// flag is read off the capture.
const serviceAccountExternalReason = "lib/api/entities/service_account.rb sends the flag on every account from GitLab 19.5 and an older instance's answer leaves it out, while client-go's ServiceAccount, which models it from v3.32.0, decodes the key left out as false, a value a 19.5 answer also carries for an internal account"

// serviceAccountExternal declares the instance service account's external
// flag kept for its presence.
var serviceAccountExternal = captureDeclaration{
	Type: "users.serviceAccountExtra", Key: "external", Category: keptForPresence,
	Predicates: []waits.Predicate{waits.FieldKind{Type: "ServiceAccount", Field: "External", Kind: "bool"}},
	Reason:     serviceAccountExternalReason,
}

// groupSHAReason is why a group's two SHA settings are read off the capture.
const groupSHAReason = "lib/api/entities/group_detail.rb sends the setting on a group read on its own from GitLab 19.5, and neither a list row nor an older instance's answer carries it, while client-go's Group, which models it from v3.42.0, decodes the key an answer leaves out as false, a value a 19.5 answer also carries"

// groupSHACapture declares a SHA setting of the group detail entity kept for
// its presence.
func groupSHACapture(key, field string) captureDeclaration {
	return captureDeclaration{
		Type: capturedGroupDetailExtra, Key: key, Category: keptForPresence,
		Predicates: []waits.Predicate{waits.FieldKind{Type: "Group", Field: field, Kind: "bool"}},
		Reason:     groupSHAReason,
	}
}

// The conditions a group's settings are sent under, each the reason the key is
// read off the capture once [licensedCapture] says what the SDK makes of its
// absence.
const (
	groupDuoAdminFlag = "ee/lib/ee/api/entities/group.rb sends the flag only on a group with licensed AI features and to a " +
		"caller holding admin_group on it"
	groupExperimentFlag = "ee/lib/ee/api/entities/group_detail.rb sends the flag only on a group with licensed AI features"
	groupMergeCheckFlag = "ee/lib/ee/api/entities/group_detail.rb sends the check only on a group whose license carries " +
		"group_level_merge_checks_setting"
	userAuditorFlag = "ee/lib/ee/api/entities/user_with_admin.rb sends the flag only to an administrator and under a license " +
		"that carries auditor_user"
	userSeatFlag = "ee/lib/ee/api/entities/user_with_admin.rb sends the flag only on an Enterprise Edition and to an administrator"
)

// licensedCapture declares a flag of a group or a user kept for its presence:
// condition is when GitLab sends it, and sdkType the client-go struct that
// decodes the key an answer leaves out as false.
func licensedCapture(typeName, key, sdkType, field, condition string) captureDeclaration {
	return captureDeclaration{
		Type: typeName, Key: key, Category: keptForPresence,
		Predicates: []waits.Predicate{waits.FieldKind{Type: sdkType, Field: field, Kind: "bool"}},
		Reason: condition + ", while client-go's " + sdkType + " decodes the key an answer leaves out as false, which would " +
			"read as an answer GitLab gave",
	}
}

// presenceCaptures are the keys an answer leaves out where client-go decodes
// a value that is not a pointer: a Community Edition answer's approval state,
// a project's settings outside the license, the role, the release or the form
// of the answer that sends them, an instance service
// account's external flag before 19.5, a group's SHA settings outside the
// detail entity and before 19.5, and the group and user flags a license
// decides.
var presenceCaptures = []captureDeclaration{
	serviceAccountExternal,
	presenceCapture("approvals_left", "ApprovalsLeft", "int64"),
	presenceCapture("approvals_required", "ApprovalsRequired", "int64"),
	presenceCapture("description", "Description", "string"),
	presenceCapture("has_approval_rules", "HasApprovalRules", "bool"),
	presenceCapture("id", "ID", "int64"),
	presenceCapture("iid", "IID", "int64"),
	presenceCapture("merge_request_approvers_available", "MergeRequestApproversAvailable", "bool"),
	presenceCapture("merge_status", "MergeStatus", "string"),
	presenceCapture("multiple_approval_rules_available", "MultipleApprovalRulesAvailable", "bool"),
	presenceCapture("project_id", "ProjectID", "int64"),
	presenceCapture("require_password_to_approve", "RequirePasswordToApprove", "bool"),
	presenceCapture("state", "State", "string"),
	presenceCapture("title", "Title", "string"),
	projectFlagCapture("duo_sast_fp_detection_enabled", "DuoSASTFPDetectionEnabled", duoFlagReason),
	projectFlagCapture("duo_sast_vr_workflow_enabled", "DuoSASTVRWorkflowEnabled", duoFlagReason),
	projectFlagCapture("duo_secret_detection_fp_enabled", "DuoSecretDetectionFPEnabled", duoFlagReason),
	projectFlagCapture("only_allow_merge_if_all_status_checks_passed", "OnlyAllowMergeIfAllStatusChecksPassed", statusChecksFlagReason),
	projectPresenceCapture("repository_object_format", "RepositoryObjectFormat", "string", projectSettingReason(projectUngatedSetting)),
	projectFlagCapture("warn_about_potentially_unwanted_characters", "WarnAboutPotentiallyUnwantedCharacters", projectSettingReason(projectUngatedSetting)),
	projectFlagCapture("ci_skip_branch_pipelines_for_mrs", "CISkipBranchPipelinesForMRs", projectSettingReason(projectAdminSetting)),
	projectPresenceCapture("max_pipelines_per_merge_train", "MaxPipelinesPerMergeTrain", "int64", projectSettingReason(projectMergeTrainSetting)),
	projectFlagCapture("duo_remote_flows_enabled", "DuoRemoteFlowsEnabled", projectSettingReason(projectFlowsSetting)),
	projectFlagCapture("spp_repository_pipeline_access", "SPPRepositoryPipelineAccess", projectSettingReason(projectPolicySetting)),
	projectFlagCapture("web_based_commit_signing_enabled", "WebBasedCommitSigningEnabled", projectSettingReason(projectSaasSetting)),
	projectFlagCapture("merge_pipelines_enabled", "MergePipelinesEnabled", projectGatedReason(projectMergePipelinesFlag)),
	projectFlagCapture("merge_trains_enabled", "MergeTrainsEnabled", projectGatedReason(projectMergePipelinesFlag)),
	projectFlagCapture("merge_trains_skip_train_allowed", "MergeTrainsSkipTrainAllowed", projectGatedReason(projectMergePipelinesFlag)),
	projectFlagCapture("mirror", "Mirror", projectGatedReason(projectMirrorFlag)),
	projectFlagCapture("mirror_trigger_builds", "MirrorTriggerBuilds", projectGatedReason(projectMirroredFlag)),
	projectFlagCapture("only_mirror_protected_branches", "OnlyMirrorProtectedBranches", projectGatedReason(projectMirroredFlag)),
	projectFlagCapture("mirror_overwrites_diverged_branches", "MirrorOverwritesDivergedBranches", projectGatedReason(projectMirroredFlag)),
	projectFlagCapture("allow_pipeline_trigger_approve_deployment", "AllowPipelineTriggerApproveDeployment", projectGatedReason(projectEnvironmentFlag)),
	projectFlagCapture("prevent_merge_without_jira_issue", "PreventMergeWithoutJiraIssue", projectGatedReason(projectJiraFlag)),
	projectFlagCapture("requirements_enabled", "RequirementsEnabled", projectGatedReason(projectEditionFlag)),
	projectFlagCapture("security_and_compliance_enabled", "SecurityAndComplianceEnabled", projectGatedReason(projectEditionFlag)),
	projectFlagCapture("pre_receive_secret_detection_enabled", "PreReceiveSecretDetectionEnabled", projectGatedReason(projectSecretFlag)),
	projectFlagCapture("auto_duo_code_review_enabled", "AutoDuoCodeReviewEnabled", projectGatedReason(projectDuoReviewFlag)),
	projectFlagCapture("ci_forward_deployment_enabled", "CIForwardDeploymentEnabled", projectGatedReason(projectAdminFlag)),
	projectFlagCapture("ci_forward_deployment_rollback_allowed", "CIForwardDeploymentRollbackAllowed", projectGatedReason(projectAdminFlag)),
	projectFlagCapture("ci_job_token_scope_enabled", "CIJobTokenScopeEnabled", projectGatedReason(projectAdminFlag)),
	projectFlagCapture("ci_separated_caches", "CISeparatedCaches", projectGatedReason(projectAdminFlag)),
	projectFlagCapture("ci_allow_fork_pipelines_to_run_in_parent_project", "CIAllowForkPipelinesToRunInParentProject", projectGatedReason(projectAdminFlag)),
	projectFlagCapture("keep_latest_artifact", "KeepLatestArtifact", projectGatedReason(projectAdminFlag)),
	projectFlagCapture("restrict_user_defined_variables", "RestrictUserDefinedVariables", projectGatedReason(projectAdminFlag)),
	projectFlagCapture("group_runners_enabled", "GroupRunnersEnabled", projectGatedReason(projectAdminFlag)),
	projectFlagCapture("auto_devops_enabled", "AutoDevopsEnabled", projectGatedReason(projectAdminFlag)),
	projectFlagCapture("ci_push_repository_for_job_token_allowed", "CIPushRepositoryForJobTokenAllowed", projectGatedReason(projectAdminFlag)),
	projectFlagCapture("protect_merge_request_pipelines", "ProtectMergeRequestPipelines", projectGatedReason(projectAdminFlag)),
	projectFlagCapture("ci_display_pipeline_variables", "CIDisplayPipelineVariables", projectGatedReason(projectAdminFlag)),
	projectFlagCapture("mr_default_target_self", "MergeRequestDefaultTargetSelf", projectGatedReason(projectForkFlag)),
	projectFlagCapture("cicd_catalog_enabled", "CICDCatalogEnabled", projectGatedReason(projectCatalogFlag)),
	projectFlagCapture("automatic_rebase_enabled", "AutomaticRebaseEnabled", projectGatedReason(projectRebaseFlag)),
	groupSHACapture("lock_require_sha_for_merge", "LockRequireSHAForMerge"),
	groupSHACapture("require_sha_for_merge", "RequireSHAForMerge"),
	licensedCapture("toolutil.GroupExtra", "duo_features_enabled", "Group", "DuoFeaturesEnabled", groupDuoAdminFlag),
	licensedCapture("toolutil.GroupExtra", "lock_duo_features_enabled", "Group", "LockDuoFeaturesEnabled", groupDuoAdminFlag),
	licensedCapture(capturedGroupDetailExtra, "duo_features_enabled", "Group", "DuoFeaturesEnabled", groupDuoAdminFlag),
	licensedCapture(capturedGroupDetailExtra, "lock_duo_features_enabled", "Group", "LockDuoFeaturesEnabled", groupDuoAdminFlag),
	licensedCapture(capturedGroupDetailExtra, "experiment_features_enabled", "Group", "ExperimentFeaturesEnabled", groupExperimentFlag),
	licensedCapture(capturedGroupDetailExtra, "only_allow_merge_if_pipeline_succeeds", "Group", "OnlyAllowMergeIfPipelineSucceeds", groupMergeCheckFlag),
	licensedCapture(capturedGroupDetailExtra, "allow_merge_on_skipped_pipeline", "Group", "AllowMergeOnSkippedPipeline", groupMergeCheckFlag),
	licensedCapture(capturedGroupDetailExtra, "only_allow_merge_if_all_discussions_are_resolved", "Group", "OnlyAllowMergeIfAllDiscussionsAreResolved", groupMergeCheckFlag),
	licensedCapture("toolutil.InstanceUserExtra", "is_auditor", "User", "IsAuditor", userAuditorFlag),
	licensedCapture("toolutil.InstanceUserExtra", "using_license_seat", "User", "UsingLicenseSeat", userSeatFlag),
}

// memberRoleReason is why the permissions client-go's MemberRole models from
// v3.78.0 are read off the capture.
const memberRoleReason = "ee/lib/api/entities/member_role.rb sends every permission of the running release, GitLab adds some in most releases, and an instance older than this one sends no key for it, while client-go's MemberRole, which models it from v3.78.0, decodes the key left out as false, a value a role also carries for a denied permission"

// memberRoleCapture declares a permission of the custom role a membership
// nests kept for its presence.
func memberRoleCapture(key, field string) captureDeclaration {
	return captureDeclaration{
		Type: capturedMemberExtra, Key: "member_role." + key, Category: keptForPresence,
		Predicates: []waits.Predicate{waits.FieldKind{Type: "MemberRole", Field: field, Kind: "bool"}},
		Reason:     memberRoleReason,
	}
}

// memberRoleCaptures are the permissions of a custom role an instance sends
// no key for when it predates them.
var memberRoleCaptures = []captureDeclaration{
	memberRoleCapture("admin_ai_catalog_item", "AdminAICatalogItem"),
	memberRoleCapture("admin_ai_catalog_item_consumer", "AdminAICatalogItemConsumer"),
	memberRoleCapture("admin_integrations", "AdminIntegrations"),
	memberRoleCapture("admin_protected_branch", "AdminProtectedBranch"),
	memberRoleCapture("admin_protected_environments", "AdminProtectedEnvironments"),
	memberRoleCapture("admin_runners", "AdminRunners"),
	memberRoleCapture("admin_security_attributes", "AdminSecurityAttributes"),
	memberRoleCapture("apply_security_scan_profiles", "ApplySecurityScanProfiles"),
	memberRoleCapture("archive_subgroup", "ArchiveSubgroup"),
	memberRoleCapture("create_security_scan_profiles", "CreateSecurityScanProfiles"),
	memberRoleCapture("delete_security_scan_profiles", "DeleteSecurityScanProfiles"),
	memberRoleCapture("destroy_package", "DestroyPackage"),
	memberRoleCapture("pull_container_image", "PullContainerImage"),
	memberRoleCapture("push_container_image", "PushContainerImage"),
	memberRoleCapture("read_agent_artifacts", "ReadAgentArtifacts"),
	memberRoleCapture("read_compliance_dashboard", "ReadComplianceDashboard"),
	memberRoleCapture("read_crm_contact", "ReadCRMContact"),
	memberRoleCapture("read_security_attribute", "ReadSecurityAttribute"),
	memberRoleCapture("read_security_scan_profiles", "ReadSecurityScanProfiles"),
	memberRoleCapture("read_virtual_registry", "ReadVirtualRegistry"),
	memberRoleCapture("update_sec_ai_workflow_settings", "UpdateSecAIWorkflowSettings"),
	memberRoleCapture("update_security_scan_profiles", "UpdateSecurityScanProfiles"),
}

// confidentialReason is why a note's confidential is read off the capture.
const confidentialReason = "client-go decodes confidential, the same key with the same value, into a field it marks deprecated for internal; the converters once disagreed on whether to read that field or to mirror internal, and read the capture so that every one reads GitLab's value with no SA1019 exemption"

// confidentialKind is the deprecated field client-go decodes confidential
// into.
var confidentialKind = waits.FieldKind{Type: "Note", Field: "Confidential", Kind: "bool"}

// valueCaptures are the keys client-go decodes into a field the converters
// are not to read.
var valueCaptures = []captureDeclaration{
	{Type: "toolutil.DiscussionExtra", Key: "notes.confidential", Category: keptForValue, Predicates: []waits.Predicate{confidentialKind}, Reason: confidentialReason},
	{Type: "toolutil.NoteExtra", Key: "confidential", Category: keptForValue, Predicates: []waits.Predicate{confidentialKind}, Reason: confidentialReason},
	{
		Type: "mrdraftnotes.capturedDraft", Key: "position", Category: keptForValue,
		Predicates: []waits.Predicate{
			waits.FieldKind{Type: "DraftNote", Field: "Position", Kind: "*NotePosition"},
			waits.LacksKey{Type: "NotePosition", Key: "width"},
			waits.LacksKey{Type: "NotePosition", Key: "height"},
			waits.LacksKey{Type: "NotePosition", Key: "x"},
			waits.LacksKey{Type: "NotePosition", Key: "y"},
		},
		Reason: "a draft note update that keeps the draft's position sends it back whole, and client-go's NotePosition cannot hold an image position's width, height, x and y, so the position is read into the PositionOptions the update sends",
	},
	{
		Type: "invites.invitationResponse", Key: "expires_at", Category: keptForValue,
		Predicates: []waits.Predicate{waits.FieldKind{Type: "PendingInvite", Field: "ExpiresAt", Kind: "*time.Time"}},
		Reason:     "API::Entities::Invitation exposes the member's expiry, a date column GitLab sends as 2099-12-31, and client-go's PendingInvite decodes it into a time.Time, which refuses it and fails the whole pending listing, so the listing is read off the capture with the expiry as the date it is",
	},
}

// siblingCaptures are the keys one client-go struct a captured type is paired
// with models and another does not.
var siblingCaptures = []captureDeclaration{
	{
		Type: capturedMemberExtra, Key: "group_saml_identity", Category: keptForSiblingPairing,
		Predicates: []waits.Predicate{waits.LacksKey{Type: "ProjectMember", Key: "group_saml_identity"}},
		Reason:     "client-go's GroupMember models the SAML identity and ProjectMember does not, so a project member reads it from the capture",
	},
	{
		Type: capturedMemberExtra, Key: "public_email", Category: keptForSiblingPairing,
		Predicates: []waits.Predicate{waits.LacksKey{Type: "ProjectMember", Key: "public_email"}},
		Reason:     "client-go's GroupMember models the public email and ProjectMember does not, so a project member reads it from the capture",
	},
	{
		Type: capturedMergeRequestExtra, Key: "work_in_progress", Category: keptForSiblingPairing,
		Predicates: []waits.Predicate{waits.LacksKey{Type: "BasicMergeRequest", Key: "work_in_progress"}},
		Reason:     "client-go's MergeRequest models work_in_progress and BasicMergeRequest, which every list decodes into, does not",
	},
	{
		Type: "toolutil.RunnerExtra", Key: "token_expires_at", Category: keptForSiblingPairing,
		Predicates: []waits.Predicate{waits.LacksKey{Type: "RunnerDetails", Key: "token_expires_at"}},
		Reason:     "client-go's Runner models token_expires_at and RunnerDetails, which a runner's details decode into, does not",
	},
	{
		Type: "toolutil.ServiceAccountExtra", Key: "public_email", Category: keptForSiblingPairing,
		Predicates: []waits.Predicate{waits.LacksKey{Type: "ProjectServiceAccount", Key: "public_email"}},
		Reason:     "client-go's GroupServiceAccount models the public email and ProjectServiceAccount does not, so a project's account reads it from the capture",
	},
}

// userBasicReason is why a list of users is read whole off the capture.
const userBasicReason = "each user is GitLab's UserBasic, whose public_email and locked client-go's BasicUser does not model, so the list is read whole"

// objectCaptures are the objects read whole off the capture for a key the
// client-go struct inside them does not model.
var objectCaptures = []captureDeclaration{
	{
		Type: "mergerequests.approvalsExtra", Key: "approved_by", Category: keptWithItsObject,
		Predicates: []waits.Predicate{waits.LacksKey{Type: "BasicUser", Key: "public_email"}, waits.LacksKey{Type: "BasicUser", Key: "locked"}},
		Reason:     "each approval's user is GitLab's UserBasic, whose public_email and locked client-go's BasicUser does not model, so each approval is read whole with the time it was given",
	},
	{
		Type: capturedEnterpriseApproval, Key: "approver_groups", Category: keptWithItsObject,
		Predicates: []waits.Predicate{waits.LacksKey{Type: "MergeRequestApproverNestedGroup", Key: "parent_id"}},
		Reason:     "each group carries the parent_id client-go's MergeRequestApproverNestedGroup does not model, so the list is read whole",
	},
	{
		Type: capturedEnterpriseApproval, Key: "approvers", Category: keptWithItsObject,
		Predicates: []waits.Predicate{waits.LacksKey{Type: "BasicUser", Key: "public_email"}, waits.LacksKey{Type: "BasicUser", Key: "locked"}},
		Reason:     userBasicReason,
	},
	{
		Type: capturedEnterpriseApproval, Key: "suggested_approvers", Category: keptWithItsObject,
		Predicates: []waits.Predicate{waits.LacksKey{Type: "BasicUser", Key: "public_email"}, waits.LacksKey{Type: "BasicUser", Key: "locked"}},
		Reason:     userBasicReason,
	},
}

// judgeCaptures answers each shared key of keys with its declaration, and
// returns what is wrong with the declarations: one that answers no shared
// key, two that answer one key, one of a category the table does not define,
// and one that lacks what its category requires.
func judgeCaptures(in captureJudging, keys []capturedKey, declared []captureDeclaration) []string {
	var stale []string
	for _, declaration := range declared {
		label := "capture declaration " + declaration.id()
		category, defined := captureCategories[declaration.Category]
		if !defined {
			stale = append(stale, label+": category "+strconv.Quote(declaration.Category)+" is not one the table defines")
			continue
		}
		answered := answeredKeys(keys, declaration, category.object)
		if len(answered) == 0 {
			stale = append(stale, label+" answers no key a capture shares with the client-go struct beside it")
			continue
		}
		verdicts, status := evaluateAll(declaration.Predicates, in.sdk)
		for _, key := range answered {
			if key.Declared != "" {
				stale = append(stale, label+" answers "+key.Key+", which the declaration on "+key.Declared+" answers too")
				continue
			}
			key.Declared, key.Category, key.Predicates, key.Reason = declaration.Key, declaration.Category, verdicts, declaration.Reason
			key.Status = status
		}
		if !category.require(in, declaration, answered) {
			stale = append(stale, label+": "+declaration.Category+" needs "+category.lacks)
		}
	}
	slices.Sort(stale)
	return stale
}

// answeredKeys returns the shared keys declaration answers: the one it is
// written on, and, for a category that answers an object, every key below
// it.
func answeredKeys(keys []capturedKey, declaration captureDeclaration, object bool) []*capturedKey {
	var out []*capturedKey
	for i := range keys {
		key := &keys[i]
		if key.Type != declaration.Type {
			continue
		}
		if key.Key == declaration.Key || (object && strings.HasPrefix(key.Key, declaration.Key+".")) {
			out = append(out, key)
		}
	}
	return out
}

// evaluateAll evaluates every predicate, and returns what the keys a
// declaration answers come to: kept while all hold, a predicate to edit while
// some do, and a capture to retire once none does.
func evaluateAll(predicates []waits.Predicate, sdk waits.SDK) (verdicts []waits.Verdict, status string) {
	verdicts = make([]waits.Verdict, 0, len(predicates))
	holding := 0
	for _, predicate := range predicates {
		verdict := waits.Evaluate(predicate, sdk)
		verdicts = append(verdicts, verdict)
		if verdict.Holds {
			holding++
		}
	}
	if holding == len(predicates) {
		return verdicts, captureKept
	}
	if holding > 0 {
		return verdicts, captureStalePredicate
	}
	return verdicts, captureObsolete
}

// pointer reports whether the capture reads the key as a pointer, which is
// what tells a null, or a key not sent, from a zero.
func (k *capturedKey) pointer() bool { return strings.HasPrefix(k.Captured, "*") }

// hasFieldKind reports whether, for every client-go struct that models key, a
// FieldKind among predicates names the field it models key with, spelled as
// kind accepts: a key two structs model is read twice for a reason each of
// them gives.
func hasFieldKind(predicates []waits.Predicate, key *capturedKey, kind func(string) bool) bool {
	named := map[waits.FieldKind]bool{}
	for _, predicate := range predicates {
		if fieldKind, isFieldKind := predicate.(waits.FieldKind); isFieldKind && kind(fieldKind.Kind) {
			named[waits.FieldKind{Type: fieldKind.Type, Field: fieldKind.Field}] = true
		}
	}
	for _, model := range key.Models {
		if !named[waits.FieldKind{Type: model.Owner, Field: model.Field}] {
			return false
		}
	}
	return true
}

// hasSiblingLack reports whether a LacksKey of declaration names the key it
// is written on, or an object above it, on a client-go struct the captured
// type is paired with and none of the keys it answers is modeled by.
func hasSiblingLack(in captureJudging, declaration captureDeclaration, answered []*capturedKey) bool {
	modeledBy := map[string]bool{}
	for _, key := range answered {
		for _, pair := range key.Pairs {
			modeledBy[pair] = true
		}
	}
	for _, predicate := range declaration.Predicates {
		lack, isLack := predicate.(waits.LacksKey)
		if isLack && dottedPrefix(lack.Key, declaration.Key) && slices.Contains(in.pairs[declaration.Type], lack.Type) && !modeledBy[lack.Type] {
			return true
		}
	}
	return false
}

// hasObjectLack reports whether declaration is written on an object above
// every key it answers, and a LacksKey of it names a key the captured type
// reads below that object on the client-go struct that does not model it.
func hasObjectLack(in captureJudging, declaration captureDeclaration, answered []*capturedKey) bool {
	for _, key := range answered {
		if key.Key == declaration.Key {
			return false
		}
	}
	for _, predicate := range declaration.Predicates {
		lack, isLack := predicate.(waits.LacksKey)
		if !isLack {
			continue
		}
		for _, read := range in.lacks[declaration.Type] {
			if strings.HasPrefix(read.Key, declaration.Key+".") && read.Owner == lack.Type && read.Name == lack.Key {
				return true
			}
		}
	}
	return false
}

// dottedPrefix reports whether prefix is key, or a key of an object above it.
func dottedPrefix(prefix, key string) bool {
	return key == prefix || strings.HasPrefix(key, prefix+".")
}

// numberOrString are the kinds, none a pointer, that a null reads as zero
// in.
var numberOrString = map[string]bool{
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
	"float32": true, "float64": true, "string": true,
}

// isNumberOrString reports whether kind spells a number or a string.
func isNumberOrString(kind string) bool { return numberOrString[kind] }

// isNotPointer reports whether kind spells a type that is not a pointer.
func isNotPointer(kind string) bool { return !strings.HasPrefix(kind, "*") }
