// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package pipelines

import (
	"fmt"
	"time"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// infoExtra is what lib/api/entities/ci/pipeline.rb sends on a pipeline that
// client-go's PipelineInfo does not carry, read from the captured response
// beside the SDK's own decode (ADR-0021).
//
// Three routes fill [Output] and they do not send the same thing. The two
// pipeline lists present `API::Entities::Ci::PipelineBasic`, ten keys, which
// is what `gl.PipelineInfo` models; `POST /projects/:id/merge_requests/:iid/pipelines`
// presents `API::Entities::Ci::Pipeline`, which inherits that basic entity and
// adds these twelve. Each is exposed with no condition, so the created
// pipeline carries all twelve and a list row carries none, which is why every
// field of [Output] filled from here is omitted when empty.
//
// `user` is `API::Entities::UserBasic` and is read into the shape that mirrors
// exactly that entity rather than into the SDK's `BasicUser`, which carries a
// `created_at` GitLab does not send here and lacks the `public_email` and
// `locked` it does.
type infoExtra struct {
	BeforeSHA      string                    `json:"before_sha"`
	Tag            bool                      `json:"tag"`
	YamlErrors     string                    `json:"yaml_errors"`
	User           *toolutil.UserBasicOutput `json:"user"`
	StartedAt      *time.Time                `json:"started_at"`
	FinishedAt     *time.Time                `json:"finished_at"`
	CommittedAt    *time.Time                `json:"committed_at"`
	Duration       *int64                    `json:"duration"`
	QueuedDuration *int64                    `json:"queued_duration"`
	Coverage       string                    `json:"coverage"`
	DetailedStatus *StatusOutput             `json:"detailed_status"`
	Archived       bool                      `json:"archived"`
}

// mineExtra is what API::Entities::Ci::UserPipeline sends on a pipeline that
// client-go's UserPipeline reads in a way the output cannot use, read off the
// captured answer (ADR-0021). The SDK models both durations as an int64,
// which reads GitLab's null, a pipeline that has not run or not queued, as a
// duration of 0 seconds, one of its own; [infoExtra] reads the same two keys
// of `pipeline.get` the same way.
type mineExtra struct {
	Duration       *int64 `json:"duration"`
	QueuedDuration *int64 `json:"queued_duration"`
}

// readCapturedMine is the reader [ListMine] calls, a seam because no answer
// the SDK decodes can fail it: the two keys it reads are ones the SDK reads
// too, so a body that fails one fails both, and the refusal is reached only
// by a test that replaces it.
var readCapturedMine = capturedMine

// capturedMine reads [mineExtra] off the answer to the list of the caller's
// pipelines, one per pipeline in the list's order. The count is held to what
// the SDK decoded: the two read the same bytes, so a difference is a fault in
// this reader rather than in the answer.
func capturedMine(capture *gitlabclient.ResponseCapture, decoded int) ([]mineExtra, error) {
	var extras []mineExtra
	if err := capture.Decode(&extras); err != nil {
		return nil, err
	}
	if len(extras) != decoded {
		return nil, fmt.Errorf("the captured answer holds %d pipelines and the SDK decoded %d", len(extras), decoded)
	}
	return extras, nil
}

// capturedInfo reads the keys client-go's PipelineInfo does not model off the
// answer to a request that returned one pipeline.
func capturedInfo(capture *gitlabclient.ResponseCapture) (infoExtra, error) {
	var extra infoExtra
	if err := capture.Decode(&extra); err != nil {
		return infoExtra{}, err
	}
	return extra, nil
}
