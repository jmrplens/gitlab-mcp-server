// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// secrets_manager_test.go covers the Secrets Manager access token: the
// request it posts, the provider it maps, the hint a refusal carries, the
// refusals before any request, its context, its Markdown and its spec.
package secretsmanager

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// accessTokenJSON is the entity GitLab answers, shaped as a Vault provider.
const accessTokenJSON = `{"expires_at":"2026-12-04T12:00:00Z","provider":{"vault":{"server":"https://openbao.example.com",` +
	`"namespace":"org_1/group_2/project_3","path":"secrets/kv","version":"v2","secrets_path":"explicit",` +
	`"auth":{"jwt":{"path":"api_jwt/cel","role":"all_api","token":"eyJ.secret.jwt"}}}}}`

// TestCreateProjectAccessToken_MapsTheProvider holds the creation to its
// route and to every field of the provider it answered.
func TestCreateProjectAccessToken_MapsTheProvider(t *testing.T) {
	var method, path atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method.Store(r.Method)
		path.Store(r.URL.EscapedPath())
		testutil.RespondJSON(w, http.StatusCreated, accessTokenJSON)
	}))
	out, err := CreateProjectAccessToken(t.Context(), client, ProjectAccessTokenInput{ProjectID: "g/p"})
	if err != nil {
		t.Fatalf("CreateProjectAccessToken() error: %v", err)
	}
	if method.Load() != http.MethodPost || path.Load() != "/api/v4/projects/g%2Fp/secrets_manager/access_token" {
		t.Errorf("request = %v %v, want the access token route", method.Load(), path.Load())
	}
	want := AccessTokenOutput{
		ExpiresAt: "2026-12-04T12:00:00Z", Server: "https://openbao.example.com", Namespace: "org_1/group_2/project_3", Path: "secrets/kv",
		Version: "v2", SecretsPath: "explicit", AuthPath: "api_jwt/cel", AuthRole: "all_api", Token: "eyJ.secret.jwt",
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("output = %+v, want %+v", out, want)
	}
	md := FormatAccessTokenMarkdown(out)
	for _, part := range []string{"openbao.example.com", "all_api", "eyJ.secret.jwt"} {
		t.Run(part, func(t *testing.T) {
			if !strings.Contains(md, part) {
				t.Errorf("markdown lacks %q:\n%s", part, md)
			}
		})
	}
}

// TestCreateProjectAccessToken_Refusals covers the hint a 404 and a
// permission refusal carry, an error that is neither, a request that could not
// be built, the inputs refused before any request and the context the request
// carries.
func TestCreateProjectAccessToken_Refusals(t *testing.T) {
	for status, wantHint := range map[int]bool{
		http.StatusNotFound: true, http.StatusForbidden: true, http.StatusUnauthorized: true, http.StatusInternalServerError: false,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, status, `{"message":"refused"}`)
			}))
			_, err := CreateProjectAccessToken(t.Context(), client, ProjectAccessTokenInput{ProjectID: "5"})
			if err == nil {
				t.Fatalf("status %d: error = nil", status)
			}
			if got := strings.Contains(err.Error(), FeatureFlag); got != wantHint {
				t.Errorf("status %d: error = %v, hint present %v, want %v", status, err, got, wantHint)
			}
		})
	}
	t.Run("request not built", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := CreateProjectAccessToken(t.Context(), client, ProjectAccessTokenInput{ProjectID: "5"})
		refused.AssertOnly(t, err, http.MethodPost, "/api/v4/projects/5/secrets_manager/access_token")
		if err == nil || !strings.HasPrefix(err.Error(), opProjectAccessToken+":") {
			t.Errorf("error = %v, want one under %s", err, opProjectAccessToken)
		}
	})
	var hits atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
	}))
	if _, err := CreateProjectAccessToken(t.Context(), client, ProjectAccessTokenInput{ProjectID: " "}); err == nil || !strings.Contains(err.Error(), "project_id") {
		t.Errorf("error without project_id = %v, want one naming it", err)
	}
	if _, err := CreateProjectAccessToken(testutil.CancelledCtx(t), client, ProjectAccessTokenInput{ProjectID: "5"}); err == nil || err.Error() != context.Canceled.Error() {
		t.Errorf("error on an ended context = %v, want %v and nothing around it", err, context.Canceled)
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests sent, want none", hits.Load())
	}
	arrivalCtx, arrivalClient := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, accessTokenJSON)
	})
	if _, err := CreateProjectAccessToken(arrivalCtx, arrivalClient, ProjectAccessTokenInput{ProjectID: "5"}); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

// TestActionSpecs_TheTokenCreation holds the one spec to its name, tier,
// owner and tool, and its route to the handler.
func TestActionSpecs_TheTokenCreation(t *testing.T) {
	specs := ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, accessTokenJSON)
	})))
	if len(specs) != 1 {
		t.Fatalf("len(ActionSpecs) = %d, want 1", len(specs))
	}
	spec := specs[0]
	if spec.Name != "secrets_manager_token_create" || spec.Edition != "premium" || spec.OwnerPackage != "secretsmanager" ||
		spec.IndividualTool.Name != toolProjectAccessToken || spec.ReadOnly {
		t.Errorf("spec = %+v", spec)
	}
	result, err := spec.Route.Handler(t.Context(), map[string]any{"project_id": "5"})
	if err != nil {
		t.Fatalf("route error: %v", err)
	}
	if out, ok := result.(AccessTokenOutput); !ok || out.Token == "" {
		t.Errorf("route result = %#v, want the token", result)
	}
}
