# Error Handling

**How a failure is turned into something a model can act on**: the
classification, the wrapping functions a handler calls, the informational
not-found result, and how to test them.

> **Diátaxis type**: Reference & Explanation · **Audience**: 🛠️ Contributors & maintainers

What a caller receives when a call fails, with examples, is on the site under
[Error Handling](https://docs.jmrp.io/gitlab-mcp-server/operations/error-handling/).
The decision is [ADR-0007](adr/adr-0007-rich-error-semantics.md), and the
short version every handler author needs is in the
[Development Guide](development.md#error-handling-in-tool-handlers). This page
is the code behind both. Everything below lives in `internal/toolutil/` unless
it names another package.

| File                                    | Purpose                                                                                                                                                                                                           |
| --------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `internal/toolutil/errors.go`           | `WrapErr`, `WrapErrWithMessage`, `WrapErrWithHint`, `WrapErrWithStatusHint`, `ExtractGitLabMessage`, `ClassifyError`, `ClassifyHTTPStatus`, `IsHTTPStatus`, `IsPermissionRefusal`, `ContainsAny`, `SanitizeError` |
| `internal/gitlab/credential_refusal.go` | `UnauthorizedNamesCredential` and `RefusalMayBePermission`, the two readings of a refusal that the description, the hints and the HTTP pool share                                                                 |
| `internal/gitlab/granular_refusal.go`   | `ParseGranularRefusal`, which reads GitLab's fine-grained token refusals                                                                                                                                          |
| `internal/toolutil/moved_project.go`    | `IsMovedProjectRefusal`, which reads a 405 refusing a moved project's old path                                                                                                                                    |
| `internal/toolutil/not_found.go`        | `NotFoundResult`, `ActionRoute.WrapNotFound` and `ParamText`, the informational 404 for get handlers                                                                                                              |
| `internal/toolutil/confirm.go`          | The destructive action confirmation flow                                                                                                                                                                          |
| `internal/toolutil/output.go`           | `SuccessResult`, `ErrorResult`, `ErrorResultAnnotated`                                                                                                                                                            |

---

## Classification

### `ClassifyError`

Inspects the error chain and returns the sentence that describes it, checking
in this order:

| Error                                                                           | Description                                                                                                                                                                                                                                                                                                                      |
| ------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `nil`                                                                           | "unknown error"                                                                                                                                                                                                                                                                                                                  |
| `context.Canceled`                                                              | "the request was canceled by the client"                                                                                                                                                                                                                                                                                         |
| `context.DeadlineExceeded`                                                      | "the request exceeded its deadline and was canceled"                                                                                                                                                                                                                                                                             |
| `gitlabclient.ErrUnboundClient`                                                 | `UnattributedRequestMessage`: the request could not be attributed to a credential and was not sent                                                                                                                                                                                                                               |
| `gitlabclient.ErrDestinationRefused`                                            | `DestinationRefusedMessage`: this server refused to connect to that address                                                                                                                                                                                                                                                      |
| `gitlabclient.ErrRequestPathRefused`, or client-go's `gl.ErrInvalidPathSegment` | `RequestPathRefusedMessage`: this server refused a path argument with a "." or ".." segment                                                                                                                                                                                                                                      |
| A fine-grained token refusal                                                    | The refusal in GitLab's terms (below)                                                                                                                                                                                                                                                                                            |
| A GitLab answer, REST or GraphQL                                                | `ClassifyHTTPStatus` of the status, except a 401 that names the credential and a 405 that refuses a moved project's old path (below)                                                                                                                                                                                             |
| Connection refused                                                              | "GitLab server is unreachable (connection refused). Check GITLAB_URL and whether the server is running"                                                                                                                                                                                                                          |
| DNS failure                                                                     | "GitLab server hostname could not be resolved (DNS error). Check GITLAB_URL"                                                                                                                                                                                                                                                     |
| Timeout                                                                         | "Request to GitLab timed out. The server may be overloaded or unreachable"                                                                                                                                                                                                                                                       |
| TLS or certificate error                                                        | `tlsFailureMessage`: "TLS/SSL handshake failed. If the host has no CA certificates or does not trust the instance's CA, install ca-certificates (or the instance's CA) or set SSL_CERT_FILE to a PEM bundle that holds it; only for a self-signed certificate nothing can be made to trust, set GITLAB_MCP_SKIP_TLS_VERIFY=true" |
| Another `*url.Error`                                                            | "network error reaching GitLab (\<op\>)"                                                                                                                                                                                                                                                                                         |
| Anything else                                                                   | "unexpected error"                                                                                                                                                                                                                                                                                                               |

Cancellation is checked first because a cancelled request often surfaces as a
transport failure underneath, which every later branch would describe as
something GitLab did. The unbound client, the refused destination and the
refused request path are checked before the network branches, which would
otherwise describe a request that never left the process as an unreachable
host, or, when the URL happens to contain the word "certificate", as a failed
TLS handshake.

A 404 is one of GitLab's answers although client-go hands it back without the
response: it answers every 404 with its `ErrNotFound` sentinel, over REST as it
is and over GraphQL wrapped in the query error, and the sentinel records the
status alone. `ClassifyError` reads the status off the error when it carries no
response, so a 404 on either surface is described as not found. client-go
returns a GraphQL refusal as `*gl.GraphQLResponseError`, which keeps the
response in a field and unwraps to it from v3.53.1; `gitLabResponseOf` is the
one way this file finds the response, and every reader (`ClassifyError`,
`IsHTTPStatus`, `ExtractGitLabMessage`, the sanitizer) goes through it, so
they cannot disagree about a GraphQL refusal. It reads that wrapper before
anything else, because three client-go writes (`UpdateSecurityAttribute`,
`CreateSecurityCategory` and `UpdateSecurityCategory`) return a refusal GitLab
answered with HTTP 200 as an error that unwraps both to it and to the
`ErrNotFound` sentinel, for callers written when they returned the sentinel;
read through the sentinel, that refusal was a 404 and, for a fine-grained
session, a write GitLab probably committed (issue 1784).
`WriteAnsweredWithoutObject` reads such an error by its top-level messages
alone for the same reason.

### `ClassifyHTTPStatus`

Maps a status to actionable guidance; any other status reads "GitLab returned
HTTP \<code\>".

| Code | Description                                                                                                                                                                                                                                                                              |
| ---- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 400  | "bad request: check your input parameters"                                                                                                                                                                                                                                               |
| 401  | "unauthorized: either the token (GITLAB_TOKEN) is invalid or expired, or it is valid and lacks a permission this action needs, since some GitLab endpoints answer a missing permission with 401 rather than 403. If the token works for other calls, treat this as a permission refusal" |
| 403  | "access denied: your token lacks the required permissions. This can mean: (1) missing API scope on the token, (2) insufficient project role (some operations require Maintainer or Owner), or (3) the feature is restricted by instance admin settings"                                  |
| 404  | "not found: the requested resource does not exist, you lack access, or the feature requires a higher GitLab tier. Verify the ID/path is correct"                                                                                                                                         |
| 405  | "method not allowed: the action cannot be performed on this resource in its current state"                                                                                                                                                                                               |
| 409  | "conflict: the resource already exists or there is a state conflict"                                                                                                                                                                                                                     |
| 422  | "validation failed: GitLab rejected the request due to invalid data"                                                                                                                                                                                                                     |
| 429  | "rate limited: too many requests, please wait before retrying"                                                                                                                                                                                                                           |
| 500  | "GitLab internal server error: the server encountered an unexpected condition"                                                                                                                                                                                                           |
| 502  | "GitLab is temporarily unavailable (bad gateway): try again shortly"                                                                                                                                                                                                                     |
| 503  | "GitLab is under maintenance or overloaded (service unavailable): try again shortly"                                                                                                                                                                                                     |

### Why a 401 names two causes

GitLab answers 401 for two different things. Its API guard answers it for a
credential it cannot use, and at a family of REST routes GitLab's own API
helper `unauthorized!` answers it for a **valid** credential that lacks a
permission: merging, cancelling auto-merge, approving and resetting
approvals, adding to a merge train, remote mirrors, access token reads, lists
and rotation, external status checks, security settings, group SAML links,
award emoji removal, group updates and fork links. Approving a merge request
you opened, on an instance that prevents approval by the author, is the
common one. The routes this server serves are listed in
`permission401Routes` (`internal/tools/action_catalog_test.go`).

The status cannot tell the two apart, so `ClassifyHTTPStatus(401)` names both
and ends with the test that separates them. It opens with "unauthorized"
rather than "authentication failed", because for a permission refusal
authentication succeeded.

`ClassifyError` has the whole response and narrows the answer in one
direction only. It describes a 401 as a rejected credential ("authentication
failed: GitLab rejected the token (GITLAB_TOKEN) itself as invalid, expired,
revoked or without the api or read_api scope, so renew or replace it") when:

- the body carries the RFC 6750 code `invalid_token`, which GitLab's REST API
  guard writes for an expired, revoked or impersonation-disabled token and
  nothing else in the REST API writes;
- the GraphQL endpoint answered it. That endpoint answers 401 only from its
  authentication checks, with `{"errors":[{"message":"Invalid token"}]}` and
  no code, and refuses a field the caller may not see with a 200, so a GraphQL
  401 has no permission refusal to be confused with. One of those checks is
  the scope: the endpoint authenticates a token only when it carries `api` or
  `read_api`, which is why the sentence names the scope. The endpoint is
  recognized by the request path as sent, escaped, so a REST path parameter
  that decodes to `api/graphql` does not pass for it.

The opposite verdict cannot be read off a response: a token GitLab has no
record of at all is answered through `unauthorized!` too, byte for byte like a
permission refusal, so a REST 401 without the code keeps the sentence that
names both causes.

Both sentences name the credential through `credentialInUse`, by the
transport the process serves: `the token (GITLAB_TOKEN)` on stdio, and `the
token this request presented (its PRIVATE-TOKEN or Authorization header)` over
HTTP, where every request brings its own token and `GITLAB_TOKEN` is a setting
the caller cannot see (issue 1333). The transport is the one
`SetLocalFilesystemAccess` records, which `cmd/server` settles from the flag it
runs on, so the 401 description is built when it is asked for rather than
held in the status table.

The rule is not `ClassifyError`'s own. It is `UnauthorizedNamesCredential` in
`internal/gitlab/credential_refusal.go`, and it has a second reader: in HTTP
mode the client's innermost transport applies it to every 401 GitLab answers a
request the SDK makes, and the credential pool ends a caller's pooled entry at
once only when it says the credential was refused. A 401 it cannot place is
confirmed with `GET /api/v4/user` first, and the entry is kept when GitLab
still accepts the token. One rule is what keeps the two from disagreeing, so
a permission refusal is never described to a model as a missing permission
while the pool treats it as a revoked token.

### Why a fine-grained refusal names its permission

A fine-grained personal access token carries no scopes, only a grant of named
permissions fixed when it is created, and GitLab judges every call against
that grant after the token authenticates. Its refusal is not the 403 above,
whose missing scope, project role and admin setting are none of them what is
missing, so `ClassifyError` reads it first and describes it in GitLab's terms.
GitLab writes the refusal in one service
(`Authz::Tokens::AuthorizeGranularScopesService` at v19.4.1-ee) and in four
texts, and `gitlabclient.ParseGranularRefusal` reads each one whole:

| GitLab's text                                                                                                                                   | What `ClassifyError` says                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| ----------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| "Access denied: This operation requires a fine-grained personal access token with the following project permissions: [Merge Request: Approve]." | The call needs those permissions, quoted as GitLab listed them, which GitLab did not find in the token's grant for what the call targets. At a project or group GitLab writes this one sentence for three causes, which the description names: the grant does not hold them, holds them only for other projects or groups, or the token's user is not a member there (`boundary_policy.rb` enables a granted permission only for a member). A grant cannot be changed after it is created, so the way out is a new fine-grained token whose grant names the project or a group above it, for a member, or a classic token where the group does not refuse one. A classic token refused with this text is under a group that requires fine-grained tokens. When the session's own grant holds every permission listed at that boundary type, `toolutil.FineGrainedErrorNote` adds the authority's `HeldElsewhereNote` |
| "Access denied: This operation doesn't support fine-grained personal access tokens."                                                            | GitLab declares no fine-grained permission for the operation, so no fine-grained token can call it on this instance; the way out is a classic token                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| "Access denied: Fine-grained personal access tokens are not yet supported."                                                                     | Fine-grained tokens are not enabled for the token's user (GitLab's `granular_personal_access_tokens` feature flag); the way out is a classic token or the instance's administrator                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| "404 Not Found", as a GraphQL `errors[]` entry                                                                                                  | What the call names was not found, or is outside what the token may see                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |

Over REST the text is the `error_description` of a 403 whose code is
`insufficient_granular_scope`, and the code is the evidence: a text this
server cannot read is still described as the fine-grained refusal it is. Over
GraphQL a mutation outside the grant answers 200 with the field `null` and the
text as one `errors[]` entry, which reaches the errors layer through
`GraphQLTopLevelError`, through client-go's `*gl.GraphQLResponseError`, or
joined with "; " by client-go's achievement and scan profile services; each
entry is read whole, and "404 Not Found" only from an entry, never from a
joined message, where client-go's own 404 sentinel carries the same words.
GitLab's generic GraphQL refusal ("The resource that you are attempting to
access does not exist or you don't have permission to perform this action"),
which an undeclared mutation answers, is left as it was, since GitLab answers
every token with those words wherever a permission is missing.

The description reaches a model whichever route the error took: the wrapping
functions put it in front of the cause, and `SanitizeError`, which the meta,
individual and standalone dispatchers call, puts it in front of an error a
handler returned without wrapping, and never twice. No role hint follows a
refusal of the token's grant: `IsPermissionRefusal` is false for all of them,
and `WrapErrWithHint` (so `WrapErrWithStatusHint` too) drops the handler's
hint from such a refusal and composes the error as `WrapErrWithMessage` does.
`WrapErrWithHint` drops it as well from an answer that refuses the credential
(`gitlabclient.RefusesTheCredential`): a 403 for a classic token's scopes
(`insufficient_scope`) or for an account the API does not serve, a 401 whose
code says the token itself was refused (`invalid_token` and the guard's two
other codes), and either status from the GraphQL endpoint, which refuses a
field with a 200. So neither a hint keyed on the status nor one given for every
error sends a caller after a role or an argument there. A hint that is about
the calling credential goes through `WrapErrWithCredentialHint`, which keeps it
on a 401.

Every other hint is keyed on the answers it can explain, never given for all of
them: a missing permission (`IsPermissionRefusal`), the 404 of a group or an
identifier, the 400 or 409 a route documents. What is left, a 429, a 5xx, a
status no branch expects, goes through `WrapErrWithMessage`, since the advice
to verify an ID or to look for a role sends a rate-limited caller after
something that was right. A handler keys a hint on a 500 only where GitLab's
code is known to fail that way, and says so.
`TestEveryAction_AnswerNoHintIsAbout_CarriesNoSuggestion` drives every action
of the self-managed Ultimate catalog against three refusals of the credential
and against a status no hint is for, and `credentialHintActions` beside it
names the actions that keep theirs. The Orbit actions only GitLab.com serves
are not in that catalog. An action whose placeholder inputs are refused before
any request is given what it needs in `refusedRequestParams`, and one the test
still cannot judge fails it until a list beside it names it. Every request is
refused there, so the test judges the first one an action does not go on
without. A hint on a later one is for a test in the package that sends it to
hold, and for the review to ask for.

A GraphQL request follows the same rule with its own statuses. An error of
`GraphQL.Do` itself is an endpoint that did not answer the document, whatever
the status, and carries no hint. A refusal is a 200 with the object null and a
top-level error: `toolutil.GraphQLRefusalWithHint` adds the hint to the one
sentence GitLab gives for a missing object and a missing permission alike
(`GraphQLResourceUnavailable`) and passes any other reason on alone. A
client-go GraphQL service returns both as its error, and
`toolutil.WrapAnsweredErrWithHint` tells them apart by the response beside it.

A GraphQL mutation's refusal reaches the errors layer only when the handler
reads the top-level `errors[]` it arrives in. The payload of a refused
mutation is `null`, and a handler that decodes the payload as a value reads
that as the zero payload, which is a success. So a mutation handler decodes
the payload as a pointer beside the top-level entries, returns
`GraphQLTopLevelError` when the payload is absent, and an error naming the
missing payload when GitLab gave no reason either.

The opposite case is a write GitLab ran and answered without the object it
returns, which is what it does to a fine-grained token the payload's type does
not admit: it checks the mutation before the write and the payload's object
only after it, so the object comes back `null` with no error, or nulled below a
non-null position with graphql-ruby's `Cannot return null for non-nullable ...`
entries (issue 1103).
Read as "not done", that answer makes a model repeat a committed write. So a
GraphQL write's handler answers its error through `toolutil.UnconfirmedWrite`
(client-go's not-found and empty-response sentinels on an HTTP 200, and an
error whose top-level messages are all `GraphQLNullPropagated`), or, where it
decodes the payload itself, calls `client.Authority().UnconfirmedWrite` at the
branch where the object is missing. A fine-grained session is then told the
write was probably committed and to check before repeating it; a classic
session's client carries no authority, so it keeps the handler's own error.
The sentence is `finegrained.Authority.UnconfirmedWrite`'s and is not wrapped
again, since its hint would be about a write that did not happen.

Which writes can be answered this way is the fine-grained table's to say, and
`TestTable_WritesAnsweredWithoutTheirObject_AreEachAnswered` in
`internal/tools/actiongrants` holds the list (`committedWithoutObject`) to it,
so a regeneration that adds one fails until its handler is looked at. There
are 37 at 19.7.0, against 27 at 19.5.0 and at 19.4.1, and a write is there for
one of two reasons:

- The table denies it as committed and then answered `null`, since its
  payload type declares nothing. None is at 19.7.0. Such a write is withheld
  from every session that carries an authority, in every phase, so its
  handler's answer is for a table recorded from a later release that stops
  withholding it while a grant can still leave the object out. 19.6 did that
  for twelve of the 19 denied at 19.5.0 (the five achievement writes,
  `group.epic_create`, `issue.work_item_create`, the four saved view writes
  and `project.target_branch_rule_create`), and 19.7 for the last four, the
  security attribute and security category creations and updates
  (`security_attribute.create`, `security_attribute.update`,
  `security_category.create` and `security_category.update`). All sixteen
  are served now and keep the answer they had, `toolutil.UnconfirmedWrite`.
  Three more, the achievement creation, update and deletion, left the list at
  19.6, since the table no longer says GitLab can answer them without their
  object.
- The table serves it and its mutation passes a grant that cannot read
  the object on its answer spine, which is all 37: those sixteen; the five
  Orbit writes of GitLab.com, whose group or user preferences are read after
  the write; the four vulnerability state
  changes, since Vulnerability: Update does not grant `read_vulnerability`;
  the two epic note edits, since Work Item: Update does not grant
  `read_note`; since 19.5 declares `CustomEmoji`, the two custom emoji
  writes, since Custom Emoji: Create and Delete do not grant
  `read_custom_emoji`; from 19.6 the three epic note creations
  (`group.epic_note_create`, `group.epic_discussion_create` and
  `group.epic_discussion_add_note`), whose note is read with a permission
  Work Item: Create does not grant; and from 19.6 five work item writes
  that read the item before they write. `group.epic_update` and
  `issue.work_item_update` go through client-go's `UpdateWorkItem`, which
  resolves the item through `namespace.workItem` with the same read of the
  same item before `workItemUpdate` runs (`workItemReadFirst`), so a grant
  without it is answered the lookup's not-found and nothing is written; the
  three epic child writes (`group.epic_issue_assign`,
  `group.epic_issue_remove` and `group.epic_issue_update`) resolve their
  items the same way and never read the work item the payload carries
  (`epicIssuesReadFirst`), so a write GitLab ran is reported done whatever
  that object came back as. `custom_emoji.delete` needs nothing of its own
  either: its handler reads the errors alone, so it answers a deletion
  GitLab ran as the success it is. A session reaches these today,
  in phase A with any grant and in phase B with the read held on another
  project or group. An edit answered with neither note nor
  quick actions status is also what a body of commands alone, which deletes
  the note, answers, and a fine-grained token is never shown the status that
  tells them apart, so `toolutil.ExecGraphQLNoteMutation` takes the client's
  authority and names both readings. A creation answered without its note
  may likewise be a body of quick actions alone, which GitLab runs without
  keeping a note, and the same function says so.

A fine-grained token whose kind the server could not learn carries no
authority, so it gets each handler's classic answer, which for the
vulnerability state changes is the empty vulnerability they always returned.

A list can answer an item `null` in place too: GitLab redacts the items of a
connection whose node type declares an ability or a fine-grained permission,
and checks every other item as it answers it, so an item whose type declares
neither is `null` where it sits. A node decoded by value turns that into a row
of zero values. The positions the fine-grained table records that way are the
CI/CD catalog's resources, versions and components, a pipeline security
summary's scanned resources, and the linked items of a work item's create,
update, read and list answers (`features.linkedItems.linkedItems.nodes`). The
first two have decoders here (`internal/tools/cicatalog`,
`internal/tools/vulnerabilities`), which read the nodes as pointers and leave a
`null` out, and the catalog listing counts what it left out in `hidden_items`
and in its heading. The linked items are decoded by client-go, which reads a
`null` node as one with no work item and skips it in
`workItemWidgetLinkedItemsGQL.unwrap`, so they need nothing here. A new decoder
of a connection whose node type declares neither does the same.

### Why a 405 can name the project's path

GitLab keeps a redirect from every path a project had, and `find_project!` in
`lib/api/helpers.rb` follows a GET through it, and a HEAD too from GitLab 19.7,
and, once it has found that the caller can read the project, refuses every
other method that names the project by an old path with 405 and the message
`Non GET methods are not allowed for moved projects`. Most project endpoints
look `:id` up through it; the few that use `find_project` follow the redirect
for every method.
The 405 sentence of `ClassifyHTTPStatus` read as a statement about the merge
request, issue or branch the call was about, so a model looked there for the
reason and never retried with the ID (issue 1133).

The GET is followed with the credential only while the redirect stays on the
configured instance: `credentialSafeRedirect` in `internal/gitlab/redirect.go`
drops the credential headers on a hop to another host or from https to http,
and GitLab builds the `Location` from its external URL. Where that URL names
another host than the one this server was configured with, the GET by the old
path is followed without the token, a private project is answered 404, and
`project.get` cannot name the ID; the project has to be found by its ID or its
current path another way.

GitLab builds that `Location` around the project's ID and gets the rest of the
path wrong: it appends the path's extension once more, so `README.md` is sent
on as `README.md.md`, and writes a space as a plus sign. The same policy puts
back the path the request asked for (`restoreMovedProjectPath`), since a file
read by the old path was answered 404 otherwise, and from 19.7, where the HEAD
is followed too, `branch.exists` would have reported a branch such as `v1.0`
as missing.

`IsMovedProjectRefusal` in `internal/toolutil/moved_project.go` reads the
refusal two ways: a 405 whose body carries that message, read from the body
rather than from client-go's `{message: ...}` rendering, and a 405 answered to
a HEAD request whose project segment is a path, because GitLab up to 19.6
refuses a HEAD the same way and its answer has no body. `project_moved?` is false for a
numeric ID, so a HEAD by ID is never this refusal, and every other 405 (a
merge request that cannot be merged, a token of the wrong kind) keeps the
status sentence. `ClassifyError` describes the refusal as a path the project no
longer has and names `project.get`, which given the old path is followed to
the new location and answers the ID and the current path.

A handler that keys a hint on the 405 of a request other than a GET, HEAD
included, that names a project by `:id` checks the predicate first and wraps
with `WrapErrWithMessage`, since GitLab refused before the route looked at
anything the hint is about. A 405 to a GET is never this refusal, since the
redirect is followed, and neither is one to a route that names no project, so
`milestones.GetBurndownChartEvents` and `accesstokens.PersonalRotateSelf` need
no check. Three handlers have one: `mergerequests.Merge`, whose blocker
diagnosis reads the merge request through a GET that the redirect answers,
`cancelAutoMergeFailure`, whose deprecated route counts a 405 as nothing to
cancel, and `rotateSelfAccessToken`, whose 405 otherwise means the wrong kind
of token, while a project's and a group's access tokens, both project bot
users, reach the project lookup that refuses the old path. Nothing retries the call with the ID on the caller's behalf: a write stays a
refusal the caller can see.

---

## Wrapping in a handler

A handler returns its typed output and a Go error; the dispatcher turns the
error into the result:

- **Success**: `return out, nil`
- **Read** (list, get, search): `return zero, toolutil.WrapErr("listIssues", err)`
- **Write** (create, update, delete): `return zero, toolutil.WrapErrWithMessage("createIssue", err)`

All four wrapping functions first catch an unattributed request, a refused
destination and a refused request path, which they describe with their own
messages.

### `WrapErr`

For reads. Classifies the error and prefixes the operation:

```go
err := toolutil.WrapErr("list_issues", originalErr)
// For an expired token: "list_issues: authentication failed: GitLab rejected the token (GITLAB_TOKEN) itself
// as invalid, expired, revoked or without the api or read_api scope, so renew or replace it: <original>"
```

### `ExtractGitLabMessage`

Extracts GitLab's own detail from the response in the error chain, over REST
and GraphQL alike. It drops a message that only restates the status
(`405 Method Not Allowed`, or the wrapped `{message: 405 Method Not Allowed}`)
and a body that is not a GitLab message at all, flattens what is left onto one
line, since GitLab's messages quote input an attacker may have chosen, and
caps it at 2048 bytes (`maxGitLabMessageLen`, a site of register row RQB-010):

```go
msg := toolutil.ExtractGitLabMessage(err)
// "A file with this name already exists"
// "[title is too long (maximum is 255 characters)]"
// "" when no useful detail is available
```

A body is GitLab's message when it is JSON whose top-level keys are all among
`message`, `error` and `error_description`, with one of the first two present
(`gitLabAuthoredMessage`). Three bodies outside that set are reflected, each on
the routes that answer it and in exactly the shape given, because each is the
only account of what the caller or the token's user has to change:

- Workhorse's refusal of an Orbit query, answered to `POST /api/v4/orbit/query`
  with exactly a string `code` and a string `message`, when the code is
  `compile_error` or `validation_error` (`isWorkhorseQueryRefusal`).
- GitLab's refusal of a named Orbit query, a 400 from
  `POST /api/v4/orbit/query/:name` with the same two keys, when the code is
  `invalid_request`, `compile_error` or `validation_error`
  (`namedQueryRefusal` in `internal/tools/orbit`).
- A 422 whose `code` is `billing_namespace_required` and which holds no key but
  `code`, `message`, `deep_link` and `candidates`, answered to any request an
  Orbit action sends, GitLab writing it for the two query routes: the message,
  the link when it is an https address, and each candidate group's name and ID
  (`billingNamespaceRefusal` in `internal/tools/orbit`).

Every other code (`execution_error`, `internal_error`, `timeout`,
`quota_exhausted`), any further key, and the same body answered to any other
request are withheld. `internal/toolutil` reflects the first; the other two are
read by the handlers of their own routes, which put what they read through
`toolutil.BoundedGitLabMessage` so that it is flattened and capped as every
reflected message is. A handler that has to reflect one more body does the
same: it recognizes the body by its route and its exact shape, and renders it
with that function and no other.

### `WrapErrWithMessage`

For writes, where GitLab's detail tells the model what went wrong. Adds that
detail in parentheses when there is one:

```go
err := toolutil.WrapErrWithMessage("fileCreate", originalErr)
// "fileCreate: bad request: check your input parameters (A file with this name already exists): <original>"
```

### `WrapErrWithHint`

Like `WrapErrWithMessage`, with a suggestion appended, when the corrective
action is known. A hint names an action by its canonical ID:

```go
if toolutil.IsHTTPStatus(err, http.StatusConflict) {
    return toolutil.WrapErrWithHint("branchProtect", err,
        "protected branch rule already exists, use branch.get_protected to view current rules")
}
// "branchProtect: conflict: the resource already exists or there is a state conflict
//  (Protected branch rule already exists). Suggestion: protected branch rule already exists,
//  use branch.get_protected to view current rules: <original>"
```

### `WrapErrWithStatusHint`

The common single-status case in one call: `WrapErrWithHint` when the error
carries the status, `WrapErrWithMessage` otherwise.

```go
return toolutil.WrapErrWithStatusHint("issueGet", err, http.StatusNotFound,
    "verify issue_iid with issue.list")
```

A handler that needs a different hint per status uses a `switch` over
`IsHTTPStatus` instead. GraphQL error sites mostly use `WrapErrWithHint`,
because an error GitLab reports inside a 200 carries no status to match. A
GraphQL refusal GitLab answers with an error status does carry one, and
`IsHTTPStatus` reads it through `*gl.GraphQLResponseError`, so
`WrapErrWithStatusHint` attaches its hint there as it does over REST. A 404
never arrives in that type: client-go answers it with the `ErrNotFound`
sentinel, and a status hint on 404 matches through the sentinel.

### A permission hint on a 401

A hint that names a role, a license or an owner is keyed on
`IsPermissionRefusal(err)`, never on a status alone. At the routes
`permission401Routes` lists, GitLab refuses a missing permission with 401, so a hint scoped to 403
is never shown there, and a hint keyed on 401 alone would follow the verdict
that GitLab rejected the token itself, which it then contradicts.
`IsPermissionRefusal` is true for a REST 401 or 403 whose body carries no RFC
6750 error code, which is what GitLab's API helpers `unauthorized!`,
`forbidden!` and `render_api_error!` render, and false for every GraphQL
answer and for both ways the API guard refuses the credential rather than the
call: its token and scope refusals carry a code (`invalid_token`,
`dpop_error` and `restricted_language_server_client_error` on a 401,
`insufficient_scope` and `insufficient_granular_scope` on a 403), and an
account the API will not serve (blocked, deactivated, pending approval, the
Terms of Service not accepted and the like) is refused with a plain 403 whose
message is one of the fixed reasons in GitLab's
`lib/gitlab/auth/user_access_denied_reason.rb`. The rule is
`RefusalMayBePermission` in `internal/gitlab/credential_refusal.go`, beside
the rule that decides the description, so the two cannot drift apart. The
actions `roleHintRoutes` lists in `internal/tools/action_catalog_test.go` are
driven against each of those answers, and an action whose handler names a role
belongs there.

A GraphQL mutation refuses a missing role in a 200, with the top-level error
`The resource that you are attempting to access does not exist or you don't have
permission to perform this action`, so its role hint is keyed on that sentence
and on no status, as `mutationRefusal` in `internal/tools/epics` does.

```go
if toolutil.IsPermissionRefusal(err) {
    return toolutil.WrapErrWithHint("mrMerge", err,
        "merging needs the right to push to the merge request's target branch (read it with branch.get_protected)")
}
return toolutil.WrapErrWithMessage("mrMerge", err)
```

It is a predicate and not another wrapper on purpose: `make check-action-ids`
reads a hint where it is passed to `WrapErrWithHint`, `WrapErrWithStatusHint`
or `NotFoundResult`, so a hint passed through a new wrapper would escape the
gate unless the wrapper takes it under a parameter named for a hint.

A route whose 403 means something other than the permission its 401 refuses
pairs the predicate with `IsHTTPStatus`. The external status check routes of
a merge request, and from GitLab 19.5 the create and the delete of a
project's status check, answer the license with 401 and the caller's role
with 403; the fork link answers the target namespace with 401 and the caller's
abilities with 403; the security settings answer the role with 401 and the
license, an archived project or an instance-enforced setting with 403, so
that handler reads the 403 first. One kind of action is not keyed on the
predicate: the three self-rotations keep a 401 hint about the calling token
through `WrapErrWithCredentialHint`, which agrees with the verdict that the
token was refused. The permission a 401 stands for can also be one no role
gives: GitLab refuses the SAML links of a group to its Owner while neither the
top-level group nor the instance has SAML sign-in, licensed or not, and the
hint of the four link actions says so.

A route that asks only for a signed-in user, such as `GET /user`, has no
permission to refuse, so its 401 is about the token whatever the body says, and
a missing scope is a 403. Its hint is `toolutil.HintTokenRefused`, keyed on the
401, which takes back the second cause the description names. A 401 hint about
anything else on such a route is one nothing can make right, and so is one that
advises a scope. `TestTokenOnlyActions_PlainUnauthorized_SayTheTokenWasRefused`
holds the actions of such routes to it.

### Every sentence a model reads names actions by their canonical ID

A hint is not the only prose a model reads. The message of an error a handler
returns, a refusal `toolutil.ErrorResult` answers with, the next steps a
formatter writes, a spec's `Usage` line and parameter guidance, and every
schema description reach it too, on every surface. A `gitlab_*` tool name in
any of them is right for one surface of three, so each names an action by its
canonical ID (`project.list`, not `gitlab_project_list`):

```go
return Output{}, errors.New("commitCreate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
```

`make check-action-ids` reads them and fails on a tool name, an alias or an
ID that resolves nowhere. Where it may name a tool, and what it does not read,
is in [Command-Line Utilities](cmd-utilities.md#the-rule-over-served-prose).

### Which function

| Scenario                                | Function                                             | Example                                                                          |
| --------------------------------------- | ---------------------------------------------------- | -------------------------------------------------------------------------------- |
| Read (list, get, search)                | `WrapErr`                                            | `WrapErr("listBranches", err)`                                                   |
| Get that returned 404                   | `NotFoundResult`, through `WrapNotFound`             | `NotFoundResult("Branch", "main in project 42", hints...)`                       |
| Write (create, update, delete)          | `WrapErrWithMessage`                                 | `WrapErrWithMessage("fileCreate", err)`                                          |
| A known corrective action               | `WrapErrWithHint`                                    | `WrapErrWithHint("branchDelete", err, "use branch.unprotect first")`             |
| A hint for one status (the common case) | `WrapErrWithStatusHint`                              | `WrapErrWithStatusHint("issueGet", err, 404, "verify issue_iid")`                |
| A permission refused with 401 or 403    | `IsPermissionRefusal` + `WrapErrWithHint`            | `if toolutil.IsPermissionRefusal(err) { WrapErrWithHint("mrMerge", err, hint) }` |
| A 401 hint about the calling token      | `WrapErrWithCredentialHint`                          | `WrapErrWithCredentialHint("tokenRotateSelf", err, hint)`                        |
| A hint on a non-GET 405 to a project    | `IsMovedProjectRefusal` + `WrapErrWithMessage` first | `if toolutil.IsMovedProjectRefusal(err) { WrapErrWithMessage("mrMerge", err) }`  |

---

## Not-found as an informational result

A get handler's 404 is not returned as a Go error. The route is wrapped with
`ActionRoute.WrapNotFound`, which turns a 404 into a typed not-found output
returned with a nil error, and the package registers a formatter that turns
that output into the result:

```go
// In the domain's action_specs.go, wrapping the get route.
route := toolutil.RouteAction(client, Get).WrapNotFound(func(params map[string]any) any {
    branchName, _ := params["branch_name"].(string)
    return branchNotFoundOutput{Identifier: fmt.Sprintf("%q in project %s", branchName, toolutil.ParamText(params["project_id"]))}
})

// In the domain's markdown.go, registered from init().
func formatBranchNotFound(out branchNotFoundOutput) *mcp.CallToolResult {
    return toolutil.NotFoundResult("Branch", out.Identifier,
        toolutil.HintAction("branch.list", "list the project's branches"),
        "Verify the branch name is spelled correctly (case-sensitive)",
    )
}
toolutil.RegisterMarkdownResult(formatBranchNotFound)
```

`WrapNotFound` hands the builder the arguments as the handler read them, with
the documented parameter aliases already resolved, and `ParamText` renders a
value as the caller wrote it (a JSON number whole rather than in the exponent
form `%v` gives a `float64` of a million or more). `NotFoundResult` builds a
Markdown result with `IsError: true`, a `## ❓ {Resource} Not Found` heading
with the identifier, and the hints as next steps. Because the route returns a
nil error, the call is logged at INFO rather than ERROR, and
`LogToolCallAll` reads `IsError` off the formatted result so the record still
says the call failed.

The pattern is applied through one shared formatter in each of 22 domains:
award emoji, badges, branches, dependency firewall, deployments, environments,
files, groups, group service accounts, labels, merge requests, milestones,
Orbit, packages, pipelines, projects, project service accounts, releases,
snippets, tags, users and wikis. A domain's formatter covers every get
variant it has, which is why the typed output carries the identifier rather
than the formatter hardcoding it.

## Result hygiene

An error result is written for a model to correct itself from, not to expose
the request. It carries the operation, the classification, the status,
GitLab's own message when it adds something, and the hint. The cause it wraps
renders the request line GitLab refused (`METHOD scheme://host/path: status`),
so a value the call put in the path is repeated there; the query string and
the request body are not copied into it. The sanitizer bounds what GitLab
authored: a REST
message and the `errors[].message` list client-go appends to a GraphQL error
are each flattened onto one line and capped at 2048 bytes, and the list is
dropped altogether when the body carries a top-level key other than `data`,
`errors` and `extensions`, since GitLab did not compose that body.

## Network helpers

| Helper                | Detects                                 |
| --------------------- | --------------------------------------- |
| `isConnectionRefused` | ECONNREFUSED at any depth of the chain  |
| `isDNSError`          | A `*net.DNSError` in the chain          |
| `isTimeout`           | Any error implementing `Timeout() bool` |
| `isTLSError`          | A TLS or certificate error              |
| `ContainsAny`         | A substring match on `err.Error()`      |

## Parameter names a model mistypes

Two mechanisms work together when a model sends the wrong argument name:

1. **Unknown keys are refused.** `strictUnmarshal` in
   `internal/toolutil/meta_tool.go` decodes the `params` envelope with
   `json.Decoder.DisallowUnknownFields()`, after the reserved meta keys (such
   as `confirm`) are stripped, so a key no field of the input struct maps to
   is an immediate `json: unknown field "foo"` rather than a value silently
   dropped and defaulted.
2. **Required values name the exact parameter.**

| Helper                         | Use                         | Message                                                                                                                                        |
| ------------------------------ | --------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------- |
| `ErrRequiredInt64(op, field)`  | A required int64 field is 0 | "\<op\>: \<field\> is required (must be > 0). Ensure you use the exact parameter name '\<field\>' as documented in the tool description"       |
| `ErrRequiredString(op, field)` | A required string is empty  | "\<op\>: \<field\> is required (must be non-empty). Ensure you use the exact parameter name '\<field\>' as documented in the tool description" |

They are used where models confuse names: `milestone_id` and
`milestone_iid`, `branch` and `branch_name`, `iid` and `merge_request_iid`.

## Types nothing in production builds

`ToolError` (tool, message, status code), `DetailedError` (domain, action,
message, details, GitLab status, request ID, with a Markdown rendering),
`NewDetailedError` and `ErrorResultMarkdown` are defined in `errors.go` and
used only by its tests. The wrapping functions above are the path every
handler takes. Whether to wire these in or delete them is an open decision;
until then, do not build on them.

## Destructive action confirmation

The flow in `confirm.go` (the YOLO switch, an explicit `confirm`, elicitation,
then failing closed) and the dynamic surface's gate, which reads the same
switch and never elicits, are described in
[Internal Architecture](architecture.md#destructive-action-confirmation). A
declined or cancelled confirmation is a `CancelledResult`, an error result,
not a Go error.

## Testing error handling

`testutil.NewTestClient` builds its client with retries disabled
(`DisableRetries`), so a mock may answer any status, 500 included, and the
handler sees it at once. A test that builds a client another way keeps
client-go's retries (up to five, with backoff) on a 5xx and sits through them;
build it with `gitlabclient.NewClientWithTokenRetries(..., true)` or through
`NewTestClient`.

```go
testutil.RespondJSON(w, http.StatusBadRequest, map[string]string{
    "message": "A file with this name already exists",
})
```

Assert the classification and GitLab's message in the error text, and for a
hinted path the canonical action ID the hint names.

## Hint coverage

Counted on 2026-10-06 over the non-test Go files under `internal/`, with
`internal/toolutil` itself excluded:

| Call                    | Sites                               |
| ----------------------- | ----------------------------------- |
| `WrapErrWithStatusHint` | 869                                 |
| `WrapErrWithHint`       | 379                                 |
| `WrapErrWithMessage`    | 365                                 |
| `WrapErr`               | 262                                 |
| `NotFoundResult`        | 22, one shared formatter per domain |

164 of the 181 packages under `internal/tools` carry at least one hint, in 193
files. A `WrapErrWithMessage` that stays unhinted is usually one whose error
did not come from GitLab: input validation (`ErrFieldRequired`,
`ErrRequiredInt64`, `ErrRequiredString`), body parsing (`json.Unmarshal`,
`io.ReadAll`, `os.ReadFile`, base64 decoding), time parsing, building a
request locally (`NewRequest`) and a cancelled context.
