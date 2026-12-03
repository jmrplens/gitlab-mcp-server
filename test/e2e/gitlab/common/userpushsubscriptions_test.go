// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// userpushsubscriptions_test.go covers the mobile push subscriptions of the
// run user. GitLab serves both routes only while the
// mobile_push_registration_api feature flag is on, and ships it off, so the
// scenario first asserts the refusal the flag answers with, then pins it on
// for its run, registers a device token of its own, registers it again,
// which refreshes it, and unregisters it, after which a second unregister is
// refused as a token no subscription holds.

package common

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/users"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// mobilePushRegistrationFlag is the feature flag behind the push
// subscription routes (lib/api/mobile_push_subscriptions.rb).
const mobilePushRegistrationFlag = "mobile_push_registration_api"

// TestUserPushSubscriptions_RegisterRefreshAndUnregister runs a device
// token's registration on every surface with the flag on.
func TestUserPushSubscriptions_RegisterRefreshAndUnregister(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	if !fixture.ReadFeature(e, mobilePushRegistrationFlag).On() {
		harness.ExpectToolError(e.On(harness.AllSurfaces()[0]), actionUserPushSubscriptionRegister,
			map[string]any{"device_token": newDeviceToken(e)}, mobilePushRegistrationFlag)
	}
	fixture.PinFeature(e, mobilePushRegistrationFlag, true)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		token := map[string]any{"device_token": newDeviceToken(e)}
		// The subscription is removed when the test ends if a step below
		// ends it before the scenario's own unregister. The cleanup is
		// registered after the flag is pinned, so it runs while the flag is
		// still on, and it does nothing once that unregister has run, whose
		// second call the scenario expects to be refused.
		unregistered := false
		e.Defer("the run user's push subscription for "+string(surface), func(ctx context.Context) error {
			if unregistered {
				return nil
			}
			_, err := harness.Undo[users.PushSubscriptionUnregisterOutput](ctx, s, actionUserPushSubscriptionUnregister, token)
			return err
		})

		registered := harness.Do[users.PushSubscriptionOutput](s, actionUserPushSubscriptionRegister, withParams(token, map[string]any{
			"platform": "ios", "apns_environment": "sandbox", "device_name": "e2e " + string(surface), "payload_mode": "id_only",
		}))
		if registered.ID == 0 || registered.CreatedAt == "" {
			e.T.Fatalf("push_subscription_register answered %+v, want a subscription", registered)
		}
		refreshed := harness.Do[users.PushSubscriptionOutput](s, actionUserPushSubscriptionRegister, withParams(token, map[string]any{"apns_environment": "sandbox"}))
		if refreshed.ID != registered.ID {
			e.T.Errorf("registering the token again answered subscription %d, want the same %d refreshed", refreshed.ID, registered.ID)
		}

		harness.DoVoid(s, actionUserPushSubscriptionUnregister, token)
		unregistered = true
		harness.ExpectToolError(s, actionUserPushSubscriptionUnregister, token, "no subscription holds this device token")
	})
}

// newDeviceToken returns a random 64-character hexadecimal APNs device token,
// so no two runs or surfaces share one.
func newDeviceToken(e *harness.Env) string {
	e.T.Helper()
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		e.T.Fatalf("drawing a device token: %v", err)
	}
	return hex.EncodeToString(raw)
}
