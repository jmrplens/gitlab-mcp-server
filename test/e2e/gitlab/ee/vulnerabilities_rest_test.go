// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// vulnerabilities_rest_test.go covers the vulnerability REST routes R-ROUTE's
// fifth wave reached (issue 1617): a vulnerability's issue links, its notes
// and its AI detection flag on the project the SAST report fixture fills, and
// the exports of a project, a group and the instance Security Dashboard, the
// archive export of a project and the refusal of a dependency occurrence that
// does not exist, none of which needs a vulnerability to exist; and the
// creation of a vulnerability from a finding, held to the create service's
// refusal of a finding the project does not hold.

package ee

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/vulnerabilities"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The wait for an export to finish, which runs on Sidekiq behind whatever
// else the instance is doing.
const (
	vulnerabilityExportWait     = 3 * time.Minute
	vulnerabilityExportInterval = 3 * time.Second
)

// missingOccurrenceID is a dependency occurrence ID no instance holds.
const missingOccurrenceID = 999999999

// actionVulnerabilityCreateFromFinding creates a vulnerability from a
// finding of a project that has none.
const actionVulnerabilityCreateFromFinding harness.ActionID = "vulnerability.create_from_finding"

// missingFindingID is a vulnerability finding ID no instance holds.
const missingFindingID = 999999999

// findingNotAttachable is the refusal Vulnerabilities::CreateService adds
// when the project holds no finding of that ID without a vulnerability
// (ee/app/services/vulnerabilities/create_service.rb), which GitLab answers
// 400 through the route's render_validation_error!. Only that service
// writes it, so it proves the request reached the route.
const findingNotAttachable = "finding is not found or is already attached to a vulnerability"

// TestVulnerabilityCreateFromFinding_NoUnattachedFinding_RefusedByTheService
// asks, on every surface, for a vulnerability from a finding a fresh project
// of the surface's own does not hold. A current GitLab stores every finding
// with its vulnerability, so no fixture can make one this route accepts; the
// scenario holds GitLab's answer to the route's own parameter instead, a
// 400 only the create service writes, which a route that is not mounted or
// a refused credential never answers.
func TestVulnerabilityCreateFromFinding_NoUnattachedFinding_RefusedByTheService(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("vulncreate"))
		_, err := harness.Try[vulnerabilities.CreateFromFindingOutput](s, actionVulnerabilityCreateFromFinding, map[string]any{
			"project_id": project.IDParam(), "finding_id": missingFindingID,
		})
		if !harness.RefusedByGitLab(err) {
			e.T.Fatalf("create_from_finding answered %v, want GitLab's refusal of the finding", err)
		}
		assertMentions(e, "the creation from a finding the project does not hold", err.Error(), findingNotAttachable)
	})
}

// TestVulnerabilityREST_SASTReport_LinksNotesAndFlags builds the SAST report
// once and, on every surface, takes the surface's own vulnerability through
// an issue link created, listed and removed, a note created, read, listed,
// edited and deleted, and an AI detection result recorded twice from the
// surface's own origin: the first creates the origin's flag and the second
// updates it.
func TestVulnerabilityREST_SASTReport_LinksNotesAndFlags(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedRunner, harness.Tier(edition.Ultimate)), harness.Locks(harness.LockRunner))

	harness.SurfacesWith(e, buildVulnerabilityFixture, func(e *harness.Env, surface harness.Surface, f vulnerabilityFixture) {
		s := e.On(surface)
		own := f.reported[slices.Index(harness.AllSurfaces(), surface)%len(f.reported)]
		_, numericID, err := toolutil.ParseGID(own.ID)
		if err != nil {
			e.T.Fatalf("GitLab's report answered vulnerability %q, which is no global ID: %v", own.ID, err)
		}
		checkVulnerabilityIssueLinks(e, s, f.project, own.ID, numericID)
		checkVulnerabilityNotes(e, s, surface, f.project, own.ID)
		checkVulnerabilityAIDetection(e, s, surface, own.ID, numericID)
	})
}

// checkVulnerabilityIssueLinks relates an issue of its own to the
// vulnerability, finds it in the listing, removes the link and reads the
// listing without it. The global ID and the numeric one name the same
// vulnerability, so the create takes one and the list the other.
func checkVulnerabilityIssueLinks(e *harness.Env, s *harness.Session, project fixture.Project, globalID string, numericID int64) {
	e.T.Helper()
	issue := fixture.NewIssue(e, project, e.Name("vulnlink"))
	link := harness.Do[vulnerabilities.IssueLinkOutput](s, actionVulnerabilityIssueLinkCreate, map[string]any{
		"vulnerability_id": globalID, "target_issue_iid": issue.IID,
	})
	if link.ID == 0 || link.Issue == nil || link.Issue.IID != issue.IID || link.Vulnerability == nil || link.Vulnerability.ID != numericID {
		e.T.Fatalf("issue_link_create answered %+v, want a link between vulnerability %d and issue #%d", link, numericID, issue.IID)
	}
	listed := harness.Do[vulnerabilities.IssueLinkListOutput](s, actionVulnerabilityIssueLinkList, map[string]any{"vulnerability_id": numericID})
	if !slices.ContainsFunc(listed.Issues, func(i vulnerabilities.RelatedIssueOutput) bool {
		return i.IID == issue.IID && i.VulnerabilityLinkID == link.ID && i.VulnerabilityLinkType == "related"
	}) {
		e.T.Errorf("issue_link_list answered %+v, want issue #%d related through link %d", listed.Issues, issue.IID, link.ID)
	}
	removed := harness.Do[vulnerabilities.IssueLinkOutput](s, actionVulnerabilityIssueLinkDelete, map[string]any{
		"vulnerability_id": globalID, "issue_link_id": link.ID,
	})
	if removed.ID != link.ID {
		e.T.Errorf("issue_link_delete answered link %d, want %d", removed.ID, link.ID)
	}
	after := harness.Do[vulnerabilities.IssueLinkListOutput](s, actionVulnerabilityIssueLinkList, map[string]any{"vulnerability_id": globalID})
	if slices.ContainsFunc(after.Issues, func(i vulnerabilities.RelatedIssueOutput) bool { return i.VulnerabilityLinkID == link.ID }) {
		e.T.Errorf("issue_link_list after the delete still answers link %d: %+v", link.ID, after.Issues)
	}
}

// checkVulnerabilityNotes comments on the vulnerability and takes the note
// through its read, the listing, an edit and the delete.
func checkVulnerabilityNotes(e *harness.Env, s *harness.Session, surface harness.Surface, project fixture.Project, globalID string) {
	e.T.Helper()
	base := map[string]any{"project_id": project.IDParam(), "vulnerability_id": globalID}
	body := fmt.Sprintf("e2e note on %s", surface)
	note := harness.Do[vulnerabilities.NoteOutput](s, actionVulnerabilityNoteCreate, withParams(base, map[string]any{"body": body}))
	if note.ID == 0 || note.Body != body {
		e.T.Fatalf("note_create answered %+v, want a note reading %q", note, body)
	}
	withNote := withParams(base, map[string]any{"note_id": note.ID})
	if got := harness.Do[vulnerabilities.NoteOutput](s, actionVulnerabilityNoteGet, withNote); got.ID != note.ID || got.Body != body {
		e.T.Errorf("note_get answered %+v, want note %d", got, note.ID)
	}
	notes := harness.Do[vulnerabilities.NoteListOutput](s, actionVulnerabilityNoteList, withParams(base, map[string]any{"activity_filter": "only_comments", "sort": "asc"}))
	if !slices.ContainsFunc(notes.Notes, func(n vulnerabilities.NoteOutput) bool { return n.ID == note.ID }) {
		e.T.Errorf("note_list answered %+v, want note %d among the comments", notes.Notes, note.ID)
	}
	edited := harness.Do[vulnerabilities.NoteOutput](s, actionVulnerabilityNoteUpdate, withParams(withNote, map[string]any{"body": body + " (edited)"}))
	if edited.Body != body+" (edited)" {
		e.T.Errorf("note_update answered body %q, want the edited one", edited.Body)
	}
	harness.DoVoid(s, actionVulnerabilityNoteDelete, withNote)
	remaining := harness.Do[vulnerabilities.NoteListOutput](s, actionVulnerabilityNoteList, base)
	if slices.ContainsFunc(remaining.Notes, func(n vulnerabilities.NoteOutput) bool { return n.ID == note.ID }) {
		e.T.Errorf("note_list after the delete still answers note %d", note.ID)
	}
}

// checkVulnerabilityAIDetection records an AI detection result twice from
// an origin of the surface's own, so no surface finds another's flag: the
// first creates the origin's flag and the second updates it.
func checkVulnerabilityAIDetection(e *harness.Env, s *harness.Session, surface harness.Surface, globalID string, numericID int64) {
	e.T.Helper()
	detection := map[string]any{
		"vulnerability_id": globalID, "confidence_score": 20,
		"description": "e2e: the input never reaches the query", "origin": "e2e-" + string(surface),
	}
	first := harness.Do[vulnerabilities.AIDetectionOutput](s, actionVulnerabilityAIDetectionUpdate, detection)
	if !first.Created || first.VulnerabilityID != numericID || first.Message == "" {
		e.T.Errorf("the first ai_detection_update answered %+v, want the origin's flag created on vulnerability %d", first, numericID)
	}
	second := harness.Do[vulnerabilities.AIDetectionOutput](s, actionVulnerabilityAIDetectionUpdate, withParams(detection, map[string]any{"confidence_score": 90}))
	if second.Created {
		e.T.Errorf("the second ai_detection_update answered %+v, want the origin's flag updated rather than created", second)
	}
}

// TestVulnerabilityExports_ProjectGroupAndInstance_CreateReadAndDownload
// exports, on every surface, a fresh project's vulnerabilities as CSV and
// reads the file once it finished, creates a group's and the instance
// Security Dashboard's exports and reads them back, takes an archive export
// of the project to its file, and asks for the vulnerabilities of a
// dependency occurrence that does not exist.
func TestVulnerabilityExports_ProjectGroupAndInstance_CreateReadAndDownload(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate)))

	type exportFixture struct {
		project fixture.Project
		group   fixture.Group
	}
	harness.SurfacesWith(e, func(e *harness.Env) exportFixture {
		return exportFixture{
			project: fixture.NewProject(e, fixture.WithNamePrefix("vulnexport")),
			group:   fixture.NewGroup(e, fixture.WithGroupNamePrefix("vulnexport")),
		}
	}, func(e *harness.Env, surface harness.Surface, f exportFixture) {
		s := e.On(surface)

		created := harness.Do[vulnerabilities.ExportOutput](s, actionVulnerabilityExportProjectCreate, map[string]any{
			"project_id": f.project.IDParam(), "export_format": "csv", "send_email": false,
			"filters": map[string]any{"severity": []string{"critical", "high"}},
		})
		if created.ID == 0 || created.Format != "csv" || created.ProjectID == nil || *created.ProjectID != f.project.ID {
			e.T.Fatalf("export_project_create answered %+v, want a CSV export of project %d", created, f.project.ID)
		}
		waitForExport(e, s, actionVulnerabilityExportGet, created.ID)
		file := harness.Do[vulnerabilities.ExportDownloadOutput](s, actionVulnerabilityExportDownload, map[string]any{"export_id": created.ID})
		if file.ExportID != created.ID || file.SizeBytes == 0 || !strings.Contains(file.Content, ",") {
			e.T.Errorf("export_download answered %+v, want the CSV of export %d as text", file, created.ID)
		}

		group := harness.Do[vulnerabilities.ExportOutput](s, actionVulnerabilityExportGroupCreate, map[string]any{"group_id": f.group.Path})
		if group.ID == 0 || group.GroupID == nil || *group.GroupID != f.group.ID {
			e.T.Errorf("export_group_create answered %+v, want an export of group %d", group, f.group.ID)
		}
		instance := harness.Do[vulnerabilities.ExportOutput](s, actionVulnerabilityExportInstanceCreate, map[string]any{"export_format": "csv"})
		if instance.ID == 0 || instance.Format != "csv" {
			e.T.Errorf("export_instance_create answered %+v, want a CSV export", instance)
		}
		if read := harness.Do[vulnerabilities.ExportOutput](s, actionVulnerabilityExportGet, map[string]any{"export_id": instance.ID}); read.ID != instance.ID {
			e.T.Errorf("export_get answered export %d, want %d", read.ID, instance.ID)
		}

		today := time.Now().UTC()
		archive := harness.Do[vulnerabilities.ArchiveExportOutput](s, actionVulnerabilityArchiveExportCreate, map[string]any{
			"project_id": f.project.IDParam(), "start_date": today.AddDate(-1, 0, 0).Format(time.DateOnly), "end_date": today.Format(time.DateOnly),
		})
		if archive.ID == 0 || archive.ProjectID != f.project.ID {
			e.T.Fatalf("archive_export_create answered %+v, want an archive export of project %d", archive, f.project.ID)
		}
		waitForExport(e, s, actionVulnerabilityArchiveExportGet, archive.ID)
		archived := harness.Do[vulnerabilities.ExportDownloadOutput](s, actionVulnerabilityArchiveExportDownload, map[string]any{"export_id": archive.ID})
		if archived.ExportID != archive.ID || archived.ContentBase64 != "" {
			e.T.Errorf("archive_export_download answered %+v, want the CSV of archive export %d as text", archived, archive.ID)
		}

		refused := harness.Refused(s, actionVulnerabilityOccurrenceList, map[string]any{"occurrence_id": missingOccurrenceID}, harness.FailureNotFound)
		assertMentions(e, "the vulnerabilities of a missing dependency occurrence", refused, "occurrence")
	})
}

// exportStatus is the one field of an export and an archive export the wait
// reads.
type exportStatus struct {
	Status string `json:"status"`
}

// waitForExport polls an export or archive export through the surface's own
// read until it finished, failing the test when it failed or the budget ran
// out. Both reads answer the status alone the poll needs, so it decodes only
// that.
func waitForExport(e *harness.Env, s *harness.Session, read harness.ActionID, id int64) {
	e.T.Helper()
	err := harness.Poll(e.Ctx, vulnerabilityExportInterval, vulnerabilityExportWait, func() (bool, string, error) {
		got := harness.Do[exportStatus](s, read, map[string]any{"export_id": id})
		switch got.Status {
		case "finished":
			return true, "", nil
		case "failed":
			return false, "", fmt.Errorf("export %d failed", id)
		default:
			return false, fmt.Sprintf("export %d is %s", id, got.Status), nil
		}
	})
	if err != nil {
		e.T.Fatalf("%s: export %d did not finish within %s: %v", read, id, vulnerabilityExportWait, err)
	}
}
