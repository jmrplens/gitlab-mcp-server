// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// projectrelations_test.go covers a project's relations export and relation
// import, and the imports GitLab fetches itself: from a URL, from an AWS S3
// bucket and from a Git repository.
//
// The relations export is direct transfer's, which the Docker stack enables
// (bulk_import_enabled in setup-gitlab.sh), so it is driven to a finished
// relation and its archive. A relation import reads a project export, which
// needs the gitlab_project import source the instance leaves off, so that
// test holds the instance-global lock and enables it for its length. The
// imports GitLab fetches are aimed at addresses the Docker instance cannot
// fetch an archive from, so each is held to GitLab's own answer, and the
// Git import clones a fixture project into an empty one.

package common

import (
	"bytes"
	"context"
	"encoding/base64"
	"testing"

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

// answeredByGitLab asserts that a call the instance may serve or refuse came
// back either served or as GitLab's own refusal, never as a refusal before
// any request, and logs which.
func answeredByGitLab(e *harness.Env, id harness.ActionID, err error) {
	e.T.Helper()
	switch {
	case err == nil:
		e.T.Logf("%s was served", id)
	case harness.RefusedByGitLab(err):
		e.T.Logf("%s was refused by GitLab: %s", id, firstLine(err.Error()))
	default:
		e.T.Errorf("%s did not reach GitLab: %s", id, err)
	}
}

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
	enableImportSource(e)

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

		started := harness.Do[projectimportexport.RelationImportOutput](s, actionRelationImport, map[string]any{
			"path": target.Path, "relation": "issues", "content_base64": archive.ContentBase64,
		})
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

// TestProjectImport_FetchedByGitLab_ReachGitLab sends the imports GitLab
// fetches itself, on every surface: from a URL and from an S3 bucket the
// Docker instance cannot read an archive from, each held to GitLab's own
// answer, and from the Git repository of a fixture project into an empty
// project, held to the import GitLab accepted.
func TestProjectImport_FetchedByGitLab_ReachGitLab(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		name := e.Name("remoteimport")

		urlImport, err := harness.Try[projectimportexport.ImportStatusOutput](s, actionImportFromURL, map[string]any{
			"url": "http://127.0.0.1:1/e2e-absent-export.tar.gz", "path": name,
		})
		forgetImported(e, urlImport)
		answeredByGitLab(e, actionImportFromURL, err)

		s3Import, err := harness.Try[projectimportexport.ImportStatusOutput](s, actionImportFromS3, map[string]any{
			"region": "us-east-1", "bucket_name": "e2e-absent-bucket-0a1b2c", "file_key": "absent.tar.gz",
			"access_key_id": "AKIAE2EABSENT", "secret_access_key": "e2e-absent-secret", "path": name + "-s3",
		})
		forgetImported(e, s3Import)
		answeredByGitLab(e, actionImportFromS3, err)

		source := fixture.NewProject(e, fixture.WithNamePrefix("gitsource"))
		empty := fixture.NewProject(e, fixture.WithNamePrefix("gitempty"), fixture.WithoutReadme())
		token := e.Setting(fixture.SettingGitLabToken)
		imported := harness.Do[projectimportexport.ImportStatusOutput](s, actionImportGit, map[string]any{
			"project_id": empty.IDParam(), "import_url": fixture.InternalGitLabURL(e) + "/" + source.Path + ".git",
			"import_url_user": "oauth2", "import_url_password": token,
		})
		if imported.ID != empty.ID || imported.ImportStatus == "" || imported.ImportStatus == "none" {
			e.T.Errorf("import_git answered %+v, want project %d with the import scheduled", imported, empty.ID)
		}
	})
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
