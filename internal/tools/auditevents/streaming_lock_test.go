// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// streaming_lock_test.go holds what two updates of one destination do to each
// other's settings, which GitLab replaces whole and with no check.

package auditevents

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// awaitWaiter returns once a caller waits behind the one that holds key, and
// fails the test when none does within ten seconds. A caller is counted before
// it waits, so an update that has come this far has read the destination.
func awaitWaiter(t *testing.T, locks *streamLocks, key string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		locks.mu.Lock()
		lock := locks.held[key]
		waiting := lock != nil && lock.users > 1
		locks.mu.Unlock()
		if waiting {
			return
		}
	}
	t.Errorf("nobody waited for the turn of %s", key)
}

// heldStream is a GitLab that holds one destination and replaces its config
// whole with the one an update sends, as GitLab does, once write is closed.
type heldStream struct {
	mu     sync.Mutex
	config map[string]any
	write  chan struct{}
}

// handler answers the list and the update of scope s.
func (h *heldStream) handler(t *testing.T, s streamScope) http.Handler {
	t.Helper()
	answer := func() string {
		h.mu.Lock()
		defer h.mu.Unlock()
		return s.node(5, map[string]any{"config": maps.Clone(h.config)})
	}
	return testutil.GraphQLHandler(map[string]http.HandlerFunc{
		s.listRoot: func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, data(s.page(answer(), "")))
		},
		s.update: func(w http.ResponseWriter, r *http.Request) {
			vars, err := testutil.ParseGraphQLVariables(r)
			if err != nil {
				t.Errorf("variables: %v", err)
			}
			select {
			case <-h.write:
			case <-r.Context().Done():
			}
			config, _ := vars["config"].(map[string]any)
			h.mu.Lock()
			h.config = config
			h.mu.Unlock()
			testutil.RespondJSON(w, http.StatusOK, payload(s.update, answer()))
		},
	})
}

// TestStreamUpdate_TwoAtOnce_KeepBothChanges sends two updates that each add a
// header to one destination. GitLab makes no write until one update waits for
// the turn of the other, so both have read the destination before either
// writes, and both headers and the one it had are expected.
func TestStreamUpdate_TwoAtOnce_KeepBothChanges(t *testing.T) {
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			held := heldStream{write: make(chan struct{}), config: map[string]any{
				"url": streamTestURL, "headers": map[string]any{"Authorization": map[string]any{"value": streamTestHeader, "active": true}},
			}}
			client := testutil.NewTestClient(t, held.handler(t, s))
			var calls sync.WaitGroup
			var errs [2]error
			for i, name := range []string{"X-One", "X-Two"} {
				calls.Go(func() {
					_, errs[i] = s.doUpdate(t.Context(), client, StreamUpdateFields{DestinationID: "5", Headers: []StreamHeaderUpdateInput{{Name: name, Value: new("v")}}})
				})
			}
			awaitWaiter(t, &updatingStreams, streamLockKey(client, s.gid(5)))
			close(held.write)
			calls.Wait()
			if err := errors.Join(errs[:]...); err != nil {
				t.Errorf("update error = %v", err)
			}
			headers, _ := held.config["headers"].(map[string]any)
			if got, want := slices.Sorted(maps.Keys(headers)), []string{"Authorization", "X-One", "X-Two"}; !slices.Equal(got, want) {
				t.Errorf("the destination holds the headers %v, want %v", got, want)
			}
		})
	}
}

// TestStreamUpdate_ChangedSinceItWasRead_IsBuiltOnWhatItIsNow changes the
// destination between the read the question is asked from and the write. What
// changed is kept when it does not touch what the user approved, and nothing
// is written when it does.
func TestStreamUpdate_ChangedSinceItWasRead_IsBuiltOnWhatItIsNow(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	kept := map[string]any{"value": streamTestHeader, "active": true}
	added := map[string]any{"value": "v", "active": true}
	address := StreamUpdateFields{URL: new("https://new.example")}
	tests := []struct {
		name   string
		fields StreamUpdateFields
		now    map[string]any
		want   map[string]any
		err    string
	}{
		{
			name: "a header added since", fields: address,
			now:  map[string]any{"url": streamTestURL, "headers": map[string]any{"Authorization": kept, "X-Other": added}},
			want: map[string]any{"url": "https://new.example", "headers": map[string]any{"Authorization": kept, "X-Other": added}},
		},
		{
			name: "the address moved since", fields: address,
			now: map[string]any{"url": "https://moved.example/hook"}, err: "the destination changed after it was read",
		},
		{
			name: "the header to remove gone since", fields: StreamUpdateFields{RemoveHeaders: []string{"Authorization"}},
			now: map[string]any{"url": streamTestURL}, err: "remove_headers names a header the destination does not have",
		},
	}
	for _, s := range streamScopes {
		for _, tt := range tests {
			t.Run(s.name+"/"+tt.name, func(t *testing.T) {
				var fake streamFake
				client := fake.client(t, s, func(n int) string {
					if n == 0 {
						return data(s.page(s.node(5, nil), ""))
					}
					return data(s.page(s.node(5, map[string]any{"config": tt.now}), ""))
				}, payload(s.update, s.node(5, nil)))
				fields := tt.fields
				fields.DestinationID = "5"
				_, err := s.doUpdate(t.Context(), client, fields)
				if tt.err != "" {
					assertMentions(t, err, tt.err)
					if len(fake.write) != 0 {
						t.Errorf("GitLab was sent %v, want nothing", fake.write)
					}
					return
				}
				if err != nil {
					t.Fatalf("update error = %v", err)
				}
				if got := asJSON(fake.sent(t, s)["config"]); got != asJSON(tt.want) {
					t.Errorf("config = %s, want %s", got, asJSON(tt.want))
				}
			})
		}
	}
}

// TestStreamUpdate_ReadsAgainOnlyForTheSettings holds the second read to the
// updates that need it: GitLab keeps the settings of one that sends none.
func TestStreamUpdate_ReadsAgainOnlyForTheSettings(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	for _, s := range streamScopes {
		for name, tt := range map[string]struct {
			fields StreamUpdateFields
			reads  int
		}{
			"active":  {StreamUpdateFields{Active: new(false)}, 1},
			"a token": {StreamUpdateFields{SecretToken: new(streamTestSent)}, 1},
			"a header": {
				StreamUpdateFields{Headers: []StreamHeaderUpdateInput{{Name: "X-New", Value: new("v")}}}, 2,
			},
		} {
			t.Run(s.name+"/"+name, func(t *testing.T) {
				var fake streamFake
				client := fake.client(t, s, func(int) string { return data(s.page(s.node(5, nil), "")) }, payload(s.update, s.node(5, nil)))
				tt.fields.DestinationID = "5"
				if _, err := s.doUpdate(t.Context(), client, tt.fields); err != nil {
					t.Fatalf("update error = %v", err)
				}
				if len(fake.reads) != tt.reads || len(fake.write) != 1 {
					t.Errorf("GitLab was sent %d reads and %d writes, want %d and 1", len(fake.reads), len(fake.write), tt.reads)
				}
			})
		}
	}
}

// TestStreamUpdate_SecondReadFails_WritesNothing refuses the read that comes
// right before the write and expects the update to end there, and to leave the
// destination to the next update instead of holding it.
func TestStreamUpdate_SecondReadFails_WritesNothing(t *testing.T) {
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			var fake streamFake
			client := fake.client(t, s, func(n int) string {
				if n == 1 {
					return refused("timed out")
				}
				return data(s.page(s.node(5, nil), ""))
			}, payload(s.update, s.node(5, nil)))
			fields := StreamUpdateFields{DestinationID: "5", Headers: []StreamHeaderUpdateInput{{Name: "X-New", Value: new("v")}}}
			_, err := s.doUpdate(t.Context(), client, fields)
			assertMentions(t, err, "timed out")
			if len(fake.write) != 0 {
				t.Errorf("GitLab was sent %v, want nothing", fake.write)
			}
			next, end := context.WithTimeout(t.Context(), 10*time.Second)
			defer end()
			if _, err = s.doUpdate(next, client, fields); err != nil || len(fake.write) != 1 {
				t.Errorf("the next update error = %v after %d writes, want none and 1", err, len(fake.write))
			}
		})
	}
}

// TestStreamLocks_OneAtATime_AndForgottenAfter holds the lock to its three
// rules: a second holder waits, one whose call ends stops waiting, and a
// destination nobody is updating takes no memory. It runs in a synctest
// bubble, whose Wait returns once the second caller can go no further, so one
// the lock admits at once has said so before the test looks.
func TestStreamLocks_OneAtATime_AndForgottenAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var locks streamLocks
		release, err := locks.acquire(t.Context(), "a")
		if err != nil {
			t.Fatalf("acquire() error = %v", err)
		}
		other, err := locks.acquire(t.Context(), "b")
		if err != nil {
			t.Fatalf("acquire() of another destination error = %v", err)
		}
		other()
		ended, end := context.WithCancel(t.Context())
		end()
		if _, waitErr := locks.acquire(ended, "a"); !errors.Is(waitErr, context.Canceled) {
			t.Errorf("acquire() of a held destination error = %v, want the cancellation", waitErr)
		}
		next := make(chan error, 1)
		go func() {
			again, waitErr := locks.acquire(t.Context(), "a")
			if waitErr == nil {
				again()
			}
			next <- waitErr
		}()
		synctest.Wait()
		select {
		case waitErr := <-next:
			t.Fatalf("acquire() of a held destination returned with error %v, want it to wait", waitErr)
		default:
		}
		release()
		if waitErr := <-next; waitErr != nil {
			t.Errorf("acquire() after the release error = %v", waitErr)
		}
		if len(locks.held) != 0 {
			t.Errorf("%d destinations are kept with nobody updating them", len(locks.held))
		}
	})
}

// TestStreamUpdate_WaitingBehindAnother_EndsWithItsCall holds an update that
// waits for another one of the same destination to the life of its own call,
// which ends only once the update waits.
func TestStreamUpdate_WaitingBehindAnother_EndsWithItsCall(t *testing.T) {
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			ctx, end := context.WithCancel(t.Context())
			defer end()
			var fake streamFake
			client := fake.client(t, s, func(int) string { return data(s.page(s.node(5, nil), "")) }, payload(s.update, s.node(5, nil)))
			key := streamLockKey(client, s.gid(5))
			release, err := updatingStreams.acquire(t.Context(), key)
			if err != nil {
				t.Fatalf("acquire() error = %v", err)
			}
			defer release()
			ended := make(chan error, 1)
			go func() {
				_, updateErr := s.doUpdate(ctx, client, StreamUpdateFields{DestinationID: "5", Headers: []StreamHeaderUpdateInput{{Name: "X-New", Value: new("v")}}})
				ended <- updateErr
			}()
			awaitWaiter(t, &updatingStreams, key)
			end()
			select {
			case err = <-ended:
			case <-time.After(10 * time.Second):
				t.Fatal("the update still waits after its call ended")
			}
			assertMentions(t, err, "the call ended while another update of the destination was being made")
			if !errors.Is(err, context.Canceled) || len(fake.write) != 0 {
				t.Errorf("error = %v after %d writes, want the cancellation and none", err, len(fake.write))
			}
		})
	}
}
