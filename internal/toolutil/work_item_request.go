// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// work_item_request.go completes the GraphQL request client-go builds for a
// work item with what its option structs have no field for. It is the one way
// the work item and epic actions send such an argument, so that the document,
// the global-ID lookup, the pagination and the errors stay client-go's, and a
// call that asks for nothing new goes out byte for byte as client-go built it.
// It is [SendUnmodeledParams] for a GraphQL request, whose body is a document
// and its variables rather than the params themselves.

package toolutil

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	retryablehttp "github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// The two places of client-go's list document the filters are written at: the
// end of the first declared variable, and the opening of the arguments.
const (
	workItemListDeclaration = "query ListWorkItems($fullPath: ID!"
	workItemListArguments   = "workItems("
)

// workItemListArgumentTypes are the arguments of Namespace.workItems that
// client-go's ListWorkItemsOptions has no field for and an action here
// offers, each with the GraphQL type its variable is declared with.
//
// GitLab takes three more, which no action offers: hierarchyFilters repeats
// parentIds, parentWildcardId and includeDescendantWorkItems and is refused
// beside any of them, requirementLegacyWidget is deprecated since 15.9 in
// favor of iids, and iid is iids with one entry.
var workItemListArgumentTypes = map[string]string{
	"customField":                "[WorkItemWidgetCustomFieldFilterInputType!]",
	"excludeGroupWorkItems":      "Boolean",
	"excludeProjects":            "Boolean",
	"includeArchived":            "Boolean",
	"includeDescendantWorkItems": "Boolean",
	"not":                        "NegatedWorkItemFilterInput",
	"or":                         "UnionedWorkItemFilterInput",
	"parentWildcardId":           "WorkItemParentWildcardId",
	"progressWidget":             "ProgressFilterInput",
	"relativeDateFilters":        "WorkItemRelativeDateFiltersInput",
	"status":                     "WorkItemWidgetStatusFilterInput",
	"timeframe":                  "Timeframe",
	"verificationStatusWidget":   "VerificationStatusFilterInput",
	"workItemTypeIds":            "[WorkItemsTypeID!]",
}

// SendWorkItemFilters returns the request option that adds filters to the
// list document client-go has built, or nil when the caller gave none.
//
// A key is spelled as GitLab spells the argument, with brackets for a field
// of an input object: `parentWildcardId`, or `not[labelName]`. A value the
// caller left out is not sent, by the rule [UnmodeledParams] states, and an
// empty list is not either, since a filter by nothing is no filter.
//
// Each argument is declared as a variable of its own, and only when it is
// given, so an instance older than the argument refuses only the call that
// asks for it.
func SendWorkItemFilters(filters UnmodeledParams) gl.RequestOptionFunc {
	given := withoutUngiven(filters)
	if len(given) == 0 {
		return nil
	}
	return func(req *retryablehttp.Request) error {
		arguments := map[string]any{}
		if err := placeParams(arguments, given); err != nil {
			return fmt.Errorf("add the filters to the work item list: %w", err)
		}
		return editGraphQLRequest(req, func(query string, variables map[string]any) (string, error) {
			return addListArguments(query, variables, arguments)
		})
	}
}

// withoutUngiven are the params the caller gave: neither left out, by the
// rule [UnmodeledParams] states, nor a list with nothing in it.
func withoutUngiven(params UnmodeledParams) UnmodeledParams {
	given := maps.Clone(params)
	maps.DeleteFunc(given, func(_ string, value any) bool { return leftOut(value) || hasNoEntry(value) })
	return given
}

// hasNoEntry reports whether value is a list with no entry in it.
func hasNoEntry(value any) bool {
	v := reflect.ValueOf(value)
	return v.Kind() == reflect.Slice && v.Len() == 0
}

// placeParams writes each of params into object, under the names its key
// nests.
func placeParams(object map[string]any, params UnmodeledParams) error {
	encoded, err := encodeParams(params)
	if err != nil {
		return err
	}
	for _, param := range encoded {
		if err = placeParam(object, param.path, param.value); err != nil {
			return fmt.Errorf("place %s: %w", param.key, err)
		}
	}
	return nil
}

// addListArguments declares and passes each argument in client-go's list
// document, and puts its value among the variables.
func addListArguments(query string, variables, arguments map[string]any) (string, error) {
	var declarations, passed strings.Builder
	for _, name := range slices.Sorted(maps.Keys(arguments)) {
		graphQLType, known := workItemListArgumentTypes[name]
		if !known {
			return "", fmt.Errorf("%s is no argument of the work item list this server declares a type for", name)
		}
		if _, sent := variables[name]; sent {
			return "", fmt.Errorf("client-go sends %s itself, so it cannot be added", name)
		}
		fmt.Fprintf(&declarations, ", $%s: %s", name, graphQLType)
		fmt.Fprintf(&passed, "%s: $%s, ", name, name)
		variables[name] = arguments[name]
	}
	query, err := insertAfter(query, workItemListDeclaration, declarations.String())
	if err != nil {
		return "", err
	}
	return insertAfter(query, workItemListArguments, passed.String())
}

// insertAfter writes text after the one place anchor stands in query. A
// document without it, or with two, is not the one the option was written
// for, and completing it would send something else than was asked for.
func insertAfter(query, anchor, text string) (string, error) {
	if strings.Count(query, anchor) != 1 {
		return "", fmt.Errorf("the document client-go built does not hold %q once, so it cannot be completed", anchor)
	}
	return strings.Replace(query, anchor, anchor+text, 1), nil
}

// editGraphQLRequest rewrites the document and the variables of the GraphQL
// request client-go built. A body with no document or no variables is an
// error rather than a request sent without what it was asked for.
func editGraphQLRequest(req *retryablehttp.Request, edit func(query string, variables map[string]any) (string, error)) error {
	raw, err := req.BodyBytes()
	if err != nil {
		return fmt.Errorf("read the GraphQL request to complete it: %w", err)
	}
	body, err := decodeBodyObject(raw)
	if err != nil {
		return fmt.Errorf("complete the GraphQL request: %w", err)
	}
	query, _ := body["query"].(string)
	variables, _ := body["variables"].(map[string]any)
	if query == "" || variables == nil {
		return errors.New("complete the GraphQL request: it carries no document or no variables")
	}
	if body["query"], err = edit(query, variables); err != nil {
		return fmt.Errorf("complete the GraphQL request: %w", err)
	}
	return setJSONBody(req, body)
}
