// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import "slices"

// resourceTokenScopes are Gitlab::Auth.resource_bot_scopes at GitLab
// 19.7.0-ee (lib/gitlab/auth.rb), on an instance that runs everything:
// read_registry and write_registry are among them only where the container
// registry is enabled, and the two virtual registry scopes only where the
// dependency proxy is. GitLab refuses with a 400 a scope its own
// configuration leaves out, so the set a schema publishes is the whole one
// rather than what one instance takes.
var resourceTokenScopes = []string{
	"api", "read_api",
	"read_repository", "write_repository",
	"read_registry", "write_registry",
	"read_virtual_registry", "write_virtual_registry",
	"create_runner", "manage_runner",
	"k8s_proxy", "self_rotate",
	"ai_features", "mcp", "mcp_orbit",
	"read_observability", "write_observability",
	"granular",
}

// ResourceAccessTokenScopes returns the scopes a project or group access
// token can be created with.
func ResourceAccessTokenScopes() []string {
	return slices.Clone(resourceTokenScopes)
}

// PersonalAccessTokenScopes returns the classic scopes a personal access
// token can be created with through the administrator and the service account
// routes (Gitlab::Auth.all_available_scopes): what a project or group token
// takes, read_user, and the three of ADMIN_SCOPES.
func PersonalAccessTokenScopes() []string {
	return slices.Concat(resourceTokenScopes, []string{"read_user", "sudo", "admin_mode", "read_service_ping"})
}
