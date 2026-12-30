// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// shared_catalog.go builds each catalog once per configuration and hands every
// server a copy bound to its own client.
//
// The HTTP pool used to build one MCP server per credential, and until this file
// existed each of them built its own catalog: the same thousand actions, the
// same schemas, the same search documents, once per token. Measured at a
// hundred pooled credentials, that was 130 MiB per credential on the dynamic
// surface, of which every byte but the handler closures was the same as the
// next credential's. Nothing in a catalog depends on the credential except the
// handlers, and those are rebuilt for each client in a fraction of the time
// the catalog takes.
//
// The key is everything that shapes the surface other than the credential:
// the tier, the build at the Free tier (a Community Edition instance is not
// offered what only an Enterprise Edition build has), the instance class
// (GitLab.com and a self-managed instance carry different Orbit actions), whether
// the maintenance group is included, and, for the filtered surfaces, the
// operator's exclusions, the scopes of the token that can change the catalog,
// read-only mode, whether the token carries read_api without api, and safe
// mode.
//
// None of the caches here evicts, and neither do the three that key on a
// catalog pointer (the dynamic registry shape, the tool manifest snapshot and
// the call identifier), so the key space has to be bounded by configuration
// rather than by a caller. Every component above is either a deployment
// setting or one of a handful of values GitLab can answer, and the scope
// component is canonicalized by [catalogRelevantScopes] for that reason: a
// caller can mint personal access tokens with arbitrary scope subsets, and
// keying on the raw list would let each of those pin a catalog, a registry
// shape and a manifest snapshot for the life of the process.
//
// Eviction is not the answer and must not be added to [sharedCatalogs]: the
// three caches above name a catalog by its address, so recycling one would
// serve the previous catalog's shape, manifest and identifier under it.

package tools

import (
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
)

// sharedCatalogEntry is one cached catalog, built by the first caller for
// its key while every concurrent caller for the same key waits.
type sharedCatalogEntry struct {
	once     sync.Once
	catalog  *actioncatalog.Catalog
	withheld WithheldActions
	err      error
}

// sharedCatalogs holds the catalogs built so far, by key.
var sharedCatalogs sync.Map // string -> *sharedCatalogEntry

// Test seams. Neither call can fail from any input the server takes: the
// action specs are compiled in and validated by their own tests, and the
// filter adds groups the base catalog already validated. The branches that
// report their failure exist for the day one of those facts changes, and
// would otherwise never run.
var (
	sharedBaseCatalog   = SharedBaseCatalog          // test seam
	filterSharedCatalog = FilterActionCatalog        // test seam
	scopeFilterCatalog  = FilterScopeFilteredCatalog // test seam
)

// ShareCatalog returns the catalog cached under key, building it with build
// on the first call and marking the result shared (see
// [actioncatalog.Catalog.MarkShared]). Concurrent callers for one key wait
// for the one build; callers for different keys build in parallel. A failed
// build is not cached, so the next caller tries again and reports the same
// error rather than a stale one.
//
// The returned catalog is the shared, unbound copy: its handlers refuse every
// call. Bind it with [actioncatalog.Catalog.BindTo] before registering
// anything from it.
func ShareCatalog(key string, build func() (*actioncatalog.Catalog, WithheldActions, error)) (*actioncatalog.Catalog, WithheldActions, error) {
	loaded, _ := sharedCatalogs.LoadOrStore(key, &sharedCatalogEntry{})
	entry, _ := loaded.(*sharedCatalogEntry)
	entry.once.Do(func() {
		entry.catalog, entry.withheld, entry.err = build()
		if entry.err != nil {
			sharedCatalogs.CompareAndDelete(key, loaded)
			return
		}
		entry.catalog.MarkShared()
	})
	return entry.catalog, entry.withheld, entry.err
}

// unboundClients are the two clients the shared catalogs are built with: one
// per instance class, since that is the only thing an ActionSpecs function
// reads off the client while building. Neither carries a credential.
var (
	unboundClientsOnce sync.Once
	unboundDotCom      *gitlabclient.Client
	unboundSelfManaged *gitlabclient.Client
)

// UnboundClient returns the credential-less client a shared catalog is built
// with, for the instance class dotcom selects. See
// [gitlabclient.NewUnboundClient] for why the shared copy must not be built
// with a real one.
func UnboundClient(dotcom bool) *gitlabclient.Client {
	unboundClientsOnce.Do(func() {
		unboundDotCom = gitlabclient.NewUnboundClient("https://" + gitlabclient.GitLabDotComHost)
		unboundSelfManaged = gitlabclient.NewUnboundClient("https://gitlab.invalid")
	})
	if dotcom {
		return unboundDotCom
	}
	return unboundSelfManaged
}

// BaseCatalogKey names the unfiltered catalog a configuration starts from:
// the tier, the instance class, the build where it changes what is served
// ([edition.Build.Serving]) and whether the maintenance group is in. A
// Community Edition instance and one whose build nobody read are served the
// same actions and are kept apart all the same, since the record of what was
// withheld is cached beside the catalog and the two are told different things.
func BaseCatalogKey(tier edition.Tier, build edition.Build, dotcom, includeMCP bool) string {
	return "tier=" + tier.String() + "|build=" + build.Serving(tier, dotcom).String() + "|dotcom=" + strconv.FormatBool(dotcom) + "|mcp=" + strconv.FormatBool(includeMCP)
}

// CatalogFilterKey names the narrowing [FilterActionCatalog] applies from a
// server configuration, so two servers narrowed the same way share one
// filtered catalog.
//
// The scope component is not the token's scope list but the part of it the
// filter can act on, canonicalized by [catalogRelevantScopes]: sorted, because
// GitLab lists a token's scopes in no order this cares about, deduplicated,
// and reduced to the scopes [MetaToolScopes] requires, because those are the
// only ones that change the result. Everything else a token carries would add
// keys to a cache that never evicts, at the choosing of whoever minted the
// token. A nil list is still told apart from an empty one, because the scope
// filter treats the two differently: nil means detection was unavailable. A
// fine-grained token's list is keyed as nil, the reading the filter gives it
// (see [scopeCatalogKey]), so it shares the catalog of a classic token whose
// scopes are unknown and never that of a token with no scope.
//
// The three flags are printed as true or false because this is a map key and
// not a card. A cache key is compared and never read, so the glyph a reader
// would want here would only make two configurations that differ collide less
// legibly.
//
// The credential's kind is one bit, as the read_api narrowing is: an OAuth
// access token is served a catalog without what GitLab refuses to it on every
// way (issue 1238), so a deployment serving OAuth tokens and personal access
// tokens alike holds at most two catalogs per narrowing, and only in OAuth
// mode, the one place the kind is learned.
//
//gitlab:allow-raw cfg.ReadOnly: a cache key component, compared and never read
//gitlab:allow-raw cfg.ReadAPIOnly: a cache key component, compared and never read
//gitlab:allow-raw cfg.OAuthCredential: a cache key component, compared and never read
//gitlab:allow-raw cfg.SafeMode: a cache key component, compared and never read
func CatalogFilterKey(cfg *config.ServerConfig) string {
	return fmt.Sprintf("exclude=%s|%s|readonly=%t|readAPIOnly=%t|oauth=%t|safe=%t",
		strings.Join(cfg.ExcludeTools, ","),
		scopeCatalogKey(cfg.TokenScopes),
		cfg.ReadOnly, cfg.ReadAPIOnly, cfg.OAuthCredential, cfg.SafeMode)
}

// scopeCatalogKey names the part of a token's scopes that changes a catalog:
// the components [catalogRelevantScopes] keeps, plus whether the list was known
// at all, since the scope filter treats a nil list (detection unavailable) as
// "remove nothing" and an empty one as "remove everything scoped".
//
// It is one function because two keys need the same component and they must
// stay the same component: the individual surface and the two filtered surfaces
// now apply the same scope filter, so a key that canonicalized differently
// would let one of them cache a catalog under a name the other cannot reach.
//
// The list is read through [gitlabclient.CatalogScopes] first, as
// [FilterScopeFilteredCatalog] reads it, so a fine-grained token is keyed as a
// token whose scopes are unknown (scopesKnown=false). Read literally, its
// single scope granular would canonicalize to no required scope with the list
// known, the key of an empty list, while the filter removes nothing for it and
// every admin_mode group for the empty one.
//
//gitlab:allow-raw tokenScopes != nil: a cache key component, compared and never read
func scopeCatalogKey(tokenScopes []string) string {
	tokenScopes = gitlabclient.CatalogScopes(tokenScopes)
	return fmt.Sprintf("scopes=%s|scopesKnown=%t",
		strings.Join(catalogRelevantScopes(tokenScopes), ","),
		tokenScopes != nil)
}

// SharedBaseCatalog returns the shared, unbound catalog for a tier, build and
// instance class, building it on first use with [UnboundClient]. Callers
// that want a catalog to register from want [BuildActionCatalog], which binds
// this one; this is for the assemblers that filter it before binding.
func SharedBaseCatalog(dotcom bool, opts ActionCatalogOptions) (*actioncatalog.Catalog, error) {
	tier := opts.effectiveTier()
	key := "base|" + BaseCatalogKey(tier, opts.Build, dotcom, opts.IncludeMCP)
	catalog, _, err := ShareCatalog(key, func() (*actioncatalog.Catalog, WithheldActions, error) {
		built, buildErr := buildActionCatalog(UnboundClient(dotcom), ActionCatalogOptions{Tier: tier, Build: opts.Build, IncludeMCP: opts.IncludeMCP})
		return built, WithheldActions{}, buildErr
	})
	return catalog, err
}

// SharedMetaCatalog returns the catalog the meta surface registers for cfg,
// narrowed by [FilterActionCatalog] and bound to client, together with what
// the narrowing withheld. One filtered catalog is built per distinct
// narrowing and shared by every server that needs it.
//
// What the licensing tier removed is recorded beside it, as the dynamic
// catalog records it (issue 956), so a meta call naming one is answered with
// the tier it needs rather than as a value outside its tool's action enum
// (issue 1282). It depends on nothing the key does not already name: the
// tier, build and instance class, the exclusions, read-only mode and the scopes
// [TierWithheld] reads.
func SharedMetaCatalog(client *gitlabclient.Client, cfg *config.ServerConfig) (*actioncatalog.Catalog, WithheldActions, error) {
	dotcom := client.IsGitLabDotCom()
	key := "meta|" + BaseCatalogKey(cfg.Tier, cfg.Build, dotcom, true) + "|" + CatalogFilterKey(cfg)
	catalog, withheld, err := ShareCatalog(key, func() (*actioncatalog.Catalog, WithheldActions, error) {
		base, baseErr := sharedBaseCatalog(dotcom, ActionCatalogOptions{Tier: cfg.Tier, Build: cfg.Build, IncludeMCP: true})
		if baseErr != nil {
			return nil, WithheldActions{}, fmt.Errorf("build meta action catalog: %w", baseErr)
		}
		filtered, filteredWithheld, filterErr := filterSharedCatalog(base, cfg)
		if filterErr != nil {
			return nil, WithheldActions{}, fmt.Errorf("filter meta action catalog: %w", filterErr)
		}
		byTier, tierErr := TierWithheld(dotcom, cfg)
		if tierErr != nil {
			return nil, WithheldActions{}, fmt.Errorf("record what the tier withheld from the meta catalog: %w", tierErr)
		}
		filteredWithheld.ByTier = byTier
		return filtered, filteredWithheld, nil
	})
	if err != nil {
		return nil, WithheldActions{}, err
	}
	return catalog.BindTo(client), withheld, nil
}

// SharedIndividualCatalog returns the catalog the individual surface registers
// for cfg, with the operator's exclusions and the credential's scopes applied
// and bound to client, and the canonical IDs those exclusions removed. The
// exclusions are applied to the catalog rather than to registered names, for
// the reason [registerConfiguredToolSurface] gives: only the catalog can map
// all three spellings an operator writes.
//
// The scope filter is applied here for a related but distinct reason. Its keys
// are meta-tool group names, and this surface registers one tool per action, so
// nothing it names is ever a registered tool name here: filtering registered
// names after registration, which is what this surface used to be given, could
// only ever remove nothing, and every admin tool stayed listed for a token with
// no admin_mode. The calls were refused by GitLab with a 403, so the defect was
// in what the listing claimed rather than in what the server allowed, which is
// the worse half to leave: a model reads tools/list to decide what is possible,
// and concluded the capability was there.
//
// The reach of a credential carrying read_api and not api is applied here
// too, after the group scopes, for the same reason: the individual surface's
// read-only pass after registration reads each tool's annotation, which is the
// operator's rule, while what read_api reaches is decided per action from what
// it sends (ADR-0026), which only the catalog carries.
//
// Only the withheld-by-exclusion IDs are returned, and deliberately: they
// narrow the resource and prompt surfaces, because an action the operator
// removed must not stay readable through a second request path. A scope-removed
// action needs no such treatment, since the credential that cannot call it
// cannot read it either, and the two filtered surfaces make the same split.
//
// What GitLab refuses to an OAuth access token on every way is left out for a
// credential known to be one, beside the scopes, as the other two surfaces
// leave it out (issue 1238): a tool it could never run is not listed.
//
//gitlab:allow-raw cfg.ReadAPIOnly: a cache key component, compared and never read
//gitlab:allow-raw cfg.OAuthCredential: a cache key component, compared and never read
func SharedIndividualCatalog(client *gitlabclient.Client, cfg *config.ServerConfig) (*actioncatalog.Catalog, []string, error) {
	dotcom := client.IsGitLabDotCom()
	key := "individual|" + BaseCatalogKey(cfg.Tier, cfg.Build, dotcom, true) +
		"|exclude=" + strings.Join(cfg.ExcludeTools, ",") + "|" + scopeCatalogKey(cfg.TokenScopes) +
		"|readAPIOnly=" + strconv.FormatBool(cfg.ReadAPIOnly) + "|oauth=" + strconv.FormatBool(cfg.OAuthCredential)
	catalog, withheld, err := ShareCatalog(key, func() (*actioncatalog.Catalog, WithheldActions, error) {
		base, baseErr := sharedBaseCatalog(dotcom, ActionCatalogOptions{Tier: cfg.Tier, Build: cfg.Build, IncludeMCP: true})
		if baseErr != nil {
			return nil, WithheldActions{}, fmt.Errorf("build individual action catalog: %w", baseErr)
		}
		// Resolved before the exclusion is applied, since afterwards the
		// catalog can no longer map the operator's entries to anything.
		excluded := base.ExcludedActionIDs(cfg.ExcludeTools)
		// Same order as [FilterActionCatalog]: the operator's decision first,
		// then the credential's, so a tool the operator removed is never
		// reported as withheld by a scope it also happens to lack.
		scoped, scopeErr := scopeFilterCatalog(ExcludeFromCatalog(base, cfg.ExcludeTools), cfg.TokenScopes)
		if scopeErr != nil {
			return nil, WithheldActions{}, fmt.Errorf("filter individual action catalog: %w", scopeErr)
		}
		if cfg.ReadAPIOnly {
			scoped = scoped.FilterReachableWith(finegrained.ClassicReadAPI)
		}
		// What either narrowing removed is not recorded, so their order
		// decides nothing here.
		scoped, _ = narrowForCredentialKind(scoped, cfg, WithheldActions{})
		return scoped, WithheldActions{ExcludedByName: excluded}, nil
	})
	if err != nil {
		return nil, nil, err
	}
	return catalog.BindTo(client), withheld.ExcludedByName, nil
}
