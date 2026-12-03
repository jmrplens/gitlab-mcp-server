// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modelregistry

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opDownloadMLflowArtifact names the MLflow artifact download in every error
// it wraps.
const opDownloadMLflowArtifact = "download mlflow artifact"

// mlflowArtifactsRoute is the MLflow artifacts API of a project, under which
// GET artifacts/:model_version/*file_path serves one file.
const mlflowArtifactsRoute = "/ml/mlflow/api/2.0/mlflow-artifacts/artifacts/"

// errMLflowArtifactTooLarge is the hint for an artifact this action will not
// carry, whichever ceiling stopped it: the shared download ceiling
// ([toolutil.MaxDownloadBytes]) or the client-wide response ceiling.
const errMLflowArtifactTooLarge = "the artifact is too large to return in one MCP response; download it from GitLab directly (GET /projects/:id/ml/mlflow/api/2.0/mlflow-artifacts/artifacts/:model_version/*file_path)"

// errMLflowArtifactNotFound is the hint for a 404, which GitLab answers for a
// project, a model version, a candidate run or a file it does not find alike,
// and for a project whose model registry the token cannot read.
const errMLflowArtifactNotFound = "verify project_id, model_version (a model version ID, or candidate: followed by a run's IID) and file_path (the artifact's path inside the version's package, such as MLmodel or model/model.pkl); the token also needs read access to the project's model registry"

// MLflowArtifactDownloadInput names one artifact file of a model version or
// of a candidate run, as the MLflow client asks for it.
type MLflowArtifactDownloadInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded path,required"`
	ModelVersion string               `json:"model_version" jsonschema:"Model version ID (the numeric ID from the model version URL), or candidate: followed by an experiment run's IID such as candidate:5,required"`
	FilePath     string               `json:"file_path"     jsonschema:"Path of the artifact file inside the version's package, such as MLmodel or model/model.pkl,required"`
}

// MLflowArtifactDownloadOutput is one downloaded MLflow artifact file.
type MLflowArtifactDownloadOutput struct {
	toolutil.HintableOutput
	ProjectID     string `json:"project_id"`
	ModelVersion  string `json:"model_version"`
	FilePath      string `json:"file_path"`
	ContentBase64 string `json:"content_base64"`
	SizeBytes     int    `json:"size_bytes"`
}

// DownloadMLflowArtifact downloads one artifact file through the MLflow
// artifacts API (GET /projects/:id/ml/mlflow/api/2.0/mlflow-artifacts/
// artifacts/:model_version/*file_path) and returns its bytes base64-encoded.
// The route serves the files of a model version's package and, for a
// model_version written candidate:<iid>, those of an experiment run's.
//
// client-go has no method for the route, so the GET is built here
// ([getMLflowArtifact]). The model version is one segment and the file path
// may span several; neither may carry a "." or ".." segment, which would
// name another route once resolved, so such a value is refused before any
// request, naming the parameter. The body is read under the shared download
// ceiling and refused whole above it.
func DownloadMLflowArtifact(ctx context.Context, client *gitlabclient.Client, in MLflowArtifactDownloadInput) (MLflowArtifactDownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return MLflowArtifactDownloadOutput{}, err
	}
	if in.ProjectID.String() == "" {
		return MLflowArtifactDownloadOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if strings.TrimSpace(in.ModelVersion) == "" {
		return MLflowArtifactDownloadOutput{}, toolutil.ErrFieldRequired("model_version")
	}
	filePath := toolutil.PlainPath(in.FilePath)
	if err := toolutil.RejectTraversalArg(opDownloadMLflowArtifact, "model_version", in.ModelVersion); err != nil {
		return MLflowArtifactDownloadOutput{}, err
	}
	if err := toolutil.RejectTraversalArg(opDownloadMLflowArtifact, "file_path", filePath); err != nil {
		return MLflowArtifactDownloadOutput{}, err
	}
	escapedFile := escapeArtifactPath(filePath)
	if escapedFile == "" {
		return MLflowArtifactDownloadOutput{}, toolutil.ErrFieldRequired("file_path")
	}

	route := "projects/" + gl.PathEscape(in.ProjectID.String()) + mlflowArtifactsRoute +
		url.PathEscape(in.ModelVersion) + "/" + escapedFile
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	body, err := getMLflowArtifact(limited, client, route)
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return MLflowArtifactDownloadOutput{}, toolutil.WrapErrWithHint(opDownloadMLflowArtifact, err, errMLflowArtifactTooLarge)
		}
		return MLflowArtifactDownloadOutput{}, toolutil.WrapErrWithStatusHint(opDownloadMLflowArtifact, err, http.StatusNotFound, errMLflowArtifactNotFound)
	}
	data, err := toolutil.ReadDownload(opDownloadMLflowArtifact, body, errMLflowArtifactTooLarge)
	if err != nil {
		return MLflowArtifactDownloadOutput{}, err
	}
	return MLflowArtifactDownloadOutput{
		ProjectID:     in.ProjectID.String(),
		ModelVersion:  in.ModelVersion,
		FilePath:      filePath,
		ContentBase64: base64.StdEncoding.EncodeToString(data),
		SizeBytes:     len(data),
	}, nil
}

// escapeArtifactPath writes a file path as the segments of the route's
// *file_path glob, each escaped with url.PathEscape, and drops the empty ones
// a leading, trailing or doubled slash leaves: GitLab stores no artifact name
// with any of them, so "/model//model.pkl" names model/model.pkl. It returns
// "" for a path with no segment at all.
func escapeArtifactPath(filePath string) string {
	var segments []string
	for segment := range strings.SplitSeq(filePath, "/") {
		if segment != "" {
			segments = append(segments, url.PathEscape(segment))
		}
	}
	return strings.Join(segments, "/")
}

// getMLflowArtifact sends the GET of an MLflow artifact file and returns its
// body, read whole as client-go reads a download, so a response ceiling the
// context carries stops it.
//
// It takes the route rather than the identifiers, as downloadFromPackageRoot
// does, so the one way client-go's NewRequest refuses a GET, a route
// url.PathUnescape cannot read, can be driven: DownloadMLflowArtifact escapes
// every value a caller supplies, so no real input reaches that branch. The
// request carries the client's own authentication: the MLflow API reads a
// PRIVATE-TOKEN header and an OAuth access token alike.
func getMLflowArtifact(ctx context.Context, client *gitlabclient.Client, route string) (*bytes.Buffer, error) {
	req, err := client.GL().NewRequest(http.MethodGet, route, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	var body bytes.Buffer
	if _, err = client.GL().Do(req, &body); err != nil {
		return nil, err
	}
	return &body, nil
}
