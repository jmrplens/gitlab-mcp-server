// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// feature_test.go drives the wait a flag change costs its next reader, which
// is the half of the feature fixture that needs no GitLab.

package fixture

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// shortFlagCache makes a pinned flag settle in a few milliseconds for one
// test, restoring GitLab's minute afterwards.
func shortFlagCache(t *testing.T) {
	t.Helper()
	saved := flagCacheLifetime
	flagCacheLifetime = 5 * time.Millisecond
	t.Cleanup(func() { flagCacheLifetime = saved })
}

// TestFeatureState_Gates_SayWhetherItIsOnAndWhetherItCanBePutBack checks the
// two readings of a flag's state: on only when a listed flag's boolean gate is
// true, and restorable unless a listed flag is gated some other way.
func TestFeatureState_Gates_SayWhetherItIsOnAndWhetherItCanBePutBack(t *testing.T) {
	cases := []struct {
		name           string
		state          FeatureState
		on, restorable bool
	}{
		{name: "unlisted", state: FeatureState{}, restorable: true},
		{name: "boolean on", state: FeatureState{Listed: true, Boolean: true, Value: true}, on: true, restorable: true},
		{name: "boolean off", state: FeatureState{Listed: true, Boolean: true}, restorable: true},
		{name: "percentage", state: FeatureState{Listed: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.state.On(); got != tc.on {
				t.Errorf("On() = %t, want %t", got, tc.on)
			}
			if got := tc.state.Restorable(); got != tc.restorable {
				t.Errorf("Restorable() = %t, want %t", got, tc.restorable)
			}
		})
	}
}

// TestReadFeature_Listed_ReadsTheBooleanGateOfTheNamedFlag checks the reader
// over a listing that holds the flag beside others, one gated by percentage.
func TestReadFeature_Listed_ReadsTheBooleanGateOfTheNamedFlag(t *testing.T) {
	stub, e := detachedStub(t)
	stub.answers(http.MethodGet, "/api/v4/features", stubOK([]any{
		nil,
		map[string]any{"name": "other", "state": "on", "gates": []any{map[string]any{"key": "boolean", "value": false}}},
		map[string]any{"name": "e2e_read_flag", "state": "on", "gates": []any{
			map[string]any{"key": "percentage_of_time", "value": 50},
			map[string]any{"key": "boolean", "value": true},
		}},
	}))

	got := ReadFeature(e, "e2e_read_flag")

	if want := (FeatureState{Listed: true, Boolean: true, Value: true}); got != want {
		t.Errorf("ReadFeature() = %+v, want %+v", got, want)
	}
	if unlisted := ReadFeature(e, "absent"); unlisted != (FeatureState{}) {
		t.Errorf("ReadFeature() of an unlisted flag = %+v, want the zero state", unlisted)
	}
}

// TestFeatureDefined_Definitions_FindsOnlyTheNamedOne checks that the reader
// answers by the definitions listing, skipping a null entry.
func TestFeatureDefined_Definitions_FindsOnlyTheNamedOne(t *testing.T) {
	stub, e := detachedStub(t)
	stub.answers(http.MethodGet, "/api/v4/features/definitions", stubOK([]any{nil, map[string]any{"name": "defined_flag"}}))

	if !FeatureDefined(e, "defined_flag") {
		t.Error("FeatureDefined(defined_flag) = false, want true")
	}
	if FeatureDefined(e, "undefined_flag") {
		t.Error("FeatureDefined(undefined_flag) = true, want false")
	}
}

// TestPinFeature_Pinned_SetsTheValueAndPutsTheFormerStateBack checks the pin
// over the two states it can restore: an unlisted flag is deleted afterwards,
// and a listed boolean flag is set back to the value it had.
func TestPinFeature_Pinned_SetsTheValueAndPutsTheFormerStateBack(t *testing.T) {
	cases := []struct {
		name     string
		listed   []any
		restored string
		want     FeatureState
	}{
		{name: "unlisted", listed: []any{}, restored: http.MethodDelete},
		{
			name: "listed off", restored: http.MethodPost,
			listed: []any{map[string]any{"name": "e2e_pin_listed_off", "gates": []any{map[string]any{"key": "boolean", "value": false}}}},
			want:   FeatureState{Listed: true, Boolean: true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shortFlagCache(t)
			flag := "e2e_pin_" + strings.ReplaceAll(tc.name, " ", "_")
			var stub *stubGitLab
			// The pin runs in a subtest of its own so its cleanup, which is
			// what puts the flag back, has run by the time it returns.
			t.Run("pin", func(t *testing.T) {
				var e *harness.Env
				stub, e = detachedStub(t)
				stub.answers(http.MethodGet, "/api/v4/features", stubOK(tc.listed))
				stub.answers(http.MethodPost, "/api/v4/features/"+flag, stubCreated(map[string]any{"name": flag}))
				// Only the restore the case expects is scripted, so the other
				// one would fail the test at the stub.
				if tc.restored == http.MethodDelete {
					stub.answers(http.MethodDelete, "/api/v4/features/"+flag, stubNoContent())
				}

				if before := PinFeature(e, flag, true); before != tc.want {
					t.Errorf("PinFeature() = %+v, want the state before %+v", before, tc.want)
				}
				requireSent(t, stub, "GET /api/v4/features", "POST /api/v4/features/"+flag)
				if value := stub.recordedRequests()[1].Body["value"]; value != true {
					t.Errorf("the flag was set to %v, want true", value)
				}
			})
			restored := stub.recordedRequests()
			if len(restored) != 3 || restored[2].Method != tc.restored {
				t.Fatalf("the cleanup sent %v, want a %s of the flag after the pin", restored, tc.restored)
			}
			if tc.restored == http.MethodPost && restored[2].Body["value"] != false {
				t.Errorf("the flag was put back to %v, want false", restored[2].Body["value"])
			}
		})
	}
}

// TestAwaitFlagSettled_WaitsOutTheProcessCacheAfterAChange checks the three
// answers: a flag this process never changed is settled at once, a change is
// waited out for the lifetime given, measured from the change and not from the
// call, and a context that ends first ends the wait with its error, naming the
// flag.
func TestAwaitFlagSettled_WaitsOutTheProcessCacheAfterAChange(t *testing.T) {
	forget := func(name string) {
		flagChanges.Lock()
		defer flagChanges.Unlock()
		delete(flagChanges.at, name)
	}

	t.Run("never changed", func(t *testing.T) {
		started := time.Now()
		if err := awaitFlagSettled(t.Context(), "never_changed_flag", time.Hour); err != nil {
			t.Fatalf("awaitFlagSettled() = %v, want nil", err)
		}
		if waited := time.Since(started); waited > time.Second {
			t.Errorf("a flag nothing changed was waited on for %s", waited)
		}
	})

	t.Run("changed a moment ago", func(t *testing.T) {
		const name = "changed_flag"
		t.Cleanup(func() { forget(name) })
		noteFlagChange(name)
		const lifetime = 150 * time.Millisecond
		if err := awaitFlagSettled(t.Context(), name, lifetime); err != nil {
			t.Fatalf("awaitFlagSettled() = %v, want nil", err)
		}
		flagChanges.Lock()
		changed := flagChanges.at[name]
		flagChanges.Unlock()
		if since := time.Since(changed); since < lifetime {
			t.Errorf("the wait ended %s after the change, before the %s lifetime", since, lifetime)
		}
	})

	t.Run("changed long enough ago", func(t *testing.T) {
		const name = "settled_flag"
		t.Cleanup(func() { forget(name) })
		flagChanges.Lock()
		flagChanges.at[name] = time.Now().Add(-time.Hour)
		flagChanges.Unlock()
		started := time.Now()
		if err := awaitFlagSettled(t.Context(), name, time.Minute); err != nil {
			t.Fatalf("awaitFlagSettled() = %v, want nil", err)
		}
		if waited := time.Since(started); waited > time.Second {
			t.Errorf("a flag changed an hour ago was waited on for %s", waited)
		}
	})

	t.Run("the context ends first", func(t *testing.T) {
		const name = "unsettled_flag"
		t.Cleanup(func() { forget(name) })
		noteFlagChange(name)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := awaitFlagSettled(ctx, name, time.Hour)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("awaitFlagSettled() = %v, want the context's cancellation", err)
		}
		if got := err.Error(); !strings.Contains(got, name) {
			t.Errorf("the error %q does not name the flag", got)
		}
	})
}
