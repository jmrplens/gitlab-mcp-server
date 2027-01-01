// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dynamic

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/surfaces"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// StandaloneOptions controls which standalone tools are added to the canonical
// dynamic action catalog.
//
// It carries the operator's exclusions and nothing about read-only mode or a
// token's scope. Both are applied to the standalone actions after they join
// the catalog, by tools.NarrowForReading (internal/tools/dynamiccatalog), which
// files what it removes as withheld; a read-only switch here removed the
// guided flows before that bookkeeping could see them, so the dynamic surface
// answered one as unknown rather than as withheld.
type StandaloneOptions struct {
	ExcludeTools []string
	// Specs are the standalone tools as the instance of a session is served
	// them (tools.StandaloneSurfaceToolSpecsFor). Left out, every one is added
	// as it is declared, with the fields of every tier and build, which is
	// what a reader of the whole catalog wants.
	Specs []actioncatalog.SurfaceToolSpec
}

// AddStandaloneRoutes adds non-meta standalone tools to the canonical dynamic
// action catalog so dynamic mode can still execute them through
// gitlab_execute_action without increasing the visible tool count.
func AddStandaloneRoutes(routes map[string]toolutil.ActionMap, client *gitlabclient.Client, opts StandaloneOptions) (map[string]toolutil.ActionMap, error) {
	catalog, err := AddStandaloneCatalog(actioncatalog.FromActionMaps(routes), client, opts)
	if err != nil {
		return nil, err
	}
	return catalog.ActionMaps(), nil
}

// AddStandaloneCatalog adds non-meta standalone tools to the canonical dynamic
// action catalog so dynamic mode can execute them without increasing the
// visible tool count.
func AddStandaloneCatalog(catalog *actioncatalog.Catalog, client *gitlabclient.Client, opts StandaloneOptions) (*actioncatalog.Catalog, error) {
	if catalog == nil {
		catalog = actioncatalog.NewCatalog()
	} else {
		catalog = catalog.Clone()
	}
	specs := opts.Specs
	if specs == nil {
		specs = surfaces.StandaloneToolSpecs(client)
	}
	return surfaces.AddToolCatalog(catalog, specs, surfaces.CatalogOptions{
		ExcludeToolNames: opts.ExcludeTools,
	})
}
