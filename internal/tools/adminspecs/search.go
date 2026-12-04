// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package adminspecs

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// searchSpecs returns the admin actions of search and indexing issue 1947
// reaches.
func searchSpecs(_ *gitlabclient.Client) []toolutil.ActionSpec {
	return nil
}

// searchMeta is the discovery metadata of the actions searchSpecs returns,
// keyed by individual tool name as adminActionMeta is.
var searchMeta = map[string]adminActionMetaEntry{}
