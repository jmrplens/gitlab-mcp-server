// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package protectedpackages

import (
	"context"
	"errors"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ListInput holds parameters for listing package protection rules.
type ListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	toolutil.PaginationInput
}

// GetInput is not needed — GitLab API has no get-single-rule endpoint.

// What the create and the update take (the enums of
// app/models/packages/protection/rule.rb at GitLab 19.7.0-ee). maintainer is
// no delete level: it is what a rule without one already asks for.
var (
	protectedPackageTypes = []string{"cargo", "conan", "generic", "helm", "maven", "npm", "nuget", "pypi", "rubygems", "terraform_module"}
	pushLevels            = []string{"maintainer", "owner", "admin"}
	deleteLevels          = []string{"owner", "admin"}
)

// CreateInput holds parameters for creating a package protection rule.
type CreateInput struct {
	ProjectID                   toolutil.StringOrInt         `json:"project_id"                              jsonschema:"Project ID or URL-encoded path,required"`
	PackageNamePattern          string                       `json:"package_name_pattern"                    jsonschema:"Package name pattern with optional wildcards (e.g. @my-scope/my-pkg*),required"`
	PackageType                 string                       `json:"package_type"                            jsonschema:"Package type protected by the rule,required"`
	MinimumAccessLevelForPush   gl.ProtectionRuleAccessLevel `json:"minimum_access_level_for_push,omitempty" jsonschema:"Minimum access level for push. Without one a Developer can push. Send at least one of the two levels"`
	MinimumAccessLevelForDelete gl.ProtectionRuleAccessLevel `json:"minimum_access_level_for_delete,omitempty" jsonschema:"Minimum access level for delete. Without one a Maintainer can delete. GitLab drops it while the project's packages_protected_packages_delete feature flag is off, the default"`
}

// UpdateInput holds parameters for updating a package protection rule.
type UpdateInput struct {
	ProjectID          toolutil.StringOrInt `json:"project_id"                              jsonschema:"Project ID or URL-encoded path,required"`
	RuleID             int64                `json:"rule_id"                                 jsonschema:"Package protection rule ID,required"`
	PackageNamePattern string               `json:"package_name_pattern,omitempty"          jsonschema:"Package name pattern with optional wildcards"`
	PackageType        string               `json:"package_type,omitempty"                  jsonschema:"Package type protected by the rule"`
	// The two levels are pointers so an empty one, the caller removing the
	// minimum, is told from one left out: the update route documents null
	// among their values, and GitLab stores a rule without either minimum
	// (issue 1306).
	MinimumAccessLevelForPush   *gl.ProtectionRuleAccessLevel `json:"minimum_access_level_for_push,omitempty" jsonschema:"Minimum access level for push. Pass an empty string to remove the minimum, which GitLab stores as null. Omit the field to leave it untouched"`
	MinimumAccessLevelForDelete *gl.ProtectionRuleAccessLevel `json:"minimum_access_level_for_delete,omitempty" jsonschema:"Minimum access level for delete. Pass an empty string to remove the minimum, which GitLab stores as null. Omit the field to leave it untouched. GitLab drops it while the project's packages_protected_packages_delete feature flag is off, the default"`
}

// DeleteInput holds parameters for deleting a package protection rule.
type DeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	RuleID    int64                `json:"rule_id"    jsonschema:"Package protection rule ID,required"`
}

// Output represents a package protection rule.
type Output struct {
	toolutil.HintableOutput
	ID                          int64  `json:"id"`
	ProjectID                   int64  `json:"project_id"`
	PackageNamePattern          string `json:"package_name_pattern"`
	PackageType                 string `json:"package_type"`
	MinimumAccessLevelForPush   string `json:"minimum_access_level_for_push,omitempty"`
	MinimumAccessLevelForDelete string `json:"minimum_access_level_for_delete,omitempty"`
}

// ListOutput contains a paginated list of package protection rules.
type ListOutput struct {
	toolutil.HintableOutput
	Rules      []Output                  `json:"rules"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

func toOutput(r *gl.PackageProtectionRule) Output {
	return Output{
		ID:                          r.ID,
		ProjectID:                   r.ProjectID,
		PackageNamePattern:          r.PackageNamePattern,
		PackageType:                 r.PackageType,
		MinimumAccessLevelForPush:   r.MinimumAccessLevelForPush,
		MinimumAccessLevelForDelete: r.MinimumAccessLevelForDelete,
	}
}

// List returns all package protection rules for a project.
func List(ctx context.Context, client *gitlabclient.Client, in ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage("packageProtectionRuleList", err)
	}
	if in.ProjectID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	opts := &gl.ListPackageProtectionRulesOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, in.PaginationInput, toolutil.KeysetPaginationInput{})
	rules, resp, err := client.GL().ProtectedPackages.ListPackageProtectionRules(string(in.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("packageProtectionRuleList", err, http.StatusNotFound,
			"verify project_id with project.get; package protection rules require GitLab 16.7+ and the package_protection_rule feature")
	}
	out := ListOutput{Pagination: toolutil.PaginationFromResponse(resp)}
	for _, r := range rules {
		out.Rules = append(out.Rules, toOutput(r))
	}
	return out, nil
}

// Create adds a new package protection rule to a project.
func Create(ctx context.Context, client *gitlabclient.Client, in CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage("packageProtectionRuleCreate", err)
	}
	if in.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if in.PackageNamePattern == "" {
		return Output{}, errors.New("packageProtectionRuleCreate: package_name_pattern is required")
	}
	if in.PackageType == "" {
		return Output{}, errors.New("packageProtectionRuleCreate: package_type is required")
	}
	opts := &gl.CreatePackageProtectionRulesOptions{
		PackageNamePattern: new(in.PackageNamePattern),
		PackageType:        new(in.PackageType),
	}
	if in.MinimumAccessLevelForPush != "" {
		opts.MinimumAccessLevelForPush = gl.NewNullableWithValue(in.MinimumAccessLevelForPush)
	}
	if in.MinimumAccessLevelForDelete != "" {
		opts.MinimumAccessLevelForDelete = gl.NewNullableWithValue(in.MinimumAccessLevelForDelete)
	}
	rule, _, err := client.GL().ProtectedPackages.CreatePackageProtectionRules(string(in.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("packageProtectionRuleCreate", err, http.StatusBadRequest,
			"package_name_pattern must be a glob (e.g. com.example.*); package_type must be one of {"+strings.Join(protectedPackageTypes, ", ")+"}; minimum_access_level_for_push must be one of {"+strings.Join(pushLevels, ", ")+"} and minimum_access_level_for_delete one of {"+strings.Join(deleteLevels, ", ")+"}, with at least one of the two sent")
	}
	return toOutput(rule), nil
}

// protectionLevelUpdate reads one minimum access level an update sets: nil
// leaves it out, an empty one sends null, which removes the minimum, and any
// other value sends that level. client-go's Nullable carries the null the
// options' pointer could not.
func protectionLevelUpdate(level *gl.ProtectionRuleAccessLevel) gl.Nullable[gl.ProtectionRuleAccessLevel] {
	if level == nil {
		return nil
	}
	if *level == "" {
		return gl.NewNullNullable[gl.ProtectionRuleAccessLevel]()
	}
	return gl.NewNullableWithValue(*level)
}

// Update modifies an existing package protection rule.
func Update(ctx context.Context, client *gitlabclient.Client, in UpdateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage("packageProtectionRuleUpdate", err)
	}
	if in.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if in.RuleID == 0 {
		return Output{}, toolutil.ErrFieldRequired("rule_id")
	}
	opts := &gl.UpdatePackageProtectionRulesOptions{}
	if in.PackageNamePattern != "" {
		opts.PackageNamePattern = new(in.PackageNamePattern)
	}
	if in.PackageType != "" {
		opts.PackageType = new(in.PackageType)
	}
	opts.MinimumAccessLevelForPush = protectionLevelUpdate(in.MinimumAccessLevelForPush)
	opts.MinimumAccessLevelForDelete = protectionLevelUpdate(in.MinimumAccessLevelForDelete)
	// A field the caller did not name is left out of the request, which
	// client-go's UpdatePackageProtectionRulesOptions does from v3.38.0, so
	// GitLab keeps the rule's pattern and type as they
	// are; both are optional on the route and required on the rule.
	rule, _, err := client.GL().ProtectedPackages.UpdatePackageProtectionRules(string(in.ProjectID), in.RuleID, opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("packageProtectionRuleUpdate", err, http.StatusNotFound,
			"verify rule_id with package.protection_rule_list; pattern uniqueness still applies on rename")
	}
	return toOutput(rule), nil
}

// Delete removes a package protection rule from a project.
func Delete(ctx context.Context, client *gitlabclient.Client, in DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage("packageProtectionRuleDelete", err)
	}
	if in.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if in.RuleID == 0 {
		return toolutil.ErrFieldRequired("rule_id")
	}
	_, err := client.GL().ProtectedPackages.DeletePackageProtectionRules(string(in.ProjectID), in.RuleID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("packageProtectionRuleDelete", err, http.StatusNotFound,
			"verify rule_id with package.protection_rule_list; managing protection rules requires Maintainer role or higher")
	}
	return nil
}
