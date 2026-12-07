// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package secretsmanager implements the MCP tools that create an access token
// for a project's or a group's GitLab Secrets Manager.
//
// Two handlers wrap the endpoints ee/lib/api/secrets_management/access_tokens.rb
// mounts, which client-go does not model:
//
//   - CreateProjectAccessToken: POST /api/v4/projects/:id/secrets_manager/access_token
//   - CreateGroupToken: POST /api/v4/groups/:id/secrets_manager/access_token
//
// GitLab answers with a short-lived JWT for the project's OpenBao instance,
// shaped as an external-secrets.io Vault provider: the server, namespace, KV
// mount and secrets path, and the JWT auth mount, role and token. The token
// is a credential: it is returned once to the caller who asked for it and
// is never logged.
//
// The Secrets Manager is a beta behind the secrets_manager_api_access
// feature flag and needs a provisioned OpenBao, so an instance without either
// answers 404. Both actions are gated at Premium and publish one output,
// AccessTokenOutput, under one name, secrets_manager_token_create: the
// project's belongs to the gitlab_project group and the group twin to the
// gitlab_group group, since two actions are not a catalog group of their own.
package secretsmanager
