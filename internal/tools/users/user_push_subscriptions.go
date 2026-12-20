// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package users

import (
	"context"
	"net/http"
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The mobile push subscription routes (lib/api/mobile_push_subscriptions.rb,
// GitLab 19.3), which register and unregister an Apple device for push
// notifications of the caller's to-do items. GitLab serves both only while
// the mobile_push_registration_api feature flag is on, which it ships off,
// and answers 404 otherwise. client-go has no method for either.
const (
	pushSubscriptionsPath       = "user/push_subscriptions"
	opPushSubscriptionRegister  = "user_push_subscription_register"
	opPushSubscriptionUnregistr = "user_push_subscription_unregister"
	pushSubscriptionFlagHint    = "GitLab serves the push subscription routes only while the mobile_push_registration_api feature flag is on, and it ships off; an administrator turns it on"
)

// PushSubscriptionRegisterInput holds every param POST
// /user/push_subscriptions declares at the release the record was taken
// from. Each optional field is left out unless given, so re-registering a
// token keeps the attributes it does not send.
type PushSubscriptionRegisterInput struct {
	DeviceToken     string `json:"device_token"               jsonschema:"The hexadecimal APNs device token,required" secret:"true"`
	Platform        string `json:"platform,omitempty"         jsonschema:"The device platform: ios or macos. A new registration defaults to ios"`
	APNSEnvironment string `json:"apns_environment,omitempty" jsonschema:"The APNs environment the token was issued for: production (the default) or sandbox"`
	BundleID        string `json:"bundle_id,omitempty"        jsonschema:"The application bundle identifier"`
	DeviceName      string `json:"device_name,omitempty"      jsonschema:"A human-readable device name"`
	AppVersion      string `json:"app_version,omitempty"      jsonschema:"The installed application version"`
	Locale          string `json:"locale,omitempty"           jsonschema:"The device locale, such as en-US"`
	PayloadMode     string `json:"payload_mode,omitempty"     jsonschema:"full sends the notification content in the push payload, id_only sends only record identifiers. A new registration defaults to full"`
	ContentKey      string `json:"content_key,omitempty"      jsonschema:"A base64-encoded 32-byte key the device generated. With it GitLab sends the notification content encrypted with AES-256-GCM and a generic alert. Send it only when the answer reports content_key as missing. GitLab 19.7 and later" secret:"true"`
}

// PushSubscriptionUnregisterInput names the device token to unregister.
type PushSubscriptionUnregisterInput struct {
	DeviceToken string `json:"device_token" jsonschema:"The hexadecimal APNs device token to unregister,required" secret:"true"`
}

// pushSubscriptionRegisterBody is the JSON body of the register.
type pushSubscriptionRegisterBody struct {
	DeviceToken     string `json:"device_token"`
	Platform        string `json:"platform,omitempty"`
	APNSEnvironment string `json:"apns_environment,omitempty"`
	BundleID        string `json:"bundle_id,omitempty"`
	DeviceName      string `json:"device_name,omitempty"`
	AppVersion      string `json:"app_version,omitempty"`
	Locale          string `json:"locale,omitempty"`
	PayloadMode     string `json:"payload_mode,omitempty"`
	ContentKey      string `json:"content_key,omitempty"`
}

// pushSubscriptionUnregisterBody carries the token in the DELETE's body,
// where GitLab reads it so the token stays out of the access logs.
type pushSubscriptionUnregisterBody struct {
	DeviceToken string `json:"device_token"`
}

// PushSubscriptionOutput is a registered push subscription,
// API::Entities::MobilePushSubscription. ContentKey says whether GitLab holds
// a usable encryption key for the device, present or missing, never the key;
// GitLab sends it from 19.7.
type PushSubscriptionOutput struct {
	toolutil.HintableOutput
	ID         int64  `json:"id"`
	CreatedAt  string `json:"created_at,omitempty"`
	ContentKey string `json:"content_key,omitempty"`
}

// PushSubscriptionUnregisterOutput is the result of an unregister, which
// GitLab answers 204 with no body.
type PushSubscriptionUnregisterOutput struct {
	toolutil.HintableOutput
	Unregistered bool `json:"unregistered"`
}

// PushSubscriptionRegister registers a device for push notifications (POST
// /user/push_subscriptions). Registering a token again refreshes it, and a
// token another user registered moves to the caller.
func PushSubscriptionRegister(ctx context.Context, client *gitlabclient.Client, input PushSubscriptionRegisterInput) (PushSubscriptionOutput, error) {
	if err := ctx.Err(); err != nil {
		return PushSubscriptionOutput{}, err
	}
	if strings.TrimSpace(input.DeviceToken) == "" {
		return PushSubscriptionOutput{}, toolutil.WrapErrWithMessage(opPushSubscriptionRegister, toolutil.ErrFieldRequired("device_token"))
	}
	var out PushSubscriptionOutput
	if _, err := accountPost(ctx, client, pushSubscriptionsPath, pushSubscriptionRegisterBody(input), &out); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return PushSubscriptionOutput{}, toolutil.WrapErrWithHint(opPushSubscriptionRegister, err, pushSubscriptionFlagHint)
		}
		return PushSubscriptionOutput{}, toolutil.WrapErrWithStatusHint(opPushSubscriptionRegister, err, http.StatusBadRequest,
			"device_token must be the hexadecimal APNs token, platform ios or macos, apns_environment production or sandbox, payload_mode full or id_only, content_key 32 bytes encoded in base64, and an account registers at most 20 devices")
	}
	return out, nil
}

// PushSubscriptionUnregister unregisters a device token from push
// notifications (DELETE /user/push_subscriptions), removing every
// subscription of the token, another user's included.
func PushSubscriptionUnregister(ctx context.Context, client *gitlabclient.Client, input PushSubscriptionUnregisterInput) (PushSubscriptionUnregisterOutput, error) {
	if err := ctx.Err(); err != nil {
		return PushSubscriptionUnregisterOutput{}, err
	}
	if strings.TrimSpace(input.DeviceToken) == "" {
		return PushSubscriptionUnregisterOutput{}, toolutil.WrapErrWithMessage(opPushSubscriptionUnregistr, toolutil.ErrFieldRequired("device_token"))
	}
	body := pushSubscriptionUnregisterBody(input)
	if _, err := accountDelete(ctx, client, pushSubscriptionsPath, body, nil); err != nil {
		return PushSubscriptionUnregisterOutput{}, toolutil.WrapErrWithStatusHint(opPushSubscriptionUnregistr, err, http.StatusNotFound,
			"no subscription holds this device token, or "+pushSubscriptionFlagHint)
	}
	return PushSubscriptionUnregisterOutput{Unregistered: true}, nil
}

// FormatPushSubscriptionMarkdownString renders a registered subscription.
func FormatPushSubscriptionMarkdownString(o PushSubscriptionOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Push Subscription Registered")
	card.Int("ID", o.ID)
	card.Time("Created", o.CreatedAt)
	card.Field("Content key", o.ContentKey)
	card.End(toolutil.HintAction(actionUserPushUnregister, "unregister the device when it signs out"))
	return b.String()
}

// FormatPushSubscriptionUnregisterMarkdownString renders an unregister.
func FormatPushSubscriptionUnregisterMarkdownString(o PushSubscriptionUnregisterOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Push Subscription Unregistered")
	card.Bool("Unregistered", o.Unregistered)
	card.End()
	return b.String()
}
