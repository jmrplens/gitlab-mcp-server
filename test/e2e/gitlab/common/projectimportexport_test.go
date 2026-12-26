// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// projectimportexport_test.go covers a project's export and import: the
// schedule and the two status reads, which every surface asks of a project
// of its own; the refusal of an import while the instance's gitlab_project
// import source is disabled, which is how a fresh instance stands; and the
// round trip of an export downloaded and imported back as a new project,
// which needs that source enabled for the length of the test.
//
// The import source is an application setting, so the two tests that touch
// or depend on it hold the instance-global lock. GitLab's settings cache
// serves the old value for up to a minute after a change, and both tests
// wait that lag out rather than assume the change is visible at once.

package common

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projectimportexport"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The import sources GitLab's import routes need enabled, which a fresh
// instance leaves off (lib/api/project_import.rb): gitlab_project for the
// project imports, and git for POST /projects/:id/import/git.
const (
	projectImportSource = "gitlab_project"
	gitImportSource     = "git"
)

// The bounds of the waits this file makes: for Sidekiq's queues to empty
// before an export the round trip waits for, for a scheduled export to be
// picked up, for one to finish under the load of a whole suite, and for a
// settings change to reach GitLab's cache.
const (
	exportDrainWait     = 3 * time.Minute
	exportPollInterval  = 3 * time.Second
	exportStartedWait   = 90 * time.Second
	exportWait          = 5 * time.Minute
	settingsLagInterval = 5 * time.Second
	settingsLagWait     = 90 * time.Second
	// The import answers as soon as it is accepted, so its own completion is
	// waited for on the same budget the export takes.
	importStatusInterval = 3 * time.Second
	importStatusWait     = 5 * time.Minute
)

// gzipMagic opens every gzip stream, which is what an export archive is.
var gzipMagic = []byte{0x1f, 0x8b}

// TestProjectExport_ScheduleAndStatus_AnswerTheProject schedules the export
// of a project of each surface's own, reads the export status of the
// project and the import status of a project that was never imported.
//
// Replaces: TestMeta_ProjectExport
func TestProjectExport_ScheduleAndStatus_AnswerTheProject(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("exportstatus"))
		params := map[string]any{"project_id": project.IDParam()}

		// The export leaves a relation out in the one call GitLab's limit of
		// six exports a minute leaves room for, so the refusal of a relation
		// it cannot leave out is not asked for.
		scheduled := harness.Do[projectimportexport.ScheduleExportOutput](s, actionProjectExportSchedule, withParams(params, map[string]any{"excluded_relations": []string{"ci_pipelines"}}))
		if !strings.Contains(strings.ToLower(scheduled.Message), "scheduled") {
			e.T.Errorf("export_schedule answered %+v, want a message saying the export was scheduled", scheduled)
		}
		// Which state the export has reached is Sidekiq's business; that
		// the project leaves the none of a project nobody asked to export
		// is what is assertable here, and it is waited for rather than read
		// once, because the schedule returns before the job is picked up.
		status := harness.Eventually(s, actionProjectExportStatus, params, exportPollInterval, exportStartedWait,
			func(status projectimportexport.ExportStatusOutput) bool {
				return status.ExportStatus != "" && status.ExportStatus != "none"
			})
		if status.ID != project.ID {
			e.T.Errorf("export_status answered %+v, want project %d", status, project.ID)
		}
		imported := harness.Do[projectimportexport.ImportStatusOutput](s, actionProjectImportStatus, params)
		if imported.ID != project.ID || imported.ImportStatus != "none" {
			e.T.Errorf("import_status answered %+v, want project %d with the import status none, since the fixture created it", imported, project.ID)
		}
	})
}

// TestProjectImport_FromFile_RefusedWhileTheSourceIsDisabled shows, on every
// surface, that an import is refused as forbidden while the instance does
// not enable the gitlab_project import source, which is how the Docker
// instance stands. The refusal comes before the archive is read, so the
// archive is a few bytes that are no archive at all.
//
// Replaces: TestMeta_ProjectExportDownloadImport
func TestProjectImport_FromFile_RefusedWhileTheSourceIsDisabled(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	if slices.Contains(readImportSources(e), projectImportSource) {
		e.Skipf("this instance enables the %s import source, and the scenario asserts the refusal of a disabled one", projectImportSource)
	}

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		name := e.Name("refusedimport")
		params := map[string]any{"content_base64": base64.StdEncoding.EncodeToString([]byte("not an archive")), "name": name, "path": name}

		// Polled rather than asked once, because the settings cache can
		// still serve an enabled source for a minute after a test restored
		// the disabled one; an answer other than the refusal is the lag.
		var refused string
		err := harness.Poll(e.Ctx, settingsLagInterval, settingsLagWait, func() (bool, string, error) {
			_, tryErr := harness.Try[projectimportexport.ImportStatusOutput](s, actionProjectImportFromFile, params)
			if tryErr == nil {
				return false, "the import was accepted, so the disabled source is not visible yet", nil
			}
			if !strings.Contains(tryErr.Error(), "403") {
				return false, "the import was refused for another reason than the disabled source: " + firstLine(tryErr.Error()), nil
			}
			refused = tryErr.Error()
			return true, "", nil
		})
		if err != nil {
			e.T.Fatalf("waiting for the import to be refused as forbidden: %v", err)
		}
		assertMentions(e, "the refusal of an import while the source is disabled", refused, "access denied")
	})
}

// TestProjectExport_DownloadAndImport_RoundTrips schedules the export of a
// project of each surface's own, waits for it to finish, downloads the
// archive and imports it back as a new project, with the gitlab_project
// import source enabled for the length of the test.
//
// An export is some seventy relation jobs and a worker that waits on them,
// all queued behind whatever the scenarios before it left: on the licensed
// run of 19.4.1 the parallel export worker waited 139 seconds for its turn and
// the relation jobs up to 100 each, which put two of three surfaces past the
// five minutes the export is given. Sidekiq's queues are therefore drained
// before each export is scheduled, so the wait measures the export and not the
// queue, and the failure says what the drain returned: true when it saw the
// queues empty, and also when it could not read them.
//
// Replaces: TestMeta_ProjectExportDownloadImport
func TestProjectExport_DownloadAndImport_RoundTrips(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	enableImportSources(e, projectImportSource)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("roundtrip"))
		params := map[string]any{"project_id": project.IDParam()}

		drained := fixture.DrainSidekiqWithin(e.Ctx, e.Client(), exportDrainWait)
		scheduled := harness.Do[projectimportexport.ScheduleExportOutput](s, actionProjectExportSchedule, params)
		if !strings.Contains(strings.ToLower(scheduled.Message), "scheduled") {
			e.T.Errorf("export_schedule answered %+v, want a message saying the export was scheduled", scheduled)
		}
		finished := harness.Eventually(s, actionProjectExportStatus, params, exportPollInterval, exportWait,
			func(status projectimportexport.ExportStatusOutput) bool { return status.ExportStatus == "finished" })
		if finished.ID != project.ID {
			e.T.Errorf("export_status answered %+v, want project %d (the Sidekiq drain before it returned %t: queues seen empty, or unreadable)", finished, project.ID, drained)
		}

		archive := harness.Do[projectimportexport.ExportDownloadOutput](s, actionProjectExportDownload, params)
		decoded, err := base64.StdEncoding.DecodeString(archive.ContentBase64)
		if err != nil || archive.SizeBytes == 0 || len(decoded) != archive.SizeBytes || !bytes.HasPrefix(decoded, gzipMagic) {
			e.T.Fatalf("export_download answered %d bytes that decode to %d with error %v, want a gzip archive of the size it reports", archive.SizeBytes, len(decoded), err)
		}

		// GitLab 19.6 checks the import source again in the Sidekiq job that
		// loads the archive, whose settings cache can still hold the
		// disabled source after the API admitted the import: such an import
		// fails with the source named as disabled. It is imported again,
		// under a new name, until the window the cache lags by has passed.
		deadline := time.Now().Add(settingsLagWait)
		for attempt := 1; ; attempt++ {
			name := e.Name(fmt.Sprintf("imported%d", attempt))
			imported := importArchive(e, s, archive.ContentBase64, name)
			if imported.ID == 0 || imported.ImportStatus == "" || imported.Path != name {
				e.T.Errorf("import_from_file answered %+v, want the project %q with an ID and an import status", imported, name)
			}
			// The answer above is the import accepted, not the import done,
			// so the status is read until GitLab says the archive was loaded.
			unfinished := importFinished(e, s, imported.ID)
			if unfinished != nil && strings.Contains(unfinished.Error(), "import source is disabled") && time.Now().Before(deadline) {
				continue
			}
			if unfinished != nil {
				e.T.Error(unfinished)
			}
			break
		}
	})
}

// importFinished polls the import status of a project until GitLab reports
// the archive loaded, and returns why it did not for an import that will not
// finish.
func importFinished(e *harness.Env, s *harness.Session, projectID int64) error {
	e.T.Helper()

	// The ID as a string, like every other call in this file: project_id is
	// toolutil.StringOrInt, whose own comment says it exists because models
	// send numeric IDs as JSON numbers, and the SDK validates the argument
	// against the published schema ("type": "string") before that tolerance
	// can run. Passing the number here is refused client-side in a
	// millisecond and never reaches the server.
	params := map[string]any{"project_id": strconv.FormatInt(projectID, 10)}
	last := "none"
	// The read is allowed to fail transiently while GitLab settles, and an
	// earlier version treated every failure as transient and dropped it. A run
	// where every read failed then reported a five-minute timeout with a last
	// status of "none" and no reason at all, which is the least actionable
	// thing an e2e failure can say. The error is kept, reported, and stops the
	// poll once it has repeated enough times to be the answer rather than a
	// hiccup.
	var lastErr error
	consecutive := 0
	reasonless := 0
	err := harness.Poll(e.Ctx, importStatusInterval, importStatusWait, func() (bool, string, error) {
		status, tryErr := harness.Try[projectimportexport.ImportStatusOutput](s, actionProjectImportStatus, params)
		if tryErr != nil {
			lastErr = tryErr
			consecutive++
			if consecutive >= importStatusFailuresAllowed {
				return false, "", fmt.Errorf("import_status failed %d times in a row: %w", consecutive, tryErr)
			}
			return false, "import_status error: " + firstLine(tryErr.Error()), nil
		}
		consecutive = 0
		last = status.ImportStatus
		if last == "failed" {
			// GitLab marks an import failed before it writes why:
			// ProjectImportState#mark_as_failed runs fail_op, whose
			// transition hooks send the completion notification, and only
			// then writes last_error. A read in between finds the failure
			// without its reason, which the round trip needs to tell a
			// disabled source from any other failure, so it is read again.
			if status.ImportError == "" && reasonless < importErrorLagReads {
				reasonless++
				return false, "status=failed, its reason not written yet", nil
			}
			return false, "", fmt.Errorf("the import failed: %s", status.ImportError)
		}
		return last == "finished", "status=" + last, nil
	})
	if err != nil {
		lastRead := "<nil>"
		if lastErr != nil {
			lastRead = lastErr.Error()
		}
		return fmt.Errorf("the import of project %d never finished (last status %q, last read error %s): %w",
			projectID, last, lastRead, err)
	}
	return nil
}

// importStatusFailuresAllowed is how many consecutive failed status reads are
// taken as settling rather than as the answer. Beyond it the poll ends naming
// the error, so a broken read costs one interval times this rather than the
// whole window.
const importStatusFailuresAllowed = 10

// importErrorLagReads is how many reads of a failed import that carries no
// reason yet are made before the failure is reported as it stands. On the
// licensed run of 19.7.0 one read landed between the state and its reason,
// and the round trip took the disabled source it retries for as a failure.
const importErrorLagReads = 5

// projectImportRateWait is how long an import GitLab refused for its project
// import rate limit waits before the next attempt.
//
// GitLab admits project_import_limit imports per user in a period of one
// minute (6 by default: the application setting's default and the period of
// the project_import rule in its Labkit rate limits), and every file import
// counts once the source check has passed it. The counter's window opens with
// the first import it counts and a refusal does not extend it, so a refusal
// is answered at most a minute before the window closes, and a minute with a
// few seconds of margin always reaches a new one. The round trip below can
// reach the limit on its own: three surfaces each import at least once, and
// one whose import lands while the Sidekiq job still sees the source disabled
// imports again under a new name.
const projectImportRateWait = 65 * time.Second

// projectImportRateWaits is how many rate limit refusals one import waits
// out. One window is enough unless something else imported as the same user
// in the next one, and a third refusal is reported rather than waited
// through, so a limit set lower than the scenario needs costs two windows and
// not the whole attempt budget.
const projectImportRateWaits = 2

// importArchive imports an archive as a new project and registers the
// imported project's deletion. It retries the refusal GitLab's settings cache
// makes while the enabled source is not visible yet, with a delay growing by
// ten seconds, and waits out GitLab's project import rate limit for its whole
// window, at most projectImportRateWaits times. The six attempts therefore
// wait at most two windows and three of the growing delays, about four
// minutes, and usually not at all.
func importArchive(e *harness.Env, s *harness.Session, contentBase64, name string) projectimportexport.ImportStatusOutput {
	e.T.Helper()
	params := map[string]any{"content_base64": contentBase64, "name": name, "path": name}
	if e.GitLabAtLeast(18, 7) {
		params["namespace_path"] = e.Runtime().Username
	}

	rateRefusals := 0
	imported, err := harness.RetryPaced(e.Ctx, e.T, "import_from_file", 6, 10*time.Second, func(int) (projectimportexport.ImportStatusOutput, harness.Pace, error) {
		out, tryErr := harness.Try[projectimportexport.ImportStatusOutput](s, actionProjectImportFromFile, params)
		switch {
		case tryErr == nil:
			return out, harness.Pace{}, nil
		case isRateLimitRefusal(tryErr):
			rateRefusals++
			return out, harness.Pace{
				Retry:  rateRefusals <= projectImportRateWaits,
				Reason: fmt.Sprintf("GitLab's project import rate limit refused it (refusal %d of the %d waited out); waiting out its one-minute window", rateRefusals, projectImportRateWaits),
				Wait:   projectImportRateWait,
			}, tryErr
		case strings.Contains(tryErr.Error(), "403"):
			return out, harness.Pace{Retry: true, Reason: "the enabled import source is not visible yet"}, tryErr
		default:
			return out, harness.Pace{}, tryErr
		}
	})
	if err != nil {
		e.T.Fatalf("importing the archive as %q: %v", name, err)
	}
	e.Defer("imported project "+imported.PathWithNamespace, func(ctx context.Context) error {
		return fixture.DeleteProject(ctx, e.Client(), imported.ID, imported.PathWithNamespace)
	})
	return imported
}

// isRateLimitRefusal reports whether a tool error is GitLab's 429, by the
// status and the words the server classifies a 429 with together, since a
// bare number can sit inside a generated name or an ID.
func isRateLimitRefusal(err error) bool {
	message := err.Error()
	return strings.Contains(message, "429") && strings.Contains(message, "too many requests")
}

// readImportSources reads the instance's enabled import sources.
func readImportSources(e *harness.Env) []string {
	e.T.Helper()
	settings, _, err := e.Client().GL().Settings.GetSettings(gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("reading the application settings: %v", err)
	}
	return settings.ImportSources
}

// enableImportSources adds the import sources named to the instance for the
// length of the test, restoring the sources it found when the test ends. An
// instance that already enables every one of them is left alone.
func enableImportSources(e *harness.Env, sources ...string) {
	e.T.Helper()
	original := readImportSources(e)
	enabled := slices.Clone(original)
	for _, source := range sources {
		if !slices.Contains(enabled, source) {
			enabled = append(enabled, source)
		}
	}
	if len(enabled) == len(original) {
		return
	}
	if _, _, err := e.Client().GL().Settings.UpdateSettings(&gl.UpdateSettingsOptions{ImportSources: &enabled}, gl.WithContext(e.Ctx)); err != nil {
		e.T.Fatalf("enabling the %v import sources: %v", sources, err)
	}
	e.Defer("import sources restored", func(ctx context.Context) error {
		_, _, err := e.Client().GL().Settings.UpdateSettings(&gl.UpdateSettingsOptions{ImportSources: &original}, gl.WithContext(ctx))
		return err
	})
}
