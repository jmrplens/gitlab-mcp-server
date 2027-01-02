// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package billingadmin

import (
	"context"
	"fmt"
	"net/http"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a namespace's subscription and plan settings.
const (
	subscriptionPath = "namespaces/%s/gitlab_subscription"
	namespacePath    = "namespaces/%s"
)

// The operations the subscription and namespace actions wrap their errors
// with.
const (
	opSubscriptionGet    = "namespace_subscription_get"
	opSubscriptionCreate = "namespace_subscription_create"
	opSubscriptionUpdate = "namespace_subscription_update"
	opNamespaceUpdate    = "namespace_update"
)

// SubscriptionAttributes are the settings of a subscription a create or an
// update sends. A field left out keeps what GitLab holds.
type SubscriptionAttributes struct {
	EndDate            *string `json:"end_date,omitempty"             jsonschema:"End date of the subscription, YYYY-MM-DD"`
	PlanCode           *string `json:"plan_code,omitempty"            jsonschema:"Code of the subscription's tier, such as premium or ultimate"`
	Seats              *int64  `json:"seats,omitempty"                jsonschema:"Number of seats in the subscription"`
	MaxSeatsUsed       *int64  `json:"max_seats_used,omitempty"       jsonschema:"Highest number of active users in the last month"`
	AutoRenew          *bool   `json:"auto_renew,omitempty"           jsonschema:"Whether the subscription renews on its end date"`
	Trial              *bool   `json:"trial,omitempty"                jsonschema:"Whether the subscription is a trial"`
	TrialStartsOn      *string `json:"trial_starts_on,omitempty"      jsonschema:"Start date of the trial, YYYY-MM-DD"`
	TrialEndsOn        *string `json:"trial_ends_on,omitempty"        jsonschema:"End date of the trial, YYYY-MM-DD"`
	TrialExtensionType *int64  `json:"trial_extension_type,omitempty" jsonschema:"Type of trial extension: 1 extended, 2 reactivated"`
}

// SubscriptionGetInput names the namespace whose subscription is read.
type SubscriptionGetInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id" jsonschema:"Namespace ID or full path, not URL-encoded,required"`
}

// SubscriptionCreateInput creates a namespace's subscription.
type SubscriptionCreateInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id" jsonschema:"Namespace ID or full path, not URL-encoded,required"`
	StartDate   string               `json:"start_date"   jsonschema:"Start date of the subscription, YYYY-MM-DD,required"`
	SubscriptionAttributes
}

// SubscriptionUpdateInput changes a namespace's subscription.
type SubscriptionUpdateInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"         jsonschema:"Namespace ID or full path, not URL-encoded,required"`
	StartDate   *string              `json:"start_date,omitempty" jsonschema:"Start date of the subscription, YYYY-MM-DD"`
	SubscriptionAttributes
}

// subscriptionBody is the body of a subscription's create or update.
type subscriptionBody struct {
	StartDate *string `json:"start_date,omitempty"`
	SubscriptionAttributes
}

// NamespaceSubscriptionAttributes is the subscription a namespace update
// changes beside the namespace's plan settings.
type NamespaceSubscriptionAttributes struct {
	StartDate *string `json:"start_date,omitempty" jsonschema:"Start date of the subscription, YYYY-MM-DD"`
	SubscriptionAttributes
}

// NamespaceUpdateInput changes a namespace's plan settings.
type NamespaceUpdateInput struct {
	NamespaceID                      toolutil.StringOrInt             `json:"namespace_id"                                   jsonschema:"Namespace ID or full path, not URL-encoded,required"`
	SharedRunnersMinutesLimit        *int64                           `json:"shared_runners_minutes_limit,omitempty"         jsonschema:"Compute minutes quota of the namespace"`
	ExtraSharedRunnersMinutesLimit   *int64                           `json:"extra_shared_runners_minutes_limit,omitempty"   jsonschema:"Extra compute minutes of the namespace"`
	AdditionalPurchasedStorageSize   *int64                           `json:"additional_purchased_storage_size,omitempty"    jsonschema:"Additional storage purchased for the namespace, in MiB"`
	AdditionalPurchasedStorageEndsOn *string                          `json:"additional_purchased_storage_ends_on,omitempty" jsonschema:"End date of the additional purchased storage, YYYY-MM-DD"`
	GitLabSubscriptionAttributes     *NamespaceSubscriptionAttributes `json:"gitlab_subscription_attributes,omitempty"       jsonschema:"The namespace's subscription, changed with its plan settings"`
}

// namespaceBody is the body of a namespace update.
type namespaceBody struct {
	SharedRunnersMinutesLimit        *int64                           `json:"shared_runners_minutes_limit,omitempty"`
	ExtraSharedRunnersMinutesLimit   *int64                           `json:"extra_shared_runners_minutes_limit,omitempty"`
	AdditionalPurchasedStorageSize   *int64                           `json:"additional_purchased_storage_size,omitempty"`
	AdditionalPurchasedStorageEndsOn *string                          `json:"additional_purchased_storage_ends_on,omitempty"`
	GitLabSubscriptionAttributes     *NamespaceSubscriptionAttributes `json:"gitlab_subscription_attributes,omitempty"`
}

// SubscriptionPlan is the plan of a subscription.
type SubscriptionPlan struct {
	Code          *string `json:"code"`
	Name          *string `json:"name"`
	Trial         *bool   `json:"trial"`
	AutoRenew     *bool   `json:"auto_renew"`
	Upgradable    *bool   `json:"upgradable"`
	ExcludeGuests *bool   `json:"exclude_guests"`
}

// SubscriptionUsage is the seat usage of a subscription.
type SubscriptionUsage struct {
	SeatsInSubscription *int64 `json:"seats_in_subscription"`
	SeatsInUse          *int64 `json:"seats_in_use"`
	MaxSeatsUsed        *int64 `json:"max_seats_used"`
	SeatsOwed           *int64 `json:"seats_owed"`
}

// SubscriptionBilling is the billing period of a subscription.
type SubscriptionBilling struct {
	SubscriptionStartDate *string `json:"subscription_start_date"`
	SubscriptionEndDate   *string `json:"subscription_end_date"`
	TrialEndsOn           *string `json:"trial_ends_on"`
}

// SubscriptionOutput is a namespace's subscription as
// API::Entities::GitlabSubscription renders it. A namespace with none
// answers every field null.
type SubscriptionOutput struct {
	toolutil.HintableOutput
	Plan    SubscriptionPlan    `json:"plan"`
	Usage   SubscriptionUsage   `json:"usage"`
	Billing SubscriptionBilling `json:"billing"`
}

// NamespaceOutput is a namespace with its plan settings as
// API::Entities::Namespace renders it.
type NamespaceOutput struct {
	toolutil.HintableOutput
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	FullPath  string `json:"full_path"`
	ParentID  *int64 `json:"parent_id,omitempty"`
	WebURL    string `json:"web_url,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
	// MembersCountWithDescendants, ProjectsCount and RootRepositorySize are
	// sent for a group, the first to whoever may administer its members and
	// the other two to an administrator, which this route's caller is.
	MembersCountWithDescendants *int64 `json:"members_count_with_descendants,omitempty"`
	ProjectsCount               *int64 `json:"projects_count,omitempty"`
	RootRepositorySize          *int64 `json:"root_repository_size,omitempty"`
	Plan                        string `json:"plan,omitempty"`
	// GitLab saves the four limits on any instance and answers with them on
	// GitLab.com alone (update_subscription_limit in ee/app/policies/ee).
	SharedRunnersMinutesLimit        *int64  `json:"shared_runners_minutes_limit" build:"gitlab.com"`
	ExtraSharedRunnersMinutesLimit   *int64  `json:"extra_shared_runners_minutes_limit" build:"gitlab.com"`
	AdditionalPurchasedStorageSize   *int64  `json:"additional_purchased_storage_size" build:"gitlab.com"`
	AdditionalPurchasedStorageEndsOn *string `json:"additional_purchased_storage_ends_on" build:"gitlab.com"`
	BillableMembersCount             *int64  `json:"billable_members_count,omitempty"`
	SeatsInUse                       *int64  `json:"seats_in_use,omitempty"`
	MaxSeatsUsed                     *int64  `json:"max_seats_used,omitempty"`
	MaxSeatsUsedChangedAt            *string `json:"max_seats_used_changed_at,omitempty"`
	EndDate                          *string `json:"end_date,omitempty"`
	Trial                            *bool   `json:"trial,omitempty"`
	TrialEndsOn                      *string `json:"trial_ends_on,omitempty"`
	// CIMinutesUsage is sent for a top-level namespace to a caller who may
	// read its compute minutes.
	CIMinutesUsage *toolutil.CIMinutesUsageOutput `json:"ci_minutes_usage,omitempty"`
}

// SubscriptionGet reads a namespace's subscription, through GET
// /namespaces/:id/gitlab_subscription.
func SubscriptionGet(ctx context.Context, client *gitlabclient.Client, input SubscriptionGetInput) (SubscriptionOutput, error) {
	if err := requireNamespace(ctx, opSubscriptionGet, input.NamespaceID); err != nil {
		return SubscriptionOutput{}, err
	}
	var out SubscriptionOutput
	err := send(ctx, client, opSubscriptionGet, http.MethodGet, fmt.Sprintf(subscriptionPath, toolutil.EscapePathSegment(input.NamespaceID.String())), nil, &out)
	return out, err
}

// SubscriptionCreate creates a namespace's subscription, through POST
// /namespaces/:id/gitlab_subscription.
func SubscriptionCreate(ctx context.Context, client *gitlabclient.Client, input SubscriptionCreateInput) (SubscriptionOutput, error) {
	if err := requireNamespace(ctx, opSubscriptionCreate, input.NamespaceID); err != nil {
		return SubscriptionOutput{}, err
	}
	if err := requireStrings(opSubscriptionCreate, [2]string{"start_date", input.StartDate}); err != nil {
		return SubscriptionOutput{}, err
	}
	if err := checkDates(append(input.dates(""), dateField{name: "start_date", value: &input.StartDate})...); err != nil {
		return SubscriptionOutput{}, err
	}
	var out SubscriptionOutput
	err := send(ctx, client, opSubscriptionCreate, http.MethodPost, fmt.Sprintf(subscriptionPath, toolutil.EscapePathSegment(input.NamespaceID.String())),
		subscriptionBody{StartDate: &input.StartDate, SubscriptionAttributes: input.SubscriptionAttributes}, &out)
	return out, err
}

// SubscriptionUpdate changes a namespace's subscription, through PUT
// /namespaces/:id/gitlab_subscription.
func SubscriptionUpdate(ctx context.Context, client *gitlabclient.Client, input SubscriptionUpdateInput) (SubscriptionOutput, error) {
	if err := requireNamespace(ctx, opSubscriptionUpdate, input.NamespaceID); err != nil {
		return SubscriptionOutput{}, err
	}
	if err := checkDates(append(input.dates(""), dateField{name: "start_date", value: input.StartDate})...); err != nil {
		return SubscriptionOutput{}, err
	}
	var out SubscriptionOutput
	err := send(ctx, client, opSubscriptionUpdate, http.MethodPut, fmt.Sprintf(subscriptionPath, toolutil.EscapePathSegment(input.NamespaceID.String())),
		subscriptionBody{StartDate: input.StartDate, SubscriptionAttributes: input.SubscriptionAttributes}, &out)
	return out, err
}

// NamespaceUpdate changes a namespace's plan settings, and its subscription
// with them, through PUT /namespaces/:id.
func NamespaceUpdate(ctx context.Context, client *gitlabclient.Client, input NamespaceUpdateInput) (NamespaceOutput, error) {
	if err := requireNamespace(ctx, opNamespaceUpdate, input.NamespaceID); err != nil {
		return NamespaceOutput{}, err
	}
	dates := []dateField{{name: "additional_purchased_storage_ends_on", value: input.AdditionalPurchasedStorageEndsOn}}
	if subscription := input.GitLabSubscriptionAttributes; subscription != nil {
		dates = append(dates, subscription.dates(paramSubscriptionAttributes+".")...)
		dates = append(dates, dateField{name: paramSubscriptionAttributes + ".start_date", value: subscription.StartDate})
	}
	if err := checkDates(dates...); err != nil {
		return NamespaceOutput{}, err
	}
	body := namespaceBody{
		SharedRunnersMinutesLimit:        input.SharedRunnersMinutesLimit,
		ExtraSharedRunnersMinutesLimit:   input.ExtraSharedRunnersMinutesLimit,
		AdditionalPurchasedStorageSize:   input.AdditionalPurchasedStorageSize,
		AdditionalPurchasedStorageEndsOn: input.AdditionalPurchasedStorageEndsOn,
		GitLabSubscriptionAttributes:     input.GitLabSubscriptionAttributes,
	}
	var out NamespaceOutput
	err := send(ctx, client, opNamespaceUpdate, http.MethodPut, fmt.Sprintf(namespacePath, toolutil.EscapePathSegment(input.NamespaceID.String())), body, &out)
	return out, err
}
