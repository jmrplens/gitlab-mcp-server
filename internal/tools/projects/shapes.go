// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projects

import (
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical output shapes mirrored from client-go sub-objects. Per the 1:1
// audit policy (full nested objects) these surface every field of the SDK
// struct and are replicated locally rather than imported from sibling packages
// to preserve the zero-import-cycle constraint (C-IMPORTS).
//
// This file covers the project sub-objects surfaced on their canonical json
// keys: namespace, owner, permissions, forked_from_project, _links, statistics,
// shared_with_groups, license, container_expiration_policy, custom_attributes,
// and the approval-rule eligible_approvers / users / groups / protected_branches
// object arrays.

// NamespaceOutput mirrors gl.ProjectNamespace, the namespace object embedded in
// project payloads on the namespace key.
type NamespaceOutput struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	FullPath  string `json:"full_path"`
	ParentID  int64  `json:"parent_id"`
	AvatarURL string `json:"avatar_url"`
	WebURL    string `json:"web_url"`
}

func namespaceOutput(n *gl.ProjectNamespace) *NamespaceOutput {
	if n == nil {
		return nil
	}
	return &NamespaceOutput{
		ID: n.ID, Name: n.Name, Path: n.Path, Kind: n.Kind,
		FullPath: n.FullPath, ParentID: n.ParentID,
		AvatarURL: n.AvatarURL, WebURL: n.WebURL,
	}
}

// ForkParentOutput mirrors gl.ForkParent, the forked_from_project object.
type ForkParentOutput struct {
	ID                int64  `json:"id"`
	Name              string `json:"name"`
	NameWithNamespace string `json:"name_with_namespace"`
	Path              string `json:"path"`
	PathWithNamespace string `json:"path_with_namespace"`
	HTTPURLToRepo     string `json:"http_url_to_repo"`
	WebURL            string `json:"web_url"`
	RepositoryStorage string `json:"repository_storage"`
}

func forkParentOutput(f *gl.ForkParent) *ForkParentOutput {
	if f == nil {
		return nil
	}
	return &ForkParentOutput{
		ID: f.ID, Name: f.Name, NameWithNamespace: f.NameWithNamespace,
		Path: f.Path, PathWithNamespace: f.PathWithNamespace,
		HTTPURLToRepo: f.HTTPURLToRepo, WebURL: f.WebURL,
		RepositoryStorage: f.RepositoryStorage,
	}
}

// OwnerOutput is a documented reference subset of the project owner object.
//
// GitLab renders the owner with lib/api/entities/user_basic.rb: id, username,
// public_email, name, state, locked, avatar_url and web_url, and the
// custom_attributes of a request that asked with with_custom_attributes. The
// owner key is a *gl.User in the SDK, but the project payload carries only
// those keys rather than the full user record, so created_at and the
// administrative gl.User fields (bio, projects_limit, identities, is_admin,
// etc.) are not mirrored here.
type OwnerOutput struct {
	ID               int64                            `json:"id"`
	Username         string                           `json:"username"`
	Name             string                           `json:"name"`
	State            string                           `json:"state"`
	Locked           bool                             `json:"locked"`
	AvatarURL        string                           `json:"avatar_url"`
	WebURL           string                           `json:"web_url"`
	PublicEmail      string                           `json:"public_email,omitempty"`
	CustomAttributes []toolutil.CustomAttributeOutput `json:"custom_attributes,omitempty"`
}

// ownerOutput converts a project's owner, returning nil when the SDK value is
// nil.
func ownerOutput(u *gl.User) *OwnerOutput {
	if u == nil {
		return nil
	}
	return &OwnerOutput{
		ID: u.ID, Username: u.Username, Name: u.Name, State: u.State,
		Locked: u.Locked, AvatarURL: u.AvatarURL, WebURL: u.WebURL,
		PublicEmail: u.PublicEmail, CustomAttributes: toolutil.NewCustomAttributeOutputs(u.CustomAttributes),
	}
}

// AccessOutput mirrors gl.ProjectAccess / gl.GroupAccess, the access-level pair
// embedded in the permissions object.
type AccessOutput struct {
	AccessLevel       int64 `json:"access_level"`
	NotificationLevel int64 `json:"notification_level"`
}

// PermissionsOutput mirrors gl.Permissions, the permissions object.
type PermissionsOutput struct {
	ProjectAccess *AccessOutput `json:"project_access"`
	GroupAccess   *AccessOutput `json:"group_access"`
}

func permissionsOutput(p *gl.Permissions) *PermissionsOutput {
	if p == nil {
		return nil
	}
	out := &PermissionsOutput{}
	if p.ProjectAccess != nil {
		out.ProjectAccess = &AccessOutput{
			AccessLevel:       int64(p.ProjectAccess.AccessLevel),
			NotificationLevel: int64(p.ProjectAccess.NotificationLevel),
		}
	}
	if p.GroupAccess != nil {
		out.GroupAccess = &AccessOutput{
			AccessLevel:       int64(p.GroupAccess.AccessLevel),
			NotificationLevel: int64(p.GroupAccess.NotificationLevel),
		}
	}
	return out
}

// LinksOutput mirrors gl.Links, the project _links object.
type LinksOutput struct {
	Self          string `json:"self"`
	Issues        string `json:"issues"`
	MergeRequests string `json:"merge_requests"`
	RepoBranches  string `json:"repo_branches"`
	Labels        string `json:"labels"`
	Events        string `json:"events"`
	Members       string `json:"members"`
	ClusterAgents string `json:"cluster_agents"`
}

func linksOutput(l *gl.Links) *LinksOutput {
	if l == nil {
		return nil
	}
	return &LinksOutput{
		Self: l.Self, Issues: l.Issues, MergeRequests: l.MergeRequests,
		RepoBranches: l.RepoBranches, Labels: l.Labels, Events: l.Events,
		Members: l.Members, ClusterAgents: l.ClusterAgents,
	}
}

// StatisticsOutput mirrors gl.Statistics, the project statistics object.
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

func statisticsOutput(s *gl.Statistics) *StatisticsOutput {
	if s == nil {
		return nil
	}
	return &StatisticsOutput{
		CommitCount: s.CommitCount, StorageSize: s.StorageSize,
		RepositorySize: s.RepositorySize, WikiSize: s.WikiSize,
		LFSObjectsSize: s.LFSObjectsSize, JobArtifactsSize: s.JobArtifactsSize,
		PipelineArtifactsSize: s.PipelineArtifactsSize, PackagesSize: s.PackagesSize,
		SnippetsSize: s.SnippetsSize, UploadsSize: s.UploadsSize,
		ContainerRegistrySize: s.ContainerRegistrySize,
	}
}

// SharedWithGroupOutput mirrors gl.ProjectSharedWithGroup, an element of the
// shared_with_groups array.
type SharedWithGroupOutput struct {
	GroupID          int64  `json:"group_id"`
	GroupName        string `json:"group_name"`
	GroupFullPath    string `json:"group_full_path"`
	GroupAccessLevel int64  `json:"group_access_level"`
	ExpiresAt        string `json:"expires_at,omitempty"`
}

func sharedWithGroupsOutput(groups []gl.ProjectSharedWithGroup) []SharedWithGroupOutput {
	if len(groups) == 0 {
		return nil
	}
	out := make([]SharedWithGroupOutput, 0, len(groups))
	for _, g := range groups {
		out = append(out, SharedWithGroupOutput{
			GroupID: g.GroupID, GroupName: g.GroupName,
			GroupFullPath: g.GroupFullPath, GroupAccessLevel: g.GroupAccessLevel,
			ExpiresAt: toolutil.FormatISOTimePtr(g.ExpiresAt),
		})
	}
	return out
}

// LicenseOutput mirrors gl.ProjectLicense, the license object.
type LicenseOutput struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Nickname  string `json:"nickname"`
	HTMLURL   string `json:"html_url"`
	SourceURL string `json:"source_url"`
}

func licenseOutput(l *gl.ProjectLicense) *LicenseOutput {
	if l == nil {
		return nil
	}
	return &LicenseOutput{
		Key: l.Key, Name: l.Name, Nickname: l.Nickname,
		HTMLURL: l.HTMLURL, SourceURL: l.SourceURL,
	}
}

// ContainerExpirationPolicyOutput mirrors the container_expiration_policy
// object lib/api/entities/container_expiration_policy.rb renders: the seven
// keys it exposes, name_regex among them. It no longer publishes
// name_regex_delete, which client-go's ContainerExpirationPolicy still
// carries and v3.16.2 deprecated, since no entity sends it and it was always
// empty.
type ContainerExpirationPolicyOutput struct {
	Cadence       string `json:"cadence"`
	KeepN         int64  `json:"keep_n"`
	OlderThan     string `json:"older_than"`
	NameRegex     string `json:"name_regex"`
	NameRegexKeep string `json:"name_regex_keep"`
	Enabled       bool   `json:"enabled"`
	NextRunAt     string `json:"next_run_at,omitempty"`
}

func containerExpirationPolicyOutput(p *gl.ContainerExpirationPolicy) *ContainerExpirationPolicyOutput {
	if p == nil {
		return nil
	}
	return &ContainerExpirationPolicyOutput{
		Cadence: p.Cadence, KeepN: p.KeepN, OlderThan: p.OlderThan,
		NameRegex:     p.NameRegex,
		NameRegexKeep: p.NameRegexKeep,
		Enabled:       p.Enabled,
		NextRunAt:     toolutil.FormatTimePtr(p.NextRunAt),
	}
}

// CustomAttributeOutput mirrors gl.CustomAttribute, an element of the
// custom_attributes array.
type CustomAttributeOutput struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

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
	if len(out) == 0 {
		return nil
	}
	return out
}

// ApprovalGroupOutput mirrors the compact identity subset of gl.Group surfaced
// in an approval rule's groups array. The full gl.Group struct carries dozens
// of administrative fields not present in the approval-rule projection; this
// curated mirror surfaces the group identity fields that the API returns there.
type ApprovalGroupOutput struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	FullName   string `json:"full_name"`
	FullPath   string `json:"full_path"`
	Visibility string `json:"visibility"`
	AvatarURL  string `json:"avatar_url"`
	WebURL     string `json:"web_url"`
}

func approvalGroupsOutput(groups []*gl.Group) []*ApprovalGroupOutput {
	if len(groups) == 0 {
		return nil
	}
	out := make([]*ApprovalGroupOutput, 0, len(groups))
	for _, g := range groups {
		if g == nil {
			continue
		}
		out = append(out, &ApprovalGroupOutput{
			ID: g.ID, Name: g.Name, Path: g.Path, FullName: g.FullName,
			FullPath: g.FullPath, Visibility: string(g.Visibility),
			AvatarURL: g.AvatarURL, WebURL: g.WebURL,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ProtectedBranchRefOutput is one entry of an approval rule's
// protected_branches array, which GitLab renders with
// lib/api/entities/protected_branch.rb: every key of it gl.ProtectedBranch
// carries, and inherited, which it does not model and which is read from the
// captured answer (ADR-0021). The custom role name of an access level is a key
// gl.BranchAccessDescription does not model either; branch.get_protected
// returns it.
type ProtectedBranchRefOutput struct {
	ID                        int64                            `json:"id"`
	Name                      string                           `json:"name"`
	PushAccessLevels          []ProtectedBranchAccessRefOutput `json:"push_access_levels,omitempty"`
	MergeAccessLevels         []ProtectedBranchAccessRefOutput `json:"merge_access_levels,omitempty"`
	UnprotectAccessLevels     []ProtectedBranchAccessRefOutput `json:"unprotect_access_levels,omitempty"`
	AllowForcePush            bool                             `json:"allow_force_push"`
	CodeOwnerApprovalRequired bool                             `json:"code_owner_approval_required"`
	// Inherited says whether a group rather than the project protects the
	// branch; nil when GitLab sent no inherited key.
	Inherited *bool `json:"inherited,omitempty"`
}

// protectedBranchRefsWithInheritance converts the protected branches a rule
// names, each with the inherited flag GitLab sent at the same position of
// the array; a branch with no flag at its position keeps it nil.
func protectedBranchRefsWithInheritance(branches []*gl.ProtectedBranch, sent []toolutil.ProtectedBranchInheritance) []*ProtectedBranchRefOutput {
	var out []*ProtectedBranchRefOutput
	for i, b := range branches {
		if b == nil {
			continue
		}
		ref := protectedBranchRef(b)
		if i < len(sent) {
			ref.Inherited = sent[i].Inherited
		}
		out = append(out, ref)
	}
	return out
}

// ProtectedBranchAccessRefOutput is one access level of a protected branch an
// approval rule names, the keys lib/api/entities/protected_ref_access.rb sends
// that gl.BranchAccessDescription carries. GitLab omits deploy_key_id on a
// level that cannot hold one and member_role_id where custom roles are not
// licensed, so a zero is omitted as well.
type ProtectedBranchAccessRefOutput struct {
	ID                     int64  `json:"id"`
	AccessLevel            int    `json:"access_level"`
	AccessLevelDescription string `json:"access_level_description"`
	DeployKeyID            int64  `json:"deploy_key_id,omitempty"`
	UserID                 int64  `json:"user_id,omitempty"`
	GroupID                int64  `json:"group_id,omitempty"`
	MemberRoleID           int64  `json:"member_role_id,omitempty"`
}

// protectedBranchRef converts one protected branch a rule names, from the
// keys gl.ProtectedBranch models.
func protectedBranchRef(b *gl.ProtectedBranch) *ProtectedBranchRefOutput {
	return &ProtectedBranchRefOutput{
		ID:                        b.ID,
		Name:                      b.Name,
		PushAccessLevels:          protectedBranchAccessRefs(b.PushAccessLevels),
		MergeAccessLevels:         protectedBranchAccessRefs(b.MergeAccessLevels),
		UnprotectAccessLevels:     protectedBranchAccessRefs(b.UnprotectAccessLevels),
		AllowForcePush:            b.AllowForcePush,
		CodeOwnerApprovalRequired: b.CodeOwnerApprovalRequired,
	}
}

// protectedBranchAccessRefs converts one access level array of a protected
// branch, skipping nil entries.
func protectedBranchAccessRefs(levels []*gl.BranchAccessDescription) []ProtectedBranchAccessRefOutput {
	var out []ProtectedBranchAccessRefOutput
	for _, l := range levels {
		if l == nil {
			continue
		}
		out = append(out, ProtectedBranchAccessRefOutput{
			ID:                     l.ID,
			AccessLevel:            int(l.AccessLevel),
			AccessLevelDescription: l.AccessLevelDescription,
			DeployKeyID:            l.DeployKeyID,
			UserID:                 l.UserID,
			GroupID:                l.GroupID,
			MemberRoleID:           l.MemberRoleID,
		})
	}
	return out
}

// ApproverUserOutput mirrors gl.MergeRequestApproverUser, an element of the
// project approvals approvers array.
//
// It does not carry the SDK type's ApprovedAt. client-go writes one struct for
// two responses: merge_request_approvals.md shows approved_at on the merge
// request's approved_by elements, and the project-level approvers array it
// spells `"approvers": []  // Deprecated in GitLab 12.3, always returns empty`.
// GitLab's own record agrees, giving that element the single property `user`
// (GitLab's generated OpenAPI document, GET and POST /projects/{id}/approvals).
type ApproverUserOutput struct {
	User *toolutil.BasicUserOutput `json:"user"`
}

func approverUsersOutput(approvers []*gl.MergeRequestApproverUser) []*ApproverUserOutput {
	if len(approvers) == 0 {
		return nil
	}
	out := make([]*ApproverUserOutput, 0, len(approvers))
	for _, a := range approvers {
		if a == nil {
			continue
		}
		out = append(out, &ApproverUserOutput{User: toolutil.NewBasicUserOutput(a.User)})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ApproverGroupOutput mirrors gl.MergeRequestApproverGroup, an element of the
// project approvals approver_groups array. The SDK nests the group identity
// under a group key (gl.MergeRequestApproverNestedGroup).
type ApproverGroupOutput struct {
	Group ApproverNestedGroupOutput `json:"group"`
}

// ApproverNestedGroupOutput mirrors gl.MergeRequestApproverNestedGroup.
type ApproverNestedGroupOutput struct {
	ID                   int64  `json:"id"`
	Name                 string `json:"name"`
	Path                 string `json:"path"`
	Description          string `json:"description"`
	Visibility           string `json:"visibility"`
	AvatarURL            string `json:"avatar_url"`
	WebURL               string `json:"web_url"`
	FullName             string `json:"full_name"`
	FullPath             string `json:"full_path"`
	LFSEnabled           bool   `json:"lfs_enabled"`
	RequestAccessEnabled bool   `json:"request_access_enabled"`
}

func approverGroupsOutput(groups []*gl.MergeRequestApproverGroup) []*ApproverGroupOutput {
	if len(groups) == 0 {
		return nil
	}
	out := make([]*ApproverGroupOutput, 0, len(groups))
	for _, g := range groups {
		if g == nil {
			continue
		}
		ng := g.Group
		out = append(out, &ApproverGroupOutput{
			Group: ApproverNestedGroupOutput{
				ID: ng.ID, Name: ng.Name, Path: ng.Path, Description: ng.Description,
				Visibility: ng.Visibility, AvatarURL: ng.AvatarURL, WebURL: ng.WebURL,
				FullName: ng.FullName, FullPath: ng.FullPath,
				LFSEnabled: ng.LFSEnabled, RequestAccessEnabled: ng.RequestAccessEnabled,
			},
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
