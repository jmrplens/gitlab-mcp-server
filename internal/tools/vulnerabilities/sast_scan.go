// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// sastScanPathFormat is the route that scans one file's content with the SAST
// scanner service GitLab.com reaches through Cloud Connector, with the
// project's escaped ID or path and the scanner endpoint in its segments.
// GitLab's Enterprise Edition mounts it (ee/lib/api/security_scans.rb) as an
// experiment, and client-go does not model it.
const sastScanPathFormat = "projects/%s/security_scans/sast/%s"

// defaultSASTEndpoint is the scanner endpoint GitLab's documentation names,
// and sastEndpointMarker what GitLab requires every endpoint to contain.
const (
	defaultSASTEndpoint = "scan"
	sastEndpointMarker  = "scan"
)

// sastScanHint is what a refused scan carries: GitLab answers 401 when the
// project's security scans API is not enabled or no Cloud Connector token
// is available, which is the answer of every self-managed instance without
// the service.
const sastScanHint = "the SAST scan API is a GitLab.com experiment reached through Cloud Connector: it needs the security scans API enabled for the project, the Maintainer role (admin_security_testing) and a Cloud Connector token, and a self-managed instance without the scanner service answers 401"

// SASTScanInput is the file to scan.
type SASTScanInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"              jsonschema:"ID or URL-encoded path of the project the file belongs to,required"`
	FilePath     string               `json:"file_path"               jsonschema:"Path of the file to scan, relative to the project,required"`
	Content      string               `json:"content"                 jsonschema:"Content of the file to scan,required"`
	SASTEndpoint string               `json:"sast_endpoint,omitempty" jsonschema:"Name of the SAST scanner service endpoint to call, which must contain scan (default: scan)"`
}

// SASTScanOutput is what the scanner service answered, passed through as
// GitLab relays it.
type SASTScanOutput struct {
	toolutil.HintableOutput
	FilePath    string `json:"file_path"`
	ContentType string `json:"content_type,omitempty"`
	Result      string `json:"result"`
}

// sastScanBody is the POST body of a scan.
type sastScanBody struct {
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
}

// ScanSAST scans a file's content for vulnerabilities, through POST
// /projects/:id/security_scans/sast/:sast_endpoint. GitLab marks the route a
// read despite its method: it stores nothing and relays the scanner's answer.
func ScanSAST(ctx context.Context, client *gitlabclient.Client, input SASTScanInput) (SASTScanOutput, error) {
	const op = "vulnerability_sast_scan"
	if err := ctx.Err(); err != nil {
		return SASTScanOutput{}, err
	}
	if input.ProjectID == "" {
		return SASTScanOutput{}, toolutil.ErrRequiredString(op, "project_id")
	}
	if input.FilePath == "" {
		return SASTScanOutput{}, toolutil.ErrRequiredString(op, "file_path")
	}
	if input.Content == "" {
		return SASTScanOutput{}, toolutil.ErrRequiredString(op, "content")
	}
	endpoint := input.SASTEndpoint
	if endpoint == "" {
		endpoint = defaultSASTEndpoint
	}
	if !strings.Contains(endpoint, sastEndpointMarker) {
		return SASTScanOutput{}, fmt.Errorf("%s: sast_endpoint %q must contain %q, which GitLab requires of every scanner endpoint", op, endpoint, sastEndpointMarker)
	}
	path := fmt.Sprintf(sastScanPathFormat, gl.PathEscape(string(input.ProjectID)), gl.PathEscape(endpoint))
	req, err := client.GL().NewRequest(http.MethodPost, path, &sastScanBody{FilePath: input.FilePath, Content: input.Content}, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return SASTScanOutput{}, toolutil.WrapErr(op, err)
	}
	var body bytes.Buffer
	resp, err := client.GL().Do(req, &body)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnauthorized) || toolutil.IsPermissionRefusal(err) || toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return SASTScanOutput{}, toolutil.WrapErrWithHint(op, err, sastScanHint)
		}
		return SASTScanOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	out := SASTScanOutput{FilePath: input.FilePath, Result: body.String()}
	if resp != nil {
		out.ContentType = resp.Header.Get("Content-Type")
	}
	return out, nil
}
