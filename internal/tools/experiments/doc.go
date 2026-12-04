// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package experiments implements the actions of GitLab's experiments API
// (ee/lib/api/experiments.rb): the experiments an instance defines with their
// rollout state, and the variant one context of an experiment is assigned,
// read, forced or cleared, and an experiment's cached assignments dropped.
//
// GitLab answers every route with 403 to anyone who is not a GitLab team
// member, a member of the gitlab-com group on GitLab.com, so only GitLab's
// own staff can use them. client-go models none of the routes, so every
// request is built here through NewRequest.
package experiments
