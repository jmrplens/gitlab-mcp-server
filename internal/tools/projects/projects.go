// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projects

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// hintVerifyProjectExists is the 404 hint shared by project tools.
const hintVerifyProjectExists = "verify the project exists with project.get"

// accessLevelEnabled returns true if the access level indicates the feature is not disabled.
func accessLevelEnabled(v gl.AccessControlValue) bool {
	return v != "" && v != gl.DisabledAccessControl
}

// mergeTrainEnforcement returns the merge train enforcement level client-go
// decoded, or nil when the answer carried none: ee/lib/ee/api/entities/project.rb
// sends the key only where merge trains are licensed, and GitLab never sends
// it empty, so an empty level is the key's absence rather than a value.
func mergeTrainEnforcement(v gl.MergeTrainEnforcementValue) *string {
	if v == "" {
		return nil
	}
	return new(string(v))
}

// ContainerExpirationPolicyInput mirrors the GitLab
// [gl.ContainerExpirationPolicyAttributes] options for configuring the
// container registry cleanup policy when creating or updating a project.
type ContainerExpirationPolicyInput struct {
	Cadence       string  `json:"cadence,omitempty" jsonschema:"Cleanup cadence (1d, 7d, 14d, 1month, 3month)"`
	KeepN         *int64  `json:"keep_n,omitempty" jsonschema:"Number of most recent tags to always keep per image name"`
	OlderThan     string  `json:"older_than,omitempty" jsonschema:"Only tags older than this duration are eligible for deletion (7d, 14d, 30d, 90d)"`
	NameRegex     *string `json:"name_regex,omitempty" jsonschema:"Regex matching tag names to delete. On an update, pass an empty string to remove it. Omit the field to leave it untouched"`
	NameRegexKeep *string `json:"name_regex_keep,omitempty" jsonschema:"Regex matching tag names to always keep. On an update, pass an empty string to remove it. Omit the field to leave it untouched"`
	Enabled       *bool   `json:"enabled,omitempty" jsonschema:"Enable the container expiration policy"`
	// NameRegexDelete is the name this input gave name_regex before the field
	// took GitLab's name, kept so that a call written against it still sets
	// the regex. It is
	// sent as name_regex, and only when name_regex is left out, which is the
	// rule client-go applied while it copied the one into the other. It goes
	// at the next major version, with the other compatibility fields.
	NameRegexDelete *string `json:"name_regex_delete,omitempty" jsonschema:"Deprecated: the former name of name_regex, read only when name_regex is left out. Use name_regex"`
}

// toGL converts the input into the GitLab
// [gl.ContainerExpirationPolicyAttributes] options, returning nil when no
// field is set.
func (c *ContainerExpirationPolicyInput) toGL() *gl.ContainerExpirationPolicyAttributes {
	if c == nil {
		return nil
	}
	out := &gl.ContainerExpirationPolicyAttributes{}
	set := false
	if c.Cadence != "" {
		out.Cadence = new(c.Cadence)
		set = true
	}
	if c.KeepN != nil {
		out.KeepN = c.KeepN
		set = true
	}
	if c.OlderThan != "" {
		out.OlderThan = new(c.OlderThan)
		set = true
	}
	// The two regexes decide by presence, never by emptiness: an empty one is
	// the caller removing it (issue 1306).
	// name_regex is the key lib/api/helpers/projects_helpers.rb declares.
	// The input used to be name_regex_delete, which GitLab never read and
	// client-go copied into name_regex; client-go v3.16.2 deprecated it. A
	// caller still using the old name is sent name_regex, never
	// name_regex_delete.
	if regex := cmp.Or(c.NameRegex, c.NameRegexDelete); regex != nil {
		out.NameRegex = regex
		set = true
	}
	if c.NameRegexKeep != nil {
		out.NameRegexKeep = c.NameRegexKeep
		set = true
	}
	if c.Enabled != nil {
		out.Enabled = c.Enabled
		set = true
	}
	if !set {
		return nil
	}
	return out
}

// CreateInput defines parameters for creating a GitLab project. Fields mirror
// the GitLab [gl.CreateProjectOptions] options 1:1, with the settings that
// struct lacks in [CreateSettingsInput], except the nine that
// struct carries and POST /projects does not declare, which GitLab's update
// route alone takes and Grape drops from a create: ci_forward_deployment_enabled
// and protect_merge_request_pipelines (lib/api/helpers/projects_helpers.rb,
// optional_update_params_ce), and issues_template, merge_requests_template,
// merge_pipelines_enabled, merge_trains_enabled,
// merge_trains_skip_train_allowed, merge_train_enforcement and
// reviewer_assignment_strategy (ee/lib/ee/api/helpers/projects_helpers.rb,
// optional_update_params_ee). project.update offers each of them.
type CreateInput struct {
	// Basic metadata
	Name                 string   `json:"name,omitempty" jsonschema:"Project name, derived from the path when left out. Provide name, path or both"`
	Path                 string   `json:"path,omitempty" jsonschema:"Project path slug, derived from the name when left out. Provide name, path or both"`
	NamespaceID          int      `json:"namespace_id,omitempty" jsonschema:"Namespace ID (defaults to personal namespace)"`
	Description          string   `json:"description,omitempty" jsonschema:"Project description"`
	Visibility           string   `json:"visibility,omitempty" jsonschema:"Visibility level (private, internal, public)"`
	InitializeWithReadme bool     `json:"initialize_with_readme,omitempty" jsonschema:"Initialize with a README"`
	DefaultBranch        string   `json:"default_branch,omitempty" jsonschema:"Default branch name. GitLab applies it only together with initialize_with_readme. A project created without a README is empty and takes the instance's default branch name whatever is sent here"`
	Topics               []string `json:"topics,omitempty" jsonschema:"Topic tags for the project"`
	ImportURL            string   `json:"import_url,omitempty" jsonschema:"URL to import repository from" secret:"url"`
	RepositoryStorage    string   `json:"repository_storage,omitempty" jsonschema:"Repository storage shard name (admin only)"`
	// RepositoryObjectFormat is read by the create alone. Where the
	// support_sha256_repositories feature flag is off, GitLab makes the
	// repository sha1 whatever was asked, and where it is on it refuses sha256
	// for an import or a template (app/services/projects/create_service.rb).
	RepositoryObjectFormat string `json:"repository_object_format,omitempty" jsonschema:"Object format of the Git repository: sha1 or sha256. sha1 when omitted, and it cannot be changed later. GitLab makes the repository sha1 without saying so where the instance has not turned sha256 repositories on, and refuses sha256 for a project created from an import or a template, so read repository_object_format in the answer"`

	// Template provisioning
	TemplateName                string `json:"template_name,omitempty" jsonschema:"Built-in project template name to use"`
	TemplateProjectID           int64  `json:"template_project_id,omitempty" tier:"premium" jsonschema:"Custom project template ID to use"`
	UseCustomTemplate           *bool  `json:"use_custom_template,omitempty" tier:"premium" jsonschema:"Use a custom group/instance project template"`
	GroupWithProjectTemplatesID int64  `json:"group_with_project_templates_id,omitempty" tier:"premium" jsonschema:"Group ID that provides the custom project templates"`

	// Merge settings
	MergeMethod                               string `json:"merge_method,omitempty" jsonschema:"Merge method (merge, rebase_merge, ff)"`
	SquashOption                              string `json:"squash_option,omitempty" jsonschema:"Squash option (never, always, default_on, default_off)"`
	OnlyAllowMergeIfPipelineSucceeds          bool   `json:"only_allow_merge_if_pipeline_succeeds,omitempty" jsonschema:"Only allow merge when pipeline succeeds"`
	OnlyAllowMergeIfAllDiscussionsAreResolved bool   `json:"only_allow_merge_if_all_discussions_are_resolved,omitempty" jsonschema:"Only allow merge when all discussions are resolved"`
	OnlyAllowMergeIfAllStatusChecksPassed     *bool  `json:"only_allow_merge_if_all_status_checks_passed,omitempty" tier:"ultimate" jsonschema:"Only allow merge when all external status checks pass"`
	AllowMergeOnSkippedPipeline               *bool  `json:"allow_merge_on_skipped_pipeline,omitempty" jsonschema:"Allow merge when pipeline is skipped"`
	RemoveSourceBranchAfterMerge              *bool  `json:"remove_source_branch_after_merge,omitempty" jsonschema:"Remove source branch after merge by default"`
	AutocloseReferencedIssues                 *bool  `json:"autoclose_referenced_issues,omitempty" jsonschema:"Auto-close referenced issues on merge"`
	ResolveOutdatedDiffDiscussions            *bool  `json:"resolve_outdated_diff_discussions,omitempty" jsonschema:"Auto-resolve outdated diff discussions"`
	PrintingMergeRequestLinkEnabled           *bool  `json:"printing_merge_request_link_enabled,omitempty" jsonschema:"Show the create-merge-request link after pushing"`
	MergeCommitTemplate                       string `json:"merge_commit_template,omitempty" jsonschema:"Template for merge commit messages"`
	SquashCommitTemplate                      string `json:"squash_commit_template,omitempty" jsonschema:"Template for squash commit messages"`
	MRDefaultTitleTemplate                    string `json:"mr_default_title_template,omitempty" jsonschema:"Template for default merge request titles"`
	SuggestionCommitMessage                   string `json:"suggestion_commit_message,omitempty" jsonschema:"Default commit message for suggestions"`
	IssueBranchTemplate                       string `json:"issue_branch_template,omitempty" jsonschema:"Template for branch names created from issues"`
	ApprovalsBeforeMerge                      int64  `json:"approvals_before_merge,omitempty" tier:"premium" jsonschema:"Number of approvals required before merge (deprecated: use Merge Request Approvals API)"`
	MergeRequestTitleRegex                    string `json:"merge_request_title_regex,omitempty" tier:"premium" jsonschema:"Regex that MR titles must match"`
	MergeRequestTitleRegexDescription         string `json:"merge_request_title_regex_description,omitempty" tier:"premium" jsonschema:"Human-readable description for the MR title regex"`

	// Feature toggles
	IssuesEnabled              *bool  `json:"issues_enabled,omitempty" jsonschema:"Enable issues feature (deprecated: use issues_access_level)"`
	MergeRequestsEnabled       *bool  `json:"merge_requests_enabled,omitempty" jsonschema:"Enable merge requests feature (deprecated: use merge_requests_access_level)"`
	WikiEnabled                *bool  `json:"wiki_enabled,omitempty" jsonschema:"Enable wiki feature (deprecated: use wiki_access_level)"`
	JobsEnabled                *bool  `json:"jobs_enabled,omitempty" jsonschema:"Enable CI/CD jobs (deprecated: use builds_access_level)"`
	SnippetsEnabled            *bool  `json:"snippets_enabled,omitempty" jsonschema:"Enable snippets feature (deprecated: use snippets_access_level)"`
	ContainerRegistryEnabled   *bool  `json:"container_registry_enabled,omitempty" jsonschema:"Enable container registry (deprecated: use container_registry_access_level)"`
	LFSEnabled                 *bool  `json:"lfs_enabled,omitempty" jsonschema:"Enable Git LFS"`
	ServiceDeskEnabled         *bool  `json:"service_desk_enabled,omitempty" jsonschema:"Enable Service Desk"`
	EmailsEnabled              *bool  `json:"emails_enabled,omitempty" jsonschema:"Enable email notifications"`
	EmailsDisabled             *bool  `json:"emails_disabled,omitempty" jsonschema:"Disable email notifications (deprecated: use emails_enabled)"`
	ShowDefaultAwardEmojis     *bool  `json:"show_default_award_emojis,omitempty" jsonschema:"Show default award emojis on issues/MRs"`
	PackagesEnabled            *bool  `json:"packages_enabled,omitempty" jsonschema:"Enable packages feature (deprecated: use package_registry_access_level)"`
	PackageRegistryAccessLevel string `json:"package_registry_access_level,omitempty" jsonschema:"Package registry access level. public lets anyone pull a package, whatever the project's visibility"`

	// Auto DevOps
	AutoDevopsEnabled        *bool  `json:"auto_devops_enabled,omitempty" jsonschema:"Enable Auto DevOps for the project"`
	AutoDevopsDeployStrategy string `json:"auto_devops_deploy_strategy,omitempty" jsonschema:"Auto DevOps deploy strategy (continuous, manual, timed_incremental)"`

	// CI/CD settings
	CIConfigPath                    string `json:"ci_config_path,omitempty" jsonschema:"Custom CI/CD configuration file path"`
	CICDCatalogEnabled              *bool  `json:"cicd_catalog_enabled,omitempty" jsonschema:"Publish the project as a CI/CD catalog resource"`
	BuildTimeout                    int64  `json:"build_timeout,omitempty" jsonschema:"Build timeout in seconds"`
	BuildGitStrategy                string `json:"build_git_strategy,omitempty" jsonschema:"Git strategy for builds (fetch, clone)"`
	AutoCancelPendingPipelines      string `json:"auto_cancel_pending_pipelines,omitempty" jsonschema:"Auto-cancel pending pipelines (enabled, disabled)"`
	ResourceGroupDefaultProcessMode string `json:"resource_group_default_process_mode,omitempty" jsonschema:"Default resource group process mode (unordered, oldest_first, newest_first)"`
	SharedRunnersEnabled            *bool  `json:"shared_runners_enabled,omitempty" jsonschema:"Enable shared runners"`
	GroupRunnersEnabled             *bool  `json:"group_runners_enabled,omitempty" jsonschema:"Enable group runners"`
	PublicBuilds                    *bool  `json:"public_builds,omitempty" jsonschema:"Enable public access to pipelines (deprecated: use public_jobs)"`
	PublicJobs                      *bool  `json:"public_jobs,omitempty" jsonschema:"Enable public access to pipelines"`

	// Mirroring
	Mirror              *bool `json:"mirror,omitempty" build:"registration" jsonschema:"Enable pull mirroring from import_url. Needs Premium or Ultimate, or a self-managed Enterprise Edition on Free with registration features turned on: anywhere else GitLab ignores it. Deprecated by GitLab on this route: configure the pull mirror with project.pull_mirror_configure instead"`
	MirrorTriggerBuilds *bool `json:"mirror_trigger_builds,omitempty" build:"registration" jsonschema:"Trigger pipelines for mirror updates. Needs what mirror needs. Deprecated by GitLab on this route: use project.pull_mirror_configure instead"`

	// Container registry cleanup
	ContainerExpirationPolicyAttributes *ContainerExpirationPolicyInput `json:"container_expiration_policy_attributes,omitempty" jsonschema:"Container registry cleanup policy attributes"`

	// Compliance and security
	EnforceAuthChecksOnUploads               *bool  `json:"enforce_auth_checks_on_uploads,omitempty" jsonschema:"Enforce authorization checks on uploads"`
	ExternalAuthorizationClassificationLabel string `json:"external_authorization_classification_label,omitempty" tier:"premium" jsonschema:"External authorization classification label"`
	WarnAboutPotentiallyUnwantedCharacters   *bool  `json:"warn_about_potentially_unwanted_characters,omitempty" jsonschema:"Warn about potentially unwanted characters in the project, such as invisible or bidirectional ones. true when omitted"`

	// Access control
	RequestAccessEnabled             *bool  `json:"request_access_enabled,omitempty" jsonschema:"Allow users to request access"`
	PagesAccessLevel                 string `json:"pages_access_level,omitempty" jsonschema:"Pages access level. public shows the site to anyone, whatever the project's visibility"`
	ContainerRegistryAccessLevel     string `json:"container_registry_access_level,omitempty" jsonschema:"Container registry access level"`
	SnippetsAccessLevel              string `json:"snippets_access_level,omitempty" jsonschema:"Snippets access level"`
	IssuesAccessLevel                string `json:"issues_access_level,omitempty" jsonschema:"Issues access level"`
	MergeRequestsAccessLevel         string `json:"merge_requests_access_level,omitempty" jsonschema:"Merge requests access level"`
	WikiAccessLevel                  string `json:"wiki_access_level,omitempty" jsonschema:"Wiki access level"`
	BuildsAccessLevel                string `json:"builds_access_level,omitempty" jsonschema:"CI/CD builds access level"`
	RepositoryAccessLevel            string `json:"repository_access_level,omitempty" jsonschema:"Repository access level"`
	ForkingAccessLevel               string `json:"forking_access_level,omitempty" jsonschema:"Forking access level"`
	AnalyticsAccessLevel             string `json:"analytics_access_level,omitempty" jsonschema:"Analytics access level"`
	ReleasesAccessLevel              string `json:"releases_access_level,omitempty" jsonschema:"Releases access level"`
	EnvironmentsAccessLevel          string `json:"environments_access_level,omitempty" jsonschema:"Environments access level"`
	FeatureFlagsAccessLevel          string `json:"feature_flags_access_level,omitempty" jsonschema:"Feature flags access level"`
	InfrastructureAccessLevel        string `json:"infrastructure_access_level,omitempty" jsonschema:"Infrastructure access level"`
	MonitorAccessLevel               string `json:"monitor_access_level,omitempty" jsonschema:"Monitor access level"`
	RequirementsAccessLevel          string `json:"requirements_access_level,omitempty" tier:"ultimate" jsonschema:"Requirements access level"`
	SecurityAndComplianceAccessLevel string `json:"security_and_compliance_access_level,omitempty" jsonschema:"Security and compliance access level"`
	ModelExperimentsAccessLevel      string `json:"model_experiments_access_level,omitempty" jsonschema:"Model experiments access level"`
	ModelRegistryAccessLevel         string `json:"model_registry_access_level,omitempty" jsonschema:"Model registry access level"`

	// Deprecated fields surfaced for 1:1 SDK parity
	TagList []string `json:"tag_list,omitempty" jsonschema:"Project tags (deprecated: use topics)"`

	// Avatar is uploaded with the create, which GitLab takes only as a
	// multipart form.
	Avatar *AvatarInput `json:"avatar,omitempty" jsonschema:"Avatar image to upload with the project, from a local file or base64 content"`

	CreateSettingsInput
}

// AvatarInput is an image a project create uploads as the new project's
// avatar, as [gl.ProjectAvatar] carries it: the file name GitLab reads the
// image type from, and the content, from a local file or as base64.
type AvatarInput struct {
	Filename      string `json:"filename" jsonschema:"Avatar file name such as avatar.png, whose extension GitLab reads the image type from,required"`
	FilePath      string `json:"file_path,omitempty" jsonschema:"Absolute path to a local image file on the MCP server filesystem. Alternative to content_base64 for files too large to base64-encode. Only one of file_path or content_base64 should be provided."`
	ContentBase64 string `json:"content_base64,omitempty" jsonschema:"Base64-encoded image content. Only one of file_path or content_base64 should be provided."`
}

// openAvatar opens the image an avatar input names, nil for no avatar, with
// the function that releases it.
func openAvatar(op string, in *AvatarInput) (*gl.ProjectAvatar, func(), error) {
	if in == nil {
		return nil, func() { /* no avatar: nothing to release */ }, nil
	}
	if in.Filename == "" {
		return nil, nil, fmt.Errorf("%s: avatar.filename is required with an avatar, since GitLab reads the image type from its extension", op)
	}
	reader, _, release, err := toolutil.OpenFileOrBase64Source(op+" avatar", in.FilePath, in.ContentBase64)
	if err != nil {
		return nil, nil, err
	}
	return &gl.ProjectAvatar{Filename: in.Filename, Image: reader}, release, nil
}

// attachAvatar puts an avatar on the create options. With one, client-go
// sends the create as a multipart upload (UploadRequest), which writes every
// value of a list field: a list of several as name[] once per value, and a
// list of one under the bare name, which GitLab's comma-separated coercion
// reads as a list of one. The topics and the tags reach GitLab whole, as a
// JSON body would have carried them.
func attachAvatar(opts *gl.CreateProjectOptions, avatar *gl.ProjectAvatar) {
	if avatar == nil {
		return
	}
	opts.Avatar = avatar
}

// BasicOutput is a project as API::Entities::BasicProjectDetails renders it:
// the twenty-four keys GitLab sends wherever the full project is not the
// answer. Two routes ask for exactly this shape, the project search scope
// (lib/api/search.rb) and the job token allowlist, and every route that takes
// `simple=true` narrows to it. [Output] embeds it, mirroring GitLab's own
// entity inheritance.
type BasicOutput struct {
	toolutil.HintableOutput
	ID                int64                   `json:"id"`
	Name              string                  `json:"name"`
	Path              string                  `json:"path"`
	PathWithNamespace string                  `json:"path_with_namespace"`
	NameWithNamespace string                  `json:"name_with_namespace,omitempty"`
	Description       string                  `json:"description"`
	Visibility        string                  `json:"visibility"`
	DefaultBranch     string                  `json:"default_branch"`
	WebURL            string                  `json:"web_url"`
	HTTPURLToRepo     string                  `json:"http_url_to_repo,omitempty"`
	SSHURLToRepo      string                  `json:"ssh_url_to_repo,omitempty"`
	ReadmeURL         string                  `json:"readme_url,omitempty"`
	AvatarURL         string                  `json:"avatar_url,omitempty"`
	LicenseURL        string                  `json:"license_url,omitempty"`
	Topics            []string                `json:"topics"`
	TagList           []string                `json:"tag_list,omitempty"`
	ForksCount        int64                   `json:"forks_count,omitempty"`
	StarCount         int64                   `json:"star_count,omitempty"`
	CreatedAt         string                  `json:"created_at"`
	LastActivityAt    string                  `json:"last_activity_at,omitempty"`
	RepositoryStorage string                  `json:"repository_storage,omitempty"`
	Namespace         *NamespaceOutput        `json:"namespace,omitempty"`
	License           *LicenseOutput          `json:"license,omitempty"`
	CustomAttributes  []CustomAttributeOutput `json:"custom_attributes,omitempty"`
}

// Output is a project as API::Entities::Project renders it: everything
// [BasicOutput] carries plus what only the full entity adds. It mirrors
// gl.Project field-for-field (1:1 audit policy), surfacing every scalar plus
// full nested objects on their canonical keys (owner, permissions,
// forked_from_project, _links, statistics, shared_with_groups,
// container_expiration_policy).
//
// A flag GitLab sends only with a license, an edition, a mirror, a fork, a
// role, from a recent release or on the routes of one project is a pointer
// read from the captured response, and left out when GitLab left it out:
// printed as false it would say the project has the setting and has it
// switched off.
type Output struct {
	BasicOutput
	Archived                                  bool     `json:"archived"`
	EmptyRepo                                 bool     `json:"empty_repo,omitempty"`
	OpenIssuesCount                           int64    `json:"open_issues_count,omitempty"`
	MergeMethod                               string   `json:"merge_method,omitempty"`
	SquashOption                              string   `json:"squash_option,omitempty"`
	AutomaticRebaseEnabled                    *bool    `json:"automatic_rebase_enabled,omitempty"`
	OnlyAllowMergeIfPipelineSucceeds          bool     `json:"only_allow_merge_if_pipeline_succeeds"`
	OnlyAllowMergeIfAllDiscussionsAreResolved bool     `json:"only_allow_merge_if_all_discussions_are_resolved"`
	RemoveSourceBranchAfterMerge              bool     `json:"remove_source_branch_after_merge"`
	MarkedForDeletionOn                       string   `json:"marked_for_deletion_on,omitempty"`
	UpdatedAt                                 string   `json:"updated_at,omitempty"`
	CreatorID                                 int64    `json:"creator_id,omitempty"`
	RequestAccessEnabled                      bool     `json:"request_access_enabled"`
	LFSEnabled                                bool     `json:"lfs_enabled"`
	CIConfigPath                              string   `json:"ci_config_path,omitempty"`
	AllowMergeOnSkippedPipeline               bool     `json:"allow_merge_on_skipped_pipeline"`
	MergePipelinesEnabled                     *bool    `json:"merge_pipelines_enabled,omitempty" build:"registration"`
	MergeTrainsEnabled                        *bool    `json:"merge_trains_enabled,omitempty" tier:"premium"`
	ProtectMergeRequestPipelines              *bool    `json:"protect_merge_request_pipelines,omitempty"`
	MergeCommitTemplate                       string   `json:"merge_commit_template,omitempty"`
	SquashCommitTemplate                      string   `json:"squash_commit_template,omitempty"`
	MRDefaultTitleTemplate                    string   `json:"mr_default_title_template,omitempty"`
	AutocloseReferencedIssues                 bool     `json:"autoclose_referenced_issues"`
	ResolveOutdatedDiffDiscussions            bool     `json:"resolve_outdated_diff_discussions"`
	SharedRunnersEnabled                      bool     `json:"shared_runners_enabled,omitempty"`
	PackageRegistryAccessLevel                string   `json:"package_registry_access_level,omitempty"`
	BuildTimeout                              int64    `json:"build_timeout,omitempty"`
	SuggestionCommitMessage                   string   `json:"suggestion_commit_message,omitempty"`
	ComplianceFrameworks                      []string `json:"compliance_frameworks,omitempty" build:"ee"`
	ImportURL                                 string   `json:"import_url,omitempty"`
	MergeRequestTitleRegex                    string   `json:"merge_request_title_regex,omitempty" tier:"premium"`
	MergeRequestTitleRegexDescription         string   `json:"merge_request_title_regex_description,omitempty" tier:"premium"`
	ReviewerAssignmentStrategy                string   `json:"reviewer_assignment_strategy,omitempty" tier:"premium"`

	// Access-level enums (1:1 SDK parity).
	ContainerRegistryAccessLevel     string `json:"container_registry_access_level,omitempty"`
	IssuesAccessLevel                string `json:"issues_access_level,omitempty"`
	ReleasesAccessLevel              string `json:"releases_access_level,omitempty"`
	RepositoryAccessLevel            string `json:"repository_access_level,omitempty"`
	MergeRequestsAccessLevel         string `json:"merge_requests_access_level,omitempty"`
	ForkingAccessLevel               string `json:"forking_access_level,omitempty"`
	WikiAccessLevel                  string `json:"wiki_access_level,omitempty"`
	BuildsAccessLevel                string `json:"builds_access_level,omitempty"`
	SnippetsAccessLevel              string `json:"snippets_access_level,omitempty"`
	PagesAccessLevel                 string `json:"pages_access_level,omitempty"`
	AnalyticsAccessLevel             string `json:"analytics_access_level,omitempty"`
	EnvironmentsAccessLevel          string `json:"environments_access_level,omitempty"`
	FeatureFlagsAccessLevel          string `json:"feature_flags_access_level,omitempty"`
	InfrastructureAccessLevel        string `json:"infrastructure_access_level,omitempty"`
	MonitorAccessLevel               string `json:"monitor_access_level,omitempty"`
	RequirementsAccessLevel          string `json:"requirements_access_level,omitempty" build:"ee"`
	SecurityAndComplianceAccessLevel string `json:"security_and_compliance_access_level,omitempty"`
	ModelExperimentsAccessLevel      string `json:"model_experiments_access_level,omitempty"`
	ModelRegistryAccessLevel         string `json:"model_registry_access_level,omitempty"`

	// CI/CD settings (1:1 SDK parity).
	CIDisplayPipelineVariables               *bool    `json:"ci_display_pipeline_variables,omitempty"`
	AllowPipelineTriggerApproveDeployment    *bool    `json:"allow_pipeline_trigger_approve_deployment,omitempty" tier:"premium"`
	PreventMergeWithoutJiraIssue             *bool    `json:"prevent_merge_without_jira_issue,omitempty" tier:"ultimate"`
	PrintingMergeRequestLinkEnabled          bool     `json:"printing_merge_request_link_enabled"`
	CICDCatalogEnabled                       *bool    `json:"cicd_catalog_enabled,omitempty"`
	CIDefaultGitDepth                        int64    `json:"ci_default_git_depth,omitempty"`
	CIDeletePipelinesInSeconds               int64    `json:"ci_delete_pipelines_in_seconds,omitempty"`
	CIForwardDeploymentEnabled               *bool    `json:"ci_forward_deployment_enabled,omitempty"`
	CIForwardDeploymentRollbackAllowed       *bool    `json:"ci_forward_deployment_rollback_allowed,omitempty"`
	CIPushRepositoryForJobTokenAllowed       *bool    `json:"ci_push_repository_for_job_token_allowed,omitempty"`
	CIIDTokenSubClaimComponents              []string `json:"ci_id_token_sub_claim_components,omitempty"`
	CISeparatedCaches                        *bool    `json:"ci_separated_caches,omitempty"`
	CIJobTokenScopeEnabled                   *bool    `json:"ci_job_token_scope_enabled,omitempty"`
	CIAllowForkPipelinesToRunInParentProject *bool    `json:"ci_allow_fork_pipelines_to_run_in_parent_project,omitempty"`
	CIRestrictPipelineCancellationRole       string   `json:"ci_restrict_pipeline_cancellation_role,omitempty" tier:"premium"`
	CIPipelineVariablesMinimumOverrideRole   string   `json:"ci_pipeline_variables_minimum_override_role,omitempty"`
	BuildGitStrategy                         string   `json:"build_git_strategy,omitempty"`
	AutoCancelPendingPipelines               string   `json:"auto_cancel_pending_pipelines,omitempty"`
	AutoDevopsDeployStrategy                 string   `json:"auto_devops_deploy_strategy,omitempty"`
	AutoDevopsEnabled                        *bool    `json:"auto_devops_enabled,omitempty"`
	KeepLatestArtifact                       *bool    `json:"keep_latest_artifact,omitempty"`
	MergeTrainsSkipTrainAllowed              *bool    `json:"merge_trains_skip_train_allowed,omitempty" tier:"premium"`
	PublicJobs                               bool     `json:"public_jobs"`
	MaxArtifactsSize                         int64    `json:"max_artifacts_size,omitempty"`

	// Mirror settings (1:1 SDK parity).
	Mirror                           *bool `json:"mirror,omitempty" build:"registration"`
	MirrorUserID                     int64 `json:"mirror_user_id,omitempty" build:"registration"`
	MirrorTriggerBuilds              *bool `json:"mirror_trigger_builds,omitempty" build:"registration"`
	OnlyMirrorProtectedBranches      *bool `json:"only_mirror_protected_branches,omitempty" build:"registration"`
	MirrorOverwritesDivergedBranches *bool `json:"mirror_overwrites_diverged_branches,omitempty" build:"registration"`

	// Import status (1:1 SDK parity).
	ImportType   string `json:"import_type,omitempty"`
	ImportStatus string `json:"import_status,omitempty"`
	ImportError  string `json:"import_error,omitempty"`

	// Container registry (1:1 SDK parity).
	ContainerRegistryImagePrefix string `json:"container_registry_image_prefix,omitempty"`

	// Security and compliance (1:1 SDK parity).
	SecurityAndComplianceEnabled     *bool `json:"security_and_compliance_enabled,omitempty" build:"ee"`
	EnforceAuthChecksOnUploads       bool  `json:"enforce_auth_checks_on_uploads,omitempty"`
	PreReceiveSecretDetectionEnabled *bool `json:"pre_receive_secret_detection_enabled,omitempty" tier:"ultimate"`
	AutoDuoCodeReviewEnabled         *bool `json:"auto_duo_code_review_enabled,omitempty" build:"ee"`

	// Service desk (1:1 SDK parity).
	ServiceDeskEnabled bool   `json:"service_desk_enabled"`
	ServiceDeskAddress string `json:"service_desk_address,omitempty"`

	// Templates and misc (1:1 SDK parity).
	IssuesTemplate                           string `json:"issues_template,omitempty" tier:"premium"`
	MergeRequestsTemplate                    string `json:"merge_requests_template,omitempty" tier:"premium"`
	IssueBranchTemplate                      string `json:"issue_branch_template,omitempty"`
	ExternalAuthorizationClassificationLabel string `json:"external_authorization_classification_label,omitempty" tier:"premium"`
	RequirementsEnabled                      *bool  `json:"requirements_enabled,omitempty" build:"ee"`
	EmailsEnabled                            bool   `json:"emails_enabled"`
	GroupRunnersEnabled                      *bool  `json:"group_runners_enabled,omitempty"`
	ResourceGroupDefaultProcessMode          string `json:"resource_group_default_process_mode,omitempty"`
	RunnerTokenExpirationInterval            int64  `json:"runner_token_expiration_interval,omitempty"`
	RunnersToken                             string `json:"runners_token,omitempty"`
	CanCreateMergeRequestIn                  bool   `json:"can_create_merge_request_in"`
	MergeRequestDefaultTargetSelf            *bool  `json:"mr_default_target_self,omitempty"`

	// Nested objects (1:1 SDK parity, full mirrors).
	Owner                     *OwnerOutput                     `json:"owner,omitempty"`
	Permissions               *PermissionsOutput               `json:"permissions,omitempty"`
	ForkedFromProject         *ForkParentOutput                `json:"forked_from_project,omitempty"`
	Links                     *LinksOutput                     `json:"_links,omitempty"`
	Statistics                *StatisticsOutput                `json:"statistics,omitempty"`
	SharedWithGroups          []SharedWithGroupOutput          `json:"shared_with_groups,omitempty"`
	ContainerExpirationPolicy *ContainerExpirationPolicyOutput `json:"container_expiration_policy,omitempty"`

	// Deprecated SDK fields, surfaced additively for 1:1 parity.
	IssuesEnabled                bool   `json:"issues_enabled"`
	MergeRequestsEnabled         bool   `json:"merge_requests_enabled"`
	WikiEnabled                  bool   `json:"wiki_enabled"`
	JobsEnabled                  bool   `json:"jobs_enabled"`
	SnippetsEnabled              bool   `json:"snippets_enabled,omitempty"`
	ContainerRegistryEnabled     bool   `json:"container_registry_enabled,omitempty"`
	PackagesEnabled              bool   `json:"packages_enabled,omitempty"`
	ApprovalsBeforeMerge         int64  `json:"approvals_before_merge,omitempty" tier:"premium"`
	MarkedForDeletionAt          string `json:"marked_for_deletion_at,omitempty"`
	RestrictUserDefinedVariables *bool  `json:"restrict_user_defined_variables,omitempty"`
	EmailsDisabled               bool   `json:"emails_disabled"`

	// Fields API::Entities::Project sends that client-go's Project does not
	// model, or decodes into a value that reads an absent key as false, zero
	// or empty, read from the captured response (ADR-0021). Each is a pointer
	// because none of them is unconditional in practice: the four without a
	// gate below are still absent whenever the caller asked for the simple
	// form, and the rest are gated on a licensed feature, an ability or
	// GitLab.com.
	DescriptionHTML                        *string `json:"description_html,omitempty"`
	RepositoryObjectFormat                 *string `json:"repository_object_format,omitempty"`
	ShowDiffPreviewInEmail                 *bool   `json:"show_diff_preview_in_email,omitempty"`
	WarnAboutPotentiallyUnwantedCharacters *bool   `json:"warn_about_potentially_unwanted_characters,omitempty"`
	// SecretPushProtectionEnabled is gated on the read_secret_push_protection_info
	// ability, which the project policy prevents without the
	// secret_push_protection license, and carries the same value as the older
	// spelling PreReceiveSecretDetectionEnabled.
	SecretPushProtectionEnabled *bool `json:"secret_push_protection_enabled,omitempty" tier:"ultimate"`
	// WebBasedCommitSigningEnabled is a GitLab.com feature (Gitlab::Saas), so a
	// self-managed instance never sends it whatever its license.
	WebBasedCommitSigningEnabled *bool `json:"web_based_commit_signing_enabled,omitempty" build:"gitlab.com"`
	// MergeTrainEnforcement is one of allow_bypass, enforce_for_all_users and
	// enforce_with_owner_override, as GitLab spells the setting: a string, not
	// the flag it was first declared as, which no licensed answer decoded into.
	MergeTrainEnforcement                 *string `json:"merge_train_enforcement,omitempty" tier:"premium"`
	MaxPipelinesPerMergeTrain             *int64  `json:"max_pipelines_per_merge_train,omitempty" tier:"premium"`
	DuoRemoteFlowsEnabled                 *bool   `json:"duo_remote_flows_enabled,omitempty" tier:"premium"`
	DuoFoundationalFlowsEnabled           *bool   `json:"duo_foundational_flows_enabled,omitempty" tier:"premium"`
	OnlyAllowMergeIfAllStatusChecksPassed *bool   `json:"only_allow_merge_if_all_status_checks_passed,omitempty" tier:"ultimate"`
	DuoSastFPDetectionEnabled             *bool   `json:"duo_sast_fp_detection_enabled,omitempty" tier:"ultimate"`
	DuoSastVRWorkflowEnabled              *bool   `json:"duo_sast_vr_workflow_enabled,omitempty" tier:"ultimate"`
	DuoSecretDetectionFPEnabled           *bool   `json:"duo_secret_detection_fp_enabled,omitempty" tier:"ultimate"`
	DuoDependencyBumpBreakingChanges      *bool   `json:"duo_dependency_bump_breaking_changes_enabled,omitempty" tier:"ultimate"`
	SecurityPolicyPipelineMustSucceed     *bool   `json:"security_policy_pipeline_must_succeed,omitempty" tier:"ultimate"`
	SPPRepositoryPipelineAccess           *bool   `json:"spp_repository_pipeline_access,omitempty" tier:"ultimate"`
	// CISkipBranchPipelinesForMRs is one of the CI/CD settings GitLab sends
	// only to a caller holding admin_project on the project, from 19.4.
	CISkipBranchPipelinesForMRs *bool `json:"ci_skip_branch_pipelines_for_mrs,omitempty"`
	// DuoCodeReviewDecisionsEnabled is whether GitLab Duo may approve a merge
	// request or ask for changes after reviewing it, sent from 19.5 while the
	// duo_code_review_decisions feature flag is on for the project.
	DuoCodeReviewDecisionsEnabled *bool `json:"duo_code_review_decisions_enabled,omitempty" tier:"ultimate"`
	// The Code Review Flow level settings, a beta sent under these names from
	// 19.7, and whether Duo scheduled automations are on, sent from
	// 19.6 on a project licensed for ai_workflows.
	DuoCodeReviewLevelAllowed      *bool   `json:"duo_code_review_level_allowed,omitempty" tier:"premium"`
	DuoCodeReviewDefaultLevel      *string `json:"duo_code_review_default_level,omitempty" tier:"premium"`
	DuoScheduledAutomationsEnabled *bool   `json:"duo_scheduled_automations_enabled,omitempty" tier:"premium"`
	// Whether AI Governance is on for the project, sent from 19.7 by the read
	// of one project to the Developer role and above and to an auditor.
	AIGovernanceEnabled *bool `json:"ai_governance_enabled,omitempty" build:"ee"`
}

// GetInput defines parameters for retrieving a project.
type GetInput struct {
	ProjectID            toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path (e.g. 'user/repo' or 42),required"`
	Statistics           *bool                `json:"statistics,omitempty" jsonschema:"Include project statistics (commit count, storage sizes)"`
	License              *bool                `json:"license,omitempty" jsonschema:"Include license information in response"`
	WithCustomAttributes *bool                `json:"with_custom_attributes,omitempty" jsonschema:"Include custom attributes in response"`
}

// ListInput defines filters for listing projects.
type ListInput struct {
	Owned                    bool   `json:"owned,omitempty"      jsonschema:"Limit to projects explicitly owned by the current user"`
	Search                   string `json:"search,omitempty"     jsonschema:"Search query for project name"`
	Visibility               string `json:"visibility,omitempty" jsonschema:"Filter by visibility (private, internal, public)"`
	Archived                 *bool  `json:"archived,omitempty"   jsonschema:"Filter by archived status (true=only archived, false=only active)"`
	OrderBy                  string `json:"order_by,omitempty"   jsonschema:"Order by field (id, name, path, created_at, updated_at, last_activity_at, similarity, star_count, or for an administrator repository_size, storage_size, packages_size, wiki_size)"`
	Sort                     string `json:"sort,omitempty"       jsonschema:"Sort direction (asc, desc)"`
	Topic                    string `json:"topic,omitempty"      jsonschema:"Filter by topic name"`
	Simple                   bool   `json:"simple,omitempty"     jsonschema:"Return only limited fields (faster for large result sets)"`
	MinAccessLevel           int    `json:"min_access_level,omitempty" jsonschema:"Filter by minimum access level (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner)"`
	LastActivityAfter        string `json:"last_activity_after,omitempty"  jsonschema:"Return projects with last activity after date (ISO 8601 format)"`
	LastActivityBefore       string `json:"last_activity_before,omitempty" jsonschema:"Return projects with last activity before date (ISO 8601 format)"`
	Starred                  *bool  `json:"starred,omitempty"              jsonschema:"Limit to projects starred by the current user"`
	Membership               *bool  `json:"membership,omitempty"           jsonschema:"Limit to projects where current user is a member"`
	WithIssuesEnabled        *bool  `json:"with_issues_enabled,omitempty"  jsonschema:"Filter by projects with issues feature enabled"`
	WithMergeRequestsEnabled *bool  `json:"with_merge_requests_enabled,omitempty" jsonschema:"Filter by projects with merge requests enabled"`
	SearchNamespaces         *bool  `json:"search_namespaces,omitempty"    jsonschema:"Include namespace in search"`
	Statistics               *bool  `json:"statistics,omitempty"           jsonschema:"Include project statistics in response"`
	WithProgrammingLanguage  string `json:"with_programming_language,omitempty" jsonschema:"Filter by programming language name"`
	IncludePendingDelete     *bool  `json:"include_pending_delete,omitempty"    jsonschema:"Include projects that are marked/scheduled for deletion. Default false."`
	IncludeHidden            *bool  `json:"include_hidden,omitempty"            build:"ee" jsonschema:"Include hidden projects in results (administrators only). Needs GitLab Enterprise Edition"`
	IDAfter                  int64  `json:"id_after,omitempty"                  jsonschema:"Return projects with ID greater than this value"`
	IDBefore                 int64  `json:"id_before,omitempty"                 jsonschema:"Return projects with ID less than this value"`
	TopicID                  int64  `json:"topic_id,omitempty"                  jsonschema:"Return projects having the topic with this ID (admin.topic_list lists the IDs). Unlike topic, which takes names, it takes one topic"`
	UpdatedAfter             string `json:"updated_after,omitempty"             jsonschema:"Return projects last updated on or after this time (ISO 8601 format). GitLab takes it only with order_by=updated_at"`
	UpdatedBefore            string `json:"updated_before,omitempty"            jsonschema:"Return projects last updated on or before this time (ISO 8601 format). GitLab takes it only with order_by=updated_at"`
	MarkedForDeletionOn      string `json:"marked_for_deletion_on,omitempty"    jsonschema:"Return projects marked for deletion on this date (YYYY-MM-DD)"`

	// Additional filters (additive 1:1 SDK parity with ListProjectsOptions)
	Active               *bool             `json:"active,omitempty"                    jsonschema:"Limit to active (non-archived, non-pending-deletion) projects"`
	Imported             *bool             `json:"imported,omitempty"                  jsonschema:"Limit to projects imported from an external source by the current user"`
	RepositoryStorage    string            `json:"repository_storage,omitempty"         jsonschema:"Limit to projects on the given repository storage shard (admin only)"`
	WithCustomAttributes *bool             `json:"with_custom_attributes,omitempty"     jsonschema:"Include custom attributes in the response (admin only)"`
	CustomAttributes     map[string]string `json:"custom_attributes,omitempty"     jsonschema:"Filter projects by custom attribute key/value pairs (admin only). Different from with_custom_attributes, which only controls whether attributes are returned"`

	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// ListOutput holds a paginated list of projects.
//
// GitLab answers a project list with one of two entities and the caller
// chooses which: the full project by default, BasicProjectDetails when simple
// is true. Each has a field of its own here, so that a basic row never reads
// as a full one with every key the basic entity lacks set to false or zero;
// exactly one of the two is present in a response.
type ListOutput struct {
	toolutil.HintableOutput
	Projects       []Output                  `json:"projects,omitzero"`
	SimpleProjects []BasicOutput             `json:"simple_projects,omitzero"`
	Pagination     toolutil.PaginationOutput `json:"pagination"`
}

// DeleteInput defines parameters for deleting a project.
type DeleteInput struct {
	ProjectID         toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	PermanentlyRemove bool                 `json:"permanently_remove,omitempty" jsonschema:"If true, immediately and permanently delete the project bypassing delayed deletion. Requires admin permissions on some GitLab instances."`
	FullPath          string               `json:"full_path,omitempty" jsonschema:"Full path of the project to confirm permanent removal (required when permanently_remove is true)"`
}

// DeleteOutput holds the result of a project deletion request.
type DeleteOutput struct {
	toolutil.HintableOutput
	Status              string `json:"status"`
	Message             string `json:"message"`
	MarkedForDeletionOn string `json:"marked_for_deletion_on,omitempty"`
	PermanentlyRemoved  bool   `json:"permanently_removed"`
}

// RestoreInput defines parameters for restoring a project marked for deletion.
type RestoreInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path of the project marked for deletion,required"`
}

// UpdateInput defines parameters for updating project settings.
type UpdateInput struct {
	ProjectID                                 toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	Name                                      string               `json:"name,omitempty"          jsonschema:"New project name"`
	Description                               *string              `json:"description,omitempty"   jsonschema:"New description. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Visibility                                string               `json:"visibility,omitempty"    jsonschema:"Visibility level (private, internal, public)"`
	DefaultBranch                             string               `json:"default_branch,omitempty" jsonschema:"New default branch"`
	MergeMethod                               string               `json:"merge_method,omitempty"  jsonschema:"Merge method (merge, rebase_merge, ff)"`
	Topics                                    []string             `json:"topics,omitempty"        jsonschema:"Topic tags for the project. Pass [] to remove every topic. Omit the field to leave them untouched"`
	SquashOption                              string               `json:"squash_option,omitempty" jsonschema:"Squash option (never, always, default_on, default_off)"`
	AutomaticRebaseEnabled                    *bool                `json:"automatic_rebase_enabled,omitempty" jsonschema:"Rebase the source branch automatically before merge"`
	OnlyAllowMergeIfPipelineSucceeds          *bool                `json:"only_allow_merge_if_pipeline_succeeds,omitempty" jsonschema:"Only allow merge when pipeline succeeds"`
	OnlyAllowMergeIfAllDiscussionsAreResolved *bool                `json:"only_allow_merge_if_all_discussions_are_resolved,omitempty" jsonschema:"Only allow merge when all discussions are resolved"`
	IssuesEnabled                             *bool                `json:"issues_enabled,omitempty"           jsonschema:"Enable issues feature (deprecated: use issues_access_level)"`
	MergeRequestsEnabled                      *bool                `json:"merge_requests_enabled,omitempty"   jsonschema:"Enable merge requests feature (deprecated: use merge_requests_access_level)"`
	WikiEnabled                               *bool                `json:"wiki_enabled,omitempty"             jsonschema:"Enable wiki feature (deprecated: use wiki_access_level)"`
	JobsEnabled                               *bool                `json:"jobs_enabled,omitempty"             jsonschema:"Enable CI/CD jobs (deprecated: use builds_access_level)"`
	LFSEnabled                                *bool                `json:"lfs_enabled,omitempty"              jsonschema:"Enable Git LFS"`
	RequestAccessEnabled                      *bool                `json:"request_access_enabled,omitempty"   jsonschema:"Allow users to request access"`
	SharedRunnersEnabled                      *bool                `json:"shared_runners_enabled,omitempty"   jsonschema:"Enable shared runners"`
	PublicBuilds                              *bool                `json:"public_builds,omitempty"            jsonschema:"Enable public access to pipelines (deprecated: use public_jobs)"`
	PackagesEnabled                           *bool                `json:"packages_enabled,omitempty"         jsonschema:"Enable packages feature (deprecated: use package_registry_access_level)"`
	PackageRegistryAccessLevel                string               `json:"package_registry_access_level,omitempty" jsonschema:"Package registry access level. public lets anyone pull a package, whatever the project's visibility"`
	PagesAccessLevel                          string               `json:"pages_access_level,omitempty"       jsonschema:"Pages access level. public shows the site to anyone, whatever the project's visibility"`
	ContainerRegistryAccessLevel              string               `json:"container_registry_access_level,omitempty" jsonschema:"Container registry access level"`
	SnippetsAccessLevel                       string               `json:"snippets_access_level,omitempty"    jsonschema:"Snippets access level"`
	CIConfigPath                              *string              `json:"ci_config_path,omitempty"           jsonschema:"Custom CI/CD configuration file path. Pass an empty string to go back to the default .gitlab-ci.yml. Omit the field to leave it untouched"`
	AllowMergeOnSkippedPipeline               *bool                `json:"allow_merge_on_skipped_pipeline,omitempty" jsonschema:"Allow merge when pipeline is skipped"`
	RemoveSourceBranchAfterMerge              *bool                `json:"remove_source_branch_after_merge,omitempty" jsonschema:"Remove source branch after merge by default"`
	AutocloseReferencedIssues                 *bool                `json:"autoclose_referenced_issues,omitempty" jsonschema:"Auto-close referenced issues on merge"`
	MergeCommitTemplate                       *string              `json:"merge_commit_template,omitempty"    jsonschema:"Template for merge commit messages. Pass an empty string to go back to the default template. Omit the field to leave it untouched"`
	SquashCommitTemplate                      *string              `json:"squash_commit_template,omitempty"   jsonschema:"Template for squash commit messages. Pass an empty string to go back to the default template. Omit the field to leave it untouched"`
	MRDefaultTitleTemplate                    *string              `json:"mr_default_title_template,omitempty" jsonschema:"Template for default merge request titles. Pass an empty string to go back to the default template. Omit the field to leave it untouched"`
	MergePipelinesEnabled                     *bool                `json:"merge_pipelines_enabled,omitempty"  build:"registration" jsonschema:"Enable merged results pipelines. Needs Premium or Ultimate, or a self-managed Enterprise Edition on Free with registration features turned on: anywhere else GitLab ignores it"`
	MergeTrainsEnabled                        *bool                `json:"merge_trains_enabled,omitempty"     tier:"premium" jsonschema:"Enable merge trains. Needs merged results pipelines, which merge_pipelines_enabled turns on"`
	ProtectMergeRequestPipelines              *bool                `json:"protect_merge_request_pipelines,omitempty" jsonschema:"Prevent merge request pipeline settings from being modified by users with lower permissions"`
	ResolveOutdatedDiffDiscussions            *bool                `json:"resolve_outdated_diff_discussions,omitempty" jsonschema:"Auto-resolve outdated diff discussions"`
	ApprovalsBeforeMerge                      *int64               `json:"approvals_before_merge,omitempty"   tier:"premium" jsonschema:"Number of approvals required before merge. Pass 0 to require none. Omit the field to leave it untouched"`
	MergeRequestTitleRegex                    *string              `json:"merge_request_title_regex,omitempty" tier:"premium" jsonschema:"Regex that MR titles must match. Pass an empty string to remove it. Omit the field to leave it untouched"`
	MergeRequestTitleRegexDescription         *string              `json:"merge_request_title_regex_description,omitempty" tier:"premium" jsonschema:"Human-readable description for the MR title regex. Pass an empty string to remove it. Omit the field to leave it untouched"`
	ReviewerAssignmentStrategy                string               `json:"reviewer_assignment_strategy,omitempty" tier:"premium" jsonschema:"Strategy used to automatically assign reviewers to merge requests: disabled or code_owners. The former dap_powered value was removed in GitLab 19.4 and only appears in responses of projects configured before then"`

	// Basic metadata (additive 1:1 SDK parity)
	Path              string   `json:"path,omitempty" jsonschema:"New project path slug"`
	ImportURL         string   `json:"import_url,omitempty" build:"registration" jsonschema:"URL to import/mirror repository from. Needs what mirror needs" secret:"url"`
	RepositoryStorage string   `json:"repository_storage,omitempty" jsonschema:"Repository storage shard name (admin only)"`
	TagList           []string `json:"tag_list,omitempty" jsonschema:"Project tags (deprecated: use topics). Pass [] to remove every tag. Omit the field to leave them untouched"`

	// Merge settings (additive)
	OnlyAllowMergeIfAllStatusChecksPassed *bool   `json:"only_allow_merge_if_all_status_checks_passed,omitempty" tier:"ultimate" jsonschema:"Only allow merge when all external status checks pass"`
	AllowPipelineTriggerApproveDeployment *bool   `json:"allow_pipeline_trigger_approve_deployment,omitempty" tier:"premium" jsonschema:"Allow pipeline triggerer to approve deployment"`
	PreventMergeWithoutJiraIssue          *bool   `json:"prevent_merge_without_jira_issue,omitempty" tier:"ultimate" jsonschema:"Require an associated Jira issue before merge"`
	MergeRequestDefaultTargetSelf         *bool   `json:"mr_default_target_self,omitempty" jsonschema:"Default merge request target to the project itself (for forks)"`
	MergeTrainsSkipTrainAllowed           *bool   `json:"merge_trains_skip_train_allowed,omitempty" tier:"premium" jsonschema:"Allow skipping the merge train"`
	MergeTrainEnforcement                 string  `json:"merge_train_enforcement,omitempty" tier:"premium" jsonschema:"Who may merge a merge request around the merge train: allow_bypass, enforce_for_all_users or enforce_with_owner_override. It has no effect unless merge trains are enabled"`
	MaxPipelinesPerMergeTrain             *int64  `json:"max_pipelines_per_merge_train,omitempty" tier:"premium" jsonschema:"Maximum number of pipelines a merge train runs in parallel, 1 or more. The limit of the instance's plan applies where it is lower. Pass 0 to go back to the plan's limit. Omit the field to leave it untouched"`
	PrintingMergeRequestLinkEnabled       *bool   `json:"printing_merge_request_link_enabled,omitempty" jsonschema:"Show the create-merge-request link after pushing"`
	SuggestionCommitMessage               *string `json:"suggestion_commit_message,omitempty" jsonschema:"Default commit message for suggestions. Pass an empty string to go back to the default message. Omit the field to leave it untouched"`
	IssueBranchTemplate                   *string `json:"issue_branch_template,omitempty" jsonschema:"Template for branch names created from issues. Pass an empty string to go back to the default template. Omit the field to leave it untouched"`
	IssuesTemplate                        *string `json:"issues_template,omitempty" tier:"premium" jsonschema:"Default issue description template. Pass an empty string to remove it. Omit the field to leave it untouched"`
	MergeRequestsTemplate                 *string `json:"merge_requests_template,omitempty" tier:"premium" jsonschema:"Default merge request description template. Pass an empty string to remove it. Omit the field to leave it untouched"`

	// Feature toggles (additive)
	SnippetsEnabled          *bool  `json:"snippets_enabled,omitempty" jsonschema:"Enable snippets feature (deprecated: use snippets_access_level)"`
	ContainerRegistryEnabled *bool  `json:"container_registry_enabled,omitempty" jsonschema:"Enable container registry (deprecated: use container_registry_access_level)"`
	ServiceDeskEnabled       *bool  `json:"service_desk_enabled,omitempty" jsonschema:"Enable Service Desk"`
	EmailsEnabled            *bool  `json:"emails_enabled,omitempty" jsonschema:"Enable email notifications"`
	EmailsDisabled           *bool  `json:"emails_disabled,omitempty" jsonschema:"Disable email notifications (deprecated: use emails_enabled)"`
	ShowDefaultAwardEmojis   *bool  `json:"show_default_award_emojis,omitempty" jsonschema:"Show default award emojis on issues/MRs"`
	GroupRunnersEnabled      *bool  `json:"group_runners_enabled,omitempty" jsonschema:"Enable group runners"`
	KeepLatestArtifact       *bool  `json:"keep_latest_artifact,omitempty" jsonschema:"Keep the latest artifact for each pipeline"`
	BuildTimeout             *int64 `json:"build_timeout,omitempty" jsonschema:"Build timeout in seconds. GitLab accepts 10 minutes to one month"`
	MaxArtifactsSize         *int64 `json:"max_artifacts_size,omitempty" jsonschema:"Maximum artifacts size in MB. Pass 0 to go back to the instance's limit. Omit the field to leave it untouched"`

	// Auto DevOps (additive)
	AutoDevopsEnabled        *bool  `json:"auto_devops_enabled,omitempty" jsonschema:"Enable Auto DevOps for the project"`
	AutoDevopsDeployStrategy string `json:"auto_devops_deploy_strategy,omitempty" jsonschema:"Auto DevOps deploy strategy (continuous, manual, timed_incremental)"`
	AutoDuoCodeReviewEnabled *bool  `json:"auto_duo_code_review_enabled,omitempty" build:"ee" jsonschema:"Enable automatic GitLab Duo code review. GitLab keeps it only where Duo code review is available to the project: on Premium or Ultimate with GitLab Duo, or on GitLab.com for a Free group with GitLab Credits. Elsewhere it is dropped"`

	// GitLab Duo security workflows (additive), which GitLab keeps only where
	// the instance's license carries ai_features and drops elsewhere.
	DuoSastFPDetectionEnabled   *bool `json:"duo_sast_fp_detection_enabled,omitempty"   tier:"ultimate" jsonschema:"Enable GitLab Duo SAST false positive detection for this project. GitLab keeps it only where the license includes GitLab Duo AI features, and drops it elsewhere"`
	DuoSastVRWorkflowEnabled    *bool `json:"duo_sast_vr_workflow_enabled,omitempty"    tier:"ultimate" jsonschema:"Enable the GitLab Duo SAST vulnerability resolution workflow for this project. GitLab keeps it only where the license includes GitLab Duo AI features, and drops it elsewhere"`
	DuoSecretDetectionFPEnabled *bool `json:"duo_secret_detection_fp_enabled,omitempty" tier:"ultimate" jsonschema:"Enable GitLab Duo secret detection false positive detection for this project. GitLab keeps it only where the license includes GitLab Duo AI features and the duo_secret_detection_false_positive feature flag is on, and drops it elsewhere"`

	// GitLab Duo flows and Code Review Flow settings (additive). GitLab keeps
	// the first only where the license carries ai_workflows, and the review
	// ones only while the conditions their descriptions state hold
	// (ee/lib/ee/api/helpers/projects_helpers.rb), dropping each elsewhere.
	DuoRemoteFlowsEnabled         *bool  `json:"duo_remote_flows_enabled,omitempty"          tier:"premium" jsonschema:"Let GitLab Duo flows run in the project's CI/CD. GitLab drops it where the instance has no GitLab Duo flows"`
	DuoCodeReviewDecisionsEnabled *bool  `json:"duo_code_review_decisions_enabled,omitempty" build:"ee" jsonschema:"Let GitLab Duo approve merge requests and request changes on them. Beta: GitLab drops it unless the project has GitLab Duo code review (Premium or Ultimate with GitLab Duo, or a Free group on GitLab.com with GitLab Credits) and its top-level group has beta flows turned on"`
	DuoCodeReviewLevelAllowed     *bool  `json:"duo_code_review_level_allowed,omitempty"     build:"ee" jsonschema:"Allow Standard reviews, deeper than Lite ones. Beta, from GitLab 19.7: GitLab drops it unless the project's top-level group has beta flows turned on"`
	DuoCodeReviewDefaultLevel     string `json:"duo_code_review_default_level,omitempty"     build:"ee" jsonschema:"Review level used when none is asked for: lite or standard. GitLab saves standard as lite while duo_code_review_level_allowed is false. Beta, as that one"`

	// CI/CD settings (additive)
	BuildGitStrategy           string `json:"build_git_strategy,omitempty" jsonschema:"Git strategy for builds (fetch, clone)"`
	AutoCancelPendingPipelines string `json:"auto_cancel_pending_pipelines,omitempty" jsonschema:"Auto-cancel pending pipelines (enabled, disabled)"`
	CICDCatalogEnabled         *bool  `json:"cicd_catalog_enabled,omitempty" jsonschema:"Publish the project as a CI/CD catalog resource"`
	CIDefaultGitDepth          *int64 `json:"ci_default_git_depth,omitempty" jsonschema:"Default Git clone depth for CI/CD, 0 to 1000. Pass 0 to fetch the whole history. Omit the field to leave it untouched"`
	CIDeletePipelinesInSeconds *int64 `json:"ci_delete_pipelines_in_seconds,omitempty" jsonschema:"Auto-delete pipelines older than this many seconds, at least a day. Pass 0 to stop deleting them. Omit the field to leave it untouched"`
	CIDisplayPipelineVariables *bool  `json:"ci_display_pipeline_variables,omitempty" jsonschema:"Display pipeline variables in the UI"`
	// CIAllowForkPipelinesToRunInParentProject opens the project's CI/CD to a
	// fork's code, so its description says what that exposes.
	CIAllowForkPipelinesToRunInParentProject *bool    `json:"ci_allow_fork_pipelines_to_run_in_parent_project,omitempty" jsonschema:"Let a member run the pipeline of a merge request from a fork in this project, with this project's CI/CD variables and runners. That runs the fork's code here, so turn it on only where whoever starts such a pipeline reads the changes first"`
	CISkipBranchPipelinesForMRs              *bool    `json:"ci_skip_branch_pipelines_for_mrs,omitempty" jsonschema:"Skip the branch pipeline of a branch with an open merge request and run only the merge request pipeline. From GitLab 19.4. An older instance ignores it beside other fields, and refuses an update that sends nothing else"`
	CIForwardDeploymentEnabled               *bool    `json:"ci_forward_deployment_enabled,omitempty" jsonschema:"Enable CI/CD forward deployment (skip outdated jobs)"`
	CIForwardDeploymentRollbackAllowed       *bool    `json:"ci_forward_deployment_rollback_allowed,omitempty" jsonschema:"Allow job retries even for outdated deployment jobs"`
	CIPushRepositoryForJobTokenAllowed       *bool    `json:"ci_push_repository_for_job_token_allowed,omitempty" jsonschema:"Allow CI job tokens to push to the repository"`
	CIIDTokenSubClaimComponents              []string `json:"ci_id_token_sub_claim_components,omitempty" jsonschema:"Components used to build the CI ID token sub claim"`
	CISeparatedCaches                        *bool    `json:"ci_separated_caches,omitempty" jsonschema:"Use separate caches for protected branches"`
	CIRestrictPipelineCancellationRole       string   `json:"ci_restrict_pipeline_cancellation_role,omitempty" tier:"premium" jsonschema:"Role required to cancel pipelines/jobs (developer, maintainer, no_one)"`
	CIPipelineVariablesMinimumOverrideRole   string   `json:"ci_pipeline_variables_minimum_override_role,omitempty" jsonschema:"Minimum role allowed to override pipeline variables (developer, maintainer, owner, no_one_allowed)"`
	RestrictUserDefinedVariables             *bool    `json:"restrict_user_defined_variables,omitempty" jsonschema:"Restrict user-defined pipeline variables (deprecated: use ci_pipeline_variables_minimum_override_role)"`
	ResourceGroupDefaultProcessMode          string   `json:"resource_group_default_process_mode,omitempty" jsonschema:"Default resource group process mode (unordered, oldest_first, newest_first)"`
	PublicJobs                               *bool    `json:"public_jobs,omitempty" jsonschema:"Enable public access to pipelines"`

	// Mirroring (additive)
	Mirror                           *bool   `json:"mirror,omitempty" build:"registration" jsonschema:"Enable pull mirroring from import_url. Needs Premium or Ultimate, or a self-managed Enterprise Edition on Free with registration features turned on: anywhere else GitLab ignores it, as it does every other mirror param. Deprecated by GitLab on this route: configure the pull mirror with project.pull_mirror_configure instead"`
	MirrorTriggerBuilds              *bool   `json:"mirror_trigger_builds,omitempty" build:"registration" jsonschema:"Trigger pipelines for mirror updates. Needs what mirror needs. Deprecated by GitLab on this route: use project.pull_mirror_configure instead"`
	MirrorBranchRegex                *string `json:"mirror_branch_regex,omitempty" build:"registration" jsonschema:"Only mirror branches matching this regex. Needs what mirror needs. Pass an empty string to remove it, so every branch is mirrored. GitLab before 19.6 refuses an update carrying this field alone, so send it beside another setting. Omit the field to leave it untouched. Deprecated by GitLab on this route: use project.pull_mirror_configure instead"`
	MirrorOverwritesDivergedBranches *bool   `json:"mirror_overwrites_diverged_branches,omitempty" build:"registration" jsonschema:"Replace each diverged branch the mirror pulls with the source's version on every sync, discarding this project's own commits on it. Needs what mirror needs. Without it GitLab stops updating a diverged branch instead. Setting it true, also while turning the mirror off, needs the user's approval: confirm=true once they approve, or an elicitation prompt. Clearing it never does. Deprecated by GitLab on this route: use project.pull_mirror_configure instead"`
	MirrorUserID                     *int64  `json:"mirror_user_id,omitempty" build:"registration" jsonschema:"User ID used to run mirror updates (admin only). Needs what mirror needs. Deprecated by GitLab on this route, but project.pull_mirror_configure always runs the mirror as the caller, so this param is the only way to run it as another user"`
	OnlyMirrorProtectedBranches      *bool   `json:"only_mirror_protected_branches,omitempty" build:"registration" jsonschema:"Only mirror protected branches. Needs what mirror needs. Deprecated by GitLab on this route: use project.pull_mirror_configure instead"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead. It answers only
	// the pull-mirror question, so it needs what the mirror params need.
	Confirm bool `json:"confirm,omitempty" build:"registration" jsonschema:"Confirms arming mirror_overwrites_diverged_branches, which discards local commits on each diverged branch the mirror pulls. Pass true only after the user approves that. Only required when this call sets it true, also while turning the mirror off, or when it enables, re-aims or changes the branch filter of a mirror that is on and has it, or one whose settings cannot be read. A change of the filter asks even when it narrows, unless the mirror already pulls every branch. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`

	// Container registry cleanup (additive)
	ContainerExpirationPolicyAttributes *ContainerExpirationPolicyInput `json:"container_expiration_policy_attributes,omitempty" jsonschema:"Container registry cleanup policy attributes"`

	// Compliance and security (additive)
	EnforceAuthChecksOnUploads               *bool   `json:"enforce_auth_checks_on_uploads,omitempty" jsonschema:"Enforce authorization checks on uploads"`
	ExternalAuthorizationClassificationLabel *string `json:"external_authorization_classification_label,omitempty" tier:"premium" jsonschema:"External authorization classification label. Pass an empty string to remove it. Omit the field to leave it untouched"`
	WarnAboutPotentiallyUnwantedCharacters   *bool   `json:"warn_about_potentially_unwanted_characters,omitempty" jsonschema:"Warn about potentially unwanted characters in the project, such as invisible or bidirectional ones"`
	WebBasedCommitSigningEnabled             *bool   `json:"web_based_commit_signing_enabled,omitempty" build:"gitlab.com" jsonschema:"Sign the commits made in the GitLab UI. GitLab.com only: GitLab drops it elsewhere, and where the project's group already turns it on"`
	SPPRepositoryPipelineAccess              *bool   `json:"spp_repository_pipeline_access,omitempty" tier:"ultimate" jsonschema:"Let the pipelines of the projects a security policy project governs read its policy configuration without a membership"`

	// Access control (additive)
	IssuesAccessLevel                string `json:"issues_access_level,omitempty" jsonschema:"Issues access level"`
	MergeRequestsAccessLevel         string `json:"merge_requests_access_level,omitempty" jsonschema:"Merge requests access level"`
	WikiAccessLevel                  string `json:"wiki_access_level,omitempty" jsonschema:"Wiki access level"`
	BuildsAccessLevel                string `json:"builds_access_level,omitempty" jsonschema:"CI/CD builds access level"`
	RepositoryAccessLevel            string `json:"repository_access_level,omitempty" jsonschema:"Repository access level"`
	ForkingAccessLevel               string `json:"forking_access_level,omitempty" jsonschema:"Forking access level"`
	AnalyticsAccessLevel             string `json:"analytics_access_level,omitempty" jsonschema:"Analytics access level"`
	ReleasesAccessLevel              string `json:"releases_access_level,omitempty" jsonschema:"Releases access level"`
	EnvironmentsAccessLevel          string `json:"environments_access_level,omitempty" jsonschema:"Environments access level"`
	FeatureFlagsAccessLevel          string `json:"feature_flags_access_level,omitempty" jsonschema:"Feature flags access level"`
	InfrastructureAccessLevel        string `json:"infrastructure_access_level,omitempty" jsonschema:"Infrastructure access level"`
	MonitorAccessLevel               string `json:"monitor_access_level,omitempty" jsonschema:"Monitor access level"`
	RequirementsAccessLevel          string `json:"requirements_access_level,omitempty" tier:"ultimate" jsonschema:"Requirements access level"`
	SecurityAndComplianceAccessLevel string `json:"security_and_compliance_access_level,omitempty" jsonschema:"Security and compliance access level"`
	ModelExperimentsAccessLevel      string `json:"model_experiments_access_level,omitempty" jsonschema:"Model experiments access level"`
	ModelRegistryAccessLevel         string `json:"model_registry_access_level,omitempty" jsonschema:"Model registry access level"`
	FeatureFlagsMinimumRole          string `json:"feature_flags_minimum_role,omitempty" jsonschema:"Minimum role required to create, update, toggle and delete the project's feature flags: no_one_allowed, developer, maintainer or owner. GitLab saves it but enforces it only while its feature_flag_management_permissions flag is enabled, which it is not by default. Changing it away from owner or no_one_allowed needs the Owner role. From GitLab 19.4. An older instance ignores it beside other fields, and refuses an update that sends nothing else"`

	// RemoveAvatar sends avatar as an empty value, which PUT /projects/:id
	// maps to CarrierWave's remove_avatar (lib/api/projects.rb). A new
	// image goes through project.upload_avatar.
	RemoveAvatar bool `json:"remove_avatar,omitempty" jsonschema:"Remove the project's avatar. To replace it instead, use project.upload_avatar"`

	UpdateSettingsInput
}

// projectOutput finishes a handler that answers with one project: it reads the
// keys client-go does not model off the captured answer and pairs them with
// what the SDK decoded.
func projectOutput(op string, p *gl.Project, captured *gitlabclient.ResponseCapture) (Output, error) {
	extra, err := toolutil.CapturedProject(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	return ToOutput(p, extra), nil
}

// projectListOutput finishes a handler that answers with a page of projects,
// one extra per project in order.
func projectListOutput(op string, list []*gl.Project, captured *gitlabclient.ResponseCapture) ([]Output, error) {
	extras, err := toolutil.CapturedProjects(captured, len(list))
	if err != nil {
		return nil, toolutil.WrapErr(op, err)
	}
	out := make([]Output, len(list))
	for i, p := range list {
		out[i] = ToOutput(p, extras[i])
	}
	return out, nil
}

// projectRows finishes a handler that answers with a page of projects in the
// entity the caller asked for: BasicProjectDetails when simple was set, which
// carries every key client-go models and so needs nothing from the capture,
// and the full project otherwise. Exactly one of the two slices is non-nil.
func projectRows(op string, simple bool, list []*gl.Project, captured *gitlabclient.ResponseCapture) ([]Output, []BasicOutput, error) {
	if simple {
		basic := make([]BasicOutput, len(list))
		for i, p := range list {
			basic[i] = ToBasicOutput(p)
		}
		return nil, basic, nil
	}
	full, err := projectListOutput(op, list, captured)
	return full, nil, err
}

// ToBasicOutput converts a project the way API::Entities::BasicProjectDetails
// renders it. A route that sends the basic entity calls this directly, and
// [ToOutput] fills the embedded half of the full project with it.
func ToBasicOutput(p *gl.Project) BasicOutput {
	out := BasicOutput{
		ID:                p.ID,
		Name:              p.Name,
		Path:              p.Path,
		PathWithNamespace: p.PathWithNamespace,
		NameWithNamespace: p.NameWithNamespace,
		Description:       p.Description,
		Visibility:        string(p.Visibility),
		DefaultBranch:     p.DefaultBranch,
		WebURL:            p.WebURL,
		HTTPURLToRepo:     p.HTTPURLToRepo,
		SSHURLToRepo:      p.SSHURLToRepo,
		ReadmeURL:         p.ReadmeURL,
		AvatarURL:         p.AvatarURL,
		LicenseURL:        p.LicenseURL,
		Topics:            p.Topics,
		TagList:           p.TagList, //nolint:staticcheck // 1:1 SDK parity; deprecated, surfaced additively.
		ForksCount:        p.ForksCount,
		StarCount:         p.StarCount,
		RepositoryStorage: p.RepositoryStorage,
		Namespace:         namespaceOutput(p.Namespace),
		License:           licenseOutput(p.License),
		CustomAttributes:  customAttributesOutput(p.CustomAttributes),
	}
	if out.Topics == nil {
		out.Topics = []string{}
	}
	if p.CreatedAt != nil {
		out.CreatedAt = p.CreatedAt.Format(time.RFC3339)
	}
	if p.LastActivityAt != nil {
		out.LastActivityAt = p.LastActivityAt.Format(time.RFC3339)
	}
	return out
}

// ToOutput converts a GitLab API [gl.Project] the way API::Entities::Project
// renders it: everything [ToBasicOutput] carries, every other SDK field with
// full nested objects on their canonical keys (owner, permissions,
// forked_from_project, _links, statistics, shared_with_groups,
// container_expiration_policy), and the keys of [toolutil.ProjectExtra],
// which client-go does not model or cannot tell absent from zero, read from
// the captured response.
func ToOutput(p *gl.Project, extra toolutil.ProjectExtra) Output {
	out := Output{
		BasicOutput:                      ToBasicOutput(p),
		Archived:                         p.Archived,
		EmptyRepo:                        p.EmptyRepo,
		OpenIssuesCount:                  p.OpenIssuesCount,
		MergeMethod:                      string(p.MergeMethod),
		SquashOption:                     string(p.SquashOption),
		AutomaticRebaseEnabled:           extra.AutomaticRebaseEnabled,
		OnlyAllowMergeIfPipelineSucceeds: p.OnlyAllowMergeIfPipelineSucceeds,
		OnlyAllowMergeIfAllDiscussionsAreResolved: p.OnlyAllowMergeIfAllDiscussionsAreResolved,
		RemoveSourceBranchAfterMerge:              p.RemoveSourceBranchAfterMerge,
		CreatorID:                                 p.CreatorID,
		RequestAccessEnabled:                      p.RequestAccessEnabled,
		LFSEnabled:                                p.LFSEnabled,
		CIConfigPath:                              p.CIConfigPath,
		AllowMergeOnSkippedPipeline:               p.AllowMergeOnSkippedPipeline,
		MergePipelinesEnabled:                     extra.MergePipelinesEnabled,
		MergeTrainsEnabled:                        extra.MergeTrainsEnabled,
		ProtectMergeRequestPipelines:              extra.ProtectMergeRequestPipelines,
		MergeCommitTemplate:                       p.MergeCommitTemplate,
		SquashCommitTemplate:                      p.SquashCommitTemplate,
		MRDefaultTitleTemplate:                    p.MRDefaultTitleTemplate,
		AutocloseReferencedIssues:                 p.AutocloseReferencedIssues,
		ResolveOutdatedDiffDiscussions:            p.ResolveOutdatedDiffDiscussions,
		SharedRunnersEnabled:                      p.SharedRunnersEnabled,
		PackageRegistryAccessLevel:                string(p.PackageRegistryAccessLevel),
		BuildTimeout:                              p.BuildTimeout,
		SuggestionCommitMessage:                   p.SuggestionCommitMessage,
		ComplianceFrameworks:                      p.ComplianceFrameworks,
		ImportURL:                                 p.ImportURL,
		MergeRequestTitleRegex:                    p.MergeRequestTitleRegex,
		MergeRequestTitleRegexDescription:         p.MergeRequestTitleRegexDescription,
		ReviewerAssignmentStrategy:                string(p.ReviewerAssignmentStrategy),

		ContainerRegistryAccessLevel:     string(p.ContainerRegistryAccessLevel),
		IssuesAccessLevel:                string(p.IssuesAccessLevel),
		ReleasesAccessLevel:              string(p.ReleasesAccessLevel),
		RepositoryAccessLevel:            string(p.RepositoryAccessLevel),
		MergeRequestsAccessLevel:         string(p.MergeRequestsAccessLevel),
		ForkingAccessLevel:               string(p.ForkingAccessLevel),
		WikiAccessLevel:                  string(p.WikiAccessLevel),
		BuildsAccessLevel:                string(p.BuildsAccessLevel),
		SnippetsAccessLevel:              string(p.SnippetsAccessLevel),
		PagesAccessLevel:                 string(p.PagesAccessLevel),
		AnalyticsAccessLevel:             string(p.AnalyticsAccessLevel),
		EnvironmentsAccessLevel:          string(p.EnvironmentsAccessLevel),
		FeatureFlagsAccessLevel:          string(p.FeatureFlagsAccessLevel),
		InfrastructureAccessLevel:        string(p.InfrastructureAccessLevel),
		MonitorAccessLevel:               string(p.MonitorAccessLevel),
		RequirementsAccessLevel:          string(p.RequirementsAccessLevel),
		SecurityAndComplianceAccessLevel: string(p.SecurityAndComplianceAccessLevel),
		ModelExperimentsAccessLevel:      string(p.ModelExperimentsAccessLevel),
		ModelRegistryAccessLevel:         string(p.ModelRegistryAccessLevel),

		CIDisplayPipelineVariables:               extra.CIDisplayPipelineVariables,
		AllowPipelineTriggerApproveDeployment:    extra.AllowPipelineTriggerApproveDeployment,
		PreventMergeWithoutJiraIssue:             extra.PreventMergeWithoutJiraIssue,
		PrintingMergeRequestLinkEnabled:          p.PrintingMergeRequestLinkEnabled,
		CICDCatalogEnabled:                       extra.CICDCatalogEnabled,
		CIDefaultGitDepth:                        p.CIDefaultGitDepth,
		CIDeletePipelinesInSeconds:               p.CIDeletePipelinesInSeconds,
		CIForwardDeploymentEnabled:               extra.CIForwardDeploymentEnabled,
		CIForwardDeploymentRollbackAllowed:       extra.CIForwardDeploymentRollbackAllowed,
		CIPushRepositoryForJobTokenAllowed:       extra.CIPushRepositoryForJobTokenAllowed,
		CIIDTokenSubClaimComponents:              p.CIIdTokenSubClaimComponents,
		CISeparatedCaches:                        extra.CISeparatedCaches,
		CIJobTokenScopeEnabled:                   extra.CIJobTokenScopeEnabled,
		CIAllowForkPipelinesToRunInParentProject: extra.CIAllowForkPipelinesToRunInParentProject,
		CIRestrictPipelineCancellationRole:       string(p.CIRestrictPipelineCancellationRole),
		CIPipelineVariablesMinimumOverrideRole:   p.CIPipelineVariablesMinimumOverrideRole,
		BuildGitStrategy:                         p.BuildGitStrategy,
		AutoCancelPendingPipelines:               p.AutoCancelPendingPipelines,
		AutoDevopsDeployStrategy:                 p.AutoDevopsDeployStrategy,
		AutoDevopsEnabled:                        extra.AutoDevopsEnabled,
		KeepLatestArtifact:                       extra.KeepLatestArtifact,
		MergeTrainsSkipTrainAllowed:              extra.MergeTrainsSkipTrainAllowed,
		PublicJobs:                               p.PublicJobs,
		MaxArtifactsSize:                         p.MaxArtifactsSize,

		Mirror:                           extra.Mirror,
		MirrorUserID:                     p.MirrorUserID,
		MirrorTriggerBuilds:              extra.MirrorTriggerBuilds,
		OnlyMirrorProtectedBranches:      extra.OnlyMirrorProtectedBranches,
		MirrorOverwritesDivergedBranches: extra.MirrorOverwritesDivergedBranches,

		ImportType:   p.ImportType,
		ImportStatus: p.ImportStatus,
		ImportError:  p.ImportError,

		ContainerRegistryImagePrefix: p.ContainerRegistryImagePrefix,

		SecurityAndComplianceEnabled:     extra.SecurityAndComplianceEnabled,
		EnforceAuthChecksOnUploads:       p.EnforceAuthChecksOnUploads,
		PreReceiveSecretDetectionEnabled: extra.PreReceiveSecretDetectionEnabled,
		AutoDuoCodeReviewEnabled:         extra.AutoDuoCodeReviewEnabled,

		ServiceDeskEnabled: p.ServiceDeskEnabled,
		ServiceDeskAddress: p.ServiceDeskAddress,

		IssuesTemplate:                           p.IssuesTemplate,
		MergeRequestsTemplate:                    p.MergeRequestsTemplate,
		IssueBranchTemplate:                      p.IssueBranchTemplate,
		ExternalAuthorizationClassificationLabel: p.ExternalAuthorizationClassificationLabel,
		RequirementsEnabled:                      extra.RequirementsEnabled,
		EmailsEnabled:                            p.EmailsEnabled,
		GroupRunnersEnabled:                      extra.GroupRunnersEnabled,
		ResourceGroupDefaultProcessMode:          string(p.ResourceGroupDefaultProcessMode),
		RunnerTokenExpirationInterval:            p.RunnerTokenExpirationInterval,
		RunnersToken:                             p.RunnersToken,
		CanCreateMergeRequestIn:                  p.CanCreateMergeRequestIn,
		MergeRequestDefaultTargetSelf:            extra.MergeRequestDefaultTargetSelf,

		Owner:                     ownerOutput(p.Owner),
		Permissions:               permissionsOutput(p.Permissions),
		ForkedFromProject:         forkParentOutput(p.ForkedFromProject),
		Links:                     linksOutput(p.Links),
		Statistics:                statisticsOutput(p.Statistics),
		SharedWithGroups:          sharedWithGroupsOutput(p.SharedWithGroups),
		ContainerExpirationPolicy: containerExpirationPolicyOutput(p.ContainerExpirationPolicy),

		IssuesEnabled:                accessLevelEnabled(p.IssuesAccessLevel),
		MergeRequestsEnabled:         accessLevelEnabled(p.MergeRequestsAccessLevel),
		WikiEnabled:                  accessLevelEnabled(p.WikiAccessLevel),
		JobsEnabled:                  accessLevelEnabled(p.BuildsAccessLevel),
		ContainerRegistryEnabled:     accessLevelEnabled(p.ContainerRegistryAccessLevel),
		SnippetsEnabled:              accessLevelEnabled(p.SnippetsAccessLevel),
		PackagesEnabled:              p.PackagesEnabled,      //nolint:staticcheck // SA1019: deprecated in client-go, still sent by GitLab, mirrored for 1:1 fidelity; prefer package_registry_access_level.
		ApprovalsBeforeMerge:         p.ApprovalsBeforeMerge, //nolint:staticcheck // SA1019: deprecated in client-go, still sent by GitLab, mirrored for 1:1 fidelity; the replacement is the Merge Request Approvals API, not a field.
		RestrictUserDefinedVariables: extra.RestrictUserDefinedVariables,
		EmailsDisabled:               p.EmailsDisabled, //nolint:staticcheck // 1:1 SDK parity; deprecated, surfaced additively.

		DescriptionHTML:                        extra.DescriptionHTML,
		RepositoryObjectFormat:                 extra.RepositoryObjectFormat,
		ShowDiffPreviewInEmail:                 extra.ShowDiffPreviewInEmail,
		WarnAboutPotentiallyUnwantedCharacters: extra.WarnAboutPotentiallyUnwantedCharacters,
		SecretPushProtectionEnabled:            extra.SecretPushProtectionEnabled,
		WebBasedCommitSigningEnabled:           extra.WebBasedCommitSigningEnabled,
		MergeTrainEnforcement:                  mergeTrainEnforcement(p.MergeTrainEnforcement),
		MaxPipelinesPerMergeTrain:              extra.MaxPipelinesPerMergeTrain,
		DuoRemoteFlowsEnabled:                  extra.DuoRemoteFlowsEnabled,
		DuoFoundationalFlowsEnabled:            extra.DuoFoundationalFlowsEnabled,
		OnlyAllowMergeIfAllStatusChecksPassed:  extra.OnlyAllowMergeIfAllStatusChecksPassed,
		DuoSastFPDetectionEnabled:              extra.DuoSastFPDetectionEnabled,
		DuoSastVRWorkflowEnabled:               extra.DuoSastVRWorkflowEnabled,
		DuoSecretDetectionFPEnabled:            extra.DuoSecretDetectionFPEnabled,
		DuoDependencyBumpBreakingChanges:       extra.DuoDependencyBumpBreakingChanges,
		SecurityPolicyPipelineMustSucceed:      extra.SecurityPolicyPipelineMustSucceed,
		SPPRepositoryPipelineAccess:            extra.SPPRepositoryPipelineAccess,
		CISkipBranchPipelinesForMRs:            extra.CISkipBranchPipelinesForMRs,
		DuoCodeReviewDecisionsEnabled:          extra.DuoCodeReviewDecisionsEnabled,
		DuoCodeReviewLevelAllowed:              extra.DuoCodeReviewLevelAllowed,
		DuoCodeReviewDefaultLevel:              extra.DuoCodeReviewDefaultLevel,
		DuoScheduledAutomationsEnabled:         extra.DuoScheduledAutomationsEnabled,
		AIGovernanceEnabled:                    extra.AIGovernanceEnabled,
	}
	if p.MarkedForDeletionOn != nil {
		out.MarkedForDeletionOn = time.Time(*p.MarkedForDeletionOn).Format(time.DateOnly)
	}
	if p.MarkedForDeletionAt != nil { //nolint:staticcheck // 1:1 SDK parity; deprecated, surfaced additively.
		out.MarkedForDeletionAt = time.Time(*p.MarkedForDeletionAt).Format(time.DateOnly) //nolint:staticcheck // 1:1 SDK parity; deprecated field surfaced additively.
	}
	if p.UpdatedAt != nil {
		out.UpdatedAt = p.UpdatedAt.Format(time.RFC3339)
	}
	return out
}

// accessLevelPtr converts a non-empty string into an [gl.AccessControlValue]
// pointer, returning nil for the empty string so omitted inputs stay unset.
func accessLevelPtr(s string) *gl.AccessControlValue {
	if s == "" {
		return nil
	}
	return new(gl.AccessControlValue(s))
}

// buildCreateOpts maps CreateInput fields to the GitLab API create options.
func buildCreateOpts(input CreateInput) *gl.CreateProjectOptions {
	opts := &gl.CreateProjectOptions{}
	// GitLab takes name, path or both and derives the one left out, so an
	// empty name is not sent as "".
	if input.Name != "" {
		opts.Name = new(input.Name)
	}
	if input.NamespaceID != 0 {
		opts.NamespaceID = new(int64(input.NamespaceID))
	}
	if input.Description != "" {
		opts.Description = new(toolutil.NormalizeText(input.Description))
	}
	if input.Visibility != "" {
		opts.Visibility = new(gl.VisibilityValue(input.Visibility))
	}
	if input.InitializeWithReadme {
		opts.InitializeWithReadme = new(true)
	}
	if input.DefaultBranch != "" {
		opts.DefaultBranch = new(input.DefaultBranch)
	}
	if input.Path != "" {
		opts.Path = new(input.Path)
	}
	if len(input.Topics) > 0 {
		opts.Topics = &input.Topics
	}
	if input.MergeMethod != "" {
		opts.MergeMethod = new(gl.MergeMethodValue(input.MergeMethod))
	}
	if input.SquashOption != "" {
		opts.SquashOption = new(gl.SquashOptionValue(input.SquashOption))
	}
	if input.OnlyAllowMergeIfPipelineSucceeds {
		opts.OnlyAllowMergeIfPipelineSucceeds = new(true)
	}
	if input.OnlyAllowMergeIfAllDiscussionsAreResolved {
		opts.OnlyAllowMergeIfAllDiscussionsAreResolved = new(true)
	}
	applyCreateFeatureOpts(opts, input)
	return opts
}

// applyCreateFeatureOpts sets optional feature toggles on the create options.
func applyCreateFeatureOpts(opts *gl.CreateProjectOptions, input CreateInput) {
	applyCreateFeatureToggles(opts, input)
	applyCreateBuildOpts(opts, input)
	applyCreateAccessLevels(opts, input)
	applyCreateTemplateOpts(opts, input)
	applyCreateMergeOpts(opts, input)
	applyCreatePipelineOpts(opts, input)
	applyCreateMirrorOpts(opts, input)
	applyCreateComplianceOpts(opts, input)
}

// applyCreateFeatureToggles applies create feature toggles transformations.
// The issues/merge-requests/wiki/jobs booleans are set beside their
// access levels in applyCreateAccessLevels, which decides between the two.
func applyCreateFeatureToggles(opts *gl.CreateProjectOptions, input CreateInput) {
	if input.SnippetsEnabled != nil {
		opts.SnippetsEnabled = input.SnippetsEnabled //nolint:staticcheck // 1:1 SDK parity; prefer snippets_access_level.
	}
	if input.ContainerRegistryEnabled != nil {
		opts.ContainerRegistryEnabled = input.ContainerRegistryEnabled //nolint:staticcheck // 1:1 SDK parity; prefer container_registry_access_level.
	}
	if input.LFSEnabled != nil {
		opts.LFSEnabled = input.LFSEnabled
	}
	if input.ServiceDeskEnabled != nil {
		opts.ServiceDeskEnabled = input.ServiceDeskEnabled
	}
	if input.EmailsEnabled != nil {
		opts.EmailsEnabled = input.EmailsEnabled
	}
	if input.EmailsDisabled != nil {
		opts.EmailsDisabled = input.EmailsDisabled //nolint:staticcheck // 1:1 SDK parity; prefer emails_enabled.
	}
	if input.ShowDefaultAwardEmojis != nil {
		opts.ShowDefaultAwardEmojis = input.ShowDefaultAwardEmojis
	}
	if input.RequestAccessEnabled != nil {
		opts.RequestAccessEnabled = input.RequestAccessEnabled
	}
}

// applyCreateBuildOpts applies create build and CI/CD transformations.
func applyCreateBuildOpts(opts *gl.CreateProjectOptions, input CreateInput) {
	if input.ImportURL != "" {
		opts.ImportURL = new(input.ImportURL)
	}
	if input.RepositoryStorage != "" {
		opts.RepositoryStorage = new(input.RepositoryStorage)
	}
	if input.RepositoryObjectFormat != "" {
		opts.RepositoryObjectFormat = new(input.RepositoryObjectFormat)
	}
	if input.CIConfigPath != "" {
		opts.CIConfigPath = new(input.CIConfigPath)
	}
	if input.CICDCatalogEnabled != nil {
		opts.CICDCatalogEnabled = input.CICDCatalogEnabled
	}
	if input.BuildTimeout > 0 {
		opts.BuildTimeout = new(input.BuildTimeout)
	}
	if input.BuildGitStrategy != "" {
		opts.BuildGitStrategy = new(input.BuildGitStrategy)
	}
	if input.PackagesEnabled != nil {
		opts.PackagesEnabled = input.PackagesEnabled //nolint:staticcheck // SA1019: deprecated in client-go, still accepted by GitLab, mirrored for 1:1 fidelity; prefer package_registry_access_level.
	}
	if input.PackageRegistryAccessLevel != "" {
		opts.PackageRegistryAccessLevel = accessLevelPtr(input.PackageRegistryAccessLevel)
	}
}

// applyCreatePipelineOpts applies CI/CD pipeline and runner transformations.
func applyCreatePipelineOpts(opts *gl.CreateProjectOptions, input CreateInput) {
	if input.AutoDevopsEnabled != nil {
		opts.AutoDevopsEnabled = input.AutoDevopsEnabled
	}
	if input.AutoDevopsDeployStrategy != "" {
		opts.AutoDevopsDeployStrategy = new(input.AutoDevopsDeployStrategy)
	}
	if input.AutoCancelPendingPipelines != "" {
		opts.AutoCancelPendingPipelines = new(input.AutoCancelPendingPipelines)
	}
	if input.ResourceGroupDefaultProcessMode != "" {
		opts.ResourceGroupDefaultProcessMode = new(gl.ResourceGroupProcessMode(input.ResourceGroupDefaultProcessMode))
	}
	if input.SharedRunnersEnabled != nil {
		opts.SharedRunnersEnabled = input.SharedRunnersEnabled
	}
	if input.GroupRunnersEnabled != nil {
		opts.GroupRunnersEnabled = input.GroupRunnersEnabled
	}
	opts.PublicBuilds = publicBuilds(input.PublicJobs, input.PublicBuilds) //nolint:staticcheck // 1:1 with the declared param; prefer public_jobs.
	opts.PublicJobs = input.PublicJobs
}

// publicBuilds is the deprecated public_builds a caller gave, sent under its
// own name, or nil when the caller also gave public_jobs, which replaces it:
// lib/api/projects.rb (translate_params_for_compatibility) writes public_jobs
// over public_builds, so the deprecated flag would be dropped anyway.
func publicBuilds(publicJobs, deprecated *bool) *bool {
	if publicJobs != nil {
		return nil
	}
	return deprecated
}

// applyCreateTemplateOpts applies template provisioning transformations.
func applyCreateTemplateOpts(opts *gl.CreateProjectOptions, input CreateInput) {
	if input.TemplateName != "" {
		opts.TemplateName = new(input.TemplateName)
	}
	if input.TemplateProjectID != 0 {
		opts.TemplateProjectID = new(input.TemplateProjectID)
	}
	if input.UseCustomTemplate != nil {
		opts.UseCustomTemplate = input.UseCustomTemplate
	}
	if input.GroupWithProjectTemplatesID != 0 {
		opts.GroupWithProjectTemplatesID = new(input.GroupWithProjectTemplatesID)
	}
	if len(input.TagList) > 0 {
		opts.TagList = &input.TagList //nolint:staticcheck // 1:1 SDK parity; prefer topics.
	}
}

// applyCreateMergeOpts applies merge-related transformations.
func applyCreateMergeOpts(opts *gl.CreateProjectOptions, input CreateInput) {
	if input.OnlyAllowMergeIfAllStatusChecksPassed != nil {
		opts.OnlyAllowMergeIfAllStatusChecksPassed = input.OnlyAllowMergeIfAllStatusChecksPassed
	}
	if input.AllowMergeOnSkippedPipeline != nil {
		opts.AllowMergeOnSkippedPipeline = input.AllowMergeOnSkippedPipeline
	}
	if input.RemoveSourceBranchAfterMerge != nil {
		opts.RemoveSourceBranchAfterMerge = input.RemoveSourceBranchAfterMerge
	}
	if input.AutocloseReferencedIssues != nil {
		opts.AutocloseReferencedIssues = input.AutocloseReferencedIssues
	}
	if input.ResolveOutdatedDiffDiscussions != nil {
		opts.ResolveOutdatedDiffDiscussions = input.ResolveOutdatedDiffDiscussions
	}
	if input.PrintingMergeRequestLinkEnabled != nil {
		opts.PrintingMergeRequestLinkEnabled = input.PrintingMergeRequestLinkEnabled
	}
	applyCreateMergeTemplateOpts(opts, input)
}

// applyCreateMergeTemplateOpts applies merge commit template and regex fields.
func applyCreateMergeTemplateOpts(opts *gl.CreateProjectOptions, input CreateInput) {
	if input.MergeCommitTemplate != "" {
		opts.MergeCommitTemplate = new(input.MergeCommitTemplate)
	}
	if input.SquashCommitTemplate != "" {
		opts.SquashCommitTemplate = new(input.SquashCommitTemplate)
	}
	if input.MRDefaultTitleTemplate != "" {
		opts.MRDefaultTitleTemplate = new(input.MRDefaultTitleTemplate)
	}
	if input.SuggestionCommitMessage != "" {
		opts.SuggestionCommitMessage = new(input.SuggestionCommitMessage)
	}
	if input.IssueBranchTemplate != "" {
		opts.IssueBranchTemplate = new(input.IssueBranchTemplate)
	}
	if input.ApprovalsBeforeMerge > 0 {
		opts.ApprovalsBeforeMerge = new(input.ApprovalsBeforeMerge) //nolint:staticcheck // 1:1 SDK parity; prefer Merge Request Approvals API.
	}
	if input.MergeRequestTitleRegex != "" {
		opts.MergeRequestTitleRegex = new(input.MergeRequestTitleRegex)
	}
	if input.MergeRequestTitleRegexDescription != "" {
		opts.MergeRequestTitleRegexDescription = new(input.MergeRequestTitleRegexDescription)
	}
}

// applyCreateMirrorOpts applies pull mirroring transformations.
func applyCreateMirrorOpts(opts *gl.CreateProjectOptions, input CreateInput) {
	if input.Mirror != nil {
		opts.Mirror = input.Mirror
	}
	if input.MirrorTriggerBuilds != nil {
		opts.MirrorTriggerBuilds = input.MirrorTriggerBuilds
	}
}

// applyCreateComplianceOpts applies compliance, security, and container policy
// transformations.
func applyCreateComplianceOpts(opts *gl.CreateProjectOptions, input CreateInput) {
	if input.EnforceAuthChecksOnUploads != nil {
		opts.EnforceAuthChecksOnUploads = input.EnforceAuthChecksOnUploads
	}
	if input.ExternalAuthorizationClassificationLabel != "" {
		opts.ExternalAuthorizationClassificationLabel = new(input.ExternalAuthorizationClassificationLabel)
	}
	opts.WarnAboutPotentiallyUnwantedCharacters = input.WarnAboutPotentiallyUnwantedCharacters
	opts.ContainerExpirationPolicyAttributes = input.ContainerExpirationPolicyAttributes.toGL()
}

// applyCreateAccessLevels applies access-level transformations.
func applyCreateAccessLevels(opts *gl.CreateProjectOptions, input CreateInput) {
	opts.PagesAccessLevel = accessLevelPtr(input.PagesAccessLevel)
	opts.ContainerRegistryAccessLevel = accessLevelPtr(input.ContainerRegistryAccessLevel)
	opts.SnippetsAccessLevel = accessLevelPtr(input.SnippetsAccessLevel)
	opts.IssuesAccessLevel = accessLevelPtr(input.IssuesAccessLevel)
	opts.IssuesEnabled = deprecatedToggle(input.IssuesAccessLevel, input.IssuesEnabled) //nolint:staticcheck // 1:1 with the declared param; prefer issues_access_level.
	opts.MergeRequestsAccessLevel = accessLevelPtr(input.MergeRequestsAccessLevel)
	opts.MergeRequestsEnabled = deprecatedToggle(input.MergeRequestsAccessLevel, input.MergeRequestsEnabled) //nolint:staticcheck // 1:1 with the declared param; prefer merge_requests_access_level.
	opts.WikiAccessLevel = accessLevelPtr(input.WikiAccessLevel)
	opts.WikiEnabled = deprecatedToggle(input.WikiAccessLevel, input.WikiEnabled) //nolint:staticcheck // 1:1 with the declared param; prefer wiki_access_level.
	opts.BuildsAccessLevel = accessLevelPtr(input.BuildsAccessLevel)
	opts.JobsEnabled = deprecatedToggle(input.BuildsAccessLevel, input.JobsEnabled) //nolint:staticcheck // 1:1 with the declared param; prefer builds_access_level.
	opts.RepositoryAccessLevel = accessLevelPtr(input.RepositoryAccessLevel)
	opts.ForkingAccessLevel = accessLevelPtr(input.ForkingAccessLevel)
	opts.AnalyticsAccessLevel = accessLevelPtr(input.AnalyticsAccessLevel)
	opts.ReleasesAccessLevel = accessLevelPtr(input.ReleasesAccessLevel)
	opts.EnvironmentsAccessLevel = accessLevelPtr(input.EnvironmentsAccessLevel)
	opts.FeatureFlagsAccessLevel = accessLevelPtr(input.FeatureFlagsAccessLevel)
	opts.InfrastructureAccessLevel = accessLevelPtr(input.InfrastructureAccessLevel)
	opts.MonitorAccessLevel = accessLevelPtr(input.MonitorAccessLevel)
	opts.RequirementsAccessLevel = accessLevelPtr(input.RequirementsAccessLevel)
	opts.SecurityAndComplianceAccessLevel = accessLevelPtr(input.SecurityAndComplianceAccessLevel)
	opts.ModelExperimentsAccessLevel = accessLevelPtr(input.ModelExperimentsAccessLevel)
	opts.ModelRegistryAccessLevel = accessLevelPtr(input.ModelRegistryAccessLevel)
}

// deprecatedToggle is the deprecated feature toggle a caller gave
// (issues_enabled, merge_requests_enabled, wiki_enabled, jobs_enabled), sent
// under its own name, or nil when the caller also gave the access level that
// replaces it, which then decides alone. GitLab still declares and applies
// each toggle (ProjectFeaturesCompatibility writes it into the access level,
// enabled or disabled), and given both it does not decide the same way on
// every route: a create lets the access level win (Projects::CreateService),
// while an update assigns whichever key comes last, and jobs_enabled, renamed
// to builds_enabled by lib/api/projects.rb, comes after builds_access_level.
// Leaving the toggle out beside its level keeps the level the one that counts
// on both routes. The create and the update options resolve theirs the same
// way.
func deprecatedToggle(level string, toggle *bool) *bool {
	if level != "" {
		return nil
	}
	return toggle
}

// Create creates a new GitLab project with the specified settings.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	// GitLab requires at least one of the two (at_least_one_of in
	// lib/api/projects.rb). The catalog's schema says so with an anyOf, which
	// no surface serves at the root of a tool's input schema, since the
	// Anthropic Messages API refuses a tool list holding one, so without this
	// the call would reach GitLab and come back as a 400 read as a name
	// already taken.
	if input.Name == "" && input.Path == "" {
		return Output{}, errors.New("projectCreate: name or path is required. Give the project a name, a path or both, and GitLab derives the one left out")
	}
	opts := buildCreateOpts(input)
	avatar, release, err := openAvatar("projectCreate", input.Avatar)
	if err != nil {
		return Output{}, err
	}
	defer release()
	attachAvatar(opts, avatar)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	p, _, err := client.GL().Projects.CreateProject(opts, gl.WithContext(ctx), toolutil.SendUnmodeledParams(createSettings(input.CreateSettingsInput)))
	if err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			return Output{}, toolutil.WrapErrWithHint("projectCreate", err, "check that the project name/path is unique in the target namespace and all required fields are valid")
		case toolutil.IsHTTPStatus(err, http.StatusConflict):
			return Output{}, toolutil.WrapErrWithHint("projectCreate", err, "a project with this name already exists in the namespace. Use project.list to verify")
		default:
			return Output{}, toolutil.WrapErrWithMessage("projectCreate", err)
		}
	}
	return projectOutput("projectCreate", p, captured)
}

// Get retrieves a single GitLab project by its ID or URL-encoded path.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("projectGet: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	opts := &gl.GetProjectOptions{}
	if input.Statistics != nil {
		opts.Statistics = input.Statistics
	}
	if input.License != nil {
		opts.License = input.License
	}
	if input.WithCustomAttributes != nil {
		opts.WithCustomAttributes = input.WithCustomAttributes
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	p, _, err := client.GL().Projects.GetProject(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return Output{}, toolutil.WrapErrWithHint("projectGet", err,
				"verify project_id (numeric ID or URL-encoded full path like 'group%2Fsubgroup%2Fproject'); use project.list with a search term to discover the correct ID")
		}
		return Output{}, toolutil.WrapErrWithMessage("projectGet", err)
	}
	return projectOutput("projectGet", p, captured)
}

// buildListOpts maps ListInput fields to the GitLab API list options. ListInput,
// ListForksInput, and the user-scoped filters all target the same
// ListProjectsOptions filter surface, so option building is centralized in
// buildUserProjectOpts and each input only contributes a userProjectFilter.
func buildListOpts(input ListInput) (*gl.ListProjectsOptions, error) {
	return buildUserProjectOpts(input.toFilter())
}

// toFilter copies a ListInput into the shared userProjectFilter.
//
//nolint:dupl // Field-by-field copy into the shared filter; structurally parallel to the ListForksInput/userProjectFilterInput copies by design (distinct top-level MCP input structs, no shared embeddable without flattening JSON schemas).
func (input ListInput) toFilter() userProjectFilter {
	return userProjectFilter{
		Search: input.Search, Visibility: input.Visibility, Archived: input.Archived,
		OrderBy: input.OrderBy, Sort: input.Sort, Simple: input.Simple, Owned: input.Owned,
		Topic: input.Topic, MinAccessLevel: input.MinAccessLevel, Starred: input.Starred,
		Membership: input.Membership, WithIssuesEnabled: input.WithIssuesEnabled,
		WithMergeRequestsEnabled: input.WithMergeRequestsEnabled, SearchNamespaces: input.SearchNamespaces,
		Statistics: input.Statistics, WithProgrammingLanguage: input.WithProgrammingLanguage,
		LastActivityAfter: input.LastActivityAfter, LastActivityBefore: input.LastActivityBefore,
		IDAfter: input.IDAfter, IDBefore: input.IDBefore, IncludePendingDelete: input.IncludePendingDelete,
		IncludeHidden: input.IncludeHidden, Active: input.Active, Imported: input.Imported,
		RepositoryStorage: input.RepositoryStorage, WithCustomAttributes: input.WithCustomAttributes,
		CustomAttributes: input.CustomAttributes, TopicID: input.TopicID,
		UpdatedAfter: input.UpdatedAfter, UpdatedBefore: input.UpdatedBefore,
		MarkedForDeletionOn: input.MarkedForDeletionOn,
		PaginationInput:     input.PaginationInput, KeysetPaginationInput: input.KeysetPaginationInput,
	}
}

// errUpdatedFilterOrder is what a project list asked for updated_after or
// updated_before in an order other than updated_at is answered with, before
// any request is made. GET /projects refuses the pair otherwise with 400
// "`updated_at` filter and `updated_at` sorting must be paired"
// (validate_updated_at_order_and_filter!, lib/api/projects.rb at v19.5.0-ee),
// and order_by defaults to created_at, so leaving it out is refused too. The
// user and fork lists that take the same filters do not pair them.
var errUpdatedFilterOrder = errors.New("updated_after and updated_before need order_by=updated_at, which GitLab pairs with them on this list and answers any other order, its default created_at included, with 400")

// List retrieves a paginated list of GitLab projects.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	opts, err := buildListOpts(input)
	if err != nil {
		return ListOutput{}, fmt.Errorf("projectList: %w", err)
	}
	if (opts.UpdatedAfter != nil || opts.UpdatedBefore != nil) && input.OrderBy != "updated_at" {
		return ListOutput{}, fmt.Errorf("projectList: %w", errUpdatedFilterOrder)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	projects, resp, err := client.GL().Projects.ListProjects(opts, gl.WithContext(ctx), toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage("projectList", err)
	}
	full, basic, err := projectRows("projectList", input.Simple, projects, captured)
	if err != nil {
		return ListOutput{}, err
	}
	return ListOutput{Projects: full, SimpleProjects: basic, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// Delete deletes a GitLab project by its ID or URL-encoded path.
// When the GitLab instance has delayed deletion enabled, the project is marked
// for deletion rather than removed immediately. When permanently_remove is true
// and the instance requires a two-step process (mark-then-remove), the handler
// performs both steps automatically.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) (DeleteOutput, error) {
	if err := ctx.Err(); err != nil {
		return DeleteOutput{}, err
	}
	if input.ProjectID == "" {
		return DeleteOutput{}, errors.New("projectDelete: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}

	opts := &gl.DeleteProjectOptions{}
	if input.PermanentlyRemove {
		opts.PermanentlyRemove = new(true)
		if input.FullPath != "" {
			opts.FullPath = new(input.FullPath)
		}
	}

	_, err := client.GL().Projects.DeleteProject(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.ContainsAny(err, "already been marked for deletion", "already marked for deletion") {
			return DeleteOutput{
				Status:             "already_scheduled",
				Message:            fmt.Sprintf("Project %s is already marked for deletion. Use permanently_remove=true with full_path to delete immediately, or use project.restore to cancel the deletion.", input.ProjectID),
				PermanentlyRemoved: false,
			}, nil
		}

		// GitLab CE may require marking for deletion before permanent removal.
		if input.PermanentlyRemove && toolutil.ContainsAny(err, "must be marked for deletion first", "marked for deletion first") {
			return deleteTwoStep(ctx, client, input)
		}

		return DeleteOutput{}, toolutil.WrapErrWithMessage("projectDelete", err)
	}

	if input.PermanentlyRemove {
		return DeleteOutput{
			Status:             "success",
			Message:            fmt.Sprintf("Project %s has been permanently deleted.", input.ProjectID),
			PermanentlyRemoved: true,
		}, nil
	}

	// Check if the project still exists (marked for delayed deletion)
	p, _, getErr := client.GL().Projects.GetProject(string(input.ProjectID), &gl.GetProjectOptions{}, gl.WithContext(ctx))
	if getErr == nil && p.MarkedForDeletionOn != nil {
		deletionDate := time.Time(*p.MarkedForDeletionOn).Format(time.DateOnly)
		return DeleteOutput{
			Status:              "scheduled",
			Message:             fmt.Sprintf("Project %s is marked for deletion on %s. Use project.delete with permanently_remove=true and full_path to delete immediately, or use project.restore to cancel the deletion.", input.ProjectID, deletionDate),
			MarkedForDeletionOn: deletionDate,
			PermanentlyRemoved:  false,
		}, nil
	}

	return DeleteOutput{
		Status:             "success",
		Message:            fmt.Sprintf("Project %s has been deleted.", input.ProjectID),
		PermanentlyRemoved: true,
	}, nil
}

// deleteTwoStep handles GitLab instances that require marking a project
// for deletion before it can be permanently removed (e.g. CE with delayed deletion).
func deleteTwoStep(ctx context.Context, client *gitlabclient.Client, input DeleteInput) (DeleteOutput, error) {
	// Step 1: Mark for deletion (no options).
	_, err := client.GL().Projects.DeleteProject(string(input.ProjectID), nil, gl.WithContext(ctx))
	if err != nil {
		if !toolutil.ContainsAny(err, "already been marked for deletion", "already marked for deletion") {
			return DeleteOutput{}, toolutil.WrapErrWithMessage("projectDelete (mark)", err)
		}
	}

	// The project path changes after marking for deletion (GitLab appends "-deletion_scheduled-{ID}").
	// Re-fetch the current path.
	fullPath := input.FullPath
	if fullPath != "" {
		p, _, getErr := client.GL().Projects.GetProject(string(input.ProjectID), &gl.GetProjectOptions{}, gl.WithContext(ctx))
		if getErr == nil {
			fullPath = p.PathWithNamespace
		}
	}

	// Step 2: Permanently remove.
	permOpts := &gl.DeleteProjectOptions{
		PermanentlyRemove: new(true),
	}
	if fullPath != "" {
		permOpts.FullPath = &fullPath
	}
	_, err = client.GL().Projects.DeleteProject(string(input.ProjectID), permOpts, gl.WithContext(ctx))
	if err != nil {
		return DeleteOutput{}, toolutil.WrapErrWithMessage("projectDelete (permanent)", err)
	}
	return DeleteOutput{
		Status:             "success",
		Message:            fmt.Sprintf("Project %s has been permanently deleted (two-step: marked then removed).", input.ProjectID),
		PermanentlyRemoved: true,
	}, nil
}

// Restore restores a GitLab project that has been marked for deletion.
func Restore(ctx context.Context, client *gitlabclient.Client, input RestoreInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("projectRestore: project_id is required. Use project.list with include_pending_delete=true to find projects marked for deletion")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	p, _, err := client.GL().Projects.RestoreProject(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
			return Output{}, toolutil.WrapErrWithHint("projectRestore", err,
				"project must be in pending_delete state to restore. Use project.list with include_pending_delete=true to verify, or project.get to inspect marked_for_deletion_on")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("projectRestore", err, http.StatusNotFound,
			"verify project_id; restoring requires the project to be in pending_delete state. Use project.list with include_pending_delete=true")
	}
	return projectOutput("projectRestore", p, captured)
}

// buildUpdateOpts maps UpdateInput fields to the GitLab API edit options, and
// returns beside them the edit that writes into the encoded body the nulls the
// options cannot carry.
func buildUpdateOpts(input UpdateInput) (*gl.EditProjectOptions, toolutil.BodyEdit) {
	opts := &gl.EditProjectOptions{}
	if input.Name != "" {
		opts.Name = new(input.Name)
	}
	// The settings an update can empty decide by presence, never by
	// emptiness: an empty string or [] is the caller emptying the setting
	// (issue 1306).
	if input.Description != nil {
		opts.Description = new(toolutil.NormalizeText(*input.Description))
	}
	if input.Visibility != "" {
		opts.Visibility = new(gl.VisibilityValue(input.Visibility))
	}
	if input.DefaultBranch != "" {
		opts.DefaultBranch = new(input.DefaultBranch)
	}
	if input.MergeMethod != "" {
		opts.MergeMethod = new(gl.MergeMethodValue(input.MergeMethod))
	}
	if input.Topics != nil {
		opts.Topics = &input.Topics
	}
	if input.SquashOption != "" {
		opts.SquashOption = new(gl.SquashOptionValue(input.SquashOption))
	}
	if input.OnlyAllowMergeIfPipelineSucceeds != nil {
		opts.OnlyAllowMergeIfPipelineSucceeds = input.OnlyAllowMergeIfPipelineSucceeds
	}
	if input.OnlyAllowMergeIfAllDiscussionsAreResolved != nil {
		opts.OnlyAllowMergeIfAllDiscussionsAreResolved = input.OnlyAllowMergeIfAllDiscussionsAreResolved
	}
	applyUpdateFeatureOpts(opts, input)
	if input.RemoveAvatar {
		// An avatar with neither a file name nor an image is the one
		// client-go writes as "avatar": "" in the JSON body rather than
		// uploading.
		opts.Avatar = &gl.ProjectAvatar{}
	}
	// GitLab stores none of the three limits as 0: the artifact size must be
	// above 0, pipelines are kept at least a day and a merge train runs at
	// least one pipeline. Each goes back to its default, the instance's limit,
	// no deletion and the plan's limit, only on null, which client-go's
	// pointers tagged omitempty cannot send, so a 0 is written into the body
	// as null through a request option (issue 1306).
	var nulls toolutil.BodyEdit
	opts.MaxArtifactsSize = toolutil.NullWhenZero(input.MaxArtifactsSize, "max_artifacts_size", &nulls)
	opts.MaxPipelinesPerMergeTrain = toolutil.NullWhenZero(input.MaxPipelinesPerMergeTrain, "max_pipelines_per_merge_train", &nulls)
	opts.CIDeletePipelinesInSeconds = toolutil.NullWhenZero(input.CIDeletePipelinesInSeconds, "ci_delete_pipelines_in_seconds", &nulls)
	return opts, nulls
}

// applyUpdateFeatureOpts sets optional feature toggles and advanced merge settings.
func applyUpdateFeatureOpts(opts *gl.EditProjectOptions, input UpdateInput) {
	applyUpdateMergeOpts(opts, input)
	applyUpdateAccessOpts(opts, input)
	applyUpdateMetadataOpts(opts, input)
	applyUpdateToggleOpts(opts, input)
	applyUpdatePipelineOpts(opts, input)
	applyUpdateCIOpts(opts, input)
	applyUpdateMirrorOpts(opts, input)
	applyUpdateComplianceOpts(opts, input)
	applyUpdateAccessLevelOpts(opts, input)
}

// applyUpdateMetadataOpts applies basic metadata and template transformations.
func applyUpdateMetadataOpts(opts *gl.EditProjectOptions, input UpdateInput) {
	if input.Path != "" {
		opts.Path = new(input.Path)
	}
	if input.ImportURL != "" {
		opts.ImportURL = new(input.ImportURL)
	}
	if input.RepositoryStorage != "" {
		opts.RepositoryStorage = new(input.RepositoryStorage)
	}
	if input.TagList != nil {
		opts.TagList = &input.TagList //nolint:staticcheck // 1:1 SDK parity; prefer topics.
	}
	opts.SuggestionCommitMessage = input.SuggestionCommitMessage
	opts.IssueBranchTemplate = input.IssueBranchTemplate
	// An empty description template is the caller removing it, which GitLab
	// stores (measured on 19.5.0-ee, issue 1306).
	opts.IssuesTemplate = input.IssuesTemplate
	opts.MergeRequestsTemplate = input.MergeRequestsTemplate
}

// applyUpdateToggleOpts applies feature-toggle transformations.
func applyUpdateToggleOpts(opts *gl.EditProjectOptions, input UpdateInput) {
	if input.SnippetsEnabled != nil {
		opts.SnippetsEnabled = input.SnippetsEnabled //nolint:staticcheck // 1:1 SDK parity; prefer snippets_access_level.
	}
	if input.ContainerRegistryEnabled != nil {
		opts.ContainerRegistryEnabled = input.ContainerRegistryEnabled //nolint:staticcheck // 1:1 SDK parity; prefer container_registry_access_level.
	}
	if input.ServiceDeskEnabled != nil {
		opts.ServiceDeskEnabled = input.ServiceDeskEnabled
	}
	if input.EmailsEnabled != nil {
		opts.EmailsEnabled = input.EmailsEnabled
	}
	if input.EmailsDisabled != nil {
		opts.EmailsDisabled = input.EmailsDisabled //nolint:staticcheck // 1:1 SDK parity; prefer emails_enabled.
	}
	if input.ShowDefaultAwardEmojis != nil {
		opts.ShowDefaultAwardEmojis = input.ShowDefaultAwardEmojis
	}
	if input.GroupRunnersEnabled != nil {
		opts.GroupRunnersEnabled = input.GroupRunnersEnabled
	}
	if input.KeepLatestArtifact != nil {
		opts.KeepLatestArtifact = input.KeepLatestArtifact
	}
	// A timeout of 0 is GitLab's to refuse ("needs to be between 10 minutes
	// and 1 month"), not this server's to drop (issue 1306).
	opts.BuildTimeout = input.BuildTimeout
}

// applyUpdatePipelineOpts applies Auto DevOps and pipeline transformations.
func applyUpdatePipelineOpts(opts *gl.EditProjectOptions, input UpdateInput) {
	if input.AutoDevopsEnabled != nil {
		opts.AutoDevopsEnabled = input.AutoDevopsEnabled
	}
	if input.AutoDevopsDeployStrategy != "" {
		opts.AutoDevopsDeployStrategy = new(input.AutoDevopsDeployStrategy)
	}
	if input.AutoDuoCodeReviewEnabled != nil {
		opts.AutoDuoCodeReviewEnabled = input.AutoDuoCodeReviewEnabled
	}
	opts.DuoSASTFPDetectionEnabled = input.DuoSastFPDetectionEnabled
	opts.DuoSASTVRWorkflowEnabled = input.DuoSastVRWorkflowEnabled
	opts.DuoSecretDetectionFPEnabled = input.DuoSecretDetectionFPEnabled
	opts.DuoRemoteFlowsEnabled = input.DuoRemoteFlowsEnabled
	opts.DuoCodeReviewDecisionsEnabled = input.DuoCodeReviewDecisionsEnabled
	opts.DuoCodeReviewLevelAllowed = input.DuoCodeReviewLevelAllowed
	if input.DuoCodeReviewDefaultLevel != "" {
		opts.DuoCodeReviewDefaultLevel = new(input.DuoCodeReviewDefaultLevel)
	}
	if input.BuildGitStrategy != "" {
		opts.BuildGitStrategy = new(input.BuildGitStrategy)
	}
	if input.AutoCancelPendingPipelines != "" {
		opts.AutoCancelPendingPipelines = new(input.AutoCancelPendingPipelines)
	}
	if input.ResourceGroupDefaultProcessMode != "" {
		opts.ResourceGroupDefaultProcessMode = new(gl.ResourceGroupProcessMode(input.ResourceGroupDefaultProcessMode))
	}
	if input.PublicJobs != nil {
		opts.PublicJobs = input.PublicJobs
	}
}

// applyUpdateCIOpts applies advanced CI/CD transformations.
func applyUpdateCIOpts(opts *gl.EditProjectOptions, input UpdateInput) {
	// A depth of 0 fetches the whole history, a value of its own (issue 1306).
	opts.CIDefaultGitDepth = input.CIDefaultGitDepth
	opts.CIAllowForkPipelinesToRunInParentProject = input.CIAllowForkPipelinesToRunInParentProject
	opts.CISkipBranchPipelinesForMRs = input.CISkipBranchPipelinesForMRs
	if input.CICDCatalogEnabled != nil {
		opts.CICDCatalogEnabled = input.CICDCatalogEnabled
	}
	if input.CIDisplayPipelineVariables != nil {
		opts.CIDisplayPipelineVariables = input.CIDisplayPipelineVariables
	}
	if input.CIForwardDeploymentEnabled != nil {
		opts.CIForwardDeploymentEnabled = input.CIForwardDeploymentEnabled
	}
	if input.CIForwardDeploymentRollbackAllowed != nil {
		opts.CIForwardDeploymentRollbackAllowed = input.CIForwardDeploymentRollbackAllowed
	}
	if input.CIPushRepositoryForJobTokenAllowed != nil {
		opts.CIPushRepositoryForJobTokenAllowed = input.CIPushRepositoryForJobTokenAllowed
	}
	if len(input.CIIDTokenSubClaimComponents) > 0 {
		opts.CIIdTokenSubClaimComponents = &input.CIIDTokenSubClaimComponents
	}
	if input.CISeparatedCaches != nil {
		opts.CISeparatedCaches = input.CISeparatedCaches
	}
	if input.CIRestrictPipelineCancellationRole != "" {
		opts.CIRestrictPipelineCancellationRole = new(gl.AccessControlValue(input.CIRestrictPipelineCancellationRole))
	}
	if input.CIPipelineVariablesMinimumOverrideRole != "" {
		opts.CIPipelineVariablesMinimumOverrideRole = new(input.CIPipelineVariablesMinimumOverrideRole)
	}
	if input.RestrictUserDefinedVariables != nil {
		opts.RestrictUserDefinedVariables = input.RestrictUserDefinedVariables //nolint:staticcheck // 1:1 SDK parity; prefer ci_pipeline_variables_minimum_override_role.
	}
}

// applyUpdateMirrorOpts applies pull-mirroring transformations.
func applyUpdateMirrorOpts(opts *gl.EditProjectOptions, input UpdateInput) {
	if input.Mirror != nil {
		opts.Mirror = input.Mirror
	}
	if input.MirrorTriggerBuilds != nil {
		opts.MirrorTriggerBuilds = input.MirrorTriggerBuilds
	}
	// An empty branch regex is the caller removing it, which GitLab stores
	// (measured on 19.5.0-ee, issue 1306).
	opts.MirrorBranchRegex = input.MirrorBranchRegex
	if input.MirrorOverwritesDivergedBranches != nil {
		opts.MirrorOverwritesDivergedBranches = input.MirrorOverwritesDivergedBranches
	}
	opts.MirrorUserID = input.MirrorUserID
	if input.OnlyMirrorProtectedBranches != nil {
		opts.OnlyMirrorProtectedBranches = input.OnlyMirrorProtectedBranches
	}
}

// applyUpdateComplianceOpts applies compliance, security, and additive merge
// transformations.
func applyUpdateComplianceOpts(opts *gl.EditProjectOptions, input UpdateInput) {
	if input.EnforceAuthChecksOnUploads != nil {
		opts.EnforceAuthChecksOnUploads = input.EnforceAuthChecksOnUploads
	}
	opts.ExternalAuthorizationClassificationLabel = input.ExternalAuthorizationClassificationLabel
	opts.WarnAboutPotentiallyUnwantedCharacters = input.WarnAboutPotentiallyUnwantedCharacters
	opts.WebBasedCommitSigningEnabled = input.WebBasedCommitSigningEnabled
	opts.SPPRepositoryPipelineAccess = input.SPPRepositoryPipelineAccess
	opts.ContainerExpirationPolicyAttributes = input.ContainerExpirationPolicyAttributes.toGL()
	if input.OnlyAllowMergeIfAllStatusChecksPassed != nil {
		opts.OnlyAllowMergeIfAllStatusChecksPassed = input.OnlyAllowMergeIfAllStatusChecksPassed
	}
	if input.AllowPipelineTriggerApproveDeployment != nil {
		opts.AllowPipelineTriggerApproveDeployment = input.AllowPipelineTriggerApproveDeployment
	}
	if input.PreventMergeWithoutJiraIssue != nil {
		opts.PreventMergeWithoutJiraIssue = input.PreventMergeWithoutJiraIssue
	}
	if input.MergeRequestDefaultTargetSelf != nil {
		opts.MergeRequestDefaultTargetSelf = input.MergeRequestDefaultTargetSelf
	}
	if input.MergeTrainsSkipTrainAllowed != nil {
		opts.MergeTrainsSkipTrainAllowed = input.MergeTrainsSkipTrainAllowed
	}
	if input.MergeTrainEnforcement != "" {
		opts.MergeTrainEnforcement = new(gl.MergeTrainEnforcementValue(input.MergeTrainEnforcement))
	}
	if input.PrintingMergeRequestLinkEnabled != nil {
		opts.PrintingMergeRequestLinkEnabled = input.PrintingMergeRequestLinkEnabled
	}
}

// applyUpdateAccessLevelOpts applies the additive string-based access-level
// transformations.
func applyUpdateAccessLevelOpts(opts *gl.EditProjectOptions, input UpdateInput) {
	opts.IssuesAccessLevel = accessLevelPtr(input.IssuesAccessLevel)
	opts.IssuesEnabled = deprecatedToggle(input.IssuesAccessLevel, input.IssuesEnabled) //nolint:staticcheck // 1:1 with the declared param; prefer issues_access_level.
	opts.MergeRequestsAccessLevel = accessLevelPtr(input.MergeRequestsAccessLevel)
	opts.MergeRequestsEnabled = deprecatedToggle(input.MergeRequestsAccessLevel, input.MergeRequestsEnabled) //nolint:staticcheck // 1:1 with the declared param; prefer merge_requests_access_level.
	opts.WikiAccessLevel = accessLevelPtr(input.WikiAccessLevel)
	opts.WikiEnabled = deprecatedToggle(input.WikiAccessLevel, input.WikiEnabled) //nolint:staticcheck // 1:1 with the declared param; prefer wiki_access_level.
	opts.BuildsAccessLevel = accessLevelPtr(input.BuildsAccessLevel)
	opts.JobsEnabled = deprecatedToggle(input.BuildsAccessLevel, input.JobsEnabled) //nolint:staticcheck // 1:1 with the declared param; prefer builds_access_level.
	setAccessLevel(&opts.RepositoryAccessLevel, input.RepositoryAccessLevel)
	setAccessLevel(&opts.ForkingAccessLevel, input.ForkingAccessLevel)
	setAccessLevel(&opts.AnalyticsAccessLevel, input.AnalyticsAccessLevel)
	setAccessLevel(&opts.ReleasesAccessLevel, input.ReleasesAccessLevel)
	setAccessLevel(&opts.EnvironmentsAccessLevel, input.EnvironmentsAccessLevel)
	setAccessLevel(&opts.FeatureFlagsAccessLevel, input.FeatureFlagsAccessLevel)
	setAccessLevel(&opts.InfrastructureAccessLevel, input.InfrastructureAccessLevel)
	setAccessLevel(&opts.MonitorAccessLevel, input.MonitorAccessLevel)
	setAccessLevel(&opts.RequirementsAccessLevel, input.RequirementsAccessLevel)
	setAccessLevel(&opts.SecurityAndComplianceAccessLevel, input.SecurityAndComplianceAccessLevel)
	setAccessLevel(&opts.ModelExperimentsAccessLevel, input.ModelExperimentsAccessLevel)
	setAccessLevel(&opts.ModelRegistryAccessLevel, input.ModelRegistryAccessLevel)
	if input.FeatureFlagsMinimumRole != "" {
		opts.FeatureFlagsMinimumRole = new(input.FeatureFlagsMinimumRole)
	}
}

// setAccessLevel sets the target access-level pointer from a string when the
// string is non-empty, leaving the existing value untouched otherwise.
func setAccessLevel(target **gl.AccessControlValue, level string) {
	if level != "" {
		*target = new(gl.AccessControlValue(level))
	}
}

func applyUpdateMergeOpts(opts *gl.EditProjectOptions, input UpdateInput) {
	opts.CIConfigPath = input.CIConfigPath
	if input.AllowMergeOnSkippedPipeline != nil {
		opts.AllowMergeOnSkippedPipeline = input.AllowMergeOnSkippedPipeline
	}
	if input.RemoveSourceBranchAfterMerge != nil {
		opts.RemoveSourceBranchAfterMerge = input.RemoveSourceBranchAfterMerge
	}
	if input.AutomaticRebaseEnabled != nil {
		opts.AutomaticRebaseEnabled = input.AutomaticRebaseEnabled
	}
	if input.AutocloseReferencedIssues != nil {
		opts.AutocloseReferencedIssues = input.AutocloseReferencedIssues
	}
	opts.MergeCommitTemplate = input.MergeCommitTemplate
	opts.SquashCommitTemplate = input.SquashCommitTemplate
	opts.MRDefaultTitleTemplate = input.MRDefaultTitleTemplate
	if input.MergePipelinesEnabled != nil {
		opts.MergePipelinesEnabled = input.MergePipelinesEnabled
	}
	if input.MergeTrainsEnabled != nil {
		opts.MergeTrainsEnabled = input.MergeTrainsEnabled
	}
	if input.ProtectMergeRequestPipelines != nil {
		opts.ProtectMergeRequestPipelines = input.ProtectMergeRequestPipelines
	}
	if input.ResolveOutdatedDiffDiscussions != nil {
		opts.ResolveOutdatedDiffDiscussions = input.ResolveOutdatedDiffDiscussions
	}
	// 0 approvals before a merge is a value of its own (issue 1306).
	opts.ApprovalsBeforeMerge = input.ApprovalsBeforeMerge //nolint:staticcheck // SA1019: deprecated in client-go, still accepted by GitLab, mirrored for 1:1 fidelity; the replacement is the Merge Request Approvals API, not a field.
	if input.LFSEnabled != nil {
		opts.LFSEnabled = input.LFSEnabled
	}
}

func applyUpdateAccessOpts(opts *gl.EditProjectOptions, input UpdateInput) {
	if input.RequestAccessEnabled != nil {
		opts.RequestAccessEnabled = input.RequestAccessEnabled
	}
	if input.SharedRunnersEnabled != nil {
		opts.SharedRunnersEnabled = input.SharedRunnersEnabled
	}
	opts.PublicBuilds = publicBuilds(input.PublicJobs, input.PublicBuilds) //nolint:staticcheck // 1:1 with the declared param; prefer public_jobs.
	if input.PackagesEnabled != nil {
		opts.PackagesEnabled = input.PackagesEnabled //nolint:staticcheck // SA1019: deprecated in client-go, still accepted by GitLab, mirrored for 1:1 fidelity; prefer package_registry_access_level.
	}
	if input.PackageRegistryAccessLevel != "" {
		opts.PackageRegistryAccessLevel = new(gl.AccessControlValue(input.PackageRegistryAccessLevel))
	}
	if input.PagesAccessLevel != "" {
		opts.PagesAccessLevel = new(gl.AccessControlValue(input.PagesAccessLevel))
	}
	if input.ContainerRegistryAccessLevel != "" {
		opts.ContainerRegistryAccessLevel = new(gl.AccessControlValue(input.ContainerRegistryAccessLevel))
	}
	if input.SnippetsAccessLevel != "" {
		opts.SnippetsAccessLevel = new(gl.AccessControlValue(input.SnippetsAccessLevel))
	}
	opts.MergeRequestTitleRegex = input.MergeRequestTitleRegex
	opts.MergeRequestTitleRegexDescription = input.MergeRequestTitleRegexDescription
	if input.ReviewerAssignmentStrategy != "" {
		opts.ReviewerAssignmentStrategy = new(gl.ReviewerAssignmentStrategyValue(input.ReviewerAssignmentStrategy))
	}
}

// Update modifies settings on an existing GitLab project.
//
// An update that leaves the pull mirror overwriting diverged branches, that
// stores the overwrite on a mirror it leaves off, or that widens the branches
// an overwriting mirror pulls, is confirmed first, by the guard
// project.pull_mirror_configure goes through: PUT /projects/:id takes mirror,
// import_url, mirror_overwrites_diverged_branches,
// only_mirror_protected_branches and mirror_branch_regex as well, so the same
// call made here discards the same commits. See [confirmDivergedOverwrite] for
// which updates that covers.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("projectUpdate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	// A call GitLab would refuse is refused before the user is asked to
	// approve it.
	opts, nulls := buildUpdateOpts(input)
	if input.UpdateSettingsInput == (UpdateSettingsInput{}) {
		if err := checkMirrorBranchRegexNotAlone(opts, nulls); err != nil {
			return Output{}, err
		}
	}
	if err := confirmDivergedOverwrite(ctx, client, "projectUpdate", input.pullMirrorSettings()); err != nil {
		return Output{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	p, _, err := client.GL().Projects.EditProject(string(input.ProjectID), opts, gl.WithContext(ctx), toolutil.EditJSONBody(nulls),
		toolutil.SendUnmodeledParams(updateSettings(input.UpdateSettingsInput)))
	if err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			return Output{}, toolutil.WrapErrWithHint("projectUpdate", err, "check that the project settings are valid. Name and path must be unique in the namespace")
		case toolutil.IsHTTPStatus(err, http.StatusForbidden):
			return Output{}, toolutil.WrapErrWithHint("projectUpdate", err, "you need at least Maintainer role to update project settings")
		default:
			return Output{}, toolutil.WrapErrWithMessage("projectUpdate", err)
		}
	}
	return projectOutput("projectUpdate", p, captured)
}

// checkMirrorBranchRegexNotAlone refuses an update whose only setting is the
// mirror branch regex. PUT /projects/:id declares mirror_branch_regex, and
// its at-least-one-of list leaves it out, so a body carrying it alone, empty
// or not, is answered 400 "at least one parameter must be provided" (measured
// on 19.5.0-ee; ee/lib/ee/api/helpers/projects_helpers.rb). Beside any other setting it is stored, so the refusal
// says to send one. Every setting of [UpdateSettingsInput] is on the list and
// none is in opts, so an update that carries one is not asked.
func checkMirrorBranchRegexNotAlone(opts *gl.EditProjectOptions, nulls toolutil.BodyEdit) error {
	if opts.MirrorBranchRegex == nil || len(nulls.Set) > 0 {
		return nil
	}
	set := 0
	for _, field := range reflect.ValueOf(*opts).Fields() {
		if !field.IsZero() {
			set++
		}
	}
	if set > 1 {
		return nil
	}
	return errors.New("projectUpdate: GitLab refuses an update whose only setting is mirror_branch_regex; send it beside another setting, for example mirror or mirror_trigger_builds with its current value")
}

// ---------------------------------------------------------------------------
// Fork
// ---------------------------------------------------------------------------.

// ForkInput defines parameters for forking a project.
type ForkInput struct {
	ProjectID                     toolutil.StringOrInt `json:"project_id" jsonschema:"Source project ID or URL-encoded path,required"`
	Name                          string               `json:"name,omitempty" jsonschema:"Name for the forked project"`
	Path                          string               `json:"path,omitempty" jsonschema:"Path slug for the forked project"`
	NamespaceID                   int64                `json:"namespace_id,omitempty" jsonschema:"Namespace ID to fork into"`
	NamespacePath                 string               `json:"namespace_path,omitempty" jsonschema:"Namespace path to fork into"`
	Namespace                     toolutil.StringOrInt `json:"namespace,omitempty" jsonschema:"Namespace ID or path to fork into (deprecated: use namespace_id or namespace_path)"`
	Description                   *string              `json:"description,omitempty" jsonschema:"Description for the forked project. Omit it to copy the upstream project's. An empty string leaves the fork with none"`
	Visibility                    string               `json:"visibility,omitempty" jsonschema:"Visibility level (private, internal, public)"`
	Branches                      string               `json:"branches,omitempty" jsonschema:"Branches to fork (empty=all)"`
	MergeRequestDefaultTargetSelf *bool                `json:"mr_default_target_self,omitempty" jsonschema:"MR default target is the fork itself instead of upstream"`
}

// Fork creates a fork of an existing GitLab project.
func Fork(ctx context.Context, client *gitlabclient.Client, input ForkInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("projectFork: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	opts := &gl.ForkProjectOptions{Description: input.Description}
	if input.Name != "" {
		opts.Name = new(input.Name)
	}
	if input.Path != "" {
		opts.Path = new(input.Path)
	}
	if input.NamespaceID > 0 {
		opts.NamespaceID = new(input.NamespaceID)
	}
	if input.NamespacePath != "" {
		opts.NamespacePath = new(input.NamespacePath)
	}
	if input.Namespace != "" {
		opts.Namespace = new(string(input.Namespace)) //nolint:staticcheck // 1:1 SDK parity; prefer namespace_id or namespace_path.
	}
	if input.Visibility != "" {
		v := gl.VisibilityValue(input.Visibility)
		opts.Visibility = &v
	}
	if input.Branches != "" {
		opts.Branches = new(input.Branches)
	}
	if input.MergeRequestDefaultTargetSelf != nil {
		opts.MergeRequestDefaultTargetSelf = input.MergeRequestDefaultTargetSelf
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	p, _, err := client.GL().Projects.ForkProject(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusConflict) {
			return Output{}, toolutil.WrapErrWithHint("projectFork", err, "a fork of this project already exists in your namespace. Use project.list to find it")
		}
		return Output{}, toolutil.WrapErrWithMessage("projectFork", err)
	}
	return projectOutput("projectFork", p, captured)
}

// ---------------------------------------------------------------------------
// Star / Unstar
// ---------------------------------------------------------------------------.

// StarInput defines parameters for starring a project.
type StarInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// Star adds a star to a project for the authenticated user.
func Star(ctx context.Context, client *gitlabclient.Client, input StarInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("projectStar: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	starCtx, captured := gitlabclient.WithResponseCapture(ctx)
	p, _, err := client.GL().Projects.StarProject(string(input.ProjectID), gl.WithContext(starCtx))
	if err != nil {
		if errors.Is(err, io.EOF) {
			return Get(ctx, client, GetInput{ProjectID: input.ProjectID})
		}
		return Output{}, toolutil.WrapErrWithStatusHint("projectStar", err, http.StatusNotModified,
			"project is already starred by the authenticated user. Use project.get to inspect star_count and project.list_user_starred to list current stars")
	}
	return projectOutput("projectStar", p, captured)
}

// UnstarInput defines parameters for unstarring a project.
type UnstarInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// Unstar removes the star from a project for the authenticated user.
func Unstar(ctx context.Context, client *gitlabclient.Client, input UnstarInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("projectUnstar: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	p, _, err := client.GL().Projects.UnstarProject(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("projectUnstar", err, http.StatusNotModified,
			"project is not currently starred by the authenticated user. Nothing to unstar")
	}
	return projectOutput("projectUnstar", p, captured)
}

// ---------------------------------------------------------------------------
// Archive / Unarchive
// ---------------------------------------------------------------------------.

// ArchiveInput defines parameters for archiving a project.
type ArchiveInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// Archive sets a project to archived (read-only) state.
func Archive(ctx context.Context, client *gitlabclient.Client, input ArchiveInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("projectArchive: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	p, _, err := client.GL().Projects.ArchiveProject(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint("projectArchive", err, "only project owners can archive projects")
		}
		return Output{}, toolutil.WrapErrWithMessage("projectArchive", err)
	}
	return projectOutput("projectArchive", p, captured)
}

// UnarchiveInput defines parameters for unarchiving a project.
type UnarchiveInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// Unarchive removes the archived (read-only) state from a project.
func Unarchive(ctx context.Context, client *gitlabclient.Client, input UnarchiveInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("projectUnarchive: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	p, _, err := client.GL().Projects.UnarchiveProject(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint("projectUnarchive", err, "only project owners can unarchive projects")
		}
		return Output{}, toolutil.WrapErrWithMessage("projectUnarchive", err)
	}
	return projectOutput("projectUnarchive", p, captured)
}

// ---------------------------------------------------------------------------
// List Forks
// ---------------------------------------------------------------------------.

// ListForksInput defines parameters for listing project forks. The forks
// endpoint accepts the same filter set as the project list endpoint
// (ListProjectsOptions), so every filter is surfaced here for 1:1 SDK parity.
type ListForksInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Owned      bool                 `json:"owned,omitempty" jsonschema:"Limit to forks owned by the current user"`
	Search     string               `json:"search,omitempty" jsonschema:"Search query for fork name"`
	Visibility string               `json:"visibility,omitempty" jsonschema:"Filter by visibility (private, internal, public)"`
	OrderBy    string               `json:"order_by,omitempty" jsonschema:"Order by field (id, name, path, created_at, updated_at, last_activity_at, similarity, star_count, or for an administrator repository_size, storage_size, packages_size, wiki_size)"`
	Sort       string               `json:"sort,omitempty" jsonschema:"Sort direction (asc, desc)"`

	// Additional filters (additive 1:1 SDK parity with ListProjectsOptions)
	Archived                 *bool             `json:"archived,omitempty"                    jsonschema:"Filter by archived status (true=only archived, false=only active)"`
	Topic                    string            `json:"topic,omitempty"                       jsonschema:"Filter by topic name"`
	Simple                   bool              `json:"simple,omitempty"                      jsonschema:"Return only limited fields (faster for large result sets)"`
	MinAccessLevel           int               `json:"min_access_level,omitempty"            jsonschema:"Filter by minimum access level (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner)"`
	LastActivityAfter        string            `json:"last_activity_after,omitempty"         jsonschema:"Return forks with last activity after date (ISO 8601 format)"`
	LastActivityBefore       string            `json:"last_activity_before,omitempty"        jsonschema:"Return forks with last activity before date (ISO 8601 format)"`
	Starred                  *bool             `json:"starred,omitempty"                     jsonschema:"Limit to forks starred by the current user"`
	Membership               *bool             `json:"membership,omitempty"                  jsonschema:"Limit to forks where the current user is a member"`
	WithIssuesEnabled        *bool             `json:"with_issues_enabled,omitempty"         jsonschema:"Filter by forks with issues feature enabled"`
	WithMergeRequestsEnabled *bool             `json:"with_merge_requests_enabled,omitempty" jsonschema:"Filter by forks with merge requests enabled"`
	SearchNamespaces         *bool             `json:"search_namespaces,omitempty"           jsonschema:"Include namespace in search"`
	Statistics               *bool             `json:"statistics,omitempty"                  jsonschema:"Include project statistics in response"`
	WithProgrammingLanguage  string            `json:"with_programming_language,omitempty"   jsonschema:"Filter by programming language name"`
	IncludePendingDelete     *bool             `json:"include_pending_delete,omitempty"      jsonschema:"Include forks marked/scheduled for deletion. Default false."`
	IncludeHidden            *bool             `json:"include_hidden,omitempty"              build:"ee" jsonschema:"Include hidden forks in results. Needs GitLab Enterprise Edition"`
	IDAfter                  int64             `json:"id_after,omitempty"                    jsonschema:"Return forks with ID greater than this value"`
	IDBefore                 int64             `json:"id_before,omitempty"                   jsonschema:"Return forks with ID less than this value"`
	TopicID                  int64             `json:"topic_id,omitempty"                    jsonschema:"Return forks having the topic with this ID (admin.topic_list lists the IDs). Unlike topic, which takes names, it takes one topic"`
	UpdatedAfter             string            `json:"updated_after,omitempty"               jsonschema:"Return forks last updated on or after this time (ISO 8601 format)"`
	UpdatedBefore            string            `json:"updated_before,omitempty"              jsonschema:"Return forks last updated on or before this time (ISO 8601 format)"`
	MarkedForDeletionOn      string            `json:"marked_for_deletion_on,omitempty"      jsonschema:"Return forks marked for deletion on this date (YYYY-MM-DD)"`
	Active                   *bool             `json:"active,omitempty"                      jsonschema:"Limit to active (non-archived, non-pending-deletion) forks"`
	Imported                 *bool             `json:"imported,omitempty"                    jsonschema:"Limit to forks imported from an external source by the current user"`
	RepositoryStorage        string            `json:"repository_storage,omitempty"          jsonschema:"Limit to forks on the given repository storage shard (admin only)"`
	WithCustomAttributes     *bool             `json:"with_custom_attributes,omitempty"      jsonschema:"Include custom attributes in the response (admin only)"`
	CustomAttributes         map[string]string `json:"custom_attributes,omitempty"      jsonschema:"Filter projects by custom attribute key/value pairs (admin only). Different from with_custom_attributes, which only controls whether attributes are returned"`

	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// ListForksOutput holds a paginated list of project forks.
type ListForksOutput struct {
	toolutil.HintableOutput
	// Forks and SimpleForks split for the reason [ListOutput] splits: simple
	// switches the entity GitLab renders, and exactly one is present.
	Forks       []Output                  `json:"forks,omitzero"`
	SimpleForks []BasicOutput             `json:"simple_forks,omitzero"`
	Pagination  toolutil.PaginationOutput `json:"pagination"`
}

// buildForkListOpts maps ListForksInput filters onto the shared
// ListProjectsOptions used by the project forks endpoint, delegating to the
// centralized buildUserProjectOpts.
func buildForkListOpts(input ListForksInput) (*gl.ListProjectsOptions, error) {
	return buildUserProjectOpts(input.toFilter())
}

// toFilter copies a ListForksInput into the shared userProjectFilter.
//
//nolint:dupl // Field-by-field copy into the shared filter; structurally parallel to the ListInput/userProjectFilterInput copies by design (distinct top-level MCP input structs, no shared embeddable without flattening JSON schemas).
func (input ListForksInput) toFilter() userProjectFilter {
	return userProjectFilter{
		Search: input.Search, Visibility: input.Visibility, Archived: input.Archived,
		OrderBy: input.OrderBy, Sort: input.Sort, Simple: input.Simple, Owned: input.Owned,
		Topic: input.Topic, MinAccessLevel: input.MinAccessLevel, Starred: input.Starred,
		Membership: input.Membership, WithIssuesEnabled: input.WithIssuesEnabled,
		WithMergeRequestsEnabled: input.WithMergeRequestsEnabled, SearchNamespaces: input.SearchNamespaces,
		Statistics: input.Statistics, WithProgrammingLanguage: input.WithProgrammingLanguage,
		LastActivityAfter: input.LastActivityAfter, LastActivityBefore: input.LastActivityBefore,
		IDAfter: input.IDAfter, IDBefore: input.IDBefore, IncludePendingDelete: input.IncludePendingDelete,
		IncludeHidden: input.IncludeHidden, Active: input.Active, Imported: input.Imported,
		RepositoryStorage: input.RepositoryStorage, WithCustomAttributes: input.WithCustomAttributes,
		CustomAttributes: input.CustomAttributes, TopicID: input.TopicID,
		UpdatedAfter: input.UpdatedAfter, UpdatedBefore: input.UpdatedBefore,
		MarkedForDeletionOn: input.MarkedForDeletionOn,
		PaginationInput:     input.PaginationInput, KeysetPaginationInput: input.KeysetPaginationInput,
	}
}

// ListForks retrieves a paginated list of forks for a project.
func ListForks(ctx context.Context, client *gitlabclient.Client, input ListForksInput) (ListForksOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListForksOutput{}, err
	}
	if input.ProjectID == "" {
		return ListForksOutput{}, errors.New("projectListForks: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	opts, err := buildForkListOpts(input)
	if err != nil {
		return ListForksOutput{}, fmt.Errorf("projectListForks: %w", err)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	forks, resp, err := client.GL().Projects.ListProjectForks(string(input.ProjectID), opts, gl.WithContext(ctx), toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		return ListForksOutput{}, toolutil.WrapErrWithStatusHint("projectListForks", err, http.StatusNotFound,
			"verify the parent project exists with project.get")
	}
	full, basic, err := projectRows("projectListForks", input.Simple, forks, captured)
	if err != nil {
		return ListForksOutput{}, err
	}
	return ListForksOutput{
		Forks:       full,
		SimpleForks: basic,
		Pagination:  toolutil.PaginationFromResponse(resp),
	}, nil
}

// ---------------------------------------------------------------------------
// Get Languages
// ---------------------------------------------------------------------------.

// GetLanguagesInput defines parameters for retrieving project languages.
type GetLanguagesInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// LanguageEntry represents a single programming language and its percentage.
type LanguageEntry struct {
	Name       string  `json:"name"`
	Percentage float32 `json:"percentage"`
}

// LanguagesOutput holds the programming languages detected in a project.
type LanguagesOutput struct {
	toolutil.HintableOutput
	Languages []LanguageEntry `json:"languages"`
}

// GetLanguages retrieves the programming languages used in a project with percentages.
func GetLanguages(ctx context.Context, client *gitlabclient.Client, input GetLanguagesInput) (LanguagesOutput, error) {
	if err := ctx.Err(); err != nil {
		return LanguagesOutput{}, err
	}
	if input.ProjectID == "" {
		return LanguagesOutput{}, errors.New("projectGetLanguages: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	langs, _, err := client.GL().Projects.GetProjectLanguages(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		return LanguagesOutput{}, toolutil.WrapErrWithStatusHint("projectGetLanguages", err, http.StatusNotFound,
			"verify the project exists with project.get; language detection requires repository content (empty repos return no languages)")
	}
	entries := make([]LanguageEntry, 0, len(*langs))
	for name, pct := range *langs {
		entries = append(entries, LanguageEntry{Name: name, Percentage: pct})
	}
	return LanguagesOutput{Languages: entries}, nil
}

// ---------------------------------------------------------------------------
// Project Hooks (Webhooks)
// ---------------------------------------------------------------------------.

// HookOutput represents a project webhook.
type HookOutput struct {
	toolutil.HintableOutput
	ID                        int64              `json:"id"`
	URL                       string             `json:"url"`
	Name                      string             `json:"name,omitempty"`
	Description               string             `json:"description,omitempty"`
	ProjectID                 int64              `json:"project_id"`
	PushEvents                bool               `json:"push_events"`
	PushEventsBranchFilter    string             `json:"push_events_branch_filter,omitempty"`
	IssuesEvents              bool               `json:"issues_events"`
	ConfidentialIssuesEvents  bool               `json:"confidential_issues_events"`
	MergeRequestsEvents       bool               `json:"merge_requests_events"`
	TagPushEvents             bool               `json:"tag_push_events"`
	NoteEvents                bool               `json:"note_events"`
	ConfidentialNoteEvents    bool               `json:"confidential_note_events"`
	JobEvents                 bool               `json:"job_events"`
	PipelineEvents            bool               `json:"pipeline_events"`
	WikiPageEvents            bool               `json:"wiki_page_events"`
	DeploymentEvents          bool               `json:"deployment_events"`
	ReleasesEvents            bool               `json:"releases_events"`
	MilestoneEvents           bool               `json:"milestone_events"`
	FeatureFlagEvents         bool               `json:"feature_flag_events"`
	EmojiEvents               bool               `json:"emoji_events"`
	EnableSSLVerification     bool               `json:"enable_ssl_verification"`
	RepositoryUpdateEvents    bool               `json:"repository_update_events"`
	ResourceAccessTokenEvents bool               `json:"resource_access_token_events"`
	ResourceDeployTokenEvents bool               `json:"resource_deploy_token_events"`
	AlertStatus               string             `json:"alert_status,omitempty"`
	DisabledUntil             string             `json:"disabled_until,omitempty"`
	URLVariables              []HookURLVariable  `json:"url_variables,omitempty"`
	BranchFilterStrategy      string             `json:"branch_filter_strategy,omitempty"`
	CustomWebhookTemplate     string             `json:"custom_webhook_template,omitempty"`
	CustomHeaders             []HookCustomHeader `json:"custom_headers,omitempty"`
	VulnerabilityEvents       bool               `json:"vulnerability_events"`
	TokenPresent              bool               `json:"token_present"`
	SigningTokenPresent       bool               `json:"signing_token_present"`
	CreatedAt                 time.Time          `json:"created_at"`
	// DuoFlowCallbackEnabled says whether GitLab Duo flow events are sent to
	// the hook. lib/api/entities/project_hook.rb sends it on every hook from
	// GitLab 19.4 and client-go does not model it, so it is read beside the
	// SDK's fields and is absent from an older instance's answer rather than
	// reported off.
	DuoFlowCallbackEnabled *bool `json:"duo_flow_callback_enabled,omitempty"`
	// HookDeliveryLogging says which deliveries project.hook_event_list can
	// find, sent from 19.7 and read beside the SDK's fields too.
	toolutil.HookDeliveryLogging
}

// HookURLVariable mirrors gl.HookURLVariable, a webhook URL variable. The value
// is masked by the API on read (returned empty) and surfaced for 1:1 parity.
type HookURLVariable struct {
	Key   string `json:"key"`
	Value string `json:"value,omitempty"`
}

// HookCustomHeader mirrors gl.HookCustomHeader, a webhook custom header. The
// value is masked by the API on read (returned empty) and surfaced for 1:1
// parity.
type HookCustomHeader struct {
	Key   string `json:"key"`
	Value string `json:"value,omitempty"`
}

// hookOutputFromGL maps hook output from gl between API and evaluator models.
func hookOutputFromGL(h *gl.ProjectHook) HookOutput {
	out := HookOutput{
		ID:                        h.ID,
		URL:                       h.URL,
		Name:                      h.Name,
		Description:               h.Description,
		ProjectID:                 h.ProjectID,
		PushEvents:                h.PushEvents,
		PushEventsBranchFilter:    h.PushEventsBranchFilter,
		IssuesEvents:              h.IssuesEvents,
		ConfidentialIssuesEvents:  h.ConfidentialIssuesEvents,
		MergeRequestsEvents:       h.MergeRequestsEvents,
		TagPushEvents:             h.TagPushEvents,
		NoteEvents:                h.NoteEvents,
		ConfidentialNoteEvents:    h.ConfidentialNoteEvents,
		JobEvents:                 h.JobEvents,
		PipelineEvents:            h.PipelineEvents,
		WikiPageEvents:            h.WikiPageEvents,
		DeploymentEvents:          h.DeploymentEvents,
		ReleasesEvents:            h.ReleasesEvents,
		MilestoneEvents:           h.MilestoneEvents,
		FeatureFlagEvents:         h.FeatureFlagEvents,
		EmojiEvents:               h.EmojiEvents,
		EnableSSLVerification:     h.EnableSSLVerification,
		RepositoryUpdateEvents:    h.RepositoryUpdateEvents,
		ResourceAccessTokenEvents: h.ResourceAccessTokenEvents,
		ResourceDeployTokenEvents: h.ResourceDeployTokenEvents,
		AlertStatus:               h.AlertStatus,
		URLVariables:              projectHookURLVariablesToOutput(h.URLVariables),
		BranchFilterStrategy:      h.BranchFilterStrategy,
		CustomWebhookTemplate:     h.CustomWebhookTemplate,
		CustomHeaders:             projectHookCustomHeadersToOutput(h.CustomHeaders),
		VulnerabilityEvents:       h.VulnerabilityEvents,
		TokenPresent:              h.TokenPresent,
		SigningTokenPresent:       h.SigningTokenPresent,
	}
	if h.CreatedAt != nil {
		out.CreatedAt = *h.CreatedAt
	}
	if h.DisabledUntil != nil {
		out.DisabledUntil = h.DisabledUntil.Format(time.RFC3339)
	}
	return out
}

func projectHookURLVariablesToOutput(variables []gl.HookURLVariable) []HookURLVariable {
	if len(variables) == 0 {
		return nil
	}
	out := make([]HookURLVariable, len(variables))
	for i, variable := range variables {
		// Value is intentionally masked: webhook URL-variable values are
		// secret-bearing and never surfaced. The field exists for 1:1 SDK
		// shape parity but is left empty.
		out[i] = HookURLVariable{Key: variable.Key}
	}
	return out
}

func projectHookCustomHeadersToOutput(headers []*gl.HookCustomHeader) []HookCustomHeader {
	if len(headers) == 0 {
		return nil
	}
	out := make([]HookCustomHeader, 0, len(headers))
	for _, header := range headers {
		if header == nil {
			continue
		}
		// Value is intentionally masked: custom-header values are
		// secret-bearing and never surfaced. The field exists for 1:1 SDK
		// shape parity but is left empty.
		out = append(out, HookCustomHeader{Key: header.Key})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// projectHookAPI is a project hook as GitLab answers it: client-go's
// ProjectHook, duo_flow_callback_enabled, which GitLab 19.4 added, and the two
// delivery logging keys GitLab 19.7 added, none of which ProjectHook models.
type projectHookAPI struct {
	gl.ProjectHook
	DuoFlowCallbackEnabled *bool `json:"duo_flow_callback_enabled"`
	toolutil.HookDeliveryLogging
}

func projectHooksPath(projectID string) string {
	return fmt.Sprintf("projects/%s/hooks", gl.PathEscape(projectID))
}

func projectHookPath(projectID string, hookID int64) string {
	return fmt.Sprintf("%s/%d", projectHooksPath(projectID), hookID)
}

// doProjectRequest issues one raw REST request under the project scope and
// decodes the body into T. The webhook reads use it for the fields
// gl.ProjectHook does not carry, and the fork-relation handler for a response
// client-go declares the wrong type for.
func doProjectRequest[T any](ctx context.Context, client *gitlabclient.Client, method, path string, opts any) (T, *gl.Response, error) {
	var out T
	req, err := client.GL().NewRequest(method, path, opts, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return out, nil, err
	}
	resp, err := client.GL().Do(req, &out)
	return out, resp, err
}

func hookOutputFromAPI(h *projectHookAPI) HookOutput {
	out := hookOutputFromGL(&h.ProjectHook)
	out.DuoFlowCallbackEnabled = h.DuoFlowCallbackEnabled
	out.HookDeliveryLogging = h.HookDeliveryLogging
	return out
}

// ListHooksInput defines parameters for listing project webhooks.
type ListHooksInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	toolutil.PaginationInput
}

// ListHooksOutput holds a paginated list of project webhooks.
type ListHooksOutput struct {
	toolutil.HintableOutput
	Hooks      []HookOutput              `json:"hooks"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListHooks retrieves all webhooks for a project.
func ListHooks(ctx context.Context, client *gitlabclient.Client, input ListHooksInput) (ListHooksOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListHooksOutput{}, err
	}
	if input.ProjectID == "" {
		return ListHooksOutput{}, errors.New("projectListHooks: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	opts := &gl.ListProjectHooksOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	hooks, resp, err := doProjectRequest[[]projectHookAPI](ctx, client, http.MethodGet, projectHooksPath(string(input.ProjectID)), opts)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return ListHooksOutput{}, toolutil.WrapErrWithHint("projectListHooks", err,
				"only Maintainers and Owners can list project webhooks. Verify your role with project.members")
		}
		return ListHooksOutput{}, toolutil.WrapErrWithStatusHint("projectListHooks", err, http.StatusNotFound,
			hintVerifyProjectExists)
	}
	out := make([]HookOutput, 0, len(hooks))
	for i := range hooks {
		out = append(out, hookOutputFromAPI(&hooks[i]))
	}
	return ListHooksOutput{Hooks: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// GetHookInput defines parameters for getting a single project webhook.
type GetHookInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	HookID    int64                `json:"hook_id" jsonschema:"Webhook ID,required"`
}

// GetHook retrieves a single project webhook by ID.
func GetHook(ctx context.Context, client *gitlabclient.Client, input GetHookInput) (HookOutput, error) {
	if err := ctx.Err(); err != nil {
		return HookOutput{}, err
	}
	if input.ProjectID == "" {
		return HookOutput{}, errors.New("projectGetHook: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	if input.HookID == 0 {
		return HookOutput{}, errors.New("projectGetHook: hook_id is required. Use project.hook_list to find webhook IDs for the project")
	}
	h, _, err := doProjectRequest[projectHookAPI](ctx, client, http.MethodGet, projectHookPath(string(input.ProjectID), input.HookID), nil)
	if err != nil {
		return HookOutput{}, toolutil.WrapErrWithStatusHint("projectGetHook", err, http.StatusNotFound,
			"webhook may have been deleted. Use project.hook_list to find current hook_id values")
	}
	return hookOutputFromAPI(&h), nil
}

// HookOptionsInput defines common project webhook settings shared by add and edit operations.
type HookOptionsInput struct {
	Name                      *string `json:"name,omitempty" jsonschema:"Webhook name. On an edit, pass an empty string to remove it. Omit the field to leave it untouched"`
	Description               *string `json:"description,omitempty" jsonschema:"Webhook description. On an edit, pass an empty string to remove it. Omit the field to leave it untouched"`
	Token                     *string `json:"token,omitempty" jsonschema:"Secret token for validation. On an edit, pass an empty string to remove it. Omit the field to leave it untouched" secret:"true"`
	SigningToken              string  `json:"signing_token,omitempty" jsonschema:"Write-only signing token for webhook signature validation" secret:"true"`
	PushEventsBranchFilter    *string `json:"push_events_branch_filter,omitempty" jsonschema:"Branch filter for push events. On an edit, pass an empty string to remove it. Omit the field to leave it untouched"`
	CustomWebhookTemplate     *string `json:"custom_webhook_template,omitempty" jsonschema:"Custom webhook payload template. On an edit, pass an empty string to remove it. Omit the field to leave it untouched"`
	BranchFilterStrategy      string  `json:"branch_filter_strategy,omitempty" jsonschema:"How push_events_branch_filter is read. all_branches ignores it"`
	PushEvents                *bool   `json:"push_events,omitempty" jsonschema:"Trigger on push events"`
	IssuesEvents              *bool   `json:"issues_events,omitempty" jsonschema:"Trigger on issue events"`
	ConfidentialIssuesEvents  *bool   `json:"confidential_issues_events,omitempty" jsonschema:"Trigger on confidential issue events"`
	MergeRequestsEvents       *bool   `json:"merge_requests_events,omitempty" jsonschema:"Trigger on merge request events"`
	TagPushEvents             *bool   `json:"tag_push_events,omitempty" jsonschema:"Trigger on tag push events"`
	NoteEvents                *bool   `json:"note_events,omitempty" jsonschema:"Trigger on note/comment events"`
	ConfidentialNoteEvents    *bool   `json:"confidential_note_events,omitempty" jsonschema:"Trigger on confidential note events"`
	JobEvents                 *bool   `json:"job_events,omitempty" jsonschema:"Trigger on CI job events"`
	PipelineEvents            *bool   `json:"pipeline_events,omitempty" jsonschema:"Trigger on pipeline events"`
	WikiPageEvents            *bool   `json:"wiki_page_events,omitempty" jsonschema:"Trigger on wiki page events"`
	DeploymentEvents          *bool   `json:"deployment_events,omitempty" jsonschema:"Trigger on deployment events"`
	ReleasesEvents            *bool   `json:"releases_events,omitempty" jsonschema:"Trigger on release events"`
	MilestoneEvents           *bool   `json:"milestone_events,omitempty" jsonschema:"Trigger on milestone events"`
	FeatureFlagEvents         *bool   `json:"feature_flag_events,omitempty" jsonschema:"Trigger on feature flag events"`
	EmojiEvents               *bool   `json:"emoji_events,omitempty" jsonschema:"Trigger on emoji events"`
	ResourceAccessTokenEvents *bool   `json:"resource_access_token_events,omitempty" jsonschema:"Trigger on resource access token events"`
	ResourceDeployTokenEvents *bool   `json:"resource_deploy_token_events,omitempty" jsonschema:"Trigger on resource deploy token events"`
	VulnerabilityEvents       *bool   `json:"vulnerability_events,omitempty" jsonschema:"Trigger on vulnerability events"`
	EnableSSLVerification     *bool   `json:"enable_ssl_verification,omitempty" jsonschema:"Enable SSL verification for webhook"`

	CustomHeaders []HookCustomHeaderInput `json:"custom_headers,omitempty" jsonschema:"Custom HTTP headers sent with each webhook request (key/value pairs)"`
	URLVariables  []HookURLVariableInput  `json:"url_variables,omitempty" jsonschema:"Values for the {name} placeholders of the webhook URL, one key and value each. On an edit, each one named is set and the hook's other variables are kept"`
}

// HookCustomHeaderInput represents a single custom HTTP header for a webhook.
type HookCustomHeaderInput struct {
	Key   string `json:"key"   jsonschema:"Header name,required"`
	Value string `json:"value" jsonschema:"Header value (write-only. Not returned by the API),required" secret:"true"`
}

// HookURLVariableInput is one value of a webhook URL's {name} placeholders,
// which GitLab substitutes when it delivers. It mirrors gl.HookURLVariable on
// add and edit.
type HookURLVariableInput struct {
	Key   string `json:"key"   jsonschema:"Variable name, as the placeholder in the URL spells it,required"`
	Value string `json:"value" jsonschema:"Variable value (write-only. Masked on read),required" secret:"true"`
}

// AddHookInput defines parameters for adding a webhook to a project.
type AddHookInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	URL       string               `json:"url" jsonschema:"Webhook URL,required" secret:"true"`
	HookOptionsInput
	AddHookDeliveryInput
}

// AddHook adds a webhook to a project.
func AddHook(ctx context.Context, client *gitlabclient.Client, input AddHookInput) (HookOutput, error) {
	if err := ctx.Err(); err != nil {
		return HookOutput{}, err
	}
	if input.ProjectID == "" {
		return HookOutput{}, errors.New("projectAddHook: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	if input.URL == "" {
		return HookOutput{}, errors.New("projectAddHook: url is required. Provide the URL that will receive webhook HTTP POST requests")
	}
	if err := input.requirePairs("projectAddHook"); err != nil {
		return HookOutput{}, err
	}
	opts := addProjectHookOptions(input)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	_, _, err := client.GL().Projects.AddProjectHook(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(hookDelivery(input.DuoFlowCallbackEnabled, input.LogSuccessfulDeliveries, input.LogFailedDeliveries)))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return HookOutput{}, toolutil.WrapErrWithHint("projectAddHook", err,
				"webhook URL must be a reachable HTTP/HTTPS URL (production GitLab requires HTTPS); check that at least one event flag is enabled and the token format is valid")
		}
		return HookOutput{}, toolutil.WrapErrWithStatusHint("projectAddHook", err, http.StatusForbidden,
			"adding webhooks requires at least Maintainer role on the project")
	}
	return writtenHookOutput("projectAddHook", captured)
}

// writtenHookOutput finishes a handler that wrote one hook, which it reads
// whole off the captured answer: client-go decodes it into a ProjectHook,
// which lacks what [projectHookAPI] adds.
func writtenHookOutput(op string, captured *gitlabclient.ResponseCapture) (HookOutput, error) {
	var hook projectHookAPI
	if err := captured.Decode(&hook); err != nil {
		return HookOutput{}, toolutil.WrapErr(op, err)
	}
	return hookOutputFromAPI(&hook), nil
}

func applyProjectHookOptions(url string, input HookOptionsInput, opts *gl.AddProjectHookOptions) {
	if url != "" {
		opts.URL = new(url)
	}
	// The name, description, token, branch filter and custom template go
	// through as given: on an edit an empty one is the caller removing it
	// (issue 1306), and WebHooks::Hook validates a name's length only.
	opts.Name = input.Name
	opts.Description = input.Description
	opts.Token = input.Token
	opts.PushEventsBranchFilter = input.PushEventsBranchFilter
	opts.CustomWebhookTemplate = input.CustomWebhookTemplate
	if input.SigningToken != "" {
		opts.SigningToken = new(input.SigningToken)
	}
	if input.BranchFilterStrategy != "" {
		opts.BranchFilterStrategy = new(input.BranchFilterStrategy)
	}
	if len(input.CustomHeaders) > 0 {
		headers := make([]*gl.HookCustomHeader, 0, len(input.CustomHeaders))
		for _, h := range input.CustomHeaders {
			headers = append(headers, &gl.HookCustomHeader{Key: h.Key, Value: h.Value})
		}
		opts.CustomHeaders = &headers
	}
	for _, v := range input.URLVariables {
		opts.URLVariables = append(opts.URLVariables, gl.HookURLVariable{Key: v.Key, Value: v.Value})
	}
	applyProjectHookEventOptions(input, opts)
}

func applyProjectHookEventOptions(input HookOptionsInput, opts *gl.AddProjectHookOptions) {
	if input.PushEvents != nil {
		opts.PushEvents = input.PushEvents
	}
	if input.IssuesEvents != nil {
		opts.IssuesEvents = input.IssuesEvents
	}
	if input.ConfidentialIssuesEvents != nil {
		opts.ConfidentialIssuesEvents = input.ConfidentialIssuesEvents
	}
	if input.MergeRequestsEvents != nil {
		opts.MergeRequestsEvents = input.MergeRequestsEvents
	}
	if input.TagPushEvents != nil {
		opts.TagPushEvents = input.TagPushEvents
	}
	if input.NoteEvents != nil {
		opts.NoteEvents = input.NoteEvents
	}
	if input.ConfidentialNoteEvents != nil {
		opts.ConfidentialNoteEvents = input.ConfidentialNoteEvents
	}
	if input.JobEvents != nil {
		opts.JobEvents = input.JobEvents
	}
	if input.PipelineEvents != nil {
		opts.PipelineEvents = input.PipelineEvents
	}
	if input.WikiPageEvents != nil {
		opts.WikiPageEvents = input.WikiPageEvents
	}
	if input.DeploymentEvents != nil {
		opts.DeploymentEvents = input.DeploymentEvents
	}
	if input.ReleasesEvents != nil {
		opts.ReleasesEvents = input.ReleasesEvents
	}
	if input.EmojiEvents != nil {
		opts.EmojiEvents = input.EmojiEvents
	}
	if input.ResourceAccessTokenEvents != nil {
		opts.ResourceAccessTokenEvents = input.ResourceAccessTokenEvents
	}
	if input.ResourceDeployTokenEvents != nil {
		opts.ResourceDeployTokenEvents = input.ResourceDeployTokenEvents
	}
	if input.MilestoneEvents != nil {
		opts.MilestoneEvents = input.MilestoneEvents
	}
	if input.FeatureFlagEvents != nil {
		opts.FeatureFlagEvents = input.FeatureFlagEvents
	}
	if input.VulnerabilityEvents != nil {
		opts.VulnerabilityEvents = input.VulnerabilityEvents
	}
	if input.EnableSSLVerification != nil {
		opts.EnableSSLVerification = input.EnableSSLVerification
	}
}

func addProjectHookOptions(input AddHookInput) *gl.AddProjectHookOptions {
	opts := &gl.AddProjectHookOptions{}
	applyProjectHookOptions(input.URL, input.HookOptionsInput, opts)
	return opts
}

func editProjectHookOptions(input EditHookInput) *gl.EditProjectHookOptions {
	addOptions := &gl.AddProjectHookOptions{}
	applyProjectHookOptions(input.URL, input.HookOptionsInput, addOptions)
	editOptions := gl.EditProjectHookOptions(*addOptions)
	return &editOptions
}

// EditHookInput defines parameters for editing a project webhook.
type EditHookInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	HookID    int64                `json:"hook_id" jsonschema:"Webhook ID to edit,required"`
	URL       string               `json:"url,omitempty" jsonschema:"Updated webhook URL" secret:"true"`
	HookOptionsInput
	EditHookDeliveryInput
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms an edit that points the webhook at another URL, removes its token, or replaces a secret that cannot be read back: its token, its signing token, or a URL variable or custom header it already has. Pass true only after the user approves that. Only required when the call does one of those, or sends a URL, a URL variable or a custom header to a webhook that cannot be read. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// EditHook edits an existing project webhook. An edit that redirects the
// webhook or replaces one of its secrets is confirmed first, as
// [confirmHookChange] describes.
func EditHook(ctx context.Context, client *gitlabclient.Client, input EditHookInput) (HookOutput, error) {
	if err := ctx.Err(); err != nil {
		return HookOutput{}, err
	}
	if input.ProjectID == "" {
		return HookOutput{}, errors.New("projectEditHook: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	if input.HookID == 0 {
		return HookOutput{}, errors.New("projectEditHook: hook_id is required. Use project.hook_list to find webhook IDs for the project")
	}
	if err := input.requirePairs("projectEditHook"); err != nil {
		return HookOutput{}, err
	}
	if err := confirmHookChange(ctx, client, "projectEditHook", string(input.ProjectID), input.HookID, input.hookEdit()); err != nil {
		return HookOutput{}, err
	}
	opts := editProjectHookOptions(input)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	_, _, err := client.GL().Projects.EditProjectHook(string(input.ProjectID), input.HookID, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(hookDelivery(input.DuoFlowCallbackEnabled, input.LogSuccessfulDeliveries, input.LogFailedDeliveries)))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return HookOutput{}, toolutil.WrapErrWithHint("projectEditHook", err,
				"updated URL must be valid HTTP/HTTPS; verify token format and event flags")
		}
		return HookOutput{}, toolutil.WrapErrWithStatusHint("projectEditHook", err, http.StatusNotFound,
			"hook may have been deleted. Use project.hook_list to find current hook_id")
	}
	return writtenHookOutput("projectEditHook", captured)
}

// DeleteHookInput defines parameters for deleting a project webhook.
type DeleteHookInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	HookID    int64                `json:"hook_id" jsonschema:"Webhook ID to delete,required"`
}

// DeleteHook deletes a project webhook.
func DeleteHook(ctx context.Context, client *gitlabclient.Client, input DeleteHookInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("projectDeleteHook: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	if input.HookID == 0 {
		return errors.New("projectDeleteHook: hook_id is required. Use project.hook_list to find webhook IDs for the project")
	}
	_, err := client.GL().Projects.DeleteProjectHook(string(input.ProjectID), input.HookID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("projectDeleteHook", err, http.StatusNotFound,
			"hook already deleted or never existed. Use project.hook_list to verify hook_id")
	}
	return nil
}

// TriggerTestHookInput defines parameters for triggering a test webhook event.
type TriggerTestHookInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	HookID    int64                `json:"hook_id" jsonschema:"Webhook ID to test,required"`
	Event     string               `json:"event" jsonschema:"Event type to trigger, one the schema lists, such as push_events, merge_requests_events or pipeline_events,required"`
}

// TriggerTestHookOutput holds the result of triggering a test webhook.
type TriggerTestHookOutput struct {
	toolutil.HintableOutput
	Message string `json:"message"`
}

// TriggerTestHook triggers a test event for a project webhook.
func TriggerTestHook(ctx context.Context, client *gitlabclient.Client, input TriggerTestHookInput) (TriggerTestHookOutput, error) {
	if err := ctx.Err(); err != nil {
		return TriggerTestHookOutput{}, err
	}
	if input.ProjectID == "" {
		return TriggerTestHookOutput{}, errors.New("projectTriggerTestHook: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	if input.HookID == 0 {
		return TriggerTestHookOutput{}, errors.New("projectTriggerTestHook: hook_id is required. Use project.hook_list to find webhook IDs for the project")
	}
	if input.Event == "" {
		return TriggerTestHookOutput{}, errors.New("projectTriggerTestHook: event is required. Valid events: push_events, tag_push_events, issues_events, confidential_issues_events, note_events, merge_requests_events, job_events, pipeline_events, wiki_page_events, releases_events, milestone_events, emoji_events, resource_access_token_events, resource_deploy_token_events, and with GitLab Ultimate vulnerability_events")
	}
	_, err := client.GL().Projects.TriggerTestProjectHook(string(input.ProjectID), input.HookID, gl.ProjectHookEvent(input.Event), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
			return TriggerTestHookOutput{}, toolutil.WrapErrWithHint("projectTriggerTestHook", err,
				"event must be one this hook subscribes to and the project must contain matching content (e.g. issues_events requires at least one issue). Use project.hook_get to inspect enabled events")
		}
		return TriggerTestHookOutput{}, toolutil.WrapErrWithStatusHint("projectTriggerTestHook", err, http.StatusNotFound,
			"hook may have been deleted. Use project.hook_list to verify hook_id")
	}
	return TriggerTestHookOutput{Message: fmt.Sprintf("Test event '%s' triggered for hook %d", input.Event, input.HookID)}, nil
}

// userNames extracts usernames from approval-rule user objects for compact
// Markdown rendering, skipping nil entries.
func userNames(users []*toolutil.BasicUserOutput) []string {
	if len(users) == 0 {
		return nil
	}
	names := make([]string, 0, len(users))
	for _, u := range users {
		if u == nil {
			continue
		}
		names = append(names, u.Username)
	}
	return names
}

// groupNames extracts group names from approval-rule group objects for compact
// Markdown rendering, skipping nil entries.
func groupNames(groups []*ApprovalGroupOutput) []string {
	if len(groups) == 0 {
		return nil
	}
	names := make([]string, 0, len(groups))
	for _, g := range groups {
		if g == nil {
			continue
		}
		names = append(names, g.Name)
	}
	return names
}

// ---------------------------------------------------------------------------
// ListUserProjects — list projects owned by a user
// ---------------------------------------------------------------------------.

// ListUserProjectsInput defines parameters for listing projects owned by a specific user.
type ListUserProjectsInput struct {
	UserID toolutil.StringOrInt `json:"user_id" jsonschema:"User ID or username,required"`
	userProjectFilter
}

// ListUserProjects lists projects owned by the given user.
func ListUserProjects(ctx context.Context, client *gitlabclient.Client, input ListUserProjectsInput) (ListOutput, error) {
	return listUserScopedProjects(ctx, input.UserID, "projectListUserProjects", "projectListUserProjects: user_id is required. Use user.get to find the user ID",
		"user not found - use user.get to verify user_id (numeric ID or exact username)", input.userProjectFilter,
		client.GL().Projects.ListUserProjects)
}

func listUserScopedProjects(ctx context.Context, userID toolutil.StringOrInt, operation, missingUserMsg, notFoundHint string, filters userProjectFilter, list func(any, *gl.ListProjectsOptions, ...gl.RequestOptionFunc) ([]*gl.Project, *gl.Response, error)) (ListOutput, error) {
	if userID == "" {
		return ListOutput{}, errors.New(missingUserMsg)
	}
	opts, err := buildUserProjectOpts(filters)
	if err != nil {
		return ListOutput{}, fmt.Errorf("%s: %w", operation, err)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	projects, resp, err := list(string(userID), opts, gl.WithContext(ctx), toolutil.KeysetContinuation(filters.KeysetPaginationInput))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint(operation, err, http.StatusNotFound, notFoundHint)
	}
	full, basic, err := projectRows(operation, filters.Simple, projects, captured)
	if err != nil {
		return ListOutput{}, err
	}
	return ListOutput{Projects: full, SimpleProjects: basic, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ---------------------------------------------------------------------------
// ListProjectUsers — list users of a project
// ---------------------------------------------------------------------------.

// ProjectUserOutput represents a project user. It is an alias rather than a
// copy because the route presents API::Entities::UserBasic, which
// [toolutil.UserBasicOutput] already declares key for key, and a second
// declaration of one entity is how locked and public_email went missing here
// in the first place.
type ProjectUserOutput = toolutil.UserBasicOutput

// projectUserOutputFromGL maps project user output from gl between API and
// evaluator models, taking locked and public_email from the captured answer
// because client-go's ProjectUser models neither.
func projectUserOutputFromGL(u *gl.ProjectUser, extra toolutil.UserBasicExtra) ProjectUserOutput {
	return ProjectUserOutput{
		ID:          u.ID,
		Name:        u.Name,
		Username:    u.Username,
		State:       u.State,
		AvatarURL:   u.AvatarURL,
		WebURL:      u.WebURL,
		Locked:      extra.Locked,
		PublicEmail: extra.PublicEmail,
	}
}

// ListProjectUsersInput defines parameters for listing users of a project.
type ListProjectUsersInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Search    string               `json:"search,omitempty"   jsonschema:"Search by name or username"`
	SkipUsers []int64              `json:"skip_users,omitempty" jsonschema:"User IDs to leave out of the list"`
	toolutil.PaginationInput
}

// ListProjectUsersOutput holds a paginated list of project users.
type ListProjectUsersOutput struct {
	toolutil.HintableOutput
	Users      []ProjectUserOutput       `json:"users"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListProjectUsers lists users who are members of the given project.
func ListProjectUsers(ctx context.Context, client *gitlabclient.Client, input ListProjectUsersInput) (ListProjectUsersOutput, error) {
	if input.ProjectID == "" {
		return ListProjectUsersOutput{}, errors.New("projectListUsers: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	opts := &gl.ListProjectUserOptions{SkipUsers: input.SkipUsers}
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	users, resp, err := client.GL().Projects.ListProjectsUsers(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListProjectUsersOutput{}, toolutil.WrapErrWithStatusHint("projectListUsers", err, http.StatusNotFound,
			hintVerifyProjectExists)
	}
	extras, err := toolutil.CapturedUserBasics(captured, len(users))
	if err != nil {
		return ListProjectUsersOutput{}, toolutil.WrapErr("projectListUsers", err)
	}
	out := make([]ProjectUserOutput, len(users))
	for i, u := range users {
		out[i] = projectUserOutputFromGL(u, extras[i])
	}
	return ListProjectUsersOutput{
		Users:      out,
		Pagination: toolutil.PaginationFromResponse(resp),
	}, nil
}

// ---------------------------------------------------------------------------
// ListProjectGroups — list ancestor groups of a project
// ---------------------------------------------------------------------------.

// ProjectGroupOutput represents a group associated with a project.
type ProjectGroupOutput struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url,omitempty"`
	WebURL    string `json:"web_url,omitempty"`
	FullName  string `json:"full_name"`
	FullPath  string `json:"full_path"`
}

// projectGroupOutputFromGL maps project group output from gl between API and evaluator models.
func projectGroupOutputFromGL(g *gl.ProjectGroup) ProjectGroupOutput {
	return ProjectGroupOutput{
		ID:        g.ID,
		Name:      g.Name,
		AvatarURL: g.AvatarURL,
		WebURL:    g.WebURL,
		FullName:  g.FullName,
		FullPath:  g.FullPath,
	}
}

// ListProjectGroupsInput defines parameters for listing a project's ancestor groups.
type ListProjectGroupsInput struct {
	ProjectID            toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Search               string               `json:"search,omitempty"              jsonschema:"Search by group name"`
	WithShared           *bool                `json:"with_shared,omitempty"         jsonschema:"Include shared groups (default true)"`
	SharedVisibleOnly    *bool                `json:"shared_visible_only,omitempty" jsonschema:"Only show shared groups visible to the current user"`
	SkipGroups           []int64              `json:"skip_groups,omitempty"         jsonschema:"Array of group IDs to exclude"`
	SharedMinAccessLevel int                  `json:"shared_min_access_level,omitempty" jsonschema:"Filter by minimum access level (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner)"`
	toolutil.PaginationInput
}

// ListProjectGroupsOutput holds a paginated list of project groups.
type ListProjectGroupsOutput struct {
	toolutil.HintableOutput
	Groups     []ProjectGroupOutput      `json:"groups"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListProjectGroups lists the ancestor groups of the given project.
func ListProjectGroups(ctx context.Context, client *gitlabclient.Client, input ListProjectGroupsInput) (ListProjectGroupsOutput, error) {
	if input.ProjectID == "" {
		return ListProjectGroupsOutput{}, errors.New("projectListGroups: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	opts := &gl.ListProjectGroupOptions{}
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	if input.WithShared != nil {
		opts.WithShared = input.WithShared
	}
	if input.SharedVisibleOnly != nil {
		opts.SharedVisibleOnly = input.SharedVisibleOnly
	}
	if input.SharedMinAccessLevel > 0 {
		opts.SharedMinAccessLevel = new(gl.AccessLevelValue(input.SharedMinAccessLevel))
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	// The option struct would repeat skip_groups as a bare key once per group,
	// of which GitLab reads the last, so the list is sent as skip_groups[].
	groups, resp, err := client.GL().Projects.ListProjectsGroups(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"skip_groups": input.SkipGroups}))
	if err != nil {
		return ListProjectGroupsOutput{}, toolutil.WrapErrWithStatusHint("projectListGroups", err, http.StatusNotFound,
			hintVerifyProjectExists)
	}
	out := make([]ProjectGroupOutput, len(groups))
	for i, g := range groups {
		out[i] = projectGroupOutputFromGL(g)
	}
	return ListProjectGroupsOutput{
		Groups:     out,
		Pagination: toolutil.PaginationFromResponse(resp),
	}, nil
}

// ---------------------------------------------------------------------------
// ListProjectStarrers — list users who starred a project
// ---------------------------------------------------------------------------.

// StarrerOutput represents a user who starred a project.
type StarrerOutput struct {
	StarredSince string            `json:"starred_since"`
	User         ProjectUserOutput `json:"user"`
}

// ListProjectStarrersInput defines parameters for listing project starrers.
type ListProjectStarrersInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Search    string               `json:"search,omitempty"   jsonschema:"Search by name or username"`
	toolutil.PaginationInput
}

// ListProjectStarrersOutput holds a paginated list of project starrers.
type ListProjectStarrersOutput struct {
	toolutil.HintableOutput
	Starrers   []StarrerOutput           `json:"starrers"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListProjectStarrers lists users who have starred the given project.
func ListProjectStarrers(ctx context.Context, client *gitlabclient.Client, input ListProjectStarrersInput) (ListProjectStarrersOutput, error) {
	if input.ProjectID == "" {
		return ListProjectStarrersOutput{}, errors.New("projectListStarrers: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	opts := &gl.ListProjectStarrersOptions{}
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	starrers, resp, err := client.GL().Projects.ListProjectStarrers(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListProjectStarrersOutput{}, toolutil.WrapErrWithStatusHint("projectListStarrers", err, http.StatusNotFound,
			hintVerifyProjectExists)
	}
	extras, err := toolutil.CapturedNestedUserBasics(captured, len(starrers))
	if err != nil {
		return ListProjectStarrersOutput{}, toolutil.WrapErr("projectListStarrers", err)
	}
	out := make([]StarrerOutput, len(starrers))
	for i, s := range starrers {
		out[i] = StarrerOutput{
			StarredSince: s.StarredSince.Format(time.RFC3339),
			User:         projectUserOutputFromGL(&s.User, extras[i]),
		}
	}
	return ListProjectStarrersOutput{
		Starrers:   out,
		Pagination: toolutil.PaginationFromResponse(resp),
	}, nil
}

// ---------------------------------------------------------------------------
// ShareProjectWithGroup
// ---------------------------------------------------------------------------.

// ShareProjectInput defines parameters for sharing a project with a group.
type ShareProjectInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"   jsonschema:"Project ID or URL-encoded path,required"`
	GroupID     int64                `json:"group_id"     jsonschema:"Group ID to share with,required"`
	GroupAccess int                  `json:"group_access" jsonschema:"Access level the members of the group gain on the project (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner). A project grants no other level,required"`
	ExpiresAt   string               `json:"expires_at,omitempty" jsonschema:"Expiration date for the share (YYYY-MM-DD)"`
	// MemberRoleID is dropped without a word where custom roles cannot be
	// assigned to a group link, which is GitLab.com unless a feature flag is
	// on, and any instance below Ultimate.
	MemberRoleID int64 `json:"member_role_id,omitempty" tier:"ultimate" jsonschema:"ID of the custom role the members of the group get on the project, whose base access level is group_access (Ultimate). GitLab.com drops it, and the answer's member_role_id says whether it was applied"`
}

// ShareProjectOutput holds the result of sharing a project: the sentence this
// server composes, and the link GitLab created (Entities::ProjectGroupLink),
// which client-go's ShareProjectWithGroup does not decode and is read from the
// captured response (ADR-0021). member_role_id is sent when the project
// can carry a custom role on the link, which is an Ultimate feature.
type ShareProjectOutput struct {
	toolutil.HintableOutput
	Message      string `json:"message"`
	ID           int64  `json:"id,omitempty"`
	ProjectID    int64  `json:"project_id,omitempty"`
	GroupID      int64  `json:"group_id,omitempty"`
	GroupAccess  int    `json:"group_access,omitempty"`
	AccessRole   string `json:"access_role,omitempty"`
	ExpiresAt    string `json:"expires_at,omitempty"`
	MemberRoleID int64  `json:"member_role_id,omitempty" tier:"ultimate"`
}

// shareLink is the link a project share answers with, as
// lib/api/entities/project_group_link.rb and its EE prepend render it.
type shareLink struct {
	ID           int64  `json:"id"`
	ProjectID    int64  `json:"project_id"`
	GroupID      int64  `json:"group_id"`
	GroupAccess  int    `json:"group_access"`
	ExpiresAt    string `json:"expires_at"`
	MemberRoleID int64  `json:"member_role_id"`
}

// ShareProjectWithGroup shares a project with the given group.
func ShareProjectWithGroup(ctx context.Context, client *gitlabclient.Client, input ShareProjectInput) (ShareProjectOutput, error) {
	if input.ProjectID == "" {
		return ShareProjectOutput{}, errors.New("projectShareWithGroup: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	if input.GroupID == 0 {
		return ShareProjectOutput{}, errors.New("projectShareWithGroup: group_id is required. Use group.list to find the group ID")
	}
	if input.GroupAccess == 0 {
		return ShareProjectOutput{}, errors.New("projectShareWithGroup: group_access is required. Valid levels: " + toolutil.ProjectAccessLevels.Choices())
	}
	// The expiry used to be forwarded as written, so a value that is not a
	// date reached GitLab and came back as its 400 (issue 1308).
	expiresAt, err := toolutil.ParseDateFieldString("expires_at", input.ExpiresAt)
	if err != nil {
		return ShareProjectOutput{}, fmt.Errorf("projectShareWithGroup: %w", err)
	}
	opts := &gl.ShareWithGroupOptions{
		GroupID:     new(input.GroupID),
		GroupAccess: new(gl.AccessLevelValue(input.GroupAccess)),
		ExpiresAt:   expiresAt,
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	_, err = client.GL().Projects.ShareProjectWithGroup(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"member_role_id": input.MemberRoleID}))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return ShareProjectOutput{}, toolutil.WrapErrWithHint("projectShareWithGroup", err,
				"group_access must be one of "+toolutil.ProjectAccessLevels.Choices()+"; the project may already be shared with this group. Use project.list_groups to verify")
		}
		return ShareProjectOutput{}, toolutil.WrapErrWithStatusHint("projectShareWithGroup", err, http.StatusNotFound,
			"verify project_id and group_id with project.get and group.get")
	}
	var link shareLink
	if err = captured.Decode(&link); err != nil {
		return ShareProjectOutput{}, toolutil.WrapErr("projectShareWithGroup", err)
	}
	roleName := toolutil.AccessLevelDescription(gl.AccessLevelValue(link.GroupAccess))
	return ShareProjectOutput{
		Message:      fmt.Sprintf("Project %s shared with group %d as %s", input.ProjectID, link.GroupID, roleName),
		ID:           link.ID,
		ProjectID:    link.ProjectID,
		GroupID:      link.GroupID,
		GroupAccess:  link.GroupAccess,
		AccessRole:   roleName,
		ExpiresAt:    link.ExpiresAt,
		MemberRoleID: link.MemberRoleID,
	}, nil
}

// ---------------------------------------------------------------------------
// DeleteSharedProjectFromGroup
// ---------------------------------------------------------------------------.

// DeleteSharedGroupInput defines parameters for removing a group share from a project.
type DeleteSharedGroupInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	GroupID   int64                `json:"group_id"   jsonschema:"Group ID to remove from project sharing,required"`
}

// DeleteSharedProjectFromGroup removes a shared group link from a project.
func DeleteSharedProjectFromGroup(ctx context.Context, client *gitlabclient.Client, input DeleteSharedGroupInput) error {
	if input.ProjectID == "" {
		return errors.New("projectDeleteSharedGroup: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	if input.GroupID == 0 {
		return errors.New("projectDeleteSharedGroup: group_id is required. Use project.list_groups to find shared group IDs")
	}
	_, err := client.GL().Projects.DeleteSharedProjectFromGroup(string(input.ProjectID), input.GroupID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("projectDeleteSharedGroup", err, http.StatusNotFound,
			"group is not currently shared with this project. Use project.list_groups to verify")
	}
	return nil
}

// ---------------------------------------------------------------------------
// ListInvitedGroups — list groups invited to a project
// ---------------------------------------------------------------------------.

// ListInvitedGroupsInput defines parameters for listing groups invited to a project.
type ListInvitedGroupsInput struct {
	ProjectID            toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Search               string               `json:"search,omitempty"          jsonschema:"Search by group name"`
	MinAccessLevel       int                  `json:"min_access_level,omitempty" jsonschema:"Filter by minimum access level (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner)"`
	Relation             []string             `json:"relation,omitempty"            jsonschema:"Filter by group relation to the project: a group invited to it directly, or inherited from a group above it"`
	WithCustomAttributes *bool                `json:"with_custom_attributes,omitempty" jsonschema:"Include custom attributes in the response (admin only)"`
	toolutil.PaginationInput
}

// ListInvitedGroups lists groups that have been invited to the given project.
func ListInvitedGroups(ctx context.Context, client *gitlabclient.Client, input ListInvitedGroupsInput) (ListProjectGroupsOutput, error) {
	if input.ProjectID == "" {
		return ListProjectGroupsOutput{}, errors.New("projectListInvitedGroups: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	opts := &gl.ListProjectInvitedGroupOptions{}
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	if input.MinAccessLevel > 0 {
		opts.MinAccessLevel = new(gl.AccessLevelValue(input.MinAccessLevel))
	}
	if input.WithCustomAttributes != nil {
		opts.WithCustomAttributes = input.WithCustomAttributes
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	// Sent as relation[] for the reason skip_groups is in ListProjectGroups.
	groups, resp, err := client.GL().Projects.ListProjectsInvitedGroups(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"relation": input.Relation}))
	if err != nil {
		return ListProjectGroupsOutput{}, toolutil.WrapErrWithStatusHint("projectListInvitedGroups", err, http.StatusNotFound,
			hintVerifyProjectExists)
	}
	out := make([]ProjectGroupOutput, len(groups))
	for i, g := range groups {
		out[i] = projectGroupOutputFromGL(g)
	}
	return ListProjectGroupsOutput{
		Groups:     out,
		Pagination: toolutil.PaginationFromResponse(resp),
	}, nil
}

// ---------------------------------------------------------------------------
// ListUserContributedProjects — list projects a user has contributed to
// ---------------------------------------------------------------------------.

// ListUserContributedProjectsInput defines parameters for listing contributed
// projects: the params GET /users/:user_id/contributed_projects reads (issue
// 1838). The route declares order_by, sort, simple and the pagination alone
// (lib/api/projects.rb, at v19.5.0-ee), and builds ContributedProjectsFinder
// without params, so the finder filters by none of the user-scoped filters
// the owned and starred lists take ([userProjectFilterInput]); sent, they
// came back as an unfiltered list with no error.
//
// Four more are read although the route does not declare them: the
// present_projects it answers with reads statistics, imported and
// with_programming_language in apply_filters, and with_custom_attributes in
// API::Helpers::CustomAttributes, from Grape's params, which hold every param
// the request carries. A probe of GitLab.com on 17 November 2026 answered the
// first three as the code reads them. Grape hands an undeclared param on as
// the string it was sent, so "false" reads as true there (that probe answered
// statistics=false with statistics, and imported=false with the imported
// list): the three switches are plain bools, sent only when true.
//
// It offers no pagination or page_token: GitLab serves the route a keyset
// page and writes an id_before or id_after into its next link, but the finder
// never reads either, so the link answers the first page again. The list is
// read on with page and per_page.
type ListUserContributedProjectsInput struct {
	UserID                  toolutil.StringOrInt `json:"user_id"                             jsonschema:"User ID or username,required"`
	OrderBy                 string               `json:"order_by,omitempty"                  jsonschema:"Order by field (id, name, path, created_at, updated_at, last_activity_at, star_count, or for an administrator repository_size, storage_size, packages_size, wiki_size)"`
	Sort                    string               `json:"sort,omitempty"                      jsonschema:"Sort direction (asc, desc)"`
	Simple                  bool                 `json:"simple,omitempty"                    jsonschema:"Return only limited fields (faster)"`
	Statistics              bool                 `json:"statistics,omitempty"                jsonschema:"Include project statistics in response"`
	Imported                bool                 `json:"imported,omitempty"                  jsonschema:"Limit to projects imported from an external source by the current user"`
	WithProgrammingLanguage string               `json:"with_programming_language,omitempty" jsonschema:"Filter by programming language name"`
	WithCustomAttributes    bool                 `json:"with_custom_attributes,omitempty"    jsonschema:"Include custom attributes in the response (admin only)"`
	toolutil.PaginationInput
}

// ListUserContributedProjects lists projects a specific user has contributed
// to, by offset pages, in the order the call names, sending each switch only
// when it is true, since GitLab reads an undeclared false as true there.
func ListUserContributedProjects(ctx context.Context, client *gitlabclient.Client, input ListUserContributedProjectsInput) (ListOutput, error) {
	filter := userProjectFilter{
		OrderBy: input.OrderBy, Sort: input.Sort, Simple: input.Simple, PaginationInput: input.PaginationInput,
		WithProgrammingLanguage: input.WithProgrammingLanguage,
		Statistics:              trueOrNil(input.Statistics),
		Imported:                trueOrNil(input.Imported),
		WithCustomAttributes:    trueOrNil(input.WithCustomAttributes),
	}
	return listUserScopedProjects(ctx, input.UserID, "projectListUserContributed", "projectListUserContributed: user_id is required. Use user.get to find the user ID",
		"user not found - use user.get to verify user_id", filter,
		client.GL().Projects.ListUserContributedProjects)
}

// trueOrNil is a pointer to true for a switch that is on, and nil for one
// that is off, which leaves the param out of the request: a route that reads
// a param it does not declare takes it as the string sent, and "false" is
// true to Ruby.
func trueOrNil(on bool) *bool {
	if !on {
		return nil
	}
	return new(true)
}

// ---------------------------------------------------------------------------
// ListUserStarredProjects — list projects a user has starred
// ---------------------------------------------------------------------------.

// ListUserStarredProjectsInput defines parameters for listing starred projects.
type ListUserStarredProjectsInput struct {
	UserID toolutil.StringOrInt `json:"user_id" jsonschema:"User ID or username,required"`
	userProjectFilter
}

// ListUserStarredProjects lists projects starred by a specific user.
func ListUserStarredProjects(ctx context.Context, client *gitlabclient.Client, input ListUserStarredProjectsInput) (ListOutput, error) {
	return listUserScopedProjects(ctx, input.UserID, "projectListUserStarred", "projectListUserStarred: user_id is required. Use user.get to find the user ID",
		"user not found - use user.get to verify user_id", input.userProjectFilter,
		client.GL().Projects.ListUserStarredProjects)
}

// userProjectFilterInput is the embeddable, JSON-schema-bearing filter set
// of the user-scoped project lists that read filters (owned, starred).
// Their routes take the full ListProjectsOptions filter set, which it
// surfaces for 1:1 SDK parity, but for the repository and wiki checksum
// filters: Enterprise Edition declares both and no finder reads either
// (EE::API::Helpers#project_finder_params_ee, at v19.5.0-ee), so they are
// offered by no project list (issue 1240). The contributed route's finder
// reads none of them, and its input offers the params the route reads
// instead (see [ListUserContributedProjectsInput]), handing them to the
// shared builder through this struct.
//
// It carries offset pagination alone. The owned and starred lists, which
// GitLab pages by keyset in id order, embed it through [userProjectFilter],
// which adds pagination and page_token.
type userProjectFilterInput struct {
	Search                   string            `json:"search,omitempty"             jsonschema:"Search query for project name"`
	Visibility               string            `json:"visibility,omitempty"         jsonschema:"Filter by visibility (private, internal, public)"`
	Archived                 *bool             `json:"archived,omitempty"           jsonschema:"Filter by archived status (true=only archived, false=only active)"`
	OrderBy                  string            `json:"order_by,omitempty"           jsonschema:"Order by field (id, name, path, created_at, updated_at, last_activity_at, similarity, star_count, or for an administrator repository_size, storage_size, packages_size, wiki_size)"`
	Sort                     string            `json:"sort,omitempty"               jsonschema:"Sort direction (asc, desc)"`
	Simple                   bool              `json:"simple,omitempty"             jsonschema:"Return only limited fields (faster)"`
	Owned                    bool              `json:"owned,omitempty"              jsonschema:"Limit to projects explicitly owned by the current user"`
	Topic                    string            `json:"topic,omitempty"              jsonschema:"Filter by topic name"`
	MinAccessLevel           int               `json:"min_access_level,omitempty"   jsonschema:"Filter by minimum access level (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner)"`
	Starred                  *bool             `json:"starred,omitempty"            jsonschema:"Limit to projects starred by the current user"`
	Membership               *bool             `json:"membership,omitempty"         jsonschema:"Limit to projects where the current user is a member"`
	WithIssuesEnabled        *bool             `json:"with_issues_enabled,omitempty"         jsonschema:"Filter by projects with issues feature enabled"`
	WithMergeRequestsEnabled *bool             `json:"with_merge_requests_enabled,omitempty" jsonschema:"Filter by projects with merge requests enabled"`
	SearchNamespaces         *bool             `json:"search_namespaces,omitempty"  jsonschema:"Include namespace in search"`
	Statistics               *bool             `json:"statistics,omitempty"         jsonschema:"Include project statistics in response"`
	WithProgrammingLanguage  string            `json:"with_programming_language,omitempty"   jsonschema:"Filter by programming language name"`
	LastActivityAfter        string            `json:"last_activity_after,omitempty"         jsonschema:"Return projects with last activity after date (ISO 8601 format)"`
	LastActivityBefore       string            `json:"last_activity_before,omitempty"        jsonschema:"Return projects with last activity before date (ISO 8601 format)"`
	IDAfter                  int64             `json:"id_after,omitempty"           jsonschema:"Return projects with ID greater than this value"`
	IDBefore                 int64             `json:"id_before,omitempty"          jsonschema:"Return projects with ID less than this value"`
	TopicID                  int64             `json:"topic_id,omitempty"           jsonschema:"Return projects having the topic with this ID (admin.topic_list lists the IDs). Unlike topic, which takes names, it takes one topic"`
	UpdatedAfter             string            `json:"updated_after,omitempty"      jsonschema:"Return projects last updated on or after this time (ISO 8601 format)"`
	UpdatedBefore            string            `json:"updated_before,omitempty"     jsonschema:"Return projects last updated on or before this time (ISO 8601 format)"`
	MarkedForDeletionOn      string            `json:"marked_for_deletion_on,omitempty"      jsonschema:"Return projects marked for deletion on this date (YYYY-MM-DD)"`
	IncludePendingDelete     *bool             `json:"include_pending_delete,omitempty"      jsonschema:"Include projects marked/scheduled for deletion. Default false."`
	IncludeHidden            *bool             `json:"include_hidden,omitempty"     build:"ee" jsonschema:"Include hidden projects in results. Needs GitLab Enterprise Edition"`
	Active                   *bool             `json:"active,omitempty"             jsonschema:"Limit to active (non-archived, non-pending-deletion) projects"`
	Imported                 *bool             `json:"imported,omitempty"           jsonschema:"Limit to projects imported from an external source by the current user"`
	RepositoryStorage        string            `json:"repository_storage,omitempty"          jsonschema:"Limit to projects on the given repository storage shard (admin only)"`
	WithCustomAttributes     *bool             `json:"with_custom_attributes,omitempty"      jsonschema:"Include custom attributes in the response (admin only)"`
	CustomAttributes         map[string]string `json:"custom_attributes,omitempty"     jsonschema:"Filter projects by custom attribute key/value pairs (admin only). Different from with_custom_attributes, which only controls whether attributes are returned"`

	toolutil.PaginationInput
}

// userProjectFilter holds the resolved filter parameters for user-scoped
// project listings: [userProjectFilterInput] with the keyset parameters,
// mirroring the ListProjectsOptions filter set but for the two checksum
// filters no GitLab finder reads. It is what buildUserProjectOpts reads, and
// what the owned and starred lists embed, since GitLab pages both by keyset in
// id order; the contributed list hands it the params its route reads, the
// order, simple, the offset page and four switches and filters it reads
// undeclared, with the keyset half left empty.
//
// Both halves are embedded (not named) so their json tags are promoted,
// matching the filters and the embedded ListOptions of gl.ListProjectsOptions
// for the R-INPUT tag diff.
type userProjectFilter struct {
	userProjectFilterInput
	toolutil.KeysetPaginationInput
}

// errKeysetOrderNotID is what a project list asked for a keyset page in an
// order other than id is answered with, before any request is made. GitLab's
// keyset pager admits a Project relation ordered by id alone
// (Gitlab::Pagination::Keyset.available?, lib/gitlab/pagination/keyset.rb at
// v19.5.0-ee), and these routes default order_by to created_at (sort_params,
// lib/api/projects.rb:168-173), so any other order, the one sent when order_by
// is left out included, is answered with 405 "Keyset pagination is not yet
// available for this type of request" (issue 1165). A page_token is not
// judged: the next link it carries names the order its listing was asked in.
var errKeysetOrderNotID = errors.New("GitLab pages projects by keyset only in id order, and answers any other order_by, its default created_at included, with 405: send order_by=id (sort asc or desc) with pagination=keyset, or leave pagination out and read on in any order with page and per_page")

// buildUserProjectOpts centralizes option building for user-scoped project
// listings, refusing a keyset request in any order but id
// ([errKeysetOrderNotID]), a last-activity or last-update bound that does not
// parse, and a deletion date that is no date.
func buildUserProjectOpts(f userProjectFilter) (*gl.ListProjectsOptions, error) {
	if f.Pagination == "keyset" && f.PageToken == "" && f.OrderBy != "id" {
		return nil, errKeysetOrderNotID
	}
	opts := &gl.ListProjectsOptions{}
	if f.Search != "" {
		opts.Search = new(f.Search)
	}
	if f.Visibility != "" {
		opts.Visibility = new(gl.VisibilityValue(f.Visibility))
	}
	if f.OrderBy != "" {
		opts.OrderBy = new(f.OrderBy)
	}
	if f.Sort != "" {
		opts.Sort = new(f.Sort)
	}
	if f.Simple {
		opts.Simple = new(true)
	}
	if f.Owned {
		opts.Owned = new(true)
	}
	if f.Topic != "" {
		opts.Topic = new(f.Topic)
	}
	if f.MinAccessLevel > 0 {
		opts.MinAccessLevel = new(gl.AccessLevelValue(f.MinAccessLevel))
	}
	if f.WithProgrammingLanguage != "" {
		opts.WithProgrammingLanguage = new(f.WithProgrammingLanguage)
	}
	if f.TopicID > 0 {
		opts.TopicID = new(f.TopicID)
	}
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "last_activity_after", Value: f.LastActivityAfter, Dest: &opts.LastActivityAfter},
		toolutil.TimeInput{Field: "last_activity_before", Value: f.LastActivityBefore, Dest: &opts.LastActivityBefore},
		toolutil.TimeInput{Field: "updated_after", Value: f.UpdatedAfter, Dest: &opts.UpdatedAfter},
		toolutil.TimeInput{Field: "updated_before", Value: f.UpdatedBefore, Dest: &opts.UpdatedBefore},
	); err != nil {
		return nil, err
	}
	markedForDeletionOn, err := toolutil.ParseDateField("marked_for_deletion_on", f.MarkedForDeletionOn)
	if err != nil {
		return nil, err
	}
	opts.MarkedForDeletionOn = markedForDeletionOn
	applyUserProjectFilterPtrs(opts, f)
	toolutil.ApplyListOptions(&opts.ListOptions, f.PaginationInput, f.KeysetPaginationInput)
	return opts, nil
}

// applyUserProjectFilterPtrs sets the optional boolean-pointer and keyset-bound
// filters shared with the project list endpoint.
func applyUserProjectFilterPtrs(opts *gl.ListProjectsOptions, f userProjectFilter) {
	if f.Archived != nil {
		opts.Archived = f.Archived
	}
	if f.Starred != nil {
		opts.Starred = f.Starred
	}
	if f.Membership != nil {
		opts.Membership = f.Membership
	}
	if f.WithIssuesEnabled != nil {
		opts.WithIssuesEnabled = f.WithIssuesEnabled
	}
	if f.WithMergeRequestsEnabled != nil {
		opts.WithMergeRequestsEnabled = f.WithMergeRequestsEnabled
	}
	if f.SearchNamespaces != nil {
		opts.SearchNamespaces = f.SearchNamespaces
	}
	if f.Statistics != nil {
		opts.Statistics = f.Statistics
	}
	if f.IncludePendingDelete != nil {
		opts.IncludePendingDelete = f.IncludePendingDelete
	}
	if f.IncludeHidden != nil {
		opts.IncludeHidden = f.IncludeHidden
	}
	if f.IDAfter > 0 {
		opts.IDAfter = new(f.IDAfter)
	}
	if f.IDBefore > 0 {
		opts.IDBefore = new(f.IDBefore)
	}
	if f.Active != nil {
		opts.Active = f.Active
	}
	if f.Imported != nil {
		opts.Imported = f.Imported
	}
	if f.RepositoryStorage != "" {
		opts.RepositoryStorage = new(f.RepositoryStorage)
	}
	if f.WithCustomAttributes != nil {
		opts.WithCustomAttributes = f.WithCustomAttributes
	}
	// Unguarded because an empty filter sends nothing either way:
	// CustomAttributesFilter encodes one key per entry, so a length check here
	// was a branch no request could tell apart.
	opts.CustomAttributes = gl.CustomAttributesFilter(f.CustomAttributes)
}

// ---------------------------------------------------------------------------
// Push Rules — get, add, edit, delete project push rule configuration
// ---------------------------------------------------------------------------.

// PushRuleOutput represents a project's push rule configuration.
type PushRuleOutput struct {
	toolutil.HintableOutput
	ID                         int64  `json:"id"`
	ProjectID                  int64  `json:"project_id"`
	CommitMessageRegex         string `json:"commit_message_regex,omitempty"`
	CommitMessageNegativeRegex string `json:"commit_message_negative_regex,omitempty"`
	BranchNameRegex            string `json:"branch_name_regex,omitempty"`
	DenyDeleteTag              bool   `json:"deny_delete_tag"`
	MemberCheck                bool   `json:"member_check"`
	PreventSecrets             bool   `json:"prevent_secrets"`
	AuthorEmailRegex           string `json:"author_email_regex,omitempty"`
	FileNameRegex              string `json:"file_name_regex,omitempty"`
	MaxFileSize                int64  `json:"max_file_size"`
	CommitCommitterCheck       bool   `json:"commit_committer_check"`
	CommitCommitterNameCheck   bool   `json:"commit_committer_name_check"`
	RejectUnsignedCommits      bool   `json:"reject_unsigned_commits"`
	RejectNonDCOCommits        bool   `json:"reject_non_dco_commits"`
	CreatedAt                  string `json:"created_at,omitempty"`
}

// pushRuleOutputFromGL maps push rule output from gl between API and evaluator models.
//
// A nil rule maps to the zero output rather than a dereference: GitLab answers
// a project whose rules were deleted with a body of null and a 200, which
// client-go hands back as a nil rule and no error, and the get handler used
// to take the whole process down on it.
func pushRuleOutputFromGL(r *gl.ProjectPushRules) PushRuleOutput {
	if r == nil {
		return PushRuleOutput{}
	}
	out := PushRuleOutput{
		ID:                         r.ID,
		ProjectID:                  r.ProjectID,
		CommitMessageRegex:         r.CommitMessageRegex,
		CommitMessageNegativeRegex: r.CommitMessageNegativeRegex,
		BranchNameRegex:            r.BranchNameRegex,
		DenyDeleteTag:              r.DenyDeleteTag,
		MemberCheck:                r.MemberCheck,
		PreventSecrets:             r.PreventSecrets,
		AuthorEmailRegex:           r.AuthorEmailRegex,
		FileNameRegex:              r.FileNameRegex,
		MaxFileSize:                r.MaxFileSize,
		CommitCommitterCheck:       r.CommitCommitterCheck,
		CommitCommitterNameCheck:   r.CommitCommitterNameCheck,
		RejectUnsignedCommits:      r.RejectUnsignedCommits,
		RejectNonDCOCommits:        r.RejectNonDCOCommits,
	}
	if r.CreatedAt != nil {
		out.CreatedAt = r.CreatedAt.Format(time.RFC3339)
	}
	return out
}

// GetPushRulesInput defines parameters for getting project push rules.
type GetPushRulesInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// GetPushRules retrieves the push rule configuration for a project.
func GetPushRules(ctx context.Context, client *gitlabclient.Client, input GetPushRulesInput) (PushRuleOutput, error) {
	if input.ProjectID == "" {
		return PushRuleOutput{}, errors.New("projectGetPushRules: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	rule, _, err := client.GL().Projects.GetProjectPushRules(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return PushRuleOutput{}, toolutil.WrapErrWithHint("projectGetPushRules", err,
				"no push rules configured on this project, or the feature requires GitLab Premium/Ultimate. Use project.push_rule_add to create one")
		}
		return PushRuleOutput{}, toolutil.WrapErrWithStatusHint("projectGetPushRules", err, http.StatusForbidden,
			"reading push rules requires Premium/Ultimate licensing and at least Maintainer role on the project")
	}
	// A project whose rules were deleted is answered with null and a 200, not
	// a 404, so it arrives here as no rule and no error. It is reported as a
	// not-found, which is what it is and what a caller polling for the delete
	// to land looks for.
	if rule == nil {
		return PushRuleOutput{}, errors.New("projectGetPushRules: push rules not found: none are configured on this project. Use project.push_rule_add to create one")
	}
	return pushRuleOutputFromGL(rule), nil
}

// AddPushRuleInput defines parameters for adding push rules to a project.
type AddPushRuleInput struct {
	ProjectID                  toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	AuthorEmailRegex           string               `json:"author_email_regex,omitempty" jsonschema:"Regex to validate author email addresses"`
	BranchNameRegex            string               `json:"branch_name_regex,omitempty" jsonschema:"Regex to validate branch names"`
	CommitCommitterCheck       *bool                `json:"commit_committer_check,omitempty" jsonschema:"Let users push only commits whose committer email is one of their own verified emails"`
	CommitCommitterNameCheck   *bool                `json:"commit_committer_name_check,omitempty" jsonschema:"Reject commits where committer name does not match user name"`
	CommitMessageNegativeRegex string               `json:"commit_message_negative_regex,omitempty" jsonschema:"Regex that commit messages must NOT match"`
	CommitMessageRegex         string               `json:"commit_message_regex,omitempty" jsonschema:"Regex that commit messages must match"`
	DenyDeleteTag              *bool                `json:"deny_delete_tag,omitempty" jsonschema:"Deny tag deletion"`
	FileNameRegex              string               `json:"file_name_regex,omitempty" jsonschema:"Regex for disallowed file names"`
	MaxFileSize                *int64               `json:"max_file_size,omitempty" jsonschema:"Maximum file size (MB). 0 means unlimited"`
	MemberCheck                *bool                `json:"member_check,omitempty" jsonschema:"Only allow commits from project members"`
	PreventSecrets             *bool                `json:"prevent_secrets,omitempty" jsonschema:"Reject files that are likely to contain secrets"`
	RejectUnsignedCommits      *bool                `json:"reject_unsigned_commits,omitempty" jsonschema:"Reject commits that are not GPG signed"`
	RejectNonDCOCommits        *bool                `json:"reject_non_dco_commits,omitempty" jsonschema:"Reject commits without DCO certification"`
}

// AddPushRule adds push rule configuration to a project.
func AddPushRule(ctx context.Context, client *gitlabclient.Client, input AddPushRuleInput) (PushRuleOutput, error) {
	if input.ProjectID == "" {
		return PushRuleOutput{}, errors.New("projectAddPushRule: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	if !hasAddPushRuleSetting(input) {
		return PushRuleOutput{}, errors.New("projectAddPushRule: at least one push rule setting is required. Include params.commit_message_regex for commit message regex tasks, or another setting such as reject_unsigned_commits, prevent_secrets, branch_name_regex, deny_delete_tag, member_check, or max_file_size")
	}
	opts := &gl.AddProjectPushRuleOptions{}
	if input.AuthorEmailRegex != "" {
		opts.AuthorEmailRegex = new(input.AuthorEmailRegex)
	}
	if input.BranchNameRegex != "" {
		opts.BranchNameRegex = new(input.BranchNameRegex)
	}
	if input.CommitCommitterCheck != nil {
		opts.CommitCommitterCheck = input.CommitCommitterCheck
	}
	if input.CommitCommitterNameCheck != nil {
		opts.CommitCommitterNameCheck = input.CommitCommitterNameCheck
	}
	if input.CommitMessageNegativeRegex != "" {
		opts.CommitMessageNegativeRegex = new(input.CommitMessageNegativeRegex)
	}
	if input.CommitMessageRegex != "" {
		opts.CommitMessageRegex = new(input.CommitMessageRegex)
	}
	if input.DenyDeleteTag != nil {
		opts.DenyDeleteTag = input.DenyDeleteTag
	}
	if input.FileNameRegex != "" {
		opts.FileNameRegex = new(input.FileNameRegex)
	}
	if input.MaxFileSize != nil {
		opts.MaxFileSize = input.MaxFileSize
	}
	if input.MemberCheck != nil {
		opts.MemberCheck = input.MemberCheck
	}
	if input.PreventSecrets != nil {
		opts.PreventSecrets = input.PreventSecrets
	}
	if input.RejectUnsignedCommits != nil {
		opts.RejectUnsignedCommits = input.RejectUnsignedCommits
	}
	if input.RejectNonDCOCommits != nil {
		opts.RejectNonDCOCommits = input.RejectNonDCOCommits
	}
	rule, _, err := client.GL().Projects.AddProjectPushRule(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return PushRuleOutput{}, toolutil.WrapErrWithHint("projectAddPushRule", err,
				"push rules already exist on this project (use project.push_rule_edit to update), one of the regex patterns is invalid, or the feature requires GitLab Premium/Ultimate")
		}
		return PushRuleOutput{}, toolutil.WrapErrWithStatusHint("projectAddPushRule", err, http.StatusForbidden,
			"adding push rules requires Maintainer/Owner role and Premium/Ultimate licensing")
	}
	return pushRuleOutputFromGL(rule), nil
}

func hasAddPushRuleSetting(input AddPushRuleInput) bool {
	return input.AuthorEmailRegex != "" ||
		input.BranchNameRegex != "" ||
		input.CommitCommitterCheck != nil ||
		input.CommitCommitterNameCheck != nil ||
		input.CommitMessageNegativeRegex != "" ||
		input.CommitMessageRegex != "" ||
		input.DenyDeleteTag != nil ||
		input.FileNameRegex != "" ||
		input.MaxFileSize != nil ||
		input.MemberCheck != nil ||
		input.PreventSecrets != nil ||
		input.RejectUnsignedCommits != nil ||
		input.RejectNonDCOCommits != nil
}

// EditPushRuleInput defines parameters for editing push rules on a project.
type EditPushRuleInput struct {
	ProjectID                  toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	AuthorEmailRegex           *string              `json:"author_email_regex,omitempty" jsonschema:"Regex to validate author email addresses"`
	BranchNameRegex            *string              `json:"branch_name_regex,omitempty" jsonschema:"Regex to validate branch names"`
	CommitCommitterCheck       *bool                `json:"commit_committer_check,omitempty" jsonschema:"Let users push only commits whose committer email is one of their own verified emails"`
	CommitCommitterNameCheck   *bool                `json:"commit_committer_name_check,omitempty" jsonschema:"Reject commits where committer name does not match user name"`
	CommitMessageNegativeRegex *string              `json:"commit_message_negative_regex,omitempty" jsonschema:"Regex that commit messages must NOT match"`
	CommitMessageRegex         *string              `json:"commit_message_regex,omitempty" jsonschema:"Regex that commit messages must match"`
	DenyDeleteTag              *bool                `json:"deny_delete_tag,omitempty" jsonschema:"Deny tag deletion"`
	FileNameRegex              *string              `json:"file_name_regex,omitempty" jsonschema:"Regex for disallowed file names"`
	MaxFileSize                *int64               `json:"max_file_size,omitempty" jsonschema:"Maximum file size (MB). 0 means unlimited"`
	MemberCheck                *bool                `json:"member_check,omitempty" jsonschema:"Only allow commits from project members"`
	PreventSecrets             *bool                `json:"prevent_secrets,omitempty" jsonschema:"Reject files that are likely to contain secrets"`
	RejectUnsignedCommits      *bool                `json:"reject_unsigned_commits,omitempty" jsonschema:"Reject commits that are not GPG signed"`
	RejectNonDCOCommits        *bool                `json:"reject_non_dco_commits,omitempty" jsonschema:"Reject commits without DCO certification"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms an edit that relaxes the push rules: a rule turned off, a pattern removed or replaced by another, or a larger or removed max_file_size. Pass true only after the user approves that. Only required when the call relaxes a rule that is set now, or when the current rules cannot be read. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// EditPushRule modifies the push rule configuration for a project. An edit
// that relaxes a rule in force is confirmed first, as
// [confirmPushRuleRelaxation] describes.
func EditPushRule(ctx context.Context, client *gitlabclient.Client, input EditPushRuleInput) (PushRuleOutput, error) {
	if input.ProjectID == "" {
		return PushRuleOutput{}, errors.New("projectEditPushRule: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	if err := confirmPushRuleRelaxation(ctx, client, input); err != nil {
		return PushRuleOutput{}, err
	}
	opts := &gl.EditProjectPushRuleOptions{}
	if input.AuthorEmailRegex != nil {
		opts.AuthorEmailRegex = input.AuthorEmailRegex
	}
	if input.BranchNameRegex != nil {
		opts.BranchNameRegex = input.BranchNameRegex
	}
	if input.CommitCommitterCheck != nil {
		opts.CommitCommitterCheck = input.CommitCommitterCheck
	}
	if input.CommitCommitterNameCheck != nil {
		opts.CommitCommitterNameCheck = input.CommitCommitterNameCheck
	}
	if input.CommitMessageNegativeRegex != nil {
		opts.CommitMessageNegativeRegex = input.CommitMessageNegativeRegex
	}
	if input.CommitMessageRegex != nil {
		opts.CommitMessageRegex = input.CommitMessageRegex
	}
	if input.DenyDeleteTag != nil {
		opts.DenyDeleteTag = input.DenyDeleteTag
	}
	if input.FileNameRegex != nil {
		opts.FileNameRegex = input.FileNameRegex
	}
	if input.MaxFileSize != nil {
		opts.MaxFileSize = input.MaxFileSize
	}
	if input.MemberCheck != nil {
		opts.MemberCheck = input.MemberCheck
	}
	if input.PreventSecrets != nil {
		opts.PreventSecrets = input.PreventSecrets
	}
	if input.RejectUnsignedCommits != nil {
		opts.RejectUnsignedCommits = input.RejectUnsignedCommits
	}
	if input.RejectNonDCOCommits != nil {
		opts.RejectNonDCOCommits = input.RejectNonDCOCommits
	}
	rule, _, err := client.GL().Projects.EditProjectPushRule(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return PushRuleOutput{}, toolutil.WrapErrWithHint("projectEditPushRule", err,
				"one of the regex patterns is invalid (use a Go-compatible regex syntax), or the field requires Premium/Ultimate")
		}
		return PushRuleOutput{}, toolutil.WrapErrWithStatusHint("projectEditPushRule", err, http.StatusNotFound,
			"no push rules currently exist on this project. Use project.push_rule_add first")
	}
	return pushRuleOutputFromGL(rule), nil
}

// DeletePushRuleInput defines parameters for deleting push rules from a project.
type DeletePushRuleInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// DeletePushRule deletes the push rule configuration from a project.
func DeletePushRule(ctx context.Context, client *gitlabclient.Client, input DeletePushRuleInput) error {
	if input.ProjectID == "" {
		return errors.New("projectDeletePushRule: project_id is required. Use project.list to find the ID, then pass it as project_id")
	}
	_, err := client.GL().Projects.DeleteProjectPushRule(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("projectDeletePushRule", err, http.StatusNotFound,
			"no push rules currently configured on this project. Nothing to delete")
	}
	return nil
}

// SetCustomHeaderInput defines parameters for setting a custom header on a webhook.
type SetCustomHeaderInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	HookID    int64                `json:"hook_id" jsonschema:"Webhook ID,required"`
	Key       string               `json:"key" jsonschema:"Custom header key name,required"`
	Value     string               `json:"value" jsonschema:"Custom header value,required" secret:"true"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms replacing a custom header the webhook already has, whose current value cannot be read back. Pass true only after the user approves that. Only required when the webhook has the key, or cannot be read. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// SetCustomHeader sets a custom header on a project webhook. Replacing a
// header the webhook already has is confirmed first, as [confirmHookChange]
// describes.
func SetCustomHeader(ctx context.Context, client *gitlabclient.Client, input SetCustomHeaderInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("projectSetCustomHeader: project_id is required")
	}
	if input.HookID == 0 {
		return errors.New("projectSetCustomHeader: hook_id is required")
	}
	if input.Key == "" {
		return errors.New("projectSetCustomHeader: key is required")
	}
	if err := confirmHookChange(ctx, client, "projectSetCustomHeader", string(input.ProjectID), input.HookID,
		toolutil.HookEdit{CustomHeaderKeys: []string{input.Key}}); err != nil {
		return err
	}
	opts := &gl.SetHookCustomHeaderOptions{
		Value: &input.Value,
	}
	_, err := client.GL().Projects.SetProjectCustomHeader(string(input.ProjectID), input.HookID, input.Key, opts, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("projectSetCustomHeader", err, http.StatusNotFound,
			"webhook not found. Use project.hook_list to verify hook_id")
	}
	return nil
}

// DeleteCustomHeaderInput defines parameters for deleting a custom header from a webhook.
type DeleteCustomHeaderInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	HookID    int64                `json:"hook_id" jsonschema:"Webhook ID,required"`
	Key       string               `json:"key" jsonschema:"Custom header key name to delete,required"`
}

// DeleteCustomHeader deletes a custom header from a project webhook.
func DeleteCustomHeader(ctx context.Context, client *gitlabclient.Client, input DeleteCustomHeaderInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("projectDeleteCustomHeader: project_id is required")
	}
	if input.HookID == 0 {
		return errors.New("projectDeleteCustomHeader: hook_id is required")
	}
	if input.Key == "" {
		return errors.New("projectDeleteCustomHeader: key is required")
	}
	_, err := client.GL().Projects.DeleteProjectCustomHeader(string(input.ProjectID), input.HookID, input.Key, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("projectDeleteCustomHeader", err, http.StatusNotFound,
			"header key not currently set on this hook (or hook not found). Use project.hook_get to inspect configured custom headers")
	}
	return nil
}

// SetWebhookURLVariableInput defines parameters for setting a URL variable on a webhook.
type SetWebhookURLVariableInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	HookID    int64                `json:"hook_id" jsonschema:"Webhook ID,required"`
	Key       string               `json:"key" jsonschema:"URL variable key name. Letters, then digits if any, and further groups of letters and digits joined by a dot, an underscore or a hyphen,required"`
	Value     string               `json:"value" jsonschema:"URL variable value, 1 to 2048 characters,required" secret:"true"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms replacing a URL variable the webhook already has, whose current value cannot be read back and may be part of the address it delivers to. Pass true only after the user approves that. Only required when the webhook has the key, or cannot be read. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// SetWebhookURLVariable sets a URL variable on a project webhook. Replacing
// a variable the webhook already has is confirmed first, as
// [confirmHookChange] describes.
func SetWebhookURLVariable(ctx context.Context, client *gitlabclient.Client, input SetWebhookURLVariableInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("projectSetWebhookURLVariable: project_id is required")
	}
	if input.HookID == 0 {
		return errors.New("projectSetWebhookURLVariable: hook_id is required")
	}
	if input.Key == "" {
		return errors.New("projectSetWebhookURLVariable: key is required")
	}
	if err := confirmHookChange(ctx, client, "projectSetWebhookURLVariable", string(input.ProjectID), input.HookID,
		toolutil.HookEdit{URLVariableKeys: []string{input.Key}}); err != nil {
		return err
	}
	opts := &gl.SetProjectWebhookURLVariableOptions{
		Value: &input.Value,
	}
	_, err := client.GL().Projects.SetProjectWebhookURLVariable(string(input.ProjectID), input.HookID, input.Key, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
			return toolutil.WrapErrWithHint("projectSetWebhookURLVariable", err,
				"a key starts with a letter and holds letters, digits after them, and dots, underscores or hyphens between groups; a value is 1 to 2048 characters")
		}
		return toolutil.WrapErrWithStatusHint("projectSetWebhookURLVariable", err, http.StatusNotFound,
			"webhook not found. Use project.hook_list to verify hook_id")
	}
	return nil
}

// DeleteWebhookURLVariableInput defines parameters for deleting a URL variable from a webhook.
type DeleteWebhookURLVariableInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	HookID    int64                `json:"hook_id" jsonschema:"Webhook ID,required"`
	Key       string               `json:"key" jsonschema:"URL variable key name to delete,required"`
}

// DeleteWebhookURLVariable deletes a URL variable from a project webhook.
func DeleteWebhookURLVariable(ctx context.Context, client *gitlabclient.Client, input DeleteWebhookURLVariableInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("projectDeleteWebhookURLVariable: project_id is required")
	}
	if input.HookID == 0 {
		return errors.New("projectDeleteWebhookURLVariable: hook_id is required")
	}
	if input.Key == "" {
		return errors.New("projectDeleteWebhookURLVariable: key is required")
	}
	_, err := client.GL().Projects.DeleteProjectWebhookURLVariable(string(input.ProjectID), input.HookID, input.Key, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("projectDeleteWebhookURLVariable", err, http.StatusNotFound,
			"variable key not currently set on this hook (or hook not found). Use project.hook_get to inspect configured URL variables")
	}
	return nil
}

// CreateForkRelationInput defines parameters for creating a fork relation.
type CreateForkRelationInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path of the forked project,required"`
	ForkedFromID int64                `json:"forked_from_id" jsonschema:"ID of the project to set as the fork source,required"`
}

// CreateForkRelation creates a fork relation between two projects and answers
// with the downstream project GitLab returns.
//
// GitLab answers POST /projects/:id/fork/:forked_from_id with the forked
// project, which GitLab's own generated OpenAPI document records and the
// end-to-end suite observed on a live 19.3 instance. client-go declares the
// response as ProjectForkRelation, a synthetic {id, forked_to_project_id,
// forked_from_project_id, created_at, updated_at} pair that no field of the
// real body fills, so the wrapper decoded five zero values out of a project and
// this action published them. The request is therefore issued directly, into
// gl.Project, and the action returns the project the endpoint answers with, the
// same [Output] every other project action returns.
func CreateForkRelation(ctx context.Context, client *gitlabclient.Client, input CreateForkRelationInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("projectCreateForkRelation: project_id is required")
	}
	if input.ForkedFromID == 0 {
		return Output{}, errors.New("projectCreateForkRelation: forked_from_id is required")
	}
	path := fmt.Sprintf("projects/%s/fork/%d", gl.PathEscape(string(input.ProjectID)), input.ForkedFromID)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	project, _, err := doProjectRequest[*gl.Project](ctx, client, http.MethodPost, path, nil)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusConflict) {
			return Output{}, toolutil.WrapErrWithHint("projectCreateForkRelation", err,
				"a fork relation already exists for this project. Use project.get to inspect forked_from_project, or call project.delete_fork_relation first")
		}
		// Only the 401 is about the target: GitLab answers it when the project's
		// namespace is not one the source may be forked into
		// (lib/api/projects.rb:925). Its 403s are about the caller's
		// abilities: link_forked_project on project_id (:915), which needs the
		// Owner role there and the right to create forks in project_id's
		// top-level namespace (app/policies/project_policy.rb:344-348, granted
		// on a group to its Maintainers and Owners), and the right to fork
		// forked_from_id (:921). This hint does not describe them.
		if toolutil.IsHTTPStatus(err, http.StatusUnauthorized) && toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint("projectCreateForkRelation", err,
				"the namespace project_id lives in is not one you may fork forked_from_id into, which needs the right to create projects there; check both projects' namespaces with project.get")
		}
		if toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint("projectCreateForkRelation", err,
				"linking a fork needs the Owner role on project_id, the right to create forks in project_id's top-level namespace (the Maintainer or Owner role when that namespace is a group), and permission to fork forked_from_id")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("projectCreateForkRelation", err, http.StatusNotFound,
			"verify both project_id and forked_from_id reference existing projects with project.get")
	}
	return projectOutput("projectCreateForkRelation", project, captured)
}

// DeleteForkRelationInput defines parameters for deleting a fork relation.
type DeleteForkRelationInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// DeleteForkRelation removes the fork relationship from a project.
func DeleteForkRelation(ctx context.Context, client *gitlabclient.Client, input DeleteForkRelationInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("projectDeleteForkRelation: project_id is required")
	}
	_, err := client.GL().Projects.DeleteProjectForkRelation(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("projectDeleteForkRelation", err, http.StatusNotFound,
			"project is not currently a fork (no fork relation to remove). Use project.get to inspect forked_from_project")
	}
	return nil
}

// UploadAvatarInput defines parameters for uploading a project avatar.
// Exactly one of FilePath or ContentBase64 must be provided.
type UploadAvatarInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Filename      string               `json:"filename" jsonschema:"Avatar filename (e.g. avatar.png),required"`
	FilePath      string               `json:"file_path,omitempty" jsonschema:"Absolute path to a local image file on the MCP server filesystem. Alternative to content_base64 for files too large to base64-encode. Only one of file_path or content_base64 should be provided."`
	ContentBase64 string               `json:"content_base64,omitempty" jsonschema:"Base64-encoded image content. Only one of file_path or content_base64 should be provided."`
}

// UploadAvatar uploads or replaces the avatar for a project.
// Accepts either file_path (local file) or content_base64 (base64-encoded string).
func UploadAvatar(ctx context.Context, client *gitlabclient.Client, input UploadAvatarInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("projectUploadAvatar: project_id is required")
	}
	if input.Filename == "" {
		return Output{}, errors.New("projectUploadAvatar: filename is required")
	}

	reader, _, cleanup, err := toolutil.OpenFileOrBase64Source("projectUploadAvatar", input.FilePath, input.ContentBase64)
	if err != nil {
		return Output{}, err
	}
	defer cleanup()

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	p, _, err := client.GL().Projects.UploadAvatar(string(input.ProjectID), reader, input.Filename, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint("projectUploadAvatar", err,
				"avatar must be JPG/PNG/GIF and under 200 KB; verify filename has a valid image extension")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("projectUploadAvatar", err, http.StatusForbidden,
			"updating the project avatar requires Maintainer/Owner role")
	}
	return projectOutput("projectUploadAvatar", p, captured)
}

// DownloadAvatarInput defines parameters for downloading a project avatar.
type DownloadAvatarInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// DownloadAvatarOutput holds the result of downloading a project avatar.
type DownloadAvatarOutput struct {
	toolutil.HintableOutput
	ContentBase64 string `json:"content_base64"`
	SizeBytes     int    `json:"size_bytes"`
}

// maxAvatarBytes is the largest avatar image this action returns in one
// response, measured against the decoded image rather than the base64 text.
//
// Decoded is the side worth naming because it is the side a caller can reason
// about: it is the size GitLab reports for the file, and the size the upload
// action accepts. What the response costs is a multiple of it, since the
// decoded bytes and the base64 copy a third larger again are held at the same
// time and then copied into a JSON-RPC message, so a ceiling of 1 MiB bounds a
// call at roughly 2.3 MiB rather than at 1.
//
// 1 MiB comes from the endpoint itself: GitLab caps an avatar upload at 200 KB,
// which the sibling upload action already tells the caller. Five times that
// leaves room for an avatar stored before the limit existed, or through an
// import that did not enforce it, while staying far below a size worth
// streaming. The action is registered read-only, so this is a ceiling any
// tenant with a token can reach, and it is the reason it exists.
//
// An avatar above the ceiling is refused rather than truncated. Truncation is
// right for a job trace, which stays readable when it is cut; the prefix of a
// PNG or a JPEG decodes to no image at all, so a partial answer here would be
// a wrong answer wearing a flag.
const maxAvatarBytes = 1 << 20

// errAvatarTooLarge is the hint for an avatar this action will not carry,
// whichever ceiling stopped it: this one, or the client-wide response ceiling
// that stops the read before it reaches here.
const errAvatarTooLarge = "the avatar is too large to return in one MCP response; download it from GitLab directly (GET /projects/:id/avatar)"

// DownloadAvatar downloads the avatar image for a project as base64-encoded data.
func DownloadAvatar(ctx context.Context, client *gitlabclient.Client, input DownloadAvatarInput) (DownloadAvatarOutput, error) {
	if err := ctx.Err(); err != nil {
		return DownloadAvatarOutput{}, err
	}
	if input.ProjectID == "" {
		return DownloadAvatarOutput{}, errors.New("projectDownloadAvatar: project_id is required")
	}
	reader, _, err := client.GL().Projects.DownloadAvatar(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		if errors.Is(err, gitlabclient.ErrResponseTooLarge) {
			return DownloadAvatarOutput{}, toolutil.WrapErrWithHint("projectDownloadAvatar", err, errAvatarTooLarge)
		}
		return DownloadAvatarOutput{}, toolutil.WrapErrWithStatusHint("projectDownloadAvatar", err, http.StatusNotFound,
			"project has no custom avatar configured. GitLab serves a generated identicon when no avatar is set")
	}
	return downloadAvatarOutputFromReader(reader)
}

func downloadAvatarOutputFromReader(reader io.Reader) (DownloadAvatarOutput, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxAvatarBytes+1))
	if err != nil {
		return DownloadAvatarOutput{}, fmt.Errorf("projectDownloadAvatar: reading response: %w", err)
	}
	if len(data) > maxAvatarBytes {
		return DownloadAvatarOutput{}, toolutil.WrapErrWithHint(
			"projectDownloadAvatar",
			fmt.Errorf("the avatar exceeds the %d MiB this action returns", maxAvatarBytes>>20),
			errAvatarTooLarge,
		)
	}
	return DownloadAvatarOutput{
		ContentBase64: base64.StdEncoding.EncodeToString(data),
		SizeBytes:     len(data),
	}, nil
}

// StartHousekeepingInput defines parameters for triggering project housekeeping.
type StartHousekeepingInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Task      string               `json:"task,omitempty" jsonschema:"What to run: eager, the default, repacks the repository, and prune also removes the objects nothing refers to"`
}

// StartHousekeeping triggers housekeeping (git gc/repack) for a project.
func StartHousekeeping(ctx context.Context, client *gitlabclient.Client, input StartHousekeepingInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("projectStartHousekeeping: project_id is required")
	}
	_, err := client.GL().Projects.StartHousekeepingProject(string(input.ProjectID), gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"task": input.Task}))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusConflict) {
			return toolutil.WrapErrWithHint("projectStartHousekeeping", err,
				"housekeeping is already running on this project. Wait for the current run to finish before triggering another")
		}
		return toolutil.WrapErrWithStatusHint("projectStartHousekeeping", err, http.StatusForbidden,
			"starting housekeeping requires Maintainer/Owner role")
	}
	return nil
}

// GetRepositoryStorageInput defines parameters for getting repository storage info.
type GetRepositoryStorageInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// RepositoryStorageOutput holds repository storage information.
type RepositoryStorageOutput struct {
	toolutil.HintableOutput
	ProjectID         int64  `json:"project_id"`
	DiskPath          string `json:"disk_path"`
	RepositoryStorage string `json:"repository_storage"`
	CreatedAt         string `json:"created_at,omitempty"`
}

// GetRepositoryStorage retrieves repository storage information for a project.
func GetRepositoryStorage(ctx context.Context, client *gitlabclient.Client, input GetRepositoryStorageInput) (RepositoryStorageOutput, error) {
	if err := ctx.Err(); err != nil {
		return RepositoryStorageOutput{}, err
	}
	if input.ProjectID == "" {
		return RepositoryStorageOutput{}, errors.New("projectGetRepositoryStorage: project_id is required")
	}
	storage, _, err := client.GL().Projects.GetRepositoryStorage(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		return RepositoryStorageOutput{}, toolutil.WrapErrWithStatusHint("projectGetRepositoryStorage", err, http.StatusForbidden,
			"reading repository storage info requires an admin token (instance-administrator scope)")
	}
	out := RepositoryStorageOutput{
		ProjectID:         storage.ProjectID,
		DiskPath:          storage.DiskPath,
		RepositoryStorage: storage.RepositoryStorage,
	}
	if storage.CreatedAt != nil {
		out.CreatedAt = storage.CreatedAt.Format(time.RFC3339)
	}
	return out, nil
}

// CreateForUserInput defines parameters for creating a project on behalf of a
// user. Besides UserID, it carries the full GitLab
// [gl.CreateProjectForUserOptions] (an alias of [gl.CreateProjectOptions])
// settings via an embedded [CreateInput].
type CreateForUserInput struct {
	UserID int64 `json:"user_id" jsonschema:"Target user ID who will own the project,required"`
	// Name shadows the embedded one, because POST /projects/user/:user_id
	// requires the name where POST /projects takes a name or a path.
	Name string `json:"name" jsonschema:"Project name,required"`
	CreateInput
}

// CreateForUser creates a new project owned by the specified user (admin operation).
func CreateForUser(ctx context.Context, client *gitlabclient.Client, input CreateForUserInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.UserID == 0 {
		return Output{}, errors.New("projectCreateForUser: user_id is required")
	}
	if input.Name == "" {
		return Output{}, errors.New("projectCreateForUser: name is required")
	}
	create := input.CreateInput
	create.Name = input.Name
	createOpts := buildCreateOpts(create)
	avatar, release, err := openAvatar("projectCreateForUser", input.Avatar)
	if err != nil {
		return Output{}, err
	}
	defer release()
	attachAvatar(createOpts, avatar)
	opts := (*gl.CreateProjectForUserOptions)(createOpts)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	p, _, err := client.GL().Projects.CreateProjectForUser(input.UserID, opts, gl.WithContext(ctx), toolutil.SendUnmodeledParams(createSettings(input.CreateSettingsInput)))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint("projectCreateForUser", err,
				"creating a project on behalf of another user requires an admin token (instance-administrator scope). Use project.create for the authenticated user instead")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("projectCreateForUser", err, http.StatusNotFound,
			"target user_id not found. Use user.get to verify")
	}
	return projectOutput("projectCreateForUser", p, captured)
}
