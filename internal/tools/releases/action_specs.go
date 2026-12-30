// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package releases

import (
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The canonical catalog IDs this package publishes, to related actions and to
// result hints alike. Both readers take them from here so the two cannot drift:
// the asset-link actions are projected under the release domain, so every
// surface resolves "release.link_list" and never "release_link.list".
const (
	actionReleaseGet            = "release.get"
	actionReleaseList           = "release.list"
	actionReleaseCreate         = "release.create"
	actionReleaseUpdate         = "release.update"
	actionReleaseDelete         = "release.delete"
	actionReleaseLinkList       = "release.link_list"
	actionReleaseLinkCreate     = "release.link_create"
	actionReleaseLinkCreateBulk = "release.link_create_batch"
	actionPackagePublishAndLink = "package.publish_and_link"
	actionTagList               = "tag.list"
	actionTagCreate             = "tag.create"
	actionTagDelete             = "tag.delete"
	actionChangelogAdd          = "repository.changelog_add"
)

const (
	paramTagName       = "tag_name"
	roleGitTag         = "git_tag"
	hintReleaseTagName = "Release tag name from list output or task context."
)

// ActionSpecs returns canonical specs for release actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		releaseCreateSpec("create", toolutil.RouteAction(client, Create), "gitlab_release_create"),
		releaseReadSpec("get", releaseGetRoute(client), "gitlab_release_get").
			WithEmbeddedResource("gitlab://project/{project_id}/release/{tag_name}"),
		releaseReadSpec("get_latest", toolutil.RouteAction(client, GetLatest), "gitlab_release_latest"),
		releaseReadSpec("list", toolutil.RouteAction(client, List), "gitlab_release_list"),
		releaseUpdateSpec("update", toolutil.RouteAction(client, Update), "gitlab_release_update"),
		releaseDeleteSpec("delete", toolutil.DestructiveAction(client, Delete), "gitlab_release_delete"),
		assetDownloadSpec(toolutil.RouteAction(client, DownloadAsset)),
		evidenceCreateSpec(toolutil.RouteAction(client, CreateEvidence)),
	}
}

// The individual tools of the asset download and the evidence collection,
// named domain first as every new action is.
const (
	assetDownloadTool  = "gitlab_release_asset_download"
	evidenceCreateTool = "gitlab_release_evidence_create"
)

// assetDownloadSpec is the read of GET
// /projects/:id/releases/:tag_name/downloads/*direct_asset_path: the file a
// release link points at, addressed by the link's direct asset path.
func assetDownloadSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec("asset_download", route, toolutil.ActionSpecOptions{
		Usage: "Downloads the file a release link points at, by project_id, tag_name and the link's direct_asset_path " +
			"(the part after /downloads of the direct_asset_url of a link from release.link_list, such as /binaries/app.zip). " +
			"GitLab redirects to the link's URL and the file comes back base64-encoded, up to 32 MiB.",
		Aliases: []string{
			assetDownloadTool,
			"download release asset",
			"download release binary",
			"fetch release asset file",
			"release asset permalink",
		},
		Tags:           []string{"release", "asset", "download"},
		RelatedActions: []string{actionReleaseLinkList, actionReleaseGet},
		OpenWorld:      true,
		OwnerPackage:   "releases",
		ParameterGuidance: map[string]toolutil.ParameterGuidance{
			paramTagName: {
				SemanticRole:   roleGitTag,
				ValueSource:    hintReleaseTagName,
				ExampleBinding: `params.tag_name:"v1.2.0"`,
			},
			"direct_asset_path": {
				SemanticRole:     "release_asset_path",
				ValueSource:      "The part after /downloads of the direct_asset_url of a link from release.link_list.",
				ExampleBinding:   `params.direct_asset_path:"/binaries/app.zip"`,
				CommonConfusions: []string{"Pass the path that ends the link's direct_asset_url, after /downloads (/binaries/app.zip of .../-/releases/v1.2.0/downloads/binaries/app.zip), not the link's name, its url or the whole direct_asset_url."},
			},
		},
		IndividualTool: toolutil.IndividualToolSpec{
			Name:  assetDownloadTool,
			Title: toolutil.TitleFromName(assetDownloadTool),
			Description: "Download a release asset by its direct asset path, following GitLab's redirect to the link's URL. " +
				"Returns: the file base64-encoded with its media type and size, up to 32 MiB. See also: gitlab_release_link_list, gitlab_release_get.",
		},
	})
}

// evidenceCreateSpec is the write of POST
// /projects/:id/releases/:tag_name/evidence, which queues the collection of a
// new evidence for a release. GitLab documents it for Premium and Ultimate,
// mounts it only in its Enterprise Edition and checks no license on it, so an
// instance of that build without one answers it as a licensed one does.
//
// That may end: GitLab files the route among those that name no tier
// (ee/spec/support/api/routes_without_tier.yml) as "Pending decision - likely
// Premium". A re-pin whose GitLab asks for the license moves it back to
// Premium.
func evidenceCreateSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec("evidence_create", route, toolutil.ActionSpecOptions{
		Usage: "Queues the collection of a new evidence for an existing release, by project_id and tag_name. " +
			"GitLab collects it in the background, and it then appears among the evidences release.get returns.",
		Aliases: []string{
			evidenceCreateTool,
			"collect release evidence",
			"generate release evidence",
			"create release evidence",
		},
		Tags:                []string{"release", "evidence", "compliance"},
		RelatedActions:      []string{actionReleaseGet, actionReleaseList},
		OpenWorld:           true,
		EnterpriseBuildOnly: true,
		OwnerPackage:        "releases",
		ParameterGuidance: map[string]toolutil.ParameterGuidance{
			paramTagName: {
				SemanticRole:   roleGitTag,
				ValueSource:    hintReleaseTagName,
				ExampleBinding: `params.tag_name:"v1.2.0"`,
			},
		},
		IndividualTool: toolutil.IndividualToolSpec{
			Name:  evidenceCreateTool,
			Title: toolutil.TitleFromName(evidenceCreateTool),
			Description: "Collect a new evidence for an existing release, a snapshot of its data GitLab stores for audits. " +
				"Returns: a confirmation that the collection was queued. See also: gitlab_release_get.",
		},
	})
}

func releaseGetRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	return toolutil.RouteAction(client, Get).WrapNotFound(func(params map[string]any) any {
		tagName, _ := params[paramTagName].(string)
		return releaseNotFoundOutput{Identifier: fmt.Sprintf("tag %q in project %s", tagName, toolutil.ParamText(params["project_id"]))}
	})
}

func releaseReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, releaseOptionsForAction(name, individualTool))
}

func releaseCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, releaseOptionsForAction(name, individualTool))
}

func releaseUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, releaseOptionsForAction(name, individualTool))
}

func releaseDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, releaseOptionsForAction(name, individualTool))
}

func releaseOptionsForAction(actionName, individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute releases domain action.", Tags: []string{"release", "tag", "asset"},
		RelatedActions: []string{"tag.get", "package.list", "project.milestone_list"},
		OpenWorld:      true,
		OwnerPackage:   "releases",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}

	switch actionName {
	case "list":
		options.Usage = "List releases for one project. Use this when the task asks for recent releases, release history, or release notes discovery. updated_after and updated_before narrow it to the releases touched in a period."
		options.Aliases = []string{"list releases", "show project releases", "find releases"}
		options.RelatedActions = []string{actionReleaseGet, actionTagList, actionReleaseLinkList}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": {
				SemanticRole:   "scope_project",
				ValueSource:    "Project ID or full path that owns releases.",
				ExampleBinding: `params.project_id:"group/project"`,
			},
		}
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("order_by", "released_at", "created_at"),
		}
		options.IndividualTool.Description = "List releases in a project with pagination. Returns: tag names, release names, release dates, and summary metadata. See also: gitlab_release_get, gitlab_tag_list, gitlab_release_link_list."
	case "get":
		options.Usage = "Get a release by project_id and tag_name. Use this when a specific tag is known and detailed release notes/assets are needed."
		options.Aliases = []string{"get release", "show release details", "lookup release"}
		options.RelatedActions = []string{actionReleaseList, actionReleaseUpdate, actionReleaseDelete, actionReleaseLinkList}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramTagName: {
				SemanticRole:     roleGitTag,
				ValueSource:      hintReleaseTagName,
				ExampleBinding:   `params.tag_name:"v1.2.0"`,
				CommonConfusions: []string{"Use tag_name for release lookup. Do not pass release title in this field."},
			},
		}
		options.IndividualTool.Description = "Get a single release by project_id and tag_name. Returns: release notes, author, commit, assets, milestones, evidences, and _links. See also: gitlab_release_list, gitlab_release_update, gitlab_release_delete, gitlab_release_link_list."
	case "get_latest":
		options.Usage = "Get the latest release for a project. Use this when the task asks for the most recent release without knowing the tag name."
		options.Aliases = []string{"latest release", "most recent release", "newest release"}
		options.RelatedActions = []string{actionReleaseList, actionReleaseGet, actionReleaseLinkList}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": {
				SemanticRole:   "scope_project",
				ValueSource:    "Project ID or full path that owns releases.",
				ExampleBinding: `params.project_id:"group/project"`,
			},
		}
		options.IndividualTool.Description = "Get the most recent release for a project. Returns: release notes, author, commit, assets, milestones, evidences, and _links. See also: gitlab_release_list, gitlab_release_get, gitlab_release_create."
	case "create":
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("assets.links.link_type", "other", "runbook", "image", "package"),
		}
		options.Usage = "Create a release for a tag (and optionally ref when creating a new tag). Use this for publishing release notes and lifecycle artifacts."
		options.Aliases = []string{"create release", "publish release", "new release"}
		options.RelatedActions = []string{actionTagCreate, actionReleaseLinkCreate, actionChangelogAdd}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramTagName: {
				SemanticRole:   roleGitTag,
				ValueSource:    "Release tag to publish.",
				ExampleBinding: `params.tag_name:"v2.0.0"`,
			},
			"ref": {
				SemanticRole:     "git_ref",
				ValueSource:      "Branch/tag/commit used to create tag when tag_name does not exist.",
				ExampleBinding:   `params.ref:"main"`,
				CommonConfusions: []string{"ref is only needed when creating a new tag. Omit it when releasing an existing tag."},
			},
		}
		options.IndividualTool.Description = "Create a release for a tag, optionally creating the tag from a ref and attaching asset links. Returns: the created release with author, commit, assets, milestones, and _links. See also: gitlab_release_update, gitlab_release_link_create, gitlab_tag_create."
	case "update":
		options.Usage = "Update a release identified by project_id and tag_name. Use this to edit the title, notes, release date, or associated milestones."
		options.Aliases = []string{"update release", "edit release", "modify release"}
		options.RelatedActions = []string{actionReleaseGet, actionReleaseList, actionReleaseLinkCreate, actionReleaseDelete}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramTagName: {
				SemanticRole:     roleGitTag,
				ValueSource:      hintReleaseTagName,
				ExampleBinding:   `params.tag_name:"v1.2.0"`,
				CommonConfusions: []string{"tag_name identifies the release to edit. It cannot be changed by this action."},
			},
		}
		options.IndividualTool.Description = "Update an existing release's title, notes, release date, or milestones. Returns: the updated release with author, commit, assets, milestones, and _links. See also: gitlab_release_get, gitlab_release_create, gitlab_release_delete."
	case "delete":
		options.Usage = "Delete a release identified by project_id and tag_name. Use this to remove a release record. The underlying Git tag is not deleted."
		options.Aliases = []string{"delete release", "remove release", "destroy release"}
		options.RelatedActions = []string{actionReleaseGet, actionReleaseList, actionTagDelete}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramTagName: {
				SemanticRole:     roleGitTag,
				ValueSource:      hintReleaseTagName,
				ExampleBinding:   `params.tag_name:"v1.2.0"`,
				CommonConfusions: []string{"Deleting the release does not delete the Git tag. Use tag.delete to remove the tag."},
			},
		}
		options.IndividualTool.Description = "Delete a release by tag_name (the Git tag itself is preserved). Returns: the deleted release details. See also: gitlab_release_get, gitlab_release_list, gitlab_tag_delete."
	}

	return options
}
