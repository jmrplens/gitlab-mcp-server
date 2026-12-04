// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// group_downloads_test.go covers the group routes the third layer of the
// R-ROUTE stack reaches that any instance serves: the download of a group's
// Markdown upload by its ID and by its secret, the download of a finished
// relations export, and the update and delete of a group label named in the
// request body rather than in the path.

package common

import (
	"encoding/base64"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/grouplabels"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupmarkdownuploads"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/grouprelationsexport"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// relationExportFinished is the status GitLab gives a relation whose export
// finished (BulkImports::Export).
const relationExportFinished = int64(1)

// TestGroupUploads_Download_ByIDAndBySecret_ReturnTheContent uploads a text
// file to a group on every surface and downloads it back by its ID and by its
// secret and name, holding both to the bytes uploaded.
func TestGroupUploads_Download_ByIDAndBySecret_ReturnTheContent(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("upldown"))
		params := map[string]any{"group_id": group.IDParam()}
		const content = "download me back"

		uploaded := uploadGroupText(e, s, params, "download.txt", content)
		byID := harness.Do[groupmarkdownuploads.DownloadOutput](s, actionGroupUploadDownloadByID, withParams(params, map[string]any{"upload_id": uploaded.ID}))
		assertDownloaded(e, "the download by id", byID.ContentBase64, content)

		secret, filename := uploadSecret(e, uploaded.URL)
		bySecret := harness.Do[groupmarkdownuploads.DownloadOutput](s, actionGroupUploadDownloadBySecret, withParams(params, map[string]any{"secret": secret, "filename": filename}))
		assertDownloaded(e, "the download by secret", bySecret.ContentBase64, content)
	})
}

// assertDownloaded holds a download's base64 content to the text uploaded.
func assertDownloaded(e *harness.Env, what, contentBase64, want string) {
	e.T.Helper()
	got, err := base64.StdEncoding.DecodeString(contentBase64)
	if err != nil || string(got) != want {
		e.T.Errorf("%s answered %q (%v), want %q", what, got, err, want)
	}
}

// TestGroupRelationsExport_Download_ReturnsTheFinishedRelation schedules a
// group's relations export on every surface, waits for its labels relation
// to finish, and downloads it. An instance with bulk import off refuses the
// schedule, and the scenario stops there as the schedule's own scenario does.
func TestGroupRelationsExport_Download_ReturnsTheFinishedRelation(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("reldown"))
		params := map[string]any{"group_id": group.IDParam()}

		if _, err := harness.Try[toolutil.VoidOutput](s, actionGroupRelationsSchedule, params); err != nil {
			if strings.Contains(err.Error(), "404") {
				e.Skipf("the relations export needs the bulk_import setting, which this instance has off: %s", firstLine(err.Error()))
			}
			e.T.Fatalf("group_relations_schedule: %v", err)
		}
		labels := withParams(params, map[string]any{"relation": "labels"})
		finished := harness.Eventually[grouprelationsexport.ListExportStatusOutput](s, actionGroupRelationsListStatus, labels, 3*time.Second, 3*time.Minute,
			func(out grouprelationsexport.ListExportStatusOutput) bool {
				return slices.ContainsFunc(out.Statuses, func(st grouprelationsexport.ExportStatusItem) bool {
					return st.Relation == "labels" && st.Status == relationExportFinished
				})
			})
		e.T.Logf("the labels relation of group %d finished exporting: %d status(es)", group.ID, len(finished.Statuses))

		downloaded := harness.Do[grouprelationsexport.DownloadOutput](s, actionGroupRelationsDownload, labels)
		if downloaded.Relation != "labels" || downloaded.SizeBytes == 0 || downloaded.ContentBase64 == "" {
			e.T.Errorf("%s answered %+v, want the labels relation's content", actionGroupRelationsDownload, downloaded)
		}
	})
}

// TestGroupLabels_BodySpellings_UpdateByIDAndNameThenDeleteByName creates a
// label in a group on every surface, updates it named in the body by its ID
// and then by its name, deletes it named in the body, and finds it gone.
func TestGroupLabels_BodySpellings_UpdateByIDAndNameThenDeleteByName(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("lblbody"))
		params := map[string]any{"group_id": group.IDParam()}
		name := e.Name("label")

		created := harness.Do[grouplabels.Output](s, actionGroupLabelCreate, withParams(params, map[string]any{"name": name, "color": "#FF0000"}))
		byID := harness.Do[grouplabels.Output](s, actionGroupLabelUpdateByBody, withParams(params, map[string]any{"label_id": created.ID, "color": "#00FF00"}))
		if byID.ID != created.ID || !strings.EqualFold(byID.Color, "#00FF00") {
			e.T.Errorf("%s by label_id answered %+v, want label %d in #00FF00", actionGroupLabelUpdateByBody, byID, created.ID)
		}
		byName := harness.Do[grouplabels.Output](s, actionGroupLabelUpdateByBody, withParams(params, map[string]any{"name": name, "description": "named in the body"}))
		if byName.ID != created.ID || byName.Description != "named in the body" {
			e.T.Errorf("%s by name answered %+v, want label %d with the new description", actionGroupLabelUpdateByBody, byName, created.ID)
		}

		harness.DoVoid(s, actionGroupLabelDeleteByName, withParams(params, map[string]any{"name": name}))
		listed := harness.Do[grouplabels.ListOutput](s, actionGroupLabelList, params)
		if slices.ContainsFunc(listed.Labels, func(l grouplabels.Output) bool { return l.ID == created.ID }) {
			e.T.Errorf("the group still lists label %q after its delete by name", name)
		}
	})
}
