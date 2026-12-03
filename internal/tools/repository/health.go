// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package repository

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opHealth labels the errors of [Health].
const opHealth = "repositoryHealth"

// healthPathFormat is GET /projects/:id/repository/health, with the
// project's escaped ID or path in its segment.
const healthPathFormat = "projects/%s/repository/health"

// HealthInput defines the parameters of a repository's health statistics,
// GET /projects/:id/repository/health.
type HealthInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"         jsonschema:"Project ID or URL-encoded path,required"`
	Generate  bool                 `json:"generate,omitempty" jsonschema:"Generate a new health report before answering (rate-limited by GitLab to 5 per hour per project). Set it when the read answers 404 because no report exists yet"`
}

// HealthReferencesOutput is how a repository stores its references.
type HealthReferencesOutput struct {
	LooseCount       int64  `json:"loose_count"`
	PackedSize       int64  `json:"packed_size"`
	ReferenceBackend string `json:"reference_backend"`
}

// HealthObjectsOutput is how a repository stores its objects: their sizes
// by age and the count of packfiles and loose objects.
type HealthObjectsOutput struct {
	Size                     int64 `json:"size"`
	RecentSize               int64 `json:"recent_size"`
	StaleSize                int64 `json:"stale_size"`
	KeepSize                 int64 `json:"keep_size"`
	PackfileCount            int64 `json:"packfile_count"`
	ReverseIndexCount        int64 `json:"reverse_index_count"`
	CruftCount               int64 `json:"cruft_count"`
	KeepCount                int64 `json:"keep_count"`
	LooseObjectsCount        int64 `json:"loose_objects_count"`
	StaleLooseObjectsCount   int64 `json:"stale_loose_objects_count"`
	LooseObjectsGarbageCount int64 `json:"loose_objects_garbage_count"`
}

// HealthCommitGraphOutput is the state of a repository's commit-graph.
type HealthCommitGraphOutput struct {
	CommitGraphChainLength    int64 `json:"commit_graph_chain_length"`
	HasBloomFilters           bool  `json:"has_bloom_filters"`
	HasGenerationData         bool  `json:"has_generation_data"`
	HasGenerationDataOverflow bool  `json:"has_generation_data_overflow"`
}

// HealthBitmapOutput is the state of a reachability bitmap.
type HealthBitmapOutput struct {
	HasHashCache   bool  `json:"has_hash_cache"`
	HasLookupTable bool  `json:"has_lookup_table"`
	Version        int64 `json:"version"`
}

// HealthMultiPackIndexOutput is the state of a repository's multi-pack-index.
type HealthMultiPackIndexOutput struct {
	PackfileCount int64 `json:"packfile_count"`
	Version       int64 `json:"version"`
}

// HealthAlternatesOutput is the object directories a repository borrows
// objects from, such as an object pool's.
type HealthAlternatesOutput struct {
	ObjectDirectories []string `json:"object_directories,omitempty"`
	LastModified      string   `json:"last_modified,omitempty"`
}

// HealthLastFullRepackOutput is when the repository was last fully repacked,
// as the seconds and nanoseconds of a protobuf timestamp.
type HealthLastFullRepackOutput struct {
	Seconds int64 `json:"seconds"`
	Nanos   int64 `json:"nanos"`
}

// HealthOutput is a repository's health report, the
// API::Entities::RepositoryHealth entity: GitLab reads it from Gitaly's
// RepositoryInfo, and a part the repository does not have (a bitmap, an
// alternate) comes back null.
type HealthOutput struct {
	toolutil.HintableOutput
	ProjectID            string                      `json:"project_id"`
	Size                 int64                       `json:"size"`
	References           *HealthReferencesOutput     `json:"references,omitempty"`
	Objects              *HealthObjectsOutput        `json:"objects,omitempty"`
	CommitGraph          *HealthCommitGraphOutput    `json:"commit_graph,omitempty"`
	Bitmap               *HealthBitmapOutput         `json:"bitmap,omitempty"`
	MultiPackIndex       *HealthMultiPackIndexOutput `json:"multi_pack_index,omitempty"`
	MultiPackIndexBitmap *HealthBitmapOutput         `json:"multi_pack_index_bitmap,omitempty"`
	Alternates           *HealthAlternatesOutput     `json:"alternates,omitempty"`
	IsObjectPool         bool                        `json:"is_object_pool"`
	LastFullRepack       *HealthLastFullRepackOutput `json:"last_full_repack,omitempty"`
	UpdatedAt            string                      `json:"updated_at,omitempty"`
}

// healthQuery is the query of the route. generate is sent only when the
// caller asked for a new report, GitLab's default being false.
type healthQuery struct {
	Generate *bool `url:"generate,omitempty" json:"generate,omitempty"`
}

// Health reads a repository's health statistics. GitLab serves them to a
// caller who may push to the repository, and answers 404 until a report has
// been generated. client-go has no method for the route, so the GET is
// built here.
func Health(ctx context.Context, client *gitlabclient.Client, input HealthInput) (HealthOutput, error) {
	if err := ctx.Err(); err != nil {
		return HealthOutput{}, err
	}
	if input.ProjectID == "" {
		return HealthOutput{}, errors.New(opHealth + ": project_id is required")
	}
	query := healthQuery{}
	if input.Generate {
		query.Generate = new(true)
	}
	path := fmt.Sprintf(healthPathFormat, gl.PathEscape(string(input.ProjectID)))
	req, err := client.GL().NewRequest(http.MethodGet, path, &query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return HealthOutput{}, toolutil.WrapErr(opHealth, err)
	}
	var out HealthOutput
	if _, err = client.GL().Do(req, &out); err != nil {
		return HealthOutput{}, healthError(err, input.Generate)
	}
	out.ProjectID = string(input.ProjectID)
	return out, nil
}

// healthError names the way out of each refusal: a 404 without generate is
// a report not generated yet, a 429 is the generation rate limit, and a
// permission refusal is a caller who cannot push.
func healthError(err error, generated bool) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound) && !generated:
		return toolutil.WrapErrWithHint(opHealth, err,
			"no health report exists yet: call again with generate=true, or verify project_id with project.get")
	case toolutil.IsHTTPStatus(err, http.StatusTooManyRequests):
		return toolutil.WrapErrWithHint(opHealth, err,
			"GitLab generates at most 5 health reports per hour per project; call again without generate to read the last one")
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(opHealth, err,
			"GitLab serves repository health to a caller who can push to the repository (Developer or higher)")
	}
	return toolutil.WrapErr(opHealth, err)
}
