// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// merge_train_test.go drives the merge train builder against the stub: a
// group project with both switches kept, a branch carrying one commit, and a
// merge request from it, which is everything a train needs to be joined.

package fixture

import (
	"net/http"
	"testing"
)

// scriptMergeTrain answers what the merge train builder asks for, with the
// project's merge switches answered as fields.
func scriptMergeTrain(stub *stubGitLab, fields map[string]any) {
	stub.addGroup(30, "mergetrain", "mergetrain-run")
	stub.addProjectWith(31, "mergetrain", "mergetrain-run/mergetrain", fields)
	stub.answers(http.MethodPost, "/api/v4/groups", stubCreated(map[string]any{
		"id": 30, "name": "mergetrain", "full_path": "mergetrain-run",
	}))
	stub.answers(http.MethodPost, "/api/v4/projects", stubCreated(map[string]any{
		"id": 31, "name": "mergetrain", "path_with_namespace": "mergetrain-run/mergetrain", "default_branch": "main",
		"namespace": map[string]any{"id": 30},
	}))
	stub.answers(http.MethodPost, "/api/v4/projects/31/repository/branches", stubCreated(map[string]any{
		"name": "train", "commit": map[string]any{"id": "base-sha"},
	}))
	stub.answers(http.MethodPost, "/api/v4/projects/31/repository/commits", stubCreated(map[string]any{
		"id": "train-sha", "short_id": "train-sh",
	}))
	stub.answers(http.MethodPost, "/api/v4/projects/31/merge_requests", stubCreated(map[string]any{
		"iid": 1, "id": 100, "source_branch": "train", "target_branch": "main", "title": "merge train fixture",
	}))
	stub.configure(func() { stub.mergeStatuses = []string{"mergeable"} })
}

// TestNewMergeTrain_SwitchesKept_ReturnsTheProjectAndItsMergeRequest checks
// the builder end to end: the project made in a group of its own, the branch
// cut from its default branch with the fixture file on it, and the merge
// request from that branch, in that order.
func TestNewMergeTrain_SwitchesKept_ReturnsTheProjectAndItsMergeRequest(t *testing.T) {
	stub, e := detachedStub(t)
	scriptMergeTrain(stub, map[string]any{"merge_pipelines_enabled": true, "merge_trains_enabled": true})

	got := NewMergeTrain(e)

	if got.Project.ID != 31 || got.Project.NamespaceID != 30 || got.MergeRequest.IID != 1 || got.MergeRequest.Status != "mergeable" {
		t.Errorf("NewMergeTrain() = %+v, want project 31 in group 30 with merge request !1 mergeable", got)
	}
	requireSent(t, stub,
		"POST /api/v4/groups",
		"POST /api/v4/projects",
		"POST /api/v4/projects/31/repository/branches",
		"POST /api/v4/projects/31/repository/commits",
		"POST /api/v4/projects/31/merge_requests")
	if namespace := stub.recordedRequests()[1].Body["namespace_id"]; namespace != float64(30) {
		t.Errorf("the project was made in namespace %v, want the train's own group 30", namespace)
	}
}
