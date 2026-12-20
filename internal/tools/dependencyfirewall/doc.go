// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package dependencyfirewall implements the MCP tools for GitLab's Dependency
// Firewall API.
//
// One handler wraps each endpoint:
//
//   - EvaluatePackage: POST /api/v4/projects/:id/dependency_firewall/evaluate
//   - GetEnablement: GET /api/v4/projects/:id/dependency_firewall/enablement
//   - EvaluateCache: POST /api/v4/projects/:id/dependency_firewall/evaluate_cache
//
// The first evaluates one package coordinate (ecosystem, name, version)
// against the project's Dependency Firewall policies and answers with an
// outcome of allowed, warned or blocked, plus the policy that produced a
// warned or blocked outcome. The last does so for up to a thousand packages a
// CI/CD job restored from its cache, and is a route GitLab 19.7 serves behind
// a feature flag of its own and leaves out of its documentation.
//
// Tier and availability, both taken from the API page rather than inferred:
// "Tier: Premium, Ultimate", so the actions are gated at premium, and they are
// served on GitLab.com and on a self-managed instance. The API came with
// GitLab 19.4 behind the `dependency_firewall_phase1` feature flag, which
// GitLab 19.6 replaced with `dependency_firewall_access`, disabled by default.
// An instance that does not have the flag enabled answers 404 for
// every project, which is indistinguishable from a project the token cannot
// see, so [EvaluatePackage] turns a 404 into an informational result naming
// the flag instead of a bare error. That is the shape internal/tools/orbit
// already uses for a Knowledge Graph GitLab.com does not serve to the token.
//
// Reference: https://docs.gitlab.com/api/dependency_firewall/
package dependencyfirewall
