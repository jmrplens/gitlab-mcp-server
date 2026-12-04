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
	"fmt"
	"net/http"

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

// The hints of a refused request.
const (
	hintLicenseAdmin     = "license endpoints require administrator access on a GitLab Enterprise Edition instance"
	hintLicenseNotFound  = "verify the license id with admin.license_list"
	hintUsageTooLarge    = "the usage export is larger than the server reads in one response"
	hintRefreshThrottled = "GitLab limits how often billable users are recalculated. Wait before asking again"
)

// ListInput takes no parameter: GitLab lists every license.
type ListInput struct{}

// ListOutput is every license the instance holds.
type ListOutput struct {
	toolutil.HintableOutput
	Licenses []Item `json:"licenses"`
}

// GetByIDInput names one license.
type GetByIDInput struct {
	ID int64 `json:"id" jsonschema:"License ID, from admin.license_list,required"`
}

// UsageExportInput takes no parameter: GitLab exports the current license's
// usage.
type UsageExportInput struct{}

// UsageExportOutput is the CSV GitLab exports of the current license's
// historical user counts, bounded by [toolutil.MaxDownloadBytes].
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
	out := ListOutput{Licenses: make([]Item, 0, len(licenses))}
	for _, l := range licenses {
		if l != nil {
			out.Licenses = append(out.Licenses, toItem(l))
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
		if toolutil.IsDownloadTooLarge(err) {
			return UsageExportOutput{}, toolutil.WrapErrWithHint(opUsageExport, err, hintUsageTooLarge)
		}
		return UsageExportOutput{}, toolutil.WrapErrWithStatusHint(opUsageExport, err, http.StatusForbidden, hintLicenseAdmin)
	}
	return UsageExportOutput{SizeBytes: body.Len(), Content: body.String()}, nil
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
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusNotFound):
			return toolutil.WrapErrWithHint(op, err, hintLicenseNotFound)
		case toolutil.IsHTTPStatus(err, http.StatusTooManyRequests):
			return toolutil.WrapErrWithHint(op, err, hintRefreshThrottled)
		default:
			return toolutil.WrapErrWithStatusHint(op, err, http.StatusForbidden, hintLicenseAdmin)
		}
	}
	return nil
}
