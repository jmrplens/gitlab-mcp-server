// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// group_token_test.go covers the group twin of the Secrets Manager access
// token: the request it posts, the provider it maps into the project
// action's shape, the hint a refusal carries, the refusals before any
// request, its context and its spec.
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

// groupTokenJSON is the entity GitLab answers for a group, shaped as a Vault
// provider.
const groupTokenJSON = `{"expires_at":"2026-12-05T10:35:00Z","provider":{"vault":{"server":"https://openbao.example.com",` +
	`"namespace":"org_1/group_42","path":"secrets/kv","version":"v2","secrets_path":"explicit",` +
	`"auth":{"jwt":{"path":"api_jwt/cel","role":"all_api","token":"eyJ.secret.jwt"}}}}}`

// TestCreateGroupToken_MapsTheProvider holds the creation to its route and
// to every field of the provider it answered, in the flat shape the project
// action publishes.
func TestCreateGroupToken_MapsTheProvider(t *testing.T) {
	var method, path atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method.Store(r.Method)
		path.Store(r.URL.EscapedPath())
		testutil.RespondJSON(w, http.StatusCreated, groupTokenJSON)
	}))
	out, err := CreateGroupToken(t.Context(), client, GroupTokenInput{GroupID: "acme/sub"})
	if err != nil {
		t.Fatalf("CreateGroupToken() error: %v", err)
	}
	if method.Load() != http.MethodPost || path.Load() != "/api/v4/groups/acme%2Fsub/secrets_manager/access_token" {
		t.Errorf("request = %v %v, want the group access token route", method.Load(), path.Load())
	}
	want := AccessTokenOutput{
		ExpiresAt: "2026-12-05T10:35:00Z", Server: "https://openbao.example.com", Namespace: "org_1/group_42", Path: "secrets/kv",
		Version: "v2", SecretsPath: "explicit", AuthPath: "api_jwt/cel", AuthRole: "all_api", Token: "eyJ.secret.jwt",
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("output = %+v, want %+v", out, want)
	}
}

// TestCreateGroupToken_Refusals covers the hint a 404 and a permission
// refusal carry, an error that is neither, the inputs refused before any
// request, and a request that could not be built.
func TestCreateGroupToken_Refusals(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		wantHint bool
	}{
		{name: "not found names the flag and OpenBao", status: http.StatusNotFound, wantHint: true},
		{name: "forbidden names the flag and OpenBao", status: http.StatusForbidden, wantHint: true},
		{name: "a server error carries no hint", status: http.StatusInternalServerError, wantHint: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
			}))
			_, err := CreateGroupToken(t.Context(), client, GroupTokenInput{GroupID: "7"})
			if err == nil {
				t.Fatal("CreateGroupToken() error = nil, want a refusal")
			}
			hinted := strings.Contains(err.Error(), FeatureFlag) && strings.Contains(err.Error(), "OpenBao")
			if hinted != tc.wantHint {
				t.Errorf("error = %v, hint present = %v, want %v", err, hinted, tc.wantHint)
			}
		})
	}
	t.Run("no group is refused before any request", func(t *testing.T) {
		var requests atomic.Int32
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			testutil.RespondJSON(w, http.StatusCreated, groupTokenJSON)
		}))
		if _, err := CreateGroupToken(t.Context(), client, GroupTokenInput{GroupID: "  "}); err == nil || !strings.Contains(err.Error(), "group_id") {
			t.Errorf("error = %v, want one naming group_id", err)
		}
		if requests.Load() != 0 {
			t.Errorf("sent %d requests, want none", requests.Load())
		}
	})
	t.Run("request not built", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := CreateGroupToken(t.Context(), client, GroupTokenInput{GroupID: "7"})
		refused.AssertOnly(t, err, http.MethodPost, "/api/v4/groups/7/secrets_manager/access_token")
		if err == nil || !strings.HasPrefix(err.Error(), opGroupToken+":") {
			t.Errorf("error = %v, want one under %s", err, opGroupToken)
		}
	})
}

// TestCreateGroupToken_CarriesTheCallersContext holds the request to the
// handler's context, and an ended one to no request at all.
func TestCreateGroupToken_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, groupTokenJSON)
	})
	if _, err := CreateGroupToken(ctx, client, GroupTokenInput{GroupID: "7"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if _, err := CreateGroupToken(ctx, nil, GroupTokenInput{GroupID: "7"}); !errors.Is(err, context.Canceled) {
		t.Errorf("ended context error = %v, want context.Canceled", err)
	}
}

// TestGroupActionSpecs_TheTokenCreation holds the one spec to its name,
// tier, individual tool and the write it is.
func TestGroupActionSpecs_TheTokenCreation(t *testing.T) {
	specs := GroupActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, groupTokenJSON)
	})))
	if len(specs) != 1 {
		t.Fatalf("len(GroupActionSpecs) = %d, want 1", len(specs))
	}
	spec := specs[0]
	if spec.Name != "secrets_manager_token_create" || spec.Edition != "premium" || spec.OwnerPackage != "secretsmanager" ||
		spec.IndividualTool.Name != toolGroupAccessToken || spec.ReadOnly {
		t.Errorf("spec = %+v", spec)
	}
	if !strings.Contains(spec.Usage, FeatureFlag) {
		t.Errorf("usage does not name the %s flag: %q", FeatureFlag, spec.Usage)
	}
}

// TestGroupActionSpecs_EncodedGroupPath_IsEscapedOnce holds a group path the
// caller sent URL-encoded, the form the schema names, to the one escape a
// plain path gets: the route decodes a group_id carrying %2F before the
// handler escapes it, so GitLab never reads acme%252Fsub.
func TestGroupActionSpecs_EncodedGroupPath_IsEscapedOnce(t *testing.T) {
	for _, groupID := range []string{"acme/sub", "acme%2Fsub", "acme%2fsub"} {
		t.Run(groupID, func(t *testing.T) {
			var path atomic.Value
			specs := GroupActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path.Store(r.URL.EscapedPath())
				testutil.RespondJSON(w, http.StatusCreated, groupTokenJSON)
			})))
			if _, err := specs[0].Route.Handler(t.Context(), map[string]any{"group_id": groupID}); err != nil {
				t.Fatalf("handler error: %v", err)
			}
			if got := path.Load(); got != "/api/v4/groups/acme%2Fsub/secrets_manager/access_token" {
				t.Errorf("path = %v, want the group path escaped once", got)
			}
		})
	}
}
