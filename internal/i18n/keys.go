// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package i18n

// The titles the elicitation package gives the one property of the forms it
// builds itself: a yes or no question and a choice among options.
const (
	// ElicitationSchemaConfirmTitle titles the boolean of a yes or no question.
	ElicitationSchemaConfirmTitle Key = "elicitation.schema.confirm.title"
	// ElicitationSchemaSelectionTitle titles the property of a single choice.
	ElicitationSchemaSelectionTitle Key = "elicitation.schema.selection.title"
	// ElicitationSchemaSelectionsTitle titles the property of a multiple choice.
	ElicitationSchemaSelectionsTitle Key = "elicitation.schema.selections.title"
)

// The titles of the text fields the guided creation flows ask for. Each
// English title is the property's own key, which is what a client showed
// before a field had a title of its own.
const (
	// InteractiveFieldTitle titles the field that asks for a title.
	InteractiveFieldTitle Key = "interactive.field.title"
	// InteractiveFieldDescription titles the field that asks for a description.
	InteractiveFieldDescription Key = "interactive.field.description"
	// InteractiveFieldLabels titles the field that asks for labels.
	InteractiveFieldLabels Key = "interactive.field.labels"
	// InteractiveFieldSourceBranch titles the field that asks for a merge
	// request's source branch.
	InteractiveFieldSourceBranch Key = "interactive.field.source_branch"
	// InteractiveFieldTargetBranch titles the field that asks for a merge
	// request's target branch.
	InteractiveFieldTargetBranch Key = "interactive.field.target_branch"
	// InteractiveFieldTagName titles the field that asks for a release's tag.
	InteractiveFieldTagName Key = "interactive.field.tag_name"
	// InteractiveFieldName titles the field that asks for a name.
	InteractiveFieldName Key = "interactive.field.name"
	// InteractiveFieldDefaultBranch titles the field that asks for a new
	// project's default branch.
	InteractiveFieldDefaultBranch Key = "interactive.field.default_branch"
)

// The texts more than one guided creation flow shows.
const (
	// InteractivePromptLabels asks for comma-separated labels.
	InteractivePromptLabels Key = "interactive.prompt.labels"
	// InteractiveSummaryDescription is the consent summary's description row,
	// {description} the escaped excerpt.
	InteractiveSummaryDescription Key = "interactive.summary.description"
	// InteractiveSummaryLabels is the consent summary's labels row, {labels}
	// the escaped list.
	InteractiveSummaryLabels Key = "interactive.summary.labels"
	// InteractiveProgressOptionalFields reports the step that asks for the
	// optional fields.
	InteractiveProgressOptionalFields Key = "interactive.progress.optional_fields"
)

// The texts of the guided issue creation, interactive.issue_create.
const (
	// InteractiveIssueCreateProgressDetails reports the step that asks for the
	// issue's title and description.
	InteractiveIssueCreateProgressDetails Key = "interactive.issue_create.progress.details"
	// InteractiveIssueCreatePromptTitle asks for the issue's title.
	InteractiveIssueCreatePromptTitle Key = "interactive.issue_create.prompt.title"
	// InteractiveIssueCreatePromptDescription asks for the issue's description.
	InteractiveIssueCreatePromptDescription Key = "interactive.issue_create.prompt.description"
	// InteractiveIssueCreatePromptConfidential asks whether the issue is
	// confidential.
	InteractiveIssueCreatePromptConfidential Key = "interactive.issue_create.prompt.confidential"
	// InteractiveIssueCreateProgressConfirming reports the consent step.
	InteractiveIssueCreateProgressConfirming Key = "interactive.issue_create.progress.confirming"
	// InteractiveIssueCreateSummary opens the consent summary, {project} and
	// {title} escaped.
	InteractiveIssueCreateSummary Key = "interactive.issue_create.summary"
	// InteractiveIssueCreateSummaryConfidential is the summary's row for a
	// confidential issue.
	InteractiveIssueCreateSummaryConfidential Key = "interactive.issue_create.summary.confidential"
	// InteractiveIssueCreateProgressCreating reports the creation request.
	InteractiveIssueCreateProgressCreating Key = "interactive.issue_create.progress.creating"
	// InteractiveIssueCreateProgressDone reports the issue created.
	InteractiveIssueCreateProgressDone Key = "interactive.issue_create.progress.done"
)

// The texts of the guided merge request creation, interactive.mr_create.
const (
	// InteractiveMrCreateProgressBranches reports the step that asks for the
	// branches.
	InteractiveMrCreateProgressBranches Key = "interactive.mr_create.progress.branches"
	// InteractiveMrCreatePromptSourceBranch asks for the source branch.
	InteractiveMrCreatePromptSourceBranch Key = "interactive.mr_create.prompt.source_branch"
	// InteractiveMrCreatePromptTargetBranch asks for the target branch.
	InteractiveMrCreatePromptTargetBranch Key = "interactive.mr_create.prompt.target_branch"
	// InteractiveMrCreateProgressDetails reports the step that asks for the
	// title and description.
	InteractiveMrCreateProgressDetails Key = "interactive.mr_create.progress.details"
	// InteractiveMrCreatePromptTitle asks for the merge request's title.
	InteractiveMrCreatePromptTitle Key = "interactive.mr_create.prompt.title"
	// InteractiveMrCreatePromptDescription asks for the merge request's
	// description.
	InteractiveMrCreatePromptDescription Key = "interactive.mr_create.prompt.description"
	// InteractiveMrCreatePromptRemoveSourceBranch asks whether the merge
	// removes the source branch.
	InteractiveMrCreatePromptRemoveSourceBranch Key = "interactive.mr_create.prompt.remove_source_branch"
	// InteractiveMrCreatePromptSquash asks whether the merge squashes.
	InteractiveMrCreatePromptSquash Key = "interactive.mr_create.prompt.squash"
	// InteractiveMrCreateProgressConfirming reports the consent step.
	InteractiveMrCreateProgressConfirming Key = "interactive.mr_create.progress.confirming"
	// InteractiveMrCreateSummary opens the consent summary, {project}, {title},
	// {source} and {target} escaped.
	InteractiveMrCreateSummary Key = "interactive.mr_create.summary"
	// InteractiveMrCreateSummaryRemoveSourceBranch is the summary's row for a
	// merge that removes the source branch.
	InteractiveMrCreateSummaryRemoveSourceBranch Key = "interactive.mr_create.summary.remove_source_branch"
	// InteractiveMrCreateSummarySquash is the summary's row for a merge that
	// squashes.
	InteractiveMrCreateSummarySquash Key = "interactive.mr_create.summary.squash"
	// InteractiveMrCreateProgressCreating reports the creation request.
	InteractiveMrCreateProgressCreating Key = "interactive.mr_create.progress.creating"
	// InteractiveMrCreateProgressDone reports the merge request created.
	InteractiveMrCreateProgressDone Key = "interactive.mr_create.progress.done"
)

// The texts of the guided release creation, interactive.release_create.
const (
	// InteractiveReleaseCreateProgressDetails reports the step that asks for
	// the tag and the name.
	InteractiveReleaseCreateProgressDetails Key = "interactive.release_create.progress.details"
	// InteractiveReleaseCreatePromptTagName asks for the release's tag.
	InteractiveReleaseCreatePromptTagName Key = "interactive.release_create.prompt.tag_name"
	// InteractiveReleaseCreatePromptName asks for the release's name.
	InteractiveReleaseCreatePromptName Key = "interactive.release_create.prompt.name"
	// InteractiveReleaseCreateProgressDescription reports the step that asks
	// for the description.
	InteractiveReleaseCreateProgressDescription Key = "interactive.release_create.progress.description"
	// InteractiveReleaseCreatePromptDescription asks for the release's notes.
	InteractiveReleaseCreatePromptDescription Key = "interactive.release_create.prompt.description"
	// InteractiveReleaseCreateProgressConfirming reports the consent step.
	InteractiveReleaseCreateProgressConfirming Key = "interactive.release_create.progress.confirming"
	// InteractiveReleaseCreateSummary opens the consent summary, {project},
	// {tag} and {name} escaped.
	InteractiveReleaseCreateSummary Key = "interactive.release_create.summary"
	// InteractiveReleaseCreateProgressCreating reports the creation request.
	InteractiveReleaseCreateProgressCreating Key = "interactive.release_create.progress.creating"
	// InteractiveReleaseCreateProgressDone reports the release created.
	InteractiveReleaseCreateProgressDone Key = "interactive.release_create.progress.done"
)

// The texts of the guided project creation, interactive.project_create.
const (
	// InteractiveProjectCreateProgressDetails reports the step that asks for
	// the name and description.
	InteractiveProjectCreateProgressDetails Key = "interactive.project_create.progress.details"
	// InteractiveProjectCreatePromptName asks for the project's name.
	InteractiveProjectCreatePromptName Key = "interactive.project_create.prompt.name"
	// InteractiveProjectCreatePromptDescription asks for the project's
	// description.
	InteractiveProjectCreatePromptDescription Key = "interactive.project_create.prompt.description"
	// InteractiveProjectCreateProgressSettings reports the step that asks for
	// the settings.
	InteractiveProjectCreateProgressSettings Key = "interactive.project_create.progress.settings"
	// InteractiveProjectCreatePromptVisibility asks for the visibility.
	InteractiveProjectCreatePromptVisibility Key = "interactive.project_create.prompt.visibility"
	// InteractiveProjectCreatePromptInitializeWithReadme asks whether the
	// repository starts with a README.
	InteractiveProjectCreatePromptInitializeWithReadme Key = "interactive.project_create.prompt.initialize_with_readme"
	// InteractiveProjectCreatePromptDefaultBranch asks for the default branch.
	InteractiveProjectCreatePromptDefaultBranch Key = "interactive.project_create.prompt.default_branch"
	// InteractiveProjectCreateProgressConfirming reports the consent step.
	InteractiveProjectCreateProgressConfirming Key = "interactive.project_create.progress.confirming"
	// InteractiveProjectCreateSummary opens the consent summary, {name} and
	// {visibility} escaped.
	InteractiveProjectCreateSummary Key = "interactive.project_create.summary"
	// InteractiveProjectCreateSummaryReadme is the summary's row for a
	// repository that starts with a README.
	InteractiveProjectCreateSummaryReadme Key = "interactive.project_create.summary.readme"
	// InteractiveProjectCreateSummaryDefaultBranch is the summary's default
	// branch row, {branch} escaped.
	InteractiveProjectCreateSummaryDefaultBranch Key = "interactive.project_create.summary.default_branch"
	// InteractiveProjectCreateProgressCreating reports the creation request.
	InteractiveProjectCreateProgressCreating Key = "interactive.project_create.progress.creating"
	// InteractiveProjectCreateProgressDone reports the project created.
	InteractiveProjectCreateProgressDone Key = "interactive.project_create.progress.done"
)

// The confirmations of an action that cannot be undone. Each is asked of a
// person and, when the client cannot ask, sent to the model in English as the
// refusal's opening sentence.
const (
	// ConfirmDestructiveStandalone asks before a destructive standalone tool
	// runs, {tool} the quoted tool name.
	ConfirmDestructiveStandalone Key = "confirm.destructive.standalone"
	// ConfirmDestructiveMeta asks before a destructive action of a meta tool
	// runs, {tool} the tool and {action} the action.
	ConfirmDestructiveMeta Key = "confirm.destructive.meta"
	// ConfirmDestructiveIndividual asks before a destructive individual tool
	// runs, {tool} the tool.
	ConfirmDestructiveIndividual Key = "confirm.destructive.individual"
	// ConfirmPullMirrorOverwrite asks before a pull mirror is armed to
	// overwrite diverged branches, {project} the project and {source} what it
	// pulls from.
	ConfirmPullMirrorOverwrite Key = "confirm.pull_mirror.overwrite"
	// ConfirmPullMirrorOverwriteWhileOff asks before a call leaves a pull
	// mirror off with the overwrite of diverged branches set, which starts
	// once the mirror is turned on, {project} the project and {source} what
	// it pulls from.
	ConfirmPullMirrorOverwriteWhileOff Key = "confirm.pull_mirror.overwrite_while_off"
	// ConfirmPullMirrorOverwriteWiden asks before a call lets a pull mirror
	// that overwrites diverged branches pull branches it skipped, {project}
	// the project, {branches} the branches it pulls after the call and
	// {source} what it pulls them from.
	ConfirmPullMirrorOverwriteWiden Key = "confirm.pull_mirror.overwrite_widen"
	// ConfirmPullMirrorBranchesAll names every branch, for a mirror that
	// pulls them all.
	ConfirmPullMirrorBranchesAll Key = "confirm.pull_mirror.branches_all"
	// ConfirmPullMirrorBranchesProtected names the protected branches, for a
	// mirror that pulls only those.
	ConfirmPullMirrorBranchesProtected Key = "confirm.pull_mirror.branches_protected"
	// ConfirmPullMirrorBranchesMatching names the branches whose names match
	// {regex}, the quoted regex a mirror pulls through.
	ConfirmPullMirrorBranchesMatching Key = "confirm.pull_mirror.branches_matching"
	// ConfirmPullMirrorConfiguredSource names the source a pull mirror already
	// has, for a call that does not change it.
	ConfirmPullMirrorConfiguredSource Key = "confirm.pull_mirror.configured_source"
	// ConfirmWorkItemClear asks before an update empties a work item's lists,
	// {losses} what it removes, {path} and {iid} the work item.
	ConfirmWorkItemClear Key = "confirm.work_item.clear"
	// ConfirmWorkItemAssigneesUnknown names the assignees a clear removes when
	// the current list could not be read.
	ConfirmWorkItemAssigneesUnknown Key = "confirm.work_item.assignees_unknown"
	// ConfirmWorkItemAssignees names the {count} assignees a clear removes.
	ConfirmWorkItemAssignees Key = "confirm.work_item.assignees"
	// ConfirmWorkItemCrmContacts names the CRM contacts a clear removes.
	ConfirmWorkItemCrmContacts Key = "confirm.work_item.crm_contacts"
	// ConfirmPushRuleRelax asks before an edit relaxes push rules, {target}
	// the project or group they belong to and {changes} what the call does to
	// them, each a sentence fragment that continues "This call".
	ConfirmPushRuleRelax Key = "confirm.push_rule.relax"
	// ConfirmPushRuleProject names the project {id} whose push rules an edit
	// relaxes.
	ConfirmPushRuleProject Key = "confirm.push_rule.project"
	// ConfirmPushRuleGroup names the group {id} whose push rules an edit
	// relaxes.
	ConfirmPushRuleGroup Key = "confirm.push_rule.group"
	// ConfirmPushRuleSwitchOff names the rule {setting} an edit turns off.
	ConfirmPushRuleSwitchOff Key = "confirm.push_rule.switch_off"
	// ConfirmPushRulePatternRemoved names the pattern {setting} an edit
	// empties.
	ConfirmPushRulePatternRemoved Key = "confirm.push_rule.pattern_removed"
	// ConfirmPushRulePatternReplaced names the pattern {setting} an edit
	// replaces with a different one.
	ConfirmPushRulePatternReplaced Key = "confirm.push_rule.pattern_replaced"
	// ConfirmPushRuleSizeRaised names the file size limit an edit raises,
	// {from} and {to} in megabytes.
	ConfirmPushRuleSizeRaised Key = "confirm.push_rule.size_raised"
	// ConfirmPushRuleSizeRemoved names the file size limit of {from}
	// megabytes an edit removes.
	ConfirmPushRuleSizeRemoved Key = "confirm.push_rule.size_removed"
	// ConfirmPushRuleUnread names the rule {setting} an edit may relax when
	// the current rules could not be read.
	ConfirmPushRuleUnread Key = "confirm.push_rule.unread"
	// ConfirmTargetProject names the project {id} a guarded call acts on, in
	// the questions that name their target as "in {target}".
	ConfirmTargetProject Key = "confirm.target.project"
	// ConfirmTargetGroup names the group {id} a guarded call acts on.
	ConfirmTargetGroup Key = "confirm.target.group"
	// ConfirmTargetInstance names the GitLab instance, for an object that
	// belongs to no project or group.
	ConfirmTargetInstance Key = "confirm.target.instance"
	// ConfirmVariableValue asks before an update replaces the value of the
	// CI/CD variable {key} in {target}. It never shows a value.
	ConfirmVariableValue Key = "confirm.variable.value"
	// ConfirmUserAccess asks before an administrator's edit replaces what
	// user {id} signs in or recovers the account with, {changes} each a
	// sentence fragment that continues "This call".
	ConfirmUserAccess Key = "confirm.user_access.replace"
	// ConfirmUserAccessPassword names the password an edit replaces.
	ConfirmUserAccessPassword Key = "confirm.user_access.password"
	// ConfirmUserAccessEmail names the address {email} an edit makes the
	// account's.
	ConfirmUserAccessEmail Key = "confirm.user_access.email"
	// ConfirmUserAccessIdentity names the external identity an edit replaces.
	ConfirmUserAccessIdentity Key = "confirm.user_access.identity"
	// ConfirmUserHardDelete asks before user {id} is deleted together with
	// their contributions and the groups they alone own.
	ConfirmUserHardDelete Key = "confirm.user.hard_delete"
	// ConfirmHookDelivery asks before a call changes where webhook {hook} in
	// {target} delivers or replaces a secret it sends, {changes} each a
	// sentence fragment that continues "This call".
	ConfirmHookDelivery Key = "confirm.hook.delivery"
	// ConfirmHookURL names the origin {url} a call points a webhook at and
	// the origin {current} it delivers to now.
	ConfirmHookURL Key = "confirm.hook.url"
	// ConfirmHookURLSameHost names the origin {url} a webhook keeps when a
	// call sends another address on it, since the two addresses shown as
	// their origins would read as one origin instead of itself.
	ConfirmHookURLSameHost Key = "confirm.hook.url_same_host"
	// ConfirmHookURLUnread names the origin {url} a call sends when the
	// webhook could not be read.
	ConfirmHookURLUnread Key = "confirm.hook.url_unread"
	// ConfirmHookToken names the write-only {token} a call replaces: token
	// or signing_token, the parameter's own name.
	ConfirmHookToken Key = "confirm.hook.token"
	// ConfirmHookTokenRemoved says that a call removes the token of a
	// webhook. The signing token has no such call, since GitLab refuses an
	// empty one.
	ConfirmHookTokenRemoved Key = "confirm.hook.token_removed"
	// ConfirmHookValue names the entry {key} of the write-only map {field},
	// url_variables or custom_headers, that a call replaces.
	ConfirmHookValue Key = "confirm.hook.value"
	// ConfirmHookValueUnread names the entry {key} of {field} a call may
	// replace when the webhook could not be read.
	ConfirmHookValueUnread Key = "confirm.hook.value_unread"
	// ConfirmImportOverwrite asks before a project import overwrites the
	// project at {path}.
	ConfirmImportOverwrite Key = "confirm.import.overwrite"
	// ConfirmCommitForce asks before a commit resets branch {branch} in
	// {target} to its starting point.
	ConfirmCommitForce Key = "confirm.commit.force"
	// ConfirmExportUpload asks before an export of {target} is uploaded to
	// the origin {url}.
	ConfirmExportUpload Key = "confirm.export.upload"
	// ConfirmStatusCheck asks before an edit changes where external status
	// check {check} in {target} sends merge requests, or replaces or removes
	// its shared secret, {changes} each a sentence fragment that continues
	// "This call".
	ConfirmStatusCheck Key = "confirm.status_check.delivery"
	// ConfirmStatusCheckURL names the origin {url} an edit points an external
	// status check or an external compliance control at.
	ConfirmStatusCheckURL Key = "confirm.status_check.url"
	// ConfirmStatusCheckSecret names the shared secret an edit of either
	// replaces.
	ConfirmStatusCheckSecret Key = "confirm.status_check.secret"
	// ConfirmStatusCheckSecretRemoved says that an edit removes the shared
	// secret of an external status check.
	ConfirmStatusCheckSecretRemoved Key = "confirm.status_check.secret_removed"
	// ConfirmComplianceProjectsRemoved asks before compliance framework
	// {framework} is taken from {projects}, numeric IDs joined with commas.
	ConfirmComplianceProjectsRemoved Key = "confirm.compliance.projects_removed"
	// ConfirmComplianceFrameworksDropped asks before the frameworks a call
	// sets take {frameworks}, names joined with commas, from {target}.
	ConfirmComplianceFrameworksDropped Key = "confirm.compliance.frameworks_dropped"
	// ConfirmComplianceFrameworksUnknown asks before the frameworks of
	// {target} are replaced when the ones it carries could not be read.
	ConfirmComplianceFrameworksUnknown Key = "confirm.compliance.frameworks_unknown"
	// ConfirmComplianceExternalControl asks before a call creates external
	// compliance controls that send projects to {hosts}, origins joined with
	// commas.
	ConfirmComplianceExternalControl Key = "confirm.compliance.external_control"
	// ConfirmComplianceControlsReplaced asks before the controls of
	// compliance requirement {requirement} are replaced with {controls}, names
	// joined with commas.
	ConfirmComplianceControlsReplaced Key = "confirm.compliance.controls_replaced"
	// ConfirmComplianceControlsReplacedExternal asks the same of a list with
	// external controls, which send projects to {hosts}.
	ConfirmComplianceControlsReplacedExternal Key = "confirm.compliance.controls_replaced_external"
	// ConfirmComplianceControlsRemoved asks before every control of compliance
	// requirement {requirement} is removed.
	ConfirmComplianceControlsRemoved Key = "confirm.compliance.controls_removed"
	// ConfirmComplianceControl asks before an edit changes where compliance
	// control {control} sends projects, or replaces the secret that signs
	// them, {changes} each a sentence fragment that continues "This call".
	ConfirmComplianceControl Key = "confirm.compliance.control_delivery"
	// ConfirmComplianceControlSends says that an edit turns on the requests
	// of a control that keeps the address it has.
	ConfirmComplianceControlSends Key = "confirm.compliance.control_sends"
	// ConfirmAuditStream asks before an update changes where audit event
	// streaming destination {destination} of {target} sends the audit trail,
	// or a secret it sends, {changes} each a sentence fragment that continues
	// "This call".
	ConfirmAuditStream Key = "confirm.audit_stream.delivery"
	// ConfirmAuditStreamCategory names the category an update moves a
	// destination to, {category}, and the one it leaves, {current}.
	ConfirmAuditStreamCategory Key = "confirm.audit_stream.category"
	// ConfirmAuditStreamURL names the origin {url} an update points a
	// destination at, and the origin {current} it leaves.
	ConfirmAuditStreamURL Key = "confirm.audit_stream.url"
	// ConfirmAuditStreamURLSameHost says that an update keeps the host {url}
	// and changes the path or the query under it.
	ConfirmAuditStreamURLSameHost Key = "confirm.audit_stream.url_same_host"
	// ConfirmAuditStreamURLNew names the origin {url} of a destination that
	// had no address, since it was of another category.
	ConfirmAuditStreamURLNew Key = "confirm.audit_stream.url_new"
	// ConfirmAuditStreamSetting names a setting {field} an update changes from
	// {current} to {value}.
	ConfirmAuditStreamSetting Key = "confirm.audit_stream.setting"
	// ConfirmAuditStreamSettingNew names a setting {field} an update sets to
	// {value} on a destination that had none.
	ConfirmAuditStreamSettingNew Key = "confirm.audit_stream.setting_new"
	// ConfirmAuditStreamSecret names the secret of a destination an update
	// replaces.
	ConfirmAuditStreamSecret Key = "confirm.audit_stream.secret" //nolint:gosec // G101: a message key, not a credential.
	// ConfirmAuditStreamHeader names the header {key} whose value an update
	// replaces.
	ConfirmAuditStreamHeader Key = "confirm.audit_stream.header"
	// ConfirmAuditStreamHeaderRemoved names the header {key} an update removes.
	ConfirmAuditStreamHeaderRemoved Key = "confirm.audit_stream.header_removed"
	// ConfirmQuickActions asks before a note body or a description is sent
	// that carries quick actions GitLab runs when it saves the text,
	// {effects} each a sentence fragment that continues "this call" and
	// quotes its line of the text as {line}.
	ConfirmQuickActions Key = "confirm.quick_action.run"
	// ConfirmQuickActionMove names a /move line, which moves the item.
	ConfirmQuickActionMove Key = "confirm.quick_action.move"
	// ConfirmQuickActionMerge names a /merge line, which merges the merge
	// request.
	ConfirmQuickActionMerge Key = "confirm.quick_action.merge"
	// ConfirmQuickActionPromote names a /promote line, which makes an epic of
	// the issue.
	ConfirmQuickActionPromote Key = "confirm.quick_action.promote"
	// ConfirmQuickActionTicket names a /convert_to_ticket line, which makes
	// the issue a Service Desk ticket.
	ConfirmQuickActionTicket Key = "confirm.quick_action.convert_to_ticket"
	// ConfirmQuickActionAddEmail names an /add_email line, which adds outside
	// addresses as participants.
	ConfirmQuickActionAddEmail Key = "confirm.quick_action.add_email"
	// ConfirmQuickActionPublish names a /publish line, which publishes the
	// issue on the status page.
	ConfirmQuickActionPublish Key = "confirm.quick_action.publish"
	// ConfirmQuickActionUnapprove names an /unapprove line, which withdraws
	// the caller's approval of the merge request.
	ConfirmQuickActionUnapprove Key = "confirm.quick_action.unapprove"
	// ConfirmQuickActionUnlink names an /unlink line, which removes the link
	// between the item and another.
	ConfirmQuickActionUnlink Key = "confirm.quick_action.unlink"
	// ConfirmQuickActionRemoveParent names a /remove_epic, /remove_parent or
	// /remove_parent_epic line, which takes the item out of its epic or its
	// parent.
	ConfirmQuickActionRemoveParent Key = "confirm.quick_action.remove_parent"
	// ConfirmQuickActionRemoveChild names a /remove_child or
	// /remove_child_epic line, which takes a child out of the item.
	ConfirmQuickActionRemoveChild Key = "confirm.quick_action.remove_child"
	// ConfirmQuickActionUnassign names an /unassign line, which removes
	// assignees from the item: every one of them when it names nobody or the
	// item takes a single assignee.
	ConfirmQuickActionUnassign Key = "confirm.quick_action.unassign"
	// ConfirmQuickActionReassign names a /reassign line that names nobody,
	// which removes every assignee of the item.
	ConfirmQuickActionReassign Key = "confirm.quick_action.reassign"
	// ConfirmQuickActionRemoveContacts names a /remove_contacts line, which
	// removes CRM contacts from the item.
	ConfirmQuickActionRemoveContacts Key = "confirm.quick_action.remove_contacts"
	// ConfirmQuickActionMore counts the {count} lines of the same kinds that
	// the question does not quote.
	ConfirmQuickActionMore Key = "confirm.quick_action.more"
)

// The questions asked before an update takes an item out of its epic or its
// parent, or removes every assignee of an issue, a merge request or an epic.
const (
	// ConfirmIssueEpicRemove asks before an issue update takes issue {iid}
	// of {target} out of its epic.
	ConfirmIssueEpicRemove Key = "confirm.parent.issue_epic_remove"
	// ConfirmWorkItemParentRemove asks before a work item update takes work
	// item {path}#{iid} out of its parent.
	ConfirmWorkItemParentRemove Key = "confirm.parent.work_item_remove"
	// ConfirmEpicParentRemove asks before an epic update takes epic
	// {path}&{iid} out of its parent epic.
	ConfirmEpicParentRemove Key = "confirm.parent.epic_remove"
	// ConfirmIssueAssigneesClear asks before an issue update removes
	// {losses} from issue {iid} of {target}.
	ConfirmIssueAssigneesClear Key = "confirm.assignees.issue_clear"
	// ConfirmMergeRequestAssigneesClear asks before a merge request update
	// removes {losses} from merge request {iid} of {target}.
	ConfirmMergeRequestAssigneesClear Key = "confirm.assignees.merge_request_clear"
	// ConfirmEpicAssigneesClear asks before an epic update removes {losses}
	// from epic {path}&{iid}.
	ConfirmEpicAssigneesClear Key = "confirm.assignees.epic_clear"
)

// CommonListAnd is the conjunction [L] joins a list with.
const CommonListAnd Key = "common.list.and"

// The progress messages of long operations.
const (
	// ProgressUploadReading reports {read} of {total} bytes read before an
	// upload.
	ProgressUploadReading Key = "progress.upload.reading"
	// ProgressUploadHandover reports the {read} bytes handed to the upload.
	ProgressUploadHandover Key = "progress.upload.handover"
	// ProgressDownloadBytes reports {written} bytes of a download of unknown
	// size.
	ProgressDownloadBytes Key = "progress.download.bytes"
	// ProgressDownloadOfTotal reports {written} of {total} bytes downloaded.
	ProgressDownloadOfTotal Key = "progress.download.of_total"
	// ProgressPipelineWaitPoll reports one read of the {pipeline} a wait
	// polls, the {attempt}th.
	ProgressPipelineWaitPoll Key = "progress.pipeline_wait.poll"
	// ProgressJobWaitPoll reports one read of the {job} a wait polls, the
	// {attempt}th.
	ProgressJobWaitPoll Key = "progress.job_wait.poll"
	// ProgressGroupTransferWait reports the wait for a group's transfer.
	ProgressGroupTransferWait Key = "progress.group_transfer.wait"
	// ProgressProjectTransferWait reports the wait for a project's transfer to
	// {namespace}.
	ProgressProjectTransferWait Key = "progress.project_transfer.wait"
	// ProgressPackagePublishFile reports file {index} of {count}, {name},
	// being published.
	ProgressPackagePublishFile Key = "progress.package_publish.file"
	// ProgressPackagePublishDone reports {published} of {count} files
	// published.
	ProgressPackagePublishDone Key = "progress.package_publish.done"
)
