// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
)

// oauthDeclaration is a REST route GitLab answers only for a personal access
// token (or a job token), refusing an OAuth access token whatever scopes it
// carries, with the source lines that refuse it.
type oauthDeclaration struct {
	// Route is the route as the table names its operation
	// ("DELETE /personal_access_tokens/self").
	Route  string
	Reason string
}

// oauthRefusedRoutes are the routes of the table GitLab 19.5.0 refuses to an
// OAuth access token, from a sweep of its API for every check of the calling
// token's type. The generator marks each one's operation
// ([finegrained.Operation.OAuthRefused]), the server withholds an action every
// way of which sends one from a session it knows to be authenticated by an
// OAuth token (issue 1238, register row AUT-009), and the tool reference names
// them on the action's token lines. An entry naming a route the table holds no
// operation for is a finding, so an entry cannot outlive the last action that
// sends its route.
var oauthRefusedRoutes = []oauthDeclaration{
	{
		Route:  "GET /personal_access_tokens/self",
		Reason: "lib/api/personal_access_tokens/self_information.rb:19-23 at v19.5.0-ee answers 400 to a token that is not a personal access token, for every route of the class",
	},
	{
		Route:  "GET /personal_access_tokens/self/associations",
		Reason: "lib/api/personal_access_tokens/self_information.rb:19-23 at v19.5.0-ee answers 400 to a token that is not a personal access token, for every route of the class; access.token_personal_self_associations sends it (issue 1613)",
	},
	{
		Route:  "DELETE /personal_access_tokens/self",
		Reason: "lib/api/personal_access_tokens/self_information.rb:19-23 at v19.5.0-ee answers 400 to a token that is not a personal access token, for every route of the class",
	},
	{
		Route:  "POST /personal_access_tokens/self/rotate",
		Reason: "lib/api/personal_access_tokens/self_rotation.rb:40 at v19.5.0-ee answers 405 to a token that is not a personal access token",
	},
	{
		Route:  "POST /groups/:id/access_tokens/self/rotate",
		Reason: "lib/api/resource_access_tokens/self_rotation.rb:43-44 at v19.5.0-ee answers 405 to a token that is not a personal access token, or not a bot's",
	},
	{
		Route:  "POST /projects/:id/access_tokens/self/rotate",
		Reason: "lib/api/resource_access_tokens/self_rotation.rb:43-44 at v19.5.0-ee answers 405 to a token that is not a personal access token, or not a bot's",
	},
	{
		Route:  "GET /projects/:id/packages/ml_models/:model_version_id/files/(*path/):file_name",
		Reason: "lib/api/ml_model_packages.rb:33-36 at v19.5.0-ee authenticates the class with a personal access token or a job token sent as the Bearer token and no other, so an OAuth access token is answered 401",
	},

	// The package registry routes R-ROUTE's fifth wave reached (issues 1615
	// and 1616) that read a token only where a package manager sends one.
	{
		Route:  "GET /projects/:id/packages/helm/:channel/charts/:file_name.tgz",
		Reason: "lib/api/helm_packages.rb:39-42 at v19.5.0-ee authenticates the class with a personal access token, a deploy token or a job token sent through HTTP Basic and no other; " + reasonAuthenticateWith,
	},
	{
		Route:  "GET /projects/:id/packages/rubygems/gems/:file_name",
		Reason: "lib/api/rubygem_packages.rb:34-37 at v19.5.0-ee authenticates the class with a personal access token, a deploy token or a job token sent as the bare Authorization header or through HTTP Basic and no other; " + reasonAuthenticateWith,
	},
	{
		Route:  "GET /projects/:id/packages/nuget/download/*package_name/*package_version/*package_filename",
		Reason: "lib/api/nuget_project_packages.rb:221-227 at v19.5.0-ee authenticates the private NuGet routes with a personal access token, a deploy token or a job token sent through HTTP Basic with its owner's username and no other; " + reasonAuthenticateWith,
	},
	{
		Route:  "GET /projects/:id/packages/rpm/*package_file_id/*file_name",
		Reason: "lib/api/rpm_project_packages.rb:19-22 at v19.5.0-ee authenticates the class with a personal access token, a deploy token or a job token sent through HTTP Basic with its owner's username and no other; " + reasonAuthenticateWith,
	},
	{
		Route:  "GET /projects/:id/packages/debian/pool/:distribution/:letter/:package_name/:package_version/:file_name",
		Reason: "lib/api/concerns/packages/debian_package_endpoints.rb:87-90 at v19.5.0-ee, which lib/api/debian_project_packages.rb includes, authenticates the routes with a personal access token, a deploy token or a job token sent through HTTP Basic with its owner's username and no other; " + reasonAuthenticateWith,
	},
	{
		Route:  "GET /groups/:id/-/packages/debian/pool/:distribution/:project_id/:letter/:package_name/:package_version/:file_name",
		Reason: "lib/api/concerns/packages/debian_package_endpoints.rb:87-90 at v19.5.0-ee, which lib/api/debian_group_packages.rb includes, authenticates the routes with a personal access token, a deploy token or a job token sent through HTTP Basic with its owner's username and no other; " + reasonAuthenticateWith,
	},
	{
		Route:  "GET /projects/:id/packages/terraform/modules/:module_name/:module_system",
		Reason: "lib/api/terraform/modules/v1/project_packages.rb:77-83 at v19.5.0-ee authenticates the module downloads with a personal access token, a deploy token or a job token sent through HTTP Basic with its owner's username and no other; " + reasonAuthenticateWith,
	},
	{
		Route:  "GET /projects/:id/packages/terraform/modules/:module_name/:module_system/*module_version",
		Reason: "lib/api/terraform/modules/v1/project_packages.rb:77-83 at v19.5.0-ee authenticates the module downloads, this version's among them, with a personal access token, a deploy token or a job token sent through HTTP Basic with its owner's username and no other; " + reasonAuthenticateWith,
	},
	{
		Route:  "GET /packages/terraform/modules/v1/:module_namespace/:module_name/:module_system/*module_version/download",
		Reason: "lib/api/terraform/modules/v1/namespace_packages.rb:103-106 at v19.6.1-ee authenticates the namespace module routes, the version's download location among them, with a personal access token, a deploy token or a job token sent as the Bearer token and no other; " + reasonAuthenticateWith,
	},
	{
		Route: "GET /packages/terraform/modules/v1/:module_namespace/:module_name/:module_system/*module_version/file",
		Reason: "lib/api/terraform/modules/v1/namespace_packages.rb:225-228 at v19.6.1-ee authenticates the archive download with the JWT the download location writes into its token parameter, minted from a personal access token, a deploy token or a job token alone, so an OAuth session, whose location request is refused, has no token to send it; " +
			reasonAuthenticateWith,
	},
	{Route: "GET /projects/:id/packages/conan/v1/files/:package_name/:package_version/:package_username/:package_channel/:recipe_revision/export/:file_name", Reason: reasonConan},
	{Route: "GET /projects/:id/packages/conan/v1/files/:package_name/:package_version/:package_username/:package_channel/:recipe_revision/package/:conan_package_reference/:package_revision/:file_name", Reason: reasonConan},
	{Route: "GET /packages/conan/v1/files/:package_name/:package_version/:package_username/:package_channel/:recipe_revision/export/:file_name", Reason: reasonConan},
	{Route: "GET /packages/conan/v1/files/:package_name/:package_version/:package_username/:package_channel/:recipe_revision/package/:conan_package_reference/:package_revision/:file_name", Reason: reasonConan},
	{Route: "GET /projects/:id/packages/conan/v2/conans/:package_name/:package_version/:package_username/:package_channel/revisions/:recipe_revision/files/:file_name", Reason: reasonConan},
	{Route: "GET /projects/:id/packages/conan/v2/conans/:package_name/:package_version/:package_username/:package_channel/revisions/:recipe_revision/packages/:conan_package_reference/revisions/:package_revision/files/:file_name", Reason: reasonConan},
	{Route: "GET /projects/:id/debian_distributions", Reason: reasonDebianDistributions},
	{Route: "POST /projects/:id/debian_distributions", Reason: reasonDebianDistributions},
	{Route: "GET /projects/:id/debian_distributions/:codename", Reason: reasonDebianDistributions},
	{Route: "PUT /projects/:id/debian_distributions/:codename", Reason: reasonDebianDistributions},
	{Route: "DELETE /projects/:id/debian_distributions/:codename", Reason: reasonDebianDistributions},
	{Route: "GET /projects/:id/debian_distributions/:codename/key.asc", Reason: reasonDebianDistributions},
	{Route: "GET /groups/:id/-/debian_distributions", Reason: reasonDebianDistributions},
	{Route: "POST /groups/:id/-/debian_distributions", Reason: reasonDebianDistributions},
	{Route: "GET /groups/:id/-/debian_distributions/:codename", Reason: reasonDebianDistributions},
	{Route: "PUT /groups/:id/-/debian_distributions/:codename", Reason: reasonDebianDistributions},
	{Route: "DELETE /groups/:id/-/debian_distributions/:codename", Reason: reasonDebianDistributions},
	{Route: "GET /groups/:id/-/debian_distributions/:codename/key.asc", Reason: reasonDebianDistributions},
}

// The reasons several declarations share.
const (
	// reasonAuthenticateWith is why a class that declares authenticate_with
	// without oauth_token reads no OAuth access token: lib/api/api_guard.rb's
	// find_user_from_sources reads only the sources the declaration names
	// (and the session cookie) once a class declares one, never the Bearer
	// token, and resolves what it finds there only as the types named.
	reasonAuthenticateWith = "lib/api/api_guard.rb:72-84 at v19.5.0-ee reads no Bearer token once a class declares authenticate_with, and lib/gitlab/api_authentication/token_resolver.rb resolves the password the route reads only as the token types named, so an OAuth access token, sent either way, authenticates nothing and the request is answered as an anonymous one: 401 wherever the package is not public"
	// reasonConan is why the Conan file downloads read no OAuth access
	// token.
	reasonConan = "lib/api/helpers/packages/conan/api_helpers.rb:256-272 at v19.5.0-ee reads a personal access token from a Conan JWT or the HTTP Basic password alone, and :294 overrides find_oauth_access_token to find none, so the OAuth access token an OAuth session sends as the Bearer token is not read and the request is answered as an anonymous one: 401 wherever the package is not public"
	// reasonDebianDistributions is why the Debian distribution routes read
	// no OAuth access token.
	reasonDebianDistributions = "lib/api/concerns/packages/debian_distribution_endpoints.rb:58-62 at v19.5.0-ee authenticates the project and group distribution routes with a personal access token sent as PRIVATE-TOKEN, a deploy token or a job token and no other, and lib/api/api_guard.rb:72-84 reads no Bearer token once a class declares authenticate_with, so the OAuth access token an OAuth session sends is not read: a write is answered 401, and a read is answered as an anonymous one"
)

// markOAuthRefused sets [finegrained.Operation.OAuthRefused] on the table's
// operation for each declared route, and returns a finding for each
// declaration whose route the table holds no operation for: the table holds a
// route only while some action sends it.
func markOAuthRefused(table *finegrained.Table, declarations []oauthDeclaration) []string {
	index := make(map[string]int, len(table.Operations))
	for i, op := range table.Operations {
		index[op.Name] = i
	}
	var findings []string
	for _, declaration := range declarations {
		i, held := index[declaration.Route]
		if !held {
			findings = append(findings, fmt.Sprintf("the OAuth refusal declared for %s names no operation of the table; remove it, or derive the action that sends it", declaration.Route))
			continue
		}
		table.Operations[i].OAuthRefused = true
	}
	return findings
}
