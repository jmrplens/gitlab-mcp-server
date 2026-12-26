// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package repository

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionSpecs returns canonical specs for repository browsing actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		repositoryReadSpec("tree", toolutil.RouteAction(client, Tree), "gitlab_repository_tree"),
		repositoryCompareSpec(toolutil.RouteAction(client, Compare)),
		repositoryReadSpec("contributors", toolutil.RouteAction(client, Contributors), "gitlab_repository_contributors"),
		repositoryReadSpec("merge_base", toolutil.RouteAction(client, MergeBase), "gitlab_repository_merge_base"),
		repositoryReadSpec("blob", toolutil.RouteAction(client, Blob), "gitlab_repository_blob"),
		repositoryReadSpec("raw_blob", toolutil.RouteAction(client, RawBlobContent), "gitlab_repository_raw_blob"),
		repositoryReadSpec("archive", toolutil.RouteAction(client, Archive), "gitlab_repository_archive"),
		repositoryCreateSpec("changelog_add", toolutil.RouteAction(client, AddChangelog), "gitlab_repository_changelog_add"),
		repositoryReadSpec("changelog_generate", toolutil.RouteAction(client, GenerateChangelogData), "gitlab_repository_changelog_generate"),
		repositoryReadSpec("archive_download", toolutil.RouteAction(client, DownloadArchive), "gitlab_repository_archive_download"),
		repositoryReadSpec("snapshot_download", toolutil.RouteAction(client, DownloadSnapshot), "gitlab_repository_snapshot_download"),
		repositoryReadSpec("changed_paths", toolutil.RouteAction(client, ChangedPaths), "gitlab_repository_changed_paths"),
		repositoryReadSpec("diff_stats", toolutil.RouteAction(client, DiffStats), "gitlab_repository_diff_stats"),
		repositoryReadSpec("diverging_commits", toolutil.RouteAction(client, DivergingCommits), "gitlab_repository_diverging_commits"),
		repositoryReadSpec("health", toolutil.RouteAction(client, Health), "gitlab_repository_health"),
		repositoryReadSpec("blob_batch", toolutil.RouteAction(client, BlobBatch), "gitlab_repository_blob_batch"),
	}
}

// comparisonRefGuidance is the guidance of the from and to refs the three
// comparison actions take.
func comparisonRefGuidance() map[string]toolutil.ParameterGuidance {
	return map[string]toolutil.ParameterGuidance{
		"from": {
			SemanticRole:   "git_ref",
			ValueSource:    "Branch, tag or commit SHA the comparison starts from, from branch.list, tag.list or repository.commit_list.",
			ExampleBinding: `params.from:"main"`,
		},
		"to": {
			SemanticRole:   "git_ref",
			ValueSource:    "Branch, tag or commit SHA the comparison ends at.",
			ExampleBinding: `params.to:"feature"`,
		},
	}
}

// archiveRefGuidance is the guidance of the sha both archive actions take,
// which GitLab sends to Gitaly as the ref to archive, so a branch, a tag or
// any commit SHA names it, unlike the full SHA the default asks for.
func archiveRefGuidance() map[string]toolutil.ParameterGuidance {
	return map[string]toolutil.ParameterGuidance{
		"sha": {
			SemanticRole:   "git_ref",
			ValueSource:    "Branch, tag or commit SHA to archive. Omit it for the tip of the default branch.",
			ExampleBinding: `params.sha:"main"`,
		},
	}
}

// blobSHAGuidance is the guidance of the sha the two blob reads take, which
// names a blob object rather than the commit the default describes.
func blobSHAGuidance() map[string]toolutil.ParameterGuidance {
	return map[string]toolutil.ParameterGuidance{
		"sha": {
			SemanticRole: "blob_sha",
			ValueSource:  "Blob SHA, the id of a file entry repository.tree lists. Not a commit SHA.",
		},
	}
}

func repositoryCompareSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	options := repositoryOptionsForAction("gitlab_repository_compare")
	options.Usage = "Diff two refs to see what changed between them. Set params.from to the base ref and params.to to the target ref. Use for release diffs or pre-merge review."
	options.Aliases = []string{"diff two branches", "compare refs", "git diff between commits", "what changed between tags"}
	options.RelatedActions = []string{actionMergeBase, actionTree, actionBranchList, actionReleaseList}
	options.IndividualTool.Description = "Compare two refs (branches, tags, or commits) in a project. Use from_project_id for cross-project comparison. Returns: commits, diffs, and comparison metadata. See also: gitlab_repository_tree, gitlab_branch_list."
	return toolutil.NewReadActionSpec("compare", route, options)
}

func repositoryReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, repositoryOptionsForAction(individualTool))
}

func repositoryCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, repositoryOptionsForAction(individualTool))
}

// repositoryOptionsForAction builds the discovery metadata for one individual
// tool. It keys on the individual tool name alone: every action here maps to
// exactly one individual tool, so the catalog action name would say nothing
// the tool name does not.
func repositoryOptionsForAction(individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute repository domain action.", Tags: []string{"repository", "git"},
		RelatedActions: []string{actionBranchList, actionTagList},
		OpenWorld:      true,
		OwnerPackage:   "repository",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}

	switch individualTool {
	case "gitlab_repository_tree":
		options.Usage = "List repository tree entries for a project/ref/path. Use this to browse directories and locate files before file/blob operations. Pass with_last_commit to see which commit last changed each entry of one directory (not with recursive)."
		options.Aliases = []string{"list repository files", "show repo tree", "browse repository"}
		options.RelatedActions = []string{actionBlob, actionRawBlob, actionBranchList}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": {
				SemanticRole:   "scope_project",
				ValueSource:    "Project ID or path containing the repository.",
				ExampleBinding: `params.project_id:"group/project"`,
			},
			"ref": {
				SemanticRole:   "git_ref",
				ValueSource:    "Branch/tag/commit to inspect. Default branch when omitted.",
				ExampleBinding: `params.ref:"main"`,
			},
		}
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaPaginationOverride(" none returns the whole tree in one answer and needs recursive:true.", "none"),
		}
		options.IndividualTool.Description = "List repository tree items. Returns: paths, object IDs, entry types (blob/tree/commit), modes, each entry's last commit when with_last_commit is set, and pagination metadata. See also: gitlab_repository_blob, gitlab_repository_raw_blob, gitlab_branch_list."
	case "gitlab_repository_blob":
		options.Usage = "Get blob metadata/content for a specific file path and ref. Use when you need one file's content or metadata after locating its path."
		options.Aliases = []string{"get file blob", "show file content", "read repository blob"}
		options.RelatedActions = []string{actionTree, actionRawBlob}
		options.ParameterGuidance = blobSHAGuidance()
		options.IndividualTool.Description = "Get a git blob by SHA. Returns: blob SHA, byte size, decoded text content (or image data), and a content category (text/image/binary). See also: gitlab_repository_raw_blob, gitlab_repository_tree."
	case "gitlab_repository_raw_blob":
		options.Usage = "Fetch the raw, unparsed bytes of a blob identified by its SHA. Use when you already have the blob SHA (e.g. from the tree) and want exact file content rather than metadata."
		options.Aliases = []string{"get raw blob by sha", "fetch blob bytes", "download blob content", "read raw blob"}
		options.RelatedActions = []string{actionBlob, actionTree}
		options.ParameterGuidance = blobSHAGuidance()
		options.IndividualTool.Description = "Get the raw content of a git blob by SHA. Returns: blob SHA, byte size, decoded text content (or image data), and a content category (text/image/binary). See also: gitlab_repository_blob, gitlab_repository_tree."
	case "gitlab_repository_contributors":
		options.Usage = "List who has committed to the repository and how much, with per-author commit counts and line stats. Use to surface top authors or attribute ownership of a codebase. It counts the default branch unless ref names another branch, tag or commit."
		options.Aliases = []string{"list repository authors", "show commit counts per author", "who contributed to this repo", "top committers"}
		options.RelatedActions = []string{actionTree, actionCommitList}
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("order_by", "name", "email", "commits"),
		}
		options.IndividualTool.Description = "List repository contributors. Returns: each contributor's name, email, commit count, additions, deletions, and pagination metadata. See also: gitlab_repository_tree, gitlab_commit_list."
	case "gitlab_repository_merge_base":
		options.Usage = "Find the most recent common ancestor commit shared by two or more refs. Use to compute a fork point before diffing or to understand branch divergence."
		options.Aliases = []string{"find common ancestor commit", "git merge-base", "fork point of two branches", "nearest shared commit"}
		options.RelatedActions = []string{actionCompare, actionBranchList}
		options.IndividualTool.Description = "Find the common ancestor (merge base) of two or more refs. Returns: the merge-base commit with metadata and web URL. See also: gitlab_repository_compare, gitlab_branch_list."
	case "gitlab_repository_archive":
		options.Usage = "Build a downloadable archive URL (zip/tar.gz/tar.bz2/tar) for a repository ref or SHA. Use to export a snapshot of the source tree at a point in time."
		options.Aliases = []string{"download repository as zip", "export source snapshot", "get tarball url", "archive repo at ref"}
		options.RelatedActions = []string{actionTree, actionTagList}
		options.ParameterGuidance = archiveRefGuidance()
		options.IndividualTool.Description = "Build the download URL for a repository archive. Returns: the project, ref/SHA, format, the subdirectory when one was asked for, and the archive download URL (binary content is not returned). See also: gitlab_repository_tree, gitlab_tag_list."
	case "gitlab_repository_changelog_generate":
		options.Usage = "Render changelog notes for a version range from conventional commits without committing them. Use to preview release notes before writing them to a changelog file."
		options.Aliases = []string{"preview changelog notes", "generate release notes from commits", "build changelog for version", "render changelog without committing"}
		options.RelatedActions = []string{actionChangelogAdd, actionReleaseCreate, actionTagList}
		options.IndividualTool.Description = "Generate changelog notes for a version range without committing. Returns: the rendered changelog notes (read-only preview). See also: gitlab_repository_changelog_add, gitlab_release_create."
		// GitLab takes the release date as a DateTime, which the handler
		// sends as the instant it is given, and the version as a semantic
		// version.
		options.InputSchemaOverrides = append(options.InputSchemaOverrides, changelogOverrides()...)
	case "gitlab_repository_changelog_add":
		options.Usage = "Create or append changelog entries in the repository for a version. Use in release workflows when structured changelog updates are requested."
		options.Aliases = []string{"add changelog", "update changelog", "write release notes file"}
		options.RelatedActions = []string{actionChangelogGenerate, actionReleaseCreate, actionTagCreate}
		options.IndividualTool.Description = "Add changelog data to a changelog file by committing the generated entries. Returns: a success confirmation with the version. See also: gitlab_repository_changelog_generate, gitlab_release_create."
		options.InputSchemaOverrides = append(options.InputSchemaOverrides, changelogOverrides()...)
	default:
		decorateReachedRouteMeta(&options, individualTool)
	}

	return options
}

// decorateReachedRouteMeta fills in the discovery metadata of the actions
// issue 1610 added: the archive and snapshot downloads, the three comparison
// reads GitLab serves behind feature flags, the health report and the batch
// file read.
func decorateReachedRouteMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	switch individualTool {
	case "gitlab_repository_archive_download":
		options.Usage = "Download a repository archive (tar.gz, zip, tar, tar.bz2...) of a ref or a subdirectory, returned base64-encoded up to 32 MiB. Narrow it with path or exclude_paths, and set include_lfs_blobs=false to keep LFS pointers. For a larger archive, repository.archive builds the URL instead."
		options.Aliases = []string{"download repository archive", "download repo zip", "get source tarball", "export repository files"}
		options.RelatedActions = []string{actionArchive, actionTree, actionTagList}
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("format", "bz2", "gz", "tar", "tar.bz2", "tar.gz", "tb2", "tbz", "tbz2", "tgz", "zip"),
			toolutil.SchemaEnumOverride("ref_type", "heads", "tags"),
		}
		options.ParameterGuidance = archiveRefGuidance()
		options.IndividualTool.Description = "Download a repository archive of a ref, optionally of one subdirectory and without some paths. Returns: the archive base64-encoded with its media type, format and size, up to 32 MiB. See also: gitlab_repository_archive, gitlab_repository_tree."
	case "gitlab_repository_snapshot_download":
		options.Usage = "Download a snapshot of a project's Git repository (or of its wiki's, with wiki=true) as GitLab streams it: an uncompressed tar of the repository directory, for recovering what git clone no longer can. Administrator only, returned base64-encoded up to 32 MiB."
		options.Aliases = []string{"download repository snapshot", "git repository tar backup", "recover corrupted repository", "wiki repository snapshot"}
		options.RelatedActions = []string{actionArchiveDownload, actionHealth, actionProjectGet}
		options.IndividualTool.Description = "Download a snapshot of a project's Git repository or wiki repository (administrator). Returns: the uncompressed tar base64-encoded with its media type and size, up to 32 MiB. See also: gitlab_repository_archive_download, gitlab_repository_health."
	case "gitlab_repository_changed_paths":
		options.Usage = "List the files that changed between two refs, each with its change status (ADDED, MODIFIED, DELETED, RENAMED, TYPE_CHANGED, COPIED), old path and file modes. Set find_renames=true to detect renames. Beta: GitLab serves it while the repository_changed_paths_api feature flag is on."
		options.Aliases = []string{"files changed between commits", "list changed files", "git diff name-status", "which files changed"}
		options.RelatedActions = []string{actionDiffStats, actionCompare, actionDivergingCommits}
		options.ParameterGuidance = comparisonRefGuidance()
		options.IndividualTool.Description = "List the files changed between two refs. Returns: each file's change status, path, old path and old and new modes, with pagination metadata. See also: gitlab_repository_diff_stats, gitlab_repository_compare."
	case "gitlab_repository_diff_stats":
		options.Usage = "Count the lines added and deleted in each file that differs between two refs, without the diffs. Beta: GitLab serves it while the repository_diff_stats_api feature flag is on."
		options.Aliases = []string{"diff statistics", "lines added and deleted per file", "git diff numstat", "change size between refs"}
		options.RelatedActions = []string{actionChangedPaths, actionCompare, actionDivergingCommits}
		options.ParameterGuidance = comparisonRefGuidance()
		options.IndividualTool.Description = "Get the diff statistics between two refs. Returns: each file's path, old path, added and deleted lines, with pagination metadata. See also: gitlab_repository_changed_paths, gitlab_repository_compare."
	case "gitlab_repository_diverging_commits":
		options.Usage = "Count the commits by which two refs have diverged: behind is the commits of from that to lacks, ahead the commits of to that from lacks. max_count stops counting early. Beta: GitLab serves it while the repository_diverging_commits_api feature flag is on."
		options.Aliases = []string{"commits ahead and behind", "branch divergence", "how far behind is my branch", "git rev-list left-right count"}
		options.RelatedActions = []string{actionMergeBase, actionCompare, actionBranchList}
		options.ParameterGuidance = comparisonRefGuidance()
		options.IndividualTool.Description = "Count the commits two refs have diverged by. Returns: the behind and ahead counts. See also: gitlab_repository_merge_base, gitlab_repository_compare."
	case "gitlab_repository_health":
		options.Usage = "Read a repository's health report from Gitaly: size, references, objects and packfiles, commit-graph, bitmaps, multi-pack-index and the last full repack. GitLab answers 404 until a report exists, so set generate=true to make one (at most 5 per hour per project). Needs push access."
		options.Aliases = []string{"repository health", "git repository statistics", "packfile and loose object counts", "repository maintenance state"}
		options.RelatedActions = []string{actionTree, actionSnapshotDownload, actionProjectGet}
		options.IndividualTool.Description = "Get a repository's health statistics, optionally generating a fresh report. Returns: size, references, objects, commit-graph, bitmap, multi-pack-index, alternates, object pool flag, last full repack and update time. See also: gitlab_repository_tree."
	case "gitlab_repository_blob_batch":
		options.Usage = "Read the contents of up to 20 files in one request, each by path at a ref (the default branch when none). Each file comes back base64-encoded, the first megabyte at most, and a file the ref does not hold is listed as missing. Beta: GitLab serves it while the repository_blobs_batch_api feature flag is on, rate-limited to 5 a minute."
		options.Aliases = []string{"read multiple files", "batch file contents", "get several files at once", "bulk blob read"}
		options.RelatedActions = []string{actionFileGet, actionTree, actionBlob}
		options.IndividualTool.Description = "Read up to 20 files of a repository in one request. Returns: each found file's path, resolved ref, size, truncation flag, encoding and base64 content, and the paths not found. See also: gitlab_file_get, gitlab_repository_tree."
	}
}

// semanticVersionPattern is the form GitLab holds a changelog's version to:
// both changelog routes declare it with Gitlab::Regex.unbounded_semver_regex,
// which Grape matches anywhere in the value, so the value has to hold a
// MAJOR.MINOR.PATCH whose numbers carry no leading zero. The prerelease and
// build parts the regular expression goes on to read are optional, and so
// refuse nothing; the pattern is the core alone, unanchored as GitLab's is.
// find's example wrote "value", which GitLab answers with 400 (issue 1272).
const semanticVersionPattern = `(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)`

// changelogOverrides are the input-schema overrides both changelog actions
// carry: the release date as an instant, and the version as the semantic
// version GitLab requires.
func changelogOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaFormatOverride("date", "date-time"),
		toolutil.SchemaPatternOverride("version", semanticVersionPattern),
	}
}
