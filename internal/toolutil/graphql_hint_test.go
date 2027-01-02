// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestGraphQLRefusalWithHint_OnlyTheRefusalThatNamesNoCause_CarriesTheHint
// verifies that the hint follows GitLab's one sentence for a missing object
// and a missing permission, that any other reason is passed on alone, and that
// an answer with no error is none.
func TestGraphQLRefusalWithHint_OnlyTheRefusalThatNamesNoCause_CarriesTheHint(t *testing.T) {
	cases := map[string]struct {
		said []GraphQLError
		want string
	}{
		"no error":          {},
		"GitLab's reason":   {said: []GraphQLError{{Message: "Name is too long"}}, want: "op GraphQL errors: Name is too long"},
		"no cause named":    {said: []GraphQLError{{Message: " " + GraphQLResourceUnavailable + " "}}, want: "op GraphQL errors: " + GraphQLResourceUnavailable + ". Suggestion: look here"},
		"one among several": {said: []GraphQLError{{Message: "first"}, {Message: GraphQLResourceUnavailable}}, want: "op GraphQL errors: first; " + GraphQLResourceUnavailable + ". Suggestion: look here"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := ""
			if err := GraphQLRefusalWithHint("op", tc.said, "look here"); err != nil {
				got = err.Error()
			}
			if got != tc.want {
				t.Errorf("GraphQLRefusalWithHint() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestWrapAnsweredErrWithHint_OnlyAnAnsweredDocument_CarriesTheHint verifies
// that a request with no response, with a response that holds none, and with
// any status but 200 goes without the hint, which an answered one keeps.
func TestWrapAnsweredErrWithHint_OnlyAnAnsweredDocument_CarriesTheHint(t *testing.T) {
	cases := map[string]struct {
		resp *gl.Response
		want bool
	}{
		"no response":     {},
		"an empty one":    {resp: &gl.Response{}},
		"a failed one":    {resp: &gl.Response{Response: &http.Response{StatusCode: http.StatusBadGateway}}},
		"an answered one": {resp: &gl.Response{Response: &http.Response{StatusCode: http.StatusOK}}, want: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := WrapAnsweredErrWithHint("op", tc.resp, errors.New("refused"), "look here")
			if got := strings.Contains(err.Error(), "Suggestion: look here"); got != tc.want {
				t.Errorf("WrapAnsweredErrWithHint() = %q, carries the hint: %t, want %t", err, got, tc.want)
			}
		})
	}
}
