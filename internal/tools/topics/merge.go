// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// merge.go merges one topic into another through POST /topics/merge, which
// client-go does not model, so the request is built here through NewRequest.

package topics

import (
	"context"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// mergePath is the route of the merge.
const mergePath = "topics/merge"

// opMerge is the operation the merge wraps its errors with.
const opMerge = "merge_topic"

// The hints of a refused merge. GitLab answers 404 for a topic it does not
// find, and 400 when it refuses to merge the two, such as topics of two
// organizations or a topic into itself.
const (
	hintMergeNotFound = "verify both topic ids with admin.topic_list"
	hintMergeRefused  = "GitLab refused to merge the two topics, and the message says why. Both must belong to the same organization and be two different topics"
)

// MergeInput names the topic merged away and the one it is merged into.
type MergeInput struct {
	SourceTopicID int64 `json:"source_topic_id" jsonschema:"ID of the topic merged away. GitLab deletes it and moves its projects to the target,required"`
	TargetTopicID int64 `json:"target_topic_id" jsonschema:"ID of the topic that remains and receives the source's projects,required"`
}

// mergeBody is the body of the merge.
type mergeBody struct {
	SourceTopicID int64 `json:"source_topic_id"`
	TargetTopicID int64 `json:"target_topic_id"`
}

// MergeOutput is the target topic after the merge.
type MergeOutput struct {
	toolutil.HintableOutput
	Topic TopicItem `json:"topic"`
}

// Merge merges the source topic into the target, through POST /topics/merge:
// GitLab moves the source's projects to the target and deletes the source,
// and answers with the target.
func Merge(ctx context.Context, client *gitlabclient.Client, input MergeInput) (MergeOutput, error) {
	if err := ctx.Err(); err != nil {
		return MergeOutput{}, err
	}
	if input.SourceTopicID <= 0 {
		return MergeOutput{}, toolutil.ErrRequiredInt64(opMerge, "source_topic_id")
	}
	if input.TargetTopicID <= 0 {
		return MergeOutput{}, toolutil.ErrRequiredInt64(opMerge, "target_topic_id")
	}
	req, err := client.GL().NewRequest(http.MethodPost, mergePath, mergeBody(input), []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return MergeOutput{}, toolutil.WrapErr(opMerge, err)
	}
	var topic gl.Topic
	if _, err = client.GL().Do(req, &topic); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return MergeOutput{}, toolutil.WrapErrWithHint(opMerge, err, hintMergeRefused)
		}
		return MergeOutput{}, toolutil.WrapErrWithStatusHint(opMerge, err, http.StatusNotFound, hintMergeNotFound)
	}
	return MergeOutput{Topic: topicToItem(&topic)}, nil
}
