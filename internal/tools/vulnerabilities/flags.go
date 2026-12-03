// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// aiDetectionPathFormat is the route that records an AI false positive
// detection result on a vulnerability, with its numeric ID in the second
// segment. GitLab's Enterprise Edition mounts it (ee/lib/api/vulnerability_flags.rb)
// as an experiment, and client-go does not model it.
const aiDetectionPathFormat = "vulnerabilities/%d/flags/ai_detection"

// The bounds GitLab holds the detection result to: a confidence score from 0
// to 100, and an origin of 1 to 255 characters.
const (
	aiDetectionMaxConfidence = 100
	aiDetectionMaxOrigin     = 255
)

// aiDetectionHint is what a refused detection update carries. GitLab answers
// 404 for a vulnerability the caller cannot read, 403 for one whose project
// the caller may not administer vulnerabilities of, and 400 for a
// vulnerability with no finding to flag.
const aiDetectionHint = "recording an AI detection result needs the Maintainer role on the vulnerability's project (admin_vulnerability) and an Ultimate license; verify vulnerability_id with vulnerability.list. GitLab answers 400 for a vulnerability with no current finding"

// AIDetectionUpdateInput is the false positive detection result to record.
type AIDetectionUpdateInput struct {
	VulnerabilityID toolutil.StringOrInt `json:"vulnerability_id" jsonschema:"Numeric ID of the vulnerability, or its global ID (gid://gitlab/Vulnerability/42) as vulnerability.list and vulnerability.get answer it,required"`
	ConfidenceScore *int64               `json:"confidence_score" jsonschema:"Confidence, from 0 to 100, that the vulnerability is a false positive. GitLab derives the flag's status from it,required"`
	Description     string               `json:"description"      jsonschema:"Explanation of the detection result, up to 100,000 characters (GitLab truncates a longer one),required"`
	Origin          string               `json:"origin,omitempty" jsonschema:"Origin of the AI detection, 1 to 255 characters. GitLab uses ai_sast_fp_detection when omitted, and keeps one flag per origin"`
}

// AIDetectionOutput is what GitLab answers a recorded detection result with:
// its confirmation, and whether the result created the origin's flag or
// updated the one the vulnerability already had.
type AIDetectionOutput struct {
	toolutil.HintableOutput
	VulnerabilityID int64  `json:"vulnerability_id"`
	Message         string `json:"message"`
	Created         bool   `json:"created"`
}

// aiDetectionBody is the POST body of a detection result.
type aiDetectionBody struct {
	ConfidenceScore int64  `json:"confidence_score"`
	Description     string `json:"description"`
	Origin          string `json:"origin,omitempty"`
}

// UpdateAIDetection records the result of AI false positive detection on a
// vulnerability, through POST /vulnerabilities/:vulnerability_id/flags/ai_detection.
// GitLab answers 201 when the result created the origin's flag and 200 when
// it updated it.
func UpdateAIDetection(ctx context.Context, client *gitlabclient.Client, input AIDetectionUpdateInput) (AIDetectionOutput, error) {
	const op = "vulnerability_ai_detection_update"
	if err := ctx.Err(); err != nil {
		return AIDetectionOutput{}, err
	}
	id, err := vulnerabilityRESTID(op, input.VulnerabilityID)
	if err != nil {
		return AIDetectionOutput{}, err
	}
	if input.ConfidenceScore == nil {
		return AIDetectionOutput{}, toolutil.ErrRequiredString(op, "confidence_score")
	}
	if *input.ConfidenceScore < 0 || *input.ConfidenceScore > aiDetectionMaxConfidence {
		return AIDetectionOutput{}, fmt.Errorf("%s: confidence_score %d is outside 0 to %d", op, *input.ConfidenceScore, aiDetectionMaxConfidence)
	}
	if input.Description == "" {
		return AIDetectionOutput{}, toolutil.ErrRequiredString(op, "description")
	}
	if len([]rune(input.Origin)) > aiDetectionMaxOrigin {
		return AIDetectionOutput{}, fmt.Errorf("%s: origin is longer than the %d characters GitLab accepts", op, aiDetectionMaxOrigin)
	}
	body := &aiDetectionBody{ConfidenceScore: *input.ConfidenceScore, Description: input.Description, Origin: input.Origin}
	req, err := client.GL().NewRequest(http.MethodPost, fmt.Sprintf(aiDetectionPathFormat, id), body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return AIDetectionOutput{}, toolutil.WrapErr(op, err)
	}
	var answer struct {
		Message string `json:"message"`
	}
	resp, err := client.GL().Do(req, &answer)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return AIDetectionOutput{}, toolutil.WrapErrWithHint(op, err, aiDetectionHint)
		}
		return AIDetectionOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	return AIDetectionOutput{
		VulnerabilityID: id,
		Message:         answer.Message,
		Created:         resp != nil && resp.StatusCode == http.StatusCreated,
	}, nil
}
