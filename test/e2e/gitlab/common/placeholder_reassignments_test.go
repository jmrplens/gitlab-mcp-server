// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// placeholder_reassignments_test.go covers the placeholder reassignment
// routes of a top-level group. A fresh group received no import, so GitLab
// refuses the download with the sentence that no placeholder awaits
// reassignment, and accepts an upload in the CSV layout it hands out, which
// it processes asynchronously.

package common

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/placeholderreassignments"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// reassignmentCSV is a file in the layout GitLab's download hands out
// (Import::SourceUsers::GenerateCsvService), with one row naming a source
// user no import created and no target, which the asynchronous worker skips.
const reassignmentCSV = "Source host,Import type,Source user identifier,Source user name,Source username,GitLab username,GitLab public email\n" +
	"https://source.example,gitlab_migration,999999,Nobody,nobody,,\n"

// TestPlaceholderReassignments_FreshGroup_RefusesTheDownloadAndAcceptsAnUpload
// downloads the pending reassignments of a group no import reached, which
// GitLab refuses with its reason, and uploads a file in the layout GitLab
// hands out, which it accepts for asynchronous processing, on every surface.
func TestPlaceholderReassignments_FreshGroup_RefusesTheDownloadAndAcceptsAnUpload(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("placeholders"))
		params := map[string]any{"group_id": group.IDParam()}

		harness.ExpectToolError(s, actionGroupPlaceholderReassignmentDownload, params, "No placeholder users are awaiting reassignment")

		uploaded := harness.Do[placeholderreassignments.UploadOutput](s, actionGroupPlaceholderReassignmentUpload, withParams(params, map[string]any{
			"filename":       "reassignments.csv",
			"content_base64": base64.StdEncoding.EncodeToString([]byte(reassignmentCSV)),
		}))
		if !strings.Contains(uploaded.Message, "being processed") {
			e.T.Errorf("%s answered %+v, want GitLab's acknowledgement", actionGroupPlaceholderReassignmentUpload, uploaded)
		}
	})
}
