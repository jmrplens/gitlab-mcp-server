// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

// categoryListOfADetailType is a field of a type one package publishes for
// both the list and the get of a resource, where GitLab presents the list
// with the basic entity and the get with the full one that adds the key. The
// converter both share fills the field from what the answer carries, and the
// field is tagged omitempty, so a list answer omits it rather than publishing
// it empty. The evidence is the two present calls and the converter the
// handlers share.
const categoryListOfADetailType = "list-route-presents-the-basic-entity-of-a-type-its-get-fills"

// noteCommandFields are the two keys this server publishes on a note for the
// answer to a write whose body held only quick actions.
var noteCommandFields = []string{"quick_actions_status", "deleted_note_id"}

// declaredNoteCommandKeys answers the keys a note or a thread carries only on
// the answer to a write whose body held only quick actions, at the top level
// of the types the note and discussion packages publish.
func declaredNoteCommandKeys() []shapeDeclaration {
	var declarations []shapeDeclaration
	add := func(pkg, typ, field, category, reason string) {
		declarations = append(declarations, shapeDeclaration{
			Package: toolsDir + "/" + pkg, Type: typ, Field: field, Category: category, Reason: reason,
		})
	}
	noteReasons := map[string]string{
		"quick_actions_status": reasonNoteCommandsStatus,
		"deleted_note_id":      reasonNoteCommandsDeleted,
	}
	for _, note := range [][2]string{
		{"commitdiscussions", "NoteOutput"},
		{"issuediscussions", "NoteOutput"},
		{"mrdiscussions", "NoteOutput"},
		{"issuenotes", "Output"},
		{"mrnotes", "Output"},
		{"workitemdiscussions", "NoteOutput"},
		{"workitemdiscussions", "NamespaceNoteOutput"},
		{"workitemnotes", "NoteOutput"},
		{"workitemnotes", "NamespaceNoteOutput"},
	} {
		for _, field := range noteCommandFields {
			add(note[0], note[1], field, categoryServerDerived, noteReasons[field])
		}
	}
	for _, note := range [][2]string{
		{"snippetdiscussions", "NoteOutput"},
		{"snippetnotes", "Output"},
		{"groupwikis", "NoteOutput"},
		{"wikis", "NoteOutput"},
		{"vulnerabilities", "NoteOutput"},
	} {
		for _, field := range noteCommandFields {
			add(note[0], note[1], field, categorySharedTypeFilledElsewhere, reasonNoQuickActionsOnNoteable)
		}
	}
	for _, pkg := range []string{"commitdiscussions", "issuediscussions", "mrdiscussions"} {
		add(pkg, "Output", "commands_changes", categoryAnnotationNotPresented, reasonDiscussionNoteCommands)
		add(pkg, "Output", "quick_actions_status", categoryServerDerived, reasonDiscussionCommandsStatus)
	}
	add("snippetdiscussions", "Output", "commands_changes", categorySharedTypeFilledElsewhere, reasonNoQuickActionsOnNoteable)
	add("snippetdiscussions", "Output", "quick_actions_status", categorySharedTypeFilledElsewhere, reasonNoQuickActionsOnNoteable)
	add("commits", "CommentOutput", "commands_changes", categoryAnnotationNotPresented, reasonCommitCommentNoteCommands)
	add("commits", "CommentOutput", "quick_actions_status", categoryServerDerived, reasonCommitCommentCommandsStatus)
	return declarations
}

// declaredOwnShapeKeys answers the top-level keys a package publishes under a
// name of its own for what GitLab sends, or computes from it.
func declaredOwnShapeKeys() []shapeDeclaration {
	return []shapeDeclaration{
		{Package: epicDiscussionsPkg, Type: "Output", Field: "quick_actions_status", Category: categoryGraphQLFilled, Reason: reasonEpicThreadCommandsStatus},
		{Package: epicDiscussionsPkg, Type: "Output", Field: "resolved_at", Category: categoryServerDerived, Reason: reasonEpicThreadResolution},
		{Package: epicDiscussionsPkg, Type: "Output", Field: "resolved_by", Category: categoryServerDerived, Reason: reasonEpicThreadResolution},
		{Package: toolsDir + "/epics", Type: "TodoOutput", Field: "already_pending", Category: categoryServerDerived, Reason: reasonEpicTodoEcho},
		{Package: toolsDir + "/epics", Type: "TodoOutput", Field: "full_path", Category: categoryServerDerived, Reason: reasonEpicTodoEcho},
		{Package: toolsDir + "/epics", Type: "TodoOutput", Field: "epic_iid", Category: categoryServerDerived, Reason: reasonEpicTodoEcho},
		{Package: toolsDir + "/epics", Type: "TodoOutput", Field: "target_title", Category: categoryServerShape, Reason: reasonEpicTodoTarget},
		{Package: toolsDir + "/groupwikis", Type: "AttachmentOutput", Field: "url", Category: categoryServerShape, Reason: reasonGroupWikiAttachmentLink},
		{Package: toolsDir + "/groupwikis", Type: "AttachmentOutput", Field: "markdown", Category: categoryServerShape, Reason: reasonGroupWikiAttachmentLink},
		{Package: toolsDir + "/pages", Type: "Output", Field: "primary_domain", Category: categoryServerShape, Reason: reasonPagesPrimaryDomain},
		{Package: toolsDir + "/integrations", Type: "IntegrationItem", Field: "filter", Category: categoryListOfADetailType, Reason: reasonIntegrationListFilter},
		{Package: toolsDir + "/vulnerabilities", Type: "CreateFromFindingOutput", Field: "project_id", Category: categoryServerShape, Reason: reasonCreatedVulnerabilityProject},
		{Package: toolsDir + "/vulnerabilities", Type: "CreateFromFindingOutput", Field: "project_path", Category: categoryServerShape, Reason: reasonCreatedVulnerabilityProject},
		{Package: toolsDir + "/vulnerabilities", Type: "CreateFromFindingOutput", Field: "web_url", Category: categoryServerDerived, Reason: reasonCreatedVulnerabilityPage},
	}
}

// reasonNoQuickActionsOnNoteable answers the command keys on a note of a
// noteable GitLab runs no quick action on.
const reasonNoQuickActionsOnNoteable = "The type is toolutil's note or thread shape, which the issue, merge request, " +
	"commit and work item packages fill from GitLab's commands-only 202. app/services/notes/quick_actions_service.rb " +
	"supports WorkItem, Issue, MergeRequest and Commit (EE adds Epic), so GitLab runs no quick action in a note on " +
	"a snippet, a wiki page or a vulnerability and never answers a write there with API::Entities::NoteCommands. " +
	"This package reads its answers with CapturedNote, CapturedThread or CapturedThreadNote, which never set the " +
	"keys, and they are tagged omitempty, so no answer of this package carries them."

// reasonDiscussionNoteCommands answers commands_changes on a thread.
const reasonDiscussionNoteCommands = "lib/api/discussions.rb annotates the thread create with API::Entities::Discussion, " +
	"while process_note_creation_result in lib/api/helpers/notes_helpers.rb presents API::Entities::NoteCommands " +
	"with 202 when the first note held only quick actions, and that entity exposes commands_changes. " +
	"toolutil.CapturedDiscussionWrite and CapturedThreadWrite read that answer; on every answer that is a thread " +
	"the key is omitted."

// reasonDiscussionCommandsStatus answers quick_actions_status on a thread.
const reasonDiscussionCommandsStatus = "The thread create's commands-only 202 is API::Entities::NoteCommands, which " +
	"sends commands_changes and summary and no thread. toolutil.CapturedDiscussionWrite and CapturedThreadWrite " +
	"(internal/toolutil/note_capture.go) build quick_actions_status from summary, so the key is this server's name " +
	"for what GitLab sent; it is omitted on every answer that is a thread."

// reasonCommitCommentNoteCommands answers commands_changes on a commit comment.
const reasonCommitCommentNoteCommands = "lib/api/commits.rb annotates POST /projects/:id/repository/commits/:sha/comments " +
	"with API::Entities::CommitNote, while its handler passes the note to process_note_creation_result, which " +
	"presents API::Entities::NoteCommands with 202 when the comment held only quick actions (Commit is a noteable " +
	"app/services/notes/quick_actions_service.rb supports). toolutil.CapturedCommandsOnly reads that answer for " +
	"commits.PostComment; every other answer omits the key."

// reasonCommitCommentCommandsStatus answers quick_actions_status on a commit
// comment.
const reasonCommitCommentCommandsStatus = "toolutil.CapturedCommandsOnly (internal/toolutil/note_capture.go) builds " +
	"quick_actions_status from the summary of the API::Entities::NoteCommands a commands-only commit comment is " +
	"answered with, so the key is this server's name for what GitLab sent; it is omitted on every answer that is " +
	"a comment."

// reasonEpicThreadCommandsStatus answers quick_actions_status on an epic thread.
const reasonEpicThreadCommandsStatus = "createdToDiscussionOutput in epic_discussions.go fills it from the " +
	"quickActionsStatus of the createNote mutation that opens a thread on the epic's work item. The REST route of " +
	"the package, the thread resolve, is answered with API::Entities::Discussion, and discussionOutputFromREST in " +
	"resolve.go leaves the key unset, so that answer omits it."

// reasonEpicThreadResolution answers the resolution of an epic thread.
const reasonEpicThreadResolution = "API::Entities::Discussion has no thread-level resolution. The GraphQL reads fill it " +
	"from the Discussion type's resolvedAt and resolvedBy (nodeToDiscussionOutput in epic_discussions.go), and on " +
	"the REST resolve answer discussionOutputFromREST in resolve.go takes it from the thread's resolved notes, " +
	"which is how GitLab decides a thread is resolved; an unresolved thread omits both keys."

// reasonEpicTodoEcho answers the keys of an epic to-do that echo the request.
const reasonEpicTodoEcho = "POST /groups/:id/epics/:epic_iid/todo answers 304 with no body when the caller already has " +
	"a pending to-do on the epic. epics.CreateTodo (todo.go) answers that as already_pending, and echoes full_path " +
	"and epic_iid from the input on every answer so the caller can tell which epic it names; none is a key of " +
	"API::Entities::Todo."

// reasonEpicTodoTarget answers the title of an epic to-do's target.
const reasonEpicTodoTarget = "lib/api/entities/todo.rb exposes target as a Hash, the epic rendered by its own entity. " +
	"epics.CreateTodo (todo.go) publishes the target's title flat as target_title rather than the whole object."

// reasonGroupWikiAttachmentLink answers the flattened link of a group wiki
// attachment.
const reasonGroupWikiAttachmentLink = "lib/api/entities/wiki_attachment.rb sends url and markdown inside link, " +
	"and groupwikis.UploadAttachment (attachment.go) publishes them one level up beside file_name, file_path and " +
	"branch, from the gl.WikiAttachment a request of the handler's own decodes into. The values are GitLab's own."

// reasonPagesPrimaryDomain answers the primary domain of Pages settings.
const reasonPagesPrimaryDomain = "lib/api/entities/pages/project_settings.rb sends the primary domain as " +
	"pages_primary_domain while GitLab's Pages API page documents it as primary_domain. pages.go publishes the " +
	"value GitLab sent under both names (cmp.Or of the captured pages_primary_domain and client-go's PrimaryDomain)."

// reasonIntegrationListFilter answers filter on an integration list.
const reasonIntegrationListFilter = "lib/api/integrations/integratable_operations.rb presents the list with " +
	"API::Entities::IntegrationBasic and the get with API::Entities::Integration, which adds filter for a chat " +
	"integration. integrationToItem (integrations.go) converts both answers and fills filter from the captured " +
	"answer, so a list answer omits the key and a get answer carries it when GitLab sent it."

// reasonCreatedVulnerabilityProject answers the project of a created
// vulnerability.
const reasonCreatedVulnerabilityProject = "ee/lib/api/entities/vulnerability.rb exposes project as " +
	"API::Entities::ProjectIdentity. createdVulnerabilityOutput (create_from_finding.go) publishes its id and " +
	"path_with_namespace flat as project_id and project_path."

// reasonCreatedVulnerabilityPage answers the page of a created vulnerability.
const reasonCreatedVulnerabilityPage = "API::Entities::Vulnerability carries no page address. " +
	"createdVulnerabilityOutput (create_from_finding.go) builds it from the project's web_url and the " +
	"vulnerability id, as the vulnerability's page is /-/security/vulnerabilities/:id under the project."
