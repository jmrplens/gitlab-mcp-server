// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package secretsmanager implements the MCP tool that creates an access token
// for a project's GitLab Secrets Manager.
//
// One handler wraps the endpoint ee/lib/api/secrets_management/access_tokens.rb
// mounts, which client-go does not model:
//
//   - CreateProjectAccessToken: POST /api/v4/projects/:id/secrets_manager/access_token
//
// GitLab answers with a short-lived JWT for the project's OpenBao instance,
// shaped as an external-secrets.io Vault provider: the server, namespace, KV
// mount and secrets path, and the JWT auth mount, role and token. The token
// is a credential: it is returned once to the caller who asked for it and
// is never logged.
//
// The Secrets Manager is a beta behind the secrets_manager_api_access
// feature flag and needs a provisioned OpenBao, so an instance without either
// answers 404. The action is gated at Premium, and it belongs to the
// gitlab_project group: one action is not a catalog group of its own. The
// group twin, POST /groups/:id/secrets_manager/access_token, belongs in this
// package when it is implemented.
package secretsmanager
