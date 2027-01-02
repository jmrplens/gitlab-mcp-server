// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// organization_transfer_test.go covers the move of a group into an
// organization: the route and body it sends, the group it decodes, the
// refusals before any request, the hint GitLab's refusals carry and the
// caller's context.
package groups

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestTransferToOrganization_Accepted_DecodesTheGroup holds the move to its
// route and body and to the group GitLab answers 202 with.
func TestTransferToOrganization_Accepted_DecodesTheGroup(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.URL.EscapedPath() != "/api/v4/groups/my%2Fgroup/transfer_to_organization" || !strings.Contains(string(body), `"organization_id":3`) {
			t.Errorf("request = %s %s %s, want the move to organization 3", r.Method, r.URL.EscapedPath(), body)
		}
		testutil.RespondJSON(w, http.StatusAccepted, `{"id":7,"name":"g","full_path":"my/group"}`)
	}))
	out, err := TransferToOrganization(t.Context(), client, TransferToOrganizationInput{GroupID: "my/group", OrganizationID: 3})
	if err != nil {
		t.Fatalf("TransferToOrganization() error: %v", err)
	}
	if out.ID != 7 || out.FullPath != "my/group" {
		t.Fatalf("TransferToOrganization() = %+v, want group 7", out)
	}
}

// TestTransferToOrganization_Refusals holds the move to refusing an
// incomplete input before any request, and to the hint naming the one
// organization of a self-managed instance on GitLab's refusals.
func TestTransferToOrganization_Refusals(t *testing.T) {
	tests := []struct {
		name   string
		input  TransferToOrganizationInput
		status int
		want   string
	}{
		{name: "without group", input: TransferToOrganizationInput{OrganizationID: 3}, want: "group_id"},
		{name: "without organization", input: TransferToOrganizationInput{GroupID: "7"}, want: "organization_id"},
		{name: "already in the organization", input: TransferToOrganizationInput{GroupID: "7", OrganizationID: 1}, status: http.StatusBadRequest, want: "one organization"},
		{name: "unknown organization", input: TransferToOrganizationInput{GroupID: "7", OrganizationID: 9}, status: http.StatusNotFound, want: "one organization"},
		{name: "not an owner", input: TransferToOrganizationInput{GroupID: "7", OrganizationID: 9}, status: http.StatusForbidden, want: "one organization"},
		{name: "refused otherwise", input: TransferToOrganizationInput{GroupID: "7", OrganizationID: 9}, status: http.StatusInternalServerError, want: "group_transfer_to_organization"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := testutil.ForbiddenHandler(t)
			if tt.status != 0 {
				handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, tt.status, `{"message":"Group organization transfer failed"}`)
				})
			}
			client := testutil.NewTestClient(t, handler)
			if _, err := TransferToOrganization(t.Context(), client, tt.input); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestRequestsBuiltHere_RefusedWhileBuilt_ReturnTheError verifies that the
// three handlers that build their own request, for a route client-go has no
// method for, report one that cannot be built and send nothing. The refusal
// comes from a default option of the client, since no input reaches it.
func TestRequestsBuiltHere_RefusedWhileBuilt_ReturnTheError(t *testing.T) {
	errRefused := errors.New("refused while it was built")
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if err := gl.WithRequestOptions(func(*retryablehttp.Request) error { return errRefused })(client.GL()); err != nil {
		t.Fatalf("install the refusal: %v", err)
	}
	for name, call := range map[string]func() error{
		"organization transfer": func() error {
			_, err := TransferToOrganization(t.Context(), client, TransferToOrganizationInput{GroupID: "7", OrganizationID: 3})
			return err
		},
		"certificate clusters": func() error {
			_, err := CertClusterDiscover(t.Context(), client, CertClusterDiscoverInput{GroupID: 7})
			return err
		},
		"hook events": func() error {
			_, err := HookEventList(t.Context(), client, HookEventListInput{GroupID: "7", HookID: 1})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := call(); !errors.Is(err, errRefused) {
				t.Errorf("error = %v, want the refusal", err)
			}
		})
	}
}

// TestTransferToOrganization_CarriesTheCallersContext holds the move to
// sending its request with the caller's context.
func TestTransferToOrganization_CarriesTheCallersContext(t *testing.T) {
	input := TransferToOrganizationInput{GroupID: "7", OrganizationID: 3}
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusAccepted, `{}`)
	})
	if _, err := TransferToOrganization(ctx, client, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	ended := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := TransferToOrganization(testutil.CancelledCtx(t), ended, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
