// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groups

import (
	"context"
	"net/http"
	"sort"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// certClustersPath is the route lib/api/cluster_discovery.rb mounts, GitLab's
// temporary aid for finding the certificate-based clusters left in a group's
// hierarchy before their removal. It takes the group as a query parameter,
// and client-go models it not.
const certClustersPath = "discover-cert-based-clusters"

// CertClusterDiscoverInput names the group whose hierarchy is searched.
type CertClusterDiscoverInput struct {
	GroupID int64 `json:"group_id" jsonschema:"Numeric ID of the group whose hierarchy is searched (GitLab takes no path here),required"`
}

// CertClusterOutput is one certificate-based cluster, as GitLab's
// DiscoveredClusters::ClusterBasic exposes it.
type CertClusterOutput struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// CertClusterOwnerOutput is the clusters of one group or project of the
// hierarchy, keyed by its full path.
type CertClusterOwnerOutput struct {
	FullPath string              `json:"full_path"`
	Clusters []CertClusterOutput `json:"clusters"`
}

// CertClusterDiscoverOutput is every certificate-based cluster in a group's
// hierarchy that the caller maintains: the group clusters by group and the
// project clusters by project.
type CertClusterDiscoverOutput struct {
	toolutil.HintableOutput
	GroupID  int64                    `json:"group_id"`
	Groups   []CertClusterOwnerOutput `json:"groups"`
	Projects []CertClusterOwnerOutput `json:"projects"`
}

// certClustersQuery is the query of the discovery.
type certClustersQuery struct {
	GroupID int64 `url:"group_id"`
}

// certClustersAPI decodes the DiscoveredClusters entity, two maps keyed by
// full path.
type certClustersAPI struct {
	Groups   map[string][]CertClusterOutput `json:"groups"`
	Projects map[string][]CertClusterOutput `json:"projects"`
}

// certClusterOwners orders a map of the entity by full path, so the answer
// reads the same on every call.
func certClusterOwners(byPath map[string][]CertClusterOutput) []CertClusterOwnerOutput {
	out := make([]CertClusterOwnerOutput, 0, len(byPath))
	for path, clusters := range byPath {
		if clusters == nil {
			clusters = []CertClusterOutput{}
		}
		out = append(out, CertClusterOwnerOutput{FullPath: path, Clusters: clusters})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FullPath < out[j].FullPath })
	return out
}

// CertClusterDiscover lists the certificate-based clusters in a group's
// hierarchy, through GET /discover-cert-based-clusters. GitLab counts only the
// groups and projects where the caller holds the Maintainer role.
func CertClusterDiscover(ctx context.Context, client *gitlabclient.Client, input CertClusterDiscoverInput) (CertClusterDiscoverOutput, error) {
	const op = "group_cert_cluster_discover"
	if err := ctx.Err(); err != nil {
		return CertClusterDiscoverOutput{}, err
	}
	if input.GroupID <= 0 {
		return CertClusterDiscoverOutput{}, toolutil.ErrRequiredInt64(op, paramGroupID)
	}
	req, err := client.GL().NewRequest(http.MethodGet, certClustersPath, &certClustersQuery{GroupID: input.GroupID}, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return CertClusterDiscoverOutput{}, toolutil.WrapErr(op, err)
	}
	found := new(certClustersAPI)
	if _, err = client.GL().Do(req, found); err != nil {
		return CertClusterDiscoverOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify group_id, the group's numeric ID, with group.get")
	}
	return CertClusterDiscoverOutput{GroupID: input.GroupID, Groups: certClusterOwners(found.Groups), Projects: certClusterOwners(found.Projects)}, nil
}
