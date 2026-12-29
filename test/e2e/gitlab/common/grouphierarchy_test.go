// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// grouphierarchy_test.go covers the group routes the second layer of
// R-ROUTE's final stack reached: the direct members and subgroups, told
// apart from the inherited members and the descendant groups the older
// actions list, the certificate-based clusters in a hierarchy, the download
// of an avatar uploaded first, and the move to an organization a
// self-managed instance refuses for a group already in its one organization.

package common

import (
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groups"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// defaultOrganizationID is the organization every group of a self-managed
// instance belongs to.
const defaultOrganizationID = 1

// hierarchyFixture is a group holding a subgroup that holds another, with a
// user who is a member of the top group alone.
type hierarchyFixture struct {
	top, child, grandchild fixture.Group
	member                 fixture.User
}

// buildHierarchyFixture creates the three groups and the member. The two
// subgroups take short names: three generated names would make the
// grandchild's full path longer than the 255 characters GitLab allows.
func buildHierarchyFixture(e *harness.Env) hierarchyFixture {
	top := fixture.NewGroup(e, fixture.WithGroupNamePrefix("hierarchy"))
	child := fixture.NewSubgroup(e, top, fixture.WithShortGroupName("child"))
	grandchild := fixture.NewSubgroup(e, child, fixture.WithShortGroupName("grandchild"))
	member := fixture.NewUser(e, "hierarchy")
	fixture.AddGroupMember(e, top, member, gl.DeveloperPermissions)
	return hierarchyFixture{top: top, child: child, grandchild: grandchild, member: member}
}

// groupIDs lists the IDs of a group listing.
func groupIDs(listed []groups.Output) []int64 {
	ids := make([]int64, 0, len(listed))
	for _, group := range listed {
		ids = append(ids, group.ID)
	}
	return ids
}

// skipUsersNeedsEnterprise is the refusal a Community Edition session gives
// the skip_users of a members listing with, which that build ignores.
const skipUsersNeedsEnterprise = `param "skip_users" needs GitLab Enterprise Edition, and this GitLab is Community Edition`

// TestGroupDirectLists_MembersAndSubgroups_LeaveOutWhatIsInherited lists the
// direct members of the top group and of its subgroup, which inherits the
// member without holding it, and the direct subgroups of the top group,
// which leave out the grandchild group.subgroups lists among its
// descendants. It also lists the top group's direct members with the member
// skipped, which the build decides.
func TestGroupDirectLists_MembersAndSubgroups_LeaveOutWhatIsInherited(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, buildHierarchyFixture, func(e *harness.Env, surface harness.Surface, f hierarchyFixture) {
		s := e.On(surface)
		top := map[string]any{"group_id": f.top.IDParam()}
		child := map[string]any{"group_id": f.child.IDParam()}

		if direct := harness.Do[groups.MemberListOutput](s, actionGroupMemberDirectList, top); !containsID(groupMemberIDs(direct.Members), f.member.ID) {
			e.T.Errorf("the top group's direct members %v do not hold user %d", groupMemberIDs(direct.Members), f.member.ID)
		}
		// Both editions declare skip_users and only the Enterprise one applies
		// it, licensed or not: a Community instance would list the member still,
		// so its session refuses the param rather than send it.
		skipping := withParams(top, map[string]any{"skip_users": []int64{f.member.ID}})
		if !e.Runtime().Enterprise {
			harness.ExpectToolError(s, actionGroupMemberDirectList, skipping, skipUsersNeedsEnterprise)
		} else if others := groupMemberIDs(harness.Do[groups.MemberListOutput](s, actionGroupMemberDirectList, skipping).Members); len(others) == 0 || containsID(others, f.member.ID) {
			e.T.Errorf("the top group's direct members with user %d skipped are %v, want its owner listed and the user left out", f.member.ID, others)
		}
		if direct := harness.Do[groups.MemberListOutput](s, actionGroupMemberDirectList, child); containsID(groupMemberIDs(direct.Members), f.member.ID) {
			e.T.Errorf("the subgroup's direct members %v hold user %d, who is only inherited", groupMemberIDs(direct.Members), f.member.ID)
		}
		if all := harness.Do[groups.MemberListOutput](s, actionGroupMembers, child); !containsID(groupMemberIDs(all.Members), f.member.ID) {
			e.T.Errorf("the subgroup's members %v do not hold the inherited user %d", groupMemberIDs(all.Members), f.member.ID)
		}

		direct := harness.Do[groups.ListOutput](s, actionGroupSubgroupDirectList, top)
		if ids := groupIDs(direct.Groups); !containsID(ids, f.child.ID) || containsID(ids, f.grandchild.ID) {
			e.T.Errorf("the top group's direct subgroups are %v, want %d without %d", ids, f.child.ID, f.grandchild.ID)
		}
		descendants := harness.Do[groups.ListOutput](s, actionGroupSubgroups, top)
		if ids := groupIDs(descendants.Groups); !containsID(ids, f.grandchild.ID) {
			e.T.Errorf("the top group's descendants are %v, want %d among them", ids, f.grandchild.ID)
		}
	})
}

// TestGroupProjects_IncludeAncestorGroups_AddsTheParentsProject lists the
// projects of an empty subgroup, which are none, and again with its
// ancestors', which adds the project its parent holds.
func TestGroupProjects_IncludeAncestorGroups_AddsTheParentsProject(t *testing.T) {
	e := harness.New(t)

	type family struct {
		child   fixture.Group
		project fixture.Project
	}
	harness.SurfacesWith(e, func(e *harness.Env) family {
		top := fixture.NewGroup(e, fixture.WithGroupNamePrefix("ancestors"))
		return family{
			child:   fixture.NewSubgroup(e, top, fixture.WithShortGroupName("child")),
			project: fixture.NewProject(e, fixture.WithNamePrefix("ancestors"), fixture.InGroup(top)),
		}
	}, func(e *harness.Env, surface harness.Surface, f family) {
		s := e.On(surface)
		child := map[string]any{"group_id": f.child.IDParam()}

		if own := harness.Do[groups.ListProjectsOutput](s, actionGroupProjects, child); len(own.Projects) != 0 {
			e.T.Errorf("the subgroup's own projects are %+v, want none", own.Projects)
		}
		all := harness.Do[groups.ListProjectsOutput](s, actionGroupProjects, withParams(child, map[string]any{"include_ancestor_groups": true}))
		if len(all.Projects) != 1 || all.Projects[0].ID != f.project.ID {
			e.T.Errorf("the subgroup's projects with its ancestors' are %+v, want project %d alone", all.Projects, f.project.ID)
		}
	})
}

// TestGroupCertClusters_FreshGroup_HoldsNone asks for the certificate-based
// clusters of a group nothing ever attached one to, which answers both maps
// empty.
func TestGroupCertClusters_FreshGroup_HoldsNone(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("certclusters"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		found := harness.Do[groups.CertClusterDiscoverOutput](s, actionGroupCertClusterDiscover, map[string]any{"group_id": group.ID})
		if found.GroupID != group.ID || len(found.Groups) != 0 || len(found.Projects) != 0 {
			e.T.Errorf("cert_cluster_discover answered %+v, want group %d with no clusters", found, group.ID)
		}
	})
}

// TestGroupAvatar_UploadThenDownload_AnswersTheImage uploads a generated PNG
// as the avatar of a group of each surface's own and downloads it back.
func TestGroupAvatar_UploadThenDownload_AnswersTheImage(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("avatar"))
		params := map[string]any{"group_id": group.IDParam()}

		uploaded := harness.Do[groups.DetailOutput](s, actionGroupUploadAvatar, withParams(params, map[string]any{
			"filename": "avatar.png", "content_base64": fixture.PNGBase64(e),
		}))
		if uploaded.AvatarURL == "" {
			e.T.Fatalf("upload_avatar answered %+v, want an avatar URL", uploaded)
		}
		downloaded := harness.Do[groups.AvatarDownloadOutput](s, actionGroupAvatarDownload, params)
		if downloaded.ContentType != "image/png" || downloaded.SizeBytes == 0 || downloaded.ContentBase64 == "" {
			e.T.Errorf("avatar_download answered %s of %d bytes, want the PNG uploaded", downloaded.ContentType, downloaded.SizeBytes)
		}
	})
}

// TestGroupTransferToOrganization_AlreadyThere_IsRefused moves a group into
// the default organization it already belongs to, which GitLab refuses with
// a 400 of its own words. Only the mounted route answers those words: an
// unmounted or misspelled route answers the catch-all 404, and the hint
// follows that too. The refusal also carries the hint naming the one
// organization of a self-managed instance.
func TestGroupTransferToOrganization_AlreadyThere_IsRefused(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("orgmove"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		refused := harness.ExpectToolError(s, actionGroupTransferToOrganization, map[string]any{
			"group_id": group.IDParam(), "organization_id": defaultOrganizationID,
		}, "already in the target organization")
		assertMentions(e, "the move into the organization the group is in", refused, "one organization")
	})
}
