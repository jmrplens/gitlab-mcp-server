// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package search

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opSemanticCode labels the errors of [SemanticCode].
const opSemanticCode = "search_semantic_code"

// semanticCodePathFormat is the route of a project's semantic code search,
// GET /projects/:id/search/semantic, with the project's escaped ID or path in
// its one segment.
const semanticCodePathFormat = "projects/%s/search/semantic"

// The bounds GitLab declares on the semantic search params
// (EE::API::Search::SemanticCodeSearch): q is at most 1000 characters and
// directory_path at most 100, and knn and limit each take 1 to 100.
const (
	maxSemanticQueryRunes = 1000
	maxDirectoryPathRunes = 100
	minSemanticCount      = 1
	maxSemanticCount      = 100
)

// SemanticCodeInput is a natural language search of a project's code.
type SemanticCodeInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id"               jsonschema:"Project ID or URL-encoded path,required"`
	Query         string               `json:"query"                    jsonschema:"What to look for, in natural language (for example: authentication middleware or rate limiting logic), at most 1000 characters. Sent as q,required"`
	DirectoryPath string               `json:"directory_path,omitempty" jsonschema:"Search only files under this directory, a relative path with no leading slash and no .. segment (for example: app/services/), at most 100 characters"`
	KNN           *int64               `json:"knn,omitempty"            jsonschema:"Nearest neighbors GitLab retrieves before grouping, 1 to 100 (GitLab defaults to 64). More improves recall and costs latency"`
	Limit         *int64               `json:"limit,omitempty"          jsonschema:"Most results to answer, 1 to 100 (GitLab defaults to 20)"`
}

// semanticCodeOptions is the query of the route, which client-go has no
// method or option struct for. The optional params are left out when the
// caller gave none, so GitLab applies its own defaults.
type semanticCodeOptions struct {
	Q             string `url:"q"`
	DirectoryPath string `url:"directory_path,omitempty"`
	KNN           *int64 `url:"knn,omitempty"`
	Limit         *int64 `url:"limit,omitempty"`
}

// SemanticSnippetRange is one run of lines of a matching file,
// API::Entities::Ai::SemanticCode::SnippetRange.
type SemanticSnippetRange struct {
	StartLine int64   `json:"start_line"`
	EndLine   int64   `json:"end_line"`
	Content   string  `json:"content"`
	Score     float64 `json:"score" jsonschema:"Relevance of these lines to the query, 0.0 to 1.0"`
}

// SemanticCodeResult is one matching file, its ranges merged,
// API::Entities::Ai::SemanticCode::GroupedResult.
type SemanticCodeResult struct {
	Path          string                 `json:"path"`
	BlobID        string                 `json:"blob_id"`
	FileURL       string                 `json:"file_url"`
	Score         float64                `json:"score"          jsonschema:"Relevance of the file to the query, 0.0 to 1.0"`
	SnippetRanges []SemanticSnippetRange `json:"snippet_ranges"`
}

// SemanticCodeOutput is the answer of a semantic code search,
// API::Entities::Ai::SemanticCode::Response.
type SemanticCodeOutput struct {
	toolutil.HintableOutput
	Confidence string               `json:"confidence" jsonschema:"Overall confidence GitLab derives from the score distribution: high, medium, low or unknown"`
	Results    []SemanticCodeResult `json:"results"`
}

// SemanticCode searches a project's indexed code by meaning rather than by
// keyword, GET /projects/:id/search/semantic. client-go has no method for the
// route, so the request is built here.
func SemanticCode(ctx context.Context, client *gitlabclient.Client, input SemanticCodeInput) (SemanticCodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return SemanticCodeOutput{}, err
	}
	if err := validateSemanticCodeInput(input); err != nil {
		return SemanticCodeOutput{}, err
	}
	opts := semanticCodeOptions{Q: input.Query, DirectoryPath: input.DirectoryPath, KNN: input.KNN, Limit: input.Limit}
	path := fmt.Sprintf(semanticCodePathFormat, gl.PathEscape(string(input.ProjectID)))
	var out SemanticCodeOutput
	if err := rawGet(ctx, client, path, &opts, &out); err != nil {
		return SemanticCodeOutput{}, wrapSemanticCodeError(err)
	}
	if out.Results == nil {
		out.Results = []SemanticCodeResult{}
	}
	for i := range out.Results {
		if out.Results[i].SnippetRanges == nil {
			out.Results[i].SnippetRanges = []SemanticSnippetRange{}
		}
	}
	return out, nil
}

// validateSemanticCodeInput refuses, before any request, what GitLab would
// refuse with 400: a missing project or query, a query or directory longer
// than GitLab declares, a directory that is absolute or climbs with .., and a
// knn or limit outside 1 to 100.
func validateSemanticCodeInput(input SemanticCodeInput) error {
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if strings.TrimSpace(input.Query) == "" {
		return toolutil.ErrFieldRequired("query")
	}
	if utf8.RuneCountInString(input.Query) > maxSemanticQueryRunes {
		return fmt.Errorf("query is longer than the %d characters GitLab accepts", maxSemanticQueryRunes)
	}
	if utf8.RuneCountInString(input.DirectoryPath) > maxDirectoryPathRunes {
		return fmt.Errorf("directory_path is longer than the %d characters GitLab accepts", maxDirectoryPathRunes)
	}
	if strings.HasPrefix(input.DirectoryPath, "/") || containsDotDotSegment(input.DirectoryPath) {
		return fmt.Errorf("directory_path must be relative, with no leading slash and no .. segment: %q", input.DirectoryPath)
	}
	for _, bound := range []struct {
		name  string
		value *int64
	}{{"knn", input.KNN}, {"limit", input.Limit}} {
		if bound.value != nil && (*bound.value < minSemanticCount || *bound.value > maxSemanticCount) {
			return fmt.Errorf("%s must be between %d and %d, got %d", bound.name, minSemanticCount, maxSemanticCount, *bound.value)
		}
	}
	return nil
}

// containsDotDotSegment reports whether a slash-separated path has a segment
// that is exactly "..", which is what GitLab refuses (a name such as
// "..config" is a segment of its own and passes).
func containsDotDotSegment(path string) bool {
	for segment := range strings.SplitSeq(path, "/") {
		if segment == ".." {
			return true
		}
	}
	return false
}

// wrapSemanticCodeError names the correction each refusal of the route points
// at. GitLab answers 404 both for a project the token cannot see and for an
// instance where semantic code search is not available (no ActiveContext
// index, or a Community Edition that mounts no route), 422 for a project
// whose code has no embeddings yet, 429 when GitLab or its AI Gateway rate
// limits the search, and 503 when the search backend timed out.
func wrapSemanticCodeError(err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(opSemanticCode, err,
			"GitLab answers 404 when semantic code search is not available, since it needs GitLab 18.11 or later, Premium or Ultimate with a GitLab Duo add-on and the code embeddings index an administrator sets up, and when the token cannot see the project: check the project with project.get, or use search.code to find code by keyword")
	case toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity):
		return toolutil.WrapErrWithHint(opSemanticCode, err,
			"the project's code has no embeddings yet: wait for GitLab to index it, or use search.code meanwhile")
	case toolutil.IsHTTPStatus(err, http.StatusTooManyRequests), toolutil.IsHTTPStatus(err, http.StatusServiceUnavailable):
		return toolutil.WrapErrWithHint(opSemanticCode, err,
			"the semantic search is rate limited or its backend timed out: retry later, or use search.code")
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(opSemanticCode, err,
			"the token must be able to read the project's code")
	}
	return toolutil.WrapErrWithMessage(opSemanticCode, err)
}
