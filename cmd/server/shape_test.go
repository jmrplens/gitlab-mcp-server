// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// shape_test.go covers what a server is built for, and how many of them a
// process ends up with.
//
// The key is the whole decision: two credentials whose configurations produce
// the same string are served by the same mcp.Server, and everything that server
// holds is decided by those values. A field wrongly left out of it would serve
// one tenant another tenant's catalog; a field wrongly put in would build one
// full server per credential, which is exactly the cost sharing exists to
// remove. Both directions are asserted here.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/serverpool"
)

// shapeTestConfig is the configuration every shape-key case starts from, so a
// difference between two keys is always the one field the case changed.
func shapeTestConfig() *config.ServerConfig {
	return &config.ServerConfig{
		GitLabURL:         "https://gitlab.example.com",
		ToolSurface:       config.ToolSurfaceDynamic,
		CapabilitySurface: config.CapabilitySurfaceFull,
		MetaParamSchema:   "opaque",
		Tier:              edition.Free,
		TierExplicit:      true,
	}
}

// TestServerShapeKey_TheInstanceIsNotPartOfTheShape pins the one field that is
// deliberately left out.
//
// Two instances of the same tier are served the same catalog, and what differs
// between them is the client, which is per credential regardless. Putting the
// URL in would build one full server per instance for no gain, and a deployment
// publishing several instances is exactly the one that most wants the sharing.
func TestServerShapeKey_TheInstanceIsNotPartOfTheShape(t *testing.T) {
	first := shapeTestConfig()
	second := shapeTestConfig()
	second.GitLabURL = "https://gitlab.other.example"

	if serverShapeKey(first, false) != serverShapeKey(second, false) {
		t.Errorf("two instances of one tier produced different shapes:\n %s\n %s",
			serverShapeKey(first, false), serverShapeKey(second, false))
	}
}

// TestServerShapeKey_EveryCatalogDecidingFieldChangesTheShape is the other
// direction: each field that decides which tools exist, what shape they are
// listed in, or how the catalog is narrowed must produce a different server.
//
// A field missing here is a tenant served somebody else's surface. The read_api
// reach derived from the token's scope is in the list on purpose: it is set
// per pool entry by NarrowToTokenScope rather than by configuration, so a
// read_api token and a full one must not share a catalog even though the
// operator configured neither.
func TestServerShapeKey_EveryCatalogDecidingFieldChangesTheShape(t *testing.T) {
	base := shapeTestConfig()
	baseKey := serverShapeKey(base, false)

	tests := []struct {
		name   string
		dotcom bool
		change func(*config.ServerConfig)
	}{
		{name: "tool surface", change: func(c *config.ServerConfig) { c.ToolSurface = config.ToolSurfaceMeta }},
		{name: "capability surface", change: func(c *config.ServerConfig) {
			c.CapabilitySurface = config.CapabilitySurfaceMinimal
		}},
		{name: "meta parameter schema", change: func(c *config.ServerConfig) { c.MetaParamSchema = "full" }},
		{name: "tier", change: func(c *config.ServerConfig) { c.Tier = edition.Ultimate }},
		// A Free instance is served what only an Enterprise Edition build has
		// where it runs one (ADR-0028), so the two editions never share a server.
		{name: "the build", change: func(c *config.ServerConfig) { c.Build = edition.BuildEnterprise }},
		{name: "whether the tier was pinned", change: func(c *config.ServerConfig) { c.TierExplicit = false }},
		{name: "gitlab.com rather than self-managed", dotcom: true},
		{name: "read only", change: func(c *config.ServerConfig) { c.ReadOnly = true }},
		{name: "the read_api reach derived from the token scope", change: func(c *config.ServerConfig) {
			c.ReadAPIOnly = true
		}},
		{name: "safe mode", change: func(c *config.ServerConfig) { c.SafeMode = true }},
		{name: "excluded tools", change: func(c *config.ServerConfig) { c.ExcludeTools = []string{"gitlab_project"} }},
		{name: "the token scopes", change: func(c *config.ServerConfig) { c.TokenScopes = []string{"read_api"} }},
		{name: "statelessness", change: func(c *config.ServerConfig) { c.Stateless = true }},
		// The language is set per process, so every shape of one deployment
		// carries the same; it is in the key because the shell installs it, and
		// a shape built for one language must not serve another.
		{name: "the language", change: func(c *config.ServerConfig) { c.Language = "xx" }},
		// Whether the door refuses every personal access token is the
		// deployment's as well; it words the answer the server holds for an
		// action GitLab serves only such a token (AUT-009, ADM-004).
		{name: "a door refusing personal access tokens", change: func(c *config.ServerConfig) { c.PersonalTokensRefused = true }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := shapeTestConfig()
			if tt.change != nil {
				tt.change(cfg)
			}

			if got := serverShapeKey(cfg, tt.dotcom); got == baseKey {
				t.Errorf("changing %s left the shape key unchanged (%s); "+
					"two credentials differing in it would share one catalog", tt.name, got)
			}
		})
	}
}

// TestServerShapeKey_IsStableForOneConfiguration pins that the key is a
// function of the configuration and nothing else: two equal configurations must
// hash together whatever order their slices were built in, or a process would
// accumulate a shape per request.
func TestServerShapeKey_IsStableForOneConfiguration(t *testing.T) {
	first := shapeTestConfig()
	first.ExcludeTools = []string{"gitlab_project"}
	first.TokenScopes = []string{"api", "read_api"}

	second := shapeTestConfig()
	second.ExcludeTools = []string{"gitlab_project"}
	// The same scopes in the other order: the key sorts them, since the pool
	// takes them from whatever GitLab or the bearer guard reported.
	second.TokenScopes = []string{"read_api", "api"}

	if serverShapeKey(first, false) != serverShapeKey(second, false) {
		t.Errorf("one configuration produced two shapes:\n %s\n %s",
			serverShapeKey(first, false), serverShapeKey(second, false))
	}
}

// TestServerShapeKey_AnUnsetLanguageIsEnglish pins that the key carries the
// language a server is served in rather than the field as written: a
// snapshot built by hand (a generator's, a test's) leaves it empty, and that
// is the same server as one configured for English, so the two must not form
// two shapes.
func TestServerShapeKey_AnUnsetLanguageIsEnglish(t *testing.T) {
	unset := shapeTestConfig()
	english := shapeTestConfig()
	english.Language = i18n.English

	if serverShapeKey(unset, false) != serverShapeKey(english, false) {
		t.Errorf("an unset language and English produced different shapes:\n %s\n %s",
			serverShapeKey(unset, false), serverShapeKey(english, false))
	}
	if key := serverShapeKey(unset, false); !strings.HasSuffix(key, "|lang=en") {
		t.Errorf("the shape key %q does not end with the language it is served in", key)
	}
}

// countingShapes returns a registry whose builder records how often it ran, so
// a test can assert that a shape is built once rather than per credential.
//
// The registration hook records the shapes it was handed, and asserts nothing
// on its own goroutine: it is called by get, under the registry's lock, so a
// failure here would be reported from whichever goroutine happened to be
// building.
func countingShapes(builds *int64, mu *sync.Mutex, fail error) (*shapeServers, *[]*serverShape) {
	var started []*serverShape
	shapes := newShapeServers(
		func(*config.ServerConfig, bool) (*serverShape, error) {
			mu.Lock()
			*builds++
			mu.Unlock()
			if fail != nil {
				return nil, fail
			}
			return &serverShape{shell: &serverShell{
				server: mcp.NewServer(&mcp.Implementation{Name: "shape", Version: "0"}, nil),
			}}, nil
		},
		func(shape *serverShape) {
			mu.Lock()
			started = append(started, shape)
			mu.Unlock()
		},
	)
	return shapes, &started
}

// TestShapeServers_Get_BuildsOncePerShape covers the whole point of the
// registry: the first credential of a configuration pays for the catalog and
// every later one finds it built.
//
// Building the catalog was the entire cost of a pool entry, measured at 1.8s on
// the dynamic surface, and it used to be paid on the first request of every
// credential. A second build for one shape would put that cost straight back.
func TestShapeServers_Get_BuildsOncePerShape(t *testing.T) {
	var builds int64
	var mu sync.Mutex
	shapes, started := countingShapes(&builds, &mu, nil)

	first, err := shapes.get(shapeTestConfig(), false)
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	// A second credential of the same shape, differing only in the instance,
	// which the key deliberately leaves out.
	sameShape := shapeTestConfig()
	sameShape.GitLabURL = "https://gitlab.other.example"
	second, err := shapes.get(sameShape, false)
	if err != nil {
		t.Fatalf("get(same shape): %v", err)
	}

	if second != first {
		t.Error("a second credential of one shape got a server of its own; the catalog was built twice")
	}
	if builds != 1 {
		t.Errorf("the builder ran %d time(s) for one shape, want 1", builds)
	}
	if first.key == "" {
		t.Error("the shape was filed without its key, so forget could never find it")
	}

	// A different shape is a different server, or one tenant's narrowing would
	// decide another's catalog.
	otherShape := shapeTestConfig()
	otherShape.ReadOnly = true
	third, err := shapes.get(otherShape, false)
	if err != nil {
		t.Fatalf("get(other shape): %v", err)
	}
	if third == first {
		t.Error("a read-only configuration was served the writable shape's server")
	}
	if builds != 2 {
		t.Errorf("the builder ran %d time(s) for two shapes, want 2", builds)
	}
	if got := shapes.count(); got != 2 {
		t.Errorf("count = %d, want 2", got)
	}

	// Registration is started once per built shape, and started by the registry
	// rather than by the builder. The order is what makes a fast failure able to
	// remove the shape it belongs to: started from inside build, the failure
	// would look for a shape not yet filed under its key, find nothing, and
	// leave a server with no tools cached for the life of the process.
	//
	// Copied out from under the recorder's lock before asserting: the registry
	// takes its own lock around the hook, so reaching into the registry while
	// holding this one would invert the two.
	mu.Lock()
	registered := slices.Clone(*started)
	mu.Unlock()

	if len(registered) != 2 {
		t.Fatalf("registration was started %d time(s) for two shapes, want 2", len(registered))
	}
	for i, shape := range registered {
		if shape.key == "" {
			t.Errorf("shape %d was handed to registration before it was filed under its key", i)
		}
		if shapes.forServer(shape.shell.server) != shape {
			t.Errorf("shape %d was handed to registration before it was reachable by server", i)
		}
	}
}

// TestShapeServers_Get_ABuildFailure_IsNotCached covers the error path: a
// configuration whose shell cannot be built (a malformed description
// substitution, say) must not leave anything behind for the next request to
// find.
func TestShapeServers_Get_ABuildFailure_IsNotCached(t *testing.T) {
	var builds int64
	var mu sync.Mutex
	forced := errors.New("the shell could not be built")
	shapes, started := countingShapes(&builds, &mu, forced)

	shape, err := shapes.get(shapeTestConfig(), false)

	if !errors.Is(err, forced) {
		t.Fatalf("get error = %v, want the builder's own", err)
	}
	if shape != nil {
		t.Errorf("get returned %v alongside an error", shape)
	}
	if got := shapes.count(); got != 0 {
		t.Errorf("count = %d after a failed build, want 0; the next request would find the failure cached", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*started) != 0 {
		t.Errorf("registration was started for %d shape(s) that were never built", len(*started))
	}
}

// TestShapeServers_Get_ARegistrationThatFailsAtOnce_LeavesNothingBehind is the
// ordering the start hook exists for.
//
// Registration is started by get, after the shape is filed under its key and
// under the same lock, rather than from inside the builder. Started from inside
// the builder, a registration that failed immediately would call forget before
// the shape had been inserted, find nothing to remove, and leave a server with
// no tools cached for the life of the process: every later request for that
// configuration would be answered from the failed gate and nothing would ever
// rebuild it.
//
// The hook forgets the shape on a goroutine, as the real one does: it is called
// with the registry's lock held, so forgetting on the caller's goroutine would
// deadlock rather than test anything.
func TestShapeServers_Get_ARegistrationThatFailsAtOnce_LeavesNothingBehind(t *testing.T) {
	var builds int64
	var shapes *shapeServers
	forgotten := make(chan struct{}, 2)
	shapes = newShapeServers(
		func(*config.ServerConfig, bool) (*serverShape, error) {
			builds++
			return &serverShape{shell: &serverShell{
				server: mcp.NewServer(&mcp.Implementation{Name: "shape", Version: "0"}, nil),
			}}, nil
		},
		func(shape *serverShape) {
			go func() {
				shapes.forget(shape.shell.server)
				forgotten <- struct{}{}
			}()
		},
	)

	if _, err := shapes.get(shapeTestConfig(), false); err != nil {
		t.Fatalf("get: %v", err)
	}
	<-forgotten

	if got := shapes.count(); got != 0 {
		t.Fatalf("count = %d after a registration that failed at once, want 0; "+
			"a server with no tools would answer for that configuration forever", got)
	}

	// The next credential of that configuration builds again rather than
	// finding the broken one.
	if _, err := shapes.get(shapeTestConfig(), false); err != nil {
		t.Fatalf("get after the failure: %v", err)
	}
	<-forgotten
	if builds != 2 {
		t.Errorf("the builder ran %d time(s), want 2: the failed shape was cached rather than rebuilt", builds)
	}
}

// TestShapeServers_ForServerAndForget_FindAShapeByItsServer covers the two
// lookups keyed on the built server rather than on the configuration.
//
// The pool hands its callbacks an entry, and what the entry carries is the
// server; forServer is how the shell that built it, and so the way to mint the
// entry's own state, is found again. forget is the failure path: a registration
// that fails has failed for every credential of the shape, so the shape itself
// has to go or the next credential finds the broken one.
func TestShapeServers_ForServerAndForget_FindAShapeByItsServer(t *testing.T) {
	var builds int64
	var mu sync.Mutex
	shapes, _ := countingShapes(&builds, &mu, nil)

	shape, err := shapes.get(shapeTestConfig(), false)
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	t.Run("the shape that owns a server", func(t *testing.T) {
		if got := shapes.forServer(shape.shell.server); got != shape {
			t.Errorf("forServer = %v, want the shape that built it", got)
		}
	})

	t.Run("a server no shape owns", func(t *testing.T) {
		stranger := mcp.NewServer(&mcp.Implementation{Name: "stranger", Version: "0"}, nil)
		if got := shapes.forServer(stranger); got != nil {
			t.Errorf("forServer(stranger) = %v, want nil", got)
		}
	})

	t.Run("no server at all", func(t *testing.T) {
		if got := shapes.forServer(nil); got != nil {
			t.Errorf("forServer(nil) = %v, want nil", got)
		}
		shapes.forget(nil)
		if got := shapes.count(); got != 1 {
			t.Errorf("forget(nil) dropped %d shape(s)", 1-got)
		}
	})

	t.Run("forgetting makes the next request rebuild", func(t *testing.T) {
		shapes.forget(shape.shell.server)

		if got := shapes.count(); got != 0 {
			t.Fatalf("count = %d after forget, want 0", got)
		}
		rebuilt, rebuildErr := shapes.get(shapeTestConfig(), false)
		if rebuildErr != nil {
			t.Fatalf("get after forget: %v", rebuildErr)
		}
		if rebuilt == shape {
			t.Error("the forgotten shape was handed back; a failed registration would stay poisoned")
		}
		if builds != 2 {
			t.Errorf("the builder ran %d time(s), want 2: once before forget and once after", builds)
		}
	})
}

// TestShapeServers_Forget_DropsOnlyTheShapeThatBuiltTheServer covers forget
// with more than one shape built: the walk over the registry drops the shape
// whose server failed its registration and passes over every other, since a
// failure of one configuration's registration says nothing about another's.
func TestShapeServers_Forget_DropsOnlyTheShapeThatBuiltTheServer(t *testing.T) {
	var builds int64
	var mu sync.Mutex
	shapes, _ := countingShapes(&builds, &mu, nil)

	readOnly := shapeTestConfig()
	readOnly.ReadOnly = true
	failed, err := shapes.get(shapeTestConfig(), false)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	kept, err := shapes.get(readOnly, false)
	if err != nil {
		t.Fatalf("get the read-only shape: %v", err)
	}

	shapes.forget(failed.shell.server)

	if got := shapes.count(); got != 1 {
		t.Fatalf("count = %d after forgetting one of two shapes, want 1", got)
	}
	if got := shapes.forServer(kept.shell.server); got != kept {
		t.Errorf("forServer(kept) = %v, want the shape no failure touched", got)
	}
}

// TestShapeServers_Get_WithoutARegistrationHook_BuildsAndKeepsTheShape covers
// a registry given no hook to start registration with, which is how a test
// that never registers anything builds one: the shape is built and kept as it
// is with a hook, and nothing is called for it.
func TestShapeServers_Get_WithoutARegistrationHook_BuildsAndKeepsTheShape(t *testing.T) {
	var builds int64
	shapes := newShapeServers(func(*config.ServerConfig, bool) (*serverShape, error) {
		builds++
		return &serverShape{shell: &serverShell{
			server: mcp.NewServer(&mcp.Implementation{Name: "shape", Version: "0"}, nil),
		}}, nil
	}, nil)

	first, err := shapes.get(shapeTestConfig(), false)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	second, err := shapes.get(shapeTestConfig(), false)
	if err != nil {
		t.Fatalf("second get: %v", err)
	}
	if first != second || builds != 1 || shapes.count() != 1 {
		t.Errorf("two gets returned %p and %p after %d build(s) with %d shape(s) kept, want one shape built once",
			first, second, builds, shapes.count())
	}
}

// TestShapeServers_Get_ConcurrentCallsForOneShape_BuildOnce pins the lock held
// across the build.
//
// Releasing it around the build instead would let two credentials of one shape
// each build a server, and the loser's would be discarded after its
// registration had already started: a full catalog built and thrown away, with
// the pool entries that were already pointing at it left behind.
//
// Run under -race, where an unsynchronized map would be reported outright.
func TestShapeServers_Get_ConcurrentCallsForOneShape_BuildOnce(t *testing.T) {
	const callers = 32

	var builds int64
	var mu sync.Mutex
	var started []*serverShape
	// arrived counts the callers that have reached get. The build holds until
	// every one of them has, which is what makes the race deterministic: with
	// the lock held across the build they are all queued behind it, so a second
	// builder can only appear if the lock was released around it, and then all
	// thirty-one of them appear. Without the wait the window is a few
	// microseconds wide and the regression showed up in none of the first twenty
	// runs.
	var arrived atomic.Int64
	shapes := newShapeServers(
		func(*config.ServerConfig, bool) (*serverShape, error) {
			mu.Lock()
			builds++
			mu.Unlock()
			// Bounded, because a correct implementation is the case where
			// nobody else can arrive: the other callers are blocked on the
			// registry's lock, which this build holds.
			deadline := time.Now().Add(2 * time.Second)
			for arrived.Load() < callers && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			return &serverShape{shell: &serverShell{
				server: mcp.NewServer(&mcp.Implementation{Name: "shape", Version: "0"}, nil),
			}}, nil
		},
		func(shape *serverShape) {
			mu.Lock()
			started = append(started, shape)
			mu.Unlock()
		},
	)

	results := make([]*serverShape, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range callers {
		wg.Go(func() {
			<-start
			arrived.Add(1)
			results[i], errs[i] = shapes.get(shapeTestConfig(), false)
		})
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d: get: %v", i, err)
		}
	}
	for i, got := range results {
		if got != results[0] {
			t.Fatalf("caller %d got a different server than caller 0; one shape was built twice", i)
		}
	}
	if builds != 1 {
		t.Errorf("the builder ran %d time(s) for %d concurrent callers of one shape, want 1", builds, callers)
	}
	if got := shapes.count(); got != 1 {
		t.Errorf("count = %d, want 1", got)
	}
	mu.Lock()
	registrations := len(started)
	mu.Unlock()
	if registrations != 1 {
		t.Errorf("registration was started %d time(s) for one shape, want 1; "+
			"a second run would build the whole catalog again and throw it away", registrations)
	}
}

// TestShapeConfig_StripsTheInstanceTheShapeDoesNotName covers the configuration
// the shell captures.
//
// The instance is what the shape key leaves out, so leaving it in the config
// would let the first credential of a shape decide which GitLab URL every later
// one's instructions and logs named. Everything else has to survive, since the
// key says those values are the same for every credential of the shape.
func TestShapeConfig_StripsTheInstanceTheShapeDoesNotName(t *testing.T) {
	cfg := shapeTestConfig()
	cfg.ReadOnly = true
	cfg.ExcludeTools = []string{"gitlab_project"}

	shaped := shapeConfig(cfg)

	if shaped.GitLabURL != "" {
		t.Errorf("GitLabURL = %q, want it stripped; it is answered per request by the client", shaped.GitLabURL)
	}
	if cfg.GitLabURL == "" {
		t.Error("the caller's own configuration was modified; the pool entry still needs its instance")
	}
	if !shaped.ReadOnly || shaped.Tier != cfg.Tier || len(shaped.ExcludeTools) != 1 {
		t.Errorf("shapeConfig dropped more than the instance: %+v", shaped)
	}
}

// TestShapeClient_CarriesNoCredential covers what a shape's server is
// registered with.
//
// Registration reads a client only for the instance class, and every handler it
// registers resolves the caller's client from the request context. Building the
// shape with a real credential would leave that credential reachable from a
// server other tenants are served by, which is what the unbound client exists
// to prevent: it refuses every request rather than answering as whoever built
// the shape.
func TestShapeClient_CarriesNoCredential(t *testing.T) {
	tests := map[string]bool{"self-managed": false, "gitlab.com": true}

	for name, dotcom := range tests {
		t.Run(name, func(t *testing.T) {
			client := shapeClient(dotcom)

			if client == nil {
				t.Fatal("shapeClient returned no client; registration needs one for the instance class")
			}
			if client.IsGitLabDotCom() != dotcom {
				t.Errorf("IsGitLabDotCom = %v, want %v; the Orbit group depends on it", client.IsGitLabDotCom(), dotcom)
			}
			// Every request through it fails closed rather than reaching the
			// instance under whichever credential built the shape.
			if _, err := client.Initialize(t.Context()); !errors.Is(err, gitlabclient.ErrUnboundClient) {
				t.Errorf("a request through the shape's client = %v, want %v", err, gitlabclient.ErrUnboundClient)
			}
		})
	}
}

// TestStartShapeRegistration_ASuccessfulBuild_OpensTheGate covers the ordinary
// path: the catalog is built on a goroutine behind the readiness gate, so the
// first caller's handshake does not wait for it, and the gate opens once it is
// there.
func TestStartShapeRegistration_ASuccessfulBuild_OpensTheGate(t *testing.T) {
	client := newMockGitLabClient(t)
	shell, err := newServerShell(t.Context(), client, &config.ServerConfig{
		ToolSurface:       config.ToolSurfaceDynamic,
		CapabilitySurface: config.CapabilitySurfaceMinimal,
	})
	if err != nil {
		t.Fatalf("newServerShell: %v", err)
	}
	shape := &serverShape{shell: shell}

	var failures int64
	var mu sync.Mutex
	startShapeRegistration(t.Context(), shape, func(*mcp.Server) {
		mu.Lock()
		failures++
		mu.Unlock()
	})

	waitForCatalog(t, shell)
	if !shell.gate.isReady() {
		t.Error("the catalog was built and the readiness gate is still shut")
	}
	mu.Lock()
	defer mu.Unlock()
	if failures != 0 {
		t.Errorf("the failure callback ran %d time(s) for a build that succeeded", failures)
	}
}

// TestStartShapeRegistration_AFailedBuild_FailsTheGateAndDropsTheShape covers
// the failure the callback exists for.
//
// This is [TestStartPooledRegistration_AFailedBuild_FailsTheGateAndEvicts] with
// the blast radius the sharing gives it: a catalog that cannot be built has
// failed for every credential of the shape, not for one, so the requests parked
// on the gate are failed, the shape is forgotten, and every pool entry pointing
// at that server is evicted. The next request of that configuration rebuilds
// instead of finding either the broken shape or an entry with no tools.
//
// It also pins the ORDER of those two, which is what issue 672 is about: the
// callback that forgets the shape and evicts its entries must run while the
// gate is still shut. Opening the gate is what releases the parked requests and
// so what puts the refusal on the wire, and a client told to retry retries at
// once; with the eviction still to come on this goroutine, that retry could
// find the poisoned entry cached and be refused again by a server nothing was
// rebuilding.
func TestStartShapeRegistration_AFailedBuild_FailsTheGateAndDropsTheShape(t *testing.T) {
	forced := failDynamicCatalog(t, nil)
	client := newMockGitLabClient(t)
	shell, err := newServerShell(t.Context(), client, &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic})
	if err != nil {
		t.Fatalf("newServerShell: %v", err)
	}
	shape := &serverShape{shell: shell}
	type failureReport struct {
		server     *mcp.Server
		gateOpened bool
	}
	failed := make(chan failureReport, 1)

	startShapeRegistration(t.Context(), shape, func(srv *mcp.Server) {
		failed <- failureReport{server: srv, gateOpened: gateHasOpened(shell.gate)}
	})

	select {
	case report := <-failed:
		if report.server != shell.server {
			t.Error("the failure callback was handed a server other than the shape's own")
		}
		if report.gateOpened {
			t.Error("the gate had already released its waiters when the shape was dropped: " +
				"a request refused in that window can retry before the eviction lands and be " +
				"served the poisoned entry again")
		}
	case <-t.Context().Done():
		t.Fatal("the shape was never reported as failed")
	}
	waitForCatalog(t, shell)
	if cause := shell.gate.failed(); !errors.Is(cause, forced) {
		t.Errorf("gate failure = %v, want the build's own error", cause)
	}
	if shell.gate.isReady() {
		t.Error("the gate opened for a catalog that could not be built")
	}
}

// gateHasOpened reports whether a readiness gate has released its waiters,
// either way.
//
// [readinessGate.isReady] is not that question: it answers false for a gate
// that opened with a failure, which is precisely the case under test here.
func gateHasOpened(gate *readinessGate) bool {
	select {
	case <-gate.ready:
		return true
	default:
		return false
	}
}

// waitForCatalog blocks until a shell's readiness gate settles, either way.
//
// The budget is a registration's rather than waitFor's two seconds: this waits
// on a real dynamic catalog build, which is about 1.5 seconds warm and several
// times that under -race on a cold shared catalog.
func waitForCatalog(t *testing.T, shell *serverShell) {
	t.Helper()
	deadline := time.Now().Add(testCatalogBuildTimeout)
	for time.Now().Before(deadline) {
		if shell.gate.isReady() || shell.gate.failed() != nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the catalog build never finished, and the readiness gate never settled either way")
}

// TestStartShapeRegistration_ForgetsThroughTheRegistry drives the two halves
// wired to each other, the way serveHTTPOn wires them, rather than each in
// isolation: the registry starts the registration, the registration fails, and
// the failure has to leave the registry with nothing for the next credential to
// find.
//
// Assembled the same way round as production for the reason the ordering exists
// at all: the hook is called with the registry's lock held, and the failure it
// reports arrives on a goroutine that takes that lock again.
func TestStartShapeRegistration_ForgetsThroughTheRegistry(t *testing.T) {
	failDynamicCatalog(t, nil)
	client := newMockGitLabClient(t)
	var shapes *shapeServers
	shapes = newShapeServers(
		func(cfg *config.ServerConfig, _ bool) (*serverShape, error) {
			shell, err := newServerShell(t.Context(), client, cfg)
			if err != nil {
				return nil, err
			}
			return &serverShape{shell: shell}, nil
		},
		func(shape *serverShape) {
			startShapeRegistration(t.Context(), shape, shapes.forget)
		},
	)

	cfg := shapeTestConfig()
	cfg.ToolSurface = config.ToolSurfaceDynamic
	if _, err := shapes.get(cfg, false); err != nil {
		t.Fatalf("get: %v", err)
	}

	waitFor(t, func() bool { return shapes.count() == 0 })
	if got := shapes.count(); got != 0 {
		t.Errorf("count = %d after the registration failed, want 0; "+
			"the next credential of that configuration would find the broken shape", got)
	}
}

// TestServerShapeKey_NamesTheFieldsItHashes is a readability guard rather than
// a behavioral one. The key only ever groups credentials, and any arrangement
// of the same values would group them alike; what the names add is that
// whoever reads a key, in a debugger or a failure message, is told which value
// each part is. So every value is held to the name in front of it, with the
// four flags set one at a time, since a key in which two flags agree cannot
// show that they traded places.
func TestServerShapeKey_NamesTheFieldsItHashes(t *testing.T) {
	named := []string{"surface=meta|", "capability=minimal|", "schema=compact|", "tier=premium|", "|build=ee|", "|lang=xx"}
	for _, tc := range []struct {
		name   string
		set    func(*config.ServerConfig)
		dotcom bool
		flags  []string
	}{
		{
			name:  "the tier pinned",
			set:   func(c *config.ServerConfig) { c.TierExplicit = true },
			flags: []string{"tierPinned=true|", "dotcom=false|", "stateless=false|", "personalTokensRefused=false|"},
		},
		{
			name:   "gitlab.com",
			dotcom: true,
			flags:  []string{"tierPinned=false|", "dotcom=true|", "stateless=false|", "personalTokensRefused=false|"},
		},
		{
			name:  "stateless",
			set:   func(c *config.ServerConfig) { c.Stateless = true },
			flags: []string{"tierPinned=false|", "dotcom=false|", "stateless=true|", "personalTokensRefused=false|"},
		},
		{
			name:  "personal access tokens refused",
			set:   func(c *config.ServerConfig) { c.PersonalTokensRefused = true },
			flags: []string{"tierPinned=false|", "dotcom=false|", "stateless=false|", "personalTokensRefused=true|"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := shapeTestConfig()
			cfg.ToolSurface = config.ToolSurfaceMeta
			cfg.CapabilitySurface = config.CapabilitySurfaceMinimal
			cfg.MetaParamSchema = "compact"
			cfg.Tier = edition.Premium
			cfg.TierExplicit = false
			cfg.Build = edition.BuildEnterprise
			cfg.Language = "xx"
			if tc.set != nil {
				tc.set(cfg)
			}
			key := serverShapeKey(cfg, tc.dotcom)
			for _, part := range append(slices.Clone(named), tc.flags...) {
				if !strings.Contains(key, part) {
					t.Errorf("the shape key %q does not carry %q", key, part)
				}
			}
		})
	}
}

// TestShapeServers_Get_TheBuildLogNamesTheShapeItBuilt verifies the one line
// an operator reads about a new shape reports each setting under its own name.
//
// It is how a deployment that builds more servers than expected is diagnosed,
// and two of its settings are the safety posture: a line reporting read-only
// for a server that is in fact only in safe mode, or the reverse, points the
// operator at the wrong setting. The flags are set one at a time and the
// surfaces to values no other field holds, so a value filed under a neighbour's
// name reads wrong.
func TestShapeServers_Get_TheBuildLogNamesTheShapeItBuilt(t *testing.T) {
	logged := captureLogAttrs(t)
	var builds int64
	shapes, _ := countingShapes(&builds, &sync.Mutex{}, nil)

	// sequential: the second build is the registry's second shape.
	for _, tc := range []struct {
		name               string
		readOnly, safeMode bool
		wantShapes         int64
	}{
		{name: "read-only", readOnly: true, wantShapes: 1},
		{name: "safe mode", safeMode: true, wantShapes: 2},
	} {
		cfg := shapeTestConfig()
		cfg.ToolSurface = config.ToolSurfaceMeta
		cfg.CapabilitySurface = config.CapabilitySurfaceMinimal
		cfg.Tier = edition.Premium
		cfg.ReadOnly, cfg.SafeMode = tc.readOnly, tc.safeMode
		if _, err := shapes.get(cfg, false); err != nil {
			t.Fatalf("%s: get: %v", tc.name, err)
		}
		attrs, ok := logged("built the MCP server for a configuration shape")
		if !ok {
			t.Fatalf("%s: the build was not logged", tc.name)
		}
		for attr, want := range map[string]any{
			"shapes":             tc.wantShapes,
			"tool_surface":       config.ToolSurfaceMeta,
			"capability_surface": config.CapabilitySurfaceMinimal,
			"tier":               edition.Premium.String(),
			"read_only":          tc.readOnly,
			"safe_mode":          tc.safeMode,
		} {
			t.Run(tc.name+" "+attr, func(t *testing.T) {
				if got := attrs[attr].Any(); got != want {
					t.Errorf("%s = %v, want %v", attr, got, want)
				}
			})
		}
	}
}

// shapedPoolGitLab is a GitLab that answers everything a shaped pool asks of it:
// the credential probe and identity lookup that build an entry, the version
// endpoint, and one project a subscription can watch.
func shapedPoolGitLab(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":42,"username":"testuser"}`))
	})
	mux.HandleFunc("GET /api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"17.0.0","revision":"test"}`))
	})
	mux.HandleFunc("GET /api/v4/projects/42", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":42,"name":"proj","path_with_namespace":"g/p","web_url":"https://example.invalid/g/p"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// newTestShapedServerPool is [newShapedServerPool] for a test: the catalog
// registration an entry starts runs on a goroutine the pool's close does not
// wait for, so the test waits for it before it ends
// ([settleShapeRegistrations]). The caller still closes the pool.
func newTestShapedServerPool(t *testing.T, ctx context.Context, cfg *config.Config, extra ...serverpool.Option) (poolBinding, *serverpool.ServerPool) {
	t.Helper()
	t.Cleanup(func() { settleShapeRegistrations(t) })
	return newShapedServerPool(ctx, cfg, extra...)
}

// TestAdoptPooledEntry_AShapeAlreadyForgotten_RefusesTheEntry covers the answer
// the pool's insert callback gives for an entry built on a shape whose
// registration has since failed.
//
// That entry was inserted after the eviction which followed the failure had
// already scanned the pool, so nothing else will ever look at it: the registry
// is the only witness left, and refusing is what takes the entry back out
// before the request that built it is answered. Keeping it would cache a server
// whose readiness gate has failed, and every later request for that credential
// would be refused from it until an idle timeout or a revalidation happened to
// drop it (issue 672).
//
// The kept answer is driven by the wiring tests below, which assert that a
// pooled entry has its per-credential state filed.
func TestAdoptPooledEntry_AShapeAlreadyForgotten_RefusesTheEntry(t *testing.T) {
	gitlab := shapedPoolGitLab(t)
	_, pool := newTestShapedServerPool(t, t.Context(), &config.Config{
		GitLabURL:         gitlab,
		Tier:              edition.Free,
		TierExplicit:      true,
		IgnoreScopes:      true,
		ToolSurface:       config.ToolSurfaceDynamic,
		CapabilitySurface: config.CapabilitySurfaceFull,
	})
	t.Cleanup(pool.Close)

	entry, err := pool.GetOrCreateEntry("glpat-orphaned", gitlab, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry: %v", err)
	}

	// A registry that has never heard of this entry's server is what the real
	// one looks like the moment after a failed registration forgot the shape.
	forgotten := newShapeServers(func(*config.ServerConfig, bool) (*serverShape, error) {
		return nil, errors.New("this registry builds nothing")
	}, nil)
	credentials := &credentialStates{}

	if adoptPooledEntry(t.Context(), forgotten, credentials, entry) {
		t.Error("an entry whose configuration shape is gone was admitted to the pool; " +
			"every request for that credential would be answered from its failed readiness gate")
	}
	if credentials.get(entry.Owner()) != nil {
		t.Error("per-credential state was filed for an entry the pool is being told to drop")
	}
}

// TestAdoptPooledEntry_AShapeAlreadyForgotten_NamesTheCredentialByItsHandle
// covers the line that refusal writes: it pairs with the pool's own line about
// dropping the entry, so it names the credential by the handle every pool line
// about the entry carries, and the export drops the handle (issue 1780).
func TestAdoptPooledEntry_AShapeAlreadyForgotten_NamesTheCredentialByItsHandle(t *testing.T) {
	stderr, recorder := captureBothLogLegs(t)
	gitlab := shapedPoolGitLab(t)
	_, pool := newTestShapedServerPool(t, t.Context(), &config.Config{
		GitLabURL:         gitlab,
		Tier:              edition.Free,
		TierExplicit:      true,
		IgnoreScopes:      true,
		ToolSurface:       config.ToolSurfaceDynamic,
		CapabilitySurface: config.CapabilitySurfaceFull,
	})
	t.Cleanup(pool.Close)
	const token = "glpat-orphaned-named"
	entry, err := pool.GetOrCreateEntry(token, gitlab, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry: %v", err)
	}
	forgotten := newShapeServers(func(*config.ServerConfig, bool) (*serverShape, error) {
		return nil, errors.New("this registry builds nothing")
	}, nil)

	if adoptPooledEntry(t.Context(), forgotten, &credentialStates{}, entry) {
		t.Fatal("an entry whose configuration shape is gone was admitted to the pool")
	}
	assertTheHandleStaysOnStderr(t, stderr, recorder,
		"dropping a pooled credential whose configuration shape failed to register", serverpool.CredentialHash(token))
}

// TestNewShapedServerPool_EvictingAnEntry_EndsWhatThatCredentialOwned drives the
// pool and the shape registry wired to each other, which is the only place the
// teardown of a pooled credential exists.
//
// Each half of that teardown looks covered from a distance and is not: the tests
// that appear to exercise it call sessions.forgetOwner and credentials.remove
// themselves, so deleting either call from the wiring left the whole cmd/server
// suite green. What an evicted credential must leave behind is nothing: no
// session the gate would still accept, no watchers polling GitLab for a token
// the pool no longer holds, and no listen stream held open with nobody to fill
// it.
func TestNewShapedServerPool_EvictingAnEntry_EndsWhatThatCredentialOwned(t *testing.T) {
	gitlab := shapedPoolGitLab(t)
	binding, pool := newTestShapedServerPool(t, t.Context(), &config.Config{
		GitLabURL:         gitlab,
		Tier:              edition.Free,
		TierExplicit:      true,
		IgnoreScopes:      true,
		ToolSurface:       config.ToolSurfaceDynamic,
		CapabilitySurface: config.CapabilitySurfaceFull,
	})
	t.Cleanup(pool.Close)

	entry, err := pool.GetOrCreateEntry("glpat-evicted", gitlab, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry: %v", err)
	}
	state := binding.credentials.get(entry.Owner())
	if state == nil {
		t.Fatal("the pool's insert callback filed no state for the entry it built")
	}

	// A session, a watcher and an open listen stream: the three things the
	// entry owns that outlive the request that created them.
	session, _ := connectedSessions(t)
	binding.sessions.record(session, entry.Owner())
	if got := binding.sessions.ownerOf(session); got != entry.Owner() {
		t.Fatalf("ownerOf = %q before the eviction, want the entry's owner", got)
	}
	const uri = "gitlab://project/42"
	if subErr := state.subs.manager.Subscribe(t.Context(), session, uri); subErr != nil {
		t.Fatalf("Subscribe: %v", subErr)
	}
	streamCtx, cancelStream := context.WithCancel(t.Context())
	t.Cleanup(cancelStream)
	stream, release := state.streams.arm([]string{uri}, entry.Owner(), nil, cancelStream)
	t.Cleanup(release)

	// The entry is in use while it holds those, which is what keeps the idle
	// sweep off a client that subscribed and then waited.
	if !binding.credentials.inUse(entry) {
		t.Error("an entry with a watcher and an open stream was reported idle; the sweep would evict it")
	}

	pool.EvictServer(entry.Server())

	if got := binding.sessions.ownerOf(session); got != "" {
		t.Errorf("ownerOf = %q after the eviction, want none: the gate would go on accepting that session", got)
	}
	if binding.credentials.get(entry.Owner()) != nil {
		t.Error("the evicted entry's state is still filed; it keeps a GitLab client and a watcher set reachable")
	}
	waitFor(t, func() bool { return state.subs.manager.Len() == 0 && streamCtx.Err() != nil })
	if got := state.subs.manager.Len(); got != 0 {
		t.Errorf("watchers = %d after the eviction, want 0; they poll GitLab for a credential the pool dropped", got)
	}
	if streamCtx.Err() == nil {
		t.Error("the evicted credential's listen stream was left open, so its client is neither served nor told")
	}
	if binding.credentials.inUse(entry) {
		t.Error("an entry the pool no longer holds is still reported in use")
	}

	// The reason traveled with the ending, which is what tells this client
	// apart from one whose credential GitLab refused. EvictServer is the
	// failed-rebuild path, so what its subscribers should do is reconnect and
	// subscribe again with the same credential.
	end := stream.end.Load()
	if end == nil {
		t.Fatal("the stream was ended with no reason, so its client cannot tell a rebuild from a revoked token")
	}
	if end.reason != endCredentialReset {
		t.Errorf("reason = %q, want %q", end.reason, endCredentialReset)
	}
}

// attrCapturingHandler records the attributes of every log record by message,
// so a test can read back a value the code under test only ever logs.
type attrCapturingHandler struct {
	mu      *sync.Mutex
	records map[string]map[string]slog.Value
}

func (h attrCapturingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h attrCapturingHandler) Handle(_ context.Context, record slog.Record) error {
	attrs := make(map[string]slog.Value)
	record.Attrs(func(attr slog.Attr) bool {
		attrs[attr.Key] = attr.Value
		return true
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records[record.Message] = attrs
	return nil
}

func (h attrCapturingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h attrCapturingHandler) WithGroup(string) slog.Handler { return h }

// captureLogAttrs installs an attrCapturingHandler as the default logger for
// the test and returns the lookup of the attributes logged with a message.
func captureLogAttrs(t *testing.T) func(message string) (map[string]slog.Value, bool) {
	t.Helper()
	handler := attrCapturingHandler{mu: &sync.Mutex{}, records: make(map[string]map[string]slog.Value)}
	previous := slog.Default()
	slog.SetDefault(slog.New(handler))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return func(message string) (map[string]slog.Value, bool) {
		handler.mu.Lock()
		defer handler.mu.Unlock()
		attrs, ok := handler.records[message]
		return attrs, ok
	}
}

// TestNewShapedServerPool_HandsThePoolItsIdleTimeoutAndRevalidationIntervalApart
// verifies each of the two pool durations reaches the knob it was named for.
//
// Both are durations, handed over one line apart, and no other test separates
// them: a pool given the revalidation interval as its idle timeout keeps an
// abandoned credential for fifteen minutes instead of an hour, or for an hour
// instead of the operator's two minutes, and one given the idle timeout as its
// revalidation interval asks GitLab about every credential on the wrong
// schedule. What the sweeps announce when they start is the one reading of
// either value the pool offers, so the two are configured to different numbers
// and each announcement is held to its own.
func TestNewShapedServerPool_HandsThePoolItsIdleTimeoutAndRevalidationIntervalApart(t *testing.T) {
	const idle, revalidate = 7 * time.Minute, 13 * time.Minute
	logged := captureLogAttrs(t)
	_, pool := newTestShapedServerPool(t, t.Context(), &config.Config{
		GitLabURL:          "https://gitlab.example.com",
		Tier:               edition.Free,
		TierExplicit:       true,
		IgnoreScopes:       true,
		ToolSurface:        config.ToolSurfaceDynamic,
		CapabilitySurface:  config.CapabilitySurfaceFull,
		PoolIdleTimeout:    idle,
		RevalidateInterval: revalidate,
	})
	t.Cleanup(pool.Close)

	sweeps, stopSweeps := context.WithCancel(t.Context())
	pool.StartIdleEviction(sweeps)
	pool.StartRevalidation(sweeps)
	stopSweeps()

	for _, tc := range []struct {
		message, attr string
		want          time.Duration
	}{
		{"server pool: starting idle eviction", "idle_timeout", idle},
		{"server pool: starting token revalidation", "interval", revalidate},
	} {
		t.Run(tc.attr, func(t *testing.T) {
			attrs, ok := logged(tc.message)
			if !ok {
				t.Fatalf("the pool never logged %q, so its setting cannot be read back", tc.message)
			}
			if got := attrs[tc.attr]; got.Kind() != slog.KindDuration || got.Duration() != tc.want {
				t.Errorf("%s = %v, want %v", tc.attr, got, tc.want)
			}
		})
	}
}

// TestNewShapedServerPool_TeachesTheSubscribeMethodStatefulHTTPServes verifies
// the servers a pool builds know they are reached over HTTP.
//
// The pool is the only place an HTTP server is told its transport, and the
// answer decides what its instructions teach a model about watching resources:
// stateful HTTP refuses every revision from 2026-07-28, so it must name the
// legacy method alone, where stdio names both. A pool that called its servers
// pipes would send every model on a stateful deployment to subscriptions/listen,
// the one method that transport cannot serve, and would file every span and
// measurement under the wrong network.transport as well.
func TestNewShapedServerPool_TeachesTheSubscribeMethodStatefulHTTPServes(t *testing.T) {
	gitlab := shapedPoolGitLab(t)
	_, pool := newTestShapedServerPool(t, t.Context(), &config.Config{
		GitLabURL:         gitlab,
		Tier:              edition.Free,
		TierExplicit:      true,
		IgnoreScopes:      true,
		ToolSurface:       config.ToolSurfaceDynamic,
		CapabilitySurface: config.CapabilitySurfaceFull,
		Stateless:         false,
	})
	t.Cleanup(pool.Close)

	entry, err := pool.GetOrCreateEntry("glpat-stateful", gitlab, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry: %v", err)
	}
	instructions := newInMemorySession(t, entry.Server()).InitializeResult().Instructions

	if !strings.Contains(instructions, "via MCP resources/subscribe;") {
		t.Errorf("the instructions do not teach the legacy method alone:\n%s", instructions)
	}
	if strings.Contains(instructions, "subscriptions/listen") {
		t.Errorf("the instructions teach subscriptions/listen, which stateful HTTP cannot serve:\n%s", instructions)
	}
}

// TestNewShapedServerPool_TheSessionTableFollowsTheTransport verifies the table
// of session owners is told whether the deployment is sessionless.
//
// It decides two things about a session-era resources/subscribe. On the
// sessionless transport that request is refused before it subscribes
// anything, so recording its session costs a map entry and a parked goroutine
// for a fact nothing reads; on a stateful one it is honored, and a session not
// recorded has every notification for it dropped by the delivery filter. The
// same flag decides whether an eviction terminates such a session, which on
// the sessionless transport would race the response being written.
func TestNewShapedServerPool_TheSessionTableFollowsTheTransport(t *testing.T) {
	for _, stateless := range []bool{false, true} {
		t.Run(fmt.Sprintf("stateless=%t", stateless), func(t *testing.T) {
			binding, pool := newTestShapedServerPool(t, t.Context(), &config.Config{
				GitLabURL:         "https://gitlab.example.com",
				Tier:              edition.Free,
				TierExplicit:      true,
				IgnoreScopes:      true,
				ToolSurface:       config.ToolSurfaceDynamic,
				CapabilitySurface: config.CapabilitySurfaceFull,
				Stateless:         stateless,
			})
			t.Cleanup(pool.Close)
			session, _ := connectedSessions(t)

			if got := binding.sessions.worthRecording(session, methodResourcesSubscribe); got == stateless {
				t.Errorf("a legacy subscribe's session is recorded = %t on a deployment with stateless = %t", got, stateless)
			}
		})
	}
}

// TestNewShapedServerPool_SizePressure_TakesAnIdleEntryBeforeABusyOne verifies
// the pool is told which credentials are holding work it cannot see.
//
// A credential holding an open listen stream refreshes nothing in the pool, so
// by recency alone it is the oldest entry and the first taken under size
// pressure, whatever its subscriber is still waiting on. The pool asks this
// server which entries are busy, and an idle one must go first.
func TestNewShapedServerPool_SizePressure_TakesAnIdleEntryBeforeABusyOne(t *testing.T) {
	gitlab := shapedPoolGitLab(t)
	binding, pool := newTestShapedServerPool(t, t.Context(), &config.Config{
		GitLabURL:         gitlab,
		Tier:              edition.Free,
		TierExplicit:      true,
		IgnoreScopes:      true,
		ToolSurface:       config.ToolSurfaceDynamic,
		CapabilitySurface: config.CapabilitySurfaceFull,
		MaxHTTPClients:    2,
	})
	t.Cleanup(pool.Close)

	busy, err := pool.GetOrCreateEntry("glpat-busy", gitlab, nil)
	if err != nil {
		t.Fatalf("the busy credential: %v", err)
	}
	state := binding.credentials.get(busy.Owner())
	if state == nil {
		t.Fatal("the pool's insert callback filed no state for the busy credential")
	}
	streamCtx, cancelStream := context.WithCancel(t.Context())
	t.Cleanup(cancelStream)
	_, release := state.streams.arm([]string{"gitlab://project/42"}, busy.Owner(), nil, cancelStream)
	t.Cleanup(release)
	// The open stream as the pool sees it: one slot held on the credential's
	// listen counter, which is what makes the entry busy.
	if !state.listen.acquire(0) {
		t.Fatal("could not take a listen slot for the busy credential")
	}
	t.Cleanup(state.listen.release)

	idle, err := pool.GetOrCreateEntry("glpat-idle", gitlab, nil)
	if err != nil {
		t.Fatalf("the idle credential: %v", err)
	}
	if _, err = pool.GetOrCreateEntry("glpat-arriving", gitlab, nil); err != nil {
		t.Fatalf("the arriving credential: %v", err)
	}

	waitFor(t, func() bool { return binding.credentials.get(idle.Owner()) == nil })
	if binding.credentials.get(busy.Owner()) == nil {
		t.Error("size pressure took the credential holding an open stream while an idle one was pooled")
	}
	if streamCtx.Err() != nil {
		t.Error("the busy credential's listen stream was ended by an eviction that should have taken the idle one")
	}
}

// TestNewShapedServerPool_AfterShutdownBuildsNothing verifies entry
// construction is bounded by the server's lifetime rather than the request's.
//
// An entry is shared, so one client leaving must not abort a build others wait
// on, and that is why the request's context is not used; but shutdown must stop
// it, or a credential arriving during the drain registers a whole catalog for
// a process that is exiting.
func TestNewShapedServerPool_AfterShutdownBuildsNothing(t *testing.T) {
	gitlab := shapedPoolGitLab(t)
	lifetime, shutDown := context.WithCancel(t.Context())
	_, pool := newTestShapedServerPool(t, lifetime, &config.Config{
		GitLabURL:         gitlab,
		Tier:              edition.Free,
		TierExplicit:      true,
		IgnoreScopes:      true,
		ToolSurface:       config.ToolSurfaceDynamic,
		CapabilitySurface: config.CapabilitySurfaceFull,
	})
	t.Cleanup(pool.Close)
	shutDown()

	if entry, err := pool.GetOrCreateEntry("glpat-late", gitlab, nil); err == nil {
		t.Errorf("an entry was built after the server's lifetime ended: %v", entry)
	}
}

// TestNewShapedServerPool_SizePressure_TellsTheSubscriberItsEntryWasEvicted is
// the ending [issue 561](https://github.com/jmrplens/gitlab-mcp-server/issues/561)
// is about, driven through the wiring that produces it.
//
// A pool of one is always all busy once its single entry holds a subscription,
// so the arriving credential takes it: that is the bounded fallback, and it
// stays. What changes here is that the client is told which ending it was.
// Before the cause was threaded, this credential and one GitLab had just
// revoked received the same bare result, and a client acting on it retried a
// token that will be refused every time.
//
// It also pins the half that must never change: the arriving credential is
// admitted. A refusal in its place would convert churn into a first-come
// lockout whose incumbency is free to hold, which is why the issue forbids it.
func TestNewShapedServerPool_SizePressure_TellsTheSubscriberItsEntryWasEvicted(t *testing.T) {
	gitlab := shapedPoolGitLab(t)
	binding, pool := newTestShapedServerPool(t, t.Context(), &config.Config{
		GitLabURL:         gitlab,
		Tier:              edition.Free,
		TierExplicit:      true,
		IgnoreScopes:      true,
		ToolSurface:       config.ToolSurfaceDynamic,
		CapabilitySurface: config.CapabilitySurfaceFull,
		MaxHTTPClients:    1,
	})
	t.Cleanup(pool.Close)

	subscribed, err := pool.GetOrCreateEntry("glpat-subscribed", gitlab, nil)
	if err != nil {
		t.Fatalf("the subscribed credential: %v", err)
	}
	state := binding.credentials.get(subscribed.Owner())
	if state == nil {
		t.Fatal("the pool's insert callback filed no state for the entry it built")
	}
	streamCtx, cancelStream := context.WithCancel(t.Context())
	t.Cleanup(cancelStream)
	stream, release := state.streams.arm([]string{"gitlab://project/42"}, subscribed.Owner(), nil, cancelStream)
	t.Cleanup(release)

	arriving, err := pool.GetOrCreateEntry("glpat-arriving", gitlab, nil)
	if err != nil {
		t.Fatalf("the arriving credential was refused: %v; a refusal is the remedy the issue rules out", err)
	}
	if arriving.Owner() == subscribed.Owner() {
		t.Fatal("the arriving credential reused the incumbent's entry, so nothing was evicted")
	}

	waitFor(t, func() bool { return stream.end.Load() != nil && streamCtx.Err() != nil })
	if streamCtx.Err() == nil {
		t.Error("the evicted subscriber's listen stream was left open, so it is served nothing and told nothing")
	}
	end := stream.end.Load()
	if end == nil {
		t.Fatal("the evicted subscriber was given no reason, so it cannot tell capacity from a revoked token")
	}
	if end.reason != endCredentialEvicted {
		t.Errorf("reason = %q, want %q", end.reason, endCredentialEvicted)
	}
	if end.detail == "" {
		t.Error("the ending carries no advice for a client that does not know the reason word")
	}
}

// provisionalTierGitLab stands in for a self-managed instance whose license
// read fails with a 502 until resolve is called, after which it answers an
// Ultimate license: an entry built before is served Free provisionally (issue
// 1782), and its re-detection afterwards resolves Ultimate. Every other read
// answers as a non-admin's does.
func provisionalTierGitLab(t *testing.T) (gitlabURL string, resolve func()) {
	t.Helper()
	var resolved atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":42,"username":"testuser"}`))
	})
	mux.HandleFunc("GET /api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"19.6.0-ee","enterprise":true}`))
	})
	mux.HandleFunc("GET /api/v4/license", func(w http.ResponseWriter, _ *http.Request) {
		if !resolved.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"plan":"ultimate"}`))
	})
	mux.HandleFunc("GET /api/v4/namespaces", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, func() { resolved.Store(true) }
}

// provisionalTierServer mounts the handler chain a legacy deployment mounts
// over the shaped pool, on the meta surface, where the Ultimate catalog lists
// tools the Free one does not, against an instance whose tier the first build
// cannot finish reading, with the re-detection's wait shortened so a test can
// reach it. The sweep is the test's to start.
func provisionalTierServer(t *testing.T, gitlab string, stateless bool) (*httptest.Server, poolBinding, *serverpool.ServerPool) {
	t.Helper()
	cfg := &config.Config{
		GitLabURL: gitlab, Tier: edition.Free, IgnoreScopes: true, DisableRetries: true, Stateless: stateless,
		ToolSurface: config.ToolSurfaceMeta, CapabilitySurface: config.CapabilitySurfaceFull,
		MaxHTTPClients: config.DefaultMaxHTTPClients, SessionTimeout: config.DefaultSessionTimeout,
	}
	binding, pool := newTestShapedServerPool(t, t.Context(), cfg, serverpool.WithTierRetry(20*time.Millisecond))
	t.Cleanup(pool.Close)
	mux := http.NewServeMux()
	registerLegacyMCPHandlers(t.Context(), cfg, pool, binding, mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, binding, pool
}

// tierMoveBudget is how long a test waits for the re-detection to move a
// credential to the Ultimate shape: a sweep tick, the license read and the
// factory building the full meta catalog for that shape, which took up to two
// seconds under the race detector on a loaded runner, the whole of waitFor's
// budget. A wait that succeeds returns as soon as the move lands.
const tierMoveBudget = 30 * time.Second

// ultimateOnlyTool is a meta tool only the Ultimate catalog lists.
const ultimateOnlyTool = `"name":"gitlab_vulnerability"`

// TestNewShapedServerPool_AProvisionalTierThatResolves_MovesTheCredentialToTheUltimateShape
// is issue 1782 through the wiring a deployment runs: an entry built while the
// license read failed is served the Free catalog, provisionally; once GitLab
// answers, the pool's re-detection moves the credential to the Ultimate shape
// with no restart and no --tier, the listen stream open on the provisional
// entry ends with credential_reset, so its client reconnects, and the next
// tools/list lists the Ultimate catalog.
func TestNewShapedServerPool_AProvisionalTierThatResolves_MovesTheCredentialToTheUltimateShape(t *testing.T) {
	const token = "glpat-provisional"
	gitlab, resolve := provisionalTierGitLab(t)
	srv, binding, pool := provisionalTierServer(t, gitlab, true)
	toolsList := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

	status, _, listed := postHeld(t, srv, token, toolsList, legacyHeader("2025-11-25"))
	if status != http.StatusOK || strings.Contains(listed, ultimateOnlyTool) {
		t.Fatalf("tools/list on the provisional entry = %d, Ultimate tool listed %t; want 200 and the Free catalog",
			status, strings.Contains(listed, ultimateOnlyTool))
	}
	provisional, err := pool.GetOrCreateEntry(token, gitlab, nil)
	if err != nil || provisional.Config().Tier != edition.Free {
		t.Fatalf("the credential's entry = %v, %v; want the Free one its first request built", provisional, err)
	}
	state := binding.credentials.get(provisional.Owner())
	if state == nil {
		t.Fatal("the pool's insert callback filed no state for the provisional entry")
	}
	streamCtx, cancelStream := context.WithCancel(t.Context())
	t.Cleanup(cancelStream)
	stream, release := state.streams.arm([]string{"gitlab://project/42"}, provisional.Owner(), nil, cancelStream)
	t.Cleanup(release)

	resolve()
	sweep, stopSweep := context.WithCancel(t.Context())
	defer stopSweep()
	pool.StartTierRedetection(sweep)

	waitForWithin(t, tierMoveBudget, func() bool { return stream.end.Load() != nil && streamCtx.Err() != nil })
	end := stream.end.Load()
	if end == nil || end.reason != endCredentialReset {
		t.Fatalf("the provisional entry's listen ended with %+v, want %q", end, endCredentialReset)
	}
	if binding.credentials.get(provisional.Owner()) != nil {
		t.Error("the provisional entry's state is still filed after its replacement")
	}

	status, _, listed = postHeld(t, srv, token, toolsList, legacyHeader("2025-11-25"))
	if status != http.StatusOK || !strings.Contains(listed, ultimateOnlyTool) {
		t.Errorf("tools/list after the re-detection = %d, Ultimate tool listed %t; want 200 and the Ultimate catalog",
			status, strings.Contains(listed, ultimateOnlyTool))
	}
}

// TestNewShapedServerPool_AProvisionalTierThatResolves_AsksAStatefulSessionToStartOver
// covers the stateful half of the same replacement: the session opened on the
// provisional entry belongs to its owner, which the replacement forgets, so its
// next request is answered with ADM-007's 404 and the client initializes again,
// on the Ultimate shape.
//
// Not parallel: it takes slots of the process's session counts.
func TestNewShapedServerPool_AProvisionalTierThatResolves_AsksAStatefulSessionToStartOver(t *testing.T) {
	// The credential deleteSession presents, so the new session can be ended
	// as its client would end it.
	const token = gateTestToken
	settleProcessSlots(t)
	gitlab, resolve := provisionalTierGitLab(t)
	srv, _, pool := provisionalTierServer(t, gitlab, false)

	status, header, got := postHeld(t, srv, token, initializeBody(1), legacyHeader("2025-11-25"))
	session := header.Get(mcpSessionIDHeader)
	if status != http.StatusOK || session == "" {
		t.Fatalf("initialize on the provisional entry = %d with session %q: %s", status, session, got)
	}

	resolve()
	sweep, stopSweep := context.WithCancel(t.Context())
	defer stopSweep()
	pool.StartTierRedetection(sweep)
	waitForWithin(t, tierMoveBudget, func() bool { return pool.Stats().TierResolvedEvictions == 1 })

	stale := legacyHeader("2025-11-25")
	stale.Set(mcpSessionIDHeader, session)
	status, _, got = postHeld(t, srv, token, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, stale)
	if status != http.StatusNotFound {
		t.Fatalf("the provisional entry's session = %d after the replacement: %s; want the 404 that asks for a new session", status, got)
	}
	if refusal := decodeJSONRPCError(t, got, "2"); refusal.Error.Message != wantSessionRefusal {
		t.Errorf("message = %q, want %q", refusal.Error.Message, wantSessionRefusal)
	}

	status, header, got = postHeld(t, srv, token, initializeBody(3), legacyHeader("2025-11-25"))
	renewed := header.Get(mcpSessionIDHeader)
	if status != http.StatusOK || renewed == "" || renewed == session {
		t.Fatalf("initialize after the 404 = %d with session %q: %s; want a new session", status, renewed, got)
	}
	if code := deleteSession(t, srv, renewed); code != http.StatusNoContent {
		t.Errorf("DELETE of the new session = %d, want 204", code)
	}
}
