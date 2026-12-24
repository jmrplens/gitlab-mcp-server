// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// cleanupPolicyPath is the route of a group's virtual registry cleanup
// policy, one per top-level group.
const cleanupPolicyPath = "groups/%s/-/virtual_registries/cleanup/policy"

// The operations the cleanup policy errors name.
const (
	opGetCleanupPolicy    = "get virtual registry cleanup policy"
	opCreateCleanupPolicy = "create virtual registry cleanup policy"
	opUpdateCleanupPolicy = "update virtual registry cleanup policy"
	opDeleteCleanupPolicy = "delete virtual registry cleanup policy"
	cleanupPolicyFields   = "enabled, keep_n_days_after_download, cadence, notify_on_success, notify_on_failure"
)

// The bounds GitLab holds a cleanup policy to
// (VirtualRegistries::Cleanup::Policy::CADENCES, and values: 1..365).
const (
	minKeepDays = 1
	maxKeepDays = 365
)

// cleanupCadences are the days between two runs GitLab accepts, the one list
// the schemas, the check and its refusal read.
var cleanupCadences = []int64{1, 7, 14, 30, 90}

// cadenceEnum returns [cleanupCadences] as the members of a schema's enum.
func cadenceEnum() []any {
	values := make([]any, len(cleanupCadences))
	for i, days := range cleanupCadences {
		values[i] = days
	}
	return values
}

// CleanupPolicyFields are what a cleanup policy is made of. A field left out
// takes GitLab's default on a creation and stays on an update.
type CleanupPolicyFields struct {
	Enabled                *bool  `json:"enabled,omitempty" jsonschema:"Whether the policy runs"`
	KeepNDaysAfterDownload *int64 `json:"keep_n_days_after_download,omitempty" jsonschema:"Days a cache entry is kept after its last download, 1 to 365"`
	Cadence                *int64 `json:"cadence,omitempty" jsonschema:"Days between two runs: 1, 7, 14, 30 or 90"`
	NotifyOnSuccess        *bool  `json:"notify_on_success,omitempty" jsonschema:"Whether the group's owners are notified of a successful run"`
	NotifyOnFailure        *bool  `json:"notify_on_failure,omitempty" jsonschema:"Whether the group's owners are notified of a failed run"`
}

// CleanupPolicyCreateInput names the group a cleanup policy is created for
// and the policy.
type CleanupPolicyCreateInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Top-level group ID or URL-encoded full path,required"`
	CleanupPolicyFields
}

// CleanupPolicyUpdateInput names the group whose cleanup policy changes and
// what to change.
type CleanupPolicyUpdateInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Top-level group ID or URL-encoded full path,required"`
	CleanupPolicyFields
}

// CleanupPolicyOutput is a group's virtual registry cleanup policy, as
// API::Entities::VirtualRegistries::Cleanup::Policy renders it: its settings,
// its schedule and what its last run did.
type CleanupPolicyOutput struct {
	toolutil.HintableOutput
	GroupID                    int64          `json:"group_id"`
	Enabled                    bool           `json:"enabled"`
	Status                     string         `json:"status,omitempty"`
	Cadence                    int64          `json:"cadence"`
	KeepNDaysAfterDownload     int64          `json:"keep_n_days_after_download"`
	NotifyOnSuccess            bool           `json:"notify_on_success"`
	NotifyOnFailure            bool           `json:"notify_on_failure"`
	NextRunAt                  string         `json:"next_run_at,omitempty"`
	LastRunAt                  string         `json:"last_run_at,omitempty"`
	LastRunDeletedSize         int64          `json:"last_run_deleted_size"`
	LastRunDeletedEntriesCount int64          `json:"last_run_deleted_entries_count"`
	LastRunDetailedMetrics     map[string]any `json:"last_run_detailed_metrics,omitempty"`
	FailureMessage             string         `json:"failure_message,omitempty"`
	CreatedAt                  string         `json:"created_at,omitempty"`
	UpdatedAt                  string         `json:"updated_at,omitempty"`
}

// GetCleanupPolicy reads a group's virtual registry cleanup policy, through
// GET /groups/:id/-/virtual_registries/cleanup/policy.
func GetCleanupPolicy(ctx context.Context, client *gitlabclient.Client, in GroupInput) (CleanupPolicyOutput, error) {
	var out CleanupPolicyOutput
	if err := checkGroup(opGetCleanupPolicy, in.GroupID); err != nil {
		return out, err
	}
	_, err := read(ctx, client, opGetCleanupPolicy, fmt.Sprintf(cleanupPolicyPath, groupScope(in.GroupID)), nil, &out)
	return out, err
}

// CreateCleanupPolicy creates a group's virtual registry cleanup policy,
// through POST /groups/:id/-/virtual_registries/cleanup/policy.
func CreateCleanupPolicy(ctx context.Context, client *gitlabclient.Client, in CleanupPolicyCreateInput) (CleanupPolicyOutput, error) {
	var out CleanupPolicyOutput
	if err := checkGroup(opCreateCleanupPolicy, in.GroupID); err != nil {
		return out, err
	}
	if err := checkCleanupPolicy(opCreateCleanupPolicy, in.CleanupPolicyFields); err != nil {
		return out, err
	}
	err := write(ctx, client, opCreateCleanupPolicy, http.MethodPost, fmt.Sprintf(cleanupPolicyPath, groupScope(in.GroupID)), in.CleanupPolicyFields, &out)
	return out, err
}

// UpdateCleanupPolicy changes a group's virtual registry cleanup policy,
// through PATCH /groups/:id/-/virtual_registries/cleanup/policy. GitLab
// answers a body naming nothing with 400 (at_least_one_of), so it is refused
// here first.
func UpdateCleanupPolicy(ctx context.Context, client *gitlabclient.Client, in CleanupPolicyUpdateInput) (CleanupPolicyOutput, error) {
	var out CleanupPolicyOutput
	if err := checkGroup(opUpdateCleanupPolicy, in.GroupID); err != nil {
		return out, err
	}
	f := in.CleanupPolicyFields
	if f.Enabled == nil && f.KeepNDaysAfterDownload == nil && f.Cadence == nil && f.NotifyOnSuccess == nil && f.NotifyOnFailure == nil {
		return out, errUpdateNothing(opUpdateCleanupPolicy, cleanupPolicyFields)
	}
	if err := checkCleanupPolicy(opUpdateCleanupPolicy, f); err != nil {
		return out, err
	}
	err := write(ctx, client, opUpdateCleanupPolicy, http.MethodPatch, fmt.Sprintf(cleanupPolicyPath, groupScope(in.GroupID)), f, &out)
	return out, err
}

// DeleteCleanupPolicy deletes a group's virtual registry cleanup policy,
// through DELETE /groups/:id/-/virtual_registries/cleanup/policy.
func DeleteCleanupPolicy(ctx context.Context, client *gitlabclient.Client, in GroupInput) error {
	if err := checkGroup(opDeleteCleanupPolicy, in.GroupID); err != nil {
		return err
	}
	return write(ctx, client, opDeleteCleanupPolicy, http.MethodDelete, fmt.Sprintf(cleanupPolicyPath, groupScope(in.GroupID)), nil, nil)
}

// checkCleanupPolicy refuses a cadence or a retention GitLab's values
// refuse.
func checkCleanupPolicy(op string, f CleanupPolicyFields) error {
	if f.Cadence != nil && !slices.Contains(cleanupCadences, *f.Cadence) {
		return fmt.Errorf("%s: cadence %d is not one of the days it takes: %s", op, *f.Cadence, toolutil.EnumValuesText(cadenceEnum()))
	}
	if f.KeepNDaysAfterDownload != nil && (*f.KeepNDaysAfterDownload < minKeepDays || *f.KeepNDaysAfterDownload > maxKeepDays) {
		return fmt.Errorf("%s: keep_n_days_after_download %d is outside %d to %d", op, *f.KeepNDaysAfterDownload, minKeepDays, maxKeepDays)
	}
	return nil
}
