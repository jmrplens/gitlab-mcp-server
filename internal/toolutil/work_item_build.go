// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"regexp"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// EnterpriseWorkItemFields are the fields of a work item's features only
// Enterprise Edition's schema defines, among the ones client-go selects,
// named as GitLab and client-go name them. An Enterprise Edition instance
// without a license answers each as null; Community Edition refuses the whole
// document over one.
func EnterpriseWorkItemFields() []string {
	return []string{"color", "healthStatus", "iteration", "status", "weight"}
}

// WorkItemDocumentForBuild returns the request option that takes
// [EnterpriseWorkItemFields] out of the document client-go sends to read,
// create or update one work item, or nil unless the instance is known to be
// Community Edition. client-go selects the five in all three and offers no
// way to leave them out, so without it no Community Edition instance serves
// any of the three.
//
// It goes before every option that adds to the document, since it is written
// for client-go's own.
func WorkItemDocumentForBuild(client *gitlabclient.Client) gl.RequestOptionFunc {
	if client.Build() != edition.BuildCommunity {
		return nil
	}
	return func(req *retryablehttp.Request) error {
		return editGraphQLRequest(req, func(query string, _ map[string]any) (string, error) {
			for _, field := range EnterpriseWorkItemFields() {
				var err error
				if query, err = withoutSelection(query, field); err != nil {
					return "", err
				}
			}
			return query, nil
		})
	}
}

// withoutSelection takes the field called name, which selects fields of its
// own, out of query. A query that does not select it is returned as it is: an
// update looks the work item up first, in a document that selects its ID
// alone. The outermost selection is the one taken out, since GitLab names the
// widget and what it holds alike (`status { status { name } }`).
func withoutSelection(query, name string) (string, error) {
	opening := regexp.MustCompile(`\s*\b` + regexp.QuoteMeta(name) + `\s*\{`).FindStringIndex(query)
	if opening == nil {
		return query, nil
	}
	depth := 1
	for i := opening[1]; i < len(query); i++ {
		switch query[i] {
		case '{':
			depth++
		case '}':
			depth--
		}
		if depth == 0 {
			return query[:opening[0]] + query[i+1:], nil
		}
	}
	return "", fmt.Errorf("the document client-go built never closes the selection of %s", name)
}
