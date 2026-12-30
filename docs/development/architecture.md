# Internal Architecture

**How the process is put together**: the packages, what each one owns, the
path a call takes through them, and the patterns every tool package follows.

> **Diátaxis type**: Explanation · **Audience**: 🛠️ Contributors & maintainers

The [Architecture](https://docs.jmrp.io/gitlab-mcp-server/architecture/) page
on the documentation site describes the server from the outside: transports,
surfaces, what a result carries. This page is the inside. Three pages go
deeper on one part each: [Tool Surfaces & Canonical Action
Core](tool-surfaces-and-action-core.md) for how the catalog is built and
projected, [Resource Hot Spots](resource-hot-spots.md) for what a pooled
credential costs, and [Error Handling](error-handling.md) for how a failure is
turned into something a model can act on. The directory layout is in the
[Development Guide](development.md#project-structure).

---

## The process at a glance

```mermaid
graph TD
    subgraph "gitlab-mcp-server process"
        MAIN[cmd/server<br/>entry point, transports, HTTP gate]
        CFG[internal/config<br/>environment, dotenv files, flags]
        GL[internal/gitlab<br/>client-go wrapper]
        SPECS[domain ActionSpecs<br/>internal/tools/*]
        CATALOG[canonical action catalog<br/>internal/tools/actioncatalog]
        STANDALONE[standalone surface specs<br/>project discovery + guided flows]
        IND[individual projection]
        META[meta projection]
        DYN[dynamic projection<br/>gitlab_find_action + gitlab_execute_action]
        RES[internal/resources]
        PROMPTS[internal/prompts]
        CAPS[internal/completions, progress,<br/>elicitation, subscriptions]
        SRV[mcp.Server<br/>go-sdk/mcp]
        POOL[internal/serverpool<br/>per token+URL credential entries]
    end

    MAIN --> CFG
    MAIN --> GL
    MAIN -->|builds| CATALOG
    SPECS --> CATALOG
    CATALOG --> IND
    CATALOG --> META
    CATALOG --> DYN
    STANDALONE -.->|dynamic route injection| DYN
    MAIN -->|selects one surface| SRV
    IND --> SRV
    META --> SRV
    DYN --> SRV
    RES --> SRV
    PROMPTS --> SRV
    CAPS --> SRV
    MAIN -->|HTTP mode| POOL
    POOL -->|one server per configuration shape| SRV
    IND --> GL
    META --> GL
    DYN --> GL
    RES --> GL
    PROMPTS --> GL
```

`go.mod` pins the two libraries everything else is written against:
`github.com/modelcontextprotocol/go-sdk` for the protocol and
`gitlab.com/gitlab-org/api/client-go/v3` for GitLab.

## Entry point (`cmd/server`)

`main()` parses the flags and dispatches to one of two transports through
`runWithContext`.

**Stdio** (`runStdio`, the default):

1. Loads configuration with `config.Load()`: environment variables, then the
   file `GITLAB_MCP_ENV_FILE` names, then `~/.gitlab-mcp-server.env`.
2. Creates the GitLab client with `gitlabclient.NewClient`.
3. Creates the server with `newServerShell`, which declares the capabilities
   and builds the `mcp.Server`, and starts serving stdio at once, so
   `initialize` is answered while the rest is still being built.
4. On a goroutine of its own, `prepareStdioCatalog` asks GitLab for its
   version (`client.Initialize`), reads the token's kind and scopes
   (`gitlabclient.DetectToken`), refuses every catalog method if the token is
   below the `read_api` minimum, resolves the tier (`client.DetectTier`, unless
   `GITLAB_MCP_TIER` pins it), narrows the surface by the token's scopes,
   registers the tool catalog (`serverShell.register`), and opens the readiness
   gate. Until the gate opens, catalog methods wait behind it.
5. Serves until stdin closes or the process receives SIGINT or SIGTERM.

**HTTP** (`runHTTP`, with `--http`, or `--transport auto` when stdin is
`/dev/null`):

1. Overlays the environment variables onto the flags that were not passed
   (`config.LoadHTTPEnvOverlay`), canonicalizes the published instances
   (`--gitlab-url`) and refuses a deployment that names none without
   `--allow-any-gitlab-url`, resolves the surface and the tier, and validates
   every bound.
2. Builds the credential pool in `cmd/server/shape.go` with
   `serverpool.New(cfg, factory, options...)`. The factory does not build a
   server per credential: it asks the registry of configuration shapes for the
   server of the entry's shape, which is built and registered once and shared
   by every credential of that shape (ADR-0020).
3. On each request the gate in `cmd/server/auth_gate.go` reads the token
   (`serverpool.ExtractToken`) and the instance (`serverpool.ResolveRequestOptionsFor`
   against the published list), then gets or creates the credential's entry
   (`GetOrCreateEntryWithFacts`). The entry carries the GitLab client, the
   configuration resolved for it, the user, the rate-limit bucket and an opaque
   owner token, and its client is bound to the request so the shared server's
   handlers reach GitLab as that caller.
4. When `--max-http-clients` is reached, eviction drops the least recently
   used entry that is not serving a subscription, and falls back to the least
   recently used of all only when every entry is busy.
5. Serves until SIGINT or SIGTERM, keeping the listener open for
   `--drain-delay` first when it is set.

The invariants of this path (which middleware binds the credential, why the
carrier wraps the SDK handler inside the gate, what the Host guard decides)
are explained in [HTTP Mode Invariants](http-invariants.md), and the
decisions behind them in
[ADR-0018](adr/adr-0018-authorization-admits-per-action-gating.md) and
[ADR-0020](adr/adr-0020-one-server-per-configuration-shape.md).

## Configuration (`internal/config`)

`config.Load()` reads environment variables, falling back to the file
`GITLAB_MCP_ENV_FILE` names and then to `~/.gitlab-mcp-server.env` (through
`godotenv`); a `.env` in the working directory is deliberately not among them.
It is what stdio mode uses: it requires `GITLAB_TOKEN` and defaults
`GITLAB_URL` to `https://gitlab.com`. HTTP mode is configured by its flags,
with the environment read for the flags that were not passed
(`internal/config/http_overlay.go`). Every variable, flag and default is on the
site's [environment reference](https://docs.jmrp.io/gitlab-mcp-server/reference/environment/)
and [CLI reference](https://docs.jmrp.io/gitlab-mcp-server/reference/cli/).

## GitLab client (`internal/gitlab`)

A wrapper around `gitlab.com/gitlab-org/api/client-go/v3`, imported as
`gitlabclient` everywhere else. It handles:

- authentication with the configured token, and TLS (verification can be
  skipped for a self-signed certificate);
- connectivity: `Initialize()` at startup and `Ping()` both call the GitLab
  version endpoint;
- the underlying `*gl.Client` for handlers, through `GL()`;
- the per-request credential: `For(ctx)` returns the client bound to the
  request, which is how a handler on a server shared by several credentials
  reaches GitLab as the caller. The typed route constructors call it for every
  handler.

## Tools (`internal/tools`)

The largest package family: 206 sub-packages under `internal/tools/`, 163 of
them with an `action_specs.go`. `go list ./internal/tools/...` lists 207, the
206 plus the root package. Each sub-package owns its types, handlers, Markdown
formatters and `ActionSpecs`; registration is catalog-backed and lives in the
root package. Current tool and action counts per tier and surface come from
`go run ./cmd/audit_metrics/`; `make gen-site-stats` runs it with
`-site-stats` to write the figures the site reads, `site/src/data/stats.json`.

**Orchestration files** in `internal/tools/`:

| File                           | Purpose                                                                                                                                                                                |
| ------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `action_specs.go`              | `CollectActionSpecs`: the deterministic collector of the domain `ActionSpec` builders, with Enterprise and GitLab.com gating                                                           |
| `action_specs_manifest_gen.go` | Generated list of the source-defined builders (`make gen-action-catalog-manifest`)                                                                                                     |
| `action_catalog.go`            | `BuildActionCatalog`: the canonical catalog shared by the three surfaces, the tool manifest, the audits and the generators; prunes schema fields by tier                               |
| `catalog_group_metadata.go`    | Per-group descriptions, read-only status, surface kind, capability requirements, icons and result formatters                                                                           |
| `register.go`                  | `RegisterAll`: builds the catalog and registers the individual projection, then the standalone tools                                                                                   |
| `individual_catalog.go`        | `RegisterIndividualCatalogTools`: one visible tool per catalog action                                                                                                                  |
| `meta_catalog.go`              | `RegisterMetaCatalog`: one visible meta-tool per catalog group                                                                                                                         |
| `register_meta.go`             | `RegisterMetaStandaloneTools`: registers the standalone utility tools (`gitlab_discover_project` and the four `gitlab_interactive_*` flows) beside a catalog that carries none of them |
| `register_mcp_meta.go`         | `BuildMCPActionGroup`: the `gitlab_server` group, added to a catalog built with `ActionCatalogOptions.IncludeMCP`                                                                      |
| `surface_tools.go`             | `StandaloneSurfaceToolSpecs`, `RegisterSurfaceTools` and the `--exclude-tools` rule for the standalone tools                                                                           |
| `shared_catalog.go`            | The process-wide shared catalogs (`SharedMetaCatalog`, `SharedIndividualCatalog`) and their keys                                                                                       |
| `catalog_filter.go`            | `FilterActionCatalog`: exclusions, token scopes, read-only and safe mode applied to a catalog, recording what each removed                                                             |
| `scope_filter.go`              | `MetaToolScopes` and `FilterScopeFilteredCatalog`, the PAT scope filter applied to the catalog before registration                                                                     |
| `safe_mode.go`                 | Safe-mode preview wrappers and the read-only removal of registered tools                                                                                                               |
| `catalog_identity.go`          | Tells instrumentation which canonical action a `tools/call` invokes, on whichever surface the process registered                                                                       |
| `meta_tool.go`                 | The meta parameter-schema mode (`SetMetaParamSchema`) and the route adapters                                                                                                           |
| `markdown.go`                  | Thin delegator to the type-based Markdown registry (`toolutil.MarkdownForResult`)                                                                                                      |

Sub-packages that are not GitLab domains: `actioncatalog` (the catalog data
model, deterministic ordering, lookup and filters), `actioncompat` (historical
action and parameter aliases), `actiongrants` (the generated fine-grained
table), `dynamic` (the find and execute surface), `dynamiccatalog` (the dynamic
catalog assembled the way the server assembles it), `surfaces` (the standalone
tool specs) and `toolvisibility` (the pass over the tools registered outside
the catalog, and a fine-grained session's narrowing).

**Representative domain packages:**

| Category          | Packages                                                                                   |
| ----------------- | ------------------------------------------------------------------------------------------ |
| Project lifecycle | `projects`, `members`, `uploads`, `labels`, `milestones`                                   |
| Source control    | `branches`, `tags`, `commits`, `files`, `repository`                                       |
| Merge requests    | `mergerequests`, `mrnotes`, `mrdiscussions`, `mrchanges`, `mrapprovals`, `mrdraftnotes`    |
| Issues            | `issues`, `issuenotes`, `issuelinks`                                                       |
| CI/CD             | `pipelines`, `pipelineschedules`, `jobs`, `cilint`, `civariables`, `runners`               |
| Releases          | `releases`, `releaselinks`                                                                 |
| Groups            | `groups`                                                                                   |
| Search and users  | `search`, `users`, `todos`                                                                 |
| Infrastructure    | `environments`, `deployments`, `packages`, `wikis`, `health`                               |
| Interactive       | `elicitationtools`, `projectdiscovery`                                                     |
| Extended domains  | `snippets`, `snippetdiscussions`, `securefiles`, `terraformstates`, `resourcegroups`, etc. |

## Shared tool utilities (`internal/toolutil`)

The infrastructure every tool package imports. `internal/toolutil` imports no
domain package.

| File               | Purpose                                                                                                                                                                                                                                      |
| ------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `action_spec.go`   | `ActionSpec`, `ActionSpecOptions`, `NewActionSpec` and its read, create, update and delete variants, compatibility policy, individual projection metadata                                                                                    |
| `meta_tool.go`     | `MetaToolInput`, `ActionRoute`, `ActionMap`, the typed route constructors, `MakeMetaHandler`, `DeriveAnnotations`, and the decoding of `params` into a typed input                                                                           |
| `annotations.go`   | Tool annotations (`ReadAnnotations`, `CreateAnnotations`, `UpdateAnnotations`, `DeleteAnnotations` and the three meta variants) and content annotations (`ContentUser`, `ContentAssistant`, `ContentList`, `ContentDetail`, `ContentMutate`) |
| `md_registry.go`   | The Markdown registry (`RegisterMarkdown` and its variants, `MarkdownForResult`), `FinishToolResult` and `AnnotationsForContentKind`                                                                                                         |
| `markdown.go`      | `ToolResultWithMarkdown`, `ToolResultAnnotated`, list headings and footers, the pagination line, `HintAction`, table helpers                                                                                                                 |
| `card.go`          | `Card`, the one Markdown shape for one GitLab object ([The card](markdown-card.md))                                                                                                                                                          |
| `hints.go`         | Next-step hints: `WriteHints`, `ExtractHints`, `HintableOutput`, `HintSetter`                                                                                                                                                                |
| `text.go`          | `NormalizeText`, `EscapeMdTableCell`, `EscapeMdHeading`, `MdTitleLink`, `WrapGFMBody`                                                                                                                                                        |
| `errors.go`        | `WrapErr` and its variants, `ClassifyError`, `IsHTTPStatus`, `IsPermissionRefusal`, `ExtractGitLabMessage`, `ErrRequiredInt64`, `ErrRequiredString`                                                                                          |
| `not_found.go`     | `NotFoundResult`, `ActionRoute.WrapNotFound`, `ParamText`                                                                                                                                                                                    |
| `confirm.go`       | `ConfirmDestructiveAction`, `ConfirmAction`, `CancelledResult`, `ExplicitConfirmFromRequest`, `IsYOLOMode`                                                                                                                                   |
| `output.go`        | `SuccessResult`, `ErrorResult`, `ErrorResultAnnotated`                                                                                                                                                                                       |
| `pagination.go`    | `PaginationInput`, `KeysetPaginationInput`, `PaginationOutput`, `ApplyListOptions`, `KeysetContinuation`, `PaginationFromResponse`, `AdjustPagination`                                                                                       |
| `logging.go`       | `LogToolCallAll`, `LogToolRefusal`                                                                                                                                                                                                           |
| `diff.go`          | `DiffOutput` and the conversion of client-go diffs                                                                                                                                                                                           |
| `file_utils.go`    | The upload size limit, the directory allow-lists, canonical local paths, SHA-256, `ProgressReader`                                                                                                                                           |
| `rate_limit.go`    | The per-credential token-bucket `RateLimiter` and the middleware that charges it (`AttachRateLimit`), and the argument size and JSON depth limits (`AttachArgumentLimits`)                                                                   |
| `surface_tool.go`  | `RegisterSurfaceToolFromSpec`: registers an `ActionSpec` as a standalone visible tool                                                                                                                                                        |
| `icons.go`         | The icon set ([Capabilities and Icons](capabilities.md#icons))                                                                                                                                                                               |
| `string_or_int.go` | `StringOrInt`, for fields a model sends as either                                                                                                                                                                                            |
| `time_helpers.go`  | `ParseTimeField` and `ParseDateField`, which refuse a value that does not parse, their batch forms, and `FormatTime` and its variants                                                                                                        |

## Server pool (`internal/serverpool`)

A bounded pool of per-credential entries in HTTP mode, keyed by
`SHA-256(token + "\x00" + gitlabURL)`. An `Entry` holds a GitLab client, the
configuration resolved for the credential (the process policy combined with
the token's detected scopes and the instance's edition), the user it belongs
to, and an opaque owner token minted from `crypto/rand.Text`. The MCP server
an entry is served by is shared with every other entry of the same
configuration shape, so `Entry` rather than `*mcp.Server` is what identifies a
credential: the insert and evict callbacks, the session-ownership check and
the notification filter all key on `Entry.Owner()`.

| File                       | Purpose                                                                                                                                            |
| -------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------- |
| `pool.go`                  | `ServerPool`, `New` and its options, `Entry`, `GetOrCreateEntry` and `GetOrCreateEntryWithFacts`, idle eviction and periodic revalidation, `Close` |
| `token.go`                 | `ExtractToken` reads `PRIVATE-TOKEN` or `Authorization: Bearer`; `ResolveRequestOptionsFor` resolves `GITLAB-URL` against the published instances  |
| `rate_limit.go`            | `AuthRateLimiter`: the per-address authentication failure budget                                                                                   |
| `distinct_token_budget.go` | `DistinctTokenBudget`: the per-address budget of distinct refused credentials, with its escalating block                                           |
| `doc.go`                   | Package documentation                                                                                                                              |

Both eviction paths ask `WithInUse` whether an entry is busy: the idle sweep
skips a busy entry outright, and size pressure prefers an entry that is not
busy and takes a busy one only when every entry is. An evicted credential is
told: its watchers stop and its open listen streams are completed. What one
entry costs, and what the shared server saves, is measured in
[Resource Hot Spots](resource-hot-spots.md).

## How a meta-tool call is dispatched

```mermaid
sequenceDiagram
    participant LLM as AI client
    participant MCP as mcp.Server
    participant META as MakeMetaHandler
    participant ROUTE as ActionRoute
    participant TOOL as Domain handler
    participant GL as GitLab API

    LLM->>MCP: tools/call gitlab_project {action: "list", params: {owned: true}}
    MCP->>META: MetaToolInput
    META->>META: validate the action and its params
    META->>META: fine-grained refusal, then destructive confirmation
    META->>ROUTE: route.Handler(ctx, params)
    ROUTE->>TOOL: params decoded into ListInput, List(ctx, client.For(ctx), input)
    TOOL->>GL: GET /api/v4/projects?owned=true
    GL-->>TOOL: JSON response
    TOOL-->>ROUTE: ListOutput
    META->>META: FinishToolResult(formatResult(output)), then LogToolCallAll
    META-->>MCP: CallToolResult (Markdown + structured output)
    MCP-->>LLM: JSON-RPC response
```

The meta route maps are projected from the canonical catalog, which carries
each action's handler, input and output schema, destructive classification,
read-only status, icons and formatter, so meta execution, dynamic execution,
the `gitlab://tools` manifest, the generated `llms*.txt` files and the audits
cannot disagree about an action. Orbit is projected the same way, at Premium
and Ultimate: one `gitlab_orbit` meta-tool, one `gitlab_orbit_*` individual
tool per action, or the `orbit.*` IDs on the dynamic surface. On GitLab.com it
holds eighteen actions, and on a self-managed instance the three
administrator writes GitLab serves only there (`SelfManagedOnly`, issue 2083).

## How a dynamic call is dispatched

```mermaid
flowchart TD
    START[Server startup] --> CATALOG[dynamiccatalog.Build: canonical catalog, filtered by policy]
    CATALOG --> STANDALONE[dynamic.AddStandaloneCatalog: project discovery and guided flows]
    STANDALONE --> REGISTRY[dynamic.RegisterCatalogFindExecuteTools]

    subgraph "Visible tools"
        FIND[gitlab_find_action]
        EXECUTE[gitlab_execute_action]
    end

    REGISTRY --> FIND
    REGISTRY --> EXECUTE
    EXECUTE --> VALIDATE[Resolve the canonical action, validate params]
    VALIDATE --> CONFIRM[A destructive action needs confirm=true]
    CONFIRM --> ROUTE[The group's meta handler, with the action]
    ROUTE --> HANDLER[Typed domain handler]
    HANDLER --> GITLAB[GitLab REST v4 or GraphQL]
```

The catalog is filtered before the registry is built (tier, GitLab.com-only
routing, read-only mode, safe mode, excluded tools and token scopes), so find
can only advertise and execute can only run what this server can route. How
find ranks is in [Dynamic Search Ranker](dynamic-search-ranker.md).

## Resources and prompts: where each lives

| File                                    | What it registers                                                           |
| --------------------------------------- | --------------------------------------------------------------------------- |
| `internal/resources/resources.go`       | The GitLab data resources and resource templates                            |
| `internal/resources/tool_manifest.go`   | `gitlab://tools` and `gitlab://tools/{id}`, the surface-aware tool manifest |
| `internal/resources/workflow_guides.go` | The five `gitlab://guides/*` workflow guides                                |
| `internal/resources/registrar.go`       | The registration helpers the files above use                                |
| `internal/resources/exclusion.go`       | How `--exclude-tools` narrows the resources                                 |

| File                                         | Prompts                                         |
| -------------------------------------------- | ----------------------------------------------- |
| `internal/prompts/prompts.go`                | 12 core prompts                                 |
| `internal/prompts/prompt_cross_project.go`   | 4 cross-project prompts                         |
| `internal/prompts/prompt_team.go`            | 4 team management prompts                       |
| `internal/prompts/prompt_project_reports.go` | 5 project report prompts                        |
| `internal/prompts/prompt_analytics.go`       | 4 analytics prompts (incl. `weekly_team_recap`) |
| `internal/prompts/prompt_milestone_label.go` | 4 milestone and label prompts                   |
| `internal/prompts/prompt_git_workflow.go`    | 2 Git workflow quality prompts                  |
| `internal/prompts/prompt_audit.go`           | 2 project audit prompts                         |

The inventories themselves, with every URI, argument and output, are on the
site under [Resources & Prompts](https://docs.jmrp.io/gitlab-mcp-server/tools/resources-prompts/).
They are written by hand, so a change to a resource or a prompt changes that
page and its Spanish twin in the same change.

## Capabilities

| Capability    | Package                  | Role                                                                        |
| ------------- | ------------------------ | --------------------------------------------------------------------------- |
| Completions   | `internal/completions`   | `completion/complete` for 18 argument names and the resource URI parameters |
| Progress      | `internal/progress`      | `notifications/progress` for multi-step operations                          |
| Elicitation   | `internal/elicitation`   | Interactive prompts and confirmations, over both wire mechanisms            |
| Subscriptions | `internal/subscriptions` | `resources/updated` for 26 resource kinds, honored by polling (ADR-0015)    |

How a handler uses each, and how the capabilities are declared, is in
[Capabilities and Icons](capabilities.md).

---

## Design patterns

### Handler signature

Every domain handler has the same shape:

```go
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error)
```

- **Cancellation** through `context.Context`. Every client-go call passes
  `gl.WithContext(ctx)`, which `make check-sdk-context` enforces.
- **Dependency injection**: the client is passed in, so a test hands it one
  pointing at an `httptest` server (`testutil.NewTestClient`).
- **Type safety**: the input and output structs are what the JSON Schemas are
  generated from.

### One action, one `ActionSpec`

A handler becomes an action through a typed route constructor wrapped in an
`ActionSpec`:

```go
spec := toolutil.NewActionSpec("create", toolutil.RouteAction(client, Create), toolutil.ActionSpecOptions{
    OwnerPackage:   "branches",
    IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_branch_create"},
})
```

The spec carries the route with its schemas and destructive classification,
plus aliases, usage hints, related actions, result policies and the individual
projection, and all three surfaces are projected from it. The authoring
pattern is in [Tool Surfaces & Canonical Action
Core](tool-surfaces-and-action-core.md#actionspec-authoring-pattern).

```mermaid
graph TD
    REQ["MetaToolInput<br/>{action, params}"] --> DISPATCH["MakeMetaHandler<br/>(route lookup)"]
    DISPATCH --> ROUTE["ActionRoute<br/>{Handler, Destructive, schemas}"]
    ROUTE --> WRAP["RouteAction[T, R]<br/>(generic adapter)"]
    WRAP --> UNMARSHAL["params decoded into T,<br/>unknown keys refused"]
    UNMARSHAL --> HANDLER["typed handler<br/>func(ctx, client, input)"]
    HANDLER --> FINISH["FinishToolResult<br/>(registered formatter)"]
```

### Destructive action confirmation

`toolutil.ConfirmDestructiveAction` decides whether a destructive action runs,
in this order:

1. `GITLAB_MCP_YOLO_MODE`, or `AUTOPILOT` when it is not set, is truthy: run.
2. The call carries `confirm: true`: run.
3. The client supports elicitation: ask the user.
4. Otherwise fail closed: an error result asking the caller to re-send with
   `confirm: true` once the user has approved.

The meta and individual dispatchers apply it. The dynamic surface's
`gitlab_execute_action` has a gate of its own in front of that flow, in
`Registry.Execute`: it refuses a destructive action unless the call carries a
top-level `confirm=true` or `toolutil.IsYOLOMode()` holds, so the YOLO switch
means the same thing there as on the other two surfaces and elicitation is the
one step the dynamic surface never takes
([#1166](https://github.com/jmrplens/gitlab-mcp-server/issues/1166)). The gate
runs after the fine-grained refusal and the parameter check, and read-only and
safe mode are settled before it: the first removes the action from the
catalog, the second clears its destructive flag and answers with a preview.
The call then enters the meta handler, whose own `ConfirmDestructiveAction`
lets it through on the same switch or the same `confirm`.

Both refusals name the action, and that is not enough when a destructive
action's handler asks a question of its own: the `confirm=true` the refusal asks
for answers that question before anybody has read it. `user.delete` is such an
action, since with `hard_delete` it asks a second question through
`toolutil.ConfirmGuardedCall`. Its route therefore carries the question's text
too, through `ActionRoute.WithDestructiveEffect`, and both refusals include it
for the calls it applies to. A new guard on an action already classified
destructive declares its text the same way.

What the surface tells a model about that step reads the same switch. The
`x_confirmation` marker of a destructive action's schema, in the results of
`gitlab_find_action` (`dynamicInputSchema`) and in `gitlab://tools/{id}`
(`enrichDynamicSchema` in `internal/resources`), sends the model to the user
for approval before `confirm=true` only while the gate asks for it, and says
the confirmation is skipped once the switch holds; an approval nobody gives
would stall the unattended run the switch exists for. Both take that text from
`toolutil.DynamicConfirmationDescription`, its one home, so the wording is
changed there and the two cannot drift apart. Both schemas are derived
once per process with the switch in the transform name, so a schema derived in
one state is never served in the other. The two tool descriptions in
`tools/list` keep saying a destructive action requires `confirm=true`: they
are constants, the committed manifests are generated from a listing and must
not depend on a variable the generating machine happens to export, and
`confirm=true` still works with the switch on.

#### Which actions are destructive

An action is classified by what it does to GitLab, not by its verb, and two
tests in `internal/tools/register_test.go` hold that between them.
`TestDestructiveRoutes_NameHeuristic_ClassifiesActions` reads names: a name
carrying `delete`, `remove`, `revoke` and the like must be destructive, and a
destructive action with no such word is listed in
`knownNonKeywordDestructive`, each of whose entries names a destructive action
and no action that is not
(`TestDestructiveRoutes_KnownExceptions_NameOnlyDestructiveActions`).
`TestDestructiveRoutes_EffectClasses_AgreeOnConfirmation` reads effects, in
fourteen classes (`effectClasses`): a project or a group moved to another
namespace, a credential replaced or revoked, push rules weakened, an object
consumed with no way back (an issue moved, a label promoted, a project or a
group archived, a schedule's ownership taken, every to-do marked done), a
merge request merged, a delivery to a host the call names (a webhook, an
integration, an external status check, an external compliance control, an
audit event streaming destination, a push mirror, an export uploaded),
access to an account or a repository handed over (a deploy key, an SSH key,
a certificate authority, an email address), a stored value overwritten (a
CI/CD variable), existing content overwritten on request (an import with
overwrite, a commit with force), the jobs of a project handed to a runner
the call names, and a text GitLab runs as quick actions (the body of a note
and the description of an issue, a merge request, an epic or a work item,
guarded by `toolutil.ConfirmQuickActions` in
`internal/toolutil/quick_action_guard.go` for the lines that begin with a
command whose effect asks), an item taken out of its epic or parent (an
epic or parent id of 0), and the assignees or CRM contacts of an item
removed (an empty list, or a REST list that begins with 0), the last two guarded by
`internal/toolutil/detach_guard.go` and the work item clear guard, and the
compliance status of a project deleted (a compliance framework taken off it,
or the controls of a requirement replaced), guarded in `internal/tools/compliance`. The
harness counts a GraphQL query as a read, so a guard that reads through
GraphQL before it asks is held as a REST one is. An action belongs to a class by its name or
by a request it sends, a REST route or the root field of a GraphQL
mutation, which the test reads from
`docs/development/action-requests.json`, so a rotation added as
`foo.cycle_key` that sends `POST .../rotate` fails until it is classified,
and so does a note added over `createNote` under any name. A guard's
question fences every value the call wrote with
`toolutil.EscapeConsentValue`, so the value cannot pass for the question.
Every member is destructive, or guarded by its handler and declared so, or
declared exempt with the reason, and a declaration that stopped describing the
catalog fails like a missing one. An action classified for its effect under
a name that reads as an ordinary write says so where a model reads it, which
`TestDestructiveRoutes_ClassifiedByEffect_SayThatTheyAsk` holds: a
`Destructive:` sentence in its `Usage` and `Requires confirmation.` in the
individual tool's description.

A guarded action is one whose arguments decide whether the call has the
effect, so the bit would put a question in front of every ordinary call. It
stays non-destructive, declares a `confirm` field on its input, since the
individual tool's schema is closed, and asks in its handler on the precedence
above: `toolutil.IsYOLOMode()` and
`toolutil.ExplicitConfirmFromRequest(toolutil.RequestFromContext(ctx))` before
any read, then an elicitation, then a refusal that quotes the question in
English. `internal/tools/projects/pull_mirror_guard.go`,
`internal/tools/workitems/clear_guard.go` and
`internal/toolutil/push_rule_guard.go`, which the project's and the group's
push rule edits share, each carry that chain themselves. The guards written
after them share it: `toolutil.ConfirmGuardedCall` in
`internal/toolutil/guarded_call.go` takes the operation label, the key of the
question, the question as an `i18n.Message` and what to say after a no, and
`toolutil.GuardedCallAnswered` is the check a guard makes before it reads.
The same file holds the guards the arguments alone decide (a variable's value
replaced, an import that overwrites, a commit with force, an export uploaded
to a URL), `internal/toolutil/hook_guard.go` the rule the three kinds of
webhook share, with one read in each domain package's `hook_guard.go`,
`internal/tools/auditevents/streaming_guard.go` the same rule for the
destinations of audit event streaming, and
`internal/tools/users/modify_guard.go` and
`confirmStatusCheckDelivery` in `internal/tools/externalstatuschecks` the two
that belong to one action. A guard that reads GitLab to decide asks when the
read fails, rather than assume the call is harmless, and a question never
carries a secret: a variable's value, a token and a password are left out,
and a URL is shown as its origin alone (`toolutil.RedactURLToOrigin`).

The class test holds each guarded action to three things, on a fake GitLab
that counts what it is sent (`effectGuard`): a call that has the effect is
refused with the way to confirm before any write, after a read when the guard
declares the state it reads and without one when the arguments decide, and a
call of the same action that does not have the effect is written unasked. The
last is what keeps a guard from becoming the destructive bit under another
name.

### Dual response

A handler returns a typed output; the dispatcher turns it into both halves of
the result:

1. **Markdown**, from the formatter registered for the output's type
   (`toolutil.RegisterMarkdown[T]` in the package's `markdown.go`).
2. **Structured JSON**, the typed output itself, which the SDK serializes and
   validates against the declared output schema.

`toolutil.FinishToolResult` is the one tail every dispatcher applies, on every
surface: it falls back to the JSON rendering when the formatter returned
nothing, returns an error result as it is with no structured output, annotates
every text block with the action's content kind
(`AnnotationsForContentKind(route.ContentKind)`, the kind the catalog derives
from what the action does unless its spec declares an override: `mutate` for a
write, `list` for a read of a list, `detail` for any other read; see
[Content kind](tool-surfaces-and-action-core.md#content-kind)), sets the
next-step hints the Markdown carries on the output when its type implements
`HintSetter`, and embeds the canonical resource last.

### Output schemas per action

Each action route carries the output schema of its own result, captured from
the typed route constructors (`RouteAction[T, R]`, `DestructiveAction[T, R]`,
`RouteActionWithRequest[T, R]`, `DestructiveActionWithRequest[T, R]`) and the
void ones (`RouteVoidAction[T]`, `DestructiveVoidAction[T]`,
`DestructiveVoidActionWithRequest[T]`). The untyped `Route()` and
`DestructiveRoute()` capture none. Generated schemas are cached by
`reflect.Type`. Where a model reads them depends on the surface: the
individual tool's `outputSchema`, the "Action Output Schemas" section of each
meta-tool in `llms-full.txt` and `llms-full-meta-tools.txt`, or the
`output_schema` that `gitlab_find_action` returns.
`go run ./cmd/audit_surface_quality/ -view=output` reports a route without one
(category `route-output-schema`).

### Embedded resources per action

An action whose entity has a `gitlab://` resource declares it on its spec:
`ActionSpec.EmbeddedResourcePolicy` (`none`, `optional` or `always`, the
`toolutil.ActionSpecEmbedded*` constants) and `ActionSpec.EmbeddedResource`,
the URI template written with the action's own parameter names, for instance
`gitlab://project/{project_id}/issue/{issue_iid}`. Every declaration today goes
through `ActionSpec.WithEmbeddedResource(template)`, which sets the policy to
`always`. The spec validator (`validateEmbeddedResource` in
`internal/toolutil/embed_template.go`) refuses a template with no policy that
embeds, an `always` policy with no template, a template that is not a
`gitlab://` URI, and a template naming a parameter the action does not accept.
`FinishToolResult` embeds the block last, on a successful result only, through
`EmbedCanonicalResource`: it expands the template from the call's parameters
with the documented aliases resolved, the way the handler read them, and embeds
nothing when a variable is missing or embedding is off
(`GITLAB_MCP_EMBEDDED_RESOURCES`, `--embedded-resources` in HTTP mode). An
output that implements `toolutil.ResourceURIParamsProvider` names its own
identity, and its values are laid over the call's in a copy:
`commits.DetailOutput` names the SHA GitLab answered, so `repository.commit_get`
asked for a branch or a tag embeds the commit under that SHA, a URI that keeps
reading the commit it was embedded with. `TestEmbeddedResource_EveryGetThatHasAResourceDeclaresIt` in
`internal/tools/individual_catalog_test.go` pins the list, 22 actions today, so
a new get action with a resource cannot ship without declaring it.

### Capability interaction

```mermaid
graph TB
    CALL["tools/call request"] --> TOOL["Tool handler"]

    TOOL -->|"long operation"| PROG["Progress<br/>notifications/progress"]
    TOOL -->|"destructive action, guided flow"| ELIC["Elicitation<br/>elicitation/create or inputRequests"]
    COMP["completion/complete"] -->|"argument values"| GL["GitLab API"]
```

---

## Data flow

### Startup, stdio

```mermaid
sequenceDiagram
    participant OS as Operating system
    participant Main as runStdio
    participant Config as config.Load
    participant GL as gitlabclient
    participant MCP as mcp.Server

    OS->>Main: launch the binary
    Main->>Config: environment and dotenv files
    Config-->>Main: Config
    Main->>GL: NewClient (GITLAB_TOKEN)
    Main->>MCP: newServerShell, serve stdio
    Note over MCP: initialize is answered from here on
    Main->>GL: Initialize (version), DetectToken, DetectTier
    Main->>MCP: register the catalog, open the readiness gate
    Note over Main: serves until EOF or SIGINT/SIGTERM
```

### Startup and first request, HTTP

```mermaid
sequenceDiagram
    participant OS as Operating system
    participant Main as runHTTP
    participant Pool as serverpool.ServerPool
    participant Gate as auth gate
    participant Client as AI client
    participant MCP as shape server

    OS->>Main: launch (--http --gitlab-url=https://gitlab.example.com)
    Main->>Pool: serverpool.New(cfg, factory, options)
    Main->>Gate: listen on --http-addr
    Note over Main: no token needed at startup
    Client->>Gate: POST /mcp (PRIVATE-TOKEN: glpat-...)
    Gate->>Pool: GetOrCreateEntryWithFacts(token, url, facts)
    Pool->>Pool: new client, verify it, resolve the configuration
    Pool->>MCP: the server of this configuration shape, built once
    Gate->>MCP: the request, with the entry's client bound to it
    MCP-->>Client: JSON-RPC response (stateless by default: no Mcp-Session-Id)
    Note over Pool: at --max-http-clients, evicts the least recently used entry that is not busy
```

## Cross-cutting concerns

### Logging

Structured JSON through `log/slog` to stderr, so stdout carries nothing but
JSON-RPC on stdio. `toolutil.LogToolCallAll` writes one record per tool call
with its duration, the caller when one is known, and whether the call failed,
reading `IsError` off the formatted result so a not-found answered as a result
is counted as a failure; `toolutil.LogToolRefusal` records a call the server declined.

### Pagination

A list tool over an offset-paginated GitLab route takes `PaginationInput`
(`page`, `per_page`) and returns `PaginationOutput` (`page`, `per_page`,
`total_items`, `total_pages`, `next_page`, `prev_page`, `has_more`), filled
from GitLab's response headers by `toolutil.PaginationFromResponse`; a list
that hands a model a collection and no way to ask for the rest is what the
1:1 audit's R-PAGE dimension reports (`go run ./cmd/audit_1to1/ -scope=paths`).
Collection resources are a different case,
because `resources/read` has no continuation mechanism: the specification
scopes pagination to the list operations. A collection resource therefore
returns one page of up to 100 items and says how complete it is in `_meta`,
under `io.github.jmrplens/pageInfo` (`returned`, `total` when GitLab sent it,
`complete`). A consumer that needs the whole collection uses the tool surface.

## Stateless HTTP on the real binary

What a stateless deployment answers is held on the real binary by the HTTP
transport module, `test/e2e/http` (`make test-e2e-http`), which needs no
GitLab and no token and runs on every CI push.
`TestClient_StatelessAnswersCarryNoSession` holds four answers of the default
transport, with and without `--json-response`, to carrying no
`Mcp-Session-Id`: the initialize a 2025-11-25 client opens with, a
`tools/list` at that revision carrying no session, a `tools/list` at
2026-07-28 and a `gitlab_find_action` call. It also holds each `tools/list` to
listing `gitlab_find_action` and the call to finding the project listing; `TestClient_JSONResponseMode` holds `--json-response` to
answering `application/json`; and the stateless half of
`TestGate_StatefulGETAndDELETEAreAuthenticated` holds a `GET` and a `DELETE`
on the endpoint to `405`. These replaced
`scripts/validate-http-stateless.sh` (issue 1114, item 9), which made the same
checks against a binary or an image and a real GitLab, and which nothing in CI
ran.

## New contributor quick start

1. Read the [MCP specification](https://modelcontextprotocol.io/specification/)
   for the protocol.
2. Read `cmd/server/main.go`, where everything is wired together.
3. Study one domain package, such as `internal/tools/branches/`: its handlers,
   its `action_specs.go`, its `markdown.go` and its tests.
4. Read `internal/tools/meta_catalog.go` and `internal/toolutil/meta_tool.go`
   to see how a catalog group becomes a meta-tool and how a call is dispatched.
5. Run the tests: `go test ./internal/... -count=1`.
6. Add a tool by following [Adding a New Tool](development.md#adding-a-new-tool).

| File                                  | What it teaches                            |
| ------------------------------------- | ------------------------------------------ |
| `cmd/server/main.go`                  | How all components wire together           |
| `internal/tools/action_catalog.go`    | How the canonical catalog is built         |
| `internal/toolutil/meta_tool.go`      | Routes, constructors and the dispatcher    |
| `internal/tools/meta_catalog.go`      | How catalog groups become meta-tools       |
| `internal/tools/branches/branches.go` | A complete tool handler                    |
| `internal/toolutil/errors.go`         | Error handling patterns                    |
| `internal/toolutil/md_registry.go`    | Response formatting and `FinishToolResult` |
| `internal/completions/completions.go` | A capability implementation                |
