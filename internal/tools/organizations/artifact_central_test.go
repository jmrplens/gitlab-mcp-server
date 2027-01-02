// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// artifact_central_test.go covers the Artifact Central read: the document and
// header it sends, the object it publishes, the refusal before any request,
// and the hint each answer GitLab can give carries.
package organizations

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestGetArtifactCentral_Answers_PublishTheObject verifies the read names the
// organization in the document and in the header GitLab takes it from, and
// publishes the object, with and without the two fields GitLab leaves null
// while the status is unknown.
func TestGetArtifactCentral_Answers_PublishTheObject(t *testing.T) {
	tests := []struct {
		name, body string
		want       ArtifactCentralOutput
	}{
		{
			name: "active",
			body: `{"createdAt":"2026-12-01T10:00:00Z","id":"0b5c","slug":"acme","status":"active"}`,
			want: ArtifactCentralOutput{OrganizationID: 3, ID: "0b5c", Slug: "acme", Status: "active", CreatedAt: "2026-12-01T10:00:00Z"},
		},
		{
			name: "unknown",
			body: `{"createdAt":null,"id":"0b5c","slug":null,"status":"unknown"}`,
			want: ArtifactCentralOutput{OrganizationID: 3, ID: "0b5c", Status: "unknown"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent, _ := io.ReadAll(r.Body)
				if !strings.Contains(string(sent), "gid://gitlab/Organizations::Organization/3") {
					t.Errorf("body = %s, want the organization's global ID", sent)
				}
				if got := r.Header.Get(gl.ArtifactCentralOrganizationHeader); got != "3" {
					t.Errorf("%s = %q, want 3", gl.ArtifactCentralOrganizationHeader, got)
				}
				testutil.RespondJSON(w, http.StatusOK,
					`{"data":{"organization":{"id":"gid://gitlab/Organizations::Organization/3","artifactCentral":`+tt.body+`}}}`)
			}))
			out, err := GetArtifactCentral(t.Context(), client, OrganizationInput{OrganizationID: 3})
			if err != nil {
				t.Fatalf("GetArtifactCentral() error = %v", err)
			}
			if !reflect.DeepEqual(out, tt.want) {
				t.Errorf("GetArtifactCentral() = %+v, want %+v", out, tt.want)
			}
		})
	}
}

// TestGetArtifactCentral_Refusals_SayWhichCauseItIs verifies an organization
// GitLab does not hold and one without Artifact Central are told apart, and
// that a missing organization_id is refused before any request. GitLab answers
// 404 for an organization that is not there, since the request names it in a
// header too, and a null or a refused one when the token cannot read it. A
// request GitLab failed is about neither, so it carries no hint.
func TestGetArtifactCentral_Refusals_SayWhichCauseItIs(t *testing.T) {
	const verify = "verify organization_id"
	tests := []struct {
		name, body, want string
		status           int
		organization     int64
		noHint           bool
	}{
		{name: "no such organization", organization: 9, status: http.StatusNotFound, body: `{"errors":[{"message":"X-GitLab-Organization-ID matches no organization"}]}`, want: verify},
		{name: "a null organization", organization: 9, status: http.StatusOK, body: `{"data":{"organization":null}}`, want: verify},
		{name: "an organization the token cannot read", organization: 9, status: http.StatusOK, body: `{"data":{"organization":null},"errors":[{"message":"` + toolutil.GraphQLResourceUnavailable + `"}]}`, want: verify},
		{name: "not activated", organization: 9, status: http.StatusOK, body: `{"data":{"organization":{"id":"gid://gitlab/Organizations::Organization/9","artifactCentral":null}}}`, want: "not activated"},
		{name: "a request GitLab limited", organization: 9, status: http.StatusTooManyRequests, body: `{"message":"Too many requests"}`, want: "429", noHint: true},
		{name: "no organization named", want: "organization_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.body == "" {
					t.Error("a request was sent for an input the handler refuses")
				}
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := GetArtifactCentral(t.Context(), client, OrganizationInput{OrganizationID: tt.organization})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("GetArtifactCentral() error = %v, want one naming %q", err, tt.want)
			}
			if tt.noHint && strings.Contains(err.Error(), "Suggestion:") {
				t.Errorf("GetArtifactCentral() error = %v, want no suggestion", err)
			}
		})
	}
}

// TestGetArtifactCentral_CarriesTheCallersContext verifies the request ends
// with the caller's context.
func TestGetArtifactCentral_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"data":{"organization":null}}`)
	})
	_, err := GetArtifactCentral(ctx, client, OrganizationInput{OrganizationID: 1})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("GetArtifactCentral() error = %v, want context.Canceled", err)
	}
}
