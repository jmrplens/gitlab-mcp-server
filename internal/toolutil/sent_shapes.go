// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// The shapes in this file are what GitLab sends on an object that the
// client-go struct decoding it does not carry, each read from the captured
// response beside the SDK's own decode (ADR-0021) and named after the Grape
// entity that renders it. A reader takes the capture of one request and
// decodes it into the shape; a list reader holds its count to the SDK's.

// UserBasicOutput mirrors lib/api/entities/user_basic.rb, the user object
// GitLab renders on a note's author and resolver and on a runner's creator.
type UserBasicOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	PublicEmail string `json:"public_email,omitempty"`
	Name        string `json:"name"`
	State       string `json:"state,omitempty"`
	Locked      bool   `json:"locked"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
}

// RunnerExtra is what lib/api/entities/ci/runner.rb sends on a runner that
// client-go's Runner and RunnerDetails do not carry: when it was created,
// who created it, sent to a caller allowed to read that user, and the job
// execution status. TokenExpiresAt is what lib/api/entities/ci/runner_details.rb
// adds from GitLab 19.5 for a caller allowed to read the runner's sensitive
// data, so a list row never carries it and RunnerDetails does not model it.
type RunnerExtra struct {
	CreatedAt          *time.Time       `json:"created_at"`
	CreatedBy          *UserBasicOutput `json:"created_by"`
	JobExecutionStatus string           `json:"job_execution_status"`
	TokenExpiresAt     *time.Time       `json:"token_expires_at"`
}

// CapturedRunner reads, off the captured answer to a request for one
// runner, the fields client-go's runner structs do not model.
func CapturedRunner(capture *gitlabclient.ResponseCapture) (RunnerExtra, error) {
	return capturedOne[RunnerExtra](capture)
}

// CapturedRunners reads the same off a list answer, one extra per runner in
// order, the count held to what the SDK decoded.
func CapturedRunners(capture *gitlabclient.ResponseCapture, decoded int) ([]RunnerExtra, error) {
	return capturedList[RunnerExtra](capture, decoded, "runners")
}

// LintJobOutput is one job of the jobs array a CI lint answer carries when
// include_jobs is set, built by lib/gitlab/ci/lint.rb from the processed
// configuration: the name, stage and scripts client-go's ProjectLintJob
// decodes, and the rest of the job as [LintJobExtra] reads it. A static
// check carries only, except and needs as the configuration spelled them,
// so those three keep the JSON shape GitLab sent, and environment is the
// name on a pipeline simulation and the configuration on a static check.
//
// It is a type of its own rather than ProjectLintJob because it publishes
// more than ProjectLintJob carries, which is why the 1:1 audit's structs
// scope reports cilint.Output's jobs as a type mismatch and the committed
// baseline holds that finding.
type LintJobOutput struct {
	Name         string   `json:"name"`
	Stage        string   `json:"stage"`
	BeforeScript []string `json:"before_script"`
	Script       []string `json:"script"`
	AfterScript  []string `json:"after_script"`
	TagList      []string `json:"tag_list"`
	Only         any      `json:"only,omitempty"`
	Except       any      `json:"except,omitempty"`
	Environment  any      `json:"environment,omitempty"`
	When         string   `json:"when"`
	AllowFailure bool     `json:"allow_failure"`
	Needs        any      `json:"needs,omitempty"`
}

// LintJobExtra is what one job of a CI lint answer carries that client-go's
// ProjectLintJob does not: everything but the name, the stage and the three
// scripts.
type LintJobExtra struct {
	TagList      []string `json:"tag_list"`
	Only         any      `json:"only,omitempty"`
	Except       any      `json:"except,omitempty"`
	Environment  any      `json:"environment,omitempty"`
	When         string   `json:"when"`
	AllowFailure bool     `json:"allow_failure"`
	Needs        any      `json:"needs,omitempty"`
}

// LintExtra is what lib/api/entities/ci/lint/result.rb sends that
// client-go's ProjectLintResult does not carry: the part of each job
// ProjectLintJob leaves out, in the order GitLab sent the jobs.
type LintExtra struct {
	Jobs []LintJobExtra `json:"jobs"`
}

// CapturedLint reads, off the captured answer to a lint request, the part
// of each job client-go does not model.
func CapturedLint(capture *gitlabclient.ResponseCapture) (LintExtra, error) {
	return capturedOne[LintExtra](capture)
}

// LintJobs joins each job client-go decoded to the part of it the capture
// read, by position, since both decoded the same array. A count that
// differs is reported rather than joined, as [capturedList] reports it.
func LintJobs(jobs []gl.ProjectLintJob, extra LintExtra) ([]LintJobOutput, error) {
	if len(extra.Jobs) != len(jobs) {
		return nil, fmt.Errorf("the captured answer holds %d lint jobs and the SDK decoded %d", len(extra.Jobs), len(jobs))
	}
	if jobs == nil {
		return nil, nil
	}
	out := make([]LintJobOutput, len(jobs))
	for i, job := range jobs {
		rest := extra.Jobs[i]
		out[i] = LintJobOutput{
			Name:         job.Name,
			Stage:        job.Stage,
			BeforeScript: job.BeforeScript,
			Script:       job.Script,
			AfterScript:  job.AfterScript,
			TagList:      rest.TagList,
			Only:         rest.Only,
			Except:       rest.Except,
			Environment:  rest.Environment,
			When:         rest.When,
			AllowFailure: rest.AllowFailure,
			Needs:        rest.Needs,
		}
	}
	return out, nil
}

// LabelExtra is what lib/api/entities/label.rb sends on a label that
// client-go's Label and GroupLabel do not carry: the description rendered
// as HTML, sent on every label.
type LabelExtra struct {
	DescriptionHTML string `json:"description_html"`
}

// CapturedLabel reads, off the captured answer to a request for one label,
// the field client-go's label structs do not model.
func CapturedLabel(capture *gitlabclient.ResponseCapture) (LabelExtra, error) {
	return capturedOne[LabelExtra](capture)
}

// CapturedLabels reads the same off a list answer, one extra per label in
// order, the count held to what the SDK decoded.
func CapturedLabels(capture *gitlabclient.ResponseCapture, decoded int) ([]LabelExtra, error) {
	return capturedList[LabelExtra](capture, decoded, "labels")
}

// GroupTokenExtra is what the personal access tokens of a group's credential
// inventory carry beyond client-go's GroupPersonalAccessToken: the grants of a
// fine-grained token, which PersonalAccessToken models and
// GroupPersonalAccessToken does not.
type GroupTokenExtra struct {
	GranularScopes []TokenGranularScopeOutput `json:"granular_scopes"`
}

// CapturedGroupTokens reads that off the captured answer to a page of the
// inventory, one extra per token in order, the count held to what the SDK
// decoded.
func CapturedGroupTokens(capture *gitlabclient.ResponseCapture, decoded int) ([]GroupTokenExtra, error) {
	return capturedList[GroupTokenExtra](capture, decoded, "tokens")
}

// ImpersonationTokenExtra is what lib/api/entities/impersonation_token.rb
// sends that client-go's ImpersonationToken does not carry. Its impersonation
// flag is its own; user_id comes from the personal access token entity it
// inherits, which the SDK models on PersonalAccessToken and not on
// ImpersonationToken.
type ImpersonationTokenExtra struct {
	Impersonation bool  `json:"impersonation"`
	UserID        int64 `json:"user_id"`
}

// CapturedImpersonationToken reads, off the captured answer to a request for
// one impersonation token, the fields client-go's ImpersonationToken does not
// model.
func CapturedImpersonationToken(capture *gitlabclient.ResponseCapture) (ImpersonationTokenExtra, error) {
	return capturedOne[ImpersonationTokenExtra](capture)
}

// CapturedImpersonationTokens reads the same off a list answer, one extra per
// token in order, the count held to what the SDK decoded.
func CapturedImpersonationTokens(capture *gitlabclient.ResponseCapture, decoded int) ([]ImpersonationTokenExtra, error) {
	return capturedList[ImpersonationTokenExtra](capture, decoded, "impersonation tokens")
}

// ResourceTokenExtra is what lib/api/entities/resource_access_token.rb sends
// on a project or group access token that the SDK's resource access token does
// not carry: the name of the default or custom role its bot user holds, which
// kind of resource the token belongs to and its id, the last absent when the
// bot user has no namespace. The role is sent from GitLab 19.7.
type ResourceTokenExtra struct {
	Role         string `json:"role"`
	ResourceType string `json:"resource_type"`
	ResourceID   int64  `json:"resource_id"`
}

// CapturedResourceToken reads, off the captured answer to a request for one
// project or group access token, the fields the SDK's resource access token
// does not model.
func CapturedResourceToken(capture *gitlabclient.ResponseCapture) (ResourceTokenExtra, error) {
	return capturedOne[ResourceTokenExtra](capture)
}

// CapturedResourceTokens reads the same off a list answer, one extra per
// token in order, the count held to what the SDK decoded.
func CapturedResourceTokens(capture *gitlabclient.ResponseCapture, decoded int) ([]ResourceTokenExtra, error) {
	return capturedList[ResourceTokenExtra](capture, decoded, "resource access tokens")
}

// IntegrationExtra is what lib/api/entities/integration.rb sends that
// client-go's Integration does not carry: the rules that decide which events a
// chat integration posts about, keyed by the kind of object. GitLab sends it
// from 19.7, and only for a chat integration.
type IntegrationExtra struct {
	Filter map[string]any `json:"filter"`
}

// CapturedIntegration reads it off the captured answer to a request for one
// integration.
func CapturedIntegration(capture *gitlabclient.ResponseCapture) (IntegrationExtra, error) {
	return capturedOne[IntegrationExtra](capture)
}

// CapturedIntegrations reads the same off a list answer, one extra per
// integration in order, the count held to what the SDK decoded.
func CapturedIntegrations(capture *gitlabclient.ResponseCapture, decoded int) ([]IntegrationExtra, error) {
	return capturedList[IntegrationExtra](capture, decoded, "integrations")
}

// PagesSettingsExtra is the primary domain of a project's Pages site as
// lib/api/entities/pages/project_settings.rb sends it, under
// pages_primary_domain. client-go decodes primary_domain, the name GitLab's
// documentation gives it and its answer never carries, and so always reads it
// as empty.
type PagesSettingsExtra struct {
	PagesPrimaryDomain string `json:"pages_primary_domain"`
}

// CapturedPagesSettings reads it off the captured answer to a request for a
// project's Pages settings.
func CapturedPagesSettings(capture *gitlabclient.ResponseCapture) (PagesSettingsExtra, error) {
	return capturedOne[PagesSettingsExtra](capture)
}

// PipelineMeasures is how long a pipeline ran and queued, as GitLab sends
// them: null for a pipeline that has not run (created, skipped, waiting on a
// manual job), which client-go's Pipeline and PipelineInfo decode as int64
// and so read as 0, a pipeline that ran for no time at all. Read from the
// captured response (ADR-0021).
type PipelineMeasures struct {
	Duration       *int64 `json:"duration"`
	QueuedDuration *int64 `json:"queued_duration"`
}

// PipelineExtra is what a pipeline rendered whole by
// lib/api/entities/ci/pipeline.rb carries that client-go's Pipeline reads
// differently: the two durations as GitLab measured them. Whether the
// pipeline is archived, the other key once read here, client-go's Pipeline
// models since v3.36.0.
type PipelineExtra struct {
	PipelineMeasures
}

// JobMeasures is how long a job ran and queued and the coverage it reported,
// as GitLab sends them: null for a job that never started, or that reported
// no coverage, which client-go's Job and Bridge decode as float64 and so read
// as 0. A pointer keeps both meanings, so a job measured at 0 seconds or at
// 0% coverage keeps its 0. Read from the captured response (ADR-0021).
//
// User is what the job's user carries that client-go's User does not model:
// lib/api/entities/ci/job.rb and ci/bridge.rb render the user with
// API::Entities::User, which sends the three counts [UserCounts] holds to a
// caller who may read the profile. It is nil for a job GitLab rendered with
// no user.
type JobMeasures struct {
	Duration       *float64    `json:"duration"`
	QueuedDuration *float64    `json:"queued_duration"`
	Coverage       *float64    `json:"coverage"`
	User           *UserCounts `json:"user"`
}

// JobExtra is what a job sends that client-go's Job does not carry: its
// measures, and the keys of its pipeline gl.JobPipeline leaves out.
// lib/api/entities/ci/job_basic.rb renders the pipeline with
// ::API::Entities::Ci::PipelineBasic, and gl.JobPipeline decodes its id,
// project_id, ref, sha and status alone. A bridge reads [BridgeExtra]
// instead, since client-go decodes a bridge's pipeline whole.
type JobExtra struct {
	JobMeasures
	Pipeline *JobPipelineExtra `json:"pipeline"`
}

// JobPipelineExtra is the rest of the PipelineBasic a job's pipeline is
// rendered with, which gl.JobPipeline does not model. It reads none of the
// keys gl.JobPipeline does model, so nothing is read twice.
type JobPipelineExtra struct {
	IID       int64      `json:"iid"`
	Source    string     `json:"source"`
	CreatedAt *time.Time `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at"`
	WebURL    string     `json:"web_url"`
}

// CapturedJob reads what a job sends beside client-go's decode off the
// captured answer to a request that returned one job.
func CapturedJob(capture *gitlabclient.ResponseCapture) (JobExtra, error) {
	return capturedOne[JobExtra](capture)
}

// CapturedJobs reads the same off a list answer, one per job in order, the
// count held to what the SDK decoded.
func CapturedJobs(capture *gitlabclient.ResponseCapture, decoded int) ([]JobExtra, error) {
	return capturedList[JobExtra](capture, decoded, "jobs")
}

// CapturedPipeline reads, off the captured answer to a request for one
// pipeline, the measures client-go's Pipeline reads a null of as 0.
func CapturedPipeline(capture *gitlabclient.ResponseCapture) (PipelineExtra, error) {
	return capturedOne[PipelineExtra](capture)
}

// PipelineTriggerExtra is when a trigger token stops working, exposed under no
// condition and null on a token that never expires.
type PipelineTriggerExtra struct {
	ExpiresAt *time.Time `json:"expires_at"`
}

// CapturedPipelineTrigger reads it off the captured answer to a request for
// one trigger.
func CapturedPipelineTrigger(capture *gitlabclient.ResponseCapture) (PipelineTriggerExtra, error) {
	return capturedOne[PipelineTriggerExtra](capture)
}

// CapturedPipelineTriggers reads the same off a list answer, one extra per
// trigger in order, the count held to what the SDK decoded.
func CapturedPipelineTriggers(capture *gitlabclient.ResponseCapture, decoded int) ([]PipelineTriggerExtra, error) {
	return capturedList[PipelineTriggerExtra](capture, decoded, "pipeline triggers")
}

// ProtectedRefAccessExtra is what lib/api/entities/protected_ref_access.rb and
// its EE prepend send on one access level of a protected branch that
// client-go's BranchAccessDescription and GroupBranchAccessDescription do not
// carry: the name of the custom member role the level grants. GitLab exposes
// it beside member_role_id only where custom roles are licensed, which is
// Ultimate, and as null on a level that grants no custom role.
type ProtectedRefAccessExtra struct {
	MemberRoleName string `json:"member_role_name"`
}

// ProtectedRefAccessExtras holds one ProtectedRefAccessExtra per entry of each
// of a protected branch's three access level arrays, in GitLab's order, which
// is the order the SDK decodes them in.
type ProtectedRefAccessExtras struct {
	PushAccessLevels      []ProtectedRefAccessExtra `json:"push_access_levels"`
	MergeAccessLevels     []ProtectedRefAccessExtra `json:"merge_access_levels"`
	UnprotectAccessLevels []ProtectedRefAccessExtra `json:"unprotect_access_levels"`
}

// MemberRoleNameAt returns the custom role name the access level at index i
// of extras carries, and "" for an index the capture holds no entry for. The
// capture holds the bytes the SDK decoded, so its arrays are as long as the
// SDK's; the bound keeps a converter from indexing past one regardless.
func MemberRoleNameAt(extras []ProtectedRefAccessExtra, i int) string {
	if i < 0 || i >= len(extras) {
		return ""
	}
	return extras[i].MemberRoleName
}

// ProtectedBranchExtra is what Entities::ProtectedBranch sends that client-go's
// ProtectedBranch does not carry: whether the rule was inherited from the
// group rather than declared on the project, exposed under no condition, and
// the custom role names of its access levels.
type ProtectedBranchExtra struct {
	Inherited bool `json:"inherited"`
	ProtectedRefAccessExtras
}

// CapturedProtectedBranch reads it off the captured answer to a request for
// one protected branch.
func CapturedProtectedBranch(capture *gitlabclient.ResponseCapture) (ProtectedBranchExtra, error) {
	return capturedOne[ProtectedBranchExtra](capture)
}

// CapturedProtectedBranches reads the same off a list answer, one extra per
// branch in order, the count held to what the SDK decoded.
func CapturedProtectedBranches(capture *gitlabclient.ResponseCapture, decoded int) ([]ProtectedBranchExtra, error) {
	return capturedList[ProtectedBranchExtra](capture, decoded, "protected branches")
}

// GroupProtectedBranchExtra is what Entities::GroupProtectedBranch sends that
// client-go's GroupProtectedBranch does not carry: the custom role names of
// its access levels. The group entity has no inherited key.
type GroupProtectedBranchExtra struct {
	ProtectedRefAccessExtras
}

// CapturedGroupProtectedBranch reads it off the captured answer to a request
// for one group protected branch.
func CapturedGroupProtectedBranch(capture *gitlabclient.ResponseCapture) (GroupProtectedBranchExtra, error) {
	return capturedOne[GroupProtectedBranchExtra](capture)
}

// CapturedGroupProtectedBranches reads the same off a list answer, one extra
// per branch in order, the count held to what the SDK decoded.
func CapturedGroupProtectedBranches(capture *gitlabclient.ResponseCapture, decoded int) ([]GroupProtectedBranchExtra, error) {
	return capturedList[GroupProtectedBranchExtra](capture, decoded, "group protected branches")
}

// MergeRequestDiffExtra is the patch id of a merge request version, which
// identifies the change independently of the commits carrying it, and the
// flags of each file diff the version holds, which it presents with
// Entities::Diff while client-go decodes them into a Diff that models none of
// the three (see [DiffExtra]). The diff entity exposes both under no
// condition; the list of versions sends no diffs, so there Diffs is empty.
type MergeRequestDiffExtra struct {
	PatchIDSHA string      `json:"patch_id_sha"`
	Diffs      []DiffExtra `json:"diffs"`
}

// CapturedMergeRequestDiff reads it off the captured answer to a request for
// one version, the count of its diffs held to the decodedDiffs the SDK
// decoded, since the flags are paired with the diffs by position and an
// answer they cannot be paired with would put them on the wrong file.
func CapturedMergeRequestDiff(capture *gitlabclient.ResponseCapture, decodedDiffs int) (MergeRequestDiffExtra, error) {
	extra, err := capturedOne[MergeRequestDiffExtra](capture)
	if err != nil {
		return MergeRequestDiffExtra{}, err
	}
	if len(extra.Diffs) != decodedDiffs {
		return MergeRequestDiffExtra{}, fmt.Errorf("the captured answer holds %d diffs and the SDK decoded %d", len(extra.Diffs), decodedDiffs)
	}
	return extra, nil
}

// CapturedMergeRequestDiffs reads the same off a list answer, one extra per
// version in order, the count held to what the SDK decoded.
func CapturedMergeRequestDiffs(capture *gitlabclient.ResponseCapture, decoded int) ([]MergeRequestDiffExtra, error) {
	return capturedList[MergeRequestDiffExtra](capture, decoded, "merge request versions")
}

// RunnerManagerExtra is what the manager is doing now, exposed under no
// condition on the runner manager entity. It is the same key [RunnerExtra]
// carries on the runner itself and a different object: a runner's status is
// the aggregate of its managers'.
type RunnerManagerExtra struct {
	JobExecutionStatus string `json:"job_execution_status"`
}

// CapturedRunnerManagers reads it off the captured answer to a list of
// managers, one extra per manager in order, the count held to what the SDK
// decoded.
func CapturedRunnerManagers(capture *gitlabclient.ResponseCapture, decoded int) ([]RunnerManagerExtra, error) {
	return capturedList[RunnerManagerExtra](capture, decoded, "runner managers")
}

// FeatureDefinitionExtra is where a feature flag's definition points a reader:
// the issue that tracks it and the milestone it is meant to roll out by. The
// definition entity exposes both under no condition.
type FeatureDefinitionExtra struct {
	FeatureIssueURL     string `json:"feature_issue_url"`
	IntendedToRolloutBy string `json:"intended_to_rollout_by"`
}

// CapturedFeatureDefinitions reads them off the captured answer to a list of
// definitions, one extra per definition in order, the count held to what the
// SDK decoded.
func CapturedFeatureDefinitions(capture *gitlabclient.ResponseCapture, decoded int) ([]FeatureDefinitionExtra, error) {
	return capturedList[FeatureDefinitionExtra](capture, decoded, "feature definitions")
}

// FeatureExtra reaches the same two keys where a feature carries its
// definition under a key of its own, which is the shape the feature list
// answers with.
type FeatureExtra struct {
	Definition FeatureDefinitionExtra `json:"definition"`
}

// CapturedFeatures reads them off the captured answer to a list of features,
// one extra per feature in order, the count held to what the SDK decoded.
func CapturedFeatures(capture *gitlabclient.ResponseCapture, decoded int) ([]FeatureExtra, error) {
	return capturedList[FeatureExtra](capture, decoded, "features")
}

// CapturedFeature reads them off the captured answer to a request that set one
// feature flag.
func CapturedFeature(capture *gitlabclient.ResponseCapture) (FeatureExtra, error) {
	return capturedOne[FeatureExtra](capture)
}

// FeatureFlagUserListExtra is where a user list lives in GitLab's own web
// interface, both exposed under no condition.
type FeatureFlagUserListExtra struct {
	Path     string `json:"path"`
	EditPath string `json:"edit_path"`
}

// CapturedFeatureFlagUserList reads them off the captured answer to a request
// for one user list.
func CapturedFeatureFlagUserList(capture *gitlabclient.ResponseCapture) (FeatureFlagUserListExtra, error) {
	return capturedOne[FeatureFlagUserListExtra](capture)
}

// CapturedFeatureFlagUserLists reads the same off a list answer, one extra per
// user list in order, the count held to what the SDK decoded.
func CapturedFeatureFlagUserLists(capture *gitlabclient.ResponseCapture, decoded int) ([]FeatureFlagUserListExtra, error) {
	return capturedList[FeatureFlagUserListExtra](capture, decoded, "feature flag user lists")
}

// CommitCommentExtra is when a commit comment was written, which GitLab's
// commit note entity exposes under no condition.
type CommitCommentExtra struct {
	CreatedAt *time.Time `json:"created_at"`
}

// CapturedCommitComment reads it off the captured answer to a request that
// returned one comment.
func CapturedCommitComment(capture *gitlabclient.ResponseCapture) (CommitCommentExtra, error) {
	return capturedOne[CommitCommentExtra](capture)
}

// CapturedCommitComments reads the same off a list answer, one extra per
// comment in order, the count held to what the SDK decoded.
func CapturedCommitComments(capture *gitlabclient.ResponseCapture, decoded int) ([]CommitCommentExtra, error) {
	return capturedList[CommitCommentExtra](capture, decoded, "commit comments")
}

// DependencyExtra is whether a dependency is known malware, which GitLab
// exposes to a caller allowed to read the project's vulnerabilities and only
// while the instance has the feature enabled.
//
// The pointer carries the third state: true is a detection, false is a
// package the scan cleared, and absent is a scan that did not run. Read into
// a bool the last two would both arrive as false.
type DependencyExtra struct {
	Malware *bool `json:"malware"`
}

// CapturedDependencies reads it off the captured answer to a list of
// dependencies, one extra per dependency in order, the count held to what the
// SDK decoded.
func CapturedDependencies(capture *gitlabclient.ResponseCapture, decoded int) ([]DependencyExtra, error) {
	return capturedList[DependencyExtra](capture, decoded, "dependencies")
}

// DeploymentApprovalOutput is one approval or rejection recorded against a
// deployment, as lib/api/entities/deployments/approval.rb renders it.
type DeploymentApprovalOutput struct {
	User      *UserBasicOutput `json:"user,omitempty"`
	Status    string           `json:"status"`
	CreatedAt *time.Time       `json:"created_at"`
	Comment   string           `json:"comment,omitempty"`
}

// DeploymentApprovalRuleOutput is one rule of the approval summary: who may
// approve, how many approvals it needs, and what has been recorded against it.
type DeploymentApprovalRuleOutput struct {
	ID                     int64                      `json:"id"`
	UserID                 int64                      `json:"user_id,omitempty"`
	GroupID                int64                      `json:"group_id,omitempty"`
	AccessLevel            int64                      `json:"access_level,omitempty"`
	AccessLevelDescription string                     `json:"access_level_description,omitempty"`
	RequiredApprovals      int64                      `json:"required_approvals"`
	GroupInheritanceType   int64                      `json:"group_inheritance_type,omitempty"`
	DeploymentApprovals    []DeploymentApprovalOutput `json:"deployment_approvals,omitempty"`
}

// DeploymentApprovalSummaryOutput is the rules a deployment must satisfy
// before it may run.
type DeploymentApprovalSummaryOutput struct {
	Rules []DeploymentApprovalRuleOutput `json:"rules,omitempty"`
}

// DeploymentExtra is what GitLab's extended deployment entity sends that
// client-go's Deployment does not carry: the approvals recorded so far and the
// rules they are counted against. Both are exposed under no condition, so a
// deployment that needs no approval carries them empty rather than not at
// all. How many approvals are still outstanding is the third field of that
// entity, which Deployment models since client-go v3.46.1 and the handlers
// read from it.
type DeploymentExtra struct {
	Approvals       []DeploymentApprovalOutput       `json:"approvals"`
	ApprovalSummary *DeploymentApprovalSummaryOutput `json:"approval_summary"`
}

// CapturedDeployment reads them off the captured answer to a request for one
// deployment.
func CapturedDeployment(capture *gitlabclient.ResponseCapture) (DeploymentExtra, error) {
	return capturedOne[DeploymentExtra](capture)
}

// CapturedDeployments reads the same off a list answer, one extra per
// deployment in order, the count held to what the SDK decoded.
func CapturedDeployments(capture *gitlabclient.ResponseCapture, decoded int) ([]DeploymentExtra, error) {
	return capturedList[DeploymentExtra](capture, decoded, "deployments")
}

// PagesCertificateExpirationOutput is when a Pages domain's certificate stops
// being valid, and whether it already has.
type PagesCertificateExpirationOutput struct {
	Expired    bool       `json:"expired"`
	Expiration *time.Time `json:"expiration"`
}

// PagesDomainExtra is that object on the domain, which GitLab exposes only on
// a domain that has a certificate at all.
type PagesDomainExtra struct {
	CertificateExpiration *PagesCertificateExpirationOutput `json:"certificate_expiration"`
}

// CapturedPagesDomain reads it off the captured answer to a request for one
// domain.
func CapturedPagesDomain(capture *gitlabclient.ResponseCapture) (PagesDomainExtra, error) {
	return capturedOne[PagesDomainExtra](capture)
}

// CapturedPagesDomains reads the same off a list answer, one extra per domain
// in order, the count held to what the SDK decoded.
func CapturedPagesDomains(capture *gitlabclient.ResponseCapture, decoded int) ([]PagesDomainExtra, error) {
	return capturedList[PagesDomainExtra](capture, decoded, "pages domains")
}

// ResourceStateEventExtra is what GitLab's resource state event entity sends
// that client-go's StateEvent does not carry: the commit that closed the
// issue, and the merge request that did, each empty when something else did.
type ResourceStateEventExtra struct {
	SourceCommit         string `json:"source_commit"`
	SourceMergeRequestID int64  `json:"source_merge_request_id"`
}

// CapturedResourceStateEvent reads them off the captured answer to a request
// for one event.
func CapturedResourceStateEvent(capture *gitlabclient.ResponseCapture) (ResourceStateEventExtra, error) {
	return capturedOne[ResourceStateEventExtra](capture)
}

// CapturedResourceStateEvents reads the same off a list answer, one extra per
// event in order, the count held to what the SDK decoded.
func CapturedResourceStateEvents(capture *gitlabclient.ResponseCapture, decoded int) ([]ResourceStateEventExtra, error) {
	return capturedList[ResourceStateEventExtra](capture, decoded, "resource state events")
}

// ResourceMilestoneEventExtra is the issue or merge request's own state at the
// moment the milestone changed, which the milestone event entity exposes under
// no condition.
type ResourceMilestoneEventExtra struct {
	State string `json:"state"`
}

// CapturedResourceMilestoneEvent reads it off the captured answer to a request
// for one event.
func CapturedResourceMilestoneEvent(capture *gitlabclient.ResponseCapture) (ResourceMilestoneEventExtra, error) {
	return capturedOne[ResourceMilestoneEventExtra](capture)
}

// CapturedResourceMilestoneEvents reads the same off a list answer, one extra
// per event in order, the count held to what the SDK decoded.
func CapturedResourceMilestoneEvents(capture *gitlabclient.ResponseCapture, decoded int) ([]ResourceMilestoneEventExtra, error) {
	return capturedList[ResourceMilestoneEventExtra](capture, decoded, "resource milestone events")
}

// EventExtra is what lib/api/entities/event.rb sends on an event that
// client-go's ContributionEvent and ProjectEvent do not carry: the ref_count
// of a push's payload (lib/api/entities/push_event_payload.rb), and the keys
// of a note event's note (Entities::Note) client-go's Note does not model.
type EventExtra struct {
	PushData *EventPushDataExtra `json:"push_data"`
	Note     *EventNoteExtra     `json:"note"`
}

// EventNoteExtra is what a note event's note sends that client-go's Note does
// not model: the import origin, the quick action changes and the
// suggestions. It reads none of the keys client-go does model, so nothing is
// read twice.
type EventNoteExtra struct {
	Imported        bool               `json:"imported"`
	ImportedFrom    string             `json:"imported_from"`
	CommandsChanges map[string]any     `json:"commands_changes"`
	Suggestions     []SuggestionOutput `json:"suggestions"`
}

// EventPushDataExtra is the key of a push payload client-go's push data
// structs leave out. RefCount is the number of refs a push of several of them
// at once touched, and GitLab sends it null for a push of one ref, which the
// pointer keeps apart from a count.
type EventPushDataExtra struct {
	RefCount *int64 `json:"ref_count"`
}

// PushRefCount is the ref_count the event's push payload carried, nil when it
// carried none or sent it null.
func (e EventExtra) PushRefCount() *int64 {
	if e.PushData == nil {
		return nil
	}
	return e.PushData.RefCount
}

// CapturedEvents reads them off a list of events, one extra per event in
// order, the count held to what the SDK decoded.
func CapturedEvents(capture *gitlabclient.ResponseCapture, decoded int) ([]EventExtra, error) {
	return capturedList[EventExtra](capture, decoded, "events")
}

// NamespaceBasicOutput mirrors lib/api/entities/namespace_basic.rb, the group
// object GitLab renders on a todo raised in a group rather than a project,
// which client-go decodes into a ProjectNamespace.
type NamespaceBasicOutput struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	FullPath  string `json:"full_path"`
	ParentID  int64  `json:"parent_id,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
	WebURL    string `json:"web_url,omitempty"`
}

// NamespaceBasicFrom converts the group a to-do raised in a group carries,
// the NamespaceBasic entity client-go decodes into a [gl.ProjectNamespace],
// and returns nil for a to-do raised in a project, which carries none.
func NamespaceBasicFrom(g *gl.ProjectNamespace) *NamespaceBasicOutput {
	if g == nil {
		return nil
	}
	return &NamespaceBasicOutput{
		ID:        g.ID,
		Name:      g.Name,
		Path:      g.Path,
		Kind:      g.Kind,
		FullPath:  g.FullPath,
		ParentID:  g.ParentID,
		AvatarURL: g.AvatarURL,
		WebURL:    g.WebURL,
	}
}

// TodoExtra is what GitLab's todo entity sends that client-go's Todo does not
// carry: the two keys of its author's UserBasic that client-go's BasicUser
// leaves out, which [UserBasicFrom] completes the author with. client-go's
// Todo decodes the todo's own updated_at and group as of v3.20.0.
type TodoExtra struct {
	Author UserBasicExtra `json:"author"`
}

// CapturedTodo reads it off the captured answer to a request that returned
// one todo.
func CapturedTodo(capture *gitlabclient.ResponseCapture) (TodoExtra, error) {
	return capturedOne[TodoExtra](capture)
}

// BasicGroupDetailsOutput is the group reference GitLab renders on a board,
// which carries three keys and not a whole group.
type BasicGroupDetailsOutput struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	WebURL string `json:"web_url,omitempty"`
}

// BoardExtra is that reference on the board, which GitLab exposes under no
// condition and leaves null on a board that belongs to a project, and the
// weight the board is scoped to as GitLab sent it: null for a board with no
// weight scope, which client-go's IssueBoard decodes as int64 and so reads as a
// board scoped to weight 0.
type BoardExtra struct {
	Group  *BasicGroupDetailsOutput `json:"group"`
	Weight *int64                   `json:"weight"`
}

// CapturedBoard reads it off the captured answer to a request for one board.
func CapturedBoard(capture *gitlabclient.ResponseCapture) (BoardExtra, error) {
	return capturedOne[BoardExtra](capture)
}

// CapturedBoards reads the same off a list answer, one extra per board in
// order, the count held to what the SDK decoded.
func CapturedBoards(capture *gitlabclient.ResponseCapture, decoded int) ([]BoardExtra, error) {
	return capturedList[BoardExtra](capture, decoded, "boards")
}

// GroupBoardExtra is the weight a group's board is scoped to as GitLab sent it:
// null for a board with no weight scope, which client-go's GroupIssueBoard
// decodes as int64 and so reads as a board scoped to weight 0, a scope of its
// own.
//
// It is a shape of its own rather than [BoardExtra] because GroupIssueBoard
// models the board's group, which IssueBoard lacks.
type GroupBoardExtra struct {
	Weight *int64 `json:"weight"`
}

// CapturedGroupBoard reads it off the captured answer to a request for one
// group board.
func CapturedGroupBoard(capture *gitlabclient.ResponseCapture) (GroupBoardExtra, error) {
	return capturedOne[GroupBoardExtra](capture)
}

// CapturedGroupBoards reads the same off a list answer, one extra per board in
// order, the count held to what the SDK decoded.
func CapturedGroupBoards(capture *gitlabclient.ResponseCapture, decoded int) ([]GroupBoardExtra, error) {
	return capturedList[GroupBoardExtra](capture, decoded, "group boards")
}

// BridgeProjectOutput is the project object GitLab renders on a job, which
// carries one key: whether the job token can reach outside this project.
type BridgeProjectOutput struct {
	CIJobTokenScopeEnabled bool `json:"ci_job_token_scope_enabled"`
}

// BridgeExtra is that object on a bridge job, exposed under no condition, and
// the bridge's measures as GitLab sent them.
type BridgeExtra struct {
	JobMeasures
	Project *BridgeProjectOutput `json:"project"`
}

// CapturedBridges reads it off the captured answer to a list of bridges, one
// extra per bridge in order, the count held to what the SDK decoded.
func CapturedBridges(capture *gitlabclient.ResponseCapture, decoded int) ([]BridgeExtra, error) {
	return capturedList[BridgeExtra](capture, decoded, "bridges")
}

// CIVariableExtra is what GitLab's CI variable entity sends that the instance
// variable struct does not carry: the environments the value applies to, and
// whether the value is hidden from every reader once set. Both are exposed
// only where the variable's own model answers to them.
type CIVariableExtra struct {
	EnvironmentScope string `json:"environment_scope"`
	Hidden           bool   `json:"hidden"`
}

// CapturedCIVariable reads them off the captured answer to a request for one
// variable.
func CapturedCIVariable(capture *gitlabclient.ResponseCapture) (CIVariableExtra, error) {
	return capturedOne[CIVariableExtra](capture)
}

// CapturedCIVariables reads the same off a list answer, one extra per variable
// in order, the count held to what the SDK decoded.
func CapturedCIVariables(capture *gitlabclient.ResponseCapture, decoded int) ([]CIVariableExtra, error) {
	return capturedList[CIVariableExtra](capture, decoded, "CI variables")
}

// WikiExtra is what GitLab's wiki page entity sends beside the title and the
// content: the identifier of the page's metadata record, and the YAML front
// matter parsed out of the page, which is a map of whatever keys the author
// wrote. Both are exposed under no condition, and the front matter is empty on
// a page that has none.
type WikiExtra struct {
	WikiPageMetaID int64          `json:"wiki_page_meta_id"`
	FrontMatter    map[string]any `json:"front_matter"`
}

// CapturedWiki reads them off the captured answer to a request for one page.
func CapturedWiki(capture *gitlabclient.ResponseCapture) (WikiExtra, error) {
	return capturedOne[WikiExtra](capture)
}

// CapturedWikis reads the same off a list answer, one extra per page in order,
// the count held to what the SDK decoded.
func CapturedWikis(capture *gitlabclient.ResponseCapture, decoded int) ([]WikiExtra, error) {
	return capturedList[WikiExtra](capture, decoded, "wiki pages")
}

// ServiceAccountExtra is what GitLab's service account entity sends beside the
// name and username that client-go's account structs do not all model: the
// public email always, the unconfirmed one while a change of address is
// waiting to be confirmed, and from 19.5 whether the account is external.
//
// The public email is read here only for the project endpoint: client-go's
// ProjectServiceAccount models the unconfirmed address and not the public
// one, while GroupServiceAccount gained both in v3.12.0 and the group package
// reads them from the SDK. The same GitLab entity, modeled twice upstream and
// unevenly. Neither struct models external, so both packages read it here.
type ServiceAccountExtra struct {
	PublicEmail string `json:"public_email"`
	// External is a pointer so an older instance's answer, which carries no
	// such key, reads as absent rather than as an internal account.
	External *bool `json:"external"`
}

// CapturedServiceAccount reads them off the captured answer to a request for
// one service account.
func CapturedServiceAccount(capture *gitlabclient.ResponseCapture) (ServiceAccountExtra, error) {
	return capturedOne[ServiceAccountExtra](capture)
}

// CapturedServiceAccounts reads the same off a list answer, one extra per
// account in order, the count held to what the SDK decoded.
func CapturedServiceAccounts(capture *gitlabclient.ResponseCapture, decoded int) ([]ServiceAccountExtra, error) {
	return capturedList[ServiceAccountExtra](capture, decoded, "service accounts")
}

// SSHCertificateExtra is what lib/api/entities/ssh_certificate.rb sends on a
// group SSH certificate that client-go's GroupSSHCertificate does not carry:
// from GitLab 19.5, the SHA256 fingerprint of the certificate authority's
// public key, written with its SHA256: prefix, on every certificate.
type SSHCertificateExtra struct {
	Fingerprint string `json:"fingerprint"`
}

// CapturedSSHCertificate reads it off the captured answer to a request for
// one certificate.
func CapturedSSHCertificate(capture *gitlabclient.ResponseCapture) (SSHCertificateExtra, error) {
	return capturedOne[SSHCertificateExtra](capture)
}

// CapturedSSHCertificates reads the same off a list answer, one extra per
// certificate in order, the count held to what the SDK decoded.
func CapturedSSHCertificates(capture *gitlabclient.ResponseCapture, decoded int) ([]SSHCertificateExtra, error) {
	return capturedList[SSHCertificateExtra](capture, decoded, "SSH certificates")
}

// DeployKeyProjectOutput is one project a deploy key reaches, rendered as the
// project identity entity: the naming and the creation date, without the
// settings a full project carries.
type DeployKeyProjectOutput struct {
	ID                int64      `json:"id"`
	Description       string     `json:"description"`
	Name              string     `json:"name"`
	NameWithNamespace string     `json:"name_with_namespace"`
	Path              string     `json:"path"`
	PathWithNamespace string     `json:"path_with_namespace"`
	CreatedAt         *time.Time `json:"created_at"`
}

// DeployKeyExtra is the projects a deploy key can write to or only read from,
// which GitLab sends when the request asks for them. client-go models the pair
// on InstanceDeployKey and not on ProjectDeployKey, so this is read only for
// the project-scoped handlers; the last use and the usage type this shape also
// carried retired with client-go v3.12.0, which added both to both structs.
type DeployKeyExtra struct {
	ProjectsWithWriteAccess    []DeployKeyProjectOutput `json:"projects_with_write_access"`
	ProjectsWithReadonlyAccess []DeployKeyProjectOutput `json:"projects_with_readonly_access"`
}

// CapturedDeployKey reads them off the captured answer to a request for one
// deploy key.
func CapturedDeployKey(capture *gitlabclient.ResponseCapture) (DeployKeyExtra, error) {
	return capturedOne[DeployKeyExtra](capture)
}

// CapturedDeployKeys reads the same off a list answer, one extra per key in
// order, the count held to what the SDK decoded.
func CapturedDeployKeys(capture *gitlabclient.ResponseCapture, decoded int) ([]DeployKeyExtra, error) {
	return capturedList[DeployKeyExtra](capture, decoded, "deploy keys")
}

// NamespaceExtra is the three limits GitLab's namespace entity sends to a
// caller who may change them, and the compute-minute usage it sends to one who
// may read it. client-go v3.12.0 carries the three limits, and it carries them
// as plain int64, where a null and a limit of zero are the same value: a null
// shared_runners_minutes_limit is how GitLab says there is no limit at all, so
// reading these from the SDK would publish "no limit" as "limited to zero
// minutes". The other five fields this shape used to read retired with that
// release, their SDK types carrying what GitLab sends. client-go models no
// usage at all.
type NamespaceExtra struct {
	SharedRunnersMinutesLimit      *int64                `json:"shared_runners_minutes_limit"`
	ExtraSharedRunnersMinutesLimit *int64                `json:"extra_shared_runners_minutes_limit"`
	AdditionalPurchasedStorageSize *int64                `json:"additional_purchased_storage_size"`
	CIMinutesUsage                 *CIMinutesUsageOutput `json:"ci_minutes_usage"`
}

// CIMinutesUsageOutput is the compute-minute usage
// ee/lib/api/entities/ci/minutes/usage.rb renders for a namespace in the
// current billing period: the total, and the part of it drawn from the monthly
// quota and from purchased minutes. ee/lib/ee/api/entities/namespace.rb sends
// it only for a top-level namespace whose caller holds admin_ci_minutes, which
// is its owner or an administrator, and GitLab sends it from 19.4
// (namespaces.md). All three are whole minutes, as Ci::Minutes::Usage computes
// them.
type CIMinutesUsageOutput struct {
	TotalMinutesUsed     int64 `json:"total_minutes_used"`
	MonthlyMinutesUsed   int64 `json:"monthly_minutes_used"`
	PurchasedMinutesUsed int64 `json:"purchased_minutes_used"`
}

// CapturedNamespace reads them off the captured answer to a request for one
// namespace.
func CapturedNamespace(capture *gitlabclient.ResponseCapture) (NamespaceExtra, error) {
	return capturedOne[NamespaceExtra](capture)
}

// CapturedNamespaces reads the same off a list answer, one extra per namespace
// in order, the count held to what the SDK decoded.
func CapturedNamespaces(capture *gitlabclient.ResponseCapture, decoded int) ([]NamespaceExtra, error) {
	return capturedList[NamespaceExtra](capture, decoded, "namespaces")
}

// PackageTagOutput is one tag pointing at a package, every key of it read from
// client-go's PackageTag: the one shape a tag is published in, on a package a
// listing or a request for one package returns and on each of its other
// versions alike. The timestamps are RFC 3339 to the second, as every
// timestamp this server publishes as a string is.
type PackageTagOutput struct {
	ID        int64  `json:"id"`
	PackageID int64  `json:"package_id"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// PackagePipelineOutput is a pipeline lib/api/entities/package/pipeline.rb
// renders on a package, sent to a caller allowed to read it: the one that last
// built the package, or the one that built one of its other versions.
// client-go's PackagePipeline carries eight of its keys; iid, project_id and
// source, and the user's locked and public_email, come from
// [PackagePipelineExtra]. The timestamps are RFC 3339 to the second, like the
// package's own.
type PackagePipelineOutput struct {
	ID        int64            `json:"id"`
	IID       int64            `json:"iid"`
	ProjectID int64            `json:"project_id"`
	SHA       string           `json:"sha"`
	Ref       string           `json:"ref"`
	Status    string           `json:"status"`
	Source    string           `json:"source"`
	CreatedAt string           `json:"created_at,omitempty"`
	UpdatedAt string           `json:"updated_at,omitempty"`
	WebURL    string           `json:"web_url"`
	User      *UserBasicOutput `json:"user"`
}

// PackageVersionOutput is one other version of the same package, with the tags
// pointing at it and the pipeline that built it, which GitLab sends only when
// one package is asked for and never on a page of them. It is published in
// this shape rather than decoded into it: client-go's PackageVersion carries
// the version, when it was published, its tags and eight keys of the pipeline
// that built it, and [PackageExtra] supplies the other five. Its tags and its
// timestamp are published as the package's own are.
type PackageVersionOutput struct {
	ID        int64                  `json:"id"`
	Version   string                 `json:"version"`
	CreatedAt string                 `json:"created_at,omitempty"`
	Tags      []PackageTagOutput     `json:"tags,omitempty"`
	Pipeline  *PackagePipelineOutput `json:"pipeline"`
}

// PackageExtra is what GitLab's package entity sends on a package that
// client-go's Package does not carry, on every route that renders one.
// Since v3.14.0 client-go models the package's creator, its Conan recipe name
// and its other versions with their tags; what it leaves out is on the
// pipelines: the one that last built the package, and the one that built each
// of its other versions, which only a request for one package is sent. Each of
// them is short the keys [PackagePipelineExtra] names.
//
// The entity's pipelines key is not read. lib/api/entities/package.rb renders
// it as the constant EMPTY_PIPELINES whatever the package, which is how GitLab
// deprecated it in 16.1, so there is nothing on it to complete and no count to
// hold a capture to.
type PackageExtra struct {
	Pipeline *PackagePipelineExtra `json:"pipeline"`
	Versions []PackageVersionExtra `json:"versions"`
}

// PackageVersionExtra is the part of one other version of a package that
// client-go's PackageVersion does not carry, all of it on its pipeline.
type PackageVersionExtra struct {
	Pipeline *PackagePipelineExtra `json:"pipeline"`
}

// PackagePipelineExtra is what lib/api/entities/package/pipeline.rb sends on a
// package's pipeline that client-go's PackagePipeline does not carry: the
// pipeline's iid, its project and its source, three of the eleven keys the
// entity exposes, and the two keys of the UserBasic who ran it that client-go's
// BasicUser leaves out, the zero value for a pipeline no user ran.
type PackagePipelineExtra struct {
	IID       int64          `json:"iid"`
	ProjectID int64          `json:"project_id"`
	Source    string         `json:"source"`
	User      UserBasicExtra `json:"user"`
}

// CapturedPackage reads them off the captured answer to a request for one
// package, one extra per other version in order, the count held to the number
// of other versions the SDK decoded: the extras are paired with what client-go
// decoded by position, and a count that differed would put one version's
// pipeline keys on its neighbor.
func CapturedPackage(capture *gitlabclient.ResponseCapture, decodedVersions int) (PackageExtra, error) {
	extra, err := capturedOne[PackageExtra](capture)
	if err != nil {
		return PackageExtra{}, err
	}
	if len(extra.Versions) != decodedVersions {
		return PackageExtra{}, fmt.Errorf("the captured answer holds %d package versions and the SDK decoded %d",
			len(extra.Versions), decodedVersions)
	}
	return extra, nil
}

// CapturedPackages reads the same off a page of packages, one extra per
// package in order, the count held to what the SDK decoded. A page carries no
// other versions, so the package's own pipeline is all an extra completes and
// the package's position is all it is paired by.
func CapturedPackages(capture *gitlabclient.ResponseCapture, decoded int) ([]PackageExtra, error) {
	return capturedList[PackageExtra](capture, decoded, "packages")
}

// AccessRequesterExtra is what lib/api/entities/access_requester.rb sends on a
// pending access request that client-go's AccessRequest does not carry.
//
// It is deliberately not [MemberExtra], and this is the whole point of the
// shape. The entity does not inherit Member: it exposes `user` merged from
// UserBasic and `requested_at`, and nothing else, which the live record in
// docs/development/gitlab-api-live.json states as those two fields. A pending
// request is not a membership, so it carries no access level, no expiry, no
// role, no membership state and no SAML or SCIM identity, and the four keys
// here are the UserBasic ones client-go leaves out. This shape used to embed
// MemberExtra on the strength of a comment saying the entity inherits Member,
// which it does not, and ten membership keys were published on a response
// that has never carried one of them.
//
// The same UserBasic exposes avatar_path and custom_attributes, and neither
// is read: both wait on a presenter option, and no access-request route
// declares only_path or with_custom_attributes, so GitLab has never sent
// either here.
type AccessRequesterExtra struct {
	Locked      bool   `json:"locked"`
	PublicEmail string `json:"public_email"`
	AvatarURL   string `json:"avatar_url"`
	WebURL      string `json:"web_url"`
}

// CapturedAccessRequester reads them off the captured answer to a request that
// returned one pending access request.
func CapturedAccessRequester(capture *gitlabclient.ResponseCapture) (AccessRequesterExtra, error) {
	return capturedOne[AccessRequesterExtra](capture)
}

// CapturedAccessRequesters reads the same off a list answer, one extra per
// request in order, the count held to what the SDK decoded.
func CapturedAccessRequesters(capture *gitlabclient.ResponseCapture, decoded int) ([]AccessRequesterExtra, error) {
	return capturedList[AccessRequesterExtra](capture, decoded, "access requests")
}

// ApprovedMemberExtra is what lib/api/entities/member.rb sends on the member an
// approved access request became, beyond what client-go's AccessRequest
// carries. Approving is the one route of that family GitLab answers with
// Member rather than AccessRequester, so it is the one that has a membership
// to describe: everything [MemberExtra] reads arrives here, and these are the
// keys beside them. The two URLs are unconditional; the address, the creator
// and the custom role each wait on their own condition, and the expiry is sent
// on every member.
//
// Three keys the entity can send are deliberately not read: is_using_seat,
// avatar_path and custom_attributes wait on presenter options the caller has
// to ask for, and no access-request route declares show_seat_info, only_path
// or with_custom_attributes, so GitLab never sends them here. The first is
// absent from this shape and the other two arrive through the embed unread.
//
// The custom role is read whole here, since AccessRequest models no part of
// it: MemberRole is the role with every permission GitLab sends, and it
// shadows the embed's member_role, which holds only the permissions a
// member's SDK half lacks.
type ApprovedMemberExtra struct {
	MemberExtra
	AvatarURL string            `json:"avatar_url"`
	WebURL    string            `json:"web_url"`
	CreatedBy *MemberUserOutput `json:"created_by"`
	// ExpiresAt is a date and not a timestamp, which is how GitLab spells a
	// membership expiry, so it is read as the string it arrives as.
	ExpiresAt  string            `json:"expires_at"`
	Email      string            `json:"email"`
	MemberRole *MemberRoleOutput `json:"member_role"`
}

// CapturedApprovedMember reads them off the captured answer to approving one
// access request.
func CapturedApprovedMember(capture *gitlabclient.ResponseCapture) (ApprovedMemberExtra, error) {
	return capturedOne[ApprovedMemberExtra](capture)
}

// BillableMemberExtra is what ee/lib/api/entities/billable_member.rb sends on a
// billable member that client-go's BillableGroupMember does not carry: whether
// the account is locked and the address the user publishes, both of them from
// the UserBasic the entity inherits and both on every member.
//
// The same UserBasic exposes avatar_path and custom_attributes, and neither is
// read: both wait on a presenter option, and the billable members route
// declares neither only_path nor with_custom_attributes, so GitLab has never
// sent either on this response.
//
// It is deliberately not [MemberExtra]. A billable member is a user who counts
// against the seat total and not a membership record, so it carries no access
// level, no expiry and no role. The endpoint's own desc annotates
// Entities::Member while its handler presents this entity, which is why the
// audit reads nine membership keys against a response that has never carried
// one of them.
type BillableMemberExtra struct {
	Locked      bool   `json:"locked"`
	PublicEmail string `json:"public_email"`
}

// CapturedBillableMembers reads them off the captured answer to a list of
// billable members, one extra per member in order, the count held to what the
// SDK decoded.
func CapturedBillableMembers(capture *gitlabclient.ResponseCapture, decoded int) ([]BillableMemberExtra, error) {
	return capturedList[BillableMemberExtra](capture, decoded, "billable members")
}

// MergeRequestExtra is what lib/api/entities/merge_request_basic.rb sends that
// client-go's BasicMergeRequest does not carry.
//
// Four of the six are the older spelling of something the entity also sends
// under a newer name, and GitLab still sends both: merge_status beside
// detailed_merge_status, reference beside references, work_in_progress beside
// draft, and approvals_before_merge beside the approval rules API. Deprecated
// is not absent, and a caller reading a merge request through this server
// should see what GitLab put on the wire.
//
// title_html and description_html are the exception: the entity exposes them
// under the render_html presenter option, and of every route GitLab mounts
// only GET /projects/:id/merge_requests/:merge_request_iid declares
// render_html as a request parameter. They arrive on that one response, when
// the caller asked for them, and on no other, which is why the output shape
// publishes them omitempty and why a type serving only the other routes leaves
// them out altogether.
//
// approvals_before_merge is a pointer because GitLab sends null where no
// approval count applies, which a bare int64 would flatten into zero, a number
// that means something else.
//
// head_pipeline is read for its durations alone, which client-go decodes as
// int64 and so reads null as 0 ([PipelineMeasures]); it is nil when GitLab
// sent no head pipeline.
type MergeRequestExtra struct {
	ApprovalsBeforeMerge *int64            `json:"approvals_before_merge"`
	MergeStatus          string            `json:"merge_status"`
	Reference            string            `json:"reference"`
	WorkInProgress       bool              `json:"work_in_progress"`
	TitleHTML            string            `json:"title_html"`
	DescriptionHTML      string            `json:"description_html"`
	HeadPipeline         *PipelineMeasures `json:"head_pipeline"`
}

// CapturedMergeRequest reads them off the captured answer to a request that
// returned one merge request.
func CapturedMergeRequest(capture *gitlabclient.ResponseCapture) (MergeRequestExtra, error) {
	return capturedOne[MergeRequestExtra](capture)
}

// CapturedMergeRequests reads the same off a list answer, one extra per merge
// request in order, the count held to what the SDK decoded.
func CapturedMergeRequests(capture *gitlabclient.ResponseCapture, decoded int) ([]MergeRequestExtra, error) {
	return capturedList[MergeRequestExtra](capture, decoded, "merge requests")
}

// UserExtra is what lib/api/entities/user_public.rb, and the User it inherits,
// send on a user that client-go's User does not carry. It is the set every
// route presenting UserPublic answers with, which is what the group-scoped
// user lists (enterprise users, provisioned users, SAML users) and the
// instance-wide ones alike present, so the four packages publishing a user
// share it.
//
// The three counts are gated on Ability.allowed?(current_user,
// :read_user_profile, user) together with following_users_allowed, so the
// same endpoint sends them to a caller who may read the profile and to nobody
// else. Each is a pointer because zero followers and a profile this caller may
// not read are different answers, and a bare number would tell them apart from
// nothing. The seven profile keys that entity exposes under no condition
// (commit_email, discord, github, local_time, preferred_language, pronouns and
// work_information) are fields of User since client-go v3.47.0, and the
// handlers read them from it. UserPublic also sends the user's identities,
// each with the SAML provider client-go's UserIdentity does not model.
type UserExtra struct {
	UserCounts
	Identities []IdentityExtra `json:"identities"`
}

// UserCounts is the part of [UserExtra] that lib/api/entities/user.rb itself
// sends: the three counts, gated as described there. It is all a user embedded
// with API::Entities::User carries beyond client-go's User, which is how a job
// or a bridge renders its user, since that entity sends no identities.
type UserCounts struct {
	Followers  *int64 `json:"followers"`
	Following  *int64 `json:"following"`
	IsFollowed *bool  `json:"is_followed"`
}

// IdentityExtra is the key of one of a user's identities that client-go's
// UserIdentity does not model: the SAML provider ee/lib/ee/api/entities/identity.rb
// adds on an EE instance, which a group_saml identity names and any other
// sends null.
type IdentityExtra struct {
	SAMLProviderID *int64 `json:"saml_provider_id"`
}

// IdentitySAMLProviderID is the SAML provider of the user's identity at index
// i of the identities GitLab sent, nil when there is no such identity or it
// names none. The index is the one of the decoded slice, before a converter
// skips an element client-go decoded as nil.
func (e UserExtra) IdentitySAMLProviderID(i int) *int64 {
	if i < 0 || i >= len(e.Identities) {
		return nil
	}
	return e.Identities[i].SAMLProviderID
}

// CapturedUser reads, off the captured answer to a request for one user, the
// fields client-go's User does not model.
func CapturedUser(capture *gitlabclient.ResponseCapture) (UserExtra, error) {
	return capturedOne[UserExtra](capture)
}

// CapturedUsers reads the same off a list answer, one extra per user in order,
// the count held to what the SDK decoded.
func CapturedUsers(capture *gitlabclient.ResponseCapture, decoded int) ([]UserExtra, error) {
	return capturedList[UserExtra](capture, decoded, "users")
}

// InstanceUserExtra is [UserExtra] plus the twelve keys only the instance-wide
// user routes ever send, which is what separates internal/tools/users from the
// three group-scoped packages sharing the smaller shape: those serve
// GET /groups/:id/{enterprise_users,provisioned_users,saml_users}, and GitLab
// presents every one of them with UserPublic.
//
// bio_html comes from lib/api/entities/users/bio_html.rb, which only
// UserProfile includes, so of the routes here it is on GET /users/:id alone.
// The five keys of the license and its seats come from
// ee/lib/ee/api/entities/user_with_admin.rb. provisioned_by_project_id
// comes from lib/api/entities/user_with_admin.rb itself, with no license, and
// so reaches an administrator on every route presenting that entity or one
// inheriting it; users.md dates it to GitLab 19.3. highest_role and
// sign_in_count come from lib/api/entities/user_details_with_admin.rb, and plan
// and trial from its Enterprise Edition half, with no license: GET /users/:id
// alone presents that entity, and only to an administrator, an auditor or a
// holder of a custom admin role that reads users (can_read_admin_user_data? in
// lib/api/users.rb), while the route is annotated with the UserProfile
// everybody else is sent.
// unconfirmed_email is not a user key at all: lib/api/entities/service_account.rb
// sends it, on the six-key object POST /service_accounts answers with, when the
// account has an address change waiting to be confirmed.
//
// The three identifiers are pointers for the reason the counts are: a license
// that does not carry the feature, or a release that predates the key, sends
// no key, and group 0 is not that. provisioned_by_project_id is also sent as
// null for a user no project provisioned, which reads the same way.
// highest_role, sign_in_count and trial are pointers too, since a role of 0 is
// a user with no access anywhere and not one whose role was withheld.
//
// IsAuditor and UsingLicenseSeat are keys User models, as plain booleans where
// a key nobody sent reads as false. ee/lib/ee/api/entities/user_with_admin.rb
// adds both to what an administrator is answered, the first only under a
// license that carries auditor users, so an instance without it says nothing
// about whether a user is an auditor.
type InstanceUserExtra struct {
	UserExtra
	IsAuditor                   *bool      `json:"is_auditor"`
	UsingLicenseSeat            *bool      `json:"using_license_seat"`
	BioHTML                     string     `json:"bio_html"`
	EnterpriseGroupID           *int64     `json:"enterprise_group_id"`
	EnterpriseGroupAssociatedAt *time.Time `json:"enterprise_group_associated_at"`
	ProvisionedByGroupID        *int64     `json:"provisioned_by_group_id"`
	ProvisionedByProjectID      *int64     `json:"provisioned_by_project_id"`
	HighestRole                 *int64     `json:"highest_role"`
	SignInCount                 *int64     `json:"sign_in_count"`
	Plan                        string     `json:"plan"`
	Trial                       *bool      `json:"trial"`
	UnconfirmedEmail            string     `json:"unconfirmed_email"`
}

// CapturedInstanceUser reads, off the captured answer to a request for one
// user on an instance-wide route, everything [CapturedUser] reads and the
// twelve keys beside it.
func CapturedInstanceUser(capture *gitlabclient.ResponseCapture) (InstanceUserExtra, error) {
	return capturedOne[InstanceUserExtra](capture)
}

// CapturedInstanceUsers reads the same off a list answer, one extra per user in
// order, the count held to what the SDK decoded.
func CapturedInstanceUsers(capture *gitlabclient.ResponseCapture, decoded int) ([]InstanceUserExtra, error) {
	return capturedList[InstanceUserExtra](capture, decoded, "users")
}

// AISettingsOutput is the ai_settings object ee/lib/api/entities/ai_settings.rb
// renders. It lives here rather than in a domain package because two entities
// expose it: GroupDetail, and the application setting.
//
// The four minimum-access-level keys are gated on the
// dap_group_customizable_permissions feature flag, so each is omitted rather
// than sent empty when the flag is off. The four pointers are keys an answer
// can lack: GitLab sends the file attachments setting on a top-level group of
// GitLab.com alone and the external agent one, from 19.7, on a top-level group
// alone, and an older instance sends neither web_search_enabled nor
// require_sandbox.
type AISettingsOutput struct {
	WebSearchEnabled                    *bool  `json:"web_search_enabled,omitempty"`
	DuoWorkflowFileAttachmentsEnabled   *bool  `json:"duo_workflow_file_attachments_enabled,omitempty"`
	ExternalAgentAuditContentEnabled    *bool  `json:"external_agent_audit_event_content_enabled,omitempty"`
	RequireSandbox                      *bool  `json:"require_sandbox,omitempty"`
	DuoAgentPlatformEnabled             bool   `json:"duo_agent_platform_enabled"`
	DuoWorkflowMCPEnabled               bool   `json:"duo_workflow_mcp_enabled"`
	FoundationalAgentsDefaultEnabled    bool   `json:"foundational_agents_default_enabled"`
	AICatalogRestrictedToGroupHierarchy bool   `json:"ai_catalog_restricted_to_group_hierarchy"`
	AIUsageDataCollectionEnabled        bool   `json:"ai_usage_data_collection_enabled"`
	IncludeRecommendedAllowed           bool   `json:"include_recommended_allowed"`
	AllowAllUnixSockets                 bool   `json:"allow_all_unix_sockets"`
	AllowProjectExtension               bool   `json:"allow_project_extension"`
	PromptInjectionProtectionLevel      string `json:"prompt_injection_protection_level,omitempty"`
	MinimumAccessLevelExecute           string `json:"minimum_access_level_execute,omitempty"`
	MinimumAccessLevelExecuteAsync      string `json:"minimum_access_level_execute_async,omitempty"`
	MinimumAccessLevelManage            string `json:"minimum_access_level_manage,omitempty"`
	MinimumAccessLevelEnableOnProjects  string `json:"minimum_access_level_enable_on_projects,omitempty"`
}

// DuoAccessRuleNamespaceOutput is the namespace a Duo access rule is inherited
// from, absent on a rule the namespace set itself.
type DuoAccessRuleNamespaceOutput struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	FullPath string `json:"full_path"`
}

// DuoNamespaceAccessRuleOutput is one entry of the duo_namespace_access_rules
// array ee/lib/ai/feature_access_rule_transformer.rb builds. Like
// [AISettingsOutput] it is shared: the application-setting entity exposes the
// same array.
type DuoNamespaceAccessRuleOutput struct {
	ThroughNamespace *DuoAccessRuleNamespaceOutput `json:"through_namespace"`
	Features         []string                      `json:"features"`
}

// GroupExtra is what lib/api/entities/group.rb and its EE prepend send on a
// group that client-go's Group does not carry, read from the captured response
// (ADR-0021). Every route that renders a group renders this entity, so these
// are the fields a list row carries too.
//
// The pointers are GitLab's own conditions rather than this server's caution:
// each is exposed behind a licensed feature, a permission or a feature flag,
// so an absent key and a false one are different answers. The three plain
// values are exposed unconditionally on the CE entity.
type GroupExtra struct {
	ShowDiffPreviewInEmail                 bool                           `json:"show_diff_preview_in_email"`
	ResourceAccessTokenNotifyInherited     *bool                          `json:"resource_access_token_notify_inherited"`
	LockResourceAccessTokenNotifyInherited bool                           `json:"lock_resource_access_token_notify_inherited"`
	DuoCoreFeaturesEnabled                 *bool                          `json:"duo_core_features_enabled"`
	AutoDuoCodeReviewEnabled               *bool                          `json:"auto_duo_code_review_enabled"`
	DuoCodeReviewDecisionsEnabled          *bool                          `json:"duo_code_review_decisions_enabled"`
	WebBasedCommitSigningEnabled           *bool                          `json:"web_based_commit_signing_enabled"`
	AllowPersonalSnippets                  *bool                          `json:"allow_personal_snippets"`
	BuiltInProjectTemplatesEnabled         *bool                          `json:"built_in_project_templates_enabled"`
	LockBuiltInProjectTemplatesEnabled     *bool                          `json:"lock_built_in_project_templates_enabled"`
	DuoNamespaceAccessRules                []DuoNamespaceAccessRuleOutput `json:"duo_namespace_access_rules"`
	// DuoCodeReviewLevelAllowed and DuoCodeReviewDefaultLevel are the Code
	// Review Flow level settings ee/lib/ee/api/entities/group.rb sends from
	// 19.7 to a caller who may administer the group. 19.6 sent them as
	// duo_code_review_depth_allowed and duo_code_review_default_depth behind
	// a flag, with standard for what 19.7 names lite, so its spelling is not
	// read: its value would be published as the other level.
	DuoCodeReviewLevelAllowed *bool   `json:"duo_code_review_level_allowed"`
	DuoCodeReviewDefaultLevel *string `json:"duo_code_review_default_level"`
	// DuoCodeSuggestionsEnabled and its lock are sent from 19.7 to a caller
	// who may administer a group with licensed AI features.
	DuoCodeSuggestionsEnabled     *bool `json:"duo_code_suggestions_enabled"`
	LockDuoCodeSuggestionsEnabled *bool `json:"lock_duo_code_suggestions_enabled"`
	// DuoFeaturesEnabled and its lock are sent to that caller too. Group
	// models them as plain booleans, where a key nobody sent reads as false.
	DuoFeaturesEnabled     *bool `json:"duo_features_enabled"`
	LockDuoFeaturesEnabled *bool `json:"lock_duo_features_enabled"`
}

// GroupDetailExtra is [GroupExtra] plus what only lib/api/entities/group_detail.rb
// adds, which is what a request for one group renders. A list row never
// carries these, which is why they are a type of their own rather than more
// fields on the one above.
//
// The two SHA settings are exposed unconditionally from GitLab 19.5: whether
// the group's merge requests need a valid commit SHA on the merge route, and
// whether that setting is enforced on every descendant group (groups.md).
// They are pointers so an older instance's answer, which carries neither,
// reads as absent rather than off.
type GroupDetailExtra struct {
	GroupExtra
	RequireSHAForMerge                     *bool             `json:"require_sha_for_merge"`
	LockRequireSHAForMerge                 *bool             `json:"lock_require_sha_for_merge"`
	StepUpAuthRequiredOAuthProvider        string            `json:"step_up_auth_required_oauth_provider"`
	ServiceAccessTokensExpirationEnforced  *bool             `json:"service_access_tokens_expiration_enforced"`
	AISettings                             *AISettingsOutput `json:"ai_settings"`
	UniqueProjectDownloadLimit             *int64            `json:"unique_project_download_limit"`
	UniqueProjectDownloadLimitIntervalSecs *int64            `json:"unique_project_download_limit_interval_in_seconds"`
	UniqueProjectDownloadLimitAllowlist    []string          `json:"unique_project_download_limit_allowlist"`
	UniqueProjectDownloadLimitAlertlist    []int64           `json:"unique_project_download_limit_alertlist"`
	AutoBanUserOnExcessiveProjectsDownload *bool             `json:"auto_ban_user_on_excessive_projects_download"`
	// RequireTwoFactorAuthenticationFromAncestor is sent on every group from
	// 19.6, and DuoRemoteFlowsEnabled with its lock from 19.6 to a caller who
	// may administer a group licensed for ai_workflows (groups.md); an older
	// answer carries none, which reads as absent rather than off.
	RequireTwoFactorAuthenticationFromAncestor *bool `json:"require_two_factor_authentication_from_ancestor"`
	DuoRemoteFlowsEnabled                      *bool `json:"duo_remote_flows_enabled"`
	LockDuoRemoteFlowsEnabled                  *bool `json:"lock_duo_remote_flows_enabled"`
	// ExperimentFeaturesEnabled is sent on a group with licensed AI features,
	// and the three merge checks on one licensed for group merge checks. Group
	// models the four as plain booleans, where a key nobody sent reads as
	// false.
	ExperimentFeaturesEnabled                 *bool `json:"experiment_features_enabled"`
	OnlyAllowMergeIfPipelineSucceeds          *bool `json:"only_allow_merge_if_pipeline_succeeds"`
	AllowMergeOnSkippedPipeline               *bool `json:"allow_merge_on_skipped_pipeline"`
	OnlyAllowMergeIfAllDiscussionsAreResolved *bool `json:"only_allow_merge_if_all_discussions_are_resolved"`
}

// CapturedGroup reads, off the captured answer to a request for one group,
// everything only that shape carries.
func CapturedGroup(capture *gitlabclient.ResponseCapture) (GroupDetailExtra, error) {
	return capturedOne[GroupDetailExtra](capture)
}

// CapturedGroups reads the list-shaped fields off a list answer, one extra per
// group in order, the count held to what the SDK decoded.
func CapturedGroups(capture *gitlabclient.ResponseCapture, decoded int) ([]GroupExtra, error) {
	return capturedList[GroupExtra](capture, decoded, "groups")
}

// IssueBasicExtra is what lib/api/entities/issue_basic.rb sends on an issue
// that client-go's Issue does not carry, read from the captured response
// (ADR-0021). Every route that renders an issue renders this entity, so these
// three are on a search hit and on a merge request's closing issue too.
//
// The count is a pointer because ee/lib/ee/api/entities/issue_basic.rb gates
// it on the blocked-issues licensed feature, and zero blockers is not the same
// answer as an instance that does not count them.
//
// The weight is one client-go models, as an int64, and is read here as a
// pointer because a measure GitLab sends as null decodes as 0: GitLab sends null for an issue without a weight, which
// client-go decodes as the weight 0, and 0 is a weight of its own (issue
// 1390).
type IssueBasicExtra struct {
	BlockingIssuesCount *int64 `json:"blocking_issues_count"`
	Weight              *int64 `json:"weight"`
	StartDate           string `json:"start_date"`
	// Type is the issue type upcased. GitLab exposes the same attribute twice,
	// as issue_type through the plain expose and as type through one carrying
	// format_with: :upcase, so this is read rather than derived here: the
	// spelling is GitLab's decision, not ours.
	Type string `json:"type"`
}

// IssueExtra is [IssueBasicExtra] plus what only lib/api/entities/issue.rb
// adds, which is what the fifteen routes of the issues API render. A search
// hit and a merge request's closing issue never carry these.
//
// has_tasks and imported are pointers for the reason the count above is: the
// entity sends them on every issue it renders, and a nil here means the body
// came from somewhere that renders less, which is a different answer from
// false.
type IssueExtra struct {
	IssueBasicExtra
	EpicIID      *int64 `json:"epic_iid"`
	HasTasks     *bool  `json:"has_tasks"`
	Imported     *bool  `json:"imported"`
	ImportedFrom string `json:"imported_from"`
	Severity     string `json:"severity"`
	TaskStatus   string `json:"task_status"`
}

// CapturedIssueBasic reads, off the captured answer to a request that renders
// the basic issue entity, the fields client-go's Issue does not model.
func CapturedIssueBasic(capture *gitlabclient.ResponseCapture) (IssueBasicExtra, error) {
	return capturedOne[IssueBasicExtra](capture)
}

// CapturedIssueBasics reads the same off a list answer, one extra per issue in
// order, the count held to what the SDK decoded.
func CapturedIssueBasics(capture *gitlabclient.ResponseCapture, decoded int) ([]IssueBasicExtra, error) {
	return capturedList[IssueBasicExtra](capture, decoded, "issues")
}

// CapturedIssue reads everything [CapturedIssueBasic] reads and the six keys
// the full issue entity adds.
func CapturedIssue(capture *gitlabclient.ResponseCapture) (IssueExtra, error) {
	return capturedOne[IssueExtra](capture)
}

// CapturedIssues reads the same off a list answer, one extra per issue.
func CapturedIssues(capture *gitlabclient.ResponseCapture, decoded int) ([]IssueExtra, error) {
	return capturedList[IssueExtra](capture, decoded, "issues")
}

// ProjectExtra is what lib/api/entities/project.rb and its EE override send
// that client-go's Project does not model, or models as a value that is not a
// pointer. Every field is a pointer because none of them is unconditional in
// practice: the first four are absent whenever the caller asked for the
// simple form, which renders BasicProjectDetails instead, and the rest are
// gated on a licensed feature, on an ability, or on GitLab.com. Client-go's
// Project models three of the Duo flags from v3.36.0, the external status
// checks flag from v3.40.1, and the object format, the unwanted characters
// warning, the skipped branch pipelines, the merge train limit, the remote
// flows, the web commit signing and the policy project access from v3.73.0,
// each as a plain value, which reads the key an answer leaves out as false,
// zero or empty, so they stay here to keep an absent key apart from a setting
// switched off. The merged results, merge train, pull mirror, requirements,
// security and compliance, secret detection, Duo review, administrator CI/CD,
// fork, CI/CD catalog and automatic rebase flags at the end are modeled by
// client-go the same way and are here for that reason alone.
//
// The tiers here are read from the licensed feature each lambda names rather
// than from the audit's resolved tier, because gen_api_live captures a
// condition as source text over a line range and the text of every expose in
// ee/lib/ee/api/entities/project.rb runs on into the next one. Two fields are
// mis-tiered by that bleed: max_pipelines_per_merge_train gates on
// merge_trains (Premium) and reads as Ultimate from its neighbour's
// external_status_checks, and duo_foundational_flows_enabled gates on
// ai_workflows (Premium) and reads as Ultimate from ai_features.
type ProjectExtra struct {
	DescriptionHTML                        *string `json:"description_html"`
	RepositoryObjectFormat                 *string `json:"repository_object_format"`
	ShowDiffPreviewInEmail                 *bool   `json:"show_diff_preview_in_email"`
	WarnAboutPotentiallyUnwantedCharacters *bool   `json:"warn_about_potentially_unwanted_characters"`
	SecretPushProtectionEnabled            *bool   `json:"secret_push_protection_enabled"`
	WebBasedCommitSigningEnabled           *bool   `json:"web_based_commit_signing_enabled"`
	MaxPipelinesPerMergeTrain              *int64  `json:"max_pipelines_per_merge_train"`
	DuoRemoteFlowsEnabled                  *bool   `json:"duo_remote_flows_enabled"`
	DuoFoundationalFlowsEnabled            *bool   `json:"duo_foundational_flows_enabled"`
	OnlyAllowMergeIfAllStatusChecksPassed  *bool   `json:"only_allow_merge_if_all_status_checks_passed"`
	DuoSastFPDetectionEnabled              *bool   `json:"duo_sast_fp_detection_enabled"`
	DuoSastVRWorkflowEnabled               *bool   `json:"duo_sast_vr_workflow_enabled"`
	DuoSecretDetectionFPEnabled            *bool   `json:"duo_secret_detection_fp_enabled"`
	DuoDependencyBumpBreakingChanges       *bool   `json:"duo_dependency_bump_breaking_changes_enabled"`
	SecurityPolicyPipelineMustSucceed      *bool   `json:"security_policy_pipeline_must_succeed"`
	SPPRepositoryPipelineAccess            *bool   `json:"spp_repository_pipeline_access"`
	// CISkipBranchPipelinesForMRs is one of the CI/CD settings
	// lib/api/entities/project.rb sends only to a caller holding admin_project
	// on the project, and GitLab sends it from 19.4 (projects.md).
	CISkipBranchPipelinesForMRs *bool `json:"ci_skip_branch_pipelines_for_mrs"`
	// DuoCodeReviewDecisionsEnabled is whether GitLab Duo may approve a merge
	// request or ask for changes on it after reviewing it, which
	// ee/lib/ee/api/entities/project.rb sends from 19.5 only while the
	// duo_code_review_decisions feature flag is on for the project and its
	// Duo code review is available (Ultimate, projects.md).
	DuoCodeReviewDecisionsEnabled *bool `json:"duo_code_review_decisions_enabled"`
	// DuoCodeReviewLevelAllowed and DuoCodeReviewDefaultLevel are the Code
	// Review Flow level settings, a beta sent under these names from 19.7
	// (see [GroupExtra] for what 19.6 sent), and
	// DuoScheduledAutomationsEnabled is whether Duo scheduled automations are
	// on, sent from 19.6 on a project licensed for ai_workflows (projects.md).
	DuoCodeReviewLevelAllowed      *bool   `json:"duo_code_review_level_allowed"`
	DuoCodeReviewDefaultLevel      *string `json:"duo_code_review_default_level"`
	DuoScheduledAutomationsEnabled *bool   `json:"duo_scheduled_automations_enabled"`
	// AIGovernanceEnabled is sent from 19.7 on the read of one project alone,
	// to the Developer role and above or an auditor, whatever the license.
	AIGovernanceEnabled *bool `json:"ai_governance_enabled"`
	// The three are sent while the project has merge_pipelines: Premium, or a
	// self-managed Enterprise Edition on Free with registration features on.
	MergePipelinesEnabled       *bool `json:"merge_pipelines_enabled"`
	MergeTrainsEnabled          *bool `json:"merge_trains_enabled"`
	MergeTrainsSkipTrainAllowed *bool `json:"merge_trains_skip_train_allowed"`
	// Mirror is sent while the project has repository_mirrors, under the same
	// two conditions, and the other three only while it is a pull mirror.
	Mirror                           *bool `json:"mirror"`
	MirrorTriggerBuilds              *bool `json:"mirror_trigger_builds"`
	OnlyMirrorProtectedBranches      *bool `json:"only_mirror_protected_branches"`
	MirrorOverwritesDivergedBranches *bool `json:"mirror_overwrites_diverged_branches"`
	// Sent with protected_environments (Premium) and with
	// jira_issue_association_enforcement (Ultimate).
	AllowPipelineTriggerApproveDeployment *bool `json:"allow_pipeline_trigger_approve_deployment"`
	PreventMergeWithoutJiraIssue          *bool `json:"prevent_merge_without_jira_issue"`
	// Sent by every Enterprise Edition, licensed or not, and by no Community
	// Edition.
	RequirementsEnabled          *bool `json:"requirements_enabled"`
	SecurityAndComplianceEnabled *bool `json:"security_and_compliance_enabled"`
	// PreReceiveSecretDetectionEnabled is the older spelling of
	// SecretPushProtectionEnabled, sent under the same ability, and
	// AutoDuoCodeReviewEnabled is sent while Duo can review on its own.
	PreReceiveSecretDetectionEnabled *bool `json:"pre_receive_secret_detection_enabled"`
	AutoDuoCodeReviewEnabled         *bool `json:"auto_duo_code_review_enabled"`
	// The CI/CD settings lib/api/entities/project.rb sends only to a caller
	// holding admin_project on the project.
	CIForwardDeploymentEnabled               *bool `json:"ci_forward_deployment_enabled"`
	CIForwardDeploymentRollbackAllowed       *bool `json:"ci_forward_deployment_rollback_allowed"`
	CIJobTokenScopeEnabled                   *bool `json:"ci_job_token_scope_enabled"`
	CISeparatedCaches                        *bool `json:"ci_separated_caches"`
	CIAllowForkPipelinesToRunInParentProject *bool `json:"ci_allow_fork_pipelines_to_run_in_parent_project"`
	KeepLatestArtifact                       *bool `json:"keep_latest_artifact"`
	RestrictUserDefinedVariables             *bool `json:"restrict_user_defined_variables"`
	GroupRunnersEnabled                      *bool `json:"group_runners_enabled"`
	AutoDevopsEnabled                        *bool `json:"auto_devops_enabled"`
	CIPushRepositoryForJobTokenAllowed       *bool `json:"ci_push_repository_for_job_token_allowed"`
	ProtectMergeRequestPipelines             *bool `json:"protect_merge_request_pipelines"`
	CIDisplayPipelineVariables               *bool `json:"ci_display_pipeline_variables"`
	// MergeRequestDefaultTargetSelf is sent only on a fork.
	MergeRequestDefaultTargetSelf *bool `json:"mr_default_target_self"`
	// CICDCatalogEnabled is sent from 19.3 by the read, the two creates and
	// the update of one project (lib/api/entities/projects/catalog_setting.rb),
	// and by no list.
	CICDCatalogEnabled *bool `json:"cicd_catalog_enabled"`
	// AutomaticRebaseEnabled is sent on every project from 19.4, and by no
	// older instance (lib/api/entities/project.rb).
	AutomaticRebaseEnabled *bool `json:"automatic_rebase_enabled"`
}

// CapturedProject reads, off the captured answer to a request that renders the
// full project entity, the keys client-go's Project does not model or cannot
// tell absent from zero.
func CapturedProject(capture *gitlabclient.ResponseCapture) (ProjectExtra, error) {
	return capturedOne[ProjectExtra](capture)
}

// CapturedProjects reads the same off a list answer, one extra per project in
// order, the count held to what the SDK decoded.
func CapturedProjects(capture *gitlabclient.ResponseCapture, decoded int) ([]ProjectExtra, error) {
	return capturedList[ProjectExtra](capture, decoded, "projects")
}

// UserBasicExtra is what lib/api/entities/user_basic.rb sends that client-go's
// ProjectUser does not model, and neither does its BasicUser, which is what a
// to-do's author and the user who ran a package's pipeline decode into. Both
// are unconditional on that entity, so a plain value is the honest shape here.
type UserBasicExtra struct {
	Locked      bool   `json:"locked"`
	PublicEmail string `json:"public_email"`
}

// UserBasicFrom converts a user client-go decodes into BasicUser to the whole
// of lib/api/entities/user_basic.rb, with the two keys BasicUser does not model
// taken from what the captured answer carried for the same user. The seventh
// key BasicUser decodes, created_at, is not one UserBasic sends, so it is not
// published. It returns nil for a user the answer did not carry; the extra
// read off a null or absent user is the zero value, so nothing is lost.
func UserBasicFrom(u *gl.BasicUser, extra UserBasicExtra) *UserBasicOutput {
	if u == nil {
		return nil
	}
	return &UserBasicOutput{
		ID:          u.ID,
		Username:    u.Username,
		PublicEmail: extra.PublicEmail,
		Name:        u.Name,
		State:       u.State,
		Locked:      extra.Locked,
		AvatarURL:   u.AvatarURL,
		WebURL:      u.WebURL,
	}
}

// CapturedUserBasics reads, off the captured answer to a request that renders
// a page of the basic user entity, the two keys the SDK does not model, one
// extra per user in order.
func CapturedUserBasics(capture *gitlabclient.ResponseCapture, decoded int) ([]UserBasicExtra, error) {
	return capturedList[UserBasicExtra](capture, decoded, "users")
}

// nestedUserExtra is a row that carries the basic user under a `user` key,
// which is how lib/api/entities/user_stars_project.rb renders a starrer.
type nestedUserExtra struct {
	User UserBasicExtra `json:"user"`
}

// CapturedNestedUserBasics reads the same two keys off a list answer whose
// rows nest the user rather than being one, one extra per row in order.
func CapturedNestedUserBasics(capture *gitlabclient.ResponseCapture, decoded int) ([]UserBasicExtra, error) {
	rows, err := capturedList[nestedUserExtra](capture, decoded, "users")
	if err != nil {
		return nil, err
	}
	out := make([]UserBasicExtra, len(rows))
	for i, row := range rows {
		out[i] = row.User
	}
	return out, nil
}

// GroupHookExtra is what ee/lib/api/entities/group_hook.rb sends that
// client-go's GroupHook does not model. The SDK carries
// repository_update_events on the project hook and on the system hook and not
// on this one; the entity sends it on every group hook, so a plain value is
// the honest shape. duo_flow_callback_enabled is sent on every group hook from
// GitLab 19.4 (group_webhooks.md), so it is a pointer: an older instance sends
// no key, and that is not a hook with the setting off.
type GroupHookExtra struct {
	RepositoryUpdateEvents bool  `json:"repository_update_events"`
	DuoFlowCallbackEnabled *bool `json:"duo_flow_callback_enabled"`
	HookDeliveryLogging
}

// HookDeliveryLogging says which deliveries of a webhook GitLab records in its
// recent events. The project, the group and the system hook entities send both
// keys from GitLab 19.7 and client-go models neither on any of the three, so
// each is a pointer: an older instance sends no key, and that is not a hook
// that records nothing.
type HookDeliveryLogging struct {
	LogSuccessfulDeliveries *bool `json:"log_successful_deliveries,omitempty"`
	LogFailedDeliveries     *bool `json:"log_failed_deliveries,omitempty"`
}

// CapturedHookDeliveryLogging reads both keys off the answer to a request for
// one hook.
func CapturedHookDeliveryLogging(capture *gitlabclient.ResponseCapture) (HookDeliveryLogging, error) {
	return capturedOne[HookDeliveryLogging](capture)
}

// CapturedHooksDeliveryLogging reads the same off a list answer, one per hook
// in order.
func CapturedHooksDeliveryLogging(capture *gitlabclient.ResponseCapture, decoded int) ([]HookDeliveryLogging, error) {
	return capturedList[HookDeliveryLogging](capture, decoded, "hooks")
}

// CapturedGroupHook reads that key off the answer to a request for one hook.
func CapturedGroupHook(capture *gitlabclient.ResponseCapture) (GroupHookExtra, error) {
	return capturedOne[GroupHookExtra](capture)
}

// CapturedGroupHooks reads the same off a list answer, one extra per hook in
// order.
func CapturedGroupHooks(capture *gitlabclient.ResponseCapture, decoded int) ([]GroupHookExtra, error) {
	return capturedList[GroupHookExtra](capture, decoded, "hooks")
}

// ProjectApprovalRuleExtra is what ee/lib/api/entities/project_approval_rule.rb
// sends that client-go's ProjectApprovalRule does not model. The threshold is
// exposed only on a rule whose report_type is code_coverage, so nil here means
// "not a coverage rule" rather than a threshold of zero.
type ProjectApprovalRuleExtra struct {
	CoverageMinimumThreshold *float64 `json:"coverage_minimum_threshold"`
	// ProtectedBranches carries the one key of each protected branch the rule
	// names that gl.ProtectedBranch does not model, in the order GitLab sent
	// the branches, which is the order client-go decodes them in.
	ProtectedBranches []ProtectedBranchInheritance `json:"protected_branches"`
}

// ProtectedBranchInheritance is the key of lib/api/entities/protected_branch.rb
// gl.ProtectedBranch does not model, inherited, which says whether a group
// rather than the project protects the branch. A branch GitLab sent no
// inherited key for, or a null entry, keeps it nil.
type ProtectedBranchInheritance struct {
	Inherited *bool `json:"inherited"`
}

// CapturedProjectApprovalRule reads that key off the answer to a request for
// one rule.
func CapturedProjectApprovalRule(capture *gitlabclient.ResponseCapture) (ProjectApprovalRuleExtra, error) {
	return capturedOne[ProjectApprovalRuleExtra](capture)
}

// CapturedProjectApprovalRules reads the same off a list answer, one extra per
// rule in order.
func CapturedProjectApprovalRules(capture *gitlabclient.ResponseCapture, decoded int) ([]ProjectApprovalRuleExtra, error) {
	return capturedList[ProjectApprovalRuleExtra](capture, decoded, "approval rules")
}
