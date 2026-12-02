// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package cicatalog implements MCP tools for GitLab CI/CD catalog resources.
//
// The package wraps the GitLab CI/CD catalog API:
//
//   - https://docs.gitlab.com/api/ci_catalog/
//
// The two reads go through GraphQL. The publish of a release as a catalog
// version goes through POST /projects/:id/catalog/publish, a REST route GitLab
// mounts for the CLI tools that publish from a release job and keeps out of
// its API documentation; the fine-grained token pages list it.
package cicatalog
