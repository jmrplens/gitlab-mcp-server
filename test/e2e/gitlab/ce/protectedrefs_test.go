// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// protectedrefs_test.go covers the writes that protect a branch or a tag on an
// instance with no license, where GitLab answers a call having dropped the
// people, groups and roles it does not take there: what a session refuses
// before it sends anything, and what the answer says of a rule that was already
// there. A Community Edition image and an Enterprise Edition one without a
// license differ in which entries they take, and each is held to its own.

package ce

import (
	"maps"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/branches"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/deploykeys"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/tags"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The actions the scenarios here call.
const (
	actionAccessDeployKeyAdd    harness.ActionID = "access.deploy_key_add"
	actionBranchGetProtected    harness.ActionID = "branch.get_protected"
	actionBranchLegacyProtect   harness.ActionID = "branch.legacy_protect"
	actionBranchProtect         harness.ActionID = "branch.protect"
	actionBranchUpdateProtected harness.ActionID = "branch.update_protected"
	actionTagGetProtected       harness.ActionID = "tag.get_protected"
	actionTagProtect            harness.ActionID = "tag.protect"
)

// The access levels the rules here use, and the two halves of an answer about a
// rule the call found or left short.
const (
	levelNoOne      = 0
	levelDeveloper  = 30
	levelMaintainer = 40

	nothingWasChanged = "nothing was changed"
	doNotRepeat       = "do not repeat this call"
)

// protectedProject is a project with a deploy key that may write to it.
type protectedProject struct {
	fixture.Project
	keyID int64
}

// newProtectedProject creates the project and its key. The key is added with
// write access, which the fixture's own is not: GitLab refuses to let a
// read-only key push to a protected branch.
func newProtectedProject(e *harness.Env) protectedProject {
	project := fixture.NewProject(e, fixture.WithNamePrefix("protectedrefs"))
	public, err := fixture.SSHPublicKey()
	if err != nil {
		e.T.Fatal(err)
	}
	key := harness.Do[deploykeys.Output](e.On(harness.SurfaceDynamic), actionAccessDeployKeyAdd, map[string]any{
		"project_id": project.IDParam(), "title": e.Name("writer"), "key": public, "can_push": true,
	})
	return protectedProject{Project: project, keyID: key.ID}
}

// with returns the params of a call: what every call on the rule shares, and
// its own.
func with(shared, own map[string]any) map[string]any {
	params := maps.Clone(shared)
	maps.Copy(params, own)
	return params
}

// entries is a list of access entries as a call sends it.
func entries(list ...map[string]any) []map[string]any { return list }

// TestProtectedRefs_WhatNeedsALicenseOrTheBuild_IsRefusedBeforeItIsSent asks
// for a user on a branch and on a tag, which needs Premium on both images, and
// for a role in a list, which Community Edition drops and is answered with the
// param that gives it there. Nothing of a refused call reaches GitLab, so the
// ref has no rule afterwards.
func TestProtectedRefs_WhatNeedsALicenseOrTheBuild_IsRefusedBeforeItIsSent(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, newProtectedProject, func(e *harness.Env, surface harness.Surface, project protectedProject) {
		s := e.On(surface)
		branch := map[string]any{"project_id": project.IDParam(), "branch_name": e.Name("refused")}
		tag := map[string]any{"project_id": project.IDParam(), "tag_name": e.Name("refused")}
		user := entries(map[string]any{"user_id": 1})

		harness.ExpectToolError(s, actionBranchProtect, with(branch, map[string]any{"allowed_to_push": user}), "needs GitLab Premium or Ultimate")
		harness.ExpectToolError(s, actionTagProtect, with(tag, map[string]any{"allowed_to_create": user}), "needs GitLab Premium or Ultimate")
		if e.Runtime().Build == edition.BuildCommunity {
			role := entries(map[string]any{"access_level": levelNoOne})
			for _, call := range []struct {
				id    harness.ActionID
				ref   map[string]any
				param string
				// level is the param that gives the role on this image.
				level string
			}{
				{actionBranchProtect, branch, "allowed_to_push", "push_access_level"},
				{actionBranchProtect, branch, "allowed_to_merge", "merge_access_level"},
				{actionTagProtect, tag, "allowed_to_create", "create_access_level"},
			} {
				e.Run(call.param, func(e *harness.Env) {
					said := harness.ExpectToolError(s, call.id, with(call.ref, map[string]any{call.param: role}), needsEnterpriseBuild)
					if !strings.Contains(said, thisIsCommunity) || !strings.Contains(said, call.level) {
						e.T.Errorf("%s was refused with %q, want it to say that %s and to name %s", call.id, said, thisIsCommunity, call.level)
					}
				})
			}
		}
		harness.Refused(s, actionBranchGetProtected, branch, harness.FailureNotFound)
		harness.Refused(s, actionTagGetProtected, tag, harness.FailureNotFound)
	})
}

// TestProtectedRefs_ARuleThatIsThere_IsAnsweredAndNotChanged protects a name
// twice. The second call that asks for what the rule holds is answered with the
// rule, and the one that asks for something else is an error that says nothing
// was changed, for a branch and for a tag.
func TestProtectedRefs_ARuleThatIsThere_IsAnsweredAndNotChanged(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, newProtectedProject, func(e *harness.Env, surface harness.Surface, project protectedProject) {
		s := e.On(surface)

		branch := map[string]any{"project_id": project.IDParam(), "branch_name": e.Name("twice")}
		closed := with(branch, map[string]any{"push_access_level": levelNoOne, "merge_access_level": levelMaintainer})
		first := harness.Do[branches.ProtectedOutput](s, actionBranchProtect, closed)
		if again := harness.Do[branches.ProtectedOutput](s, actionBranchProtect, closed); again.ID != first.ID {
			e.T.Errorf("the second protect answered rule %d, want the rule %d that was there", again.ID, first.ID)
		}
		harness.ExpectToolError(s, actionBranchProtect, with(branch, map[string]any{"push_access_level": levelDeveloper}), nothingWasChanged)
		held := harness.Do[branches.ProtectedOutput](s, actionBranchGetProtected, branch)
		if len(held.PushAccessLevels) != 1 || held.PushAccessLevels[0].AccessLevel != levelNoOne {
			e.T.Errorf("the rule grants push to %+v after a refused protect, want no one still", held.PushAccessLevels)
		}

		tag := map[string]any{"project_id": project.IDParam(), "tag_name": e.Name("twice")}
		kept := with(tag, map[string]any{"create_access_level": levelMaintainer})
		firstTag := harness.Do[tags.ProtectedTagOutput](s, actionTagProtect, kept)
		if againTag := harness.Do[tags.ProtectedTagOutput](s, actionTagProtect, kept); againTag.Name != firstTag.Name {
			e.T.Errorf("the second protect answered tag rule %q, want %q", againTag.Name, firstTag.Name)
		}
		harness.ExpectToolError(s, actionTagProtect, with(tag, map[string]any{"create_access_level": levelNoOne}), nothingWasChanged)
	})
}

// TestProtectedRefs_ADeployKey_IsAddedAndRemoved lets a deploy key push to a
// branch and create a tag, which both images take without a license, and removes
// it from the branch by the id of its entry. A Community Edition older than the
// release that reads the entries, 18.11, or their ids, 19.7, drops them from a
// call it answers as done, so there each is refused before it is sent.
func TestProtectedRefs_ADeployKey_IsAddedAndRemoved(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, newProtectedProject, func(e *harness.Env, surface harness.Surface, project protectedProject) {
		s := e.On(surface)
		community := e.Runtime().Build == edition.BuildCommunity
		key := entries(map[string]any{"deploy_key_id": project.keyID})
		branch := map[string]any{"project_id": project.IDParam(), "branch_name": e.Name("key")}
		tag := map[string]any{"project_id": project.IDParam(), "tag_name": e.Name("key")}
		if community && !e.GitLabAtLeast(18, 11) {
			harness.ExpectToolError(s, actionBranchProtect, with(branch, map[string]any{"allowed_to_push": key}), "reads allowed_to_push from 18.11")
			harness.ExpectToolError(s, actionTagProtect, with(tag, map[string]any{"allowed_to_create": key}), "reads allowed_to_create from 18.11")
			return
		}

		protected := harness.Do[branches.ProtectedOutput](s, actionBranchProtect, with(branch, map[string]any{"allowed_to_push": key}))
		if len(protected.PushAccessLevels) != 1 || protected.PushAccessLevels[0].DeployKeyID != project.keyID {
			e.T.Fatalf("the rule grants push to %+v, want deploy key %d alone", protected.PushAccessLevels, project.keyID)
		}
		remove := with(branch, map[string]any{
			"allowed_to_push": entries(map[string]any{"id": protected.PushAccessLevels[0].ID, "_destroy": true}),
		})
		if community && !e.GitLabAtLeast(19, 7) {
			harness.ExpectToolError(s, actionBranchUpdateProtected, remove, "reads the id and _destroy of an entry of allowed_to_push from 19.7")
		} else {
			assertKeyIsRemoved(e, s, branch, remove, protected)
		}

		protectedTag := harness.Do[tags.ProtectedTagOutput](s, actionTagProtect, with(tag, map[string]any{"allowed_to_create": key}))
		if len(protectedTag.CreateAccessLevels) != 1 || protectedTag.CreateAccessLevels[0].DeployKeyID != project.keyID {
			e.T.Errorf("the rule lets %+v create the tag, want deploy key %d alone", protectedTag.CreateAccessLevels, project.keyID)
		}
	})
}

// assertKeyIsRemoved removes the one push entry of the rule protected was, by
// its id, and holds the rule to letting nobody push afterwards, a protect that
// asks for that to finding it so, and a second removal to being refused.
func assertKeyIsRemoved(e *harness.Env, s *harness.Session, branch, remove map[string]any, protected branches.ProtectedOutput) {
	e.T.Helper()
	removed := harness.Do[branches.ProtectedOutput](s, actionBranchUpdateProtected, remove)
	if len(removed.PushAccessLevels) != 0 {
		e.T.Errorf("the rule grants push to %+v after its one entry was removed, want nobody", removed.PushAccessLevels)
	}
	closed := harness.Do[branches.ProtectedOutput](s, actionBranchProtect, with(branch, map[string]any{"push_access_level": levelNoOne}))
	if closed.ID != protected.ID || len(closed.PushAccessLevels) != 0 {
		e.T.Errorf("a protect that asks for no one to push answered rule %d with push %+v, want rule %d, which nobody pushes to",
			closed.ID, closed.PushAccessLevels, protected.ID)
	}
	harness.ExpectToolError(s, actionBranchUpdateProtected, remove, "the rule has no entry with an id the call gives")
}

// TestProtectedRefs_ChangeInPlace_KeepsTheProtection changes who may push to a
// protected branch without removing its rule. Community Edition does it through
// the branches API. An Enterprise Edition image adds the new role and removes
// the old entry in one update, and refuses a role the rule already has.
func TestProtectedRefs_ChangeInPlace_KeepsTheProtection(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, newProtectedProject, func(e *harness.Env, surface harness.Surface, project protectedProject) {
		s := e.On(surface)
		fixture.NewBranch(e, project.Project, "inplace-"+string(surface))
		branch := map[string]any{"project_id": project.IDParam(), "branch_name": "inplace-" + string(surface)}
		rule := harness.Do[branches.ProtectedOutput](s, actionBranchProtect, with(branch, map[string]any{
			"push_access_level": levelMaintainer, "merge_access_level": levelMaintainer,
		}))

		if e.Runtime().Build == edition.BuildCommunity {
			harness.DoVoid(s, actionBranchLegacyProtect, with(branch, map[string]any{"developers_can_push": true}))
		} else {
			developer := map[string]any{"access_level": levelDeveloper}
			harness.DoVoid(s, actionBranchUpdateProtected, with(branch, map[string]any{
				"allowed_to_push": entries(developer, map[string]any{"id": rule.PushAccessLevels[0].ID, "_destroy": true}),
			}))
			said := harness.ExpectToolError(s, actionBranchUpdateProtected, with(branch, map[string]any{"allowed_to_push": entries(developer)}), nothingWasChanged)
			if strings.Contains(strings.ToLower(said), doNotRepeat) {
				e.T.Errorf("a refused update was answered as one that ran: %q", said)
			}
		}

		held := harness.Do[branches.ProtectedOutput](s, actionBranchGetProtected, branch)
		if held.ID != rule.ID || len(held.PushAccessLevels) != 1 || held.PushAccessLevels[0].AccessLevel != levelDeveloper {
			e.T.Errorf("rule %d grants push to %+v, want rule %d with Developers alone", held.ID, held.PushAccessLevels, rule.ID)
		}
		if len(held.MergeAccessLevels) != 1 || held.MergeAccessLevels[0].AccessLevel != levelMaintainer {
			e.T.Errorf("the rule grants merge to %+v, want Maintainers as before", held.MergeAccessLevels)
		}
	})
}
