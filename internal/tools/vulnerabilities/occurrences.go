// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"context"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// occurrenceVulnerabilitiesPath is the route that lists the vulnerabilities of
// one dependency occurrence (an SBOM component found in a project), the
// occurrence named by the id query param. GitLab's Enterprise Edition mounts
// it (ee/lib/api/sbom/occurrences.rb) and client-go does not model it.
const occurrenceVulnerabilitiesPath = "occurrences/vulnerabilities"

// occurrenceNotFoundHint is what a refused listing carries. GitLab answers
// 404 for an occurrence that does not exist and 403 for one in a project
// whose security resources the caller cannot read.
const occurrenceNotFoundHint = "verify occurrence_id: it is the ID of a dependency occurrence (an SBOM component of a project), which GitLab's dependency list GraphQL API answers, not a dependency's name nor a vulnerability ID; reading it needs the Developer role on the project and an Ultimate license"

// OccurrenceVulnerabilityListInput names the dependency occurrence whose
// vulnerabilities are listed.
type OccurrenceVulnerabilityListInput struct {
	OccurrenceID int64 `json:"occurrence_id" jsonschema:"ID of the dependency occurrence (Sbom::Occurrence), sent as GitLab's id param,required"`
}

// OccurrenceVulnerabilityOutput is one vulnerability of a dependency
// occurrence, as GitLab's API::Entities::DependenciesVulnerabilities exposes
// it.
type OccurrenceVulnerabilityOutput struct {
	OccurrenceID int64  `json:"occurrence_id"`
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Severity     string `json:"severity"`
	URL          string `json:"url,omitempty"`
}

// OccurrenceVulnerabilityListOutput is the vulnerabilities of one dependency
// occurrence. GitLab answers at most 100 in one array, ordered by
// vulnerability, and pages none of them.
type OccurrenceVulnerabilityListOutput struct {
	toolutil.HintableOutput
	OccurrenceID    int64                           `json:"occurrence_id"`
	Vulnerabilities []OccurrenceVulnerabilityOutput `json:"vulnerabilities"`
}

// occurrenceQuery is the query of the listing.
type occurrenceQuery struct {
	ID int64 `url:"id"`
}

// ListOccurrenceVulnerabilities lists the vulnerabilities of a dependency
// occurrence, through GET /occurrences/vulnerabilities.
func ListOccurrenceVulnerabilities(ctx context.Context, client *gitlabclient.Client, input OccurrenceVulnerabilityListInput) (OccurrenceVulnerabilityListOutput, error) {
	const op = "vulnerability_occurrence_list"
	if err := ctx.Err(); err != nil {
		return OccurrenceVulnerabilityListOutput{}, err
	}
	if input.OccurrenceID <= 0 {
		return OccurrenceVulnerabilityListOutput{}, toolutil.ErrRequiredInt64(op, "occurrence_id")
	}
	req, err := client.GL().NewRequest(http.MethodGet, occurrenceVulnerabilitiesPath, &occurrenceQuery{ID: input.OccurrenceID}, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return OccurrenceVulnerabilityListOutput{}, toolutil.WrapErr(op, err)
	}
	var vulnerabilities []OccurrenceVulnerabilityOutput
	if _, err = client.GL().Do(req, &vulnerabilities); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return OccurrenceVulnerabilityListOutput{}, toolutil.WrapErrWithHint(op, err, occurrenceNotFoundHint)
		}
		return OccurrenceVulnerabilityListOutput{}, toolutil.WrapErr(op, err)
	}
	if vulnerabilities == nil {
		vulnerabilities = []OccurrenceVulnerabilityOutput{}
	}
	return OccurrenceVulnerabilityListOutput{OccurrenceID: input.OccurrenceID, Vulnerabilities: vulnerabilities}, nil
}
