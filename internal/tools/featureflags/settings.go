// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package featureflags

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// minimumRoles are the values GitLab accepts for minimum_role, the keys of
// ProjectSetting::FEATURE_FLAGS_MANAGEMENT_ROLES, in the order GitLab
// declares them. The update route refuses any other value with 400.
var minimumRoles = []string{"no_one_allowed", "developer", "maintainer", "owner"}

// settingsPathFormat is the route both settings actions send, GET to read
// and PUT to write, with the project's escaped ID or path in its one segment.
const settingsPathFormat = "projects/%s/feature_flags_settings"

// SettingsOutput is a project's feature flag settings, what GitLab's
// API::Entities::FeatureFlag::Settings exposes: the minimum role a member
// needs to create, update, toggle and delete the project's feature flags.
type SettingsOutput struct {
	toolutil.HintableOutput
	MinimumRole string `json:"minimum_role"`
}

// GetSettingsInput names the project whose feature flag settings are read.
type GetSettingsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
}

// UpdateSettingsInput names the project whose feature flag settings are
// changed, and the minimum role to set.
type UpdateSettingsInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	MinimumRole string               `json:"minimum_role" jsonschema:"Minimum role required to create, update, toggle and delete the project's feature flags: no_one_allowed, developer, maintainer or owner. Changing it away from owner or no_one_allowed needs the Owner role,required"`
}

// settingsRequest is the body of the update, which NewRequest encodes as
// JSON for a PUT.
type settingsRequest struct {
	MinimumRole string `json:"minimum_role"`
}

// settingsResponse decodes what both routes answer.
type settingsResponse struct {
	MinimumRole string `json:"minimum_role"`
}

// GetFeatureFlagSettings reads a project's feature flag settings. client-go
// has no method for the route, so the request is built here.
func GetFeatureFlagSettings(ctx context.Context, client *gitlabclient.Client, input GetSettingsInput) (SettingsOutput, error) {
	const op = "feature_flag_settings_get"
	if input.ProjectID == "" {
		return SettingsOutput{}, toolutil.WrapErrWithMessage(op, toolutil.ErrFieldRequired("project_id"))
	}
	path := fmt.Sprintf(settingsPathFormat, gl.PathEscape(string(input.ProjectID)))
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return SettingsOutput{}, toolutil.WrapErr(op, err)
	}
	var settings settingsResponse
	if _, err = client.GL().Do(req, &settings); err != nil {
		return SettingsOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify the project exists with project.get; GitLab serves feature flag settings from release 19.4 on")
	}
	return SettingsOutput{MinimumRole: settings.MinimumRole}, nil
}

// UpdateFeatureFlagSettings sets the minimum role a project's members need to
// manage its feature flags, and answers the settings GitLab saved. client-go
// has no method for the route, so the request is built here.
func UpdateFeatureFlagSettings(ctx context.Context, client *gitlabclient.Client, input UpdateSettingsInput) (SettingsOutput, error) {
	const op = "feature_flag_settings_update"
	if input.ProjectID == "" {
		return SettingsOutput{}, toolutil.WrapErrWithMessage(op, toolutil.ErrFieldRequired("project_id"))
	}
	if input.MinimumRole == "" {
		return SettingsOutput{}, toolutil.WrapErrWithMessage(op, toolutil.ErrFieldRequired("minimum_role"))
	}
	path := fmt.Sprintf(settingsPathFormat, gl.PathEscape(string(input.ProjectID)))
	body := settingsRequest{MinimumRole: input.MinimumRole}
	req, err := client.GL().NewRequest(http.MethodPut, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return SettingsOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	var settings settingsResponse
	if _, err = client.GL().Do(req, &settings); err != nil {
		switch {
		case toolutil.IsPermissionRefusal(err):
			return SettingsOutput{}, toolutil.WrapErrWithHint(op, err,
				"changing feature flag settings requires the Maintainer role, and changing minimum_role away from owner or no_one_allowed requires the Owner role")
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			return SettingsOutput{}, toolutil.WrapErrWithHint(op, err,
				"minimum_role must be one of "+strings.Join(minimumRoles, ", "))
		}
		return SettingsOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify the project exists with project.get; GitLab serves feature flag settings from release 19.4 on")
	}
	return SettingsOutput{MinimumRole: settings.MinimumRole}, nil
}
