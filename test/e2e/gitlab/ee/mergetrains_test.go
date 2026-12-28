// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// mergetrains_test.go covers the merge train actions on a project that has
// trains switched on: the project listing, the branch listing, adding a
// merge request and reading its entry.
//
// The project lives in a group, because GitLab keeps merge_trains_enabled
// only on a project whose namespace carries the licensed feature; on a
// personal namespace the edit answers 200 and the flag is dropped, which is
// how the suite this replaces spent its first runs asserting on a project
// with no train. Even with trains on, a merge request with no pipeline of
// its own cannot board: GitLab refuses the add, and the entry read for it
// is a not-found. Both are the deterministic answers a project without CI
// gives, and both are asserted as such rather than tolerated. A request whose
// pipeline is still pending is the third case: with auto_merge GitLab accepts
// the add and leaves the boarding for when the checks pass.

package ee

import (
	"slices"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergetrains"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// mergeTrainFixture is a group-scoped project with merge trains enabled.
type mergeTrainFixture struct {
	project fixture.Project
}

// buildMergeTrainFixture creates the group, the project in it, and turns
// the trains on. The project lives in a group so that GitLab keeps both
// switches; a project whose switches did not stick would make the scenario
// assert the refusals of a project without a train, which is not what it
// claims to cover, so that is a failure rather than a note.
func buildMergeTrainFixture(e *harness.Env) mergeTrainFixture {
	group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("mt"))
	project := fixture.NewProject(e, fixture.WithNamePrefix("mt"), fixture.InGroup(group))
	if !fixture.EnableMergeTrains(e, project) {
		e.T.Fatalf("GitLab did not keep merge trains enabled on %s, which is a group project on a licensed instance", project.Path)
	}
	return mergeTrainFixture{project: project}
}

// TestMergeTrains_ProjectInGroup_ListsAndRefusesAnUnpipelinedRequest lists
// the project's and the target branch's trains on every surface, opens a
// merge request of the surface's own, and shows that a request with no
// pipeline is refused boarding and reported as not on a train.
//
// Replaces: TestMeta_MergeTrains, TestMeta_MergeTrainGet
func TestMergeTrains_ProjectInGroup_ListsAndRefusesAnUnpipelinedRequest(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildMergeTrainFixture, func(e *harness.Env, surface harness.Surface, f mergeTrainFixture) {
		s := e.On(surface)
		project := f.project.IDParam()

		listed := harness.Do[mergetrains.ListOutput](s, actionMergeTrainListProject, map[string]any{"project_id": project})
		if len(listed.Trains) != 0 {
			e.T.Errorf("a project nothing has boarded lists %d train entries: %+v", len(listed.Trains), listed.Trains)
		}

		branch := fixture.NewBranch(e, f.project, e.Name("mt"))
		fixture.CommitFile(e, f.project, branch.Name, "merge-train.txt", "merge train fixture\n", "add the merge train fixture")
		mr := fixture.NewMergeRequest(e, f.project, branch.Name, f.project.DefaultBranch, "merge train fixture")

		// No pipeline ever ran for this request, so GitLab cannot board it.
		// The refusal is asserted by the operation it names rather than by
		// GitLab's wording, which differs between a train that is off and a
		// request that cannot board one.
		refused := harness.ExpectToolError(s, actionMergeTrainAdd,
			map[string]any{"project_id": project, "merge_request_iid": mr.IID}, "merge_train")
		e.T.Logf("add refused for merge request !%d as expected: %s", mr.IID, firstLine(refused))

		onBranch := harness.Do[mergetrains.ListOutput](s, actionMergeTrainListBranch,
			map[string]any{"project_id": project, "target_branch": f.project.DefaultBranch})
		if len(onBranch.Trains) != 0 {
			e.T.Errorf("the target branch lists %d train entries after a refused add: %+v", len(onBranch.Trains), onBranch.Trains)
		}

		notFound := harness.Refused(s, actionMergeTrainGet,
			map[string]any{"project_id": project, "merge_request_iid": mr.IID}, harness.FailureNotFound)
		assertMentions(e, "the entry read for a request that never boarded", notFound, "merge train")
	})
}

// trainWaitingCIYAML declares one job pinned to a runner tag nothing carries,
// so the pipeline of the branch's push stays pending and the request's checks
// have not passed, on an instance with a runner and on one without.
const trainWaitingCIYAML = `blocked:
  script:
    - echo this job waits for a runner that does not exist
  tags:
    - e2e-no-runner-carries-this-tag
`

// The wait for GitLab to make the pushed branch's pipeline the head pipeline
// of the request, which it does in a background job.
const (
	headPipelineInterval = 2 * time.Second
	headPipelineWait     = 120 * time.Second
)

// TestMergeTrains_AutoMergeBeforeTheChecksPass_IsOnlyScheduled adds a request
// whose pipeline cannot finish with auto_merge, on every surface. GitLab
// answers 202 and adds the request once its checks pass, so the answer has to
// say it is only scheduled, with no car of its own among the rows, and the
// entry read is a not-found. The addition is cancelled at the end, so the next
// surface finds the train as empty as this one did.
func TestMergeTrains_AutoMergeBeforeTheChecksPass_IsOnlyScheduled(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildMergeTrainFixture, func(e *harness.Env, surface harness.Surface, f mergeTrainFixture) {
		s := e.On(surface)
		branch := fixture.NewBranch(e, f.project, e.Name("mtwait"))
		//gitlab:allow-push-pipeline the push's pipeline is the check the request waits for
		fixture.CommitFile(e, f.project, branch.Name, ".gitlab-ci.yml", trainWaitingCIYAML, "add a job no runner takes")
		mr := fixture.NewMergeRequest(e, f.project, branch.Name, f.project.DefaultBranch, "merge train waiting fixture")
		params := map[string]any{"project_id": f.project.IDParam(), "merge_request_iid": mr.IID}

		// With no head pipeline GitLab has no checks to wait for and refuses
		// the add, as the scenario above shows.
		ready := harness.Eventually(s, actionMRGet, params, headPipelineInterval, headPipelineWait,
			func(out mergerequests.Output) bool {
				return out.HeadPipeline != nil && slices.Contains([]string{"created", "pending"}, out.HeadPipeline.Status)
			})
		e.T.Logf("the head pipeline %d of request !%d is %s", ready.HeadPipeline.ID, mr.IID, ready.HeadPipeline.Status)

		added := harness.Do[mergetrains.AddOutput](s, actionMergeTrainAdd, withParams(params, map[string]any{"auto_merge": true}))
		if !added.Scheduled || len(added.Trains) != 0 {
			e.T.Errorf("the add answered scheduled=%v with %d car(s), want scheduled and an empty train: %+v", added.Scheduled, len(added.Trains), added.Trains)
		}
		notFound := harness.Refused(s, actionMergeTrainGet, params, harness.FailureNotFound)
		assertMentions(e, "the entry read for a request that is only scheduled", notFound, "merge train")

		cancelled := harness.Do[mergerequests.Output](s, actionMRCancelAutoMerge, params)
		if cancelled.State != "opened" || cancelled.MergeWhenPipelineSucceeds {
			e.T.Errorf("cancel_auto_merge answered state %q with a merge scheduled: %v, want it open with none", cancelled.State, cancelled.MergeWhenPipelineSucceeds)
		}
	})
}
