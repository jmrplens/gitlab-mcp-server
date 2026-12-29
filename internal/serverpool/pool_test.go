// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// pool_test.go contains unit tests for the bounded LRU server pool.
package serverpool

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/telemetry"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tenancy"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/e2erelease"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/netfixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
)

// testFactory returns a ServerFactory that creates minimal *mcp.Server instances.
func testFactory() ServerFactory {
	return func(client *gitlabclient.Client, _ *config.ServerConfig) (*mcp.Server, error) {
		return mcp.NewServer(&mcp.Implementation{
			Name:    "test-server",
			Version: "0.0.0",
		}, nil), nil
	}
}

// testConfig returns a config suitable for tests using the given base URL.
//
// Tier detection and scope discovery are disabled by default (TierExplicit +
// IgnoreScopes) so GetOrCreate performs no GitLab network I/O for the common
// case. Tests that specifically exercise detection set up an httptest server and
// re-enable the relevant path (cfg.TierExplicit = false / cfg.IgnoreScopes =
// false).
func testConfig(baseURL string) *config.Config {
	return &config.Config{
		GitLabURL:      baseURL,
		GitLabToken:    "default-token",
		SkipTLSVerify:  false,
		Tier:           edition.Free,
		TierExplicit:   true,
		IgnoreScopes:   true,
		DisableRetries: true,
	}
}

// stubGitLabBase points every pool test at a loopback GitLab stub instead
// of the literal http://localhost these tests used to carry.
//
// The literal was a hidden dependency on the machine: it only worked while
// nothing answered on port 80. On a host running a web server there, Go's
// dialer may prefer ::1, and a vhost that answers 401/403 to the
// credential probe makes every GetOrCreate fail with ErrInvalidCredential
// before the code under test runs. The stub answers 200 to everything, so
// the probe passes verdict-free the way an unreachable port used to.
var stubGitLabBase string

// TestMain starts the loopback GitLab stub stubGitLabBase names before any
// test runs, and the stand-in every request to the GitLab.com host is routed
// to ([routeGitLabDotComTo]), and closes both once every test has run.
func TestMain(m *testing.M) {
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	stubGitLabBase = stub.URL
	dotCom := httptest.NewServer(http.HandlerFunc(serveAsGitLabDotCom))
	routeGitLabDotComTo(dotCom.URL)
	code := m.Run()
	dotCom.Close()
	stub.Close()
	os.Exit(code)
}

// TestBuildEntry_UnpublishedInstance_IsCallerNamed verifies that the pool
// tells a new client who chose its instance, which is the one thing the
// outbound destination guard cannot work out for itself.
//
// A client is built from a URL string, and the string looks identical whether
// --gitlab-url published it or a caller's GITLAB-URL header did. Only the pool
// knows, because only the pool knows what the deployment published, and
// getting it wrong is expensive in both directions: mark every client and
// every self-hosted GitLab on a private address stops working, mark none and
// the escape hatch is an unrestricted outbound proxy again.
//
// It is asserted through a real call rather than by reading the client's
// state, because the state is only interesting if it reaches the dialer.
// Both instances here are the same loopback stub, so the address is held
// constant and the only variable is who named it.
func TestBuildEntry_UnpublishedInstance_IsCallerNamed(t *testing.T) {
	tests := []struct {
		name        string
		published   string
		wantRefused bool
	}{
		{name: "the deployment publishes no instance", published: "", wantRefused: true},
		{name: "the deployment publishes this instance", published: stubGitLabBase, wantRefused: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(tt.published)
			pool := New(cfg, testFactory())
			t.Cleanup(pool.Close)

			entry, err := pool.GetOrCreateEntry("glpat-token", stubGitLabBase, nil)
			if err != nil {
				t.Fatalf("GetOrCreateEntry() unexpected error: %v", err)
			}

			_, err = entry.Client().Ping(t.Context())

			if got := errors.Is(err, gitlabclient.ErrDestinationRefused); got != tt.wantRefused {
				t.Fatalf("destination refused = %v, want %v (err = %v)", got, tt.wantRefused, err)
			}
		})
	}
}

// The bodies GitLab answers a 401 with: its API helper unauthorized!, which a
// permission refusal and a token GitLab no longer finds both get, and the API
// guard's invalid_token for an expired one.
const (
	plainUnauthorizedBody = `{"message":"401 Unauthorized"}`
	expiredTokenBody      = `{"error":"invalid_token","error_description":"Token is expired. You can either do re-authorization or token refresh."}`
)

// refusingGitLab is a GitLab that refuses the one call the tests make,
// approving merge request 1 of project 1, with a 401 carrying approveBody, and
// answers the credential probe, GET /api/v4/user, with the status it is set to.
//
// The probes are counted, and the count is reset once the entry is built so a
// test reads only the confirmations: building an entry asks /user twice, once
// to verify the credential and once to resolve who it belongs to.
type refusingGitLab struct {
	*httptest.Server
	approveBody string
	// userStatus is what /user answers; zero means 200.
	userStatus atomic.Int32
	// userBody, when set, is the body a refused /user carries instead of the
	// plain refusal, so a test can have GitLab refuse the probe a
	// fine-grained permission.
	userBody  atomic.Pointer[string]
	userCalls atomic.Int64
	// otherStatus is what every other path answers; zero means 200 with an
	// empty object, and anything else is that status with the plain refusal
	// body, which is how a deleted token is answered everywhere.
	otherStatus atomic.Int32
	// hold, when set, keeps every /user request waiting until it is closed,
	// so a test can have its refusals arrive while a confirmation is in
	// flight.
	hold atomic.Pointer[chan struct{}]
}

func newRefusingGitLab(t *testing.T, approveBody string) *refusingGitLab {
	t.Helper()
	g := &refusingGitLab{approveBody: approveBody}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		g.userCalls.Add(1)
		if hold := g.hold.Load(); hold != nil {
			<-*hold
		}
		status := int(g.userStatus.Load())
		if status == 0 {
			status = http.StatusOK
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.Write([]byte(`{"id":7,"username":"approver"}`))
			return
		}
		if body := g.userBody.Load(); body != nil {
			_, _ = w.Write([]byte(*body))
			return
		}
		_, _ = w.Write([]byte(plainUnauthorizedBody))
	})
	mux.HandleFunc("/api/v4/projects/1/merge_requests/1/approve", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(g.approveBody))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if status := int(g.otherStatus.Load()); status != 0 {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(plainUnauthorizedBody))
			return
		}
		_, _ = w.Write([]byte("{}"))
	})
	g.Server = httptest.NewServer(mux)
	t.Cleanup(g.Close)
	return g
}

// refusedEntry builds a pool over g and the one entry the tests refuse calls
// on, returning the pool, the entry and its key, with g's probe count reset.
func refusedEntry(t *testing.T, g *refusingGitLab, options ...Option) (*ServerPool, *Entry, string) {
	t.Helper()
	pool := New(testConfig(g.URL), testFactory(), options...)
	t.Cleanup(pool.Close)
	entry, err := pool.GetOrCreateEntry("glpat-approver", g.URL, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry: %v", err)
	}
	g.userCalls.Store(0)
	return pool, entry, sessionKey("glpat-approver", g.URL)
}

// approve makes the call g refuses, through the entry's own client, so the
// 401 reaches the pool the way every tool call's does.
func approve(t *testing.T, entry *Entry) {
	t.Helper()
	if _, _, err := entry.client.GL().MergeRequestApprovals.ApproveMergeRequest(1, 1, nil); err == nil {
		t.Error("the approve call succeeded, so the stub did not refuse it")
	}
}

// awaitCondition polls cond until it holds or five seconds pass. The pool acts
// on a 401 off the calling goroutine, so what it did is waited for rather than
// read straight after the call.
func awaitCondition(t *testing.T, what string, cond func() bool) {
	t.Helper()
	awaitConditionWithin(t, what, 5*time.Second, cond)
}

// awaitConditionWithin polls cond until it holds or budget passes, for a wait
// that runs over several of a sweep's ticks.
func awaitConditionWithin(t *testing.T, what string, budget time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(budget)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%v passed without %s", budget, what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// lastValidatedOf reads the entry's lastValidated under the lock that guards it.
func lastValidatedOf(pool *ServerPool, entry *Entry) time.Time {
	pool.mu.RLock()
	defer pool.mu.RUnlock()
	return entry.lastValidated
}

// TestGetOrCreate_APermissionRefusalWith401_KeepsTheEntry is issue 907's
// case: GitLab refuses a valid credential a permission with a plain 401, as it
// does for approving a merge request one opened where author approval is
// prevented, and the pool keeps the entry.
//
// It used to evict on the status alone, which ended the caller's watchers and
// listen streams with a "re-authenticate" they had no reason to follow,
// terminated their stateful sessions, reset their rate bucket, and counted a
// revocation that never happened. Now the 401 is confirmed with the credential
// probe, which GitLab answers 200, so the entry stays, is still the one the
// next request is served, and has just had its credential checked.
func TestGetOrCreate_APermissionRefusalWith401_KeepsTheEntry(t *testing.T) {
	g := newRefusingGitLab(t, plainUnauthorizedBody)
	var evicted atomic.Int32
	pool, entry, _ := refusedEntry(t, g, WithOnEvict(func(*Entry, EvictionCause) { evicted.Add(1) }))
	// The baseline is moved a minute back rather than read as it stands:
	// insertEntry stamps time.Now() and the probe stamps it again moments
	// later, and on a clock that advances in ticks (Windows) both readings can
	// be equal, which would fail the After check below with the fix in place.
	pool.mu.Lock()
	entry.lastValidated = entry.lastValidated.Add(-time.Minute)
	before := entry.lastValidated
	pool.mu.Unlock()

	approve(t, entry)
	awaitCondition(t, "the pool confirming the 401 and keeping the entry", func() bool {
		return pool.Stats().UnauthorizedKept == 1
	})

	again, err := pool.GetOrCreateEntry("glpat-approver", g.URL, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry after the refusal: %v", err)
	}
	if again != entry {
		t.Error("the next request was served a rebuilt entry, want the one GitLab still accepts")
	}
	stats := pool.Stats()
	if stats.RejectedCredentialEvictions != 0 {
		t.Errorf("RejectedCredentialEvictions = %d, want 0: a permission refusal is not a revocation", stats.RejectedCredentialEvictions)
	}
	if got := evicted.Load(); got != 0 {
		t.Errorf("the eviction callback ran %d times, want never", got)
	}
	if got := g.userCalls.Load(); got != 1 {
		t.Errorf("the credential probe was asked %d times, want once", got)
	}
	if after := lastValidatedOf(pool, entry); !after.After(before) {
		t.Errorf("lastValidated = %v, want it moved past %v by the probe GitLab answered", after, before)
	}
}

// TestGetOrCreate_A401NamingTheCredential_DropsTheEntryWithoutAProbe verifies
// the path the fix leaves as it was: a 401 carrying invalid_token is GitLab's
// verdict on the credential, so the entry goes at once, as a rejected
// credential, with no probe asking a question GitLab has already answered.
//
// The rebuilt entry then survives the old client's later refusals, since the
// verdict reaches the pool once per client.
func TestGetOrCreate_A401NamingTheCredential_DropsTheEntryWithoutAProbe(t *testing.T) {
	g := newRefusingGitLab(t, expiredTokenBody)
	var causes []EvictionCause
	var mu sync.Mutex
	pool, entry, _ := refusedEntry(t, g, WithOnEvict(func(_ *Entry, cause EvictionCause) {
		mu.Lock()
		defer mu.Unlock()
		causes = append(causes, cause)
	}))

	approve(t, entry)
	awaitCondition(t, "the entry being dropped", func() bool { return pool.Size() == 0 })

	if got := pool.Stats().RejectedCredentialEvictions; got != 1 {
		t.Errorf("RejectedCredentialEvictions = %d, want 1", got)
	}
	mu.Lock()
	if len(causes) != 1 || causes[0] != CauseRejectedCredential {
		t.Errorf("eviction causes = %v, want [%s]", causes, CauseRejectedCredential)
	}
	mu.Unlock()
	if got := g.userCalls.Load(); got != 0 {
		t.Errorf("the credential probe was asked %d times, want none: GitLab had named the credential", got)
	}

	if _, err := pool.GetOrCreateEntry("glpat-approver", g.URL, nil); err != nil {
		t.Fatalf("GetOrCreateEntry after the drop: %v", err)
	}
	approve(t, entry)
	time.Sleep(50 * time.Millisecond)
	if got := pool.Size(); got != 1 {
		t.Errorf("pool size = %d after the old client's second 401, want the rebuilt entry kept", got)
	}
	if got := pool.Stats().RejectedCredentialEvictions; got != 1 {
		t.Errorf("RejectedCredentialEvictions = %d after the old client's second 401, want still 1", got)
	}
}

// TestGetOrCreate_A401ForATokenGitLabNoLongerFinds_DropsTheEntryAfterOneProbe
// pins the other half of the posture: a token GitLab no longer has a record of
// is answered with the same plain 401 a permission refusal gets, and it is
// still dropped on the first call refused, one probe later, rather than
// served until the next revalidation.
//
// The probe's own 401 does not start another probe: the health client does
// not report it, so exactly one confirmation is made.
func TestGetOrCreate_A401ForATokenGitLabNoLongerFinds_DropsTheEntryAfterOneProbe(t *testing.T) {
	g := newRefusingGitLab(t, plainUnauthorizedBody)
	var causes []EvictionCause
	var mu sync.Mutex
	pool, entry, _ := refusedEntry(t, g, WithOnEvict(func(_ *Entry, cause EvictionCause) {
		mu.Lock()
		defer mu.Unlock()
		causes = append(causes, cause)
	}))
	g.userStatus.Store(http.StatusUnauthorized)

	approve(t, entry)
	awaitCondition(t, "the entry being dropped", func() bool { return pool.Size() == 0 })

	if got := pool.Stats().RejectedCredentialEvictions; got != 1 {
		t.Errorf("RejectedCredentialEvictions = %d, want 1", got)
	}
	if got := pool.Stats().UnauthorizedKept; got != 0 {
		t.Errorf("UnauthorizedKept = %d, want 0", got)
	}
	mu.Lock()
	if len(causes) != 1 || causes[0] != CauseRejectedCredential {
		t.Errorf("eviction causes = %v, want [%s]", causes, CauseRejectedCredential)
	}
	mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	if got := g.userCalls.Load(); got != 1 {
		t.Errorf("the credential probe was asked %d times, want exactly once", got)
	}
	if !entry.rejected.Load() {
		t.Error("the dropped entry was not marked rejected")
	}
}

// TestGetOrCreate_ConcurrentUnexplained401s_ProbeOnce verifies that refusals
// arriving together are confirmed once: the first claims the window and the
// rest find it taken, even while the one probe they share is still waiting on
// GitLab.
func TestGetOrCreate_ConcurrentUnexplained401s_ProbeOnce(t *testing.T) {
	g := newRefusingGitLab(t, plainUnauthorizedBody)
	pool, entry, _ := refusedEntry(t, g)
	hold := make(chan struct{})
	g.hold.Store(&hold)
	released := false
	release := func() {
		if !released {
			released = true
			close(hold)
		}
	}
	t.Cleanup(release)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, _, err := entry.client.GL().MergeRequestApprovals.ApproveMergeRequest(1, 1, nil); err == nil {
				t.Error("an approve call succeeded, so the stub did not refuse it")
			}
		})
	}
	wg.Wait()
	awaitCondition(t, "the confirmation reaching GitLab", func() bool { return g.userCalls.Load() >= 1 })
	release()
	awaitCondition(t, "the confirmation keeping the entry", func() bool { return pool.Stats().UnauthorizedKept == 1 })

	if got := g.userCalls.Load(); got != 1 {
		t.Errorf("eight refusals made %d confirmations, want one", got)
	}
	if got := pool.Size(); got != 1 {
		t.Errorf("pool size = %d, want the entry kept", got)
	}
}

// TestGetOrCreate_AnUnexplained401InsideTheCooldown_DoesNotProbe verifies the
// window: once a refusal has been confirmed, the next one inside
// [unauthorizedConfirmCooldown] costs GitLab nothing more, which is what keeps
// a client retrying a refused approval from doubling its upstream traffic.
func TestGetOrCreate_AnUnexplained401InsideTheCooldown_DoesNotProbe(t *testing.T) {
	g := newRefusingGitLab(t, plainUnauthorizedBody)
	pool, entry, _ := refusedEntry(t, g)

	approve(t, entry)
	awaitCondition(t, "the first refusal being confirmed", func() bool { return pool.Stats().UnauthorizedKept == 1 })
	claimed := entry.lastConfirmProbe.Load()
	// The claim a real refusal makes carries the monotonic reading, which is
	// what keeps a step of the system clock from holding the window shut:
	// [time.Time.String] prints it as a final "m=" field only when it is there.
	if claimed == nil || !strings.Contains(claimed.String(), " m=") {
		t.Errorf("the claim = %v, want a time.Now reading with its monotonic clock", claimed)
	}

	approve(t, entry)
	if got := entry.lastConfirmProbe.Load(); got != claimed {
		t.Errorf("a refusal inside the window claimed it again (%v, was %v)", got, claimed)
	}
	time.Sleep(50 * time.Millisecond)
	if got := g.userCalls.Load(); got != 1 {
		t.Errorf("two refusals inside one window made %d confirmations, want one", got)
	}
	if got := pool.Size(); got != 1 {
		t.Errorf("pool size = %d, want the entry kept", got)
	}
}

// TestGetOrCreate_AnUnexplained401AfterTheCooldown_IsConfirmedAgain verifies
// the other side of the window through the pool rather than through
// claimConfirmation alone: once the cooldown the pool was built with has
// passed, the next refusal claims the window again and sends a second probe,
// and both confirmations are counted as kept. The cooldown is shortened on the
// pool, which is what the field is for, so the test does not wait out the
// real one.
func TestGetOrCreate_AnUnexplained401AfterTheCooldown_IsConfirmedAgain(t *testing.T) {
	g := newRefusingGitLab(t, plainUnauthorizedBody)
	pool, entry, _ := refusedEntry(t, g)
	const cooldown = 20 * time.Millisecond
	pool.confirmCooldown = cooldown

	approve(t, entry)
	awaitCondition(t, "the first refusal being confirmed", func() bool { return pool.Stats().UnauthorizedKept == 1 })
	first := entry.lastConfirmProbe.Load()
	if first == nil {
		t.Fatal("the first refusal claimed no window")
	}
	for time.Since(*first) <= cooldown {
		time.Sleep(5 * time.Millisecond)
	}

	approve(t, entry)
	awaitCondition(t, "the second refusal being confirmed", func() bool { return pool.Stats().UnauthorizedKept == 2 })
	if entry.lastConfirmProbe.Load() == first {
		t.Error("a refusal after the window did not claim it again")
	}
	if got := g.userCalls.Load(); got != 2 {
		t.Errorf("two refusals a window apart made %d confirmations, want two", got)
	}
	if got := pool.Size(); got != 1 {
		t.Errorf("pool size = %d, want the entry kept", got)
	}
}

// TestHandleUnauthorized_AnEntryAlreadyRejected_IsNotProbedAgain verifies
// that a refusal naming nothing on an entry whose credential GitLab has
// already refused spends no probe and claims no window: the entry is on its
// way out, and the verdict has been given.
func TestHandleUnauthorized_AnEntryAlreadyRejected_IsNotProbedAgain(t *testing.T) {
	g := newRefusingGitLab(t, plainUnauthorizedBody)
	pool, entry, key := refusedEntry(t, g)
	entry.rejected.Store(true)

	pool.handleUnauthorized(key, entry, gitlabclient.UnauthorizedUnexplained)

	if got := entry.lastConfirmProbe.Load(); got != nil {
		t.Errorf("a rejected entry claimed the confirmation window (%v)", got)
	}
	time.Sleep(50 * time.Millisecond)
	if got := g.userCalls.Load(); got != 0 {
		t.Errorf("a rejected entry was probed %d times, want none", got)
	}
}

// TestConfirmUnexplainedRefusal_WithoutAVerdict_ChangesNothing verifies the
// cases where the confirmation learns nothing, and so changes nothing: GitLab
// answers the probe with neither an acceptance nor a refusal, no probe slot is
// free, or the entry was replaced before the probe could be sent. The entry is
// neither dropped nor recorded as checked, the rule admission follows: no
// verdict never rejects, and it never accepts either.
//
// Each case calls the confirmation directly, on the test goroutine, so what it
// did is complete when the assertions read it.
func TestConfirmUnexplainedRefusal_WithoutAVerdict_ChangesNothing(t *testing.T) {
	tests := []struct {
		name       string
		arrange    func(t *testing.T, g *refusingGitLab, pool *ServerPool, key string)
		wantProbes int64
		wantPooled int
	}{
		{
			name: "the probe is answered 500",
			arrange: func(_ *testing.T, g *refusingGitLab, _ *ServerPool, _ string) {
				g.userStatus.Store(http.StatusInternalServerError)
			},
			wantProbes: 1,
			wantPooled: 1,
		},
		{
			name: "no probe slot is free",
			arrange: func(t *testing.T, _ *refusingGitLab, pool *ServerPool, _ string) {
				t.Helper()
				takeEveryProbeSlot(t, pool)
			},
			wantProbes: 0,
			wantPooled: 1,
		},
		{
			name: "the entry was replaced first",
			arrange: func(_ *testing.T, _ *refusingGitLab, pool *ServerPool, key string) {
				pool.mu.Lock()
				defer pool.mu.Unlock()
				pool.entries[key] = &Entry{}
			},
			wantProbes: 0,
			wantPooled: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			pool, entry, key := refusedEntry(t, g)
			before := lastValidatedOf(pool, entry)
			tt.arrange(t, g, pool, key)

			pool.confirmUnexplainedRefusal(key, entry)

			if got := g.userCalls.Load(); got != tt.wantProbes {
				t.Errorf("the credential probe was asked %d times, want %d", got, tt.wantProbes)
			}
			stats := pool.Stats()
			if stats.RejectedCredentialEvictions != 0 || stats.UnauthorizedKept != 0 {
				t.Errorf("RejectedCredentialEvictions = %d, UnauthorizedKept = %d, want both 0",
					stats.RejectedCredentialEvictions, stats.UnauthorizedKept)
			}
			if got := pool.Size(); got != tt.wantPooled {
				t.Errorf("pool size = %d, want %d", got, tt.wantPooled)
			}
			if entry.rejected.Load() {
				t.Error("the entry was marked rejected without a refusal")
			}
			if after := lastValidatedOf(pool, entry); !after.Equal(before) {
				t.Errorf("lastValidated moved from %v to %v without an answer from GitLab", before, after)
			}
		})
	}
}

// TestConfirmUnexplainedRefusal_ProbeRefusedAFineGrainedPermission_KeepsTheEntry
// verifies that a confirmation GitLab answers with its refusal of a
// fine-grained permission reads as the acceptance it is: the credential was
// authenticated before the grant was judged, so the 401 that named no cause
// was a permission refusal of the call, and the entry is kept, recorded as
// checked, and not marked rejected.
func TestConfirmUnexplainedRefusal_ProbeRefusedAFineGrainedPermission_KeepsTheEntry(t *testing.T) {
	g := newRefusingGitLab(t, plainUnauthorizedBody)
	pool, entry, key := refusedEntry(t, g)
	// The baseline is moved a minute back, as in
	// TestGetOrCreate_APermissionRefusalWith401_KeepsTheEntry: on a clock that
	// advances in ticks (Windows) the entry's creation and the acceptance can
	// read the same instant, which would fail the After check below.
	pool.mu.Lock()
	entry.lastValidated = entry.lastValidated.Add(-time.Minute)
	before := entry.lastValidated
	pool.mu.Unlock()
	g.userStatus.Store(http.StatusForbidden)
	body := userReadRefusalBody
	g.userBody.Store(&body)

	pool.confirmUnexplainedRefusal(key, entry)

	if got := g.userCalls.Load(); got != 1 {
		t.Errorf("the credential probe was asked %d times, want once", got)
	}
	stats := pool.Stats()
	if stats.UnauthorizedKept != 1 || stats.RejectedCredentialEvictions != 0 {
		t.Errorf("UnauthorizedKept = %d, RejectedCredentialEvictions = %d, want 1 and 0",
			stats.UnauthorizedKept, stats.RejectedCredentialEvictions)
	}
	if entry.rejected.Load() || pool.Size() != 1 {
		t.Errorf("rejected = %v, pool size = %d; want the entry kept", entry.rejected.Load(), pool.Size())
	}
	if after := lastValidatedOf(pool, entry); !after.After(before) {
		t.Errorf("lastValidated stayed at %v, want it moved by the acceptance", after)
	}
}

// TestConfirmUnexplainedRefusal_AcceptedAfterTheEntryWasReplaced_CountsNothing
// verifies that an acceptance arriving for an entry that is no longer pooled
// is not recorded: nothing was kept, and the entry under the key now is
// somebody else's to check.
func TestConfirmUnexplainedRefusal_AcceptedAfterTheEntryWasReplaced_CountsNothing(t *testing.T) {
	g := newRefusingGitLab(t, plainUnauthorizedBody)
	pool, entry, key := refusedEntry(t, g)
	replacement := &Entry{}

	pool.keepConfirmedEntry(key, entry)
	if got := pool.Stats().UnauthorizedKept; got != 1 {
		t.Fatalf("UnauthorizedKept = %d for the pooled entry, want 1", got)
	}
	pool.mu.Lock()
	pool.entries[key] = replacement
	pool.mu.Unlock()

	pool.keepConfirmedEntry(key, entry)

	if got := pool.Stats().UnauthorizedKept; got != 1 {
		t.Errorf("UnauthorizedKept = %d after keeping an entry no longer pooled, want still 1", got)
	}
	if !replacement.lastValidated.IsZero() {
		t.Errorf("the replacement's lastValidated = %v, want it untouched", replacement.lastValidated)
	}
}

// TestClaimConfirmation_WindowEdges verifies the confirmation window at its
// edges: an entry that never confirmed may, one exactly a cooldown after its
// last claim may, and one a nanosecond short of that, or at the same instant,
// may not. A claim that succeeds replaces the last one with the moment it was
// made, and one that fails leaves the last one in place.
//
// The first row is a brand-new entry meeting its first refusal: nothing marks
// it as having claimed, so it is confirmed however soon after the entry was
// built the refusal arrives. The times are [time.Now] readings, so the window
// is measured between two monotonic readings, as it is when a refusal makes
// the claim.
func TestClaimConfirmation_WindowEdges(t *testing.T) {
	const cooldown = 30 * time.Second
	start := time.Now()
	tests := []struct {
		name string
		last *time.Time
		now  time.Time
		want bool
	}{
		{name: "a brand-new entry that never confirmed", last: nil, now: start, want: true},
		{name: "exactly a cooldown later", last: &start, now: start.Add(cooldown), want: true},
		{name: "a nanosecond short", last: &start, now: start.Add(cooldown - time.Nanosecond), want: false},
		{name: "at the same instant", last: &start, now: start, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry := &Entry{}
			entry.lastConfirmProbe.Store(tt.last)
			if got := entry.claimConfirmation(tt.now, cooldown); got != tt.want {
				t.Errorf("claimConfirmation() = %v, want %v", got, tt.want)
			}
			got := entry.lastConfirmProbe.Load()
			if !tt.want {
				if got != tt.last {
					t.Errorf("a refused claim replaced the last one: %v, was %v", got, tt.last)
				}
				return
			}
			if got == nil || got == tt.last || !got.Equal(tt.now) {
				t.Errorf("the claim = %v after it succeeded, want a new one at %v", got, tt.now)
			}
		})
	}
}

// TestUnauthorizedConfirmCooldown_OutlastsTheProbe pins the relation the
// single flight rests on: the window the first refusal claims must still be
// open when its probe returns, or a refusal arriving while that probe waits
// would start a second. And [New] must hand the pool the constant.
func TestUnauthorizedConfirmCooldown_OutlastsTheProbe(t *testing.T) {
	if unauthorizedConfirmCooldown <= credentialCheckTimeout {
		t.Errorf("unauthorizedConfirmCooldown = %v, want it longer than the probe's own bound %v",
			unauthorizedConfirmCooldown, credentialCheckTimeout)
	}
	if got := New(testConfig(stubGitLabBase), testFactory()).confirmCooldown; got != unauthorizedConfirmCooldown {
		t.Errorf("New() confirmCooldown = %v, want %v", got, unauthorizedConfirmCooldown)
	}
}

// TestTryProbeSlot_NoLimiter_AlwaysGrants verifies that a pool built without
// a probe limiter, which only one assembled outside [New] can be, grants the
// confirmation a slot and hands back a release that is safe to call.
func TestTryProbeSlot_NoLimiter_AlwaysGrants(t *testing.T) {
	pool := &ServerPool{}
	release, ok := pool.tryProbeSlot()
	if !ok || release == nil {
		t.Fatalf("tryProbeSlot() = (%v, %v) with no limiter, want a slot", release != nil, ok)
	}
	release()
}

// TestTryProbeSlot_GivesTheSlotBack verifies that a slot taken for a
// confirmation is returned by its release, so the confirmations cannot shrink
// the ceiling admission shares with them.
func TestTryProbeSlot_GivesTheSlotBack(t *testing.T) {
	pool := New(testConfig(stubGitLabBase), testFactory())
	release, ok := pool.tryProbeSlot()
	if !ok {
		t.Fatal("tryProbeSlot() found no slot free in an idle pool")
	}
	if got := len(pool.probes); got != 1 {
		t.Errorf("slots in use = %d after taking one, want 1", got)
	}
	release()
	if got := len(pool.probes); got != 0 {
		t.Errorf("slots in use = %d after the release, want 0", got)
	}
}

// TestGetOrCreate_ARejectedEntryIsRebuiltBeforeTheEvictionLands verifies the
// window between GitLab's 401 and the eviction it schedules: the entry is
// marked rejected on the calling goroutine, and a request that finds the mark
// rebuilds instead of reusing the refused credential. The eviction runs on a
// goroutine of its own, so without the mark a request in that window was
// served the entry GitLab had just refused.
func TestGetOrCreate_ARejectedEntryIsRebuiltBeforeTheEvictionLands(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()

	captured := captureLogs(t)
	pool := New(testConfig(srv.URL), testFactory())
	t.Cleanup(pool.Close)
	first, err := pool.GetOrCreate("glpat-live", srv.URL)
	if err != nil {
		t.Fatalf("GetOrCreate: %v", err)
	}
	key := sessionKey("glpat-live", srv.URL)
	pool.mu.RLock()
	entry := pool.entries[key]
	pool.mu.RUnlock()
	if entry == nil {
		t.Fatal("no entry after GetOrCreate")
	}

	// The mark alone, with the eviction that would follow it still pending.
	entry.rejected.Store(true)
	second, err := pool.GetOrCreate("glpat-live", srv.URL)
	if err != nil {
		t.Fatalf("GetOrCreate after the mark: %v", err)
	}
	if second == first {
		t.Fatal("the request that found the rejected mark was served the refused entry")
	}
	if got := pool.Size(); got != 1 {
		t.Errorf("pool size = %d after the rebuild, want 1", got)
	}
	if got := pool.Stats().RejectedCredentialEvictions; got != 1 {
		t.Errorf("RejectedCredentialEvictions = %d, want 1: the rebuild is the eviction", got)
	}

	const message = "server pool: gitlab rejected the credential on a call, dropping the entry"
	assertCredentialLog(t, captured, message, "glpat-live", key, srv.URL)
	record, _ := captured.find(message)
	if size, ok := logAttr(record, "pool_size"); !ok || size.Int64() != 0 {
		t.Errorf("eviction pool_size = %v, present %v; want 0", size, ok)
	}

	// The pending eviction finds another entry under the key and leaves the
	// rebuilt one alone.
	pool.evictRejectedCredential(key, entry)
	assertCredentialLog(t, captured, message, "glpat-live", key, srv.URL)
	if got := pool.Size(); got != 1 {
		t.Errorf("pool size = %d after the late eviction, want the rebuilt entry kept", got)
	}
	if got := pool.Stats().RejectedCredentialEvictions; got != 1 {
		t.Errorf("RejectedCredentialEvictions = %d after the late eviction, want still 1", got)
	}
}

// TestGetOrCreate_EmptyToken verifies that GetOrCreate rejects empty tokens
// to prevent all unauthenticated callers from sharing a single server entry.
func TestGetOrCreate_EmptyToken(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	srv, err := pool.GetOrCreate("", stubGitLabBase)
	if err == nil {
		t.Fatal("expected error for empty token, got nil")
	}
	if srv != nil {
		t.Fatal("expected nil server for empty token")
	}
}

// TestGetOrCreate_NewToken verifies GetOrCreate when new token.
func TestGetOrCreate_NewToken(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	srv, err := pool.GetOrCreate("glpat-token1", stubGitLabBase)
	if err != nil {
		t.Fatalf("GetOrCreate() unexpected error: %v", err)
	}
	if srv == nil {
		t.Fatal("GetOrCreate() returned nil server")
	}
	if pool.Size() != 1 {
		t.Errorf("pool.Size() = %d, want 1", pool.Size())
	}
}

// TestGetOrCreate_DetectsScopesPerToken verifies that HTTP pool entries pass
// token-specific scope detection into the server factory instead of mutating
// the shared server-wide config.
func TestGetOrCreate_DetectsScopesPerToken(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/personal_access_tokens/self", func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("PRIVATE-TOKEN")
		if token == "" {
			if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
				token = bearer
			}
		}
		scopes := []string{"api"}
		if token == "glpat-read" {
			scopes = []string{"read_api"}
		}
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, map[string]any{
			"id":     1,
			"scopes": scopes,
			"active": true,
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cfg := testConfig(srv.URL)
	cfg.IgnoreScopes = false
	capturedScopes := make([][]string, 0, 2)
	factory := func(_ *gitlabclient.Client, entryCfg *config.ServerConfig) (*mcp.Server, error) {
		capturedScopes = append(capturedScopes, append([]string(nil), entryCfg.TokenScopes...))
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	}
	pool := New(cfg, factory)

	if _, err := pool.GetOrCreate("glpat-read", srv.URL); err != nil {
		t.Fatalf("GetOrCreate(read token) error: %v", err)
	}
	if _, err := pool.GetOrCreate("glpat-api", srv.URL); err != nil {
		t.Fatalf("GetOrCreate(api token) error: %v", err)
	}

	if len(capturedScopes) != 2 {
		t.Fatalf("captured %d scope sets, want 2", len(capturedScopes))
	}
	if len(capturedScopes[0]) != 1 || capturedScopes[0][0] != "read_api" {
		t.Fatalf("first token scopes = %v, want [read_api]", capturedScopes[0])
	}
	if len(capturedScopes[1]) != 1 || capturedScopes[1][0] != "api" {
		t.Fatalf("second token scopes = %v, want [api]", capturedScopes[1])
	}
	if scopes := cfg.ServerConfig().TokenScopes; scopes != nil {
		t.Fatalf("shared config produced TokenScopes = %v, want nil", scopes)
	}
}

// TestGetOrCreate_ReadAPITokenIsNarrowedToWhatReadAPIReaches verifies the half
// of the per-action write gate that actually protects GitLab: a token whose
// scopes carry read_api and not api is served an entry narrowed to what
// read_api reaches, whatever the deployment's own mode is, and the operator's
// read-only switch is left as the deployment set it.
//
// This is what makes admitting a read_api token safe. The door no longer
// demands the deployment's scope, so the narrowing has to happen here — and
// per entry, since an entry is per token: one client's read_api credential
// must not narrow another client's api credential.
func TestGetOrCreate_ReadAPITokenIsNarrowedToWhatReadAPIReaches(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/personal_access_tokens/self", func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("PRIVATE-TOKEN")
		if token == "" {
			if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
				token = bearer
			}
		}
		scopes := []string{"api"}
		if token == "glpat-read" {
			scopes = []string{"read_api"}
		}
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, map[string]any{"id": 1, "scopes": scopes, "active": true})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cfg := testConfig(srv.URL)
	cfg.IgnoreScopes = false
	built := map[string]*config.ServerConfig{}
	factory := func(_ *gitlabclient.Client, entryCfg *config.ServerConfig) (*mcp.Server, error) {
		built[strings.Join(entryCfg.TokenScopes, ",")] = entryCfg
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	}
	pool := New(cfg, factory)

	tests := []struct {
		name            string
		token           string
		scopeKey        string
		wantReadAPIOnly bool
	}{
		{
			name:            "a token that cannot write is narrowed to what read_api reaches",
			token:           "glpat-read",
			scopeKey:        "read_api",
			wantReadAPIOnly: true,
		},
		{
			name:            "a write-capable token keeps the full surface",
			token:           "glpat-api",
			scopeKey:        "api",
			wantReadAPIOnly: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := pool.GetOrCreate(tt.token, srv.URL); err != nil {
				t.Fatalf("GetOrCreate(%s) error: %v", tt.token, err)
			}
			entryCfg, ok := built[tt.scopeKey]
			if !ok {
				t.Fatalf("no entry was built for scopes %q; built: %v", tt.scopeKey, built)
			}
			if entryCfg.ReadAPIOnly != tt.wantReadAPIOnly || entryCfg.ReadOnly {
				t.Errorf("ReadAPIOnly = %v and ReadOnly = %v, want %v and false for scopes %q",
					entryCfg.ReadAPIOnly, entryCfg.ReadOnly, tt.wantReadAPIOnly, tt.scopeKey)
			}
		})
	}

	// Narrowing one entry must never reach the shared deployment config: an
	// entry is per token, so one client's read_api credential cannot narrow
	// another client's api one.
	if cfg.ReadOnly || cfg.ServerConfig().ReadAPIOnly {
		t.Error("narrowing one entry mutated the shared deployment config")
	}
}

// TestGetOrCreate_UsesScopesTheCallerAlreadyResolved verifies that scopes
// handed in are used as-is, without asking GitLab again.
//
// OAuth mode depends on this: verifying the bearer token already read the
// scopes, and the PAT self endpoint the pool would otherwise ask does not
// answer for an OAuth access token at all — so a read_api OAuth token would
// look like "authority unknown" and be served the full catalog.
func TestGetOrCreate_UsesScopesTheCallerAlreadyResolved(t *testing.T) {
	var selfCalls atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
		selfCalls.Add(1)
		w.WriteHeader(http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cfg := testConfig(srv.URL)
	cfg.IgnoreScopes = false
	var gotReadAPIOnly bool
	var gotScopes []string
	factory := func(_ *gitlabclient.Client, entryCfg *config.ServerConfig) (*mcp.Server, error) {
		gotReadAPIOnly = entryCfg.ReadAPIOnly
		gotScopes = append([]string(nil), entryCfg.TokenScopes...)
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	}
	pool := New(cfg, factory)

	if _, err := pool.GetOrCreateWithScopes("gloas-read", srv.URL, []string{"read_api"}); err != nil {
		t.Fatalf("GetOrCreateWithScopes() error: %v", err)
	}

	if !gotReadAPIOnly {
		t.Error("an entry built from read_api scopes must be narrowed to what read_api reaches")
	}
	if len(gotScopes) != 1 || gotScopes[0] != "read_api" {
		t.Errorf("TokenScopes = %v, want [read_api]", gotScopes)
	}
	if n := selfCalls.Load(); n != 0 {
		t.Errorf("the PAT self endpoint was called %d times; supplied scopes must not be re-detected", n)
	}
}

// TestGetOrCreateEntryWithFacts_OAuthToken_IsNarrowedByItsKind verifies an
// entry built from facts the OAuth verifier handed in carries the credential's
// kind into its configuration (issue 1238, register row AUT-009): an OAuth
// access token's entry is marked so, under --ignore-scopes as well, since the
// kind is not a scope, and a personal access token's is not.
func TestGetOrCreateEntryWithFacts_OAuthToken_IsNarrowedByItsKind(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	cases := []struct {
		name         string
		token        string
		ignoreScopes bool
		oauth        bool
	}{
		{name: "an OAuth access token", token: "gloas-a", oauth: true},
		{name: "an OAuth access token under --ignore-scopes", token: "gloas-b", ignoreScopes: true, oauth: true},
		{name: "a personal access token", token: "glpat-c"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig(srv.URL)
			cfg.IgnoreScopes = tc.ignoreScopes
			var got *config.ServerConfig
			factory := func(_ *gitlabclient.Client, entryCfg *config.ServerConfig) (*mcp.Server, error) {
				got = entryCfg
				return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
			}
			pool := New(cfg, factory)
			facts := &gitlabclient.TokenFacts{Scopes: []string{"api"}, OAuth: tc.oauth}
			if _, err := pool.GetOrCreateEntryWithFacts(tc.token, srv.URL, facts); err != nil {
				t.Fatalf("GetOrCreateEntryWithFacts() error: %v", err)
			}
			if got == nil || got.OAuthCredential != tc.oauth {
				t.Errorf("entry OAuthCredential = %+v, want %t", got, tc.oauth)
			}
		})
	}
}

// licenseMux returns a mux that serves /version plus a /license endpoint whose
// plan depends on the token, so DetectTier can resolve a per-token tier.
func licenseMux(planForToken func(token string) (status int, plan string)) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		answerJSON(w, map[string]any{"version": "17.0.0"})
	})
	mux.HandleFunc("GET /api/v4/license", func(w http.ResponseWriter, r *http.Request) {
		status, plan := planForToken(r.Header.Get("PRIVATE-TOKEN"))
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		answerJSON(w, map[string]any{"plan": plan})
	})
	return mux
}

// TestGetOrCreate_DetectsTierPerEntry verifies that Free/Premium/Ultimate
// detection is scoped to the pool entry rather than inherited from the shared
// HTTP config, with enterprise derived from the detected tier.
func TestGetOrCreate_DetectsTierPerEntry(t *testing.T) {
	mux := licenseMux(func(token string) (int, string) {
		if token == "glpat-ee" {
			return http.StatusOK, "ultimate"
		}
		return http.StatusForbidden, ""
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cfg := testConfig(srv.URL)
	cfg.Tier = edition.Ultimate
	cfg.TierExplicit = false // detect per entry
	captured := make([]bool, 0, 2)
	factory := func(client *gitlabclient.Client, entryCfg *config.ServerConfig) (*mcp.Server, error) {
		if entryCfg.Enterprise() != client.IsEnterprise() {
			t.Fatalf("entry config enterprise %v does not match client enterprise %v", entryCfg.Enterprise(), client.IsEnterprise())
		}
		if client.TierPinned() {
			t.Errorf("a detected tier was pinned on the entry's client; only an explicit one may be")
		}
		captured = append(captured, entryCfg.Enterprise())
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	}
	pool := New(cfg, factory)

	if _, err := pool.GetOrCreate("glpat-ce", srv.URL); err != nil {
		t.Fatalf("GetOrCreate(ce token) error: %v", err)
	}
	if _, err := pool.GetOrCreate("glpat-ee", srv.URL); err != nil {
		t.Fatalf("GetOrCreate(ee token) error: %v", err)
	}

	if len(captured) != 2 {
		t.Fatalf("captured %d enterprise values, want 2", len(captured))
	}
	if captured[0] {
		t.Fatalf("CE entry enterprise = true, want false")
	}
	if !captured[1] {
		t.Fatalf("EE entry enterprise = false, want true")
	}
	if cfg.Tier != edition.Ultimate {
		t.Fatalf("shared config Tier was mutated to %v", cfg.Tier)
	}
}

// TestGetOrCreate_TierConfigOverridesDetection verifies that an explicit
// configured tier wins and no license detection runs when TierExplicit is true.
func TestGetOrCreate_TierConfigOverridesDetection(t *testing.T) {
	cases := []struct {
		name       string
		configured edition.Tier
		wantEnt    bool
	}{
		{name: "force ultimate", configured: edition.Ultimate, wantEnt: true},
		{name: "force free", configured: edition.Free, wantEnt: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// License endpoint returns the opposite of the configured tier; an
			// explicit tier must ignore it entirely.
			mux := licenseMux(func(string) (int, string) {
				if tc.configured.IsEnterprise() {
					return http.StatusForbidden, ""
				}
				return http.StatusOK, "ultimate"
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()

			cfg := testConfig(srv.URL)
			cfg.Tier = tc.configured
			cfg.TierExplicit = true

			var captured bool
			factory := func(client *gitlabclient.Client, entryCfg *config.ServerConfig) (*mcp.Server, error) {
				if entryCfg.Enterprise() != client.IsEnterprise() {
					t.Fatalf("entry config enterprise %v does not match client enterprise %v", entryCfg.Enterprise(), client.IsEnterprise())
				}
				// An explicit tier is pinned on the entry's client, so no
				// later edition probe can move it off the catalog built for
				// it (issue 1016).
				if !client.TierPinned() {
					t.Errorf("the explicit tier %s was set but not pinned on the entry's client", tc.configured)
				}
				captured = entryCfg.Enterprise()
				return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
			}

			pool := New(cfg, factory)
			if _, err := pool.GetOrCreate("glpat-forced", srv.URL); err != nil {
				t.Fatalf("GetOrCreate() error: %v", err)
			}
			if captured != tc.wantEnt {
				t.Fatalf("captured enterprise = %v, want %v", captured, tc.wantEnt)
			}
		})
	}
}

// TestGetOrCreate_SameToken verifies GetOrCreate when same token.
func TestGetOrCreate_SameToken(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	srv1, err := pool.GetOrCreate("glpat-same", stubGitLabBase)
	if err != nil {
		t.Fatalf("first GetOrCreate() error: %v", err)
	}

	srv2, err := pool.GetOrCreate("glpat-same", stubGitLabBase)
	if err != nil {
		t.Fatalf("second GetOrCreate() error: %v", err)
	}

	if srv1 != srv2 {
		t.Error("expected same *mcp.Server pointer for the same token")
	}
	if pool.Size() != 1 {
		t.Errorf("pool.Size() = %d, want 1", pool.Size())
	}
}

// TestGetOrCreate_DifferentTokens verifies GetOrCreate when different tokens.
func TestGetOrCreate_DifferentTokens(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	srv1, err := pool.GetOrCreate("glpat-token-a", stubGitLabBase)
	if err != nil {
		t.Fatalf("GetOrCreate(token-a) error: %v", err)
	}

	srv2, err := pool.GetOrCreate("glpat-token-b", stubGitLabBase)
	if err != nil {
		t.Fatalf("GetOrCreate(token-b) error: %v", err)
	}

	if srv1 == srv2 {
		t.Error("expected different *mcp.Server pointers for different tokens")
	}
	if pool.Size() != 2 {
		t.Errorf("pool.Size() = %d, want 2", pool.Size())
	}
}

// TestGetOrCreate_LRUEviction verifies GetOrCreate when lru eviction.
func TestGetOrCreate_LRUEviction(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithMaxSize(2))

	// fill the pool
	_, err := pool.GetOrCreate("token-1", stubGitLabBase)
	if err != nil {
		t.Fatalf("GetOrCreate(token-1) error: %v", err)
	}
	_, err = pool.GetOrCreate("token-2", stubGitLabBase)
	if err != nil {
		t.Fatalf("GetOrCreate(token-2) error: %v", err)
	}

	// this should evict token-1 (LRU)
	_, err = pool.GetOrCreate("token-3", stubGitLabBase)
	if err != nil {
		t.Fatalf("GetOrCreate(token-3) error: %v", err)
	}

	if pool.Size() != 2 {
		t.Errorf("pool.Size() = %d, want 2 after eviction", pool.Size())
	}

	// token-1 should have been evicted — re-requesting creates a new entry
	srv1, err := pool.GetOrCreate("token-1", stubGitLabBase)
	if err != nil {
		t.Fatalf("GetOrCreate(token-1) re-create error: %v", err)
	}
	if srv1 == nil {
		t.Fatal("GetOrCreate(token-1) returned nil after eviction + re-create")
	}
	// Now token-2 should be evicted (it was LRU after token-3 and token-1 accesses)
	if pool.Size() != 2 {
		t.Errorf("pool.Size() = %d, want 2", pool.Size())
	}
}

// TestGetOrCreate_LRUPromotes verifies GetOrCreate when lru promotes.
func TestGetOrCreate_LRUPromotes(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithMaxSize(2))

	_, _ = pool.GetOrCreate("token-a", stubGitLabBase)
	_, _ = pool.GetOrCreate("token-b", stubGitLabBase)

	// Re-access token-a to promote it in LRU
	_, _ = pool.GetOrCreate("token-a", stubGitLabBase)

	// Adding token-c should evict token-b (now LRU), not token-a
	_, _ = pool.GetOrCreate("token-c", stubGitLabBase)

	if pool.Size() != 2 {
		t.Fatalf("pool.Size() = %d, want 2", pool.Size())
	}

	// Verify token-a still returns the same cached entry (not evicted)
	srvA1, _ := pool.GetOrCreate("token-a", stubGitLabBase)
	srvA2, _ := pool.GetOrCreate("token-a", stubGitLabBase)
	if srvA1 != srvA2 {
		t.Error("token-a should still be in pool after LRU promotion")
	}
}

// TestGetOrCreate_Concurrent verifies GetOrCreate when concurrent.
func TestGetOrCreate_Concurrent(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithMaxSize(20))

	tokens := []string{
		"tok-1", "tok-2", "tok-3", "tok-4", "tok-5",
		"tok-6", "tok-7", "tok-8", "tok-9", "tok-10",
	}

	var wg sync.WaitGroup
	for i := range 100 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			token := tokens[idx%len(tokens)]
			srv, err := pool.GetOrCreate(token, stubGitLabBase)
			if err != nil {
				t.Errorf("concurrent GetOrCreate() error: %v", err)
				return
			}
			if srv == nil {
				t.Error("concurrent GetOrCreate() returned nil")
			}
		}(i)
	}
	wg.Wait()

	if pool.Size() != 10 {
		t.Errorf("pool.Size() = %d, want 10", pool.Size())
	}
}

// TestClose verifies Close.
func TestClose(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	_, _ = pool.GetOrCreate("token-1", stubGitLabBase)
	_, _ = pool.GetOrCreate("token-2", stubGitLabBase)

	pool.Close()

	if pool.Size() != 0 {
		t.Errorf("pool.Size() = %d after Close(), want 0", pool.Size())
	}
}

// TestTokenHash verifies TokenHash.
func TestTokenHash(t *testing.T) {
	hash1 := tokenHash("glpat-abc123")
	hash2 := tokenHash("glpat-abc123")
	hash3 := tokenHash("glpat-xyz789")

	if hash1 != hash2 {
		t.Error("same token should produce same hash")
	}
	if hash1 == hash3 {
		t.Error("different tokens should produce different hashes")
	}
	if len(hash1) != 64 {
		t.Errorf("hash length = %d, want 64 (SHA-256 hex)", len(hash1))
	}
}

// TestCredentialHash_NamesATokenByAHandleThatCarriesNoneOfIt covers the handle
// every log line about a client credential carries.
//
// It is the same for one token and different for another, which is all an
// operator correlates by. It is sixteen lowercase hex characters whatever the
// token is, short, empty or long, so no character of a token whose tail is not
// hex can appear in it, which is the property the token's last four
// characters lacked. And it is keyed: the plain SHA-256 of the token, which
// anyone holding a candidate token could compute and compare, is not it.
func TestCredentialHash_NamesATokenByAHandleThatCarriesNoneOfIt(t *testing.T) {
	const token = "glpat-handle-token-ZZZ9"
	handle := CredentialHash(token)

	if again := CredentialHash(token); again != handle {
		t.Errorf("CredentialHash is not stable for one token: %q then %q", handle, again)
	}
	if CredentialHash("glpat-handle-token-ZZZ8") == handle {
		t.Errorf("two tokens share the handle %q", handle)
	}
	plain := sha256.Sum256([]byte(token))
	if hex.EncodeToString(plain[:credentialHashBytes]) == handle {
		t.Errorf("the handle %q is the unkeyed digest of the token, which a guess can be checked against", handle)
	}

	tests := []struct {
		name  string
		token string
	}{
		{name: "an ordinary token", token: token},
		{name: "an empty token", token: ""},
		{name: "a token of four characters or fewer", token: "ZZZ9"},
		{name: "a long token", token: strings.Repeat("Z", 4096) + "ZZZ9"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CredentialHash(tt.token)
			if len(got) != 2*credentialHashBytes {
				t.Errorf("CredentialHash(%d characters) has %d characters, want %d", len(tt.token), len(got), 2*credentialHashBytes)
			}
			if strings.Trim(got, "0123456789abcdef") != "" {
				t.Errorf("CredentialHash(%d characters) = %q, not lowercase hex", len(tt.token), got)
			}
			if strings.Contains(got, "ZZZ9") {
				t.Errorf("CredentialHash(%d characters) = %q carries the token's tail", len(tt.token), got)
			}
		})
	}
}

// TestInsertEntry_TheCreatedEntryLine_NamesTheTokenByItsHandle verifies the
// line written for every credential the pool accepts names it by the handle
// the gates' refusal lines use, under the field name the telemetry export
// strips, and carries no character of the token, which is what it used to
// carry four of.
func TestInsertEntry_TheCreatedEntryLine_NamesTheTokenByItsHandle(t *testing.T) {
	const token = "glpat-pooled-token-ZZZ9"
	captured := captureLogs(t)

	pool := New(testConfig(stubGitLabBase), testFactory())
	t.Cleanup(pool.Close)
	entry, err := pool.buildEntry(token, stubGitLabBase, nil)
	if err != nil {
		t.Fatalf("buildEntry(): %v", err)
	}
	if entry.credentialHash != CredentialHash(token) {
		t.Fatal("the entry carries no credential handle before insertion")
	}
	pool.insertEntry(sessionKey(token, stubGitLabBase), entry)

	record, found := captured.find("server pool: created new entry")
	if !found {
		t.Fatal("no created-entry record was logged")
	}
	handle, ok := logAttr(record, telemetry.LogFieldCredentialHash)
	if !ok {
		t.Fatalf("the created-entry line carries no %s field", telemetry.LogFieldCredentialHash)
	}
	if handle.String() != CredentialHash(token) {
		t.Errorf("%s = %q, want CredentialHash of the token, %q", telemetry.LogFieldCredentialHash, handle.String(), CredentialHash(token))
	}
	record.Attrs(func(attr slog.Attr) bool {
		if strings.Contains(attr.Value.String(), "ZZZ9") {
			t.Errorf("the created-entry line carries the token's tail in %s = %q", attr.Key, attr.Value.String())
		}
		return true
	})
}

// TestEntry_CredentialEvictionLogs_CorrelateWithoutTokenMaterial verifies that
// both credential drops name the same handle as creation, even for a short
// secret, and that competing evictions log only the entry actually removed.
func TestEntry_CredentialEvictionLogs_CorrelateWithoutTokenMaterial(t *testing.T) {
	tests := []struct {
		name    string
		message string
		evict   func(context.Context, *ServerPool, string, *Entry)
	}{
		{
			name:    "rejected credential",
			message: "server pool: gitlab rejected the credential on a call, dropping the entry",
			evict: func(_ context.Context, pool *ServerPool, key string, entry *Entry) {
				pool.evictRejectedCredential(key, entry) //nolint:contextcheck // rejected eviction has no context parameter; its background context is only for panic logging
			},
		},
		{
			name:    "below minimum",
			message: "server pool: gitlab says the credential carries neither read_api nor api, dropping the entry",
			evict: func(ctx context.Context, pool *ServerPool, key string, entry *Entry) {
				pool.evictBelowMinimum(ctx, key, entry)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, token := range []string{"glpat-pooled-token-ZZZ9", "ZZZ9", "Z9"} {
				t.Run(strconv.Itoa(len(token))+" characters", func(t *testing.T) {
					assertCredentialEvictionLogs(t, tt.message, token, tt.evict)
				})
			}
		})
	}
}

// assertCredentialEvictionLogs drives a credential's creation, concurrent
// removal and replacement against the loopback stub, then checks their logs.
func assertCredentialEvictionLogs(t *testing.T, message, token string, evict func(context.Context, *ServerPool, string, *Entry)) {
	t.Helper()
	ctx := t.Context()
	captured := captureLogs(t)
	pool := New(testConfig(stubGitLabBase), testFactory())
	t.Cleanup(pool.Close)
	entry, err := pool.GetOrCreateEntry(token, stubGitLabBase, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(): %v", err)
	}
	key := sessionKey(token, stubGitLabBase)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { evict(ctx, pool, key, entry) })
	}
	wg.Wait()

	if pool.Size() != 0 {
		t.Fatal("the credential is still pooled after eviction")
	}
	for _, logged := range []string{"server pool: created new entry", message} {
		t.Run(logged, func(t *testing.T) {
			assertCredentialLog(t, captured, logged, token, key, stubGitLabBase)
		})
	}
	record, _ := captured.find(message)
	if size, ok := logAttr(record, "pool_size"); !ok || size.Int64() != 0 {
		t.Errorf("eviction pool_size = %v, present %v; want 0", size, ok)
	}

	replacement, err := pool.GetOrCreateEntry(token, stubGitLabBase, nil)
	if err != nil {
		t.Fatalf("rebuilding the entry: %v", err)
	}
	staleLogs := captureLogs(t)
	evict(ctx, pool, key, entry)
	if _, found := staleLogs.find(message); found {
		t.Error("an eviction of the old entry logged dropping its replacement")
	}
	if pool.entries[key] != replacement {
		t.Error("an eviction of the old entry removed its replacement")
	}
}

// assertCredentialLog checks the whole record for credential material as well
// as the exact handle field, whose name makes telemetry remove it on export.
func assertCredentialLog(t *testing.T, captured *capturedRecords, message, token, key, gitlabURL string) {
	t.Helper()
	tail := token[max(0, len(token)-4):]
	captured.mu.Lock()
	defer captured.mu.Unlock()
	count := 0
	for _, record := range captured.records {
		if record.Message != message {
			continue
		}
		count++
		if handle, ok := logAttr(record, telemetry.LogFieldCredentialHash); !ok || handle.String() != CredentialHash(token) {
			t.Errorf("%s: credential handle is absent or differs from the creation handle", message)
		}
		if url, ok := logAttr(record, "gitlab_url"); !ok || url.String() != gitlabURL {
			t.Errorf("%s: gitlab_url = %v, present %v; want %s", message, url, ok, gitlabURL)
		}
		record.Attrs(func(attr slog.Attr) bool {
			value := attr.Value.String()
			if strings.Contains(value, token) || strings.Contains(value, tail) || strings.Contains(value, tokenHash(token)) || strings.Contains(value, key) {
				t.Errorf("%s: %s contains credential material or an unkeyed digest", message, attr.Key)
			}
			return true
		})
	}
	if count != 1 {
		t.Errorf("%s: logged %d records, want exactly one", message, count)
	}
}

// The lines the pool writes about one entry and that only the test of every
// such line names, beside the fine-grained ones declared with their own tests.
const (
	createdEntryLog       = "server pool: created new entry"
	noUserIDLog           = "gitlab returned no user id for a pooled token"
	userUnresolvedLog     = "could not resolve the user behind a pooled token"
	rejectedOnACallLog    = "server pool: gitlab rejected the credential on a call, dropping the entry"
	keptAfterA401Log      = "server pool: gitlab refused a call with 401 and still accepts the credential, keeping the entry"
	noSlotToConfirmLog    = "server pool: no credential probe slot free to confirm a 401, keeping the entry"
	unconfirmedA401Log    = "server pool: could not confirm a 401 that named no cause, keeping the entry"
	belowMinimumLog       = "server pool: gitlab says the credential carries neither read_api nor api, dropping the entry"
	revalidationRefused   = "server pool: gitlab rejected a pooled credential, evicting entry"
	evictedInvalidLog     = "server pool: evicted invalid entry"
	revalidationNoVerdict = "server pool: token revalidation could not reach a verdict, keeping entry"
	ceilingLog            = "server pool: credential not re-checked within the ceiling, rebuilding entry"
	evictedIdleLog        = "server pool: evicted idle entry"
	evictedLRULog         = "server pool: evicted LRU entry"
	evictedSubscriberLog  = "server pool: evicted an entry that was serving a subscription"
	refusedAtInsertLog    = "server pool: dropped a new entry whose server was already unusable"
	unfinishedBuildLog    = "server pool: evicted entry whose build did not finish"
	tierNoSlotLog         = "server pool: no credential probe slot free to ask a provisional tier again; asking on the next tick"
	tierAskedAgainLog     = "server pool: asking a provisional tier again"
	tierKeptLog           = "server pool: a provisional tier was answered whole and is kept"
	tierStillLog          = "server pool: a provisional tier is still provisional; asking again later"
	tierShapeFailedLog    = "server pool: could not build the shape a provisional tier resolved to; keeping the entry and asking again"
	tierShapeRefusedLog   = "server pool: the shape a provisional tier resolved to could not take the entry; keeping it and asking again"
	tierMovedLog          = "server pool: moved an entry to the tier its re-detection resolved"
)

// provisionalEntryOver builds a pool that detects the tier against a
// self-managed stand-in whose license answers 502, and the entry of token in
// it, provisional on Free and due for its next ask. Before the drive asks the
// tier again, the stand-in answers license from then on, and factory and
// options shape the pool.
func provisionalEntryOver(t *testing.T, token string, license func(w http.ResponseWriter), factory *shapeFactory, options ...Option) (*ServerPool, *Entry, string) {
	t.Helper()
	g := newTierGitLab(t, licenseAnswer(http.StatusBadGateway, ""), "")
	pool := tierPool(t, g, factory, &evictionLog{}, options...)
	entry, _ := buildTierEntry(t, pool, g, token)
	g.set(license, "")
	makeTierDue(t, pool, entry)
	return pool, entry, g.url
}

// movedFrom returns the entry a re-detection pooled in place of entry, the
// entry of token on gitlabURL, failing the test unless one was pooled on the
// Ultimate shape.
func movedFrom(t *testing.T, pool *ServerPool, entry *Entry, gitlabURL, token string) *Entry {
	t.Helper()
	next := pooledUnder(pool, sessionKey(token, gitlabURL))
	if next == nil || next == entry || next.Config().Tier != edition.Ultimate {
		t.Fatal("the re-detection did not move the entry to the Ultimate shape")
	}
	return next
}

// entryLineCase is one way the pool comes to write about an entry: the lines
// it writes, each exactly once, and how a request, a sweep or a caller of the
// pool makes it write them.
type entryLineCase struct {
	name     string
	messages []string
	// drive builds a pool and the entry of token in it, makes the pool write
	// messages about that entry the way production does, and returns the
	// instance the entry was built for and the entry. logs are the records
	// captured meanwhile, for a drive that has to wait for a line.
	drive func(t *testing.T, logs *capturedRecords, token string) (gitlabURL string, entry *Entry)
}

// TestEntry_EveryLineAboutIt_NamesTheCreationHandleAndNoTokenMaterial verifies
// that every line the pool writes about one entry names it by the handle the
// entry was created with, the one the created-entry line writes, and by the
// instance it was built for, with whether that instance is licensed for the
// tier the entry serves: the lines of its build, of a 401 on one of its calls
// and the confirmation that follows, of a revalidation round, of a
// fine-grained token's grant read at the build and re-read after it, of a
// provisional tier asked again, kept, left provisional or moved to the shape
// it resolved to (issue 1782), and every line that ends it, for each of its
// causes, a replacement on another tier's shape included. Before issue 1761 only the
// created-entry line and the two credential drops named the handle, so an
// operator could see an entry refused on revalidation, aged past the ceiling
// or taken for a subscriber's room and not tell whose credential it was.
//
// Each line is reached through the path that writes it in production, a
// request, a refused call, a sweep's round or a caller of the pool, never by
// calling the function that logs, and the below-minimum drop through each of
// its three callers. Each is held, for a long token and for a four- and a
// two-character one, to exactly one record, and to carrying in no value the
// token, its last four characters, its unkeyed digest or the pool key.
//
//nolint:maintidx // one table of drives, one per way the pool writes about an entry; splitting it would scatter the list the test exists to hold in one place.
func TestEntry_EveryLineAboutIt_NamesTheCreationHandleAndNoTokenMaterial(t *testing.T) {
	cases := []entryLineCase{
		{name: "the entry is created", messages: []string{createdEntryLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			_, entry := entryOver(t, testConfig(g.URL), token)
			return g.URL, entry
		}},
		{name: "the user behind it has no id", messages: []string{noUserIDLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte("{}"))
			}))
			t.Cleanup(srv.Close)
			_, entry := entryOver(t, testConfig(srv.URL), token)
			return srv.URL, entry
		}},
		{name: "the user behind it is not resolved", messages: []string{userUnresolvedLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			g.userStatus.Store(http.StatusInternalServerError)
			_, entry := entryOver(t, testConfig(g.URL), token)
			return g.URL, entry
		}},
		{name: "a 401 names the credential", messages: []string{rejectedOnACallLog}, drive: func(t *testing.T, logs *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, expiredTokenBody)
			_, entry := entryOver(t, testConfig(g.URL), token)
			return g.URL, approveAndAwait(t, logs, entry, rejectedOnACallLog)
		}},
		{name: "a 401 is confirmed as a refusal", messages: []string{rejectedOnACallLog}, drive: func(t *testing.T, logs *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			_, entry := entryOver(t, testConfig(g.URL), token)
			g.userStatus.Store(http.StatusUnauthorized)
			return g.URL, approveAndAwait(t, logs, entry, rejectedOnACallLog)
		}},
		{name: "a 401 is confirmed as a permission refusal", messages: []string{keptAfterA401Log}, drive: func(t *testing.T, logs *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			_, entry := entryOver(t, testConfig(g.URL), token)
			return g.URL, approveAndAwait(t, logs, entry, keptAfterA401Log)
		}},
		{name: "a 401 finds no probe slot free", messages: []string{noSlotToConfirmLog}, drive: func(t *testing.T, logs *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			pool, entry := entryOver(t, testConfig(g.URL), token)
			takeEveryProbeSlot(t, pool)
			return g.URL, approveAndAwait(t, logs, entry, noSlotToConfirmLog)
		}},
		{name: "a 401 is not confirmed", messages: []string{unconfirmedA401Log}, drive: func(t *testing.T, logs *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			_, entry := entryOver(t, testConfig(g.URL), token)
			g.userStatus.Store(http.StatusInternalServerError)
			return g.URL, approveAndAwait(t, logs, entry, unconfirmedA401Log)
		}},
		{name: "a 401 is confirmed below the minimum", messages: []string{belowMinimumLog}, drive: func(t *testing.T, logs *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			_, entry := entryOver(t, testConfig(g.URL), token)
			refuseTheProbeForScope(g)
			return g.URL, approveAndAwait(t, logs, entry, belowMinimumLog)
		}},
		{name: "a revalidation finds it below the minimum", messages: []string{belowMinimumLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			pool, entry := entryOver(t, testConfig(g.URL), token)
			refuseTheProbeForScope(g)
			pool.revalidateAll(t.Context())
			return g.URL, entry
		}},
		{name: "a revalidation learns its kind below the minimum", messages: []string{belowMinimumLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newBelowMinimumGitLab(t)
			cfg := testConfig(g.URL)
			cfg.IgnoreScopes = false
			pool, entry := entryOver(t, cfg, token)
			g.answer("read_user")
			pool.revalidateAll(t.Context())
			return g.URL, entry
		}},
		{name: "a revalidation is refused", messages: []string{revalidationRefused, evictedInvalidLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			pool, entry := entryOver(t, testConfig(g.URL), token)
			g.userStatus.Store(http.StatusUnauthorized)
			pool.revalidateAll(t.Context())
			return g.URL, entry
		}},
		{name: "a revalidation reaches no verdict", messages: []string{revalidationNoVerdict}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			pool, entry := entryOver(t, testConfig(g.URL), token)
			g.userStatus.Store(http.StatusInternalServerError)
			pool.revalidateAll(t.Context())
			return g.URL, entry
		}},
		{name: "its credential passes the ceiling", messages: []string{ceilingLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			pool, entry := entryOver(t, testConfig(g.URL), token)
			pool.mu.Lock()
			entry.lastValidated = time.Now().Add(-2 * pool.maxCredentialAge)
			pool.mu.Unlock()
			if rebuilt, err := pool.GetOrCreateEntry(token, g.URL, nil); err != nil || rebuilt == entry {
				t.Fatalf("GetOrCreateEntry past the ceiling = %p, %v; want a rebuilt entry", rebuilt, err)
			}
			return g.URL, entry
		}},
		{name: "it goes idle", messages: []string{evictedIdleLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			pool, entry := entryOver(t, testConfig(g.URL), token, WithIdleTimeout(time.Minute))
			pool.mu.Lock()
			entry.lastUsed = time.Now().Add(-time.Hour)
			pool.mu.Unlock()
			pool.evictIdle()
			return g.URL, entry
		}},
		{name: "a full pool takes it", messages: []string{evictedLRULog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			pool, entry := entryOver(t, testConfig(g.URL), token, WithMaxSize(1))
			mustGetOrCreate(t, pool, "glpat-the-next-credential", g.URL)
			return g.URL, entry
		}},
		{name: "a full pool takes it while it serves a subscription", messages: []string{evictedSubscriberLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			pool, entry := entryOver(t, testConfig(g.URL), token, WithMaxSize(1), WithInUse(func(*Entry) bool { return true }))
			mustGetOrCreate(t, pool, "glpat-the-next-credential", g.URL)
			return g.URL, entry
		}},
		{name: "its insertion is refused", messages: []string{refusedAtInsertLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			_, entry := entryOver(t, testConfig(g.URL), token, WithOnInsert(func(*Entry) bool { return false }))
			return g.URL, entry
		}},
		{name: "its server's build does not finish", messages: []string{unfinishedBuildLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newRefusingGitLab(t, plainUnauthorizedBody)
			pool, entry := entryOver(t, testConfig(g.URL), token)
			if !pool.EvictServer(entry.Server()) {
				t.Fatal("EvictServer found no entry served by the entry's own server")
			}
			return g.URL, entry
		}},
		{name: "a fine-grained grant is read at the build", messages: []string{phaseBEntryLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newFineGrainedGitLab(t)
			_, entry := entryOver(t, fineGrainedConfig(g), token)
			return g.server.URL, entry
		}},
		{name: "a fine-grained grant is not evaluated at the build", messages: []string{phaseAEntryLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newFineGrainedGitLab(t)
			g.setVersion(releaseOutsideTheTable)
			_, entry := entryOver(t, fineGrainedConfig(g), token)
			return g.server.URL, entry
		}},
		{name: "a fine-grained re-read moves it", messages: []string{rereadMovedLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newFineGrainedGitLab(t)
			pool, entry := entryOver(t, fineGrainedConfig(g), token)
			g.setVersion(releaseOutsideTheTable)
			pool.revalidateAll(t.Context())
			return g.server.URL, entry
		}},
		{name: "a fine-grained re-read cannot be used", messages: []string{rereadKeptLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newFineGrainedGitLab(t)
			pool, entry := entryOver(t, fineGrainedConfig(g), token)
			g.setVersion("")
			pool.revalidateAll(t.Context())
			return g.server.URL, entry
		}},
		{name: "a revalidation learns it is fine-grained", messages: []string{kindLearnedLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newFineGrainedGitLab(t)
			g.selfStatus.Store(http.StatusBadGateway)
			pool, entry := entryOver(t, fineGrainedConfig(g), token)
			g.selfStatus.Store(0)
			pool.revalidateAll(t.Context())
			return g.server.URL, entry
		}},
		{name: "it is created on a provisional tier", messages: []string{createdEntryLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			_, entry, gitlabURL := provisionalEntryOver(t, token, licenseAnswer(http.StatusBadGateway, ""), &shapeFactory{})
			return gitlabURL, entry
		}},
		{name: "its provisional tier finds no probe slot free", messages: []string{tierNoSlotLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			pool, entry, gitlabURL := provisionalEntryOver(t, token, licenseAnswer(http.StatusBadGateway, ""), &shapeFactory{})
			takeEveryProbeSlot(t, pool)
			pool.redetectDueTiers(t.Context())
			return gitlabURL, entry
		}},
		{name: "its provisional tier is still provisional", messages: []string{tierAskedAgainLog, tierStillLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			pool, entry, gitlabURL := provisionalEntryOver(t, token, licenseAnswer(http.StatusBadGateway, ""), &shapeFactory{})
			pool.redetectDueTiers(t.Context())
			return gitlabURL, entry
		}},
		{name: "its provisional tier is answered whole", messages: []string{tierAskedAgainLog, tierKeptLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			pool, entry, gitlabURL := provisionalEntryOver(t, token, licenseAnswer(http.StatusForbidden, ""), &shapeFactory{})
			pool.redetectDueTiers(t.Context())
			return gitlabURL, entry
		}},
		{name: "the shape its tier resolved to cannot be built", messages: []string{tierShapeFailedLog, tierStillLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			factory := &shapeFactory{}
			pool, entry, gitlabURL := provisionalEntryOver(t, token, licenseAnswer(http.StatusOK, "ultimate"), factory)
			factory.breaks(errors.New("the shape could not be built"))
			pool.redetectDueTiers(t.Context())
			return gitlabURL, entry
		}},
		{name: "the shape its tier resolved to refuses it", messages: []string{tierShapeRefusedLog, tierStillLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			var inserts atomic.Int64
			pool, entry, gitlabURL := provisionalEntryOver(t, token, licenseAnswer(http.StatusOK, "ultimate"), &shapeFactory{},
				WithOnInsert(func(*Entry) bool { return inserts.Add(1) == 1 }))
			pool.redetectDueTiers(t.Context())
			return gitlabURL, entry
		}},
		// The three below name the replacement: it serves the tier the
		// re-detection resolved, and whether the instance is licensed is that
		// tier's, not the provisional one the entry was built on.
		{name: "it is moved to the tier its re-detection resolved", messages: []string{tierMovedLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			pool, entry, gitlabURL := provisionalEntryOver(t, token, licenseAnswer(http.StatusOK, "ultimate"), &shapeFactory{})
			pool.redetectDueTiers(t.Context())
			return gitlabURL, movedFrom(t, pool, entry, gitlabURL, token)
		}},
		{name: "a 401 handed to the entry it replaced ends the replacement", messages: []string{rejectedOnACallLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			pool, entry, gitlabURL := provisionalEntryOver(t, token, licenseAnswer(http.StatusOK, "ultimate"), &shapeFactory{})
			pool.redetectDueTiers(t.Context())
			next := movedFrom(t, pool, entry, gitlabURL, token)
			entry.rejected.Store(true)
			pool.evictRejectedCredential(sessionKey(token, gitlabURL), entry)
			return gitlabURL, next
		}},
		{name: "a revalidation of the entry it replaced finds it below the minimum", messages: []string{belowMinimumLog}, drive: func(t *testing.T, _ *capturedRecords, token string) (string, *Entry) {
			t.Helper()
			g := newTierGitLab(t, licenseAnswer(http.StatusBadGateway, ""), "")
			pool := tierPool(t, g, &shapeFactory{}, &evictionLog{})
			entry, key := buildTierEntry(t, pool, g, token)
			g.set(licenseAnswer(http.StatusOK, "ultimate"), "")
			makeTierDue(t, pool, entry)
			pool.redetectDueTiers(t.Context())
			next := movedFrom(t, pool, entry, g.url, token)
			g.selfScopes.Store(&[]string{"read_user"})
			pool.revalidateEntry(t.Context(), key, entry)
			return g.url, next
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, token := range []string{"glpat-pooled-token-ZZZ9", "ZZZ9", "Z9"} {
				t.Run(strconv.Itoa(len(token))+" characters", func(t *testing.T) {
					captured := captureLogs(t)
					gitlabURL, entry := tc.drive(t, captured, token)
					if entry.credentialHash != CredentialHash(token) {
						t.Fatalf("the entry was created with the handle %q, want CredentialHash of its token", entry.credentialHash)
					}
					for _, message := range tc.messages {
						t.Run(message, func(t *testing.T) {
							assertEntryLine(t, captured, message, token, gitlabURL, entry)
						})
					}
				})
			}
		})
	}
}

// entryOver builds a pool with cfg and options and the entry of token on the
// instance cfg names, failing the test if it cannot.
func entryOver(t *testing.T, cfg *config.Config, token string, options ...Option) (*ServerPool, *Entry) {
	t.Helper()
	pool := New(cfg, testFactory(), options...)
	t.Cleanup(pool.Close)
	entry, err := pool.GetOrCreateEntry(token, cfg.GitLabURL, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(): %v", err)
	}
	return pool, entry
}

// fineGrainedConfig is the configuration a pool over the fine-grained
// stand-in is built with: its instance, and the token asked about.
func fineGrainedConfig(g *fineGrainedGitLab) *config.Config {
	cfg := testConfig(g.server.URL)
	cfg.IgnoreScopes = false
	return cfg
}

// refuseTheProbeForScope makes g answer the credential probe as it answers a
// token carrying no scope GET /api/v4/user takes: 403 insufficient_scope.
func refuseTheProbeForScope(g *refusingGitLab) {
	body := insufficientScopeBody
	g.userBody.Store(&body)
	g.userStatus.Store(http.StatusForbidden)
}

// approveAndAwait makes the call the refusing stand-in refuses, with the
// entry's own client, so the 401 reaches the pool the way every tool call's
// does, and waits for logs to hold message about the entry: the pool acts on
// a 401 off the calling goroutine, and two of the lines it may write are the
// only trace of what it did.
func approveAndAwait(t *testing.T, logs *capturedRecords, entry *Entry, message string) *Entry {
	t.Helper()
	approve(t, entry)
	awaitCondition(t, "the pool writing "+message, func() bool {
		return len(linesAbout(logs, message, entry.Config().GitLabURL)) > 0
	})
	return entry
}

// fillProbeSlots takes every probe slot of pool that is still free and returns
// how many it took. It stops when a send would block rather than after a fixed
// count: a slot something else still holds, such as one a broken build never
// gave back, must not turn the arrangement into a hang. It calls nothing on a
// testing.T, so a stand-in's handler may run it.
func fillProbeSlots(pool *ServerPool) int {
	taken := 0
	for {
		select {
		case pool.probes <- struct{}{}:
			taken++
		default:
			return taken
		}
	}
}

// takeEveryProbeSlot is [fillProbeSlots] on the test goroutine, giving the
// slots it took back when the test ends.
func takeEveryProbeSlot(t *testing.T, pool *ServerPool) {
	t.Helper()
	taken := fillProbeSlots(pool)
	t.Cleanup(func() {
		for range taken {
			<-pool.probes
		}
	})
}

// linesAbout returns the captured records carrying message and naming
// gitlabURL, so a line another test's pool writes on an instance of its own
// is never counted.
func linesAbout(captured *capturedRecords, message, gitlabURL string) []slog.Record {
	captured.mu.Lock()
	defer captured.mu.Unlock()
	var lines []slog.Record
	for _, record := range captured.records {
		if url, _ := logAttr(record, "gitlab_url"); record.Message == message && url.String() == gitlabURL {
			lines = append(lines, record)
		}
	}
	return lines
}

// assertEntryLine holds the line message written about entry, the entry of
// token on gitlabURL, to being written once, naming the handle the entry was
// created with and whether the instance is licensed for the tier entry
// serves, and to carrying in no value the token, its last four characters, its
// unkeyed digest or the pool key. Where a created-entry line was written on
// the same instance, the handle is also one of those it names: an insertion
// the pool refused writes none.
func assertEntryLine(t *testing.T, captured *capturedRecords, message, token, gitlabURL string, entry *Entry) {
	t.Helper()
	lines := linesAbout(captured, message, gitlabURL)
	if len(lines) != 1 {
		t.Fatalf("%d records of %q about the entry, want exactly one", len(lines), message)
	}
	record := lines[0]
	created := entry.credentialHash
	handle, ok := logAttr(record, telemetry.LogFieldCredentialHash)
	if !ok || handle.String() != created {
		t.Errorf("%s = %v, present %v; want the creation handle %q", telemetry.LogFieldCredentialHash, handle, ok, created)
	}
	if enterprise, named := logAttr(record, "enterprise"); !named || enterprise.Kind() != slog.KindBool || enterprise.Bool() != entry.Config().Enterprise() {
		t.Errorf("enterprise = %v, present %v; want %t, the tier the entry serves", enterprise, named, entry.Config().Enterprise())
	}
	var namedAtCreation []string
	for _, line := range linesAbout(captured, createdEntryLog, gitlabURL) {
		named, _ := logAttr(line, telemetry.LogFieldCredentialHash)
		namedAtCreation = append(namedAtCreation, named.String())
	}
	if len(namedAtCreation) > 0 && !slices.Contains(namedAtCreation, handle.String()) {
		t.Errorf("the handle %q is none of those the created-entry lines wrote, %q", handle.String(), namedAtCreation)
	}
	tail := token[max(0, len(token)-4):]
	key := sessionKey(token, gitlabURL)
	record.Attrs(func(attr slog.Attr) bool {
		value := attr.Value.String()
		for _, material := range []string{token, tail, tokenHash(token), key} {
			if strings.Contains(value, material) {
				t.Errorf("%s = %q carries credential material or an unkeyed digest", attr.Key, value)
			}
		}
		return true
	})
}

// TestWithMaxSize verifies WithMaxSize.
func TestWithMaxSize(t *testing.T) {
	cfg := testConfig(stubGitLabBase)

	pool := New(cfg, testFactory(), WithMaxSize(5))
	if pool.maxSize != 5 {
		t.Errorf("maxSize = %d, want 5", pool.maxSize)
	}

	// Zero/negative values should be ignored
	pool2 := New(cfg, testFactory(), WithMaxSize(0))
	if pool2.maxSize != defaultMaxSize {
		t.Errorf("maxSize = %d with zero, want default %d", pool2.maxSize, defaultMaxSize)
	}

	pool3 := New(cfg, testFactory(), WithMaxSize(-1))
	if pool3.maxSize != defaultMaxSize {
		t.Errorf("maxSize = %d with -1, want default %d", pool3.maxSize, defaultMaxSize)
	}
}

// TestWithRevalidateInterval verifies that the revalidation interval can be
// configured via the option.
func TestWithRevalidateInterval(t *testing.T) {
	cfg := testConfig(stubGitLabBase)

	pool := New(cfg, testFactory(), WithRevalidateInterval(5*time.Minute))
	if pool.revalidateInterval != 5*time.Minute {
		t.Errorf("revalidateInterval = %v, want 5m", pool.revalidateInterval)
	}

	// Zero disables revalidation
	pool2 := New(cfg, testFactory(), WithRevalidateInterval(0))
	if pool2.revalidateInterval != 0 {
		t.Errorf("revalidateInterval = %v with zero, want 0", pool2.revalidateInterval)
	}
}

// TestPoolEntry_TimestampFields verifies that new pool entries have
// createdAt and lastValidated set to a recent time.
func TestPoolEntry_TimestampFields(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	before := time.Now()
	_, err := pool.GetOrCreate("token-time", stubGitLabBase)
	if err != nil {
		t.Fatalf("GetOrCreate() error: %v", err)
	}
	after := time.Now()

	key := sessionKey("token-time", stubGitLabBase)
	pool.mu.RLock()
	entry := pool.entries[key]
	pool.mu.RUnlock()

	if entry.createdAt.Before(before) || entry.createdAt.After(after) {
		t.Errorf("createdAt %v not between %v and %v", entry.createdAt, before, after)
	}
	if entry.lastValidated.Before(before) || entry.lastValidated.After(after) {
		t.Errorf("lastValidated %v not between %v and %v", entry.lastValidated, before, after)
	}
}

// TestStartRevalidation_NilContext verifies that StartRevalidation
// handles nil context gracefully by substituting context.Background().
func TestStartRevalidation_NilContext(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithRevalidateInterval(0))

	// Should not panic — nil ctx is replaced with context.Background()
	pool.StartRevalidation(nil) //nolint:staticcheck // SA1012: the nil context is the input the guard under test exists for
}

// TestStartRevalidation_DisabledWithZeroInterval verifies that
// StartRevalidation returns immediately when interval is zero.
//
// Zero is the documented way to turn the periodic check off, so it has to reach
// the disabled branch and not the one that builds a ticker from it: time.NewTicker
// panics on a non-positive interval, and the panic would be raised inside the
// sweep goroutine where recoverSweep catches it. Nothing would be logged as a
// failure that a caller could notice, and revalidation would simply never run
// on a deployment that had not asked for that. The started line is therefore
// asserted absent as well as the disabled line present: returning quietly is
// what both branches look like from here.
func TestStartRevalidation_DisabledWithZeroInterval(t *testing.T) {
	captured := captureLogs(t)
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithRevalidateInterval(0))

	ctx := t.Context()

	// Should not panic and return immediately
	pool.StartRevalidation(ctx)

	if _, found := captured.find("server pool: starting token revalidation"); found {
		t.Error("a zero interval started the revalidation sweeper: zero was read as an interval rather than as disabled")
	}
	if _, found := captured.find("server pool: token revalidation disabled"); !found {
		t.Error(`no "server pool: token revalidation disabled" record was logged`)
	}
}

// TestStartRevalidation_CancelledContext verifies that the revalidation
// goroutine stops when the context is cancelled.
func TestStartRevalidation_CancelledContext(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithRevalidateInterval(50*time.Millisecond))

	ctx, cancel := context.WithCancel(context.Background())
	pool.StartRevalidation(ctx)

	// Let it run briefly then cancel
	time.Sleep(10 * time.Millisecond)
	cancel()

	// Give goroutine time to exit cleanly
	time.Sleep(100 * time.Millisecond)
}

// TestGetOrCreate_FactoryError_ReturnsError verifies GetOrCreate returns error with factory error.
//
// The base URL is the loopback stub rather than a plausible-looking hostname,
// and that is worth five seconds of every run of this package. Every build runs
// the credential probe before it reaches the factory, and against an address
// nothing answers that probe spends the whole of [credentialCheckTimeout]
// waiting for a verdict that will never arrive.
//
// Nothing the test asserts changes: verifyCredential rejects on an explicit 401
// or 403 and on nothing else, so the stub's 200 and the timed-out dial are the
// same verdict — no rejection — and the build proceeds to the factory either
// way. What is left is the claim itself, that a factory error reaches the
// caller and leaves no entry behind.
//
// It also removes a dependency on the machine, which is the same reason
// [stubGitLabBase] exists at all: the probe's outcome against a name this
// repository does not control is whatever the runner's resolver and network
// decide, and a host answering that name 401 would fail this test for a reason
// that has nothing to do with the factory.
func TestGetOrCreate_FactoryError_ReturnsError(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	factoryErr := errors.New("catalog unavailable")
	pool := New(cfg, func(_ *gitlabclient.Client, _ *config.ServerConfig) (*mcp.Server, error) {
		return nil, factoryErr
	})

	server, err := pool.GetOrCreate("token", cfg.GitLabURL)
	if err == nil {
		t.Fatal("GetOrCreate() error = nil, want error")
	}
	if server != nil {
		t.Fatalf("GetOrCreate() server = %v, want nil", server)
	}
	if !strings.Contains(err.Error(), factoryErr.Error()) {
		t.Fatalf("GetOrCreate() error = %q, want factory error", err)
	}
	if pool.Size() != 0 {
		t.Fatalf("pool.Size() = %d, want 0 after factory error", pool.Size())
	}
	if stats := pool.Stats(); stats.CurrentSize != 0 {
		t.Fatalf("pool.Stats().CurrentSize = %d, want 0 after factory error", stats.CurrentSize)
	}
}

// TestGetOrCreate_NilFactory_ReturnsError verifies GetOrCreate returns error with nil factory.
func TestGetOrCreate_NilFactory_ReturnsError(t *testing.T) {
	cfg := testConfig("https://gitlab.example.com")
	pool := New(cfg, nil)

	server, err := pool.GetOrCreate("token", cfg.GitLabURL)
	if err == nil {
		t.Fatal("GetOrCreate() error = nil, want error")
	}
	if server != nil {
		t.Fatalf("GetOrCreate() server = %v, want nil", server)
	}
	if !strings.Contains(err.Error(), "server factory is nil") {
		t.Fatalf("GetOrCreate() error = %q, want server factory error", err)
	}
	if pool.Size() != 0 {
		t.Fatalf("pool.Size() = %d, want 0 after nil factory error", pool.Size())
	}
	if stats := pool.Stats(); stats.CurrentSize != 0 {
		t.Fatalf("pool.Stats().CurrentSize = %d, want 0 after nil factory error", stats.CurrentSize)
	}
}

// TestEvictByKey verifies that evictByKey removes the specified entry
// and not others.
func TestEvictByKey(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	_, _ = pool.GetOrCreate("token-keep", stubGitLabBase)
	_, _ = pool.GetOrCreate("token-evict", stubGitLabBase)

	if pool.Size() != 2 {
		t.Fatalf("pool.Size() = %d, want 2", pool.Size())
	}
	key := sessionKey("token-evict", stubGitLabBase)
	pool.evictByKey(key)

	if pool.Size() != 1 {
		t.Errorf("pool.Size() = %d after eviction, want 1", pool.Size())
	}

	// Evicting a nonexistent key is a no-op
	pool.evictByKey("nonexistent-key")
	if pool.Size() != 1 {
		t.Errorf("pool.Size() = %d after noop eviction, want 1", pool.Size())
	}
}

// TestInsertEntry_ExistingEntry verifies the slow-path double-check branch
// deterministically without depending on goroutine scheduling: when a key is
// already present, insertEntry returns the stored server (discarding the freshly
// built one), records a cache hit, and moves the existing entry to the LRU front.
func TestInsertEntry_ExistingEntry(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithMaxSize(20))

	existingKey := "existing"
	otherKey := "other"
	existingServer := mcp.NewServer(&mcp.Implementation{Name: "existing", Version: "0.0.0"}, nil)
	otherServer := mcp.NewServer(&mcp.Implementation{Name: "other", Version: "0.0.0"}, nil)

	pool.mu.Lock()
	existingElement := pool.lru.PushBack(existingKey)
	otherElement := pool.lru.PushFront(otherKey)
	pool.entries[existingKey] = &Entry{server: existingServer, element: existingElement}
	pool.entries[otherKey] = &Entry{server: otherServer, element: otherElement}
	pool.mu.Unlock()

	// A concurrent builder lost the race: its freshly built server must be
	// discarded in favor of the already-stored one.
	rebuilt := mcp.NewServer(&mcp.Implementation{Name: "rebuilt", Version: "0.0.0"}, nil)
	entry := pool.insertEntry(existingKey, &Entry{server: rebuilt})

	if entry.Server() != existingServer {
		t.Fatal("insertEntry() returned the rebuilt server; want the existing cached server")
	}

	pool.mu.Lock()
	missingEntry, missingOK := pool.existingEntryLocked("missing")
	pool.mu.Unlock()
	if missingOK || missingEntry != nil {
		t.Fatalf("existingEntryLocked(missing) = (%v, %v), want (nil, false)", missingEntry, missingOK)
	}
	if front := pool.lru.Front(); front == nil || front.Value != existingKey {
		t.Fatalf("front LRU key = %v, want %s", front, existingKey)
	}
	if size := pool.Size(); size != 2 {
		t.Fatalf("pool.Size() = %d, want 2 (rebuilt entry discarded)", size)
	}
	// insertEntry counts nothing. It is only reached from the slow path in
	// GetOrCreate, where the miss has already been charged, so counting a hit
	// here as well would make one call show up as both and Hits plus Misses
	// would stop being the number of calls. This test drives insertEntry
	// directly, so no counter should have moved at all.
	if stats := pool.Stats(); stats.Hits != 0 || stats.Misses != 0 {
		t.Fatalf("Hits = %d, Misses = %d; insertEntry must not touch the counters", stats.Hits, stats.Misses)
	}
}

// TestDefaultRevalidateInterval verifies that the default revalidation
// interval is 15 minutes.
func TestDefaultRevalidateInterval(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())
	if pool.revalidateInterval != DefaultRevalidateInterval {
		t.Errorf("default revalidateInterval = %v, want %v", pool.revalidateInterval, DefaultRevalidateInterval)
	}
}

// TestDefaultDurations_HoldTheRegistersValues verifies the two durations this
// package keeps as pinned copies of the tenant policy register's values
// (ADM-009 and POL-004) against the register rather than against themselves:
// a copy that collapsed to zero would turn revalidation or idle eviction off
// by default, and a test comparing the pool's field with the same constant
// that set it would pass on it.
func TestDefaultDurations_HoldTheRegistersValues(t *testing.T) {
	if DefaultRevalidateInterval != tenancy.RevalidateInterval {
		t.Errorf("DefaultRevalidateInterval = %v, want the register's %v", DefaultRevalidateInterval, tenancy.RevalidateInterval)
	}
	if DefaultIdleTimeout != tenancy.PoolIdleTimeout {
		t.Errorf("DefaultIdleTimeout = %v, want the register's %v", DefaultIdleTimeout, tenancy.PoolIdleTimeout)
	}
}

// TestStats_HitsAndMisses verifies that Stats tracks cache hits and misses.
func TestStats_HitsAndMisses(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	// First call → miss
	_, _ = pool.GetOrCreate("token-a", stubGitLabBase)
	s := pool.Stats()
	if s.Misses != 1 {
		t.Errorf("Misses = %d after first GetOrCreate, want 1", s.Misses)
	}
	if s.Hits != 0 {
		t.Errorf("Hits = %d after first GetOrCreate, want 0", s.Hits)
	}

	// Second call with same token → hit
	_, _ = pool.GetOrCreate("token-a", stubGitLabBase)
	s = pool.Stats()
	if s.Hits != 1 {
		t.Errorf("Hits = %d after second GetOrCreate, want 1", s.Hits)
	}
	if s.Misses != 1 {
		t.Errorf("Misses = %d after second GetOrCreate, want 1", s.Misses)
	}

	// Third call with different token → another miss
	_, _ = pool.GetOrCreate("token-b", stubGitLabBase)
	s = pool.Stats()
	if s.Hits != 1 {
		t.Errorf("Hits = %d, want 1", s.Hits)
	}
	if s.Misses != 2 {
		t.Errorf("Misses = %d, want 2", s.Misses)
	}
}

// TestStats_Evictions verifies that LRU evictions are counted.
func TestStats_Evictions(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithMaxSize(2))

	_, _ = pool.GetOrCreate("tok-1", stubGitLabBase)
	_, _ = pool.GetOrCreate("tok-2", stubGitLabBase)
	_, _ = pool.GetOrCreate("tok-3", stubGitLabBase) // evicts tok-1

	s := pool.Stats()
	if s.Evictions != 1 {
		t.Errorf("Evictions = %d after 1 LRU eviction, want 1", s.Evictions)
	}

	_, _ = pool.GetOrCreate("tok-4", stubGitLabBase) // evicts tok-2
	s = pool.Stats()
	if s.Evictions != 2 {
		t.Errorf("Evictions = %d after 2 LRU evictions, want 2", s.Evictions)
	}
}

// TestStats_EvictByKey verifies that explicit key eviction is counted.
func TestStats_EvictByKey(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	_, _ = pool.GetOrCreate("tok-evict", stubGitLabBase)
	key := sessionKey("tok-evict", stubGitLabBase)
	pool.evictByKey(key)

	s := pool.Stats()
	if s.Evictions != 1 {
		t.Errorf("Evictions = %d after evictByKey, want 1", s.Evictions)
	}

	// Evicting a nonexistent key does not increment
	pool.evictByKey("nonexistent")
	s = pool.Stats()
	if s.Evictions != 1 {
		t.Errorf("Evictions = %d after noop evictByKey, want 1", s.Evictions)
	}
}

// TestStats_SnapshotFields verifies that Stats returns correct pool state.
func TestStats_SnapshotFields(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	before := time.Now()
	pool := New(cfg, testFactory(), WithMaxSize(50))

	_, _ = pool.GetOrCreate("tok-1", stubGitLabBase)
	_, _ = pool.GetOrCreate("tok-2", stubGitLabBase)

	s := pool.Stats()
	if s.CurrentSize != 2 {
		t.Errorf("CurrentSize = %d, want 2", s.CurrentSize)
	}
	if s.MaxSize != 50 {
		t.Errorf("MaxSize = %d, want 50", s.MaxSize)
	}
	if s.CreatedAt.Before(before) {
		t.Errorf("CreatedAt %v is before pool construction time %v", s.CreatedAt, before)
	}
}

// TestRevalidateAll_EvictsInvalidTokens verifies that revalidateAll evicts
// entries whose tokens fail validation (the credential probe is refused) and keeps entries
// that pass. Exercises the full revalidateAll code path including the
// RevalidationsFailed and RevalidationsSucceeded metric counters.
func TestRevalidateAll_EvictsInvalidTokens(t *testing.T) {
	// Two httptest servers: one healthy (200), one returning 401.
	healthyHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"version":"17.0.0","revision":"abc"}`))
	})
	unhealthyHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
	})

	healthySrv := httptest.NewServer(healthyHandler)
	t.Cleanup(healthySrv.Close)
	unhealthySrv := httptest.NewServer(unhealthyHandler)
	t.Cleanup(unhealthySrv.Close)

	// Build pool manually: factory won't be called since we insert entries directly.
	cfg := testConfig(healthySrv.URL)
	pool := New(cfg, testFactory())

	// Create a healthy entry.
	healthyClient, err := gitlabclient.NewClientWithToken(healthySrv.URL, "good-token", false)
	if err != nil {
		t.Fatalf("healthy client: %v", err)
	}
	goodKey := tokenHash("good-token")
	goodElem := pool.lru.PushFront(goodKey)
	pool.entries[goodKey] = &Entry{
		server:        mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.0"}, nil),
		client:        healthyClient,
		element:       goodElem,
		createdAt:     time.Now(),
		lastValidated: time.Now(),
	}

	// Create an unhealthy entry.
	unhealthyClient, err := gitlabclient.NewClientWithToken(unhealthySrv.URL, "bad-token", false)
	if err != nil {
		t.Fatalf("unhealthy client: %v", err)
	}
	badKey := tokenHash("bad-token")
	badElem := pool.lru.PushFront(badKey)
	pool.entries[badKey] = &Entry{
		server:        mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.0"}, nil),
		client:        unhealthyClient,
		element:       badElem,
		createdAt:     time.Now(),
		lastValidated: time.Now(),
	}

	if pool.Size() != 2 {
		t.Fatalf("pool.Size() = %d, want 2", pool.Size())
	}

	pool.revalidateAll(context.Background())

	if pool.Size() != 1 {
		t.Errorf("pool.Size() = %d after revalidation, want 1 (unhealthy evicted)", pool.Size())
	}

	s := pool.Stats()
	if s.RevalidationsFailed != 1 {
		t.Errorf("RevalidationsFailed = %d, want 1", s.RevalidationsFailed)
	}
	if s.RevalidationsSucceeded != 1 {
		t.Errorf("RevalidationsSucceeded = %d, want 1", s.RevalidationsSucceeded)
	}
}

// TestRevalidateAll_ADeletedToken_IsNotConfirmedBesideTheSweep verifies that
// the sweep's own refusal raises no confirmation. A deleted token is answered
// with a plain 401 that names no cause, and the sweep used to ask through the
// SDK, whose 401s reach the unauthorized hook: the hook claimed the window and
// sent a probe of its own about an entry the sweep was already evicting. The
// sweep now asks with the credential probe, whose answer is never reported,
// so the only request about the credential is the sweep's.
func TestRevalidateAll_ADeletedToken_IsNotConfirmedBesideTheSweep(t *testing.T) {
	g := newRefusingGitLab(t, plainUnauthorizedBody)
	pool, entry, _ := refusedEntry(t, g)
	g.userStatus.Store(http.StatusUnauthorized)
	g.otherStatus.Store(http.StatusUnauthorized)

	pool.revalidateAll(context.Background())

	if got := entry.lastConfirmProbe.Load(); got != nil {
		t.Errorf("the sweep's refusal claimed the confirmation window (%v)", got)
	}
	if got := pool.Size(); got != 0 {
		t.Errorf("pool size = %d, want the refused entry evicted", got)
	}
	assertRevalidationCounts(t, pool.Stats(), 1, 0, 0)
	time.Sleep(50 * time.Millisecond)
	if got := g.userCalls.Load(); got != 1 {
		t.Errorf("GitLab was asked about the credential %d times, want the sweep's one", got)
	}
}

// TestRevalidateAll_CancelledContext verifies that revalidateAll stops
// processing entries when the context is cancelled.
func TestRevalidateAll_CancelledContext(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	_, _ = pool.GetOrCreate("tok-1", stubGitLabBase)

	ctx := testutil.CancelledCtx(t)

	// Should return quickly without panicking.
	pool.revalidateAll(ctx)
}

// TestStartRevalidation_TriggersRevalidation verifies that StartRevalidation
// actually triggers revalidateAll via the ticker by observing metrics change.
func TestStartRevalidation_TriggersRevalidation(t *testing.T) {
	healthyHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"version":"17.0.0","revision":"abc"}`))
	})
	srv := httptest.NewServer(healthyHandler)
	t.Cleanup(srv.Close)

	cfg := testConfig(srv.URL)
	pool := New(cfg, testFactory(), WithRevalidateInterval(50*time.Millisecond))

	// Insert entry with a valid client.
	client, err := gitlabclient.NewClientWithToken(srv.URL, "valid-tok", false)
	if err != nil {
		t.Fatalf("creating client: %v", err)
	}
	key := tokenHash("valid-tok")
	elem := pool.lru.PushFront(key)
	pool.entries[key] = &Entry{
		server:        mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.0"}, nil),
		client:        client,
		element:       elem,
		createdAt:     time.Now(),
		lastValidated: time.Now(),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // the wait below can end the test early, and the sweep must not outlive it
	pool.StartRevalidation(ctx)

	// Wait for the first tick to complete, rather than for a span the sweep
	// is expected to fit in.
	deadline := time.Now().Add(5 * time.Second)
	for pool.Stats().RevalidationsSucceeded < 1 {
		if time.Now().After(deadline) {
			t.Fatal("no revalidation completed within 5s")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()

	s := pool.Stats()
	if s.RevalidationsSucceeded < 1 {
		t.Errorf("RevalidationsSucceeded = %d, want >= 1", s.RevalidationsSucceeded)
	}
}

// TestStats_ConcurrentAccess verifies that metrics are safe under concurrent use.
func TestStats_ConcurrentAccess(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithMaxSize(20))

	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			token := "tok-" + string(rune('a'+idx%5))
			_, _ = pool.GetOrCreate(token, stubGitLabBase)
			_ = pool.Stats()
		}(i)
	}
	wg.Wait()

	s := pool.Stats()
	total := s.Hits + s.Misses
	if total != 50 {
		t.Errorf("Hits(%d) + Misses(%d) = %d, want 50", s.Hits, s.Misses, total)
	}
}

// TestGetOrCreate_InvalidGitLabURL verifies that GetOrCreate returns an error
// when the GitLab URL is invalid and NewClientWithToken fails to create a client.
func TestGetOrCreate_InvalidGitLabURL(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	srv, err := pool.GetOrCreate("glpat-token1", "://invalid")
	if err == nil {
		t.Fatal("expected error for invalid GitLab URL, got nil")
	}
	if srv != nil {
		t.Fatal("expected nil server when client creation fails")
	}
	if pool.Size() != 0 {
		t.Errorf("pool.Size() = %d, want 0 after failed creation", pool.Size())
	}
}

// TestEvictLRU_EmptyList verifies that evictLRU handles the case where the
// LRU list is empty without panicking (back == nil guard).
func TestEvictLRU_EmptyList(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithMaxSize(5))

	// Directly call evictLRU with an empty pool — should not panic.
	pool.mu.Lock()
	pool.evictLRU()
	pool.mu.Unlock()

	if pool.Size() != 0 {
		t.Errorf("pool.Size() = %d, want 0", pool.Size())
	}
}

// TestEvictLRU_SkipsBusyEntriesUntilOnlyBusyOnesAreLeft covers the half of
// [WithInUse] that size pressure honors.
//
// The pool keeps two clocks and they used to disagree. lastUsed is refreshed by
// pool hits, and a credential whose only activity is an open
// subscriptions/listen produces none, so it sits at the LRU tail for as long as
// its subscription lasts. The idle sweep declined to evict exactly those
// entries while evictLRU took the tail unconditionally, which meant any caller
// could evict every quiet subscriber in the pool by presenting
// --max-http-clients credentials of its own, over and over.
//
// Skipping them is bounded by the fallback: an entry is passed over in favor
// of another one, never in favor of the pool growing, so a pool in which
// everything is busy still evicts its oldest.
func TestEvictLRU_SkipsBusyEntriesUntilOnlyBusyOnesAreLeft(t *testing.T) {
	const (
		busyOne = "owner-subscribed-first"
		busyTwo = "owner-subscribed-second"
	)

	cfg := testConfig(stubGitLabBase)
	busy := map[string]bool{}
	pool := New(cfg, testFactory(), WithMaxSize(3),
		WithInUse(func(entry *Entry) bool { return busy[entry.Owner()] }))

	// Filled oldest first, so the two subscribers are the entries at the tail:
	// the arrangement that made this exploitable.
	for _, token := range []string{"subscriber-one", "subscriber-two", "quiet-caller"} {
		t.Run(token, func(t *testing.T) {
			if _, err := pool.GetOrCreate(token, stubGitLabBase); err != nil {
				t.Fatalf("GetOrCreate(%s) error: %v", token, err)
			}
		})
	}

	pool.mu.Lock()
	pool.entries[sessionKey("subscriber-one", stubGitLabBase)].owner = busyOne
	pool.entries[sessionKey("subscriber-two", stubGitLabBase)].owner = busyTwo
	busy[busyOne] = true
	busy[busyTwo] = true
	pool.evictLRU()
	pool.mu.Unlock()

	if _, ok := pool.entries[sessionKey("quiet-caller", stubGitLabBase)]; ok {
		t.Error("size pressure evicted a subscriber and kept the entry that was doing nothing")
	}
	for _, token := range []string{"subscriber-one", "subscriber-two"} {
		t.Run(token, func(t *testing.T) {
			if _, ok := pool.entries[sessionKey(token, stubGitLabBase)]; !ok {
				t.Errorf("%s was evicted by size pressure while its subscription was open", token)
			}
		})
	}
	if pool.lru.Len() != pool.Size() {
		t.Errorf("lru.Len() = %d, pool.Size() = %d: the list and the map must shrink together",
			pool.lru.Len(), pool.Size())
	}

	// Nothing evictable left. The pool is bounded before it is polite, so the
	// oldest goes anyway and [WithOnEvict] is what tells its client.
	pool.mu.Lock()
	pool.evictLRU()
	pool.mu.Unlock()

	if _, ok := pool.entries[sessionKey("subscriber-one", stubGitLabBase)]; ok {
		t.Error("a pool of nothing but busy entries evicted none of them, so --max-http-clients is not a bound")
	}
	if _, ok := pool.entries[sessionKey("subscriber-two", stubGitLabBase)]; !ok {
		t.Error("the fallback took a newer busy entry than the tail")
	}
}

// TestEvictLRU_AnElementNamingNoEntry_IsDroppedFirst covers the stale element.
//
// The map and the list are kept in step, so this is defensive rather than a
// state the pool produces; what it pins is that a list element with no entry
// behind it is dropped rather than counted as busy, which would let a stale
// element stand between size pressure and the entries it may take.
func TestEvictLRU_AnElementNamingNoEntry_IsDroppedFirst(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithMaxSize(3),
		WithInUse(func(*Entry) bool { return true }))

	if _, err := pool.GetOrCreate("token", stubGitLabBase); err != nil {
		t.Fatalf("GetOrCreate error: %v", err)
	}

	pool.mu.Lock()
	pool.lru.PushBack("a-key-no-entry-answers-to")
	pool.evictLRU()
	kept := pool.lru.Len()
	pool.mu.Unlock()

	if kept != 1 {
		t.Errorf("lru.Len() = %d, want 1: the stale element should have gone first", kept)
	}
	if _, ok := pool.entries[sessionKey("token", stubGitLabBase)]; !ok {
		t.Error("the busy entry was evicted while a stale element was available to drop")
	}
}

// capturedRecords is an [slog.Handler] that keeps every record it is handed, so
// a test can assert on a log line without parsing a stream.
//
// A handler rather than a JSON handler over a bytes.Buffer, because
// slog.SetDefault is process-wide: another test logging while this one is
// installed would write into that buffer concurrently, and a bytes.Buffer is
// not safe for that. The mutex here is.
type capturedRecords struct {
	mu      sync.Mutex
	records []slog.Record
}

func (c *capturedRecords) Enabled(context.Context, slog.Level) bool { return true }

func (c *capturedRecords) Handle(_ context.Context, record slog.Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = append(c.records, record.Clone())
	return nil
}

func (c *capturedRecords) WithAttrs([]slog.Attr) slog.Handler { return c }

func (c *capturedRecords) WithGroup(string) slog.Handler { return c }

// find returns the first captured record carrying the given message.
func (c *capturedRecords) find(message string) (slog.Record, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, record := range c.records {
		if record.Message == message {
			return record, true
		}
	}
	return slog.Record{}, false
}

// findLevel returns the first captured record at the given level.
func (c *capturedRecords) findLevel(level slog.Level) (slog.Record, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, record := range c.records {
		if record.Level == level {
			return record, true
		}
	}
	return slog.Record{}, false
}

// captureLogs installs a recording handler as the default logger for the length
// of the test.
func captureLogs(t *testing.T) *capturedRecords {
	t.Helper()

	captured := &capturedRecords{}
	previous := slog.Default()
	slog.SetDefault(slog.New(captured))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return captured
}

// logAttr returns the value of one attribute of a captured record.
func logAttr(record slog.Record, key string) (slog.Value, bool) {
	var value slog.Value
	found := false
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key != key {
			return true
		}
		value, found = attr.Value, true
		return false
	})
	return value, found
}

// TestEvictLRU_CountsTheBusyFallbackApartFromAnOrdinaryEviction pins the split
// the two counters exist for.
//
// Evictions has always conflated size pressure with revalidation refusals and
// failed rebuilds, so an operator reading it could not tell "the pool is too
// small" from "somebody's token was revoked", let alone tell either from the
// one case that ends a subscription under a client that is waiting on it. The
// four disjoint counters answer that; this pins the two size-pressure halves,
// in both directions, so a change that stops distinguishing them fails here.
func TestEvictLRU_CountsTheBusyFallbackApartFromAnOrdinaryEviction(t *testing.T) {
	tests := []struct {
		name string
		busy bool
		// wantSize and wantBusy are the two counters after one eviction.
		wantSize int64
		wantBusy int64
	}{
		{name: "an unbusy victim is ordinary size pressure", busy: false, wantSize: 1, wantBusy: 0},
		{name: "an all-busy pool takes the fallback", busy: true, wantSize: 0, wantBusy: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(stubGitLabBase)
			pool := New(cfg, testFactory(), WithMaxSize(2),
				WithInUse(func(*Entry) bool { return tt.busy }))

			for _, token := range []string{"older", "newer"} {
				if _, err := pool.GetOrCreate(token, stubGitLabBase); err != nil {
					t.Fatalf("GetOrCreate(%s) error: %v", token, err)
				}
			}

			pool.mu.Lock()
			pool.evictLRU()
			pool.mu.Unlock()

			stats := pool.Stats()
			if stats.SizeEvictions != tt.wantSize {
				t.Errorf("SizeEvictions = %d, want %d", stats.SizeEvictions, tt.wantSize)
			}
			if stats.BusyEvictions != tt.wantBusy {
				t.Errorf("BusyEvictions = %d, want %d", stats.BusyEvictions, tt.wantBusy)
			}
			// The legacy total counts both halves and always has, so it moves
			// on either path. Nobody may export it beside the two above.
			if stats.Evictions != 1 {
				t.Errorf("Evictions = %d, want 1: the legacy total covers both halves", stats.Evictions)
			}
			if stats.InvalidEvictions != 0 || stats.RebuildEvictions != 0 || stats.IdleEvictions != 0 {
				t.Errorf("size pressure moved another path's counter: %+v", stats)
			}
		})
	}
}

// TestEvictLRU_AnAllBusyPool_EvictsAndAdmitsTheArrivingCredential is the guard
// against turning the fallback into a refusal.
//
// Refusing the newcomer when every pooled entry is serving a subscription looks
// like the kinder answer and is not: it converts churn into a first-come
// lockout, and the incumbency is free to hold, because a listen asking only for
// list-changed notifications makes an entry busy with no watcher and no polling
// and listen streams carry no lifetime bound. In the accidental case, a
// deployment whose population of subscribing clients exceeds
// --max-http-clients, it also punishes the newcomer rather than letting the
// oldest subscriber re-listen. Recorded on
// https://github.com/jmrplens/gitlab-mcp-server/issues/561; a change that
// implements the refusal fails here rather than in review.
func TestEvictLRU_AnAllBusyPool_EvictsAndAdmitsTheArrivingCredential(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithMaxSize(1),
		WithInUse(func(*Entry) bool { return true }))

	if _, err := pool.GetOrCreate("the-subscriber", stubGitLabBase); err != nil {
		t.Fatalf("GetOrCreate(the-subscriber) error: %v", err)
	}

	if _, err := pool.GetOrCreate("the-newcomer", stubGitLabBase); err != nil {
		t.Fatalf("GetOrCreate(the-newcomer) was refused by a pool full of busy entries: %v", err)
	}

	if _, ok := pool.entries[sessionKey("the-newcomer", stubGitLabBase)]; !ok {
		t.Error("the arriving credential was not admitted, so the fallback has become a refusal")
	}
	if pool.Size() != 1 {
		t.Errorf("pool.Size() = %d, want 1: --max-http-clients is not a bound otherwise", pool.Size())
	}
	if got := pool.Stats().BusyEvictions; got != 1 {
		t.Errorf("BusyEvictions = %d, want 1", got)
	}
}

// TestEvictLRU_TheBusyFallbackWarns_AndTheOrdinaryPathDoesNot pins the line an
// operator greps for.
//
// A busy eviction was invisible: one INFO message covered both halves and named
// neither the state of the victim nor the number to raise. Two distinct messages
// rather than one message at two levels, because an operator filtering their
// logs matches on the message.
func TestEvictLRU_TheBusyFallbackWarns_AndTheOrdinaryPathDoesNot(t *testing.T) {
	const (
		busyMessage     = "server pool: evicted an entry that was serving a subscription"
		ordinaryMessage = "server pool: evicted LRU entry"
	)

	tests := []struct {
		name      string
		busy      bool
		message   string
		absent    string
		wantLevel slog.Level
		wantInUse bool
	}{
		{
			name: "the fallback warns", busy: true,
			message: busyMessage, absent: ordinaryMessage,
			wantLevel: slog.LevelWarn, wantInUse: true,
		},
		{
			name: "ordinary size pressure stays at info", busy: false,
			message: ordinaryMessage, absent: busyMessage,
			wantLevel: slog.LevelInfo, wantInUse: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			captured := captureLogs(t)
			evictOneUnder(t, tt.busy)

			if _, found := captured.find(tt.absent); found {
				t.Errorf("both eviction messages were logged; %q should not have been", tt.absent)
			}
			record, found := captured.find(tt.message)
			if !found {
				t.Fatalf("no %q record was logged", tt.message)
			}
			if record.Level != tt.wantLevel {
				t.Errorf("level = %v, want %v", record.Level, tt.wantLevel)
			}
			if inUse, ok := logAttr(record, "in_use"); !ok {
				t.Error("the eviction line carries no in_use field, so nothing says whether a subscription was ended")
			} else if inUse.Bool() != tt.wantInUse {
				t.Errorf("in_use = %v, want %v", inUse.Bool(), tt.wantInUse)
			}
			// The number the operator has to raise, on the line that tells
			// them to raise it.
			if maxSize, ok := logAttr(record, "max_size"); !ok {
				t.Error("the eviction line carries no max_size field")
			} else if maxSize.Int64() != 2 {
				t.Errorf("max_size = %d, want 2", maxSize.Int64())
			}
		})
	}
}

// evictOneUnder fills a pool of two and drives one size-pressure eviction, with
// every entry reported busy or not as busy says.
func evictOneUnder(t *testing.T, busy bool) {
	t.Helper()

	pool := New(testConfig(stubGitLabBase), testFactory(), WithMaxSize(2),
		WithInUse(func(*Entry) bool { return busy }))
	for _, token := range []string{"older", "newer"} {
		if _, err := pool.GetOrCreate(token, stubGitLabBase); err != nil {
			t.Fatalf("GetOrCreate(%s) error: %v", token, err)
		}
	}

	pool.mu.Lock()
	defer pool.mu.Unlock()
	pool.evictLRU()
}

// TestEvictionCounters_EachRemovalPathMovesOnlyItsOwn pins the disjointness the
// exported metric depends on.
//
// The reasons are published as one series per value of an attribute, which is
// only meaningful while each path increments exactly one of them. A path that
// increments two would double-count, and a path that increments none would
// vanish from the total.
func TestEvictionCounters_EachRemovalPathMovesOnlyItsOwn(t *testing.T) {
	tests := []struct {
		name string
		// evict drives one removal path against a freshly filled pool.
		evict func(t *testing.T, pool *ServerPool, srv *mcp.Server, key string)
		// counter names the series this path is supposed to move, as
		// [evictionCounters] labels it. Every other counter must stay at zero,
		// which is read from that map rather than listed per case: a counter
		// added there is then covered by every case at once, where a per-case
		// list of the others is a list somebody forgets to extend.
		counter string
		// busy reports every pooled entry as in use, which is what sends size
		// pressure down its fallback.
		busy bool
	}{
		{
			name: "revalidation refusal moves InvalidEvictions",
			evict: func(_ *testing.T, pool *ServerPool, _ *mcp.Server, key string) {
				pool.evictByKey(key)
			},
			counter: "invalid_credential",
		},
		{
			name: "a failed shape rebuild moves RebuildEvictions",
			evict: func(t *testing.T, pool *ServerPool, srv *mcp.Server, _ string) {
				t.Helper()
				if !pool.EvictServer(srv) {
					t.Error("EvictServer() found nothing, but the entry was just created")
				}
			},
			counter: "rebuild",
		},
		{
			name: "the idle sweep moves IdleEvictions",
			evict: func(_ *testing.T, pool *ServerPool, _ *mcp.Server, key string) {
				pool.mu.Lock()
				pool.entries[key].lastUsed = time.Now().Add(-time.Hour)
				pool.mu.Unlock()
				pool.evictIdle()
			},
			counter: "idle",
		},
		{
			name: "the credential-recheck ceiling moves StaleCredentialEvictions",
			evict: func(_ *testing.T, pool *ServerPool, _ *mcp.Server, key string) {
				pool.mu.Lock()
				pool.maxCredentialAge = time.Minute
				pool.entries[key].lastValidated = time.Now().Add(-time.Hour)
				pool.mu.Unlock()
				pool.evictStaleCredential(key)
			},
			counter: "stale_credential",
		},
		{
			name: "a 401 on a call moves RejectedCredentialEvictions",
			evict: func(t *testing.T, pool *ServerPool, _ *mcp.Server, key string) {
				t.Helper()
				pool.mu.RLock()
				entry := pool.entries[key]
				pool.mu.RUnlock()
				if entry == nil {
					t.Fatal("the entry was gone before the rejection could be driven")
				}
				pool.evictRejectedCredential(key, entry)
			},
			counter: "rejected_credential",
		},
		{
			name: "a provisional tier resolved to another moves TierResolvedEvictions",
			evict: func(t *testing.T, pool *ServerPool, _ *mcp.Server, key string) {
				t.Helper()
				resolveTierOf(t, pool, key)
			},
			counter: "tier_resolved",
		},
		{
			name: "size pressure on a quiet pool moves SizeEvictions",
			evict: func(t *testing.T, pool *ServerPool, _ *mcp.Server, _ string) {
				t.Helper()
				if _, err := pool.GetOrCreate("glpat-the-newcomer", stubGitLabBase); err != nil {
					t.Errorf("GetOrCreate() for the arriving credential: %v", err)
				}
			},
			counter: "size_pressure",
		},
		{
			name: "size pressure on an all-busy pool moves BusyEvictions",
			evict: func(t *testing.T, pool *ServerPool, _ *mcp.Server, _ string) {
				t.Helper()
				if _, err := pool.GetOrCreate("glpat-the-newcomer", stubGitLabBase); err != nil {
					t.Errorf("GetOrCreate() for the arriving credential: %v", err)
				}
			},
			counter: "size_pressure_busy",
			busy:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const token = "glpat-one-entry"

			cfg := testConfig(stubGitLabBase)
			// A pool of one, so the two size-pressure cases evict on the
			// arrival of a second credential and the other five have room to
			// spare regardless.
			options := []Option{WithMaxSize(1), WithIdleTimeout(time.Minute)}
			if tt.busy {
				options = append(options, WithInUse(func(*Entry) bool { return true }))
			}
			pool := New(cfg, testFactory(), options...)
			srv, err := pool.GetOrCreate(token, stubGitLabBase)
			if err != nil {
				t.Fatalf("GetOrCreate() error: %v", err)
			}

			tt.evict(t, pool, srv, sessionKey(token, stubGitLabBase))

			assertOnlyItsOwnCounterMoved(t, pool.Stats(), tt.counter)
		})
	}
}

// assertOnlyItsOwnCounterMoved checks that the named series moved by exactly one
// and every other stayed where it was.
func assertOnlyItsOwnCounterMoved(t *testing.T, stats Snapshot, counter string) {
	t.Helper()

	for name, read := range evictionCounters {
		want := int64(0)
		if name == counter {
			want = 1
		}
		if got := read(stats); got != want {
			t.Errorf("the %s counter = %d, want %d; snapshot: %+v", name, got, want, stats)
		}
	}
}

// evictionCounters is every counter the eviction metric publishes as a series
// of its own, keyed by the reason attribute value internal/mcpotel labels it
// with. The legacy Evictions total is deliberately absent: it overlaps four of
// these, so a case asserting it stayed at zero would fail on three paths that
// are behaving correctly.
var evictionCounters = map[string]func(Snapshot) int64{
	"size_pressure":       func(s Snapshot) int64 { return s.SizeEvictions },
	"size_pressure_busy":  func(s Snapshot) int64 { return s.BusyEvictions },
	"idle":                func(s Snapshot) int64 { return s.IdleEvictions },
	"stale_credential":    func(s Snapshot) int64 { return s.StaleCredentialEvictions },
	"rejected_credential": func(s Snapshot) int64 { return s.RejectedCredentialEvictions },
	"invalid_credential":  func(s Snapshot) int64 { return s.InvalidEvictions },
	"rebuild":             func(s Snapshot) int64 { return s.RebuildEvictions },
	"tier_resolved":       func(s Snapshot) int64 { return s.TierResolvedEvictions },
}

// resolveTierOf replaces the entry under key as the re-detection of a
// provisional tier that resolved Ultimate replaces it, marking it provisional
// first, since only a provisional entry is ever asked again.
func resolveTierOf(t *testing.T, pool *ServerPool, key string) {
	t.Helper()
	pool.mu.Lock()
	entry := pool.entries[key]
	if entry == nil {
		pool.mu.Unlock()
		t.Fatal("the entry was gone before its tier could be resolved")
	}
	entry.provisional = &provisionalTier{wait: time.Minute}
	pool.mu.Unlock()
	pool.replaceTier(t.Context(), key, entry,
		gitlabclient.TierResolution{Tier: edition.Ultimate, Answered: true, Build: edition.BuildEnterprise},
		edition.Served{Tier: edition.Ultimate, Build: edition.BuildEnterprise})
}

// TestOnEvict_EachRemovalPathNamesItsOwnCause pins the vocabulary the callback
// is handed, one case per removal path: the call sites of
// [ServerPool.dropEntry], and the replacement of an entry whose provisional
// tier resolved to another.
//
// The cause is not decoration: cmd/server turns it into the sentence an evicted
// subscriber is given, and the seven paths do not deserve the same sentence. A
// credential taken for size pressure is still valid and should reconnect at
// once; one GitLab has refused must be replaced first. Before the cause
// existed, the caller could only guess, and it guessed "evicted" for all of
// them, so a client whose token had just been revoked was told to retry with
// the same token.
//
// Every path is here rather than the interesting ones, because a path that
// arrives with the zero value reaches the client as an ending nobody can name,
// and nothing else in the build would notice.
func TestOnEvict_EachRemovalPathNamesItsOwnCause(t *testing.T) {
	tests := []struct {
		name string
		// evict drives one removal path against a pool holding one entry.
		evict func(t *testing.T, pool *ServerPool, entry *Entry, key string)
		want  EvictionCause
	}{
		{
			name: "a full pool taking a new credential",
			evict: func(t *testing.T, pool *ServerPool, _ *Entry, _ string) {
				t.Helper()
				if _, err := pool.GetOrCreateEntry("glpat-arriving", stubGitLabBase, nil); err != nil {
					t.Fatalf("the arriving credential: %v", err)
				}
			},
			want: CauseSizePressure,
		},
		{
			name: "the idle sweep",
			evict: func(_ *testing.T, pool *ServerPool, _ *Entry, key string) {
				pool.mu.Lock()
				pool.entries[key].lastUsed = time.Now().Add(-time.Hour)
				pool.mu.Unlock()
				pool.evictIdle()
			},
			want: CauseIdle,
		},
		{
			name: "a credential too long unchecked",
			evict: func(_ *testing.T, pool *ServerPool, _ *Entry, key string) {
				pool.mu.Lock()
				pool.maxCredentialAge = time.Minute
				pool.entries[key].lastValidated = time.Now().Add(-time.Hour)
				pool.mu.Unlock()
				pool.evictStaleCredential(key)
			},
			want: CauseStaleCredential,
		},
		{
			name: "GitLab refusing the credential on a call",
			evict: func(_ *testing.T, pool *ServerPool, entry *Entry, key string) {
				pool.evictRejectedCredential(key, entry)
			},
			want: CauseRejectedCredential,
		},
		{
			name: "the periodic revalidation finding the credential refused",
			evict: func(_ *testing.T, pool *ServerPool, _ *Entry, key string) {
				pool.evictByKey(key)
			},
			want: CauseInvalidCredential,
		},
		{
			name: "a configuration shape whose registration failed",
			evict: func(t *testing.T, pool *ServerPool, entry *Entry, _ string) {
				t.Helper()
				if !pool.EvictServer(entry.Server()) {
					t.Error("EvictServer() found nothing, but the entry was just created")
				}
			},
			want: CauseRebuild,
		},
		{
			name: "a provisional tier resolving to another",
			evict: func(t *testing.T, pool *ServerPool, _ *Entry, key string) {
				t.Helper()
				resolveTierOf(t, pool, key)
			},
			want: CauseTierResolved,
		},
		{
			name: "the pool shutting down",
			evict: func(_ *testing.T, pool *ServerPool, _ *Entry, _ string) {
				pool.Close()
			},
			want: CausePoolClosed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const token = "glpat-the-one-entry"

			var mu sync.Mutex
			var causes []EvictionCause
			pool := New(testConfig(stubGitLabBase), testFactory(),
				// One, so size pressure has somewhere to bite and every other
				// path still has an entry of its own to take.
				WithMaxSize(1),
				WithIdleTimeout(time.Minute),
				WithOnEvict(func(_ *Entry, cause EvictionCause) {
					mu.Lock()
					defer mu.Unlock()
					causes = append(causes, cause)
				}))
			entry, err := pool.GetOrCreateEntry(token, stubGitLabBase, nil)
			if err != nil {
				t.Fatalf("GetOrCreateEntry() error: %v", err)
			}

			tt.evict(t, pool, entry, sessionKey(token, stubGitLabBase))

			mu.Lock()
			defer mu.Unlock()
			if len(causes) != 1 {
				t.Fatalf("onEvict fired %d times, want 1: causes %v", len(causes), causes)
			}
			if causes[0] != tt.want {
				t.Errorf("cause = %q, want %q", causes[0], tt.want)
			}
			if causes[0] == "" {
				t.Error("the path left the zero value, which reaches a client as an ending nobody can name")
			}
		})
	}
}

// TestEvictIdle_AKeptEntryMovesToTheFrontOfTheLRU pins the second half of the
// same decision.
//
// Restarting lastUsed protects an entry from the next idle sweep and moves it
// nowhere, so a credential whose only activity is a subscription stayed at the
// tail: the sweep kept it and size pressure took it first. Both clocks have to
// record the same decision. This also keeps [ServerPool.evictLRU]'s scan short,
// since busy entries drift away from the tail instead of collecting at it.
func TestEvictIdle_AKeptEntryMovesToTheFrontOfTheLRU(t *testing.T) {
	const inUseOwner = "owner-with-an-open-subscription"

	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithIdleTimeout(30*time.Minute),
		WithInUse(func(entry *Entry) bool { return entry.Owner() == inUseOwner }))

	// The subscriber goes in first, so it starts at the tail.
	for _, token := range []string{"subscribed-token", "recent-token"} {
		t.Run(token, func(t *testing.T) {
			if _, err := pool.GetOrCreate(token, stubGitLabBase); err != nil {
				t.Fatalf("GetOrCreate(%s) error: %v", token, err)
			}
		})
	}

	subscribedKey := sessionKey("subscribed-token", stubGitLabBase)
	pool.mu.Lock()
	pool.entries[subscribedKey].owner = inUseOwner
	pool.entries[subscribedKey].lastUsed = time.Now().Add(-time.Hour)
	pool.mu.Unlock()

	pool.evictIdle()

	pool.mu.Lock()
	front, _ := pool.lru.Front().Value.(string)
	pool.mu.Unlock()

	if front != subscribedKey {
		t.Error("the kept entry was left where it was, so the next size-pressure eviction takes " +
			"the entry the sweep just decided to protect")
	}
}

// TestGetOrCreate_EmptyGitLabURL verifies that GetOrCreate rejects an empty
// GitLab URL to prevent sessions without a target instance.
func TestGetOrCreate_EmptyGitLabURL(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	srv, err := pool.GetOrCreate("glpat-token1", "")
	if err == nil {
		t.Fatal("expected error for empty GitLab URL, got nil")
	}
	if srv != nil {
		t.Fatal("expected nil server for empty GitLab URL")
	}
}

// TestGetOrCreate_DifferentURLsSameToken verifies that the same token
// against different GitLab instances gets separate pool entries.
func TestGetOrCreate_DifferentURLsSameToken(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	// Two live stubs rather than example.com hosts: GetOrCreate probes the
	// URL it is given, so a made-up host would mean real DNS traffic from a
	// unit test — passing only because the probe fails open.
	stubA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{}"))
	}))
	defer stubA.Close()
	stubB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{}"))
	}))
	defer stubB.Close()

	srv1, err := pool.GetOrCreate("glpat-same-token", stubA.URL)
	if err != nil {
		t.Fatalf("GetOrCreate(stub A) error: %v", err)
	}

	srv2, err := pool.GetOrCreate("glpat-same-token", stubB.URL)
	if err != nil {
		t.Fatalf("GetOrCreate(stub B) error: %v", err)
	}

	if srv1 == srv2 {
		t.Error("expected different *mcp.Server pointers for same token with different GitLab URLs")
	}
	if pool.Size() != 2 {
		t.Errorf("pool.Size() = %d, want 2", pool.Size())
	}
}

// TestSessionKey verifies that sessionKey produces different hashes for
// different token+URL combinations.
func TestSessionKey(t *testing.T) {
	k1 := sessionKey("token-a", "http://gitlab.example.com")
	k2 := sessionKey("token-a", "http://gitlab.example.com")
	k3 := sessionKey("token-a", "http://other.example.com")
	k4 := sessionKey("token-b", "http://gitlab.example.com")

	if k1 != k2 {
		t.Error("same token+URL should produce same key")
	}
	if k1 == k3 {
		t.Error("same token with different URL should produce different key")
	}
	if k1 == k4 {
		t.Error("different token with same URL should produce different key")
	}
	if len(k1) != 64 {
		t.Errorf("key length = %d, want 64 (SHA-256 hex)", len(k1))
	}
}

// userProbeServer returns a GitLab stub whose GET /api/v4/user accepts exactly
// one token and answers `status` to every other one.
func userProbeServer(t *testing.T, validToken string, status int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("PRIVATE-TOKEN")
		if token == "" {
			if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
				token = bearer
			}
		}
		if token != validToken {
			http.Error(w, `{"message":"401 Unauthorized"}`, status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, map[string]any{"id": 42, "username": "testuser"})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// TestGetOrCreate_RejectsCredentialGitLabRefuses verifies the admission check:
// a token GitLab answers 401 or 403 to never gets a pool entry.
//
// Without it the pool builds an entry for any non-empty string, so an
// unauthenticated caller obtains a full MCP session with "PRIVATE-TOKEN: x"
// and a stream of invented tokens churns the LRU.
func TestGetOrCreate_RejectsCredentialGitLabRefuses(t *testing.T) {
	for name, status := range map[string]int{
		"unauthorized": http.StatusUnauthorized,
		"forbidden":    http.StatusForbidden,
	} {
		t.Run(name, func(t *testing.T) {
			srv := userProbeServer(t, "glpat-valid", status)
			pool := New(testConfig(srv.URL), testFactory())

			got, err := pool.GetOrCreate("glpat-invented", srv.URL)
			if !errors.Is(err, ErrInvalidCredential) {
				t.Errorf("error = %v, want it to wrap ErrInvalidCredential", err)
			}
			if got != nil {
				t.Error("a refused credential must not receive a server")
			}
			if size := pool.Size(); size != 0 {
				t.Errorf("pool size = %d, want 0 — a refused credential must not occupy an entry", size)
			}
			if held := len(pool.probes); held != 0 {
				t.Errorf("probe slots held after the refusal = %d, want 0", held)
			}
		})
	}
}

// The body GitLab's API guard answers GET /api/v4/user with for a fine-grained
// token granted no User: Read, and the sentence it carries.
const (
	userReadSentence    = "Access denied: This operation requires a fine-grained personal access token with the following user permissions: [User: Read]."
	userReadRefusalBody = `{"error":"insufficient_granular_scope","error_description":"` + userReadSentence + `"}`
)

// TestGetOrCreate_FineGrainedTokenWithoutUserRead_IsRefusedAsAccepted verifies
// the fourth answer of the credential probe at admission: a 403 carrying
// insufficient_granular_scope says GitLab accepted the token and refused the
// probe User: Read. The pool neither admits it, since the probe it trusts was
// not answered, nor rejects it, since a rejection is charged to the caller: it
// returns PermissionMissingError carrying GitLab's sentence as sent, which
// wraps ErrCredentialLacksProbePermission and is not ErrInvalidCredential.
func TestGetOrCreate_FineGrainedTokenWithoutUserRead_IsRefusedAsAccepted(t *testing.T) {
	g := newRefusingGitLab(t, plainUnauthorizedBody)
	g.userStatus.Store(http.StatusForbidden)
	body := userReadRefusalBody
	g.userBody.Store(&body)
	pool := New(testConfig(g.URL), testFactory())
	t.Cleanup(pool.Close)

	got, err := pool.GetOrCreateEntry("glpat-fine-grained", g.URL, nil)
	if got != nil {
		t.Error("a credential the probe was not answered for received an entry")
	}
	var missing *PermissionMissingError
	if !errors.As(err, &missing) || missing.Description != userReadSentence {
		t.Fatalf("error = %v, want a PermissionMissingError carrying %q", err, userReadSentence)
	}
	if !errors.Is(err, ErrCredentialLacksProbePermission) || errors.Is(err, ErrInvalidCredential) {
		t.Errorf("error = %v: want it to wrap ErrCredentialLacksProbePermission and not ErrInvalidCredential", err)
	}
	if err.Error() != ErrCredentialLacksProbePermission.Error() || strings.Contains(err.Error(), "User: Read") {
		t.Errorf("error text = %q, want the verdict and none of the instance's sentence", err.Error())
	}
	if size := pool.Size(); size != 0 {
		t.Errorf("pool size = %d, want 0", size)
	}
}

// TestGetOrCreate_AdmitsCredentialGitLabAccepts is the positive half: a token
// GitLab accepts is pooled as before.
func TestGetOrCreate_AdmitsCredentialGitLabAccepts(t *testing.T) {
	srv := userProbeServer(t, "glpat-valid", http.StatusUnauthorized)
	pool := New(testConfig(srv.URL), testFactory())

	got, err := pool.GetOrCreate("glpat-valid", srv.URL)
	if err != nil {
		t.Fatalf("GetOrCreate(valid token) error: %v", err)
	}
	if got == nil {
		t.Fatal("expected a server for an accepted credential")
	}
	if size := pool.Size(); size != 1 {
		t.Errorf("pool size = %d, want 1", size)
	}
}

// TestGetOrCreate_AdmitsWhenNoVerdictIsAvailable pins the fail-open policy.
//
// Only an explicit 401 or 403 is a verdict about the credential. A 404 from a
// stubbed instance, a 5xx, or an unreachable host means none was obtained, and
// the entry is admitted: failing closed whenever GitLab is unreachable would
// turn an instance outage into a total denial of service.
func TestGetOrCreate_AdmitsWhenNoVerdictIsAvailable(t *testing.T) {
	tests := map[string]int{
		"not found":           http.StatusNotFound,
		"internal error":      http.StatusInternalServerError,
		"service unavailable": http.StatusServiceUnavailable,
	}
	for name, status := range tests {
		t.Run(name, func(t *testing.T) {
			srv := userProbeServer(t, "glpat-nobody", status)
			pool := New(testConfig(srv.URL), testFactory())

			got, err := pool.GetOrCreate("glpat-unknown", srv.URL)
			if err != nil {
				t.Fatalf("GetOrCreate must admit when GitLab gives no verdict, got: %v", err)
			}
			if got == nil {
				t.Error("expected a server when no verdict is available")
			}
		})
	}
}

// TestEvictIdle_ReclaimsOnlyStaleEntries verifies that the idle sweep drops
// entries unused past the timeout and leaves recently used ones alone. Without
// it an abandoned entry lives until 100 distinct token+URL pairs push it out
// of the LRU, holding a registered server and drawing a revalidation ping at
// every interval on behalf of a client that is gone.
func TestEvictIdle_ReclaimsOnlyStaleEntries(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithIdleTimeout(30*time.Minute))

	for _, token := range []string{"stale-token", "fresh-token"} {
		t.Run(token, func(t *testing.T) {
			if _, err := pool.GetOrCreate(token, stubGitLabBase); err != nil {
				t.Fatalf("GetOrCreate(%s) error: %v", token, err)
			}
		})
	}

	// Age one entry past the timeout without waiting for wall-clock time.
	pool.mu.Lock()
	pool.entries[sessionKey("stale-token", stubGitLabBase)].lastUsed = time.Now().Add(-time.Hour)
	pool.mu.Unlock()

	pool.evictIdle()

	if pool.Size() != 1 {
		t.Fatalf("pool.Size() = %d, want 1 after the idle sweep", pool.Size())
	}
	if _, ok := pool.entries[sessionKey("fresh-token", stubGitLabBase)]; !ok {
		t.Error("the recently used entry was evicted")
	}
	if got := pool.Stats().IdleEvictions; got != 1 {
		t.Errorf("IdleEvictions = %d, want 1", got)
	}
	// The LRU list must shrink with the map, or the next eviction walks a
	// element whose entry no longer exists.
	if pool.lru.Len() != 1 {
		t.Errorf("lru.Len() = %d, want 1", pool.lru.Len())
	}
}

// TestEvictIdle_HitRefreshesLastUsed verifies that serving a request keeps an
// entry alive. GetOrCreateEntry answers established entries from a fast path
// that bypasses existingEntryLocked, so that path has to refresh lastUsed itself;
// if it does not, the sweep reclaims servers that are actively in use.
func TestEvictIdle_HitRefreshesLastUsed(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithIdleTimeout(30*time.Minute))

	if _, err := pool.GetOrCreate("token", stubGitLabBase); err != nil {
		t.Fatalf("GetOrCreate error: %v", err)
	}
	key := sessionKey("token", stubGitLabBase)

	pool.mu.Lock()
	pool.entries[key].lastUsed = time.Now().Add(-time.Hour)
	pool.mu.Unlock()

	// A hit through the public API must reset the clock.
	if _, err := pool.GetOrCreate("token", stubGitLabBase); err != nil {
		t.Fatalf("GetOrCreate (hit) error: %v", err)
	}

	pool.evictIdle()

	if pool.Size() != 1 {
		t.Fatalf("pool.Size() = %d, want 1: a served entry must survive the sweep", pool.Size())
	}
}

// TestEvictIdle_AnEntryReportedInUse_IsKeptAndItsClockRestarted covers
// [WithInUse], which is what stops the sweep from evicting a credential that is
// being served.
//
// lastUsed answers "when was this entry last handed out", and that is the whole
// truth only while everything a credential has running goes through the pool. An
// open subscriptions/listen does not: the watcher behind it polls GitLab
// directly and the client never repeats the request, so the entry looks
// abandoned for as long as the subscription lasts and was evicted at
// --pool-idle-timeout with its subscriptions ended under it.
//
// The clock is restarted rather than the entry merely skipped, so that a long
// subscription costs one callback per sweep rather than one per sweep for every
// entry it has outlived.
func TestEvictIdle_AnEntryReportedInUse_IsKeptAndItsClockRestarted(t *testing.T) {
	// The owner is minted per entry and opaque, so the callback is told which
	// entry is which by renaming one of them to this.
	const inUseOwner = "owner-with-an-open-subscription"

	cfg := testConfig(stubGitLabBase)
	var asked []string
	pool := New(cfg, testFactory(), WithIdleTimeout(30*time.Minute),
		WithInUse(func(entry *Entry) bool {
			asked = append(asked, entry.Owner())
			return entry.Owner() == inUseOwner
		}))

	for _, token := range []string{"subscribed-token", "abandoned-token"} {
		t.Run(token, func(t *testing.T) {
			if _, err := pool.GetOrCreate(token, stubGitLabBase); err != nil {
				t.Fatalf("GetOrCreate(%s) error: %v", token, err)
			}
		})
	}

	pool.mu.Lock()
	subscribed := pool.entries[sessionKey("subscribed-token", stubGitLabBase)]
	abandoned := pool.entries[sessionKey("abandoned-token", stubGitLabBase)]
	subscribed.owner = inUseOwner
	stale := time.Now().Add(-time.Hour)
	subscribed.lastUsed = stale
	abandoned.lastUsed = stale
	pool.mu.Unlock()

	pool.evictIdle()

	if pool.Size() != 1 {
		t.Fatalf("pool.Size() = %d, want 1: the entry with an open subscription must survive the sweep", pool.Size())
	}
	if _, ok := pool.entries[sessionKey("subscribed-token", stubGitLabBase)]; !ok {
		t.Error("the entry reported in use was evicted; its client's subscriptions end with it")
	}
	if len(asked) != 2 {
		t.Errorf("the sweep asked about %d entries, want 2: every candidate must be offered", len(asked))
	}
	pool.mu.Lock()
	kept := subscribed.lastUsed
	pool.mu.Unlock()
	if !kept.After(stale) {
		t.Error("the kept entry's clock was not restarted, so every later sweep asks about it again")
	}
}

// TestEvictIdle_WithNoInUseCallback_EvictsAsBefore covers the nil callback,
// which is every pool but the HTTP deployment's: the pool's own tests, and
// stdio, wire none.
func TestEvictIdle_WithNoInUseCallback_EvictsAsBefore(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithIdleTimeout(30*time.Minute))

	if _, err := pool.GetOrCreate("token", stubGitLabBase); err != nil {
		t.Fatalf("GetOrCreate error: %v", err)
	}
	pool.mu.Lock()
	pool.entries[sessionKey("token", stubGitLabBase)].lastUsed = time.Now().Add(-time.Hour)
	pool.mu.Unlock()

	pool.evictIdle()

	if pool.Size() != 0 {
		t.Errorf("pool.Size() = %d, want 0 with no in-use callback wired", pool.Size())
	}
}

// TestEvictIdle_DisabledKeepsEverything verifies that a zero timeout turns the
// sweep off, leaving the LRU bound as the only reclamation path.
func TestEvictIdle_DisabledKeepsEverything(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory(), WithIdleTimeout(0))

	if _, err := pool.GetOrCreate("token", stubGitLabBase); err != nil {
		t.Fatalf("GetOrCreate error: %v", err)
	}
	pool.mu.Lock()
	pool.entries[sessionKey("token", stubGitLabBase)].lastUsed = time.Time{}
	pool.mu.Unlock()

	pool.evictIdle()

	if pool.Size() != 1 {
		t.Errorf("pool.Size() = %d, want 1 with idle eviction disabled", pool.Size())
	}
}

// TestStartIdleEviction_DisabledReturnsWithoutGoroutine verifies the start
// helper is a no-op when the timeout is non-positive, and that a cancelled
// context stops a running sweeper.
//
// Which of the two it did is read from the line it logs, because that is the
// only thing the call reports: it returns nothing either way, and the sweeper
// it may or may not have started is a goroutine whose first tick is a minute
// off. A zero timeout must reach the disabled branch rather than the one that
// derives a cadence from it, since max(0/4, idleSweepMinInterval) is a perfectly
// valid minute and the sweeper would run forever over a pool the operator asked
// never to be swept.
func TestStartIdleEviction_DisabledReturnsWithoutGoroutine(t *testing.T) {
	const (
		disabledMessage = "server pool: idle eviction disabled"
		startedMessage  = "server pool: starting idle eviction"
	)
	cfg := testConfig(stubGitLabBase)

	t.Run("a non-positive timeout disables it", func(t *testing.T) {
		captured := captureLogs(t)

		New(cfg, testFactory(), WithIdleTimeout(0)).StartIdleEviction(t.Context())

		if _, found := captured.find(startedMessage); found {
			t.Error("a zero idle timeout started the sweeper: zero was read as a timeout rather than as disabled")
		}
		if _, found := captured.find(disabledMessage); !found {
			t.Errorf("no %q record was logged", disabledMessage)
		}
	})

	t.Run("a positive timeout starts it and a cancelled context stops it", func(t *testing.T) {
		captured := captureLogs(t)

		ctx, cancel := context.WithCancel(t.Context())
		New(cfg, testFactory(), WithIdleTimeout(time.Hour)).StartIdleEviction(ctx)
		cancel()

		if _, found := captured.find(startedMessage); !found {
			t.Errorf("no %q record was logged for a positive timeout", startedMessage)
		}
	})
}

// TestGetOrCreate_OAuthMode_BuildsBearerClient verifies the pool selects the
// Bearer-authenticated client constructor when the server runs in oauth
// mode: the entry's credential probe must arrive as "Authorization: Bearer"
// and never as PRIVATE-TOKEN, which GitLab rejects for gloas- OAuth access
// tokens. In legacy mode the probe stays PRIVATE-TOKEN.
func TestGetOrCreate_OAuthMode_BuildsBearerClient(t *testing.T) {
	tests := []struct {
		name       string
		authMode   string
		wantBearer bool
	}{
		{"oauth mode sends Bearer", "oauth", true},
		{"legacy mode keeps PRIVATE-TOKEN", "legacy", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var bearer, private string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if bearer == "" && private == "" {
					bearer, private = r.Header.Get("Authorization"), r.Header.Get("PRIVATE-TOKEN")
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte("{}"))
			}))
			defer srv.Close()

			cfg := testConfig(srv.URL)
			cfg.AuthMode = tt.authMode
			pool := New(cfg, testFactory())
			if _, err := pool.GetOrCreate("gloas-sometoken", srv.URL); err != nil {
				t.Fatalf("GetOrCreate() error: %v", err)
			}
			gotBearer := bearer != ""
			if gotBearer != tt.wantBearer {
				t.Errorf("probe auth: Authorization=%q PRIVATE-TOKEN set=%v, want bearer=%v", bearer, private != "", tt.wantBearer)
			}
			if tt.wantBearer && private != "" {
				t.Errorf("oauth-mode probe also sent PRIVATE-TOKEN %q", private)
			}
		})
	}
}

// TestIdentityFor_ResolvesTheUserBehindAPooledToken verifies that the pool
// records who a credential belongs to when it builds the entry, and answers
// for it afterwards from memory.
//
// HTTP legacy mode mounts no bearer middleware, so nothing populates
// req.Extra.TokenInfo there and tool handlers used to resolve the zero
// identity — log lines carried no user at all. This is where the answer comes
// from now.
func TestIdentityFor_ResolvesTheUserBehindAPooledToken(t *testing.T) {
	var userCalls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"17.0.0"}`))
	})
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		userCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":4242,"username":"pooled-user"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cfg := testConfig(srv.URL)
	cfg.IgnoreScopes = true
	pool := New(cfg, func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	})

	if _, ok := pool.IdentityFor("glpat-x", srv.URL); ok {
		t.Error("IdentityFor should report no entry before GetOrCreate has run")
	}

	if _, err := pool.GetOrCreate("glpat-x", srv.URL); err != nil {
		t.Fatalf("GetOrCreate: %v", err)
	}

	identity, ok := pool.IdentityFor("glpat-x", srv.URL)
	if !ok {
		t.Fatal("IdentityFor found no entry for a token the pool just built")
	}
	if !identity.Resolved() {
		t.Fatal("identity should be resolved")
	}
	if identity.UserID != "4242" || identity.Username != "pooled-user" {
		t.Errorf("identity = %+v, want {4242 pooled-user}", identity)
	}

	// Resolution happens once per entry, not once per request: a second
	// lookup must not reach GitLab again.
	before := userCalls.Load()
	if _, stillThere := pool.IdentityFor("glpat-x", srv.URL); !stillThere {
		t.Fatal("second IdentityFor lost the entry")
	}
	if got := userCalls.Load(); got != before {
		t.Errorf("/user calls went from %d to %d; the answer must come from the entry", before, got)
	}
}

// TestIdentityFor_UnresolvableUser_ReportsUnknown verifies that a /user
// response carrying no id leaves the identity unresolved rather than
// inventing one.
//
// The credential probe only asks whether GitLab accepts the token, so a 200
// with an empty body builds the entry perfectly well. Formatting the decoded
// zero would produce the string "0", which reads as a resolved user to every
// caller and puts a user that does not exist into the logs.
func TestIdentityFor_UnresolvableUser_ReportsUnknown(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"17.0.0"}`))
	})
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cfg := testConfig(srv.URL)
	cfg.IgnoreScopes = true
	pool := New(cfg, func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	})

	if _, err := pool.GetOrCreate("glpat-y", srv.URL); err != nil {
		t.Fatalf("GetOrCreate should succeed when the credential is accepted: %v", err)
	}

	identity, ok := pool.IdentityFor("glpat-y", srv.URL)
	if !ok {
		t.Fatal("the entry should exist even without an identity")
	}
	if identity.Resolved() {
		t.Errorf("identity = %+v, want unresolved", identity)
	}
}

// userAnswer is how the per-credential GitLab stub answers GET /api/v4/user
// for one credential: the status, and the body when the status is 200.
type userAnswer struct {
	status int
	body   string
}

// userStub is a GitLab whose GET /api/v4/user answers each credential with the
// answer mapped to it, and 401 for a credential it was not given, so a test
// decides which user every token resolves to.
//
// The credential is read the two ways the pool's clients send one: the
// PRIVATE-TOKEN header in legacy mode, and a Bearer Authorization header in
// OAuth mode. Both the admission probe and the identity lookup ask this one
// endpoint, which is why one answer serves both.
type userStub struct {
	url string
	// calls counts the requests /api/v4/user was asked, whichever credential
	// they carried.
	calls atomic.Int32
	// bearer counts the ones that carried their credential as a Bearer
	// Authorization header rather than as PRIVATE-TOKEN.
	bearer atomic.Int32
}

// newUserStub starts a [userStub] answering each credential in answers.
//
// The handler reports nothing to t: it runs on the server's goroutine, and a
// credential the test did not map is answered 401, which the test then meets
// as a refused build on its own goroutine.
func newUserStub(t *testing.T, answers map[string]userAnswer) *userStub {
	t.Helper()
	stub := &userStub{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, r *http.Request) {
		stub.calls.Add(1)
		credential := r.Header.Get("PRIVATE-TOKEN")
		if credential == "" {
			if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
				stub.bearer.Add(1)
				credential = bearer
			}
		}
		answer, known := answers[credential]
		if !known {
			http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(answer.status)
		_, _ = w.Write([]byte(answer.body))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	// The pool is handed the instance the gate resolves, which is the
	// normalized form of the URL; an httptest URL already is one, and
	// normalizing it here says so rather than assuming it.
	instance, err := normalizeGitLabURL(srv.URL)
	if err != nil {
		t.Fatalf("normalizeGitLabURL(%q): %v", srv.URL, err)
	}
	stub.url = instance
	return stub
}

// TestEntry_TwoTokensOfOneUser_AreTwoEntriesOfOneTenant pins what one GitLab
// user holding two personal access tokens on one instance gets today: two pool
// entries that resolve to one tenant.
//
// The tenant policy specification defines a tenant as the pair (canonical
// instance URL, GitLab user id), and many credentials map to one tenant
// (tenant-policy-spec.md, The tenant). The pool keys an entry on the credential
// and the instance, so each token is an entry of its own, with its own owner
// and, on the server, its own bucket, listen counter and watchers. Nothing is
// keyed on the tenant, which issue 955 decided to keep (F-01). This test holds
// that at the pool's grain, beside the server's own half in cmd/server: a
// change that keys an allowance on the tenant is a change of that decision,
// and is the change that must break it, and say so.
func TestEntry_TwoTokensOfOneUser_AreTwoEntriesOfOneTenant(t *testing.T) {
	const (
		firstToken  = "glpat-first-token-of-user-42"
		secondToken = "glpat-second-token-of-user-42"
		sameUser    = `{"id":42,"username":"one-user"}`
	)
	stub := newUserStub(t, map[string]userAnswer{
		firstToken:  {status: http.StatusOK, body: sameUser},
		secondToken: {status: http.StatusOK, body: sameUser},
	})
	pool := New(testConfig(stub.url), testFactory())

	first, err := pool.GetOrCreateEntry(firstToken, stub.url, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(first token): %v", err)
	}
	second, err := pool.GetOrCreateEntry(secondToken, stub.url, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(second token): %v", err)
	}

	t.Run("two entries", func(t *testing.T) {
		if first == second {
			t.Fatal("both tokens resolved to one entry; the pool keyed them on something other than the credential")
		}
		if got := pool.Size(); got != 2 {
			t.Errorf("pool size = %d, want 2, one entry per token", got)
		}
		if first.Owner() == "" || second.Owner() == "" {
			t.Fatalf("owners = %q and %q; an entry was minted with no owner", first.Owner(), second.Owner())
		}
		if first.Owner() == second.Owner() {
			t.Errorf("both entries carry owner %q; one entry's notifications would reach the other's sessions", first.Owner())
		}
		if first.Client() == second.Client() {
			t.Error("both entries share one client; one token's requests would run with the other's credential")
		}
	})

	t.Run("one tenant", func(t *testing.T) {
		for name, entry := range map[string]*Entry{"first": first, "second": second} {
			t.Run(name, func(t *testing.T) {
				if got := entry.Config().GitLabURL; got != stub.url {
					t.Errorf("instance = %q, want the canonical %q", got, stub.url)
				}
				if got := entry.Identity(); got.UserID != "42" || !got.Resolved() {
					t.Errorf("identity = %+v, want user 42", got)
				}
			})
		}
	})
}

// TestEntry_ABotTokenAndItsCreator_AreTwoTenants pins that a project access
// token and the personal access token of the user who created it resolve to two
// tenants.
//
// GitLab makes a project access token's bearer a bot user of its own, with its
// own id, and the tenant policy specification makes each bot a tenant of its own
// rather than folding it into the human who made it (tenant-policy-spec.md, The
// tenant): GitLab shows a bot's owning resource only to administrators, and the
// generated username is not an API contract. The pool resolves the identity
// GitLab answers and reads nothing else, so the two identities differ however
// the bot's username reads.
func TestEntry_ABotTokenAndItsCreator_AreTwoTenants(t *testing.T) {
	const (
		creatorToken = "glpat-token-of-the-creator"
		botToken     = "glpat-project-access-token"
	)
	stub := newUserStub(t, map[string]userAnswer{
		creatorToken: {status: http.StatusOK, body: `{"id":42,"username":"creator"}`},
		botToken:     {status: http.StatusOK, body: `{"id":99,"bot":true,"username":"project_7_bot_5e9f0c1a"}`},
	})
	pool := New(testConfig(stub.url), testFactory())

	creator, err := pool.GetOrCreateEntry(creatorToken, stub.url, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(creator): %v", err)
	}
	bot, err := pool.GetOrCreateEntry(botToken, stub.url, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(bot): %v", err)
	}

	if got := creator.Identity(); got.UserID != "42" || got.Username != "creator" {
		t.Errorf("creator identity = %+v, want user 42", got)
	}
	if got := bot.Identity(); got.UserID != "99" || got.Username != "project_7_bot_5e9f0c1a" {
		t.Errorf("bot identity = %+v, want user 99, the bot's own", got)
	}
	if creator.Config().GitLabURL != bot.Config().GitLabURL {
		t.Fatalf("instances = %q and %q; the two tenants must differ in the user alone",
			creator.Config().GitLabURL, bot.Config().GitLabURL)
	}
	if creator.Identity().UserID == bot.Identity().UserID {
		t.Error("the bot resolved to its creator's user; a bot must be a tenant of its own")
	}
	if creator.Owner() == bot.Owner() {
		t.Errorf("both entries carry owner %q", creator.Owner())
	}
}

// TestEntry_OAuthModeUnresolvedUser_IsAdmittedAsUnknown pins what an OAuth
// credential whose user lookup fails is admitted as: an entry with an unknown
// identity, and not a refusal.
//
// The tenant policy specification makes an identity GitLab did not answer
// unknown, never anonymous and never a reason to refuse, because a GitLab
// outage must not become a lockout (tenant-policy-spec.md, The tenant); a
// decision that needs the tenant falls back to the entry, which is why the
// entry's owner must exist whatever the lookup said. IDN-008 names the code
// that applies the rule. [TestIdentityFor_UnresolvableUser_ReportsUnknown]
// covers a lookup answered with no id in legacy mode; this is the OAuth mode,
// with the scopes the verifier already resolved handed to the pool, and a
// lookup GitLab failed outright.
//
// A 500 is no verdict for the admission probe, so the build goes on; the
// lookup is a GET the client retries, so this test waits out the client's
// retry policy before the entry is built.
func TestEntry_OAuthModeUnresolvedUser_IsAdmittedAsUnknown(t *testing.T) {
	const oauthToken = "gloas-oauth-access-token"
	stub := newUserStub(t, map[string]userAnswer{
		oauthToken: {status: http.StatusInternalServerError, body: `{"message":"500 Internal Server Error"}`},
	})
	cfg := testConfig(stub.url)
	cfg.AuthMode = config.AuthModeOAuth
	// Scope detection is on, as it is in a deployment, and the verifier's
	// scopes are handed in: the pool must then ask GitLab nothing about them.
	cfg.IgnoreScopes = false
	verifiedScopes := []string{"api"}
	pool := New(cfg, testFactory())

	entry, err := pool.GetOrCreateEntry(oauthToken, stub.url, verifiedScopes)
	if err != nil {
		t.Fatalf("GetOrCreateEntry: %v; an unknown identity must not refuse the credential", err)
	}

	if entry.Owner() == "" {
		t.Error("the entry has no owner; a decision falling back to the entry would have nothing to fall back to")
	}
	if got := entry.Identity(); got.Resolved() {
		t.Errorf("identity = %+v, want unknown: GitLab answered no user", got)
	}
	if got := entry.Config().TokenScopes; len(got) != 1 || got[0] != "api" {
		t.Errorf("token scopes = %v, want the verified %v", got, verifiedScopes)
	}
	// The probe and the lookup both asked /api/v4/user, so an unknown identity
	// here is GitLab's answer and not a lookup that never ran.
	if got := stub.calls.Load(); got < 2 {
		t.Errorf("/api/v4/user was asked %d times, want the probe and the identity lookup at least", got)
	}
	if got, all := stub.bearer.Load(), stub.calls.Load(); got != all {
		t.Errorf("%d of %d requests carried a Bearer credential; OAuth mode sends every one that way", got, all)
	}
}

// TestAdmitted_AnswersOnlyForAnEntryTheNextRequestWouldReuse verifies the
// lookup the HTTP front door exempts from its per-address authentication
// budget.
//
// The exemption is sound only while this answers "yes" exclusively for a
// credential the next request would be served from memory. Every "yes" it gets
// wrong is a request the front door lets past a block and then sends to GitLab,
// which is the cost the block exists to prevent — so an entry GitLab has since
// refused, and one past the revalidation ceiling, both have to read as "no":
// each is dropped and rebuilt on the next request, and a rebuild is a round
// trip.
func TestAdmitted_AnswersOnlyForAnEntryTheNextRequestWouldReuse(t *testing.T) {
	var userCalls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"17.0.0"}`))
	})
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		userCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":4242,"username":"pooled-user"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	newPool := func(opts ...Option) *ServerPool {
		return New(testConfig(srv.URL), func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
			return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
		}, opts...)
	}

	pool := newPool()
	if pool.Admitted("glpat-unknown", srv.URL) {
		t.Error("a credential the pool has never built an entry for must not be admitted")
	}

	entry, err := pool.GetOrCreateEntry("glpat-known", srv.URL, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry: %v", err)
	}
	before := userCalls.Load()
	if !pool.Admitted("glpat-known", srv.URL) {
		t.Fatal("a credential the pool just built an entry for must be admitted")
	}
	if got := userCalls.Load(); got != before {
		t.Errorf("the lookup made %d upstream call(s); it must be a map read", got-before)
	}

	if pool.Admitted("glpat-known", "https://elsewhere.example.com") {
		t.Error("an entry admits its own instance only: a token means nothing away from the GitLab that issued it")
	}
	if pool.Admitted("", srv.URL) || pool.Admitted("glpat-known", "") {
		t.Error("half a key is not a credential the pool holds")
	}

	// GitLab refused this entry's credential on a call. The next request
	// rebuilds, so this one is no longer free.
	entry.rejected.Store(true)
	if pool.Admitted("glpat-known", srv.URL) {
		t.Error("an entry whose credential GitLab has refused must not be admitted")
	}

	stalePool := newPool(WithMaxCredentialAge(time.Nanosecond))
	if _, staleErr := stalePool.GetOrCreateEntry("glpat-known", srv.URL, nil); staleErr != nil {
		t.Fatalf("GetOrCreateEntry on the stale-ceiling pool: %v", staleErr)
	}
	time.Sleep(time.Millisecond)
	if stalePool.Admitted("glpat-known", srv.URL) {
		t.Error("an entry past the revalidation ceiling must not be admitted; the next request re-verifies it")
	}
}

// TestWithBaseContext_ShutdownReleasesEntryConstruction verifies that the
// GitLab lookups which build an entry are bounded by a lifetime the caller
// owns, so shutdown does not leave them running.
//
// They are deliberately not derived from the request that triggered them — an
// entry is shared by every request carrying the same credential, so one client
// disconnecting must not abort work others are waiting on. That justifies
// ignoring the request context; it does not justify ignoring shutdown, which
// is what context.Background() did: the probe went on until its own five
// second timeout with nothing left to serve.
//
// Cancellation releases the call rather than failing construction. The
// credential probe reports "not rejected" when it cannot reach GitLab at all,
// which is the correct reading — an unreachable instance is not a verdict on
// the token — so what is asserted here is promptness, not an error.
func TestWithBaseContext_ShutdownReleasesEntryConstruction(t *testing.T) {
	release := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, r *http.Request) {
		// Hold the probe open until the test cancels the base context, so
		// cancellation is what ends the call rather than a race with the
		// response.
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"17.0.0"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	defer close(release)

	baseCtx, shutdown := context.WithCancel(context.Background())
	cfg := testConfig(srv.URL)
	cfg.IgnoreScopes = true
	pool := New(cfg, func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	}, WithBaseContext(func() context.Context { return baseCtx }))

	done := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		_, _ = pool.GetOrCreate("glpat-shutdown", srv.URL)
		done <- time.Since(start)
	}()

	// Give the probe time to reach the handler before shutting down.
	time.Sleep(50 * time.Millisecond)
	shutdown()

	select {
	case elapsed := <-done:
		// credentialCheckTimeout is 5s; anything near it means the lookups
		// ran to their own bound with the server already gone.
		if elapsed > 2*time.Second {
			t.Errorf("entry construction took %v after shutdown; it should be released promptly", elapsed)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("entry construction never returned after the base context was cancelled")
	}
}

// TestNew_WithoutBaseContext_StillBuildsEntries verifies the default: a pool
// created without the option behaves as before, so every existing caller and
// test keeps working.
func TestNew_WithoutBaseContext_StillBuildsEntries(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"17.0.0"}`))
	})
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":9,"username":"default-ctx"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cfg := testConfig(srv.URL)
	cfg.IgnoreScopes = true
	pool := New(cfg, func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	})

	if _, err := pool.GetOrCreate("glpat-default", srv.URL); err != nil {
		t.Fatalf("GetOrCreate without WithBaseContext: %v", err)
	}
	// A nil function, and a function returning nil, both fall back to
	// Background rather than turning into a panic on the first lookup.
	pool2 := New(cfg, func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	}, WithBaseContext(nil))
	if _, err := pool2.GetOrCreate("glpat-nil-ctx", srv.URL); err != nil {
		t.Fatalf("GetOrCreate with a nil base-context function: %v", err)
	}
	pool3 := New(cfg, func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	}, WithBaseContext(func() context.Context { return nil }))
	if _, err := pool3.GetOrCreate("glpat-nil-return", srv.URL); err != nil {
		t.Fatalf("GetOrCreate with a base-context function returning nil: %v", err)
	}
}

// TestGetOrCreate_ConcurrentCallersShareOneBuild verifies that callers racing
// for the same credential collapse into a single build.
//
// A client that opens several connections at once — the normal startup burst —
// used to cost one credential probe, one tier lookup, one scope lookup and one
// identity lookup per connection, all for a single credential, with every
// result but one discarded. The waiters block exactly as long as they would
// have blocked building it themselves, so nothing is slower.
func TestGetOrCreate_ConcurrentCallersShareOneBuild(t *testing.T) {
	var builds atomic.Int32
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		builds.Add(1)
		// Long enough that every caller is inside the race window.
		time.Sleep(50 * time.Millisecond)
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	})

	const callers = 20
	var wg sync.WaitGroup
	servers := make([]*mcp.Server, callers)
	for i := range callers {
		wg.Go(func() {
			srv, _ := pool.GetOrCreate("glpat-same", stubGitLabBase)
			servers[i] = srv
		})
	}
	wg.Wait()

	if got := builds.Load(); got != 1 {
		t.Errorf("factory ran %d times for %d concurrent callers sharing one credential, want 1", got, callers)
	}
	for i, srv := range servers {
		if srv == nil {
			t.Errorf("caller %d got no server", i)
			continue
		}
		if srv != servers[0] {
			t.Errorf("caller %d got a different server; every caller must share the one entry", i)
		}
	}
	// Every caller found no entry when it asked, so every caller is a miss:
	// Hits plus Misses must still be the number of calls.
	if stats := pool.Stats(); stats.Hits+stats.Misses != callers {
		t.Errorf("Hits(%d) + Misses(%d) = %d, want %d", stats.Hits, stats.Misses, stats.Hits+stats.Misses, callers)
	}
}

// TestGetOrCreate_ConcurrentDistinctKeysDoNotSerialize verifies the other half
// of the trade: collapsing same-key builds must not put different credentials
// behind one another, which is what building under the pool lock would do.
func TestGetOrCreate_ConcurrentDistinctKeysDoNotSerialize(t *testing.T) {
	release := make(chan struct{})
	var started atomic.Int32

	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		started.Add(1)
		<-release
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	})

	const callers = 5
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			_, _ = pool.GetOrCreate(fmt.Sprintf("glpat-distinct-%d", i), stubGitLabBase)
		})
	}

	// All five builds must be in flight at once. If they were serialized, only
	// the first would have started.
	deadline := time.Now().Add(5 * time.Second)
	for started.Load() < callers && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	inFlight := started.Load()
	close(release)
	wg.Wait()

	if inFlight != callers {
		t.Errorf("%d of %d distinct-key builds were in flight together; distinct credentials are being serialized", inFlight, callers)
	}
}

// TestGetOrCreate_AfterLifetimeCancel_DoesNotBuild verifies that once the
// pool's base context is done, GetOrCreate refuses to build a new entry rather
// than running the credential probe, tier and scope lookups and the factory
// after shutdown has begun.
//
// The credential probe reports "not rejected" when it cannot reach GitLab,
// which on a cancelled context would wave the build through; the factory has
// no context of its own, so its tool-registration work would still run and
// could delay a graceful shutdown. The guard stops it at the door.
func TestGetOrCreate_AfterLifetimeCancel_DoesNotBuild(t *testing.T) {
	var builds atomic.Int32
	baseCtx, cancel := context.WithCancel(context.Background())
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		builds.Add(1)
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	}, WithBaseContext(func() context.Context { return baseCtx }))

	cancel()

	srv, err := pool.GetOrCreate("glpat-after-shutdown", stubGitLabBase)
	if err == nil {
		t.Error("GetOrCreate built an entry after the lifetime was cancelled")
	}
	if srv != nil {
		t.Error("a server was returned despite the cancelled lifetime")
	}
	if builds.Load() != 0 {
		t.Errorf("the factory ran %d times after shutdown; it should not run at all", builds.Load())
	}
	if pool.Size() != 0 {
		t.Errorf("pool.Size() = %d, want 0 — nothing should have been inserted", pool.Size())
	}
}

// TestGetOrCreate_FactoryReturnsNoServer_IsNeverCached verifies that a
// factory which reports success while handing back no server is refused at
// construction, and that nothing is left behind for the next caller.
//
// The second call is the assertion that matters. Rejecting the nil on the way
// out of the build only protects the caller who triggered it; if the entry is
// still cached, every later caller for that credential takes the fast path,
// finds it, and receives a nil server with a nil error — the dereference the
// check exists to prevent, now with nothing to diagnose it by. One transient
// factory fault would poison that key for the life of the process.
func TestGetOrCreate_FactoryReturnsNoServer_IsNeverCached(t *testing.T) {
	pool := New(testConfig(stubGitLabBase), func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return nil, nil //nolint:nilnil // the point of the test: success reported with nothing built
	})

	srv, err := pool.GetOrCreate("glpat-nil-server", stubGitLabBase)
	if err == nil {
		t.Fatal("GetOrCreate() error = nil, want a refusal when the factory built nothing")
	}
	if srv != nil {
		t.Errorf("GetOrCreate() server = %v, want nil alongside the error", srv)
	}
	if pool.Size() != 0 {
		t.Errorf("Size() = %d, want 0: a failed build must leave nothing cached", pool.Size())
	}

	// The same credential again must fail the same way, not silently hand
	// back the cached nil.
	srv, err = pool.GetOrCreate("glpat-nil-server", stubGitLabBase)
	if err == nil {
		t.Fatal("second GetOrCreate() error = nil: a poisoned entry survived the first failure")
	}
	if srv != nil {
		t.Errorf("second GetOrCreate() server = %v, want nil", srv)
	}
}

// TestLifetime_BaseContextYieldingNil_FallsBackToBackground verifies that a
// base-context function returning nil does not propagate that nil into entry
// construction.
//
// The function is supplied by the embedder, so it can legitimately return nil
// before the server's context exists. Passing nil down would panic inside the
// GitLab client rather than at the call site, so the pool substitutes a real
// context and carries on: losing shutdown propagation for that build is a far
// smaller failure than crashing the request.
func TestLifetime_BaseContextYieldingNil_FallsBackToBackground(t *testing.T) {
	pool := New(testConfig(stubGitLabBase), func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	}, WithBaseContext(func() context.Context { return nil }))

	if pool.lifetime() == nil {
		t.Fatal("lifetime() = nil, want a usable context")
	}
	srv, err := pool.GetOrCreate("glpat-nil-base-context", stubGitLabBase)
	if err != nil {
		t.Fatalf("GetOrCreate() error = %v, want the build to proceed", err)
	}
	if srv == nil {
		t.Error("GetOrCreate() server = nil, want a server")
	}
}

// TestStartIdleEviction_NilContextAndDisabled_DoesNotPanic verifies that idle
// eviction tolerates a nil context and stays quiet when it is switched off.
//
// A caller that passes an uninitialized context gets a defensive substitute
// rather than a panic in a background goroutine, where it would take the
// process down with a stack trace pointing away from the mistake.
func TestStartIdleEviction_NilContextAndDisabled_DoesNotPanic(t *testing.T) {
	pool := New(testConfig(stubGitLabBase), func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	}, WithIdleTimeout(0))

	//nolint:staticcheck // deliberately passes a nil context to exercise the guard
	pool.StartIdleEviction(nil)

	// Disabled means no sweeper: an entry stays put however long it sits.
	if _, err := pool.GetOrCreate("glpat-never-evicted", stubGitLabBase); err != nil {
		t.Fatalf("GetOrCreate() error = %v", err)
	}
	if pool.Size() != 1 {
		t.Errorf("Size() = %d, want 1", pool.Size())
	}
}

// TestPool_OnEvictFiresOnEveryRemovalPath pins that a caller keeping its own
// per-server state is told about every way an entry can leave the pool.
//
// cmd/server maps each pooled server to the tag its session IDs carry. That map
// had no cleanup path, so it grew past --max-http-clients on credential churn
// and every stale key kept a whole server — its GitLab client and its
// registered tool surface — reachable. The pool's size bound only means
// something if every removal path reports itself, which is why dropEntry is now
// the single place an entry leaves the map.
func TestPool_OnEvictFiresOnEveryRemovalPath(t *testing.T) {
	newRecordingPool := func(evicted *[]*mcp.Server, mu *sync.Mutex, opts ...Option) *ServerPool {
		record := WithOnEvict(func(entry *Entry, _ EvictionCause) {
			mu.Lock()
			defer mu.Unlock()
			*evicted = append(*evicted, entry.Server())
		})
		return New(testConfig(stubGitLabBase), testFactory(), append([]Option{record}, opts...)...)
	}

	t.Run("LRU pressure", func(t *testing.T) {
		var mu sync.Mutex
		var evicted []*mcp.Server

		pool := newRecordingPool(&evicted, &mu, WithMaxSize(1))
		first, err := pool.GetOrCreate("glpat-one", stubGitLabBase)
		if err != nil {
			t.Fatalf("first entry: %v", err)
		}
		if _, secondErr := pool.GetOrCreate("glpat-two", stubGitLabBase); secondErr != nil {
			t.Fatalf("second entry: %v", secondErr)
		}

		mu.Lock()
		defer mu.Unlock()
		if len(evicted) != 1 {
			t.Fatalf("onEvict fired %d times, want 1", len(evicted))
		}
		if evicted[0] != first {
			t.Error("onEvict named a server other than the one the pool dropped")
		}
	})

	t.Run("Close", func(t *testing.T) {
		var mu sync.Mutex
		var evicted []*mcp.Server

		pool := newRecordingPool(&evicted, &mu)
		for _, token := range []string{"glpat-a", "glpat-b"} {
			t.Run(token, func(t *testing.T) {
				if _, err := pool.GetOrCreate(token, stubGitLabBase); err != nil {
					t.Fatalf("entry %s: %v", token, err)
				}
			})
		}
		pool.Close()

		mu.Lock()
		defer mu.Unlock()
		if len(evicted) != 2 {
			t.Errorf("onEvict fired %d times on Close, want 2 — shutdown must release the caller's state too", len(evicted))
		}
	})

	t.Run("no callback registered", func(t *testing.T) {
		pool := New(testConfig(stubGitLabBase), testFactory(), WithMaxSize(1))
		if _, err := pool.GetOrCreate("glpat-one", stubGitLabBase); err != nil {
			t.Fatalf("first entry: %v", err)
		}
		if _, err := pool.GetOrCreate("glpat-two", stubGitLabBase); err != nil {
			t.Fatalf("second entry: %v", err)
		}
		if got := pool.Size(); got != 1 {
			t.Errorf("Size() = %d, want 1 — eviction must work with no callback registered", got)
		}
	})
}

// TestStartRevalidation_PanickingEvictionCallback_DoesNotKillTheProcess covers
// the recover the revalidation goroutine runs behind.
//
// Eviction calls back into code the pool does not own — the HTTP server's
// callback that forgets a session's tags — and a panic there arrives on the
// pool's own goroutine, where nothing above it can recover: an unrecovered
// panic on a background goroutine takes the whole process down, so a bug in a
// callback would stop a server that is otherwise serving every other
// credential. The test's assertion is that it returns at all; without the
// recover the test binary dies rather than failing.
func TestStartRevalidation_PanickingEvictionCallback_DoesNotKillTheProcess(t *testing.T) {
	var reachable atomic.Bool
	reachable.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !reachable.Load() {
			http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"17.0.0"}`))
	}))
	defer srv.Close()

	pool := New(testConfig(srv.URL), testFactory(),
		WithRevalidateInterval(10*time.Millisecond),
		WithOnEvict(func(*Entry, EvictionCause) { panic("a callback outside the pool") }),
	)
	if _, err := pool.GetOrCreate("glpat-revalidate", srv.URL); err != nil {
		t.Fatalf("GetOrCreate: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reachable.Store(false)
	pool.StartRevalidation(ctx)

	deadline := time.Now().Add(10 * time.Second)
	for pool.Size() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the entry whose token stopped verifying was never evicted")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The panic unwinds after the entry leaves the map and the failure is
	// counted after that, so waiting for the count is what separates
	// "recovered" from "about to crash the binary".
	deadline = time.Now().Add(5 * time.Second)
	for pool.Stats().RevalidationsFailed == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the failed revalidation was not counted")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// revalidationEntry inserts one entry into pool pointing at baseURL, with
// lastValidated set to the given moment, and returns its key.
func revalidationEntry(t *testing.T, pool *ServerPool, baseURL, token string, validatedAt time.Time) string {
	t.Helper()

	client, err := gitlabclient.NewClientWithTokenRetries(baseURL, token, false, true)
	if err != nil {
		t.Fatalf("building a client for %q: %v", token, err)
	}
	key := tokenHash(token)
	pool.entries[key] = &Entry{
		server:        mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.0"}, nil),
		client:        client,
		element:       pool.lru.PushFront(key),
		createdAt:     validatedAt,
		lastValidated: validatedAt,
		lastUsed:      validatedAt,
	}
	return key
}

// TestRevalidateAll_EvictsOnlyOnCredentialVerdict verifies that revalidation
// drops an entry only when GitLab actually judged the credential, and leaves
// it alone whenever the check failed to reach a verdict.
//
// Evicting on any error at all makes an instance that is unreachable, or
// answers 500 for ten seconds, drop every tenant's entry at once — and each is
// then rebuilt on its next request with a fresh credential probe, tier lookup,
// scope lookup and identity lookup, a thundering herd against an instance that
// has just come back. Admission already draws this distinction; the periodic
// path did not.
//
// The retained rows also assert lastValidated did not move, so a transient
// failure cannot pass for a successful check and postpone the real one. And
// every row that warns is held to what its warning says: the status GitLab
// answered with, 0 when none arrived, and on the warning that keeps an entry
// why no verdict was reached, since that one can repeat on every round and is
// all an operator has to tell a 500 from an instance that never answered.
func TestRevalidateAll_EvictsOnlyOnCredentialVerdict(t *testing.T) {
	tests := []struct {
		name          string
		status        int
		body          string
		unreachable   bool
		wantEvicted   bool
		wantFailed    int64
		wantTransient int64
		wantSucceeded int64
		wantRevalid   bool // lastValidated moved forward
	}{
		{name: "gitlab rejects the credential with 401", status: http.StatusUnauthorized, wantEvicted: true, wantFailed: 1},
		{name: "gitlab rejects the credential with 403", status: http.StatusForbidden, wantEvicted: true, wantFailed: 1},
		// GitLab accepted the token and refused the probe a fine-grained
		// permission, which is still GitLab taking the credential: the entry
		// is kept and counted as checked, the way an acceptance is.
		{
			name: "gitlab accepts the credential and refuses the probe User: Read", status: http.StatusForbidden,
			body: userReadRefusalBody, wantSucceeded: 1, wantRevalid: true,
		},
		{name: "instance answers 500", status: http.StatusInternalServerError, wantTransient: 1},
		{name: "instance answers 404", status: http.StatusNotFound, wantTransient: 1},
		{name: "instance is unreachable", unreachable: true, wantTransient: 1},
		{name: "instance answers 200", status: http.StatusOK, wantSucceeded: 1, wantRevalid: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var baseURL string
			if tt.unreachable {
				// A dead endpoint hangs up on every connection before any
				// response and keeps its port, so what the probe meets is a
				// transport error rather than any HTTP status, and no other
				// listener can be given the address and answer instead.
				baseURL = netfixture.DeadEndpoint(t)
			} else {
				srv := httptest.NewServer(revalidationAnswer(tt.status, tt.body))
				t.Cleanup(srv.Close)
				baseURL = srv.URL
			}

			pool := New(testConfig(stubGitLabBase), testFactory())
			validatedAt := time.Now().Add(-30 * time.Minute)
			key := revalidationEntry(t, pool, baseURL, "tok-"+tt.name, validatedAt)
			captured := captureLogs(t)

			pool.revalidateAll(context.Background())

			entry, stillThere := pool.entries[key]
			if stillThere == tt.wantEvicted {
				t.Errorf("entry present = %v, want evicted = %v", stillThere, tt.wantEvicted)
			}
			assertRevalidationCounts(t, pool.Stats(), tt.wantFailed, tt.wantTransient, tt.wantSucceeded)
			if stillThere {
				if moved := entry.lastValidated.After(validatedAt); moved != tt.wantRevalid {
					t.Errorf("lastValidated moved = %v, want %v", moved, tt.wantRevalid)
				}
			}
			switch {
			case tt.wantFailed > 0:
				assertRevalidationWarning(t, captured, revalidationRefusedMessage, tt.status, false)
			case tt.wantTransient > 0:
				assertRevalidationWarning(t, captured, revalidationNoVerdictMessage, tt.status, true)
			}
		})
	}
}

// revalidationAnswer is the instance a revalidation row asks: a version
// document for 200, body under status when the row gives one, and otherwise
// the plain refusal GitLab writes for status.
func revalidationAnswer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if status == http.StatusOK {
			_, _ = w.Write([]byte(`{"version":"17.0.0","revision":"abc"}`))
			return
		}
		if body != "" {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return
		}
		http.Error(w, fmt.Sprintf(`{"message":"%d"}`, status), status)
	}
}

// The two warnings a revalidation round writes, as revalidateAll spells them.
const (
	revalidationRefusedMessage   = "server pool: gitlab rejected a pooled credential, evicting entry"
	revalidationNoVerdictMessage = "server pool: token revalidation could not reach a verdict, keeping entry"
)

// assertRevalidationWarning holds one revalidation warning to the status it
// reports and, where wantCause, to carrying the non-nil error that says why no
// verdict was reached.
func assertRevalidationWarning(t *testing.T, captured *capturedRecords, message string, wantStatus int, wantCause bool) {
	t.Helper()
	record, found := captured.find(message)
	if !found {
		t.Errorf("no %q warning was logged", message)
		return
	}
	if status, ok := logAttr(record, "status"); !ok || status.Int64() != int64(wantStatus) {
		t.Errorf("warning %q status = %v (present %t), want %d", message, status, ok, wantStatus)
	}
	if !wantCause {
		return
	}
	cause, ok := logAttr(record, "error")
	if err, isErr := cause.Any().(error); !ok || !isErr || err == nil {
		t.Errorf("warning %q error = %v (present %t), want the cause no verdict was reached", message, cause, ok)
	}
}

// assertRevalidationCounts checks the three revalidation outcomes a round can
// record, so a verdict is never counted as a transient failure or the reverse.
func assertRevalidationCounts(t *testing.T, s Snapshot, wantFailed, wantTransient, wantSucceeded int64) {
	t.Helper()
	if s.RevalidationsFailed != wantFailed {
		t.Errorf("RevalidationsFailed = %d, want %d", s.RevalidationsFailed, wantFailed)
	}
	if s.RevalidationsTransient != wantTransient {
		t.Errorf("RevalidationsTransient = %d, want %d", s.RevalidationsTransient, wantTransient)
	}
	if s.RevalidationsSucceeded != wantSucceeded {
		t.Errorf("RevalidationsSucceeded = %d, want %d", s.RevalidationsSucceeded, wantSucceeded)
	}
}

// TestGetOrCreate_CredentialCeilingForcesRebuild verifies an entry stops
// answering from cache once its credential has gone unchecked for longer than
// the pool's ceiling, and is rebuilt — which re-runs the credential probe.
//
// This is the bound that survives an operator turning revalidation off.
// Without it the fast path returns a cached entry and refreshes lastUsed with
// no re-verification, so an entry in continuous use is never re-checked and a
// revoked token keeps its admitted surface for the life of the process.
func TestGetOrCreate_CredentialCeilingForcesRebuild(t *testing.T) {
	tests := []struct {
		name      string
		age       time.Duration
		wait      time.Duration
		wantStale int64
		wantProbe bool // the credential was probed again on the second call
	}{
		{name: "inside the ceiling", age: time.Hour, wantStale: 0},
		{name: "past the ceiling", age: time.Millisecond, wait: 20 * time.Millisecond, wantStale: 1, wantProbe: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var probes atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/user") {
					probes.Add(1)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":7,"username":"probe","version":"17.0.0"}`))
			}))
			t.Cleanup(srv.Close)

			pool := New(testConfig(srv.URL), testFactory(), WithMaxCredentialAge(tt.age))

			first := mustGetOrCreate(t, pool, "glpat-ceiling", srv.URL)
			afterFirst := probes.Load()
			if afterFirst == 0 {
				t.Fatal("the first call did not probe the credential at all")
			}

			if tt.wait > 0 {
				time.Sleep(tt.wait)
			}
			second := mustGetOrCreate(t, pool, "glpat-ceiling", srv.URL)

			if probed := probes.Load() > afterFirst; probed != tt.wantProbe {
				t.Errorf("credential re-probed = %v, want %v", probed, tt.wantProbe)
			}
			if got := pool.Stats().StaleCredentialEvictions; got != tt.wantStale {
				t.Errorf("StaleCredentialEvictions = %d, want %d", got, tt.wantStale)
			}
			if sameServer := first == second; sameServer == tt.wantProbe {
				t.Errorf("second call returned the same server = %v, want %v", sameServer, !tt.wantProbe)
			}
		})
	}
}

// mustGetOrCreate returns the pooled server for a credential, failing the test
// if the pool refuses it.
func mustGetOrCreate(t *testing.T, pool *ServerPool, token, gitlabURL string) *mcp.Server {
	t.Helper()
	server, err := pool.GetOrCreate(token, gitlabURL)
	if err != nil {
		t.Fatalf("GetOrCreate(%q): %v", token, err)
	}
	return server
}

// TestGetOrCreate_CredentialCeilingRefusesARevokedToken verifies the rebuild
// the ceiling forces is a real check: once GitLab starts refusing the
// credential, the next request past the ceiling is refused too rather than
// being served the entry admitted before the revocation.
func TestGetOrCreate_CredentialCeilingRefusesARevokedToken(t *testing.T) {
	var revoked atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if revoked.Load() && strings.HasSuffix(r.URL.Path, "/user") {
			http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":7,"username":"probe","version":"17.0.0"}`))
	}))
	t.Cleanup(srv.Close)

	// Revalidation off, which is the supported setting that used to remove
	// the upper bound on the revocation window altogether.
	pool := New(testConfig(srv.URL), testFactory(),
		WithRevalidateInterval(0),
		WithMaxCredentialAge(time.Millisecond),
	)

	if _, err := pool.GetOrCreate("glpat-revoked", srv.URL); err != nil {
		t.Fatalf("GetOrCreate before revocation: %v", err)
	}

	revoked.Store(true)
	time.Sleep(20 * time.Millisecond)

	_, err := pool.GetOrCreate("glpat-revoked", srv.URL)
	if !errors.Is(err, ErrInvalidCredential) {
		t.Errorf("GetOrCreate after revocation error = %v, want %v", err, ErrInvalidCredential)
	}
}

// TestWithMaxCredentialAge_CannotBeDisabled verifies the ceiling option
// narrows but never removes the bound: a non-positive value falls back to the
// default rather than turning the check off, and a value beyond the supported
// range is clamped down.
func TestWithMaxCredentialAge_CannotBeDisabled(t *testing.T) {
	tests := []struct {
		name string
		set  time.Duration
		want time.Duration
	}{
		{name: "zero keeps the default", set: 0, want: DefaultMaxCredentialAge},
		{name: "negative keeps the default", set: -time.Hour, want: DefaultMaxCredentialAge},
		{name: "a shorter ceiling is honored", set: 5 * time.Minute, want: 5 * time.Minute},
		{name: "a longer ceiling is clamped", set: 72 * time.Hour, want: maxCredentialAgeCeiling},
		{name: "exactly the ceiling", set: maxCredentialAgeCeiling, want: maxCredentialAgeCeiling},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := New(testConfig(stubGitLabBase), testFactory(), WithMaxCredentialAge(tt.set))

			if pool.maxCredentialAge != tt.want {
				t.Errorf("maxCredentialAge = %v, want %v", pool.maxCredentialAge, tt.want)
			}
		})
	}
}

// TestEvictStaleCredential_LeavesFreshEntriesAlone verifies the
// stale-credential path drops nothing it was not asked to: a key that is gone,
// and a key another request has already rebuilt between the read lock that
// spotted the staleness and the write lock that acts on it, are both left as
// they are.
func TestEvictStaleCredential_LeavesFreshEntriesAlone(t *testing.T) {
	tests := []struct {
		name    string
		present bool
	}{
		{name: "the key is gone"},
		{name: "the key was rebuilt in the meantime", present: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := New(testConfig(stubGitLabBase), testFactory())
			key := "a key nothing was ever stored under"
			if tt.present {
				key = revalidationEntry(t, pool, stubGitLabBase, "tok-fresh", time.Now())
			}

			pool.evictStaleCredential(key)

			if _, stillThere := pool.entries[key]; stillThere != tt.present {
				t.Errorf("entry present = %v, want %v", stillThere, tt.present)
			}
			if got := pool.Stats().StaleCredentialEvictions; got != 0 {
				t.Errorf("StaleCredentialEvictions = %d, want 0", got)
			}
		})
	}
}

// TestEvictServer_DropsTheEntryHoldingThatServer verifies the escape hatch a
// background build failure needs.
//
// Under HTTP the catalog is registered on a goroutine, so the entry is already
// cached by the time a registration can fail. Without this the poisoned entry
// would serve every later request for that credential until an idle timeout or
// a revalidation happened to replace it, which is an hour by default; dropping
// it makes the next request rebuild, exactly as a synchronous failure does.
func TestEvictServer_DropsTheEntryHoldingThatServer(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	srv, err := pool.GetOrCreate("glpat-evict-me", stubGitLabBase)
	if err != nil {
		t.Fatalf("GetOrCreate() unexpected error: %v", err)
	}
	if pool.Size() != 1 {
		t.Fatalf("pool.Size() = %d before eviction, want 1", pool.Size())
	}

	if !pool.EvictServer(srv) {
		t.Fatal("EvictServer() reported it found nothing, but the entry was just created")
	}
	if pool.Size() != 0 {
		t.Errorf("pool.Size() = %d after eviction, want 0", pool.Size())
	}

	// The credential still works: eviction drops a build, not a token.
	rebuilt, err := pool.GetOrCreate("glpat-evict-me", stubGitLabBase)
	if err != nil {
		t.Fatalf("GetOrCreate() after eviction: %v", err)
	}
	if rebuilt == srv {
		t.Error("GetOrCreate() returned the evicted server rather than rebuilding")
	}
}

// TestEvictServer_AServerThePoolDoesNotHold_IsReportedRatherThanGuessedAt
// verifies that the linear scan says so instead of evicting something else.
func TestEvictServer_AServerThePoolDoesNotHold_IsReportedRatherThanGuessedAt(t *testing.T) {
	cfg := testConfig(stubGitLabBase)
	pool := New(cfg, testFactory())

	if _, err := pool.GetOrCreate("glpat-keep-me", stubGitLabBase); err != nil {
		t.Fatalf("GetOrCreate() unexpected error: %v", err)
	}

	stranger, err := New(testConfig(stubGitLabBase), testFactory()).GetOrCreate("glpat-other-pool", stubGitLabBase)
	if err != nil {
		t.Fatalf("building a server in another pool: %v", err)
	}

	if pool.EvictServer(stranger) {
		t.Error("EvictServer() claimed to evict a server this pool never held")
	}
	if pool.EvictServer(nil) {
		t.Error("EvictServer(nil) claimed to evict something")
	}
	if pool.Size() != 1 {
		t.Errorf("pool.Size() = %d, want the untouched entry to survive", pool.Size())
	}
}

// blockingGitLabStub answers every request only once release is closed, and
// reports the highest number of requests it ever held at the same time.
//
// It is how the concurrency ceiling is observed: the pool's credential probe is
// a single GET, so "probes in flight" and "requests this stub is holding" are
// the same number.
type blockingGitLabStub struct {
	server   *httptest.Server
	release  chan struct{}
	inside   atomic.Int64
	peak     atomic.Int64
	entered  chan struct{}
	released sync.Once
}

// releaseAll unblocks every held request. It is safe to call more than once,
// which matters because a test releases explicitly and t.Cleanup releases again
// on the way out.
func (s *blockingGitLabStub) releaseAll() {
	s.released.Do(func() { close(s.release) })
}

// newBlockingGitLabStub starts the stub. Callers must close its release
// channel, which t.Cleanup does, or every held request leaks until the test
// binary exits.
func newBlockingGitLabStub(t *testing.T) *blockingGitLabStub {
	t.Helper()
	stub := &blockingGitLabStub{
		release: make(chan struct{}),
		entered: make(chan struct{}, 1024),
	}
	stub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		now := stub.inside.Add(1)
		for {
			high := stub.peak.Load()
			if now <= high || stub.peak.CompareAndSwap(high, now) {
				break
			}
		}
		select {
		case stub.entered <- struct{}{}:
		default:
		}
		select {
		case <-stub.release:
		case <-r.Context().Done():
		}
		stub.inside.Add(-1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(func() {
		stub.releaseAll()
		stub.server.Close()
	})
	return stub
}

// waitForRequests blocks until n requests have reached the handler, or fails
// the test if they do not arrive in time.
func (s *blockingGitLabStub) waitForRequests(t *testing.T, n int) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for range n {
		select {
		case <-s.entered:
		case <-deadline:
			t.Fatalf("only %d of %d probes reached GitLab", s.inside.Load(), n)
		}
	}
}

// TestGetOrCreate_BoundsConcurrentCredentialProbes verifies the pool never has
// more than maxConcurrentCredentialProbes credential probes in flight.
//
// The singleflight group collapses concurrent requests for the same credential
// and therefore bounds nothing here: every invented token is a distinct key, so
// before the ceiling existed an unauthenticated flood of them was relayed to
// the configured GitLab instance one probe per token, at whatever rate it
// arrived. This is the measure that covers the distributed variant of that,
// where each source stays under the front door's failure budget and no request
// is ever blocked.
func TestGetOrCreate_BoundsConcurrentCredentialProbes(t *testing.T) {
	stub := newBlockingGitLabStub(t)
	cfg := testConfig(stub.server.URL)
	pool := New(cfg, testFactory())

	const callers = maxConcurrentCredentialProbes * 3
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			// Distinct token per caller, so singleflight collapses nothing and
			// each one is a separate probe.
			_, _ = pool.GetOrCreate("glpat-flood-"+strconv.Itoa(i), stub.server.URL)
		})
	}

	stub.waitForRequests(t, maxConcurrentCredentialProbes)
	// Give any unbounded surplus a chance to arrive before reading the peak, so
	// a passing result means the ceiling held rather than that the test looked
	// early.
	time.Sleep(200 * time.Millisecond)
	peak := stub.peak.Load()

	stub.releaseAll()
	wg.Wait()

	if peak > maxConcurrentCredentialProbes {
		t.Errorf("peak concurrent credential probes = %d, want at most %d", peak, maxConcurrentCredentialProbes)
	}
	if peak == 0 {
		t.Error("no credential probe reached GitLab; the test observed nothing")
	}
}

// TestGetOrCreate_SaturatedProbeQueueIsRetryableNotUnauthorized verifies what a
// caller is told when every probe slot is taken.
//
// The distinction is the whole point of the separate error. Nothing was learned
// about the credential, so answering 401 would tell a client holding a
// perfectly good token to reauthorize because the server was busy, and would
// charge the failure to an authentication budget that exists to count rejected
// credentials. ErrCredentialProbeBusy is neither ErrInvalidCredential nor
// wrapped around it, so the HTTP gate's own branch maps it to 503.
func TestGetOrCreate_SaturatedProbeQueueIsRetryableNotUnauthorized(t *testing.T) {
	stub := newBlockingGitLabStub(t)
	cfg := testConfig(stub.server.URL)
	pool := New(cfg, testFactory(), func(p *ServerPool) {
		p.probeQueueTimeout = 50 * time.Millisecond
	})

	var wg sync.WaitGroup
	for i := range maxConcurrentCredentialProbes {
		wg.Go(func() {
			_, _ = pool.GetOrCreate("glpat-holder-"+strconv.Itoa(i), stub.server.URL)
		})
	}
	stub.waitForRequests(t, maxConcurrentCredentialProbes)

	_, err := pool.GetOrCreate("glpat-latecomer", stub.server.URL)

	stub.releaseAll()
	wg.Wait()

	if !errors.Is(err, ErrCredentialProbeBusy) {
		t.Fatalf("GetOrCreate() error = %v, want ErrCredentialProbeBusy", err)
	}
	if errors.Is(err, ErrInvalidCredential) {
		t.Error("a saturated probe queue must not read as a rejected credential")
	}
}

// TestAcquireProbeSlot_ShutdownDoesNotWaitOutTheQueue verifies a pool whose
// lifetime has ended stops waiting immediately instead of parking a build on a
// queue that will never move.
func TestAcquireProbeSlot_ShutdownDoesNotWaitOutTheQueue(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	pool := New(testConfig(stubGitLabBase), testFactory(), func(p *ServerPool) {
		p.baseContext = func() context.Context { return ctx }
		p.probeQueueTimeout = time.Hour
	})
	for range maxConcurrentCredentialProbes {
		if _, err := pool.acquireProbeSlot(); err != nil {
			t.Fatalf("acquireProbeSlot() unexpected error: %v", err)
		}
	}
	cancel()

	start := time.Now()
	release, err := pool.acquireProbeSlot()
	if err == nil {
		release()
		t.Fatal("acquireProbeSlot() error = nil, want the shutdown error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("acquireProbeSlot() error = %v, want it to wrap context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("acquireProbeSlot() waited %v after shutdown, want it to return at once", elapsed)
	}
}

// TestAcquireProbeSlot_ReleaseIsIdempotent verifies the returned release
// function gives the slot back exactly once.
//
// A release called twice would return a slot the pool never took, raising the
// effective ceiling by one every time it happened until the bound meant
// nothing.
func TestAcquireProbeSlot_ReleaseIsIdempotent(t *testing.T) {
	pool := New(testConfig(stubGitLabBase), testFactory())

	release, err := pool.acquireProbeSlot()
	if err != nil {
		t.Fatalf("acquireProbeSlot() unexpected error: %v", err)
	}
	release()
	release()

	if got := len(pool.probes); got != 0 {
		t.Errorf("slots held after a double release = %d, want 0", got)
	}
}

// perTokenUserGitLab answers /api/v4/user with a different user per token, and
// accepts every credential.
//
// The shared stub answers {} to everything, which makes every pooled entry's
// identity the zero value: a test comparing identities against it compares
// nothing. This is what a test asserting on identity needs.
func perTokenUserGitLab(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("PRIVATE-TOKEN")
		if token == "" {
			token, _ = strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		}
		w.Header().Set("Content-Type", "application/json")
		// The id is derived from the token so that two credentials differ in
		// both fields rather than only in the name. Encoded rather than
		// formatted: the token is the test's own literal, but writing a request
		// value into a response body unescaped is the shape a scanner objects
		// to wherever it appears.
		writeJSON(t, w, map[string]any{"id": len(token), "username": "user-" + token})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestEntry_AnswersForTheCredentialRatherThanForTheServer verifies the handle
// that replaced a bare *mcp.Server as the thing a caller holds.
//
// One server is now shared by every credential of a configuration shape, so a
// server pointer no longer answers "which credential is this". Everything that
// has to know keys on the entry instead, and on the opaque owner token it
// carries, so those have to be readable and distinct.
func TestEntry_AnswersForTheCredentialRatherThanForTheServer(t *testing.T) {
	// A GitLab that names a different user per token, so the identity facts
	// below compare something. Against the shared stub, which resolves no user
	// at all, every identity is the zero value and a constant Identity() passes.
	gitlab := perTokenUserGitLab(t)
	cfg := testConfig(gitlab)
	// One server for every credential, which is what a shape-shared factory
	// does and what makes the entry rather than the server the identity.
	shared := mcp.NewServer(&mcp.Implementation{Name: "shape", Version: "0.0.0"}, nil)
	pool := New(cfg, func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return shared, nil
	})

	first, err := pool.GetOrCreateEntry("glpat-first", gitlab, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(first): %v", err)
	}
	second, err := pool.GetOrCreateEntry("glpat-second", gitlab, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(second): %v", err)
	}

	facts := []struct {
		name string
		ok   func() bool
		want string
	}{
		{"one server serves the first credential", func() bool { return first.Server() == shared }, "the entry is not served by the shared server"},
		{"one server serves the second credential", func() bool { return second.Server() == shared }, "the entry is not served by the shared server"},
		{"each entry has a client", func() bool { return first.Client() != nil && second.Client() != nil }, "an entry was built with no GitLab client"},
		{"the clients are not shared", func() bool { return first.Client() != second.Client() }, "two credentials share one GitLab client"},
		{"the configuration names the instance", func() bool { return first.Config() != nil && first.Config().GitLabURL == gitlab }, "Config() does not name the instance the entry was built for"},
		// Whatever the lookup produced, the accessor reports it rather than a
		// second, independently resolved answer.
		{"the identity is the entry's own", func() bool { return first.Identity() == first.identity }, "Identity() does not report the entry's own"},
		{"the identity names the user behind the credential", func() bool {
			return first.Identity().Resolved() && first.Identity().Username == "user-glpat-first"
		}, "Identity() does not name the user this credential belongs to"},
		{"two credentials do not share an identity", func() bool {
			return first.Identity() != second.Identity()
		}, "two credentials report one identity; a constant would pass every other check here"},
		{"each entry has an owner token", func() bool { return first.Owner() != "" && second.Owner() != "" }, "an entry was built with no owner token"},
		{"the owner tokens are distinct", func() bool { return first.Owner() != second.Owner() }, "two credentials share one owner token"},
		// The handle is the one every pool line about the entry names it by,
		// so a line cmd/server writes about the same credential can name it
		// too (issue 1780), and it is the handle and never the token.
		{"the handle is the credential's", func() bool {
			return first.CredentialHash() == CredentialHash("glpat-first") && second.CredentialHash() == CredentialHash("glpat-second")
		}, "CredentialHash() is not the handle of the entry's credential"},
		{"the handle is the one the pool's lines name", func() bool { return first.CredentialHash() == first.credentialHash }, "CredentialHash() does not report the handle the entry was built with"},
	}
	for _, fact := range facts {
		t.Run(fact.name, func(t *testing.T) {
			if !fact.ok() {
				t.Error(fact.want)
			}
		})
	}

	// Nothing downstream may see a credential change identity between requests:
	// the owner token is what its sessions and notifications are filed under.
	again, againErr := pool.GetOrCreateEntry("glpat-first", gitlab, nil)
	if againErr != nil {
		t.Fatalf("GetOrCreateEntry(first, again): %v", againErr)
	}
	if again != first {
		t.Error("a second request for one credential returned a different entry")
	}
}

// TestEntry_TheZeroHandleAnswersTheZeroValues verifies that the accessors
// survive a nil entry.
//
// An eviction callback and the authentication gate both reach for these before
// they know an entry exists, and a panic in either would take a request or a
// pool sweep with it.
func TestEntry_TheZeroHandleAnswersTheZeroValues(t *testing.T) {
	var absent *Entry

	cases := []struct {
		name string
		zero func() bool
	}{
		{"Server", func() bool { return absent.Server() == nil }},
		{"Client", func() bool { return absent.Client() == nil }},
		{"Config", func() bool { return absent.Config() == nil }},
		{"Owner", func() bool { return absent.Owner() == "" }},
		{"Identity", func() bool { return !absent.Identity().Resolved() }},
		{"CredentialHash", func() bool { return absent.CredentialHash() == "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.zero() {
				t.Errorf("(*Entry)(nil).%s() answered something other than the zero value", tc.name)
			}
		})
	}
}

// TestWithOnInsert_FiresWithTheEntry verifies the hook that builds a
// credential's per-request state.
//
// It takes the entry rather than the server because the server is shared: told
// only "this server was inserted", the callback could not tell which credential
// it was being asked about, and every entry after the first would be missed.
func TestWithOnInsert_FiresWithTheEntry(t *testing.T) {
	var mu sync.Mutex
	var owners []string

	shared := mcp.NewServer(&mcp.Implementation{Name: "shape", Version: "0.0.0"}, nil)
	pool := New(testConfig(stubGitLabBase), func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return shared, nil
	}, WithOnInsert(func(entry *Entry) bool {
		mu.Lock()
		defer mu.Unlock()
		owners = append(owners, entry.Owner())
		return true
	}))

	for _, token := range []string{"glpat-one", "glpat-two"} {
		t.Run(token, func(t *testing.T) {
			if _, err := pool.GetOrCreateEntry(token, stubGitLabBase, nil); err != nil {
				t.Fatalf("GetOrCreateEntry(%s): %v", token, err)
			}
		})
	}

	mu.Lock()
	defer mu.Unlock()
	if len(owners) != 2 {
		t.Fatalf("the insert hook fired %d times for two credentials, want 2", len(owners))
	}
	if owners[0] == "" || owners[0] == owners[1] {
		t.Errorf("the hook was handed owners %q and %q, want two distinct non-empty tokens", owners[0], owners[1])
	}
}

// TestWithOnInsert_ARefusedEntry_IsGoneBeforeTheBuildReturns covers the other
// half of a failed background registration: the entry inserted after the
// eviction that followed the failure had already scanned the pool.
//
// The callback is the only thing that can see that case, and what it does about
// it has to be finished before [ServerPool.GetOrCreateEntry] returns. The
// request that built the entry is about to be answered with the refusal its
// unusable server produces, and a client that is told to retry retries: it must
// not find this entry still cached, because that answers it from the same dead
// server and rebuilds nothing. Evicting on a goroutine left exactly that gap,
// which is issue 672.
//
// The entry is still returned, since that one request has to be answered with
// something, and the next call builds a new one.
func TestWithOnInsert_ARefusedEntry_IsGoneBeforeTheBuildReturns(t *testing.T) {
	var builds atomic.Int64
	var refusals atomic.Int64
	var evictions atomic.Int64
	pool := New(testConfig(stubGitLabBase), func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		builds.Add(1)
		return mcp.NewServer(&mcp.Implementation{Name: "shape", Version: "0.0.0"}, nil), nil
	}, WithOnInsert(func(*Entry) bool {
		refusals.Add(1)
		return false
	}), WithOnEvict(func(*Entry, EvictionCause) {
		evictions.Add(1)
	}))

	first, err := pool.GetOrCreateEntry("glpat-refused", stubGitLabBase, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry: %v", err)
	}
	if first == nil {
		t.Fatal("GetOrCreateEntry returned no entry; the request that built it has nothing to answer with")
	}
	if pool.Size() != 0 {
		t.Errorf("pool.Size() = %d with the build's caller still holding its answer, want 0: "+
			"the entry its own callback refused is cached, and a retry would be served from it", pool.Size())
	}

	second, err := pool.GetOrCreateEntry("glpat-refused", stubGitLabBase, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry (retry): %v", err)
	}
	if second == first {
		t.Error("the retry was handed the entry the callback refused, not a fresh one")
	}
	if got := builds.Load(); got != 2 {
		t.Errorf("the factory ran %d time(s) for two requests, want 2: the retry did not rebuild", got)
	}
	if got := refusals.Load(); got != 2 {
		t.Errorf("the insert callback ran %d time(s), want 2", got)
	}
	if got := evictions.Load(); got != 2 {
		t.Errorf("the evict callback ran %d time(s), want 2: a refused entry was in the pool and must be "+
			"reported leaving it, or the caller's per-entry state outlives it", got)
	}
	if got := pool.Stats().RebuildEvictions; got != 2 {
		t.Errorf("RebuildEvictions = %d, want 2: a refused insertion is the same failure EvictServer counts", got)
	}
}

// TestEvictServer_DropsEveryEntryServedByThatServer verifies the eviction a
// failed background registration needs, now that one failure is everybody's.
//
// A registration runs once per configuration shape and the server it produces
// serves every credential of that shape, so a registration that failed failed
// for all of them. Stopping at the first match would leave the rest holding a
// server with no tools, which is the exact condition this exists to clear.
func TestEvictServer_DropsEveryEntryServedByThatServer(t *testing.T) {
	shared := mcp.NewServer(&mcp.Implementation{Name: "shape", Version: "0.0.0"}, nil)
	var mu sync.Mutex
	var evicted []string
	pool := New(testConfig(stubGitLabBase), func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return shared, nil
	}, WithOnEvict(func(entry *Entry, _ EvictionCause) {
		mu.Lock()
		defer mu.Unlock()
		evicted = append(evicted, entry.Owner())
	}))

	for _, token := range []string{"glpat-a", "glpat-b", "glpat-c"} {
		t.Run(token, func(t *testing.T) {
			if _, err := pool.GetOrCreateEntry(token, stubGitLabBase, nil); err != nil {
				t.Fatalf("GetOrCreateEntry(%s): %v", token, err)
			}
		})
	}
	if pool.Size() != 3 {
		t.Fatalf("pool.Size() = %d before eviction, want 3", pool.Size())
	}

	if !pool.EvictServer(shared) {
		t.Fatal("EvictServer() reported it found nothing, but three entries were just built")
	}
	if pool.Size() != 0 {
		t.Errorf("pool.Size() = %d after eviction, want 0: entries of the same shape survived", pool.Size())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(evicted) != 3 {
		t.Errorf("the evict hook fired %d times, want 3", len(evicted))
	}
}

// TestLifetime_FallsBackToBackground verifies the context that bounds entry
// construction is never nil.
//
// Every test in this file supplies a base context, so the two fallbacks had
// never been taken. They are what keeps a pool built without the option, or
// with one whose function has nothing to give yet, from canceling every
// build the instant it starts: a nil context passed to context.WithTimeout
// panics, and the panic would be inside the credential probe of the first
// request the deployment ever served.
func TestLifetime_FallsBackToBackground(t *testing.T) {
	bounded := t.Context()

	tests := []struct {
		name        string
		opts        []Option
		wantBounded bool
	}{
		{name: "no base context configured", opts: nil},
		{name: "a base context function that yields nothing", opts: []Option{WithBaseContext(func() context.Context { return nil })}},
		{name: "a base context function that yields one", opts: []Option{WithBaseContext(func() context.Context { return bounded })}, wantBounded: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := New(testConfig(stubGitLabBase), testFactory(), tt.opts...)
			got := pool.lifetime()
			if got == nil {
				t.Fatal("lifetime() = nil; every build would panic on WithTimeout")
			}
			if tt.wantBounded != (got == bounded) {
				t.Errorf("lifetime() returned the configured context = %v, want %v", got == bounded, tt.wantBounded)
			}
		})
	}
}

// TestAcquireProbeSlot_DefaultsWhenNothingIsConfigured verifies the two
// fallbacks the probe limiter takes on a pool whose fields were not filled in.
//
// New always configures both, so neither branch is reachable through it; a
// pool assembled field by field, which is how several tests here drive the
// queue, is what reaches them. The release function matters as much as the
// slot: callers defer it unconditionally, so returning nil instead of a no-op
// would turn "no limiter configured" into a nil call at the end of every
// build.
func TestAcquireProbeSlot_DefaultsWhenNothingIsConfigured(t *testing.T) {
	t.Run("no limiter is configured", func(t *testing.T) {
		pool := &ServerPool{}
		release, err := pool.acquireProbeSlot()
		if err != nil {
			t.Fatalf("acquireProbeSlot() error = %v, want a slot from an unlimited pool", err)
		}
		if release == nil {
			t.Fatal("acquireProbeSlot() returned no release function; every caller defers it")
		}
		release()
	})

	t.Run("a limiter with no queue timeout uses the default", func(t *testing.T) {
		pool := &ServerPool{probes: make(chan struct{}, 1)}
		release, err := pool.acquireProbeSlot()
		if err != nil {
			t.Fatalf("acquireProbeSlot() error = %v, want the free slot", err)
		}
		release()
		if len(pool.probes) != 0 {
			t.Error("the slot was not given back")
		}
	})
}

// TestDropRejectedEntry_LeavesAReplacementAlone verifies the identity check
// the rejected-credential eviction makes under the lock.
//
// The 401 is noticed on a call, and the eviction that follows takes the lock
// afterwards. In between, a request that found the entry already marked
// rejected rebuilds the key. Deleting by key alone at that point would drop
// the freshly verified replacement and refuse the sessions it owns, so the
// eviction must recognize that the entry under the key is no longer its own.
func TestDropRejectedEntry_LeavesAReplacementAlone(t *testing.T) {
	pool := New(testConfig(stubGitLabBase), testFactory())
	entry, err := pool.GetOrCreateEntry("glpat-original", stubGitLabBase, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(): %v", err)
	}
	key := sessionKey("glpat-original", stubGitLabBase)

	t.Run("a key holding a different entry is left alone", func(t *testing.T) {
		// A rebuild is a new client for the same credential, as buildEntry
		// makes one; an entry sharing the client is a replacement on another
		// tier's shape, which the refusal does reach.
		rebuilt, rebuildErr := gitlabclient.NewClientWithTokenRetries(stubGitLabBase, "glpat-original", false, true)
		if rebuildErr != nil {
			t.Fatalf("NewClientWithTokenRetries(): %v", rebuildErr)
		}
		replacement := &Entry{server: entry.server, client: rebuilt, serverConfig: entry.serverConfig}
		pool.mu.Lock()
		pool.entries[key] = replacement
		pool.mu.Unlock()

		if _, dropped := pool.dropRejectedEntry(key, entry); dropped != nil {
			t.Error("dropRejectedEntry() removed a replacement built after the refusal")
		}
		pool.mu.Lock()
		still := pool.entries[key] == replacement
		pool.mu.Unlock()
		if !still {
			t.Error("the replacement is gone from the pool")
		}
	})

	t.Run("a key holding no entry at all", func(t *testing.T) {
		pool.mu.Lock()
		delete(pool.entries, key)
		pool.mu.Unlock()

		if _, dropped := pool.dropRejectedEntry(key, entry); dropped != nil {
			t.Error("dropRejectedEntry() reported dropping an entry that was already gone")
		}
	})

	t.Run("an entry that never reached the LRU", func(t *testing.T) {
		// A build that failed after the entry was made but before
		// insertEntry gave it a list element. Removing a nil element from a
		// list panics, so the guard is what keeps the eviction from taking
		// the process down.
		partial := &Entry{server: entry.server, client: entry.client, serverConfig: entry.serverConfig}
		pool.mu.Lock()
		pool.entries[key] = partial
		pool.mu.Unlock()

		if _, dropped := pool.dropRejectedEntry(key, partial); dropped != partial {
			t.Error("dropRejectedEntry() left behind an entry that had no LRU element")
		}
	})
}

// TestEvictStaleCredential_KeepsWhatIsNotStale verifies the re-check the
// staleness eviction makes under the write lock.
//
// The sweep spots a candidate under the read lock and takes the write lock
// afterwards, so all three of these are what it may find in between: the key
// gone, the age limit no longer in force, and an entry a concurrent request
// has just revalidated. Evicting in any of them throws away a check made a
// moment ago and sends the next caller round the whole build again.
func TestEvictStaleCredential_KeepsWhatIsNotStale(t *testing.T) {
	const token = "glpat-stale-check"
	key := sessionKey(token, stubGitLabBase)

	tests := []struct {
		name    string
		age     time.Duration
		prepare func(t *testing.T, pool *ServerPool)
		wantOut bool
	}{
		{
			name: "the key is gone",
			age:  time.Nanosecond,
			prepare: func(t *testing.T, pool *ServerPool) {
				t.Helper()
				pool.mu.Lock()
				delete(pool.entries, key)
				pool.mu.Unlock()
			},
		},
		{
			// Zeroed directly: WithMaxCredentialAge maps a non-positive
			// value to the default, so a pool built outside New is the only
			// shape that carries no ceiling, and it is the shape both of
			// these guards exist for.
			name: "the age limit is not in force",
			age:  time.Nanosecond,
			prepare: func(t *testing.T, pool *ServerPool) {
				t.Helper()
				pool.mu.Lock()
				pool.maxCredentialAge = 0
				pool.mu.Unlock()
			},
		},
		{
			name: "the entry was revalidated in the meantime",
			age:  time.Hour,
		},
		{
			// Backdated rather than waited out. A one-nanosecond ceiling and
			// one elapsed nanosecond are not the same thing: Windows reads its
			// monotonic clock in ticks, so two calls inside one tick are the
			// same instant, time.Since answers zero, and nothing is ever older
			// than any ceiling. This case failed there and nowhere else.
			name: "a genuinely stale entry is evicted",
			age:  time.Minute,
			prepare: func(t *testing.T, pool *ServerPool) {
				t.Helper()
				pool.mu.Lock()
				defer pool.mu.Unlock()
				entry, ok := pool.entries[key]
				if !ok {
					t.Fatal("the entry to age is not in the pool")
				}
				entry.lastValidated = time.Now().Add(-time.Hour)
			},
			wantOut: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := New(testConfig(stubGitLabBase), testFactory(), WithMaxCredentialAge(tt.age))
			if _, err := pool.GetOrCreateEntry(token, stubGitLabBase, nil); err != nil {
				t.Fatalf("GetOrCreateEntry(): %v", err)
			}
			if tt.prepare != nil {
				tt.prepare(t, pool)
			}

			before := pool.metrics.StaleCredentialEvictions.Load()
			pool.evictStaleCredential(key)
			evicted := pool.metrics.StaleCredentialEvictions.Load() - before

			// The counter rather than the map: for the first case the key is
			// absent either way, and only the counter says whether this call
			// is what removed it.
			if (evicted > 0) != tt.wantOut {
				t.Errorf("stale evictions = %d, want an eviction: %v", evicted, tt.wantOut)
			}
		})
	}
}

// TestSweepCadences_ResolveTheirDefaults verifies the two durations the
// background goroutines are started with.
//
// Both are read once, at start, and then live inside a goroutine that runs
// for the life of the process, which is why they are worth asserting on their
// own: a cadence resolved to zero is a ticker that panics into the sweep's
// own recover, and the pool then quietly has no idle eviction at all. The
// probe wait resolved to zero is subtler still — the queue is usually not
// full, so the caller wins the race about half the time and is told the queue
// is saturated the rest.
func TestSweepCadences_ResolveTheirDefaults(t *testing.T) {
	t.Parallel()

	t.Run("the probe wait", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name       string
			configured time.Duration
			want       time.Duration
		}{
			{name: "unset falls back to the default", want: credentialProbeQueueTimeout},
			{name: "negative falls back to the default", configured: -time.Second, want: credentialProbeQueueTimeout},
			{name: "configured is used", configured: 50 * time.Millisecond, want: 50 * time.Millisecond},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				pool := &ServerPool{probeQueueTimeout: tc.configured}
				if got := pool.probeWait(); got != tc.want {
					t.Errorf("probeWait() = %v, want %v", got, tc.want)
				}
			})
		}
	})

	t.Run("the idle sweep cadence", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name     string
			timeout  time.Duration
			override time.Duration
			want     time.Duration
		}{
			{name: "a long timeout is swept four times over", timeout: 8 * time.Minute, want: 2 * time.Minute},
			{name: "a short timeout is floored", timeout: time.Second, want: idleSweepMinInterval},
			{name: "an override wins", timeout: time.Hour, override: time.Millisecond, want: time.Millisecond},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				pool := &ServerPool{idleTimeout: tc.timeout, idleSweepInterval: tc.override}
				if got := pool.idleSweepCadence(); got != tc.want {
					t.Errorf("idleSweepCadence() = %v, want %v", got, tc.want)
				}
			})
		}
	})
}

// TestBackgroundSweeps_StopWhenTheirContextIsDone verifies that every sweep
// is bound to the context it was started with.
//
// The pool outlives a request but not the server, and these goroutines are
// how it holds credentials open. A sweep that ignored its context would keep
// polling GitLab for every pooled credential after shutdown, and in a test
// binary would keep doing so between packages. The context each was given is
// the only thing that ends them, so a guard that replaced it with a
// background one would leave nothing able to.
func TestBackgroundSweeps_StopWhenTheirContextIsDone(t *testing.T) {
	tests := []struct {
		name  string
		start func(pool *ServerPool, ctx context.Context)
		want  string
	}{
		{
			name:  "idle eviction",
			start: (*ServerPool).StartIdleEviction,
			want:  "idle eviction stopped",
		},
		{
			name:  "revalidation",
			start: (*ServerPool).StartRevalidation,
			want:  "revalidation stopped",
		},
		{
			name:  "tier re-detection",
			start: (*ServerPool).StartTierRedetection,
			want:  "tier re-detection stopped",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logged := &syncLogBuffer{}
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(logged, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })

			// A detected tier, so the re-detection sweep starts: under --tier
			// nothing is ever provisional and it is not started at all.
			cfg := testConfig(stubGitLabBase)
			cfg.TierExplicit = false
			pool := New(cfg, testFactory(),
				WithIdleTimeout(time.Hour),
				WithRevalidateInterval(time.Hour))
			// Already done, so the goroutine's very first select must take
			// the shutdown arm rather than wait an hour for a tick.
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			tt.start(pool, ctx)

			deadline := time.After(5 * time.Second)
			for !strings.Contains(logged.String(), tt.want) {
				select {
				case <-deadline:
					t.Fatalf("the sweep did not stop with its context; log = %q", logged.String())
				default:
					runtime.Gosched()
				}
			}
		})
	}
}

// syncLogBuffer collects log output from a goroutine the test does not own.
type syncLogBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

// Write appends to the buffer under the lock.
func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns everything written so far.
func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestRevalidateAll_EntryEvictedDuringTheCheck_IsNotResurrected verifies the
// re-read the success path makes before stamping an entry as revalidated.
//
// revalidateAll works from a snapshot and calls GitLab without the lock, so an
// entry can be evicted while its own check is in flight: by a 401 on a
// concurrent call, by size pressure, or by the idle sweep. Writing the
// timestamp by key alone at that point would put the evicted entry back in the
// map, and the pool would then serve a credential it had already decided to
// drop.
//
// The eviction is triggered from inside the GitLab handler, which is the one
// place guaranteed to run between the snapshot and the update.
func TestRevalidateAll_EntryEvictedDuringTheCheck_IsNotResurrected(t *testing.T) {
	const token = "glpat-evicted-mid-check"
	key := sessionKey(token, stubGitLabBase)

	var pool *ServerPool
	var evictOnce sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		evictOnce.Do(func() {
			if pool != nil {
				pool.evictByKey(key)
			}
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"17.0.0"}`))
	}))
	defer srv.Close()

	pool = New(testConfig(stubGitLabBase), testFactory())
	entry, err := pool.GetOrCreateEntry(token, stubGitLabBase, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(): %v", err)
	}
	answering, err := gitlabclient.NewClientWithTokenRetries(srv.URL, token, false, true)
	if err != nil {
		t.Fatalf("NewClientWithTokenRetries(): %v", err)
	}
	pool.mu.Lock()
	entry.client = answering
	pool.mu.Unlock()

	pool.revalidateAll(context.Background())

	pool.mu.Lock()
	_, present := pool.entries[key]
	pool.mu.Unlock()
	if present {
		t.Error("an entry evicted during its own check was written back into the pool")
	}
	if got := pool.metrics.RevalidationsSucceeded.Load(); got != 1 {
		t.Errorf("RevalidationsSucceeded = %d, want 1: the check itself passed", got)
	}
}

// TestEntryFromBuild_RefusesWhatIsNotAnEntry verifies the boundary where a
// shared build result stops being typed.
//
// singleflight hands back an any, and every path above this returns an entry
// or an error, so nothing in the pool can produce these two answers today.
// They are asserted here because the alternative to refusing is a nil
// dereference one frame up, in a request handler: a 500 with a stack trace
// instead of a refusal that names the cause.
func TestEntryFromBuild_RefusesWhatIsNotAnEntry(t *testing.T) {
	tests := []struct {
		name    string
		built   any
		wantErr bool
	}{
		{name: "a built entry", built: &Entry{}},
		{name: "nothing at all", built: nil, wantErr: true},
		{name: "a typed nil entry", built: (*Entry)(nil), wantErr: true},
		{name: "something that is not an entry", built: "server", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, err := entryFromBuild(tt.built)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("entryFromBuild(%v) = %v, want an error", tt.built, entry)
				}
				if entry != nil {
					t.Errorf("entryFromBuild() returned %v beside its error", entry)
				}
				return
			}
			if err != nil {
				t.Fatalf("entryFromBuild() error = %v", err)
			}
			if entry == nil {
				t.Error("entryFromBuild() returned no entry and no error")
			}
		})
	}
}

// TestBackgroundSweeps_SurviveAPanickingCallback verifies that a panic raised
// inside a caller-supplied hook does not take the pool's background
// goroutines down with it.
//
// Both sweeps call back into cmd/server: the idle sweep asks whether an entry
// is still in use, and eviction tells the caller to stop that credential's
// watchers. A panic in either is a bug in this process, but losing the
// goroutine to it is worse than the bug: idle eviction and revalidation would
// both stop silently, and the pool would grow to its cap holding credentials
// nobody has checked since startup. The recover is what keeps the failure to
// one sweep.
// syncLog is a log sink several goroutines may write at once.
//
// The global logger is process-wide, so a background sweep that has not
// noticed its context yet writes through whatever a test has just installed.
// A strings.Builder there is a data race, and one the detector finds.
type syncLog struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// awaitSweepTicks waits for two signals from a sweep whose callback panics
// every time, and says which of the two failures happened.
//
// Two, because one proves only that the panic was caught. A recovery in the
// goroutine's own defer catches the first just as well and then returns,
// taking the ticker with it, so the second signal is the whole question.
func awaitSweepTicks(t *testing.T, ticks <-chan struct{}, never, stopped string) {
	t.Helper()
	for tick := 1; tick <= 2; tick++ {
		select {
		case <-ticks:
		case <-time.After(5 * time.Second):
			if tick == 1 {
				t.Fatal(never)
			}
			t.Fatal(stopped)
		}
	}
}

// TestBackgroundSweeps_SurviveAPanickingCallback verifies that a panic in a
// callback the idle sweep makes costs that tick and not the sweep, which
// goes on ticking, and that the recovery the sweeps defer logs the sweep and
// the panic and lets an ordinary return through.
func TestBackgroundSweeps_SurviveAPanickingCallback(t *testing.T) {
	t.Run("the idle sweep", func(t *testing.T) {
		// Two, not one: surviving the panic is the point, and a sweep that
		// recovered in the goroutine's own defer would also deliver the first.
		// Only the second says the ticker is still there.
		panicked := make(chan struct{}, 2)
		pool := New(testConfig(stubGitLabBase), testFactory(),
			WithIdleTimeout(time.Nanosecond),
			WithInUse(func(*Entry) bool {
				select {
				case panicked <- struct{}{}:
				default:
				}
				panic("in-use callback blew up")
			}))
		// The derived cadence is floored at a minute so an operator's short
		// timeout cannot turn the sweep into a busy loop, which puts the
		// first tick further away than any test may wait.
		pool.idleSweepInterval = time.Millisecond
		if _, err := pool.GetOrCreateEntry("glpat-idle-panic", stubGitLabBase, nil); err != nil {
			t.Fatalf("GetOrCreateEntry(): %v", err)
		}

		// The sweep gets a context of its own, cancelled the moment this
		// subtest is done with it, rather than the test's, which is cancelled
		// only after every subtest has run. A sweep still ticking during the
		// next subtest writes a recovery line through the global logger that
		// subtest has just replaced with one of its own.
		sweepCtx, stopSweep := context.WithCancel(t.Context())
		defer stopSweep()
		pool.StartIdleEviction(sweepCtx)

		awaitSweepTicks(t, panicked,
			"the idle sweep never ran",
			"the idle sweep ran once and stopped: the panic took the ticker with it, so nothing is ever swept again")
		// Reaching here at all is half the assertion: an unrecovered panic in
		// a goroutine ends the test binary.
	})

	// The recovery both goroutines defer, called directly, so the ordinary
	// return through it is asserted as well as the panic.
	t.Run("the shared recovery", func(t *testing.T) {
		// Synchronized, and named uniquely. The sweep above is asked to stop
		// before this runs, but a goroutine is asked rather than made to: it
		// can be inside one last tick, and its recovery writes through
		// whatever logger is installed then. A plain strings.Builder would be
		// written by two goroutines at once, and an assertion on emptiness
		// would be answered by a line this subtest did not produce.
		logged := &syncLog{}
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(logged, nil)))
		t.Cleanup(func() { slog.SetDefault(previous) })

		func() {
			defer recoverSweep(context.Background(), "panicking-sweep")
			panic("the callback of a panicking sweep blew up")
		}()

		// Reaching here at all is half the assertion: an unrecovered panic
		// ends the test binary.
		for _, want := range []string{"panicking-sweep", "the callback of a panicking sweep blew up"} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(logged.String(), want) {
					t.Errorf("log = %q, want it to mention %q", logged.String(), want)
				}
			})
		}

		func() { defer recoverSweep(context.Background(), "quiet-sweep") }()
		if strings.Contains(logged.String(), "quiet-sweep") {
			t.Errorf("a sweep that returned normally logged %q", logged.String())
		}
	})

	t.Run("revalidation", func(t *testing.T) {
		// Room for two, and two entries below, for the same reason the idle
		// sweep wants two ticks: one eviction proves the panic was caught, and
		// only a second proves the sweep that caught it is still running.
		panicked := make(chan struct{}, 2)
		refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"401 Unauthorized"}`))
		}))
		defer refusing.Close()

		cfg := testConfig(stubGitLabBase)
		pool := New(cfg, testFactory(),
			WithRevalidateInterval(10*time.Millisecond),
			WithOnEvict(func(*Entry, EvictionCause) {
				select {
				case panicked <- struct{}{}:
				default:
				}
				panic("evict callback blew up")
			}))
		// Two entries built for one assertion, not two cases: the second
		// exists so that a second eviction has something to evict, which is
		// the whole question below.
		// sequential: dependent setup for the assertion after the loop
		for _, token := range []string{"glpat-revalidate-panic-1", "glpat-revalidate-panic-2"} {
			entry, err := pool.GetOrCreateEntry(token, stubGitLabBase, nil)
			if err != nil {
				t.Fatalf("GetOrCreateEntry(%q): %v", token, err)
			}
			// Point each entry's own client at an instance that refuses it, so
			// revalidation reaches a verdict and evicts.
			rejecting, err := gitlabclient.NewClientWithTokenRetries(refusing.URL, token, false, true)
			if err != nil {
				t.Fatalf("NewClientWithToken(): %v", err)
			}
			pool.mu.Lock()
			entry.client = rejecting
			pool.mu.Unlock()
		}

		pool.StartRevalidation(t.Context())

		awaitSweepTicks(t, panicked,
			"revalidation never evicted a refused entry",
			"revalidation evicted once and stopped: the panic took the ticker with it, so no credential is ever re-checked again")
	})

	t.Run("tier re-detection", surviveAPanickingTierSweep)
}

// surviveAPanickingTierSweep is the tier re-detection's case of
// TestBackgroundSweeps_SurviveAPanickingCallback.
//
// A replacement hands the old entry to the eviction callback on a goroutine of
// the tick's own, which the tick's recovery does not reach, so each ask
// recovers by itself. One entry is due per tick, and the second only once the
// first has been replaced, so the second signal is the second tick's and says
// the ticker survived.
func surviveAPanickingTierSweep(t *testing.T) {
	panicked := make(chan struct{}, 2)
	g := newTierGitLab(t, licenseAnswer(http.StatusBadGateway, ""), "")
	cfg := testConfig(g.url)
	cfg.TierExplicit = false
	var second *Entry
	pool := New(cfg, testFactory(),
		WithTierRetry(10*time.Millisecond),
		WithOnEvict(func(_ *Entry, cause EvictionCause) {
			// Only the sweep's replacement panics, so the pool's Close at
			// cleanup, which drops what is left, runs through.
			if cause != CauseTierResolved {
				return
			}
			// Under the pool's write lock, which guards the mark.
			second.provisional.due = time.Now()
			select {
			case panicked <- struct{}{}:
			default:
			}
			panic("evict callback blew up")
		}))
	// Close waits for the sweep goroutine, which canceling its context does
	// not, so no tick replaces an entry or logs after the subtest ends.
	t.Cleanup(pool.Close)
	first, _ := buildTierEntry(t, pool, g, "glpat-tier-panic-1")
	second, _ = buildTierEntry(t, pool, g, "glpat-tier-panic-2")
	pool.mu.Lock()
	first.provisional.due = time.Now()
	second.provisional.due = time.Now().Add(time.Hour)
	pool.mu.Unlock()
	g.set(licenseAnswer(http.StatusOK, "ultimate"), "")

	sweepCtx, stopSweep := context.WithCancel(t.Context())
	defer stopSweep()
	pool.StartTierRedetection(sweepCtx)

	awaitSweepTicks(t, panicked,
		"the tier sweep never replaced an entry",
		"the tier sweep replaced once and stopped: the panic took the ticker with it, so no provisional tier is ever asked again")
}

// TestGetOrCreateEntry_NoCredentialAgeCeiling_NeverCallsAnEntryStale verifies
// the fast path on a pool that carries no re-check ceiling.
//
// WithMaxCredentialAge maps a non-positive value to the default, so this is
// the shape only a pool assembled outside New has. The staleness test is the
// first thing a cache hit evaluates, and reading it without the ceiling check
// would compare an entry's age against a zero duration: every hit older than
// an instant would look stale, and the pool would rebuild a credential on
// every single request.
func TestGetOrCreateEntry_NoCredentialAgeCeiling_NeverCallsAnEntryStale(t *testing.T) {
	pool := New(testConfig(stubGitLabBase), testFactory())
	pool.mu.Lock()
	pool.maxCredentialAge = 0
	pool.mu.Unlock()

	first, err := pool.GetOrCreateEntry("glpat-no-ceiling", stubGitLabBase, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(): %v", err)
	}
	// Backdated well past any ceiling the pool would have had, so the hit
	// below can only be served by the ceiling check itself.
	pool.mu.Lock()
	first.lastValidated = time.Now().Add(-30 * 24 * time.Hour)
	pool.mu.Unlock()

	second, err := pool.GetOrCreateEntry("glpat-no-ceiling", stubGitLabBase, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry() on the second call: %v", err)
	}
	if second != first {
		t.Error("the entry was rebuilt: an unset ceiling was read as one of zero, so every hit is stale")
	}
	if got := pool.metrics.Hits.Load(); got != 1 {
		t.Errorf("Hits = %d, want 1", got)
	}
}

// TestEntryLogArgs_TolerateAPartiallyBuiltEntry verifies the pairs every line
// about one entry is written with: the line's own pairs first, then the
// instance, whether it is licensed and the credential's handle, in that order.
//
// The guard is real on both halves: an entry that is not there at all, and
// one assembled without a configuration, as the tests assemble theirs, are
// named by what they have rather than by a panic, since a log line is not
// worth one in an eviction path. A licensed instance is named as one, so the
// pair is read from the configuration rather than written as a constant. And
// a caller's slice with room to spare is never written past its length: the
// pairs land in an array of their own.
func TestEntryLogArgs_TolerateAPartiallyBuiltEntry(t *testing.T) {
	const handle = "0123456789abcdef"
	tests := []struct {
		name  string
		entry *Entry
		want  []any
	}{
		{
			name:  "no entry at all",
			entry: nil,
			want:  []any{"pool_size", 1, "gitlab_url", "", "enterprise", false, "gitlab_build", "unknown", telemetry.LogFieldCredentialHash, ""},
		},
		{
			name:  "an entry with no configuration yet",
			entry: &Entry{credentialHash: handle},
			want:  []any{"pool_size", 1, "gitlab_url", "", "enterprise", false, "gitlab_build", "unknown", telemetry.LogFieldCredentialHash, handle},
		},
		{
			name: "a fully built entry",
			entry: &Entry{
				serverConfig:   &config.ServerConfig{GitLabURL: "https://gitlab.example.com", Tier: edition.Free},
				credentialHash: handle,
			},
			want: []any{"pool_size", 1, "gitlab_url", "https://gitlab.example.com", "enterprise", false, "gitlab_build", "unknown", telemetry.LogFieldCredentialHash, handle},
		},
		{
			name: "an entry on a licensed instance",
			entry: &Entry{
				serverConfig:   &config.ServerConfig{GitLabURL: "https://gitlab.example.com", Tier: edition.Premium, Build: edition.BuildEnterprise},
				credentialHash: handle,
			},
			want: []any{"pool_size", 1, "gitlab_url", "https://gitlab.example.com", "enterprise", true, "gitlab_build", "ee", telemetry.LogFieldCredentialHash, handle},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backing := make([]any, 10)
			own := backing[:2]
			own[0], own[1] = "pool_size", 1
			got := entryLogArgs(tt.entry, own...)
			if !slices.Equal(got, tt.want) {
				t.Errorf("entryLogArgs() = %v, want %v", got, tt.want)
			}
			if spare := backing[2]; spare != nil {
				t.Errorf("entryLogArgs() wrote %v into the caller's spare capacity", spare)
			}
		})
	}
}

// TestCredentialCeiling_AtItsExactEdge_IsReadAsFreshByEveryReader verifies that
// the three readers of [ServerPool.maxCredentialAge] agree about the instant
// the ceiling names.
//
// They are written to agree: the fast path calls an entry stale when its check
// is strictly older than the ceiling, and both [ServerPool.Admitted] and
// [ServerPool.evictStaleCredential] call it fresh while it is at most that old.
// Move any one of them across the boundary and the three stop describing one
// instant: Admitted would report a credential unusable that the very next
// request is about to serve from cache, which is the answer the per-address
// authentication budget spends its exemption on, and evictStaleCredential
// would drop an entry the fast path had not asked it to drop and charge a
// StaleCredentialEvictions for it.
//
// The edge is reached by saturating duration arithmetic rather than by waiting,
// because all three read the clock inside the call and no test can land on an
// exact nanosecond. A ceiling of the maximum Duration against a check dated at
// the zero Time is the one pair that meets: Time.Sub returns maxDuration when
// the real difference overflows a Duration. The ceiling is written to the field
// rather than through [WithMaxCredentialAge], which clamps at
// maxCredentialAgeCeiling; what is under test is where the comparison puts its
// boundary, not what values the option admits.
func TestCredentialCeiling_AtItsExactEdge_IsReadAsFreshByEveryReader(t *testing.T) {
	pool := New(testConfig(stubGitLabBase), testFactory())

	entry, err := pool.GetOrCreateEntry("glpat-edge", stubGitLabBase, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(): %v", err)
	}
	key := sessionKey("glpat-edge", stubGitLabBase)

	pool.mu.Lock()
	pool.maxCredentialAge = time.Duration(math.MaxInt64)
	entry.lastValidated = time.Time{}
	pool.mu.Unlock()

	if elapsed := time.Since(time.Time{}); elapsed != pool.maxCredentialAge {
		t.Fatalf("the ceiling's edge was not reached: time.Since(zero time) = %v, ceiling = %v", elapsed, pool.maxCredentialAge)
	}

	if !pool.Admitted("glpat-edge", stubGitLabBase) {
		t.Error("Admitted refused an entry checked exactly the ceiling ago, which the fast path below still serves from cache")
	}

	if _, againErr := pool.GetOrCreateEntry("glpat-edge", stubGitLabBase, nil); againErr != nil {
		t.Fatalf("GetOrCreateEntry() at the ceiling's edge: %v", againErr)
	}
	if got := pool.metrics.Hits.Load(); got != 1 {
		t.Errorf("Hits = %d, want 1: the request at the ceiling's edge did not take the fast path", got)
	}

	pool.evictStaleCredential(key)

	pool.mu.RLock()
	_, kept := pool.entries[key]
	pool.mu.RUnlock()
	if !kept {
		t.Error("evictStaleCredential dropped an entry checked exactly the ceiling ago")
	}
	if got := pool.Stats().StaleCredentialEvictions; got != 0 {
		t.Errorf("StaleCredentialEvictions = %d, want 0: an entry at the edge is not stale", got)
	}
}

// TestAdmitted_HalfAKey_IsRefusedWhateverThePoolHolds verifies that Admitted
// refuses an empty token or an empty instance before it looks anything up,
// rather than relying on the lookup to miss.
//
// What the guard is worth is decided by what Admitted is for: it exempts a
// credential the pool is already serving from the per-address authentication
// budget, so anything it answers true for costs an attacker nothing to present
// again. Leaving the refusal to the map means an entry that ever landed under
// half a key would be handed that exemption, and the key is a hash of the two
// strings concatenated, so a lookup for an empty token is an ordinary lookup
// that can perfectly well hit.
//
// The entries are seeded under exactly those keys, which no admission path
// builds — [ServerPool.GetOrCreateEntry] refuses both halves first. That is the
// point: a guard whose only job is to hold when everything else has failed is
// tested by making everything else fail.
func TestAdmitted_HalfAKey_IsRefusedWhateverThePoolHolds(t *testing.T) {
	pool := New(testConfig(stubGitLabBase), testFactory())

	seed := func(token, gitlabURL string) {
		key := sessionKey(token, gitlabURL)
		pool.entries[key] = &Entry{
			element:       pool.lru.PushFront(key),
			lastValidated: time.Now(),
		}
	}
	pool.mu.Lock()
	seed("", stubGitLabBase)
	seed("glpat-known", "")
	pool.mu.Unlock()

	if pool.Admitted("", stubGitLabBase) {
		t.Error("an empty token was admitted: the pool held an entry under its key and the guard did not refuse first")
	}
	if pool.Admitted("glpat-known", "") {
		t.Error("an empty GitLab URL was admitted: the pool held an entry under its key and the guard did not refuse first")
	}
}

// TestAdmitted_WithTheCeilingDisabled_AdmitsHoweverOldTheCheckIs verifies that
// a pool carrying no credential ceiling admits an entry whatever its last check
// says, which is the branch that answers for a pool assembled outside [New].
//
// The ceiling is a floor under revalidation rather than a second expiry, so
// "no ceiling" has to mean "never stale". Read as a ceiling of zero instead,
// every entry is past it the instant it is built — every request would rebuild,
// every rebuild would re-probe GitLab, and Admitted would exempt nobody. The
// fast path has the same reading and is pinned by
// TestGetOrCreateEntry_NoCredentialAgeCeiling_NeverCallsAnEntryStale; this is
// the other reader of the same field.
func TestAdmitted_WithTheCeilingDisabled_AdmitsHoweverOldTheCheckIs(t *testing.T) {
	pool := New(testConfig(stubGitLabBase), testFactory())

	entry, err := pool.GetOrCreateEntry("glpat-no-ceiling", stubGitLabBase, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(): %v", err)
	}

	pool.mu.Lock()
	pool.maxCredentialAge = 0
	entry.lastValidated = time.Now().Add(-30 * 24 * time.Hour)
	pool.mu.Unlock()

	if !pool.Admitted("glpat-no-ceiling", stubGitLabBase) {
		t.Error("an unset ceiling was read as a ceiling of zero: an entry the next request will serve from cache was reported unadmitted")
	}
}

// TestInsertEntry_TheCreatedEntryLine_SaysWhetherScopesWereDetected verifies
// the one field on the created-entry log line that records what the pool
// learned about the token rather than what it was configured with.
//
// Scope detection decides whether the entry is narrowed to what read_api
// reaches, and the
// narrowing is invisible from outside: a client is simply served a smaller
// catalog. This line is what tells an operator which of the two happened, so a
// value that no longer tracks the entry's own TokenScopes would report the
// opposite of the surface the tenant is being served, in both directions.
func TestInsertEntry_TheCreatedEntryLine_SaysWhetherScopesWereDetected(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, map[string]any{"id": 1, "scopes": []string{"api"}, "active": true})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	tests := []struct {
		name         string
		ignoreScopes bool
		want         bool
	}{
		{name: "detection off leaves the entry with no scopes", ignoreScopes: true, want: false},
		{name: "detection on records what it found", ignoreScopes: false, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			captured := captureLogs(t)
			cfg := testConfig(srv.URL)
			cfg.IgnoreScopes = tt.ignoreScopes

			if _, err := New(cfg, testFactory()).GetOrCreate("glpat-scopes", srv.URL); err != nil {
				t.Fatalf("GetOrCreate(): %v", err)
			}

			record, found := captured.find("server pool: created new entry")
			if !found {
				t.Fatal("no created-entry record was logged")
			}
			detected, ok := logAttr(record, "scopes_detected")
			if !ok {
				t.Fatal("the created-entry line carries no scopes_detected field")
			}
			if detected.Bool() != tt.want {
				t.Errorf("scopes_detected = %v, want %v", detected.Bool(), tt.want)
			}
		})
	}
}

// selfManagedTierGitLab stands in for a self-managed instance whose license
// read answers with license(), and whose other reads answer as a non-admin's
// do: the credential probe accepts the token, the namespaces carry no plan and
// the token's own description is not found. It counts the license reads.
func selfManagedTierGitLab(t *testing.T, license func(w http.ResponseWriter)) (string, *atomic.Int64) {
	t.Helper()
	var licenseReads atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":7,"username":"builder"}`))
	})
	mux.HandleFunc("GET /api/v4/license", func(w http.ResponseWriter, _ *http.Request) {
		licenseReads.Add(1)
		license(w)
	})
	mux.HandleFunc("GET /api/v4/namespaces", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("GET /api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"19.6.0-ee","enterprise":true}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, &licenseReads
}

// licenseAnswer writes a license read's answer: plan with a 200, or the bare
// status when it is not 200.
func licenseAnswer(status int, plan string) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		answerJSON(w, map[string]any{"plan": plan})
	}
}

// answerJSON encodes v as a mock GitLab's answer, for the helpers that have
// no test to report to. A value that does not encode is answered with a 500,
// which the request that receives it reports.
func answerJSON(w http.ResponseWriter, v any) {
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// writeJSON encodes v as a mock GitLab's answer. It runs on the handler's
// goroutine, so a failed write is reported with t.Errorf rather than ending
// the test there.
func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Errorf("writing the mock's JSON answer: %v", err)
	}
}

// TestInsertEntry_TheCreatedEntryLine_SaysHowTheTierWasSelected covers the
// three values of the created-entry line's tier_source and what the entry
// carries with each (issue 1782).
//
// A tier GitLab did not finish answering used to be logged detected, exactly
// like one it answered, so the line an operator reads to learn why a credential
// was served the Free catalog said nothing about a license read that had failed.
// It now says detected_provisional and names the steps that went unanswered,
// and the entry carries the mark that has it asked again; a tier read whole
// carries neither, and one --tier pins asks GitLab nothing and is never
// provisional, whatever GitLab would have answered.
func TestInsertEntry_TheCreatedEntryLine_SaysHowTheTierWasSelected(t *testing.T) {
	tests := []struct {
		name           string
		explicit       bool
		license        func(w http.ResponseWriter)
		wantSource     string
		wantTier       edition.Tier
		wantUnresolved []string
		wantReads      int64
	}{
		{
			name: "a pinned tier is configured, and asks nothing", explicit: true,
			license:    licenseAnswer(http.StatusBadGateway, ""),
			wantSource: "configured", wantTier: edition.Premium,
		},
		{
			name:       "a license GitLab answered is detected whole",
			license:    licenseAnswer(http.StatusOK, "ultimate"),
			wantSource: "detected", wantTier: edition.Ultimate, wantReads: 1,
		},
		{
			name:       "a license GitLab did not answer is detected provisionally",
			license:    licenseAnswer(http.StatusBadGateway, ""),
			wantSource: "detected_provisional", wantTier: edition.Free,
			wantUnresolved: []string{"license"}, wantReads: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gitlab, licenseReads := selfManagedTierGitLab(t, tt.license)
			captured := captureLogs(t)
			cfg := testConfig(gitlab)
			cfg.Tier, cfg.TierExplicit = edition.Premium, tt.explicit
			pool := New(cfg, testFactory())
			t.Cleanup(pool.Close)

			entry, err := pool.GetOrCreateEntry("glpat-tier-source", gitlab, nil)
			if err != nil {
				t.Fatalf("GetOrCreateEntry(): %v", err)
			}

			assertCreatedTierLine(t, captured, tt.wantSource, tt.wantTier, tt.wantUnresolved)
			assertProvisionalMark(t, pool, entry, tt.wantUnresolved)
			if got := licenseReads.Load(); got != tt.wantReads {
				t.Errorf("license reads = %d, want %d", got, tt.wantReads)
			}
		})
	}
}

// assertCreatedTierLine holds the created-entry line to the tier it names,
// how it was selected and the steps it says went unanswered, which only a
// provisional tier names.
func assertCreatedTierLine(t *testing.T, captured *capturedRecords, wantSource string, wantTier edition.Tier, wantUnresolved []string) {
	t.Helper()
	record, found := captured.find("server pool: created new entry")
	if !found {
		t.Fatal("no created-entry record was logged")
	}
	if source, _ := logAttr(record, "tier_source"); source.String() != wantSource {
		t.Errorf("tier_source = %q, want %q", source.String(), wantSource)
	}
	if tier, _ := logAttr(record, "tier"); tier.String() != wantTier.String() {
		t.Errorf("tier = %q, want %q", tier.String(), wantTier)
	}
	unresolved, named := logAttr(record, "tier_unresolved")
	if named != (wantUnresolved != nil) {
		t.Errorf("tier_unresolved present = %t, want %t: only a provisional tier names its unanswered steps", named, wantUnresolved != nil)
	}
	if got, _ := unresolved.Any().([]string); !slices.Equal(got, wantUnresolved) {
		t.Errorf("tier_unresolved = %v, want %v", got, wantUnresolved)
	}
}

// assertProvisionalMark holds entry to the provisional mark it should carry:
// one naming wantUnresolved, or none when that is nil.
func assertProvisionalMark(t *testing.T, pool *ServerPool, entry *Entry, wantUnresolved []string) {
	t.Helper()
	pool.mu.RLock()
	mark := entry.provisional
	pool.mu.RUnlock()
	if (mark != nil) != (wantUnresolved != nil) {
		t.Fatalf("entry marked provisional = %t, want %t", mark != nil, wantUnresolved != nil)
	}
	if mark != nil && !slices.Equal(mark.unresolved, wantUnresolved) {
		t.Errorf("the mark names %v, want %v", mark.unresolved, wantUnresolved)
	}
}

// TestGetOrCreate_FineGrainedTokenGetsAnAuthorityOnItsClient verifies an entry
// whose token is a fine-grained one carries the authority every request of it
// is decided by on its own client, whether the scopes were detected from the
// token's own description or handed in by the OAuth verifier, and with
// --ignore-scopes too, since that skips the scope filter and says nothing
// about the token kind; and that a classic token's client carries none.
func TestGetOrCreate_FineGrainedTokenGetsAnAuthorityOnItsClient(t *testing.T) {
	cases := []struct {
		name          string
		handed        []string
		selfScopes    string
		ignoreScopes  bool
		wantAuthority bool
	}{
		{name: "handed a fine-grained list", handed: []string{"granular"}, wantAuthority: true},
		{name: "handed a fine-grained list under ignore-scopes", handed: []string{"granular"}, ignoreScopes: true, wantAuthority: true},
		{name: "detected a fine-grained list", selfScopes: `["granular"]`, wantAuthority: true},
		{name: "handed a classic list", handed: []string{"api"}},
		{name: "detected a classic list", selfScopes: `["api"]`},
		{name: "nothing known", ignoreScopes: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
				if tc.selfScopes == "" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":1,"name":"t","active":true,"scopes":` + tc.selfScopes + `}`))
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()

			cfg := testConfig(srv.URL)
			cfg.IgnoreScopes = tc.ignoreScopes
			var built *gitlabclient.Client
			factory := func(client *gitlabclient.Client, _ *config.ServerConfig) (*mcp.Server, error) {
				built = client
				return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
			}
			if _, err := New(cfg, factory).GetOrCreateWithScopes("glpat-"+strings.ReplaceAll(tc.name, " ", "-"), srv.URL, tc.handed); err != nil {
				t.Fatalf("GetOrCreateWithScopes() error: %v", err)
			}
			if got := built.Authority() != nil; got != tc.wantAuthority {
				t.Errorf("the entry's client carries an authority = %v, want %v", got, tc.wantAuthority)
			}
		})
	}
}

// fineGrainedTokenID is the id the stand-in reports for its fine-grained
// token, chosen so a log line carrying it would be told from anything else.
const fineGrainedTokenID = 424242

// fineGrainedGitLab is a stand-in instance for a fine-grained token that may
// read its own grant: it accepts the credential, describes the token, answers
// the grant read and the version read as the test sets them, and counts each.
type fineGrainedGitLab struct {
	server      *httptest.Server
	version     atomic.Pointer[string]
	grantStatus atomic.Int64
	// selfStatus, when not zero, is the status the token's description is
	// refused with; selfScopes is the scope list it describes otherwise.
	selfStatus atomic.Int64
	selfScopes atomic.Pointer[string]
	self       atomic.Int64
	grants     atomic.Int64
	versions   atomic.Int64
	// onUser, when set, runs inside the credential probe.
	onUser atomic.Pointer[func()]
	// onSelf, when set, runs inside the self request, after the credential
	// probe and before the tier is detected.
	onSelf atomic.Pointer[func()]
	// onLicense, when set, runs inside the tier's license read, the first
	// request of its detection, which the stand-in answers 404.
	onLicense atomic.Pointer[func()]
	// onGrant, when set, runs inside the grant read.
	onGrant atomic.Pointer[func()]
}

// The releases the fine-grained stand-in reports, read from the table this
// tree compiles in so that re-recording the table moves them with it: the
// release it was recorded from, a later patch of that release, and a major
// far past any release a table here will be recorded from.
var (
	recordedRelease      = actiongrants.Table().Version
	recordedPatchRelease = actiongrants.Table().Bucket + ".9-ee"
)

const releaseOutsideTheTable = "99.0.0-ee"

// newFineGrainedGitLab starts the stand-in at the release the table was
// recorded from, with a grant of Project: Read on one project.
func newFineGrainedGitLab(t *testing.T) *fineGrainedGitLab {
	t.Helper()
	g := &fineGrainedGitLab{}
	version := recordedRelease
	g.version.Store(&version)
	g.grantStatus.Store(http.StatusOK)
	granular := `["granular"]`
	g.selfScopes.Store(&granular)
	run := func(hook *atomic.Pointer[func()]) {
		if fn := hook.Load(); fn != nil {
			(*fn)()
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		run(&g.onUser)
		_, _ = w.Write([]byte(`{"id":5,"username":"grantee"}`))
	})
	mux.HandleFunc("GET /api/v4/license", func(w http.ResponseWriter, r *http.Request) {
		run(&g.onLicense)
		http.NotFound(w, r)
	})
	mux.HandleFunc("GET /api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
		g.self.Add(1)
		run(&g.onSelf)
		if status := g.selfStatus.Load(); status != 0 {
			w.WriteHeader(int(status))
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":%d,"scopes":%s,"active":true}`, fineGrainedTokenID, *g.selfScopes.Load())
	})
	mux.HandleFunc("GET /api/v4/personal_access_tokens/"+strconv.Itoa(fineGrainedTokenID), func(w http.ResponseWriter, _ *http.Request) {
		g.grants.Add(1)
		run(&g.onGrant)
		w.WriteHeader(int(g.grantStatus.Load()))
		_, _ = fmt.Fprintf(w, `{"id":%d,"granular":true,"granular_scopes":[`+
			`{"access":"selected_memberships","permissions":["read_project"],"project_id":7}]}`, fineGrainedTokenID)
	})
	mux.HandleFunc("GET /api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		g.versions.Add(1)
		if v := *g.version.Load(); v != "" {
			_, _ = fmt.Fprintf(w, `{"version":%q}`, v)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	})
	g.server = httptest.NewServer(mux)
	t.Cleanup(g.server.Close)
	return g
}

// setVersion changes the version the stand-in reports; "" answers 500.
func (g *fineGrainedGitLab) setVersion(v string) { g.version.Store(&v) }

// fineGrainedEntry builds the pool entry of the stand-in's token, detecting
// the token itself, with the options given.
func fineGrainedEntry(t *testing.T, g *fineGrainedGitLab, options ...Option) (*ServerPool, *Entry) {
	t.Helper()
	cfg := testConfig(g.server.URL)
	cfg.IgnoreScopes = false
	pool := New(cfg, testFactory(), options...)
	entry, err := pool.GetOrCreateEntry("glpat-fine-grained", g.server.URL, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry() error: %v", err)
	}
	return pool, entry
}

// TestGetOrCreate_FineGrainedTokenThatMayReadItsGrant_IsServedWhatItReaches
// verifies an entry whose token may read its grant is judged from the grant
// and the version, read once each when it is built: its client carries a phase
// B authority at the reported version, which lists what Project: Read reaches
// and leaves out what it does not, and the entry keeps the token's id for its
// revalidations.
func TestGetOrCreate_FineGrainedTokenThatMayReadItsGrant_IsServedWhatItReaches(t *testing.T) {
	g := newFineGrainedGitLab(t)
	logs := captureLogs(t)
	pool, entry := fineGrainedEntry(t, g)
	if _, logged := logs.find(phaseAEntryLog); logged {
		t.Error("a phase B entry was logged as a grant not evaluated")
	}
	unreadable := gitlabclient.FactsFromScopes([]string{gitlabclient.ScopeGranular}, 0)
	if _, err := pool.GetOrCreateEntryWithFacts("glpat-no-grant-read", g.server.URL, &unreadable); err != nil {
		t.Fatalf("GetOrCreateEntryWithFacts() error: %v", err)
	}
	if record, logged := logs.find(phaseAEntryLog); !logged {
		t.Error("a fine-grained entry whose grant cannot be read was not logged as phase A")
	} else if reason, _ := logAttr(record, "reason"); reason.String() != string(finegrained.FallbackGrantUnreadable) {
		t.Errorf("phase A logged with reason %q, want %q", reason.String(), finegrained.FallbackGrantUnreadable)
	}

	authority := entry.Client().Authority()
	if authority == nil || authority.Phase() != finegrained.PhaseGranted || authority.Reported() != recordedRelease {
		t.Fatalf("authority = %+v, want phase B at %s", authority, recordedRelease)
	}
	if authority.Lists("issue.create") {
		t.Error("issue.create is listed for a grant of Project: Read alone")
	}
	// The second entry above read the version too, for the build of its
	// instance, which every entry is built with.
	if g.self.Load() != 1 || g.grants.Load() != 1 || g.versions.Load() != 2 {
		t.Errorf("requests: self %d, grant %d, version %d; want one each and the second entry's version", g.self.Load(), g.grants.Load(), g.versions.Load())
	}
	if facts := entry.tokenFacts(); facts.ID != fineGrainedTokenID || !facts.GrantReadable {
		t.Errorf("entry token facts = %+v", facts)
	}
}

// TestGetOrCreate_AFineGrainedEntry_WritesOneStartLineNamingWhatItsGrantDecides
// verifies the line an entry build writes about a fine-grained token (issue
// 1417): one at INFO in either phase, carrying the phase, the major.minor the
// instance reported and the one the table was recorded at. In phase B it says
// the grant was read and what it decides, the listing and the calls at the
// recorded release and the listing alone on the prerelease past the table,
// with listing_only saying which; in phase A it is the line it was, with its
// reason and no listing_only. None of them carries the token's id, and the
// revalidations after the build that find the verdict it judged write nothing
// more.
func TestGetOrCreate_AFineGrainedEntry_WritesOneStartLineNamingWhatItsGrantDecides(t *testing.T) {
	recorded := actiongrants.Table().Bucket
	next := e2erelease.NextPrerelease(recorded)
	cases := []struct {
		name, version string
		// line is the start line as its level, its message and its pairs,
		// every pair it carries and in order up to the four that name the
		// entry, which leaves no room for the token's id.
		line []string
		// build is the build the version names, by the -ee it ends with.
		build string
	}{
		{
			name: "the recorded release", version: recordedRelease,
			line:  []string{"INFO", phaseBEntryLog, "phase=B", "reason=", "bucket=" + recorded, "recorded_bucket=" + recorded, "listing_only=false"},
			build: "ee",
		},
		{
			name: "the prerelease past the table", version: next,
			line:  []string{"INFO", listingOnlyEntryLog, "phase=B", "reason=", "bucket=" + finegrained.Bucket(next), "recorded_bucket=" + recorded, "listing_only=true"},
			build: "unknown",
		},
		{
			name: "a release outside the record", version: releaseOutsideTheTable,
			line: []string{
				"INFO", phaseAEntryLog, "phase=A", "reason=" + string(finegrained.FallbackVersionOutside),
				"bucket=" + finegrained.Bucket(releaseOutsideTheTable), "recorded_bucket=" + recorded,
			},
			build: "ee",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := newFineGrainedGitLab(t)
			g.setVersion(tc.version)
			logs := captureLogs(t)
			pool, _ := fineGrainedEntry(t, g)
			pool.revalidateAll(context.Background())
			pool.revalidateAll(context.Background())
			if g.versions.Load() != 3 {
				t.Fatalf("the build and two revalidations read the version %d times, want three", g.versions.Load())
			}
			// Every line about the entry ends naming it, this one before the
			// entry exists: the instance, whether it is licensed, its build,
			// and the handle of the credential, never the credential.
			want := append(slices.Clone(tc.line),
				"gitlab_url="+g.server.URL, "enterprise=false", "gitlab_build="+tc.build,
				telemetry.LogFieldCredentialHash+"="+CredentialHash("glpat-fine-grained"))
			starts, rereads := fineGrainedEntryLines(logs)
			if len(starts) != 1 || !slices.Equal(starts[0], want) {
				t.Errorf("start lines = %q, want one, %q", starts, want)
			}
			if len(rereads) != 0 {
				t.Errorf("revalidations that found the verdict the build judged wrote %q", rereads)
			}
		})
	}
}

// fineGrainedEntryLines returns, from what logs captured, the lines an entry
// build wrote about a fine-grained token's authority, each as its level, its
// message and its pairs written key=value, and the messages of the lines a
// re-read wrote.
func fineGrainedEntryLines(logs *capturedRecords) (starts [][]string, rereads []string) {
	logs.mu.Lock()
	defer logs.mu.Unlock()
	for _, record := range logs.records {
		switch record.Message {
		case phaseAEntryLog, phaseBEntryLog, listingOnlyEntryLog:
			line := []string{record.Level.String(), record.Message}
			record.Attrs(func(attr slog.Attr) bool {
				line = append(line, attr.Key+"="+attr.Value.String())
				return true
			})
			starts = append(starts, line)
		case rereadMovedLog, rereadKeptLog:
			rereads = append(rereads, record.Message)
		}
	}
	return starts, rereads
}

// TestGetOrCreate_FineGrainedTokenUnderIgnoreScopes_IsStillJudged verifies
// --ignore-scopes skips the scope filter and the read_api narrowing and
// nothing else: the token is still asked about, so a fine-grained token's
// client still carries its authority, while the entry's configuration holds no
// scopes.
func TestGetOrCreate_FineGrainedTokenUnderIgnoreScopes_IsStillJudged(t *testing.T) {
	g := newFineGrainedGitLab(t)
	cfg := testConfig(g.server.URL)
	var entryCfg *config.ServerConfig
	factory := func(_ *gitlabclient.Client, built *config.ServerConfig) (*mcp.Server, error) {
		entryCfg = built
		return mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "0.0.0"}, nil), nil
	}
	entry, err := New(cfg, factory).GetOrCreateEntry("glpat-ignored", g.server.URL, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry() error: %v", err)
	}
	if entry.Client().Authority() == nil || entryCfg.TokenScopes != nil || g.self.Load() != 1 {
		t.Errorf("authority %v, scopes %v, self requests %d; want an authority, no scopes, one request",
			entry.Client().Authority(), entryCfg.TokenScopes, g.self.Load())
	}
}

// TestGetOrCreateEntryWithFacts_TakesTheVerifiersFacts verifies an entry
// handed what the OAuth verifier learned about the token asks the self
// endpoint nothing and reads the grant by the id it was handed.
func TestGetOrCreateEntryWithFacts_TakesTheVerifiersFacts(t *testing.T) {
	g := newFineGrainedGitLab(t)
	cfg := testConfig(g.server.URL)
	cfg.IgnoreScopes = false
	facts := gitlabclient.FactsFromScopes([]string{gitlabclient.ScopeGranular}, fineGrainedTokenID)
	entry, err := New(cfg, testFactory()).GetOrCreateEntryWithFacts("gloas-or-pat", g.server.URL, &facts)
	if err != nil {
		t.Fatalf("GetOrCreateEntryWithFacts() error: %v", err)
	}
	if g.self.Load() != 0 || g.grants.Load() != 1 || entry.Client().Authority().Phase() != finegrained.PhaseGranted {
		t.Errorf("self %d, grant %d, phase %v; want none, one, phase B", g.self.Load(), g.grants.Load(), entry.Client().Authority().Phase())
	}
}

// TestGetOrCreate_FineGrainedBuild_HoldsTheProbesSlotThroughTheSelfReadAndNotTheTier
// verifies where a build holds a probe slot (issue 1863): the slot the
// credential probe takes is still held while the token's own description is
// read, which carries the grant from GitLab 19.5, and is given back before the
// tier is detected; the fine-grained reads after the tier take one of their
// own, and nothing is held once the entry exists.
func TestGetOrCreate_FineGrainedBuild_HoldsTheProbesSlotThroughTheSelfReadAndNotTheTier(t *testing.T) {
	g := newFineGrainedGitLab(t)
	var pool *ServerPool
	var heldAtUser, heldAtSelf, heldAtLicense, heldAtGrant atomic.Int64
	heldAtLicense.Store(-1)
	heldAtUser.Store(-1)
	// The first GET /user is the credential probe; the one after the entry
	// exists reads the user behind the credential, under no slot.
	onUser := func() { heldAtUser.CompareAndSwap(-1, int64(len(pool.probes))) }
	onSelf := func() { heldAtSelf.Store(int64(len(pool.probes))) }
	onLicense := func() { heldAtLicense.Store(int64(len(pool.probes))) }
	onGrant := func() { heldAtGrant.Store(int64(len(pool.probes))) }
	g.onUser.Store(&onUser)
	g.onSelf.Store(&onSelf)
	g.onLicense.Store(&onLicense)
	g.onGrant.Store(&onGrant)
	cfg := testConfig(g.server.URL)
	cfg.IgnoreScopes = false
	cfg.TierExplicit = false
	pool = New(cfg, testFactory())
	if _, err := pool.GetOrCreateEntry("glpat-slot", g.server.URL, nil); err != nil {
		t.Fatalf("GetOrCreateEntry() error: %v", err)
	}
	got := []int64{heldAtUser.Load(), heldAtSelf.Load(), heldAtLicense.Load(), heldAtGrant.Load(), int64(len(pool.probes))}
	if want := []int64{1, 1, 0, 1, 0}; !slices.Equal(got, want) {
		t.Errorf("slots held at the credential probe, the token's description, the tier's license read, "+
			"the grant read and after the build = %v, want %v", got, want)
	}
}

// TestGetOrCreate_ConcurrentBuildsOfDistinctCredentials_ReadTheirTokensWithinTheProbeSlots
// verifies the self reads of builds for distinct credentials are bounded
// across builds by the probe slots (issue 1863): with every slot held by a
// build whose token's description has not been answered yet, a build for
// another credential sends no request for its own until a slot is free, and is
// answered ErrCredentialProbeBusy once the probe wait passes, while the builds
// holding the slots finish once GitLab answers them.
func TestGetOrCreate_ConcurrentBuildsOfDistinctCredentials_ReadTheirTokensWithinTheProbeSlots(t *testing.T) {
	g := newFineGrainedGitLab(t)
	answer := make(chan struct{})
	var inSelf atomic.Int64
	park := func() {
		inSelf.Add(1)
		<-answer
	}
	g.onSelf.Store(&park)
	cfg := testConfig(g.server.URL)
	cfg.IgnoreScopes = false
	pool := New(cfg, testFactory(), func(p *ServerPool) { p.probeQueueTimeout = 50 * time.Millisecond })

	const latecomers = 4
	holderErrs := make(chan error, maxConcurrentCredentialProbes)
	lateErrs := make(chan error, latecomers)
	var holders, late sync.WaitGroup
	answered := false
	answerAll := func() {
		if !answered {
			answered = true
			close(answer)
		}
	}
	defer func() {
		answerAll()
		holders.Wait()
		late.Wait()
	}()

	for i := range maxConcurrentCredentialProbes {
		holders.Go(func() {
			_, err := pool.GetOrCreate("glpat-holder-"+strconv.Itoa(i), g.server.URL)
			holderErrs <- err
		})
	}
	awaitCondition(t, "every probe slot's build reading its token", func() bool {
		return inSelf.Load() == maxConcurrentCredentialProbes
	})
	for i := range latecomers {
		late.Go(func() {
			_, err := pool.GetOrCreate("glpat-latecomer-"+strconv.Itoa(i), g.server.URL)
			lateErrs <- err
		})
	}
	awaitCondition(t, "the latecomers answered, or reading their tokens", func() bool {
		return len(lateErrs) == latecomers || inSelf.Load() > maxConcurrentCredentialProbes
	})
	if got := inSelf.Load(); got != maxConcurrentCredentialProbes {
		t.Errorf("token descriptions in flight = %d, want at most the %d probe slots", got, maxConcurrentCredentialProbes)
	}

	answerAll()
	holders.Wait()
	late.Wait()
	close(holderErrs)
	close(lateErrs)
	for err := range holderErrs {
		if err != nil {
			t.Errorf("a build holding a slot: error %v, want an entry", err)
		}
	}
	for err := range lateErrs {
		if !errors.Is(err, ErrCredentialProbeBusy) {
			t.Errorf("a build that found no slot: error %v, want ErrCredentialProbeBusy", err)
		}
	}
}

// TestGetOrCreate_SelfReadUnderTheProbesSlot_AddsNoWait verifies holding the
// credential probe's slot through the token's description makes no build wait
// for a second slot (issue 1863): every other slot is taken for good while the
// credential is probed, so a build that waited for one would be answered
// ErrCredentialProbeBusy, and yet a classic token, a fine-grained one and a
// token the OAuth verifier described are each built. Only the fine-grained
// token's reads after the tier take a slot again, the one the build gave back.
func TestGetOrCreate_SelfReadUnderTheProbesSlot_AddsNoWait(t *testing.T) {
	described := gitlabclient.FactsFromScopes([]string{"api"}, 0)
	cases := []struct {
		name       string
		selfScopes string
		known      *gitlabclient.TokenFacts
		wantSelf   int64
		wantGrants int64
	}{
		{name: "classic token in legacy mode", selfScopes: `["api"]`, wantSelf: 1},
		{name: "fine-grained token in legacy mode", selfScopes: `["granular"]`, wantSelf: 1, wantGrants: 1},
		{name: "token the OAuth verifier described", selfScopes: `["api"]`, known: &described},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := newFineGrainedGitLab(t)
			scopes := tc.selfScopes
			g.selfScopes.Store(&scopes)
			var pool *ServerPool
			var heldAtSelf atomic.Int64
			fill := func() { fillProbeSlots(pool) }
			onSelf := func() { heldAtSelf.Store(int64(len(pool.probes))) }
			g.onUser.Store(&fill)
			g.onSelf.Store(&onSelf)
			cfg := testConfig(g.server.URL)
			cfg.IgnoreScopes = false
			pool = New(cfg, testFactory(), func(p *ServerPool) { p.probeQueueTimeout = 20 * time.Millisecond })
			if _, err := pool.GetOrCreateEntryWithFacts("glpat-no-wait", g.server.URL, tc.known); err != nil {
				t.Fatalf("GetOrCreateEntryWithFacts() error = %v, want an entry built without a wait", err)
			}
			if g.self.Load() != tc.wantSelf || g.grants.Load() != tc.wantGrants {
				t.Errorf("self requests %d, grant reads %d; want %d, %d", g.self.Load(), g.grants.Load(), tc.wantSelf, tc.wantGrants)
			}
			if tc.wantSelf > 0 && heldAtSelf.Load() != maxConcurrentCredentialProbes {
				t.Errorf("slots held at the token's description = %d, want all %d, the build's among them",
					heldAtSelf.Load(), maxConcurrentCredentialProbes)
			}
		})
	}
}

// TestGetOrCreate_FineGrainedReadsFindNoSlot_AreBusyNotRefused verifies a
// build whose fine-grained reads find every probe slot taken past the wait is
// answered ErrCredentialProbeBusy, the retryable 503 POL-006 declares, and
// builds no entry. The slots are taken while the tier is detected, after the
// build gave back the one it read its token under.
func TestGetOrCreate_FineGrainedReadsFindNoSlot_AreBusyNotRefused(t *testing.T) {
	g := newFineGrainedGitLab(t)
	var pool *ServerPool
	fill := func() { fillProbeSlots(pool) }
	g.onLicense.Store(&fill)
	cfg := testConfig(g.server.URL)
	cfg.IgnoreScopes = false
	cfg.TierExplicit = false
	pool = New(cfg, testFactory(), func(p *ServerPool) { p.probeQueueTimeout = 20 * time.Millisecond })
	_, err := pool.GetOrCreateEntry("glpat-busy", g.server.URL, nil)
	if !errors.Is(err, ErrCredentialProbeBusy) || pool.Size() != 0 || g.grants.Load() != 0 {
		t.Errorf("error %v, size %d, grant reads %d; want busy, nothing built, nothing read", err, pool.Size(), g.grants.Load())
	}
}

// TestRevalidateAll_FineGrainedEntry_RereadsWithoutASlot verifies an accepted
// revalidation re-reads a fine-grained entry's grant and version with every
// probe slot taken, since the sweep takes none, and that the authority it
// carries is replaced only by reads that answered: a version read the
// instance did not answer keeps it, and is logged once with its reason and
// never the token's id; an upgrade to a release the table does not record
// moves it to phase A and says so once, with the phase, the reason and both
// major.minors, however many sweeps find it there; and a return to the
// recorded release with the grant read moves it back and says so too.
func TestRevalidateAll_FineGrainedEntry_RereadsWithoutASlot(t *testing.T) {
	g := newFineGrainedGitLab(t)
	pool, entry := fineGrainedEntry(t, g)
	first := entry.Client().Authority()
	takeEveryProbeSlot(t, pool)
	logs := captureLogs(t)

	g.setVersion("")
	pool.revalidateAll(context.Background())
	pool.revalidateAll(context.Background())
	if entry.Client().Authority() != first || g.versions.Load() != 3 {
		t.Errorf("after two failed re-reads: authority replaced %v, version reads %d; want kept and three reads",
			entry.Client().Authority() != first, g.versions.Load())
	}
	kept := 0
	logs.mu.Lock()
	records := slices.Clone(logs.records)
	logs.mu.Unlock()
	for _, record := range records {
		if record.Message == rereadKeptLog {
			kept++
			if reason, _ := logAttr(record, "reason"); reason.String() != string(finegrained.FallbackVersionUnanswered) {
				t.Errorf("kept with reason %q", reason.String())
			}
		}
		record.Attrs(func(attr slog.Attr) bool {
			if strings.Contains(attr.Value.String(), strconv.Itoa(fineGrainedTokenID)) {
				t.Errorf("log %q carries the token's id in %s", record.Message, attr.Key)
			}
			return true
		})
	}
	if kept != 1 {
		t.Errorf("the kept re-read was logged %d times, want once", kept)
	}

	if _, logged := logs.find(rereadMovedLog); logged {
		t.Error("a re-read that kept the authority was logged as one that moved it")
	}

	g.setVersion(releaseOutsideTheTable)
	pool.revalidateAll(context.Background())
	pool.revalidateAll(context.Background())
	upgraded := entry.Client().Authority()
	if upgraded.Phase() != finegrained.PhaseUnknown || upgraded.Fallback() != finegrained.FallbackVersionOutside {
		t.Errorf("after the upgrade: phase %v, fallback %q; want phase A outside the record", upgraded.Phase(), upgraded.Fallback())
	}
	outside := "A " + string(finegrained.FallbackVersionOutside) + " " + finegrained.Bucket(releaseOutsideTheTable)
	assertMovedLogs(t, logs, []string{outside})

	g.setVersion(recordedPatchRelease)
	pool.revalidateAll(context.Background())
	if got := entry.Client().Authority(); got.Phase() != finegrained.PhaseGranted || got.Reported() != recordedPatchRelease {
		t.Errorf("back at the recorded release: phase %v at %q; want phase B at %s", got.Phase(), got.Reported(), recordedPatchRelease)
	}
	assertMovedLogs(t, logs, []string{outside, "B  " + actiongrants.Table().Bucket})
}

// assertMovedLogs holds the lines a fine-grained re-read that moved an entry
// wrote, in order, each as its phase, reason and reported major.minor, and
// every one of them to the recorded major.minor beside them.
func assertMovedLogs(t *testing.T, logs *capturedRecords, want []string) {
	t.Helper()
	logs.mu.Lock()
	records := slices.Clone(logs.records)
	logs.mu.Unlock()
	var got []string
	for _, record := range records {
		if record.Message != rereadMovedLog {
			continue
		}
		phase, _ := logAttr(record, "phase")
		reason, _ := logAttr(record, "reason")
		bucket, _ := logAttr(record, "bucket")
		recorded, _ := logAttr(record, "recorded_bucket")
		got = append(got, phase.String()+" "+reason.String()+" "+bucket.String())
		if recorded.String() != actiongrants.Table().Bucket {
			t.Errorf("moved line names the recorded major.minor %q, want %q", recorded.String(), actiongrants.Table().Bucket)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("moved lines = %q, want %q", got, want)
	}
}

// TestGetOrCreate_AKindNothingAnswered_IsAskedAtTheBuildAndKeptUnknown verifies
// what a build does with a token whose kind it was not told: one the self
// endpoint does not describe is built with the kind unknown and no authority;
// one the OAuth verifier handed with assumed scopes is asked about too, and
// the self endpoint's answer replaces the assumption, a fine-grained token
// then carrying its authority from the build; and an assumption the self
// endpoint does not answer either is kept, with the kind still unknown.
func TestGetOrCreate_AKindNothingAnswered_IsAskedAtTheBuildAndKeptUnknown(t *testing.T) {
	g := newFineGrainedGitLab(t)
	g.selfStatus.Store(http.StatusServiceUnavailable)
	_, undescribed := fineGrainedEntry(t, g)
	if facts := undescribed.tokenFacts(); !facts.KindUnknown || undescribed.Client().Authority() != nil {
		t.Errorf("an undescribed token: facts %+v, authority %v; want the kind unknown and none", facts, undescribed.Client().Authority())
	}

	cfg := testConfig(g.server.URL)
	cfg.IgnoreScopes = false
	pool := New(cfg, testFactory())
	assumed := gitlabclient.FactsFromScopes([]string{"api", "read_api"}, 0)
	assumed.KindUnknown = true
	kept, err := pool.GetOrCreateEntryWithFacts("glpat-assumed-kept", g.server.URL, &assumed)
	if err != nil {
		t.Fatalf("GetOrCreateEntryWithFacts() error: %v", err)
	}
	if facts := kept.tokenFacts(); !facts.KindUnknown || !slices.Equal(facts.Scopes, assumed.Scopes) || kept.Config().TokenScopes == nil {
		t.Errorf("an assumption nothing answered: facts %+v, scopes served %v; want the assumption kept", facts, kept.Config().TokenScopes)
	}

	g.selfStatus.Store(0)
	asked := g.self.Load()
	replaced, err := pool.GetOrCreateEntryWithFacts("glpat-assumed-replaced", g.server.URL, &assumed)
	if err != nil {
		t.Fatalf("GetOrCreateEntryWithFacts() error: %v", err)
	}
	if facts := replaced.tokenFacts(); facts.KindUnknown || !facts.FineGrained || g.self.Load() != asked+1 {
		t.Errorf("an assumption the self endpoint answered: facts %+v after %d requests; want the fine-grained answer after one",
			facts, g.self.Load()-asked)
	}
	if got := replaced.Client().Authority(); got == nil || got.Phase() != finegrained.PhaseGranted {
		t.Errorf("an assumption the self endpoint answered: authority %v, want phase B from the build", got)
	}
}

// TestRevalidateAll_AnUnknownKind_IsAskedUntilGitLabAnswers verifies an
// accepted revalidation asks the self endpoint again about an entry whose
// token's kind its build could not learn: a round it does not answer changes
// nothing and warns about nothing; the round it answers that the token is a
// fine-grained one gives the entry's client its authority with every probe
// slot taken, since the sweep takes none, and says so once without the
// token's id; the rounds after that re-read the grant like any fine-grained
// entry's and do not ask the kind again. A token it learns is a classic one is
// given nothing and never asked again.
func TestRevalidateAll_AnUnknownKind_IsAskedUntilGitLabAnswers(t *testing.T) {
	g := newFineGrainedGitLab(t)
	g.selfStatus.Store(http.StatusBadGateway)
	pool, entry := fineGrainedEntry(t, g)
	takeEveryProbeSlot(t, pool)
	logs := captureLogs(t)

	pool.revalidateAll(context.Background())
	if entry.Client().Authority() != nil || g.self.Load() != 2 {
		t.Fatalf("an unanswered round: authority %v after %d descriptions asked; want none after two",
			entry.Client().Authority(), g.self.Load())
	}
	if record, warned := logs.findLevel(slog.LevelWarn); warned {
		t.Errorf("an unanswered round warned %q", record.Message)
	}

	g.selfStatus.Store(0)
	pool.revalidateAll(context.Background())
	if got := entry.Client().Authority(); got == nil || got.Phase() != finegrained.PhaseGranted {
		t.Fatalf("the round that answered: authority %v, want phase B", got)
	}
	record, logged := logs.find(kindLearnedLog)
	if !logged {
		t.Error("learning the token's kind was not logged")
	} else if phase, _ := logAttr(record, "phase"); phase.String() != "B" {
		t.Errorf("the kind was logged as learned in phase %q, want B", phase.String())
	}
	grants := g.grants.Load()
	pool.revalidateAll(context.Background())
	if g.self.Load() != 3 || g.grants.Load() != grants+1 {
		t.Errorf("the round after: %d descriptions asked in all and %d grant reads more; want three and one",
			g.self.Load(), g.grants.Load()-grants)
	}

	classicGitLab := newFineGrainedGitLab(t)
	classicGitLab.selfStatus.Store(http.StatusBadGateway)
	classicPool, classicEntry := fineGrainedEntry(t, classicGitLab)
	api := `["api"]`
	classicGitLab.selfScopes.Store(&api)
	classicGitLab.selfStatus.Store(0)
	classicPool.revalidateAll(context.Background())
	classicPool.revalidateAll(context.Background())
	if facts := classicEntry.tokenFacts(); facts.KindUnknown || facts.FineGrained || classicEntry.Client().Authority() != nil ||
		classicGitLab.self.Load() != 2 {
		t.Errorf("a token learned to be classic: facts %+v, authority %v, %d descriptions asked; want it known, none, two",
			facts, classicEntry.Client().Authority(), classicGitLab.self.Load())
	}
}

// TestRevalidateAll_AClassicEntry_RereadsNothing verifies a classic token's
// entry costs a revalidation nothing beyond the credential probe, and is not
// logged as a fine-grained re-read that kept what it was shown.
func TestRevalidateAll_AClassicEntry_RereadsNothing(t *testing.T) {
	g := newFineGrainedGitLab(t)
	cfg := testConfig(g.server.URL)
	facts := gitlabclient.FactsFromScopes([]string{"api"}, 3)
	pool := New(cfg, testFactory())
	if _, err := pool.GetOrCreateEntryWithFacts("glpat-classic", g.server.URL, &facts); err != nil {
		t.Fatalf("GetOrCreateEntryWithFacts() error: %v", err)
	}
	if g.versions.Load() != 1 {
		t.Errorf("a classic entry's build read the version %d times, want once, for the build of its instance", g.versions.Load())
	}
	logs := captureLogs(t)
	pool.revalidateAll(context.Background())
	if g.grants.Load() != 0 || g.versions.Load() != 1 {
		t.Errorf("a classic entry's build and revalidation read %d grants and %d versions, want none and the build's", g.grants.Load(), g.versions.Load())
	}
	if _, logged := logs.find(rereadKeptLog); logged {
		t.Error("a classic entry's revalidation was logged as a fine-grained re-read that kept its authority")
	}
}

// The six log lines a fine-grained entry may write: when it is built in phase
// A, in phase B with the grant deciding the listing and the calls, or in phase
// B with the grant deciding the listing alone; when a re-read moved it to
// another verdict, when a re-read kept the authority it carried, and when a
// revalidation learns that a token whose kind was not known is a fine-grained
// one.
const (
	phaseAEntryLog      = "server pool: a fine-grained token's grant was not evaluated; withholding what no grant reaches"
	phaseBEntryLog      = "server pool: a fine-grained token's grant was read; it decides the listing and the calls"
	listingOnlyEntryLog = "server pool: a fine-grained token's grant was read; it decides the listing alone, and every call phase A allows is handed to GitLab"
	rereadMovedLog      = "server pool: a fine-grained token's re-read moved what it is shown"
	rereadKeptLog       = "server pool: a fine-grained token's re-read could not be used; keeping what it was shown"
	kindLearnedLog      = "server pool: a token whose kind was not known is a fine-grained one; serving it what it may be shown"
)

// insufficientScopeBody is GitLab's answer to GET /api/v4/user for a token
// that carries none of the scopes the route takes (lib/api/api_guard.rb at
// v19.4.1-ee): a 403 whose RFC 6750 code is insufficient_scope.
const insufficientScopeBody = `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token.","scope":"api read_api read_user"}`

// belowMinimumGitLab is an instance whose credential probe and token
// description a test sets: the probe answers 200, or 403 with userBody when
// one is stored, and the description names selfScopes, or answers 500 when
// none is stored, which leaves the token's kind unknown. It counts the license
// reads a tier detection makes, so a test can tell whether the tier was asked.
type belowMinimumGitLab struct {
	*httptest.Server
	userBody     atomic.Pointer[string]
	selfScopes   atomic.Pointer[[]string]
	licenseCalls atomic.Int64
}

func newBelowMinimumGitLab(t *testing.T) *belowMinimumGitLab {
	t.Helper()
	g := &belowMinimumGitLab{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if body := g.userBody.Load(); body != nil {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(*body))
			return
		}
		_, _ = w.Write([]byte(`{"id":7,"username":"reader"}`))
	})
	mux.HandleFunc("GET /api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
		scopes := g.selfScopes.Load()
		if scopes == nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, map[string]any{"id": 1, "scopes": *scopes, "active": true})
	})
	mux.HandleFunc("GET /api/v4/license", func(w http.ResponseWriter, _ *http.Request) {
		g.licenseCalls.Add(1)
		w.WriteHeader(http.StatusForbidden)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	})
	g.Server = httptest.NewServer(mux)
	t.Cleanup(g.Close)
	return g
}

// answer sets the scopes the token's own description names.
func (g *belowMinimumGitLab) answer(scopes ...string) {
	g.selfScopes.Store(&scopes)
}

// refuseForScope makes the credential probe answer 403 insufficient_scope.
func (g *belowMinimumGitLab) refuseForScope() {
	body := insufficientScopeBody
	g.userBody.Store(&body)
}

// TestGetOrCreate_ProbeRefusedForWantOfAScope_IsRefusedBelowMinimum covers a
// token GET /api/v4/user refuses with insufficient_scope, one carrying no
// scope that reaches the API, read_repository or self_rotate alone among
// them: it is refused with ErrCredentialBelowMinimum, which the gate answers
// 403 and does not charge, never with ErrInvalidCredential, which it charges,
// and no entry is built and no tier asked for it.
func TestGetOrCreate_ProbeRefusedForWantOfAScope_IsRefusedBelowMinimum(t *testing.T) {
	g := newBelowMinimumGitLab(t)
	g.refuseForScope()
	cfg := testConfig(g.URL)
	cfg.TierExplicit = false
	pool := New(cfg, testFactory())
	t.Cleanup(pool.Close)

	entry, err := pool.GetOrCreateEntry("glpat-self-rotate", g.URL, nil)
	if entry != nil || !errors.Is(err, ErrCredentialBelowMinimum) || errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("GetOrCreateEntry = %v, %v; want no entry and ErrCredentialBelowMinimum alone", entry, err)
	}
	if n := g.licenseCalls.Load(); n != 0 || pool.Size() != 0 {
		t.Errorf("license read %d times, pool size %d; want neither for a refused token", n, pool.Size())
	}
}

// TestGetOrCreate_ScopesBelowTheMinimum_AreRefusedBeforeTheTier covers a token
// the probe accepts and whose own description names no scope that reaches the
// API: read_user is the usual one, since GET /api/v4/user takes it. It is
// refused before the tier is asked, under --ignore-scopes as well, which skips
// the scope filter and the narrowing and never the minimum. A token at the
// minimum, and one whose scopes nothing answered for, are admitted and cost
// the tier its request.
func TestGetOrCreate_ScopesBelowTheMinimum_AreRefusedBeforeTheTier(t *testing.T) {
	for _, tc := range []struct {
		name         string
		scopes       []string
		ignoreScopes bool
		refused      bool
	}{
		{name: "read_user", scopes: []string{"read_user"}, refused: true},
		{name: "read_user under ignore-scopes", scopes: []string{"read_user"}, ignoreScopes: true, refused: true},
		{name: "repository scopes", scopes: []string{"read_repository", "write_repository"}, refused: true},
		{name: "read_api", scopes: []string{"read_api"}},
		{name: "read_user beside read_api", scopes: []string{"read_user", "read_api"}},
		{name: "scopes nothing answered for"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newBelowMinimumGitLab(t)
			if tc.scopes != nil {
				g.answer(tc.scopes...)
			}
			cfg := testConfig(g.URL)
			cfg.TierExplicit = false
			cfg.IgnoreScopes = tc.ignoreScopes
			pool := New(cfg, testFactory())
			t.Cleanup(pool.Close)

			entry, err := pool.GetOrCreateEntry("glpat-"+strings.ReplaceAll(tc.name, " ", "-"), g.URL, nil)
			if !tc.refused {
				if err != nil || entry == nil || g.licenseCalls.Load() != 1 {
					t.Fatalf("GetOrCreateEntry = %v, %v with the license read %d times; want an entry and one read",
						entry, err, g.licenseCalls.Load())
				}
				return
			}
			if entry != nil || !errors.Is(err, ErrCredentialBelowMinimum) {
				t.Fatalf("GetOrCreateEntry = %v, %v; want no entry and ErrCredentialBelowMinimum", entry, err)
			}
			if n := g.licenseCalls.Load(); n != 0 {
				t.Errorf("the license was read %d times for a refused token, want none", n)
			}
		})
	}
}

// belowMinimumEntry builds a pool over g that records every eviction cause
// and every verdict handed to its below-minimum record, and the one entry the
// tests then find below the minimum.
func belowMinimumEntry(t *testing.T, g *belowMinimumGitLab, remember bool) (pool *ServerPool, entry *Entry, causes *[]EvictionCause, recorded *[]string) {
	t.Helper()
	causes, recorded = &[]EvictionCause{}, &[]string{}
	pool = New(testConfig(g.URL), testFactory(), WithOnEvict(func(_ *Entry, cause EvictionCause) {
		*causes = append(*causes, cause)
	}))
	t.Cleanup(pool.Close)
	if remember {
		pool.RememberBelowMinimum(func(gitlabURL, token string) {
			*recorded = append(*recorded, gitlabURL+" "+token)
		})
	}
	entry, err := pool.GetOrCreateEntry("glpat-narrow", g.URL, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry: %v", err)
	}
	return pool, entry, causes, recorded
}

// assertEndedBelowMinimum holds the pool to having ended the entry as below the
// minimum: gone, counted apart from a credential GitLab refused, told to its
// owner as CauseBelowMinimum, never marked rejected, and recorded as wanted.
func assertEndedBelowMinimum(t *testing.T, pool *ServerPool, entry *Entry, causes, recorded, want []string) {
	t.Helper()
	stats := pool.Stats()
	if pool.Size() != 0 || stats.BelowMinimumEvictions != 1 || stats.RejectedCredentialEvictions != 0 || stats.RevalidationsFailed != 0 {
		t.Errorf("size %d, below-minimum %d, rejected %d, revalidations failed %d; want 0, 1, 0, 0",
			pool.Size(), stats.BelowMinimumEvictions, stats.RejectedCredentialEvictions, stats.RevalidationsFailed)
	}
	if !slices.Equal(causes, []string{string(CauseBelowMinimum)}) || entry.rejected.Load() {
		t.Errorf("eviction causes %v, rejected %v; want [%s] and not rejected", causes, entry.rejected.Load(), CauseBelowMinimum)
	}
	if !slices.Equal(recorded, want) {
		t.Errorf("recorded %q, want %q", recorded, want)
	}
}

// causeNames spells a list of eviction causes as strings.
func causeNames(causes []EvictionCause) []string {
	names := make([]string, len(causes))
	for i, cause := range causes {
		names[i] = string(cause)
	}
	return names
}

// TestConfirmUnexplainedRefusal_ProbeFindsTheCredentialBelowMinimum_EndsTheEntryAndRemembersIt
// covers a confirmation of a 401 that named no cause, answered 403
// insufficient_scope: the credential is genuine and below the minimum, so the
// entry it was admitted to while that was not known ends as admission would
// have refused it, and the verdict goes to the door's record so the next
// request is refused from memory.
func TestConfirmUnexplainedRefusal_ProbeFindsTheCredentialBelowMinimum_EndsTheEntryAndRemembersIt(t *testing.T) {
	g := newBelowMinimumGitLab(t)
	pool, entry, causes, recorded := belowMinimumEntry(t, g, true)
	g.refuseForScope()

	pool.confirmUnexplainedRefusal(sessionKey("glpat-narrow", g.URL), entry)

	assertEndedBelowMinimum(t, pool, entry, causeNames(*causes), *recorded, []string{g.URL + " glpat-narrow"})
}

// TestRevalidateEntry_ProbeFindsTheCredentialBelowMinimum_EndsTheEntry covers
// the same verdict on a revalidation round, with no record installed, which
// ends the entry all the same: the next request then rebuilds it and reaches
// the verdict at admission.
func TestRevalidateEntry_ProbeFindsTheCredentialBelowMinimum_EndsTheEntry(t *testing.T) {
	g := newBelowMinimumGitLab(t)
	pool, entry, causes, recorded := belowMinimumEntry(t, g, false)
	g.refuseForScope()

	pool.revalidateEntry(t.Context(), sessionKey("glpat-narrow", g.URL), entry)

	assertEndedBelowMinimum(t, pool, entry, causeNames(*causes), *recorded, []string{})
	// GitLab still took the token, which is what a revalidation asks, so the
	// round counts as one that succeeded, as the re-read of a token's kind
	// counts the same verdict.
	if got := pool.Stats().RevalidationsSucceeded; got != 1 {
		t.Errorf("revalidations succeeded = %d, want 1", got)
	}
}

// TestEvictBelowMinimum_NothingToHandTheVerdictTo_EndsTheEntryAllTheSame covers
// an entry with no hand-off of its own, as an entry assembled outside the pool
// carries, and a record installed as nil, which installs none: the entry ends
// as below the minimum and nothing is called that is not there.
func TestEvictBelowMinimum_NothingToHandTheVerdictTo_EndsTheEntryAllTheSame(t *testing.T) {
	for _, tc := range []string{"the entry has no hand-off", "the record was installed as nil"} {
		t.Run(tc, func(t *testing.T) {
			g := newBelowMinimumGitLab(t)
			pool, entry, causes, recorded := belowMinimumEntry(t, g, true)
			if tc == "the entry has no hand-off" {
				entry.rememberBelowMinimum = nil
			} else {
				pool.RememberBelowMinimum(nil)
			}

			pool.evictBelowMinimum(t.Context(), sessionKey("glpat-narrow", g.URL), entry)

			assertEndedBelowMinimum(t, pool, entry, causeNames(*causes), *recorded, []string{})
		})
	}
}

// TestRevalidateEntry_KindLearnedBelowTheMinimum_EndsTheEntry covers a token
// admitted while its description went unanswered, so its scopes and kind were
// unknown, whose description, asked again on an accepted revalidation, names
// only read_user: the entry ends and the verdict is recorded, while the facts
// the entry held are left as they were.
func TestRevalidateEntry_KindLearnedBelowTheMinimum_EndsTheEntry(t *testing.T) {
	g := newBelowMinimumGitLab(t)
	cfg := testConfig(g.URL)
	cfg.IgnoreScopes = false
	causes, recorded := []EvictionCause{}, []string{}
	pool := New(cfg, testFactory(), WithOnEvict(func(_ *Entry, cause EvictionCause) { causes = append(causes, cause) }))
	t.Cleanup(pool.Close)
	pool.RememberBelowMinimum(func(gitlabURL, token string) { recorded = append(recorded, gitlabURL+" "+token) })
	entry, err := pool.GetOrCreateEntry("glpat-narrow", g.URL, nil)
	if err != nil || !entry.tokenFacts().KindUnknown {
		t.Fatalf("GetOrCreateEntry = %v, %v; want an entry whose kind is unknown", entry, err)
	}
	g.answer("read_user")

	pool.revalidateEntry(t.Context(), sessionKey("glpat-narrow", g.URL), entry)

	assertEndedBelowMinimum(t, pool, entry, causeNames(causes), recorded, []string{g.URL + " glpat-narrow"})
	if !entry.tokenFacts().KindUnknown {
		t.Error("the facts of an entry about to go were replaced")
	}
}

// TestEvictBelowMinimum_AnEntryNoLongerPooled_IsLeftAlone covers the verdict
// arriving for an entry the key no longer holds, rebuilt meanwhile or already
// gone: nothing is evicted, counted or recorded, since the entry under the key
// now was admitted on a check of its own.
func TestEvictBelowMinimum_AnEntryNoLongerPooled_IsLeftAlone(t *testing.T) {
	g := newBelowMinimumGitLab(t)
	pool, entry, causes, recorded := belowMinimumEntry(t, g, true)
	key := sessionKey("glpat-narrow", g.URL)

	pool.evictBelowMinimum(t.Context(), key, &Entry{})
	pool.evictBelowMinimum(t.Context(), "no such key", entry)

	if pool.Size() != 1 || pool.Stats().BelowMinimumEvictions != 0 || len(*causes) != 0 || len(*recorded) != 0 {
		t.Errorf("size %d, below-minimum %d, causes %v, recorded %v; want the entry kept and nothing counted",
			pool.Size(), pool.Stats().BelowMinimumEvictions, *causes, *recorded)
	}
}

// TestGetOrCreate_AnEntryWhoseTierIsDetected_AsksTheVersionOnce holds what
// issue 1491 costs an entry build: the tier probe reads the version first, for
// the instance plan, and the fine-grained grant and an enterprise build's
// warning read the version it already holds, so an entry asks /version once
// whatever its token, a classic one falling back to Free included.
func TestGetOrCreate_AnEntryWhoseTierIsDetected_AsksTheVersionOnce(t *testing.T) {
	cases := []struct {
		name  string
		facts *gitlabclient.TokenFacts
	}{
		{name: "a fine-grained token"},
		{name: "a classic token", facts: func() *gitlabclient.TokenFacts {
			facts := gitlabclient.FactsFromScopes([]string{"api"}, 3)
			return &facts
		}()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := newFineGrainedGitLab(t)
			cfg := testConfig(g.server.URL)
			cfg.IgnoreScopes = false
			cfg.TierExplicit = false
			pool := New(cfg, testFactory())
			if _, err := pool.GetOrCreateEntryWithFacts("glpat-detected", g.server.URL, tc.facts); err != nil {
				t.Fatalf("GetOrCreateEntryWithFacts() error: %v", err)
			}
			if n := g.versions.Load(); n != 1 {
				t.Errorf("the entry build asked /version %d times, want once", n)
			}
		})
	}
}
