// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dynamiccatalog

import (
	"fmt"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	gitlabtools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	dynamictools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamic"
)

// Build builds the executable catalog for low-token dynamic mode. Filters run
// before standalone tools are added so configured exclusions, token scopes,
// and read-only mode cannot leave hidden catalog actions behind, and safe-mode
// previews are applied last, over the complete catalog, so the standalone
// actions are previewed like every other write. The bookkeeping returned
// beside it is what RegisterCatalogFindExecuteTools needs through
// WithWithheldActions and WithTierWithheld, so a withheld action is reported
// with its cause rather than as unknown, the actions the licensing tier
// removed included (issue 956).
//
// The ordering of safe mode is the one thing here that is not a straight move
// out of cmd/server. There the previews were applied inside the filter, before
// the standalone actions joined, and the dynamic execute tool is exempt from
// the per-tool safe-mode wrapping the individual surface gets; so in safe mode
// the standalone writes, the interactive creation flows among them, kept their
// real handlers. Read-only mode and the narrowing of a credential carrying
// read_api and not api are applied to the standalone actions after they join,
// by the same function the filter applies them with, so what they withhold is
// in the bookkeeping too.
//
// The catalog is assembled once per distinct configuration and shared (see
// [gitlabtools.ShareCatalog]); what is returned is that catalog bound to
// client. The standalone actions are built with the unbound client the shared
// copy is built with, and bound with everything else.
func Build(client *gitlabclient.Client, cfg *config.ServerConfig) (*actioncatalog.Catalog, gitlabtools.WithheldActions, error) {
	dotcom := client.IsGitLabDotCom()
	key := "dynamic|" + gitlabtools.BaseCatalogKey(cfg.Tier, cfg.Build, dotcom, true) + "|" + gitlabtools.CatalogFilterKey(cfg)
	catalog, withheld, err := gitlabtools.ShareCatalog(key, func() (*actioncatalog.Catalog, gitlabtools.WithheldActions, error) {
		return build(gitlabtools.UnboundClient(dotcom), dotcom, cfg)
	})
	if err != nil {
		return nil, gitlabtools.WithheldActions{}, err
	}
	return catalog.BindTo(client), withheld, nil
}

// Test seams. None of these can fail from any input the server takes: the
// specs are compiled in, the filter adds groups the base already validated,
// and the standalone specs are fixed. The branches reporting their failure
// exist for the day that changes, and would otherwise never run.
var (
	sharedBaseCatalog    = gitlabtools.SharedBaseCatalog                 // test seam
	filterActionCatalog  = gitlabtools.FilterActionCatalog               // test seam
	addStandaloneCatalog = dynamictools.AddStandaloneCatalog             // test seam
	safeModePreviews     = (*actioncatalog.Catalog).WithSafeModePreviews // test seam
	tierWithheld         = gitlabtools.TierWithheld                      // test seam
)

// build assembles the dynamic catalog for cfg from the shared base catalog,
// with the standalone actions bound to client.
func build(client *gitlabclient.Client, dotcom bool, cfg *config.ServerConfig) (*actioncatalog.Catalog, gitlabtools.WithheldActions, error) {
	catalog, err := sharedBaseCatalog(dotcom, gitlabtools.ActionCatalogOptions{
		Tier:       cfg.Tier,
		Build:      cfg.Build,
		IncludeMCP: true,
	})
	if err != nil {
		return nil, gitlabtools.WithheldActions{}, fmt.Errorf("build action catalog: %w", err)
	}
	filterCfg := *cfg
	filterCfg.SafeMode = false
	filtered, withheld, filterErr := filterActionCatalog(catalog, &filterCfg)
	if filterErr != nil {
		return nil, gitlabtools.WithheldActions{}, fmt.Errorf("filter dynamic action catalog: %w", filterErr)
	}
	// What the tier removed, recorded beside what the filter withheld so a
	// call for one is answered with the tier it needs (issue 956). It is
	// read here rather than in the filter because the tier removed it before
	// the catalog the filter is handed was built, and only this surface's
	// registry answers a call for an action no tool names. The whole
	// configuration goes with it, so each entry also says what would still
	// withhold its action once the tier served it: read-only mode for a write,
	// or the scopes the credential lacks.
	byTier, tierErr := tierWithheld(dotcom, cfg)
	if tierErr != nil {
		return nil, gitlabtools.WithheldActions{}, fmt.Errorf("record what the tier withheld: %w", tierErr)
	}
	withheld.ByTier = byTier
	withStandalone, standaloneErr := addStandaloneCatalog(filtered, client, dynamictools.StandaloneOptions{
		ExcludeTools: cfg.ExcludeTools,
		Specs:        gitlabtools.StandaloneSurfaceToolSpecsFor(client, cfg.Tier, cfg.Build),
	})
	if standaloneErr != nil {
		return nil, gitlabtools.WithheldActions{}, fmt.Errorf("add standalone dynamic actions: %w", standaloneErr)
	}
	// Read-only mode and the read_api narrowing again, over the standalone
	// actions now joined, so a guided flow either withholds is answered with
	// its cause like any other action rather than as unknown. The actions the
	// filter above already narrowed are kept as they were.
	withStandalone, withheld = gitlabtools.NarrowForReading(withStandalone, cfg, withheld)
	// Validated here and again after the safe-mode rewrite, because
	// buildActionCatalog validates only what it built: the standalone and
	// interactive groups join afterwards, and the rewrite replaces the
	// handler and the binder of every mutating action. Both are the kind of
	// step that can leave an action bound to the credential-less client the
	// shared copy is built with, which would refuse every call for every
	// credential of the configuration.
	if validateErr := withStandalone.Validate(); validateErr != nil {
		return nil, gitlabtools.WithheldActions{}, fmt.Errorf("validate dynamic action catalog: %w", validateErr)
	}
	if cfg.SafeMode {
		withStandalone = safeModePreviews(withStandalone)
		if validateErr := withStandalone.Validate(); validateErr != nil {
			return nil, gitlabtools.WithheldActions{}, fmt.Errorf("validate safe-mode dynamic action catalog: %w", validateErr)
		}
	}
	return withStandalone, withheld, nil
}
