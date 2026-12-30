// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// licenses_test.go covers the four license actions client-go does not
// model: the route each sends, the licenses and export they publish, their
// table and cards, the refusals before any request, the hints of GitLab's
// refusals and the context each request carries.
package license

import (
	"context"
	"encoding/json"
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
	// GET /licenses answers API::Entities::GitlabLicense, which carries no
	// active user count, so the listing publishes none rather than a 0.
	published, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(published), "active_users") {
		t.Errorf("listing publishes active_users, which GET /licenses never sends: %s", published)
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

// licenseKeyBlob is a license key as GitLab's CSV writer quotes it, a
// multi-line block, which must reach neither the output nor the card.
const licenseKeyBlob = "eyJkYXRhIjoiU2VjcmV0TGljZW5zZUtleSJ9\nTGljZW5zZUtleVNlY29uZExpbmU=\n"

// usageExportCSV is a usage export shaped as GitLab's
// HistoricalUserData::CsvService writes it: the header rows, the license
// key first, a blank separator row, then the historical user counts.
const usageExportCSV = "License Key,\"" + licenseKeyBlob + "\"\n" +
	"Email,ops@acme.test\n" +
	"License Start Date,2026-11-06\n" +
	"Company,\"Acme, Inc\"\n" +
	",\n" +
	"Date,Billable User Count\n" +
	"2026-12-01,3\n"

// TestUsageExport_PublishesTheCSV_WithTheLicenseKeyRedacted holds the export
// to its route, to the CSV it publishes with the License Key row redacted and
// every other byte as GitLab sent it, and to a card that shows it fenced
// without the key.
func TestUsageExport_PublishesTheCSV_WithTheLicenseKeyRedacted(t *testing.T) {
	var got atomic.Value
	out, err := UsageExport(t.Context(), licensesClient(t, http.StatusOK, "csv:"+usageExportCSV, &got), UsageExportInput{})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	want := "License Key," + toolutil.RedactedSecretValue + "\n" + strings.SplitN(usageExportCSV, "\"\n", 2)[1]
	if req := got.Load().(recordedRequest); req.path != "/api/v4/license/usage_export" || out.Content != want || out.SizeBytes != len(usageExportCSV) {
		t.Errorf("request = %+v, output = %+v", req, out)
	}
	md := FormatUsageExportMarkdown(out)
	for line := range strings.SplitSeq(strings.TrimSpace(licenseKeyBlob), "\n") {
		if strings.Contains(out.Content, line) || strings.Contains(md, line) {
			t.Errorf("the license key was published:\n%s\n%s", out.Content, md)
		}
	}
	if !strings.Contains(md, "```csv") || !strings.Contains(md, "2026-12-01,3") || !strings.Contains(md, toolutil.RedactedSecretValue) {
		t.Errorf("card = %s", md)
	}
	long := FormatUsageExportMarkdown(UsageExportOutput{Content: strings.Repeat("a,b\n", usageExportPreview), SizeBytes: 4 * usageExportPreview})
	if !strings.Contains(long, "structured result") {
		t.Errorf("a long export's card does not say it is cut:\n%s", long[:200])
	}
	whole := FormatUsageExportMarkdown(UsageExportOutput{Content: strings.Repeat("x", usageExportPreview), SizeBytes: usageExportPreview})
	if strings.Contains(whole, "structured result") {
		t.Errorf("an export as long as the preview is said to be cut:\n%s", whole[:200])
	}
}

// TestRedactLicenseKey_HeaderShapes_RedactOnlyTheKeyRow holds the redaction
// to the License Key row wherever it stands in the header and to the line
// ending GitLab wrote, and holds a header that ends without that row, or that
// does not read as CSV, to a refusal rather than content published with the
// key in it. A License Key cell after the separator is data, but a header
// that ended before any key row is refused all the same.
func TestRedactLicenseKey_HeaderShapes_RedactOnlyTheKeyRow(t *testing.T) {
	tests := []struct {
		name, in, want string
		wantErr        bool
	}{
		{name: "unquoted key", in: "License Key,abc\n,\nDate,Count\n", want: "License Key,REDACTED\n,\nDate,Count\n"},
		{name: "key after another row", in: "Email,a@b.test\r\nLicense Key,\"x\r\ny\"\r\n,\r\n", want: "Email,a@b.test\r\nLicense Key,REDACTED\r\n,\r\n"},
		{name: "key on the last line", in: "License Key,abc", want: "License Key,REDACTED"},
		{name: "no key row", in: "Date,Active User Count\n2026-12-01,abc\n", wantErr: true},
		{name: "a key cell after the separator", in: ",\nLicense Key,abc\n", wantErr: true},
		{name: "byte order mark before the key", in: "\xef\xbb\xbfLicense Key,abc\n,\n", wantErr: true},
		{name: "recased label", in: "license key,abc\n,\n", wantErr: true},
		{name: "a column in front of the key", in: "Instance,License Key,abc\n,\n", wantErr: true},
		{name: "header without the key row", in: "Email,abc@b.test\n,\n", wantErr: true},
		{name: "empty export", in: "", wantErr: true},
		{name: "unterminated quote", in: "License Key,\"abc\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := redactLicenseKey(tt.in)
			if tt.wantErr {
				if err == nil || strings.Contains(err.Error(), "abc") {
					t.Errorf("redactLicenseKey(%q) = %q, %v, want an error that does not echo the content", tt.in, got, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("redactLicenseKey(%q) = %q, %v, want %q", tt.in, got, err, tt.want)
			}
		})
	}
}

// TestUsageExport_UnreadableCSV_IsWithheld holds an export whose header does
// not read as CSV to an error that publishes none of it.
func TestUsageExport_UnreadableCSV_IsWithheld(t *testing.T) {
	var got atomic.Value
	_, err := UsageExport(t.Context(), licensesClient(t, http.StatusOK, "csv:License Key,\"SecretKeyBlob\n", &got), UsageExportInput{})
	if err == nil || !strings.Contains(err.Error(), "withheld") || strings.Contains(err.Error(), "SecretKeyBlob") {
		t.Errorf("error = %v, want the refusal that withholds the export", err)
	}
}

// TestUsageExport_HeaderWithoutKeyRow_IsWithheld holds an export whose
// header ends without a License Key row GitLab's label names, here behind a
// byte order mark, to an error that publishes none of it.
func TestUsageExport_HeaderWithoutKeyRow_IsWithheld(t *testing.T) {
	var got atomic.Value
	_, err := UsageExport(t.Context(), licensesClient(t, http.StatusOK, "csv:\xef\xbb\xbfLicense Key,SecretKeyBlob\n,\nDate,Count\n", &got), UsageExportInput{})
	if err == nil || !strings.Contains(err.Error(), "withheld") || strings.Contains(err.Error(), "SecretKeyBlob") {
		t.Errorf("error = %v, want the refusal that withholds the export", err)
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

// TestLicenses_Refusals_CarryTheirHints holds GitLab's 404, 429, 403 and 401
// to the way out each names for the action that sent the request: the
// license ID only where one was passed, the Enterprise Edition codebase for
// the list and the export, the throttling for the recalculation alone.
func TestLicenses_Refusals_CarryTheirHints(t *testing.T) {
	refresh := func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := RefreshBillableUsers(ctx, c, RefreshInput{ID: 2})
		return err
	}
	list := func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := List(ctx, c, ListInput{})
		return err
	}
	get := func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := GetByID(ctx, c, GetByIDInput{ID: 2})
		return err
	}
	export := func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := UsageExport(ctx, c, UsageExportInput{})
		return err
	}
	tests := []struct {
		name    string
		call    func(context.Context, *gitlabclient.Client) error
		status  int
		want    string
		notWant string
	}{
		{name: "refresh 404", call: refresh, status: http.StatusNotFound, want: "admin.license_list"},
		{name: "get 404", call: get, status: http.StatusNotFound, want: "admin.license_list"},
		{name: "list 404", call: list, status: http.StatusNotFound, want: "Enterprise Edition", notWant: "admin.license_list"},
		{name: "export 404", call: export, status: http.StatusNotFound, want: "Enterprise Edition"},
		{name: "refresh 429", call: refresh, status: http.StatusTooManyRequests, want: "Wait before"},
		{name: "list 429", call: list, status: http.StatusTooManyRequests, want: "refused", notWant: "Wait before"},
		{name: "refresh 403", call: refresh, status: http.StatusForbidden, want: "administrator"},
		{name: "list 401", call: list, status: http.StatusUnauthorized, want: "administrator"},
		{name: "export 403", call: export, status: http.StatusForbidden, want: "administrator"},
		{name: "export 401", call: export, status: http.StatusUnauthorized, want: "administrator"},
		{name: "export 409", call: export, status: http.StatusConflict, want: "refused", notWant: "administrator"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			err := tt.call(t.Context(), licensesClient(t, tt.status, `{"message":"refused"}`, &got))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
			if tt.notWant != "" && strings.Contains(err.Error(), tt.notWant) {
				t.Errorf("error = %v, want none naming %q", err, tt.notWant)
			}
		})
	}
}

// TestList_ANullEntry_IsLeftOut holds the list to the licenses GitLab sent: a
// null among them is left out, and the ones beside it are published.
func TestList_ANullEntry_IsLeftOut(t *testing.T) {
	var got atomic.Value
	out, err := List(t.Context(), licensesClient(t, http.StatusOK, "[null,"+licenseEntryJSON+"]", &got), ListInput{})
	if err != nil || len(out.Licenses) != 1 || out.Licenses[0].ID != 2 {
		t.Errorf("licenses = %+v, %v, want license 2 alone", out.Licenses, err)
	}
}

// TestUsageExport_AtTheCeiling_ComesBackWhole holds an export of exactly the
// download ceiling to coming back with every byte.
func TestUsageExport_AtTheCeiling_ComesBackWhole(t *testing.T) {
	const header = "License Key,abc\n\n"
	var got atomic.Value
	client := licensesClient(t, http.StatusOK, "csv:"+header+strings.Repeat("x", toolutil.MaxDownloadBytes-len(header)), &got)
	out, err := UsageExport(t.Context(), client, UsageExportInput{})
	if err != nil || out.SizeBytes != toolutil.MaxDownloadBytes {
		t.Errorf("export = %d bytes, %v, want it whole", out.SizeBytes, err)
	}
}

// TestUsageExport_OverTheCeiling_IsRefusedWhole holds an export one byte past
// the download ceiling to an error that says so and publishes nothing of it.
func TestUsageExport_OverTheCeiling_IsRefusedWhole(t *testing.T) {
	const header = "License Key,abc\n\n"
	var got atomic.Value
	client := licensesClient(t, http.StatusOK, "csv:"+header+strings.Repeat("x", toolutil.MaxDownloadBytes+1-len(header)), &got)
	out, err := UsageExport(t.Context(), client, UsageExportInput{})
	if err == nil || !strings.Contains(err.Error(), hintUsageTooLarge) {
		t.Errorf("error = %v, want one naming the ceiling", err)
	}
	if out.SizeBytes != 0 || out.Content != "" {
		t.Errorf("output = %d bytes, %d of content, want none", out.SizeBytes, len(out.Content))
	}
}

// TestLicenses_Refusals_SendNothing holds a missing ID to a refusal before
// any request.
func TestLicenses_Refusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := GetByID(t.Context(), client, GetByIDInput{}); err == nil || !strings.Contains(err.Error(), "id") {
		t.Errorf("get without id = %v", err)
	}
	if _, err := RefreshBillableUsers(t.Context(), client, RefreshInput{}); err == nil || !strings.Contains(err.Error(), "id") {
		t.Errorf("refresh without id = %v", err)
	}
}

// licensesAction is one action called with everything it requires, the
// operation its errors are under and the one request it sends.
type licensesAction struct {
	name, op, method, path string
	call                   func(context.Context, *gitlabclient.Client) error
}

// licensesActions are the four actions.
func licensesActions() []licensesAction {
	return []licensesAction{
		{name: "list", op: opList, method: http.MethodGet, path: "/api/v4/licenses", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := List(ctx, c, ListInput{})
			return err
		}},
		{name: "get", op: opGetByID, method: http.MethodGet, path: "/api/v4/license/1", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetByID(ctx, c, GetByIDInput{ID: 1})
			return err
		}},
		{name: "usage export", op: opUsageExport, method: http.MethodGet, path: "/api/v4/license/usage_export", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UsageExport(ctx, c, UsageExportInput{})
			return err
		}},
		{name: "refresh", op: opRefresh, method: http.MethodPut, path: "/api/v4/license/1/refresh_billable_users", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := RefreshBillableUsers(ctx, c, RefreshInput{ID: 1})
			return err
		}},
	}
}

// TestLicenses_Requests_NotBuilt_EndTheAction holds each action to a request
// that could not be built: it ends in that failure under its own operation,
// having asked for that one request.
func TestLicenses_Requests_NotBuilt_EndTheAction(t *testing.T) {
	for _, tt := range licensesActions() {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want one under %s", err, tt.op)
			}
		})
	}
}

// TestLicenses_OnAnEndedContext_AnswerItsErrorAlone holds each action to
// stopping before it builds a request when its context has already ended:
// the error is the context's own, with no operation around it.
func TestLicenses_OnAnEndedContext_AnswerItsErrorAlone(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	for _, tt := range licensesActions() {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(testutil.CancelledCtx(t), client); err == nil || err.Error() != context.Canceled.Error() {
				t.Errorf("error = %v, want %v and nothing around it", err, context.Canceled)
			}
		})
	}
}

// TestLicenses_Requests_CarryTheCallersContext proves each action hands its
// context to the request it sends.
func TestLicenses_Requests_CarryTheCallersContext(t *testing.T) {
	for _, tt := range licensesActions() {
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
