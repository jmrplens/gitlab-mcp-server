// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package awardemoji

import (
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The canonical catalog IDs of the epic award actions, which the catalog
// publishes under the group domain like every other epic action, and of the
// epic reads their related lists name.
const (
	actionEpicEmojiList     = "group.emoji_epic_list"
	actionEpicEmojiGet      = "group.emoji_epic_get"
	actionEpicEmojiCreate   = "group.emoji_epic_create"
	actionEpicEmojiDelete   = "group.emoji_epic_delete"
	actionEpicNoteEmojiList = "group.emoji_epic_note_list"
	actionEpicNoteEmojiGet  = "group.emoji_epic_note_get"
	actionEpicNoteEmojiAdd  = "group.emoji_epic_note_create"
	actionEpicNoteEmojiDel  = "group.emoji_epic_note_delete"
	actionEpicGet           = "group.epic_get"
	actionEpicNoteList      = "group.epic_note_list"
)

// epicEmojiDeprecation is the sentence every epic award action's usage ends
// with: GitLab deprecated the Epics REST API in 17.0 and plans its removal for
// API v5, while 19.6 still mounts every route here.
const epicEmojiDeprecation = "Uses the Epics REST API, which GitLab deprecated in 17.0 and plans to remove in API v5, and needs GitLab Premium or Ultimate."

// epicEmojiMeta is the discovery metadata of one epic award action.
type epicEmojiMeta struct {
	usage       string
	aliases     []string
	related     []string
	description string
}

// epicEmojiActionMeta holds the metadata of the eight epic award actions,
// keyed by individual tool name.
var epicEmojiActionMeta = map[string]epicEmojiMeta{
	"gitlab_epic_emoji_list": {
		usage:       "List the emoji reactions on a group epic by full_path plus epic_iid. " + epicEmojiDeprecation,
		aliases:     []string{"list epic reactions", "show emoji on epic", "epic award emojis"},
		related:     []string{actionEpicEmojiGet, actionEpicEmojiCreate, actionEpicGet},
		description: "List all emoji reactions on a group epic. Returns: each award with its emoji name, the awarding user object, awardable id/type, and pagination metadata. See also: gitlab_epic_emoji_get, gitlab_epic_emoji_create, gitlab_epic_get.",
	},
	"gitlab_epic_emoji_get": {
		usage:       "Get one emoji reaction on a group epic by award_id. " + epicEmojiDeprecation,
		aliases:     []string{"get epic reaction", "show one epic emoji", "fetch epic award emoji"},
		related:     []string{actionEpicEmojiList, actionEpicEmojiDelete},
		description: "Get a single emoji reaction on a group epic by award id. Returns: the award with its emoji name, awarding user object, timestamps, and awardable id/type. See also: gitlab_epic_emoji_list, gitlab_epic_emoji_delete.",
	},
	"gitlab_epic_emoji_create": {
		usage:       "Add an emoji reaction to a group epic. Send the emoji name without colons. " + epicEmojiDeprecation,
		aliases:     []string{"react to epic", "add emoji to epic", "award emoji on epic", "thumbs up epic"},
		related:     []string{actionEpicEmojiList, actionEpicEmojiDelete},
		description: "Add an emoji reaction to a group epic. Returns: the created award with its emoji name, awarding user object, timestamps, and awardable id/type. See also: gitlab_epic_emoji_list, gitlab_epic_emoji_delete.",
	},
	"gitlab_epic_emoji_delete": {
		usage:       "Remove an emoji reaction from a group epic by award_id. Only the user who awarded it, or an administrator, can remove it. " + epicEmojiDeprecation,
		aliases:     []string{"remove epic reaction", "unreact to epic", "delete epic emoji"},
		related:     []string{actionEpicEmojiList, actionEpicEmojiGet},
		description: "Remove an emoji reaction from a group epic by award id. Returns: a success confirmation naming the award emoji. See also: gitlab_epic_emoji_list, gitlab_epic_emoji_get.",
	},
	"gitlab_epic_note_emoji_list": {
		usage:       "List the emoji reactions on a note of a group epic. note_id is the note's numeric ID from group.epic_note_list. " + epicEmojiDeprecation,
		aliases:     []string{"list epic comment reactions", "show emoji on epic note", "epic note award emojis"},
		related:     []string{actionEpicNoteEmojiGet, actionEpicNoteEmojiAdd, actionEpicNoteList},
		description: "List all emoji reactions on a group epic note (comment). Returns: each award with its emoji name, the awarding user object, awardable id/type, and pagination metadata. See also: gitlab_epic_note_emoji_get, gitlab_epic_note_emoji_create, gitlab_epic_note_list.",
	},
	"gitlab_epic_note_emoji_get": {
		usage:       "Get one emoji reaction on a note of a group epic by award_id. " + epicEmojiDeprecation,
		aliases:     []string{"get epic comment reaction", "show one epic note emoji", "fetch epic note award emoji"},
		related:     []string{actionEpicNoteEmojiList, actionEpicNoteEmojiDel},
		description: "Get a single emoji reaction on a group epic note by award id. Returns: the award with its emoji name, awarding user object, timestamps, and awardable id/type. See also: gitlab_epic_note_emoji_list, gitlab_epic_note_emoji_delete.",
	},
	"gitlab_epic_note_emoji_create": {
		usage:       "Add an emoji reaction to a note of a group epic. Send the emoji name without colons. " + epicEmojiDeprecation,
		aliases:     []string{"react to epic comment", "add emoji to epic note", "award emoji on epic comment"},
		related:     []string{actionEpicNoteEmojiList, actionEpicNoteEmojiDel},
		description: "Add an emoji reaction to a group epic note. Returns: the created award with its emoji name, awarding user object, timestamps, and awardable id/type. See also: gitlab_epic_note_emoji_list, gitlab_epic_note_emoji_delete.",
	},
	"gitlab_epic_note_emoji_delete": {
		usage:       "Remove an emoji reaction from a note of a group epic by award_id. Only the user who awarded it, or an administrator, can remove it. " + epicEmojiDeprecation,
		aliases:     []string{"remove epic comment reaction", "unreact to epic note", "delete epic note emoji"},
		related:     []string{actionEpicNoteEmojiList, actionEpicNoteEmojiGet},
		description: "Remove an emoji reaction from a group epic note by award id. Returns: a success confirmation naming the award emoji. See also: gitlab_epic_note_emoji_list, gitlab_epic_note_emoji_get.",
	},
}

// EpicActionSpecs returns canonical specs for the group epic award emoji
// actions, which the catalog aggregates into the group domain.
func EpicActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		toolutil.NewReadActionSpec("emoji_epic_list", toolutil.RouteAction(client, ListEpicAwardEmoji), epicEmojiOptions("gitlab_epic_emoji_list")),
		toolutil.NewReadActionSpec("emoji_epic_get", awardEmojiGetRoute(client, GetEpicAwardEmoji, epicEmojiNotFound), epicEmojiOptions("gitlab_epic_emoji_get")),
		toolutil.NewCreateActionSpec("emoji_epic_create", toolutil.RouteAction(client, CreateEpicAwardEmoji), epicEmojiOptions("gitlab_epic_emoji_create")),
		toolutil.NewDeleteActionSpec("emoji_epic_delete", awardEmojiDeleteRoute[EpicAwardInput](client, DeleteEpicAwardEmoji), epicEmojiOptions("gitlab_epic_emoji_delete")),
		toolutil.NewReadActionSpec("emoji_epic_note_list", toolutil.RouteAction(client, ListEpicNoteAwardEmoji), epicEmojiOptions("gitlab_epic_note_emoji_list")),
		toolutil.NewReadActionSpec("emoji_epic_note_get", awardEmojiGetRoute(client, GetEpicNoteAwardEmoji, epicNoteEmojiNotFound), epicEmojiOptions("gitlab_epic_note_emoji_get")),
		toolutil.NewCreateActionSpec("emoji_epic_note_create", toolutil.RouteAction(client, CreateEpicNoteAwardEmoji), epicEmojiOptions("gitlab_epic_note_emoji_create")),
		toolutil.NewDeleteActionSpec("emoji_epic_note_delete", awardEmojiDeleteRoute[EpicNoteAwardInput](client, DeleteEpicNoteAwardEmoji), epicEmojiOptions("gitlab_epic_note_emoji_delete")),
	}
}

// epicEmojiOptions builds the options of one epic award action: Premium, as
// every REST epic route is, and decorated from epicEmojiActionMeta.
func epicEmojiOptions(individualTool string) toolutil.ActionSpecOptions {
	meta := epicEmojiActionMeta[individualTool]
	return toolutil.ActionSpecOptions{
		Aliases:        append([]string{individualTool}, meta.aliases...),
		Usage:          meta.usage,
		Tags:           []string{"group", "epic", "emoji"},
		RelatedActions: meta.related,
		Edition:        "premium",
		OpenWorld:      true,
		OwnerPackage:   "awardemoji",
		ParameterGuidance: map[string]toolutil.ParameterGuidance{
			"full_path": {
				SemanticRole:   "scope_group",
				ValueSource:    "Full path of the group that owns the epic, from group.list or group.epic_list.",
				ExampleBinding: `params.full_path:"my-group/sub-group"`,
			},
			"epic_iid": {
				SemanticRole:     "epic_iid",
				ValueSource:      "Epic number visible within the group, from group.epic_list or the epic URL.",
				ExampleBinding:   "params.epic_iid:42",
				CommonConfusions: []string{"Use the group-scoped epic number, not the global epic ID or a work item ID."},
			},
		},
		IndividualTool: toolutil.IndividualToolSpec{
			Name:        individualTool,
			Title:       toolutil.TitleFromName(individualTool),
			Description: meta.description,
		},
	}
}

func epicEmojiNotFound(input map[string]any) awardEmojiNotFoundOutput {
	return awardEmojiNotFoundOutput{
		Identifier: fmt.Sprintf("award %s on epic IID %s in group %s",
			toolutil.ParamText(input["award_id"]), toolutil.ParamText(input["epic_iid"]), toolutil.ParamText(input["full_path"])),
		ListHint:   "Use group.emoji_epic_list to list emojis on this epic",
		VerifyHint: "Verify the award_id, epic_iid, and full_path are correct",
	}
}

func epicNoteEmojiNotFound(input map[string]any) awardEmojiNotFoundOutput {
	return awardEmojiNotFoundOutput{
		Identifier: fmt.Sprintf("award %s on note %s (epic IID %s) in group %s",
			toolutil.ParamText(input["award_id"]), toolutil.ParamText(input["note_id"]),
			toolutil.ParamText(input["epic_iid"]), toolutil.ParamText(input["full_path"])),
		ListHint:   "Use group.emoji_epic_note_list to list emojis on this note",
		VerifyHint: "Verify the award_id, note_id, epic_iid, and full_path are correct",
	}
}
