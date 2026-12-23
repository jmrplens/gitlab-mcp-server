// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// admin_governance_test.go covers the admin actions of governance and
// offline transfer (issue 1952) and the credit card validation of licensing
// and billing (issue 1950) that any instance serves, once per surface: the
// instance SSH certificate authorities, the token information API, a system
// hook's keys and delivery logging, the topic merge, the Service Ping increments, the
// offline transfer export list and a user's card validation.
//
// The SSH certificates and the offline exports sit behind a feature flag the
// scenarios pin, and the exports behind an application setting as well, so
// those hold the instance-global lock and run alone, and put both back.

package common

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/admintokens"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/billingadmin"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/bulkimports"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/instancesshcerts"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/systemhooks"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/topics"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/usagedata"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The flags and the setting the governance scenarios turn on, and the
// Service Ping events they count: GitLab counts the first through its merge
// request widget counter and records a unique user of any event.
const (
	flagInstanceSSHCertificates = "instance_ssh_certificates"
	flagOfflineTransferExports  = "offline_transfer_exports"
	settingOfflineExports       = "offline_transfer_exports_enabled"
	flagOfflineTransferImports  = "offline_transfer_imports"
	settingOfflineImports       = "offline_transfer_imports_enabled"
	eventWidgetCounter          = "i_code_review_merge_request_widget_terraform_count_view"
	eventUniqueUser             = "i_quickactions_page"
)

// TestAdminSSHCertificates_Lifecycle turns the instance SSH certificates on,
// and on every surface adds a certificate authority, finds it in the list
// and deletes it.
func TestAdminSSHCertificates_Lifecycle(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal), harness.Serial())
	fixture.PinFeature(e, flagInstanceSSHCertificates, true)
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		key, err := fixture.SSHPublicKey()
		if err != nil {
			e.T.Fatalf("generating a certificate authority key: %v", err)
		}
		created := harness.Do[instancesshcerts.Output](s, actionAdminSSHCertCreate, map[string]any{"title": e.Name("ca"), "key": key})
		if created.ID == 0 || created.Fingerprint == "" {
			e.T.Fatalf("%s answered %+v, want a certificate with an ID and a fingerprint", actionAdminSSHCertCreate, created)
		}
		e.Defer("instance SSH certificate", func(ctx context.Context) error {
			_, undoErr := harness.Undo[any](ctx, s, actionAdminSSHCertDelete, map[string]any{"id": created.ID})
			if undoErr != nil && !harness.RefusedByGitLab(undoErr) {
				return undoErr
			}
			return nil
		})

		listed := harness.Do[instancesshcerts.ListOutput](s, actionAdminSSHCertList, map[string]any{"per_page": 100})
		if !slices.ContainsFunc(listed.Certificates, func(c instancesshcerts.Output) bool { return c.ID == created.ID }) {
			e.T.Errorf("%s answered %d certificate(s) without %d", actionAdminSSHCertList, len(listed.Certificates), created.ID)
		}
		harness.DoVoid(s, actionAdminSSHCertDelete, map[string]any{"id": created.ID})
	})
}

// TestAdminToken_IdentifyAndRevoke mints a token for a fixture user on every
// surface, identifies it, revokes it, and identifies it again as revoked.
// The token is minted directly rather than through fixture.NewToken, whose
// cleanup would revoke it a second time: the revocation under test is the
// cleanup, and the user's own deletion takes any token a failure leaves.
func TestAdminToken_IdentifyAndRevoke(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	user := fixture.NewUser(e, "adm-token")
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		name := e.Name("tok")
		expiry := gl.ISOTime(time.Now().AddDate(0, 0, 7))
		token, _, err := e.Client().GL().Users.CreatePersonalAccessToken(user.ID, &gl.CreatePersonalAccessTokenOptions{
			Name: &name, Scopes: &[]string{"read_api"}, ExpiresAt: &expiry,
		}, gl.WithContext(e.Ctx))
		if err != nil || token.Token == "" {
			e.T.Fatalf("minting a token for user %d: %v", user.ID, err)
		}
		named := map[string]any{"token": token.Token}
		identified := harness.Do[admintokens.Output](s, actionAdminTokenIdentify, named)
		if identified.ID != token.ID || identified.UserID != user.ID || identified.Name != name {
			e.T.Errorf("%s answered %+v, want token %d of user %d", actionAdminTokenIdentify, identified, token.ID, user.ID)
		}
		harness.DoVoid(s, actionAdminTokenRevoke, named)
		after, err := harness.Try[admintokens.Output](s, actionAdminTokenIdentify, named)
		switch {
		case err != nil && (!harness.RefusedByGitLab(err) || strings.Contains(err.Error(), harness.FailureForbidden.String())):
			e.T.Errorf("%s of the revoked token failed with %s, want GitLab's not-found answer or the token marked revoked", actionAdminTokenIdentify, firstLine(err.Error()))
		case err != nil:
			e.T.Logf("%s of the revoked token: %s", actionAdminTokenIdentify, firstLine(err.Error()))
		case after.Revoked == nil || !*after.Revoked:
			e.T.Errorf("%s answered %+v after the revocation, want the token revoked", actionAdminTokenIdentify, after)
		}
	})
}

// TestAdminSystemHook_CustomHeaders adds a system hook, and on every surface
// sets a custom header on it, finds the header's name on the hook and
// deletes it.
func TestAdminSystemHook_CustomHeaders(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		added := harness.Do[systemhooks.AddOutput](s, actionAdminSystemHookAdd, map[string]any{
			"url": "https://e2e-test.example.com/headers", "name": e.Name("hook"),
		})
		if added.Hook.ID == 0 {
			e.T.Fatalf("%s answered %+v, want a hook with an ID", actionAdminSystemHookAdd, added.Hook)
		}
		adminDeferDelete(e, s, "system hook", actionAdminSystemHookDelete, map[string]any{"id": added.Hook.ID})

		header := map[string]any{"id": added.Hook.ID, "key": "X-E2e-Token"}
		harness.DoVoid(s, actionAdminSystemHookSetHeader, withParams(header, map[string]any{"value": "e2e-secret"}))
		read := harness.Do[systemhooks.GetOutput](s, actionAdminSystemHookGet, map[string]any{"id": added.Hook.ID})
		if !slices.ContainsFunc(read.Hook.CustomHeaders, func(h systemhooks.HookCustomHeader) bool { return h.Key == "X-E2e-Token" }) {
			e.T.Errorf("the hook does not carry the custom header after the set: %+v", read.Hook.CustomHeaders)
		}
		// From 19.7 a hook says which of its deliveries GitLab records.
		if e.GitLabAtLeast(19, 7) && (read.Hook.LogSuccessfulDeliveries == nil || read.Hook.LogFailedDeliveries == nil) {
			e.T.Errorf("%s answered no delivery logging on a 19.7 instance: %+v", actionAdminSystemHookGet, read.Hook.HookDeliveryLogging)
		}
		harness.DoVoid(s, actionAdminSystemHookDelHeader, header)
		harness.DoVoid(s, actionAdminSystemHookDelete, map[string]any{"id": added.Hook.ID})
	})
}

// TestAdminSystemHook_KeysAndLoggingOnTheHook adds a system hook whole on
// every surface, its URL variable, custom header and delivery logging in the
// one call, and then moves it to another address the way the edit's fields
// say: a URL without placeholders, the new one with its variable, and the
// headers last, since GitLab clears both when the address changes.
func TestAdminSystemHook_KeysAndLoggingOnTheHook(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		header := []map[string]any{{"key": "X-E2e-Token", "value": "e2e-secret"}}
		variable := []map[string]any{{"key": "tenant", "value": "e2e-tenant"}}
		added := harness.Do[systemhooks.AddOutput](s, actionAdminSystemHookAdd, map[string]any{
			"url": "https://e2e-test.example.com/{tenant}/hook", "name": e.Name("hook"),
			"custom_headers": header, "url_variables": variable,
			"log_successful_deliveries": true, "log_failed_deliveries": false,
		})
		if added.Hook.ID == 0 {
			e.T.Fatalf("%s answered %+v, want a hook with an ID", actionAdminSystemHookAdd, added.Hook)
		}
		hook := map[string]any{"id": added.Hook.ID}
		adminDeferDelete(e, s, "system hook", actionAdminSystemHookDelete, hook)
		assertSystemHookKeys(e, "the add", added.Hook, true, true)
		assertSystemHookLogging(e, "the add", added.Hook, true, false)

		edit := func(params map[string]any) systemhooks.HookItem {
			return harness.Do[systemhooks.EditOutput](s, actionAdminSystemHookEdit, withParams(hook, params)).Hook
		}
		if e.GitLabAtLeast(19, 7) {
			// An instance before 19.7 drops both flags and answers the empty
			// edit that is left with a 400.
			logged := edit(map[string]any{"log_successful_deliveries": false, "log_failed_deliveries": true})
			assertSystemHookKeys(e, "an edit of the logging alone", logged, true, true)
			assertSystemHookLogging(e, "an edit of the logging alone", logged, false, true)
		}

		moved := edit(map[string]any{"url": "https://e2e-test.example.com/moved", "confirm": true})
		assertSystemHookKeys(e, "an edit to another address", moved, false, false)
		templated := edit(map[string]any{"url": "https://e2e-test.example.com/{tenant}/moved", "url_variables": variable, "confirm": true})
		assertSystemHookKeys(e, "an edit to a templated address", templated, false, true)
		restored := edit(map[string]any{"custom_headers": header})
		assertSystemHookKeys(e, "an edit of the headers", restored, true, true)

		harness.DoVoid(s, actionAdminSystemHookDelete, hook)
	})
}

// assertSystemHookKeys holds the hook a call answered to carrying, or not, the
// custom header and the URL variable the scenario sends.
func assertSystemHookKeys(e *harness.Env, after string, hook systemhooks.HookItem, wantHeader, wantVariable bool) {
	e.T.Helper()
	header := slices.ContainsFunc(hook.CustomHeaders, func(h systemhooks.HookCustomHeader) bool { return h.Key == "X-E2e-Token" })
	if variable := systemHookHasVariable(hook, "tenant"); header != wantHeader || variable != wantVariable {
		e.T.Errorf("after %s the hook has headers %+v and variables %+v, want the header %t and the variable %t",
			after, hook.CustomHeaders, hook.URLVariables, wantHeader, wantVariable)
	}
}

// assertSystemHookLogging holds the hook a call answered to the deliveries it
// records, which GitLab says from 19.7.
func assertSystemHookLogging(e *harness.Env, after string, hook systemhooks.HookItem, wantSuccessful, wantFailed bool) {
	e.T.Helper()
	if !e.GitLabAtLeast(19, 7) {
		return
	}
	successful, failed := hook.LogSuccessfulDeliveries, hook.LogFailedDeliveries
	if successful == nil || failed == nil || *successful != wantSuccessful || *failed != wantFailed {
		e.T.Errorf("after %s the hook answered delivery logging %+v, want successful %t and failed %t", after, hook.HookDeliveryLogging, wantSuccessful, wantFailed)
	}
}

// TestAdminTopics_Merge creates two topics on every surface, merges the first
// into the second, and holds the read of the merged one to GitLab's 404.
func TestAdminTopics_Merge(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		topicIDs := make([]int64, 2)
		for i := range topicIDs {
			name := e.Name(fmt.Sprintf("merge%d", i))
			created := harness.Do[topics.CreateOutput](s, actionAdminTopicCreate, map[string]any{"name": name, "title": "E2E " + name})
			topicIDs[i] = created.Topic.ID
			adminDeferDelete(e, s, "topic "+name, actionAdminTopicDelete, map[string]any{"topic_id": created.Topic.ID})
		}
		merged := harness.Do[topics.MergeOutput](s, actionAdminTopicMerge, map[string]any{"source_topic_id": topicIDs[0], "target_topic_id": topicIDs[1]})
		if merged.Topic.ID != topicIDs[1] {
			e.T.Errorf("%s answered topic %d, want the target %d", actionAdminTopicMerge, merged.Topic.ID, topicIDs[1])
		}
		harness.Refused(s, actionAdminTopicGet, map[string]any{"topic_id": topicIDs[0]}, harness.FailureNotFound)
	})
}

// TestAdminUsageData_Increments counts a Service Ping event and records the
// caller as a unique user of another, on every surface.
func TestAdminUsageData_Increments(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		counted := harness.Do[usagedata.IncrementOutput](s, actionAdminUsageIncrement, map[string]any{"event": eventWidgetCounter})
		if counted.Event != eventWidgetCounter || counted.Status == "" {
			e.T.Errorf("%s answered %+v", actionAdminUsageIncrement, counted)
		}
		unique := harness.Do[usagedata.IncrementOutput](s, actionAdminUsageIncrementUnique, map[string]any{"event": eventUniqueUser})
		if unique.Event != eventUniqueUser || unique.Status == "" {
			e.T.Errorf("%s answered %+v", actionAdminUsageIncrementUnique, unique)
		}
	})
}

// TestAdminOfflineExports_List turns the offline transfer exports on, flag
// and setting, and lists the caller's exports on every surface. Starting one
// needs an object storage bucket, so it and the reads of one are exempted.
//
// The setting is written before the flag on purpose. Each Puma process keeps
// the application settings for application_settings_cache_seconds (60 s by
// default), and the list answers 404 while the process it reaches still holds
// the setting off (lib/api/offline_transfers.rb:104), so the flag's wait for
// its own cache, about 61 s from the flag write, covers the setting's too.
func TestAdminOfflineExports_List(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal), harness.Serial())
	pinOfflineSetting(e, settingOfflineExports)
	fixture.PinFeature(e, flagOfflineTransferExports, true)
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		listed := harness.Do[bulkimports.OfflineExportListOutput](s, actionAdminOfflineExportList, map[string]any{"sort": "asc"})
		e.T.Logf("%s answered %d export(s)", actionAdminOfflineExportList, len(listed.Exports))
		if e.GitLabAtLeast(19, 7) {
			// No instance here can start an export, so the cancel is held to
			// its refusal of an ID no export has.
			harness.Refused(s, actionAdminOfflineExportCancel, map[string]any{"id": 2147483000}, harness.FailureNotFound)
		}
	})
}

// TestAdminOfflineImports_List turns the offline transfer imports on, flag
// and setting, and lists the caller's imports on every surface, which GitLab
// 19.7 added. The setting goes first for the reason
// [TestAdminOfflineExports_List] gives.
func TestAdminOfflineImports_List(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.GitLabAtLeast(19, 7)), harness.Locks(harness.LockInstanceGlobal), harness.Serial())
	pinOfflineSetting(e, settingOfflineImports)
	fixture.PinFeature(e, flagOfflineTransferImports, true)
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		listed := harness.Do[bulkimports.OfflineImportListOutput](e.On(surface), actionAdminOfflineImportList, map[string]any{"sort": "asc", "status": "finished"})
		e.T.Logf("%s answered %d import(s)", actionAdminOfflineImportList, len(listed.Imports))
	})
}

// pinOfflineSetting turns an offline transfer setting on for the rest of the
// test and registers putting back what it found. client-go's settings types
// do not model the two settings, so they are read and written through
// NewRequest.
func pinOfflineSetting(e *harness.Env, setting string) {
	e.T.Helper()
	client := e.Client()
	read, err := client.GL().NewRequest(http.MethodGet, "application/settings", nil, []gl.RequestOptionFunc{gl.WithContext(e.Ctx)})
	if err != nil {
		e.T.Fatalf("building the settings read: %v", err)
	}
	var before map[string]any
	if _, err = client.GL().Do(read, &before); err != nil {
		e.T.Fatalf("reading the application settings: %v", err)
	}
	was, _ := before[setting].(bool)
	write := func(ctx context.Context, value bool) error {
		req, buildErr := client.GL().NewRequest(http.MethodPut, "application/settings", map[string]any{setting: value}, []gl.RequestOptionFunc{gl.WithContext(ctx)})
		if buildErr != nil {
			return buildErr
		}
		_, doErr := client.GL().Do(req, nil)
		return doErr
	}
	e.Defer("setting "+setting, func(ctx context.Context) error { return write(ctx, was) })
	if err = write(e.Ctx, true); err != nil {
		e.T.Fatalf("turning %s on: %v", setting, err)
	}
}

// TestAdminCreditCardValidation_RecordsTheValidation records a card
// validation for a fixture user on every surface and holds the answer to the
// user and the moment, which is all GitLab returns of it.
func TestAdminCreditCardValidation_RecordsTheValidation(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	user := fixture.NewUser(e, "adm-card")
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		recorded := harness.Do[billingadmin.CreditCardOutput](s, actionAdminCreditCardValidation, map[string]any{
			"user_id":                      strconv.FormatInt(user.ID, 10),
			"credit_card_validated_at":     "2026-12-04T10:00:00Z",
			"credit_card_expiration_month": 12,
			"credit_card_expiration_year":  2030,
			"credit_card_holder_name":      "E2E Holder",
			"credit_card_mask_number":      "4242",
			"credit_card_type":             "visa",
		})
		if recorded.UserID != user.ID || recorded.CreditCardValidatedAt == "" {
			e.T.Errorf("%s answered %+v, want user %d with the validation time", actionAdminCreditCardValidation, recorded, user.ID)
		}
	})
}
