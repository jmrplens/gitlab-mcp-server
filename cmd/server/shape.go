// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/mcpotel"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/serverpool"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/telemetry"
	gitlabtools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
)

// serverShapeKey names the configuration a server is built for.
//
// Two credentials whose configurations produce the same key are served by the
// same [mcp.Server], because everything that server holds is decided by these
// values: the catalog and its schemas, the tool surface projected from it, the
// resource and prompt registrations, the instructions, the manifest snapshot,
// and the capabilities in the handshake.
//
// # What is in it, and why
//
//   - The tool surface, the capability surface and the meta parameter-schema
//     mode: each of the three decides which tools exist and what shape they are
//     listed in.
//   - The tier, and whether it was pinned or detected: the tier prunes input and
//     output schemas per field, so it changes the catalog itself.
//   - Whether the instance is GitLab.com: it decides which of the actions
//     gated on the instance class the catalog holds, the GitLab.com-only ones
//     (most of gitlab_orbit, the group credentials inventory) or the
//     self-managed-only ones (the Orbit administrator writes, issue 2083).
//   - Read-only, the narrowing a token carrying read_api and not api causes,
//     safe mode, the excluded tools, the token scopes and whether the OAuth
//     verifier knows the credential to be an OAuth access token: these are the
//     narrowing [gitlabtools.FilterActionCatalog] applies, and two credentials
//     narrowed differently are served different catalogs. The last is one
//     bit, as the read_api narrowing is: GitLab refuses such a token what acts
//     on the calling token itself whatever its scopes (issue 1238).
//   - The language the texts a person reads are rendered in, which the shell
//     installs. It is set per process, so every shape of one deployment
//     carries the same and it splits nothing in practice; it is the effective
//     one ([config.EffectiveLanguage]), so a snapshot built by hand with no
//     language shares the shape of English.
//   - Whether the deployment's door refuses every personal access token
//     ([config.ServerConfig] PersonalTokensRefused, an OAuth deployment that
//     pins its applications), which words the answer the server holds for an
//     action GitLab serves only such a token. It is the deployment's too, so
//     it splits nothing in practice either.
//
// # What is deliberately not in it
//
// The instance URL. Two instances of the same tier are served the same catalog,
// and what differs between them is the client, which is per credential
// regardless. Putting the URL in would build one full server per instance for
// no gain, and a deployment publishing several instances is exactly the one
// that most wants the sharing.
//
// Nor is anything about the credential itself but that bit of its kind. The
// token, the user, the instance the token belongs to: none of them changes
// what is registered, and a key that depended on any of them would be a key
// per credential, which is what this replaces.
func serverShapeKey(cfg *config.ServerConfig, dotcom bool) string {
	toolSurface := config.EffectiveToolSurface(cfg.ToolSurface)
	capabilitySurface := config.EffectiveCapabilitySurface(cfg.CapabilitySurface)
	return fmt.Sprintf("surface=%s|capability=%s|schema=%s|tier=%s|build=%s|tierPinned=%t|dotcom=%t|%s|stateless=%t|personalTokensRefused=%t|lang=%s",
		toolSurface,
		capabilitySurface,
		cfg.MetaParamSchema,
		cfg.Tier.String(),
		cfg.Build.String(),
		cfg.TierExplicit,
		dotcom,
		gitlabtools.CatalogFilterKey(cfg),
		cfg.Stateless,
		cfg.PersonalTokensRefused,
		config.EffectiveLanguage(cfg.Language),
	)
}

// shapeServers holds one built server per configuration shape.
//
// A shape is built at most once, by whichever credential arrives first, and
// every credential after it finds the built one. Registration runs on a
// goroutine behind that server's readiness gate exactly as it did per
// credential, so the first caller does not wait for it either; the difference
// is that every later credential of the same shape now finds a server whose
// catalog is already built, which used to be the whole cost of a pool entry.
type shapeServers struct {
	mu     sync.Mutex
	shapes map[string]*serverShape
	// build makes a shape, and exists as a field so tests can substitute one.
	build func(cfg *config.ServerConfig, dotcom bool) (*serverShape, error)
	// start is what makes a built shape usable: it registers the catalog, on a
	// goroutine, behind the readiness gate.
	//
	// It is separate from build, and called only once the shape is reachable by
	// key, because registration can fail and a failure has to remove the shape.
	// Started from inside build, a fast failure would look for a shape that had
	// not been inserted yet, find nothing, and leave a server with no tools
	// cached for the life of the process.
	start func(*serverShape)
}

// serverShape is one built server and the shell that knows how to mint a
// credential's state on it.
type serverShape struct {
	key   string
	shell *serverShell
}

func newShapeServers(
	build func(cfg *config.ServerConfig, dotcom bool) (*serverShape, error),
	start func(*serverShape),
) *shapeServers {
	return &shapeServers{shapes: make(map[string]*serverShape), build: build, start: start}
}

// get returns the shape serving cfg, building it on first use.
//
// The lock is held across the build. That is deliberate and cheap: the build is
// [newServerShell], which touches no network and takes microseconds, while the
// registration it schedules runs on a goroutine outside the lock. Releasing the
// lock around the build instead would let two credentials of one shape each
// build a server, and the loser's would be discarded after its registration had
// already started.
func (s *shapeServers) get(cfg *config.ServerConfig, dotcom bool) (*serverShape, error) {
	key := serverShapeKey(cfg, dotcom)

	s.mu.Lock()
	defer s.mu.Unlock()
	if shape, ok := s.shapes[key]; ok {
		return shape, nil
	}
	shape, err := s.build(cfg, dotcom)
	if err != nil {
		return nil, err
	}
	shape.key = key
	s.shapes[key] = shape
	if s.start != nil {
		// After the insertion and under the same lock, so a registration that
		// fails immediately still finds the shape it has to remove. It only
		// launches a goroutine, so holding the lock across it costs nothing.
		s.start(shape)
	}
	slog.Info("built the MCP server for a configuration shape",
		"shapes", len(s.shapes),
		"tool_surface", config.EffectiveToolSurface(cfg.ToolSurface),
		"capability_surface", config.EffectiveCapabilitySurface(cfg.CapabilitySurface),
		"tier", cfg.Tier.String(),
		"read_only", cfg.ReadOnly,
		"read_api_only", cfg.ReadAPIOnly,
		"safe_mode", cfg.SafeMode,
	)
	return shape, nil
}

// forServer returns the shape that owns a server, or nil when none does.
//
// The pool hands its callbacks an entry, and what the entry carries is the
// server; this is how the shell that built it, and so the way to mint the
// entry's own state, is found again.
func (s *shapeServers) forServer(server *mcp.Server) *serverShape {
	if server == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, shape := range s.shapes {
		if shape.shell.server == server {
			return shape
		}
	}
	return nil
}

// forget drops a shape whose registration failed, so the next credential of
// that configuration builds it again instead of finding the broken one.
func (s *shapeServers) forget(server *mcp.Server) {
	if server == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, shape := range s.shapes {
		if shape.shell.server == server {
			delete(s.shapes, key)
		}
	}
}

// count reports how many shapes have been built.
func (s *shapeServers) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.shapes)
}

// shapeConfig returns the configuration a shape's server is built from: the
// entry's own, with the instance stripped.
//
// The instance is what the shape key leaves out, so leaving it in the config
// the shell captures would let the first credential of a shape decide which
// GitLab URL every later one's instructions and logs named. It is answered per
// request by the client instead.
func shapeConfig(cfg *config.ServerConfig) *config.ServerConfig {
	shaped := *cfg
	shaped.GitLabURL = ""
	return &shaped
}

// shapeClient is the client a shape's server is registered with: the
// credential-less one for the instance class the shape names.
//
// Registration reads a client only for the instance class, and every handler it
// registers resolves the caller's client from the request context. Building the
// shape with a real credential would leave that credential reachable from a
// server other tenants are served by, which is exactly what
// [gitlabclient.NewUnboundClient] exists to prevent.
func shapeClient(dotcom bool) *gitlabclient.Client {
	return gitlabtools.UnboundClient(dotcom)
}

// newShapedServerPool builds the credential pool of an HTTP deployment and the
// shape registry that serves it, wired to each other.
//
// The two are declared together because each needs the other. The pool's
// factory asks the registry for the server of a credential's configuration
// shape, and the registry's failure path asks the pool to drop every entry
// pointing at a server whose catalog could not be built. The returned
// [poolBinding] is what the authentication gate needs to stamp a request with
// the credential it authenticated as.
//
// extra are options applied after the deployment's own, which only the tests
// pass: the pool knobs no operator reaches, such as how soon a provisional
// tier is asked again ([serverpool.WithTierRetry]), are set this way, against
// the same wiring the server runs.
//
// The caller closes the pool.
func newShapedServerPool(ctx context.Context, cfg *config.Config, extra ...serverpool.Option) (poolBinding, *serverpool.ServerPool) {
	// sessions records which pooled credential each MCP session belongs to, so
	// the gate can refuse a session presented with a different credential and
	// so a resource-updated notification reaches only its own subscriber. It
	// replaces the per-server session tag, which a shared server cannot mint.
	sessions := newSessionOwners(cfg.Stateless)
	// credentials holds the per-credential half of every shared server: the
	// client, the rate-limit bucket, the watchers, the listen ceiling.
	credentials := &credentialStates{}
	// One server per configuration shape, shared by every credential that
	// hashes to it. Declared before the pool so the factory can reach it.
	var shapes *shapeServers
	// Declared before the factory so the factory's background registration can
	// evict the entries it belongs to. The factory only reads it from a
	// goroutine it starts while serving a request, which is necessarily after
	// New has returned and assigned it.
	var pool *serverpool.ServerPool
	shapes = newShapeServers(func(serverCfg *config.ServerConfig, dotcom bool) (*serverShape, error) {
		// No server-initiated keepalive on any HTTP entry, stateful included.
		// The SDK's keepalive is a JSON-RPC ping request, and it closes the
		// session the first time one goes unanswered, so a client that is
		// simply between requests, or one whose transport does not carry
		// server-initiated messages to it, loses its session at the 30-second
		// mark for being idle. Liveness on this transport is the SSE
		// keep-alive comment (see sseAwareWriter), which puts bytes on the
		// wire without asking the client for anything.
		//
		// The shell rather than the whole server, and registration on a
		// goroutine behind the readiness gate. Building the catalog was the
		// entire cost of a pool entry, measured at 1.8s on the dynamic surface
		// and 3.0s on individual against a shell too fast to time, and it used
		// to be paid on the first request of every credential rather than once
		// per process the way stdio pays it. It is now paid once per
		// configuration shape, and answering the handshake from the shell keeps
		// even that off the path the first client waits on.
		//
		// The client is the credential-less one for the instance class: the
		// registration reads a client only for that, and every handler it
		// registers resolves the caller's own from the request context.
		shell, err := newServerShell(ctx, shapeClient(dotcom), shapeConfig(serverCfg),
			withSharedCredentials(credentials, sessions),
			withKeepAlive(0), withTransport(mcpotel.TransportTCP))
		if err != nil {
			return nil, err
		}
		return &serverShape{shell: shell}, nil
	}, func(shape *serverShape) {
		// Registration is started by the registry, once the shape is reachable
		// by key, rather than from the pool's post-insert hook: the shape is not
		// a pool entry and nothing about its lifetime depends on the insertion
		// of one. A failure drops the shape and every entry already pointing at
		// it; entries built later find no shape and rebuild.
		startShapeRegistration(ctx, shape, func(srv *mcp.Server) {
			shapes.forget(srv)
			pool.EvictServer(srv)
		})
	})
	pool = serverpool.New(cfg, func(client *gitlabclient.Client, serverCfg *config.ServerConfig) (*mcp.Server, error) {
		shape, err := shapes.get(serverCfg, client.IsGitLabDotCom())
		if err != nil {
			return nil, err
		}
		return shape.shell.server, nil
	}, append([]serverpool.Option{
		serverpool.WithMaxSize(cfg.MaxHTTPClients),
		serverpool.WithOnInsert(func(entry *serverpool.Entry) bool {
			return adoptPooledEntry(ctx, shapes, credentials, entry)
		}),
		// The per-credential state must not outlive the pool entry it belongs
		// to. Without this it grew past --max-http-clients on credential churn,
		// and every stale key kept a GitLab client and a set of watchers
		// reachable. Forgetting the sessions with it is what stops an evicted
		// credential's session ID from being accepted by the entry that
		// replaced it.
		//
		// remove is also what tells this credential's clients that it is over:
		// it stops the watchers, ends the listen streams they are holding open
		// and terminates the sessions that were holding nothing but a
		// session-era resources/subscribe, so an eviction is an ending they are
		// told about rather than a stream that goes quiet. See
		// [credentialState.close].
		//
		// The sessions are forgotten first, and what that forgetting took away
		// is handed to remove. Forgetting is the half that has to happen here,
		// under the pool's write lock, so the gate stops accepting the ID at
		// once; telling the client is the half that must not, so it goes on
		// remove's goroutine with the list it can no longer look up.
		//
		// The cause travels with it. This callback is the only place the pool's
		// reason for dropping an entry is known, and without it every ending
		// looked the same to the client: a credential GitLab had revoked was
		// told to reconnect and try the same token again.
		serverpool.WithOnEvict(func(entry *serverpool.Entry, cause serverpool.EvictionCause) {
			credentials.remove(entry.Owner(), sessions.forgetOwner(entry.Owner()), watchEndForCause(cause))
		}),
		// An entry whose only activity is an open subscription is not idle.
		// Its watcher polls GitLab directly and its listen stream is one
		// request the client never repeats, so neither refreshes the pool
		// entry, and --pool-idle-timeout used to evict such a client for
		// waiting. Size pressure and a revoked credential still evict it, and
		// the callback above is what tells it.
		serverpool.WithInUse(credentials.inUse),
		serverpool.WithRevalidateInterval(cfg.RevalidateInterval),
		serverpool.WithIdleTimeout(cfg.PoolIdleTimeout),
		// Entry construction is bounded by the server's lifetime rather than
		// by the request that triggered it: an entry is shared, so one client
		// disconnecting must not abort a build others are waiting on, and
		// shutdown must stop it.
		serverpool.WithBaseContext(func() context.Context { return ctx }),
	}, extra...)...)

	return poolBinding{credentials: credentials, sessions: sessions}, pool
}

// adoptPooledEntry builds the per-credential state of an entry the pool has
// just cached, and reports whether the pool may keep it.
//
// It runs under the pool's write lock, so it does no work beyond that state:
// the shape the entry belongs to is already built, and its registration is
// already running.
//
// The entry is refused when the registry no longer knows its server. That means
// the shape's registration failed and forgot it between this entry's build and
// its insertion, so the eviction that followed the failure ran while this entry
// was not yet in the map and could not have seen it. The ordering is reachable
// whenever registration fails quickly, because the factory hands the server
// back before the pool files the entry, and without this the poisoned entry
// stays cached: every later request for that credential is answered from a
// failed readiness gate, and nothing rebuilds until an idle timeout or a
// revalidation happens to drop it.
//
// Checking the registry rather than the gate is what makes it exhaustive: the
// failure path forgets the shape before it evicts, so an entry inserted before
// the forget is found by that eviction and one inserted after it is found here.
//
// Refusing rather than evicting on a goroutine is the other half of the
// ordering [startShapeRegistration] states: the pool undoes the insertion under
// the lock it is already holding, so the entry is gone before the request that
// built it has been answered. The goroutine this replaces made the removal a
// race against that request's own refusal, and a client that retried on being
// told to retry could find the poisoned entry still cached and be refused again
// with nothing rebuilding (issue 672).
func adoptPooledEntry(
	ctx context.Context,
	shapes *shapeServers,
	credentials *credentialStates,
	entry *serverpool.Entry,
) bool {
	shape := shapes.forServer(entry.Server())
	if shape == nil {
		slog.WarnContext(ctx, "dropping a pooled credential whose configuration shape failed to register",
			telemetry.LogFieldCredentialHash, entry.CredentialHash())
		return false
	}
	credentials.add(shape.shell.newCredentialState(entry))
	return true
}

// startShapeRegistration builds the catalog for a freshly built shape, on a
// goroutine, behind that server's readiness gate.
//
// Registration used to be started from the pool's post-insert hook, once per
// credential. Sharing changes the failure path more than the success one: a
// registration that fails has failed for every credential of the shape, so the
// pool drops all of them and the shape itself is forgotten.
//
// # The failure is cleaned up before it is reported
//
// onFailure runs BEFORE the gate is failed, and the order is the contract
// rather than a detail. Failing the gate is what releases the requests parked
// behind it and what every later request observes, so it is the moment the
// refusal reaches a client; a client told "retry it" retries, and the retry
// must not find the shape or its entries still cached, or it is refused again
// by the same dead server and nothing rebuilds. Doing it the other way round
// left that window open for however long the scheduler took to run the rest of
// this goroutine, which is what TestServeHTTP_APooledCatalogThatCannotBeBuilt_IsEvicted
// caught on a loaded runner (issue 672).
//
// It costs the parked requests nothing worth measuring and holds no lock across
// any response: forgetting the shape and evicting the entries each take their
// own lock and release it, and the gate opens afterwards.
//
// # It is counted while it runs
//
// Nothing waits for the goroutine: a request refused before the gate can leave
// it running after the server that started it has shut down, which costs a
// process nothing, since the registration finishes on its own. A test binary
// is the one place that outliving matters, because the next test may replace
// a catalog hook this registration is about to read, or the default logger it
// is about to write to, so the goroutine is counted in
// [shapeRegistrationsRunning] from before it starts until it has finished.
func startShapeRegistration(ctx context.Context, shape *serverShape, onFailure func(*mcp.Server)) {
	shell := shape.shell
	shapeRegistrationsRunning.Add(1)
	go func() {
		defer shapeRegistrationsRunning.Add(-1)
		if registerErr := shell.register(ctx); registerErr != nil {
			slog.ErrorContext(ctx, "the tool catalog could not be built for a configuration shape",
				"error", registerErr)
			onFailure(shell.server)
			shell.gate.markFailed(registerErr)
			return
		}
		shell.gate.markReady()
	}()
}

// shapeRegistrationsRunning counts the registrations [startShapeRegistration]
// has started that have not finished. The server never reads it. A test that
// starts a server waits for it to reach zero before it ends, so its
// registration cannot log through the default logger a later test installs,
// and one that replaces a catalog hook waits first, so no registration reads
// the hook while it is being replaced. It is an atomic rather than a scan of
// the goroutine list because the race detector orders the registration's reads
// before the replacement only through a synchronizing operation, which a load
// of the count that observes the registration's final decrement is.
var shapeRegistrationsRunning atomic.Int64
