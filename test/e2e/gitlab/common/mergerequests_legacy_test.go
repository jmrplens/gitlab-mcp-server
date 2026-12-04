// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// mergerequests_legacy_test.go covers the two merge request routes every
// edition serves that no other action sends: the changes route GitLab
// deprecated for the paged diffs, which answers the merge request with every
// file it changes, and the merge ref, which merges the source branch into
// refs/merge-requests/:iid/merge without touching the target and answers the
// commit that merge produced.

package common

import (
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The wait for a fresh merge request's diff and mergeability: GitLab
// computes both in a Sidekiq job after the create, so the first read can
// answer before either is ready.
const (
	mrLegacyInterval = 2 * time.Second
	mrLegacyWait     = 90 * time.Second
)

// commitSHA matches a full Git commit SHA.
var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// mrLegacyFixture is a project with an open merge request whose branch adds
// one file.
type mrLegacyFixture struct {
	project fixture.Project
	mr      fixture.MergeRequest
	file    string
}

// TestMergeRequest_LegacyChangesAndMergeRef_ReadTheChangeAndItsMerge opens a
// merge request whose branch adds one file, shared across the surfaces since
// neither read consumes it, and on every surface reads it through the
// deprecated changes route, which lists the added file with its diff, and
// brings its merge ref up to date, which answers a full commit SHA.
func TestMergeRequest_LegacyChangesAndMergeRef_ReadTheChangeAndItsMerge(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) mrLegacyFixture {
		project := fixture.NewProject(e, fixture.WithNamePrefix("mrlegacy"))
		branch := fixture.NewBranch(e, project, e.Name("mrlegacy"))
		file := "mrlegacy.txt"
		fixture.CommitFile(e, project, branch.Name, file, "mrlegacy fixture\n", "add the mrlegacy fixture")
		mr := fixture.NewMergeRequest(e, project, branch.Name, project.DefaultBranch, "mrlegacy fixture")
		return mrLegacyFixture{project: project, mr: mr, file: file}
	}, func(e *harness.Env, surface harness.Surface, f mrLegacyFixture) {
		s := e.On(surface)
		params := map[string]any{"project_id": f.project.IDParam(), "merge_request_iid": f.mr.IID}

		changes := harness.Eventually(s, actionMergeRequestLegacyChanges, params, mrLegacyInterval, mrLegacyWait,
			func(out mergerequests.LegacyChangesOutput) bool { return len(out.Changes) > 0 })
		if changes.MergeRequest.IID != f.mr.IID {
			e.T.Errorf("legacy_changes answered merge request !%d, want !%d", changes.MergeRequest.IID, f.mr.IID)
		}
		paths := make([]string, 0, len(changes.Changes))
		for _, change := range changes.Changes {
			paths = append(paths, change.NewPath)
			if change.NewPath == f.file && (!change.NewFile || change.Diff == "") {
				e.T.Errorf("legacy_changes lists %s as %+v, want a new file with its diff", f.file, change)
			}
		}
		if !slices.Contains(paths, f.file) {
			e.T.Errorf("legacy_changes lists %v, want %s among them", paths, f.file)
		}
		e.T.Logf("legacy_changes: %d file(s), overflow=%t", len(changes.Changes), changes.Overflow)

		ref := harness.Eventually(s, actionMergeRequestMergeRef, params, mrLegacyInterval, mrLegacyWait,
			func(out mergerequests.MergeRefOutput) bool { return out.CommitID != "" })
		if !commitSHA.MatchString(ref.CommitID) || ref.MergeRequestIID != f.mr.IID {
			e.T.Errorf("merge_ref answered %+v, want a full commit SHA for !%d", ref, f.mr.IID)
		}
	})
}
