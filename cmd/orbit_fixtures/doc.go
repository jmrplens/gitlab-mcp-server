// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command orbit_fixtures provisions the Orbit live test fixtures on a GitLab
// group and waits for the Orbit indexer to reach them. It is the Go port of
// scripts/setup-orbit-fixtures.sh and of the indexer wait the make target
// orbit-wait-indexer ran in shell and Python (issue 1114, item 7), and it sits
// beside cmd/gen_orbit_record, which records what Orbit answers over the same
// fixtures.
//
// setup creates the kg-fixtures and security-fixtures projects under the
// fixture namespace from test/fixtures/orbit, and with -mirror-cli a mirror
// of gitlab-org/cli, and reconciles what already exists: every fixture file
// git tracks that a project lacks is added in one commit, with the bytes
// committed at HEAD, and each project is given the configured visibility. It
// creates the labels, milestone, issues and environments of kg-fixtures that
// are missing, and makes sure the fixture merge request from
// feature/restock-helper is merged: an open one is merged once GitLab has
// checked it, a closed one is reopened while its branch is there and opened
// again when it is gone, with none at all one is opened from the branch, a
// branch a failed run left being opened as it is, and a merge GitLab refuses
// or answers unmerged stops the run (issue 1428). A non-public visibility is
// refused under jmrp-oss and under gitlab-community, where the fixtures live
// public, before anything is sent and again on the group GitLab resolves the
// namespace to.
//
// setup also runs as a Developer on projects somebody else created (issue
// 2019): a project holding GitLab's README alone has it replaced by the
// fixture's in the commit of the fixture tree, an empty repository is given
// that tree as the first commit of main, and a visibility the project already
// holds is not set. A step GitLab refuses the token for lack of permission (a
// 401 or 403, or the 400 it answers a project creation in a namespace the
// account may not create in) does not stop the run: the step is named with
// its project and the permission it takes, the steps that depend on it are
// not attempted, the rest goes on, and the run ends listing every step left
// undone, with exit code 3, or 0 under -allow-refused. Any other failure
// stops the run as before.
//
// wait-indexer reads the Orbit indexing state of the fixture namespace through
// GitLab's GraphQL API every 15 seconds until it is READY with no project left
// out and at least the two fixture projects indexed, or until the timeout
// allows no further read, and then proceeds with a warning, as the live suite
// skips what it cannot ask.
//
// Both read GITLAB_COM_TOKEN, ORBIT_FIXTURES_NAMESPACE
// (gitlab-community/community-projects/jmrp by default) and
// ORBIT_FIXTURES_GITLAB_URL (https://gitlab.com by default);
// setup also reads ORBIT_FIXTURES_VISIBILITY (public by default) and
// ORBIT_FIXTURES_MERGE_POLL_SECONDS, the seconds between two reads of the
// fixture merge request while GitLab checks it (2 by default, a fraction
// allowed), and wait-indexer ORBIT_FIXTURES_INDEXER_TIMEOUT, in seconds (600
// by default).
// setup also mirrors gitlab-org/cli when ORBIT_FIXTURES_MIRROR is true, as
// -mirror-cli asks.
//
// Every setting is read from the environment and then from .env in the
// working directory, which is the repository root the make targets run in, so
// a value the make command line or the environment gives wins over the file,
// and each target is one command line that runs from any shell (issue 2040).
// check-token says whether GITLAB_COM_TOKEN is set, which make
// orbit-ensure-token runs first, and exec runs another command with the token
// and the namespace in its environment, which is how make orbit-run-live-tests
// hands them to go test and make orbit-graphql-documents-live, with
// -gitlab-com, hands GitLab.com and the token to the live GraphQL check as
// GITLAB_URL and GITLAB_TOKEN.
//
// Usage:
//
//	go run ./cmd/orbit_fixtures/ setup [-mirror-cli] [-skip-mirror] [-allow-refused] [-root dir]
//	go run ./cmd/orbit_fixtures/ wait-indexer
//	go run ./cmd/orbit_fixtures/ check-token
//	go run ./cmd/orbit_fixtures/ exec [-gitlab-com] [--] command [argument ...]
//
// -root names the repository root that holds test/fixtures/orbit, the
// working directory by default.
package main
