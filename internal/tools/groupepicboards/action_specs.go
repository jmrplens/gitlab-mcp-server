// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupepicboards

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const actionGroupEpicList = "group.epic_list"

// epicBoardMeta carries the non-generic discovery metadata for a group epic
// board action: a task-oriented usage line, natural-language aliases, related
// action IDs, and the "Returns: … See also: …" individual-tool description
// (R-META).
type epicBoardMeta struct {
	usage       string
	aliases     []string
	related     []string
	description string
}

// epicBoardMetaByName maps each canonical action name to its discovery metadata.
var epicBoardMetaByName = map[string]epicBoardMeta{
	"epic_board_list": {
		usage:   "List the epic boards configured for a group, with their scope labels and lists (columns).",
		aliases: []string{"list epic boards", "show group epic boards", "find epic boards in group"},
		related: []string{"group.epic_board_get", actionGroupEpicList},
		description: "List all epic boards in a group with pagination (Premium/Ultimate). " +
			"Returns: each epic board with its group, hide_*_list flags, scope labels, and lists (columns) with their label scope, plus pagination metadata. " +
			"See also: gitlab_group_epic_board_get, gitlab_epic_list.",
	},
	"epic_board_get": {
		usage:   "Get one group epic board by its ID, including its scope labels and lists (columns).",
		aliases: []string{"get epic board", "show epic board details", "fetch epic board"},
		related: []string{"group.epic_board_list", actionGroupEpicList},
		description: "Get a single group epic board by ID (Premium/Ultimate). " +
			"Returns: the epic board with its group, hide_*_list flags, scope labels, and lists (columns) with their label scope. " +
			"See also: gitlab_group_epic_board_list, gitlab_epic_list.",
	},
	"epic_board_list_list": {
		usage:   "List the label lists (columns) of one group epic board by board_id, with pagination. GitLab returns label lists only: the board's open and closed lists are not among them.",
		aliases: []string{"list epic board lists", "epic board columns", "show lists of epic board"},
		related: []string{actionEpicBoardListGet, actionEpicBoardGet},
		description: "List the label lists of a group epic board (Premium/Ultimate). " +
			"Returns: each list with its ID, label, list type, position, and collapsed flag, plus pagination metadata. " +
			"See also: gitlab_group_epic_board_list_get, gitlab_group_epic_board_get.",
	},
	"epic_board_list_get": {
		usage:   "Get one label list (column) of a group epic board by board_id plus list_id.",
		aliases: []string{"get epic board list", "show epic board column", "fetch epic board list"},
		related: []string{actionEpicBoardListList, actionEpicBoardGet},
		description: "Get a single label list of a group epic board (Premium/Ultimate). " +
			"Returns: the list with its ID, label, list type, position, and collapsed flag. " +
			"See also: gitlab_group_epic_board_lists, gitlab_group_epic_board_get.",
	},
}

// ActionSpecs returns canonical specs for group epic board actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		groupEpicBoardReadSpec("epic_board_list", toolutil.RouteAction(client, List), "gitlab_group_epic_board_list"),
		groupEpicBoardReadSpec("epic_board_get", toolutil.RouteAction(client, Get), "gitlab_group_epic_board_get"),
		groupEpicBoardReadSpec("epic_board_list_list", toolutil.RouteAction(client, ListLists), "gitlab_group_epic_board_lists"),
		groupEpicBoardReadSpec("epic_board_list_get", toolutil.RouteAction(client, GetList), "gitlab_group_epic_board_list_get"),
	}
}

func groupEpicBoardReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, groupEpicBoardOptions(name, individualTool))
}

func groupEpicBoardOptions(name, individualTool string) toolutil.ActionSpecOptions {
	opts := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute groupepicboards domain action.", Tags: []string{"group", "epic", "board"},
		RelatedActions: []string{actionGroupEpicList},
		Edition:        "premium",
		OpenWorld:      true,
		OwnerPackage:   "groupepicboards",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	if meta, ok := epicBoardMetaByName[name]; ok {
		opts.Usage = meta.usage
		opts.Aliases = append([]string{individualTool}, meta.aliases...)
		opts.RelatedActions = append([]string(nil), meta.related...)
		opts.IndividualTool.Description = meta.description
	}
	return opts
}
