// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityfindings

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// resourceUnavailableMessage is the sentence GitLab's GraphQL API refuses a
// field with when what it names does not exist or the caller lacks the
// permission it authorizes
// (Gitlab::Graphql::Authorize::AuthorizeResource::RESOURCE_ACCESS_ERROR). It is
// the same for every cause, so only the handler, which knows what its document
// authorizes, can say which ones to look at.
const resourceUnavailableMessage = "The resource that you are attempting to access does not exist or you don't have permission to perform this action"

// The codes GitLab's GraphQL validation refuses a document of a newer release
// with: a mutation it does not have, and an input argument it does not take.
// It validates before it runs anything, so neither has changed anything.
const (
	undefinedFieldCode      = "undefinedField"
	argumentNotAcceptedCode = "argumentNotAccepted"
)

// operation is what a request of this package is reported under and what its
// refusals mean.
type operation struct {
	// name prefixes every error of the operation.
	name string
	// field is the mutation the document selects, under whose name the payload
	// is answered. It is empty for a read.
	field string
	// refusal says what to look at when GitLab answers
	// [resourceUnavailableMessage].
	refusal string
	// older says which GitLab the document needs and what to use before it,
	// for a document an older supported release refuses.
	older string
	// serverError says what HTTP 500 means of the operation, for a mutation
	// GitLab is known to answer that way.
	serverError string
	// notDone says what to look at when the mutation ran and refused, in the
	// words GitLab gives as the payload's errors.
	notDone string
	// object is what the write returns, and check how to see whether it was
	// made when GitLab answers without it.
	object, check string
}

// topLevelError is what GitLab's errors[] mean for the operation, and nil for
// none. A refusal of the caller or of what it named, and one of a document
// newer than the instance, are followed by what to look at; every other
// message is passed on as GitLab wrote it, a fine-grained token's refusal
// among them, which names the permission the grant lacks.
func (op operation) topLevelError(responseErrors []toolutil.GraphQLError) error {
	err := toolutil.GraphQLTopLevelError(op.name, responseErrors)
	if err == nil {
		return nil
	}
	hint := ""
	switch {
	case slices.ContainsFunc(responseErrors, func(e toolutil.GraphQLError) bool {
		return e.Extensions.Code == undefinedFieldCode || e.Extensions.Code == argumentNotAcceptedCode
	}):
		hint = op.older
	case slices.ContainsFunc(responseErrors, func(e toolutil.GraphQLError) bool {
		return strings.TrimSpace(e.Message) == resourceUnavailableMessage
	}):
		hint = op.refusal
	}
	if hint == "" {
		return err
	}
	return fmt.Errorf("%w. Suggestion: %s", err, hint)
}

// mutationResponse is the envelope every mutation of the package answers with:
// one payload under the mutation's own name. The payload is a pointer so that
// a mutation GitLab refused, which it answers with the payload null and the
// reason in the top-level errors, is told apart from one that ran.
type mutationResponse[P any] struct {
	Data   map[string]*P           `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// runMutation sends the document of op and returns the payload it was answered
// with. read says of a payload whether it holds the object the write returns
// and which errors GitLab put in it.
//
// It is an error when GitLab refused the mutation, when it answered something
// that is no answer to it, when it ran the mutation and refused what it was
// asked, and when it ran it and answered without the object. partial is
// GitLab's account of an object it answered in part, and empty for one
// answered whole.
func runMutation[P any](ctx context.Context, client *gitlabclient.Client, op operation, document string, vars map[string]any, read func(*P) (held bool, refusals []string)) (payload *P, partial string, err error) {
	var resp mutationResponse[P]
	if _, err = client.GL().GraphQL.Do(gl.GraphQLQuery{Query: document, Variables: vars}, &resp, gl.WithContext(ctx)); err != nil {
		if op.serverError != "" && toolutil.IsHTTPStatus(err, http.StatusInternalServerError) {
			return nil, "", toolutil.WrapErrWithHint(op.name, err, op.serverError)
		}
		return nil, "", toolutil.WrapErrWithMessage(op.name, err)
	}
	payload = resp.Data[op.field]
	if payload == nil {
		if refused := op.topLevelError(resp.Errors); refused != nil {
			return nil, "", refused
		}
		return nil, "", fmt.Errorf("%s: GitLab answered with no %s payload and no error, so whether anything changed is unknown", op.name, op.field)
	}
	held, refusals := read(payload)
	if refused := toolutil.GraphQLMutationError(op.name, refusals); refused != nil {
		if op.notDone != "" {
			refused = fmt.Errorf("%w. Suggestion: %s", refused, op.notDone)
		}
		return nil, "", refused
	}
	// Errors beside a payload say which part of it GitLab could not resolve.
	beside := toolutil.GraphQLTopLevelError(op.name, resp.Errors)
	if !held {
		return nil, "", op.unconfirmed(client, beside)
	}
	if beside != nil {
		partial = beside.Error()
	}
	return payload, partial, nil
}

// unconfirmed is the error of a write GitLab ran and answered without the
// object it returns. A fine-grained session is told the write probably
// committed and why (issue 1103). Any other one is given what GitLab said
// beside the null, or that it said nothing, and how to see what happened
// before anything is repeated.
func (op operation) unconfirmed(client *gitlabclient.Client, beside error) error {
	if beside == nil {
		beside = errors.New(op.name + ": GitLab answered without the " + op.object + " and gave no error")
	}
	return client.Authority().UnconfirmedWrite(op.name, op.object,
		fmt.Errorf("%w. The write may have taken effect: %s before repeating it", beside, op.check))
}
