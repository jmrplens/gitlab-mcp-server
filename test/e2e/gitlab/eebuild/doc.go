// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package eebuild holds the end-to-end tests of what only an Enterprise
// Edition build of GitLab has and holds behind no license: the routes and
// params of its ee/ code that check none (ADR-0028).
//
// They are Free, so the ee package, which needs a license, would say too much
// of them, and Community Edition does not have them, so the common package
// would run them where they do not exist. The package runs on any Enterprise
// Edition instance: without a license through make test-e2e-ee-free, which is
// the case it exists for, and with one beside the ee package through make
// test-e2e-ee. How Community Edition answers for the same actions is in the ce
// package.
//
// The tests carry the e2e build tag; this file is what a plain build sees of
// the package.
package eebuild
