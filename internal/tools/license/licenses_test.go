// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// licenses_test.go covers the four license actions client-go does not
// model: the route each sends, the licenses and export they publish, their
// table and cards, the refusals before any request, the hints of GitLab's
// refusals and the context each request carries.
package license

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// licenseEntryJSON is one API::Entities::GitlabLicense.
const licenseEntryJSON = `{"id":2,"plan":"ultimate","created_at":"2026-11-06T00:00:00Z","starts_at":"2026-11-06","expires_at":"2026-12-06",` +
	`"historical_max":3,"maximum_user_count":3,"licensee":{"Name":"Ops","Company":"Acme|Inc","Email":"ops@acme.test"},"add_ons":{},"expired":false,"overage":0,"user_limit":10}`

// recordedRequest is the method and path of the last request.
type recordedRequest struct {
	method, path string
}

// licensesClient answers every request with status and body and stores its
// method and path.
func licensesClient(t *testing.T, status int, body string, got *atomic.Value) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(recordedRequest{method: r.Method, path: r.URL.Path})
		if strings.HasPrefix(body, "csv:") {
			w.Header().Set("Content-Type", "text/csv")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(strings.TrimPrefix(body, "csv:")))
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// TestList_PublishesEveryLicense holds the list to its route, to the
// licenses it publishes and to its table.
func TestList_PublishesEveryLicense(t *testing.T) {
	var got atomic.Value
	out, err := List(t.Context(), licensesClient(t, http.StatusOK, "["+licenseEntryJSON+"]", &got), ListInput{})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(recordedRequest); req.method != http.MethodGet || req.path != "/api/v4/licenses" {
		t.Errorf("request = %+v", req)
	}
	if len(out.Licenses) != 1 || out.Licenses[0].Plan != "ultimate" || out.Licenses[0].Licensee.Company != "Acme|Inc" || out.Licenses[0].ExpiresAt != "2026-12-06" {
		t.Fatalf("output = %+v", out)
	}
	if md := FormatListMarkdown(out); !strings.Contains(md, "| 2 | ultimate | Acme&#124;Inc |") || !strings.Contains(md, actionLicenseGetByID) {
		t.Errorf("markdown = %s", md)
	}
	if empty := FormatListMarkdown(ListOutput{}); empty != toolutil.EmptyMessage("licenses") {
		t.Errorf("empty = %q", empty)
	}
}

// TestGetByID_SendsTheID holds the read to its route and to the license.
func TestGetByID_SendsTheID(t *testing.T) {
	var got atomic.Value
	out, err := GetByID(t.Context(), licensesClient(t, http.StatusOK, licenseEntryJSON, &got), GetByIDInput{ID: 2})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(recordedRequest); req.path != "/api/v4/license/2" || out.License.ID != 2 {
		t.Errorf("request = %+v, output = %+v", req, out)
	}
}

// TestUsageExport_PublishesTheCSV holds the export to its route, to the CSV
// it publishes and to a card that shows it fenced.
func TestUsageExport_PublishesTheCSV(t *testing.T) {
	var got atomic.Value
	csv := "Date,Active User Count\n2026-12-01,3\n"
	out, err := UsageExport(t.Context(), licensesClient(t, http.StatusOK, "csv:"+csv, &got), UsageExportInput{})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(recordedRequest); req.path != "/api/v4/license/usage_export" || out.Content != csv || out.SizeBytes != len(csv) {
		t.Errorf("request = %+v, output = %+v", req, out)
	}
	if md := FormatUsageExportMarkdown(out); !strings.Contains(md, "```csv") || !strings.Contains(md, "2026-12-01,3") {
		t.Errorf("card = %s", md)
	}
	long := FormatUsageExportMarkdown(UsageExportOutput{Content: strings.Repeat("a,b\n", usageExportPreview), SizeBytes: 4 * usageExportPreview})
	if !strings.Contains(long, "structured result") {
		t.Errorf("a long export's card does not say it is cut:\n%s", long[:200])
	}
}

// TestRefreshBillableUsers_SendsThePut holds the recalculation to its route
// and to GitLab's acceptance.
func TestRefreshBillableUsers_SendsThePut(t *testing.T) {
	var got atomic.Value
	out, err := RefreshBillableUsers(t.Context(), licensesClient(t, http.StatusAccepted, `{"success":true}`, &got), RefreshInput{ID: 2})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(recordedRequest); req.method != http.MethodPut || req.path != "/api/v4/license/2/refresh_billable_users" || !out.Success || out.ID != 2 {
		t.Errorf("request = %+v, output = %+v", req, out)
	}
	if md := FormatRefreshMarkdown(out); !strings.Contains(md, "License ID") || !strings.Contains(md, actionLicenseGetByID) {
		t.Errorf("card = %s", md)
	}
}

// TestLicenses_Refusals_CarryTheirHints holds GitLab's 404, 429 and 403 to
// the way out each names.
func TestLicenses_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{status: http.StatusNotFound, want: "admin.license_list"},
		{status: http.StatusTooManyRequests, want: "Wait before"},
		{status: http.StatusForbidden, want: "administrator"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			var got atomic.Value
			if _, err := RefreshBillableUsers(t.Context(), licensesClient(t, tt.status, `{"message":"refused"}`, &got), RefreshInput{ID: 2}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
	var got atomic.Value
	if _, err := UsageExport(t.Context(), licensesClient(t, http.StatusForbidden, `{"message":"403 Forbidden"}`, &got), UsageExportInput{}); err == nil || !strings.Contains(err.Error(), "administrator") {
		t.Errorf("usage export refusal = %v", err)
	}
}

// TestLicenses_Refusals_SendNothing holds a missing ID, and an ended context,
// to a refusal before any request.
func TestLicenses_Refusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := GetByID(t.Context(), client, GetByIDInput{}); err == nil || !strings.Contains(err.Error(), "id") {
		t.Errorf("get without id = %v", err)
	}
	if _, err := RefreshBillableUsers(t.Context(), client, RefreshInput{}); err == nil || !strings.Contains(err.Error(), "id") {
		t.Errorf("refresh without id = %v", err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := UsageExport(ended, client, UsageExportInput{}); !errors.Is(err, context.Canceled) {
		t.Errorf("error on an ended context = %v, want context.Canceled", err)
	}
}

// TestLicenses_Requests_CarryTheCallersContext proves each action hands its
// context to the request it sends.
func TestLicenses_Requests_CarryTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := List(ctx, c, ListInput{})
			return err
		}},
		{name: "get", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetByID(ctx, c, GetByIDInput{ID: 1})
			return err
		}},
		{name: "usage export", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UsageExport(ctx, c, UsageExportInput{})
			return err
		}},
		{name: "refresh", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := RefreshBillableUsers(ctx, c, RefreshInput{ID: 1})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}
