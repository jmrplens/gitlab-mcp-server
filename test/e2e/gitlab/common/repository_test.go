// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// repository_test.go covers the repository-level reads and writes: the
// tree, a blob by SHA in both shapes, a comparison between two refs and the
// merge base they share, the contributors and the archive of a repository,
// the changelog GitLab generates from commit trailers and the commit it
// makes of it, and the submodule listing of a repository whose .gitmodules
// names a submodule the tree holds no gitlink for, which is the one shape a
// REST-provisioned repository can take. It also covers the downloads of an
// archive and, for an administrator, of a repository snapshot, the health
// report, and the reads GitLab serves behind feature flags: the three
// comparisons of two refs and the batch read of several files.

package common

import (
	"encoding/base64"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/commits"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/repository"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/repositorysubmodules"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The file every repository scenario commits on the default branch, and the
// content the blob reads are checked against.
const (
	repositoryProbeFile    = "probe.go"
	repositoryProbeContent = "package main\n\n// e2e blob probe content\nfunc main() {}\n"
)

// archiveExcludedPath is the file of the docs directory the archive scenario
// commits and then leaves out of the narrow archive.
const archiveExcludedPath = "docs/excluded.md"

// blobSHAOf returns the blob SHA the tree lists for a file at the root, which
// is what the blob actions take rather than a path.
func blobSHAOf(e *harness.Env, tree repository.TreeOutput, name string) string {
	e.T.Helper()
	for _, node := range tree.Tree {
		if node.Name == name && node.Type == "blob" {
			return node.ID
		}
	}
	e.T.Fatalf("the tree lists no blob named %q: %+v", name, tree.Tree)
	return ""
}

// countCommits adds up the commits of every contributor listed.
func countCommits(out repository.ContributorsOutput) int64 {
	var total int64
	for _, contributor := range out.Contributors {
		total += contributor.Commits
	}
	return total
}

// TestRepository_Explore_TreeBlobsCompareMergeBaseContributorsArchive lists
// the tree of a shared project on every surface, reads the probe file's
// blob by SHA in both shapes, creates a branch with a commit of its own and
// compares it with the default branch, resolves the merge base of the two
// to the commit the branch was created from, and reads the contributors
// and the archive of the repository.
//
// Replaces: TestIndividual_Repository, TestMeta_Repository, TestIndividual_RepositoryBlobs, TestIndividual_RepositoryMergeBase, TestMeta_RepositoryExplore
func TestRepository_Explore_TreeBlobsCompareMergeBaseContributorsArchive(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		project := fixture.NewProject(e, fixture.WithNamePrefix("repo"))
		fixture.CommitFile(e, project, project.DefaultBranch, repositoryProbeFile, repositoryProbeContent, "chore: add the blob probe")
		return project
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		params := map[string]any{"project_id": project.IDParam()}

		tree := harness.Do[repository.TreeOutput](s, actionRepositoryTree, withParams(params, map[string]any{"ref": project.DefaultBranch}))
		sha := blobSHAOf(e, tree, repositoryProbeFile)

		blob := harness.Do[repository.BlobOutput](s, actionRepositoryBlob, withParams(params, map[string]any{"sha": sha}))
		if blob.SHA != sha || !strings.Contains(blob.Content, "blob probe") || blob.Size != len(repositoryProbeContent) {
			e.T.Errorf("blob answered %+v, want blob %s of %d bytes carrying the probe", blob, sha, len(repositoryProbeContent))
		}
		raw := harness.Do[repository.RawBlobContentOutput](s, actionRepositoryRawBlob, withParams(params, map[string]any{"sha": sha}))
		if raw.SHA != sha || raw.Content != repositoryProbeContent {
			e.T.Errorf("raw blob answered %+v, want blob %s with the probe's exact content", raw, sha)
		}

		// A branch of this surface's own, diverged by one commit, so the
		// comparison has a commit and a diff to show and the merge base is
		// the commit the branch started from.
		branch := fixture.NewBranch(e, project, e.Name("feature"))
		diverged := fixture.CommitFile(e, project, branch.Name, "extra-"+string(surface)+".go", "package main\n\nfunc extra() {}\n", "feat: diverge "+branch.Name)

		compared := harness.Do[repository.CompareOutput](s, actionRepositoryCompare, withParams(params, map[string]any{
			"from": project.DefaultBranch, "to": branch.Name,
		}))
		if len(compared.Commits) != 1 || compared.Commits[0].ID != diverged.SHA || len(compared.Diffs) != 1 {
			e.T.Errorf("compare %s..%s answered %d commits and %d diffs, want the one commit %s and its one diff",
				project.DefaultBranch, branch.Name, len(compared.Commits), len(compared.Diffs), diverged.ShortID)
		}

		base := harness.Do[commits.Output](s, actionRepositoryMergeBase, withParams(params, map[string]any{
			"refs": []string{project.DefaultBranch, branch.Name},
		}))
		if base.ID != branch.SHA {
			e.T.Errorf("merge base of %s and %s is %s, want the branch point %s", project.DefaultBranch, branch.Name, base.ID, branch.SHA)
		}

		contributors := harness.Do[repository.ContributorsOutput](s, actionRepositoryContributors, params)
		if len(contributors.Contributors) == 0 || contributors.Contributors[0].Commits == 0 {
			e.T.Errorf("contributors answered %+v, want at least one contributor with a commit count", contributors.Contributors)
		}
		onBranch := harness.Do[repository.ContributorsOutput](s, actionRepositoryContributors, withParams(params, map[string]any{"ref": branch.Name}))
		if got, want := countCommits(onBranch), countCommits(contributors)+1; got != want {
			e.T.Errorf("the contributors of %s made %d commits, want %d, one more than the default branch", branch.Name, got, want)
		}

		archive := harness.Do[repository.ArchiveOutput](s, actionRepositoryArchive, params)
		if archive.URL == "" || archive.Format == "" {
			e.T.Errorf("archive answered %+v, want a download URL and a format", archive)
		}
	})
}

// changelogVersion is the version every surface generates notes for. Each
// surface works on a project of its own, so one version is enough.
const changelogVersion = "1.0.0"

// TestRepository_Changelog_GeneratesNotesAndCommitsThem seeds two commits on
// every surface, a range anchor and a commit carrying a Changelog trailer,
// generates the notes for the range between them and then commits them to
// CHANGELOG.md. The range is named explicitly because a fresh project has
// no previous version tag for GitLab to infer it from.
//
// The project is built per surface rather than shared: GitLab rate limits
// changelog requests per project, and the three surfaces' six calls against
// one project exhaust the allowance, which the shared shape hit as a 429 on
// the last of them.
//
// Replaces: TestIndividual_RepositoryChangelog
func TestRepository_Changelog_GeneratesNotesAndCommitsThem(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("changelog"))
		version := changelogVersion
		title := "feat: add the " + string(surface) + " changelog feature"

		anchor := fixture.CommitFile(e, project, project.DefaultBranch, "anchor-"+string(surface)+".txt", "range anchor", "chore: changelog range anchor")
		trailer := fixture.CommitFile(e, project, project.DefaultBranch, "feature-"+string(surface)+".txt", "feature content", title+"\n\nChangelog: added")

		params := map[string]any{"project_id": project.IDParam(), "version": version, "from": anchor.SHA, "to": trailer.SHA}
		// The config lives on a branch of its own, so its section name in the
		// notes shows GitLab read it from config_file_ref.
		configured := fixture.NewBranch(e, project, e.Name("changelog-config"))
		fixture.CommitFile(e, project, configured.Name, ".gitlab/changelog_config.yml", "---\ncategories:\n  added: Fresh additions\n", "chore: configure the changelog")
		generated := harness.Do[repository.ChangelogDataOutput](s, actionRepositoryChangelogGenerate, withParams(params, map[string]any{"config_file_ref": configured.Name}))
		if !strings.Contains(generated.Notes, version) || !strings.Contains(generated.Notes, title) {
			e.T.Errorf("the generated notes do not carry version %q and the trailer commit's title %q: %q", version, title, generated.Notes)
		}
		if e.GitLabAtLeast(18, 2) && !strings.Contains(generated.Notes, "Fresh additions") {
			e.T.Errorf("the generated notes do not use the section the config on %s names: %q", configured.Name, generated.Notes)
		}

		added := harness.Do[repository.AddChangelogOutput](s, actionRepositoryChangelogAdd, params)
		if !added.Success || added.Version != version {
			e.T.Errorf("changelog add answered %+v, want success for version %s", added, version)
		}
	})
}

// gitmodulesContent declares three submodules, which the listing parses: one
// by a relative URL, which resolves against the superproject's path to a
// sibling project in the same namespace, one on another host, and one by a
// relative URL inside the superproject's own path, which names no project
// anywhere. The REST surface creates blobs and never a gitlink (tree entry
// mode 160000), so the relative submodule's pinned commit cannot exist here,
// and the two actions that need one are asserted on the refusal they give
// without it.
const gitmodulesContent = `[submodule "libs/dep"]
	path = libs/dep
	url = ../dep.git
[submodule "libs/ext"]
	path = libs/ext
	url = https://github.com/rev-misc/lib.git
[submodule "libs/inner"]
	path = libs/inner
	url = ./inner
`

// submodulePath, externalSubmodulePath and unresolvedSubmodulePath are the
// paths gitmodulesContent declares.
const (
	submodulePath           = "libs/dep"
	externalSubmodulePath   = "libs/ext"
	unresolvedSubmodulePath = "libs/inner"
)

// zeroSHA is a commit no repository has, for the submodule update a fresh
// project refuses.
const zeroSHA = "0000000000000000000000000000000000000000"

// TestRepository_Submodules_ListsAndRefusesWithoutAGitlink commits a
// .gitmodules on a shared project, lists the submodules it declares on every
// surface, and asserts how each resolves: the relative one to the sibling
// project it names, the one on another host to no project, marked external,
// and the one inside the superproject to no project, marked unresolved and not
// external. It then asserts the refusals a repository without a gitlink
// gives: a file read that finds no tree entry of type commit, a file read of
// the external submodule refused before anything is read, naming its remote
// and its other host, a file read of the unresolved one refused without being
// sent elsewhere, and an update of a submodule that does not exist.
//
// Replaces: TestIndividual_RepositorySubmodules, TestMeta_SubmoduleUpdate
func TestRepository_Submodules_ListsAndRefusesWithoutAGitlink(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		project := fixture.NewProject(e, fixture.WithNamePrefix("submod"))
		fixture.CommitFile(e, project, project.DefaultBranch, ".gitmodules", gitmodulesContent, "chore: declare a submodule")
		return project
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		params := map[string]any{"project_id": project.IDParam()}
		namespace, _, _ := strings.Cut(project.Path, "/")

		listed := harness.Do[repositorysubmodules.ListOutput](s, actionRepositoryListSubmodules, params)
		byPath := map[string]repositorysubmodules.SubmoduleEntry{}
		for _, sub := range listed.Submodules {
			byPath[sub.Path] = sub
		}
		relative, external, unresolved := byPath[submodulePath], byPath[externalSubmodulePath], byPath[unresolvedSubmodulePath]
		switch {
		case listed.Count != 3 || len(byPath) != 3:
			e.T.Errorf("submodule list answered %+v, want the three submodules at %s, %s and %s", listed, submodulePath, externalSubmodulePath, unresolvedSubmodulePath)
		case relative.ResolvedProject != namespace+"/dep" || relative.External || relative.Unresolved:
			e.T.Errorf("the relative submodule resolved to %+v, want %s/dep on this instance", relative, namespace)
		case external.ResolvedProject != "" || !external.External || external.Unresolved:
			e.T.Errorf("the submodule on another host resolved to %+v, want external with no project", external)
		case unresolved.ResolvedProject != "" || unresolved.External || !unresolved.Unresolved:
			e.T.Errorf("the submodule inside the superproject resolved to %+v, want unresolved with no project", unresolved)
		case relative.CommitSHA != "":
			e.T.Errorf("the submodule lists commit %q, and no gitlink exists to pin one", relative.CommitSHA)
		}

		externalRefused := harness.ExpectToolError(s, actionRepositoryReadSubmoduleFile, withParams(params, map[string]any{
			"submodule_path": externalSubmodulePath, "file_path": "README.md",
		}), "github.com/rev-misc/lib.git")
		assertMentions(e, "the external submodule file read", externalRefused, "another host")

		unresolvedRefused := harness.ExpectToolError(s, actionRepositoryReadSubmoduleFile, withParams(params, map[string]any{
			"submodule_path": unresolvedSubmodulePath, "file_path": "README.md",
		}), "./inner")
		assertMentions(e, "the unresolved submodule file read", unresolvedRefused, "names no project on this GitLab instance")

		refused := harness.Refused(s, actionRepositoryReadSubmoduleFile, withParams(params, map[string]any{
			"submodule_path": submodulePath, "file_path": "README.md",
		}), harness.FailureNotFound)
		// GitLab either answers the tree listing of the submodule's parent
		// directory with a 404, or lists it without an entry of type commit;
		// both name the tree and the path the read was for.
		assertMentions(e, "the submodule file read without a gitlink", refused, "tree", submodulePath)

		updateRefused := harness.ExpectToolError(s, actionRepositoryUpdateSubmodule, withParams(params, map[string]any{
			"submodule": "group/nonexistent-submodule", "branch": project.DefaultBranch,
			"commit_sha": zeroSHA, "commit_message": "chore: update a submodule that does not exist",
		}), "submodule")
		if !strings.Contains(updateRefused, "400") && !strings.Contains(updateRefused, "404") {
			e.T.Errorf("the update of a missing submodule was refused with neither 400 nor 404: %s", firstLine(updateRefused))
		}
	})
}

// TestRepository_ArchiveDownloadAndHealth_DownloadsTheFilesAndReportsTheRepository
// downloads the archive of a project of each surface whole and of one
// subdirectory with one of its files left out, asserting the bytes are a
// gzip stream and the narrower one is smaller, then generates the
// repository's health report and reads it. The file left out exists: Gitaly
// refuses an archive whose exclude names a path the commit does not hold
// (FailedPrecondition, "exclude[0] doesn't exist"), which GitLab answers 404.
// Each surface works on a project of its own because GitLab generates at
// most five health reports an hour per project.
func TestRepository_ArchiveDownloadAndHealth_DownloadsTheFilesAndReportsTheRepository(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("repo-archive"))
		fixture.CommitFile(e, project, project.DefaultBranch, repositoryProbeFile, repositoryProbeContent, "chore: add the archive probe")
		fixture.CommitFile(e, project, project.DefaultBranch, "docs/guide.md", strings.Repeat("archived guide line\n", 200), "docs: a directory to archive alone")
		fixture.CommitFile(e, project, project.DefaultBranch, archiveExcludedPath, strings.Repeat("excluded line\n", 200), "docs: a file the narrow archive leaves out")
		params := map[string]any{"project_id": project.IDParam(), "sha": project.DefaultBranch}

		whole := harness.Do[repository.ArchiveDownloadOutput](s, actionRepositoryArchiveDownload, params)
		wholeBytes, err := base64.StdEncoding.DecodeString(whole.ContentBase64)
		if err != nil || whole.SizeBytes != len(wholeBytes) || whole.Format != "tar.gz" || !slices.Equal(wholeBytes[:min(2, len(wholeBytes))], gzipMagic) {
			e.T.Errorf("archive download answered %d bytes of %q (%v), want a tar.gz stream", whole.SizeBytes, whole.Format, err)
		}
		narrow := harness.Do[repository.ArchiveDownloadOutput](s, actionRepositoryArchiveDownload, withParams(params, map[string]any{
			"path": "docs", "exclude_paths": []string{archiveExcludedPath}, "include_lfs_blobs": false,
		}))
		if narrow.SizeBytes == 0 || narrow.SizeBytes >= whole.SizeBytes || narrow.Path != "docs" {
			e.T.Errorf("the archive of docs is %d bytes against %d for the whole repository, want a smaller one", narrow.SizeBytes, whole.SizeBytes)
		}

		report := harness.Do[repository.HealthOutput](s, actionRepositoryHealth, map[string]any{"project_id": project.IDParam(), "generate": true})
		if report.Size <= 0 || report.Objects == nil {
			e.T.Errorf("health report answered %+v, want a repository size and its objects", report)
		}
		again := harness.Do[repository.HealthOutput](s, actionRepositoryHealth, map[string]any{"project_id": project.IDParam()})
		if again.Size <= 0 {
			e.T.Errorf("the health read after the generation answered %+v, want the report", again)
		}
	})
}

// TestRepository_SnapshotDownload_AnAdministratorDownloadsTheRepositoryTar
// downloads the snapshot of a project's repository as an administrator on
// every surface and asserts it is a tar, whose header holds the ustar magic
// at offset 257, of more than the one header block.
func TestRepository_SnapshotDownload_AnAdministratorDownloadsTheRepositoryTar(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		project := fixture.NewProject(e, fixture.WithNamePrefix("repo-snapshot"))
		fixture.CommitFile(e, project, project.DefaultBranch, repositoryProbeFile, repositoryProbeContent, "chore: add the snapshot probe")
		return project
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		snapshot := harness.Do[repository.SnapshotDownloadOutput](s, actionRepositorySnapshotDownload, map[string]any{"project_id": project.IDParam()})
		tar, err := base64.StdEncoding.DecodeString(snapshot.ContentBase64)
		if err != nil || len(tar) <= 512 || !strings.HasPrefix(string(tar[257:262]), "ustar") {
			e.T.Errorf("snapshot answered %d bytes (%v), want a tar of the repository", snapshot.SizeBytes, err)
		}
	})
}

// The feature flags GitLab serves the three comparisons and the batch read
// behind, each off by default.
const (
	flagChangedPaths     = "repository_changed_paths_api"
	flagDiffStats        = "repository_diff_stats_api"
	flagDivergingCommits = "repository_diverging_commits_api"
	flagBlobsBatch       = "repository_blobs_batch_api"
)

// comparisonFixture is a project whose feature branch is one commit ahead of
// the default branch, with the file that commit added.
type comparisonFixture struct {
	project fixture.Project
	branch  string
	added   string
}

// TestRepository_FlaggedReads_CompareTwoRefsAndReadFilesInABatch pins the
// four feature flags on and, on every surface, compares a branch one commit
// ahead of the default branch three ways, asserting the one added file, its
// lines and the ahead count, and reads two files in one batch with a third
// the branch does not hold reported missing. A flag this GitLab does not
// define belongs to a release it predates, and the scenario logs it and
// stops rather than pinning a flag that changes nothing.
func TestRepository_FlaggedReads_CompareTwoRefsAndReadFilesInABatch(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))

	// sequential: a flag this GitLab lacks ends the scenario
	for _, flag := range []string{flagChangedPaths, flagDiffStats, flagDivergingCommits, flagBlobsBatch} {
		if !fixture.FeatureDefined(e, flag) {
			e.T.Logf("this GitLab does not define %s, so the routes behind it are not in this release", flag)
			return
		}
	}
	// sequential: each flag stays pinned until the whole scenario ends
	for _, flag := range []string{flagChangedPaths, flagDiffStats, flagDivergingCommits, flagBlobsBatch} {
		fixture.PinFeature(e, flag, true)
	}

	harness.SurfacesWith(e, func(e *harness.Env) comparisonFixture {
		project := fixture.NewProject(e, fixture.WithNamePrefix("repo-compare"))
		fixture.CommitFile(e, project, project.DefaultBranch, repositoryProbeFile, repositoryProbeContent, "chore: add the batch probe")
		branch := fixture.NewBranch(e, project, e.Name("ahead"))
		added := "added.txt"
		fixture.CommitFile(e, project, branch.Name, added, "one\ntwo\nthree\n", "feat: one commit ahead")
		return comparisonFixture{project: project, branch: branch.Name, added: added}
	}, func(e *harness.Env, surface harness.Surface, f comparisonFixture) {
		s := e.On(surface)
		refs := map[string]any{"project_id": f.project.IDParam(), "from": f.project.DefaultBranch, "to": f.branch}

		changed := harness.Do[repository.ChangedPathsOutput](s, actionRepositoryChangedPaths, withParams(refs, map[string]any{"find_renames": true}))
		if len(changed.ChangedPaths) != 1 || changed.ChangedPaths[0].Path != f.added || changed.ChangedPaths[0].Status != "ADDED" {
			e.T.Errorf("changed paths answered %+v, want %s ADDED alone", changed.ChangedPaths, f.added)
		}
		stats := harness.Do[repository.DiffStatsOutput](s, actionRepositoryDiffStats, refs)
		if len(stats.DiffStats) != 1 || stats.DiffStats[0].Path != f.added || stats.DiffStats[0].Additions != 3 {
			e.T.Errorf("diff stats answered %+v, want the 3 lines %s added", stats.DiffStats, f.added)
		}
		diverged := harness.Do[repository.DivergingCommitsOutput](s, actionRepositoryDivergingCommits, refs)
		if diverged.Ahead != 1 || diverged.Behind != 0 {
			e.T.Errorf("diverging commits answered behind %d and ahead %d, want 0 and 1", diverged.Behind, diverged.Ahead)
		}

		batch := harness.Do[repository.BlobBatchOutput](s, actionRepositoryBlobBatch, map[string]any{
			"project_id": f.project.IDParam(),
			"files": []map[string]any{
				{"path": repositoryProbeFile},
				{"path": f.added, "ref": f.branch},
				{"path": "no-such-file.txt"},
			},
		})
		if len(batch.Blobs) != 2 || !slices.Equal(batch.Missing, []string{"no-such-file.txt"}) {
			e.T.Errorf("blob batch answered %d blobs and missing %v, want two blobs and no-such-file.txt missing", len(batch.Blobs), batch.Missing)
		}
		for _, blob := range batch.Blobs {
			content, err := base64.StdEncoding.DecodeString(blob.Content)
			if err != nil || int64(len(content)) != blob.Size || blob.Truncated {
				e.T.Errorf("blob %s answered %d bytes of %d (%v), want the whole file", blob.Path, len(content), blob.Size, err)
			}
		}
	})
}
