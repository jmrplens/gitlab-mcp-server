// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groups

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ListInput defines parameters for listing groups.
type ListInput struct {
	Search               string            `json:"search,omitempty"                jsonschema:"Filter groups by name or path"`
	Owned                bool              `json:"owned,omitempty"                 jsonschema:"Limit to groups explicitly owned by the authenticated user"`
	TopLevelOnly         bool              `json:"top_level_only,omitempty"        jsonschema:"Limit to top-level groups (exclude subgroups)"`
	OrderBy              string            `json:"order_by,omitempty"              jsonschema:"Order groups by field (name, path, id, similarity)"`
	Sort                 string            `json:"sort,omitempty"                  jsonschema:"Sort direction (asc, desc)"`
	Visibility           string            `json:"visibility,omitempty"            jsonschema:"Filter by visibility (public, internal, private)"`
	AllAvailable         *bool             `json:"all_available,omitempty"         jsonschema:"True for every group the authenticated user can access, false for only the groups they are a member of. Left out: true for an administrator, false for anyone else. owned and min_access_level take precedence"`
	Statistics           bool              `json:"statistics,omitempty"            jsonschema:"Include group statistics (storage, counts)"`
	WithCustomAttributes bool              `json:"with_custom_attributes,omitempty" jsonschema:"Include custom attributes in the response"`
	CustomAttributes     map[string]string `json:"custom_attributes,omitempty" jsonschema:"Filter groups by custom attribute key/value pairs (administrators only). Distinct from with_custom_attributes, which only includes them in the response"`
	SkipGroups           []int64           `json:"skip_groups,omitempty"           jsonschema:"Group IDs to exclude from results"`
	MinAccessLevel       int               `json:"min_access_level,omitempty"      jsonschema:"Minimum access level (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner)"`
	RepositoryStorage    string            `json:"repository_storage,omitempty"    build:"registration" jsonschema:"Filter by the storage shard of the group's wiki repository (administrators only). Needs Premium or Ultimate, or a self-managed Enterprise Edition on Free with registration features turned on, as group wikis do"`
	Active               *bool             `json:"active,omitempty"                jsonschema:"Filter by active (true) or inactive/archived (false) groups"`
	Archived             *bool             `json:"archived,omitempty"              jsonschema:"Limit to archived groups (true) or non-archived (false)"`
	MarkedForDeletionOn  string            `json:"marked_for_deletion_on,omitempty" jsonschema:"Filter to groups marked for deletion on this date (YYYY-MM-DD)"`
	toolutil.PaginationInput
}

// Output represents a GitLab group.
//
// Fields mirror gl.Group (1:1 audit policy: full nested objects). Nested
// sub-objects (statistics, custom_attributes, default_branch_protection_defaults,
// shared_with_groups, ldap_group_links, saml_group_links, projects,
// shared_projects) are surfaced as full local mirrors on their canonical json
// keys (C-IMPORTS: replicated here rather than imported from sibling packages to
// preserve the zero-import-cycle constraint).
type Output struct {
	toolutil.HintableOutput
	ID                    int64  `json:"id"`
	Name                  string `json:"name"`
	Path                  string `json:"path"`
	FullPath              string `json:"full_path"`
	FullName              string `json:"full_name,omitempty"`
	Description           string `json:"description,omitempty"`
	Visibility            string `json:"visibility"`
	WebURL                string `json:"web_url"`
	ParentID              int64  `json:"parent_id,omitempty"`
	OrganizationID        int64  `json:"organization_id,omitempty"`
	DefaultBranch         string `json:"default_branch,omitempty"`
	RequestAccessEnabled  bool   `json:"request_access_enabled"`
	CreatedAt             string `json:"created_at,omitempty"`
	MarkedForDeletion     string `json:"marked_for_deletion_on,omitempty"`
	AvatarURL             string `json:"avatar_url,omitempty"`
	ProjectCreationLevel  string `json:"project_creation_level,omitempty"`
	SubGroupCreationLevel string `json:"subgroup_creation_level,omitempty"`
	LFSEnabled            bool   `json:"lfs_enabled"`
	SharedRunnersSetting  string `json:"shared_runners_setting,omitempty"`
	// Fields added in client-go v2.41.0.
	Archived                       bool `json:"archived"`
	MathRenderingLimitsEnabled     bool `json:"math_rendering_limits_enabled"`
	LockMathRenderingLimitsEnabled bool `json:"lock_math_rendering_limits_enabled"`
	// Sent to a caller who may administer a group with licensed AI features.
	DuoFeaturesEnabled     *bool `json:"duo_features_enabled,omitempty" tier:"premium"`
	LockDuoFeaturesEnabled *bool `json:"lock_duo_features_enabled,omitempty" tier:"premium"`
	// Remaining gl.Group fields (1:1 audit).
	MaxArtifactsSize                int64                        `json:"max_artifacts_size,omitempty"`
	DefaultBranchProtectionDefaults *BranchProtectionDefaults    `json:"default_branch_protection_defaults,omitempty"`
	RepositoryStorage               string                       `json:"repository_storage,omitempty" build:"registration"`
	FileTemplateProjectID           int64                        `json:"file_template_project_id,omitempty" build:"registration"`
	Statistics                      *StatisticsOutput            `json:"statistics,omitempty"`
	RootStorageStatistics           *RootStorageStatisticsOutput `json:"root_storage_statistics,omitempty"`
	CustomAttributes                []CustomAttributeOutput      `json:"custom_attributes,omitempty"`
	ShareWithGroupLock              bool                         `json:"share_with_group_lock"`
	RequireTwoFactorAuth            bool                         `json:"require_two_factor_authentication"`
	TwoFactorGracePeriod            int64                        `json:"two_factor_grace_period,omitempty"`
	AutoDevopsEnabled               bool                         `json:"auto_devops_enabled"`
	EmailsEnabled                   bool                         `json:"emails_enabled"`
	EmailsDisabled                  bool                         `json:"emails_disabled"`
	MentionsDisabled                bool                         `json:"mentions_disabled"`
	CRMEnabled                      bool                         `json:"crm_enabled" jsonschema:"Whether Customer Relations Management (CRM) is enabled for the group"`
	DefaultBranchProtection         int64                        `json:"default_branch_protection,omitempty"`
	// What GitLab's EE prepend of the entity sends without asking for a
	// license, so every Enterprise Edition build answers it.
	LDAPCN          string                `json:"ldap_cn,omitempty" build:"ee"`
	LDAPAccess      int                   `json:"ldap_access,omitempty" build:"ee"`
	LDAPGroupLinks  []LDAPGroupLinkOutput `json:"ldap_group_links,omitempty" build:"ee"`
	SAMLGroupLinks  []SAMLGroupLinkOutput `json:"saml_group_links,omitempty" build:"ee"`
	WikiAccessLevel string                `json:"wiki_access_level,omitempty" build:"ee"`
	// What lib/api/entities/group.rb and its EE prepend send that client-go's
	// Group does not model, read from the captured response (ADR-0021).
	ShowDiffPreviewInEmail                 bool  `json:"show_diff_preview_in_email"`
	ResourceAccessTokenNotifyInherited     *bool `json:"resource_access_token_notify_inherited"`
	LockResourceAccessTokenNotifyInherited bool  `json:"lock_resource_access_token_notify_inherited"`
	DuoCoreFeaturesEnabled                 *bool `json:"duo_core_features_enabled,omitempty" tier:"premium"`
	AutoDuoCodeReviewEnabled               *bool `json:"auto_duo_code_review_enabled,omitempty" tier:"premium"`
	// DuoCodeReviewDecisionsEnabled is sent from 19.5 behind the
	// duo_code_review_decisions feature flag, to a caller who may administer
	// the group. Tagged Ultimate as projects.md documents the project key
	// with the same predicate; groups.md does not document this one, and the
	// auto review flag beside it, gated the same way, predates that note.
	DuoCodeReviewDecisionsEnabled      *bool                                   `json:"duo_code_review_decisions_enabled,omitempty" tier:"ultimate"`
	BuiltInProjectTemplatesEnabled     *bool                                   `json:"built_in_project_templates_enabled,omitempty" tier:"premium"`
	LockBuiltInProjectTemplatesEnabled *bool                                   `json:"lock_built_in_project_templates_enabled,omitempty" tier:"premium"`
	DuoNamespaceAccessRules            []toolutil.DuoNamespaceAccessRuleOutput `json:"duo_namespace_access_rules,omitempty" build:"ee"`
	// GitLab.com only: ee/lib/gitlab/saas.rb gates both on Gitlab.com?, so a
	// self-managed instance never sends either whatever its license.
	WebBasedCommitSigningEnabled *bool `json:"web_based_commit_signing_enabled,omitempty" build:"gitlab.com"`
	AllowPersonalSnippets        *bool `json:"allow_personal_snippets,omitempty" tier:"premium"`
	// The Code Review Flow level settings, a beta sent under these names from
	// 19.7 to a caller who may administer the group (groups.md).
	DuoCodeReviewLevelAllowed *bool   `json:"duo_code_review_level_allowed,omitempty" tier:"premium"`
	DuoCodeReviewDefaultLevel *string `json:"duo_code_review_default_level,omitempty" tier:"premium"`
	// Whether GitLab Duo Code Suggestions is on for the group, and whether
	// every descendant group is held to it, sent from 19.7 to the same caller.
	DuoCodeSuggestionsEnabled     *bool `json:"duo_code_suggestions_enabled,omitempty" tier:"premium"`
	LockDuoCodeSuggestionsEnabled *bool `json:"lock_duo_code_suggestions_enabled,omitempty" tier:"premium"`
}

// DetailOutput is a group as every route that answers with one group renders
// it: API::Entities::GroupDetail, which is the Group entity above plus
// twenty-four keys a list row never carries.
//
// The split is not tidiness. Sixteen of those keys used to sit on [Output], so
// every row of every group list declared a runners_token, an ip_restriction_ranges
// and a shared_with_groups it could not be given. What a caller reads to decide
// what is possible is the output schema, and that schema was promising fields
// the route it belongs to does not send.
type DetailOutput struct {
	Output
	PreventSharingGroupsOutsideHierarchy      bool                    `json:"prevent_sharing_groups_outside_hierarchy"`
	EnabledGitAccessProtocol                  string                  `json:"enabled_git_access_protocol,omitempty"`
	ExperimentFeaturesEnabled                 *bool                   `json:"experiment_features_enabled,omitempty" tier:"premium"`
	MembershipLock                            bool                    `json:"membership_lock" build:"ee"`
	RunnersToken                              string                  `json:"runners_token,omitempty"`
	SharedWithGroups                          []SharedWithGroupOutput `json:"shared_with_groups,omitempty"`
	SharedRunnersMinutesLimit                 int64                   `json:"shared_runners_minutes_limit,omitempty" build:"ee"`
	ExtraSharedRunnersMinutesLimit            int64                   `json:"extra_shared_runners_minutes_limit,omitempty" build:"ee"`
	PreventForkingOutsideGroup                bool                    `json:"prevent_forking_outside_group" build:"ee"`
	IPRestrictionRanges                       string                  `json:"ip_restriction_ranges,omitempty" build:"registration"`
	AllowedEmailDomainsList                   string                  `json:"allowed_email_domains_list,omitempty" tier:"premium"`
	OnlyAllowMergeIfPipelineSucceeds          *bool                   `json:"only_allow_merge_if_pipeline_succeeds,omitempty" tier:"premium"`
	AllowMergeOnSkippedPipeline               *bool                   `json:"allow_merge_on_skipped_pipeline,omitempty" tier:"premium"`
	OnlyAllowMergeIfAllDiscussionsAreResolved *bool                   `json:"only_allow_merge_if_all_discussions_are_resolved,omitempty" tier:"premium"`
	Projects                                  []ProjectItem           `json:"projects,omitempty"`
	SharedProjects                            []ProjectItem           `json:"shared_projects,omitempty"`
	// What only lib/api/entities/group_detail.rb and its EE prepend add,
	// read from the captured response (ADR-0021). The two SHA settings are
	// sent on every group from 19.5, and are absent from an older instance's
	// answer rather than reported off.
	RequireSHAForMerge                     *bool                      `json:"require_sha_for_merge,omitempty"`
	LockRequireSHAForMerge                 *bool                      `json:"lock_require_sha_for_merge,omitempty"`
	StepUpAuthRequiredOAuthProvider        string                     `json:"step_up_auth_required_oauth_provider,omitempty"`
	ServiceAccessTokensExpirationEnforced  *bool                      `json:"service_access_tokens_expiration_enforced,omitempty" build:"ee"`
	AISettings                             *toolutil.AISettingsOutput `json:"ai_settings,omitempty" tier:"premium"`
	UniqueProjectDownloadLimit             *int64                     `json:"unique_project_download_limit,omitempty" tier:"ultimate"`
	UniqueProjectDownloadLimitIntervalSecs *int64                     `json:"unique_project_download_limit_interval_in_seconds,omitempty" tier:"ultimate"`
	UniqueProjectDownloadLimitAllowlist    []string                   `json:"unique_project_download_limit_allowlist,omitempty" tier:"ultimate"`
	UniqueProjectDownloadLimitAlertlist    []int64                    `json:"unique_project_download_limit_alertlist,omitempty" tier:"ultimate"`
	AutoBanUserOnExcessiveProjectsDownload *bool                      `json:"auto_ban_user_on_excessive_projects_download,omitempty" tier:"ultimate"`
	// Sent from 19.6: whether an ancestor group requires two-factor
	// authentication of every member, on every group, and the Duo remote
	// flows setting with its lock to a caller who may administer the group.
	RequireTwoFactorAuthenticationFromAncestor *bool `json:"require_two_factor_authentication_from_ancestor,omitempty"`
	DuoRemoteFlowsEnabled                      *bool `json:"duo_remote_flows_enabled,omitempty" tier:"premium"`
	LockDuoRemoteFlowsEnabled                  *bool `json:"lock_duo_remote_flows_enabled,omitempty" tier:"premium"`
	// Sent on every group from 19.7: whether the group or one of its
	// ancestors is scheduled for deletion, or the group is being deleted,
	// where marked_for_deletion_on is the group's own date alone.
	DeletionScheduled *bool `json:"marked_for_deletion,omitempty"`
}

// StatisticsOutput mirrors gl.Statistics (the statistics object, returned when
// statistics=true is requested by an Owner).
type StatisticsOutput struct {
	CommitCount           int64 `json:"commit_count"`
	StorageSize           int64 `json:"storage_size"`
	RepositorySize        int64 `json:"repository_size"`
	WikiSize              int64 `json:"wiki_size"`
	LFSObjectsSize        int64 `json:"lfs_objects_size"`
	JobArtifactsSize      int64 `json:"job_artifacts_size"`
	PipelineArtifactsSize int64 `json:"pipeline_artifacts_size"`
	PackagesSize          int64 `json:"packages_size"`
	SnippetsSize          int64 `json:"snippets_size"`
	UploadsSize           int64 `json:"uploads_size"`
	ContainerRegistrySize int64 `json:"container_registry_size"`
}

// RootStorageStatisticsOutput mirrors gl.RootStorageStatistics (the
// root_storage_statistics object, aggregated over the whole hierarchy of a
// top-level group). It is only returned for top-level groups when statistics
// are requested; unlike Statistics it also reports the container registry and
// dependency proxy sizes.
type RootStorageStatisticsOutput struct {
	BuildArtifactsSize               int64 `json:"build_artifacts_size"`
	ContainerRegistrySize            int64 `json:"container_registry_size"`
	ContainerRegistrySizeIsEstimated bool  `json:"container_registry_size_is_estimated"`
	DependencyProxySize              int64 `json:"dependency_proxy_size"`
	LFSObjectsSize                   int64 `json:"lfs_objects_size"`
	PackagesSize                     int64 `json:"packages_size"`
	PipelineArtifactsSize            int64 `json:"pipeline_artifacts_size"`
	RepositorySize                   int64 `json:"repository_size"`
	SnippetsSize                     int64 `json:"snippets_size"`
	StorageSize                      int64 `json:"storage_size"`
	UploadsSize                      int64 `json:"uploads_size"`
	WikiSize                         int64 `json:"wiki_size"`
}

// CustomAttributeOutput mirrors gl.CustomAttribute (a custom_attributes entry).
type CustomAttributeOutput struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// BranchProtectionDefaults mirrors gl.BranchProtectionDefaults (the
// default_branch_protection_defaults object).
type BranchProtectionDefaults struct {
	AllowedToPush             []GroupAccessLevelOutput `json:"allowed_to_push,omitempty"`
	AllowForcePush            bool                     `json:"allow_force_push,omitempty"`
	AllowedToMerge            []GroupAccessLevelOutput `json:"allowed_to_merge,omitempty"`
	DeveloperCanInitialPush   bool                     `json:"developer_can_initial_push,omitempty"`
	CodeOwnerApprovalRequired bool                     `json:"code_owner_approval_required,omitempty"`
}

// GroupAccessLevelOutput mirrors gl.GroupAccessLevel (an access-level entry in
// allowed_to_push / allowed_to_merge).
type GroupAccessLevelOutput struct {
	AccessLevel int `json:"access_level,omitempty"`
}

// SharedWithGroupOutput mirrors gl.SharedWithGroup (a shared_with_groups entry).
type SharedWithGroupOutput struct {
	GroupID          int64  `json:"group_id"`
	GroupName        string `json:"group_name"`
	GroupFullPath    string `json:"group_full_path"`
	GroupAccessLevel int64  `json:"group_access_level"`
	ExpiresAt        string `json:"expires_at,omitempty"`
	MemberRoleID     int64  `json:"member_role_id,omitempty" tier:"ultimate"`
}

// LDAPGroupLinkOutput mirrors gl.LDAPGroupLink (an ldap_group_links entry).
type LDAPGroupLinkOutput struct {
	CN           string `json:"cn"`
	Filter       string `json:"filter,omitempty"`
	GroupAccess  int    `json:"group_access"`
	Provider     string `json:"provider"`
	MemberRoleID int64  `json:"member_role_id,omitempty" tier:"ultimate"`
}

// SAMLGroupLinkOutput mirrors gl.SAMLGroupLink (a saml_group_links entry).
type SAMLGroupLinkOutput struct {
	Name         string `json:"name"`
	AccessLevel  int    `json:"access_level"`
	MemberRoleID int64  `json:"member_role_id,omitempty" tier:"ultimate"`
	Provider     string `json:"provider,omitempty"`
}

// ListOutput holds a paginated list of groups.
type ListOutput struct {
	toolutil.HintableOutput
	Groups     []Output                  `json:"groups"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// GetInput defines parameters for retrieving a single group.
type GetInput struct {
	GroupID              toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	WithCustomAttributes bool                 `json:"with_custom_attributes,omitempty" jsonschema:"Include custom attributes in the response"`
	WithProjects         *bool                `json:"with_projects,omitempty"          jsonschema:"Include the group's projects in the response (deprecated. Prefer group.projects)"`
	toolutil.PaginationInput
}

// MembersListInput defines parameters for listing group members.
type MembersListInput struct {
	GroupID      toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Query        string               `json:"query,omitempty"          jsonschema:"Filter members by name or username"`
	UserIDs      []int64              `json:"user_ids,omitempty"       jsonschema:"Filter the result to the given user IDs"`
	ShowSeatInfo *bool                `json:"show_seat_info,omitempty" build:"ee" jsonschema:"Include seat usage information (is_using_seat) for each member. Needs GitLab Enterprise Edition"`
	State        string               `json:"state,omitempty" tier:"premium" jsonschema:"Limit to the members in this state: awaiting, who still need an approval, or active (Premium/Ultimate)"`
	toolutil.PaginationInput
}

// MemberOutput represents a GitLab group member.
//
// Fields mirror gl.GroupMember (1:1 audit policy: full nested objects) plus
// what lib/api/entities/member.rb sends that the SDK does not carry, read
// from the captured response (ADR-0021): locked on every member,
// membership_state on every member of an Enterprise instance, and
// two_factor_enabled, group_scim_identity and override when the caller may
// see them. The created_by, group_saml_identity, group_scim_identity and
// member_role sub-objects are surfaced as full local mirrors on their
// canonical json keys (C-IMPORTS: replicated here rather than imported from
// sibling packages to preserve the zero-import-cycle constraint).
type MemberOutput struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	State    string `json:"state"`
	Locked   bool   `json:"locked"`
	// AvatarURL is published and avatar_path is not, along with
	// custom_attributes: lib/api/entities/user_basic.rb sends each of those
	// two only when the caller asks for it, and no group-member route
	// declares only_path or with_custom_attributes.
	AvatarURL         string              `json:"avatar_url,omitempty"`
	AccessLevel       int                 `json:"access_level"`
	WebURL            string              `json:"web_url"`
	CreatedAt         string              `json:"created_at,omitempty"`
	CreatedBy         *MemberUserOutput   `json:"created_by,omitempty"`
	ExpiresAt         string              `json:"expires_at,omitempty"`
	Email             string              `json:"email,omitempty" build:"ee"`
	PublicEmail       string              `json:"public_email,omitempty"`
	TwoFactorEnabled  *bool               `json:"two_factor_enabled,omitempty"`
	GroupSAMLIdentity *SAMLIdentityOutput `json:"group_saml_identity,omitempty" tier:"premium"`
	GroupSCIMIdentity *SCIMIdentityOutput `json:"group_scim_identity,omitempty" tier:"premium"`
	Override          *bool               `json:"override,omitempty" tier:"premium"`
	MembershipState   string              `json:"membership_state,omitempty" build:"ee"`
	MemberRole        *MemberRoleOutput   `json:"member_role,omitempty" tier:"ultimate"`
	IsUsingSeat       bool                `json:"is_using_seat,omitempty" build:"ee"`
}

// MemberUserOutput mirrors gl.MemberCreatedBy (the created_by object);
// canonical shape shared via toolutil.
type MemberUserOutput = toolutil.MemberUserOutput

// SAMLIdentityOutput mirrors gl.GroupMemberSAMLIdentity (the
// group_saml_identity object); canonical shape shared via toolutil.
type SAMLIdentityOutput = toolutil.SAMLIdentityOutput

// SCIMIdentityOutput mirrors the group_scim_identity object, which client-go
// does not model; canonical shape shared via toolutil.
type SCIMIdentityOutput = toolutil.SCIMIdentityOutput

// MemberRoleOutput is the member_role object, published whole: the
// permissions gl.MemberRole models and the ones the capture reads beside it.
// Custom member roles are an Enterprise (Premium/Ultimate) feature; the object
// is nil on instances or members without a custom role. Canonical shape
// shared via toolutil.
type MemberRoleOutput = toolutil.MemberRoleOutput

// MemberListOutput holds a paginated list of group members.
type MemberListOutput struct {
	toolutil.HintableOutput
	Members    []MemberOutput            `json:"members"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// SubgroupsListInput defines parameters for listing subgroups.
type SubgroupsListInput struct {
	GroupID              toolutil.StringOrInt `json:"group_id"                jsonschema:"Group ID or URL-encoded path,required"`
	Search               string               `json:"search,omitempty"        jsonschema:"Filter subgroups by name or path"`
	AllAvailable         *bool                `json:"all_available,omitempty" jsonschema:"True for every subgroup the authenticated user can access, false for only the subgroups they are a member of. Left out: true for an administrator, false for anyone else. owned and min_access_level take precedence"`
	Owned                bool                 `json:"owned,omitempty"         jsonschema:"Limit to subgroups explicitly owned by the authenticated user"`
	MinAccessLevel       int                  `json:"min_access_level,omitempty" jsonschema:"Minimum access level (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner)"`
	OrderBy              string               `json:"order_by,omitempty"      jsonschema:"Order subgroups by field (name, path, id, similarity)"`
	Sort                 string               `json:"sort,omitempty"          jsonschema:"Sort direction (asc, desc)"`
	Statistics           bool                 `json:"statistics,omitempty"    jsonschema:"Include group statistics (storage, counts)"`
	Visibility           string               `json:"visibility,omitempty"    jsonschema:"Filter by visibility (public, internal, private)"`
	TopLevelOnly         bool                 `json:"top_level_only,omitempty" jsonschema:"Limit to top-level subgroups (exclude nested descendants)"`
	WithCustomAttributes bool                 `json:"with_custom_attributes,omitempty" jsonschema:"Include custom attributes in the response"`
	CustomAttributes     map[string]string    `json:"custom_attributes,omitempty" jsonschema:"Filter subgroups by custom attribute key/value pairs (administrators only). Distinct from with_custom_attributes, which only includes them in the response"`
	SkipGroups           []int64              `json:"skip_groups,omitempty"   jsonschema:"Group IDs to exclude from results"`
	RepositoryStorage    string               `json:"repository_storage,omitempty" build:"registration" jsonschema:"Filter by the storage shard of the subgroup's wiki repository (administrators only). Needs Premium or Ultimate, or a self-managed Enterprise Edition on Free with registration features turned on, as group wikis do"`
	Active               *bool                `json:"active,omitempty"        jsonschema:"Filter by active (true) or inactive/archived (false) subgroups"`
	Archived             *bool                `json:"archived,omitempty"      jsonschema:"Limit to archived subgroups (true) or non-archived (false)"`
	MarkedForDeletionOn  string               `json:"marked_for_deletion_on,omitempty" jsonschema:"Filter to subgroups marked for deletion on this date (YYYY-MM-DD)"`
	toolutil.PaginationInput
}

// ToOutput converts a GitLab API [gl.Group] to the MCP tool output
// format, extracting identifier, path, visibility, and parent information.
func ToOutput(g *gl.Group, extra toolutil.GroupExtra) Output {
	out := Output{
		ID:                    g.ID,
		Name:                  g.Name,
		Path:                  g.Path,
		FullPath:              g.FullPath,
		FullName:              g.FullName,
		Description:           g.Description,
		Visibility:            string(g.Visibility),
		WebURL:                g.WebURL,
		ParentID:              g.ParentID,
		OrganizationID:        g.OrganizationID,
		DefaultBranch:         g.DefaultBranch,
		RequestAccessEnabled:  g.RequestAccessEnabled,
		AvatarURL:             g.AvatarURL,
		ProjectCreationLevel:  string(g.ProjectCreationLevel),
		SubGroupCreationLevel: string(g.SubGroupCreationLevel),
	}
	if g.CreatedAt != nil {
		out.CreatedAt = g.CreatedAt.Format(time.RFC3339)
	}
	if g.MarkedForDeletionOn != nil {
		out.MarkedForDeletion = g.MarkedForDeletionOn.String()
	}
	out.LFSEnabled = g.LFSEnabled
	out.SharedRunnersSetting = string(g.SharedRunnersSetting)
	out.Archived = g.Archived
	out.MathRenderingLimitsEnabled = g.MathRenderingLimitsEnabled
	out.LockMathRenderingLimitsEnabled = g.LockMathRenderingLimitsEnabled
	out.DuoFeaturesEnabled = extra.DuoFeaturesEnabled
	out.LockDuoFeaturesEnabled = extra.LockDuoFeaturesEnabled
	out.MaxArtifactsSize = g.MaxArtifactsSize
	out.RepositoryStorage = g.RepositoryStorage
	out.FileTemplateProjectID = g.FileTemplateProjectID
	out.ShareWithGroupLock = g.ShareWithGroupLock
	out.RequireTwoFactorAuth = g.RequireTwoFactorAuth
	out.TwoFactorGracePeriod = g.TwoFactorGracePeriod
	out.AutoDevopsEnabled = g.AutoDevopsEnabled
	out.EmailsEnabled = g.EmailsEnabled
	out.EmailsDisabled = g.EmailsDisabled //nolint:staticcheck // SA1019: mirror deprecated SDK field for 1:1 API coverage
	out.MentionsDisabled = g.MentionsDisabled
	out.CRMEnabled = g.CRMEnabled
	out.LDAPCN = g.LDAPCN
	out.LDAPAccess = int(g.LDAPAccess)
	out.WikiAccessLevel = string(g.WikiAccessLevel)
	out.DefaultBranchProtection = g.DefaultBranchProtection //nolint:staticcheck // SA1019: mirror deprecated SDK field for 1:1 API coverage
	out.Statistics = statisticsOutput(g.Statistics)
	out.RootStorageStatistics = rootStorageStatisticsOutput(g.RootStorageStatistics)
	out.DefaultBranchProtectionDefaults = branchProtectionDefaultsOutput(g.DefaultBranchProtectionDefaults)
	out.CustomAttributes = customAttributesOutput(g.CustomAttributes)
	out.LDAPGroupLinks = ldapGroupLinksOutput(g.LDAPGroupLinks)
	out.SAMLGroupLinks = samlGroupLinksOutput(g.SAMLGroupLinks)
	out.ShowDiffPreviewInEmail = extra.ShowDiffPreviewInEmail
	out.ResourceAccessTokenNotifyInherited = extra.ResourceAccessTokenNotifyInherited
	out.LockResourceAccessTokenNotifyInherited = extra.LockResourceAccessTokenNotifyInherited
	out.DuoCoreFeaturesEnabled = extra.DuoCoreFeaturesEnabled
	out.AutoDuoCodeReviewEnabled = extra.AutoDuoCodeReviewEnabled
	out.DuoCodeReviewDecisionsEnabled = extra.DuoCodeReviewDecisionsEnabled
	out.BuiltInProjectTemplatesEnabled = extra.BuiltInProjectTemplatesEnabled
	out.LockBuiltInProjectTemplatesEnabled = extra.LockBuiltInProjectTemplatesEnabled
	out.DuoNamespaceAccessRules = extra.DuoNamespaceAccessRules
	out.WebBasedCommitSigningEnabled = extra.WebBasedCommitSigningEnabled
	out.AllowPersonalSnippets = extra.AllowPersonalSnippets
	out.DuoCodeReviewLevelAllowed = extra.DuoCodeReviewLevelAllowed
	out.DuoCodeReviewDefaultLevel = extra.DuoCodeReviewDefaultLevel
	out.DuoCodeSuggestionsEnabled = extra.DuoCodeSuggestionsEnabled
	out.LockDuoCodeSuggestionsEnabled = extra.LockDuoCodeSuggestionsEnabled
	return out
}

// groupListOutput finishes a handler that answers with a page of groups: it
// reads the fields client-go does not model off the captured answer and pairs
// them with what the SDK decoded, one extra per group in order.
//
// The five list handlers ended with the same twelve lines once the capture was
// threaded through them, which dupl reported as three copies of one block.
// This is that block, named.
func groupListOutput(op string, groups []*gl.Group, resp *gl.Response, captured *gitlabclient.ResponseCapture) (ListOutput, error) {
	extras, err := toolutil.CapturedGroups(captured, len(groups))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(op, err)
	}
	out := ListOutput{
		Groups:     make([]Output, len(groups)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, g := range groups {
		out.Groups[i] = ToOutput(g, extras[i])
	}
	return out, nil
}

// groupDetail finishes a handler that answers with one group: it reads the
// detail-only fields off the captured answer and pairs them with what the SDK
// decoded.
//
// It exists as one statement rather than four at each call site because seven
// handlers end this way, and inlining the error branch pushed Create past the
// complexity bound for no gain in clarity.
func groupDetail(op string, g *gl.Group, captured *gitlabclient.ResponseCapture) (DetailOutput, error) {
	extra, err := toolutil.CapturedGroup(captured)
	if err != nil {
		return DetailOutput{}, toolutil.WrapErr(op, err)
	}
	return ToDetailOutput(g, extra), nil
}

// ToDetailOutput converts a group as a route that answers with one group
// renders it: everything [ToOutput] carries plus what only
// API::Entities::GroupDetail adds.
func ToDetailOutput(g *gl.Group, extra toolutil.GroupDetailExtra) DetailOutput {
	out := DetailOutput{Output: ToOutput(g, extra.GroupExtra)}
	out.PreventSharingGroupsOutsideHierarchy = g.PreventSharingGroupsOutsideHierarchy
	out.EnabledGitAccessProtocol = string(g.EnabledGitAccessProtocol)
	out.ExperimentFeaturesEnabled = extra.ExperimentFeaturesEnabled
	out.MembershipLock = g.MembershipLock
	out.RunnersToken = g.RunnersToken
	out.SharedRunnersMinutesLimit = g.SharedRunnersMinutesLimit
	out.ExtraSharedRunnersMinutesLimit = g.ExtraSharedRunnersMinutesLimit
	out.PreventForkingOutsideGroup = g.PreventForkingOutsideGroup
	out.IPRestrictionRanges = g.IPRestrictionRanges
	out.AllowedEmailDomainsList = g.AllowedEmailDomainsList
	out.OnlyAllowMergeIfPipelineSucceeds = extra.OnlyAllowMergeIfPipelineSucceeds
	out.AllowMergeOnSkippedPipeline = extra.AllowMergeOnSkippedPipeline
	out.OnlyAllowMergeIfAllDiscussionsAreResolved = extra.OnlyAllowMergeIfAllDiscussionsAreResolved
	out.SharedWithGroups = sharedWithGroupsOutput(g.SharedWithGroups)
	out.Projects = projectItemsFromGroup(g.Projects, false)             //nolint:staticcheck // SA1019: mirror deprecated SDK field for 1:1 API coverage
	out.SharedProjects = projectItemsFromGroup(g.SharedProjects, false) //nolint:staticcheck // SA1019: mirror deprecated SDK field for 1:1 API coverage
	out.RequireSHAForMerge = extra.RequireSHAForMerge
	out.LockRequireSHAForMerge = extra.LockRequireSHAForMerge
	out.StepUpAuthRequiredOAuthProvider = extra.StepUpAuthRequiredOAuthProvider
	out.ServiceAccessTokensExpirationEnforced = extra.ServiceAccessTokensExpirationEnforced
	out.AISettings = extra.AISettings
	out.UniqueProjectDownloadLimit = extra.UniqueProjectDownloadLimit
	out.UniqueProjectDownloadLimitIntervalSecs = extra.UniqueProjectDownloadLimitIntervalSecs
	out.UniqueProjectDownloadLimitAllowlist = extra.UniqueProjectDownloadLimitAllowlist
	out.UniqueProjectDownloadLimitAlertlist = extra.UniqueProjectDownloadLimitAlertlist
	out.AutoBanUserOnExcessiveProjectsDownload = extra.AutoBanUserOnExcessiveProjectsDownload
	out.RequireTwoFactorAuthenticationFromAncestor = extra.RequireTwoFactorAuthenticationFromAncestor
	out.DuoRemoteFlowsEnabled = extra.DuoRemoteFlowsEnabled
	out.LockDuoRemoteFlowsEnabled = extra.LockDuoRemoteFlowsEnabled
	out.DeletionScheduled = g.MarkedForDeletion
	return out
}

// statisticsOutput mirrors a gl.Statistics into the local output shape.
func statisticsOutput(s *gl.Statistics) *StatisticsOutput {
	if s == nil {
		return nil
	}
	return &StatisticsOutput{
		CommitCount:           s.CommitCount,
		StorageSize:           s.StorageSize,
		RepositorySize:        s.RepositorySize,
		WikiSize:              s.WikiSize,
		LFSObjectsSize:        s.LFSObjectsSize,
		JobArtifactsSize:      s.JobArtifactsSize,
		PipelineArtifactsSize: s.PipelineArtifactsSize,
		PackagesSize:          s.PackagesSize,
		SnippetsSize:          s.SnippetsSize,
		UploadsSize:           s.UploadsSize,
		ContainerRegistrySize: s.ContainerRegistrySize,
	}
}

// rootStorageStatisticsOutput mirrors a gl.RootStorageStatistics into the
// local output shape.
func rootStorageStatisticsOutput(s *gl.RootStorageStatistics) *RootStorageStatisticsOutput {
	if s == nil {
		return nil
	}
	return &RootStorageStatisticsOutput{
		BuildArtifactsSize:               s.BuildArtifactsSize,
		ContainerRegistrySize:            s.ContainerRegistrySize,
		ContainerRegistrySizeIsEstimated: s.ContainerRegistrySizeIsEstimated,
		DependencyProxySize:              s.DependencyProxySize,
		LFSObjectsSize:                   s.LFSObjectsSize,
		PackagesSize:                     s.PackagesSize,
		PipelineArtifactsSize:            s.PipelineArtifactsSize,
		RepositorySize:                   s.RepositorySize,
		SnippetsSize:                     s.SnippetsSize,
		StorageSize:                      s.StorageSize,
		UploadsSize:                      s.UploadsSize,
		WikiSize:                         s.WikiSize,
	}
}

// branchProtectionDefaultsOutput mirrors a gl.BranchProtectionDefaults into the
// local output shape.
func branchProtectionDefaultsOutput(d *gl.BranchProtectionDefaults) *BranchProtectionDefaults {
	if d == nil {
		return nil
	}
	return &BranchProtectionDefaults{
		AllowedToPush:             groupAccessLevelsOutput(d.AllowedToPush),
		AllowForcePush:            d.AllowForcePush,
		AllowedToMerge:            groupAccessLevelsOutput(d.AllowedToMerge),
		DeveloperCanInitialPush:   d.DeveloperCanInitialPush,
		CodeOwnerApprovalRequired: d.CodeOwnerApprovalRequired,
	}
}

// groupAccessLevelsOutput mirrors a slice of gl.GroupAccessLevel into the local
// output shape.
func groupAccessLevelsOutput(levels []*gl.GroupAccessLevel) []GroupAccessLevelOutput {
	if len(levels) == 0 {
		return nil
	}
	out := make([]GroupAccessLevelOutput, 0, len(levels))
	for _, l := range levels {
		if l == nil {
			continue
		}
		var al int
		if l.AccessLevel != nil {
			al = int(*l.AccessLevel)
		}
		out = append(out, GroupAccessLevelOutput{AccessLevel: al})
	}
	return out
}

// customAttributesOutput mirrors a slice of gl.CustomAttribute into the local
// output shape.
func customAttributesOutput(attrs []*gl.CustomAttribute) []CustomAttributeOutput {
	if len(attrs) == 0 {
		return nil
	}
	out := make([]CustomAttributeOutput, 0, len(attrs))
	for _, a := range attrs {
		if a == nil {
			continue
		}
		out = append(out, CustomAttributeOutput{Key: a.Key, Value: a.Value})
	}
	return out
}

// sharedWithGroupsOutput mirrors a slice of gl.SharedWithGroup into the local
// output shape.
func sharedWithGroupsOutput(groups []gl.SharedWithGroup) []SharedWithGroupOutput {
	if len(groups) == 0 {
		return nil
	}
	out := make([]SharedWithGroupOutput, len(groups))
	for i, g := range groups {
		out[i] = SharedWithGroupOutput{
			GroupID:          g.GroupID,
			GroupName:        g.GroupName,
			GroupFullPath:    g.GroupFullPath,
			GroupAccessLevel: g.GroupAccessLevel,
			MemberRoleID:     g.MemberRoleID,
		}
		if g.ExpiresAt != nil {
			out[i].ExpiresAt = g.ExpiresAt.String()
		}
	}
	return out
}

// ldapGroupLinksOutput mirrors a slice of gl.LDAPGroupLink into the local
// output shape.
func ldapGroupLinksOutput(links []*gl.LDAPGroupLink) []LDAPGroupLinkOutput {
	if len(links) == 0 {
		return nil
	}
	out := make([]LDAPGroupLinkOutput, 0, len(links))
	for _, l := range links {
		if l == nil {
			continue
		}
		out = append(out, LDAPGroupLinkOutput{
			CN:           l.CN,
			Filter:       l.Filter,
			GroupAccess:  int(l.GroupAccess),
			Provider:     l.Provider,
			MemberRoleID: l.MemberRoleID,
		})
	}
	return out
}

// samlGroupLinksOutput mirrors a slice of gl.SAMLGroupLink into the local
// output shape.
func samlGroupLinksOutput(links []*gl.SAMLGroupLink) []SAMLGroupLinkOutput {
	if len(links) == 0 {
		return nil
	}
	out := make([]SAMLGroupLinkOutput, 0, len(links))
	for _, l := range links {
		if l == nil {
			continue
		}
		out = append(out, SAMLGroupLinkOutput{
			Name:         l.Name,
			AccessLevel:  int(l.AccessLevel),
			MemberRoleID: l.MemberRoleID,
			Provider:     l.Provider,
		})
	}
	return out
}

// projectItemsFromGroup maps a page of gl.Project into the local ProjectItem
// shape: the deprecated embedded slices (Group.Projects, Group.SharedProjects)
// and the two group project lists. simple says GitLab rendered
// BasicProjectDetails, which carries no archived flag, so the item leaves it
// unset rather than claiming false.
func projectItemsFromGroup(projects []*gl.Project, simple bool) []ProjectItem {
	if len(projects) == 0 {
		return nil
	}
	out := make([]ProjectItem, len(projects))
	for i, p := range projects {
		out[i] = ProjectItem{
			ID:                p.ID,
			Name:              p.Name,
			NameWithNamespace: p.NameWithNamespace,
			Path:              p.Path,
			PathWithNamespace: p.PathWithNamespace,
			Description:       p.Description,
			Visibility:        string(p.Visibility),
			WebURL:            p.WebURL,
			HTTPURLToRepo:     p.HTTPURLToRepo,
			SSHURLToRepo:      p.SSHURLToRepo,
			DefaultBranch:     p.DefaultBranch,
			Topics:            p.Topics,
			StarCount:         p.StarCount,
			ForksCount:        p.ForksCount,
			CreatedAt:         toolutil.RFC3339Ptr(p.CreatedAt),
			LastActivityAt:    toolutil.RFC3339Ptr(p.LastActivityAt),
		}
		if !simple {
			out[i].Archived = new(p.Archived)
		}
	}
	return out
}

// MemberToOutput converts a GitLab API [gl.GroupMember] to the MCP tool output
// format, surfacing the full created_by, group_saml_identity, and member_role
// sub-objects (1:1 audit policy: full nested objects), and takes the fields
// the capture read beside the SDK.
func MemberToOutput(m *gl.GroupMember, extra toolutil.MemberExtra) MemberOutput {
	out := MemberOutput{
		ID:                m.ID,
		Username:          m.Username,
		Name:              m.Name,
		State:             m.State,
		Locked:            extra.Locked,
		AvatarURL:         m.AvatarURL,
		AccessLevel:       int(m.AccessLevel),
		WebURL:            m.WebURL,
		Email:             m.Email,
		PublicEmail:       m.PublicEmail,
		TwoFactorEnabled:  extra.TwoFactorEnabled,
		IsUsingSeat:       m.IsUsingSeat,
		CreatedBy:         memberUserOutput(m.CreatedBy),
		GroupSAMLIdentity: samlIdentityOutput(m.GroupSAMLIdentity),
		GroupSCIMIdentity: extra.GroupSCIMIdentity,
		Override:          extra.Override,
		MembershipState:   extra.MembershipState,
		MemberRole:        memberRoleOutput(m.MemberRole, extra.MemberRole),
	}
	if m.CreatedAt != nil {
		out.CreatedAt = m.CreatedAt.Format(time.RFC3339)
	}
	if m.ExpiresAt != nil {
		out.ExpiresAt = m.ExpiresAt.String()
	}
	return out
}

// memberUserOutput mirrors a gl.MemberCreatedBy into the shared output shape.
func memberUserOutput(u *gl.MemberCreatedBy) *MemberUserOutput {
	return toolutil.NewMemberUserOutput(u)
}

// samlIdentityOutput mirrors a gl.GroupMemberSAMLIdentity into the shared
// output shape.
func samlIdentityOutput(s *gl.GroupMemberSAMLIdentity) *SAMLIdentityOutput {
	return toolutil.NewSAMLIdentityOutput(s)
}

// memberRoleOutput mirrors a gl.MemberRole and the permissions the capture
// read beside it into the shared output shape.
func memberRoleOutput(r *gl.MemberRole, extra *toolutil.MemberRoleExtra) *MemberRoleOutput {
	return toolutil.NewMemberRoleOutput(r, extra)
}

// listGroupsOptions builds the SDK options for [List] from the tool input,
// applying pagination and every supported group filter, and refusing a
// marked_for_deletion_on it cannot read.
func listGroupsOptions(input ListInput) (*gl.ListGroupsOptions, error) {
	opts := &gl.ListGroupsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	if input.Owned {
		opts.Owned = new(true)
	}
	if input.TopLevelOnly {
		opts.TopLevelOnly = new(true)
	}
	if input.OrderBy != "" {
		opts.OrderBy = new(input.OrderBy)
	}
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}
	if input.Visibility != "" {
		opts.Visibility = new(gl.VisibilityValue(input.Visibility))
	}
	opts.AllAvailable = input.AllAvailable
	if input.Statistics {
		opts.Statistics = new(true)
	}
	if input.WithCustomAttributes {
		opts.WithCustomAttributes = new(true)
	}
	// Converted unguarded: the filter is a map type, so an empty input becomes
	// a nil filter and writes back the nil the option already held. The guard
	// that used to stand here could not change a result, in the options or on
	// the wire, and no input could reach its other side.
	opts.CustomAttributes = gl.CustomAttributesFilter(input.CustomAttributes)
	if len(input.SkipGroups) > 0 {
		opts.SkipGroups = &input.SkipGroups
	}
	if input.MinAccessLevel > 0 {
		opts.MinAccessLevel = new(gl.AccessLevelValue(input.MinAccessLevel))
	}
	if input.RepositoryStorage != "" {
		opts.RepositoryStorage = new(input.RepositoryStorage)
	}
	if input.Active != nil {
		opts.Active = input.Active
	}
	if input.Archived != nil {
		opts.Archived = input.Archived
	}
	markedOn, err := markedForDeletionOn(input.MarkedForDeletionOn)
	if err != nil {
		return nil, err
	}
	opts.MarkedForDeletionOn = markedOn
	return opts, nil
}

// markedForDeletionOn reads the marked_for_deletion_on filter both group
// lists share. A value that does not parse is refused: the guard this
// replaced dropped it, and the list answered every group rather than those
// marked on the day asked for (issue 1308).
func markedForDeletionOn(value string) (*gl.ISOTime, error) {
	return toolutil.ParseDateField("marked_for_deletion_on", value)
}

// List retrieves a paginated list of GitLab groups visible to the
// authenticated user. Supports filtering by search term, ownership, and
// top-level-only restriction. Returns the groups with pagination metadata.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}

	opts, err := listGroupsOptions(input)
	if err != nil {
		return ListOutput{}, fmt.Errorf("List: %w", err)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	groups, resp, err := client.GL().Groups.ListGroups(opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("List", err, http.StatusUnauthorized, toolutil.HintTokenRefused)
	}

	return groupListOutput("List", groups, resp, captured)
}

// Get retrieves a single GitLab group by its ID or URL-encoded path.
// Returns the group details or an error if the group is not found.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (DetailOutput, error) {
	if err := ctx.Err(); err != nil {
		return DetailOutput{}, err
	}
	if input.GroupID == "" {
		return DetailOutput{}, errors.New("Get: group_id is required. Use group.list to find the ID first, then pass it as group_id")
	}

	opts := &gl.GetGroupOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.WithCustomAttributes {
		opts.WithCustomAttributes = new(true)
	}
	if input.WithProjects != nil {
		opts.WithProjects = input.WithProjects //nolint:staticcheck // SA1019: mirror deprecated SDK option for 1:1 API coverage
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	g, _, err := client.GL().Groups.GetGroup(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return DetailOutput{}, toolutil.WrapErrWithStatusHint("Get", err, http.StatusNotFound,
			"verify group_id (numeric ID or full path like 'group/subgroup'); URL-encode '/' as '%2F' when using paths")
	}
	return groupDetail("Get", g, captured)
}

// membersListOptions builds the ListAllGroupMembers options from the input,
// applying offset pagination and every supported member filter. Split
// out of MembersList for the reason [listGroupsOptions] is split out of List,
// and so that the filters a request does and does not carry can be asserted
// without an answer standing in the way.
func membersListOptions(input MembersListInput) *gl.ListGroupMembersOptions {
	opts := &gl.ListGroupMembersOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Query != "" {
		opts.Query = new(input.Query)
	}
	if len(input.UserIDs) > 0 {
		opts.UserIDs = &input.UserIDs
	}
	if input.ShowSeatInfo != nil {
		opts.ShowSeatInfo = input.ShowSeatInfo
	}
	return opts
}

// MembersList retrieves all members of a GitLab group, including
// inherited members from parent groups. Supports filtering by name or
// username and pagination. Returns the member list with pagination metadata.
func MembersList(ctx context.Context, client *gitlabclient.Client, input MembersListInput) (MemberListOutput, error) {
	if err := ctx.Err(); err != nil {
		return MemberListOutput{}, err
	}
	if input.GroupID == "" {
		return MemberListOutput{}, errors.New("MembersList: group_id is required. Use group.list to find the ID first, then pass it as group_id")
	}

	opts := membersListOptions(input)

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	memberList, resp, err := client.GL().Groups.ListAllGroupMembers(string(input.GroupID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"state": input.State}))
	if err != nil {
		return MemberListOutput{}, toolutil.WrapErrWithStatusHint("MembersList", err, http.StatusNotFound,
			"verify group_id with group.get; private group membership requires the caller to be a member")
	}
	extras, err := toolutil.CapturedMembers(captured, len(memberList))
	if err != nil {
		return MemberListOutput{}, toolutil.WrapErr("MembersList", err)
	}

	out := MemberListOutput{
		Members:    make([]MemberOutput, len(memberList)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, m := range memberList {
		out.Members[i] = MemberToOutput(m, extras[i])
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// SubgroupsList retrieves a paginated list of descendant groups (subgroups)
// for a given parent group. Supports filtering by search term and pagination.
// Returns the subgroups with pagination metadata.
func SubgroupsList(ctx context.Context, client *gitlabclient.Client, input SubgroupsListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.GroupID == "" {
		return ListOutput{}, errors.New("SubgroupsList: group_id is required. Use group.list to find the ID first, then pass it as group_id")
	}

	opts, err := subgroupsListOptions(input)
	if err != nil {
		return ListOutput{}, fmt.Errorf("SubgroupsList: %w", err)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	groups, resp, err := client.GL().Groups.ListDescendantGroups(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("SubgroupsList", err, http.StatusNotFound,
			"verify group_id with group.get; subgroup listing returns descendants at all depths")
	}

	return groupListOutput("SubgroupsList", groups, resp, captured)
}

// subgroupsListOptions builds the ListDescendantGroups options from the input,
// applying offset pagination and every supported descendant-group
// filter. Split out of SubgroupsList to keep that handler's cyclomatic
// complexity flat. A marked_for_deletion_on it cannot read is refused.
func subgroupsListOptions(input SubgroupsListInput) (*gl.ListDescendantGroupsOptions, error) {
	opts := &gl.ListDescendantGroupsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	opts.AllAvailable = input.AllAvailable
	if input.Owned {
		opts.Owned = new(true)
	}
	if input.MinAccessLevel > 0 {
		opts.MinAccessLevel = new(gl.AccessLevelValue(input.MinAccessLevel))
	}
	if input.OrderBy != "" {
		opts.OrderBy = new(input.OrderBy)
	}
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}
	if input.Statistics {
		opts.Statistics = new(true)
	}
	if input.Visibility != "" {
		opts.Visibility = new(gl.VisibilityValue(input.Visibility))
	}
	if input.TopLevelOnly {
		opts.TopLevelOnly = new(true)
	}
	if input.WithCustomAttributes {
		opts.WithCustomAttributes = new(true)
	}
	// Converted unguarded: the filter is a map type, so an empty input becomes
	// a nil filter and writes back the nil the option already held. The guard
	// that used to stand here could not change a result, in the options or on
	// the wire, and no input could reach its other side.
	opts.CustomAttributes = gl.CustomAttributesFilter(input.CustomAttributes)
	if len(input.SkipGroups) > 0 {
		opts.SkipGroups = &input.SkipGroups
	}
	if input.RepositoryStorage != "" {
		opts.RepositoryStorage = new(input.RepositoryStorage)
	}
	if input.Active != nil {
		opts.Active = input.Active
	}
	if input.Archived != nil {
		opts.Archived = input.Archived
	}
	markedOn, err := markedForDeletionOn(input.MarkedForDeletionOn)
	if err != nil {
		return nil, err
	}
	opts.MarkedForDeletionOn = markedOn
	return opts, nil
}

// ---------------------------------------------------------------------------
// Input types for new group operations
// ---------------------------------------------------------------------------.

// BranchProtectionDefaultsInput mirrors gl.DefaultBranchProtectionDefaultsOptions
// (the default_branch_protection_defaults object on create/update). Access
// levels in allowed_to_push / allowed_to_merge are given as a list of integer
// access levels; GitLab applies the lowest provided level
// (Projects::ProtectDefaultBranchService), and Admin when the list names none.
// GitLab.com refuses the Admin level, so the protection is never saved there,
// and Gitlab::Access::DefaultBranchProtection#any? skips the protection where
// force push is allowed and neither list names a level other than Developer.
type BranchProtectionDefaultsInput struct {
	AllowedToPush             []int `json:"allowed_to_push,omitempty"              jsonschema:"Access levels allowed to push (0=No access, 30=Developer, 40=Maintainer, 60=Admin, not on GitLab.com). GitLab applies the lowest provided. An empty list admits administrators only, except that it leaves the default branch unprotected on GitLab.com, and anywhere when allow_force_push is true and neither list names a level other than 30"`
	AllowForcePush            *bool `json:"allow_force_push,omitempty"             jsonschema:"Allow force push on the default branch"`
	AllowedToMerge            []int `json:"allowed_to_merge,omitempty"             jsonschema:"Access levels allowed to merge (0=No access, 30=Developer, 40=Maintainer, 60=Admin, not on GitLab.com). GitLab applies the lowest provided. An empty list admits administrators only, except that it leaves the default branch unprotected on GitLab.com, and anywhere when allow_force_push is true and neither list names a level other than 30"`
	DeveloperCanInitialPush   *bool `json:"developer_can_initial_push,omitempty"   jsonschema:"Allow developers to make the initial push to the default branch"`
	CodeOwnerApprovalRequired *bool `json:"code_owner_approval_required,omitempty" jsonschema:"Require code owner approval before merging into the default branch"`
}

// toDefaultBranchProtectionDefaultsOptions converts the input into the SDK
// options shape, returning nil when no field was supplied.
func (b *BranchProtectionDefaultsInput) toOptions() *gl.DefaultBranchProtectionDefaultsOptions {
	if b == nil {
		return nil
	}
	opts := &gl.DefaultBranchProtectionDefaultsOptions{
		AllowForcePush:            b.AllowForcePush,
		DeveloperCanInitialPush:   b.DeveloperCanInitialPush,
		CodeOwnerApprovalRequired: b.CodeOwnerApprovalRequired,
		AllowedToPush:             accessLevelOptions(b.AllowedToPush),
		AllowedToMerge:            accessLevelOptions(b.AllowedToMerge),
	}
	return opts
}

// accessLevelOptions converts integer access levels into the SDK
// []*gl.GroupAccessLevel slice shape. A list never given stays nil, which
// client-go leaves out of the body, and an empty one stays empty, which it
// sends.
func accessLevelOptions(levels []int) []*gl.GroupAccessLevel {
	if levels == nil {
		return nil
	}
	out := make([]*gl.GroupAccessLevel, len(levels))
	for i, l := range levels {
		out[i] = &gl.GroupAccessLevel{AccessLevel: new(gl.AccessLevelValue(l))}
	}
	return out
}

// AISettingsAttributesInput is the ai_settings_attributes object of a group
// create and update, the AI settings ee/lib/ee/api/helpers/groups_helpers.rb
// declares as one hash and client-go's GroupAISettingsAttributesOptions
// models. GitLab keeps the object only where GitLab Duo is available to the
// group (Ai::DuoSettings::GroupParams#duo_settings_available_for?): on
// Premium or Ultimate, or on a Free namespace with a GitLab Credits add-on,
// so the field that holds it carries no tier tag, as duo_features_enabled
// does not (issue 1240). The keys apply on different tiers and deployments,
// which each description states.
//
// Eleven carry the need of GitLab.com, where GitLab reads the value of the
// top-level group. Another instance at v19.7.0-ee does nothing with them: the
// group update drops the file attachments and the Auto model routing
// (strip_self_managed_file_attachments_setting! and
// strip_unavailable_auto_model_routing_setting! in
// ee/app/services/ee/groups/update_service.rb), and the rest are read from the
// setting of the instance, web search and the Agent Platform itself in
// ee/lib/ai/duo_workflow.rb, the sandbox and its network access through
// parent_settings in ee/lib/gitlab/duo_workflow/sandbox.rb, the two access
// levels that execute through resolve_ai_settings in
// ee/app/models/concerns/ai/customizable_permission.rb, and the foundational
// agents in ee/app/models/ai/user_authorizer.rb.
//
// The others stay offered. GitLab documents ai_usage_data_collection_enabled
// for GitLab.com alone, but its code reads the group's value without asking
// where it runs. minimum_access_level_manage and
// minimum_access_level_enable_on_projects are stored and shown on every
// instance and read by nothing else, so nothing there tells GitLab.com from
// another.
type AISettingsAttributesInput struct {
	AllowAllUnixSockets                 *bool  `json:"allow_all_unix_sockets,omitempty"                  build:"gitlab.com" jsonschema:"Allow all Unix sockets for network access of GitLab Duo Agent Platform. Top-level groups on GitLab.com only"`
	AllowProjectExtension               *bool  `json:"allow_project_extension,omitempty"                 build:"gitlab.com" jsonschema:"Allow projects to extend the network access domain allowlist of GitLab Duo Agent Platform. Top-level groups on GitLab.com only"`
	IncludeRecommendedAllowed           *bool  `json:"include_recommended_allowed,omitempty"             build:"gitlab.com" jsonschema:"Include the recommended domains in the network access allowlist of GitLab Duo Agent Platform. Top-level groups on GitLab.com only"`
	PromptInjectionProtectionLevel      string `json:"prompt_injection_protection_level,omitempty"       jsonschema:"Prompt injection protection level (no_checks, log_only, interrupt)"`
	AICatalogRestrictedToGroupHierarchy *bool  `json:"ai_catalog_restricted_to_group_hierarchy,omitempty" jsonschema:"Confine the AI Catalog to items in this top-level group hierarchy. Top-level groups only. Premium and Ultimate only"`
	DuoAgentPlatformEnabled             *bool  `json:"duo_agent_platform_enabled,omitempty"              build:"gitlab.com" jsonschema:"Enable GitLab Duo Agent Platform features. Top-level groups on GitLab.com only, on Premium and Ultimate or with GitLab Credits on a Free namespace"`
	DuoWorkflowMCPEnabled               *bool  `json:"duo_workflow_mcp_enabled,omitempty"                jsonschema:"Enable MCP support for GitLab Duo Agent Platform. Premium and Ultimate, or GitLab Credits on a Free namespace on GitLab.com"`
	AIUsageDataCollectionEnabled        *bool  `json:"ai_usage_data_collection_enabled,omitempty"        jsonschema:"Enable AI usage data collection for this group. GitLab.com only"`
	DuoWorkflowFileAttachmentsEnabled   *bool  `json:"duo_workflow_file_attachments_enabled,omitempty"   build:"gitlab.com" jsonschema:"Allow file attachments in GitLab Duo Chat. Top-level groups on GitLab.com only"`
	FoundationalAgentsDefaultEnabled    *bool  `json:"foundational_agents_default_enabled,omitempty"     build:"gitlab.com" jsonschema:"Enable new foundational agents by default. Top-level groups on GitLab.com only"`
	RequireSandbox                      *bool  `json:"require_sandbox,omitempty"                         build:"gitlab.com" jsonschema:"Fail the flows that run on GitLab Runner when the execution environment sandbox is unavailable. Top-level groups on GitLab.com only"`
	WebSearchEnabled                    *bool  `json:"web_search_enabled,omitempty"                      build:"gitlab.com" jsonschema:"Allow web search in GitLab Duo Chat. Top-level groups on GitLab.com only"`
	AutoModelRoutingEnabled             *bool  `json:"auto_model_routing_enabled,omitempty"              build:"gitlab.com" jsonschema:"Turn on Auto model routing for Duo Developer. Top-level groups on GitLab.com only. Needs the duo_developer_model_routing feature flag. GitLab 19.7 or later"`
	ExternalAgentAuditContentEnabled    *bool  `json:"external_agent_audit_event_content_enabled,omitempty" jsonschema:"Keep prompts, tool arguments and other content in the AI audit events of external agent sessions that glab uploads. Pass false to keep their metadata alone. Top-level groups only. GitLab 19.7 or later"`
	MinimumAccessLevelEnableOnProjects  *int   `json:"minimum_access_level_enable_on_projects,omitempty" jsonschema:"Minimum access level to enable GitLab Duo Agent Platform on projects (30=Developer, 40=Maintainer, 50=Owner). Needs the dap_group_customizable_permissions feature flag"`
	MinimumAccessLevelExecute           *int   `json:"minimum_access_level_execute,omitempty"            build:"gitlab.com" jsonschema:"Minimum access level to use GitLab Duo Agent Platform features (10=Guest, 15=Planner, 20=Reporter, 30=Developer, 40=Maintainer, 50=Owner). Top-level groups on GitLab.com only. Needs the dap_group_customizable_permissions feature flag"`
	MinimumAccessLevelExecuteAsync      *int   `json:"minimum_access_level_execute_async,omitempty"      build:"gitlab.com" jsonschema:"Minimum access level to run GitLab Duo Agent Platform features in CI/CD (30=Developer, 40=Maintainer, 50=Owner). Top-level groups on GitLab.com only. Needs the dap_group_customizable_permissions feature flag"`
	MinimumAccessLevelManage            *int   `json:"minimum_access_level_manage,omitempty"             jsonschema:"Minimum access level to manage GitLab Duo Agent Platform (30=Developer, 40=Maintainer, 50=Owner). Needs the dap_group_customizable_permissions feature flag"`
}

// toOptions converts the input into the SDK options shape, returning nil when
// the object was not supplied, so the request carries no ai_settings_attributes
// at all rather than an empty hash.
func (a *AISettingsAttributesInput) toOptions() *gl.GroupAISettingsAttributesOptions {
	if a == nil {
		return nil
	}
	opts := &gl.GroupAISettingsAttributesOptions{
		AllowAllUnixSockets:                   a.AllowAllUnixSockets,
		AllowProjectExtension:                 a.AllowProjectExtension,
		IncludeRecommendedAllowed:             a.IncludeRecommendedAllowed,
		AICatalogRestrictedToGroupHierarchy:   a.AICatalogRestrictedToGroupHierarchy,
		DuoAgentPlatformEnabled:               a.DuoAgentPlatformEnabled,
		DuoWorkflowMCPEnabled:                 a.DuoWorkflowMCPEnabled,
		AIUsageDataCollectionEnabled:          a.AIUsageDataCollectionEnabled,
		DuoWorkflowFileAttachmentsEnabled:     a.DuoWorkflowFileAttachmentsEnabled,
		FoundationalAgentsDefaultEnabled:      a.FoundationalAgentsDefaultEnabled,
		RequireSandbox:                        a.RequireSandbox,
		WebSearchEnabled:                      a.WebSearchEnabled,
		AutoModelRoutingEnabled:               a.AutoModelRoutingEnabled,
		ExternalAgentAuditEventContentEnabled: a.ExternalAgentAuditContentEnabled,
		MinimumAccessLevelEnableOnProjects:    accessLevelOption(a.MinimumAccessLevelEnableOnProjects),
		MinimumAccessLevelExecute:             accessLevelOption(a.MinimumAccessLevelExecute),
		MinimumAccessLevelExecuteAsync:        accessLevelOption(a.MinimumAccessLevelExecuteAsync),
		MinimumAccessLevelManage:              accessLevelOption(a.MinimumAccessLevelManage),
	}
	if a.PromptInjectionProtectionLevel != "" {
		opts.PromptInjectionProtectionLevel = new(gl.PromptInjectionProtectionLevelValue(a.PromptInjectionProtectionLevel))
	}
	return opts
}

// accessLevelOption converts an optional integer access level into the SDK's
// typed pointer, keeping an absent level absent.
func accessLevelOption(level *int) *gl.AccessLevelValue {
	if level == nil {
		return nil
	}
	return new(gl.AccessLevelValue(*level))
}

// CreateInput defines parameters for creating a group.
//
// It offers what POST /groups declares, and not eight settings client-go's
// CreateGroupOptions carries that the route drops (issue 1670): the math
// rendering limits, web-based commit signing, personal snippets and the five
// unique project download limit settings. GitLab declares them only on PUT
// /groups/:id (optional_update_params in lib/api/helpers/groups_helpers.rb and
// optional_update_params_ee in ee/lib/ee/api/helpers/groups_helpers.rb), and
// Groups::CreateService deletes math_rendering_limits_enabled besides, so a
// group created with them came back without them. group.update sets them.
type CreateInput struct {
	Name                 string `json:"name"                          jsonschema:"Group name,required"`
	Path                 string `json:"path,omitempty"                jsonschema:"Group URL path,required"`
	Description          string `json:"description,omitempty"         jsonschema:"Group description"`
	Visibility           string `json:"visibility,omitempty"          jsonschema:"Visibility level (private, internal, public)"`
	ParentID             int64  `json:"parent_id,omitempty"           jsonschema:"Parent group ID (creates a subgroup)"`
	OrganizationID       *int64 `json:"organization_id,omitempty"     jsonschema:"Organization ID to create the group in (GitLab.com multi-organization. Defaults to the default organization)"`
	RequestAccessEnabled *bool  `json:"request_access_enabled,omitempty" jsonschema:"Allow users to request access"`
	LFSEnabled           *bool  `json:"lfs_enabled,omitempty"         jsonschema:"Enable Git LFS"`
	DefaultBranch        string `json:"default_branch,omitempty"      jsonschema:"Default branch name"`
	CRMEnabled           *bool  `json:"crm_enabled,omitempty"         jsonschema:"Enable Customer Relations Management (CRM) for the group"`

	AutoDevopsEnabled               *bool                          `json:"auto_devops_enabled,omitempty"                jsonschema:"Enable Auto DevOps for projects in this group"`
	DefaultBranchProtection         *int64                         `json:"default_branch_protection,omitempty"          jsonschema:"Deprecated: default branch protection level (0=none,1=partial,2=full,3=initial push,4=fully protected). Prefer default_branch_protection_defaults"`
	DefaultBranchProtectionDefaults *BranchProtectionDefaultsInput `json:"default_branch_protection_defaults,omitempty" jsonschema:"Default branch protection settings object"`
	DuoAvailability                 string                         `json:"duo_availability,omitempty"                   build:"ee" jsonschema:"GitLab Duo availability (always_on, default_on, default_off, never_on). always_on and never_on also lock the setting for every subgroup and project"`
	EmailsEnabled                   *bool                          `json:"emails_enabled,omitempty"                     jsonschema:"Enable email notifications"`
	EmailsDisabled                  *bool                          `json:"emails_disabled,omitempty"                    jsonschema:"Deprecated: disable email notifications. Prefer emails_enabled"`
	EnabledGitAccessProtocol        string                         `json:"enabled_git_access_protocol,omitempty"        jsonschema:"Allowed Git access protocol (ssh, http, all)"`
	ExperimentFeaturesEnabled       *bool                          `json:"experiment_features_enabled,omitempty"        build:"ee" jsonschema:"Enable experimental features"`
	ExtraSharedRunnersMinutesLimit  *int64                         `json:"extra_shared_runners_minutes_limit,omitempty" build:"ee" jsonschema:"Extra shared runner compute-minutes (administrators only). Needs GitLab Enterprise Edition"`
	MembershipLock                  *bool                          `json:"membership_lock,omitempty"                    build:"ee" jsonschema:"Prevent members from being added to projects in this group. Needs GitLab Enterprise Edition"`
	MentionsDisabled                *bool                          `json:"mentions_disabled,omitempty"                  jsonschema:"Disable @-mention notifications"`
	ProjectCreationLevel            string                         `json:"project_creation_level,omitempty"             jsonschema:"Who can create projects (noone, owner, maintainer, developer, administrator)"`
	RequireTwoFactorAuth            *bool                          `json:"require_two_factor_authentication,omitempty"  jsonschema:"Require two-factor authentication for members"`
	ShareWithGroupLock              *bool                          `json:"share_with_group_lock,omitempty"              jsonschema:"Prevent sharing projects in this group with other groups"`
	SharedRunnersMinutesLimit       *int64                         `json:"shared_runners_minutes_limit,omitempty"       build:"ee" jsonschema:"Shared runner compute-minutes limit (administrators only). Needs GitLab Enterprise Edition"`
	SubGroupCreationLevel           string                         `json:"subgroup_creation_level,omitempty"            jsonschema:"Who can create subgroups (owner, maintainer)"`
	TwoFactorGracePeriod            *int64                         `json:"two_factor_grace_period,omitempty"            jsonschema:"Grace period in hours before two-factor authentication is enforced"`
	WikiAccessLevel                 string                         `json:"wiki_access_level,omitempty"                  build:"registration" jsonschema:"Wiki access level (disabled, private, enabled). Needs Premium or Ultimate, or a self-managed Enterprise Edition on Free with registration features turned on, as group wikis do"`
	AISettingsAttributes            *AISettingsAttributesInput     `json:"ai_settings_attributes,omitempty"             build:"ee" jsonschema:"AI settings of the group. GitLab keeps them only where GitLab Duo is available to the group, on Premium or Ultimate or with GitLab Credits on a Free namespace, and drops them elsewhere"`
	DuoRemoteFlowsAvailability      *bool                          `json:"duo_remote_flows_availability,omitempty"      tier:"premium" jsonschema:"Enable GitLab Duo remote flows for this group (Premium/Ultimate)"`

	// Avatar is uploaded with the create, which GitLab takes only as a
	// multipart form.
	Avatar *AvatarInput `json:"avatar,omitempty" jsonschema:"Avatar image to upload with the group, from a local file or base64 content. With it, default_branch_protection_defaults may name one access level each for allowed_to_push and allowed_to_merge, since the upload is refused with more"`

	SharedSettingsInput
	LDAPLinkInput
}

// UpdateInput defines parameters for updating a group.
type UpdateInput struct {
	GroupID                      toolutil.StringOrInt `json:"group_id"                jsonschema:"Group ID or URL-encoded path,required"`
	Name                         string               `json:"name,omitempty"          jsonschema:"Group name"`
	Path                         string               `json:"path,omitempty"          jsonschema:"Group URL path"`
	Description                  *string              `json:"description,omitempty"   jsonschema:"Group description. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Visibility                   string               `json:"visibility,omitempty"    jsonschema:"Visibility level (private, internal, public)"`
	RequestAccessEnabled         *bool                `json:"request_access_enabled,omitempty" jsonschema:"Allow users to request access"`
	LFSEnabled                   *bool                `json:"lfs_enabled,omitempty"   jsonschema:"Enable Git LFS"`
	DefaultBranch                *string              `json:"default_branch,omitempty" jsonschema:"Default branch name for new projects. Pass an empty string to remove it, so new projects fall back to the instance default. Omit the field to leave it untouched"`
	MathRenderingLimitsEnabled   *bool                `json:"math_rendering_limits_enabled,omitempty"   jsonschema:"Enable math rendering limits"`
	WebBasedCommitSigningEnabled *bool                `json:"web_based_commit_signing_enabled,omitempty" build:"gitlab.com" jsonschema:"Sign the commits made in the GitLab UI in every project of this group. GitLab.com only: GitLab drops it elsewhere"`
	AllowPersonalSnippets        *bool                `json:"allow_personal_snippets,omitempty"          tier:"premium" jsonschema:"Allow the group's enterprise users to create personal snippets. Takes effect only on a top-level group of GitLab.com on Premium or Ultimate"`
	CRMEnabled                   *bool                `json:"crm_enabled,omitempty"         jsonschema:"Enable Customer Relations Management (CRM) for the group"`

	AutoDevopsEnabled               *bool                          `json:"auto_devops_enabled,omitempty"                jsonschema:"Enable Auto DevOps for projects in this group"`
	DefaultBranchProtection         *int64                         `json:"default_branch_protection,omitempty"          jsonschema:"Deprecated: default branch protection level (0=none,1=partial,2=full,3=initial push,4=fully protected). Prefer default_branch_protection_defaults"`
	DefaultBranchProtectionDefaults *BranchProtectionDefaultsInput `json:"default_branch_protection_defaults,omitempty" jsonschema:"Default branch protection settings object"`
	DuoAvailability                 string                         `json:"duo_availability,omitempty"                   build:"ee" jsonschema:"GitLab Duo availability (always_on, default_on, default_off, never_on). always_on and never_on also lock the setting for every subgroup and project"`
	DuoFeaturesEnabled              *bool                          `json:"duo_features_enabled,omitempty"               build:"ee" jsonschema:"Enable GitLab Duo features. GitLab Duo needs Premium or Ultimate, or GitLab Credits on a Free namespace, and elsewhere the setting has no effect"`
	LockDuoFeaturesEnabled          *bool                          `json:"lock_duo_features_enabled,omitempty"          build:"ee" jsonschema:"Prevent subgroups from changing the Duo features setting. GitLab Duo needs Premium or Ultimate, or GitLab Credits on a Free namespace, and elsewhere the setting has no effect"`
	EmailsEnabled                   *bool                          `json:"emails_enabled,omitempty"                     jsonschema:"Enable email notifications"`
	EmailsDisabled                  *bool                          `json:"emails_disabled,omitempty"                    jsonschema:"Deprecated: disable email notifications. Prefer emails_enabled"`
	EnabledGitAccessProtocol        string                         `json:"enabled_git_access_protocol,omitempty"        jsonschema:"Allowed Git access protocol (ssh, http, all)"`
	ExperimentFeaturesEnabled       *bool                          `json:"experiment_features_enabled,omitempty"        build:"ee" jsonschema:"Enable experimental features"`
	ExtraSharedRunnersMinutesLimit  *int64                         `json:"extra_shared_runners_minutes_limit,omitempty" build:"ee" jsonschema:"Extra shared runner compute-minutes (administrators only). Needs GitLab Enterprise Edition"`
	FileTemplateProjectID           *int64                         `json:"file_template_project_id,omitempty"           build:"registration" jsonschema:"Project ID providing file templates for this group. Needs Premium or Ultimate, or a self-managed Enterprise Edition on Free with registration features turned on: anywhere else GitLab ignores it"`
	IPRestrictionRanges             *string                        `json:"ip_restriction_ranges,omitempty"              build:"registration" jsonschema:"Comma-separated list of IP addresses or subnet masks allowed to access the group. Needs Premium or Ultimate, or a self-managed Enterprise Edition on Free with registration features turned on: anywhere else GitLab ignores it. Pass an empty string to remove the restriction. Omit the field to leave it untouched"`
	AllowedEmailDomainsList         *string                        `json:"allowed_email_domains_list,omitempty"         tier:"premium" jsonschema:"Comma-separated list of email domains allowed for members (Premium/Ultimate). Pass an empty string to allow every domain again. Omit the field to leave it untouched"`
	LockMathRenderingLimitsEnabled  *bool                          `json:"lock_math_rendering_limits_enabled,omitempty" jsonschema:"Prevent subgroups from changing the math rendering limits setting"`
	MaxArtifactsSize                *int64                         `json:"max_artifacts_size,omitempty"                 jsonschema:"Maximum job artifacts size in MB (administrators only)"`
	MembershipLock                  *bool                          `json:"membership_lock,omitempty"                    build:"ee" jsonschema:"Prevent members from being added to projects in this group. Needs GitLab Enterprise Edition"`
	MentionsDisabled                *bool                          `json:"mentions_disabled,omitempty"                  jsonschema:"Disable @-mention notifications"`
	PreventForkingOutsideGroup      *bool                          `json:"prevent_forking_outside_group,omitempty"      tier:"premium" jsonschema:"Prevent forking projects outside the group (Premium/Ultimate)"`
	PreventSharingGroupsOutside     *bool                          `json:"prevent_sharing_groups_outside_hierarchy,omitempty" jsonschema:"Prevent inviting groups outside this group's hierarchy"`
	ProjectCreationLevel            string                         `json:"project_creation_level,omitempty"             jsonschema:"Who can create projects (noone, owner, maintainer, developer, administrator)"`
	RequireTwoFactorAuth            *bool                          `json:"require_two_factor_authentication,omitempty"  jsonschema:"Require two-factor authentication for members"`
	ShareWithGroupLock              *bool                          `json:"share_with_group_lock,omitempty"              jsonschema:"Prevent sharing projects in this group with other groups"`
	SharedRunnersMinutesLimit       *int64                         `json:"shared_runners_minutes_limit,omitempty"       build:"ee" jsonschema:"Shared runner compute-minutes limit (administrators only). Needs GitLab Enterprise Edition"`
	SharedRunnersSetting            string                         `json:"shared_runners_setting,omitempty"             jsonschema:"Shared runners setting (enabled, disabled_and_overridable, disabled_and_unoverridable)"`
	SubGroupCreationLevel           string                         `json:"subgroup_creation_level,omitempty"            jsonschema:"Who can create subgroups (owner, maintainer)"`
	StepUpAuthRequiredOAuthProvider *string                        `json:"step_up_auth_required_oauth_provider,omitempty" jsonschema:"OAuth provider required for step-up authentication. Pass an empty string to turn step-up authentication off. Omit the field to leave it untouched"`
	TwoFactorGracePeriod            *int64                         `json:"two_factor_grace_period,omitempty"            jsonschema:"Grace period in hours before two-factor authentication is enforced"`
	WikiAccessLevel                 string                         `json:"wiki_access_level,omitempty"                  build:"registration" jsonschema:"Wiki access level (disabled, private, enabled). Needs Premium or Ultimate, or a self-managed Enterprise Edition on Free with registration features turned on, as group wikis do"`

	OnlyAllowMergeIfPipelineSucceeds          *bool `json:"only_allow_merge_if_pipeline_succeeds,omitempty"           tier:"premium" jsonschema:"Only allow merging when the pipeline succeeds"`
	AllowMergeOnSkippedPipeline               *bool `json:"allow_merge_on_skipped_pipeline,omitempty"                tier:"premium" jsonschema:"Allow merging when the pipeline is skipped"`
	OnlyAllowMergeIfAllDiscussionsAreResolved *bool `json:"only_allow_merge_if_all_discussions_are_resolved,omitempty" tier:"premium" jsonschema:"Only allow merging when all discussions are resolved"`

	UniqueProjectDownloadLimit                  *int64   `json:"unique_project_download_limit,omitempty" tier:"ultimate"                       jsonschema:"Max number of unique projects a user can download before being banned (Ultimate)"`
	UniqueProjectDownloadLimitIntervalInSeconds *int64   `json:"unique_project_download_limit_interval_in_seconds,omitempty" tier:"ultimate"   jsonschema:"Time window in seconds for the unique project download limit (Ultimate)"`
	UniqueProjectDownloadLimitAllowlist         []string `json:"unique_project_download_limit_allowlist,omitempty" tier:"ultimate"             jsonschema:"Usernames excluded from the unique project download limit (Ultimate). Pass [] to exclude nobody. Omit the field to leave the list untouched"`
	UniqueProjectDownloadLimitAlertlist         []int64  `json:"unique_project_download_limit_alertlist,omitempty" tier:"ultimate"             jsonschema:"User IDs notified when the unique project download limit is exceeded (Ultimate). Pass [] to empty the list, after which GitLab notifies the group's owners. Omit the field to leave the list untouched"`
	AutoBanUserOnExcessiveProjectsDownload      *bool    `json:"auto_ban_user_on_excessive_projects_download,omitempty" tier:"ultimate"        jsonschema:"Automatically ban users who exceed the unique project download limit (Ultimate)"`

	RequireSHAForMerge     *bool `json:"require_sha_for_merge,omitempty"      jsonschema:"Require a valid commit SHA on every call that merges a merge request of this group"`
	LockRequireSHAForMerge *bool `json:"lock_require_sha_for_merge,omitempty" jsonschema:"Enforce the require_sha_for_merge setting for every descendant group"`

	AISettingsAttributes                  *AISettingsAttributesInput `json:"ai_settings_attributes,omitempty"                    build:"ee" jsonschema:"AI settings of the group. GitLab keeps them only where GitLab Duo is available to the group, on Premium or Ultimate or with GitLab Credits on a Free namespace, and drops them elsewhere"`
	BuiltInProjectTemplatesEnabled        *bool                      `json:"built_in_project_templates_enabled,omitempty"        tier:"premium" jsonschema:"Offer the built-in project templates when users create projects in the group (Premium/Ultimate)"`
	LockBuiltInProjectTemplatesEnabled    *bool                      `json:"lock_built_in_project_templates_enabled,omitempty"   tier:"premium" jsonschema:"Enforce the built_in_project_templates_enabled setting for every subgroup (Premium/Ultimate)"`
	ServiceAccessTokensExpirationEnforced *bool                      `json:"service_access_tokens_expiration_enforced,omitempty" tier:"premium" jsonschema:"Enforce an expiration date on the tokens of the group's service accounts (Premium/Ultimate)"`
	DuoRemoteFlowsAvailability            *bool                      `json:"duo_remote_flows_availability,omitempty"             tier:"premium" jsonschema:"Enable GitLab Duo remote flows for this group (Premium/Ultimate)"`
	AIAuditEventsStorageEnabled           *bool                      `json:"ai_audit_events_storage_enabled,omitempty"           tier:"premium" jsonschema:"Store the AI audit events of the group (Premium/Ultimate)"`
	LockAIAuditEventsStorageEnabled       *bool                      `json:"lock_ai_audit_events_storage_enabled,omitempty"      tier:"premium" jsonschema:"Enforce the AI audit events storage setting for every subgroup and project (Premium/Ultimate)"`
	AIGovernanceEnabled                   *bool                      `json:"ai_governance_enabled,omitempty"                     tier:"premium" jsonschema:"Turn AI Governance on for the group, its subgroups and its projects (Premium/Ultimate)"`
	LockAIGovernanceEnabled               *bool                      `json:"lock_ai_governance_enabled,omitempty"                tier:"premium" jsonschema:"Enforce the AI Governance setting for every subgroup and project (Premium/Ultimate)"`

	// RemoveAvatar sends avatar as an empty value, which PUT /groups/:id
	// answers by removing the group's avatar (lib/api/groups.rb). A new
	// image goes through group.upload_avatar.
	RemoveAvatar bool `json:"remove_avatar,omitempty" jsonschema:"Remove the group's avatar. To replace it instead, use group.upload_avatar"`

	SharedSettingsInput
	UpdateSettingsInput
}

// DeleteInput defines parameters for deleting a group.
type DeleteInput struct {
	GroupID           toolutil.StringOrInt `json:"group_id"                    jsonschema:"Group ID or URL-encoded path,required"`
	PermanentlyRemove bool                 `json:"permanently_remove,omitempty" jsonschema:"Permanently remove instead of marking for deletion"`
	FullPath          string               `json:"full_path,omitempty"          jsonschema:"Full path (required when permanently_remove=true)"`
}

// RestoreInput defines parameters for restoring a group marked for deletion.
type RestoreInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
}

// ArchiveInput defines parameters for archiving or unarchiving a group.
type ArchiveInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
}

// SearchInput defines parameters for searching groups.
type SearchInput struct {
	Query string `json:"query" jsonschema:"Search query string,required"`
}

// TransferInput defines parameters for transferring a project to a group.
type TransferInput struct {
	GroupID   toolutil.StringOrInt `json:"group_id"    jsonschema:"Group ID or URL-encoded path,required"`
	ProjectID toolutil.StringOrInt `json:"project_id"  jsonschema:"Project ID or URL-encoded path to transfer,required"`
}

// ListProjectsInput defines parameters for listing group projects.
type ListProjectsInput struct {
	GroupID                  toolutil.StringOrInt `json:"group_id"                  jsonschema:"Group ID or URL-encoded path,required"`
	Search                   string               `json:"search,omitempty"          jsonschema:"Filter projects by name"`
	Archived                 *bool                `json:"archived,omitempty"        jsonschema:"Filter archived projects"`
	Visibility               string               `json:"visibility,omitempty"      jsonschema:"Filter by visibility (public, internal, private)"`
	OrderBy                  string               `json:"order_by,omitempty"        jsonschema:"Order by field (id, name, path, created_at, updated_at, last_activity_at, similarity, star_count)"`
	Sort                     string               `json:"sort,omitempty"            jsonschema:"Sort direction (asc, desc)"`
	Simple                   bool                 `json:"simple,omitempty"          jsonschema:"Return limited fields"`
	Owned                    bool                 `json:"owned,omitempty"           jsonschema:"Limit to projects owned by current user"`
	Starred                  bool                 `json:"starred,omitempty"         jsonschema:"Limit to starred projects"`
	IncludeSubGroups         bool                 `json:"include_subgroups,omitempty" jsonschema:"Include projects in subgroups"`
	WithShared               *bool                `json:"with_shared,omitempty"     jsonschema:"Include shared projects"`
	Active                   *bool                `json:"active,omitempty"          jsonschema:"Filter by active (true) or inactive/archived (false) projects"`
	MinAccessLevel           int                  `json:"min_access_level,omitempty" jsonschema:"Limit to projects where the caller has at least this access level (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner)"`
	Topic                    string               `json:"topic,omitempty"           jsonschema:"Filter projects by topic"`
	WithCustomAttributes     bool                 `json:"with_custom_attributes,omitempty"     jsonschema:"Include custom attributes in the response"`
	WithIssuesEnabled        *bool                `json:"with_issues_enabled,omitempty"        jsonschema:"Limit to projects with issues enabled"`
	WithMergeRequestsEnabled *bool                `json:"with_merge_requests_enabled,omitempty" jsonschema:"Limit to projects with merge requests enabled"`
	WithSecurityReports      *bool                `json:"with_security_reports,omitempty"      tier:"ultimate" jsonschema:"Limit to projects with security reports (Ultimate)"`
	IDAfter                  int64                `json:"id_after,omitempty"                   jsonschema:"Return projects with ID greater than this value. GitLab reads it from 19.7 and ignores it before"`
	IDBefore                 int64                `json:"id_before,omitempty"                  jsonschema:"Return projects with ID less than this value. GitLab reads it from 19.7 and ignores it before"`
	IncludeAncestorGroups    bool                 `json:"include_ancestor_groups,omitempty"    jsonschema:"Include the projects of the group's ancestor groups"`
	CustomAttributes         map[string]string    `json:"custom_attributes,omitempty"          jsonschema:"Limit to projects with these custom attribute key/value pairs (administrators only, and GitLab ignores it for anyone else). Distinct from with_custom_attributes, which only includes them in the response"`
	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// ProjectItem is one project of a group as a compact row: what names it and
// where to clone and open it, its visibility, default branch and topics, how
// much attention it gets, and when it was created and last active. GitLab
// answers the two group project lists with Entities::Project, or with
// BasicProjectDetails under simple; the rest of the project (its settings,
// permissions, statistics and links) is what project.get returns.
type ProjectItem struct {
	ID                int64    `json:"id"`
	Name              string   `json:"name"`
	NameWithNamespace string   `json:"name_with_namespace,omitempty"`
	Path              string   `json:"path,omitempty"`
	PathWithNamespace string   `json:"path_with_namespace"`
	Description       string   `json:"description,omitempty"`
	Visibility        string   `json:"visibility"`
	WebURL            string   `json:"web_url"`
	HTTPURLToRepo     string   `json:"http_url_to_repo,omitempty"`
	SSHURLToRepo      string   `json:"ssh_url_to_repo,omitempty"`
	DefaultBranch     string   `json:"default_branch,omitempty"`
	Topics            []string `json:"topics,omitempty"`
	StarCount         int64    `json:"star_count,omitempty"`
	ForksCount        int64    `json:"forks_count,omitempty"`
	// Archived is a pointer because the two group project lists take simple,
	// which makes GitLab render BasicProjectDetails, and that entity does not
	// say whether a project is archived: nil there is no answer, not false.
	Archived       *bool  `json:"archived,omitempty"`
	CreatedAt      string `json:"created_at,omitempty"`
	LastActivityAt string `json:"last_activity_at,omitempty"`
}

// ListProjectsOutput holds a paginated list of group projects.
type ListProjectsOutput struct {
	toolutil.HintableOutput
	Projects   []ProjectItem             `json:"projects"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------.

// Create creates a new GitLab group.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (DetailOutput, error) {
	if input.Name == "" {
		return DetailOutput{}, errors.New("groupCreate: name is required")
	}

	opts := &gl.CreateGroupOptions{
		Name: new(input.Name),
	}
	if input.Path != "" {
		opts.Path = new(input.Path)
	}
	if input.Description != "" {
		opts.Description = new(input.Description)
	}
	if input.Visibility != "" {
		opts.Visibility = new(gl.VisibilityValue(input.Visibility))
	}
	if input.ParentID != 0 {
		opts.ParentID = new(input.ParentID)
	}
	if input.OrganizationID != nil {
		opts.OrganizationID = input.OrganizationID
	}
	if input.RequestAccessEnabled != nil {
		opts.RequestAccessEnabled = input.RequestAccessEnabled
	}
	if input.LFSEnabled != nil {
		opts.LFSEnabled = input.LFSEnabled
	}
	if input.DefaultBranch != "" {
		opts.DefaultBranch = new(input.DefaultBranch)
	}
	applyCreateGroupExtras(input, opts)
	link, err := ldapLink("groupCreate", input.LDAPLinkInput)
	if err != nil {
		return DetailOutput{}, err
	}
	avatar, release, err := openAvatar("groupCreate", input.Avatar)
	if err != nil {
		return DetailOutput{}, err
	}
	defer release()
	if attachErr := attachAvatar(opts, avatar); attachErr != nil {
		return DetailOutput{}, attachErr
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	g, _, err := client.GL().Groups.CreateGroup(opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(sharedSettings(input.SharedSettingsInput)), toolutil.SendUnmodeledParams(link))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return DetailOutput{}, toolutil.WrapErrWithHint("groupCreate", err, "creating groups requires Owner role on the parent namespace")
		}
		return DetailOutput{}, toolutil.WrapErrWithMessage("groupCreate", err)
	}
	return groupDetail("Create", g, captured)
}

// applyCreateGroupExtras copies the remaining optional CreateGroup settings
// (1:1 audit coverage of gl.CreateGroupOptions) onto the SDK options. Split out
// of Create to keep that handler's cyclomatic complexity flat.
func applyCreateGroupExtras(input CreateInput, opts *gl.CreateGroupOptions) {
	opts.AutoDevopsEnabled = input.AutoDevopsEnabled
	opts.CRMEnabled = input.CRMEnabled
	opts.DefaultBranchProtection = input.DefaultBranchProtection //nolint:staticcheck // SA1019: mirror deprecated SDK option for 1:1 API coverage
	opts.EmailsEnabled = input.EmailsEnabled
	opts.EmailsDisabled = input.EmailsDisabled //nolint:staticcheck // SA1019: mirror deprecated SDK option for 1:1 API coverage
	opts.ExperimentFeaturesEnabled = input.ExperimentFeaturesEnabled
	opts.ExtraSharedRunnersMinutesLimit = input.ExtraSharedRunnersMinutesLimit
	opts.MembershipLock = input.MembershipLock
	opts.MentionsDisabled = input.MentionsDisabled
	opts.RequireTwoFactorAuth = input.RequireTwoFactorAuth
	opts.ShareWithGroupLock = input.ShareWithGroupLock
	opts.SharedRunnersMinutesLimit = input.SharedRunnersMinutesLimit
	opts.TwoFactorGracePeriod = input.TwoFactorGracePeriod
	opts.DefaultBranchProtectionDefaults = input.DefaultBranchProtectionDefaults.toOptions()
	opts.AISettingsAttributes = input.AISettingsAttributes.toOptions()
	opts.DuoRemoteFlowsAvailability = input.DuoRemoteFlowsAvailability
	if input.DuoAvailability != "" {
		opts.DuoAvailability = new(gl.DuoAvailabilityValue(input.DuoAvailability))
	}
	if input.EnabledGitAccessProtocol != "" {
		opts.EnabledGitAccessProtocol = new(gl.EnabledGitAccessProtocolValue(input.EnabledGitAccessProtocol))
	}
	if input.ProjectCreationLevel != "" {
		opts.ProjectCreationLevel = new(gl.ProjectCreationLevelValue(input.ProjectCreationLevel))
	}
	if input.SubGroupCreationLevel != "" {
		opts.SubGroupCreationLevel = new(gl.SubGroupCreationLevelValue(input.SubGroupCreationLevel))
	}
	if input.WikiAccessLevel != "" {
		opts.WikiAccessLevel = new(gl.AccessControlValue(input.WikiAccessLevel))
	}
}

// Update modifies an existing GitLab group.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (DetailOutput, error) {
	if input.GroupID == "" {
		return DetailOutput{}, errors.New("groupUpdate: group_id is required")
	}
	if err := checkUpdateSettings("groupUpdate", input.UpdateSettingsInput); err != nil {
		return DetailOutput{}, err
	}

	opts := &gl.UpdateGroupOptions{}
	if input.Name != "" {
		opts.Name = new(input.Name)
	}
	if input.Path != "" {
		opts.Path = new(input.Path)
	}
	// Presence decides, never emptiness: an empty description is the caller
	// removing it (issue 1306), and so is an empty default branch, which
	// GitLab stores as null (measured on 19.5.0-ee).
	opts.Description = input.Description
	opts.DefaultBranch = input.DefaultBranch
	if input.Visibility != "" {
		opts.Visibility = new(gl.VisibilityValue(input.Visibility))
	}
	if input.RequestAccessEnabled != nil {
		opts.RequestAccessEnabled = input.RequestAccessEnabled
	}
	if input.LFSEnabled != nil {
		opts.LFSEnabled = input.LFSEnabled
	}
	if input.MathRenderingLimitsEnabled != nil {
		opts.MathRenderingLimitsEnabled = input.MathRenderingLimitsEnabled
	}
	if input.WebBasedCommitSigningEnabled != nil {
		opts.WebBasedCommitSigningEnabled = input.WebBasedCommitSigningEnabled
	}
	if input.AllowPersonalSnippets != nil {
		opts.AllowPersonalSnippets = input.AllowPersonalSnippets
	}
	applyUpdateGroupPointers(input, opts)
	applyUpdateGroupEnums(input, opts)
	if input.RemoveAvatar {
		// An avatar with neither a file name nor an image is the one
		// client-go writes as "avatar": "" in the JSON body rather than
		// uploading.
		opts.Avatar = &gl.GroupAvatar{}
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	g, _, err := client.GL().Groups.UpdateGroup(string(input.GroupID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(sharedSettings(input.SharedSettingsInput)), toolutil.SendUnmodeledParams(updateSettings(input.UpdateSettingsInput)))
	if err != nil {
		// GitLab refuses a caller with neither ability, admin_group or
		// admin_runners, with 403, which is every member below Owner, and one
		// who may only administer runners and asked for more than the runner
		// setting with 401 (lib/api/groups.rb:367 and 90); both mean the same
		// thing. A caller who cannot see a private group gets find_group!'s
		// 404 instead.
		if toolutil.IsPermissionRefusal(err) {
			return DetailOutput{}, toolutil.WrapErrWithHint("groupUpdate", err,
				"group updates require the Owner role on the group; a user who may administer the group's runners can change shared_runners_setting alone, sent as the only field")
		}
		return DetailOutput{}, toolutil.WrapErrWithMessage("groupUpdate", err)
	}
	return groupDetail("Update", g, captured)
}

// applyUpdateGroupPointers copies the pointer-valued UpdateGroup settings
// (bool/int64 and the nested object) onto the SDK options. Pointer fields are
// passed through verbatim so an explicit zero value (e.g. false) is preserved.
// Split out of Update to keep that handler's cyclomatic complexity flat.
func applyUpdateGroupPointers(input UpdateInput, opts *gl.UpdateGroupOptions) {
	opts.AutoDevopsEnabled = input.AutoDevopsEnabled
	opts.CRMEnabled = input.CRMEnabled
	opts.DefaultBranchProtection = input.DefaultBranchProtection //nolint:staticcheck // SA1019: mirror deprecated SDK option for 1:1 API coverage
	opts.DuoFeaturesEnabled = input.DuoFeaturesEnabled
	opts.LockDuoFeaturesEnabled = input.LockDuoFeaturesEnabled
	opts.EmailsEnabled = input.EmailsEnabled
	opts.EmailsDisabled = input.EmailsDisabled //nolint:staticcheck // SA1019: mirror deprecated SDK option for 1:1 API coverage
	opts.ExperimentFeaturesEnabled = input.ExperimentFeaturesEnabled
	opts.ExtraSharedRunnersMinutesLimit = input.ExtraSharedRunnersMinutesLimit
	opts.FileTemplateProjectID = input.FileTemplateProjectID
	opts.LockMathRenderingLimitsEnabled = input.LockMathRenderingLimitsEnabled
	opts.MaxArtifactsSize = input.MaxArtifactsSize
	opts.MembershipLock = input.MembershipLock
	opts.MentionsDisabled = input.MentionsDisabled
	opts.PreventForkingOutsideGroup = input.PreventForkingOutsideGroup
	opts.PreventSharingGroupsOutsideHierarchy = input.PreventSharingGroupsOutside
	opts.RequireTwoFactorAuth = input.RequireTwoFactorAuth
	opts.ShareWithGroupLock = input.ShareWithGroupLock
	opts.SharedRunnersMinutesLimit = input.SharedRunnersMinutesLimit
	opts.TwoFactorGracePeriod = input.TwoFactorGracePeriod
	opts.OnlyAllowMergeIfPipelineSucceeds = input.OnlyAllowMergeIfPipelineSucceeds
	opts.AllowMergeOnSkippedPipeline = input.AllowMergeOnSkippedPipeline
	opts.OnlyAllowMergeIfAllDiscussionsAreResolved = input.OnlyAllowMergeIfAllDiscussionsAreResolved
	opts.UniqueProjectDownloadLimit = input.UniqueProjectDownloadLimit
	opts.UniqueProjectDownloadLimitIntervalInSeconds = input.UniqueProjectDownloadLimitIntervalInSeconds
	opts.AutoBanUserOnExcessiveProjectsDownload = input.AutoBanUserOnExcessiveProjectsDownload
	opts.DefaultBranchProtectionDefaults = input.DefaultBranchProtectionDefaults.toOptions()
	opts.RequireSHAForMerge = input.RequireSHAForMerge
	opts.LockRequireSHAForMerge = input.LockRequireSHAForMerge
	opts.AISettingsAttributes = input.AISettingsAttributes.toOptions()
	opts.BuiltInProjectTemplatesEnabled = input.BuiltInProjectTemplatesEnabled
	opts.LockBuiltInProjectTemplatesEnabled = input.LockBuiltInProjectTemplatesEnabled
	opts.ServiceAccessTokensExpirationEnforced = input.ServiceAccessTokensExpirationEnforced
	opts.DuoRemoteFlowsAvailability = input.DuoRemoteFlowsAvailability
	opts.AIAuditEventsStorageEnabled = input.AIAuditEventsStorageEnabled
	opts.LockAIAuditEventsStorageEnabled = input.LockAIAuditEventsStorageEnabled
	opts.AIGovernanceEnabled = input.AIGovernanceEnabled
	opts.LockAIGovernanceEnabled = input.LockAIGovernanceEnabled
	// Presence decides, never emptiness: [] empties either list, which GitLab
	// stores (measured on 19.5.0-ee, issue 1306).
	if input.UniqueProjectDownloadLimitAllowlist != nil {
		opts.UniqueProjectDownloadLimitAllowlist = &input.UniqueProjectDownloadLimitAllowlist
	}
	if input.UniqueProjectDownloadLimitAlertlist != nil {
		opts.UniqueProjectDownloadLimitAlertlist = &input.UniqueProjectDownloadLimitAlertlist
	}
}

// applyUpdateGroupEnums copies the string-and-enum-valued UpdateGroup settings
// onto the SDK options, converting each non-empty string to its typed value.
// Split out of Update to keep that handler's cyclomatic complexity flat.
func applyUpdateGroupEnums(input UpdateInput, opts *gl.UpdateGroupOptions) {
	// An empty IP range list or domain list is the caller removing the
	// restriction, which GitLab stores as null (measured on 19.5.0-ee,
	// issue 1306).
	opts.IPRestrictionRanges = input.IPRestrictionRanges
	opts.AllowedEmailDomainsList = input.AllowedEmailDomainsList
	// An empty provider is the caller turning step-up authentication off,
	// which the route's own description says ("Pass empty string to
	// disable"), so it goes through as given (issue 1306).
	opts.StepUpAuthRequiredOAuthProvider = input.StepUpAuthRequiredOAuthProvider
	if input.DuoAvailability != "" {
		opts.DuoAvailability = new(gl.DuoAvailabilityValue(input.DuoAvailability))
	}
	if input.EnabledGitAccessProtocol != "" {
		opts.EnabledGitAccessProtocol = new(gl.EnabledGitAccessProtocolValue(input.EnabledGitAccessProtocol))
	}
	if input.ProjectCreationLevel != "" {
		opts.ProjectCreationLevel = new(gl.ProjectCreationLevelValue(input.ProjectCreationLevel))
	}
	if input.SubGroupCreationLevel != "" {
		opts.SubGroupCreationLevel = new(gl.SubGroupCreationLevelValue(input.SubGroupCreationLevel))
	}
	if input.SharedRunnersSetting != "" {
		opts.SharedRunnersSetting = new(gl.SharedRunnersSettingValue(input.SharedRunnersSetting))
	}
	if input.WikiAccessLevel != "" {
		opts.WikiAccessLevel = new(gl.AccessControlValue(input.WikiAccessLevel))
	}
}

// Delete removes a GitLab group.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.GroupID == "" {
		return errors.New("groupDelete: group_id is required")
	}

	opts := &gl.DeleteGroupOptions{}
	if input.PermanentlyRemove {
		opts.PermanentlyRemove = new(true)
		if input.FullPath != "" {
			opts.FullPath = new(input.FullPath)
		}
	}

	_, err := client.GL().Groups.DeleteGroup(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return toolutil.WrapErrWithHint("groupDelete", err, "only group owners can delete groups")
		}
		return toolutil.WrapErrWithMessage("groupDelete", err)
	}
	return nil
}

// Restore restores a group that was marked for deletion.
func Restore(ctx context.Context, client *gitlabclient.Client, input RestoreInput) (DetailOutput, error) {
	if input.GroupID == "" {
		return DetailOutput{}, errors.New("groupRestore: group_id is required")
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	g, _, err := client.GL().Groups.RestoreGroup(string(input.GroupID), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return DetailOutput{}, toolutil.WrapErrWithHint("groupRestore", err,
				"restoring groups requires Owner role; the group must be marked for deletion (within retention window) and not yet permanently removed")
		}
		return DetailOutput{}, toolutil.WrapErrWithStatusHint("groupRestore", err, http.StatusNotFound,
			"the group is not marked for deletion or has already been permanently removed. Only soft-deleted groups can be restored")
	}
	return groupDetail("Restore", g, captured)
}

// Archive archives a GitLab group. Requires Owner role or administrator.
func Archive(ctx context.Context, client *gitlabclient.Client, input ArchiveInput) error {
	if input.GroupID == "" {
		return errors.New("groupArchive: group_id is required")
	}

	_, err := client.GL().Groups.ArchiveGroup(string(input.GroupID), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return toolutil.WrapErrWithHint("groupArchive", err, "archiving groups requires Owner role or administrator")
		}
		return toolutil.WrapErrWithMessage("groupArchive", err)
	}
	return nil
}

// Unarchive unarchives a GitLab group. Requires Owner role or administrator.
func Unarchive(ctx context.Context, client *gitlabclient.Client, input ArchiveInput) error {
	if input.GroupID == "" {
		return errors.New("groupUnarchive: group_id is required")
	}

	_, err := client.GL().Groups.UnarchiveGroup(string(input.GroupID), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return toolutil.WrapErrWithHint("groupUnarchive", err, "unarchiving groups requires Owner role or administrator")
		}
		return toolutil.WrapErrWithMessage("groupUnarchive", err)
	}
	return nil
}

// Search searches for groups by query string.
func Search(ctx context.Context, client *gitlabclient.Client, input SearchInput) (ListOutput, error) {
	if input.Query == "" {
		return ListOutput{}, errors.New("groupSearch: query is required")
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	groups, _, err := client.GL().Groups.SearchGroup(input.Query, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("groupSearch", err, http.StatusUnauthorized, toolutil.HintTokenRefused)
	}

	return groupListOutput("groupSearch", groups, nil, captured)
}

// TransferProject transfers a project into the group namespace and answers
// with the group. The route is for administrators (lib/api/groups.rb calls
// authenticated_as_admin!), and unlike a project's own transfer it moves the
// project before it answers, in GitLab 19.4 as before: it runs the transfer
// service inline rather than queueing its worker.
func TransferProject(ctx context.Context, client *gitlabclient.Client, input TransferInput) (DetailOutput, error) {
	if input.GroupID == "" {
		return DetailOutput{}, errors.New("groupTransferProject: group_id is required")
	}
	if input.ProjectID == "" {
		return DetailOutput{}, errors.New("groupTransferProject: project_id is required")
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	g, _, err := client.GL().Groups.TransferGroup(string(input.GroupID), string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return DetailOutput{}, toolutil.WrapErrWithHint("groupTransferProject", err,
				"this route moves a project for an administrator only, and GitLab refuses it to everyone else, the project's owner included. An owner moves a project with project.transfer")
		}
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return DetailOutput{}, toolutil.WrapErrWithHint("groupTransferProject", err,
				"the project may already belong to this group, or the target group is incompatible (e.g. visibility mismatch, missing CI/CD setup)")
		}
		return DetailOutput{}, toolutil.WrapErrWithStatusHint("groupTransferProject", err, http.StatusNotFound,
			"verify both group_id and project_id with group.get and project.get")
	}
	return groupDetail("TransferProject", g, captured)
}

// ListProjects retrieves projects belonging to a group.
func ListProjects(ctx context.Context, client *gitlabclient.Client, input ListProjectsInput) (ListProjectsOutput, error) {
	if input.GroupID == "" {
		return ListProjectsOutput{}, errors.New("groupListProjects: group_id is required")
	}

	opts := &gl.ListGroupProjectsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, input.KeysetPaginationInput)
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	if input.Archived != nil {
		opts.Archived = input.Archived
	}
	if input.Visibility != "" {
		opts.Visibility = new(gl.VisibilityValue(input.Visibility))
	}
	if input.OrderBy != "" {
		opts.OrderBy = new(input.OrderBy)
	}
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}
	if input.Simple {
		opts.Simple = new(true)
	}
	if input.Owned {
		opts.Owned = new(true)
	}
	if input.Starred {
		opts.Starred = new(true)
	}
	if input.IncludeSubGroups {
		opts.IncludeSubGroups = new(true)
	}
	if input.WithShared != nil {
		opts.WithShared = input.WithShared
	}
	if input.Active != nil {
		opts.Active = input.Active
	}
	if input.MinAccessLevel > 0 {
		opts.MinAccessLevel = new(gl.AccessLevelValue(input.MinAccessLevel))
	}
	if input.Topic != "" {
		opts.Topic = new(input.Topic)
	}
	if input.WithCustomAttributes {
		opts.WithCustomAttributes = new(true)
	}
	if input.WithIssuesEnabled != nil {
		opts.WithIssuesEnabled = input.WithIssuesEnabled
	}
	if input.WithMergeRequestsEnabled != nil {
		opts.WithMergeRequestsEnabled = input.WithMergeRequestsEnabled
	}
	if input.WithSecurityReports != nil {
		opts.WithSecurityReports = input.WithSecurityReports
	}

	// The filters client-go does not model go before the continuation, which
	// replaces the whole query with that of GitLab's own link, the filters
	// included.
	projects, resp, err := client.GL().Groups.ListGroupProjects(string(input.GroupID), opts, gl.WithContext(ctx),
		groupProjectsIDBounds(input.IDAfter, input.IDBefore),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
			"include_ancestor_groups": input.IncludeAncestorGroups, "custom_attributes": input.CustomAttributes,
		}),
		toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		return ListProjectsOutput{}, toolutil.WrapErrWithStatusHint("groupListProjects", err, http.StatusNotFound,
			"verify group_id with group.get. Use include_subgroups=true to also list projects in descendant groups")
	}

	return ListProjectsOutput{Projects: projectItemsFromGroup(projects, input.Simple), Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// groupProjectsIDBounds adds id_after and id_before to the query client-go
// encoded, the two filters GitLab 19.7 added to GET /groups/:id/projects
// (lib/api/groups.rb) and ListGroupProjectsOptions does not model. Each is
// sent only when the caller set it.
func groupProjectsIDBounds(after, before int64) gl.RequestOptionFunc {
	return func(req *retryablehttp.Request) error {
		query := req.URL.Query()
		if after > 0 {
			query.Set("id_after", strconv.FormatInt(after, 10))
		}
		if before > 0 {
			query.Set("id_before", strconv.FormatInt(before, 10))
		}
		req.URL.RawQuery = query.Encode()
		return nil
	}
}

// ---------------------------------------------------------------------------
// SharedWithList
// ---------------------------------------------------------------------------.

// SharedWithListInput defines parameters for listing groups shared with a group.
type SharedWithListInput struct {
	GroupID              toolutil.StringOrInt `json:"group_id"                 jsonschema:"Group ID or URL-encoded path,required"`
	Search               string               `json:"search,omitempty"         jsonschema:"Filter shared groups by name or path"`
	MinAccessLevel       int                  `json:"min_access_level,omitempty" jsonschema:"Minimum access level the share grants (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner)"`
	Visibility           string               `json:"visibility,omitempty"     jsonschema:"Filter by visibility (public, internal, private)"`
	OrderBy              string               `json:"order_by,omitempty"       jsonschema:"Order shared groups by field: name, path, id, or similarity (similarity only applies with search). Default is name"`
	Sort                 string               `json:"sort,omitempty"           jsonschema:"Sort direction (asc, desc)"`
	SkipGroups           []int64              `json:"skip_groups,omitempty"    jsonschema:"Group IDs to exclude from the results"`
	WithCustomAttributes bool                 `json:"with_custom_attributes,omitempty" jsonschema:"Include custom attributes in the response"`
	toolutil.PaginationInput
}

// sharedWithListOptions builds the ListGroupsSharedWith options from the
// input, applying offset pagination and every supported filter. Split
// out for the reason [membersListOptions] is.
func sharedWithListOptions(input SharedWithListInput) *gl.ListGroupsSharedWithOptions {
	opts := &gl.ListGroupsSharedWithOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	if input.MinAccessLevel > 0 {
		opts.MinAccessLevel = new(gl.AccessLevelValue(input.MinAccessLevel))
	}
	if input.Visibility != "" {
		opts.Visibility = new(gl.VisibilityValue(input.Visibility))
	}
	if input.OrderBy != "" {
		opts.OrderBy = new(input.OrderBy)
	}
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}
	if len(input.SkipGroups) > 0 {
		opts.SkipGroups = new(input.SkipGroups)
	}
	if input.WithCustomAttributes {
		opts.WithCustomAttributes = new(true)
	}
	return opts
}

// SharedWithList lists the groups that have been shared with the given group.
func SharedWithList(ctx context.Context, client *gitlabclient.Client, input SharedWithListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.GroupID == "" {
		return ListOutput{}, errors.New("SharedWithList: group_id is required. Use group.list to find the ID first, then pass it as group_id")
	}

	opts := sharedWithListOptions(input)

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	groups, resp, err := client.GL().Groups.ListGroupsSharedWith(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("SharedWithList", err, http.StatusNotFound,
			"verify group_id with group.get; this lists groups shared *with* the target group (group-to-group shares)")
	}

	return groupListOutput("SharedWithList", groups, resp, captured)
}

// ---------------------------------------------------------------------------
// InvitedList
// ---------------------------------------------------------------------------.

// InvitedListInput defines parameters for listing groups invited to a group.
type InvitedListInput struct {
	GroupID              toolutil.StringOrInt `json:"group_id"                 jsonschema:"Group ID or URL-encoded path,required"`
	Search               string               `json:"search,omitempty"         jsonschema:"Filter invited groups by name or path"`
	MinAccessLevel       int                  `json:"min_access_level,omitempty" jsonschema:"Minimum access level the invitation grants (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner)"`
	Relation             []string             `json:"relation,omitempty"       jsonschema:"Filter by relation: a group invited to this one directly, or inherited from a group above it"`
	WithCustomAttributes bool                 `json:"with_custom_attributes,omitempty" jsonschema:"Include custom attributes in the response"`
	toolutil.PaginationInput
}

// invitedListOptions builds the ListInvitedGroups options from the input,
// applying offset pagination and every supported filter. Split out for
// the reason [membersListOptions] is.
func invitedListOptions(input InvitedListInput) *gl.ListInvitedGroupsOptions {
	opts := &gl.ListInvitedGroupsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	if input.MinAccessLevel > 0 {
		opts.MinAccessLevel = new(gl.AccessLevelValue(input.MinAccessLevel))
	}
	if len(input.Relation) > 0 {
		opts.Relation = new(input.Relation)
	}
	if input.WithCustomAttributes {
		opts.WithCustomAttributes = new(true)
	}
	return opts
}

// InvitedList lists the groups invited to the given group.
func InvitedList(ctx context.Context, client *gitlabclient.Client, input InvitedListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.GroupID == "" {
		return ListOutput{}, errors.New("InvitedList: group_id is required. Use group.list to find the ID first, then pass it as group_id")
	}

	opts := invitedListOptions(input)

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	groups, resp, err := client.GL().Groups.ListInvitedGroups(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("InvitedList", err, http.StatusNotFound,
			"verify group_id with group.get; this lists groups invited to the target group")
	}

	return groupListOutput("InvitedList", groups, resp, captured)
}

// ---------------------------------------------------------------------------
// TransferLocationsList
// ---------------------------------------------------------------------------.

// TransferLocationsListInput defines parameters for listing possible transfer locations.
type TransferLocationsListInput struct {
	GroupID toolutil.StringOrInt `json:"group_id"         jsonschema:"Group ID or URL-encoded path,required"`
	Search  string               `json:"search,omitempty" jsonschema:"Filter candidate parent groups by name or path"`
	toolutil.PaginationInput
}

// TransferLocationOutput represents a candidate parent group for a transfer.
type TransferLocationOutput struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	FullName  string `json:"full_name,omitempty"`
	FullPath  string `json:"full_path,omitempty"`
	WebURL    string `json:"web_url,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
}

// TransferLocationsListOutput holds a paginated list of transfer locations.
type TransferLocationsListOutput struct {
	toolutil.HintableOutput
	Locations  []TransferLocationOutput  `json:"locations"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// TransferLocationsList lists the parent groups available for transferring the given group.
func TransferLocationsList(ctx context.Context, client *gitlabclient.Client, input TransferLocationsListInput) (TransferLocationsListOutput, error) {
	if err := ctx.Err(); err != nil {
		return TransferLocationsListOutput{}, err
	}
	if input.GroupID == "" {
		return TransferLocationsListOutput{}, errors.New("TransferLocationsList: group_id is required. Use group.list to find the ID first, then pass it as group_id")
	}

	opts := &gl.ListTransferLocationsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Search != "" {
		opts.Search = new(input.Search)
	}

	locations, resp, err := client.GL().Groups.ListTransferLocations(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return TransferLocationsListOutput{}, toolutil.WrapErrWithStatusHint("TransferLocationsList", err, http.StatusNotFound,
			"verify group_id with group.get; returns groups you can transfer this group into (requires Owner role on the target)")
	}

	out := TransferLocationsListOutput{
		Locations:  make([]TransferLocationOutput, len(locations)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, l := range locations {
		out.Locations[i] = TransferLocationOutput{
			ID:        l.ID,
			Name:      l.Name,
			FullName:  l.FullName,
			FullPath:  l.FullPath,
			WebURL:    l.WebURL,
			AvatarURL: l.AvatarURL,
		}
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Markdown formatters
// ---------------------------------------------------------------------------.
