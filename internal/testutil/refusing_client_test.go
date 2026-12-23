// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// TestNewRefusingClient_EachWayToBuildARequest_IsRefusedAndRecorded holds the
// client to refusing every way a handler builds a request: the two raw
// builders, an upload, a method of client-go and a GraphQL document. Each ends
// in the refusal, records what it would have asked with the path as it was
// escaped, and sends nothing, which the mock fails the test for.
func TestNewRefusingClient_EachWayToBuildARequest_IsRefusedAndRecorded(t *testing.T) {
	for _, tt := range []struct {
		name   string
		build  func(ctx context.Context, client *gitlabclient.Client) error
		method string
		path   string
	}{
		{
			name: "NewRequest", method: http.MethodPut, path: "/api/v4/projects/my%20group%2Fapp/thing",
			build: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := client.GL().NewRequest(http.MethodPut, "projects/my%20group%2Fapp/thing", nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
				return err
			},
		},
		{
			name: "NewRequestToURL", method: http.MethodGet, path: "/api/v4/thing",
			build: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := client.GL().NewRequestToURL(http.MethodGet, client.GL().BaseURL().JoinPath("thing"), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
				return err
			},
		},
		{
			name: "UploadRequest", method: http.MethodPost, path: "/api/v4/import",
			build: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := client.GL().UploadRequest(http.MethodPost, "import", strings.NewReader("body"), "f.txt", gl.UploadFile, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
				return err
			},
		},
		{
			name: "a method of client-go", method: http.MethodGet, path: "/api/v4/projects/42",
			build: func(ctx context.Context, client *gitlabclient.Client) error {
				_, _, err := client.GL().Projects.GetProject(42, nil, gl.WithContext(ctx))
				return err
			},
		},
		{
			name: "a GraphQL document", method: http.MethodPost, path: "/api/v4/",
			build: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: "query { currentUser { id } }"}, &struct{}{}, gl.WithContext(ctx))
				return err
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := NewRefusingClient(t)
			refused.AssertOnly(t, tt.build(t.Context(), client), tt.method, tt.path)
		})
	}
}

// TestRefusedRequests_AssertOnly_ReportsEachWayACallCanDiffer holds the
// assertion to staying silent on the one refusal it names, however the handler
// wraps it, and to reporting a failure that is not the refusal, a call that
// built nothing, one that went on to a second request, and one that built
// another request.
func TestRefusedRequests_AssertOnly_ReportsEachWayACallCanDiffer(t *testing.T) {
	const (
		notTheRefusal = `want it to wrap "the request was refused while it was built"`
		want          = `want ["GET /api/v4/thing"]`
	)
	for _, tt := range []struct {
		name  string
		err   error
		built []string
		want  []string
	}{
		{name: "the refusal, wrapped", err: fmt.Errorf("thingGet: %w", ErrRequestRefused), built: []string{"GET /api/v4/thing"}},
		{name: "no error", built: []string{"GET /api/v4/thing"}, want: []string{"error = <nil>, " + notTheRefusal}},
		{name: "another error", err: errors.New("project_id is required"), want: []string{"error = project_id is required, " + notTheRefusal, "requests built = [], " + want}},
		{name: "a second request", err: ErrRequestRefused, built: []string{"GET /api/v4/thing", "GET /api/v4/other"}, want: []string{`requests built = ["GET /api/v4/thing" "GET /api/v4/other"], ` + want}},
		{name: "another method", err: ErrRequestRefused, built: []string{"POST /api/v4/thing"}, want: []string{`requests built = ["POST /api/v4/thing"], ` + want}},
		{name: "another path", err: ErrRequestRefused, built: []string{"GET /api/v4/things"}, want: []string{`requests built = ["GET /api/v4/things"], ` + want}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reporter := &recordingReporter{}
			(&RefusedRequests{built: tt.built}).AssertOnly(reporter, tt.err, http.MethodGet, "/api/v4/thing")
			if got := reporter.joined(); got != strings.Join(tt.want, "\n") {
				t.Errorf("AssertOnly reported\n%s\nwant\n%s", got, strings.Join(tt.want, "\n"))
			}
		})
	}
}
