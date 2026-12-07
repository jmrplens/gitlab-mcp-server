// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// licenses.go reaches the license routes client-go does not model
// (ee/lib/api/license.rb): every license the instance holds, one by its ID,
// the usage export of the current license and the recalculation of a
// license's billable users. Each request is built here through NewRequest,
// and the licenses decode into client-go's own License, which models the
// entity's fields.

package license

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the licenses.
const (
	licensesPath     = "licenses"
	licenseByIDPath  = "license/%d"
	usageExportPath  = "license/usage_export"
	refreshUsersPath = "license/%d/refresh_billable_users"
)

// The operations the actions wrap their errors with.
const (
	opList        = "license_list"
	opGetByID     = "license_get_by_id"
	opUsageExport = "license_usage_export"
	opRefresh     = "license_refresh_billable_users"
)

// The hints of a refused request. GitLab mounts the license API only in its
// Enterprise Edition codebase, so a Community Edition instance answers every
// license route 404, the list included.
const (
	hintLicenseAdmin     = "license endpoints require administrator access on a GitLab Enterprise Edition instance"
	hintLicenseNotFound  = "GitLab holds no license with that id: verify it with admin.license_list. A Community Edition instance mounts no license API and answers 404 to every license route"
	hintLicensesMissing  = "the license API is mounted only by GitLab's Enterprise Edition codebase, so a Community Edition instance answers 404"
	hintUsageTooLarge    = "the usage export is larger than the server reads in one response"
	hintUsageUnreadable  = "the usage export's header could not be read as CSV or has no License Key row where GitLab writes one, so it is withheld rather than risk publishing the license key its header rows carry"
	hintRefreshThrottled = "GitLab limits how often billable users are recalculated. Wait before asking again"
)

// licenseKeyCell is the first cell of the row the usage export carries the
// instance's whole license key in (HistoricalUserData::CsvService#header_csv,
// ee/app/services/historical_user_data/csv_service.rb at v19.6.1-ee).
const licenseKeyCell = "License Key"

// ListInput takes no parameter: GitLab lists every license.
type ListInput struct{}

// ListOutput is every license the instance holds.
type ListOutput struct {
	toolutil.HintableOutput
	Licenses []ListItem `json:"licenses"`
}

// ListItem is one license as GET /licenses renders it
// (API::Entities::GitlabLicense): every field of [Item] but the active user
// count, which only the routes reading one license answer
// (GitlabLicenseWithActiveUsers). Publishing that field here would report a
// count of 0 GitLab never sent.
type ListItem struct {
	ID               int64        `json:"id"`
	Plan             string       `json:"plan"`
	CreatedAt        string       `json:"created_at,omitempty"`
	StartsAt         string       `json:"starts_at,omitempty"`
	ExpiresAt        string       `json:"expires_at,omitempty"`
	HistoricalMax    int64        `json:"historical_max"`
	MaximumUserCount int64        `json:"maximum_user_count"`
	Expired          bool         `json:"expired"`
	Overage          int64        `json:"overage"`
	UserLimit        int64        `json:"user_limit"`
	Licensee         LicenseeItem `json:"licensee"`
	AddOns           AddOnsItem   `json:"add_ons"`
}

// toListItem converts a license of the listing, leaving out the active user
// count the listing does not carry.
func toListItem(l *gl.License) ListItem {
	item := toItem(l)
	return ListItem{
		ID:               item.ID,
		Plan:             item.Plan,
		CreatedAt:        item.CreatedAt,
		StartsAt:         item.StartsAt,
		ExpiresAt:        item.ExpiresAt,
		HistoricalMax:    item.HistoricalMax,
		MaximumUserCount: item.MaximumUserCount,
		Expired:          item.Expired,
		Overage:          item.Overage,
		UserLimit:        item.UserLimit,
		Licensee:         item.Licensee,
		AddOns:           item.AddOns,
	}
}

// GetByIDInput names one license.
type GetByIDInput struct {
	ID int64 `json:"id" jsonschema:"License ID, from admin.license_list,required"`
}

// UsageExportInput takes no parameter: GitLab exports the current license's
// usage.
type UsageExportInput struct{}

// UsageExportOutput is the CSV GitLab exports of the current license's
// historical user counts, bounded by [toolutil.MaxDownloadBytes], with the
// license key of its first header row replaced by
// [toolutil.RedactedSecretValue]. SizeBytes is the size of what GitLab sent.
type UsageExportOutput struct {
	toolutil.HintableOutput
	SizeBytes int    `json:"size_bytes"`
	Content   string `json:"content"`
}

// RefreshInput names the license whose billable users are recalculated.
type RefreshInput struct {
	ID int64 `json:"id" jsonschema:"License ID, from admin.license_list,required"`
}

// RefreshOutput is GitLab's acceptance of the recalculation, which it runs in
// the background.
type RefreshOutput struct {
	toolutil.HintableOutput
	ID      int64 `json:"id"`
	Success bool  `json:"success"`
}

// List reads every license the instance holds, through GET /licenses.
func List(ctx context.Context, client *gitlabclient.Client, _ ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	var licenses []*gl.License
	if err := send(ctx, client, opList, http.MethodGet, licensesPath, &licenses); err != nil {
		return ListOutput{}, err
	}
	out := ListOutput{Licenses: make([]ListItem, 0, len(licenses))}
	for _, l := range licenses {
		if l != nil {
			out.Licenses = append(out.Licenses, toListItem(l))
		}
	}
	return out, nil
}

// GetByID reads one license by its ID, through GET /license/:id.
func GetByID(ctx context.Context, client *gitlabclient.Client, input GetByIDInput) (GetOutput, error) {
	if err := ctx.Err(); err != nil {
		return GetOutput{}, err
	}
	if input.ID <= 0 {
		return GetOutput{}, toolutil.ErrRequiredInt64(opGetByID, "id")
	}
	var lic gl.License
	if err := send(ctx, client, opGetByID, http.MethodGet, fmt.Sprintf(licenseByIDPath, input.ID), &lic); err != nil {
		return GetOutput{}, err
	}
	return GetOutput{License: toItem(&lic)}, nil
}

// UsageExport downloads the usage export of the current license, the CSV of
// its historical user counts, through GET /license/usage_export, under the
// shared download ceiling.
//
// GitLab opens the CSV with the row License Key and the instance's whole
// license key, which anyone could install on another instance; every other
// license read leaves the key out, so it is redacted here before the content
// reaches the output or the card. The request is not a pure read either: on
// an instance whose current license is an offline cloud license GitLab's
// after hook records the export in the license_usage_data_exported setting
// (ee/lib/api/license.rb:29-31 at v19.6.1-ee), which is why the catalog
// classifies the action as a write.
func UsageExport(ctx context.Context, client *gitlabclient.Client, _ UsageExportInput) (UsageExportOutput, error) {
	if err := ctx.Err(); err != nil {
		return UsageExportOutput{}, err
	}
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	req, err := client.GL().NewRequest(http.MethodGet, usageExportPath, nil, []gl.RequestOptionFunc{gl.WithContext(limited)})
	if err != nil {
		return UsageExportOutput{}, toolutil.WrapErr(opUsageExport, err)
	}
	var body bytes.Buffer
	if _, err = client.GL().Do(req, &body); err != nil {
		switch {
		case toolutil.IsDownloadTooLarge(err):
			return UsageExportOutput{}, toolutil.WrapErrWithHint(opUsageExport, err, hintUsageTooLarge)
		case toolutil.IsHTTPStatus(err, http.StatusNotFound):
			return UsageExportOutput{}, toolutil.WrapErrWithHint(opUsageExport, err, hintLicensesMissing)
		case toolutil.IsPermissionRefusal(err):
			return UsageExportOutput{}, toolutil.WrapErrWithHint(opUsageExport, err, hintLicenseAdmin)
		default:
			return UsageExportOutput{}, toolutil.WrapErrWithMessage(opUsageExport, err)
		}
	}
	content, err := redactLicenseKey(body.String())
	if err != nil {
		return UsageExportOutput{}, toolutil.WrapErrWithHint(opUsageExport, err, hintUsageUnreadable)
	}
	return UsageExportOutput{SizeBytes: body.Len(), Content: content}, nil
}

// errNoLicenseKeyRow is what [redactLicenseKey] answers a usage export whose
// header ends, at the blank separator row or at the end of the content,
// without the License Key row. It names no byte of the content.
var errNoLicenseKeyRow = errors.New("the usage export's header carries no " + licenseKeyCell + " row")

// redactLicenseKey replaces the value of the usage export's License Key row
// with [toolutil.RedactedSecretValue], leaving every other byte as GitLab
// sent it. The key is a multi-line block GitLab's CSV writer quotes, so the
// rows are read as CSV, up to the blank separator row that ends the header.
// It fails closed: a header that does not read as CSV, and one that ends
// before any row whose first cell is License Key (a renamed or recased
// label, a byte order mark before it, a column put in front of it), are
// errors rather than content published with the key in it.
func redactLicenseKey(content string) (string, error) {
	reader := csv.NewReader(strings.NewReader(content))
	reader.FieldsPerRecord = -1
	for {
		start := reader.InputOffset()
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return "", errNoLicenseKeyRow
		}
		if err != nil {
			return "", err
		}
		end := reader.InputOffset()
		if record[0] == licenseKeyCell {
			row := licenseKeyCell + "," + toolutil.RedactedSecretValue
			switch read := content[:end]; {
			case strings.HasSuffix(read, "\r\n"):
				row += "\r\n"
			case strings.HasSuffix(read, "\n"):
				row += "\n"
			}
			return content[:start] + row + content[end:], nil
		}
		if strings.Join(record, "") == "" {
			return "", errNoLicenseKeyRow
		}
	}
}

// RefreshBillableUsers asks GitLab to recalculate a license's billable
// users, through PUT /license/:id/refresh_billable_users. GitLab accepts the
// request and recalculates in the background.
func RefreshBillableUsers(ctx context.Context, client *gitlabclient.Client, input RefreshInput) (RefreshOutput, error) {
	if err := ctx.Err(); err != nil {
		return RefreshOutput{}, err
	}
	if input.ID <= 0 {
		return RefreshOutput{}, toolutil.ErrRequiredInt64(opRefresh, "id")
	}
	out := RefreshOutput{ID: input.ID}
	if err := send(ctx, client, opRefresh, http.MethodPut, fmt.Sprintf(refreshUsersPath, input.ID), &out); err != nil {
		return RefreshOutput{}, err
	}
	out.ID = input.ID
	return out, nil
}

// send sends one license request and decodes its answer into out.
func send(ctx context.Context, client *gitlabclient.Client, op, method, path string, out any) error {
	req, err := client.GL().NewRequest(method, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, out); err != nil {
		return refusal(op, err)
	}
	return nil
}

// refusal wraps what GitLab refused a license request with, adding the way
// out its status names. A 404 names the license only for the two actions
// that take its ID: the list's 404 can mean only that the instance mounts no
// license API. The administrator hint follows a permission refusal rather
// than a 403, since GitLab refuses a missing permission with 401 at a family
// of REST routes, and the throttling hint follows only the recalculation.
func refusal(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound) && op == opList:
		return toolutil.WrapErrWithHint(op, err, hintLicensesMissing)
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, hintLicenseNotFound)
	case op == opRefresh && toolutil.IsHTTPStatus(err, http.StatusTooManyRequests):
		return toolutil.WrapErrWithHint(op, err, hintRefreshThrottled)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintLicenseAdmin)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}
