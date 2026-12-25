// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package cicatalog

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The canonical catalog action IDs this package names to a model, in the one
// block both the discovery metadata below and the next-step hints in
// markdown.go read. They were two blocks until they disagreed: these specs are
// aggregated into the gitlab_ci_catalog group, so the domain is "ci_catalog"
// and the "cicatalog." the metadata spelled after the owner package resolved
// to nothing on every surface.
const (
	actionCatalogList          = "ci_catalog.list"
	actionCatalogGet           = "ci_catalog.get"
	actionCatalogPublish       = "ci_catalog.publish"
	actionBundledComponentList = "ci_catalog.bundled_component_list"
	actionBundledComponentGet  = "ci_catalog.bundled_component_get"
	actionBundledVersionGet    = "ci_catalog.bundled_version_get"
	actionTemplateLint         = "template.lint"
	actionReleaseCreate        = "release.create"
	actionReleaseGet           = "release.get"
)

// The individual tools of the bundled component reads.
const (
	toolBundledComponentList = "gitlab_ci_catalog_bundled_component_list"
	toolBundledComponentGet  = "gitlab_ci_catalog_bundled_component_get"
	toolBundledVersionGet    = "gitlab_ci_catalog_bundled_version_get"
)

// ActionSpecs returns canonical specs for CI/CD Catalog actions exposed as
// MCP tools. The two reads of the catalog are GraphQL-backed, and the publish
// and the three reads of the bundled components are REST. All are projected
// into the dynamic, meta, and individual surfaces by the action catalog
// (ADR-0004).
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_list_catalog_resources — browse published CI/CD component projects in the catalog.
		catalogSpec("list", toolutil.RouteAction(client, List), "gitlab_list_catalog_resources"),
		// gitlab_get_catalog_resource — fetch one catalog resource with its components, inputs, and versions.
		catalogSpec("get", toolutil.RouteAction(client, Get), "gitlab_get_catalog_resource"),
		// gitlab_ci_catalog_publish: publish an existing release as a catalog version.
		catalogPublishSpec("publish", toolutil.RouteAction(client, Publish), "gitlab_ci_catalog_publish"),
		// gitlab_ci_catalog_bundled_component_list: the bundled components of the GitLab-maintained resources.
		catalogBundledSpec("bundled_component_list", toolutil.RouteAction(client, BundledComponentList), toolBundledComponentList),
		// gitlab_ci_catalog_bundled_component_get: one bundled component with its content.
		catalogBundledSpec("bundled_component_get", toolutil.RouteAction(client, BundledComponentGet), toolBundledComponentGet),
		// gitlab_ci_catalog_bundled_version_get: the README and release date of one bundled version.
		catalogBundledSpec("bundled_version_get", toolutil.RouteAction(client, BundledVersionGet), toolBundledVersionGet),
	}
}

// catalogBundledSpec builds the [toolutil.ActionSpec] of a read of the
// bundled components, which is REST and so carries no graphql tag.
func catalogBundledSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := toolutil.ActionSpecOptions{
		Tags:           []string{"ci_catalog", "component", "bundled"},
		OpenWorld:      true,
		OwnerPackage:   "cicatalog",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	decorateCatalogMeta(&options, individualTool)
	return toolutil.NewReadActionSpec(name, route, options)
}

// catalogPublishSpec builds the [toolutil.ActionSpec] of the publish, a write
// that is not idempotent: GitLab publishes a release once, and up to 19.6, or
// with ci_release_cli_catalog_publish_option on, refuses the second call, so a
// retry of a call whose answer was lost can read as a failure rather than as
// the same outcome. The route is REST, so it carries no
// graphql tag, and the discovery metadata comes from [catalogActionMeta] as
// the reads' does.
func catalogPublishSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute cicatalog domain action.", Tags: []string{"ci_catalog", "component", "release"},
		RelatedActions: []string{actionCatalogGet, actionReleaseCreate},
		OpenWorld:      true,
		OwnerPackage:   "cicatalog",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	decorateCatalogMeta(&options, individualTool)
	return toolutil.NewCreateActionSpec(name, route, options)
}

// catalogSpec builds a read-only [toolutil.ActionSpec] for a CI/CD Catalog
// action and applies the per-tool, non-generic discovery metadata
// (action-specific Usage, distinctive natural-language Aliases, canonical
// RelatedActions, and a "Returns: … See also: …" individual-tool
// description) defined in [catalogActionMeta].
func catalogSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute cicatalog domain action.", Tags: []string{"ci_catalog", "component", "graphql"},
		RelatedActions: []string{actionTemplateLint, "pipeline.create", "project.get"},
		OpenWorld:      true,
		OwnerPackage:   "cicatalog",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	decorateCatalogMeta(&options, individualTool)
	return toolutil.NewReadActionSpec(name, route, options)
}

// decorateCatalogMeta overwrites the generic placeholder Usage, Aliases,
// RelatedActions, and individual-tool Description with the action-specific
// discovery metadata for the given individual tool. It is a no-op for tools
// not present in [catalogActionMeta].
func decorateCatalogMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	meta, ok := catalogActionMeta[individualTool]
	if !ok {
		return
	}
	applyCatalogMeta(options, meta)
}

// applyCatalogMeta copies across only the fields the entry actually carries,
// so an entry that sets some of them leaves the rest of the generic options
// standing rather than blanking them. It is separate from
// [decorateCatalogMeta] because that per-field rule is the whole contract of
// the entry type and is invisible through [catalogActionMeta], where every
// entry happens to be complete: a guard that drops out of the tree with no
// test failing is a guard nothing holds.
func applyCatalogMeta(options *toolutil.ActionSpecOptions, meta catalogActionMetaEntry) {
	if meta.usage != "" {
		options.Usage = meta.usage
	}
	if len(meta.aliases) > 0 {
		options.Aliases = append([]string(nil), meta.aliases...)
	}
	if len(meta.related) > 0 {
		options.RelatedActions = append([]string(nil), meta.related...)
	}
	if meta.description != "" {
		options.IndividualTool.Description = meta.description
	}
	if len(meta.overrides) > 0 {
		options.InputSchemaOverrides = append([]toolutil.InputSchemaOverride(nil), meta.overrides...)
	}
}

// catalogActionMetaEntry is the discovery metadata for one CI/CD Catalog action.
type catalogActionMetaEntry struct {
	usage       string
	aliases     []string
	related     []string
	description string
	overrides   []toolutil.InputSchemaOverride
}

// catalogScopeValues and catalogSortValues are the CiCatalogResourceScope and
// CiCatalogResourceSort GraphQL enums, which the catalog query requires
// verbatim. Both are declared here because the canonical "sort" enum shared by
// the REST endpoints (asc, desc) would otherwise be injected instead, and the
// server would refuse every value GitLab actually accepts.
//
// GitLab API docs: https://docs.gitlab.com/api/graphql/reference/#cicatalogresourcesort
var (
	catalogScopeValues = []string{"ALL", "NAMESPACES"}
	catalogSortValues  = []string{
		"NAME_ASC", "NAME_DESC",
		"LATEST_RELEASED_AT_ASC", "LATEST_RELEASED_AT_DESC",
		"STAR_COUNT_ASC", "STAR_COUNT_DESC",
		"CREATED_ASC", "CREATED_DESC",
		"USAGE_COUNT_ASC", "USAGE_COUNT_DESC",
	}
	// catalogVerificationLevels is CiCatalogResourceVerificationLevel, for the
	// level to keep and the level to leave out.
	catalogVerificationLevels = []string{
		"GITLAB_MAINTAINED", "GITLAB_PARTNER_MAINTAINED",
		"VERIFIED_CREATOR_MAINTAINED", "VERIFIED_CREATOR_SELF_MANAGED",
		"UNVERIFIED",
	}
	// catalogAccessLevels is the AccessLevelEnum members a project membership
	// can have. NO_ACCESS and MINIMAL_ACCESS would filter nothing and ADMIN is
	// no role of a project, so they are not offered.
	catalogAccessLevels = []string{"GUEST", "PLANNER", "REPORTER", "SECURITY_MANAGER", "DEVELOPER", "MAINTAINER", "OWNER"}
)

// catalogActionMeta maps each individual CI/CD Catalog tool to its
// non-generic discovery metadata (1:1 audit R-META). Aliases use CI/CD
// component catalog phrasing distinct from pipeline, template, and project
// domains so dynamic find resolves catalog intents unambiguously.
var catalogActionMeta = map[string]catalogActionMetaEntry{
	"gitlab_list_catalog_resources": {
		usage:       "Browse the CI/CD Catalog of published component projects. Use search to match by name or description, scope to limit to your namespaces (NAMESPACES) or the whole instance (ALL), topics, verification_level or group_ids to narrow it to a topic, to resources GitLab or a partner maintains or to the projects of a group, and sort by name, latest release, or star count when the prompt asks for reusable pipeline components or templates to include.",
		aliases:     []string{"browse ci/cd catalog", "list cicd components", "search component catalog", "find reusable pipeline components", "list catalog resources"},
		related:     []string{actionCatalogGet, actionTemplateLint, "pipeline.create"},
		description: "List published CI/CD Catalog resources (component projects) with optional search, scope, sort, topic, verification level, role and group filters. Returns: catalog resources with id, name, full path, description, icon, latest version and release date, star count, starrers path, 30-day usage count, archived flag, topics, verification and visibility levels, web path, and keyset pagination metadata. See also: gitlab_get_catalog_resource, gitlab_ci_lint, gitlab_pipeline_create.",
		overrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("scope", catalogScopeValues...),
			toolutil.SchemaEnumOverride("sort", catalogSortValues...),
			toolutil.SchemaEnumOverride("verification_level", catalogVerificationLevels...),
			toolutil.SchemaEnumOverride("exclude_verification_level", catalogVerificationLevels...),
			toolutil.SchemaEnumOverride("min_access_level", catalogAccessLevels...),
		},
	},
	"gitlab_get_catalog_resource": {
		usage:       "Fetch one CI/CD Catalog resource by its GID or by the full_path of the hosting project. Use after browsing the catalog when the prompt names a specific component project and you need its components, input parameters, README, and released versions to wire an include into a pipeline. Name a version to read that release's components and README instead of the latest one's, or search the version numbers with version_search to find one older than the last ten.",
		aliases:     []string{"get catalog resource", "show cicd component details", "inspect catalog component inputs", "fetch component project versions"},
		related:     []string{actionCatalogList, actionTemplateLint, "project.get"},
		description: "Get a single CI/CD Catalog resource by GID or full path, at its latest version, at one named by version, or at those version_search finds. Returns: the resource with description, star count, starrers path, web path, and its versions with author and commit: the last ten by default, the named one with version, up to ten matches with version_search. The README as Markdown and as HTML, and the components with their 30-day usage and typed inputs (default, options, regex and conditional rules), are the first listed version's, which is the latest by default. See also: gitlab_list_catalog_resources, gitlab_ci_lint, gitlab_project_get.",
	},
	"gitlab_ci_catalog_publish": {
		usage: "Publish an existing release of a component project as a version of the CI/CD Catalog, by the release's tag (a semantic version such as 1.0.0). " +
			"The project must already be a catalog resource with a description, a README.md and at least one component under templates/ at the release's commit, the caller must be the release's author with the Developer role, and a release is published once: publishing one that already is gets refused, or from GitLab 19.7 answered with its catalog page unless the instance enables ci_release_cli_catalog_publish_option. " +
			"A release created on a project that is already a catalog resource is published on creation, so this is for a release made before the project became one, or one an instance with that flag left unpublished. " +
			"Omit metadata to have GitLab read the components from the repository, or pass metadata.components to publish the names, specs and types given instead.",
		aliases:     []string{"publish catalog version", "publish component release to catalog", "release ci/cd component to catalog", "publish cicd catalog resource version"},
		related:     []string{actionCatalogGet, actionReleaseCreate, actionReleaseGet},
		description: "Publish an existing release of a component project as a version of the CI/CD Catalog. Returns: the catalog page URL of the published resource. See also: gitlab_get_catalog_resource, gitlab_release_create, gitlab_release_get.",
		overrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("metadata.components.component_type", componentTypes...),
			toolutil.SchemaPatternOverride("version", publishVersionPattern),
		},
	},
	toolBundledComponentList: {
		usage:       "List the components of the GitLab-maintained catalog resources this instance bundles for other instances to copy, each with its server, project, version, name and checksum. For the components projects publish to the catalog, use " + actionCatalogList + ". GitLab 19.7 and later.",
		aliases:     []string{"list bundled catalog components", "gitlab-maintained ci components", "bundled cicd components"},
		related:     []string{actionBundledComponentGet, actionBundledVersionGet, actionCatalogList},
		description: "List the bundled CI/CD Catalog components. Returns: each component's server, project path, version, name and SHA-256, with keyset pagination. See also: gitlab_ci_catalog_bundled_component_get, gitlab_ci_catalog_bundled_version_get, gitlab_list_catalog_resources.",
		overrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("order_by", "id"),
			toolutil.SchemaEnumOverride("sort", "asc"),
		},
	},
	toolBundledComponentGet: {
		usage:       "Read one bundled component of a GitLab-maintained catalog resource with its spec and content, by the server_fqdn, full_path, semver and name a row of " + actionBundledComponentList + " carries. GitLab 19.7 and later.",
		aliases:     []string{"get bundled catalog component", "read bundled component content", "download gitlab-maintained component"},
		related:     []string{actionBundledComponentList, actionBundledVersionGet, actionCatalogGet},
		description: "Get one bundled CI/CD Catalog component. Returns: its server, project path, version, name, SHA-256, spec and content. See also: gitlab_ci_catalog_bundled_component_list, gitlab_ci_catalog_bundled_version_get.",
	},
	toolBundledVersionGet: {
		usage:       "Read the description, release date and README of one bundled version of a GitLab-maintained catalog resource, by its server_fqdn, full_path and semver. GitLab 19.7 and later.",
		aliases:     []string{"get bundled catalog version", "bundled component readme", "gitlab-maintained resource version"},
		related:     []string{actionBundledComponentList, actionBundledComponentGet, actionCatalogGet},
		description: "Get one bundled version of a GitLab-maintained CI/CD Catalog resource. Returns: its server, project path, name, description, version, release date and README. See also: gitlab_ci_catalog_bundled_component_list, gitlab_ci_catalog_bundled_component_get.",
	},
}

// publishVersionPattern is the form the publish holds its version to: the
// tag of the release, which a catalog version takes as a semantic version, so
// it has to hold a MAJOR.MINOR.PATCH whose numbers carry no leading zero. The
// pattern is that core alone, unanchored, as the changelog's version is
// declared, so a prerelease or build suffix is left for GitLab to judge, and
// find's example fills a version GitLab can take rather than "value".
const publishVersionPattern = `(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)`
