// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// cert_clusters_test.go covers the discovery of the certificate-based
// clusters in a group's hierarchy: the route and query it sends, the two
// maps it orders by full path, the refusals before any request, the caller's
// context and the Markdown it renders.
package groups

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestCertClusterDiscover_Found_OrdersTheOwnersByPath holds the discovery to
// its route and query and to the owners it orders.
func TestCertClusterDiscover_Found_OrdersTheOwnersByPath(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/api/v4/discover-cert-based-clusters" || r.URL.Query().Get("group_id") != "42" {
			t.Errorf("request = %s?%s, want the discovery of group 42", r.URL.EscapedPath(), r.URL.RawQuery)
		}
		testutil.RespondJSON(w, http.StatusOK, `{"groups":{"g/b":[{"id":2,"name":"b | cluster"}],"g/a":[{"id":1,"name":"a"}],"g/c":null},"projects":{"g/a/p":[{"id":3,"name":"p"}]}}`)
	}))
	out, err := CertClusterDiscover(t.Context(), client, CertClusterDiscoverInput{GroupID: 42})
	if err != nil {
		t.Fatalf("CertClusterDiscover() error: %v", err)
	}
	if len(out.Groups) != 3 || out.Groups[0].FullPath != "g/a" || out.Groups[1].FullPath != "g/b" || out.Groups[2].FullPath != "g/c" ||
		out.Groups[2].Clusters == nil || len(out.Projects) != 1 {
		t.Fatalf("CertClusterDiscover() = %+v, want three group owners ordered by path and one project", out)
	}
	md := FormatCertClustersMarkdown(out)
	if !strings.Contains(md, "b &#124; cluster") || !strings.Contains(md, "| project |") {
		t.Errorf("Markdown = %s, want the escaped cluster name and the project row", md)
	}
	if !strings.Contains(FormatCertClustersMarkdown(CertClusterDiscoverOutput{GroupID: 42}), "No certificate-based clusters") {
		t.Errorf("empty Markdown does not say there are none")
	}
}

// TestCertClusterDiscover_Refusals holds the discovery to refusing a group
// it cannot take before any request, and to the hint a 404 carries.
func TestCertClusterDiscover_Refusals(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := CertClusterDiscover(t.Context(), client, CertClusterDiscoverInput{}); err == nil || !strings.Contains(err.Error(), "group_id") {
		t.Fatalf("error = %v, want one naming group_id", err)
	}
	missing := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Group Not Found"}`)
	}))
	if _, err := CertClusterDiscover(t.Context(), missing, CertClusterDiscoverInput{GroupID: 42}); err == nil || !strings.Contains(err.Error(), "group.get") {
		t.Fatalf("error = %v, want the hint naming group.get", err)
	}
}

// TestCertClusterDiscover_CarriesTheCallersContext holds the discovery to
// sending its request with the caller's context.
func TestCertClusterDiscover_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	if _, err := CertClusterDiscover(ctx, client, CertClusterDiscoverInput{GroupID: 42}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	ended := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := CertClusterDiscover(testutil.CancelledCtx(t), ended, CertClusterDiscoverInput{GroupID: 42}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
