// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package adminspecs

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// governanceSpecs returns the admin actions of governance and offline
// transfer issue 1952 reaches.
func governanceSpecs(_ *gitlabclient.Client) []toolutil.ActionSpec {
	return nil
}

// governanceMeta is the discovery metadata of the actions governanceSpecs
// returns, keyed by individual tool name as adminActionMeta is.
var governanceMeta = map[string]adminActionMetaEntry{}
