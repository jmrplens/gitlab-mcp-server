// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// projectrelations_test.go covers a project's relations export and relation
// import, and the imports GitLab fetches itself: from a URL, from an AWS S3
// bucket and from a Git repository.
//
// The relations export is direct transfer's, which the Docker stack enables
// (bulk_import_enabled in test/e2e/internal/dockerrun/provision.go), so it is
// driven to a finished relation and its archive. A relation import reads a
// project export, which needs the gitlab_project import source the instance
// leaves off, so that test holds the instance-global lock and enables it for
// its length. The
// imports GitLab fetches are aimed at a URL the remote import blocks and a
// bucket that does not exist, so each is held to the 400 the create service
// answers naming what it refused, with the same source enabled, and the Git
// import clones a fixture project into an empty one.

package common

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projectimportexport"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The relations export and import, and the imports GitLab fetches itself.
const (
	actionRelationsExportSchedule harness.ActionID = "project.relations_export_schedule"
	actionRelationsExportStatus   harness.ActionID = "project.relations_export_status"
	actionRelationsExportDownload harness.ActionID = "project.relations_export_download"
	actionRelationImport          harness.ActionID = "project.relation_import"
	actionRelationImportStatus    harness.ActionID = "project.relation_import_status"
	actionImportFromURL           harness.ActionID = "project.import_from_url"
	actionImportFromS3            harness.ActionID = "project.import_from_s3"
	actionImportGit               harness.ActionID = "project.import_git"
)

// exportedRelation is the relation the export scenario waits for: labels, a
// relation every project has and one of the first GitLab exports.
const exportedRelation = "labels"

// TestProjectRelations_Export_FinishesAndDownloads schedules the relations
// export of a project of each surface's own, waits for its labels relation
// to finish and downloads that relation's archive.
func TestProjectRelations_Export_FinishesAndDownloads(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("relexport"))
		params := map[string]any{"project_id": project.IDParam()}

		drained := fixture.DrainSidekiqWithin(e.Ctx, e.Client(), exportDrainWait)
		scheduled := harness.Do[projectimportexport.MessageOutput](s, actionRelationsExportSchedule, params)
		if scheduled.Message == "" {
			e.T.Errorf("relations_export_schedule answered %+v, want GitLab's message", scheduled)
		}
		status := harness.Eventually(s, actionRelationsExportStatus, withParams(params, map[string]any{"relation": exportedRelation}),
			exportPollInterval, exportWait, func(out projectimportexport.RelationsExportStatusOutput) bool {
				return len(out.Relations) == 1 && out.Relations[0].Status == "finished"
			})
		if len(status.Relations) != 1 || status.Relations[0].Relation != exportedRelation {
			e.T.Fatalf("relations_export_status answered %+v, want the %s relation finished (the Sidekiq drain returned %t)", status, exportedRelation, drained)
		}
		every := harness.Do[projectimportexport.RelationsExportStatusOutput](s, actionRelationsExportStatus, params)
		if len(every.Relations) < 2 {
			e.T.Errorf("relations_export_status without a relation answered %d relations, want every exported one", len(every.Relations))
		}

		archive := harness.Do[projectimportexport.ExportDownloadOutput](s, actionRelationsExportDownload, withParams(params, map[string]any{"relation": exportedRelation}))
		decoded, err := base64.StdEncoding.DecodeString(archive.ContentBase64)
		if err != nil || archive.SizeBytes == 0 || !bytes.HasPrefix(decoded, gzipMagic) {
			e.T.Errorf("relations_export_download answered %d bytes (%v), want the gzip archive of the relation", archive.SizeBytes, err)
		}
	})
}

// TestProjectRelations_Import_TracksTheRelation exports a project, downloads
// the archive and imports its issues relation into another project, then
// reads the project's relation imports, on every surface, with the
// gitlab_project import source enabled for the length of the test.
func TestProjectRelations_Import_TracksTheRelation(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	enableImportSources(e, projectImportSource)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		source := fixture.NewProject(e, fixture.WithNamePrefix("relsource"))
		fixture.NewIssue(e, source, e.Name("relissue"))
		target := fixture.NewProject(e, fixture.WithNamePrefix("reltarget"))
		params := map[string]any{"project_id": source.IDParam()}

		fixture.DrainSidekiqWithin(e.Ctx, e.Client(), exportDrainWait)
		if scheduled := harness.Do[projectimportexport.ScheduleExportOutput](s, actionProjectExportSchedule, params); scheduled.Message == "" {
			e.T.Errorf("export_schedule answered %+v, want GitLab's message", scheduled)
		}
		exported := harness.Eventually(s, actionProjectExportStatus, params, exportPollInterval, exportWait,
			func(status projectimportexport.ExportStatusOutput) bool { return status.ExportStatus == "finished" })
		if exported.ExportStatus != "finished" {
			e.T.Fatalf("export_status answered %+v, want the export finished", exported)
		}
		archive := harness.Do[projectimportexport.ExportDownloadOutput](s, actionProjectExportDownload, params)

		started, err := importPastSourceLag[projectimportexport.RelationImportOutput](e, s, actionRelationImport, map[string]any{
			"path": target.Path, "relation": "issues", "content_base64": archive.ContentBase64,
		})
		if err != nil {
			e.T.Fatalf("%s: %v", actionRelationImport, err)
		}
		if started.ID == 0 || started.Relation != "issues" {
			e.T.Errorf("relation_import answered %+v, want a tracker of the issues relation", started)
		}
		imports := harness.Do[projectimportexport.RelationImportListOutput](s, actionRelationImportStatus, map[string]any{"project_id": target.IDParam()})
		found := false
		for _, item := range imports.Imports {
			found = found || item.ID == started.ID
		}
		if !found {
			e.T.Errorf("relation_import_status answered %+v, want the import %d it started", imports, started.ID)
		}
	})
}

// The archives the imports GitLab fetches are aimed at: a URL whose scheme
// the remote import refuses before it fetches anything, and a bucket that
// does not exist.
const (
	absentImportURL    = "http://127.0.0.1:1/e2e-absent-export.tar.gz"
	absentImportBucket = "e2e-absent-bucket-0a1b2c"
	absentImportKey    = "absent.tar.gz"
)

// remoteImportURLBlocked is how Import::GitlabProjects::CreateProjectService
// refuses a URL the remote file strategy's addressable_url validation blocks
// (app/services/import/gitlab_projects/file_acquisition_strategies/remote_file.rb
// accepts https alone), its first error, answered 400 through the route's
// render_api_error!.
const remoteImportURLBlocked = "File url is blocked"

// gitImportUser is the user name the Git import sends with the source's
// project access token, which GitLab authenticates by the token alone.
const gitImportUser = "e2e-import"

// TestProjectImport_FetchedByGitLab_ReachGitLab sends the imports GitLab
// fetches itself, on every surface: from a URL and from an S3 bucket the
// Docker instance cannot read an archive from, each held to the 400 the
// create service answers naming the URL it blocked or the bucket it could
// not open, which only that route writes, and from the Git repository of a
// fixture project into a project without a repository, held to the import
// GitLab accepted. The two remote imports refuse every call with 403 while
// the gitlab_project import source is off, and the Git import while the git
// source is, as the instance leaves both, so the test holds the
// instance-global lock and enables them for its length.
func TestProjectImport_FetchedByGitLab_ReachGitLab(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	enableImportSources(e, projectImportSource, gitImportSource)
	liftProjectImportLimit(e)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		name := e.Name("remoteimport")

		urlImport, err := importPastSourceLag[projectimportexport.ImportStatusOutput](e, s, actionImportFromURL, map[string]any{
			"url": absentImportURL, "path": name,
		})
		forgetImported(e, urlImport)
		refusedByTheImport(e, actionImportFromURL, err, remoteImportURLBlocked)

		s3Import, err := importPastSourceLag[projectimportexport.ImportStatusOutput](e, s, actionImportFromS3, map[string]any{
			"region": "us-east-1", "bucket_name": absentImportBucket, "file_key": absentImportKey,
			"access_key_id": "AKIAE2EABSENT", "secret_access_key": "e2e-absent-secret", "path": name + "-s3",
		})
		forgetImported(e, s3Import)
		refusedByTheImport(e, actionImportFromS3, err, absentImportBucket)

		source := fixture.NewProject(e, fixture.WithNamePrefix("gitsource"))
		target := projectWithoutRepository(e)
		// GitLab stores the import credentials on the target project's import
		// data and clones with them, so the clone is given a token of the
		// source project rather than the run's own admin token. Not a deploy
		// token: the route percent-encodes the credentials into the URL and
		// Import::ValidateRemoteGitEndpointService encodes them again, so the
		// plus sign every deploy token username carries reaches Gitaly as %2B
		// and the check refuses the remote. A project access token is accepted
		// whatever the user name, and neither half needs escaping.
		clone := fixture.NewProjectAccessToken(e, source)
		imported, err := importPastSourceLag[projectimportexport.ImportStatusOutput](e, s, actionImportGit, map[string]any{
			"project_id": target.IDParam(), "import_url": fixture.RepositoryURL(e, source),
			"import_url_user": gitImportUser, "import_url_password": clone.Value,
		})
		if err != nil {
			e.T.Fatalf("%s: %v", actionImportGit, err)
		}
		if imported.ID != target.ID || imported.ImportStatus == "" || imported.ImportStatus == "none" {
			e.T.Errorf("import_git answered %+v, want project %d with the import scheduled", imported, target.ID)
		}
	})
}

// importPastSourceLag sends an import and returns its first answer other
// than a 403. Every route of lib/api/project_import.rb, the relation import
// included, refuses with 403 while its import source is off, and a Puma
// process can serve the sources it cached for up to a minute after the test
// enabled them, or after the test before it restored them; a route refuses
// so before it creates or touches anything, so the next try starts from what
// the first found.
func importPastSourceLag[T any](e *harness.Env, s *harness.Session, id harness.ActionID, params map[string]any) (T, error) {
	e.T.Helper()
	var out T
	var err error
	pollErr := harness.Poll(e.Ctx, settingsLagInterval, settingsLagWait, func() (bool, string, error) {
		out, err = harness.Try[T](s, id, params)
		if err != nil && strings.Contains(err.Error(), "403") {
			return false, "the import source is not visible yet: " + firstLine(err.Error()), nil
		}
		return true, "", nil
	})
	if pollErr != nil {
		e.T.Fatalf("waiting for %s to be answered by more than the disabled import source: %v", id, pollErr)
	}
	return out, err
}

// projectWithoutRepository creates a project the Git import route accepts:
// one with no repository and no import in progress, which it otherwise
// refuses with 409 (lib/api/project_import.rb). Projects::CreateService
// creates a repository for every project except one created as an import,
// and POST /projects refuses an import_url that does not answer as a Git
// remote before it creates anything, so the project comes from a file
// import of bytes that are no archive: the create service accepts the
// upload, the importer leaves the repository to the archive it never
// extracts (Gitlab::ImportExport::Importer), and the import fails with no
// repository behind it. The project is handed over once it has failed: the
// retry of a failed import is what the route is for.
func projectWithoutRepository(e *harness.Env) fixture.Project {
	e.T.Helper()
	name := e.Name("gitempty")
	var started *gl.ImportStatus
	err := harness.Poll(e.Ctx, settingsLagInterval, settingsLagWait, func() (bool, string, error) {
		var importErr error
		started, _, importErr = e.Client().GL().ProjectImportExport.ImportFromFile(strings.NewReader("not an archive"),
			&gl.ImportFileOptions{Name: new(name), Path: new(name)}, gl.WithContext(e.Ctx))
		if importErr != nil && strings.Contains(importErr.Error(), "403") {
			return false, "the gitlab_project import source is not visible yet: " + firstLine(importErr.Error()), nil
		}
		return true, "", importErr
	})
	if err != nil {
		e.T.Fatalf("importing %s from bytes that are no archive: %v", name, err)
	}
	project := fixture.Project{ID: started.ID, Path: started.PathWithNamespace, Name: started.Name}
	e.Defer("project "+project.Path, func(ctx context.Context) error {
		return fixture.DeleteProject(ctx, e.Client(), project.ID, project.Path)
	})

	err = harness.Poll(e.Ctx, importStatusInterval, importStatusWait, func() (bool, string, error) {
		read, _, readErr := e.Client().GL().ProjectImportExport.ImportStatus(project.ID, gl.WithContext(e.Ctx))
		if readErr != nil {
			return false, "", readErr
		}
		switch read.ImportStatus {
		case "failed":
			return true, "", nil
		case "finished":
			return false, "", fmt.Errorf("the import of bytes that are no archive finished into %s", project.Path)
		}
		return false, "the import is " + read.ImportStatus, nil
	})
	if err != nil {
		e.T.Fatalf("waiting for the import into %s to fail: %v", project.Path, err)
	}
	return project
}

// liftProjectImportLimit turns off the per-user rate limit of project
// imports (project_import_limit, six a minute by default, 0 for none) for
// the length of the test, which sends six remote imports on top of any the
// tests before it sent in the same minute, and restores the limit it found.
// A 429 would otherwise stand where the create service's answer is held.
func liftProjectImportLimit(e *harness.Env) {
	e.T.Helper()
	settings, _, err := e.Client().GL().Settings.GetSettings(gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("reading the application settings: %v", err)
	}
	original := settings.ProjectImportLimit
	if original == 0 {
		return
	}
	if _, _, err = e.Client().GL().Settings.UpdateSettings(&gl.UpdateSettingsOptions{ProjectImportLimit: new(int64(0))}, gl.WithContext(e.Ctx)); err != nil {
		e.T.Fatalf("lifting the project import rate limit: %v", err)
	}
	e.Defer("project import rate limit restored", func(ctx context.Context) error {
		_, _, restoreErr := e.Client().GL().Settings.UpdateSettings(&gl.UpdateSettingsOptions{ProjectImportLimit: &original}, gl.WithContext(ctx))
		return restoreErr
	})
}

// refusedByTheImport asserts that a remote import came back as the create
// service's 400, whose message names what it refused: the blocked URL's
// validation, or the bucket it could not open (RemoteFileS3 names it whether
// the object was not found or the bucket could not be reached at all).
func refusedByTheImport(e *harness.Env, id harness.ActionID, err error, names string) {
	e.T.Helper()
	if !harness.RefusedByGitLab(err) {
		e.T.Errorf("%s answered %v, want the create service's refusal", id, err)
		return
	}
	assertMentions(e, string(id)+"'s refusal", err.Error(), ": 400", names)
}

// forgetImported registers the deletion of a project an import created,
// when GitLab accepted the import rather than refusing it.
func forgetImported(e *harness.Env, imported projectimportexport.ImportStatusOutput) {
	e.T.Helper()
	if imported.ID == 0 {
		return
	}
	e.Defer("imported project "+imported.PathWithNamespace, func(ctx context.Context) error {
		return fixture.DeleteProject(ctx, e.Client(), imported.ID, imported.PathWithNamespace)
	})
}
