// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// kgPath is the path of the fixture project the merge request lives in, under
// the namespace.
const kgPath = "kg-fixtures"

// mergeRequest is what a run reads of a merge request.
type mergeRequest struct {
	IID                 int64  `json:"iid"`
	State               string `json:"state"`
	DetailedMergeStatus string `json:"detailed_merge_status"`
	SourceProjectID     int64  `json:"source_project_id"`
	TargetProjectID     int64  `json:"target_project_id"`
	TargetBranch        string `json:"target_branch"`
}

// fromFixture reports whether the merge request comes from the project kgID
// itself and targets its main, the only kind a run may take for the
// fixture's: the project is public, so anyone can fork it and open one from a
// branch of the fixture branch's name.
func (r mergeRequest) fromFixture(kgID int64) bool {
	return r.SourceProjectID == kgID && r.TargetProjectID == kgID && r.TargetBranch == "main"
}

// stillChecking are the detailed_merge_status values GitLab answers while it
// has not finished deciding whether the merge request can be merged.
var stillChecking = map[string]bool{"unchecked": true, "checking": true, "preparing": true, "approvals_syncing": true}

// mrSourceFile is the fixture file the fixture merge request changes, as the
// repository spells its path.
const mrSourceFile = "src/acme/orders/fulfillment.py"

// seedStock is the helper the fixture merge request adds to the fulfillment
// module, in front of reserve_stock: a deterministic diff. It is one literal,
// as the milestone title is, so no operator joins constant parts that a
// mutation run would mutate and no test could reach.
const seedStock = "\n\ndef seed_stock(sku: str, quantity: int) -> None:\n    \"\"\"Add `quantity` units of `sku` to the in-memory stock register.\"\"\"\n    _STOCK[sku] = _STOCK.get(sku, 0) + quantity\n\n"

// fixtureMergeRequest makes sure kg-fixtures holds the squash-merged merge
// request from the fixture branch (issue 1428). The merge requests from the
// branch decide what is left to do: one merged is the fixture, one open is
// merged, and one closed without being merged is reopened and merged while
// its branch is there, or replaced by a new one when the branch is gone. With
// none at all, one is opened from the branch, pushed first unless a run that
// failed after pushing it left it there. A step GitLab refuses the token for
// lack of permission (a read, the push of the branch, the opening, the reopen
// or the merge into a protected main) is returned as a [refusal], which the
// run records as undone before it goes on to security-fixtures.
func (p *provisioner) fixtureMergeRequest(ctx context.Context) error {
	fmt.Fprintf(p.out, "    → squash-merged MR (%s → main)\n", mrBranch)
	requests, err := p.branchMergeRequests(ctx)
	if err != nil {
		return err
	}
	state, iid := pickMergeRequest(requests, p.kgID)
	switch state {
	case "merged":
		fmt.Fprintf(p.out, "    ✓ MR !%d is merged\n", iid)
		return nil
	case "opened":
		return p.merge(ctx, iid)
	case "closed":
		return p.repairClosed(ctx, iid)
	}
	// A run that pushed the branch and then failed to open its merge request
	// leaves the branch behind. A new commit pushed over it is not a
	// fast-forward and GitLab refuses it, so the merge request is opened from
	// the branch as it is.
	exists, err := p.branchExists(ctx)
	if err != nil {
		return err
	}
	if exists {
		fmt.Fprintf(p.out, "    → branch %s is there without a merge request: opening one from it\n", mrBranch)
	}
	return p.openAndMerge(ctx, !exists)
}

// branchMergeRequests is every merge request from the fixture branch, in any
// state, read a hundred at a time over every page: GitLab answers twenty
// unless asked for more, and merge requests from forks can push the fixture's
// own off the first page, so a choice made from it alone would open and merge
// another one. A page GitLab does not answer with a list stops the run, and so
// does a list that runs past maxListPages full pages.
func (p *provisioner) branchMergeRequests(ctx context.Context) ([]mergeRequest, error) {
	var requests []mergeRequest
	for index := range maxListPages {
		listed := p.api.do(ctx, "GET", fmt.Sprintf("/projects/%d/merge_requests?source_branch=%s&state=all&per_page=100&page=%d", p.kgID, mrBranch, index+1), nil)
		if refused := p.refusedFor(listed, kgPath, "read the merge requests from "+mrBranch, "read access to its merge requests"); refused != nil {
			return nil, refused
		}
		var page []mergeRequest
		if listed.status != 200 || !listed.decode(&page) || page == nil {
			return nil, fmt.Errorf("    ✗ cannot list the merge requests from %s (HTTP %d): %s", mrBranch, listed.status, listed)
		}
		requests = append(requests, page...)
		if len(page) < 100 {
			return requests, nil
		}
	}
	return nil, fmt.Errorf("    ✗ the merge requests from %s run past %d pages", mrBranch, maxListPages)
}

// branchExists reports whether the fixture branch is on GitLab, and fails
// when GitLab answers neither that it is nor that it is not.
func (p *provisioner) branchExists(ctx context.Context) (bool, error) {
	branch := p.api.do(ctx, "GET", fmt.Sprintf("/projects/%d/repository/branches/%s", p.kgID, mrBranchEnc), nil)
	if refused := p.refusedFor(branch, kgPath, "read the branch "+mrBranch, "read access to its repository"); refused != nil {
		return false, refused
	}
	switch branch.status {
	case 200:
		return true, nil
	case 404:
		return false, nil
	}
	return false, fmt.Errorf("    ✗ cannot tell whether branch %s exists (HTTP %d): %s", mrBranch, branch.status, branch)
}

// openAndMerge opens the fixture merge request, pushing its branch first when
// push says the branch is not there, and merges it. The branch is made from
// main, and changes [mrSourceFile], so when main lacks that file because
// GitLab refused its commit the push is not attempted, and neither is what
// follows it; a refused commit of other files, a LICENSE alone, does not
// stand in its way.
func (p *provisioner) openAndMerge(ctx context.Context, push bool) error {
	if push && p.lacksFiles[kgPath][mrSourceFile] {
		p.skipDependent(kgPath, "push the branch "+mrBranch+" and open and merge the fixture merge request",
			"the branch changes a fixture file main lacks, whose commit GitLab refused")
		return nil
	}
	iid, err := p.openMergeRequest(ctx, push)
	if err != nil {
		return err
	}
	return p.merge(ctx, iid)
}

// pickMergeRequest picks the merge request that decides the run among those
// from kg-fixtures (kgID) itself into main: a merged one before an open one
// before a closed one, the newest of a state, and "" when the branch has none
// in any of the three. One from anywhere else is passed over, since the list
// filters by branch name alone and what is picked is merged with the
// operator's token.
func pickMergeRequest(requests []mergeRequest, kgID int64) (state string, iid int64) {
	for _, candidate := range []string{"merged", "opened", "closed"} {
		for _, request := range requests {
			if request.State == candidate && request.fromFixture(kgID) {
				iid = max(iid, request.IID)
			}
		}
		if iid > 0 {
			return candidate, iid
		}
	}
	return "", 0
}

// repairClosed reopens and merges a closed merge request whose branch is
// still there, and opens and merges a new one when the branch is gone.
func (p *provisioner) repairClosed(ctx context.Context, iid int64) error {
	exists, err := p.branchExists(ctx)
	if err != nil {
		return err
	}
	if !exists {
		fmt.Fprintf(p.out, "    → MR !%d was closed and its branch is gone: opening a new one\n", iid)
		return p.openAndMerge(ctx, true)
	}
	reopened := p.api.do(ctx, "PUT", fmt.Sprintf("/projects/%d/merge_requests/%d", p.kgID, iid), map[string]string{"state_event": "reopen"})
	if refused := p.refusedFor(reopened, kgPath, fmt.Sprintf("reopen MR !%d", iid), "the Developer role or above in it, or being the merge request's author"); refused != nil {
		return refused
	}
	var request mergeRequest
	if !reopened.ok() || !reopened.decode(&request) || request.State != "opened" {
		return fmt.Errorf("    ✗ could not reopen MR !%d (HTTP %d): %s", iid, reopened.status, reopened)
	}
	fmt.Fprintf(p.out, "    ✓ MR !%d reopened\n", iid)
	return p.merge(ctx, iid)
}

// merge squash-merges the merge request once GitLab has checked it, and fails
// unless GitLab answers the merge with the merge request merged.
func (p *provisioner) merge(ctx context.Context, iid int64) error {
	if err := p.waitForMergeability(ctx, iid); err != nil {
		return err
	}
	merged := p.api.do(ctx, "PUT", fmt.Sprintf("/projects/%d/merge_requests/%d/merge", p.kgID, iid), map[string]any{
		"squash":                      true,
		"should_remove_source_branch": true,
		"squash_commit_message":       mrTitle,
	})
	if refused := p.refusedFor(merged, kgPath, fmt.Sprintf("merge MR !%d into main", iid),
		"a role the protection of main lists under Allowed to merge: ask a Maintainer to let Developers merge into main, or to merge MR !"+strconv.FormatInt(iid, 10)); refused != nil {
		return refused
	}
	if !merged.ok() {
		return fmt.Errorf("    ✗ GitLab refused to merge MR !%d (HTTP %d): %s", iid, merged.status, merged)
	}
	var request mergeRequest
	merged.decode(&request)
	if request.State != "merged" {
		return fmt.Errorf("    ✗ MR !%d is %s after the merge, not merged: %s", iid, firstNonEmpty(request.State, "in no state"), merged)
	}
	fmt.Fprintf(p.out, "    ✓ MR !%d merged\n", iid)
	return nil
}

// waitForMergeability reads the merge request until detailed_merge_status
// says GitLab has finished checking it, at most mergePolls times, since
// GitLab decides asynchronously after a merge request is opened or reopened
// and refuses a merge asked for before. A read that is not answered with one
// merge request object, null and a body that is not JSON included, stops the
// wait, since it says nothing of the check. A merge request without the
// field, from a GitLab older than it, leaves the merge itself to say whether
// it can be made.
func (p *provisioner) waitForMergeability(ctx context.Context, iid int64) error {
	status := ""
	for range p.mergePolls {
		got := p.api.do(ctx, "GET", fmt.Sprintf("/projects/%d/merge_requests/%d", p.kgID, iid), nil)
		if refused := p.refusedFor(got, kgPath, fmt.Sprintf("read MR !%d", iid), "read access to its merge requests"); refused != nil {
			return refused
		}
		var request *mergeRequest
		if got.status != 200 || !got.decode(&request) || request == nil {
			return fmt.Errorf("    ✗ cannot read MR !%d (HTTP %d): %s", iid, got.status, got)
		}
		status = request.DetailedMergeStatus
		if !stillChecking[status] {
			return nil
		}
		if err := p.sleep(ctx, p.mergeInterval); err != nil {
			return err
		}
	}
	return fmt.Errorf("    ✗ MR !%d was still being checked after %d reads (detailed_merge_status %s)", iid, p.mergePolls, status)
}

// openMergeRequest opens the merge request from the fixture branch and
// returns the new merge request's iid. With push, it first pushes the branch
// from main, with the seed_stock helper added to the fulfillment module.
func (p *provisioner) openMergeRequest(ctx context.Context, push bool) (int64, error) {
	if push {
		if err := p.pushMergeRequestBranch(ctx); err != nil {
			return 0, err
		}
	}
	opened := p.api.do(ctx, "POST", fmt.Sprintf("/projects/%d/merge_requests", p.kgID), map[string]any{
		"source_branch":        mrBranch,
		"target_branch":        "main",
		"title":                mrTitle,
		"description":          "Adds a `seed_stock(sku, quantity)` helper to the fulfillment module so test runs can populate the in-memory stock register without mocking.",
		"remove_source_branch": true,
		"squash":               true,
	})
	if refused := p.refusedFor(opened, kgPath, "open the fixture merge request", "the Developer role or above in it"); refused != nil {
		return 0, refused
	}
	var request mergeRequest
	if !opened.ok() || !opened.decode(&request) || request.IID <= 0 {
		return 0, fmt.Errorf("    ✗ could not open the fixture MR (HTTP %d): %s", opened.status, opened)
	}
	fmt.Fprintf(p.errOut, "    ✓ MR !%d opened\n", request.IID)
	return request.IID, nil
}

// pushMergeRequestBranch clones kg-fixtures into a temporary directory,
// commits the seed_stock helper on the fixture branch and pushes it. A clone
// or a push git reports GitLab refused for lack of permission is returned as
// a [refusal].
func (p *provisioner) pushMergeRequestBranch(ctx context.Context) error {
	work, err := os.MkdirTemp("", "orbit-fixture-mr-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	clone := filepath.Join(work, "repository")
	remote := p.gitlabURL + "/" + p.namespace + "/kg-fixtures.git"
	if cloneErr := p.gitSteps(ctx, work, [][]string{{"-c", p.authHeader(), "clone", gitQuiet, remote, clone}}); cloneErr != nil {
		return p.gitRefusedFor(cloneErr, kgPath, "clone the repository", "read access to its repository")
	}
	if branchErr := p.gitSteps(ctx, clone, [][]string{
		{"config", "--local", "http.extraHeader", "PRIVATE-TOKEN: " + p.token},
		{"checkout", "-q", "-b", mrBranch},
	}); branchErr != nil {
		return branchErr
	}
	if seedErr := insertSeedStock(filepath.Join(clone, filepath.FromSlash(mrSourceFile))); seedErr != nil {
		return seedErr
	}
	return p.gitRefusedFor(p.gitSteps(ctx, clone, [][]string{
		{"-c", "user.email=" + botEmail, "-c", "user.name=" + botName, "add", "-A"},
		{"-c", "user.email=" + botEmail, "-c", "user.name=" + botName, "commit", "-m", "feat(fulfillment): add seed_stock helper for fixture test runs", gitQuiet},
		{"push", gitQuiet, "-u", "origin", mrBranch},
	}), kgPath, "push the branch "+mrBranch, "the Developer role or above in it")
}

// insertSeedStock adds the seed_stock helper in front of reserve_stock in the
// fulfillment module at path, and fails when the module has no reserve_stock
// past its first byte to put it in front of.
func insertSeedStock(path string) error {
	source, err := os.ReadFile(path) //#nosec G304 -- the module of a clone this run made
	if err != nil {
		return err
	}
	text := string(source)
	at := strings.Index(text, "def reserve_stock")
	if at <= 0 {
		return errors.New("    ✗ the fulfillment module has no reserve_stock to add seed_stock in front of")
	}
	//#nosec G703 -- the module of a clone this run made in its own temporary directory
	return os.WriteFile(path, []byte(text[:at]+seedStock+text[at:]), 0o600)
}
