// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package ce holds the end-to-end tests that only hold on a GitLab with no
// license.
//
// It is deliberately small. Almost every Free action behaves the same under
// a license, and those tests live in the common package so both runtimes run
// them. What belongs here is a fact that a license changes: a license read
// that finds none, a listing that gains a group. The package runs on a
// Community Edition image and on an Enterprise Edition image left unlicensed
// (make test-e2e-ce, make test-e2e-ee-free), and a scenario whose answer the
// build decides holds each to its own (build_test.go). What only the Enterprise
// Edition build does belongs to the eebuild package.
//
// The tests carry the e2e build tag; this file is what a plain build sees of
// the package.
package ce
