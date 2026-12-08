// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// b7_mr_relations_test.go covers the two reads that answer with what a merge
// request points at rather than with the request itself: the issues its merge
// would close, and the reviewers assigned to it, with the re-request of a
// review from one of them.
//
// The closing reference is written into the description through the server and
// then waited for, because GitLab reads the reference out of the description
// in a background job and answers the closes-issues endpoint with nothing
// until it has. The budget is the one the related-issues scenario beside this
// one uses for the same wait.

package common

import (
	"fmt"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issues"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestMergeRequestRelations_ClosedIssuesAndReviewers points a merge request of
// its own on every surface at an issue of its own, through a closing reference
// in its description, and waits until the closes-issues read answers with that
// issue; then it assigns the caller as a reviewer and checks the reviewers read
// agrees with what the update recorded, and last has the reviewer approve and
// re-requests the review, which leaves the reviewer listed as unreviewed.
//
// The reviewer half reads the update's own answer before asserting on the
// listing, because an instance that declined to keep the reviewer would
// otherwise be indistinguishable from one that lost it between the two calls:
// the scenario says which of the two happened rather than failing on the
// listing alone.
func TestMergeRequestRelations_ClosedIssuesAndReviewers(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		project := fixture.NewProject(e, fixture.WithNamePrefix("mrrelations"))
		// The run holds one credential, so the reviewer who approves below is
		// the user that opened the request. A licensed instance refuses that
		// with 401 unless the project says otherwise, and an unlicensed one
		// permits it already.
		if !fixture.AllowAuthorApproval(e, project) {
			e.T.Fatalf("project %d still prevents approval by the author, so the review to re-request cannot be approved", project.ID)
		}
		return project
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		f := newMergeRequestIn(e, project, "mrrelations")
		params := f.params()
		issue := fixture.NewIssue(e, project, "closed by the merge request")

		description := fmt.Sprintf("Closes #%d", issue.IID)
		described := harness.Do[mergerequests.Output](s, actionMergeRequestUpdate,
			withParams(params, map[string]any{"description": description}))
		if described.IID != f.mr.IID || described.Description != description {
			e.T.Fatalf("merge_request update answered %+v, want request !%d describing %q", described, f.mr.IID, description)
		}

		closes := harness.Eventually(s, actionMergeRequestIssuesClosed, params, relatedIssuesInterval, relatedIssuesWait,
			func(out mergerequests.IssuesClosedOutput) bool { return closedIssueListed(out.Issues, issue.IID) })
		e.T.Logf("merging the request would close %d issue(s), #%d among them", len(closes.Issues), issue.IID)

		reviewer := e.Runtime().UserID
		reviewed := harness.Do[mergerequests.Output](s, actionMergeRequestUpdate,
			withParams(params, map[string]any{"reviewer_ids": []int64{reviewer}}))
		listed := harness.Do[mergerequests.ReviewersOutput](s, actionMergeRequestReviewers, params)

		// Held unconditionally on purpose. A branch that accepted an empty
		// answer would credit both actions on a run where the update silently
		// dropped the reviewer, which is the defect this is here to catch;
		// Community Edition lets the author review their own request and the
		// caller owns the project, so the reviewer is expected to stick.
		if !containsID(basicUserIDs(reviewed.Reviewers), reviewer) {
			e.T.Errorf("the update answered the reviewers %v, want user %d among them", basicUserIDs(reviewed.Reviewers), reviewer)
		}
		if !containsID(reviewerIDs(listed.Reviewers), reviewer) {
			e.T.Errorf("the request's reviewers do not hold user %d: %v", reviewer, reviewerIDs(listed.Reviewers))
		}

		// The reviewer approves, so the re-request has an approval to take
		// back and a review state to reset. The state the approval left is
		// logged rather than held, since it is GitLab's to record; what the
		// re-request leaves is what the action promises.
		approved := harness.Do[mergerequests.ApproveOutput](s, actionMergeRequestApprove, params)
		approvedState, _ := reviewerState(harness.Do[mergerequests.ReviewersOutput](s, actionMergeRequestReviewers, params).Reviewers, reviewer)
		e.T.Logf("after approving (%d approval(s)), user %d reviews in state %q", approved.ApprovedBy, reviewer, approvedState)

		rerequested := harness.Do[toolutil.VoidOutput](s, actionMergeRequestReRequestReview,
			withParams(params, map[string]any{"user_id": reviewer}))
		if rerequested.Status != "success" {
			e.T.Errorf("the re-request answered %+v, want status success", rerequested)
		}
		state, ok := reviewerState(harness.Do[mergerequests.ReviewersOutput](s, actionMergeRequestReviewers, params).Reviewers, reviewer)
		if !ok || state != "unreviewed" {
			e.T.Errorf("after the re-request, user %d is listed %t in state %q, want listed in state unreviewed", reviewer, ok, state)
		}
	})
}

// reviewerState returns the review state the listing gives a user, and
// whether the listing holds the user at all.
func reviewerState(reviewers []mergerequests.ReviewerOutput, id int64) (string, bool) {
	for _, r := range reviewers {
		if r.ID == id {
			return r.Review, true
		}
	}
	return "", false
}

// closedIssueListed reports whether a closes-issues answer holds the issue.
func closedIssueListed(listed []issues.BasicOutput, iid int64) bool {
	for _, issue := range listed {
		if issue.IID == iid {
			return true
		}
	}
	return false
}

// reviewerIDs lists the user IDs of a reviewers listing.
// basicUserIDs reads the identifiers out of the user objects a merge request
// carries, which is a different type from the one the reviewers listing
// answers with: the request embeds the shared basic-user shape and the listing
// has a reviewer shape of its own.
func basicUserIDs(users []*toolutil.BasicUserOutput) []int64 {
	ids := make([]int64, 0, len(users))
	for _, user := range users {
		if user != nil {
			ids = append(ids, user.ID)
		}
	}
	return ids
}

func reviewerIDs(reviewers []mergerequests.ReviewerOutput) []int64 {
	ids := make([]int64, 0, len(reviewers))
	for _, reviewer := range reviewers {
		ids = append(ids, reviewer.ID)
	}
	return ids
}
