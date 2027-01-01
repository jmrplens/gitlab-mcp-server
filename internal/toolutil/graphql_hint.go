// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// GraphQLResourceUnavailable is the sentence GitLab's GraphQL API refuses a
// field with when what it names does not exist or the caller lacks the
// permission it authorizes
// (Gitlab::Graphql::Authorize::AuthorizeResource::RESOURCE_ACCESS_ERROR). It is
// the same for every cause, so only the handler, which knows what its document
// authorizes, can say which ones to look at.
const GraphQLResourceUnavailable = "The resource that you are attempting to access does not exist or you don't have permission to perform this action"

// GraphQLRefusalWithHint is [GraphQLTopLevelError] with hint after the one
// refusal that names no cause, [GraphQLResourceUnavailable]. Any other is
// GitLab's own explanation and is passed on as it is, a fine-grained token's
// among them. It is nil when GitLab gave no top-level error.
func GraphQLRefusalWithHint(operation string, responseErrors []GraphQLError, hint string) error {
	err := GraphQLTopLevelError(operation, responseErrors)
	unavailable := slices.ContainsFunc(responseErrors, func(one GraphQLError) bool {
		return strings.TrimSpace(one.Message) == GraphQLResourceUnavailable
	})
	if unavailable {
		return fmt.Errorf("%w. Suggestion: %s", err, hint)
	}
	return err
}

// WrapAnsweredErrWithHint is [WrapErrWithHint] for what a client-go GraphQL
// call returned with resp, and [WrapErrWithMessage] when GitLab's GraphQL
// endpoint did not answer the document (graphQLAnswered). A hint about what
// the document named, or about the role it needs, explains a refusal; a
// request GitLab rejected, limited or failed before it read the document says
// nothing of either.
func WrapAnsweredErrWithHint(operation string, resp *gl.Response, err error, hint string) error {
	if !graphQLAnswered(resp) {
		return WrapErrWithMessage(operation, err)
	}
	return WrapErrWithHint(operation, err, hint)
}

// graphQLAnswered reports whether GitLab's GraphQL endpoint answered the
// document sent, which it does with HTTP 200 whether it ran the document or
// refused it, a missing object, role or license included.
func graphQLAnswered(resp *gl.Response) bool {
	return resp != nil && resp.Response != nil && resp.StatusCode == http.StatusOK
}
