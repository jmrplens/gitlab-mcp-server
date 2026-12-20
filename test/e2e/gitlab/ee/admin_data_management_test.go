// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// admin_data_management_test.go covers the data management API, the GitLab
// Premium experiment that reads the records of a data model Geo replicates
// and recalculates their checksums. A Docker instance is no Geo primary, so
// the scenario reads the projects and one of them, and holds both checksum
// recalculations to the 400 GitLab answers on any other site.

package ee

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/datamanagement"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// dataModel is the plural model name the scenario reads: every instance has
// projects, and GitLab refuses the singular.
const dataModel = "projects"

// notPrimaryRefusal is the text of GitLab's own 400 for a checksum
// recalculation on a site that is not a Geo primary. The scenario looks for
// these words, not "primary site": the handler's hint for every 400 already
// says "primary site", so that phrase would match any 400.
const notPrimaryRefusal = "Endpoint only available on primary site"

// TestAdminDataManagement_ReadAndChecksumRefusal lists the projects model,
// reads the project the fixture created by its identifier, and holds the
// recalculation of one record's checksum and of the whole model's to the
// refusal of a site that is not a Geo primary, on every surface.
func TestAdminDataManagement_ReadAndChecksumRefusal(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin))
	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("adm-datamgmt"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		listed := harness.Do[datamanagement.ListOutput](s, actionAdminDataList, map[string]any{
			"model_name": dataModel, "identifiers": []string{project.IDParam()},
		})
		if len(listed.Records) != 1 || listed.Records[0].RecordIdentifier.String() != project.IDParam() || listed.Records[0].ModelClass != "Project" {
			e.T.Fatalf("%s answered %+v, want the fixture project %s", actionAdminDataList, listed.Records, project.IDParam())
		}

		named := map[string]any{"model_name": dataModel, "record_identifier": project.IDParam()}
		record := harness.Do[datamanagement.Record](s, actionAdminDataGet, named)
		if record.RecordIdentifier.String() != project.IDParam() || record.ModelClass != "Project" {
			e.T.Errorf("%s answered %+v, want the fixture project", actionAdminDataGet, record)
		}
		if e.GitLabAtLeast(19, 7) && (len(record.Links) == 0 || record.Links[0].Link == "" || record.Links[0].Text == "") {
			e.T.Errorf("%s answered the links %+v, want the pages about the project", actionAdminDataGet, record.Links)
		}

		// Only the Docker stack is known not to be a Geo primary, which is
		// what the checksum routes refuse here; a self-hosted primary would
		// answer them, so the refusals are held on Docker alone.
		if !e.DockerMode() {
			e.T.Logf("the checksum refusals hold only on a site that is not a Geo primary, which only the Docker stack guarantees")
			return
		}
		refusal := harness.Refused(s, actionAdminDataChecksum, map[string]any{"model_name": dataModel, "record_identifier": project.ID}, harness.FailureToolError)
		if !strings.Contains(refusal, notPrimaryRefusal) {
			e.T.Errorf("%s was refused with %q, want the refusal of a site that is not a Geo primary", actionAdminDataChecksum, firstLine(refusal))
		}
		refusal = harness.Refused(s, actionAdminDataChecksumAll, map[string]any{"model_name": dataModel}, harness.FailureToolError)
		if !strings.Contains(refusal, notPrimaryRefusal) {
			e.T.Errorf("%s was refused with %q, want the refusal of a site that is not a Geo primary", actionAdminDataChecksumAll, firstLine(refusal))
		}
	})
}
