// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// mergerequests_test.go covers the three writes that open a merge request
// through the server: a branch created from the default one, a commit made
// on it, and the merge request from it. The old suite made these calls to
// build the merge request its Enterprise scenarios stood on, and never as a
// scenario of their own.

package common

import (
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/branches"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/commits"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestMergeRequest_Create_FromABranchWithACommit creates a branch on every
// surface in a shared project, commits a file on it and opens a merge
// request from it, reading each object back off the answer that made it. The
// label the create leaves off exists before it, since GitLab looks it up
// before it creates the names of labels and leaves on one it did not find.
//
// Replaces: TestMeta_MergeTrains, TestMeta_ExternalStatusChecks, TestIndividual_MRDependenciesList
func TestMergeRequest_Create_FromABranchWithACommit(t *testing.T) {
	e := harness.New(t)

	type createFixture struct {
		project fixture.Project
		dropped fixture.Label
	}
	harness.SurfacesWith(e, func(e *harness.Env) createFixture {
		project := fixture.NewProject(e, fixture.WithNamePrefix("mrcreate"))
		return createFixture{project: project, dropped: fixture.NewLabel(e, project, "dropped")}
	}, func(e *harness.Env, surface harness.Surface, f createFixture) {
		s, project := e.On(surface), f.project
		params := map[string]any{"project_id": project.IDParam()}
		branch := "feature/" + e.Name("mr")

		created := harness.Do[branches.Output](s, actionBranchCreate, withParams(params, map[string]any{"branch_name": branch, "ref": project.DefaultBranch}))
		if created.Name != branch {
			e.T.Fatalf("branch create answered %+v, want the branch %q", created, branch)
		}

		// The commit goes to the branch the line above created, which GitLab's
		// commits API refuses to write to until it can see it.
		commit, err := fixture.RetryWhileBranchSettles(e, "commit create on "+branch, func() (commits.Output, error) {
			return harness.Try[commits.Output](s, actionRepositoryCommitCreate, withParams(params, map[string]any{
				"branch": branch, "commit_message": "docs: add the merge request file",
				"actions": []map[string]any{{"action": "create", "file_path": "docs/" + string(surface) + ".md", "content": "# " + string(surface) + "\n"}},
			}))
		})
		if err != nil {
			e.T.Fatalf("commit create on the branch it just created: %v", err)
		}
		if commit.ID == "" || commit.Title != "docs: add the merge request file" {
			e.T.Fatalf("commit create answered %+v, want a commit with an ID carrying the message", commit)
		}

		opened := harness.Do[mergerequests.Output](s, actionMergeRequestCreate, withParams(params, map[string]any{
			"source_branch": branch, "target_branch": project.DefaultBranch, "title": e.Name("mr"),
			"labels": []string{"kept", f.dropped.Name}, "add_labels": []string{"added"}, "remove_labels": []string{f.dropped.Name},
		}))
		slices.Sort(opened.Labels)
		if !slices.Equal(opened.Labels, []string{"added", "kept"}) {
			e.T.Errorf("merge request create answered the labels %v, want kept, added beside it, and dropped left off", opened.Labels)
		}
		if opened.IID == 0 || opened.SourceBranch != branch || opened.TargetBranch != project.DefaultBranch || opened.State != "opened" {
			e.T.Errorf("merge request create answered %+v, want an opened merge request from %q into %q", opened, branch, project.DefaultBranch)
		}
	})
}
