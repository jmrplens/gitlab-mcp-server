// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package aicatalog implements the admin action of GitLab's AI catalog
// administration API (ee/lib/api/admin/ai/catalog.rb): seeding the catalog
// with the external agents GitLab manages, an experiment the EE codebase
// mounts for administrators.
//
// client-go models no route of it, so the request is built here through
// NewRequest.
package aicatalog
